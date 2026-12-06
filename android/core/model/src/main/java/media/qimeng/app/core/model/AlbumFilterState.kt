package media.qimeng.app.core.model

import java.time.LocalDate

/**
 * 四维筛选的维度行键（芯片栏顺序：分区/作品/角色/类型）。
 * 标签 = 旧版「全部」页芯片栏逐字口径（旧版实录 all_partition.txt「分区 (2)/作品 (61)/
 * 角色 (294)/类型 (3)」，M4-2A-B2 拍板：完全复刻优先于 Web 相册页的「作者/角色·作品」字样）。
 * 「角色」行 = 常规角色 ∪ COS 作品合并一行（kind 分派）。
 */
enum class AlbumDim(val label: String) {
    PARTITION("分区"),
    AUTHOR("作品"),
    CHARACTER("角色"),
    TYPE("类型"),
}

/**
 * 相册/收藏/历史共用的四维筛选状态机（纯 Kotlin，无 IO；单测锁定行为）。
 *
 * 四维 = 分区(Zone) / 作者行(出处∪COS 作者，kind 分派 source|authorId) /
 * 角色行(角色∪COS 作品，kind 分派 character|work) / 类型(MediaKind)。
 * 联动规则（拍板口径）：
 * - 切分区清空作者/角色选择（两行候选的 kind 命名空间随分区变化）；
 * - 行内点已选 = 取消；行前置「全部」胶囊 = 清本行（等价于取消选中）；
 * - **作者/角色行多选**（N4 消费批，GUIDE_UI §浏览历史「支持多选作品筛选」同款
 *   旧版语义；协议批 #29 起同维参数数组化）：同维内 OR、与其余维 AND；多选
 *   不退出（点药丸不收起面板）、收起即时响应（选择即重拉列表）；
 * - 进页药丸容器默认收起（用户 2026-09-07 覆盖 B8「切换到新模式时默认展开」）；
 *   切维度行仍强制展开——旧仓库实录四 Fragment（AllFiles/Favorite/BrowseHistory 等
 *   setViewMode）齐证切维即展示药丸，进页默认态按新拍板与旧版不同（非缺陷）。
 */
data class AlbumFilterState(
    val partition: Zone = Zone.ALL,
    /**
     * 作者行多选集（出处∪COS 作者混选，「其他」桶可混选）。
     * 集内按 key+kind 判同（FacetOption.fileCount 随 facets 刷新变化，不参与判等——
     * toggle 时先剔同名旧条目再入集，集合内同 key+kind 恒唯一）。
     */
    val authors: Set<FacetOption> = emptySet(),
    /** 角色行多选集（角色∪COS 作品混选；判同口径同 [authors]） */
    val characters: Set<FacetOption> = emptySet(),
    val mediaType: MediaKind? = null,
    /** 药丸容器展开态（进页默认收起，用户 2026-09-07 覆盖 B8；切维度行时由调用方重置为 true） */
    val expanded: Boolean = false,
    // ---- 万能筛选面板字段（M4-2A-B3；编辑态/映射语义见 AlbumPanelFilter.kt，默认值=协议缺省不传） ----

    /** 排序键（面板「排序方式」三选：默认/观看次数/文件大小，2026-09-17 用户拍板精简；
     * 协议 sort）。默认 DEFAULT=协议缺省（2026-09-17 拍板取代 2026-09-15 的 FILE_DATE
     * 文件时间缺省——该档已自面板删除，默认选中档=「默认」） */
    val sort: AssetSort = AssetSort.DEFAULT,
    /** 顺位（面板「顺位」二选；协议 order） */
    val order: SortOrder = SortOrder.DESC,
    /** 观看次数档（协议 viewRange；ALL=不传） */
    val viewRange: PanelCountRange = PanelCountRange.ALL,
    /** 点击次数档（协议 playRange；ALL=不传） */
    val playRange: PanelCountRange = PanelCountRange.ALL,
    /** 文件大小档（协议 sizeRange；ALL=不传） */
    val sizeRange: PanelSizeRange = PanelSizeRange.ALL,
    /** 时间范围档（协议 dateFrom/dateTo 或 yearFrom/yearTo；ALL=不传） */
    val dateRange: PanelDateRange = PanelDateRange.ALL,
    /** 标签匹配模式（协议 tagMode；仅 tagIds 非空时传） */
    val tagMode: PanelTagMode = PanelTagMode.FUZZY,
    /** 选中标签 id 集（协议 tagIds；空=不传） */
    val tagIds: List<String> = emptyList(),
    /** 按年份筛选起始/结束年（仅 dateRange=YEAR_RANGE 且两者齐备时传） */
    val yearFrom: Int? = null,
    val yearTo: Int? = null,
)

object AlbumFilter {

    /** 切分区：清作者/角色两行下级选择（类型保留——类型与分区正交） */
    fun selectPartition(state: AlbumFilterState, zone: Zone): AlbumFilterState =
        if (zone == state.partition) state
        else state.copy(partition = zone, authors = emptySet(), characters = emptySet())

