package media.qimeng.app.feature.detail

import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.AlertDialog
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.RadioButton
import androidx.compose.material3.Surface
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import media.qimeng.app.core.model.TagChip
import media.qimeng.app.core.model.validParentCandidates
import media.qimeng.app.core.ui.component.QimengCapsuleTextField
import media.qimeng.app.core.ui.theme.QimengDimens

/**
 * 详情标签改名与调整父级对话框（遵循最大 3 级与防成环纯函数校验，支持显式升级顶级）。
 */
@Composable
internal fun EditTagMetaDialog(
    target: TagChip,
    pool: List<TagChip>,
    onConfirm: (name: String, parentId: String?, clearParent: Boolean) -> Unit,
    onDismiss: () -> Unit,
) {
    var name by remember(target.id) { mutableStateOf(target.name) }
    var selectedParentId by remember(target.id) { mutableStateOf(target.parentId) }
    val candidates = remember(pool, target.id) {
        validParentCandidates(
            scopeTags = pool,
            editingTagId = target.id,
            idOf = TagChip::id,
            nameOf = TagChip::name,
            parentIdOf = TagChip::parentId,
        )
    }

    AlertDialog(
        onDismissRequest = onDismiss,
        title = { Text(text = "编辑标签") },
        text = {
            Column(verticalArrangement = Arrangement.spacedBy(QimengDimens.SpaceM)) {
                QimengCapsuleTextField(
                    value = name,
                    onValueChange = { name = it },
                    placeholder = "标签名称",
                    singleLine = true,
                    modifier = Modifier.fillMaxWidth(),
                )
                Text(
                    text = "所属父级（最多 3 级）",
                    style = MaterialTheme.typography.labelMedium,
                    color = MaterialTheme.colorScheme.onSurfaceVariant,
                )
                Column(
                    modifier = Modifier
                        .fillMaxWidth()
                        .heightIn(max = 220.dp)
                        .verticalScroll(rememberScrollState()),
                    verticalArrangement = Arrangement.spacedBy(QimengDimens.SpaceXXS),
                ) {
                    ParentOptionRow(
                        label = "无（顶级标签）",
                        selected = selectedParentId == null,
                        indentLevel = 0,
                        onClick = { selectedParentId = null },
                    )
                    candidates.forEach { (candidate, depth) ->
                        ParentOptionRow(
                            label = if (candidate.hidden) "${candidate.name} · 隐" else candidate.name,
                            selected = selectedParentId == candidate.id,
                            indentLevel = (depth - 1).coerceAtLeast(0),
                            onClick = { selectedParentId = candidate.id },
                        )
                    }
                }
            }
        },
        confirmButton = {
            TextButton(
                onClick = {
                    val trimmed = name.trim()
                    if (trimmed.isNotEmpty()) {
                        onConfirm(
                            trimmed,
                            selectedParentId,
                            selectedParentId == null && target.parentId != null,
                        )
                    }
                },
                enabled = name.isNotBlank(),
            ) {
                Text(text = "保存")
            }
        },
        dismissButton = {
            TextButton(onClick = onDismiss) {
                Text(text = "取消")
            }
        },
    )
}

@Composable
private fun ParentOptionRow(
    label: String,
    selected: Boolean,
    indentLevel: Int,
    onClick: () -> Unit,
) {
    Surface(
        shape = RoundedCornerShape(8.dp),
        color = if (selected) MaterialTheme.colorScheme.primaryContainer
        else MaterialTheme.colorScheme.surfaceContainerLow,
        modifier = Modifier
            .fillMaxWidth()
            .clickable(onClick = onClick),
    ) {
        Row(
            verticalAlignment = Alignment.CenterVertically,
            modifier = Modifier.padding(
                start = (indentLevel * 14).dp + 6.dp,
                end = 10.dp,
                top = 2.dp,
                bottom = 2.dp,
            ),
        ) {
            RadioButton(selected = selected, onClick = onClick)
            Text(
                text = if (indentLevel > 0) "└ $label" else label,
                fontSize = 13.sp,
                color = if (selected) MaterialTheme.colorScheme.onPrimaryContainer
                else MaterialTheme.colorScheme.onSurface,
            )
        }
    }
}
