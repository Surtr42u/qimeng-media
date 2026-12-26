package media.qimeng.app.feature.detail.image

import android.content.Context
import android.graphics.Bitmap
import android.graphics.Canvas
import android.graphics.Matrix
import android.graphics.Paint
import android.graphics.Rect
import android.graphics.RectF
import android.graphics.drawable.BitmapDrawable
import android.graphics.drawable.Drawable
import android.os.Build
import android.util.AttributeSet
import android.util.Log
import android.view.GestureDetector
import android.view.MotionEvent
import android.view.ScaleGestureDetector
import android.view.ViewTreeObserver
import android.widget.ImageView
import kotlin.math.abs
import kotlin.math.min

/**
 * 双指缩放图片视图（ADR-0014 复杂自绘控件例外：AndroidView 桥接，2026-09-07 M4-3 3b 搬运）。
 *
 * 来源：QimengMedia 旧仓 app/src/main/java/com/qimeng/media/ui/detail/ZoomImageView.kt（v1.16，420 行），
 * 整文件搬运。理由：矩阵手势体系（双指 0.5x~5x / 双击 toggle / 拖拽边界钳制 / 换图保持屏幕位置 /
 * 按图尺寸智能切换 HARDWARE-SOFTWARE 渲染层）是旧版长期实测打磨的自绘逻辑，Compose 重写
 * 风险高收益低——ADR-0014 明文允许复杂自绘控件走 AndroidView 互操作桥接。
 *
 * 公开面：onSingleTap / onSwipe / resetZoom / setImageDrawable。
 * 手势语义（冻结）：双指 0.5x~5x、双击 toggle（normalizedScale>1.1f→resetZoom，否则 1.8x）、
 * 单指横滑（>60dp 且横速度>800，未放大态）→ onSwipe(±1)，+1=左滑下一张 / -1=右滑上一张。
 * 任务V V2 例外增补：未放大态慢拖（无 fling 事件）UP 时按累积位移判定切件（距离阈值同
 * 60dp、横向占优），放大态手势不变——用户钦点恢复横滑，冻结例外已记档。
 * 任务W W2 例外增补：onSizeChanged 基态自愈重居中（宿主容器尺寸变化时，见 onSizeChanged
 * 处注释与 shouldRecenterOnResize）——冻结例外三件套记档同 V2 先例。
 * 任务Z Z1 例外增补：未放大态横向主导（|accumX| 超 4dp 门槛且 >|accumY|，见
 * isHorizontalDominantDrag 与 onScroll 处注释）onScroll 即向父层 requestDisallowInterceptTouchEvent——
 * 根因=父层 verticalScroll（chrome 显态 enabled）竖向 slop 先过即拦截并 CANCEL 本事件流，
 * 而慢拖切件只认 UP 不认 CANCEL → 带竖直分量的横滑整刀作废（受控实验：海报态 dy≥200
 * 斜滑 10 中 1 成、沉浸态 3/3 全过，唯一变量=verticalScroll enabled）。用户反馈出处=
 * 2026-09-12 晚真机「有时候详情页左右滑动没反应」。冻结例外三件套记档同 V2/W2 先例。
 * 缩放沉浸例外增补（2026-09-13）：新增只读回调 [onZoomImmersiveChanged]——缩放跨过
 * 1.05x 放大阈值即时上报 true、回落仅在收束点（resetZoom/clampScaleEnd）上报 false
 * （非对称滞回，见 emitZoomImmersive），宿主据此进入/退出沉浸（隐藏上下 chrome 渐变
 * 操作层与系统栏）。只增观察性回调、不改既有事件流与手势判定；口径来源=用户 2026-09-13
 * 实测反馈「放大图片时上下白色渐变压在图上观感不适」，**非旧版对齐**（旧版单击无条件
 * 切 chrome，无缩放沉浸语义）。同批把三处既有 1.05f 字面量谓词（onScroll 未放大态分支、
 * onFling 切件禁用、UP 慢拖切件门控）收口到纯函数 [isZoomImmersive]——行为逐位等价
 *（<=1.05f == !isZoomImmersive），只为阈值口径单源；双击回位判定（>1.1f）语义独立不动。
 * 冻结例外三件套记档同 V2/W2/Z1 先例（本 KDoc 增补段 + 纯函数 + ZoomImmersionPolicyTest）。
 *
 * 搬运适配（行为不变）：
 * - 包名迁移到 media.qimeng.app.feature.detail.image；
 * - AppCompatImageView → ImageView（本仓不引 appcompat；本控件只编程构造、只显示
 *   Bitmap/AnimatedImageDrawable，AppCompat 的 tint/矢量兼容面用不到，行为等价）；
 * - com.qimeng.media.core.AppLog → android.util.Log（TAG=QimengZoom，验收证据 grep 同名标签）；
 * - dp 扩展取最小面（[dpFloat]，见 DpPx.kt）。
 */
