package media.qimeng.app.feature.detail.image

import media.qimeng.app.core.model.MediaKind

/**
 * 详情原图渲染路由（`P6.5-4b` / `D-23` #1）：
 * - [ANIMATED]：动图（GIF/WebP/APNG）走 `AnimatedImageDecoder`；
 * - [HARDWARE_BITMAP]：静态图且 `max(w, h) <= 4096` 走 GPU 硬件位图直出；
 * - [TILED_ORIGINAL]：静态图且 `max(w, h) > 4096` 走本地原件 `BitmapRegionDecoder` 1:1 分块瓦片渲染；
 * - [PROBE_LOCAL_BOUNDS]：服务端元数据缺省宽高时，先落本地原件再以 `inJustDecodeBounds` 探测真尺寸后分流。
 */
internal enum class OriginalImageRenderRoute {
    ANIMATED,
    HARDWARE_BITMAP,
    TILED_ORIGINAL,
    PROBE_LOCAL_BOUNDS,
}

/** 纯函数：基于资产媒体类型与元数据宽高裁决初始渲染路由。 */
internal fun resolveOriginalRenderRoute(
    mediaKind: MediaKind,
    width: Int?,
    height: Int?,
): OriginalImageRenderRoute = when {
    mediaKind == MediaKind.ANIMATED_IMAGE -> OriginalImageRenderRoute.ANIMATED
    width == null || height == null || width <= 0 || height <= 0 -> OriginalImageRenderRoute.PROBE_LOCAL_BOUNDS
    maxOf(width, height) > HARDWARE_SAFE_MAX_DIMENSION_PX -> OriginalImageRenderRoute.TILED_ORIGINAL
    else -> OriginalImageRenderRoute.HARDWARE_BITMAP
}

/** 纯函数：本地 `inJustDecodeBounds` 探测出静态图真实宽高后的最终渲染路由。 */
internal fun resolveProbedStaticRenderRoute(
    width: Int,
    height: Int,
): OriginalImageRenderRoute =
    if (maxOf(width, height) > HARDWARE_SAFE_MAX_DIMENSION_PX) {
        OriginalImageRenderRoute.TILED_ORIGINAL
    } else {
        OriginalImageRenderRoute.HARDWARE_BITMAP
    }
