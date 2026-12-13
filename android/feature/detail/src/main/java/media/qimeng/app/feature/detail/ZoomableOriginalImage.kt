package media.qimeng.app.feature.detail

import android.content.Context
import android.graphics.drawable.Animatable
import android.graphics.drawable.Drawable
import android.util.Log
import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material3.CircularProgressIndicator
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Surface
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.runtime.Composable
import androidx.compose.runtime.DisposableEffect
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableIntStateOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberUpdatedState
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.unit.dp
import androidx.compose.ui.viewinterop.AndroidView
import androidx.lifecycle.Lifecycle
import androidx.lifecycle.compose.LocalLifecycleOwner
import androidx.lifecycle.repeatOnLifecycle
import coil3.SingletonImageLoader
import dagger.hilt.android.EntryPointAccessors
import java.util.concurrent.atomic.AtomicReference
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.awaitCancellation
import kotlinx.coroutines.delay
import kotlinx.coroutines.launch
import media.qimeng.app.core.data.coil.OriginalDownloadProgress
import media.qimeng.app.core.data.coil.OriginalFileLease
import media.qimeng.app.core.data.coil.OriginalImageLoaderEntryPoint
import media.qimeng.app.core.data.prefetch.MemoryPressure
import media.qimeng.app.core.model.AssetDetail
import media.qimeng.app.feature.detail.image.OriginalImageLoadOutcome
import media.qimeng.app.feature.detail.image.OriginalLoadPhase
import media.qimeng.app.feature.detail.image.OriginalProgressGate
import media.qimeng.app.feature.detail.image.OriginalProgressUiState
import media.qimeng.app.feature.detail.image.TiledOriginalImageController
import media.qimeng.app.feature.detail.image.ZoomImageView
import media.qimeng.app.feature.detail.image.loadOriginalImagePipeline
import media.qimeng.app.feature.detail.image.sampleTopLuminanceAsync

/** 解码失败覆盖层文案区横向内边距（窄文案可读性；舞台中央提示不顶满宽） */
private val DECODE_ERROR_HORIZONTAL_PADDING = 24.dp

/** `> 150 ms` 原图加载进度环容器样式常量 */
private val PROGRESS_INDICATOR_SIZE = 32.dp
private val PROGRESS_STROKE_WIDTH = 3.dp
private val PROGRESS_PILL_CORNER = 16.dp
private val PROGRESS_PILL_HORIZONTAL_PADDING = 20.dp
private val PROGRESS_PILL_VERTICAL_PADDING = 16.dp
private val PROGRESS_ITEM_SPACING = 10.dp
private const val PROGRESS_PILL_ALPHA = 0.72f

/** 获取详情原图管线 Hilt 入口点（Preview 或非 Hilt 测试环境安全回退 null）。 */
@Composable
internal fun rememberOriginalImageEntryPoint(context: Context): OriginalImageLoaderEntryPoint? =
    remember(context) {
        runCatching {
            EntryPointAccessors.fromApplication(
                context.applicationContext,
                OriginalImageLoaderEntryPoint::class.java,
            )
        }.getOrNull()
    }

/**
 * 详情图片/动图原图 1:1 零让步渲染内容件（`P6.5-4b` / `D-23` #1/#2）：
 * - 彻底去除 `1024px` 缩略图占位，改为 `< 150 ms` 零提示直出原图、仅 `≥ 150 ms` 显示轻量真实百分比进度环；
 * - 实际加载与 1:1 瓦片/硬件直出分流下沉至 [loadOriginalImagePipeline]（零 4096 静默缩图）；
 * - `StatusBarLuminance` 顶部取色解耦至已缓存缩略图/小缩样或瓦片底图，绝不迫使原图整张软解。
 */
