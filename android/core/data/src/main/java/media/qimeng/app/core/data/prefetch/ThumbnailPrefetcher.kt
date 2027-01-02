package media.qimeng.app.core.data.prefetch

import android.content.Context
import android.net.ConnectivityManager
import android.net.Network
import android.net.NetworkCapabilities
import android.util.Log
import coil3.ImageLoader
import coil3.annotation.ExperimentalCoilApi
import coil3.decode.BlackholeDecoder
import coil3.disk.DiskCache
import coil3.request.CachePolicy
import coil3.request.ImageRequest
import dagger.hilt.android.qualifiers.ApplicationContext
import java.util.concurrent.atomic.AtomicInteger
import java.util.concurrent.atomic.AtomicLong
import javax.inject.Inject
import javax.inject.Singleton
import kotlin.coroutines.resume
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Job
import kotlinx.coroutines.coroutineScope
import kotlinx.coroutines.delay
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.flow.asStateFlow
import kotlinx.coroutines.flow.first
import kotlinx.coroutines.launch
import kotlinx.coroutines.suspendCancellableCoroutine
import kotlinx.coroutines.sync.Mutex
import kotlinx.coroutines.sync.withLock
import media.qimeng.app.core.data.coil.LOG_TAG
import media.qimeng.app.core.data.repository.AuthRepository
import media.qimeng.app.core.data.repository.LibraryRevisionRepository
import media.qimeng.app.core.data.repository.LibraryRevisionSnapshot
import media.qimeng.app.core.data.repository.MediaRepository
import media.qimeng.app.core.network.ServerReadinessProbe
import media.qimeng.app.core.network.di.ApplicationScope

/** 预取轮状态（缩略图缓存页「预取」区块渲染源；done/total 按「本轮已处理/本轮总数」计）。 */
sealed interface PrefetchUiState {

    /** 空闲（未开始，或上一轮被登出/手动停止复位） */
    data object Idle : PrefetchUiState

    /** 进行中：本轮已处理 done / 本轮总数 total */
    data class Running(val done: Int, val total: Int) : PrefetchUiState

    /** 自动触发遇计费网络（且非本机回环地址）：挂起等待网络变化后自动继续 */
    data object WaitingNetwork : PrefetchUiState

    /** 本轮完成（done=total=本轮处理的缩略图数；空库为 0/0） */
    data class Done(val done: Int, val total: Int) : PrefetchUiState

    /**
     * 库修订号未变：整轮跳过（2026-09-30 revision 跳过批）——未拉全量列表也未下载，
     * 缓存已是最新。独立终态不复用 Done(0,0)：那是「空库轮」的既有语义，混叠会让
     * 收集者无法区分「没东西可预取」与「无需预取」。
     */
    data object Skipped : PrefetchUiState

    /** 失败（[reason] 为中文前缀 + 简要原因，供界面直显） */
    data class Failed(val reason: String) : PrefetchUiState
}

/**
 * 预取状态观察端口（2026-09-19 批S4）：预取自本批起是**纯默认自动行为**（登录后
 * 自动一轮，无手动启停——用户拍板「不需要手动按钮」），外界只读状态、无法干预；
 * 缩略图缓存页经本端口透出进度。独立成接口：VM 只依赖只读面（铁律 7 + 可测性），
 * 不持有预取器的控制柄。
 */
interface ThumbnailPrefetchMonitor {

    /** 预取轮状态流（只读） */
    val state: StateFlow<PrefetchUiState>
}

/**
 * 预取避让端口（问题B 下拉刷新响应慢修复，2026-09-28）：列表页下拉刷新开始时调用
 * [pauseForForegroundRefresh]，预取循环在避让窗口内暂停下载、把带宽让给刷新请求。
 */
interface ThumbnailPrefetchThrottle {

    /** 前台刷新开始时调用：预取在窗口内让路（幂等，可重复调用续期） */
    fun pauseForForegroundRefresh()
}

/**
 * 全库缩略图预取器（`P6.5-4a` 升级）：
 * - 冷启动延迟 [COLD_START_IDLE_DELAY_MS]（4s），待首屏列表与界面稳定后再启动 revision 检查与盘扫；
 * - 严格跑在 `Lane P3` 下：遇到 `P0` 原图/视频点播、`P1`/`P2` 活动、用户浏览/Fling 或内存水位上升时自动挂起让路；
 * - 按 `Lane P3` 实时并发上限（FAST 4 / MEDIUM 2 / SLOW 1）从共享游标取活，不丢项；
 * - 单条预取先过 [PrefetchDiskProbe] 短路，未缓存条目使用 `BlackholeDecoder.Factory()` 仅落盘不触发 Bitmap 空解码。
 */
