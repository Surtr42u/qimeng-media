package media.qimeng.app.feature.manage

import kotlinx.coroutines.test.advanceUntilIdle
import kotlinx.coroutines.test.runTest
import media.qimeng.app.core.data.events.EventClock
import media.qimeng.app.core.data.events.PendingViewEventDao
import media.qimeng.app.core.data.events.PendingViewEventEntity
import media.qimeng.app.core.data.events.ViewEventOutcome
import media.qimeng.app.core.data.events.ViewEventQueue
import media.qimeng.app.core.data.events.ViewEventSendResult
import media.qimeng.app.core.data.events.ViewEventSender
import media.qimeng.app.core.testing.MainDispatcherRule
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Rule
import org.junit.Test

/**
 * 离线浏览记录手动同步 ViewModel 单测：锁定待传计数加载、成功清零、断网保留重试、
 * 服务端 outcome（合并/未匹配）透出与重试优先展示语义。
 */
class ViewEventSyncViewModelTest {

    @get:Rule
    val mainDispatcherRule = MainDispatcherRule()

    @Test
    fun `浏览数据同步 - 成功后提示同步完成且待上传数清零`() = runTest(mainDispatcherRule.testDispatcher) {
        val dao = FakeEventDao()
        dao.seed("00000000-0000-0000-0000-0000000000a1")
        dao.seed("00000000-0000-0000-0000-0000000000a2")
        val vm = ViewEventSyncViewModel(ViewEventQueue(dao, FakeEventSender(fail = false), clock = FixedEventClock))
        advanceUntilIdle()
        assertEquals(2, vm.uiState.value.pendingEvents)

        vm.syncEventsNow()
        advanceUntilIdle()

        assertEquals("同步完成", vm.uiState.value.eventSyncNote)
        assertEquals(0, vm.uiState.value.pendingEvents)
        assertFalse(vm.uiState.value.eventSyncing)
    }

    @Test
    fun `浏览数据同步 - 网络不通提示保留重试且行不离队`() = runTest(mainDispatcherRule.testDispatcher) {
        val dao = FakeEventDao()
        dao.seed("00000000-0000-0000-0000-0000000000b1")
        val vm = ViewEventSyncViewModel(ViewEventQueue(dao, FakeEventSender(fail = true), clock = FixedEventClock))
        advanceUntilIdle()
        assertEquals(1, vm.uiState.value.pendingEvents)

        vm.syncEventsNow()
        advanceUntilIdle()

        assertEquals("网络不通，1 条稍后自动重试", vm.uiState.value.eventSyncNote)
        assertEquals(1, vm.uiState.value.pendingEvents)
        assertEquals(1, dao.rows.size)
    }

    @Test
    fun `浏览数据同步 - 跨库合并与未匹配计数如实提示`() = runTest(mainDispatcherRule.testDispatcher) {
        val dao = FakeEventDao()
        dao.seed("00000000-0000-0000-0000-0000000000c1", fileName = "封面.png", relPath = "相册/封面.png")
        dao.seed("00000000-0000-0000-0000-0000000000c2", fileName = "封面.png", relPath = "相册/封面.png")
        dao.seed("00000000-0000-0000-0000-0000000000c3", fileName = "孤儿.png", relPath = "相册/孤儿.png")
        val queue = ViewEventQueue(
            dao,
            FakeEventSender(
                fail = false,
                outcomes = ArrayDeque(listOf(ViewEventOutcome.REMAPPED, ViewEventOutcome.REMAPPED, ViewEventOutcome.UNMATCHED)),
            ),
            clock = FixedEventClock,
        )
        val vm = ViewEventSyncViewModel(queue)
        advanceUntilIdle()
        assertEquals(3, vm.uiState.value.pendingEvents)

        vm.syncEventsNow()
        advanceUntilIdle()

        assertEquals(
            "同步完成：2 条已按文件名并入本服务器统计；1 条未匹配到本服务器文件（未计入统计）",
            vm.uiState.value.eventSyncNote,
        )
        assertEquals(0, vm.uiState.value.pendingEvents)
    }

