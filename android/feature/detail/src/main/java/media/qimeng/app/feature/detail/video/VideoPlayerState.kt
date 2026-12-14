package media.qimeng.app.feature.detail.video

import android.net.Uri
import androidx.compose.runtime.Composable
import androidx.compose.runtime.DisposableEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberUpdatedState
import androidx.compose.runtime.setValue
import androidx.compose.ui.platform.LocalContext
import androidx.lifecycle.Lifecycle
import androidx.lifecycle.LifecycleEventObserver
import androidx.lifecycle.compose.LocalLifecycleOwner
import androidx.media3.common.C
import androidx.media3.common.MediaItem
import androidx.media3.common.Player
import androidx.media3.common.util.UnstableApi
import androidx.media3.exoplayer.ExoPlayer
import dagger.hilt.android.EntryPointAccessors
import media.qimeng.app.core.data.diagnostics.PlayerBreadcrumbTracker
import media.qimeng.app.core.data.prefetch.InteractionState
import media.qimeng.app.core.data.prefetch.LaneHandle
import media.qimeng.app.core.data.prefetch.SchedulingLane
import media.qimeng.app.core.data.prefetch.SchedulingLaneCoordinator
import media.qimeng.app.core.data.prefetch.SchedulingSignals
import media.qimeng.app.core.model.DetailSubtitle

/**
 * 详情页视频播放状态持有器（P6.5-4c 复用池版）：
 * - 海报态零实例：[player] 初始为 `null`，仅点击起播时才向 [VideoPlayerPool] 借用单实例；
 * - 活跃播放态占位 `InteractionState.VIDEO_PLAYING` 与 `SchedulingLane.P0` 租约，退回海报/报错/离页立即释放；
 * - 保留同源浏览续播、`ON_PAUSE`/`ON_RESUME` 生命周期恢复、G8 默认静音及外挂字幕装配语义。
 */
@UnstableApi
internal class VideoPlayerState(
    private val ownerId: String,
    private val pool: VideoPlayerPool?,
    private val schedulingSignals: SchedulingSignals?,
    private val laneCoordinator: SchedulingLaneCoordinator?,
    internal val breadcrumbs: PlayerBreadcrumbTracker? = null,
    private val onPreempted: () -> Unit,
) {
    /** 当前借用中的 ExoPlayer；海报未起播、已归还或被其他页面抢占时为 null。 */
    var player: ExoPlayer? by mutableStateOf(null)
        private set

    /** onPause 时是否在播（onResume 恢复依据；暂停中切后台或被抢占，回来不自动起播）。 */
    private var wasPlayingOnPause = false
    private var released = false
    private var interactionAcquired = false
    private var activeLaneHandle: LaneHandle? = null

    private val interactionKey: String = "$INTERACTION_KEY_PREFIX$ownerId"

    /**
     * 点击起播入口：懒借用池内单实例，仅在非同源或处于 IDLE 时调用 `prepare`（同页退回浏览态后
     * 再点续播直接从原暂停位播放不归零）。返回是否成功获得可用播放器。
     */
    fun acquireAndPlay(
        uri: String,
        subtitles: List<DetailSubtitle> = emptyList(),
        startPositionMs: Long = 0L,
        restartFromZero: Boolean = false,
    ): Boolean {
        val poolRef = pool ?: return false
        released = false
        val acquired = poolRef.acquire(ownerId = ownerId, onPreempted = ::handlePreempted)
        player = acquired

        val currentUri = acquired.currentMediaItem?.localConfiguration?.uri?.toString()
        val sameSourcePrepared = currentUri == uri && acquired.playbackState != Player.STATE_IDLE
        if (sameSourcePrepared) {
            if (acquired.playbackState == Player.STATE_ENDED || restartFromZero) {
                acquired.seekTo(0L)
            }
        } else {
            poolRef.prepare(
                player = acquired,
                uri = uri,
                subtitles = subtitles,
                startPositionMs = if (restartFromZero) 0L else startPositionMs,
            )
        }
        acquireSchedulingLeases()
        acquired.play()
        return true
    }

    /** 同页返回退至 chrome 浏览模式：暂停并保留同源进度以便再次点击续播，立即释放 P0/交互占位。 */
    fun pauseForBrowseMode() {
        player?.pause()
        wasPlayingOnPause = false
        releaseSchedulingLeases()
    }

    /** 播放正常结束：释放活跃播放占位，避免 ENDED 静置期间持续阻塞 P1/P2/P3 预取。 */
    fun onPlaybackEnded() {
        wasPlayingOnPause = false
        releaseSchedulingLeases()
    }

    /** 视图内按钮重播/恢复播放时确保重新占位 P0 与 VIDEO_PLAYING。 */
    fun onPlaybackStarted() {
        if (player != null && pool?.isBorrowedBy(ownerId) == true) {
            acquireSchedulingLeases()
        }
    }

    /** 播放失败回退海报态：立即清除生命周期恢复记忆与调度占位。 */
    fun onPlaybackError() {
        wasPlayingOnPause = false
        releaseSchedulingLeases()
    }

    /** 生命周期 ON_PAUSE：记住播放态再暂停并释放调度占位。 */
    fun pauseForLifecycle() {
        val current = player
        wasPlayingOnPause = current?.isPlaying == true
        current?.pause()
        releaseSchedulingLeases()
    }

    /** 生命周期 ON_RESUME：仅当暂停前正在播且当前仍持有复用池所有权时才恢复。 */
    fun resumeFromLifecycle() {
        val current = player ?: return
        if (wasPlayingOnPause && pool?.isBorrowedBy(ownerId) == true) {
            acquireSchedulingLeases()
            current.play()
        }
    }

    /** 离页归还池内（幂等）：立即释放调度占位并交还 `VideoPlayerPool`（`stop + clearMediaItems + clearVideoSurface`）。 */
    fun release() {
        if (released) return
        released = true
        wasPlayingOnPause = false
        releaseSchedulingLeases()
        player = null
        pool?.release(ownerId)
    }

    private fun handlePreempted() {
        wasPlayingOnPause = false
        releaseSchedulingLeases()
        player = null
        onPreempted()
    }

    private fun acquireSchedulingLeases() {
        if (!interactionAcquired) {
            schedulingSignals?.beginInteraction(interactionKey, InteractionState.VIDEO_PLAYING)
            interactionAcquired = true
        }
        if (activeLaneHandle == null) {
            activeLaneHandle = laneCoordinator?.beginLane(SchedulingLane.P0)
        }
    }

    private fun releaseSchedulingLeases() {
        activeLaneHandle?.close()
        activeLaneHandle = null
        if (interactionAcquired) {
            schedulingSignals?.endInteraction(interactionKey)
            interactionAcquired = false
        }
    }

    private companion object {
        const val INTERACTION_KEY_PREFIX = "video-stage:"
    }
}

