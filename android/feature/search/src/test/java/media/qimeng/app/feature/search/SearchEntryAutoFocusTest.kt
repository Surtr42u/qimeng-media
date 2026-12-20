package media.qimeng.app.feature.search

import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test

/**
 * 搜索页入口自动聚焦与拉起软键盘裁决单测（`BL-AND-1`）：
 * - 常规空白入口态首次进入：自动聚焦弹键盘；
 * - 携词深链直达结果态 / 详情返回结果态 / 已自动聚焦一次：绝不误弹键盘遮挡内容。
 */
class SearchEntryAutoFocusTest {

    @Test
    fun `无携词空白入口态首次进入时自动聚焦`() {
        assertTrue(
            shouldAutoFocusSearchEntry(
                initialQuery = null,
                phase = SearchPhase.EMPTY,
                hasAutoFocused = false,
            ),
        )
        assertTrue(
            shouldAutoFocusSearchEntry(
                initialQuery = "",
                phase = SearchPhase.EMPTY,
                hasAutoFocused = false,
            ),
        )
        assertTrue(
            shouldAutoFocusSearchEntry(
                initialQuery = "   ",
                phase = SearchPhase.EMPTY,
                hasAutoFocused = false,
            ),
        )
    }

    @Test
    fun `已完成过自动聚焦后不再重复弹键盘`() {
        assertFalse(
            shouldAutoFocusSearchEntry(
                initialQuery = null,
                phase = SearchPhase.EMPTY,
                hasAutoFocused = true,
            ),
        )
    }

    @Test
    fun `详情返回结果态时不重新弹键盘遮挡结果`() {
        assertFalse(
            shouldAutoFocusSearchEntry(
                initialQuery = null,
                phase = SearchPhase.RESULT,
                hasAutoFocused = true,
            ),
        )
        assertFalse(
            shouldAutoFocusSearchEntry(
                initialQuery = null,
                phase = SearchPhase.RESULT,
                hasAutoFocused = false,
            ),
        )
        assertFalse(
            shouldAutoFocusSearchEntry(
                initialQuery = null,
                phase = SearchPhase.SUGGEST,
                hasAutoFocused = false,
            ),
        )
    }

    @Test
    fun `携词深链直达时不自动弹键盘`() {
        assertFalse(
            shouldAutoFocusSearchEntry(
                initialQuery = "朱诺",
                phase = SearchPhase.EMPTY,
                hasAutoFocused = false,
            ),
        )
        assertFalse(
            shouldAutoFocusSearchEntry(
                initialQuery = "朱诺",
                phase = SearchPhase.RESULT,
                hasAutoFocused = false,
            ),
        )
    }
}