@Composable
internal fun ZoomableOriginalImage(
    asset: AssetDetail,
    modifier: Modifier,
    onSingleTap: () -> Unit,
    onSwipe: (direction: Int) -> Unit,
    onZoomImmersiveChanged: (Boolean) -> Unit = {},
    onExitDetail: () -> Unit = {},
    onImageLoading: () -> Unit = {},
    onImageLoaded: (Int, Int, Double?) -> Unit = { _, _, _ -> },
    onLuminanceSampled: (Double) -> Unit = {},
) {
    // 手势回调在 factory 里只 set 一次，经此桥转发到最新动作（组合局部值变化不重建 View）
    val bridge = remember { ZoomGestureBridge() }
    bridge.onSingleTap = onSingleTap
    bridge.onSwipe = onSwipe
    bridge.onZoomImmersiveChanged = onZoomImmersiveChanged

    val context = LocalContext.current
    val lifecycleOwner = LocalLifecycleOwner.current
    val entryPoint = rememberOriginalImageEntryPoint(context)
    val originalAccess = remember(entryPoint) { entryPoint?.originalImageLoaderAccess() }
    val originalFileStore = remember(entryPoint) { entryPoint?.originalFileStore() }
    val schedulingSignals = remember(entryPoint) { entryPoint?.schedulingSignals() }
    val currentOnLoading by rememberUpdatedState(onImageLoading)
    val currentOnLoaded by rememberUpdatedState(onImageLoaded)
    val currentOnLuminance by rememberUpdatedState(onLuminanceSampled)

    var originalDrawable by remember(asset.id, asset.origUrl) { mutableStateOf<Drawable?>(null) }
    var tiledController by remember(asset.id, asset.origUrl) { mutableStateOf<TiledOriginalImageController?>(null) }
    val activeTiledRef = remember(asset.id, asset.origUrl) { AtomicReference<TiledOriginalImageController?>(null) }
    val activeLeaseRef = remember(asset.id, asset.origUrl) { AtomicReference<OriginalFileLease?>(null) }

    var loadPhase by remember(asset.id, asset.origUrl) { mutableStateOf(OriginalLoadPhase.IDLE) }
    var downloadProgress by remember(asset.id, asset.origUrl) {
        mutableStateOf(OriginalDownloadProgress(bytesRead = 0L, totalBytes = asset.sizeBytes))
    }
    var progressDelayElapsed by remember(asset.id, asset.origUrl) { mutableStateOf(false) }

    var decodeFailed by remember(asset.id, asset.origUrl) { mutableStateOf(false) }
    var failureKind by remember(asset.id, asset.origUrl) { mutableStateOf(ImageFailureKind.DECODE) }
    var retryAttempt by remember(asset.id, asset.origUrl) { mutableIntStateOf(0) }

    // 换图或离页时确定性释放瓦片控制器与持有的原图文件租约（含 OFF 档临时文件删除）。
    DisposableEffect(asset.id, asset.origUrl) {
        onDispose {
            activeTiledRef.getAndSet(null)?.release()
            activeLeaseRef.getAndSet(null)?.close()
        }
    }

    // 实时转发全局内存水位至活跃瓦片控制器（MODERATE 缩容 / CRITICAL 立即清空瓦片）。
    LaunchedEffect(schedulingSignals, tiledController) {
        val signals = schedulingSignals ?: return@LaunchedEffect
        val controller = tiledController ?: return@LaunchedEffect
        signals.snapshot.collect { snap ->
            controller.onMemoryPressure(snap.memoryPressure)
        }
    }

    // >150ms 延迟门控：低于 150ms 完成加载时本协程取消，进度环绝不闪现。
    val isLoadingActive = loadPhase == OriginalLoadPhase.DOWNLOADING || loadPhase == OriginalLoadPhase.DECODING
    LaunchedEffect(asset.id, asset.origUrl, retryAttempt, isLoadingActive) {
        if (!isLoadingActive) {
            progressDelayElapsed = false
            return@LaunchedEffect
        }
        progressDelayElapsed = false
        delay(OriginalProgressGate.PROGRESS_INDICATOR_DELAY_MS)
        progressDelayElapsed = true
    }

    val progressUi = OriginalProgressGate.evaluate(
        phase = loadPhase,
        elapsedMs = if (progressDelayElapsed) OriginalProgressGate.PROGRESS_INDICATOR_DELAY_MS else 0L,
        bytesRead = downloadProgress.bytesRead,
        totalBytes = downloadProgress.totalBytes,
    )

    Box(modifier = modifier) {
        AndroidView(
            modifier = Modifier.fillMaxSize(),
            factory = { ctx ->
                ZoomImageView(ctx).also { view ->
                    view.onSingleTap = { bridge.onSingleTap() }
                    view.onSwipe = { direction -> bridge.onSwipe(direction) }
                    view.onZoomImmersiveChanged = { zoomed -> bridge.onZoomImmersiveChanged(zoomed) }
                    view.contentDescription = ctx.getString(R.string.detail_image_zoom_desc)
                }
            },
            onReset = null,
            onRelease = { view ->
                view.setTiledOriginalImage(null)
                view.setImageDrawable(null)
            },
            update = { view ->
                val currentTiled = tiledController
                if (currentTiled != null) {
                    view.setTiledOriginalImage(currentTiled)
                } else {
                    view.setTiledOriginalImage(null)
                    if (view.drawable !== originalDrawable) {
                        view.setImageDrawable(originalDrawable)
                        if (lifecycleOwner.lifecycle.currentState.isAtLeast(Lifecycle.State.RESUMED) &&
                            originalDrawable != null &&
                            view.drawable === originalDrawable
                        ) {
                            (view.drawable as? Animatable)?.start()
                        }
                    }
                }
            },
        )

        if (!decodeFailed && progressUi.visible) {
            OriginalLoadingOverlay(
                progressUi = progressUi,
                modifier = Modifier.align(Alignment.Center),
            )
        }

        if (decodeFailed) {
            DecodeErrorOverlay(
                failureKind = failureKind,
                onRetry = {
                    decodeFailed = false
                    retryAttempt += 1
                },
                onExit = onExitDetail,
                modifier = Modifier.fillMaxSize(),
            )
        }
    }

    // 单个页面持有一次原图加载。repeatOnLifecycle 串行取消/恢复，View 更新只消费结果。
    LaunchedEffect(asset.id, asset.origUrl, retryAttempt, lifecycleOwner) {
        val url = asset.origUrl ?: return@LaunchedEffect
        val thumbLoader = SingletonImageLoader.get(context)
        val originalLoader = originalAccess?.imageLoader ?: thumbLoader
        val thumbUrl = (asset.thumbUrl ?: asset.thumbUrlMd)?.takeIf { it.isNotBlank() && it != url }

        lifecycleOwner.lifecycle.repeatOnLifecycle(Lifecycle.State.RESUMED) {
            try {
                if (originalDrawable == null && tiledController == null) {
                    currentOnLoading()
                    decodeFailed = false
                    failureKind = ImageFailureKind.DECODE
                    downloadProgress = OriginalDownloadProgress(bytesRead = 0L, totalBytes = asset.sizeBytes)
                    loadPhase = OriginalLoadPhase.DOWNLOADING
                    val totalStartNs = System.nanoTime()

                    try {
                        val outcome = loadOriginalImagePipeline(
                            context = context,
                            asset = asset,
                            url = url,
                            originalLoader = originalLoader,
                            thumbLoader = thumbLoader,
                            originalFileStore = originalFileStore,
                            diskCacheEnabled = originalAccess?.isDiskCacheEnabled == true,
                            memoryPressureProvider = {
                                schedulingSignals?.currentSnapshot()?.memoryPressure ?: MemoryPressure.NORMAL
                            },
                            onProgress = { progress ->
                                downloadProgress = OriginalDownloadProgress(
                                    bytesRead = progress.bytesRead,
                                    totalBytes = progress.totalBytes ?: asset.sizeBytes,
                                )
                            },
                            onPhaseChanged = { nextPhase -> loadPhase = nextPhase },
                        )
                        when (outcome) {
                            is OriginalImageLoadOutcome.TiledReady -> {
                                activeTiledRef.getAndSet(outcome.controller)?.release()
                                tiledController = outcome.controller
                                loadPhase = OriginalLoadPhase.READY
                                currentOnLoaded(outcome.width, outcome.height, outcome.precomputedLuminance)
                            }

                            is OriginalImageLoadOutcome.DrawableReady -> {
                                outcome.retainedLease?.let { retained ->
                                    activeLeaseRef.getAndSet(retained)?.close()
                                }
                                originalDrawable = outcome.drawable
                                loadPhase = OriginalLoadPhase.READY
                                currentOnLoaded(outcome.width, outcome.height, outcome.precomputedLuminance)
                                if (outcome.precomputedLuminance == null) {
                                    val tempLease = outcome.luminanceLease
                                    val localFile = tempLease?.file ?: outcome.retainedLease?.file
                                    launch {
                                        try {
                                            sampleTopLuminanceAsync(context, thumbLoader, thumbUrl, localFile)
                                                ?.let { currentOnLuminance(it) }
                                        } finally {
                                            tempLease?.close()
                                        }
                                    }
                                } else {
                                    outcome.luminanceLease?.close()
                                }
                            }
                        }
                        Log.d(
                            DETAIL_PERF_LOG_TAG,
                            formatOriginalLoadedLog(
                                mediaType = asset.mediaType,
                                renderMode = outcome.renderMode,
                                origSource = outcome.sourceLabel,
                                fetchDecodeMs = outcome.decodeElapsedMs,
                                totalMs = nanosToElapsedMs(totalStartNs),
                                sizeBytes = asset.sizeBytes,
                                width = outcome.width,
                                height = outcome.height,
                            ),
                        )
                    } catch (cancelled: CancellationException) {
                        throw cancelled
                    } catch (error: Throwable) {
                        failureKind = classifyImageFailure(error)
                        loadPhase = OriginalLoadPhase.FAILED
                        decodeFailed = true
                        Log.d(
                            DETAIL_PERF_LOG_TAG,
                            formatOriginalFailedLog(
                                mediaType = asset.mediaType,
                                failureKind = failureKind,
                                totalMs = nanosToElapsedMs(totalStartNs),
                                sizeBytes = asset.sizeBytes,
                            ),
                        )
                    }
                }
                if (originalDrawable != null) {
                    (originalDrawable as? Animatable)?.start()
                }
                awaitCancellation()
            } finally {
                (originalDrawable as? Animatable)?.stop()
            }
        }
    }
}

