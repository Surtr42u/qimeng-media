package media.qimeng.app.feature.detail.image

import kotlin.math.ceil
import kotlin.math.floor
import kotlin.math.hypot
import kotlin.math.max
import kotlin.math.min
import media.qimeng.app.core.data.prefetch.MemoryPressure

/** 硬件直出安全长边上限（px）：`≤ 4096` 走 GPU 硬件位图，`> 4096` 走 1:1 分块瓦片渲染。 */
internal const val HARDWARE_SAFE_MAX_DIMENSION_PX = 4096

/** 超大图首屏适配底图长边上限（px）：快速解出即刻上屏且安全驻留硬件渲染层。 */
internal const val BASE_LAYER_MAX_LONG_SIDE_PX = 2048

/** 单块解码瓦片最大边长（px）：每块 ≤ 1024×1024（≤ 4 MiB ARGB_8888），全程 GPU 硬件直渲。 */
internal const val TILE_SIZE_PX = 1024

/** 每像素字节数（ARGB_8888）。 */
private const val BYTES_PER_PIXEL_ARGB_8888 = 4L

/** 正常内存水位下瓦片 LRU 上限（44 MiB，稳控 30~50 MB RAM 区间）。 */
internal const val TILE_CACHE_BUDGET_NORMAL_BYTES = 44L * 1024L * 1024L

/** 中度内存压力下瓦片 LRU 上限（24 MiB）。 */
internal const val TILE_CACHE_BUDGET_MODERATE_BYTES = 24L * 1024L * 1024L

/** 临界内存压力下瓦片 LRU 上限（0 B：立即回收全部瓦片，仅保留轻量底图）。 */
internal const val TILE_CACHE_BUDGET_CRITICAL_BYTES = 0L

/** 普通图最大缩放倍率下限（与历史冻结手势 5x 一致）。 */
internal const val DEFAULT_MAX_ZOOM_SCALE = 5f

/** 超大图 1:1 原始像素查看倍率余量（允许查看至真 1:1 并额外放大 1.5x）。 */
internal const val TILED_ONE_TO_ONE_HEADROOM = 1.5f

/** 超大图最大缩放倍率硬上限，防极端超高分辨率图矩阵数值溢出。 */
internal const val TILED_MAX_ZOOM_CAP = 16f

/** 瓦片网格唯一键（逻辑展示坐标系）。 */
internal data class TileKey(
    val sampleSize: Int,
    val col: Int,
    val row: Int,
)

/** 整数像素矩形（纯 Kotlin，便于 JVM 单测）。 */
internal data class PixelRect(
    val left: Int,
    val top: Int,
    val right: Int,
    val bottom: Int,
) {
    val width: Int get() = (right - left).coerceAtLeast(0)
    val height: Int get() = (bottom - top).coerceAtLeast(0)
    val isEmpty: Boolean get() = width <= 0 || height <= 0
}

/** 单个计划解码的瓦片及其逻辑坐标与预估内存占用。 */
internal data class PlannedTile(
    val key: TileKey,
    val logicalRect: PixelRect,
    val estimatedBytes: Long,
)

/** 当前视口所需的瓦片解码计划（按距视口中心升序排列，中心区域最先清晰）。 */
internal data class TileViewportPlan(
    val sampleSize: Int,
    val tiles: List<PlannedTile>,
)

/** EXIF 方向变换（与 `android.media.ExifInterface.ORIENTATION_*` 一一对应）。 */
internal enum class ExifTransform(
    val rotationDegrees: Int,
    val flipHorizontal: Boolean,
) {
    NORMAL(0, false),
    FLIP_HORIZONTAL(0, true),
    ROTATE_180(180, false),
    FLIP_VERTICAL(180, true),
    TRANSPOSE(270, true),
    ROTATE_90(90, false),
    TRANSVERSE(90, true),
    ROTATE_270(270, false),
    ;

    val swapsDimensions: Boolean
        get() = rotationDegrees == 90 || rotationDegrees == 270

    val isIdentity: Boolean
        get() = this == NORMAL
}

