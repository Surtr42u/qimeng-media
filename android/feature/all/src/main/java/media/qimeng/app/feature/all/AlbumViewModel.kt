package media.qimeng.app.feature.all

import androidx.lifecycle.ViewModel
import androidx.lifecycle.viewModelScope
import dagger.hilt.android.lifecycle.HiltViewModel
import javax.inject.Inject
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.CoroutineDispatcher
import kotlinx.coroutines.CoroutineStart
import kotlinx.coroutines.Deferred
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.ExperimentalCoroutinesApi
import kotlinx.coroutines.Job
import kotlinx.coroutines.async
import kotlinx.coroutines.delay
import kotlinx.coroutines.flow.Flow
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.SharingStarted
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.flow.asStateFlow
import kotlinx.coroutines.flow.distinctUntilChanged
import kotlinx.coroutines.flow.flow
import kotlinx.coroutines.flow.flowOn
import kotlinx.coroutines.flow.map
import kotlinx.coroutines.flow.mapLatest
import kotlinx.coroutines.flow.stateIn
import kotlinx.coroutines.flow.update
import kotlinx.coroutines.launch
import media.qimeng.app.core.data.repository.AuthorRepository
import media.qimeng.app.core.data.repository.DataStoreGridPrefsRepository
import media.qimeng.app.core.data.repository.GridPrefsRepository
import media.qimeng.app.core.data.repository.MediaBatchIndex
import media.qimeng.app.core.data.repository.MediaRepository
import media.qimeng.app.core.data.repository.UploadRepository
import media.qimeng.app.core.data.repository.AssetOrigUrlResolver
import media.qimeng.app.core.data.repository.TagHasChildrenException
import media.qimeng.app.core.data.repository.TagNameConflictException
import media.qimeng.app.core.data.prefetch.ThumbnailPrefetchThrottle
import media.qimeng.app.core.model.AUTHOR_SUGGEST_DEBOUNCE_MS
import media.qimeng.app.core.model.AlbumDim
import media.qimeng.app.core.model.AlbumFilter
import media.qimeng.app.core.model.AlbumFilterState
import media.qimeng.app.core.model.AlbumPanelDraft
import media.qimeng.app.core.model.APPEND_RETRY_DELAYS_MS
import media.qimeng.app.core.model.AuthorSuggestion
import media.qimeng.app.core.model.FacetOption
import media.qimeng.app.core.model.FacetParamKind
import media.qimeng.app.core.model.FacetsQuery
import media.qimeng.app.core.model.FacetsResult
import media.qimeng.app.core.model.FilterPanelUiState
import media.qimeng.app.core.model.FourDimPills
import media.qimeng.app.core.model.GridSection
import media.qimeng.app.core.model.LIST_LOAD_FAILED_MESSAGE
import media.qimeng.app.core.model.LIST_PAGE_SIZE
import media.qimeng.app.core.model.MediaAsset
import media.qimeng.app.core.model.MediaKind
import media.qimeng.app.core.model.PARTITION_KEY_ALL
import media.qimeng.app.core.model.PanelFeedback
import media.qimeng.app.core.model.PendingTagDelete
import media.qimeng.app.core.model.RankingPeriod
import media.qimeng.app.core.model.TagDeleteChildPolicy
import media.qimeng.app.core.model.TagScope
import media.qimeng.app.core.model.TagSummary
import media.qimeng.app.core.model.Zone
import media.qimeng.app.core.model.groupByAlbumDim
import media.qimeng.app.core.model.orderTagsByName
import media.qimeng.app.core.model.panelDraft
import media.qimeng.app.core.model.toRegularAuthorSeeds
import media.qimeng.app.core.model.withOtherBucketLast
import media.qimeng.app.core.model.withPanelDraft
import media.qimeng.app.core.ui.component.GridCell
import media.qimeng.app.core.ui.component.flattenGridCells

/** 相册页聚合状态（原「全部」页；2026-09-05 导航四化后为相册 Tab 内容） */
data class AlbumUiState(
    val filter: AlbumFilterState = AlbumFilterState(),
    val activeDim: AlbumDim = AlbumDim.PARTITION,
    val partitionOptions: List<FacetOption> = emptyList(),
    val authorOptions: List<FacetOption> = emptyList(),
    val characterOptions: List<FacetOption> = emptyList(),
    val typeOptions: List<FacetOption> = emptyList(),
    /** 「全部」胶囊计数（分区栏 all 桶 fileCount；Web 同口径） */
    val totalForAllPill: Int? = null,
    val items: List<MediaAsset> = emptyList(),
    val nextCursor: String? = null,
    val totalMatched: Int? = null,
    /**
     * 服务端按设备本地日历日聚合的精确计数（协议 GET /assets dateCounts=true；
     * key=yyyy-MM-dd，口径见 core:model localDayKey）。日期分组（分区/类型维）
     * 的组头「今天 N 项」据此显示真实总数——分页只加载前若干条时不再拿已加载
     * 条数冒充（2026-10-09 真机实测的「数字随滚动跳增」缺陷，修复D-1 只覆盖了
     * 作品/角色维，日期维当时无服务端数据源）。翻页不刷新（服务端仅首屏计算）。
     */
    val dateCounts: Map<String, Int> = emptyMap(),
    val isLoading: Boolean = false,
    val isRefreshing: Boolean = false,
    val errorMessage: String? = null,
    /** 列表加载成功结束信号（问题A 哨兵哑火修复，2026-09-28）：QimengMediaGrid 触底哨兵的
     *  重评估 key——翻页成功但新页为空（totalCount 不变）时哨兵不再哑火。失败不 bump：
     *  会与翻页自动重试叠加成无限锤击循环（语义详见 HomeViewModel.RecommendState.reloadTick） */
    val reloadTick: Int = 0,
    /** 多选模式状态 */
    val selectedAssetIds: Set<String> = emptySet(),
    val isSelectionMode: Boolean = false,
    /** 操作反馈通知文案（横幅展示） */
    val userNoticeMessage: String? = null,
)

