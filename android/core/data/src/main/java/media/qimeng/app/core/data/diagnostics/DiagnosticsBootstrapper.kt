package media.qimeng.app.core.data.diagnostics

import androidx.annotation.VisibleForTesting
import androidx.lifecycle.DefaultLifecycleObserver
import androidx.lifecycle.LifecycleOwner
import androidx.lifecycle.ProcessLifecycleOwner
import javax.inject.Inject
import javax.inject.Singleton

/**
 * 客户端异常与卡顿监测的启动接线（App `onCreate` 调一次 [onAppCreate]）：
 * - 全局未捕获异常：先同步记录脱敏日志并落盘（[ClientLogRecorder.recordSync]），再限时 `<= 1.5s`
 *   补发（[ClientLogRecorder.flushBlockingOnCrash]），最后交还原处理器；包装全程吞异常，
 *   绝不干扰系统崩溃流程；
 * - 前后台生命周期：`ON_START` 异步补传积压日志并启动 [MainThreadWatchdog]，
 *   `ON_STOP` 暂停 [MainThreadWatchdog] 防止退后台误报与唤醒耗电。
 */
@Singleton
class DiagnosticsBootstrapper @Inject constructor(
    private val recorder: ClientLogRecorder,
    private val watchdog: MainThreadWatchdog,
) : DefaultLifecycleObserver {

    /** 兼容仅需崩溃/补传的轻量测试构造。 */
    constructor(recorder: ClientLogRecorder) : this(
        recorder = recorder,
        watchdog = MainThreadWatchdog(
            recorder = recorder,
            playerBreadcrumbs = null,
            postToMain = { false },
            mainThreadStackTrace = { "" },
        ),
    )

    fun onAppCreate() {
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
            recorder.recordSync(
                level = ClientLogLevel.ERROR,
                message = "Uncaught exception on thread=${thread.name}: " +
                    "${throwable::class.java.name}: ${throwable.message}",
                stack = throwable.stackTraceToString(),
                page = PAGE_CRASH,
                category = ClientLogRecorder.CATEGORY_CRASH,
            )
            recorder.flushBlockingOnCrash()
        } catch (ignored: Throwable) {
            // 上报器自身异常绝不外抛（必须把崩溃原样交还给系统流程）
        }
        previous?.uncaughtException(thread, throwable)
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
