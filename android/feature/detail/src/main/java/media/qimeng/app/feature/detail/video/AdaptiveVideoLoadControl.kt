package media.qimeng.app.feature.detail.video

import androidx.media3.common.C
import androidx.media3.common.Timeline
import androidx.media3.common.util.UnstableApi
import androidx.media3.exoplayer.DefaultLoadControl
import androidx.media3.exoplayer.LoadControl
import androidx.media3.exoplayer.analytics.PlayerId
import androidx.media3.exoplayer.source.MediaSource.MediaPeriodId
import androidx.media3.exoplayer.source.TrackGroupArray
import androidx.media3.exoplayer.trackselection.ExoTrackSelection
import androidx.media3.exoplayer.upstream.Allocation
import androidx.media3.exoplayer.upstream.Allocator
import androidx.media3.exoplayer.upstream.DefaultAllocator
import java.util.concurrent.ConcurrentHashMap
import java.util.concurrent.atomic.AtomicInteger
import kotlin.math.max
import kotlin.math.roundToLong
import media.qimeng.app.core.data.prefetch.BandwidthTier

/** 自适应视频缓冲档位（按序递增：速率越弱或重缓冲后，抬高缓冲时长但仍受 48 MiB 硬顶限制）。 */
internal enum class VideoBufferTier {
    FAST,
    MEDIUM,
    SLOW;

    fun nextUp(): VideoBufferTier = when (this) {
        FAST -> MEDIUM
        MEDIUM -> SLOW
        SLOW -> SLOW
    }
}

/**
 * 不可变视频缓冲配置快照（P6.5-4c / 根因 #11 / OBS-2）：
 * `prioritizeTimeOverSizeThresholds` 强制为 `false`，确保 `targetBufferBytes`（24~48 MiB）
 * 作为绝对硬顶截断超额预拉，防止 5 GHz 下狂拉数 GB 数据与百兆 LOS 堆垃圾。
 */
internal data class VideoBufferProfile(
    val tier: VideoBufferTier,
    val minBufferMs: Int,
    val maxBufferMs: Int,
    val bufferForPlaybackMs: Int,
    val bufferForPlaybackAfterRebufferMs: Int,
    val targetBufferBytes: Int,
    val prioritizeTimeOverSizeThresholds: Boolean = false,
) {
    init {
        require(targetBufferBytes in MIN_TARGET_BUFFER_BYTES..MAX_TARGET_BUFFER_BYTES) {
            "targetBufferBytes ($targetBufferBytes) must stay within 24..48 MiB"
        }
        require(!prioritizeTimeOverSizeThresholds) {
            "prioritizeTimeOverSizeThresholds must be false so byte cap stays hard"
        }
        require(maxBufferMs >= minBufferMs)
        require(minBufferMs >= bufferForPlaybackAfterRebufferMs)
        require(bufferForPlaybackAfterRebufferMs >= bufferForPlaybackMs)
    }

    companion object {
        const val MIN_TARGET_BUFFER_BYTES = 24 * 1024 * 1024
        const val MAX_TARGET_BUFFER_BYTES = 48 * 1024 * 1024
    }
}

/**
 * 纯逻辑自适应缓冲策略（无 Android 依赖，JVM 单测直测）：
 * - `FAST`（5 GHz）：`10s / 15s`、`1s / 2s`、`24 MiB`；
 * - `MEDIUM`（2.4 GHz）：`12s / 20s`、`1.5s / 2.5s`、`36 MiB`；
 * - `SLOW`（弱网或连续重缓冲升档）：`15s / 30s`、`2s / 4s`、`48 MiB` 硬顶。
 */
