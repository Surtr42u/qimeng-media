package media.qimeng.app.core.data.diagnostics

import java.io.IOException
import kotlinx.coroutines.flow.Flow
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.runBlocking
import kotlinx.coroutines.test.StandardTestDispatcher
import kotlinx.coroutines.test.UnconfinedTestDispatcher
import kotlinx.coroutines.test.advanceTimeBy
import kotlinx.coroutines.test.advanceUntilIdle
import kotlinx.coroutines.test.runCurrent
import kotlinx.coroutines.test.runTest
import media.qimeng.app.core.data.repository.BusinessApiFactory
import media.qimeng.app.core.network.ServerConfigDataSource
import okhttp3.Interceptor
import okhttp3.MediaType.Companion.toMediaTypeOrNull
import okhttp3.OkHttpClient
import okhttp3.Protocol
import okhttp3.Response
import okhttp3.ResponseBody.Companion.toResponseBody
import okio.Buffer
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotEquals
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertTrue
import org.junit.Rule
import org.junit.Test
import org.junit.rules.TemporaryFolder

/**
 * 客户端异常上报队列语义测试：
 * - 截断/脱敏/容量丢最旧/切块；
 * - 失败保留 + 指数退避（30s → 60s → 5m）+ 回前台忽略退避补传；
 * - HTTP 400 仅弃坏批防死循环、HTTP 204 精确删已发条目；
 * - `eventId` 唯一性与 `SdkClientLogSender` 新字段映射（与冻结 OpenAPI 契约一致）。
 */
class ClientLogRecorderTest {

    @get:Rule
    val tmp = TemporaryFolder()

    private class FakeSender : ClientLogSender {
        val batches = mutableListOf<List<PendingClientLog>>()
        var nextResults = ArrayDeque<ClientLogSendResult>()
        var defaultResult = ClientLogSendResult.SUCCESS

        override suspend fun send(events: List<PendingClientLog>): Boolean =
            sendWithStatus(events) == ClientLogSendResult.SUCCESS

        override suspend fun sendWithStatus(events: List<PendingClientLog>): ClientLogSendResult {
            batches += events
            return if (nextResults.isNotEmpty()) nextResults.removeFirst() else defaultResult
        }
    }

    private fun recorder(sender: FakeSender) =
        ClientLogRecorder(sender, UnconfinedTestDispatcher())

    @Test
    fun `flush drains queue in chunks of protocol batch max`() {
        val sender = FakeSender()
        val rec = recorder(sender)
        repeat(51) { rec.submit(ClientLogLevel.WARN, "m$it", null, null) }
        runBlocking { rec.flushNow() }
        assertEquals(listOf(50, 1), sender.batches.map { it.size })
        assertEquals(51, sender.batches.sumOf { it.size })
    }

    @Test
    fun `queue capacity drops oldest beyond 500 ring size`() {
        val sender = FakeSender()
        val rec = recorder(sender)
        repeat(ClientLogRecorder.QUEUE_CAPACITY + 50) {
            rec.submit(ClientLogLevel.WARN, "m$it", null, null)
        }
        runBlocking { rec.flushNow() }
        val all = sender.batches.flatten()
        assertEquals(ClientLogRecorder.QUEUE_CAPACITY, all.size)
        assertEquals("m50", all.first().message)
        assertEquals("m${ClientLogRecorder.QUEUE_CAPACITY + 49}", all.last().message)
    }

