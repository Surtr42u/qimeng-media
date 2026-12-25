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
import media.qimeng.app.core.network.EndpointKind
import media.qimeng.app.core.network.SavedEndpoint
import media.qimeng.app.core.network.ServerAddress

/** 备用/同实例端点校验与保存反馈状态。 */
sealed interface FallbackSaveFeedback {
    data object Saved : FallbackSaveFeedback
    data object Cleared : FallbackSaveFeedback
    data object Activated : FallbackSaveFeedback
    data class DiscoveredAdded(val count: Int) : FallbackSaveFeedback
    data object InvalidAddress : FallbackSaveFeedback
    data object SameAsPrimary : FallbackSaveFeedback
    data object Unreachable : FallbackSaveFeedback
    data object InstanceMismatch : FallbackSaveFeedback
    data object CurrentInstanceUnbound : FallbackSaveFeedback
}

/** 服务器设置页 UI 状态：当前活跃地址 + 同实例多端点池管理 + 换服重登。 */
data class ServerSettingsUiState(
    val currentUrl: String = "",
    val primaryUrl: String = "",
    val savedFallbackUrl: String = "",
    val savedEndpoints: List<SavedEndpoint> = emptyList(),
    val urlInput: String = "",
    val newEndpointUrlInput: String = "",
    val newEndpointLabelInput: String = "",
    /** null = 按地址自动推导类型（LAN / Tailscale / 穿透域名 / 自定义）。 */
    val newEndpointKind: EndpointKind? = null,
    val isSaving: Boolean = false,
    val isSavingEndpoint: Boolean = false,
    val isDiscoveringLan: Boolean = false,
    val urlInvalid: Boolean = false,
    val endpointFeedback: FallbackSaveFeedback? = null,
) {
    val isUsingFallback: Boolean
        get() = savedFallbackUrl.isNotEmpty() && currentUrl == savedFallbackUrl && primaryUrl != savedFallbackUrl
}

sealed interface ServerSettingsEvent {
    data object LoggedOut : ServerSettingsEvent
}

