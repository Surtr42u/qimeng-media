package media.qimeng.app.feature.detail.video

import android.content.ComponentCallbacks2
import java.io.ByteArrayOutputStream
import java.io.IOException
import java.net.InetAddress
import java.net.ServerSocket
import java.net.Socket
import java.util.concurrent.CopyOnWriteArrayList
import kotlin.concurrent.thread
import kotlinx.coroutines.runBlocking
import media.qimeng.app.core.data.coil.SignedMediaCacheKeys
import media.qimeng.app.core.data.prefetch.BandwidthTier
import media.qimeng.app.core.data.prefetch.MemoryPressure
import okhttp3.OkHttpClient
import org.junit.Assert.assertArrayEquals
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Assert.fail
import org.junit.Test

/**
 * [VideoHeadPrefetchCacheCore]、[fetchVideoHeadPrefix] 与 [OkHttpStreamEngine] 头部预热续接纯 JVM 单测：
 * - 验证 2 条 / 4 MiB LRU 淘汰与 `onTrimMemory` / `MemoryPressure` 立即清空；
 * - 验证前缀命中 0 网络请求、跨越前缀边界无缝发起 HTTP Range 续接、越界跳尾（如 MP4 `moov`）直走 HTTP。
 */
class VideoHeadPrefetchCacheTest {

    private data class RecordedRequest(
        val requestLine: String,
        val headers: Map<String, String>,
    )

    private class LoopbackHttpServer(
        private val handler: (RecordedRequest, Socket) -> Unit,
    ) : AutoCloseable {
        private val listener = ServerSocket(0, 8, InetAddress.getLoopbackAddress())
        val port: Int get() = listener.localPort
        val recordedRequests = CopyOnWriteArrayList<RecordedRequest>()

        @Volatile
        private var stopped = false

        private val thread = thread(isDaemon = true) {
            while (!stopped) {
                val socket = try {
                    listener.accept()
                } catch (_: Exception) {
                    break
                }
                socket.use { clientSocket ->
                    clientSocket.soTimeout = 5_000
                    val reader = clientSocket.getInputStream().bufferedReader()
                    val requestLine = reader.readLine() ?: return@use
                    val headers = linkedMapOf<String, String>()
                    while (true) {
                        val line = reader.readLine() ?: break
                        if (line.isEmpty()) break
                        val colon = line.indexOf(':')
                        if (colon > 0) {
                            headers[line.substring(0, colon).trim().lowercase()] =
                                line.substring(colon + 1).trim()
                        }
                    }
                    val recorded = RecordedRequest(requestLine, headers)
                    recordedRequests += recorded
                    handler(recorded, clientSocket)
                }
            }
        }

        fun url(path: String): String = "http://127.0.0.1:$port$path"

        override fun close() {
            stopped = true
            runCatching { listener.close() }
            thread.join(1_000)
        }
    }

