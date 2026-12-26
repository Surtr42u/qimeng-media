package media.qimeng.app.core.data.diagnostics

import coil3.request.CachePolicy
import java.io.File
import java.io.IOException
import kotlinx.coroutines.flow.Flow
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.test.StandardTestDispatcher
import kotlinx.coroutines.test.UnconfinedTestDispatcher
import kotlinx.coroutines.test.advanceTimeBy
import kotlinx.coroutines.test.advanceUntilIdle
import kotlinx.coroutines.test.runCurrent
import kotlinx.coroutines.test.runTest
import media.qimeng.app.core.data.prefetch.InteractionState
import media.qimeng.app.core.data.prefetch.SchedulingSignals
import media.qimeng.app.core.data.repository.BusinessApiFactory
import media.qimeng.app.core.network.ServerConfigDataSource
import media.qimeng.sdk.models.DiagnosticBundleTrigger
import okhttp3.Interceptor
import okhttp3.MediaType.Companion.toMediaTypeOrNull
import okhttp3.OkHttpClient
import okhttp3.Protocol
import okhttp3.Response
import okhttp3.ResponseBody.Companion.toResponseBody
import okio.Buffer
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertTrue
import org.junit.Rule
import org.junit.Test
import org.junit.rules.TemporaryFolder

/**
 * 自动诊断包体系综合 JVM 单测（`BL-DIAG-1`）：
 * - [DiagnosticTimelineBuffer] 200 条环形淘汰、脱敏与路由模式记录；
 * - [DiagnosticBundleManager] 5m 冷却 / 15m 指纹去重 / 6 包/h / 20 包/d 配额与单调时钟抗回拨；
 * - [FileDiagnosticBundleStore] 原子落盘、10 份上限、192 KiB 尾部优先裁剪、损坏自愈与非法 ID 拒绝；
 * - 指数退避（30s→60s→5m）、200/201 删盘、400/404 丢弃、429/5xx/IO 重试、崩溃同步落盘；
 * - [SdkDiagnosticBundleSender] 全枚举与字段映射；
 * - [PlayerBreadcrumbTracker] / [CoilErrorLogListener] / [MainThreadWatchdog] 多通道联动触发。
 */
class DiagnosticBundleManagerTest {

    @get:Rule
    val tmp = TemporaryFolder()

    private class FakeBundleSender(
        var defaultResult: DiagnosticBundleSendResult = DiagnosticBundleSendResult.SUCCESS,
    ) : DiagnosticBundleSender {
        val sent = mutableListOf<PendingDiagnosticBundle>()
        val nextResults = ArrayDeque<DiagnosticBundleSendResult>()

        override suspend fun send(bundle: PendingDiagnosticBundle): DiagnosticBundleSendResult {
            sent += bundle
            return if (nextResults.isNotEmpty()) nextResults.removeFirst() else defaultResult
        }
    }

    @Test
    fun `timeline buffer caps at 200 entries redacts secrets and tracks route pattern`() {
        var now = 1_000L
        val buffer = DiagnosticTimelineBuffer(clockMs = { now }, maxEvents = DiagnosticTimelineBuffer.MAX_EVENTS)

        buffer.recordRoute("detail/{assetId}")
        assertEquals("detail/{assetId}", buffer.latestPage())
        buffer.record(
            kind = DiagnosticTimelineBuffer.KIND_NETWORK,
            name = "GET /api/v1/assets",
            durationMs = -5L,
            level = DiagnosticTimelineBuffer.LEVEL_WARN,
            detail = "Authorization: Bearer super-secret-tok sig=abc999 C:\\Users\\alice\\a.mp4",
        )
        repeat(210) { idx ->
            now += 10L
            buffer.record(
                kind = DiagnosticTimelineBuffer.KIND_FRAME,
                name = "jank_$idx",
                durationMs = 120L,
            )
        }

        val snapshot = buffer.snapshot()
        assertEquals(200, snapshot.size)
        assertEquals("jank_10", snapshot.first().name)
        assertEquals("jank_209", snapshot.last().name)
        assertEquals("detail/{assetId}", snapshot.last().page)

        val secretBuffer = DiagnosticTimelineBuffer(clockMs = { 10L }, maxEvents = 10)
        secretBuffer.record(
            kind = DiagnosticTimelineBuffer.KIND_NETWORK,
            name = "GET /media",
            durationMs = -10L,
            detail = "Bearer secret-tok-123 sig=sig-xyz-456 /storage/emulated/0/DCIM/x.jpg",
        )
        val ev = secretBuffer.snapshot().single()
        assertEquals(0L, ev.durationMs)
        assertFalse(ev.detail.orEmpty().contains("secret-tok-123"))
        assertFalse(ev.detail.orEmpty().contains("sig-xyz-456"))
        assertFalse(ev.detail.orEmpty().contains("/storage/emulated"))
    }

