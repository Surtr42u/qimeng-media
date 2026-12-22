package media.qimeng.app.core.ui.component

import android.content.Context
import java.util.UUID
import kotlin.math.abs
import androidx.compose.foundation.ExperimentalFoundationApi
import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.clickable
import androidx.compose.foundation.combinedClickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.lazy.grid.GridCells
import androidx.compose.foundation.lazy.grid.GridItemSpan
import androidx.compose.foundation.lazy.grid.LazyGridState
import androidx.compose.foundation.lazy.grid.LazyVerticalGrid
import androidx.compose.foundation.lazy.grid.itemsIndexed
import androidx.compose.foundation.lazy.grid.rememberLazyGridState
import androidx.compose.foundation.lazy.layout.LazyLayoutCacheWindow
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material3.Icon
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.DisposableEffect
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.derivedStateOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.getValue
import androidx.compose.runtime.setValue
import androidx.compose.runtime.snapshotFlow
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.Shadow
import androidx.compose.ui.hapticfeedback.HapticFeedbackType
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.platform.LocalDensity
import androidx.compose.ui.platform.LocalHapticFeedback
import androidx.compose.ui.platform.LocalWindowInfo
import androidx.compose.ui.text.TextStyle
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.Dp
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import coil3.SingletonImageLoader
import coil3.annotation.ExperimentalCoilApi
import coil3.decode.BlackholeDecoder
import coil3.request.CachePolicy
import coil3.request.ImageRequest
import coil3.request.allowHardware
import coil3.size.Size
import media.qimeng.app.core.model.GridSection
import media.qimeng.app.core.model.MediaAsset
import media.qimeng.app.core.model.MediaKind
import media.qimeng.app.core.ui.icon.CheckMarkIcon
import media.qimeng.app.core.ui.theme.QimengDimens
import kotlinx.coroutines.Job
import kotlinx.coroutines.async
import kotlinx.coroutines.awaitAll
import kotlinx.coroutines.coroutineScope
import kotlinx.coroutines.delay
import kotlinx.coroutines.flow.collectLatest
import kotlinx.coroutines.flow.combine
import kotlinx.coroutines.flow.distinctUntilChanged
import kotlinx.coroutines.flow.map
import kotlinx.coroutines.launch
import kotlinx.coroutines.sync.Semaphore
import kotlinx.coroutines.sync.withPermit

/** 距底预加载阈值（LEGACY §H：距底 ≤6 项提前加载；数值与 RecommendPaging.PRELOAD_DISTANCE 同语义，
 *  但网格组件不依赖具体业务模块，此处独立成 UI 常量） */
private const val GRID_PRELOAD_DISTANCE = 6

/** 网格邻位磁盘预热最大并发度（P2 通道受控 ≤ 2 路）。 */
private const val GRID_PREFETCH_CONCURRENCY = 2

/** 触发暂停后台 P2/P3 邻位预取下载的高速 Fling 速度阈值（dp/s，不阻断可见卡片出图）。 */
internal const val GRID_FLING_PAUSE_SPEED_DP_PER_SEC = 1_600f

/** 减速恢复后台 P2/P3 邻位预取下载的速度阈值（dp/s，滞回防临界抖动）。 */
internal const val GRID_FLING_RESUME_SPEED_DP_PER_SEC = 700f

/** 滚动停帧恢复时间（毫秒）：手指按停但未抬手时，超过该无位移窗口立即退出 Fling 暂停态。 */
private const val GRID_FLING_STILL_RECOVERY_MS = 90L

/** Fling 速度采样最小时间间隔（毫秒）：120 Hz 滚动下按 ~30 Hz 节流采样，消除主线程逐帧抖动。 */
private const val GRID_FLING_SAMPLE_INTERVAL_MS = 32L

/** 滚动空闲打包哨兵值（与非负 [packScrollPosition] 编码永不冲突）。 */
private const val SCROLL_IDLE_SIGNAL = -1L

private const val NANOS_PER_MS = 1_000_000L

private fun packScrollPosition(firstIndex: Int, firstOffsetY: Int): Long =
    ((firstIndex.coerceAtLeast(0).toLong() and 0x7FFF_FFFFL) shl 32) or
        (firstOffsetY.toLong() and 0xFFFF_FFFFL)

// Shared across retained pages so opportunity requests stay bounded app-wide.
private val gridThumbnailPrefetchPermits = Semaphore(GRID_PREFETCH_CONCURRENCY)

/**
 * 纯函数短路过滤：仅保留未在本地磁盘缓存落盘的邻位缩略图 URL，
 * 避免对已落盘条目触发 Coil execute 或无 target 空解码。
 */
internal fun filterUncachedPrefetchUrls(
    urls: List<String>,
    isDiskCached: (String) -> Boolean,
): List<String> = urls.filter { url -> url.isNotBlank() && !isDiskCached(url) }

/**
 * 网格高速 Fling 检测器（纯 JVM 状态机，支持单测锁定）：
 * 慢速拖拽/浏览时保持 `isFastFling = false` 正常预取；高速 Fling 超阈值时进入 `true` 仅暂缓后台
 * `Lane P2/P3` 邻位预取下载（绝不阻断可见 `AssetCard` 出图），减速至恢复阈值以下或停止滚动立即回落 `false`。
 */
