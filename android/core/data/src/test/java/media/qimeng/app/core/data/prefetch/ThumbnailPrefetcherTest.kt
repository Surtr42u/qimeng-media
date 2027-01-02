package media.qimeng.app.core.data.prefetch

import coil3.disk.DiskCache
import coil3.disk.directory
import java.io.File
import java.io.IOException
import kotlinx.coroutines.CompletableDeferred
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.SupervisorJob
import kotlinx.coroutines.cancel
import kotlinx.coroutines.flow.Flow
import kotlinx.coroutines.flow.MutableSharedFlow
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.launch
import kotlinx.coroutines.test.UnconfinedTestDispatcher
import kotlinx.coroutines.test.advanceTimeBy
import kotlinx.coroutines.test.advanceUntilIdle
import kotlinx.coroutines.test.runCurrent
import kotlinx.coroutines.test.runTest
import media.qimeng.app.core.data.coil.SignedMediaCacheKeys
import media.qimeng.app.core.data.repository.AuthRepository
import media.qimeng.app.core.data.repository.LibraryRevisionRepository
import media.qimeng.app.core.data.repository.LibraryRevisionSnapshot
import media.qimeng.app.core.data.repository.LoginResult
import media.qimeng.app.core.data.repository.MediaRepository
import media.qimeng.app.core.model.AssetPageResult
import media.qimeng.app.core.model.AssetQuery
import media.qimeng.app.core.model.FacetsQuery
import media.qimeng.app.core.model.FacetsResult
import media.qimeng.app.core.model.MediaAsset
import media.qimeng.app.core.model.MediaKind
import media.qimeng.app.core.model.NameSuggestion
import media.qimeng.app.core.model.RankingPeriod
import media.qimeng.app.core.network.AuthApi
import media.qimeng.app.core.network.AuthApiFactory
import media.qimeng.app.core.network.NetworkTransportKind
import media.qimeng.app.core.network.NetworkTransportProbe
import media.qimeng.app.core.network.ServerConfigDataSource
import media.qimeng.app.core.network.ServerReadinessProbe
import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Before
import org.junit.Rule
import org.junit.Test
import org.junit.rules.TemporaryFolder

/**
 * [ThumbnailPrefetcher] 冷启动延迟、Lane P3 抢占让路与磁盘探针短路单测（P6.5-4a / 根因 #9）：
 * - 冷启动延迟 4s（`COLD_START_IDLE_DELAY_MS`）内不发起 revision 检查或列表盘扫；
 * - 遇到 `VIDEO_PLAYING` / `Lane P0` 抢占自动挂起等待，释放后反应式继续；
 * - 经 [PrefetchDiskProbe] 短路已落盘缩略图，仅对未缓存项触发 [prefetchUrl]。
 */
class ThumbnailPrefetcherTest {

    @get:Rule
    val tmp = TemporaryFolder()

    private lateinit var diskCache: DiskCache

    @Before
    fun setUp() {
        diskCache = DiskCache.Builder()
            .directory(tmp.newFolder("thumb-cache"))
            .maxSizeBytes(10L * 1024L * 1024L)
            .build()
    }

    private class FakeAuthRepository : AuthRepository {
        val loggedInState = MutableStateFlow(false)
        val serverUrlState = MutableStateFlow("http://192.0.2.8:8420")
        override val serverUrl: Flow<String> = serverUrlState
        override val rememberedNasUrl: Flow<String> = MutableStateFlow("")
        override val isLoggedIn: Flow<Boolean> = loggedInState
        override val unauthorizedEvents: Flow<Unit> = MutableSharedFlow()
        override suspend fun login(rawAddress: String, password: String): LoginResult = LoginResult.Success
        override suspend fun logout() = Unit
        override suspend fun logoutWithStagedUrl(url: String) = Unit
    }

    private class FakeRevisionStore : PrefetchRevisionStore {
        var record: PrefetchRevisionRecord? = null
        var sample: Set<String> = emptySet()
        override suspend fun lastDone(): PrefetchRevisionRecord? = record
        override suspend fun setLastDone(record: PrefetchRevisionRecord, sampleUrls: Set<String>) {
            this.record = record
            this.sample = sampleUrls
        }
        override suspend fun storedSample(): Set<String> = sample
        override suspend fun clear() {
            record = null
            sample = emptySet()
        }
    }

