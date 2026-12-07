package media.qimeng.app.core.data.prefetch

import android.content.Context
import android.net.ConnectivityManager
import dagger.hilt.android.qualifiers.ApplicationContext
import javax.inject.Inject
import javax.inject.Singleton
import kotlinx.coroutines.flow.Flow
import kotlinx.coroutines.flow.distinctUntilChanged
import kotlinx.coroutines.flow.map
import media.qimeng.app.core.network.NetworkTransportKind
import media.qimeng.app.core.network.NetworkTransportProbe

/**
 * 详情页邻位预载并发度策略端口（P5-6 / D-20 第 5 条）：
 * 非计费 Wi-Fi / 以太网内网下放宽至 2 路并发预载以降低快速翻图等待；
 * 移动蜂窝或计费网络下保守维持 1 路并发，节省流量与连接槽。
 */
interface PreloadConcurrencyAdvisor {

    /** 动态并发上限流（1 或 2）。 */
    val concurrency: Flow<Int>

    /** 当前瞬时并发上限快照。 */
    fun currentConcurrency(): Int = CONSERVATIVE_PRELOAD_CONCURRENCY

    companion object {
        /** 计费/蜂窝/未知网络保守并发度（严格单路）。 */
        const val CONSERVATIVE_PRELOAD_CONCURRENCY = 1

        /** 非计费 Wi-Fi / 以太网内网受控并发度（2 路）。 */
        const val UNMETERED_LAN_PRELOAD_CONCURRENCY = 2
    }
}

/**
 * 纯函数并发裁决单源（JVM 单测锁定）：仅当传输为 Wi-Fi/以太网且非计费网络时放宽为 2 路，
 * 其余情况（蜂窝、计费热点、离线、未知）全部收紧为 1 路。
 */
internal fun resolvePreloadConcurrency(
    transport: NetworkTransportKind,
    isMetered: Boolean,
): Int = if (transport == NetworkTransportKind.WIFI_OR_LAN && !isMetered) {
    PreloadConcurrencyAdvisor.UNMETERED_LAN_PRELOAD_CONCURRENCY
} else {
    PreloadConcurrencyAdvisor.CONSERVATIVE_PRELOAD_CONCURRENCY
}

@Singleton
class RealPreloadConcurrencyAdvisor @Inject constructor(
    @ApplicationContext private val context: Context,
    private val transportProbe: NetworkTransportProbe,
) : PreloadConcurrencyAdvisor {

    override val concurrency: Flow<Int> = transportProbe.transportChanges
        .map { transport -> resolvePreloadConcurrency(transport, isActiveNetworkMetered()) }
        .distinctUntilChanged()

    override fun currentConcurrency(): Int =
        resolvePreloadConcurrency(transportProbe.currentTransport(), isActiveNetworkMetered())

    private fun isActiveNetworkMetered(): Boolean = runCatching {
        context.getSystemService(ConnectivityManager::class.java)?.isActiveNetworkMetered == true
    }.getOrDefault(false)
}