    @Test
    fun `manager enforces 5m trigger cooldown 15m fingerprint dedup 6 per hour and 20 per day caps`() = runTest {
        val store = InMemoryDiagnosticBundleStore()
        val sender = FakeBundleSender(DiagnosticBundleSendResult.RETRY_LATER)
        var monoMs = 0L
        var wallMs = 1_765_700_000_000L
        var seq = 0
        val timeline = DiagnosticTimelineBuffer(clockMs = { wallMs }, maxEvents = 200)
        val manager = DiagnosticBundleManager(
            sender = sender,
            store = store,
            timelineBuffer = timeline,
            deviceContext = DiagnosticDeviceContext.EMPTY,
            memoryInfoProvider = DiagnosticMemoryInfoProvider.EMPTY,
            scopeCoroutineContext = UnconfinedTestDispatcher(testScheduler),
            clockMs = { wallMs },
            monotonicClockMs = { monoMs },
            uuidProvider = { "uuid-${++seq}" },
        )

        // 1) 同类触发 5 分钟冷却
        assertTrue(manager.triggerBundle(DiagnosticTrigger.JANK, "jank 1", "fp-a"))
        assertFalse(manager.triggerBundle(DiagnosticTrigger.JANK, "jank 2", "fp-b"))
        monoMs += DiagnosticBundleManager.TRIGGER_COOLDOWN_MS - 1L
        assertFalse(manager.triggerBundle(DiagnosticTrigger.JANK, "jank 3", "fp-b"))

        // 2) 越过 5 分钟但同指纹仍在 15 分钟去重窗口内
        monoMs += 1L
        assertFalse(manager.triggerBundle(DiagnosticTrigger.JANK, "jank dup fp", "fp-a"))
        assertTrue(manager.triggerBundle(DiagnosticTrigger.JANK, "jank new fp", "fp-b"))

        // 3) 越过 15 分钟后同指纹可再次上报；测试单小时 6 包硬顶（第 1..6 包放行，第 7 包拒收）
        val triggers = listOf(
            DiagnosticTrigger.WATCHDOG,
            DiagnosticTrigger.SLOW_IMAGE,
            DiagnosticTrigger.PLAYER_STALL,
            DiagnosticTrigger.PLAYER_ERROR,
        )
        triggers.forEachIndexed { idx, tr ->
            assertTrue(manager.triggerBundle(tr, "evt $idx", "fp-h-$idx"))
        }
        // 已累计 6 包（同一小时内），即便不同 trigger + 不同指纹也必须拒绝
        assertFalse(manager.triggerBundle(DiagnosticTrigger.NETWORK_ERROR, "over hour", "fp-over-hour"))

        // 模拟 NTP 墙钟倒拨 2 小时，单调时钟未过 1 小时仍拒绝
        wallMs -= 2L * DiagnosticBundleManager.HOUR_WINDOW_MS
        assertFalse(manager.triggerBundle(DiagnosticTrigger.NETWORK_ERROR, "wall rollback", "fp-rollback"))

        // 4) 推进单调时钟测试每日 20 包硬顶（当前已记 6 包，再按每小时 5 包发到 20 包）
        var accepted = 6
        var dayStep = 1
        while (accepted < DiagnosticBundleManager.MAX_BUNDLES_PER_DAY) {
            monoMs += DiagnosticBundleManager.HOUR_WINDOW_MS + 1_000L
            val fp = "fp-day-${dayStep++}"
            assertTrue(manager.triggerBundle(DiagnosticTrigger.NETWORK_ERROR, "day $accepted", fp))
            accepted += 1
            if (accepted < DiagnosticBundleManager.MAX_BUNDLES_PER_DAY) {
                monoMs += DiagnosticBundleManager.TRIGGER_COOLDOWN_MS
                assertTrue(manager.triggerBundle(DiagnosticTrigger.JANK, "day $accepted", "j-$dayStep"))
                accepted += 1
            }
        }
        assertEquals(DiagnosticBundleManager.MAX_BUNDLES_PER_DAY, accepted)
        // 越过 1 小时但仍在 24 小时内，第 21 包必须被日配额拦截
        monoMs += DiagnosticBundleManager.HOUR_WINDOW_MS + 1_000L
        assertFalse(manager.triggerBundle(DiagnosticTrigger.CRASH, "over day", "fp-over-day"))

        // 越过 24 小时后配额窗口滑动释放
        monoMs += DiagnosticBundleManager.DAY_WINDOW_MS
        assertTrue(manager.triggerBundle(DiagnosticTrigger.CRASH, "next day", "fp-next-day"))
    }

