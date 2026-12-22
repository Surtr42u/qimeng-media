package media.qimeng.app.core.data.coil

import coil3.disk.DiskCache
import coil3.disk.directory
import java.io.File
import java.net.InetAddress
import java.net.ServerSocket
import java.net.Socket
import java.util.concurrent.CountDownLatch
import java.util.concurrent.TimeUnit
import java.util.concurrent.atomic.AtomicBoolean
import java.util.concurrent.atomic.AtomicInteger
import java.util.concurrent.atomic.AtomicLong
import java.util.concurrent.atomic.AtomicReference
import kotlin.concurrent.thread
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.CompletableDeferred
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.SupervisorJob
import kotlinx.coroutines.async
import kotlinx.coroutines.cancel
import kotlinx.coroutines.cancelAndJoin
import kotlinx.coroutines.delay
import kotlinx.coroutines.launch
import kotlinx.coroutines.runBlocking
import kotlinx.coroutines.withTimeout
import kotlinx.coroutines.withTimeoutOrNull
import okhttp3.Call
import okhttp3.OkHttpClient
import org.junit.Assert.assertArrayEquals
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Rule
import org.junit.Test
import org.junit.rules.TemporaryFolder

/**
 * [RealOriginalFileStore] 行为单测（`P6.5-4b` / `D-23` #1/#2）：
 * - 启用盘缓存时按稳定键落盘并复用（`exp`/`sig` 轮换仍零网络命中）；
 * - `OFF` 档流式写临时文件并在 `OriginalFileLease.close()` 时立即删除；
 * - 实时上报真实字节进度并回调 `recordTransfer`；
 * - 协程取消时即时 `Call.cancel()` 且不留临时残件。
 */
class OriginalFileStoreTest {

    @get:Rule
    val tmp = TemporaryFolder()

    @Test
    fun `启用原图盘缓存 - 下载落盘上报进度与吞吐且签名轮换后命中盘缓存`() = runBlocking {
        val payload = ByteArray(96 * 1024) { idx -> (idx % 251).toByte() }
        val requestCount = AtomicInteger(0)
        ServerSocket(0, 2, InetAddress.getLoopbackAddress()).use { listener ->
            val server = thread(isDaemon = true) {
                repeat(2) {
                    val socket = runCatching { listener.accept() }.getOrNull() ?: return@thread
                    socket.use { s ->
                        requestCount.incrementAndGet()
                        readHeaders(s)
                        s.getOutputStream().apply {
                            write(
                                "HTTP/1.1 200 OK\r\nContent-Length: ${payload.size}\r\nConnection: close\r\n\r\n"
                                    .toByteArray(),
                            )
                            write(payload)
                            flush()
                        }
                    }
                }
            }
            val http = OkHttpClient()
            val cacheDir = tmp.newFolder("orig_disk_cache")
            val ephemeralDir = tmp.newFolder("ephemeral")
            val diskCache = DiskCache.Builder()
                .directory(cacheDir)
                .maxSizeBytes(10L * 1024L * 1024L)
                .build()
            val recordedTransfers = mutableListOf<Pair<Long, Long>>()
            val store = RealOriginalFileStore(
                ephemeralDir = ephemeralDir,
                callFactoryProvider = { http },
                diskCacheProvider = { diskCache },
                isDiskCacheEnabledProvider = { true },
                onTransferRecorded = { bytes, ms -> recordedTransfers += bytes to ms },
            )
            try {
                val progressEvents = mutableListOf<OriginalDownloadProgress>()
                val url1 = "http://127.0.0.1:${listener.localPort}/media/orig/asset-1?exp=100&sig=aaa&v=3"
                val lease1 = store.acquire(url1) { progressEvents += it }
                lease1.use { lease ->
                    assertEquals(OriginalFileSource.NETWORK_CACHED, lease.source)
                    assertArrayEquals(payload, lease.file.readBytes())
                }
                assertEquals(1, requestCount.get())
                assertTrue(progressEvents.any { it.bytesRead == payload.size.toLong() && it.totalBytes == payload.size.toLong() })
                assertEquals(1, recordedTransfers.size)
                assertEquals(payload.size.toLong(), recordedTransfers.single().first)

                // 签名轮换（exp/sig 变，v=3 不变）仍应 100% 命中磁盘缓存，零新增 HTTP 请求
                val url2 = "http://127.0.0.1:${listener.localPort}/media/orig/asset-1?exp=999&sig=bbb&v=3"
                val lease2 = store.acquire(url2)
                lease2.use { lease ->
                    assertEquals(OriginalFileSource.DISK_CACHE, lease.source)
                    assertArrayEquals(payload, lease.file.readBytes())
                }
                assertEquals(1, requestCount.get())
            } finally {
                listener.close()
                server.join(1000)
                http.connectionPool.evictAll()
                http.dispatcher.executorService.shutdown()
            }
        }
    }