    @Test
    fun `transient failure retains entries and backs off 30s 60s 5m then removes on 204`() = runTest {
        val store = FileClientLogStore(tmp.newFolder("backoff-store"))
        val sender = FakeSender().apply {
            nextResults.addLast(ClientLogSendResult.RETRY_LATER) // t=0 fail #1 -> 30s
            nextResults.addLast(ClientLogSendResult.RETRY_LATER) // t=30s fail #2 -> 60s
            nextResults.addLast(ClientLogSendResult.RETRY_LATER) // t=90s fail #3 -> 5m (300s)
            nextResults.addLast(ClientLogSendResult.RETRY_LATER) // t=390s fail #4 -> 5m cap
            nextResults.addLast(ClientLogSendResult.SUCCESS)     // t=690s ok -> deleted
        }
        val rec = ClientLogRecorder(
            sender = sender,
            store = store,
            deviceContext = DiagnosticDeviceContext.EMPTY,
            playerBreadcrumbs = null,
            scopeCoroutineContext = UnconfinedTestDispatcher(testScheduler),
            clockMs = { testScheduler.currentTime },
            uuidProvider = { "evt-${testScheduler.currentTime}" },
        )

        rec.submit(ClientLogLevel.ERROR, "offline-error", null, "detail")
        rec.flushNow()
        assertEquals(1, sender.batches.size)
        assertEquals(1, store.size())

        // 30s 退避窗口内不再出网
        advanceTimeBy(29_999L)
        rec.flushNow()
        assertEquals(1, sender.batches.size)
        assertEquals(1, store.size())

        // 越过 30s 自动触发第 2 次重试（仍失败 → 退避升至 60s）
        advanceTimeBy(1L)
        runCurrent()
        assertEquals(2, sender.batches.size)
        assertEquals(1, store.size())

        advanceTimeBy(59_999L)
        assertEquals(2, sender.batches.size)
        advanceTimeBy(1L)
        runCurrent()
        assertEquals(3, sender.batches.size) // 越过 60s 第 3 次重试 → 退避升至 5m

        advanceTimeBy(299_999L)
        assertEquals(3, sender.batches.size)
        advanceTimeBy(1L)
        runCurrent()
        assertEquals(4, sender.batches.size) // 越过 5m 第 4 次重试 → 封顶 5m

        advanceTimeBy(299_999L)
        assertEquals(4, sender.batches.size)
        advanceTimeBy(1L)
        runCurrent()
        assertEquals(5, sender.batches.size) // 第 5 次 204 成功
        assertEquals(0, store.size())
    }

    @Test
    fun `record offloads store append to scope while preserving call-site snapshot`() = runTest {
        val store = InMemoryClientLogStore()
        val sender = FakeSender()
        var wallMs = 1_000L
        val breadcrumbs = PlayerBreadcrumbTracker().apply {
            onAcquire("v-1")
            onPlaybackStateChanged("BUFFERING", 500L, playWhenReady = true, isPlaying = false)
        }
        val rec = ClientLogRecorder(
            sender = sender,
            store = store,
            deviceContext = DiagnosticDeviceContext.EMPTY,
            playerBreadcrumbs = breadcrumbs,
            scopeCoroutineContext = StandardTestDispatcher(testScheduler),
            clockMs = { wallMs },
            uuidProvider = { "async-evt-1" },
        )

        rec.record(
            level = ClientLogLevel.WARN,
            message = "buffering stall",
            page = "detail",
            category = ClientLogRecorder.CATEGORY_PLAYER,
        )
        // 调用线程返回时未执行同步落盘，不阻塞主线程
        assertEquals(0, store.size())

        // 在异步落盘前修改时钟与播放器状态，落盘条目仍保留调用时刻快照
        wallMs = 9_999L
        breadcrumbs.onPlaybackStateChanged("ENDED", 9_000L, playWhenReady = false, isPlaying = false)

        runCurrent()
        assertEquals(1, store.size())
        val saved = store.snapshot().single()
        assertEquals(1_000L, saved.ts)
        assertTrue(saved.playerState.orEmpty().contains("state=BUFFERING"))
    }

    @Test
    fun `record completes deterministically under UnconfinedTestDispatcher and triggers threshold flush`() {
        val store = InMemoryClientLogStore()
        val sender = FakeSender()
        var seq = 0
        val rec = ClientLogRecorder(
            sender = sender,
            store = store,
            deviceContext = DiagnosticDeviceContext.EMPTY,
            playerBreadcrumbs = null,
            scopeCoroutineContext = UnconfinedTestDispatcher(),
            clockMs = { 1_000L + seq },
            uuidProvider = { "unconfined-${++seq}" },
        )

        repeat(ClientLogRecorder.FLUSH_BATCH_THRESHOLD) { i ->
            rec.record(ClientLogLevel.WARN, "msg-$i")
        }
        assertEquals(1, sender.batches.size)
        assertEquals(ClientLogRecorder.FLUSH_BATCH_THRESHOLD, sender.batches.single().size)
        assertEquals(0, store.size())
    }

