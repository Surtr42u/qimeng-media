package media.qimeng.app.core.data.di

import android.app.ActivityManager
import android.content.Context
import android.os.Build
import android.util.Log
import coil3.ImageLoader
import coil3.annotation.ExperimentalCoilApi
import coil3.disk.DiskCache
import coil3.disk.directory
import coil3.gif.AnimatedImageDecoder
import coil3.gif.GifDecoder
import coil3.memory.MemoryCache
import coil3.network.ConnectivityChecker
import coil3.network.NetworkFetcher
import coil3.request.allowHardware
import coil3.request.crossfade
import coil3.request.maxBitmapSize
import coil3.size.Size
import dagger.Lazy
import dagger.Module
import dagger.Provides
import dagger.hilt.InstallIn
import dagger.hilt.android.qualifiers.ApplicationContext
import dagger.hilt.components.SingletonComponent
import java.io.File
import java.util.concurrent.TimeUnit
import java.util.concurrent.atomic.AtomicBoolean
import javax.inject.Qualifier
import javax.inject.Singleton
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.flow.first
import kotlinx.coroutines.launch
import kotlinx.coroutines.runBlocking
import media.qimeng.app.core.data.coil.CancellableCoilNetworkClient
import media.qimeng.app.core.data.coil.DEPRECATED_LOCAL_DISK_CACHE_DIR
import media.qimeng.app.core.data.coil.LEGACY_DISK_CACHE_DIR
import media.qimeng.app.core.data.coil.LOG_TAG
import media.qimeng.app.core.data.coil.NAS_DISK_CACHE_DIR
import media.qimeng.app.core.data.coil.ORIGINAL_DISK_CACHE_DIR
import media.qimeng.app.core.data.coil.OriginalFileStore
import media.qimeng.app.core.data.coil.OriginalImageLoader
import media.qimeng.app.core.data.coil.OriginalImageLoaderAccess
import media.qimeng.app.core.data.coil.RealOriginalFileStore
import media.qimeng.app.core.data.coil.SignedMediaDiskKeyInterceptor
import media.qimeng.app.core.data.coil.SignedMediaUriKeyer
import media.qimeng.app.core.data.coil.TransferMetricsInterceptor
import media.qimeng.app.core.data.coil.cleanupDeprecatedLocalImageCacheDir
import media.qimeng.app.core.data.coil.clearDiskCacheDirectory
import media.qimeng.app.core.data.coil.computeMemoryCacheMaxBytes
import media.qimeng.app.core.data.coil.migrateLegacyImageCacheDir
import media.qimeng.app.core.data.coil.registerMemoryCacheTrimCallbacks
import media.qimeng.app.core.data.coil.resolveDiskCacheUsage
import media.qimeng.app.core.data.diagnostics.ClientLogRecorder
import media.qimeng.app.core.data.diagnostics.CoilErrorLogListener
import media.qimeng.app.core.data.diagnostics.DiagnosticBundleManager
import media.qimeng.app.core.data.diagnostics.DiagnosticTimelineBuffer
import media.qimeng.app.core.data.prefetch.SchedulingSignals
import media.qimeng.app.core.data.repository.DiskCachePrefsRepository
import media.qimeng.app.core.data.repository.OriginalDiskCachePrefsRepository
import media.qimeng.app.core.model.DiskCacheQuota
import media.qimeng.app.core.model.OriginalDiskCacheQuota
import media.qimeng.app.core.network.di.ApplicationScope
import okhttp3.ConnectionPool
import okhttp3.Dispatcher
import okhttp3.OkHttpClient

/** Coil 图片传输专用 OkHttpClient 标记（由全局缩略图与详情原图两套 ImageLoader 共享连接池）。 */
@Qualifier
@Retention(AnnotationRetention.RUNTIME)
annotation class CoilHttpClient

/**
 * 详情原图磁盘缓存持有器（非空外壳供 Hilt 单例注入；当用户设置为 `OFF` 关闭时 [diskCache] 为 null，
 * 避免在 `0MB` 档位仍创建空 journal 目录）。
 */
class OriginalDiskCacheHolder(
    val dir: File,
    val diskCache: DiskCache?,
)

