package media.qimeng.app.feature.stats

import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material3.HorizontalDivider
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Surface
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import media.qimeng.app.core.model.StatsEngagementValues
import media.qimeng.app.core.model.StatsLibraryGrowthValues
import media.qimeng.app.core.model.StatsLibraryHealthValues
import media.qimeng.app.core.model.StatsRangeOption
import media.qimeng.app.core.ui.theme.QimengBrandColors
import media.qimeng.app.core.ui.theme.softDaylightShadow

private const val INSIGHT_MUTED_BAR_ALPHA = 0.45f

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
 * 分布详情页「互动与入库增长」明细卡（兼容仅返回部分子对象的服务端；`ALL` 窗口改用全量口径文案）。
 */
@Composable
internal fun EngagementGrowthDetailCard(
    range: StatsRangeOption,
    engagement: StatsEngagementValues?,
    growth: StatsLibraryGrowthValues?,
) {
    if (engagement == null && growth == null) return
    val isAll = range == StatsRangeOption.ALL
    val cells = buildList {
        if (engagement != null) {
            if (isAll) {
                add(Triple("全部现存收藏", formatCountDetail(engagement.favoriteFilesCount), "历史全量口径"))
                add(Triple("累计获赞", formatCountDetail(engagement.totalLikesCount), "获赞文件 ${formatCountDetail(engagement.likedFilesCount)} 个"))
            } else {
                add(Triple("当前收藏", formatCountDetail(engagement.favoriteFilesCount), "现存已收藏文件"))
                add(Triple("窗口新增收藏", "+${formatCountDetail(engagement.windowFavoritesCount)}", "统计窗口：${rangeLabel(range)}"))
                add(Triple("累计获赞", formatCountDetail(engagement.totalLikesCount), "获赞文件 ${formatCountDetail(engagement.likedFilesCount)} 个"))
                add(Triple("窗口新增点赞", "+${formatCountDetail(engagement.windowLikesCount)}", "统计窗口：${rangeLabel(range)}"))
            }
        }
        if (growth != null) {
            if (isAll) {
                add(Triple("累计入库文件", "${formatCountDetail(growth.windowAddedFilesCount)} 个", "按入库时间全量统计"))
                add(Triple("累计入库容量", formatSizeDetail(growth.windowAddedSizeBytes), "历史全量口径"))
            } else {
                add(Triple("窗口新入库", "+${formatCountDetail(growth.windowAddedFilesCount)} 个", "按入库时间统计"))
                add(Triple("新增入库容量", formatSizeDetail(growth.windowAddedSizeBytes), "统计窗口：${rangeLabel(range)}"))
            }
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
                    text = if (isAll) "互动与入库总览" else "互动与入库增长",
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
