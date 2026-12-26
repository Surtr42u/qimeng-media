package media.qimeng.app.core.data.diagnostics

import javax.inject.Inject
import javax.inject.Singleton
import kotlin.coroutines.CoroutineContext
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.Job
import kotlinx.coroutines.SupervisorJob
import kotlinx.coroutines.delay
import kotlinx.coroutines.launch

/**
 * 播放器诊断面包屑跟踪器（`OBS-2` 前置取证 + `OBS-3` 客户端状态上下文 + `BL-DIAG-1` 时间线接线）：
 * - 轻量线程安全、纯内存有界环形缓冲区（最近 [MAX_BREADCRUMBS] 条事件）；
 * - 仅记录脱敏状态摘要（播放态/进度毫秒/surface 附着/全屏/首帧/seek/重缓冲/错误码/遥测摘要），
 *   绝不记录签名 URL、文件绝对路径或用户凭据；
 * - 同步写入 [DiagnosticTimelineBuffer]，并在持续 `BUFFERING && playWhenReady` 满
 *   [STALL_TRIGGER_THRESHOLD_MS]（3000ms）时实时触发、60s 内连续重缓冲达到
 *   [REBUFFER_BURST_THRESHOLD]（2 次）时升级触发 `PLAYER_STALL`，或在播放器报错时触发 `PLAYER_ERROR` 诊断包。
 */
