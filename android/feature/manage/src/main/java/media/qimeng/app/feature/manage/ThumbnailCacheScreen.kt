package media.qimeng.app.feature.manage

import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.FlowRow
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.LinearProgressIndicator
import androidx.compose.material3.MaterialTheme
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
import androidx.hilt.navigation.compose.hiltViewModel
import androidx.lifecycle.compose.collectAsStateWithLifecycle
import media.qimeng.app.core.data.prefetch.PrefetchUiState
import media.qimeng.app.core.model.DiskCacheQuota
import media.qimeng.app.core.model.OriginalDiskCacheQuota
import media.qimeng.app.core.ui.component.QimengPageIntro
import media.qimeng.app.core.ui.component.QimengSegPill
import media.qimeng.app.core.ui.component.QimengSettingsCard
import media.qimeng.app.core.ui.component.QimengTopBar
import media.qimeng.app.core.ui.component.formatBytesHumanReadable
import media.qimeng.app.core.ui.theme.QimengDimens
import media.qimeng.app.core.ui.theme.softDaylightBackground

private const val SCREEN_TITLE = "缓存管理"
private const val CACHE_SECTION = "本机缩略图缓存"
private const val CACHE_CLEAR = "清空缩略图缓存"
private const val ORIGINAL_CACHE_SECTION = "本机原图临时缓存"
private const val ORIGINAL_CACHE_CLEAR = "清空原图缓存"
private const val ROW_FILE_COUNT = "文件数"
private const val ROW_OCCUPIED = "实际占用"
private const val ROW_QUOTA_LIMIT = "容量上限"
private const val VALUE_UNKNOWN = "—"
private const val FILE_COUNT_TEMPLATE = "%d 个"
private const val CLEARING = "清空中…"
private const val RESTART_TO_APPLY_HINT = "新容量上限已保存，重启应用后生效"
private const val ORIGINAL_DISABLED_PENDING_HINT = "已停止写入新原图缓存；可点击下方清空释放空间，重启后完全生效"
private const val ORIGINAL_DISABLED_HINT = "当前已关闭原图落盘缓存，详情原图仅驻留内存"
private const val CACHE_SECTION_SUBTITLE =
    "连接服务端时缓存到本机的缩略图（独立目录保留存量）。文件数为落盘数据文件数；清空不影响媒体原件。"
private const val ORIGINAL_CACHE_SUBTITLE =
    "仅临时缓存详情页浏览与预载的图片/动图原件，采用独立 LRU 目录不挤占缩略图；视频原件绝不落盘。"

private const val PREFETCH_SECTION = "自动预取"
private const val PREFETCH_IDLE_HINT = "登录后自动预取全库缩略图，之后浏览直接读本地缓存"
private const val PREFETCH_RUNNING_TEMPLATE = "已缓存 %1\$d / %2\$d（%3\$d%%）"
private const val PREFETCH_WAITING_HINT = "当前为计费网络，已暂停；切换到非计费网络后自动继续"
private const val PREFETCH_DONE_TEMPLATE = "本轮完成，已缓存 %d / %d"
private const val PREFETCH_DONE_EMPTY = "本轮完成：暂无可预取的缩略图"
private const val PREFETCH_SKIPPED_HINT = "缓存已是最新，本轮无需同步"

private val ScreenContentPadding = 16.dp
private val ScreenBottomSpacing = 24.dp
private val RowInnerSpacing = 8.dp
private val CardInnerPadding = 12.dp
private val QuotaPillSpacing = 6.dp

/**
 * 缓存管理页（D-04 + P5-6）：缩略图缓存池与独立原图临时 LRU 盘池的占用统计、档位切换、自动预取进度与清空。
 */
