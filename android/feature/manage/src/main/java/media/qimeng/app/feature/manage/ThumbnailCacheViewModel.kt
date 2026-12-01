package media.qimeng.app.feature.manage

import androidx.lifecycle.ViewModel
import androidx.lifecycle.viewModelScope
import dagger.hilt.android.lifecycle.HiltViewModel
import javax.inject.Inject
import kotlinx.coroutines.CoroutineDispatcher
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.flow.asStateFlow
import kotlinx.coroutines.flow.update
import kotlinx.coroutines.launch
import kotlinx.coroutines.withContext
import media.qimeng.app.core.data.di.IoDispatcher
import media.qimeng.app.core.data.prefetch.PrefetchRevisionStore
import media.qimeng.app.core.data.prefetch.PrefetchUiState
import media.qimeng.app.core.data.prefetch.ThumbnailPrefetchMonitor
import media.qimeng.app.core.data.repository.CoilCacheManager

/**
 * 缩略图缓存页 UI 状态（D-04 收口为单一磁盘缓存池 `image_cache_nas`）：
 * 显示已缓存文件数与实际占用字节；读失败/未就绪为 null，UI 显「—」降级不崩。
 */
data class ThumbnailCacheUiState(
    /** 缓存条目数 = 已缓存缩略图张数（null = 读失败/未就绪，UI 显「—」） */
    val fileCount: Int? = null,
    /** 当前实际占用字节（null = 读失败/未就绪，UI 显「—」） */
    val sizeBytes: Long? = null,
)

/**
 * 缩略图缓存页 ViewModel：读取与清空单一磁盘缓存池，并透出只读预取进度流。
 * 磁盘扫描/清空属 IO 性质，统一挂 IO 调度器执行；清空后同步失效预取修订号记录。
 */
@HiltViewModel
class ThumbnailCacheViewModel @Inject constructor(
    private val coilCacheManager: CoilCacheManager,
    prefetchMonitor: ThumbnailPrefetchMonitor,
    private val prefetchRevisionStore: PrefetchRevisionStore,
    @IoDispatcher private val ioDispatcher: CoroutineDispatcher,
) : ViewModel() {

    private val _uiState = MutableStateFlow(ThumbnailCacheUiState())
    val uiState: StateFlow<ThumbnailCacheUiState> = _uiState.asStateFlow()

    /** 预取轮状态（监视端口只读透出） */
    val prefetchState: StateFlow<PrefetchUiState> = prefetchMonitor.state

    init {
        refreshUsage()
        var resampleCursor = 0
        viewModelScope.launch {
            prefetchMonitor.state.collect { state ->
                when (state) {
                    is PrefetchUiState.Running -> {
                        resampleCursor++
                        val step = maxOf(1, state.total / USAGE_RESAMPLE_STEPS)
                        if (resampleCursor % step == 0) refreshUsage()
                    }
                    is PrefetchUiState.Done, is PrefetchUiState.Failed -> refreshUsage()
                    PrefetchUiState.Idle, PrefetchUiState.WaitingNetwork, PrefetchUiState.Skipped -> Unit
                }
            }
        }
    }

    /** 清空缩略图磁盘缓存（IO 线程执行，并失效预取修订号避免下轮误跳过） */
    fun clearCache() {
        viewModelScope.launch {
            withContext(ioDispatcher) { runCatching { coilCacheManager.clear() } }
            runCatching { prefetchRevisionStore.clear() }
            refreshUsage()
        }
    }

    /** 刷新文件数与实际占用 */
    private fun refreshUsage() {
        viewModelScope.launch {
            val (bytes, count) = withContext(ioDispatcher) {
                runCatching { coilCacheManager.sizeBytes() }.getOrNull() to
                    runCatching { coilCacheManager.fileCount() }.getOrNull()
            }
            _uiState.update { it.copy(sizeBytes = bytes, fileCount = count) }
        }
    }

    private companion object {
        /** 预取进行中的统计重采样步数：每轮最多重扫约 50 次，兼顾数字跟手感与 IO 成本 */
        const val USAGE_RESAMPLE_STEPS = 50
    }
}
