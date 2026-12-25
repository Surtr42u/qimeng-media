package media.qimeng.app.core.data.repository

import android.util.Log
import androidx.datastore.core.DataStore
import androidx.datastore.preferences.core.Preferences
import androidx.datastore.preferences.core.edit
import androidx.datastore.preferences.core.intPreferencesKey
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.flow.Flow
import kotlinx.coroutines.flow.map
import kotlinx.coroutines.withContext
import media.qimeng.app.core.model.DiskCacheQuota
import media.qimeng.app.core.model.OriginalDiskCacheQuota
import media.qimeng.app.core.model.MediaTypeKeys
import media.qimeng.app.core.model.SourceKeys
import media.qimeng.app.core.model.ThumbnailCacheProgress
import media.qimeng.app.core.model.MostViewedEntry
import media.qimeng.app.core.model.RankingEntry
import media.qimeng.app.core.model.RecommendMode
import media.qimeng.app.core.model.StatsEngagementValues
import media.qimeng.app.core.model.StatsLibraryGrowthValues
import media.qimeng.app.core.model.StatsLibraryHealthValues
import media.qimeng.app.core.model.StatsOverviewValues
import media.qimeng.app.core.model.StatsTotals
import media.qimeng.app.core.model.STATS_PROTOCOL_UPDATE_MESSAGE
import media.qimeng.app.core.model.TopAuthorEntry
import media.qimeng.app.core.model.TopTagEntry
import media.qimeng.app.core.model.TrendPoint
import media.qimeng.sdk.apis.DefaultApi
import media.qimeng.sdk.models.RecommendPrefs
import javax.inject.Inject
import javax.inject.Singleton

private val mediaKeys = listOf(MediaTypeKeys.IMAGE, MediaTypeKeys.VIDEO, MediaTypeKeys.ANIMATED_IMAGE)
private val sourceKeys = listOf(SourceKeys.NORMAL, SourceKeys.COS)
private fun media.qimeng.sdk.models.StatsTotals.statsTotals() = StatsTotals(viewCount, playCount, seconds)
private fun statsTotalsMap(values: Map<String, media.qimeng.sdk.models.StatsTotals>?, keys: List<String>): Map<String, StatsTotals> {
    require(values != null && values.keys.containsAll(keys)) { STATS_PROTOCOL_UPDATE_MESSAGE }
    return values.mapValues { it.value.statsTotals() }
}

/**
 * 统计/偏好/系统信息三端口的生成 SDK 实现（M4-6）。
 * 出网请求打 logcat 的约定与 [SdkMediaRepository] 一致（验收证据协议 = 文本证据）。
 */
