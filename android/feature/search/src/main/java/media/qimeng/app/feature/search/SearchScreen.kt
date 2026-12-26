package media.qimeng.app.feature.search

import androidx.activity.compose.BackHandler
import androidx.compose.foundation.clickable
import androidx.compose.foundation.gestures.awaitEachGesture
import androidx.compose.foundation.gestures.awaitFirstDown
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.text.KeyboardActions
import androidx.compose.foundation.text.KeyboardOptions
import androidx.compose.material3.Icon
import androidx.compose.material3.IconButton
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.runtime.Composable
import androidx.compose.runtime.DisposableEffect
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberUpdatedState
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.runtime.setValue
import androidx.compose.runtime.withFrameNanos
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.focus.FocusRequester
import androidx.compose.ui.focus.focusRequester
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.geometry.Rect
import androidx.compose.ui.input.pointer.PointerEventPass
import androidx.compose.ui.input.pointer.pointerInput
import androidx.compose.ui.layout.LayoutCoordinates
import androidx.compose.ui.layout.boundsInWindow
import androidx.compose.ui.layout.onGloballyPositioned
import androidx.compose.ui.platform.LocalSoftwareKeyboardController
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.text.TextRange
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.input.ImeAction
import androidx.compose.ui.text.input.TextFieldValue
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import androidx.hilt.navigation.compose.hiltViewModel
import androidx.lifecycle.compose.collectAsStateWithLifecycle
import java.util.Locale
import media.qimeng.app.core.model.NameSuggestion
import media.qimeng.app.core.model.badgeLabel
import media.qimeng.app.core.model.MediaAsset
import media.qimeng.app.core.model.Zone
import media.qimeng.app.core.model.groupByDateLabel
import media.qimeng.app.core.ui.component.QimengCapsuleTextField
import media.qimeng.app.core.ui.component.QimengChipRow
import media.qimeng.app.core.ui.component.QimengEmptyState
import media.qimeng.app.core.ui.component.QimengMediaGrid
import media.qimeng.app.core.ui.component.QimengPill
import media.qimeng.app.core.ui.component.QimengWordPillFlow
import media.qimeng.app.core.ui.component.qimengPinchToColumns
import media.qimeng.app.core.ui.component.rememberQimengMediaGridState
import media.qimeng.app.core.ui.icon.BackIcon
import media.qimeng.app.core.ui.icon.ClearIcon
import media.qimeng.app.core.ui.icon.SearchIcon
import media.qimeng.app.core.ui.theme.QimengDimens

/**
 * 搜索页（M4-2A-B4 对齐旧版三态，实录 search_entry/suggest/results 逐字口径）：
 * 入口态（顶栏三件 + 推荐搜索/搜索历史两区词丸流）/ 建议态（行=icon+候选名+右侧类型标签）/
 * 结果态（选项栏=类型选项+分区选项，对齐 Web SearchPage 与 B 站选项卡；日期分组 3 列起步网格，双指缩放 2~5 列本页生效）。
 * 返回族同链（镜像旧版 handleBack，SearchFragment L253-270）：系统返回与左上箭头共用同一
 * 三态分发——结果/建议态一律清词回入口态，仅入口态退页（onBack→壳层 popBackStack）；
 * 「点搜索栏回建议态（词保留）」是点击路径（interceptResultFieldTap→backToSuggest），不走返回链。
 */
