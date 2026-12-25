package media.qimeng.app.core.model

/**
 * GET /stats/overview 响应（C2 拍板：总文件数/总占用空间静态不随时段联动）。
 * 字段与 openapi StatsOverview schema 一一对应（协议侧改动须同步此处）。
 * N3 协议批新增：sourceNormalCount/sourceCosCount（来源库存构成）、
 * avgViewsPerFile（窗口内平均浏览次数，分母 0 → null——「—」占位语义）。
 * 2026-09-14 协议批新增：分类型/分来源大小两组求和（DOMAIN_RULES §5：
 * image 不含动图、per_type 三键与 per_source 两键各自之和 = totalSizeBytes）。
 */
data class StatsOverviewValues(
    val totalFiles: Int,
    val imageCount: Int,
    val videoCount: Int,
    val totalSizeBytes: Long,
    val todayViews: Int,
    val totalViews: Long,
    val stillImageCount: Int = 0,
    val animatedImageCount: Int = 0,
    val viewedFilesCount: Int = 0,
    val viewedAuthorsCount: Int = 0,
    val viewedTagsCount: Int = 0,
    val windowTotals: StatsTotals = StatsTotals(),
    val mediaTypeWindowTotals: Map<String, StatsTotals> = emptyMap(),
    val sourceWindowTotals: Map<String, StatsTotals> = emptyMap(),
    /** 常规来源库存（不关联 COS 作者的现存资产数；协议批 #31b） */
    val sourceNormalCount: Int = 0,
    /** COS 来源库存（关联 COS 作者的现存资产数） */
    val sourceCosCount: Int = 0,
    /** 平均浏览次数 = 窗口 open 事件总数 ÷ 窗口内至少一次 open 的不同现存文件数；分母 0 → null */
    val avgViewsPerFile: Double? = null,
    /** 图片资产大小求和（字节；不含动图——物理占用口径，与 imageCount 计数不同） */
    val imageSizeBytes: Long = 0,
    /** 视频资产大小求和（字节） */
    val videoSizeBytes: Long = 0,
    /** 动图资产大小求和（字节） */
    val animatedImageSizeBytes: Long = 0,
    /** 常规来源（不关联 COS 作者）资产大小求和（字节；谓词同 sourceNormalCount） */
    val normalSizeBytes: Long = 0,
    /** COS 来源（关联 COS 作者）资产大小求和（字节；谓词同 sourceCosCount） */
    val cosSizeBytes: Long = 0,
    /** 库健康与整理度（旧服务端未返回时为 null） */
    val libraryHealth: StatsLibraryHealthValues? = null,
    /** 收藏与点赞互动汇总（旧服务端未返回时为 null） */
    val engagement: StatsEngagementValues? = null,
    /** 选定时间窗口新入库增量（旧服务端未返回时为 null） */
    val libraryGrowth: StatsLibraryGrowthValues? = null,
)

/**
 * 当前现存媒体库健康度与整理覆盖率（静态库存口径，不随时间窗口变化；
 * everViewedFilesCount + neverViewedFilesCount = totalFiles）。
 */
data class StatsLibraryHealthValues(
    val everViewedFilesCount: Int = 0,
    val neverViewedFilesCount: Int = 0,
    val authoredFilesCount: Int = 0,
    val taggedFilesCount: Int = 0,
    val unorganizedFilesCount: Int = 0,
)

/** 现存资产收藏与点赞互动汇总（兼含当前全量与选定时间窗口增量；all 窗口增量等于全量）。 */
data class StatsEngagementValues(
    val favoriteFilesCount: Int = 0,
    val windowFavoritesCount: Int = 0,
    val totalLikesCount: Long = 0L,
    val likedFilesCount: Int = 0,
    val windowLikesCount: Int = 0,
)