    @Test
    fun `OFF关闭档走即用即删临时文件且关闭租约立刻删除并跳过prefetchToDisk`() = runBlocking {
        val payload = "original-image-bytes".toByteArray()
        ServerSocket(0, 1, InetAddress.getLoopbackAddress()).use { listener ->
            val server = thread(isDaemon = true) {
                listener.accept().use { socket ->
                    readHeaders(socket)
                    socket.getOutputStream().apply {
                        write(
                            "HTTP/1.1 200 OK\r\nContent-Length: ${payload.size}\r\nConnection: close\r\n\r\n"
                                .toByteArray(),
                        )
                        write(payload)
                        flush()
                    }
                }
            }
            val http = OkHttpClient()
            val ephemeralDir = tmp.newFolder("ephemeral_off")
            val store = RealOriginalFileStore(
                ephemeralDir = ephemeralDir,
                callFactoryProvider = { http },
                diskCacheProvider = { null },
                isDiskCacheEnabledProvider = { false },
                onTransferRecorded = { _, _ -> },
            )
            try {
                val url = "http://127.0.0.1:${listener.localPort}/media/orig/asset-off?exp=1&sig=x"
                assertFalse(store.prefetchToDisk(url))

                val lease = store.acquire(url)
                val tempFile: File = lease.file
                assertEquals(OriginalFileSource.NETWORK_EPHEMERAL, lease.source)
                assertTrue(tempFile.isFile)
                assertArrayEquals(payload, tempFile.readBytes())

                lease.close()
                assertTrue(lease.isClosed)
                assertFalse("关闭租约后临时文件必须立即删除", tempFile.exists())
            } finally {
                listener.close()
                server.join(1000)
                http.connectionPool.evictAll()
                http.dispatcher.executorService.shutdown()
            }
        }
    }

    @Test
    fun `协程取消立即中断阻塞下载且清理未完成临时文件`() = runBlocking {
        ServerSocket(0, 1, InetAddress.getLoopbackAddress()).use { listener ->
            val release = CountDownLatch(1)
            val peer = AtomicReference<Socket?>()
            val server = thread(isDaemon = true) {
                listener.accept().use { socket ->
                    peer.set(socket)
                    readHeaders(socket)
                    socket.getOutputStream().apply {
                        write("HTTP/1.1 200 OK\r\nContent-Length: 2097152\r\nConnection: close\r\n\r\n".toByteArray())
                        write(ByteArray(260 * 1024))
                        flush()
                    }
                    release.await(10, TimeUnit.SECONDS)
                }
            }
            val http = OkHttpClient()
            val activeCall = AtomicReference<Call?>()
            val ephemeralDir = tmp.newFolder("ephemeral_cancel")
            val fakeClockNs = AtomicLong(0L)
            val store = RealOriginalFileStore(
                ephemeralDir = ephemeralDir,
                callFactoryProvider = {
                    Call.Factory { req -> http.newCall(req).also(activeCall::set) }
                },
                diskCacheProvider = { null },
                isDiskCacheEnabledProvider = { false },
                onTransferRecorded = { _, _ -> },
                nanoTimeProvider = { fakeClockNs.addAndGet(150L * 1_000_000L) },
            )
            val firstChunkSeen = CompletableDeferred<Unit>()
            val sawCancellation = AtomicBoolean(false)
            try {
                val job = async(Dispatchers.IO) {
                    try {
                        store.acquire("http://127.0.0.1:${listener.localPort}/media/orig/cancel-me") { progress ->
                            if (progress.bytesRead > 0L) {
                                firstChunkSeen.complete(Unit)
                            }
                        }
                    } catch (cancelled: CancellationException) {
                        sawCancellation.set(true)
                        throw cancelled
                    }
                }
                withTimeout(5000) { firstChunkSeen.await() }
                job.cancel()
                val stoppedQuickly = withTimeoutOrNull(2000) { job.join(); true } ?: false
                release.countDown()
                withTimeout(5000) { job.join() }

                assertTrue("取消应立刻打断阻塞响应体读取", stoppedQuickly)
                assertTrue("底层 OkHttp Call 必须被取消", activeCall.get()!!.isCanceled())
                assertTrue("取消必须保持 CancellationException 语义", sawCancellation.get())
                assertEquals(0, ephemeralDir.listFiles()?.size ?: 0)
            } finally {
                release.countDown()
                peer.get()?.close()
                listener.close()
                server.join(1000)
                http.connectionPool.evictAll()
                http.dispatcher.executorService.shutdown()
            }
        }
    }