@HiltViewModel
class ServerSettingsViewModel @Inject constructor(
    private val authRepository: AuthRepository,
) : ViewModel() {

    private val _uiState = MutableStateFlow(ServerSettingsUiState())
    val uiState: StateFlow<ServerSettingsUiState> = _uiState.asStateFlow()

    private val _events = Channel<ServerSettingsEvent>(Channel.BUFFERED)
    val events: Flow<ServerSettingsEvent> = _events.receiveAsFlow()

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
        viewModelScope.launch {
            authRepository.primaryServerUrl.collect { primary ->
                _uiState.update { it.copy(primaryUrl = primary) }
            }
        }
        viewModelScope.launch {
            authRepository.fallbackServerUrl.collect { fallback ->
                _uiState.update { it.copy(savedFallbackUrl = fallback) }
            }
        }
        viewModelScope.launch {
            authRepository.savedEndpoints.collect { endpoints ->
                _uiState.update { it.copy(savedEndpoints = endpoints) }
            }
        }
    }

    fun onUrlChange(value: String) {
        _uiState.update { it.copy(urlInput = value, urlInvalid = false) }
    }

    fun onNewEndpointUrlChange(value: String) {
        _uiState.update { it.copy(newEndpointUrlInput = value, endpointFeedback = null) }
    }

    fun onNewEndpointLabelChange(value: String) {
        _uiState.update { it.copy(newEndpointLabelInput = value, endpointFeedback = null) }
    }

    fun onNewEndpointKindSelect(kind: EndpointKind?) {
        _uiState.update { it.copy(newEndpointKind = kind, endpointFeedback = null) }
    }

    /** 校验并添加一个同实例连接端点（强制匿名 `/api/v1/instance` 核验，零发 Token）。 */
    fun addEndpoint() {
        val state = _uiState.value
        if (state.isSaving || state.isSavingEndpoint || state.isDiscoveringLan) return
        val normalized = ServerAddress.normalize(state.newEndpointUrlInput)
        if (normalized == null) {
            _uiState.update { it.copy(endpointFeedback = FallbackSaveFeedback.InvalidAddress) }
            return
        }
        _uiState.update { it.copy(isSavingEndpoint = true, endpointFeedback = null) }
        viewModelScope.launch {
            val result = authRepository.addSavedEndpoint(
                rawAddress = normalized,
                kind = state.newEndpointKind,
                label = state.newEndpointLabelInput.trim().ifEmpty { null },
            )
            val feedback = result.toFeedback(successValue = FallbackSaveFeedback.Saved)
            _uiState.update {
                it.copy(
                    isSavingEndpoint = false,
                    newEndpointUrlInput = if (result == FallbackAddressSaveResult.Saved) "" else it.newEndpointUrlInput,
                    newEndpointLabelInput = if (result == FallbackAddressSaveResult.Saved) "" else it.newEndpointLabelInput,
                    newEndpointKind = if (result == FallbackAddressSaveResult.Saved) null else it.newEndpointKind,
                    endpointFeedback = feedback,
                )
            }
        }
    }

    fun activateEndpoint(url: String) {
        val state = _uiState.value
        if (state.isSaving || state.isSavingEndpoint || state.isDiscoveringLan || url == state.currentUrl) return
        _uiState.update { it.copy(isSavingEndpoint = true, endpointFeedback = null) }
        viewModelScope.launch {
            val result = authRepository.activateSavedEndpoint(url)
            _uiState.update {
                it.copy(
                    isSavingEndpoint = false,
                    endpointFeedback = result.toFeedback(successValue = FallbackSaveFeedback.Activated),
                )
            }
        }
    }

    fun removeEndpoint(url: String) {
        val state = _uiState.value
        if (state.isSaving || state.isSavingEndpoint || state.isDiscoveringLan || url == state.currentUrl) return
        viewModelScope.launch {
            authRepository.removeSavedEndpoint(url)
            _uiState.update { it.copy(endpointFeedback = FallbackSaveFeedback.Cleared) }
        }
    }

    /** 一键局域网 UDP 发现：仅补入匿名 instanceId 与当前实例一致的候选端点。 */
    fun discoverLanEndpoints() {
        val state = _uiState.value
        if (state.isSaving || state.isSavingEndpoint || state.isDiscoveringLan) return
        _uiState.update { it.copy(isDiscoveringLan = true, endpointFeedback = null) }
        viewModelScope.launch {
            val added = authRepository.discoverAndAddLanEndpoints()
            _uiState.update {
                it.copy(
                    isDiscoveringLan = false,
                    endpointFeedback = FallbackSaveFeedback.DiscoveredAdded(added),
                )
            }
        }
    }

    fun saveAndRelogin() {
        if (_uiState.value.isSaving || _uiState.value.isSavingEndpoint) return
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

    fun switchToNasDiscovery() {
        if (_uiState.value.isSaving || _uiState.value.isSavingEndpoint) return
        _uiState.update { it.copy(isSaving = true) }
        viewModelScope.launch {
            authRepository.logoutWithStagedUrl(authRepository.rememberedNasUrl.first())
            _events.send(ServerSettingsEvent.LoggedOut)
        }
    }

    private fun FallbackAddressSaveResult.toFeedback(successValue: FallbackSaveFeedback): FallbackSaveFeedback =
        when (this) {
            FallbackAddressSaveResult.Saved -> successValue
            FallbackAddressSaveResult.InvalidAddress -> FallbackSaveFeedback.InvalidAddress
            FallbackAddressSaveResult.SameAsPrimary -> FallbackSaveFeedback.SameAsPrimary
            FallbackAddressSaveResult.Unreachable -> FallbackSaveFeedback.Unreachable
            FallbackAddressSaveResult.InstanceMismatch -> FallbackSaveFeedback.InstanceMismatch
            FallbackAddressSaveResult.CurrentInstanceUnbound -> FallbackSaveFeedback.CurrentInstanceUnbound
        }
}
