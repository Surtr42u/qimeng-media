package media.qimeng.app.navigation

import androidx.compose.animation.core.snap
import androidx.compose.animation.fadeIn
import androidx.compose.animation.fadeOut
import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.calculateEndPadding
import androidx.compose.foundation.layout.calculateStartPadding
import androidx.compose.foundation.layout.consumeWindowInsets
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.padding
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Scaffold
import androidx.compose.material3.Surface
import androidx.compose.runtime.Composable
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.runtime.DisposableEffect
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.key
import androidx.compose.runtime.mutableLongStateOf
import androidx.compose.runtime.mutableStateListOf
import androidx.compose.runtime.mutableStateMapOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.saveable.listSaver
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.runtime.saveable.rememberSaveableStateHolder
import androidx.compose.runtime.setValue
import androidx.compose.runtime.snapshots.SnapshotStateList
import androidx.compose.runtime.toMutableStateList
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.graphicsLayer
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.platform.LocalLayoutDirection
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.semantics.clearAndSetSemantics
import androidx.compose.ui.zIndex
import androidx.hilt.navigation.compose.hiltViewModel
import androidx.lifecycle.Lifecycle
import androidx.lifecycle.LifecycleEventObserver
import androidx.lifecycle.compose.LocalLifecycleOwner
import androidx.lifecycle.compose.collectAsStateWithLifecycle
import androidx.lifecycle.viewmodel.compose.LocalViewModelStoreOwner
import androidx.navigation.NavBackStackEntry
import androidx.navigation.NavController
import androidx.navigation.NavHostController
import androidx.navigation.NavType
import androidx.navigation.compose.NavHost
import androidx.navigation.compose.composable
import androidx.navigation.compose.currentBackStackEntryAsState
import androidx.navigation.compose.rememberNavController
import androidx.navigation.navArgument
import dagger.hilt.EntryPoint
import dagger.hilt.InstallIn
import dagger.hilt.android.EntryPointAccessors
import dagger.hilt.components.SingletonComponent
import media.qimeng.app.core.data.diagnostics.DiagnosticTimelineBuffer
import media.qimeng.app.core.model.TabBarMaterial
import media.qimeng.app.core.ui.component.TabScrollController
import media.qimeng.app.core.ui.glass.FloatingTabDock
import media.qimeng.app.core.ui.glass.GlassNavItem
import media.qimeng.app.core.ui.glass.QimengMotion
import media.qimeng.app.core.ui.glass.qimengBackdropSource
import media.qimeng.app.core.ui.glass.rememberQimengBackdropState
import media.qimeng.app.core.ui.theme.softDaylightBackground
import media.qimeng.app.feature.author.AuthorCollectionRoutes
import media.qimeng.app.feature.author.AuthorCollectionScreen
import media.qimeng.app.feature.author.AuthorScreen
import media.qimeng.app.feature.detail.AssetEditRoutes
import media.qimeng.app.feature.detail.AssetEditScreen
import media.qimeng.app.feature.detail.DetailRoutes
import media.qimeng.app.feature.detail.DetailScreen
import media.qimeng.app.feature.favorite.FavoriteScreen
import media.qimeng.app.feature.history.HistoryScreen
import media.qimeng.app.feature.login.LoginScreen
import media.qimeng.app.feature.manage.AuthorTxtImportScreen
import media.qimeng.app.feature.manage.DataManageScreen
import media.qimeng.app.feature.manage.LibraryManageScreen
import media.qimeng.app.feature.manage.ThumbnailCacheScreen
import media.qimeng.app.feature.manage.VocabularyEditScreen
import media.qimeng.app.feature.search.SearchScreen
import media.qimeng.app.feature.settings.InboxSettingsScreen
import media.qimeng.app.feature.settings.ServerSettingsScreen
import media.qimeng.app.feature.stats.StatsDetailRoutes
import media.qimeng.app.feature.stats.StatsDetailScreen
import media.qimeng.app.feature.upload.UploadScreen
import media.qimeng.app.session.AppearanceViewModel
import media.qimeng.app.session.MainViewModel
import media.qimeng.app.session.SessionState

/**
 * 壳根：登录态分支（M4-1）——未登录渲染登录页，已登录进四 Tab 主壳，Loading 渲染空白防误闪。
 * 401 的跳登录也在这里发生：MainViewModel 把 SessionEventBus 事件并入会话状态，LoggedOut 一出现
 * 登录页即替换主壳（拦截器不做导航，导航属壳层关注点——M4-1 冻结口径）。
 * 切换不经 Navigation 返回栈：登录页与主壳是互斥根状态而非可互相跳转的页面。
 */
@Composable
fun QimengNavRoot(modifier: Modifier = Modifier) {
    val mainViewModel: MainViewModel = hiltViewModel()
    val sessionState by mainViewModel.sessionState.collectAsStateWithLifecycle()
    val pendingShareUris by mainViewModel.pendingShareUris.collectAsStateWithLifecycle()
    when (sessionState) {
        SessionState.Loading -> Surface(modifier = modifier.fillMaxSize()) {}
        SessionState.LoggedOut -> LoginScreen(modifier = modifier)
        SessionState.LoggedIn -> QimengNavHost(
            modifier = modifier,
            sharedUris = pendingShareUris,
            onSharedConsumed = mainViewModel::consumeSharedUris,
        )
    }
}

