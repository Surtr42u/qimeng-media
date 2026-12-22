package media.qimeng.app.feature.detail.image

import android.graphics.Bitmap
import android.graphics.BitmapFactory
import android.graphics.BitmapRegionDecoder
import android.graphics.ImageDecoder
import android.graphics.Matrix
import android.graphics.Rect
import android.media.ExifInterface
import android.os.Build
import android.util.Log
import androidx.annotation.RequiresApi
import java.io.File
import java.io.IOException
import kotlin.math.roundToInt
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.ExperimentalCoroutinesApi
import kotlinx.coroutines.Job
import kotlinx.coroutines.SupervisorJob
import kotlinx.coroutines.cancel
import kotlinx.coroutines.ensureActive
import kotlinx.coroutines.isActive
import kotlinx.coroutines.job
import kotlinx.coroutines.launch
import kotlinx.coroutines.withContext
import media.qimeng.app.core.data.coil.OriginalFileLease
import media.qimeng.app.core.data.prefetch.MemoryPressure

/** 探测本地原图文件的真实像素尺寸与 EXIF 方向（零像素分配，仅读文件头）。 */
internal data class ProbedImageBounds(
    val rawWidth: Int,
    val rawHeight: Int,
    val logicalWidth: Int,
    val logicalHeight: Int,
    val exifTransform: ExifTransform,
)

/** 最近一次视口请求快照（供懒初始化 `BitmapRegionDecoder` 完成后立即重放可见瓦片）。 */
internal data class ViewportSnapshot(
    val visibleLeft: Float,
    val visibleTop: Float,
    val visibleRight: Float,
    val visibleBottom: Float,
    val displayScale: Float,
)

/** 懒初始化区域解码器的单次视口调度裁决。 */
internal enum class LazyDecoderDispatch {
    /** 底图分辨率已足够，无需初始化解码器或解码瓦片 */
    BASE_ONLY,

    /** 需由调用方启动单飞异步初始化 */
    START_INIT,

    /** 初始化已在途中，完成后将自动重放最新视口 */
    INIT_IN_FLIGHT,

    /** 解码器已就绪，可直接调度可见瓦片 */
    DECODE_TILES,

    /** 格式不支持或控制器已释放，保持底图安全降级显示 */
    UNSUPPORTED_OR_RELEASED,
}

/** 视口调度裁决与单调视口序号（用于守卫异步懒初始化完成后的重放不覆写更新视口）。 */
internal data class ViewportDispatchResult(
    val dispatch: LazyDecoderDispatch,
    val seq: Long,
)

/** 懒初始化完成结果（含捕获时的视口快照与期望视口序号）。 */
internal data class LazyDecoderInitResult(
    val installed: Boolean,
    val replayViewport: ViewportSnapshot?,
    val expectedSeq: Long,
)

/**
 * 纯 JVM 懒初始化区域解码器状态机（单飞异步初始化 + 视口序号守卫重放 + 不可用降级 + 竞态安全释放）：
 * - 首帧不放大（`planSampleSize >= baseLayerSampleSize`）绝不触发解码器创建；
 * - 缩放期间多次请求合并为单飞初始化并递增 [viewportSeq]，初始化完成仅当 `viewportSeq == expectedSeq`
 *   时才重放 [lastViewport]，绝不跨线程覆写主线程已推进的最新视口/层级；
 * - 初始化完成时若控制器已释放，返回 `installed = false` 由调用方即时回收新解码器。
 */
internal class LazyRegionDecoderState<D : Any> {
    private val lock = Any()

    @Volatile
    var decoder: D? = null
        private set

    @Volatile
    var decoderUnsupported: Boolean = false
        private set

    @Volatile
    var lastViewport: ViewportSnapshot? = null
        private set

    @Volatile
    var isReleased: Boolean = false
        private set

    private var initInFlight: Boolean = false
    private var viewportSeq: Long = 0L

    val currentViewportSeq: Long
        get() = synchronized(lock) { viewportSeq }

