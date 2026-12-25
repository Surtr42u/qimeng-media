package media.qimeng.app.feature.detail

import androidx.compose.animation.animateColorAsState
import androidx.compose.animation.core.tween
import androidx.compose.foundation.BorderStroke
import androidx.compose.foundation.ExperimentalFoundationApi
import androidx.compose.foundation.clickable
import androidx.compose.foundation.combinedClickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.ExperimentalLayoutApi
import androidx.compose.foundation.layout.FlowRow
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.Button
import androidx.compose.material3.DropdownMenu
import androidx.compose.material3.DropdownMenuItem
import androidx.compose.material3.ExperimentalMaterial3Api
import androidx.compose.material3.ExperimentalMaterial3ExpressiveApi
import androidx.compose.material3.Icon
import androidx.compose.material3.LoadingIndicator
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.ModalBottomSheet
import androidx.compose.material3.Surface
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.material3.rememberModalBottomSheetState
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.key
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.alpha
import androidx.compose.ui.platform.LocalConfiguration
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import media.qimeng.app.core.model.DetailTag
import media.qimeng.app.core.model.MAX_TAG_DEPTH
import media.qimeng.app.core.model.PendingTagDelete
import media.qimeng.app.core.model.TagChip
import media.qimeng.app.core.model.TagDeleteChildPolicy
import media.qimeng.app.core.model.TagScope
import media.qimeng.app.core.model.TagTreeNode
import media.qimeng.app.core.model.tagDepth
import media.qimeng.app.core.model.toTagChipTree
import media.qimeng.app.core.ui.component.QimengCapsuleTextField
import media.qimeng.app.core.ui.component.QimengTagDeleteChoicesDialog
import media.qimeng.app.core.ui.icon.ClearIcon
import media.qimeng.app.core.ui.theme.QimengDimens
import media.qimeng.app.core.ui.theme.qimengFilledButtonColors

private val TAG_CLEAR_ICON_SIZE = 16.dp
private val TAG_SAVE_PROGRESS_SIZE = QimengDimens.ButtonLoadingIndicatorSize
private val TAG_SHEET_TITLE_TEXT_SIZE = 18.sp
private val TAG_SECTION_TITLE_TEXT_SIZE = 13.sp
private val TAG_ADD_BUTTON_WIDTH = 52.dp
private val TAG_ADD_ROW_SPACING = 10.dp
private val TAG_ADD_ROW_TOP_SPACING = 8.dp
private val TAG_SHEET_CONTENT_TOP_PADDING = 18.dp
private val TAG_POOL_CHIP_HEIGHT = 36.dp
private val TAG_POOL_CHIP_TEXT_SIZE = 14.sp
private val TAG_CURRENT_TAGS_HEIGHT = 76.dp
private const val TAG_SELECTION_TRANSITION_MS = 120
private const val TAG_SHEET_HEIGHT_FRACTION = 0.8f
private val TAG_FOOTER_TOP_SPACING = 18.dp
private const val HIDDEN_ALPHA = 0.65f

/**
 * 详情页双域层级标签管理弹层（ADR-0060）：
 * - 严格锁定当前资产所属 `scope`（视频池 / 图集池）；
 * - 已挂标签维持服务端关联时间倒序；
 * - 候选池树形展开勾选、右上「显示隐藏」开关、新建顶级/子级标签（≤3 级）；
 * - 长按任意标签可「设为/取消隐标签」「改名/调整父级」「新建子标签」「删除（有子标签弹 3 选 1 引导）」。
 */
