package media.qimeng.app.core.data.prefetch

import coil3.disk.DiskCache
import dagger.Lazy
import javax.inject.Inject
import javax.inject.Singleton
import kotlinx.coroutines.flow.Flow

/**
 * 网格滚动预热与调度信号的 `:core:data` 协调器（供 `:app` 桥接到 `:core:ui` 的 `GridPrefetchPort`）：
 * - 通过 [PrefetchDiskProbe] 对已落盘条目立即短路；
 * - 将网格高速 Fling 态接入 [SchedulingSignals]；
 * - 使 `Lane P2` 网格磁盘预热服从 [SchedulingLaneCoordinator] 抢占与挂起约束。
 */
@Singleton
class GridPrefetchCoordinator @Inject constructor(
    private val diskCache: Lazy<DiskCache>,
    private val laneCoordinator: SchedulingLaneCoordinator,
    private val signals: SchedulingSignals,
) {

    /** 查询缩略图是否已写入本地磁盘缓存（命中即跳过预热请求）。 */
    fun isThumbnailDiskCached(url: String): Boolean =
        PrefetchDiskProbe(diskCache.get()).isDiskCached(url)

    /** 观察 `Lane P2` 当前是否应暂停让路。 */
    fun observeGridPrefetchPaused(): Flow<Boolean> =
        laneCoordinator.observePaused(SchedulingLane.P2)

    /** 瞬时检查 `Lane P2` 是否应暂停。 */
    fun shouldPauseGridPrefetch(): Boolean =
        laneCoordinator.shouldPause(SchedulingLane.P2)

    /** 上报网格高速 Fling 状态至全局交互信号。 */
    fun onFlingStateChanged(sourceKey: String, flinging: Boolean) {
        val key = "$GRID_INTERACTION_PREFIX$sourceKey"
        if (flinging) {
            signals.beginInteraction(key, InteractionState.FLINGING)
        } else {
            signals.endInteraction(key)
        }
    }

    /** 申请 `Lane P2` 活跃租约（用于阻止 `Lane P3` 全库后台预热同时抢带宽）。 */
    fun beginGridPrefetch(): AutoCloseable = laneCoordinator.beginLane(SchedulingLane.P2)

    private companion object {
        const val GRID_INTERACTION_PREFIX = "grid:"
    }
}