@Composable
fun SearchScreen(
    onBack: () -> Unit,
    onOpenAsset: (assetId: String) -> Unit,
    initialQuery: String? = null,
    viewModel: SearchViewModel = hiltViewModel(),
) {
    val state by viewModel.uiState.collectAsStateWithLifecycle()
    val gridColumns by viewModel.gridColumns.collectAsStateWithLifecycle()
    // 双指缩放期间的瞬时列数优先展示（手势结束落为本页内存列数——见 SearchViewModel）
    val pinchColumns by viewModel.pinchColumns.collectAsStateWithLifecycle()
    val displayColumns = pinchColumns ?: gridColumns
    val animatedUrlResolver = remember(viewModel) { viewModel.origUrlResolver::origUrl }
    // nowMs 一次快照：会话内分组标签稳定，不做跨日跳动（与相册页同思路）
    val nowMs = remember { System.currentTimeMillis() }

    // 携词跳转透传（任务I I3 授权的签名+透传改动；GUIDE_UI §统计详情页 v1.15
    // 「showSearchFragment(initialQuery) 携带标签名跳转，修复打开空白搜索页」）：
    // 进页即按该词提交（记历史+切结果态），等价于点建议词搜索；页面内部逻辑不动。
    // 当前统计页可跳来源=常看标签卡（协议缺口 #31d 冻结未渲染），管道先就位供详情链使用。
    // 修复E（2026-09-14）：深链提交走 [SearchViewModel.submitFromDeepLink] 置深链标记，
    // 供返回三分支判定「深链结果态返回直接退页」。
    LaunchedEffect(initialQuery) {
        if (!initialQuery.isNullOrBlank()) viewModel.submitFromDeepLink(initialQuery)
    }

    // 空白入口态直焦弹键盘（BL-AND-1）：用 rememberSaveable 锁定「本次进入仅自动聚焦一次」，
    // 防止从详情页返回结果态或携词深链进入时误弹键盘遮挡结果。
    var hasAutoFocusedOnEntry by rememberSaveable(initialQuery) { mutableStateOf(false) }
    val autoFocusOnEntry = shouldAutoFocusSearchEntry(
        initialQuery = initialQuery,
        phase = state.phase,
        hasAutoFocused = hasAutoFocusedOnEntry,
    )

    // 返回族同链：左上箭头与系统返回走同一分发（旧版 searchBack.setOnClickListener { handleBack() }）。
    // 修复E 三分支（2026-09-14 用户反馈「标签深链搜索页返回多一层」）：
    // ① EMPTY 相位 → onBack()（原语义不变）；
    // ② 深链结果态（fromDeepLink && RESULT && 当前词==初始词，trim 后比对）→ onBack()
    //    直接退页——旧版搜索是常驻 tab（清词回入口=回 tab 本体），新版是覆盖页，深链结果态
    //    返回再「清词回入口」会停在无意义的空搜索页、返回手势多一层；
    // ③ 其余（手动搜索结果/建议态、深链后已改词）走 viewModel.handleBack()——手动搜索的
    //    清词回入口语义保留=旧版逐字。
    val handleBackAction = {
        if (state.phase == SearchPhase.EMPTY) {
            onBack()
        } else if (state.fromDeepLink &&
            state.phase == SearchPhase.RESULT &&
            initialQuery != null &&
            state.query == initialQuery.trim()
        ) {
            onBack()
        } else {
            viewModel.handleBack() // 结果/建议态：清词回入口态（旧版 setText("")+STATE_EMPTY）
        }
    }
    BackHandler(onBack = handleBackAction)

    Column(modifier = Modifier.fillMaxSize()) {
        SearchTopBar(
            query = state.query,
            phase = state.phase,
            autoFocusOnEntry = autoFocusOnEntry,
            onAutoFocusDispatched = { hasAutoFocusedOnEntry = true },
            onQueryChange = viewModel::onQueryChange,
            onSubmit = { viewModel.submit(state.query) },
            onBackClick = handleBackAction,
            onFieldTap = viewModel::backToSuggest, // 结果态点搜索栏=回建议态改词（GUIDE_UI §搜索页；点击路径）
        )
        when (state.phase) {
            SearchPhase.EMPTY -> EmptyPhase(
                recommendWords = state.recommendWords,
                isRefreshingRecommend = state.isRefreshingRecommend,
                history = state.history,
                onRefreshRecommend = viewModel::refreshRecommendWords,
                onPickWord = viewModel::submit,
                onClearHistory = viewModel::clearHistory,
            )
            SearchPhase.SUGGEST -> SuggestPhase(
                suggestions = state.suggestions,
                onPickWord = viewModel::submit,
            )
            SearchPhase.RESULT -> ResultPhase(
                state = state,
                displayColumns = displayColumns,
                nowMs = nowMs,
                animatedUrlResolver = animatedUrlResolver,
                onSelectMediaType = viewModel::selectMediaType,
                onSelectZone = viewModel::selectZone,
                onNearBottom = viewModel::onNearBottom,
                onPinchStep = viewModel::adjustColumnsLive,
                onPinchEnd = viewModel::commitPinchColumns,
                // 卡片点击先写批次上下文再交壳层导航（RES R3 清偿本页 D3 注释挂账，
                // 详情页 i/N 序号+滑动切换数据链，与首页/收藏/历史同款机制）
                onAssetClick = { asset ->
                    viewModel.enterDetail(asset.id)
                    onOpenAsset(asset.id)
                },
            )
        }
    }
}

