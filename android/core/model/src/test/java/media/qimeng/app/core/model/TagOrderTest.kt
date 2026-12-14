package media.qimeng.app.core.model

import org.junit.Assert.assertEquals
import org.junit.Test

class TagOrderTest {
    @Test
    fun chineseNamesUsePinyinOrderWithoutMutatingInput() {
        val tags = listOf("蓝色", "红色", "白色", "黑色").mapIndexed { index, name ->
            TagSummary(id = "t$index", name = name)
        }
        assertEquals(
            listOf("白色", "黑色", "红色", "蓝色"),
            orderTagsByName(tags, TagSummary::name, TagSummary::id).map { it.name },
        )
        assertEquals(listOf("蓝色", "红色", "白色", "黑色"), tags.map { it.name })
    }

    @Test
    fun embeddedNumbersUseNaturalOrderWithoutIntegerOverflow() {
        val tags = listOf("标签10", "标签100000000000000000000", "标签2", "标签1")
            .mapIndexed { index, name -> TagSummary(id = "t$index", name = name) }
        assertEquals(
            listOf("标签1", "标签2", "标签10", "标签100000000000000000000"),
            orderTagsByName(tags, TagSummary::name, TagSummary::id).map { it.name },
        )
    }

    @Test
    fun equalNamesHaveStableIdentityOrder() {
        val tags = listOf(TagSummary(id = "b", name = "同名"), TagSummary(id = "a", name = "同名"))
        val ordered = orderTagsByName(tags, TagSummary::name, TagSummary::id)
        assertEquals(listOf("a", "b"), ordered.map { it.id })
        assertEquals(ordered, orderTagsByName(tags.reversed(), TagSummary::name, TagSummary::id))
    }

    @Test
    fun prefixesAndZeroPaddedNumbersRemainDeterministic() {
        val tags = listOf("系列10", "系列02", "系列", "系列2", "系列0")
            .mapIndexed { index, name -> TagSummary(id = "t$index", name = name) }
        val ordered = orderTagsByName(tags, TagSummary::name, TagSummary::id)
        assertEquals("系列", ordered.first().name)
        assertEquals("系列0", ordered[1].name)
        assertEquals(setOf("系列02", "系列2"), ordered.subList(2, 4).map { it.name }.toSet())
        assertEquals("系列10", ordered.last().name)
    }

    @Test
    fun emptyAndSingleItemListsReturnCopies() {
        assertEquals(emptyList<TagSummary>(), orderTagsByName(emptyList(), TagSummary::name, TagSummary::id))
        val single = listOf(TagSummary(id = "t1", name = "单一"))
        assertEquals(single, orderTagsByName(single, TagSummary::name, TagSummary::id))
    }
}
