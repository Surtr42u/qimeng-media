package media.qimeng.app.feature.home

import kotlinx.coroutines.CompletableDeferred
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.flow.Flow
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.test.UnconfinedTestDispatcher
import kotlinx.coroutines.test.advanceUntilIdle
import kotlinx.coroutines.test.runCurrent
import kotlinx.coroutines.test.runTest
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Rule
import org.junit.Test
import media.qimeng.app.core.data.events.DataFreshnessSignal
import media.qimeng.app.core.data.prefetch.ThumbnailPrefetchThrottle
import media.qimeng.app.core.data.repository.AssetOrigUrlResolver
import media.qimeng.app.core.data.repository.GridPrefsRepository
import media.qimeng.app.core.data.repository.LikeMutationTracker
import media.qimeng.app.core.data.repository.MediaBatchIndex
import media.qimeng.app.core.data.repository.MediaRepository
import media.qimeng.app.core.data.repository.STALE_AFTER_MS
import media.qimeng.app.core.model.AlbumPanelDraft
import media.qimeng.app.core.model.AssetPageResult
import media.qimeng.app.core.model.AssetQuery
import media.qimeng.app.core.model.AssetSort
import media.qimeng.app.core.model.FacetsQuery
import media.qimeng.app.core.model.FacetsResult
import media.qimeng.app.core.model.LIST_LOAD_FAILED_MESSAGE
import media.qimeng.app.core.model.LIST_UP_TO_DATE_MESSAGE
import media.qimeng.app.core.model.MediaAsset
import media.qimeng.app.core.model.MediaKind
import media.qimeng.app.core.model.NameSuggestion
import media.qimeng.app.core.model.RecommendPaging
import media.qimeng.app.core.model.RankingPeriod
import media.qimeng.app.core.model.TagSummary
import media.qimeng.app.core.network.AuthApi
import media.qimeng.app.core.network.AuthApiFactory
import media.qimeng.app.core.network.ServerConfigDataSource
import media.qimeng.app.core.network.ServerReadinessProbe
import media.qimeng.app.core.testing.MainDispatcherRule
import java.io.IOException

/** 探针替身用的假地址（替身 probe 不发真实 IO，任意合法 URL 串即可） */
private const val TEST_FAKE_SERVER_URL = "http://qimeng.test"

/**
 * 首页 ViewModel 单测（2026-09-06 审查清偿）：排行榜周期切换的代际防乱序——
 * 在途旧周期响应（含失败）不覆盖新周期；下拉刷新防重语义保持原状。
 * 推荐流/COS 流无代际语义（各自 isLoading 防重 + 纯函数分批），不在此锁定。
 * 时序构造与 AlbumViewModelTest 同款：rankings 请求挂闸门，由测试决定放行顺序。
 *
 * 任务I I1 追加：①下拉刷新清空三 tab 缓存（当前 tab 立即重拉、另两 tab 标脏切入懒重拉，
 * GUIDE_UI §下拉刷新 L86）；②点赞变更指纹返回重排（LikeMutationTracker，GUIDE_UI L89，
 * detail 侧上报点归 I7 批）。
 *
 * 任务R R1 追加：COS 流筛选代际防乱序对位锁定（任务Y Y4b 引入 cosGeneration 后，上面
 * 「COS 流无代际语义」的表述仅适用于 Y4b 之前）——applyPanelDraft/resetPanelDraft 是唯一
 * 代际递增点，翻页/下拉刷新不递增但响应同样受代际校验：在途旧代响应（成功/失败/翻页追加）
 * 一律丢弃不落地；且各次请求携带当次应用筛选的快照（断言 AssetQuery.sort 区分草稿A/B，
 * 证明请求不是「最终态重放」）。时序构造沿 rankings 同款闸门：assetsGated=true 时
 * assets() 每次调用挂独立 gate，由测试决定归位顺序与成败。
 */
class HomeViewModelTest {

    @Test
    fun `榜单取消不发布失败且同代loading释放`() = runTest(mainDispatcherRule.testDispatcher) {
        val repo = FakeMediaRepository()
        val vm = viewModel(repo)
        vm.switchTab(HomeTab.RANK)
        advanceUntilIdle()
        repo.rankingsCalls.single().gate.completeExceptionally(kotlinx.coroutines.CancellationException("synthetic cancel"))
        advanceUntilIdle()
        assertNull(vm.uiState.value.errorMessage)
        assertFalse(vm.uiState.value.rank.isLoading)
        assertEquals(1, repo.rankingsCalls.size)
    }

    @get:Rule
    val mainDispatcherRule = MainDispatcherRule()

    // ---------- 测试替身（只满足本页编排断言；网络行为在 :core:data 全链路测试） ----------

    private class FakeMediaRepository : MediaRepository {
        data class RankingsCall(val period: RankingPeriod, val gate: CompletableDeferred<List<MediaAsset>>)

        val rankingsCalls = mutableListOf<RankingsCall>()

        /**
         * COS 流闸门调用记录（任务R R1）：gate 由测试逐个 complete/completeExceptionally，
         * 归位顺序与成败完全可控（rankings 闸门同款范式）。
         */
        data class AssetsCall(val query: AssetQuery, val gate: CompletableDeferred<AssetPageResult>)

        /** 推荐流调用记录（seed 序列，I1 刷新/指纹重拉断言用） */
        val recommendationsCalls = mutableListOf<Long>()
        val cosRecommendationsCalls = mutableListOf<Long>()
        var cosRecommendationsResult: List<MediaAsset> = emptyList()
        var cosRecommendationsGated = false
        val cosRecommendationGates = mutableListOf<CompletableDeferred<List<MediaAsset>>>()

        /** COS 流调用记录（I1 刷新懒重拉断言用） */
        val assetsCalls = mutableListOf<AssetQuery>()

        /**
         * COS 流闸门开关（任务R R1 代际防乱序用例）：false 时 assets() 直返 assetsResult
         * （既有用例行为不变）；true 时每次调用记录独立 gate 并挂起等待——多次在途请求
         * 必须各自可控归位，单一共享 gate 一次 complete 会同时放行所有等待者，区分不了代次。
         */
        var assetsGated = false
        val assetsGateCalls = mutableListOf<AssetsCall>()

        /** 推荐流/COS 流返回值可配（I1 需要非空数据验证缓存清空；默认空=既有用例行为不变） */
        var recommendationsResult: List<MediaAsset> = emptyList()
        var assetsResult: AssetPageResult = AssetPageResult(items = emptyList(), nextCursor = null, totalMatched = 0)

        /**
         * 推荐流前缀失败注入（首屏静默重试用例，2026-09-17）：前 n 次调用抛 RuntimeException
         * （模拟冷启动内嵌服务端就绪前的确定性首枪失败），之后正常返回 [recommendationsResult]。
         * 默认 0=从不失败，既有用例行为不变。
         */
        var recommendationsFailFirstN = 0

        /**
         * 推荐流逐调用结果脚本（问题A fresh==0 续轮适配，2026-09-28）：非空时按调用次序逐个
         * 消费，空/耗尽回落 [recommendationsResult]。为什么需要：追加轮若返回与已拉取清单完全
         * 相同的结果（fresh==0），appendNextSeedRound 会自动换 seed 续拉直至穷尽——只验证
         * 「一轮追加落地」的既有哨兵用例必须给追加轮配新条目，防误入续轮循环。
         */
        val recommendationsScript = mutableListOf<List<MediaAsset>>()

        override suspend fun assets(query: AssetQuery): AssetPageResult {
            assetsCalls += query
            if (!assetsGated) return assetsResult
            val call = AssetsCall(query, CompletableDeferred())
            assetsGateCalls += call
            return call.gate.await()
        }

        override suspend fun facets(query: FacetsQuery): FacetsResult =
            FacetsResult(partitions = emptyList(), authors = emptyList(), characters = emptyList(), types = emptyList())

