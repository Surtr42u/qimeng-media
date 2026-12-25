package media.qimeng.app.core.ui.glass

import androidx.compose.animation.EnterTransition
import androidx.compose.animation.ExitTransition
import androidx.compose.animation.core.CubicBezierEasing
import androidx.compose.animation.core.Easing
import androidx.compose.animation.core.tween
import androidx.compose.animation.fadeIn
import androidx.compose.animation.fadeOut
import androidx.compose.animation.scaleIn
import androidx.compose.animation.scaleOut
import androidx.compose.animation.slideInHorizontally
import androidx.compose.animation.slideOutHorizontally

/**
 * 「流光玻璃」动效规范 v2（2026-10-03 全新重制，取代 v1 spring 转场——用户反馈
 * v1「过于生硬」，深度调研后整体换范式）。
 *
 * ## 研究基准
 * - **M3 缓动令牌族**（material-components-android theming/Motion·M3 tokens-specs）：
 *   进场 emphasized decelerate = cubic-bezier(0.05, 0.7, 0.1, 1)（高速起步→长缓收尾，
 *   元素「到达即安顿」）；退场 emphasized accelerate = cubic-bezier(0.3, 0, 0.8, 0.15)
 *   （缓起步→加速离场）。两支成对使用即 M3 共享轴的标准编排。
 * - **时长带**：页面级转场 300–400ms 为质感区；>500ms 拖沓、<200ms 生硬（移动端
 *   转场通用研究结论）。进出不对称：进 350 / 退 200——来者为主、去者让位（层级）。
 * - **v1「生硬」三根因**：低刚度 spring 起步迟滞（前段近乎静止）+ 0.9 阻尼过冲晃动
 *   + 140–160ms 线性快闪淡入。v2 转场全部改**曲线驱动**——曲线首帧即有速度
 *   （iOS 手感的来源），无迟滞无回晃。
 * - **spring 的正确位置**：仅保留给触摸微交互（按压缩放族，物理回弹=触觉语言）；
 *   空间导航（页面位移）不用弹簧——位移回弹读作「页面漂」而非「页面走」。
 * - **Tab 间保持 snap**（常驻层防叠影拍板，规范明确排除项，v2 不变）。
 *
 * 纯函数单源（铁律 3 精神）：无 IO 无状态，参数全部具名常量。
 */
object QimengMotion {

    // ── 缓动令牌（M3 emphasized 族成对）────────────────────────────────

    /** 进场曲线：高速起步→长缓收尾（元素「到达即安顿」） */
    private val EmphasizedDecelerate: Easing = CubicBezierEasing(0.05f, 0.7f, 0.1f, 1f)

    /** 退场曲线：缓起步→加速离场（元素「果断让位」） */
    private val EmphasizedAccelerate: Easing = CubicBezierEasing(0.3f, 0f, 0.8f, 0.15f)

    // ── 覆盖页（pushed 子页推入/返回：全不透明纯位移，杜绝常驻层叠影与左缘露隙）──

    /** 子页进场：自右缘平滑滑入（220ms 减速曲线；全程不透明，覆盖揭示下层） */
    fun overlayEnter(): EnterTransition = slideInHorizontally(
        animationSpec = tween(ENTER_MS, easing = EmphasizedDecelerate),
        initialOffsetX = { it },
    )

    /** 子页覆盖下的原页保持稳态（220ms 不位移不透明，杜绝左缘露常驻 Tab 或半透明叠影） */
    fun overlayExit(): ExitTransition = slideOutHorizontally(
        animationSpec = tween(ENTER_MS, easing = EmphasizedAccelerate),
        targetOffsetX = { 0 },
    )

    /** 返回时下层原页保持稳态（200ms 不位移不透明） */
    fun overlayPopEnter(): EnterTransition = slideInHorizontally(
        animationSpec = tween(POP_EXIT_MS, easing = EmphasizedDecelerate),
        initialOffsetX = { 0 },
    )

    /** 子页返回退场：向右缘完整滑出（200ms 加速曲线；全程不透明，流畅揭示下层） */
    fun overlayPopExit(): ExitTransition = slideOutHorizontally(
        animationSpec = tween(POP_EXIT_MS, easing = EmphasizedAccelerate),
        targetOffsetX = { it },
    )

    // ── 详情页（媒体消费沉浸面：轻缩放 + 淡入淡出）─────────────────────

    /** 详情进场：0.95 缩放 + 淡入（220ms 减速曲线） */
    fun detailEnter(): EnterTransition = scaleIn(
        animationSpec = tween(DETAIL_ENTER_MS, easing = EmphasizedDecelerate),
        initialScale = DETAIL_ENTER_SCALE,
    ) + fadeIn(animationSpec = tween(DETAIL_ENTER_MS, easing = EmphasizedDecelerate))

    /** 详情退场：缩回 0.96 + 淡出（180ms 加速曲线，退出比进入更克制） */
    fun detailPopExit(): ExitTransition = scaleOut(
        animationSpec = tween(DETAIL_EXIT_MS, easing = EmphasizedAccelerate),
        targetScale = DETAIL_EXIT_SCALE,
    ) + fadeOut(animationSpec = tween(DETAIL_EXIT_MS, easing = EmphasizedAccelerate))

    // ── 时长/缩放常量（具名单源，克制干脆 ≈200ms 档）────────────────────

    /** 覆盖页进场时长（ms） */
    private const val ENTER_MS = 220

    /** 覆盖页返回退场时长（ms） */
    private const val POP_EXIT_MS = 200

    /** 详情页进场时长（ms） */
    private const val DETAIL_ENTER_MS = 220

    /** 详情页退场时长（ms） */
    private const val DETAIL_EXIT_MS = 180

    /** 详情页入场初始缩放 */
    private const val DETAIL_ENTER_SCALE = 0.95f

    /** 详情页退场目标缩放（比入场略大：退出比进入克制） */
    private const val DETAIL_EXIT_SCALE = 0.96f
}
