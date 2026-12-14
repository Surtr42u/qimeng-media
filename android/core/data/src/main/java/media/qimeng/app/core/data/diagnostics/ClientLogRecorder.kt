package media.qimeng.app.core.data.diagnostics

import android.os.SystemClock
import android.util.Log
import androidx.annotation.VisibleForTesting
import java.io.IOException
import java.util.UUID
import javax.inject.Inject
import javax.inject.Singleton
import kotlin.coroutines.CoroutineContext
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.Job
import kotlinx.coroutines.SupervisorJob
import kotlinx.coroutines.delay
import kotlinx.coroutines.launch
import kotlinx.coroutines.runBlocking
import kotlinx.coroutines.sync.Mutex
import kotlinx.coroutines.sync.withLock
import kotlinx.coroutines.withContext
import kotlinx.coroutines.withTimeoutOrNull
import media.qimeng.app.core.data.repository.BusinessApiFactory
import media.qimeng.sdk.infrastructure.ClientException
import media.qimeng.sdk.infrastructure.ResponseType

/**
 * 客户端异常与诊断面包屑上报通道（POST /api/v1/client-logs；协议 openapi ClientLogBatch）。
 *
 * 持久化与重试策略（`OBS-3`）：
 * - 每次 `record(...)` 在调用线程完成轻量脱敏、`eventId` 与设备/网络/播放上下文快照封装，
 *   再经 `scope`（`Dispatchers.IO` + 串行锁）异步落盘（[ClientLogStore]，上限 500 条 / 512 KiB，超限丢最旧）
 *   并调度 flush；
 * - 队列满 [FLUSH_BATCH_THRESHOLD] 条立即 flush，否则 [FLUSH_INTERVAL_MS] 定时 flush；
 * - 网络错误 / 5xx / 未登录等瞬态失败保留磁盘条目并按 30s → 60s → 5m 单调时钟指数退避，同时在
 *   `ON_START` 回前台时补传；仅 HTTP `400` 格式拒收丢弃坏批防死循环；`204` 成功后移除已发条目，
 *   服务端依赖 `eventId` 实现重复上报幂等；
 * - 崩溃路径专用入口 [recordSync] 同步落盘后由 [flushBlockingOnCrash] 启后台线程限时 `<= 1.5s` 尽力补发。
 */