    @Test
    fun `file store trims oversize bundle keeping newest events enforces 10 files and rejects bad id`() {
        val dir = tmp.newFolder("diag-bundle-store")
        val store = FileDiagnosticBundleStore(dir, maxBundles = 10, maxBundleBytes = 192L * 1024L)

        // 非法 bundleId（路径穿越）直接拒绝落盘
        store.save(sampleBundle(id = "../escape", triggeredAtMs = 1L))
        assertEquals(0, store.count())

        // 超 192 KiB 大包：裁剪后体积 <= 192 KiB 且保留事发最近事件
        val hugeEvents = (0 until 200).map { idx ->
            TimelineEvent(
                tsMs = 1_000L + idx,
                kind = DiagnosticTimelineBuffer.KIND_NETWORK,
                name = "ev-$idx",
                detail = "d".repeat(1_800),
            )
        }
        store.save(sampleBundle(id = "big-bundle-1", triggeredAtMs = 2_000L, events = hugeEvents))
        val bigFile = File(dir, "big-bundle-1.json")
        assertTrue(bigFile.exists())
        assertTrue("size=${bigFile.length()}", bigFile.length() <= FileDiagnosticBundleStore.MAX_BUNDLE_BYTES)
        val reloadedBig = store.listPending().single()
        assertEquals("ev-199", reloadedBig.events.last().name)
        assertTrue(reloadedBig.events.size in 1 until 200)

        // 坏 JSON 文件读取时自动删盘自愈
        File(dir, "corrupt-1.json").writeText("{bad json")
        val healthy = store.listPending()
        assertEquals(1, healthy.size)
        assertFalse(File(dir, "corrupt-1.json").exists())

        // 超过 10 份淘汰最旧，仅保留最新 10 份
        store.clear()
        repeat(13) { idx ->
            val bundle = sampleBundle(id = "b-$idx", triggeredAtMs = 10_000L + idx * 100L)
            store.save(bundle)
            File(dir, "b-$idx.json").setLastModified(10_000L + idx * 100L)
        }
        assertEquals(10, store.count())
        val ids = store.listPending().map { it.bundleId }
        assertEquals((3..12).map { "b-$it" }, ids)
    }

