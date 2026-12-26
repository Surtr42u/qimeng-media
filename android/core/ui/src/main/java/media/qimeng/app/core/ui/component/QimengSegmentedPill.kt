package media.qimeng.app.core.ui.component

import androidx.compose.animation.core.Spring
import androidx.compose.animation.core.animateDpAsState
import androidx.compose.animation.core.spring
import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.BoxWithConstraints
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxHeight
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.offset
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.selection.selectable
import androidx.compose.foundation.selection.selectableGroup
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.alpha
import androidx.compose.ui.draw.clip
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.text.PlatformTextStyle
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.LineHeightStyle
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.Dp
import androidx.compose.ui.unit.TextUnit
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import media.qimeng.app.core.ui.theme.QimengDimens

private val SEG_PILL_TRACK_HEIGHT = 28.dp
private val SEG_PILL_TRACK_PADDING = 2.dp
private val SEG_PILL_BORDER_WIDTH = 1.dp
private val SEG_PILL_FONT_SIZE = 11.5.sp
private const val SEG_PILL_LINE_HEIGHT_FACTOR = 1.15f
private const val SEG_PILL_LOCKED_ALPHA = 0.62f
private const val SEG_PILL_BORDER_ALPHA = 0.7f

/**
 * 轻量滑动胶囊分段切换器（对齐 Web `SegmentedControl` 手感与 Obsidian Clean 视觉语言）：
 * - 发丝轨道边框 + 柔和底槽；
 * - 弹簧驱动的单一滑动指示块（`BoxWithConstraints` + `animateDpAsState`）；
 * - 支持锁定态（如筛选面板已指定媒体类型时锁定标签作用域）与 `Role.Tab` / `selected` 读屏语义。
 *
 * 与 [QimengSegmentedControl]（统计页全宽静态时段条）分工：本组件专供紧凑双域/多档
 * 滑动胶囊切换，零新依赖。
 */
@Composable
fun QimengSegmentedPill(
    options: List<String>,
    selectedIndex: Int,
    onSelect: (Int) -> Unit,
    modifier: Modifier = Modifier,
    enabled: Boolean = true,
    trackHeight: Dp = SEG_PILL_TRACK_HEIGHT,
    fontSize: TextUnit = SEG_PILL_FONT_SIZE,
) {
    if (options.isEmpty()) return
    val safeSelected = selectedIndex.coerceIn(0, options.lastIndex)

    Box(
        modifier = modifier
            .alpha(if (enabled) 1f else SEG_PILL_LOCKED_ALPHA)
            .height(trackHeight)
            .clip(CircleShape)
            .background(MaterialTheme.colorScheme.surfaceVariant)
            .border(
                width = SEG_PILL_BORDER_WIDTH,
                color = MaterialTheme.colorScheme.outlineVariant.copy(alpha = SEG_PILL_BORDER_ALPHA),
                shape = CircleShape,
            )
            .padding(SEG_PILL_TRACK_PADDING),
    ) {
        BoxWithConstraints(modifier = Modifier.fillMaxSize()) {
            val segmentWidth = maxWidth / options.size
            // 显式覆写紧凑 TextStyle：ModalBottomSheet 内 LocalTextStyle 默认继承 bodyLarge
            // （lineHeight=24.sp、letterSpacing=0.5.sp），直接传入 fontSize 仍保留 24.sp 行高与
            // 尾随字距，在 24dp/28dp 轨道（内高 20dp/24dp）下会导致 CJK 文案垂直偏移/底部裁切及
            // 水平微偏左；关闭 includeFontPadding 并居中裁剪上下行距可保证各字号缩放下居中。
            val resolvedLineHeight = if (fontSize.isSp) {
                (fontSize.value * SEG_PILL_LINE_HEIGHT_FACTOR).sp
            } else {
                fontSize
            }
            val baseTextStyle = MaterialTheme.typography.labelMedium.copy(
                fontSize = fontSize,
                lineHeight = resolvedLineHeight,
                letterSpacing = 0.sp,
                textAlign = TextAlign.Center,
                platformStyle = PlatformTextStyle(includeFontPadding = false),
                lineHeightStyle = LineHeightStyle(
                    alignment = LineHeightStyle.Alignment.Center,
                    trim = LineHeightStyle.Trim.Both,
                ),
            )
            val indicatorOffset by animateDpAsState(
                targetValue = segmentWidth * safeSelected,
                animationSpec = spring(
                    dampingRatio = Spring.DampingRatioNoBouncy,
                    stiffness = Spring.StiffnessMediumLow,
                ),
                label = "segmentedPillOffset",
            )
            Box(
                modifier = Modifier
                    .offset(x = indicatorOffset)
                    .width(segmentWidth)
                    .fillMaxHeight()
                    .clip(CircleShape)
                    .background(MaterialTheme.colorScheme.primary),
            )
            Row(
                modifier = Modifier
                    .fillMaxSize()
                    .selectableGroup(),
            ) {
                options.forEachIndexed { index, label ->
                    val selected = index == safeSelected
                    Box(
                        modifier = Modifier
                            .weight(1f)
                            .fillMaxHeight()
                            .clip(CircleShape)
                            .background(Color.Transparent)
                            .selectable(
                                selected = selected,
                                enabled = enabled,
                                role = Role.Tab,
                                onClick = { if (!selected) onSelect(index) },
                            ),
                        contentAlignment = Alignment.Center,
                    ) {
                        Text(
                            text = label,
                            style = baseTextStyle.copy(
                                fontWeight = if (selected) FontWeight.SemiBold else FontWeight.Normal,
                            ),
                            color = if (selected) {
                                MaterialTheme.colorScheme.onPrimary
                            } else {
                                MaterialTheme.colorScheme.onSurfaceVariant
                            },
                            maxLines = 1,
                            softWrap = false,
                            overflow = TextOverflow.Ellipsis,
                            modifier = Modifier
                                .fillMaxWidth()
                                .padding(horizontal = QimengDimens.SpaceXS),
                        )
                    }
                }
            }
        }
    }
}
