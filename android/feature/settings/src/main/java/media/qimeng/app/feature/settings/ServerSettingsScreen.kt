package media.qimeng.app.feature.settings

import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.ExperimentalLayoutApi
import androidx.compose.foundation.layout.FlowRow
import androidx.compose.foundation.layout.Row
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
import androidx.compose.material3.TextButton
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.key
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.input.ImeAction
import androidx.compose.ui.text.input.KeyboardType
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import androidx.hilt.navigation.compose.hiltViewModel
import androidx.lifecycle.compose.collectAsStateWithLifecycle
import media.qimeng.app.core.network.EndpointKind
import media.qimeng.app.core.network.SavedEndpoint
import media.qimeng.app.core.ui.component.QimengCapsuleTextField
import media.qimeng.app.core.ui.component.QimengPageIntro
import media.qimeng.app.core.ui.component.QimengTopBar
import media.qimeng.app.core.ui.theme.QimengDimens
import media.qimeng.app.core.ui.theme.softDaylightBackground
import media.qimeng.app.core.ui.theme.softDaylightShadow

private const val TITLE_SERVER = "服务器"
private const val SECTION_ENDPOINTS = "同实例连接端点（自动切网与自愈）"
private const val SECTION_SERVER_URL = "更换服务器并重新登录"
private const val PLACEHOLDER_SERVER_URL = "输入新的服务器地址"
private const val PLACEHOLDER_ENDPOINT_URL = "输入局域网 / Tailscale / 穿透 HTTPS 地址"
private const val PLACEHOLDER_ENDPOINT_LABEL = "可选备注（如：家主 Wi-Fi / 办公网）"
private const val BUTTON_SAVE_AND_RELOGIN = "保存并重新登录"
private const val BUTTON_ADD_ENDPOINT = "校验并添加端点"
private const val BUTTON_ADDING_ENDPOINT = "正在核验服务端身份..."
private const val BUTTON_DISCOVER_LAN = "一键发现局域网端点"
private const val BUTTON_DISCOVERING_LAN = "正在扫描局域网..."
private const val ERROR_INVALID_URL = "服务器地址格式不正确，请检查后重试"
private const val HINT_RELOGIN =
    "媒体库与账号都归这台服务端管；更换地址会退出当前登录，保存后在新地址上重新登录"
private const val HINT_URL_MEMORY =
    "保存后回到登录页确认；登录成功会自动记住最近 5 个服务器地址，下次免填"