@Singleton
class SdkStatsRepository @Inject constructor(
    private val apiFactory: BusinessApiFactory,
) : StatsRepository {

    override suspend fun overview(): StatsOverviewValues = overview("all")

    override suspend fun overview(range: String): StatsOverviewValues {
        // N4 I3b：range 供 avgViewsPerFile 窗口（协议缺省=all；此处显式传不靠缺省）
        Log.d(SdkMediaRepository.LOG_TAG, "GET /stats/overview range=$range")
        val api = withContext(Dispatchers.IO) { apiFactory.create() }
        val sdkRange = when (range) {
            "7d" -> media.qimeng.sdk.apis.DefaultApi.RangeApiV1StatsOverviewGet._7d
            "day" -> media.qimeng.sdk.apis.DefaultApi.RangeApiV1StatsOverviewGet.day
            "90d" -> media.qimeng.sdk.apis.DefaultApi.RangeApiV1StatsOverviewGet._90d
            "all" -> media.qimeng.sdk.apis.DefaultApi.RangeApiV1StatsOverviewGet.all
            else -> media.qimeng.sdk.apis.DefaultApi.RangeApiV1StatsOverviewGet.month
        }
        val overview = withContext(Dispatchers.IO) { api.apiV1StatsOverviewGet(range = sdkRange) }
        return StatsOverviewValues(
            stillImageCount = requireNotNull(overview.stillImageCount) { STATS_PROTOCOL_UPDATE_MESSAGE },
            animatedImageCount = requireNotNull(overview.animatedImageCount) { STATS_PROTOCOL_UPDATE_MESSAGE },
            viewedFilesCount = requireNotNull(overview.viewedFilesCount) { STATS_PROTOCOL_UPDATE_MESSAGE },
            viewedAuthorsCount = requireNotNull(overview.viewedAuthorsCount) { STATS_PROTOCOL_UPDATE_MESSAGE },
            viewedTagsCount = requireNotNull(overview.viewedTagsCount) { STATS_PROTOCOL_UPDATE_MESSAGE },
            windowTotals = requireNotNull(overview.windowTotals) { STATS_PROTOCOL_UPDATE_MESSAGE }.statsTotals(),
            mediaTypeWindowTotals = statsTotalsMap(overview.mediaTypeWindowTotals, mediaKeys),
            sourceWindowTotals = statsTotalsMap(overview.sourceWindowTotals, sourceKeys),
            totalFiles = overview.totalFiles ?: 0,
            imageCount = overview.imageCount ?: 0,
            videoCount = overview.videoCount ?: 0,
            totalSizeBytes = overview.totalSizeBytes ?: 0L,
            todayViews = overview.todayViews ?: 0,
            totalViews = overview.totalViews ?: 0L,
            sourceNormalCount = overview.sourceNormalCount ?: 0,
            sourceCosCount = overview.sourceCosCount ?: 0,
            avgViewsPerFile = overview.avgViewsPerFile,
            // 分类型/分来源大小（2026-09-14 协议批；服务端恒填充，null 仅旧服务端兼容）
            imageSizeBytes = overview.perTypeSizeBytes?.image ?: 0L,
            videoSizeBytes = overview.perTypeSizeBytes?.video ?: 0L,
            animatedImageSizeBytes = overview.perTypeSizeBytes?.animatedImage ?: 0L,
            normalSizeBytes = overview.perSourceSizeBytes?.normal ?: 0L,
            cosSizeBytes = overview.perSourceSizeBytes?.cos ?: 0L,
            libraryHealth = overview.libraryHealth?.let {
                StatsLibraryHealthValues(
                    everViewedFilesCount = it.everViewedFilesCount,
                    neverViewedFilesCount = it.neverViewedFilesCount,
                    authoredFilesCount = it.authoredFilesCount,
                    taggedFilesCount = it.taggedFilesCount,
                    unorganizedFilesCount = it.unorganizedFilesCount,
                )
            },
            engagement = overview.engagement?.let {
                StatsEngagementValues(
                    favoriteFilesCount = it.favoriteFilesCount,
                    windowFavoritesCount = it.windowFavoritesCount,
                    totalLikesCount = it.totalLikesCount,
                    likedFilesCount = it.likedFilesCount,
                    windowLikesCount = it.windowLikesCount,
                )
            },
            libraryGrowth = overview.libraryGrowth?.let {
                StatsLibraryGrowthValues(
                    windowAddedFilesCount = it.windowAddedFilesCount,
                    windowAddedSizeBytes = it.windowAddedSizeBytes,
                )
            },
        )
    }

    override suspend fun trends(range: String): List<TrendPoint> = trends(range, null)

    override suspend fun trends(range: String, mediaType: String?): List<TrendPoint> =
        trends(range, mediaType, null)

    override suspend fun trends(range: String, mediaType: String?, source: String?): List<TrendPoint> {
        // range 只认 StatsRangeOption.apiRange 的产出（7d/day/all）；mediaType 只认协议三值
        // （image/video/animated_image），null=不过滤；source 只认 normal|cos（N3 #31b），null=不过滤；
        // 此处打日志即验收证据
        Log.d(SdkMediaRepository.LOG_TAG, "GET /stats/trends range=$range mediaType=$mediaType source=$source")
        val api = withContext(Dispatchers.IO) { apiFactory.create() }
        val sdkRange = when (range) {
            "7d" -> media.qimeng.sdk.apis.DefaultApi.RangeApiV1StatsTrendsGet._7d
            "day" -> media.qimeng.sdk.apis.DefaultApi.RangeApiV1StatsTrendsGet.day
            "90d" -> media.qimeng.sdk.apis.DefaultApi.RangeApiV1StatsTrendsGet._90d
            "all" -> media.qimeng.sdk.apis.DefaultApi.RangeApiV1StatsTrendsGet.all
            else -> media.qimeng.sdk.apis.DefaultApi.RangeApiV1StatsTrendsGet.month
        }
        val sdkMediaType = when (mediaType) {
            MediaTypeKeys.IMAGE -> media.qimeng.sdk.models.MediaType.image
            MediaTypeKeys.VIDEO -> media.qimeng.sdk.models.MediaType.video
            MediaTypeKeys.ANIMATED_IMAGE -> media.qimeng.sdk.models.MediaType.animated_image
            else -> null
        }
        val sdkSource = when (source) {
            SourceKeys.NORMAL -> media.qimeng.sdk.apis.DefaultApi.SourceApiV1StatsTrendsGet.normal
            SourceKeys.COS -> media.qimeng.sdk.apis.DefaultApi.SourceApiV1StatsTrendsGet.cos
            else -> null
        }
        val buckets = withContext(Dispatchers.IO) {
            api.apiV1StatsTrendsGet(range = sdkRange, mediaType = sdkMediaType, source = sdkSource)
        }
        return buckets.map { bucket ->
            TrendPoint(
                start = bucket.start?.toString().orEmpty(),
                end = bucket.end?.toString().orEmpty(),
                mediaTypes = statsTotalsMap(bucket.mediaTypes, mediaKeys),
                sources = statsTotalsMap(bucket.sources, sourceKeys),
                label = bucket.label.orEmpty(),
                viewCount = bucket.viewCount ?: 0,
                playCount = bucket.playCount ?: 0,
                seconds = bucket.seconds ?: 0,
            )
        }
    }

    override suspend fun mostViewed(range: String, metric: String, limit: Int): List<MostViewedEntry> {
        Log.d(SdkMediaRepository.LOG_TAG, "GET /stats/most-viewed range=$range metric=$metric limit=$limit")
        val api = withContext(Dispatchers.IO) { apiFactory.create() }
        val sdkRange = when (range) {
            "7d" -> media.qimeng.sdk.apis.DefaultApi.RangeApiV1StatsMostViewedGet._7d
            "day" -> media.qimeng.sdk.apis.DefaultApi.RangeApiV1StatsMostViewedGet.day
            "90d" -> media.qimeng.sdk.apis.DefaultApi.RangeApiV1StatsMostViewedGet._90d
            "all" -> media.qimeng.sdk.apis.DefaultApi.RangeApiV1StatsMostViewedGet.all
            else -> media.qimeng.sdk.apis.DefaultApi.RangeApiV1StatsMostViewedGet.month
        }
        // metric 只认协议两值（views/seconds）；非法值回落 views（协议缺省）
        val sdkMetric = if (metric == "seconds") {
            media.qimeng.sdk.apis.DefaultApi.MetricApiV1StatsMostViewedGet.seconds
        } else {
            media.qimeng.sdk.apis.DefaultApi.MetricApiV1StatsMostViewedGet.views
        }
        val items = withContext(Dispatchers.IO) {
            api.apiV1StatsMostViewedGet(range = sdkRange, metric = sdkMetric, limit = limit)
        }
        return items.map { item ->
            MostViewedEntry(
                assetId = item.assetId.toString(),
                fileName = item.fileName,
                mediaType = item.mediaType?.value.orEmpty(),
                thumbUrl = item.thumbUrl,
                value = item.value ?: 0,
            )
        }
    }

    override suspend fun browsingReview(range: String): media.qimeng.app.core.model.BrowsingReviewValues {
        val api = withContext(Dispatchers.IO) { apiFactory.create() }
        val sdkRange = when (range) {
            "7d" -> media.qimeng.sdk.apis.DefaultApi.RangeApiV1StatsReviewGet._7d
            "day" -> media.qimeng.sdk.apis.DefaultApi.RangeApiV1StatsReviewGet.day
            "90d" -> media.qimeng.sdk.apis.DefaultApi.RangeApiV1StatsReviewGet._90d
            "all" -> media.qimeng.sdk.apis.DefaultApi.RangeApiV1StatsReviewGet.all
            else -> error("Unsupported browsing review range")
        }
        val review = withContext(Dispatchers.IO) { api.apiV1StatsReviewGet(range = sdkRange) }
        return media.qimeng.app.core.model.BrowsingReviewValues(
            range = review.range.value, fromDay = review.fromDay, toDay = review.toDay,
            previousFromDay = review.previousFromDay, previousToDay = review.previousToDay,
            viewCount = review.viewCount, uniqueFiles = review.uniqueFiles, firstViews = review.firstViews,
            repeatViews = review.repeatViews, activeDays = review.activeDays, previousViewCount = review.previousViewCount,
            comparisonAvailable = review.comparisonAvailable,
            interests = review.interests.map { media.qimeng.app.core.model.ReviewInterestValues(
                it.kind.value, it.id, it.name, it.currentViews, it.previousViews, it.currentShare, it.previousShare, it.changePoints,
            ) },
            seconds = review.seconds, imageSeconds = review.imageSeconds, videoSeconds = review.videoSeconds, animatedSeconds = review.animatedSeconds,
            hours = review.hours.map { media.qimeng.app.core.model.ReviewHourValues(it.hour, it.views, it.seconds, it.imageSeconds, it.videoSeconds, it.animatedSeconds) },
        )
    }

    /** 独立混合发现；签名相对地址绑定本次API实例，避免切服后接错来源。 */
    override suspend fun discoveries(seed: Long, limit: Int): List<media.qimeng.app.core.model.DiscoveryEntry> {
        val api = withContext(Dispatchers.IO) { apiFactory.create() }
        val items = withContext(Dispatchers.IO) { api.apiV1DiscoveriesGet(seed = seed, limit = limit) }
        return items.map { item ->
            media.qimeng.app.core.model.DiscoveryEntry(
                assetId = item.asset.id?.toString().orEmpty(),
                title = item.asset.cosWork ?: item.asset.fileName.orEmpty(),
                thumbUrl = item.asset.thumbUrl?.let { SdkMappers.absolutize(it, api.baseUrl) },
                reason = item.reason.value,
            )
        }
    }

    /** 周期排行按窗口热度排序；卡片计数字段仍为累计值。 */
    override suspend fun rankings(period: String, limit: Int): List<RankingEntry> {
        Log.d(SdkMediaRepository.LOG_TAG, "GET /rankings period=$period limit=$limit")
        val api = withContext(Dispatchers.IO) { apiFactory.create() }
        val sdkPeriod = when (period) {
            "day" -> media.qimeng.sdk.apis.DefaultApi.PeriodApiV1RankingsGet.day
            "week" -> media.qimeng.sdk.apis.DefaultApi.PeriodApiV1RankingsGet.week
            "month" -> media.qimeng.sdk.apis.DefaultApi.PeriodApiV1RankingsGet.month
            "quarter" -> media.qimeng.sdk.apis.DefaultApi.PeriodApiV1RankingsGet.quarter
            "year" -> media.qimeng.sdk.apis.DefaultApi.PeriodApiV1RankingsGet.year
            else -> media.qimeng.sdk.apis.DefaultApi.PeriodApiV1RankingsGet.all
        }
        val items = withContext(Dispatchers.IO) {
            api.apiV1RankingsGet(period = sdkPeriod, limit = limit, offset = 0)
        }
        return items.map { item ->
            RankingEntry(
                assetId = item.id?.toString().orEmpty(),
                // 标题口径与列表卡一致：cosWork 优先、回退 fileName（SdkMappers.toMediaAsset 同款）
                title = item.cosWork ?: item.fileName.orEmpty(),
                viewCount = item.viewCount ?: 0,
            )
        }
    }

    override suspend fun topAuthors(range: String, limit: Int): List<TopAuthorEntry> {
        Log.d(SdkMediaRepository.LOG_TAG, "GET /stats/top-authors range=$range limit=$limit")
        val api = withContext(Dispatchers.IO) { apiFactory.create() }
        val sdkRange = when (range) {
            "7d" -> media.qimeng.sdk.apis.DefaultApi.RangeApiV1StatsTopAuthorsGet._7d
            "day" -> media.qimeng.sdk.apis.DefaultApi.RangeApiV1StatsTopAuthorsGet.day
            "90d" -> media.qimeng.sdk.apis.DefaultApi.RangeApiV1StatsTopAuthorsGet._90d
            "all" -> media.qimeng.sdk.apis.DefaultApi.RangeApiV1StatsTopAuthorsGet.all
            else -> media.qimeng.sdk.apis.DefaultApi.RangeApiV1StatsTopAuthorsGet.month
        }
        val items = withContext(Dispatchers.IO) { api.apiV1StatsTopAuthorsGet(range = sdkRange, limit = limit) }
        return items.map { item ->
            TopAuthorEntry(
                authorId = item.authorId,
                displayName = item.displayName,
                views = item.views ?: 0,
            )
        }
    }

    override suspend fun topTags(range: String, limit: Int): List<TopTagEntry> {
        Log.d(SdkMediaRepository.LOG_TAG, "GET /stats/top-tags range=$range limit=$limit")
        val api = withContext(Dispatchers.IO) { apiFactory.create() }
        val sdkRange = when (range) {
            "7d" -> media.qimeng.sdk.apis.DefaultApi.RangeApiV1StatsTopTagsGet._7d
            "day" -> media.qimeng.sdk.apis.DefaultApi.RangeApiV1StatsTopTagsGet.day
            "90d" -> media.qimeng.sdk.apis.DefaultApi.RangeApiV1StatsTopTagsGet._90d
            "all" -> media.qimeng.sdk.apis.DefaultApi.RangeApiV1StatsTopTagsGet.all
            else -> media.qimeng.sdk.apis.DefaultApi.RangeApiV1StatsTopTagsGet.month
        }
        val items = withContext(Dispatchers.IO) { api.apiV1StatsTopTagsGet(range = sdkRange, limit = limit) }
        return items.map { item ->
            TopTagEntry(
                tagId = item.tagId,
                tag = item.tag,
                scope = item.scope.toDomain(),
                views = item.views,
            )
        }
    }
}

