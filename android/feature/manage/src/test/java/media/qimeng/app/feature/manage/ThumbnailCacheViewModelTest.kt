package media.qimeng.app.feature.manage

import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.test.UnconfinedTestDispatcher
import media.qimeng.app.core.data.prefetch.PrefetchRevisionRecord
import media.qimeng.app.core.data.prefetch.PrefetchRevisionStore
import media.qimeng.app.core.data.prefetch.PrefetchUiState
import media.qimeng.app.core.data.prefetch.ThumbnailPrefetchMonitor
import media.qimeng.app.core.data.repository.CoilCacheManager
import media.qimeng.app.core.testing.MainDispatcherRule
import org.junit.Assert.assertEquals
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Rule
import org.junit.Test

/**
 * 缩略图缓存页 VM 状态机锁定（D-04 单一缓存池收口）：
 * 统计读取、读失败降级 null、清空并失效预取修订号、预取状态只读透出与进度重采样。
 */
class ThumbnailCacheViewModelTest {

    @get:Rule
    val mainDispatcherRule = MainDispatcherRule()

    @OptIn(kotlinx.coroutines.ExperimentalCoroutinesApi::class)
    private val ioDispatcher = UnconfinedTestDispatcher(mainDispatcherRule.testDispatcher.scheduler)

    private fun driveIdle() = mainDispatcherRule.testDispatcher.scheduler.advanceUntilIdle()

    private class FakeCoilCacheManager(
        var size: Long = 1234L,
        var count: Int = 42,
    ) : CoilCacheManager {
        var clearedCount = 0
        var errorOnRead: Throwable? = null

        override fun clear() {
            clearedCount++
            size = 0L
            count = 0
        }

        override fun sizeBytes(): Long {
            errorOnRead?.let { throw it }
            return size
        }

        override fun fileCount(): Int {
            errorOnRead?.let { throw it }
            return count
        }
    }

    private class FakePrefetchMonitor(
        initial: PrefetchUiState = PrefetchUiState.Idle,
    ) : ThumbnailPrefetchMonitor {
        override val state = MutableStateFlow(initial)
    }

    private class FakePrefetchRevisionStore : PrefetchRevisionStore {
        var stored: PrefetchRevisionRecord? = null
        var clearedCount = 0

        override suspend fun lastDone(): PrefetchRevisionRecord? = stored

        override suspend fun setLastDone(record: PrefetchRevisionRecord, sampleUrls: Set<String>) {
            stored = record
        }

        override suspend fun storedSample(): Set<String> = emptySet()

        override suspend fun clear() {
            stored = null
            clearedCount++
        }
    }

    private fun newViewModel(
        coil: FakeCoilCacheManager = FakeCoilCacheManager(),
        prefetch: FakePrefetchMonitor = FakePrefetchMonitor(),
        revisionStore: FakePrefetchRevisionStore = FakePrefetchRevisionStore(),
    ) = ThumbnailCacheViewModel(coil, prefetch, revisionStore, ioDispatcher)

    @Test
    fun `init读取缓存统计`() {
        val viewModel = newViewModel()
        driveIdle()
        val state = viewModel.uiState.value
        assertEquals(1234L, state.sizeBytes)
        assertEquals(42, state.fileCount)
    }

    @Test
    fun `读失败降级null不崩`() {
        val viewModel = newViewModel(coil = FakeCoilCacheManager().apply { errorOnRead = RuntimeException("boom") })
        driveIdle()
        val state = viewModel.uiState.value
        assertNull(state.sizeBytes)
        assertNull(state.fileCount)
    }

    @Test
    fun `清空缓存归零核对并失效预取修订号`() {
        val coil = FakeCoilCacheManager()
        val store = FakePrefetchRevisionStore().apply {
            stored = PrefetchRevisionRecord(serverKey = "http://stub.local", revision = 42L)
        }
        val viewModel = newViewModel(coil = coil, revisionStore = store)
        driveIdle()

        viewModel.clearCache()
        driveIdle()

        assertEquals(1, coil.clearedCount)
        assertEquals(0L, viewModel.uiState.value.sizeBytes)
        assertEquals(0, viewModel.uiState.value.fileCount)
        assertEquals(1, store.clearedCount)
        assertNull(store.stored)
    }

    @Test
    fun `预取状态只读透出`() {
        val viewModel = newViewModel(
            prefetch = FakePrefetchMonitor(PrefetchUiState.Running(done = 10, total = 20)),
        )
        driveIdle()
        val state = viewModel.prefetchState.value
        assertTrue(state is PrefetchUiState.Running)
        val running = state as PrefetchUiState.Running
        assertEquals(10, running.done)
        assertEquals(20, running.total)
    }

    @Test
    fun `预取跳过态只读透出`() {
        val coil = FakeCoilCacheManager(count = 42)
        val monitor = FakePrefetchMonitor()
        val viewModel = newViewModel(coil = coil, prefetch = monitor)
        driveIdle()
        monitor.state.value = PrefetchUiState.Skipped
        driveIdle()
        assertTrue(viewModel.prefetchState.value is PrefetchUiState.Skipped)
        assertEquals(42, viewModel.uiState.value.fileCount)
    }

    @Test
    fun `预取进行中文件数占用随进度重采样刷新`() {
        val coil = FakeCoilCacheManager(count = 0)
        val monitor = FakePrefetchMonitor()
        val viewModel = newViewModel(coil = coil, prefetch = monitor)
        driveIdle()
        assertEquals(0, viewModel.uiState.value.fileCount)

        monitor.state.value = PrefetchUiState.Running(done = 1, total = 50)
        coil.count = 1
        driveIdle()
        assertEquals(1, viewModel.uiState.value.fileCount)

        monitor.state.value = PrefetchUiState.Done(done = 50, total = 50)
        coil.count = 50
        driveIdle()
        assertEquals(50, viewModel.uiState.value.fileCount)
    }
}
