package media.qimeng.app.core.data.events

import kotlinx.coroutines.CompletableDeferred
import kotlinx.coroutines.test.advanceTimeBy
import kotlinx.coroutines.test.advanceUntilIdle
import kotlinx.coroutines.test.runCurrent
import kotlinx.coroutines.test.runTest
import media.qimeng.app.core.model.ViewEventKind
import org.junit.Assert.assertEquals
import org.junit.Test

/**
 * [EventSyncScheduler] 前台防抖合并与 WorkManager 兜底收口单测（P6.5-4a / 根因 #6）：
 * - 启动一次性清理历史退役 `DeviceApplyWorker` 孤儿任务；
 * - 无积压启动/回前台零 WorkManager 唤醒；有历史积压冷启入队一次性兜底；
 * - 4 秒防抖窗合并高频写入为单批 `ViewEventQueue.drain()` 直连出网；
 * - 离场/退后台 `flushNow()` 立即冲刷不额外触发 WorkManager；
 * - 仅在前台发送失败（`keptForRetry > 0`）时转交 WorkManager 兜底重试。
 */
class EventSyncSchedulerTest {

    private class FakeDao : PendingViewEventDao {
        val rows = mutableListOf<PendingViewEventEntity>()
        var nextId = 1L

        override suspend fun insert(entity: PendingViewEventEntity): Long {
            val id = nextId++
            rows += entity.copy(id = id)
            return id
        }

        override suspend fun evictBeyondLimit(limit: Int) {
            if (rows.size <= limit) return
            val keepIds = rows.sortedByDescending { it.id }.take(limit).map { it.id }.toSet()
            rows.removeAll { it.id !in keepIds }
        }

        override suspend fun selectDue(now: Long, limit: Int): List<PendingViewEventEntity> =
            rows.filter { !it.terminal && it.nextAttemptAt <= now }.sortedBy { it.id }.take(limit)

        override suspend fun deleteByIds(ids: List<Long>) {
            rows.removeAll { it.id in ids }
        }

        override suspend fun reschedule(id: Long, nextAttemptAt: Long) {
            val i = rows.indexOfFirst { it.id == id }
            if (i >= 0) rows[i] = rows[i].copy(nextAttemptAt = nextAttemptAt)
        }

        override suspend fun markTerminal(id: Long) {
            val i = rows.indexOfFirst { it.id == id }
            if (i >= 0) rows[i] = rows[i].copy(terminal = true)
        }

        override suspend fun updateClientEventId(id: Long, clientEventId: String) {
            val i = rows.indexOfFirst { it.id == id }
            if (i >= 0) rows[i] = rows[i].copy(clientEventId = clientEventId)
        }

        override suspend fun listAll(): List<PendingViewEventEntity> = rows.sortedBy { it.id }

        var pendingCountError: Throwable? = null

        override suspend fun countPending(): Int {
            pendingCountError?.let { throw it }
            return rows.count { !it.terminal }
        }

        override suspend fun count(): Int = rows.size
    }

    private class FakeWorkEnqueuer : EventSyncWorkEnqueuer {
        var oneTimeEnqueues = 0
        var periodicEnqueues = 0
        var retiredCancelCalls = 0

        override fun enqueueOneTimeSync() {
            oneTimeEnqueues += 1
        }

        override fun ensurePeriodicSync() {
            periodicEnqueues += 1
        }

        override fun cancelRetiredOrphanWorks() {
            retiredCancelCalls += 1
        }
    }

    private suspend fun enqueueSample(queue: ViewEventQueue, assetId: String, kind: ViewEventKind) {
        queue.enqueue(
            assetId = assetId,
            fileName = "$assetId.jpg",
            relPath = "sub/$assetId.jpg",
            kind = kind,
            startedAtMs = 1_000L,
            durationMs = if (kind == ViewEventKind.DWELL) 5_000L else 0L,
            sessionId = "session-1",
        )
    }