    override suspend fun recommendations(seed: Long, limit: Int, mediaType: MediaKind?, cosOnly: Boolean): List<MediaAsset> {
        if (cosOnly) {
            cosRecommendationsCalls += seed
            if (!cosRecommendationsGated) return cosRecommendationsResult
            val gate = CompletableDeferred<List<MediaAsset>>()
            cosRecommendationGates += gate
            return gate.await()
        }
        recommendationsCalls += seed
        if (recommendationsFailFirstN > 0) {
            recommendationsFailFirstN--
            throw RuntimeException("injected recommendations failure")
        }
        if (recommendationsScript.isNotEmpty()) return recommendationsScript.removeAt(0)
        return recommendationsResult
    }

        override suspend fun rankings(period: RankingPeriod, limit: Int, offset: Int): List<MediaAsset> {
            val call = RankingsCall(period, CompletableDeferred())
            rankingsCalls += call
            return call.gate.await()
        }

        override suspend fun suggestions(q: String, limit: Int, recommend: Boolean): List<NameSuggestion> = emptyList()

        override suspend fun assetOrigUrl(assetId: String): String? = null

        val tagsStore = mutableListOf<TagSummary>()
        private var tagSeq = 1

        override suspend fun tags(): List<TagSummary> = tagsStore.toList()

        override suspend fun createTag(name: String): TagSummary =
            TagSummary(id = "tag-${tagSeq++}", name = name).also { tagsStore += it }

        override suspend fun deleteTag(tagId: String) {
            tagsStore.removeAll { it.id == tagId }
        }
    }

    private class FakeGridPrefsRepository : GridPrefsRepository {
        override val homeColumns: Flow<Int> = MutableStateFlow(1)
        override val albumColumns: Flow<Int> = MutableStateFlow(2)

        override suspend fun setHomeColumns(columns: Int) = Unit

        override suspend fun setAlbumColumns(columns: Int) = Unit
    }

    // 预取避让替身（问题B 2026-09-28 构造签名适配）：单测不触达预取器，空实现即可
    private object NoopPrefetchThrottle : ThumbnailPrefetchThrottle {
        override fun pauseForForegroundRefresh() = Unit
    }

    // ---------- 服务端就绪探针替身（2026-09-18 探针接线适配） ----------
    // ServerReadinessProbe 是 final 类不可 override：替身=真实探针 + 可编程依赖组装。
    // ready=true：已配置地址 + probe() 立即成功 → awaitReady 首枪即通；
    // ready=false：未配置地址（currentServerUrl=null）→ pollUntilReady 首行短路立即 false。
    // 探针内部 async 挂与 Main 同调度器的 UnconfinedTestDispatcher：替身 probe 无挂起点，
    // awaitReady 同步完成、不悬 VM 协程，虚拟时间保持全确定。

    private fun stubReadinessProbe(ready: Boolean): ServerReadinessProbe {
        val api = object : AuthApi {
            override suspend fun probe() = Unit // 首枪即通：不抛 = healthz 200
            override suspend fun login(password: String): String = throw IOException("替身不触达")
            override suspend fun devLogin(): String = throw IOException("替身不触达")
            override suspend fun logout() = throw IOException("替身不触达")
        }
        return ServerReadinessProbe(
            serverConfig = object : ServerConfigDataSource {
                override val serverUrl: Flow<String> = MutableStateFlow(if (ready) TEST_FAKE_SERVER_URL else "")
                override val rememberedNasUrl: Flow<String> = MutableStateFlow("")
                override val token: Flow<String?> = MutableStateFlow<String?>(null)
                override fun currentToken(): String? = null
                override fun currentServerUrl(): String? = if (ready) TEST_FAKE_SERVER_URL else null
                override suspend fun updateServerUrl(url: String) = Unit
                override suspend fun updateToken(token: String) = Unit
                override suspend fun clearToken() = Unit
                override suspend fun rememberLoginAddress(url: String) = Unit
            },
            authApiFactory = object : AuthApiFactory {
                override fun create(baseUrl: String): AuthApi = api
            },
            scope = CoroutineScope(UnconfinedTestDispatcher(mainDispatcherRule.testDispatcher.scheduler)),
        )
    }

    // ---------- 造数 ----------

    private fun asset(id: String) = MediaAsset(
        id = id,
        fileName = "$id.jpg",
        title = id,
        mediaType = MediaKind.IMAGE,
        thumbUrl = null,
        source = null,
        characters = emptyList(),
        isFavorite = false,
        authorNames = emptyList(),
        modifiedAtMs = null,
        durationMs = null,
        viewCount = null,
        playCount = null,
        lastViewedAtMs = null,
    )

    private fun viewModel(
        repo: FakeMediaRepository,
        // 2026-10-01 ADR-0029 门收敛：tracker 构造注入信号汇（跨端变更经 SSE bump 计数）
        likeTracker: LikeMutationTracker = LikeMutationTracker(DataFreshnessSignal()),
        probe: ServerReadinessProbe? = null,
    ): HomeViewModel = HomeViewModel(
        mediaRepository = repo,
        gridPrefs = FakeGridPrefsRepository(),
        batchIndex = MediaBatchIndex(),
        likeMutationTracker = likeTracker,
        // 默认注入「立即就绪」替身：既有用例时序与探针接线前逐位一致（2026-09-18）
        readinessProbe = probe ?: stubReadinessProbe(ready = true),
        prefetchThrottle = NoopPrefetchThrottle,
        origUrlResolver = object : AssetOrigUrlResolver {
            override suspend fun origUrl(assetId: String): String? = null
        },
    )

    // ---------- 用例 ----------

    @Test
    fun `切周期代际防乱序 - 日榜在途时切周榜，日榜迟到响应被丢弃，周榜落地`() =
        runTest(mainDispatcherRule.testDispatcher) {
            val repo = FakeMediaRepository()
            val viewModel = viewModel(repo)
            advanceUntilIdle()
            assertFalse(viewModel.uiState.value.rank.loaded) // 懒加载：榜单未拉过

            // 切到榜单 tab：日榜首拉在途
            viewModel.switchTab(HomeTab.RANK)
            advanceUntilIdle()
            assertTrue(viewModel.uiState.value.rank.isLoading)
            assertEquals(1, repo.rankingsCalls.size)
            assertEquals(RankingPeriod.DAY, repo.rankingsCalls[0].period)

            // 切周榜：旧代日榜仍在途（修复前此处会被 isLoading 拦截，周榜请求根本不发出）
            viewModel.selectPeriod(RankingPeriod.WEEK)
            advanceUntilIdle()
            assertEquals(2, repo.rankingsCalls.size)
            assertEquals(RankingPeriod.WEEK, repo.rankingsCalls[1].period)
            assertEquals(RankingPeriod.WEEK, viewModel.uiState.value.rank.period)

            // 旧代日榜迟到归位：不得落地
            repo.rankingsCalls[0].gate.complete(listOf(asset("old-day")))
            advanceUntilIdle()
            assertTrue(viewModel.uiState.value.rank.items.isEmpty())
            assertTrue(viewModel.uiState.value.rank.isLoading) // 新代仍在途，loading 不被旧代收走

            // 新代周榜归位：落地
            repo.rankingsCalls[1].gate.complete(listOf(asset("new-week")))
            advanceUntilIdle()
            assertEquals(listOf("new-week"), viewModel.uiState.value.rank.items.map { it.id })
            assertFalse(viewModel.uiState.value.rank.isLoading)
            assertFalse(viewModel.uiState.value.rank.isRefreshing)
        }

    @Test
    fun `旧周期失败不污染新周期`() = runTest(mainDispatcherRule.testDispatcher) {
        val repo = FakeMediaRepository()
        val viewModel = viewModel(repo)
        advanceUntilIdle()

        viewModel.switchTab(HomeTab.RANK)
        advanceUntilIdle()
        viewModel.selectPeriod(RankingPeriod.MONTH)
        advanceUntilIdle()
        assertEquals(2, repo.rankingsCalls.size)

        // 旧代失败迟到：不弹错误、不收 loading（错误只属于当前代）
        repo.rankingsCalls[0].gate.completeExceptionally(RuntimeException("stale failure"))
        advanceUntilIdle()
        assertNull(viewModel.uiState.value.errorMessage)
        assertTrue(viewModel.uiState.value.rank.isLoading)

        // 新代成功落地：正常展示
        repo.rankingsCalls[1].gate.complete(listOf(asset("m")))
        advanceUntilIdle()
        assertEquals(listOf("m"), viewModel.uiState.value.rank.items.map { it.id })
        assertNull(viewModel.uiState.value.errorMessage)
    }

