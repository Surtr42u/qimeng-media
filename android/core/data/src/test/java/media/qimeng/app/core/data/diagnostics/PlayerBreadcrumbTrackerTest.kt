package media.qimeng.app.core.data.diagnostics

import org.junit.Assert.assertEquals
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test

/**
 * [PlayerBreadcrumbTracker] 有界状态快照与面包屑环形缓存单测（`OBS-2` / `OBS-3`）。
 */
class PlayerBreadcrumbTrackerTest {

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
}
