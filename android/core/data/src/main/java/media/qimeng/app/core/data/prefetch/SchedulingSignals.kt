package media.qimeng.app.core.data.prefetch

import android.content.ComponentCallbacks2
import android.os.Debug
import java.util.LinkedHashMap
import javax.inject.Inject
import javax.inject.Singleton
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.flow.asStateFlow
import kotlinx.coroutines.launch
import media.qimeng.app.core.network.NetworkTransportKind
import media.qimeng.app.core.network.NetworkTransportProbe
import media.qimeng.app.core.network.di.ApplicationScope

/** 实测带宽分级：由 EWMA 吞吐估算驱动，替代静态 WIFI_OR_LAN 二值判断。 */
enum class BandwidthTier {
    /** 弱网/蜂窝/低吞吐（< 2 MiB/s 或离线） */
    SLOW,

    /** 常规内网（2.4 GHz / 中等带宽，[2 MiB/s, 15 MiB/s)） */
    MEDIUM,

    /** 高速内网（5 GHz / 有线等，≥ 15 MiB/s） */
    FAST,
}

/** 进程内存水位分级：融合 ComponentCallbacks2.onTrimMemory 与 JVM/Native 堆探针。 */
enum class MemoryPressure {
    NORMAL,
    MODERATE,
    CRITICAL,
}

/**
 * 全局交互态（按优先级排序）：用于协调 P0–P3 抢占让路。
 * 优先级：[VIDEO_PLAYING] > [DETAIL_IMAGE] > [FLINGING] > [BROWSING] > [IDLE]。
 */
enum class InteractionState(val priority: Int) {
    IDLE(0),
    BROWSING(1),
    FLINGING(2),
    DETAIL_IMAGE(3),
    VIDEO_PLAYING(4),
}

/** 调度信号不可变快照（供 LaneCoordinator / PreloadConcurrencyAdvisor / P6.5-4b/4c 消费）。 */
data class SchedulingSnapshot(
    val ewmaBytesPerSec: Long,
    val bandwidthTier: BandwidthTier,
    val memoryPressure: MemoryPressure,
    val interactionState: InteractionState,
    val sampleCount: Long,
)

/** 纯函数：更新 EWMA 吞吐（bytes/s）。首样本直接采用瞬时速率，后续按 [alpha] 平滑。 */
internal fun computeEwmaBytesPerSec(
    previousEwma: Double,
    sampleCount: Long,
    bytes: Long,
    durationMs: Long,
    alpha: Double = SchedulingSignals.EWMA_ALPHA,
): Double {
    val instant = (bytes.toDouble() * SchedulingSignals.MS_PER_SECOND) / durationMs.toDouble()
    return if (sampleCount <= 0L || previousEwma <= 0.0) {
        instant
    } else {
        alpha * instant + (1.0 - alpha) * previousEwma
    }
}

/** 纯函数：按 EWMA 实测吞吐分档；尚未积累样本时按网络传输形态给出保守先验。 */
internal fun classifyBandwidthTier(
    ewmaBytesPerSec: Long,
    sampleCount: Long,
    transport: NetworkTransportKind = NetworkTransportKind.WIFI_OR_LAN,
): BandwidthTier {
    if (transport == NetworkTransportKind.OFFLINE) return BandwidthTier.SLOW
    if (sampleCount <= 0L || ewmaBytesPerSec <= 0L) {
        return if (transport == NetworkTransportKind.WIFI_OR_LAN) {
            BandwidthTier.MEDIUM
        } else {
            BandwidthTier.SLOW
        }
    }
    return when {
        ewmaBytesPerSec >= SchedulingSignals.FAST_BANDWIDTH_BYTES_PER_SEC -> BandwidthTier.FAST
        ewmaBytesPerSec >= SchedulingSignals.MEDIUM_BANDWIDTH_BYTES_PER_SEC -> BandwidthTier.MEDIUM
        else -> BandwidthTier.SLOW
    }
}

