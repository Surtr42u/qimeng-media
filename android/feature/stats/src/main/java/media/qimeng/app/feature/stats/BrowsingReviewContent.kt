package media.qimeng.app.feature.stats

import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxHeight
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material3.Icon
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Surface
import androidx.compose.material3.Text
import androidx.compose.material3.HorizontalDivider
import androidx.compose.foundation.BorderStroke
import androidx.compose.runtime.Composable
import androidx.compose.runtime.key
import androidx.compose.runtime.getValue
import androidx.compose.runtime.setValue
import androidx.compose.runtime.remember
import androidx.compose.runtime.mutableStateOf
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.drawBehind
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.semantics.selected
import androidx.compose.ui.semantics.stateDescription
import androidx.compose.ui.draw.clip
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import java.util.Locale
import media.qimeng.app.core.model.BrowsingReviewValues
import media.qimeng.app.core.model.ReviewInterestValues
import media.qimeng.app.core.ui.theme.QimengBrandColors
import media.qimeng.app.core.ui.theme.softDaylightShadow
import media.qimeng.app.core.ui.icon.ChevronRightIcon

/** 手机主页只显示名称；进入详情前不请求回顾接口。 */
@Composable
internal fun BrowsingReviewEntry(onOpen: () -> Unit) {
    val shape = RoundedCornerShape(20.dp)
    Surface(color = MaterialTheme.colorScheme.surface, shape = shape,
        modifier = Modifier.fillMaxWidth().softDaylightShadow(shape).clip(shape).clickable(onClick = onOpen)) {
        Row(Modifier.fillMaxWidth().heightIn(min = 56.dp).padding(horizontal = 16.dp),
            horizontalArrangement = Arrangement.SpaceBetween, verticalAlignment = Alignment.CenterVertically) {
            Text("浏览回顾", style = MaterialTheme.typography.titleMedium)
            Icon(ChevronRightIcon, contentDescription = null)
        }
    }
}

@Composable
internal fun BrowsingReviewContent(review: BrowsingReviewValues) {
    Column(verticalArrangement = Arrangement.spacedBy(16.dp)) {
        ReviewActivity(review)
        ReviewSection {
            Text("探索与回访", style = MaterialTheme.typography.titleMedium)
            Text(if (review.range == "all") "全部已记录浏览" else "${review.fromDay} — ${review.toDay}",
                style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.onSurfaceVariant)
            val deltaPercent = if (review.range != "all" && review.comparisonAvailable && review.previousViewCount > 0L) {
                reviewDeltaPercent(review.viewCount, review.previousViewCount)
            } else null
            Row(
                modifier = Modifier.fillMaxWidth(),
                horizontalArrangement = Arrangement.spacedBy(8.dp),
                verticalAlignment = Alignment.CenterVertically,
            ) {
                Text(
                    text = "本期浏览 ${review.viewCount} 次" + if (review.range != "all") "  ·  上期 ${review.previousViewCount} 次" else "",
                    style = MaterialTheme.typography.bodyMedium,
                    modifier = Modifier.weight(1f, fill = false),
                )
                if (deltaPercent != null) {
                    DeltaPillBadge(
                        text = formatReviewDeltaBadge(deltaPercent),
                        highlight = deltaPercent > 0,
                    )
                }
            }
            Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.spacedBy(12.dp)) {
                ReviewMetric("首次浏览", review.firstViews, "次", Modifier.weight(1f))
                ReviewMetric("再次浏览", review.repeatViews, "次", Modifier.weight(1f))
            }
            explorationSplitPercents(review.firstViews, review.repeatViews)?.let { split ->
                ExplorationSplitBar(split = split)
            }
            Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.spacedBy(12.dp)) {
                ReviewMetric("浏览内容", review.uniqueFiles, "个", Modifier.weight(1f))
                ReviewMetric("活跃天数", review.activeDays, "天", Modifier.weight(1f))
            }
            Text(if (review.viewCount == 0L) "这个时段还没有浏览记录" else "每个内容的首条浏览记为首次，其后的打开记为再次浏览。",
                style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.onSurfaceVariant)
        }
        ReviewSection {
            Text("兴趣变化", style = MaterialTheme.typography.titleMedium)
            when {
                review.range == "all" -> Text("选择近7天或近30天，查看与前一时段的变化。")
                !review.comparisonAvailable -> Text("前后两个时段都有浏览记录后，这里会显示兴趣变化。")
                review.interests.isEmpty() -> Text("与前一时段相比，兴趣份额没有变化。")
                else -> {
                    Text("对比 ${review.previousFromDay} — ${review.previousToDay}",
                        style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.onSurfaceVariant)
                    listOf(true, false).forEach { rising ->
                        val items = review.interests.filter { (it.changePoints > 0) == rising }
                        if (items.isNotEmpty()) {
                            Row(Modifier.fillMaxWidth(), verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(12.dp)) {
                                Text(if (rising) "更多关注" else "较少关注", style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.onSurfaceVariant)
                                HorizontalDivider(Modifier.weight(1f), color = MaterialTheme.colorScheme.outlineVariant)
                            }
                            items.forEach { item ->
                                key(review.range, item.kind, item.id) { ReviewInterestCard(item) }
                            }
                        }
                    }
                }
            }
            Text("点击卡片查看详情 · 比较前一等长时段的浏览份额；作者与标签可多关联。",
                style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.onSurfaceVariant)
        }
    }
}