/** 顶栏三件（返回 icon desc「返回」+ 输入框 + 非空时框内右侧清空钮 + 右侧文本按钮「搜索」）。
 *  返回箭头与系统返回同链（旧版 searchBack 同走 handleBack，见调用方 handleBackAction）。 */
@Composable
private fun SearchTopBar(
    query: String,
    phase: SearchPhase,
    autoFocusOnEntry: Boolean,
    onAutoFocusDispatched: () -> Unit,
    onQueryChange: (String) -> Unit,
    onSubmit: () -> Unit,
    onBackClick: () -> Unit,
    onFieldTap: () -> Unit,
) {
    val focusRequester = remember { FocusRequester() }
    val keyboardController = LocalSoftwareKeyboardController.current
    var isFieldLaidOut by remember { mutableStateOf(false) }
    var textFieldValue by remember {
        mutableStateOf(
            TextFieldValue(
                text = query,
                selection = TextRange(query.length),
            ),
        )
    }
    LaunchedEffect(query) {
        textFieldValue = syncSearchTextFieldValue(
            current = textFieldValue,
            externalQuery = query,
        )
    }
    LaunchedEffect(autoFocusOnEntry, isFieldLaidOut) {
        if (!autoFocusOnEntry || !isFieldLaidOut) return@LaunchedEffect
        // 等待首个布局挂接后的下一帧再请求焦点，规避真机首帧 FocusTarget 未挂接导致的失效或异常
        withFrameNanos { }
        onAutoFocusDispatched()
        try {
            focusRequester.requestFocus()
            keyboardController?.show()
        } catch (_: IllegalStateException) {
            // 未完成挂接时静默跳过，避免影响页面正常进入
        }
    }

    var fieldBoxCoords by remember { mutableStateOf<LayoutCoordinates?>(null) }
    var clearButtonBoundsInWindow by remember { mutableStateOf<Rect?>(null) }
    val currentOnFieldTap = rememberUpdatedState {
        onFieldTap()
        focusRequester.requestFocus()
        keyboardController?.show()
    }
    val currentIsTapOnClear = rememberUpdatedState { localPos: Offset ->
        val box = fieldBoxCoords
        val clearBounds = clearButtonBoundsInWindow
        box != null && box.isAttached && clearBounds != null &&
            clearBounds.contains(box.localToWindow(localPos))
    }

    Row(
        modifier = Modifier
            .fillMaxWidth()
            .padding(horizontal = QimengDimens.SpaceM, vertical = QimengDimens.SpaceXS),
        verticalAlignment = Alignment.CenterVertically,
    ) {
        IconButton(onClick = onBackClick) {
            Icon(
                imageVector = BackIcon,
                contentDescription = stringResource(R.string.search_back_desc),
            )
        }
        Box(
            modifier = Modifier
                .weight(1f)
                .onGloballyPositioned { coords ->
                    fieldBoxCoords = coords
                    if (coords.isAttached) isFieldLaidOut = true
                }
                .interceptResultFieldTap(
                    enabled = phase == SearchPhase.RESULT,
                    shouldBypass = { pos -> currentIsTapOnClear.value(pos) },
                    onTap = { currentOnFieldTap.value() },
                ),
        ) {
            QimengCapsuleTextField(
                value = textFieldValue,
                onValueChange = { incoming ->
                    // 与本地前态比对而非旧参数 query：防止同帧连续增删（如 a→ab→a）漏派发第二次变更
                    val previousText = textFieldValue.text
                    textFieldValue = incoming
                    if (incoming.text != previousText) {
                        onQueryChange(incoming.text)
                    }
                },
                placeholder = stringResource(R.string.search_hint),
                // Web .hist-search：软底胶囊 + 前置放大镜（decorative，placeholder 已表意）
                leadingIcon = {
                    Icon(imageVector = SearchIcon, contentDescription = null)
                },
                trailingIcon = if (textFieldValue.text.isNotEmpty()) {
                    {
                        DisposableEffect(Unit) {
                            onDispose { clearButtonBoundsInWindow = null }
                        }
                        IconButton(
                            onClick = {
                                textFieldValue = clearSearchTextFieldValue()
                                onQueryChange("")
                                focusRequester.requestFocus()
                                keyboardController?.show()
                            },
                            modifier = Modifier
                                .size(SEARCH_CLEAR_BUTTON_SIZE)
                                .onGloballyPositioned { coords ->
                                    clearButtonBoundsInWindow = coords.boundsInWindow()
                                },
                        ) {
                            Icon(
                                imageVector = ClearIcon,
                                contentDescription = stringResource(R.string.search_clear_input_desc),
                                tint = MaterialTheme.colorScheme.onSurfaceVariant,
                                modifier = Modifier.size(SEARCH_CLEAR_ICON_SIZE),
                            )
                        }
                    }
                } else {
                    null
                },
                singleLine = true,
                keyboardOptions = KeyboardOptions(imeAction = ImeAction.Search),
                keyboardActions = KeyboardActions(onSearch = { onSubmit() }),
                modifier = Modifier
                    .fillMaxWidth()
                    .focusRequester(focusRequester),
            )
        }
        // 旧版 searchAction=文本按钮「搜索」（实录非图标）；Z4 批：14sp Regular（旧版非 Medium）
        TextButton(onClick = onSubmit) {
            Text(
                text = stringResource(R.string.search_action),
                style = MaterialTheme.typography.labelLarge.copy(fontWeight = FontWeight.Normal),
            )
        }
    }
}

