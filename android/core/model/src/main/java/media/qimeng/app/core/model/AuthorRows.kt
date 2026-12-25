package media.qimeng.app.core.model

/**
 * 作者页行数据（映射 SDK Author）。
 */
data class AuthorSummary(
    val id: String,
    val displayName: String,
    val type: AuthorType,
    val fileCount: Int?,
    val followed: Boolean,
    val viewCount: Int?,
    val addedAtMillis: Long? = null,
    val txtOrder: Int? = null,
)

enum class AuthorType { REGULAR, COS }

/** 作者页排序三项（Web AuthorsPage A_SORTERS 同口径：默认=API 原序、浏览数降序、文件数降序） */
enum class AuthorSortOption(val label: String) {
    DEFAULT("默认"),
    BROWSE("浏览数"),
    WORKS("文件数"),
    ADDED_ASC("加入较早"),
    ADDED_DESC("加入较晚"),
}

/** 作者行显示名：COS 作者追加「 ·COS」标识（对齐 Web authorDisplayName 单源翻译） */
val AuthorSummary.displayLabel: String
    get() = if (type == AuthorType.COS) "$displayName ·COS" else displayName

/** 体系→类型映射（全部=null 不筛；[applyAuthorRows] 的体系段单源） */
private fun Zone.toAuthorType(): AuthorType? = when (this) {
    Zone.ALL -> null
    Zone.REGULAR -> AuthorType.REGULAR
    Zone.COS -> AuthorType.COS
}

/**
 * 作者页排序（纯函数；先 filter 后 sort，slice 语义用 toList 保证不污染原序基准）。
 * 关键词匹配**大小写不敏感**（2026-10-12 用户实测要求：作者名多含大写——`BubbleB`/
 * `Regina3D`/`SKRevenant` 等，输小写搜不出来；中文不受影响）。
 */
fun List<AuthorSummary>.applyAuthorRows(
    zone: Zone,
    keyword: String,
    sort: AuthorSortOption,
): List<AuthorSummary> {
    val type = zone.toAuthorType()
    val kw = keyword.trim()
    return filter { author ->
        (type == null || author.type == type) &&
            (kw.isEmpty() || author.displayName.contains(kw, ignoreCase = true))
    }
        .toList()
        .sortedWith(
            when (sort) {
                // API 原序（全等比较器 + 稳定排序 = 保持原序）
                AuthorSortOption.DEFAULT -> compareBy { 0 }
                AuthorSortOption.BROWSE -> compareByDescending { it.viewCount ?: 0 }
                AuthorSortOption.WORKS -> compareByDescending { it.fileCount ?: 0 }
                AuthorSortOption.ADDED_ASC -> authorAddedOrder
                AuthorSortOption.ADDED_DESC -> authorAddedDescending
            },
        )
}

private val authorAddedOrder: Comparator<AuthorSummary> =
    compareBy<AuthorSummary> { it.txtOrder ?: Int.MAX_VALUE }
        .thenBy { it.addedAtMillis ?: Long.MAX_VALUE }
        .thenBy { it.id }

private val authorAddedDescending = Comparator<AuthorSummary> { left, right ->
    val group = (left.txtOrder == null).compareTo(right.txtOrder == null)
    val unknown = (left.addedAtMillis == null).compareTo(right.addedAtMillis == null)
    when {
        group != 0 -> group
        left.txtOrder == null && unknown != 0 -> unknown
        else -> authorAddedOrder.compare(right, left)
    }
}

/**
 * 常规作者种子：全量作者 → 空输入联想回退列表（GET /authors/suggest 协议规定空 q 必返空，
 * 空输入的「默认全显」只能走全量接口在此映射）。挂靠/关联仅支持常规作者（COS 作者走
 * 独立 COS 流口径），type 过滤收口此纯函数单源，上传与资产编辑两个 VM 共用禁止各自复制。
 * fileCount 空（新作者无文件）按 0 显示，对齐联想行副文案口径。
 */
fun List<AuthorSummary>.toRegularAuthorSeeds(): List<AuthorSuggestion> =
    filter { it.type == AuthorType.REGULAR }.map { author ->
        AuthorSuggestion(
            id = author.id,
            displayName = author.displayName,
            fileCount = author.fileCount ?: 0,
        )
    }

/** 搜索建议领域模型（映射 SDK SearchSuggestion） */
data class NameSuggestion(
    val name: String,
    val kind: SuggestionKind,
    val parentName: String? = null,
)

/** 建议六维（协议 SearchSuggestionType；右侧类型徽标文案见 [badgeLabel]） */
enum class SuggestionKind {
    SOURCE,
    CHARACTER,
    COS_AUTHOR,
    COS_WORK,
    AUTHOR,
    TAG,
}

/** 建议右侧类型徽标（出处/角色/COS作者/COS作品/作者/标签） */
val SuggestionKind.badgeLabel: String
    get() = when (this) {
        SuggestionKind.SOURCE -> "出处"
        SuggestionKind.CHARACTER -> "角色"
        SuggestionKind.COS_AUTHOR -> "COS作者"
        SuggestionKind.COS_WORK -> "COS作品"
        SuggestionKind.AUTHOR -> "作者"
        SuggestionKind.TAG -> "标签"
    }

/** 建议条徽标：`tag` 带 `parentName` 时显示「父名 · 子集」，否则回落维度徽标。 */
val NameSuggestion.badgeLabel: String
    get() = if (kind == SuggestionKind.TAG && !parentName.isNullOrBlank()) {
        "$parentName · 子集"
    } else {
        kind.badgeLabel
    }

/**
 * 补全排序：从短到长（旧版 §搜索页「一行一个，从短到长排序」；
 * 服务端不承诺顺序，客户端重排并单测锁定。稳定排序保持同长的原相对序）。
 */
fun List<NameSuggestion>.sortedShortestFirst(): List<NameSuggestion> =
    sortedBy { it.name.length }

/** 作者总表镜像配置（GET/PUT /authors/mirror 域模型映射） */
data class AuthorMirrorConfig(
    val path: String = "",
    val fragmentFilename: String = "",
    val mode: String = "fragment",
)
