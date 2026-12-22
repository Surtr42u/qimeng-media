package media.qimeng.app.feature.detail.image

import android.content.ComponentCallbacks2
import android.content.Context
import android.content.res.Configuration
import android.graphics.Bitmap
import androidx.compose.runtime.Composable
import androidx.compose.runtime.remember
import dagger.hilt.EntryPoint
import dagger.hilt.InstallIn
import dagger.hilt.android.EntryPointAccessors
import dagger.hilt.android.qualifiers.ApplicationContext
import dagger.hilt.components.SingletonComponent
import java.util.LinkedHashMap
import javax.inject.Inject
import javax.inject.Singleton
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.launch
import media.qimeng.app.core.data.coil.MemoryCacheTrimAction
import media.qimeng.app.core.data.coil.resolveMemoryCacheTrimAction
import media.qimeng.app.core.data.prefetch.MemoryPressure
import media.qimeng.app.core.data.prefetch.SchedulingSignals
import media.qimeng.app.core.network.di.ApplicationScope

/**
 * 超大图适配底图内存缓存条目（仅存 `≤ 2048px` 底图与文件头探测尺寸，严禁持有 `BitmapRegionDecoder` 或 `OriginalFileLease`）。
 */
internal data class CachedTiledBase(
    val baseBitmap: Bitmap,
    val baseLayerSampleSize: Int,
    val bounds: ProbedImageBounds,
)

/**
 * 纯 JVM 线程安全有界 LRU 底图缓存核（上限 2 张 / 32 MiB）：
 * - 淘汰与清空时绝不主动 `recycle()`，交由 GC 回收，杜绝与活跃舞台绘制竞态；
 * - 响应内存水位（非 [MemoryPressure.NORMAL] 即清空）与系统 `onTrimMemory`（`TRIM_HALF`/`CLEAR` 立即清空）。
 */
internal class BoundedTiledBaseCacheCore<V : Any>(
    val maxEntries: Int = MAX_ENTRIES,
    val maxBytes: Long = MAX_BYTES,
) {
    private data class Entry<V>(
        val value: V,
        val sizeBytes: Long,
    )

    private val lock = Any()
    private val entries = LinkedHashMap<String, Entry<V>>(4, 0.75f, true)
    private var totalBytes: Long = 0L

    val currentBytes: Long
        get() = synchronized(lock) { totalBytes }

    val size: Int
        get() = synchronized(lock) { entries.size }

    fun get(key: String): V? = synchronized(lock) {
        entries[key]?.value
    }

    fun put(key: String, value: V, sizeBytes: Long): Boolean {
        if (maxEntries <= 0 || maxBytes <= 0L || sizeBytes <= 0L || sizeBytes > maxBytes) {
            return false
        }
        synchronized(lock) {
            val previous = entries.remove(key)
            if (previous != null) {
                totalBytes = (totalBytes - previous.sizeBytes).coerceAtLeast(0L)
            }
            entries[key] = Entry(value = value, sizeBytes = sizeBytes)
            totalBytes += sizeBytes
            trimLocked()
            return true
        }
    }

    fun remove(key: String): V? = synchronized(lock) {
        val removed = entries.remove(key) ?: return@synchronized null
        totalBytes = (totalBytes - removed.sizeBytes).coerceAtLeast(0L)
        removed.value
    }

    fun clear() {
        synchronized(lock) {
            entries.clear()
            totalBytes = 0L
        }
    }

    fun onMemoryPressure(pressure: MemoryPressure) {
        if (pressure != MemoryPressure.NORMAL) {
            clear()
        }
    }

    fun onTrimMemory(level: Int) {
        if (resolveMemoryCacheTrimAction(level) != MemoryCacheTrimAction.NONE) {
            clear()
        }
    }

    private fun trimLocked() {
        val iterator = entries.entries.iterator()
        while ((entries.size > maxEntries || totalBytes > maxBytes) && iterator.hasNext()) {
            val oldest = iterator.next()
            iterator.remove()
            totalBytes = (totalBytes - oldest.value.sizeBytes).coerceAtLeast(0L)
        }
    }

    companion object {
        /** 最多常驻 2 张超大图适配底图（当前与 `+1` 邻位）。 */
        const val MAX_ENTRIES = 2

        /** 适配底图内存上限（32 MiB：单张 2048×2048 ARGB_8888 约 16 MiB）。 */
        const val MAX_BYTES = 32L * 1024L * 1024L
    }
}

/**
 * 超大图 `≤ 2048px` 底图单例内存缓存（上限 2 张 / 32 MiB）：
 * 供详情页 `PreloadMode.BASE_AND_DISK` 预热与 `OriginalImageLoaderPipeline` 0ms 双命中复用；
 * 随 `SchedulingSignals` 非 `NORMAL` 水位及 `ComponentCallbacks2.onTrimMemory` / `onLowMemory` 立即清空。
 */
@Singleton
class TiledBaseBitmapCache @Inject constructor(
    @ApplicationContext context: Context,
    private val schedulingSignals: SchedulingSignals,
    @ApplicationScope appScope: CoroutineScope,
) {
    private val core = BoundedTiledBaseCacheCore<CachedTiledBase>()

    private val memoryCallbacks = object : ComponentCallbacks2 {
        override fun onTrimMemory(level: Int) {
            core.onTrimMemory(level)
        }

        override fun onConfigurationChanged(newConfig: Configuration) = Unit

        @Suppress("DEPRECATION")
        override fun onLowMemory() {
            core.clear()
        }
    }

    init {
        context.applicationContext.registerComponentCallbacks(memoryCallbacks)
        appScope.launch {
            schedulingSignals.snapshot.collect { snap ->
                core.onMemoryPressure(snap.memoryPressure)
            }
        }
    }

    internal fun get(stableKey: String): CachedTiledBase? {
        val cached = core.get(stableKey) ?: return null
        if (cached.baseBitmap.isRecycled) {
            core.remove(stableKey)
            return null
        }
        return cached
    }

    internal fun put(stableKey: String, entry: CachedTiledBase): Boolean {
        if (entry.baseBitmap.isRecycled) return false
        if (schedulingSignals.currentSnapshot().memoryPressure != MemoryPressure.NORMAL) {
            core.clear()
            return false
        }
        val sizeBytes = entry.baseBitmap.allocationByteCount.toLong().coerceAtLeast(1L)
        return core.put(stableKey, entry, sizeBytes)
    }

    fun clear() {
        core.clear()
    }
}

/** Hilt 入口点：供 `:feature:detail` Compose 阶段获取超大图底图单例缓存。 */
@EntryPoint
@InstallIn(SingletonComponent::class)
interface TiledBaseBitmapCacheEntryPoint {
    fun tiledBaseBitmapCache(): TiledBaseBitmapCache
}

/** 获取超大图底图内存缓存（Preview 或非 Hilt 测试环境安全回退 null）。 */
@Composable
internal fun rememberTiledBaseBitmapCache(context: Context): TiledBaseBitmapCache? =
    remember(context) {
        runCatching {
            EntryPointAccessors.fromApplication(
                context.applicationContext,
                TiledBaseBitmapCacheEntryPoint::class.java,
            ).tiledBaseBitmapCache()
        }.getOrNull()
    }
