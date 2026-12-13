package media.qimeng.app.core.data.events

import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotEquals
import org.junit.Assert.assertTrue
import org.junit.Test

/**
 * 数据新鲜度信号汇单测（ADR-0029 + P6.5-4a OBS-1）：
 * - 三类变更事件各自计数、互不串扰；
 * - `metadataOnly = true` 的 `library.changed` 仅记观测计数，不失效资产集合；
 * - `onStreamOpened()` 区分首次/短时重连（< 5m 不 bump）与长时断线重连（>= 5m 补偿 bump）；
 * - `onStreamClosed()` 只在 true -> false 跃迁记录断线起点。
 */
class DataFreshnessSignalTest {

    @Test
    fun `初始快照为零值 - 未收到任何事件时三门全新鲜基线且流未连接`() {
        val signal = DataFreshnessSignal()
        assertEquals(FreshnessSnapshot.ZERO, signal.snapshot())
        assertFalse(signal.isStreamConnected())
        assertEquals(0L, signal.metadataOnlyLibraryCount())
    }

    @Test
    fun `三类事件各自计数且metadataOnly不触发library失效`() {
        val signal = DataFreshnessSignal()

        signal.onLibraryChanged(metadataOnly = true)
        assertEquals(FreshnessSnapshot.ZERO, signal.snapshot())
        assertEquals(1L, signal.metadataOnlyLibraryCount())

        signal.onLibraryChanged()
        assertEquals(FreshnessSnapshot(library = 1, favorite = 0, like = 0), signal.snapshot())

        signal.onFavoriteChanged()
        assertEquals(FreshnessSnapshot(library = 1, favorite = 1, like = 0), signal.snapshot())

        signal.onLikeChanged()
        assertEquals(FreshnessSnapshot(library = 1, favorite = 1, like = 1), signal.snapshot())

        signal.onFavoriteChanged()
        assertEquals(FreshnessSnapshot(library = 1, favorite = 2, like = 1), signal.snapshot())
    }

    @Test
    fun `SSE首次连接与短时重连不bump - 仅长时断线重连补偿失效`() {
        var now = 10_000L
        val signal = DataFreshnessSignal().apply { clockMs = { now } }

        // 首次连接 onOpen：标记在线但不误触发列表全刷
        signal.onStreamOpened()
        assertTrue(signal.isStreamConnected())
        assertEquals(FreshnessSnapshot.ZERO, signal.snapshot())

        // 短时断线（15 秒 < 5 分钟）后重连：不 bump
        now += 5_000L
        signal.onStreamClosed()
        assertFalse(signal.isStreamConnected())
        now += 15_000L
        signal.onStreamOpened()
        assertTrue(signal.isStreamConnected())
        assertEquals(FreshnessSnapshot.ZERO, signal.snapshot())

        // 断线后持续失败退避期间反复回调 onStreamClosed 不覆盖初始断线起点
        now += 5_000L
        signal.onStreamClosed() // 起点 = now
        now += DataFreshnessSignal.RECONNECT_RESYNC_THRESHOLD_MS - 1_000L
        signal.onStreamClosed() // 仍处于 disconnected 态，不应覆盖起点
        now += 1_000L // 累计断线恰达 5 分钟阈值
        signal.onStreamOpened()
        assertTrue(signal.isStreamConnected())
        assertEquals(FreshnessSnapshot(library = 1, favorite = 1, like = 1), signal.snapshot())
    }

    @Test
    fun `快照取值稳定 - 两次读取之间无 bump 则相等 有 bump 则变化`() {
        val signal = DataFreshnessSignal()
        val before = signal.snapshot()
        assertEquals(before, signal.snapshot())

        signal.onLibraryChanged()
        assertNotEquals(before, signal.snapshot())
    }
}