    @Suppress("DEPRECATION")
    @Test
    fun `纯内存视频头缓存遵守2条与4MiB双上限LRU淘汰并响应内存水位与onTrimMemory立即清空`() {
        val mib = 1024 * 1024
        val cache = VideoHeadPrefetchCacheCore()
        assertEquals(2, cache.maxEntries)
        assertEquals(4L * mib, cache.maxTotalBytes)

        assertTrue(cache.put("v1", CachedVideoHead(ByteArray(2 * mib) { 1 }, 20L * mib)))
        assertTrue(cache.put("v2", CachedVideoHead(ByteArray(2 * mib) { 2 }, 30L * mib)))
        assertEquals(2, cache.size)
        assertEquals(4L * mib, cache.currentBytes)

        // 访问 v1 提升热序，写入 v3 时淘汰最旧的 v2
        assertNotNull(cache.get("v1"))
        assertTrue(cache.put("v3", CachedVideoHead(ByteArray(2 * mib) { 3 }, 40L * mib)))
        assertEquals(2, cache.size)
        assertEquals(4L * mib, cache.currentBytes)
        assertNull(cache.get("v2"))
        assertNotNull(cache.get("v1"))
        assertNotNull(cache.get("v3"))

        // 拒绝空数组或超总容量条目
        assertFalse(cache.put("empty", CachedVideoHead(ByteArray(0), 0L)))
        assertFalse(cache.put("huge", CachedVideoHead(ByteArray(4 * mib + 1), 10L * mib)))

        // 预热准入纯函数门控
        assertTrue(shouldPrefetchVideoHead(MemoryPressure.NORMAL, BandwidthTier.FAST, isMeteredNetwork = false))
        assertTrue(shouldPrefetchVideoHead(MemoryPressure.NORMAL, BandwidthTier.MEDIUM, isMeteredNetwork = false))
        assertFalse(shouldPrefetchVideoHead(MemoryPressure.NORMAL, BandwidthTier.SLOW, isMeteredNetwork = false))
        assertFalse(shouldPrefetchVideoHead(MemoryPressure.NORMAL, BandwidthTier.FAST, isMeteredNetwork = true))
        assertFalse(shouldPrefetchVideoHead(MemoryPressure.MODERATE, BandwidthTier.FAST, isMeteredNetwork = false))
        assertFalse(shouldPrefetchVideoHead(MemoryPressure.CRITICAL, BandwidthTier.FAST, isMeteredNetwork = false))

        // onMemoryPressure: MODERATE / CRITICAL 立即清空，NORMAL 保留
        cache.onMemoryPressure(MemoryPressure.NORMAL)
        assertEquals(2, cache.size)
        cache.onMemoryPressure(MemoryPressure.MODERATE)
        assertEquals(0, cache.size)
        assertEquals(0L, cache.currentBytes)

        // onTrimMemory: TRIM_HALF 与 CLEAR 级别均立即清空
        val trimLevels = listOf(
            ComponentCallbacks2.TRIM_MEMORY_RUNNING_MODERATE,
            ComponentCallbacks2.TRIM_MEMORY_UI_HIDDEN,
            ComponentCallbacks2.TRIM_MEMORY_RUNNING_CRITICAL,
            ComponentCallbacks2.TRIM_MEMORY_COMPLETE,
        )
        for (level in trimLevels) {
            cache.put("v", CachedVideoHead(ByteArray(1024), 10_000L))
            cache.onTrimMemory(level)
            assertEquals("level=$level 必须立即清空视频头预热缓存", 0, cache.size)
            assertEquals(0L, cache.currentBytes)
        }
    }

