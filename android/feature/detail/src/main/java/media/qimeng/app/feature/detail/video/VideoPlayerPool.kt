package media.qimeng.app.feature.detail.video

import android.content.ComponentCallbacks2
import android.content.Context
import android.content.res.Configuration
import android.os.Handler
import android.os.Looper
import android.util.Log
import androidx.media3.common.AudioAttributes
import androidx.media3.common.C
import androidx.media3.common.MediaItem
import androidx.media3.common.PlaybackException
import androidx.media3.common.PlaybackParameters
import androidx.media3.common.Player
import androidx.media3.common.TrackSelectionParameters
import androidx.media3.common.util.UnstableApi
import androidx.media3.datasource.DefaultDataSource
import androidx.media3.exoplayer.ExoPlayer
import androidx.media3.exoplayer.SeekParameters
import androidx.media3.exoplayer.source.MediaSource
import androidx.media3.exoplayer.source.preload.DefaultPreloadManager
import androidx.media3.exoplayer.source.preload.TargetPreloadStatusControl
import dagger.hilt.android.qualifiers.ApplicationContext
import javax.inject.Inject
import javax.inject.Singleton
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.launch
import kotlinx.coroutines.withContext
import media.qimeng.app.core.data.coil.SignedMediaCacheKeys
import media.qimeng.app.core.data.diagnostics.ClientLogLevel
import media.qimeng.app.core.data.diagnostics.ClientLogRecorder
import media.qimeng.app.core.data.diagnostics.PlayerBreadcrumbTracker
import media.qimeng.app.core.data.prefetch.BandwidthTier
import media.qimeng.app.core.data.prefetch.MemoryPressure
import media.qimeng.app.core.data.prefetch.SchedulingLane
import media.qimeng.app.core.data.prefetch.SchedulingLaneCoordinator
import media.qimeng.app.core.data.prefetch.SchedulingSignals
import media.qimeng.app.core.model.DetailSubtitle
import media.qimeng.app.core.model.SubtitleFormat
import media.qimeng.app.core.network.di.ApplicationScope
import media.qimeng.app.core.network.di.VideoStreamClient
import okhttp3.OkHttpClient

/** logcat TAG（3c 验收文本证据：STATE_IDLE/BUFFERING/READY/ENDED 每次迁移各一行） */
private const val VIDEO_LOG_TAG = "QimengVideo"

/** 海报态 `DefaultPreloadManager` 内存预解复用窗口时长（2 秒进 SampleQueue，严禁写盘/不建 MediaCodec）。 */
internal const val POSTER_PRELOAD_DURATION_MS = 2_000L

/** 稳定媒体比较键：剥离每次列表/详情 SWR 刷新轮换的 HMAC `exp`/`sig`，保留路径与表示版本 `v`。 */
internal fun stableMediaPreloadKey(url: String): String =
    SignedMediaCacheKeys.stableKey(url) ?: url

private data class SubtitlePreloadKey(
    val lang: String,
    val format: SubtitleFormat,
    val label: String,
    val isDefault: Boolean,
    val stableUrl: String,
)

private fun subtitlePreloadKeys(subtitles: List<DetailSubtitle>): List<SubtitlePreloadKey> =
    subtitles.map { sub ->
        SubtitlePreloadKey(
            lang = sub.lang,
            format = sub.format,
            label = sub.label,
            isDefault = sub.isDefault,
            stableUrl = stableMediaPreloadKey(sub.url),
        )
    }

/**
 * 纯函数门控：仅在内存充裕（`NORMAL`）、非弱网（非 `SLOW`）、非计费网络且当前无活跃在播宿主时，
 * 才允许海报态触发 `DefaultPreloadManager` 内存预解复用。
 */
internal fun shouldPreloadPosterVideo(
    memoryPressure: MemoryPressure,
    bandwidthTier: BandwidthTier,
    isMeteredNetwork: Boolean,
    hasActivePlayerOwner: Boolean,
): Boolean =
    memoryPressure == MemoryPressure.NORMAL &&
        bandwidthTier != BandwidthTier.SLOW &&
        !isMeteredNetwork &&
        !hasActivePlayerOwner