    fun onViewportRequested(
        viewport: ViewportSnapshot,
        planSampleSize: Int,
        baseLayerSampleSize: Int,
        hasTiles: Boolean,
    ): ViewportDispatchResult = synchronized(lock) {
        viewportSeq += 1L
        val seq = viewportSeq
        if (isReleased) return ViewportDispatchResult(LazyDecoderDispatch.UNSUPPORTED_OR_RELEASED, seq)
        lastViewport = viewport
        if (planSampleSize >= baseLayerSampleSize || !hasTiles) {
            return ViewportDispatchResult(LazyDecoderDispatch.BASE_ONLY, seq)
        }
        if (decoderUnsupported) return ViewportDispatchResult(LazyDecoderDispatch.UNSUPPORTED_OR_RELEASED, seq)
        if (decoder != null) return ViewportDispatchResult(LazyDecoderDispatch.DECODE_TILES, seq)
        if (initInFlight) return ViewportDispatchResult(LazyDecoderDispatch.INIT_IN_FLIGHT, seq)
        initInFlight = true
        ViewportDispatchResult(LazyDecoderDispatch.START_INIT, seq)
    }

    fun onInitSucceeded(created: D): LazyDecoderInitResult = synchronized(lock) {
        initInFlight = false
        if (isReleased || decoder != null) {
            LazyDecoderInitResult(installed = false, replayViewport = null, expectedSeq = 0L)
        } else {
            decoder = created
            LazyDecoderInitResult(
                installed = true,
                replayViewport = lastViewport,
                expectedSeq = viewportSeq,
            )
        }
    }

    fun isViewportCurrent(expectedSeq: Long): Boolean = synchronized(lock) {
        !isReleased && viewportSeq == expectedSeq
    }

    fun onInitFailed() {
        synchronized(lock) {
            initInFlight = false
            if (!isReleased) {
                decoderUnsupported = true
            }
        }
    }

    fun onInitCancelled() {
        synchronized(lock) {
            initInFlight = false
        }
    }

    fun release(): D? = synchronized(lock) {
        if (isReleased) return null
        isReleased = true
        viewportSeq += 1L
        initInFlight = false
        lastViewport = null
        val active = decoder
        decoder = null
        active
    }
}

/** 在 IO 线程零像素开销探测本地原图文件的真实展示宽高与 EXIF 方向。 */
internal suspend fun probeLocalImageBounds(file: File): ProbedImageBounds? = withContext(Dispatchers.IO) {
    val options = BitmapFactory.Options().apply { inJustDecodeBounds = true }
    BitmapFactory.decodeFile(file.absolutePath, options)
    val rawW = options.outWidth
    val rawH = options.outHeight
    if (rawW <= 0 || rawH <= 0) return@withContext null
    val transform = readExifTransform(file)
    val (logicalW, logicalH) = logicalDimensionsForExif(rawW, rawH, transform)
    ProbedImageBounds(
        rawWidth = rawW,
        rawHeight = rawH,
        logicalWidth = logicalW,
        logicalHeight = logicalH,
        exifTransform = transform,
    )
}

internal fun readExifTransform(file: File): ExifTransform = runCatching {
    val tag = ExifInterface(file.absolutePath).getAttributeInt(
        ExifInterface.TAG_ORIENTATION,
        ExifInterface.ORIENTATION_NORMAL,
    )
    exifTransformFromTag(tag)
}.getOrDefault(ExifTransform.NORMAL)

/**
 * 计算 Android P+ `ImageDecoder.setTargetSize(targetW, targetH)` 的目标像素尺寸：
 * - 长边 `<= maxLongEdge` 时原样返回（绝不放大）；
 * - 长边超限时等比缩放使长边精确等于 [maxLongEdge]，短边保底 `>= 1`（防超长细图零宽高异常）。
 */
