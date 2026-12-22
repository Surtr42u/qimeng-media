package media.qimeng.app.feature.detail.video

import android.content.ComponentCallbacks2
import android.content.Context
import android.content.res.Configuration
import android.os.Handler
import android.os.Looper
import android.util.Log
import androidx.media3.common.AudioAttributes
import androidx.media3.common.C
import androidx.media3.common.PlaybackException
import androidx.media3.common.PlaybackParameters
import androidx.media3.common.Player
import androidx.media3.common.TrackSelectionParameters
import androidx.media3.common.util.UnstableApi
import androidx.media3.datasource.DefaultDataSource
import androidx.media3.exoplayer.ExoPlayer
import androidx.media3.exoplayer.SeekParameters
import androidx.media3.exoplayer.source.DefaultMediaSourceFactory
import dagger.hilt.android.qualifiers.ApplicationContext
import javax.inject.Inject
import javax.inject.Singleton
import media.qimeng.app.core.data.diagnostics.ClientLogLevel
import media.qimeng.app.core.data.diagnostics.ClientLogRecorder
import media.qimeng.app.core.data.diagnostics.PlayerBreadcrumbTracker
import media.qimeng.app.core.data.prefetch.SchedulingSignals
import media.qimeng.app.core.model.DetailSubtitle
import media.qimeng.app.core.network.di.VideoStreamClient
import okhttp3.OkHttpClient

/** logcat TAG（3c 验收文本证据：STATE_IDLE/BUFFERING/READY/ENDED 每次迁移各一行） */
private const val VIDEO_LOG_TAG = "QimengVideo"

/**
 * 纯 JVM 单实例视频播放器复用池状态核（P6.5-4c / D-23 #4 / 根因 #4）：
 * - 全局至多维护 1 个播放器实例，严禁海报态预建；
 * - 同一宿主重复借用保留同源进度（`exitToChromeBrowseMode` 续播语义）；
 * - 不同宿主抢占时先回调旧宿主解绑、再干净复位（`stop + clearMediaItems + clearVideoSurface`）后移交；
 * - 离页归还启动闲置超时计时器自动 `release()`；`onTrimMemory` 仅释放空闲池内实例，绝不误杀在播宿主。
 */
