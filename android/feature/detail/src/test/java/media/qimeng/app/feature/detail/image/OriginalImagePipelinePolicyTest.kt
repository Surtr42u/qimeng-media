package media.qimeng.app.feature.detail.image

import media.qimeng.app.core.model.MediaKind
import org.junit.Assert.assertEquals
import org.junit.Test

/**
 * 原图渲染分流路由单测（`P6.5-4b` / `D-23` #1）。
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
}
