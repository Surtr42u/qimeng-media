package media.qimeng.app.core.network

import kotlinx.coroutines.runBlocking
import media.qimeng.app.core.network.di.NetworkModule
import okhttp3.Interceptor
import okhttp3.MediaType.Companion.toMediaType
import okhttp3.OkHttpClient
import okhttp3.Protocol
import okhttp3.Response
import okhttp3.ResponseBody.Companion.toResponseBody
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test
import java.io.IOException

/**
 * [OkHttpServerIdentityProbe] 安全与协议解析单测（Phase 3 D-07）：
 * 锁定匿名探测零 Authorization 头、禁重定向、响应体硬上限与 `/api/v1/auth/verify` 状态码分类。
 */
class ServerIdentityProbeTest {

    @Test
    fun `生产匿名探针客户端零拦截器且禁用重定向`() {
        val client = NetworkModule.provideAnonymousProbeOkHttpClient()
        assertTrue("匿名探针客户端严禁挂载 AuthInterceptor 等全局拦截器", client.interceptors.isEmpty())
        assertFalse(client.followRedirects)
        assertFalse(client.followSslRedirects)
    }

    @Test
    fun `fetchInstance 强制零 Authorization 头并正确解析 instanceId 与 version`() = runBlocking {
        var capturedAuth: String? = "sentinel"
        var capturedCacheControl: String? = null
        var capturedMethod: String? = null
        var capturedPath: String? = null
        val client = probeClientWithTransport { chain ->
            val req = chain.request()
            capturedAuth = req.header("Authorization")
            capturedCacheControl = req.header("Cache-Control")
            capturedMethod = req.method
            capturedPath = req.url.encodedPath
            jsonResponse(chain, 200, """{"instanceId":"uuid-instance-1","version":"1.2.3","extraIgnored":true}""")
        }

        val result = OkHttpServerIdentityProbe(client).fetchInstance("http://192.0.2.10:8420")

        assertEquals(
            InstanceProbeResult.Ok(InstanceIdentity(instanceId = "uuid-instance-1", version = "1.2.3")),
            result,
        )
        assertNull("匿名实例探测严禁携带任何 Authorization 头", capturedAuth)
        assertEquals("no-store", capturedCacheControl)
        assertEquals("GET", capturedMethod)
        assertEquals("/api/v1/instance", capturedPath)
    }

    @Test
    fun `fetchInstance 拒绝 302 重定向且不跟随跳转`() = runBlocking {
        var callCount = 0
        val client = probeClientWithTransport { chain ->
            callCount++
            Response.Builder()
                .request(chain.request())
                .protocol(Protocol.HTTP_1_1)
                .code(302)
                .message("Found")
                .header("Location", "https://attacker.invalid/api/v1/instance")
                .body("".toResponseBody("text/plain".toMediaType()))
                .build()
        }

        val result = OkHttpServerIdentityProbe(client).fetchInstance("http://192.0.2.10:8420")

        assertEquals(InstanceProbeResult.HttpError(302), result)
        assertEquals(1, callCount)
    }

