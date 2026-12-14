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
import okio.ByteString
import okio.buffer
import okio.sink
import okio.source

/**
 * 客户端诊断日志持久化队列存储契约：
 * - 写入即同步落盘并按有界容量裁剪最旧条目，确保断网/崩溃/进程重启后日志不丢；
 * - 仅在服务端 204 成功受理或 400 格式拒收时移除已处置条目；
 * - 所有读写均须线程安全，且文件/反序列化异常绝不向业务或崩溃路径抛错。
 */
interface ClientLogStore {
    fun append(entry: PendingClientLog)
    fun snapshot(): List<PendingClientLog>
    fun removeProcessed(processed: List<PendingClientLog>)
    fun size(): Int
    fun clear()
}

/** 纯内存有界实现（兼容既有纯 JVM 单测与无 Context 构造）。 */
internal class InMemoryClientLogStore(
    private val maxEntries: Int = FileClientLogStore.MAX_ENTRIES,
) : ClientLogStore {

    private val lock = Any()
    private val entries = ArrayDeque<PendingClientLog>()

    override fun append(entry: PendingClientLog) {
        synchronized(lock) {
            entries.addLast(entry)
            while (entries.size > maxEntries) {
                entries.removeFirst()
            }
        }
    }

    override fun snapshot(): List<PendingClientLog> = synchronized(lock) {
        entries.toList()
    }

    override fun removeProcessed(processed: List<PendingClientLog>) {
        if (processed.isEmpty()) return
        synchronized(lock) {
            removeMatchingEntries(entries, processed)
        }
    }

    override fun size(): Int = synchronized(lock) { entries.size }

    override fun clear() {
        synchronized(lock) { entries.clear() }
    }
}

/**
 * 基于 `filesDir/diagnostics/client_logs.json` 的原子落盘有界环形队列：
 * - **零反射**：纯 Moshi `JsonReader`/`JsonWriter` + Okio 流式读写，彻底免疫 Release R8 混淆崩溃；
 * - **原子落盘**：先写 `.tmp` 并 `flush` + `fd.sync()` 后再 `renameTo` 覆盖正式文件；
 * - **双上限有界**：条目上限 [MAX_ENTRIES]（500 条）、单文件上限 [MAX_FILE_BYTES]（512 KiB），超限丢最旧；
 * - **损坏自愈**：JSON 语法损坏、结构非法或超限残片时自动重置为空队列并继续接收新日志。
 */
