package media.qimeng.app.core.data.diagnostics

import android.content.Context
import android.util.Log
import com.squareup.moshi.JsonReader
import com.squareup.moshi.JsonWriter
import dagger.hilt.android.qualifiers.ApplicationContext
import java.io.File
import java.io.FileOutputStream
import java.io.IOException
import javax.inject.Inject
import javax.inject.Singleton
import okio.Buffer
import okio.buffer
import okio.sink
import okio.source

/**
 * 自动诊断包独立持久化队列契约（`BL-DIAG-1`）：
 * - 上限 [FileDiagnosticBundleStore.MAX_BUNDLES]（10 份待传 JSON）；
 * - 单包严格限制 [FileDiagnosticBundleStore.MAX_BUNDLE_BYTES]（192 KiB，低于服务端 256 KiB 上限）；
 * - 常规写入由 [DiagnosticBundleManager] 下沉至 `Dispatchers.IO` 执行，崩溃路径同步落盘。
 */
interface DiagnosticBundleStore {
    fun save(bundle: PendingDiagnosticBundle)
    fun listPending(): List<PendingDiagnosticBundle>
    fun delete(bundleId: String)
    fun count(): Int
    fun clear()
}

/** 纯内存实现（供纯 JVM 单测快速验证配额、冷却、退避与裁剪）。 */
internal class InMemoryDiagnosticBundleStore(
    private val maxBundles: Int = FileDiagnosticBundleStore.MAX_BUNDLES,
    private val maxBundleBytes: Long = FileDiagnosticBundleStore.MAX_BUNDLE_BYTES,
) : DiagnosticBundleStore {

    private val lock = Any()
    private val bundles = LinkedHashMap<String, PendingDiagnosticBundle>()

    override fun save(bundle: PendingDiagnosticBundle) {
        if (!FileDiagnosticBundleStore.isValidBundleId(bundle.bundleId)) return
        val bounded = encodeDiagnosticBundleWithinLimit(bundle, maxBundleBytes).first
        synchronized(lock) {
            bundles.remove(bounded.bundleId)
            bundles[bounded.bundleId] = bounded
            while (bundles.size > maxBundles) {
                val oldestKey = bundles.entries.first().key
                bundles.remove(oldestKey)
            }
        }
    }

    override fun listPending(): List<PendingDiagnosticBundle> = synchronized(lock) {
        bundles.values.toList()
    }

    override fun delete(bundleId: String) {
        synchronized(lock) {
            bundles.remove(bundleId)
        }
    }

    override fun count(): Int = synchronized(lock) { bundles.size }

    override fun clear() {
        synchronized(lock) { bundles.clear() }
    }
}

/**
 * 基于 `filesDir/diagnostics/bundles/` 的零反射原子落盘诊断包队列：
 * - 纯 Moshi `JsonReader`/`JsonWriter` + Okio 流式读写，彻底免疫 Release R8 混淆；
 * - 写 `.tmp` → `flush` + `fd.sync()` → `renameTo` 原子落盘（含 Windows JVM 覆盖兜底）；
 * - 严格校验证件 `bundleId` 防路径穿越，坏 JSON/超限残片自动删盘自愈。
 */
