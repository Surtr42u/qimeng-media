package media.qimeng.app.core.ui.component

import kotlinx.coroutines.flow.Flow
import kotlinx.coroutines.flow.flowOf

/**
 * 网格滚动预热与调度信号的只读/回调桥接端口（定义在 `:core:ui`，实现由 `:app` 从 `:core:data` 注入，
 * 严守 `:core:ui` 零反向依赖 `:core:data`）。
 */
interface GridPrefetchPort {

    /** 查询缩略图是否已在本地 Coil 磁盘缓存中落盘（命中即短路，零解码零请求）。 */
    fun isThumbnailDiskCached(url: String): Boolean = false

    /** 观察 `Lane P2` 网格预热当前是否应挂起让路（如 P0 原图、视频点播、Fling 或内存吃紧）。 */
    fun observeGridPrefetchPaused(): Flow<Boolean> = flowOf(false)

    /** 通知调度底座当前网格是否正处于高速 Fling 状态。 */
    fun onFlingStateChanged(sourceKey: String, flinging: Boolean) {}

    /** 申请 `Lane P2` 网格磁盘预热活跃租约（与 `Lane P3` 全库后台预热互斥让路）。 */
    fun beginGridPrefetch(): AutoCloseable = NOOP_HANDLE

    object NoOp : GridPrefetchPort

    private companion object {
        val NOOP_HANDLE = AutoCloseable {}
    }
}

/** 由 Application 实现，使所有共享 [QimengMediaGrid] 自动获得调度与磁盘探针能力而无需改动页面签名。 */
interface GridPrefetchPortProvider {
    val gridPrefetchPort: GridPrefetchPort
}
