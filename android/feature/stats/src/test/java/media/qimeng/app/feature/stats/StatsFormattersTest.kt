package media.qimeng.app.feature.stats

import media.qimeng.app.core.model.ReviewHourValues
import media.qimeng.app.core.model.StatsEngagementValues
import media.qimeng.app.core.model.StatsLibraryGrowthValues
import media.qimeng.app.core.model.StatsLibraryHealthValues
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test

/**
 * 统计页纯函数单测（任务I I3）：数值气泡文本拼装（单系列/多系列含系列名/空目标）、
 * 时长格式化（数字卡「总浏览时长」四档）。零 Android/Compose 依赖（色只作 ARGB Int 键）。
 */
class StatsFormattersTest {

    // 任意固定 ARGB（只作 map 键，色彩语义无关）
    private val colorImage = 0xFF3F51B5.toInt()
    private val colorVideo = 0xFFE91E63.toInt()

    @Test
    fun `单系列气泡只出数值`() {
        val text = formatBubbleText(
            points = listOf(12.0 to colorImage),
            namesByColorArgb = emptyMap(),
            suffix = "次",
        )
        assertEquals("12次", text)
    }

    @Test
    fun `多系列气泡逐系列拼名`() {
        val text = formatBubbleText(
            points = listOf(12.0 to colorImage, 3.0 to colorVideo),
            namesByColorArgb = mapOf(colorImage to "图片", colorVideo to "视频"),
            suffix = "次",
        )
        assertEquals("图片 12次 · 视频 3次", text)
    }

    @Test
    fun `非整数值保留一位小数`() {
        assertEquals("1.5次", formatPointValue(1.5, "次"))
        assertEquals("12次", formatPointValue(12.0, "次"))
        assertEquals("0次", formatPointValue(0.0, "次"))
    }

    @Test
    fun `空目标气泡为空串`() {
        assertEquals("", formatBubbleText(points = emptyList(), namesByColorArgb = emptyMap(), suffix = "次"))
    }

    @Test
    fun `时长四档格式化`() {
        assertEquals("59秒", formatDurationSeconds(59))
        // 分档边界：<60 秒 / <3600 秒 / <86400 秒 / 其余；分档后缀「分」对齐旧版（38分）
        assertEquals("1分", formatDurationSeconds(60))
        assertEquals("59分", formatDurationSeconds(3600 - 1))
        assertEquals("1小时", formatDurationSeconds(3600))
        assertEquals("1.5小时", formatDurationSeconds(5400))
        // 小时档四舍五入到 0.1h（23h59m59s 显示 24小时——显示格式四舍五入口径）
        assertEquals("24小时", formatDurationSeconds(23 * 3600 + 3599))
        assertEquals("2天", formatDurationSeconds(2 * 86400))
        assertEquals("1.5天", formatDurationSeconds(36 * 3600))
    }

    @Test
    fun `千分位显示`() {
        assertEquals("1,234", 1234.toDisplayText())
        assertEquals("1,234,567", 1234567L.toDisplayText())
    }

    @Test
    fun `数字卡紧凑计数三档`() {
        // 千位以下裸数（旧版数字卡「100」「24」同款）
        assertEquals("0", formatCountCompact(0))
        assertEquals("999", formatCountCompact(999))
        // k 档 1 位小数去尾零（旧版总文件数 6339 →「6.3k」）
        assertEquals("1k", formatCountCompact(1000))
        assertEquals("6.3k", formatCountCompact(6339))
        assertEquals("999.9k", formatCountCompact(999_949))
        // M 档同式进位
        assertEquals("1M", formatCountCompact(1_000_000))
        assertEquals("2.5M", formatCountCompact(2_500_000))
    }

    // ---------- 详情页专用（2026-09-13 视觉复刻批，旧版 StatsFormatHelper 口径锁定） ----------

    @Test
    fun `详情页紧凑计数万k双档不去尾零`() {
        // 裸数档（<1000）
        assertEquals("0", formatCountDetail(0))
        assertEquals("999", formatCountDetail(999))
        // k 档 1 位小数原样（旧版 String format 不去尾零：1000 →「1.0k」）
        assertEquals("1.0k", formatCountDetail(1000))
        assertEquals("9.9k", formatCountDetail(9900))
        // 万档（≥10000，与主页 k/M 口径刻意不同）
        assertEquals("1.0万", formatCountDetail(10_000))
        assertEquals("1.5万", formatCountDetail(15_000))
        assertEquals("12.3万", formatCountDetail(123_456))
    }

    @Test
    fun `详情页大小四档`() {
        assertEquals("0B", formatSizeDetail(0))
        assertEquals("512B", formatSizeDetail(512))
        assertEquals("1.0KB", formatSizeDetail(1024))
        assertEquals("1.5KB", formatSizeDetail(1536))
        assertEquals("1.0MB", formatSizeDetail(1024L * 1024))
        assertEquals("1.0GB", formatSizeDetail(1024L * 1024 * 1024))
        assertEquals("2.5GB", formatSizeDetail((2.5 * 1024 * 1024 * 1024).toLong()))
    }

