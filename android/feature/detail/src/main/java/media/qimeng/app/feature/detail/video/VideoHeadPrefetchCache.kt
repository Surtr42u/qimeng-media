package media.qimeng.app.feature.detail.video

import android.content.ComponentCallbacks2
import android.content.Context
import android.content.res.Configuration
import android.net.ConnectivityManager
import dagger.hilt.android.qualifiers.ApplicationContext
import java.io.ByteArrayOutputStream
import java.util.LinkedHashMap
import java.util.concurrent.atomic.AtomicBoolean
import java.util.concurrent.atomic.AtomicReference
import javax.inject.Inject
import javax.inject.Singleton
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.CoroutineStart
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.awaitCancellation
import kotlinx.coroutines.coroutineScope
import kotlinx.coroutines.ensureActive
import kotlinx.coroutines.job
import kotlinx.coroutines.launch
import kotlinx.coroutines.withContext
import media.qimeng.app.core.data.coil.MemoryCacheTrimAction
import media.qimeng.app.core.data.coil.SignedMediaCacheKeys
import media.qimeng.app.core.data.coil.resolveMemoryCacheTrimAction
import media.qimeng.app.core.data.prefetch.BandwidthTier
import media.qimeng.app.core.data.prefetch.MemoryPressure
import media.qimeng.app.core.data.prefetch.SchedulingLane
import media.qimeng.app.core.data.prefetch.SchedulingLaneCoordinator
import media.qimeng.app.core.data.prefetch.SchedulingSignals
import media.qimeng.app.core.network.di.ApplicationScope
import media.qimeng.app.core.network.di.VideoStreamClient
import okhttp3.Call
import okhttp3.OkHttpClient
import okhttp3.Request

/** 纯内存视频头部预读条目（严禁落盘；最多承载前 `2 MiB` 字节与资源总长）。 */
internal class CachedVideoHead(
    val bytes: ByteArray,
    /** 资源总字节数（由 `Content-Range` / `Content-Length` 解析；未知为 [STREAM_LENGTH_UNSET]）。 */
    val totalLength: Long,
)

/** 纯函数：仅在内存充裕、非弱网且非计费网络下允许海报态视频头部内存预热。 */
internal fun shouldPrefetchVideoHead(
    memoryPressure: MemoryPressure,
    bandwidthTier: BandwidthTier,
    isMeteredNetwork: Boolean,
): Boolean =
    memoryPressure == MemoryPressure.NORMAL &&
        bandwidthTier != BandwidthTier.SLOW &&
        !isMeteredNetwork

/**
 * 纯 JVM 线程安全有界 LRU 视频头部内存缓存核（上限 2 条 / 4 MiB，严禁落盘）：
 * - 单条最多预读 [MAX_HEAD_BYTES]（`2 MiB`）；
 * - 响应非 [MemoryPressure.NORMAL] 水位及 `onTrimMemory`（`TRIM_HALF` / `CLEAR` 均立即清空）。
 */
internal class VideoHeadPrefetchCacheCore(
    val maxEntries: Int = MAX_ENTRIES,
    val maxTotalBytes: Long = MAX_TOTAL_BYTES,
) {
    private val lock = Any()
    private val entries = LinkedHashMap<String, CachedVideoHead>(4, 0.75f, true)
    private var totalBytes: Long = 0L

    val currentBytes: Long
        get() = synchronized(lock) { totalBytes }

    val size: Int
        get() = synchronized(lock) { entries.size }

    fun get(key: String): CachedVideoHead? = synchronized(lock) {
        entries[key]
    }

    fun put(key: String, entry: CachedVideoHead): Boolean {
        val entrySize = entry.bytes.size.toLong()
        if (maxEntries <= 0 || maxTotalBytes <= 0L || entrySize <= 0L || entrySize > maxTotalBytes) {
            return false
        }
        synchronized(lock) {
            val previous = entries.remove(key)
            if (previous != null) {
                totalBytes = (totalBytes - previous.bytes.size.toLong()).coerceAtLeast(0L)
            }
            entries[key] = entry
            totalBytes += entrySize
            trimLocked()
            return true
        }
    }

    fun clear() {
        synchronized(lock) {
            entries.clear()
            totalBytes = 0L
        }
    }

    fun onMemoryPressure(pressure: MemoryPressure) {
        if (pressure != MemoryPressure.NORMAL) {
            clear()
        }
    }

    fun onTrimMemory(level: Int) {
        if (resolveMemoryCacheTrimAction(level) != MemoryCacheTrimAction.NONE) {
            clear()
        }
    }

    private fun trimLocked() {
        val iterator = entries.entries.iterator()
        while ((entries.size > maxEntries || totalBytes > maxTotalBytes) && iterator.hasNext()) {
            val oldest = iterator.next()
            iterator.remove()
            totalBytes = (totalBytes - oldest.value.bytes.size.toLong()).coerceAtLeast(0L)
        }
    }

    companion object {
        /** 最多常驻 2 条视频头部预读缓存。 */
        const val MAX_ENTRIES = 2

        /** 单条视频预读头部字节上限（2 MiB，对应 `Range: bytes=0-2097151`）。 */
        const val MAX_HEAD_BYTES = 2 * 1024 * 1024

        /** 纯内存总容量硬上限（4 MiB）。 */
        const val MAX_TOTAL_BYTES = 4L * 1024L * 1024L
    }
}

