package media.qimeng.app.core.data.diagnostics

import kotlinx.coroutines.test.StandardTestDispatcher
import kotlinx.coroutines.test.UnconfinedTestDispatcher
import kotlinx.coroutines.test.advanceTimeBy
import kotlinx.coroutines.test.runCurrent
import kotlinx.coroutines.test.runTest
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test

/**
 * [PlayerBreadcrumbTracker] 有界状态快照、面包屑环形缓存、3s 实时停顿定时器、
 * 60s 连续重缓冲升级、`onSeek` 与遥测摘要透传单测（`OBS-2` / `OBS-3` / `BL-DIAG-1`）。
 */
class PlayerBreadcrumbTrackerTest {

    private class RecordingBundleSender : DiagnosticBundleSender {
        val sent = mutableListOf<PendingDiagnosticBundle>()

        override suspend fun send(bundle: PendingDiagnosticBundle): DiagnosticBundleSendResult {
            sent += bundle
            return DiagnosticBundleSendResult.SUCCESS
        }
    }

    @Test
    fun `initial snapshot is null before any player activity`() {
        val tracker = PlayerBreadcrumbTracker()
        assertNull(tracker.latestSnapshot())
        assertTrue(tracker.recentBreadcrumbs().isEmpty())
    }

    @Test
    fun `tracks lifecycle transitions and caps breadcrumbs at 20 and snapshot at 256 chars`() {
        val tracker = PlayerBreadcrumbTracker()
        tracker.onAcquire("asset-100")
        tracker.onPrepare(startPositionMs = 5_000L, subtitleCount = 1)
        tracker.onSurfaceChanged(attached = true, host = "stage")
        tracker.onPlaybackStateChanged("BUFFERING", 5_000L, playWhenReady = true, isPlaying = false)
        tracker.onPlaybackStateChanged("READY", 5_000L, playWhenReady = true, isPlaying = true)
        tracker.onFirstFrameRendered(5_050L)
        tracker.onFullscreenChanged(true)
        tracker.onRebuffer(12_300L)

        val snap = tracker.latestSnapshot()
        assertNotNull(snap)
        assertTrue(snap!!.contains("state=READY"))
        assertTrue(snap.contains("pos=12300ms"))
        assertTrue(snap.contains("surface=attached"))
        assertTrue(snap.contains("fs=true"))
        assertTrue(snap.contains("frame=1"))
        assertTrue(snap.length <= PlayerBreadcrumbTracker.MAX_PLAYER_STATE_LENGTH)

        // 再追加超过 20 条面包屑，验证队列严格有界且丢最旧
        repeat(25) { idx ->
            tracker.onPlaybackStateChanged("READY", idx * 1000L, playWhenReady = true, isPlaying = true)
        }
        val trail = tracker.recentBreadcrumbs()
        assertEquals(PlayerBreadcrumbTracker.MAX_BREADCRUMBS, trail.size)
        assertTrue(trail.last().contains("24000ms"))

        // 即使错误码很长也严格截断在 256 字符内
        tracker.onPlayerError("E".repeat(300), 24_000L)
        val errorSnap = tracker.latestSnapshot()!!
        assertTrue(errorSnap.length <= PlayerBreadcrumbTracker.MAX_PLAYER_STATE_LENGTH)
    }

    @Test
    fun `release resets active flags while keeping breadcrumb history`() {
        val tracker = PlayerBreadcrumbTracker()
        tracker.onAcquire("asset-1")
        tracker.onSurfaceChanged(attached = true, host = "fullscreen")
        tracker.onFullscreenChanged(true)
        tracker.onRelease("asset-1")

        val snap = tracker.latestSnapshot()!!
        assertTrue(snap.contains("state=IDLE"))
        assertTrue(snap.contains("surface=detached"))
        assertTrue(snap.contains("fs=false"))
        assertTrue(tracker.recentBreadcrumbs().last().startsWith("release("))
    }

