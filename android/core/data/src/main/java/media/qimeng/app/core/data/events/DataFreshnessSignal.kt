package media.qimeng.app.core.data.events

import java.util.concurrent.atomic.AtomicBoolean
import java.util.concurrent.atomic.AtomicLong
import javax.inject.Inject
import javax.inject.Singleton

/**
 * 数据新鲜度信号快照（三计数器的原子单读）：门判定一次取全，避免逐计数器读的
 * 中间态被误当成完整快照。
 */
data class FreshnessSnapshot(
    val library: Long,
    val favorite: Long,
    val like: Long,
) {
    /** 无事件历史（进程刚启动且 SSE 未开流的零值快照） */
    companion object {
        val ZERO = FreshnessSnapshot(library = 0L, favorite = 0L, like = 0L)
    }
}

/**
 * 服务端数据新鲜度信号汇（ADR-0029 客户端半，2026-10-01）：SSE 流上三类变更事件的
 * 统一计数器。消费方（FavoriteMutationTracker/LikeMutationTracker 跳过门）在列表拉取
 * 成功时记下当时快照，判定时对比——计数变了即「服务端数据在我拉取后变过」，放行重拉。
 *
 * 为什么是计数器而非事件流：门只需要「变没变」的答案，不需要事件内容（事件是变更信号
 * 不是状态面，收到后重拉权威状态即可，ADR-0029 轻载荷取舍）；计数器把「断线窗口错过
 * 的 N 条事件」压缩成一个可比对的单调值，消费方零缓冲零回放。
 *
 * 事件 → 计数映射（topic 字符串真相源在 [ServerEventTopics]，与服务端
 * server/internal/events/bus.go 主题常量双同步）：
 * - `library.changed` → [onLibraryChanged]（资产集合面，ADR-0026 语义边界）
 * - `favorite.changed` → [onFavoriteChanged]（收藏变更信号，不 bump 修订号）
 * - `like.changed` → [onLikeChanged]（点赞变更信号，不 bump 修订号）
 * - 未知事件（hello 帧/未来新事件）由消费端过滤，不进本类
 *
 * 线程口径：bump 来自 SSE 监听回调（OkHttp 线程），snapshot 读自 Main（跳过门判定），
 * 全 AtomicLong 保证跨线程可见；计数只增不减、溢出在 Long 域不可达（每秒百次变更也要
 * 29 万年），不设回绕。
 */
@Singleton
class DataFreshnessSignal @Inject constructor() {

    private val libraryCount = AtomicLong(0L)
    private val favoriteCount = AtomicLong(0L)
    private val likeCount = AtomicLong(0L)
    private val metadataOnlyLibraryCount = AtomicLong(0L)
    private val streamConnected = AtomicBoolean(false)
    private val hasOpenedBefore = AtomicBoolean(false)
    private val lastDisconnectedAtMs = AtomicLong(0L)

    /** 时钟源（重连离线窗口判定用；public 可变以便跨模块单测注入假钟）。 */
    var clockMs: () -> Long = System::currentTimeMillis

    /**
     * `library.changed` 计入（OBS-1 修正）：
     * - `metadataOnly == true`（仅元数据/缩略图预热刷新）只记观测计数，不使首页/收藏列表失效；
     * - `metadataOnly == false`（新增/删除/归档等资产集合变化）按原有口径 bump [libraryCount]。
     */
    fun onLibraryChanged(metadataOnly: Boolean = false) {
        if (metadataOnly) {
            metadataOnlyLibraryCount.incrementAndGet()
        } else {
            libraryCount.incrementAndGet()
        }
    }

    /** favorite.changed 计入（跨端收藏变更信号） */
    fun onFavoriteChanged() {
        favoriteCount.incrementAndGet()
    }

    /** like.changed 计入（跨端点赞变更信号） */
    fun onLikeChanged() {
        likeCount.incrementAndGet()
    }

    /**
     * SSE 流建立成功（onOpen）：
     * 区分「首次建链 / 短时断线重连（< 5 分钟）」与「长时断线后重连（>= 5 分钟）」——
     * 仅在曾经断线且断线窗口达到或超过 [RECONNECT_RESYNC_THRESHOLD_MS] 时才 bump 三计数补偿漏事件，
     * 避免首开或看视频期间短暂 SSE 重连导致返回首页无条件刷新。
     */
    fun onStreamOpened() {
        val disconnectedAt = lastDisconnectedAtMs.getAndSet(0L)
        val wasOpenedBefore = hasOpenedBefore.getAndSet(true)
        streamConnected.set(true)
        if (
            wasOpenedBefore &&
            disconnectedAt > 0L &&
            clockMs() - disconnectedAt >= RECONNECT_RESYNC_THRESHOLD_MS
        ) {
            libraryCount.incrementAndGet()
            favoriteCount.incrementAndGet()
            likeCount.incrementAndGet()
        }
    }

    /**
     * SSE 流断开或终止（onClosed / onFailure / 连接循环取消）：
     * 仅在 `true -> false` 状态跃迁时记录断线起点时间，避免重连退避期间连续失败不断重置起点。
     */
    fun onStreamClosed() {
        if (streamConnected.compareAndSet(true, false)) {
            lastDisconnectedAtMs.set(clockMs())
        }
    }

    /** 当前 SSE 长流是否已建立并处于在线态（用于刷新门判断是否跳过离线 5 分钟 TTL 兜底）。 */
    fun isStreamConnected(): Boolean = streamConnected.get()

    /** 仅元数据类 library.changed 事件观测计数（用于审计与单测验证）。 */
    fun metadataOnlyLibraryCount(): Long = metadataOnlyLibraryCount.get()

    /** 当前快照（跳过门打点与判定各取一次对比） */
    fun snapshot(): FreshnessSnapshot = FreshnessSnapshot(
        library = libraryCount.get(),
        favorite = favoriteCount.get(),
        like = likeCount.get(),
    )

    companion object {
        /** 长时断线后重连触发三计数补偿失效的离线窗口阈值（对齐离线 TTL 5 分钟）。 */
        const val RECONNECT_RESYNC_THRESHOLD_MS = 5L * 60 * 1000
    }
}