    @Test
    fun `upload lifecycle handles 200 delete 400 drop 429 backoff and foreground flush`() = runTest {
        val store = FileDiagnosticBundleStore(tmp.newFolder("diag-upload"))
        val sender = FakeBundleSender().apply {
            nextResults.addLast(DiagnosticBundleSendResult.RETRY_LATER)    // 429 -> 30s
            nextResults.addLast(DiagnosticBundleSendResult.RETRY_LATER)    // 5xx -> 60s
            nextResults.addLast(DiagnosticBundleSendResult.DROP_PERMANENT) // 400 -> delete bad bundle
            nextResults.addLast(DiagnosticBundleSendResult.SUCCESS)        // 201 -> delete good bundle
        }
        var monoMs = 1_000L
        val manager = DiagnosticBundleManager(
            sender = sender,
            store = store,
            timelineBuffer = DiagnosticTimelineBuffer(clockMs = { monoMs }, maxEvents = 200),
            deviceContext = DiagnosticDeviceContext.EMPTY,
            memoryInfoProvider = DiagnosticMemoryInfoProvider.EMPTY,
            scopeCoroutineContext = UnconfinedTestDispatcher(testScheduler),
            clockMs = { monoMs },
            monotonicClockMs = { monoMs },
            uuidProvider = { "u1" },
        )

        store.save(sampleBundle(id = "bad-400", triggeredAtMs = 100L))
        store.save(sampleBundle(id = "ok-201", triggeredAtMs = 200L))

        manager.flushPending()
        assertEquals(1, sender.sent.size)
        assertEquals(2, store.count())

        // 30s 退避窗口内不重复出网
        advanceTimeBy(29_999L)
        monoMs += 29_999L
        manager.flushPending()
        assertEquals(1, sender.sent.size)

        // 越过 30s 自动重试（仍失败 → 退避升至 60s）
        advanceTimeBy(1L)
        monoMs += 1L
        runCurrent()
        assertEquals(2, sender.sent.size)
        assertEquals(2, store.count())

        // 退避未满时回前台（ON_START -> flushAsync）强制补传：先丢 400 坏包，再成功删 201 好包
        manager.flushAsync()
        advanceUntilIdle()
        assertEquals(4, sender.sent.size)
        assertEquals(0, store.count())
    }

    @Test
    fun `crash bundle persists synchronously even when async scope is paused`() = runTest {
        val dir = tmp.newFolder("diag-crash-sync")
        val paused = StandardTestDispatcher(testScheduler)
        val manager = DiagnosticBundleManager(
            sender = FakeBundleSender(DiagnosticBundleSendResult.RETRY_LATER),
            store = FileDiagnosticBundleStore(dir),
            timelineBuffer = DiagnosticTimelineBuffer(clockMs = { 5_000L }, maxEvents = 200),
            deviceContext = DiagnosticDeviceContext.EMPTY,
            memoryInfoProvider = DiagnosticMemoryInfoProvider.EMPTY,
            scopeCoroutineContext = paused,
            clockMs = { 5_000L },
            monotonicClockMs = { 5_000L },
            uuidProvider = { "crash-uuid-1" },
        )

        assertTrue(
            manager.recordCrashBundleSync(
                summary = "IllegalStateException boom token=secret-tok",
                fingerprint = "crash:IllegalStateException",
                stackDetail = "at app.Main.boom(Main.kt:1)",
            ),
        )
        // 未推进调度器时也必须已在磁盘落盘，且凭据已脱敏
        val saved = FileDiagnosticBundleStore(dir).listPending().single()
        assertEquals(DiagnosticTrigger.CRASH, saved.trigger)
        assertFalse(saved.summary.contains("secret-tok"))
        assertTrue(saved.bundleId.matches(Regex("^[A-Za-z0-9_-]{1,64}$")))
    }

