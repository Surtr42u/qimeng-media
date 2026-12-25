package media.qimeng.app.feature.settings

import androidx.compose.foundation.BorderStroke
import androidx.compose.foundation.border
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.selection.selectable
import androidx.compose.foundation.selection.selectableGroup
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.ExperimentalMaterial3Api
import androidx.compose.material3.LinearProgressIndicator
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.ModalBottomSheet
import androidx.compose.material3.RadioButton
import androidx.compose.material3.Surface
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.material3.rememberModalBottomSheetState
import androidx.compose.runtime.Composable
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import media.qimeng.app.core.model.RecommendMode
import media.qimeng.app.core.ui.theme.QimengDimens
import media.qimeng.app.core.ui.theme.isQimengDarkTheme
import media.qimeng.app.core.ui.theme.softDaylightShadow

internal const val COUNT_CARD_IMAGE = "图片"
internal const val COUNT_CARD_VIDEO = "视频"
private const val COUNT_UNKNOWN = "—"
private const val WRITE_ERROR_DISMISS = "知道了"

private val PrefsSheetPadding = PaddingValues(start = 20.dp, top = 18.dp, end = 20.dp, bottom = 28.dp)
private val PrefsSheetCornerRadius = 24.dp
private val PrefsTitleBottomSpacing = 10.dp
private val ModeDescTopSpacing = 4.dp

private const val PREFS_SHEET_SUBTITLE = "选择动态推荐模式，算法会自动随观看习惯演化，无需手动调权重"
private const val PREFS_GROUP_LABEL = "推荐模式"
private const val PREFS_LOAD_FAILED = "推荐模式加载失败"
private const val PREFS_RETRY = "重试"
private const val PREFS_LOADING = "加载中…"

private fun modeDescription(mode: RecommendMode): String = when (mode) {
    RecommendMode.SMART -> "近期与长期兴趣动态均衡，经典回温与适度未看探索并重，自动防连刷"
    RecommendMode.FOCUSED -> "强化近期高回看与长停留对应的标签子集、角色、作者与作品亲和度"
    RecommendMode.EXPLORE -> "降低已常看权重，优先挖掘未看冷门、久别老内容与最新入库"
}

@Composable
internal fun CountCard(title: String, count: Int?, modifier: Modifier = Modifier) {
    Surface(
        color = MaterialTheme.colorScheme.surfaceContainerLow,
        shape = RoundedCornerShape(16.dp),
        shadowElevation = if (isQimengDarkTheme()) 1.dp else 0.dp,
        modifier = modifier.heightIn(min = CountCardMinHeight).softDaylightShadow(),
    ) {
        Column(
            modifier = Modifier
                .fillMaxWidth()
                .padding(horizontal = 16.dp, vertical = 12.dp),
            verticalArrangement = Arrangement.Center,
        ) {
            Text(
                text = title,
                style = MaterialTheme.typography.labelMedium.copy(fontSize = 13.sp),
                color = MaterialTheme.colorScheme.onSurfaceVariant,
            )
            Spacer(modifier = Modifier.height(2.dp))
            Text(
                text = count?.toString() ?: COUNT_UNKNOWN,
                style = MaterialTheme.typography.headlineMedium.copy(
                    fontSize = 24.sp,
                    fontWeight = FontWeight.Bold,
                ),
                color = MaterialTheme.colorScheme.onSurface,
            )
        }
    }
}

@Composable
internal fun WriteErrorBanner(message: String, onDismiss: () -> Unit, modifier: Modifier = Modifier) {
    Surface(
        color = MaterialTheme.colorScheme.errorContainer,
        shape = RoundedCornerShape(QimengDimens.CardCornerRadius),
        modifier = modifier.fillMaxWidth(),
    ) {
        Row(
            modifier = Modifier.padding(horizontal = 16.dp, vertical = 8.dp),
            verticalAlignment = Alignment.CenterVertically,
        ) {
            Text(
                text = message,
                style = MaterialTheme.typography.bodyMedium,
                color = MaterialTheme.colorScheme.onErrorContainer,
                modifier = Modifier.weight(1f),
            )
            TextButton(onClick = onDismiss) { Text(text = WRITE_ERROR_DISMISS) }
        }
    }
}

/**
 * 推荐偏好 v2 弹层（ADR-0060）：3 张清晰语义模式卡片（无小数权重/无滑块），与 Web 端保持一致。
 */