    @Test
    fun `recordSync persists synchronously even when scope dispatcher is paused`() = runTest {
        val store = InMemoryClientLogStore()
        val rec = ClientLogRecorder(
            sender = FakeSender(),
            store = store,
            deviceContext = DiagnosticDeviceContext.EMPTY,
            playerBreadcrumbs = null,
            scopeCoroutineContext = StandardTestDispatcher(testScheduler),
            clockMs = { 5_000L },
            uuidProvider = { "sync-evt-1" },
        )

        rec.recordSync(
            level = ClientLogLevel.ERROR,
            message = "fatal crash",
            category = ClientLogRecorder.CATEGORY_CRASH,
        )
        assertEquals(1, store.size())
        assertEquals("sync-evt-1", store.snapshot().single().eventId)
    }

    @Test
    fun `monotonic backoff resists NTP wall-clock rollback and armed timer ignores early wakeup`() = runTest {
        val store = InMemoryClientLogStore()
        val sender = FakeSender().apply {
            nextResults.addLast(ClientLogSendResult.RETRY_LATER)
            nextResults.addLast(ClientLogSendResult.RETRY_LATER)
            nextResults.addLast(ClientLogSendResult.SUCCESS)
        }
        var wallMs = 1_765_700_000_000L
        var monotonicMs = 10_000L
        val rec = ClientLogRecorder(
            sender = sender,
            store = store,
            deviceContext = DiagnosticDeviceContext.EMPTY,
            playerBreadcrumbs = null,
            scopeCoroutineContext = UnconfinedTestDispatcher(testScheduler),
            clockMs = { wallMs },
            monotonicClockMs = { monotonicMs },
            uuidProvider = { "mono-evt" },
        )

        rec.submit(ClientLogLevel.ERROR, "err", null, "detail")
        rec.flushNow()
        assertEquals(1, sender.batches.size)

        // 模拟 NTP 墙钟倒拨 1 小时，但单调时钟推进 30s -> 手动 flush 正常放行（不被墙钟回拨卡死）
        wallMs -= 3_600_000L
        monotonicMs += 30_000L
        rec.flushNow()
        assertEquals(2, sender.batches.size)

        // 模拟 armTimer 到期但单调时钟因抖动落后 1ms（nextRetryAtMs - 1）-> 仍由 ignoreBackoff = true 触发补发
        monotonicMs += 59_999L
        advanceTimeBy(60_000L)
        runCurrent()
        assertEquals(3, sender.batches.size)
        assertEquals(0, store.size())
    }

    @Test
    fun `flushAsync on foreground resume bypasses active backoff`() = runTest {
        val store = FileClientLogStore(tmp.newFolder("foreground-retry"))
        val sender = FakeSender().apply {
            nextResults.addLast(ClientLogSendResult.RETRY_LATER)
            nextResults.addLast(ClientLogSendResult.SUCCESS)
        }
        val rec = ClientLogRecorder(
            sender = sender,
            store = store,
            deviceContext = DiagnosticDeviceContext.EMPTY,
            playerBreadcrumbs = null,
            scopeCoroutineContext = UnconfinedTestDispatcher(testScheduler),
            clockMs = { testScheduler.currentTime },
            uuidProvider = { "evt-fg" },
        )

        rec.submit(ClientLogLevel.ERROR, "queued-while-offline", null, "home")
        rec.flushNow()
        assertEquals(1, sender.batches.size)
        assertEquals(1, store.size())

        // 退避未到期前回到前台（ON_START -> flushAsync）立即补传并清库
        advanceTimeBy(1_000L)
        rec.flushAsync()
        advanceUntilIdle()
        assertEquals(2, sender.batches.size)
        assertEquals(0, store.size())
    }

    @Test
    fun `http 400 drops only the bad batch and continues remaining valid chunks`() = runTest {
        val store = FileClientLogStore(tmp.newFolder("drop-400"))
        val sender = FakeSender().apply {
            nextResults.addLast(ClientLogSendResult.DROP_BAD_BATCH) // chunk 1 (50) -> 400 丢坏批
            nextResults.addLast(ClientLogSendResult.SUCCESS)        // chunk 2 (1) -> 204 成功
        }
        var seq = 0
        val rec = ClientLogRecorder(
            sender = sender,
            store = store,
            deviceContext = DiagnosticDeviceContext.EMPTY,
            playerBreadcrumbs = null,
            scopeCoroutineContext = UnconfinedTestDispatcher(testScheduler),
            clockMs = { 1000L + seq },
            uuidProvider = { "id-${++seq}" },
        )

        repeat(51) { rec.submit(ClientLogLevel.WARN, "entry-$it", null, null) }
        rec.flushNow()

        assertEquals(listOf(50, 1), sender.batches.map { it.size })
        assertEquals(0, store.size())
    }

