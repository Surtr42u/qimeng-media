package media.qimeng.app.core.network

import com.squareup.moshi.JsonReader
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.withContext
import media.qimeng.app.core.network.di.AnonymousProbeClient
import okhttp3.HttpUrl.Companion.toHttpUrlOrNull
import okhttp3.OkHttpClient
import okhttp3.Request
import okhttp3.RequestBody.Companion.toRequestBody
import okio.Buffer
import java.io.IOException
import javax.inject.Inject
import javax.inject.Singleton

/** 服务端匿名实例身份（`GET /api/v1/instance` 响应体子集，Phase 3 D-07）。 */
data class InstanceIdentity(
    val instanceId: String,
    val version: String,
)

/** 第一步：匿名 `GET /api/v1/instance` 探测结果。 */
sealed interface InstanceProbeResult {
    data class Ok(val identity: InstanceIdentity) : InstanceProbeResult
    data object Unreachable : InstanceProbeResult
    data class HttpError(val code: Int) : InstanceProbeResult
    data object InvalidPayload : InstanceProbeResult
}

/** 第二步：经实例匹配后再执行 `POST /api/v1/auth/verify` 凭据探活结果。 */
sealed interface TokenVerifyResult {
    data object Valid : TokenVerifyResult
    data object Unauthorized : TokenVerifyResult
    data object Unavailable : TokenVerifyResult
}

/**
 * 主/备地址切网与备用地址保存前的两步安全探针（Phase 3 D-07 防凭据窃取红线）：
 * 1. [fetchInstance] 绝对匿名探测 `GET /api/v1/instance`——零 Authorization 头、禁重定向、短超时、有限响应体；
 * 2. [verifyToken] 仅在第一步确认 `instanceId` 与当前会话 `boundInstanceId` 严格一致后调用，
 *    向目标发送 `POST /api/v1/auth/verify`（遵循 `api/openapi.yaml` 实际端点，204=有效、401=无效）。
 */
interface ServerIdentityProbe {
    suspend fun fetchInstance(baseUrl: String): InstanceProbeResult
    suspend fun verifyToken(baseUrl: String, token: String): TokenVerifyResult
}