@OptIn(ExperimentalMaterial3Api::class)
@Composable
internal fun PrefsBottomSheet(
    appliedMode: RecommendMode?,
    applying: Boolean,
    loading: Boolean,
    loadFailed: Boolean,
    writeError: String?,
    onRetryLoad: () -> Unit,
    onApply: (RecommendMode) -> Unit,
    onDismiss: () -> Unit,
) {
    val sheetState = rememberModalBottomSheetState(skipPartiallyExpanded = true)
    ModalBottomSheet(
        onDismissRequest = onDismiss,
        sheetState = sheetState,
        containerColor = MaterialTheme.colorScheme.surface,
        shape = RoundedCornerShape(topStart = PrefsSheetCornerRadius, topEnd = PrefsSheetCornerRadius),
    ) {
        Column(
            modifier = Modifier
                .fillMaxWidth()
                .verticalScroll(rememberScrollState())
                .padding(PrefsSheetPadding),
        ) {
            Text(
                text = ROW_PREFS,
                style = MaterialTheme.typography.titleMedium.copy(fontSize = 18.sp, fontWeight = FontWeight.Bold),
                color = MaterialTheme.colorScheme.onSurface,
                textAlign = TextAlign.Center,
                modifier = Modifier
                    .fillMaxWidth()
                    .padding(bottom = PrefsTitleBottomSpacing),
            )
            Text(
                text = PREFS_SHEET_SUBTITLE,
                style = MaterialTheme.typography.bodySmall.copy(fontSize = 13.sp),
                color = MaterialTheme.colorScheme.onSurfaceVariant,
                modifier = Modifier.padding(bottom = QimengDimens.SpaceM),
            )
            Text(
                text = PREFS_GROUP_LABEL,
                style = MaterialTheme.typography.labelSmall.copy(fontSize = 12.sp),
                color = MaterialTheme.colorScheme.onSurfaceVariant,
                modifier = Modifier.padding(top = QimengDimens.SpaceS, bottom = QimengDimens.SpaceS),
            )
            if (loadFailed) {
                Row(
                    verticalAlignment = Alignment.CenterVertically,
                    modifier = Modifier.padding(bottom = QimengDimens.SpaceS),
                ) {
                    Text(
                        text = PREFS_LOAD_FAILED,
                        style = MaterialTheme.typography.labelSmall.copy(fontSize = 12.sp),
                        color = MaterialTheme.colorScheme.onSurfaceVariant,
                        modifier = Modifier.weight(1f),
                    )
                    TextButton(enabled = !loading, onClick = onRetryLoad) {
                        Text(text = if (loading) PREFS_LOADING else PREFS_RETRY)
                    }
                }
            }
            Box(Modifier.fillMaxWidth().heightIn(min = PrefsStatusMinHeight)) {
                Text(
                    text = when {
                        applying -> "正在保存推荐模式…"
                        writeError != null -> writeError
                        else -> "点选模式卡片后自动保存并生效"
                    },
                    style = MaterialTheme.typography.bodySmall,
                    color = if (!applying && writeError != null) MaterialTheme.colorScheme.error
                    else MaterialTheme.colorScheme.onSurfaceVariant,
                    modifier = Modifier
                        .align(Alignment.CenterStart)
                        .padding(bottom = QimengDimens.SpaceM),
                )
                if (applying) {
                    LinearProgressIndicator(modifier = Modifier.fillMaxWidth().align(Alignment.BottomCenter))
                }
            }
            Column(
                modifier = Modifier.selectableGroup(),
                verticalArrangement = Arrangement.spacedBy(QimengDimens.SpaceM),
            ) {
                RecommendMode.entries.forEach { mode ->
                    ModeCard(
                        mode = mode,
                        selected = mode == appliedMode,
                        enabled = !applying,
                        onSelect = onApply,
                    )
                }
            }
        }
    }
}

@Composable
private fun ModeCard(
    mode: RecommendMode,
    selected: Boolean,
    enabled: Boolean,
    onSelect: (RecommendMode) -> Unit,
) {
    val cardShape = RoundedCornerShape(PrefsSheetCornerRadius)
    Surface(
        color = if (selected) MaterialTheme.colorScheme.primaryContainer.copy(alpha = 0.45f)
        else MaterialTheme.colorScheme.surfaceContainerLow,
        shape = cardShape,
        modifier = Modifier
            .fillMaxWidth()
            .border(
                border = BorderStroke(
                    width = if (selected) 1.5.dp else QimengDimens.DividerThickness,
                    color = if (selected) MaterialTheme.colorScheme.primary else MaterialTheme.colorScheme.outlineVariant,
                ),
                shape = cardShape,
            )
            .selectable(selected = selected, enabled = enabled, role = Role.RadioButton) { onSelect(mode) },
    ) {
        Row(
            modifier = Modifier
                .heightIn(min = QimengDimens.ProfileRowHeight)
                .padding(horizontal = 16.dp, vertical = 14.dp),
            verticalAlignment = Alignment.CenterVertically,
        ) {
            Column(Modifier.weight(1f)) {
                Row(
                    verticalAlignment = Alignment.CenterVertically,
                    horizontalArrangement = Arrangement.spacedBy(8.dp),
                ) {
                    Text(
                        text = mode.label,
                        style = MaterialTheme.typography.titleSmall.copy(fontSize = 15.sp, fontWeight = FontWeight.SemiBold),
                        color = if (selected) MaterialTheme.colorScheme.primary else MaterialTheme.colorScheme.onSurface,
                    )
                    if (mode == RecommendMode.DEFAULT) {
                        Surface(
                            shape = RoundedCornerShape(6.dp),
                            color = MaterialTheme.colorScheme.secondaryContainer,
                        ) {
                            Text(
                                text = "默认",
                                fontSize = 10.sp,
                                color = MaterialTheme.colorScheme.onSecondaryContainer,
                                modifier = Modifier.padding(horizontal = 6.dp, vertical = 1.dp),
                            )
                        }
                    }
                }
                Text(
                    text = modeDescription(mode),
                    style = MaterialTheme.typography.bodySmall.copy(fontSize = 12.sp),
                    color = MaterialTheme.colorScheme.onSurfaceVariant,
                    modifier = Modifier.padding(top = ModeDescTopSpacing),
                )
            }
            RadioButton(selected = selected, onClick = null, enabled = enabled)
        }
    }
}

private val CountCardMinHeight = 88.dp
private val PrefsStatusMinHeight = 40.dp
