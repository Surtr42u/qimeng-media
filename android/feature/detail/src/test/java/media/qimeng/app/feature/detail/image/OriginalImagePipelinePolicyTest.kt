package media.qimeng.app.feature.detail.image

import media.qimeng.app.core.model.MediaKind
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test

/**
 * 原图渲染分流路由与 `>150 ms` 真实进度环门控单测（`P6.5-4b` / `D-23` #1/#2）。
 */
class OriginalImagePipelinePolicyTest {

    @Test
    fun `渲染分流 - 动图与4096边界及未知尺寸探测准确路由`() {
        // 动图无论分辨率均走 ANIMATED（AnimatedImageDecoder）
        assertEquals(
            OriginalImageRenderRoute.ANIMATED,
            resolveOriginalRenderRoute(MediaKind.ANIMATED_IMAGE, 8000, 8000),
        )
        assertEquals(
            OriginalImageRenderRoute.ANIMATED,
            resolveOriginalRenderRoute(MediaKind.ANIMATED_IMAGE, null, null),
        )

        // 静态图 ≤ 4096（含精确边界 4096x4096）走 HARDWARE_BITMAP
        assertEquals(
            OriginalImageRenderRoute.HARDWARE_BITMAP,
            resolveOriginalRenderRoute(MediaKind.IMAGE, 4096, 4096),
        )
        assertEquals(
            OriginalImageRenderRoute.HARDWARE_BITMAP,
            resolveOriginalRenderRoute(MediaKind.IMAGE, 1920, 1080),
        )

        // 静态图长边 > 4096 走 TILED_ORIGINAL
        assertEquals(
            OriginalImageRenderRoute.TILED_ORIGINAL,
            resolveOriginalRenderRoute(MediaKind.IMAGE, 4097, 2000),
        )
        assertEquals(
            OriginalImageRenderRoute.TILED_ORIGINAL,
            resolveOriginalRenderRoute(MediaKind.IMAGE, 2000, 8192),
        )

        // 服务端缺宽高或非法值先落本地探测真实尺寸
        assertEquals(
            OriginalImageRenderRoute.PROBE_LOCAL_BOUNDS,
            resolveOriginalRenderRoute(MediaKind.IMAGE, null, 2000),
        )
        assertEquals(
            OriginalImageRenderRoute.PROBE_LOCAL_BOUNDS,
            resolveOriginalRenderRoute(MediaKind.IMAGE, 0, 0),
        )
        assertEquals(
            OriginalImageRenderRoute.PROBE_LOCAL_BOUNDS,
            resolveOriginalRenderRoute(MediaKind.IMAGE, -100, 500),
        )

        // 本地 inJustDecodeBounds 探测后二次分流
        assertEquals(OriginalImageRenderRoute.HARDWARE_BITMAP, resolveProbedStaticRenderRoute(4096, 3000))
        assertEquals(OriginalImageRenderRoute.TILED_ORIGINAL, resolveProbedStaticRenderRoute(4097, 3000))
    }

    @Test
    fun `进度环门控 - 小于150ms零提示 达到150ms按真实字节或解码态展示`() {
        assertEquals(150L, OriginalProgressGate.PROGRESS_INDICATOR_DELAY_MS)

        // 149ms：隐藏不闪烁
        val beforeThreshold = OriginalProgressGate.evaluate(
            phase = OriginalLoadPhase.DOWNLOADING,
            elapsedMs = 149L,
            bytesRead = 500L,
            totalBytes = 1000L,
        )
        assertFalse(beforeThreshold.visible)
        assertNull(beforeThreshold.percent)

        // 150ms 且有 Content-Length：展示真实百分比
        val downloadingWithTotal = OriginalProgressGate.evaluate(
            phase = OriginalLoadPhase.DOWNLOADING,
            elapsedMs = 150L,
            bytesRead = 350L,
            totalBytes = 1000L,
        )
        assertTrue(downloadingWithTotal.visible)
        assertEquals(35, downloadingWithTotal.percent)
        assertFalse(downloadingWithTotal.isDecoding)

        // 150ms 但缺 Content-Length：走不确定进度环（percent = null）
        val downloadingUnknownTotal = OriginalProgressGate.evaluate(
            phase = OriginalLoadPhase.DOWNLOADING,
            elapsedMs = 200L,
            bytesRead = 50_000L,
            totalBytes = null,
        )
        assertTrue(downloadingUnknownTotal.visible)
        assertNull(downloadingUnknownTotal.percent)
        assertFalse(downloadingUnknownTotal.isDecoding)

        // 下载完毕解码中：展示解码态
        val decoding = OriginalProgressGate.evaluate(
            phase = OriginalLoadPhase.DECODING,
            elapsedMs = 300L,
            bytesRead = 1000L,
            totalBytes = 1000L,
        )
        assertTrue(decoding.visible)
        assertNull(decoding.percent)
        assertTrue(decoding.isDecoding)

        // READY / FAILED / IDLE：恒隐藏
        listOf(OriginalLoadPhase.IDLE, OriginalLoadPhase.READY, OriginalLoadPhase.FAILED).forEach { phase ->
            assertFalse(
                OriginalProgressGate.evaluate(phase, elapsedMs = 5000L, bytesRead = 100L, totalBytes = 100L).visible,
            )
        }
    }

    @Test
    fun `百分比计算钳制在0到100区间且安全处理非法总字节`() {
        assertNull(OriginalProgressGate.computePercent(100L, null))
        assertNull(OriginalProgressGate.computePercent(100L, 0L))
        assertNull(OriginalProgressGate.computePercent(100L, -5L))
        assertEquals(0, OriginalProgressGate.computePercent(-10L, 1000L))
        assertEquals(50, OriginalProgressGate.computePercent(500L, 1000L))
        assertEquals(100, OriginalProgressGate.computePercent(1200L, 1000L))
    }
}
