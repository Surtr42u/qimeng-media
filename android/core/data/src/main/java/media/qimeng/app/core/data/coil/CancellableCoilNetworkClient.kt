package media.qimeng.app.core.data.coil

import coil3.network.NetworkClient
import coil3.network.NetworkRequest
import coil3.network.NetworkResponse
import coil3.network.okhttp.asNetworkClient
import java.io.IOException
import java.util.concurrent.atomic.AtomicBoolean
import java.util.concurrent.atomic.AtomicLong
import java.util.concurrent.atomic.AtomicReference
import kotlinx.coroutines.CoroutineStart
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.awaitCancellation
import kotlinx.coroutines.coroutineScope
import kotlinx.coroutines.ensureActive
import kotlinx.coroutines.job
import kotlinx.coroutines.launch
import okhttp3.Call
import okhttp3.Interceptor
import okhttp3.MediaType
import okhttp3.Response
import okhttp3.ResponseBody
import okio.Buffer
import okio.BufferedSource
import okio.ForwardingSource
import okio.buffer

private const val NANOS_PER_MS = 1_000_000L

/** 复用Coil的HTTP映射；取消绑定覆盖整个响应体消费期，而非只等响应头。 */
internal class CancellableCoilNetworkClient(private val callFactory: Call.Factory) : NetworkClient {
    override suspend fun <T> executeRequest(
        request: NetworkRequest,
        block: suspend (NetworkResponse) -> T,
    ): T = coroutineScope {
        val requestJob = coroutineContext.job
        val call = AtomicReference<Call?>()
        val completed = AtomicBoolean(false)
        val delegate = Call.Factory { httpRequest ->
            callFactory.newCall(httpRequest).also {
                call.set(it)
                // 取消可能先于newCall；补齐这一交接窗口，不能留下无人取消的socket。
                if (!requestJob.isActive) it.cancel()
            }
        }.asNetworkClient()
        // 响应体可能阻塞IO线程；取消观察者放Default池，及时关闭底层Call来打断读取。
        val cancellation = launch(Dispatchers.Default, start = CoroutineStart.UNDISPATCHED) {
            try {
                awaitCancellation()
            } finally {
                if (!completed.get()) call.get()?.cancel()
            }
        }
        try {
            delegate.executeRequest(request, block)
        } catch (failure: Exception) {
            // Call.cancel打断阻塞读通常抛SocketException；已取消时必须保留取消语义，
            // 不能变成图片加载失败。仍活跃的请求照常传播真实I/O错误。
            requestJob.ensureActive()
            throw failure
        } finally {
            completed.set(true)
            cancellation.cancel()
        }
    }
}

/**
 * Coil 网络传输吞吐上报拦截器（`P6.5-4b` / `D-23` #1/#3）：
 * 仅包装 Coil 的派生客户端（与 `@CoilHttpClient` 共享同一 `ConnectionPool` 与 `Dispatcher`），
 * 在响应体消费完成或关闭时向 `SchedulingSignals.recordTransfer(bytes, durationMs)` 汇报真实字节与耗时。
 */
internal class TransferMetricsInterceptor(
    private val onTransferRecorded: (bytes: Long, durationMs: Long) -> Unit,
    private val nanoTimeProvider: () -> Long = System::nanoTime,
) : Interceptor {

    override fun intercept(chain: Interceptor.Chain): Response {
        val startedAtNs = nanoTimeProvider()
        val response = chain.proceed(chain.request())
        val responseBody = response.body ?: return response
        val wrappedBody = CountingResponseBody(
            delegate = responseBody,
            startedAtNs = startedAtNs,
            nanoTimeProvider = nanoTimeProvider,
            onTransferRecorded = onTransferRecorded,
        )
        return response.newBuilder()
            .body(wrappedBody)
            .build()
    }
}

private class CountingResponseBody(
    private val delegate: ResponseBody,
    private val startedAtNs: Long,
    private val nanoTimeProvider: () -> Long,
    private val onTransferRecorded: (bytes: Long, durationMs: Long) -> Unit,
) : ResponseBody() {

    private val bytesRead = AtomicLong(0L)
    private val reported = AtomicBoolean(false)
    private val bufferedSource: BufferedSource by lazy {
        val forwarding = object : ForwardingSource(delegate.source()) {
            @Throws(IOException::class)
            override fun read(sink: Buffer, byteCount: Long): Long {
                val read = super.read(sink, byteCount)
                if (read > 0L) {
                    bytesRead.addAndGet(read)
                } else if (read == -1L) {
                    reportOnce()
                }
                return read
            }

            override fun close() {
                try {
                    super.close()
                } finally {
                    reportOnce()
                }
            }
        }
        forwarding.buffer()
    }

    override fun contentType(): MediaType? = delegate.contentType()

    override fun contentLength(): Long = delegate.contentLength()

    override fun source(): BufferedSource = bufferedSource

    override fun close() {
        try {
            super.close()
        } finally {
            reportOnce()
        }
    }

    private fun reportOnce() {
        if (!reported.compareAndSet(false, true)) return
        val total = bytesRead.get()
        if (total <= 0L) return
        val elapsedMs = ((nanoTimeProvider() - startedAtNs) / NANOS_PER_MS).coerceAtLeast(1L)
        onTransferRecorded(total, elapsedMs)
    }
}
