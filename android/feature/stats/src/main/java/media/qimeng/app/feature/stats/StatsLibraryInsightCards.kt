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

internal val INSIGHT_PROGRESS_HEIGHT = 4.dp
internal val INSIGHT_BADGE_CORNER = 999.dp
internal val INSIGHT_CELL_GAP = 14.dp
internal const val INSIGHT_DIVIDER_ALPHA = 0.55f
private const val INSIGHT_TRACK_ALPHA = 0.55f
private const val FULL_PERCENT_FLOAT = 100f

/**
 * 统计主页「库健康与互动」概览卡片（Obsidian Clean）：
 * 仅在服务端至少返回 [StatsOverviewValues.libraryHealth] / [StatsOverviewValues.engagement] /
 * [StatsOverviewValues.libraryGrowth] 之一时渲染，避免旧服务端出现空壳。
 * 分布详情页的两张展开卡片拆置于同包 `StatsLibraryDetailCards.kt`。
 */
@Composable
internal fun LibraryHealthEngagementCard(
    overview: StatsOverviewValues,
    range: StatsRangeOption,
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
                            InsightCell.ENGAGEMENT -> engagement?.let { EngagementSummaryCell(it, range, cellModifier) }
                            InsightCell.GROWTH -> growth?.let { WindowGrowthCell(it, range, cellModifier) }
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
    range: StatsRangeOption,
    modifier: Modifier,
) {
    val showWindowDelta = range != StatsRangeOption.ALL
    Column(modifier = modifier, verticalArrangement = Arrangement.spacedBy(6.dp)) {
        Text(
            text = if (showWindowDelta) "互动汇总" else "累计互动",
            fontSize = 11.sp,
            color = MaterialTheme.colorScheme.onSurfaceVariant,
        )
        EngagementMetricLine(
            label = "收藏",
            totalText = formatCountCompact(engagement.favoriteFilesCount),
            deltaText = if (showWindowDelta) "+${formatCountCompact(engagement.windowFavoritesCount)}" else null,
        )
        EngagementMetricLine(
            label = "点赞",
            totalText = formatCountCompact(engagement.totalLikesCount),
            deltaText = if (showWindowDelta) "+${formatCountCompact(engagement.windowLikesCount)}" else null,
        )
    }
}

@Composable
private fun EngagementMetricLine(
    label: String,
    totalText: String,
    deltaText: String?,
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
        if (deltaText != null) {
            DeltaPillBadge(text = deltaText, highlight = true)
        }
    }
}

@Composable
private fun WindowGrowthCell(
    growth: StatsLibraryGrowthValues,
    range: StatsRangeOption,
    modifier: Modifier,
) {
    val isAll = range == StatsRangeOption.ALL
    Column(modifier = modifier, verticalArrangement = Arrangement.spacedBy(6.dp)) {
        Text(
            text = if (isAll) "累计入库规模" else "本窗口新入库",
            fontSize = 11.sp,
            color = MaterialTheme.colorScheme.onSurfaceVariant,
        )
        Text(
            text = if (isAll) {
                "${formatCountCompact(growth.windowAddedFilesCount)} 个"
            } else {
                "+${formatCountCompact(growth.windowAddedFilesCount)} 个"
            },
            fontSize = 20.sp,
            fontWeight = FontWeight.Bold,
            color = MaterialTheme.colorScheme.primary,
            maxLines = 1,
            overflow = TextOverflow.Ellipsis,
        )
        Text(
            text = if (isAll) {
                "累计容量 ${formatBytesHumanReadable(growth.windowAddedSizeBytes)}"
            } else {
                "新增容量 ${formatBytesHumanReadable(growth.windowAddedSizeBytes)}"
            },
            fontSize = 11.sp,
            color = MaterialTheme.colorScheme.onSurfaceVariant,
            maxLines = 1,
            overflow = TextOverflow.Ellipsis,
        )
    }
}

@Composable
internal fun DeltaPillBadge(text: String, highlight: Boolean) {
    Surface(
        shape = RoundedCornerShape(INSIGHT_BADGE_CORNER),
        color = if (highlight) {
            MaterialTheme.colorScheme.primaryContainer
        } else {
            MaterialTheme.colorScheme.surfaceContainerHighest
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

/**
 * 线性占比条：底槽使用半透明 `outlineVariant`，在深色 `surfaceVariant` 主页卡与
 * `surface` 详情卡上均保持清晰可见对比度。
 */
@Composable
internal fun InsightProgressBar(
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
            .background(MaterialTheme.colorScheme.outlineVariant.copy(alpha = INSIGHT_TRACK_ALPHA)),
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