/** 将 `ExifInterface.ORIENTATION_*` 常量（1..8）映射为 [ExifTransform]。 */
internal fun exifTransformFromTag(exifOrientation: Int): ExifTransform = when (exifOrientation) {
    2 -> ExifTransform.FLIP_HORIZONTAL
    3 -> ExifTransform.ROTATE_180
    4 -> ExifTransform.FLIP_VERTICAL
    5 -> ExifTransform.TRANSPOSE
    6 -> ExifTransform.ROTATE_90
    7 -> ExifTransform.TRANSVERSE
    8 -> ExifTransform.ROTATE_270
    else -> ExifTransform.NORMAL
}

/** 计算经过 EXIF 校正后的逻辑展示宽高。 */
internal fun logicalDimensionsForExif(
    rawWidth: Int,
    rawHeight: Int,
    transform: ExifTransform,
): Pair<Int, Int> = if (transform.swapsDimensions) rawHeight to rawWidth else rawWidth to rawHeight

/**
 * 将逻辑展示坐标矩形映射回文件原始像素矩形（供 `BitmapRegionDecoder.decodeRegion` 裁切）。
 * 变换语义遵循标准 EXIF：先水平镜像（若 [ExifTransform.flipHorizontal] 为真），再顺时针旋转 [ExifTransform.rotationDegrees]。
 */
internal fun mapLogicalRectToRawRect(
    logicalRect: PixelRect,
    rawWidth: Int,
    rawHeight: Int,
    transform: ExifTransform,
): PixelRect {
    if (logicalRect.isEmpty || rawWidth <= 0 || rawHeight <= 0) {
        return PixelRect(0, 0, 0, 0)
    }
    val (logW, logH) = logicalDimensionsForExif(rawWidth, rawHeight, transform)
    val l = logicalRect.left.coerceIn(0, logW)
    val t = logicalRect.top.coerceIn(0, logH)
    val r = logicalRect.right.coerceIn(l, logW)
    val b = logicalRect.bottom.coerceIn(t, logH)
    if (l >= r || t >= b) return PixelRect(0, 0, 0, 0)

    // 先做逆旋转（从最终展示坐标回到镜像后的中间坐标），再做逆镜像（回到原始文件坐标）。
    val unrotated = when (transform.rotationDegrees) {
        90 -> PixelRect(left = t, top = rawHeight - r, right = b, bottom = rawHeight - l)
        180 -> PixelRect(left = rawWidth - r, top = rawHeight - b, right = rawWidth - l, bottom = rawHeight - t)
        270 -> PixelRect(left = rawWidth - b, top = l, right = rawWidth - t, bottom = r)
        else -> PixelRect(left = l, top = t, right = r, bottom = b)
    }
    return if (transform.flipHorizontal) {
        PixelRect(
            left = (rawWidth - unrotated.right).coerceIn(0, rawWidth),
            top = unrotated.top.coerceIn(0, rawHeight),
            right = (rawWidth - unrotated.left).coerceIn(0, rawWidth),
            bottom = unrotated.bottom.coerceIn(0, rawHeight),
        )
    } else {
        PixelRect(
            left = unrotated.left.coerceIn(0, rawWidth),
            top = unrotated.top.coerceIn(0, rawHeight),
            right = unrotated.right.coerceIn(0, rawWidth),
            bottom = unrotated.bottom.coerceIn(0, rawHeight),
        )
    }
}

/** 计算首屏适配底图所需的最小 2 的幂 `inSampleSize`，使长边不超过 [maxLongSidePx]。 */
internal fun computeBaseLayerSampleSize(
    imageWidth: Int,
    imageHeight: Int,
    maxLongSidePx: Int = BASE_LAYER_MAX_LONG_SIDE_PX,
): Int {
    val longSide = max(imageWidth, imageHeight)
    if (longSide <= 0 || maxLongSidePx <= 0) return 1
    var sampleSize = 1
    while (longSide / sampleSize > maxLongSidePx) {
        sampleSize *= 2
    }
    return sampleSize
}

/**
 * 计算当前缩放倍率下瓦片所需的 2 的幂 `inSampleSize`：
 * - [displayScale] 为「每个原始图像像素对应的屏幕物理像素数」；
 * - 当接近或达到 1:1 原始像素（`1 / displayScale < 2`）及继续放大时，精确落到 **`inSampleSize = 1`**。
 */
