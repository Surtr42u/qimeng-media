package media.qimeng.app.core.data.diagnostics

import android.app.Activity
import android.app.Application
import android.os.Bundle
import android.os.Handler
import android.os.HandlerThread
import android.view.FrameMetrics
import android.view.Window
import java.util.WeakHashMap
import javax.inject.Inject
import javax.inject.Singleton

/**
 * 10 秒滑窗掉帧 / 冻结帧统计核（纯 Kotlin，JVM 单测零延时全覆盖）：
 * - 单帧耗时 `> 100ms` 记为掉帧；`> 700ms` 记为冻结帧（同步计入掉帧与冻结计数）；
 * - 10 秒滑窗内累计 `≥ 3` 次冻结帧或 `≥ 10` 次掉帧时，触发 `JANK` 诊断包并重置当前窗口计数。
 */
internal class FrameJankWindow(
    private val windowMs: Long = WINDOW_MS,
    private val jankThresholdMs: Long = JANK_THRESHOLD_MS,
    private val frozenThresholdMs: Long = FROZEN_THRESHOLD_MS,
    private val jankCountTrigger: Int = JANK_COUNT_TRIGGER,
    private val frozenCountTrigger: Int = FROZEN_COUNT_TRIGGER,
) {
    data class SampleResult(
        val isJank: Boolean,
        val isFrozen: Boolean,
        val shouldTriggerBundle: Boolean,
        val jankCountInWindow: Int,
        val frozenCountInWindow: Int,
    )

    private val lock = Any()
    private val jankTimestamps = ArrayDeque<Long>()
    private val frozenTimestamps = ArrayDeque<Long>()

    fun recordFrame(timestampMs: Long, durationMs: Long): SampleResult {
        if (durationMs <= jankThresholdMs) {
            return FAST_FRAME_RESULT
        }
        val isFrozen = durationMs > frozenThresholdMs
        synchronized(lock) {
            pruneOldLocked(jankTimestamps, timestampMs)
            pruneOldLocked(frozenTimestamps, timestampMs)

            jankTimestamps.addLast(timestampMs)
            if (isFrozen) {
                frozenTimestamps.addLast(timestampMs)
            }
            val jankCount = jankTimestamps.size
            val frozenCount = frozenTimestamps.size
            val shouldTrigger = frozenCount >= frozenCountTrigger || jankCount >= jankCountTrigger
            if (shouldTrigger) {
                jankTimestamps.clear()
                frozenTimestamps.clear()
            }
            return SampleResult(
                isJank = true,
                isFrozen = isFrozen,
                shouldTriggerBundle = shouldTrigger,
                jankCountInWindow = jankCount,
                frozenCountInWindow = frozenCount,
            )
        }
    }

    private fun pruneOldLocked(queue: ArrayDeque<Long>, nowMs: Long) {
        while (queue.isNotEmpty() && nowMs - queue.first() > windowMs) {
            queue.removeFirst()
        }
    }

    companion object {
        const val WINDOW_MS = 10_000L
        const val JANK_THRESHOLD_MS = 100L
        const val FROZEN_THRESHOLD_MS = 700L
        const val JANK_COUNT_TRIGGER = 10
        const val FROZEN_COUNT_TRIGGER = 3

        private val FAST_FRAME_RESULT = SampleResult(
            isJank = false,
            isFrozen = false,
            shouldTriggerBundle = false,
            jankCountInWindow = 0,
            frozenCountInWindow = 0,
        )
    }
}

/**
 * 基于系统 `Window.OnFrameMetricsAvailableListener`（API 24+，零新增依赖）的卡顿采集器：
 * - 在 `QimengApplication` 通过 `registerActivityLifecycleCallbacks` 绑定；
 * - 仅在 Activity `onActivityResumed` 挂载、`onActivityPaused` 解绑，防内存泄漏与后台耗电；
 * - 帧回调运行在专用后台 [HandlerThread]，绝不给主线程渲染链路增添负担。
 */
@Singleton
class FrameJankTracker @Inject constructor(
    private val timelineBuffer: DiagnosticTimelineBuffer,
    private val bundleManager: DiagnosticBundleManager,
) : Application.ActivityLifecycleCallbacks {

    private val windowEvaluator = FrameJankWindow()
    private val listeners = WeakHashMap<Activity, Window.OnFrameMetricsAvailableListener>()
    private val handlerLock = Any()
    private var metricsThread: HandlerThread? = null
    private var metricsHandler: Handler? = null

    override fun onActivityResumed(activity: Activity) {
        val window = activity.window ?: return
        removeListener(activity)
        val listener = Window.OnFrameMetricsAvailableListener { _, frameMetrics, _ ->
            val durationNs = frameMetrics.getMetric(FrameMetrics.TOTAL_DURATION)
            if (durationNs <= 0L) return@OnFrameMetricsAvailableListener
            val durationMs = durationNs / NANOS_PER_MILLI
            val nowMs = System.currentTimeMillis()
            val sample = windowEvaluator.recordFrame(timestampMs = nowMs, durationMs = durationMs)
            if (!sample.isJank) return@OnFrameMetricsAvailableListener

            val page = timelineBuffer.latestPage()
            timelineBuffer.record(
                kind = DiagnosticTimelineBuffer.KIND_FRAME,
                name = if (sample.isFrozen) "frozen_frame" else "jank_frame",
                durationMs = durationMs,
                level = if (sample.isFrozen) {
                    DiagnosticTimelineBuffer.LEVEL_ERROR
                } else {
                    DiagnosticTimelineBuffer.LEVEL_WARN
                },
                detail = "durationMs=$durationMs jank10s=${sample.jankCountInWindow} frozen10s=${sample.frozenCountInWindow}",
                page = page,
                tsMs = nowMs,
            )
            if (sample.shouldTriggerBundle) {
                bundleManager.triggerBundle(
                    trigger = DiagnosticTrigger.JANK,
                    summary = "Frame jank burst: jank10s=${sample.jankCountInWindow} frozen10s=${sample.frozenCountInWindow} last=${durationMs}ms",
                    fingerprint = "jank:${page.orEmpty()}",
                    page = page,
                )
            }
        }
        val handler = obtainHandler()
        if (runCatching { window.addOnFrameMetricsAvailableListener(listener, handler) }.isSuccess) {
            listeners[activity] = listener
        }
    }

    override fun onActivityPaused(activity: Activity) {
        removeListener(activity)
    }

    override fun onActivityDestroyed(activity: Activity) {
        removeListener(activity)
    }

    override fun onActivityCreated(activity: Activity, savedInstanceState: Bundle?) = Unit
    override fun onActivityStarted(activity: Activity) = Unit
    override fun onActivityStopped(activity: Activity) = Unit
    override fun onActivitySaveInstanceState(activity: Activity, outState: Bundle) = Unit

    private fun removeListener(activity: Activity) {
        val existing = listeners.remove(activity) ?: return
        runCatching {
            activity.window?.removeOnFrameMetricsAvailableListener(existing)
        }
    }

    private fun obtainHandler(): Handler = synchronized(handlerLock) {
        val current = metricsHandler
        if (current != null) return@synchronized current
        val thread = HandlerThread(METRICS_THREAD_NAME).apply {
            isDaemon = true
            start()
        }
        val created = Handler(thread.looper)
        metricsThread = thread
        metricsHandler = created
        created
    }

    private companion object {
        const val METRICS_THREAD_NAME = "qimeng-frame-metrics"
        const val NANOS_PER_MILLI = 1_000_000L
    }
}
