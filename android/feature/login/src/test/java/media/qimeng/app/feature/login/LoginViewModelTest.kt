package media.qimeng.app.feature.login

import kotlinx.coroutines.CompletableDeferred
import kotlinx.coroutines.awaitCancellation
import media.qimeng.app.core.data.repository.AuthRepository
import media.qimeng.app.core.data.repository.LanServerDiscovery
import media.qimeng.app.core.data.repository.LoginError
import media.qimeng.app.core.data.repository.LoginResult
import media.qimeng.app.core.testing.FakeAuthRepository
import media.qimeng.app.core.testing.MainDispatcherRule
import org.junit.Assert.assertEquals
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Rule
import org.junit.Test

/**
 * 登录页 ViewModel 状态机单测：纯客户端局域网发现、历史地址回填、手改地址与提交防重。
 */
class LoginViewModelTest {

    @get:Rule
    val mainDispatcherRule = MainDispatcherRule()

    private fun newViewModel(
        repository: AuthRepository,
        discovery: LanServerDiscovery = LanServerDiscovery { emptyList() },
    ) = LoginViewModel(repository, discovery)

    private fun driveIdle() = mainDispatcherRule.testDispatcher.scheduler.advanceUntilIdle()

    @Test
    fun `single discovered server replaces stale address without logging in`() {
        val repository = FakeAuthRepository(initialServerUrl = "http://192.0.2.1:8420")
        val vm = newViewModel(repository, LanServerDiscovery { listOf("http://192.0.2.2:8420") })
        driveIdle()
        vm.discoverServers()
        driveIdle()
        assertEquals("http://192.0.2.2:8420", vm.uiState.value.serverUrl)
        assertTrue(repository.loginCalls.isEmpty())
    }

    @Test
    fun `manual address is not overwritten by delayed discovery`() {
        val gate = CompletableDeferred<List<String>>()
        val vm = newViewModel(
            FakeAuthRepository(initialServerUrl = "http://192.0.2.1:8420"),
            LanServerDiscovery { gate.await() },
        )
        driveIdle()
        vm.discoverServers()
        driveIdle()
        vm.onServerUrlChange("http://192.0.2.3:8420")
        gate.complete(listOf("http://192.0.2.2:8420"))
        driveIdle()
        assertEquals("http://192.0.2.3:8420", vm.uiState.value.serverUrl)
    }

    @Test
    fun `stopDiscovery cancels in flight scan`() {
        var cancelled = false
        val vm = newViewModel(
            FakeAuthRepository(initialServerUrl = "http://192.0.2.1:8420"),
            LanServerDiscovery { try { awaitCancellation() } finally { cancelled = true } },
        )
        driveIdle()
        vm.discoverServers()
        driveIdle()
        vm.stopDiscovery()
        driveIdle()
        assertTrue(cancelled)
        assertTrue(!vm.uiState.value.isDiscovering)
    }

    @Test
    fun `multiple discoveries require choice and preserve password without submitting`() {
        val repository = FakeAuthRepository(initialServerUrl = "http://192.0.2.1:8420")
        val vm = newViewModel(repository, LanServerDiscovery { listOf("http://192.0.2.2:8420", "http://192.0.2.3:8420") })
        driveIdle()
        vm.onPasswordChange("synthetic password")
        vm.discoverServers()
        driveIdle()
        assertEquals("http://192.0.2.1:8420", vm.uiState.value.serverUrl)
        vm.selectDiscoveredServer("http://192.0.2.3:8420")
        assertEquals("http://192.0.2.3:8420", vm.uiState.value.serverUrl)
        assertEquals("synthetic password", vm.uiState.value.password)
        assertTrue(repository.loginCalls.isEmpty())
    }

    @Test
    fun `换址预置的新地址优先于历史记忆展示`() {
        val repository = FakeAuthRepository(
            initialServerUrl = "http://192.0.2.50:8420",
            initialRememberedNasUrl = "http://192.0.2.8:8420",
        )
        val viewModel = newViewModel(repository)
        driveIdle()
        assertEquals("http://192.0.2.50:8420", viewModel.uiState.value.serverUrl)
    }

    @Test
    fun `当前地址为空时回退历史记忆地址`() {
        val repository = FakeAuthRepository(
            initialServerUrl = "",
            initialRememberedNasUrl = "http://192.0.2.8:8420",
        )
        val viewModel = newViewModel(repository)
        driveIdle()
        assertEquals("http://192.0.2.8:8420", viewModel.uiState.value.serverUrl)
    }

    @Test
    fun `地址为空时提交报地址错误且不发仓库调用`() {
        val repository = FakeAuthRepository()
        val viewModel = newViewModel(repository)
        driveIdle()
        viewModel.submit()
        driveIdle()
        assertEquals(LoginError.InvalidAddress, viewModel.uiState.value.error)
        assertTrue(repository.loginCalls.isEmpty())
    }

    @Test
    fun `修改地址可清除旧错误并按新值提交`() {
        val repository = FakeAuthRepository()
        val viewModel = newViewModel(repository)
        driveIdle()
        viewModel.submit()
        driveIdle()
        assertEquals(LoginError.InvalidAddress, viewModel.uiState.value.error)

        viewModel.onServerUrlChange("http://192.0.2.50:8420")
        assertNull(viewModel.uiState.value.error)
        viewModel.submit()
        driveIdle()
        assertEquals("http://192.0.2.50:8420", repository.loginCalls.single().rawAddress)
    }

    @Test
    fun `提交成功后清除提交中状态`() {
        val repository = FakeAuthRepository(initialRememberedNasUrl = "http://192.0.2.8:8420")
        val viewModel = newViewModel(repository)
        driveIdle()
        viewModel.onPasswordChange("secret")
        viewModel.submit()
        driveIdle()
        assertEquals(LoginResult.Success, repository.nextLoginResult)
        assertNull(viewModel.uiState.value.error)
        assertEquals("secret", repository.loginCalls.single().password)
    }

    @Test
    fun `提交失败映射错误分类`() {
        val repository = FakeAuthRepository(initialRememberedNasUrl = "http://192.0.2.8:8420")
        repository.nextLoginResult = LoginResult.Failure(LoginError.ServerUnreachable)
        val viewModel = newViewModel(repository)
        driveIdle()
        viewModel.submit()
        driveIdle()
        assertEquals(LoginError.ServerUnreachable, viewModel.uiState.value.error)
    }

    @Test
    fun `提交中防重复提交`() {
        val repository = FakeAuthRepository(initialRememberedNasUrl = "http://192.0.2.8:8420")
        val gate = CompletableDeferred<Unit>()
        repository.loginGate = gate
        val viewModel = newViewModel(repository)
        driveIdle()
        viewModel.submit()
        viewModel.submit()
        gate.complete(Unit)
        driveIdle()
        assertEquals(1, repository.loginCalls.size)
    }
}
