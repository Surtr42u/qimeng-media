package media.qimeng.app.core.ui.component

import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.Button
import androidx.compose.material3.ButtonDefaults
import androidx.compose.material3.ExperimentalMaterial3Api
import androidx.compose.material3.HorizontalDivider
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.ModalBottomSheet
import androidx.compose.material3.Surface
import androidx.compose.material3.Text
import androidx.compose.material3.rememberModalBottomSheetState
import androidx.compose.runtime.Composable
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.LocalConfiguration
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import media.qimeng.app.core.model.AlbumPanelDraft
import media.qimeng.app.core.model.PendingTagDelete
import media.qimeng.app.core.model.TagDeleteChildPolicy
import media.qimeng.app.core.model.TagScope
import media.qimeng.app.core.model.TagSummary
import media.qimeng.app.core.model.activeFilterCount
import media.qimeng.app.core.ui.R
import media.qimeng.app.core.ui.theme.QimengDimens

// ---------- 面板紧凑排版常量（同包 QimengFilterSheetSections / Tags 共享，避免散落裸写） ----------

/** 面板顶栏标题字号 16sp Bold */
internal val FILTER_SHEET_TITLE_FONT_SIZE = 16.sp

/** 分区标题字号 12sp Bold */
internal val FILTER_SHEET_SECTION_FONT_SIZE = 12.sp

/** 底部「重置/应用筛选」按钮字号 14sp Bold */
internal val FILTER_SHEET_BUTTON_FONT_SIZE = 14.sp

/** 面板胶囊（单选选项/标签流）字号 12sp */
internal val FILTER_PILL_FONT_SIZE = 12.sp

/** 面板胶囊紧凑高度 28dp（统一 FilterPill 与 TagChip，提升一屏信息密度） */
internal val FILTER_PILL_HEIGHT = 28.dp

/** 分区胶囊流横向节距 6dp（与值区块药丸流同口径） */
internal val FILTER_PILL_COL_SPACING = QimengDimens.SpaceS

/** 分区胶囊流纵向节距 4dp */
internal val FILTER_PILL_ROW_SPACING = 4.dp

/** 面板胶囊水平内边距 9dp（360dp 窄屏下 5 档数值行不掉行，412dp 屏下 7 档时间行单行容纳） */
internal val FILTER_PILL_HORIZONTAL_PADDING = 9.dp

/** 行内分段切换（顺位 / 标签模式）高度 24dp */
internal val FILTER_INLINE_SEGMENT_HEIGHT = 24.dp

/** 行内分段切换字号 11sp */
internal val FILTER_INLINE_SEGMENT_FONT_SIZE = 11.sp

/**
 * 万能筛选面板（全项目唯一实现于 :core:ui）：
 * - 紧凑一屏化布局：「顺位（降序/升序）」并入排序方式标题行右侧，「标签模式（含任一/含全部）」并入标签标题行右侧，
 *   「+ 添加」收进标签工具栏右侧，全部胶囊统一 28dp 高 × 9dp 内边距 × 6dp 间距；
 * - 编辑态语义：打开=调用方已拷贝当前已应用值为 [draft]；点选只回调 [onDraftChange]；
 *   「应用筛选」=[onApply]；「重置」=[onReset]；下滑/点外部关闭=[onDismiss]（丢弃草稿）。
 * - 组件无状态、无业务规则，过滤/映射语义均在调用方与 core/model。
 */
