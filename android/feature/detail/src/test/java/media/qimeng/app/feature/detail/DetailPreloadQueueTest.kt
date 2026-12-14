package media.qimeng.app.feature.detail

import org.junit.Assert.assertEquals
import org.junit.Test

class DetailPreloadQueueTest {
    private val a = DetailPreloadTarget("a", "a.orig", false)
    private val b = DetailPreloadTarget("b", "b.orig", false)

    private class Requests(initialConcurrency: Int = 1) {
        val started = mutableListOf<DetailPreloadTarget>()
        val cancelled = mutableListOf<DetailPreloadTarget>()
        val callbacks = mutableListOf<() -> Unit>()
        val queue = DetailPreloadQueue(initialMaxConcurrency = initialConcurrency) { target, finished ->
            started += target
            callbacks += finished
            val cancel: () -> Unit = { cancelled += target }
            cancel
        }
    }

    @Test
    fun growingTargetListKeepsInFlightAndRunsSerially() {
        val r = Requests()
        r.queue.update(listOf(a), true)
        r.queue.update(listOf(a, b), true)
        assertEquals(listOf(a), r.started)
        assertEquals(emptyList<DetailPreloadTarget>(), r.cancelled)
        r.callbacks[0]()
        assertEquals(listOf(a, b), r.started)
        r.callbacks[1]()
        r.queue.update(listOf(a, b), true)
        assertEquals(listOf(a, b), r.started)
    }

    @Test
    fun metadataBackfillDoesNotRestartSameMediaUrl() {
        val r = Requests()
        val measured = a.copy(sizeBytes = 1024, dims = ImageDims(512, 512))
        r.queue.update(listOf(a), true)
        r.queue.update(listOf(measured, b), true)
        assertEquals(listOf(a), r.started)
        assertEquals(emptyList<DetailPreloadTarget>(), r.cancelled)
        r.callbacks[0]()
        r.callbacks[1]()
        r.queue.update(listOf(measured, b), true)
        assertEquals(listOf(a, b), r.started)
    }

    @Test
    fun currentImageAndPausedScreenBlockPreloadAndLateCompletion() {
        val r = Requests()
        r.queue.update(listOf(a, b), false)
        assertEquals(0, r.started.size)
        r.queue.update(listOf(a, b), true)
        r.queue.pause()
        r.callbacks[0]()
        assertEquals(listOf(a), r.started)
        assertEquals(listOf(a), r.cancelled)
        r.queue.update(listOf(a, b), true)
        r.callbacks[0]() // 旧请求的第二次迟到回调仍不能完成新任务。
        assertEquals(listOf(a, a), r.started)
        r.callbacks[1]()
        assertEquals(listOf(a, a, b), r.started)
    }

    @Test
    fun changedUrlAndRemovedTargetCancelOnlyTheirOwnRequest() {
        val r = Requests()
        val replaced = a.copy(url = "a.new")
        r.queue.update(listOf(a, b), true)
        r.queue.update(listOf(replaced, b), true)
        assertEquals(listOf(a), r.cancelled)
        r.callbacks[0]()
        assertEquals(listOf(a, replaced), r.started)
        r.queue.update(listOf(b), true)
        assertEquals(listOf(a, replaced), r.cancelled)
        assertEquals(listOf(a, replaced, b), r.started)
        r.queue.clear()
        r.callbacks.last()()
        assertEquals(listOf(a, replaced, b), r.started)
    }

    @Test
    fun synchronousMemoryHitsDoNotCancelNextTaskOrLoop() {
        val started = mutableListOf<DetailPreloadTarget>()
        val released = mutableListOf<DetailPreloadTarget>()
        val queue = DetailPreloadQueue { target, finished ->
            started += target
            finished()
            val cancel: () -> Unit = { released += target }
            cancel
        }
        queue.update(listOf(a, b), true)
        queue.update(listOf(a, b), true)
        assertEquals(listOf(a, b), started)
        assertEquals(setOf(a, b), released.toSet())
    }

    @Test
    fun twoSlotConcurrencyRunsTwoTasksInParallelAndAdvances() {
        val c = DetailPreloadTarget("c", "c.orig", false)
        val r = Requests(initialConcurrency = 2)
        r.queue.update(listOf(a, b, c), true)
        assertEquals(listOf(a, b), r.started)
        r.callbacks[1]()
        assertEquals(listOf(a, b, c), r.started)
        r.callbacks[0]()
        r.callbacks[2]()
        r.queue.update(listOf(a, b, c), true)
        assertEquals(listOf(a, b, c), r.started)
    }

    @Test
    fun dynamicConcurrencyUpgradeAndDowngradeRespectsInFlight() {
        val c = DetailPreloadTarget("c", "c.orig", false)
        val r = Requests(initialConcurrency = 1)
        r.queue.update(listOf(a, b, c), true, maxConcurrency = 1)
        assertEquals(listOf(a), r.started)

        // 切至非计费 Wi-Fi：升级并发度 2，立即补起第二路而不取消在途 a
        r.queue.update(listOf(a, b, c), true, maxConcurrency = 2)
        assertEquals(listOf(a, b), r.started)
        assertEquals(emptyList<DetailPreloadTarget>(), r.cancelled)

        // 退回蜂窝 1 路：保留已在途的 a/b，完成后仅单路接续 c
        r.queue.update(listOf(a, b, c), true, maxConcurrency = 1)
        r.callbacks[0]()
        assertEquals(listOf(a, b), r.started)
        r.callbacks[1]()
        assertEquals(listOf(a, b, c), r.started)
    }

    @Test
    fun preloadModeDowngradeCancelsPreviousTaskAndStartsNewMode() {
        val r = Requests()
        val diskOnlyA = a.copy(mode = PreloadMode.DISK_ONLY)
        r.queue.update(listOf(a), true)
        assertEquals(listOf(a), r.started)

        r.queue.update(listOf(diskOnlyA), true)
        assertEquals(listOf(a), r.cancelled)
        assertEquals(listOf(a, diskOnlyA), r.started)
    }
}
