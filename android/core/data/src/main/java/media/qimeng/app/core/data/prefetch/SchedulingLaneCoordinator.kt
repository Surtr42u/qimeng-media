package media.qimeng.app.core.data.prefetch

import android.content.Context
import android.net.ConnectivityManager
import dagger.hilt.android.qualifiers.ApplicationContext
import java.util.concurrent.atomic.AtomicBoolean
import javax.inject.Inject
import javax.inject.Singleton
import kotlinx.coroutines.flow.Flow
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.combine
import kotlinx.coroutines.flow.distinctUntilChanged
import kotlinx.coroutines.flow.first
import kotlinx.coroutines.flow.map
import kotlinx.coroutines.flow.onStart
import kotlinx.coroutines.flow.update
import media.qimeng.app.core.network.NetworkTransportKind
import media.qimeng.app.core.network.NetworkTransportProbe

/**
 * 四级抢占调度通道（`P6.5-4a` / `D-23` #3）：
 * - [P0]：当前屏原图加载 / 视频点播（最高优，绝不让路）
 * - [P1]：详情邻位预热（P0 / VIDEO_PLAYING / 临界内存时自动让路或降级）
 * - [P2]：网格可视/邻位磁盘预热（P0 / P1 / FLINGING / DETAIL_IMAGE / VIDEO_PLAYING / 非正常内存时挂起）
 * - [P3]：后台缩略图全库预热（仅空闲 + 非计费 + 正常内存水位下按带宽动态并发执行）
 */
enum class SchedulingLane(val priority: Int) {
    P0(0),
    P1(1),
    P2(2),
    P3(3),
}

/** 单通道瞬时调度裁决结果。 */
data class LaneDecision(
    val allowed: Boolean,
    val maxConcurrency: Int,
    val degraded: Boolean,
)

/** 通道活跃计数与信号联合状态快照。 */
data class LaneCoordinatorStatus(
    val snapshot: SchedulingSnapshot,
    val activeP0: Int,
    val activeP1: Int,
    val activeP2: Int,
    val activeP3: Int,
    val transport: NetworkTransportKind,
    val isMetered: Boolean,
) {
    fun decisionFor(lane: SchedulingLane): LaneDecision = evaluateLaneDecision(
        lane = lane,
        snapshot = snapshot,
        activeP0 = activeP0,
        activeP1 = activeP1,
        activeP2 = activeP2,
        transport = transport,
        isMetered = isMetered,
    )
}

/** 通道占用租约：幂等释放，防止异常退出或重复关闭把活跃计数减成负数。 */
fun interface LaneHandle : AutoCloseable {
    override fun close()
}

private data class LaneActiveCounts(
    val p0: Int = 0,
    val p1: Int = 0,
    val p2: Int = 0,
    val p3: Int = 0,
)

/**
 * 纯函数四级抢占裁决表（JVM 单测全覆盖）：
 * 保证高优通道始终优先拿到连接槽与解码预算，杜绝后台预热与当前屏争抢 NAS 带宽。
 */