/**
 * 纯 JVM 海报态视频预解复用状态跟踪器（单槽位，全部变更在主线程调用）：
 * - 同一时刻仅跟踪 1 个当前海报页目标（rankingData = 0），切视频或更新参数先 `reset()` 清理旧项；
 * - 按剥离 `exp`/`sig` 的稳定键比对 `(uri, subtitles)`，避免 SWR 后台刷新轮换签名导致无谓 `reset()` 与重拉；
 * - 起播命中稳定键 `(uri, subtitles)` 后标记 `consumedByPlayer = true`，避免海报离场 `cancelForOwner` 误杀在播源；
 * - 归还池/内存压力/离页未消费时确定性回调 `reset()` 释放 `PreloadMediaSource` 内存样本队列。
 */
internal class PosterPreloadTracker<M : Any> {
    var activeOwnerId: String? = null
        private set

    var activeUri: String? = null
        private set

    private var activeUriKey: String? = null

    private var activeSubtitleKeys: List<SubtitlePreloadKey> = emptyList()

    var activeMediaItem: M? = null
        private set

    var targetStartPositionMs: Long = 0L
        private set

    var isConsumedByPlayer: Boolean = false
        private set

    val hasActivePreload: Boolean
        get() = activeMediaItem != null

    fun beginPreload(
        ownerId: String,
        uri: String,
        subtitles: List<DetailSubtitle>,
        startPositionMs: Long,
        createMediaItem: () -> M,
        onResetPrevious: () -> Unit,
        onAddAndInvalidate: (M) -> Unit,
    ): Boolean {
        val safeStartMs = startPositionMs.coerceAtLeast(0L)
        val uriKey = stableMediaPreloadKey(uri)
        val subKeys = subtitlePreloadKeys(subtitles)
        if (activeMediaItem != null &&
            !isConsumedByPlayer &&
            activeOwnerId == ownerId &&
            activeUriKey == uriKey &&
            activeSubtitleKeys == subKeys &&
            targetStartPositionMs == safeStartMs
        ) {
            return false
        }
        if (activeMediaItem != null) {
            onResetPrevious()
        }
        val mediaItem = createMediaItem()
        activeOwnerId = ownerId
        activeUri = uri
        activeUriKey = uriKey
        activeSubtitleKeys = subKeys
        activeMediaItem = mediaItem
        targetStartPositionMs = safeStartMs
        isConsumedByPlayer = false
        onAddAndInvalidate(mediaItem)
        return true
    }

    /**
     * 供 `TargetPreloadStatusControl.getTargetPreloadStatus(rankingData)` 查询目标起播位置：
     * 仅距离为 0、存在未消费预加载项且通过门控时返回目标 `startPositionMs`，否则返回 `null`（即 `NOT_PRELOADED`）。
     */
    fun targetStartPositionIfAllowed(
        rankingData: Int,
        memoryPressure: MemoryPressure,
        bandwidthTier: BandwidthTier,
        isMeteredNetwork: Boolean,
        hasActivePlayerOwner: Boolean,
    ): Long? {
        if (rankingData != 0 || activeMediaItem == null || isConsumedByPlayer) return null
        if (!shouldPreloadPosterVideo(memoryPressure, bandwidthTier, isMeteredNetwork, hasActivePlayerOwner)) {
            return null
        }
        return targetStartPositionMs
    }

    /**
     * 起播消费已预解复用的 `MediaSource`：
     * - 命中同源稳定键 `(uri, subtitles)` 且返回非空 `MediaSource` 时置 `isConsumedByPlayer = true` 直接秒开；
     * - 若持有的是其他未消费视频源，先回调 [onDiscardUnrelated] 清空防泄漏。
     */
    fun <S : Any> consumeForPlayback(
        uri: String,
        subtitles: List<DetailSubtitle>,
        getMediaSource: (M) -> S?,
        onDiscardUnrelated: () -> Unit,
    ): S? {
        val item = activeMediaItem ?: return null
        if (isConsumedByPlayer) return null
        val uriKey = stableMediaPreloadKey(uri)
        val subKeys = subtitlePreloadKeys(subtitles)
        if (activeUriKey == uriKey && activeSubtitleKeys == subKeys) {
            val source = getMediaSource(item)
            if (source != null) {
                isConsumedByPlayer = true
                return source
            }
        }
        clearStateOnly()
        onDiscardUnrelated()
        return null
    }