@Singleton
class FileDiagnosticBundleStore internal constructor(
    private val directory: File,
    private val maxBundles: Int = MAX_BUNDLES,
    private val maxBundleBytes: Long = MAX_BUNDLE_BYTES,
) : DiagnosticBundleStore {

    @Inject
    constructor(@ApplicationContext context: Context) : this(
        directory = File(File(context.filesDir, DIAGNOSTICS_DIR), BUNDLES_DIR),
        maxBundles = MAX_BUNDLES,
        maxBundleBytes = MAX_BUNDLE_BYTES,
    )

    private val lock = Any()

    override fun save(bundle: PendingDiagnosticBundle) {
        if (!isValidBundleId(bundle.bundleId)) {
            Log.w(LOG_TAG, "Rejected invalid bundleId")
            return
        }
        val (_, payload) = encodeDiagnosticBundleWithinLimit(bundle, maxBundleBytes)
        synchronized(lock) {
            runCatching {
                if (!directory.exists()) {
                    directory.mkdirs()
                }
                val targetFile = File(directory, "${bundle.bundleId}$JSON_SUFFIX")
                val tmpFile = File(directory, "${bundle.bundleId}$TMP_SUFFIX")
                FileOutputStream(tmpFile).use { fos ->
                    val sink = fos.sink().buffer()
                    sink.writeAll(payload)
                    sink.flush()
                    runCatching { fos.fd.sync() }
                }
                if (!tmpFile.renameTo(targetFile)) {
                    // Windows JVM 环境下 renameTo 不能覆盖既有目标文件；POSIX/Android 一次原子完成。
                    if (targetFile.exists()) {
                        targetFile.delete()
                    }
                    if (!tmpFile.renameTo(targetFile)) {
                        tmpFile.delete()
                        throw IOException("Failed to rename ${tmpFile.name} -> ${targetFile.name}")
                    }
                }
                pruneOldestFilesLocked()
            }.onFailure { err ->
                Log.w(LOG_TAG, "Persist diagnostic bundle failed: ${err.message}")
                runCatching { File(directory, "${bundle.bundleId}$TMP_SUFFIX").delete() }
            }
        }
    }

    override fun listPending(): List<PendingDiagnosticBundle> = synchronized(lock) {
        val files = listBundleFilesLocked()
        if (files.isEmpty()) return emptyList()
        val results = mutableListOf<PendingDiagnosticBundle>()
        for (file in files) {
            val parsed = readBundleFileOrDeleteLocked(file)
            if (parsed != null) {
                results += parsed
            }
        }
        results.sortedWith(compareBy<PendingDiagnosticBundle> { it.triggeredAtMs }.thenBy { it.bundleId })
    }

    override fun delete(bundleId: String) {
        if (!isValidBundleId(bundleId)) return
        synchronized(lock) {
            runCatching { File(directory, "$bundleId$JSON_SUFFIX").delete() }
            runCatching { File(directory, "$bundleId$TMP_SUFFIX").delete() }
        }
    }

    override fun count(): Int = synchronized(lock) {
        listBundleFilesLocked().size
    }

    override fun clear() {
        synchronized(lock) {
            val files = directory.listFiles() ?: return
            for (file in files) {
                if (file.isFile && (file.name.endsWith(JSON_SUFFIX) || file.name.endsWith(TMP_SUFFIX))) {
                    runCatching { file.delete() }
                }
            }
        }
    }

    private fun listBundleFilesLocked(): List<File> {
        val files = directory.listFiles() ?: return emptyList()
        return files
            .filter { it.isFile && it.name.endsWith(JSON_SUFFIX) }
            .sortedWith(compareBy<File> { it.lastModified() }.thenBy { it.name })
    }

    private fun pruneOldestFilesLocked() {
        val files = listBundleFilesLocked()
        val overflow = files.size - maxBundles
        if (overflow <= 0) return
        for (i in 0 until overflow) {
            runCatching { files[i].delete() }
        }
    }

    private fun readBundleFileOrDeleteLocked(file: File): PendingDiagnosticBundle? {
        if (file.length() > maxBundleBytes * CORRUPT_OVERSIZE_FACTOR) {
            Log.w(LOG_TAG, "Oversized diagnostic bundle deleted (${file.length()} bytes)")
            runCatching { file.delete() }
            return null
        }
        return try {
            file.source().buffer().use { source ->
                JsonReader.of(source).use { reader ->
                    val parsed = readBundleObject(reader)
                    if (reader.peek() != JsonReader.Token.END_DOCUMENT) {
                        throw IOException("Unexpected trailing JSON tokens")
                    }
                    parsed ?: throw IOException("Invalid bundle fields")
                }
            }
        } catch (e: Exception) {
            Log.w(LOG_TAG, "Corrupt diagnostic bundle self-healed (deleted): ${e.message}")
            runCatching { file.delete() }
            null
        }
    }

    companion object {
        private const val LOG_TAG = "DiagBundleStore"
        private const val DIAGNOSTICS_DIR = "diagnostics"
        private const val BUNDLES_DIR = "bundles"
        private const val JSON_SUFFIX = ".json"
        private const val TMP_SUFFIX = ".json.tmp"
        private const val CORRUPT_OVERSIZE_FACTOR = 4L

        /** 待传诊断包磁盘队列上限：最多保留 10 份。 */
        const val MAX_BUNDLES = 10

        /** 单包 JSON 字节上限：192 KiB（严格低于服务端 256 KiB 上限）。 */
        const val MAX_BUNDLE_BYTES = 192L * 1024L

        private val BUNDLE_ID_REGEX = Regex("^[A-Za-z0-9_-]{1,64}$")

        fun isValidBundleId(bundleId: String): Boolean = BUNDLE_ID_REGEX.matches(bundleId)
    }
}

