package media.qimeng.app.feature.stats

import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material3.HorizontalDivider
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Surface
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import media.qimeng.app.core.model.StatsEngagementValues
import media.qimeng.app.core.model.StatsLibraryGrowthValues
import media.qimeng.app.core.model.StatsLibraryHealthValues
import media.qimeng.app.core.model.StatsOverviewValues
import media.qimeng.app.core.model.StatsRangeOption
import media.qimeng.app.core.ui.component.formatBytesHumanReadable
import media.qimeng.app.core.ui.theme.QimengBrandColors
import media.qimeng.app.core.ui.theme.softDaylightShadow

private val INSIGHT_PROGRESS_HEIGHT = 4.dp
private val INSIGHT_BADGE_CORNER = 999.dp
private val INSIGHT_CELL_GAP = 14.dp
private const val INSIGHT_MUTED_BAR_ALPHA = 0.45f
private const val INSIGHT_DIVIDER_ALPHA = 0.55f
private const val FULL_PERCENT_FLOAT = 100f

/**
 * 统计主页「库健康与互动」概览卡片（Obsidian Clean）：
 * 仅在服务端至少返回 [StatsOverviewValues.libraryHealth] / [StatsOverviewValues.engagement] /
 * [StatsOverviewValues.libraryGrowth] 之一时渲染，避免旧服务端出现空壳。
 */
@Composable
internal fun LibraryHealthEngagementCard(
    overview: StatsOverviewValues,
    onOpenDetail: () -> Unit,
) {
    val health = overview.libraryHealth
    val engagement = overview.engagement
    val growth = overview.libraryGrowth
    if (health == null && engagement == null && growth == null) return

    val cells = buildList {
        if (health != null) {
            add(InsightCell.VIEWED)
            add(InsightCell.ORGANIZED)
        }
        if (engagement != null) add(InsightCell.ENGAGEMENT)
        if (growth != null) add(InsightCell.GROWTH)
    }

    val shape = RoundedCornerShape(STAT_CARD_CORNER_RADIUS)
    Surface(
        onClick = onOpenDetail,
        color = statsCardColor(),
        shape = shape,
        modifier = Modifier
            .fillMaxWidth()
            .softDaylightShadow(shape),
    ) {
        Column(
            modifier = Modifier.padding(12.dp),
            verticalArrangement = Arrangement.spacedBy(12.dp),
        ) {
            Row(
                modifier = Modifier.fillMaxWidth(),
                horizontalArrangement = Arrangement.SpaceBetween,
                verticalAlignment = Alignment.CenterVertically,
            ) {
                Text(
                    text = "库健康与互动",
                    style = MaterialTheme.typography.titleMedium.copy(fontSize = 14.sp, fontWeight = FontWeight.Bold),
                    color = MaterialTheme.colorScheme.onSurface,
                )
                Text(
                    text = "查看明细 ›",
                    style = MaterialTheme.typography.labelMedium.copy(fontWeight = FontWeight.Normal),
                    color = MaterialTheme.colorScheme.primary,
                )
            }
            val rows = cells.chunked(2)
            rows.forEachIndexed { rowIndex, rowCells ->
                if (rowIndex > 0) {
                    HorizontalDivider(
                        color = MaterialTheme.colorScheme.outlineVariant.copy(alpha = INSIGHT_DIVIDER_ALPHA),
                    )
                }
                Row(
                    modifier = Modifier.fillMaxWidth(),
                    horizontalArrangement = Arrangement.spacedBy(INSIGHT_CELL_GAP),
                    verticalAlignment = Alignment.Top,
                ) {
                    rowCells.forEach { cell ->
                        val cellModifier = Modifier.weight(1f)
                        when (cell) {
                            InsightCell.VIEWED -> health?.let { ViewedCoverageCell(overview.totalFiles, it, cellModifier) }
                            InsightCell.ORGANIZED -> health?.let { OrganizationCoverageCell(overview.totalFiles, it, cellModifier) }
                            InsightCell.ENGAGEMENT -> engagement?.let { EngagementSummaryCell(it, cellModifier) }
                            InsightCell.GROWTH -> growth?.let { WindowGrowthCell(it, cellModifier) }
                        }
                    }
                    if (rowCells.size < 2) Spacer(modifier = Modifier.weight(1f))
                }
            }
        }
    }
}

