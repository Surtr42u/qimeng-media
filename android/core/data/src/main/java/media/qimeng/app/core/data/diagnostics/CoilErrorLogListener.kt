package media.qimeng.app.core.data.diagnostics

import android.util.Log
import androidx.annotation.VisibleForTesting
import coil3.EventListener
import coil3.request.CachePolicy
import coil3.request.ErrorResult
import coil3.request.ImageRequest
import coil3.request.SuccessResult
import java.util.IdentityHashMap
import kotlinx.coroutines.CancellationException

/**
 * Coil 全局图片加载性能与错误监听（`OBS-3` + `BL-DIAG-1`）：
 * - 加载失败（忽略仅读缓存未命中）送入 `ClientLogRecorder`（`category="image"`）；
 * - 追踪单请求耗时：超 [SLOW_IMAGE_TIMELINE_MS]（1500ms）记入 [DiagnosticTimelineBuffer]，
 *   超 [SLOW_IMAGE_BUNDLE_MS]（3000ms）或严重解码/加载失败触发 `SLOW_IMAGE` 诊断包；
 * - 所有详情与错误消息强制经 [ClientLogRedactor] 脱敏，绝不记录签名 URL、`sig=` 或 `token=`。
 */
class CoilErrorLogListener(
    private val recorder: ClientLogRecorder,
    private val timelineBuffer: DiagnosticTimelineBuffer? = null,
    private val bundleManager: DiagnosticBundleManager? = null,
    private val nanoTimeProvider: () -> Long = System::nanoTime,
) : EventListener() {

    private val startLock = Any()
    private val startTimesNs = IdentityHashMap<ImageRequest, Long>()

    override fun onStart(request: ImageRequest) {
        val nowNs = nanoTimeProvider()
        synchronized(startLock) {
            if (startTimesNs.size >= MAX_TRACKED_REQUESTS) {
                val iterator = startTimesNs.entries.iterator()
                while (iterator.hasNext()) {
                    val ageNs = nowNs - iterator.next().value
                    if (ageNs > STALE_REQUEST_AGE_NS) {
                        iterator.remove()
                    }
                }
            }
            if (startTimesNs.size < MAX_TRACKED_REQUESTS) {
                startTimesNs[request] = nowNs
            }
        }
    }

    override fun onCancel(request: ImageRequest) {
        synchronized(startLock) {
            startTimesNs.remove(request)
        }
    }

    override fun onSuccess(request: ImageRequest, result: SuccessResult) {
        val elapsedMs = popElapsedMs(request) ?: return
        recordSuccess(durationMs = elapsedMs, dataSource = result.dataSource.name)
    }

    override fun onError(request: ImageRequest, result: ErrorResult) {
        val elapsedMs = popElapsedMs(request)
        recordFailure(
            networkCachePolicy = request.networkCachePolicy,
            cause = result.throwable,
            durationMs = elapsedMs,
        )
    }

    @VisibleForTesting
    internal fun recordSuccess(durationMs: Long, dataSource: String = "UNKNOWN") {
        if (durationMs <= SLOW_IMAGE_TIMELINE_MS) return
        val isBundleTrigger = durationMs > SLOW_IMAGE_BUNDLE_MS
        val page = timelineBuffer?.latestPage() ?: PAGE_IMAGE
        timelineBuffer?.record(
            kind = DiagnosticTimelineBuffer.KIND_IMAGE,
            name = "slow_image",
            durationMs = durationMs,
            level = if (isBundleTrigger) {
                DiagnosticTimelineBuffer.LEVEL_WARN
            } else {
                DiagnosticTimelineBuffer.LEVEL_INFO
            },
            detail = "source=$dataSource durationMs=$durationMs",
            page = page,
        )
        if (isBundleTrigger) {
            bundleManager?.triggerBundle(
                trigger = DiagnosticTrigger.SLOW_IMAGE,
                summary = "Slow image load source=$dataSource durationMs=$durationMs",
                fingerprint = "slow_image:$dataSource:$page",
                page = page,
            )
        }
    }

    @VisibleForTesting
    internal fun recordFailure(
        networkCachePolicy: CachePolicy,
        cause: Throwable,
        durationMs: Long? = null,
    ) {
        // 仅读本地缓存的垫底/内存探测请求（networkCachePolicy=DISABLED）未命中属正常路径，
        // 不记录警告亦不上报服务端客户端异常通道（避免滑动/冷缓存时噪音刷屏）。
        if (networkCachePolicy == CachePolicy.DISABLED) return
        if (cause is CancellationException) return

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
        val page = timelineBuffer?.latestPage() ?: PAGE_IMAGE
        timelineBuffer?.record(
            kind = DiagnosticTimelineBuffer.KIND_IMAGE,
            name = "image_error",
            durationMs = durationMs,
            level = DiagnosticTimelineBuffer.LEVEL_WARN,
            detail = cleanMessage,
            page = page,
        )
        if (isSevereImageFailure(cause, durationMs)) {
            bundleManager?.triggerBundle(
                trigger = DiagnosticTrigger.SLOW_IMAGE,
                summary = cleanMessage,
                fingerprint = "image_error:${cause::class.java.simpleName}",
                page = page,
            )
        }
    }

    private fun popElapsedMs(request: ImageRequest): Long? {
        val startedNs = synchronized(startLock) { startTimesNs.remove(request) } ?: return null
        return ((nanoTimeProvider() - startedNs) / NANOS_PER_MILLI).coerceAtLeast(0L)
    }

    companion object {
        private const val LOG_TAG = "CoilErrorLog"
        private const val NANOS_PER_MILLI = 1_000_000L
        private const val MAX_TRACKED_REQUESTS = 256
        private const val STALE_REQUEST_AGE_NS = 120_000L * NANOS_PER_MILLI

        /** 图片加载慢事件记入时间线阈值（ms）。 */
        const val SLOW_IMAGE_TIMELINE_MS = 1_500L

        /** 图片加载慢事件触发诊断包阈值（ms）。 */
        const val SLOW_IMAGE_BUNDLE_MS = 3_000L

        /** 图片加载错误条目的 page 定位标记 */
        const val PAGE_IMAGE = "image"

        internal fun isSevereImageFailure(cause: Throwable, durationMs: Long?): Boolean {
            if (durationMs != null && durationMs > SLOW_IMAGE_BUNDLE_MS) return true
            if (cause is OutOfMemoryError) return true
            val label = "${cause::class.java.name} ${cause.message.orEmpty()}"
            return label.contains("Decode", ignoreCase = true) ||
                label.contains("Corrupt", ignoreCase = true) ||
                label.contains("BitmapFactory", ignoreCase = true) ||
                label.contains("ImageDecoder", ignoreCase = true)
        }
    }
}
