package media.qimeng.app.core.network

import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.CompletableDeferred
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Deferred
import kotlinx.coroutines.async
import kotlinx.coroutines.coroutineScope
import kotlinx.coroutines.delay
import kotlinx.coroutines.flow.collectLatest
import kotlinx.coroutines.flow.distinctUntilChanged
import kotlinx.coroutines.flow.map
import kotlinx.coroutines.launch
import kotlinx.coroutines.sync.Mutex
import kotlinx.coroutines.sync.withLock
import kotlinx.coroutines.withTimeoutOrNull
import media.qimeng.app.core.network.di.ApplicationScope
import java.io.IOException
import java.util.concurrent.ConcurrentHashMap
import java.util.concurrent.atomic.AtomicBoolean
import java.util.concurrent.atomic.AtomicInteger
import javax.inject.Inject
import javax.inject.Singleton

/** 触发多端点/主备地址切换评估的事件源。 */
enum class FailoverTrigger {
    /** 系统网络传输类型变化（Wi-Fi ↔ 移动蜂窝等）。 */
    NETWORK_CHANGED,

    /** 已登录业务请求遇到网络可达性故障（连接拒绝/超时/断连；401/403 绝不触发）。 */
    REACHABILITY_FAILURE,

    /** 应用启动或登录态恢复后的初始校准。 */
    APP_START,
}

/** 单次切换评估的确定性结果（供协调器消费与 JVM 状态机单测断言）。 */
sealed interface FailoverOutcome {
    /** 已通过两步安全校验并原子更新当前活跃地址。 */
    data class Switched(val fromUrl: String, val toUrl: String) : FailoverOutcome

    /** 当前活跃地址已是最优选择，无需切换。 */
    data object AlreadyOptimal : FailoverOutcome

    /** 未配置独立备用地址或无可探候选。 */
    data object NoAlternative : FailoverOutcome

    /** 当前未登录，不做已登录态切服。 */
    data object NotLoggedIn : FailoverOutcome

    /** 当前会话未绑定 instanceId 且活跃端无法匿名确认身份，拒绝盲切。 */
    data object UnboundInstance : FailoverOutcome

    /** 所有候选地址不可达、超时或非 200 响应。 */
    data object TargetUnreachable : FailoverOutcome

    /** 候选地址返回的 instanceId 与当前会话 boundInstanceId 不一致（已中止且零发送 Token）。 */
    data object InstanceMismatch : FailoverOutcome

    /** 目标身份一致但当前会话 Token 已被服务端拒绝（401/403），中止切换。 */
    data object TokenRejected : FailoverOutcome

    /** 同一活跃地址处于失败冷却窗口内，跳过重复探测。 */
    data object Throttled : FailoverOutcome

    /** 探测期间登录态或配置发生变化，放弃过时切换结果防迟到覆盖。 */
    data object SessionChanged : FailoverOutcome
}

/** 按网络形态与触发原因拆解出的分阶段探测计划（纯函数产物）。 */
data class EndpointProbePlan(
    val savedLanCandidates: List<String> = emptyList(),
    val sameHostPortCandidates: List<String> = emptyList(),
    val allowUdpDiscovery: Boolean = false,
    val remoteCandidates: List<String> = emptyList(),
) {
    val isEmpty: Boolean
        get() = savedLanCandidates.isEmpty() &&
            sameHostPortCandidates.isEmpty() &&
            !allowUdpDiscovery &&
            remoteCandidates.isEmpty()
}

/**
 * 纯函数路由决策器（T-08 第 2 层，修订 Phase 3 D-07）：
 * - **蜂窝网络（CELLULAR_ONLY）**：直接跳过所有私网局域网端点，绝不扫描端口或发 UDP 发现，
 *   按 `TAILSCALE > TUNNEL > CUSTOM` 顺序探活非私网端点；
 * - **Wi-Fi / 以太网（WIFI_OR_LAN）**：
 *   - 故障自愈：先 ① 池内其他已存局域网端点 → ② 同主机短备选端口（`8420/18420/28420/38420`）
 *     → ③ UDP `18421` 发现 → ④ 回退池内 `TAILSCALE/TUNNEL/CUSTOM`；
 *   - 切回 Wi-Fi / 启动校准：若当前在远程端点，尝试低延迟局域网端点（①→②→③），不无故重探远程端点；
 * - **严格零 Token 泄露前提**：本函数仅产出候选计划，真实切服必经 [ServerFailoverCoordinator] 两步校验。
 */
