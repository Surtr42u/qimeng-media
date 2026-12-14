package media.qimeng.app.feature.detail.image

import media.qimeng.app.core.data.prefetch.MemoryPressure
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test

/**
 * 1:1 瓦片视口规划、动态缩放上限、EXIF 坐标映射与有界 LRU 瓦片缓存单测（`P6.5-4b` / `D-23` #1）。
 */
class TileViewportPlannerTest {

    @Test
    fun `底图采样率保证长边不超过2048px且为2的幂`() {
        assertEquals(1, computeBaseLayerSampleSize(2048, 1500))
        assertEquals(2, computeBaseLayerSampleSize(4096, 3000))
        assertEquals(4, computeBaseLayerSampleSize(8192, 6000))
        assertEquals(8, computeBaseLayerSampleSize(12000, 9000))
    }

    @Test
    fun `瓦片采样率在放大至接近与超过1比1时精确落到inSampleSize等于1`() {
        assertEquals(8, computeTileSampleSize(displayScale = 0.125f))
        assertEquals(4, computeTileSampleSize(displayScale = 0.25f))
        assertEquals(2, computeTileSampleSize(displayScale = 0.5f))
        // 1 / 0.6 = 1.66 < 2 → 已落到真 1:1 原始像素
        assertEquals(1, computeTileSampleSize(displayScale = 0.6f))
        assertEquals(1, computeTileSampleSize(displayScale = 1.0f))
        assertEquals(1, computeTileSampleSize(displayScale = 2.5f))
    }

    @Test
    fun `视口瓦片规划 - 未放大时复用底图零解码 放大后裁剪可见区并中心优先`() {
        val baseSample = computeBaseLayerSampleSize(8192, 8192) // 4
        // 1x 适配屏：displayScale = 1080/8192 ≈ 0.1318 -> desiredSampleSize = 4 == baseSample，无需解码瓦片
        val unzoomed = planVisibleTiles(
            imageWidth = 8192,
            imageHeight = 8192,
            visibleLeft = 0f,
            visibleTop = 0f,
            visibleRight = 8192f,
            visibleBottom = 8192f,
            displayScale = 1080f / 8192f,
            baseLayerSampleSize = baseSample,
        )
        assertTrue(unzoomed.tiles.isEmpty())

        // 1:1 查看中央视口 [2000, 2000]..[3100, 3100]（含越界视口裁剪验证）
        val oneToOne = planVisibleTiles(
            imageWidth = 8192,
            imageHeight = 8192,
            visibleLeft = 2000f,
            visibleTop = 2000f,
            visibleRight = 3100f,
            visibleBottom = 3100f,
            displayScale = 1.0f,
            baseLayerSampleSize = baseSample,
        )
        assertEquals(1, oneToOne.sampleSize)
        // [2000, 3100] 跨 col/row = 1 (1024..2048), 2 (2048..3072), 3 (3072..4096) → 3x3 = 9 块
        assertEquals(9, oneToOne.tiles.size)
        // 视口中心 (2550, 2550) 落在 (col=2, row=2)，必须排在第一位优先解码
        assertEquals(TileKey(sampleSize = 1, col = 2, row = 2), oneToOne.tiles.first().key)
        // 每块瓦片解码尺寸均严格 ≤ 1024x1024
        assertTrue(oneToOne.tiles.all { it.logicalRect.width <= TILE_SIZE_PX && it.logicalRect.height <= TILE_SIZE_PX })

        // 视口超出图片边界时应严格裁剪在 [0, imageWidth] x [0, imageHeight] 内
        val edgeClamped = planVisibleTiles(
            imageWidth = 5000,
            imageHeight = 5000,
            visibleLeft = 4500f,
            visibleTop = 4500f,
            visibleRight = 7000f,
            visibleBottom = 7000f,
            displayScale = 1.0f,
            baseLayerSampleSize = 4,
        )
        assertEquals(1, edgeClamped.tiles.size)
        assertEquals(PixelRect(4096, 4096, 5000, 5000), edgeClamped.tiles.single().logicalRect)
    }