internal class GridFlingTracker(
    private val pauseSpeedPxPerSec: Float,
    private val resumeSpeedPxPerSec: Float,
) {
    private var lastSampleAtMs: Long = -1L
    private var smoothedSpeedPxPerSec: Float = 0f

    var isFastFling: Boolean = false
        private set

    fun onIdle(): Boolean {
        lastSampleAtMs = -1L
        smoothedSpeedPxPerSec = 0f
        isFastFling = false
        return false
    }

    fun onScrollDelta(deltaPx: Int, nowMs: Long, isScrollInProgress: Boolean): Boolean {
        if (!isScrollInProgress) return onIdle()
        val prevAt = lastSampleAtMs
        lastSampleAtMs = nowMs
        if (prevAt < 0L) return isFastFling
        val dtMs = nowMs - prevAt
        if (dtMs <= 0L) return isFastFling
        val instantSpeed = (abs(deltaPx).toFloat() * 1000f) / dtMs.toFloat()
        smoothedSpeedPxPerSec = if (smoothedSpeedPxPerSec <= 0f) {
            instantSpeed
        } else {
            SPEED_EMA_ALPHA * instantSpeed + (1f - SPEED_EMA_ALPHA) * smoothedSpeedPxPerSec
        }
        isFastFling = if (isFastFling) {
            smoothedSpeedPxPerSec >= resumeSpeedPxPerSec
        } else {
            smoothedSpeedPxPerSec >= pauseSpeedPxPerSec
        }
        return isFastFling
    }

    private companion object {
        const val SPEED_EMA_ALPHA = 0.45f
    }
}

internal fun nearbyThumbnailUrls(cells: List<GridCell>, first: Int, last: Int, columns: Int, forward: Boolean): List<String> {
    if (first < 0 || last < first) return emptyList()
    val count = minOf(columns * 2, 16)
    val indices = if (forward) (last + 1)..minOf(last + count, cells.lastIndex)
        else maxOf(0, first - count) until first
    val ordered = if (forward) indices.toList() else indices.toList().asReversed()
    return ordered.mapNotNull { index ->
        cells.getOrNull(index)?.asset?.takeIf { it.mediaType != MediaKind.ANIMATED_IMAGE }?.thumbUrl?.takeIf { it.isNotBlank() }
    }.distinct()
}

/** 网格格子：组头（跨全列）或资产卡（单列）；[flattenGridCells] 产物，可供后台线程预计算后直喂 [QimengMediaGrid]。 */
data class GridCell(val header: String?, val asset: MediaAsset?)

/**
 * 分组段扁平化 + 按资产 id 防御性去重（exp#5，2026-09-10 ui/expressive 分支）。
 *
 * 为什么在 key 铸造点去重：本组件用 asset.id 作 LazyVerticalGrid 项 key，服务端单响应若含
 * 重复资产即同屏双卡同 key（LazyVerticalGrid 重复 key 直接崩）。
 * 服务端各列表端点均无「单响应内 id 唯一」的协议承诺，此处按 id 收敛是最后的防御点，
 * 一处覆盖共用本组件的全部网格页（首页三流/相册/收藏/历史/搜索/作者集合）。
 *
 * 语义：顺序保持首现位（distinctBy 语义，后现重复丢弃）、跨段去重、组头不参与去重
 * （组头恒渲染）；正常数据（无重复）输出与不去重版本逐格相同——零语义变化，仅在
 * 异常数据下防崩防冲突。组头所在段即便条目全为重复也不删段（空段头保留，防御路径
 * 不做美学裁剪）。纯函数不碰 IO，可在后台计算线程提前执行。
 *
 * 回退（exp#5）：调用点改回内联不去重 buildList + 删本函数与 GridCell + 删单测。
 */
fun flattenGridCells(sections: List<GridSection>): List<GridCell> {
    val seenAssetIds = HashSet<String>()
    return buildList {
        sections.forEach { section ->
            if (section.label.isNotEmpty()) add(GridCell(header = section.label, asset = null))
            section.items.forEach { asset ->
                if (seenAssetIds.add(asset.id)) add(GridCell(header = null, asset = asset))
            }
        }
    }
}

/** 视频类型（时长角标仅视频渲染）——与领域 MediaKind.VIDEO 对应的本地引用 */
private val DURATION_BADGE_TYPES = setOf(MediaKind.VIDEO)

/** 网格项 contentType 两型（修复D-2，2026-09-14 相册胶囊丢响应调研定案）：组头与资产卡
 *  结构迥异（跨全列文本 vs 缩略图卡），分型后 Lazy 网格复用池按型匹配、同型项复用组合，
 *  滚动往复不再跨型重组合 */
private const val GRID_CELL_TYPE_HEADER = "gridHeader"
private const val GRID_CELL_TYPE_ASSET = "gridAsset"

/** 网格项 contentType 第三型（「已到底」尾标，跨全列文本；修复D-2 分型口径的补位） */
private const val GRID_CELL_TYPE_FOOTER = "gridFooter"

// ---------- 旧版极简卡视觉参数（任务L L1，2026-09-09 拍板；来源=旧仓库 item_media_thumbnail.xml，勿改值） ----------

/** 旧版卡片外层 padding=5dp（item_media_thumbnail.xml root padding；5dp 不在既有间距档内，独立常量） */
private val CARD_OUTER_PADDING = 5.dp

/** 网格项间额外间距=0（任务L L1 补齐拍板：旧版 RecyclerView 项间无间距，卡间视觉距=
 *  卡片自 padding 5dp×2=10dp；此前 spacedBy(SpaceM) 使总距 18dp 偏疏。卡片自 padding
 *  由 [CARD_OUTER_PADDING] 提供，此处归零即可回归旧版密度） */