    @Test
    fun `realtime 3s buffering timer triggers PLAYER_STALL while still buffering without duplicate on READY`() = runTest {
        var nowMs = 1_000L
        val timeline = DiagnosticTimelineBuffer(clockMs = { nowMs }, maxEvents = 50)
        val sender = RecordingBundleSender()
        val manager = DiagnosticBundleManager(
            sender = sender,
            store = InMemoryDiagnosticBundleStore(),
            timelineBuffer = timeline,
            deviceContext = DiagnosticDeviceContext.EMPTY,
            memoryInfoProvider = DiagnosticMemoryInfoProvider.EMPTY,
            scopeCoroutineContext = UnconfinedTestDispatcher(testScheduler),
            clockMs = { nowMs },
            monotonicClockMs = { nowMs },
            uuidProvider = { "stall-live-$nowMs" },
        )
        val tracker = PlayerBreadcrumbTracker(
            timelineBuffer = timeline,
            bundleManager = manager,
            clockMs = { nowMs },
            stallTimerContext = StandardTestDispatcher(testScheduler),
        )

        tracker.onAcquire("vid-live")
        tracker.onPlaybackStateChanged(
            state = "BUFFERING",
            positionMs = 4_000L,
            playWhenReady = true,
            isPlaying = false,
            telemetry = "tier=FAST buf=120ms alloc=4/24MB bw=FAST(20000kbps)",
        )

        advanceTimeBy(PlayerBreadcrumbTracker.STALL_TRIGGER_THRESHOLD_MS - 1L)
        nowMs += PlayerBreadcrumbTracker.STALL_TRIGGER_THRESHOLD_MS - 1L
        runCurrent()
        assertTrue(sender.sent.isEmpty())

        // 满 3 秒仍停留在 BUFFERING（未退出/未恢复）时实时触发
        advanceTimeBy(1L)
        nowMs += 1L
        runCurrent()
        assertEquals(1, sender.sent.size)
        val bundle = sender.sent.single()
        assertEquals(DiagnosticTrigger.PLAYER_STALL, bundle.trigger)
        assertTrue(bundle.summary.contains("tier=FAST"))
        assertTrue(bundle.summary.contains("alloc=4/24MB"))

        // 随后恢复 READY 不得重复触发第二份停顿包
        nowMs += 1_000L
        tracker.onPlaybackStateChanged("READY", 4_000L, playWhenReady = true, isPlaying = true)
        assertEquals(1, sender.sent.size)
    }

    @Test
    fun `realtime buffering timer cancels on recovery pause first frame error preempt release acquire and prepare`() = runTest {
        var nowMs = 1_000L
        val timeline = DiagnosticTimelineBuffer(clockMs = { nowMs }, maxEvents = 50)
        val sender = RecordingBundleSender()
        val manager = DiagnosticBundleManager(
            sender = sender,
            store = InMemoryDiagnosticBundleStore(),
            timelineBuffer = timeline,
            deviceContext = DiagnosticDeviceContext.EMPTY,
            memoryInfoProvider = DiagnosticMemoryInfoProvider.EMPTY,
            scopeCoroutineContext = UnconfinedTestDispatcher(testScheduler),
            clockMs = { nowMs },
            monotonicClockMs = { nowMs },
            uuidProvider = { "cancel-$nowMs" },
        )
        val tracker = PlayerBreadcrumbTracker(
            timelineBuffer = timeline,
            bundleManager = manager,
            clockMs = { nowMs },
            stallTimerContext = StandardTestDispatcher(testScheduler),
        )

        val cancelActions = listOf<() -> Unit>(
            { tracker.onPlaybackStateChanged("READY", 1_000L, playWhenReady = true, isPlaying = true) },
            { tracker.onPlaybackStateChanged("BUFFERING", 1_000L, playWhenReady = false, isPlaying = false) },
            { tracker.onFirstFrameRendered(1_000L) },
            { tracker.onPreempted("vid-cancel") },
            { tracker.onRelease("vid-cancel") },
            { tracker.onAcquire("vid-next") },
            { tracker.onPrepare(0L) },
        )
        for (cancel in cancelActions) {
            tracker.onAcquire("vid-cancel")
            tracker.onPlaybackStateChanged("BUFFERING", 1_000L, playWhenReady = true, isPlaying = false)
            advanceTimeBy(1_500L)
            nowMs += 1_500L
            runCurrent()
            cancel()
            advanceTimeBy(5_000L)
            nowMs += 5_000L
            runCurrent()
            assertTrue("expected no PLAYER_STALL after cancel action", sender.sent.isEmpty())
        }

        // onPlayerError 取消停顿定时器且只上报 PLAYER_ERROR
        tracker.onAcquire("vid-err")
        tracker.onPlaybackStateChanged("BUFFERING", 2_000L, playWhenReady = true, isPlaying = false)
        advanceTimeBy(1_000L)
        nowMs += 1_000L
        runCurrent()
        tracker.onPlayerError(
            errorCode = "ERROR_CODE_IO_TIMEOUT",
            positionMs = 2_000L,
            telemetry = "tier=MEDIUM buf=0ms alloc=12/36MB token=secret-tok",
        )
        advanceTimeBy(5_000L)
        nowMs += 5_000L
        runCurrent()
        assertEquals(1, sender.sent.size)
        val errBundle = sender.sent.single()
        assertEquals(DiagnosticTrigger.PLAYER_ERROR, errBundle.trigger)
        assertTrue(errBundle.summary.contains("alloc=12/36MB"))
        assertFalse(errBundle.summary.contains("secret-tok"))
    }

