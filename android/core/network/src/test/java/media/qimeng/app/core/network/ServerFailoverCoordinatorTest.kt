package media.qimeng.app.core.network

import kotlinx.coroutines.CompletableDeferred
import kotlinx.coroutines.ExperimentalCoroutinesApi
import kotlinx.coroutines.async
import kotlinx.coroutines.awaitAll
import kotlinx.coroutines.flow.Flow
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.test.runTest
import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Test

/**
 * 主/备地址无感切网纯状态机与 D-07 安全红线单测（纯 JVM 可直接执行）：
 * 覆盖蜂窝直跳私网、匿名 instanceId 校验（匹配放行 / 不匹配拦截且零发送 Token）、
 * 未绑定老会话不盲切、并发单飞、失败冷却与切网重置冷却、严格白名单、迟到覆盖防护与传输分类。
 */
@OptIn(ExperimentalCoroutinesApi::class)
class ServerFailoverCoordinatorTest {

    private val lanPrimary = "http://192.168.0.10:8420"
    private val tailscaleFallback = "http://100.64.0.10:8420"
    private val instanceUuid = "instance-uuid-home-nas"
    private val otherInstanceUuid = "instance-uuid-stranger"
    private val sessionToken = "synthetic-session-token"

    private class FakeTransportProbe(
        initial: NetworkTransportKind = NetworkTransportKind.WIFI_OR_LAN,
    ) : NetworkTransportProbe {
        val state = MutableStateFlow(initial)
        override fun currentTransport(): NetworkTransportKind = state.value
        override val transportChanges: Flow<NetworkTransportKind> = state
    }

    private class RecordingIdentityProbe(
        private val onFetch: suspend (String) -> InstanceProbeResult,
        private val onVerify: suspend (String, String) -> TokenVerifyResult = { _, _ -> TokenVerifyResult.Valid },
    ) : ServerIdentityProbe {
        val fetchedUrls = mutableListOf<String>()
        val verifiedCalls = mutableListOf<Pair<String, String>>()

        override suspend fun fetchInstance(baseUrl: String): InstanceProbeResult {
            fetchedUrls += baseUrl
            return onFetch(baseUrl)
        }

        override suspend fun verifyToken(baseUrl: String, token: String): TokenVerifyResult {
            verifiedCalls += baseUrl to token
            return onVerify(baseUrl, token)
        }
    }

    @Test
    fun `蜂窝网络直跳私网主地址_零探测LAN并经两步校验切向Tailscale`() = runTest {
        val config = FakeServerConfigDataSource(
            initialServerUrl = lanPrimary,
            initialToken = sessionToken,
            initialPrimaryServerUrl = lanPrimary,
            initialFallbackServerUrl = tailscaleFallback,
            initialBoundInstanceId = instanceUuid,
        )
        val probe = RecordingIdentityProbe(
            onFetch = { url ->
                if (url == tailscaleFallback) {
                    InstanceProbeResult.Ok(InstanceIdentity(instanceUuid, "1.0.0"))
                } else {
                    error("蜂窝网络下不应探测私网主地址: $url")
                }
            },
        )
        val coordinator = ServerFailoverCoordinator(
            serverConfig = config,
            identityProbe = probe,
            transportProbe = FakeTransportProbe(NetworkTransportKind.CELLULAR_ONLY),
            appScope = backgroundScope,
            clockMs = { 1_000L },
            networkDebounceMs = 0L,
            failureCooldownMs = 10_000L,
        )

        val outcome = coordinator.evaluate(FailoverTrigger.NETWORK_CHANGED)

        assertEquals(FailoverOutcome.Switched(fromUrl = lanPrimary, toUrl = tailscaleFallback), outcome)
        assertEquals(tailscaleFallback, config.currentServerUrl())
        assertEquals("主地址必须保留以便回到局域网自动切回", lanPrimary, config.currentPrimaryServerUrl())
        assertEquals(listOf(tailscaleFallback), probe.fetchedUrls)
        assertEquals(listOf(tailscaleFallback to sessionToken), probe.verifiedCalls)
    }