internal class VideoPlayerPoolCore<P : Any>(
    private val idleTimeoutMs: Long = DEFAULT_IDLE_TIMEOUT_MS,
    private val createPlayer: () -> P,
    private val resetForReuse: (P) -> Unit,
    private val releasePlayer: (P) -> Unit,
    private val scheduleIdleRelease: (delayMs: Long, action: () -> Unit) -> () -> Unit,
) {
    private val lock = Any()
    private var pooledPlayer: P? = null
    private var activeOwnerId: String? = null
    private var activePreemptCallback: (() -> Unit)? = null
    private var cancelIdleTimer: (() -> Unit)? = null

    fun acquire(ownerId: String, onPreempted: () -> Unit = {}): P {
        val prevCallbackToNotify: (() -> Unit)?
        val player: P
        var shouldResetBeforeHandover = false

        synchronized(lock) {
            cancelIdleTimer?.invoke()
            cancelIdleTimer = null

            val existing = pooledPlayer
            if (existing == null) {
                val created = createPlayer()
                pooledPlayer = created
                activeOwnerId = ownerId
                activePreemptCallback = onPreempted
                return created
            }

            if (activeOwnerId == ownerId) {
                activePreemptCallback = onPreempted
                return existing
            }

            prevCallbackToNotify = if (activeOwnerId != null) activePreemptCallback else null
            shouldResetBeforeHandover = activeOwnerId != null
            activeOwnerId = ownerId
            activePreemptCallback = onPreempted
            player = existing
        }

        // 先通知旧宿主摘除视图与状态，再复位播放器并移交新宿主，避免 surface 所有权竞态。
        prevCallbackToNotify?.invoke()
        if (shouldResetBeforeHandover) {
            resetForReuse(player)
        }
        return player
    }

    fun release(ownerId: String) {
        val playerToReset: P
        synchronized(lock) {
            if (activeOwnerId != ownerId) return
            activeOwnerId = null
            activePreemptCallback = null
            playerToReset = pooledPlayer ?: return
        }

        resetForReuse(playerToReset)

        synchronized(lock) {
            if (activeOwnerId == null && pooledPlayer === playerToReset) {
                cancelIdleTimer?.invoke()
                cancelIdleTimer = scheduleIdleRelease(idleTimeoutMs) {
                    releaseIfStillIdle(playerToReset)
                }
            }
        }
    }

    fun onTrimMemory(level: Int) {
        if (!shouldReleaseIdleOnTrimMemory(level)) return
        val toRelease: P?
        synchronized(lock) {
            // 仅释放空闲池内实例；当前有活跃宿主持有（含前台播停）时绝不误杀。
            if (activeOwnerId != null) return
            toRelease = pooledPlayer
            if (toRelease != null) {
                cancelIdleTimer?.invoke()
                cancelIdleTimer = null
                pooledPlayer = null
            }
        }
        if (toRelease != null) {
            releasePlayer(toRelease)
        }
    }

    fun isBorrowedBy(ownerId: String): Boolean = synchronized(lock) { activeOwnerId == ownerId }

    fun hasInstance(): Boolean = synchronized(lock) { pooledPlayer != null }

    fun activeOwner(): String? = synchronized(lock) { activeOwnerId }

    private fun releaseIfStillIdle(expectedPlayer: P) {
        val toRelease: P?
        synchronized(lock) {
            if (activeOwnerId != null || pooledPlayer !== expectedPlayer) return
            cancelIdleTimer = null
            pooledPlayer = null
            toRelease = expectedPlayer
        }
        if (toRelease != null) {
            releasePlayer(toRelease)
        }
    }

    companion object {
        const val DEFAULT_IDLE_TIMEOUT_MS = 30_000L

        @Suppress("DEPRECATION")
        fun shouldReleaseIdleOnTrimMemory(level: Int): Boolean = when (level) {
            ComponentCallbacks2.TRIM_MEMORY_UI_HIDDEN,
            ComponentCallbacks2.TRIM_MEMORY_BACKGROUND,
            ComponentCallbacks2.TRIM_MEMORY_MODERATE,
            ComponentCallbacks2.TRIM_MEMORY_RUNNING_LOW,
            ComponentCallbacks2.TRIM_MEMORY_RUNNING_CRITICAL,
            ComponentCallbacks2.TRIM_MEMORY_COMPLETE,
            -> true
            else -> false
        }
    }
}

/**
 * 全局单实例 [ExoPlayer] 复用池（P6.5-4c / D-23 #4）：
 * - 注入 `@VideoStreamClient` 共享 OkHttp 连接池与 [AdaptiveVideoLoadControl]（24~32 MiB 硬顶）；
 * - 注册应用级 [ComponentCallbacks2]，内存吃紧或退后台时主动销毁空闲实例（不伤在播实例）；
 * - 切源与复用时清理 `playWhenReady`/`MediaItem`/`Surface`/倍速/循环/默认静音与字幕首选项，防止串台。
 */