    @Test
    fun `非2xx响应抛出OriginalHttpException归入网络错误`() = runBlocking {
        ServerSocket(0, 1, InetAddress.getLoopbackAddress()).use { listener ->
            val server = thread(isDaemon = true) {
                listener.accept().use { socket ->
                    readHeaders(socket)
                    socket.getOutputStream().apply {
                        write("HTTP/1.1 503 Service Unavailable\r\nContent-Length: 0\r\nConnection: close\r\n\r\n".toByteArray())
                        flush()
                    }
                }
            }
            val http = OkHttpClient()
            val store = RealOriginalFileStore(
                ephemeralDir = tmp.newFolder("ephemeral_err"),
                callFactoryProvider = { http },
                diskCacheProvider = { null },
                isDiskCacheEnabledProvider = { false },
                onTransferRecorded = { _, _ -> },
            )
            try {
                var caught: OriginalHttpException? = null
                try {
                    store.acquire("http://127.0.0.1:${listener.localPort}/media/orig/fail")
                } catch (e: OriginalHttpException) {
                    caught = e
                }
                assertEquals(503, caught?.code)
            } finally {
                listener.close()
                server.join(1000)
                http.connectionPool.evictAll()
                http.dispatcher.executorService.shutdown()
            }
        }
    }

    @Test
    fun `进度回调严格受100ms与256KiB双门槛节流防止高速下载风暴`() = runBlocking {
        val payload = ByteArray(1024 * 1024) { idx -> (idx % 251).toByte() }
        ServerSocket(0, 2, InetAddress.getLoopbackAddress()).use { listener ->
            val server = thread(isDaemon = true) {
                repeat(2) {
                    val socket = runCatching { listener.accept() }.getOrNull() ?: return@thread
                    socket.use { s ->
                        readHeaders(s)
                        s.getOutputStream().apply {
                            write(
                                "HTTP/1.1 200 OK\r\nContent-Length: ${payload.size}\r\nConnection: close\r\n\r\n"
                                    .toByteArray(),
                            )
                            write(payload)
                            flush()
                        }
                    }
                }
            }
            val http = OkHttpClient()
            try {
                // 1. 恒定 1 ms（< 100 ms 节流窗）：无论 TCP 分多少包，绝不触发任何中间回调，仅起止 2 次
                val storeFast = RealOriginalFileStore(
                    ephemeralDir = tmp.newFolder("ephemeral_throttle_fast"),
                    callFactoryProvider = { http },
                    diskCacheProvider = { null },
                    isDiskCacheEnabledProvider = { false },
                    onTransferRecorded = { _, _ -> },
                    nanoTimeProvider = { 1_000_000L },
                )
                val fastEvents = mutableListOf<OriginalDownloadProgress>()
                storeFast.acquire("http://127.0.0.1:${listener.localPort}/media/orig/fast-1m") { fastEvents += it }.use { lease ->
                    assertEquals(payload.size.toLong(), lease.sizeBytes)
                }
                assertEquals("未满 100ms 时仅允许起止 2 次回调，实际=${fastEvents.size}", 2, fastEvents.size)
                assertEquals(0L, fastEvents.first().bytesRead)
                assertEquals(payload.size.toLong(), fastEvents.last().bytesRead)

                // 2. 首次读取跨过 100ms 且累计达 256 KiB 后仅触发 1 次中间回调，随后回到 < 100ms 不再触发
                val clockNs = AtomicLong(0L)
                var hasTriggeredMidReport = false
                val storeSingleMid = RealOriginalFileStore(
                    ephemeralDir = tmp.newFolder("ephemeral_throttle_mid"),
                    callFactoryProvider = { http },
                    diskCacheProvider = { null },
                    isDiskCacheEnabledProvider = { false },
                    onTransferRecorded = { _, _ -> },
                    nanoTimeProvider = { clockNs.get() },
                )
                val midEvents = mutableListOf<OriginalDownloadProgress>()
                storeSingleMid.acquire("http://127.0.0.1:${listener.localPort}/media/orig/mid-1m") { progress ->
                    midEvents += progress
                    when {
                        progress.bytesRead == 0L -> clockNs.set(120L * 1_000_000L)
                        !hasTriggeredMidReport -> {
                            hasTriggeredMidReport = true
                            // 触发一次 >= 100ms && >= 256KiB 中间回调后冻结时钟差 < 100ms，后续块不再触发
                            clockNs.set(150L * 1_000_000L)
                        }
                    }
                }.use { lease ->
                    assertEquals(payload.size.toLong(), lease.sizeBytes)
                }
                assertEquals("跨过 100ms+256KiB 后应精确触发 1 次中间回调（共 3 次），实际=${midEvents.size}", 3, midEvents.size)
                assertEquals(0L, midEvents.first().bytesRead)
                assertTrue(midEvents[1].bytesRead in (256L * 1024L)..(payload.size.toLong()))
                assertEquals(payload.size.toLong(), midEvents.last().bytesRead)
            } finally {
                listener.close()
                server.join(1000)
                http.connectionPool.evictAll()
                http.dispatcher.executorService.shutdown()
            }
        }
    }

