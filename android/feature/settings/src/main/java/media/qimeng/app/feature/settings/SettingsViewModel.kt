package media.qimeng.app.feature.settings

import androidx.lifecycle.ViewModel
import androidx.lifecycle.viewModelScope
import dagger.hilt.android.lifecycle.HiltViewModel
import javax.inject.Inject
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.SharingStarted
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.flow.asStateFlow
import kotlinx.coroutines.flow.stateIn
import kotlinx.coroutines.flow.update
import kotlinx.coroutines.launch
import media.qimeng.app.core.data.repository.AppearancePrefsRepository
import media.qimeng.app.core.data.repository.AuthRepository
import media.qimeng.app.core.data.repository.RecommendPrefsRepository
import media.qimeng.app.core.data.repository.StatsRepository
import media.qimeng.app.core.data.repository.SystemInfoRepository
import media.qimeng.app.core.model.AppearanceMode
import media.qimeng.app.core.model.RecommendMode
import media.qimeng.app.core.model.TabBarMaterial

/**
 * 我的页 UI 状态（推荐模式 v2 / 版本 / 库存数量卡）。
 */
data class MineUiState(
    val imageCount: Int? = null,
    val videoCount: Int? = null,
    /** 当前推荐模式（v2 三档语义模式；null = 尚未加载或读取失败）。 */
    val recommendMode: RecommendMode? = null,
    val prefsLoading: Boolean = false,
    val prefsLoadFailed: Boolean = false,
    val prefsSheetOpen: Boolean = false,
    val prefsApplying: Boolean = false,
    val serverVersion: String? = null,
    val writeError: String? = null,
)

/**
 * 我的页 ViewModel：页首库存数量卡、动态自适应推荐 3 模式偏好、外观设置、服务端版本展示与登出。
 */
@HiltViewModel
class SettingsViewModel @Inject constructor(
    private val authRepository: AuthRepository,
    private val statsRepository: StatsRepository,
    private val prefsRepository: RecommendPrefsRepository,
    private val systemInfoRepository: SystemInfoRepository,
    private val appearancePrefsRepository: AppearancePrefsRepository,
) : ViewModel() {

    private val _uiState = MutableStateFlow(MineUiState())
    val uiState: StateFlow<MineUiState> = _uiState.asStateFlow()

    val appearanceMode: StateFlow<AppearanceMode> = appearancePrefsRepository.appearanceMode
        .stateIn(
            scope = viewModelScope,
            started = SharingStarted.WhileSubscribed(STOP_TIMEOUT_MS),
            initialValue = AppearanceMode.DEFAULT,
        )

    val tabBarMaterial: StateFlow<TabBarMaterial> = appearancePrefsRepository.tabBarMaterial
        .stateIn(
            scope = viewModelScope,
            started = SharingStarted.WhileSubscribed(STOP_TIMEOUT_MS),
            initialValue = TabBarMaterial.DEFAULT,
        )

    init {
        loadLibraryCounts()
        loadPrefs()
        loadServerVersion()
    }

    fun setAppearanceMode(mode: AppearanceMode) {
        viewModelScope.launch { appearancePrefsRepository.setAppearanceMode(mode) }
    }

    fun setTabBarMaterial(material: TabBarMaterial) {
        viewModelScope.launch { appearancePrefsRepository.setTabBarMaterial(material) }
    }

    private fun loadLibraryCounts() {
        viewModelScope.launch {
            val overview = runCatching { statsRepository.overview() }.getOrNull()
            _uiState.update {
                it.copy(
                    imageCount = overview?.imageCount,
                    videoCount = overview?.videoCount,
                )
            }
        }
    }

    private fun loadPrefs() {
        if (_uiState.value.prefsLoading) return
        _uiState.update { it.copy(prefsLoading = true) }
        viewModelScope.launch {
            val mode = runCatching { prefsRepository.prefs() }.getOrNull()
            _uiState.update {
                it.copy(
                    recommendMode = mode,
                    prefsLoading = false,
                    prefsLoadFailed = mode == null,
                )
            }
        }
    }

    fun retryLoadPrefs() = loadPrefs()

    fun openPrefsSheet() = _uiState.update { it.copy(prefsSheetOpen = true) }

    fun closePrefsSheet() = _uiState.update { it.copy(prefsSheetOpen = false) }

    /** 点击模式卡片立即提交 `PUT /api/v1/recommendations/prefs`（仅发送 `{ mode }`）。 */
    fun applyMode(mode: RecommendMode) {
        if (_uiState.value.prefsApplying || _uiState.value.recommendMode == mode) return
        _uiState.update { it.copy(prefsApplying = true) }
        viewModelScope.launch {
            val success = runCatching {
                prefsRepository.putPrefs(mode)
            }.isSuccess
            _uiState.update {
                if (!success) {
                    it.copy(prefsApplying = false, writeError = SAVE_FAILED_MESSAGE)
                } else {
                    it.copy(
                        prefsApplying = false,
                        recommendMode = mode,
                        writeError = null,
                        prefsLoadFailed = false,
                    )
                }
            }
        }
    }

    fun dismissWriteError() {
        _uiState.update { it.copy(writeError = null) }
    }

    private fun loadServerVersion() {
        viewModelScope.launch {
            val version = runCatching { systemInfoRepository.serverVersion() }.getOrNull()
            _uiState.update { it.copy(serverVersion = version) }
        }
    }

    fun logout() {
        viewModelScope.launch { authRepository.logout() }
    }

    private companion object {
        const val SAVE_FAILED_MESSAGE = "保存失败，请重试"
        const val STOP_TIMEOUT_MS = 5_000L
    }
}