    @Test
    fun `SdkDiagnosticBundleSender maps all triggers and classifies 200 201 400 404 429 503 io`() = runTest {
        var nextStatus = 201
        var ioError: IOException? = null
        var lastBody = ""

        val client = OkHttpClient.Builder()
            .addInterceptor(
                Interceptor { chain ->
                    ioError?.let { throw it }
                    val req = chain.request()
                    val buf = Buffer()
                    req.body?.writeTo(buf)
                    lastBody = buf.readUtf8()
                    val responseBody = if (nextStatus == 200 || nextStatus == 201) {
                        """{"bundleId":"diag-1","receivedAt":"2026-12-20T00:00:00Z","deduplicated":${nextStatus == 200}}"""
                    } else {
                        """{"error":{"code":"ERR","message":"test"}}"""
                    }
                    Response.Builder()
                        .request(req)
                        .protocol(Protocol.HTTP_1_1)
                        .code(nextStatus)
                        .message("test")
                        .body(responseBody.toResponseBody("application/json".toMediaTypeOrNull()))
                        .build()
                },
            )
            .build()

        val config = InMemoryServerConfig(initialUrl = "http://127.0.0.1:1", initialToken = "tok-1")
        val sender = SdkDiagnosticBundleSender(BusinessApiFactory(config, client))

        // 验证全部 8 个触发枚举映射与生成的精确 Kotlin SDK 名称一致
        val expectedEnumMap = listOf(
            DiagnosticTrigger.JANK to DiagnosticBundleTrigger.DiagnosticBundleTriggerJank,
            DiagnosticTrigger.WATCHDOG to DiagnosticBundleTrigger.DiagnosticBundleTriggerWatchdog,
            DiagnosticTrigger.SLOW_IMAGE to DiagnosticBundleTrigger.DiagnosticBundleTriggerSlowImage,
            DiagnosticTrigger.PLAYER_STALL to DiagnosticBundleTrigger.DiagnosticBundleTriggerPlayerStall,
            DiagnosticTrigger.PLAYER_ERROR to DiagnosticBundleTrigger.DiagnosticBundleTriggerPlayerError,
            DiagnosticTrigger.NETWORK_ERROR to DiagnosticBundleTrigger.DiagnosticBundleTriggerNetworkError,
            DiagnosticTrigger.CRASH to DiagnosticBundleTrigger.DiagnosticBundleTriggerCrash,
            DiagnosticTrigger.MANUAL to DiagnosticBundleTrigger.DiagnosticBundleTriggerManual,
        )
        expectedEnumMap.forEach { (domain, sdkEnum) ->
            assertEquals(sdkEnum, sender.toSdkUpload(sampleBundle(id = "diag-1", triggeredAtMs = 1L).copy(trigger = domain)).trigger)
        }
        val sample = sampleBundle(id = "diag-1", triggeredAtMs = 1_765_700_000_000L)
        val mapped = sender.toSdkUpload(sample)
        assertEquals(DiagnosticBundleTrigger.DiagnosticBundleTriggerJank, mapped.trigger)
        assertEquals("diag-1", mapped.bundleId)
        assertEquals(1, mapped.events.size)

        nextStatus = 201
        assertEquals(DiagnosticBundleSendResult.SUCCESS, sender.send(sample))
        assertTrue(lastBody.contains("\"bundleId\":\"diag-1\""))

        nextStatus = 200
        assertEquals(DiagnosticBundleSendResult.SUCCESS, sender.send(sample))

        nextStatus = 400
        assertEquals(DiagnosticBundleSendResult.DROP_PERMANENT, sender.send(sample))

        nextStatus = 404
        assertEquals(DiagnosticBundleSendResult.DROP_PERMANENT, sender.send(sample))

        nextStatus = 429
        assertEquals(DiagnosticBundleSendResult.RETRY_LATER, sender.send(sample))

        nextStatus = 503
        assertEquals(DiagnosticBundleSendResult.RETRY_LATER, sender.send(sample))

        ioError = IOException("timeout")
        assertEquals(DiagnosticBundleSendResult.RETRY_LATER, sender.send(sample))
        ioError = null

        config.updateTokenValue(null)
        assertEquals(DiagnosticBundleSendResult.RETRY_LATER, sender.send(sample))
    }

