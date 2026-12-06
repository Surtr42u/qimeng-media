package media.qimeng.app.core.data.prefetch

import media.qimeng.app.core.network.NetworkTransportKind
import org.junit.Assert.assertEquals
import org.junit.Test

/** 详情邻位预载并发度裁决单测（P5-6）：非计费 Wi-Fi/以太网为 2，其余统一收紧为 1。 */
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
}
