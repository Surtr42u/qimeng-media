package media.qimeng.app.feature.search

import androidx.lifecycle.ViewModel
import androidx.lifecycle.viewModelScope
import dagger.hilt.android.lifecycle.HiltViewModel
import javax.inject.Inject
import media.qimeng.app.core.data.util.runSuspendCatching
import kotlinx.coroutines.Job
import kotlinx.coroutines.delay
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.flow.asStateFlow
import kotlinx.coroutines.flow.launchIn
import kotlinx.coroutines.flow.onEach
import kotlinx.coroutines.launch
import media.qimeng.app.core.data.repository.AssetOrigUrlResolver
import media.qimeng.app.core.data.repository.MediaBatchIndex
import media.qimeng.app.core.data.repository.MediaRepository
import media.qimeng.app.core.data.repository.SearchHistoryRepository
import media.qimeng.app.core.model.APPEND_RETRY_DELAYS_MS
import media.qimeng.app.core.model.AssetQuery
import media.qimeng.app.core.model.LIST_PAGE_SIZE
import media.qimeng.app.core.model.MediaAsset
import media.qimeng.app.core.model.MediaKind
import media.qimeng.app.core.model.NameSuggestion
import media.qimeng.app.core.model.Zone
import media.qimeng.app.core.model.sortedShortestFirst

/** 搜索页三态（旧版实录 search_entry/suggest/results：入口 / 建议 / 结果） */
enum class SearchPhase { EMPTY, SUGGEST, RESULT }

/**
 * 搜索结果媒体类型筛选档位（对齐 Web SearchPage 的 TYPE_TO_MEDIA 及 B 站类型选项）：
 * 综合（全部类型，mediaType=null）/ 视频 / 动图 / 图片
 */
enum class SearchMediaType(val kind: MediaKind?) {
    ALL(null),
    VIDEO(MediaKind.VIDEO),
    ANIMATED_IMAGE(MediaKind.ANIMATED_IMAGE),
    IMAGE(MediaKind.IMAGE),
}

data class SearchUiState(
    val phase: SearchPhase = SearchPhase.EMPTY,
    val query: String = "",
    /** 入口态的推荐搜索词（q 空 + recommend=true，上限 [SearchViewModel.RECOMMEND_WORDS_LIMIT]，保留服务端智能加权与多维交错顺序） */
    val recommendWords: List<NameSuggestion> = emptyList(),
    /** 推荐搜索词是否正在刷新（「换一批」防连点与弱态提示） */
    val isRefreshingRecommend: Boolean = false,
    /** 搜索历史（客户端 DataStore，≤20 条去重最新在前） */
    val history: List<String> = emptyList(),
    /** 建议列表（从短到长 + 右侧类型徽标） */
    val suggestions: List<NameSuggestion> = emptyList(),
    val submittedQuery: String = "",
    val items: List<MediaAsset> = emptyList(),
    val nextCursor: String? = null,
    /**
     * 服务端按设备本地日历日聚合的精确计数（协议 GET /assets dateCounts=true，
     * 2026-10-10 加；key=yyyy-MM-dd）。搜索结果日期组头「今天 N 项」据此显示
     * 真实总数，不再随分页滚动跳增（口径与 AlbumUiState.dateCounts 同源）。
     */
    val dateCounts: Map<String, Int> = emptyMap(),
    val isLoading: Boolean = false,
    val errorMessage: String? = null,
    /** 列表加载成功结束信号（问题A 哨兵哑火修复，2026-09-28；语义见 AlbumViewModel.AlbumUiState.reloadTick） */
    val reloadTick: Int = 0,
    /**
     * 深链标记（修复E，2026-09-14）：携词跳转（SearchScreen 的 LaunchedEffect(initialQuery)
     * 经 [submitFromDeepLink]）置位。UI 返回分发据此三分支——深链结果态（词未变）返回直接
     * 退页；手动搜索（[submit] 直调）不置位、清词回入口语义保留。置位后在 [handleBack]
     * 清词时一并清除（深链会话随返回终止；之后的手动搜索回归旧语义）。
     */
    val fromDeepLink: Boolean = false,
    /** 搜索结果媒体类型筛选（综合/视频/动图/图片，缺省综合=null，对齐 Web 与 B 站选项卡） */
    val selectedMediaType: SearchMediaType = SearchMediaType.ALL,
    /** 搜索结果内容分区（全部/常规/COS，缺省全部，对齐 Web SearchPage 与 DOMAIN_RULES §6） */
    val selectedZone: Zone = Zone.ALL,
)

