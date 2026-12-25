package media.qimeng.app.core.data.repository

import android.util.Log
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.withContext
import media.qimeng.app.core.data.events.DataFreshnessSignal
import media.qimeng.app.core.data.events.EventSyncScheduler
import media.qimeng.app.core.data.events.ViewEventQueue
import media.qimeng.app.core.model.AssetDetail
import media.qimeng.app.core.model.LikeToggleResult
import media.qimeng.app.core.model.PreviewMediaHint
import media.qimeng.app.core.model.TagChip
import media.qimeng.app.core.model.TagDeleteChildPolicy
import media.qimeng.app.core.model.TagScope
import media.qimeng.app.core.model.ViewEventKind
import media.qimeng.sdk.apis.DefaultApi
import media.qimeng.sdk.infrastructure.ClientException
import media.qimeng.sdk.models.ApiV1AssetsAssetIdFavoritePutRequest
import media.qimeng.sdk.models.ApiV1AssetsAssetIdTagsPutRequest
import media.qimeng.sdk.models.CreateTagRequest
import media.qimeng.sdk.models.MoveRequest
import media.qimeng.sdk.models.UpdateTagRequest
import java.util.UUID
import javax.inject.Inject
import javax.inject.Singleton

/**
 * [DetailRepository] 的生成 SDK 实现（照 SdkMediaRepository 范式）：
 * BusinessApiFactory 按当前地址构造、全部调用挪 IO 线程（SDK 同步 execute）、
 * 每个出网请求打一行 logcat（验收证据协议 = 文本证据，HANDOVER_APP §4.7）。
 */