    @Test
    fun `预读视频前缀与OkHttpStreamEngine命中0网络请求、跨边界无缝Range续接及越界跳尾直走HTTP`() = runBlocking {
        val fullPayload = ByteArray(10 * 1024) { idx -> ((idx * 31 + 7) and 0xFF).toByte() }
        val headSize = 4 * 1024
        val client = OkHttpClient()

        LoopbackHttpServer { req, socket ->
            val out = socket.getOutputStream()
            val range = req.headers["range"]
            if (range != null && range.startsWith("bytes=")) {
                val parts = range.removePrefix("bytes=").split("-")
                val start = parts[0].toLong().toInt()
                val end = parts.getOrNull(1)?.takeIf { it.isNotBlank() }?.toLong()?.toInt()
                    ?: (fullPayload.size - 1)
                val clampedEnd = minOf(end, fullPayload.size - 1)
                val slice = fullPayload.copyOfRange(start, clampedEnd + 1)
                out.write(
                    ("HTTP/1.1 206 Partial Content\r\n" +
                        "Content-Range: bytes $start-$clampedEnd/${fullPayload.size}\r\n" +
                        "Content-Length: ${slice.size}\r\n" +
                        "Connection: close\r\n\r\n").toByteArray(),
                )
                out.write(slice)
                out.flush()
            } else {
                out.write(
                    ("HTTP/1.1 200 OK\r\n" +
                        "Content-Length: ${fullPayload.size}\r\n" +
                        "Connection: close\r\n\r\n").toByteArray(),
                )
                out.write(fullPayload)
                out.flush()
            }
        }.use { server ->
            val prefetchUrl = server.url("/media/orig/video-1?exp=100&sig=pre&v=2")
            val playbackUrl = server.url("/media/orig/video-1?exp=999&sig=play&v=2")

            // 1. 海报态预读前 4 KiB
            val recordedTransfers = mutableListOf<Pair<Long, Long>>()
            val prefetched = fetchVideoHeadPrefix(
                url = prefetchUrl,
                callFactory = client,
                maxHeadBytes = headSize,
                onTransferRecorded = { bytes, ms -> recordedTransfers += bytes to ms },
            )
            assertNotNull(prefetched)
            assertEquals(headSize, prefetched!!.bytes.size)
            assertEquals(fullPayload.size.toLong(), prefetched.totalLength)
            assertArrayEquals(fullPayload.copyOfRange(0, headSize), prefetched.bytes)
            assertEquals("bytes=0-${headSize - 1}", server.recordedRequests.single().headers["range"])
            assertEquals(1, recordedTransfers.size)
            assertEquals(headSize.toLong(), recordedTransfers.single().first)

            val cache = VideoHeadPrefetchCacheCore()
            cache.put(SignedMediaCacheKeys.stableKey(prefetchUrl)!!, prefetched)
            server.recordedRequests.clear()

            val engine = OkHttpStreamEngine(
                callFactory = client,
                headCacheLookup = { url -> cache.get(SignedMediaCacheKeys.stableKey(url) ?: url) },
            )

            // 2. 前缀范围内读取（签名轮换仍按 stableKey 命中）：0 次 HTTP 请求
            try {
                val len = engine.open(url = playbackUrl, position = 0L, length = 2048L)
                assertEquals(2048L, len)
                assertArrayEquals(fullPayload.copyOfRange(0, 2048), readAll(engine))
                assertEquals("前缀内读取不得发任何网络请求", 0, server.recordedRequests.size)
            } finally {
                engine.close()
            }

            // 3. 跨越 4 KiB 前缀边界顺序读取：open() 0 网络，前段从内存吐出，越界自动发 Range: bytes=4096- 续接
            try {
                val startPos = 1024L
                val len = engine.open(url = playbackUrl, position = startPos, length = STREAM_LENGTH_UNSET)
                assertEquals(fullPayload.size - startPos, len)
                assertEquals("open() 命中前缀时不应立即发网络请求", 0, server.recordedRequests.size)

                // 先读 2048 字节仍在前缀内，仍为 0 网络请求
                val firstPart = ByteArray(2048)
                var got = 0
                while (got < firstPart.size) {
                    val n = engine.read(firstPart, got, firstPart.size - got)
                    assertTrue(n > 0)
                    got += n
                }
                assertArrayEquals(fullPayload.copyOfRange(1024, 3072), firstPart)
                assertEquals(0, server.recordedRequests.size)

                // 继续读穿 4 KiB 边界至文件尾，自动发起 1 次 bytes=4096- 续接请求
                val rest = readAll(engine)
                val combined = firstPart + rest
                assertArrayEquals(fullPayload.copyOfRange(1024, fullPayload.size), combined)
                assertEquals(1, server.recordedRequests.size)
                assertEquals("bytes=$headSize-", server.recordedRequests.single().headers["range"])
            } finally {
                engine.close()
            }

            server.recordedRequests.clear()

            // 4. 越界跳尾（如 ExoPlayer 跳读文件尾 moov）：直走原 HTTP Range 路径不受影响
            try {
                val tailStart = 8192L
                val len = engine.open(url = playbackUrl, position = tailStart, length = STREAM_LENGTH_UNSET)
                assertEquals(fullPayload.size - tailStart, len)
                assertArrayEquals(fullPayload.copyOfRange(tailStart.toInt(), fullPayload.size), readAll(engine))
                assertEquals(1, server.recordedRequests.size)
                assertEquals("bytes=$tailStart-", server.recordedRequests.single().headers["range"])
            } finally {
                engine.close()
            }
        }
        client.dispatcher.executorService.shutdown()
        client.connectionPool.evictAll()
    }

    @Test
    fun `未知总长缓存前缀叠加定长length超实际文件尾 - 续接响应收紧bytesToRead正常EOF不抛EOFException`() {
        val fullPayload = ByteArray(6 * 1024) { idx -> ((idx * 17 + 3) and 0xFF).toByte() }
        val headSize = 4 * 1024
        val client = OkHttpClient()

        LoopbackHttpServer { req, socket ->
            val out = socket.getOutputStream()
            val range = req.headers["range"]
            // 请求 bytes=4096-9999，但文件真实总长仅 6144：服务端返回实际剩余 2048 字节
            val slice = fullPayload.copyOfRange(headSize, fullPayload.size)
            assertEquals("bytes=$headSize-9999", range)
            out.write(
                ("HTTP/1.1 206 Partial Content\r\n" +
                    "Content-Range: bytes $headSize-${fullPayload.size - 1}/${fullPayload.size}\r\n" +
                    "Content-Length: ${slice.size}\r\n" +
                    "Connection: close\r\n\r\n").toByteArray(),
            )
            out.write(slice)
            out.flush()
        }.use { server ->
            val url = server.url("/media/orig/unknown-total?exp=1&sig=s")
            val cache = VideoHeadPrefetchCacheCore()
            cache.put(
                SignedMediaCacheKeys.stableKey(url)!!,
                CachedVideoHead(bytes = fullPayload.copyOfRange(0, headSize), totalLength = STREAM_LENGTH_UNSET),
            )
            val engine = OkHttpStreamEngine(
                callFactory = client,
                headCacheLookup = { u -> cache.get(SignedMediaCacheKeys.stableKey(u) ?: u) },
            )
            try {
                // length=10000 超过真实文件尾 6144；续接后 bytesToRead 应收紧到 6144 并正常返回 EOF
                assertEquals(10_000L, engine.open(url = url, position = 0L, length = 10_000L))
                val actual = readAll(engine)
                assertArrayEquals(fullPayload, actual)
                assertEquals(1, server.recordedRequests.size)
            } finally {
                engine.close()
            }
        }
        client.dispatcher.executorService.shutdown()
        client.connectionPool.evictAll()
    }