    private class FakeMediaRepository(private val urls: List<String>) : MediaRepository {
        override suspend fun allThumbUrls(): List<String> = urls
        override suspend fun assets(query: AssetQuery): AssetPageResult =
            AssetPageResult(items = emptyList(), nextCursor = null, totalMatched = 0)
        override suspend fun facets(query: FacetsQuery): FacetsResult =
            FacetsResult(emptyList(), emptyList(), emptyList(), emptyList())
        override suspend fun recommendations(seed: Long, limit: Int, mediaType: MediaKind?, cosOnly: Boolean): List<MediaAsset> = emptyList()
        override suspend fun rankings(period: RankingPeriod, limit: Int, offset: Int): List<MediaAsset> = emptyList()
        override suspend fun suggestions(q: String, limit: Int, recommend: Boolean): List<NameSuggestion> = emptyList()
        override suspend fun assetOrigUrl(assetId: String): String? = null
    }

    private class FakeTransportProbe : NetworkTransportProbe {
        private val updates = MutableSharedFlow<NetworkTransportKind>(extraBufferCapacity = 4)
        override fun currentTransport(): NetworkTransportKind = NetworkTransportKind.WIFI_OR_LAN
        override val transportChanges: Flow<NetworkTransportKind> = updates
    }

    private fun stubReadinessProbe(scope: CoroutineScope): ServerReadinessProbe {
        val api = object : AuthApi {
            override suspend fun probe() = Unit
            override suspend fun login(password: String): String = throw IOException("stub")
            override suspend fun devLogin(): String = throw IOException("stub")
            override suspend fun logout() = throw IOException("stub")
        }
        val config = object : ServerConfigDataSource {
            override val serverUrl: Flow<String> = MutableStateFlow("http://192.0.2.8:8420")
            override val rememberedNasUrl: Flow<String> = MutableStateFlow("")
            override val token: Flow<String?> = MutableStateFlow(null)
            override fun currentToken(): String? = null
            override fun currentServerUrl(): String = "http://192.0.2.8:8420"
            override suspend fun updateServerUrl(url: String) = Unit
            override suspend fun updateToken(token: String) = Unit
            override suspend fun clearToken() = Unit
            override suspend fun rememberLoginAddress(url: String) = Unit
        }
        return ServerReadinessProbe(
            serverConfig = config,
            authApiFactory = object : AuthApiFactory {
                override fun create(baseUrl: String): AuthApi = api
            },
            scope = scope,
        )
    }

    private fun seedDiskCache(url: String) {
        val key = SignedMediaCacheKeys.stableKey(url) ?: error("expected signed url: $url")
        val editor = diskCache.openEditor(key) ?: error("editor conflict")
        diskCache.fileSystem.write(editor.metadata) { writeUtf8("{}") }
        diskCache.fileSystem.write(editor.data) { writeUtf8("thumb-bytes") }
        editor.commit()
    }