/** 主页概览卡内的摘要格种类（按服务端实际返回的子对象装配） */
private enum class InsightCell { VIEWED, ORGANIZED, ENGAGEMENT, GROWTH }

@Composable
private fun ViewedCoverageCell(
    totalFiles: Int,
    health: StatsLibraryHealthValues,
    modifier: Modifier,
) {
    val pct = coveragePercent(health.everViewedFilesCount, totalFiles)
    Column(modifier = modifier, verticalArrangement = Arrangement.spacedBy(6.dp)) {
        Text(
            text = "已看覆盖率",
            fontSize = 11.sp,
            color = MaterialTheme.colorScheme.onSurfaceVariant,
        )
        Text(
            text = pct?.let { "$it%" } ?: DETAIL_UNAVAILABLE_TEXT,
            fontSize = 20.sp,
            fontWeight = FontWeight.Bold,
            color = MaterialTheme.colorScheme.primary,
        )
        InsightProgressBar(
            percent = pct ?: 0,
            fillColor = MaterialTheme.colorScheme.primary,
        )
        Text(
            text = "已看 ${formatCountCompact(health.everViewedFilesCount)} · 未看 ${formatCountCompact(health.neverViewedFilesCount)}",
            fontSize = 11.sp,
            color = MaterialTheme.colorScheme.onSurfaceVariant,
            maxLines = 1,
            overflow = TextOverflow.Ellipsis,
        )
    }
}

@Composable
private fun OrganizationCoverageCell(
    totalFiles: Int,
    health: StatsLibraryHealthValues,
    modifier: Modifier,
) {
    val authoredPct = coveragePercent(health.authoredFilesCount, totalFiles)
    val taggedPct = coveragePercent(health.taggedFilesCount, totalFiles)
    Column(modifier = modifier, verticalArrangement = Arrangement.spacedBy(6.dp)) {
        Row(
            modifier = Modifier.fillMaxWidth(),
            horizontalArrangement = Arrangement.SpaceBetween,
            verticalAlignment = Alignment.CenterVertically,
        ) {
            Text(
                text = "整理覆盖",
                fontSize = 11.sp,
                color = MaterialTheme.colorScheme.onSurfaceVariant,
            )
            Text(
                text = "待整理 ${formatCountCompact(health.unorganizedFilesCount)}",
                fontSize = 10.sp,
                color = MaterialTheme.colorScheme.onSurfaceVariant,
                maxLines = 1,
                overflow = TextOverflow.Ellipsis,
            )
        }
        LabeledCoverageBar(
            label = "作者",
            percent = authoredPct,
            fillColor = MaterialTheme.colorScheme.primary,
        )
        LabeledCoverageBar(
            label = "标签",
            percent = taggedPct,
            fillColor = QimengBrandColors.ActivityAnimated,
        )
    }
}

@Composable
private fun LabeledCoverageBar(
    label: String,
    percent: Int?,
    fillColor: Color,
) {
    Column(verticalArrangement = Arrangement.spacedBy(3.dp)) {
        Row(
            modifier = Modifier.fillMaxWidth(),
            horizontalArrangement = Arrangement.SpaceBetween,
            verticalAlignment = Alignment.CenterVertically,
        ) {
            Text(
                text = label,
                fontSize = 11.sp,
                color = MaterialTheme.colorScheme.onSurface,
            )
            Text(
                text = percent?.let { "$it%" } ?: DETAIL_UNAVAILABLE_TEXT,
                fontSize = 11.sp,
                fontWeight = FontWeight.SemiBold,
                color = MaterialTheme.colorScheme.onSurface,
            )
        }
        InsightProgressBar(percent = percent ?: 0, fillColor = fillColor)
    }
}