/**
 * [RecommendPrefsRepository] v2 实现（ADR-0060）：
 * PUT 请求显式将 9 个已弃用数值字段置 null，确保 Moshi 序列化仅发送 `{"mode":"..."}`。
 */
@Singleton
class SdkRecommendPrefsRepository @Inject constructor(
    private val apiFactory: BusinessApiFactory,
) : RecommendPrefsRepository {

    override suspend fun prefs(): RecommendMode {
        Log.d(SdkMediaRepository.LOG_TAG, "GET /recommendations/prefs")
        val api = withContext(Dispatchers.IO) { apiFactory.create() }
        val prefs = withContext(Dispatchers.IO) { api.apiV1RecommendationsPrefsGet() }
        return prefs.mode.toDomain()
    }

    @Suppress("DEPRECATION")
    override suspend fun putPrefs(mode: RecommendMode) {
        Log.d(SdkMediaRepository.LOG_TAG, "PUT /recommendations/prefs mode=${mode.apiValue}")
        val api = withContext(Dispatchers.IO) { apiFactory.create() }
        withContext(Dispatchers.IO) {
            api.apiV1RecommendationsPrefsPut(
                recommendPrefs = RecommendPrefs(
                    mode = mode.toSdk(),
                    tagRelevance = null,
                    tagCollection = null,
                    engagement = null,
                    recency = null,
                    likeScore = null,
                    discovery = null,
                    freshness = null,
                    browseDepth = null,
                    maxRandom = null,
                ),
            )
        }
    }
}

