package media.qimeng.app.feature.settings

import kotlinx.coroutines.flow.first
import kotlinx.coroutines.flow.take
import kotlinx.coroutines.flow.toList
import kotlinx.coroutines.launch
import kotlinx.coroutines.test.advanceUntilIdle
import kotlinx.coroutines.test.runTest
import media.qimeng.app.core.data.repository.FallbackAddressSaveResult
import media.qimeng.app.core.network.EndpointKind
import media.qimeng.app.core.network.ServerAddress
import media.qimeng.app.core.testing.FakeAuthRepository
import media.qimeng.app.core.testing.MainDispatcherRule
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Rule
import org.junit.Test

/** 服务器设置页 ViewModel 单测：多端点池增删切与一键 UDP 发现 + 换服重登。 */
class ServerSettingsViewModelTest {

    @get:Rule
    val mainDispatcherRule = MainDispatcherRule()

    private val initialUrl = ServerAddress.EMULATOR_LOOPBACK

    private fun viewModel(
        auth: FakeAuthRepository = FakeAuthRepository(initialServerUrl = initialUrl, initialLoggedIn = true),
    ): ServerSettingsViewModel = ServerSettingsViewModel(authRepository = auth)

    @Test
    fun `NAS discovery shortcut works without a remembered address`() = runTest(mainDispatcherRule.testDispatcher) {
        val auth = FakeAuthRepository(initialServerUrl = initialUrl, initialLoggedIn = true)
        val vm = viewModel(auth)
        launch { vm.events.take(1).toList() }
        advanceUntilIdle()
        vm.switchToNasDiscovery()
        advanceUntilIdle()
        assertFalse(auth.isLoggedIn.first())
        assertEquals("", auth.serverUrl.first())
        assertEquals(1, auth.logoutCount)
    }

    @Test
    fun `进页展示当前地址并回填输入框`() = runTest(mainDispatcherRule.testDispatcher) {
        val vm = viewModel()
        advanceUntilIdle()
        assertEquals(initialUrl, vm.uiState.value.currentUrl)
        assertEquals(initialUrl, vm.uiState.value.urlInput)
        assertFalse(vm.uiState.value.isSaving)
    }

    @Test
    fun `保存换址登出并预置规范化新地址且发登出事件`() = runTest(mainDispatcherRule.testDispatcher) {
        val auth = FakeAuthRepository(initialServerUrl = initialUrl, initialLoggedIn = true)
        val vm = viewModel(auth)
        val received = mutableListOf<ServerSettingsEvent>()
        launch { vm.events.take(1).toList(received) }
        advanceUntilIdle()
        vm.onUrlChange("192.0.2.50")
        vm.saveAndRelogin()
        advanceUntilIdle()
        assertEquals(1, auth.logoutCount)
        assertFalse(auth.isLoggedIn.first())
        assertEquals("http://192.0.2.50", auth.serverUrl.first())
        assertEquals(listOf(ServerSettingsEvent.LoggedOut), received)
        assertTrue(vm.uiState.value.isSaving)
    }

    @Test
    fun `保存非法地址置错误态且不发仓库调用`() = runTest(mainDispatcherRule.testDispatcher) {
        val auth = FakeAuthRepository(initialServerUrl = initialUrl, initialLoggedIn = true)
        val vm = viewModel(auth)
        advanceUntilIdle()
        vm.onUrlChange("http://")
        vm.saveAndRelogin()
        advanceUntilIdle()
        assertEquals(0, auth.logoutCount)
        assertTrue(vm.uiState.value.urlInvalid)
        assertEquals(initialUrl, auth.serverUrl.first())
        assertTrue(auth.isLoggedIn.first())
    }

    @Test
    fun `多端点管理_格式错拦截_跨实例拒绝_添加切换删除与一键发现`() = runTest(mainDispatcherRule.testDispatcher) {
        val auth = FakeAuthRepository(
            initialServerUrl = initialUrl,
            initialLoggedIn = true,
            initialPrimaryServerUrl = initialUrl,
        )
        val vm = viewModel(auth)
        advanceUntilIdle()

        // 1. 非法地址本地拦截
        vm.onNewEndpointUrlChange("ftp://bad")
        vm.addEndpoint()
        advanceUntilIdle()
        assertEquals(FallbackSaveFeedback.InvalidAddress, vm.uiState.value.endpointFeedback)
        assertTrue(auth.addEndpointCalls.isEmpty())

        // 2. 实例不匹配拒绝保存
        auth.nextFallbackSaveResult = FallbackAddressSaveResult.InstanceMismatch
        vm.onNewEndpointUrlChange("https://stranger.example.com")
        vm.addEndpoint()
        advanceUntilIdle()
        assertEquals(FallbackSaveFeedback.InstanceMismatch, vm.uiState.value.endpointFeedback)

        // 3. 核验通过新增穿透域名端点
        auth.nextFallbackSaveResult = FallbackAddressSaveResult.Saved
        vm.onNewEndpointUrlChange("https://nas.example.com")
        vm.onNewEndpointLabelChange("公网穿透")
        vm.onNewEndpointKindSelect(EndpointKind.TUNNEL)
        vm.addEndpoint()
        advanceUntilIdle()
        assertEquals(FallbackSaveFeedback.Saved, vm.uiState.value.endpointFeedback)
        assertEquals("", vm.uiState.value.newEndpointUrlInput)
        assertTrue(vm.uiState.value.savedEndpoints.any { it.url == "https://nas.example.com" && it.label == "公网穿透" })

        // 4. 切换活跃端点
        vm.activateEndpoint("https://nas.example.com")
        advanceUntilIdle()
        assertEquals(FallbackSaveFeedback.Activated, vm.uiState.value.endpointFeedback)
        assertEquals("https://nas.example.com", vm.uiState.value.currentUrl)

        // 5. 移除非活跃旧端点
        vm.removeEndpoint(initialUrl)
        advanceUntilIdle()
        assertEquals(FallbackSaveFeedback.Cleared, vm.uiState.value.endpointFeedback)
        assertFalse(vm.uiState.value.savedEndpoints.any { it.url == initialUrl })

        // 6. 一键局域网发现回显数量
        auth.discoverAddedCount = 2
        vm.discoverLanEndpoints()
        advanceUntilIdle()
        assertEquals(FallbackSaveFeedback.DiscoveredAdded(2), vm.uiState.value.endpointFeedback)
    }
}
