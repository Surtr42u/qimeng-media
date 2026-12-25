package media.qimeng.app.core.data.repository

import kotlinx.coroutines.flow.Flow
import kotlinx.coroutines.flow.distinctUntilChanged
import kotlinx.coroutines.flow.map
import kotlinx.coroutines.withTimeoutOrNull
import media.qimeng.app.core.network.AuthApiFactory
import media.qimeng.app.core.network.EndpointKind
import media.qimeng.app.core.network.InstanceProbeResult
import media.qimeng.app.core.network.SavedEndpoint
import media.qimeng.app.core.network.ServerAddress
import media.qimeng.app.core.network.ServerConfigDataSource
import media.qimeng.app.core.network.ServerIdentityProbe
import media.qimeng.app.core.network.SessionEventBus
import media.qimeng.app.core.network.TokenVerifyResult
import media.qimeng.sdk.infrastructure.ClientException
import media.qimeng.sdk.infrastructure.ServerException
import java.io.IOException
import javax.inject.Inject
import javax.inject.Singleton

/**
 * 登出时吊销服务端会话的时限（毫秒）。为什么 3 秒：切换目标常是「旧地址已不通」场景
 * （内嵌本机服务已停 / 旧 NAS 已关机），若沿用全局客户端 10s 读超时会拖死登出/切换流程；
 * 3s 覆盖局域网正常往返，超时即放弃吊销——本地 token 照清，残留会话由服务端过期策略兜底。
 */
internal const val logoutRevokeTimeoutMs = 3_000L

/**
 * [AuthRepository] 实现：编排探活→登录→持久化三步；不持有任何服务端地址假设
 * （地址或来自用户输入、或来自 ServerConfigDataSource，绝无第二处常量）。
 */