    @Test
    fun `rebuffer burst escalates after 2 rebuffers within 60s and resets on session boundaries`() = runTest {
        var nowMs = 10_000L
        val timeline = DiagnosticTimelineBuffer(clockMs = { nowMs }, maxEvents = 50)
        val sender = RecordingBundleSender()
        val manager = DiagnosticBundleManager(
            sender = sender,
            store = InMemoryDiagnosticBundleStore(),
            timelineBuffer = timeline,
            deviceContext = DiagnosticDeviceContext.EMPTY,
            memoryInfoProvider = DiagnosticMemoryInfoProvider.EMPTY,
            scopeCoroutineContext = UnconfinedTestDispatcher(testScheduler),
            clockMs = { nowMs },
            monotonicClockMs = { nowMs },
            uuidProvider = { "burst-$nowMs" },
        )
        val tracker = PlayerBreadcrumbTracker(
            timelineBuffer = timeline,
            bundleManager = manager,
            clockMs = { nowMs },
            stallTimerContext = null,
        )

        // 单次短重缓冲不升级；onPrepare 清空窗口后再来 1 次也不升级
        tracker.onAcquire("vid-burst")
        tracker.onRebuffer(1_000L, telemetry = "tier=FAST buf=300ms alloc=10/24MB")
        assertTrue(sender.sent.isEmpty())
        tracker.onPrepare(0L)
        nowMs += 5_000L
        tracker.onRebuffer(2_000L, telemetry = "tier=MEDIUM buf=250ms alloc=16/36MB")
        assertTrue(sender.sent.isEmpty())

        // 超过 60s 窗口后旧记录过期，仍不升级
        nowMs += PlayerBreadcrumbTracker.REBUFFER_BURST_WINDOW_MS
        tracker.onRebuffer(3_000L, telemetry = "tier=MEDIUM buf=200ms alloc=20/36MB")
        assertTrue(sender.sent.isEmpty())

        // 60s 窗口内第二次重缓冲触发 PLAYER_STALL 升级
        nowMs += 10_000L
        tracker.onRebuffer(4_500L, telemetry = "tier=SLOW buf=100ms alloc=24/48MB")
        assertEquals(1, sender.sent.size)
        val burstBundle = sender.sent.single()
        assertEquals(DiagnosticTrigger.PLAYER_STALL, burstBundle.trigger)
        assertTrue(burstBundle.summary.contains("rebuffer burst"))
        assertTrue(burstBundle.summary.contains("count=2"))
        assertTrue(burstBundle.summary.contains("pos=4500ms"))
        assertTrue(burstBundle.summary.contains("alloc=24/48MB"))
        assertNotNull(timeline.snapshot().firstOrNull { it.name == "player_rebuffer_burst" })
    }

