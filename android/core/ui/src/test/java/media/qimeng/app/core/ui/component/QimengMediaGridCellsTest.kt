package media.qimeng.app.core.ui.component

import media.qimeng.app.core.model.GridSection
import media.qimeng.app.core.model.MediaAsset
import media.qimeng.app.core.model.MediaKind
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test

/**
 * 网格扁平化/去重纯函数单测（exp#5，2026-09-10 ui/expressive 分支；任务W W2 注释清偿
 * ——共享元素机制已随第一百九十八笔撤除，去重动机改为陈述现状）：服务端单响应若含
 * 重复资产 id，同屏双卡会撞 LazyVerticalGrid 项 key 唯一性约束（java.lang.IllegalArgumentException
 * 直接崩）——[flattenGridCells] 在 key 铸造点按 id 收敛做崩溃防御。
 * 锁定口径：顺序保持首现位、跨段去重、组头不参与去重、正常数据输出零变化。
 * 全部纯 JVM，无 Android 依赖（core:ui 铁律）。
 */
class QimengMediaGridCellsTest {

    @Test
    fun `viewport prefetch selects nearby rows in either direction and skips animated originals`() {
        val items = (0..9).map { asset("$it").copy(thumbUrl = "https://example.org/$it.webp") }
        val cells = flattenGridCells(listOf(GridSection(label = "group", items = items)))
        assertEquals(listOf("https://example.org/2.webp", "https://example.org/3.webp", "https://example.org/4.webp", "https://example.org/5.webp"),
            nearbyThumbnailUrls(cells, first = 0, last = 2, columns = 2, forward = true))
        assertEquals(listOf("https://example.org/4.webp", "https://example.org/3.webp", "https://example.org/2.webp", "https://example.org/1.webp"),
            nearbyThumbnailUrls(cells, first = 6, last = 8, columns = 2, forward = false))
        val animated = listOf(GridCell(null, items[0]), GridCell(null, items[1].copy(mediaType = MediaKind.ANIMATED_IMAGE)))
        assertEquals(emptyList<String>(), nearbyThumbnailUrls(animated, 0, 0, 2, true))
        assertEquals(emptyList<String>(), nearbyThumbnailUrls(cells, -1, -1, 2, true))
    }

    private fun asset(id: String) = MediaAsset(
        id = id,
        fileName = "$id.jpg",
        title = id,
        mediaType = MediaKind.IMAGE,
        thumbUrl = null,
        source = null,
        characters = emptyList(),
        isFavorite = false,
        authorNames = emptyList(),
        modifiedAtMs = null,
        durationMs = null,
        viewCount = null,
        playCount = null,
        lastViewedAtMs = null,
    )

    private fun assetIds(cells: List<GridCell>): List<String> =
        cells.mapNotNull { it.asset?.id }

    @Test
    fun `重复id输入 - 输出唯一且保持首现位`() {
        val sections = listOf(
            GridSection(label = "", items = listOf(asset("a"), asset("b"), asset("a"))),
        )
        val cells = flattenGridCells(sections)
        assertEquals(listOf("a", "b"), assetIds(cells))
    }

    @Test
    fun `跨段去重 - 组头恒渲染且后段重复丢弃`() {
        val sections = listOf(
            GridSection(label = "2026-09-09  2 项", items = listOf(asset("a"), asset("b"))),
            GridSection(label = "2026-09-08  2 项", items = listOf(asset("b"), asset("c"))),
        )
        val cells = flattenGridCells(sections)
        // 组头两个 + 去重后 a、b、c 三卡（后段的 b 是重复，丢弃；c 保留）
        assertEquals(5, cells.size)
        assertEquals(listOf("a", "b", "c"), assetIds(cells))
        assertEquals("2026-09-09  2 项", cells[0].header)
        assertEquals("2026-09-08  2 项", cells[3].header)
    }

