package media.qimeng.app.core.data.coil

import android.content.Context
import android.util.Log
import coil3.disk.DiskCache
import dagger.Lazy
import dagger.hilt.android.qualifiers.ApplicationContext
import java.io.Closeable
import java.io.File
import java.io.IOException
import java.util.UUID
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
import kotlinx.coroutines.sync.Mutex
import kotlinx.coroutines.sync.withLock
import kotlinx.coroutines.withContext
import media.qimeng.app.core.data.di.CoilHttpClient
import media.qimeng.app.core.data.di.OriginalDiskCacheHolder
import media.qimeng.app.core.data.prefetch.SchedulingSignals
import media.qimeng.app.core.network.di.ApplicationScope
import okhttp3.Call
import okhttp3.OkHttpClient
import okhttp3.Request
import okio.BufferedSink
import okio.buffer
import okio.sink

/** 原图本地文件来源分类（供诊断日志与渲染管线区分命中/落盘/临时流）。 */
enum class OriginalFileSource {
    /** 命中 `image_cache_original_nas` 磁盘缓存 */
    DISK_CACHE,

    /** 本次网络下载并已提交至 `image_cache_original_nas` */
    NETWORK_CACHED,

    /** 原图磁盘缓存处于 `OFF` 档或写锁竞争时的单页即用即删临时文件 */
    NETWORK_EPHEMERAL,
}

/** 原图下载实时字节进度快照。 */
data class OriginalDownloadProgress(
    val bytesRead: Long,
    val totalBytes: Long?,
) {
    /** 已知 `Content-Length` 时的 `[0f, 1f]` 进度；未知返回 null（UI 走不确定进度环）。 */
    val fraction: Float?
        get() = totalBytes?.takeIf { it > 0L }?.let { total ->
            (bytesRead.coerceIn(0L, total).toDouble() / total.toDouble()).toFloat().coerceIn(0f, 1f)
        }
}

/** HTTP 非 2xx 原图下载错误：继承 [IOException] 以便错误归因准确归入网络档。 */
class OriginalHttpException(
    val code: Int,
    reason: String,
) : IOException("HTTP $code $reason")

/**
 * 原图本地文件租约（可幂等关闭）：
 * - 命中或写入 `image_cache_original_nas` 时持有 `DiskCache.Snapshot` 读锁直至离页，防 LRU 在瓦片解码期间驱逐；
 * - 处于 `OFF` 档临时文件模式时，关闭租约即刻删除该临时文件。
 */
class OriginalFileLease internal constructor(
    val file: File,
    val source: OriginalFileSource,
    val sizeBytes: Long,
    private val onClose: () -> Unit,
) : Closeable {

    private val closed = AtomicBoolean(false)

    val isClosed: Boolean
        get() = closed.get()

    override fun close() {
        if (closed.compareAndSet(false, true)) {
            runCatching { onClose() }
        }
    }
}

/**
 * 详情原图本地文件获取端口（`P6.5-4b` / `D-23` #1/#2）：
 * 统一承担 `image_cache_original_nas` 读写、真实字节进度下载、`OFF` 档即用即删临时文件、
 * 协程取消即时中断底层 `Call` 及 `SchedulingSignals.recordTransfer` 吞吐上报。
 */
interface OriginalFileStore {
    /** 仅查本地原图磁盘缓存（零网络流量）；未命中或关闭档返回 null。 */
    suspend fun openCached(url: String): OriginalFileLease?

    /** 获取原图本地文件租约：先查盘，未命中则流式下载（未传入 [onProgress] 时零进度回调开销）。 */
    suspend fun acquire(
        url: String,
        onProgress: ((OriginalDownloadProgress) -> Unit)? = null,
    ): OriginalFileLease

    /** 仅落原图盘缓存不占解码 RAM（供 `Lane P1` `DISK_ONLY` 预热；关闭档直接跳过返回 false）。 */
    suspend fun prefetchToDisk(url: String): Boolean
}

private class KeyMutexEntry(
    val mutex: Mutex = Mutex(),
    var waiters: Int = 0,
)

/**
 * [OriginalFileStore] 生产实现（`@Singleton`，零新增外部依赖）：
 * - 复用 `@CoilHttpClient`（共享 `Dispatcher(64, 16 per host)` 与 `ConnectionPool`）与 `OriginalDiskCacheHolder`；
 * - 启动时在后台清扫历史异常退出的残留临时文件目录 `image_original_ephemeral/`；
 * - 按 [SignedMediaCacheKeys.stableKey] 对同图并发请求加每键互斥锁，避免双下或 `DiskCache.openEditor` 竞争。
 */