private const val KEY_BUNDLE_ID = "bundleId"
private const val KEY_TRIGGER = "trigger"
private const val KEY_TRIGGERED_AT_MS = "triggeredAtMs"
private const val KEY_SUMMARY = "summary"
private const val KEY_APP_VERSION = "appVersion"
private const val KEY_REVISION = "revision"
private const val KEY_DEVICE_MODEL = "deviceModel"
private const val KEY_OS_API = "osApi"
private const val KEY_NETWORK_TYPE = "networkType"
private const val KEY_PAGE = "page"
private const val KEY_MEMORY_SUMMARY = "memorySummary"
private const val KEY_JAVA_USED_MB = "javaUsedMb"
private const val KEY_JAVA_MAX_MB = "javaMaxMb"
private const val KEY_NATIVE_ALLOCATED_MB = "nativeAllocatedMb"
private const val KEY_TRIM_LEVEL = "trimLevel"
private const val KEY_EVENTS = "events"
private const val KEY_TS_MS = "tsMs"
private const val KEY_KIND = "kind"
private const val KEY_NAME = "name"
private const val KEY_DURATION_MS = "durationMs"
private const val KEY_LEVEL = "level"
private const val KEY_DETAIL = "detail"

/**
 * 裁剪诊断包以确保 UTF-8 JSON 体积严格不超过 [maxBytes]（优先保留事发最近事件，逐级淘汰早期事件）。
 * 若仅剩 1 条事件仍超限，则按阶梯收紧 `detail`/`name`/`summary` 确保始终产出合法非空 JSON。
 */
internal fun encodeDiagnosticBundleWithinLimit(
    bundle: PendingDiagnosticBundle,
    maxBytes: Long,
): Pair<PendingDiagnosticBundle, Buffer> {
    val cappedEvents = if (bundle.events.size > DiagnosticTimelineBuffer.MAX_EVENTS) {
        bundle.events.takeLast(DiagnosticTimelineBuffer.MAX_EVENTS)
    } else {
        bundle.events
    }
    var candidate = bundle.copy(events = cappedEvents)
    var buffer = encodeBundleJson(candidate)
    if (buffer.size <= maxBytes) {
        return candidate to buffer
    }

    if (cappedEvents.size > 1) {
        // 二分查找可容纳的最大尾部事件后缀（保留距离事发时刻最近的事件）
        var low = 1
        var high = cappedEvents.size - 1
        var bestKeep = 1
        var bestBundle: PendingDiagnosticBundle? = null
        var bestBuffer: Buffer? = null
        while (low <= high) {
            val mid = (low + high) ushr 1
            val trial = bundle.copy(events = cappedEvents.takeLast(mid))
            val trialBuf = encodeBundleJson(trial)
            if (trialBuf.size <= maxBytes) {
                bestKeep = mid
                bestBundle = trial
                bestBuffer = trialBuf
                low = mid + 1
            } else {
                high = mid - 1
            }
        }
        if (bestBundle != null && bestBuffer != null && bestKeep >= 1) {
            return bestBundle to bestBuffer
        }
    }

    // 兜底：单条最新事件仍超限时收紧详情与摘要字段长度
    val lastEvent = cappedEvents.last()
    val trimSteps = listOf(512, 128, 32, 0)
    for (detailLimit in trimSteps) {
        val shrunkEvent = lastEvent.copy(
            detail = if (detailLimit == 0) null else lastEvent.detail?.take(detailLimit),
            name = lastEvent.name.take(if (detailLimit == 0) 32 else DiagnosticTimelineBuffer.NAME_MAX_CHARS),
        )
        val shrunkSummary = candidate.summary.take(
            if (detailLimit == 0) 64 else DiagnosticBundleManager.SUMMARY_MAX_CHARS,
        ).ifEmpty { candidate.trigger.wire }
        candidate = bundle.copy(summary = shrunkSummary, events = listOf(shrunkEvent))
        buffer = encodeBundleJson(candidate)
        if (buffer.size <= maxBytes) {
            return candidate to buffer
        }
    }
    return candidate to buffer
}