    @Test
    fun `player coil and watchdog channels trigger corresponding diagnostic bundles`() = runTest {
        var nowMs = 1_000L
        val store = InMemoryDiagnosticBundleStore()
        val timeline = DiagnosticTimelineBuffer(clockMs = { nowMs }, maxEvents = 200)
        val manager = DiagnosticBundleManager(
            sender = FakeBundleSender(DiagnosticBundleSendResult.RETRY_LATER),
            store = store,
            timelineBuffer = timeline,
            deviceContext = DiagnosticDeviceContext.EMPTY,
            memoryInfoProvider = DiagnosticMemoryInfoProvider.EMPTY,
            scopeCoroutineContext = UnconfinedTestDispatcher(testScheduler),
            clockMs = { nowMs },
            monotonicClockMs = { nowMs },
            uuidProvider = { "ch-$nowMs" },
        )

        // 1) PlayerBreadcrumbTracker: 缓冲超 3000ms 触发 PLAYER_STALL + 异常触发 PLAYER_ERROR
        val playerTracker = PlayerBreadcrumbTracker(timeline, manager, clockMs = { nowMs })
        playerTracker.onAcquire("vid-1")
        playerTracker.onPlaybackStateChanged("BUFFERING", 1_000L, playWhenReady = true, isPlaying = false)
        nowMs += 3_500L
        playerTracker.onPlaybackStateChanged("READY", 1_000L, playWhenReady = true, isPlaying = true)
        playerTracker.onPlayerError("ERROR_CODE_IO_TIMEOUT", 1_000L)

        // 2) CoilErrorLogListener: 2000ms 仅写时间线，3500ms 触发 SLOW_IMAGE
        val recorder = ClientLogRecorder(
            sender = object : ClientLogSender {
                override suspend fun send(events: List<PendingClientLog>): Boolean = true
            },
            store = InMemoryClientLogStore(),
            deviceContext = DiagnosticDeviceContext.EMPTY,
            playerBreadcrumbs = null,
            scopeCoroutineContext = UnconfinedTestDispatcher(testScheduler),
            clockMs = { nowMs },
            uuidProvider = { "coil-$nowMs" },
        )
        val coilListener = CoilErrorLogListener(recorder, timeline, manager)
        coilListener.recordSuccess(durationMs = 2_000L, dataSource = "NETWORK")
        assertFalse(store.listPending().any { it.trigger == DiagnosticTrigger.SLOW_IMAGE })
        coilListener.recordSuccess(durationMs = 3_500L, dataSource = "NETWORK")
        coilListener.recordFailure(CachePolicy.DISABLED, RuntimeException("BitmapFactory decode error"))

        // 3) MainThreadWatchdog: 超阈值同步触发 WATCHDOG 诊断包
        val watchdog = MainThreadWatchdog(
            recorder = recorder,
            playerBreadcrumbs = playerTracker,
            postToMain = { true },
            mainThreadStackTrace = { "at app.Ui.draw(Ui.kt:12)" },
            clockMs = { nowMs },
            anrThresholdMs = 2_500L,
            cooldownMs = 0L,
            timelineBuffer = timeline,
            bundleManager = manager,
        )
        watchdog.start()
        watchdog.stepOnceForTest()
        nowMs += 3_000L
        watchdog.stepOnceForTest()

        val triggers = store.listPending().map { it.trigger }.toSet()
        assertTrue(triggers.contains(DiagnosticTrigger.PLAYER_STALL))
        assertTrue(triggers.contains(DiagnosticTrigger.PLAYER_ERROR))
        assertTrue(triggers.contains(DiagnosticTrigger.SLOW_IMAGE))
        assertTrue(triggers.contains(DiagnosticTrigger.WATCHDOG))
        assertNotNull(timeline.snapshot().firstOrNull { it.name == "slow_image" && it.durationMs == 2_000L })
    }

