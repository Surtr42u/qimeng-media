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
import media.qimeng.app.core.data.repository.FallbackAddressSaveResult
import media.qimeng.app.core.network.ServerAddress

/** 备用服务器地址校验与保存反馈状态。 */
sealed interface FallbackSaveFeedback {
    data object Saved : FallbackSaveFeedback
    data object Cleared : FallbackSaveFeedback
    data object InvalidAddress : FallbackSaveFeedback
    data object SameAsPrimary : FallbackSaveFeedback
    data object Unreachable : FallbackSaveFeedback
    data object InstanceMismatch : FallbackSaveFeedback
    data object CurrentInstanceUnbound : FallbackSaveFeedback
}

/** 服务器设置页 UI 状态：当前活跃地址 + 主/备地址配置 + 更换服务器地址并重登。 */
data class ServerSettingsUiState(
    /** 当前生效地址（collect 自 AuthRepository，仅展示；编辑值见 [urlInput]） */
    val currentUrl: String = "",
    /** 主服务器地址（通常为局域网地址） */
    val primaryUrl: String = "",
    /** 已保存的备用服务器地址（如 Tailscale / 远程隧道，空串 = 未配置） */
    val savedFallbackUrl: String = "",
    /** 「服务器地址」卡输入框：进页用主地址/当前地址回填一次，此后用户输入不被仓库流覆盖 */
    val urlInput: String = "",
    /** 「备用地址」卡输入框：进页用已保存备用地址回填一次，此后用户输入不被仓库流覆盖 */
    val fallbackUrlInput: String = "",
    /** 换址/登出提交进行中（防重入） */
    val isSaving: Boolean = false,
    /** 备用地址探测与保存进行中（防重入） */
    val isSavingFallback: Boolean = false,
    /** 服务器地址输入规范化失败（UI 显格式错误文案） */
    val urlInvalid: Boolean = false,
    /** 备用地址校验/保存反馈（错误或成功提示） */
    val fallbackFeedback: FallbackSaveFeedback? = null,
) {
    /** 当前是否正通过已保存的备用地址访问（便于 UI 直观提示切网状态）。 */
    val isUsingFallback: Boolean
        get() = savedFallbackUrl.isNotEmpty() && currentUrl == savedFallbackUrl && primaryUrl != savedFallbackUrl
}

/** 一次性事件：登出完成（壳层登录态流随即切登录页；本事件是切页前的兜底退栈信号） */
sealed interface ServerSettingsEvent {
    data object LoggedOut : ServerSettingsEvent
}

/**
 * 服务器设置页 ViewModel：负责当前地址展示、备用地址（Tailscale/远程隧道）匿名实例核验保存、
 * 更换服务器并重新登录，以及回到登录页重新寻找局域网影库。
 * 地址规范化走 :core:network [ServerAddress.normalize]，会话与实例校验走 [AuthRepository]。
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
    private var fallbackInputSeeded = false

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
        viewModelScope.launch {
            authRepository.primaryServerUrl.collect { primary ->
                _uiState.update { it.copy(primaryUrl = primary) }
            }
        }
        viewModelScope.launch {
            authRepository.fallbackServerUrl.collect { fallback ->
                if (!fallbackInputSeeded && fallback.isNotEmpty()) {
                    fallbackInputSeeded = true
                    _uiState.update { it.copy(savedFallbackUrl = fallback, fallbackUrlInput = fallback) }
                } else {
                    _uiState.update { it.copy(savedFallbackUrl = fallback) }
                }
            }
        }
    }

    fun onUrlChange(value: String) {
        _uiState.update { it.copy(urlInput = value, urlInvalid = false) }
    }

    fun onFallbackUrlChange(value: String) {
        fallbackInputSeeded = true
        _uiState.update { it.copy(fallbackUrlInput = value, fallbackFeedback = null) }
    }

    /** 校验并保存备用地址（空输入视为清除；非空走匿名 /api/v1/instance 核对同一实例）。 */
    fun saveFallbackUrl() {
        val state = _uiState.value
        if (state.isSaving || state.isSavingFallback) return
        val raw = state.fallbackUrlInput.trim()
        if (raw.isEmpty()) {
            clearFallbackUrl()
            return
        }
        val normalized = ServerAddress.normalize(raw)
        if (normalized == null) {
            _uiState.update { it.copy(fallbackFeedback = FallbackSaveFeedback.InvalidAddress) }
            return
        }
        _uiState.update { it.copy(isSavingFallback = true, fallbackFeedback = null) }
        viewModelScope.launch {
            val result = authRepository.saveFallbackServerUrl(normalized)
            val feedback = when (result) {
                FallbackAddressSaveResult.Saved -> FallbackSaveFeedback.Saved
                FallbackAddressSaveResult.InvalidAddress -> FallbackSaveFeedback.InvalidAddress
                FallbackAddressSaveResult.SameAsPrimary -> FallbackSaveFeedback.SameAsPrimary
                FallbackAddressSaveResult.Unreachable -> FallbackSaveFeedback.Unreachable
                FallbackAddressSaveResult.InstanceMismatch -> FallbackSaveFeedback.InstanceMismatch
                FallbackAddressSaveResult.CurrentInstanceUnbound -> FallbackSaveFeedback.CurrentInstanceUnbound
            }
            _uiState.update {
                it.copy(
                    isSavingFallback = false,
                    fallbackUrlInput = if (result == FallbackAddressSaveResult.Saved) normalized else it.fallbackUrlInput,
                    fallbackFeedback = feedback,
                )
            }
        }
    }

    /** 清除已保存的备用服务器地址。 */
    fun clearFallbackUrl() {
        val state = _uiState.value
        if (state.isSaving || state.isSavingFallback) return
        _uiState.update { it.copy(isSavingFallback = true, fallbackFeedback = null) }
        viewModelScope.launch {
            authRepository.saveFallbackServerUrl("")
            _uiState.update {
                it.copy(
                    isSavingFallback = false,
                    fallbackUrlInput = "",
                    fallbackFeedback = FallbackSaveFeedback.Cleared,
                )
            }
        }
    }

    /** 保存并重新登录：规范化新地址 → 登出并预置为下次登录带出值 */
    fun saveAndRelogin() {
        if (_uiState.value.isSaving || _uiState.value.isSavingFallback) return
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
        if (_uiState.value.isSaving || _uiState.value.isSavingFallback) return
        _uiState.update { it.copy(isSaving = true) }
        viewModelScope.launch {
            authRepository.logoutWithStagedUrl(authRepository.rememberedNasUrl.first())
            _events.send(ServerSettingsEvent.LoggedOut)
        }
    }
}
