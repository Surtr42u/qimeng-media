package media.qimeng.app.feature.detail.video

import android.content.Context
import android.graphics.Color
import android.graphics.PorterDuff
import android.graphics.PorterDuffColorFilter
import android.graphics.Rect
import android.graphics.Typeface
import android.graphics.drawable.ClipDrawable
import android.graphics.drawable.GradientDrawable
import android.graphics.drawable.LayerDrawable
import android.os.SystemClock
import android.util.AttributeSet
import android.view.GestureDetector
import android.view.Gravity
import android.view.MotionEvent
import android.view.SurfaceView
import android.view.TextureView
import android.view.View
import android.widget.FrameLayout
import android.widget.HorizontalScrollView
import android.widget.ImageView
import android.widget.LinearLayout
import android.widget.SeekBar
import android.widget.TextView
import android.widget.PopupWindow
import androidx.core.view.isVisible
import androidx.core.view.ViewCompat
import androidx.core.view.WindowInsetsCompat
import androidx.media3.common.C
import androidx.media3.common.PlaybackException
import androidx.media3.common.Player
import androidx.media3.common.VideoSize
import androidx.media3.exoplayer.ExoPlayer
import androidx.media3.exoplayer.SeekParameters
import androidx.media3.ui.AspectRatioFrameLayout
import androidx.media3.ui.CaptionStyleCompat
import androidx.media3.ui.PlayerView
import media.qimeng.app.feature.detail.R
import media.qimeng.app.feature.detail.TimelineTagColors
import kotlin.math.abs
import kotlin.math.max
import androidx.media3.common.util.UnstableApi
import kotlin.math.min

/**
 * B 站式视频播放器控件（ADR-0014 例外③「复杂自绘控件 AndroidView 互操作桥接」的搬运件，
 * 已入 3c 交付报告桥接清单）。
 *
 * 来源：旧项目 QimengMedia `app/src/main/java/com/qimeng/media/ui/detail/BiliPlayerView.kt`
 * （837 行）**整文件搬运**；手势参数为冻结口径（G1~G9，参数=旧版实测），禁止随手改参。
 * 适配点（其余逐行原样，旧注释保留）：
 *   ① 包名/R 资源改指本模块（`media.qimeng.app.feature.detail`）；
 *   ② [TimelineTagEntity] 由旧 Room 实体剥离为同包纯数据类（字段不变）；
 *   ③ G4 拖进度自适应上限抽为 [gestureSeekCapMs] 纯函数（同包，行为不变）；
 *   ④ G7 倍速档位/按钮文案抽为 [PLAYER_SPEED_TIERS]/[speedButtonText] 纯函数（行为不变）；
 *   ⑤ G6 全屏按钮门禁已于 D2 删除（是否放行由 Compose 侧 [VideoFullscreenStateMachine]
 *      裁决，覆盖 GUIDE_UI 旧句「仅横屏视频可全屏」的门禁实现；D2 曾按两级全屏放开
 *      全类型可点，已被 2026-09-09 拍板 #23 推翻——现行单级横屏全屏，仅横屏视频可触发，
 *      竖屏视频无反应旧版同款），并补画面交接三件套 [setPlayer] adopt / [rebindPlayer] /
 *      [detachPlayer]（视频全屏覆盖层与排版态视图共用同一 ExoPlayer）。
 *   ⑥ W5 #50（2026-09-12 用户拍板「可以修复」=解冻令）总时长卡 00:00 最小修复：全屏覆盖层
 *      新建本视图以 adopt=true 挂同一播放器时，STATE_READY 转换早已发生（Player.Listener
 *      只报状态*变化*），原「总时长仅 READY 分支赋值」在新视图上永不触发 → 全屏态恒 00:00
 *      （2026-09-12 主会话实测复现；排版态正常系其挂载先于 prepare、赶得上 READY 转换）。
 *      修法=[setPlayer] 挂载即按「时长可用」判定补同步一次；判定与格式化抽为
 *      PlayerMath.totalDurationText/formatDurationMs 纯函数（formatMs 改委托，行为不变），
 *      单测锁定于 PlayerMathTest。其余逐行原样。
 *   ⑦ X4（2026-09-12 用户拍板「视频倍速旁边的按钮去除」=解冻令）快速转跳按钮退役：
 *      删该钮的构建/buttonRow 挂载/回调链（旧版同位同钮=弹作者列表 Sheet，新版语义漂移
 *      为「跳下一个时间轴标签」即用户困惑源；作者直达已由 W3 作者胶囊承接，长按标签
 *      芯片菜单的「跳转」不受影响）。倍速/书签/全屏/静音保留，G1~G9 手势参数一律不动
 *      （buttonRow 线性布局无权重依赖）。其余逐行原样。
 *   ⑧ S1a（2026-09-12 用户拍板「时间轴标签颜色对齐旧版」=解冻令）服务端色消费链断开：
 *      根因=N3 #32 曾按「服务端 color 优先、非法 hex 静默回退前缀档」（N4 第一百六十五笔
 *      落地）经 backgroundTintList 覆盖芯片底色，而 Y2 第二百二十笔裁决实证芯片代码与三件
 *      drawable 与旧版逐字节一致、观感差异全来自服务端色覆盖 → 拍板恒按旧版前缀档。
 *      修法=createTagChip 删除 serverColor 解析与 backgroundTintList 覆盖，底色恒用前缀档
 *      drawable（前景文字色/内容逻辑不动）；配套 TimelineTagEntity.serverColor 字段删除
 *      （VideoStage 映射层不再透传，TimelineTagColorsTest 反射锁定实体无该字段）。
 *      沿革=上述「服务端 color 优先」逻辑本笔删除；协议 color 字段/领域模型
 *      TimelineTag.color/服务端/Web 端一律不动。其余逐行原样。
 *   ⑨ T1（2026-09-13 用户真机反馈 BUG-B「控制条总时长偶显 00:00」=解冻令）总时长占位
 *      "--:--"：旧版口径「时长未就绪保持初始 00:00」在真机上被用户误读为「0 秒视频」
 *      （旧版同窗口但就绪快未被感知）——偏离 GUIDE_UI 冻结口径的最小可读性修复，初始
 *      文本与「时长不可用」展示统一为 [TOTAL_TIME_PLACEHOLDER]，STATE_READY 后被真实
 *      时长覆盖；PlayerMath.totalDurationText 纯函数不动（仍以 null 表不可用），显式回
 *      占位的口径收敛在 [syncTotalTimeText] 单点。其余逐行原样。
 *   ⑩ T1 同窗次（BUG-B 次修）：播放错误回调 [onPlayerError]——旧版与新版此前均无
 *      PlaybackException 处理（prepare 失败=黑屏无提示），本控件只增回调转发不改任何
 *      既有行为；错误后的状态回退与提示由 Compose 侧 VideoStage 承接（状态机裁决）。
 *      其余逐行原样。
 *   ⑪ S2（2026-09-19 用户拍板「单击变成显示 ui 就是视频的 ui 和上方的 ui；现在视频播放
 *      不显示手机状态栏；双击才是暂停」=解冻令）G1/G2 手势映射改版：单击改**双向**=
 *      显隐控制器（竖屏原「单击播停」废止——播停让位双击），双击改**双向**=播停（竖屏
 *      原「双击无功能」废止）；映射收敛纯函数 [resolvePlayerTapAction]（PlayerMathTest
 *      锁「双向同语义」）。GUIDE_UI L185-186 旧口径被拍板推翻（冲突优先级：用户最新
 *      要求 > 规格书；CHANGELOG 第三百四十七笔记档）。新增 [onControllerVisibilityChanged]
 *      显隐上报（[showController] 单点发出）：「上方的 ui」（详情顶栏）由 Compose 侧
 *      DetailScreen 播放态 chrome 镜像同拍同步（G9 自动隐藏/拖拽隐/长按隐/ENDED 强制显
 *      全路径同源，无第二事实源）。系统栏显隐不在本控件——播放期恒隐由 Compose 侧既有
 *      沉浸链承担（SystemBarsImmersiveEffect/FullscreenOverlayShell，拍板「视频播放不
 *      显示手机状态栏」），播放态顶栏显示不带动系统栏。其余逐行原样。
 *   ⑫ S10（2026-09-19 用户拍板「去掉播放器的上方返回键」=解冻令）顶部栏整条退役：
 *      旧版顶栏（topBar）仅含返回钮一枚（backBtn），无其他元素，故连条整删（横屏全屏
 *      覆盖层与竖屏内嵌同源同删）；播放器退出路径=系统返回手势（Activity 返回链不动，
 *      覆盖层另有 Dialog onDismissRequest），onBack 回调属性保留（既有接线链不动，仅
 *      无 UI 入口调用，清偿待后续批次）。GUIDE_UI L183「顶部栏含返回」旧规格被本拍板
 *      推翻（冲突优先级：用户最新要求 > 规格书，CHANGELOG 第三百五十六笔记档）。
 *      其余逐行原样。
 *   ⑬ S10→S11（2026-09-19 两连拍板）显隐节奏定稿「都瞬时」：S10 曾按用户「手机状态栏
 *      消失比较慢，和下面的进度条速度同步」把控制条显隐改 250ms 淡入淡出去迁就系统栏
 *      慢动画；S11 用户纠正「我要的是状态栏也瞬时，你搞反了」——慢的根源是系统栏 hide
 *      的平台动画（约 300ms），正确修法是让**状态栏瞬时**而非拖慢控制条。本文件代码
 *      全量复位=S10 之前行为：bottomBar 恢复瞬时 VISIBLE/GONE、onControllerVisibilityChanged
 *      瞬时发出（S10 曾引入的 animateControllerBar/setBarImmediate/CONTROLLER_FADE_MS
 *      整组撤除）；状态栏瞬时隐藏由 Compose 侧承接（controlWindowInsetsAnimation 零时长，
 *      见 InstantSystemBars.kt，show 保持普通 show()——显出带系统动画是正常观感）。
 *      其余逐行原样。
 *   ⑭ 2026-10-08 播控体系全面对齐 Web/桌面端规范：
 *      - 增加画质微胶囊 [qualityBtn] 与清晰度面板（展示原画与真实分辨率标签）；
 *      - 扩展倍速档位至 6 档（对齐 Web 端 PLAYBACK_RATES 0.5x~2.0x 规范）；
 *      - 增加播放设置齿轮 [settingsBtn] 与设置面板（画面比例：默认/16:9/4:3/拉伸铺满 + 单片循环开关）。
 *   ⑮ 2026-11-28 外挂字幕批：PlayerView 默认布局自带的 SubtitleView 配置可读默认样式
 *      （白字 + 半透明黑底）。字幕数据源不在本控件——外挂轨由 VideoPlayerState 经
 *      MediaItem.SubtitleConfiguration 挂入，内嵌轨照旧；ASS 自带样式（描边/定位/
 *      BorderStyle=3 黑边条）由 applyEmbeddedStyles=true 原样生效，与 Web 端 assjs
 *      渲染同一份 .ass 样式源。设置面板新增「字幕」轨选择（关闭 + 当前媒体全部文本轨语言，
 *      外挂/内嵌同列），选择走 TrackSelectionParameters（禁用文本轨 / 首选语言），
 *      不改播放器内核与手势。G1~G9 与既有控件行为零变化。
 *   ⑯ 2026-11-28 用户真机反馈（NX721J）：首帧字幕尺寸错误——视频尺寸回调前 PlayerView
 *      的 exo_content_frame 比例=0，SubtitleView 铺满全舞台，Media3 按 View 高度换算
 *      ASS 相对字号 → 首帧约 3~4 倍且左缘裁切，尺寸回调后才重绘正常。修法=SubtitleView
 *      先 INVISIBLE，视频尺寸有效且播放器离开 IDLE（与 PlayerView 采用比例的时机同口径）
 *      后再显示；adopt 复挂已有尺寸的播放器时在 setPlayer 立即复查（同 W5 #50 的补同步
 *      思路），判定收敛纯函数 subtitleViewportReady（单测锁定）。字幕位置保持 ASS/Media3
 *      自身定位，不随控制条上下移动（2026-11-28 用户明确否决抬升方案；条子可见时压住
 *      底部字幕可接受，条子隐藏后字幕按原位置显示）。
 *
 * 手势冻结口径（G1~G9；G1/G2 已由 2026-09-19 拍板改版，沿革见适配点⑪）：
 * G1 单击（双向）显隐控制器；G2 双击（双向）播停；
 * G3 长按 2x 松开还原（竖屏下方锁速区拖入锁定/拖出退出，长按期间禁起拖）；
 * G4 水平拖进度（24dp 起拖阈值且 |dx|>|dy|，上限见 [gestureSeekCapMs]，无时长忽略）；
 * G5 亮度/音量手势=不做（旧版无此功能）；G6 全屏钮=仅横屏视频可点（K2 单级横屏全屏收口，
 * D2「全类型可点」已推翻；方向写入与进出由 Compose 侧状态机裁决，见适配点⑤）；G7 倍速菜单 0.5/0.75/1/1.25/1.5/2x（1x 按钮显示「倍速」）；
 * G8 初始默认静音（volume=0，用户拍板）；G9 控制器 5s 自动隐藏（ENDED 强制显示，
 * 再点播放 seekTo(0)）。
 */