/** 相册网格后台预计算产物（分组段 + 去重扁平化网格格 + 同步对齐的加载完成代次），消除主线程全量遍历与翻页哨兵抢跑。 */
data class AlbumGridContent(
    val sections: List<GridSection> = emptyList(),
    val cells: List<GridCell> = emptyList(),
    /** 与本快照严格同步的加载完成计数：避免主线程 state.reloadTick 先行递增而后台 cells 尚未就绪引发翻页抢跑。 */
    val reloadTick: Int = 0,
)

/** 参与相册分组计算的最小不可变切片（隔离选中态/加载态/面板开关抖动，防无效重算）。 */
internal data class AlbumGroupingInput(
    val items: List<MediaAsset>,
    val activeDim: AlbumDim,
    val authorOptions: List<FacetOption>,
    val characterOptions: List<FacetOption>,
    val dateCounts: Map<String, Int>,
    val selectedAuthors: Set<FacetOption>,
    val selectedCharacters: Set<FacetOption>,
)

/** 后台网格派生管线输入：将分组切片与 `reloadTick` 打包，保证 `cells` 与 `reloadTick` 按序原子对齐。 */
private data class AlbumGridPipelineInput(
    val grouping: AlbumGroupingInput,
    val reloadTick: Int,
)

/** 纯函数：按激活维执行 `groupByAlbumDim` + `flattenGridCells`（在后台线程运行）。 */
internal fun computeAlbumGridContent(
    input: AlbumGroupingInput,
    nowMs: Long,
): AlbumGridContent {
    if (input.items.isEmpty()) return AlbumGridContent()
    val facetCounts = when (input.activeDim) {
        AlbumDim.AUTHOR -> input.authorOptions.associate { it.name to it.fileCount }
        AlbumDim.CHARACTER -> FourDimPills.characterGroupCounts(
            characterOptions = input.characterOptions,
            selectedCharacters = input.selectedCharacters,
            hasExplicitAuthorSelection = input.selectedAuthors.isNotEmpty(),
        )
        else -> emptyMap()
    }
    val sections = input.items.groupByAlbumDim(
        dim = input.activeDim,
        nowMs = nowMs,
        facetCounts = facetCounts,
        dateCounts = input.dateCounts,
    )
    val cells = flattenGridCells(sections)
    return AlbumGridContent(sections = sections, cells = cells)
}

/**
 * 在 [computeDispatcher]（默认 `Dispatchers.Default`）上派生相册分组与扁平化网格单元：
 * - `distinctUntilChanged` 仅对参与分组的 7 字段或 `reloadTick` 变化触发下游（勾选/展开/加载态变化零开销）；
 * - 仅当 `AlbumGroupingInput` 真正变化时重算 `groupByAlbumDim + flattenGridCells`；纯 `reloadTick` 递增
 *   （如翻页返回空页的问题 A 场景）复用缓存的 `sections`/`cells` 并原子携带新 `reloadTick` 发射，杜绝翻页抢跑；
 * - `mapLatest` 在快速切维/连续翻页时自动取消过期计算，防止旧结果乱序覆盖新态。
 */
@OptIn(ExperimentalCoroutinesApi::class)
internal fun deriveAlbumGridContentFlow(
    uiState: StateFlow<AlbumUiState>,
    nowMs: Long,
    computeDispatcher: CoroutineDispatcher = Dispatchers.Default,
    onGroupComputed: (() -> Unit)? = null,
): Flow<AlbumGridContent> = flow {
    var cachedGrouping: AlbumGroupingInput? = null
    var cachedContent: AlbumGridContent? = null
    uiState
        .map { state ->
            AlbumGridPipelineInput(
                grouping = AlbumGroupingInput(
                    items = state.items,
                    activeDim = state.activeDim,
                    authorOptions = state.authorOptions,
                    characterOptions = state.characterOptions,
                    dateCounts = state.dateCounts,
                    selectedAuthors = state.filter.authors,
                    selectedCharacters = state.filter.characters,
                ),
                reloadTick = state.reloadTick,
            )
        }
        .distinctUntilChanged()
        .mapLatest { input ->
            val base = if (input.grouping == cachedGrouping && cachedContent != null) {
                cachedContent!!
            } else {
                onGroupComputed?.invoke()
                computeAlbumGridContent(input.grouping, nowMs).also { computed ->
                    cachedGrouping = input.grouping
                    cachedContent = computed
                }
            }
            base.copy(reloadTick = input.reloadTick)
        }
        .collect(::emit)
}.flowOn(computeDispatcher)

