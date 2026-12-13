package media.qimeng.app.core.data.repository

import java.util.LinkedHashMap
import javax.inject.Inject
import javax.inject.Singleton
import media.qimeng.app.core.data.events.FreshnessSnapshot
import media.qimeng.app.core.model.AssetDetail
import media.qimeng.app.core.model.MediaAsset
import media.qimeng.app.core.model.MediaKind
import media.qimeng.app.core.model.PreviewMediaHint

/**
 * 详情首帧预览线索与邻位详情短时内存缓存（P5-6）：
 * 1. `thumbHints`（512 条 LRU）：由列表/历史/推荐仓储顺手登记 `thumbUrl` 与 `mediaType`，
 *    进入详情页加载 `GET /assets/{id}` 期间即可零网络流量取用已缓存的 1024px 缩略图垫底；
 * 2. `detailSnapshots`（32 条 LRU，60s 短 TTL）：滑切邻位资产时复用刚刚预载过的邻位 `AssetDetail`
 *    （`origUrl`/`sizeBytes`/`width`/`height`），减少快速连续翻图时的重复详情 RTT 排队。
 *
 * 隔离与失效纪律：
 * - 全部条目绑定 `serverBaseUrl`，切服后自动失效，绝不跨端串图；
 * - 详情快照另绑定 [FreshnessSnapshot] 与 60s TTL，且任何写操作（点赞/收藏/标签/整理/删除）
 *   立即精准失效该条目；当前页主详情 `loadDetail()` 仍始终向服务端请求权威最新状态。
 */
@Singleton
class MediaDetailFastCache internal constructor(
    private val nowMs: () -> Long,
) {
    @Inject
    constructor() : this(System::currentTimeMillis)

    private data class ThumbHintEntry(
        val serverBaseUrl: String,
        val thumbUrl: String,
        val mediaType: MediaKind,
    )

    private data class DetailSnapshotEntry(
        val serverBaseUrl: String,
        val detail: AssetDetail,
        val cachedAtMs: Long,
        val freshness: FreshnessSnapshot,
    )

    private val lock = Any()

    private val thumbHints = object : LinkedHashMap<String, ThumbHintEntry>(16, 0.75f, true) {
        override fun removeEldestEntry(eldest: MutableMap.MutableEntry<String, ThumbHintEntry>): Boolean =
            size > MAX_THUMB_HINT_ENTRIES
    }

    private val detailSnapshots = object : LinkedHashMap<String, DetailSnapshotEntry>(16, 0.75f, true) {
        override fun removeEldestEntry(eldest: MutableMap.MutableEntry<String, DetailSnapshotEntry>): Boolean =
            size > MAX_DETAIL_SNAPSHOT_ENTRIES
    }

    /** 列表接口返回时批量记录缩略图预览线索（仅记录非空 thumbUrl）。 */
    fun recordThumbHints(serverBaseUrl: String, items: List<MediaAsset>) {
        if (items.isEmpty()) return
        synchronized(lock) {
            items.forEach { item ->
                val thumb = item.thumbUrl?.takeIf { it.isNotBlank() } ?: return@forEach
                thumbHints[item.id] = ThumbHintEntry(
                    serverBaseUrl = serverBaseUrl,
                    thumbUrl = thumb,
                    mediaType = item.mediaType,
                )
            }
        }
    }

    /** 记录近期详情快照（用于邻位预载去重与首帧垫底线索）。 */
    fun putDetail(serverBaseUrl: String, detail: AssetDetail, freshness: FreshnessSnapshot) {
        synchronized(lock) {
            detailSnapshots[detail.id] = DetailSnapshotEntry(
                serverBaseUrl = serverBaseUrl,
                detail = detail,
                cachedAtMs = nowMs(),
                freshness = freshness,
            )
            val thumb = detail.thumbUrl?.takeIf { it.isNotBlank() }
            if (thumb != null) {
                thumbHints[detail.id] = ThumbHintEntry(
                    serverBaseUrl = serverBaseUrl,
                    thumbUrl = thumb,
                    mediaType = detail.mediaType,
                )
            }
        }
    }

    /** 读取未过期的详情快照；跨服、过期或 SSE 新鲜度变化即视为失效并移除。 */
    fun getFreshDetail(
        serverBaseUrl: String,
        assetId: String,
        currentFreshness: FreshnessSnapshot,
    ): AssetDetail? = synchronized(lock) {
        getFreshDetailLocked(serverBaseUrl, assetId, currentFreshness)
    }

    /** 读取首帧预览线索（优先近期有效详情快照，回退列表登记的缩略图线索）。 */
    fun getPreviewHint(
        serverBaseUrl: String,
        assetId: String,
        currentFreshness: FreshnessSnapshot,
    ): PreviewMediaHint? = synchronized(lock) {
        val snapshot = getFreshDetailLocked(serverBaseUrl, assetId, currentFreshness)
        if (snapshot != null) {
            return PreviewMediaHint(
                thumbUrl = snapshot.thumbUrl ?: snapshot.thumbUrlMd,
                origUrl = snapshot.origUrl,
                mediaType = snapshot.mediaType,
            )
        }
        val hint = thumbHints[assetId] ?: return null
        if (hint.serverBaseUrl != serverBaseUrl) return null
        PreviewMediaHint(
            thumbUrl = hint.thumbUrl,
            origUrl = null,
            mediaType = hint.mediaType,
        )
    }

    /** 写操作（收藏/点赞/标签/移动/删除）后立即失效单条详情快照。 */
    fun invalidateDetail(assetId: String) {
        synchronized(lock) {
            detailSnapshots.remove(assetId)
        }
    }

    /** 仅原地更新已缓存详情快照的播放进度，保留元数据与既定 TTL（避免每次进度上报触发二次 GET）。 */
    fun updateLastPosition(assetId: String, positionSeconds: Double) {
        synchronized(lock) {
            val entry = detailSnapshots[assetId] ?: return
            detailSnapshots[assetId] = entry.copy(
                detail = entry.detail.copy(lastPositionSeconds = positionSeconds),
            )
        }
    }

    private fun getFreshDetailLocked(
        serverBaseUrl: String,
        assetId: String,
        currentFreshness: FreshnessSnapshot,
    ): AssetDetail? {
        val entry = detailSnapshots[assetId] ?: return null
        val expired = (nowMs() - entry.cachedAtMs) > DETAIL_SNAPSHOT_TTL_MS
        if (expired || entry.serverBaseUrl != serverBaseUrl || entry.freshness != currentFreshness) {
            detailSnapshots.remove(assetId)
            return null
        }
        return entry.detail
    }

    companion object {
        /** 缩略图线索 LRU 上限：覆盖多页列表与详情滑动活跃集 */
        private const val MAX_THUMB_HINT_ENTRIES = 512

        /** 邻位详情快照 LRU 上限：覆盖前 1 后 2 多步连滑窗口 */
        private const val MAX_DETAIL_SNAPSHOT_ENTRIES = 32

        /** 详情快照短时 TTL（毫秒）：60s，远短于服务端 6h 签名窗口且保证短期元数据新鲜 */
        internal const val DETAIL_SNAPSHOT_TTL_MS = 60_000L
    }
}