    @Test
    fun `蜂窝网络下已在Tailscale时不切回私网主地址`() = runTest {
        val config = FakeServerConfigDataSource(
            initialServerUrl = tailscaleFallback,
            initialToken = sessionToken,
            initialPrimaryServerUrl = lanPrimary,
            initialFallbackServerUrl = tailscaleFallback,
            initialBoundInstanceId = instanceUuid,
        )
        val probe = RecordingIdentityProbe(onFetch = { error("不应发起任何探测") })
        val coordinator = ServerFailoverCoordinator(
            serverConfig = config,
            identityProbe = probe,
            transportProbe = FakeTransportProbe(NetworkTransportKind.CELLULAR_ONLY),
            appScope = backgroundScope,
            clockMs = { 1_000L },
            networkDebounceMs = 0L,
            failureCooldownMs = 10_000L,
        )

        assertEquals(FailoverOutcome.AlreadyOptimal, coordinator.evaluate(FailoverTrigger.REACHABILITY_FAILURE))
        assertTrue(probe.fetchedUrls.isEmpty())
        assertTrue(probe.verifiedCalls.isEmpty())
    }

    @Test
    fun `目标instanceId不匹配时立即中止且绝不发送BearerToken`() = runTest {
        val config = FakeServerConfigDataSource(
            initialServerUrl = tailscaleFallback,
            initialToken = sessionToken,
            initialPrimaryServerUrl = lanPrimary,
            initialFallbackServerUrl = tailscaleFallback,
            initialBoundInstanceId = instanceUuid,
        )
        // 模拟连到咖啡馆 Wi-Fi，同局域网 IP 上存在另一台陌生/伪造服务
        val probe = RecordingIdentityProbe(
            onFetch = { InstanceProbeResult.Ok(InstanceIdentity(otherInstanceUuid, "9.9.9")) },
            onVerify = { _, _ -> error("instanceId 不匹配时严禁向目标发送任何凭据") },
        )
        val coordinator = ServerFailoverCoordinator(
            serverConfig = config,
            identityProbe = probe,
            transportProbe = FakeTransportProbe(NetworkTransportKind.WIFI_OR_LAN),
            appScope = backgroundScope,
            clockMs = { 1_000L },
            networkDebounceMs = 0L,
            failureCooldownMs = 10_000L,
        )

        val outcome = coordinator.evaluate(FailoverTrigger.NETWORK_CHANGED)

        assertEquals(FailoverOutcome.InstanceMismatch, outcome)
        assertEquals(tailscaleFallback, config.currentServerUrl())
        assertTrue(probe.fetchedUrls.contains(lanPrimary))
        assertTrue("绝不能向 instanceId 不匹配的目标发 Token", probe.verifiedCalls.isEmpty())
    }

    @Test
    fun `老会话未绑定boundInstanceId且当前活跃端不可达时拒绝盲切且零发Token`() = runTest {
        val config = FakeServerConfigDataSource(
            initialServerUrl = lanPrimary,
            initialToken = sessionToken,
            initialPrimaryServerUrl = lanPrimary,
            initialFallbackServerUrl = tailscaleFallback,
            initialBoundInstanceId = null,
        )
        val probe = RecordingIdentityProbe(
            onFetch = { url ->
                if (url == lanPrimary) InstanceProbeResult.Unreachable
                else error("未绑定实例身份前不得探测陌生备用地址: $url")
            },
            onVerify = { _, _ -> error("未绑定实例身份时严禁发送凭据") },
        )
        val coordinator = ServerFailoverCoordinator(
            serverConfig = config,
            identityProbe = probe,
            transportProbe = FakeTransportProbe(NetworkTransportKind.CELLULAR_ONLY),
            appScope = backgroundScope,
            clockMs = { 1_000L },
            networkDebounceMs = 0L,
            failureCooldownMs = 10_000L,
        )

        val outcome = coordinator.evaluate(FailoverTrigger.NETWORK_CHANGED)

        assertEquals(FailoverOutcome.UnboundInstance, outcome)
        assertEquals(lanPrimary, config.currentServerUrl())
        assertEquals(listOf(lanPrimary), probe.fetchedUrls)
        assertTrue(probe.verifiedCalls.isEmpty())
    }