    @Test
    fun `预载进行中取消后50ms内前景acquire接棒 - 仅发1次HTTP请求且无缝命中`() = runBlocking {
        val firstHalf = ByteArray(128 * 1024) { idx -> (idx % 251).toByte() }
        val secondHalf = ByteArray(128 * 1024) { idx -> ((idx + 73) % 251).toByte() }
        val expected = firstHalf + secondHalf
        val requestCount = AtomicInteger(0)
        val firstChunkSent = CountDownLatch(1)
        val allowRemainder = CountDownLatch(1)
        val activeCall = AtomicReference<Call?>()
        val appScope = CoroutineScope(SupervisorJob() + Dispatchers.IO)

        ServerSocket(0, 2, InetAddress.getLoopbackAddress()).use { listener ->
            val server = thread(isDaemon = true) {
                while (!listener.isClosed) {
                    val socket = runCatching { listener.accept() }.getOrNull() ?: break
                    socket.use { s ->
                        requestCount.incrementAndGet()
                        readHeaders(s)
                        s.getOutputStream().apply {
                            write(
                                "HTTP/1.1 200 OK\r\nContent-Length: ${expected.size}\r\nConnection: close\r\n\r\n"
                                    .toByteArray(),
                            )
                            write(firstHalf)
                            flush()
                            firstChunkSent.countDown()
                            if (allowRemainder.await(5, TimeUnit.SECONDS)) {
                                write(secondHalf)
                                flush()
                            }
                        }
                    }
                }
            }
            val http = OkHttpClient()
            val cacheDir = tmp.newFolder("orig_handoff_cache")
            val ephemeralDir = tmp.newFolder("ephemeral_handoff")
            val diskCache = DiskCache.Builder()
                .directory(cacheDir)
                .maxSizeBytes(10L * 1024L * 1024L)
                .build()
            val store = RealOriginalFileStore(
                ephemeralDir = ephemeralDir,
                callFactoryProvider = {
                    Call.Factory { req -> http.newCall(req).also(activeCall::set) }
                },
                diskCacheProvider = { diskCache },
                isDiskCacheEnabledProvider = { true },
                onTransferRecorded = { _, _ -> },
                appScope = appScope,
                handoffGraceMs = RealOriginalFileStore.INFLIGHT_HANDOFF_GRACE_MS,
            )
            try {
                val prefetchUrl = "http://127.0.0.1:${listener.localPort}/media/orig/huge-42m?exp=100&sig=pre&v=1"
                val foregroundUrl = "http://127.0.0.1:${listener.localPort}/media/orig/huge-42m?exp=200&sig=fg&v=1"

                val prefetchJob = launch(Dispatchers.IO) {
                    store.prefetchToDisk(prefetchUrl)
                }
                assertTrue("服务端应已开始下发首段数据", firstChunkSent.await(5, TimeUnit.SECONDS))
                delay(20L)

                // 模拟用户翻页瞬间取消预载协程，并在 50ms 内由前景 acquire 接棒（即使签名已轮换）
                prefetchJob.cancelAndJoin()
                delay(40L)
                val foreground = async(Dispatchers.IO) {
                    store.acquire(foregroundUrl)
                }

                // 刻意等待超过 200ms 宽限窗，确认前景接棒已取消宽限定时器且底层 Call 未被中断
                delay(260L)
                assertFalse("前景已接棒，底层 Call 不得被宽限定时器取消", activeCall.get()!!.isCanceled())

                allowRemainder.countDown()
                withTimeout(5000) { foreground.await() }.use { lease ->
                    assertEquals(OriginalFileSource.NETWORK_CACHED, lease.source)
                    assertArrayEquals(expected, lease.file.readBytes())
                }
                assertEquals("预载取消后前景接棒全流程仅允许发 1 次 HTTP 请求", 1, requestCount.get())
            } finally {
                allowRemainder.countDown()
                appScope.cancel()
                listener.close()
                server.join(1000)
                http.connectionPool.evictAll()
                http.dispatcher.executorService.shutdown()
            }
        }
    }