@Composable
private fun ReviewInterestCard(item: ReviewInterestValues) {
    var expanded by remember { mutableStateOf(false) }
    val rising = item.changePoints > 0
    Surface(color = MaterialTheme.colorScheme.surfaceContainerLow, shape = RoundedCornerShape(16.dp),
        border = BorderStroke(1.dp, MaterialTheme.colorScheme.outlineVariant.copy(alpha = 0.5f))) {
        Column(Modifier.fillMaxWidth()) {
            Row(Modifier.fillMaxWidth().clickable(role = Role.Button, onClickLabel = if (expanded) "收起详情" else "查看详情") { expanded = !expanded }
                .semantics { stateDescription = if (expanded) "已展开" else "已收起" }.padding(16.dp),
                verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(12.dp)) {
                Column(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(7.dp)) {
                    Row(horizontalArrangement = Arrangement.spacedBy(9.dp), verticalAlignment = Alignment.CenterVertically) {
                        Text(item.name, Modifier.weight(1f, fill = false), style = MaterialTheme.typography.bodyLarge,
                            maxLines = 2, overflow = androidx.compose.ui.text.style.TextOverflow.Ellipsis)
                        Text(if (item.kind == "author") "作者" else "标签", style = MaterialTheme.typography.labelSmall, color = MaterialTheme.colorScheme.onSurfaceVariant)
                    }
                    Text("在浏览中的份额" + if (rising) "增加" else "减少", style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.onSurfaceVariant)
                }
                Text(if (expanded) "收起" else "详情", style = MaterialTheme.typography.labelSmall, color = MaterialTheme.colorScheme.onSurfaceVariant)
            }
            if (expanded) {
                Column(Modifier.padding(start = 16.dp, end = 16.dp, bottom = 16.dp), verticalArrangement = Arrangement.spacedBy(13.dp)) {
                    HorizontalDivider(color = MaterialTheme.colorScheme.outlineVariant)
                    Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.spacedBy(20.dp)) {
                        ReviewInterestValue("上期份额", item.previousShare, item.previousViews, Modifier.weight(1f))
                        ReviewInterestValue("本期份额", item.currentShare, item.currentViews, Modifier.weight(1f))
                    }
                    Text(String.format(Locale.CHINA, "份额%s %.1f 个百分点", if (rising) "上升" else "下降", kotlin.math.abs(item.changePoints)),
                        style = MaterialTheme.typography.labelSmall, color = MaterialTheme.colorScheme.onSurfaceVariant)
                }
            }
        }
    }
}

@Composable
private fun ReviewInterestValue(label: String, share: Double, views: Long, modifier: Modifier) {
    Column(modifier, verticalArrangement = Arrangement.spacedBy(5.dp)) {
        Text(label, style = MaterialTheme.typography.labelSmall, color = MaterialTheme.colorScheme.onSurfaceVariant)
        Text(String.format(Locale.CHINA, "%.1f%%", share), style = MaterialTheme.typography.titleLarge)
        Text("$views 次浏览", style = MaterialTheme.typography.labelSmall, color = MaterialTheme.colorScheme.onSurfaceVariant)
    }
}

