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
import media.qimeng.app.core.data.repository.DiskCachePrefsRepository
import media.qimeng.app.core.data.repository.OriginalCoilCacheManager
import media.qimeng.app.core.data.repository.OriginalDiskCachePrefsRepository
import media.qimeng.app.core.model.DiskCacheQuota
import media.qimeng.app.core.model.OriginalDiskCacheQuota

/**
 * 缓存管理页 UI 状态（P5-6 / D-04）：
 * 缩略图盘池（`image_cache_nas`）与独立原图临时盘池（`image_cache_original_nas`）各自统计、各自配置上限与清理。
 */
data class ThumbnailCacheUiState(
    /** 缩略图缓存条目数 = 已缓存缩略图张数（null = 读失败/未就绪，UI 显「—」） */
    val fileCount: Int? = null,
    /** 缩略图当前实际占用字节（null = 读失败/未就绪，UI 显「—」） */
    val sizeBytes: Long? = null,
    /** 缩略图盘缓存上限档位 */
    val diskQuota: DiskCacheQuota = DiskCacheQuota.DEFAULT,
    /** 缩略图上限相对本次启动值是否发生变更（提示重启生效） */
    val diskQuotaPendingRestart: Boolean = false,
    /** 原图临时盘缓存条目数（null = 读失败/未就绪，UI 显「—」） */
    val originalFileCount: Int? = null,
    /** 原图临时盘缓存实际占用字节（null = 读失败/未就绪，UI 显「—」） */
    val originalSizeBytes: Long? = null,
    /** 原图临时盘缓存上限档位（支持关闭/512MB~4GB，默认 512MB） */
    val originalQuota: OriginalDiskCacheQuota = OriginalDiskCacheQuota.DEFAULT,
    /** 原图上限相对本次启动值是否发生变更（提示重启生效） */
    val originalQuotaPendingRestart: Boolean = false,
)

/**
 * 缓存管理页 ViewModel：读写缩略图盘池与独立原图临时盘池的统计、上限档位与一键清空，并透出只读预取进度流。
 */
@HiltViewModel
class ThumbnailCacheViewModel @Inject constructor(
    private val coilCacheManager: CoilCacheManager,
    private val originalCoilCacheManager: OriginalCoilCacheManager,
    private val diskCachePrefs: DiskCachePrefsRepository,
    private val originalDiskCachePrefs: OriginalDiskCachePrefsRepository,
    prefetchMonitor: ThumbnailPrefetchMonitor,
    private val prefetchRevisionStore: PrefetchRevisionStore,
    @IoDispatcher private val ioDispatcher: CoroutineDispatcher,
) : ViewModel() {

    private val _uiState = MutableStateFlow(ThumbnailCacheUiState())
    val uiState: StateFlow<ThumbnailCacheUiState> = _uiState.asStateFlow()

    /** 预取轮状态（监视端口只读透出） */
    val prefetchState: StateFlow<PrefetchUiState> = prefetchMonitor.state

    private var startupDiskQuota: DiskCacheQuota? = null
    private var startupOriginalQuota: OriginalDiskCacheQuota? = null

    init {
        refreshUsage()
        viewModelScope.launch {
            diskCachePrefs.quota.collect { quota ->
                val baseline = startupDiskQuota ?: quota.also { startupDiskQuota = it }
                _uiState.update {
                    it.copy(
                        diskQuota = quota,
                        diskQuotaPendingRestart = quota != baseline,
                    )
                }
            }
        }
        viewModelScope.launch {
            originalDiskCachePrefs.quota.collect { quota ->
                val baseline = startupOriginalQuota ?: quota.also { startupOriginalQuota = it }
                _uiState.update {
                    it.copy(
                        originalQuota = quota,
                        originalQuotaPendingRestart = quota != baseline,
                    )
                }
            }
        }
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

    /** 切换缩略图磁盘缓存上限（DataStore 持久化，重启应用生效）。 */
    fun setDiskQuota(quota: DiskCacheQuota) {
        viewModelScope.launch {
            runCatching { diskCachePrefs.setQuota(quota) }
        }
    }

    /** 切换原图临时盘缓存上限（关闭档立即停写新条目，容量调整重启应用生效）。 */
    fun setOriginalQuota(quota: OriginalDiskCacheQuota) {
        viewModelScope.launch {
            runCatching { originalDiskCachePrefs.setQuota(quota) }
        }
    }

    /** 清空缩略图磁盘缓存（IO 线程执行，并失效预取修订号避免下轮误跳过）。 */
    fun clearCache() {
        viewModelScope.launch {
            withContext(ioDispatcher) { runCatching { coilCacheManager.clear() } }
            runCatching { prefetchRevisionStore.clear() }
            refreshUsage()
        }
    }

    /** 清空原图临时磁盘缓存（IO 线程执行；独立目录不影响缩略图与预取修订号）。 */
    fun clearOriginalCache() {
        viewModelScope.launch {
            withContext(ioDispatcher) { runCatching { originalCoilCacheManager.clear() } }
            refreshUsage()
        }
    }

    /** 刷新缩略图与原图两池文件数及实际占用。 */
    private fun refreshUsage() {
        viewModelScope.launch {
            val (thumbBytes, thumbCount, origBytes, origCount) = withContext(ioDispatcher) {
                Quadruple(
                    runCatching { coilCacheManager.sizeBytes() }.getOrNull(),
                    runCatching { coilCacheManager.fileCount() }.getOrNull(),
                    runCatching { originalCoilCacheManager.sizeBytes() }.getOrNull(),
                    runCatching { originalCoilCacheManager.fileCount() }.getOrNull(),
                )
            }
            _uiState.update {
                it.copy(
                    sizeBytes = thumbBytes,
                    fileCount = thumbCount,
                    originalSizeBytes = origBytes,
                    originalFileCount = origCount,
                )
            }
        }
    }

    private data class Quadruple<A, B, C, D>(
        val first: A,
        val second: B,
        val third: C,
        val fourth: D,
    )

    private companion object {
        /** 预取进行中的统计重采样步数：每轮最多重扫约 50 次，兼顾数字跟手感与 IO 成本 */
        const val USAGE_RESAMPLE_STEPS = 50
    }
}
