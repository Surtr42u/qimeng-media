package media.qimeng.app.core.data.coil

import android.content.ComponentCallbacks2
import android.content.Context
import android.content.res.Configuration
import android.util.Log
import coil3.memory.MemoryCache

/** 正常设备 `MemoryCache` 强引用上限（128 MiB）：告别 `768 MiB × 30% = 230 MiB` 虚高池。 */
const val NORMAL_MEMORY_CACHE_MAX_BYTES = 128L * 1024L * 1024L

/** 正常设备 `MemoryCache` 最小保底值（32 MiB，堆更小时按 25% 堆自动收紧）。 */
const val NORMAL_MEMORY_CACHE_MIN_BYTES = 32L * 1024L * 1024L

/** 正常设备按堆计算比例（20%：512 MiB 堆 ≈ 102 MiB，768 MiB 堆封顶 128 MiB）。 */
const val NORMAL_MEMORY_CACHE_HEAP_RATIO = 0.20

/** 低内存设备（`isLowRamDevice=true`）`MemoryCache` 强引用上限（64 MiB）。 */
const val LOW_RAM_MEMORY_CACHE_MAX_BYTES = 64L * 1024L * 1024L

/** 低内存设备 `MemoryCache` 最小保底值（16 MiB，堆更小时按 25% 堆自动收紧）。 */
const val LOW_RAM_MEMORY_CACHE_MIN_BYTES = 16L * 1024L * 1024L

/** 低内存设备按堆计算比例（15%：256 MiB 堆 ≈ 38 MiB，512 MiB 堆封顶 64 MiB）。 */
const val LOW_RAM_MEMORY_CACHE_HEAP_RATIO = 0.15

/** 极小堆回退分母：确保缓存上限绝不超过应用堆的 1/4。 */
private const val TINY_HEAP_FLOOR_DIVISOR = 4L

/** `ComponentCallbacks2.onTrimMemory` 对应的内存缓存分级修剪动作。 */
enum class MemoryCacheTrimAction {
    /** 无需修剪 */
    NONE,

    /** 减半修剪至 `maxSize / 2`（中度内存压力 / 后台驻留 / UI 不可见保热点缩略图） */
    TRIM_HALF,

    /** 彻底清空（严重内存压力 / 低内存兜底） */
    CLEAR,
}

/**
 * 纯函数：按应用最大堆与低内存设备标记计算 `MemoryCache` 强引用封顶字节数（`P6.5-4b` / `D-23` #6）。
 *
 * - 正常设备按 `20%` 堆计算并封顶至 [NORMAL_MEMORY_CACHE_MAX_BYTES]（128 MiB），512 MiB 堆约 102 MiB，
 *   768 MiB largeHeap 不再膨胀至 230 MiB；
 * - 低内存设备按 `15%` 堆计算并封顶至 [LOW_RAM_MEMORY_CACHE_MAX_BYTES]（64 MiB）。
 */
fun computeMemoryCacheMaxBytes(maxHeapBytes: Long, isLowRam: Boolean): Long {
    val maxCap = if (isLowRam) LOW_RAM_MEMORY_CACHE_MAX_BYTES else NORMAL_MEMORY_CACHE_MAX_BYTES
    val minFloor = if (isLowRam) LOW_RAM_MEMORY_CACHE_MIN_BYTES else NORMAL_MEMORY_CACHE_MIN_BYTES
    val ratio = if (isLowRam) LOW_RAM_MEMORY_CACHE_HEAP_RATIO else NORMAL_MEMORY_CACHE_HEAP_RATIO
    if (maxHeapBytes <= 0L) return minFloor
    val safeFloor = minOf(minFloor, (maxHeapBytes / TINY_HEAP_FLOOR_DIVISOR).coerceAtLeast(1L))
    val scaled = (maxHeapBytes.toDouble() * ratio).toLong()
    return scaled.coerceIn(safeFloor, maxCap)
}

/**
 * 纯函数：将系统 `ComponentCallbacks2.onTrimMemory(level)` 映射为分级修剪动作（`P6.5-4b` / `D-23` #6）：
 * - `RUNNING_MODERATE / RUNNING_LOW / UI_HIDDEN / BACKGROUND / MODERATE` → [MemoryCacheTrimAction.TRIM_HALF]
 *   （短时切后台/切 app 保留一半热点缩略图，回前台零重解）；
 * - `RUNNING_CRITICAL / COMPLETE`（及 `onLowMemory`）→ [MemoryCacheTrimAction.CLEAR]。
 */
@Suppress("DEPRECATION")
fun resolveMemoryCacheTrimAction(level: Int): MemoryCacheTrimAction = when (level) {
    ComponentCallbacks2.TRIM_MEMORY_RUNNING_CRITICAL,
    ComponentCallbacks2.TRIM_MEMORY_COMPLETE,
    -> MemoryCacheTrimAction.CLEAR

    ComponentCallbacks2.TRIM_MEMORY_RUNNING_MODERATE,
    ComponentCallbacks2.TRIM_MEMORY_RUNNING_LOW,
    ComponentCallbacks2.TRIM_MEMORY_UI_HIDDEN,
    ComponentCallbacks2.TRIM_MEMORY_BACKGROUND,
    ComponentCallbacks2.TRIM_MEMORY_MODERATE,
    -> MemoryCacheTrimAction.TRIM_HALF

    else -> MemoryCacheTrimAction.NONE
}

/** 纯函数分发：按修剪动作触发对应的 `trimToSize` 或 `clear` 回调。 */
internal fun dispatchMemoryCacheTrimAction(
    maxSizeBytes: Long,
    action: MemoryCacheTrimAction,
    trimToSize: (Long) -> Unit,
    clear: () -> Unit,
) {
    when (action) {
        MemoryCacheTrimAction.NONE -> Unit
        MemoryCacheTrimAction.TRIM_HALF -> trimToSize((maxSizeBytes / 2L).coerceAtLeast(0L))
        MemoryCacheTrimAction.CLEAR -> clear()
    }
}

/** 对目标 [MemoryCache] 执行分级修剪动作。 */
fun applyMemoryCacheTrimAction(memoryCache: MemoryCache, action: MemoryCacheTrimAction) {
    dispatchMemoryCacheTrimAction(
        maxSizeBytes = memoryCache.maxSize,
        action = action,
        trimToSize = memoryCache::trimToSize,
        clear = memoryCache::clear,
    )
}

/**
 * 在 `applicationContext` 上注册 `ComponentCallbacks2` 响应系统分级内存修剪，
 * 避免与 `:app` 的 `QimengApplication` 耦合。
 */
internal fun registerMemoryCacheTrimCallbacks(context: Context, memoryCache: MemoryCache) {
    context.applicationContext.registerComponentCallbacks(
        object : ComponentCallbacks2 {
            override fun onTrimMemory(level: Int) {
                val action = resolveMemoryCacheTrimAction(level)
                if (action != MemoryCacheTrimAction.NONE) {
                    applyMemoryCacheTrimAction(memoryCache, action)
                    Log.i(LOG_TAG, "MemoryCache onTrimMemory level=$level action=$action size=${memoryCache.size}")
                }
            }

            override fun onConfigurationChanged(newConfig: Configuration) = Unit

            @Deprecated("Deprecated in Android API 34")
            override fun onLowMemory() {
                memoryCache.clear()
                Log.i(LOG_TAG, "MemoryCache onLowMemory cleared")
            }
        },
    )
}