@Singleton
class OkHttpServerIdentityProbe @Inject constructor(
    @AnonymousProbeClient private val probeClient: OkHttpClient,
) : ServerIdentityProbe {

    override suspend fun fetchInstance(baseUrl: String): InstanceProbeResult = withContext(Dispatchers.IO) {
        val url = baseUrl.toHttpUrlOrNull()?.newBuilder()
            ?.addPathSegments(INSTANCE_PATH)
            ?.build()
            ?: return@withContext InstanceProbeResult.Unreachable

        // 强制零 Authorization 头：不仅底层使用无 AuthInterceptor 的专用客户端，且显式移除防误带
        val request = Request.Builder()
            .url(url)
            .get()
            .removeHeader(HEADER_AUTHORIZATION)
            .header(HEADER_CACHE_CONTROL, CACHE_CONTROL_NO_STORE)
            .build()

        try {
            probeClient.newCall(request).execute().use { response ->
                if (response.code != HTTP_OK) {
                    return@withContext InstanceProbeResult.HttpError(response.code)
                }
                val body = response.body ?: return@withContext InstanceProbeResult.InvalidPayload
                val source = body.source()
                // 有限响应体上限：超过 MAX_RESPONSE_BODY_BYTES 立即截断拒绝，防畸形/恶意对端耗尽内存
                if (source.request(MAX_RESPONSE_BODY_BYTES + 1L)) {
                    return@withContext InstanceProbeResult.InvalidPayload
                }
                val identity = parseInstanceIdentity(source.buffer)
                    ?: return@withContext InstanceProbeResult.InvalidPayload
                InstanceProbeResult.Ok(identity)
            }
        } catch (cancelled: CancellationException) {
            throw cancelled
        } catch (_: IOException) {
            InstanceProbeResult.Unreachable
        }
    }

    override suspend fun verifyToken(baseUrl: String, token: String): TokenVerifyResult = withContext(Dispatchers.IO) {
        if (token.isBlank()) return@withContext TokenVerifyResult.Unauthorized
        val url = baseUrl.toHttpUrlOrNull()?.newBuilder()
            ?.addPathSegments(AUTH_VERIFY_PATH)
            ?.build()
            ?: return@withContext TokenVerifyResult.Unavailable

        // 使用无重定向、无全局 AuthInterceptor 副作用的专用客户端，仅对已验明身份的目标显式携带 Bearer token
        val request = Request.Builder()
            .url(url)
            .post(EMPTY_BODY)
            .header(HEADER_AUTHORIZATION, "$BEARER_PREFIX$token")
            .build()

        try {
            probeClient.newCall(request).execute().use { response ->
                when (response.code) {
                    in HTTP_SUCCESS_MIN..HTTP_SUCCESS_MAX -> TokenVerifyResult.Valid
                    HTTP_UNAUTHORIZED, HTTP_FORBIDDEN -> TokenVerifyResult.Unauthorized
                    else -> TokenVerifyResult.Unavailable
                }
            }
        } catch (cancelled: CancellationException) {
            throw cancelled
        } catch (_: IOException) {
            TokenVerifyResult.Unavailable
        }
    }

    /** 使用 Moshi 流式 JsonReader 解析（零反射，天然免疫 R8 混淆且可忽略未知扩展字段）。 */
    private fun parseInstanceIdentity(buffer: Buffer): InstanceIdentity? {
        return try {
            var instanceId: String? = null
            var version = ""
            val reader = JsonReader.of(buffer)
            reader.beginObject()
            while (reader.hasNext()) {
                when (reader.nextName()) {
                    FIELD_INSTANCE_ID -> {
                        if (reader.peek() == JsonReader.Token.STRING) {
                            instanceId = reader.nextString()
                        } else {
                            reader.skipValue()
                        }
                    }

                    FIELD_VERSION -> {
                        if (reader.peek() == JsonReader.Token.STRING) {
                            version = reader.nextString()
                        } else {
                            reader.skipValue()
                        }
                    }

                    else -> reader.skipValue()
                }
            }
            reader.endObject()
            if (reader.peek() != JsonReader.Token.END_DOCUMENT) return null
            val normalizedId = instanceId?.trim().orEmpty()
            if (normalizedId.isEmpty()) null else InstanceIdentity(instanceId = normalizedId, version = version.trim())
        } catch (_: Exception) {
            null
        }
    }

    companion object {
        /** 匿名实例身份端点（api/openapi.yaml GET /api/v1/instance；协议侧改动须同步此处）。 */
        const val INSTANCE_PATH = "api/v1/instance"

        /** 凭据探活端点（api/openapi.yaml POST /api/v1/auth/verify，204=有效、401=无效；协议侧改动须同步此处）。 */
        const val AUTH_VERIFY_PATH = "api/v1/auth/verify"

        /** 响应体读取上限（8 KiB）：正常 JSON 不足 256 字节，硬上限防止异常响应撑爆内存。 */
        const val MAX_RESPONSE_BODY_BYTES = 8 * 1024

        private const val FIELD_INSTANCE_ID = "instanceId"
        private const val FIELD_VERSION = "version"
        private const val HEADER_AUTHORIZATION = "Authorization"
        private const val HEADER_CACHE_CONTROL = "Cache-Control"
        private const val CACHE_CONTROL_NO_STORE = "no-store"
        private const val BEARER_PREFIX = "Bearer "
        private const val HTTP_OK = 200
        private const val HTTP_SUCCESS_MIN = 200
        private const val HTTP_SUCCESS_MAX = 299
        private const val HTTP_UNAUTHORIZED = 401
        private const val HTTP_FORBIDDEN = 403

        private val EMPTY_BODY = ByteArray(0).toRequestBody(null)
    }
}
