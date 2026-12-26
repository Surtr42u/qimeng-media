package media.qimeng.app.core.ui.component

import androidx.compose.foundation.ExperimentalFoundationApi
import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.foundation.combinedClickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.ExperimentalLayoutApi
import androidx.compose.foundation.layout.FlowRow
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxHeight
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material3.AlertDialog
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Surface
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.key
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.alpha
import androidx.compose.ui.draw.clip
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.text.PlatformTextStyle
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.LineHeightStyle
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import media.qimeng.app.core.model.PanelTagMode
import media.qimeng.app.core.model.PendingTagDelete
import media.qimeng.app.core.model.TagDeleteChildPolicy
import media.qimeng.app.core.model.TagScope
import media.qimeng.app.core.model.TagSummary
import media.qimeng.app.core.model.TagTreeNode
import media.qimeng.app.core.model.toTagSummaryTree
import media.qimeng.app.core.ui.R
import media.qimeng.app.core.ui.theme.QimengDimens

private const val HIDDEN_TAG_ALPHA = 0.65f
private val SCOPE_PILL_HEIGHT = FILTER_PILL_HEIGHT
private val SCOPE_SEGMENTED_WIDTH = 148.dp
// 略放宽至 120dp（内宽 116dp、单段 58dp、文案区 50dp），避免「含任一/含全部」在放大字体下贴边或省略。
private val TAG_MODE_SEGMENTED_WIDTH = 120.dp
private val TOOLBAR_PILL_FONT_SIZE = 11.sp
private val TOOLBAR_PILL_LINE_HEIGHT = 12.65.sp

/**
 * 筛选面板「双域层级标签」区块（ADR-0060）：
 * - 标题行：左「标签（已选数）」+ 右紧凑「含任一 | 含全部」匹配模式切换；
 * - 工具栏：左「视频标签 | 图集标签」作用域滑动胶囊（已选 mediaType 自动锁定）+ 右「显示隐藏」「+ 添加」；
 * - 树形渐进展示：默认仅铺开一级根标签，带子集根标签附展开角标与子集计数，点击展开 2/3 级；
 * - 长按删除：若服务端返回 409 TAG_HAS_CHILDREN 则弹出 3 选 1 引导框。
 */
