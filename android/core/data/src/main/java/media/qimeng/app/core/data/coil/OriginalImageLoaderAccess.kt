package media.qimeng.app.core.data.coil

import coil3.ImageLoader
import dagger.hilt.EntryPoint
import dagger.hilt.InstallIn
import dagger.hilt.components.SingletonComponent
import javax.inject.Qualifier
import media.qimeng.app.core.data.prefetch.SchedulingLaneCoordinator
import media.qimeng.app.core.data.prefetch.SchedulingSignals

/**
 * 详情原图专用 [ImageLoader] 限定符（P5-6 / D-20 第 5 条，P6.5-4b / D-23 #1 升级）：
 * 与全局缩略图 [ImageLoader] 共享同一封顶 `MemoryCache` 与 `OkHttpClient` 连接池，
 * 独立挂载原图临时 LRU 盘目录 `image_cache_original_nas`，并启用 `allowHardware(true)` 与
 * `maxBitmapSize(Size.ORIGINAL)`，避免默认 4096 静默缩图与双份软解内存。
 */
@Qualifier
@Retention(AnnotationRetention.RUNTIME)
annotation class OriginalImageLoader

/**
 * 详情原图专用加载器访问端口：向 `:feature:detail` 提供原图专用 [ImageLoader] 及运行时落盘开关。
 */
interface OriginalImageLoaderAccess {
    /** 挂载独立原图临时 LRU 目录的原图加载器（`≤ 4096px` 静态原图硬件位图直出 GPU） */
    val imageLoader: ImageLoader

    /** 原图临时盘缓存是否启用（用户在缓存页切为 `关闭` 时即时置 false，无需重启即可停写） */
    val isDiskCacheEnabled: Boolean
}

/** Hilt 入口点：供 `:feature:detail` Compose 阶段从 Application 获取原图管线与自适应调度依赖。 */
@EntryPoint
@InstallIn(SingletonComponent::class)
interface OriginalImageLoaderEntryPoint {
    fun originalImageLoaderAccess(): OriginalImageLoaderAccess
    fun originalFileStore(): OriginalFileStore
    fun schedulingSignals(): SchedulingSignals
    fun schedulingLaneCoordinator(): SchedulingLaneCoordinator
}
