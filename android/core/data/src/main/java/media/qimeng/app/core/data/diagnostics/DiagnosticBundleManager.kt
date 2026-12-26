package media.qimeng.app.core.data.diagnostics

import android.os.SystemClock
import android.util.Log
import androidx.annotation.VisibleForTesting
import java.util.UUID
import javax.inject.Inject
import javax.inject.Singleton
import kotlin.coroutines.CoroutineContext
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.Job
import kotlinx.coroutines.SupervisorJob
import kotlinx.coroutines.delay
import kotlinx.coroutines.launch
import kotlinx.coroutines.sync.Mutex
import kotlinx.coroutines.sync.withLock
import media.qimeng.app.core.data.prefetch.SchedulingSignals

/**
 * 自动诊断包采集、限流、落盘与自动上传管理器（`BL-DIAG-1`）：
 * - 接收 `JANK`/`WATCHDOG`/`SLOW_IMAGE`/`PLAYER_STALL`/`PLAYER_ERROR`/`NETWORK_ERROR`/`CRASH`
 *   触发信号，打包滚动时间线（≤200 条）+ 设备上下文 + 内存/修剪摘要；
 * - 防风暴硬护栏（单调时钟）：同类触发冷却 5 分钟、同指纹去重 15 分钟、每小时硬顶 6 包、每日硬顶 20 包；
 * - 常规落盘与出网全量异步下沉至 `Dispatchers.IO` + 串行锁（严禁主线程写盘）；
 * - 失败复用 `ClientLogRecorder` 同款指数退避阶梯（`30s → 60s → 5m`）：`200/201` 删盘、
 *   `400/404` 不可重试丢弃、`429/5xx`/网络异常退避重试，并在回前台（`ON_START`）补传积压；
 * - 崩溃入口 [recordCrashBundleSync] 同步落盘，下次启动回前台自动上传，全程吞异常不干扰崩溃链路。
 */