internal class AdaptiveVideoBufferPolicy(
    private val bandwidthTierProvider: () -> BandwidthTier,
) {
    @Volatile
    private var sessionFloorTier: VideoBufferTier = VideoBufferTier.FAST

    fun currentTier(): VideoBufferTier {
        val networkTier = when (bandwidthTierProvider()) {
            BandwidthTier.FAST -> VideoBufferTier.FAST
            BandwidthTier.MEDIUM -> VideoBufferTier.MEDIUM
            BandwidthTier.SLOW -> VideoBufferTier.SLOW
        }
        return if (networkTier.ordinal >= sessionFloorTier.ordinal) networkTier else sessionFloorTier
    }

    fun currentProfile(): VideoBufferProfile = profileFor(currentTier())

    /** 会话内发生非 seek 触发的重缓冲：把本次会话下限抬升一档（FAST → MEDIUM → SLOW）。 */
    fun onRebuffer(): VideoBufferProfile {
        val next = currentTier().nextUp()
        if (next.ordinal > sessionFloorTier.ordinal) {
            sessionFloorTier = next
        }
        return currentProfile()
    }

    /** 切换新视频或池复位时恢复会话下限，重新随实测带宽起步。 */
    fun resetSession() {
        sessionFloorTier = VideoBufferTier.FAST
    }

    companion object {
        private const val US_PER_MS = 1_000L
        private const val MIN_BUFFER_US_FLOOR = 500_000L

        val FAST_PROFILE = VideoBufferProfile(
            tier = VideoBufferTier.FAST,
            minBufferMs = 10_000,
            maxBufferMs = 15_000,
            bufferForPlaybackMs = 1_000,
            bufferForPlaybackAfterRebufferMs = 2_000,
            targetBufferBytes = 24 * 1024 * 1024,
            prioritizeTimeOverSizeThresholds = false,
        )

        val MEDIUM_PROFILE = VideoBufferProfile(
            tier = VideoBufferTier.MEDIUM,
            minBufferMs = 12_000,
            maxBufferMs = 20_000,
            bufferForPlaybackMs = 1_500,
            bufferForPlaybackAfterRebufferMs = 2_500,
            targetBufferBytes = 36 * 1024 * 1024,
            prioritizeTimeOverSizeThresholds = false,
        )

        val SLOW_PROFILE = VideoBufferProfile(
            tier = VideoBufferTier.SLOW,
            minBufferMs = 15_000,
            maxBufferMs = 30_000,
            bufferForPlaybackMs = 2_000,
            bufferForPlaybackAfterRebufferMs = 4_000,
            targetBufferBytes = 48 * 1024 * 1024,
            prioritizeTimeOverSizeThresholds = false,
        )

        fun profileFor(tier: VideoBufferTier): VideoBufferProfile = when (tier) {
            VideoBufferTier.FAST -> FAST_PROFILE
            VideoBufferTier.MEDIUM -> MEDIUM_PROFILE
            VideoBufferTier.SLOW -> SLOW_PROFILE
        }

        /**
         * 纯逻辑 `shouldContinueLoading` 裁决：
         * 只要已分配缓冲达到 `profile.targetBufferBytes`（且 `prioritizeTimeOverSizeThresholds == false`），
         * 无论当前时长缓冲是否低于 `minBufferMs`，立即停止继续拉流。
         */
        fun evaluateShouldContinueLoading(
            profile: VideoBufferProfile,
            allocatedBytes: Int,
            bufferedDurationUs: Long,
            playbackSpeed: Float,
            previousLoading: Boolean,
        ): Boolean {
            val targetBufferSizeReached = allocatedBytes >= profile.targetBufferBytes
            if (!profile.prioritizeTimeOverSizeThresholds && targetBufferSizeReached) {
                return false
            }
            var minBufferUs = mediaDurationForPlayoutUs(profile.minBufferMs * US_PER_MS, playbackSpeed)
            minBufferUs = max(minBufferUs, MIN_BUFFER_US_FLOOR)
            val maxBufferUs = max(minBufferUs, profile.maxBufferMs * US_PER_MS)
            return when {
                bufferedDurationUs < minBufferUs -> profile.prioritizeTimeOverSizeThresholds || !targetBufferSizeReached
                bufferedDurationUs >= maxBufferUs || targetBufferSizeReached -> false
                else -> previousLoading
            }
        }

        /**
         * 纯逻辑 `shouldStartPlayback` 裁决：
         * 当缓冲时长达到起播/重缓冲恢复门槛，或已触及字节硬顶（避免高码率片在字节封顶后永远卡住 BUFFERING）时放行。
         */
        fun evaluateShouldStartPlayback(
            profile: VideoBufferProfile,
            allocatedBytes: Int,
            bufferedDurationUs: Long,
            playbackSpeed: Float,
            rebuffering: Boolean,
        ): Boolean {
            val playoutDurationUs = playoutDurationForMediaUs(bufferedDurationUs, playbackSpeed)
            val requiredMs = if (rebuffering) {
                profile.bufferForPlaybackAfterRebufferMs
            } else {
                profile.bufferForPlaybackMs
            }
            val targetBufferSizeReached = allocatedBytes >= profile.targetBufferBytes
            return playoutDurationUs >= requiredMs * US_PER_MS ||
                (!profile.prioritizeTimeOverSizeThresholds && targetBufferSizeReached)
        }

        private fun mediaDurationForPlayoutUs(playoutDurationUs: Long, playbackSpeed: Float): Long {
            if (playbackSpeed == 1f || playbackSpeed <= 0f) return playoutDurationUs
            return (playoutDurationUs.toDouble() * playbackSpeed.toDouble()).roundToLong()
        }

        private fun playoutDurationForMediaUs(mediaDurationUs: Long, playbackSpeed: Float): Long {
            if (playbackSpeed == 1f || playbackSpeed <= 0f) return mediaDurationUs
            return (mediaDurationUs.toDouble() / playbackSpeed.toDouble()).roundToLong()
        }
    }
}

