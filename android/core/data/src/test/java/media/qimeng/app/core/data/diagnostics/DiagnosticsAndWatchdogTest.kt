package media.qimeng.app.core.data.diagnostics

import coil3.request.CachePolicy
import kotlinx.coroutines.test.StandardTestDispatcher
import kotlinx.coroutines.test.UnconfinedTestDispatcher
import kotlinx.coroutines.test.runTest
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Rule
import org.junit.Test
import org.junit.rules.TemporaryFolder

/**
 * [DiagnosticsBootstrapper]、[MainThreadWatchdog]、[DiagnosticDeviceContext] 与
 * [CoilErrorLogListener] 综合测试。
 */
class DiagnosticsAndWatchdogTest {

    @get:Rule
    val tmp = TemporaryFolder()

    private class RecordingSender(
        var result: ClientLogSendResult = ClientLogSendResult.RETRY_LATER,
    ) : ClientLogSender {
        val batches = mutableListOf<List<PendingClientLog>>()

        override suspend fun send(events: List<PendingClientLog>): Boolean =
            sendWithStatus(events) == ClientLogSendResult.SUCCESS

        override suspend fun sendWithStatus(events: List<PendingClientLog>): ClientLogSendResult {
            batches += events
            return result
        }
    }

    @Test
    fun `bootstrapper crash handler persists synchronously before network flush and calls previous handler`() {
        val dir = tmp.newFolder("crash-persist")
        val store = FileClientLogStore(dir)
        val offlineSender = RecordingSender(ClientLogSendResult.RETRY_LATER)
        val recorder = ClientLogRecorder(
            sender = offlineSender,
            store = store,
            deviceContext = DiagnosticDeviceContext.EMPTY,
            playerBreadcrumbs = null,
            scopeCoroutineContext = UnconfinedTestDispatcher(),
            clockMs = { 1_765_700_000_000L },
            uuidProvider = { "crash-evt-1" },
        )
        val bootstrapper = DiagnosticsBootstrapper(recorder)

        var previousCalled = false
        var sawPersistedBeforePrevious = false
        val previous = Thread.UncaughtExceptionHandler { _, _ ->
            previousCalled = true
            // 验证崩溃交还系统前，磁盘上已经完整落盘，即使完全断网也不丢
            sawPersistedBeforePrevious = FileClientLogStore(dir).snapshot().any {
                it.eventId == "crash-evt-1" && it.category == ClientLogRecorder.CATEGORY_CRASH
            }
        }

        val handler = bootstrapper.createUncaughtExceptionHandler(previous)
        handler.uncaughtException(
            Thread.currentThread(),
            IllegalStateException("boom token=secret-in-crash"),
        )

        assertTrue(previousCalled)
        assertTrue(sawPersistedBeforePrevious)

        // 模拟进程重启恢复网络后再次创建 recorder，仍可补传上次崩溃记录
        val onlineSender = RecordingSender(ClientLogSendResult.SUCCESS)
        val restartedRecorder = ClientLogRecorder(
            sender = onlineSender,
            store = FileClientLogStore(dir),
            deviceContext = DiagnosticDeviceContext.EMPTY,
            playerBreadcrumbs = null,
            scopeCoroutineContext = UnconfinedTestDispatcher(),
            clockMs = { 1_765_700_010_000L },
            uuidProvider = { "unused" },
        )
        kotlinx.coroutines.runBlocking { restartedRecorder.flushNow(ignoreBackoff = true) }
        val sent = onlineSender.batches.single().single()
        assertEquals("crash-evt-1", sent.eventId)
        assertEquals("crash", sent.category)
        assertFalse(sent.message.contains("secret-in-crash"))
        assertTrue(sent.stack.orEmpty().contains("IllegalStateException"))
    }