private const val HINT_ENDPOINTS_SECURITY =
    "Wi-Fi 下优先局域网与端口自愈，蜂窝下自动跳过私网直连 Tailscale / 穿透域名。切换任何端点前都会先匿名核对实例身份，不向陌生主机发送凭据"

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
            QimengPageIntro("可为同一影库实例保存多个局域网、Tailscale 与穿透域名端点，切网或 PC 换端口时无感自愈。")
            Button(
                onClick = viewModel::switchToNasDiscovery,
                enabled = !state.isSaving && !state.isSavingEndpoint && !state.isDiscoveringLan,
                modifier = Modifier.fillMaxWidth().padding(bottom = QimengDimens.SpaceL),
            ) {
                Text("重新寻找局域网影库")
            }
            MultiEndpointsCard(
                currentUrl = state.currentUrl,
                endpoints = state.savedEndpoints,
                urlInput = state.newEndpointUrlInput,
                labelInput = state.newEndpointLabelInput,
                selectedKind = state.newEndpointKind,
                saving = state.isSavingEndpoint,
                discovering = state.isDiscoveringLan,
                disabled = state.isSaving,
                feedback = state.endpointFeedback,
                onUrlChange = viewModel::onNewEndpointUrlChange,
                onLabelChange = viewModel::onNewEndpointLabelChange,
                onSelectKind = viewModel::onNewEndpointKindSelect,
                onAddEndpoint = viewModel::addEndpoint,
                onActivateEndpoint = viewModel::activateEndpoint,
                onRemoveEndpoint = viewModel::removeEndpoint,
                onDiscoverLan = viewModel::discoverLanEndpoints,
                modifier = Modifier.padding(bottom = QimengDimens.SpaceL),
            )
            ServerUrlEditCard(
                currentUrl = state.currentUrl,
                primaryUrl = state.primaryUrl,
                isUsingFallback = state.isUsingFallback,
                urlInput = state.urlInput,
                saving = state.isSaving || state.isSavingEndpoint || state.isDiscoveringLan,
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

@OptIn(ExperimentalLayoutApi::class)
@Composable
private fun MultiEndpointsCard(
    currentUrl: String,
    endpoints: List<SavedEndpoint>,
    urlInput: String,
    labelInput: String,
    selectedKind: EndpointKind?,
    saving: Boolean,
    discovering: Boolean,
    disabled: Boolean,
    feedback: FallbackSaveFeedback?,
    onUrlChange: (String) -> Unit,
    onLabelChange: (String) -> Unit,
    onSelectKind: (EndpointKind?) -> Unit,
    onAddEndpoint: () -> Unit,
    onActivateEndpoint: (String) -> Unit,
    onRemoveEndpoint: (String) -> Unit,
    onDiscoverLan: () -> Unit,
    modifier: Modifier = Modifier,
) {
    val busy = saving || discovering || disabled
    Surface(
        color = MaterialTheme.colorScheme.surface,
        shape = RoundedCornerShape(QimengDimens.CardCornerRadius),
        modifier = modifier.fillMaxWidth().softDaylightShadow(),
    ) {
        Column(
            modifier = Modifier.padding(horizontal = 16.dp, vertical = 12.dp),
            verticalArrangement = Arrangement.spacedBy(8.dp),
        ) {
            Text(text = SECTION_ENDPOINTS, style = MaterialTheme.typography.titleSmall)
            if (endpoints.isEmpty()) {
                Text(
                    text = "暂未保存额外端点",
                    style = MaterialTheme.typography.bodySmall,
                    color = MaterialTheme.colorScheme.onSurfaceVariant,
                )
            } else {
                endpoints.forEach { ep ->
                    key(ep.url) {
                        val isActive = ep.url == currentUrl
                        SavedEndpointRow(
                            endpoint = ep,
                            isActive = isActive,
                            canRemove = !isActive && endpoints.size > 1 && !busy,
                            canActivate = !isActive && !busy,
                            onActivate = { onActivateEndpoint(ep.url) },
                            onRemove = { onRemoveEndpoint(ep.url) },
                        )
                    }
                }
            }
            OutlinedButton(
                onClick = onDiscoverLan,
                enabled = !busy,
                modifier = Modifier.fillMaxWidth(),
            ) {
                Text(text = if (discovering) BUTTON_DISCOVERING_LAN else BUTTON_DISCOVER_LAN)
            }
            QimengCapsuleTextField(
                value = urlInput,
                onValueChange = onUrlChange,
                placeholder = PLACEHOLDER_ENDPOINT_URL,
                singleLine = true,
                enabled = !busy,
                keyboardOptions = KeyboardOptions(keyboardType = KeyboardType.Uri, imeAction = ImeAction.Next),
                modifier = Modifier.fillMaxWidth(),
            )
            QimengCapsuleTextField(
                value = labelInput,
                onValueChange = onLabelChange,
                placeholder = PLACEHOLDER_ENDPOINT_LABEL,
                singleLine = true,
                enabled = !busy,
                keyboardOptions = KeyboardOptions(imeAction = ImeAction.Done),
                keyboardActions = KeyboardActions(onDone = { onAddEndpoint() }),
                modifier = Modifier.fillMaxWidth(),
            )
            FlowRow(
                horizontalArrangement = Arrangement.spacedBy(6.dp),
                verticalArrangement = Arrangement.spacedBy(6.dp),
            ) {
                EndpointKindChip(label = "自动识别", selected = selectedKind == null, onClick = { onSelectKind(null) })
                EndpointKind.entries.forEach { kind ->
                    EndpointKindChip(
                        label = kind.label,
                        selected = selectedKind == kind,
                        onClick = { onSelectKind(kind) },
                    )
                }
            }
            Text(
                text = HINT_ENDPOINTS_SECURITY,
                style = MaterialTheme.typography.labelSmall,
                color = MaterialTheme.colorScheme.onSurfaceVariant,
            )
            feedback?.let { status ->
                val isError = status is FallbackSaveFeedback.InvalidAddress ||
                    status is FallbackSaveFeedback.SameAsPrimary ||
                    status is FallbackSaveFeedback.Unreachable ||
                    status is FallbackSaveFeedback.InstanceMismatch ||
                    status is FallbackSaveFeedback.CurrentInstanceUnbound
                Text(
                    text = fallbackFeedbackText(status),
                    style = MaterialTheme.typography.labelSmall,
                    color = if (isError) MaterialTheme.colorScheme.error else MaterialTheme.colorScheme.primary,
                )
            }
            Button(
                onClick = onAddEndpoint,
                enabled = !busy,
                modifier = Modifier.fillMaxWidth(),
            ) {
                Text(text = if (saving) BUTTON_ADDING_ENDPOINT else BUTTON_ADD_ENDPOINT)
            }
        }
    }
}

@Composable
private fun SavedEndpointRow(
    endpoint: SavedEndpoint,
    isActive: Boolean,
    canActivate: Boolean,
    canRemove: Boolean,
    onActivate: () -> Unit,
    onRemove: () -> Unit,
) {
    Surface(
        shape = RoundedCornerShape(12.dp),
        color = if (isActive) MaterialTheme.colorScheme.primaryContainer.copy(alpha = 0.45f)
        else MaterialTheme.colorScheme.surfaceContainerLow,
        modifier = Modifier.fillMaxWidth(),
    ) {
        Row(
            modifier = Modifier.padding(horizontal = 12.dp, vertical = 8.dp),
            verticalAlignment = Alignment.CenterVertically,
            horizontalArrangement = Arrangement.spacedBy(8.dp),
        ) {
            Column(modifier = Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(2.dp)) {
                Row(
                    verticalAlignment = Alignment.CenterVertically,
                    horizontalArrangement = Arrangement.spacedBy(6.dp),
                ) {
                    Text(
                        text = endpoint.label,
                        fontSize = 13.sp,
                        fontWeight = FontWeight.Medium,
                        color = MaterialTheme.colorScheme.onSurface,
                        maxLines = 1,
                        overflow = TextOverflow.Ellipsis,
                    )
                    Surface(
                        shape = RoundedCornerShape(6.dp),
                        color = MaterialTheme.colorScheme.secondaryContainer,
                    ) {
                        Text(
                            text = endpoint.kind.label,
                            fontSize = 10.sp,
                            color = MaterialTheme.colorScheme.onSecondaryContainer,
                            modifier = Modifier.padding(horizontal = 5.dp, vertical = 1.dp),
                        )
                    }
                    if (isActive) {
                        Surface(
                            shape = RoundedCornerShape(6.dp),
                            color = MaterialTheme.colorScheme.primary,
                        ) {
                            Text(
                                text = "当前活跃",
                                fontSize = 10.sp,
                                color = MaterialTheme.colorScheme.onPrimary,
                                modifier = Modifier.padding(horizontal = 5.dp, vertical = 1.dp),
                            )
                        }
                    }
                }
                Text(
                    text = endpoint.url,
                    fontSize = 11.sp,
                    color = MaterialTheme.colorScheme.onSurfaceVariant,
                    maxLines = 1,
                    overflow = TextOverflow.Ellipsis,
                )
            }
            if (!isActive) {
                TextButton(onClick = onActivate, enabled = canActivate) { Text("切换", fontSize = 12.sp) }
            }
            if (canRemove) {
                TextButton(onClick = onRemove) {
                    Text("删除", fontSize = 12.sp, color = MaterialTheme.colorScheme.error)
                }
            }
        }
    }
}

@Composable
private fun EndpointKindChip(label: String, selected: Boolean, onClick: () -> Unit) {
    Surface(
        onClick = onClick,
        shape = RoundedCornerShape(QimengDimens.PillCornerRadius),
        color = if (selected) MaterialTheme.colorScheme.primary else MaterialTheme.colorScheme.surfaceVariant,
    ) {
        Text(
            text = label,
            fontSize = 11.sp,
            color = if (selected) MaterialTheme.colorScheme.onPrimary else MaterialTheme.colorScheme.onSurfaceVariant,
            modifier = Modifier.padding(horizontal = 10.dp, vertical = 4.dp),
        )
    }
}

private fun fallbackFeedbackText(feedback: FallbackSaveFeedback): String = when (feedback) {
    FallbackSaveFeedback.Saved -> "端点已通过实例身份校验并保存"
    FallbackSaveFeedback.Cleared -> "已移除该端点"
    FallbackSaveFeedback.Activated -> "已校验并切换至该端点"
    is FallbackSaveFeedback.DiscoveredAdded ->
        if (feedback.count > 0) "已发现并补入 ${feedback.count} 个同实例局域网端点"
        else "未发现新的同实例局域网端点"
    FallbackSaveFeedback.InvalidAddress -> "地址格式不正确，请检查后重试"
    FallbackSaveFeedback.SameAsPrimary -> "该地址与主服务器地址相同"
    FallbackSaveFeedback.Unreachable -> "无法连接该地址或服务端未升级，请检查网络与地址"
    FallbackSaveFeedback.InstanceMismatch -> "该地址属于另一台影库实例，为保护登录凭据已拒绝绑定"
    FallbackSaveFeedback.CurrentInstanceUnbound -> "当前服务器未提供实例身份或暂不可达，无法验证归属"
}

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
                    text = "当前经备用端点连接（主地址：$primaryUrl）",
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
