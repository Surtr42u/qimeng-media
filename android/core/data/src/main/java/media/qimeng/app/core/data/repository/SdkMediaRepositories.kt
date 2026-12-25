package media.qimeng.app.core.data.repository

import android.util.Log
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.withContext
import media.qimeng.app.core.data.upload.UploadApiBodies
import media.qimeng.app.core.model.AssetPageResult
import media.qimeng.app.core.model.AssetQuery
import media.qimeng.app.core.model.AuthorMirrorConfig
import media.qimeng.app.core.model.deviceTzOffsetMinutes
import media.qimeng.app.core.model.AuthorSummary
import media.qimeng.app.core.model.FacetsQuery
import media.qimeng.app.core.model.FacetsResult
import media.qimeng.app.core.model.HistoryPageResult
import media.qimeng.app.core.model.HistoryQuery
import media.qimeng.app.core.model.MediaAsset
import media.qimeng.app.core.model.MediaKind
import media.qimeng.app.core.model.NameSuggestion
import media.qimeng.app.core.model.RankingPeriod
import media.qimeng.app.core.model.PanelCountRange
import media.qimeng.app.core.model.PanelSizeRange
import media.qimeng.app.core.model.PanelTagMode
import media.qimeng.app.core.model.TagDeleteChildPolicy
import media.qimeng.app.core.model.TagScope
import media.qimeng.app.core.model.TagSummary
import media.qimeng.app.core.model.TxtImportSummary
import media.qimeng.app.core.model.orderTagsByName
import media.qimeng.app.core.network.ServerConfigDataSource
import media.qimeng.sdk.apis.DefaultApi
import media.qimeng.sdk.infrastructure.ClientError
import media.qimeng.sdk.infrastructure.ClientException
import media.qimeng.sdk.models.ApiV1AuthorsAuthorIdFollowPutRequest
import media.qimeng.sdk.models.ApiV1AuthorsImportTxtPostRequest
import media.qimeng.sdk.models.ApiV1AuthorsPostRequest
import media.qimeng.sdk.models.AssetAuthorsReplaceRequest
import media.qimeng.sdk.models.AuthorSourcesWriteRequest
import media.qimeng.sdk.models.CreateTagRequest
import media.qimeng.sdk.models.TxtImportResult
import media.qimeng.sdk.models.UpdateTagRequest
import okhttp3.OkHttpClient
import media.qimeng.app.core.network.boundToServer
import javax.inject.Inject
import javax.inject.Singleton

/**
 * 业务 API 工厂：按当前持久化地址构造生成 SDK 的 [DefaultApi]（阻塞实现，调用方自行挪 IO 线程）。
 * 地址唯一来源 = ServerConfigDataSource（ADR-0015 单机形态预留：全 App 只此一处定位点）。
 */
@Singleton
class BusinessApiFactory private constructor(
    private val serverConfig: ServerConfigDataSource,
    private val okHttpClient: OkHttpClient,
    private val expectedServerUrl: String?,
) {
    @Inject constructor(serverConfig: ServerConfigDataSource, okHttpClient: OkHttpClient) :
        this(serverConfig, okHttpClient, null)

    fun forServer(url: String): BusinessApiFactory = BusinessApiFactory(serverConfig, okHttpClient, url)
    fun create(): DefaultApi = createWith(okHttpClient)

    /**
     * 指定客户端构造 API（备份通道用 @BackupClient 长超时客户端；UploadClient 先例同源）。
     * 地址来源与 [create] 同一单点（ServerConfigDataSource），鉴权随客户端自带
     * （派生 client 经 newBuilder 共享 AuthInterceptor，备份请求不会丢 token）。
     */
    fun createWith(client: OkHttpClient): DefaultApi = DefaultApi(
        currentBaseUrl(), expectedServerUrl?.let { client.boundToServer(it) } ?: client,
    )

    /** 当前服务端根地址（缩略图相对路径拼绝对直链用） */
    fun currentBaseUrl(): String = expectedServerUrl ?: requireNotNull(serverConfig.currentServerUrl()) {
        "业务请求必须发生在登录之后（currentServerUrl 未就绪）"
    }

    /** 当前登录会话绑定的服务端实例 UUID（上传队列同实例 LAN ↔ Tailscale 无感切网续传判定用）。 */
    fun currentBoundInstanceId(): String? = serverConfig.currentBoundInstanceId()

    /** 当前是否持有非空会话 token（旁路诊断上报避开未登录态出网触发 401 广播）。 */
    fun hasAuthToken(): Boolean = !serverConfig.currentToken().isNullOrBlank()
}

