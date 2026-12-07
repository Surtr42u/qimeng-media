package media.qimeng.app.core.data.repository

import kotlinx.coroutines.flow.Flow
import media.qimeng.app.core.model.ThumbnailCacheProgress
import media.qimeng.app.core.model.DiskCacheQuota
import media.qimeng.app.core.model.OriginalDiskCacheQuota
import media.qimeng.app.core.model.MostViewedEntry
import media.qimeng.app.core.model.RankingEntry
import media.qimeng.app.core.model.RecommendPrefsValues
import media.qimeng.app.core.model.StatsOverviewValues
import media.qimeng.app.core.model.TopAuthorEntry
import media.qimeng.app.core.model.TopTagEntry
import media.qimeng.app.core.model.TrendPoint

/** 统计数据端口：窗口总量/精确计数读 overview(range)，多系列同轴数据读 trends(range)。
 * 单类型/来源的旧重载仅保留协议兼容；统计页面不再逐维请求或反推数量。
 */
interface StatsRepository {

    /** 新报告缺失时明确失败；旧数据源不能回退为零活动。 */
    suspend fun browsingReview(range: String): media.qimeng.app.core.model.BrowsingReviewValues =
        error("当前数据源不支持浏览回顾，请更新服务端")

    /** 此刻发现；旧自定义实现须显式报不支持，不伪装成空库。 */
    suspend fun discoveries(seed: Long, limit: Int): List<media.qimeng.app.core.model.DiscoveryEntry> =
        error("当前数据源不支持此刻发现")

    /** 总览（无参数 = 协议缺省 range=all；库存两格静态数字卡数据源） */
    suspend fun overview(): StatsOverviewValues

    /**
     * 总览带窗口（N3 #31a：avgViewsPerFile 的统计窗口由 range 决定）。
     * 默认委托无参版（无 range 感知的实现回落协议缺省行为），SDK 实现覆写实传。
     */
    suspend fun overview(range: String): StatsOverviewValues = overview()

    /** 趋势分桶（range = StatsRangeOption.apiRange；全类型聚合） */
    suspend fun trends(range: String): List<TrendPoint>

    /**
     * 趋势分桶按媒体类型过滤（协议 GET /stats/trends 的 mediaType 单值参数：
     * image/video/animated_image；null=不过滤即全类型）。
     * 默认实现委托全类型查询，保证既有自定义实现不因加参编译破坏。
     */
    suspend fun trends(range: String, mediaType: String?): List<TrendPoint> = trends(range)

    /**
     * 趋势分桶按来源桶过滤（N3 #31b：source=normal|cos，口径同 §6 分区判定；
     * null=不过滤即常规∪COS）。默认委托 mediaType 版（丢 source），SDK 实现覆写实传。
     */
    suspend fun trends(range: String, mediaType: String?, source: String?): List<TrendPoint> =
        trends(range, mediaType)

    /**
     * 常看文件（N3 #31c；metric=views|seconds，DOMAIN_RULES §5 口径：views=窗口内
     * open 次数倒序 / seconds=窗口内 dwell 秒数累计倒序）。
     * 默认空表（无该端点感知的实现给空态，不崩），SDK 实现覆写实传。
     */
    suspend fun mostViewed(range: String, metric: String, limit: Int): List<MostViewedEntry> = emptyList()

    /**
     * 内容榜（2026-09-18 内容榜批：GET /rankings，Web 数据页同款口径——热度=浏览+播放+点赞
     * 累计倒序、period 只做准入过滤、排除 COS；数据页顶卡与详情页「按热度」档数据源，
     * 替换原 most-viewed metric=views 榜）。
     * period 只经 [media.qimeng.app.core.model.StatsRangeOption.rankingsPeriod] 产出，
     * 实现层不拼字符串（C1 映射单点收口，同 range 纪律）。
     * 默认空表（无该端点感知的实现给空态，不崩），SDK 实现覆写实传。
     */
    suspend fun rankings(period: String, limit: Int): List<RankingEntry> = emptyList()

