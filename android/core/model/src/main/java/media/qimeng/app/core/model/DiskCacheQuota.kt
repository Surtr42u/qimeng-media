package media.qimeng.app.core.model

/**
 * Coil 缩略图磁盘缓存 LRU 档位（512MB/1GB/2GB/5GB/8GB/10GB；Phase 2 起默认 2GB 以适配 1024px 单档缩略图，
 * Phase 5 `P5-6` 扩展 8GB/10GB 大库档位，同时保持既有 DataStore MB 整数映射与默认档兼容）。
 * bytes 是 Coil `DiskCache.Builder().maxSizeBytes()` 的入参；label 是设置页行文案。
 */
enum class DiskCacheQuota(
    val label: String,
    val bytes: Long,
) {
    MB512("512MB", 512L * 1024L * 1024L),
    GB1("1GB", 1024L * 1024L * 1024L),
    GB2("2GB", 2L * 1024L * 1024L * 1024L),
    GB5("5GB", 5L * 1024L * 1024L * 1024L),
    GB8("8GB", 8L * 1024L * 1024L * 1024L),
    GB10("10GB", 10L * 1024L * 1024L * 1024L),
    ;

    companion object {
        /** 默认档 2GB（适配 1024px 缩略图；未持久化过或持久化值非法时回落，已有用户选择不受影响） */
        val DEFAULT: DiskCacheQuota = GB2

        /** 持久化只存 MB 整数（DataStore int 键），读回时映射；未知值回落默认档 */
        fun fromMb(megabytes: Int): DiskCacheQuota =
            entries.firstOrNull { it.bytes / BYTES_PER_MB == megabytes.toLong() } ?: DEFAULT

        /** 字节 → MB（持久化写入用） */
        val BYTES_PER_MB: Long = 1024L * 1024L
    }
}

/**
 * 详情原图临时 LRU 盘缓存档位（P5-6 / D-20 第 5 条）：
 * 落在独立目录 `image_cache_original_nas`，绝不与缩略图池 `image_cache_nas` 混放，避免大原图把数千张缩略图挤出 LRU。
 * 支持关闭（0MB）与 512MB/1GB/2GB/4GB；默认 512MB；视频源文件仍严禁落盘。
 */
enum class OriginalDiskCacheQuota(
    val label: String,
    val bytes: Long,
) {
    OFF("关闭", 0L),
    MB512("512MB", 512L * 1024L * 1024L),
    GB1("1GB", 1024L * 1024L * 1024L),
    GB2("2GB", 2L * 1024L * 1024L * 1024L),
    GB4("4GB", 4L * 1024L * 1024L * 1024L),
    ;

    companion object {
        /** 默认 512MB：兼顾近期浏览/预载原图秒开与手机存储占用 */
        val DEFAULT: OriginalDiskCacheQuota = MB512

        /** 持久化只存 MB 整数（0 合法表示关闭，负数/未知值回落默认档 512MB） */
        fun fromMb(megabytes: Int): OriginalDiskCacheQuota =
            entries.firstOrNull { it.bytes / BYTES_PER_MB == megabytes.toLong() } ?: DEFAULT

        /** 字节 → MB（持久化写入用） */
        val BYTES_PER_MB: Long = 1024L * 1024L
    }
}
