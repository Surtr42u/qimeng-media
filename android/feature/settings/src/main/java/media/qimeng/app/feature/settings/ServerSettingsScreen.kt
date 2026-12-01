package media.qimeng.app.feature.settings

import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.imePadding
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.text.KeyboardActions
import androidx.compose.foundation.text.KeyboardOptions
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.Button
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.OutlinedButton
import androidx.compose.material3.Surface
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.ui.Modifier
import androidx.compose.ui.text.input.ImeAction
import androidx.compose.ui.text.input.KeyboardType
import androidx.compose.ui.unit.dp
import androidx.hilt.navigation.compose.hiltViewModel
import androidx.lifecycle.compose.collectAsStateWithLifecycle
import media.qimeng.app.core.ui.component.QimengCapsuleTextField
import media.qimeng.app.core.ui.component.QimengPageIntro
import media.qimeng.app.core.ui.component.QimengTopBar
import media.qimeng.app.core.ui.theme.QimengDimens
import media.qimeng.app.core.ui.theme.softDaylightBackground
import media.qimeng.app.core.ui.theme.softDaylightShadow

private const val TITLE_SERVER = "服务器"
private const val SECTION_SERVER_URL = "服务器地址"
private const val SECTION_FALLBACK_URL = "备用地址（Tailscale / 远程隧道）"
private const val PLACEHOLDER_SERVER_URL = "输入新的服务器地址"
private const val PLACEHOLDER_FALLBACK_URL = "输入 Tailscale 或远程隧道地址"
private const val BUTTON_SAVE_AND_RELOGIN = "保存并重新登录"
private const val BUTTON_SAVE_FALLBACK = "校验并保存备用地址"
private const val BUTTON_SAVING_FALLBACK = "正在核验服务端身份..."
private const val BUTTON_CLEAR_FALLBACK = "清除备用地址"
private const val ERROR_INVALID_URL = "服务器地址格式不正确，请检查后重试"
private const val HINT_RELOGIN =
    "媒体库与账号都归这台服务端管；更换地址会退出当前登录，保存后在新地址上重新登录"
private const val HINT_URL_MEMORY =
    "保存后回到登录页确认；登录成功会自动记住最近 5 个服务器地址，下次免填"
private const val HINT_FALLBACK_SECURITY =
    "切换移动网络或局域网不可达时，先匿名核对服务端实例身份一致后再无感切网，不向陌生地址发送凭据"

/**
 * 服务器设置子页：当前地址展示 + 备用地址（Tailscale/远程隧道）核验配置 + 更换服务器地址并重新登录 + 重新寻找局域网影库。
 * 业务全走 [ServerSettingsViewModel]，UI 不直调 API。
 */
