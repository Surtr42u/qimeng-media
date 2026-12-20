package media.qimeng.app.core.data.prefetch

import kotlinx.coroutines.flow.Flow
import kotlinx.coroutines.flow.MutableSharedFlow
import kotlinx.coroutines.flow.first
import kotlinx.coroutines.test.runTest
import media.qimeng.app.core.network.NetworkTransportKind
import media.qimeng.app.core.network.NetworkTransportProbe
import org.junit.Assert.assertEquals
import org.junit.Test

/** 详情邻位预载并发度策略单测（P5-6 + P6.5-4a）：由调度信号 + 四级抢占通道驱动动态并发 1..3。 */
class PreloadConcurrencyAdvisorTest {

    @Test
    fun `非计费WiFi或以太网放宽至2路并发`() {
        assertEquals(
            PreloadConcurrencyAdvisor.UNMETERED_LAN_PRELOAD_CONCURRENCY,
            resolvePreloadConcurrency(NetworkTransportKind.WIFI_OR_LAN, isMetered = false),
        )
    }

    @Test
    fun `计费WiFi或蜂窝或离线网络保守降为1路`() {
        assertEquals(
            PreloadConcurrencyAdvisor.CONSERVATIVE_PRELOAD_CONCURRENCY,
            resolvePreloadConcurrency(NetworkTransportKind.WIFI_OR_LAN, isMetered = true),
        )
        assertEquals(
            PreloadConcurrencyAdvisor.CONSERVATIVE_PRELOAD_CONCURRENCY,
            resolvePreloadConcurrency(NetworkTransportKind.CELLULAR_ONLY, isMetered = false),
        )
        assertEquals(
            PreloadConcurrencyAdvisor.CONSERVATIVE_PRELOAD_CONCURRENCY,
            resolvePreloadConcurrency(NetworkTransportKind.CELLULAR_ONLY, isMetered = true),
        )
        assertEquals(
            PreloadConcurrencyAdvisor.CONSERVATIVE_PRELOAD_CONCURRENCY,
            resolvePreloadConcurrency(NetworkTransportKind.OFFLINE, isMetered = false),
        )
        assertEquals(
            PreloadConcurrencyAdvisor.CONSERVATIVE_PRELOAD_CONCURRENCY,
            resolvePreloadConcurrency(NetworkTransportKind.OTHER, isMetered = false),
        )
    }

    @Test
    fun `信号驱动并发 - FAST放宽至3路 SLOW或内存压力或P0抢占收敛至1路`() = runTest {
        val signals = SchedulingSignals(heapUsedRatioProvider = { 0.1f })
        var metered = false
        val probe = object : NetworkTransportProbe {
            val flow = MutableSharedFlow<NetworkTransportKind>(extraBufferCapacity = 4)
            override fun currentTransport(): NetworkTransportKind = NetworkTransportKind.WIFI_OR_LAN
            override val transportChanges: Flow<NetworkTransportKind> = flow
        }
        val coordinator = SchedulingLaneCoordinator(signals, probe) { metered }
        val advisor = RealPreloadConcurrencyAdvisor(coordinator)

        // 无样本 Wi-Fi 先验 MEDIUM -> 2 路
        assertEquals(2, advisor.currentConcurrency())
        assertEquals(2, advisor.concurrency.first())

        // 汇报 30 MiB/s 高速内网样本 (FAST) -> 放宽至 3 路
        signals.recordTransfer(bytes = 30L * 1024L * 1024L, durationMs = 1_000L)
        assertEquals(PreloadConcurrencyAdvisor.FAST_LAN_PRELOAD_CONCURRENCY, advisor.currentConcurrency())

        // P0 原图/视频抢占 -> 收紧至 1 路
        val p0 = coordinator.beginLane(SchedulingLane.P0)
        assertEquals(PreloadConcurrencyAdvisor.CONSERVATIVE_PRELOAD_CONCURRENCY, advisor.currentConcurrency())
        p0.close()
        assertEquals(PreloadConcurrencyAdvisor.FAST_LAN_PRELOAD_CONCURRENCY, advisor.currentConcurrency())

        // 计费网络 -> 收紧至 1 路
        metered = true
        assertEquals(PreloadConcurrencyAdvisor.CONSERVATIVE_PRELOAD_CONCURRENCY, advisor.currentConcurrency())
        metered = false

        // 弱网吞吐 (512 KiB/s) -> SLOW 降为 1 路
        signals.resetBandwidthEstimate()
        signals.recordTransfer(bytes = 512L * 1024L, durationMs = 1_000L)
        assertEquals(PreloadConcurrencyAdvisor.CONSERVATIVE_PRELOAD_CONCURRENCY, advisor.currentConcurrency())
    }
}
