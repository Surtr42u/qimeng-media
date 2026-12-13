package media.qimeng.app.feature.detail.video

import java.io.ByteArrayOutputStream
import java.net.InetAddress
import java.net.ServerSocket
import java.net.Socket
import java.util.concurrent.CopyOnWriteArrayList
import java.util.concurrent.TimeUnit
import kotlin.concurrent.thread
import media.qimeng.app.core.data.prefetch.BandwidthTier
import media.qimeng.app.core.data.prefetch.SchedulingSignals
import media.qimeng.app.core.network.NetworkTransportKind
import media.qimeng.app.core.network.di.NetworkModule
import okhttp3.OkHttpClient
import org.junit.Assert.assertArrayEquals
import org.junit.Assert.assertEquals
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Assert.fail
import org.junit.Test

/**
 * [OkHttpStreamEngine] 与 `@VideoStreamClient` 契约单测（P6.5-4c / 根因 #5）：
 * - 基于 `android.jar` 内置 `java.net.ServerSocket` 搭建真实 loopback HTTP/1.1 端点
 *   （同 `CancellableCoilNetworkClientTest` 范式，规避 Android test classpath 缺少 `com.sun.*`）；
 * - 覆盖 Range 请求头（`bytes=pos-` / `bytes=pos-end`）、200/206 `Content-Range` & `Content-Length` 解析、
 *   404/416 错误映射、提前取消与连接关闭不泄漏、以及 `SchedulingSignals.recordTransfer` EWMA 吞吐汇报。
 */
class OkHttpStreamDataSourceTest {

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

    @Test
    fun `NetworkModule提供的VideoStreamClient无AuthInterceptor且超时与并发池对齐规范`() {
        val client = NetworkModule.provideVideoStreamOkHttpClient()
        assertTrue("视频直链客户端严禁挂 AuthInterceptor", client.interceptors.isEmpty())
        assertEquals(15_000, client.connectTimeoutMillis)
        assertEquals(60_000, client.readTimeoutMillis)
        assertEquals(0, client.callTimeoutMillis)
        assertEquals(64, client.dispatcher.maxRequests)
        assertEquals(16, client.dispatcher.maxRequestsPerHost)
        assertNotNull(client.connectionPool)
    }

    @Test
    fun `Range请求头与206 Content-Range和Content-Length解析准确`() {
        assertNull(buildHttpRangeHeader(0L, STREAM_LENGTH_UNSET))
        assertEquals("bytes=128-", buildHttpRangeHeader(128L, STREAM_LENGTH_UNSET))
        assertEquals("bytes=100-149", buildHttpRangeHeader(100L, 50L))

        val parsed = parseContentRange("bytes 100-149/1000")
        assertEquals(ParsedContentRange(start = 100L, end = 149L, totalLength = 1000L), parsed)
        assertEquals(50L, resolveHttpResponseContentLength(null, "bytes 100-149/1000"))
        assertEquals(50L, resolveHttpResponseContentLength("50", "bytes 100-149/*"))
        assertEquals(1000L, parseDocumentSizeFromContentRange("bytes */1000"))
    }

    @Test
    fun `真实loopback HTTP 206分片Range请求与响应读取完整且不泄漏连接`() {
        val fullPayload = ByteArray(256) { (it and 0xFF).toByte() }
        val client = OkHttpClient.Builder()
            .connectTimeout(5, TimeUnit.SECONDS)
            .readTimeout(5, TimeUnit.SECONDS)
            .build()

        LoopbackHttpServer { req, socket ->
            val range = req.headers["range"]
            val out = socket.getOutputStream()
            when (range) {
                "bytes=10-29" -> {
                    val slice = fullPayload.copyOfRange(10, 30)
                    out.write(
                        ("HTTP/1.1 206 Partial Content\r\n" +
                            "Content-Range: bytes 10-29/${fullPayload.size}\r\n" +
                            "Content-Length: ${slice.size}\r\n" +
                            "Connection: close\r\n\r\n").toByteArray(),
                    )
                    out.write(slice)
                    out.flush()
                }
                "bytes=200-" -> {
                    val slice = fullPayload.copyOfRange(200, fullPayload.size)
                    out.write(
                        ("HTTP/1.1 206 Partial Content\r\n" +
                            "Content-Range: bytes 200-${fullPayload.size - 1}/${fullPayload.size}\r\n" +
                            "Connection: close\r\n\r\n").toByteArray(),
                    )
                    out.write(slice)
                    out.flush()
                }
                else -> {
                    out.write("HTTP/1.1 400 Bad Request\r\nContent-Length: 0\r\nConnection: close\r\n\r\n".toByteArray())
                    out.flush()
                }
            }
        }.use { server ->
            val engine = OkHttpStreamEngine(callFactory = client)

            // 1. 闭合区间 bytes=10-29
            try {
                val len = engine.open(url = server.url("/video.mp4"), position = 10L, length = 20L)
                assertEquals(20L, len)
                assertEquals(206, engine.responseCode)
                val readBytes = readAll(engine)
                assertArrayEquals(fullPayload.copyOfRange(10, 30), readBytes)
            } finally {
                engine.close()
            }

            // 2. 开放区间 bytes=200- 且仅靠 Content-Range 推算长度（无 Content-Length 头）
            try {
                val len = engine.open(url = server.url("/video.mp4"), position = 200L, length = STREAM_LENGTH_UNSET)
                assertEquals(56L, len)
                assertEquals(206, engine.responseCode)
                val readBytes = readAll(engine)
                assertArrayEquals(fullPayload.copyOfRange(200, 256), readBytes)
            } finally {
                engine.close()
            }

            assertEquals("bytes=10-29", server.recordedRequests[0].headers["range"])
            assertEquals("identity", server.recordedRequests[0].headers["accept-encoding"])
            assertEquals("bytes=200-", server.recordedRequests[1].headers["range"])
        }
        client.dispatcher.executorService.shutdown()
        client.connectionPool.evictAll()
    }

