package media.qimeng.app.feature.detail.image

import android.content.Context
import android.graphics.Bitmap
import android.graphics.BitmapFactory
import android.graphics.drawable.Drawable
import coil3.BitmapImage
import coil3.ImageLoader
import coil3.asDrawable
import coil3.request.CachePolicy
import coil3.request.ErrorResult
import coil3.request.ImageRequest
import coil3.request.SuccessResult
import coil3.request.allowHardware
import coil3.request.maxBitmapSize
import coil3.size.Size
import java.io.File
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.currentCoroutineContext
import kotlinx.coroutines.ensureActive
import kotlinx.coroutines.withContext
import media.qimeng.app.core.data.coil.OriginalFileLease
import media.qimeng.app.core.data.coil.OriginalFileStore
import media.qimeng.app.core.data.coil.SignedMediaCacheKeys
import media.qimeng.app.core.data.prefetch.MemoryPressure
import media.qimeng.app.core.model.AssetDetail
import media.qimeng.app.feature.detail.STATUS_BAR_SAMPLE_SIZE_PX
import media.qimeng.app.feature.detail.dataSourceLabel
import media.qimeng.app.feature.detail.originalFileSourceLabel
import media.qimeng.app.feature.detail.sampleTopRegionLuminance

/** 兜底从本地原图小缩样计算顶部亮度时的长边上限（96px ≈ < 18 KiB 瞬时内存）。 */
private const val LOCAL_LUMINANCE_SAMPLE_MAX_SIDE_PX = STATUS_BAR_SAMPLE_SIZE_PX * 2

/** 详情原图单次加载执行结果（供 [ZoomableOriginalImage] 挂载视图与上报指标）。 */
internal sealed interface OriginalImageLoadOutcome {
    val width: Int
    val height: Int
    val renderMode: String
    val sourceLabel: String
    val decodeElapsedMs: Long

    data class DrawableReady(
        val drawable: Drawable,
        override val width: Int,
        override val height: Int,
        override val renderMode: String,
        override val sourceLabel: String,
        override val decodeElapsedMs: Long,
        /** 动图等需长持原件的场景保留该租约直至离页；静态图可为 null。 */
        val retainedLease: OriginalFileLease?,
        /** 仅静态硬解完成后的异步取色临时租约（取色结束即关闭）。 */
        val luminanceLease: OriginalFileLease?,
        val precomputedLuminance: Double?,
    ) : OriginalImageLoadOutcome

    data class TiledReady(
        val controller: TiledOriginalImageController,
        override val width: Int,
        override val height: Int,
        override val sourceLabel: String,
        override val decodeElapsedMs: Long,
        val precomputedLuminance: Double?,
    ) : OriginalImageLoadOutcome {
        override val renderMode: String = "tiled"
    }
}

/**
 * 执行一次 1:1 零让步原图加载管线（`P6.5-4b` / `D-23` #1）：
 * 1. `≤ 4096px` 静态图与动图先按 `stableKey` 查 Coil `MemoryCache`（0ms 瞬出）；
 * 2. 未命中则经 [OriginalFileStore] 拉取或命中本地原件（无进度回调零开销，同步上报 EWMA 吞吐）；
 * 3. 仅 `TILED_ORIGINAL` 与元数据缺宽高的 `PROBE_LOCAL_BOUNDS` 才探测文件头，已知 `≤ 4096px` 静态图直跳探测；
 * 4. `> 4096px` 静态图走 [TiledOriginalImageController]（首帧上屏前不阻塞采样亮度；冷门格式优雅降级整图解码），
 *    `≤ 4096px` 静态图走 `allowHardware(true)` GPU 硬件直出，动图走 `AnimatedImageDecoder`。
 */
