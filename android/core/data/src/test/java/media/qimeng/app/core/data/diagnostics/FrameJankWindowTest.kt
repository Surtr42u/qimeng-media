package media.qimeng.app.core.data.diagnostics

import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test

/**
 * [FrameJankWindow] 10 秒滑窗掉帧 / 冻结帧统计核单测（`BL-DIAG-1`）。
 */
class FrameJankWindowTest {

    @Test
    fun `frames at or below 100ms are ignored`() {
        val window = FrameJankWindow()
        repeat(50) { idx ->
            val result = window.recordFrame(timestampMs = idx * 16L, durationMs = 100L)
            assertFalse(result.isJank)
            assertFalse(result.isFrozen)
            assertFalse(result.shouldTriggerBundle)
        }
    }

    @Test
    fun `three frozen frames within 10s trigger jank bundle and reset window`() {
        val window = FrameJankWindow()

        val first = window.recordFrame(timestampMs = 1_000L, durationMs = 701L)
        assertTrue(first.isJank)
        assertTrue(first.isFrozen)
        assertFalse(first.shouldTriggerBundle)
        assertEquals(1, first.frozenCountInWindow)

        val second = window.recordFrame(timestampMs = 5_000L, durationMs = 850L)
        assertTrue(second.isFrozen)
        assertFalse(second.shouldTriggerBundle)
        assertEquals(2, second.frozenCountInWindow)

        val third = window.recordFrame(timestampMs = 11_000L, durationMs = 900L)
        assertTrue(third.isFrozen)
        assertTrue(third.shouldTriggerBundle)
        assertEquals(3, third.frozenCountInWindow)

        // 触发后窗口清空，下一帧从 1 重新计数
        val afterReset = window.recordFrame(timestampMs = 11_500L, durationMs = 750L)
        assertFalse(afterReset.shouldTriggerBundle)
        assertEquals(1, afterReset.frozenCountInWindow)
    }

    @Test
    fun `ten jank frames within 10s trigger bundle while older frames expire`() {
        val window = FrameJankWindow()

        // 前 2 帧在 t=0、t=100，到 t=10_500 时已滚出 10 秒滑窗
        window.recordFrame(timestampMs = 0L, durationMs = 150L)
        window.recordFrame(timestampMs = 100L, durationMs = 160L)

        // t=10_500..11_300 再来 9 帧掉帧，此时窗口内只有 9 帧，不得触发
        repeat(9) { idx ->
            val result = window.recordFrame(timestampMs = 10_500L + idx * 100L, durationMs = 140L)
            assertTrue(result.isJank)
            assertFalse(result.isFrozen)
            assertFalse(result.shouldTriggerBundle)
            assertEquals(idx + 1, result.jankCountInWindow)
        }

        // 第 10 帧滑窗内掉帧，命中阈值触发
        val trigger = window.recordFrame(timestampMs = 11_400L, durationMs = 180L)
        assertTrue(trigger.shouldTriggerBundle)
        assertEquals(10, trigger.jankCountInWindow)
    }
}