/** 选定时间窗口内新入库现存资产增量（all 窗口等于总文件数与总容量）。 */
data class StatsLibraryGrowthValues(
    val windowAddedFilesCount: Int = 0,
    val windowAddedSizeBytes: Long = 0L,
)

/**
 * GET /stats/trends 单桶（openapi TrendBucket 映射；label 服务端已按 DOMAIN_RULES §5
 * 口径生成——周 MM/dd / 月 MM月·yy/MM / 季 yy/Qn，运行时核验与规格逐字一致，客户端零重排）。
 */
data class TrendPoint(
    val label: String,
    val viewCount: Int,
    val playCount: Int,
    val seconds: Int,
    val start: String = "",
    val end: String = "",
    val mediaTypes: Map<String, StatsTotals> = emptyMap(),
    val sources: Map<String, StatsTotals> = emptyMap(),
)

/**
 * GET /stats/most-viewed 单条（N3 协议批 #31c；N4 消费批接线）。
 * metric=views 时 value=窗口内 open 次数；metric=seconds 时 value=窗口内 dwell 秒数累计。
 */
data class MostViewedEntry(
    val assetId: String,
    val fileName: String,
    /** MediaType 协议值（image/video/animated_image） */
    val mediaType: String,
    /** 签名缩略图相对路径（与 AssetSummary.thumbUrl 同一签名机制；缺省 null） */
    val thumbUrl: String?,
    /** 排行值（次数或秒数，随 metric 而定） */
    val value: Int,
)

/** GET /stats/top-authors 单条（窗口内该作者关联资产 open 次数倒序） */
data class TopAuthorEntry(
    val authorId: String,
    val displayName: String,
    val views: Int,
)

/** GET /stats/top-tags 单条（按 tagId 聚合，跨 scope 同名标签独立计数） */
data class TopTagEntry(
    val tagId: String,
    val tag: String,
    val scope: TagScope = TagScope.VIDEO,
    val views: Int,
)

/** 缩略图覆盖进度（GET /thumbnails/progress；缓存进度页数据源，2026-09-15 批） */
data class ThumbnailCacheProgress(
    val totalAssets: Int,
    val thumbsOnDisk: Int,
) {
    /**
     * 0~1 覆盖率（分母为 0 视为已满，避免除零）。2026-09-19 批S4 勘误：分子是缓存目录
     * 落盘**文件数**（多档并存按文件计 + 已删资产遗留孤儿，真库实测可 > 资产数），
     * 原实现不钳制会让进度比例越界（>1）；钳到 1f = 覆盖语义下的「已满」降级。
     */
    val fraction: Float
        get() = if (totalAssets <= 0) 1f else (thumbsOnDisk.toFloat() / totalAssets).coerceIn(0f, 1f)
}

/**
 * GET /rankings 单条（2026-09-18 内容榜批；映射自 AssetSummary）。
 * /rankings 按热度（view+play+like 累计）降序返回，但协议不直出热度值——展示角标取
 * [viewCount]（累计浏览次数）；标题口径与列表卡一致：cosWork 优先、回退 fileName
 * （SdkMappers.toMediaAsset 同款）。2026-10-03 自 core:data repository 下沉本包
 * （纯数据无 IO 依赖，特征与其余 stats 域模型同栖；类内容零变化）。
 */
data class RankingEntry(
    val assetId: String,
    /** 展示标题（AssetSummary.cosWork ?: fileName，客户端卡片标题统一口径） */
    val title: String,
    /** 累计浏览次数（kind='open' 事件计数；「N 次」角标数据源） */
    val viewCount: Int,
)

/** 同一服务端口径的窗口/分桶统计；客户端仅取字段用于展示。 */
data class StatsTotals(val viewCount: Int = 0, val playCount: Int = 0, val seconds: Int = 0)

const val STATS_PROTOCOL_UPDATE_MESSAGE = "服务端统计协议较旧，请同步更新服务端"
const val STATS_LOAD_FAILED_MESSAGE = "统计加载失败，请检查连接后重试"