@Singleton
class ClientLogRecorder internal constructor(
    private val sender: ClientLogSender,
    private val store: ClientLogStore,
    private val deviceContext: DiagnosticDeviceContext,
    private val playerBreadcrumbs: PlayerBreadcrumbTracker?,
    scopeCoroutineContext: CoroutineContext,
    private val clockMs: () -> Long,
    private val monotonicClockMs: () -> Long = clockMs,
    private val uuidProvider: () -> String,
) {
    @Inject
    constructor(
        sender: ClientLogSender,
        store: ClientLogStore,
        deviceContext: DiagnosticDeviceContext,
        playerBreadcrumbs: PlayerBreadcrumbTracker,
    ) : this(
        sender = sender,
        store = store,
        deviceContext = deviceContext,
        playerBreadcrumbs = playerBreadcrumbs,
        scopeCoroutineContext = Dispatchers.IO,
        clockMs = System::currentTimeMillis,
        monotonicClockMs = SystemClock::elapsedRealtime,
        uuidProvider = { UUID.randomUUID().toString() },
    )

    /** 兼容纯内存单测构造（无磁盘 store）。 */
    constructor(sender: ClientLogSender) : this(
        sender = sender,
        store = InMemoryClientLogStore(QUEUE_CAPACITY),
        deviceContext = DiagnosticDeviceContext.EMPTY,
        playerBreadcrumbs = null,
        scopeCoroutineContext = Dispatchers.IO,
        clockMs = System::currentTimeMillis,
        monotonicClockMs = { System.nanoTime() / NANOS_PER_MILLI },
        uuidProvider = { UUID.randomUUID().toString() },
    )

    /** 兼容既有两参测试构造（注入测试协程上下文）。 */
    constructor(sender: ClientLogSender, scopeCoroutineContext: CoroutineContext) : this(
        sender = sender,
        store = InMemoryClientLogStore(QUEUE_CAPACITY),
        deviceContext = DiagnosticDeviceContext.EMPTY,
        playerBreadcrumbs = null,
        scopeCoroutineContext = scopeCoroutineContext,
        clockMs = System::currentTimeMillis,
        monotonicClockMs = { System.nanoTime() / NANOS_PER_MILLI },
        uuidProvider = { UUID.randomUUID().toString() },
    )

    /** 异步落盘与 flush 调度专用；崩溃同步落盘（recordSync）与补发（flushBlockingOnCrash）不依赖它。 */
    private val scope: CoroutineScope = CoroutineScope(SupervisorJob() + scopeCoroutineContext)
    private val writeMutex = Mutex()
    private val flushMutex = Mutex()

    private val lock = Any()
    private var timerArmed = false
    private var timerJob: Job? = null
    private var consecutiveFailures = 0
    private var nextRetryAtMs = 0L

    /**
     * 记一条异常或诊断面包屑（入口全 try-catch：上报器自身异常绝不外抛）。
     * 调用线程仅完成轻量脱敏与上下文快照封装，磁盘写入与 flush 调度均交由 [scope] 异步执行，
     * 避免主线程同步全量重写 JSON + `fd.sync()`。
     */
    fun record(
        level: ClientLogLevel,
        message: String,
        stack: String? = null,
        page: String? = null,
        category: String? = CATEGORY_GENERAL,
        playerState: String? = null,
    ) {
        try {
            val entry = buildEntry(level, message, stack, page, category, playerState)
            scope.launch {
                runCatching {
                    val hint = writeMutex.withLock { appendEntryLocked(entry) }
                    when (hint) {
                        FlushHint.NOW -> flushNow()
                        FlushHint.LATER -> armTimer(FLUSH_INTERVAL_MS)
                        FlushHint.IDLE -> Unit
                    }
                }.onFailure { err ->
                    Log.w(LOG_TAG, "async record failed (swallowed): ${err.message}")
                }
            }
        } catch (ignored: Throwable) {
            Log.w(LOG_TAG, "record failed (swallowed): ${ignored.message}")
        }
    }

    /**
     * 崩溃处理器专用同步落盘入口：在调用线程同步完成脱敏封装与 [ClientLogStore.append]，
     * 确保进程终止前条目已完整落盘，随后配合 [flushBlockingOnCrash] 限时补发。
     */
    fun recordSync(
        level: ClientLogLevel,
        message: String,
        stack: String? = null,
        page: String? = null,
        category: String? = CATEGORY_GENERAL,
        playerState: String? = null,
    ) {
        try {
            val entry = buildEntry(level, message, stack, page, category, playerState)
            synchronized(lock) {
                store.append(entry)
            }
        } catch (ignored: Throwable) {
            Log.w(LOG_TAG, "recordSync failed (swallowed): ${ignored.message}")
        }
    }

    /** 回前台/启动补传入口（DiagnosticsBootstrapper ON_START 调用）：忽略退避立即尝试补传。 */
    fun flushAsync() {
        scope.launch { runCatching { flushNow(ignoreBackoff = true) } }
    }

    /**
     * 崩溃路径专用：前置 [recordSync] 已同步落盘保证断网/重启 100% 不丢；
     * 本处再起后台守护线程同步补发并限时等待 `<= 1.5s`，超时或失败即交还系统流程。
     */
    fun flushBlockingOnCrash() {
        try {
            if (store.size() == 0) return
            val worker = Thread(
                {
                    runBlocking {
                        runCatching {
                            withTimeoutOrNull(CRASH_FLUSH_JOIN_MS) {
                                flushNow(ignoreBackoff = true)
                            }
                        }
                    }
                },
                "qimeng-crash-log-flush",
            ).apply { isDaemon = true }
            worker.start()
            worker.join(CRASH_FLUSH_JOIN_MS)
        } catch (ignored: Throwable) {
            Log.w(LOG_TAG, "crash flush failed (swallowed): ${ignored.message}")
        }
    }

    /** 同步脱敏 + 补齐上下文 + 生成 eventId + 立即落盘；返回 flush 触发分档（纯同步测试锚点）。 */
    @VisibleForTesting
    internal fun submit(
        level: ClientLogLevel,
        message: String,
        stack: String?,
        page: String?,
        category: String? = CATEGORY_GENERAL,
        playerState: String? = null,
    ): FlushHint {
        val entry = buildEntry(level, message, stack, page, category, playerState)
        return appendEntryLocked(entry)
    }

    private fun buildEntry(
        level: ClientLogLevel,
        message: String,
        stack: String?,
        page: String?,
        category: String?,
        playerState: String?,
    ): PendingClientLog {
        val snapshot = runCatching { deviceContext.current() }.getOrElse { DiagnosticDeviceSnapshot() }
        val resolvedCategory = category?.trim()
            ?.takeIf { it.isNotEmpty() }
            ?.take(CATEGORY_MAX_CHARS)
            ?: CATEGORY_GENERAL
        val rawPlayerState = playerState ?: if (
            resolvedCategory == CATEGORY_CRASH ||
            resolvedCategory == CATEGORY_ANR ||
            resolvedCategory == CATEGORY_PLAYER
        ) {
            playerBreadcrumbs?.latestSnapshot()
        } else {
            null
        }
        return PendingClientLog(
            ts = clockMs(),
            level = level,
            message = ClientLogRedactor.redact(message).take(MESSAGE_MAX_RUNES),
            stack = stack?.let { ClientLogRedactor.redact(it).take(STACK_MAX_CHARS) },
            page = page?.let { ClientLogRedactor.redact(it).take(PAGE_MAX_CHARS) },
            eventId = uuidProvider().take(EVENT_ID_MAX_CHARS),
            category = resolvedCategory,
            appVersion = snapshot.appVersion?.take(APP_VERSION_MAX_CHARS),
            revision = snapshot.revision?.take(REVISION_MAX_CHARS),
            deviceModel = snapshot.deviceModel?.take(DEVICE_MODEL_MAX_CHARS),
            osApi = snapshot.osApi,
            networkType = snapshot.networkType?.take(NETWORK_TYPE_MAX_CHARS),
            playerState = rawPlayerState?.let {
                ClientLogRedactor.redact(it).take(PLAYER_STATE_MAX_CHARS)
            },
        )
    }

    private fun appendEntryLocked(entry: PendingClientLog): FlushHint = synchronized(lock) {
        store.append(entry)
        val now = monotonicClockMs()
        if (now < nextRetryAtMs) {
            return FlushHint.IDLE
        }
        val size = store.size()
        return when {
            size >= FLUSH_BATCH_THRESHOLD -> FlushHint.NOW
            !timerArmed -> {
                timerArmed = true
                FlushHint.LATER
            }
            else -> FlushHint.IDLE
        }
    }

    /**
     * 排干当前持久化队列：按协议单批上限切块发送：
     * - 204 成功：从磁盘移除本批条目并重置退避；
     * - 400 坏批拒收：仅丢弃本批防死循环，继续后续批次；
     * - 网络/5xx/未登录：保留磁盘条目，按 30s → 60s → 5m 单调时钟指数退避并挂起重试定时器。
     */
    @VisibleForTesting
    internal suspend fun flushNow(ignoreBackoff: Boolean = false) {
        flushMutex.withLock {
            val now = monotonicClockMs()
            val retryBlocked = synchronized(lock) {
                if (!ignoreBackoff && now < nextRetryAtMs) {
                    true
                } else {
                    timerJob?.cancel()
                    timerJob = null
                    timerArmed = false
                    false
                }
            }
            if (retryBlocked) return

            val batch = store.snapshot()
            if (batch.isEmpty()) return

            var sent = 0
            var dropped = 0
            for (chunk in batch.chunked(CLIENT_LOGS_BATCH_MAX)) {
                when (sender.sendWithStatus(chunk)) {
                    ClientLogSendResult.SUCCESS -> {
                        store.removeProcessed(chunk)
                        synchronized(lock) {
                            consecutiveFailures = 0
                            nextRetryAtMs = 0L
                        }
                        sent += chunk.size
                    }
                    ClientLogSendResult.DROP_BAD_BATCH -> {
                        store.removeProcessed(chunk)
                        dropped += chunk.size
                        Log.w(LOG_TAG, "POST /client-logs 400 dropped bad batch n=${chunk.size}")
                    }
                    ClientLogSendResult.RETRY_LATER -> {
                        val backoffMs = synchronized(lock) {
                            consecutiveFailures += 1
                            val delayMs = computeRetryBackoffMs(consecutiveFailures)
                            nextRetryAtMs = monotonicClockMs() + delayMs
                            delayMs
                        }
                        Log.w(
                            LOG_TAG,
                            "POST /client-logs retryable failure kept=${store.size()} " +
                                "sent=$sent backoffMs=$backoffMs",
                        )
                        armTimer(backoffMs, bypassBackoffOnFire = true)
                        return
                    }
                }
            }
            if (sent > 0 || dropped > 0) {
                Log.d(LOG_TAG, "POST /client-logs finished sent=$sent dropped=$dropped remaining=${store.size()}")
            }
        }
    }

    private fun armTimer(delayMs: Long, bypassBackoffOnFire: Boolean = false) {
        synchronized(lock) {
            if (!bypassBackoffOnFire && store.size() == 0) {
                timerArmed = false
                return
            }
            timerJob?.cancel()
            timerArmed = true
            timerJob = scope.launch {
                delay(delayMs)
                synchronized(lock) {
                    timerArmed = false
                    timerJob = null
                }
                runCatching { flushNow(ignoreBackoff = bypassBackoffOnFire) }
            }
        }
    }

    /** record() 的触发分档（internal：submit 的返回类型可见性须一致） */
    internal enum class FlushHint { NOW, LATER, IDLE }

    companion object {
        private const val LOG_TAG = "ClientLogRecorder"
        private const val NANOS_PER_MILLI = 1_000_000L

        /** 队列容量上限：500 条，超出丢最旧。 */
        const val QUEUE_CAPACITY = FileClientLogStore.MAX_ENTRIES

        /** 单次 POST 批量上限（协议 ClientLogBatch maxItems=50；超限服务端 400）。 */
        const val CLIENT_LOGS_BATCH_MAX = 50

        /** 满即 flush 的批量阈值。 */
        const val FLUSH_BATCH_THRESHOLD = 10

        /** 定时 flush 间隔（毫秒）。 */
        const val FLUSH_INTERVAL_MS = 30_000L

        /** message 截断长度（= 协议 maxLength 2000 字）。 */
        const val MESSAGE_MAX_RUNES = 2000

        /** stack 截断长度。 */
        const val STACK_MAX_CHARS = 8000

        /** 崩溃补发等待上限（毫秒，<= 1.5s）。 */
        const val CRASH_FLUSH_JOIN_MS = 1_500L

        /** 失败指数退避阶梯：30s → 60s → 5m。 */
        val RETRY_BACKOFF_STEPS_MS = longArrayOf(30_000L, 60_000L, 300_000L)

        const val CATEGORY_GENERAL = "general"
        const val CATEGORY_CRASH = "crash"
        const val CATEGORY_ANR = "anr"
        const val CATEGORY_PLAYER = "player"
        const val CATEGORY_NETWORK = "network"
        const val CATEGORY_IMAGE = "image"

        const val EVENT_ID_MAX_CHARS = 64
        const val CATEGORY_MAX_CHARS = 32
        const val APP_VERSION_MAX_CHARS = 32
        const val REVISION_MAX_CHARS = 48
        const val DEVICE_MODEL_MAX_CHARS = 64
        const val NETWORK_TYPE_MAX_CHARS = 24
        const val PLAYER_STATE_MAX_CHARS = 256
        const val PAGE_MAX_CHARS = 128

        internal fun computeRetryBackoffMs(consecutiveFailures: Int): Long {
            if (consecutiveFailures <= 0) return 0L
            val index = (consecutiveFailures - 1).coerceAtMost(RETRY_BACKOFF_STEPS_MS.lastIndex)
            return RETRY_BACKOFF_STEPS_MS[index]
        }
    }
}