private fun encodeBundleJson(bundle: PendingDiagnosticBundle): Buffer {
    val buffer = Buffer()
    JsonWriter.of(buffer).use { writer ->
        writer.beginObject()
        writer.name(KEY_BUNDLE_ID).value(bundle.bundleId)
        writer.name(KEY_TRIGGER).value(bundle.trigger.wire)
        writer.name(KEY_TRIGGERED_AT_MS).value(bundle.triggeredAtMs)
        writer.name(KEY_SUMMARY).value(bundle.summary)
        bundle.appVersion?.let { writer.name(KEY_APP_VERSION).value(it) }
        bundle.revision?.let { writer.name(KEY_REVISION).value(it) }
        bundle.deviceModel?.let { writer.name(KEY_DEVICE_MODEL).value(it) }
        bundle.osApi?.let { writer.name(KEY_OS_API).value(it.toLong()) }
        bundle.networkType?.let { writer.name(KEY_NETWORK_TYPE).value(it) }
        bundle.page?.let { writer.name(KEY_PAGE).value(it) }
        bundle.memorySummary?.let { mem ->
            writer.name(KEY_MEMORY_SUMMARY)
            writer.beginObject()
            mem.javaUsedMb?.let { writer.name(KEY_JAVA_USED_MB).value(it.toLong()) }
            mem.javaMaxMb?.let { writer.name(KEY_JAVA_MAX_MB).value(it.toLong()) }
            mem.nativeAllocatedMb?.let { writer.name(KEY_NATIVE_ALLOCATED_MB).value(it.toLong()) }
            mem.trimLevel?.let { writer.name(KEY_TRIM_LEVEL).value(it.toLong()) }
            writer.endObject()
        }
        writer.name(KEY_EVENTS)
        writer.beginArray()
        for (ev in bundle.events) {
            writer.beginObject()
            writer.name(KEY_TS_MS).value(ev.tsMs)
            writer.name(KEY_KIND).value(ev.kind)
            writer.name(KEY_NAME).value(ev.name)
            ev.durationMs?.let { writer.name(KEY_DURATION_MS).value(it) }
            ev.level?.let { writer.name(KEY_LEVEL).value(it) }
            ev.detail?.let { writer.name(KEY_DETAIL).value(it) }
            ev.page?.let { writer.name(KEY_PAGE).value(it) }
            writer.endObject()
        }
        writer.endArray()
        writer.endObject()
        writer.flush()
    }
    return buffer
}

private fun readBundleObject(reader: JsonReader): PendingDiagnosticBundle? {
    if (reader.peek() != JsonReader.Token.BEGIN_OBJECT) return null
    var bundleId: String? = null
    var trigger: DiagnosticTrigger? = null
    var triggeredAtMs: Long? = null
    var summary: String? = null
    var appVersion: String? = null
    var revision: String? = null
    var deviceModel: String? = null
    var osApi: Int? = null
    var networkType: String? = null
    var page: String? = null
    var memorySummary: DiagnosticMemorySnapshot? = null
    val events = mutableListOf<TimelineEvent>()

    reader.beginObject()
    while (reader.hasNext()) {
        when (reader.nextName()) {
            KEY_BUNDLE_ID -> bundleId = reader.readStringOrNull()
            KEY_TRIGGER -> {
                val wire = reader.readStringOrNull()
                trigger = DiagnosticTrigger.entries.firstOrNull { it.wire == wire }
            }
            KEY_TRIGGERED_AT_MS -> triggeredAtMs = reader.readLongOrNull()
            KEY_SUMMARY -> summary = reader.readStringOrNull()
            KEY_APP_VERSION -> appVersion = reader.readStringOrNull()
            KEY_REVISION -> revision = reader.readStringOrNull()
            KEY_DEVICE_MODEL -> deviceModel = reader.readStringOrNull()
            KEY_OS_API -> osApi = reader.readIntOrNull()
            KEY_NETWORK_TYPE -> networkType = reader.readStringOrNull()
            KEY_PAGE -> page = reader.readStringOrNull()
            KEY_MEMORY_SUMMARY -> memorySummary = reader.readMemorySummaryOrNull()
            KEY_EVENTS -> reader.readEventsInto(events)
            else -> reader.skipValue()
        }
    }
    reader.endObject()

    val validId = bundleId?.takeIf { FileDiagnosticBundleStore.isValidBundleId(it) } ?: return null
    val validTrigger = trigger ?: return null
    val validTriggeredAtMs = triggeredAtMs ?: return null
    val validSummary = summary?.takeIf { it.isNotEmpty() } ?: return null
    if (events.isEmpty()) return null
    return PendingDiagnosticBundle(
        bundleId = validId,
        trigger = validTrigger,
        triggeredAtMs = validTriggeredAtMs,
        summary = validSummary,
        appVersion = appVersion,
        revision = revision,
        deviceModel = deviceModel,
        osApi = osApi,
        networkType = networkType,
        page = page,
        memorySummary = memorySummary,
        events = events,
    )
}

