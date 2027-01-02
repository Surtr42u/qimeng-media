package media.qimeng.app.feature.detail

import media.qimeng.app.core.data.prefetch.MemoryPressure

/**
 * 邻位预热执行模式（`P6.5-4b` / `D-23` #3/#6）：
 * - [SKIP]：跳过（内存临界、预计传输过慢堵管、体积异常或 `OFF` 档降级）；
 * - [DISK_ONLY]：仅落 `image_cache_original_nas` 磁盘缓存，不占解码 RAM（用于其余 `>4096px` 超大图、
 *   动图超大图、中度内存压力、大文件或中等传输耗时项；`OFF` 档自动转为 [SKIP]）；
 * - [BASE_AND_DISK]：落原图盘缓存并预解 `≤ 2048px` 适配底图进 `TiledBaseBitmapCache`（窗口内最多 1 张
 *   最近 `> 4096px` 静态超大图，且不建 `BitmapRegionDecoder`）；
 * - [MEMORY_AND_DISK]：常规 `≤ 4096px` 图且内存充裕、预计传输快，直接预热内存与盘缓存。
 */
enum class PreloadMode {
    SKIP,
    DISK_ONLY,
    BASE_AND_DISK,
    MEMORY_AND_DISK,
}

/**
 * 详情页图片预载窗口策略（拍板③ + `P6.5-4b` 智能 `Lane P1` 预热分级，纯函数零 IO）：
 *
 * - 窗口 = 前 1 后 2（不含当前），按距当前距离升序 `[+1, -1, +2]`；不环绕、不越界；
 * - 详情到齐后由 [decidePreloadMode] / [eligibleTargets] 结合 `SchedulingSignals` 的
 *   [MemoryPressure] 与 `estimatedTransferSeconds(sizeBytes)` 动态分级为
 *   `MEMORY_AND_DISK` / `DISK_ONLY` / `SKIP`。
 */
object DetailPreloadPolicy {
    /** 内存预热单文件字节预算（16 MiB，覆盖常见 10 MB 级高清图）；超出后降级为 `DISK_ONLY`（开启原图盘缓存时）。 */
    const val MAX_ORIGINAL_PREFETCH_BYTES = 16L * 1024L * 1024L

    /** 仅落盘/超大图底图预热单文件字节上限（128 MiB），配合 4.0s 预计传输硬保护防慢网堵管。 */
    const val MAX_DISK_PRELOAD_BYTES = 128L * 1024L * 1024L

    /** 已知尺寸时按 ARGB8888 估计，内存预热不超过 64 MiB 像素（覆盖 4096×4096）；当前原图仍保持原始像素。 */
    const val MAX_DECODED_PREFETCH_BYTES = 64L * 1024L * 1024L

    /** 允许内存+盘预热的预计传输时间阈值（秒）：超此耗时降级为仅落盘。 */
    const val MAX_MEMORY_PRELOAD_TRANSFER_SECONDS = 1.5

    /** 允许超大图 `+1` 底图预热（`BASE_AND_DISK`）的预计传输时间阈值（秒）：超此耗时降级为仅落盘。 */
    const val MAX_BASE_PRELOAD_TRANSFER_SECONDS = 2.5

    /** 允许仅落盘预热的预计传输时间上限（秒）：超此耗时直接 `SKIP` 防堵管。 */
    const val MAX_DISK_PRELOAD_TRANSFER_SECONDS = 4.0

    /** 窗口向前张数（旧版 preloadAround 基础档 backCount=1） */
    const val PRELOAD_BACK = 1

    /** 窗口向后张数（旧版 preloadAround 基础档 forwardCount=2） */
    const val PRELOAD_FORWARD = 2

    /** 超大图判定阈值：长边 > 4096px（与瓦片渲染分流阈值对齐但职责独立）。 */
    const val HUGE_IMAGE_LONG_SIDE = 4096

    /** 窗口内超大图 / 未知尺寸图最多进入内存预热张数。 */
    const val MAX_HUGE_PRELOAD = 1

    /** 窗口内 `> 4096px` 静态超大图最多预热适配底图张数（优先最近 `+1`）。 */
    const val MAX_HUGE_BASE_PRELOAD = 1