    @Test
    fun `冷启动延迟4s且遵守LaneP3抢占并经PrefetchDiskProbe短路已缓存缩略图`() = runTest {
        val appScope = CoroutineScope(UnconfinedTestDispatcher(testScheduler) + SupervisorJob())
        try {
            val urlCached = "http://192.0.2.8:8420/media/thumb/550e8400-e29b-41d4-a716-446655440001?exp=1&sig=a&size=md"
            val urlMissing1 = "http://192.0.2.8:8420/media/thumb/550e8400-e29b-41d4-a716-446655440002?exp=1&sig=b&size=md"
            val urlMissing2 = "http://192.0.2.8:8420/media/thumb/550e8400-e29b-41d4-a716-446655440003?exp=1&sig=c&size=md"
            seedDiskCache(urlCached)

            val auth = FakeAuthRepository()
            val signals = SchedulingSignals(heapUsedRatioProvider = { 0.1f })
            val coordinator = SchedulingLaneCoordinator(signals, FakeTransportProbe()) { false }
            var revisionCalls = 0
            val revisionRepo = object : LibraryRevisionRepository {
                override suspend fun revision(): LibraryRevisionSnapshot {
                    revisionCalls += 1
                    return LibraryRevisionSnapshot(revision = 7L, thumbnailVersion = "v1")
                }
            }
            val downloaded = mutableListOf<String>()
            val prefetcher = ThumbnailPrefetcher(
                mediaRepository = FakeMediaRepository(listOf(urlCached, urlMissing1, urlMissing2)),
                authRepository = auth,
                revisionRepository = revisionRepo,
                revisionStore = FakeRevisionStore(),
                readinessProbe = stubReadinessProbe(appScope),
                laneCoordinator = coordinator,
                appScope = appScope,
                diskCacheProvider = { diskCache },
                prefetchUrl = { url -> downloaded += url },
                isMeteredNetworkProvider = { false },
                networkChangeAwaiter = {},
            )

            // 模拟详情视频播放活跃：即使冷启延迟期满，P3 也应继续挂起让路
            signals.beginInteraction("detail:video", InteractionState.VIDEO_PLAYING)
            prefetcher.onAppCreate()
            auth.loggedInState.value = true

            // 4 秒冷启延迟窗口内绝不抢跑
            advanceTimeBy(ThumbnailPrefetcher.COLD_START_IDLE_DELAY_MS - 1L)
            runCurrent()
            assertEquals(0, revisionCalls)
            assertEquals(PrefetchUiState.Idle, prefetcher.state.value)

            // 满 4 秒但视频仍在播（Lane P3 挂起让路）
            advanceTimeBy(1L)
            runCurrent()
            assertEquals(0, revisionCalls)

            // 退出视频回到空闲：反应式唤醒完成预取，且仅下载未落盘的 2 条缩略图
            signals.endInteraction("detail:video")
            advanceUntilIdle()

            assertEquals(1, revisionCalls)
            assertEquals(PrefetchUiState.Done(done = 3, total = 3), prefetcher.state.value)
            assertEquals(setOf(urlMissing1, urlMissing2), downloaded.toSet())
            assertTrue(urlCached !in downloaded)
        } finally {
            appScope.cancel()
        }
    }

    @Test
    fun `awaitUnmeteredTransition忽略计费网络回调并在恢复前原子注销`() = runTest {
        var unregisterCount = 0
        var resumedBeforeUnregister: Boolean? = null
        var emitCapabilities: ((Boolean) -> Unit)? = null

        val waiting = CompletableDeferred<Boolean>()
        launch {
            val result = ThumbnailPrefetcher.awaitUnmeteredTransition { onChanged ->
                emitCapabilities = onChanged
                // 模拟 Android 注册后立即回调当前计费网络：绝不能误恢复或泄漏。
                onChanged(false)
                val unregister: () -> Unit = { unregisterCount += 1 }
                unregister
            }
            resumedBeforeUnregister = (unregisterCount == 0)
            waiting.complete(result)
        }

        runCurrent()
        assertEquals(0, unregisterCount)
        assertTrue(waiting.isActive)

        // 连续计费回调仍保持挂起且零重复注销。
        emitCapabilities?.invoke(false)
        runCurrent()
        assertEquals(0, unregisterCount)
        assertTrue(waiting.isActive)

        // 切换至非计费网络：先原子注销再恢复协程。
        emitCapabilities?.invoke(true)
        assertTrue(waiting.await())
        assertEquals(1, unregisterCount)
        assertEquals(false, resumedBeforeUnregister)
    }

    @Test
    fun `awaitUnmeteredTransition同步回调非计费网络时立即注销且仅一次`() = runTest {
        var unregisterCount = 0
        val ok = ThumbnailPrefetcher.awaitUnmeteredTransition { onChanged ->
            onChanged(true)
            val unregister: () -> Unit = { unregisterCount += 1 }
            unregister
        }
        assertTrue(ok)
        assertEquals(1, unregisterCount)
    }
}