    @Test
    fun `下拉刷新立即受理 - 在途时重复触发发起新代请求，旧代响应作废不覆盖数据`() =
        runTest(mainDispatcherRule.testDispatcher) {
            val repo = FakeMediaRepository()
            val viewModel = viewModel(repo)
            advanceUntilIdle()

            viewModel.switchTab(HomeTab.RANK)
            advanceUntilIdle()
            repo.rankingsCalls[0].gate.complete(listOf(asset("a")))
            advanceUntilIdle()
            assertEquals(listOf("a"), viewModel.uiState.value.rank.items.map { it.id })

            // 下拉刷新立即受理（问题B 2026-09-28）：不再被在途 isLoading 拦截吞掉
            viewModel.refresh()
            advanceUntilIdle()
            assertEquals(2, repo.rankingsCalls.size)
            assertTrue(viewModel.uiState.value.rank.isRefreshing)

            // 在途未收圈时再次下拉：同样新代请求照发——乱序防线是代际校验而非防重拦截
            viewModel.refresh()
            advanceUntilIdle()
            assertEquals(3, repo.rankingsCalls.size)

            // 旧代响应迟到归位：作废丢弃——不覆盖数据、不收刷新指示器（新代仍在途）
            repo.rankingsCalls[1].gate.complete(listOf(asset("stale")))
            advanceUntilIdle()
            assertEquals(listOf("a"), viewModel.uiState.value.rank.items.map { it.id })
            assertTrue(viewModel.uiState.value.rank.isRefreshing)

            // 新代响应归位：替换展示并收圈
            repo.rankingsCalls[2].gate.complete(listOf(asset("b")))
            advanceUntilIdle()
            assertEquals(listOf("b"), viewModel.uiState.value.rank.items.map { it.id })
            assertFalse(viewModel.uiState.value.rank.isRefreshing)
        }

    // ---------- 刷新同内容轻提示（2026-09-29「COS 下拉无效」反馈：刷新成功但服务端
    // 返回同页同序数据、界面零变化，用户无法区分「没反应」和「没新的」） ----------

    @Test
    fun `刷新同内容轻提示 - 筛选COS刷新返回与刷新前一致的内容亮提示，超时自动消退`() =
        runTest(mainDispatcherRule.testDispatcher) {
            val repo = FakeMediaRepository()
            repo.assetsResult = AssetPageResult(
                items = listOf(asset("c1"), asset("c2")),
                nextCursor = "cur",
                totalMatched = 2,
            )
            val viewModel = viewModel(repo)
            advanceUntilIdle()
            viewModel.updatePanelDraft(AlbumPanelDraft(sort = AssetSort.FILE_DATE))
            viewModel.applyPanelDraft()
            viewModel.switchTab(HomeTab.COS)
            advanceUntilIdle()
            assertEquals(listOf("c1", "c2"), viewModel.uiState.value.cos.items.map { it.id })
            assertNull(viewModel.uiState.value.infoMessage)

            // 刷新返回同页同序数据：提示亮出（成功路径告知；这里用 runCurrent 而非
            // advanceUntilIdle——advanceUntilIdle 会连带跑完自动消退的虚拟延迟）
            viewModel.refresh()
            runCurrent()
            assertEquals(LIST_UP_TO_DATE_MESSAGE, viewModel.uiState.value.infoMessage)
            assertFalse(viewModel.uiState.value.cos.isRefreshing)

            // 消退窗口过后自动清空（走调度器推进虚拟时间：advanceTimeBy/runCurrent 都是
            // TestCoroutineScheduler 的成员）
            mainDispatcherRule.testDispatcher.scheduler.advanceTimeBy(HomeViewModel.INFO_HINT_AUTO_CLEAR_MS + 1)
            mainDispatcherRule.testDispatcher.scheduler.runCurrent()
            assertNull(viewModel.uiState.value.infoMessage)
        }

    @Test
    fun `刷新同内容轻提示 - 筛选COS刷新返回新内容不亮提示`() = runTest(mainDispatcherRule.testDispatcher) {
        val repo = FakeMediaRepository()
        repo.assetsResult = AssetPageResult(items = listOf(asset("c1")), nextCursor = "cur", totalMatched = 1)
        val viewModel = viewModel(repo)
        advanceUntilIdle()
        viewModel.updatePanelDraft(AlbumPanelDraft(sort = AssetSort.FILE_DATE))
            viewModel.applyPanelDraft()
            viewModel.switchTab(HomeTab.COS)
        advanceUntilIdle()
        assertEquals(listOf("c1"), viewModel.uiState.value.cos.items.map { it.id })

        // 刷新返回不同内容：整页替换落地，不亮「已是最新」
        repo.assetsResult = AssetPageResult(
            items = listOf(asset("c1"), asset("c2")),
            nextCursor = "cur2",
            totalMatched = 2,
        )
        viewModel.refresh()
        advanceUntilIdle()
        assertEquals(listOf("c1", "c2"), viewModel.uiState.value.cos.items.map { it.id })
        assertNull(viewModel.uiState.value.infoMessage)
    }

    // ---------- 任务I I1：下拉刷新清空三 tab 缓存（GUIDE_UI §下拉刷新 L86） ----------

    @Test
    fun `下拉刷新清空三tab缓存 - 当前tab立即重拉，另两tab标脏且切入时懒重拉`() =
        runTest(mainDispatcherRule.testDispatcher) {
            val repo = FakeMediaRepository()
            repo.recommendationsResult = listOf(asset("r1"), asset("r2"))
            repo.cosRecommendationsResult = listOf(asset("c1"))
            val viewModel = viewModel(repo)
            advanceUntilIdle()
            assertEquals(listOf("r1", "r2"), viewModel.uiState.value.recommend.pulled.map { it.id })

            // 三 tab 都加载过：COS、RANK 各自切入加载
            viewModel.switchTab(HomeTab.COS)
            advanceUntilIdle()
            assertEquals(listOf("c1"), viewModel.uiState.value.cosRecommendation.pulled.map { it.id })
            viewModel.switchTab(HomeTab.RANK)
            advanceUntilIdle()
            repo.rankingsCalls[0].gate.complete(listOf(asset("k1")))
            advanceUntilIdle()
            assertEquals(listOf("k1"), viewModel.uiState.value.rank.items.map { it.id })

            // 回推荐 tab 下拉刷新：当前 tab 立即重拉（换 seed），另两 tab 缓存清空标脏
            viewModel.switchTab(HomeTab.RECOMMEND)
            advanceUntilIdle()
            val recommendCallsBefore = repo.recommendationsCalls.size
            viewModel.refresh()
            advanceUntilIdle()
            assertEquals(recommendCallsBefore + 1, repo.recommendationsCalls.size) // 当前 tab 立即重拉
            assertEquals(
                repo.recommendationsCalls[0] + 1,
                repo.recommendationsCalls.last(),
            ) // 刷新路径换 seed（B 站式）
            assertFalse(viewModel.uiState.value.cosRecommendation.loaded) // 另两 tab 标脏
            assertTrue(viewModel.uiState.value.cosRecommendation.pulled.isEmpty())
            assertFalse(viewModel.uiState.value.rank.loaded)
            assertTrue(viewModel.uiState.value.rank.items.isEmpty())

            // 切入 COS：懒重拉（不复用旧缓存）
            val assetsCallsBefore = repo.cosRecommendationsCalls.size
            viewModel.switchTab(HomeTab.COS)
            advanceUntilIdle()
            assertEquals(assetsCallsBefore + 1, repo.cosRecommendationsCalls.size)
            assertTrue(viewModel.uiState.value.cosRecommendation.loaded)

            // 切入 RANK：懒重拉并落地新数据
            viewModel.switchTab(HomeTab.RANK)
            advanceUntilIdle()
            assertEquals(2, repo.rankingsCalls.size)
            repo.rankingsCalls[1].gate.complete(listOf(asset("k2")))
            advanceUntilIdle()
            assertEquals(listOf("k2"), viewModel.uiState.value.rank.items.map { it.id })
        }

