package media.qimeng.app.core.data.prefetch

import coil3.disk.DiskCache
import media.qimeng.app.core.data.coil.SignedMediaCacheKeys

/**
 * 预取磁盘探测：预取单条之前先按稳定键直查磁盘缓存，命中即跳过 Coil execute。
 *
 * 键推导与写入侧同源（[SignedMediaCacheKeys.stableKey]），探测失败按「未缓存」
 * 退化为原 execute 路径，Snapshot 即取即闭避免持有读锁。
 */
internal class PrefetchDiskProbe(private val diskCache: DiskCache) {

    /** 该 URL 的缩略图是否已在磁盘缓存（稳定键推导 + 直查磁盘缓存；探测失败按未缓存） */
    fun isDiskCached(url: String): Boolean {
        val key = SignedMediaCacheKeys.stableKey(url) ?: return false
        return runCatching {
            diskCache.openSnapshot(key)?.also { it.close() } != null
        }.getOrDefault(false)
    }
}
