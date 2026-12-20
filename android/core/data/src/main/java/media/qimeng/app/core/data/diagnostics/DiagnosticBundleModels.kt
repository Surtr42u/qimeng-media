package media.qimeng.app.core.data.diagnostics

import android.os.Debug
import javax.inject.Inject
import javax.inject.Singleton

/** 自动诊断包触发原因（wire 值与 OpenAPI `DiagnosticBundleTrigger` 一一对应）。 */
enum class DiagnosticTrigger(val wire: String) {
    JANK("jank"),
    WATCHDOG("watchdog"),
    SLOW_IMAGE("slow_image"),
    PLAYER_STALL("player_stall"),
    PLAYER_ERROR("player_error"),
    NETWORK_ERROR("network_error"),
    CRASH("crash"),
    MANUAL("manual"),
}

/** 诊断包采集时刻的内存与系统修剪摘要（对齐 OpenAPI `DiagnosticBundleMemorySummary`）。 */
data class DiagnosticMemorySnapshot(
    val javaUsedMb: Int? = null,
    val javaMaxMb: Int? = null,
    val nativeAllocatedMb: Int? = null,
    val trimLevel: Int? = null,
)

/** 待持久化/待上传的诊断包领域模型（脱离生成 SDK，方便零反射磁盘队列与纯 JVM 单测）。 */
data class PendingDiagnosticBundle(
    val bundleId: String,
    val trigger: DiagnosticTrigger,
    val triggeredAtMs: Long,
    val summary: String,
    val appVersion: String? = null,
    val revision: String? = null,
    val deviceModel: String? = null,
    val osApi: Int? = null,
    val networkType: String? = null,
    val page: String? = null,
    val memorySummary: DiagnosticMemorySnapshot? = null,
    val events: List<TimelineEvent>,
)

/** 诊断内存水位提供端口（接口化保证 JVM 单测不依赖 Android `Debug` stub）。 */
interface DiagnosticMemoryInfoProvider {
    fun recordTrimLevel(level: Int)
    fun snapshot(): DiagnosticMemorySnapshot

    companion object {
        val EMPTY: DiagnosticMemoryInfoProvider = object : DiagnosticMemoryInfoProvider {
            override fun recordTrimLevel(level: Int) = Unit
            override fun snapshot(): DiagnosticMemorySnapshot = DiagnosticMemorySnapshot()
        }
    }
}

/** Android 运行时内存摘要实现：读取 Java 堆、Native 已分配堆与最近一次 `onTrimMemory` 水位。 */
@Singleton
class AndroidDiagnosticMemoryInfoProvider @Inject constructor() : DiagnosticMemoryInfoProvider {

    @Volatile
    private var lastTrimLevel: Int? = null

    override fun recordTrimLevel(level: Int) {
        lastTrimLevel = level
    }

    override fun snapshot(): DiagnosticMemorySnapshot {
        val runtime = Runtime.getRuntime()
        val usedBytes = (runtime.totalMemory() - runtime.freeMemory()).coerceAtLeast(0L)
        val maxBytes = runtime.maxMemory().coerceAtLeast(0L)
        val nativeBytes = runCatching { Debug.getNativeHeapAllocatedSize() }.getOrNull()
        return DiagnosticMemorySnapshot(
            javaUsedMb = bytesToMiB(usedBytes),
            javaMaxMb = bytesToMiB(maxBytes),
            nativeAllocatedMb = nativeBytes?.let(::bytesToMiB),
            trimLevel = lastTrimLevel,
        )
    }

    private companion object {
        const val BYTES_PER_MIB = 1024L * 1024L

        fun bytesToMiB(bytes: Long): Int =
            (bytes.coerceAtLeast(0L) / BYTES_PER_MIB).coerceAtMost(Int.MAX_VALUE.toLong()).toInt()
    }
}