    @Test
    fun `下拉刷新在榜单tab - 推荐与COS缓存标脏，榜单照常刷新`() = runTest(mainDispatcherRule.testDispatcher) {
        val repo = FakeMediaRepository()
        repo.recommendationsResult = listOf(asset("r1"))
        repo.cosRecommendationsResult = listOf(asset("c1"))
        val viewModel = viewModel(repo)
        advanceUntilIdle()
        viewModel.switchTab(HomeTab.COS)
        advanceUntilIdle()
        viewModel.switchTab(HomeTab.RANK)
        advanceUntilIdle()
        repo.rankingsCalls[0].gate.complete(listOf(asset("k1")))
        advanceUntilIdle()

        viewModel.refresh()
        advanceUntilIdle()
        assertFalse(viewModel.uiState.value.recommend.loaded) // 推荐缓存标脏
        assertTrue(viewModel.uiState.value.recommend.pulled.isEmpty())
        assertFalse(viewModel.uiState.value.cosRecommendation.loaded) // COS 缓存标脏
        assertEquals(2, repo.rankingsCalls.size) // 当前 tab（榜单）立即重拉

        repo.rankingsCalls[1].gate.complete(listOf(asset("k2")))
        advanceUntilIdle()
        assertEquals(listOf("k2"), viewModel.uiState.value.rank.items.map { it.id })
    }

    // ---------- 任务I I1：点赞变更指纹返回重排（GUIDE_UI L89；上报点归 I7 批） ----------

    @Test
    fun `点赞指纹变化 - 返回首页重拉当前推荐tab，无变更保持原样`() = runTest(mainDispatcherRule.testDispatcher) {
        val repo = FakeMediaRepository()
        repo.recommendationsResult = listOf(asset("r1"))
        val tracker = LikeMutationTracker(DataFreshnessSignal())
        val viewModel = viewModel(repo, tracker)
        advanceUntilIdle()
        assertEquals(1, repo.recommendationsCalls.size)

        // 首次 ON_RESUME：基线采纳，进页不误刷
        viewModel.onHomeResumed()
        advanceUntilIdle()
        assertEquals(1, repo.recommendationsCalls.size)

        // 无点赞变更的返回（如浏览返回）：指纹不变不重拉——「浏览退出保持原样」
        viewModel.onHomeResumed()
        advanceUntilIdle()
        assertEquals(1, repo.recommendationsCalls.size)

        // 详情页点赞（I7 上报点）→ 返回首页：指纹变化 → 当前 tab（推荐）重拉且换 seed
        tracker.onLikeMutated()
        viewModel.onHomeResumed()
        advanceUntilIdle()
        assertEquals(2, repo.recommendationsCalls.size)
        assertEquals(
            repo.recommendationsCalls[0] + 1,
            repo.recommendationsCalls[1],
        ) // 同 seed 服务端返回同一打散序，重排必须换 seed 才可见

        // 再次 ON_RESUME（无新变更）：不重拉
        viewModel.onHomeResumed()
        advanceUntilIdle()
        assertEquals(2, repo.recommendationsCalls.size)
    }

    @Test
    fun `点赞指纹变化 - 榜单tab返回重拉排行榜`() = runTest(mainDispatcherRule.testDispatcher) {
        val repo = FakeMediaRepository()
        val tracker = LikeMutationTracker(DataFreshnessSignal())
        val viewModel = viewModel(repo, tracker)
        advanceUntilIdle()

        viewModel.switchTab(HomeTab.RANK)
        advanceUntilIdle()
        repo.rankingsCalls[0].gate.complete(listOf(asset("k1")))
        advanceUntilIdle()
        assertEquals(listOf("k1"), viewModel.uiState.value.rank.items.map { it.id })

        viewModel.onHomeResumed() // 基线
        tracker.onLikeMutated()
        viewModel.onHomeResumed() // 指纹变化 → 当前 tab（排行榜）重拉
        advanceUntilIdle()
        assertEquals(2, repo.rankingsCalls.size)
        repo.rankingsCalls[1].gate.complete(listOf(asset("k2"), asset("k3")))
        advanceUntilIdle()
        assertEquals(listOf("k2", "k3"), viewModel.uiState.value.rank.items.map { it.id })
    }

    // ---------- 2026-10-01 跳过门 TTL 化：跨端改动（Web/另一设备点赞/收藏）陈旧有界化 ----------
    // 指纹只感知本进程本端变更，跨端改动指纹永不变化——跳过条件叠加 STALE_AFTER_MS
    // staleTime 上界兜底（TanStack Query refetchOnWindowFocus 同款语义）。「指纹变了→
    // 立即重拉」半边由上方既有指纹门控用例继续锁定，此处只锁 TTL 半边。
    // 2026-10-01 ADR-0029 修订：同日服务端已补发 like.changed，TTL 自此降级为 SSE
    // 断线/离线窗口的兜底（信号半边见下一组用例）。

    @Test
    fun `点赞跳过门TTL兜底 - 指纹未变TTL内返回不重拉 恰越过STALE_AFTER_MS重拉换seed自愈`() =
        runTest(mainDispatcherRule.testDispatcher) {
            val repo = FakeMediaRepository().apply { recommendationsResult = listOf(asset("r1")) }
            val tracker = LikeMutationTracker(DataFreshnessSignal())
            var fakeNow = 1_000_000L
            tracker.clockMs = { fakeNow } // Tracker 时钟注入：TTL 判定假钟推进全确定
            val viewModel = viewModel(repo, tracker)
            advanceUntilIdle()
            assertEquals(1, repo.recommendationsCalls.size) // init 首载成功落地 = TTL 打点

            viewModel.onHomeResumed() // 基线采纳

            // 指纹未变且未过 TTL（纯浏览返回）：不重拉——「浏览退出保持原样」优化保留
            fakeNow += STALE_AFTER_MS - 1
            viewModel.onHomeResumed()
            advanceUntilIdle()
            assertEquals(1, repo.recommendationsCalls.size)

            // 指纹未变但恰好越过 TTL：重拉当前 tab（推荐走刷新路径换 seed）
            fakeNow += 1
            viewModel.onHomeResumed()
            advanceUntilIdle()
            assertEquals(2, repo.recommendationsCalls.size)
            assertEquals(repo.recommendationsCalls[0] + 1, repo.recommendationsCalls[1])

            // 重拉成功落地重新打点：回到新鲜窗口，再次返回不重拉（计时已重置）
            fakeNow += 1
            viewModel.onHomeResumed()
            advanceUntilIdle()
            assertEquals(2, repo.recommendationsCalls.size)
        }

    // ---------- 2026-10-01 ADR-0029 门收敛：SSE 信号半边（秒级感知跨端变更） ----------
    // 首页门关联 like.changed + library.changed 两计数（数据面=服务端打分/榜单输入+资产集合）；
    // 信号在 tracker 内部判定（isListFetchFresh 信号半边），此处只锁 VM 消费点的整体行为。