/**
 * 结果态搜索栏点按拦截（GUIDE_UI §搜索页「结果状态下点击搜索栏：切回补全状态」）。
 * 为什么不用 Modifier.clickable：OutlinedTextField/BasicTextField 内部光标/选区逻辑在 Main pass
 * 先消费点按，同链 clickable 收不到完整手势（实机验证未触发）；这里仿 core/ui qimengPinchToColumns 的
 * Initial-pass 父层前置拦截——父层在子层看到事件前消费整段点按，抬起后回调一次。
 * 若命中右侧 `×` 清空按钮区域（[shouldBypass]）则放行，确保结果态也能直接点 `×` 清空并保焦点。
 */
private fun Modifier.interceptResultFieldTap(
    enabled: Boolean,
    shouldBypass: (Offset) -> Boolean,
    onTap: () -> Unit,
): Modifier =
    if (!enabled) {
        this
    } else {
        pointerInput(Unit) {
            awaitEachGesture {
                val down = awaitFirstDown(requireUnconsumed = false, pass = PointerEventPass.Initial)
                if (shouldBypass(down.position)) {
                    return@awaitEachGesture
                }
                var anyPressed = true
                while (anyPressed) {
                    val event = awaitPointerEvent(PointerEventPass.Initial)
                    event.changes.forEach { it.consume() }
                    anyPressed = event.changes.any { it.pressed }
                }
                onTap()
            }
        }
    }