@Singleton
class PlayerBreadcrumbTracker internal constructor(
    private val timelineBuffer: DiagnosticTimelineBuffer?,
    private val bundleManager: DiagnosticBundleManager?,
    private val clockMs: () -> Long,
    private val stallThresholdMs: Long = STALL_TRIGGER_THRESHOLD_MS,
    stallTimerContext: CoroutineContext? = null,
) {
    @Inject
    constructor(
        timelineBuffer: DiagnosticTimelineBuffer,
        bundleManager: DiagnosticBundleManager,
    ) : this(
        timelineBuffer = timelineBuffer,
        bundleManager = bundleManager,
        clockMs = System::currentTimeMillis,
        stallThresholdMs = STALL_TRIGGER_THRESHOLD_MS,
        stallTimerContext = Dispatchers.Default,
    )

    /** 兼容既有无参纯 JVM 测试构造（不启动后台停顿定时器）。 */
    constructor() : this(
        timelineBuffer = null,
        bundleManager = null,
        clockMs = System::currentTimeMillis,
        stallThresholdMs = STALL_TRIGGER_THRESHOLD_MS,
        stallTimerContext = null,
    )

    private val stallTimerScope: CoroutineScope? = stallTimerContext?.let { ctx ->
        CoroutineScope(SupervisorJob() + ctx)
    }

    private val lock = Any()
    private var hasActivity = false
    private var ownerTag: String? = null
    private var playbackState: String = "IDLE"
    private var positionMs: Long = 0L
    private var playWhenReady: Boolean = false
    private var isPlaying: Boolean = false
    private var surfaceAttached: Boolean = false
    private var surfaceHost: String? = null
    private var fullscreen: Boolean = false
    private var firstFrameRendered: Boolean = false
    private var lastErrorCode: String? = null
    private var bufferingStartedAtMs: Long? = null
    private var stallReportedForCurrentBuffer: Boolean = false
    private var stallTimerJob: Job? = null
    private var stallTimerGeneration: Long = 0L
    private var lastTelemetry: String? = null
    private val rebufferTimestamps = ArrayDeque<Long>()
    private val breadcrumbs = ArrayDeque<String>()

    fun onAcquire(assetTag: String) {
        val cleanTag = assetTag.trim().take(MAX_OWNER_TAG_CHARS).ifEmpty { null }
        val jobToCancel: Job?
        synchronized(lock) {
            ownerTag = cleanTag
            firstFrameRendered = false
            lastErrorCode = null
            bufferingStartedAtMs = null
            stallReportedForCurrentBuffer = false
            jobToCancel = cancelStallTimerLocked()
            rebufferTimestamps.clear()
            lastTelemetry = null
            pushLocked("acquire(${cleanTag ?: "unknown"})")
        }
        jobToCancel?.cancel()
        recordTimelineEvent(
            name = "player_acquire",
            detail = "asset=${cleanTag ?: "unknown"}",
        )
    }

    fun onPrepare(startPositionMs: Long, subtitleCount: Int = 0) {
        val safePos = startPositionMs.coerceAtLeast(0L)
        val jobToCancel: Job?
        synchronized(lock) {
            positionMs = safePos
            firstFrameRendered = false
            lastErrorCode = null
            bufferingStartedAtMs = null
            stallReportedForCurrentBuffer = false
            jobToCancel = cancelStallTimerLocked()
            rebufferTimestamps.clear()
            pushLocked("prepare(pos=${safePos}ms,subs=$subtitleCount)")
        }
        jobToCancel?.cancel()
        recordTimelineEvent(
            name = "player_prepare",
            detail = "pos=${safePos}ms subs=$subtitleCount",
        )
    }

    fun onPlaybackStateChanged(
        state: String,
        positionMs: Long,
        playWhenReady: Boolean,
        isPlaying: Boolean,
        telemetry: String? = null,
    ) {
        val cleanState = state.trim().take(16).ifEmpty { "UNKNOWN" }
        val safePos = positionMs.coerceAtLeast(0L)
        val cleanTelemetry = sanitizeTelemetry(telemetry)
        val now = clockMs()
        var stallDurationMs: Long? = null
        var ownerSnapshot: String? = null
        var telemetrySnapshot: String? = null
        var jobToCancel: Job? = null
        synchronized(lock) {
            playbackState = cleanState
            this.positionMs = safePos
            this.playWhenReady = playWhenReady
            this.isPlaying = isPlaying
            if (cleanTelemetry != null) {
                lastTelemetry = cleanTelemetry
            }
            ownerSnapshot = ownerTag
            telemetrySnapshot = lastTelemetry
            if (cleanState == STATE_BUFFERING && playWhenReady) {
                if (bufferingStartedAtMs == null) {
                    bufferingStartedAtMs = now
                    stallReportedForCurrentBuffer = false
                    jobToCancel = cancelStallTimerLocked()
                    armStallTimerLocked(
                        expectedGeneration = stallTimerGeneration,
                        startedAtMs = now,
                    )
                }
            } else {
                jobToCancel = cancelStallTimerLocked()
                stallDurationMs = consumeStallLocked(now)
            }
            pushLocked("state=$cleanState(${safePos}ms)")
        }
        jobToCancel?.cancel()
        recordTimelineEvent(
            name = "player_state",
            detail = appendTelemetry(
                "state=$cleanState pos=${safePos}ms pwr=$playWhenReady playing=$isPlaying",
                telemetrySnapshot,
            ),
        )
        stallDurationMs?.let { duration ->
            emitStallBundle(
                durationMs = duration,
                positionMs = safePos,
                ownerTag = ownerSnapshot,
                telemetry = telemetrySnapshot,
            )
        }
    }

    fun onPlayWhenReadyChanged(
        playWhenReady: Boolean,
        positionMs: Long,
        telemetry: String? = null,
    ) {
        val safePos = positionMs.coerceAtLeast(0L)
        val cleanTelemetry = sanitizeTelemetry(telemetry)
        val now = clockMs()
        var stallDurationMs: Long? = null
        var ownerSnapshot: String? = null
        var telemetrySnapshot: String? = null
        var jobToCancel: Job? = null
        synchronized(lock) {
            this.playWhenReady = playWhenReady
            this.positionMs = safePos
            if (cleanTelemetry != null) {
                lastTelemetry = cleanTelemetry
            }
            ownerSnapshot = ownerTag
            telemetrySnapshot = lastTelemetry
            if (playbackState == STATE_BUFFERING && playWhenReady) {
                if (bufferingStartedAtMs == null) {
                    bufferingStartedAtMs = now
                    stallReportedForCurrentBuffer = false
                    jobToCancel = cancelStallTimerLocked()
                    armStallTimerLocked(
                        expectedGeneration = stallTimerGeneration,
                        startedAtMs = now,
                    )
                }
            } else if (!playWhenReady) {
                jobToCancel = cancelStallTimerLocked()
                stallDurationMs = consumeStallLocked(now)
            }
            pushLocked("pwr=$playWhenReady(${safePos}ms)")
        }
        jobToCancel?.cancel()
        recordTimelineEvent(
            name = "player_pwr",
            detail = appendTelemetry(
                "pwr=$playWhenReady state=$playbackState pos=${safePos}ms",
                telemetrySnapshot,
            ),
        )
        stallDurationMs?.let { duration ->
            emitStallBundle(
                durationMs = duration,
                positionMs = safePos,
                ownerTag = ownerSnapshot,
                telemetry = telemetrySnapshot,
            )
        }
    }

    fun onIsPlayingChanged(isPlaying: Boolean, positionMs: Long) {
        val safePos = positionMs.coerceAtLeast(0L)
        synchronized(lock) {
            this.isPlaying = isPlaying
            this.positionMs = safePos
            pushLocked("playing=$isPlaying(${safePos}ms)")
        }
        recordTimelineEvent(
            name = "player_playing",
            detail = "playing=$isPlaying pos=${safePos}ms",
        )
    }

    fun onFirstFrameRendered(positionMs: Long) {
        val safePos = positionMs.coerceAtLeast(0L)
        val now = clockMs()
        var stallDurationMs: Long? = null
        var ownerSnapshot: String? = null
        var telemetrySnapshot: String? = null
        val jobToCancel: Job?
        synchronized(lock) {
            firstFrameRendered = true
            this.positionMs = safePos
            ownerSnapshot = ownerTag
            telemetrySnapshot = lastTelemetry
            jobToCancel = cancelStallTimerLocked()
            stallDurationMs = consumeStallLocked(now)
            pushLocked("firstFrame(${safePos}ms)")
        }
        jobToCancel?.cancel()
        recordTimelineEvent(
            name = "player_first_frame",
            detail = "pos=${safePos}ms",
        )
        stallDurationMs?.let { duration ->
            emitStallBundle(
                durationMs = duration,
                positionMs = safePos,
                ownerTag = ownerSnapshot,
                telemetry = telemetrySnapshot,
            )
        }
    }

    fun onSeek(fromPositionMs: Long, toPositionMs: Long, reason: String = "seek") {
        val safeFrom = fromPositionMs.coerceAtLeast(0L)
        val safeTo = toPositionMs.coerceAtLeast(0L)
        val cleanReason = ClientLogRedactor.redact(reason.trim())
            .take(MAX_SEEK_REASON_CHARS)
            .ifEmpty { "seek" }
        synchronized(lock) {
            positionMs = safeTo
            pushLocked("seek(${safeFrom}->${safeTo},$cleanReason)")
        }
        recordTimelineEvent(
            name = "player_seek",
            level = DiagnosticTimelineBuffer.LEVEL_INFO,
            detail = "from=${safeFrom}ms to=${safeTo}ms reason=$cleanReason",
        )
    }

    fun onSurfaceChanged(attached: Boolean, host: String = "stage") {
        val cleanHost = host.trim().take(16).ifEmpty { "stage" }
        synchronized(lock) {
            surfaceAttached = attached
            surfaceHost = cleanHost
            pushLocked("surface=${if (attached) "attached" else "detached"}($cleanHost)")
        }
        recordTimelineEvent(
            name = "player_surface",
            detail = "surface=${if (attached) "attached" else "detached"} host=$cleanHost",
        )
    }

    fun onFullscreenChanged(fullscreen: Boolean) {
        synchronized(lock) {
            this.fullscreen = fullscreen
            pushLocked("fs=$fullscreen")
        }
        recordTimelineEvent(
            name = "player_fullscreen",
            detail = "fullscreen=$fullscreen",
        )
    }

    fun onRebuffer(positionMs: Long, telemetry: String? = null) {
        val safePos = positionMs.coerceAtLeast(0L)
        val cleanTelemetry = sanitizeTelemetry(telemetry)
        val now = clockMs()
        var ongoingStallMs: Long? = null
        var burstCount: Int? = null
        var ownerSnapshot: String? = null
        var telemetrySnapshot: String? = null
        synchronized(lock) {
            this.positionMs = safePos
            if (cleanTelemetry != null) {
                lastTelemetry = cleanTelemetry
            }
            ownerSnapshot = ownerTag
            telemetrySnapshot = lastTelemetry
            val started = bufferingStartedAtMs
            if (started != null && !stallReportedForCurrentBuffer) {
                val elapsed = (now - started).coerceAtLeast(0L)
                if (elapsed >= stallThresholdMs) {
                    stallReportedForCurrentBuffer = true
                    ongoingStallMs = elapsed
                }
            }
            while (rebufferTimestamps.isNotEmpty() && now - rebufferTimestamps.first() >= REBUFFER_BURST_WINDOW_MS) {
                rebufferTimestamps.removeFirst()
            }
            rebufferTimestamps.addLast(now)
            while (rebufferTimestamps.size > MAX_REBUFFER_TIMESTAMPS) {
                rebufferTimestamps.removeFirst()
            }
            if (rebufferTimestamps.size >= REBUFFER_BURST_THRESHOLD) {
                burstCount = rebufferTimestamps.size
            }
            pushLocked("rebuffer(${safePos}ms)")
        }
        recordTimelineEvent(
            name = "player_rebuffer",
            level = DiagnosticTimelineBuffer.LEVEL_WARN,
            detail = appendTelemetry("pos=${safePos}ms", telemetrySnapshot),
        )
        ongoingStallMs?.let { duration ->
            emitStallBundle(
                durationMs = duration,
                positionMs = safePos,
                ownerTag = ownerSnapshot,
                telemetry = telemetrySnapshot,
            )
        }
        burstCount?.let { count ->
            emitRebufferBurstBundle(
                count = count,
                positionMs = safePos,
                ownerTag = ownerSnapshot,
                telemetry = telemetrySnapshot,
            )
        }
    }

    fun onPreempted(assetTag: String? = null) {
        val resolvedTag: String?
        val jobToCancel: Job?
        synchronized(lock) {
            isPlaying = false
            playWhenReady = false
            surfaceAttached = false
            bufferingStartedAtMs = null
            stallReportedForCurrentBuffer = false
            jobToCancel = cancelStallTimerLocked()
            resolvedTag = assetTag?.take(MAX_OWNER_TAG_CHARS) ?: ownerTag
            pushLocked("preempted(${resolvedTag ?: "-"})")
        }
        jobToCancel?.cancel()
        recordTimelineEvent(
            name = "player_preempted",
            level = DiagnosticTimelineBuffer.LEVEL_INFO,
            detail = "asset=${resolvedTag ?: "-"}",
        )
    }

    fun onPlayerError(errorCode: String, positionMs: Long, telemetry: String? = null) {
        val cleanCode = errorCode.trim().take(48).ifEmpty { "UNKNOWN_ERROR" }
        val safePos = positionMs.coerceAtLeast(0L)
        val cleanTelemetry = sanitizeTelemetry(telemetry)
        val ownerSnapshot: String?
        val telemetrySnapshot: String?
        val jobToCancel: Job?
        synchronized(lock) {
            lastErrorCode = cleanCode
            isPlaying = false
            this.positionMs = safePos
            if (cleanTelemetry != null) {
                lastTelemetry = cleanTelemetry
            }
            bufferingStartedAtMs = null
            stallReportedForCurrentBuffer = false
            jobToCancel = cancelStallTimerLocked()
            ownerSnapshot = ownerTag
            telemetrySnapshot = lastTelemetry
            pushLocked("error=$cleanCode(${safePos}ms)")
        }
        jobToCancel?.cancel()
        recordTimelineEvent(
            name = "player_error",
            level = DiagnosticTimelineBuffer.LEVEL_ERROR,
            detail = appendTelemetry(
                "code=$cleanCode pos=${safePos}ms asset=${ownerSnapshot ?: "-"}",
                telemetrySnapshot,
            ),
        )
        bundleManager?.triggerBundle(
            trigger = DiagnosticTrigger.PLAYER_ERROR,
            summary = appendTelemetry("Player error code=$cleanCode pos=${safePos}ms", telemetrySnapshot),
            fingerprint = "player_error:$cleanCode",
        )
    }

    fun onRelease(assetTag: String? = null) {
        val now = clockMs()
        val resolvedTag: String?
        val safePos: Long
        var stallDurationMs: Long? = null
        val telemetrySnapshot: String?
        val jobToCancel: Job?
        synchronized(lock) {
            resolvedTag = assetTag?.take(MAX_OWNER_TAG_CHARS) ?: ownerTag
            safePos = positionMs
            telemetrySnapshot = lastTelemetry
            jobToCancel = cancelStallTimerLocked()
            if (playWhenReady) {
                stallDurationMs = consumeStallLocked(now)
            } else {
                bufferingStartedAtMs = null
                stallReportedForCurrentBuffer = false
            }
            playbackState = "IDLE"
            isPlaying = false
            playWhenReady = false
            surfaceAttached = false
            fullscreen = false
            rebufferTimestamps.clear()
            lastTelemetry = null
            pushLocked("release(${resolvedTag ?: "-"})")
            ownerTag = null
        }
        jobToCancel?.cancel()
        recordTimelineEvent(
            name = "player_release",
            detail = "asset=${resolvedTag ?: "-"}",
        )
        stallDurationMs?.let { duration ->
            emitStallBundle(
                durationMs = duration,
                positionMs = safePos,
                ownerTag = resolvedTag,
                telemetry = telemetrySnapshot,
            )
        }
    }

    /** 返回精简状态摘要（`<= 256` 字符）；进程尚无任何播放器活动时返回 null。 */
    fun latestSnapshot(): String? = synchronized(lock) {
        if (!hasActivity) return null
        val surfaceVal = if (surfaceAttached) "attached" else "detached"
        buildString {
            append("state=").append(playbackState)
            append(" pos=").append(positionMs).append("ms")
            append(" surface=").append(surfaceVal)
            append(" fs=").append(fullscreen)
            append(" playing=").append(isPlaying)
            append(" pwr=").append(playWhenReady)
            append(" frame=").append(if (firstFrameRendered) 1 else 0)
            surfaceHost?.let { append(" host=").append(it) }
            lastErrorCode?.let { append(" err=").append(it) }
            ownerTag?.let { append(" asset=").append(it) }
        }.take(MAX_PLAYER_STATE_LENGTH)
    }

    fun recentBreadcrumbs(): List<String> = synchronized(lock) {
        breadcrumbs.toList()
    }

    fun recentBreadcrumbsSummary(maxChars: Int = DEFAULT_TRAIL_MAX_CHARS): String = synchronized(lock) {
        if (breadcrumbs.isEmpty()) return ""
        val joined = breadcrumbs.joinToString(" -> ")
        if (joined.length <= maxChars) joined else joined.takeLast(maxChars)
    }

    private fun cancelStallTimerLocked(): Job? {
        stallTimerGeneration += 1L
        return stallTimerJob.also { stallTimerJob = null }
    }

    private fun armStallTimerLocked(expectedGeneration: Long, startedAtMs: Long) {
        val scope = stallTimerScope ?: return
        stallTimerJob = scope.launch {
            delay(stallThresholdMs)
            val fired = synchronized(lock) {
                if (stallTimerGeneration != expectedGeneration) return@synchronized null
                stallTimerJob = null
                if (playbackState != STATE_BUFFERING || !playWhenReady || stallReportedForCurrentBuffer) {
                    return@synchronized null
                }
                stallReportedForCurrentBuffer = true
                val started = bufferingStartedAtMs ?: startedAtMs
                val elapsed = (clockMs() - started).coerceAtLeast(stallThresholdMs)
                StallSnapshot(
                    durationMs = elapsed,
                    positionMs = positionMs,
                    ownerTag = ownerTag,
                    telemetry = lastTelemetry,
                )
            }
            fired?.let { snap ->
                emitStallBundle(
                    durationMs = snap.durationMs,
                    positionMs = snap.positionMs,
                    ownerTag = snap.ownerTag,
                    telemetry = snap.telemetry,
                )
            }
        }
    }

    private fun consumeStallLocked(nowMs: Long): Long? {
        val started = bufferingStartedAtMs ?: return null
        val alreadyReported = stallReportedForCurrentBuffer
        bufferingStartedAtMs = null
        stallReportedForCurrentBuffer = false
        if (alreadyReported) return null
        val elapsed = (nowMs - started).coerceAtLeast(0L)
        return elapsed.takeIf { it >= stallThresholdMs }
    }

    private fun emitStallBundle(
        durationMs: Long,
        positionMs: Long,
        ownerTag: String?,
        telemetry: String?,
    ) {
        recordTimelineEvent(
            name = "buffer_stall",
            durationMs = durationMs,
            level = DiagnosticTimelineBuffer.LEVEL_WARN,
            detail = appendTelemetry(
                "durationMs=$durationMs pos=${positionMs}ms asset=${ownerTag ?: "-"}",
                telemetry,
            ),
        )
        bundleManager?.triggerBundle(
            trigger = DiagnosticTrigger.PLAYER_STALL,
            summary = appendTelemetry(
                "Player buffering stall durationMs=$durationMs pos=${positionMs}ms",
                telemetry,
            ),
            fingerprint = "player_stall:${ownerTag.orEmpty()}",
        )
    }

    private fun emitRebufferBurstBundle(
        count: Int,
        positionMs: Long,
        ownerTag: String?,
        telemetry: String?,
    ) {
        recordTimelineEvent(
            name = "player_rebuffer_burst",
            level = DiagnosticTimelineBuffer.LEVEL_WARN,
            detail = appendTelemetry(
                "count=$count windowMs=$REBUFFER_BURST_WINDOW_MS pos=${positionMs}ms asset=${ownerTag ?: "-"}",
                telemetry,
            ),
        )
        bundleManager?.triggerBundle(
            trigger = DiagnosticTrigger.PLAYER_STALL,
            summary = appendTelemetry(
                "Player rebuffer burst count=$count/${REBUFFER_BURST_WINDOW_MS / 1_000L}s pos=${positionMs}ms",
                telemetry,
            ),
            fingerprint = "player_rebuffer_burst:${ownerTag.orEmpty()}",
        )
    }

    private fun sanitizeTelemetry(raw: String?): String? =
        raw?.trim()
            ?.takeIf { it.isNotEmpty() }
            ?.let { ClientLogRedactor.redact(it).take(MAX_TELEMETRY_CHARS) }

    private fun appendTelemetry(base: String, telemetry: String?): String =
        if (telemetry.isNullOrEmpty()) base else "$base $telemetry"

    private data class StallSnapshot(
        val durationMs: Long,
        val positionMs: Long,
        val ownerTag: String?,
        val telemetry: String?,
    )

    private fun recordTimelineEvent(
        name: String,
        durationMs: Long? = null,
        level: String = DiagnosticTimelineBuffer.LEVEL_INFO,
        detail: String? = null,
    ) {
        timelineBuffer?.record(
            kind = DiagnosticTimelineBuffer.KIND_PLAYER,
            name = name,
            durationMs = durationMs,
            level = level,
            detail = detail,
        )
    }

    private fun pushLocked(event: String) {
        hasActivity = true
        breadcrumbs.addLast(event)
        while (breadcrumbs.size > MAX_BREADCRUMBS) {
            breadcrumbs.removeFirst()
        }
    }

    companion object {
        const val MAX_BREADCRUMBS = 20
        const val MAX_PLAYER_STATE_LENGTH = 256
        const val STALL_TRIGGER_THRESHOLD_MS = 3_000L
        const val REBUFFER_BURST_WINDOW_MS = 60_000L
        const val REBUFFER_BURST_THRESHOLD = 2
        private const val MAX_REBUFFER_TIMESTAMPS = 16
        private const val STATE_BUFFERING = "BUFFERING"
        private const val MAX_OWNER_TAG_CHARS = 24
        private const val MAX_SEEK_REASON_CHARS = 24
        private const val MAX_TELEMETRY_CHARS = 160
        private const val DEFAULT_TRAIL_MAX_CHARS = 200
    }
}