    @Test
    fun `无重复数据 - 输出与不去重版本逐格相同（零语义变化）`() {
        val sections = listOf(
            GridSection(label = "组头", items = listOf(asset("a"), asset("b"))),
            GridSection(label = "", items = listOf(asset("c"))),
        )
        val cells = flattenGridCells(sections)
        // 组头 + a、b + （空 label 段无组头）+ c
        assertEquals(4, cells.size)
        assertEquals("组头", cells[0].header)
        assertEquals(listOf("a", "b", "c"), assetIds(cells))
    }

    @Test
    fun `空段与全重复段 - 组头仍保留（防御路径不裁剪）`() {
        val sections = listOf(
            GridSection(label = "空段", items = emptyList()),
            GridSection(label = "全重复段", items = listOf(asset("a"))),
            GridSection(label = "尾段", items = listOf(asset("a"))),
        )
        val cells = flattenGridCells(sections)
        // 空段组头 + 全重复段组头 + a（首现）+ 尾段组头（尾段的 a 重复丢弃）= 4 格
        assertEquals(4, cells.size)
        assertEquals(listOf("a"), assetIds(cells))
        assertEquals("空段", cells[0].header)
        assertEquals("全重复段", cells[1].header)
        assertEquals("a", cells[2].asset?.id)
        assertEquals("尾段", cells[3].header)
    }

    @Test
    fun `filterUncachedPrefetchUrls 短路已落盘与空串条目`() {
        val cached = setOf("https://nas/thumb/1?sig=a", "https://nas/thumb/3?sig=c")
        val probed = mutableListOf<String>()
        val result = filterUncachedPrefetchUrls(
            urls = listOf(
                "https://nas/thumb/1?sig=a",
                "",
                "   ",
                "https://nas/thumb/2?sig=b",
                "https://nas/thumb/3?sig=c",
                "https://nas/thumb/4?sig=d",
            ),
            isDiskCached = { url ->
                probed += url
                url in cached
            },
        )
        assertEquals(listOf("https://nas/thumb/2?sig=b", "https://nas/thumb/4?sig=d"), result)
        assertEquals(4, probed.size)
    }

    @Test
    fun `GridFlingTracker 滞回检测高速Fling并在减速或停帧恢复预取`() {
        val tracker = GridFlingTracker(pauseSpeedPxPerSec = 1_600f, resumeSpeedPxPerSec = 700f)

        // 慢速拖动（500 px/s）：始终不暂停预取
        assertFalse(tracker.onScrollDelta(deltaPx = 50, nowMs = 0L, isScrollInProgress = true))
        assertFalse(tracker.onScrollDelta(deltaPx = 50, nowMs = 100L, isScrollInProgress = true))
        assertFalse(tracker.isFastFling)

        // 高速 Fling（4000 px/s，连续多帧跨越暂停阈值 1600 px/s）：暂停后台预取
        tracker.onScrollDelta(deltaPx = 400, nowMs = 200L, isScrollInProgress = true)
        assertTrue(tracker.onScrollDelta(deltaPx = 400, nowMs = 300L, isScrollInProgress = true))

        // 中速滞回带（保持 ~1100 px/s，介于 700~1600 之间）：维持暂停防临界抖动
        assertTrue(tracker.onScrollDelta(deltaPx = 100, nowMs = 400L, isScrollInProgress = true))

        // 减速跌破恢复阈值（~100 px/s，连续帧平滑降至 < 700）：恢复后台预取
        tracker.onScrollDelta(deltaPx = 5, nowMs = 500L, isScrollInProgress = true)
        assertFalse(tracker.onScrollDelta(deltaPx = 5, nowMs = 600L, isScrollInProgress = true))

        // 停帧 / 停止滚动立即兜底恢复
        tracker.onScrollDelta(deltaPx = 500, nowMs = 700L, isScrollInProgress = true)
        tracker.onScrollDelta(deltaPx = 500, nowMs = 800L, isScrollInProgress = true)
        assertTrue(tracker.isFastFling)
        assertFalse(tracker.onIdle())
        assertFalse(tracker.isFastFling)
    }
}