    /** 点作者行候选：已选（key+kind 同）则取消，否则入集（多选 OR，不退出）；null=清本行（「全部」胶囊）。
     *  切换为其它出处或 COS 作者时，剥离已选角色中冲突的消歧 `sourceName`（对齐 Web D-12 语义）。 */
    fun selectAuthor(state: AlbumFilterState, option: FacetOption?): AlbumFilterState {
        val nextAuthors = if (option == null) emptySet() else toggleMembership(state.authors, option)
        val nextCharacters = if (nextAuthors.isEmpty()) {
            state.characters
        } else {
            state.characters
                .map { ch ->
                    val src = ch.normalizedSourceName()
                    val keepSource = src != null && nextAuthors.any {
                        it.kind == FacetParamKind.SOURCE && it.key == src
                    }
                    if (src != null && !keepSource) ch.copy(sourceName = null) else ch
                }
                .distinctBy { Triple(it.key, it.kind, it.normalizedSourceName()) }
                .toSet()
        }
        return state.copy(authors = nextAuthors, characters = nextCharacters)
    }

    /** 点角色行候选：语义同 [selectAuthor] */
    fun selectCharacter(state: AlbumFilterState, option: FacetOption?): AlbumFilterState =
        state.copy(characters = if (option == null) emptySet() else toggleMembership(state.characters, option))

    fun selectMediaType(state: AlbumFilterState, kind: MediaKind?): AlbumFilterState =
        state.copy(mediaType = if (state.mediaType == kind) null else kind)

    /** 激活判定：作者/角色行必须 key+kind 双匹配（出处与 COS 作者可能同名） */
    fun isAuthorActive(state: AlbumFilterState, option: FacetOption): Boolean =
        state.authors.any { it.key == option.key && it.kind == option.kind }

    /**
     * 角色行激活判定（Phase 5 D-12）：
     * - 当状态中该角色携带消歧 `sourceName` 时，必须精确匹配 `option` 的规范化 `sourceName`；
     * - 当状态中该角色未携带 `sourceName` 时，仅当当前胶囊非消歧态才判激活（避免反向误亮所有同名分身）。
     */
    fun isCharacterActive(
        state: AlbumFilterState,
        option: FacetOption,
        disambiguated: Boolean = option.normalizedSourceName() != null,
    ): Boolean {
        val optSrc = option.normalizedSourceName()
        return state.characters.any { sel ->
            if (sel.key != option.key || sel.kind != option.kind) return@any false
            val selSrc = sel.normalizedSourceName()
            if (selSrc != null) selSrc == optSrc else !disambiguated
        }
    }

    /**
     * 解析最终传给 GET /assets 或 GET /history 的 `source` 参数列表：
     * - 作者/作品行已选择时，仅采用作者行选中的 `SOURCE`（不覆盖显式出处或 COS 作者筛选）；
     * - 仅当作者/作品行未选择时，联动已选消歧角色的非空 `sourceName`（D-12 对齐 Web `fourDimListParams`）。
     */
    fun resolvedSourceParam(state: AlbumFilterState): List<String>? {
        val explicitSources = state.authors.keysOfKind(FacetParamKind.SOURCE)
        if (explicitSources != null) return explicitSources
        if (state.authors.isNotEmpty()) return null
        return state.characters
            .asSequence()
            .filter { it.kind == FacetParamKind.CHARACTER }
            .mapNotNull { it.normalizedSourceName() }
            .distinct()
            .toList()
            .ifEmpty { null }
    }

    /**
     * 状态 → GET /assets 参数（相册页口径）：
     * 分区 全部=显式 includeCos=true / 常规=不传 / COS=cosOnly=true；
     * 作者行按 kind 分派 source|authorId，角色行分派 character|work。
     * source/character/work 多选数组（协议批 #29：同维 OR）——按 kind 从多选集
     * 投影为 key 列表；authorId 协议仍单值（无数组位），>1 个 COS 作者同选时
     * 降级不传（列表放宽，非错误）——单选语义完全向后兼容。
     * 排序/顺位/观看/点击/大小/时间/标签 = 万能筛选面板字段展开（M4-2A-B3），
     * 委托 [AssetQuery.withPanelDraft]（任务Y Y4b 单源化：与首页 COS 流共用，禁第二份手抄）。
     */
    fun toAssetQuery(
        state: AlbumFilterState,
        limit: Int? = null,
        cursor: String? = null,
        today: LocalDate = LocalDate.now(),
    ): AssetQuery = AssetQuery(
        cursor = cursor,
        limit = limit,
        includeCos = if (state.partition == Zone.ALL) true else null,
        cosOnly = if (state.partition == Zone.COS) true else null,
        mediaType = state.mediaType,
        source = resolvedSourceParam(state),
        authorId = state.authors.singleKeyOfKind(FacetParamKind.AUTHOR),
        character = state.characters.keysOfKind(FacetParamKind.CHARACTER),
        work = state.characters.keysOfKind(FacetParamKind.WORK),
    ).withPanelDraft(state.panelDraft(), today)

