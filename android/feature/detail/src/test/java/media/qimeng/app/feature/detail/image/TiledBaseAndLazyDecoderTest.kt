package media.qimeng.app.feature.detail.image

import android.content.ComponentCallbacks2
import media.qimeng.app.core.data.prefetch.MemoryPressure
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertSame
import org.junit.Assert.assertTrue
import org.junit.Test

/**
 * 超大图适配底图有界 LRU 缓存与懒初始化 `BitmapRegionDecoder` 状态机纯 JVM 单测。
 */
class TiledBaseAndLazyDecoderTest {

    @Test
    fun `底图缓存严格遵守2张与32MiB双上限LRU淘汰`() {
        val mib = 1024L * 1024L
        val cache = BoundedTiledBaseCacheCore<String>()
        assertEquals(2, cache.maxEntries)
        assertEquals(32L * mib, cache.maxBytes)

        assertTrue(cache.put("k1", "base1", 12L * mib))
        assertTrue(cache.put("k2", "base2", 12L * mib))
        assertEquals(2, cache.size)
        assertEquals(24L * mib, cache.currentBytes)

        // 访问 k1 使其成为最近使用，放入 k3（12 MiB）应淘汰最久未用的 k2
        assertEquals("base1", cache.get("k1"))
        assertTrue(cache.put("k3", "base3", 12L * mib))
        assertEquals(2, cache.size)
        assertEquals(24L * mib, cache.currentBytes)
        assertNull(cache.get("k2"))
        assertEquals("base1", cache.get("k1"))
        assertEquals("base3", cache.get("k3"))

        // 放入 24 MiB 条目 k4 超 32 MiB 字节上限：连带淘汰最旧项 k1（12+24=36 > 32），仅保留 k4（24 MiB）
        // 先触碰 k3 保证 k1 最旧
        assertEquals("base3", cache.get("k3"))
        assertTrue(cache.put("k4", "base4", 24L * mib))
        assertEquals(1, cache.size)
        assertEquals(24L * mib, cache.currentBytes)
        assertNull(cache.get("k1"))
        assertNull(cache.get("k3"))
        assertEquals("base4", cache.get("k4"))

        // 单条超过 32 MiB 拒绝写入且不破坏现有条目
        assertFalse(cache.put("oversized", "tooBig", 33L * mib))
        assertEquals("base4", cache.get("k4"))
    }

    @Suppress("DEPRECATION")
    @Test
    fun `底图缓存响应内存压力与onTrimMemory立即清空`() {
        val mib = 1024L * 1024L
        val cache = BoundedTiledBaseCacheCore<String>()
        cache.put("k1", "base1", 8L * mib)

        // NORMAL 保持缓存
        cache.onMemoryPressure(MemoryPressure.NORMAL)
        assertEquals("base1", cache.get("k1"))

        // MODERATE / CRITICAL 立即清空
        cache.onMemoryPressure(MemoryPressure.MODERATE)
        assertEquals(0, cache.size)
        assertEquals(0L, cache.currentBytes)

        cache.put("k2", "base2", 8L * mib)
        cache.onMemoryPressure(MemoryPressure.CRITICAL)
        assertEquals(0, cache.size)

        // onTrimMemory: TRIM_HALF（RUNNING_MODERATE / UI_HIDDEN）与 CLEAR（RUNNING_CRITICAL / COMPLETE）均立即清空
        val trimLevels = listOf(
            ComponentCallbacks2.TRIM_MEMORY_RUNNING_MODERATE,
            ComponentCallbacks2.TRIM_MEMORY_UI_HIDDEN,
            ComponentCallbacks2.TRIM_MEMORY_RUNNING_CRITICAL,
            ComponentCallbacks2.TRIM_MEMORY_COMPLETE,
        )
        for (level in trimLevels) {
            cache.put("k", "base", 8L * mib)
            cache.onTrimMemory(level)
            assertEquals("level=$level 必须清空底图缓存", 0, cache.size)
            assertEquals(0L, cache.currentBytes)
        }

        // 无关 level（NONE）保持不变
        cache.put("keep", "base", 8L * mib)
        cache.onTrimMemory(-1)
        assertEquals("base", cache.get("keep"))
    }

