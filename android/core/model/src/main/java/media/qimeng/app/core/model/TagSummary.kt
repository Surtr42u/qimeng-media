package media.qimeng.app.core.model

/**
 * 标签（双域内置层级标签，ADR-0060；GET /tags / POST /tags / PATCH /tags/{id} / DELETE /tags/{id}）。
 */
data class TagSummary(
    val id: String,
    val name: String,
    val scope: TagScope = TagScope.VIDEO,
    val parentId: String? = null,
    val hidden: Boolean = false,
    val fileCount: Int = 0,
)