@Singleton
class SdkDetailRepository @Inject constructor(
    private val apiFactory: BusinessApiFactory,
    private val viewEventQueue: ViewEventQueue,
    private val syncScheduler: EventSyncScheduler,
    private val fastCache: MediaDetailFastCache,
    private val freshnessSignal: DataFreshnessSignal,
) : DetailRepository {

    override suspend fun assetDetail(assetId: String): AssetDetail {
        val api = apiFactory.create()
        logRequest("GET /assets/$assetId", "detail")
        val detail = withContext(Dispatchers.IO) {
            // 协议路径参数为 UUID；列表 DTO 给出的 id 字符串在此回解析（非法 id 走调用方 catch 兜底）
            api.apiV1AssetsAssetIdGet(UUID.fromString(assetId))
        }
        val baseUrl = apiFactory.currentBaseUrl()
        val mapped = SdkDetailMappers.toAssetDetail(detail, baseUrl)
        fastCache.putDetail(baseUrl, mapped, freshnessSignal.snapshot())
        return mapped
    }

    override fun cachedDetailSnapshot(assetId: String): AssetDetail? {
        val baseUrl = runCatching { apiFactory.currentBaseUrl() }.getOrNull() ?: return null
        return fastCache.getFreshDetail(baseUrl, assetId, freshnessSignal.snapshot())
    }

    override fun previewThumbHint(assetId: String): PreviewMediaHint? {
        val baseUrl = runCatching { apiFactory.currentBaseUrl() }.getOrNull() ?: return null
        return fastCache.getPreviewHint(baseUrl, assetId, freshnessSignal.snapshot())
    }

    override suspend fun toggleLike(assetId: String): LikeToggleResult {
        val api = apiFactory.create()
        logRequest("PUT /assets/$assetId/like", "toggle")
        val state = withContext(Dispatchers.IO) {
            api.apiV1AssetsAssetIdLikePut(UUID.fromString(assetId))
        }
        fastCache.invalidateDetail(assetId)
        return SdkDetailMappers.toLikeToggleResult(state)
    }

    override suspend fun setFavorite(assetId: String, favorite: Boolean) {
        val api = apiFactory.create()
        logRequest("PUT /assets/$assetId/favorite", "favorite=$favorite")
        withContext(Dispatchers.IO) {
            api.apiV1AssetsAssetIdFavoritePut(
                assetId = UUID.fromString(assetId),
                apiV1AssetsAssetIdFavoritePutRequest = ApiV1AssetsAssetIdFavoritePutRequest(favorite = favorite),
            )
        }
        fastCache.invalidateDetail(assetId)
    }

    override suspend fun allTags(): List<TagChip> {
        val api = apiFactory.create()
        logRequest("GET /tags", "pool")
        val tags = withContext(Dispatchers.IO) {
            api.apiV1TagsGet()
        }
        return tags.map(SdkDetailMappers::toTagChip)
    }

    override suspend fun tagsByScope(scope: TagScope, includeHidden: Boolean): List<TagChip> {
        val api = apiFactory.create()
        logRequest("GET /tags", "scope=${scope.apiValue} includeHidden=$includeHidden")
        val tags = withContext(Dispatchers.IO) {
            api.apiV1TagsGet(scope = scope.toSdk(), includeHidden = includeHidden)
        }
        return tags.map(SdkDetailMappers::toTagChip)
    }

    override suspend fun createTag(name: String): TagChip =
        createScopedTag(name = name, scope = TagScope.VIDEO, parentId = null, hidden = false)

    override suspend fun createScopedTag(
        name: String,
        scope: TagScope,
        parentId: String?,
        hidden: Boolean,
    ): TagChip {
        val api = apiFactory.create()
        logRequest("POST /tags", "name=$name scope=${scope.apiValue} parentId=$parentId hidden=$hidden")
        val tag = try {
            withContext(Dispatchers.IO) {
                api.apiV1TagsPost(
                    CreateTagRequest(
                        name = name,
                        scope = scope.toSdk(),
                        parentId = parentId,
                        hidden = hidden,
                    ),
                )
            }
        } catch (e: ClientException) {
            if (TagErrorParser.isTagExistsConflict(e)) throw TagNameConflictException(name)
            throw e
        }
        return SdkDetailMappers.toTagChip(tag)
    }

    override suspend fun updateTag(
        tagId: String,
        name: String?,
        parentId: String?,
        clearParent: Boolean,
        hidden: Boolean?,
    ): TagChip {
        val api = apiFactory.create()
        logRequest("PATCH /tags/$tagId", "clearParent=$clearParent hidden=$hidden")
        val tag = try {
            withContext(Dispatchers.IO) {
                api.apiV1TagsTagIdPatch(
                    tagId = tagId,
                    updateTagRequest = UpdateTagRequest(
                        name = name,
                        parentId = if (clearParent) null else parentId,
                        clearParent = if (clearParent) true else null,
                        hidden = hidden,
                    ),
                )
            }
        } catch (e: ClientException) {
            if (name != null && TagErrorParser.isTagExistsConflict(e)) throw TagNameConflictException(name)
            throw e
        }
        return SdkDetailMappers.toTagChip(tag)
    }

    override suspend fun deleteTag(tagId: String, childPolicy: TagDeleteChildPolicy?) {
        val api = apiFactory.create()
        logRequest("DELETE /tags/$tagId", "childPolicy=${childPolicy?.apiValue ?: "none"}")
        try {
            withContext(Dispatchers.IO) {
                api.apiV1TagsTagIdDelete(tagId = tagId, childPolicy = childPolicy?.toSdk())
            }
        } catch (e: ClientException) {
            TagErrorParser.parseHasChildren(tagId, e)?.let { throw it }
            throw e
        }
    }

    override suspend fun replaceAssetTags(assetId: String, tagIds: List<String>) {
        val api = apiFactory.create()
        logRequest("PUT /assets/$assetId/tags", "tagIds=${tagIds.size}")
        withContext(Dispatchers.IO) {
            api.apiV1AssetsAssetIdTagsPut(
                assetId = UUID.fromString(assetId),
                apiV1AssetsAssetIdTagsPutRequest = ApiV1AssetsAssetIdTagsPutRequest(tagIds = tagIds),
            )
        }
        fastCache.invalidateDetail(assetId)
    }

    override suspend fun unbindTag(assetId: String, tagName: String) {
        // N3 #32 逐条删端点（{tag}=URL 编码后的标签名，SDK 自动转义）；幂等 204/404 语义见接口注释
        val api = apiFactory.create()
        logRequest("DELETE /assets/$assetId/tags/$tagName", "unbind")
        withContext(Dispatchers.IO) {
            api.apiV1AssetsAssetIdTagsTagDelete(
                assetId = UUID.fromString(assetId),
                tag = tagName,
            )
        }
        fastCache.invalidateDetail(assetId)
    }

    override suspend fun reportProgress(assetId: String, positionSeconds: Double) {
        val api = apiFactory.create()
        logRequest("PUT /assets/$assetId/progress", "position=$positionSeconds")
        withContext(Dispatchers.IO) {
            api.apiV1AssetsAssetIdProgressPut(
                assetId = UUID.fromString(assetId),
                progressUpdate = SdkDetailMappers.toProgressUpdate(positionSeconds),
            )
        }
        // 原地回写快缓存播放进度，不再整条失效触发二次 GET /assets/{id}
        fastCache.updateLastPosition(assetId, positionSeconds)
    }

    /**
     * 行为打点入队（M4-4 起不再是直连出网）：事件写进 Room 离线队列（pending_view_events，
     * 入队+FIFO 上限淘汰同一事务），**写成功即返回**——出网补传由前台 4 秒防抖批量 drain +
     * 离场/退后台 flushNow + 失败/冷启积压/周期兜底 WorkManager 完成（见 events/ 包）。
     * dwell 毫秒 = 停留秒×1000（队列口径存 ms，出网时 movePointLeft(3) 无损换算回秒）；
     * open/play 恒 0 不带 seconds。写失败原样抛异常：调用方（DetailViewModel）据此收窄
     * 静默口径为「写队列失败才静默」。
     * ADR-0037：fileName/relPath 随行入队（文件身份来源 = 调用方所在详情页的
     * AssetDetail——事件产生时详情的展示文件名与库内相对路径），出网时随 ViewEventReport
     * 上报，服务端 assetId 未命中时按文件名兜底重映射（跨库合并：本机模式→NAS 等）。
     */
    override suspend fun reportViewEvent(
        assetId: String,
        fileName: String,
        relPath: String,
        kind: ViewEventKind,
        startedAtMs: Long,
        sessionId: String,
        dwellSeconds: Long?,
    ) {
        val durationMs = (dwellSeconds?.coerceAtLeast(MIN_DWELL_SECONDS) ?: MIN_DWELL_SECONDS) * MS_PER_SECOND
        viewEventQueue.enqueue(assetId, fileName, relPath, kind, startedAtMs, durationMs, sessionId)
        logRequest("enqueue /events/view", "kind=$kind seconds=$dwellSeconds session=$sessionId")
        // 写入后调度前台 4 秒防抖批量补传（高频连发自动合并，不再每条立即唤醒 WorkManager）
        syncScheduler.requestSyncNow()
    }

    override fun flushViewEvents() {
        syncScheduler.flushNow()
    }

    // ---------- 文件操作（任务G G1b：POST /move + DELETE=回收站） ----------

    override suspend fun moveAsset(assetId: String, targetDir: String, newName: String?) {
        val api = apiFactory.create()
        logRequest("POST /assets/$assetId/move", "targetDir=$targetDir newName=$newName")
        try {
            withContext(Dispatchers.IO) {
                api.apiV1AssetsAssetIdMovePost(
                    assetId = UUID.fromString(assetId),
                    moveRequest = MoveRequest(targetDir = targetDir, newName = newName),
                )
            }
            fastCache.invalidateDetail(assetId)
        } catch (e: ClientException) {
            // 409 = 目标位置已有同名文件（服务端不覆盖）——领域化上抛（TagNameConflictException 同范式）
            if (e.statusCode == HTTP_CONFLICT) throw MoveConflictException()
            throw e
        }
    }

    override suspend fun deleteAsset(assetId: String) {
        val api = apiFactory.create()
        logRequest("DELETE /assets/$assetId", "trash")
        withContext(Dispatchers.IO) {
            // 铁律 4：DELETE 语义 = 移入回收站（可在维护页恢复），非物理删除
            api.apiV1AssetsAssetIdDelete(UUID.fromString(assetId))
        }
        fastCache.invalidateDetail(assetId)
    }

    private fun logRequest(endpoint: String, params: String) {
        Log.d(SdkMediaRepository.LOG_TAG, "$endpoint $params")
    }

    companion object {
        /** dwell 秒→毫秒换算系数（队列口径存 ms，见 reportViewEvent 注释） */
        private const val MS_PER_SECOND = 1000L

        /** dwell 秒数下界（open/play 的 dwellSeconds=null 归 0，即 durationMs 恒 0） */
        private const val MIN_DWELL_SECONDS = 0L

        /** HTTP 409：POST /move 目标位置同名（服务端不覆盖，领域化为 [MoveConflictException]） */
        private const val HTTP_CONFLICT = 409
    }
}