@Singleton
class DiagnosticBundleManager internal constructor(
    private val sender: DiagnosticBundleSender,
    private val store: DiagnosticBundleStore,
    private val timelineBuffer: DiagnosticTimelineBuffer,
    private val deviceContext: DiagnosticDeviceContext,
    private val memoryInfoProvider: DiagnosticMemoryInfoProvider,
    scopeCoroutineContext: CoroutineContext,
    private val clockMs: () -> Long,
    private val monotonicClockMs: () -> Long = clockMs,
    private val uuidProvider: () -> String,
    private val schedulingSignals: SchedulingSignals? = null,
) {
    @Inject
    constructor(
        sender: DiagnosticBundleSender,
        store: DiagnosticBundleStore,
        timelineBuffer: DiagnosticTimelineBuffer,
        deviceContext: DiagnosticDeviceContext,
        memoryInfoProvider: DiagnosticMemoryInfoProvider,
        schedulingSignals: SchedulingSignals,
    ) : this(
        sender = sender,
        store = store,
        timelineBuffer = timelineBuffer,
        deviceContext = deviceContext,
        memoryInfoProvider = memoryInfoProvider,
        scopeCoroutineContext = Dispatchers.IO,
        clockMs = System::currentTimeMillis,
        monotonicClockMs = SystemClock::elapsedRealtime,
        uuidProvider = { UUID.randomUUID().toString() },
        schedulingSignals = schedulingSignals,
    )

    private val scope = CoroutineScope(SupervisorJob() + scopeCoroutineContext)
    private val flushMutex = Mutex()
    private val gateLock = Any()

    private val lastTriggerAtMs = HashMap<DiagnosticTrigger, Long>()
    private val lastFingerprintAtMs = HashMap<String, Long>()
    private val hourlyTimestamps = ArrayDeque<Long>()
    private val dailyTimestamps = ArrayDeque<Long>()

    private var timerJob: Job? = null
    private var consecutiveFailures = 0
    private var nextRetryAtMs = 0L

    /** 记录系统 `onTrimMemory(level)` 水位并写入滚动时间线（纯内存，主线程安全）。 */
    fun onTrimMemory(level: Int) {
        try {
            memoryInfoProvider.recordTrimLevel(level)
            timelineBuffer.record(
                kind = DiagnosticTimelineBuffer.KIND_MEMORY,
                name = "trim_memory",
                level = if (level >= TRIM_MEMORY_WARN_LEVEL) {
                    DiagnosticTimelineBuffer.LEVEL_WARN
                } else {
                    DiagnosticTimelineBuffer.LEVEL_INFO
                },
                detail = "trimLevel=$level",
            )
        } catch (_: Throwable) {
            // 诊断逻辑异常绝不影响宿主回调
        }
    }

    /**
     * 异步触发打包与上传（入口全 `try/catch`，调用线程仅做内存限流检查与快照构建）。
     * 返回 `true` 表示通过限流与配额门控并已入队异步落盘。
     */
    fun triggerBundle(
        trigger: DiagnosticTrigger,
        summary: String,
        fingerprint: String,
        page: String? = null,
    ): Boolean = try {
        val bundle = acceptAndBuildBundle(trigger, summary, fingerprint, page) ?: return false
        scope.launch {
            runCatching {
                store.save(bundle)
                flushPending(ignoreBackoff = false)
            }.onFailure { err ->
                Log.w(LOG_TAG, "async triggerBundle failed (swallowed): ${err.message}")
            }
        }
        true
    } catch (_: Throwable) {
        false
    }

    /**
     * 崩溃处理器专用同步落盘入口：不经异步协程调度、不发起网络等待，
     * 保证进程退出前完整落盘，下次启动 `ON_START` 自动补传。
     */
    fun recordCrashBundleSync(
        summary: String,
        fingerprint: String,
        stackDetail: String? = null,
    ): Boolean = try {
        timelineBuffer.record(
            kind = DiagnosticTimelineBuffer.KIND_ERROR,
            name = "uncaught_exception",
            level = DiagnosticTimelineBuffer.LEVEL_ERROR,
            detail = stackDetail ?: summary,
            page = DiagnosticsBootstrapper.PAGE_CRASH,
        )
        val bundle = acceptAndBuildBundle(
            trigger = DiagnosticTrigger.CRASH,
            summary = summary,
            fingerprint = fingerprint,
            page = DiagnosticsBootstrapper.PAGE_CRASH,
        ) ?: return false
        store.save(bundle)
        true
    } catch (_: Throwable) {
        false
    }

    /** 回前台/启动补传入口（忽略退避立即排干待传队列）。 */
    fun flushAsync() {
        scope.launch {
            runCatching { flushPending(ignoreBackoff = true) }
        }
    }

    @VisibleForTesting
    internal suspend fun flushPending(ignoreBackoff: Boolean = false) {
        flushMutex.withLock {
            val nowMono = monotonicClockMs()
            val blocked = synchronized(gateLock) {
                if (!ignoreBackoff && nowMono < nextRetryAtMs) {
                    true
                } else {
                    timerJob?.cancel()
                    timerJob = null
                    false
                }
            }
            if (blocked) return

            val pending = store.listPending()
            if (pending.isEmpty()) return

            for (bundle in pending) {
                when (sender.send(bundle)) {
                    DiagnosticBundleSendResult.SUCCESS -> {
                        store.delete(bundle.bundleId)
                        synchronized(gateLock) {
                            consecutiveFailures = 0
                            nextRetryAtMs = 0L
                        }
                    }
                    DiagnosticBundleSendResult.DROP_PERMANENT -> {
                        store.delete(bundle.bundleId)
                        Log.w(LOG_TAG, "dropped permanent-reject bundle id=${bundle.bundleId}")
                    }
                    DiagnosticBundleSendResult.RETRY_LATER -> {
                        val backoffMs = synchronized(gateLock) {
                            consecutiveFailures += 1
                            val delayMs = computeRetryBackoffMs(consecutiveFailures)
                            nextRetryAtMs = monotonicClockMs() + delayMs
                            delayMs
                        }
                        armRetryTimer(backoffMs)
                        return
                    }
                }
            }
        }
    }

    private fun acceptAndBuildBundle(
        trigger: DiagnosticTrigger,
        summary: String,
        fingerprint: String,
        page: String?,
    ): PendingDiagnosticBundle? {
        val nowMono = monotonicClockMs()
        val cleanFingerprint = ClientLogRedactor.redact(fingerprint.trim()).take(FINGERPRINT_MAX_CHARS)
        val allowed = synchronized(gateLock) {
            tryAcquireQuotaLocked(trigger, cleanFingerprint, nowMono)
        }
        if (!allowed) return null

        val nowWall = clockMs()
        val device = runCatching { deviceContext.current() }.getOrElse { DiagnosticDeviceSnapshot() }
        val memory = runCatching { memoryInfoProvider.snapshot() }.getOrNull()
        val cleanPage = (page ?: timelineBuffer.latestPage())
            ?.trim()
            ?.takeIf { it.isNotEmpty() }
            ?.let { ClientLogRedactor.redact(it).take(DiagnosticTimelineBuffer.PAGE_MAX_CHARS) }
        val cleanSummary = ClientLogRedactor.redact(summary.trim())
            .take(SUMMARY_MAX_CHARS)
            .ifEmpty { trigger.wire }
        val baseEvents = timelineBuffer.snapshot().ifEmpty {
            listOf(
                DiagnosticTimelineBuffer.sanitizeTimelineEvent(
                    TimelineEvent(
                        tsMs = nowWall,
                        kind = fallbackKindFor(trigger),
                        name = trigger.wire,
                        level = if (trigger == DiagnosticTrigger.CRASH || trigger == DiagnosticTrigger.PLAYER_ERROR) {
                            DiagnosticTimelineBuffer.LEVEL_ERROR
                        } else {
                            DiagnosticTimelineBuffer.LEVEL_WARN
                        },
                        detail = cleanSummary,
                        page = cleanPage,
                    ),
                ),
            )
        }
        val telemetryEvent = runCatching { schedulingSignals?.currentSnapshot() }
            .getOrNull()
            ?.let { snap ->
                val ewmaKbps = (snap.ewmaBytesPerSec.coerceAtLeast(0L) * 8L) / 1_000L
                DiagnosticTimelineBuffer.sanitizeTimelineEvent(
                    TimelineEvent(
                        tsMs = nowWall,
                        kind = DiagnosticTimelineBuffer.KIND_NETWORK,
                        name = "runtime_telemetry",
                        level = DiagnosticTimelineBuffer.LEVEL_INFO,
                        detail = "bw=${snap.bandwidthTier} ewmaKbps=$ewmaKbps " +
                            "samples=${snap.sampleCount} mem=${snap.memoryPressure} ui=${snap.interactionState}",
                        page = cleanPage,
                    ),
                )
            }
        val snapshotEvents = if (telemetryEvent != null) {
            baseEvents + telemetryEvent
        } else {
            baseEvents
        }
        val bundleId = generateBundleId(trigger, nowWall, uuidProvider())
        return PendingDiagnosticBundle(
            bundleId = bundleId,
            trigger = trigger,
            triggeredAtMs = nowWall,
            summary = cleanSummary,
            appVersion = device.appVersion?.take(ClientLogRecorder.APP_VERSION_MAX_CHARS),
            revision = device.revision?.take(ClientLogRecorder.REVISION_MAX_CHARS),
            deviceModel = device.deviceModel?.take(ClientLogRecorder.DEVICE_MODEL_MAX_CHARS),
            osApi = device.osApi,
            networkType = device.networkType?.take(ClientLogRecorder.NETWORK_TYPE_MAX_CHARS),
            page = cleanPage,
            memorySummary = memory,
            events = snapshotEvents.takeLast(DiagnosticTimelineBuffer.MAX_EVENTS),
        )
    }

    private fun tryAcquireQuotaLocked(
        trigger: DiagnosticTrigger,
        fingerprint: String,
        nowMono: Long,
    ): Boolean {
        while (hourlyTimestamps.isNotEmpty() && nowMono - hourlyTimestamps.first() >= HOUR_WINDOW_MS) {
            hourlyTimestamps.removeFirst()
        }
        while (dailyTimestamps.isNotEmpty() && nowMono - dailyTimestamps.first() >= DAY_WINDOW_MS) {
            dailyTimestamps.removeFirst()
        }
        val expiredFingerprints = lastFingerprintAtMs.entries
            .filter { nowMono - it.value >= FINGERPRINT_DEDUP_MS }
            .map { it.key }
        for (key in expiredFingerprints) {
            lastFingerprintAtMs.remove(key)
        }

        val lastTrigger = lastTriggerAtMs[trigger]
        if (lastTrigger != null && nowMono - lastTrigger < TRIGGER_COOLDOWN_MS) {
            return false
        }
        if (fingerprint.isNotEmpty()) {
            val lastFp = lastFingerprintAtMs[fingerprint]
            if (lastFp != null && nowMono - lastFp < FINGERPRINT_DEDUP_MS) {
                return false
            }
        }
        if (hourlyTimestamps.size >= MAX_BUNDLES_PER_HOUR) {
            return false
        }
        if (dailyTimestamps.size >= MAX_BUNDLES_PER_DAY) {
            return false
        }

        lastTriggerAtMs[trigger] = nowMono
        if (fingerprint.isNotEmpty()) {
            lastFingerprintAtMs[fingerprint] = nowMono
        }
        hourlyTimestamps.addLast(nowMono)
        dailyTimestamps.addLast(nowMono)
        return true
    }

    private fun armRetryTimer(delayMs: Long) {
        synchronized(gateLock) {
            timerJob?.cancel()
            timerJob = scope.launch {
                delay(delayMs)
                synchronized(gateLock) {
                    timerJob = null
                }
                runCatching { flushPending(ignoreBackoff = true) }
            }
        }
    }

    private fun fallbackKindFor(trigger: DiagnosticTrigger): String = when (trigger) {
        DiagnosticTrigger.JANK -> DiagnosticTimelineBuffer.KIND_FRAME
        DiagnosticTrigger.WATCHDOG, DiagnosticTrigger.CRASH, DiagnosticTrigger.MANUAL ->
            DiagnosticTimelineBuffer.KIND_ERROR
        DiagnosticTrigger.SLOW_IMAGE -> DiagnosticTimelineBuffer.KIND_IMAGE
        DiagnosticTrigger.PLAYER_STALL, DiagnosticTrigger.PLAYER_ERROR ->
            DiagnosticTimelineBuffer.KIND_PLAYER
        DiagnosticTrigger.NETWORK_ERROR -> DiagnosticTimelineBuffer.KIND_NETWORK
    }

    companion object {
        private const val LOG_TAG = "DiagBundleManager"

        /** 同类触发冷却窗口：5 分钟。 */
        const val TRIGGER_COOLDOWN_MS = 5L * 60L * 1_000L

        /** 同指纹去重窗口：15 分钟。 */
        const val FINGERPRINT_DEDUP_MS = 15L * 60L * 1_000L

        /** 每小时上传硬顶：6 包。 */
        const val MAX_BUNDLES_PER_HOUR = 6

        /** 每日上传硬顶：20 包。 */
        const val MAX_BUNDLES_PER_DAY = 20

        const val HOUR_WINDOW_MS = 60L * 60L * 1_000L
        const val DAY_WINDOW_MS = 24L * 60L * 60L * 1_000L

        /** 诊断包摘要最大长度（OpenAPI maxLength=500）。 */
        const val SUMMARY_MAX_CHARS = 500
        const val BUNDLE_ID_MAX_CHARS = 64
        private const val FINGERPRINT_MAX_CHARS = 128
        private const val UUID_SUFFIX_CHARS = 12

        /** 对应 `ComponentCallbacks2.TRIM_MEMORY_RUNNING_LOW`（值 15，低阶 5/10 为 info，≥10 标 warn）。 */
        private const val TRIM_MEMORY_WARN_LEVEL = 10

        /** 失败指数退避阶梯（与 `ClientLogRecorder` 一致）：30s → 60s → 5m。 */
        val RETRY_BACKOFF_STEPS_MS = longArrayOf(30_000L, 60_000L, 300_000L)

        private val NON_ID_CHARS = Regex("[^A-Za-z0-9]")

        internal fun computeRetryBackoffMs(consecutiveFailures: Int): Long {
            if (consecutiveFailures <= 0) return 0L
            val index = (consecutiveFailures - 1).coerceAtMost(RETRY_BACKOFF_STEPS_MS.lastIndex)
            return RETRY_BACKOFF_STEPS_MS[index]
        }

        internal fun generateBundleId(
            trigger: DiagnosticTrigger,
            timestampMs: Long,
            rawUuid: String,
        ): String {
            val triggerPart = trigger.wire.replace('_', '-')
            val safeTs = timestampMs.coerceAtLeast(0L)
            val suffix = NON_ID_CHARS.replace(rawUuid, "").take(UUID_SUFFIX_CHARS).ifEmpty { "0" }
            return "diag-$triggerPart-$safeTs-$suffix".take(BUNDLE_ID_MAX_CHARS)
        }
    }
}
