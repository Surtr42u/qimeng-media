package media.qimeng.app.core.model

import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Test

/** 双域层级标签树纯函数单测（ADR-0060）。 */
class TagTreeTest {

    private fun tag(
        id: String,
        name: String,
        parentId: String? = null,
        hidden: Boolean = false,
        scope: TagScope = TagScope.IMAGE,
    ) = TagSummary(id = id, name = name, scope = scope, parentId = parentId, hidden = hidden)

    @Test
    fun `媒体类型映射作用域_动图归图集池`() {
        assertEquals(TagScope.VIDEO, TagScope.forMediaType(MediaKind.VIDEO))
        assertEquals(TagScope.IMAGE, TagScope.forMediaType(MediaKind.IMAGE))
        assertEquals(TagScope.IMAGE, TagScope.forMediaType(MediaKind.ANIMATED_IMAGE))
        assertEquals(TagScope.VIDEO, TagScope.fromApiValue("video"))
        assertEquals(TagScope.IMAGE, TagScope.fromApiValue("image"))
        assertEquals(TagScope.VIDEO, TagScope.fromApiValue(null))
    }

    @Test
    fun `建树按自然序排序并计算后代计数`() {
        val list = listOf(
            tag("g2", "高跟靴", parentId = "c1"),
            tag("g1", "过膝靴", parentId = "c1"),
            tag("c1", "长靴", parentId = "r1"),
            tag("r1", "高跟鞋"),
            tag("r2", "丝袜"),
            tag("r10", "标签10"),
            tag("r2n", "标签2"),
        )
        val tree = list.toTagSummaryTree(includeHidden = false)
        assertEquals(listOf("标签2", "标签10", "高跟鞋", "丝袜"), tree.map { it.item.name })
        val heels = tree.first { it.item.id == "r1" }
        assertEquals(1, heels.depth)
        assertEquals(3, heels.descendantCount)
        assertEquals(listOf("c1"), heels.children.map { it.item.id })
        assertEquals(listOf("g2", "g1"), heels.children.single().children.map { it.item.id })
    }

    @Test
    fun `隐父可见子保活_隐藏父节点但保留其可见子孙`() {
        val list = listOf(
            tag("r", "高跟鞋", hidden = true),
            tag("c", "长靴", parentId = "r", hidden = false),
            tag("g", "过膝靴", parentId = "c", hidden = false),
            tag("leafHidden", "隐叶", hidden = true),
        )
        val visibleTree = list.toTagSummaryTree(includeHidden = false)
        assertEquals(listOf("c"), visibleTree.map { it.item.id })
        assertEquals(1, visibleTree.single().depth)
        assertEquals(listOf("g"), visibleTree.single().children.map { it.item.id })
        assertEquals(2, visibleTree.single().children.single().depth)

        val fullTree = list.toTagSummaryTree(includeHidden = true)
        assertEquals(listOf("r", "leafHidden"), fullTree.map { it.item.id })
        assertEquals(listOf("c"), fullTree.first().children.map { it.item.id })
    }

    @Test
    fun `成环防护不会死循环且不丢失节点`() {
        val cyclic = listOf(
            tag("a", "甲", parentId = "b"),
            tag("b", "乙", parentId = "a"),
            tag("self", "自指", parentId = "self"),
        )
        val tree = cyclic.toTagSummaryTree(includeHidden = true)
        val ids = buildList {
            fun walk(nodes: List<TagTreeNode<TagSummary>>) {
                nodes.forEach {
                    add(it.item.id)
                    walk(it.children)
                }
            }
            walk(tree)
        }.toSet()
        assertEquals(setOf("a", "b", "self"), ids)
    }

    @Test
    fun `勾子补祖先_取消父联删子孙`() {
        val list = listOf(
            tag("r", "高跟鞋"),
            tag("c", "长靴", parentId = "r"),
            tag("g", "过膝靴", parentId = "c"),
            tag("other", "黑丝"),
        )
        val checked = toggleTagIdWithHierarchy(
            currentIds = listOf("other"),
            targetId = "g",
            tags = list,
            idOf = TagSummary::id,
            parentIdOf = TagSummary::parentId,
        )
        assertEquals(listOf("other", "r", "c", "g"), checked)

        val unchecked = toggleTagIdWithHierarchy(
            currentIds = checked,
            targetId = "c",
            tags = list,
            idOf = TagSummary::id,
            parentIdOf = TagSummary::parentId,
        )
        assertEquals(listOf("other", "r"), unchecked)
    }

    @Test
    fun `父候选校验限制最大3级且排除自身与子孙`() {
        val list = listOf(
            tag("r1", "高跟鞋"),
            tag("c1", "长靴", parentId = "r1"),
            tag("g1", "过膝靴", parentId = "c1"),
            tag("r2", "丝袜"),
            tag("c2", "黑丝", parentId = "r2"),
        )
        // 新建标签：只能挂在 1/2 级下，3 级叶 g1 不可作父
        val forNew = validParentCandidates(
            scopeTags = list,
            editingTagId = null,
            idOf = TagSummary::id,
            nameOf = TagSummary::name,
            parentIdOf = TagSummary::parentId,
        ).map { it.first.id }
        assertEquals(listOf("r1", "c1", "r2", "c2"), forNew)

        // 移动高度为 2 的 c1（含 g1）：自身/子孙排除，且只能挂到 1 级根下（r2）
        val forMovingC1 = validParentCandidates(
            scopeTags = list,
            editingTagId = "c1",
            idOf = TagSummary::id,
            nameOf = TagSummary::name,
            parentIdOf = TagSummary::parentId,
        ).map { it.first.id }
        assertEquals(listOf("r1", "r2"), forMovingC1)

        // 移动高度为 3 的 r1：无可挂父级
        val forMovingR1 = validParentCandidates(
            scopeTags = list,
            editingTagId = "r1",
            idOf = TagSummary::id,
            nameOf = TagSummary::name,
            parentIdOf = TagSummary::parentId,
        )
        assertTrue(forMovingR1.isEmpty())
    }
}