    @Test
    fun `点赞跳过门SSE信号 - 跨端点赞信号到达后返回即重拉换seed`() =
        runTest(mainDispatcherRule.testDispatcher) {
            val repo = FakeMediaRepository().apply { recommendationsResult = listOf(asset("r1")) }
            val signal = DataFreshnessSignal()
            val tracker = LikeMutationTracker(signal)
            val viewModel = viewModel(repo, tracker)
            advanceUntilIdle()
            assertEquals(1, repo.recommendationsCalls.size) // init 首载成功落地 = 信号基线采样

            viewModel.onHomeResumed() // 基线采纳

            // 纯浏览返回（无任何变更）：不重拉
            viewModel.onHomeResumed()
            advanceUntilIdle()
            assertEquals(1, repo.recommendationsCalls.size)

            // SSE like.changed 到达（跨端点赞，本进程指纹不变）：返回即重拉当前 tab（换 seed）
            signal.onLikeChanged()
            viewModel.onHomeResumed()
            advanceUntilIdle()
            assertEquals(2, repo.recommendationsCalls.size)
            assertEquals(repo.recommendationsCalls[0] + 1, repo.recommendationsCalls[1])

            // 重拉成功落地重新采样：回到新鲜窗口，再次返回不重拉
            viewModel.onHomeResumed()
            advanceUntilIdle()
            assertEquals(2, repo.recommendationsCalls.size)
        }

    // ---------- P6.5-4a OBS-1 刷新门 5 场景矩阵 ----------

    @Test
    fun `OBS1刷新门 - SSE在线超5分钟纯看视频不刷 metadataOnly不刷 在线短断线重连不刷 增删与点赞仍刷 断线超TTL兜底刷`() =
        runTest(mainDispatcherRule.testDispatcher) {
            val repo = FakeMediaRepository().apply { recommendationsResult = listOf(asset("r1")) }
            var fakeNow = 1_000_000L
            val signal = DataFreshnessSignal().apply { clockMs = { fakeNow } }
            val tracker = LikeMutationTracker(signal).apply { clockMs = { fakeNow } }
            val viewModel = viewModel(repo, tracker)
            advanceUntilIdle()
            assertEquals(1, repo.recommendationsCalls.size)

            // 场景④a：SSE 首次建立不触发误刷，且基线采纳后纯浏览返回不刷
            signal.onStreamOpened()
            viewModel.onHomeResumed() // 基线
            viewModel.onHomeResumed()
            advanceUntilIdle()
            assertEquals(1, repo.recommendationsCalls.size)

            // 场景①：SSE 在线状态下观看长视频超过 5 分钟 TTL，返回首页不因 TTL 误刷
            fakeNow += STALE_AFTER_MS + 60_000L
            viewModel.onHomeResumed()
            advanceUntilIdle()
            assertEquals(1, repo.recommendationsCalls.size)

            // 场景②：收到 metadataOnly=true 的 library.changed，返回首页仍不刷
            signal.onLibraryChanged(metadataOnly = true)
            viewModel.onHomeResumed()
            advanceUntilIdle()
            assertEquals(1, repo.recommendationsCalls.size)

            // 场景④b：SSE 短时断线后重连（< 5 分钟），看视频返回不误刷
            signal.onStreamClosed()
            fakeNow += 20_000L
            signal.onStreamOpened()
            viewModel.onHomeResumed()
            advanceUntilIdle()
            assertEquals(1, repo.recommendationsCalls.size)

            // 场景③a：真实资产增删改（metadataOnly=false）仍立即刷新
            signal.onLibraryChanged(metadataOnly = false)
            viewModel.onHomeResumed()
            advanceUntilIdle()
            assertEquals(2, repo.recommendationsCalls.size)

            // 场景③b：本端点赞变更仍立即刷新
            tracker.onLikeMutated()
            viewModel.onHomeResumed()
            advanceUntilIdle()
            assertEquals(3, repo.recommendationsCalls.size)

            // 场景⑤：SSE 真正断线/离线后超过 5 分钟 TTL，回到首页走兜底重拉
            signal.onStreamClosed()
            fakeNow += STALE_AFTER_MS + 1L
            viewModel.onHomeResumed()
            advanceUntilIdle()
            assertEquals(4, repo.recommendationsCalls.size)
        }

    // ---------- 任务J J3a：tab 切换后距底哨兵抑制窗口（台账 #35） ----------

    @Test
    fun `切tab后短窗内距底哨兵被抑制 - 不追加换seed`() =
        runTest(mainDispatcherRule.testDispatcher) {
            val repo = FakeMediaRepository().apply {
                // ≤BATCH_SIZE 的小库：init 后 revealed=pulled.size，再触 onNearBottom 即走换 seed 分支
                recommendationsResult = listOf(asset("r1"), asset("r2"))
            }
            val viewModel = viewModel(repo)
            advanceUntilIdle()
            assertEquals(listOf(1L), repo.recommendationsCalls) // init 一次拉满

            // 可控时钟：RANK→推荐 切换后窗口内（周期行移除→视口变高→哨兵噪声时点）
            var fakeNow = 1_000L
            viewModel.clockMs = { fakeNow }
            viewModel.switchTab(HomeTab.RANK) // 榜单懒加载挂 gate 在途，不影响推荐缓存
            viewModel.switchTab(HomeTab.RECOMMEND) // 时间戳刷新为 fakeNow=1000
            fakeNow += HomeViewModel.SENTINEL_SUPPRESS_AFTER_TAB_SWITCH_MS - 1 // 窗口内最后一刻
            viewModel.onNearBottom()
            advanceUntilIdle()
            // 抑制生效：无第二次推荐请求（不追加换 seed——「切 tab 不重拉」）
            assertEquals(listOf(1L), repo.recommendationsCalls)
        }

    @Test
    fun `哨兵抑制窗口过后触底恢复正常追加`() =
        runTest(mainDispatcherRule.testDispatcher) {
            val repo = FakeMediaRepository().apply {
                recommendationsResult = listOf(asset("r1"), asset("r2"))
                // 追加轮配新条目（fresh 非空一轮落地）：防 fresh==0 误入自动续轮循环（见替身 KDoc）
                recommendationsScript += listOf(asset("r3"), asset("r4"))
            }
            val viewModel = viewModel(repo)
            advanceUntilIdle()
            assertEquals(listOf(1L), repo.recommendationsCalls)

            var fakeNow = 1_000L
            viewModel.clockMs = { fakeNow }
            viewModel.switchTab(HomeTab.RANK)
            viewModel.switchTab(HomeTab.RECOMMEND)
            fakeNow += HomeViewModel.SENTINEL_SUPPRESS_AFTER_TAB_SWITCH_MS // 恰出窗口
            viewModel.onNearBottom()
            advanceUntilIdle()
            // 窗口外哨兵是真实触底：批次尽换 seed 追加一轮并落地（既有行为不回归）
            assertEquals(listOf(1L, 2L), repo.recommendationsCalls)
        }

    @Test
    fun `冷启动首布局不在抑制窗口 - init揭示后哨兵照常工作`() =
        runTest(mainDispatcherRule.testDispatcher) {
            // 初值 Long.MIN_VALUE（非 switchTab 写入）：冷启动布局回流的哨兵触发不被吞
            val repo = FakeMediaRepository().apply {
                recommendationsResult = listOf(asset("r1"), asset("r2"))
                // 追加轮配新条目（fresh 非空一轮落地）：防 fresh==0 误入自动续轮循环（见替身 KDoc）
                recommendationsScript += listOf(asset("r3"), asset("r4"))
            }
            val viewModel = viewModel(repo)
            advanceUntilIdle()
            assertEquals(listOf(1L), repo.recommendationsCalls)
            viewModel.onNearBottom() // 未经任何 switchTab（真实时钟差恒正且巨大）
            advanceUntilIdle()
            assertEquals(listOf(1L, 2L), repo.recommendationsCalls)
        }

    // ---------- 问题A（2026-09-28）：推荐流 fresh==0 续轮上限 ----------

