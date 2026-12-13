package media.qimeng.app.feature.detail

import coil3.decode.DataSource
import media.qimeng.app.core.data.coil.OriginalFileSource
import media.qimeng.app.core.model.MediaKind

/**
 * 详情原图加载阶段耗时轻量诊断格式器（P5-6 / P6.5-4b 升级）：
 * 仅输出聚合统计量、渲染路径与来源分类，**严禁记录文件名、路径、资产 ID、主机地址或签名 URL**。
 */
internal const val DETAIL_PERF_LOG_TAG = "QimengDetailPerf"
private const val NANOS_PER_MILLI = 1_000_000L

internal fun nanosToElapsedMs(startNanos: Long, endNanos: Long = System.nanoTime()): Long =
    ((endNanos - startNanos).coerceAtLeast(0L)) / NANOS_PER_MILLI

internal fun dataSourceLabel(dataSource: DataSource): String = when (dataSource) {
    DataSource.MEMORY_CACHE, DataSource.MEMORY -> "memory"
    DataSource.DISK -> "disk"
    DataSource.NETWORK -> "network"
}

internal fun originalFileSourceLabel(source: OriginalFileSource): String = when (source) {
    OriginalFileSource.DISK_CACHE -> "disk"
    OriginalFileSource.NETWORK_CACHED -> "network_cached"
    OriginalFileSource.NETWORK_EPHEMERAL -> "network_ephemeral"
}

internal fun formatOriginalLoadedLog(
    mediaType: MediaKind,
    renderMode: String,
    origSource: String,
    fetchDecodeMs: Long,
    totalMs: Long,
    sizeBytes: Long?,
    width: Int,
    height: Int,
): String =
    "originalLoaded media=${mediaType.name} mode=$renderMode source=$origSource " +
        "fetchDecodeMs=$fetchDecodeMs totalMs=$totalMs " +
        "sizeBytes=${sizeBytes ?: -1L} dims=${width}x${height}"

internal fun formatOriginalFailedLog(
    mediaType: MediaKind,
    failureKind: ImageFailureKind,
    totalMs: Long,
    sizeBytes: Long?,
): String =
    "originalFailed media=${mediaType.name} failure=${failureKind.name} " +
        "elapsedMs=$totalMs sizeBytes=${sizeBytes ?: -1L}"
