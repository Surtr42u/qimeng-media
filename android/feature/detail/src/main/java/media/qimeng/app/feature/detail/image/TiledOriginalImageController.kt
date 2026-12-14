package media.qimeng.app.feature.detail.image

import android.graphics.Bitmap
import android.graphics.BitmapFactory
import android.graphics.BitmapRegionDecoder
import android.graphics.Matrix
import android.graphics.Rect
import android.media.ExifInterface
import android.os.Build
import android.util.Log
import java.io.File
import java.io.IOException
import java.util.concurrent.atomic.AtomicReference
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.ExperimentalCoroutinesApi
import kotlinx.coroutines.Job
import kotlinx.coroutines.SupervisorJob
import kotlinx.coroutines.async
import kotlinx.coroutines.cancel
import kotlinx.coroutines.coroutineScope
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
 * 超大图 1:1 原始像素无损分块瓦片渲染控制器（`P6.5-4b` / `D-23` #1）：
 * - 持有 [OriginalFileLease] 直至 [release]，防止 `BitmapRegionDecoder` 读盘期间被磁盘 LRU 驱逐；
 * - 先解码屏幕适配底图（长边 `≤ 2048px`）即刻上屏，视口缩放/拖动时按 [planVisibleTiles] 在有界后台
 *   解码 `inSampleSize = 1` 真 1:1 原始像素瓦片（每块 `≤ 1024px`，全程 `LAYER_TYPE_HARDWARE`）；
 * - 瓦片 LRU 严格稳控在 `30~50 MB` RAM（默认 44 MiB），随 [onMemoryPressure] 与视图离窗即时缩容或清空；
 * - 对 `BitmapRegionDecoder` 的全部区域解码与 `recycle()` 统一持 [decoderLock] + [released] 双重守卫，
 *   彻底杜绝并发 `IllegalStateException`。
 */