/** `> 150 ms` 原图加载轻量进度环覆盖层（取代 1024px 缩略图占位，深/浅主题与沉浸黑底均清晰可读）。 */
@Composable
private fun OriginalLoadingOverlay(
    progressUi: OriginalProgressUiState,
    modifier: Modifier = Modifier,
) {
    Surface(
        modifier = modifier,
        shape = RoundedCornerShape(PROGRESS_PILL_CORNER),
        color = Color.Black.copy(alpha = PROGRESS_PILL_ALPHA),
        contentColor = Color.White,
    ) {
        Column(
            modifier = Modifier.padding(
                horizontal = PROGRESS_PILL_HORIZONTAL_PADDING,
                vertical = PROGRESS_PILL_VERTICAL_PADDING,
            ),
            horizontalAlignment = Alignment.CenterHorizontally,
            verticalArrangement = Arrangement.spacedBy(PROGRESS_ITEM_SPACING),
        ) {
            val percent = progressUi.percent
            if (!progressUi.isDecoding && percent != null) {
                CircularProgressIndicator(
                    progress = { (percent / 100f).coerceIn(0f, 1f) },
                    modifier = Modifier.size(PROGRESS_INDICATOR_SIZE),
                    color = Color.White,
                    trackColor = Color.White.copy(alpha = 0.25f),
                    strokeWidth = PROGRESS_STROKE_WIDTH,
                )
            } else {
                CircularProgressIndicator(
                    modifier = Modifier.size(PROGRESS_INDICATOR_SIZE),
                    color = Color.White,
                    trackColor = Color.White.copy(alpha = 0.25f),
                    strokeWidth = PROGRESS_STROKE_WIDTH,
                )
            }
            val label = when {
                progressUi.isDecoding -> stringResource(R.string.detail_original_decoding)
                percent != null -> stringResource(R.string.detail_original_loading_percent, percent)
                else -> stringResource(R.string.detail_original_loading)
            }
            Text(
                text = label,
                style = MaterialTheme.typography.bodySmall,
                color = Color.White,
            )
        }
    }
}

