package media.qimeng.app.feature.detail.video

import androidx.media3.common.C
import androidx.media3.common.Timeline
import androidx.media3.common.util.UnstableApi
import androidx.media3.exoplayer.LoadControl
import androidx.media3.exoplayer.analytics.PlayerId
import androidx.media3.exoplayer.source.MediaSource.MediaPeriodId
import androidx.media3.exoplayer.source.TrackGroupArray
import media.qimeng.app.core.data.prefetch.BandwidthTier
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertTrue
import org.junit.Test

/**
 * [AdaptiveVideoBufferPolicy] 与 [RebufferDetector] 纯 JVM 单测（P6.5-4c / D-23 #4 / 根因 #11）：
 * 验证 FAST/MEDIUM/SLOW 三档参数、24~32 MiB 硬顶不越界、重缓冲自动升档、seek 豁免、
 * 以及 `prioritizeTimeOverSizeThresholds = false` 字节上限优先阻断狂拉。
 */
class AdaptiveVideoLoadControlTest {

    @Test
    fun `FAST MEDIUM SLOW三档参数与24至32MiB硬顶严格对齐且字节优先`() {
        var tier = BandwidthTier.FAST
        val policy = AdaptiveVideoBufferPolicy { tier }

        val fast = policy.currentProfile()
        assertEquals(VideoBufferTier.FAST, fast.tier)
        assertEquals(10_000, fast.minBufferMs)
        assertEquals(15_000, fast.maxBufferMs)
        assertEquals(1_000, fast.bufferForPlaybackMs)
        assertEquals(2_000, fast.bufferForPlaybackAfterRebufferMs)
        assertEquals(24 * 1024 * 1024, fast.targetBufferBytes)
        assertFalse(fast.prioritizeTimeOverSizeThresholds)

        tier = BandwidthTier.MEDIUM
        val medium = policy.currentProfile()
        assertEquals(VideoBufferTier.MEDIUM, medium.tier)
        assertEquals(12_000, medium.minBufferMs)
        assertEquals(20_000, medium.maxBufferMs)
        assertEquals(1_500, medium.bufferForPlaybackMs)
        assertEquals(2_500, medium.bufferForPlaybackAfterRebufferMs)
        assertEquals(28 * 1024 * 1024, medium.targetBufferBytes)
        assertFalse(medium.prioritizeTimeOverSizeThresholds)

        tier = BandwidthTier.SLOW
        val slow = policy.currentProfile()
        assertEquals(VideoBufferTier.SLOW, slow.tier)
        assertEquals(15_000, slow.minBufferMs)
        assertEquals(30_000, slow.maxBufferMs)
        assertEquals(2_000, slow.bufferForPlaybackMs)
        assertEquals(4_000, slow.bufferForPlaybackAfterRebufferMs)
        assertEquals(32 * 1024 * 1024, slow.targetBufferBytes)
        assertFalse(slow.prioritizeTimeOverSizeThresholds)
    }

    @Test(expected = IllegalArgumentException::class)
    fun `VideoBufferProfile拒绝超过32MiB的字节预算`() {
        VideoBufferProfile(
            tier = VideoBufferTier.SLOW,
            minBufferMs = 15_000,
            maxBufferMs = 30_000,
            bufferForPlaybackMs = 2_000,
            bufferForPlaybackAfterRebufferMs = 4_000,
            targetBufferBytes = 33 * 1024 * 1024,
            prioritizeTimeOverSizeThresholds = false,
        )
    }

    @Test(expected = IllegalArgumentException::class)
    fun `VideoBufferProfile拒绝prioritizeTimeOverSizeThresholds为true`() {
        VideoBufferProfile(
            tier = VideoBufferTier.FAST,
            minBufferMs = 10_000,
            maxBufferMs = 15_000,
            bufferForPlaybackMs = 1_000,
            bufferForPlaybackAfterRebufferMs = 2_000,
            targetBufferBytes = 24 * 1024 * 1024,
            prioritizeTimeOverSizeThresholds = true,
        )
    }