/** 批量关联作者抽屉状态 */
data class BatchAuthorUiState(
    val visible: Boolean = false,
    val authorQuery: String = "",
    val committedAuthor: AuthorSuggestion? = null,
    val suggestions: List<AuthorSuggestion> = emptyList(),
    val seeds: List<AuthorSuggestion> = emptyList(),
    val selectedSources: List<String> = emptyList(),
    val sourceOptions: List<String> = emptyList(),
    val isSaving: Boolean = false,
    val errorMessage: String? = null,
)

/**
 * 相册页 ViewModel：四维胶囊状态机（[AlbumFilter]，纯逻辑单测锁定）+
 * 四请求排自身候选（partition 恒显式传）+ cursor 分页 + 下拉刷新 +
 * 万能筛选面板草稿流（M4-2A-B3：打开拷贝/应用走 [applyFilter] 刷新链/
 * 重置=回默认+立即应用+关面板（旧版三合一口径）/标签增删）+
 * 多选模式与批量设置作者来源（自动写回 NAS TXT 片段）。
 * 面板状态类型（FilterPanelUiState/PanelFeedback）与查询展开（withPanelDraft）
 * 已收敛至 core/model 单源（任务Y Y4b，HomeViewModel 同范式互指）。
 */
@HiltViewModel
class AlbumViewModel @Inject constructor(
    private val mediaRepository: MediaRepository,
    private val gridPrefs: GridPrefsRepository,
    private val batchIndex: MediaBatchIndex,
    // 预取避让（问题B 下拉刷新响应慢修复，2026-09-28）：下拉刷新开始时让全库缩略图预取
    // 暂停抢带宽（窄接口，语义见 ThumbnailPrefetchThrottle KDoc）
    private val prefetchThrottle: ThumbnailPrefetchThrottle,
    val origUrlResolver: AssetOrigUrlResolver,
    private val authorRepository: AuthorRepository,
    private val uploadRepository: UploadRepository,
) : ViewModel() {

    private val _uiState = MutableStateFlow(AlbumUiState())
    val uiState: StateFlow<AlbumUiState> = _uiState.asStateFlow()

    /** 会话内固定时间快照：保持「会话内分组标签稳定，不做跨日跳动」契约。 */
    private val sessionNowMs: Long = System.currentTimeMillis()

    /**
     * 后台派生的相册分组与扁平化网格单元（在 `Dispatchers.Default` 计算 `groupByAlbumDim` +
     * `flattenGridCells`，消除 `AllScreen` 主线程全量遍历；`SharingStarted.Eagerly` 确保从详情页
     * 返回或切维重载期间沿用既有网格直至新快照就绪，绝不把已有列表闪空）。
     * 必须声明在 init 之前，避免 Main.immediate 构造期初始化顺序问题。
     */
    val gridContent: StateFlow<AlbumGridContent> =
        deriveAlbumGridContentFlow(
            uiState = _uiState,
            nowMs = sessionNowMs,
            computeDispatcher = Dispatchers.Default,
        ).stateIn(
            scope = viewModelScope,
            started = SharingStarted.Eagerly,
            initialValue = AlbumGridContent(),
        )

    private val _panelState = MutableStateFlow(FilterPanelUiState())
    val panelState: StateFlow<FilterPanelUiState> = _panelState.asStateFlow()

    private val _batchAuthorState = MutableStateFlow(BatchAuthorUiState())
    val batchAuthorState: StateFlow<BatchAuthorUiState> = _batchAuthorState.asStateFlow()

    private var authorSuggestJob: Job? = null

    /**
     * 筛选代际号：筛选变化即递增。弱网下仓库响应可能乱序归位（自审 P2-1），
     * 请求发起时快照代际、响应落地前校验——旧代响应（含失败）一律丢弃，
     * 不再覆盖新筛选态。读写都发生在 Main（viewModelScope 与状态更新同线程），无需原子类。
     */
    private var filterGeneration = 0

    /** 相册网格列数（2~5 持久化，LEGACY §F） */
    val albumColumns: StateFlow<Int> = gridPrefs.albumColumns
        .stateIn(
            viewModelScope,
            SharingStarted.Eagerly,
            DataStoreGridPrefsRepository.DEFAULT_ALBUM_COLUMNS,
        )

    /**
     * 双指缩放期间的瞬时列数（null=无进行中手势，展示持久化值）。
     * 必须声明在 init 之前，避免 Main.immediate 构造期同步协程访问未初始化字段。
     */
    private val _pinchColumns = MutableStateFlow<Int?>(null)
    val pinchColumns: StateFlow<Int?> = _pinchColumns.asStateFlow()

    /**
     * 按相同 [FacetsQuery] 共享单飞 Deferred，消除并发/无筛选同参的 4x/8x 冗余 `/assets/facets`。
     * 必须声明在 init 之前：真机 viewModelScope 使用 Dispatchers.Main.immediate，init 内
     * reloadAll() → loadFacets() 会同步进入 synchronized(inFlightFacets)。
     */
    private val inFlightFacets = mutableMapOf<FacetsQuery, Deferred<FacetsResult>>()

    init {
        reloadAll()
    }

    fun selectDim(dim: AlbumDim) {
        _uiState.value = _uiState.value.copy(
            activeDim = dim,
            // 切维度默认展开（B8 拍板：规格书 §药丸容器，Web 现版自相矛盾处不采）
            filter = _uiState.value.filter.copy(expanded = true),
        )
    }

    /**
     * 维度芯片点击入口（M4-2A-B2 起芯片行由页面直接接线，交互语义收进状态机——铁律 7
     * 「组件禁业务规则」；旧仓库 AllFilesFragment.setViewMode 等四 Fragment 内嵌同款规则）：
     * 点已激活维=切换展开/收起，点其他维=切维并展开。进页默认收起
     * （用户 2026-09-07 覆盖 B8；切维仍展开，旧仓库实录四 Fragment 齐证）。
     */
    fun onDimChipClicked(dim: AlbumDim) {
        if (_uiState.value.activeDim == dim) toggleExpanded() else selectDim(dim)
    }

    fun toggleExpanded() {
        val filter = _uiState.value.filter
        _uiState.value = _uiState.value.copy(filter = filter.copy(expanded = !filter.expanded))
    }

    /**
     * selectSort 页头排序链已删除（任务L L4：页头四档排序行按用户拍板移除，G5 引入）。
     * 排序唯一编辑入口回归万能筛选面板：面板「排序方式/顺位」点选改草稿（updatePanelDraft），
     * 「应用筛选」经 [applyPanelDraft] → withPanelDraft 写入已应用态并走 [applyFilter] 刷新链。
     */

    fun selectPartition(zone: Zone) {
        applyFilter(AlbumFilter.selectPartition(_uiState.value.filter, zone))
    }

    fun selectAuthor(option: FacetOption?) {
        applyFilter(AlbumFilter.selectAuthor(_uiState.value.filter, option))
    }

    fun selectCharacter(option: FacetOption?) {
        applyFilter(AlbumFilter.selectCharacter(_uiState.value.filter, option))
    }

    fun selectMediaType(kind: MediaKind?) {
        applyFilter(AlbumFilter.selectMediaType(_uiState.value.filter, kind))
    }

    fun refresh() {
        // 预取避让（问题B 2026-09-28）：刷新首屏与登录后全库预取抢 NAS 带宽，入口先让路
        prefetchThrottle.pauseForForegroundRefresh()
        reloadAll(isRefresh = true)
    }

    // ---------- 万能筛选面板（M4-2A-B3） ----------

    /**
     * 打开面板：拷贝当前已应用面板值为草稿（编辑态语义，旧版 show(current) 同口径）
     * 并拉取标签候选流。关闭不回写——丢弃草稿。
     */
    fun openFilterSheet() {
        val lockedScope = TagScope.forMediaTypeOrNull(_uiState.value.filter.mediaType)
        _panelState.value = _panelState.value.copy(
            visible = true,
            draft = _uiState.value.filter.panelDraft(),
            tagScope = lockedScope ?: _panelState.value.tagScope,
            tagScopeLocked = lockedScope != null,
            pendingTagDelete = null,
            message = null, // 重开面板清上一轮操作反馈
        )
        loadTags()
    }

    /** 下滑/点外部关闭：丢弃草稿（BottomSheet 常规语义），反馈一并清空 */
    fun dismissFilterSheet() {
        _panelState.value = _panelState.value.copy(visible = false, pendingTagDelete = null, message = null)
    }

    fun selectFilterTagScope(scope: TagScope) {
        val current = _panelState.value
        if (current.tagScopeLocked || current.tagScope == scope) return
        _panelState.value = current.copy(tagScope = scope, message = null)
        loadTags()
    }

    fun toggleShowHiddenTags() {
        val current = _panelState.value
        _panelState.value = current.copy(showHiddenTags = !current.showHiddenTags)
        loadTags()
    }

    /** 面板内每次点选：只改草稿，不触发刷新 */
    fun updatePanelDraft(draft: AlbumPanelDraft) {
        _panelState.value = _panelState.value.copy(draft = draft)
    }

    /**
     * 「重置」：草稿回默认值后走 [applyPanelDraft] 同一条应用链——写已应用态 + applyFilter 刷新 + 关面板。
     * 旧版口径即三合一：`dialog.dismiss(); onApply(MediaFilterState())`（旧仓库 MediaFilterSheet.kt
     * L266-269 实读），修复轮 P1-1 按此对齐。
     */
    fun resetPanelDraft() {
        updatePanelDraft(AlbumPanelDraft())
        applyPanelDraft()
    }

    /** 「应用筛选」：草稿写入已应用态 + 走既有 [applyFilter] 刷新链（代际防乱序自动生效）+ 关面板 */
    fun applyPanelDraft() {
        val draft = _panelState.value.draft
        _panelState.value = _panelState.value.copy(visible = false)
        applyFilter(_uiState.value.filter.withPanelDraft(draft))
    }

    /**
     * 新建标签（面板「+ 添加标签」）：成功后刷新候选流；空名不发出请求。
     * 重名分流两道（修复轮 P2-1，取旧版 v1.16 查重口径 + 服务端 409 兜底）：
     * 候选预查重拦一道（命中即反馈，不发请求）；服务端 409 经 [TagNameConflictException]
     * 领域化兜底一道——均给「已存在」专门反馈；其余失败给中性操作失败反馈，
     * 不再冒充「加载失败」。
     */
    fun addTag(name: String) {
        val trimmed = name.trim()
        if (trimmed.isEmpty()) return
        val scope = _panelState.value.tagScope
        if (_panelState.value.tags.any { it.scope == scope && it.name == trimmed }) {
            setPanelFeedback(PanelFeedback.TagExists(trimmed))
            return
        }
        viewModelScope.launch {
            runCatching { mediaRepository.createScopedTag(trimmed, scope = scope) }
                .onSuccess {
                    setPanelFeedback(null)
                    loadTags()
                }
                .onFailure {
                    setPanelFeedback(
                        if (it is TagNameConflictException) PanelFeedback.TagExists(trimmed) else PanelFeedback.OpFailed,
                    )
                }
        }
    }

    /**
     * 删除标签（面板长按，确认框后）：服务端删除 + 候选流刷新；
     * 若含子标签（409 TAG_HAS_CHILDREN），记录 [PendingTagDelete] 弹 3 选 1 引导框。
     */
    fun deleteTag(tagId: String) {
        val targetName = _panelState.value.tags.firstOrNull { it.id == tagId }?.name.orEmpty()
        viewModelScope.launch {
            runCatching { mediaRepository.deleteTagWithPolicy(tagId, childPolicy = null) }
                .onSuccess {
                    removeDeletedTagFromDraft(tagId)
                    setPanelFeedback(null)
                    loadTags()
                }
                .onFailure { err ->
                    if (err is TagHasChildrenException) {
                        _panelState.value = _panelState.value.copy(
                            pendingTagDelete = PendingTagDelete(
                                tagId = tagId,
                                tagName = targetName,
                                childCount = err.childCount,
                                affectedAssetCount = err.affectedAssetCount,
                            ),
                        )
                    } else {
                        setPanelFeedback(PanelFeedback.OpFailed)
                    }
                }
        }
    }

    fun hidePendingTag() {
        val pending = _panelState.value.pendingTagDelete ?: return
        viewModelScope.launch {
            runCatching { mediaRepository.updateTag(pending.tagId, hidden = true) }
                .onSuccess {
                    _panelState.value = _panelState.value.copy(pendingTagDelete = null, message = null)
                    loadTags()
                }
                .onFailure {
                    _panelState.value = _panelState.value.copy(pendingTagDelete = null)
                    setPanelFeedback(PanelFeedback.OpFailed)
                }
        }
    }

    fun deletePendingTagWithPolicy(policy: TagDeleteChildPolicy) {
        val pending = _panelState.value.pendingTagDelete ?: return
        viewModelScope.launch {
            runCatching { mediaRepository.deleteTagWithPolicy(pending.tagId, childPolicy = policy) }
                .onSuccess {
                    removeDeletedTagFromDraft(pending.tagId)
                    _panelState.value = _panelState.value.copy(pendingTagDelete = null, message = null)
                    loadTags()
                }
                .onFailure {
                    _panelState.value = _panelState.value.copy(pendingTagDelete = null)
                    setPanelFeedback(PanelFeedback.OpFailed)
                }
        }
    }

    fun dismissPendingTagDelete() {
        _panelState.value = _panelState.value.copy(pendingTagDelete = null)
    }

    private fun removeDeletedTagFromDraft(tagId: String) {
        val draft = _panelState.value.draft
        if (tagId in draft.tagIds) {
            _panelState.value = _panelState.value.copy(draft = draft.copy(tagIds = draft.tagIds - tagId))
        }
    }

    private fun loadTags() {
        val scope = _panelState.value.tagScope
        val includeHidden = _panelState.value.showHiddenTags
        viewModelScope.launch {
            runCatching { mediaRepository.listTags(scope = scope, includeHidden = includeHidden) }
                .onSuccess { tags ->
                    val current = _panelState.value
                    if (current.tagScope != scope || current.showHiddenTags != includeHidden) return@onSuccess
                    _panelState.value = current.copy(
                        tags = orderTagsByName(tags, TagSummary::name, TagSummary::id),
                    )
                }
                .onFailure {
                    // 候选流失败属列表级加载失败，沿用列表加载文案（与面板操作失败语义分流，P2-1）
                    _uiState.value = _uiState.value.copy(errorMessage = LIST_LOAD_FAILED_MESSAGE)
                }
        }
    }

    /** 面板操作反馈落位（null=清除；操作成功即清除上一条反馈） */
    private fun setPanelFeedback(feedback: PanelFeedback?) {
        _panelState.value = _panelState.value.copy(message = feedback)
    }

    fun onNearBottom() {
        val state = _uiState.value
        if (state.isLoading || state.nextCursor == null) return
        loadItems(cursor = state.nextCursor, append = true)
    }

    fun toggleColumns() {
        viewModelScope.launch {
            val current = albumColumns.value
            val next = if (current >= DataStoreGridPrefsRepository.MAX_ALBUM_COLUMNS) {
                DataStoreGridPrefsRepository.MIN_ALBUM_COLUMNS
            } else {
                current + 1
            }
            gridPrefs.setAlbumColumns(next)
        }
    }

    /** 双指缩放步进（delta=±1：放大减列、缩小加列，语义见 AllScreen 手势），clamp 2..5 */
    fun adjustColumnsLive(delta: Int) {
        val current = _pinchColumns.value ?: albumColumns.value
        _pinchColumns.value = (current + delta).coerceIn(
            DataStoreGridPrefsRepository.MIN_ALBUM_COLUMNS,
            DataStoreGridPrefsRepository.MAX_ALBUM_COLUMNS,
        )
    }

    /** 手势结束：缩放结果持久化一次（复用 [GridPrefsRepository.setAlbumColumns]，仓库内部再 clamp 2..5） */
    fun commitPinchColumns() {
        val target = _pinchColumns.value ?: return
        _pinchColumns.value = null
        if (target != albumColumns.value) {
            viewModelScope.launch { gridPrefs.setAlbumColumns(target) }
        }
    }

    /**
     * 进详情前的批次上下文写入（详情页「i / N」序号与左右滑切换的数据链，首页/收藏/历史同款机制）：
     * 「已加载 = 当前显示清单」口径——相册页 items 即当前筛选后的已显示清单，快照式整体替换
     * [MediaBatchIndex.ids]，详情页滑切才跟随相册当前筛选而非其他页面残留清单；清单未落地
     * （首载在途/失败）时 items 为空 → 空批次，详情页序号区不显示（调用点在 AllScreen
     * 卡片点击，先写批次再交壳层导航）。
     */
    fun enterDetail(assetId: String) {
        batchIndex.ids = _uiState.value.items.map { it.id }
    }

    fun clearError() {
        _uiState.value = _uiState.value.copy(errorMessage = null)
    }

    fun clearUserNotice() {
        _uiState.update { it.copy(userNoticeMessage = null) }
    }

    // ---------- 多选模式与批量编辑 ----------

    /** 长按资产：进入多选模式并选中该资产 */
    fun startSelection(assetId: String) {
        _uiState.update { state ->
            state.copy(
                isSelectionMode = true,
                selectedAssetIds = state.selectedAssetIds + assetId,
            )
        }
    }

    /** 多选模式下点击卡片：切换选中状态 */
    fun toggleAssetSelection(assetId: String) {
        _uiState.update { state ->
            val newSelected = if (assetId in state.selectedAssetIds) {
                state.selectedAssetIds - assetId
            } else {
                state.selectedAssetIds + assetId
            }
            state.copy(selectedAssetIds = newSelected)
        }
    }

    /** 全选当前已加载的所有资产项 */
    fun selectAll() {
        _uiState.update { state ->
            state.copy(
                isSelectionMode = true,
                selectedAssetIds = state.items.map { it.id }.toSet(),
            )
        }
    }

    /** 退出多选模式并清空选中 */
    fun exitSelectionMode() {
        _uiState.update { state ->
            state.copy(
                isSelectionMode = false,
                selectedAssetIds = emptySet(),
            )
        }
    }

    /** 清空当前选中项（保持多选模式） */
    fun clearSelection() {
        _uiState.update { state ->
            state.copy(selectedAssetIds = emptySet())
        }
    }

    /** 打开批量设置作者与来源抽屉 */
    fun openBatchAuthorSheet() {
        if (_uiState.value.selectedAssetIds.isEmpty()) return
        _batchAuthorState.value = BatchAuthorUiState(visible = true)
        loadBatchAuthorSeedsAndSources()
    }

    fun dismissBatchAuthorSheet() {
        _batchAuthorState.update { it.copy(visible = false) }
    }

    fun onBatchAuthorQueryChange(query: String) {
        _batchAuthorState.update { it.copy(authorQuery = query) }
        authorSuggestJob?.cancel()
        if (query.isBlank()) {
            _batchAuthorState.update { it.copy(suggestions = emptyList()) }
            return
        }
        authorSuggestJob = viewModelScope.launch {
            delay(AUTHOR_SUGGEST_DEBOUNCE_MS)
            try {
                val suggestions = uploadRepository.suggestAuthors(query)
                _batchAuthorState.update { it.copy(suggestions = suggestions) }
            } catch (cancel: CancellationException) {
                // 输入变化时旧防抖任务被 cancel：取消不是业务失败，必须重新抛出——
                // 否则旧任务的取消会在新任务联想已回填后把 suggestions 误清空
                throw cancel
            } catch (error: Exception) {
                _batchAuthorState.update { it.copy(suggestions = emptyList()) }
            }
        }
    }

    fun onPickBatchAuthor(suggestion: AuthorSuggestion) {
        _batchAuthorState.update {
            it.copy(
                committedAuthor = suggestion,
                authorQuery = "",
                suggestions = emptyList(),
            )
        }
        viewModelScope.launch {
            runCatching { authorRepository.authorSourcesById(suggestion.id) }
                .onSuccess { sources ->
                    _batchAuthorState.update { it.copy(selectedSources = sources) }
                }
        }
    }

    fun onClearBatchAuthor() {
        _batchAuthorState.update {
            it.copy(
                committedAuthor = null,
                selectedSources = emptyList(),
            )
        }
    }

    fun onToggleBatchSource(source: String) {
        _batchAuthorState.update { state ->
            val current = state.selectedSources
            val next = if (source in current) current - source else current + source
            state.copy(selectedSources = next)
        }
    }

    fun onAddBatchCustomSource(raw: String) {
        val trimmed = raw.trim()
        if (trimmed.isEmpty()) return
        _batchAuthorState.update { state ->
            if (trimmed !in state.selectedSources) {
                state.copy(selectedSources = state.selectedSources + trimmed)
            } else {
                state
            }
        }
    }

    /**
     * 确认提交批量设置：
     * 1. 遍历当前选中的所有资产 id，调用 authorRepository.replaceAssetAuthors(assetId, listOf(authorId))
     *    服务端将在 DB 事务中挂靠并自动同步持久化写入 NAS 的对应 TXT 片段；
     * 2. 若存在填写的来源，调用 authorRepository.appendAuthorSources 并入去重；
     * 3. 成功后退出多选模式，刷新相册，并给用户展示完成横幅。
     */
    fun submitBatchAuthor() {
        val batchState = _batchAuthorState.value
        val targetAuthor = batchState.committedAuthor ?: return
        val selectedIds = _uiState.value.selectedAssetIds
        if (selectedIds.isEmpty()) return

        _batchAuthorState.update { it.copy(isSaving = true, errorMessage = null) }
        viewModelScope.launch {
            runCatching {
                selectedIds.forEach { assetId ->
                    authorRepository.replaceAssetAuthors(assetId, listOf(targetAuthor.id))
                }
                if (batchState.selectedSources.isNotEmpty()) {
                    authorRepository.appendAuthorSources(targetAuthor.id, batchState.selectedSources)
                }
            }.onSuccess {
                _batchAuthorState.value = BatchAuthorUiState(visible = false)
                _uiState.update { state ->
                    state.copy(
                        isSelectionMode = false,
                        selectedAssetIds = emptySet(),
                        userNoticeMessage = "已为 ${selectedIds.size} 项资产批量设置作者为「${targetAuthor.displayName}」，并同步写入 TXT",
                    )
                }
                refresh()
            }.onFailure { e ->
                _batchAuthorState.update {
                    it.copy(
                        isSaving = false,
                        errorMessage = "批量设置失败: ${e.message ?: "网络或服务异常"}",
                    )
                }
            }
        }
    }

    private fun loadBatchAuthorSeedsAndSources() {
        viewModelScope.launch {
            val vocabJob = async { runCatching { authorRepository.sourceVocabulary() }.getOrDefault(emptyList()) }
            val authorsJob = async { runCatching { authorRepository.authors() }.getOrDefault(emptyList()) }
            val vocab = vocabJob.await()
            val authors = authorsJob.await()
            _batchAuthorState.update {
                it.copy(
                    sourceOptions = vocab,
                    seeds = authors.toRegularAuthorSeeds(),
                )
            }
        }
    }

    /** 筛选变化统一入口：递增代际（作废在途旧响应）+ 重载第一页 + 重取四维候选（计数随其他维变化） */
    private fun applyFilter(filter: AlbumFilterState) {
        filterGeneration += 1
        _uiState.value = _uiState.value.copy(filter = filter)
        reloadAll()
    }

    private fun reloadAll(isRefresh: Boolean = false) {
        loadItems(cursor = null, append = false, isRefresh = isRefresh)
        loadFacets()
    }

    private fun loadItems(cursor: String?, append: Boolean, isRefresh: Boolean = false) {
        val state = _uiState.value
        // 防重语义（问题B 2026-09-28 收窄）：只拦**翻页**在途时的重复触发；下拉刷新改为立即
        // 受理——受理即递增代际作废在途旧响应（列表+facets，刷新语义上覆盖一切在途状态），
        // 不再被 isLoading 吞掉刷新手势；筛选重载照旧不受 isLoading 拦截（在途的是旧代请求，
        // 其响应会被代际校验丢弃，自审 P2-1）
        if (append && state.isLoading) return
        if (isRefresh) filterGeneration += 1
        val gen = filterGeneration
        _uiState.value = state.copy(isLoading = true, isRefreshing = isRefresh)
        viewModelScope.launch {
            var retryAttempt = 0
            while (true) {
                val page = runCatching {
                    mediaRepository.assets(
                        // dateCounts：日期维组头精确计数（协议 2026-10-10 加）。
                        // 首屏计算、翻页忽略（服务端按 cursor 判定），恒传即可——
                        // 让首屏/刷新/筛选重载三条路径自动都带上，不需要各自记。
                        AlbumFilter.toAssetQuery(state.filter, limit = LIST_PAGE_SIZE, cursor = cursor)
                            .copy(dateCounts = true),
                    )
                }.getOrElse {
                    if (gen != filterGeneration) return@launch // 旧代失败不污染新筛选态
                    // 翻页失败自动重试（问题A「翻页失败即卡死」，2026-09-28）：钉底用户等在
                    // 底部，不重试就必须上滚 6 项再回滚才能再触发。重试期间 isLoading 保持
                    // true——不阻塞其它操作（刷新/筛选路径均已绕过 isLoading 拦截），翻页防重
                    // 顺延到重试结束。首载/刷新失败不重试（立即亮横幅反馈既有口径）
                    if (append && retryAttempt < APPEND_RETRY_DELAYS_MS.size) {
                        delay(APPEND_RETRY_DELAYS_MS[retryAttempt])
                        retryAttempt++
                        if (gen != filterGeneration) return@launch // 退避期间刷新/筛选已接管，弃残局
                        continue
                    }
                    _uiState.value = _uiState.value.copy(
                        isLoading = false,
                        isRefreshing = false,
                        errorMessage = LIST_LOAD_FAILED_MESSAGE,
                    )
                    return@launch
                }
                if (gen != filterGeneration) return@launch // 旧代迟到响应，丢弃
                _uiState.value = _uiState.value.copy(
                    items = if (append) _uiState.value.items + page.items else page.items,
                    nextCursor = page.nextCursor,
                    // 服务端仅首屏查全量 COUNT（翻页 page.totalMatched 为 null），翻页继承已有非空总数防被冲掉
                    totalMatched = page.totalMatched ?: if (append) _uiState.value.totalMatched else null,
                    // 同理：dateCounts 仅首屏返回，翻页继承首屏分桶（服务端忽略翻页请求的同名参数）
                    dateCounts = if (append) _uiState.value.dateCounts else page.dateCounts,
                    isLoading = false,
                    isRefreshing = false,
                    // 问题A：成功结束 bump 哨兵重评估信号（KDoc 见 AlbumUiState.reloadTick）
                    reloadTick = _uiState.value.reloadTick + 1,
                )
                return@launch
            }
        }
    }

    private fun fetchFacetSingleFlight(query: FacetsQuery): Deferred<FacetsResult> {
        val created = synchronized(inFlightFacets) {
            val existing = inFlightFacets[query]
            if (existing != null && !existing.isCancelled && !existing.isCompleted) {
                return existing
            }
            val deferred = viewModelScope.async(start = CoroutineStart.LAZY) {
                mediaRepository.facets(query)
            }
            inFlightFacets[query] = deferred
            deferred.invokeOnCompletion {
                synchronized(inFlightFacets) {
                    if (inFlightFacets[query] === deferred) {
                        inFlightFacets.remove(query)
                    }
                }
            }
            deferred
        }
        created.start()
        return created
    }

    /** 四维候选：同参去重 + 跨批单飞合并（无筛选时 4 维同参复用同一次 `/assets/facets`）。 */
    private fun loadFacets() {
        val filter = _uiState.value.filter
        val gen = filterGeneration
        viewModelScope.launch {
            runCatching {
                val partitionQuery = AlbumFilter.partitionFacetsQuery(filter)
                val authorQuery = AlbumFilter.authorFacetsQuery(filter)
                val characterQuery = AlbumFilter.characterFacetsQuery(filter)
                val typeQuery = AlbumFilter.typeFacetsQuery(filter)
                val distinctQueries = linkedMapOf<FacetsQuery, Deferred<FacetsResult>>()
                for (query in listOf(partitionQuery, authorQuery, characterQuery, typeQuery)) {
                    if (query !in distinctQueries) {
                        distinctQueries[query] = fetchFacetSingleFlight(query)
                    }
                }
                FacetsCombiner.collect(
                    distinctQueries.getValue(partitionQuery).await(),
                    distinctQueries.getValue(authorQuery).await(),
                    distinctQueries.getValue(characterQuery).await(),
                    distinctQueries.getValue(typeQuery).await(),
                )
            }.onSuccess { facets ->
                if (gen != filterGeneration) return@onSuccess // 旧代迟到响应，丢弃
                _uiState.value = _uiState.value.copy(
                    partitionOptions = facets.partitions,
                    authorOptions = facets.authors.withOtherBucketLast(),
                    characterOptions = facets.characters.withOtherBucketLast(),
                    typeOptions = facets.types,
                    totalForAllPill = facets.total,
                )
            }.onFailure {
                if (gen != filterGeneration) return@onFailure // 旧代失败不污染新筛选态
                _uiState.value = _uiState.value.copy(errorMessage = LIST_LOAD_FAILED_MESSAGE)
            }
        }
    }
    // 分页大小/失败文案：共享常量收敛至 core/model ListQueryDefaults.kt（2026-09-07
    // 审查 P3，与收藏/历史/搜索同款单源）。
}

/** 四请求聚合（ FacetsResult + 「全部」胶囊计数；独立小类便于测试与复用） */
internal data class FacetsCombiner(
    val partitions: List<FacetOption>,
    val authors: List<FacetOption>,
    val characters: List<FacetOption>,
    val types: List<FacetOption>,
    val total: Int?,
) {
    companion object {
        // 「全部」桶 key 不再本地定义：共享常量 core/model PARTITION_KEY_ALL
        // （协议 Partition 枚举字面值，2026-09-07 审查 P3 收敛单源）。

        fun collect(
            partition: FacetsResult,
            author: FacetsResult,
            character: FacetsResult,
            type: FacetsResult,
        ): FacetsCombiner = FacetsCombiner(
            partitions = partition.partitions,
            authors = author.authors,
            characters = character.characters,
            types = type.types,
            total = partition.partitions.firstOrNull { it.key == PARTITION_KEY_ALL }?.fileCount,
        )
    }
}