@OptIn(ExperimentalMaterial3Api::class)
@Composable
fun QimengFilterSheet(
    draft: AlbumPanelDraft,
    tags: List<TagSummary>,
    message: String?,
    onDraftChange: (AlbumPanelDraft) -> Unit,
    onReset: () -> Unit,
    onApply: () -> Unit,
    onAddTag: (String) -> Unit,
    onDeleteTag: (String) -> Unit,
    onDismiss: () -> Unit,
    modifier: Modifier = Modifier,
    tagScope: TagScope = TagScope.VIDEO,
    tagScopeLocked: Boolean = false,
    showHiddenTags: Boolean = false,
    pendingTagDelete: PendingTagDelete? = null,
    onSelectTagScope: (TagScope) -> Unit = {},
    onToggleShowHiddenTags: () -> Unit = {},
    onHidePendingTag: () -> Unit = {},
    onDeletePendingTagWithPolicy: (TagDeleteChildPolicy) -> Unit = {},
    onDismissPendingTagDelete: () -> Unit = {},
) {
    val sheetState = rememberModalBottomSheetState(skipPartiallyExpanded = true)
    val activeCount = draft.activeFilterCount()
    ModalBottomSheet(
        onDismissRequest = onDismiss,
        sheetState = sheetState,
        containerColor = MaterialTheme.colorScheme.surface,
        dragHandle = null,
    ) {
        Column(modifier = modifier.fillMaxWidth().padding(top = QimengDimens.SpaceL)) {
            SheetHeader(activeCount = activeCount)
            Column(
                modifier = Modifier
                    .weight(1f, fill = false)
                    .heightIn(max = LocalConfiguration.current.screenHeightDp.dp * QimengDimens.FilterSheetHeightFraction)
                    .verticalScroll(rememberScrollState())
                    .padding(horizontal = QimengDimens.FilterSheetPaddingHorizontal),
            ) {
                SortOrderSection(
                    sort = draft.sort,
                    order = draft.order,
                    onSortChange = { onDraftChange(draft.copy(sort = it)) },
                    onOrderChange = { onDraftChange(draft.copy(order = it)) },
                )
                FilterSection(
                    label = stringResource(R.string.ui_filter_view_section),
                    options = viewRangeOptions(),
                    selected = draft.viewRange,
                    onSelect = { onDraftChange(draft.copy(viewRange = it)) },
                )
                FilterSection(
                    label = stringResource(R.string.ui_filter_play_section),
                    options = playRangeOptions(),
                    selected = draft.playRange,
                    onSelect = { onDraftChange(draft.copy(playRange = it)) },
                )
                FilterSection(
                    label = stringResource(R.string.ui_filter_size_section),
                    options = sizeRangeOptions(),
                    selected = draft.sizeRange,
                    onSelect = { onDraftChange(draft.copy(sizeRange = it)) },
                )
                DateRangeSection(draft = draft, onDraftChange = onDraftChange)
                TagsSection(
                    tags = tags,
                    selectedIds = draft.tagIds,
                    tagMode = draft.tagMode,
                    tagScope = tagScope,
                    tagScopeLocked = tagScopeLocked,
                    showHiddenTags = showHiddenTags,
                    pendingTagDelete = pendingTagDelete,
                    onTagModeChange = { onDraftChange(draft.copy(tagMode = it)) },
                    onSelectTagScope = onSelectTagScope,
                    onToggleShowHiddenTags = onToggleShowHiddenTags,
                    onToggleTag = { id ->
                        val next = if (id in draft.tagIds) draft.tagIds - id else draft.tagIds + id
                        onDraftChange(draft.copy(tagIds = next))
                    },
                    onDeleteTag = onDeleteTag,
                    onAddTag = onAddTag,
                    onHidePendingTag = onHidePendingTag,
                    onDeletePendingTagWithPolicy = onDeletePendingTagWithPolicy,
                    onDismissPendingTagDelete = onDismissPendingTagDelete,
                )
                Spacer(modifier = Modifier.height(QimengDimens.SpaceM))
            }
            PanelFeedbackLine(text = message)
            HorizontalDivider(color = MaterialTheme.colorScheme.outlineVariant.copy(alpha = 0.5f))
            FilterFooter(onReset = onReset, onApply = onApply)
        }
    }
}

// ---------- 分区骨架 ----------

@Composable
private fun PanelFeedbackLine(text: String?) {
    text?.let { feedbackText ->
        Text(
            text = feedbackText,
            style = MaterialTheme.typography.bodySmall,
            color = MaterialTheme.colorScheme.error,
            textAlign = TextAlign.Center,
            modifier = Modifier
                .fillMaxWidth()
                .padding(horizontal = QimengDimens.FilterSheetPaddingHorizontal)
                .padding(top = QimengDimens.SpaceXS, bottom = QimengDimens.SpaceXS),
        )
    }
}