/**
 * Coil ImageLoader 全局单例装配（M4-6 C5 + Phase 5 P5-6 / D-20 第 5 条）：
 *
 * - **双目录物理隔离**：缩略图固定落 [NAS_DISK_CACHE_DIR]（`image_cache_nas`，遵守 `D-04`，
 *   支持 512MB~10GB 档位，默认 2GB）；详情原图与原图预载走独立目录 [ORIGINAL_DISK_CACHE_DIR]
 *   （`image_cache_original_nas`，默认 512MB，支持关闭/512MB/1GB/2GB/4GB），确保原图大文件
 *   绝不把数千张缩略图挤出 LRU；
 * - **共享内存与连接池**：两套 [ImageLoader] 共享同一 [MemoryCache] 单例与同一 [OkHttpClient]
 *   （`maxRequestsPerHost = 16`、`maxRequests = 64`、空闲连接池 `16` 槽保活 5 分钟），既防止内存翻倍
 *   OOM，又消除 HTTP/1.1 默认单主机 5 并发排队瓶颈；
 * - **精细化硬件位图与零缩图（P6.5-4b / D-23 #1）**：全局缩略图与 `≤ 4096px` 详情原图均启用
 *   `allowHardware(true)` GPU 直出，`@OriginalImageLoader` 同步设置 `maxBitmapSize(Size.ORIGINAL)`
 *   覆盖 Coil 3 默认 4096 静默缩图；`> 4096px` 静态超大图在详情侧走 `OriginalFileStore` +
 *   `BitmapRegionDecoder` 1:1 分块瓦片渲染；动图保持 `AnimatedImageDecoder`；
 * - **内存池封顶与分级修剪（D-23 #6）**：共享 [MemoryCache] 由 [computeMemoryCacheMaxBytes] 按堆保守封顶
 *   （正常设备 ≤ 128 MiB、低内存设备 ≤ 64 MiB），并在 `applicationContext` 注册 `ComponentCallbacks2`
 *   分级响应 `onTrimMemory`（中压减半 / 临界与退后台清空）；
 * - **视频源文件仍严禁落盘**：视频播放走 Media3 流式、详情预载只取视频缩略图海报帧。
 */
@Module
@InstallIn(SingletonComponent::class)
object CoilModule {

    @Provides
    @Singleton
    @CoilHttpClient
    fun provideCoilOkHttpClient(): OkHttpClient = OkHttpClient.Builder()
        .dispatcher(
            Dispatcher().apply {
                maxRequests = COIL_MAX_REQUESTS
                maxRequestsPerHost = COIL_MAX_REQUESTS_PER_HOST
            },
        )
        .connectionPool(
            ConnectionPool(
                COIL_CONNECTION_POOL_MAX_IDLE,
                COIL_CONNECTION_POOL_KEEP_ALIVE_MINUTES,
                TimeUnit.MINUTES,
            ),
        )
        .connectTimeout(NETWORK_CONNECT_TIMEOUT_SECONDS, TimeUnit.SECONDS)
        .readTimeout(NETWORK_READ_TIMEOUT_SECONDS, TimeUnit.SECONDS)
        // callTimeout=0 即 OkHttp 官方语义「不设总时限」：原件长传输不受总时限截断
        .callTimeout(NETWORK_CALL_TIMEOUT_DISABLED, TimeUnit.MILLISECONDS)
        .build()

    /**
     * 全局共享内存缓存（`P6.5-4b` / `D-23` #6）：
     * - 通过纯函数 [computeMemoryCacheMaxBytes] 保守封顶（正常设备 ≤ 128 MiB，低内存设备 ≤ 64 MiB），
     *   告别 `768 MiB largeHeap × 30% ≈ 230 MiB` 虚高内存池引发的 LMK 压缩；
     * - 通过 `applicationContext.registerComponentCallbacks` 接入 `onTrimMemory` 分级修剪
     *   （中度压力减半 `trimToSize(maxSize / 2)`，临界/退后台 `clear()`）。
     */
    @Provides
    @Singleton
    fun provideMemoryCache(@ApplicationContext context: Context): MemoryCache {
        val isLowRam = context.getSystemService(ActivityManager::class.java)?.isLowRamDevice == true
        val maxHeapBytes = Runtime.getRuntime().maxMemory()
        val maxBytes = computeMemoryCacheMaxBytes(maxHeapBytes = maxHeapBytes, isLowRam = isLowRam)
        Log.i(LOG_TAG, "MemoryCache 装配 maxBytes=$maxBytes maxHeapBytes=$maxHeapBytes isLowRam=$isLowRam")
        val memoryCache = MemoryCache.Builder()
            .maxSizeBytes(maxBytes)
            // 关闭弱引用缓存表：防止高速滑出 128 MiB 强引用池的 Hardware Bitmap 在 GC 前滞留 EGL mtrack。
            .weakReferencesEnabled(false)
            .build()
        registerMemoryCacheTrimCallbacks(context, memoryCache)
        return memoryCache
    }