internal fun computeTileSampleSize(displayScale: Float): Int {
    if (!displayScale.isFinite() || displayScale <= 0f) return 1
    val imagePixelsPerScreenPixel = 1f / displayScale
    if (imagePixelsPerScreenPixel < 2f) return 1
    var sampleSize = 1
    while (sampleSize * 2 <= imagePixelsPerScreenPixel) {
        sampleSize *= 2
    }
    return sampleSize
}

/**
 * 动态计算最大允许缩放倍率：
 * - 普通图维持历史冻结的 [DEFAULT_MAX_ZOOM_SCALE]（5x）；
 * - 超大图瓦片模式放宽至足以无损查看真 1:1 原始像素并留 1.5x 余量，上限 [TILED_MAX_ZOOM_CAP]（16x）。
 */
internal fun computeMaxZoomScale(
    imageWidth: Int,
    imageHeight: Int,
    viewWidth: Int,
    viewHeight: Int,
    tiled: Boolean,
): Float {
    if (!tiled || imageWidth <= 0 || imageHeight <= 0 || viewWidth <= 0 || viewHeight <= 0) {
        return DEFAULT_MAX_ZOOM_SCALE
    }
    val baseScale = min(viewWidth.toFloat() / imageWidth.toFloat(), viewHeight.toFloat() / imageHeight.toFloat())
    if (!baseScale.isFinite() || baseScale <= 0f) return DEFAULT_MAX_ZOOM_SCALE
    val neededForOneToOne = (1f / baseScale) * TILED_ONE_TO_ONE_HEADROOM
    return max(DEFAULT_MAX_ZOOM_SCALE, neededForOneToOne).coerceAtMost(TILED_MAX_ZOOM_CAP)
}

/** 按当前系统内存水位推导瓦片 LRU 缓存上限字节数（正常 44 MiB / 中压 24 MiB / 临界 0 B）。 */
internal fun tileBudgetForPressure(pressure: MemoryPressure): Long = when (pressure) {
    MemoryPressure.NORMAL -> TILE_CACHE_BUDGET_NORMAL_BYTES
    MemoryPressure.MODERATE -> TILE_CACHE_BUDGET_MODERATE_BYTES
    MemoryPressure.CRITICAL -> TILE_CACHE_BUDGET_CRITICAL_BYTES
}

/**
 * 纯函数视口瓦片规划器：
 * - 若底图分辨率已足够清晰（`desiredSampleSize >= baseLayerSampleSize`），返回空瓦片表避免无效解码；
 * - 否则将可见区域裁剪至 `[0, imageWidth] × [0, imageHeight]`，按 `TILE_SIZE_PX * sampleSize` 切分网格
 *   （保证每块解码出的位图尺寸 `≤ 1024×1024`），并按距视口中心距离升序输出。
 */