@Composable
private fun ExplorationSplitBar(split: ExplorationSplit) {
    val firstColor = MaterialTheme.colorScheme.primary
    val repeatColor = QimengBrandColors.ActivityAnimated
    Column(verticalArrangement = Arrangement.spacedBy(6.dp)) {
        Row(
            modifier = Modifier
                .fillMaxWidth()
                .height(8.dp)
                .clip(CircleShape)
                .background(MaterialTheme.colorScheme.surfaceVariant),
        ) {
            if (split.firstPercent > 0) {
                Box(
                    modifier = Modifier
                        .weight(split.firstPercent.toFloat())
                        .fillMaxHeight()
                        .background(firstColor),
                )
            }
            if (split.repeatPercent > 0) {
                Box(
                    modifier = Modifier
                        .weight(split.repeatPercent.toFloat())
                        .fillMaxHeight()
                        .background(repeatColor),
                )
            }
        }
        Row(
            modifier = Modifier.fillMaxWidth(),
            horizontalArrangement = Arrangement.SpaceBetween,
            verticalAlignment = Alignment.CenterVertically,
        ) {
            Row(
                horizontalArrangement = Arrangement.spacedBy(5.dp),
                verticalAlignment = Alignment.CenterVertically,
            ) {
                Box(Modifier.size(7.dp).clip(CircleShape).background(firstColor))
                Text(
                    text = "首次探索 ${split.firstPercent}%",
                    style = MaterialTheme.typography.labelSmall.copy(fontWeight = FontWeight.Medium),
                    color = MaterialTheme.colorScheme.onSurfaceVariant,
                )
            }
            Row(
                horizontalArrangement = Arrangement.spacedBy(5.dp),
                verticalAlignment = Alignment.CenterVertically,
            ) {
                Text(
                    text = "回访重温 ${split.repeatPercent}%",
                    style = MaterialTheme.typography.labelSmall.copy(fontWeight = FontWeight.Medium),
                    color = MaterialTheme.colorScheme.onSurfaceVariant,
                )
                Box(Modifier.size(7.dp).clip(CircleShape).background(repeatColor))
            }
        }
    }
}