    @Provides
    @Singleton
    fun provideImageLoader(
        @ApplicationContext context: Context,
        @CoilHttpClient coilOkHttpClient: Lazy<OkHttpClient>,
        memoryCache: Lazy<MemoryCache>,
        diskCache: Lazy<DiskCache>,
        clientLogRecorder: ClientLogRecorder,
        timelineBuffer: DiagnosticTimelineBuffer,
        bundleManager: DiagnosticBundleManager,
        schedulingSignals: SchedulingSignals,
    ): ImageLoader = buildImageLoader(
        context = context,
        coilOkHttpClient = coilOkHttpClient,
        memoryCache = memoryCache,
        diskCacheProvider = { diskCache.get() },
        allowHardware = true,
        includeVideoDecoder = true,
        maxOriginalBitmapSize = false,
        clientLogRecorder = clientLogRecorder,
        timelineBuffer = timelineBuffer,
        bundleManager = bundleManager,
        schedulingSignals = schedulingSignals,
    )

    /**
     * 详情原图专用 ImageLoader（独立盘池 `image_cache_original_nas`，`allowHardware=true`，`maxBitmapSize=ORIGINAL`）：
     * `StatusBarLuminance` 已解耦至缩略图/小缩样，`> 4096px` 静态原图走 `BitmapRegionDecoder` 1:1 瓦片管线，
     * 因此 `≤ 4096px` 静态原图恢复 GPU 硬件位图直出并覆盖 Coil 3 默认 4096 静默缩图上限。
     */
    @Provides
    @Singleton
    @OriginalImageLoader
    fun provideOriginalImageLoader(
        @ApplicationContext context: Context,
        @CoilHttpClient coilOkHttpClient: Lazy<OkHttpClient>,
        memoryCache: Lazy<MemoryCache>,
        originalDiskCacheHolder: Lazy<OriginalDiskCacheHolder>,
        clientLogRecorder: ClientLogRecorder,
        timelineBuffer: DiagnosticTimelineBuffer,
        bundleManager: DiagnosticBundleManager,
        schedulingSignals: SchedulingSignals,
    ): ImageLoader = buildImageLoader(
        context = context,
        coilOkHttpClient = coilOkHttpClient,
        memoryCache = memoryCache,
        diskCacheProvider = { originalDiskCacheHolder.get().diskCache },
        allowHardware = true,
        includeVideoDecoder = false,
        maxOriginalBitmapSize = true,
        clientLogRecorder = clientLogRecorder,
        timelineBuffer = timelineBuffer,
        bundleManager = bundleManager,
        schedulingSignals = schedulingSignals,
    )

    @Provides
    @Singleton
    fun provideOriginalFileStore(impl: RealOriginalFileStore): OriginalFileStore = impl

    // OptIn 范围最小化：仅本装配函数引用 ExperimentalCoilApi 标记的 ConnectivityChecker.ONLINE
    // （Coil 3.6.2 ConnectivityChecker.kt：fun interface ConnectivityChecker 整体 @ExperimentalCoilApi）。
    @OptIn(ExperimentalCoilApi::class)
    private fun buildImageLoader(
        context: Context,
        coilOkHttpClient: Lazy<OkHttpClient>,
        memoryCache: Lazy<MemoryCache>,
        diskCacheProvider: () -> DiskCache?,
        allowHardware: Boolean,
        includeVideoDecoder: Boolean,
        maxOriginalBitmapSize: Boolean,
        clientLogRecorder: ClientLogRecorder,
        timelineBuffer: DiagnosticTimelineBuffer,
        bundleManager: DiagnosticBundleManager,
        schedulingSignals: SchedulingSignals,
    ): ImageLoader = ImageLoader.Builder(context)
        .components {
            add(SignedMediaDiskKeyInterceptor())
            add(SignedMediaUriKeyer())
            add(
                NetworkFetcher.Factory(
                    networkClient = {
                        // 派生客户端与 @CoilHttpClient 共享同一 ConnectionPool 与 Dispatcher，仅挂载吞吐统计。
                        val meteredClient = coilOkHttpClient.get()
                            .newBuilder()
                            .addInterceptor(TransferMetricsInterceptor(schedulingSignals::recordTransfer))
                            .build()
                        CancellableCoilNetworkClient(meteredClient)
                    },
                    connectivityChecker = { ConnectivityChecker.ONLINE },
                ),
            )
            if (Build.VERSION.SDK_INT >= 28) {
                add(AnimatedImageDecoder.Factory())
            } else {
                add(GifDecoder.Factory())
            }
            if (includeVideoDecoder) {
                add(coil3.video.VideoFrameDecoder.Factory())
            }
        }
        .memoryCache { memoryCache.get() }
        .diskCache(diskCacheProvider)
        .allowHardware(allowHardware)
        .apply {
            if (maxOriginalBitmapSize) {
                maxBitmapSize(Size.ORIGINAL)
            }
        }
        .crossfade(false)
        .eventListener(CoilErrorLogListener(clientLogRecorder, timelineBuffer, bundleManager))
        .build()