object ServerEndpointSelector {

    fun buildEffectivePool(
        primaryUrl: String?,
        fallbackUrl: String?,
        savedEndpoints: List<SavedEndpoint>,
    ): List<SavedEndpoint> {
        val merged = LinkedHashMap<String, SavedEndpoint>()
        savedEndpoints.forEach { ep ->
            val norm = ServerAddress.normalize(ep.url) ?: return@forEach
            merged.putIfAbsent(norm, ep.copy(url = norm))
        }
        listOfNotNull(primaryUrl, fallbackUrl).forEach { raw ->
            val norm = ServerAddress.normalize(raw) ?: return@forEach
            if (norm !in merged) {
                val kind = EndpointKind.inferFromUrl(norm)
                merged[norm] = SavedEndpoint(
                    url = norm,
                    kind = kind,
                    label = SavedEndpoint.defaultLabelFor(kind),
                )
            }
        }
        return merged.values.toList()
    }

    fun buildPlan(
        activeUrl: String?,
        primaryUrl: String?,
        fallbackUrl: String?,
        savedEndpoints: List<SavedEndpoint>,
        transport: NetworkTransportKind,
        trigger: FailoverTrigger,
    ): EndpointProbePlan {
        val active = activeUrl?.let(ServerAddress::normalize) ?: return EndpointProbePlan()
        if (transport == NetworkTransportKind.OFFLINE) return EndpointProbePlan()
        val pool = buildEffectivePool(primaryUrl, fallbackUrl, savedEndpoints)
        val lanEndpoints = pool
            .filter { isLanEndpoint(it) }
            .sortedByDescending { it.lastVerifiedAtMs }
        val remoteEndpoints = pool
            .filterNot { isLanEndpoint(it) }
            .sortedWith(
                compareBy<SavedEndpoint> { remotePriority(it.kind) }
                    .thenByDescending { it.lastVerifiedAtMs },
            )
        val otherLanUrls = lanEndpoints.map { it.url }.filter { it != active }.distinct()
        val otherRemoteUrls = remoteEndpoints.map { it.url }.filter { it != active }.distinct()

        return when (transport) {
            NetworkTransportKind.CELLULAR_ONLY -> {
                val activeIsPrivate = ServerAddress.isPrivateLanAddress(active)
                val remote = if (activeIsPrivate || trigger == FailoverTrigger.REACHABILITY_FAILURE) {
                    otherRemoteUrls
                } else {
                    emptyList()
                }
                EndpointProbePlan(remoteCandidates = remote)
            }

            NetworkTransportKind.WIFI_OR_LAN -> {
                val activeIsPrivate = ServerAddress.isPrivateLanAddress(active)
                when (trigger) {
                    FailoverTrigger.NETWORK_CHANGED,
                    FailoverTrigger.APP_START,
                    -> {
                        if (activeIsPrivate) {
                            EndpointProbePlan()
                        } else {
                            val portHosts = lanEndpoints.map { it.url }.distinct()
                            val portCandidates = portHosts
                                .flatMap(ServerAddress::candidatePortUrls)
                                .filter { it != active && it !in otherLanUrls }
                                .distinct()
                            EndpointProbePlan(
                                savedLanCandidates = otherLanUrls,
                                sameHostPortCandidates = portCandidates,
                                allowUdpDiscovery = true,
                            )
                        }
                    }

                    FailoverTrigger.REACHABILITY_FAILURE -> {
                        val portSeeds = buildList {
                            if (activeIsPrivate) add(active)
                            addAll(otherLanUrls)
                        }.distinct()
                        val portCandidates = portSeeds
                            .flatMap(ServerAddress::candidatePortUrls)
                            .filter { it != active && it !in otherLanUrls }
                            .distinct()
                        EndpointProbePlan(
                            savedLanCandidates = otherLanUrls,
                            sameHostPortCandidates = portCandidates,
                            allowUdpDiscovery = true,
                            remoteCandidates = otherRemoteUrls,
                        )
                    }
                }
            }

            NetworkTransportKind.OTHER -> {
                if (trigger == FailoverTrigger.REACHABILITY_FAILURE) {
                    EndpointProbePlan(
                        remoteCandidates = otherRemoteUrls + otherLanUrls,
                    )
                } else {
                    EndpointProbePlan()
                }
            }

            NetworkTransportKind.OFFLINE -> EndpointProbePlan()
        }
    }