/**
 * 主壳导航：底部四 Tab（导航四化）+ 覆盖页面（搜索/收藏/历史/作者）+ NavHost（仅登录后可达）。
 *
 * ## Tab 常驻层（2026-09-13 根治「Tab 切换闪烁/残留」，用户两次真机反馈）
 *
 * Tab 保活语义（GUIDE_UI §导航结构：旧版 show/hide 全 Tab 存活、切换不重建）。此前纯
 * Navigation 方案（saveState/restoreState + launchSingleTop 官方底部导航模式）只保**状态**
 * 不保**组合**：NavHost 换 destination = 旧屏出树 + 新屏全量组合，瞬时转场（2026-09-12
 * 置 None；任务U9 2026-09-14 起 fade*(snap())，None 在转场滞留时两页全不透明同屏=叠层
 * 残留，见 NavHost 转场注释）只消灭动画叠影，交换窗口仍在——新屏组合期间旧屏滞留（残留）
 * 或露背景（闪烁），壳层代码零改动下窗口依旧可见（真机 R8 包 + 高刷放大，Y5 强制最高刷）。旧版
 * （QimengMedia MainActivity）Fragment 常驻 add、切换 = hide 全部 + show 目标，零组合成本
 * 零交换窗口。本版对齐该机制，内容区改双载体：
 *
 * 1. **常驻层**：NavHost 之下（zIndex(-1)）的常驻容器。四个 Tab 屏**懒驻留**——首次点击才
 *    进 [visitedTabs]（对齐旧版 fragmentCache 首访才 add），此后永不离树；非当前 Tab 用
 *    graphicsLayer alpha=0（保持组合不绘制）+ clearAndSetSemantics（a11y 不可达，对齐旧版
 *    hide 的 GONE 语义）+ 触摸死层（见 [blockTouches]，防非交互区命中穿透）三重隔离压在
 *    当前 Tab（zIndex=1）之下。每屏包 SaveableStateProvider(route)（rememberSaveableStateHolder）
 *    保 rememberSaveable 状态。
 * 2. **跳板**：NavHost 内四 Tab 路由只留空壳、不渲染真实屏，仅承担 Tab 的路由/返回栈/
 *    saveState/restoreState 语义与 pushed 路由的载体（detail/search/... 照旧由 NavHost
 *    渲染真实屏，既有转场与不透明覆盖不动）。Tab 点击链路 [navigateTopLevel] 原样保留
 *    （防抖、popUpTo、launchSingleTop、restoreState 全不动），仅同步登记常驻层——
 *    **切换 = 常驻层可见性翻转，零屏离树、零重组成本**。
 *
 * 底栏（2026-10-03 悬浮坞改造）：M3 NavigationBar 槽退役，换悬浮玻璃坞（[FloatingTabDock]）
 * /CLASSIC 档保底 M3 NavigationBar（[ClassicBottomBar]），均为内容层之上的悬浮独立层；
 * 显隐逻辑零改动（仍按 NavHost currentRoute 判定）；X1 的
 * isDetailDestination 条件 modifier 在 NavHost 上原样生效（常驻层约束链与其无关，恒为
 * padding+consume 官方范式——Tab 屏原本就只在非 detail 约束下可见）。
 *
 * ### 状态单源
 * NavHost currentRoute 是唯一事实源：LaunchedEffect 单向收敛进常驻层（覆盖系统返回回 Tab、
 * 进程恢复后栈顶为非 home Tab 等场景）；点击时乐观先行（与 navigate 同一重组帧原子生效，
 * 若等 currentRoute 回流再翻则慢一帧=1 帧残留），乐观值与回流值恒等，同步为 no-op。
 *
 * ### 常驻层 owner（per-tab，2026-09-14 任务U8 根修）
 * 每个驻留 Tab 屏包自己的 CompositionLocalProvider：LocalLifecycleOwner /
 * LocalViewModelStoreOwner provide **该 Tab 自己的 NavBackStackEntry**（由本函数四 Tab
 * 空壳跳板在组合时登记进 [tabEntries]，restoreState 重建 entry 实例时壳重组自动刷新）。
 *
 * 为什么不能统一 provide 起始目的地（home）的 entry（U3 初版实现，任务U8 根因）：
 * Navigation Compose 语义下**非栈顶 entry 的生命周期恒为 CREATED**（<STARTED）——用户在
 * 相册/数据/设置 Tab 时 home entry 正在栈底，四屏共用的 owner 全部低于 STARTED，
 * `collectAsStateWithLifecycle` 集体停摆：点击确实进了 ViewModel（状态已更新）但 UI
 * 永不重组，直到切回首页 tab（home entry RESUMED）才把攒下的状态一次画出——即任务U8
 * 的「相册点击无响应/迟到显示」与「统计主页首载卡死>2min 自愈」两症状的同根因
 * （真机 QM_TOUCH 日志 19 条 ALBUM_STATE 快照中 17 条紧贴 SHELL route=home 事件确证）。
 *
 * per-tab 语义 = 恢复常驻层改造前（Tab 屏由 NavHost 渲染）的原生行为：置顶 RESUMED 实时
 * 收集、隐藏 CREATED 暂停收集、pop 返回 RESUMED 恢复。HomeScreen 持 home entry（ON_RESUME
 * 观察「点赞后返回自动重排」语义与 U3 前逐帧一致）；Tab ViewModel 落各自 entry 的
 * ViewModelStore（popUpTo 恒 saveState=true 故跨 Tab 切换存活；登出随导航图销毁全清，
 * 不落 Activity 作用域跨会话残留——U3 接管的两个初衷都保留）。非 HOME Tab 在专属 entry
 * 尚未登记的空窗帧绝不回落 home entry（等待空壳跳板登记），根治首点切 Tab 时在 home 的
 * ViewModelStore 中泄漏幽灵 ViewModel 与双发首屏 API。
 *
 * ### 内存/性能代价（与旧版常驻 Fragment 同款，有意为之）
 * 四屏驻留后其 ViewModel/状态收集照旧运行（collectAsStateWithLifecycle 以 start entry 为
 * owner，≥STARTED 即收集）；懒驻留保证冷启动只组合首 Tab。驻留屏的测量/布局照常参与
 * （旧版隐藏 Fragment 视图 GONE 免布局；此处为保滚动位置不重排，接受常驻布局差量）。
 *
 * 双击当前 Tab 回顶：400ms 内同一 Tab 二击 → TabScrollController 广播，列表页收集后
 * scrollToItem(0) 精确回顶（GUIDE_UI §导航结构）。
 *
 * 覆盖页面入栈隐藏底部导航、返回恢复（GUIDE_UI §导航结构）：按当前路由切换悬浮坞显隐
 * （条件与主线 bottomBar 时代逐字相同）。
 *
 * 路由编码、点击策略、常驻屏和底栏分开维护；本宿主统一持有生命周期 owner
 * 与 saveable 状态，避免跨宿主状态副本。
 */