private val GRID_INTER_ITEM_SPACING = 0.dp

/** 旧版圆角 outline 24f——**像素**值非 dp（item_media_thumbnail.xml outline radius 24f），
 *  使用处经 [LocalDensity] 运行时 toDp() 换算，不同密度设备观感一致 */
private const val LEGACY_CARD_CORNER_RADIUS_PX = 24f

/** 时长角标文字样式：白字 12sp + 阴影、无胶囊底（旧版 §缩略图口径；G5 的 clip 胶囊底已删）。
 *  阴影保证浅色画面上可读——规格只要求「有阴影」未定参数，取常规柔和档：
 *  黑 60% + 纵向偏移 1px + 模糊 4px（Shadow 单位=像素，与旧版 shadowDx/Dy/Radius 同口径） */
private val DurationBadgeTextStyle = TextStyle(
    fontSize = 12.sp,
    color = Color.White,
    shadow = Shadow(
        color = Color.Black.copy(alpha = 0.6f),
        offset = Offset(0f, 1f),
        blurRadius = 4f,
    ),
)

// ---------- 详情海报点击预载（exp#4 预载翼；任务W W1 撤动效后保留——点击抢跑热身详情舞台首帧） ----------

/**
 * 预载产物必须写内存缓存（与详情页既有预载链 DetailScreen DisposableEffect 同款
 * CachePolicy.ENABLED）：点击进场后的详情舞台首帧要的是「同步命中内存缓存」——只落
 * 磁盘缓存对首帧无意义，这是本翼存在的全部目的。
 */
private val DETAIL_POSTER_PRELOAD_CACHE_POLICY = CachePolicy.ENABLED

/**
 * 网格卡点击瞬间对目标资产海报 URL 发 Coil 预载（发射后不管：不挂组合生命周期，
 * 离场不取消——取消就失去了「导航前抢跑」的意义；产物进内存缓存由单例 ImageLoader 管理）。
 *
 * 为什么：详情舞台海报的加载请求只在详情页组合后才发起，慢于进场瞬间时首帧是空舞台
 * （占位灰）。点击即入队把加载提前到导航前，详情页首帧大概率直接命中内存缓存。详情侧
 * 既有预载链只覆盖「邻位切换窗口」，不含「点击进场」这第一步，本预载与之互补不替代。
 * （原为 exp#4 前进转场竞态修复·预载翼，任务W W1 撤动效后保留。）
 *
 * 边界诚实记档：图片资产详情舞台渲的是**原图直链**（签名直链须详情侧解析，网格只持
 * 缩略图直链），对这类资产本预载只热身缩略图、原图仍由详情侧加载——详情舞台的 exp#4
 * 灰色占位翼已撤（2026-09-14 用户反馈深色模式灰块突兀 + 旧版无此形态，撤除记档见
 * ZoomableOriginalImage 注释），首帧可见性仅剩本预载的缓存热身、尽力而为；视频（海报
 * 帧=缩略图直链）与动图（卡上已持解析后的原件直链）两端 URL 同源，仍是本翼的主受益
 * 形态。请求形状对齐详情预载链（视频海报帧=
 * 默认档、图片/动图=Size.ORIGINAL 不降采样），同形才能复用同一条内存缓存键。
 *
 * 回退（exp#4 预载翼）：删 AssetCard onClick 内 preloadDetailPoster(...) 调用 +
 * 本函数与本节常量，其余零改动。
 */
private fun preloadDetailPoster(
    context: Context,
    mediaType: MediaKind,
    posterUrl: String?,
    diskCacheEnabled: Boolean,
) {
    if (posterUrl.isNullOrEmpty()) return
    val request = ImageRequest.Builder(context)
        .data(posterUrl)
        .memoryCachePolicy(DETAIL_POSTER_PRELOAD_CACHE_POLICY)
        .apply {
            if (mediaType != MediaKind.VIDEO) {
                size(Size.ORIGINAL)
                // 详情图片舞台使用 ZoomImageView（超 4096 回落软件层）+ getPixel 取色，
                // 内存缓存预热需匹配 allowHardware(false) 以实现毫秒级命中。
                allowHardware(false)
                // 静态图点击此刻的 posterUrl 是缩略图（允许落缩略图盘池），
                // 动图若已解析为原件直链则禁用缩略图盘池（避免挤爆 image_cache_nas）。
                diskCachePolicy(if (diskCacheEnabled) CachePolicy.ENABLED else CachePolicy.DISABLED)
            }
        }
        .build()
    SingletonImageLoader.get(context).enqueue(request)
}

/**
 * 仅落盘预热请求：跳过内存缓存读写与解码（[BlackholeDecoder]），
 * 确保邻位预热只在磁盘缓存填充条目，不产生无 target Bitmap 解码开销。
 */
@OptIn(ExperimentalCoilApi::class)
private fun buildDiskOnlyPrefetchRequest(context: Context, url: String): ImageRequest =
    ImageRequest.Builder(context)
        .data(url)
        .memoryCachePolicy(CachePolicy.DISABLED)
        .decoderFactory(BlackholeDecoder.Factory())
        .build()