@Composable
fun ServerSettingsScreen(
    onBack: () -> Unit,
    viewModel: ServerSettingsViewModel = hiltViewModel(),
) {
    val state by viewModel.uiState.collectAsStateWithLifecycle()

    LaunchedEffect(viewModel) {
        viewModel.events.collect { event ->
            when (event) {
                ServerSettingsEvent.LoggedOut -> onBack()
            }
        }
    }

    Column(modifier = Modifier.fillMaxSize().softDaylightBackground()) {
        QimengTopBar(title = TITLE_SERVER, onBack = onBack)
        Column(
            modifier = Modifier
                .fillMaxSize()
                .verticalScroll(rememberScrollState())
                .padding(horizontal = QimengDimens.ScreenPaddingHorizontal)
                .imePadding(),
        ) {
            QimengPageIntro("当前连接远端服务器，可配置同实例备用地址自动切网，或更换地址与重新寻找局域网影库。")
            Button(
                onClick = viewModel::switchToNasDiscovery,
                enabled = !state.isSaving && !state.isSavingFallback,
                modifier = Modifier.fillMaxWidth().padding(bottom = QimengDimens.SpaceL),
            ) {
                Text("重新寻找局域网影库")
            }
            FallbackServerCard(
                savedFallbackUrl = state.savedFallbackUrl,
                fallbackUrlInput = state.fallbackUrlInput,
                saving = state.isSavingFallback,
                disabled = state.isSaving,
                feedback = state.fallbackFeedback,
                onUrlChange = viewModel::onFallbackUrlChange,
                onSave = viewModel::saveFallbackUrl,
                onClear = viewModel::clearFallbackUrl,
                modifier = Modifier.padding(bottom = QimengDimens.SpaceL),
            )
            ServerUrlEditCard(
                currentUrl = state.currentUrl,
                primaryUrl = state.primaryUrl,
                isUsingFallback = state.isUsingFallback,
                urlInput = state.urlInput,
                saving = state.isSaving || state.isSavingFallback,
                invalid = state.urlInvalid,
                onUrlChange = viewModel::onUrlChange,
                onSave = viewModel::saveAndRelogin,
                modifier = Modifier.padding(bottom = QimengDimens.SpaceL),
            )
            Text(
                text = HINT_RELOGIN,
                style = MaterialTheme.typography.labelSmall,
                color = MaterialTheme.colorScheme.onSurfaceVariant,
                modifier = Modifier.padding(bottom = QimengDimens.SpaceL),
            )
        }
    }
}

/**
 * 备用服务器地址卡（Phase 3 D-07）：保存前经匿名 `/api/v1/instance` 校验实例 UUID 一致。
 */
@Composable
private fun FallbackServerCard(
    savedFallbackUrl: String,
    fallbackUrlInput: String,
    saving: Boolean,
    disabled: Boolean,
    feedback: FallbackSaveFeedback?,
    onUrlChange: (String) -> Unit,
    onSave: () -> Unit,
    onClear: () -> Unit,
    modifier: Modifier = Modifier,
) {
    Surface(
        color = MaterialTheme.colorScheme.surface,
        shape = RoundedCornerShape(QimengDimens.CardCornerRadius),
        modifier = modifier.fillMaxWidth().softDaylightShadow(),
    ) {
        Column(
            modifier = Modifier.padding(horizontal = 16.dp, vertical = 12.dp),
            verticalArrangement = Arrangement.spacedBy(8.dp),
        ) {
            Text(text = SECTION_FALLBACK_URL, style = MaterialTheme.typography.titleSmall)
            Text(
                text = savedFallbackUrl.ifBlank { "未设置" },
                style = MaterialTheme.typography.bodyMedium,
                color = if (savedFallbackUrl.isNotBlank()) {
                    MaterialTheme.colorScheme.primary
                } else {
                    MaterialTheme.colorScheme.onSurfaceVariant
                },
            )
            QimengCapsuleTextField(
                value = fallbackUrlInput,
                onValueChange = onUrlChange,
                placeholder = PLACEHOLDER_FALLBACK_URL,
                singleLine = true,
                enabled = !saving && !disabled,
                keyboardOptions = KeyboardOptions(keyboardType = KeyboardType.Uri, imeAction = ImeAction.Done),
                keyboardActions = KeyboardActions(onDone = { onSave() }),
                modifier = Modifier.fillMaxWidth(),
            )
            Text(
                text = HINT_FALLBACK_SECURITY,
                style = MaterialTheme.typography.labelSmall,
                color = MaterialTheme.colorScheme.onSurfaceVariant,
            )
            feedback?.let { status ->
                val isError = status != FallbackSaveFeedback.Saved && status != FallbackSaveFeedback.Cleared
                Text(
                    text = fallbackFeedbackText(status),
                    style = MaterialTheme.typography.labelSmall,
                    color = if (isError) MaterialTheme.colorScheme.error else MaterialTheme.colorScheme.primary,
                )
            }
            Button(
                onClick = onSave,
                enabled = !saving && !disabled,
                modifier = Modifier.fillMaxWidth(),
            ) {
                Text(text = if (saving) BUTTON_SAVING_FALLBACK else BUTTON_SAVE_FALLBACK)
            }
            if (savedFallbackUrl.isNotBlank()) {
                OutlinedButton(
                    onClick = onClear,
                    enabled = !saving && !disabled,
                    modifier = Modifier.fillMaxWidth(),
                ) {
                    Text(text = BUTTON_CLEAR_FALLBACK)
                }
            }
        }
    }
}