/**
 * 纯 Kotlin 可取消视频头部预读函数（`Range: bytes=0-<maxHeadBytes-1>`，严禁落盘）：
 * - 协程取消时立刻 `Call.cancel()`，不占后台连接槽；
 * - 服务端忽略 `Range` 返回 200 超长响应时，读满 [maxHeadBytes] 即主动取消 `Call` 止损；
 * - 解析 `Content-Range` / `Content-Length` 还原总长度，并向 [onTransferRecorded] 汇报真实吞吐。
 */
internal suspend fun fetchVideoHeadPrefix(
    url: String,
    callFactory: Call.Factory,
    maxHeadBytes: Int = VideoHeadPrefetchCacheCore.MAX_HEAD_BYTES,
    onTransferRecorded: (bytes: Long, durationMs: Long) -> Unit = { _, _ -> },
    nanoClock: () -> Long = System::nanoTime,
): CachedVideoHead? = withContext(Dispatchers.IO) {
    if (url.isBlank() || maxHeadBytes <= 0) return@withContext null
    coroutineScope {
        val requestJob = coroutineContext.job
        val activeCall = AtomicReference<Call?>()
        val completed = AtomicBoolean(false)
        val cancellation = launch(Dispatchers.Default, start = CoroutineStart.UNDISPATCHED) {
            try {
                awaitCancellation()
            } finally {
                if (!completed.get()) activeCall.get()?.cancel()
            }
        }
        val startedAtNs = nanoClock()
        var totalRead = 0
        try {
            val request = Request.Builder()
                .url(url)
                .get()
                .header(HEADER_RANGE, "bytes=0-${maxHeadBytes - 1}")
                .header(HEADER_ACCEPT_ENCODING, ENCODING_IDENTITY)
                .build()
            val call = callFactory.newCall(request)
            activeCall.set(call)
            if (!requestJob.isActive) {
                call.cancel()
                requestJob.ensureActive()
            }
            call.execute().use { response ->
                if (!response.isSuccessful) return@use null
                val code = response.code
                val contentRangeHeader = response.header(HEADER_CONTENT_RANGE)
                val contentLengthHeader = response.header(HEADER_CONTENT_LENGTH)
                val parsedRange = if (code == HTTP_PARTIAL_CONTENT) parseContentRange(contentRangeHeader) else null
                if (code == HTTP_PARTIAL_CONTENT && parsedRange != null && parsedRange.start != 0L) {
                    return@use null
                }
                var totalLength = when (code) {
                    HTTP_PARTIAL_CONTENT -> parsedRange?.totalLength ?: STREAM_LENGTH_UNSET
                    HTTP_OK -> contentLengthHeader?.trim()?.toLongOrNull()?.takeIf { it > 0L } ?: STREAM_LENGTH_UNSET
                    else -> STREAM_LENGTH_UNSET
                }

                val stream = response.body.byteStream()
                val initialCapacity = if (totalLength in 1L..maxHeadBytes.toLong()) {
                    totalLength.toInt()
                } else {
                    minOf(maxHeadBytes, INITIAL_BUFFER_BYTES)
                }
                val output = ByteArrayOutputStream(initialCapacity)
                val scratch = ByteArray(READ_CHUNK_BYTES)
                var hitEof = false
                while (totalRead < maxHeadBytes) {
                    requestJob.ensureActive()
                    val step = minOf(scratch.size, maxHeadBytes - totalRead)
                    val read = stream.read(scratch, 0, step)
                    if (read == -1) {
                        hitEof = true
                        break
                    }
                    output.write(scratch, 0, read)
                    totalRead += read
                }
                if (!hitEof && code == HTTP_OK) {
                    // 服务端忽略 Range 返回 200 整文件：读满 2 MiB 即主动中止连接，避免拖完整个视频。
                    call.cancel()
                }
                if (totalRead <= 0) return@use null
                if (code == HTTP_OK && hitEof && totalLength == STREAM_LENGTH_UNSET) {
                    totalLength = totalRead.toLong()
                }
                if (totalLength >= 0L && totalRead.toLong() > totalLength) {
                    return@use null
                }
                CachedVideoHead(bytes = output.toByteArray(), totalLength = totalLength)
            }
        } catch (cancelled: CancellationException) {
            throw cancelled
        } catch (_: Throwable) {
            requestJob.ensureActive()
            null
        } finally {
            completed.set(true)
            cancellation.cancel()
            if (totalRead > 0) {
                val elapsedMs = ((nanoClock() - startedAtNs) / NANOS_PER_MS).coerceAtLeast(1L)
                onTransferRecorded(totalRead.toLong(), elapsedMs)
            }
        }
    }
}

