package media.qimeng.app.feature.detail.video

import android.content.ComponentCallbacks2
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertSame
import org.junit.Assert.assertTrue
import org.junit.Test

/**
 * [VideoPlayerPoolCore] 纯 JVM 单测（P6.5-4c / D-23 #4 / 根因 #4）：
 * 锁定海报零实例化、全局单实例复用不重建、跨页抢占回收与防迟到误杀、闲置超时自动释放、
 * 以及 `onTrimMemory` 只杀空闲不杀在播宿主的契约。
 */
class VideoPlayerPoolTest {

    private class FakePlayer(val id: Int) {
        var resetCount = 0
        var released = false
    }

    private class Harness(idleTimeoutMs: Long = 30_000L) {
        var createCount = 0
        var scheduledDelayMs: Long? = null
        var pendingIdleAction: (() -> Unit)? = null
        var cancelledTimers = 0

        val pool = VideoPlayerPoolCore(
            idleTimeoutMs = idleTimeoutMs,
            createPlayer = {
                createCount++
                FakePlayer(createCount)
            },
            resetForReuse = { player ->
                player.resetCount++
            },
            releasePlayer = { player ->
                player.released = true
            },
            scheduleIdleRelease = { delayMs, action ->
                scheduledDelayMs = delayMs
                pendingIdleAction = action
                var cancelled = false
                {
                    if (!cancelled) {
                        cancelled = true
                        cancelledTimers++
                        if (pendingIdleAction === action) {
                            pendingIdleAction = null
                        }
                    }
                }
            },
        )

        fun triggerIdleTimeout() {
            val action = pendingIdleAction ?: error("No idle timer scheduled")
            pendingIdleAction = null
            action()
        }
    }

    @Test
    fun `海报态不借用时零实例创建`() {
        val harness = Harness()
        assertEquals(0, harness.createCount)
        assertFalse(harness.pool.hasInstance())
        assertNull(harness.pool.activeOwner())
    }

    @Test
    fun `离页归还后再进入新页面复用同一实例且不重建`() {
        val harness = Harness()

        val first = harness.pool.acquire("asset-a:1")
        assertEquals(1, harness.createCount)
        assertTrue(harness.pool.isBorrowedBy("asset-a:1"))

        harness.pool.release("asset-a:1")
        assertEquals(1, first.resetCount)
        assertFalse(first.released)
        assertNull(harness.pool.activeOwner())
        assertEquals(VideoPlayerPoolCore.DEFAULT_IDLE_TIMEOUT_MS, harness.scheduledDelayMs)

        // 闲置期未到期前由新宿主借用：取消计时器并复用同一实例，不重建、不额外 reset
        val second = harness.pool.acquire("asset-b:2")
        assertSame(first, second)
        assertEquals(1, harness.createCount)
        assertEquals(1, harness.cancelledTimers)
        assertNull(harness.pendingIdleAction)
        assertTrue(harness.pool.isBorrowedBy("asset-b:2"))
    }

    @Test
    fun `同宿主重复借用不触发复位以保留同源续播进度`() {
        val harness = Harness()
        val p1 = harness.pool.acquire("asset-a:1")
        val p2 = harness.pool.acquire("asset-a:1")
        assertSame(p1, p2)
        assertEquals(1, harness.createCount)
        assertEquals(0, p1.resetCount)
    }

    @Test
    fun `跨页抢占先通知旧宿主并复位再移交且旧宿主迟到release不误杀新宿主`() {
        val harness = Harness()
        var preemptedCount = 0

        val p1 = harness.pool.acquire("asset-a:1") {
            preemptedCount++
        }
        val p2 = harness.pool.acquire("asset-b:2")

        assertSame(p1, p2)
        assertEquals(1, harness.createCount)
        assertEquals(1, preemptedCount)
        assertEquals(1, p1.resetCount)
        assertFalse(harness.pool.isBorrowedBy("asset-a:1"))
        assertTrue(harness.pool.isBorrowedBy("asset-b:2"))

        // 模拟 Compose 转场窗口内旧宿主滞后 onDispose：不能影响新宿主 asset-b:2
        harness.pool.release("asset-a:1")
        assertTrue(harness.pool.isBorrowedBy("asset-b:2"))
        assertEquals(1, p2.resetCount)
        assertFalse(p2.released)
    }

    @Test
    fun `归还后闲置超时自动release且再次起播时可重新懒建`() {
        val harness = Harness(idleTimeoutMs = 30_000L)
        val first = harness.pool.acquire("asset-a:1")
        harness.pool.release("asset-a:1")
        assertTrue(harness.pool.hasInstance())

        harness.triggerIdleTimeout()

        assertTrue(first.released)
        assertFalse(harness.pool.hasInstance())

        val recreated = harness.pool.acquire("asset-c:3")
        assertEquals(2, harness.createCount)
        assertFalse(recreated.released)
        assertTrue(harness.pool.hasInstance())
    }

    @Test
    @Suppress("DEPRECATION")
    fun `onTrimMemory立即释放空闲池内实例但绝不误杀在播宿主`() {
        val trimLevels = listOf(
            ComponentCallbacks2.TRIM_MEMORY_UI_HIDDEN,
            ComponentCallbacks2.TRIM_MEMORY_BACKGROUND,
            ComponentCallbacks2.TRIM_MEMORY_MODERATE,
            ComponentCallbacks2.TRIM_MEMORY_RUNNING_LOW,
            ComponentCallbacks2.TRIM_MEMORY_RUNNING_CRITICAL,
            ComponentCallbacks2.TRIM_MEMORY_COMPLETE,
        )

        // 1. 活跃宿主借用中：任何 trim 级别都不得释放正在使用的播放器
        val activeHarness = Harness()
        val active = activeHarness.pool.acquire("asset-playing:1")
        for (level in trimLevels) {
            activeHarness.pool.onTrimMemory(level)
        }
        assertFalse(active.released)
        assertTrue(activeHarness.pool.hasInstance())
        assertTrue(activeHarness.pool.isBorrowedBy("asset-playing:1"))

        // 2. 非目标级别（如 0 / 未定义值）不释放空闲实例
        activeHarness.pool.release("asset-playing:1")
        activeHarness.pool.onTrimMemory(0)
        assertFalse(active.released)
        assertTrue(activeHarness.pool.hasInstance())

        // 3. 空闲池内实例在六种 trim 级别下均立即释放并取消闲置定时器
        for (level in trimLevels) {
            val idleHarness = Harness()
            val idlePlayer = idleHarness.pool.acquire("asset-x:$level")
            idleHarness.pool.release("asset-x:$level")
            idleHarness.pool.onTrimMemory(level)

            assertTrue("level=$level should release idle player", idlePlayer.released)
            assertFalse(idleHarness.pool.hasInstance())
            assertNull(idleHarness.pendingIdleAction)
        }
    }
}