    @Test
    fun `bundle appends sanitized runtime_telemetry event when SchedulingSignals is injected`() = runTest {
        val nowMs = 1_765_700_123_000L
        val store = InMemoryDiagnosticBundleStore()
        val sender = FakeBundleSender(DiagnosticBundleSendResult.SUCCESS)
        val timeline = DiagnosticTimelineBuffer(clockMs = { nowMs }, maxEvents = DiagnosticTimelineBuffer.MAX_EVENTS)
        // 预先填满 200 条事件，验证追加 runtime_telemetry 后仍守住 <= 200 硬顶且保留在末尾
        repeat(DiagnosticTimelineBuffer.MAX_EVENTS) { idx ->
            timeline.record(
                kind = DiagnosticTimelineBuffer.KIND_FRAME,
                name = "ev_$idx",
                durationMs = 16L,
            )
        }
        val signals = SchedulingSignals(
            clockMs = { nowMs },
            heapUsedRatioProvider = { 0.25f },
        ).apply {
            recordTransfer(bytes = 20L * 1024L * 1024L, durationMs = 1_000L)
            beginInteraction("detail:v1", InteractionState.VIDEO_PLAYING)
        }
        val manager = DiagnosticBundleManager(
            sender = sender,
            store = store,
            timelineBuffer = timeline,
            deviceContext = DiagnosticDeviceContext.EMPTY,
            memoryInfoProvider = DiagnosticMemoryInfoProvider.EMPTY,
            scopeCoroutineContext = UnconfinedTestDispatcher(testScheduler),
            clockMs = { nowMs },
            monotonicClockMs = { nowMs },
            uuidProvider = { "telemetry-1" },
            schedulingSignals = signals,
        )

        assertTrue(manager.triggerBundle(DiagnosticTrigger.PLAYER_STALL, "stall", "fp-tel"))
        val sent = sender.sent.single()
        assertEquals(DiagnosticTimelineBuffer.MAX_EVENTS, sent.events.size)
        val telemetry = sent.events.last()
        assertEquals(DiagnosticTimelineBuffer.KIND_NETWORK, telemetry.kind)
        assertEquals("runtime_telemetry", telemetry.name)
        assertEquals(DiagnosticTimelineBuffer.LEVEL_INFO, telemetry.level)
        val detail = telemetry.detail.orEmpty()
        assertTrue(detail.contains("bw=FAST"))
        assertTrue(detail.contains("ewmaKbps="))
        assertTrue(detail.contains("samples=1"))
        assertTrue(detail.contains("mem=NORMAL"))
        assertTrue(detail.contains("ui=VIDEO_PLAYING"))
    }

    private fun sampleBundle(
        id: String,
        triggeredAtMs: Long,
        events: List<TimelineEvent> = listOf(
            TimelineEvent(
                tsMs = triggeredAtMs,
                kind = DiagnosticTimelineBuffer.KIND_FRAME,
                name = "frozen_frame",
                durationMs = 800L,
                level = DiagnosticTimelineBuffer.LEVEL_ERROR,
                detail = "durationMs=800",
                page = "home",
            ),
        ),
    ) = PendingDiagnosticBundle(
        bundleId = id,
        trigger = DiagnosticTrigger.JANK,
        triggeredAtMs = triggeredAtMs,
        summary = "jank burst",
        appVersion = "1.5.0",
        revision = "0d8c3770",
        deviceModel = "Pixel 9",
        osApi = 35,
        networkType = "wifi",
        page = "home",
        memorySummary = DiagnosticMemorySnapshot(javaUsedMb = 42, javaMaxMb = 256, nativeAllocatedMb = 64, trimLevel = 10),
        events = events,
    )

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
