package media.qimeng.app.feature.settings

import androidx.lifecycle.ViewModel
import androidx.lifecycle.viewModelScope
import dagger.hilt.android.lifecycle.HiltViewModel
import javax.inject.Inject
import kotlinx.coroutines.channels.Channel
import kotlinx.coroutines.flow.Flow
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.flow.asStateFlow
import kotlinx.coroutines.flow.first
import kotlinx.coroutines.flow.receiveAsFlow
import kotlinx.coroutines.flow.update
import kotlinx.coroutines.launch
import media.qimeng.app.core.data.repository.AuthRepository
import media.qimeng.app.core.network.ServerAddress

/** 服务器设置页 UI 状态：当前连接地址展示 + 更换服务器地址并重登。 */
data class ServerSettingsUiState(
    /** 当前生效地址（collect 自 AuthRepository，仅展示；编辑值见 [urlInput]） */
    val currentUrl: String = "",
    /** 「服务器地址」卡输入框：进页用当前地址回填一次，此后用户输入不被仓库流覆盖 */
    val urlInput: String = "",
    /** 换址/登出提交进行中（防重入） */
    val isSaving: Boolean = false,
    /** 服务器地址输入规范化失败（UI 显格式错误文案） */
    val urlInvalid: Boolean = false,
)

/** 一次性事件：登出完成（壳层登录态流随即切登录页；本事件是切页前的兜底退栈信号） */
sealed interface ServerSettingsEvent {
    data object LoggedOut : ServerSettingsEvent
}

/**
 * 服务器设置页 ViewModel：负责地址展示/更换并重新登录，以及回到登录页重新寻找局域网影库。
 * 地址规范化走 :core:network [ServerAddress.normalize]，会话切出走 [AuthRepository]。
 */
@HiltViewModel
class ServerSettingsViewModel @Inject constructor(
    private val authRepository: AuthRepository,
) : ViewModel() {

    private val _uiState = MutableStateFlow(ServerSettingsUiState())
    val uiState: StateFlow<ServerSettingsUiState> = _uiState.asStateFlow()

    private val _events = Channel<ServerSettingsEvent>(Channel.BUFFERED)
    val events: Flow<ServerSettingsEvent> = _events.receiveAsFlow()

    /** 输入框只回填一次（首个非空地址）；置位后仓库流再变只刷展示位，不动用户输入 */
    private var inputSeeded = false

    init {
        viewModelScope.launch {
            authRepository.serverUrl.collect { url ->
                if (!inputSeeded && url.isNotEmpty()) {
                    inputSeeded = true
                    _uiState.update { it.copy(currentUrl = url, urlInput = url) }
                } else {
                    _uiState.update { it.copy(currentUrl = url) }
                }
            }
        }
    }

    fun onUrlChange(value: String) {
        _uiState.update { it.copy(urlInput = value, urlInvalid = false) }
    }

    /** 保存并重新登录：规范化新地址 → 登出并预置为下次登录带出值 */
    fun saveAndRelogin() {
        if (_uiState.value.isSaving) return
        val normalized = ServerAddress.normalize(_uiState.value.urlInput)
        if (normalized == null) {
            _uiState.update { it.copy(urlInvalid = true) }
            return
        }
        _uiState.update { it.copy(isSaving = true) }
        viewModelScope.launch {
            authRepository.logoutWithStagedUrl(normalized)
            _events.send(ServerSettingsEvent.LoggedOut)
        }
    }

    /** 已登录端回到登录页重新寻找局域网影库，无需先知道新 IP。 */
    fun switchToNasDiscovery() {
        if (_uiState.value.isSaving) return
        _uiState.update { it.copy(isSaving = true) }
        viewModelScope.launch {
            authRepository.logoutWithStagedUrl(authRepository.rememberedNasUrl.first())
            _events.send(ServerSettingsEvent.LoggedOut)
        }
    }
}