/** 解码失败覆盖层（RES #27）：舞台中央中文提示 + 重试/返回两按钮。 */
@Composable
private fun DecodeErrorOverlay(
    failureKind: ImageFailureKind,
    onRetry: () -> Unit,
    onExit: () -> Unit,
    modifier: Modifier = Modifier,
) {
    Box(modifier = modifier.background(Color.Black), contentAlignment = Alignment.Center) {
        Column(horizontalAlignment = Alignment.CenterHorizontally) {
            Text(
                text = stringResource(
                    when (failureKind) {
                        ImageFailureKind.NETWORK -> R.string.detail_image_network_failed
                        ImageFailureKind.MEMORY -> R.string.detail_image_memory_failed
                        ImageFailureKind.DECODE -> R.string.detail_image_decode_failed
                    },
                ),
                color = Color.White,
                modifier = Modifier.padding(horizontal = DECODE_ERROR_HORIZONTAL_PADDING),
            )
            Row {
                TextButton(onClick = onRetry) {
                    Text(text = stringResource(R.string.detail_retry), color = Color.White)
                }
                TextButton(onClick = onExit) {
                    Text(text = stringResource(R.string.detail_back), color = Color.White)
                }
            }
        }
    }
}

/** 手势/状态回调桥：ZoomImageView 的 Kotlin 回调持一次性引用，经可变字段转发到最新动作 */
private class ZoomGestureBridge {
    var onSingleTap: () -> Unit = {}
    var onSwipe: (Int) -> Unit = {}
    var onZoomImmersiveChanged: (Boolean) -> Unit = {}
}
