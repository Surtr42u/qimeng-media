package media.qimeng.app.core.data.prefetch

import android.content.ComponentCallbacks2
import media.qimeng.app.core.network.NetworkTransportKind
import org.junit.Assert.assertEquals
import org.junit.Assert.assertNull
import org.junit.Test

/**
 * [SchedulingSignals] 纯 JVM 行为锁定（P6.5-4a / D-23 #3）：
 * - EWMA 实测带宽平滑估算与 SLOW/MEDIUM/FAST 分档、无效样本防污染、切网清零；
 * - 内存水位感知（`onTrimMemory` 严格映射 + 20s 恢复窗 + JVM/Native 双堆比率）；
 * - 作用域化交互态优先级（`VIDEO_PLAYING > DETAIL_IMAGE > FLINGING > BROWSING > IDLE`）。
 */
class SchedulingSignalsTest {

    @Test
    fun `EWMA实测带宽估算与分档分级准确且忽略无效样本`() {
        val signals = SchedulingSignals(initialTransport = NetworkTransportKind.WIFI_OR_LAN)

        // 未积累样本：Wi-Fi 先验 MEDIUM，预估耗时返回 null
        assertEquals(BandwidthTier.MEDIUM, signals.currentSnapshot().bandwidthTier)
        assertNull(signals.estimatedTransferSeconds(1024L * 1024L))

        // 无效样本（字节/耗时 <= 0）安全忽略
        signals.recordTransfer(bytes = 0L, durationMs = 1_000L)
        signals.recordTransfer(bytes = 1_000_000L, durationMs = 0L)
        assertEquals(0L, signals.currentSnapshot().sampleCount)

        // 首样本 20 MiB/s -> FAST
        val twentyMiB = 20L * 1024L * 1024L
        signals.recordTransfer(bytes = twentyMiB, durationMs = 1_000L)
        assertEquals(twentyMiB, signals.currentSnapshot().ewmaBytesPerSec)
        assertEquals(BandwidthTier.FAST, signals.currentSnapshot().bandwidthTier)
        assertEquals(0.5, signals.estimatedTransferSeconds(10L * 1024L * 1024L)!!, 1e-3)

        // 连续汇报低速 1 MiB/s 样本：EWMA (alpha = 0.30) 平滑拉低至 MEDIUM 再至 SLOW
        val oneMiB = 1024L * 1024L
        signals.recordTransfer(bytes = oneMiB, durationMs = 1_000L)
        // 0.3 * 1 MiB + 0.7 * 20 MiB = 14.3 MiB/s -> MEDIUM (< 15 MiB/s)
        assertEquals(BandwidthTier.MEDIUM, signals.currentSnapshot().bandwidthTier)

        repeat(8) {
            signals.recordTransfer(bytes = oneMiB, durationMs = 1_000L)
        }
        assertEquals(BandwidthTier.SLOW, signals.currentSnapshot().bandwidthTier)

        // 切换网络传输形态自动清零旧链路 EWMA，蜂窝未采样回落 SLOW
        signals.onTransportChanged(NetworkTransportKind.CELLULAR_ONLY)
        val afterSwitch = signals.currentSnapshot()
        assertEquals(0L, afterSwitch.sampleCount)
        assertEquals(0L, afterSwitch.ewmaBytesPerSec)
        assertEquals(BandwidthTier.SLOW, afterSwitch.bandwidthTier)
    }

    @Test
    @Suppress("DEPRECATION")
    fun `内存水位感知融合onTrimMemory与双堆探针并在恢复窗后自愈`() {
        var now = 10_000L
        var heapRatio = 0.25f
        val signals = SchedulingSignals(
            clockMs = { now },
            heapUsedRatioProvider = { heapRatio },
        )
        assertEquals(MemoryPressure.NORMAL, signals.currentSnapshot().memoryPressure)

        // UI_HIDDEN (20 > RUNNING_CRITICAL 15) 不得误判为危机
        signals.onTrimMemory(ComponentCallbacks2.TRIM_MEMORY_UI_HIDDEN)
        assertEquals(MemoryPressure.NORMAL, signals.currentSnapshot().memoryPressure)

        // RUNNING_LOW -> MODERATE
        signals.onTrimMemory(ComponentCallbacks2.TRIM_MEMORY_RUNNING_LOW)
        assertEquals(MemoryPressure.MODERATE, signals.currentSnapshot().memoryPressure)

        // COMPLETE / RUNNING_CRITICAL -> CRITICAL（高优先级覆盖低优先级）
        signals.onTrimMemory(ComponentCallbacks2.TRIM_MEMORY_RUNNING_CRITICAL)
        assertEquals(MemoryPressure.CRITICAL, signals.currentSnapshot().memoryPressure)

        // 超过 TRIM_MEMORY_HOLD_MS (20s) 自动自愈回 NORMAL
        now += SchedulingSignals.TRIM_MEMORY_HOLD_MS
        assertEquals(MemoryPressure.NORMAL, signals.currentSnapshot().memoryPressure)

        // 堆占用探针：>= 0.60 MODERATE，>= 0.80 CRITICAL
        heapRatio = 0.65f
        assertEquals(MemoryPressure.MODERATE, signals.currentSnapshot().memoryPressure)
        heapRatio = 0.85f
        assertEquals(MemoryPressure.CRITICAL, signals.currentSnapshot().memoryPressure)
    }

    @Test
    fun `作用域化交互态按优先级仲裁且乱序释放不误清高优态`() {
        val signals = SchedulingSignals()
        assertEquals(InteractionState.IDLE, signals.currentSnapshot().interactionState)

        signals.beginInteraction("grid:all", InteractionState.FLINGING)
        assertEquals(InteractionState.FLINGING, signals.currentSnapshot().interactionState)

        signals.beginInteraction("detail:img", InteractionState.DETAIL_IMAGE)
        assertEquals(InteractionState.DETAIL_IMAGE, signals.currentSnapshot().interactionState)

        signals.beginInteraction("detail:vid", InteractionState.VIDEO_PLAYING)
        assertEquals(InteractionState.VIDEO_PLAYING, signals.currentSnapshot().interactionState)

        // 先结束低优先级 DETAIL_IMAGE：当前仍应维持 VIDEO_PLAYING
        signals.endInteraction("detail:img")
        assertEquals(InteractionState.VIDEO_PLAYING, signals.currentSnapshot().interactionState)

        // 结束 VIDEO_PLAYING：平滑回落仍在进行的网格 FLINGING
        signals.endInteraction("detail:vid")
        assertEquals(InteractionState.FLINGING, signals.currentSnapshot().interactionState)

        // 全部结束：回到 IDLE
        signals.endInteraction("grid:all")
        assertEquals(InteractionState.IDLE, signals.currentSnapshot().interactionState)
    }
}