/** [SystemInfoRepository] SDK 实现（C6：version 字段单值端口） */
@Singleton
class SdkSystemInfoRepository @Inject constructor(
    private val apiFactory: BusinessApiFactory,
) : SystemInfoRepository {

    override suspend fun serverVersion(): String? {
        Log.d(SdkMediaRepository.LOG_TAG, "GET /system/status")
        val api = withContext(Dispatchers.IO) { apiFactory.create() }
        val status = withContext(Dispatchers.IO) { api.apiV1SystemStatusGet() }
        return status.version
    }
}

/** [DiskCachePrefsRepository] DataStore 实现（与搜索历史同一个 client_prefs 文件，不同键） */
@Singleton
class DataStoreDiskCachePrefsRepository @Inject constructor(
    @media.qimeng.app.core.data.di.ClientPrefsDataStore private val dataStore: DataStore<Preferences>,
) : DiskCachePrefsRepository {

    override val quota: Flow<DiskCacheQuota> = dataStore.data.map { prefs ->
        DiskCacheQuota.fromMb(prefs[KEY_QUOTA_MB] ?: DEFAULT_MB_UNSET)
    }

    override suspend fun setQuota(quota: DiskCacheQuota) {
        dataStore.edit { prefs ->
            prefs[KEY_QUOTA_MB] = (quota.bytes / DiskCacheQuota.BYTES_PER_MB).toInt()
        }
    }

    private companion object {
        /** 未持久化标记值（null 走 fromMb 的默认回落，这里显式用 -1 与任何合法 MB 值区分） */
        const val DEFAULT_MB_UNSET = -1

        val KEY_QUOTA_MB = intPreferencesKey("disk_cache_quota_mb")
    }
}