    @Test
    fun `详情页停留时长三档`() {
        // 旧版 formatDuration 逐字：0秒 / X秒 / X分X秒 / X小时X分
        assertEquals("0秒", formatDurationDetail(0))
        assertEquals("0秒", formatDurationDetail(-5))
        assertEquals("45秒", formatDurationDetail(45))
        assertEquals("59分59秒", formatDurationDetail(59L * 60 + 59))
        assertEquals("1小时0分", formatDurationDetail(3600))
        assertEquals("1小时23分", formatDurationDetail(3600L + 23 * 60 + 5))
    }

    @Test
    fun `详情页平均浏览一位小数不去尾零`() {
        assertEquals("0.0", formatAvgViewsDetail(0.0))
        assertEquals("3.0", formatAvgViewsDetail(3.0))
        assertEquals("3.7", formatAvgViewsDetail(3.69))
    }

    @Test
    fun `排行进度百分比边界`() {
        assertEquals(100, rankProgressPercent(50, 50))
        assertEquals(50, rankProgressPercent(25, 50))
        assertEquals(1, rankProgressPercent(1, 200)) // 下限 1%（原始 0.5% 截断为 0 后被抬到 1）
        assertEquals(100, rankProgressPercent(60, 50)) // 上限 100%
        // 陷阱#11：value≤0 或 max≤0 → 0（禁 coerceIn 抬成 1%、防除零）
        assertEquals(0, rankProgressPercent(0, 50))
        assertEquals(0, rankProgressPercent(10, 0))
        assertEquals(0, rankProgressPercent(0, 0))
    }

    @Test
    fun `详情页紧凑计数支持Long域`() {
        assertEquals("0", formatCountDetail(0L))
        assertEquals("1.2k", formatCountDetail(1_234L))
        assertEquals("12.3万", formatCountDetail(123_456L))
    }

    @Test
    fun `覆盖率百分比与扩展字段存在性边界`() {
        assertNull(coveragePercent(0, 0))
        assertNull(coveragePercent(5, -1))
        assertEquals(0, coveragePercent(0, 100))
        assertEquals(0, coveragePercent(-3, 100))
        assertEquals(67, coveragePercent(2, 3))
        assertEquals(100, coveragePercent(120, 100))

        assertFalse(statsOverview().hasLibraryInsightData())
        assertTrue(statsOverview().copy(libraryHealth = StatsLibraryHealthValues()).hasLibraryInsightData())
        assertTrue(statsOverview().copy(engagement = StatsEngagementValues()).hasLibraryInsightData())
        assertTrue(statsOverview().copy(libraryGrowth = StatsLibraryGrowthValues()).hasLibraryInsightData())
    }

    @Test
    fun `浏览回顾环比百分比与徽标格式`() {
        assertNull(reviewDeltaPercent(10, 0))
        assertNull(reviewDeltaPercent(10, -5))
        assertEquals(50, reviewDeltaPercent(6, 4))
        assertEquals(-25, reviewDeltaPercent(3, 4))
        assertEquals(0, reviewDeltaPercent(4, 4))
        assertEquals("+50%", formatReviewDeltaBadge(50))
        assertEquals("-25%", formatReviewDeltaBadge(-25))
        assertEquals("0%", formatReviewDeltaBadge(0))
    }

    @Test
    fun `探索回访拆分恒和为100且空值返回null`() {
        assertNull(explorationSplitPercents(0, 0))
        assertNull(explorationSplitPercents(-1, -2))
        assertEquals(ExplorationSplit(100, 0), explorationSplitPercents(5, 0))
        assertEquals(ExplorationSplit(0, 100), explorationSplitPercents(0, 5))
        assertEquals(ExplorationSplit(33, 67), explorationSplitPercents(2, 4))
        val odd = explorationSplitPercents(1, 2)!!
        assertEquals(100, odd.firstPercent + odd.repeatPercent)
    }

    @Test
    fun `峰值活跃小时按时长优先再看次数与较早小时`() {
        assertNull(peakActiveHour(emptyList()))
        assertNull(peakActiveHour((0..23).map { ReviewHourValues(it, views = 0, seconds = 0) }))

        val bySeconds = listOf(
            ReviewHourValues(9, views = 10, seconds = 120),
            ReviewHourValues(21, views = 4, seconds = 300),
            ReviewHourValues(22, views = 8, seconds = 300),
        )
        assertEquals(22, peakActiveHour(bySeconds)?.hour)

        val tiedSecondsAndViews = listOf(
            ReviewHourValues(21, views = 5, seconds = 300),
            ReviewHourValues(22, views = 5, seconds = 300),
        )
        assertEquals(21, peakActiveHour(tiedSecondsAndViews)?.hour)

        val viewsOnly = listOf(
            ReviewHourValues(8, views = 0, seconds = 0),
            ReviewHourValues(14, views = 3, seconds = 0),
        )
        assertEquals(14, peakActiveHour(viewsOnly)?.hour)
    }
}