    @Test
    fun `换seed全空连续达上限 - 置exhausted停手不再续拉，触底也不再发请求`() =
        runTest(mainDispatcherRule.testDispatcher) {
            // 每轮推荐返回同两条（对已拉取清单全重复=fresh 恒空）：有限库深翻页掏干的替身
            val repo = FakeMediaRepository().apply {
                recommendationsResult = listOf(asset("r1"), asset("r2"))
            }
            val viewModel = viewModel(repo)
            advanceUntilIdle()
            assertEquals(listOf("r1", "r2"), viewModel.uiState.value.recommend.pulled.map { it.id })

            // 触底换 seed：追加轮全空自动续下一 seed，连续 MAX_EMPTY_SEED_ROUNDS 轮仍空即穷尽
            viewModel.onNearBottom()
            advanceUntilIdle()
            // init 1 轮 + 追加路径恰好 MAX_EMPTY_SEED_ROUNDS 轮（不多发=上限生效，不发=死锁没修）
            assertEquals(1 + HomeViewModel.MAX_EMPTY_SEED_ROUNDS, repo.recommendationsCalls.size)
            assertTrue(viewModel.uiState.value.recommend.exhausted) // 穷尽到底
            assertFalse(viewModel.uiState.value.recommend.isLoading)
            // 已拉取清单不被空轮污染（旧数据保持可见）
            assertEquals(listOf("r1", "r2"), viewModel.uiState.value.recommend.pulled.map { it.id })

            // 穷尽后再触底：onNearBottom 的 exhausted 拦截兜住，不再白打请求
            viewModel.onNearBottom()
            advanceUntilIdle()
            assertEquals(1 + HomeViewModel.MAX_EMPTY_SEED_ROUNDS, repo.recommendationsCalls.size)
        }

    // ---------- 任务R R1：COS 流筛选代际防乱序（cosGeneration，Y4b 起） ----------

    @Test
    fun `筛选代际防乱序 - 筛选A在途时应用筛选B，A迟到响应被丢弃，B整页落地`() =
        runTest(mainDispatcherRule.testDispatcher) {
            val repo = FakeMediaRepository()
            repo.assetsGated = true // COS 流挂闸门：两次在途请求的归位顺序由测试决定
            val viewModel = viewModel(repo)
            advanceUntilIdle()
            assertFalse(viewModel.uiState.value.cos.loaded) // 懒加载：COS 未拉过

            // 应用筛选A（按观看数排序）：代际 0→1，请求1在途挂闸门
            viewModel.openFilterSheet()
            viewModel.updatePanelDraft(AlbumPanelDraft(sort = AssetSort.VIEW_COUNT))
            viewModel.applyPanelDraft()
            advanceUntilIdle()
            assertEquals(1, repo.assetsGateCalls.size)
            assertTrue(viewModel.uiState.value.cos.isLoading)

            // 筛选B（按文件名排序）紧接应用：代际 1→2；筛选重载 isInitial=true 不受在途
            // isLoading 拦截，新请求照发——在途旧请求交给代际校验兜底，而非防重拦截
            viewModel.openFilterSheet()
            viewModel.updatePanelDraft(AlbumPanelDraft(sort = AssetSort.NAME))
            viewModel.applyPanelDraft()
            advanceUntilIdle()
            assertEquals(2, repo.assetsGateCalls.size)
            assertTrue(viewModel.uiState.value.cos.isLoading)
            // 两次请求各自携带当次应用筛选的快照，不是「最终态重放」
            assertEquals(AssetSort.VIEW_COUNT, repo.assetsGateCalls[0].query.sort)
            assertEquals(AssetSort.NAME, repo.assetsGateCalls[1].query.sort)

            // A 的成功响应迟到归位：旧代整代丢弃——items 不被 A 污染、loading 不被 A 收走、
            // cursor 不被 A 改写
            repo.assetsGateCalls[0].gate.complete(
                AssetPageResult(items = listOf(asset("stale-a")), nextCursor = "stale-cursor", totalMatched = 1),
            )
            advanceUntilIdle()
            assertTrue(viewModel.uiState.value.cos.items.isEmpty())
            assertNull(viewModel.uiState.value.cos.nextCursor)
            assertTrue(viewModel.uiState.value.cos.isLoading)
            assertNull(viewModel.uiState.value.errorMessage)

            // B 响应归位：整页替换落地，已应用态=B草稿、面板已关
            repo.assetsGateCalls[1].gate.complete(
                AssetPageResult(items = listOf(asset("fresh-b")), nextCursor = null, totalMatched = 1),
            )
            advanceUntilIdle()
            assertEquals(listOf("fresh-b"), viewModel.uiState.value.cos.items.map { it.id })
            assertNull(viewModel.uiState.value.cos.nextCursor)
            assertFalse(viewModel.uiState.value.cos.isLoading)
            assertTrue(viewModel.uiState.value.cos.loaded)
            assertEquals(AssetSort.NAME, viewModel.uiState.value.cosFilter.sort)
            assertFalse(viewModel.uiState.value.filterPanel.visible)
        }

    @Test
    fun `旧代筛选失败不污染新筛选态 - 失败迟到不弹错不收loading，新代成功照常落地`() =
        runTest(mainDispatcherRule.testDispatcher) {
            val repo = FakeMediaRepository()
            repo.assetsGated = true
            val viewModel = viewModel(repo)
            advanceUntilIdle()

            // 筛选A在途 → 应用筛选B（代际+1，isInitial=true 绕过防重拦截）
            viewModel.openFilterSheet()
            viewModel.updatePanelDraft(AlbumPanelDraft(sort = AssetSort.VIEW_COUNT))
            viewModel.applyPanelDraft()
            advanceUntilIdle()
            viewModel.openFilterSheet()
            viewModel.updatePanelDraft(AlbumPanelDraft(sort = AssetSort.NAME))
            viewModel.applyPanelDraft()
            advanceUntilIdle()
            assertEquals(2, repo.assetsGateCalls.size)

            // 旧代A失败迟到：不弹错误、不收 loading（错误只属于当前代）
            repo.assetsGateCalls[0].gate.completeExceptionally(RuntimeException("stale failure"))
            advanceUntilIdle()
            assertNull(viewModel.uiState.value.errorMessage)
            assertTrue(viewModel.uiState.value.cos.isLoading)

            // 新代B成功落地：正常展示无错误
            repo.assetsGateCalls[1].gate.complete(
                AssetPageResult(items = listOf(asset("b")), nextCursor = null, totalMatched = 1),
            )
            advanceUntilIdle()
            assertEquals(listOf("b"), viewModel.uiState.value.cos.items.map { it.id })
            assertFalse(viewModel.uiState.value.cos.isLoading)
            assertNull(viewModel.uiState.value.errorMessage)
        }