    @Test
    fun `重缓冲自动按FAST到MEDIUM到SLOW升档封顶32MiB且切新视频复位`() {
        var tier = BandwidthTier.FAST
        val policy = AdaptiveVideoBufferPolicy { tier }
        assertEquals(VideoBufferTier.FAST, policy.currentProfile().tier)

        // 首次重缓冲：FAST → MEDIUM
        val afterFirst = policy.onRebuffer()
        assertEquals(VideoBufferTier.MEDIUM, afterFirst.tier)
        assertEquals(28 * 1024 * 1024, afterFirst.targetBufferBytes)

        // 第二次重缓冲：MEDIUM → SLOW（硬顶 32 MiB）
        val afterSecond = policy.onRebuffer()
        assertEquals(VideoBufferTier.SLOW, afterSecond.tier)
        assertEquals(32 * 1024 * 1024, afterSecond.targetBufferBytes)

        // 再次重缓冲仍封顶 SLOW / 32 MiB
        val afterThird = policy.onRebuffer()
        assertEquals(VideoBufferTier.SLOW, afterThird.tier)
        assertEquals(32 * 1024 * 1024, afterThird.targetBufferBytes)

        // 切新视频复位：若实测带宽仍是 FAST，则回归 FAST 起步
        policy.resetSession()
        assertEquals(VideoBufferTier.FAST, policy.currentProfile().tier)

        // 若本来就在 MEDIUM，首次重缓冲直接跨到 SLOW
        tier = BandwidthTier.MEDIUM
        assertEquals(VideoBufferTier.SLOW, policy.onRebuffer().tier)
    }

    @Test
    fun `字节上限优先阻断继续加载且触顶后允许起播防BUFFERING死锁`() {
        val fast = AdaptiveVideoBufferPolicy.FAST_PROFILE

        // 1. 字节未触顶 + 时长低于 minBufferMs(10s)：允许继续加载
        assertTrue(
            AdaptiveVideoBufferPolicy.evaluateShouldContinueLoading(
                profile = fast,
                allocatedBytes = 10 * 1024 * 1024,
                bufferedDurationUs = 2_000_000L,
                playbackSpeed = 1f,
                previousLoading = false,
            ),
        )

        // 2. 即使时长只有 500ms（远低于 minBufferMs），一旦达到 24 MiB 硬顶必须立即停止加载
        assertFalse(
            AdaptiveVideoBufferPolicy.evaluateShouldContinueLoading(
                profile = fast,
                allocatedBytes = fast.targetBufferBytes,
                bufferedDurationUs = 500_000L,
                playbackSpeed = 1f,
                previousLoading = true,
            ),
        )

        // 3. 字节未触顶但处于 [minBufferMs, maxBufferMs) 滞回区：沿用上一拍 loading 状态；>= maxBufferMs 停止
        assertTrue(
            AdaptiveVideoBufferPolicy.evaluateShouldContinueLoading(
                profile = fast,
                allocatedBytes = 8 * 1024 * 1024,
                bufferedDurationUs = 12_000_000L,
                playbackSpeed = 1f,
                previousLoading = true,
            ),
        )
        assertFalse(
            AdaptiveVideoBufferPolicy.evaluateShouldContinueLoading(
                profile = fast,
                allocatedBytes = 8 * 1024 * 1024,
                bufferedDurationUs = 15_000_000L,
                playbackSpeed = 1f,
                previousLoading = true,
            ),
        )

        // 4. 高码率片达到 24 MiB 硬顶时即使不足 1s 时长也应允许起播，避免与硬顶截断互相死锁
        assertTrue(
            AdaptiveVideoBufferPolicy.evaluateShouldStartPlayback(
                profile = fast,
                allocatedBytes = fast.targetBufferBytes,
                bufferedDurationUs = 600_000L,
                playbackSpeed = 1f,
                rebuffering = false,
            ),
        )
        // 未达字节硬顶且不足起播时长时继续等待缓冲
        assertFalse(
            AdaptiveVideoBufferPolicy.evaluateShouldStartPlayback(
                profile = fast,
                allocatedBytes = 4 * 1024 * 1024,
                bufferedDurationUs = 600_000L,
                playbackSpeed = 1f,
                rebuffering = false,
            ),
        )
    }