@Singleton
class VideoPlayerPool @Inject constructor(
    @ApplicationContext context: Context,
    @VideoStreamClient private val videoOkHttpClient: OkHttpClient,
    private val videoHeadPrefetchCache: VideoHeadPrefetchCache,
    private val schedulingSignals: SchedulingSignals,
    private val clientLogRecorder: ClientLogRecorder,
    private val playerBreadcrumbs: PlayerBreadcrumbTracker,
) {
    private val appContext: Context = context.applicationContext
    private val mainHandler = Handler(Looper.getMainLooper())
    private val bufferPolicy = AdaptiveVideoBufferPolicy {
        schedulingSignals.currentSnapshot().bandwidthTier
    }
    private val rebufferDetector = RebufferDetector()

    @Volatile
    private var lastRebufferReportAtMs = 0L

    @Volatile
    private var defaultTrackSelectionParameters: TrackSelectionParameters? = null

    private val core: VideoPlayerPoolCore<ExoPlayer> = VideoPlayerPoolCore(
        idleTimeoutMs = VideoPlayerPoolCore.DEFAULT_IDLE_TIMEOUT_MS,
        createPlayer = ::createSingletonPlayer,
        resetForReuse = ::resetPlayerForPool,
        releasePlayer = { it.release() },
        scheduleIdleRelease = { delayMs, action ->
            val task = Runnable { action() }
            mainHandler.postDelayed(task, delayMs)
            val cancel: () -> Unit = { mainHandler.removeCallbacks(task) }
            cancel
        },
    )

    private val memoryCallbacks = object : ComponentCallbacks2 {
        override fun onTrimMemory(level: Int) {
            if (Looper.myLooper() == Looper.getMainLooper()) {
                core.onTrimMemory(level)
            } else {
                mainHandler.post { core.onTrimMemory(level) }
            }
        }

        override fun onConfigurationChanged(newConfig: Configuration) = Unit

        @Suppress("DEPRECATION")
        override fun onLowMemory() {
            onTrimMemory(ComponentCallbacks2.TRIM_MEMORY_RUNNING_CRITICAL)
        }
    }

    init {
        appContext.registerComponentCallbacks(memoryCallbacks)
    }

    internal fun acquire(ownerId: String, onPreempted: () -> Unit): ExoPlayer {
        val player = core.acquire(ownerId, onPreempted)
        playerBreadcrumbs.onAcquire(sanitizeOwnerTag(ownerId))
        return player
    }

    internal fun release(ownerId: String) {
        val wasBorrowed = core.isBorrowedBy(ownerId)
        core.release(ownerId)
        if (wasBorrowed) {
            playerBreadcrumbs.onRelease(sanitizeOwnerTag(ownerId))
        }
    }

    internal fun isBorrowedBy(ownerId: String): Boolean = core.isBorrowedBy(ownerId)

    /**
     * 在复用实例上装载新视频源（不冷销毁/重建 `MediaCodec`）：
     * 重置会话重缓冲台阶并按当前资产字幕轨刷新 `TrackSelectionParameters`。
     */
    @androidx.annotation.OptIn(UnstableApi::class)
    internal fun prepare(
        player: ExoPlayer,
        uri: String,
        subtitles: List<DetailSubtitle> = emptyList(),
        startPositionMs: Long = 0L,
    ) {
        rebufferDetector.onNewMediaItem()
        bufferPolicy.resetSession()
        playerBreadcrumbs.onPrepare(startPositionMs = startPositionMs, subtitleCount = subtitles.size)
        val defaults = defaultTrackSelectionParameters
        val defaultSub = defaultSubtitle(subtitles)
        if (defaults != null) {
            player.trackSelectionParameters = if (defaultSub != null) {
                defaults.buildUpon()
                    .setPreferredTextLanguage(defaultSub.lang)
                    .build()
            } else {
                defaults
            }
        } else if (defaultSub != null) {
            player.trackSelectionParameters = player.trackSelectionParameters.buildUpon()
                .setPreferredTextLanguage(defaultSub.lang)
                .build()
        }
        player.setMediaItem(buildMediaItem(uri, subtitles), startPositionMs)
        player.prepare()
    }

    @androidx.annotation.OptIn(UnstableApi::class)
    private fun createSingletonPlayer(): ExoPlayer {
        val httpFactory = OkHttpStreamDataSource.Factory(
            callFactory = videoOkHttpClient,
            schedulingSignals = schedulingSignals,
            headCacheLookup = videoHeadPrefetchCache::getByUrl,
        )
        val dataSourceFactory = DefaultDataSource.Factory(appContext, httpFactory)
        val mediaSourceFactory = DefaultMediaSourceFactory(appContext)
            .setDataSourceFactory(dataSourceFactory)
        val loadControl = AdaptiveVideoLoadControl(policy = bufferPolicy)

        return ExoPlayer.Builder(appContext)
            .setMediaSourceFactory(mediaSourceFactory)
            .setLoadControl(loadControl)
            .setAudioAttributes(
                AudioAttributes.Builder()
                    .setUsage(C.USAGE_MEDIA)
                    .setContentType(C.AUDIO_CONTENT_TYPE_MOVIE)
                    .build(),
                /* handleAudioFocus = */ true,
            )
            .build()
            .also { created ->
                defaultTrackSelectionParameters = created.trackSelectionParameters
                // G8：初始默认静音（用户拍板）
                created.volume = 0f
                created.addListener(poolPlayerListener(created))
            }
    }

    @androidx.annotation.OptIn(UnstableApi::class)
    private fun resetPlayerForPool(player: ExoPlayer) {
        player.playWhenReady = false
        player.stop()
        player.clearMediaItems()
        player.clearVideoSurface()
        // G8：归还或被抢占复位默认静音、1x 倍速、关闭循环、精确 Seek 与初始选轨，杜绝跨视频状态污染
        player.volume = 0f
        player.playbackParameters = PlaybackParameters.DEFAULT
        player.repeatMode = Player.REPEAT_MODE_OFF
        player.setSeekParameters(SeekParameters.EXACT)
        defaultTrackSelectionParameters?.let { defaults ->
            player.trackSelectionParameters = defaults
        }
        rebufferDetector.onNewMediaItem()
        bufferPolicy.resetSession()
    }

    private fun poolPlayerListener(player: ExoPlayer) = object : Player.Listener {
        override fun onPlaybackStateChanged(playbackState: Int) {
            // 每次迁移一行（3c 验收靠 logcat 文本证据）
            val stateName = playbackStateName(playbackState)
            Log.i(VIDEO_LOG_TAG, "playbackState -> $stateName")
            val rebuffered = rebufferDetector.onPlaybackStateChanged(playbackState, player.playWhenReady)
            if (rebuffered) {
                bufferPolicy.onRebuffer()
            }
            val posMs = player.currentPosition
            playerBreadcrumbs.onPlaybackStateChanged(
                state = stateName,
                positionMs = posMs,
                playWhenReady = player.playWhenReady,
                isPlaying = player.isPlaying,
            )
            if (rebuffered) {
                playerBreadcrumbs.onRebuffer(posMs)
                val now = System.currentTimeMillis()
                if (now - lastRebufferReportAtMs >= REBUFFER_REPORT_COOLDOWN_MS) {
                    lastRebufferReportAtMs = now
                    val trail = playerBreadcrumbs.recentBreadcrumbsSummary()
                    clientLogRecorder.record(
                        level = ClientLogLevel.WARN,
                        message = if (trail.isEmpty()) {
                            "Video rebuffer pos=${posMs}ms"
                        } else {
                            "Video rebuffer pos=${posMs}ms | trail=$trail"
                        },
                        page = PAGE_VIDEO,
                        category = ClientLogRecorder.CATEGORY_PLAYER,
                        playerState = playerBreadcrumbs.latestSnapshot(),
                    )
                }
            }
        }

        override fun onIsPlayingChanged(isPlaying: Boolean) {
            playerBreadcrumbs.onIsPlayingChanged(isPlaying, player.currentPosition)
        }

        override fun onRenderedFirstFrame() {
            playerBreadcrumbs.onFirstFrameRendered(player.currentPosition)
        }

        override fun onPlayerError(error: PlaybackException) {
            val posMs = player.currentPosition
            playerBreadcrumbs.onPlayerError(error.errorCodeName, posMs)
            val trail = playerBreadcrumbs.recentBreadcrumbsSummary()
            clientLogRecorder.record(
                level = ClientLogLevel.ERROR,
                message = buildString {
                    append("PlaybackException code=").append(error.errorCodeName)
                    error.message?.takeIf { it.isNotBlank() }?.let { append(": ").append(it) }
                    if (trail.isNotEmpty()) append(" | trail=").append(trail)
                },
                stack = error.stackTraceToString(),
                page = PAGE_VIDEO,
                category = ClientLogRecorder.CATEGORY_PLAYER,
                playerState = playerBreadcrumbs.latestSnapshot(),
            )
        }

        override fun onPositionDiscontinuity(
            oldPosition: Player.PositionInfo,
            newPosition: Player.PositionInfo,
            reason: Int,
        ) {
            if (reason == Player.DISCONTINUITY_REASON_SEEK ||
                reason == Player.DISCONTINUITY_REASON_SEEK_ADJUSTMENT
            ) {
                rebufferDetector.onSeekDiscontinuity()
            }
        }
    }

    private fun sanitizeOwnerTag(ownerId: String): String =
        ownerId.substringBefore(':').trim().take(OWNER_TAG_MAX_CHARS)

    private companion object {
        const val PAGE_VIDEO = "detail/video"
        const val OWNER_TAG_MAX_CHARS = 24
        const val REBUFFER_REPORT_COOLDOWN_MS = 15_000L
    }
}

/** Player.STATE_* → 日志名（仅日志用途，不参与业务分支） */
private fun playbackStateName(state: Int): String = when (state) {
    Player.STATE_IDLE -> "IDLE"
    Player.STATE_BUFFERING -> "BUFFERING"
    Player.STATE_READY -> "READY"
    Player.STATE_ENDED -> "ENDED"
    else -> "UNKNOWN($state)"
}
