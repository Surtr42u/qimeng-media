package media.qimeng.app.core.network

import java.io.IOException
import okhttp3.Interceptor
import okhttp3.MediaType.Companion.toMediaTypeOrNull
import okhttp3.OkHttpClient
import okhttp3.Protocol
import okhttp3.Request
import okhttp3.Response
import okhttp3.ResponseBody.Companion.toResponseBody
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test

/**
 * [NetworkDiagnosticInterceptor] 轻量诊断拦截器单测（`BL-DIAG-1`）：
 * - 跳过 `/api/v1/client-logs` 与 `/api/v1/diagnostics/bundles`（含前缀与子路径），防递归风暴；
 * - 对长传输/流式端点豁免 5s 慢请求判定，但仍上报 `5xx` 与非取消 `IOException`；
 * - 仅上报无查询串路径（绝不泄露 `sig=` / `token=`）；
 * - 慢请求（>5000ms）、5xx 与非取消 IOException 触发回调；正常快 200 与取消请求不误报；
 * - 诊断回调异常被吞噬，绝不影响真实请求返回。
 */
class NetworkDiagnosticInterceptorTest {

    private fun fakeResponse(request: Request, code: Int): Response =
        Response.Builder()
            .request(request)
            .protocol(Protocol.HTTP_1_1)
            .code(code)
            .message("test")
            .body("{}".toResponseBody("application/json".toMediaTypeOrNull()))
            .build()

    @Test
    fun `skips diagnostic endpoints to prevent recursive upload storms`() {
        assertTrue(NetworkDiagnosticInterceptor.shouldSkipDiagnosticPath("/api/v1/client-logs"))
        assertTrue(NetworkDiagnosticInterceptor.shouldSkipDiagnosticPath("/api/v1/client-logs/"))
        assertTrue(NetworkDiagnosticInterceptor.shouldSkipDiagnosticPath("/proxy/api/v1/client-logs"))
        assertTrue(NetworkDiagnosticInterceptor.shouldSkipDiagnosticPath("/api/v1/diagnostics/bundles"))
        assertTrue(NetworkDiagnosticInterceptor.shouldSkipDiagnosticPath("/api/v1/diagnostics/bundles/diag-123"))
        assertTrue(NetworkDiagnosticInterceptor.shouldSkipDiagnosticPath("/proxy/api/v1/diagnostics/bundles/diag-1"))
        assertFalse(NetworkDiagnosticInterceptor.shouldSkipDiagnosticPath("/api/v1/assets"))
        assertFalse(NetworkDiagnosticInterceptor.shouldSkipDiagnosticPath("/api/v1/system/diagnostics"))

        val samples = mutableListOf<NetworkDiagnosticSample>()
        val interceptor = NetworkDiagnosticInterceptor(
            nanoTimeProvider = { 0L },
            slowThresholdMs = 5_000L,
        ).apply {
            attachListener { samples += it }
        }
        val client = OkHttpClient.Builder()
            .addInterceptor(interceptor)
            .addInterceptor(Interceptor { chain -> fakeResponse(chain.request(), 503) })
            .build()

        client.newCall(
            Request.Builder().url("http://127.0.0.1/api/v1/diagnostics/bundles").build(),
        ).execute().close()
        client.newCall(
            Request.Builder().url("http://127.0.0.1/api/v1/client-logs").build(),
        ).execute().close()

        assertTrue(samples.isEmpty())
    }

    @Test
    fun `reports slow request 5xx and io errors with query stripped`() {
        var nowNs = 0L
        var responseCode = 200
        var ioFailure: IOException? = null
        val samples = mutableListOf<NetworkDiagnosticSample>()

        val interceptor = NetworkDiagnosticInterceptor(
            nanoTimeProvider = { nowNs },
            slowThresholdMs = 5_000L,
        ).apply {
            attachListener { samples += it }
        }
        val client = OkHttpClient.Builder()
            .addInterceptor(interceptor)
            .addInterceptor(
                Interceptor { chain ->
                    ioFailure?.let { throw it }
                    if (chain.request().url.encodedPath.contains("slow")) {
                        nowNs += 6_000L * 1_000_000L
                    }
                    fakeResponse(chain.request(), responseCode)
                },
            )
            .build()

        // 1) 正常快 200：不记录
        client.newCall(
            Request.Builder().url("http://127.0.0.1/api/v1/assets?token=secret-tok").build(),
        ).execute().close()
        assertTrue(samples.isEmpty())

        // 2) 慢请求 (>5000ms)：记录路径不含 query
        client.newCall(
            Request.Builder().url("http://127.0.0.1/api/v1/slow?sig=top-secret&token=tok-1").build(),
        ).execute().close()
        assertEquals(1, samples.size)
        assertEquals("/api/v1/slow", samples.last().path)
        assertFalse(samples.last().path.contains("top-secret"))
        assertEquals(200, samples.last().statusCode)
        assertEquals(6_000L, samples.last().durationMs)

        // 3) 5xx 服务端错误
        responseCode = 502
        client.newCall(
            Request.Builder().url("http://127.0.0.1/api/v1/browse?token=abc").build(),
        ).execute().close()
        assertEquals(2, samples.size)
        assertEquals("/api/v1/browse", samples.last().path)
        assertEquals(502, samples.last().statusCode)
        assertNull(samples.last().errorName)

        // 4) 非取消 IOException
        ioFailure = IOException("connection reset")
        val thrown = try {
            client.newCall(
                Request.Builder().url("http://127.0.0.1/api/v1/detail/1?sig=hidden").build(),
            ).execute().close()
            false
        } catch (_: IOException) {
            true
        }
        assertTrue(thrown)
        assertEquals(3, samples.size)
        assertEquals("/api/v1/detail/1", samples.last().path)
        assertNull(samples.last().statusCode)
        assertEquals("IOException", samples.last().errorName)
    }