/**
 * 共享媒体网格：分组段组头（跨全列）+ 资产卡片 + 距底预载回调 + 列数可调。
 * 相册/收藏/历史/搜索/首页 COS 流共用；首页推荐流的分批展示由调用方把已揭示条目
 * 组成单个无组头段（label 空串段不渲染组头）传入。
 *
 * @param sections 分组段；组内保持列表原序
 * @param loadThumbnail 字节加载器（透传给 [QimengThumbnail]）
 * @param onNearBottom 可见末项距列表尾 ≤[GRID_PRELOAD_DISTANCE] 项时回调（去重由调用方负责）
 * @param reloadTick 加载结束信号（问题A 哨兵哑火修复，2026-09-28）：调用方 ViewModel 每次列表
 *   加载成功结束后自增传入。为什么需要：触底哨兵 LaunchedEffect 以 (shouldLoadMore, totalCount)
 *   为 key，用户钉在底部时若一轮加载既不失败也不改变条数（如翻页成功但新页为空、推荐换轮
 *   全去重等），两个 key 均无变化 → 哨兵永不重触发 → 钉底用户再也拉不到下一页。加本 tick 作
 *   第三 key，让「加载结束」本身成为重评估信号，钉底时加载一结束哨兵立即复评。默认 0 保证
 *   未接线的消费方行为不变（key 恒不变=与修复前一致）。
 * @param bottomContentPadding 列表底部预留（clipToPadding=false 语义）——默认与网格间距同档；
 *   相册页传 [QimengDimens.ListBottomContentPadding]（180dp，防悬浮药丸面板遮挡末行，
 *   旧版 fragment_all_files.xml L149）
 * @param tightenLeadingHeader 收紧列表首个组头的上内边距（修复C，2026-09-14 作者页用户
 *   反馈「下面的文件时间离胶囊过远」）：默认 false=组头恒 18dp 上距（旧版
 *   GroupedMediaAdapter setPadding(4,18,4,10) 对齐档，语义=与上一组末卡隔断）；
 *   true=列表首格恰为组头时该 18dp 让位——列表顶部无「上一组末卡」，此 18dp 属冗余层，
 *   胶囊/标题行→首组头间距收敛为网格自带顶距 SpaceM=8dp（4-8dp 档）。仅作者集合页开启。
 */
/** Compose 1.12 原生预组合缓存窗口：提前 560dp 预组合测量、保留身后 280dp 节点，消除 120Hz 急滑抖动。 */
private val GRID_CACHE_WINDOW_AHEAD = 560.dp
private val GRID_CACHE_WINDOW_BEHIND = 280.dp

/**
 * 创建带 Compose 1.12 [LazyLayoutCacheWindow]（ahead=560dp, behind=280dp）的共享网格滚动状态。
 * 统一供相册/首页/搜索/收藏/历史/作者网格页复用，避免逐屏重复配置。
 */
@OptIn(ExperimentalFoundationApi::class)
@Composable
fun rememberQimengMediaGridState(
    initialFirstVisibleItemIndex: Int = 0,
    initialFirstVisibleItemScrollOffset: Int = 0,
): LazyGridState {
    val cacheWindow = remember {
        LazyLayoutCacheWindow(
            ahead = GRID_CACHE_WINDOW_AHEAD,
            behind = GRID_CACHE_WINDOW_BEHIND,
        )
    }
    return rememberLazyGridState(
        cacheWindow = cacheWindow,
        initialFirstVisibleItemIndex = initialFirstVisibleItemIndex,
        initialFirstVisibleItemScrollOffset = initialFirstVisibleItemScrollOffset,
    )
}

