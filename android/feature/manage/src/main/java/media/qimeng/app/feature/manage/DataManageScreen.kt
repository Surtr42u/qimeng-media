package media.qimeng.app.feature.manage

import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.unit.dp
import androidx.hilt.navigation.compose.hiltViewModel
import androidx.lifecycle.Lifecycle
import androidx.lifecycle.compose.LifecycleEventEffect
import androidx.lifecycle.compose.collectAsStateWithLifecycle
import media.qimeng.app.core.ui.component.QimengPageIntro
import media.qimeng.app.core.ui.component.QimengSettingsCard
import media.qimeng.app.core.ui.component.QimengSettingsGroup
import media.qimeng.app.core.ui.component.QimengSettingsRow
import media.qimeng.app.core.ui.component.QimengTopBar
import media.qimeng.app.core.ui.icon.ArchiveBoxIcon
import media.qimeng.app.core.ui.icon.CloudUploadIcon
import media.qimeng.app.core.ui.icon.FolderManagedIcon
import media.qimeng.app.core.ui.icon.StorageCacheIcon
import media.qimeng.app.core.ui.icon.TxtImportFileIcon
import media.qimeng.app.core.ui.icon.VocabularyBookIcon
import media.qimeng.app.core.ui.theme.QimengDimens
import media.qimeng.app.core.ui.theme.softDaylightBackground

private const val SYNC_PENDING_TEMPLATE = "待上传 %d 条"
private const val SYNC_PENDING_UNKNOWN = "待上传 —"
private const val SYNC_SUBTITLE_SUFFIX = "断网先存本机，联网自动补传"

/** 数据管理工作区：按入库、词表/作者关联、缓存与离线事件同步分组组织入口。 */
@Composable
fun DataManageScreen(
    onBack: () -> Unit,
    onOpenUpload: () -> Unit,
    onOpenLibraryManage: () -> Unit,
    onOpenArchiveSettings: () -> Unit,
    onOpenAuthorTxtImport: () -> Unit,
    onOpenThumbCache: () -> Unit,
    onOpenVocabularyEdit: () -> Unit,
    modifier: Modifier = Modifier,
    eventSyncViewModel: ViewEventSyncViewModel = hiltViewModel(),
) {
    val syncState by eventSyncViewModel.uiState.collectAsStateWithLifecycle()
    LifecycleEventEffect(Lifecycle.Event.ON_RESUME) { eventSyncViewModel.refreshPendingCount() }

    Column(modifier = modifier.fillMaxSize().softDaylightBackground()) {
        QimengTopBar(title = "数据管理", onBack = onBack)
        Column(
            modifier = Modifier.fillMaxSize().verticalScroll(rememberScrollState())
                .padding(horizontal = QimengDimens.ScreenPaddingHorizontal)
                .padding(bottom = QimengDimens.EmptyStateVerticalPadding),
            verticalArrangement = Arrangement.spacedBy(QimengDimens.SpaceM),
        ) {
            QimengPageIntro("从添加作品到整理、词表维护和缓存管理，照顾好你的媒体库。")
            syncState.eventSyncNote?.let { message ->
                StatusMessageCard(
                    text = message,
                    container = MaterialTheme.colorScheme.tertiaryContainer,
                    onDismiss = eventSyncViewModel::dismissEventSyncNote,
                )
            }
            QimengSettingsGroup("入库与整理") {
                QimengSettingsRow(CloudUploadIcon, "上传文件", "从系统文件中选择图片和视频", onOpenUpload)
                QimengSettingsRow(FolderManagedIcon, "库管理", "注册目录、扫描内容与管理媒体库", onOpenLibraryManage)
                QimengSettingsRow(ArchiveBoxIcon, "上传归档文件夹", "设置上传后原件的归档与按库上传目录", onOpenArchiveSettings)
            }
            QimengSettingsGroup("词表与关联") {
                QimengSettingsRow(TxtImportFileIcon, "作者 TXT 导入", "导入作者清单、重建关联与镜像配置", onOpenAuthorTxtImport)
                QimengSettingsRow(VocabularyBookIcon, "词表维护", "编辑服务端出处、角色与停用词", onOpenVocabularyEdit)
            }
            QimengSettingsGroup("缓存与同步") {
                QimengSettingsRow(StorageCacheIcon, "缓存管理", "调整缩略图与原图缓存上限，查看预取状态", onOpenThumbCache)
            }
            OfflineEventSyncCard(
                pendingEvents = syncState.pendingEvents,
                syncing = syncState.eventSyncing,
                onSync = eventSyncViewModel::syncEventsNow,
            )
        }
    }
}

@Composable
private fun OfflineEventSyncCard(
    pendingEvents: Int?,
    syncing: Boolean,
    onSync: () -> Unit,
) {
    val pendingLabel = if (pendingEvents == null) SYNC_PENDING_UNKNOWN else SYNC_PENDING_TEMPLATE.format(pendingEvents)
    QimengSettingsCard {
        Column(Modifier.padding(16.dp), verticalArrangement = Arrangement.spacedBy(6.dp)) {
            Text("同步浏览数据", style = MaterialTheme.typography.titleSmall)
            Text(
                text = "$pendingLabel · $SYNC_SUBTITLE_SUFFIX",
                style = MaterialTheme.typography.bodySmall,
                color = MaterialTheme.colorScheme.onSurfaceVariant,
            )
            Row(Modifier.align(Alignment.End)) {
                TextButton(enabled = !syncing, onClick = onSync) {
                    Text(if (syncing) "同步中…" else "立即同步")
                }
            }
        }
    }
}