/** 纯函数：JVM / Native 堆占用比例映射为内存水位。 */
internal fun classifyHeapMemoryPressure(heapUsedRatio: Float): MemoryPressure = when {
    heapUsedRatio >= SchedulingSignals.CRITICAL_HEAP_RATIO -> MemoryPressure.CRITICAL
    heapUsedRatio >= SchedulingSignals.MODERATE_HEAP_RATIO -> MemoryPressure.MODERATE
    else -> MemoryPressure.NORMAL
}

/** 纯函数：将系统 `onTrimMemory(level)` 映射为内存水位；正常退后台 UI_HIDDEN 返回 null 不误报危机。 */
@Suppress("DEPRECATION")
internal fun classifyTrimMemoryLevel(level: Int): MemoryPressure? = when (level) {
    ComponentCallbacks2.TRIM_MEMORY_RUNNING_CRITICAL,
    ComponentCallbacks2.TRIM_MEMORY_COMPLETE,
    -> MemoryPressure.CRITICAL

    ComponentCallbacks2.TRIM_MEMORY_RUNNING_LOW,
    ComponentCallbacks2.TRIM_MEMORY_RUNNING_MODERATE,
    ComponentCallbacks2.TRIM_MEMORY_MODERATE,
    ComponentCallbacks2.TRIM_MEMORY_BACKGROUND,
    -> MemoryPressure.MODERATE

    ComponentCallbacks2.TRIM_MEMORY_UI_HIDDEN -> null
    else -> null
}

/** 默认双通道堆探针：同时检查 Java 堆与 API 26+ Bitmap 所在的 Native 堆占用，取最大值。 */
internal fun defaultHeapUsedRatio(): Float {
    val runtime = Runtime.getRuntime()
    val max = runtime.maxMemory().toFloat()
    if (max <= 0f) return 0f
    val javaRatio = (runtime.totalMemory() - runtime.freeMemory()).toFloat() / max
    val nativeRatio = runCatching {
        Debug.getNativeHeapAllocatedSize().toFloat() / max
    }.getOrDefault(0f)
    return maxOf(javaRatio, nativeRatio)
}

/**
 * Android 自适应调度信号中心（`P6.5-4a` / `D-23` #3）：
 * 1. **线程安全 EWMA 实测带宽估算**：按真实传输字节与耗时更新 `ewmaBytesPerSec`，供 `LaneCoordinator`
 *    与后续 `P6.5-4b`（原图预热决策）/ `P6.5-4c`（视频 `OkHttpDataSource` 吞吐汇报）直接复用；
 * 2. **内存水位感知**：融合 `Application.onTrimMemory` 回调（含有限保持窗口）与 JVM/Native 双堆探针；
 * 3. **交互态状态机**：支持直接切换（[setInteractionState]）与按组件键作用域叠加（[beginInteraction]/[endInteraction]），
 *    避免详情叠栈退场顺序错位把新页的 `DETAIL_IMAGE`/`VIDEO_PLAYING` 误清空。
 */