    @Test
    fun `bootstrapper crash handler swallows internal errors and always forwards to previous handler`() {
        val failingStore = object : ClientLogStore {
            override fun append(entry: PendingClientLog) = error("disk full")
            override fun snapshot(): List<PendingClientLog> = error("disk full")
            override fun removeProcessed(processed: List<PendingClientLog>) = Unit
            override fun size(): Int = 0
            override fun clear() = Unit
        }
        val recorder = ClientLogRecorder(
            sender = RecordingSender(),
            store = failingStore,
            deviceContext = DiagnosticDeviceContext.EMPTY,
            playerBreadcrumbs = null,
            scopeCoroutineContext = UnconfinedTestDispatcher(),
            clockMs = { 1000L },
            uuidProvider = { "id-1" },
        )
        val bootstrapper = DiagnosticsBootstrapper(recorder)
        var forwarded = false
        val handler = bootstrapper.createUncaughtExceptionHandler { _, _ -> forwarded = true }
        handler.uncaughtException(Thread.currentThread(), RuntimeException("boom"))
        assertTrue(forwarded)
    }

    @Test
    fun `bootstrapper crash handler uses recordSync even when async scope is paused`() {
        val dir = tmp.newFolder("crash-sync-paused")
        val pausedDispatcher = StandardTestDispatcher()
        val recorder = ClientLogRecorder(
            sender = RecordingSender(ClientLogSendResult.RETRY_LATER),
            store = FileClientLogStore(dir),
            deviceContext = DiagnosticDeviceContext.EMPTY,
            playerBreadcrumbs = null,
            scopeCoroutineContext = pausedDispatcher,
            clockMs = { 1_765_700_000_123L },
            uuidProvider = { "crash-sync-1" },
        )
        val bootstrapper = DiagnosticsBootstrapper(recorder)

        var sawPersistedBeforePrevious = false
        val handler = bootstrapper.createUncaughtExceptionHandler { _, _ ->
            sawPersistedBeforePrevious = FileClientLogStore(dir).snapshot().any {
                it.eventId == "crash-sync-1" && it.category == ClientLogRecorder.CATEGORY_CRASH
            }
        }
        handler.uncaughtException(Thread.currentThread(), IllegalStateException("crash-now"))
        assertTrue(sawPersistedBeforePrevious)
    }

    @Test
    fun `watchdog detects stall beyond 2500ms attaches playerState and respects cooldown`() {
        val store = InMemoryClientLogStore()
        val sender = RecordingSender(ClientLogSendResult.RETRY_LATER)
        var nowMs = 1_000L
        val breadcrumbs = PlayerBreadcrumbTracker().apply {
            onAcquire("v-42")
            onPlaybackStateChanged("BUFFERING", 9_000L, playWhenReady = true, isPlaying = false)
            onSurfaceChanged(attached = true, host = "stage")
        }
        val recorder = ClientLogRecorder(
            sender = sender,
            store = store,
            deviceContext = DiagnosticDeviceContext.EMPTY,
            playerBreadcrumbs = breadcrumbs,
            scopeCoroutineContext = UnconfinedTestDispatcher(),
            clockMs = { nowMs },
            uuidProvider = { "anr-$nowMs" },
        )

        var completeProbesImmediately = false
        val pendingMainRunnables = ArrayDeque<Runnable>()
        fun drainMainQueue() {
            while (pendingMainRunnables.isNotEmpty()) {
                pendingMainRunnables.removeFirst().run()
            }
        }

        val watchdog = MainThreadWatchdog(
            recorder = recorder,
            playerBreadcrumbs = breadcrumbs,
            postToMain = { runnable ->
                pendingMainRunnables.addLast(runnable)
                if (completeProbesImmediately) {
                    drainMainQueue()
                }
                true
            },
            mainThreadStackTrace = { "at app.MainActivity.heavyWork(MainActivity.kt:10)" },
            isDebuggerConnected = { false },
            clockMs = { nowMs },
            anrThresholdMs = 2_500L,
            cooldownMs = 60_000L,
        )

        watchdog.start()
        // 首次投递探测 Runnable（主线程假死未执行）
        watchdog.stepOnceForTest()
        assertEquals(0, store.size())

        // 2000ms 未超阈值
        nowMs += 2_000L
        watchdog.stepOnceForTest()
        assertEquals(0, store.size())

        // 2600ms 超阈值：记录一条 category="anr" 含堆栈与播放器状态面包屑
        nowMs += 600L
        watchdog.stepOnceForTest()
        assertEquals(1, store.size())
        val first = store.snapshot().single()
        assertEquals(ClientLogRecorder.CATEGORY_ANR, first.category)
        assertTrue(first.stack.orEmpty().contains("heavyWork"))
        assertTrue(first.playerState.orEmpty().contains("state=BUFFERING"))

        // 主线程恢复（执行队列中挂起的探测 Runnable）后若很快再次卡死（在 60s 冷却期内），不得重复刷屏
        drainMainQueue()
        completeProbesImmediately = true
        watchdog.stepOnceForTest() // 探测完成
        completeProbesImmediately = false
        nowMs += 1_000L
        watchdog.stepOnceForTest() // 投递新探测
        nowMs += 3_000L
        watchdog.stepOnceForTest()
        assertEquals(1, store.size())

        // 越过 60s 冷却期并恢复主线程后再次卡死，允许上报
        nowMs += 60_000L
        drainMainQueue()
        completeProbesImmediately = true
        watchdog.stepOnceForTest()
        completeProbesImmediately = false
        watchdog.stepOnceForTest()
        nowMs += 5_500L
        watchdog.stepOnceForTest()
        assertEquals(2, store.size())
        assertEquals(ClientLogLevel.ERROR, store.snapshot().last().level)

        // stop 后停止监测
        watchdog.stop()
        assertFalse(watchdog.stepOnceForTest())
    }

