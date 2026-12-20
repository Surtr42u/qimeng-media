package media.qimeng.app.core.data.diagnostics

import android.os.Debug
import android.os.Handler
import android.os.Looper
import android.util.Log
import javax.inject.Inject
import javax.inject.Singleton

/**
 * 主线程卡顿 / ANR 前置监测纯核（`OBS-2` 取证 + `OBS-3` 诊断上报）：
 * 仅在纯核层推进状态与冷却判定，不持有 Thread 生命周期，方便 JVM 单测零延时全覆盖。
 */
internal class MainThreadWatchdogCore(
    private val recorder: ClientLogRecorder,
    private val playerBreadcrumbs: PlayerBreadcrumbTracker?,
    private val postToMain: (Runnable) -> Boolean,
    private val mainThreadStackTrace: () -> String,
    private val isDebuggerConnected: () -> Boolean,
    private val clockMs: () -> Long,
    private val timelineBuffer: DiagnosticTimelineBuffer? = null,
    private val bundleManager: DiagnosticBundleManager? = null,
    private val anrThresholdMs: Long = DEFAULT_ANR_THRESHOLD_MS,
    private val severeThresholdMs: Long = DEFAULT_SEVERE_ANR_THRESHOLD_MS,
    private val cooldownMs: Long = DEFAULT_COOLDOWN_MS,
) {
    private val stateLock = Any()
    private var running = false
    private var generation = 0L
    private var pendingTickId = 0L

    @Volatile
    private var completedTickId = 0L
    private var postedAtMs = 0L
    private var reportedForCurrentTick = false
    private var lastReportedAtMs = 0L

    fun onStart() {
        synchronized(stateLock) {
            running = true
            generation += 1L
            completedTickId = pendingTickId
            postedAtMs = 0L
            reportedForCurrentTick = false
        }
    }

    fun onStop() {
        synchronized(stateLock) {
            running = false
            generation += 1L
            completedTickId = pendingTickId
            postedAtMs = 0L
            reportedForCurrentTick = false
        }
    }

    fun step(): Boolean {
        var recordLevel: ClientLogLevel? = null
        var recordMessage: String? = null
        var recordStack: String? = null
        var recordPlayerState: String? = null
        var recordStalledMs = 0L

        val shouldContinue = synchronized(stateLock) {
            if (!running) return@synchronized false
            if (isDebuggerConnected()) {
                generation += 1L
                completedTickId = pendingTickId
                postedAtMs = 0L
                reportedForCurrentTick = false
                return@synchronized true
            }

            val now = clockMs()
            if (pendingTickId == completedTickId) {
                val nextId = pendingTickId + 1L
                val capturedGeneration = generation
                pendingTickId = nextId
                postedAtMs = now
                reportedForCurrentTick = false
                val posted = runCatching {
                    postToMain(
                        Runnable {
                            synchronized(stateLock) {
                                if (generation == capturedGeneration) {
                                    completedTickId = nextId
                                }
                            }
                        },
                    )
                }.getOrDefault(false)
                if (!posted) {
                    completedTickId = nextId
                }
                return@synchronized true
            }

            val stalledMs = (now - postedAtMs).coerceAtLeast(0L)
            if (stalledMs >= anrThresholdMs && !reportedForCurrentTick) {
                val outsideCooldown = lastReportedAtMs == 0L || (now - lastReportedAtMs) >= cooldownMs
                if (outsideCooldown) {
                    reportedForCurrentTick = true
                    lastReportedAtMs = now
                    recordStalledMs = stalledMs
                    recordLevel = if (stalledMs >= severeThresholdMs) {
                        ClientLogLevel.ERROR
                    } else {
                        ClientLogLevel.WARN
                    }
                    recordMessage = "Main thread unresponsive for ${stalledMs}ms"
                    recordStack = runCatching { mainThreadStackTrace() }.getOrNull()
                    recordPlayerState = playerBreadcrumbs?.latestSnapshot()
                }
            }
            true
        }

        val level = recordLevel
        val message = recordMessage
        if (shouldContinue && level != null && message != null) {
            recorder.record(
                level = level,
                message = message,
                stack = recordStack,
                page = PAGE_ANR,
                category = ClientLogRecorder.CATEGORY_ANR,
                playerState = recordPlayerState,
            )
            val eventLevel = if (level == ClientLogLevel.ERROR) {
                DiagnosticTimelineBuffer.LEVEL_ERROR
            } else {
                DiagnosticTimelineBuffer.LEVEL_WARN
            }
            timelineBuffer?.record(
                kind = DiagnosticTimelineBuffer.KIND_ERROR,
                name = "watchdog_stall",
                durationMs = recordStalledMs,
                level = eventLevel,
                detail = recordStack?.let { "$message\n$it" } ?: message,
                page = PAGE_ANR,
            )
            bundleManager?.triggerBundle(
                trigger = DiagnosticTrigger.WATCHDOG,
                summary = message,
                fingerprint = "watchdog:${recordStack?.lineSequence()?.take(3)?.joinToString("|").orEmpty()}",
                page = PAGE_ANR,
            )
        }
        return shouldContinue
    }

    companion object {
        const val DEFAULT_ANR_THRESHOLD_MS = 2_500L
        const val DEFAULT_SEVERE_ANR_THRESHOLD_MS = 5_000L
        const val DEFAULT_COOLDOWN_MS = 60_000L
        const val DEFAULT_POLL_INTERVAL_MS = 500L
        const val PAGE_ANR = "main-thread"
    }
}