@UnstableApi
// 规模例外：同一View独占Player.Listener、手势与PopupWindow/回调释放；不能另造播放器状态owner。
// 无状态数值/时长/倍速/全屏决策已有PlayerMath与状态机，桥接例外见本类文档。
class BiliPlayerView @JvmOverloads constructor(
    context: Context,
    attrs: AttributeSet? = null,
    defStyleAttr: Int = 0
) : FrameLayout(context, attrs, defStyleAttr) {

    private val playerView: PlayerView
    private val bottomBar: LinearLayout
    private val playPauseBtn: ImageView
    private val qualityBtn: TextView
    private val speedBtn: TextView
    private val settingsBtn: ImageView
    private val muteBtn: ImageView
    private val currentTimeText: TextView
    private val totalTimeText: TextView
    private val progressBar: SeekBar

    private val gestureIndicator: LinearLayout
    private val gestureText: TextView

    private val topIndicator: LinearLayout
    private val topIndicatorText: TextView

    private val lockSpeedHint: LinearLayout
    private val lockSpeedHintText: TextView

    private val tagsScroller: HorizontalScrollView
    private val tagsContainer: LinearLayout

    private val fullscreenBtn: ImageView
    private val fullscreenExit: ImageView
    private var isFullscreen = false

    /**
     * 返回回调（适配点⑫ 后无 UI 入口调用）：顶部栏整条退役，唯一调用方 backBtn 已删；
     * 属性与既有接线链保留（VideoFullScreenOverlay 的 onBack=onExit 等），播放器退出
     * 走系统返回手势链，本属性清偿待后续批次裁决
     */
    var onBack: (() -> Unit)? = null
    var onFullscreen: (() -> Unit)? = null
    var onBookmark: (() -> Unit)? = null
    var onTagLongPress: ((TimelineTagEntity) -> Unit)? = null
    /** 播放错误上报（适配点⑩）：转发 Player.Listener.onPlayerError，状态回退/提示由 Compose 侧裁决 */
    var onPlayerError: ((PlaybackException) -> Unit)? = null
    /**
     * 控制器显隐上报（S2 适配点⑪，2026-09-19 拍板）：[showController] 单点发出，Compose 侧
     * （VideoStage → DetailScreen 播放态 chrome 镜像）据同一拍同步「上方的 ui」（详情顶栏）
     * 显隐——单击切换/G9 自动隐藏/拖拽隐/长按隐/ENDED 强制显全路径同源。全屏覆盖层视图不
     * 接线（顶栏在 Dialog 之下不可见，无需同步）。
     */
    var onControllerVisibilityChanged: ((Boolean) -> Unit)? = null

    private var controllerVisible = false
    private var currentSpeed = 1f
    private var currentAspectRatio = PlayerAspectRatio.DEFAULT
    // G8（用户拍板）：初始默认静音——setPlayer 时按本位压 volume=0
    private var isMuted = true
    private var isGestureDragging = false
    private var gestureType = GESTURE_NONE
    private var gestureStartX = 0f
    private var gestureStartY = 0f
    private var seekStartPos = 0L
    private var seekDelta = 0L
    private var isSeekbarDragging = false
    private var wasPlayingBeforeSeek = false
    private var isLongPressing = false
    private var speedBeforeLongPress = 1f
    private var isSpeedLocked = false

    val currentPositionMs: Long
        get() = playerView.player?.currentPosition ?: 0L

    val currentPositionFormatted: String
        get() = formatMs(currentPositionMs)

    private val playerListener = object : Player.Listener {
        override fun onIsPlayingChanged(isPlaying: Boolean) {
            updatePlayPauseButton()
            if (!isPlaying) showController(true)
            else if (controllerVisible) {
                removeCallbacks(hideControllerRunnable)
                postDelayed(hideControllerRunnable, HIDE_DELAY)
            }
        }

        override fun onPlaybackStateChanged(playbackState: Int) {
            if (playbackState == Player.STATE_READY) {
                // W5 #50：赋值判定收敛到 syncTotalTimeText（与 setPlayer 挂载补同步同源同口径）
                syncTotalTimeText()
                updateQualityButtonText()
                // 适配点⑯：尺寸回调若发生在 IDLE（PlayerView 不采用比例），READY 时补复查
                syncSubtitleVisibility()
            } else if (playbackState == Player.STATE_ENDED) {
                // G9：播完强制显示控制器（再点播放由 togglePlayPause/startPlayback seekTo(0)）
                showController(true)
            } else if (playbackState == Player.STATE_IDLE) {
                // 换源/错误回退时先收起字幕，避免旧尺寸基准下的残留（下次尺寸回调再显示）
                syncSubtitleVisibility()
            }
        }

        override fun onVideoSizeChanged(videoSize: VideoSize) {
            updateQualityButtonText()
            // 适配点⑯：尺寸有效且已离开 IDLE 才显示字幕（PlayerView 同拍采用比例）
            syncSubtitleVisibility(videoSize)
        }

        override fun onPlayerError(error: PlaybackException) {
            // 适配点⑩：只转发，不改变本控件任何状态（黑屏回退/提示由 Compose 侧状态机承接）
            onPlayerError?.invoke(error)
        }
    }

    private val hideControllerRunnable = Runnable { if (playerView.player?.isPlaying == true) showController(false) }
    private val hideTopIndicatorRunnable = Runnable {
        topIndicator.isVisible = false
    }

    private companion object {
        const val GESTURE_NONE = 0
        const val GESTURE_PROGRESS = 1
        /** 手势拖拽实时 seekTo 最小节流间隔（ms）：高码率/长 GOP 下配合 CLOSEST_SYNC 保持画面跟手不积压解码。 */
        const val GESTURE_SEEK_THROTTLE_MS = 60L
        const val HIDE_DELAY = 5000L
        const val TOP_INDICATOR_DELAY = 1500L
        const val LONG_PRESS_SPEED = 2f
        /**
         * 总时长占位（适配点⑨，2026-09-13 用户反馈 BUG-B）：初始与「时长不可用」统一展示，
         * 避免被误读为「0 秒视频」；位置 0 是真实值，currentTimeText 不用占位。
         */
        const val TOTAL_TIME_PLACEHOLDER = "--:--"
        /** 播放器倍速选中色（固定蓝色，深色/浅色主题下一致） */
        const val SPEED_SELECTED_COLOR = 0xFF4FC3F7.toInt()
        /** 播放器倍速弹窗背景色（固定深色，深色/浅色主题下一致） */
        const val SPEED_POPUP_BG_COLOR = 0xDD222222.toInt()
    }

    private val gestureDetector = GestureDetector(context, object : GestureDetector.SimpleOnGestureListener() {
        override fun onSingleTapConfirmed(e: MotionEvent): Boolean {
            performClick()
            // S2 拍板（适配点⑪）：单击=切控制层显隐（双向同语义，映射单源
            // resolvePlayerTapAction）；「上方的 ui」（详情顶栏）随 showController 的
            // 显隐上报由 Compose 侧同拍联动
            when (resolvePlayerTapAction(isFullscreen, isDoubleTap = false)) {
                PlayerTapAction.TOGGLE_CONTROLLER -> showController(!controllerVisible)
                PlayerTapAction.TOGGLE_PLAY_PAUSE -> togglePlayPause()
            }
            return true
        }

        override fun onDoubleTap(e: MotionEvent): Boolean {
            // S2 拍板（适配点⑪）：双击=播停（双向同语义；旧版仅横屏生效、竖屏无功能已废止）
            when (resolvePlayerTapAction(isFullscreen, isDoubleTap = true)) {
                PlayerTapAction.TOGGLE_CONTROLLER -> showController(!controllerVisible)
                PlayerTapAction.TOGGLE_PLAY_PAUSE -> togglePlayPause()
            }
            return true
        }

        override fun onLongPress(e: MotionEvent) {
            if (isLongPressing) return
            if (isSpeedLocked) {
                // 已锁定倍速时，长按显示退出提示，拖到下方退出锁定
                isLongPressing = true
                isUnlockingSpeed = true
                speedBeforeLongPress = currentSpeed
                // 期间保持2x不变
                showTopIndicator("长按拖动退出倍速")
                if (isFullscreen) {
                    // 横屏长按时隐藏UI
                    showController(false)
                } else {
                    lockSpeedHintText.text = "⬇ 拖动到此处退出倍速"
                    lockSpeedHint.isVisible = true
                }
                removeCallbacks(hideControllerRunnable)
                return
            }
            if (currentSpeed == LONG_PRESS_SPEED) return
            isLongPressing = true
            speedBeforeLongPress = currentSpeed
            playerView.player?.setPlaybackSpeed(LONG_PRESS_SPEED)
            currentSpeed = LONG_PRESS_SPEED
            updateSpeedButtonText()
            showTopIndicator("长按倍速 ${LONG_PRESS_SPEED}x")
            if (isFullscreen) {
                // 横屏长按时隐藏UI
                showController(false)
            } else {
                lockSpeedHintText.text = "⬇ 拖动到此处锁定倍速"
                lockSpeedHint.isVisible = true
            }
            removeCallbacks(hideControllerRunnable)
            if (!controllerVisible && !isFullscreen) {
                showController(true)
            }
        }
    })

    init {
        playerView = PlayerView(context).apply {
            useController = false
            layoutParams = LayoutParams(LayoutParams.MATCH_PARENT, LayoutParams.MATCH_PARENT)
        }
        // 适配点⑮：字幕可读性默认样式。无样式的 srt/vtt 用白字 + 半透明黑底；
        // 带样式的 ASS 由 applyEmbeddedStyles（默认 true）覆盖，不被这里压制。
        // typeface = 随包字幕字体（Noto Sans SC Bold + Liberation Sans Bold 备用链，
        // 与 Web 端 @font-face 别名同源；Media3 的 SSA 解析器不保留 Fontname，
        // 视图级 typeface 是当前唯一可控点，取舍见 docs/FONTS.md）。
        playerView.subtitleView?.setStyle(
            CaptionStyleCompat(
                Color.WHITE,
                0x99000000.toInt(),
                Color.TRANSPARENT,
                CaptionStyleCompat.EDGE_TYPE_NONE,
                Color.BLACK,
                subtitleTypeface(context),
            )
        )
        // 适配点⑯：尺寸基准未就绪前不画字幕（INVISIBLE 仍参与布局，只跳过绘制）。
        // 首帧若先按全舞台高度渲染 ASS 相对字号，会大 3~4 倍并裁掉左缘；等
        // onVideoSizeChanged/READY 把 exo_content_frame 比例落到布局后再显示。
        playerView.subtitleView?.visibility = View.INVISIBLE
        addView(playerView)

        gestureIndicator = LinearLayout(context).apply {
            orientation = LinearLayout.VERTICAL
            gravity = Gravity.CENTER
            setPadding(24.dp(context), 20.dp(context), 24.dp(context), 20.dp(context))
            setBackgroundColor(0xB3000000.toInt())
            visibility = View.GONE
            layoutParams = LayoutParams(LayoutParams.WRAP_CONTENT, LayoutParams.WRAP_CONTENT).apply {
                gravity = Gravity.CENTER
            }
        }
        gestureText = TextView(context).apply {
            setTextColor(Color.WHITE)
            textSize = 14f
            gravity = Gravity.CENTER
        }
        gestureIndicator.addView(gestureText)
        addView(gestureIndicator)

        topIndicator = LinearLayout(context).apply {
            orientation = LinearLayout.HORIZONTAL
            gravity = Gravity.CENTER
            setPadding(16.dp(context), 8.dp(context), 16.dp(context), 8.dp(context))
            setBackgroundColor(0x66000000)
            visibility = View.GONE
            layoutParams = LayoutParams(LayoutParams.WRAP_CONTENT, LayoutParams.WRAP_CONTENT).apply {
                gravity = Gravity.TOP or Gravity.CENTER_HORIZONTAL
                topMargin = 60.dp(context)
            }
        }
        topIndicatorText = TextView(context).apply {
            setTextColor(Color.WHITE)
            textSize = 13f
            gravity = Gravity.CENTER
        }
        topIndicator.addView(topIndicatorText)
        addView(topIndicator)

        lockSpeedHint = LinearLayout(context).apply {
            orientation = LinearLayout.HORIZONTAL
            gravity = Gravity.CENTER
            setPadding(16.dp(context), 10.dp(context), 16.dp(context), 10.dp(context))
            setBackgroundColor(0x66000000)
            visibility = View.GONE
            layoutParams = LayoutParams(LayoutParams.WRAP_CONTENT, LayoutParams.WRAP_CONTENT).apply {
                gravity = Gravity.BOTTOM or Gravity.CENTER_HORIZONTAL
                bottomMargin = 100.dp(context)
            }
        }
        lockSpeedHintText = TextView(context).apply {
            text = "⬇ 拖动到此处锁定倍速"
            setTextColor(Color.WHITE)
            textSize = 13f
            gravity = Gravity.CENTER
        }
        lockSpeedHint.addView(lockSpeedHintText)
        addView(lockSpeedHint)

        // 当前用户要求全屏右上角保留明确退出入口；只退出全屏，不返回详情页。
        fullscreenExit = ImageView(context).apply {
            setImageResource(R.drawable.ic_player_fullscreen_exit)
            setColorFilter(Color.WHITE)
            contentDescription = "退出全屏"
            setPadding(10.dp(context), 10.dp(context), 10.dp(context), 10.dp(context))
            background = GradientDrawable().apply { setColor(0x88000000.toInt()); cornerRadius = 10.dp(context).toFloat() }
            visibility = View.GONE
            layoutParams = LayoutParams(44.dp(context), 44.dp(context)).apply {
                gravity = Gravity.TOP or Gravity.END
                topMargin = 12.dp(context); marginEnd = 14.dp(context)
            }
            setOnClickListener { onFullscreen?.invoke() }
        }
        addView(fullscreenExit)

        bottomBar = LinearLayout(context).apply {
            orientation = LinearLayout.VERTICAL
            setPadding(16.dp(context), 8.dp(context), 16.dp(context), 12.dp(context))
            setBackgroundColor(0x88000000.toInt())
            visibility = View.GONE
            layoutParams = LayoutParams(LayoutParams.MATCH_PARENT, LayoutParams.WRAP_CONTENT).apply {
                gravity = Gravity.BOTTOM
            }
        }

        // 退役时间轴标签横条（按用户拍板退役），保留空容器对象兼容已有引用
        tagsScroller = HorizontalScrollView(context).apply { visibility = View.GONE }
        tagsContainer = LinearLayout(context).apply { visibility = View.GONE }

        // 旧版横向进度条行（当前时间 + 居中自适应 SeekBar + 总时长）
        val progressRow = LinearLayout(context).apply {
            orientation = LinearLayout.HORIZONTAL
            gravity = Gravity.CENTER_VERTICAL
        }
        currentTimeText = TextView(context).apply {
            text = "00:00"
            setTextColor(Color.WHITE)
            textSize = 12f
        }
        progressBar = SeekBar(context).apply {
            layoutParams = LinearLayout.LayoutParams(0, LayoutParams.WRAP_CONTENT, 1f).apply {
                marginStart = 8.dp(context)
                marginEnd = 8.dp(context)
            }
            max = 1000
            progressDrawable?.colorFilter = PorterDuffColorFilter(Color.WHITE, PorterDuff.Mode.SRC_IN)
            thumb?.colorFilter = PorterDuffColorFilter(Color.WHITE, PorterDuff.Mode.SRC_IN)
            setOnSeekBarChangeListener(object : SeekBar.OnSeekBarChangeListener {
                override fun onProgressChanged(seekBar: SeekBar?, progress: Int, fromUser: Boolean) {
                    if (fromUser) {
                        val d = duration
                        if (d > 0) {
                            val pos = progress.toLong() * d / 1000
                            currentTimeText.text = formatMs(pos)
                            val nowMs = SystemClock.elapsedRealtime()
                            if (isSeekbarDragging && nowMs - lastSeekbarSeekAtMs >= GESTURE_SEEK_THROTTLE_MS) {
                                lastSeekbarSeekAtMs = nowMs
                                playerView.player?.seekTo(pos)
                            }
                        }
                    }
                }
                override fun onStartTrackingTouch(seekBar: SeekBar?) {
                    isSeekbarDragging = true
                    lastSeekbarSeekAtMs = 0L
                    wasPlayingBeforeSeek = playerView.player?.isPlaying == true
                    removeCallbacks(hideControllerRunnable)
                    enterFastSeekMode()
                }
                override fun onStopTrackingTouch(seekBar: SeekBar?) {
                    isSeekbarDragging = false
                    ensureExactSeekParameters()
                    val d = duration
                    if (d > 0) {
                        val pos = (seekBar?.progress?.toLong() ?: 0) * d / 1000
                        playerView.player?.seekTo(pos)
                    }
                    if (wasPlayingBeforeSeek) {
                        playerView.player?.play()
                    }
                    postDelayed(hideControllerRunnable, HIDE_DELAY)
                }
            })
        }
        totalTimeText = TextView(context).apply {
            text = TOTAL_TIME_PLACEHOLDER
            setTextColor(Color.WHITE)
            textSize = 12f
        }
        progressRow.addView(currentTimeText)
        progressRow.addView(progressBar)
        progressRow.addView(totalTimeText)
        bottomBar.addView(progressRow)

        // 下层控制条行：左侧[播放/暂停 + 静音] | 弹性撑开 | 右侧[画质微胶囊 + 倍速微胶囊 + 设置齿轮 + 全屏]
        val buttonRow = LinearLayout(context).apply {
            orientation = LinearLayout.HORIZONTAL
            gravity = Gravity.CENTER_VERTICAL
            setPadding(0, 4.dp(context), 0, 0)
        }
        playPauseBtn = ImageView(context).apply {
            setImageResource(R.drawable.ic_player_play)
            setPadding(4.dp(context), 4.dp(context), 4.dp(context), 4.dp(context))
            layoutParams = LinearLayout.LayoutParams(36.dp(context), 36.dp(context))
            setColorFilter(Color.WHITE)
            setOnClickListener { togglePlayPause() }
        }
        muteBtn = ImageView(context).apply {
            setImageResource(R.drawable.ic_player_mute)
            setPadding(4.dp(context), 4.dp(context), 4.dp(context), 4.dp(context))
            layoutParams = LinearLayout.LayoutParams(36.dp(context), 36.dp(context))
            setColorFilter(Color.WHITE)
            setOnClickListener { toggleMute() }
        }

        val spacer = View(context).apply {
            layoutParams = LinearLayout.LayoutParams(0, 1, 1f)
        }

        // 画质微胶囊药丸（Micro-capsule Pill，对标 Web 端 quality selector）
        qualityBtn = TextView(context).apply {
            text = "原画"
            setTextColor(Color.WHITE)
            textSize = 12f
            typeface = Typeface.create(Typeface.DEFAULT, Typeface.BOLD)
            gravity = Gravity.CENTER
            val pillBg = GradientDrawable().apply {
                cornerRadius = 14.dp(context).toFloat()
                setColor(0x2EFFFFFF.toInt())
                setStroke((0.8f * context.resources.displayMetrics.density).toInt().coerceAtLeast(1), 0x4DFFFFFF.toInt())
            }
            background = pillBg
            setPadding(10.dp(context), 4.dp(context), 10.dp(context), 4.dp(context))
            layoutParams = LinearLayout.LayoutParams(LayoutParams.WRAP_CONTENT, LayoutParams.WRAP_CONTENT).apply {
                marginStart = 6.dp(context)
                marginEnd = 2.dp(context)
            }
            setOnClickListener { showQualityPopup() }
        }

        // 倍速微胶囊药丸（Micro-capsule Pill，三端一致设计语言）
        speedBtn = TextView(context).apply {
            text = "倍速"
            setTextColor(Color.WHITE)
            textSize = 12f
            typeface = Typeface.create(Typeface.DEFAULT, Typeface.BOLD)
            gravity = Gravity.CENTER
            val pillBg = GradientDrawable().apply {
                cornerRadius = 14.dp(context).toFloat()
                setColor(0x2EFFFFFF.toInt())
                setStroke((0.8f * context.resources.displayMetrics.density).toInt().coerceAtLeast(1), 0x4DFFFFFF.toInt())
            }
            background = pillBg
            setPadding(10.dp(context), 4.dp(context), 10.dp(context), 4.dp(context))
            layoutParams = LinearLayout.LayoutParams(LayoutParams.WRAP_CONTENT, LayoutParams.WRAP_CONTENT).apply {
                marginStart = 4.dp(context)
                marginEnd = 2.dp(context)
            }
            setOnClickListener { showSpeedPopup() }
        }

        // 设置齿轮按钮（对标 Web 端 setting 控件）
        settingsBtn = ImageView(context).apply {
            setImageResource(R.drawable.ic_player_settings)
            setPadding(4.dp(context), 4.dp(context), 4.dp(context), 4.dp(context))
            layoutParams = LinearLayout.LayoutParams(36.dp(context), 36.dp(context)).apply {
                marginStart = 2.dp(context)
                marginEnd = 2.dp(context)
            }
            setColorFilter(Color.WHITE)
            setOnClickListener { showSettingsPopup() }
        }

        fullscreenBtn = ImageView(context).apply {
            setImageResource(R.drawable.ic_player_fullscreen)
            setPadding(4.dp(context), 4.dp(context), 4.dp(context), 4.dp(context))
            layoutParams = LinearLayout.LayoutParams(36.dp(context), 36.dp(context))
            setColorFilter(Color.WHITE)
            setOnClickListener {
                onFullscreen?.invoke()
            }
        }

        buttonRow.addView(playPauseBtn)
        buttonRow.addView(muteBtn)
        buttonRow.addView(spacer)
        buttonRow.addView(qualityBtn)
        buttonRow.addView(speedBtn)
        buttonRow.addView(settingsBtn)
        buttonRow.addView(fullscreenBtn)
        bottomBar.addView(buttonRow)

        addView(bottomBar)
    }

    private val updateProgressRunnable = object : Runnable {
        override fun run() {
            val player = playerView.player
            // v1.16 修复：player 未挂载时不再排下一轮，避免永久空轮询；
            // setPlayer() 与 onAttachedToWindow() 均会重新 post 恢复轮询
            if (player == null) return
            // v1.15：手势拖拽期间也跳过轮询更新（原只跳过 seekbar 拖动，横滑手势拖进度时
            // isSeekbarDragging 为 false，200ms 轮询用 player.currentPosition 覆盖手势预览，
            // 导致进度条抖动、seek 落点被回写）
            if (!isSeekbarDragging && !isGestureDragging) {
                val pos = player.currentPosition
                val d = duration
                if (d > 0) {
                    progressBar.progress = ((pos * 1000) / d).toInt()
                    currentTimeText.text = formatMs(pos)
                }
            }
            postDelayed(this, 200)
        }
    }

    fun setPlayer(player: ExoPlayer, adoptCurrentState: Boolean = false) {
        // D2 交接挂载（adopt=true，视频全屏覆盖层视图专用）：先快照播放器实况——下方
        // applyMuteAndSpeed 按「本视图镜像」写入音量/倍速，覆盖层新实例镜像=默认值
        // （静音/1x），不快照会把用户已调的静音/倍速打回默认。默认 false 与既有行为逐行一致
        val targetMuted = if (adoptCurrentState) player.volume == 0f else isMuted
        val targetSpeed = if (adoptCurrentState) player.playbackParameters.speed else currentSpeed
        ensureExactSeekParameters()
        playerView.player?.removeListener(playerListener)
        playerView.player = player
        ensureExactSeekParameters()
        player.addListener(playerListener)
        // W5 #50：全屏覆盖层等 adopt 场景挂载时 READY 转换早已发生（Listener 只报状态变化，
        // 原唯一赋值点 onPlaybackStateChanged 在新视图上永不触发 → 总时长恒 00:00），挂载即补同步
        syncTotalTimeText()
        // 适配点⑯：adopt 复挂已 READY 的播放器不会再收到 onVideoSizeChanged，按播放器
        // 当前 videoSize 立即复查；首次 prepare 路径此时尺寸未知 → 保持隐藏等回调。
        syncSubtitleVisibility()
        // G8：挂载即按静音位压 volume（搬运件 isMuted 初始 true → 首挂即静音）；
        // adopt 路径取快照（见上），交接不丢用户已调状态
        applyMuteAndSpeed(muted = targetMuted, speed = targetSpeed)
        removeCallbacks(updateProgressRunnable)
        post(updateProgressRunnable)
    }

    /**
     * 播放器画面重绑回本视图（D2 全屏覆盖层关闭时用）：覆盖层视图挂载期间播放器 surface
     * 挂在覆盖层，排版态视图只留末帧（画面假死观感）；PlayerView.setPlayer 对同实例幂等
     * 短路不会迁移 surface，故直接底层重绑画面目标。静音/倍速镜像以播放器实况对齐
     * （覆盖层期间可能被改动），听众先移后挂幂等，不重复注册。
     */
    fun rebindPlayer(player: ExoPlayer) {
        when (val surface = playerView.videoSurfaceView) {
            is TextureView -> player.setVideoTextureView(surface)
            is SurfaceView -> player.setVideoSurfaceView(surface)
            else -> Unit
        }
        player.removeListener(playerListener)
        player.addListener(playerListener)
        applyMuteAndSpeed(muted = player.volume == 0f, speed = player.playbackParameters.speed)
        // ENDED 态 surface 迁回不产生新帧（解码已到流末尾不再渲染）→ 排版态黑屏；
        // 同位 seek 强制重渲末帧（与 VideoFullScreenOverlay 进覆盖层的 ENDED 补渲同源，
        // 进出两方向对称，防「ENDED 态退出全屏黑屏」）
        if (player.playbackState == Player.STATE_ENDED) {
            player.seekTo(player.currentPosition)
        }
    }

    /**
     * 解绑播放器（D2 覆盖层视图退场用）：摘除本视图听众并断开 PlayerView 引用，防退场
     * 视图经播放器听众滞留（surface 交接由调用方在退场序列里调 [rebindPlayer] 完成）。
     */
    fun detachPlayer() {
        ensureExactSeekParameters()
        playerView.player?.removeListener(playerListener)
        playerView.player = null
        // 适配点⑯：退场视图不再保留可见字幕（下次挂载由 syncSubtitleVisibility 重新判定）
        playerView.subtitleView?.visibility = View.INVISIBLE
    }

    /**
     * 总时长文本同步（W5 #50 → 适配点⑨）：时长可用即赋真实时长；不可用（非 READY/
     * TIME_UNSET）**显式回占位** "--:--"——2026-09-13 用户反馈「时长偶显 00:00 被误读为
     * 0 秒视频」，旧版「保持初始 00:00」口径废止（初始文本也已改占位，见类 KDoc）。
     * STATE_READY 后本方法被真实时长覆盖。判定口径=纯函数 [totalDurationText]
     * （单测锁定，null=不可用）；READY 分支与 [setPlayer] 挂载补同步共用本方法，
     * 保证单一事实源。
     */
    private fun syncTotalTimeText() {
        totalTimeText.text = totalDurationText(duration) ?: TOTAL_TIME_PLACEHOLDER
    }

    /**
     * 字幕尺寸基准门（适配点⑯）：视频尺寸有效且播放器已离开 IDLE 才显示 SubtitleView。
     * 判定单源 = [subtitleViewportReady]（纯函数，单测锁定）；[videoSize] 缺省读播放器当前值，
     * 供 setPlayer/READY 的补同步使用。视频尺寸来自 Media3，覆盖 ASS 的 PlayRes 映射基准。
     */
    private fun syncSubtitleVisibility(videoSize: VideoSize? = playerView.player?.videoSize) {
        val subtitleView = playerView.subtitleView ?: return
        val width = videoSize?.width ?: 0
        val height = videoSize?.height ?: 0
        val playbackState = playerView.player?.playbackState ?: Player.STATE_IDLE
        subtitleView.visibility =
            if (subtitleViewportReady(width, height, playbackState)) View.VISIBLE else View.INVISIBLE
    }

    /** 静音位/倍速的「镜像字段 + 控件 + 播放器」三处对齐（交接路径共用，防镜像与实况脱节） */
    private fun applyMuteAndSpeed(muted: Boolean, speed: Float) {
        isMuted = muted
        playerView.player?.volume = if (muted) 0f else 1f
        muteBtn.setImageResource(if (muted) R.drawable.ic_player_mute else R.drawable.ic_player_unmute)
        currentSpeed = speed
        playerView.player?.setPlaybackSpeed(speed)
        updateSpeedButtonText()
    }

    fun setVideoUri(uri: String) {
        val player = playerView.player as? ExoPlayer ?: return
        player.setMediaItem(androidx.media3.common.MediaItem.fromUri(uri))
        player.prepare()
    }

    fun startPlayback() {
        val player = playerView.player as? ExoPlayer ?: return
        // v1.15：播完后再点播放需先 seek 回开头（与 togglePlayPause 行为对齐），否则保持 ENDED 态不播
        if (player.playbackState == Player.STATE_ENDED) {
            player.seekTo(0)
        }
        player.playWhenReady = true
        showController(true)
    }

    fun pausePlayback() {
        val player = playerView.player as? ExoPlayer ?: return
        player.pause()
    }

    fun isPlaying(): Boolean = playerView.player?.isPlaying == true

    private val duration: Long
        get() {
            val d = playerView.player?.duration ?: 0
            return if (d == C.TIME_UNSET) 0L else d
        }

    private fun togglePlayPause() {
        val player = playerView.player ?: return
        if (player.isPlaying) {
            player.pause()
        } else {
            if (player.playbackState == Player.STATE_ENDED) {
                player.seekTo(0)
            }
            player.play()
        }
        showController(true)
    }

    private fun updatePlayPauseButton() {
        val player = playerView.player ?: return
        playPauseBtn.setImageResource(
            if (player.isPlaying) R.drawable.ic_player_pause else R.drawable.ic_player_play
        )
    }

    private fun toggleMute() {
        isMuted = !isMuted
        playerView.player?.volume = if (isMuted) 0f else 1f
        muteBtn.setImageResource(if (isMuted) R.drawable.ic_player_mute else R.drawable.ic_player_unmute)
        showTopIndicator(if (isMuted) "🔇 已静音" else "🔊 已开启声音")
        showController(true)
    }

    // 清晰度/倍速/设置弹窗管理（全面对齐 Web/桌面端播控规范）
    private var speedPopup: PopupWindow? = null
    private var qualityPopup: PopupWindow? = null
    private var settingsPopup: PopupWindow? = null

    private fun dismissAllPopups() {
        speedPopup?.dismiss()
        qualityPopup?.dismiss()
        settingsPopup?.dismiss()
        speedPopup = null
        qualityPopup = null
        settingsPopup = null
    }

    private fun updateQualityButtonText() {
        val size = playerView.player?.videoSize
        val h = size?.height ?: 0
        qualityBtn.text = if (h > 0) qualityLabelText(h) else "原画"
    }

    private fun showQualityPopup() {
        dismissAllPopups()
        removeCallbacks(hideControllerRunnable)
        val size = playerView.player?.videoSize
        val w = size?.width ?: 0
        val h = size?.height ?: 0
        val qualityDesc = if (w > 0 && h > 0) {
            "${w}×${h} · ${qualityLabelText(h)} · 原始画质"
        } else {
            "原始画质 · 纯净直出"
        }

        val container = LinearLayout(context).apply {
            orientation = LinearLayout.VERTICAL
            val bg = GradientDrawable().apply {
                cornerRadius = 14.dp(context).toFloat()
                setColor(0xEE1E1E1E.toInt())
                setStroke(1, 0x33FFFFFF.toInt())
            }
            background = bg
            setPadding(12.dp(context), 10.dp(context), 12.dp(context), 10.dp(context))
        }

        val titleView = TextView(context).apply {
            text = "清晰度"
            setTextColor(0x99FFFFFF.toInt())
            textSize = 12f
            setPadding(6.dp(context), 2.dp(context), 6.dp(context), 8.dp(context))
        }
        container.addView(titleView)

        val item = LinearLayout(context).apply {
            orientation = LinearLayout.HORIZONTAL
            gravity = Gravity.CENTER_VERTICAL
            val itemBg = GradientDrawable().apply {
                cornerRadius = 10.dp(context).toFloat()
                setColor(0x2E4FC3F7.toInt())
                setStroke(1, 0x804FC3F7.toInt())
            }
            background = itemBg
            setPadding(12.dp(context), 10.dp(context), 14.dp(context), 10.dp(context))
            setOnClickListener {
                dismissAllPopups()
                showController(true)
            }
        }

        val textLayout = LinearLayout(context).apply {
            orientation = LinearLayout.VERTICAL
            layoutParams = LinearLayout.LayoutParams(0, LinearLayout.LayoutParams.WRAP_CONTENT, 1f)
        }
        val mainText = TextView(context).apply {
            text = "原画"
            setTextColor(SPEED_SELECTED_COLOR)
            textSize = 14f
            typeface = Typeface.create(Typeface.DEFAULT, Typeface.BOLD)
        }
        val subText = TextView(context).apply {
            text = qualityDesc
            setTextColor(0xCCFFFFFF.toInt())
            textSize = 11f
        }
        textLayout.addView(mainText)
        textLayout.addView(subText)

        val checkMark = TextView(context).apply {
            text = "✓"
            setTextColor(SPEED_SELECTED_COLOR)
            textSize = 14f
            typeface = Typeface.create(Typeface.DEFAULT, Typeface.BOLD)
            setPadding(8.dp(context), 0, 0, 0)
        }
        item.addView(textLayout)
        item.addView(checkMark)
        container.addView(item)

        container.measure(View.MeasureSpec.UNSPECIFIED, View.MeasureSpec.UNSPECIFIED)
        val popupHeight = container.measuredHeight
        val popup = PopupWindow(container, LinearLayout.LayoutParams.WRAP_CONTENT, LinearLayout.LayoutParams.WRAP_CONTENT).apply {
            isFocusable = true
            isOutsideTouchable = true
            setBackgroundDrawable(null)
            elevation = 8.dp(context).toFloat()
            setOnDismissListener {
                qualityPopup = null
                if (controllerVisible) postDelayed(hideControllerRunnable, HIDE_DELAY)
            }
        }
        qualityPopup = popup
        val qualityXOff = -(container.measuredWidth - qualityBtn.width) / 2
        popup.showAsDropDown(qualityBtn, qualityXOff, -(qualityBtn.height + popupHeight + 6.dp(context)))
    }

    private fun showSpeedPopup() {
        dismissAllPopups()
        removeCallbacks(hideControllerRunnable)
        val container = LinearLayout(context).apply {
            orientation = LinearLayout.VERTICAL
            val bg = GradientDrawable().apply {
                cornerRadius = 14.dp(context).toFloat()
                setColor(0xEE1E1E1E.toInt())
                setStroke(1, 0x33FFFFFF.toInt())
            }
            background = bg
            setPadding(6.dp(context), 6.dp(context), 6.dp(context), 6.dp(context))
        }
        for (tier in PLAYER_SPEED_TIERS) {
            val isSelected = abs(currentSpeed - tier.speed) < 0.01f
            val item = TextView(context).apply {
                text = tier.menuLabel
                setTextColor(if (isSelected) SPEED_SELECTED_COLOR else Color.WHITE)
                textSize = 13f
                typeface = if (isSelected) Typeface.create(Typeface.DEFAULT, Typeface.BOLD) else Typeface.DEFAULT
                gravity = Gravity.CENTER
                val itemBg = GradientDrawable().apply {
                    cornerRadius = 8.dp(context).toFloat()
                    if (isSelected) {
                        setColor(0x2E4FC3F7.toInt())
                    } else {
                        setColor(Color.TRANSPARENT)
                    }
                }
                background = itemBg
                setPadding(20.dp(context), 8.dp(context), 20.dp(context), 8.dp(context))
                setOnClickListener {
                    currentSpeed = tier.speed
                    isSpeedLocked = currentSpeed != 1f
                    playerView.player?.setPlaybackSpeed(currentSpeed)
                    updateSpeedButtonText()
                    dismissAllPopups()
                    showController(true)
                }
            }
            container.addView(item)
        }
        container.measure(View.MeasureSpec.UNSPECIFIED, View.MeasureSpec.UNSPECIFIED)
        val popupHeight = container.measuredHeight
        val popup = PopupWindow(container, LinearLayout.LayoutParams.WRAP_CONTENT, LinearLayout.LayoutParams.WRAP_CONTENT).apply {
            isFocusable = true
            isOutsideTouchable = true
            setBackgroundDrawable(null)
            elevation = 8.dp(context).toFloat()
            setOnDismissListener {
                speedPopup = null
                if (controllerVisible) postDelayed(hideControllerRunnable, HIDE_DELAY)
            }
        }
        speedPopup = popup
        val speedXOff = -(container.measuredWidth - speedBtn.width) / 2
        popup.showAsDropDown(speedBtn, speedXOff, -(speedBtn.height + popupHeight + 6.dp(context)))
    }

    private fun showSettingsPopup() {
        dismissAllPopups()
        removeCallbacks(hideControllerRunnable)
        val container = LinearLayout(context).apply {
            orientation = LinearLayout.VERTICAL
            val bg = GradientDrawable().apply {
                cornerRadius = 14.dp(context).toFloat()
                setColor(0xEE1E1E1E.toInt())
                setStroke(1, 0x33FFFFFF.toInt())
            }
            background = bg
            setPadding(16.dp(context), 14.dp(context), 16.dp(context), 14.dp(context))
        }

        // 标题
        val titleView = TextView(context).apply {
            text = "播放设置"
            setTextColor(Color.WHITE)
            textSize = 14f
            typeface = Typeface.create(Typeface.DEFAULT, Typeface.BOLD)
            setPadding(0, 0, 0, 8.dp(context))
        }
        container.addView(titleView)

        // 分割线
        val divider1 = View(context).apply {
            setBackgroundColor(0x26FFFFFF.toInt())
            layoutParams = LinearLayout.LayoutParams(LinearLayout.LayoutParams.MATCH_PARENT, 1.dp(context)).apply {
                bottomMargin = 10.dp(context)
            }
        }
        container.addView(divider1)

        // 1. 画面比例
        val ratioLabel = TextView(context).apply {
            text = "画面比例"
            setTextColor(0x99FFFFFF.toInt())
            textSize = 12f
            setPadding(0, 0, 0, 6.dp(context))
        }
        container.addView(ratioLabel)

        val ratioRow = LinearLayout(context).apply {
            orientation = LinearLayout.HORIZONTAL
            gravity = Gravity.CENTER_VERTICAL
            layoutParams = LinearLayout.LayoutParams(LinearLayout.LayoutParams.MATCH_PARENT, LinearLayout.LayoutParams.WRAP_CONTENT).apply {
                bottomMargin = 12.dp(context)
            }
        }
        for (ratio in PlayerAspectRatio.entries) {
            val isSelected = currentAspectRatio == ratio
            val pill = TextView(context).apply {
                text = ratio.label
                setTextColor(if (isSelected) SPEED_SELECTED_COLOR else Color.WHITE)
                textSize = 12f
                typeface = if (isSelected) Typeface.create(Typeface.DEFAULT, Typeface.BOLD) else Typeface.DEFAULT
                gravity = Gravity.CENTER
                val pillBg = GradientDrawable().apply {
                    cornerRadius = 8.dp(context).toFloat()
                    if (isSelected) {
                        setColor(0x2E4FC3F7.toInt())
                        setStroke(1, 0x804FC3F7.toInt())
                    } else {
                        setColor(0x22FFFFFF.toInt())
                    }
                }
                background = pillBg
                setPadding(10.dp(context), 6.dp(context), 10.dp(context), 6.dp(context))
                layoutParams = LinearLayout.LayoutParams(0, LinearLayout.LayoutParams.WRAP_CONTENT, 1f).apply {
                    marginEnd = if (ratio != PlayerAspectRatio.entries.last()) 6.dp(context) else 0
                }
                setOnClickListener {
                    currentAspectRatio = ratio
                    applyAspectRatio(ratio)
                    showTopIndicator("画面比例：${ratio.label}")
                    dismissAllPopups()
                    showController(true)
                }
            }
            ratioRow.addView(pill)
        }
        container.addView(ratioRow)

        // 分割线
        val divider2 = View(context).apply {
            setBackgroundColor(0x26FFFFFF.toInt())
            layoutParams = LinearLayout.LayoutParams(LinearLayout.LayoutParams.MATCH_PARENT, 1.dp(context)).apply {
                bottomMargin = 10.dp(context)
            }
        }
        container.addView(divider2)

        // 2. 单片循环
        val loopRow = LinearLayout(context).apply {
            orientation = LinearLayout.HORIZONTAL
            gravity = Gravity.CENTER_VERTICAL
            layoutParams = LinearLayout.LayoutParams(LinearLayout.LayoutParams.MATCH_PARENT, LinearLayout.LayoutParams.WRAP_CONTENT)
        }
        val loopText = TextView(context).apply {
            text = "单片循环"
            setTextColor(Color.WHITE)
            textSize = 13f
            layoutParams = LinearLayout.LayoutParams(0, LinearLayout.LayoutParams.WRAP_CONTENT, 1f)
        }
        val isLooping = playerView.player?.repeatMode == Player.REPEAT_MODE_ONE
        val loopSwitch = TextView(context).apply {
            text = if (isLooping) "已开启" else "已关闭"
            setTextColor(if (isLooping) SPEED_SELECTED_COLOR else 0xAAFFFFFF.toInt())
            textSize = 12f
            typeface = Typeface.create(Typeface.DEFAULT, Typeface.BOLD)
            val pillBg = GradientDrawable().apply {
                cornerRadius = 10.dp(context).toFloat()
                if (isLooping) {
                    setColor(0x2E4FC3F7.toInt())
                    setStroke(1, 0x804FC3F7.toInt())
                } else {
                    setColor(0x22FFFFFF.toInt())
                }
            }
            background = pillBg
            setPadding(12.dp(context), 6.dp(context), 12.dp(context), 6.dp(context))
            setOnClickListener {
                val nextLoop = playerView.player?.repeatMode != Player.REPEAT_MODE_ONE
                playerView.player?.repeatMode = if (nextLoop) Player.REPEAT_MODE_ONE else Player.REPEAT_MODE_OFF
                showTopIndicator(if (nextLoop) "单片循环：开启" else "单片循环：关闭")
                dismissAllPopups()
                showController(true)
            }
        }
        loopRow.addView(loopText)
        loopRow.addView(loopSwitch)
        container.addView(loopRow)

        // 3. 字幕轨（适配点⑮，2026-11-28 外挂字幕批）：关闭 + 当前媒体全部文本轨。
        // 无文本轨（含无外挂字幕的普通视频）整段不渲染，面板与旧版一致。
        val subtitleTracks = subtitleOptions()
        if (subtitleTracks.isNotEmpty()) {
            val divider3 = View(context).apply {
                setBackgroundColor(0x26FFFFFF.toInt())
                layoutParams = LinearLayout.LayoutParams(LinearLayout.LayoutParams.MATCH_PARENT, 1.dp(context)).apply {
                    topMargin = 12.dp(context)
                    bottomMargin = 10.dp(context)
                }
            }
            container.addView(divider3)

            val subtitleLabel = TextView(context).apply {
                text = "字幕"
                setTextColor(0x99FFFFFF.toInt())
                textSize = 12f
                setPadding(0, 0, 0, 6.dp(context))
            }
            container.addView(subtitleLabel)

            val selectedLang = selectedSubtitleLang()
            val subtitleRow = LinearLayout(context).apply {
                orientation = LinearLayout.HORIZONTAL
                gravity = Gravity.CENTER_VERTICAL
            }
            for (option in listOf<SubtitleOption?>(null) + subtitleTracks) {
                val lang = option?.lang
                // 未选中任何文本轨时「关闭」高亮；否则按当前渲染轨语言高亮
                val isSelected = if (lang == null) selectedLang == null else lang.equals(selectedLang, ignoreCase = true)
                val pill = TextView(context).apply {
                    text = option?.label ?: "关闭"
                    setTextColor(if (isSelected) SPEED_SELECTED_COLOR else Color.WHITE)
                    textSize = 12f
                    typeface = if (isSelected) Typeface.create(Typeface.DEFAULT, Typeface.BOLD) else Typeface.DEFAULT
                    gravity = Gravity.CENTER
                    val pillBg = GradientDrawable().apply {
                        cornerRadius = 8.dp(context).toFloat()
                        if (isSelected) {
                            setColor(0x2E4FC3F7.toInt())
                            setStroke(1, 0x804FC3F7.toInt())
                        } else {
                            setColor(0x22FFFFFF.toInt())
                        }
                    }
                    background = pillBg
                    setPadding(10.dp(context), 6.dp(context), 10.dp(context), 6.dp(context))
                    layoutParams = LinearLayout.LayoutParams(LayoutParams.WRAP_CONTENT, LayoutParams.WRAP_CONTENT).apply {
                        marginEnd = 6.dp(context)
                    }
                    setOnClickListener {
                        applySubtitleLang(lang)
                        showTopIndicator(if (option == null) "字幕：关闭" else "字幕：" + option.label)
                        dismissAllPopups()
                        showController(true)
                    }
                }
                subtitleRow.addView(pill)
            }
            // 多语言时横向滚动，不撑破 270dp 面板
            container.addView(HorizontalScrollView(context).apply {
                isHorizontalScrollBarEnabled = false
                addView(subtitleRow)
            })
        }

        container.measure(View.MeasureSpec.UNSPECIFIED, View.MeasureSpec.UNSPECIFIED)
        val popupHeight = container.measuredHeight
        val popupWidth = 270.dp(context)
        val popup = PopupWindow(container, popupWidth, LinearLayout.LayoutParams.WRAP_CONTENT).apply {
            isFocusable = true
            isOutsideTouchable = true
            setBackgroundDrawable(null)
            elevation = 8.dp(context).toFloat()
            setOnDismissListener {
                settingsPopup = null
                if (controllerVisible) postDelayed(hideControllerRunnable, HIDE_DELAY)
            }
        }
        settingsPopup = popup
        // 在播放器底部中央弹出，彻底解决偏右导致面板被屏幕截断只剩一半的缺陷
        popup.showAtLocation(this, Gravity.BOTTOM or Gravity.CENTER_HORIZONTAL, 0, bottomBar.height + 14.dp(context))
    }

    /** 字幕轨选项：语言码（选轨用）+ 展示名（菜单用）。 */
    private data class SubtitleOption(val lang: String, val label: String)

    /**
     * 当前媒体的文本轨选项（外挂 + 内嵌合并去重，保持播放器轨道顺序）。
     * 数据源 = ExoPlayer currentTracks（外挂轨由 VideoPlayerState 的
     * MediaItem.SubtitleConfiguration 提供，内嵌轨来自容器），与 Web 端
     * 字幕 selector 同一语义：只列出真实存在的轨，不做猜测。
     * 展示名优先 Format.label（外挂轨的服务端 label 随 SubtitleConfiguration 下发），
     * 内嵌轨/旧服务端无 label 时回退本地语言表。
     */
    private fun subtitleOptions(): List<SubtitleOption> {
        val player = playerView.player ?: return emptyList()
        val out = mutableListOf<SubtitleOption>()
        for (group in player.currentTracks.groups) {
            if (group.type != C.TRACK_TYPE_TEXT) continue
            for (i in 0 until group.length) {
                val format = group.getTrackFormat(i)
                val lang = format.language ?: continue
                if (lang.isBlank()) continue
                if (out.any { it.lang.equals(lang, ignoreCase = true) }) continue
                val label = format.label?.takeIf { it.isNotBlank() } ?: subtitleLangLabel(lang)
                out += SubtitleOption(lang, label)
            }
        }
        return out
    }

    /** 当前正在渲染的文本轨语言；null = 未选中任何文本轨（面板「关闭」档）。 */
    private fun selectedSubtitleLang(): String? {
        val player = playerView.player ?: return null
        for (group in player.currentTracks.groups) {
            if (group.type != C.TRACK_TYPE_TEXT) continue
            for (i in 0 until group.length) {
                if (group.isTrackSelected(i)) return group.getTrackFormat(i).language
            }
        }
        return null
    }

    /**
     * 应用字幕选择（适配点⑮）：null = 关闭（禁用文本轨类型），非 null = 启用并按
     * BCP 47 语言码选轨。只改 TrackSelectionParameters，不重装媒体源（进度不丢）。
     */
    private fun applySubtitleLang(lang: String?) {
        val player = playerView.player ?: return
        val builder = player.trackSelectionParameters.buildUpon()
        if (lang == null) {
            builder.setTrackTypeDisabled(C.TRACK_TYPE_TEXT, true)
        } else {
            builder.setTrackTypeDisabled(C.TRACK_TYPE_TEXT, false)
                .setPreferredTextLanguage(lang)
        }
        player.trackSelectionParameters = builder.build()
    }

    private fun applyAspectRatio(ratio: PlayerAspectRatio) {
        val contentFrame = playerView.findViewById<AspectRatioFrameLayout>(androidx.media3.ui.R.id.exo_content_frame)
        when (ratio) {
            PlayerAspectRatio.DEFAULT -> {
                contentFrame?.setAspectRatio(0f)
                playerView.resizeMode = AspectRatioFrameLayout.RESIZE_MODE_FIT
            }
            PlayerAspectRatio.RATIO_16_9 -> {
                contentFrame?.setAspectRatio(16f / 9f)
                playerView.resizeMode = AspectRatioFrameLayout.RESIZE_MODE_FIT
            }
            PlayerAspectRatio.RATIO_4_3 -> {
                contentFrame?.setAspectRatio(4f / 3f)
                playerView.resizeMode = AspectRatioFrameLayout.RESIZE_MODE_FIT
            }
            PlayerAspectRatio.FILL -> {
                contentFrame?.setAspectRatio(0f)
                playerView.resizeMode = AspectRatioFrameLayout.RESIZE_MODE_FILL
            }
        }
    }

    private fun updateSpeedButtonText() {
        speedBtn.text = speedButtonText(currentSpeed)
    }

    private var isLockHintHovered = false
    private var isUnlockingSpeed = false // 正在通过长按退出倍速锁定

    private fun updateLockHintHoverState(hovered: Boolean) {
        if (isLockHintHovered == hovered) return
        isLockHintHovered = hovered
        if (hovered) {
            lockSpeedHint.setBackgroundColor(0xAAFFFFFF.toInt())
            lockSpeedHintText.setTextColor(Color.BLACK)
        } else {
            lockSpeedHint.setBackgroundColor(0x66000000)
            lockSpeedHintText.setTextColor(Color.WHITE)
        }
    }

    private fun showController(visible: Boolean) {
        controllerVisible = visible
        // S11（适配点⑬）：瞬时 VISIBLE/GONE（=S10 之前行为；S11 用户拍板「状态栏也瞬时，
        // 进度条恢复瞬时」——状态栏慢的根源由 Compose 侧 InstantSystemBars 零时长隐藏承接，
        // 本控件不再迁就系统栏动画）
        bottomBar.isVisible = visible
        // S2 显隐上报（适配点⑪）：全路径单点发出（单击切换/G9 自动隐藏/拖拽隐/长按隐/
        // ENDED 强制显），Compose 侧播放态 chrome 镜像同拍，不设第二事实源
        onControllerVisibilityChanged?.invoke(visible)
        if (visible) {
            removeCallbacks(hideControllerRunnable)
            if (playerView.player?.isPlaying == true) postDelayed(hideControllerRunnable, HIDE_DELAY)
        } else {
            removeCallbacks(hideControllerRunnable)
            dismissAllPopups()
        }
    }

    private fun showTopIndicator(text: String) {
        topIndicatorText.text = text
        topIndicator.isVisible = true
        removeCallbacks(hideTopIndicatorRunnable)
        postDelayed(hideTopIndicatorRunnable, TOP_INDICATOR_DELAY)
    }

    private var lastGestureSeekAtMs = 0L
    private var lastSeekbarSeekAtMs = 0L
    private val scrubbingState = PlayerScrubbingState()

    private fun enterFastSeekMode() {
        val exo = playerView.player as? ExoPlayer ?: return
        scrubbingState.enterScrubbing(
            setScrubbingModeEnabled = exo::setScrubbingModeEnabled,
            setFastSeekParameters = { exo.setSeekParameters(SeekParameters.CLOSEST_SYNC) },
        )
    }

    private fun restoreExactSeekMode() {
        val exo = playerView.player as? ExoPlayer
        scrubbingState.exitScrubbing(
            setScrubbingModeEnabled = { enabled -> exo?.setScrubbingModeEnabled(enabled) },
            setExactSeekParameters = { exo?.setSeekParameters(SeekParameters.EXACT) },
            force = false,
        )
    }

    private fun ensureExactSeekParameters() {
        val exo = playerView.player as? ExoPlayer
        scrubbingState.exitScrubbing(
            setScrubbingModeEnabled = { enabled -> exo?.setScrubbingModeEnabled(enabled) },
            setExactSeekParameters = { exo?.setSeekParameters(SeekParameters.EXACT) },
            force = true,
        )
    }

    override fun onTouchEvent(event: MotionEvent): Boolean {
        if (playerView.player == null) return false
        gestureDetector.onTouchEvent(event)

        when (event.actionMasked) {
            MotionEvent.ACTION_DOWN -> {
                gestureStartX = event.x
                gestureStartY = event.y
                isGestureDragging = false
                gestureType = GESTURE_NONE
            }
            MotionEvent.ACTION_MOVE -> {
                if (isLongPressing && !isFullscreen) {
                    val rect = Rect()
                    val isOverHint = lockSpeedHint.getGlobalVisibleRect(rect) &&
                        rect.contains(event.rawX.toInt(), event.rawY.toInt())
                    updateLockHintHoverState(isOverHint)
                }
                if (isLongPressing) {
                    // 长按期间不启动手势拖拽（防止进度条拖动）
                } else {
                    val dx = event.x - gestureStartX
                    val dy = event.y - gestureStartY
                    if (!isGestureDragging && (abs(dx) > 24.dp(context) || abs(dy) > 24.dp(context))) {
                        isGestureDragging = true
                        if (abs(dx) > abs(dy)) {
                            gestureType = GESTURE_PROGRESS
                            seekStartPos = playerView.player?.currentPosition ?: 0
                            seekDelta = 0
                            lastGestureSeekAtMs = 0L
                            enterFastSeekMode()
                        } else {
                            isGestureDragging = false
                        }
                        showController(false)
                    }
                    if (isGestureDragging) {
                        when (gestureType) {
                            GESTURE_PROGRESS -> {
                                val d = duration
                                // v1.15：duration 未就绪（流未 READY）时忽略手势 seek，避免 seekTo(0)
                                if (d <= 0) {
                                    // 无时长信息，直接结束本次拖拽
                                } else {
                                    // G4：自适应上限抽为纯函数 gestureSeekCapMs（三档口径单测锁定）
                                    val maxSeekMs = gestureSeekCapMs(d)
                                    seekDelta = ((dx / width) * maxSeekMs).toLong()
                                    val newPos = max(0L, min(seekStartPos + seekDelta, d))
                                    val sign = if (seekDelta >= 0) "+" else ""
                                    gestureText.text = "$sign${formatMs(seekDelta)}  ${formatMs(newPos)} / ${formatMs(d)}"
                                    gestureIndicator.isVisible = true
                                    progressBar.progress = ((newPos * 1000) / d).toInt()
                                    currentTimeText.text = formatMs(newPos)
                                    bottomBar.isVisible = true
                                    // 拖拽中以 CLOSEST_SYNC + 60ms 节流 seek，UI 进度条与时间文字仍逐帧实时更新。
                                    val nowMs = SystemClock.elapsedRealtime()
                                    if (nowMs - lastGestureSeekAtMs >= GESTURE_SEEK_THROTTLE_MS) {
                                        lastGestureSeekAtMs = nowMs
                                        playerView.player?.seekTo(newPos)
                                    }
                                }
                            }
                            GESTURE_NONE -> { isGestureDragging = false }
                        }
                    }
                }
            }
            MotionEvent.ACTION_UP, MotionEvent.ACTION_CANCEL -> {
                if (isLongPressing) {
                    if (isUnlockingSpeed) {
                        // 退出倍速锁定的长按
                        if (isLockHintHovered && !isFullscreen) {
                            // 拖到下方，退出锁定回到1x
                            isSpeedLocked = false
                            currentSpeed = 1f
                            playerView.player?.setPlaybackSpeed(1f)
                            updateSpeedButtonText()
                            showTopIndicator("已退出倍速锁定")
                        }
                        // 否则松手什么都不做，保持当前倍速
                    } else if (isLockHintHovered && !isFullscreen) {
                        // 锁定倍速在2x
                        isSpeedLocked = true
                        currentSpeed = LONG_PRESS_SPEED
                        updateSpeedButtonText()
                        showTopIndicator("已锁定 ${LONG_PRESS_SPEED}x 倍速")
                    } else {
                        currentSpeed = speedBeforeLongPress
                        playerView.player?.setPlaybackSpeed(currentSpeed)
                        updateSpeedButtonText()
                    }
                    lockSpeedHint.isVisible = false
                    isLockHintHovered = false
                    isUnlockingSpeed = false
                    isLongPressing = false
                    if (!isFullscreen) {
                        showController(true)
                    }
                }
                if (isGestureDragging) {
                    when (gestureType) {
                        GESTURE_PROGRESS -> {
                            // 收尾先切回 SeekParameters.EXACT 再精准落位，绝不残留 CLOSEST_SYNC。
                            restoreExactSeekMode()
                            val d = duration
                            if (d > 0) {
                                val newPos = max(0L, min(seekStartPos + seekDelta, d))
                                playerView.player?.seekTo(newPos)
                            }
                        }
                    }
                    gestureIndicator.isVisible = false
                    if (controllerVisible) {
                        showController(true)
                    } else {
                        bottomBar.isVisible = false
                    }
                }
                restoreExactSeekMode()
                isGestureDragging = false
                gestureType = GESTURE_NONE
            }
        }
        return true
    }

    override fun onAttachedToWindow() {
        super.onAttachedToWindow()
        if (playerView.player != null) {
            // v1.15：detach 时移除的 listener 需在重新 attach 后补挂，
            // 否则视图复用场景播放/暂停图标不再更新、STATE_ENDED 不再弹控制器
            playerView.player?.addListener(playerListener)
            // 2026-09-13 用户反馈 BUG-B 顺手清偿：setPlayer 已 post 过一轮（adopt 场景
            // attach 晚于 setPlayer），此处再 post 会双倍轮询（200ms 步长被截半）——
            // 先移再投保持单实例
            removeCallbacks(updateProgressRunnable)
            post(updateProgressRunnable)
        }
    }

    override fun onDetachedFromWindow() {
        super.onDetachedFromWindow()
        ensureExactSeekParameters()
        removeCallbacks(updateProgressRunnable)
        removeCallbacks(hideControllerRunnable)
        removeCallbacks(hideTopIndicatorRunnable)
        dismissAllPopups()
        playerView.player?.removeListener(playerListener)
    }

    /** 更新时间轴标签显示（按用户拍板时间轴标签功能已退役，保留空方法保证外部调用编译兼容） */
    fun updateTimelineTags(tags: List<TimelineTagEntity>) {
        // 功能已退役，零渲染
    }

    /** 跳转到指定位置 */
    fun seekToPosition(pos: Long) {
        ensureExactSeekParameters()
        playerView.player?.seekTo(pos)
    }

    /** 设置全屏状态，更新按钮图标，横屏时默认隐藏控制器，处理导航栏内边距 */
    fun setFullscreen(fullscreen: Boolean) {
        isFullscreen = fullscreen
        fullscreenExit.isVisible = fullscreen
        fullscreenBtn.setImageResource(
            if (fullscreen) R.drawable.ic_player_fullscreen_exit else R.drawable.ic_player_fullscreen
        )
        if (fullscreen && playerView.player?.isPlaying == true) {
            showController(false)
        } else if (fullscreen) {
            showController(true)
        }
        // 横屏全屏时为底部栏添加导航栏内边距，防止被系统导航栏遮挡
        applyBottomBarInsets()
    }

    /** 根据全屏状态应用底部栏的系统导航栏内边距 */
    private fun applyBottomBarInsets() {
        if (isFullscreen) {
            ViewCompat.setOnApplyWindowInsetsListener(bottomBar) { v, insets ->
                val navBar = insets.getInsets(WindowInsetsCompat.Type.navigationBars())
                v.setPadding(v.paddingLeft, v.paddingTop, v.paddingRight, 12.dp(context) + navBar.bottom)
                insets
            }
            // 立即触发一次 insets 应用
            ViewCompat.requestApplyInsets(bottomBar)
        } else {
            ViewCompat.setOnApplyWindowInsetsListener(bottomBar) { v, insets ->
                v.setPadding(v.paddingLeft, v.paddingTop, v.paddingRight, 12.dp(context))
                insets
            }
            bottomBar.setPadding(bottomBar.paddingLeft, bottomBar.paddingTop, bottomBar.paddingRight, 12.dp(context))
        }
    }

    /** 当前是否处于全屏状态 */
    fun getFullscreen(): Boolean = isFullscreen

    override fun dispatchHoverEvent(event: MotionEvent): Boolean {
        if (isFullscreen && event.actionMasked == MotionEvent.ACTION_HOVER_MOVE &&
            event.getToolType(0) == MotionEvent.TOOL_TYPE_MOUSE && event.y >= height - 100.dp(context)) {
            showController(true)
        }
        return super.dispatchHoverEvent(event)
    }

    /** 时长格式化（W5 #50 三件套：方法体已搬至 PlayerMath.formatDurationMs 纯函数，本委托保留调用面） */
    internal fun formatMs(ms: Long): String = formatDurationMs(ms)

}

