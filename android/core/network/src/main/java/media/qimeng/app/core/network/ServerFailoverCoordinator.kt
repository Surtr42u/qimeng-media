package media.qimeng.app.core.network

import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Deferred
import kotlinx.coroutines.async
import kotlinx.coroutines.delay
import kotlinx.coroutines.flow.collectLatest
import kotlinx.coroutines.flow.distinctUntilChanged
import kotlinx.coroutines.flow.map
import kotlinx.coroutines.launch
import kotlinx.coroutines.sync.Mutex
import kotlinx.coroutines.sync.withLock
import media.qimeng.app.core.network.di.ApplicationScope
import javax.inject.Inject
import javax.inject.Singleton

/** 触发主/备地址切换评估的事件源。 */
enum class FailoverTrigger {
    /** 系统网络传输类型变化（Wi-Fi ↔ 移动蜂窝等）。 */
    NETWORK_CHANGED,

    /** 已登录业务请求遇到网络可达性故障（连接拒绝/超时/断连；401/403 绝不触发）。 */
    REACHABILITY_FAILURE,

    /** 应用启动或登录态恢复后的初始校准。 */
    APP_START,
}

/** 单次主/备地址切换评估的确定性结果（供协调器消费与 JVM 状态机单测断言）。 */
sealed interface FailoverOutcome {
    /** 已通过两步安全校验并原子更新当前活跃地址。 */
    data class Switched(val fromUrl: String, val toUrl: String) : FailoverOutcome

    /** 当前活跃地址已是最优选择，无需切换。 */
    data object AlreadyOptimal : FailoverOutcome

    /** 未配置独立备用地址（无第二白名单目标）。 */
    data object NoAlternative : FailoverOutcome

    /** 当前未登录，不做已登录态切服。 */
    data object NotLoggedIn : FailoverOutcome

    /** 当前会话未绑定 instanceId 且活跃端无法匿名确认身份，拒绝盲切。 */
    data object UnboundInstance : FailoverOutcome

    /** 目标地址不可达、超时或非 200 响应。 */
    data object TargetUnreachable : FailoverOutcome

    /** 目标地址返回的 instanceId 与当前会话 boundInstanceId 不一致（已中止且零发送 Token）。 */
    data object InstanceMismatch : FailoverOutcome

    /** 目标身份一致但当前会话 Token 已被服务端拒绝（401/403），中止切换。 */
    data object TokenRejected : FailoverOutcome

    /** 同一对主/备地址处于失败冷却窗口内，跳过重复探测。 */
    data object Throttled : FailoverOutcome

    /** 探测期间登录态或主/备配置发生变化，放弃过时切换结果防迟到覆盖。 */
    data object SessionChanged : FailoverOutcome
}

/**
 * 纯函数路由决策器（Phase 3 D-07）：严格限定在用户显式保存的 `{primaryUrl, fallbackUrl}` 白名单内选择目标。
 *
 * - 永不引入未保存地址或局域网 UDP 发现候选；
 * - 移动蜂窝网络（[NetworkTransportKind.CELLULAR_ONLY]）直接跳过私网局域网地址，直切非私网备用地址，
 *   且在蜂窝下永不尝试切回私网主地址；
 * - Wi-Fi/以太网（[NetworkTransportKind.WIFI_OR_LAN]）在切网或启动校准时优先尝试切回主地址，
 *   可达性故障时切换到另一白名单地址。
 */
object ServerEndpointSelector {

    fun selectCandidate(
        activeUrl: String?,
        primaryUrl: String?,
        fallbackUrl: String?,
        transport: NetworkTransportKind,
        trigger: FailoverTrigger,
    ): String? {
        val active = activeUrl?.trim()?.ifEmpty { null } ?: return null
        val primary = primaryUrl?.trim()?.ifEmpty { null } ?: return null
        val fallback = fallbackUrl?.trim()?.ifEmpty { null } ?: return null
        if (primary == fallback) return null
        if (transport == NetworkTransportKind.OFFLINE) return null

        val whitelist = listOf(primary, fallback)
        if (active !in whitelist) return null
        val other = if (active == primary) fallback else primary

        return when (transport) {
            NetworkTransportKind.CELLULAR_ONLY -> selectOnCellular(active, other, trigger)
            NetworkTransportKind.WIFI_OR_LAN -> selectOnWifiOrLan(active, primary, other, trigger)
            NetworkTransportKind.OTHER -> if (trigger == FailoverTrigger.REACHABILITY_FAILURE) other else null
            NetworkTransportKind.OFFLINE -> null
        }
    }