internal suspend fun loadOriginalImagePipeline(
    context: Context,
    asset: AssetDetail,
    url: String,
    originalLoader: ImageLoader,
    thumbLoader: ImageLoader,
    originalFileStore: OriginalFileStore?,
    diskCacheEnabled: Boolean,
    memoryPressureProvider: () -> MemoryPressure,
    tiledBaseBitmapCache: TiledBaseBitmapCache? = null,
): OriginalImageLoadOutcome {
    val initialRoute = resolveOriginalRenderRoute(asset.mediaType, asset.width, asset.height)
    val stableKey = SignedMediaCacheKeys.stableKey(url) ?: url
    val thumbUrl = asset.thumbUrl?.takeIf { it.isNotBlank() && it != url }

    if (initialRoute == OriginalImageRenderRoute.HARDWARE_BITMAP ||
        initialRoute == OriginalImageRenderRoute.ANIMATED
    ) {
        tryMemoryCacheHit(context, originalLoader, url, stableKey, initialRoute)?.let { return it }
    }

    // 超大图 0ms 快路径：TiledBaseBitmapCache + 原图磁盘缓存双命中直接构懒瓦片控制器，零探测零解码。
    if ((initialRoute == OriginalImageRenderRoute.TILED_ORIGINAL ||
            initialRoute == OriginalImageRenderRoute.PROBE_LOCAL_BOUNDS) &&
        originalFileStore != null &&
        tiledBaseBitmapCache != null
    ) {
        val cachedBase = tiledBaseBitmapCache.get(stableKey)
        if (cachedBase != null) {
            val hitStartNs = System.nanoTime()
            val cachedLease = originalFileStore.openCached(url)
            if (cachedLease != null) {
                try {
                    currentCoroutineContext().ensureActive()
                    val controller = TiledOriginalImageController.openFromCachedBase(
                        lease = cachedLease,
                        cachedBase = cachedBase,
                        initialPressure = memoryPressureProvider(),
                    )
                    return OriginalImageLoadOutcome.TiledReady(
                        controller = controller,
                        width = controller.logicalWidth,
                        height = controller.logicalHeight,
                        sourceLabel = "memory_base",
                        decodeElapsedMs = elapsedMsSince(hitStartNs),
                        precomputedLuminance = null,
                    )
                } catch (t: Throwable) {
                    cachedLease.close()
                    throw t
                }
            }
        }
    }

    if (originalFileStore == null) {
        return loadDirectFallback(context, originalLoader, url, stableKey, initialRoute, diskCacheEnabled)
    }

    var pendingLease: OriginalFileLease? = null
    var pendingController: TiledOriginalImageController? = null
    try {
        val lease = originalFileStore.acquire(url)
        pendingLease = lease
        currentCoroutineContext().ensureActive()

        val decodeStartNs = System.nanoTime()
        // 服务端已给出精确宽高且 ≤ 4096px（HARDWARE_BITMAP）或动图（ANIMATED）时跳过重复文件头探测。
        val probedBounds = if (
            initialRoute == OriginalImageRenderRoute.TILED_ORIGINAL ||
            initialRoute == OriginalImageRenderRoute.PROBE_LOCAL_BOUNDS
        ) {
            probeLocalImageBounds(lease.file)
        } else {
            null
        }
        currentCoroutineContext().ensureActive()

        val finalRoute = when (initialRoute) {
            OriginalImageRenderRoute.ANIMATED -> OriginalImageRenderRoute.ANIMATED
            OriginalImageRenderRoute.PROBE_LOCAL_BOUNDS -> {
                probedBounds?.let { resolveProbedStaticRenderRoute(it.logicalWidth, it.logicalHeight) }
                    ?: OriginalImageRenderRoute.HARDWARE_BITMAP
            }
            else -> initialRoute
        }

        if (finalRoute == OriginalImageRenderRoute.TILED_ORIGINAL && probedBounds != null) {
            val controller = TiledOriginalImageController.open(
                lease = lease,
                bounds = probedBounds,
                initialPressure = memoryPressureProvider(),
            )
            if (controller != null) {
                // open() 成功后立即把 lease 所有权移交给 controller，取消/异常时统一由 controller.release() 回收。
                // 同步回填超大图底图内存缓存，往返翻页可 0ms 跳过探测与解码；首帧上屏前不阻塞跑亮度采样。
                pendingController = controller
                pendingLease = null
                tiledBaseBitmapCache?.put(
                    stableKey,
                    CachedTiledBase(
                        baseBitmap = controller.baseBitmap,
                        baseLayerSampleSize = controller.baseLayerSampleSize,
                        bounds = probedBounds,
                    ),
                )
                currentCoroutineContext().ensureActive()
                val outcome = OriginalImageLoadOutcome.TiledReady(
                    controller = controller,
                    width = controller.logicalWidth,
                    height = controller.logicalHeight,
                    sourceLabel = originalFileSourceLabel(lease.source),
                    decodeElapsedMs = elapsedMsSince(decodeStartNs),
                    precomputedLuminance = null,
                )
                pendingController = null
                return outcome
            }
            currentCoroutineContext().ensureActive()
            // 冷门格式（如 AVIF）不支持 BitmapRegionDecoder：优雅降级为整图解码，不崩溃不白屏。
            val fallbackResult = decodeLocalFileWithCoil(context, originalLoader, lease.file, stableKey, allowHardware = false)
            currentCoroutineContext().ensureActive()
            val luminance = sampleTopLuminanceAsync(context, thumbLoader, thumbUrl, lease.file)
            currentCoroutineContext().ensureActive()
            if (fallbackResult is SuccessResult) {
                lease.close()
                pendingLease = null
                val image = fallbackResult.image
                return OriginalImageLoadOutcome.DrawableReady(
                    drawable = image.asDrawable(context.resources),
                    width = image.width,
                    height = image.height,
                    renderMode = "tiled_fallback",
                    sourceLabel = originalFileSourceLabel(lease.source),
                    decodeElapsedMs = elapsedMsSince(decodeStartNs),
                    retainedLease = null,
                    luminanceLease = null,
                    precomputedLuminance = luminance,
                )
            }
            throw (fallbackResult as ErrorResult).throwable
        }

        val allowHw = finalRoute == OriginalImageRenderRoute.HARDWARE_BITMAP
        val result = decodeLocalFileWithCoil(context, originalLoader, lease.file, stableKey, allowHardware = allowHw)
        currentCoroutineContext().ensureActive()
        if (result !is SuccessResult) {
            throw (result as ErrorResult).throwable
        }
        val image = result.image
        val isAnimated = finalRoute == OriginalImageRenderRoute.ANIMATED
        val outcome = OriginalImageLoadOutcome.DrawableReady(
            drawable = image.asDrawable(context.resources),
            width = image.width,
            height = image.height,
            renderMode = if (allowHw) "hardware" else "animated",
            sourceLabel = originalFileSourceLabel(lease.source),
            decodeElapsedMs = elapsedMsSince(decodeStartNs),
            retainedLease = if (isAnimated) lease else null,
            luminanceLease = if (isAnimated) null else lease,
            precomputedLuminance = null,
        )
        pendingLease = null
        return outcome
    } catch (cancelled: CancellationException) {
        pendingController?.release()
        pendingLease?.close()
        throw cancelled
    } catch (error: Throwable) {
        pendingController?.release()
        pendingLease?.close()
        throw error
    }
}

