package media.qimeng.app.core.data.diagnostics

import javax.inject.Inject
import javax.inject.Singleton

/**
 * 播放器诊断面包屑跟踪器（`OBS-2` 前置取证 + `OBS-3` 客户端状态上下文 + `BL-DIAG-1` 时间线接线）：
 * - 轻量线程安全、纯内存有界环形缓冲区（最近 [MAX_BREADCRUMBS] 条事件）；
 * - 仅记录脱敏状态摘要（播放态/进度毫秒/surface 附着/全屏/首帧/重缓冲/错误码），
 *   绝不记录签名 URL、文件绝对路径或用户凭据；
 * - 同步写入 [DiagnosticTimelineBuffer]，并在缓冲停顿超 [STALL_TRIGGER_THRESHOLD_MS]（3000ms）
 *   或播放器报错时自动触发 `PLAYER_STALL` / `PLAYER_ERROR` 诊断包。
 */
@Singleton
class PlayerBreadcrumbTracker internal constructor(
    private val timelineBuffer: DiagnosticTimelineBuffer?,
    private val bundleManager: DiagnosticBundleManager?,
    private val clockMs: () -> Long,
    private val stallThresholdMs: Long = STALL_TRIGGER_THRESHOLD_MS,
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
    )

    /** 兼容既有无参纯 JVM 测试构造。 */
    constructor() : this(
        timelineBuffer = null,
        bundleManager = null,
        clockMs = System::currentTimeMillis,
        stallThresholdMs = STALL_TRIGGER_THRESHOLD_MS,
    )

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
    private val breadcrumbs = ArrayDeque<String>()

    fun onAcquire(assetTag: String) {
        val cleanTag = assetTag.trim().take(MAX_OWNER_TAG_CHARS).ifEmpty { null }
        synchronized(lock) {
            ownerTag = cleanTag
            firstFrameRendered = false
            lastErrorCode = null
            bufferingStartedAtMs = null
            stallReportedForCurrentBuffer = false
            pushLocked("acquire(${cleanTag ?: "unknown"})")
        }
        recordTimelineEvent(
            name = "player_acquire",
            detail = "asset=${cleanTag ?: "unknown"}",
        )
    }

    fun onPrepare(startPositionMs: Long, subtitleCount: Int = 0) {
        val safePos = startPositionMs.coerceAtLeast(0L)
        synchronized(lock) {
            positionMs = safePos
            firstFrameRendered = false
            lastErrorCode = null
            bufferingStartedAtMs = null
            stallReportedForCurrentBuffer = false
            pushLocked("prepare(pos=${safePos}ms,subs=$subtitleCount)")
        }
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
    ) {
        val cleanState = state.trim().take(16).ifEmpty { "UNKNOWN" }
        val safePos = positionMs.coerceAtLeast(0L)
        val now = clockMs()
        var stallDurationMs: Long? = null
        var ownerSnapshot: String? = null
        synchronized(lock) {
            playbackState = cleanState
            this.positionMs = safePos
            this.playWhenReady = playWhenReady
            this.isPlaying = isPlaying
            ownerSnapshot = ownerTag
            if (cleanState == STATE_BUFFERING && playWhenReady) {
                if (bufferingStartedAtMs == null) {
                    bufferingStartedAtMs = now
                    stallReportedForCurrentBuffer = false
                }
            } else {
                stallDurationMs = consumeStallLocked(now)
            }
            pushLocked("state=$cleanState(${safePos}ms)")
        }
        recordTimelineEvent(
            name = "player_state",
            detail = "state=$cleanState pos=${safePos}ms pwr=$playWhenReady playing=$isPlaying",
        )
        stallDurationMs?.let { duration ->
            emitStallBundle(durationMs = duration, positionMs = safePos, ownerTag = ownerSnapshot)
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
        synchronized(lock) {
            firstFrameRendered = true
            this.positionMs = safePos
            ownerSnapshot = ownerTag
            stallDurationMs = consumeStallLocked(now)
            pushLocked("firstFrame(${safePos}ms)")
        }
        recordTimelineEvent(
            name = "player_first_frame",
            detail = "pos=${safePos}ms",
        )
        stallDurationMs?.let { duration ->
            emitStallBundle(durationMs = duration, positionMs = safePos, ownerTag = ownerSnapshot)
        }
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

    fun onRebuffer(positionMs: Long) {
        val safePos = positionMs.coerceAtLeast(0L)
        val now = clockMs()
        var ongoingStallMs: Long? = null
        var ownerSnapshot: String? = null
        synchronized(lock) {
            this.positionMs = safePos
            ownerSnapshot = ownerTag
            val started = bufferingStartedAtMs
            if (started != null && !stallReportedForCurrentBuffer) {
                val elapsed = (now - started).coerceAtLeast(0L)
                if (elapsed >= stallThresholdMs) {
                    stallReportedForCurrentBuffer = true
                    ongoingStallMs = elapsed
                }
            }
            pushLocked("rebuffer(${safePos}ms)")
        }
        recordTimelineEvent(
            name = "player_rebuffer",
            level = DiagnosticTimelineBuffer.LEVEL_WARN,
            detail = "pos=${safePos}ms",
        )
        ongoingStallMs?.let { duration ->
            emitStallBundle(durationMs = duration, positionMs = safePos, ownerTag = ownerSnapshot)
        }
    }

    fun onPreempted(assetTag: String? = null) {
        val resolvedTag: String?
        synchronized(lock) {
            isPlaying = false
            playWhenReady = false
            surfaceAttached = false
            bufferingStartedAtMs = null
            stallReportedForCurrentBuffer = false
            resolvedTag = assetTag?.take(MAX_OWNER_TAG_CHARS) ?: ownerTag
            pushLocked("preempted(${resolvedTag ?: "-"})")
        }
        recordTimelineEvent(
            name = "player_preempted",
            level = DiagnosticTimelineBuffer.LEVEL_INFO,
            detail = "asset=${resolvedTag ?: "-"}",
        )
    }

    fun onPlayerError(errorCode: String, positionMs: Long) {
        val cleanCode = errorCode.trim().take(48).ifEmpty { "UNKNOWN_ERROR" }
        val safePos = positionMs.coerceAtLeast(0L)
        val ownerSnapshot: String?
        synchronized(lock) {
            lastErrorCode = cleanCode
            isPlaying = false
            this.positionMs = safePos
            bufferingStartedAtMs = null
            stallReportedForCurrentBuffer = false
            ownerSnapshot = ownerTag
            pushLocked("error=$cleanCode(${safePos}ms)")
        }
        recordTimelineEvent(
            name = "player_error",
            level = DiagnosticTimelineBuffer.LEVEL_ERROR,
            detail = "code=$cleanCode pos=${safePos}ms asset=${ownerSnapshot ?: "-"}",
        )
        bundleManager?.triggerBundle(
            trigger = DiagnosticTrigger.PLAYER_ERROR,
            summary = "Player error code=$cleanCode pos=${safePos}ms",
            fingerprint = "player_error:$cleanCode",
        )
    }

    fun onRelease(assetTag: String? = null) {
        val now = clockMs()
        val resolvedTag: String?
        val safePos: Long
        var stallDurationMs: Long? = null
        synchronized(lock) {
            resolvedTag = assetTag?.take(MAX_OWNER_TAG_CHARS) ?: ownerTag
            safePos = positionMs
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
            pushLocked("release(${resolvedTag ?: "-"})")
            ownerTag = null
        }
        recordTimelineEvent(
            name = "player_release",
            detail = "asset=${resolvedTag ?: "-"}",
        )
        stallDurationMs?.let { duration ->
            emitStallBundle(durationMs = duration, positionMs = safePos, ownerTag = resolvedTag)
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

    private fun consumeStallLocked(nowMs: Long): Long? {
        val started = bufferingStartedAtMs ?: return null
        val alreadyReported = stallReportedForCurrentBuffer
        bufferingStartedAtMs = null
        stallReportedForCurrentBuffer = false
        if (alreadyReported) return null
        val elapsed = (nowMs - started).coerceAtLeast(0L)
        return elapsed.takeIf { it >= stallThresholdMs }
    }

    private fun emitStallBundle(durationMs: Long, positionMs: Long, ownerTag: String?) {
        recordTimelineEvent(
            name = "buffer_stall",
            durationMs = durationMs,
            level = DiagnosticTimelineBuffer.LEVEL_WARN,
            detail = "durationMs=$durationMs pos=${positionMs}ms asset=${ownerTag ?: "-"}",
        )
        bundleManager?.triggerBundle(
            trigger = DiagnosticTrigger.PLAYER_STALL,
            summary = "Player buffering stall durationMs=$durationMs pos=${positionMs}ms",
            fingerprint = "player_stall:${ownerTag.orEmpty()}",
        )
    }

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
        private const val STATE_BUFFERING = "BUFFERING"
        private const val MAX_OWNER_TAG_CHARS = 24
        private const val DEFAULT_TRAIL_MAX_CHARS = 200
    }
}