@Composable
// 规模例外：路由表共用唯一NavController/驻留Tab条目及返回结果交接，不能复制导航状态。
// 纯路由参数/Tab点击决策已有同包函数与单测；窗口动作仍需目标设备验证。
fun QimengNavHost(
    modifier: Modifier = Modifier,
    navController: NavHostController = rememberNavController(),
    sharedUris: List<String> = emptyList(),
    onSharedConsumed: () -> Unit = {},
) {
    val backStackEntry by navController.currentBackStackEntryAsState()
    val currentRoute = backStackEntry?.destination?.route
    val context = LocalContext.current
    val timelineBuffer = remember(context) {
        runCatching {
            EntryPointAccessors.fromApplication(
                context.applicationContext,
                NavDiagnosticsEntryPoint::class.java,
            ).diagnosticTimelineBuffer()
        }.getOrNull()
    }
    DisposableEffect(navController, timelineBuffer) {
        val listener = NavController.OnDestinationChangedListener { _, destination, _ ->
            // 仅记录路由模式名（如 "detail/{assetId}" / "search?q={q}"），严禁记录敏感实参
            val routePattern = destination.route?.takeIf { it.isNotBlank() } ?: return@OnDestinationChangedListener
            timelineBuffer?.recordRoute(routePattern)
        }
        navController.addOnDestinationChangedListener(listener)
        onDispose { navController.removeOnDestinationChangedListener(listener) }
    }
    // 双击回顶的上一击时间戳（400ms 窗口；壳层计时，列表页只听广播）
    var lastTabTapTimeMs by remember { mutableLongStateOf(0L) }
    // 上一次实际执行顶层导航的时间戳（任务L L2 防抖基准；双击回顶不重置此值，
    // 使「回顶后立刻切 Tab」仍受防抖保护）
    var lastNavigateTimeMs by remember { mutableLongStateOf(0L) }

    // ── 外观状态（2026-10-03 悬浮玻璃坞批）：底栏材质档（Activity 作用域单源，与
    //  MainActivity 的 Theme 解析同读一份 DataStore 流）──
    val appearanceViewModel: AppearanceViewModel = hiltViewModel()
    val tabBarMaterial by appearanceViewModel.tabBarMaterial.collectAsStateWithLifecycle()

    // 玻璃坞的 backdrop 采样源：经 :core:ui glass 包封装 [rememberQimengBackdropState]
    // （评审必修 1：Backdrop 库是 :core:ui 的 implementation 依赖，壳层编译类路径不可见
    // ——此前壳层直引库的 rememberLayerBackdrop 属编译必炸的越界直引，现只见包装 API）。
    // base 色取画布底色（主题 background，本分支无极光层，直接作玻璃采样基底）；
    // base 色 drawRect + drawContent()——内容稀疏的屏模糊仍有色彩基底，不透黑，官方
    // Glass Bottom Bar 教程配方；SOLID/CLASSIC 不挂捕获（零开销），backdrop 对象创建无害。
    val canvasBaseColor = MaterialTheme.colorScheme.background
    val backdrop = rememberQimengBackdropState(baseColor = canvasBaseColor)

    // ── 常驻层状态（机制见本函数 KDoc §Tab 常驻层；2026-09-13 根治 Tab 切换闪烁/残留）──
    // 已驻留 Tab，只增不减（对齐旧版 fragmentCache 首访才 add、此后常驻）。rememberSaveable：
    // 进程恢复/旋转后直接恢复驻留集与当前 Tab，恢复帧即显示正确 Tab（与 NavHost 返回栈
    // 恢复同源一致）；登出（主壳离树）随之丢弃，重登录全新开始。
    val visitedTabs = rememberSaveable(
        saver = listSaver<SnapshotStateList<String>, String>(
            save = { it.toList() },
            restore = { it.toMutableStateList() },
        ),
    ) { mutableStateListOf(TopLevelDestination.HOME.route) }
    // 常驻层当前 Tab（可见性翻转依据）。单源=NavHost currentRoute（同步见下方 LaunchedEffect）；
    // 点击时乐观先行（与 navigate 同一重组帧原子生效，值恒与 currentRoute 回流值一致）
    var currentTabRoute by rememberSaveable { mutableStateOf(TopLevelDestination.HOME.route) }
    // 各驻留 Tab 的 rememberSaveable 状态仓（按 route 分键；登出随主壳丢弃）
    val stateHolder = rememberSaveableStateHolder()
    // per-tab owner 数据源（任务U8 根修，机制见本函数 KDoc §常驻层 owner）：Tab 路由 → 该
    // Tab 的 NavBackStackEntry，由 NavHost 内四 Tab 空壳跳板组合时登记。mutableStateMap：
    // restoreState 重建 entry 实例时壳重组刷新映射、常驻层同帧感知换 owner。不可 Saveable
    // （entry 不可序列化）；进程恢复后未重访 Tab 的映射缺席 → 常驻层回落 home entry（安全档）
    val tabEntries = remember { mutableStateMapOf<String, NavBackStackEntry>() }

    /** Tab 登记：首访入列（同帧组合）+ 可见性翻转（bottomBar 点击与 currentRoute 同步共用） */
    fun visitTab(route: String) {
        if (route !in visitedTabs) visitedTabs.add(route)
        currentTabRoute = route
    }

    // Tab 点击统一入口（原 Scaffold bottomBar 的 NavigationBarItem onClick 逻辑逐字迁移；
    // CLASSIC 与玻璃坞两个渲染分支共用，防抖/双击回顶行为不因材质档分叉）
    fun onTabSelected(destination: TopLevelDestination) {
        val now = System.currentTimeMillis()
        // 任务L L2：决策抽纯函数 [resolveTabTapAction]——双击回顶优先（不受防抖限制），
        // 防抖窗内忽略导航，窗后首击放行
        when (
            resolveTabTapAction(
                isCurrentRoute = currentRoute == destination.route,
                nowMs = now,
                lastTapMs = lastTabTapTimeMs,
                lastNavigateMs = lastNavigateTimeMs,
            )
        ) {
            TabTapAction.ScrollToTop ->
                TabScrollController.requestScrollToTop(destination.route)
            TabTapAction.Navigate -> {
                lastNavigateTimeMs = now
                // 常驻层先行登记/翻转（与下方 navigate 同一重组帧原子生效；若等
                // currentRoute 回流再翻则慢一帧=1 帧残留）。乐观值与 currentRoute
                // 回流值恒等，LaunchedEffect 同步为 no-op
                visitTab(destination.route)
                navigateTopLevel(navController, destination)
            }
            TabTapAction.Ignore -> Unit
        }
        lastTabTapTimeMs = now
    }

    // 状态单源同步（KDoc §状态单源）：NavHost currentRoute → 常驻层单向收敛。兜底系统返回
    // 回到某 Tab、进程恢复后栈顶为非 home Tab 等场景；点击路径经此为 no-op（乐观值=回流值）
    LaunchedEffect(currentRoute) {
        val route = currentRoute
        if (route != null && route in topLevelRoutes) {
            visitTab(route)
        }
    }

    // pushed 路由在顶（覆盖屏/详情）：常驻层与 NavHost 之间需不透明幕帘（见内容区注释）
    val overlayRouteShowing = currentRoute != null && currentRoute !in topLevelRoutes

    // 系统分享接收（M4-5）：未消费的分享 URI 存在即进上传流（登录后才可达——本组合在 LoggedIn 分支）
    LaunchedEffect(sharedUris) {
        if (sharedUris.isNotEmpty()) {
            navController.navigate(Routes.UPLOAD) { launchSingleTop = true }
        }
    }

    // 2026-10-03 悬浮坞改造：Scaffold 不再有 bottomBar 槽——底栏改为内容层之上的悬浮
    // 独立层（zIndex=3），内容延伸到屏底、从坞身后滚过。innerPadding 只吃 top+horizontal
    // （bottom 置 0），嵌套内容（NavHost/常驻层）按官方 padding+consume 范式消费同一份
    // 让位（consume 防覆盖页内嵌 TopAppBar 双份状态栏留白，与主线口径一致）。
    Scaffold(
        modifier = modifier.softDaylightBackground(),
        containerColor = androidx.compose.ui.graphics.Color.Transparent,
        // 透明容器不能依赖 contentColorFor 推导；显式保持原主题文字色，避免深色标题变黑。
        contentColor = MaterialTheme.colorScheme.onBackground,
    ) { innerPadding ->
        val layoutDirection = LocalLayoutDirection.current
        val topSidePadding = PaddingValues(
            top = innerPadding.calculateTopPadding(),
            start = innerPadding.calculateStartPadding(layoutDirection),
            end = innerPadding.calculateEndPadding(layoutDirection),
        )
        Box(modifier = Modifier.fillMaxSize()) {
            // ── 极光氛围底：本评估分支不渲染（用户拍板「老UI+纯玻璃坞」——极光/玻璃卡/
            //  搜索胶囊等全量玻璃语言不在本包，坞的玻璃直接以主题 background 为采样基底）──

            // ── 内容层：NavHost + 常驻层。玻璃材质档挂 layerBackdrop 捕获（官方教程配方，
            //  坞的 drawBackdrop 采样此层）；SOLID/CLASSIC 零捕获零开销 ──
            // 顶部让位不在此层挂（2026-10-03 移植返工）：本 Box 是新增嵌套层，若在此
            // padding+consume，内层 NavHost 非 detail 分支与常驻层各自再消费同一份
            // topSidePadding，Tab 屏顶部吃双份状态栏高度=「上方多一块空白、内容下沉」
            //（d10e096f 与评估线同构同病，真机两次复现报修）。让位范式维持老主线同构：
            // 只由 NavHost 非 detail 分支与常驻层消费，detail 沉浸式全屏不受影响。
            Box(
                modifier = Modifier
                    .zIndex(0f)
                    .then(
                        if (tabBarMaterial.usesBackdrop) {
                            Modifier.qimengBackdropSource(backdrop)
                        } else {
                            Modifier
                        },
                    ),
            ) {
                NavHost(
                    navController = navController,
                    startDestination = TopLevelDestination.HOME.route,
            // 任务L L2（拍板 #2「NavHost 顶层切换确保无 enter/exit 转场动画叠影」）：
            // Navigation Compose 2.7+ 默认转场为 crossfade（新页 fadeIn 220ms 延迟 90ms 叠着
            // 旧页 fadeOut）——快速切 Tab 时新旧两页同屏，正是用户「叠屏/延迟消失」观感的
            // 动画根因。旧版 Fragment show/hide 无转场，故四处转场为瞬时切换；覆盖页/详情页
            // 进出同样瞬时（旧版同为无转场观感）。与防抖双保险，防叠加。
            // 任务U9（2026-09-14）：None → fade*（snap()）——「无动画属性」≠「零时长」：
            // None 下进出两页在整个转场存续期都以全不透明同屏，转场只要因任何原因滞留
            // >1 帧（navigation 2.10 转场内部状态、release 包慢帧），就呈现用户实测的
            // 「退出后旧页内容叠层残留 1~2s 才消失」（release 包逐帧实证）。snap() 第一帧
            // 即把退出页 alpha 硬置 0/进入页置 1：无论转场滞留多久都无叠影，视觉仍是
            // 瞬时交换，L2 拍板口径不变。
            // 历史（2026-10-03）曾因半透明玻璃卡叠影临时退回全路由 snap；
            // 现已为所有 pushed 覆盖路由统一包裹 OpaqueOverlayRoute 不透明主题底幕，
            // 四 Tab 跳板与详情兄弟滑切维持 0ms snap 瞬切（零叠影零闪烁），
            // pushed 覆盖路由与详情页安全启用 QimengMotion 平滑进退场（约 200ms）。
            enterTransition = {
                val from = initialState.destination.route
                val to = targetState.destination.route
                when {
                    isTopLevelRoute(from) && isTopLevelRoute(to) -> fadeIn(snap())
                    from == DetailRoutes.DETAIL_ROUTE && to == DetailRoutes.DETAIL_ROUTE -> fadeIn(snap())
                    to == DetailRoutes.DETAIL_ROUTE -> QimengMotion.detailEnter()
                    isTopLevelRoute(to) -> fadeIn(snap())
                    else -> QimengMotion.overlayEnter()
                }
            },
            exitTransition = {
                val from = initialState.destination.route
                val to = targetState.destination.route
                when {
                    isTopLevelRoute(from) && isTopLevelRoute(to) -> fadeOut(snap())
                    from == DetailRoutes.DETAIL_ROUTE && to == DetailRoutes.DETAIL_ROUTE -> fadeOut(snap())
                    isTopLevelRoute(from) -> fadeOut(snap())
                    else -> QimengMotion.overlayExit()
                }
            },
            popEnterTransition = {
                val from = initialState.destination.route
                val to = targetState.destination.route
                when {
                    isTopLevelRoute(from) && isTopLevelRoute(to) -> fadeIn(snap())
                    from == DetailRoutes.DETAIL_ROUTE && to == DetailRoutes.DETAIL_ROUTE -> fadeIn(snap())
                    isTopLevelRoute(to) -> fadeIn(snap())
                    else -> QimengMotion.overlayPopEnter()
                }
            },
            popExitTransition = {
                val from = initialState.destination.route
                val to = targetState.destination.route
                when {
                    isTopLevelRoute(from) && isTopLevelRoute(to) -> fadeOut(snap())
                    from == DetailRoutes.DETAIL_ROUTE && to == DetailRoutes.DETAIL_ROUTE -> fadeOut(snap())
                    from == DetailRoutes.DETAIL_ROUTE -> QimengMotion.detailPopExit()
                    isTopLevelRoute(from) -> fadeOut(snap())
                    else -> QimengMotion.overlayPopExit()
                }
            },
            // X1 根修 + 平滑转场零跳变（2026-12-25）：NavHost 本身恒定全屏铺开，不再按
            // currentRoute 在转场首帧动态切换共享 padding（否则 Detail ↔ 覆盖页/Tab
            // 180-220ms 动画期新旧两页同步瞬移状态栏高度并露缝）；状态栏/侧边让位下沉至
            // 每个非详情 OpaqueOverlayRoute 不透明底幕内部（Detail 传 topSidePadding = null
            // 由详情 chrome 自管 edge-to-edge），使进退场全程 insets 恒定且顶缘零露缝。
            modifier = Modifier,
        ) {
            // ── 四 Tab 路由 = 空壳跳板（机制见本函数 KDoc §Tab 常驻层）──
            // 真实屏不再由 NavHost 渲染：NavHost 换 destination 的「旧屏出树+新屏全量组合」
            // 交换窗口正是 Tab 切换闪烁/残留的根因；空壳让 Tab↔Tab 切换退化为空壳到空壳，
            // 真实屏的显示翻转由常驻层完成，全程零屏离树。NavHost 仍保留 Tab 路由：承担
            // 路由/返回栈/saveState/restoreState 语义，底栏显隐仍按 currentRoute 判定。
            composable(TopLevelDestination.HOME.route) { entry ->
                // 空壳：HomeScreen 真身在常驻层 [ResidentTabScreen] 按 route 渲染；
                // 壳组合即登记 entry（per-tab owner，任务U8 根修）
                tabEntries[TopLevelDestination.HOME.route] = entry
            }
            composable(TopLevelDestination.ALL.route) { entry ->
                // 空壳：AllScreen 真身同上
                tabEntries[TopLevelDestination.ALL.route] = entry
            }
            composable(TopLevelDestination.STATS.route) { entry ->
                // 空壳：StatsScreen 真身同上
                tabEntries[TopLevelDestination.STATS.route] = entry
            }
            composable(TopLevelDestination.SETTINGS.route) { entry ->
                // 空壳：SettingsScreen 真身同上
                tabEntries[TopLevelDestination.SETTINGS.route] = entry
            }
            composable(
                route = Routes.SEARCH,
                arguments = listOf(
                    navArgument(Routes.KEY_SEARCH_QUERY) {
                        type = NavType.StringType
                        defaultValue = ""
                    },
                ),
            ) { entry ->
                OpaqueOverlayRoute(topSidePadding = topSidePadding) {
                    SearchScreen(
                        initialQuery = entry.arguments?.getString(Routes.KEY_SEARCH_QUERY)
                            ?.takeUnless { it.isBlank() },
                        onBack = { navController.popBackStack() },
                        onOpenAsset = { assetId ->
                            navController.navigate(DetailRoutes.detailRoute(assetId))
                        },
                    )
                }
            }
            composable(
                route = Routes.FAVORITE,
            ) {
                OpaqueOverlayRoute(topSidePadding = topSidePadding) {
                    FavoriteScreen(
                        onBack = { navController.popBackStack() },
                        onOpenAsset = { assetId ->
                            navController.navigate(DetailRoutes.detailRoute(assetId))
                        },
                    )
                }
            }
            composable(
                route = Routes.HISTORY,
            ) {
                OpaqueOverlayRoute(topSidePadding = topSidePadding) {
                    HistoryScreen(
                        onBack = { navController.popBackStack() },
                        onOpenAsset = { assetId ->
                            navController.navigate(DetailRoutes.detailRoute(assetId))
                        },
                    )
                }
            }
            composable(
                route = Routes.AUTHORS,
            ) {
                OpaqueOverlayRoute(topSidePadding = topSidePadding) {
                    AuthorScreen(
                        onBack = { navController.popBackStack() },
                        // 行点击进作者集合页（任务G G1b 接线：Web /app/collection/author/{name}
                        // 等价物；路由带 id+名字双参数，见 AuthorCollectionRoutes 注释）
                        onAuthorClick = { authorId, displayName ->
                            navController.navigate(
                                AuthorCollectionRoutes.authorCollectionRoute(authorId, displayName),
                            )
                        },
                    )
                }
            }
            // 作者集合页（任务G G1b）：路由契约单源在 feature:author（DetailRoutes 同范式，
            // feature 禁依赖 :app，壳层反向引用合法）；路由参数由页面 ViewModel 经
            // SavedStateHandle 读取，此处无需展开 arguments。
            composable(
                route = AuthorCollectionRoutes.AUTHOR_COLLECTION_ROUTE,
            ) {
                OpaqueOverlayRoute(topSidePadding = topSidePadding) {
                    AuthorCollectionScreen(
                        onBack = { navController.popBackStack() },
                        onOpenAsset = { assetId ->
                            navController.navigate(DetailRoutes.detailRoute(assetId))
                        },
                    )
                }
            }
            composable(Routes.UPLOAD) {
                OpaqueOverlayRoute(topSidePadding = topSidePadding) {
                    UploadScreen(
                        sharedUris = sharedUris,
                        onSharedConsumed = onSharedConsumed,
                        onDone = { navController.popBackStack() },
                        onOpenLibraries = { navController.navigate(Routes.LIBRARY_MANAGE) },
                        onOpenArchiveSettings = { navController.navigate(Routes.INBOX) },
                    )
                }
            }
            // 服务器设置子页（U10-4）：设置页「服务器」入口行进本页；pushed 覆盖页——
            // 底栏隐藏与幕帘由既有 currentRoute 机制自动生效，无需额外处理
            composable(Routes.SERVER) {
                OpaqueOverlayRoute(topSidePadding = topSidePadding) {
                    ServerSettingsScreen(
                        onBack = { navController.popBackStack() },
                    )
                }
            }
            // 上传归档文件夹设置子页（StagingRepository.archivePath；pushed 覆盖页）
            composable(Routes.INBOX) {
                OpaqueOverlayRoute(topSidePadding = topSidePadding) {
                    InboxSettingsScreen(
                        onBack = { navController.popBackStack() },
                    )
                }
            }
            // 数据管理 hub（U10-6）：上传/库管理/归档目录/作者 TXT 导入/词表维护/缩略图缓存 + 离线事件同步
            composable(Routes.DATA_MANAGE) {
                OpaqueOverlayRoute(topSidePadding = topSidePadding) {
                    DataManageScreen(
                        onBack = { navController.popBackStack() },
                        onOpenUpload = { navController.navigate(Routes.UPLOAD) },
                        onOpenLibraryManage = { navController.navigate(Routes.LIBRARY_MANAGE) },
                        onOpenArchiveSettings = { navController.navigate(Routes.INBOX) },
                        onOpenAuthorTxtImport = { navController.navigate(Routes.AUTHOR_TXT_IMPORT) },
                        onOpenThumbCache = { navController.navigate(Routes.THUMBNAIL_CACHE) },
                        onOpenVocabularyEdit = { navController.navigate(Routes.VOCABULARY_EDIT) },
                    )
                }
            }
            // 库管理子页（U10-6）：库表 + 注册媒体目录表单（Web 文件管理页对齐物）
            composable(Routes.LIBRARY_MANAGE) {
                OpaqueOverlayRoute(topSidePadding = topSidePadding) {
                    LibraryManageScreen(
                        onBack = { navController.popBackStack() },
                    )
                }
            }
            // 作者 TXT 导入子页（U10-6b）：片段列表 + 选 TXT 导入 + 移除/重放
            // （Web TxtAuthorImportCard 对齐物）
            composable(Routes.AUTHOR_TXT_IMPORT) {
                OpaqueOverlayRoute(topSidePadding = topSidePadding) {
                    AuthorTxtImportScreen(
                        onBack = { navController.popBackStack() },
                    )
                }
            }
            // 缩略图缓存子页（2026-09-16 用户反馈）：缩略图生成进度 + 缓存上限档位合并页
            // （自我的页「缓存区」QuotaCard 迁入 feature:manage；pushed 覆盖页，底栏隐藏
            // 与幕帘由既有 currentRoute 机制自动生效）
            composable(Routes.THUMBNAIL_CACHE) {
                OpaqueOverlayRoute(topSidePadding = topSidePadding) {
                    ThumbnailCacheScreen(
                        onBack = { navController.popBackStack() },
                    )
                }
            }
            // 词表维护子页（ADR-0035）：直连当前已连接服务端检索词表编辑（内存编辑 + 整体保存）
            composable(Routes.VOCABULARY_EDIT) {
                OpaqueOverlayRoute(topSidePadding = topSidePadding) {
                    VocabularyEditScreen(
                        onBack = { navController.popBackStack() },
                    )
                }
            }
            // 统计详情页（任务I I3）：路由契约单源在 feature:stats（DetailRoutes/AuthorCollectionRoutes
            // 同范式），mode/range 参数由页面 ViewModel 经 SavedStateHandle 读取，此处无需展开 arguments
            composable(StatsDetailRoutes.STATS_DETAIL_ROUTE) {
                OpaqueOverlayRoute(topSidePadding = topSidePadding) {
                    // 统计族跳转回调组单源（RES R1 去重，构造见 [statsNavLinks]）
                    val links = statsNavLinks(navController)
                    StatsDetailScreen(
                        onBack = { navController.popBackStack() },
                        // 任务J J1 详情页跳转链（GUIDE_UI L218-224）：seconds 榜条目→详情页
                        // （批次上下文已由 StatsDetailViewModel.enterDetail 写入 Top20 快照）、
                        // 作者条目→作者集合页、标签条目→搜索页携词
                        onOpenAsset = links.onOpenAsset,
                        onOpenAuthor = links.onOpenAuthor,
                        onOpenTagSearch = links.onOpenTagSearch,
                    )
                }
            }
            // 详情页（M4-3）：滑切换件的返回栈语义=popUpTo 换顶、栈深恒 1（见 onOpenAsset
            // 内注释；任务Z Z5 对齐旧版单实例语义。launchSingleTop 不适用：换件必须生成
            // 全新 entry，W7 沉浸交接单依赖新实例 rememberSaveable 初值链消费）。
            composable(
                route = DetailRoutes.DETAIL_ROUTE,
            ) { entry ->
                OpaqueOverlayRoute {
                    DetailScreen(
                        assetId = entry.arguments?.getString(DetailRoutes.KEY_ASSET_ID).orEmpty(),
                        onBack = { navController.popBackStack() },
                        onOpenAsset = { assetId ->
                            // 兄弟资产滑动换件：批次清单就是当前清单（任务W W3 推荐栏退役后
                            // 壳层只管导航，无换批语义）。
                            // 任务Z Z5（2026-09-12 用户反馈 #4「旧版左右滑动完依旧可以直接返回
                            // 主页，新版是返回上一个」）：旧版=单 Fragment moveBy 原地换内容，按
                            // 返回恒 closeDetail→popBackStack 回来路页（MediaDetailFragment.kt
                            // :232-236/:757-769）；新版此前 push 叠栈=滑 N 次栈里 N 个 detail 实例、
                            // 返回回上一个，与旧版相悖（GUIDE_UI L278「浏览历史栈」经调研在旧代码
                            // 中并无实现，该规格行过期记档）。popUpTo(模式串, inclusive)=先弹掉
                            // 栈顶当前 detail 再 push 新实例，栈深恒 1：返回=pop 回来路页（首页/
                            // 搜索/作者集合…），逐字对齐旧版，顺带根治滑切叠栈增长。popUpTo(route)
                            // 对模式串的匹配已核 navigation 2.9.8 字节码：NavDestinationImpl
                            // .hasRoute 首分支=destination.route 精确等值（与 X1 isDetailDestination
                            // 同机制），与实例参数无关，栈顶 detail 必命中；万一未命中仅日志降级
                            // 「Ignoring popBackStack」且 navigate 照常 push，无崩溃风险。
                            // W7 沉浸交接单不受影响：换件目标仍是全新 entry，rememberSaveable
                            // 初值链照常消费置位；返回恢复的旧实例不走该链（W7 原语义）。
                            navController.navigate(DetailRoutes.detailRoute(assetId)) {
                                popUpTo(DetailRoutes.DETAIL_ROUTE) { inclusive = true }
                            }
                        },
                        // 作者 Sheet「进入作者主页」进作者集合页（任务G G1b 接线；原始名不带 ·COS 后缀）
                        onOpenAuthor = { authorId, displayName ->
                            navController.navigate(
                                AuthorCollectionRoutes.authorCollectionRoute(authorId, displayName),
                            )
                        },
                        // 作者 Sheet「编辑作者与来源」进资产编辑页（2026-09-25 上传挂靠退役批）
                        onEditAsset = { assetId ->
                            navController.navigate(AssetEditRoutes.assetEditRoute(assetId))
                        },
                        // 作者编辑返回结果信号（2026-10-11，Navigation 标准「返回结果」模式）：
                        // 置位侧在下方编辑路由的 onSaved。getStateFlow 绑本详情 entry 的
                        // savedStateHandle（勿挂 start entry——常驻层 home entry 与本页无关，
                        // 见本函数 KDoc §常驻层 owner）；消费回执写回同一 handle 复位
                        authorsEdited = entry.savedStateHandle
                            .getStateFlow(DetailRoutes.KEY_AUTHORS_EDITED, false)
                            .collectAsStateWithLifecycle(),
                        onAuthorsEditedConsumed = {
                            entry.savedStateHandle[DetailRoutes.KEY_AUTHORS_EDITED] = false
                        },
                    )
                }
            }
            // 资产编辑页（2026-09-25）：路由契约单源在 feature:detail（DetailRoutes 同范式），
            // assetId 参数由 AssetEditViewModel 经 SavedStateHandle 读取，此处无需展开 arguments。
            // pushed 覆盖页——底栏隐藏与幕帘由既有 currentRoute 机制自动生效
            composable(AssetEditRoutes.ASSET_EDIT_ROUTE) {
                OpaqueOverlayRoute(topSidePadding = topSidePadding) {
                    AssetEditScreen(
                        onBack = { navController.popBackStack() },
                        // 保存成功返回与手动返回同一条 pop 路径（语义分开供页面注入）。
                        // 保存成功先把「作者已编辑」结果位写到上一 entry（详情页，push 链必然
                        // 是它）再 pop——详情页据此回读，加新作者返回即可见（缺此位用户返回
                        // 会看到旧作者列表）；手动返回不置位（无改动不需要回读）
                        onSaved = {
                            navController.previousBackStackEntry
                                ?.savedStateHandle
                                ?.set(DetailRoutes.KEY_AUTHORS_EDITED, true)
                            navController.popBackStack()
                        },
                    )
                }
            }
        }

        // ── 常驻层（机制见本函数 KDoc §Tab 常驻层）──
        // 声明在 NavHost 之后但 zIndex(-1) 压其下：z 序由 zIndex 决定，与声明序无关；
        // 声明序只用于保证下方 owner 解析时 NavHost 已组合（graph 于首个组合内置好，
        // navigation 2.8+ Ieb7be）。空壳 Tab 全透明放行 → 当前 Tab 可见可点；
        // pushed 屏不透明自覆盖（透明根容器由幕帘补底）。
        //
        // 常驻层 owner（KDoc §常驻层 owner，任务U8 根修）：**per-tab**——每个驻留 Tab 屏
        // provide 自己的 NavBackStackEntry（[tabEntries] 由四 Tab 空壳跳板登记；U3 初版
        // 统一 provide home entry 的实现在非首页 Tab 置顶时因 home entry=CREATED 停摆全部
        // 状态收集，即「相册点击无响应/统计首载卡死」根因，详见 KDoc）。entry 尚未登记的
        // 帧（进程恢复后未重访的 Tab）回落 home entry；graph 未就绪（residentEntry==null）
        // 的帧不组合 Tab 屏：绝不允许任何一帧在 Activity owner 下建 Tab VM（否则 owner 换手
        // 后 VM 双实例+泄漏）
        val currentEntryId: String? = navController.currentBackStackEntry?.id
        // Suppress 依据：lint 只认 NavBackStackEntry 对象本体作 key；本处持有的是 start 目的地
        // entry（popUpTo(start){saveState} 永不弹出、id 恒定），String id 作 key 与对象 key
        // 语义等价，无「entry 被弹后悬持失效」风险（该风险正是此 lint 的守护对象）
        @Suppress("UnrememberedGetBackStackEntry")
        val residentEntry: NavBackStackEntry? = remember(currentEntryId) {
            if (currentEntryId != null) {
                navController.getBackStackEntry(TopLevelDestination.HOME.route)
            } else {
                null
            }
        }
        // 约束链 = 原 NavHost 非 detail 分支的 modifier 逐字迁移（padding → consume 同序）：
        // 常驻 Tab 屏的布局约束与改前在 NavHost 内容区时完全一致（同宽高、同 padding/insets
        // 消耗链——本任务最大的坑，逐行对照迁移；2026-10-03 起与内容层同步改吃 top+horizontal
        // 让位，bottom=0）；NavHost 自身的 isDetailDestination 条件 modifier 原样保留，
        // 与常驻层互不影响（Tab 屏原本就只在非 detail 约束下可见过）
        Box(
            modifier = Modifier
                .zIndex(-1f)
                .padding(topSidePadding)
                .consumeWindowInsets(topSidePadding)
        ) {
            // graph 未就绪（residentEntry==null）的帧不组合 Tab 屏：见上方 owner 注释。
            // 正常路径（首个组合内 graph 已内置）恒非空，此门控不可见
            if (residentEntry != null) {
                visitedTabs.forEach { tabRoute ->
                    key(tabRoute) {
                        // per-tab owner 落位：仅 HOME 允许回落 residentEntry；非 HOME Tab 在
                        // tabEntries[tabRoute] 尚未登记的空窗帧绝不回落 home entry，彻底消除
                        // 首点切 Tab 时在 HOME ViewModelStore 中泄漏幽灵 ViewModel 与双发请求。
                        val registeredEntry = tabEntries[tabRoute]
                        val tabOwner = resolveResidentTabOwner(
                            tabRoute = tabRoute,
                            homeRoute = TopLevelDestination.HOME.route,
                            registeredEntry = registeredEntry,
                            residentEntry = residentEntry,
                        )
                        if (tabOwner != null) {
                            // ── 死 owner 门控（2026-09-29 闪退根修）──
                            // 切 Tab = popUpTo(start){saveState} 即销毁旧 entry 对象（其状态/VM
                            // store 由 NavController saveState 保留，重访 restoreState 时恢复）；
                            // 空壳跳板只在组合时登记、销毁不清理——tabEntries 从此挂着死 entry
                            // 给隐藏屏当 owner。隐藏屏任意一次重组（返回该 Tab 的同帧竞速、或任
                            // 何绕过已停摆生命周期的失效）都会让 hiltViewModel() 在死 owner 上
                            // 解析 ViewModel → IllegalStateException 闪退（实机两次 data_app_crash
                            // 同签名：AllScreen 于 NavBackStackEntry destroyed 后解析 VM）。
                            // 这里把「entry 死亡」转成快照状态：死亡当帧即把该 Tab 真身撤出组合
                            // （SaveableStateHolder 保留 rememberSaveable，重访经跳板重登记新
                            // entry 后原样复活）；entry 存活期照常常驻，owner 语义不变。
                            // 为什么必须走观察者而不是重组时读 currentState：lifecycle 状态不
                            // 是快照状态，销毁本身不会触发重组——不加观察者，门控只在「下一次
                            // 重组」才生效，恰好漏掉致崩的那次。
                            var ownerAlive by remember(tabOwner) {
                                mutableStateOf(tabOwner.lifecycle.currentState != Lifecycle.State.DESTROYED)
                            }
                            DisposableEffect(tabOwner) {
                                val observer = LifecycleEventObserver { _, event ->
                                    if (event == Lifecycle.Event.ON_DESTROY) ownerAlive = false
                                }
                                tabOwner.lifecycle.addObserver(observer)
                                onDispose { tabOwner.lifecycle.removeObserver(observer) }
                            }
                            val isCurrentTab = tabRoute == currentTabRoute
                            CompositionLocalProvider(
                                LocalLifecycleOwner provides tabOwner,
                                LocalViewModelStoreOwner provides tabOwner,
                            ) {
                                Box(
                                    modifier = Modifier
                                        .fillMaxSize()
                                        .zIndex(if (isCurrentTab) 1f else 0f)
                                        .then(
                                            if (isCurrentTab) {
                                                Modifier
                                            } else {
                                                // 隐藏 Tab 三重隔离：不绘制（alpha=0）+ a11y 不可达
                                                // （对齐旧版 hide 的 GONE）+ 触摸死层（下方兜底）
                                                Modifier
                                                    .graphicsLayer { alpha = 0f }
                                                    .clearAndSetSemantics { }
                                            }
                                        ),
                                ) {
                                    stateHolder.SaveableStateProvider(tabRoute) {
                                        if (ownerAlive) {
                                            ResidentTabScreen(
                                                route = tabRoute,
                                                navController = navController,
                                                glassEnabled = tabBarMaterial.usesBackdrop,
                                            )
                                        }
                                    }
                                    // 触摸死层：Compose 命中测试中「无 pointer input 的节点」不拦截触摸——
                                    // 当前 Tab 的非交互区（如顶栏留白）下压会命中隐藏 Tab 的可交互节点
                                    // （幽灵点击/滚动）。死层盖在隐藏屏之上（声明在后=子级 z 更高）全量吞
                                    // 事件，隐藏屏由此不可点（「双重保险不可点」的落点）
                                    if (!isCurrentTab) {
                                        Box(modifier = Modifier.fillMaxSize().blockTouches())
                                    }
                                }
                            }
                        }
                    }
                }
            }
            // 输入隔离层：pushed 路由在顶时仅拦截穿透触摸（不再叠实色幕帘——各覆盖页均已由
            // OpaqueOverlayRoute 自带不透明底幕，滑入/缩放退场期间可自然揭示常驻 Tab 且零叠影）。
            if (overlayRouteShowing) {
                Box(
                    modifier = Modifier
                        .fillMaxSize()
                        .zIndex(2f)
                        .blockTouches(),
                )
            }
            }
            }

            // ── 悬浮底栏（2026-10-03 悬浮坞改造）：内容层之上的独立悬浮层（zIndex=3 压过
            //  常驻层/幕帘所在内容层），bottom 对齐。显隐条件沿主线 bottomBar 逐字保留：
            //  覆盖页入栈隐藏、返回恢复。CLASSIC 材质渲染主线现行 M3 NavigationBar（保底
            //  回退档，行为逐字）；其余材质渲染玻璃坞（坞点击走共用 [onTabSelected]，
            //  防抖/双击回顶行为与主线零差异）。坞必须挂在内容层之外（外层 Box 直接子级）：
            //  内容层挂 layerBackdrop 捕获，坞若在其内会被采样进自己的 backdrop ──
            if (currentRoute == null || currentRoute in topLevelRoutes) {
                when (tabBarMaterial) {
                    TabBarMaterial.CLASSIC -> ClassicBottomBar(
                        currentRoute = currentRoute,
                        onSelect = { destination -> onTabSelected(destination) },
                        modifier = Modifier
                            .align(Alignment.BottomCenter)
                            .zIndex(3f),
                    )
                    else -> FloatingTabDock(
                        items = TopLevelDestination.entries.map { destination ->
                            GlassNavItem(
                                label = stringResource(destination.labelRes),
                                icon = destination.icon,
                            )
                        },
                        selectedIndex = TopLevelDestination.entries
                            .indexOfFirst { it.route == currentRoute }
                            .coerceAtLeast(0),
                        onSelect = { index ->
                            onTabSelected(TopLevelDestination.entries[index])
                        },
                        material = tabBarMaterial,
                        backdrop = backdrop,
                        modifier = Modifier
                            .align(Alignment.BottomCenter)
                            .zIndex(3f),
                    )
                }
            }
        }
    }
}

