package media.qimeng.app.core.network

import javax.inject.Inject
import javax.inject.Singleton
import okhttp3.Interceptor
import okhttp3.Response
import java.io.IOException

/**
 * 网络诊断事件摘要（纯脱敏结构：仅记录方法、无查询串路径、状态码、耗时与异常类名，
 * 严禁携带 query、Header、Cookie 或请求/响应体）。
 */
data class NetworkDiagnosticSample(
    val method: String,
    val path: String,
    val statusCode: Int?,
    val durationMs: Long,
    val errorName: String? = null,
)

/** 网络诊断事件回调端口（由 `:core:data` 诊断模块挂载，保持 `:core:network` 单向依赖且避免 Hilt 成环）。 */
fun interface NetworkDiagnosticListener {
    fun onEvent(sample: NetworkDiagnosticSample)
}

/**
 * OkHttp 轻量网络诊断拦截器（`BL-DIAG-1`）：
 * - 记录耗时超过 [DEFAULT_SLOW_REQUEST_THRESHOLD_MS] 的普通接口慢请求、`5xx` 服务端错误与非取消 `IOException`；
 * - 严格跳过 `/api/v1/client-logs` 与 `/api/v1/diagnostics/bundles` 诊断上报端点自身，
 *   防止上报失败触发递归打包风暴；
 * - 对长传输/流式端点（上传、分片会话、备份/导出、SSE 事件流、媒体直链）豁免慢请求判定，
 *   仅保留 `5xx` 与非取消 `IOException` 上报，避免正常大文件传输误触 `NETWORK_ERROR` 诊断包；
 * - 仅读取 `request.method`、`request.url.encodedPath`（剥离 query）、`response.code` 与单调耗时，
 *   绝不触碰 Header 或请求/响应体。
 */
@Singleton
class NetworkDiagnosticInterceptor internal constructor(
    private val nanoTimeProvider: () -> Long,
    private val slowThresholdMs: Long,
) : Interceptor {

    @Inject
    constructor() : this(
        nanoTimeProvider = System::nanoTime,
        slowThresholdMs = DEFAULT_SLOW_REQUEST_THRESHOLD_MS,
    )

    @Volatile
    private var listener: NetworkDiagnosticListener? = null

    fun attachListener(listener: NetworkDiagnosticListener?) {
        this.listener = listener
    }

    override fun intercept(chain: Interceptor.Chain): Response {
        val request = chain.request()
        val encodedPath = request.url.encodedPath
        if (shouldSkipDiagnosticPath(encodedPath)) {
            return chain.proceed(request)
        }
        val activeListener = listener ?: return chain.proceed(request)

        val startedAtNs = nanoTimeProvider()
        val method = request.method
        val response = try {
            chain.proceed(request)
        } catch (ioError: IOException) {
            if (!chain.call().isCanceled()) {
                val elapsedMs = elapsedMillis(startedAtNs)
                emitSafely(
                    activeListener,
                    NetworkDiagnosticSample(
                        method = method,
                        path = encodedPath,
                        statusCode = null,
                        durationMs = elapsedMs,
                        errorName = ioError::class.java.simpleName.ifEmpty { "IOException" },
                    ),
                )
            }
            throw ioError
        }

        val elapsedMs = elapsedMillis(startedAtNs)
        val isSlow = !isLongTransferPath(encodedPath) && elapsedMs > slowThresholdMs
        if (response.code >= HTTP_SERVER_ERROR_MIN || isSlow) {
            emitSafely(
                activeListener,
                NetworkDiagnosticSample(
                    method = method,
                    path = encodedPath,
                    statusCode = response.code,
                    durationMs = elapsedMs,
                ),
            )
        }
        return response
    }

    private fun elapsedMillis(startedAtNs: Long): Long =
        ((nanoTimeProvider() - startedAtNs) / NANOS_PER_MILLI).coerceAtLeast(0L)

    private fun emitSafely(target: NetworkDiagnosticListener, sample: NetworkDiagnosticSample) {
        try {
            target.onEvent(sample)
        } catch (_: Throwable) {
            // 诊断回调自身异常绝不影响正常网络请求
        }
    }

    companion object {
        const val DEFAULT_SLOW_REQUEST_THRESHOLD_MS = 5_000L
        const val HTTP_SERVER_ERROR_MIN = 500
        private const val NANOS_PER_MILLI = 1_000_000L
        private const val CLIENT_LOGS_PATH = "/api/v1/client-logs"
        private const val DIAGNOSTIC_BUNDLES_PATH = "/api/v1/diagnostics/bundles"
        private const val UPLOAD_DIRECT_PATH = "/api/v1/assets/upload"
        private const val UPLOAD_SESSIONS_PREFIX = "/api/v1/uploads/"
        private const val EXPORT_PREFIX = "/api/v1/export/"
        private const val SSE_EVENTS_PATH = "/api/v1/events"
        private const val BACKUPS_PREFIX = "/api/v1/backups/"
        private const val MEDIA_PREFIX = "/media/"

        /**
         * 跳过诊断上报端点自身（含可选反向代理路径前缀与子路径），严防上报异常引发递归风暴。
         */
        internal fun shouldSkipDiagnosticPath(encodedPath: String): Boolean {
            val normalized = encodedPath.trimEnd('/')
            return normalized == CLIENT_LOGS_PATH ||
                normalized.endsWith(CLIENT_LOGS_PATH) ||
                normalized == DIAGNOSTIC_BUNDLES_PATH ||
                normalized.endsWith(DIAGNOSTIC_BUNDLES_PATH) ||
                normalized.contains("$DIAGNOSTIC_BUNDLES_PATH/")
        }

        /**
         * 识别长传输/流式端点（含可选反向代理路径前缀）：豁免 5s 慢请求判定，
         * 保留 `5xx` 与非取消 `IOException` 上报，且不误伤 `/api/v1/events/view` 等普通快接口。
         */
        internal fun isLongTransferPath(encodedPath: String): Boolean {
            val normalized = encodedPath.trimEnd('/')
            return normalized == UPLOAD_DIRECT_PATH ||
                normalized.endsWith(UPLOAD_DIRECT_PATH) ||
                encodedPath.contains(UPLOAD_SESSIONS_PREFIX) ||
                encodedPath.contains(EXPORT_PREFIX) ||
                normalized == SSE_EVENTS_PATH ||
                normalized.endsWith(SSE_EVENTS_PATH) ||
                encodedPath.contains(BACKUPS_PREFIX) ||
                encodedPath.contains(MEDIA_PREFIX)
        }
    }
}