@OptIn(
    ExperimentalMaterial3Api::class,
    ExperimentalMaterial3ExpressiveApi::class,
    ExperimentalLayoutApi::class,
)
@Composable
internal fun DetailTagManageSheet(
    pool: List<TagChip>,
    currentAssetTags: List<DetailTag> = emptyList(),
    tagScope: TagScope = TagScope.VIDEO,
    showHiddenTags: Boolean = false,
    selectedTagIds: List<String>,
    savingTags: Boolean,
    pendingTagDelete: PendingTagDelete? = null,
    opMessage: String? = null,
    onToggleShowHidden: () -> Unit = {},
    onToggleTag: (String) -> Unit,
    onUnbindTag: (String) -> Unit,
    onCreateTag: (name: String, parentId: String?, onCreated: () -> Unit) -> Unit,
    onSetTagHidden: (tagId: String, hidden: Boolean) -> Unit = { _, _ -> },
    onUpdateTagMeta: (tagId: String, name: String, parentId: String?, clearParent: Boolean, onUpdated: () -> Unit) -> Unit = { _, _, _, _, _ -> },
    onRequestDeleteTag: (tagId: String) -> Unit = {},
    onHidePendingTag: () -> Unit = {},
    onConfirmDeleteWithPolicy: (TagDeleteChildPolicy) -> Unit = {},
    onDismissPendingTagDelete: () -> Unit = {},
    onSave: () -> Unit,
    onDismiss: () -> Unit,
) {
    val sheetState = rememberModalBottomSheetState(skipPartiallyExpanded = true)
    var draft by remember { mutableStateOf("") }
    var newTagParent by remember { mutableStateOf<TagChip?>(null) }
    var editingTag by remember { mutableStateOf<TagChip?>(null) }
    var expandedIds by remember(tagScope) { mutableStateOf(setOf<String>()) }
    val maxSheetHeight = LocalConfiguration.current.screenHeightDp.dp * TAG_SHEET_HEIGHT_FRACTION
    val treeRoots = remember(pool, showHiddenTags) { pool.toTagChipTree(includeHidden = showHiddenTags) }

    ModalBottomSheet(
        onDismissRequest = onDismiss,
        sheetState = sheetState,
        dragHandle = null,
    ) {
        Column(
            modifier = Modifier
                .fillMaxWidth()
                .heightIn(max = maxSheetHeight)
                .padding(top = TAG_SHEET_CONTENT_TOP_PADDING)
                .padding(horizontal = QimengDimens.DetailSheetPaddingHorizontal)
                .padding(bottom = DETAIL_BOTTOM_SPACER),
        ) {
            Row(
                verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.spacedBy(QimengDimens.SpaceS),
                modifier = Modifier
                    .fillMaxWidth()
                    .padding(bottom = QimengDimens.SpaceM),
            ) {
                Text(
                    text = stringResource(R.string.detail_tag_sheet_title),
                    style = MaterialTheme.typography.titleLarge.copy(
                        fontSize = TAG_SHEET_TITLE_TEXT_SIZE,
                        fontWeight = FontWeight.Bold,
                    ),
                )
                Surface(
                    shape = RoundedCornerShape(QimengDimens.PillCornerRadius),
                    color = MaterialTheme.colorScheme.secondaryContainer,
                ) {
                    Text(
                        text = tagScope.label,
                        fontSize = 11.sp,
                        color = MaterialTheme.colorScheme.onSecondaryContainer,
                        modifier = Modifier.padding(horizontal = 8.dp, vertical = 2.dp),
                    )
                }
                Spacer(modifier = Modifier.weight(1f))
                Surface(
                    onClick = onToggleShowHidden,
                    shape = RoundedCornerShape(QimengDimens.PillCornerRadius),
                    color = if (showHiddenTags) MaterialTheme.colorScheme.tertiaryContainer
                    else MaterialTheme.colorScheme.surfaceVariant,
                ) {
                    Text(
                        text = if (showHiddenTags) "隐藏已显" else "显示隐藏",
                        fontSize = 11.sp,
                        color = if (showHiddenTags) MaterialTheme.colorScheme.onTertiaryContainer
                        else MaterialTheme.colorScheme.onSurfaceVariant,
                        modifier = Modifier.padding(horizontal = 8.dp, vertical = 3.dp),
                    )
                }
            }
            Text(
                text = stringResource(R.string.detail_tag_selected_count, selectedTagIds.size),
                style = MaterialTheme.typography.labelLarge,
                color = MaterialTheme.colorScheme.primary,
                modifier = Modifier.padding(bottom = QimengDimens.SpaceXS),
            )
            SheetCurrentTags(
                currentAssetTags = currentAssetTags,
                pool = pool,
                selectedTagIds = selectedTagIds,
                onUnbindTag = onUnbindTag,
            )
            Spacer(modifier = Modifier.height(QimengDimens.SpaceM))
            Column(
                modifier = Modifier
                    .weight(1f, fill = false)
                    .fillMaxWidth()
                    .verticalScroll(rememberScrollState()),
            ) {
                SheetTagTreePool(
                    roots = treeRoots,
                    allPool = pool,
                    selectedTagIds = selectedTagIds,
                    expandedIds = expandedIds,
                    onToggleExpand = { id ->
                        expandedIds = if (id in expandedIds) expandedIds - id else expandedIds + id
                    },
                    onToggleTag = onToggleTag,
                    onAddChild = { parent -> newTagParent = parent },
                    onToggleHidden = onSetTagHidden,
                    onEditMeta = { editingTag = it },
                    onRequestDelete = onRequestDeleteTag,
                )
            }
            opMessage?.let { msg ->
                Text(
                    text = msg,
                    style = MaterialTheme.typography.bodySmall,
                    color = MaterialTheme.colorScheme.error,
                    modifier = Modifier.padding(top = QimengDimens.SpaceS),
                )
            }
            newTagParent?.let { parent ->
                Row(
                    verticalAlignment = Alignment.CenterVertically,
                    horizontalArrangement = Arrangement.spacedBy(QimengDimens.SpaceS),
                    modifier = Modifier.padding(top = QimengDimens.SpaceS),
                ) {
                    Text(
                        text = "新建子标签于「${parent.name}」",
                        fontSize = 12.sp,
                        color = MaterialTheme.colorScheme.primary,
                    )
                    Icon(
                        imageVector = ClearIcon,
                        contentDescription = "改为顶级标签",
                        tint = MaterialTheme.colorScheme.onSurfaceVariant,
                        modifier = Modifier
                            .size(16.dp)
                            .clickable { newTagParent = null },
                    )
                }
            }
            SheetAddTagRow(
                draft = draft,
                parentHint = newTagParent?.name,
                onDraftChange = { draft = it },
                onCreateTag = { name, onDone ->
                    val parentId = newTagParent?.id
                    onCreateTag(name, parentId) {
                        onDone()
                        if (parentId != null) {
                            expandedIds = expandedIds + parentId
                        }
                        newTagParent = null
                    }
                },
            )
            SheetFooterButtons(
                savingTags = savingTags,
                onSave = onSave,
                onDismiss = onDismiss,
            )
        }
    }

    editingTag?.let { target ->
        EditTagMetaDialog(
            target = target,
            pool = pool,
            onConfirm = { name, parentId, clearParent ->
                onUpdateTagMeta(target.id, name, parentId, clearParent) {
                    editingTag = null
                }
            },
            onDismiss = { editingTag = null },
        )
    }

    pendingTagDelete?.let { pending ->
        QimengTagDeleteChoicesDialog(
            pending = pending,
            onHideInstead = onHidePendingTag,
            onDeleteWithPolicy = onConfirmDeleteWithPolicy,
            onDismiss = onDismissPendingTagDelete,
        )
    }
}

