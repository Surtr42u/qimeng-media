package media.qimeng.app.core.ui.component

import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.material3.AlertDialog
import androidx.compose.material3.Button
import androidx.compose.material3.ButtonDefaults
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.OutlinedButton
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Modifier
import media.qimeng.app.core.model.PendingTagDelete
import media.qimeng.app.core.model.TagDeleteChildPolicy
import media.qimeng.app.core.ui.theme.QimengDimens

/**
 * 删除含子标签的父标签时的 3 选 1 引导对话框（筛选面板与详情标签弹层共用单源，ADR-0060）：
 * 1. 转为隐标签继续使用（推荐，调用 PATCH hidden=true）；
 * 2. 仅删父标签，子标签升级为上一级/顶级（`childPolicy=promote`）；
 * 3. 连同全部子孙标签一并删除（展示受影响文件数并要求二次确认，`childPolicy=cascade`）。
 */
@Composable
fun QimengTagDeleteChoicesDialog(
    pending: PendingTagDelete,
    onHideInstead: () -> Unit,
    onDeleteWithPolicy: (TagDeleteChildPolicy) -> Unit,
    onDismiss: () -> Unit,
) {
    var confirmingCascade by remember(pending.tagId) { mutableStateOf(false) }
    if (confirmingCascade) {
        AlertDialog(
            onDismissRequest = onDismiss,
            title = { Text(text = "确认连同子孙删除「${pending.tagName}」？") },
            text = {
                Text(
                    text = "将永久删除「${pending.tagName}」及其 ${pending.childCount} 个子标签，" +
                        "并移除 ${pending.affectedAssetCount} 个文件的相关标签关联（不会删除任何媒体文件）。",
                )
            },
            confirmButton = {
                TextButton(
                    onClick = { onDeleteWithPolicy(TagDeleteChildPolicy.CASCADE) },
                    colors = ButtonDefaults.textButtonColors(contentColor = MaterialTheme.colorScheme.error),
                ) {
                    Text(text = "确认删除")
                }
            },
            dismissButton = {
                TextButton(onClick = { confirmingCascade = false }) {
                    Text(text = "返回选择")
                }
            },
        )
    } else {
        AlertDialog(
            onDismissRequest = onDismiss,
            title = { Text(text = "删除父标签「${pending.tagName}」？") },
            text = {
                Column(verticalArrangement = Arrangement.spacedBy(QimengDimens.SpaceS)) {
                    Text(
                        text = "该标签下有 ${pending.childCount} 个子标签，连同子孙共关联 ${pending.affectedAssetCount} 个文件。请选择处理方式：",
                        style = MaterialTheme.typography.bodyMedium,
                    )
                    Button(
                        onClick = onHideInstead,
                        modifier = Modifier.fillMaxWidth(),
                    ) {
                        Text(text = "转为隐标签继续使用（推荐）")
                    }
                    OutlinedButton(
                        onClick = { onDeleteWithPolicy(TagDeleteChildPolicy.PROMOTE) },
                        modifier = Modifier.fillMaxWidth(),
                    ) {
                        Text(text = "仅删父标签，子标签升级")
                    }
                    OutlinedButton(
                        onClick = { confirmingCascade = true },
                        colors = ButtonDefaults.outlinedButtonColors(contentColor = MaterialTheme.colorScheme.error),
                        modifier = Modifier.fillMaxWidth(),
                    ) {
                        Text(text = "连同全部子孙标签删除")
                    }
                }
            },
            confirmButton = {},
            dismissButton = {
                TextButton(onClick = onDismiss) {
                    Text(text = "取消")
                }
            },
        )
    }
}
