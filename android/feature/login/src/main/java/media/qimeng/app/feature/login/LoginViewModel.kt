package media.qimeng.app.feature.login

import androidx.lifecycle.ViewModel
import androidx.lifecycle.viewModelScope
import dagger.hilt.android.lifecycle.HiltViewModel
import java.io.IOException
import javax.inject.Inject
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.Job
import kotlinx.coroutines.currentCoroutineContext
import kotlinx.coroutines.ensureActive
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.flow.asStateFlow
import kotlinx.coroutines.flow.first
import kotlinx.coroutines.flow.update
import kotlinx.coroutines.launch
import media.qimeng.app.core.data.repository.AuthRepository
import media.qimeng.app.core.data.repository.LanServerDiscovery
import media.qimeng.app.core.data.repository.LoginError
import media.qimeng.app.core.data.repository.LoginResult

/**
 * 登录页 UI 状态：纯客户端连接 PC / NAS 服务端（局域网发现 + 历史地址记忆 + 手填地址）。
 * 错误只存 [LoginError] 分类、不存文案——中文文案在 UI 层经资源表映射。
 */
data class LoginUiState(
    /** 当前选中或手填的服务器地址 */
    val serverUrl: String = "",
    val password: String = "",
    val isSubmitting: Boolean = false,
    val error: LoginError? = null,
    val rememberedServers: List<String> = emptyList(),
    val discoveredServers: List<String> = emptyList(),
    val isDiscovering: Boolean = false,
    val discoveryFinished: Boolean = false,
    val discoveryFailed: Boolean = false,
)

/**
 * 登录页 ViewModel：负责局域网发现、历史地址回填与登录提交编排（业务校验与持久化在 [AuthRepository]）。
 * 登录成功不需要显式导航——token 持久化后壳层的登录态流自动进入主壳。
 */
@HiltViewModel
class LoginViewModel @Inject constructor(
    private val authRepository: AuthRepository,
    private val discovery: LanServerDiscovery,
) : ViewModel() {

    private val _uiState = MutableStateFlow(LoginUiState())
    val uiState: StateFlow<LoginUiState> = _uiState.asStateFlow()

    private var discoveryJob: Job? = null
    private var addressEdited = false

    init {
        viewModelScope.launch {
            val current = authRepository.serverUrl.first()
            val rememberedNas = authRepository.rememberedNasUrl.first()
            val rememberedServers = authRepository.rememberedNasUrls.first()
            val initialUrl = current.ifEmpty { rememberedNas }
            _uiState.update {
                it.copy(
                    serverUrl = initialUrl,
                    rememberedServers = rememberedServers,
                )
            }
        }
    }

    fun onServerUrlChange(value: String) {
        addressEdited = true
        _uiState.update { it.copy(serverUrl = value, error = null) }
    }

    fun selectDiscoveredServer(address: String) {
        if (_uiState.value.isSubmitting || address !in (_uiState.value.discoveredServers + _uiState.value.rememberedServers)) return
        addressEdited = true
        _uiState.update { it.copy(serverUrl = address, error = null) }
    }

    /** 由页面权限门调用，单轮有界；不自动发送密码或切换已登录端。 */
    fun discoverServers() {
        if (_uiState.value.isSubmitting || discoveryJob?.isActive == true) return
        _uiState.update {
            it.copy(
                isDiscovering = true,
                discoveryFinished = false,
                discoveryFailed = false,
                discoveredServers = emptyList(),
            )
        }
        discoveryJob = viewModelScope.launch {
            try {
                val servers = discovery.discover(_uiState.value.rememberedServers)
                currentCoroutineContext().ensureActive()
                _uiState.update {
                    it.copy(
                        discoveredServers = servers,
                        isDiscovering = false,
                        discoveryFinished = true,
                        serverUrl = if (!addressEdited && servers.size == 1) servers.single() else it.serverUrl,
                    )
                }
            } catch (cancelled: CancellationException) {
                throw cancelled
            } catch (_: IOException) {
                _uiState.update { it.copy(isDiscovering = false, discoveryFinished = true, discoveryFailed = true) }
            } catch (_: SecurityException) {
                _uiState.update { it.copy(isDiscovering = false, discoveryFinished = true, discoveryFailed = true) }
            }
        }
    }

    fun stopDiscovery() {
        discoveryJob?.cancel()
        discoveryJob = null
        _uiState.update { it.copy(isDiscovering = false) }
    }

    fun onPasswordChange(value: String) {
        _uiState.update { it.copy(password = value, error = null) }
    }

    /** 提交登录：取当前地址透传。提交中禁重复触发（UI 禁用之外的状态机兜底）。 */
    fun submit() {
        val current = _uiState.value
        if (current.isSubmitting) return
        val address = current.serverUrl.trim()
        if (address.isEmpty()) {
            _uiState.update { it.copy(error = LoginError.InvalidAddress) }
            return
        }
        stopDiscovery()
        _uiState.update { it.copy(isSubmitting = true, error = null) }
        viewModelScope.launch {
            val result = authRepository.login(address, current.password)
            _uiState.update { state ->
                when (result) {
                    is LoginResult.Success -> state.copy(isSubmitting = false, error = null)
                    is LoginResult.Failure -> state.copy(isSubmitting = false, error = result.error)
                }
            }
        }
    }
}
