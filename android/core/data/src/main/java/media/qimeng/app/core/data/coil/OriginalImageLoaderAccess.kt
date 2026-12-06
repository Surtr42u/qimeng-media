package media.qimeng.app.core.data.coil

import coil3.ImageLoader
import dagger.hilt.EntryPoint
import dagger.hilt.InstallIn
import dagger.hilt.components.SingletonComponent
import javax.inject.Qualifier

/**
 * 详情原图专用 [ImageLoader] 限定符（P5-6 / D-20 第 5 条）：
 * 与全局缩略图 [ImageLoader] 共享同一 `MemoryCache` 与 `OkHttpClient` 连接池，
 * 但独立挂载原图临时 LRU 盘目录 `image_cache_original_nas`，避免大原图挤出数千张缩略图。
 */
@Qualifier
@Retention(AnnotationRetention.RUNTIME)
annotation class OriginalImageLoader

/**
 * 详情原图专用加载器访问端口：向 `:feature:detail` 提供原图专用 [ImageLoader] 及运行时落盘开关。
 */
interface OriginalImageLoaderAccess {
    /** 挂载独立原图临时 LRU 目录的原图加载器（`allowHardware=false` 保软件层与 `getPixel` 安全） */
    val imageLoader: ImageLoader

    /** 原图临时盘缓存是否启用（用户在缓存页切为 `关闭` 时即时置 false，无需重启即可停写） */
    val isDiskCacheEnabled: Boolean
}

/** Hilt 入口点：供 `:feature:detail` Compose 阶段从 Application 获取原图专用加载器。 */
@EntryPoint
@InstallIn(SingletonComponent::class)
interface OriginalImageLoaderEntryPoint {
    fun originalImageLoaderAccess(): OriginalImageLoaderAccess
}