/** 入口态：推荐搜索词丸流（含「换一批」）+ 搜索历史词丸流（有历史才显示，区头右侧清除 icon desc「清除历史」） */
@Composable
private fun EmptyPhase(
    recommendWords: List<NameSuggestion>,
    isRefreshingRecommend: Boolean,
    history: List<String>,
    onRefreshRecommend: () -> Unit,
    onPickWord: (String) -> Unit,
    onClearHistory: () -> Unit,
) {
    // 保留服务端智能加权与交错顺序，同时兜底按大小写不敏感去重，避免旧服务端跨维同名重复成两枚词丸
    val recommendLabels = remember(recommendWords) {
        recommendWords
            .map { it.name.trim() }
            .filter { it.isNotEmpty() }
            .distinctBy { it.lowercase(Locale.ROOT) }
    }
    LazyColumn(
        modifier = Modifier
            .fillMaxSize()
            .padding(horizontal = QimengDimens.ScreenPaddingHorizontal),
    ) {
        item {
            Row(
                modifier = Modifier.fillMaxWidth(),
                verticalAlignment = Alignment.CenterVertically,
            ) {
                SectionHeader(text = stringResource(R.string.search_section_recommend))
                Spacer(modifier = Modifier.weight(1f))
                if (recommendLabels.isNotEmpty()) {
                    Text(
                        text = stringResource(R.string.search_recommend_refresh),
                        style = MaterialTheme.typography.labelMedium.copy(
                            fontSize = 12.sp,
                            fontWeight = FontWeight.Normal,
                            letterSpacing = 0.sp,
                        ),
                        color = MaterialTheme.colorScheme.onSurfaceVariant.copy(
                            alpha = if (isRefreshingRecommend) SEARCH_REFRESH_DISABLED_ALPHA else 1f,
                        ),
                        modifier = Modifier
                            .clip(RoundedCornerShape(QimengDimens.PillCornerRadius))
                            .clickable(
                                enabled = !isRefreshingRecommend,
                                role = Role.Button,
                                onClick = onRefreshRecommend,
                            )
                            .padding(
                                horizontal = QimengDimens.SpaceM,
                                vertical = QimengDimens.SpaceXS,
                            ),
                    )
                }
            }
            WordPills(words = recommendLabels, onPick = onPickWord)
        }
        if (history.isNotEmpty()) {
            item {
                Row(verticalAlignment = Alignment.CenterVertically) {
                    SectionHeader(text = stringResource(R.string.search_section_history))
                    Spacer(modifier = Modifier.weight(1f))
                    IconButton(onClick = onClearHistory) {
                        Icon(
                            imageVector = ClearIcon,
                            contentDescription = stringResource(R.string.search_clear_history_desc),
                        )
                    }
                }
                WordPills(words = history, onPick = onPickWord)
            }
        }
    }
}

/** 建议态：一行一条（左 icon+候选名+右侧类型徽标五维），从短到长已在 VM 排好 */
@Composable
private fun SuggestPhase(
    suggestions: List<NameSuggestion>,
    onPickWord: (String) -> Unit,
) {
    LazyColumn(modifier = Modifier.fillMaxSize()) {
        items(suggestions, key = { "${it.kind.name}:${it.parentName.orEmpty()}:${it.name}" }) { suggestion ->
            Row(
                verticalAlignment = Alignment.CenterVertically,
                modifier = Modifier
                    .fillMaxWidth()
                    .clickable { onPickWord(suggestion.name) }
                    .padding(
                        horizontal = QimengDimens.ScreenPaddingHorizontal,
                        vertical = QimengDimens.SpaceL,
                    ),
            ) {
                Icon(
                    imageVector = SearchIcon,
                    contentDescription = stringResource(R.string.search_suggest_icon_desc),
                    tint = MaterialTheme.colorScheme.onSurfaceVariant,
                )
                Spacer(modifier = Modifier.padding(start = QimengDimens.SpaceM))
                // Z4 批：候选名 14sp（旧版建议行）、类型标签 10sp Regular 次色
                Text(text = suggestion.name, style = MaterialTheme.typography.bodyMedium)
                Spacer(modifier = Modifier.weight(1f))
                Text(
                    text = suggestion.badgeLabel,
                    style = MaterialTheme.typography.labelSmall.copy(fontSize = 10.sp, fontWeight = FontWeight.Normal),
                    color = MaterialTheme.colorScheme.onSurfaceVariant,
                )
            }
        }
    }
}

/**
 * 结果态：顶层选项卡（类型行 + 分区行，对齐 Web SearchPage 与 B 站选项栏） + 日期分组网格
 * （组头「周四  N 项」/「2026-09-05  N 项」，groupByDateLabel 同口径），
 * 双指缩放调列挂网格容器。
 */