/**
 * 常驻 Tab 宿主 owner 解析纯函数：
 * 仅 [homeRoute] 在空壳尚未登记时允许回落 [residentEntry]；其余 Tab 必须等待自身 [registeredEntry]
 * 就绪后再挂载，避免首点切 Tab 的 1 帧空窗在 HOME ViewModelStore 内泄漏幽灵 ViewModel。
 */
internal fun <T> resolveResidentTabOwner(
    tabRoute: String,
    homeRoute: String,
    registeredEntry: T?,
    residentEntry: T?,
): T? = if (tabRoute == homeRoute) {
    registeredEntry ?: residentEntry
} else {
    registeredEntry
}

/** 顶层路由集合（底栏可见性判定用） */
private val topLevelRoutes = TopLevelDestination.entries.map { it.route }.toSet()

private fun isTopLevelRoute(route: String?): Boolean = route != null && route in topLevelRoutes

/**
 * 所有 pushed 覆盖路由的统一不透明主题底幕：
 * - 先铺满全屏不透明背景并挂 `.blockTouches()`（退场动画窗口期及多层覆盖页零触摸穿透）；
 * - 非详情页传入 [topSidePadding] 在底幕之内做 padding+consume（状态栏区域被不透明底幕完整遮盖，
 *   进退场动画全程 insets 恒定，不因共享 NavHost 条件切换而跳变或顶缘露缝）；
 * - 详情页传 `topSidePadding = null` 保持 edge-to-edge 全屏由自身 chrome 接管。
 */