/** 待上报条目（协议 ClientLogEntry 的客户端侧形态，新增字段全可选以兼容单测）。 */
data class PendingClientLog(
    val ts: Long,
    val level: ClientLogLevel,
    val message: String,
    val stack: String?,
    val page: String?,
    val eventId: String? = null,
    val category: String? = null,
    val appVersion: String? = null,
    val revision: String? = null,
    val deviceModel: String? = null,
    val osApi: Int? = null,
    val networkType: String? = null,
    val playerState: String? = null,
)

/** 协议 level 三枚举的客户端侧形态（非法 wire 值服务端 400，映射单源在此）。 */
enum class ClientLogLevel(val wire: String) {
    ERROR("error"),
    WARN("warn"),
    INFO("info"),
}

/** 单批出网发送结果分类（决定删除、丢坏批或持久化退避重试）。 */
enum class ClientLogSendResult {
    SUCCESS,
    DROP_BAD_BATCH,
    RETRY_LATER,
}

/** 队列出网端口（接口化保证 flush 的重试/400丢弃/204删除语义可由纯 JVM 单测锁定）。 */
interface ClientLogSender {
    /** 兼容简化接口：true 视作 SUCCESS，false 视作 RETRY_LATER。 */
    suspend fun send(events: List<PendingClientLog>): Boolean