@Composable
fun ThumbnailCacheScreen(
    onBack: () -> Unit,
    modifier: Modifier = Modifier,
    viewModel: ThumbnailCacheViewModel = hiltViewModel(),
) {
    val state by viewModel.uiState.collectAsStateWithLifecycle()
    val prefetchState by viewModel.prefetchState.collectAsStateWithLifecycle()

    Column(modifier = modifier.fillMaxSize().softDaylightBackground()) {
        QimengTopBar(title = SCREEN_TITLE, onBack = onBack)

        Column(
            modifier = Modifier
                .fillMaxSize()
                .verticalScroll(rememberScrollState())
                .padding(horizontal = ScreenContentPadding),
            verticalArrangement = Arrangement.spacedBy(QimengDimens.SpaceL),
        ) {
            QimengPageIntro("管理本机缩略图与详情原图临时缓存，清理缓存不会删除媒体原件。")
            ThumbnailCacheCard(
                state = state,
                prefetchState = prefetchState,
                onSelectQuota = viewModel::setDiskQuota,
                onClear = viewModel::clearCache,
            )
            OriginalCacheCard(
                state = state,
                onSelectQuota = viewModel::setOriginalQuota,
                onClear = viewModel::clearOriginalCache,
            )
            Spacer(modifier = Modifier.height(ScreenBottomSpacing))
        }
    }
}

@Composable
private fun CacheInfoRow(label: String, value: String, modifier: Modifier = Modifier) {
    Row(modifier = modifier.fillMaxWidth(), verticalAlignment = Alignment.CenterVertically) {
        Text(text = label, style = MaterialTheme.typography.bodyMedium, modifier = Modifier.weight(1f))
        Text(
            text = value,
            style = MaterialTheme.typography.bodyMedium,
            color = MaterialTheme.colorScheme.onSurfaceVariant,
        )
    }
}

private fun countValue(count: Int?): String =
    if (count == null) VALUE_UNKNOWN else FILE_COUNT_TEMPLATE.format(count)

private fun occupiedValue(bytes: Long?): String =
    bytes?.let(::formatBytesHumanReadable) ?: VALUE_UNKNOWN

@Composable
private fun ThumbnailCacheCard(
    state: ThumbnailCacheUiState,
    prefetchState: PrefetchUiState,
    onSelectQuota: (DiskCacheQuota) -> Unit,
    onClear: () -> Unit,
    modifier: Modifier = Modifier,
) {
    var clearing by remember { mutableStateOf(false) }
    QimengSettingsCard(modifier = modifier.fillMaxWidth()) {
        Column(
            modifier = Modifier
                .fillMaxWidth()
                .padding(CardInnerPadding),
            verticalArrangement = Arrangement.spacedBy(RowInnerSpacing),
        ) {
            Text(text = CACHE_SECTION, style = MaterialTheme.typography.titleSmall)

            CacheInfoRow(label = ROW_FILE_COUNT, value = countValue(state.fileCount))
            CacheInfoRow(label = ROW_OCCUPIED, value = occupiedValue(state.sizeBytes))
            CacheInfoRow(label = ROW_QUOTA_LIMIT, value = state.diskQuota.label)

            FlowRow(
                modifier = Modifier.fillMaxWidth(),
                horizontalArrangement = Arrangement.spacedBy(QuotaPillSpacing),
                verticalArrangement = Arrangement.spacedBy(QuotaPillSpacing),
            ) {
                DiskCacheQuota.entries.forEach { quota ->
                    QimengSegPill(
                        text = quota.label,
                        selected = quota == state.diskQuota,
                        onClick = { onSelectQuota(quota) },
                    )
                }
            }
            if (state.diskQuotaPendingRestart) {
                Text(
                    text = RESTART_TO_APPLY_HINT,
                    style = MaterialTheme.typography.bodySmall,
                    color = MaterialTheme.colorScheme.primary,
                )
            }

            Text(text = PREFETCH_SECTION, style = MaterialTheme.typography.titleSmall)
            Text(
                text = prefetchStatusText(prefetchState),
                style = MaterialTheme.typography.bodyMedium,
                color = if (prefetchState is PrefetchUiState.Failed) {
                    MaterialTheme.colorScheme.error
                } else {
                    MaterialTheme.colorScheme.onSurfaceVariant
                },
            )
            val running = prefetchState as? PrefetchUiState.Running
            if (running != null && running.total > 0) {
                LinearProgressIndicator(
                    progress = { running.done.toFloat() / running.total },
                    modifier = Modifier.fillMaxWidth(),
                )
            }

            TextButton(onClick = {
                clearing = true
                onClear()
                clearing = false
            }) { Text(text = if (clearing) CLEARING else CACHE_CLEAR) }

            Text(
                text = CACHE_SECTION_SUBTITLE,
                style = MaterialTheme.typography.bodySmall,
                color = MaterialTheme.colorScheme.onSurfaceVariant,
            )
        }
    }
}

