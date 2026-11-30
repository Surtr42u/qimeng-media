package media.qimeng.app.feature.manage

import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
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
import media.qimeng.app.core.ui.component.QimengPageIntro
import media.qimeng.app.core.ui.component.QimengSettingsCard
import media.qimeng.app.core.ui.component.QimengTopBar
import media.qimeng.app.core.ui.component.formatBytesHumanReadable
import media.qimeng.app.core.ui.theme.QimengDimens
import media.qimeng.app.core.ui.theme.softDaylightBackground

private const val SCREEN_TITLE = "缩略图缓存"
private const val CACHE_SECTION = "本机缩略图缓存"
private const val CACHE_CLEAR = "清空缩略图缓存"
private const val ROW_FILE_COUNT = "文件数"
private const val ROW_OCCUPIED = "实际占用"
private const val VALUE_UNKNOWN = "—"
private const val FILE_COUNT_TEMPLATE = "%d 个"
private const val CLEARING = "清空中…"
private const val CACHE_SECTION_SUBTITLE =
    "连接服务端时缓存到本机的缩略图。文件数为落盘数据文件数（同一资产多档尺寸各计一份）；清空不影响媒体原件。"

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

/**
 * 缩略图缓存页（D-04 收口为单一磁盘缓存卡）：文件数 + 实际占用 + 自动预取状态 + 清空按钮。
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
            QimengPageIntro("管理本机缩略图磁盘缓存。清理缩略图缓存不会删除媒体原件。")
            ThumbnailCacheCard(
                state = state,
                prefetchState = prefetchState,
                onClear = viewModel::clearCache,
            )
            Spacer(modifier = Modifier.height(ScreenBottomSpacing))
        }
    }
}

@Composable
private fun cacheInfoRow(label: String, value: String, modifier: Modifier = Modifier) {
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

            cacheInfoRow(label = ROW_FILE_COUNT, value = countValue(state.fileCount))
            cacheInfoRow(label = ROW_OCCUPIED, value = occupiedValue(state.sizeBytes))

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
