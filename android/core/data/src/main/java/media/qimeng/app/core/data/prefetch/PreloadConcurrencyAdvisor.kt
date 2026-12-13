package media.qimeng.app.core.data.prefetch

import javax.inject.Inject
import javax.inject.Singleton
import kotlinx.coroutines.flow.Flow
import kotlinx.coroutines.flow.distinctUntilChanged
import kotlinx.coroutines.flow.map
import media.qimeng.app.core.network.NetworkTransportKind

/**
 * 详情页邻位预载并发度策略端口（P5-6 起立接口，P6.5-4a 升级为由 [SchedulingSignals] +
 * 四级抢占通道驱动的动态并发，向后兼容既有消费方）：
 * - 非计费高速内网（FAST）且内存充裕/无 P0 抢占时放宽至 3 路；
 * - 中等内网放宽至 2 路；
 * - 蜂窝、计费、弱网、内存紧张或 P0/视频点播活跃时自动收紧至 1 路保守并发。
 */
interface PreloadConcurrencyAdvisor {

    /** 动态并发上限流（1..3）。 */
    val concurrency: Flow<Int>

    /** 当前瞬时并发上限快照。 */
    fun currentConcurrency(): Int = CONSERVATIVE_PRELOAD_CONCURRENCY

    companion object {
        /** 计费/蜂窝/弱网/内存压力下保守并发度（严格单路）。 */
        const val CONSERVATIVE_PRELOAD_CONCURRENCY = 1

        /** 非计费 Wi-Fi / 以太网内网常规并发度（2 路）。 */
        const val UNMETERED_LAN_PRELOAD_CONCURRENCY = 2

        /** 实测高速内网（≥ 15 MiB/s）且无 P0/内存压力时放宽至 3 路，覆盖前 1 后 2 窗口。 */
        const val FAST_LAN_PRELOAD_CONCURRENCY = 3
    }
}

/**
 * 纯函数并发裁决（保留两参向后兼容签名，委托至全信号裁决）。
 */
internal fun resolvePreloadConcurrency(
    transport: NetworkTransportKind,
    isMetered: Boolean,
): Int = if (transport == NetworkTransportKind.WIFI_OR_LAN && !isMetered) {
    PreloadConcurrencyAdvisor.UNMETERED_LAN_PRELOAD_CONCURRENCY
} else {
    PreloadConcurrencyAdvisor.CONSERVATIVE_PRELOAD_CONCURRENCY
}

/**
 * 信号驱动的动态并发裁决单源（JVM 单测锁定）：结合传输形态、计费属性、EWMA 带宽分级、
 * 内存水位与 P0/视频点播抢占状态产出 1..3 路并发度。
 */
internal fun resolvePreloadConcurrency(
    transport: NetworkTransportKind,
    isMetered: Boolean,
    snapshot: SchedulingSnapshot,
    activeP0: Int,
): Int {
    val decision = evaluateLaneDecision(
        lane = SchedulingLane.P1,
        snapshot = snapshot,
        activeP0 = activeP0,
        activeP1 = 0,
        activeP2 = 0,
        transport = transport,
        isMetered = isMetered,
    )
    return decision.maxConcurrency.coerceAtLeast(PreloadConcurrencyAdvisor.CONSERVATIVE_PRELOAD_CONCURRENCY)
}

@Singleton
class RealPreloadConcurrencyAdvisor @Inject constructor(
    private val laneCoordinator: SchedulingLaneCoordinator,
) : PreloadConcurrencyAdvisor {

    override val concurrency: Flow<Int> = laneCoordinator.observeStatus()
        .map { status ->
            resolvePreloadConcurrency(
                transport = status.transport,
                isMetered = status.isMetered,
                snapshot = status.snapshot,
                activeP0 = status.activeP0,
            )
        }
        .distinctUntilChanged()

    override fun currentConcurrency(): Int {
        val status = laneCoordinator.currentStatus()
        return resolvePreloadConcurrency(
            transport = status.transport,
            isMetered = status.isMetered,
            snapshot = status.snapshot,
            activeP0 = status.activeP0,
        )
    }
}