@Singleton
class AuthRepositoryImpl @Inject constructor(
    private val serverConfig: ServerConfigDataSource,
    private val authApiFactory: AuthApiFactory,
    private val serverIdentityProbe: ServerIdentityProbe,
    private val lanServerDiscovery: LanServerDiscovery,
    sessionEventBus: SessionEventBus,
) : AuthRepository {

    /** 兼容既有 4 参单测构造。 */
    constructor(
        serverConfig: ServerConfigDataSource,
        authApiFactory: AuthApiFactory,
        serverIdentityProbe: ServerIdentityProbe,
        sessionEventBus: SessionEventBus,
    ) : this(
        serverConfig = serverConfig,
        authApiFactory = authApiFactory,
        serverIdentityProbe = serverIdentityProbe,
        lanServerDiscovery = LanServerDiscovery { emptyList() },
        sessionEventBus = sessionEventBus,
    )

    override val serverUrl: Flow<String> = serverConfig.serverUrl

    override val primaryServerUrl: Flow<String> = serverConfig.primaryServerUrl

    override val fallbackServerUrl: Flow<String> = serverConfig.fallbackServerUrl

    override val boundInstanceId: Flow<String?> = serverConfig.boundInstanceId

    override val savedEndpoints: Flow<List<SavedEndpoint>> = serverConfig.savedEndpoints

    override val rememberedNasUrl: Flow<String> = serverConfig.rememberedNasUrl

    override val rememberedNasUrls: Flow<List<String>> = serverConfig.rememberedNasUrls

    override val isLoggedIn: Flow<Boolean> = serverConfig.token
        .map { it != null }
        .distinctUntilChanged()

    override val unauthorizedEvents: Flow<Unit> = sessionEventBus.unauthorized

    override suspend fun login(rawAddress: String, password: String): LoginResult {
        val baseUrl = ServerAddress.normalize(rawAddress)
            ?: return LoginResult.Failure(LoginError.InvalidAddress)
        val api = authApiFactory.create(baseUrl)

        // 第一步：探活（协议面路径 /api/v1/healthz）。不通即「地址不通」，不把网络问题误报成密码错
        try {
            api.probe()
        } catch (e: IOException) {
            return LoginResult.Failure(LoginError.ServerUnreachable)
        } catch (e: ClientException) {
            // 探针端点免鉴权且恒 200，收到 4xx 说明对端不是绮梦服务端——对用户而言等同地址不通
            return LoginResult.Failure(LoginError.ServerUnreachable)
        } catch (e: ServerException) {
            return LoginResult.Failure(LoginError.ServerUnreachable)
        }

        // 第二步：登录（密码非空走密码登录；空密码走 dev-login 免密通道——仅 dev 模式服务端可用）；
        // 成功后匿名读取 /api/v1/instance 锁定当前会话 boundInstanceId，先写地址与历史记忆再写 token
        // （壳层由 token 流驱动跳壳，地址与实例身份落盘后才翻登录态）
        return try {
            val token = if (password.isEmpty()) api.devLogin() else api.login(password)
            val fetchedInstanceId = (serverIdentityProbe.fetchInstance(baseUrl) as? InstanceProbeResult.Ok)
                ?.identity?.instanceId
            val existingPrimary = serverConfig.currentPrimaryServerUrl()
            val existingFallback = serverConfig.currentFallbackServerUrl()
            val existingEndpoints = serverConfig.currentSavedEndpoints()
            val existingBound = serverConfig.currentBoundInstanceId()
            val isKnownPoolMember =
                baseUrl == existingPrimary ||
                    baseUrl == existingFallback ||
                    existingEndpoints.any { it.url == baseUrl }
            val isSameInstancePairMember =
                (isKnownPoolMember && !existingPrimary.isNullOrBlank() &&
                    (existingBound == null || fetchedInstanceId == null || existingBound == fetchedInstanceId)) ||
                    (existingBound != null && fetchedInstanceId != null && existingBound == fetchedInstanceId)
            val nowMs = System.currentTimeMillis()
            val inferredKind = EndpointKind.inferFromUrl(baseUrl)
            if (isSameInstancePairMember) {
                serverConfig.switchActiveServerUrl(baseUrl)
                serverConfig.upsertSavedEndpoint(
                    SavedEndpoint(
                        url = baseUrl,
                        kind = existingEndpoints.firstOrNull { it.url == baseUrl }?.kind ?: inferredKind,
                        label = existingEndpoints.firstOrNull { it.url == baseUrl }?.label
                            ?: SavedEndpoint.defaultLabelFor(inferredKind),
                        lastVerifiedAtMs = nowMs,
                    ),
                )
            } else {
                serverConfig.updateServerUrl(baseUrl)
                serverConfig.updateFallbackServerUrl(null)
                serverConfig.updateSavedEndpoints(
                    listOf(
                        SavedEndpoint(
                            url = baseUrl,
                            kind = inferredKind,
                            label = SavedEndpoint.defaultLabelFor(inferredKind),
                            lastVerifiedAtMs = nowMs,
                        ),
                    ),
                )
            }
            serverConfig.updateBoundInstanceId(fetchedInstanceId)
            serverConfig.rememberLoginAddress(baseUrl)
            serverConfig.updateToken(token)
            LoginResult.Success
        } catch (e: IOException) {
            LoginResult.Failure(LoginError.ServerUnreachable)
        } catch (e: ClientException) {
            when {
                // dev-login 未开启时服务端恒 404（协议面语义，server auth_dev_test 锁定；协议侧改动须同步）
                password.isEmpty() && e.statusCode == HTTP_NOT_FOUND ->
                    LoginResult.Failure(LoginError.DevLoginUnavailable)
                e.statusCode == HTTP_UNAUTHORIZED -> LoginResult.Failure(LoginError.WrongPassword)
                else -> LoginResult.Failure(LoginError.Other("login client error ${e.statusCode}"))
            }
        } catch (e: ServerException) {
            LoginResult.Failure(LoginError.Other("login server error ${e.statusCode}"))
        }
    }

    override suspend fun saveFallbackServerUrl(rawAddress: String): FallbackAddressSaveResult {
        val trimmed = rawAddress.trim()
        if (trimmed.isEmpty()) {
            val primary = serverConfig.currentPrimaryServerUrl()
            val fallback = serverConfig.currentFallbackServerUrl()
            val active = serverConfig.currentServerUrl()
            if (!primary.isNullOrBlank() && active == fallback && primary != fallback) {
                serverConfig.switchActiveServerUrl(primary)
            }
            serverConfig.updateFallbackServerUrl(null)
            return FallbackAddressSaveResult.Saved
        }
        val normalized = ServerAddress.normalize(trimmed)
            ?: return FallbackAddressSaveResult.InvalidAddress
        val primary = serverConfig.currentPrimaryServerUrl()
        if (primary != null && normalized == primary) {
            return FallbackAddressSaveResult.SameAsPrimary
        }
        val tokenSnapshot = serverConfig.currentToken()

        // 老会话升级尚无 boundInstanceId 时，仅允许先在当前活跃已登录端匿名锁定，绝不凭空信任候选备用端
        var expectedInstanceId = serverConfig.currentBoundInstanceId()?.takeIf { it.isNotBlank() }
        if (expectedInstanceId == null) {
            val activeUrl = serverConfig.currentServerUrl()?.takeIf { it.isNotBlank() }
                ?: return FallbackAddressSaveResult.CurrentInstanceUnbound
            val activeProbe = serverIdentityProbe.fetchInstance(activeUrl)
            val resolved = (activeProbe as? InstanceProbeResult.Ok)?.identity?.instanceId
                ?: return FallbackAddressSaveResult.CurrentInstanceUnbound
            if (serverConfig.currentToken() != tokenSnapshot || serverConfig.currentPrimaryServerUrl() != primary) {
                return FallbackAddressSaveResult.CurrentInstanceUnbound
            }
            serverConfig.updateBoundInstanceId(resolved)
            expectedInstanceId = resolved
        }

        // 零凭据匿名核对目标 /api/v1/instance，若实例身份不一致则拒绝保存
        val candidateProbe = serverIdentityProbe.fetchInstance(normalized)
        if (candidateProbe !is InstanceProbeResult.Ok) {
            return FallbackAddressSaveResult.Unreachable
        }
        if (candidateProbe.identity.instanceId != expectedInstanceId) {
            return FallbackAddressSaveResult.InstanceMismatch
        }
        if (serverConfig.currentToken() != tokenSnapshot ||
            serverConfig.currentPrimaryServerUrl() != primary ||
            serverConfig.currentBoundInstanceId() != expectedInstanceId
        ) {
            return FallbackAddressSaveResult.CurrentInstanceUnbound
        }
        serverConfig.updateFallbackServerUrl(normalized)
        return FallbackAddressSaveResult.Saved
    }

    override suspend fun addSavedEndpoint(
        rawAddress: String,
        kind: EndpointKind?,
        label: String?,
    ): FallbackAddressSaveResult {
        val normalized = ServerAddress.normalize(rawAddress)
            ?: return FallbackAddressSaveResult.InvalidAddress
        val expectedInstanceId = ensureExpectedInstanceId()
            ?: return FallbackAddressSaveResult.CurrentInstanceUnbound
        val tokenSnapshot = serverConfig.currentToken()

        val probe = serverIdentityProbe.fetchInstance(normalized)
        if (probe !is InstanceProbeResult.Ok) return FallbackAddressSaveResult.Unreachable
        if (probe.identity.instanceId != expectedInstanceId) return FallbackAddressSaveResult.InstanceMismatch
        if (serverConfig.currentToken() != tokenSnapshot ||
            serverConfig.currentBoundInstanceId() != expectedInstanceId
        ) {
            return FallbackAddressSaveResult.CurrentInstanceUnbound
        }
        val finalKind = kind ?: EndpointKind.inferFromUrl(normalized)
        val finalLabel = label?.trim()?.takeIf { it.isNotEmpty() } ?: SavedEndpoint.defaultLabelFor(finalKind)
        serverConfig.upsertSavedEndpoint(
            SavedEndpoint(
                url = normalized,
                kind = finalKind,
                label = finalLabel,
                lastVerifiedAtMs = System.currentTimeMillis(),
            ),
        )
        return FallbackAddressSaveResult.Saved
    }

    override suspend fun activateSavedEndpoint(url: String): FallbackAddressSaveResult {
        val normalized = ServerAddress.normalize(url)
            ?: return FallbackAddressSaveResult.InvalidAddress
        val expectedInstanceId = ensureExpectedInstanceId()
            ?: return FallbackAddressSaveResult.CurrentInstanceUnbound
        val tokenSnapshot = serverConfig.currentToken()?.takeIf { it.isNotBlank() }
            ?: return FallbackAddressSaveResult.CurrentInstanceUnbound

        val probe = serverIdentityProbe.fetchInstance(normalized)
        if (probe !is InstanceProbeResult.Ok) return FallbackAddressSaveResult.Unreachable
        if (probe.identity.instanceId != expectedInstanceId) return FallbackAddressSaveResult.InstanceMismatch
        if (serverIdentityProbe.verifyToken(normalized, tokenSnapshot) != TokenVerifyResult.Valid) {
            return FallbackAddressSaveResult.Unreachable
        }
        if (serverConfig.currentToken() != tokenSnapshot ||
            serverConfig.currentBoundInstanceId() != expectedInstanceId
        ) {
            return FallbackAddressSaveResult.CurrentInstanceUnbound
        }
        serverConfig.switchActiveServerUrl(normalized)
        val existing = serverConfig.currentSavedEndpoints().firstOrNull { it.url == normalized }
        val kind = existing?.kind ?: EndpointKind.inferFromUrl(normalized)
        serverConfig.upsertSavedEndpoint(
            SavedEndpoint(
                url = normalized,
                kind = kind,
                label = existing?.label ?: SavedEndpoint.defaultLabelFor(kind),
                lastVerifiedAtMs = System.currentTimeMillis(),
            ),
        )
        return FallbackAddressSaveResult.Saved
    }

    override suspend fun removeSavedEndpoint(url: String) {
        val active = serverConfig.currentServerUrl()?.let(ServerAddress::normalize)
        val target = ServerAddress.normalize(url) ?: url.trim()
        if (active == target) return
        serverConfig.removeSavedEndpoint(target)
    }

    override suspend fun discoverAndAddLanEndpoints(): Int {
        val expectedInstanceId = ensureExpectedInstanceId() ?: return 0
        val tokenSnapshot = serverConfig.currentToken()
        val hints = serverConfig.currentSavedEndpoints()
            .filter { it.kind.isLanLike() || ServerAddress.isPrivateLanAddress(it.url) }
            .map { it.url }
        val discovered = runCatching { lanServerDiscovery.discover(hints) }.getOrDefault(emptyList())
        val existingUrls = serverConfig.currentSavedEndpoints().map { it.url }.toMutableSet()
        var added = 0
        for (raw in discovered) {
            val normalized = ServerAddress.normalize(raw) ?: continue
            if (!ServerAddress.isPrivateLanAddress(normalized) || normalized in existingUrls) continue
            val probe = serverIdentityProbe.fetchInstance(normalized)
            if (probe !is InstanceProbeResult.Ok || probe.identity.instanceId != expectedInstanceId) continue
            if (serverConfig.currentToken() != tokenSnapshot ||
                serverConfig.currentBoundInstanceId() != expectedInstanceId
            ) {
                return added
            }
            serverConfig.upsertSavedEndpoint(
                SavedEndpoint(
                    url = normalized,
                    kind = EndpointKind.LAN,
                    label = SavedEndpoint.defaultLabelFor(EndpointKind.LAN),
                    lastVerifiedAtMs = System.currentTimeMillis(),
                ),
            )
            existingUrls += normalized
            added += 1
        }
        return added
    }

    private suspend fun ensureExpectedInstanceId(): String? {
        serverConfig.currentBoundInstanceId()?.takeIf { it.isNotBlank() }?.let { return it }
        val tokenSnapshot = serverConfig.currentToken()
        val activeUrl = serverConfig.currentServerUrl()?.takeIf { it.isNotBlank() } ?: return null
        val probe = serverIdentityProbe.fetchInstance(activeUrl)
        val resolved = (probe as? InstanceProbeResult.Ok)?.identity?.instanceId ?: return null
        if (serverConfig.currentToken() != tokenSnapshot || serverConfig.currentServerUrl() != activeUrl) {
            return null
        }
        serverConfig.updateBoundInstanceId(resolved)
        return resolved
    }

    // 清 token 前尽力吊销当前会话（ADR-0021 多设备并发会话：登录不再挤掉其他设备，本设备的
    // 会话也就必须显式吊销，否则服务端 auth_sessions 行会一直活到过期）。尽力语义：吊销失败/
    // 超时一律忽略、本地照清——登出是本地状态切换，不许被网络问题（旧地址已停机等）阻塞。
    // 已知且无害的副作用：吊销请求若收 401（token 已过期/已被吊销）会触发 AuthInterceptor 的
    // sessionExpired 广播——登出流中壳层本来就要切登录页，冗余事件无实害。
    private suspend fun revokeCurrentSessionBestEffort() {
        val baseUrl = serverConfig.currentServerUrl() ?: return // 从未登录过：无会话可吊销
        runCatching {
            withTimeoutOrNull(logoutRevokeTimeoutMs) {
                authApiFactory.create(baseUrl).logout()
            }
        }
    }

    override suspend fun logout() {
        revokeCurrentSessionBestEffort()
        serverConfig.clearToken()
    }

    // 吊销用的是此刻仍是旧值的 token/地址（先吊销再切地址），随后按既定次序先写地址再清 token
    // ——顺序理由见接口 KDoc（换登录页回填的确定性）；主动切换全新地址时同步清理旧备用地址与旧 boundInstanceId
    override suspend fun logoutWithStagedUrl(url: String) {
        revokeCurrentSessionBestEffort()
        val existingPrimary = serverConfig.currentPrimaryServerUrl()
        val existingFallback = serverConfig.currentFallbackServerUrl()
        val existingEndpoints = serverConfig.currentSavedEndpoints()
        val normalized = ServerAddress.normalize(url)
        val knownMember = normalized != null && (
            normalized == existingPrimary ||
                normalized == existingFallback ||
                existingEndpoints.any { it.url == normalized }
            )
        if (!knownMember) {
            serverConfig.updateFallbackServerUrl(null)
            serverConfig.updateSavedEndpoints(emptyList())
        }
        serverConfig.updateServerUrl(url)
        serverConfig.clearToken()
    }

    private companion object {
        /** 未认证状态码（openapi.yaml components.responses.Unauthorized；协议侧改动须同步）。 */
        const val HTTP_UNAUTHORIZED = 401

        /** 资源不存在状态码（dev-login 未开启时服务端返回 404 不泄露信息；协议侧改动须同步）。 */
        const val HTTP_NOT_FOUND = 404
    }
}