internal fun evaluateLaneDecision(
    lane: SchedulingLane,
    snapshot: SchedulingSnapshot,
    activeP0: Int,
    activeP1: Int,
    activeP2: Int,
    transport: NetworkTransportKind,
    isMetered: Boolean,
): LaneDecision = when (lane) {
    SchedulingLane.P0 -> LaneDecision(
        allowed = true,
        maxConcurrency = SchedulingLaneCoordinator.P0_MAX_CONCURRENCY,
        degraded = false,
    )

    SchedulingLane.P1 -> when {
        transport == NetworkTransportKind.OFFLINE -> LaneDecision(
            allowed = false,
            maxConcurrency = 0,
            degraded = true,
        )

        activeP0 > 0 ||
            snapshot.interactionState == InteractionState.VIDEO_PLAYING ||
            snapshot.memoryPressure == MemoryPressure.CRITICAL -> LaneDecision(
            allowed = false,
            maxConcurrency = SchedulingLaneCoordinator.CONSERVATIVE_CONCURRENCY,
            degraded = true,
        )

        isMetered ||
            transport != NetworkTransportKind.WIFI_OR_LAN ||
            snapshot.bandwidthTier == BandwidthTier.SLOW ||
            snapshot.memoryPressure == MemoryPressure.MODERATE -> LaneDecision(
            allowed = true,
            maxConcurrency = SchedulingLaneCoordinator.CONSERVATIVE_CONCURRENCY,
            degraded = snapshot.memoryPressure == MemoryPressure.MODERATE,
        )

        snapshot.bandwidthTier == BandwidthTier.FAST -> LaneDecision(
            allowed = true,
            maxConcurrency = SchedulingLaneCoordinator.P1_FAST_CONCURRENCY,
            degraded = false,
        )

        else -> LaneDecision(
            allowed = true,
            maxConcurrency = SchedulingLaneCoordinator.P1_MEDIUM_CONCURRENCY,
            degraded = false,
        )
    }

    SchedulingLane.P2 -> {
        val blocked = transport == NetworkTransportKind.OFFLINE ||
            activeP0 > 0 ||
            activeP1 > 0 ||
            snapshot.interactionState == InteractionState.FLINGING ||
            snapshot.interactionState == InteractionState.DETAIL_IMAGE ||
            snapshot.interactionState == InteractionState.VIDEO_PLAYING ||
            snapshot.memoryPressure != MemoryPressure.NORMAL
        if (blocked) {
            LaneDecision(allowed = false, maxConcurrency = 0, degraded = true)
        } else {
            val concurrency = if (!isMetered &&
                transport == NetworkTransportKind.WIFI_OR_LAN &&
                snapshot.bandwidthTier != BandwidthTier.SLOW
            ) {
                SchedulingLaneCoordinator.P2_DEFAULT_CONCURRENCY
            } else {
                SchedulingLaneCoordinator.CONSERVATIVE_CONCURRENCY
            }
            LaneDecision(allowed = true, maxConcurrency = concurrency, degraded = false)
        }
    }

    SchedulingLane.P3 -> {
        val blocked = transport == NetworkTransportKind.OFFLINE ||
            isMetered ||
            activeP0 > 0 ||
            activeP1 > 0 ||
            activeP2 > 0 ||
            snapshot.interactionState != InteractionState.IDLE ||
            snapshot.memoryPressure != MemoryPressure.NORMAL
        if (blocked) {
            LaneDecision(allowed = false, maxConcurrency = 0, degraded = true)
        } else {
            val concurrency = when (snapshot.bandwidthTier) {
                BandwidthTier.FAST -> SchedulingLaneCoordinator.P3_FAST_CONCURRENCY
                BandwidthTier.MEDIUM -> SchedulingLaneCoordinator.P3_MEDIUM_CONCURRENCY
                BandwidthTier.SLOW -> SchedulingLaneCoordinator.P3_SLOW_CONCURRENCY
            }
            LaneDecision(allowed = true, maxConcurrency = concurrency, degraded = false)
        }
    }
}

/**
 * 四级抢占通道协调器（`@Singleton`）：
 * 统一汇聚 [SchedulingSignals]（EWMA 带宽 + 内存水位 + 交互态）、[NetworkTransportProbe] 与各通道活跃租约，
 * 为当前屏加载、邻位预热、网格磁盘预热与全库后台预热提供实时并发与挂起信号。
 */