/** 保持已挂标签的服务端关联时间倒序，新勾选草稿追加在末尾。 */
@Composable
private fun SheetCurrentTags(
    currentAssetTags: List<DetailTag>,
    pool: List<TagChip>,
    selectedTagIds: List<String>,
    onUnbindTag: (String) -> Unit,
) {
    SheetTagSection(title = stringResource(R.string.detail_tag_section_current)) {
        Column(
            modifier = Modifier
                .fillMaxWidth()
                .height(TAG_CURRENT_TAGS_HEIGHT)
                .verticalScroll(rememberScrollState()),
        ) {
            val poolById = remember(pool) { pool.associateBy(TagChip::id) }
            val orderedExisting = currentAssetTags.filter { it.id in selectedTagIds }
            val existingIds = orderedExisting.map { it.id }.toSet()
            val newlyDrafted = selectedTagIds
                .filterNot { it in existingIds }
                .mapNotNull { id -> poolById[id]?.let { DetailTag(it.id, it.name, it.scope, it.parentId, it.hidden, it.fileCount) } }
            val displayed = orderedExisting + newlyDrafted

            if (displayed.isEmpty()) {
                SheetEmptyHint()
            } else {
                FlowRow(
                    horizontalArrangement = Arrangement.spacedBy(QimengDimens.SpaceS),
                    verticalArrangement = Arrangement.spacedBy(QimengDimens.SpaceXXS),
                ) {
                    displayed.forEach { tag ->
                        DisplayPill(
                            text = if (tag.hidden) "${tag.name} · 隐" else tag.name,
                            selected = true,
                            trailing = {
                                Icon(
                                    imageVector = ClearIcon,
                                    contentDescription = stringResource(R.string.detail_tag_remove_selection),
                                    tint = MaterialTheme.colorScheme.onPrimary,
                                    modifier = Modifier
                                        .padding(start = QimengDimens.SpaceS)
                                        .size(TAG_CLEAR_ICON_SIZE)
                                        .clickable { onUnbindTag(tag.id) },
                                )
                            },
                        )
                    }
                }
            }
        }
    }
}