    @Test
    fun `翻页在途时应用新筛选 - 翻页旧代响应被丢弃不追加，新代整页替换落地`() =
        runTest(mainDispatcherRule.testDispatcher) {
            val repo = FakeMediaRepository()
            repo.assetsGated = true
            val viewModel = viewModel(repo)
            advanceUntilIdle()

            // 可控时钟：绕开切 tab 后的距底哨兵抑制窗口（J3a 500ms），让触底翻页可控触发
            var fakeNow = 1_000L
            viewModel.clockMs = { fakeNow }

            // COS 首页落地（gen 快照=0；翻页/刷新不递增代际）
            viewModel.switchTab(HomeTab.COS)
            advanceUntilIdle()
            viewModel.updatePanelDraft(AlbumPanelDraft(sort = AssetSort.FILE_DATE))
            viewModel.applyPanelDraft()
            advanceUntilIdle()
            assertEquals(1, repo.assetsGateCalls.size)
            repo.assetsGateCalls[0].gate.complete(
                AssetPageResult(items = listOf(asset("c1")), nextCursor = "cur1", totalMatched = 1),
            )
            advanceUntilIdle()
            assertEquals(listOf("c1"), viewModel.uiState.value.cos.items.map { it.id })
            assertFalse(viewModel.uiState.value.cos.exhausted)

            // 触底翻页：isInitial=false 请求在途（携带 cur1 游标，代际仍是 0）
            fakeNow += HomeViewModel.SENTINEL_SUPPRESS_AFTER_TAB_SWITCH_MS
            viewModel.onNearBottom()
            advanceUntilIdle()
            assertEquals(2, repo.assetsGateCalls.size)
            assertEquals("cur1", repo.assetsGateCalls[1].query.cursor)
            assertTrue(viewModel.uiState.value.cos.isLoading)

            // 翻页在途时应用新筛选：代际 0→1，isInitial=true 绕过 isLoading 防重发出新请求
            //（cursor=null 整页首拉，携带新筛选快照）
            viewModel.openFilterSheet()
            viewModel.updatePanelDraft(AlbumPanelDraft(sort = AssetSort.PLAY_COUNT))
            viewModel.applyPanelDraft()
            advanceUntilIdle()
            assertEquals(3, repo.assetsGateCalls.size)
            assertNull(repo.assetsGateCalls[2].query.cursor)
            assertEquals(AssetSort.PLAY_COUNT, repo.assetsGateCalls[2].query.sort)

            // 翻页旧代响应迟到：丢弃——不追加 c2、nextCursor 不被改写成 cur2
            repo.assetsGateCalls[1].gate.complete(
                AssetPageResult(items = listOf(asset("c2")), nextCursor = "cur2", totalMatched = 2),
            )
            advanceUntilIdle()
            assertEquals(listOf("c1"), viewModel.uiState.value.cos.items.map { it.id })
            assertEquals("cur1", viewModel.uiState.value.cos.nextCursor)
            assertTrue(viewModel.uiState.value.cos.isLoading)

            // 新代整页替换落地（exhausted 随 nextCursor=null 置位）
            repo.assetsGateCalls[2].gate.complete(
                AssetPageResult(items = listOf(asset("n1"), asset("n2")), nextCursor = null, totalMatched = 2),
            )
            advanceUntilIdle()
            assertEquals(listOf("n1", "n2"), viewModel.uiState.value.cos.items.map { it.id })
            assertNull(viewModel.uiState.value.cos.nextCursor)
            assertTrue(viewModel.uiState.value.cos.exhausted)
            assertFalse(viewModel.uiState.value.cos.isLoading)
        }

    @Test
    fun `重置筛选恢复COS推荐 - 旧资产列表迟到不能污染新推荐`() =
        runTest(mainDispatcherRule.testDispatcher) {
            val repo = FakeMediaRepository().apply {
                assetsGated = true
                cosRecommendationsGated = true
            }
            val viewModel = viewModel(repo)
            advanceUntilIdle()
            viewModel.updatePanelDraft(AlbumPanelDraft(sort = AssetSort.VIEW_COUNT))
            viewModel.applyPanelDraft()
            advanceUntilIdle()
            assertEquals(1, repo.assetsGateCalls.size)
            viewModel.resetPanelDraft()
            advanceUntilIdle()
            assertTrue(viewModel.uiState.value.usesCosRecommendation)
            assertEquals(AlbumPanelDraft(), viewModel.uiState.value.cosFilter)
            assertFalse(viewModel.uiState.value.filterPanel.visible)
            assertEquals(listOf(1L), repo.cosRecommendationsCalls)
            repo.assetsGateCalls[0].gate.complete(
                AssetPageResult(items = listOf(asset("stale")), nextCursor = null, totalMatched = 1),
            )
            advanceUntilIdle()
            assertTrue(viewModel.uiState.value.cos.items.isEmpty())
            assertTrue(viewModel.uiState.value.cosRecommendation.isLoading)
            repo.cosRecommendationGates[0].complete(listOf(asset("default")))
            advanceUntilIdle()
            assertEquals(listOf("default"), viewModel.uiState.value.cosRecommendation.pulled.map { it.id })
            assertFalse(viewModel.uiState.value.cosRecommendation.isLoading)
        }

    @Test
    fun `默认COS与常规推荐隔离 - 切回不重拉下拉换seed且同序不报已是最新`() =
        runTest(mainDispatcherRule.testDispatcher) {
            val repo = FakeMediaRepository().apply {
                recommendationsResult = listOf(asset("regular"))
                cosRecommendationsResult = listOf(asset("cos"))
            }
            val viewModel = viewModel(repo)
            advanceUntilIdle()
            viewModel.switchTab(HomeTab.COS)
            advanceUntilIdle()
            assertTrue(repo.assetsCalls.isEmpty())
            assertEquals(listOf("cos"), viewModel.uiState.value.cosRecommendation.pulled.map { it.id })
            assertEquals(listOf("regular"), viewModel.uiState.value.recommend.pulled.map { it.id })
            viewModel.switchTab(HomeTab.RECOMMEND)
            viewModel.switchTab(HomeTab.COS)
            advanceUntilIdle()
            assertEquals(listOf(1L), repo.cosRecommendationsCalls)
            viewModel.refresh()
            runCurrent()
            assertEquals(listOf(1L, 2L), repo.cosRecommendationsCalls)
            assertNull(viewModel.uiState.value.infoMessage)
            assertFalse(viewModel.uiState.value.cosRecommendation.isRefreshing)
        }

    @Test
    fun `COS推荐刷新后旧响应丢弃 - 再切筛选也不会被旧推荐覆盖`() =
        runTest(mainDispatcherRule.testDispatcher) {
            val repo = FakeMediaRepository().apply { cosRecommendationsGated = true }
            val viewModel = viewModel(repo)
            advanceUntilIdle()
            viewModel.switchTab(HomeTab.COS)
            runCurrent()
            viewModel.refresh()
            runCurrent()
            repo.cosRecommendationGates[0].complete(listOf(asset("stale")))
            runCurrent()
            assertTrue(viewModel.uiState.value.cosRecommendation.pulled.isEmpty())
            assertTrue(viewModel.uiState.value.cosRecommendation.isRefreshing)
            viewModel.updatePanelDraft(AlbumPanelDraft(sort = AssetSort.NAME))
            viewModel.applyPanelDraft()
            runCurrent()
            repo.cosRecommendationGates[1].complete(listOf(asset("also-stale")))
            advanceUntilIdle()
            assertFalse(viewModel.uiState.value.usesCosRecommendation)
            assertTrue(viewModel.uiState.value.cosRecommendation.pulled.isEmpty())
            assertEquals(AssetSort.NAME, repo.assetsCalls.last().sort)
        }

    @Test
    fun `刷新其他分区作废在途COS - 切回重新加载不复用旧响应`() =
        runTest(mainDispatcherRule.testDispatcher) {
            val repo = FakeMediaRepository().apply { cosRecommendationsGated = true }
            val viewModel = viewModel(repo)
            advanceUntilIdle()
            viewModel.switchTab(HomeTab.COS)
            runCurrent()
            viewModel.switchTab(HomeTab.RECOMMEND)
            viewModel.refresh()
            runCurrent()
            repo.cosRecommendationGates[0].complete(listOf(asset("stale")))
            runCurrent()
            assertFalse(viewModel.uiState.value.cosRecommendation.loaded)
            assertFalse(viewModel.uiState.value.cosRecommendation.isLoading)
            viewModel.switchTab(HomeTab.COS)
            runCurrent()
            assertEquals(2, repo.cosRecommendationGates.size)
            repo.cosRecommendationGates[1].complete(listOf(asset("fresh")))
            advanceUntilIdle()
            assertEquals(listOf("fresh"), viewModel.uiState.value.cosRecommendation.pulled.map { it.id })
        }

