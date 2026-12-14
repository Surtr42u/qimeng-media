package media.qimeng.app.core.data.diagnostics

import android.util.Log
import androidx.annotation.VisibleForTesting
import coil3.EventListener
import coil3.request.CachePolicy
import coil3.request.ErrorResult
import coil3.request.ImageRequest

/**
 * Coil 全局图片加载错误监听：把加载失败送进客户端异常上报通道（`category="image"`）。
 *
 * 签名口径（coil 3.6.2 字节码核实，EventListener.onError(request, ErrorResult)）。
 * 级别取 warn：图片失败不致命且滑动场景可能连发；上报前强制经 [ClientLogRedactor] 脱敏，
 * 确保签名 URL 中的 `sig=`、`token=` 及路径参数永不落盘或上报。
 */
class CoilErrorLogListener(
    private val recorder: ClientLogRecorder,
) : EventListener() {

    override fun onError(request: ImageRequest, result: ErrorResult) {
        recordFailure(request.networkCachePolicy, result.throwable)
    }

    @VisibleForTesting
    internal fun recordFailure(networkCachePolicy: CachePolicy, cause: Throwable) {
        // 仅读本地缓存的垫底/内存探测请求（networkCachePolicy=DISABLED）未命中属正常路径，
        // 不记录警告亦不上报服务端客户端异常通道（避免滑动/冷缓存时噪音刷屏）。
        if (networkCachePolicy == CachePolicy.DISABLED) return
        Log.w(LOG_TAG, "Image load failed throwable=${cause.javaClass.name}")
        val cleanMessage = ClientLogRedactor.redact(
            "Image load failed: ${cause::class.java.name}: ${cause.message}",
        )
        val cleanStack = ClientLogRedactor.redact(cause.stackTraceToString())
        recorder.record(
            level = ClientLogLevel.WARN,
            message = cleanMessage,
            stack = cleanStack,
            page = PAGE_IMAGE,
            category = ClientLogRecorder.CATEGORY_IMAGE,
        )
    }

    companion object {
        private const val LOG_TAG = "CoilErrorLog"

        /** 图片加载错误条目的 page 定位标记 */
        const val PAGE_IMAGE = "image"
    }
}