    /** 窗口内 `DISK_ONLY` 预热上限，保持磁盘 I/O 与连接槽有界。 */
    const val MAX_DISK_ONLY_PRELOAD = 2

    /** 堆占用比例达到此值视为内存紧张：停止内存预热（仅在原图盘缓存启用且非临界时允许 `DISK_ONLY`）。 */
    const val HEAP_PRESSURE_RATIO = 0.6f

    /**
     * 连续左右滑视频时的落稳等待窗口（毫秒）：
     * 在用户停留超过该窗口前，不创建/重置 `DefaultPreloadManager`、不起 HTTP Range 预解复用、
     * 不启动 `DetailPreloadQueue` 邻位拉取，消除快滑连续视频时的主线程 `reset()` 与带宽/解码争抢。
     */
    const val VIDEO_SWIPE_SETTLE_DELAY_MS = 350L

    /**
     * 计算邻位详情候选（按距当前距离升序：+1、-1、+2），不代表原件可直接开始预取。
     */
    fun computePreload(
        currentIndex: Int,
        ids: List<String>,
        sizeOf: (id: String) -> ImageDims?,
        heapUsedRatio: Float,
    ): List<String> {
        if (currentIndex < 0 || currentIndex >= ids.size) return emptyList()
        val orderedDeltas = listOf(1, -1) + (2..PRELOAD_FORWARD).map { it }
        val result = ArrayList<String>(orderedDeltas.size)
        var hugeEnqueued = 0
        for (delta in orderedDeltas) {
            val index = currentIndex + delta
            if (index < 0 || index >= ids.size) continue
            val id = ids[index]
            if (id == ids[currentIndex]) continue
            val dims = sizeOf(id)
            val isHuge = dims != null && maxOf(dims.width, dims.height) > HUGE_IMAGE_LONG_SIDE
            if (isHuge) {
                if (heapUsedRatio >= HEAP_PRESSURE_RATIO) continue
                if (hugeEnqueued >= MAX_HUGE_PRELOAD) continue
                hugeEnqueued++
            }
            result += id
        }
        return result
    }

    /**
     * 单目标智能预热模式裁决（`P6.5-4b` / `D-23` #3/#6）：
     * - `CRITICAL` → [PreloadMode.SKIP]；
     * - 慢速大体积（预计传输超 [MAX_DISK_PRELOAD_TRANSFER_SECONDS]）→ [PreloadMode.SKIP]；
     * - `> 4096px` 超大图、`MODERATE` 水位、堆紧张或大文件 → [PreloadMode.DISK_ONLY]（`OFF` 档跳过）；
     * - 常规 `≤ 4096px` 且内存充裕、预计传输快 → [PreloadMode.MEMORY_AND_DISK]。
     */
    fun decidePreloadMode(
        target: DetailPreloadTarget,
        memoryPressure: MemoryPressure,
        heapUsedRatio: Float,
        estimatedTransferSeconds: Double?,
        diskCacheEnabled: Boolean,
    ): PreloadMode {
        if (target.isVideo) return PreloadMode.MEMORY_AND_DISK
        if (memoryPressure == MemoryPressure.CRITICAL) return PreloadMode.SKIP
        if (estimatedTransferSeconds != null && estimatedTransferSeconds > MAX_DISK_PRELOAD_TRANSFER_SECONDS) {
            return PreloadMode.SKIP
        }
        val bytes = target.sizeBytes ?: return PreloadMode.SKIP
        if (bytes <= 0L || bytes > MAX_DISK_PRELOAD_BYTES) return PreloadMode.SKIP

        val dims = target.dims?.takeIf { it.width > 0 && it.height > 0 }
        val isHuge = dims != null && maxOf(dims.width, dims.height) > HUGE_IMAGE_LONG_SIDE
        val exceedsDecodedBudget = dims != null && dims.width.toLong() * dims.height > MAX_DECODED_PREFETCH_BYTES / 4
        val transferFastEnough =
            estimatedTransferSeconds == null || estimatedTransferSeconds <= MAX_MEMORY_PRELOAD_TRANSFER_SECONDS
        val baseTransferFastEnough =
            estimatedTransferSeconds == null || estimatedTransferSeconds <= MAX_BASE_PRELOAD_TRANSFER_SECONDS

        val canWarmMemory = memoryPressure == MemoryPressure.NORMAL &&
            heapUsedRatio < HEAP_PRESSURE_RATIO &&
            !isHuge &&
            !exceedsDecodedBudget &&
            bytes <= MAX_ORIGINAL_PREFETCH_BYTES &&
            transferFastEnough

        val canWarmHugeBase = !target.isAnimated &&
            isHuge &&
            diskCacheEnabled &&
            memoryPressure == MemoryPressure.NORMAL &&
            heapUsedRatio < HEAP_PRESSURE_RATIO &&
            baseTransferFastEnough

        return when {
            canWarmMemory -> PreloadMode.MEMORY_AND_DISK
            canWarmHugeBase -> PreloadMode.BASE_AND_DISK
            diskCacheEnabled -> PreloadMode.DISK_ONLY
            else -> PreloadMode.SKIP
        }
    }