internal fun planVisibleTiles(
    imageWidth: Int,
    imageHeight: Int,
    visibleLeft: Float,
    visibleTop: Float,
    visibleRight: Float,
    visibleBottom: Float,
    displayScale: Float,
    baseLayerSampleSize: Int,
    tileSizePx: Int = TILE_SIZE_PX,
): TileViewportPlan {
    if (imageWidth <= 0 || imageHeight <= 0 || tileSizePx <= 0) {
        return TileViewportPlan(sampleSize = max(1, baseLayerSampleSize), tiles = emptyList())
    }
    val desiredSampleSize = computeTileSampleSize(displayScale)
    if (desiredSampleSize >= max(1, baseLayerSampleSize)) {
        return TileViewportPlan(sampleSize = max(1, baseLayerSampleSize), tiles = emptyList())
    }

    val clampedLeft = visibleLeft.coerceIn(0f, imageWidth.toFloat())
    val clampedTop = visibleTop.coerceIn(0f, imageHeight.toFloat())
    val clampedRight = visibleRight.coerceIn(clampedLeft, imageWidth.toFloat())
    val clampedBottom = visibleBottom.coerceIn(clampedTop, imageHeight.toFloat())
    if (clampedRight <= clampedLeft || clampedBottom <= clampedTop) {
        return TileViewportPlan(sampleSize = desiredSampleSize, tiles = emptyList())
    }

    val tileSpan = tileSizePx * desiredSampleSize
    val colStart = floor(clampedLeft / tileSpan).toInt().coerceAtLeast(0)
    val colEnd = (ceil(clampedRight / tileSpan).toInt() - 1).coerceAtLeast(colStart)
    val rowStart = floor(clampedTop / tileSpan).toInt().coerceAtLeast(0)
    val rowEnd = (ceil(clampedBottom / tileSpan).toInt() - 1).coerceAtLeast(rowStart)

    val centerX = (clampedLeft + clampedRight) / 2f
    val centerY = (clampedTop + clampedBottom) / 2f

    val candidates = ArrayList<Pair<Double, PlannedTile>>()
    for (row in rowStart..rowEnd) {
        val top = (row * tileSpan).coerceAtMost(imageHeight)
        val bottom = ((row + 1) * tileSpan).coerceAtMost(imageHeight)
        if (top >= bottom) continue
        for (col in colStart..colEnd) {
            val left = (col * tileSpan).coerceAtMost(imageWidth)
            val right = ((col + 1) * tileSpan).coerceAtMost(imageWidth)
            if (left >= right) continue
            val rect = PixelRect(left = left, top = top, right = right, bottom = bottom)
            val decodedW = ((rect.width + desiredSampleSize - 1) / desiredSampleSize).coerceAtLeast(1)
            val decodedH = ((rect.height + desiredSampleSize - 1) / desiredSampleSize).coerceAtLeast(1)
            val estimatedBytes = decodedW.toLong() * decodedH.toLong() * BYTES_PER_PIXEL_ARGB_8888
            val tileCenterX = (left + right) / 2.0
            val tileCenterY = (top + bottom) / 2.0
            val distance = hypot(tileCenterX - centerX, tileCenterY - centerY)
            candidates += distance to PlannedTile(
                key = TileKey(sampleSize = desiredSampleSize, col = col, row = row),
                logicalRect = rect,
                estimatedBytes = estimatedBytes,
            )
        }
    }
    candidates.sortBy { it.first }
    return TileViewportPlan(
        sampleSize = desiredSampleSize,
        tiles = candidates.map { it.second },
    )
}

/**
 * 有界字节容量 LRU 瓦片缓存（纯 Kotlin，非线程安全，由调用方持锁保护）：
 * 保证任何时刻 `currentBytes <= maxBytes`，并在驱逐/收紧/清空时回调 [onEvict]。
 */
internal class BoundedTileCache<V>(
    initialMaxBytes: Long,
    private val onEvict: (V) -> Unit = {},
) {
    private data class Entry<V>(
        val value: V,
        val sizeBytes: Long,
    )

    private val entries = LinkedHashMap<TileKey, Entry<V>>(16, 0.75f, true)

    var maxBytes: Long = initialMaxBytes.coerceAtLeast(0L)
        private set

    var currentBytes: Long = 0L
        private set

    val size: Int
        get() = entries.size

    fun get(key: TileKey): V? = entries[key]?.value

    fun containsKey(key: TileKey): Boolean = entries.containsKey(key)

    fun put(key: TileKey, value: V, sizeBytes: Long): Boolean {
        val safeBytes = sizeBytes.coerceAtLeast(0L)
        val previous = entries.remove(key)
        if (previous != null) {
            currentBytes = (currentBytes - previous.sizeBytes).coerceAtLeast(0L)
            if (previous.value !== value) onEvict(previous.value)
        }
        if (maxBytes <= 0L || safeBytes > maxBytes) {
            onEvict(value)
            return false
        }
        entries[key] = Entry(value, safeBytes)
        currentBytes += safeBytes
        trimToMaxBytes()
        return true
    }

    fun setMaxBytes(newMaxBytes: Long) {
        maxBytes = newMaxBytes.coerceAtLeast(0L)
        trimToMaxBytes()
    }

    fun clear() {
        if (entries.isEmpty()) return
        val evicted = entries.values.map { it.value }
        entries.clear()
        currentBytes = 0L
        evicted.forEach(onEvict)
    }

    fun snapshotEntries(): List<Pair<TileKey, V>> = entries.map { (k, v) -> k to v.value }

    private fun trimToMaxBytes() {
        val iterator = entries.entries.iterator()
        while (currentBytes > maxBytes && iterator.hasNext()) {
            val oldest = iterator.next()
            iterator.remove()
            currentBytes = (currentBytes - oldest.value.sizeBytes).coerceAtLeast(0L)
            onEvict(oldest.value.value)
        }
    }
}