/** [OriginalDiskCachePrefsRepository] DataStore 实现（与缩略图档位同存 client_prefs，独立键值） */
@Singleton
class DataStoreOriginalDiskCachePrefsRepository @Inject constructor(
    @media.qimeng.app.core.data.di.ClientPrefsDataStore private val dataStore: DataStore<Preferences>,
) : OriginalDiskCachePrefsRepository {

    override val quota: Flow<OriginalDiskCacheQuota> = dataStore.data.map { prefs ->
        OriginalDiskCacheQuota.fromMb(prefs[KEY_ORIGINAL_QUOTA_MB] ?: DEFAULT_MB_UNSET)
    }

    override suspend fun setQuota(quota: OriginalDiskCacheQuota) {
        dataStore.edit { prefs ->
            prefs[KEY_ORIGINAL_QUOTA_MB] = (quota.bytes / OriginalDiskCacheQuota.BYTES_PER_MB).toInt()
        }
    }

    private companion object {
        /** 未持久化标记值：与合法 0（关闭）严格区分，未设置回落 DEFAULT(512MB) */
        const val DEFAULT_MB_UNSET = -1

        val KEY_ORIGINAL_QUOTA_MB = intPreferencesKey("original_disk_cache_quota_mb")
    }
}

/** [ThumbnailProgressRepository] SDK 实现（进度页轮询；失败降级 null 由 UI 显「—」） */
@Singleton
class SdkThumbnailProgressRepository @Inject constructor(
    private val apiFactory: BusinessApiFactory,
) : ThumbnailProgressRepository {

    override suspend fun progress(): ThumbnailCacheProgress? {
        Log.d(SdkMediaRepository.LOG_TAG, "GET /thumbnails/progress")
        return runCatching {
            val api = withContext(Dispatchers.IO) { apiFactory.create() }
            val p = withContext(Dispatchers.IO) { api.apiV1ThumbnailsProgressGet() }
            ThumbnailCacheProgress(totalAssets = p.totalAssets, thumbsOnDisk = p.thumbsOnDisk)
        }.getOrNull()
    }
}
