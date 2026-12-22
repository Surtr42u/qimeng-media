package media.qimeng.app.feature.detail.video

import dagger.hilt.EntryPoint
import dagger.hilt.InstallIn
import dagger.hilt.components.SingletonComponent
import media.qimeng.app.core.data.diagnostics.ClientLogRecorder
import media.qimeng.app.core.data.diagnostics.PlayerBreadcrumbTracker
import media.qimeng.app.core.data.prefetch.SchedulingLaneCoordinator
import media.qimeng.app.core.data.prefetch.SchedulingSignals

/**
 * Hilt 入口点：供 `:feature:detail` Compose 阶段从 Application 获取全局视频单实例复用池与自适应调度器
 * （保持 `VideoStage` 既有函数签名不变，零触碰 `DetailStage.kt` / `DetailScreen.kt`）。
 */
@EntryPoint
@InstallIn(SingletonComponent::class)
interface VideoPlaybackEntryPoint {
    fun videoPlayerPool(): VideoPlayerPool
    fun videoHeadPrefetchCache(): VideoHeadPrefetchCache
    fun schedulingSignals(): SchedulingSignals
    fun schedulingLaneCoordinator(): SchedulingLaneCoordinator
    fun playerBreadcrumbTracker(): PlayerBreadcrumbTracker
    fun clientLogRecorder(): ClientLogRecorder
}
