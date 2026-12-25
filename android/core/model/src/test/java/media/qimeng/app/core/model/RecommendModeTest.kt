package media.qimeng.app.core.model

import org.junit.Assert.assertEquals
import org.junit.Test

/** 推荐模式 v2 三语义档位单测（ADR-0060）。 */
class RecommendModeTest {

    @Test
    fun `三模式枚举标签与协议值固定`() {
        assertEquals(listOf("smart", "focused", "explore"), RecommendMode.entries.map { it.apiValue })
        assertEquals(listOf("智能推荐", "精准对味", "探索发现"), RecommendMode.entries.map { it.label })
        assertEquals(RecommendMode.SMART, RecommendMode.DEFAULT)
    }

    @Test
    fun `缺省与未知值回落 SMART`() {
        assertEquals(RecommendMode.SMART, RecommendMode.fromApiValue(null))
        assertEquals(RecommendMode.SMART, RecommendMode.fromApiValue(""))
        assertEquals(RecommendMode.SMART, RecommendMode.fromApiValue("legacy_custom"))
        assertEquals(RecommendMode.FOCUSED, RecommendMode.fromApiValue("focused"))
        assertEquals(RecommendMode.EXPLORE, RecommendMode.fromApiValue("explore"))
    }
}