/**
 * [MediaRepository] 的生成 SDK 实现。所有调用挪 IO 线程（SDK 同步 execute 不许占主线程）。
 * 每个出网请求打一行 logcat（验收证据协议 = 文本证据，HANDOVER_APP §4.7）。
 */
@Singleton
class SdkMediaRepository @Inject constructor(
    private val apiFactory: BusinessApiFactory,
    private val fastCache: MediaDetailFastCache,
) : MediaRepository {

    /** 测试便捷构造（仅保留既有单参调用兼容，默认隔离内存线索缓存）。 */
    constructor(apiFactory: BusinessApiFactory) : this(apiFactory, MediaDetailFastCache())

    override suspend fun assets(query: AssetQuery): AssetPageResult {
        val api = apiFactory.create()
        logRequest("GET /assets", query.toLogString())
        val page = withContext(Dispatchers.IO) {
            api.apiV1AssetsGet(
                cursor = query.cursor,
                limit = query.limit,
                sort = query.sort.toSdk(),
                order = query.order.toSdk(),
                mediaType = query.mediaType?.toSdk(),
                // 协议批 2026-09-09（#29）：source/character/work 多值化（数组，
                // 同维 OR）；N4 消费批起多选集直传（单选=单元素列表向后兼容）。
                source = query.source?.takeIf { it.isNotEmpty() },
                character = query.character?.takeIf { it.isNotEmpty() },
                authorId = query.authorId,
                includeCos = query.includeCos,
                cosOnly = query.cosOnly,
                work = query.work?.takeIf { it.isNotEmpty() },
                favorite = query.favorite,
                q = query.q,
                // 万能筛选面板参数族（M4-2A-B3）：null=不传（默认档已在状态机归 null）
                tagIds = query.tagIds?.takeIf { it.isNotEmpty() },
                tagMode = query.tagMode?.toSdk(),
                viewRange = query.viewRange?.toSdk(),
                playRange = query.playRange?.toSdk(),
                sizeRange = query.sizeRange?.toSdk(),
                dateFrom = query.dateFrom,
                dateTo = query.dateTo,
                yearFrom = query.yearFrom,
                yearTo = query.yearTo,
                // 时区偏移恒补（协议 2026-10-10 加，不是页面参数而是设备属性）：
                // 服务端只认偏移量、不猜客户端时区，两个消费点同源——① dateCounts
                // 的日界分桶必须与客户端 localDayKey 的本地日一致（否则组头计数
                // 与分组劈叉）；② dateFrom/dateTo 的「本地日历日」解释（缺省 0=UTC
                // 的旧口径与本地日界差一个时区，东八区偏 8 小时）。放在 SDK 边界
                // 而不是各 ViewModel：调用点无处可漏，协议面语义两端一致。
                tzOffsetMinutes = deviceTzOffsetMinutes(),
                dateCounts = query.dateCounts,
            )
        }
        val baseUrl = apiFactory.currentBaseUrl()
        val mapped = page.items.orEmpty().map { SdkMappers.toMediaAsset(it, baseUrl) }
        fastCache.recordThumbHints(baseUrl, mapped)
        return AssetPageResult(
            items = mapped,
            nextCursor = page.nextCursor,
            totalMatched = page.totalMatched,
            // 服务端按本地日分桶（key=yyyy-MM-dd）→ 领域侧 Map，供日期组头取精确总数
            dateCounts = page.dateCounts.orEmpty().associate { it.date to it.fileCount },
        )
    }

    override suspend fun allThumbUrls(): List<String> {
        // 复用 assets() 而非直调 SDK：thumbUrl 经 SdkMappers.absolutize 拼绝对直链，
        // 与首页网格完全同源的 URL 构造路径（签名相对路径禁改写，ADR-0002）。
        // includeCos 必须显式 true（reviewer P1 修正）：GET /assets 服务端缺省排除 COS
        //（openapi includeCos default=false，default=true 那处是 /history——Zone.kt
        // 「请求侧须显式传」口径）；不传则 COS 分区缩略图永远不会被预取。
        val urls = mutableListOf<String>()
        var cursor: String? = null
        var pages = 0
        do {
            val page = assets(
                AssetQuery(cursor = cursor, limit = ALL_THUMBS_PAGE_LIMIT, includeCos = true),
            )
            page.items.forEach { asset -> asset.thumbUrl?.let(urls::add) }
            cursor = page.nextCursor
        } while (cursor != null && ++pages < ALL_THUMBS_MAX_PAGES)
        // 服务端列表已去重，这里只滤翻页窗口内文件变动导致的跨页重复 URL（防同图重复预取；
        // 进度口径「本轮已处理/本轮总数」以 distinct 后列表为准，不做跨轮全局精确去重）
        return urls.distinct()
    }

    override suspend fun facets(query: FacetsQuery): FacetsResult {
        val api = apiFactory.create()
        logRequest("GET /assets/facets", query.toLogString())
        val facets = withContext(Dispatchers.IO) {
            api.apiV1AssetsFacetsGet(
                partition = query.partition.toSdk(),
                mediaType = query.mediaType?.toSdk(),
                source = query.source,
                character = query.character,
                authorId = query.authorId,
                work = query.work,
                favorite = query.favorite,
                history = query.history,
            )
        }
        return FacetsResult(
            partitions = facets.partitions.map(SdkMappers::toFacetOption),
            authors = facets.authors.map(SdkMappers::toFacetOption),
            characters = facets.characters.map(SdkMappers::toFacetOption),
            types = facets.types.map(SdkMappers::toFacetOption),
        )
    }

    override suspend fun recommendations(seed: Long, limit: Int, mediaType: MediaKind?, cosOnly: Boolean): List<MediaAsset> {
        val api = apiFactory.create()
        logRequest("GET /recommendations", "seed=$seed limit=$limit${mediaType?.let { " mediaType=$it" } ?: ""}")
        val items = withContext(Dispatchers.IO) {
            api.apiV1RecommendationsGet(seed = seed, limit = limit, mediaType = mediaType?.toSdk(), cosOnly = cosOnly)
        }
        val baseUrl = apiFactory.currentBaseUrl()
        return items.map { SdkMappers.toMediaAsset(it, baseUrl) }.also {
            fastCache.recordThumbHints(baseUrl, it)
        }
    }

    override suspend fun rankings(period: RankingPeriod, limit: Int, offset: Int): List<MediaAsset> {
        val api = apiFactory.create()
        // 缺省日榜必须显式传 period=day（协议 default=week，拍板 B3）
        logRequest("GET /rankings", "period=${period.apiValue} limit=$limit offset=$offset")
        val items = withContext(Dispatchers.IO) {
            api.apiV1RankingsGet(period = period.toSdk(), limit = limit, offset = offset)
        }
        val baseUrl = apiFactory.currentBaseUrl()
        return items.map { SdkMappers.toMediaAsset(it, baseUrl) }.also {
            fastCache.recordThumbHints(baseUrl, it)
        }
    }

    override suspend fun suggestions(q: String, limit: Int, recommend: Boolean): List<NameSuggestion> {
        val api = apiFactory.create()
        logRequest("GET /search/suggestions", "q=$q limit=$limit recommend=$recommend")
        val result = withContext(Dispatchers.IO) {
            api.apiV1SearchSuggestionsGet(q = q, limit = limit, recommend = recommend)
        }
        return result.items.map(SdkMappers::toNameSuggestion)
    }

    override suspend fun assetOrigUrl(assetId: String): String? {
        val api = apiFactory.create()
        logRequest("GET /assets/$assetId", "resolve origUrl")
        val detail = withContext(Dispatchers.IO) {
            // 协议路径参数为 UUID；列表 DTO 给出的 id 字符串在此回解析（非法 id 走 catch 兜底）
            api.apiV1AssetsAssetIdGet(java.util.UUID.fromString(assetId))
        }
        // origUrl 与 thumbUrl 同为签名相对路径，统一拼 base 成绝对直链（签名禁改写）
        return detail.origUrl?.let { apiFactory.currentBaseUrl().trimEnd('/') + it }
    }

    override suspend fun tags(): List<TagSummary> = listTags(scope = null, includeHidden = false)

    override suspend fun listTags(scope: TagScope?, includeHidden: Boolean): List<TagSummary> {
        val api = apiFactory.create()
        logRequest("GET /tags", "scope=${scope?.apiValue ?: "all"} includeHidden=$includeHidden")
        val tags = withContext(Dispatchers.IO) {
            api.apiV1TagsGet(scope = scope?.toSdk(), includeHidden = includeHidden)
        }
        return orderTagsByName(tags.map(SdkMappers::toTagSummary), TagSummary::name, TagSummary::id)
    }

    override suspend fun createTag(name: String): TagSummary =
        createScopedTag(name = name, scope = TagScope.VIDEO, parentId = null, hidden = false)

    override suspend fun createScopedTag(
        name: String,
        scope: TagScope,
        parentId: String?,
        hidden: Boolean,
    ): TagSummary {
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
        return SdkMappers.toTagSummary(tag)
    }

    override suspend fun updateTag(
        tagId: String,
        name: String?,
        parentId: String?,
        clearParent: Boolean,
        hidden: Boolean?,
    ): TagSummary {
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
        return SdkMappers.toTagSummary(tag)
    }

    override suspend fun deleteTag(tagId: String) = deleteTagWithPolicy(tagId = tagId, childPolicy = null)

    override suspend fun deleteTagWithPolicy(tagId: String, childPolicy: TagDeleteChildPolicy?) {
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

    private fun logRequest(endpoint: String, params: String) {
        Log.d(LOG_TAG, "$endpoint $params")
    }

    companion object {
        /** logcat 证据标签（grep 'QimengApi' 即得全部出网请求清单） */
        const val LOG_TAG = "QimengApi"

        /** 全库缩略图分页每页条数：openapi GET /assets limit 上限即 200（单页最大减少翻页往返）。 */
        private const val ALL_THUMBS_PAGE_LIMIT = 200

        /**
         * 全库缩略图分页安全阀（页数上限）：正常按 nextCursor 翻完即止，此值只防
         * 异常服务端回环返回相同 cursor 导致调用方永久挂起——200 页 × 200 条 = 4 万
         * 资产封顶，超限按已收到的部分继续（宁少不挂）。
         */
        private const val ALL_THUMBS_MAX_PAGES = 200
    }
}

/** [HistoryRepository] SDK 实现（GET /history cursor 分页；请求日志同证据协议） */
@Singleton
class SdkHistoryRepository @Inject constructor(
    private val apiFactory: BusinessApiFactory,
    private val fastCache: MediaDetailFastCache,
) : HistoryRepository {

    constructor(apiFactory: BusinessApiFactory) : this(apiFactory, MediaDetailFastCache())

    override suspend fun history(query: HistoryQuery): HistoryPageResult {
        Log.d(SdkMediaRepository.LOG_TAG, "GET /history ${query.toLogString()}")
        val page = withContext(Dispatchers.IO) {
            apiFactory.create().apiV1HistoryGet(
                cursor = query.cursor,
                limit = query.limit,
                includeCos = query.includeCos,
                cosOnly = query.cosOnly,
                mediaType = query.mediaType?.toSdk(),
                // 协议批 2026-09-09（#29/#30）：work/character/source 数组化（同维 OR），
                // N4 消费批起历史页「作品」维行（source 出处分组多选）直传。
                source = query.source?.takeIf { it.isNotEmpty() },
                authorId = query.authorId,
                work = query.work?.takeIf { it.isNotEmpty() },
                character = query.character?.takeIf { it.isNotEmpty() },
            )
        }
        val baseUrl = apiFactory.currentBaseUrl()
        val mapped = page.items.orEmpty().map { SdkMappers.toHistoryEntry(it, baseUrl) }
        fastCache.recordThumbHints(baseUrl, mapped.map { it.asset })
        return HistoryPageResult(
            items = mapped,
            nextCursor = page.nextCursor,
        )
    }
}

/** [AuthorRepository] SDK 实现（GET /authors 全量 + 关注 toggle） */
@Singleton
class SdkAuthorRepository @Inject constructor(
    private val apiFactory: BusinessApiFactory,
) : AuthorRepository {

    override suspend fun authors(): List<AuthorSummary> {
        Log.d(SdkMediaRepository.LOG_TAG, "GET /authors")
        val authors = withContext(Dispatchers.IO) {
            apiFactory.create().apiV1AuthorsGet()
        }
        return authors.map(SdkMappers::toAuthorSummary)
    }

    override suspend fun setFollowed(authorId: String, followed: Boolean) {
        Log.d(SdkMediaRepository.LOG_TAG, "PUT /authors/$authorId/follow followed=$followed")
        withContext(Dispatchers.IO) {
            apiFactory.create().apiV1AuthorsAuthorIdFollowPut(
                authorId = authorId,
                apiV1AuthorsAuthorIdFollowPutRequest = ApiV1AuthorsAuthorIdFollowPutRequest(follow = followed),
            )
        }
    }

    // ── TXT 导入族（U10-6b，Web 文件管理页 TxtAuthorImportCard 对等物；
    //    2026-10-03 撤 :sdk 依赖批：SDK 模型 → 域类型映射收口在此）──

    override suspend fun importedTxtFileNames(): List<String> {
        Log.d(SdkMediaRepository.LOG_TAG, "GET /authors/import-txt")
        return withContext(Dispatchers.IO) {
            apiFactory.create().apiV1AuthorsImportTxtGet().map { it.filename }
        }
    }

    override suspend fun importTxt(filename: String, content: String): TxtImportSummary {
        media.qimeng.app.core.data.authorimport.validateAuthorTxtRequest(filename, content)
        // 只记片段名与字符量，不打全文（内容可达 MB 级，logcat 单行溢出无意义）
        Log.d(SdkMediaRepository.LOG_TAG, "POST /authors/import-txt filename=$filename chars=${content.length}")
        return withContext(Dispatchers.IO) {
            apiFactory.create().apiV1AuthorsImportTxtPost(
                ApiV1AuthorsImportTxtPostRequest(filename = filename, content = content),
            ).toSummary()
        }
    }

    override suspend fun removeImportedTxt(filename: String) {
        Log.d(SdkMediaRepository.LOG_TAG, "DELETE /authors/import-txt filename=$filename")
        withContext(Dispatchers.IO) {
            apiFactory.create().apiV1AuthorsImportTxtDelete(filename = filename)
        }
    }

    override suspend fun rebuildTxt(): TxtImportSummary {
        Log.d(SdkMediaRepository.LOG_TAG, "POST /authors/import-txt/rebuild")
        return withContext(Dispatchers.IO) {
            apiFactory.create().apiV1AuthorsImportTxtRebuildPost().toSummary()
        }
    }

    // ── 资产编辑页族（作者关联与来源维护收口本端口；挂靠批起 append 通道另供 UploadWorker 自动挂靠）──

    override suspend fun sourceVocabulary(): List<String> {
        Log.d(SdkMediaRepository.LOG_TAG, "GET /authors/source-vocabulary")
        return withContext(Dispatchers.IO) { apiFactory.create().apiV1AuthorsSourceVocabularyGet().sources }
    }

    override suspend fun authorSourcesById(authorId: String): List<String> {
        Log.d(SdkMediaRepository.LOG_TAG, "GET /authors/$authorId/sources")
        return withContext(Dispatchers.IO) {
            apiFactory.create().apiV1AuthorsAuthorIdSourcesGet(authorId).sources
        }
    }

    override suspend fun replaceAuthorSources(authorId: String, sources: List<String>) {
        Log.d(SdkMediaRepository.LOG_TAG, "PUT /authors/$authorId/sources mode=replace count=${sources.size}")
        withContext(Dispatchers.IO) {
            apiFactory.create().apiV1AuthorsAuthorIdSourcesPut(
                authorId = authorId,
                authorSourcesWriteRequest = AuthorSourcesWriteRequest(
                    sources = sources,
                    mode = AuthorSourcesWriteRequest.Mode.replace,
                ),
            )
        }
    }

    override suspend fun appendAuthorSources(authorId: String, sources: List<String>) {
        Log.d(SdkMediaRepository.LOG_TAG, "PUT /authors/$authorId/sources mode=append count=${sources.size}")
        withContext(Dispatchers.IO) {
            // mode=append（上传自动挂靠专用语义，ADR-0023 原上传来源口径）：
            // 服务端并入去重、永不覆盖该作者既有来源
            apiFactory.create().apiV1AuthorsAuthorIdSourcesPut(
                authorId = authorId,
                authorSourcesWriteRequest = AuthorSourcesWriteRequest(
                    sources = sources,
                    mode = AuthorSourcesWriteRequest.Mode.append,
                ),
            )
        }
    }

    // ── 作者管理族（2026-10-13：作者管理页新建/改名/删除，ADR-0024 修订 5）──

    /**
     * 作者管理三端点的 4xx 语义化拒绝映射（单一实现；[AssetAuthorsRejectedException]
     * 同范式）：生成 SDK 把响应体原串留在 ClientError.body，经上传路径同款
     * [UploadApiBodies.serverErrorMessage] 取原因文案，调用方（作者管理页）直接透出。
     */
    private suspend fun <T> mapManageRejection(block: suspend () -> T): T = try {
        block()
    } catch (e: ClientException) {
        val body = (e.response as? ClientError<*>)?.body as? String
        throw AuthorManageRejectedException(
            serverMessage = UploadApiBodies.serverErrorMessage(body.orEmpty(), e.statusCode),
            statusCode = e.statusCode,
        )
    }

    override suspend fun createAuthor(displayName: String): AuthorSummary {
        Log.d(SdkMediaRepository.LOG_TAG, "POST /authors")
        return withContext(Dispatchers.IO) {
            mapManageRejection {
                SdkMappers.toAuthorSummary(
                    apiFactory.create().apiV1AuthorsPost(
                        ApiV1AuthorsPostRequest(displayName = displayName),
                    ),
                )
            }
        }
    }

    override suspend fun renameAuthor(authorId: String, displayName: String): AuthorSummary {
        Log.d(SdkMediaRepository.LOG_TAG, "PUT /authors/$authorId")
        return withContext(Dispatchers.IO) {
            mapManageRejection {
                SdkMappers.toAuthorSummary(
                    apiFactory.create().apiV1AuthorsAuthorIdPut(
                        authorId = authorId,
                        apiV1AuthorsPostRequest = ApiV1AuthorsPostRequest(displayName = displayName),
                    ),
                )
            }
        }
    }

    override suspend fun deleteAuthor(authorId: String) {
        Log.d(SdkMediaRepository.LOG_TAG, "DELETE /authors/$authorId")
        withContext(Dispatchers.IO) {
            mapManageRejection {
                apiFactory.create().apiV1AuthorsAuthorIdDelete(authorId)
            }
        }
    }

    override suspend fun replaceAssetAuthors(
        assetId: String,
        authorIds: List<String>,
        newAuthorNames: List<String>,
    ) {
        // 待新建名只记数量（名字属用户输入内容，不入 logcat；同 TXT 导入只记字符量口径）
        Log.d(
            SdkMediaRepository.LOG_TAG,
            "PUT /assets/$assetId/authors count=${authorIds.size} newNames=${newAuthorNames.size}",
        )
        withContext(Dispatchers.IO) {
            // 协议路径参数为 UUID（GET /assets/{id} 同口径：列表 DTO 的 id 字符串在此回解析）
            try {
                apiFactory.create().apiV1AssetsAssetIdAuthorsPut(
                    assetId = java.util.UUID.fromString(assetId),
                    assetAuthorsReplaceRequest = AssetAuthorsReplaceRequest(
                        authorIds = authorIds,
                        // 无待新建名时回 null（协议可选字段缺省=不传）：空数组与缺省服务端语义等价，
                        // 但 null 让「未用按名新建通道」的请求保持协议修订前的旧报文形态
                        newAuthorNames = newAuthorNames.takeIf { it.isNotEmpty() },
                    ),
                )
            } catch (e: ClientException) {
                // 4xx 语义化拒绝（400=名字非法/超项/COS 作者等，见 openapi）：生成 SDK 的异常
                // 把响应体原串留在 ClientError.body——复用上传路径同款 Error{code,message}
                // 解析（UploadApiBodies.serverErrorMessage，单一实现）取原因文案；拿不到 body 时
                // 该函数回落「服务端拒绝（HTTP xxx）」，与网络失败（IOException 不进本分支）可区分。
                // 领域化上抛：调用方（编辑页）把原因直接显示，用户可自助修正后重试
                val body = (e.response as? ClientError<*>)?.body as? String
                throw AssetAuthorsRejectedException(
                    serverMessage = UploadApiBodies.serverErrorMessage(body.orEmpty(), e.statusCode),
                    statusCode = e.statusCode,
                )
            }
        }
    }

    override suspend fun authorMirror(): AuthorMirrorConfig {
        Log.d(SdkMediaRepository.LOG_TAG, "GET /authors/mirror")
        return withContext(Dispatchers.IO) {
            val res = apiFactory.create().apiV1AuthorsMirrorGet()
            AuthorMirrorConfig(
                path = res.path.orEmpty(),
                fragmentFilename = res.fragmentFilename.orEmpty(),
                mode = res.mode?.value ?: "fragment",
            )
        }
    }

    override suspend fun saveAuthorMirror(config: AuthorMirrorConfig): AuthorMirrorConfig {
        Log.d(SdkMediaRepository.LOG_TAG, "PUT /authors/mirror path=${config.path} fragment=${config.fragmentFilename}")
        return withContext(Dispatchers.IO) {
            val res = apiFactory.create().apiV1AuthorsMirrorPut(
                media.qimeng.sdk.models.AuthorMirrorConfig(
                    path = config.path,
                    fragmentFilename = config.fragmentFilename.ifBlank { null },
                    mode = media.qimeng.sdk.models.AuthorMirrorConfig.Mode.values().first { it.value == config.mode },
                ),
            )
            AuthorMirrorConfig(
                path = res.path.orEmpty(),
                fragmentFilename = res.fragmentFilename.orEmpty(),
                mode = res.mode?.value ?: "fragment",
            )
        }
    }
}

private fun AssetQuery.toLogString(): String = buildString {
    cursor?.let { append("cursor=$it ") } ?: append("cursor=null ")
    limit?.let { append("limit=$it ") }
    includeCos?.let { append("includeCos=$it ") }
    cosOnly?.let { append("cosOnly=$it ") }
    mediaType?.let { append("mediaType=$it ") }
    source?.let { append("source=$it ") }
    authorId?.let { append("authorId=$it ") }
    character?.let { append("character=$it ") }
    work?.let { append("work=$it ") }
    favorite?.let { append("favorite=$it ") }
    q?.let { append("q=$it ") }
    append("sort=${sort.name} order=${order.name}")
    // 万能筛选面板参数（M4-2A-B3）：只记非缺省项，null=未传
    viewRange?.let { append(" viewRange=$it") }
    playRange?.let { append(" playRange=$it") }
    sizeRange?.let { append(" sizeRange=$it") }
    dateFrom?.let { append(" dateFrom=$it") }
    dateTo?.let { append(" dateTo=$it") }
    yearFrom?.let { append(" yearFrom=$it") }
    yearTo?.let { append(" yearTo=$it") }
    tagIds?.let { append(" tagIds=$it") }
    tagMode?.let { append(" tagMode=$it") }
}

private fun FacetsQuery.toLogString(): String = buildString {
    append("partition=${partition.name} ")
    mediaType?.let { append("mediaType=$it ") }
    source?.let { append("source=$it ") }
    authorId?.let { append("authorId=$it ") }
    character?.let { append("character=$it ") }
    work?.let { append("work=$it ") }
    favorite?.let { append("favorite=$it ") }
    history?.let { append("history=$it ") }
}

private fun HistoryQuery.toLogString(): String = buildString {
    includeCos?.let { append("includeCos=$it ") }
    cosOnly?.let { append("cosOnly=$it ") }
    mediaType?.let { append("mediaType=$it ") }
    work?.let { append("work=$it ") }
    character?.let { append("character=$it ") }
    append("cursor=${cursor != null}")
}

/** TXT 导入/重放结果 → 域类型消费投影（2026-10-03 撤 :sdk 依赖批，映射单点） */
private fun TxtImportResult.toSummary(): TxtImportSummary = TxtImportSummary(
    authorsImported = authorsImported,
    filesMatched = filesMatched,
)
