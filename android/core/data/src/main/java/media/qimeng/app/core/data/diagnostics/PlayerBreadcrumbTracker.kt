package media.qimeng.app.core.data.diagnostics

import javax.inject.Inject
import javax.inject.Singleton

/**
 * 播放器诊断面包屑跟踪器（`OBS-2` 前置取证 + `OBS-3` 客户端状态上下文）：
 * - 轻量线程安全、纯内存有界环形缓冲区（最近 [MAX_BREADCRUMBS] 条事件）；
 * - 仅记录脱敏状态摘要（播放态/进度毫秒/surface 附着/全屏/首帧/重缓冲/错误码），
 *   绝不记录签名 URL、文件绝对路径或用户凭据；
 * - 供 `MainThreadWatchdog`、崩溃处理器与 `VideoPlayerPool`/`VideoStage` 关联上下文。
 */
@Singleton
class PlayerBreadcrumbTracker @Inject constructor() {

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
    private val breadcrumbs = ArrayDeque<String>()

    fun onAcquire(assetTag: String) {
        val cleanTag = assetTag.trim().take(MAX_OWNER_TAG_CHARS).ifEmpty { null }
        synchronized(lock) {
            ownerTag = cleanTag
            firstFrameRendered = false
            lastErrorCode = null
            pushLocked("acquire(${cleanTag ?: "unknown"})")
        }
    }

    fun onPrepare(startPositionMs: Long, subtitleCount: Int = 0) {
        val safePos = startPositionMs.coerceAtLeast(0L)
        synchronized(lock) {
            positionMs = safePos
            firstFrameRendered = false
            lastErrorCode = null
            pushLocked("prepare(pos=${safePos}ms,subs=$subtitleCount)")
        }
    }

    fun onPlaybackStateChanged(
        state: String,
        positionMs: Long,
        playWhenReady: Boolean,
        isPlaying: Boolean,
    ) {
        val cleanState = state.trim().take(16).ifEmpty { "UNKNOWN" }
        val safePos = positionMs.coerceAtLeast(0L)
        synchronized(lock) {
            playbackState = cleanState
            this.positionMs = safePos
            this.playWhenReady = playWhenReady
            this.isPlaying = isPlaying
            pushLocked("state=$cleanState(${safePos}ms)")
        }
    }

    fun onIsPlayingChanged(isPlaying: Boolean, positionMs: Long) {
        val safePos = positionMs.coerceAtLeast(0L)
        synchronized(lock) {
            this.isPlaying = isPlaying
            this.positionMs = safePos
            pushLocked("playing=$isPlaying(${safePos}ms)")
        }
    }

    fun onFirstFrameRendered(positionMs: Long) {
        val safePos = positionMs.coerceAtLeast(0L)
        synchronized(lock) {
            firstFrameRendered = true
            this.positionMs = safePos
            pushLocked("firstFrame(${safePos}ms)")
        }
    }

    fun onSurfaceChanged(attached: Boolean, host: String = "stage") {
        val cleanHost = host.trim().take(16).ifEmpty { "stage" }
        synchronized(lock) {
            surfaceAttached = attached
            surfaceHost = cleanHost
            pushLocked("surface=${if (attached) "attached" else "detached"}($cleanHost)")
        }
    }

    fun onFullscreenChanged(fullscreen: Boolean) {
        synchronized(lock) {
            this.fullscreen = fullscreen
            pushLocked("fs=$fullscreen")
        }
    }

    fun onRebuffer(positionMs: Long) {
        val safePos = positionMs.coerceAtLeast(0L)
        synchronized(lock) {
            this.positionMs = safePos
            pushLocked("rebuffer(${safePos}ms)")
        }
    }

    fun onPreempted(assetTag: String? = null) {
        synchronized(lock) {
            isPlaying = false
            playWhenReady = false
            surfaceAttached = false
            pushLocked("preempted(${assetTag?.take(MAX_OWNER_TAG_CHARS) ?: ownerTag ?: "-"})")
        }
    }

    fun onPlayerError(errorCode: String, positionMs: Long) {
        val cleanCode = errorCode.trim().take(48).ifEmpty { "UNKNOWN_ERROR" }
        val safePos = positionMs.coerceAtLeast(0L)
        synchronized(lock) {
            lastErrorCode = cleanCode
            isPlaying = false
            this.positionMs = safePos
            pushLocked("error=$cleanCode(${safePos}ms)")
        }
    }

    fun onRelease(assetTag: String? = null) {
        synchronized(lock) {
            playbackState = "IDLE"
            isPlaying = false
            playWhenReady = false
            surfaceAttached = false
            fullscreen = false
            pushLocked("release(${assetTag?.take(MAX_OWNER_TAG_CHARS) ?: ownerTag ?: "-"})")
            ownerTag = null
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
        private const val MAX_OWNER_TAG_CHARS = 24
        private const val DEFAULT_TRAIL_MAX_CHARS = 200
    }
}
