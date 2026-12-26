package media.qimeng.app.core.ui.component

import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.ExperimentalLayoutApi
import androidx.compose.foundation.layout.FlowRow
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.selection.selectable
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material3.DropdownMenu
import androidx.compose.material3.DropdownMenuItem
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Surface
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.unit.dp
import java.time.LocalDate
import media.qimeng.app.core.model.AlbumPanelDraft
import media.qimeng.app.core.model.AssetSort
import media.qimeng.app.core.model.PANEL_DEFAULT_YEAR_FROM
import media.qimeng.app.core.model.PANEL_MIN_YEAR
import media.qimeng.app.core.model.PanelCountRange
import media.qimeng.app.core.model.PanelDateRange
import media.qimeng.app.core.model.PanelSizeRange
import media.qimeng.app.core.model.SortOrder
import media.qimeng.app.core.ui.R
import media.qimeng.app.core.ui.theme.QimengDimens

private val ORDER_SEGMENTED_WIDTH = 96.dp

/**
 * 筛选面板「单选分区」区块（同包 internal 协作，对外 API 不变）。
 */
data class QimengRadioOption<T>(val value: T, val label: String)

/**
 * 排序方式 + 顺位合体区块：将「降序 | 升序」以行内紧凑滑动胶囊置入标题右侧，
 * 省去单独占行的顺位分区并强化排序语义联动。
 */
@OptIn(ExperimentalLayoutApi::class)
@Composable
internal fun SortOrderSection(
    sort: AssetSort,
    order: SortOrder,
    onSortChange: (AssetSort) -> Unit,
    onOrderChange: (SortOrder) -> Unit,
) {
    val orderLabels = listOf(
        stringResource(R.string.ui_filter_order_desc),
        stringResource(R.string.ui_filter_order_asc),
    )
    val orderValues = listOf(SortOrder.DESC, SortOrder.ASC)
    SectionHeaderRow(
        label = stringResource(R.string.ui_filter_sort_section),
        isFirst = true,
    ) {
        QimengSegmentedPill(
            options = orderLabels,
            selectedIndex = orderValues.indexOf(order).coerceAtLeast(0),
            onSelect = { index ->
                orderValues.getOrNull(index)?.let(onOrderChange)
            },
            trackHeight = FILTER_INLINE_SEGMENT_HEIGHT,
            fontSize = FILTER_INLINE_SEGMENT_FONT_SIZE,
            modifier = Modifier.width(ORDER_SEGMENTED_WIDTH),
        )
    }
    FlowRow(
        modifier = Modifier.fillMaxWidth(),
        horizontalArrangement = Arrangement.spacedBy(FILTER_PILL_COL_SPACING),
        verticalArrangement = Arrangement.spacedBy(FILTER_PILL_ROW_SPACING),
    ) {
        sortOptions().forEach { option ->
            FilterPill(
                label = option.label,
                selected = option.value == sort,
                onClick = { onSortChange(option.value) },
            )
        }
    }
}

/** 分区 = 标题 + 紧凑单选胶囊流（横向 6dp / 纵向 4dp） */
@OptIn(ExperimentalLayoutApi::class)
@Composable
internal fun <T> FilterSection(
    label: String,
    options: List<QimengRadioOption<T>>,
    selected: T,
    onSelect: (T) -> Unit,
) {
    SectionLabel(label)
    FlowRow(
        modifier = Modifier.fillMaxWidth(),
        horizontalArrangement = Arrangement.spacedBy(FILTER_PILL_COL_SPACING),
        verticalArrangement = Arrangement.spacedBy(FILTER_PILL_ROW_SPACING),
    ) {
        options.forEach { option ->
            FilterPill(
                label = option.label,
                selected = option.value == selected,
                onClick = { onSelect(option.value) },
            )
        }
    }
}

