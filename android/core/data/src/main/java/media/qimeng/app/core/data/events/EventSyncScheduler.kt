package media.qimeng.app.core.data.events

import android.content.Context
import android.util.Log
import androidx.work.ExistingPeriodicWorkPolicy
import androidx.work.ExistingWorkPolicy
import androidx.work.OneTimeWorkRequestBuilder
import androidx.work.PeriodicWorkRequestBuilder
import androidx.work.WorkManager
import dagger.hilt.android.qualifiers.ApplicationContext
import java.util.concurrent.TimeUnit
import javax.inject.Inject
import javax.inject.Singleton
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Job
import kotlinx.coroutines.delay
import kotlinx.coroutines.launch
import media.qimeng.app.core.network.di.ApplicationScope

/**
 * 行为补传调度器（M4-4 + P6.5-4a 根因 #6 治理）：
 * - 前台写入事件先落 `qimeng_events.db` 防丢，再由单协程 4 秒防抖窗合并后直连 [ViewEventQueue.drain] 批量出网；
 * - 详情离场 / App 退后台调用 [flushNow] 取消防抖等待并立即冲刷；
 * - WorkManager 仅在以下三类兜底情形入队：
 *   1) 前台直发出现失败/离线（`keptForRetry > 0`）；
 *   2) 进程冷启时库内仍有积压（`pendingCount() > 0`）；
 *   3) 既有 15 分钟周期兜底（[ensurePeriodicSync]）。
 *
 * **刻意不加 NetworkType.CONNECTED 约束**（与上传链一致）：弱网/隔离网段下避免依赖系统 VALIDATED 判定。
 */
internal interface EventSyncWorkEnqueuer {
    fun enqueueOneTimeSync()
    fun ensurePeriodicSync()
    fun cancelRetiredOrphanWorks()
}

private class WorkManagerEventSyncEnqueuer(
    private val context: Context,
) : EventSyncWorkEnqueuer {

    private val workManager: WorkManager get() = WorkManager.getInstance(context)

    override fun enqueueOneTimeSync() {
        workManager.enqueueUniqueWork(
            EventSyncWorkSpec.UNIQUE_SYNC_NOW_NAME,
            ExistingWorkPolicy.KEEP,
            OneTimeWorkRequestBuilder<EventSyncWorker>()
                .addTag(EventSyncWorkSpec.TAG_EVENT_SYNC)
                .build(),
        )
    }

    override fun ensurePeriodicSync() {
        workManager.enqueueUniquePeriodicWork(
            EventSyncWorkSpec.UNIQUE_SYNC_PERIODIC_NAME,
            ExistingPeriodicWorkPolicy.KEEP,
            PeriodicWorkRequestBuilder<EventSyncWorker>(
                EventSyncWorkSpec.PERIODIC_INTERVAL_MILLIS,
                TimeUnit.MILLISECONDS,
            )
                .addTag(EventSyncWorkSpec.TAG_EVENT_SYNC)
                .build(),
        )
    }

    override fun cancelRetiredOrphanWorks() {
        workManager.cancelUniqueWork(EventSyncWorkSpec.RETIRED_DEVICE_APPLY_NAME)
        workManager.cancelUniqueWork(EventSyncWorkSpec.RETIRED_DEVICE_APPLY_PERIODIC_NAME)
        workManager.cancelUniqueWork(EventSyncWorkSpec.RETIRED_DEVICE_APPLY_NOW_NAME)
        workManager.cancelAllWorkByTag(EventSyncWorkSpec.RETIRED_DEVICE_APPLY_TAG)
    }
}

