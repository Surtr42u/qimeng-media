package media.qimeng.app.core.network

import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.launch
import media.qimeng.app.core.network.di.ApplicationScope
import okhttp3.Interceptor
import okhttp3.Response
import java.io.IOException
import javax.inject.Inject
import javax.inject.Singleton

/** 已登录业务请求遇到网络可达性故障时的监听端口（由 [ServerFailoverCoordinator] 承接）。 */
fun interface ReachabilityFailureListener {
    fun onReachabilityFailure(failedBaseUrl: String)
}

/**
 * 鉴权拦截器：为全部请求注入 `Authorization: Bearer <token>`；收到 401 清 token 并广播事件；
 * 已登录请求发生网络可达性故障（IOException，排除主动取消与 401/403 鉴权错误）时通知切网协调器。
 *
 * 冻结口径（HANDOVER_APP M4-1）：
 * - 401 处理 = 清 token + 发事件，**禁止直接导航**——拦截器在 OkHttp 请求线程，导航属 UI 关注点，
 *   由 :app 壳层收集 [SessionEventBus.unauthorized] 与 token 状态流切换登录页；
 * - token 注入只看 [ServerConfigDataSource.currentToken]（内存缓存），不在请求线程做磁盘 IO；
 * - 401/403 鉴权错误绝不触发主/备地址切换（Phase 3 D-07）。
 *
 * 探活/登录两个免鉴权端点经过本拦截器时 token 可能为 null 或仍在——服务端对 security: [] 端点
 * 忽略该头，无副作用，无需按 URL 白名单跳过注入。匿名 `/api/v1/instance` 探测不走本拦截器，
 * 而是走独立零鉴权 `@AnonymousProbeClient`。
 */
@Singleton
class AuthInterceptor @Inject constructor(
    private val serverConfig: ServerConfigDataSource,
    private val sessionEvents: SessionEventBus,
    @ApplicationScope private val appScope: CoroutineScope,
    private val reachabilityFailureListener: ReachabilityFailureListener,
) : Interceptor {

    /** 测试与轻量装配便捷构造：不挂切网监听。 */
    constructor(
        serverConfig: ServerConfigDataSource,
        sessionEvents: SessionEventBus,
        appScope: CoroutineScope,
    ) : this(serverConfig, sessionEvents, appScope, ReachabilityFailureListener { })

    override fun intercept(chain: Interceptor.Chain): Response {
        val original = chain.request()
        val binding = original.tag(ServerRequestBinding::class.java)
        binding?.requireCurrent(serverConfig.currentServerUrl(), original.url)
        val token = serverConfig.currentToken()
        // token 读取后再核对，避免换址与凭据更新交错；已发出的请求始终持原 URL/token。
        binding?.requireCurrent(serverConfig.currentServerUrl(), original.url)
        val request = token
            ?.let { original.newBuilder().header(HEADER_AUTHORIZATION, "$BEARER_PREFIX$it").build() }
            ?: original
        val response = try {
            chain.proceed(request)
        } catch (ioError: IOException) {
            if (!chain.call().isCanceled() && !token.isNullOrBlank()) {
                val requestOrigin = ServerAddress.originOf(request.url)
                val currentActive = serverConfig.currentServerUrl()
                if (currentActive != null && ServerRequestBinding(currentActive).matches(requestOrigin)) {
                    reachabilityFailureListener.onReachabilityFailure(requestOrigin)
                }
            }
            throw ioError
        }
        if (response.code == HTTP_UNAUTHORIZED) {
            if (binding == null) onTokenRejected() else appScope.launch {
                // 旧端迟到的 401 不得登出已经切换的新端/新会话。
                if (binding.matches(serverConfig.currentServerUrl()) && serverConfig.currentToken() == token) {
                    serverConfig.clearToken()
                    sessionEvents.notifyUnauthorized()
                }
            }
        }
        return response
    }

    /** 401 处理：清 token（挂起操作放到应用级协程）+ 广播事件；重复 401 幂等（清空/发事件都无害）。 */
    private fun onTokenRejected() {
        appScope.launch { serverConfig.clearToken() }
        sessionEvents.notifyUnauthorized()
    }

    private companion object {
        /** 协议全局鉴权头（openapi.yaml components.securitySchemes bearerAuth, scheme: http bearer）。 */
        const val HEADER_AUTHORIZATION = "Authorization"

        /** Bearer 方案前缀（协议侧 bearerFormat "QM token"；改动须与 openapi.yaml 同步，反之亦然）。 */
        const val BEARER_PREFIX = "Bearer "

        /** 未认证状态码（openapi.yaml components.responses.Unauthorized）。 */
        const val HTTP_UNAUTHORIZED = 401
    }
}