    @Test
    fun `浏览数据同步 - 仅合并或仅未匹配各走单类文案，ok仍是同步完成`() = runTest(mainDispatcherRule.testDispatcher) {
        val mergedDao = FakeEventDao()
        mergedDao.seed("00000000-0000-0000-0000-0000000000d1", fileName = "封面.png")
        val mergedVm = ViewEventSyncViewModel(
            ViewEventQueue(mergedDao, FakeEventSender(false, ArrayDeque(listOf(ViewEventOutcome.REMAPPED))), clock = FixedEventClock),
        )
        advanceUntilIdle()
        mergedVm.syncEventsNow()
        advanceUntilIdle()
        assertEquals("同步完成：1 条已按文件名并入本服务器统计", mergedVm.uiState.value.eventSyncNote)

        val unmatchedDao = FakeEventDao()
        unmatchedDao.seed("00000000-0000-0000-0000-0000000000d2", fileName = "孤儿.png")
        val unmatchedVm = ViewEventSyncViewModel(
            ViewEventQueue(unmatchedDao, FakeEventSender(false, ArrayDeque(listOf(ViewEventOutcome.UNMATCHED))), clock = FixedEventClock),
        )
        advanceUntilIdle()
        unmatchedVm.syncEventsNow()
        advanceUntilIdle()
        assertEquals("同步完成：1 条未匹配到本服务器文件（未计入统计）", unmatchedVm.uiState.value.eventSyncNote)

        val okDao = FakeEventDao()
        okDao.seed("00000000-0000-0000-0000-0000000000d3")
        val okVm = ViewEventSyncViewModel(
            ViewEventQueue(okDao, FakeEventSender(false, ArrayDeque(listOf(ViewEventOutcome.OK))), clock = FixedEventClock),
        )
        advanceUntilIdle()
        okVm.syncEventsNow()
        advanceUntilIdle()
        assertEquals("同步完成", okVm.uiState.value.eventSyncNote)
    }

    @Test
    fun `浏览数据同步 - 重试与终局提示优先于跨库合并计数`() = runTest(mainDispatcherRule.testDispatcher) {
        val dao = FakeEventDao()
        dao.seed("00000000-0000-0000-0000-0000000000e1", fileName = "封面.png")
        dao.seed("00000000-0000-0000-0000-0000000000e2", fileName = "正片.mp4")
        var calls = 0
        val sender = object : ViewEventSender {
            override suspend fun send(event: PendingViewEventEntity): ViewEventSendResult {
                calls += 1
                return if (calls == 1) {
                    ViewEventSendResult.Http(202, ViewEventOutcome.REMAPPED)
                } else {
                    ViewEventSendResult.IoError
                }
            }
        }
        val vm = ViewEventSyncViewModel(ViewEventQueue(dao, sender, clock = FixedEventClock))
        advanceUntilIdle()

        vm.syncEventsNow()
        advanceUntilIdle()

        assertEquals("网络不通，1 条稍后自动重试", vm.uiState.value.eventSyncNote)
        assertEquals(1, vm.uiState.value.pendingEvents)
    }

    private suspend fun FakeEventDao.seed(
        rowId: String,
        fileName: String = "",
        relPath: String = "",
    ) = insert(
        PendingViewEventEntity(
            assetId = "00000000-0000-0000-0000-000000000001",
            kind = "OPEN",
            startedAt = 1L,
            durationMs = 0L,
            sessionId = "s",
            createdAt = 1L,
            clientEventId = rowId,
            fileName = fileName,
            relPath = relPath,
        ),
    )
}

private class FakeEventDao : PendingViewEventDao {
    val rows = mutableListOf<PendingViewEventEntity>()
    private var nextId = 1L

    override suspend fun insert(entity: PendingViewEventEntity): Long {
        val id = nextId++
        rows += entity.copy(id = id)
        return id
    }

    override suspend fun evictBeyondLimit(limit: Int) {
        if (rows.size <= limit) return
        val keep = rows.sortedByDescending { it.id }.take(limit).map { it.id }.toSet()
        rows.removeAll { it.id !in keep }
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

    override suspend fun countPending(): Int = rows.count { !it.terminal }

    override suspend fun count(): Int = rows.size
}

private object FixedEventClock : EventClock {
    override fun now(): Long = 0L
}

private class FakeEventSender(
    private val fail: Boolean,
    private val outcomes: ArrayDeque<ViewEventOutcome?> = ArrayDeque(),
) : ViewEventSender {
    override suspend fun send(event: PendingViewEventEntity): ViewEventSendResult = when {
        fail -> ViewEventSendResult.IoError
        outcomes.isNotEmpty() -> ViewEventSendResult.Http(202, outcomes.removeFirst())
        else -> ViewEventSendResult.Http(202)
    }
}