@Composable
private fun ReviewActivity(review: BrowsingReviewValues) {
    ReviewSection {
        var selectedHour by remember(review.range, review.fromDay, review.toDay) { mutableStateOf<Int?>(null) }
        val peakHour = peakActiveHour(review.hours)
        val highlightedHour = selectedHour ?: peakHour?.hour
        val displayedHour = highlightedHour?.let { target -> review.hours.firstOrNull { it.hour == target } }
        val peak = (review.hours.maxOfOrNull { it.seconds } ?: 0L).coerceAtLeast(1L)
        val gridColor = MaterialTheme.colorScheme.outlineVariant.copy(alpha = 0.45f)
        val colors = listOf(QimengBrandColors.ActivityBlue, QimengBrandColors.ActivityVideo, QimengBrandColors.ActivityAnimated)
        Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.SpaceBetween, verticalAlignment = Alignment.CenterVertically) {
            Text(when (review.range) { "all" -> "全部"; "day" -> "近30天"; "90d" -> "近90天"; else -> "近7天" }, fontSize = 24.sp)
            ReviewDurationText(review.seconds, large = true)
        }
        Column(Modifier.padding(top = 16.dp)) {
            Row(Modifier.fillMaxWidth().height(28.dp), horizontalArrangement = Arrangement.spacedBy(2.dp)) {
                review.hours.forEach { hour ->
                    Text(if (hour.hour in listOf(0, 6, 12, 18)) String.format(Locale.CHINA, "%02d", hour.hour) else "", Modifier.weight(1f),
                        textAlign = androidx.compose.ui.text.style.TextAlign.Center,
                        color = MaterialTheme.colorScheme.onSurfaceVariant, fontSize = 9.sp, maxLines = 1)
                }
            }
            Row(Modifier.fillMaxWidth().height(136.dp).drawBehind {
                for (line in 0..2) { val y = size.height * line / 2f; drawLine(gridColor, Offset(0f, y), Offset(size.width, y), strokeWidth = 1.dp.toPx()) }
                for (line in 0..3) { val x = size.width * line / 4f; drawLine(gridColor, Offset(x, 0f), Offset(x, size.height), strokeWidth = 1.dp.toPx()) }
            }, horizontalArrangement = Arrangement.spacedBy(2.dp)) {
                review.hours.forEach { hour ->
                    val isHighlighted = hour.hour == highlightedHour
                    val isPeak = hour.hour == peakHour?.hour
                    Box(Modifier.weight(1f).fillMaxHeight()
                        .background(
                            if (isHighlighted) {
                                colors[0].copy(alpha = if (selectedHour != null) 0.14f else 0.09f)
                            } else {
                                androidx.compose.ui.graphics.Color.Transparent
                            },
                        )
                        .clickable(role = Role.Button) { selectedHour = hour.hour }
                        .semantics {
                            contentDescription = "${hour.hour}时，${hour.seconds}秒，${hour.views}次浏览" +
                                if (isPeak) "，最活跃时段" else ""
                            selected = isHighlighted
                        }, contentAlignment = Alignment.BottomCenter) {
                        Column(Modifier.fillMaxWidth().height((hour.seconds.toFloat() / peak * 136).dp).clip(RoundedCornerShape(topStart = 2.dp, topEnd = 2.dp))) {
                            listOf(hour.imageSeconds, hour.videoSeconds, hour.animatedSeconds).forEachIndexed { index, seconds ->
                                Box(Modifier.fillMaxWidth().height((seconds.toFloat() / peak * 136).dp).background(colors[index]))
                            }
                        }
                    }
                }
            }
        }
        Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.spacedBy(12.dp)) {
            listOf("图片" to review.imageSeconds, "视频" to review.videoSeconds, "动图" to review.animatedSeconds).forEachIndexed { index, (name, seconds) ->
                Column(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(4.dp)) {
                    Row(horizontalArrangement = Arrangement.spacedBy(5.dp), verticalAlignment = Alignment.CenterVertically) {
                        Box(Modifier.size(7.dp).clip(RoundedCornerShape(4.dp)).background(colors[index]))
                        Text(name, fontSize = 16.sp, color = colors[index])
                    }
                    Text(formatDurationDetail(seconds), Modifier.padding(start = 12.dp), style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.onSurfaceVariant)
                }
            }
        }
        val hourSummaryText = when {
            selectedHour != null && displayedHour != null -> String.format(
                Locale.CHINA,
                "%02d:00–%02d:00 · %s · %d 次浏览",
                displayedHour.hour,
                displayedHour.hour + 1,
                formatDurationDetail(displayedHour.seconds),
                displayedHour.views,
            )
            displayedHour != null -> String.format(
                Locale.CHINA,
                "%02d:00–%02d:00 最活跃 · %s · %d 次浏览",
                displayedHour.hour,
                displayedHour.hour + 1,
                formatDurationDetail(displayedHour.seconds),
                displayedHour.views,
            )
            else -> "暂无活跃时段数据"
        }
        Text(
            text = hourSummaryText,
            style = MaterialTheme.typography.labelSmall,
            color = MaterialTheme.colorScheme.onSurfaceVariant,
        )
        Text("按服务端本地时间 · 统计详情停留，视频不等同播放时长", style = MaterialTheme.typography.labelSmall, color = MaterialTheme.colorScheme.onSurfaceVariant)
    }
}

@Composable
private fun ReviewDurationText(seconds: Long, large: Boolean) {
    val hours = seconds / 3600
    val minutes = seconds % 3600 / 60
    Row(verticalAlignment = Alignment.Bottom) {
        if (hours > 0) { Text(hours.toString(), fontSize = if (large) 32.sp else 12.sp); Text("小时", Modifier.padding(bottom = 4.dp), fontSize = 10.sp, color = MaterialTheme.colorScheme.onSurfaceVariant) }
        Text((if (seconds >= 60) minutes else seconds).toString(), fontSize = if (large) 32.sp else 12.sp)
        Text(if (seconds >= 60) "分钟" else "秒", Modifier.padding(bottom = 4.dp), fontSize = 10.sp, color = MaterialTheme.colorScheme.onSurfaceVariant)
    }
}

@Composable
private fun ReviewMetric(title: String, value: Long, unit: String, modifier: Modifier) {
    Column(modifier.padding(vertical = 8.dp), verticalArrangement = Arrangement.spacedBy(4.dp)) {
        Text("${formatCountCompact(value)} $unit", style = MaterialTheme.typography.titleLarge, color = MaterialTheme.colorScheme.primary)
        Text(title, style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.onSurfaceVariant)
    }
}

@Composable
private fun ReviewSection(content: @Composable androidx.compose.foundation.layout.ColumnScope.() -> Unit) {
    val shape = RoundedCornerShape(20.dp)
    Surface(color = MaterialTheme.colorScheme.surface, shape = shape,
        modifier = Modifier.fillMaxWidth().softDaylightShadow(shape)) {
        Column(Modifier.padding(16.dp), verticalArrangement = Arrangement.spacedBy(12.dp), content = content)
    }
}
