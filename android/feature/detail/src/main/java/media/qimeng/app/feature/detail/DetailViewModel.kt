package media.qimeng.app.feature.detail

import android.os.Debug
import androidx.lifecycle.SavedStateHandle
import androidx.lifecycle.ViewModel
import androidx.lifecycle.viewModelScope
import dagger.hilt.android.lifecycle.HiltViewModel
import java.util.UUID
import java.util.concurrent.atomic.AtomicBoolean
import javax.inject.Inject
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.Job
import kotlinx.coroutines.NonCancellable
import kotlinx.coroutines.async
import kotlinx.coroutines.awaitAll
import kotlinx.coroutines.coroutineScope
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.flow.asStateFlow
import kotlinx.coroutines.flow.distinctUntilChanged
import kotlinx.coroutines.flow.first
import kotlinx.coroutines.flow.map
import kotlinx.coroutines.flow.mapNotNull
import kotlinx.coroutines.launch
import kotlinx.coroutines.sync.Semaphore
import kotlinx.coroutines.sync.withPermit
import kotlinx.coroutines.withContext
import kotlinx.coroutines.withTimeoutOrNull
import media.qimeng.app.core.data.prefetch.InteractionState
import media.qimeng.app.core.data.prefetch.LaneHandle
import media.qimeng.app.core.data.prefetch.PreloadConcurrencyAdvisor
import media.qimeng.app.core.data.prefetch.SchedulingLane
import media.qimeng.app.core.data.prefetch.SchedulingLaneCoordinator
import media.qimeng.app.core.data.prefetch.SchedulingSignals
import media.qimeng.app.core.data.prefetch.ThumbnailPrefetchThrottle
import media.qimeng.app.core.data.repository.AuthorRepository
import media.qimeng.app.core.data.repository.DetailRepository
import media.qimeng.app.core.data.repository.FavoriteMutationTracker
import media.qimeng.app.core.data.repository.LikeMutationTracker
import media.qimeng.app.core.data.repository.MediaBatchIndex
import media.qimeng.app.core.data.repository.MoveConflictException
import media.qimeng.app.core.data.repository.OriginalDiskCachePrefsRepository
import media.qimeng.app.core.model.AssetDetail
import media.qimeng.app.core.model.MediaKind
import media.qimeng.app.core.model.OriginalDiskCacheQuota
import media.qimeng.app.core.model.ViewEventKind
import media.qimeng.app.feature.detail.playback.DirectAnalyticsReporter
import media.qimeng.app.feature.detail.playback.ProgressThrottlePolicy
import media.qimeng.app.feature.detail.playback.WatchState

/**
 * 详情页 ViewModel（M4-3）：3a 详情读取、互动行（点赞/收藏/关注）、标签管理
 * （读-改-写一次提交）与批次导航数据链；3b 补兄弟资产切换取数
 * （moveBy，UI 经 push 叠栈消费）与预加载窗口（拍板③：窗口计算=DetailPreloadPolicy
 * 纯函数，本 VM 只做取数与目标发布）；3d 补播放接线三件：续播起点（WatchState 口径）、
 * 进度上报（ProgressThrottlePolicy 5s 心跳节流 + 暂停/离开 force 补报）、行为打点
 * （DirectAnalyticsReporter：open/play/dwell），以及时间轴标签增删查。
 * 互动/标签失败只置 errorMessage，不动 asset——已加载内容不因单次请求失败回退成空页。
 * 任务W W3：原「接下来播放」推荐流数据链随推荐栏退役整段删除。
 *
 * 标签编辑委托 DetailTagEditor，状态定义在 DetailUiState；生命周期、批次与播放打点
 * 仍由本 VM 持有，不引入跨 VM 同步或第二份资产状态。
 */