    private fun fakeSender(block: suspend (PendingViewEventEntity) -> ViewEventSendResult): ViewEventSender =
        object : ViewEventSender {
            override suspend fun send(event: PendingViewEventEntity): ViewEventSendResult = block(event)
        }

    private fun fixedClock(nowMs: Long = 1_000L): EventClock =
        object : EventClock {
            override fun now(): Long = nowMs
        }

    @Test
    fun `启动清理历史孤儿任务 空队列不唤醒WorkManager 有积压才补发`() = runTest {
        val dao = FakeDao()
        val enqueuer = FakeWorkEnqueuer()
        val queue = ViewEventQueue(dao, fakeSender { ViewEventSendResult.Http(202) }, fixedClock())
        val scheduler = EventSyncScheduler(queue, enqueuer, this)

        scheduler.cancelRetiredWorks()
        scheduler.ensurePeriodicSync()
        scheduler.recoverPendingBacklogOnStartup()
        scheduler.flushPendingIfAny()
        runCurrent()

        assertEquals(1, enqueuer.retiredCancelCalls)
        assertEquals(1, enqueuer.periodicEnqueues)
        assertEquals(0, enqueuer.oneTimeEnqueues)

        // 模拟上次进程崩溃遗留未发送积压：冷启检测后拉起一次性 WorkManager 补传
        enqueueSample(queue, "a1", ViewEventKind.OPEN)
        scheduler.recoverPendingBacklogOnStartup()
        runCurrent()
        assertEquals(1, enqueuer.oneTimeEnqueues)
    }

    @Test
    fun `前台4秒防抖合并连发事件并在flushNow立即冲刷 全程零WorkManager入队`() = runTest {
        val dao = FakeDao()
        val enqueuer = FakeWorkEnqueuer()
        val sentIds = mutableListOf<String>()
        val sender = fakeSender { event ->
            sentIds += event.assetId
            ViewEventSendResult.Http(202)
        }
        val queue = ViewEventQueue(dao, sender, fixedClock())
        val scheduler = EventSyncScheduler(queue, enqueuer, this)

        // t=0..3s 连发 3 条事件：均停留在防抖窗内尚未出网
        enqueueSample(queue, "a1", ViewEventKind.OPEN)
        scheduler.requestSyncNow()
        advanceTimeBy(1_500L)
        enqueueSample(queue, "a1", ViewEventKind.PLAY)
        scheduler.requestSyncNow()
        advanceTimeBy(1_500L)
        enqueueSample(queue, "a1", ViewEventKind.DWELL)
        scheduler.requestSyncNow()
        runCurrent()
        assertEquals(0, sentIds.size)

        // 再过 3999ms 仍未触发；恰满 4000ms 单批出网送达全部 3 条
        advanceTimeBy(EventSyncScheduler.FOREGROUND_SYNC_DEBOUNCE_MS - 1L)
        runCurrent()
        assertEquals(0, sentIds.size)

        advanceTimeBy(1L)
        advanceUntilIdle()
        assertEquals(listOf("a1", "a1", "a1"), sentIds)
        assertEquals(0, dao.countPending())
        assertEquals(0, enqueuer.oneTimeEnqueues)

        // flushNow（离场/退后台）：取消等待中的防抖定时器立即冲刷，不二次重复发送
        enqueueSample(queue, "a2", ViewEventKind.OPEN)
        scheduler.requestSyncNow()
        advanceTimeBy(1_000L)
        scheduler.flushNow()
        advanceUntilIdle()
        assertEquals(4, sentIds.size)
        assertEquals("a2", sentIds.last())
        assertEquals(0, enqueuer.oneTimeEnqueues)
    }