    @Test
    fun `404与416状态码映射为OkHttpHttpStatusException并保留状态码与响应头`() {
        val client = OkHttpClient()
        LoopbackHttpServer { req, socket ->
            val out = socket.getOutputStream()
            if (req.requestLine.startsWith("GET /missing")) {
                out.write(
                    ("HTTP/1.1 404 Not Found\r\n" +
                        "X-Reason: missing\r\n" +
                        "Content-Length: 9\r\n" +
                        "Connection: close\r\n\r\nnot-found").toByteArray(),
                )
            } else {
                out.write(
                    ("HTTP/1.1 416 Range Not Satisfiable\r\n" +
                        "Content-Range: bytes */100\r\n" +
                        "Content-Length: 0\r\n" +
                        "Connection: close\r\n\r\n").toByteArray(),
                )
            }
            out.flush()
        }.use { server ->
            val engine = OkHttpStreamEngine(callFactory = client)

            // 404 → OkHttpHttpStatusException(404)
            try {
                engine.open(url = server.url("/missing"))
                fail("Expected OkHttpHttpStatusException for 404")
            } catch (expected: OkHttpHttpStatusException) {
                assertEquals(404, expected.responseCode)
                assertEquals("missing", expected.responseHeaders["X-Reason"]?.firstOrNull())
                assertEquals("not-found", String(expected.responseBody))
            } finally {
                engine.close()
            }

            // 416 请求超出总长 → OkHttpHttpStatusException(416)
            try {
                engine.open(url = server.url("/video.mp4"), position = 500L, length = 50L)
                fail("Expected OkHttpHttpStatusException for 416")
            } catch (expected: OkHttpHttpStatusException) {
                assertEquals(416, expected.responseCode)
                assertEquals("bytes */100", expected.responseHeaders["Content-Range"]?.firstOrNull())
            } finally {
                engine.close()
            }

            // 416 恰好在文件末尾边界探测（position == documentSize == 100 且 length == UNSET）：安全视为 0 字节 EOF
            try {
                val len = engine.open(url = server.url("/video.mp4"), position = 100L, length = STREAM_LENGTH_UNSET)
                assertEquals(0L, len)
                assertEquals(-1, engine.read(ByteArray(16), 0, 16))
            } finally {
                engine.close()
            }
        }
        client.dispatcher.executorService.shutdown()
        client.connectionPool.evictAll()
    }

    @Test
    fun `按64KiB窗口与close尾块向SchedulingSignals汇报EWMA真实吞吐`() {
        val payload = ByteArray(80 * 1024) { 0x2A }
        val client = OkHttpClient()
        var nowNs = 1_000_000_000L
        val signals = SchedulingSignals(initialTransport = NetworkTransportKind.WIFI_OR_LAN)

        LoopbackHttpServer { _, socket ->
            val out = socket.getOutputStream()
            out.write(
                ("HTTP/1.1 200 OK\r\n" +
                    "Content-Length: ${payload.size}\r\n" +
                    "Connection: close\r\n\r\n").toByteArray(),
            )
            out.write(payload)
            out.flush()
        }.use { server ->
            val engine = OkHttpStreamEngine(
                callFactory = client,
                schedulingSignals = signals,
                reportWindowBytes = 64L * 1024L,
                minCloseReportBytes = 4L * 1024L,
                nanoClock = { nowNs },
            )
            try {
                assertEquals(payload.size.toLong(), engine.open(server.url("/stream.mp4")))
                val chunk = ByteArray(16 * 1024)
                // 前 4 次读满 64 KiB（耗时 2ms → 32 MiB/s → FAST）触发第一次窗口汇报
                nowNs += 2_000_000L
                repeat(4) {
                    val n = engine.read(chunk, 0, chunk.size)
                    assertEquals(16 * 1024, n)
                }
                val midSnapshot = signals.currentSnapshot()
                assertEquals(1L, midSnapshot.sampleCount)
                assertEquals(BandwidthTier.FAST, midSnapshot.bandwidthTier)

                // 剩余 16 KiB 在 close/EOF 冲刷汇报（耗时 1ms → 16 MiB/s → 维持 FAST）
                nowNs += 1_000_000L
                val tailRead = engine.read(chunk, 0, chunk.size)
                assertEquals(16 * 1024, tailRead)
            } finally {
                engine.close()
            }
            val endSnapshot = signals.currentSnapshot()
            assertEquals(2L, endSnapshot.sampleCount)
            assertEquals(BandwidthTier.FAST, endSnapshot.bandwidthTier)
        }
        client.dispatcher.executorService.shutdown()
        client.connectionPool.evictAll()
    }