internal fun computeImageDecoderTargetSize(
    width: Int,
    height: Int,
    maxLongEdge: Int = BASE_LAYER_MAX_LONG_SIDE_PX,
): Pair<Int, Int> {
    if (width <= 0 || height <= 0) {
        return width.coerceAtLeast(1) to height.coerceAtLeast(1)
    }
    if (maxLongEdge <= 0) return width to height
    val longEdge = maxOf(width, height)
    if (longEdge <= maxLongEdge) return width to height
    return if (width >= height) {
        val scaledHeight = (height.toDouble() * maxLongEdge.toDouble() / width.toDouble())
            .roundToInt()
            .coerceIn(1, maxLongEdge)
        maxLongEdge to scaledHeight
    } else {
        val scaledWidth = (width.toDouble() * maxLongEdge.toDouble() / height.toDouble())
            .roundToInt()
            .coerceIn(1, maxLongEdge)
        scaledWidth to maxLongEdge
    }
}

@RequiresApi(Build.VERSION_CODES.P)
private fun decodeBaseBitmapWithImageDecoder(file: File): Bitmap? = runCatching {
    val source = ImageDecoder.createSource(file)
    ImageDecoder.decodeBitmap(source) { decoder, info, _ ->
        decoder.allocator = ImageDecoder.ALLOCATOR_HARDWARE
        val (targetW, targetH) = computeImageDecoderTargetSize(
            width = info.size.width,
            height = info.size.height,
        )
        decoder.setTargetSize(targetW, targetH)
    }
}.onFailure { error ->
    Log.w(TAG_IMAGE_DECODER, "ImageDecoder HARDWARE 底图解码失败，回退 BitmapFactory 路径", error)
}.getOrNull()

private const val TAG_IMAGE_DECODER = "QimengTile"

/**
 * 仅解码屏幕适配底图（长边 `≤ 2048px` + EXIF 方向校正），绝不触发 `BitmapRegionDecoder` 索引扫描。
 * - API 28+ 优先走原生 `ImageDecoder` + `ALLOCATOR_HARDWARE`（GPU 显存零拷贝，内置 EXIF 旋转与精确缩放）；
 * - 解码失败/返回空或 `< API 28` 无缝回退 `BitmapFactory` + `applyExifTransformBitmap` 路径；
 * 供首帧直出与 `PreloadMode.BASE_AND_DISK` 邻位底图预热共用。
 */
internal suspend fun decodeTiledBaseBitmap(
    file: File,
    bounds: ProbedImageBounds,
): CachedTiledBase? = withContext(Dispatchers.IO) {
    val baseSampleSize = computeBaseLayerSampleSize(bounds.logicalWidth, bounds.logicalHeight)
    if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.P) {
        val hardwareBase = decodeBaseBitmapWithImageDecoder(file)
        if (hardwareBase != null) {
            if (!coroutineContext.isActive) {
                runCatching { if (!hardwareBase.isRecycled) hardwareBase.recycle() }
                return@withContext null
            }
            return@withContext CachedTiledBase(
                baseBitmap = hardwareBase,
                baseLayerSampleSize = baseSampleSize,
                bounds = bounds,
            )
        }
        if (!coroutineContext.isActive) return@withContext null
    }
    val baseOptions = BitmapFactory.Options().apply {
        inSampleSize = baseSampleSize
        inPreferredConfig = Bitmap.Config.ARGB_8888
    }
    val rawBase = runCatching {
        BitmapFactory.decodeFile(file.absolutePath, baseOptions)
    }.getOrNull() ?: return@withContext null
    if (!coroutineContext.isActive) {
        runCatching { if (!rawBase.isRecycled) rawBase.recycle() }
        return@withContext null
    }
    val oriented = runCatching {
        applyExifTransformBitmap(rawBase, bounds.exifTransform)
    }.getOrElse {
        runCatching { if (!rawBase.isRecycled) rawBase.recycle() }
        return@withContext null
    }
    if (!coroutineContext.isActive) {
        runCatching { if (!oriented.isRecycled) oriented.recycle() }
        return@withContext null
    }
    CachedTiledBase(
        baseBitmap = oriented,
        baseLayerSampleSize = baseSampleSize,
        bounds = bounds,
    )
}