    suspend fun sendWithStatus(events: List<PendingClientLog>): ClientLogSendResult =
        if (send(events)) ClientLogSendResult.SUCCESS else ClientLogSendResult.RETRY_LATER
}

/**
 * 生成 SDK 实现：
 * - 未登录（无 serverUrl 或无有效 token）直接返回 [ClientLogSendResult.RETRY_LATER] 保留待传，
 *   避免未登录发请求触发 401 全局失效广播；
 * - HTTP 204 → [ClientLogSendResult.SUCCESS]；
 * - HTTP 400 → [ClientLogSendResult.DROP_BAD_BATCH]（防坏批卡死队列）；
 * - 5xx / 网络异常 / 限流等 → [ClientLogSendResult.RETRY_LATER]。
 */
@Singleton
class SdkClientLogSender @Inject constructor(
    private val apiFactory: BusinessApiFactory,
) : ClientLogSender {

    override suspend fun send(events: List<PendingClientLog>): Boolean =
        sendWithStatus(events) == ClientLogSendResult.SUCCESS

    override suspend fun sendWithStatus(events: List<PendingClientLog>): ClientLogSendResult {
        if (events.isEmpty()) return ClientLogSendResult.SUCCESS
        Log.d(LOG_TAG, "POST /client-logs n=${events.size}")
        return withContext(Dispatchers.IO) {
            if (!apiFactory.hasAuthToken()) {
                return@withContext ClientLogSendResult.RETRY_LATER
            }
            try {
                val response = apiFactory.create()
                    .apiV1ClientLogsPostWithHttpInfo(events.toSdkBatch())
                when {
                    response.responseType == ResponseType.Success && response.statusCode == HTTP_NO_CONTENT ->
                        ClientLogSendResult.SUCCESS
                    response.responseType == ResponseType.ClientError && response.statusCode == HTTP_BAD_REQUEST ->
                        ClientLogSendResult.DROP_BAD_BATCH
                    else -> ClientLogSendResult.RETRY_LATER
                }
            } catch (e: CancellationException) {
                throw e
            } catch (e: ClientException) {
                if (e.statusCode == HTTP_BAD_REQUEST) {
                    ClientLogSendResult.DROP_BAD_BATCH
                } else {
                    ClientLogSendResult.RETRY_LATER
                }
            } catch (e: IOException) {
                Log.w(LOG_TAG, "send io-failed n=${events.size}: ${e.message}")
                ClientLogSendResult.RETRY_LATER
            } catch (e: Exception) {
                Log.w(LOG_TAG, "send failed n=${events.size}: ${e.message}")
                ClientLogSendResult.RETRY_LATER
            }
        }
    }

    @VisibleForTesting
    internal fun toSdkBatch(events: List<PendingClientLog>): media.qimeng.sdk.models.ClientLogBatch =
        events.toSdkBatch()

    private fun List<PendingClientLog>.toSdkBatch() = media.qimeng.sdk.models.ClientLogBatch(
        events = map { it.toSdkEntry() },
    )

    private fun PendingClientLog.toSdkEntry() = media.qimeng.sdk.models.ClientLogEntry(
        ts = ts,
        level = media.qimeng.sdk.models.ClientLogEntry.Level.entries
            .first { levelOption -> levelOption.value == level.wire },
        message = message,
        stack = stack,
        page = page,
        eventId = eventId,
        category = category,
        appVersion = appVersion,
        revision = revision,
        deviceModel = deviceModel,
        osApi = osApi,
        networkType = networkType,
        playerState = playerState,
    )

    companion object {
        private const val LOG_TAG = "ClientLogSender"
        private const val HTTP_NO_CONTENT = 204
        private const val HTTP_BAD_REQUEST = 400
    }
}