    @Test
    fun `fetchInstance 拒绝非 200、空 instanceId、畸形 JSON 与超限响应体`() = runBlocking {
        val notFoundProbe = OkHttpServerIdentityProbe(
            probeClientWithTransport { chain -> jsonResponse(chain, 404, """{"code":"NOT_FOUND"}""") },
        )
        assertEquals(InstanceProbeResult.HttpError(404), notFoundProbe.fetchInstance("http://192.0.2.10:8420"))

        val blankIdProbe = OkHttpServerIdentityProbe(
            probeClientWithTransport { chain -> jsonResponse(chain, 200, """{"instanceId":"   ","version":"1.0"}""") },
        )
        assertEquals(InstanceProbeResult.InvalidPayload, blankIdProbe.fetchInstance("http://192.0.2.10:8420"))

        val nonStringIdProbe = OkHttpServerIdentityProbe(
            probeClientWithTransport { chain -> jsonResponse(chain, 200, """{"instanceId":12345,"version":"1.0"}""") },
        )
        assertEquals(InstanceProbeResult.InvalidPayload, nonStringIdProbe.fetchInstance("http://192.0.2.10:8420"))

        val malformedProbe = OkHttpServerIdentityProbe(
            probeClientWithTransport { chain -> jsonResponse(chain, 200, """not-json""") },
        )
        assertEquals(InstanceProbeResult.InvalidPayload, malformedProbe.fetchInstance("http://192.0.2.10:8420"))

        val oversizedPayload = """{"instanceId":"uuid-1","version":"${"x".repeat(OkHttpServerIdentityProbe.MAX_RESPONSE_BODY_BYTES + 64)}"}"""
        val oversizedProbe = OkHttpServerIdentityProbe(
            probeClientWithTransport { chain -> jsonResponse(chain, 200, oversizedPayload) },
        )
        assertEquals(InstanceProbeResult.InvalidPayload, oversizedProbe.fetchInstance("http://192.0.2.10:8420"))
    }

    @Test
    fun `fetchInstance 网络异常返回 Unreachable`() = runBlocking {
        val probe = OkHttpServerIdentityProbe(
            probeClientWithTransport { throw IOException("connection refused") },
        )
        assertEquals(InstanceProbeResult.Unreachable, probe.fetchInstance("http://192.0.2.10:8420"))
    }

    @Test
    fun `verifyToken 走 POST auth_verify 并精确区分 204 与 401_403 与 5xx`() = runBlocking {
        var capturedAuth: String? = null
        var capturedMethod: String? = null
        var capturedPath: String? = null
        var responseCode = 204
        val probe = OkHttpServerIdentityProbe(
            probeClientWithTransport { chain ->
                val req = chain.request()
                capturedAuth = req.header("Authorization")
                capturedMethod = req.method
                capturedPath = req.url.encodedPath
                jsonResponse(chain, responseCode, "")
            },
        )

        assertEquals(TokenVerifyResult.Valid, probe.verifyToken("http://100.64.0.10:8420", "synthetic-token"))
        assertEquals("Bearer synthetic-token", capturedAuth)
        assertEquals("POST", capturedMethod)
        assertEquals("/api/v1/auth/verify", capturedPath)

        responseCode = 401
        assertEquals(TokenVerifyResult.Unauthorized, probe.verifyToken("http://100.64.0.10:8420", "synthetic-token"))

        responseCode = 403
        assertEquals(TokenVerifyResult.Unauthorized, probe.verifyToken("http://100.64.0.10:8420", "synthetic-token"))

        responseCode = 302
        assertEquals(TokenVerifyResult.Unavailable, probe.verifyToken("http://100.64.0.10:8420", "synthetic-token"))

        responseCode = 503
        assertEquals(TokenVerifyResult.Unavailable, probe.verifyToken("http://100.64.0.10:8420", "synthetic-token"))
    }

    @Test
    fun `verifyToken 空白 token 直接返回 Unauthorized 不出网`() = runBlocking {
        var sent = 0
        val probe = OkHttpServerIdentityProbe(
            probeClientWithTransport { chain ->
                sent++
                jsonResponse(chain, 204, "")
            },
        )
        assertEquals(TokenVerifyResult.Unauthorized, probe.verifyToken("http://100.64.0.10:8420", "   "))
        assertEquals(0, sent)
    }

    private fun probeClientWithTransport(transport: Interceptor): OkHttpClient =
        NetworkModule.provideAnonymousProbeOkHttpClient()
            .newBuilder()
            .addInterceptor(transport)
            .build()

    private fun jsonResponse(chain: Interceptor.Chain, code: Int, body: String): Response =
        Response.Builder()
            .request(chain.request())
            .protocol(Protocol.HTTP_1_1)
            .code(code)
            .message("test")
            .body(body.toResponseBody("application/json".toMediaType()))
            .build()
}