@Singleton
class SchedulingLaneCoordinator internal constructor(
    private val signals: SchedulingSignals,
    private val transportProbe: NetworkTransportProbe,
    private val isMeteredProvider: () -> Boolean,
) {

    /** 跨模块测试便捷构造（默认非计费网络，外部仅需注入 [SchedulingSignals] 与假网络探针）。 */
    constructor(
        signals: SchedulingSignals,
        transportProbe: NetworkTransportProbe,
    ) : this(
        signals = signals,
        transportProbe = transportProbe,
        isMeteredProvider = { false },
    )

    @Inject
    constructor(
        @ApplicationContext context: Context,
        signals: SchedulingSignals,
        transportProbe: NetworkTransportProbe,
    ) : this(
        signals = signals,
        transportProbe = transportProbe,
        isMeteredProvider = {
            runCatching {
                context.getSystemService(ConnectivityManager::class.java)?.isActiveNetworkMetered == true
            }.getOrDefault(false)
        },
    )

    private val activeCounts = MutableStateFlow(LaneActiveCounts())

    /** 实时联合状态流（零后台轮询，按需组合上游信号变化）。 */
    fun observeStatus(): Flow<LaneCoordinatorStatus> = combine(
        signals.snapshot,
        activeCounts,
        transportProbe.transportChanges.onStart { emit(transportProbe.currentTransport()) },
    ) { snapshot, counts, transport ->
        LaneCoordinatorStatus(
            snapshot = snapshot,
            activeP0 = counts.p0,
            activeP1 = counts.p1,
            activeP2 = counts.p2,
            activeP3 = counts.p3,
            transport = transport,
            isMetered = isMeteredProvider(),
        )
    }.distinctUntilChanged()

    /** 当前瞬时联合状态（实时采样信号快照）。 */
    fun currentStatus(): LaneCoordinatorStatus {
        val counts = activeCounts.value
        return LaneCoordinatorStatus(
            snapshot = signals.currentSnapshot(),
            activeP0 = counts.p0,
            activeP1 = counts.p1,
            activeP2 = counts.p2,
            activeP3 = counts.p3,
            transport = transportProbe.currentTransport(),
            isMetered = isMeteredProvider(),
        )
    }

    /** 当前活跃网络是否为计费网络（由 `:core:data` 单点读取，避免业务模块直接依赖 `ConnectivityManager` 权限）。 */
    fun isMeteredNetwork(): Boolean = isMeteredProvider()

    /** 查询指定通道当前裁决。 */
    fun decisionFor(lane: SchedulingLane): LaneDecision = currentStatus().decisionFor(lane)

    /** 该通道当前是否应挂起让路。 */
    fun shouldPause(lane: SchedulingLane): Boolean = !decisionFor(lane).allowed

    /** 该通道当前建议最大并发度（挂起态返回 0）。 */
    fun maxConcurrencyFor(lane: SchedulingLane): Int = decisionFor(lane).maxConcurrency

    /** 观察指定通道的挂起态变化。 */
    fun observePaused(lane: SchedulingLane): Flow<Boolean> =
        observeStatus().map { !it.decisionFor(lane).allowed }.distinctUntilChanged()

    /** 挂起等待指定通道恢复可执行态（事件驱动，不空转）。 */
    suspend fun awaitAllowed(lane: SchedulingLane) {
        if (!shouldPause(lane)) return
        observeStatus().first { it.decisionFor(lane).allowed }
    }

    /**
     * 挂起等待指定 worker 槽位获准执行或收到 [stopSignal] 结束通知。
     * 用于全库预取在动态并发度（1/2/4）与抢占挂起间无死锁切换。
     */
    internal suspend fun awaitWorkerSlot(
        lane: SchedulingLane,
        workerIndex: Int,
        stopSignal: Flow<Boolean>,
    ) {
        combine(observeStatus(), stopSignal) { status, stop ->
            if (stop) {
                true
            } else {
                val decision = status.decisionFor(lane)
                decision.allowed && workerIndex < decision.maxConcurrency
            }
        }.first { it }
    }

    /** 登记一个通道活跃任务，返回幂等释放句柄。 */
    fun beginLane(lane: SchedulingLane): LaneHandle {
        adjustCount(lane, +1)
        val released = AtomicBoolean(false)
        return LaneHandle {
            if (released.compareAndSet(false, true)) {
                adjustCount(lane, -1)
            }
        }
    }

    /** 在通道租约作用域内执行挂起任务，确保异常或取消时必然归还租约。 */
    suspend inline fun <T> withLane(lane: SchedulingLane, crossinline block: suspend () -> T): T {
        val handle = beginLane(lane)
        return try {
            block()
        } finally {
            handle.close()
        }
    }

    private fun adjustCount(lane: SchedulingLane, delta: Int) {
        activeCounts.update { c ->
            when (lane) {
                SchedulingLane.P0 -> c.copy(p0 = (c.p0 + delta).coerceAtLeast(0))
                SchedulingLane.P1 -> c.copy(p1 = (c.p1 + delta).coerceAtLeast(0))
                SchedulingLane.P2 -> c.copy(p2 = (c.p2 + delta).coerceAtLeast(0))
                SchedulingLane.P3 -> c.copy(p3 = (c.p3 + delta).coerceAtLeast(0))
            }
        }
    }

    companion object {
        const val CONSERVATIVE_CONCURRENCY = 1
        const val P0_MAX_CONCURRENCY = 4
        const val P1_MEDIUM_CONCURRENCY = 2
        const val P1_FAST_CONCURRENCY = 3
        const val P2_DEFAULT_CONCURRENCY = 2
        const val P3_SLOW_CONCURRENCY = 1
        const val P3_MEDIUM_CONCURRENCY = 2
        const val P3_FAST_CONCURRENCY = 4
    }
}