@Composable
private fun OpaqueOverlayRoute(
    topSidePadding: PaddingValues? = null,
    content: @Composable () -> Unit,
) {
    Box(
        modifier = Modifier
            .fillMaxSize()
            .background(MaterialTheme.colorScheme.background)
            .blockTouches()
            .then(
                if (topSidePadding != null) {
                    Modifier
                        .padding(topSidePadding)
                        .consumeWindowInsets(topSidePadding)
                } else {
                    Modifier
                },
            ),
    ) {
        content()
    }
}

/**
 * 统计族（统计页/统计详情页）详情跳转回调组（RES R1 去重）：两页的三回调接线原本逐字重复，
 * 收敛为参数对象单源构造——后续统计族新增跳转链只改 [statsNavLinks] 一处。
 */
internal data class StatsNavLinks(
    val onOpenAsset: (assetId: String) -> Unit,
    val onOpenAuthor: (authorId: String, displayName: String) -> Unit,
    val onOpenTagSearch: (tag: String) -> Unit,
)

/** 以 navController 构造统计族跳转回调组（路由串单源：DetailRoutes/AuthorCollectionRoutes/Routes） */
internal fun statsNavLinks(navController: NavHostController): StatsNavLinks = StatsNavLinks(
    onOpenAsset = { assetId -> navController.navigate(DetailRoutes.detailRoute(assetId)) },
    onOpenAuthor = { authorId, displayName ->
        navController.navigate(AuthorCollectionRoutes.authorCollectionRoute(authorId, displayName))
    },
    // 修复E（2026-09-14）：launchSingleTop——标签行连点时同路由压栈双实例（返回须退两层），
    // 单顶把重复导航收敛到既有栈顶实例
    onOpenTagSearch = { tag -> navController.navigate(Routes.searchRoute(tag)) { launchSingleTop = true } },
)

/** 导航层诊断时间线入口（`BL-DIAG-1`）：记录路由模式变更，保持 `MainViewModel` 与宿主签名零耦合。 */
@EntryPoint
@InstallIn(SingletonComponent::class)
internal interface NavDiagnosticsEntryPoint {
    fun diagnosticTimelineBuffer(): DiagnosticTimelineBuffer
}
