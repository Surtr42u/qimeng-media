package media.qimeng.app.core.model

/**
 * 标签作用域（ADR-0060）：
 * - [VIDEO] 视频标签池（仅 `video` 资产）
 * - [IMAGE] 图集标签池（`image` 与 `animated_image` 动图资产）
 */
enum class TagScope(
    val apiValue: String,
    val label: String,
    val shortLabel: String,
) {
    VIDEO(apiValue = "video", label = "视频标签", shortLabel = "视频"),
    IMAGE(apiValue = "image", label = "图集标签", shortLabel = "图集");

    companion object {
        fun forMediaType(mediaType: MediaKind): TagScope = when (mediaType) {
            MediaKind.VIDEO -> VIDEO
            MediaKind.IMAGE, MediaKind.ANIMATED_IMAGE -> IMAGE
        }

        fun forMediaTypeOrNull(mediaType: MediaKind?): TagScope? =
            mediaType?.let(::forMediaType)

        fun fromApiValue(value: String?): TagScope =
            if (value == IMAGE.apiValue) IMAGE else VIDEO
    }
}

/** 删除含子标签的父标签时的服务端处置策略（`DELETE /api/v1/tags/{tagId}?childPolicy=`）。 */
enum class TagDeleteChildPolicy(val apiValue: String) {
    PROMOTE("promote"),
    CASCADE("cascade"),
}

/** 标签树最大深度（根=1、子=2、孙=3，ADR-0060）。 */
const val MAX_TAG_DEPTH = 3

/** 标签树节点（纯不可变值对象；同级按中文拼音与数字自然序排列）。 */
data class TagTreeNode<T>(
    val item: T,
    val depth: Int,
    val children: List<TagTreeNode<T>> = emptyList(),
    val descendantCount: Int = 0,
)

/**
 * 构建层级标签树（纯函数，无 IO）：
 * - 同级按 [orderTagsByName] 自然序排列；
 * - 防成环与孤儿丢失（缺失父级或成环节点安全提升为根节点）；
 * - 隐父可见子保活：当 [includeHidden] 为 `false` 时隐藏 `hidden=true` 节点本身，
 *   但将其可见子孙提升至当前层继续呈现，避免子树整枝失踪。
 */
fun <T> buildTagTree(
    tags: List<T>,
    includeHidden: Boolean = false,
    idOf: (T) -> String,
    nameOf: (T) -> String,
    parentIdOf: (T) -> String?,
    hiddenOf: (T) -> Boolean,
): List<TagTreeNode<T>> {
    if (tags.isEmpty()) return emptyList()
    val byId = LinkedHashMap<String, T>(tags.size)
    tags.forEach { tag ->
        val id = idOf(tag)
        if (id.isNotEmpty() && id !in byId) {
            byId[id] = tag
        }
    }
    if (byId.isEmpty()) return emptyList()

    val childrenMap = LinkedHashMap<String, MutableList<T>>()
    val rootCandidates = mutableListOf<T>()
    val cycleBreakRoots = mutableListOf<T>()

    byId.values.forEach { tag ->
        val id = idOf(tag)
        val rawParentId = parentIdOf(tag)?.trim()?.takeIf { it.isNotEmpty() }
        if (rawParentId == null || rawParentId == id || rawParentId !in byId) {
            rootCandidates += tag
        } else {
            childrenMap.getOrPut(rawParentId) { mutableListOf() } += tag
        }
    }

    val visited = mutableSetOf<String>()
    val visiting = mutableSetOf<String>()

    fun buildNodes(item: T, displayDepth: Int): List<TagTreeNode<T>> {
        val id = idOf(item)
        if (id in visited || id in visiting) return emptyList()
        visiting += id
        val orderedChildren = orderTagsByName(
            childrenMap[id].orEmpty(),
            nameOf = nameOf,
            idOf = idOf,
        )
        val nextDepth = if (!includeHidden && hiddenOf(item)) displayDepth else displayDepth + 1
        val builtChildren = orderedChildren.flatMap { child -> buildNodes(child, nextDepth) }
        visiting -= id
        visited += id

        if (!includeHidden && hiddenOf(item)) {
            return builtChildren
        }
        val descendantCount = builtChildren.sumOf { 1 + it.descendantCount }
        return listOf(
            TagTreeNode(
                item = item,
                depth = displayDepth,
                children = builtChildren,
                descendantCount = descendantCount,
            ),
        )
    }

    val result = mutableListOf<TagTreeNode<T>>()
    orderTagsByName(rootCandidates, nameOf = nameOf, idOf = idOf).forEach { root ->
        result += buildNodes(root, displayDepth = 1)
    }
    // 纯环路（没有任何节点指向空父）兜底：按自然序逐个破环提升为根，避免标签静默消失
    orderTagsByName(byId.values.toList(), nameOf = nameOf, idOf = idOf).forEach { candidate ->
        if (idOf(candidate) !in visited) {
            cycleBreakRoots += candidate
        }
    }
    cycleBreakRoots.forEach { root ->
        if (idOf(root) !in visited) {
            result += buildNodes(root, displayDepth = 1)
        }
    }
    return result
}

/** 沿 `parentId` 链向上收集祖先 ID（不含自身，成环安全）。 */
fun <T> collectAncestorIds(
    tagId: String,
    tags: List<T>,
    idOf: (T) -> String,
    parentIdOf: (T) -> String?,
): List<String> {
    if (tagId.isEmpty() || tags.isEmpty()) return emptyList()
    val byId = tags.associateBy(idOf)
    val ancestors = mutableListOf<String>()
    val seen = mutableSetOf(tagId)
    var currentParent = byId[tagId]?.let(parentIdOf)?.trim()?.takeIf { it.isNotEmpty() }
    while (currentParent != null && currentParent !in seen && currentParent in byId) {
        ancestors += currentParent
        seen += currentParent
        currentParent = byId[currentParent]?.let(parentIdOf)?.trim()?.takeIf { it.isNotEmpty() }
    }
    return ancestors
}