@Composable
private fun ResultPhase(
    state: SearchUiState,
    displayColumns: Int,
    nowMs: Long,
    animatedUrlResolver: suspend (String) -> String?,
    onSelectMediaType: (SearchMediaType) -> Unit,
    onSelectZone: (Zone) -> Unit,
    onNearBottom: () -> Unit,
    onPinchStep: (Int) -> Unit,
    onPinchEnd: () -> Unit,
    onAssetClick: (MediaAsset) -> Unit,
) {
    val gridState = rememberQimengMediaGridState()

    // 切换类型或分区时回顶网格
    LaunchedEffect(state.selectedMediaType, state.selectedZone) {
        gridState.scrollToItem(0)
    }

    Column(modifier = Modifier.fillMaxSize()) {
        SearchFilterOptions(
            selectedMediaType = state.selectedMediaType,
            selectedZone = state.selectedZone,
            onSelectMediaType = onSelectMediaType,
            onSelectZone = onSelectZone,
        )
        Box(
            modifier = Modifier
                .weight(1f)
                .fillMaxWidth()
                .qimengPinchToColumns(onStep = onPinchStep, onGestureEnd = onPinchEnd),
        ) {
            if (state.items.isEmpty()) {
                if (!state.isLoading) {
                    QimengEmptyState(text = stringResource(R.string.search_empty_result))
                }
            } else {
                QimengMediaGrid(
                    // 分组 O(n) 计算包 remember（镜像 AllScreen 修复D-1）：按参与变量
                    // （items/nowMs/dateCounts）缓存，重组零重算、数据变化才重算——分组键=文件时间；
                    // dateCounts=服务端按本地日精确计数（组头不再随分页跳增）
                    sections = remember(state.items, nowMs, state.dateCounts) {
                        state.items.groupByDateLabel(nowMs, state.dateCounts) { it.modifiedAtMs }
                    },
                    // 搜索结果缩略图下显示单行短文件名（2026-11-07 用户需求）：不逐张打开即可辨认
                    // 作品编号与组图页码；完整文件名在详情信息弹窗查看并复制。
                    caption = { asset -> searchFileCaption(asset.fileName) },
                    columns = displayColumns,
                    animatedUrlResolver = animatedUrlResolver,
                    listState = gridState,
                    onNearBottom = onNearBottom,
                    // 问题A（2026-09-28）：加载结束重评估信号（KDoc 见 QimengMediaGrid.reloadTick）
                    reloadTick = state.reloadTick,
                    // 卡片点击进详情（D3 同族顺手修复：onAssetClick 默认空实现漏传即静默无反应，
                    // 镜像相册/收藏/历史三页接线；批次上下文写入已由 RES R3 补齐——见调用方注释）
                    onAssetClick = onAssetClick,
                )
            }
        }
    }
}

/**
 * 搜索结果选项栏（对齐 Web SearchPage 与 B 站选项卡形态，M4-2A 视觉）：
 * 行 1：类型选项（综合 / 视频 / 动图 / 图片）
 * 行 2：内容分区（全部 / 常规 / COS）
 */
@Composable
private fun SearchFilterOptions(
    selectedMediaType: SearchMediaType,
    selectedZone: Zone,
    onSelectMediaType: (SearchMediaType) -> Unit,
    onSelectZone: (Zone) -> Unit,
    modifier: Modifier = Modifier,
) {
    val zones = remember { listOf(Zone.ALL, Zone.REGULAR, Zone.COS) }
    Column(
        modifier = modifier
            .fillMaxWidth()
            .padding(vertical = QimengDimens.SpaceXS),
    ) {
        // 类型选项行（综合 / 视频 / 动图 / 图片）
        QimengChipRow(
            pills = SearchMediaType.entries.map { type ->
                QimengPill(
                    text = stringResource(type.labelRes()),
                    selected = type == selectedMediaType,
                )
            },
            onPillClick = { index -> onSelectMediaType(SearchMediaType.entries[index]) },
            modifier = Modifier.padding(horizontal = QimengDimens.ScreenPaddingHorizontal),
        )
        Spacer(modifier = Modifier.height(QimengDimens.SpaceXS))
        // 分区选项行（全部 / 常规 / COS）
        QimengChipRow(
            pills = zones.map { zone ->
                QimengPill(
                    text = stringResource(zone.labelRes()),
                    selected = zone == selectedZone,
                )
            },
            onPillClick = { index -> onSelectZone(zones[index]) },
            modifier = Modifier.padding(horizontal = QimengDimens.ScreenPaddingHorizontal),
        )
    }
}

/**
 * 判断本次进入搜索页是否应自动聚焦输入框并拉起软键盘（`BL-AND-1`）：
 * - 仅在无非空携词参数、处于空白入口态（[SearchPhase.EMPTY]）且本次进入尚未执行过自动聚焦时返回 `true`；
 * - 标签/外部深链直达、从详情返回结果态或已完成过一次自动聚焦时均返回 `false`，避免遮挡结果。
 */