@OptIn(ExperimentalLayoutApi::class)
@Composable
internal fun TagsSection(
    tags: List<TagSummary>,
    selectedIds: List<String>,
    tagMode: PanelTagMode,
    tagScope: TagScope,
    tagScopeLocked: Boolean,
    showHiddenTags: Boolean,
    pendingTagDelete: PendingTagDelete?,
    onTagModeChange: (PanelTagMode) -> Unit,
    onSelectTagScope: (TagScope) -> Unit,
    onToggleShowHiddenTags: () -> Unit,
    onToggleTag: (String) -> Unit,
    onDeleteTag: (String) -> Unit,
    onAddTag: (String) -> Unit,
    onHidePendingTag: () -> Unit,
    onDeletePendingTagWithPolicy: (TagDeleteChildPolicy) -> Unit,
    onDismissPendingTagDelete: () -> Unit,
) {
    val tagsTitle = stringResource(R.string.ui_filter_tags_section)
    val headerLabel = if (selectedIds.isEmpty()) tagsTitle else "$tagsTitle · ${selectedIds.size}"
    val modeLabels = listOf(
        stringResource(R.string.ui_filter_tag_mode_fuzzy),
        stringResource(R.string.ui_filter_tag_mode_exact),
    )
    val modeValues = listOf(PanelTagMode.FUZZY, PanelTagMode.EXACT)

    SectionHeaderRow(label = headerLabel) {
        QimengSegmentedPill(
            options = modeLabels,
            selectedIndex = modeValues.indexOf(tagMode).coerceAtLeast(0),
            onSelect = { index ->
                modeValues.getOrNull(index)?.let(onTagModeChange)
            },
            trackHeight = FILTER_INLINE_SEGMENT_HEIGHT,
            fontSize = FILTER_INLINE_SEGMENT_FONT_SIZE,
            modifier = Modifier.width(TAG_MODE_SEGMENTED_WIDTH),
        )
    }

    var showAddDialog by remember { mutableStateOf(false) }
    var pendingDelete by remember { mutableStateOf<TagSummary?>(null) }
    var expandedIds by remember(tagScope) { mutableStateOf(setOf<String>()) }

    TagScopeToolbar(
        tagScope = tagScope,
        tagScopeLocked = tagScopeLocked,
        showHiddenTags = showHiddenTags,
        onSelectTagScope = onSelectTagScope,
        onToggleShowHiddenTags = onToggleShowHiddenTags,
        onOpenAddDialog = { showAddDialog = true },
    )

    val treeRoots = remember(tags, showHiddenTags) {
        tags.toTagSummaryTree(includeHidden = showHiddenTags)
    }

    if (treeRoots.isEmpty()) {
        Text(
            text = "当前作用域暂无标签",
            style = MaterialTheme.typography.bodySmall,
            color = MaterialTheme.colorScheme.onSurfaceVariant,
            modifier = Modifier.padding(vertical = QimengDimens.SpaceXS),
        )
    } else {
        Column(verticalArrangement = Arrangement.spacedBy(QimengDimens.SpaceS)) {
            FlowRow(
                modifier = Modifier.fillMaxWidth(),
                horizontalArrangement = Arrangement.spacedBy(FILTER_PILL_COL_SPACING),
                verticalArrangement = Arrangement.spacedBy(FILTER_PILL_ROW_SPACING),
            ) {
                treeRoots.forEach { node ->
                    key(node.item.id) {
                        val hasChildren = node.children.isNotEmpty()
                        val expanded = node.item.id in expandedIds
                        TagChip(
                            label = if (node.item.hidden) "${node.item.name} · 隐" else node.item.name,
                            selected = node.item.id in selectedIds,
                            hidden = node.item.hidden,
                            expandCount = if (hasChildren) node.descendantCount else null,
                            expanded = expanded,
                            onClick = { onToggleTag(node.item.id) },
                            onToggleExpand = if (hasChildren) {
                                {
                                    expandedIds = if (expanded) expandedIds - node.item.id
                                    else expandedIds + node.item.id
                                }
                            } else {
                                null
                            },
                            onLongClick = { pendingDelete = node.item },
                        )
                    }
                }
            }
            // 已展开的 2 级与 3 级子标签分组呈现，避免 77 个图集标签默认铺满整屏
            treeRoots.filter { it.children.isNotEmpty() && it.item.id in expandedIds }.forEach { root ->
                ExpandedChildrenBlock(
                    parentNode = root,
                    selectedIds = selectedIds,
                    expandedIds = expandedIds,
                    onToggleExpand = { id ->
                        expandedIds = if (id in expandedIds) expandedIds - id else expandedIds + id
                    },
                    onToggleTag = onToggleTag,
                    onRequestDelete = { pendingDelete = it },
                )
            }
        }
    }

    if (showAddDialog) {
        AddTagDialog(
            scopeLabel = tagScope.label,
            onConfirm = { name ->
                onAddTag(name)
                showAddDialog = false
            },
            onDismiss = { showAddDialog = false },
        )
    }
    pendingDelete?.let { tag ->
        DeleteTagDialog(
            tag = tag,
            onConfirm = {
                onDeleteTag(tag.id)
                pendingDelete = null
            },
            onDismiss = { pendingDelete = null },
        )
    }
    pendingTagDelete?.let { pending ->
        QimengTagDeleteChoicesDialog(
            pending = pending,
            onHideInstead = onHidePendingTag,
            onDeleteWithPolicy = onDeletePendingTagWithPolicy,
            onDismiss = onDismissPendingTagDelete,
        )
    }
}