    @Test
    fun `COS推荐分批揭示并触底换轮 - 全重复有界停止且详情只含可见COS`() =
        runTest(mainDispatcherRule.testDispatcher) {
            val repo = FakeMediaRepository().apply {
                cosRecommendationsResult = (0 until RecommendPaging.BATCH_SIZE + 1).map { asset("cos-$it") }
            }
            val index = MediaBatchIndex()
            val viewModel = HomeViewModel(repo, FakeGridPrefsRepository(), index,
                LikeMutationTracker(DataFreshnessSignal()), stubReadinessProbe(true), NoopPrefetchThrottle,
                object : AssetOrigUrlResolver { override suspend fun origUrl(assetId: String): String? = null })
            advanceUntilIdle()
            viewModel.clockMs = { 1000L }
            viewModel.switchTab(HomeTab.COS)
            advanceUntilIdle()
            assertEquals(RecommendPaging.BATCH_SIZE, viewModel.uiState.value.cosRecommendation.revealed)
            viewModel.enterDetail("cos-0")
            assertEquals(RecommendPaging.BATCH_SIZE, index.size())
            viewModel.clockMs = { 1000L + HomeViewModel.SENTINEL_SUPPRESS_AFTER_TAB_SWITCH_MS }
            viewModel.onNearBottom()
            advanceUntilIdle()
            assertEquals(repo.cosRecommendationsResult.size, viewModel.uiState.value.cosRecommendation.revealed)
            viewModel.onNearBottom()
            advanceUntilIdle()
            assertTrue(viewModel.uiState.value.cosRecommendation.exhausted)
            assertEquals(1 + HomeViewModel.MAX_EMPTY_SEED_ROUNDS, repo.cosRecommendationsCalls.size)
            assertEquals(repo.cosRecommendationsResult.size, viewModel.uiState.value.cosRecommendation.pulled.size)
            assertTrue(repo.assetsCalls.isEmpty())
        }

    // ---------- 首屏失败静默自动重试（2026-09-17 用户反馈「每次进入首页都闪加载失败」） ----------
    // 行为锁定：首屏路径失败且有重试预算=静默（不亮横幅、保持加载/空白态）；预算耗尽=亮真
    // 错误；用户主动刷新失败=立即亮牌、成功后清牌。修的是 77435fb「失败即亮横幅+自愈不清牌」。

    @Test
    fun `首屏首枪失败静默重试 - 不亮错误横幅，重试成功内容落地横幅保持空`() =
        runTest(mainDispatcherRule.testDispatcher) {
            val repo = FakeMediaRepository().apply {
                recommendationsFailFirstN = 1 // 首枪失败（冷启动服务端未就绪的确定性失败），退避后重试成功
                recommendationsResult = listOf(asset("r1"))
            }
            val viewModel = viewModel(repo)

            // 只推进到首枪失败落地（重试还在退避中——首档 300ms，不推进虚拟时间）
            runCurrent()
            assertFalse(viewModel.uiState.value.recommend.loaded)
            assertFalse(viewModel.uiState.value.recommend.isLoading) // 退避间隙，非在途
            assertNull(viewModel.uiState.value.errorMessage) // 静默：不闪「加载失败请下拉重试」

            // 退避到期自动重试：成功自愈，横幅全程未出现
            advanceUntilIdle()
            assertTrue(viewModel.uiState.value.recommend.loaded)
            assertEquals(listOf("r1"), viewModel.uiState.value.recommend.pulled.map { it.id })
            assertNull(viewModel.uiState.value.errorMessage)
            assertEquals(2, repo.recommendationsCalls.size) // 初次 + 重试一次，无多余请求
        }

    @Test
    fun `首屏重试预算耗尽 - 连续失败达上限后亮真错误横幅且不再多发请求`() =
        runTest(mainDispatcherRule.testDispatcher) {
            val repo = FakeMediaRepository().apply { recommendationsFailFirstN = 99 } // 恒失败=真故障
            val viewModel = viewModel(repo)
            advanceUntilIdle()

            // 上限封顶：初次 + INITIAL_RETRY_MAX 次退避重试，防无限循环
            assertEquals(1 + HomeViewModel.INITIAL_RETRY_MAX, repo.recommendationsCalls.size)
            // 真失败必须有反馈：预算耗尽才亮横幅（不再被自动重试掩盖）
            assertEquals(LIST_LOAD_FAILED_MESSAGE, viewModel.uiState.value.errorMessage)
        }

    @Test
    fun `刷新失败即时亮横幅再刷新成功清横幅 - 主动动作反馈与陈旧牌清理`() =
        runTest(mainDispatcherRule.testDispatcher) {
            val repo = FakeMediaRepository().apply { recommendationsResult = listOf(asset("r1")) }
            val viewModel = viewModel(repo)
            advanceUntilIdle()
            assertTrue(viewModel.uiState.value.recommend.loaded)

            // 用户主动下拉刷新失败（已 loaded，不走首屏静默）：立即亮牌
            repo.recommendationsFailFirstN = 1
            viewModel.refresh()
            advanceUntilIdle()
            assertEquals(LIST_LOAD_FAILED_MESSAGE, viewModel.uiState.value.errorMessage)
            assertTrue(viewModel.uiState.value.recommend.loaded) // 刷新失败不清已加载数据
            assertEquals(listOf("r1"), viewModel.uiState.value.recommend.pulled.map { it.id })

            // 再刷新成功：横幅清除（失败反馈不残留成假错误）
            viewModel.refresh()
            advanceUntilIdle()
            assertNull(viewModel.uiState.value.errorMessage)
            assertTrue(viewModel.uiState.value.recommend.loaded)
        }

    // ---------- 探针接线（2026-09-18 单机形态冷启动）：init 先 awaitReady 再首拉 ----------

    @Test
    fun `探针就绪后首屏照常发起并落地 - 探针只等服务端不吞首拉`() =
        runTest(mainDispatcherRule.testDispatcher) {
            val repo = FakeMediaRepository().apply { recommendationsResult = listOf(asset("r1")) }
            val viewModel = viewModel(repo, probe = stubReadinessProbe(ready = true))
            advanceUntilIdle()
            // 探针只负责「等服务端起来」：就绪（或超时）后首拉必须照常发出并落地，
            // 失败反馈链路（静默重试→预算耗尽亮横幅）不被探针截断
            assertEquals(listOf(1L), repo.recommendationsCalls)
            assertTrue(viewModel.uiState.value.recommend.loaded)
            assertNull(viewModel.uiState.value.errorMessage)
        }

    @Test
    fun `探针未就绪也照常发起首屏 - awaitReady false 不阻塞首拉照常落地`() =
        runTest(mainDispatcherRule.testDispatcher) {
            // ready=false 替身：未配置地址 → awaitReady 走 pollUntilReady 首行短路返回 false
            //（探针哨兵修复后此分支才可经真实探针触发），验证调用方契约「false 照常发起」
            val repo = FakeMediaRepository().apply { recommendationsResult = listOf(asset("r1")) }
            val viewModel = viewModel(repo, probe = stubReadinessProbe(ready = false))
            advanceUntilIdle()
            // 探针超时/未配置不吞首拉：业务请求照发，落地路径与就绪场景完全一致
            assertEquals(listOf(1L), repo.recommendationsCalls)
            assertTrue(viewModel.uiState.value.recommend.loaded)
            assertNull(viewModel.uiState.value.errorMessage)
        }

    @Test
    fun `筛选面板标签候选按中文拼音与数字自然序排列 新建后重排 点选不重排`() =
        runTest(mainDispatcherRule.testDispatcher) {
            val repo = FakeMediaRepository().apply {
                tagsStore += listOf(
                    TagSummary(id = "t-blue", name = "蓝色"),
                    TagSummary(id = "t-10", name = "标签10"),
                    TagSummary(id = "t-2", name = "标签2"),
                    TagSummary(id = "t-white", name = "白色"),
                )
            }
            val viewModel = viewModel(repo)
            advanceUntilIdle()

            viewModel.openFilterSheet()
            advanceUntilIdle()
            assertEquals(
                listOf("白色", "标签2", "标签10", "蓝色"),
                viewModel.uiState.value.filterPanel.tags.map { it.name },
            )

            // 点选标签只更新草稿，不重排候选池
            viewModel.updatePanelDraft(AlbumPanelDraft(tagIds = listOf("t-blue")))
            assertEquals(
                listOf("白色", "标签2", "标签10", "蓝色"),
                viewModel.uiState.value.filterPanel.tags.map { it.name },
            )

            // 新建标签后重新按拼音 + 数字自然序排列
            viewModel.addTag("标签1")
            advanceUntilIdle()
            assertEquals(
                listOf("白色", "标签1", "标签2", "标签10", "蓝色"),
                viewModel.uiState.value.filterPanel.tags.map { it.name },
            )
        }
}