    @Test
    fun `watchdog onStop and onStart ignores late runnable from prior generation without false ANR`() {
        val store = InMemoryClientLogStore()
        var nowMs = 1_000L
        val recorder = ClientLogRecorder(
            sender = RecordingSender(ClientLogSendResult.RETRY_LATER),
            store = store,
            deviceContext = DiagnosticDeviceContext.EMPTY,
            playerBreadcrumbs = null,
            scopeCoroutineContext = UnconfinedTestDispatcher(),
            clockMs = { nowMs },
            uuidProvider = { "anr-gen-$nowMs" },
        )

        val postedQueue = ArrayDeque<Runnable>()
        val watchdog = MainThreadWatchdog(
            recorder = recorder,
            playerBreadcrumbs = null,
            postToMain = { runnable ->
                postedQueue.addLast(runnable)
                true
            },
            mainThreadStackTrace = { "at app.MainActivity.work(MainActivity.kt:20)" },
            isDebuggerConnected = { false },
            clockMs = { nowMs },
            anrThresholdMs = 2_500L,
            cooldownMs = 0L,
        )

        // 1) 前台投递 probe1 后立即退后台；久停后回前台投递并完成 probe2，此时 probe1 迟到执行不得回退 completedTickId 误报假 ANR
        watchdog.start()
        watchdog.stepOnceForTest()
        assertEquals(1, postedQueue.size)
        val staleProbe1 = postedQueue.removeFirst()

        watchdog.stop()
        nowMs += 10_000L
        watchdog.start()

        watchdog.stepOnceForTest() // 投递 probe2（新代际）
        assertEquals(1, postedQueue.size)
        postedQueue.removeFirst().run() // probe2 正常完成

        staleProbe1.run() // 旧代际 probe1 迟到执行：必须被 generation 门控忽略
        nowMs += 5_000L
        watchdog.stepOnceForTest()
        assertEquals(0, store.size())

        // 2) 若新代际 probe3 确实卡死，旧代际迟到 Runnable 同样不得冒充已完成而掩盖真 ANR
        watchdog.stepOnceForTest() // 投递 probe3（卡死未执行）
        assertEquals(1, postedQueue.size)
        val stalledProbe3 = postedQueue.removeFirst()

        watchdog.stop()
        nowMs += 10_000L
        watchdog.start()

        watchdog.stepOnceForTest() // 投递新代际 probe4（同样卡死）
        assertEquals(1, postedQueue.size)
        stalledProbe3.run() // 旧代际 probe3 迟到执行，不应满足 probe4

        nowMs += 2_600L
        watchdog.stepOnceForTest()
        assertEquals(1, store.size())
    }