@Composable
fun QimengMediaGrid(
    sections: List<GridSection>,
    columns: Int,
    animatedUrlResolver: suspend (String) -> String?,
    modifier: Modifier = Modifier,
    listState: LazyGridState = rememberQimengMediaGridState(),
    bottomContentPadding: Dp = QimengDimens.SpaceM,
    // 无默认空实现（审查清偿）：默认 {} 让漏传接线静默无反应（D3 同族四页 bug 根因），
    // 必传参数把漏接变成编译错误
    onAssetClick: (MediaAsset) -> Unit,
    onAssetLongClick: ((MediaAsset) -> Unit)? = null,
    selectedAssetIds: Set<String> = emptySet(),
    isSelectionMode: Boolean = false,
    onNearBottom: () -> Unit = {},
    // 问题A 哨兵哑火修复（2026-09-28）：加载结束重评估信号，语义见参数 KDoc
    reloadTick: Int = 0,
    /**
     * 列表末尾的「已到底」尾标（2026-09-29「下滑不会继续加载」反馈修复的告知半边）：
     * 分页流穷尽（exhausted）时由调用方传入——此前到底后界面静默，用户无法区分
     * 「到底了」和「坏了」。null=不渲染（全量列表/未穷尽的分页流）。
     * 尾标是网格最后一个跨全列项，不算进 [flattenGridCells] 产物——距底哨兵的
     * totalCount 口径不变（触底判定仍以资产/组头格为准；尾标可见本身即触底）。
     */
    endFooterText: String? = null,
    tightenLeadingHeader: Boolean = false,
    /** 作者资料等内容作为同一网格的跨列首项，随作品滚动，不挤占作品视口。 */
    leadingContent: (@Composable () -> Unit)? = null,
    /**
     * 缩略图下的单行标题（2026-11-07 搜索文件名需求）：null=不渲染（默认，全部既有网格页行为不变）；
     * 非空时仅搜索结果页传入文件名，让用户不逐张打开即可辨认作品编号与组图页码。
     * 调用方负责文本内容与长度控制；组件只做单行省略，完整名由详情页/信息弹窗查看。
     */
    caption: ((MediaAsset) -> String?)? = null,
    /** 网格预热与 Fling 调度端口（缺省自动由 Application 获取，单测可显式注入）。 */
    prefetchPort: GridPrefetchPort? = null,
    /** 调用方已在后台线程预计算好的扁平化格子（非空时跳过主线程 [flattenGridCells] 全量遍历）。 */
    precomputedCells: List<GridCell>? = null,
) {
    // 扁平化为 (header?, asset?) 序列：优先直用后台预计算产物，未传入时按 sections 记忆扁平化（含按 id 去重）
    val cells = precomputedCells ?: remember(sections) { flattenGridCells(sections) }
    val totalCount = cells.size

    // 距底哨兵：可见末项接近总尾即回调（LaunchedEffect 挂 listState 一次性收集快照流）。
    // reloadTick 为第三 key（问题A 修复）：条数不变的加载结束也能重触发哨兵，防钉底死锁
    val leadingItemCount = if (leadingContent == null) 0 else 1
    val shouldLoadMore by remember(totalCount, leadingItemCount) {
        derivedStateOf {
            val lastVisibleIndex = listState.layoutInfo.visibleItemsInfo.lastOrNull()?.index ?: -1
            lastVisibleIndex - leadingItemCount >= totalCount - 1 - GRID_PRELOAD_DISTANCE
        }
    }
    LaunchedEffect(shouldLoadMore, totalCount, reloadTick) {
        if (totalCount > 0 && shouldLoadMore) onNearBottom()
    }

    val context = LocalContext.current
    val density = LocalDensity.current
    val imageLoader = remember(context) { SingletonImageLoader.get(context) }
    val focused = LocalWindowInfo.current.isWindowFocused
    val resolvedPrefetchPort = remember(context, prefetchPort) {
        prefetchPort
            ?: (context.applicationContext as? GridPrefetchPortProvider)?.gridPrefetchPort
            ?: GridPrefetchPort.NoOp
    }
    val gridKey = remember { UUID.randomUUID().toString() }
    var isFastFling by remember { mutableStateOf(false) }
    val flingPausePxPerSec = remember(density) { with(density) { GRID_FLING_PAUSE_SPEED_DP_PER_SEC.dp.toPx() } }
    val flingResumePxPerSec = remember(density) { with(density) { GRID_FLING_RESUME_SPEED_DP_PER_SEC.dp.toPx() } }
    // 旧版圆角是像素值：网格外层按密度只算一次并共享同一 RoundedCornerShape，避免每张卡重组重复分配。
    val cardShape = remember(density) {
        RoundedCornerShape(with(density) { LEGACY_CARD_CORNER_RADIUS_PX.toDp() })
    }
    val flingTracker = remember(flingPausePxPerSec, flingResumePxPerSec) {
        GridFlingTracker(
            pauseSpeedPxPerSec = flingPausePxPerSec,
            resumeSpeedPxPerSec = flingResumePxPerSec,
        )
    }

    DisposableEffect(resolvedPrefetchPort, gridKey, focused) {
        if (!focused) {
            isFastFling = flingTracker.onIdle()
            resolvedPrefetchPort.onFlingStateChanged(gridKey, false)
        }
        onDispose {
            flingTracker.onIdle()
            resolvedPrefetchPort.onFlingStateChanged(gridKey, false)
        }
    }

    LaunchedEffect(listState, flingTracker, resolvedPrefetchPort, gridKey, focused) {
        if (!focused) return@LaunchedEffect
        var anchorIndex = -1
        var anchorOffsetY = 0
        var lastSampledAtMs = 0L
        var lastMotionAtMs = 0L
        var stillRecoveryJob: Job? = null
        try {
            snapshotFlow {
                if (!listState.isScrollInProgress) {
                    SCROLL_IDLE_SIGNAL
                } else {
                    val visible = listState.layoutInfo.visibleItemsInfo
                    if (visible.isEmpty()) {
                        SCROLL_IDLE_SIGNAL
                    } else {
                        val first = visible[0]
                        packScrollPosition(first.index, first.offset.y)
                    }
                }
            }.collect { packed ->
                if (packed == SCROLL_IDLE_SIGNAL) {
                    anchorIndex = -1
                    anchorOffsetY = 0
                    lastSampledAtMs = 0L
                    stillRecoveryJob?.cancel()
                    stillRecoveryJob = null
                    val flinging = flingTracker.onIdle()
                    if (isFastFling != flinging) {
                        isFastFling = flinging
                        resolvedPrefetchPort.onFlingStateChanged(gridKey, flinging)
                    }
                    return@collect
                }

                val nowMs = System.nanoTime() / NANOS_PER_MS
                lastMotionAtMs = nowMs
                if (anchorIndex >= 0 && nowMs - lastSampledAtMs < GRID_FLING_SAMPLE_INTERVAL_MS) {
                    return@collect
                }

                val info = listState.layoutInfo
                val visible = info.visibleItemsInfo
                if (visible.isEmpty()) return@collect

                var matchedOffsetY: Int? = null
                if (anchorIndex >= 0) {
                    for (i in visible.indices) {
                        if (visible[i].index == anchorIndex) {
                            matchedOffsetY = visible[i].offset.y
                            break
                        }
                    }
                }
                val delta = when {
                    anchorIndex < 0 -> 0
                    matchedOffsetY != null -> abs(matchedOffsetY - anchorOffsetY)
                    else -> info.viewportSize.height.coerceAtLeast(1)
                }
                val first = visible[0]
                anchorIndex = first.index
                anchorOffsetY = first.offset.y
                lastSampledAtMs = nowMs

                val flinging = flingTracker.onScrollDelta(delta, nowMs, isScrollInProgress = true)
                if (isFastFling != flinging) {
                    isFastFling = flinging
                    resolvedPrefetchPort.onFlingStateChanged(gridKey, flinging)
                }
                if (!flinging) {
                    stillRecoveryJob?.cancel()
                    stillRecoveryJob = null
                } else if (stillRecoveryJob?.isActive != true) {
                    // 单复用停帧恢复协程：滚动期间仅刷新 lastMotionAtMs，绝不逐帧取消重建协程。
                    stillRecoveryJob = launch {
                        while (true) {
                            val elapsedMs = (System.nanoTime() / NANOS_PER_MS) - lastMotionAtMs
                            val remainingMs = GRID_FLING_STILL_RECOVERY_MS - elapsedMs
                            if (remainingMs <= 0L) break
                            delay(remainingMs)
                        }
                        flingTracker.onIdle()
                        if (isFastFling) {
                            isFastFling = false
                            resolvedPrefetchPort.onFlingStateChanged(gridKey, false)
                        }
                        stillRecoveryJob = null
                    }
                }
            }
        } finally {
            stillRecoveryJob?.cancel()
        }
    }

    LaunchedEffect(cells, columns, leadingItemCount, listState, imageLoader, focused, resolvedPrefetchPort) {
        if (!focused) return@LaunchedEffect
        var previousFirst = -1
        val nearbyUrlsFlow = snapshotFlow {
            val visible = listState.layoutInfo.visibleItemsInfo
            (visible.firstOrNull()?.index ?: -1) to (visible.lastOrNull()?.index ?: -1)
        }.distinctUntilChanged().map { (first, last) ->
            val cellFirst = maxOf(0, first - leadingItemCount)
            val cellLast = last - leadingItemCount
            val forward = previousFirst < 0 || cellFirst >= previousFirst
            previousFirst = cellFirst
            nearbyThumbnailUrls(cells, cellFirst, cellLast, columns, forward)
        }.distinctUntilChanged()

        combine(
            nearbyUrlsFlow,
            resolvedPrefetchPort.observeGridPrefetchPaused().distinctUntilChanged(),
            snapshotFlow { isFastFling }.distinctUntilChanged(),
        ) { urls, lanePaused, flinging ->
            if (lanePaused || flinging) emptyList() else urls
        }.distinctUntilChanged().collectLatest { candidateUrls ->
            // 根因 #1 短路：先经 PrefetchDiskProbe 剔除已落盘条目，绝不触发空解码
            val uncachedUrls = filterUncachedPrefetchUrls(candidateUrls, resolvedPrefetchPort::isThumbnailDiskCached)
            if (uncachedUrls.isEmpty()) return@collectLatest
            resolvedPrefetchPort.beginGridPrefetch().use {
                uncachedUrls.chunked(GRID_PREFETCH_CONCURRENCY).forEach { batch ->
                    coroutineScope {
                        batch.map { url ->
                            async {
                                gridThumbnailPrefetchPermits.withPermit {
                                    // 仅落盘预热：BlackholeDecoder 跳过位图解码，不占 RAM 不产生 HWUI 垃圾
                                    imageLoader.execute(buildDiskOnlyPrefetchRequest(context, url))
                                }
                            }
                        }.awaitAll()
                    }
                }
            }
        }
    }

    LazyVerticalGrid(
        state = listState,
        columns = GridCells.Fixed(columns),
        // 顶部间距=视口外（任务X X6，2026-09-12 用户问题9）：旧版各网格 RecyclerView 是
        // layout_marginTop（视口外，滚动全程顶部间隙恒定，clipToPadding=true 语义）；此前
        // 误放 contentPadding(top)——Lazy 系 contentPadding 是视口内 padding，内容可滚入
        // padding 带，下滑后「胶囊行→缩略图」间隙归零（观感=空白消失）。挪到 modifier
        // padding 后内容在网格视口顶边被裁剪，间隙恒定=对齐旧版滚动语义；值保持 SpaceM
        // 不变=静止几何不变，只改滚动语义。bottom 仍留 contentPadding（clipToPadding=false
        // 防遮挡语义，相册/收藏/历史/作者集合页 180dp 档刻意滚入，本批不动）。
        modifier = modifier.padding(top = QimengDimens.SpaceM).fillMaxSize(),
        horizontalArrangement = Arrangement.spacedBy(GRID_INTER_ITEM_SPACING),
        verticalArrangement = Arrangement.spacedBy(GRID_INTER_ITEM_SPACING),
        contentPadding = PaddingValues(
            start = QimengDimens.SpaceM,
            end = QimengDimens.SpaceM,
            bottom = bottomContentPadding,
        ),
    ) {
        if (leadingContent != null) {
            item(key = "leading:content", span = { GridItemSpan(maxLineSpan) }) { leadingContent() }
        }
        itemsIndexed(
            cells,
            key = { _, cell -> cell.asset?.id ?: "header:${cell.header}" },
            // 组头跨整行（任务J J2，台账 #36 用户拍板「对齐旧版」）：日期组头独占一行，
            // 不再占单列与首卡同行——KDoc「组头跨全列」自此与实现相符（I6/I9 实证不符项清偿）。
            // 影响全部网格页（含冻结的全部页）=H1 同款穿透豁免口径，用户已拍板授权。
            span = { _, cell ->
                if (cell.header != null) GridItemSpan(maxLineSpan) else GridItemSpan(1)
            },
            // 修复D-2：contentType 两型（组头/资产卡，常量见上），同型复用组合
            contentType = { _, cell ->
                if (cell.header != null) GRID_CELL_TYPE_HEADER else GRID_CELL_TYPE_ASSET
            },
        ) { index, cell ->
            val header = cell.header
            if (header != null) {
                Text(
                    text = header,
                    // Y3 批（2026-09-12 全局字体对齐旧版）：组头样式对齐旧版 GroupedMediaAdapter.kt
                    // L184-188——16f + DEFAULT_BOLD（titleSmall 14sp Medium 组件级覆盖字号/字重）+
                    // 色 qmColorPrimary（Theme.kt colorPrimary→primary 槽，浅 #3A3A3A/夜 #C8C8C8；
                    // 此前 onSurfaceVariant 浅灰不符）+ 内边距 setPadding(4,18,4,10)（此前仅
                    // top=SpaceXS=4dp，与旧版 18dp 上距/10dp 下距不符）。
                    // 修复C（2026-09-14）：[tightenLeadingHeader] 开启时列表首格组头 18dp 上距
                    // 让位（作者页芯片行→首组头 26dp→8dp，记档见参数 KDoc）；中段组头语义不变。
                    style = MaterialTheme.typography.titleSmall.copy(
                        fontSize = 16.sp,
                        fontWeight = FontWeight.Bold,
                    ),
                    color = MaterialTheme.colorScheme.primary,
                    modifier = Modifier
                        .fillMaxWidth()
                        .padding(
                            start = 4.dp,
                            top = if (index == 0 && tightenLeadingHeader) 0.dp else 18.dp,
                            end = 4.dp,
                            bottom = 10.dp,
                        ),
                )
            } else {
                val asset = cell.asset
                if (asset != null) {
                    if (caption == null) {
                        AssetCard(
                            asset = asset,
                            animatedUrlResolver = animatedUrlResolver,
                            // isFastFling 仅用于暂停后台 Lane P2/P3 预取，绝不阻断可见卡片出图。
                            paused = false,
                            isSelected = asset.id in selectedAssetIds,
                            isSelectionMode = isSelectionMode,
                            cardShape = cardShape,
                            onAssetClick = onAssetClick,
                            onAssetLongClick = onAssetLongClick,
                        )
                    } else {
                        // 标题在缩略图卡片外下方：单行省略、不压缩缩略图比例、不改变网格列数。
                        // 仅搜索结果页启用（caption 参数默认 null），普通网格零行为变化。
                        Column {
                            AssetCard(
                                asset = asset,
                                animatedUrlResolver = animatedUrlResolver,
                                // isFastFling 仅用于暂停后台 Lane P2/P3 预取，绝不阻断可见卡片出图。
                                paused = false,
                                isSelected = asset.id in selectedAssetIds,
                                isSelectionMode = isSelectionMode,
                                cardShape = cardShape,
                                onAssetClick = onAssetClick,
                                onAssetLongClick = onAssetLongClick,
                            )
                            val captionText = caption(asset)
                            if (!captionText.isNullOrBlank()) {
                                Text(
                                    text = captionText,
                                    style = MaterialTheme.typography.bodySmall,
                                    color = MaterialTheme.colorScheme.onSurfaceVariant,
                                    maxLines = 1,
                                    overflow = TextOverflow.Ellipsis,
                                    modifier = Modifier
                                        .fillMaxWidth()
                                        .padding(horizontal = CARD_OUTER_PADDING),
                                )
                            }
                        }
                    }
                }
            }
        }
        // 「已到底」尾标（语义见 [endFooterText] KDoc）：跨全列、不参与去重/哨兵计数，
        // key 用 header 前缀同款字符串约定（与资产 id 不可能冲突）
        endFooterText?.let { footer ->
            item(
                key = "footer:$footer",
                span = { GridItemSpan(maxLineSpan) },
                contentType = { GRID_CELL_TYPE_FOOTER },
            ) {
                Text(
                    text = footer,
                    style = MaterialTheme.typography.bodySmall,
                    color = MaterialTheme.colorScheme.onSurfaceVariant,
                    textAlign = TextAlign.Center,
                    modifier = Modifier
                        .fillMaxWidth()
                        .padding(top = QimengDimens.SpaceL, bottom = QimengDimens.SpaceL),
                )
            }
        }
    }
}