@Composable
private fun EngagementSummaryCell(
    engagement: StatsEngagementValues,
    modifier: Modifier,
) {
    Column(modifier = modifier, verticalArrangement = Arrangement.spacedBy(6.dp)) {
        Text(
            text = "互动汇总",
            fontSize = 11.sp,
            color = MaterialTheme.colorScheme.onSurfaceVariant,
        )
        EngagementMetricLine(
            label = "收藏",
            totalText = formatCountCompact(engagement.favoriteFilesCount),
            deltaText = "+${formatCountCompact(engagement.windowFavoritesCount)}",
        )
        EngagementMetricLine(
            label = "点赞",
            totalText = formatCountCompact(engagement.totalLikesCount),
            deltaText = "+${formatCountCompact(engagement.windowLikesCount)}",
        )
    }
}

@Composable
private fun EngagementMetricLine(
    label: String,
    totalText: String,
    deltaText: String,
) {
    Row(
        modifier = Modifier.fillMaxWidth(),
        horizontalArrangement = Arrangement.SpaceBetween,
        verticalAlignment = Alignment.CenterVertically,
    ) {
        Row(
            horizontalArrangement = Arrangement.spacedBy(4.dp),
            verticalAlignment = Alignment.CenterVertically,
        ) {
            Text(
                text = label,
                fontSize = 11.sp,
                color = MaterialTheme.colorScheme.onSurfaceVariant,
            )
            Text(
                text = totalText,
                fontSize = 14.sp,
                fontWeight = FontWeight.Bold,
                color = MaterialTheme.colorScheme.onSurface,
            )
        }
        DeltaPillBadge(text = deltaText, highlight = true)
    }
}

@Composable
private fun WindowGrowthCell(
    growth: StatsLibraryGrowthValues,
    modifier: Modifier,
) {
    Column(modifier = modifier, verticalArrangement = Arrangement.spacedBy(6.dp)) {
        Text(
            text = "本窗口新入库",
            fontSize = 11.sp,
            color = MaterialTheme.colorScheme.onSurfaceVariant,
        )
        Text(
            text = "+${formatCountCompact(growth.windowAddedFilesCount)} 个",
            fontSize = 20.sp,
            fontWeight = FontWeight.Bold,
            color = MaterialTheme.colorScheme.primary,
            maxLines = 1,
            overflow = TextOverflow.Ellipsis,
        )
        Text(
            text = "新增容量 ${formatBytesHumanReadable(growth.windowAddedSizeBytes)}",
            fontSize = 11.sp,
            color = MaterialTheme.colorScheme.onSurfaceVariant,
            maxLines = 1,
            overflow = TextOverflow.Ellipsis,
        )
    }
}

/**
 * 分布详情页「库健康与整理度」明细卡（静态库存口径，不随时间窗口变化）。
 */