    @Test
    fun `懒初始化区域解码器状态机 - 首帧零初始化 放大单飞并重放最新视口`() {
        val state = LazyRegionDecoderState<String>()
        val fitViewport = ViewportSnapshot(0f, 0f, 8192f, 8192f, displayScale = 0.13f)

        // 未放大（planSampleSize == baseLayerSampleSize）：绝不触发初始化
        assertEquals(
            LazyDecoderDispatch.BASE_ONLY,
            state.onViewportRequested(fitViewport, planSampleSize = 4, baseLayerSampleSize = 4, hasTiles = false).dispatch,
        )
        assertNull(state.decoder)

        // 首次放大（planSampleSize < baseLayerSampleSize）：单飞启动初始化
        val zoomViewport1 = ViewportSnapshot(1000f, 1000f, 2500f, 2500f, displayScale = 0.8f)
        val req1 = state.onViewportRequested(zoomViewport1, planSampleSize = 1, baseLayerSampleSize = 4, hasTiles = true)
        assertEquals(LazyDecoderDispatch.START_INIT, req1.dispatch)

        // 初始化途中再次拖拽/缩放：不重复启动初始化，但递增序号并刷新 lastViewport
        val zoomViewport2 = ViewportSnapshot(2000f, 2000f, 3100f, 3100f, displayScale = 1.0f)
        val req2 = state.onViewportRequested(zoomViewport2, planSampleSize = 1, baseLayerSampleSize = 4, hasTiles = true)
        assertEquals(LazyDecoderDispatch.INIT_IN_FLIGHT, req2.dispatch)
        assertTrue(req2.seq > req1.seq)

        // 初始化完成：安装解码器并返回最新 zoomViewport2 与其期望序号
        val fakeDecoder = "FakeRegionDecoder"
        val initResult = state.onInitSucceeded(fakeDecoder)
        assertTrue(initResult.installed)
        assertEquals(zoomViewport2, initResult.replayViewport)
        assertEquals(req2.seq, initResult.expectedSeq)
        assertTrue(state.isViewportCurrent(initResult.expectedSeq))
        assertSame(fakeDecoder, state.decoder)

        // 后续放大直接进瓦片解码
        assertEquals(
            LazyDecoderDispatch.DECODE_TILES,
            state.onViewportRequested(zoomViewport2, planSampleSize = 1, baseLayerSampleSize = 4, hasTiles = true).dispatch,
        )

        // release() 精确返回一次解码器供回收，二次调用幂等返回 null
        assertSame(fakeDecoder, state.release())
        assertNull(state.release())
        assertTrue(state.isReleased)
    }

    @Test
    fun `懒初始化完成后主线程推进新视口 - 旧重放序号失效被跳过不覆写新视口`() {
        val state = LazyRegionDecoderState<String>()
        val zoomViewport = ViewportSnapshot(1000f, 1000f, 2000f, 2000f, displayScale = 1.0f)
        val req1 = state.onViewportRequested(zoomViewport, planSampleSize = 1, baseLayerSampleSize = 4, hasTiles = true)
        assertEquals(LazyDecoderDispatch.START_INIT, req1.dispatch)

        // 后台线程完成初始化并拿到期望重放序号 expectedSeq == req1.seq
        val initResult = state.onInitSucceeded("FakeDecoder")
        assertTrue(initResult.installed)
        assertEquals(req1.seq, initResult.expectedSeq)
        assertTrue(state.isViewportCurrent(initResult.expectedSeq))

        // 在后台线程真正执行重放前，主线程已将视口缩回适配屏（推进到新序号 req2.seq）
        val fitBackViewport = ViewportSnapshot(0f, 0f, 8192f, 8192f, displayScale = 0.13f)
        val req2 = state.onViewportRequested(fitBackViewport, planSampleSize = 4, baseLayerSampleSize = 4, hasTiles = false)
        assertEquals(LazyDecoderDispatch.BASE_ONLY, req2.dispatch)
        assertTrue(req2.seq > initResult.expectedSeq)

        // 旧重放的 expectedSeq 立即失效，守卫跳过重放，绝不覆写主线程最新视口/层级
        assertFalse(state.isViewportCurrent(initResult.expectedSeq))
        assertTrue(state.isViewportCurrent(req2.seq))
        assertEquals(fitBackViewport, state.lastViewport)
    }