@Composable
private fun TagScopeToolbar(
    tagScope: TagScope,
    tagScopeLocked: Boolean,
    showHiddenTags: Boolean,
    onSelectTagScope: (TagScope) -> Unit,
    onToggleShowHiddenTags: () -> Unit,
    onOpenAddDialog: () -> Unit,
) {
    val toolbarPillTextStyle = MaterialTheme.typography.labelMedium.copy(
        fontSize = TOOLBAR_PILL_FONT_SIZE,
        lineHeight = TOOLBAR_PILL_LINE_HEIGHT,
        letterSpacing = 0.sp,
        textAlign = TextAlign.Center,
        platformStyle = PlatformTextStyle(includeFontPadding = false),
        lineHeightStyle = LineHeightStyle(
            alignment = LineHeightStyle.Alignment.Center,
            trim = LineHeightStyle.Trim.Both,
        ),
    )
    Row(
        modifier = Modifier
            .fillMaxWidth()
            .padding(bottom = QimengDimens.SpaceS),
        verticalAlignment = Alignment.CenterVertically,
        horizontalArrangement = Arrangement.spacedBy(QimengDimens.SpaceS),
    ) {
        QimengSegmentedPill(
            options = TagScope.entries.map { it.label },
            selectedIndex = TagScope.entries.indexOf(tagScope).coerceAtLeast(0),
            onSelect = { index ->
                val scope = TagScope.entries.getOrNull(index) ?: return@QimengSegmentedPill
                if (!tagScopeLocked && scope != tagScope) onSelectTagScope(scope)
            },
            enabled = !tagScopeLocked,
            trackHeight = SCOPE_PILL_HEIGHT,
            modifier = Modifier.width(SCOPE_SEGMENTED_WIDTH),
        )
        Box(modifier = Modifier.weight(1f))
        Surface(
            onClick = onToggleShowHiddenTags,
            shape = RoundedCornerShape(QimengDimens.PillCornerRadius),
            color = if (showHiddenTags) MaterialTheme.colorScheme.tertiaryContainer
            else MaterialTheme.colorScheme.surfaceVariant,
            modifier = Modifier.height(SCOPE_PILL_HEIGHT),
        ) {
            Box(
                contentAlignment = Alignment.Center,
                modifier = Modifier.padding(horizontal = QimengDimens.SpaceM),
            ) {
                Text(
                    text = if (showHiddenTags) "隐藏已显" else "显示隐藏",
                    style = toolbarPillTextStyle,
                    color = if (showHiddenTags) MaterialTheme.colorScheme.onTertiaryContainer
                    else MaterialTheme.colorScheme.onSurfaceVariant,
                )
            }
        }
        Surface(
            onClick = onOpenAddDialog,
            shape = RoundedCornerShape(QimengDimens.PillCornerRadius),
            color = MaterialTheme.colorScheme.surfaceVariant,
            modifier = Modifier.height(SCOPE_PILL_HEIGHT),
        ) {
            Box(
                contentAlignment = Alignment.Center,
                modifier = Modifier.padding(horizontal = QimengDimens.SpaceM),
            ) {
                Text(
                    text = stringResource(R.string.ui_filter_add_tag),
                    style = toolbarPillTextStyle.copy(fontWeight = FontWeight.Medium),
                    color = MaterialTheme.colorScheme.primary,
                )
            }
        }
    }
}

@OptIn(ExperimentalLayoutApi::class)
@Composable
private fun ExpandedChildrenBlock(
    parentNode: TagTreeNode<TagSummary>,
    selectedIds: List<String>,
    expandedIds: Set<String>,
    onToggleExpand: (String) -> Unit,
    onToggleTag: (String) -> Unit,
    onRequestDelete: (TagSummary) -> Unit,
) {
    Surface(
        shape = RoundedCornerShape(QimengDimens.CardCornerRadius),
        color = MaterialTheme.colorScheme.surfaceContainerLow,
        modifier = Modifier
            .fillMaxWidth()
            .padding(start = QimengDimens.SpaceS),
    ) {
        Column(
            modifier = Modifier.padding(horizontal = QimengDimens.SpaceM, vertical = QimengDimens.SpaceS),
            verticalArrangement = Arrangement.spacedBy(QimengDimens.SpaceS),
        ) {
            Text(
                text = "└ ${parentNode.item.name} · 子标签",
                fontSize = 11.sp,
                color = MaterialTheme.colorScheme.onSurfaceVariant,
            )
            FlowRow(
                modifier = Modifier.fillMaxWidth(),
                horizontalArrangement = Arrangement.spacedBy(FILTER_PILL_COL_SPACING),
                verticalArrangement = Arrangement.spacedBy(FILTER_PILL_ROW_SPACING),
            ) {
                parentNode.children.forEach { child ->
                    key(child.item.id) {
                        val hasGrand = child.children.isNotEmpty()
                        val expanded = child.item.id in expandedIds
                        TagChip(
                            label = if (child.item.hidden) "${child.item.name} · 隐" else child.item.name,
                            selected = child.item.id in selectedIds,
                            hidden = child.item.hidden,
                            expandCount = if (hasGrand) child.descendantCount else null,
                            expanded = expanded,
                            onClick = { onToggleTag(child.item.id) },
                            onToggleExpand = if (hasGrand) { { onToggleExpand(child.item.id) } } else null,
                            onLongClick = { onRequestDelete(child.item) },
                        )
                    }
                }
            }
            parentNode.children.filter { it.children.isNotEmpty() && it.item.id in expandedIds }.forEach { child ->
                ExpandedChildrenBlock(
                    parentNode = child,
                    selectedIds = selectedIds,
                    expandedIds = expandedIds,
                    onToggleExpand = onToggleExpand,
                    onToggleTag = onToggleTag,
                    onRequestDelete = onRequestDelete,
                )
            }
        }
    }
}