/**
 * 资产卡片：旧版极简卡（任务L L1，2026-09-09 拍板，覆盖 G5「Web MediaCard 四层」）——
 * 结构 = 16:9 缩略图 + 视频时长纯文字角标，**无标题 / 无作者 / 无日期**
 * （旧版 item_media_thumbnail.xml 实测口径）。
 * - 外层 padding [CARD_OUTER_PADDING]（旧版 root padding=5dp）；
 * - 圆角 [LEGACY_CARD_CORNER_RADIUS_PX] 为旧版**像素**值，经 [LocalDensity] 运行时换算 dp；
 * - 占位/错误底 = 旧版 qmColorChipBg 等价主题 token（在 [QimengThumbnail] 内，secondaryContainer）；
 * - 角标 [DurationBadgeTextStyle] 白字 12sp + 阴影、右下 8dp、无胶囊底；
 * - 无按下缩放动画（旧版无 scale/press 效果，保持默认点击态即可，禁止再加缩放修饰）。
 * - 多选模式：高亮边框、半透明遮罩与右上角复选徽章（CheckMarkIcon）；多选模式下使用零延迟极速点选并附带微触控反馈；
 * - 长按支持：触发触觉反馈并进入多选模式。
 * 动图（animated_image）走原件直链动画（拍板条目 9）：解析经 [animatedUrlResolver]
 * （VM 侧带内存缓存的 AssetOrigUrlResolver），解析完成前显示服务端缩略图。
 * 详情跳转是 M4-3 交界：onClick 由壳层接线。
 */