/** 面板单选胶囊：28dp 紧凑高度、9dp 水平内边距、12sp 字号，与 [TagChip] 同谱 */
@Composable
private fun FilterPill(label: String, selected: Boolean, onClick: () -> Unit) {
    Box(
        modifier = Modifier
            .clip(RoundedCornerShape(QimengDimens.PillCornerRadius))
            .background(
                if (selected) MaterialTheme.colorScheme.primary
                else MaterialTheme.colorScheme.secondaryContainer,
            )
            .selectable(selected = selected, role = Role.RadioButton, onClick = onClick)
            .height(FILTER_PILL_HEIGHT)
            .padding(horizontal = FILTER_PILL_HORIZONTAL_PADDING),
        contentAlignment = Alignment.Center,
    ) {
        Text(
            text = label,
            style = MaterialTheme.typography.labelMedium.copy(
                fontSize = FILTER_PILL_FONT_SIZE,
                fontWeight = if (selected) FontWeight.Medium else FontWeight.Normal,
            ),
            color = if (selected) {
                MaterialTheme.colorScheme.onPrimary
            } else {
                MaterialTheme.colorScheme.onSurfaceVariant
            },
        )
    }
}

// ---------- 时间范围（含按年份起止行） ----------

@OptIn(ExperimentalLayoutApi::class)
@Composable
internal fun DateRangeSection(
    draft: AlbumPanelDraft,
    onDraftChange: (AlbumPanelDraft) -> Unit,
) {
    SectionLabel(stringResource(R.string.ui_filter_date_section))
    FlowRow(
        modifier = Modifier.fillMaxWidth(),
        horizontalArrangement = Arrangement.spacedBy(FILTER_PILL_COL_SPACING),
        verticalArrangement = Arrangement.spacedBy(FILTER_PILL_ROW_SPACING),
    ) {
        dateRangeOptions().forEach { option ->
            FilterPill(
                label = option.label,
                selected = option.value == draft.dateRange,
                onClick = { onDateRangePicked(option.value, draft, onDraftChange) },
            )
        }
    }
    if (draft.dateRange == PanelDateRange.YEAR_RANGE) {
        YearRangeRow(
            yearFrom = draft.yearFrom,
            yearTo = draft.yearTo,
            onYearFrom = { onDraftChange(draft.copy(yearFrom = it)) },
            onYearTo = { onDraftChange(draft.copy(yearTo = it)) },
        )
    }
}

private fun onDateRangePicked(
    range: PanelDateRange,
    draft: AlbumPanelDraft,
    onDraftChange: (AlbumPanelDraft) -> Unit,
) {
    if (range == PanelDateRange.YEAR_RANGE) {
        val currentYear = LocalDate.now().year
        onDraftChange(
            draft.copy(
                dateRange = range,
                yearFrom = draft.yearFrom ?: PANEL_DEFAULT_YEAR_FROM,
                yearTo = draft.yearTo ?: currentYear,
            ),
        )
    } else {
        onDraftChange(draft.copy(dateRange = range))
    }
}

@Composable
private fun YearRangeRow(
    yearFrom: Int?,
    yearTo: Int?,
    onYearFrom: (Int) -> Unit,
    onYearTo: (Int) -> Unit,
) {
    Row(
        modifier = Modifier
            .fillMaxWidth()
            .padding(top = QimengDimens.SpaceS),
        verticalAlignment = Alignment.CenterVertically,
    ) {
        YearPicker(year = yearFrom, onPick = onYearFrom, modifier = Modifier.weight(1f))
        Text(
            text = stringResource(R.string.ui_filter_year_dash),
            style = MaterialTheme.typography.bodyMedium,
            modifier = Modifier.padding(horizontal = QimengDimens.SpaceM),
        )
        YearPicker(year = yearTo, onPick = onYearTo, modifier = Modifier.weight(1f))
    }
}

@Composable
private fun YearPicker(year: Int?, onPick: (Int) -> Unit, modifier: Modifier = Modifier) {
    var expanded by remember { mutableStateOf(false) }
    Box(modifier = modifier) {
        Surface(
            onClick = { expanded = true },
            shape = RoundedCornerShape(QimengDimens.PillCornerRadius),
            color = MaterialTheme.colorScheme.surfaceVariant,
            contentColor = MaterialTheme.colorScheme.onSurfaceVariant,
            modifier = Modifier.fillMaxWidth(),
        ) {
            Text(
                text = year?.toString().orEmpty(),
                style = MaterialTheme.typography.bodyMedium,
                textAlign = TextAlign.Center,
                modifier = Modifier.padding(vertical = QimengDimens.SpaceS),
            )
        }
        DropdownMenu(expanded = expanded, onDismissRequest = { expanded = false }) {
            val maxYear = remember { LocalDate.now().year }
            (PANEL_MIN_YEAR..maxYear).forEach { candidate ->
                DropdownMenuItem(
                    text = { Text(text = candidate.toString()) },
                    onClick = {
                        onPick(candidate)
                        expanded = false
                    },
                )
            }
        }
    }
}