    @Test
    fun `老会话未绑定但当前活跃端可达时先锁定instanceId再校验并安全切网`() = runTest {
        val config = FakeServerConfigDataSource(
            initialServerUrl = lanPrimary,
            initialToken = sessionToken,
            initialPrimaryServerUrl = lanPrimary,
            initialFallbackServerUrl = tailscaleFallback,
            initialBoundInstanceId = null,
        )
        val probe = RecordingIdentityProbe(
            onFetch = { InstanceProbeResult.Ok(InstanceIdentity(instanceUuid, "1.0.0")) },
        )
        val coordinator = ServerFailoverCoordinator(
            serverConfig = config,
            identityProbe = probe,
            transportProbe = FakeTransportProbe(NetworkTransportKind.CELLULAR_ONLY),
            appScope = backgroundScope,
            clockMs = { 1_000L },
            networkDebounceMs = 0L,
            failureCooldownMs = 10_000L,
        )

        val outcome = coordinator.evaluate(FailoverTrigger.NETWORK_CHANGED)

        assertEquals(FailoverOutcome.Switched(fromUrl = lanPrimary, toUrl = tailscaleFallback), outcome)
        assertEquals(instanceUuid, config.currentBoundInstanceId())
        assertEquals(listOf(lanPrimary, tailscaleFallback), probe.fetchedUrls)
        assertEquals(listOf(tailscaleFallback to sessionToken), probe.verifiedCalls)
    }

    @Test
    fun `凭据探活返回401时不切换活跃地址`() = runTest {
        val config = FakeServerConfigDataSource(
            initialServerUrl = lanPrimary,
            initialToken = sessionToken,
            initialPrimaryServerUrl = lanPrimary,
            initialFallbackServerUrl = tailscaleFallback,
            initialBoundInstanceId = instanceUuid,
        )
        val probe = RecordingIdentityProbe(
            onFetch = { InstanceProbeResult.Ok(InstanceIdentity(instanceUuid, "1.0.0")) },
            onVerify = { _, _ -> TokenVerifyResult.Unauthorized },
        )
        val coordinator = ServerFailoverCoordinator(
            serverConfig = config,
            identityProbe = probe,
            transportProbe = FakeTransportProbe(NetworkTransportKind.WIFI_OR_LAN),
            appScope = backgroundScope,
            clockMs = { 1_000L },
            networkDebounceMs = 0L,
            failureCooldownMs = 10_000L,
        )

        val outcome = coordinator.evaluate(FailoverTrigger.REACHABILITY_FAILURE, failedBaseUrl = lanPrimary)

        assertEquals(FailoverOutcome.TokenRejected, outcome)
        assertEquals(lanPrimary, config.currentServerUrl())
    }

    @Test
    fun `多端点无备用地址且无可发现目标时返回TargetUnreachable或NoAlternative`() = runTest {
        val noFallbackConfig = FakeServerConfigDataSource(
            initialServerUrl = lanPrimary,
            initialToken = sessionToken,
            initialPrimaryServerUrl = lanPrimary,
            initialFallbackServerUrl = "",
            initialBoundInstanceId = instanceUuid,
        )
        val probe = RecordingIdentityProbe(onFetch = { InstanceProbeResult.Unreachable })
        val cellularCoordinator = ServerFailoverCoordinator(
            serverConfig = noFallbackConfig,
            identityProbe = probe,
            transportProbe = FakeTransportProbe(NetworkTransportKind.CELLULAR_ONLY),
            appScope = backgroundScope,
            clockMs = { 1_000L },
            networkDebounceMs = 0L,
            failureCooldownMs = 10_000L,
        )
        assertEquals(FailoverOutcome.NoAlternative, cellularCoordinator.evaluate(FailoverTrigger.REACHABILITY_FAILURE))
        assertTrue(probe.fetchedUrls.isEmpty())
    }