internal class TiledOriginalImageController private constructor(
    private val lease: OriginalFileLease,
    private val decoder: BitmapRegionDecoder,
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

    @Volatile
    private var released = false

    @Volatile
    private var activeSampleSize: Int = baseLayerSampleSize

    @Volatile
    private var invalidateCallback: (() -> Unit)? = null

    private val tileCache = BoundedTileCache<DrawableTile>(
        initialMaxBytes = tileBudgetForPressure(initialPressure),
    )
    private val inFlightJobs = HashMap<TileKey, Job>()

    @OptIn(ExperimentalCoroutinesApi::class)
    private val decodeScope = CoroutineScope(
        SupervisorJob() + Dispatchers.IO.limitedParallelism(MAX_CONCURRENT_TILE_DECODES),
    )

    fun setInvalidateCallback(callback: (() -> Unit)?) {
        invalidateCallback = callback
    }

    /** 根据当前逻辑视口与缩放倍率调度可见瓦片解码，并取消滑出视口的在途解码任务。 */
    fun updateViewport(
        visibleLeft: Float,
        visibleTop: Float,
        visibleRight: Float,
        visibleBottom: Float,
        displayScale: Float,
    ) {
        if (released) return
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
        activeSampleSize = plan.sampleSize
        val wantedKeys = plan.tiles.mapTo(HashSet(plan.tiles.size)) { it.key }
        val toLaunch = ArrayList<PlannedTile>()

        synchronized(cacheLock) {
            if (released) return
            val staleIterator = inFlightJobs.entries.iterator()
            while (staleIterator.hasNext()) {
                val entry = staleIterator.next()
                if (entry.key !in wantedKeys) {
                    entry.value.cancel()
                    staleIterator.remove()
                }
            }
            if (tileCache.maxBytes <= 0L) return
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
    }

    /** 获取当前帧可直接绘制到 GPU Canvas 的已缓存瓦片快照（先画匹配当前层级的瓦片）。 */
    fun tilesForDraw(): List<DrawableTile> {
        if (released) return emptyList()
        val targetSample = activeSampleSize
        return synchronized(cacheLock) {
            if (released) return emptyList()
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
        if (released) return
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

    /** 换图/离页终态释放：取消后台解码、清空瓦片、持锁回收 `BitmapRegionDecoder` 并关闭原图文件租约。 */
    fun release() {
        if (released) return
        released = true
        invalidateCallback = null
        decodeScope.cancel()
        synchronized(cacheLock) {
            inFlightJobs.clear()
            tileCache.clear()
        }
        synchronized(decoderLock) {
            runCatching {
                if (!decoder.isRecycled) decoder.recycle()
            }
        }
        lease.close()
    }

    private fun removeInFlightIfMatchesLocked(key: TileKey, job: Job) {
        if (inFlightJobs[key] === job) {
            inFlightJobs.remove(key)
        }
    }

    private fun decodeAndStoreTile(tile: PlannedTile, currentJob: Job) {
        try {
            if (released || !currentJob.isActive) return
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
                if (released || !currentJob.isActive || decoder.isRecycled) {
                    null
                } else {
                    runCatching { decoder.decodeRegion(androidRect, options) }
                        .onFailure { Log.w(TAG, "decodeRegion 失败 sample=${tile.key.sampleSize}", it) }
                        .getOrNull()
                }
            } ?: return

            if (released || !currentJob.isActive) {
                runCatching { rawBitmap.recycle() }
                return
            }
            val orientedBitmap = applyExifTransform(rawBitmap, exifTransform)
            val byteCount = orientedBitmap.allocationByteCount.toLong().coerceAtLeast(tile.estimatedBytes)
            val stored = synchronized(cacheLock) {
                // 仅在映射仍指向当前 Job 时移除，避免取消后迟到的旧任务误删同 key 新入队的 Job。
                removeInFlightIfMatchesLocked(tile.key, currentJob)
                if (released || !currentJob.isActive || tileCache.maxBytes <= 0L) {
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

        /**
         * 尝试为本地原图文件打开 1:1 分块瓦片控制器。
         * 若文件为 `BitmapRegionDecoder` 不支持的冷门格式（如 AVIF），返回 null 由上层优雅降级为整图解码，
         * **不关闭调用方传入的 [lease]**（仅在成功构建控制器后移交 [lease] 所有权）。
         */
        suspend fun open(
            lease: OriginalFileLease,
            bounds: ProbedImageBounds,
            initialPressure: MemoryPressure,
        ): TiledOriginalImageController? = withContext(Dispatchers.IO) {
            val baseSampleSize = computeBaseLayerSampleSize(bounds.logicalWidth, bounds.logicalHeight)
            val decoderRef = AtomicReference<BitmapRegionDecoder?>(null)
            val baseRef = AtomicReference<Bitmap?>(null)
            var handedOff = false
            try {
                // 并行建 BitmapRegionDecoder 索引与解码底图，砍半超大图首帧解码延迟；
                // 任一分支失败或协程取消时统一由 atomic ref + finally 回收，不泄漏 decoder/bitmap/lease。
                val (decoder, orientedBase) = coroutineScope {
                    val decoderDeferred = async(Dispatchers.IO) {
                        val created = try {
                            createRegionDecoder(lease.file)
                        } catch (_: IOException) {
                            null
                        } catch (_: IllegalArgumentException) {
                            null
                        }
                        if (created != null) {
                            decoderRef.set(created)
                            if (!isActive) {
                                decoderRef.getAndSet(null)?.let {
                                    runCatching { if (!it.isRecycled) it.recycle() }
                                }
                                return@async null
                            }
                        }
                        created
                    }
                    val baseDeferred = async(Dispatchers.IO) {
                        val baseOptions = BitmapFactory.Options().apply {
                            inSampleSize = baseSampleSize
                            inPreferredConfig = Bitmap.Config.ARGB_8888
                        }
                        val rawBase = runCatching {
                            BitmapFactory.decodeFile(lease.file.absolutePath, baseOptions)
                        }.getOrNull() ?: return@async null
                        val oriented = runCatching {
                            applyExifTransform(rawBase, bounds.exifTransform)
                        }.getOrElse {
                            runCatching { if (!rawBase.isRecycled) rawBase.recycle() }
                            return@async null
                        }
                        baseRef.set(oriented)
                        if (!isActive) {
                            baseRef.getAndSet(null)?.let {
                                runCatching { if (!it.isRecycled) it.recycle() }
                            }
                            return@async null
                        }
                        oriented
                    }
                    decoderDeferred.await() to baseDeferred.await()
                }
                if (decoder == null || orientedBase == null) {
                    return@withContext null
                }
                coroutineContext.ensureActive()
                val controller = TiledOriginalImageController(
                    lease = lease,
                    decoder = decoder,
                    baseBitmap = orientedBase,
                    baseLayerSampleSize = baseSampleSize,
                    rawWidth = bounds.rawWidth,
                    rawHeight = bounds.rawHeight,
                    logicalWidth = bounds.logicalWidth,
                    logicalHeight = bounds.logicalHeight,
                    exifTransform = bounds.exifTransform,
                    initialPressure = initialPressure,
                )
                handedOff = true
                controller
            } finally {
                if (!handedOff) {
                    baseRef.getAndSet(null)?.let { runCatching { if (!it.isRecycled) it.recycle() } }
                    decoderRef.getAndSet(null)?.let { runCatching { if (!it.isRecycled) it.recycle() } }
                }
            }
        }

        private fun createRegionDecoder(file: File): BitmapRegionDecoder? =
            if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.S) {
                BitmapRegionDecoder.newInstance(file.absolutePath)
            } else {
                @Suppress("DEPRECATION")
                BitmapRegionDecoder.newInstance(file.absolutePath, false)
            }

        private fun applyExifTransform(source: Bitmap, transform: ExifTransform): Bitmap {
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
    }
}
