package media.qimeng.app.core.data.coil

import java.io.File
import media.qimeng.app.core.data.di.isDiskCacheDataFileName

/** 旧混合缓存目录名（存量迁移用） */
internal const val LEGACY_DISK_CACHE_DIR = "image_cache"

/** 唯一缩略图磁盘缓存目录名（D-04：沿用既有物理目录以保留升级用户的存量缩略图缓存） */
internal const val NAS_DISK_CACHE_DIR = "image_cache_nas"

/**
 * 详情原图临时 LRU 磁盘缓存目录名（P5-6 / D-20 第 5 条）：
 * 物理隔离于 [NAS_DISK_CACHE_DIR]，避免大体积原图将数千张 1024px 缩略图挤出 LRU。
 */
internal const val ORIGINAL_DISK_CACHE_DIR = "image_cache_original_nas"

/** 已退役的旧内嵌本地端缓存目录名（初始化时安全静默清理，回收手机存储空间） */
internal const val DEPRECATED_LOCAL_DISK_CACHE_DIR = "image_cache_local"

/** 原图临时即用即删目录名（用户设 `OriginalDiskCacheQuota.OFF` 时承接单页原图文件，离页立即删） */
internal const val ORIGINAL_EPHEMERAL_CACHE_DIR = "image_original_ephemeral"

/**
 * 存量缓存迁移（幂等）：将旧版 [LEGACY_DISK_CACHE_DIR] 整体重命名为 [NAS_DISK_CACHE_DIR]。
 * 仅在「旧目录存在且目标目录不存在」时执行，两目录并存时保持现状不合并。
 *
 * @return 是否实际发生了迁移（调用方记档日志）
 */
internal fun migrateLegacyImageCacheDir(cacheRoot: File): Boolean {
    val legacy = File(cacheRoot, LEGACY_DISK_CACHE_DIR)
    val nasDir = File(cacheRoot, NAS_DISK_CACHE_DIR)
    if (!legacy.isDirectory || nasDir.exists()) return false
    return legacy.renameTo(nasDir)
}

/**
 * 清理已退役的旧内嵌端缩略图缓存目录（D-04，幂等、安全静默）：
 * 只删除 [cacheRoot] 下的 [DEPRECATED_LOCAL_DISK_CACHE_DIR] 目录本身，绝不触碰
 * [NAS_DISK_CACHE_DIR]；不存在或删除异常时静默返回 false，不阻断 ImageLoader 初始化。
 */
internal fun cleanupDeprecatedLocalImageCacheDir(cacheRoot: File): Boolean {
    val deprecatedDir = File(cacheRoot, DEPRECATED_LOCAL_DISK_CACHE_DIR)
    if (!deprecatedDir.exists()) return false
    return runCatching { deprecatedDir.deleteRecursively() }.getOrDefault(false)
}

/**
 * 统计磁盘缓存目录当前实际占用与 `.1` 数据文件数（供原图临时盘缓存关闭档未装配
 * `DiskCache` 时兜底读取残留文件统计）。
 */
internal fun resolveDiskCacheUsage(cacheDir: File): Pair<Long, Int> {
    if (!cacheDir.isDirectory) return 0L to 0
    var bytes = 0L
    var count = 0
    cacheDir.walkTopDown().forEach { file ->
        if (file.isFile) {
            bytes += file.length()
            if (isDiskCacheDataFileName(file.name)) count++
        }
    }
    return bytes to count
}

/**
 * 清空未装配 `DiskCache` 实例时的目录内容（幂等，目录不存在时安全返回 false）。
 */
internal fun clearDiskCacheDirectory(cacheDir: File): Boolean {
    if (!cacheDir.exists()) return false
    return runCatching { cacheDir.deleteRecursively() }.getOrDefault(false)
}

/**
 * 清理原图即用即删目录中的历史残留临时文件（进程被强杀时可能遗留），绝不触碰缩略图池或原图 LRU 池。
 */
internal fun cleanupOriginalEphemeralDir(cacheRoot: File): Boolean {
    val ephemeralDir = File(cacheRoot, ORIGINAL_EPHEMERAL_CACHE_DIR)
    if (!ephemeralDir.exists()) return false
    return runCatching { ephemeralDir.deleteRecursively() }.getOrDefault(false)
}

/** logcat 标签单源（CoilModule 装配/清空日志共用） */
internal const val LOG_TAG = "QimengCache"