internal fun applyExifTransformBitmap(source: Bitmap, transform: ExifTransform): Bitmap {
    if (transform.isIdentity) return source
    val matrix = Matrix()
    if (transform.flipHorizontal) {
        matrix.postScale(-1f, 1f)
    }
    if (transform.rotationDegrees != 0) {
        matrix.postRotate(transform.rotationDegrees.toFloat())
    }
    val transformed = Bitmap.createBitmap(
        source,
        0,
        0,
        source.width,
        source.height,
        matrix,
        true,
    )
    if (transformed !== source) {
        source.recycle()
    }
    return transformed
}

/**
 * 超大图 1:1 原始像素无损分块瓦片渲染控制器（`P6.5-4b` / `D-23` #1）：
 * - 持有 [OriginalFileLease] 直至 [release]，防止 `BitmapRegionDecoder` 读盘期间被磁盘 LRU 驱逐；
 * - **首帧与 `BitmapRegionDecoder` 彻底解耦**：打开阶段只解 `≤ 2048px` 底图（或 0ms 复用 [TiledBaseBitmapCache]）
 *   立即上屏；仅当用户缩放至 `plan.sampleSize < baseLayerSampleSize` 时在 [decodeScope] 单飞异步懒初始化
 *   `BitmapRegionDecoder`，初始化完毕自动重放可见瓦片并触发重绘；
 * - 瓦片 LRU 严格稳控在 `30~50 MB` RAM（默认 44 MiB），随 [onMemoryPressure] 与视图离窗即时缩容或清空；
 * - 对 `BitmapRegionDecoder` 的全部区域解码、安装与 `recycle()` 统一持 [decoderLock] 守卫；
 *   [release] 绝不主动 `recycle()` 共享自 [TiledBaseBitmapCache] 的 [baseBitmap]，交由 GC 回收防绘制竞态。
 */