/**
 * 轻量级主线程卡顿监测器：
 * - 由 [DiagnosticsBootstrapper] 在 `ON_START` 启动、`ON_STOP` 暂停（退后台零唤醒）；
 * - 后台守护线程定期向主线程投递探测 Runnable，绝不阻断或同步等待主线程；
 * - 主线程超过 [MainThreadWatchdogCore.DEFAULT_ANR_THRESHOLD_MS]（默认 2500ms）未响应时，
 *   采集主线程堆栈与最近播放器状态面包屑上报 `category="anr"`，并按冷却时间限频防刷屏。
 */
@Singleton
class MainThreadWatchdog private constructor(
    private val core: MainThreadWatchdogCore,
    private val pollIntervalMs: Long,
) {
    @Inject
    constructor(
        recorder: ClientLogRecorder,
        playerBreadcrumbs: PlayerBreadcrumbTracker,
        timelineBuffer: DiagnosticTimelineBuffer,
        bundleManager: DiagnosticBundleManager,
    ) : this(
        core = MainThreadWatchdogCore(
            recorder = recorder,
            playerBreadcrumbs = playerBreadcrumbs,
            postToMain = { runnable -> Handler(Looper.getMainLooper()).post(runnable) },
            mainThreadStackTrace = { formatMainThreadStack() },
            isDebuggerConnected = { Debug.isDebuggerConnected() },
            clockMs = System::currentTimeMillis,
            timelineBuffer = timelineBuffer,
            bundleManager = bundleManager,
        ),
        pollIntervalMs = MainThreadWatchdogCore.DEFAULT_POLL_INTERVAL_MS,
    )

    internal constructor(
        recorder: ClientLogRecorder,
        playerBreadcrumbs: PlayerBreadcrumbTracker? = null,
        postToMain: (Runnable) -> Boolean,
        mainThreadStackTrace: () -> String,
        isDebuggerConnected: () -> Boolean = { false },
        clockMs: () -> Long = System::currentTimeMillis,
        anrThresholdMs: Long = MainThreadWatchdogCore.DEFAULT_ANR_THRESHOLD_MS,
        cooldownMs: Long = MainThreadWatchdogCore.DEFAULT_COOLDOWN_MS,
        pollIntervalMs: Long = MainThreadWatchdogCore.DEFAULT_POLL_INTERVAL_MS,
        timelineBuffer: DiagnosticTimelineBuffer? = null,
        bundleManager: DiagnosticBundleManager? = null,
    ) : this(
        core = MainThreadWatchdogCore(
            recorder = recorder,
            playerBreadcrumbs = playerBreadcrumbs,
            postToMain = postToMain,
            mainThreadStackTrace = mainThreadStackTrace,
            isDebuggerConnected = isDebuggerConnected,
            clockMs = clockMs,
            timelineBuffer = timelineBuffer,
            bundleManager = bundleManager,
            anrThresholdMs = anrThresholdMs,
            cooldownMs = cooldownMs,
        ),
        pollIntervalMs = pollIntervalMs,
    )

    private val threadLock = Object()
    private var active = false
    private var workerThread: Thread? = null

    fun start() {
        synchronized(threadLock) {
            if (active) return
            active = true
            core.onStart()
            ensureWorkerStartedLocked()
            threadLock.notifyAll()
        }
    }

    fun stop() {
        synchronized(threadLock) {
            if (!active) return
            active = false
            core.onStop()
            threadLock.notifyAll()
        }
    }

    internal fun stepOnceForTest(): Boolean = core.step()

    private fun ensureWorkerStartedLocked() {
        if (workerThread?.isAlive == true) return
        val thread = Thread(::runWatchdogLoop, WATCHDOG_THREAD_NAME).apply {
            isDaemon = true
        }
        workerThread = thread
        thread.start()
    }

    private fun runWatchdogLoop() {
        while (true) {
            val isRunning = synchronized(threadLock) {
                while (!active) {
                    try {
                        threadLock.wait()
                    } catch (_: InterruptedException) {
                        return
                    }
                }
                true
            }
            if (!isRunning) return

            try {
                core.step()
            } catch (ignored: Throwable) {
                Log.w(LOG_TAG, "watchdog step failed (swallowed): ${ignored.message}")
            }

            synchronized(threadLock) {
                if (active) {
                    try {
                        threadLock.wait(pollIntervalMs)
                    } catch (_: InterruptedException) {
                        return
                    }
                }
            }
        }
    }

    companion object {
        private const val LOG_TAG = "MainThreadWatchdog"
        private const val WATCHDOG_THREAD_NAME = "qimeng-anr-watchdog"

        private fun formatMainThreadStack(): String {
            val thread = Looper.getMainLooper().thread
            return buildString {
                append("thread=").append(thread.name).append(" state=").append(thread.state).append('\n')
                for (frame in thread.stackTrace) {
                    append("    at ").append(frame).append('\n')
                }
            }.trimEnd()
        }
    }
}
