package media.qimeng.app.feature.settings

import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.first
import kotlinx.coroutines.runBlocking
import kotlinx.coroutines.test.advanceUntilIdle
import kotlinx.coroutines.test.runTest
import media.qimeng.app.core.data.repository.AppearancePrefsRepository
import media.qimeng.app.core.data.repository.AuthRepository
import media.qimeng.app.core.data.repository.RecommendPrefsRepository
import media.qimeng.app.core.data.repository.StatsRepository
import media.qimeng.app.core.data.repository.SystemInfoRepository
import media.qimeng.app.core.model.AppearanceMode
import media.qimeng.app.core.model.RecommendMode
import media.qimeng.app.core.model.StatsOverviewValues
import media.qimeng.app.core.model.TabBarMaterial
import media.qimeng.app.core.model.TrendPoint
import media.qimeng.app.core.testing.FakeAuthRepository
import media.qimeng.app.core.testing.MainDispatcherRule
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Rule
import org.junit.Test

private const val SAVE_FAILED_TEXT = "保存失败，请重试"

/** 设置页 ViewModel 单测：登出、3 语义推荐模式卡片、版本与库存数量卡。 */
class SettingsViewModelTest {

    @get:Rule
    val mainDispatcherRule = MainDispatcherRule()

    private class FakePrefsRepository : RecommendPrefsRepository {
        var current: RecommendMode = RecommendMode.SMART
        val putCalls = mutableListOf<RecommendMode>()
        var putError: Throwable? = null
        var prefsError: Throwable? = null

        override suspend fun prefs(): RecommendMode {
            prefsError?.let { throw it }
            return current
        }

        override suspend fun putPrefs(mode: RecommendMode) {
            putError?.let { throw it }
            putCalls += mode
            current = mode
        }
    }

    private class FakeAppearancePrefsRepository : AppearancePrefsRepository {
        override val appearanceMode = MutableStateFlow(AppearanceMode.SYSTEM)
        override val tabBarMaterial = MutableStateFlow(TabBarMaterial.DEFAULT)

        override suspend fun setAppearanceMode(mode: AppearanceMode) {
            appearanceMode.value = mode
        }

        override suspend fun setTabBarMaterial(material: TabBarMaterial) {
            tabBarMaterial.value = material
        }
    }

    private class FakeSystemInfoRepository(private val version: String?) : SystemInfoRepository {
        override suspend fun serverVersion(): String? = version
    }

    private class FakeStatsRepository(
        private val overview: StatsOverviewValues?,
    ) : StatsRepository {
        override suspend fun overview(): StatsOverviewValues =
            overview ?: throw RuntimeException("network down")

        override suspend fun trends(range: String): List<TrendPoint> = emptyList()
        override suspend fun trends(range: String, mediaType: String?): List<TrendPoint> = emptyList()
    }

    private fun viewModel(
        auth: AuthRepository = FakeAuthRepository(initialServerUrl = "http://10.0.2.2:8420", initialLoggedIn = true),
        prefs: RecommendPrefsRepository = FakePrefsRepository(),
        version: String? = "v0.9.0",
        stats: StatsRepository = FakeStatsRepository(
            StatsOverviewValues(totalFiles = 6135, imageCount = 5721, videoCount = 414, totalSizeBytes = 0L, todayViews = 0, totalViews = 0L),
        ),
        appearance: AppearancePrefsRepository = FakeAppearancePrefsRepository(),
    ): SettingsViewModel = SettingsViewModel(
        authRepository = auth,
        statsRepository = stats,
        prefsRepository = prefs,
        systemInfoRepository = FakeSystemInfoRepository(version),
        appearancePrefsRepository = appearance,
    )

    @Test
    fun `logout 触达仓库层并清除登录态`() {
        val auth = FakeAuthRepository(initialServerUrl = "http://10.0.2.2:8420", initialLoggedIn = true)
        val settingsViewModel = viewModel(auth = auth)
        settingsViewModel.logout()
        mainDispatcherRule.testDispatcher.scheduler.advanceUntilIdle()
        assertEquals(1, auth.logoutCount)
        assertFalse(runBlocking { auth.isLoggedIn.first() })
        assertEquals("http://10.0.2.2:8420", runBlocking { auth.serverUrl.first() })
    }

    @Test
    fun `切换推荐模式仅提交mode枚举并更新选中态`() = runTest {
        val prefs = FakePrefsRepository()
        val vm = viewModel(prefs = prefs)
        advanceUntilIdle()
        assertEquals(RecommendMode.SMART, vm.uiState.value.recommendMode)

        vm.applyMode(RecommendMode.EXPLORE)
        advanceUntilIdle()
        assertEquals(listOf(RecommendMode.EXPLORE), prefs.putCalls)
        assertEquals(RecommendMode.EXPLORE, vm.uiState.value.recommendMode)
        assertNull(vm.uiState.value.writeError)
    }

    @Test
    fun `点击当前已选模式不重复提交`() = runTest {
        val prefs = FakePrefsRepository()
        val vm = viewModel(prefs = prefs)
        advanceUntilIdle()
        vm.applyMode(RecommendMode.SMART)
        advanceUntilIdle()
        assertTrue(prefs.putCalls.isEmpty())
    }

    @Test
    fun `推荐模式读取失败后可重试或直接点模式卡片恢复`() = runTest {
        val prefs = FakePrefsRepository().apply { prefsError = RuntimeException("network down") }
        val vm = viewModel(prefs = prefs)
        advanceUntilIdle()
        assertNull(vm.uiState.value.recommendMode)
        assertTrue(vm.uiState.value.prefsLoadFailed)

        vm.applyMode(RecommendMode.FOCUSED)
        advanceUntilIdle()
        assertEquals(RecommendMode.FOCUSED, vm.uiState.value.recommendMode)
        assertFalse(vm.uiState.value.prefsLoadFailed)

        prefs.prefsError = null
        vm.retryLoadPrefs()
        advanceUntilIdle()
        assertEquals(RecommendMode.FOCUSED, vm.uiState.value.recommendMode)
    }

    @Test
    fun `推荐模式保存失败保持原项并给错误反馈`() = runTest {
        val prefs = FakePrefsRepository().apply { putError = RuntimeException("synthetic") }
        val vm = viewModel(prefs = prefs)
        advanceUntilIdle()

        vm.applyMode(RecommendMode.FOCUSED)
        advanceUntilIdle()
        assertEquals(SAVE_FAILED_TEXT, vm.uiState.value.writeError)
        assertEquals(RecommendMode.SMART, vm.uiState.value.recommendMode)

        prefs.putError = null
        vm.applyMode(RecommendMode.FOCUSED)
        advanceUntilIdle()
        assertNull(vm.uiState.value.writeError)
        assertEquals(RecommendMode.FOCUSED, vm.uiState.value.recommendMode)
    }

    @Test
    fun `打开关闭偏好Sheet与库存计数及版本展示`() = runTest {
        val vm = viewModel()
        advanceUntilIdle()
        assertEquals(5721, vm.uiState.value.imageCount)
        assertEquals(414, vm.uiState.value.videoCount)
        assertEquals("v0.9.0", vm.uiState.value.serverVersion)
        vm.openPrefsSheet()
        assertTrue(vm.uiState.value.prefsSheetOpen)
        vm.closePrefsSheet()
        assertFalse(vm.uiState.value.prefsSheetOpen)
    }
}