@Composable
private fun OriginalCacheCard(
    state: ThumbnailCacheUiState,
    onSelectQuota: (OriginalDiskCacheQuota) -> Unit,
    onClear: () -> Unit,
    modifier: Modifier = Modifier,
) {
    var clearing by remember { mutableStateOf(false) }
    QimengSettingsCard(modifier = modifier.fillMaxWidth()) {
        Column(
            modifier = Modifier
                .fillMaxWidth()
                .padding(CardInnerPadding),
            verticalArrangement = Arrangement.spacedBy(RowInnerSpacing),
        ) {
            Text(text = ORIGINAL_CACHE_SECTION, style = MaterialTheme.typography.titleSmall)

            CacheInfoRow(label = ROW_FILE_COUNT, value = countValue(state.originalFileCount))
            CacheInfoRow(label = ROW_OCCUPIED, value = occupiedValue(state.originalSizeBytes))
            CacheInfoRow(label = ROW_QUOTA_LIMIT, value = state.originalQuota.label)

            FlowRow(
                modifier = Modifier.fillMaxWidth(),
                horizontalArrangement = Arrangement.spacedBy(QuotaPillSpacing),
                verticalArrangement = Arrangement.spacedBy(QuotaPillSpacing),
            ) {
                OriginalDiskCacheQuota.entries.forEach { quota ->
                    QimengSegPill(
                        text = quota.label,
                        selected = quota == state.originalQuota,
                        onClick = { onSelectQuota(quota) },
                    )
                }
            }
            when {
                state.originalQuotaPendingRestart && state.originalQuota == OriginalDiskCacheQuota.OFF -> {
                    Text(
                        text = ORIGINAL_DISABLED_PENDING_HINT,
                        style = MaterialTheme.typography.bodySmall,
                        color = MaterialTheme.colorScheme.primary,
                    )
                }
                state.originalQuotaPendingRestart -> {
                    Text(
                        text = RESTART_TO_APPLY_HINT,
                        style = MaterialTheme.typography.bodySmall,
                        color = MaterialTheme.colorScheme.primary,
                    )
                }
                state.originalQuota == OriginalDiskCacheQuota.OFF -> {
                    Text(
                        text = ORIGINAL_DISABLED_HINT,
                        style = MaterialTheme.typography.bodySmall,
                        color = MaterialTheme.colorScheme.onSurfaceVariant,
                    )
                }
            }

            TextButton(onClick = {
                clearing = true
                onClear()
                clearing = false
            }) { Text(text = if (clearing) CLEARING else ORIGINAL_CACHE_CLEAR) }

            Text(
                text = ORIGINAL_CACHE_SUBTITLE,
                style = MaterialTheme.typography.bodySmall,
                color = MaterialTheme.colorScheme.onSurfaceVariant,
            )
        }
    }
}

private fun prefetchStatusText(state: PrefetchUiState): String = when (state) {
    PrefetchUiState.Idle -> PREFETCH_IDLE_HINT
    is PrefetchUiState.Running -> {
        val percent = if (state.total > 0) state.done * 100 / state.total else 0
        PREFETCH_RUNNING_TEMPLATE.format(state.done, state.total, percent)
    }
    PrefetchUiState.WaitingNetwork -> PREFETCH_WAITING_HINT
    is PrefetchUiState.Done ->
        if (state.total > 0) PREFETCH_DONE_TEMPLATE.format(state.done, state.total) else PREFETCH_DONE_EMPTY
    PrefetchUiState.Skipped -> PREFETCH_SKIPPED_HINT
    is PrefetchUiState.Failed -> state.reason
}