    @Test
    fun `懒初始化区域解码器状态机 - 不支持格式永久降级且release竞态不泄漏迟到解码器`() {
        // 1. 不支持格式（如冷门编码）：标记 decoderUnsupported 后不再重复尝试初始化
        val unsupportedState = LazyRegionDecoderState<String>()
        val zoomViewport = ViewportSnapshot(0f, 0f, 1000f, 1000f, displayScale = 1.0f)
        assertEquals(
            LazyDecoderDispatch.START_INIT,
            unsupportedState.onViewportRequested(zoomViewport, planSampleSize = 1, baseLayerSampleSize = 4, hasTiles = true).dispatch,
        )
        unsupportedState.onInitFailed()
        assertTrue(unsupportedState.decoderUnsupported)
        assertEquals(
            LazyDecoderDispatch.UNSUPPORTED_OR_RELEASED,
            unsupportedState.onViewportRequested(zoomViewport, planSampleSize = 1, baseLayerSampleSize = 4, hasTiles = true).dispatch,
        )

        // 2. 初始化在途期间调用 release()：迟到的解码器必须被拒装（installed=false）供调用方立即回收
        val racingState = LazyRegionDecoderState<String>()
        assertEquals(
            LazyDecoderDispatch.START_INIT,
            racingState.onViewportRequested(zoomViewport, planSampleSize = 1, baseLayerSampleSize = 4, hasTiles = true).dispatch,
        )
        assertNull(racingState.release())
        val lateInit = racingState.onInitSucceeded("LateDecoder")
        assertFalse(lateInit.installed)
        assertNull(lateInit.replayViewport)
        assertNull(racingState.decoder)
    }

    @Test
    fun `computeImageDecoderTargetSize 原样保留小图并等比缩放超大图且短边至少为1`() {
        // 长边 ≤ maxLongEdge：原样返回，不放大
        assertEquals(1920 to 1080, computeImageDecoderTargetSize(1920, 1080))
        assertEquals(2048 to 2048, computeImageDecoderTargetSize(2048, 2048))
        assertEquals(1000 to 2048, computeImageDecoderTargetSize(1000, 2048))

        // 横向超大图：宽精确等于 2048，高等比缩放
        assertEquals(2048 to 1024, computeImageDecoderTargetSize(8000, 4000))
        assertEquals(2048 to 1365, computeImageDecoderTargetSize(6000, 4000))

        // 纵向超大图：高精确等于 2048，宽等比缩放
        assertEquals(1024 to 2048, computeImageDecoderTargetSize(4000, 8000))
        assertEquals(1536 to 2048, computeImageDecoderTargetSize(6000, 8000))

        // 极端宽高比长图：短边 coerceAtLeast(1)，绝不返回 0 引发 ImageDecoder 异常
        assertEquals(2048 to 1, computeImageDecoderTargetSize(20000, 1))
        assertEquals(1 to 2048, computeImageDecoderTargetSize(1, 20000))

        // 自定义上限与异常非正输入兜底
        assertEquals(1024 to 512, computeImageDecoderTargetSize(4000, 2000, maxLongEdge = 1024))
        assertEquals(1 to 1, computeImageDecoderTargetSize(0, -10))
    }
}