    /** 常看作者（N3 #31d；窗口内作者关联资产 open 次数倒序）。默认空表，SDK 实现覆写实传。 */
    suspend fun topAuthors(range: String, limit: Int): List<TopAuthorEntry> = emptyList()

    /** 常看标签（N3 #31d；窗口内带标签资产 open 次数倒序）。默认空表，SDK 实现覆写实传。 */
    suspend fun topTags(range: String, limit: Int): List<TopTagEntry> = emptyList()
}

/** 推荐偏好端口（C4：GET/PUT /recommendations/prefs 9 维载荷） */
interface RecommendPrefsRepository {

    suspend fun prefs(): RecommendPrefsValues

    suspend fun putPrefs(values: RecommendPrefsValues)
}

/** 系统信息端口（C6：版本信息显示服务端版本） */
interface SystemInfoRepository {

    /** `GET /system/status` 的 version 字段；服务端未返回时为 null */
    suspend fun serverVersion(): String?
}

/**
 * Coil 磁盘缓存档位持久化端口（C5：DataStore 键值，重启生效——Coil 官方口径
 * 同目录多 DiskCache 实例并发会损坏缓存，运行中重建 ImageLoader 不做）。
 */
interface DiskCachePrefsRepository {

    /** 当前档位（字节）；未持久化时发射默认档 */
    val quota: Flow<DiskCacheQuota>

    suspend fun setQuota(quota: DiskCacheQuota)
}

/**
 * Coil 磁盘缓存运行时操作端口（D-04 收口为单一磁盘缓存池 `image_cache_nas`）。
 * 统计与清空属磁盘 IO，调用方统一在 IO 调度器执行。
 */
interface CoilCacheManager {

    /** 清空缩略图磁盘缓存（耗时 IO，调用方须在 IO 线程调用） */
    fun clear()

    /** 当前已用字节数（DiskCache.size；磁盘扫描属 IO，调用方自挪线程） */
    fun sizeBytes(): Long

    /**
     * 当前缓存条目数 = 已缓存图片张数（每张缓存图对应一个 `.1` 数据文件）。
     * 谓词单源见 di 包 [media.qimeng.app.core.data.di.isDiskCacheDataFileName]。
     */
    fun fileCount(): Int
}

/**
 * 详情原图临时 LRU 盘缓存档位持久化端口（P5-6 / D-20 第 5 条）：
 * 容量上限变更重启生效；切换为 `OFF`（0MB）时运行时立即停止向原图盘缓存写入新条目。
 */
interface OriginalDiskCachePrefsRepository {

    /** 当前原图盘缓存档位；未持久化时发射默认档 `512MB`。 */
    val quota: Flow<OriginalDiskCacheQuota>

    suspend fun setQuota(quota: OriginalDiskCacheQuota)
}

/**
 * 详情原图临时 LRU 盘缓存管理端口（独立物理目录 `image_cache_original_nas`，
 * 与缩略图盘缓存 `image_cache_nas` 隔离互不驱逐）。统计与清空属磁盘 IO，须在 IO 线程调用。
 */
interface OriginalCoilCacheManager {

    /** 清空原图临时磁盘缓存（耗时 IO，须在 IO 线程调用）。 */
    fun clear()

    /** 当前实际占用字节数（关闭档下仍可能存在未清理残留，同样统计）。 */
    fun sizeBytes(): Long

    /** 当前已缓存原图数据文件数（`.1` 数据文件口径）。 */
    fun fileCount(): Int
}

/** 缩略图覆盖进度端口（GET /thumbnails/progress 单值端口） */
interface ThumbnailProgressRepository {

    /** 读取失败（网络/服务端旧版本无此端点）返回 null，UI 显「—」降级 */
    suspend fun progress(): ThumbnailCacheProgress?
}