private suspend fun tryMemoryCacheHit(
    context: Context,
    originalLoader: ImageLoader,
    url: String,
    stableKey: String,
    route: OriginalImageRenderRoute,
): OriginalImageLoadOutcome.DrawableReady? {
    val startNs = System.nanoTime()
    val allowHw = route == OriginalImageRenderRoute.HARDWARE_BITMAP
    val request = ImageRequest.Builder(context)
        .data(url)
        .memoryCacheKey(stableKey)
        .size(Size.ORIGINAL)
        .maxBitmapSize(Size.ORIGINAL)
        .memoryCachePolicy(CachePolicy.ENABLED)
        .diskCachePolicy(CachePolicy.DISABLED)
        .networkCachePolicy(CachePolicy.DISABLED)
        .allowHardware(allowHw)
        .build()
    val result = originalLoader.execute(request)
    currentCoroutineContext().ensureActive()
    if (result !is SuccessResult) return null
    val image = result.image
    return OriginalImageLoadOutcome.DrawableReady(
        drawable = image.asDrawable(context.resources),
        width = image.width,
        height = image.height,
        renderMode = if (allowHw) "hardware" else "animated",
        sourceLabel = dataSourceLabel(result.dataSource),
        decodeElapsedMs = elapsedMsSince(startNs),
        retainedLease = null,
        luminanceLease = null,
        precomputedLuminance = null,
    )
}