    /**
     * 四维候选请求（排自身计数）：每个请求缺自身维度的选择参数，
     * partition 恒显式传（不依赖服务端缺省=all 的隐式行为——拍板口径）。
     * 收藏页加 favorite 子集约束、历史页加 history（由调用方经 [subsetFavorite]/[subsetHistory] 变体）。
     * facets 协议参数为单值（source/character/authorId/work 均单字符串）——多选集
     * 恰好单选时照常传（保持既有跨维收窄），多选（>1）时该维收窄参数省略
     * （候选放宽为未约束计数，协议无多值位，记交付报告）。
     */
    fun partitionFacetsQuery(state: AlbumFilterState, favorite: Boolean? = null, history: Boolean? = null) = FacetsQuery(
        partition = state.partition,
        mediaType = state.mediaType,
        source = state.authors.singleKeyOfKind(FacetParamKind.SOURCE),
        authorId = state.authors.singleKeyOfKind(FacetParamKind.AUTHOR),
        character = state.characters.singleKeyOfKind(FacetParamKind.CHARACTER),
        work = state.characters.singleKeyOfKind(FacetParamKind.WORK),
        favorite = favorite,
        history = history,
    )

    fun authorFacetsQuery(state: AlbumFilterState, favorite: Boolean? = null, history: Boolean? = null) = FacetsQuery(
        partition = state.partition,
        mediaType = state.mediaType,
        character = state.characters.singleKeyOfKind(FacetParamKind.CHARACTER),
        work = state.characters.singleKeyOfKind(FacetParamKind.WORK),
        favorite = favorite,
        history = history,
    )

    fun characterFacetsQuery(state: AlbumFilterState, favorite: Boolean? = null, history: Boolean? = null) = FacetsQuery(
        partition = state.partition,
        mediaType = state.mediaType,
        source = state.authors.singleKeyOfKind(FacetParamKind.SOURCE),
        authorId = state.authors.singleKeyOfKind(FacetParamKind.AUTHOR),
        favorite = favorite,
        history = history,
    )

    fun typeFacetsQuery(state: AlbumFilterState, favorite: Boolean? = null, history: Boolean? = null) = FacetsQuery(
        partition = state.partition,
        source = state.authors.singleKeyOfKind(FacetParamKind.SOURCE),
        authorId = state.authors.singleKeyOfKind(FacetParamKind.AUTHOR),
        character = state.characters.singleKeyOfKind(FacetParamKind.CHARACTER),
        work = state.characters.singleKeyOfKind(FacetParamKind.WORK),
        favorite = favorite,
        history = history,
    )

    /**
     * 行内 toggle（多选语义）：已选（key+kind+规范化 sourceName 同）则移除；未选则入集——
     * 入集前剔除同身份旧条目（facets 刷新后 fileCount 变化不影响判等）。
     */
    private fun toggleMembership(current: Set<FacetOption>, clicked: FacetOption): Set<FacetOption> {
        val clickedSrc = clicked.normalizedSourceName()
        val rest = current.filterNot {
            it.key == clicked.key &&
                it.kind == clicked.kind &&
                it.normalizedSourceName() == clickedSrc
        }.toSet()
        return if (rest.size == current.size) current + clicked else rest
    }
}

/** 多选集 → 协议数组参数：该 kind 的全部选中 key（空集=null=不传） */
private fun Set<FacetOption>.keysOfKind(kind: FacetParamKind): List<String>? =
    filter { it.kind == kind }.map { it.key }.ifEmpty { null }

/**
 * 多选集 → 协议单值参数（facets source/character/work 与 authorId 均单值位）：
 * 恰好单选时返回该 key；空集或多数选中=null（多选无法在单值位表达，降级不收窄）。
 */
private fun Set<FacetOption>.singleKeyOfKind(kind: FacetParamKind): String? =
    filter { it.kind == kind }.map { it.key }.singleOrNull()

// 面板档位 → 查询参数的「全部」归零助手（PanelCountRange/PanelSizeRange.toQuery）已随
// AssetQuery.withPanelDraft 迁至 AlbumPanelFilter.kt（任务Y Y4b 单源化）。

/**
 * 分区三态 → GET /history 参数（历史页口径；与 /assets 方向不同）：
 * 全部=不传（服务端缺省 includeCos=true 已是全部）/ 常规=显式 includeCos=false / COS=cosOnly=true。
 */
fun zoneToHistoryParams(zone: Zone): Pair<Boolean?, Boolean?> = when (zone) {
    Zone.ALL -> null to null
    Zone.REGULAR -> false to null
    Zone.COS -> null to true
}