    @Test
    fun `两次read之间模拟30秒空闲停顿不污染SchedulingSignals的FAST带宽分档`() {
        val windowBytes = 64 * 1024
        val windowCount = 6
        val payload = ByteArray(windowBytes * windowCount) { 0x3B }
        val client = OkHttpClient()
        var nowNs = 1_000_000_000L
        var inRead = false
        val perReadDurationNs = 200_000L // 0.2 ms/次：单窗 4~8 次仅 ~1 ms (FAST)
        val pauseGapNs = 30_000_000_000L // 模拟触顶停读或暂停播放 30 秒
        val signals = SchedulingSignals(initialTransport = NetworkTransportKind.WIFI_OR_LAN)

        LoopbackHttpServer { _, socket ->
            val out = socket.getOutputStream()
            out.write(
                ("HTTP/1.1 200 OK\r\n" +
                    "Content-Length: ${payload.size}\r\n" +
                    "Connection: close\r\n\r\n").toByteArray(),
            )
            out.write(payload)
            out.flush()
        }.use { server ->
            val engine = OkHttpStreamEngine(
                callFactory = client,
                schedulingSignals = signals,
                reportWindowBytes = windowBytes.toLong(),
                minCloseReportBytes = 4L * 1024L,
                nanoClock = {
                    if (inRead) {
                        nowNs += perReadDurationNs
                        inRead = false
                    } else {
                        inRead = true
                    }
                    nowNs
                },
            )
            try {
                assertEquals(payload.size.toLong(), engine.open(server.url("/paused-stream.mp4")))
                // 首个 64 KiB 窗口建立 FAST 基线
                readExactBytes(engine, windowBytes)
                val firstSnapshot = signals.currentSnapshot()
                assertEquals(1L, firstSnapshot.sampleCount)
                assertEquals(BandwidthTier.FAST, firstSnapshot.bandwidthTier)

                // 后续 5 个窗口每次在半窗之间模拟 30 秒停顿，仅累计真实 read 阻塞时间，EWMA 绝不掉档
                repeat(windowCount - 1) {
                    readExactBytes(engine, windowBytes / 2)
                    nowNs += pauseGapNs
                    readExactBytes(engine, windowBytes / 2)
                }
                assertEquals(-1, engine.read(ByteArray(16), 0, 16))
            } finally {
                engine.close()
            }
            val endSnapshot = signals.currentSnapshot()
            assertEquals(windowCount.toLong(), endSnapshot.sampleCount)
            assertEquals(BandwidthTier.FAST, endSnapshot.bandwidthTier)
            assertTrue(
                "30s 空闲停顿不应拉低实测吞吐档位，ewma=${endSnapshot.ewmaBytesPerSec}",
                endSnapshot.ewmaBytesPerSec >= SchedulingSignals.FAST_BANDWIDTH_BYTES_PER_SEC,
            )
        }
        client.dispatcher.executorService.shutdown()
        client.connectionPool.evictAll()
    }

    private fun readExactBytes(engine: OkHttpStreamEngine, totalBytes: Int) {
        val chunk = ByteArray(16 * 1024)
        var remaining = totalBytes
        while (remaining > 0) {
            val step = minOf(remaining, chunk.size)
            val n = engine.read(chunk, 0, step)
            assertTrue("流意外提前结束，剩余=$remaining", n > 0)
            remaining -= n
        }
    }

    @Test
    fun `提前close取消在途传输且不触发无限阻塞或泄漏`() {
        val payload = ByteArray(128 * 1024) { 0x11 }
        val client = OkHttpClient()
        LoopbackHttpServer { _, socket ->
            val out = socket.getOutputStream()
            out.write(
                ("HTTP/1.1 200 OK\r\n" +
                    "Content-Length: ${payload.size}\r\n" +
                    "Connection: close\r\n\r\n").toByteArray(),
            )
            out.write(payload)
            out.flush()
        }.use { server ->
            val engine = OkHttpStreamEngine(callFactory = client)
            assertEquals(payload.size.toLong(), engine.open(server.url("/large.mp4")))
            val buf = ByteArray(1024)
            assertEquals(1024, engine.read(buf, 0, buf.size))
            engine.close()
            assertEquals(-1, engine.responseCode)
            assertTrue(engine.responseHeaders.isEmpty())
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