    /**
     * 缩略图磁盘缓存单例（D-04 收口）：保留 [NAS_DISK_CACHE_DIR] 作为唯一缩略图磁盘缓存目录
     * 承接升级用户存量缓存，并安全静默清理已退役的 [DEPRECATED_LOCAL_DISK_CACHE_DIR]。
     */
    @Provides
    @Singleton
    fun provideDiskCache(
        @ApplicationContext context: Context,
        diskCachePrefs: DiskCachePrefsRepository,
    ): DiskCache {
        val quotaBytes = runBlocking {
            runCatching { diskCachePrefs.quota.first().bytes }
                .onFailure { Log.w(LOG_TAG, "读缩略图缓存档位失败，回落默认档", it) }
                .getOrDefault(DiskCacheQuota.DEFAULT.bytes)
        }
        if (migrateLegacyImageCacheDir(context.cacheDir)) {
            Log.i(LOG_TAG, "存量缓存目录迁移完成：$LEGACY_DISK_CACHE_DIR → $NAS_DISK_CACHE_DIR")
        }
        if (cleanupDeprecatedLocalImageCacheDir(context.cacheDir)) {
            Log.i(LOG_TAG, "已清理退役本地缓存目录：$DEPRECATED_LOCAL_DISK_CACHE_DIR")
        }
        Log.i(LOG_TAG, "DiskCache 装配 dir=$NAS_DISK_CACHE_DIR maxSize=$quotaBytes")
        return DiskCache.Builder()
            .directory(context.cacheDir.resolve(NAS_DISK_CACHE_DIR))
            .maxSizeBytes(quotaBytes)
            .build()
    }

    /**
     * 原图临时 LRU 盘缓存单例（P5-6）：独立物理目录 [ORIGINAL_DISK_CACHE_DIR]，
     * 档位为 `OFF`（0 字节）时不建 `DiskCache` 实例；非 0 时建有界 LRU 盘缓存。
     */
    @Provides
    @Singleton
    fun provideOriginalDiskCacheHolder(
        @ApplicationContext context: Context,
        originalDiskCachePrefs: OriginalDiskCachePrefsRepository,
    ): OriginalDiskCacheHolder {
        val quotaBytes = runBlocking {
            runCatching { originalDiskCachePrefs.quota.first().bytes }
                .onFailure { Log.w(LOG_TAG, "读原图缓存档位失败，回落默认档", it) }
                .getOrDefault(OriginalDiskCacheQuota.DEFAULT.bytes)
        }
        val dir = context.cacheDir.resolve(ORIGINAL_DISK_CACHE_DIR)
        val diskCache = if (quotaBytes > 0L) {
            DiskCache.Builder()
                .directory(dir)
                .maxSizeBytes(quotaBytes)
                .build()
        } else {
            null
        }
        Log.i(LOG_TAG, "OriginalDiskCache 装配 dir=$ORIGINAL_DISK_CACHE_DIR maxSize=$quotaBytes")
        return OriginalDiskCacheHolder(dir = dir, diskCache = diskCache)
    }

    /** Coil 传输并发上限：总 64 / 同主机 16（消除 HTTP/1.1 默认同主机 5 并发瓶颈）。 */
    private const val COIL_MAX_REQUESTS = 64
    private const val COIL_MAX_REQUESTS_PER_HOST = 16
    private const val COIL_CONNECTION_POOL_MAX_IDLE = 16
    private const val COIL_CONNECTION_POOL_KEEP_ALIVE_MINUTES = 5L

    /** 网络层连接超时（秒）：局域网/NAS 握手 10s（:core:network 同款）足够，略放余量。 */
    private const val NETWORK_CONNECT_TIMEOUT_SECONDS = 15L