/** 向下收集全部子孙 ID（不含自身，成环安全）。 */
fun <T> collectDescendantIds(
    tagId: String,
    tags: List<T>,
    idOf: (T) -> String,
    parentIdOf: (T) -> String?,
): Set<String> {
    if (tagId.isEmpty() || tags.isEmpty()) return emptySet()
    val childrenMap = mutableMapOf<String, MutableList<String>>()
    tags.forEach { tag ->
        val id = idOf(tag)
        val parent = parentIdOf(tag)?.trim()?.takeIf { it.isNotEmpty() }
        if (parent != null && parent != id) {
            childrenMap.getOrPut(parent) { mutableListOf() } += id
        }
    }
    val descendants = linkedSetOf<String>()
    val queue = ArrayDeque<String>()
    queue.addLast(tagId)
    while (queue.isNotEmpty()) {
        val current = queue.removeFirst()
        childrenMap[current].orEmpty().forEach { childId ->
            if (childId != tagId && descendants.add(childId)) {
                queue.addLast(childId)
            }
        }
    }
    return descendants
}

/**
 * 详情页标签层级联动切换（纯函数）：
 * - 勾选子/孙标签时自动补齐全部祖先标签（保持既有顺序并去重）；
 * - 取消父标签时联动移除其全部子孙标签。
 */
fun <T> toggleTagIdWithHierarchy(
    currentIds: List<String>,
    targetId: String,
    tags: List<T>,
    idOf: (T) -> String,
    parentIdOf: (T) -> String?,
): List<String> {
    if (targetId in currentIds) {
        val toRemove = collectDescendantIds(targetId, tags, idOf, parentIdOf) + targetId
        return currentIds.filterNot { it in toRemove }
    }
    val ancestors = collectAncestorIds(targetId, tags, idOf, parentIdOf).asReversed()
    return (currentIds + ancestors + targetId).distinct()
}

/** 节点深度（根=1，成环安全）。 */
fun <T> tagDepth(
    tagId: String,
    tags: List<T>,
    idOf: (T) -> String,
    parentIdOf: (T) -> String?,
): Int = 1 + collectAncestorIds(tagId, tags, idOf, parentIdOf).size

/** 以 [tagId] 为根的子树高度（叶=1，父带叶=2，成环安全）。 */
fun <T> subtreeHeight(
    tagId: String,
    tags: List<T>,
    idOf: (T) -> String,
    parentIdOf: (T) -> String?,
): Int {
    val childrenMap = mutableMapOf<String, MutableList<String>>()
    tags.forEach { tag ->
        val id = idOf(tag)
        val parent = parentIdOf(tag)?.trim()?.takeIf { it.isNotEmpty() }
        if (parent != null && parent != id) {
            childrenMap.getOrPut(parent) { mutableListOf() } += id
        }
    }
    val visiting = mutableSetOf<String>()
    fun dfs(id: String): Int {
        if (!visiting.add(id)) return 0
        val maxChild = childrenMap[id].orEmpty().maxOfOrNull(::dfs) ?: 0
        visiting -= id
        return 1 + maxChild
    }
    return dfs(tagId).coerceAtLeast(1)
}

/**
 * 列出合法父标签候选（新建或改父级时用；按树前序返回 `(tag, depth)`）：
 * - 排除自身与自身全部子孙（禁自引用与成环）；
 * - 保证挂接后整棵子树总深度 ≤ [MAX_TAG_DEPTH]。
 */
fun <T> validParentCandidates(
    scopeTags: List<T>,
    editingTagId: String?,
    idOf: (T) -> String,
    nameOf: (T) -> String,
    parentIdOf: (T) -> String?,
): List<Pair<T, Int>> {
    val forbidden = if (editingTagId != null) {
        collectDescendantIds(editingTagId, scopeTags, idOf, parentIdOf) + editingTagId
    } else {
        emptySet()
    }
    val movingHeight = if (editingTagId != null) {
        subtreeHeight(editingTagId, scopeTags, idOf, parentIdOf)
    } else {
        1
    }
    val fullTree = buildTagTree(
        tags = scopeTags,
        includeHidden = true,
        idOf = idOf,
        nameOf = nameOf,
        parentIdOf = parentIdOf,
        hiddenOf = { false },
    )
    val candidates = mutableListOf<Pair<T, Int>>()
    fun visit(nodes: List<TagTreeNode<T>>) {
        nodes.forEach { node ->
            val id = idOf(node.item)
            if (id !in forbidden && node.depth + movingHeight <= MAX_TAG_DEPTH) {
                candidates += node.item to node.depth
                visit(node.children)
            }
        }
    }
    visit(fullTree)
    return candidates
}

/** 构建 [TagSummary] 层级树便捷入口。 */
fun List<TagSummary>.toTagSummaryTree(includeHidden: Boolean = false): List<TagTreeNode<TagSummary>> =
    buildTagTree(
        tags = this,
        includeHidden = includeHidden,
        idOf = TagSummary::id,
        nameOf = TagSummary::name,
        parentIdOf = TagSummary::parentId,
        hiddenOf = TagSummary::hidden,
    )

/** 构建 [TagChip] 层级树便捷入口。 */
fun List<TagChip>.toTagChipTree(includeHidden: Boolean = false): List<TagTreeNode<TagChip>> =
    buildTagTree(
        tags = this,
        includeHidden = includeHidden,
        idOf = TagChip::id,
        nameOf = TagChip::name,
        parentIdOf = TagChip::parentId,
        hiddenOf = TagChip::hidden,
    )
