package media.qimeng.app.core.data.prefetch

import kotlinx.coroutines.async
import kotlinx.coroutines.flow.Flow
import kotlinx.coroutines.flow.MutableSharedFlow
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.test.runCurrent
import kotlinx.coroutines.test.runTest
import media.qimeng.app.core.network.NetworkTransportKind
import media.qimeng.app.core.network.NetworkTransportProbe
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test

/**
 * [SchedulingLaneCoordinator] 四级抢占通道单测（P6.5-4a / D-23 #3）：
 * - P0 > P1 > P2 > P3 抢占让路与幂等租约释放；
 * - 带宽分级、计费/离线网络与内存水位对各通道并发与挂起的影响；
 * - `awaitAllowed` 与 `awaitWorkerSlot` 无轮询反应式唤醒。
 */
class SchedulingLaneCoordinatorTest {

    private class FakeTransportProbe(
        initial: NetworkTransportKind = NetworkTransportKind.WIFI_OR_LAN,
    ) : NetworkTransportProbe {
        var current: NetworkTransportKind = initial
        private val updates = MutableSharedFlow<NetworkTransportKind>(extraBufferCapacity = 8)

        override fun currentTransport(): NetworkTransportKind = current
        override val transportChanges: Flow<NetworkTransportKind> = updates

        suspend fun emit(kind: NetworkTransportKind) {
            current = kind
            updates.emit(kind)
        }
    }

    @Test
    fun `四级抢占通道裁决 - P0与VIDEO_PLAYING自动挂起P2_P3并阻断P1`() {
        var heapRatio = 0.2f
        val signals = SchedulingSignals(heapUsedRatioProvider = { heapRatio })
        var metered = false
        val probe = FakeTransportProbe(NetworkTransportKind.WIFI_OR_LAN)
        val coordinator = SchedulingLaneCoordinator(signals, probe) { metered }

        // 高速内网 + IDLE + 正常内存：P0/P1/P2/P3 全放行，P3 达 FAST 4 路
        signals.recordTransfer(bytes = 25L * 1024L * 1024L, durationMs = 1_000L)
        assertEquals(SchedulingLaneCoordinator.P0_MAX_CONCURRENCY, coordinator.decisionFor(SchedulingLane.P0).maxConcurrency)
        assertEquals(SchedulingLaneCoordinator.P1_FAST_CONCURRENCY, coordinator.decisionFor(SchedulingLane.P1).maxConcurrency)
        assertEquals(SchedulingLaneCoordinator.P2_DEFAULT_CONCURRENCY, coordinator.decisionFor(SchedulingLane.P2).maxConcurrency)
        assertEquals(SchedulingLaneCoordinator.P3_FAST_CONCURRENCY, coordinator.decisionFor(SchedulingLane.P3).maxConcurrency)
        assertTrue(coordinator.decisionFor(SchedulingLane.P3).allowed)

        // P0 活跃（如原图下载）：P0 放行，P1/P2/P3 挂起；重复 close 租约恒幂等不变负
        val p0 = coordinator.beginLane(SchedulingLane.P0)
        assertTrue(coordinator.decisionFor(SchedulingLane.P0).allowed)
        assertFalse(coordinator.decisionFor(SchedulingLane.P1).allowed)
        assertFalse(coordinator.decisionFor(SchedulingLane.P2).allowed)
        assertFalse(coordinator.decisionFor(SchedulingLane.P3).allowed)
        p0.close()
        p0.close()
        assertEquals(0, coordinator.currentStatus().activeP0)
        assertTrue(coordinator.decisionFor(SchedulingLane.P1).allowed)

        // 网格 Fling 期间：P2/P3 暂停，P1 保持放行
        signals.beginInteraction("grid", InteractionState.FLINGING)
        assertFalse(coordinator.decisionFor(SchedulingLane.P2).allowed)
        assertFalse(coordinator.decisionFor(SchedulingLane.P3).allowed)
        assertTrue(coordinator.decisionFor(SchedulingLane.P1).allowed)
        signals.endInteraction("grid")

        // 视频播放期间：P1/P2/P3 全让路
        signals.beginInteraction("video", InteractionState.VIDEO_PLAYING)
        assertFalse(coordinator.decisionFor(SchedulingLane.P1).allowed)
        assertFalse(coordinator.decisionFor(SchedulingLane.P2).allowed)
        assertFalse(coordinator.decisionFor(SchedulingLane.P3).allowed)
        signals.endInteraction("video")

        // 中等内存压力：P2/P3 挂起，P1 降级到 1 路
        heapRatio = 0.65f
        signals.refreshSnapshot()
        assertFalse(coordinator.decisionFor(SchedulingLane.P2).allowed)
        assertFalse(coordinator.decisionFor(SchedulingLane.P3).allowed)
        val p1Moderate = coordinator.decisionFor(SchedulingLane.P1)
        assertTrue(p1Moderate.allowed)
        assertTrue(p1Moderate.degraded)
        assertEquals(1, p1Moderate.maxConcurrency)

        // 临界内存压力：仅 P0 保留
        heapRatio = 0.85f
        signals.refreshSnapshot()
        assertTrue(coordinator.decisionFor(SchedulingLane.P0).allowed)
        assertFalse(coordinator.decisionFor(SchedulingLane.P1).allowed)
        assertFalse(coordinator.decisionFor(SchedulingLane.P2).allowed)
        assertFalse(coordinator.decisionFor(SchedulingLane.P3).allowed)

        // 计费网络 / 离线屏蔽 P3
        heapRatio = 0.1f
        signals.refreshSnapshot()
        metered = true
        assertFalse(coordinator.decisionFor(SchedulingLane.P3).allowed)
        assertEquals(1, coordinator.decisionFor(SchedulingLane.P1).maxConcurrency)

        metered = false
        probe.current = NetworkTransportKind.OFFLINE
        signals.onTransportChanged(NetworkTransportKind.OFFLINE)
        assertFalse(coordinator.decisionFor(SchedulingLane.P1).allowed)
        assertFalse(coordinator.decisionFor(SchedulingLane.P2).allowed)
        assertFalse(coordinator.decisionFor(SchedulingLane.P3).allowed)
    }