@OptIn(ExperimentalFoundationApi::class)
@Composable
private fun AssetCard(
    asset: MediaAsset,
    animatedUrlResolver: suspend (String) -> String?,
    paused: Boolean,
    isSelected: Boolean,
    isSelectionMode: Boolean,
    cardShape: RoundedCornerShape,
    onAssetClick: (MediaAsset) -> Unit,
    onAssetLongClick: ((MediaAsset) -> Unit)?,
    modifier: Modifier = Modifier,
) {
    // 动图原件解析（拍板条目 9：动图卡必须动画）：解析完成前先渲服务端缩略图。
    // animatedOrigUrl=null 表示静态图，或动图尚未解析完成（此刻 model 仍是缩略图直链）
    var animatedOrigUrl by remember(asset.id) { mutableStateOf<String?>(null) }
    if (asset.mediaType == MediaKind.ANIMATED_IMAGE) {
        LaunchedEffect(asset.id) {
            animatedOrigUrl = animatedUrlResolver(asset.id)
        }
    }
    val thumbModel = animatedOrigUrl ?: asset.thumbUrl
    // 原件不落盘（2026-09-18，U10-5 口径外延到网格）：动图卡一旦切到原件直链即关磁盘
    // 缓存——原件体积大，落盘会挤爆 LRU 档位把小缩略图淘掉（用户实测本地缓存 1.7GB vs
    // 服务端缩略图仅 155MB 的主因）；缩略图阶段/静态图照常落盘
    val diskCacheEnabled = animatedOrigUrl == null
    val allowHardware = asset.mediaType != MediaKind.ANIMATED_IMAGE
    // exp#4 预载翼的入队上下文（单例 ImageLoader 经 context 取，与详情预载链同源）
    val context = LocalContext.current
    val haptic = LocalHapticFeedback.current

    val clickModifier = if (isSelectionMode) {
        Modifier.clickable {
            haptic.performHapticFeedback(HapticFeedbackType.TextHandleMove)
            onAssetClick(asset)
        }
    } else {
        Modifier.combinedClickable(
            onClick = {
                preloadDetailPoster(context, asset.mediaType, thumbModel, diskCacheEnabled)
                onAssetClick(asset)
            },
            onLongClick = onAssetLongClick?.let { action ->
                {
                    haptic.performHapticFeedback(HapticFeedbackType.LongPress)
                    action(asset)
                }
            },
        )
    }

    Box(
        modifier = modifier
            .padding(CARD_OUTER_PADDING)
            .fillMaxWidth()
            .thumbnailAspectRatio()
            .clip(cardShape)
            .then(
                if (isSelectionMode && isSelected) {
                    Modifier.border(
                        width = 2.5.dp,
                        color = MaterialTheme.colorScheme.primary,
                        shape = cardShape,
                    )
                } else {
                    Modifier
                },
            )
            .then(clickModifier),
    ) {
        QimengThumbnail(
            model = thumbModel,
            contentDescription = asset.title,
            paused = paused,
            diskCacheEnabled = diskCacheEnabled,
            allowHardware = allowHardware,
            modifier = Modifier.fillMaxSize(),
        )

        // 多选模式且已选中时加半透明主题色遮罩
        if (isSelectionMode && isSelected) {
            Box(
                modifier = Modifier
                    .fillMaxSize()
                    .background(MaterialTheme.colorScheme.primary.copy(alpha = 0.22f)),
            )
        }

        if (asset.mediaType in DURATION_BADGE_TYPES) {
            formatDurationBadge(asset.durationMs)?.let { badge ->
                Text(
                    text = badge,
                    style = DurationBadgeTextStyle,
                    modifier = Modifier
                        .align(Alignment.BottomEnd)
                        .padding(QimengDimens.SpaceM), // 旧版角标距右下 8dp（SpaceM 同档）
                )
            }
        }

        // 多选模式指示器（右上角）
        if (isSelectionMode) {
            Box(
                modifier = Modifier
                    .align(Alignment.TopEnd)
                    .padding(8.dp)
                    .size(24.dp),
                contentAlignment = Alignment.Center,
            ) {
                if (isSelected) {
                    Box(
                        modifier = Modifier
                            .fillMaxSize()
                            .background(MaterialTheme.colorScheme.primary, CircleShape),
                        contentAlignment = Alignment.Center,
                    ) {
                        Icon(
                            imageVector = CheckMarkIcon,
                            contentDescription = "已选中",
                            tint = MaterialTheme.colorScheme.onPrimary,
                            modifier = Modifier.size(16.dp),
                        )
                    }
                } else {
                    Box(
                        modifier = Modifier
                            .fillMaxSize()
                            .background(Color.Black.copy(alpha = 0.35f), CircleShape)
                            .border(1.5.dp, Color.White.copy(alpha = 0.85f), CircleShape),
                    )
                }
            }
        }
    }
}