@Singleton
class FileClientLogStore private constructor(
    private val file: File,
    private val tmpFile: File,
    private val maxEntries: Int,
    private val maxFileBytes: Long,
) : ClientLogStore {

    @Inject
    constructor(@ApplicationContext context: Context) : this(
        file = File(File(context.filesDir, DIAGNOSTICS_DIR), FILE_NAME),
        tmpFile = File(File(context.filesDir, DIAGNOSTICS_DIR), TMP_FILE_NAME),
        maxEntries = MAX_ENTRIES,
        maxFileBytes = MAX_FILE_BYTES,
    )

    internal constructor(
        directory: File,
        maxEntries: Int = MAX_ENTRIES,
        maxFileBytes: Long = MAX_FILE_BYTES,
    ) : this(
        file = File(directory, FILE_NAME),
        tmpFile = File(directory, TMP_FILE_NAME),
        maxEntries = maxEntries,
        maxFileBytes = maxFileBytes,
    )

    private val lock = Any()
    private var loaded = false
    private val entries = ArrayDeque<PendingClientLog>()

    override fun append(entry: PendingClientLog) {
        synchronized(lock) {
            ensureLoadedLocked()
            entries.addLast(entry)
            persistWithinBoundsLocked()
        }
    }

    override fun snapshot(): List<PendingClientLog> = synchronized(lock) {
        ensureLoadedLocked()
        entries.toList()
    }

    override fun removeProcessed(processed: List<PendingClientLog>) {
        if (processed.isEmpty()) return
        synchronized(lock) {
            ensureLoadedLocked()
            if (removeMatchingEntries(entries, processed)) {
                persistWithinBoundsLocked()
            }
        }
    }

    override fun size(): Int = synchronized(lock) {
        ensureLoadedLocked()
        entries.size
    }

    override fun clear() {
        synchronized(lock) {
            loaded = true
            entries.clear()
            persistWithinBoundsLocked()
        }
    }

    private fun ensureLoadedLocked() {
        if (loaded) return
        loaded = true
        entries.clear()
        if (!file.exists()) return
        if (file.length() > maxFileBytes * CORRUPT_OVERSIZE_FACTOR) {
            Log.w(LOG_TAG, "Oversized client log store (${file.length()} bytes), resetting")
            resetCorruptFileLocked()
            return
        }
        try {
            file.source().buffer().use { source ->
                JsonReader.of(source).use { reader ->
                    if (reader.peek() != JsonReader.Token.BEGIN_ARRAY) {
                        throw IOException("Expected JSON array root")
                    }
                    reader.beginArray()
                    while (reader.hasNext()) {
                        readEntry(reader)?.let(entries::addLast)
                    }
                    reader.endArray()
                    if (reader.peek() != JsonReader.Token.END_DOCUMENT) {
                        throw IOException("Unexpected trailing JSON tokens")
                    }
                }
            }
            if (entries.size > maxEntries || file.length() > maxFileBytes) {
                persistWithinBoundsLocked()
            }
        } catch (e: Exception) {
            Log.w(LOG_TAG, "Corrupt client log store self-healed to empty: ${e.message}")
            entries.clear()
            resetCorruptFileLocked()
        }
    }

    private fun resetCorruptFileLocked() {
        runCatching { tmpFile.delete() }
        runCatching { file.delete() }
    }

    private fun persistWithinBoundsLocked() {
        while (entries.size > maxEntries) {
            entries.removeFirst()
        }
        val payload = encodeWithinByteLimitLocked()
        runCatching {
            val parent = tmpFile.parentFile
            if (parent != null && !parent.exists()) {
                parent.mkdirs()
            }
            FileOutputStream(tmpFile).use { fos ->
                val sink = fos.sink().buffer()
                sink.writeAll(payload)
                sink.flush()
                runCatching { fos.fd.sync() }
            }
            if (!tmpFile.renameTo(file)) {
                // Windows JVM 环境下 renameTo 不能直接覆盖既有目标文件；POSIX/Android 一次原子完成。
                if (file.exists()) {
                    file.delete()
                }
                if (!tmpFile.renameTo(file)) {
                    tmpFile.delete()
                    throw IOException("Failed to rename ${tmpFile.name} -> ${file.name}")
                }
            }
        }.onFailure { err ->
            Log.w(LOG_TAG, "Persist client logs failed: ${err.message}")
            runCatching { tmpFile.delete() }
        }
    }

    private fun encodeWithinByteLimitLocked(): Buffer {
        val fullBuffer = Buffer()
        writeArray(fullBuffer, entries)
        if (fullBuffer.size <= maxFileBytes) {
            return fullBuffer
        }

        // 超出 512 KiB 时按单条编码体积 O(N) 裁剪最旧条目，避免 O(N^2) 重序列化。
        val serializedItems = ArrayDeque<ByteString>(entries.size)
        for (item in entries) {
            val itemBuffer = Buffer()
            writeObject(itemBuffer, item)
            serializedItems.addLast(itemBuffer.readByteString())
        }
        var totalBytes = 2L +
            serializedItems.sumOf { it.size.toLong() } +
            (serializedItems.size - 1).coerceAtLeast(0)
        while (entries.isNotEmpty() && totalBytes > maxFileBytes) {
            entries.removeFirst()
            val dropped = serializedItems.removeFirst()
            totalBytes -= dropped.size.toLong()
            if (serializedItems.isNotEmpty()) {
                totalBytes -= 1L
            }
        }

        val bounded = Buffer()
        bounded.writeByte('['.code)
        serializedItems.forEachIndexed { idx, bytes ->
            if (idx > 0) bounded.writeByte(','.code)
            bounded.write(bytes)
        }
        bounded.writeByte(']'.code)
        return bounded
    }

    private fun writeArray(buffer: Buffer, items: Iterable<PendingClientLog>) {
        JsonWriter.of(buffer).use { writer ->
            writer.beginArray()
            for (item in items) {
                writeEntryObject(writer, item)
            }
            writer.endArray()
            writer.flush()
        }
    }

    private fun writeObject(buffer: Buffer, item: PendingClientLog) {
        JsonWriter.of(buffer).use { writer ->
            writeEntryObject(writer, item)
            writer.flush()
        }
    }

    private fun writeEntryObject(writer: JsonWriter, item: PendingClientLog) {
        writer.beginObject()
        writer.name(KEY_TS).value(item.ts)
        writer.name(KEY_LEVEL).value(item.level.wire)
        writer.name(KEY_MESSAGE).value(item.message)
        item.stack?.let { writer.name(KEY_STACK).value(it) }
        item.page?.let { writer.name(KEY_PAGE).value(it) }
        item.eventId?.let { writer.name(KEY_EVENT_ID).value(it) }
        item.category?.let { writer.name(KEY_CATEGORY).value(it) }
        item.appVersion?.let { writer.name(KEY_APP_VERSION).value(it) }
        item.revision?.let { writer.name(KEY_REVISION).value(it) }
        item.deviceModel?.let { writer.name(KEY_DEVICE_MODEL).value(it) }
        item.osApi?.let { writer.name(KEY_OS_API).value(it.toLong()) }
        item.networkType?.let { writer.name(KEY_NETWORK_TYPE).value(it) }
        item.playerState?.let { writer.name(KEY_PLAYER_STATE).value(it) }
        writer.endObject()
    }

    private fun readEntry(reader: JsonReader): PendingClientLog? {
        if (reader.peek() != JsonReader.Token.BEGIN_OBJECT) {
            reader.skipValue()
            return null
        }
        var ts: Long? = null
        var level: ClientLogLevel? = null
        var message: String? = null
        var stack: String? = null
        var page: String? = null
        var eventId: String? = null
        var category: String? = null
        var appVersion: String? = null
        var revision: String? = null
        var deviceModel: String? = null
        var osApi: Int? = null
        var networkType: String? = null
        var playerState: String? = null

        reader.beginObject()
        while (reader.hasNext()) {
            when (reader.nextName()) {
                KEY_TS -> ts = reader.nextLongOrNull()
                KEY_LEVEL -> {
                    val wire = reader.nextStringOrNull()
                    level = ClientLogLevel.entries.firstOrNull { it.wire == wire }
                }
                KEY_MESSAGE -> message = reader.nextStringOrNull()
                KEY_STACK -> stack = reader.nextStringOrNull()
                KEY_PAGE -> page = reader.nextStringOrNull()
                KEY_EVENT_ID -> eventId = reader.nextStringOrNull()
                KEY_CATEGORY -> category = reader.nextStringOrNull()
                KEY_APP_VERSION -> appVersion = reader.nextStringOrNull()
                KEY_REVISION -> revision = reader.nextStringOrNull()
                KEY_DEVICE_MODEL -> deviceModel = reader.nextStringOrNull()
                KEY_OS_API -> osApi = reader.nextIntOrNull()
                KEY_NETWORK_TYPE -> networkType = reader.nextStringOrNull()
                KEY_PLAYER_STATE -> playerState = reader.nextStringOrNull()
                else -> reader.skipValue()
            }
        }
        reader.endObject()

        val resolvedTs = ts ?: return null
        val resolvedLevel = level ?: return null
        val resolvedMessage = message ?: return null
        return PendingClientLog(
            ts = resolvedTs,
            level = resolvedLevel,
            message = resolvedMessage,
            stack = stack,
            page = page,
            eventId = eventId,
            category = category,
            appVersion = appVersion,
            revision = revision,
            deviceModel = deviceModel,
            osApi = osApi,
            networkType = networkType,
            playerState = playerState,
        )
    }

    private fun JsonReader.nextStringOrNull(): String? = when (peek()) {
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

    private fun JsonReader.nextLongOrNull(): Long? = when (peek()) {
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

    private fun JsonReader.nextIntOrNull(): Int? = when (peek()) {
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

    companion object {
        private const val LOG_TAG = "FileClientLogStore"
        private const val DIAGNOSTICS_DIR = "diagnostics"
        private const val FILE_NAME = "client_logs.json"
        private const val TMP_FILE_NAME = "client_logs.json.tmp"
        private const val CORRUPT_OVERSIZE_FACTOR = 4L

        const val MAX_ENTRIES = 500
        const val MAX_FILE_BYTES = 512L * 1024L

        private const val KEY_TS = "ts"
        private const val KEY_LEVEL = "level"
        private const val KEY_MESSAGE = "message"
        private const val KEY_STACK = "stack"
        private const val KEY_PAGE = "page"
        private const val KEY_EVENT_ID = "eventId"
        private const val KEY_CATEGORY = "category"
        private const val KEY_APP_VERSION = "appVersion"
        private const val KEY_REVISION = "revision"
        private const val KEY_DEVICE_MODEL = "deviceModel"
        private const val KEY_OS_API = "osApi"
        private const val KEY_NETWORK_TYPE = "networkType"
        private const val KEY_PLAYER_STATE = "playerState"
    }
}

private fun removeMatchingEntries(
    queue: ArrayDeque<PendingClientLog>,
    processed: List<PendingClientLog>,
): Boolean {
    val idsToRemove = processed.mapNotNullTo(HashSet()) { it.eventId }
    val idlessToRemove = processed.filter { it.eventId == null }.toMutableList()
    var modified = false
    val iterator = queue.iterator()
    while (iterator.hasNext()) {
        val current = iterator.next()
        val id = current.eventId
        if (id != null && id in idsToRemove) {
            iterator.remove()
            modified = true
        } else if (id == null && idlessToRemove.isNotEmpty()) {
            val idx = idlessToRemove.indexOf(current)
            if (idx >= 0) {
                idlessToRemove.removeAt(idx)
                iterator.remove()
                modified = true
            }
        }
    }
    return modified
}