    /** 宿主离页或切视频取消海报预加载：若已被播放器消费则保留给播放周期管理，绝不误杀在播流。 */
    fun cancelForOwner(ownerId: String, onReset: () -> Unit): Boolean {
        if (activeOwnerId != ownerId || isConsumedByPlayer || activeMediaItem == null) {
            return false
        }
        clearStateOnly()
        onReset()
        return true
    }

    /** 收到 `onTrimMemory` 或非 `NORMAL` 内存压力时立即清空未消费预加载项，绝不伤活跃播放。 */
    fun clearUnconsumed(onReset: () -> Unit): Boolean {
        if (activeMediaItem == null || isConsumedByPlayer) return false
        clearStateOnly()
        onReset()
        return true
    }

    /** 播放器复位/整池释放时彻底清空所有状态与预加载源。 */
    fun clearAll(onReset: () -> Unit) {
        val hadItem = activeMediaItem != null
        clearStateOnly()
        if (hadItem) {
            onReset()
        }
    }

    private fun clearStateOnly() {
        activeOwnerId = null
        activeUri = null
        activeUriKey = null
        activeSubtitleKeys = emptyList()
        activeMediaItem = null
        targetStartPositionMs = 0L
        isConsumedByPlayer = false
    }
}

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
 * 全局单实例 [ExoPlayer] 复用池与海报态 [DefaultPreloadManager] 协同宿主（P6.5-4c / v41）：
 * - 共享同一套 `DefaultPreloadManager.Builder` / `OkHttpStreamDataSource` / `AdaptiveVideoLoadControl`
 *   构建 `preloadManager` 与唯一 `ExoPlayer`，确保共享 `LoadControl`、`BandwidthMeter`、`TrackSelector` 与 `Looper`；
 * - 海报态零 `ExoPlayer` / 零 `MediaCodec`，在 `Lane P1` + `NORMAL` 内存 + 非 `SLOW` 弱网 + 非计费网门控下
 *   仅预解复用前 2s 入纯内存 `SampleQueue`（不落盘），点播即 `getMediaSource` 秒开；
 * - 全部 `DefaultPreloadManager` 调用严格收口至主线程；离页/切视频/`onTrimMemory`/非 `NORMAL` 内存压力/闲置释放即时清理，零泄漏。
 */