class ZoomImageView @JvmOverloads constructor(
    context: Context,
    attrs: AttributeSet? = null,
    defStyleAttr: Int = 0
) : ImageView(context, attrs, defStyleAttr) {
    var onSingleTap: (() -> Unit)? = null
    var onSwipe: ((direction: Int) -> Unit)? = null

    // 缩放沉浸例外增补（2026-09-13，见类 KDoc）：只读回调，宿主据此驱动沉浸 chrome；
    // 发射时序由 emitZoomImmersive 决定（跨阈值即时 true / 回落收束点 false），本回调
    // 不参与手势判定、事件流零变化
    var onZoomImmersiveChanged: ((zoomed: Boolean) -> Unit)? = null

    private val drawMatrix = Matrix()
    private val inverseMatrix = Matrix()
    private val matrixValues = FloatArray(9)
    private val mappedRect = RectF()
    private val visibleImageRect = RectF()
    private val pendingScreenRect = RectF()
    private val tileDrawDestRect = Rect()
    private val tilePaint = Paint(Paint.FILTER_BITMAP_FLAG or Paint.DITHER_FLAG)
    private val windowLocation = IntArray(2)
    private var tiledController: TiledOriginalImageController? = null
    private var normalizedScale = 1f
    private var lastWindowX = Int.MIN_VALUE
    private var lastWindowY = Int.MIN_VALUE
    private var hasPendingScreenRect = false
    private var isGestureActive = false
    private var hasDisallowedIntercept = false

    // W2 自愈重居中标记：onSizeChanged 触发 resetZoom 后置位，紧随的 onLayout 跳过一次
    // preserveScreenPosition（见 onLayout 分支注释）
    private var recenteredSinceLastLayout = false

    // 任务V V2 例外增补（只观察不改事件流）：未放大态 onScroll 不平移图像，但累积位移供
    // ACTION_UP 时慢拖切件判定；不设 isGestureActive、不动渲染层类型——放大态行为零变化
    private var dragAccumX = 0f
    private var dragAccumY = 0f

    // onFling 已触发 onSwipe 的本手势标记（UP 时不再按累积位移重复判定，防同手势双触发）
    private var swipeConsumedThisGesture = false

    // 缩放沉浸发射态（2026-09-13 例外增补）：最近一次经 onZoomImmersiveChanged 发出的值，
    // 边沿触发记忆值——同态重复评估不重发；初始 false=基态（normalizedScale=1 未放大）
    private var zoomImmersiveEmitted = false
    private val resetLayerRunnable = Runnable {
        // 手势结束后按当前图尺寸智能恢复层类型（大图保持 HARDWARE，超大图回 SOFTWARE）
        if (!isGestureActive) {
            applyOptimalLayerType(drawable)
        }
    }

    private val scaleDetector = ScaleGestureDetector(
        context,
        object : ScaleGestureDetector.SimpleOnScaleGestureListener() {
            override fun onScaleBegin(detector: ScaleGestureDetector): Boolean {
                isGestureActive = true
                removeCallbacks(resetLayerRunnable)
                // 手势期间切硬件加速（GPU 矩阵变换消除卡顿），超大图（超 GPU 纹理上限）除外
                if (shouldUseHardwareForCurrent()) {
                    setLayerType(LAYER_TYPE_HARDWARE, null)
                }
                return true
            }

            override fun onScale(detector: ScaleGestureDetector): Boolean {
                scaleBy(detector.scaleFactor, detector.focusX, detector.focusY)
                if (!hasDisallowedIntercept) {
                    parent?.requestDisallowInterceptTouchEvent(true)
                    hasDisallowedIntercept = true
                }
                return true
            }
        }
    )

    private val gestureDetector = GestureDetector(
        context,
        object : GestureDetector.SimpleOnGestureListener() {
            override fun onDown(e: MotionEvent): Boolean = true

            override fun onSingleTapConfirmed(e: MotionEvent): Boolean {
                performClick()
                onSingleTap?.invoke()
                return true
            }

            override fun onDoubleTap(e: MotionEvent): Boolean {
                if (normalizedScale > 1.1f) {
                    resetZoom()
                } else {
                    scaleTo(DOUBLE_TAP_SCALE, e.x, e.y)
                }
                return true
            }

            override fun onScroll(
                e1: MotionEvent?,
                e2: MotionEvent,
                distanceX: Float,
                distanceY: Float
            ): Boolean {
                if (!isZoomImmersive(normalizedScale)) {
                    // V2 例外增补：未放大态不平移图像，但累积位移供 UP 时慢拖切件判定
                    //（distanceX=上次x-当前x，手指左移为正 → accumX>0=左滑）
                    dragAccumX += distanceX
                    dragAccumY += distanceY
                    // Z1 根修：未放大态横向主导时请求父层不拦截（写法照本类 onScale 与下方
                    // 放大态 onScroll 的 requestDisallowInterceptTouchEvent 既有先例）——根因=
                    // 父层 verticalScroll（chrome 显态 enabled）竖向 slop 先过即拦截并 CANCEL
                    // 本事件流，慢拖切件只认 UP 不认 CANCEL → 带竖直分量的横滑整刀作废。
                    // 纵向主导不请求：保留 W 拍板⑧「海报态可小幅下滑」（下滑交还父层滚动）。
                    // 首个 onScroll 即携总位移（GestureDetector 欧氏 slop bypass 语义），4dp
                    // 门槛在此事件即可达标，先于父层竖向 slop 拦截出手（阈值论证见常量注）
                    if (!hasDisallowedIntercept &&
                        isHorizontalDominantDrag(
                            accumX = dragAccumX,
                            accumY = dragAccumY,
                            requestThresholdPx = HORIZONTAL_DOMINANT_REQUEST_DP.dpFloat(context),
                        )
                    ) {
                        parent?.requestDisallowInterceptTouchEvent(true)
                        hasDisallowedIntercept = true
                    }
                    return false
                }
                if (!isGestureActive) {
                    isGestureActive = true
                    removeCallbacks(resetLayerRunnable)
                    // 手势期间切硬件加速，超大图（超 GPU 纹理上限）除外
                    if (shouldUseHardwareForCurrent()) {
                        setLayerType(LAYER_TYPE_HARDWARE, null)
                    }
                }
                drawMatrix.postTranslate(-distanceX, -distanceY)
                clampTranslation()
                applyDrawMatrix()
                if (!hasDisallowedIntercept) {
                    parent?.requestDisallowInterceptTouchEvent(true)
                    hasDisallowedIntercept = true
                }
                return true
            }

            override fun onFling(
                e1: MotionEvent?,
                e2: MotionEvent,
                velocityX: Float,
                velocityY: Float
            ): Boolean {
                if (e1 == null || isZoomImmersive(normalizedScale)) return false
                val dx = e2.x - e1.x
                val dy = e2.y - e1.y
                if (abs(dx) > SWIPE_DISTANCE_DP.dpFloat(context) && abs(dx) > abs(dy) && abs(velocityX) > SWIPE_VELOCITY) {
                    onSwipe?.invoke(if (dx < 0f) 1 else -1)
                    // V2：本手势已切件，UP 时跳过慢拖累积判定（防同手势双触发）
                    swipeConsumedThisGesture = true
                    return true
                }
                return false
            }
        }
    )

    init {
        scaleType = ScaleType.MATRIX
        isClickable = true
        clipToOutline = false
        // 初始默认 SOFTWARE（首帧加载前无图，SOFTWARE 安全）；
        // 加载图后由 applyOptimalLayerType 按尺寸智能切层：
        //   长边 <= GPU 纹理上限（GpuInfo 运行时探测）→ HARDWARE（GPU 直渲，4096 图 ~50ms→~5ms）
        //   长边 > GPU 上限 → SOFTWARE 回退（避免超 OpenGL 纹理限制渲染异常）
        setLayerType(LAYER_TYPE_SOFTWARE, null)
    }

    private var lastDrawableWidth = 0
    private var lastDrawableHeight = 0
    private var overrideDrawableSize = false

    override fun setImageDrawable(drawable: Drawable?) {
        detachTiledController()
        if (drawable == null) {
            overrideDrawableSize = false
            lastDrawableWidth = 0
            lastDrawableHeight = 0
        }
        // 按图尺寸智能选层：GIF 用 HARDWARE（动画依赖硬件刷新）；
        // 普通图长边 <= GPU 纹理上限 → HARDWARE（GPU 直渲），超限 → SOFTWARE 回退
        if (!isGestureActive || !shouldUseHardwareForDrawable(drawable)) {
            applyOptimalLayerType(drawable)
        }
        super.setImageDrawable(drawable)
        if (drawable == null || drawable.intrinsicWidth <= 0) {
            log("setImageDrawable: drawable=null或尺寸无效 intrinsic=${drawable?.intrinsicWidth}x${drawable?.intrinsicHeight} override=$overrideDrawableSize")
            return
        }
        val bmp = (drawable as? BitmapDrawable)?.bitmap
        if (!overrideDrawableSize) {
            lastDrawableWidth = drawable.intrinsicWidth
            lastDrawableHeight = drawable.intrinsicHeight
        }
        log("setImageDrawable: intrinsic=${drawable.intrinsicWidth}x${drawable.intrinsicHeight} bitmap=${bmp?.width}x${bmp?.height} lastDrawable=${lastDrawableWidth}x${lastDrawableHeight} override=$overrideDrawableSize view=${width}x${height}")
        if (width > 0 && height > 0) {
            resetZoom()
        } else {
            log("setImageDrawable: view未就绪,注册onPreDraw延迟resetZoom view=${width}x${height}")
            // view 未就绪时：注册前先移除已注册的监听器——否则每次 setImageDrawable 都 new 一个
            // OnPreDrawListener 且引用不可达，快速连续换图会累积多个监听器（首个 preDraw 全部
            // 触发、重复 resetZoom），视图 detach 时监听器滞留且 resetZoom 永不执行
            viewTreeObserver.removeOnPreDrawListener(preDrawResetListener)
            viewTreeObserver.addOnPreDrawListener(preDrawResetListener)
        }
    }

    /**
     * 挂载 `> 4096px` 静态超大图 1:1 分块瓦片渲染器（`P6.5-4b` / `D-23` #1）：
     * 每块瓦片 `≤ 1024px`，全程维持 `LAYER_TYPE_HARDWARE` 120 Hz GPU 缩放拖拽，绝不回退软件层。
     */
    internal fun setTiledOriginalImage(controller: TiledOriginalImageController?) {
        if (tiledController === controller) return
        detachTiledController()
        super.setImageDrawable(null)
        if (controller == null) {
            overrideDrawableSize = false
            lastDrawableWidth = 0
            lastDrawableHeight = 0
            invalidate()
            return
        }
        tiledController = controller
        overrideDrawableSize = false
        lastDrawableWidth = controller.logicalWidth
        lastDrawableHeight = controller.logicalHeight
        // 瓦片每块 ≤ 1024px，全程保持 GPU 硬件加速层（严禁回退 LAYER_TYPE_SOFTWARE）。
        setLayerType(LAYER_TYPE_HARDWARE, null)
        controller.setInvalidateCallback { postInvalidateOnAnimation() }
        if (width > 0 && height > 0) {
            resetZoom()
        } else {
            viewTreeObserver.removeOnPreDrawListener(preDrawResetListener)
            viewTreeObserver.addOnPreDrawListener(preDrawResetListener)
        }
        invalidate()
    }

    private fun detachTiledController() {
        val current = tiledController ?: return
        current.setInvalidateCallback(null)
        tiledController = null
    }

    override fun onDraw(canvas: Canvas) {
        val controller = tiledController
        if (controller == null) {
            super.onDraw(canvas)
            return
        }
        val base = controller.baseBitmap
        if (base.isRecycled) return
        // 防御软件画布截屏/离屏绘制路径直接绘 HARDWARE 位图崩溃（正常在屏均保持 LAYER_TYPE_HARDWARE）。
        if (!canvas.isHardwareAccelerated &&
            Build.VERSION.SDK_INT >= Build.VERSION_CODES.O &&
            base.config == Bitmap.Config.HARDWARE
        ) {
            return
        }
        val saveCount = canvas.save()
        canvas.concat(drawMatrix)
        tileDrawDestRect.set(0, 0, controller.logicalWidth, controller.logicalHeight)
        canvas.drawBitmap(base, null, tileDrawDestRect, tilePaint)
        val tiles = controller.tilesForDraw()
        for (tile in tiles) {
            val bmp = tile.bitmap
            if (bmp.isRecycled) continue
            val rect = tile.logicalRect
            tileDrawDestRect.set(rect.left, rect.top, rect.right, rect.bottom)
            canvas.drawBitmap(bmp, null, tileDrawDestRect, tilePaint)
        }
        canvas.restoreToCount(saveCount)
    }

    override fun onAttachedToWindow() {
        super.onAttachedToWindow()
        tiledController?.let { controller ->
            if (width > 0 && height > 0) {
                requestVisibleTiles(controller)
            }
        }
    }

    override fun onDetachedFromWindow() {
        removeCallbacks(resetLayerRunnable)
        viewTreeObserver.removeOnPreDrawListener(preDrawResetListener)
        tiledController?.trimForDetach()
        super.onDetachedFromWindow()
    }

    /** view 未就绪时延迟 resetZoom 的监听器（单例，避免累积） */
    private val preDrawResetListener = object : ViewTreeObserver.OnPreDrawListener {
        override fun onPreDraw(): Boolean {
            viewTreeObserver.removeOnPreDrawListener(this)
            log("onPreDraw触发: view=${width}x${height} drawable=${lastDrawableWidth}x${lastDrawableHeight}")
            if (width > 0 && height > 0) resetZoom()
            return true
        }
    }

    override fun setImageBitmap(bm: Bitmap?) {
        // 不在此处调 applyOptimalLayerType：super.setImageBitmap 内部会调 setImageDrawable，
        // 由 setImageDrawable 统一负责选层，避免同一 BitmapDrawable 被判断两次（切图时冗余 ~0.3ms）
        super.setImageBitmap(bm)
    }

    /**
     * 按当前 drawable 尺寸智能选择渲染层类型。
     * - GIF（AnimatedImageDrawable）→ LAYER_TYPE_HARDWARE（动画依赖硬件刷新帧）
     * - 普通图长边 <= GPU 纹理上限（GpuInfo 探测）→ LAYER_TYPE_HARDWARE（GPU 直渲，大图 ~50ms→~5ms）
     * - 普通图长边 > GPU 上限 → LAYER_TYPE_SOFTWARE 回退（避免超 OpenGL 纹理限制渲染异常）
     */
    private fun applyOptimalLayerType(drawable: Drawable?) {
        if (tiledController != null) {
            setLayerType(LAYER_TYPE_HARDWARE, null)
            return
        }
        // 日志里 GPU 上限用非阻塞版 maxTextureSizeOrDefault（2026-09-20 全库审查）：
        // 字符串模板实参在调用点 eager 求值，log 内的 isLoggable 拦不住求值本身——
        // 阻塞版 maxTextureSize 首调会在主线程等 EGL 探测 latch（典型几十 ms、
        // 探测线程异常时最坏 2s）；分层决策自 Z 批起已改用 HARDWARE_RENDER_SAFE_SIZE
        // 常量，阻塞版自此只剩这四处日志引用，全部换非阻塞版（探测异步进行，
        // 未就绪时显示默认值，不影响任何决策）。
        if (containsAnimatedDrawable(drawable)) {
            setLayerType(LAYER_TYPE_HARDWARE, null)
            log("applyOptimalLayerType: GIF→HARDWARE longside=${drawableLongSide(drawable)} gpuMax=${GpuInfo.maxTextureSizeOrDefault()}")
            return
        }
        val longside = drawableLongSide(drawable)
        if (longside <= 0) {
            // 无尺寸信息（图尚未解码），保守用 SOFTWARE
            setLayerType(LAYER_TYPE_SOFTWARE, null)
            log("applyOptimalLayerType: 无尺寸→SOFTWARE safeMax=$HARDWARE_RENDER_SAFE_SIZE gpuMax=${GpuInfo.maxTextureSizeOrDefault()}")
            return
        }
        // 渲染层用安全阈值（4096）而非 GPU 纹理上限（maxTextureSize 探测值如 16384）：
        // 超大 bitmap 走 HARDWARE 时厂商驱动无法正确应用 MATRIX 缩放，超大图必须走 SOFTWARE 保正确性
        if (longside <= HARDWARE_RENDER_SAFE_SIZE) {
            setLayerType(LAYER_TYPE_HARDWARE, null)
            log("applyOptimalLayerType: longside=$longside ≤ safeMax=$HARDWARE_RENDER_SAFE_SIZE → HARDWARE (gpuMax=${GpuInfo.maxTextureSizeOrDefault()})")
        } else {
            setLayerType(LAYER_TYPE_SOFTWARE, null)
            log("applyOptimalLayerType: longside=$longside > safeMax=$HARDWARE_RENDER_SAFE_SIZE → SOFTWARE (gpuMax=${GpuInfo.maxTextureSizeOrDefault()})")
        }
    }

    /** 取 drawable 长边像素数；BitmapDrawable 用 bitmap 真实尺寸，其他用 intrinsicSize */
    private fun drawableLongSide(drawable: Drawable?): Int {
        if (drawable == null) return 0
        val bmp = (drawable as? BitmapDrawable)?.bitmap
        if (bmp != null) return maxOf(bmp.width, bmp.height)
        val w = drawable.intrinsicWidth
        val h = drawable.intrinsicHeight
        return if (w > 0 && h > 0) maxOf(w, h) else 0
    }

    /**
     * 当前图是否适合硬件渲染（供手势期间判断：超大图手势时也不切 HARDWARE）。
     */
    private fun shouldUseHardwareForCurrent(): Boolean =
        if (tiledController != null) true else shouldUseHardwareForDrawable(drawable)

    private fun shouldUseHardwareForDrawable(target: Drawable?): Boolean {
        val targetDrawable = target ?: return false
        if (containsAnimatedDrawable(targetDrawable)) return true
        val longside = drawableLongSide(targetDrawable)
        if (longside <= 0) return false
        // 与 applyOptimalLayerType 同阈值：超大图手势期间也保持 SOFTWARE，避免 matrix 缩放失效
        return longside <= HARDWARE_RENDER_SAFE_SIZE
    }

    override fun onLayout(changed: Boolean, left: Int, top: Int, right: Int, bottom: Int) {
        val previousX = lastWindowX
        val previousY = lastWindowY
        super.onLayout(changed, left, top, right, bottom)
        if (hasPendingScreenRect) {
            restorePendingScreenRect()
        } else if (recenteredSinceLastLayout) {
            // W2 自愈重居中后的首次布局：矩阵已按新尺寸绝对居中，本轮跳过窗口位移补偿
            //（补偿会按旧窗口位置平移刚居中好的矩阵，造成二次偏移），只重锚窗口记忆值
            recenteredSinceLastLayout = false
            getLocationOnScreen(windowLocation)
            lastWindowX = windowLocation[0]
            lastWindowY = windowLocation[1]
        } else {
            preserveScreenPosition(previousX, previousY)
        }
    }

    // 任务W W2 例外增补（冻结件三件套：本 KDoc 增补段+纯函数 shouldRecenterOnResize+
    // ZoomResizePolicyTest+CHANGELOG 独立条目，先例=V2 swipeDeltaFromDrag）：宿主容器
    //（Compose 舞台盒）尺寸变化时基态自愈重居中。背景=舞台盒高由 DetailScreen 的
    // stageImmersiveViewportHeightPx 钉死在可见态稳定值（见其 KDoc），常规 chrome 显隐
    // 全程尺寸恒定、本回调不触发；仅剩的尺寸变化窗口是「兄弟 push 在栏动画中间态挂载
    // 新详情」——图片按瞬态盒高居中后盒高落回稳定值，若无自愈则停驻偏移位（任务W W2
    // 实测同类机制曾致 +31.5px 持久偏移）。放大态（normalizedScale!=1）绝不重置——
    // 用户缩放不可被容器变化销毁；手势期不触发（isGestureActive）。
    override fun onSizeChanged(w: Int, h: Int, oldw: Int, oldh: Int) {
        super.onSizeChanged(w, h, oldw, oldh)
        if (oldw > 0 && oldh > 0 && shouldRecenterOnResize(isGestureActive, normalizedScale)) {
            resetZoom()
            recenteredSinceLastLayout = true
        } else if (w > 0 && h > 0) {
            tiledController?.let(::requestVisibleTiles)
        }
    }

    override fun onTouchEvent(event: MotionEvent): Boolean {
        if (event.actionMasked == MotionEvent.ACTION_DOWN) {
            // V2：新手势清慢拖累积与消费标记（防跨手势残留误切）
            dragAccumX = 0f
            dragAccumY = 0f
            swipeConsumedThisGesture = false
        }
        scaleDetector.onTouchEvent(event)
        gestureDetector.onTouchEvent(event)
        if (event.actionMasked == MotionEvent.ACTION_UP || event.actionMasked == MotionEvent.ACTION_CANCEL) {
            // V2 例外增补：未放大态慢拖收尾（无 fling 事件）UP 时按累积位移判定切件——
            // 距离阈值同 60dp、横向占优才切；onFling 已切（swipeConsumedThisGesture）或
            // 已放大（isZoomImmersive）不触发，放大态手势循环不变
            // Z1 记档（CANCEL 语义评估，本批不改）：CANCEL 时若横向位移已达切件阈值是否同样
            // 触发曾评估（对齐旧版手势容忍度）——保守不接：Z1 已令横向主导手势在 onScroll 即
            // disallow-intercept，父层不再 CANCEL 子事件流（根因已除），残余 CANCEL 只落在
            // 竖向主导滚动场景（此时本就不该切件）；若未来放开竖向门控再议
            if (event.actionMasked == MotionEvent.ACTION_UP &&
                !isZoomImmersive(normalizedScale) &&
                !swipeConsumedThisGesture
            ) {
                swipeDeltaFromDrag(
                    accumX = dragAccumX,
                    accumY = dragAccumY,
                    swipeDistancePx = SWIPE_DISTANCE_DP.dpFloat(context),
                )?.let { direction -> onSwipe?.invoke(direction) }
            }
            dragAccumX = 0f
            dragAccumY = 0f
            clampScaleEnd()
            isGestureActive = false
            hasDisallowedIntercept = false
            parent?.requestDisallowInterceptTouchEvent(false)
            postDelayed(resetLayerRunnable, 100)
        }
        // 手势识别在 detector 回调中同步完成，必须消费事件以持续接收完整手势流，返回 true
        return true
    }

    override fun performClick(): Boolean = super.performClick()

    /**
     * 缩放沉浸态边沿发射（2026-09-13 例外增补，见类 KDoc）。非对称滞回：
     * - 跨过阈值（捏合中，settled=false）：只放行向上沿——进入放大态即时发射 true，
     *   chrome 在手指还捏着的时候就隐去，白渐变不压图；
     * - 回落（发射 false）只在收束点评估（[resetZoom] / [clampScaleEnd]，settled=true）——
     *   捏合中 1.05x 附近来回振荡不发射，防 chrome 闪烁（`!zoomed && !settled` 防闪门）。
     * [zoomImmersiveEmitted] 记忆最近发射值：同态重复评估不重发（边沿触发）。
     */
    private fun emitZoomImmersive(settled: Boolean) {
        val zoomed = isZoomImmersive(normalizedScale)
        if (!zoomed && !settled) return // 未收束的回落不评估（防捏合振荡致 chrome 闪烁）
        if (zoomed == zoomImmersiveEmitted) return // 边沿触发：同态不重发
        zoomImmersiveEmitted = zoomed
        onZoomImmersiveChanged?.invoke(zoomed)
    }

    fun resetZoom() {
        configureBaseMatrix()
        applyDrawMatrix()
        if (isAttachedToWindow) {
            getLocationOnScreen(windowLocation)
            lastWindowX = windowLocation[0]
            lastWindowY = windowLocation[1]
        }
        // 收束点（换图/容器自愈/双击回位共用）：scale 已归 1，放大态在此解除——chrome 恢复
        emitZoomImmersive(settled = true)
        log("resetZoom: scaleType=$scaleType drawable=${lastDrawableWidth}x${lastDrawableHeight} view=${width}x${height}")
    }

    private fun configureBaseMatrix() {
        val dw = lastDrawableWidth
        val dh = lastDrawableHeight
        if (dw <= 0 || dh <= 0) return
        val viewW = width - paddingLeft - paddingRight
        val viewH = height - paddingTop - paddingBottom
        if (viewW <= 0 || viewH <= 0) return
        val scale = min(viewW.toFloat() / dw, viewH.toFloat() / dh)
        val dx = (viewW - dw * scale) / 2f + paddingLeft
        val dy = (viewH - dh * scale) / 2f + paddingTop
        log("configureBaseMatrix: drawable=${dw}x${dh}, view=${width}x${height}, scale=$scale, dx=$dx, dy=$dy")
        drawMatrix.reset()
        drawMatrix.setScale(scale, scale)
        drawMatrix.postTranslate(dx, dy)
        normalizedScale = 1f
    }

    private fun preserveScreenPosition(previousX: Int, previousY: Int) {
        getLocationOnScreen(windowLocation)
        if ((drawable != null || tiledController != null) &&
            previousX != Int.MIN_VALUE &&
            previousY != Int.MIN_VALUE &&
            shouldPreserveScreenPosition(normalizedScale = normalizedScale, isGestureActive = isGestureActive)
        ) {
            val dx = previousX - windowLocation[0]
            val dy = previousY - windowLocation[1]
            if (dx != 0 || dy != 0) {
                drawMatrix.postTranslate(dx.toFloat(), dy.toFloat())
                clampTranslation()
                applyDrawMatrix()
            }
        }
        lastWindowX = windowLocation[0]
        lastWindowY = windowLocation[1]
    }

    private fun restorePendingScreenRect() {
        if (lastDrawableWidth <= 0 || lastDrawableHeight <= 0) {
            hasPendingScreenRect = false
            return
        }
        getLocationOnScreen(windowLocation)
        mappedRect.set(0f, 0f, lastDrawableWidth.toFloat(), lastDrawableHeight.toFloat())
        drawMatrix.mapRect(mappedRect)
        val dx = pendingScreenRect.left - (mappedRect.left + windowLocation[0])
        val dy = pendingScreenRect.top - (mappedRect.top + windowLocation[1])
        if (dx != 0f || dy != 0f) {
            drawMatrix.postTranslate(dx, dy)
            applyDrawMatrix()
        }
        hasPendingScreenRect = false
        lastWindowX = windowLocation[0]
        lastWindowY = windowLocation[1]
    }

    private fun currentMaxScale(): Float = computeMaxZoomScale(
        imageWidth = lastDrawableWidth,
        imageHeight = lastDrawableHeight,
        viewWidth = width - paddingLeft - paddingRight,
        viewHeight = height - paddingTop - paddingBottom,
        tiled = tiledController != null,
    )

    private fun clampScaleEnd() {
        val maxScale = currentMaxScale()
        if (normalizedScale < MIN_SCALE) {
            scaleTo(MIN_SCALE, width / 2f, height / 2f)
        } else if (normalizedScale > maxScale) {
            scaleTo(maxScale, width / 2f, height / 2f)
        } else {
            clampTranslation()
            applyDrawMatrix()
        }
        // 收束点（UP/CANCEL 松手）：回落发射只在此评估（捏合中 1.05x 附近振荡被防闪门压住）
        emitZoomImmersive(settled = true)
    }

    private fun clampTranslation() {
        if (lastDrawableWidth <= 0 || lastDrawableHeight <= 0) return
        mappedRect.set(0f, 0f, lastDrawableWidth.toFloat(), lastDrawableHeight.toFloat())
        drawMatrix.mapRect(mappedRect)
        val viewW = (width - paddingLeft - paddingRight).toFloat()
        val viewH = (height - paddingTop - paddingBottom).toFloat()
        var dx = 0f
        var dy = 0f
        if (mappedRect.width() <= viewW) {
            dx = (viewW - mappedRect.width()) / 2f - mappedRect.left + paddingLeft
        } else {
            if (mappedRect.left > paddingLeft) dx = paddingLeft - mappedRect.left
            if (mappedRect.right < viewW + paddingLeft) dx = viewW + paddingLeft - mappedRect.right
        }
        if (mappedRect.height() <= viewH) {
            dy = (viewH - mappedRect.height()) / 2f - mappedRect.top + paddingTop
        } else {
            if (mappedRect.top > paddingTop) dy = paddingTop - mappedRect.top
            if (mappedRect.bottom < viewH + paddingTop) dy = viewH + paddingTop - mappedRect.bottom
        }
        if (dx != 0f || dy != 0f) drawMatrix.postTranslate(dx, dy)
    }

    private fun scaleTo(targetScale: Float, px: Float, py: Float) {
        val factor = targetScale / normalizedScale
        scaleBy(factor, px, py)
    }

    private fun scaleBy(factor: Float, px: Float, py: Float) {
        if (abs(factor - 1f) < 0.001f) return
        val maxScale = currentMaxScale()
        val newScale = normalizedScale * factor
        if (newScale < MIN_SCALE || newScale > maxScale) return
        normalizedScale = newScale
        drawMatrix.postScale(factor, factor, px, py)
        clampTranslation()
        applyDrawMatrix()
        // 捏合中（非收束点）：只放行向上沿（跨过阈值即时发射 true），回落被防闪门压住
        emitZoomImmersive(settled = false)
    }

    private fun applyDrawMatrix() {
        val controller = tiledController
        if (controller != null) {
            invalidate()
            requestVisibleTiles(controller)
        } else {
            imageMatrix = drawMatrix
        }
    }

    private fun requestVisibleTiles(controller: TiledOriginalImageController) {
        val viewW = (width - paddingLeft - paddingRight).toFloat()
        val viewH = (height - paddingTop - paddingBottom).toFloat()
        if (viewW <= 0f || viewH <= 0f) return
        if (!drawMatrix.invert(inverseMatrix)) return
        visibleImageRect.set(
            paddingLeft.toFloat(),
            paddingTop.toFloat(),
            (width - paddingRight).toFloat(),
            (height - paddingBottom).toFloat(),
        )
        inverseMatrix.mapRect(visibleImageRect)
        drawMatrix.getValues(matrixValues)
        val displayScale = matrixValues[Matrix.MSCALE_X]
        controller.updateViewport(
            visibleLeft = visibleImageRect.left,
            visibleTop = visibleImageRect.top,
            visibleRight = visibleImageRect.right,
            visibleBottom = visibleImageRect.bottom,
            displayScale = displayScale,
        )
    }

    /** 检查Drawable是否包含AnimatedImageDrawable（Coil 3 ScaleDrawable的child字段） */
    private fun containsAnimatedDrawable(drawable: Drawable?): Boolean {
        // AnimatedImageDrawable 为 API 28+ 类（本仓 minSdk 26）：低版本上该类不可能出现，
        // 提前短路既满足 NewApi lint，行为也与高版本「GIF→HARDWARE 分层」天然一致
        if (Build.VERSION.SDK_INT < Build.VERSION_CODES.P) return false
        if (drawable == null) return false
        if (drawable is android.graphics.drawable.AnimatedImageDrawable) return true
        // Coil 3 的 ScaleDrawable 将 AnimatedImageDrawable 存在 child 字段中
        try {
            val childField = drawable.javaClass.getDeclaredField("child")
            childField.isAccessible = true
            if (childField.get(drawable) is android.graphics.drawable.AnimatedImageDrawable) return true
        } catch (e: NoSuchFieldException) {
            // 预期路径：非 Coil ScaleDrawable 的普通 Drawable（如 BitmapDrawable）没有 child 字段，静默
        } catch (e: Exception) {
            log("checkAnimatedDrawable 异常: ${e.message}")
        }
        return false
    }

    private fun log(message: String) {
        // 默认静默（isLoggable 任意 tag 默认 INFO）；排查时 adb shell setprop log.tag.QimengZoom DEBUG 打开
        if (Log.isLoggable(TAG, Log.DEBUG)) Log.d(TAG, message)
    }

    companion object {
        private const val TAG = "QimengZoom"
        private const val MIN_SCALE = 0.5f
        private const val DOUBLE_TAP_SCALE = 1.8f

        // 缩放沉浸阈值（2026-09-13 例外增补）：normalizedScale 严格大于此值即放大态
        //（isZoomImmersive 单源判定，本类三处 1.05f 字面量谓词同批收口、行为不变）；
        // 与双击回位阈值（1.1f）语义独立。internal 供同文件纯函数与 ZoomImmersionPolicyTest 引用
        internal const val ZOOM_IMMERSIVE_THRESHOLD = 1.05f

        private const val SWIPE_DISTANCE_DP = 60
        private const val SWIPE_VELOCITY = 800f

        // Z1：未放大态横向主导请求父层不拦截的横向位移门槛（dp）。取 4dp、低于系统 touch
        // slop（通常 8dp）：首个 onScroll（GestureDetector 欧氏 slop bypass）即可达标，先于
        // 父层 verticalScroll 竖向拦截出手；再小会被轻微横向抖动误锁下滑（W 拍板⑧「海报态
        // 可小幅下滑」受损），再大则斜滑竞速输给父层竖向 slop（丢切件 bug 复活），4dp 两头留档
        private const val HORIZONTAL_DOMINANT_REQUEST_DP = 4

        // 硬件渲染安全阈值：长边超过此值的图走 LAYER_TYPE_SOFTWARE。
        // GpuInfo.maxTextureSize() 返回 OpenGL 理论上限（如 Adreno 750 探测得 16384），但厂商 GPU 驱动
        // 对超大 bitmap 无法正确应用 MATRIX 缩放（实测 8000x8000 走 HARDWARE 时图按原始像素从左上角
        // 绘制，matrix 失效，表现为左上角小方块）。4096 是业界公认稳定值（Glide/Fresco 默认上限，
        // Android Canvas 软件层 Skia MAXMIMUM_BITMAP_SIZE=32766 远大于此不会崩），与 GpuInfo 探测失败
        // 回退值 DEFAULT_MAX_TEXTURE_SIZE=4096 一致。注意：此阈值仅用于渲染层选择，与预载策略的
        // 超大图判定（DetailPreloadPolicy.HUGE_IMAGE_LONG_SIDE，同为 4096）口径对齐但职责独立。
        private const val HARDWARE_RENDER_SAFE_SIZE = 4096
    }

}