    @Test
    fun `onSeek records breadcrumb and player_seek event and telemetry clears on acquire and release`() {
        val timeline = DiagnosticTimelineBuffer(clockMs = { 5_000L }, maxEvents = 50)
        val tracker = PlayerBreadcrumbTracker(
            timelineBuffer = timeline,
            bundleManager = null,
            clockMs = { 5_000L },
            stallTimerContext = null,
        )

        tracker.onAcquire("vid-seek")
        tracker.onPlaybackStateChanged(
            state = "READY",
            positionMs = 1_000L,
            playWhenReady = true,
            isPlaying = true,
            telemetry = "tier=FAST buf=8000ms alloc=8/24MB",
        )
        tracker.onSeek(fromPositionMs = 1_000L, toPositionMs = 25_000L, reason = "seek_adj")
        assertTrue(tracker.recentBreadcrumbs().contains("seek(1000->25000,seek_adj)"))
        val seekEvent = timeline.snapshot().last()
        assertEquals(DiagnosticTimelineBuffer.KIND_PLAYER, seekEvent.kind)
        assertEquals("player_seek", seekEvent.name)
        assertTrue(seekEvent.detail.orEmpty().contains("from=1000ms to=25000ms reason=seek_adj"))

        // onRelease / onAcquire 清空 cached telemetry，后续无 telemetry 的事件不回填旧值
        tracker.onRelease("vid-seek")
        tracker.onAcquire("vid-new")
        tracker.onPlaybackStateChanged("READY", 0L, playWhenReady = true, isPlaying = true)
        val afterReset = timeline.snapshot().last()
        assertEquals("player_state", afterReset.name)
        assertFalse(afterReset.detail.orEmpty().contains("alloc=8/24MB"))
    }

    @Test
    fun `onPlayWhenReadyChanged cancels stall timer on pause and arms timer on resume while buffering`() = runTest {
        var nowMs = 50_000L
        val timeline = DiagnosticTimelineBuffer(clockMs = { nowMs }, maxEvents = 50)
        val sender = RecordingBundleSender()
        val manager = DiagnosticBundleManager(
            sender = sender,
            store = InMemoryDiagnosticBundleStore(),
            timelineBuffer = timeline,
            deviceContext = DiagnosticDeviceContext.EMPTY,
            memoryInfoProvider = DiagnosticMemoryInfoProvider.EMPTY,
            scopeCoroutineContext = UnconfinedTestDispatcher(testScheduler),
            clockMs = { nowMs },
            monotonicClockMs = { nowMs },
            uuidProvider = { "pwr-$nowMs" },
        )
        val tracker = PlayerBreadcrumbTracker(
            timelineBuffer = timeline,
            bundleManager = manager,
            clockMs = { nowMs },
            stallTimerContext = StandardTestDispatcher(testScheduler),
        )

        // 1) BUFFERING && pwr=true 武装定时器后，1.5s 时经 onPlayWhenReadyChanged(false) 暂停，不应误发停顿包
        tracker.onAcquire("vid-pwr")
        tracker.onPlaybackStateChanged("BUFFERING", 1_000L, playWhenReady = true, isPlaying = false)
        advanceTimeBy(1_500L)
        nowMs += 1_500L
        runCurrent()
        tracker.onPlayWhenReadyChanged(playWhenReady = false, positionMs = 1_000L)
        advanceTimeBy(5_000L)
        nowMs += 5_000L
        runCurrent()
        assertTrue("pause while buffering must cancel stall timer", sender.sent.isEmpty())

        // 2) 仍在 BUFFERING 态经 onPlayWhenReadyChanged(true) 起播后，持续 3s 应实时武装并触发 PLAYER_STALL
        tracker.onPlayWhenReadyChanged(
            playWhenReady = true,
            positionMs = 1_000L,
            telemetry = "tier=MEDIUM buf=0ms alloc=18/36MB",
        )
        advanceTimeBy(PlayerBreadcrumbTracker.STALL_TRIGGER_THRESHOLD_MS)
        nowMs += PlayerBreadcrumbTracker.STALL_TRIGGER_THRESHOLD_MS
        runCurrent()
        assertEquals(1, sender.sent.size)
        val stallBundle = sender.sent.single()
        assertEquals(DiagnosticTrigger.PLAYER_STALL, stallBundle.trigger)
        assertTrue(stallBundle.summary.contains("alloc=18/36MB"))
    }
}