// ---------- 选项文案表 ----------

@Composable
internal fun sortOptions(): List<QimengRadioOption<AssetSort>> = listOf(
    QimengRadioOption(AssetSort.DEFAULT, stringResource(R.string.ui_filter_sort_default)),
    QimengRadioOption(AssetSort.VIEW_COUNT, stringResource(R.string.ui_filter_sort_view_count)),
    QimengRadioOption(AssetSort.SIZE_BYTES, stringResource(R.string.ui_filter_sort_file_size)),
    QimengRadioOption(AssetSort.NAME, stringResource(R.string.ui_filter_sort_name)),
)

@Composable
internal fun viewRangeOptions(): List<QimengRadioOption<PanelCountRange>> = listOf(
    QimengRadioOption(PanelCountRange.ALL, stringResource(R.string.ui_filter_range_all)),
    QimengRadioOption(PanelCountRange.NONE, stringResource(R.string.ui_filter_range_none_viewed)),
    QimengRadioOption(PanelCountRange.LOW, stringResource(R.string.ui_filter_range_low)),
    QimengRadioOption(PanelCountRange.MID, stringResource(R.string.ui_filter_range_mid)),
    QimengRadioOption(PanelCountRange.HIGH, stringResource(R.string.ui_filter_range_high)),
)

@Composable
internal fun playRangeOptions(): List<QimengRadioOption<PanelCountRange>> = listOf(
    QimengRadioOption(PanelCountRange.ALL, stringResource(R.string.ui_filter_range_all)),
    QimengRadioOption(PanelCountRange.NONE, stringResource(R.string.ui_filter_range_none_played)),
    QimengRadioOption(PanelCountRange.LOW, stringResource(R.string.ui_filter_range_low)),
    QimengRadioOption(PanelCountRange.MID, stringResource(R.string.ui_filter_range_mid)),
    QimengRadioOption(PanelCountRange.HIGH, stringResource(R.string.ui_filter_range_high)),
)

@Composable
internal fun sizeRangeOptions(): List<QimengRadioOption<PanelSizeRange>> = listOf(
    QimengRadioOption(PanelSizeRange.ALL, stringResource(R.string.ui_filter_range_all)),
    QimengRadioOption(PanelSizeRange.LT_1M, stringResource(R.string.ui_filter_size_lt_1m)),
    QimengRadioOption(PanelSizeRange.M_1_TO_10, stringResource(R.string.ui_filter_size_m1_10)),
    QimengRadioOption(PanelSizeRange.M_10_TO_50, stringResource(R.string.ui_filter_size_m10_50)),
    QimengRadioOption(PanelSizeRange.GT_50M, stringResource(R.string.ui_filter_size_gt_50m)),
)

@Composable
internal fun dateRangeOptions(): List<QimengRadioOption<PanelDateRange>> = listOf(
    QimengRadioOption(PanelDateRange.ALL, stringResource(R.string.ui_filter_range_all)),
    QimengRadioOption(PanelDateRange.TODAY, stringResource(R.string.ui_filter_date_today)),
    QimengRadioOption(PanelDateRange.WEEK, stringResource(R.string.ui_filter_date_week)),
    QimengRadioOption(PanelDateRange.MONTH, stringResource(R.string.ui_filter_date_month)),
    QimengRadioOption(PanelDateRange.QUARTER, stringResource(R.string.ui_filter_date_quarter)),
    QimengRadioOption(PanelDateRange.YEAR, stringResource(R.string.ui_filter_date_year)),
    QimengRadioOption(PanelDateRange.YEAR_RANGE, stringResource(R.string.ui_filter_date_year_range)),
)