@OptIn(ExperimentalLayoutApi::class)
@Composable
private fun SheetTagTreePool(
    roots: List<TagTreeNode<TagChip>>,
    allPool: List<TagChip>,
    selectedTagIds: List<String>,
    expandedIds: Set<String>,
    onToggleExpand: (String) -> Unit,
    onToggleTag: (String) -> Unit,
    onAddChild: (TagChip) -> Unit,
    onToggleHidden: (String, Boolean) -> Unit,
    onEditMeta: (TagChip) -> Unit,
    onRequestDelete: (String) -> Unit,
) {
    if (roots.isEmpty()) return
    SheetTagSection(title = stringResource(R.string.detail_tag_section_pool)) {
        Column(verticalArrangement = Arrangement.spacedBy(QimengDimens.SpaceS)) {
            FlowRow(
                horizontalArrangement = Arrangement.spacedBy(QimengDimens.SpaceS),
                verticalArrangement = Arrangement.spacedBy(QimengDimens.SpaceS),
            ) {
                roots.forEach { node ->
                    key(node.item.id) {
                        DetailPoolTagChip(
                            node = node,
                            allPool = allPool,
                            selected = node.item.id in selectedTagIds,
                            expanded = node.item.id in expandedIds,
                            onToggleTag = { onToggleTag(node.item.id) },
                            onToggleExpand = { onToggleExpand(node.item.id) },
                            onAddChild = { onAddChild(node.item) },
                            onToggleHidden = { onToggleHidden(node.item.id, !node.item.hidden) },
                            onEditMeta = { onEditMeta(node.item) },
                            onRequestDelete = { onRequestDelete(node.item.id) },
                        )
                    }
                }
            }
            roots.filter { it.children.isNotEmpty() && it.item.id in expandedIds }.forEach { root ->
                DetailExpandedChildrenBlock(
                    parentNode = root,
                    allPool = allPool,
                    selectedTagIds = selectedTagIds,
                    expandedIds = expandedIds,
                    onToggleExpand = onToggleExpand,
                    onToggleTag = onToggleTag,
                    onAddChild = onAddChild,
                    onToggleHidden = onToggleHidden,
                    onEditMeta = onEditMeta,
                    onRequestDelete = onRequestDelete,
                )
            }
        }
    }
}

@OptIn(ExperimentalLayoutApi::class)
@Composable
private fun DetailExpandedChildrenBlock(
    parentNode: TagTreeNode<TagChip>,
    allPool: List<TagChip>,
    selectedTagIds: List<String>,
    expandedIds: Set<String>,
    onToggleExpand: (String) -> Unit,
    onToggleTag: (String) -> Unit,
    onAddChild: (TagChip) -> Unit,
    onToggleHidden: (String, Boolean) -> Unit,
    onEditMeta: (TagChip) -> Unit,
    onRequestDelete: (String) -> Unit,
) {
    Surface(
        shape = RoundedCornerShape(QimengDimens.CardCornerRadius),
        color = MaterialTheme.colorScheme.surfaceContainerLow,
        modifier = Modifier
            .fillMaxWidth()
            .padding(start = QimengDimens.SpaceM),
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
                horizontalArrangement = Arrangement.spacedBy(QimengDimens.SpaceS),
                verticalArrangement = Arrangement.spacedBy(QimengDimens.SpaceS),
            ) {
                parentNode.children.forEach { child ->
                    key(child.item.id) {
                        DetailPoolTagChip(
                            node = child,
                            allPool = allPool,
                            selected = child.item.id in selectedTagIds,
                            expanded = child.item.id in expandedIds,
                            onToggleTag = { onToggleTag(child.item.id) },
                            onToggleExpand = { onToggleExpand(child.item.id) },
                            onAddChild = { onAddChild(child.item) },
                            onToggleHidden = { onToggleHidden(child.item.id, !child.item.hidden) },
                            onEditMeta = { onEditMeta(child.item) },
                            onRequestDelete = { onRequestDelete(child.item.id) },
                        )
                    }
                }
            }
            parentNode.children.filter { it.children.isNotEmpty() && it.item.id in expandedIds }.forEach { child ->
                DetailExpandedChildrenBlock(
                    parentNode = child,
                    allPool = allPool,
                    selectedTagIds = selectedTagIds,
                    expandedIds = expandedIds,
                    onToggleExpand = onToggleExpand,
                    onToggleTag = onToggleTag,
                    onAddChild = onAddChild,
                    onToggleHidden = onToggleHidden,
                    onEditMeta = onEditMeta,
                    onRequestDelete = onRequestDelete,
                )
            }
        }
    }
}