    @Test
    fun `awaitAllowed与awaitWorkerSlot在抢占解除或带宽提升后反应式唤醒`() = runTest {
        val signals = SchedulingSignals(heapUsedRatioProvider = { 0.1f })
        val probe = FakeTransportProbe(NetworkTransportKind.WIFI_OR_LAN)
        val coordinator = SchedulingLaneCoordinator(signals, probe) { false }

        // 先将速率标定为 SLOW (1 MiB/s -> P3 maxConcurrency = 1)
        signals.recordTransfer(bytes = 1024L * 1024L, durationMs = 1_000L)
        assertEquals(1, coordinator.decisionFor(SchedulingLane.P3).maxConcurrency)

        val p0 = coordinator.beginLane(SchedulingLane.P0)
        val p1Waiter = async { coordinator.awaitAllowed(SchedulingLane.P1) }
        val stopSignal = MutableStateFlow(false)
        val worker2Waiter = async {
            coordinator.awaitWorkerSlot(SchedulingLane.P3, workerIndex = 2, stopSignal = stopSignal)
        }
        runCurrent()
        assertFalse(p1Waiter.isCompleted)
        assertFalse(worker2Waiter.isCompleted)

        // 释放 P0 -> P1 立即唤醒；worker2 因当前 SLOW 并发上限=1 仍继续挂起等待
        p0.close()
        runCurrent()
        assertTrue(p1Waiter.isCompleted)
        assertFalse(worker2Waiter.isCompleted)

        // 连续注入高速样本升档至 FAST (并发上限=4) -> worker2 立即获准执行
        repeat(6) {
            signals.recordTransfer(bytes = 40L * 1024L * 1024L, durationMs = 1_000L)
        }
        runCurrent()
        assertTrue(worker2Waiter.isCompleted)
    }
}