    @Test
    fun `预载取消后超过宽限窗无人接棒 - 取消底层OkHttpCall且不留脏缓存`() = runBlocking {
        val requestStarted = CountDownLatch(1)
        val release = CountDownLatch(1)
        val peer = AtomicReference<Socket?>()
        val activeCall = AtomicReference<Call?>()
        val appScope = CoroutineScope(SupervisorJob() + Dispatchers.IO)

        ServerSocket(0, 1, InetAddress.getLoopbackAddress()).use { listener ->
            val server = thread(isDaemon = true) {
                val socket = runCatching { listener.accept() }.getOrNull() ?: return@thread
                socket.use { s ->
                    peer.set(s)
                    readHeaders(s)
                    s.getOutputStream().apply {
                        write("HTTP/1.1 200 OK\r\nContent-Length: 2097152\r\nConnection: close\r\n\r\n".toByteArray())
                        write(ByteArray(260 * 1024))
                        flush()
                    }
                    requestStarted.countDown()
                    release.await(10, TimeUnit.SECONDS)
                }
            }
            val http = OkHttpClient()
            val cacheDir = tmp.newFolder("orig_grace_expire_cache")
            val ephemeralDir = tmp.newFolder("ephemeral_grace_expire")
            val diskCache = DiskCache.Builder()
                .directory(cacheDir)
                .maxSizeBytes(10L * 1024L * 1024L)
                .build()
            val store = RealOriginalFileStore(
                ephemeralDir = ephemeralDir,
                callFactoryProvider = {
                    Call.Factory { req -> http.newCall(req).also(activeCall::set) }
                },
                diskCacheProvider = { diskCache },
                isDiskCacheEnabledProvider = { true },
                onTransferRecorded = { _, _ -> },
                appScope = appScope,
                handoffGraceMs = 120L,
            )
            try {
                val url = "http://127.0.0.1:${listener.localPort}/media/orig/orphan-prefetch?exp=1&sig=x"
                val prefetchJob = launch(Dispatchers.IO) {
                    store.prefetchToDisk(url)
                }
                assertTrue(requestStarted.await(5, TimeUnit.SECONDS))
                prefetchJob.cancelAndJoin()

                // 刚取消时处于宽限期内，底层 Call 暂不断开
                assertFalse(activeCall.get()!!.isCanceled())

                // 超过 120ms 宽限期无人接棒后，底层 Call 必须被自动取消
                val canceled = withTimeoutOrNull(2000) {
                    while (activeCall.get()?.isCanceled() != true) {
                        delay(20L)
                    }
                    true
                } ?: false
                assertTrue("超过宽限窗无人接棒后底层 OkHttp Call 必须被取消", canceled)
                assertNull("未完成中止的下载不得提交脏缓存快照", store.openCached(url))
            } finally {
                release.countDown()
                peer.get()?.close()
                appScope.cancel()
                listener.close()
                server.join(1000)
                http.connectionPool.evictAll()
                http.dispatcher.executorService.shutdown()
            }
        }
    }

    private fun readHeaders(socket: Socket) {
        socket.soTimeout = 5000
        val reader = socket.getInputStream().bufferedReader()
        while (true) {
            val line = reader.readLine() ?: return
            if (line.isEmpty()) return
        }
    }
}