/** 面板紧凑顶栏：左「筛选」标题，右可选当前已偏离默认维度的轻计数徽标 */
@Composable
private fun SheetHeader(activeCount: Int) {
    Row(
        modifier = Modifier
            .fillMaxWidth()
            .padding(
                start = QimengDimens.FilterSheetPaddingHorizontal,
                end = QimengDimens.FilterSheetPaddingHorizontal,
                bottom = QimengDimens.FilterTitleBottomPadding,
            ),
        horizontalArrangement = Arrangement.SpaceBetween,
        verticalAlignment = Alignment.CenterVertically,
    ) {
        Text(
            text = stringResource(R.string.ui_filter_title),
            style = MaterialTheme.typography.titleMedium.copy(
                fontSize = FILTER_SHEET_TITLE_FONT_SIZE,
                fontWeight = FontWeight.Bold,
            ),
            color = MaterialTheme.colorScheme.onSurface,
        )
        if (activeCount > 0) {
            Surface(
                shape = RoundedCornerShape(QimengDimens.PillCornerRadius),
                color = MaterialTheme.colorScheme.secondaryContainer,
            ) {
                Text(
                    text = stringResource(R.string.ui_filter_active_count, activeCount),
                    fontSize = 11.sp,
                    fontWeight = FontWeight.Medium,
                    color = MaterialTheme.colorScheme.onSurfaceVariant,
                    modifier = Modifier.padding(horizontal = 8.dp, vertical = 2.dp),
                )
            }
        }
    }
}

/** 分区标题（纯文字行，复用紧凑节律） */
@Composable
internal fun SectionLabel(text: String, isFirst: Boolean = false) {
    Text(
        text = text,
        style = MaterialTheme.typography.labelMedium.copy(
            fontSize = FILTER_SHEET_SECTION_FONT_SIZE,
            fontWeight = FontWeight.Bold,
        ),
        color = MaterialTheme.colorScheme.onSurfaceVariant,
        modifier = Modifier
            .fillMaxWidth()
            .padding(
                top = if (isFirst) QimengDimens.SpaceXS else QimengDimens.FilterSectionTopSpacing,
                bottom = QimengDimens.SpaceXS,
            ),
    )
}

/** 带右侧行内控件（如降序/升序、含任一/含全部）的分区标题行 */
@Composable
internal fun SectionHeaderRow(
    label: String,
    isFirst: Boolean = false,
    trailing: @Composable () -> Unit,
) {
    Row(
        modifier = Modifier
            .fillMaxWidth()
            .padding(
                top = if (isFirst) QimengDimens.SpaceXS else QimengDimens.FilterSectionTopSpacing,
                bottom = QimengDimens.SpaceXS,
            ),
        horizontalArrangement = Arrangement.SpaceBetween,
        verticalAlignment = Alignment.CenterVertically,
    ) {
        Text(
            text = label,
            style = MaterialTheme.typography.labelMedium.copy(
                fontSize = FILTER_SHEET_SECTION_FONT_SIZE,
                fontWeight = FontWeight.Bold,
            ),
            color = MaterialTheme.colorScheme.onSurfaceVariant,
        )
        trailing()
    }
}

// ---------- 底部按钮栏 ----------

@Composable
private fun FilterFooter(onReset: () -> Unit, onApply: () -> Unit) {
    Row(
        modifier = Modifier
            .fillMaxWidth()
            .padding(
                start = QimengDimens.FilterSheetPaddingHorizontal,
                end = QimengDimens.FilterSheetPaddingHorizontal,
                top = QimengDimens.SpaceM,
                bottom = QimengDimens.FilterFooterBottomPadding,
            ),
    ) {
        SheetButton(
            text = stringResource(R.string.ui_filter_reset),
            filled = false,
            onClick = onReset,
            modifier = Modifier.weight(1f),
        )
        Spacer(modifier = Modifier.width(QimengDimens.SpaceM))
        SheetButton(
            text = stringResource(R.string.ui_filter_apply),
            filled = true,
            onClick = onApply,
            modifier = Modifier.weight(1f),
        )
    }
}

@Composable
private fun SheetButton(text: String, filled: Boolean, onClick: () -> Unit, modifier: Modifier = Modifier) {
    Button(
        onClick = onClick,
        modifier = modifier.height(QimengDimens.FilterButtonHeight),
        shape = RoundedCornerShape(QimengDimens.PillCornerRadius),
        colors = if (filled) {
            ButtonDefaults.buttonColors()
        } else {
            ButtonDefaults.buttonColors(
                containerColor = MaterialTheme.colorScheme.surfaceVariant,
                contentColor = MaterialTheme.colorScheme.onSurfaceVariant,
            )
        },
        elevation = ButtonDefaults.buttonElevation(defaultElevation = 0.dp),
    ) {
        Text(
            text = text,
            style = MaterialTheme.typography.labelLarge.copy(
                fontSize = FILTER_SHEET_BUTTON_FONT_SIZE,
                fontWeight = FontWeight.Bold,
            ),
            textAlign = TextAlign.Center,
            modifier = Modifier.fillMaxWidth(),
        )
    }
}