    private fun selectOnCellular(
        active: String,
        other: String,
        trigger: FailoverTrigger,
    ): String? {
        val activeIsPrivate = ServerAddress.isPrivateLanAddress(active)
        val otherIsPrivate = ServerAddress.isPrivateLanAddress(other)
        // 当前是私网主地址、备用是非私网（如 Tailscale）→ 无论切网/启动/故障，直接跳过私网切向备用
        if (activeIsPrivate && !otherIsPrivate) return other
        // 蜂窝网络下绝不切向私网地址
        if (otherIsPrivate) return null
        // 主/备均为非私网时仅在可达性故障时切向另一地址
        return if (trigger == FailoverTrigger.REACHABILITY_FAILURE) other else null
    }

    private fun selectOnWifiOrLan(
        active: String,
        primary: String,
        other: String,
        trigger: FailoverTrigger,
    ): String? = when (trigger) {
        FailoverTrigger.NETWORK_CHANGED,
        FailoverTrigger.APP_START,
        -> if (active != primary) primary else null

        FailoverTrigger.REACHABILITY_FAILURE -> other
    }
}

/**
 * Android LAN ↔ Tailscale 主/备地址无感切网协调器（Phase 3 D-07）。
 *
 * 核心安全不变量：
 * 1. 严格白名单：只允许在 `ServerConfigDataSource` 中用户显式保存的主/备地址对之间切换；
 * 2. 未绑定不盲切：老会话升级尚无 `boundInstanceId` 时，仅允许先在当前已登录活跃地址上匿名锁定，
 *    失败则直接中止，绝不凭空信任备用地址；
 * 3. 两步零泄露校验：切向目标前必须先匿名 `GET /api/v1/instance` 严格比对 `instanceId`，
 *    不匹配/不可达立即中止（零发送 Bearer Token）；匹配后再用现有 Token 探活 `POST /api/v1/auth/verify`；
 * 4. 单飞与节流：并发故障共享单次探测，失败对在冷却窗内节流，网络传输切换立即解除冷却；
 * 5. 提交前复核快照：防止慢探测完成时会话已登出或用户已手动换服造成迟到覆盖。
 */