    /** 兼容旧单候选查询入口：返回当前策略下优先尝试的第一个候选 URL。 */
    fun selectCandidate(
        activeUrl: String?,
        primaryUrl: String?,
        fallbackUrl: String?,
        transport: NetworkTransportKind,
        trigger: FailoverTrigger,
    ): String? {
        val active = activeUrl?.let(ServerAddress::normalize) ?: return null
        val primary = primaryUrl?.let(ServerAddress::normalize) ?: return null
        val fallback = fallbackUrl?.let(ServerAddress::normalize) ?: return null
        if (primary == fallback) return null
        if (active != primary && active != fallback) return null
        val plan = buildPlan(
            activeUrl = active,
            primaryUrl = primary,
            fallbackUrl = fallback,
            savedEndpoints = emptyList(),
            transport = transport,
            trigger = trigger,
        )
        return (plan.savedLanCandidates + plan.remoteCandidates).firstOrNull()
    }

    private fun isLanEndpoint(endpoint: SavedEndpoint): Boolean =
        endpoint.kind.isLanLike() || ServerAddress.isPrivateLanAddress(endpoint.url)

    private fun remotePriority(kind: EndpointKind): Int = when (kind) {
        EndpointKind.TAILSCALE -> 0
        EndpointKind.TUNNEL -> 1
        EndpointKind.CUSTOM -> 2
        EndpointKind.LAN -> 3
    }
}

