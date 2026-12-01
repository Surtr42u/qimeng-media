package media.qimeng.app.feature.manage

import androidx.lifecycle.ViewModel
import androidx.lifecycle.viewModelScope
import dagger.hilt.android.lifecycle.HiltViewModel
import javax.inject.Inject
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.flow.asStateFlow
import kotlinx.coroutines.flow.update
import kotlinx.coroutines.launch
import media.qimeng.app.core.data.events.ViewEventQueue

/** 离线浏览记录手动同步 UI 状态（数据管理页「同步浏览数据」卡片数据源）。 */
data class ViewEventSyncUiState(
    /** 待上传事件条数（进页读一次；同步后随结果刷新；null = 读取失败） */
    val pendingEvents: Int? = null,
    /** 上传进行中（立即同步按钮禁用防重） */
    val eventSyncing: Boolean = false,
    /** 同步结果的一次性提示（点按消除） */
    val eventSyncNote: String? = null,
)

/**
 * 离线浏览记录手动同步 ViewModel：
 * 从已退役的 BackupViewModel 拆分独立，专注承接 [ViewEventQueue] 的待传计数查询与手动补传，
 * 与自动补传通道共享队列内部 Mutex 串行执行，不丢离线事件。
 */
@HiltViewModel
class ViewEventSyncViewModel @Inject constructor(
    private val viewEventQueue: ViewEventQueue,
) : ViewModel() {

    private val _uiState = MutableStateFlow(ViewEventSyncUiState())
    val uiState: StateFlow<ViewEventSyncUiState> = _uiState.asStateFlow()

    init {
        refreshPendingCount()
    }

    /** 刷新待上传条数（进页自动调用，亦可于页面恢复时调用） */
    fun refreshPendingCount() {
        viewModelScope.launch {
            _uiState.update { it.copy(pendingEvents = runCatching { viewEventQueue.pendingCount() }.getOrNull()) }
        }
    }

    /** 手动触发一轮离线浏览事件补传（与自动补传共享同一 Mutex，按服务端 outcome 如实反馈）。 */
    fun syncEventsNow() {
        if (_uiState.value.eventSyncing) return
        _uiState.update { it.copy(eventSyncing = true, eventSyncNote = null) }
        viewModelScope.launch {
            val summary = runCatching { viewEventQueue.drain() }.getOrNull()
            val pending = runCatching { viewEventQueue.pendingCount() }.getOrNull()
            _uiState.update {
                it.copy(
                    eventSyncing = false,
                    pendingEvents = pending,
                    eventSyncNote = when {
                        summary == null -> EVENT_SYNC_FAILED_MESSAGE
                        summary.keptForRetry > 0 -> "网络不通，${summary.keptForRetry} 条稍后自动重试"
                        summary.dropped > 0 -> "同步完成；${summary.dropped} 条发送失败已保留"
                        summary.merged > 0 && summary.unmatched > 0 ->
                            "同步完成：${summary.merged} 条已按文件名并入本服务器统计；" +
                                "${summary.unmatched} 条未匹配到本服务器文件（未计入统计）"
                        summary.merged > 0 -> "同步完成：${summary.merged} 条已按文件名并入本服务器统计"
                        summary.unmatched > 0 -> "同步完成：${summary.unmatched} 条未匹配到本服务器文件（未计入统计）"
                        else -> "同步完成"
                    },
                )
            }
        }
    }

    /** 同步结果提示点按消除 */
    fun dismissEventSyncNote() {
        _uiState.update { it.copy(eventSyncNote = null) }
    }

    private companion object {
        const val EVENT_SYNC_FAILED_MESSAGE = "同步失败，请重试"
    }
}