@Singleton
class SchedulingSignals internal constructor(
    private val clockMs: () -> Long = System::currentTimeMillis,
    private val heapUsedRatioProvider: () -> Float = ::defaultHeapUsedRatio,
    initialTransport: NetworkTransportKind = NetworkTransportKind.WIFI_OR_LAN,
) {

    /** 跨模块测试（如 :feature:detail 单测）便捷构造默认调度信号中心。 */
    constructor() : this(
        clockMs = System::currentTimeMillis,
        heapUsedRatioProvider = ::defaultHeapUsedRatio,
        initialTransport = NetworkTransportKind.WIFI_OR_LAN,
    )

    @Inject
    constructor(
        networkTransportProbe: NetworkTransportProbe,
        @ApplicationScope appScope: CoroutineScope,
    ) : this(
        clockMs = System::currentTimeMillis,
        heapUsedRatioProvider = ::defaultHeapUsedRatio,
        initialTransport = runCatching { networkTransportProbe.currentTransport() }
            .getOrDefault(NetworkTransportKind.WIFI_OR_LAN),
    ) {
        appScope.launch {
            networkTransportProbe.transportChanges.collect { transport ->
                onTransportChanged(transport)
            }
        }
    }

    private val lock = Any()

    private var ewmaBytesPerSec: Double = 0.0
    private var sampleCount: Long = 0L
    private var currentTransport: NetworkTransportKind = initialTransport

    private var lastTrimPressure: MemoryPressure = MemoryPressure.NORMAL
    private var lastTrimAtMs: Long = 0L

    private val activeInteractions = LinkedHashMap<String, InteractionState>()

    private val _snapshot = MutableStateFlow(
        synchronized(lock) { buildSnapshotLocked() },
    )

    /** 全局调度信号只读流（状态变化即时推送）。 */
    val snapshot: StateFlow<SchedulingSnapshot> = _snapshot.asStateFlow()

    /** 当前瞬时调度快照（即时重算内存水位并回收过期 trim 标记）。 */
    fun currentSnapshot(): SchedulingSnapshot {
        val next = synchronized(lock) { buildSnapshotLocked() }
        _snapshot.value = next
        return next
    }

    /**
     * 汇报一次真实网络传输吞吐（供 `P6.5-4b` 原图下载与 `P6.5-4c` 共享 `OkHttpDataSource` 复用）。
     * 无效样本（`bytes <= 0` 或 `durationMs <= 0`）安全忽略，不污染 EWMA。
     */
    fun recordTransfer(bytes: Long, durationMs: Long) {
        if (bytes <= 0L || durationMs <= 0L) return
        val next = synchronized(lock) {
            ewmaBytesPerSec = computeEwmaBytesPerSec(ewmaBytesPerSec, sampleCount, bytes, durationMs)
            sampleCount += 1L
            buildSnapshotLocked()
        }
        _snapshot.value = next
    }

    /** 基于当前 EWMA 吞吐预估下载耗时（秒）；尚无有效速率或体积无效返回 null。 */
    fun estimatedTransferSeconds(sizeBytes: Long): Double? {
        if (sizeBytes <= 0L) return null
        val bytesPerSec = currentSnapshot().ewmaBytesPerSec
        if (bytesPerSec <= 0L) return null
        return sizeBytes.toDouble() / bytesPerSec.toDouble()
    }

    /** 接入 `Application.onTrimMemory(level)` 内存压力事件。 */
    fun onTrimMemory(level: Int) {
        val mapped = classifyTrimMemoryLevel(level)
        if (mapped == null) {
            refreshSnapshot()
            return
        }
        val next = synchronized(lock) {
            val now = clockMs()
            val previousActive = effectiveTrimPressureLocked(now)
            lastTrimPressure = if (mapped.ordinal >= previousActive.ordinal) mapped else previousActive
            lastTrimAtMs = now
            buildSnapshotLocked(now)
        }
        _snapshot.value = next
    }

    /** 直接设置默认交互槽位状态（`IDLE` 等价于清除默认槽位）；优先度低于独立作用域中的高优态。 */
    fun setInteractionState(state: InteractionState) {
        if (state == InteractionState.IDLE) {
            endInteraction(DEFAULT_INTERACTION_KEY)
        } else {
            beginInteraction(DEFAULT_INTERACTION_KEY, state)
        }
    }

    /** 按稳定作用域键登记交互态（如 `"detail:<id>"`、`"grid:<id>"`），与 [endInteraction] 配对防跨屏误清。 */
    fun beginInteraction(key: String, state: InteractionState) {
        if (state == InteractionState.IDLE) {
            endInteraction(key)
            return
        }
        val next = synchronized(lock) {
            activeInteractions[key] = state
            buildSnapshotLocked()
        }
        _snapshot.value = next
    }

    /** 释放指定作用域键的交互态；其余高优作用域仍在时保持有效状态，无其余作用域则回落 [InteractionState.IDLE]。 */
    fun endInteraction(key: String) {
        val next = synchronized(lock) {
            if (activeInteractions.remove(key) == null) return@synchronized null
            buildSnapshotLocked()
        } ?: return
        _snapshot.value = next
    }

    /** 刷新当前快照（例如定时或状态检查时同步最新堆占用率）。 */
    fun refreshSnapshot(): SchedulingSnapshot = currentSnapshot()

    /** 网络切换或重置时清零旧链路 EWMA，避免 5 GHz 历史速率误导弱网/蜂窝调度。 */
    fun resetBandwidthEstimate() {
        val next = synchronized(lock) {
            ewmaBytesPerSec = 0.0
            sampleCount = 0L
            buildSnapshotLocked()
        }
        _snapshot.value = next
    }

    internal fun onTransportChanged(transport: NetworkTransportKind) {
        val next = synchronized(lock) {
            if (currentTransport != transport) {
                currentTransport = transport
                ewmaBytesPerSec = 0.0
                sampleCount = 0L
            }
            buildSnapshotLocked()
        }
        _snapshot.value = next
    }

    private fun buildSnapshotLocked(now: Long = clockMs()): SchedulingSnapshot {
        val roundedEwma = ewmaBytesPerSec.toLong().coerceAtLeast(0L)
        val tier = classifyBandwidthTier(roundedEwma, sampleCount, currentTransport)
        val heapPressure = classifyHeapMemoryPressure(heapUsedRatioProvider())
        val trimPressure = effectiveTrimPressureLocked(now)
        val memoryPressure = maxOf(heapPressure, trimPressure)
        val interaction = activeInteractions.values.maxByOrNull { it.priority } ?: InteractionState.IDLE
        return SchedulingSnapshot(
            ewmaBytesPerSec = roundedEwma,
            bandwidthTier = tier,
            memoryPressure = memoryPressure,
            interactionState = interaction,
            sampleCount = sampleCount,
        )
    }

    private fun effectiveTrimPressureLocked(now: Long): MemoryPressure {
        if (lastTrimPressure == MemoryPressure.NORMAL) return MemoryPressure.NORMAL
        if (now - lastTrimAtMs >= TRIM_MEMORY_HOLD_MS) {
            lastTrimPressure = MemoryPressure.NORMAL
            return MemoryPressure.NORMAL
        }
        return lastTrimPressure
    }

    companion object {
        /** EWMA 平滑系数（0.30 ≈ 近 3~5 次大文件传输快速收敛，同时滤除单次抖动）。 */
        const val EWMA_ALPHA = 0.30

        /** 毫秒/秒换算基数。 */
        const val MS_PER_SECOND = 1000.0

        /** 中速阈值（2 MiB/s ≈ 16 Mbps 有效载荷，区分弱网/蜂窝与普通内网）。 */
        const val MEDIUM_BANDWIDTH_BYTES_PER_SEC = 2L * 1024L * 1024L

        /** 高速阈值（15 MiB/s ≈ 120 Mbps 有效载荷，区分 2.4 GHz 与 5 GHz/有线内网）。 */
        const val FAST_BANDWIDTH_BYTES_PER_SEC = 15L * 1024L * 1024L

        /** 中等内存压力堆阈值（与 DetailPreloadPolicy.HEAP_PRESSURE_RATIO 对齐）。 */
        const val MODERATE_HEAP_RATIO = 0.60f

        /** 临界内存压力堆阈值（触发立即暂停全部非当前屏预热）。 */
        const val CRITICAL_HEAP_RATIO = 0.80f

        /** `onTrimMemory` 压力信号保持窗（毫秒）：确保 GC 恢复后信号自愈不永久锁死后台预热。 */
        const val TRIM_MEMORY_HOLD_MS = 20_000L

        private const val DEFAULT_INTERACTION_KEY = "__default__"
    }
}