/**
 * Android 全场景同实例多端点池与 Wi-Fi 局域网无感自愈协调器（T-08 第 2 层，修订 Phase 3 D-07）。
 *
 * 核心安全不变量：
 * 1. 未绑定不盲切：老会话尚无 `boundInstanceId` 时，仅向当前已登录活跃地址匿名锁定身份；
 * 2. 两步零泄露校验：切向任何候选（含已存端点、备选端口、UDP 发现地址）前，必须先经独立
 *    `@AnonymousProbeClient`（零 Auth、禁重定向）匿名 `GET /api/v1/instance` 严格比对
 *    `instanceId == boundInstanceId`，不匹配立即跳过且**零发送 Bearer Token**；
 * 3. 匹配后再 `POST /api/v1/auth/verify` 验证会话有效，401/403 立即中止绝不切服；
 * 4. 单飞、失败冷却防风暴、会话快照防迟到覆盖。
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
    private val lanDiscoverer: LanEndpointDiscoverer = LanEndpointDiscoverer.NONE,
    private val wallClockMs: () -> Long = System::currentTimeMillis,
) : ReachabilityFailureListener {

    @Inject
    constructor(
        serverConfig: ServerConfigDataSource,
        identityProbe: ServerIdentityProbe,
        transportProbe: NetworkTransportProbe,
        lanDiscoverer: LanEndpointDiscoverer,
        @ApplicationScope appScope: CoroutineScope,
    ) : this(
        serverConfig = serverConfig,
        identityProbe = identityProbe,
        transportProbe = transportProbe,
        appScope = appScope,
        clockMs = { System.nanoTime() / 1_000_000L },
        networkDebounceMs = DEFAULT_NETWORK_DEBOUNCE_MS,
        failureCooldownMs = DEFAULT_FAILURE_COOLDOWN_MS,
        lanDiscoverer = lanDiscoverer,
    )

    private val mutex = Mutex()
    private var inFlight: Deferred<FailoverOutcome>? = null
    private var lastFailedActiveUrl: String? = null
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

    /** 拦截器检测到当前活跃服务端可达性故障（IOException）时异步触发无感自愈/切网。 */
    override fun onReachabilityFailure(failedBaseUrl: String) {
        appScope.launch {
            evaluate(FailoverTrigger.REACHABILITY_FAILURE, failedBaseUrl = failedBaseUrl)
        }
    }

    /** 老会话升级兜底：仅向当前活跃地址匿名查询 `GET /api/v1/instance` 并锁定身份。 */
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

    /** 执行一次多端点切换/自愈评估（并发单飞 + 失败冷却 + 两步安全校验）。 */
    suspend fun evaluate(
        trigger: FailoverTrigger,
        failedBaseUrl: String? = null,
    ): FailoverOutcome {
        if (trigger == FailoverTrigger.NETWORK_CHANGED) {
            mutex.withLock {
                lastFailedActiveUrl = null
                lastFailedAtMs = NOT_RECORDED_SENTINEL
            }
        }

        val deferred: Deferred<FailoverOutcome> = mutex.withLock {
            val activeJob = inFlight?.takeIf { it.isActive }
            if (activeJob != null && trigger == FailoverTrigger.REACHABILITY_FAILURE) {
                activeJob
            } else {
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
        val activeUrl = serverConfig.currentServerUrl()?.let(ServerAddress::normalize)
            ?: return FailoverOutcome.NoAlternative
        val primaryUrl = serverConfig.currentPrimaryServerUrl()?.let(ServerAddress::normalize)
        val fallbackUrl = serverConfig.currentFallbackServerUrl()?.let(ServerAddress::normalize)
        val savedEndpoints = serverConfig.currentSavedEndpoints()

        if (trigger == FailoverTrigger.REACHABILITY_FAILURE &&
            failedBaseUrl != null &&
            !ServerRequestBinding(activeUrl).matches(failedBaseUrl)
        ) {
            return FailoverOutcome.AlreadyOptimal
        }

        val transport = transportProbe.currentTransport()
        val plan = ServerEndpointSelector.buildPlan(
            activeUrl = activeUrl,
            primaryUrl = primaryUrl,
            fallbackUrl = fallbackUrl,
            savedEndpoints = savedEndpoints,
            transport = transport,
            trigger = trigger,
        )
        if (plan.isEmpty) {
            return if (savedEndpoints.size <= 1 && (primaryUrl == null || fallbackUrl == null || primaryUrl == fallbackUrl)) {
                if (transport == NetworkTransportKind.CELLULAR_ONLY) FailoverOutcome.NoAlternative
                else FailoverOutcome.AlreadyOptimal
            } else {
                FailoverOutcome.AlreadyOptimal
            }
        }

        if (trigger == FailoverTrigger.REACHABILITY_FAILURE && isInFailureCooldown(activeUrl)) {
            return FailoverOutcome.Throttled
        }

        // 未绑定实例身份时先且仅先向当前活跃地址匿名锁定；失败立即中止，绝不盲切或发 UDP
        val expectedInstanceId = serverConfig.currentBoundInstanceId()?.takeIf { it.isNotBlank() }
            ?: ensureInstanceBound()
            ?: return FailoverOutcome.UnboundInstance

        val probed = ConcurrentHashMap.newKeySet<String>().apply { add(activeUrl) }
        val sawInstanceMismatch = AtomicBoolean(false)
        val effectivePool = ServerEndpointSelector.buildEffectivePool(primaryUrl, fallbackUrl, savedEndpoints)

        suspend fun probeCandidate(targetUrl: String, learnedLan: Boolean): CandidateProbeResult? {
            if (!probed.add(targetUrl)) return null
            val instanceResult = identityProbe.fetchInstance(targetUrl)
            if (instanceResult !is InstanceProbeResult.Ok) {
                return null
            }
            if (instanceResult.identity.instanceId != expectedInstanceId) {
                sawInstanceMismatch.set(true)
                return null // 零发送 Bearer Token
            }
            return when (identityProbe.verifyToken(targetUrl, tokenSnapshot)) {
                TokenVerifyResult.Valid -> CandidateProbeResult.Verified(targetUrl, learnedLan)
                TokenVerifyResult.Unauthorized -> CandidateProbeResult.TokenRejected
                TokenVerifyResult.Unavailable -> null
            }
        }

        suspend fun probeConcurrently(candidates: List<String>, learnedLan: Boolean): CandidateProbeResult? {
            val distinct = candidates.distinct()
            if (distinct.isEmpty()) return null
            if (distinct.size == 1) return probeCandidate(distinct[0], learnedLan)
            return coroutineScope {
                val winner = CompletableDeferred<CandidateProbeResult?>()
                val remaining = AtomicInteger(distinct.size)
                val jobs = distinct.map { url ->
                    launch {
                        try {
                            val outcome = probeCandidate(url, learnedLan)
                            if (outcome != null) {
                                winner.complete(outcome)
                            }
                        } finally {
                            if (remaining.decrementAndGet() == 0) {
                                winner.complete(null)
                            }
                        }
                    }
                }
                val result = winner.await()
                jobs.forEach { it.cancel() }
                result
            }
        }

        suspend fun probeLanPhases(): CandidateProbeResult? {
            // ① 已存局域网端点
            for (url in plan.savedLanCandidates) {
                probeCandidate(url, learnedLan = false)?.let { return it }
            }
            // ② 同局域网主机确定性短备选端口（8420/18420/28420/38420）：并发探测消除 3×4s 串行卡死
            probeConcurrently(plan.sameHostPortCandidates, learnedLan = true)?.let { return it }
            // ③ Wi-Fi / 以太网下 UDP 18421 局域网广播发现（仍强制先匿名验 instanceId）
            if (plan.allowUdpDiscovery) {
                val hints = effectivePool
                    .filter { it.kind.isLanLike() || ServerAddress.isPrivateLanAddress(it.url) }
                    .map { it.url }
                val discovered = try {
                    lanDiscoverer.discover(hints)
                } catch (cancelled: CancellationException) {
                    throw cancelled
                } catch (_: IOException) {
                    emptyList()
                } catch (_: SecurityException) {
                    emptyList()
                }
                for (raw in discovered) {
                    val normalized = ServerAddress.normalize(raw) ?: continue
                    if (!ServerAddress.isPrivateLanAddress(normalized)) continue
                    probeCandidate(normalized, learnedLan = true)?.let { return it }
                }
            }
            return null
        }

        val hasLanWork = plan.savedLanCandidates.isNotEmpty() ||
            plan.sameHostPortCandidates.isNotEmpty() ||
            plan.allowUdpDiscovery

        val winningProbe: CandidateProbeResult? = if (plan.remoteCandidates.isEmpty()) {
            probeLanPhases()
        } else if (!hasLanWork) {
            var remoteResult: CandidateProbeResult? = null
            for (url in plan.remoteCandidates) {
                remoteResult = probeCandidate(url, learnedLan = false)
                if (remoteResult != null) break
            }
            remoteResult
        } else {
            // LAN 与远程分阶段竞速：并发分支内只做纯只读探活，选出唯一胜者后再单次提交切服。
            coroutineScope {
                val winner = CompletableDeferred<CandidateProbeResult?>()
                val lanFinished = CompletableDeferred<Unit>()
                val remaining = AtomicInteger(2)
                val lanJob = launch {
                    try {
                        val outcome = probeLanPhases()
                        if (outcome != null) {
                            winner.complete(outcome)
                        }
                    } finally {
                        lanFinished.complete(Unit)
                        if (remaining.decrementAndGet() == 0) {
                            winner.complete(null)
                        }
                    }
                }
                val remoteJob = launch {
                    try {
                        withTimeoutOrNull(LAN_HEAD_START_MS) { lanFinished.await() }
                        if (winner.isCompleted) return@launch
                        for (url in plan.remoteCandidates) {
                            val outcome = probeCandidate(url, learnedLan = false)
                            if (outcome != null) {
                                winner.complete(outcome)
                                break
                            }
                        }
                    } finally {
                        if (remaining.decrementAndGet() == 0) {
                            winner.complete(null)
                        }
                    }
                }
                val result = winner.await()
                lanJob.cancel()
                remoteJob.cancel()
                result
            }
        }
        return when (winningProbe) {
            is CandidateProbeResult.Verified -> commitSwitch(
                activeUrl = activeUrl,
                targetUrl = winningProbe.targetUrl,
                tokenSnapshot = tokenSnapshot,
                expectedInstanceId = expectedInstanceId,
                effectivePool = effectivePool,
                learnedLan = winningProbe.learnedLan,
            )
            CandidateProbeResult.TokenRejected -> {
                recordFailure(activeUrl)
                FailoverOutcome.TokenRejected
            }
            null -> {
                recordFailure(activeUrl)
                if (sawInstanceMismatch.get()) FailoverOutcome.InstanceMismatch else FailoverOutcome.TargetUnreachable
            }
        }
    }

    private sealed interface CandidateProbeResult {
        data class Verified(val targetUrl: String, val learnedLan: Boolean) : CandidateProbeResult
        data object TokenRejected : CandidateProbeResult
    }

    private suspend fun commitSwitch(
        activeUrl: String,
        targetUrl: String,
        tokenSnapshot: String,
        expectedInstanceId: String,
        effectivePool: List<SavedEndpoint>,
        learnedLan: Boolean,
    ): FailoverOutcome = mutex.withLock {
        val sessionIntact = serverConfig.currentToken() == tokenSnapshot &&
            serverConfig.currentBoundInstanceId() == expectedInstanceId &&
            serverConfig.currentServerUrl()?.let(ServerAddress::normalize) == activeUrl
        if (!sessionIntact) {
            return@withLock FailoverOutcome.SessionChanged
        }
        serverConfig.switchActiveServerUrl(targetUrl)
        val verifiedAt = wallClockMs().coerceAtLeast(0L)
        val existing = effectivePool.firstOrNull { it.url == targetUrl }
        if (existing != null) {
            serverConfig.upsertSavedEndpoint(existing.copy(lastVerifiedAtMs = verifiedAt))
        } else if (learnedLan) {
            val sameHostOld = effectivePool
                .firstOrNull { (it.kind.isLanLike() || ServerAddress.isPrivateLanAddress(it.url)) && ServerAddress.isSameHost(it.url, targetUrl) }
            val label = sameHostOld?.label ?: SavedEndpoint.defaultLabelFor(EndpointKind.LAN)
            serverConfig.upsertSavedEndpoint(
                endpoint = SavedEndpoint(
                    url = targetUrl,
                    kind = EndpointKind.LAN,
                    label = label,
                    lastVerifiedAtMs = verifiedAt,
                ),
                replaceUrl = sameHostOld?.url,
            )
        }
        lastFailedActiveUrl = null
        lastFailedAtMs = NOT_RECORDED_SENTINEL
        FailoverOutcome.Switched(fromUrl = activeUrl, toUrl = targetUrl)
    }

    private suspend fun isInFailureCooldown(activeUrl: String): Boolean = mutex.withLock {
        if (lastFailedAtMs == NOT_RECORDED_SENTINEL) return@withLock false
        lastFailedActiveUrl == activeUrl && (clockMs() - lastFailedAtMs) < failureCooldownMs
    }

    private suspend fun recordFailure(activeUrl: String) = mutex.withLock {
        lastFailedActiveUrl = activeUrl
        lastFailedAtMs = clockMs()
    }

    companion object {
        const val DEFAULT_NETWORK_DEBOUNCE_MS = 300L
        const val DEFAULT_FAILURE_COOLDOWN_MS = 10_000L
        /** LAN 优先窗口（毫秒）：超时未出结果则并行拉起 Tailscale/穿透端点竞速，防止黑洞 IP 串行卡顿。 */
        const val LAN_HEAD_START_MS = 700L
        private const val NOT_RECORDED_SENTINEL = Long.MIN_VALUE
    }
}