    /**
     * 详情到齐后按内存水位、实测带宽预估耗时与原图盘开关统一裁决实际预热清单与模式。
     *
     * 当 [isCurrentVideo] 为 true 时，跳过体积超过 [MAX_ORIGINAL_PREFETCH_BYTES] 或长边超过
     * [HUGE_IMAGE_LONG_SIDE] 的邻位图片目标，避免视频海报态预拉超大原图抢占起播带宽；
     * 普通邻位图片与邻位视频海报照常保留。
     */
    fun eligibleTargets(
        targets: List<DetailPreloadTarget>,
        heapUsedRatio: Float,
        memoryPressure: MemoryPressure = MemoryPressure.NORMAL,
        estimatedTransferSeconds: (Long) -> Double? = { null },
        diskCacheEnabled: Boolean = false,
        isCurrentVideo: Boolean = false,
    ): List<DetailPreloadTarget> {
        var uncertainMemoryCount = 0
        var hugeBaseCount = 0
        var diskOnlyCount = 0
        val result = ArrayList<DetailPreloadTarget>(targets.size)
        for (target in targets) {
            if (isCurrentVideo && !target.isVideo) {
                val dims = target.dims?.takeIf { it.width > 0 && it.height > 0 }
                val isHugeByDims = dims != null && maxOf(dims.width, dims.height) > HUGE_IMAGE_LONG_SIDE
                val isHugeByBytes = target.sizeBytes != null && target.sizeBytes > MAX_ORIGINAL_PREFETCH_BYTES
                if (isHugeByDims || isHugeByBytes) continue
            }
            val estSec = target.sizeBytes?.let(estimatedTransferSeconds)
            var mode = decidePreloadMode(
                target = target,
                memoryPressure = memoryPressure,
                heapUsedRatio = heapUsedRatio,
                estimatedTransferSeconds = estSec,
                diskCacheEnabled = diskCacheEnabled,
            )
            if (mode == PreloadMode.SKIP) continue
            if (!target.isVideo && mode == PreloadMode.MEMORY_AND_DISK) {
                val dims = target.dims?.takeIf { it.width > 0 && it.height > 0 }
                if (dims == null) {
                    if (uncertainMemoryCount >= MAX_HUGE_PRELOAD) {
                        mode = if (diskCacheEnabled) PreloadMode.DISK_ONLY else PreloadMode.SKIP
                    } else {
                        uncertainMemoryCount++
                    }
                }
            }
            if (mode == PreloadMode.SKIP) continue
            if (mode == PreloadMode.BASE_AND_DISK) {
                if (hugeBaseCount >= MAX_HUGE_BASE_PRELOAD) {
                    mode = PreloadMode.DISK_ONLY
                } else {
                    hugeBaseCount++
                }
            }
            if (mode == PreloadMode.DISK_ONLY) {
                if (diskOnlyCount >= MAX_DISK_ONLY_PRELOAD) continue
                diskOnlyCount++
            }
            result += target.copy(mode = mode)
        }
        return result
    }
}

/** 已知图片尺寸（像素）；预载策略与尺寸缓存共享的最小结构 */
data class ImageDims(val width: Int, val height: Int)
