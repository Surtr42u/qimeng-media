package media.qimeng.app.core.data.events

import androidx.lifecycle.DefaultLifecycleObserver
import androidx.lifecycle.LifecycleOwner
import androidx.lifecycle.ProcessLifecycleOwner
import javax.inject.Inject
import javax.inject.Singleton

/**
 * 行为补传启动接线（M4-4 + P6.5-4a）：
 * - 冷启一次性清理已退役 `DeviceApplyWorker` 的孤儿任务（[EventSyncScheduler.cancelRetiredWorks]）；
 * - 周期兜底：KEEP 幂等注册（[EventSyncScheduler.ensurePeriodicSync]）；
 * - 冷启积压探测：仅当库内仍有未上传事件时才入队一次性 WorkManager 兜底；
 * - 前台生命周期：进前台仅在有积压时直连补传，退后台 [onStop] 立即冲刷防抖窗内积压。
 */
@Singleton
class EventSyncBootstrapper @Inject constructor(
    private val scheduler: EventSyncScheduler,
) : DefaultLifecycleObserver {

    fun onAppCreate() {
        scheduler.cancelRetiredWorks()
        scheduler.ensurePeriodicSync()
        scheduler.recoverPendingBacklogOnStartup()
        ProcessLifecycleOwner.get().lifecycle.addObserver(this)
    }

    /** 回前台（含首启进前台）：仅当库内存在积压时才触发补传。 */
    override fun onStart(owner: LifecycleOwner) {
        scheduler.flushPendingIfAny()
    }

    /** 退后台：立即冲刷前台 4 秒防抖窗内的积压事件，减少进程被系统回收前的残留。 */
    override fun onStop(owner: LifecycleOwner) {
        scheduler.flushNow()
    }
}