@Singleton
class EventSyncScheduler private constructor(
    private val queue: ViewEventQueue,
    private val workEnqueuer: EventSyncWorkEnqueuer,
    private val applicationScope: CoroutineScope,
    private val debounceMs: Long,
) {

    @Inject
    constructor(
        @ApplicationContext context: Context,
        queue: ViewEventQueue,
        @ApplicationScope applicationScope: CoroutineScope,
    ) : this(
        queue = queue,
        workEnqueuer = WorkManagerEventSyncEnqueuer(context),
        applicationScope = applicationScope,
        debounceMs = FOREGROUND_SYNC_DEBOUNCE_MS,
    )

    internal constructor(
        queue: ViewEventQueue,
        workEnqueuer: EventSyncWorkEnqueuer,
        applicationScope: CoroutineScope,
        debounceMs: Long = FOREGROUND_SYNC_DEBOUNCE_MS,
    ) : this(
        queue = queue,
        workEnqueuer = workEnqueuer,
        applicationScope = applicationScope,
        debounceMs = debounceMs,
    )

    private val lock = Any()
    private var debounceJob: Job? = null
    private var drainInFlight = false
    private var drainRequestedAgain = false

    /**
     * 前台写入后调度一次防抖合并补传：4 秒内连发的 OPEN/PLAY/DWELL 自动合并为单批直连出网，
     * 不再每次写入都唤醒 WorkManager/SQLite JobScheduler。
     */
    fun requestSyncNow() {
        synchronized(lock) {
            debounceJob?.cancel()
            debounceJob = applicationScope.launch {
                delay(debounceMs)
                val currentJob = this.coroutineContext[Job]
                synchronized(lock) {
                    if (debounceJob === currentJob) {
                        debounceJob = null
                    }
                }
                enqueueForegroundDrain()
            }
        }
    }

    /** 详情离场 / App 退后台时立即冲刷防抖窗内的积压事件（失败/离线则转交 WorkManager）。 */
    fun flushNow() {
        synchronized(lock) {
            debounceJob?.cancel()
            debounceJob = null
        }
        enqueueForegroundDrain()
    }

    /** 回前台时仅在库内确有待传事件才拉起前台 drain，空队列零 SQLite/WorkManager 开销。 */
    fun flushPendingIfAny() {
        applicationScope.launch {
            val pending = runCatching { queue.pendingCount() }.getOrDefault(0)
            if (pending > 0) {
                enqueueForegroundDrain()
            }
        }
    }

    /** 冷启检查库内积压：仅当进程重启后仍存在未发送事件时，拉起一次性 WorkManager 兜底补传。 */
    fun recoverPendingBacklogOnStartup() {
        applicationScope.launch {
            val pending = runCatching { queue.pendingCount() }.getOrDefault(0)
            if (pending > 0) {
                Log.i(EventSyncWorkSpec.LOG_TAG, "冷启检测到积压事件 pending=$pending，拉起 WorkManager 补传")
                workEnqueuer.enqueueOneTimeSync()
            }
        }
    }

    /** 注册 15 分钟周期兜底（KEEP 幂等）。 */
    fun ensurePeriodicSync() {
        workEnqueuer.ensurePeriodicSync()
    }

    /** 启动一次性清理历史已退役 DeviceApplyWorker 的遗留孤儿任务。 */
    fun cancelRetiredWorks() {
        workEnqueuer.cancelRetiredOrphanWorks()
    }

    private fun enqueueForegroundDrain() {
        synchronized(lock) {
            if (drainInFlight) {
                drainRequestedAgain = true
                return
            }
            drainInFlight = true
        }
        applicationScope.launch {
            try {
                while (true) {
                    drainOnceAndFallbackOnFailure()
                    val runAgain = synchronized(lock) {
                        if (drainRequestedAgain) {
                            drainRequestedAgain = false
                            true
                        } else {
                            drainInFlight = false
                            false
                        }
                    }
                    if (!runAgain) break
                }
            } catch (ce: CancellationException) {
                synchronized(lock) {
                    drainRequestedAgain = false
                    drainInFlight = false
                }
                throw ce
            }
        }
    }

    private suspend fun drainOnceAndFallbackOnFailure() {
        if (queue.pendingCount() == 0) return
        try {
            val summary = queue.drain()
            if (summary.keptForRetry > 0) {
                Log.i(
                    EventSyncWorkSpec.LOG_TAG,
                    "前台补传部分保留重试 kept=${summary.keptForRetry}，转交 WorkManager 兜底",
                )
                workEnqueuer.enqueueOneTimeSync()
            }
        } catch (ce: CancellationException) {
            throw ce
        } catch (t: Throwable) {
            Log.w(EventSyncWorkSpec.LOG_TAG, "前台事件补传异常，降级转交 WorkManager 兜底: ${t.message}")
            workEnqueuer.enqueueOneTimeSync()
        }
    }

    companion object {
        /** 前台批量防抖窗口（毫秒）：3~5 秒档取 4 秒，兼顾实时性与高频翻页批合并。 */
        const val FOREGROUND_SYNC_DEBOUNCE_MS = 4_000L
    }
}
