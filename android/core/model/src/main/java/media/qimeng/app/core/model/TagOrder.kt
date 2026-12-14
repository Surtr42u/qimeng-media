package media.qimeng.app.core.model

import java.text.Collator
import java.util.Locale

private val TAG_NAME_PARTS = Regex("[0-9]+|[^0-9]+")

private data class TagSortEntry<T>(
    val item: T,
    val name: String,
    val id: String,
    val parts: List<String>,
)

/**
 * 标签多选池排序（双端统一口径：中文拼音顺序，连续数字按数值排列，完整名与 id 稳定 tie-break；
 * 不修改原列表、不依赖勾选状态。详情已挂标签 `detail.tags` 仍保持服务端关联时间倒序，不走此函数）。
 */
fun <T> orderTagsByName(
    tags: List<T>,
    nameOf: (T) -> String,
    idOf: (T) -> String,
): List<T> {
    if (tags.size <= 1) return tags.toList()
    val collator = Collator.getInstance(Locale.SIMPLIFIED_CHINESE)
    val entries = tags.map { item ->
        val name = nameOf(item)
        TagSortEntry(
            item = item,
            name = name,
            id = idOf(item),
            parts = TAG_NAME_PARTS.findAll(name).map { part -> part.value }.toList(),
        )
    }
    return entries.sortedWith { left, right ->
        val a = left.parts
        val b = right.parts
        var result = 0
        for (index in 0 until minOf(a.size, b.size)) {
            val x = a[index]
            val y = b[index]
            result = if (x.first() in '0'..'9' && y.first() in '0'..'9') {
                val nx = x.trimStart('0').ifEmpty { "0" }
                val ny = y.trimStart('0').ifEmpty { "0" }
                compareValues(nx.length, ny.length).takeIf { it != 0 } ?: nx.compareTo(ny)
            } else {
                collator.compare(x, y)
            }
            if (result != 0) break
        }
        if (result == 0) result = compareValues(a.size, b.size)
        if (result == 0) result = collator.compare(left.name, right.name)
        if (result == 0) result = left.id.compareTo(right.id)
        result
    }.map { it.item }
}