    @Test
    fun `动态最大缩放倍率 - 普通图保持5x 超大图放宽至可无损看1比1并封顶16x`() {
        assertEquals(5f, computeMaxZoomScale(3000, 4000, 1080, 2400, tiled = false), 0.001f)
        // 8192x8192 在 1080x2400 屏幕：baseScale = 1080/8192，1/baseScale * 1.5 ≈ 11.377x
        val hugeScale = computeMaxZoomScale(8192, 8192, 1080, 2400, tiled = true)
        assertTrue("8192 超大图应放宽至 > 10x 以便无损看 1:1，实际=$hugeScale", hugeScale > 10f && hugeScale < 12f)
        // 极端全景长图封顶 16x
        assertEquals(TILED_MAX_ZOOM_CAP, computeMaxZoomScale(32000, 4000, 1080, 2400, tiled = true), 0.001f)
    }

    @Test
    fun `有界LRU瓦片缓存严格守住字节预算并响应内存压力分级`() {
        val mib = 1024L * 1024L
        assertTrue(tileBudgetForPressure(MemoryPressure.NORMAL) in (30L * mib)..(50L * mib))
        assertEquals(TILE_CACHE_BUDGET_MODERATE_BYTES, tileBudgetForPressure(MemoryPressure.MODERATE))
        assertEquals(0L, tileBudgetForPressure(MemoryPressure.CRITICAL))

        val evicted = mutableListOf<String>()
        val cache = BoundedTileCache<String>(initialMaxBytes = 10L * mib) { evicted += it }
        val k1 = TileKey(1, 0, 0)
        val k2 = TileKey(1, 1, 0)
        val k3 = TileKey(1, 2, 0)

        assertTrue(cache.put(k1, "t1", 4L * mib))
        assertTrue(cache.put(k2, "t2", 4L * mib))
        // 访问 k1 使其成为最近使用
        assertEquals("t1", cache.get(k1))
        // 放入 k3 (4 MiB) 超 10 MiB 预算：最久未用的 k2 被淘汰
        assertTrue(cache.put(k3, "t3", 4L * mib))
        assertEquals(8L * mib, cache.currentBytes)
        assertNull(cache.get(k2))
        assertEquals("t1", cache.get(k1))
        assertEquals("t3", cache.get(k3))
        assertEquals(listOf("t2"), evicted)

        // 中度压力收缩上限至 4 MiB：再淘汰较旧的 k1
        cache.setMaxBytes(4L * mib)
        assertEquals(4L * mib, cache.currentBytes)
        assertNull(cache.get(k1))
        assertEquals("t3", cache.get(k3))

        // 临界压力归零：全部清空且拒绝新写入
        cache.setMaxBytes(0L)
        assertEquals(0L, cache.currentBytes)
        assertEquals(0, cache.size)
        assertFalse(cache.put(k1, "rejected", 4L * mib))
        assertTrue("rejected" in evicted)
    }

    @Test
    fun `EXIF方向宽高与逻辑坐标到原始文件区域逆映射正确`() {
        // 原始 4000x2000，顺时针旋转 90° 后逻辑展示为 2000x4000
        assertEquals(2000 to 4000, logicalDimensionsForExif(4000, 2000, ExifTransform.ROTATE_90))
        assertEquals(4000 to 2000, logicalDimensionsForExif(4000, 2000, ExifTransform.ROTATE_180))

        // ROTATE_90：逻辑左上角 (0, 0, 500, 1000) 来自原始左下角 (0, 1500, 1000, 2000)
        val raw90 = mapLogicalRectToRawRect(
            logicalRect = PixelRect(0, 0, 500, 1000),
            rawWidth = 4000,
            rawHeight = 2000,
            transform = ExifTransform.ROTATE_90,
        )
        assertEquals(PixelRect(0, 1500, 1000, 2000), raw90)

        // ROTATE_180：逻辑左上角 (0, 0, 400, 200) 来自原始右下角 (3600, 1800, 4000, 2000)
        val raw180 = mapLogicalRectToRawRect(
            logicalRect = PixelRect(0, 0, 400, 200),
            rawWidth = 4000,
            rawHeight = 2000,
            transform = ExifTransform.ROTATE_180,
        )
        assertEquals(PixelRect(3600, 1800, 4000, 2000), raw180)

        // FLIP_HORIZONTAL：逻辑左侧 (0, 0, 500, 500) 来自原始右侧 (3500, 0, 4000, 500)
        val rawFlip = mapLogicalRectToRawRect(
            logicalRect = PixelRect(0, 0, 500, 500),
            rawWidth = 4000,
            rawHeight = 2000,
            transform = ExifTransform.FLIP_HORIZONTAL,
        )
        assertEquals(PixelRect(3500, 0, 4000, 500), rawFlip)

        // Exif tag 枚举映射完整性
        assertEquals(ExifTransform.ROTATE_90, exifTransformFromTag(6))
        assertEquals(ExifTransform.ROTATE_270, exifTransformFromTag(8))
        assertEquals(ExifTransform.NORMAL, exifTransformFromTag(1))
    }