    @Test
    fun `前台发送失败或离线时降级转交WorkManager 且并发请求不中断在途HTTP发送`() = runTest {
        val dao = FakeDao()
        val enqueuer = FakeWorkEnqueuer()
        val inFlightGate = CompletableDeferred<Unit>()
        var failNetwork = false
        var sendAttempts = 0
        val sender = fakeSender {
            sendAttempts += 1
            if (sendAttempts == 1) inFlightGate.await()
            if (failNetwork) ViewEventSendResult.IoError
            else ViewEventSendResult.Http(202)
        }
        val queue = ViewEventQueue(dao, sender, fixedClock())
        val scheduler = EventSyncScheduler(queue, enqueuer, this)

        // 首条开始发送但在途挂起；此时再收到新写入不得取消在途发送
        enqueueSample(queue, "a1", ViewEventKind.OPEN)
        scheduler.flushNow()
        runCurrent()
        assertEquals(1, sendAttempts)

        enqueueSample(queue, "a2", ViewEventKind.DWELL)
        scheduler.flushNow()
        inFlightGate.complete(Unit)
        advanceUntilIdle()
        assertEquals(2, sendAttempts)
        assertEquals(0, dao.countPending())
        assertEquals(0, enqueuer.oneTimeEnqueues)

        // 离线失败路径：keptForRetry > 0 触发 WorkManager 一次性兜底
        failNetwork = true
        enqueueSample(queue, "a3", ViewEventKind.OPEN)
        scheduler.flushNow()
        advanceUntilIdle()
        assertEquals(1, dao.countPending())
        assertEquals(1, enqueuer.oneTimeEnqueues)
    }

    @Test
    fun `pendingCount抛异常时降级WorkManager且不锁死后续requestSyncNow与flushNow`() = runTest {
        val dao = FakeDao()
        val enqueuer = FakeWorkEnqueuer()
        val sentIds = mutableListOf<String>()
        val sender = fakeSender { event ->
            sentIds += event.assetId
            ViewEventSendResult.Http(202)
        }
        val queue = ViewEventQueue(dao, sender, fixedClock())
        val scheduler = EventSyncScheduler(queue, enqueuer, this)

        // 1. flushNow 期间 countPending() 抛非取消异常：降级入队 WorkManager 且复位 drainInFlight
        dao.pendingCountError = IllegalStateException("sqlite busy")
        scheduler.flushNow()
        advanceUntilIdle()
        assertEquals(1, enqueuer.oneTimeEnqueues)
        assertEquals(0, sentIds.size)

        // 2. 故障恢复后 requestSyncNow() 必须仍能正常调度防抖并直连出网
        dao.pendingCountError = null
        enqueueSample(queue, "a1", ViewEventKind.OPEN)
        scheduler.requestSyncNow()
        advanceTimeBy(EventSyncScheduler.FOREGROUND_SYNC_DEBOUNCE_MS)
        advanceUntilIdle()
        assertEquals(listOf("a1"), sentIds)
        assertEquals(0, dao.countPending())
        assertEquals(1, enqueuer.oneTimeEnqueues)

        // 3. requestSyncNow 防抖路径再次遇到 countPending 异常后，后续 flushNow 仍不卡死
        dao.pendingCountError = IllegalStateException("sqlite locked")
        scheduler.requestSyncNow()
        advanceTimeBy(EventSyncScheduler.FOREGROUND_SYNC_DEBOUNCE_MS)
        advanceUntilIdle()
        assertEquals(2, enqueuer.oneTimeEnqueues)

        dao.pendingCountError = null
        enqueueSample(queue, "a2", ViewEventKind.DWELL)
        scheduler.flushNow()
        advanceUntilIdle()
        assertEquals(listOf("a1", "a2"), sentIds)
        assertEquals(0, dao.countPending())
        assertEquals(2, enqueuer.oneTimeEnqueues)
    }

    @Test
    fun `EventSyncWorkSpec包含历史退役DeviceApplyWorker清理名常量`() {
        assertEquals("qm-device-apply", EventSyncWorkSpec.RETIRED_DEVICE_APPLY_NAME)
        assertEquals("qm-device-apply-periodic", EventSyncWorkSpec.RETIRED_DEVICE_APPLY_PERIODIC_NAME)
        assertEquals("qm-device-apply-now", EventSyncWorkSpec.RETIRED_DEVICE_APPLY_NOW_NAME)
        assertEquals("qm-device-apply", EventSyncWorkSpec.RETIRED_DEVICE_APPLY_TAG)
    }
}