    @Test
    fun `exempts long transfer and streaming endpoints from slow threshold while keeping errors`() {
        assertTrue(NetworkDiagnosticInterceptor.isLongTransferPath("/api/v1/assets/upload"))
        assertTrue(NetworkDiagnosticInterceptor.isLongTransferPath("/api/v1/assets/upload/"))
        assertTrue(NetworkDiagnosticInterceptor.isLongTransferPath("/proxy/api/v1/assets/upload"))
        assertTrue(NetworkDiagnosticInterceptor.isLongTransferPath("/api/v1/uploads/sess-1"))
        assertTrue(NetworkDiagnosticInterceptor.isLongTransferPath("/api/v1/uploads/sess-1/complete"))
        assertTrue(NetworkDiagnosticInterceptor.isLongTransferPath("/api/v1/export/qimeng-backup"))
        assertTrue(NetworkDiagnosticInterceptor.isLongTransferPath("/api/v1/events"))
        assertTrue(NetworkDiagnosticInterceptor.isLongTransferPath("/proxy/api/v1/events"))
        assertTrue(NetworkDiagnosticInterceptor.isLongTransferPath("/api/v1/backups/snap.tar.gz/file"))
        assertTrue(NetworkDiagnosticInterceptor.isLongTransferPath("/media/orig/asset-1"))
        assertTrue(NetworkDiagnosticInterceptor.isLongTransferPath("/proxy/media/thumb/asset-1"))
        assertFalse(NetworkDiagnosticInterceptor.isLongTransferPath("/api/v1/events/view"))
        assertFalse(NetworkDiagnosticInterceptor.isLongTransferPath("/api/v1/backups"))
        assertFalse(NetworkDiagnosticInterceptor.isLongTransferPath("/api/v1/assets"))

        var nowNs = 0L
        var responseCode = 200
        var ioFailure: IOException? = null
        val samples = mutableListOf<NetworkDiagnosticSample>()

        val interceptor = NetworkDiagnosticInterceptor(
            nanoTimeProvider = { nowNs },
            slowThresholdMs = 5_000L,
        ).apply {
            attachListener { samples += it }
        }
        val client = OkHttpClient.Builder()
            .addInterceptor(interceptor)
            .addInterceptor(
                Interceptor { chain ->
                    ioFailure?.let { throw it }
                    nowNs += 12_000L * 1_000_000L
                    fakeResponse(chain.request(), responseCode)
                },
            )
            .build()

        // 1) 长传输/流式端点耗时 >5s 且返回 200：不误报慢请求样本
        listOf(
            "http://127.0.0.1/api/v1/assets/upload?token=tok",
            "http://127.0.0.1/api/v1/uploads/sess-1",
            "http://127.0.0.1/api/v1/export/qimeng-backup",
            "http://127.0.0.1/api/v1/events",
            "http://127.0.0.1/api/v1/backups/snap.tar.gz/file",
            "http://127.0.0.1/media/orig/asset-1?sig=hidden",
        ).forEach { url ->
            client.newCall(Request.Builder().url(url).build()).execute().close()
        }
        assertTrue(samples.isEmpty())

        // 2) 返回 500 仍正常上报
        responseCode = 500
        client.newCall(
            Request.Builder().url("http://127.0.0.1/api/v1/assets/upload?token=secret").build(),
        ).execute().close()
        assertEquals(1, samples.size)
        assertEquals("/api/v1/assets/upload", samples.last().path)
        assertEquals(500, samples.last().statusCode)
        assertNull(samples.last().errorName)

        // 3) 非取消 IOException 仍正常上报
        ioFailure = IOException("stream reset")
        val thrown = try {
            client.newCall(
                Request.Builder().url("http://127.0.0.1/api/v1/events?token=secret").build(),
            ).execute().close()
            false
        } catch (_: IOException) {
            true
        }
        assertTrue(thrown)
        assertEquals(2, samples.size)
        assertEquals("/api/v1/events", samples.last().path)
        assertNull(samples.last().statusCode)
        assertEquals("IOException", samples.last().errorName)
    }

    @Test
    fun `listener exception never breaks network response`() {
        val interceptor = NetworkDiagnosticInterceptor(
            nanoTimeProvider = { 0L },
            slowThresholdMs = 5_000L,
        ).apply {
            attachListener { error("listener boom") }
        }
        val client = OkHttpClient.Builder()
            .addInterceptor(interceptor)
            .addInterceptor(Interceptor { chain -> fakeResponse(chain.request(), 500) })
            .build()

        client.newCall(Request.Builder().url("http://127.0.0.1/api/v1/assets").build())
            .execute()
            .use { response ->
                assertEquals(500, response.code)
            }
    }
}