internal fun shouldAutoFocusSearchEntry(
    initialQuery: String?,
    phase: SearchPhase,
    hasAutoFocused: Boolean,
): Boolean = initialQuery.isNullOrBlank() && phase == SearchPhase.EMPTY && !hasAutoFocused

/**
 * 同步外部 [externalQuery] 到搜索框 [TextFieldValue]（P3-2b）：
 * - 当 [current].text 与 [externalQuery] 相同时，原样返回 [current]，完整保留用户手动移动的
 *   中间光标位置与输入法组词状态（IME composition），避免重复同文本重组打断拼音/假名输入；
 * - 当外部编程写入（如点击推荐/历史/建议词丸、深链透传或返回清词）改变文本时，把光标置到新文本
 *   末尾（[TextRange(externalQuery.length)]）并清空组词状态（`composition = null`）。
 */
internal fun syncSearchTextFieldValue(
    current: TextFieldValue,
    externalQuery: String,
): TextFieldValue {
    if (current.text == externalQuery) return current
    return TextFieldValue(
        text = externalQuery,
        selection = TextRange(externalQuery.length),
        composition = null,
    )
}

/**
 * 清空搜索框对应的 [TextFieldValue]：文本置空、光标归零（[TextRange.Zero]）且清除组词态。
 */
internal fun clearSearchTextFieldValue(): TextFieldValue =
    TextFieldValue(
        text = "",
        selection = TextRange.Zero,
        composition = null,
    )

/** 搜索框右侧清空按钮触控尺寸（贴合 34dp 胶囊高，留足点击热区而不被裁剪） */
private val SEARCH_CLEAR_BUTTON_SIZE = 32.dp

/** 搜索框右侧清空 `×` 图标本体尺寸（18dp 在 32dp 热区内保持居中呼吸感） */
private val SEARCH_CLEAR_ICON_SIZE = 18.dp

/** 推荐搜索「换一批」刷新中弱化透明度 */
private const val SEARCH_REFRESH_DISABLED_ALPHA = 0.45f

/**
 * 搜索结果缩略图下的单行短文件名（2026-11-07 用户需求）：
 * 去掉扩展名得到简短显示（如「守望先锋 朱诺 11 (2)」），保留作品编号与组图页码可辨认性；
 * 只影响显示文本，不改变真实文件名/身份，完整文件名在详情信息弹窗查看并可复制。
 * 无扩展名或点开头文件名按原样返回（不误吞点前缀）。
 */
internal fun searchFileCaption(fileName: String): String {
    val name = fileName.trim()
    if (name.isEmpty() || name.startsWith(".")) return name
    return name.substringBeforeLast('.', name)
}

private fun SearchMediaType.labelRes(): Int = when (this) {
    SearchMediaType.ALL -> R.string.search_type_all
    SearchMediaType.VIDEO -> R.string.search_type_video
    SearchMediaType.ANIMATED_IMAGE -> R.string.search_type_animated
    SearchMediaType.IMAGE -> R.string.search_type_image
}

private fun Zone.labelRes(): Int = when (this) {
    Zone.ALL -> R.string.search_zone_all
    Zone.REGULAR -> R.string.search_zone_regular
    Zone.COS -> R.string.search_zone_cos
}

@Composable
private fun SectionHeader(text: String) {
    // Z4 批（2026-09-12 搜索页字体对齐旧版）：区头 13sp Regular 次色（旧 search_entry.xml）
    Text(
        text = text,
        style = MaterialTheme.typography.titleSmall.copy(fontSize = 13.sp),
        color = MaterialTheme.colorScheme.onSurfaceVariant,
        modifier = Modifier.padding(vertical = QimengDimens.SpaceM),
    )
}

/** 词丸流接线（推荐搜索/搜索历史共用 core:ui 词丸组件，页面只做参数接线——§5 组件单源） */
@Composable
private fun WordPills(words: List<String>, onPick: (String) -> Unit) {
    QimengWordPillFlow(
        pills = words.map { QimengPill(text = it) },
        onPillClick = { index -> onPick(words[index]) },
        modifier = Modifier.padding(bottom = QimengDimens.SpaceL),
    )
}