    @Test
    fun `EXIF全部8个方向角点变换与逻辑到原始区域映射数学一致`() {
        val rawW = 4000
        val rawH = 2000

        // 先验证 TRANSPOSE (tag 5) 与 TRANSVERSE (tag 7) 的旋转与镜像组合（先水平镜像再顺时针旋转）
        assertEquals(ExifTransform.TRANSPOSE, exifTransformFromTag(5))
        assertEquals(270, ExifTransform.TRANSPOSE.rotationDegrees)
        assertTrue(ExifTransform.TRANSPOSE.flipHorizontal)

        assertEquals(ExifTransform.TRANSVERSE, exifTransformFromTag(7))
        assertEquals(90, ExifTransform.TRANSVERSE.rotationDegrees)
        assertTrue(ExifTransform.TRANSVERSE.flipHorizontal)

        fun applyForwardExifPoint(x: Int, y: Int, transform: ExifTransform): Pair<Int, Int> {
            val fx = if (transform.flipHorizontal) rawW - x else x
            val fy = y
            return when (transform.rotationDegrees) {
                90 -> (rawH - fy) to fx
                180 -> (rawW - fx) to (rawH - fy)
                270 -> fy to (rawW - fx)
                else -> fx to fy
            }
        }

        // 核对 tag 5 (TRANSPOSE): (x, y) -> (y, x)；tag 7 (TRANSVERSE): (x, y) -> (H - y, W - x)
        assertEquals(300 to 100, applyForwardExifPoint(100, 300, ExifTransform.TRANSPOSE))
        assertEquals((rawH - 300) to (rawW - 100), applyForwardExifPoint(100, 300, ExifTransform.TRANSVERSE))

        val logicalSample = PixelRect(100, 200, 500, 700)
        for (tag in 1..8) {
            val transform = exifTransformFromTag(tag)
            val expectedDims = if (tag in 5..8) rawH to rawW else rawW to rawH
            assertEquals("tag=$tag 逻辑宽高", expectedDims, logicalDimensionsForExif(rawW, rawH, transform))

            val rawRect = mapLogicalRectToRawRect(
                logicalRect = logicalSample,
                rawWidth = rawW,
                rawHeight = rawH,
                transform = transform,
            )
            // 把逆映射得到的原始矩形 4 个角点正变换回展示坐标，必须精确还原 logicalSample
            val corners = listOf(
                applyForwardExifPoint(rawRect.left, rawRect.top, transform),
                applyForwardExifPoint(rawRect.right, rawRect.top, transform),
                applyForwardExifPoint(rawRect.left, rawRect.bottom, transform),
                applyForwardExifPoint(rawRect.right, rawRect.bottom, transform),
            )
            val roundTripped = PixelRect(
                left = corners.minOf { it.first },
                top = corners.minOf { it.second },
                right = corners.maxOf { it.first },
                bottom = corners.maxOf { it.second },
            )
            assertEquals("tag=$tag 往返角点还原", logicalSample, roundTripped)
        }
    }
}