@Composable
internal fun LibraryHealthDetailCard(
    totalFiles: Int,
    health: StatsLibraryHealthValues,
) {
    val shape = RoundedCornerShape(STAT_CARD_CORNER_RADIUS)
    val mutedFill = MaterialTheme.colorScheme.onSurfaceVariant.copy(alpha = INSIGHT_MUTED_BAR_ALPHA)
    Surface(
        color = MaterialTheme.colorScheme.surface,
        shape = shape,
        modifier = Modifier
            .fillMaxWidth()
            .softDaylightShadow(shape),
    ) {
        Column(
            modifier = Modifier.padding(12.dp),
            verticalArrangement = Arrangement.spacedBy(10.dp),
        ) {
            Column(verticalArrangement = Arrangement.spacedBy(2.dp)) {
                Text(
                    text = "库健康与整理度",
                    fontSize = 14.sp,
                    fontWeight = FontWeight.Bold,
                    color = MaterialTheme.colorScheme.onSurface,
                )
                Text(
                    text = "静态库存口径 · 共 ${formatCountDetail(totalFiles)} 个现存文件",
                    fontSize = 11.sp,
                    color = MaterialTheme.colorScheme.onSurfaceVariant,
                )
            }
            HealthDetailRow("历史已看", "至少浏览 1 次", health.everViewedFilesCount, totalFiles, MaterialTheme.colorScheme.primary)
            HealthDetailRow("未看库存", "历史 0 次浏览", health.neverViewedFilesCount, totalFiles, mutedFill)
            HealthDetailRow("作者归属", "含常规与 COS 作者", health.authoredFilesCount, totalFiles, MaterialTheme.colorScheme.primary)
            HealthDetailRow("标签覆盖", "至少打有 1 个标签", health.taggedFilesCount, totalFiles, QimengBrandColors.ActivityAnimated)
            HealthDetailRow("待整理", "无作者且无标签", health.unorganizedFilesCount, totalFiles, mutedFill)
        }
    }
}

@Composable
private fun HealthDetailRow(
    label: String,
    caption: String,
    count: Int,
    totalFiles: Int,
    fillColor: Color,
) {
    val pct = coveragePercent(count, totalFiles)
    Column(verticalArrangement = Arrangement.spacedBy(4.dp)) {
        Row(
            modifier = Modifier.fillMaxWidth(),
            horizontalArrangement = Arrangement.SpaceBetween,
            verticalAlignment = Alignment.CenterVertically,
        ) {
            Row(
                horizontalArrangement = Arrangement.spacedBy(6.dp),
                verticalAlignment = Alignment.CenterVertically,
                modifier = Modifier.weight(1f),
            ) {
                Text(
                    text = label,
                    fontSize = 12.sp,
                    fontWeight = FontWeight.SemiBold,
                    color = MaterialTheme.colorScheme.onSurface,
                )
                Text(
                    text = caption,
                    fontSize = 10.sp,
                    color = MaterialTheme.colorScheme.onSurfaceVariant,
                    maxLines = 1,
                    overflow = TextOverflow.Ellipsis,
                )
            }
            Text(
                text = "${formatCountDetail(count)} · ${pct?.let { "$it%" } ?: DETAIL_UNAVAILABLE_TEXT}",
                fontSize = 12.sp,
                fontWeight = FontWeight.Bold,
                color = MaterialTheme.colorScheme.primary,
            )
        }
        InsightProgressBar(percent = pct ?: 0, fillColor = fillColor)
    }
}

/**
 * 分布详情页「互动与入库增长」明细卡（兼容仅返回部分子对象的服务端）。
 */
