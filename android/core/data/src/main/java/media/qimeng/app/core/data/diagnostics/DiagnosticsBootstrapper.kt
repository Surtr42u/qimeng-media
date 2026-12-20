package media.qimeng.app.core.data.diagnostics

import androidx.annotation.VisibleForTesting
import androidx.lifecycle.DefaultLifecycleObserver
import androidx.lifecycle.LifecycleOwner
import androidx.lifecycle.ProcessLifecycleOwner
import javax.inject.Inject
import javax.inject.Singleton
import media.qimeng.app.core.network.NetworkDiagnosticInterceptor
import media.qimeng.app.core.network.NetworkDiagnosticSample

/**
 * 客户端异常、卡顿监测与自动诊断包的启动接线（App `onCreate` 调一次 [onAppCreate]）：
 * - 全局未捕获异常：先同步记录脱敏日志（[ClientLogRecorder.recordSync]）与崩溃诊断包
 *   （[DiagnosticBundleManager.recordCrashBundleSync]），再限时 `<= 1.5s` 补发普通日志，
 *   最后交还原处理器；包装全程吞异常，绝不干扰系统崩溃流程；
 * - 网络诊断监听：将 `:core:network` 的 [NetworkDiagnosticInterceptor] 回调绑定至时间线与诊断包管理器
 *   （避免 `:core:network` 反向依赖 `:core:data` 或引发 Hilt 成环）；
 * - 前后台生命周期：`ON_START` 异步补传积压日志与待传诊断包并启动 [MainThreadWatchdog]，
 *   `ON_STOP` 暂停 [MainThreadWatchdog] 防止退后台误报与唤醒耗电。
 */
@Singleton
class DiagnosticsBootstrapper private constructor(
    private val recorder: ClientLogRecorder,
    private val watchdog: MainThreadWatchdog,
    private val bundleManager: DiagnosticBundleManager?,
    private val timelineBuffer: DiagnosticTimelineBuffer?,
    private val networkDiagnosticInterceptor: NetworkDiagnosticInterceptor?,
    @Suppress("UNUSED_PARAMETER") marker: Unit,
) : DefaultLifecycleObserver {

    @Inject
    constructor(
        recorder: ClientLogRecorder,
        watchdog: MainThreadWatchdog,
        bundleManager: DiagnosticBundleManager,
        timelineBuffer: DiagnosticTimelineBuffer,
        networkDiagnosticInterceptor: NetworkDiagnosticInterceptor,
    ) : this(
        recorder = recorder,
        watchdog = watchdog,
        bundleManager = bundleManager,
        timelineBuffer = timelineBuffer,
        networkDiagnosticInterceptor = networkDiagnosticInterceptor,
        marker = Unit,
    )

    /** 兼容仅需崩溃/补传的轻量测试构造。 */
    constructor(recorder: ClientLogRecorder) : this(
        recorder = recorder,
        watchdog = MainThreadWatchdog(
            recorder = recorder,
            playerBreadcrumbs = null,
            postToMain = { false },
            mainThreadStackTrace = { "" },
        ),
        bundleManager = null,
        timelineBuffer = null,
        networkDiagnosticInterceptor = null,
        marker = Unit,
    )

    /** 供单测自定义全部可选组件的内部构造。 */
    internal constructor(
        recorder: ClientLogRecorder,
        watchdog: MainThreadWatchdog,
        bundleManager: DiagnosticBundleManager?,
        timelineBuffer: DiagnosticTimelineBuffer?,
        networkDiagnosticInterceptor: NetworkDiagnosticInterceptor?,
    ) : this(
        recorder = recorder,
        watchdog = watchdog,
        bundleManager = bundleManager,
        timelineBuffer = timelineBuffer,
        networkDiagnosticInterceptor = networkDiagnosticInterceptor,
        marker = Unit,
    )

    fun onAppCreate() {
        networkDiagnosticInterceptor?.attachListener(::onNetworkDiagnosticEvent)
        installCrashHandler()
        ProcessLifecycleOwner.get().lifecycle.addObserver(this)
    }

    /** 回前台（含首启进前台）：异步补发持久化积压并启动主线程卡顿监测。 */
    override fun onStart(owner: LifecycleOwner) {
        onForegroundStart()
    }

    /** 退后台：立即暂停主线程卡顿监测。 */
    override fun onStop(owner: LifecycleOwner) {
        onBackgroundStop()
    }

    @VisibleForTesting
    internal fun onForegroundStart() {
        recorder.flushAsync()
        bundleManager?.flushAsync()
        watchdog.start()
    }

    @VisibleForTesting
    internal fun onBackgroundStop() {
        watchdog.stop()
    }

    @VisibleForTesting
    internal fun createUncaughtExceptionHandler(
        previous: Thread.UncaughtExceptionHandler?,
    ): Thread.UncaughtExceptionHandler = Thread.UncaughtExceptionHandler { thread, throwable ->
        try {
            val summary = "Uncaught exception on thread=${thread.name}: " +
                "${throwable::class.java.name}: ${throwable.message}"
            val stack = throwable.stackTraceToString()
            recorder.recordSync(
                level = ClientLogLevel.ERROR,
                message = summary,
                stack = stack,
                page = PAGE_CRASH,
                category = ClientLogRecorder.CATEGORY_CRASH,
            )
            bundleManager?.recordCrashBundleSync(
                summary = summary,
                fingerprint = "crash:${throwable::class.java.name}:${stack.lineSequence().take(2).joinToString("|")}",
                stackDetail = stack,
            )
            recorder.flushBlockingOnCrash()
        } catch (ignored: Throwable) {
            // 上报器自身异常绝不外抛（必须把崩溃原样交还给系统流程）
        }
        previous?.uncaughtException(thread, throwable)
    }

    private fun onNetworkDiagnosticEvent(sample: NetworkDiagnosticSample) {
        val isError = sample.errorName != null ||
            (sample.statusCode ?: 0) >= NetworkDiagnosticInterceptor.HTTP_SERVER_ERROR_MIN
        val level = if (isError) DiagnosticTimelineBuffer.LEVEL_ERROR else DiagnosticTimelineBuffer.LEVEL_WARN
        val outcome = sample.errorName ?: sample.statusCode?.toString() ?: "unknown"
        val name = "${sample.method} ${sample.path}"
        val detail = "status=${sample.statusCode ?: "io_error"} err=${sample.errorName ?: "none"} durationMs=${sample.durationMs}"
        timelineBuffer?.record(
            kind = DiagnosticTimelineBuffer.KIND_NETWORK,
            name = name,
            durationMs = sample.durationMs,
            level = level,
            detail = detail,
        )
        bundleManager?.triggerBundle(
            trigger = DiagnosticTrigger.NETWORK_ERROR,
            summary = "Network $name outcome=$outcome durationMs=${sample.durationMs}",
            fingerprint = "net:${sample.method}:${sample.path}:$outcome",
        )
    }

    private fun installCrashHandler() {
        val previous = Thread.getDefaultUncaughtExceptionHandler()
        Thread.setDefaultUncaughtExceptionHandler(createUncaughtExceptionHandler(previous))
    }

    companion object {
        /** 崩溃条目的 page 定位标记。 */
        const val PAGE_CRASH = "crash"
    }
}
