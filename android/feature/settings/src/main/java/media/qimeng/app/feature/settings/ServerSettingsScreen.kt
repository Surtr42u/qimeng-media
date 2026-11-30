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
private const val PLACEHOLDER_SERVER_URL = "输入新的服务器地址"
private const val BUTTON_SAVE_AND_RELOGIN = "保存并重新登录"
private const val ERROR_INVALID_URL = "服务器地址格式不正确，请检查后重试"
private const val HINT_RELOGIN =
    "媒体库与账号都归这台服务端管；更换地址会退出当前登录，保存后在新地址上重新登录"
private const val HINT_URL_MEMORY =
    "保存后回到登录页确认；登录成功会自动记住最近 5 个服务器地址，下次免填"

/**
 * 服务器设置子页：当前地址展示 + 更换服务器地址并重新登录 + 重新寻找局域网影库。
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
            QimengPageIntro("当前连接远端服务器，可在这里更换地址或重新寻找局域网影库。")
            Button(
                onClick = viewModel::switchToNasDiscovery,
                enabled = !state.isSaving,
                modifier = Modifier.fillMaxWidth().padding(bottom = QimengDimens.SpaceL),
            ) {
                Text("重新寻找局域网影库")
            }
            ServerUrlEditCard(
                currentUrl = state.currentUrl,
                urlInput = state.urlInput,
                saving = state.isSaving,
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
 * 服务器地址卡：当前地址展示 + 新地址输入 +「保存并重新登录」。
 * 校验在 ViewModel（ServerAddress.normalize），这里只回显错误态。
 */
@Composable
private fun ServerUrlEditCard(
    currentUrl: String,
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