/**
 * 未放大态拖动切件判定（任务V V2 新增，纯函数无 Android 依赖，行为由 SiblingSwipePolicyTest
 * 锁定）：|accumX| 达距离阈值 且 横向占优才切——慢拖收尾无 fling 事件也能切件。
 * 方向口径与 onFling 一致：View.onScroll 的 distanceX=上次x-当前x，手指左移 accumX>0 →
 * +1（下一张）；右移 accumX<0 → -1（上一张）。
 */
internal fun swipeDeltaFromDrag(accumX: Float, accumY: Float, swipeDistancePx: Float): Int? = when {
    abs(accumX) > swipeDistancePx && abs(accumX) > abs(accumY) -> if (accumX > 0f) 1 else -1
    else -> null
}

/**
 * 未放大态横向主导判定（任务Z Z1 新增，纯函数无 Android 依赖，行为由 SiblingSwipePolicyTest
 * 锁定）：|accumX| 超过请求门槛 且 横向占优（|accumX| > |accumY|）→ true，调用方据此向父层
 * requestDisallowInterceptTouchEvent（防 verticalScroll 竖向 slop 拦截 CANCEL 切件手势流）；
 * 纵向主导返回 false——保留 W 拍板⑧「海报态可小幅下滑」语义（下滑手势交还父层滚动）。
 * 门槛取值论证见 HORIZONTAL_DOMINANT_REQUEST_DP 常量注。
 */
