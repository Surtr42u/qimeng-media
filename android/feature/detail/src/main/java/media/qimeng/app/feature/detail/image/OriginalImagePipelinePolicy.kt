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

/** 详情原图加载阶段（供 [OriginalProgressGate] 门控进度环显隐与文案）。 */
internal enum class OriginalLoadPhase {
    IDLE,
    DOWNLOADING,
    DECODING,
    READY,
    FAILED,
}

/** 详情原图进度环 UI 渲染态。 */
internal data class OriginalProgressUiState(
    val visible: Boolean,
    val percent: Int?,
    val isDecoding: Boolean,
)

/**
 * 原图进度环延迟门控与真实百分比计算（`P6.5-4b` / `D-23` #2）：
 * - `< 150 ms` 就绪零提示直出原图，杜绝瞬闪转圈；
 * - 仅加载耗时 `≥ 150 ms` 时显示轻量进度环：有 `Content-Length` 显示真实 `0..100%`，
 *   下载完成解码阶段显示解码态，缺 `Content-Length` 走不确定进度环。
 */
internal object OriginalProgressGate {
    /** 进度环延迟显示门槛（毫秒）：低于该时长不渲染任何加载提示。 */
    const val PROGRESS_INDICATOR_DELAY_MS = 150L

    private const val PERCENT_MAX = 100

    /** 纯函数：由已读字节与总字节计算 `[0, 100]` 整数百分比；未知总长度返回 null。 */
    fun computePercent(bytesRead: Long, totalBytes: Long?): Int? {
        if (totalBytes == null || totalBytes <= 0L) return null
        val clamped = bytesRead.coerceIn(0L, totalBytes)
        return ((clamped * PERCENT_MAX.toLong()) / totalBytes).toInt().coerceIn(0, PERCENT_MAX)
    }

    /** 纯函数：综合加载阶段、已耗时与字节进度判定进度环显隐与展示态。 */
    fun evaluate(
        phase: OriginalLoadPhase,
        elapsedMs: Long,
        bytesRead: Long,
        totalBytes: Long?,
    ): OriginalProgressUiState {
        if (phase != OriginalLoadPhase.DOWNLOADING && phase != OriginalLoadPhase.DECODING) {
            return OriginalProgressUiState(visible = false, percent = null, isDecoding = false)
        }
        if (elapsedMs < PROGRESS_INDICATOR_DELAY_MS) {
            return OriginalProgressUiState(visible = false, percent = null, isDecoding = false)
        }
        if (phase == OriginalLoadPhase.DECODING) {
            return OriginalProgressUiState(visible = true, percent = null, isDecoding = true)
        }
        return OriginalProgressUiState(
            visible = true,
            percent = computePercent(bytesRead, totalBytes),
            isDecoding = false,
        )
    }
}