    @Test
    fun `续接阶段服务端返回403或404 - 抛出OkHttpHttpStatusException并按open同口径映射异常分型`() {
        val headBytes = ByteArray(2048) { 0x42 }
        val client = OkHttpClient()

        LoopbackHttpServer { req, socket ->
            val out = socket.getOutputStream()
            if (req.requestLine.contains("expired")) {
                out.write(
                    ("HTTP/1.1 403 Forbidden\r\n" +
                        "X-Auth: expired\r\n" +
                        "Content-Length: 7\r\n" +
                        "Connection: close\r\n\r\nexpired").toByteArray(),
                )
            } else {
                out.write(
                    ("HTTP/1.1 404 Not Found\r\n" +
                        "Content-Length: 7\r\n" +
                        "Connection: close\r\n\r\nmissing").toByteArray(),
                )
            }
            out.flush()
        }.use { server ->
            val expiredUrl = server.url("/media/orig/expired-video?exp=1&sig=old")
            val missingUrl = server.url("/media/orig/missing-video?exp=1&sig=old")
            val cache = VideoHeadPrefetchCacheCore()
            cache.put(SignedMediaCacheKeys.stableKey(expiredUrl)!!, CachedVideoHead(headBytes, 10_000L))
            cache.put(SignedMediaCacheKeys.stableKey(missingUrl)!!, CachedVideoHead(headBytes, 10_000L))
            val engine = OkHttpStreamEngine(
                callFactory = client,
                headCacheLookup = { u -> cache.get(SignedMediaCacheKeys.stableKey(u) ?: u) },
            )

            // 1. 403 续接失败：保留 403 状态码、响应头与响应体，映射分型为 HTTP_STATUS（对应 InvalidResponseCodeException）
            try {
                assertEquals(10_000L, engine.open(url = expiredUrl, position = 0L, length = STREAM_LENGTH_UNSET))
                val prefix = ByteArray(headBytes.size)
                assertEquals(headBytes.size, engine.read(prefix, 0, prefix.size))
                try {
                    engine.read(ByteArray(256), 0, 256)
                    fail("Expected OkHttpHttpStatusException(403) on continuation")
                } catch (statusErr: OkHttpHttpStatusException) {
                    assertEquals(403, statusErr.responseCode)
                    assertEquals("expired", statusErr.responseHeaders["X-Auth"]?.firstOrNull())
                    assertEquals("expired", String(statusErr.responseBody))
                    assertEquals(StreamIoExceptionKind.HTTP_STATUS, classifyStreamIoException(statusErr))
                }
            } finally {
                engine.close()
            }

            // 2. 404 续接失败与越界/通用 IO 异常分型验证
            try {
                assertEquals(10_000L, engine.open(url = missingUrl, position = 0L, length = STREAM_LENGTH_UNSET))
                val prefix = ByteArray(headBytes.size)
                assertEquals(headBytes.size, engine.read(prefix, 0, prefix.size))
                try {
                    engine.read(ByteArray(256), 0, 256)
                    fail("Expected OkHttpHttpStatusException(404) on continuation")
                } catch (statusErr: OkHttpHttpStatusException) {
                    assertEquals(404, statusErr.responseCode)
                    assertEquals(StreamIoExceptionKind.HTTP_STATUS, classifyStreamIoException(statusErr))
                }
            } finally {
                engine.close()
            }

            assertEquals(
                StreamIoExceptionKind.POSITION_OUT_OF_RANGE,
                classifyStreamIoException(OkHttpPositionOutOfRangeException()),
            )
            assertEquals(
                StreamIoExceptionKind.GENERIC_IO,
                classifyStreamIoException(IOException("network reset")),
            )
        }
        client.dispatcher.executorService.shutdown()
        client.connectionPool.evictAll()
    }

    private fun readAll(engine: OkHttpStreamEngine): ByteArray {
        val out = ByteArrayOutputStream()
        val buf = ByteArray(1024)
        while (true) {
            val n = engine.read(buf, 0, buf.size)
            if (n == -1) break
            out.write(buf, 0, n)
        }
        return out.toByteArray()
    }
}