internal fun isHorizontalDominantDrag(accumX: Float, accumY: Float, requestThresholdPx: Float): Boolean =
    abs(accumX) > requestThresholdPx && abs(accumX) > abs(accumY)

/**
 * 容器尺寸变化时是否自愈重居中（任务W W2 新增，纯函数无 Android 依赖，行为由
 * ZoomResizePolicyTest 锁定）：仅基态（normalizedScale==1，未缩放）且非手势期才重置
 * ——用户缩放态不可被容器变化销毁；手势期（双指/拖拽进行中）不抢状态机。
 */
internal fun shouldRecenterOnResize(isGestureActive: Boolean, normalizedScale: Float): Boolean =
    !isGestureActive && normalizedScale == 1f

/**
 * 窗口位置变化时是否补偿位移（纯函数，单测锁定）：
 * 仅在用户主动放大且非手势期补偿屏幕位置；未放大基态（`normalizedScale <= 1.05f`）必须始终
 * 保持居中，杜绝页面转场或系统栏动画中间帧的瞬态屏幕坐标将原图平推错位。
 */
internal fun shouldPreserveScreenPosition(normalizedScale: Float, isGestureActive: Boolean): Boolean =
    !isGestureActive && isZoomImmersive(normalizedScale)

/**
 * 缩放沉浸阈值判定（2026-09-13 缩放沉浸例外增补，纯函数无 Android 依赖，行为由
 * ZoomImmersionPolicyTest 锁定）：normalizedScale 严格大于 ZOOM_IMMERSIVE_THRESHOLD
 * 即视为放大态。口径单源：类内三处既有 1.05f 字面量谓词（onScroll 未放大态分支 /
 * onFling 切件禁用 / UP 慢拖切件门控）同批收口到此，行为逐位等价（<=1.05f ==
 * !isZoomImmersive）；双击回位判定（>1.1f）口径独立、不在此列。
 */
internal fun isZoomImmersive(normalizedScale: Float): Boolean =
    normalizedScale > ZoomImageView.ZOOM_IMMERSIVE_THRESHOLD