private suspend fun loadDirectFallback(
    context: Context,
    originalLoader: ImageLoader,
    url: String,
    stableKey: String,
    route: OriginalImageRenderRoute,
    diskCacheEnabled: Boolean,
): OriginalImageLoadOutcome.DrawableReady {
    val startNs = System.nanoTime()
    val allowHw = route != OriginalImageRenderRoute.ANIMATED
    val request = ImageRequest.Builder(context)
        .data(url)
        .memoryCacheKey(stableKey)
        .size(Size.ORIGINAL)
        .maxBitmapSize(Size.ORIGINAL)
        .memoryCachePolicy(CachePolicy.ENABLED)
        .diskCachePolicy(if (diskCacheEnabled) CachePolicy.ENABLED else CachePolicy.DISABLED)
        .allowHardware(allowHw)
        .build()
    val result = originalLoader.execute(request)
    currentCoroutineContext().ensureActive()
    if (result !is SuccessResult) throw (result as ErrorResult).throwable
    val image = result.image
    return OriginalImageLoadOutcome.DrawableReady(
        drawable = image.asDrawable(context.resources),
        width = image.width,
        height = image.height,
        renderMode = if (allowHw) "hardware" else "animated",
        sourceLabel = dataSourceLabel(result.dataSource),
        decodeElapsedMs = elapsedMsSince(startNs),
        retainedLease = null,
        luminanceLease = null,
        precomputedLuminance = null,
    )
}

private suspend fun decodeLocalFileWithCoil(
    context: Context,
    loader: ImageLoader,
    file: File,
    stableKey: String,
    allowHardware: Boolean,
) = loader.execute(
    ImageRequest.Builder(context)
        .data(file)
        .memoryCacheKey(stableKey)
        .size(Size.ORIGINAL)
        .maxBitmapSize(Size.ORIGINAL)
        .memoryCachePolicy(CachePolicy.ENABLED)
        .diskCachePolicy(CachePolicy.DISABLED)
        .allowHardware(allowHardware)
        .build(),
)

/**
 * 异步采样顶部 1/3 区域亮度（`P6.5-4b` / `D-23` #1）：
 * 1. 优先读已缓存缩略图做 `48×48` 轻量软解（`networkCachePolicy(DISABLED)`，零网络）；
 * 2. 缩略图未缓存且有本地原图文件时，以 `inSampleSize` 降采样为 `≤ 96px` 轻量软件小图取色后立即回收；
 * 彻底解耦原图整张 `allowHardware(true)` GPU 硬件直出。
 */
internal suspend fun sampleTopLuminanceAsync(
    context: Context,
    thumbLoader: ImageLoader,
    thumbUrl: String?,
    localFile: File?,
): Double? {
    if (!thumbUrl.isNullOrBlank()) {
        val thumbResult = runCatching {
            thumbLoader.execute(
                ImageRequest.Builder(context)
                    .data(thumbUrl)
                    .size(STATUS_BAR_SAMPLE_SIZE_PX, STATUS_BAR_SAMPLE_SIZE_PX)
                    .memoryCachePolicy(CachePolicy.ENABLED)
                    .diskCachePolicy(CachePolicy.ENABLED)
                    .networkCachePolicy(CachePolicy.DISABLED)
                    .allowHardware(false)
                    .build(),
            )
        }.getOrNull()
        val thumbBitmap = ((thumbResult as? SuccessResult)?.image as? BitmapImage)?.bitmap
        if (thumbBitmap != null && !thumbBitmap.isRecycled) {
            return withContext(Dispatchers.Default) {
                runCatching {
                    sampleTopRegionLuminance(thumbBitmap.width, thumbBitmap.height, thumbBitmap::getPixel)
                }.getOrNull()
            }
        }
    }
    currentCoroutineContext().ensureActive()

    if (localFile != null && localFile.isFile) {
        return withContext(Dispatchers.IO) {
            runCatching {
                val boundsOpts = BitmapFactory.Options().apply { inJustDecodeBounds = true }
                BitmapFactory.decodeFile(localFile.absolutePath, boundsOpts)
                if (boundsOpts.outWidth <= 0 || boundsOpts.outHeight <= 0) return@runCatching null
                val sampleSize = computeBaseLayerSampleSize(
                    imageWidth = boundsOpts.outWidth,
                    imageHeight = boundsOpts.outHeight,
                    maxLongSidePx = LOCAL_LUMINANCE_SAMPLE_MAX_SIDE_PX,
                )
                val decodeOpts = BitmapFactory.Options().apply {
                    inSampleSize = sampleSize
                    inPreferredConfig = Bitmap.Config.RGB_565
                }
                val small = BitmapFactory.decodeFile(localFile.absolutePath, decodeOpts) ?: return@runCatching null
                try {
                    sampleTopRegionLuminance(small.width, small.height, small::getPixel)
                } finally {
                    small.recycle()
                }
            }.getOrNull()
        }
    }
    return null
}

private fun elapsedMsSince(startNanos: Long): Long =
    ((System.nanoTime() - startNanos).coerceAtLeast(0L)) / 1_000_000L