/** dp 转 px（旧项目 ui/widget/DimenExt.kt 同款实现，仅本文件 View 世界使用，随搬运件文件私有化） */
private fun Int.dp(context: Context): Int =
    (this * context.resources.displayMetrics.density).toInt()

/**
 * 纯 JVM 播放器快拖状态机（Media3 1.11 原生 `ScrubbingMode` + `SeekParameters` 同步守卫）：
 * - 水平手势拖拽（`GESTURE_PROGRESS`）与 `SeekBar` 拖动开始时进入快拖态（`CLOSEST_SYNC` + `setScrubbingModeEnabled(true)`）；
 * - 拖动收尾/取消、切源、解绑、离窗与归还池复位时统一恢复 `setScrubbingModeEnabled(false)` + `SeekParameters.EXACT`，
 *   杜绝跨视频或离场残留快拖抑制态。
 */
internal class PlayerScrubbingState {
    var isScrubbingActive: Boolean = false
        private set

    fun enterScrubbing(
        setScrubbingModeEnabled: (Boolean) -> Unit,
        setFastSeekParameters: () -> Unit,
    ): Boolean {
        if (isScrubbingActive) return false
        setFastSeekParameters()
        setScrubbingModeEnabled(true)
        isScrubbingActive = true
        return true
    }

    fun exitScrubbing(
        setScrubbingModeEnabled: (Boolean) -> Unit,
        setExactSeekParameters: () -> Unit,
        force: Boolean = false,
    ): Boolean {
        if (!isScrubbingActive && !force) return false
        setScrubbingModeEnabled(false)
        setExactSeekParameters()
        isScrubbingActive = false
        return true
    }
}