    @Test
    fun `WiFi故障优先按序自愈_短备选端口_UDP发现与远程兜底_且均先匿名验instanceId`() = runTest {
        // 1) 短备选端口 18420 自愈并原地更新 saved_endpoints
        val portConfig = FakeServerConfigDataSource(
            initialServerUrl = lanPrimary,
            initialToken = sessionToken,
            initialPrimaryServerUrl = lanPrimary,
            initialFallbackServerUrl = tailscaleFallback,
            initialBoundInstanceId = instanceUuid,
        ).apply {
            updateSavedEndpoints(
                listOf(
                    SavedEndpoint(lanPrimary, EndpointKind.LAN, "家主 Wi-Fi", 10L),
                    SavedEndpoint(tailscaleFallback, EndpointKind.TAILSCALE, "Tailscale", 5L),
                ),
            )
        }
        val portProbe = RecordingIdentityProbe(
            onFetch = { url ->
                if (url == "http://192.168.0.10:18420") InstanceProbeResult.Ok(InstanceIdentity(instanceUuid, "1.0.0"))
                else InstanceProbeResult.Unreachable
            },
        )
        val portCoordinator = ServerFailoverCoordinator(
            serverConfig = portConfig,
            identityProbe = portProbe,
            transportProbe = FakeTransportProbe(NetworkTransportKind.WIFI_OR_LAN),
            appScope = backgroundScope,
            clockMs = { 999L },
            networkDebounceMs = 0L,
            failureCooldownMs = 10_000L,
        )
        assertEquals(
            FailoverOutcome.Switched(lanPrimary, "http://192.168.0.10:18420"),
            portCoordinator.evaluate(FailoverTrigger.REACHABILITY_FAILURE, failedBaseUrl = lanPrimary),
        )
        assertEquals("http://192.168.0.10:18420", portConfig.currentSavedEndpoints().first().url)
        assertEquals(listOf("http://192.168.0.10:18420" to sessionToken), portProbe.verifiedCalls)

        // 2) UDP 发现返回陌生实例 + 正确实例：陌生实例零发 Token，正确实例切服并记住
        val strangerLan = "http://192.168.0.88:8420"
        val healedLan = "http://192.168.0.66:18420"
        val udpConfig = FakeServerConfigDataSource(
            initialServerUrl = lanPrimary,
            initialToken = sessionToken,
            initialPrimaryServerUrl = lanPrimary,
            initialFallbackServerUrl = tailscaleFallback,
            initialBoundInstanceId = instanceUuid,
        )
        val udpProbe = RecordingIdentityProbe(
            onFetch = { url ->
                when (url) {
                    strangerLan -> InstanceProbeResult.Ok(InstanceIdentity(otherInstanceUuid, "9.9.9"))
                    healedLan -> InstanceProbeResult.Ok(InstanceIdentity(instanceUuid, "1.0.0"))
                    else -> InstanceProbeResult.Unreachable
                }
            },
        )
        val udpCoordinator = ServerFailoverCoordinator(
            serverConfig = udpConfig,
            identityProbe = udpProbe,
            transportProbe = FakeTransportProbe(NetworkTransportKind.WIFI_OR_LAN),
            appScope = backgroundScope,
            clockMs = { 1_234L },
            networkDebounceMs = 0L,
            failureCooldownMs = 10_000L,
            lanDiscoverer = LanEndpointDiscoverer { listOf(strangerLan, healedLan) },
        )
        assertEquals(
            FailoverOutcome.Switched(lanPrimary, healedLan),
            udpCoordinator.evaluate(FailoverTrigger.REACHABILITY_FAILURE, failedBaseUrl = lanPrimary),
        )
        assertEquals("绝不向 UDP 发现的陌生实例发送 Token", listOf(healedLan to sessionToken), udpProbe.verifiedCalls)
        assertTrue(udpConfig.currentSavedEndpoints().any { it.url == healedLan })

        // 3) 蜂窝网络下绝不触发 UDP 发现且优先 Tailscale 而非公网穿透
        val tunnelUrl = "https://nas.example.com"
        var udpCalled = false
        val cellConfig = FakeServerConfigDataSource(
            initialServerUrl = lanPrimary,
            initialToken = sessionToken,
            initialPrimaryServerUrl = lanPrimary,
            initialFallbackServerUrl = tunnelUrl,
            initialBoundInstanceId = instanceUuid,
        ).apply {
            updateSavedEndpoints(
                listOf(
                    SavedEndpoint(lanPrimary, EndpointKind.LAN, "家主 Wi-Fi"),
                    SavedEndpoint(tunnelUrl, EndpointKind.TUNNEL, "穿透"),
                    SavedEndpoint(tailscaleFallback, EndpointKind.TAILSCALE, "Tailscale"),
                ),
            )
        }
        val cellProbe = RecordingIdentityProbe(
            onFetch = { InstanceProbeResult.Ok(InstanceIdentity(instanceUuid, "1.0.0")) },
        )
        val cellCoordinator = ServerFailoverCoordinator(
            serverConfig = cellConfig,
            identityProbe = cellProbe,
            transportProbe = FakeTransportProbe(NetworkTransportKind.CELLULAR_ONLY),
            appScope = backgroundScope,
            clockMs = { 2_000L },
            networkDebounceMs = 0L,
            failureCooldownMs = 10_000L,
            lanDiscoverer = LanEndpointDiscoverer {
                udpCalled = true
                emptyList()
            },
        )
        assertEquals(
            FailoverOutcome.Switched(lanPrimary, tailscaleFallback),
            cellCoordinator.evaluate(FailoverTrigger.NETWORK_CHANGED),
        )
        assertTrue("蜂窝下严禁触发 UDP 局域网发现", !udpCalled)
    }

