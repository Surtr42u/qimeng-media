package media.qimeng.app.core.data.coil

import android.content.ComponentCallbacks2
import coil3.memory.MemoryCache
import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Test

/**
 * `MemoryCache` 封顶计算与 `onTrimMemory` 分级修剪策略单测（`P6.5-4b` / `D-23` #6）。
 */
class CoilMemoryPolicyTest {

    @Test
    fun `正常设备按堆保守比例计算并封顶至128MiB`() {
        val mib = 1024L * 1024L
        // 768 MiB largeHeap 不再按 30% 膨胀至 ~230 MiB，严格封顶 128 MiB
        assertEquals(128L * mib, computeMemoryCacheMaxBytes(maxHeapBytes = 768L * mib, isLowRam = false))
        // 512 MiB 堆 → 20% = ~102.4 MiB（落在 96~128 MiB 合理区间）
        val on512 = computeMemoryCacheMaxBytes(maxHeapBytes = 512L * mib, isLowRam = false)
        assertTrue("512 MiB 堆缓存应在 96~128 MiB 区间，实际=$on512", on512 in (96L * mib)..(128L * mib))
        // 256 MiB 堆 → ~51.2 MiB
        val on256 = computeMemoryCacheMaxBytes(maxHeapBytes = 256L * mib, isLowRam = false)
        assertTrue(on256 in (48L * mib)..(56L * mib))
    }

    @Test
    fun `低内存设备进一步收紧并封顶至64MiB`() {
        val mib = 1024L * 1024L
        assertEquals(64L * mib, computeMemoryCacheMaxBytes(maxHeapBytes = 512L * mib, isLowRam = true))
        val on256 = computeMemoryCacheMaxBytes(maxHeapBytes = 256L * mib, isLowRam = true)
        assertTrue("低内存 256 MiB 堆缓存应 ≤ 64 MiB，实际=$on256", on256 in (32L * mib)..(42L * mib))
    }

    @Test
    fun `异常或极小堆输入安全回退且不越界`() {
        assertEquals(NORMAL_MEMORY_CACHE_MIN_BYTES, computeMemoryCacheMaxBytes(0L, isLowRam = false))
        assertEquals(LOW_RAM_MEMORY_CACHE_MIN_BYTES, computeMemoryCacheMaxBytes(-1L, isLowRam = true))
        val tinyHeap = 16L * 1024L * 1024L
        assertTrue(computeMemoryCacheMaxBytes(tinyHeap, isLowRam = false) <= tinyHeap / 4L)
    }

    @Suppress("DEPRECATION")
    @Test
    fun `onTrimMemory分级映射与执行动作一致`() {
        val halfLevels = listOf(
            ComponentCallbacks2.TRIM_MEMORY_RUNNING_MODERATE,
            ComponentCallbacks2.TRIM_MEMORY_RUNNING_LOW,
            ComponentCallbacks2.TRIM_MEMORY_UI_HIDDEN,
            ComponentCallbacks2.TRIM_MEMORY_BACKGROUND,
            ComponentCallbacks2.TRIM_MEMORY_MODERATE,
        )
        halfLevels.forEach { level ->
            assertEquals("level=$level", MemoryCacheTrimAction.TRIM_HALF, resolveMemoryCacheTrimAction(level))
        }

        val clearLevels = listOf(
            ComponentCallbacks2.TRIM_MEMORY_RUNNING_CRITICAL,
            ComponentCallbacks2.TRIM_MEMORY_COMPLETE,
        )
        clearLevels.forEach { level ->
            assertEquals("level=$level", MemoryCacheTrimAction.CLEAR, resolveMemoryCacheTrimAction(level))
        }

        assertEquals(MemoryCacheTrimAction.NONE, resolveMemoryCacheTrimAction(-1))

        val trimmedSizes = mutableListOf<Long>()
        var clearCalls = 0
        val maxSize = 100L * 1024L * 1024L

        dispatchMemoryCacheTrimAction(maxSize, MemoryCacheTrimAction.NONE, trimmedSizes::add) { clearCalls++ }
        assertTrue(trimmedSizes.isEmpty())
        assertEquals(0, clearCalls)

        dispatchMemoryCacheTrimAction(maxSize, MemoryCacheTrimAction.TRIM_HALF, trimmedSizes::add) { clearCalls++ }
        assertEquals(listOf(50L * 1024L * 1024L), trimmedSizes)
        assertEquals(0, clearCalls)

        dispatchMemoryCacheTrimAction(maxSize, MemoryCacheTrimAction.CLEAR, trimmedSizes::add) { clearCalls++ }
        assertEquals(1, clearCalls)

        // 真实 Coil MemoryCache 冒烟：确认 maxSizeBytes 封顶 + 关闭弱引用表装配与 trimToSize / clear 均可安全调用
        val realCache = MemoryCache.Builder()
            .maxSizeBytes(maxSize)
            .weakReferencesEnabled(false)
            .build()
        assertEquals(maxSize, realCache.maxSize)
        applyMemoryCacheTrimAction(realCache, MemoryCacheTrimAction.TRIM_HALF)
        applyMemoryCacheTrimAction(realCache, MemoryCacheTrimAction.CLEAR)
        assertEquals(0L, realCache.size)
    }
}