@OptIn(ExperimentalFoundationApi::class)
@Composable
private fun DetailPoolTagChip(
    node: TagTreeNode<TagChip>,
    allPool: List<TagChip>,
    selected: Boolean,
    expanded: Boolean,
    onToggleTag: () -> Unit,
    onToggleExpand: () -> Unit,
    onAddChild: () -> Unit,
    onToggleHidden: () -> Unit,
    onEditMeta: () -> Unit,
    onRequestDelete: () -> Unit,
) {
    val chip = node.item
    val hasChildren = node.children.isNotEmpty()
    val depth = remember(chip.id, allPool) {
        tagDepth(chip.id, allPool, TagChip::id, TagChip::parentId)
    }
    var menuOpen by remember { mutableStateOf(false) }

    val background by animateColorAsState(
        targetValue = if (selected) MaterialTheme.colorScheme.primaryContainer
        else MaterialTheme.colorScheme.surfaceContainerLow,
        animationSpec = tween(TAG_SELECTION_TRANSITION_MS),
        label = "tagBackground",
    )
    val foreground by animateColorAsState(
        targetValue = if (selected) MaterialTheme.colorScheme.onPrimaryContainer
        else MaterialTheme.colorScheme.onSurface,
        animationSpec = tween(TAG_SELECTION_TRANSITION_MS),
        label = "tagForeground",
    )

    Box {
        Surface(
            shape = RoundedCornerShape(QimengDimens.RankCardCornerRadius),
            color = background,
            border = BorderStroke(
                QimengDimens.DividerThickness,
                if (selected) MaterialTheme.colorScheme.primary
                else MaterialTheme.colorScheme.outlineVariant,
            ),
            modifier = Modifier.alpha(if (chip.hidden && !selected) HIDDEN_ALPHA else 1f),
        ) {
            Row(
                verticalAlignment = Alignment.CenterVertically,
                modifier = Modifier.heightIn(min = TAG_POOL_CHIP_HEIGHT),
            ) {
                Box(
                    contentAlignment = Alignment.Center,
                    modifier = Modifier
                        .combinedClickable(
                            onClick = onToggleTag,
                            onLongClick = { menuOpen = true },
                        )
                        .padding(
                            start = QimengDimens.SpaceL,
                            end = if (hasChildren) QimengDimens.SpaceXS else QimengDimens.SpaceL,
                            top = QimengDimens.SpaceS,
                            bottom = QimengDimens.SpaceS,
                        ),
                ) {
                    Text(
                        text = if (chip.hidden) "${chip.name} · 隐" else chip.name,
                        style = MaterialTheme.typography.labelLarge.copy(
                            fontSize = TAG_POOL_CHIP_TEXT_SIZE,
                            fontWeight = FontWeight.Medium,
                        ),
                        color = foreground,
                    )
                }
                if (hasChildren) {
                    Box(
                        contentAlignment = Alignment.Center,
                        modifier = Modifier
                            .clickable(onClick = onToggleExpand)
                            .padding(start = QimengDimens.SpaceXXS, end = QimengDimens.SpaceM),
                    ) {
                        Text(
                            text = if (expanded) "${node.descendantCount} ⌃" else "${node.descendantCount} ⌄",
                            fontSize = 11.sp,
                            color = foreground,
                        )
                    }
                }
            }
        }
        DropdownMenu(expanded = menuOpen, onDismissRequest = { menuOpen = false }) {
            if (depth < MAX_TAG_DEPTH) {
                DropdownMenuItem(
                    text = { Text("新建子标签") },
                    onClick = {
                        menuOpen = false
                        onAddChild()
                    },
                )
            }
            DropdownMenuItem(
                text = { Text(if (chip.hidden) "取消隐标签" else "设为隐标签") },
                onClick = {
                    menuOpen = false
                    onToggleHidden()
                },
            )
            DropdownMenuItem(
                text = { Text("改名 / 调整父级") },
                onClick = {
                    menuOpen = false
                    onEditMeta()
                },
            )
            DropdownMenuItem(
                text = { Text("删除标签", color = MaterialTheme.colorScheme.error) },
                onClick = {
                    menuOpen = false
                    onRequestDelete()
                },
            )
        }
    }
}