/**
 * 纯 JVM 会话级重缓冲探测器：
 * 仅在进入过 `STATE_READY` 之后、非 seek 引起的 `STATE_BUFFERING`（且 `playWhenReady == true`）时触发升档，
 * 避免起播首次缓冲、用户暂停或主动拖动进度条被误判为弱网卡顿。
 */
internal class RebufferDetector(
    private val seekGraceMs: Long = DEFAULT_SEEK_GRACE_MS,
    private val clockMs: () -> Long = System::currentTimeMillis,
) {
    private var hasReachedReady = false
    private var lastSeekAtMs = Long.MIN_VALUE

    fun onNewMediaItem() {
        hasReachedReady = false
        lastSeekAtMs = Long.MIN_VALUE
    }

    fun onSeekDiscontinuity() {
        lastSeekAtMs = clockMs()
    }

    /** 返回 true 表示确认为一次网络/缓冲不足引发的重缓冲，应抬升会话缓冲档位。 */
    fun onPlaybackStateChanged(playbackState: Int, playWhenReady: Boolean): Boolean {
        return when (playbackState) {
            STATE_READY -> {
                hasReachedReady = true
                lastSeekAtMs = Long.MIN_VALUE
                false
            }
            STATE_BUFFERING -> {
                val now = clockMs()
                val withinSeekGrace = lastSeekAtMs != Long.MIN_VALUE && (now - lastSeekAtMs) <= seekGraceMs
                hasReachedReady && playWhenReady && !withinSeekGrace
            }
            STATE_IDLE, STATE_ENDED -> {
                hasReachedReady = false
                false
            }
            else -> false
        }
    }

    companion object {
        const val DEFAULT_SEEK_GRACE_MS = 1_500L
        const val STATE_IDLE = 1
        const val STATE_BUFFERING = 2
        const val STATE_READY = 3
        const val STATE_ENDED = 4
    }
}

/**
 * 字节封顶自适应 Media3 [LoadControl]（P6.5-4c / 根因 #11 / OBS-2）：
 * 显式转发 [LoadControl] 全部非废弃接口方法至 [DefaultLoadControl]（禁止使用 Kotlin `: LoadControl by delegate`，
 * 否则 Java 接口 `default` 方法不会被委托并直接回落抛出 `IllegalStateException`），
 * 通过 [PlayerScopedAllocator] 委托共享 [DefaultAllocator] 按 [PlayerId] 隔离记账（不破坏内存池复用），
 * 并在每次加载/起播裁决时实时读取 [AdaptiveVideoBufferPolicy] 的当前档位配置（硬顶 `24~48 MiB` 且字节上限优先）。
 */