    @Test
    fun `并发可达性故障单飞共享一次探测且失败后进入冷却并随切网重置`() = runTest {
        var nowMs = 10_000L
        val gate = CompletableDeferred<Unit>()
        var targetReachable = false
        val config = FakeServerConfigDataSource(
            initialServerUrl = lanPrimary,
            initialToken = sessionToken,
            initialPrimaryServerUrl = lanPrimary,
            initialFallbackServerUrl = tailscaleFallback,
            initialBoundInstanceId = instanceUuid,
        )
        val probe = RecordingIdentityProbe(
            onFetch = {
                gate.await()
                if (targetReachable) {
                    InstanceProbeResult.Ok(InstanceIdentity(instanceUuid, "1.0.0"))
                } else {
                    InstanceProbeResult.Unreachable
                }
            },
        )
        val transport = FakeTransportProbe(NetworkTransportKind.WIFI_OR_LAN)
        val coordinator = ServerFailoverCoordinator(
            serverConfig = config,
            identityProbe = probe,
            transportProbe = transport,
            appScope = backgroundScope,
            clockMs = { nowMs },
            networkDebounceMs = 0L,
            failureCooldownMs = 10_000L,
        )

        val jobs = List(5) {
            async { coordinator.evaluate(FailoverTrigger.REACHABILITY_FAILURE, failedBaseUrl = lanPrimary) }
        }
        gate.complete(Unit)
        val outcomes = jobs.awaitAll()

        assertTrue(outcomes.all { it == FailoverOutcome.TargetUnreachable })
        // 单飞共享同一轮评估：候选数 = 3 个短备选端口 + 1 个 Tailscale（绝不是 5× 倍）
        val probesAfterFirstWave = probe.fetchedUrls.size
        assertEquals("5 路并发故障应单飞共享为一轮探测（3 备选端口 + 1 Tailscale）", 4, probesAfterFirstWave)

        // 冷却窗内再次故障应直接节流，不再发出探测
        nowMs += 3_000L
        assertEquals(
            FailoverOutcome.Throttled,
            coordinator.evaluate(FailoverTrigger.REACHABILITY_FAILURE, failedBaseUrl = lanPrimary),
        )
        assertEquals(probesAfterFirstWave, probe.fetchedUrls.size)

        // 真实网络变化（如切到 5G）立即解除冷却并成功切向 Tailscale
        targetReachable = true
        transport.state.value = NetworkTransportKind.CELLULAR_ONLY
        assertEquals(
            FailoverOutcome.Switched(fromUrl = lanPrimary, toUrl = tailscaleFallback),
            coordinator.evaluate(FailoverTrigger.NETWORK_CHANGED),
        )
        assertEquals(probesAfterFirstWave + 1, probe.fetchedUrls.size)
        assertEquals(tailscaleFallback, config.currentServerUrl())
    }

