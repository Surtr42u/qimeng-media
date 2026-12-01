package media.qimeng.app.feature.settings

import kotlinx.coroutines.flow.first
import kotlinx.coroutines.flow.take
import kotlinx.coroutines.flow.toList
import kotlinx.coroutines.launch
import kotlinx.coroutines.test.advanceUntilIdle
import kotlinx.coroutines.test.runTest
import media.qimeng.app.core.data.repository.FallbackAddressSaveResult
import media.qimeng.app.core.network.ServerAddress
import media.qimeng.app.core.testing.FakeAuthRepository
import media.qimeng.app.core.testing.MainDispatcherRule
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Rule
import org.junit.Test

/**
 * 服务器设置页 ViewModel 单测：地址展示与回填、保存换址=logoutWithStagedUrl、
 * 非法地址拦截与重新寻找局域网影库快捷入口。
 */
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
    fun `种子位一次性——仓库流再变只刷展示位不覆盖用户输入`() = runTest(mainDispatcherRule.testDispatcher) {
        val auth = FakeAuthRepository(initialServerUrl = initialUrl, initialLoggedIn = true)
        val vm = viewModel(auth)
        advanceUntilIdle()
        vm.onUrlChange("http://10.1.2.3:9999")
        auth.logoutWithStagedUrl("http://192.0.2.99")
        advanceUntilIdle()
        assertEquals("http://10.1.2.3:9999", vm.uiState.value.urlInput)
        assertEquals("http://192.0.2.99", vm.uiState.value.currentUrl)
    }

    @Test
    fun `备用地址校验保存_格式错拦截_跨实例报错_清除生效`() = runTest(mainDispatcherRule.testDispatcher) {
        val auth = FakeAuthRepository(
            initialServerUrl = initialUrl,
            initialLoggedIn = true,
            initialPrimaryServerUrl = initialUrl,
        )
        val vm = viewModel(auth)
        advanceUntilIdle()

        // 1. 非法地址本地拦截，不触发仓库请求
        vm.onFallbackUrlChange("ftp://bad")
        vm.saveFallbackUrl()
        advanceUntilIdle()
        assertEquals(FallbackSaveFeedback.InvalidAddress, vm.uiState.value.fallbackFeedback)
        assertTrue(auth.saveFallbackCalls.isEmpty())

        // 2. 服务端实例不匹配时回显拒绝提示且不保存
        auth.nextFallbackSaveResult = FallbackAddressSaveResult.InstanceMismatch
        vm.onFallbackUrlChange("100.64.0.99:8420")
        vm.saveFallbackUrl()
        advanceUntilIdle()
        assertEquals(listOf("http://100.64.0.99:8420"), auth.saveFallbackCalls)
        assertEquals(FallbackSaveFeedback.InstanceMismatch, vm.uiState.value.fallbackFeedback)
        assertEquals("", vm.uiState.value.savedFallbackUrl)

        // 3. 校验通过保存并规范化输入
        auth.nextFallbackSaveResult = FallbackAddressSaveResult.Saved
        vm.onFallbackUrlChange("100.64.0.10:8420")
        vm.saveFallbackUrl()
        advanceUntilIdle()
        assertEquals(FallbackSaveFeedback.Saved, vm.uiState.value.fallbackFeedback)
        assertEquals("http://100.64.0.10:8420", vm.uiState.value.savedFallbackUrl)
        assertEquals("http://100.64.0.10:8420", vm.uiState.value.fallbackUrlInput)

        // 4. 活跃地址切到备用地址时 isUsingFallback 置真
        auth.setActiveServerUrl("http://100.64.0.10:8420")
        advanceUntilIdle()
        assertTrue(vm.uiState.value.isUsingFallback)

        // 5. 清除备用地址
        vm.clearFallbackUrl()
        advanceUntilIdle()
        assertEquals(FallbackSaveFeedback.Cleared, vm.uiState.value.fallbackFeedback)
        assertEquals("", vm.uiState.value.savedFallbackUrl)
        assertEquals("", vm.uiState.value.fallbackUrlInput)
    }
}