private fun fallbackFeedbackText(feedback: FallbackSaveFeedback): String = when (feedback) {
    FallbackSaveFeedback.Saved -> "备用地址已通过实例身份校验并保存"
    FallbackSaveFeedback.Cleared -> "已清除备用地址"
    FallbackSaveFeedback.InvalidAddress -> "备用地址格式不正确，请检查后重试"
    FallbackSaveFeedback.SameAsPrimary -> "备用地址不能与主服务器地址相同"
    FallbackSaveFeedback.Unreachable -> "无法连接该备用地址或服务端未升级，请检查网络与地址"
    FallbackSaveFeedback.InstanceMismatch -> "该地址属于另一台影库实例，为保护登录凭据已拒绝绑定"
    FallbackSaveFeedback.CurrentInstanceUnbound -> "当前主服务器未提供实例身份或暂不可达，无法验证备用地址归属"
}

/**
 * 服务器地址卡：当前地址展示 + 新地址输入 +「保存并重新登录」。
 * 校验在 ViewModel（ServerAddress.normalize），这里只回显错误态。
 */
@Composable
private fun ServerUrlEditCard(
    currentUrl: String,
    primaryUrl: String,
    isUsingFallback: Boolean,
    urlInput: String,
    saving: Boolean,
    invalid: Boolean,
    onUrlChange: (String) -> Unit,
    onSave: () -> Unit,
    modifier: Modifier = Modifier,
) {
    Surface(
        color = MaterialTheme.colorScheme.surface,
        shape = RoundedCornerShape(QimengDimens.CardCornerRadius),
        modifier = modifier.fillMaxWidth().softDaylightShadow(),
    ) {
        Column(
            modifier = Modifier.padding(horizontal = 16.dp, vertical = 12.dp),
            verticalArrangement = Arrangement.spacedBy(8.dp),
        ) {
            Text(text = SECTION_SERVER_URL, style = MaterialTheme.typography.titleSmall)
            Text(
                text = currentUrl.ifBlank { "—" },
                style = MaterialTheme.typography.bodyMedium,
                color = MaterialTheme.colorScheme.primary,
            )
            if (isUsingFallback && primaryUrl.isNotBlank()) {
                Text(
                    text = "当前经备用地址连接（主地址：$primaryUrl）",
                    style = MaterialTheme.typography.labelSmall,
                    color = MaterialTheme.colorScheme.onSurfaceVariant,
                )
            }
            QimengCapsuleTextField(
                value = urlInput,
                onValueChange = onUrlChange,
                placeholder = PLACEHOLDER_SERVER_URL,
                singleLine = true,
                enabled = !saving,
                keyboardOptions = KeyboardOptions(keyboardType = KeyboardType.Uri, imeAction = ImeAction.Done),
                keyboardActions = KeyboardActions(onDone = { onSave() }),
                modifier = Modifier.fillMaxWidth(),
            )
            Text(
                text = HINT_URL_MEMORY,
                style = MaterialTheme.typography.labelSmall,
                color = MaterialTheme.colorScheme.onSurfaceVariant,
            )
            if (invalid) {
                Text(
                    text = ERROR_INVALID_URL,
                    style = MaterialTheme.typography.labelSmall,
                    color = MaterialTheme.colorScheme.error,
                )
            }
            Button(
                onClick = onSave,
                enabled = !saving,
                modifier = Modifier.fillMaxWidth(),
            ) {
                Text(text = BUTTON_SAVE_AND_RELOGIN)
            }
        }
    }
}