/**
 * 搜索页 ViewModel（M4-2A-B4 对齐旧版三态，实录 search_entry/suggest/results 逐字口径）：
 * 补全防抖 + 历史记录 + 结果分页 + 类型与分区选项（对齐 Web SearchPage 与 B 站选项栏）。
 * 分区三态（DOMAIN_RULES §6）：常规=不传（默认排除 COS）、COS=cosOnly、全部=includeCos。
 * 媒体类型四档：综合（不传）/视频/动图/图片。
 * 返回链镜像旧版 [handleBack]（系统返回与左上箭头同链）；「点搜索栏」是另一条路径
 * （词保留回建议态），由 [backToSuggest] 承接。
 */
@HiltViewModel
class SearchViewModel @Inject constructor(
    private val mediaRepository: MediaRepository,
    private val searchHistoryRepository: SearchHistoryRepository,
    private val batchIndex: MediaBatchIndex,
    val origUrlResolver: AssetOrigUrlResolver,
) : ViewModel() {

    private val _uiState = MutableStateFlow(SearchUiState())
    val uiState: StateFlow<SearchUiState> = _uiState.asStateFlow()

    private var suggestJob: Job? = null
    private var recommendJob: Job? = null
    private var recommendGeneration = 0

    /**
     * 结果代际号：查询变化（submit）即递增。弱网下仓库响应可能乱序归位（与相册页同族缺陷，
     * 2026-09-06 审查清偿补齐），请求发起时快照代际、响应落地前校验——旧代响应（含失败）
     * 一律丢弃，不再覆盖新查询态。读写都在 Main（viewModelScope 与状态更新同线程），无需原子类。
     */
    private var queryGeneration = 0

    /**
     * 结果网格列数（页内存态，不持久化）。按旧仓库源码判读（B4-round1 P2-1）：搜索页
     * PinchZoomHelper.setup 未传 onColumnsChanged（SearchFragment L240，对比相册/作者页均传）
     * → 列数从不落盘；columnsRef = ColumnsRef(3)（L90）每次进搜索页重置 3 列起步。
     * Compose 侧每次进入搜索路由=新 VM 实例，自然获得同样的「进页重置」。
     */
    private val _gridColumns = MutableStateFlow(SEARCH_DEFAULT_COLUMNS)
    val gridColumns: StateFlow<Int> = _gridColumns.asStateFlow()

    /** 双指缩放期间的瞬时列数（null=无进行中手势，展示 [gridColumns]；步进不直接改已提交值） */
    private val _pinchColumns = MutableStateFlow<Int?>(null)
    val pinchColumns: StateFlow<Int?> = _pinchColumns.asStateFlow()

    init {
        loadRecommendWords()
        searchHistoryRepository.history
            .onEach { words -> _uiState.value = _uiState.value.copy(history = words) }
            .launchIn(viewModelScope)
    }

    /** 输入变化：空→入口态；非空→建议态（防抖拉建议；结果态直接改词=旧版 TextWatcher 语义切回建议态） */
    fun onQueryChange(query: String) {
        _uiState.value = _uiState.value.copy(query = query)
        suggestJob?.cancel()
        if (query.isBlank()) {
            _uiState.value = _uiState.value.copy(phase = SearchPhase.EMPTY, suggestions = emptyList())
            return
        }
        if (_uiState.value.phase != SearchPhase.SUGGEST) {
            _uiState.value = _uiState.value.copy(phase = SearchPhase.SUGGEST)
        }
        suggestJob = viewModelScope.launch {
            delay(SUGGEST_DEBOUNCE_MS)
            runSuspendCatching {
                mediaRepository.suggestions(q = query.trim(), limit = SUGGEST_LIMIT, recommend = false)
            }.onSuccess { list ->
                // 只在仍处于建议态且词条未变时回填（防竞态旧词覆盖新词）
                val current = _uiState.value
                if (current.phase != SearchPhase.RESULT && current.query.trim() == query.trim()) {
                    _uiState.value = current.copy(suggestions = list.sortedShortestFirst())
                }
            }
        }
    }

    /** 提交搜索（按钮/IME/词丸/建议行共用）：记历史 + 切结果态 + 重置筛选为全部/综合 + 拉第一页；空词不生效 */
    fun submit(rawQuery: String) {
        val query = rawQuery.trim()
        if (query.isEmpty()) return
        suggestJob?.cancel()
        queryGeneration += 1 // 新查询=新代际：在途旧查询响应一律作废
        _uiState.value = _uiState.value.copy(
            query = query,
            submittedQuery = query,
            phase = SearchPhase.RESULT,
            suggestions = emptyList(), // 结果态只展示网格；回建议态时按词重拉
            selectedZone = Zone.ALL,
            selectedMediaType = SearchMediaType.ALL,
            // 换词立即清空旧结果/游标/日期计数：旧词结果不得伪装成新词结果
            // （在途旧请求由 queryGeneration 丢弃；2026-11-07 搜索语义需求）
            items = emptyList(),
            nextCursor = null,
            dateCounts = emptyMap(),
        )
        viewModelScope.launch { searchHistoryRepository.record(query) }
        loadItems(cursor = null, append = false)
    }

    /** 切换内容分区（全部/常规/COS；对齐 Web 分区逻辑与 DOMAIN_RULES §6） */
    fun selectZone(zone: Zone) {
        val current = _uiState.value
        if (current.selectedZone == zone || current.phase != SearchPhase.RESULT) return
        queryGeneration += 1
        _uiState.value = current.copy(
            selectedZone = zone,
            items = emptyList(),
            nextCursor = null,
        )
        loadItems(cursor = null, append = false)
    }

    /** 切换媒体类型（综合/视频/动图/图片；对齐 Web SearchPage 与 B 站选项卡） */
    fun selectMediaType(mediaType: SearchMediaType) {
        val current = _uiState.value
        if (current.selectedMediaType == mediaType || current.phase != SearchPhase.RESULT) return
        queryGeneration += 1
        _uiState.value = current.copy(
            selectedMediaType = mediaType,
            items = emptyList(),
            nextCursor = null,
        )
        loadItems(cursor = null, append = false)
    }

    /**
     * 深链携词提交（修复E，2026-09-14；提交点=SearchScreen 的 LaunchedEffect(initialQuery)，
     * 不与按钮/IME/词丸共用的 [submit] 混线）：置深链标记后按词提交。
     * 依据=用户反馈「标签深链搜索页返回多一层」+旧版搜索是常驻 tab（清词回入口即回到 tab
     * 本体）、新版是覆盖页——深链进页被清词后只剩一个空搜索页，返回再「回入口态」毫无意义，
     * 应直接退页；手动搜索的清词回入口语义保留（=旧版逐字）。
     */
    fun submitFromDeepLink(rawQuery: String) {
        _uiState.value = _uiState.value.copy(fromDeepLink = true)
        submit(rawQuery)
    }

    /**
     * 返回（系统返回 + 左上箭头共用，镜像旧版 handleBack，SearchFragment L253-270）：
     * 结果/建议态一律清词回入口态（旧版 showState(STATE_EMPTY) 前无条件 setText("")）
     * 并重拉推荐词；结果残留（submittedQuery/items/nextCursor/筛选）一并清空，回 pristine 入口；
     * 入口态不动作——退页由 UI 层调 onBack（壳层 popBackStack）承接。
     * 修复E：深链标记在此一并清除——清词回入口=深链会话终止（UI 三分支在深链结果态已
     * 直接退页、不会走到本方法的深链场景，能走到即用户已改词/手动操作），之后的手动搜索
     * 回归旧语义。
     */
    fun handleBack() {
        val current = _uiState.value
        if (current.phase == SearchPhase.EMPTY) return
        suggestJob?.cancel()
        queryGeneration++ // 离开结果态后旧结果/重试也失去写回资格
        _uiState.value = current.copy(
            isLoading = false,
            phase = SearchPhase.EMPTY,
            query = "",
            suggestions = emptyList(),
            submittedQuery = "",
            items = emptyList(),
            nextCursor = null,
            fromDeepLink = false,
            selectedZone = Zone.ALL,
            selectedMediaType = SearchMediaType.ALL,
        )
        loadRecommendWords()
    }

    /**
     * 结果态「点搜索栏」回建议态（词保留可改；GUIDE_UI §搜索页「结果状态下点击搜索栏：
     * 切回补全状态」=点击路径，非返回键路径——返回键一律走 [handleBack] 清词）
     */
    fun backToSuggest() {
        val current = _uiState.value
        if (current.phase != SearchPhase.RESULT) return
        _uiState.value = current.copy(phase = if (current.query.isBlank()) SearchPhase.EMPTY else SearchPhase.SUGGEST)
        if (current.query.isNotBlank()) onQueryChange(current.query)
    }

    fun onNearBottom() {
        val state = _uiState.value
        if (state.isLoading || state.nextCursor == null) return
        loadItems(state.nextCursor, append = true)
    }

    /**
     * 进详情前的批次上下文写入（RES R3 补齐 N1 范式，清偿 SearchScreen D3 注释挂账）：
     * 「已加载 = 当前显示清单」口径——结果态 items（含翻页追加件，显示顺序）即整页显示，
     * 快照式整体替换 [MediaBatchIndex.ids]，详情页据此得「i / N」序号与滑动切换
     * （调用点在 SearchScreen 卡片点击，先写批次再交壳层导航；空态/建议态点不到卡片，
     * items 恒空表=空批次语义，无需按 phase 分支）。
     */
    fun enterDetail(assetId: String) {
        batchIndex.ids = _uiState.value.items.map { it.id }
    }

    fun clearHistory() {
        viewModelScope.launch { searchHistoryRepository.clear() }
    }

    fun clearError() {
        _uiState.value = _uiState.value.copy(errorMessage = null)
    }

    /** 双指缩放步进（delta=±1：放大减列、缩小加列），clamp 2..5（GUIDE_UI §搜索页「双指缩放列数 2-5 列」） */
    fun adjustColumnsLive(delta: Int) {
        val current = _pinchColumns.value ?: _gridColumns.value
        _pinchColumns.value = (current + delta).coerceIn(SEARCH_MIN_COLUMNS, SEARCH_MAX_COLUMNS)
    }

    /** 手势结束：瞬时列数落为本页内存态（仅本页生效；搜索列数不持久化，依据见 [gridColumns] KDoc） */
    fun commitPinchColumns() {
        val target = _pinchColumns.value ?: return
        _pinchColumns.value = null
        _gridColumns.value = target
    }

    /** 刷新入口态推荐搜索词（「换一批」按钮；取消在途旧请求，防乱序覆盖） */
    fun refreshRecommendWords() {
        loadRecommendWords()
    }

    private fun loadRecommendWords() {
        recommendJob?.cancel()
        val gen = ++recommendGeneration
        _uiState.value = _uiState.value.copy(isRefreshingRecommend = true)
        recommendJob = viewModelScope.launch {
            try {
                runSuspendCatching {
                    mediaRepository.suggestions(
                        q = "",
                        limit = RECOMMEND_WORDS_LIMIT,
                        recommend = true,
                    )
                }.onSuccess { list ->
                    // 保留服务端智能加权与多维交错排序，不在客户端按字数重排
                    if (gen == recommendGeneration) {
                        _uiState.value = _uiState.value.copy(recommendWords = list)
                    }
                }
            } finally {
                if (gen == recommendGeneration) {
                    _uiState.value = _uiState.value.copy(isRefreshingRecommend = false)
                }
            }
        }
    }

    private fun loadItems(cursor: String?, append: Boolean) {
        val state = _uiState.value
        // 防重语义（与代际防乱序正交）：翻页在途时丢弃重复触发（问题A 2026-09-28 起翻页失败
        // 有自动重试，在途窗口含退避等待）；提交重载不受 isLoading 拦截——在途的是旧代请求，
        // 其响应会被代际校验丢弃
        if (append && state.isLoading) return
        val gen = queryGeneration
        _uiState.value = state.copy(isLoading = true)
        viewModelScope.launch {
            try {
                var retryAttempt = 0
                while (true) {
                    // 分区三态（DOMAIN_RULES §6）：常规=不传（服务端默认排除 COS）、
                    // COS=cosOnly、全部=includeCos；服务端 cosOnly 优先于 includeCos
                    val (includeCos, cosOnly) = when (state.selectedZone) {
                        Zone.ALL -> true to null
                        Zone.REGULAR -> null to null
                        Zone.COS -> null to true
                    }
                    val page = runSuspendCatching {
                        mediaRepository.assets(
                            AssetQuery(
                                cursor = cursor,
                                limit = LIST_PAGE_SIZE,
                                includeCos = includeCos,
                                cosOnly = cosOnly,
                                mediaType = state.selectedMediaType.kind,
                                q = state.submittedQuery,
                                // 日期组头精确计数（服务端仅首屏计算，翻页传了也忽略）
                                dateCounts = true,
                            ),
                        )
                    }.getOrElse {
                        if (gen != queryGeneration) return@launch // 旧代失败不污染新查询态
                        // 翻页失败自动重试（问题A 2026-09-28，范围/取舍见 APPEND_RETRY_DELAYS_MS KDoc；
                        // 重试期间 isLoading 保持 true 不阻塞提交重载（代际绕过拦截），同 AlbumViewModel）
                        if (append && retryAttempt < APPEND_RETRY_DELAYS_MS.size) {
                            delay(APPEND_RETRY_DELAYS_MS[retryAttempt])
                            retryAttempt++
                            if (gen != queryGeneration) return@launch // 退避期间新查询已接管，弃残局
                            continue
                        }
                        _uiState.value = _uiState.value.copy(
                            isLoading = false,
                            errorMessage = LOAD_FAILED_MESSAGE,
                        )
                        return@launch
                    }
                    if (gen != queryGeneration) return@launch // 旧代迟到响应，丢弃
                    _uiState.value = _uiState.value.copy(
                        items = if (append) _uiState.value.items + page.items else page.items,
                        nextCursor = page.nextCursor,
                        // dateCounts 仅首屏返回，翻页继承首屏分桶（服务端忽略翻页请求的同名参数）
                        dateCounts = if (append) _uiState.value.dateCounts else page.dateCounts,
                        isLoading = false,
                        // 问题A：成功结束 bump 哨兵重评估信号（KDoc 见 SearchUiState.reloadTick）
                        reloadTick = _uiState.value.reloadTick + 1,
                    )
                    return@launch
                }
            } finally {
                if (gen == queryGeneration) _uiState.value = _uiState.value.copy(isLoading = false)
            }
        }
    }

    companion object {
        /** 补全防抖（输入停顿 300ms 才出网；调度常量具名化） */
        const val SUGGEST_DEBOUNCE_MS = 300L

        /** 补全词条数上限（输入联想 q 非空、recommend=false；协议 limit 缺省 10） */
        const val SUGGEST_LIMIT = 10

        /** 空态推荐搜索词条数上限（q 空 + recommend=true；适度丰富推荐维度与「换一批」内容） */
        const val RECOMMEND_WORDS_LIMIT = 16

        // 分页大小不再本地定义：共享常量 core/model LIST_PAGE_SIZE（协议 /assets
        // 缺省 60，2026-09-07 审查 P3 与相册/收藏/历史同款单源）。

        /** 结果网格缺省列数（旧版 columnsRef = ColumnsRef(3)：每次进搜索页重置 3 列起步，SearchFragment L90） */
        const val SEARCH_DEFAULT_COLUMNS = 3

        /** 列数 clamp 下/上界（GUIDE_UI §搜索页「支持双指缩放列数 2-5 列」） */
        const val SEARCH_MIN_COLUMNS = 2
        const val SEARCH_MAX_COLUMNS = 5

        /** 搜索页无下拉刷新，失败文案与列表页通用款不同（「请重试」非「请下拉重试」），保留本地 */
        private const val LOAD_FAILED_MESSAGE = "加载失败，请重试"
    }
}