@Singleton
class VideoPlayerPool @Inject constructor(
    @ApplicationContext context: Context,
    @VideoStreamClient private val videoOkHttpClient: OkHttpClient,
    private val videoHeadPrefetchCache: VideoHeadPrefetchCache,
    private val schedulingSignals: SchedulingSignals,
    private val laneCoordinator: SchedulingLaneCoordinator,
    @ApplicationScope appScope: CoroutineScope,
    private val clientLogRecorder: ClientLogRecorder,
    private val playerBreadcrumbs: PlayerBreadcrumbTracker,
) {
    @androidx.annotation.OptIn(UnstableApi::class)
    private class PreloadRuntime(
        val builder: DefaultPreloadManager.Builder,
        val preloadManager: DefaultPreloadManager,
        val loadControl: AdaptiveVideoLoadControl,
    )

    private val appContext: Context = context.applicationContext
    private val mainHandler = Handler(Looper.getMainLooper())
    private val bufferPolicy = AdaptiveVideoBufferPolicy {
        schedulingSignals.currentSnapshot().bandwidthTier
    }
    private val rebufferDetector = RebufferDetector()
    private val posterPreloadTracker = PosterPreloadTracker<MediaItem>()

    private var preloadRuntime: PreloadRuntime? = null
    private var pendingPreloadOnlyReleaseTask: Runnable? = null

    @Volatile
    private var lastRebufferReportAtMs = 0L

    @Volatile
    private var defaultTrackSelectionParameters: TrackSelectionParameters? = null

    private val core: VideoPlayerPoolCore<ExoPlayer> = VideoPlayerPoolCore(
        idleTimeoutMs = VideoPlayerPoolCore.DEFAULT_IDLE_TIMEOUT_MS,
        createPlayer = ::createSingletonPlayer,
        resetForReuse = ::resetPlayerForPool,
        releasePlayer = { player ->
            player.release()
            releasePreloadRuntimeOnMain()
        },
        scheduleIdleRelease = { delayMs, action ->
            val task = Runnable { action() }
            mainHandler.postDelayed(task, delayMs)
            val cancel: () -> Unit = { mainHandler.removeCallbacks(task) }
            cancel
        },
    )

    private val memoryCallbacks = object : ComponentCallbacks2 {
        override fun onTrimMemory(level: Int) {
            runOnMain {
                core.onTrimMemory(level)
                if (VideoPlayerPoolCore.shouldReleaseIdleOnTrimMemory(level)) {
                    clearUnconsumedPreloadOnMain(releaseIfNoPlayer = true)
                }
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
        appScope.launch {
            schedulingSignals.snapshot.collect { snap ->
                if (snap.memoryPressure != MemoryPressure.NORMAL) {
                    runOnMain {
                        clearUnconsumedPreloadOnMain(releaseIfNoPlayer = true)
                    }
                }
            }
        }
    }

    internal fun acquire(ownerId: String, onPreempted: () -> Unit): ExoPlayer {
        cancelPreloadOnlyIdleReleaseOnMain()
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
     * 海报态纯内存预解复用入口（仅预解复用目标视频前 2 秒入 `SampleQueue`，严禁写盘与预建 `ExoPlayer`）：
     * 严守 `Lane P1` + `NORMAL` 内存 + 非 `SLOW` 弱网 + 非计费网 + 无活跃在播宿主门控，
     * 并在主线程执行 `DefaultPreloadManager.add(mediaItem, 0)` + `invalidate()`。
     */
    @androidx.annotation.OptIn(UnstableApi::class)
    internal suspend fun preloadPosterVideo(
        ownerId: String,
        uri: String,
        subtitles: List<DetailSubtitle> = emptyList(),
        startPositionMs: Long = 0L,
    ) {
        if (uri.isBlank()) return
        if (!isSafeToPreloadPosterNow()) return
        laneCoordinator.awaitAllowed(SchedulingLane.P1)
        if (!isSafeToPreloadPosterNow()) return

        withContext(Dispatchers.Main.immediate) {
            if (!isSafeToPreloadPosterNow()) return@withContext
            cancelPreloadOnlyIdleReleaseOnMain()
            val runtime = ensurePreloadRuntimeOnMain()
            posterPreloadTracker.beginPreload(
                ownerId = ownerId,
                uri = uri,
                subtitles = subtitles,
                startPositionMs = startPositionMs,
                createMediaItem = { buildMediaItem(uri, subtitles) },
                onResetPrevious = { runtime.preloadManager.reset() },
                onAddAndInvalidate = { item ->
                    runtime.preloadManager.add(item, 0)
                    runtime.preloadManager.setCurrentPlayingIndex(0)
                    runtime.preloadManager.invalidate()
                },
            )
        }
    }

    /** 离开详情页或切换视频时在主线程立刻取消/释放未消费的海报态预加载项。 */
    @androidx.annotation.OptIn(UnstableApi::class)
    internal fun cancelPosterPreload(ownerId: String) {
        runOnMain {
            val cleared = posterPreloadTracker.cancelForOwner(ownerId) {
                preloadRuntime?.preloadManager?.reset()
            }
            if (cleared && !core.hasInstance()) {
                schedulePreloadOnlyIdleReleaseOnMain()
            }
        }
    }

    /**
     * 在复用实例上装载新视频源（不冷销毁/重建 `MediaCodec`）：
     * 优先通过 `DefaultPreloadManager.getMediaSource(mediaItem)` 取出海报态预解复用的 `MediaSource` 秒开，
     * 未命中则回退标准 `setMediaItem`；同步重置会话重缓冲台阶、快拖态与字幕首选项。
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
        player.setScrubbingModeEnabled(false)
        player.setSeekParameters(SeekParameters.EXACT)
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
        val preloadedSource: MediaSource? = posterPreloadTracker.consumeForPlayback(
            uri = uri,
            subtitles = subtitles,
            getMediaSource = { item -> preloadRuntime?.preloadManager?.getMediaSource(item) },
            onDiscardUnrelated = { preloadRuntime?.preloadManager?.reset() },
        )
        preloadRuntime?.loadControl?.setPreloadOwnedByActivePlayback(preloadedSource != null)
        if (preloadedSource != null) {
            player.setMediaSource(preloadedSource, startPositionMs)
        } else {
            player.setMediaItem(buildMediaItem(uri, subtitles), startPositionMs)
        }
        player.prepare()
    }

    private fun isSafeToPreloadPosterNow(): Boolean {
        val snap = schedulingSignals.currentSnapshot()
        return shouldPreloadPosterVideo(
            memoryPressure = snap.memoryPressure,
            bandwidthTier = snap.bandwidthTier,
            isMeteredNetwork = laneCoordinator.isMeteredNetwork(),
            hasActivePlayerOwner = core.activeOwner() != null,
        )
    }

    private fun runOnMain(action: () -> Unit) {
        if (Looper.myLooper() == Looper.getMainLooper()) {
            action()
        } else {
            mainHandler.post(action)
        }
    }

    @androidx.annotation.OptIn(UnstableApi::class)
    private fun ensurePreloadRuntimeOnMain(): PreloadRuntime {
        preloadRuntime?.let { return it }
        val httpFactory = OkHttpStreamDataSource.Factory(
            callFactory = videoOkHttpClient,
            schedulingSignals = schedulingSignals,
            headCacheLookup = videoHeadPrefetchCache::getByUrl,
        )
        val dataSourceFactory = DefaultDataSource.Factory(appContext, httpFactory)
        val loadControl = AdaptiveVideoLoadControl(policy = bufferPolicy)
        val targetStatusControl = object : TargetPreloadStatusControl<Int, DefaultPreloadManager.PreloadStatus> {
            override fun getTargetPreloadStatus(rankingData: Int): DefaultPreloadManager.PreloadStatus {
                val snap = schedulingSignals.currentSnapshot()
                val startMs = posterPreloadTracker.targetStartPositionIfAllowed(
                    rankingData = rankingData,
                    memoryPressure = snap.memoryPressure,
                    bandwidthTier = snap.bandwidthTier,
                    isMeteredNetwork = laneCoordinator.isMeteredNetwork(),
                    hasActivePlayerOwner = core.activeOwner() != null,
                )
                return if (startMs != null) {
                    DefaultPreloadManager.PreloadStatus.specifiedRangeLoaded(startMs, POSTER_PRELOAD_DURATION_MS)
                } else {
                    DefaultPreloadManager.PreloadStatus.PRELOAD_STATUS_NOT_PRELOADED
                }
            }
        }
        val builder = DefaultPreloadManager.Builder(appContext, targetStatusControl)
            .setDataSourceFactory(dataSourceFactory)
            .setLoadControl(loadControl)
        val manager = builder.build().apply {
            setCurrentPlayingIndex(0)
        }
        return PreloadRuntime(
            builder = builder,
            preloadManager = manager,
            loadControl = loadControl,
        ).also {
            preloadRuntime = it
        }
    }

    @androidx.annotation.OptIn(UnstableApi::class)
    private fun clearUnconsumedPreloadOnMain(releaseIfNoPlayer: Boolean) {
        posterPreloadTracker.clearUnconsumed {
            preloadRuntime?.preloadManager?.reset()
        }
        if (releaseIfNoPlayer && !core.hasInstance()) {
            releasePreloadRuntimeOnMain()
        }
    }

    @androidx.annotation.OptIn(UnstableApi::class)
    private fun schedulePreloadOnlyIdleReleaseOnMain() {
        cancelPreloadOnlyIdleReleaseOnMain()
        val task = Runnable {
            pendingPreloadOnlyReleaseTask = null
            if (!core.hasInstance() && !posterPreloadTracker.hasActivePreload) {
                releasePreloadRuntimeOnMain()
            }
        }
        pendingPreloadOnlyReleaseTask = task
        mainHandler.postDelayed(task, VideoPlayerPoolCore.DEFAULT_IDLE_TIMEOUT_MS)
    }

    private fun cancelPreloadOnlyIdleReleaseOnMain() {
        pendingPreloadOnlyReleaseTask?.let { mainHandler.removeCallbacks(it) }
        pendingPreloadOnlyReleaseTask = null
    }

    @androidx.annotation.OptIn(UnstableApi::class)
    private fun releasePreloadRuntimeOnMain() {
        cancelPreloadOnlyIdleReleaseOnMain()
        val runtime = preloadRuntime
        preloadRuntime = null
        runtime?.loadControl?.setPreloadOwnedByActivePlayback(false)
        posterPreloadTracker.clearAll { runtime?.preloadManager?.reset() }
        runtime?.preloadManager?.release()
    }

    @androidx.annotation.OptIn(UnstableApi::class)
    private fun createSingletonPlayer(): ExoPlayer {
        cancelPreloadOnlyIdleReleaseOnMain()
        val runtime = ensurePreloadRuntimeOnMain()
        val exoBuilder = ExoPlayer.Builder(appContext)
            .setAudioAttributes(
                AudioAttributes.Builder()
                    .setUsage(C.USAGE_MEDIA)
                    .setContentType(C.AUDIO_CONTENT_TYPE_MOVIE)
                    .build(),
                /* handleAudioFocus = */ true,
            )

        return runtime.builder.buildExoPlayer(exoBuilder)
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
        // G8：归还或被抢占复位默认静音、1x 倍速、关闭循环、关闭快拖模式、精确 Seek 与初始选轨，杜绝跨视频状态污染
        player.volume = 0f
        player.playbackParameters = PlaybackParameters.DEFAULT
        player.repeatMode = Player.REPEAT_MODE_OFF
        player.setScrubbingModeEnabled(false)
        player.setSeekParameters(SeekParameters.EXACT)
        defaultTrackSelectionParameters?.let { defaults ->
            player.trackSelectionParameters = defaults
        }
        preloadRuntime?.loadControl?.setPreloadOwnedByActivePlayback(false)
        posterPreloadTracker.clearAll {
            preloadRuntime?.preloadManager?.reset()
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
            val telemetry = buildPlaybackTelemetry(player)
            playerBreadcrumbs.onPlaybackStateChanged(
                state = stateName,
                positionMs = posMs,
                playWhenReady = player.playWhenReady,
                isPlaying = player.isPlaying,
                telemetry = telemetry,
            )
            if (rebuffered) {
                playerBreadcrumbs.onRebuffer(posMs, telemetry = telemetry)
                val now = System.currentTimeMillis()
                if (now - lastRebufferReportAtMs >= REBUFFER_REPORT_COOLDOWN_MS) {
                    lastRebufferReportAtMs = now
                    val trail = playerBreadcrumbs.recentBreadcrumbsSummary()
                    clientLogRecorder.record(
                        level = ClientLogLevel.WARN,
                        message = buildString {
                            append("Video rebuffer pos=").append(posMs).append("ms")
                            append(" | ").append(telemetry)
                            if (trail.isNotEmpty()) append(" | trail=").append(trail)
                        },
                        page = PAGE_VIDEO,
                        category = ClientLogRecorder.CATEGORY_PLAYER,
                        playerState = playerBreadcrumbs.latestSnapshot(),
                    )
                }
            }
        }

        override fun onPlayWhenReadyChanged(playWhenReady: Boolean, reason: Int) {
            playerBreadcrumbs.onPlayWhenReadyChanged(
                playWhenReady = playWhenReady,
                positionMs = player.currentPosition,
                telemetry = buildPlaybackTelemetry(player),
            )
        }

        override fun onIsPlayingChanged(isPlaying: Boolean) {
            playerBreadcrumbs.onIsPlayingChanged(isPlaying, player.currentPosition)
        }

        override fun onRenderedFirstFrame() {
            playerBreadcrumbs.onFirstFrameRendered(player.currentPosition)
        }

        override fun onPlayerError(error: PlaybackException) {
            val posMs = player.currentPosition
            val telemetry = buildPlaybackTelemetry(player)
            playerBreadcrumbs.onPlayerError(error.errorCodeName, posMs, telemetry = telemetry)
            val trail = playerBreadcrumbs.recentBreadcrumbsSummary()
            clientLogRecorder.record(
                level = ClientLogLevel.ERROR,
                message = buildString {
                    append("PlaybackException code=").append(error.errorCodeName)
                    error.message?.takeIf { it.isNotBlank() }?.let { append(": ").append(it) }
                    append(" | ").append(telemetry)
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
                playerBreadcrumbs.onSeek(
                    fromPositionMs = oldPosition.positionMs,
                    toPositionMs = newPosition.positionMs,
                    reason = if (reason == Player.DISCONTINUITY_REASON_SEEK) "seek" else "seek_adj",
                )
            }
        }
    }

    @androidx.annotation.OptIn(UnstableApi::class)
    private fun buildPlaybackTelemetry(player: ExoPlayer): String {
        val profile = bufferPolicy.currentProfile()
        val bufferedAheadMs = (player.bufferedPosition - player.currentPosition).coerceAtLeast(0L)
        val allocatedBytes = preloadRuntime?.loadControl?.activePlaybackAllocatedBytes() ?: 0
        val snap = schedulingSignals.currentSnapshot()
        return formatPlaybackTelemetry(
            tier = profile.tier,
            bufferedAheadMs = bufferedAheadMs,
            allocatedBytes = allocatedBytes,
            targetBufferBytes = profile.targetBufferBytes,
            bandwidthTier = snap.bandwidthTier,
            ewmaBytesPerSec = snap.ewmaBytesPerSec,
        )
    }

    private fun sanitizeOwnerTag(ownerId: String): String =
        ownerId.substringBefore(':').trim().take(OWNER_TAG_MAX_CHARS)

    private companion object {
        const val PAGE_VIDEO = "detail/video"
        const val OWNER_TAG_MAX_CHARS = 24
        const val REBUFFER_REPORT_COOLDOWN_MS = 15_000L
    }
}

/** 纯函数：格式化播放器运行时脱敏遥测摘要（不含 URL/路径/凭据）。 */
internal fun formatPlaybackTelemetry(
    tier: VideoBufferTier,
    bufferedAheadMs: Long,
    allocatedBytes: Int,
    targetBufferBytes: Int,
    bandwidthTier: BandwidthTier,
    ewmaBytesPerSec: Long,
): String {
    val safeBufferedMs = bufferedAheadMs.coerceAtLeast(0L)
    val bytesPerMiB = 1024 * 1024
    val allocMb = allocatedBytes.coerceAtLeast(0) / bytesPerMiB
    val capMb = targetBufferBytes.coerceAtLeast(0) / bytesPerMiB
    val ewmaKbps = (ewmaBytesPerSec.coerceAtLeast(0L) * 8L) / 1_000L
    return "tier=$tier buf=${safeBufferedMs}ms alloc=${allocMb}/${capMb}MB bw=$bandwidthTier(${ewmaKbps}kbps)"
}

/** Player.STATE_* → 日志名（仅日志用途，不参与业务分支） */
private fun playbackStateName(state: Int): String = when (state) {
    Player.STATE_IDLE -> "IDLE"
    Player.STATE_BUFFERING -> "BUFFERING"
    Player.STATE_READY -> "READY"
    Player.STATE_ENDED -> "ENDED"
    else -> "UNKNOWN($state)"
}