/**
 * 外部字幕轨装配：视频 URI + 每条字幕一个 SubtitleConfiguration。
 * 语言码直接作为轨道 language（BCP 47），zh（含 zh-Hans/zh-CN）标
 * SELECTION_FLAG_DEFAULT；签名 URL 原样使用，客户端不得改写任何参数（ADR-0002）。
 */
@UnstableApi
internal fun buildMediaItem(uri: String, subtitles: List<DetailSubtitle>): MediaItem {
    val builder = MediaItem.Builder().setUri(uri)
    if (subtitles.isNotEmpty()) {
        builder.setSubtitleConfigurations(
            subtitles.map { sub ->
                MediaItem.SubtitleConfiguration.Builder(Uri.parse(sub.url))
                    .setMimeType(subtitleMimeType(sub.format))
                    .setLanguage(sub.lang)
                    // label 来自服务端（三端统一展示；设置面板字幕轨菜单直接读 Format.label）
                    .setLabel(sub.label)
                    .setSelectionFlags(
                        if (sub.isDefault) C.SELECTION_FLAG_DEFAULT else 0,
                    )
                    .build()
            },
        )
    }
    return builder.build()
}

/**
 * remember 持有 [VideoPlayerState] 并接线生命周期与 Hilt 复用池入口：
 * 海报态不触发任何 `ExoPlayer` 创建或借用；observer 挂 `ON_PAUSE`/`ON_RESUME`，
 * 释放唯一执行点是 `DisposableEffect.onDispose`。
 */
@androidx.annotation.OptIn(UnstableApi::class)
@Composable
internal fun rememberVideoPlayerState(
    ownerId: String,
    onPreempted: () -> Unit,
): VideoPlayerState {
    val context = LocalContext.current
    val latestOnPreempted by rememberUpdatedState(onPreempted)
    val entryPoint = remember(context) {
        runCatching {
            EntryPointAccessors.fromApplication(
                context.applicationContext,
                VideoPlaybackEntryPoint::class.java,
            )
        }.getOrNull()
    }
    val state = remember(ownerId, entryPoint) {
        VideoPlayerState(
            ownerId = ownerId,
            pool = entryPoint?.videoPlayerPool(),
            schedulingSignals = entryPoint?.schedulingSignals(),
            laneCoordinator = entryPoint?.schedulingLaneCoordinator(),
            breadcrumbs = entryPoint?.playerBreadcrumbTracker(),
            onPreempted = { latestOnPreempted() },
        )
    }
    val lifecycleOwner = LocalLifecycleOwner.current
    DisposableEffect(lifecycleOwner, state) {
        val observer = LifecycleEventObserver { _, event ->
            when (event) {
                Lifecycle.Event.ON_PAUSE -> state.pauseForLifecycle()
                Lifecycle.Event.ON_RESUME -> state.resumeFromLifecycle()
                else -> Unit
            }
        }
        lifecycleOwner.lifecycle.addObserver(observer)
        onDispose {
            lifecycleOwner.lifecycle.removeObserver(observer)
            state.release()
        }
    }
    return state
}
