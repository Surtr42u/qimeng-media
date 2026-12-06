package media.qimeng.app.core.model

/**
 * 相册胶囊栏一条候选（映射 SDK FacetBucket）。
 *
 * @param key 回传筛选值（authorId、角色名、COS 作品名、MediaType 枚举值等）
 * @param name 显示名
 * @param fileCount 排自身口径的文件计数（服务端按当前其他维选择统计）
 * @param kind 该候选回传哪个参数——同一行混合两种候选时（作者行=出处∪COS 作者、
 *   角色行=角色∪COS 作品）按此分派，激活判定用 key+kind 二元组（同名不同 kind 不串行）
 * @param sourceName 角色所属出处规范名（仅 kind=CHARACTER 且出处非空时由服务端填充，Phase 5 D-12）
 */
data class FacetOption(
    val key: String,
    val name: String,
    val fileCount: Int,
    val kind: FacetParamKind,
    val sourceName: String? = null,
)

/** 规范化角色所属出处名（trim 后空串归 null）。 */
internal fun FacetOption.normalizedSourceName(): String? =
    sourceName?.trim()?.takeIf { it.isNotEmpty() }

/**
 * Phase 5 D-12：统计当前角色列表中跨 >= 2 个不同非空 [FacetOption.sourceName] 的同名常规角色键
 * （`key.ifEmpty { name }`，仅统计 `kind == FacetParamKind.CHARACTER`）。
 */
internal fun disambiguatedCharacterKeys(options: List<FacetOption>): Set<String> {
    val sourcesByChar = LinkedHashMap<String, MutableSet<String>>()
    for (option in options) {
        if (option.kind != FacetParamKind.CHARACTER) continue
        val src = option.normalizedSourceName() ?: continue
        val charKey = option.key.ifEmpty { option.name }
        sourcesByChar.getOrPut(charKey) { LinkedHashSet() }.add(src)
    }
    return sourcesByChar.filterValues { it.size >= 2 }.keys
}

/** 判定当前角色选项是否触发 D-12 跨出处消歧（仅 kind=CHARACTER 且出处非空且同名跨 >= 2 出处）。 */
internal fun FacetOption.isDisambiguatedCharacter(disambiguatedKeys: Set<String>): Boolean {
    if (kind != FacetParamKind.CHARACTER) return false
    if (normalizedSourceName() == null) return false
    val charKey = key.ifEmpty { name }
    return charKey in disambiguatedKeys
}

/** D-12 胶囊展示名（不含计数）：触发消歧时返回「角色 (出处)」，否则保持原名。 */
fun FacetOption.displayLabel(disambiguatedKeys: Set<String> = emptySet()): String =
    if (isDisambiguatedCharacter(disambiguatedKeys)) {
        "$name (${normalizedSourceName()})"
    } else {
        name
    }

/** 候选回传的参数名（对应 GET /assets 的 source/authorId/character/work） */
enum class FacetParamKind {
    SOURCE,
    AUTHOR,
    CHARACTER,
    WORK,
}

/** 「其他」桶显示名（服务端兜底桶；协议只承诺 fileCount 降序、不承诺置底——前端恒置底并单测锁定） */
const val OTHER_BUCKET_NAME = "其他"

/**
 * 候选行排序：服务端已按 fileCount 降序，这里只兜底一件事——「其他」桶恒排末尾
 * （含 COS 作品/作者兜底桶；旧版 GUIDE_UI §全部页「'其他'药丸始终排在列表最下面」）。
 * 纯函数，Android 新增逻辑（openapi 不承诺），单测锁定。
 */
fun List<FacetOption>.withOtherBucketLast(): List<FacetOption> {
    val (others, rest) = partition { it.name == OTHER_BUCKET_NAME }
    return rest + others
}