    @Test
    fun `探测途中登出或手动换服时中止提交防止迟到覆盖`() = runTest {
        val config = FakeServerConfigDataSource(
            initialServerUrl = lanPrimary,
            initialToken = sessionToken,
            initialPrimaryServerUrl = lanPrimary,
            initialFallbackServerUrl = tailscaleFallback,
            initialBoundInstanceId = instanceUuid,
        )
        val probe = RecordingIdentityProbe(
            onFetch = { InstanceProbeResult.Ok(InstanceIdentity(instanceUuid, "1.0.0")) },
            onVerify = { _, _ ->
                // 模拟用户在探测进行中手动退出登录
                config.clearToken()
                TokenVerifyResult.Valid
            },
        )
        val coordinator = ServerFailoverCoordinator(
            serverConfig = config,
            identityProbe = probe,
            transportProbe = FakeTransportProbe(NetworkTransportKind.CELLULAR_ONLY),
            appScope = backgroundScope,
            clockMs = { 1_000L },
            networkDebounceMs = 0L,
            failureCooldownMs = 10_000L,
        )

        assertEquals(FailoverOutcome.SessionChanged, coordinator.evaluate(FailoverTrigger.NETWORK_CHANGED))
        assertEquals("登出后不得被迟到切网改写地址", lanPrimary, config.currentServerUrl())
    }

    @Test
    fun `回到家庭WiFi时从Tailscale自动切回主地址`() = runTest {
        val config = FakeServerConfigDataSource(
            initialServerUrl = tailscaleFallback,
            initialToken = sessionToken,
            initialPrimaryServerUrl = lanPrimary,
            initialFallbackServerUrl = tailscaleFallback,
            initialBoundInstanceId = instanceUuid,
        )
        val probe = RecordingIdentityProbe(
            onFetch = { InstanceProbeResult.Ok(InstanceIdentity(instanceUuid, "1.0.0")) },
        )
        val coordinator = ServerFailoverCoordinator(
            serverConfig = config,
            identityProbe = probe,
            transportProbe = FakeTransportProbe(NetworkTransportKind.WIFI_OR_LAN),
            appScope = backgroundScope,
            clockMs = { 1_000L },
            networkDebounceMs = 0L,
            failureCooldownMs = 10_000L,
        )

        val outcome = coordinator.evaluate(FailoverTrigger.NETWORK_CHANGED)

        assertEquals(FailoverOutcome.Switched(fromUrl = tailscaleFallback, toUrl = lanPrimary), outcome)
        assertEquals(lanPrimary, config.currentServerUrl())
    }

    @Test
    fun `网络传输分类函数覆盖WiFi_蜂窝_离线与未知传输`() {
        assertEquals(
            NetworkTransportKind.WIFI_OR_LAN,
            classifyNetworkTransport(isConnected = true, hasWifiOrEthernet = true, hasCellular = true),
        )
        assertEquals(
            NetworkTransportKind.CELLULAR_ONLY,
            classifyNetworkTransport(isConnected = true, hasWifiOrEthernet = false, hasCellular = true),
        )
        assertEquals(
            NetworkTransportKind.OFFLINE,
            classifyNetworkTransport(isConnected = false, hasWifiOrEthernet = false, hasCellular = false),
        )
        assertEquals(
            NetworkTransportKind.OTHER,
            classifyNetworkTransport(isConnected = true, hasWifiOrEthernet = false, hasCellular = false),
        )
    }
}
