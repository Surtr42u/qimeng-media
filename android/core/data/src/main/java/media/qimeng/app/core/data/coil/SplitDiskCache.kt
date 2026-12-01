package media.qimeng.app.core.data.coil

import java.io.File

/** 旧混合缓存目录名（存量迁移用） */
internal const val LEGACY_DISK_CACHE_DIR = "image_cache"

/** 唯一缩略图磁盘缓存目录名（D-04：沿用既有物理目录以保留升级用户的存量缩略图缓存） */
internal const val NAS_DISK_CACHE_DIR = "image_cache_nas"

/** 已退役的旧内嵌本地端缓存目录名（初始化时安全静默清理，回收手机存储空间） */
internal const val DEPRECATED_LOCAL_DISK_CACHE_DIR = "image_cache_local"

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

/** logcat 标签单源（CoilModule 装配/清空日志共用） */
internal const val LOG_TAG = "QimengCache"