@Singleton
class ServerFailoverCoordinator internal constructor(
    private val serverConfig: ServerConfigDataSource,
    private val identityProbe: ServerIdentityProbe,
    private val transportProbe: NetworkTransportProbe,
    private val appScope: CoroutineScope,
    private val clockMs: () -> Long,
    private val networkDebounceMs: Long,
    private val failureCooldownMs: Long,
) : ReachabilityFailureListener {

    @Inject
    constructor(
        serverConfig: ServerConfigDataSource,
        identityProbe: ServerIdentityProbe,
        transportProbe: NetworkTransportProbe,
        @ApplicationScope appScope: CoroutineScope,
    ) : this(
        serverConfig = serverConfig,
        identityProbe = identityProbe,
        transportProbe = transportProbe,
        appScope = appScope,
        clockMs = { System.nanoTime() / 1_000_000L },
        networkDebounceMs = DEFAULT_NETWORK_DEBOUNCE_MS,
        failureCooldownMs = DEFAULT_FAILURE_COOLDOWN_MS,
    )

    private val mutex = Mutex()
    private var inFlight: Deferred<FailoverOutcome>? = null
    private var lastFailedPair: Pair<String, String>? = null
    private var lastFailedAtMs: Long = NOT_RECORDED_SENTINEL

    /** 应用启动接线（QimengApplication.onCreate 调用一次）：监听登录态与系统网络传输变化。 */
    fun onAppCreate() {
        appScope.launch {
            serverConfig.token
                .map { !it.isNullOrBlank() }
                .distinctUntilChanged()
                .collectLatest { loggedIn ->
                    if (!loggedIn) return@collectLatest
                    ensureInstanceBound()
                    evaluate(FailoverTrigger.APP_START)
                    var firstEmission = true
                    transportProbe.transportChanges.collectLatest { _ ->
                        if (firstEmission) {
                            firstEmission = false
                            return@collectLatest
                        }
                        if (networkDebounceMs > 0L) delay(networkDebounceMs)
                        evaluate(FailoverTrigger.NETWORK_CHANGED)
                    }
                }
        }
    }

    /** 拦截器检测到当前活跃服务端可达性故障（IOException）时异步触发无感切网。 */
    override fun onReachabilityFailure(failedBaseUrl: String) {
        appScope.launch {
            evaluate(FailoverTrigger.REACHABILITY_FAILURE, failedBaseUrl = failedBaseUrl)
        }
    }

    /**
     * 老会话升级兜底：若当前已登录但尚未记录 `boundInstanceId`，仅在当前活跃地址上
     * 匿名查询 `GET /api/v1/instance` 并锁定身份，绝不查询陌生或备用地址。
     */
    suspend fun ensureInstanceBound(): String? {
        val tokenSnapshot = serverConfig.currentToken()?.takeIf { it.isNotBlank() } ?: return null
        serverConfig.currentBoundInstanceId()?.takeIf { it.isNotBlank() }?.let { return it }
        val activeUrl = serverConfig.currentServerUrl()?.takeIf { it.isNotBlank() } ?: return null

        val result = identityProbe.fetchInstance(activeUrl)
        val instanceId = (result as? InstanceProbeResult.Ok)?.identity?.instanceId ?: return null

        return mutex.withLock {
            if (serverConfig.currentToken() != tokenSnapshot || serverConfig.currentServerUrl() != activeUrl) {
                return@withLock null
            }
            serverConfig.currentBoundInstanceId()?.takeIf { it.isNotBlank() } ?: run {
                serverConfig.updateBoundInstanceId(instanceId)
                instanceId
            }
        }
    }

    /**
     * 执行一次主/备地址切换评估（并发单飞 + 失败冷却 + 两步安全校验）。
     *
     * @param failedBaseUrl 故障来源 origin（仅 [FailoverTrigger.REACHABILITY_FAILURE] 携带）；
     *   若与当前活跃地址不一致，说明活跃地址已被其他协程切走，直接跳过避免误切回。
     */
    suspend fun evaluate(
        trigger: FailoverTrigger,
        failedBaseUrl: String? = null,
    ): FailoverOutcome {
        if (trigger == FailoverTrigger.NETWORK_CHANGED) {
            mutex.withLock {
                lastFailedPair = null
                lastFailedAtMs = NOT_RECORDED_SENTINEL
            }
        }

        val deferred: Deferred<FailoverOutcome> = mutex.withLock {
            val activeJob = inFlight?.takeIf { it.isActive }
            if (activeJob != null && trigger == FailoverTrigger.REACHABILITY_FAILURE) {
                activeJob
            } else {
                // NETWORK_CHANGED / APP_START 等前序在途任务完成后用最新网络状态复评
                val predecessor = activeJob
                appScope.async {
                    if (predecessor != null) {
                        runCatching { predecessor.await() }
                    }
                    executeEvaluation(trigger, failedBaseUrl)
                }.also { inFlight = it }
            }
        }

        return try {
            deferred.await()
        } catch (cancelled: CancellationException) {
            throw cancelled
        } finally {
            mutex.withLock {
                if (inFlight === deferred && deferred.isCompleted) {
                    inFlight = null
                }
            }
        }
    }

    private suspend fun executeEvaluation(
        trigger: FailoverTrigger,
        failedBaseUrl: String?,
    ): FailoverOutcome {
        val tokenSnapshot = serverConfig.currentToken()?.takeIf { it.isNotBlank() }
            ?: return FailoverOutcome.NotLoggedIn
        val activeUrl = serverConfig.currentServerUrl()?.takeIf { it.isNotBlank() }
            ?: return FailoverOutcome.NoAlternative
        val primaryUrl = serverConfig.currentPrimaryServerUrl()?.takeIf { it.isNotBlank() }
            ?: return FailoverOutcome.NoAlternative
        val fallbackUrl = serverConfig.currentFallbackServerUrl()?.takeIf { it.isNotBlank() }
            ?: return FailoverOutcome.NoAlternative

        if (primaryUrl == fallbackUrl) return FailoverOutcome.NoAlternative

        // 迟到的旧地址 IO 故障不再触发切走刚切好的新活跃地址
        if (trigger == FailoverTrigger.REACHABILITY_FAILURE &&
            failedBaseUrl != null &&
            !ServerRequestBinding(activeUrl).matches(failedBaseUrl)
        ) {
            return FailoverOutcome.AlreadyOptimal
        }

        val transport = transportProbe.currentTransport()
        val targetUrl = ServerEndpointSelector.selectCandidate(
            activeUrl = activeUrl,
            primaryUrl = primaryUrl,
            fallbackUrl = fallbackUrl,
            transport = transport,
            trigger = trigger,
        ) ?: return FailoverOutcome.AlreadyOptimal

        if (trigger == FailoverTrigger.REACHABILITY_FAILURE && isInFailureCooldown(activeUrl, targetUrl)) {
            return FailoverOutcome.Throttled
        }

        // 未绑定实例身份时先且仅先向当前活跃地址匿名锁定；锁定失败立即中止，绝不盲切
        val expectedInstanceId = serverConfig.currentBoundInstanceId()?.takeIf { it.isNotBlank() }
            ?: ensureInstanceBound()
            ?: return FailoverOutcome.UnboundInstance

        // 第一步（零凭据）：匿名 GET /api/v1/instance 严格核对实例身份，不匹配/失败立即中止
        val instanceResult = identityProbe.fetchInstance(targetUrl)
        if (instanceResult !is InstanceProbeResult.Ok) {
            recordFailure(activeUrl, targetUrl)
            return FailoverOutcome.TargetUnreachable
        }
        if (instanceResult.identity.instanceId != expectedInstanceId) {
            recordFailure(activeUrl, targetUrl)
            return FailoverOutcome.InstanceMismatch
        }

        // 第二步：instanceId 严格匹配后，再用现有 Bearer Token 探活 POST /api/v1/auth/verify
        when (identityProbe.verifyToken(targetUrl, tokenSnapshot)) {
            TokenVerifyResult.Valid -> Unit
            TokenVerifyResult.Unauthorized -> {
                recordFailure(activeUrl, targetUrl)
                return FailoverOutcome.TokenRejected
            }

            TokenVerifyResult.Unavailable -> {
                recordFailure(activeUrl, targetUrl)
                return FailoverOutcome.TargetUnreachable
            }
        }

        // 原子提交前复核会话快照与白名单，阻断并发登出/换服导致的迟到覆盖
        return mutex.withLock {
            val currentPrimary = serverConfig.currentPrimaryServerUrl()
            val currentFallback = serverConfig.currentFallbackServerUrl()
            val stillWhitelisted = targetUrl == currentPrimary || targetUrl == currentFallback
            val sessionIntact = serverConfig.currentToken() == tokenSnapshot &&
                serverConfig.currentBoundInstanceId() == expectedInstanceId &&
                serverConfig.currentServerUrl() == activeUrl &&
                stillWhitelisted
            if (!sessionIntact) {
                return@withLock FailoverOutcome.SessionChanged
            }
            serverConfig.switchActiveServerUrl(targetUrl)
            lastFailedPair = null
            lastFailedAtMs = NOT_RECORDED_SENTINEL
            FailoverOutcome.Switched(fromUrl = activeUrl, toUrl = targetUrl)
        }
    }

    private suspend fun isInFailureCooldown(activeUrl: String, targetUrl: String): Boolean = mutex.withLock {
        if (lastFailedAtMs == NOT_RECORDED_SENTINEL) return@withLock false
        lastFailedPair == (activeUrl to targetUrl) && (clockMs() - lastFailedAtMs) < failureCooldownMs
    }

    private suspend fun recordFailure(activeUrl: String, targetUrl: String) = mutex.withLock {
        lastFailedPair = activeUrl to targetUrl
        lastFailedAtMs = clockMs()
    }

    companion object {
        /** 网络切换回调防抖（毫秒）：吸收 Wi-Fi ↔ 5G 切换瞬间系统的连续状态抖动。 */
        const val DEFAULT_NETWORK_DEBOUNCE_MS = 300L

        /** 同一对地址可达性故障切换失败后的冷却时长（毫秒），防双端均不可达时探测风暴。 */
        const val DEFAULT_FAILURE_COOLDOWN_MS = 10_000L

        private const val NOT_RECORDED_SENTINEL = Long.MIN_VALUE
    }
}