/**
 * 全局视频头部纯内存预热缓存（`@Singleton`，最多 2 条 / 4 MiB，严禁落盘）：
 * - 海报态未点播时，在 `MemoryPressure == NORMAL` + 非 `SLOW` 弱网 + 非计费网络 + `Lane P1` 约束下，
 *   经 `@VideoStreamClient` 异步单飞预读视频前 `2 MiB`；
 * - 点播时由 [OkHttpStreamEngine] 直接从内存切片 `0ms` 吐出首段并在越过前缀末尾时无缝续接 HTTP Range；
 * - 注册应用级 [ComponentCallbacks2] 与 `SchedulingSignals` 监听，内存紧张或退后台立即清空。
 */
@Singleton
class VideoHeadPrefetchCache @Inject constructor(
    @ApplicationContext context: Context,
    @VideoStreamClient private val videoOkHttpClient: OkHttpClient,
    private val schedulingSignals: SchedulingSignals,
    private val laneCoordinator: SchedulingLaneCoordinator,
    @ApplicationScope appScope: CoroutineScope,
) {
    private val appContext = context.applicationContext
    private val core = VideoHeadPrefetchCacheCore()
    private val inFlightLock = Any()
    private val inFlightKeys = HashSet<String>()

    private val memoryCallbacks = object : ComponentCallbacks2 {
        override fun onTrimMemory(level: Int) {
            core.onTrimMemory(level)
        }

        override fun onConfigurationChanged(newConfig: Configuration) = Unit

        @Suppress("DEPRECATION")
        override fun onLowMemory() {
            core.clear()
        }
    }

    init {
        appContext.registerComponentCallbacks(memoryCallbacks)
        appScope.launch {
            schedulingSignals.snapshot.collect { snap ->
                core.onMemoryPressure(snap.memoryPressure)
            }
        }
    }

    internal fun getByUrl(url: String): CachedVideoHead? = core.get(stableCacheKey(url))

    internal suspend fun prefetchHead(url: String): Boolean {
        if (url.isBlank()) return false
        val key = stableCacheKey(url)
        if (core.get(key) != null) return true
        if (!isSafeToPrefetchNow()) return false

        val acquired = synchronized(inFlightLock) { inFlightKeys.add(key) }
        if (!acquired) return false

        return try {
            laneCoordinator.awaitAllowed(SchedulingLane.P1)
            if (core.get(key) != null) return true
            if (!isSafeToPrefetchNow()) return false

            laneCoordinator.withLane(SchedulingLane.P1) {
                if (core.get(key) != null) return@withLane true
                if (!isSafeToPrefetchNow()) return@withLane false
                val head = fetchVideoHeadPrefix(
                    url = url,
                    callFactory = videoOkHttpClient,
                    maxHeadBytes = VideoHeadPrefetchCacheCore.MAX_HEAD_BYTES,
                    onTransferRecorded = schedulingSignals::recordTransfer,
                ) ?: return@withLane false
                if (schedulingSignals.currentSnapshot().memoryPressure != MemoryPressure.NORMAL) {
                    core.clear()
                    return@withLane false
                }
                core.put(key, head)
            }
        } catch (cancelled: CancellationException) {
            throw cancelled
        } catch (_: Throwable) {
            false
        } finally {
            synchronized(inFlightLock) {
                inFlightKeys.remove(key)
            }
        }
    }

    fun clear() {
        core.clear()
    }

    private fun isSafeToPrefetchNow(): Boolean {
        val snap = schedulingSignals.currentSnapshot()
        val isMetered = runCatching {
            appContext.getSystemService(ConnectivityManager::class.java)?.isActiveNetworkMetered == true
        }.getOrDefault(false)
        return shouldPrefetchVideoHead(
            memoryPressure = snap.memoryPressure,
            bandwidthTier = snap.bandwidthTier,
            isMeteredNetwork = isMetered,
        )
    }

    private fun stableCacheKey(url: String): String =
        SignedMediaCacheKeys.stableKey(url) ?: url
}

private const val HTTP_OK = 200
private const val HTTP_PARTIAL_CONTENT = 206
private const val HEADER_RANGE = "Range"
private const val HEADER_ACCEPT_ENCODING = "Accept-Encoding"
private const val HEADER_CONTENT_LENGTH = "Content-Length"
private const val HEADER_CONTENT_RANGE = "Content-Range"
private const val ENCODING_IDENTITY = "identity"
private const val INITIAL_BUFFER_BYTES = 256 * 1024
private const val READ_CHUNK_BYTES = 32 * 1024
private const val NANOS_PER_MS = 1_000_000L