    @Test
    fun `each recorded entry generates unique eventId and enriches context and playerState`() {
        val store = FileClientLogStore(tmp.newFolder("enrich-store"))
        val sender = FakeSender()
        val breadcrumbs = PlayerBreadcrumbTracker().apply {
            onAcquire("asset-77")
            onPlaybackStateChanged("BUFFERING", 12_300L, playWhenReady = true, isPlaying = false)
            onSurfaceChanged(attached = true, host = "stage")
            onFullscreenChanged(false)
        }
        val deviceContext = object : DiagnosticDeviceContext {
            override fun current() = DiagnosticDeviceSnapshot(
                appVersion = "1.2.3",
                revision = "abc1234",
                deviceModel = "Nubia NX721J",
                osApi = 35,
                networkType = "wifi",
            )
        }
        val rec = ClientLogRecorder(
            sender = sender,
            store = store,
            deviceContext = deviceContext,
            playerBreadcrumbs = breadcrumbs,
            scopeCoroutineContext = UnconfinedTestDispatcher(),
            clockMs = { 1_765_700_000_000L },
            uuidProvider = { java.util.UUID.randomUUID().toString() },
        )

        rec.submit(
            level = ClientLogLevel.ERROR,
            message = "stall with Bearer secret-token-xyz",
            stack = null,
            page = "detail",
            category = ClientLogRecorder.CATEGORY_PLAYER,
        )
        rec.submit(
            level = ClientLogLevel.WARN,
            message = "second stall",
            stack = null,
            page = "detail",
            category = ClientLogRecorder.CATEGORY_PLAYER,
        )

        val stored = store.snapshot()
        assertEquals(2, stored.size)
        val first = stored[0]
        val second = stored[1]
        assertNotNull(first.eventId)
        assertNotNull(second.eventId)
        assertNotEquals(first.eventId, second.eventId)
        assertEquals("player", first.category)
        assertEquals("1.2.3", first.appVersion)
        assertEquals("abc1234", first.revision)
        assertEquals("Nubia NX721J", first.deviceModel)
        assertEquals(35, first.osApi)
        assertEquals("wifi", first.networkType)
        assertTrue(first.playerState.orEmpty().contains("state=BUFFERING"))
        assertTrue(first.playerState.orEmpty().contains("pos=12300ms"))
        assertFalse(first.message.contains("secret-token-xyz"))
    }

    @Test
    fun `message and stack redacted and truncated to protocol and defense limits`() {
        val sender = FakeSender()
        val rec = recorder(sender)
        val longMessage = "x".repeat(ClientLogRecorder.MESSAGE_MAX_RUNES + 500)
        val longStack = "s".repeat(ClientLogRecorder.STACK_MAX_CHARS + 500)
        rec.submit(ClientLogLevel.ERROR, longMessage, longStack, "test")
        runBlocking { rec.flushNow() }
        val sent = sender.batches.single().single()
        assertEquals(ClientLogRecorder.MESSAGE_MAX_RUNES, sent.message.length)
        assertEquals(ClientLogRecorder.STACK_MAX_CHARS, sent.stack!!.length)
    }

    @Test
    fun `level wire values match protocol enum`() {
        assertEquals("error", ClientLogLevel.ERROR.wire)
        assertEquals("warn", ClientLogLevel.WARN.wire)
        assertEquals("info", ClientLogLevel.INFO.wire)
        assertEquals(3, ClientLogLevel.entries.size)
        assertTrue(ClientLogLevel.entries.all { level ->
            listOf("error", "warn", "info").contains(level.wire)
        })
    }