@UnstableApi
internal class AdaptiveVideoLoadControl private constructor(
    private val policy: AdaptiveVideoBufferPolicy,
    private val allocator: DefaultAllocator,
    private val delegate: DefaultLoadControl,
) : LoadControl {

    constructor(
        policy: AdaptiveVideoBufferPolicy,
        allocator: DefaultAllocator = DefaultAllocator(true, C.DEFAULT_BUFFER_SEGMENT_SIZE),
    ) : this(
        policy = policy,
        allocator = allocator,
        delegate = DefaultLoadControl.Builder()
            .setAllocator(allocator)
            .setBufferDurationsMs(
                AdaptiveVideoBufferPolicy.SLOW_PROFILE.minBufferMs,
                AdaptiveVideoBufferPolicy.SLOW_PROFILE.maxBufferMs,
                AdaptiveVideoBufferPolicy.SLOW_PROFILE.bufferForPlaybackMs,
                AdaptiveVideoBufferPolicy.SLOW_PROFILE.bufferForPlaybackAfterRebufferMs,
            )
            .setTargetBufferBytes(VideoBufferProfile.MAX_TARGET_BUFFER_BYTES)
            .setPrioritizeTimeOverSizeThresholds(false)
            .build(),
    )

    private val loadingByPlayer = ConcurrentHashMap<PlayerId, Boolean>()
    private val allocatorsByPlayer = ConcurrentHashMap<PlayerId, PlayerScopedAllocator>()

    @Volatile
    private var preloadOwnedByActivePlayback = false

    /**
     * 标记当前活跃播放是否接管了 `DefaultPreloadManager` 预创建的 `PreloadMediaPeriod`：
     * Media3 复用 `PreloadMediaPeriod` 时其内部 `SampleQueue` 会继续向 `PlayerId.PRELOAD` 的
     * allocator 申请块，因此接管期间活跃播放的字节硬顶与遥测必须合并计入 `PlayerId.PRELOAD`。
     */
    fun setPreloadOwnedByActivePlayback(owned: Boolean) {
        preloadOwnedByActivePlayback = owned
    }

    /** 只读观测指定 [PlayerId] 的独立已分配字节数。 */
    fun allocatedBytesFor(playerId: PlayerId): Int =
        allocatorsByPlayer[playerId]?.getTotalBytesAllocated() ?: 0

    /** 只读观测活跃播放的已分配字节数（若已接管海报预加载源则合并计入 `PlayerId.PRELOAD`）。 */
    fun activePlaybackAllocatedBytes(): Int {
        val includePreload = preloadOwnedByActivePlayback
        return allocatorsByPlayer.entries
            .asSequence()
            .filter { (id, _) -> includePreload || id != PlayerId.PRELOAD }
            .sumOf { (_, scoped) -> scoped.getTotalBytesAllocated().toLong() }
            .coerceAtMost(Int.MAX_VALUE.toLong())
            .toInt()
    }

    private fun effectiveAllocatedBytesFor(playerId: PlayerId): Int {
        val ownBytes = allocatedBytesFor(playerId)
        if (playerId == PlayerId.PRELOAD || !preloadOwnedByActivePlayback) {
            return ownBytes
        }
        return (ownBytes.toLong() + allocatedBytesFor(PlayerId.PRELOAD).toLong())
            .coerceAtMost(Int.MAX_VALUE.toLong())
            .toInt()
    }

    override fun getAllocator(playerId: PlayerId): Allocator = scopedAllocatorFor(playerId)

    override fun onPrepared(playerId: PlayerId) {
        delegate.onPrepared(playerId)
    }

    override fun onTracksSelected(
        parameters: LoadControl.Parameters,
        trackGroups: TrackGroupArray,
        trackSelections: Array<out ExoTrackSelection?>,
    ) {
        delegate.onTracksSelected(parameters, trackGroups, trackSelections)
    }

    override fun onStopped(playerId: PlayerId) {
        loadingByPlayer.remove(playerId)
        delegate.onStopped(playerId)
    }

    override fun onReleased(playerId: PlayerId) {
        loadingByPlayer.remove(playerId)
        allocatorsByPlayer.remove(playerId)
        delegate.onReleased(playerId)
    }

    override fun getBackBufferDurationUs(playerId: PlayerId): Long =
        delegate.getBackBufferDurationUs(playerId)

    override fun retainBackBufferFromKeyframe(playerId: PlayerId): Boolean =
        delegate.retainBackBufferFromKeyframe(playerId)

    override fun shouldContinuePreloading(
        playerId: PlayerId,
        timeline: Timeline,
        mediaPeriodId: MediaPeriodId,
        bufferedDurationUs: Long,
    ): Boolean {
        if (loadingByPlayer.values.any { it }) return false
        return delegate.shouldContinuePreloading(playerId, timeline, mediaPeriodId, bufferedDurationUs)
    }

    override fun shouldContinueLoading(parameters: LoadControl.Parameters): Boolean {
        val profile = policy.currentProfile()
        val prevLoading = loadingByPlayer[parameters.playerId] ?: false
        val nextLoading = AdaptiveVideoBufferPolicy.evaluateShouldContinueLoading(
            profile = profile,
            allocatedBytes = effectiveAllocatedBytesFor(parameters.playerId),
            bufferedDurationUs = parameters.bufferedDurationUs,
            playbackSpeed = parameters.playbackSpeed,
            previousLoading = prevLoading,
        )
        if (loadingByPlayer.size >= MAX_TRACKED_PLAYERS && !loadingByPlayer.containsKey(parameters.playerId)) {
            val evictKey = loadingByPlayer.keys.firstOrNull {
                it != PlayerId.PRELOAD && loadingByPlayer[it] != true
            } ?: loadingByPlayer.keys.firstOrNull { it != parameters.playerId }
            evictKey?.let(loadingByPlayer::remove)
        }
        loadingByPlayer[parameters.playerId] = nextLoading
        return nextLoading
    }

    override fun shouldStartPlayback(parameters: LoadControl.Parameters): Boolean =
        AdaptiveVideoBufferPolicy.evaluateShouldStartPlayback(
            profile = policy.currentProfile(),
            allocatedBytes = effectiveAllocatedBytesFor(parameters.playerId),
            bufferedDurationUs = parameters.bufferedDurationUs,
            playbackSpeed = parameters.playbackSpeed,
            rebuffering = parameters.rebuffering,
        )

    private fun scopedAllocatorFor(playerId: PlayerId): PlayerScopedAllocator {
        allocatorsByPlayer[playerId]?.let { return it }
        if (allocatorsByPlayer.size >= MAX_TRACKED_PLAYERS) {
            val evictKey = allocatorsByPlayer.entries
                .firstOrNull { (id, scoped) ->
                    id != PlayerId.PRELOAD && loadingByPlayer[id] != true && scoped.getTotalBytesAllocated() == 0
                }?.key
                ?: allocatorsByPlayer.keys.firstOrNull { it != PlayerId.PRELOAD && loadingByPlayer[it] != true }
                ?: allocatorsByPlayer.keys.firstOrNull { it != playerId }
            evictKey?.let(allocatorsByPlayer::remove)
        }
        return allocatorsByPlayer.computeIfAbsent(playerId) { PlayerScopedAllocator(allocator) }
    }

    /**
     * 按 [PlayerId] 独立记账的 [Allocator] 包装器：
     * 实际内存块仍由共享 [DefaultAllocator] 分配与回收复用，避免多池碎片；
     * 仅隔离净分配字节计数（下限 clamp 到 0），防止 `PlayerId.PRELOAD` 占用挤占活跃播放预算。
     */
    private class PlayerScopedAllocator(
        private val delegate: DefaultAllocator,
    ) : Allocator {
        private val allocatedBytes = AtomicInteger(0)

        override fun allocate(): Allocation {
            val allocation = delegate.allocate()
            incrementBytes(delegate.individualAllocationLength)
            return allocation
        }

        override fun release(allocation: Allocation) {
            delegate.release(allocation)
            decrementBytes(delegate.individualAllocationLength.toLong())
        }

        override fun release(allocationNode: Allocator.AllocationNode) {
            var nodeCount = 0
            var cursor: Allocator.AllocationNode? = allocationNode
            while (cursor != null) {
                nodeCount++
                cursor = cursor.next()
            }
            delegate.release(allocationNode)
            if (nodeCount > 0) {
                decrementBytes(nodeCount.toLong() * delegate.individualAllocationLength.toLong())
            }
        }

        override fun trim() {
            delegate.trim()
        }

        override fun getTotalBytesAllocated(): Int = allocatedBytes.get()

        override fun getIndividualAllocationLength(): Int = delegate.individualAllocationLength

        private fun incrementBytes(bytes: Int) {
            if (bytes <= 0) return
            while (true) {
                val current = allocatedBytes.get()
                val next = (current.toLong() + bytes.toLong()).coerceAtMost(Int.MAX_VALUE.toLong()).toInt()
                if (allocatedBytes.compareAndSet(current, next)) return
            }
        }

        private fun decrementBytes(bytes: Long) {
            if (bytes <= 0L) return
            while (true) {
                val current = allocatedBytes.get()
                val next = (current.toLong() - bytes).coerceAtLeast(0L).toInt()
                if (allocatedBytes.compareAndSet(current, next)) return
            }
        }
    }

    private companion object {
        const val MAX_TRACKED_PLAYERS = 8
    }
}