@Composable
internal fun EngagementGrowthDetailCard(
    range: StatsRangeOption,
    engagement: StatsEngagementValues?,
    growth: StatsLibraryGrowthValues?,
) {
    if (engagement == null && growth == null) return
    val cells = buildList {
        if (engagement != null) {
            add(Triple("当前收藏", formatCountDetail(engagement.favoriteFilesCount), "现存已收藏文件"))
            add(Triple("窗口新增收藏", "+${formatCountDetail(engagement.windowFavoritesCount)}", "统计窗口：${rangeLabel(range)}"))
            add(Triple("累计获赞", formatCountDetail(engagement.totalLikesCount), "获赞文件 ${formatCountDetail(engagement.likedFilesCount)} 个"))
            add(Triple("窗口新增点赞", "+${formatCountDetail(engagement.windowLikesCount)}", "统计窗口：${rangeLabel(range)}"))
        }
        if (growth != null) {
            add(Triple("窗口新入库", "+${formatCountDetail(growth.windowAddedFilesCount)} 个", "按入库时间统计"))
            add(Triple("新增入库容量", formatSizeDetail(growth.windowAddedSizeBytes), "统计窗口：${rangeLabel(range)}"))
        }
    }
    val shape = RoundedCornerShape(STAT_CARD_CORNER_RADIUS)
    Surface(
        color = MaterialTheme.colorScheme.surface,
        shape = shape,
        modifier = Modifier
            .fillMaxWidth()
            .softDaylightShadow(shape),
    ) {
        Column(
            modifier = Modifier.padding(12.dp),
            verticalArrangement = Arrangement.spacedBy(10.dp),
        ) {
            Column(verticalArrangement = Arrangement.spacedBy(2.dp)) {
                Text(
                    text = "互动与入库增长",
                    fontSize = 14.sp,
                    fontWeight = FontWeight.Bold,
                    color = MaterialTheme.colorScheme.onSurface,
                )
                Text(
                    text = "统计窗口：${rangeLabel(range)}",
                    fontSize = 11.sp,
                    color = MaterialTheme.colorScheme.onSurfaceVariant,
                )
            }
            cells.chunked(2).forEachIndexed { rowIndex, rowCells ->
                if (rowIndex > 0) {
                    HorizontalDivider(
                        color = MaterialTheme.colorScheme.outlineVariant.copy(alpha = INSIGHT_DIVIDER_ALPHA),
                    )
                }
                Row(
                    modifier = Modifier.fillMaxWidth(),
                    horizontalArrangement = Arrangement.spacedBy(INSIGHT_CELL_GAP),
                ) {
                    rowCells.forEach { (label, value, sub) ->
                        Column(
                            modifier = Modifier.weight(1f),
                            verticalArrangement = Arrangement.spacedBy(2.dp),
                        ) {
                            Text(
                                text = label,
                                fontSize = 11.sp,
                                color = MaterialTheme.colorScheme.onSurfaceVariant,
                            )
                            Text(
                                text = value,
                                fontSize = 16.sp,
                                fontWeight = FontWeight.Bold,
                                color = MaterialTheme.colorScheme.primary,
                                maxLines = 1,
                                overflow = TextOverflow.Ellipsis,
                            )
                            Text(
                                text = sub,
                                fontSize = 10.sp,
                                color = MaterialTheme.colorScheme.onSurfaceVariant,
                                maxLines = 1,
                                overflow = TextOverflow.Ellipsis,
                            )
                        }
                    }
                    if (rowCells.size < 2) Spacer(modifier = Modifier.weight(1f))
                }
            }
        }
    }
}

@Composable
internal fun DeltaPillBadge(text: String, highlight: Boolean) {
    Surface(
        shape = RoundedCornerShape(INSIGHT_BADGE_CORNER),
        color = if (highlight) {
            MaterialTheme.colorScheme.primaryContainer
        } else {
            MaterialTheme.colorScheme.surfaceVariant
        },
    ) {
        Text(
            text = text,
            fontSize = 10.sp,
            fontWeight = FontWeight.SemiBold,
            color = if (highlight) {
                MaterialTheme.colorScheme.primary
            } else {
                MaterialTheme.colorScheme.onSurfaceVariant
            },
            modifier = Modifier.padding(horizontal = 6.dp, vertical = 2.dp),
        )
    }
}

@Composable
private fun InsightProgressBar(
    percent: Int,
    fillColor: Color,
    modifier: Modifier = Modifier,
) {
    val clamped = percent.coerceIn(0, 100)
    Box(
        modifier = modifier
            .fillMaxWidth()
            .height(INSIGHT_PROGRESS_HEIGHT)
            .clip(CircleShape)
            .background(MaterialTheme.colorScheme.surfaceVariant),
    ) {
        if (clamped > 0) {
            Box(
                modifier = Modifier
                    .fillMaxWidth(clamped / FULL_PERCENT_FLOAT)
                    .height(INSIGHT_PROGRESS_HEIGHT)
                    .clip(CircleShape)
                    .background(fillColor),
            )
        }
    }
}