@Composable
private fun SheetAddTagRow(
    draft: String,
    parentHint: String?,
    onDraftChange: (String) -> Unit,
    onCreateTag: (name: String, onCreated: () -> Unit) -> Unit,
) {
    val addDesc = stringResource(R.string.detail_tag_add_desc)
    Row(
        modifier = Modifier
            .fillMaxWidth()
            .padding(top = TAG_ADD_ROW_TOP_SPACING),
        verticalAlignment = Alignment.CenterVertically,
        horizontalArrangement = Arrangement.spacedBy(TAG_ADD_ROW_SPACING),
    ) {
        QimengCapsuleTextField(
            value = draft,
            onValueChange = onDraftChange,
            placeholder = if (parentHint != null) {
                "在「$parentHint」下新建子标签"
            } else {
                stringResource(R.string.detail_tag_new_placeholder)
            },
            singleLine = true,
            modifier = Modifier.weight(1f),
        )
        Surface(
            onClick = { onCreateTag(draft) { onDraftChange("") } },
            enabled = draft.isNotBlank(),
            shape = RoundedCornerShape(QimengDimens.PillCornerRadius),
            color = MaterialTheme.colorScheme.primary,
            modifier = Modifier
                .width(TAG_ADD_BUTTON_WIDTH)
                .height(QimengDimens.CapsuleFieldHeight)
                .semantics { contentDescription = addDesc },
        ) {
            Box(contentAlignment = Alignment.Center) {
                Text(
                    text = stringResource(R.string.detail_tag_create),
                    style = MaterialTheme.typography.labelLarge,
                    color = MaterialTheme.colorScheme.onPrimary,
                )
            }
        }
    }
}

@OptIn(ExperimentalMaterial3ExpressiveApi::class)
@Composable
private fun SheetFooterButtons(
    savingTags: Boolean,
    onSave: () -> Unit,
    onDismiss: () -> Unit,
) {
    Row(
        modifier = Modifier
            .fillMaxWidth()
            .padding(top = TAG_FOOTER_TOP_SPACING),
        horizontalArrangement = Arrangement.End,
        verticalAlignment = Alignment.CenterVertically,
    ) {
        TextButton(onClick = onDismiss, enabled = !savingTags) {
            Text(text = stringResource(R.string.detail_cancel))
        }
        Spacer(modifier = Modifier.width(QimengDimens.SpaceS))
        Button(onClick = onSave, enabled = !savingTags, colors = qimengFilledButtonColors()) {
            if (savingTags) {
                LoadingIndicator(modifier = Modifier.size(TAG_SAVE_PROGRESS_SIZE))
                Spacer(modifier = Modifier.width(QimengDimens.SpaceS))
            }
            Text(text = stringResource(R.string.detail_save))
        }
    }
}

@Composable
private fun SheetTagSection(title: String, content: @Composable () -> Unit) {
    Column {
        Text(
            text = title,
            style = MaterialTheme.typography.titleSmall.copy(
                fontSize = TAG_SECTION_TITLE_TEXT_SIZE,
                fontWeight = FontWeight.Normal,
            ),
            color = MaterialTheme.colorScheme.onSurfaceVariant,
            modifier = Modifier.padding(vertical = QimengDimens.SpaceS),
        )
        content()
    }
}

@Composable
private fun SheetEmptyHint() {
    Text(
        text = stringResource(R.string.detail_tag_empty),
        style = MaterialTheme.typography.titleSmall.copy(
            fontSize = TAG_SECTION_TITLE_TEXT_SIZE,
            fontWeight = FontWeight.Normal,
        ),
        color = MaterialTheme.colorScheme.onSurfaceVariant,
        modifier = Modifier.padding(top = QimengDimens.SpaceS),
    )
}