    /**
     * 网络层读超时（秒）：两次数据到达之间的窗口而非整个传输时长。NAS 缩略图懒生成
     * 风暴下 original 流慢，给足 60s；callTimeout 已禁用，长传输不受此值截断。
     */
    private const val NETWORK_READ_TIMEOUT_SECONDS = 60L

    /** 网络层总时限（毫秒）：0 = OkHttp 语义「不设总时限」（查看永远发原件，长传输是常态）。 */
    private const val NETWORK_CALL_TIMEOUT_DISABLED = 0L
}

/** [media.qimeng.app.core.data.repository.CoilCacheManager] 实现：委托缩略图 [DiskCache] 单例 */
@Singleton
class RealCoilCacheManager @javax.inject.Inject constructor(
    private val diskCache: DiskCache,
) : media.qimeng.app.core.data.repository.CoilCacheManager {

    override fun clear() {
        Log.i(LOG_TAG, "DiskCache.clear() 之前 size=${diskCache.size}")
        diskCache.clear()
        Log.i(LOG_TAG, "DiskCache.clear() 之后 size=${diskCache.size}")
    }

    override fun sizeBytes(): Long = diskCache.size

    override fun fileCount(): Int =
        diskCache.fileSystem.listRecursively(diskCache.directory)
            .count { isDiskCacheDataFileName(it.name) }
}

/** [media.qimeng.app.core.data.repository.OriginalCoilCacheManager] 实现：委托独立原图临时盘池 */
@Singleton
class RealOriginalCoilCacheManager @javax.inject.Inject constructor(
    private val holder: OriginalDiskCacheHolder,
) : media.qimeng.app.core.data.repository.OriginalCoilCacheManager {

    override fun clear() {
        val before = sizeBytes()
        Log.i(LOG_TAG, "OriginalDiskCache.clear() 之前 size=$before")
        val cache = holder.diskCache
        if (cache != null) {
            cache.clear()
        } else {
            clearDiskCacheDirectory(holder.dir)
        }
        Log.i(LOG_TAG, "OriginalDiskCache.clear() 之后 size=${sizeBytes()}")
    }

    override fun sizeBytes(): Long =
        holder.diskCache?.size ?: resolveDiskCacheUsage(holder.dir).first

    override fun fileCount(): Int =
        holder.diskCache?.let { cache ->
            cache.fileSystem.listRecursively(cache.directory)
                .count { isDiskCacheDataFileName(it.name) }
        } ?: resolveDiskCacheUsage(holder.dir).second
}

/** [OriginalImageLoaderAccess] 单例实现：持有原图加载器并实时同步关闭档落盘开关。 */
@Singleton
class RealOriginalImageLoaderAccess @javax.inject.Inject constructor(
    @OriginalImageLoader private val loader: Lazy<ImageLoader>,
    private val originalPrefs: OriginalDiskCachePrefsRepository,
    @ApplicationScope private val appScope: CoroutineScope,
) : OriginalImageLoaderAccess {

    private val diskCacheEnabled = AtomicBoolean(
        runBlocking {
            runCatching { originalPrefs.quota.first() != OriginalDiskCacheQuota.OFF }.getOrDefault(true)
        },
    )

    init {
        appScope.launch {
            originalPrefs.quota.collect { quota ->
                diskCacheEnabled.set(quota != OriginalDiskCacheQuota.OFF)
            }
        }
    }

    override val imageLoader: ImageLoader
        get() = loader.get()

    override val isDiskCacheEnabled: Boolean
        get() = diskCacheEnabled.get()
}

/**
 * 磁盘缓存目录内「数据文件」文件名谓词（批S4 2026-09-19 缓存条目数口径的单一来源；
 * P5-6 起缩略图池与原图临时盘池共用本谓词）。Coil 3.6.2 磁盘缓存布局（DiskLruCache.kt/
 * RealDiskCache.kt 官方源码核实）：每条目 = `{key}.0`（元数据）+ `{key}.1`（数据），
 * 写盘中转 = `{key}.N.tmp`，日志文件 = journal / journal.tmp / journal.bkp——只有 `.1`
 * 结尾是数据文件，一条 = 一张缓存图。接口 KDoc 与本谓词互为口径注记，改动须同批同步测试。
 */
internal fun isDiskCacheDataFileName(name: String): Boolean = name.endsWith(DATA_FILE_SUFFIX)

/** 数据文件后缀（ENTRY_DATA=1，见 [isDiskCacheDataFileName] 口径注记） */
private const val DATA_FILE_SUFFIX = ".1"