@Singleton
class RealOriginalFileStore internal constructor(
    private val ephemeralDir: File,
    private val callFactoryProvider: () -> Call.Factory,
    private val diskCacheProvider: () -> DiskCache?,
    private val isDiskCacheEnabledProvider: () -> Boolean,
    private val onTransferRecorded: (bytes: Long, durationMs: Long) -> Unit,
    private val nanoTimeProvider: () -> Long = System::nanoTime,
) : OriginalFileStore {

    @Inject
    constructor(
        @ApplicationContext context: Context,
        @CoilHttpClient coilOkHttpClient: Lazy<OkHttpClient>,
        originalDiskCacheHolder: Lazy<OriginalDiskCacheHolder>,
        originalImageLoaderAccess: OriginalImageLoaderAccess,
        schedulingSignals: SchedulingSignals,
        @ApplicationScope appScope: CoroutineScope,
    ) : this(
        ephemeralDir = context.cacheDir.resolve(ORIGINAL_EPHEMERAL_CACHE_DIR),
        callFactoryProvider = { coilOkHttpClient.get() },
        diskCacheProvider = { originalDiskCacheHolder.get().diskCache },
        isDiskCacheEnabledProvider = { originalImageLoaderAccess.isDiskCacheEnabled },
        onTransferRecorded = schedulingSignals::recordTransfer,
    ) {
        appScope.launch(Dispatchers.IO) {
            if (cleanupOriginalEphemeralDir(context.cacheDir)) {
                Log.i(LOG_TAG, "已清理残留原图临时目录：$ORIGINAL_EPHEMERAL_CACHE_DIR")
            }
        }
    }

    private val lockTableGuard = Any()
    private val keyMutexes = HashMap<String, KeyMutexEntry>()

    override suspend fun openCached(url: String): OriginalFileLease? = withContext(Dispatchers.IO) {
        if (!isDiskCacheEnabledProvider()) return@withContext null
        val diskCache = diskCacheProvider() ?: return@withContext null
        val key = stableCacheKey(url)
        openValidSnapshot(diskCache, key)
    }

    override suspend fun acquire(
        url: String,
        onProgress: ((OriginalDownloadProgress) -> Unit)?,
    ): OriginalFileLease = withKeyLock(stableCacheKey(url)) {
        acquireLocked(url = url, allowEphemeral = true, onProgress = onProgress)
            ?: throw IOException("原图文件写入失败")
    }

    override suspend fun prefetchToDisk(url: String): Boolean {
        if (!isDiskCacheEnabledProvider() || diskCacheProvider() == null) return false
        return withKeyLock(stableCacheKey(url)) {
            if (!isDiskCacheEnabledProvider()) return@withKeyLock false
            val diskCache = diskCacheProvider() ?: return@withKeyLock false
            val key = stableCacheKey(url)
            openValidSnapshot(diskCache, key)?.let { existing ->
                existing.close()
                return@withKeyLock true
            }
            val lease = try {
                acquireLocked(url = url, allowEphemeral = false, onProgress = null)
            } catch (cancelled: CancellationException) {
                throw cancelled
            } catch (_: Throwable) {
                null
            }
            if (lease != null) {
                lease.close()
                true
            } else {
                false
            }
        }
    }

    private suspend fun acquireLocked(
        url: String,
        allowEphemeral: Boolean,
        onProgress: ((OriginalDownloadProgress) -> Unit)?,
    ): OriginalFileLease? = withContext(Dispatchers.IO) {
        val key = stableCacheKey(url)
        val cacheEnabled = isDiskCacheEnabledProvider()
        val diskCache = if (cacheEnabled) diskCacheProvider() else null

        if (diskCache != null) {
            openValidSnapshot(diskCache, key)?.let { cached ->
                onProgress?.invoke(OriginalDownloadProgress(bytesRead = cached.sizeBytes, totalBytes = cached.sizeBytes))
                return@withContext cached
            }
            val editor = runCatching { diskCache.openEditor(key) }.getOrNull()
            if (editor != null) {
                var committed = false
                try {
                    val bytesWritten = diskCache.fileSystem.sink(editor.data).buffer().use { sink ->
                        streamDownloadToSink(url = url, sink = sink, onProgress = onProgress)
                    }
                    // 同步落空元数据槽，确保 DiskLruCache 双槽完整性（统计口径仅计 .1 数据文件）。
                    diskCache.fileSystem.write(editor.metadata) { }
                    val snapshot = editor.commitAndOpenSnapshot()
                    committed = true
                    if (snapshot != null) {
                        val file = snapshot.data.toFile()
                        return@withContext OriginalFileLease(
                            file = file,
                            source = OriginalFileSource.NETWORK_CACHED,
                            sizeBytes = bytesWritten.coerceAtLeast(file.length()),
                            onClose = { snapshot.close() },
                        )
                    }
                } catch (e: Exception) {
                    if (!committed) runCatching { editor.abort() }
                    coroutineContext.ensureActive()
                    throw e
                }
            }
        }

        if (!allowEphemeral) return@withContext null

        if (!ephemeralDir.exists() && !ephemeralDir.mkdirs() && !ephemeralDir.isDirectory) {
            throw IOException("无法创建原图临时目录")
        }
        val tempFile = File(ephemeralDir, "$EPHEMERAL_FILE_PREFIX${UUID.randomUUID()}$EPHEMERAL_FILE_SUFFIX")
        try {
            val bytesWritten = tempFile.sink().buffer().use { sink ->
                streamDownloadToSink(url = url, sink = sink, onProgress = onProgress)
            }
            OriginalFileLease(
                file = tempFile,
                source = OriginalFileSource.NETWORK_EPHEMERAL,
                sizeBytes = bytesWritten.coerceAtLeast(tempFile.length()),
                onClose = { tempFile.delete() },
            )
        } catch (e: Exception) {
            runCatching { tempFile.delete() }
            coroutineContext.ensureActive()
            throw e
        }
    }

    private fun openValidSnapshot(diskCache: DiskCache, key: String): OriginalFileLease? {
        val snapshot = runCatching { diskCache.openSnapshot(key) }.getOrNull() ?: return null
        val file = runCatching { snapshot.data.toFile() }.getOrNull()
        val length = file?.takeIf { it.isFile }?.length() ?: 0L
        if (file == null || length <= 0L) {
            runCatching { snapshot.close() }
            return null
        }
        return OriginalFileLease(
            file = file,
            source = OriginalFileSource.DISK_CACHE,
            sizeBytes = length,
            onClose = { snapshot.close() },
        )
    }

    private suspend fun streamDownloadToSink(
        url: String,
        sink: BufferedSink,
        onProgress: ((OriginalDownloadProgress) -> Unit)?,
    ): Long = coroutineScope {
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
        val startedAtNs = nanoTimeProvider()
        var totalRead = 0L
        try {
            val request = Request.Builder().url(url).get().build()
            val call = callFactoryProvider().newCall(request)
            activeCall.set(call)
            if (!requestJob.isActive) {
                call.cancel()
                requestJob.ensureActive()
            }
            call.execute().use { response ->
                if (!response.isSuccessful) {
                    throw OriginalHttpException(response.code, response.message)
                }
                val body = response.body ?: throw IOException("原图响应体为空")
                val totalBytes = body.contentLength().takeIf { it > 0L }
                val source = body.source()
                var lastReportBytes = 0L
                var lastReportNs = startedAtNs
                onProgress?.invoke(OriginalDownloadProgress(bytesRead = 0L, totalBytes = totalBytes))
                while (true) {
                    requestJob.ensureActive()
                    val read = source.read(sink.buffer, DOWNLOAD_CHUNK_BYTES)
                    if (read == -1L) break
                    totalRead += read
                    sink.emitCompleteSegments()
                    if (onProgress != null) {
                        val nowNs = nanoTimeProvider()
                        if (totalRead - lastReportBytes >= PROGRESS_MIN_DELTA_BYTES &&
                            nowNs - lastReportNs >= PROGRESS_MIN_INTERVAL_NS
                        ) {
                            lastReportBytes = totalRead
                            lastReportNs = nowNs
                            onProgress(OriginalDownloadProgress(bytesRead = totalRead, totalBytes = totalBytes))
                        }
                    }
                }
                sink.flush()
                onProgress?.invoke(
                    OriginalDownloadProgress(
                        bytesRead = totalRead,
                        totalBytes = totalBytes ?: totalRead.takeIf { it > 0L },
                    ),
                )
            }
            totalRead
        } catch (e: Exception) {
            requestJob.ensureActive()
            throw e
        } finally {
            completed.set(true)
            cancellation.cancel()
            if (totalRead > 0L) {
                val elapsedMs = ((nanoTimeProvider() - startedAtNs) / NANOS_PER_MS).coerceAtLeast(1L)
                onTransferRecorded(totalRead, elapsedMs)
            }
        }
    }

    private suspend fun <T> withKeyLock(key: String, block: suspend () -> T): T {
        val entry = synchronized(lockTableGuard) {
            keyMutexes.getOrPut(key) { KeyMutexEntry() }.also { it.waiters += 1 }
        }
        return try {
            entry.mutex.withLock { block() }
        } finally {
            synchronized(lockTableGuard) {
                entry.waiters -= 1
                if (entry.waiters <= 0 && keyMutexes[key] === entry) {
                    keyMutexes.remove(key)
                }
            }
        }
    }

    private fun stableCacheKey(url: String): String =
        SignedMediaCacheKeys.stableKey(url) ?: url

    private companion object {
        const val DOWNLOAD_CHUNK_BYTES = 256L * 1024L
        const val PROGRESS_MIN_DELTA_BYTES = 256L * 1024L
        const val PROGRESS_MIN_INTERVAL_NS = 100L * 1_000_000L
        const val NANOS_PER_MS = 1_000_000L
        const val EPHEMERAL_FILE_PREFIX = "orig_"
        const val EPHEMERAL_FILE_SUFFIX = ".tmp"
    }
}
