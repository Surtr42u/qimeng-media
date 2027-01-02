package media.qimeng.app.feature.detail.video

import android.content.ComponentCallbacks2
import media.qimeng.app.core.data.prefetch.BandwidthTier
import media.qimeng.app.core.data.prefetch.MemoryPressure
import media.qimeng.app.core.model.DetailSubtitle
import media.qimeng.app.core.model.SubtitleFormat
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

    @Test
    fun `海报态预解复用门控严格要求NORMAL内存非弱网非计费网且无在播宿主`() {
        assertTrue(
            shouldPreloadPosterVideo(
                memoryPressure = MemoryPressure.NORMAL,
                bandwidthTier = BandwidthTier.FAST,
                isMeteredNetwork = false,
                hasActivePlayerOwner = false,
            ),
        )
        assertTrue(
            shouldPreloadPosterVideo(
                memoryPressure = MemoryPressure.NORMAL,
                bandwidthTier = BandwidthTier.MEDIUM,
                isMeteredNetwork = false,
                hasActivePlayerOwner = false,
            ),
        )
        assertFalse(
            shouldPreloadPosterVideo(
                memoryPressure = MemoryPressure.MODERATE,
                bandwidthTier = BandwidthTier.FAST,
                isMeteredNetwork = false,
                hasActivePlayerOwner = false,
            ),
        )
        assertFalse(
            shouldPreloadPosterVideo(
                memoryPressure = MemoryPressure.CRITICAL,
                bandwidthTier = BandwidthTier.FAST,
                isMeteredNetwork = false,
                hasActivePlayerOwner = false,
            ),
        )
        assertFalse(
            shouldPreloadPosterVideo(
                memoryPressure = MemoryPressure.NORMAL,
                bandwidthTier = BandwidthTier.SLOW,
                isMeteredNetwork = false,
                hasActivePlayerOwner = false,
            ),
        )
        assertFalse(
            shouldPreloadPosterVideo(
                memoryPressure = MemoryPressure.NORMAL,
                bandwidthTier = BandwidthTier.FAST,
                isMeteredNetwork = true,
                hasActivePlayerOwner = false,
            ),
        )
        assertFalse(
            shouldPreloadPosterVideo(
                memoryPressure = MemoryPressure.NORMAL,
                bandwidthTier = BandwidthTier.FAST,
                isMeteredNetwork = false,
                hasActivePlayerOwner = true,
            ),
        )
    }

    @Test
    fun `PosterPreloadTracker 同源命中消费保护在播源 未消费离页与内存压力即时reset`() {
        val tracker = PosterPreloadTracker<String>()
        val subs = listOf(
            DetailSubtitle(
                lang = "zh",
                format = SubtitleFormat.ASS,
                sizeBytes = 1024L,
                url = "https://nas/s.ass",
                isDefault = true,
                label = "中文",
            ),
        )
        var resetCount = 0
        val addedItems = mutableListOf<String>()

        // 1. 首次海报态预加载：仅距离 0 且门控通过时放行
        assertTrue(
            tracker.beginPreload(
                ownerId = "v1:1",
                uri = "https://nas/v1.mp4",
                subtitles = subs,
                startPositionMs = 0L,
                createMediaItem = { "item:v1" },
                onResetPrevious = { resetCount++ },
                onAddAndInvalidate = { addedItems += it },
            ),
        )
        assertEquals(0, resetCount)
        assertEquals(listOf("item:v1"), addedItems)
        assertEquals(
            0L,
            tracker.targetStartPositionIfAllowed(
                rankingData = 0,
                memoryPressure = MemoryPressure.NORMAL,
                bandwidthTier = BandwidthTier.FAST,
                isMeteredNetwork = false,
                hasActivePlayerOwner = false,
            ),
        )
        // 非 0 距离一律不预加载
        assertNull(
            tracker.targetStartPositionIfAllowed(
                rankingData = 1,
                memoryPressure = MemoryPressure.NORMAL,
                bandwidthTier = BandwidthTier.FAST,
                isMeteredNetwork = false,
                hasActivePlayerOwner = false,
            ),
        )

        // 相同参数重复触发幂等短路
        assertFalse(
            tracker.beginPreload(
                ownerId = "v1:1",
                uri = "https://nas/v1.mp4",
                subtitles = subs,
                startPositionMs = 0L,
                createMediaItem = { "item:v1-dup" },
                onResetPrevious = { resetCount++ },
                onAddAndInvalidate = { addedItems += it },
            ),
        )
        assertEquals(1, addedItems.size)

        // 2. 起播同源命中：消费 MediaSource 并置 consumedByPlayer=true
        val consumed = tracker.consumeForPlayback(
            uri = "https://nas/v1.mp4",
            subtitles = subs,
            getMediaSource = { item -> "source:$item" },
            onDiscardUnrelated = { resetCount++ },
        )
        assertEquals("source:item:v1", consumed)
        assertTrue(tracker.isConsumedByPlayer)

        // 已消费后，海报离场 cancelForOwner 与非严重内存压力 clearUnconsumed 绝不误杀在播源
        assertFalse(tracker.cancelForOwner("v1:1") { resetCount++ })
        assertFalse(tracker.clearUnconsumed { resetCount++ })
        assertEquals(0, resetCount)

        // 3. 归还池 clearAll 彻底复位
        tracker.clearAll { resetCount++ }
        assertEquals(1, resetCount)
        assertFalse(tracker.hasActivePreload)

        // 4. 未消费项在离页/内存压力/切源错配时均立即 reset
        assertTrue(
            tracker.beginPreload(
                ownerId = "v2:1",
                uri = "https://nas/v2.mp4",
                subtitles = emptyList(),
                startPositionMs = 12_000L,
                createMediaItem = { "item:v2" },
                onResetPrevious = { resetCount++ },
                onAddAndInvalidate = { addedItems += it },
            ),
        )
        assertTrue(tracker.cancelForOwner("v2:1") { resetCount++ })
        assertEquals(2, resetCount)
        assertFalse(tracker.hasActivePreload)

        // 模拟切源未命中：丢弃旧预加载并回退 setMediaItem
        assertTrue(
            tracker.beginPreload(
                ownerId = "v3:1",
                uri = "https://nas/v3.mp4",
                subtitles = emptyList(),
                startPositionMs = 0L,
                createMediaItem = { "item:v3" },
                onResetPrevious = { resetCount++ },
                onAddAndInvalidate = { addedItems += it },
            ),
        )
        val miss = tracker.consumeForPlayback(
            uri = "https://nas/v4.mp4",
            subtitles = emptyList(),
            getMediaSource = { "source:$it" },
            onDiscardUnrelated = { resetCount++ },
        )
        assertNull(miss)
        assertEquals(3, resetCount)
        assertFalse(tracker.hasActivePreload)

        // 模拟内存压力清理未消费项
        tracker.beginPreload(
            ownerId = "v5:1",
            uri = "https://nas/v5.mp4",
            subtitles = emptyList(),
            startPositionMs = 0L,
            createMediaItem = { "item:v5" },
            onResetPrevious = { resetCount++ },
            onAddAndInvalidate = { addedItems += it },
        )
        assertTrue(tracker.clearUnconsumed { resetCount++ })
        assertEquals(4, resetCount)
    }

    @Test
    fun `PosterPreloadTracker 忽略exp和sig轮换避免SWR重拉且保留表示版本v变化失效`() {
        val tracker = PosterPreloadTracker<String>()
        val subV1 = listOf(
            DetailSubtitle(
                lang = "zh",
                format = SubtitleFormat.ASS,
                sizeBytes = 512L,
                url = "https://nas.example/media/sub/s1?exp=100&sig=aaa&v=1",
                isDefault = true,
                label = "中文",
            ),
        )
        val subV1Rotated = listOf(subV1[0].copy(url = "https://nas.example/media/sub/s1?exp=200&sig=bbb&v=1"))
        val subV2 = listOf(subV1[0].copy(url = "https://nas.example/media/sub/s1?exp=200&sig=bbb&v=2"))
        var resetCount = 0
        val addedItems = mutableListOf<String>()

        assertTrue(
            tracker.beginPreload(
                ownerId = "v1:1",
                uri = "https://nas.example/media/orig/a1?exp=100&sig=aaa&v=1",
                subtitles = subV1,
                startPositionMs = 5_000L,
                createMediaItem = { "item:a1-v1" },
                onResetPrevious = { resetCount++ },
                onAddAndInvalidate = { addedItems += it },
            ),
        )
        // SWR 刷新仅轮换 exp/sig：不重置、不重复预加载。
        assertFalse(
            tracker.beginPreload(
                ownerId = "v1:1",
                uri = "https://nas.example/media/orig/a1?exp=200&sig=bbb&v=1",
                subtitles = subV1Rotated,
                startPositionMs = 5_000L,
                createMediaItem = { "item:a1-v1-rotated" },
                onResetPrevious = { resetCount++ },
                onAddAndInvalidate = { addedItems += it },
            ),
        )
        assertEquals(0, resetCount)
        assertEquals(listOf("item:a1-v1"), addedItems)

        // 起播持新签 URL 仍能命中并消费预解复用源。
        val consumed = tracker.consumeForPlayback(
            uri = "https://nas.example/media/orig/a1?exp=300&sig=ccc&v=1",
            subtitles = subV1Rotated,
            getMediaSource = { "source:$it" },
            onDiscardUnrelated = { resetCount++ },
        )
        assertEquals("source:item:a1-v1", consumed)
        assertEquals(0, resetCount)

        // 表示版本 v= 变化或字幕版本变化时必须失效重拉。
        tracker.clearAll { resetCount++ }
        tracker.beginPreload(
            ownerId = "v1:2",
            uri = "https://nas.example/media/orig/a1?exp=100&sig=aaa&v=1",
            subtitles = subV1,
            startPositionMs = 0L,
            createMediaItem = { "item:old" },
            onResetPrevious = { resetCount++ },
            onAddAndInvalidate = { addedItems += it },
        )
        assertTrue(
            tracker.beginPreload(
                ownerId = "v1:2",
                uri = "https://nas.example/media/orig/a1?exp=200&sig=bbb&v=1",
                subtitles = subV2,
                startPositionMs = 0L,
                createMediaItem = { "item:new-sub" },
                onResetPrevious = { resetCount++ },
                onAddAndInvalidate = { addedItems += it },
            ),
        )
        assertEquals(2, resetCount)
        assertEquals("item:new-sub", addedItems.last())
    }

    @Test
    fun `PlayerScrubbingState 进入与多入口退出严格配对并支持强制复位防跨视频残留`() {
        val state = PlayerScrubbingState()
        val events = mutableListOf<String>()

        // 未进入时普通退出为 no-op
        assertFalse(
            state.exitScrubbing(
                setScrubbingModeEnabled = { events += "scrub:$it" },
                setExactSeekParameters = { events += "seek:EXACT" },
                force = false,
            ),
        )
        assertTrue(events.isEmpty())

        // 手势/进度条开始拖动：设置 CLOSEST_SYNC + 开启 ScrubbingMode（重复进入幂等）
        assertTrue(
            state.enterScrubbing(
                setScrubbingModeEnabled = { events += "scrub:$it" },
                setFastSeekParameters = { events += "seek:CLOSEST_SYNC" },
            ),
        )
        assertFalse(
            state.enterScrubbing(
                setScrubbingModeEnabled = { events += "scrub:$it" },
                setFastSeekParameters = { events += "seek:CLOSEST_SYNC" },
            ),
        )
        assertTrue(state.isScrubbingActive)
        assertEquals(listOf("seek:CLOSEST_SYNC", "scrub:true"), events)

        // 拖动结束/取消：先关闭 ScrubbingMode 再恢复 EXACT
        events.clear()
        assertTrue(
            state.exitScrubbing(
                setScrubbingModeEnabled = { events += "scrub:$it" },
                setExactSeekParameters = { events += "seek:EXACT" },
                force = false,
            ),
        )
        assertFalse(state.isScrubbingActive)
        assertEquals(listOf("scrub:false", "seek:EXACT"), events)

        // 切源/解绑/归还池强制复位（force=true）：即便本地标志已为 false 也强写关闭防残留
        events.clear()
        assertTrue(
            state.exitScrubbing(
                setScrubbingModeEnabled = { events += "scrub:$it" },
                setExactSeekParameters = { events += "seek:EXACT" },
                force = true,
            ),
        )
        assertEquals(listOf("scrub:false", "seek:EXACT"), events)
    }

    @Test
    fun `formatPlaybackTelemetry 输出脱敏格式并将负值钳制为零`() {
        val summary = formatPlaybackTelemetry(
            tier = VideoBufferTier.MEDIUM,
            bufferedAheadMs = 12_345L,
            allocatedBytes = 18 * 1024 * 1024,
            targetBufferBytes = 36 * 1024 * 1024,
            bandwidthTier = BandwidthTier.FAST,
            ewmaBytesPerSec = 2_500_000L,
        )
        assertEquals("tier=MEDIUM buf=12345ms alloc=18/36MB bw=FAST(20000kbps)", summary)

        val clamped = formatPlaybackTelemetry(
            tier = VideoBufferTier.FAST,
            bufferedAheadMs = -500L,
            allocatedBytes = -10,
            targetBufferBytes = 24 * 1024 * 1024,
            bandwidthTier = BandwidthTier.SLOW,
            ewmaBytesPerSec = -100L,
        )
        assertEquals("tier=FAST buf=0ms alloc=0/24MB bw=SLOW(0kbps)", clamped)
    }
}