private fun JsonReader.readMemorySummaryOrNull(): DiagnosticMemorySnapshot? {
    if (peek() != JsonReader.Token.BEGIN_OBJECT) {
        skipValue()
        return null
    }
    var javaUsedMb: Int? = null
    var javaMaxMb: Int? = null
    var nativeAllocatedMb: Int? = null
    var trimLevel: Int? = null
    beginObject()
    while (hasNext()) {
        when (nextName()) {
            KEY_JAVA_USED_MB -> javaUsedMb = readIntOrNull()
            KEY_JAVA_MAX_MB -> javaMaxMb = readIntOrNull()
            KEY_NATIVE_ALLOCATED_MB -> nativeAllocatedMb = readIntOrNull()
            KEY_TRIM_LEVEL -> trimLevel = readIntOrNull()
            else -> skipValue()
        }
    }
    endObject()
    return DiagnosticMemorySnapshot(javaUsedMb, javaMaxMb, nativeAllocatedMb, trimLevel)
}

private fun JsonReader.readEventsInto(target: MutableList<TimelineEvent>) {
    if (peek() != JsonReader.Token.BEGIN_ARRAY) {
        skipValue()
        return
    }
    beginArray()
    while (hasNext()) {
        if (peek() != JsonReader.Token.BEGIN_OBJECT) {
            skipValue()
            continue
        }
        var tsMs: Long? = null
        var kind: String? = null
        var name: String? = null
        var durationMs: Long? = null
        var level: String? = null
        var detail: String? = null
        var page: String? = null
        beginObject()
        while (hasNext()) {
            when (nextName()) {
                KEY_TS_MS -> tsMs = readLongOrNull()
                KEY_KIND -> kind = readStringOrNull()
                KEY_NAME -> name = readStringOrNull()
                KEY_DURATION_MS -> durationMs = readLongOrNull()
                KEY_LEVEL -> level = readStringOrNull()
                KEY_DETAIL -> detail = readStringOrNull()
                KEY_PAGE -> page = readStringOrNull()
                else -> skipValue()
            }
        }
        endObject()
        if (tsMs != null && !kind.isNullOrEmpty() && !name.isNullOrEmpty()) {
            target += TimelineEvent(tsMs, kind, name, durationMs, level, detail, page)
        }
    }
    endArray()
}

private fun JsonReader.readStringOrNull(): String? = when (peek()) {
    JsonReader.Token.STRING -> nextString()
    JsonReader.Token.NULL -> {
        nextNull<Any?>()
        null
    }
    else -> {
        skipValue()
        null
    }
}

private fun JsonReader.readLongOrNull(): Long? = when (peek()) {
    JsonReader.Token.NUMBER -> nextLong()
    JsonReader.Token.NULL -> {
        nextNull<Any?>()
        null
    }
    else -> {
        skipValue()
        null
    }
}

private fun JsonReader.readIntOrNull(): Int? = when (peek()) {
    JsonReader.Token.NUMBER -> nextInt()
    JsonReader.Token.NULL -> {
        nextNull<Any?>()
        null
    }
    else -> {
        skipValue()
        null
    }
}