    @Test
    fun `device context helpers format app version and model without duplicates and classify network types`() {
        assertEquals("0.2.3 (42)", formatDiagnosticAppVersion("0.2.3", 42L))
        assertEquals("0.2.3", formatDiagnosticAppVersion("0.2.3", null))
        assertEquals("0.2.3", formatDiagnosticAppVersion("0.2.3", 0L))
        assertEquals("0.2.3", formatDiagnosticAppVersion("0.2.3", -5L))
        assertNull(formatDiagnosticAppVersion(null, 42L))
        assertNull(formatDiagnosticAppVersion("   ", 42L))
        val truncatedVersion = formatDiagnosticAppVersion("1.2.3-very-long-version-name-string", 12345L)!!
        assertEquals(ClientLogRecorder.APP_VERSION_MAX_CHARS, truncatedVersion.length)

        assertEquals("Google Pixel 9", formatDiagnosticDeviceModel("Google", "Pixel 9"))
        assertEquals("Google Pixel 9", formatDiagnosticDeviceModel("Google", "Google Pixel 9"))
        assertEquals("Pixel 9", formatDiagnosticDeviceModel(null, "Pixel 9"))
        assertNull(formatDiagnosticDeviceModel(" ", " "))
        assertEquals(64, formatDiagnosticDeviceModel("M".repeat(30), "X".repeat(50))!!.length)

        assertEquals("offline", classifyDiagnosticNetworkType(false, true, true, true, true))
        assertEquals("ethernet", classifyDiagnosticNetworkType(true, true, true, true, false))
        assertEquals("wifi", classifyDiagnosticNetworkType(true, true, true, false, true))
        assertEquals("cellular", classifyDiagnosticNetworkType(true, false, true, false, true))
        assertEquals("vpn", classifyDiagnosticNetworkType(true, false, false, false, true))
        assertEquals("unknown", classifyDiagnosticNetworkType(true, false, false, false, false))
    }

    @Test
    fun `CoilErrorLogListener ignores cache-only requests and redacts sig from image errors`() {
        val store = InMemoryClientLogStore()
        val recorder = ClientLogRecorder(
            sender = RecordingSender(),
            store = store,
            deviceContext = DiagnosticDeviceContext.EMPTY,
            playerBreadcrumbs = null,
            scopeCoroutineContext = UnconfinedTestDispatcher(),
            clockMs = { 2000L },
            uuidProvider = { "img-1" },
        )
        val listener = CoilErrorLogListener(recorder)

        // 仅读缓存请求失败不记入异常通道
        listener.recordFailure(CachePolicy.DISABLED, RuntimeException("cache miss"))
        assertEquals(0, store.size())

        // 正常网络拉图失败记录 category="image" 且 sig= 被彻底擦除
        listener.recordFailure(
            CachePolicy.ENABLED,
            RuntimeException("GET http://192.168.1.9:8420/media/orig/1?exp=17000&sig=supersecret123 failed"),
        )
        assertEquals(1, store.size())
        val logged = store.snapshot().single()
        assertEquals(ClientLogRecorder.CATEGORY_IMAGE, logged.category)
        assertEquals(CoilErrorLogListener.PAGE_IMAGE, logged.page)
        assertFalse(logged.message.contains("supersecret123"))
        assertFalse(logged.stack.orEmpty().contains("supersecret123"))
        assertTrue(logged.message.contains("sig=[REDACTED]"))
    }
}