@OptIn(ExperimentalFoundationApi::class)
@Composable
private fun TagChip(
    label: String,
    selected: Boolean,
    hidden: Boolean,
    expandCount: Int?,
    expanded: Boolean,
    onClick: () -> Unit,
    onToggleExpand: (() -> Unit)?,
    onLongClick: () -> Unit,
) {
    Row(
        verticalAlignment = Alignment.CenterVertically,
        modifier = Modifier
            .alpha(if (hidden && !selected) HIDDEN_TAG_ALPHA else 1f)
            .clip(RoundedCornerShape(QimengDimens.PillCornerRadius))
            .background(
                if (selected) MaterialTheme.colorScheme.primary
                else MaterialTheme.colorScheme.secondaryContainer,
            )
            .height(FILTER_PILL_HEIGHT),
    ) {
        Box(
            contentAlignment = Alignment.Center,
            modifier = Modifier
                .fillMaxHeight()
                .combinedClickable(onClick = onClick, onLongClick = onLongClick)
                .padding(
                    start = FILTER_PILL_HORIZONTAL_PADDING,
                    end = if (expandCount != null) QimengDimens.SpaceXS else FILTER_PILL_HORIZONTAL_PADDING,
                ),
        ) {
            Text(
                text = label,
                style = MaterialTheme.typography.labelMedium.copy(
                    fontSize = FILTER_PILL_FONT_SIZE,
                    fontWeight = if (selected) FontWeight.Medium else FontWeight.Normal,
                ),
                color = if (selected) MaterialTheme.colorScheme.onPrimary
                else MaterialTheme.colorScheme.onSurfaceVariant,
            )
        }
        if (expandCount != null && onToggleExpand != null) {
            Box(
                contentAlignment = Alignment.Center,
                modifier = Modifier
                    .fillMaxHeight()
                    .clickable(onClick = onToggleExpand)
                    .padding(start = QimengDimens.SpaceXXS, end = QimengDimens.SpaceM),
            ) {
                Text(
                    text = if (expanded) "$expandCount ⌃" else "$expandCount ⌄",
                    fontSize = 10.sp,
                    color = if (selected) MaterialTheme.colorScheme.onPrimary
                    else MaterialTheme.colorScheme.onSurfaceVariant,
                )
            }
        }
    }
}

@Composable
private fun AddTagDialog(
    scopeLabel: String,
    onConfirm: (String) -> Unit,
    onDismiss: () -> Unit,
) {
    var name by remember { mutableStateOf("") }
    AlertDialog(
        onDismissRequest = onDismiss,
        title = { Text(text = "${stringResource(R.string.ui_filter_add_tag_dialog_title)}（$scopeLabel）") },
        text = {
            QimengCapsuleTextField(
                value = name,
                onValueChange = { name = it },
                singleLine = true,
                placeholder = stringResource(R.string.ui_filter_add_tag_input_hint),
            )
        },
        confirmButton = {
            TextButton(
                onClick = {
                    val trimmed = name.trim()
                    if (trimmed.isNotEmpty()) onConfirm(trimmed)
                },
            ) {
                Text(text = stringResource(R.string.ui_filter_add_tag_confirm))
            }
        },
        dismissButton = {
            TextButton(onClick = onDismiss) {
                Text(text = stringResource(R.string.ui_filter_add_tag_cancel))
            }
        },
    )
}

@Composable
private fun DeleteTagDialog(tag: TagSummary, onConfirm: () -> Unit, onDismiss: () -> Unit) {
    AlertDialog(
        onDismissRequest = onDismiss,
        title = { Text(text = stringResource(R.string.ui_filter_delete_tag_dialog_title)) },
        text = { Text(text = stringResource(R.string.ui_filter_delete_tag_message, tag.name)) },
        confirmButton = {
            TextButton(onClick = onConfirm) {
                Text(text = stringResource(R.string.ui_filter_delete_tag_confirm))
            }
        },
        dismissButton = {
            TextButton(onClick = onDismiss) {
                Text(text = stringResource(R.string.ui_filter_delete_tag_cancel))
            }
        },
    )
}