internal class TiledOriginalImageController private constructor(
    private val lease: OriginalFileLease,
    val baseBitmap: Bitmap,
    val baseLayerSampleSize: Int,
    private val rawWidth: Int,
    private val rawHeight: Int,
    val logicalWidth: Int,
    val logicalHeight: Int,
    private val exifTransform: ExifTransform,
    initialPressure: MemoryPressure,
) {

    data class DrawableTile(
        val key: TileKey,
        val logicalRect: PixelRect,
        val bitmap: Bitmap,
    )

    private val decoderLock = Any()
    private val cacheLock = Any()
    private val decoderState = LazyRegionDecoderState<BitmapRegionDecoder>()

    @Volatile
    private var activeSampleSize: Int = baseLayerSampleSize

    @Volatile
    private var invalidateCallback: (() -> Unit)? = null

    private val tileCache = BoundedTileCache<DrawableTile>(
        initialMaxBytes = tileBudgetForPressure(initialPressure),
    )
    private val inFlightJobs = HashMap<TileKey, Job>()
    private var decoderInitJob: Job? = null

    @OptIn(ExperimentalCoroutinesApi::class)
    private val decodeScope = CoroutineScope(
        SupervisorJob() + Dispatchers.IO.limitedParallelism(MAX_CONCURRENT_TILE_DECODES),
    )

    fun setInvalidateCallback(callback: (() -> Unit)?) {
        invalidateCallback = callback
    }

    /** 根据当前逻辑视口与缩放倍率调度可见瓦片解码，并按需单飞懒初始化 `BitmapRegionDecoder`。 */
    fun updateViewport(
        visibleLeft: Float,
        visibleTop: Float,
        visibleRight: Float,
        visibleBottom: Float,
        displayScale: Float,
    ) {
        if (decoderState.isReleased) return
        val viewport = ViewportSnapshot(
            visibleLeft = visibleLeft,
            visibleTop = visibleTop,
            visibleRight = visibleRight,
            visibleBottom = visibleBottom,
            displayScale = displayScale,
        )
        val plan = planVisibleTiles(
            imageWidth = logicalWidth,
            imageHeight = logicalHeight,
            visibleLeft = visibleLeft,
            visibleTop = visibleTop,
            visibleRight = visibleRight,
            visibleBottom = visibleBottom,
            displayScale = displayScale,
            baseLayerSampleSize = baseLayerSampleSize,
        )
        val requestResult = decoderState.onViewportRequested(
            viewport = viewport,
            planSampleSize = plan.sampleSize,
            baseLayerSampleSize = baseLayerSampleSize,
            hasTiles = plan.tiles.isNotEmpty(),
        )
        synchronized(cacheLock) {
            if (!decoderState.isViewportCurrent(requestResult.seq)) return
            activeSampleSize = plan.sampleSize
            when (requestResult.dispatch) {
                LazyDecoderDispatch.BASE_ONLY,
                LazyDecoderDispatch.UNSUPPORTED_OR_RELEASED,
                -> {
                    cancelStaleTilesLocked(emptySet())
                }

                LazyDecoderDispatch.START_INIT -> {
                    decoderInitJob = decodeScope.launch {
                        initializeRegionDecoderAsync()
                    }
                }

                LazyDecoderDispatch.INIT_IN_FLIGHT -> Unit

                LazyDecoderDispatch.DECODE_TILES -> {
                    scheduleTilesLocked(plan)
                }
            }
        }
    }

    /** 获取当前帧可直接绘制到 GPU Canvas 的已缓存瓦片快照（先画匹配当前层级的瓦片）。 */
    fun tilesForDraw(): List<DrawableTile> {
        if (decoderState.isReleased) return emptyList()
        val targetSample = activeSampleSize
        return synchronized(cacheLock) {
            if (decoderState.isReleased) return emptyList()
            val all = tileCache.snapshotEntries()
            if (all.isEmpty()) return emptyList()
            val exact = ArrayList<DrawableTile>()
            for ((key, tile) in all) {
                if (key.sampleSize == targetSample && !tile.bitmap.isRecycled) {
                    exact += tile
                }
            }
            exact
        }
    }

    /** 响应全局内存压力分级（MODERATE 缩至 24 MiB，CRITICAL 立即清空瓦片仅保留底图）。 */
    fun onMemoryPressure(pressure: MemoryPressure) {
        if (decoderState.isReleased) return
        val newBudget = tileBudgetForPressure(pressure)
        synchronized(cacheLock) {
            if (newBudget <= 0L) {
                inFlightJobs.values.forEach(Job::cancel)
                inFlightJobs.clear()
            }
            tileCache.setMaxBytes(newBudget)
        }
        invalidateCallback?.invoke()
    }

    /** 视图离窗时立即释放全部瓦片位图内存，保留底图与租约待重新挂窗时按需再解。 */
    fun trimForDetach() {
        synchronized(cacheLock) {
            inFlightJobs.values.forEach(Job::cancel)
            inFlightJobs.clear()
            tileCache.clear()
        }
    }

    /**
     * 换图/离页终态释放：取消后台解码与懒初始化协程、清空瓦片、持锁回收已建 `BitmapRegionDecoder`
     * 并关闭原图文件租约；不主动 `recycle()` [baseBitmap]（可能被 [TiledBaseBitmapCache] 共享）。
     */
    fun release() {
        if (decoderState.isReleased) return
        invalidateCallback = null
        val decoderToRecycle = synchronized(decoderLock) {
            decoderState.release()
        }
        decodeScope.cancel()
        synchronized(cacheLock) {
            decoderInitJob?.cancel()
            decoderInitJob = null
            inFlightJobs.clear()
            tileCache.clear()
        }
        if (decoderToRecycle != null) {
            synchronized(decoderLock) {
                runCatching {
                    if (!decoderToRecycle.isRecycled) decoderToRecycle.recycle()
                }
            }
        }
        lease.close()
    }

    private fun cancelStaleTilesLocked(wantedKeys: Set<TileKey>) {
        if (decoderState.isReleased) return
        val staleIterator = inFlightJobs.entries.iterator()
        while (staleIterator.hasNext()) {
            val entry = staleIterator.next()
            if (entry.key !in wantedKeys) {
                entry.value.cancel()
                staleIterator.remove()
            }
        }
    }

    private fun scheduleTilesLocked(plan: TileViewportPlan) {
        if (decoderState.isReleased) return
        val wantedKeys = plan.tiles.mapTo(HashSet(plan.tiles.size)) { it.key }
        cancelStaleTilesLocked(wantedKeys)
        if (tileCache.maxBytes <= 0L) return
        val toLaunch = ArrayList<PlannedTile>()
        for (tile in plan.tiles) {
            if (tileCache.containsKey(tile.key) || inFlightJobs.containsKey(tile.key)) continue
            toLaunch += tile
        }
        for (tile in toLaunch) {
            val job = decodeScope.launch {
                decodeAndStoreTile(tile, coroutineContext.job)
            }
            inFlightJobs[tile.key] = job
        }
    }

    /** 仅当视口序号仍等于 [expectedSeq] 时重放可见瓦片，防止后台初始化线程覆写主线程已推进的最新视口。 */
    private fun replayViewportIfCurrent(viewport: ViewportSnapshot, expectedSeq: Long) {
        if (!decoderState.isViewportCurrent(expectedSeq)) return
        val plan = planVisibleTiles(
            imageWidth = logicalWidth,
            imageHeight = logicalHeight,
            visibleLeft = viewport.visibleLeft,
            visibleTop = viewport.visibleTop,
            visibleRight = viewport.visibleRight,
            visibleBottom = viewport.visibleBottom,
            displayScale = viewport.displayScale,
            baseLayerSampleSize = baseLayerSampleSize,
        )
        val applied = synchronized(cacheLock) {
            if (!decoderState.isViewportCurrent(expectedSeq)) return@synchronized false
            activeSampleSize = plan.sampleSize
            if (plan.sampleSize >= baseLayerSampleSize || plan.tiles.isEmpty()) {
                cancelStaleTilesLocked(emptySet())
            } else {
                scheduleTilesLocked(plan)
            }
            true
        }
        if (applied && decoderState.isViewportCurrent(expectedSeq)) {
            invalidateCallback?.invoke()
        }
    }

    private fun initializeRegionDecoderAsync() {
        if (decoderState.isReleased) {
            decoderState.onInitCancelled()
            return
        }
        val created = try {
            createRegionDecoder(lease.file)
        } catch (cancelled: CancellationException) {
            decoderState.onInitCancelled()
            throw cancelled
        } catch (e: IOException) {
            Log.w(TAG, "懒初始化 BitmapRegionDecoder 读取/格式不支持，保持底图展示", e)
            null
        } catch (e: IllegalArgumentException) {
            Log.w(TAG, "懒初始化 BitmapRegionDecoder 参数/格式不支持，保持底图展示", e)
            null
        } catch (oom: OutOfMemoryError) {
            Log.w(TAG, "懒初始化 BitmapRegionDecoder OOM，保持底图展示", oom)
            null
        }

        if (created == null) {
            decoderState.onInitFailed()
            return
        }

        val initResult = synchronized(decoderLock) {
            decoderState.onInitSucceeded(created)
        }
        if (!initResult.installed) {
            runCatching { if (!created.isRecycled) created.recycle() }
            return
        }

        val replayViewport = initResult.replayViewport
        if (replayViewport != null) {
            replayViewportIfCurrent(replayViewport, initResult.expectedSeq)
        }
    }

    private fun removeInFlightIfMatchesLocked(key: TileKey, job: Job) {
        if (inFlightJobs[key] === job) {
            inFlightJobs.remove(key)
        }
    }

    private fun decodeAndStoreTile(tile: PlannedTile, currentJob: Job) {
        try {
            if (decoderState.isReleased || !currentJob.isActive) return
            val rawRect = mapLogicalRectToRawRect(
                logicalRect = tile.logicalRect,
                rawWidth = rawWidth,
                rawHeight = rawHeight,
                transform = exifTransform,
            )
            if (rawRect.isEmpty) return

            val options = BitmapFactory.Options().apply {
                inSampleSize = tile.key.sampleSize
                inPreferredConfig = Bitmap.Config.ARGB_8888
            }
            val androidRect = Rect(rawRect.left, rawRect.top, rawRect.right, rawRect.bottom)
            val rawBitmap = synchronized(decoderLock) {
                val activeDecoder = decoderState.decoder
                if (decoderState.isReleased || !currentJob.isActive || activeDecoder == null || activeDecoder.isRecycled) {
                    null
                } else {
                    runCatching { activeDecoder.decodeRegion(androidRect, options) }
                        .onFailure { Log.w(TAG, "decodeRegion 失败 sample=${tile.key.sampleSize}", it) }
                        .getOrNull()
                }
            } ?: return

            if (decoderState.isReleased || !currentJob.isActive) {
                runCatching { rawBitmap.recycle() }
                return
            }
            val orientedBitmap = applyExifTransformBitmap(rawBitmap, exifTransform)
            val byteCount = orientedBitmap.allocationByteCount.toLong().coerceAtLeast(tile.estimatedBytes)
            val stored = synchronized(cacheLock) {
                // 仅在映射仍指向当前 Job 时移除，避免取消后迟到的旧任务误删同 key 新入队的 Job。
                removeInFlightIfMatchesLocked(tile.key, currentJob)
                if (decoderState.isReleased || !currentJob.isActive || tileCache.maxBytes <= 0L) {
                    false
                } else {
                    tileCache.put(
                        key = tile.key,
                        value = DrawableTile(tile.key, tile.logicalRect, orientedBitmap),
                        sizeBytes = byteCount,
                    )
                }
            }
            if (stored) {
                invalidateCallback?.invoke()
            } else {
                runCatching { orientedBitmap.recycle() }
            }
        } catch (cancelled: CancellationException) {
            throw cancelled
        } catch (oom: OutOfMemoryError) {
            Log.w(TAG, "瓦片解码 OOM，立即收缩瓦片缓存", oom)
            synchronized(cacheLock) {
                tileCache.clear()
            }
        } finally {
            synchronized(cacheLock) {
                removeInFlightIfMatchesLocked(tile.key, currentJob)
            }
        }
    }

    companion object {
        private const val TAG = "QimengTile"
        private const val MAX_CONCURRENT_TILE_DECODES = 2

        /** 0ms 复用 [TiledBaseBitmapCache] 命中底图直接构造懒瓦片控制器（移交 [lease] 所有权）。 */
        fun openFromCachedBase(
            lease: OriginalFileLease,
            cachedBase: CachedTiledBase,
            initialPressure: MemoryPressure,
        ): TiledOriginalImageController = TiledOriginalImageController(
            lease = lease,
            baseBitmap = cachedBase.baseBitmap,
            baseLayerSampleSize = cachedBase.baseLayerSampleSize,
            rawWidth = cachedBase.bounds.rawWidth,
            rawHeight = cachedBase.bounds.rawHeight,
            logicalWidth = cachedBase.bounds.logicalWidth,
            logicalHeight = cachedBase.bounds.logicalHeight,
            exifTransform = cachedBase.bounds.exifTransform,
            initialPressure = initialPressure,
        )

        /**
         * 为本地原图文件打开懒瓦片控制器：
         * 首帧仅解码 `≤ 2048px` 底图立即返回，不创建 `BitmapRegionDecoder`；
         * 若底图解码失败则返回 null 且**不关闭调用方传入的 [lease]**（仅在成功返回后移交 [lease] 所有权）。
         */
        suspend fun open(
            lease: OriginalFileLease,
            bounds: ProbedImageBounds,
            initialPressure: MemoryPressure,
        ): TiledOriginalImageController? = withContext(Dispatchers.IO) {
            val decodedBase = decodeTiledBaseBitmap(lease.file, bounds) ?: return@withContext null
            coroutineContext.ensureActive()
            openFromCachedBase(
                lease = lease,
                cachedBase = decodedBase,
                initialPressure = initialPressure,
            )
        }

        private fun createRegionDecoder(file: File): BitmapRegionDecoder? =
            if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.S) {
                BitmapRegionDecoder.newInstance(file.absolutePath)
            } else {
                @Suppress("DEPRECATION")
                BitmapRegionDecoder.newInstance(file.absolutePath, false)
            }
    }
}