    @Test
    fun `RebufferDetector仅对READY后且非seek的playWhenReady缓冲返回true`() {
        var nowMs = 1_000L
        val detector = RebufferDetector(seekGraceMs = 1_500L, clockMs = { nowMs })

        // 起播前首次 BUFFERING 不算重缓冲
        assertFalse(detector.onPlaybackStateChanged(RebufferDetector.STATE_BUFFERING, playWhenReady = true))
        assertFalse(detector.onPlaybackStateChanged(RebufferDetector.STATE_READY, playWhenReady = true))

        // 暂停状态下的 BUFFERING 不算重缓冲
        assertFalse(detector.onPlaybackStateChanged(RebufferDetector.STATE_BUFFERING, playWhenReady = false))

        // seek 后 1.5s 宽限期内的 BUFFERING 豁免，不算重缓冲
        detector.onSeekDiscontinuity()
        nowMs += 200L
        assertFalse(detector.onPlaybackStateChanged(RebufferDetector.STATE_BUFFERING, playWhenReady = true))

        // 回到 READY（或越过宽限期）后发生的真正播放期卡顿应判定为重缓冲
        nowMs += 300L
        assertFalse(detector.onPlaybackStateChanged(RebufferDetector.STATE_READY, playWhenReady = true))
        nowMs += 500L
        assertTrue(detector.onPlaybackStateChanged(RebufferDetector.STATE_BUFFERING, playWhenReady = true))

        // 若 seek 命中已有缓冲未触发 BUFFERING，越过宽限期后的真实卡顿仍应识别为重缓冲
        detector.onSeekDiscontinuity()
        nowMs += 2_000L
        assertTrue(detector.onPlaybackStateChanged(RebufferDetector.STATE_BUFFERING, playWhenReady = true))

        // 切换新片复位：回到 READY 前不误报
        detector.onNewMediaItem()
        assertFalse(detector.onPlaybackStateChanged(RebufferDetector.STATE_BUFFERING, playWhenReady = true))
    }

    @androidx.annotation.OptIn(UnstableApi::class)
    @Test
    fun `AdaptiveVideoLoadControl显式转发Media3全部LoadControl接口回调零异常`() {
        val policy = AdaptiveVideoBufferPolicy { BandwidthTier.FAST }
        val loadControl: LoadControl = AdaptiveVideoLoadControl(policy = policy)
        val playerId = PlayerId.UNSET
        val mediaPeriodId = MediaPeriodId(Any())
        val params = LoadControl.Parameters(
            playerId,
            Timeline.EMPTY,
            mediaPeriodId,
            0L,
            500_000L,
            1f,
            true,
            false,
            C.TIME_UNSET,
            C.TIME_UNSET,
        )

        assertNotNull(loadControl.getAllocator(playerId))
        loadControl.onPrepared(playerId)
        assertEquals(0L, loadControl.getBackBufferDurationUs(playerId))
        assertFalse(loadControl.retainBackBufferFromKeyframe(playerId))
        loadControl.onTracksSelected(params, TrackGroupArray.EMPTY, emptyArray())
        assertTrue(loadControl.shouldContinueLoading(params))
        assertFalse(loadControl.shouldStartPlayback(params))
        assertFalse(loadControl.shouldContinuePreloading(playerId, Timeline.EMPTY, mediaPeriodId, 0L))
        loadControl.onStopped(playerId)
        assertTrue(loadControl.shouldContinuePreloading(playerId, Timeline.EMPTY, mediaPeriodId, 0L))
        loadControl.onPrepared(playerId)
        assertTrue(loadControl.shouldContinueLoading(params))
        assertFalse(loadControl.shouldContinuePreloading(playerId, Timeline.EMPTY, mediaPeriodId, 0L))
        loadControl.onReleased(playerId)
        assertTrue(loadControl.shouldContinuePreloading(playerId, Timeline.EMPTY, mediaPeriodId, 0L))
    }
}