@HiltViewModel
class DetailViewModel @Inject constructor(
    private val detailRepository: DetailRepository,
    private val authorRepository: AuthorRepository,
    private val batchIndex: MediaBatchIndex,
    private val imageDimCache: DetailImageDimCache,
    private val prefetchThrottle: ThumbnailPrefetchThrottle,
    private val preloadConcurrencyAdvisor: PreloadConcurrencyAdvisor,
    private val schedulingSignals: SchedulingSignals,
    private val laneCoordinator: SchedulingLaneCoordinator,
    private val originalDiskCachePrefs: OriginalDiskCachePrefsRepository,
    // 本地点赞变更指纹（任务I I7 接线，I1 批交付的消费端基座）：点赞成功处上报，
    // 首页 ON_RESUME 对比指纹变化重拉推荐/排行榜（GUIDE_UI §下拉刷新 L89「点赞后返回
    // 自动重排」；SSE 无 like 事件，本地感知是协议内唯一路径——tracker KDoc 口径）
    private val likeMutationTracker: LikeMutationTracker,
    // 本地收藏变更指纹（任务V V1，2026-09-10 返回刷新缺陷修复）：收藏成功处上报，
    // 收藏页 ON_RESUME 对比指纹变化才重拉（此前无条件重拉，返回 morph 期间列表整体
    // 重显——缺陷根因；SSE 无 favorite 事件，与 like 同款协议约束，tracker KDoc 口径）
    private val favoriteMutationTracker: FavoriteMutationTracker,
    savedStateHandle: SavedStateHandle,
) : ViewModel() {

    private val _uiState = MutableStateFlow(DetailUiState())
    val uiState: StateFlow<DetailUiState> = _uiState.asStateFlow()

    /** 路由参数（键单源在 [DetailRoutes.KEY_ASSET_ID]）；缺参 = 错误态而非崩溃（深链容错） */
    private val assetId: String? = savedStateHandle[DetailRoutes.KEY_ASSET_ID]

    private val tagEditor = DetailTagEditor(detailRepository, _uiState, assetId, viewModelScope, ::reloadAssetOnly)

    /**
     * 打点会话标识（3d）：**每 VM 实例一次 UUID**（实例生命周期 ≈ 一次详情停留）。
     * 与协议口径对应：服务端按 assetId+kind+sessionId+当日 对 open/play 会话级去重，
     * dwell 不去重逐条累加——同一停留会话全部事件（open/play/dwell）携带同一 sessionId，
     * dwell 分段逐条上报由 DwellSessionTracker 保证（真实口径见其类注释）。
     */
    private val sessionId: String = UUID.randomUUID().toString()
    private val interactionScopeKey: String = "detail:${assetId ?: "missing"}:$sessionId"
    private val scheduleLock = Any()
    private var detailLoadP0Handle: LaneHandle? = null
    private var originalImageP0Handle: LaneHandle? = null
    private var videoP0Handle: LaneHandle? = null
    private var videoPlaybackActive: Boolean = false
    private val flushPendingOnEnqueue = AtomicBoolean(false)

    /** 单调代际号与在途 SWR 刷新任务：任一变更/重载递增代际并取消旧 SWR，防止慢响应覆盖新状态。 */
    private var detailGeneration: Long = 0L
    private var swrRefreshJob: Job? = null

    /**
     * 行为打点组装器（3d，DirectAnalyticsReporter 纯逻辑壳）：init 即 onDetailEntered()
     * = open 打点一次 + 开 dwell 会话；起播/暂停/离开由 Screen 生命周期与起播回调驱动。
     * 上报落点 = DetailRepository.reportViewEvent（M4-4 起写进离线队列：写成功即返回，
     * 出网补传由队列三通道异步完成）；失败静默 = 仅队列写失败时静默（打点尽力而为，
     * 不影响浏览主链路）。assetId 缺参（错误态）为 null：无资产可打点，reporter 不创建、
     * 一切入口无害跳过。
     * ADR-0037：入队前先等详情就绪取文件身份（fileName/relPath）一并携带——open 事件在
     * 详情加载完成前产生，跨库兜底重映射需要文件身份才有据可依（详见 report lambda）。
     */
    private val analyticsReporter: DirectAnalyticsReporter? = assetId?.let { id ->
        DirectAnalyticsReporter(
            assetId = id,
            sessionIdProvider = { sessionId },
            report = { emission ->
                viewModelScope.launch {
                    // 文件身份等待（ADR-0037）：open 在详情加载完成前产生，等详情就绪再取
                    // fileName/relPath 入队；等待有界（EVENT_IDENTITY_WAIT_MS）——超时按无身份
                    // （''）入队=旧行为，绝不阻塞/拖死打点。startedAt 语义不变（事件产生时刻
                    // 已定，等待只影响入队时机）；dwell/play 产生时详情已就绪，first() 立即
                    // 命中当前状态、不会实际等待。
                    val identity = try {
                        withTimeoutOrNull(EVENT_IDENTITY_WAIT_MS) {
                            uiState.mapNotNull { it.asset }.first()
                        }
                    } catch (e: CancellationException) {
                        // 等待期间 VM 被销毁（用户详情未加载完即退出）：视图作用域取消不能连
                        // 入队一起掐断——否则新路径比旧实现更早丢事件（打点尽力而为的「不丢」
                        // 面回退）。非取消块内按无身份（''）补一次入队=旧行为等价，随后原样
                        // 上抛取消，结构化取消语义不变（NonCancellable 只护这一小段）。
                        withContext(NonCancellable) { enqueueViewEvent(emission, null) }
                        throw e
                    }
                    enqueueViewEvent(emission, identity)
                }
            },
        )
    }

    /**
     * 上报一次浏览事件（ADR-0037 身份随行的单一出网调用点）：identity 为 null
     * （等待超时/等待被取消的补入队）按无身份 '' 上报（旧行为等价）。抽成一处是因为
     * 「超时」「取消补报」两条路径共用同一调用（相似逻辑禁止第二处手抄）。写队列失败
     * 静默——打点尽力而为，出网补传由队列负责。
     */
    private suspend fun enqueueViewEvent(
        emission: DirectAnalyticsReporter.ViewEventEmission,
        identity: AssetDetail?,
    ) {
        runCatching {
            detailRepository.reportViewEvent(
                assetId = emission.assetId,
                fileName = identity?.fileName.orEmpty(),
                relPath = identity?.relPath.orEmpty(),
                kind = emission.kind,
                startedAtMs = emission.startedAtMs,
                sessionId = emission.sessionId,
                dwellSeconds = emission.dwellSeconds,
            )
            if (emission.kind == ViewEventKind.DWELL || flushPendingOnEnqueue.get()) {
                detailRepository.flushViewEvents()
            }
        }.onFailure { /* 写队列失败才静默（打点尽力而为）；出网补传由队列负责 */ }
    }

    /**
     * 进度上报节流策略（3d，5s 心跳冻结口径）。internal var 供单测注入假时钟策略
     * （同 heapUsedRatioProvider 惯例——生产默认真实时钟，VM init 不消费、无注入时序问题）。
     */
    internal var progressThrottle = ProgressThrottlePolicy()

    /**
     * 堆占用比例读取（超大图预载收紧依据）。必须声明在 init 块之前：真机 viewModelScope
     * 使用 Dispatchers.Main.immediate，init 内 StateFlow 收集会同步调用 publishPreloadTargets()，
     * 若属性位于 init 之后则在构造期仍为 null 并直接触发 NPE。
     */
    internal var heapUsedRatioProvider: () -> Float = {
        val runtime = Runtime.getRuntime()
        val max = runtime.maxMemory().toFloat()
        val javaRatio = if (max <= 0f) 0f else (runtime.totalMemory() - runtime.freeMemory()) / max
        val nativeRatio = runCatching {
            // 当前native分配区大小不是内存上限；两类占用都对照应用堆预算。
            if (max <= 0f) 0f else Debug.getNativeHeapAllocatedSize().toFloat() / max
        }.getOrDefault(0f)
        maxOf(javaRatio, nativeRatio)
    }

    /** 窗口序（策略产出，目标发布按此序对齐「距当前最近优先」） */
    private var preloadWindowOrder: List<String> = emptyList()

    /** 窗口内邻位详情取到的目标（id → target；就绪一个发布一个） */
    private val preloadTargetsById = mutableMapOf<String, DetailPreloadTarget>()

    /** 原图临时盘缓存是否开启（供 `DISK_ONLY` 预热准入；关闭档自动降级为 `SKIP`） */
    private var originalDiskCacheEnabled: Boolean = true

    /** 本 VM 生命周期内已发起过详情取数的预载 id（去重：标签保存重拉不重复预载） */
    private val prefetchedIds = mutableSetOf<String>()

    init {
        // 3d：进入详情 = open 打点一次 + 开 dwell 会话（open 每实例一次由 reporter 幂等保证）
        analyticsReporter?.onDetailEntered()
        _uiState.value = _uiState.value.copy(
            previewHint = assetId?.let(detailRepository::previewThumbHint),
            preloadConcurrency = preloadConcurrencyAdvisor.currentConcurrency(),
        )
        viewModelScope.launch {
            preloadConcurrencyAdvisor.concurrency.collect { concurrency ->
                _uiState.value = _uiState.value.copy(preloadConcurrency = concurrency)
            }
        }
        viewModelScope.launch {
            originalDiskCachePrefs.quota.collect { quota ->
                val enabled = quota != OriginalDiskCacheQuota.OFF
                if (originalDiskCacheEnabled != enabled) {
                    originalDiskCacheEnabled = enabled
                    publishPreloadTargets()
                }
            }
        }
        viewModelScope.launch {
            schedulingSignals.snapshot
                .map { it.memoryPressure to it.bandwidthTier }
                .distinctUntilChanged()
                .collect {
                    publishPreloadTargets()
                }
        }
        loadDetail()
    }

    /** 舞台原图开始加载（含生命周期恢复加载）：占位 `Lane P0` 并让路后台缩略图预热，避免抢占磁盘与连接槽。 */
    fun onOriginalImageLoading() {
        prefetchThrottle.pauseForForegroundRefresh()
        acquireOriginalImageP0()
    }

    /** 错误横幅「重试」/错误态「重试」/作者编辑返回：强制绕过 SWR 快缓存重拉最新详情。 */
    fun retry() {
        if (_uiState.value.isLoading) return
        loadDetail(forceRefresh = true)
    }

    fun clearError() {
        _uiState.value = _uiState.value.copy(errorMessage = null)
    }

    // ---------- 详情加载（SWR：60s 快缓存瞬开舞台 + 后台静默校验回写） ----------

    private fun invalidateSwrRefresh(): Long {
        swrRefreshJob?.cancel()
        swrRefreshJob = null
        return ++detailGeneration
    }

    private fun loadDetail(forceRefresh: Boolean = false) {
        val id = assetId
        if (id == null) {
            invalidateSwrRefresh()
            // 无 assetId（导航缺参）：不崩溃，进错误态（测试 8 锁定）
            _uiState.value = DetailUiState(isLoading = false, errorMessage = ERROR_MISSING_ASSET)
            return
        }
        val cachedSnapshot = if (!forceRefresh && _uiState.value.asset == null) {
            detailRepository.cachedDetailSnapshot(id)
        } else {
            null
        }
        if (cachedSnapshot != null) {
            val generation = invalidateSwrRefresh()
            // SWR 命中：瞬开舞台，不阻塞首帧、不触发 Lane P0 抢占等待
            _uiState.value = _uiState.value.copy(
                isLoading = false,
                asset = cachedSnapshot,
                errorMessage = null,
                batchIndex = batchIndex.indexOf(id),
                batchSize = batchIndex.size(),
            )
            applyWatchState(cachedSnapshot)
            rememberDims(cachedSnapshot)
            updateInteractionForLoadedAsset(cachedSnapshot)
            schedulePreload()
            swrRefreshJob = viewModelScope.launch {
                val currentJob = coroutineContext[Job]
                try {
                    val fresh = detailRepository.assetDetail(id)
                    if (generation != detailGeneration) return@launch
                    _uiState.value = _uiState.value.copy(
                        isLoading = false,
                        asset = fresh,
                        batchIndex = batchIndex.indexOf(id),
                        batchSize = batchIndex.size(),
                        errorMessage = null,
                    )
                    applyWatchState(fresh)
                    rememberDims(fresh)
                    updateInteractionForLoadedAsset(fresh)
                    schedulePreload()
                } catch (cancelled: CancellationException) {
                    throw cancelled
                } catch (_: Throwable) {
                    // SWR 后台刷新失败不破坏已展示舞台
                } finally {
                    if (swrRefreshJob === currentJob) {
                        swrRefreshJob = null
                    }
                }
            }
            return
        }

        val generation = invalidateSwrRefresh()
        prefetchThrottle.pauseForForegroundRefresh()
        _uiState.value = _uiState.value.copy(isLoading = true, errorMessage = null)
        val p0Handle = acquireDetailLoadP0()
        viewModelScope.launch {
            val result = runCatching { detailRepository.assetDetail(id) }
            releaseDetailLoadP0(p0Handle)
            result.onSuccess { detail ->
                if (generation != detailGeneration) return@onSuccess
                _uiState.value = _uiState.value.copy(
                    isLoading = false,
                    asset = detail,
                    // 批次序号在详情落地时取快照（列表页 enterDetail 已先写入）
                    batchIndex = batchIndex.indexOf(id),
                    batchSize = batchIndex.size(),
                )
                applyWatchState(detail)
                rememberDims(detail)
                updateInteractionForLoadedAsset(detail)
                schedulePreload()
            }.onFailure { error ->
                if (error is CancellationException) throw error
                if (generation != detailGeneration) return@onFailure
                _uiState.value = _uiState.value.copy(isLoading = false, errorMessage = ERROR_LOAD_DETAIL)
            }
        }
    }

    /** 标签保存成功后的详情重拉：只刷新 asset */
    private fun reloadAssetOnly() {
        val id = assetId ?: return
        val generation = invalidateSwrRefresh()
        viewModelScope.launch {
            runCatching { detailRepository.assetDetail(id) }
                .onSuccess { detail ->
                    if (generation != detailGeneration) return@onSuccess
                    _uiState.value = _uiState.value.copy(
                        asset = detail,
                        batchIndex = batchIndex.indexOf(id),
                        batchSize = batchIndex.size(),
                    )
                    applyWatchState(detail)
                    rememberDims(detail)
                    // 标签保存重拉后窗口可能因新learned尺寸收紧；prefetchedIds 去重防重复取数
                    schedulePreload()
                }
                .onFailure { error ->
                    if (error is CancellationException) throw error
                    if (generation != detailGeneration) return@onFailure
                    _uiState.value = _uiState.value.copy(errorMessage = ERROR_LOAD_DETAIL)
                }
        }
    }

    // ---------- 续播起点与已看完（3d，WatchState 冻结口径） ----------

    /**
     * 详情落地后按 [WatchState] 纯函数口径推导续播起点与已看完徽标并发布到 UiState：
     * 未看完 → 起点 = 断点秒×1000；已看完 → 起点 0（重播语义）。进度上报也借本节流
     * 策略实例，与续播起点无耦合（上报的是播放器实时位置，起点只在 prepare 时用一次）。
     */
    private fun applyWatchState(detail: AssetDetail) {
        val watch = WatchState.of(detail.lastPositionSeconds, detail.durationMs)
        _uiState.value = _uiState.value.copy(
            videoStartPositionMs = (watch.resumeStartSeconds * 1000).toLong(),
            videoWatched = watch.watched,
        )
    }

    // ---------- 批次导航 ----------

    /**
     * 批次邻位切换取数（拍板③：详情页左右滑切换相邻资产）：基于批次快照以当前路由资产
     * 定位 index，返回 delta 偏移后的目标资产 id；路由缺参/当前资产不在批次内/目标越界
     * 返回 null（UI 据此不动，不环绕）。3b 已接线：ImageStage 横滑回调 → 本方法 → 壳层
     * push 叠栈导航（批次清单不变）。
     */
    fun moveBy(delta: Int): String? {
        val id = assetId ?: return null
        val current = batchIndex.indexOf(id)
        if (current < 0) return null
        return batchIndex.assetIdAt(current, delta)
    }

    // ---------- 预加载窗口（拍板③，3b；相关状态属性已前置到 init 之前防 Main.immediate 构造期 NPE） ----------

    /**
     * 进入详情后对窗口（前 1 后 2）内 id 拉详情取直链，发布到 [DetailUiState.preloadTargets]，
     * UI 层（DetailScreen DisposableEffect）对目标做 Coil 预取（图片 origUrl / 视频 thumbUrl
     * 海报帧）。越界加载策略：只对已加载批次内 id 预取，不主动拉批次外资产（批次=列表页
     * 内存传递，拍板④）。预载尽力而为：邻位详情拉取失败静默（不影响主内容浏览）；
     * 在途取数随 viewModelScope 取消（onCleared 天然清理）。
     */
    private fun schedulePreload() {
        val id = assetId ?: return
        val current = batchIndex.indexOf(id)
        if (current < 0) return // 无批次上下文：无窗口可预载
        val window = DetailPreloadPolicy.computePreload(
            currentIndex = current,
            ids = batchIndex.ids,
            sizeOf = imageDimCache::dimsOf,
            heapUsedRatio = heapUsedRatioProvider(),
        )
        preloadWindowOrder = window
        val toFetch = window.filterNot { it in prefetchedIds }
        if (toFetch.isNotEmpty()) {
            prefetchedIds += toFetch
            val uncached = mutableListOf<String>()
            toFetch.forEach { targetId ->
                val cached = detailRepository.cachedDetailSnapshot(targetId)
                if (cached != null) {
                    recordPreloadTarget(cached)
                } else {
                    uncached += targetId
                }
            }
            if (uncached.isNotEmpty()) {
                viewModelScope.launch {
                    laneCoordinator.awaitAllowed(SchedulingLane.P1)
                    val concurrency = laneCoordinator.decisionFor(SchedulingLane.P1)
                        .maxConcurrency
                        .coerceAtLeast(1)
                    val semaphore = Semaphore(concurrency)
                    laneCoordinator.withLane(SchedulingLane.P1) {
                        coroutineScope {
                            uncached.map { targetId ->
                                async {
                                    semaphore.withPermit {
                                        laneCoordinator.awaitAllowed(SchedulingLane.P1)
                                        runCatching { detailRepository.assetDetail(targetId) }
                                            .onSuccess { neighbor ->
                                                recordPreloadTarget(neighbor)
                                                publishPreloadTargets()
                                            }
                                            .onFailure { /* 预载尽力而为：静默（错误不进 errorMessage） */ }
                                    }
                                }
                            }.awaitAll()
                        }
                    }
                }
            }
        }
        publishPreloadTargets()
    }

    private fun recordPreloadTarget(neighbor: AssetDetail) {
        rememberDims(neighbor)
        val isVideo = neighbor.mediaType == MediaKind.VIDEO
        val url = if (isVideo) neighbor.thumbUrl else neighbor.origUrl
        if (url != null) {
            preloadTargetsById[neighbor.id] = DetailPreloadTarget(
                assetId = neighbor.id,
                url = url,
                isVideo = isVideo,
                sizeBytes = neighbor.sizeBytes,
                dims = imageDimCache.dimsOf(neighbor.id),
                isAnimated = neighbor.mediaType == MediaKind.ANIMATED_IMAGE,
            )
        }
    }

    /** 按窗口序与当前自适应调度信号（内存水位 + EWMA 预估耗时 + 盘缓存开关）发布预热清单 */
    private fun publishPreloadTargets() {
        val snapshot = schedulingSignals.currentSnapshot()
        _uiState.value = _uiState.value.copy(
            preloadTargets = DetailPreloadPolicy.eligibleTargets(
                targets = preloadWindowOrder.mapNotNull(preloadTargetsById::get),
                heapUsedRatio = heapUsedRatioProvider(),
                memoryPressure = snapshot.memoryPressure,
                estimatedTransferSeconds = schedulingSignals::estimatedTransferSeconds,
                diskCacheEnabled = originalDiskCacheEnabled,
                isCurrentVideo = _uiState.value.asset?.mediaType == MediaKind.VIDEO,
            ),
        )
    }

    /** 服务端静图尺寸缺省时，由真正完成的原图解码补充会话内尺寸并释放原图 `Lane P0` 租约。 */
    fun onOriginalImageLoaded(width: Int, height: Int) {
        releaseOriginalImageP0()
        val id = assetId ?: return
        imageDimCache.put(id, ImageDims(width, height))
        publishPreloadTargets()
    }

    /** 详情落地后登记已知尺寸（预载策略超大图判定的数据源，进程级共享跨兄弟叠栈屏） */
    private fun rememberDims(detail: AssetDetail) {
        val w = detail.width
        val h = detail.height
        if (w != null && h != null && w > 0 && h > 0) {
            imageDimCache.put(detail.id, ImageDims(w, h))
        }
    }

    // ---------- 互动行 ----------

    /** 点赞 toggle：成功后用服务端权威值（LikeState）回填，不做本地猜测；成功处上报本地点赞
     *  变更指纹（I7，LikeMutationTracker——首页返回重拉的感知源，失败不上报） */
    fun toggleLike() {
        val id = assetId ?: return
        if (_uiState.value.likePending) return
        invalidateSwrRefresh()
        _uiState.value = _uiState.value.copy(likePending = true)
        viewModelScope.launch {
            runCatching { detailRepository.toggleLike(id) }
                .onSuccess { result ->
                    likeMutationTracker.onLikeMutated()
                    _uiState.value = _uiState.value.copy(
                        likePending = false,
                        asset = _uiState.value.asset?.copy(
                            likedToday = result.likedToday,
                            likeCount = result.likeCount,
                        ),
                    )
                }
                .onFailure {
                    _uiState.value = _uiState.value.copy(likePending = false, errorMessage = ERROR_LIKE)
                }
        }
    }

    /** 收藏显式设置：目标态 = 本地翻转（协议 PUT body 是显式布尔，非 toggle）；成功处上报
     *  本地收藏变更指纹（任务V V1，FavoriteMutationTracker——收藏页返回重拉的感知源，失败不上报） */
    fun toggleFavorite() {
        val id = assetId ?: return
        val current = _uiState.value.asset ?: return
        if (_uiState.value.favoritePending) return
        invalidateSwrRefresh()
        val target = !current.isFavorite
        _uiState.value = _uiState.value.copy(favoritePending = true)
        viewModelScope.launch {
            runCatching { detailRepository.setFavorite(id, target) }
                .onSuccess {
                    favoriteMutationTracker.onFavoriteMutated()
                    _uiState.value = _uiState.value.copy(
                        favoritePending = false,
                        asset = _uiState.value.asset?.copy(isFavorite = target),
                    )
                }
                .onFailure {
                    _uiState.value = _uiState.value.copy(favoritePending = false, errorMessage = ERROR_FAVORITE)
                }
        }
    }

    /** 关注 toggle（复用 [AuthorRepository.setFollowed]）：成功后更新对应作者行 followed */
    fun toggleFollow(authorId: String) {
        val author = _uiState.value.asset?.authors?.firstOrNull { it.id == authorId } ?: return
        if (_uiState.value.followPendingAuthorId != null) return
        invalidateSwrRefresh()
        val target = !author.followed
        _uiState.value = _uiState.value.copy(followPendingAuthorId = authorId)
        viewModelScope.launch {
            runCatching { authorRepository.setFollowed(authorId, target) }
                .onSuccess {
                    // 局部 val 持有当前 asset：StateFlow 值可被并发替换，不能依赖链式 smart cast
                    val current = _uiState.value.asset
                    _uiState.value = _uiState.value.copy(
                        followPendingAuthorId = null,
                        asset = current?.copy(
                            authors = current.authors.map {
                                if (it.id == authorId) it.copy(followed = target) else it
                            },
                        ),
                    )
                }
                .onFailure {
                    _uiState.value = _uiState.value.copy(
                        followPendingAuthorId = null,
                        errorMessage = ERROR_FOLLOW,
                    )
                }
        }
    }

    // ---------- 标签管理 ----------

    // 保留原 VM 接口，标签动作与本 VM 共用单一 StateFlow。
    fun openTagSheet() = tagEditor.openTagSheet()
    fun dismissTagSheet() = tagEditor.dismissTagSheet()
    fun toggleShowHiddenTags() = tagEditor.toggleShowHiddenTags()
    fun toggleTagSelection(tagId: String) = tagEditor.toggleTagSelection(tagId)
    fun unbindTag(tagId: String) {
        val current = _uiState.value
        if (assetId != null && current.asset != null && tagId !in current.unbindingTagIds) {
            invalidateSwrRefresh()
        }
        tagEditor.unbindTag(tagId)
    }
    fun createAndSelectTag(
        rawName: String,
        parentId: String? = null,
        onCreated: () -> Unit = {},
    ) = tagEditor.createAndSelectTag(rawName, parentId, onCreated)
    fun setTagHidden(tagId: String, hidden: Boolean) {
        invalidateSwrRefresh()
        tagEditor.setTagHidden(tagId, hidden)
    }
    fun updateTagMeta(
        tagId: String,
        name: String,
        parentId: String?,
        clearParent: Boolean,
        onUpdated: () -> Unit = {},
    ) {
        invalidateSwrRefresh()
        tagEditor.updateTagMeta(tagId, name, parentId, clearParent, onUpdated)
    }
    fun requestDeleteTag(tagId: String) = tagEditor.requestDeleteTag(tagId)
    fun hidePendingTag() {
        invalidateSwrRefresh()
        tagEditor.hidePendingTag()
    }
    fun confirmDeleteTagWithPolicy(policy: media.qimeng.app.core.model.TagDeleteChildPolicy) {
        invalidateSwrRefresh()
        tagEditor.confirmDeleteTagWithPolicy(policy)
    }
    fun dismissPendingTagDelete() = tagEditor.dismissPendingTagDelete()
    fun saveTags() {
        if (assetId != null && !_uiState.value.savingTags) {
            invalidateSwrRefresh()
        }
        tagEditor.saveTags()
    }

    // ---------- 播放进度上报（3d） ----------

    /** 起播回调（VideoStage onIsPlayingChanged(true) 驱动）：play 打点一次 + 进入 `VIDEO_PLAYING` / `Lane P0` 抢占保护。 */
    fun onPlaybackStarted() {
        analyticsReporter?.onPlayStarted()
        acquireVideoP0()
    }

    /**
     * 播放进度 tick（VideoStage 播放中 1s 轮询喂入）：先 observe 覆盖最新位置，再问节流
     * 策略是否放行——放行即 PUT progress（服务端只存最新值；窗口内被吞的中间 tick 由
     * 「最新值覆盖」语义自然丢弃，不丢最近位置）。
     */
    fun onPositionChanged(positionSeconds: Double) {
        progressThrottle.observe(positionSeconds)
        consumeAndReportProgress()
    }

    /**
     * 立即补报（暂停/离开：Screen onPause、onDispose 与 onCleared 兜底）：
     * force 下次消费必放行，用策略内保留的最新位置发一次。
     */
    fun flushProgressNow() {
        progressThrottle.force()
        consumeAndReportProgress()
    }

    private fun consumeAndReportProgress() {
        val id = assetId ?: return
        val position = progressThrottle.consumeReportable() ?: return
        viewModelScope.launch {
            runCatching { detailRepository.reportProgress(id, position) }
                .onFailure { /* 上报尽力而为：失败静默（服务端只存最新值，下一心跳/补报自然覆盖） */ }
        }
    }

    // ---------- Screen 生命周期接线（3d；由 DetailScreen DisposableEffect 驱动） ----------

    /** 进后台/切走（ON_PAUSE）：dwell flush + 进度 force 补报 + 立即冲刷待传事件 + 释放当前详情页 P0/交互租约。 */
    fun onScreenPaused() {
        flushPendingOnEnqueue.set(true)
        analyticsReporter?.onPaused()
        flushProgressNow()
        detailRepository.flushViewEvents()
        releaseAllSchedulingResources()
    }

    /** 回前台（ON_RESUME）：dwell 开新段并恢复当前页交互态。 */
    fun onScreenResumed() {
        flushPendingOnEnqueue.set(false)
        analyticsReporter?.onResumed()
        _uiState.value.asset?.let(::updateInteractionForLoadedAsset)
    }

    /**
     * 舞台组合离场（onDispose；Navigation Compose 中先于 VM onCleared，此时 viewModelScope
     * 仍存活，补报可送达）：dwell leave flush + 进度 force 补报 + 立即冲刷待传行为事件 + 释放交互与 P0 租约。
     */
    fun onScreenDisposed() {
        flushPendingOnEnqueue.set(true)
        analyticsReporter?.onDetailLeft()
        flushProgressNow()
        detailRepository.flushViewEvents()
        releaseAllSchedulingResources()
    }

    override fun onCleared() {
        analyticsReporter?.destroy()
        releaseAllSchedulingResources()
        super.onCleared()
    }

    private fun acquireDetailLoadP0(): LaneHandle {
        val handle = laneCoordinator.beginLane(SchedulingLane.P0)
        synchronized(scheduleLock) {
            detailLoadP0Handle?.close()
            detailLoadP0Handle = handle
        }
        return handle
    }

    private fun releaseDetailLoadP0(handle: LaneHandle) {
        synchronized(scheduleLock) {
            if (detailLoadP0Handle === handle) {
                detailLoadP0Handle = null
            }
        }
        handle.close()
    }

    private fun acquireOriginalImageP0() {
        val handle = laneCoordinator.beginLane(SchedulingLane.P0)
        synchronized(scheduleLock) {
            originalImageP0Handle?.close()
            originalImageP0Handle = handle
        }
        schedulingSignals.beginInteraction(interactionScopeKey, InteractionState.DETAIL_IMAGE)
    }

    private fun releaseOriginalImageP0() {
        val toClose = synchronized(scheduleLock) {
            originalImageP0Handle.also { originalImageP0Handle = null }
        }
        toClose?.close()
    }

    private fun acquireVideoP0() {
        val alreadyActive = synchronized(scheduleLock) { videoPlaybackActive && videoP0Handle != null }
        if (alreadyActive) return
        val handle = laneCoordinator.beginLane(SchedulingLane.P0)
        synchronized(scheduleLock) {
            videoPlaybackActive = true
            videoP0Handle?.close()
            videoP0Handle = handle
        }
        schedulingSignals.beginInteraction(interactionScopeKey, InteractionState.VIDEO_PLAYING)
    }

    private fun updateInteractionForLoadedAsset(detail: AssetDetail) {
        val playing = synchronized(scheduleLock) { videoPlaybackActive }
        val state = when {
            playing -> InteractionState.VIDEO_PLAYING
            detail.mediaType == MediaKind.VIDEO -> InteractionState.BROWSING
            else -> InteractionState.DETAIL_IMAGE
        }
        schedulingSignals.beginInteraction(interactionScopeKey, state)
    }

    private fun releaseAllSchedulingResources() {
        val handles = synchronized(scheduleLock) {
            videoPlaybackActive = false
            listOfNotNull(
                detailLoadP0Handle.also { detailLoadP0Handle = null },
                originalImageP0Handle.also { originalImageP0Handle = null },
                videoP0Handle.also { videoP0Handle = null },
            )
        }
        handles.forEach(LaneHandle::close)
        schedulingSignals.endInteraction(interactionScopeKey)
    }

    // ---------- 时间轴标签（服务端已退役；保留空态兼容接口避免触碰冻结播放器壳层） ----------

    fun addTimelineTag(timeMillis: Long, name: String) = Unit

    fun deleteTimelineTag(tagId: String) = Unit

    // ---------- 文件操作（任务G G1b：POST /move + DELETE=回收站） ----------

    /** 打开整理弹窗（预填值来自当前 asset 的 directory/fileName，弹窗条件挂载即复位） */
    fun openMoveSheet() {
        if (_uiState.value.asset == null || _uiState.value.fileOpsPending) return
        _uiState.value = _uiState.value.copy(moveSheetOpen = true, moveError = null)
    }

    fun dismissMoveSheet() {
        if (_uiState.value.fileOpsPending) return // 请求在途不许关（防丢结果上下文）
        _uiState.value = _uiState.value.copy(moveSheetOpen = false, moveError = null)
    }

    /** 打开删除确认弹窗（danger 二次确认，文案在弹窗内明示回收站语义） */
    fun openDeleteConfirm() {
        if (_uiState.value.asset == null || _uiState.value.fileOpsPending) return
        _uiState.value = _uiState.value.copy(deleteConfirmOpen = true)
    }

    fun dismissDeleteConfirm() {
        if (_uiState.value.fileOpsPending) return
        _uiState.value = _uiState.value.copy(deleteConfirmOpen = false)
    }

    /**
     * 整理提交（POST /assets/{id}/move：改名 = 原目录 + 新名；移动 = 新目录 + 原名）。
     * 成功：关弹窗 + 重拉详情（directory/fileName 落新值，orig/thumb 签名直链随新路径刷新），
     * [onMoved] 回调交 UI 层做 toast（Web toast.success 同语义；VM 不触 Android 资源）。
     * 失败：弹窗保持打开 + 弹窗内失败文案（409 同名 → 领域文案；其余 → 通用 + 透传 message）。
     *
     * @param moved/moved & renamed 由 UI 侧（弹窗输入态）判定的变化维度，仅用于 toast 文案分流
     */
    fun moveAsset(targetDir: String, newName: String?, onMoved: (moved: Boolean, renamed: Boolean) -> Unit) {
        val id = assetId ?: return
        val current = _uiState.value
        if (current.fileOpsPending) return
        val asset = current.asset ?: return
        invalidateSwrRefresh()
        _uiState.value = current.copy(fileOpsPending = true, moveError = null)
        viewModelScope.launch {
            runCatching { detailRepository.moveAsset(id, targetDir, newName) }
                .onSuccess {
                    _uiState.value = _uiState.value.copy(
                        fileOpsPending = false,
                        moveSheetOpen = false,
                        moveError = null,
                    )
                    onMoved(targetDir != (asset.directory ?: ""), newName != null)
                    reloadAssetOnly()
                }
                .onFailure { error ->
                    val message = if (error is MoveConflictException) {
                        ERROR_MOVE_CONFLICT
                    } else {
                        "$ERROR_MOVE_FAILED${error.message.orEmpty()}"
                    }
                    _uiState.value = _uiState.value.copy(fileOpsPending = false, moveError = message)
                }
        }
    }

    /**
     * 删除提交（DELETE = 移入回收站，铁律 4；浏览/点赞等记录保留）。
     * 成功：[onDeleted] 回调交 UI 层做 toast + onBack() 离开已删资产（Web navigate(-1)
     * 同收尾；VM 不做导航）。失败：关弹窗 + errorMessage 横幅（弹窗已关，横幅可见）。
     */
    fun deleteAsset(onDeleted: () -> Unit) {
        val id = assetId ?: return
        val current = _uiState.value
        if (current.fileOpsPending) return
        invalidateSwrRefresh()
        _uiState.value = current.copy(fileOpsPending = true)
        viewModelScope.launch {
            runCatching { detailRepository.deleteAsset(id) }
                .onSuccess {
                    _uiState.value = _uiState.value.copy(fileOpsPending = false, deleteConfirmOpen = false)
                    onDeleted()
                }
                .onFailure {
                    _uiState.value = _uiState.value.copy(
                        fileOpsPending = false,
                        deleteConfirmOpen = false,
                        errorMessage = ERROR_DELETE_ASSET,
                    )
                }
        }
    }

    companion object {
        // 错误文案（中文含操作名；与列表族共享的 LIST_LOAD_FAILED_MESSAGE（core:model 单源）同为
        // 状态层文案——不进 res，测试直接断言；本文件文案为详情页专用故留在本地）
        private const val ERROR_MISSING_ASSET = "缺少资产参数，无法打开详情"
        private const val ERROR_LOAD_DETAIL = "详情加载失败，请重试"
        private const val ERROR_LIKE = "点赞操作失败，请重试"
        private const val ERROR_FAVORITE = "收藏操作失败，请重试"
        private const val ERROR_FOLLOW = "关注操作失败，请重试"

        // 文件操作文案（任务G G1b；中文含操作名。服务端 409 同名是可预期输入，
        // 给专门文案而非笼统失败——TagNameConflictException 分流同范式）
        private const val ERROR_MOVE_CONFLICT = "目标位置已有同名文件，请换个名字或目录"
        private const val ERROR_MOVE_FAILED = "整理失败："
        private const val ERROR_DELETE_ASSET = "移入回收站失败，请重试"

        /**
         * 文件身份等待上限（毫秒，ADR-0037）。为什么等：open 事件在详情加载完成前产生，
         * 跨库兜底重映射需要事件产生时的文件身份（fileName/relPath），只有详情就绪才可得。
         * 为什么有界：打点尽力而为——详情加载失败/超时（无身份）时按 '' 入队=旧行为，
         * 绝不因等身份而阻塞或拖死打点（10s = 详情加载的宽裕上界；超时即放弃身份）。
         */
        internal const val EVENT_IDENTITY_WAIT_MS = 10_000L
    }
}
