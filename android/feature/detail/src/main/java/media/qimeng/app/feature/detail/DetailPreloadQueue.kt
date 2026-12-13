package media.qimeng.app.feature.detail

/**
 * 详情邻位预取队列（P5-6 升级）：支持动态并发度（非计费 Wi-Fi 内网 2 路并发、计费/蜂窝保持 1 路保守）。
 * 保持清单扩充保留在途有效任务、离屏/暂停/URL 变更精确取消、迟到回调不可续生与重入安全。
 */
internal class DetailPreloadQueue(
    initialMaxConcurrency: Int = DEFAULT_CONCURRENCY,
    private val start: (target: DetailPreloadTarget, onFinished: () -> Unit) -> (() -> Unit),
) {
    private data class Key(
        val assetId: String,
        val url: String,
        val isVideo: Boolean,
        val mode: PreloadMode,
    )
    private fun key(target: DetailPreloadTarget) = Key(target.assetId, target.url, target.isVideo, target.mode)
    private class Running(val key: Key, var cancel: () -> Unit = {})

    private var targets = emptyList<DetailPreloadTarget>()
    private val finished = mutableSetOf<Key>()
    private val running = mutableListOf<Running>()
    private var enabled = false
    private var maxConcurrency = initialMaxConcurrency.coerceAtLeast(MIN_CONCURRENCY)
    private var advancing = false

    fun update(
        targets: List<DetailPreloadTarget>,
        enabled: Boolean,
        maxConcurrency: Int = this.maxConcurrency,
    ) {
        this.targets = targets.distinctBy { it.assetId }
        this.enabled = enabled
        this.maxConcurrency = maxConcurrency.coerceAtLeast(MIN_CONCURRENCY)
        val keys = this.targets.map(::key).toSet()
        finished.retainAll(keys)
        val toCancel = running.filter { !enabled || it.key !in keys }
        if (toCancel.isNotEmpty()) {
            running.removeAll(toCancel.toSet())
            toCancel.forEach { it.cancel() }
        }
        advance()
    }

    fun clear() = update(emptyList(), false)
    fun pause() = update(targets, false)

    private fun advance() {
        if (advancing) return
        advancing = true
        try {
            while (enabled && running.size < maxConcurrency) {
                val target = targets.firstOrNull { candidate ->
                    val k = key(candidate)
                    k !in finished && running.none { it.key == k }
                } ?: break
                val task = Running(key(target))
                running += task
                val cancelHandle = start(target) {
                    if (running.remove(task)) {
                        finished += task.key
                        advance()
                    }
                }
                // 内存命中可能同步完成；此时释放返回的句柄，不能取消后续任务。
                if (task in running) {
                    task.cancel = cancelHandle
                } else {
                    cancelHandle()
                }
            }
        } finally {
            advancing = false
        }
    }

    private companion object {
        const val MIN_CONCURRENCY = 1
        const val DEFAULT_CONCURRENCY = 1
    }
}