    @Test
    fun `SdkClientLogSender maps all frozen ClientLogEntry fields and classifies status codes`() = runTest {
        var nextStatus = 204
        var transportIoError: IOException? = null
        var lastRequestBody: String? = null

        val client = OkHttpClient.Builder()
            .addInterceptor(
                Interceptor { chain ->
                    transportIoError?.let { throw it }
                    val req = chain.request()
                    val buf = Buffer()
                    req.body?.writeTo(buf)
                    lastRequestBody = buf.readUtf8()
                    Response.Builder()
                        .request(req)
                        .protocol(Protocol.HTTP_1_1)
                        .code(nextStatus)
                        .message("test")
                        .body(ByteArray(0).toResponseBody("application/json".toMediaTypeOrNull()))
                        .build()
                },
            )
            .build()

        val config = InMemoryServerConfig(initialUrl = "http://127.0.0.1:1", initialToken = "tok-1")
        val sdkSender = SdkClientLogSender(BusinessApiFactory(config, client))

        val entry = PendingClientLog(
            ts = 1_765_700_000_001L,
            level = ClientLogLevel.ERROR,
            message = "Playback failed",
            stack = "trace-line",
            page = "detail/video",
            eventId = "550e8400-e29b-41d4-a716-446655440000",
            category = "player",
            appVersion = "1.4.0",
            revision = "a3c7c1ac",
            deviceModel = "Nubia NX721J",
            osApi = 35,
            networkType = "wifi",
            playerState = "state=BUFFERING pos=12300ms surface=attached fs=false",
        )

        val mappedBatch = sdkSender.toSdkBatch(listOf(entry))
        val sdkEntry = mappedBatch.events.single()
        assertEquals(1_765_700_000_001L, sdkEntry.ts)
        assertEquals("error", sdkEntry.level.value)
        assertEquals("Playback failed", sdkEntry.message)
        assertEquals("trace-line", sdkEntry.stack)
        assertEquals("detail/video", sdkEntry.page)
        assertEquals("550e8400-e29b-41d4-a716-446655440000", sdkEntry.eventId)
        assertEquals("player", sdkEntry.category)
        assertEquals("1.4.0", sdkEntry.appVersion)
        assertEquals("a3c7c1ac", sdkEntry.revision)
        assertEquals("Nubia NX721J", sdkEntry.deviceModel)
        assertEquals(35, sdkEntry.osApi)
        assertEquals("wifi", sdkEntry.networkType)
        assertEquals("state=BUFFERING pos=12300ms surface=attached fs=false", sdkEntry.playerState)

        nextStatus = 204
        assertEquals(ClientLogSendResult.SUCCESS, sdkSender.sendWithStatus(listOf(entry)))
        val wireJson = lastRequestBody.orEmpty()
        assertTrue(wireJson.contains("\"eventId\":\"550e8400-e29b-41d4-a716-446655440000\""))
        assertTrue(wireJson.contains("\"category\":\"player\""))
        assertTrue(wireJson.contains("\"appVersion\":\"1.4.0\""))
        assertTrue(wireJson.contains("\"revision\":\"a3c7c1ac\""))
        assertTrue(wireJson.contains("\"deviceModel\":\"Nubia NX721J\""))
        assertTrue(wireJson.contains("\"osApi\":35"))
        assertTrue(wireJson.contains("\"networkType\":\"wifi\""))
        assertTrue(wireJson.contains("\"playerState\":\"state=BUFFERING"))

        nextStatus = 400
        assertEquals(ClientLogSendResult.DROP_BAD_BATCH, sdkSender.sendWithStatus(listOf(entry)))

        nextStatus = 503
        assertEquals(ClientLogSendResult.RETRY_LATER, sdkSender.sendWithStatus(listOf(entry)))

        transportIoError = IOException("timeout")
        assertEquals(ClientLogSendResult.RETRY_LATER, sdkSender.sendWithStatus(listOf(entry)))
        transportIoError = null

        config.updateTokenValue(null)
        assertEquals(ClientLogSendResult.RETRY_LATER, sdkSender.sendWithStatus(listOf(entry)))
    }

    private class InMemoryServerConfig(
        initialUrl: String?,
        initialToken: String?,
    ) : ServerConfigDataSource {
        private val urlState = MutableStateFlow(initialUrl.orEmpty())
        private val tokenState = MutableStateFlow(initialToken)
        private val rememberedNas = MutableStateFlow("")
        override val serverUrl: Flow<String> = urlState
        override val rememberedNasUrl: Flow<String> = rememberedNas
        override val token: Flow<String?> = tokenState
        override fun currentToken(): String? = tokenState.value
        override fun currentServerUrl(): String? = urlState.value.ifEmpty { null }
        override suspend fun updateServerUrl(url: String) { urlState.value = url }
        override suspend fun rememberLoginAddress(url: String) = Unit
        override suspend fun updateToken(token: String) { tokenState.value = token }
        override suspend fun clearToken() { tokenState.value = null }
        fun updateTokenValue(token: String?) { tokenState.value = token }
    }
}