@Singleton
class ThumbnailPrefetcher internal constructor(
    private val mediaRepository: MediaRepository,
    private val authRepository: AuthRepository,
    private val revisionRepository: LibraryRevisionRepository,
    private val revisionStore: PrefetchRevisionStore,
    private val readinessProbe: ServerReadinessProbe,
    private val laneCoordinator: SchedulingLaneCoordinator,
    private val appScope: CoroutineScope,
    private val diskCacheProvider: () -> DiskCache,
    private val prefetchUrl: suspend (String) -> Unit,
    private val isMeteredNetworkProvider: () -> Boolean,
    private val networkChangeAwaiter: suspend () -> Unit,
    private val coldStartDelayMs: Long = COLD_START_IDLE_DELAY_MS,
    private val clockMs: () -> Long = System::currentTimeMillis,
) : ThumbnailPrefetchMonitor, ThumbnailPrefetchThrottle {

    @Inject
    constructor(
        @ApplicationContext context: Context,
        imageLoader: ImageLoader,
        mediaRepository: MediaRepository,
        authRepository: AuthRepository,
        revisionRepository: LibraryRevisionRepository,
        revisionStore: PrefetchRevisionStore,
        readinessProbe: ServerReadinessProbe,
        laneCoordinator: SchedulingLaneCoordinator,
        @ApplicationScope appScope: CoroutineScope,
        diskCache: dagger.Lazy<DiskCache>,
    ) : this(
        mediaRepository = mediaRepository,
        authRepository = authRepository,
        revisionRepository = revisionRepository,
        revisionStore = revisionStore,
        readinessProbe = readinessProbe,
        laneCoordinator = laneCoordinator,
        appScope = appScope,
        diskCacheProvider = { diskCache.get() },
        prefetchUrl = { url -> executeDiskOnlyPrefetch(context, imageLoader, url) },
        isMeteredNetworkProvider = {
            context.getSystemService(ConnectivityManager::class.java)?.isActiveNetworkMetered == true
        },
        networkChangeAwaiter = { awaitDefaultNetworkChange(context) },
    )

    private val _state = MutableStateFlow<PrefetchUiState>(PrefetchUiState.Idle)

    /** 预取轮状态流（缩略图缓存页收集渲染；[ThumbnailPrefetchMonitor] 只读面实现） */
    override val state: StateFlow<PrefetchUiState> = _state.asStateFlow()

    /** 前台刷新避让窗口截止时间（EpochMs；0=无避让）。 */
    private val refreshPausedUntilMs = AtomicLong(0L)

    /** 前台刷新避让（问题B，2026-09-28）：续一个有界避让窗口，预取循环到期自愈恢复 */
    override fun pauseForForegroundRefresh() {
        refreshPausedUntilMs.set(clockMs() + PREFETCH_REFRESH_YIELD_WINDOW_MS)
    }

    /** 启停转换互斥（防「登出取消」与「重入启动」竞态开出两轮） */
    private val transitionMutex = Mutex()

    /** 进行中的一轮；null = 空闲。单飞语义：同一时刻至多一轮。 */
    private var roundJob: Job? = null

    /** App 启动接线：观察登录态，冷启动或登录后自动延迟启动一轮预取，登出立即取消。 */
    fun onAppCreate() {
        appScope.launch {
            authRepository.isLoggedIn.collect { loggedIn ->
                transitionMutex.withLock {
                    if (loggedIn) startRoundLocked() else cancelRoundLocked()
                }
            }
        }
    }

    /** 持锁调用。单飞：已有一轮在跑则复用不叠加。 */
    private fun startRoundLocked() {
        if (roundJob?.isActive == true) return
        roundJob = appScope.launch { runRound() }
    }

    /** 持锁调用。只取消不改状态——取消后的复位统一在 [runRound] 的取消收口处做。 */
    private fun cancelRoundLocked() {
        roundJob?.cancel()
        roundJob = null
    }

    private suspend fun runRound() {
        try {
            // 冷启动延迟 4s（根因 #9 修复）：让首屏推荐流/筛选/用户首点击先行完成，不抢冷启资源
            if (coldStartDelayMs > 0L) {
                delay(coldStartDelayMs)
            }
            readinessProbe.awaitReady()
            awaitUsableNetworkForAutoStart()
            // 等待进入空闲态且无高优通道（P0/P1/P2）与内存吃紧再开始盘扫与列表拉取
            laneCoordinator.awaitAllowed(SchedulingLane.P3)
            _state.value = PrefetchUiState.Running(done = 0, total = 0)

            val revisionSnapshot = revisionRepository.revision()
            val serverRevision = revisionSnapshot?.revision
            val serverKey = authRepository.serverUrl.first()
            val lastDoneRecord = readLastDoneRecord()
            if (PrefetchRevisionGate.decide(
                    serverRevision,
                    lastDoneRecord,
                    serverKey,
                    revisionSnapshot?.thumbnailVersion.orEmpty(),
                ) == PrefetchRoundDecision.SKIP
            ) {
                val sample = readStoredSample()
                if (sample.isEmpty()) {
                    Log.i(LOG_TAG, "库修订号未变 revision=$serverRevision（无抽样可核对），本轮跳过全量拉取")
                    _state.value = PrefetchUiState.Skipped
                    return
                }
                val probe = PrefetchDiskProbe(diskCacheProvider())
                val missing = sample.count { !probe.isDiskCached(it) }
                if (PrefetchSampleGate.shouldDowngradeToFull(sample.size, missing)) {
                    Log.w(LOG_TAG, "抽样核对 缺失 $missing/${sample.size} 达阈值，降级全量补拉")
                } else {
                    Log.i(
                        LOG_TAG,
                        "库修订号未变 revision=$serverRevision 抽样 ${sample.size - missing}/${sample.size} 在缓存，本轮跳过全量拉取",
                    )
                    _state.value = PrefetchUiState.Skipped
                    return
                }
            }

            // 再次确认 P3 未在 revision 期间被高优任务抢占
            laneCoordinator.awaitAllowed(SchedulingLane.P3)
            val urls = mediaRepository.allThumbUrls()
            val total = urls.size
            if (total == 0) {
                recordRound(revisionSnapshot, serverKey, urls)
                _state.value = PrefetchUiState.Done(done = 0, total = 0)
                return
            }

            val processed = AtomicInteger(0)
            val diskHits = AtomicInteger(0)
            val nextIndex = AtomicInteger(0)
            val finishedSignal = MutableStateFlow(false)
            val probe = PrefetchDiskProbe(diskCacheProvider())
            coroutineScope {
                repeat(MAX_PREFETCH_WORKERS) { workerIndex ->
                    launch {
                        while (true) {
                            while (clockMs() < refreshPausedUntilMs.get()) {
                                delay(PREFETCH_REFRESH_YIELD_POLL_MS)
                            }
                            laneCoordinator.awaitWorkerSlot(
                                lane = SchedulingLane.P3,
                                workerIndex = workerIndex,
                                stopSignal = finishedSignal,
                            )
                            val index = nextIndex.getAndIncrement()
                            if (index >= total) {
                                finishedSignal.value = true
                                break
                            }
                            val url = urls[index]
                            if (probe.isDiskCached(url)) {
                                diskHits.incrementAndGet()
                            } else {
                                prefetchUrl(url)
                            }
                            _state.value = PrefetchUiState.Running(
                                done = processed.incrementAndGet(),
                                total = total,
                            )
                        }
                    }
                }
            }
            Log.i(
                LOG_TAG,
                "预取轮完成 total=$total 磁盘命中=${diskHits.get()} 网络下载=${total - diskHits.get()}",
            )
            recordRound(revisionSnapshot, serverKey, urls)
            _state.value = PrefetchUiState.Done(done = total, total = total)
        } catch (e: CancellationException) {
            _state.value = PrefetchUiState.Idle
            throw e
        } catch (e: Exception) {
            _state.value = PrefetchUiState.Failed(reason = describeFailure(e))
        }
    }

    private suspend fun readLastDoneRecord(): PrefetchRevisionRecord? = try {
        revisionStore.lastDone()
    } catch (e: CancellationException) {
        throw e
    } catch (e: Exception) {
        Log.w(LOG_TAG, "预取修订号记录读取失败，按无记录降级全量", e)
        null
    }

    private suspend fun readStoredSample(): Set<String> = try {
        revisionStore.storedSample()
    } catch (e: CancellationException) {
        throw e
    } catch (e: Exception) {
        Log.w(LOG_TAG, "预取抽样样本读取失败，按空样本维持跳过", e)
        emptySet()
    }

    private suspend fun recordRound(snapshot: LibraryRevisionSnapshot?, serverKey: String, urls: List<String>) {
        if (snapshot == null) return
        try {
            revisionStore.setLastDone(
                PrefetchRevisionRecord(
                    serverKey = serverKey,
                    revision = snapshot.revision,
                    thumbnailVersion = snapshot.thumbnailVersion,
                ),
                PrefetchSampleGate.pickSample(urls),
            )
        } catch (e: CancellationException) {
            throw e
        } catch (e: Exception) {
            Log.w(LOG_TAG, "预取修订号写回失败（下轮降级全量重拉）", e)
        }
    }

    private suspend fun awaitUsableNetworkForAutoStart() {
        while (isMeteredNetworkProvider()) {
            _state.value = PrefetchUiState.WaitingNetwork
            networkChangeAwaiter()
        }
    }

    private fun describeFailure(e: Exception): String {
        val detail = e.message?.takeIf { it.isNotBlank() } ?: e.javaClass.simpleName
        return "预取失败：$detail"
    }

    internal companion object {
        /** 冷启延迟（毫秒）：推迟 4s 等待首页首屏、facets 与初始交互完成，不与冷启抢资源。 */
        const val COLD_START_IDLE_DELAY_MS = 4_000L

        /** 最大并发 worker 槽位（实际活跃数随 Lane P3 带宽等级 1/2/4 动态伸缩）。 */
        const val MAX_PREFETCH_WORKERS = SchedulingLaneCoordinator.P3_FAST_CONCURRENCY

        /** ConnectivityManager 不可得时的兜底轮询周期（毫秒）。 */
        const val NETWORK_POLL_FALLBACK_MS = 30_000L

        /** 前台刷新避让窗口时长（毫秒）。 */
        const val PREFETCH_REFRESH_YIELD_WINDOW_MS = 15_000L

        /** 避让窗口内的预取复查周期（毫秒）。 */
        const val PREFETCH_REFRESH_YIELD_POLL_MS = 1_000L

        /**
         * 仅落盘预取：关闭内存缓存写入并装配 `BlackholeDecoder`，避免无 target 请求在 CPU/Native 堆
         * 空解码整张缩略图再立即丢弃（Coil 3 官方推荐的纯落盘预载形态）。
         */
        @OptIn(ExperimentalCoilApi::class)
        private suspend fun executeDiskOnlyPrefetch(
            context: Context,
            imageLoader: ImageLoader,
            url: String,
        ) {
            val request = ImageRequest.Builder(context)
                .data(url)
                .memoryCachePolicy(CachePolicy.DISABLED)
                .decoderFactory(BlackholeDecoder.Factory())
                .build()
            imageLoader.execute(request)
        }

        /**
         * 可在纯 JVM 单测中直接验证的等待原语：
         * - 仅当 `NET_CAPABILITY_NOT_METERED` 为 true 时触发完成；
         * - 在恢复协程前以 [AtomicBoolean] 原子确保注销回调至多一次，彻底杜绝蜂窝网下
         *   `registerDefaultNetworkCallback` 立即回调导致的泄漏与 `TooManyRequestsException` 空转。
         */
        internal suspend fun awaitUnmeteredTransition(
            register: (onCapabilitiesChanged: (hasNotMetered: Boolean) -> Unit) -> (() -> Unit)?,
        ): Boolean = suspendCancellableCoroutine { continuation ->
            val completed = java.util.concurrent.atomic.AtomicBoolean(false)
            val unregisterRef = java.util.concurrent.atomic.AtomicReference<(() -> Unit)?>(null)
            val cleanup = {
                unregisterRef.getAndSet(null)?.let { runCatching { it() } }
                Unit
            }
            val unregister = register { hasNotMetered ->
                if (!hasNotMetered) return@register
                if (completed.compareAndSet(false, true)) {
                    cleanup()
                    if (continuation.isActive) continuation.resume(true)
                }
            }
            if (unregister == null) {
                if (completed.compareAndSet(false, true) && continuation.isActive) {
                    continuation.resume(false)
                }
                return@suspendCancellableCoroutine
            }
            // 先原子发布注销句柄再检查 completed，杜绝 ConnectivityThread 回调落在两步之间导致泄漏。
            unregisterRef.set(unregister)
            if (completed.get()) {
                cleanup()
                return@suspendCancellableCoroutine
            }
            continuation.invokeOnCancellation {
                if (completed.compareAndSet(false, true)) {
                    cleanup()
                }
            }
        }

        private suspend fun awaitDefaultNetworkChange(context: Context) {
            val cm = context.getSystemService(ConnectivityManager::class.java)
            if (cm == null) {
                delay(NETWORK_POLL_FALLBACK_MS)
                return
            }
            val registered = awaitUnmeteredTransition { onCapabilitiesChanged ->
                val callback = object : ConnectivityManager.NetworkCallback() {
                    override fun onCapabilitiesChanged(network: Network, capabilities: NetworkCapabilities) {
                        onCapabilitiesChanged(
                            capabilities.hasCapability(NetworkCapabilities.NET_CAPABILITY_NOT_METERED),
                        )
                    }
                }
                val ok = runCatching {
                    cm.registerDefaultNetworkCallback(callback)
                    true
                }.getOrDefault(false)
                if (!ok) {
                    null
                } else {
                    { runCatching { cm.unregisterNetworkCallback(callback) } }
                }
            }
            if (!registered) delay(NETWORK_POLL_FALLBACK_MS)
        }
    }
}
