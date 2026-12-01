package media.qimeng.app.feature.search

import androidx.compose.ui.text.TextRange
import androidx.compose.ui.text.input.TextFieldValue
import org.junit.Assert.assertEquals
import org.junit.Assert.assertNull
import org.junit.Test

/**
 * 搜索框 [TextFieldValue] 状态同步纯函数单测（P3-2b）：
 * - 手打输入/移动光标时透传并保留 IME composition 与中间光标；
 * - 外部替换文本（点击词丸/深链/返回清词）时将光标置到新文本末尾并清除 composition；
 * - 点击清空按钮时文本置空、光标归零、composition 置 null，且重复同文本重组不覆盖中间光标。
 */
class SearchTextFieldStateTest {

    @Test
    fun `同文本同步保留 IME composition 与中间光标位置`() {
        val composing = TextFieldValue(
            text = "nihao",
            selection = TextRange(2),
            composition = TextRange(0, 5),
        )

        val synced = syncSearchTextFieldValue(current = composing, externalQuery = "nihao")

        assertEquals(composing, synced)
        assertEquals(TextRange(2), synced.selection)
        assertEquals(TextRange(0, 5), synced.composition)
    }

    @Test
    fun `外部点击词丸替换文本时将光标置尾并清空 composition`() {
        val composing = TextFieldValue(
            text = "zhu",
            selection = TextRange(1),
            composition = TextRange(0, 3),
        )

        val replaced = syncSearchTextFieldValue(current = composing, externalQuery = "朱诺")

        assertEquals("朱诺", replaced.text)
        assertEquals(TextRange(2), replaced.selection)
        assertNull(replaced.composition)
    }

    @Test
    fun `点击清空返回空文本零光标且无 composition`() {
        val cleared = clearSearchTextFieldValue()

        assertEquals("", cleared.text)
        assertEquals(TextRange.Zero, cleared.selection)
        assertNull(cleared.composition)

        // 清空后重复同空文本同步保持零光标不变
        assertEquals(cleared, syncSearchTextFieldValue(current = cleared, externalQuery = ""))
    }

    @Test
    fun `重复同文本重组不覆盖用户手动移至中间的光标`() {
        val middleCursor = TextFieldValue(
            text = "守望先锋 朱诺",
            selection = TextRange(4),
            composition = null,
        )

        val synced = syncSearchTextFieldValue(current = middleCursor, externalQuery = "守望先锋 朱诺")

        assertEquals(middleCursor, synced)
        assertEquals(TextRange(4), synced.selection)
        assertNull(synced.composition)
    }
}
