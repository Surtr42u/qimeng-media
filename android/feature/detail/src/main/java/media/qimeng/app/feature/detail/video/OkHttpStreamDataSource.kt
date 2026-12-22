package media.qimeng.app.feature.detail.video

import android.net.Uri
import androidx.media3.common.C
import androidx.media3.common.PlaybackException
import androidx.media3.common.util.UnstableApi
import androidx.media3.datasource.BaseDataSource
import androidx.media3.datasource.DataSourceException
import androidx.media3.datasource.DataSpec
import androidx.media3.datasource.HttpDataSource
import java.io.EOFException
import java.io.IOException
import java.io.InputStream
import kotlin.math.max
import kotlin.math.min
import media.qimeng.app.core.data.prefetch.SchedulingSignals
import okhttp3.Call
import okhttp3.Request
import okhttp3.RequestBody
import okhttp3.RequestBody.Companion.toRequestBody
import okhttp3.Response

/** 未指定长度哨兵值（与 Media3 `C.LENGTH_UNSET` 同值 `-1L`，避免纯逻辑与单测直接触碰 `@UnstableApi` 常量）。 */
internal const val STREAM_LENGTH_UNSET = -1L

/** `Content-Range: bytes start-end/total` 解析结果（纯 JVM 结构，单测直接校验）。 */
internal data class ParsedContentRange(
    val start: Long,
    val end: Long,
    val totalLength: Long,
)

/** 纯 HTTP 状态异常：由 [OkHttpStreamEngine] 抛出，交 [OkHttpStreamDataSource] 映射为 Media3 异常。 */
internal class OkHttpHttpStatusException(
    val responseCode: Int,
    val responseMessage: String,
    val responseHeaders: Map<String, List<String>>,
    val responseBody: ByteArray,
) : IOException("HTTP $responseCode $responseMessage")

/** 纯越界异常：服务端 200/206 返回体不足以跳过请求起点时由 [OkHttpStreamDataSource] 映射。 */
internal class OkHttpPositionOutOfRangeException : IOException("Requested read position is out of range")

/** `OkHttpStreamDataSource.open()` 与 `read()` 共用的异常映射分型（纯 JVM 可测）。 */
internal enum class StreamIoExceptionKind {
    HTTP_STATUS,
    POSITION_OUT_OF_RANGE,
    GENERIC_IO,
}

internal fun classifyStreamIoException(error: IOException): StreamIoExceptionKind = when (error) {
    is OkHttpHttpStatusException -> StreamIoExceptionKind.HTTP_STATUS
    is OkHttpPositionOutOfRangeException -> StreamIoExceptionKind.POSITION_OUT_OF_RANGE
    else -> StreamIoExceptionKind.GENERIC_IO
}

/**
 * 构造符合 RFC 9110 的 HTTP `Range` 请求头：
 * - `position == 0 && length == C.LENGTH_UNSET`：返回 `null`（全量读取无需 Range）；
 * - `length == C.LENGTH_UNSET`：`bytes=pos-`；
 * - 指定长度：`bytes=pos-end`（`end = pos + length - 1`）。
 */
internal fun buildHttpRangeHeader(position: Long, length: Long): String? {
    if (position == 0L && length == STREAM_LENGTH_UNSET) return null
    val builder = StringBuilder("bytes=").append(position).append('-')
    if (length != STREAM_LENGTH_UNSET) {
        builder.append(position + length - 1L)
    }
    return builder.toString()
}

/** 解析 `Content-Range: bytes start-end/total`（或未知总长星号格式）；非法返回 null。 */
internal fun parseContentRange(headerValue: String?): ParsedContentRange? {
    val raw = headerValue?.trim() ?: return null
    val match = CONTENT_RANGE_SPAN_REGEX.matchEntire(raw) ?: return null
    val start = match.groupValues[1].toLongOrNull() ?: return null
    val end = match.groupValues[2].toLongOrNull() ?: return null
    if (start < 0L || end < start) return null
    val totalRaw = match.groupValues[3]
    val total = if (totalRaw == "*") STREAM_LENGTH_UNSET else totalRaw.toLongOrNull() ?: return null
    return ParsedContentRange(start = start, end = end, totalLength = total)
}

/** 从 `Content-Range`（含 416 的未满足星号总长格式）提取资源总字节数；未知返回 [STREAM_LENGTH_UNSET]。 */
internal fun parseDocumentSizeFromContentRange(headerValue: String?): Long {
    val raw = headerValue?.trim() ?: return STREAM_LENGTH_UNSET
    CONTENT_RANGE_UNSATISFIABLE_REGEX.matchEntire(raw)?.let { match ->
        return match.groupValues[1].toLongOrNull() ?: STREAM_LENGTH_UNSET
    }
    return parseContentRange(raw)?.totalLength ?: STREAM_LENGTH_UNSET
}

/** 根据响应 `Content-Length` 与 `Content-Range` 推算本次 HTTP 响应实体长度。 */
internal fun resolveHttpResponseContentLength(
    contentLengthHeader: String?,
    contentRangeHeader: String?,
): Long {
    val headerLength = contentLengthHeader?.trim()?.toLongOrNull()?.takeIf { it >= 0L }
        ?: STREAM_LENGTH_UNSET
    val range = parseContentRange(contentRangeHeader)
    val rangeLength = range?.let { it.end - it.start + 1L }
    return when {
        headerLength >= 0L && rangeLength != null -> max(headerLength, rangeLength)
        headerLength >= 0L -> headerLength
        rangeLength != null -> rangeLength
        else -> STREAM_LENGTH_UNSET
    }
}

private val CONTENT_RANGE_SPAN_REGEX = Regex("""^bytes\s+(\d+)-(\d+)/(\d+|\*)$""", RegexOption.IGNORE_CASE)
private val CONTENT_RANGE_UNSATISFIABLE_REGEX = Regex("""^bytes\s+\*/(\d+)$""", RegexOption.IGNORE_CASE)

/**
 * 纯 Kotlin OkHttp 流传输引擎（无 `android.*` 依赖，JVM 单测直连 loopback socket 覆盖）：
 * - 负责 Range 请求头装配、200/206 `Content-Range` / `Content-Length` 解析、416 / 非 2xx 映射；
 * - 负责按窗口（累计 ≥ [reportWindowBytes] 或 `close()` 时 ≥ [minCloseReportBytes]）向
 *   [SchedulingSignals.recordTransfer] 汇报真实内网吞吐以驱动自适应带宽分档；
 * - 负责提前关闭时取消在途 `Call` 并关闭 `ResponseBody`，复用空闲连接而不泄漏套接字。
 */
internal class OkHttpStreamEngine(
    private val callFactory: Call.Factory,
    private val schedulingSignals: SchedulingSignals? = null,
    private val userAgent: String? = null,
    private val reportWindowBytes: Long = DEFAULT_REPORT_WINDOW_BYTES,
    private val minCloseReportBytes: Long = DEFAULT_MIN_CLOSE_REPORT_BYTES,
    private val nanoClock: () -> Long = System::nanoTime,
    private val headCacheLookup: ((String) -> CachedVideoHead?)? = null,
) {
    private data class PendingContinuation(
        val url: String,
        val requestHeaders: Map<String, String>,
        val allowGzip: Boolean,
        val initialPosition: Long,
        val initialLength: Long,
    )

    var responseCode: Int = -1
        private set

    var responseHeaders: Map<String, List<String>> = emptyMap()
        private set

    var resolvedUrl: String? = null
        private set

    private var activeCall: Call? = null
    private var activeResponse: Response? = null
    private var inputStream: InputStream? = null
    private var bytesToRead: Long = STREAM_LENGTH_UNSET
    private var bytesReadInOpen: Long = 0L
    private var eofReached: Boolean = false
    private var cachedHead: CachedVideoHead? = null
    private var cachedHeadOffset: Int = 0
    private var continuationRequest: PendingContinuation? = null

    private var windowBytes: Long = 0L
    // 仅累加每次阻塞 stream.read 的实际读耗时（ns），隔离 Media3 缓冲触顶停读与用户暂停间隔。
    private var windowReadNs: Long = 0L
    private var totalSessionBytes: Long = 0L

    fun open(
        url: String,
        httpMethod: String = METHOD_GET,
        httpBody: ByteArray? = null,
        requestHeaders: Map<String, String> = emptyMap(),
        position: Long = 0L,
        length: Long = STREAM_LENGTH_UNSET,
        allowGzip: Boolean = false,
    ): Long {
        if (position < 0L) throw OkHttpPositionOutOfRangeException()
        cachedHead = null
        cachedHeadOffset = 0
        continuationRequest = null

        // 命中纯内存视频头部预热缓存且起点落在前 2 MiB 内：0ms 零网络往返吐出首段，
        // 读穿前缀末尾时在 read() 内无缝发起 HTTP Range 续接后续流。
        if (httpMethod == METHOD_GET && httpBody == null && headCacheLookup != null) {
            val hit = headCacheLookup.invoke(url)
            if (hit != null && position < hit.bytes.size.toLong()) {
                val availableFromTotal = if (hit.totalLength >= 0L) {
                    (hit.totalLength - position).coerceAtLeast(0L)
                } else {
                    STREAM_LENGTH_UNSET
                }
                bytesToRead = when {
                    length != STREAM_LENGTH_UNSET && availableFromTotal != STREAM_LENGTH_UNSET ->
                        min(length, availableFromTotal)
                    availableFromTotal != STREAM_LENGTH_UNSET -> availableFromTotal
                    else -> length
                }
                bytesReadInOpen = 0L
                eofReached = bytesToRead == 0L
                windowBytes = 0L
                windowReadNs = 0L
                totalSessionBytes = 0L
                resolvedUrl = url
                responseHeaders = emptyMap()
                responseCode = if (position == 0L && (hit.totalLength < 0L || bytesToRead == hit.totalLength)) {
                    HTTP_OK
                } else {
                    HTTP_PARTIAL_CONTENT
                }
                if (!eofReached) {
                    cachedHead = hit
                    cachedHeadOffset = position.toInt()
                    continuationRequest = PendingContinuation(
                        url = url,
                        requestHeaders = if (requestHeaders.isEmpty()) emptyMap() else LinkedHashMap(requestHeaders),
                        allowGzip = allowGzip,
                        initialPosition = position,
                        initialLength = length,
                    )
                }
                return bytesToRead
            }
        }

        val request = buildRequest(
            url = url,
            httpMethod = httpMethod,
            httpBody = httpBody,
            requestHeaders = requestHeaders,
            position = position,
            length = length,
            allowGzip = allowGzip,
        )
        val call = callFactory.newCall(request)
        activeCall = call
        val response = try {
            call.execute()
        } catch (ioe: IOException) {
            closeQuietly(cancelCall = true)
            throw ioe
        }
        activeResponse = response
        responseCode = response.code
        responseHeaders = response.headers.toMultimap()
        resolvedUrl = response.request.url.toString()

        if (!response.isSuccessful) {
            if (responseCode == HTTP_RANGE_NOT_SATISFIABLE) {
                val docSize = parseDocumentSizeFromContentRange(response.header(HEADER_CONTENT_RANGE))
                if (docSize >= 0L && position == docSize && length == STREAM_LENGTH_UNSET) {
                    eofReached = true
                    bytesToRead = 0L
                    closeResponseStreamOnly()
                    return 0L
                }
            }
            val errorBody = readBoundedErrorBody(response)
            val message = response.message
            val headers = responseHeaders
            val code = responseCode
            closeQuietly(cancelCall = true)
            throw OkHttpHttpStatusException(
                responseCode = code,
                responseMessage = message,
                responseHeaders = headers,
                responseBody = errorBody,
            )
        }

        val stream = response.body.byteStream()
        inputStream = stream

        val contentLengthHeader = response.header(HEADER_CONTENT_LENGTH)
        val contentRangeHeader = response.header(HEADER_CONTENT_RANGE)
        val parsedRange = if (responseCode == HTTP_PARTIAL_CONTENT) parseContentRange(contentRangeHeader) else null

        val bytesToSkip = when {
            responseCode == HTTP_OK && position > 0L -> position
            responseCode == HTTP_PARTIAL_CONTENT && parsedRange != null && position > parsedRange.start ->
                position - parsedRange.start
            else -> 0L
        }
        if (bytesToSkip > 0L) {
            skipFully(stream, bytesToSkip)
        }

        val responseSpan = resolveHttpResponseContentLength(contentLengthHeader, contentRangeHeader)
        val availableAfterSkip = when {
            responseSpan == STREAM_LENGTH_UNSET -> STREAM_LENGTH_UNSET
            responseCode == HTTP_OK && position > 0L -> (responseSpan - position).coerceAtLeast(0L)
            responseCode == HTTP_PARTIAL_CONTENT && bytesToSkip > 0L -> (responseSpan - bytesToSkip).coerceAtLeast(0L)
            else -> responseSpan
        }
        bytesToRead = when {
            length != STREAM_LENGTH_UNSET && availableAfterSkip != STREAM_LENGTH_UNSET ->
                min(length, availableAfterSkip)
            availableAfterSkip != STREAM_LENGTH_UNSET -> availableAfterSkip
            else -> length
        }
        bytesReadInOpen = 0L
        eofReached = bytesToRead == 0L
        windowBytes = 0L
        windowReadNs = 0L
        totalSessionBytes = 0L
        return bytesToRead
    }

    fun read(buffer: ByteArray, offset: Int, length: Int): Int {
        if (length == 0) return 0
        if (bytesToRead == 0L) {
            eofReached = true
            flushWindow(forceForClose = true)
            return -1
        }
        val maxRead = if (bytesToRead != STREAM_LENGTH_UNSET) {
            min(length.toLong(), bytesToRead - bytesReadInOpen).toInt()
        } else {
            length
        }
        if (maxRead <= 0) {
            eofReached = true
            cachedHead = null
            continuationRequest = null
            flushWindow(forceForClose = true)
            return -1
        }
        val head = cachedHead
        if (head != null) {
            val headRemaining = head.bytes.size - cachedHeadOffset
            if (headRemaining > 0) {
                val toCopy = min(maxRead, headRemaining)
                System.arraycopy(head.bytes, cachedHeadOffset, buffer, offset, toCopy)
                cachedHeadOffset += toCopy
                bytesReadInOpen += toCopy.toLong()
                if (bytesToRead != STREAM_LENGTH_UNSET && bytesReadInOpen >= bytesToRead) {
                    eofReached = true
                    cachedHead = null
                    continuationRequest = null
                }
                return toCopy
            }
            // 内存前缀已读完但尚未到达本次 open() 目标末尾：无缝发起 HTTP Range 续接后续流。
            cachedHead = null
            val cont = continuationRequest
            continuationRequest = null
            if (cont == null) {
                eofReached = true
                return -1
            }
            val nextPosition = cont.initialPosition + bytesReadInOpen
            val remainingLength = if (cont.initialLength != STREAM_LENGTH_UNSET) {
                (cont.initialLength - bytesReadInOpen).coerceAtLeast(0L)
            } else {
                STREAM_LENGTH_UNSET
            }
            if (remainingLength == 0L) {
                eofReached = true
                return -1
            }
            if (!openHttpContinuation(cont = cont, position = nextPosition, length = remainingLength)) {
                eofReached = true
                return -1
            }
        }
        val stream = inputStream ?: return -1
        val streamMaxRead = if (bytesToRead != STREAM_LENGTH_UNSET) {
            min(length.toLong(), bytesToRead - bytesReadInOpen).toInt()
        } else {
            length
        }
        if (streamMaxRead <= 0) {
            eofReached = true
            flushWindow(forceForClose = true)
            return -1
        }
        val beforeNs = nanoClock()
        val read = stream.read(buffer, offset, streamMaxRead)
        val afterNs = nanoClock()
        if (read == -1) {
            if (bytesToRead != STREAM_LENGTH_UNSET && bytesReadInOpen < bytesToRead) {
                throw EOFException("Unexpected EOF while reading HTTP stream ($bytesReadInOpen / $bytesToRead)")
            }
            eofReached = true
            flushWindow(forceForClose = true)
            return -1
        }
        windowReadNs += (afterNs - beforeNs).coerceAtLeast(0L)
        bytesReadInOpen += read.toLong()
        if (bytesToRead != STREAM_LENGTH_UNSET && bytesReadInOpen >= bytesToRead) {
            eofReached = true
        }
        recordReadBytes(read.toLong())
        return read
    }

    private fun openHttpContinuation(
        cont: PendingContinuation,
        position: Long,
        length: Long,
    ): Boolean {
        val request = buildRequest(
            url = cont.url,
            httpMethod = METHOD_GET,
            httpBody = null,
            requestHeaders = cont.requestHeaders,
            position = position,
            length = length,
            allowGzip = cont.allowGzip,
        )
        val call = callFactory.newCall(request)
        activeCall = call
        val response = try {
            call.execute()
        } catch (ioe: IOException) {
            closeQuietly(cancelCall = true)
            throw ioe
        }
        activeResponse = response
        responseCode = response.code
        responseHeaders = response.headers.toMultimap()
        resolvedUrl = response.request.url.toString()

        if (!response.isSuccessful) {
            if (responseCode == HTTP_RANGE_NOT_SATISFIABLE) {
                val docSize = parseDocumentSizeFromContentRange(response.header(HEADER_CONTENT_RANGE))
                if (docSize >= 0L && position == docSize && length == STREAM_LENGTH_UNSET) {
                    closeResponseStreamOnly()
                    return false
                }
            }
            val errorBody = readBoundedErrorBody(response)
            val message = response.message
            val headers = responseHeaders
            val code = responseCode
            closeQuietly(cancelCall = true)
            throw OkHttpHttpStatusException(
                responseCode = code,
                responseMessage = message,
                responseHeaders = headers,
                responseBody = errorBody,
            )
        }

        val stream = response.body.byteStream()
        inputStream = stream

        val contentLengthHeader = response.header(HEADER_CONTENT_LENGTH)
        val contentRangeHeader = response.header(HEADER_CONTENT_RANGE)
        val parsedRange = if (responseCode == HTTP_PARTIAL_CONTENT) parseContentRange(contentRangeHeader) else null

        val bytesToSkip = when {
            responseCode == HTTP_OK && position > 0L -> position
            responseCode == HTTP_PARTIAL_CONTENT && parsedRange != null && position > parsedRange.start ->
                position - parsedRange.start
            else -> 0L
        }
        if (bytesToSkip > 0L) {
            skipFully(stream, bytesToSkip)
        }

        val responseSpan = resolveHttpResponseContentLength(contentLengthHeader, contentRangeHeader)
        val availableAfterSkip = when {
            responseSpan == STREAM_LENGTH_UNSET -> STREAM_LENGTH_UNSET
            responseCode == HTTP_OK && position > 0L -> (responseSpan - position).coerceAtLeast(0L)
            responseCode == HTTP_PARTIAL_CONTENT && bytesToSkip > 0L -> (responseSpan - bytesToSkip).coerceAtLeast(0L)
            else -> responseSpan
        }
        if (availableAfterSkip != STREAM_LENGTH_UNSET) {
            val clampedTotal = bytesReadInOpen + availableAfterSkip
            bytesToRead = if (bytesToRead == STREAM_LENGTH_UNSET) {
                clampedTotal
            } else {
                min(bytesToRead, clampedTotal)
            }
        }
        return true
    }

    fun close() {
        flushWindow(forceForClose = true)
        closeQuietly(cancelCall = !eofReached)
        responseCode = -1
        responseHeaders = emptyMap()
        resolvedUrl = null
        bytesToRead = STREAM_LENGTH_UNSET
        bytesReadInOpen = 0L
        eofReached = false
        cachedHead = null
        cachedHeadOffset = 0
        continuationRequest = null
    }

    private fun buildRequest(
        url: String,
        httpMethod: String,
        httpBody: ByteArray?,
        requestHeaders: Map<String, String>,
        position: Long,
        length: Long,
        allowGzip: Boolean,
    ): Request {
        val builder = Request.Builder().url(url)
        for ((key, value) in requestHeaders) {
            builder.header(key, value)
        }
        if (userAgent != null && requestHeaders.keys.none { it.equals(HEADER_USER_AGENT, ignoreCase = true) }) {
            builder.header(HEADER_USER_AGENT, userAgent)
        }
        buildHttpRangeHeader(position, length)?.let { rangeValue ->
            builder.header(HEADER_RANGE, rangeValue)
        }
        if (!allowGzip && requestHeaders.keys.none { it.equals(HEADER_ACCEPT_ENCODING, ignoreCase = true) }) {
            // 媒体 Range 读取禁透明 gzip，避免 OkHttp 剥离 Content-Length 破坏拖动计算。
            builder.header(HEADER_ACCEPT_ENCODING, ENCODING_IDENTITY)
        }
        val body: RequestBody? = when {
            httpBody != null -> httpBody.toRequestBody(null)
            httpMethod == METHOD_POST -> EMPTY_POST_BODY
            else -> null
        }
        builder.method(httpMethod, body)
        return builder.build()
    }

    private fun recordReadBytes(bytes: Long) {
        if (bytes <= 0L) return
        windowBytes += bytes
        totalSessionBytes += bytes
        if (windowBytes >= reportWindowBytes) {
            flushWindow(forceForClose = false)
        }
    }

    private fun flushWindow(forceForClose: Boolean) {
        val pending = windowBytes
        val readNs = windowReadNs
        if (pending <= 0L) {
            windowReadNs = 0L
            return
        }
        if (forceForClose && pending < minCloseReportBytes && totalSessionBytes < reportWindowBytes) {
            windowBytes = 0L
            windowReadNs = 0L
            return
        }
        val elapsedMs = (readNs / NS_PER_MS).coerceAtLeast(1L)
        schedulingSignals?.recordTransfer(bytes = pending, durationMs = elapsedMs)
        windowBytes = 0L
        windowReadNs = 0L
    }

    private fun skipFully(stream: InputStream, bytesToSkip: Long) {
        var remaining = bytesToSkip
        val skipScratch = ByteArray(SKIP_BUFFER_BYTES)
        while (remaining > 0L) {
            val step = min(remaining, skipScratch.size.toLong()).toInt()
            val read = stream.read(skipScratch, 0, step)
            if (read == -1) {
                throw OkHttpPositionOutOfRangeException()
            }
            remaining -= read.toLong()
        }
    }

    private fun readBoundedErrorBody(response: Response): ByteArray = runCatching {
        val source = response.body.source()
        source.request(MAX_ERROR_BODY_BYTES.toLong())
        val buffer = source.buffer
        val count = min(buffer.size, MAX_ERROR_BODY_BYTES.toLong()).toInt()
        buffer.readByteArray(count.toLong())
    }.getOrDefault(ByteArray(0))

    private fun closeResponseStreamOnly() {
        runCatching { inputStream?.close() }
        runCatching { activeResponse?.close() }
        inputStream = null
        activeResponse = null
        activeCall = null
    }

    private fun closeQuietly(cancelCall: Boolean) {
        if (cancelCall) {
            runCatching { activeCall?.cancel() }
        }
        runCatching { inputStream?.close() }
        runCatching { activeResponse?.close() }
        inputStream = null
        activeResponse = null
        activeCall = null
    }

    companion object {
        const val DEFAULT_REPORT_WINDOW_BYTES = 64L * 1024L
        const val DEFAULT_MIN_CLOSE_REPORT_BYTES = 4L * 1024L
        private const val NS_PER_MS = 1_000_000L
        private const val SKIP_BUFFER_BYTES = 4096
        private const val MAX_ERROR_BODY_BYTES = 8 * 1024
        private const val HTTP_OK = 200
        private const val HTTP_PARTIAL_CONTENT = 206
        private const val HTTP_RANGE_NOT_SATISFIABLE = 416
        private const val HEADER_RANGE = "Range"
        private const val HEADER_USER_AGENT = "User-Agent"
        private const val HEADER_ACCEPT_ENCODING = "Accept-Encoding"
        private const val HEADER_CONTENT_LENGTH = "Content-Length"
        private const val HEADER_CONTENT_RANGE = "Content-Range"
        private const val ENCODING_IDENTITY = "identity"
        private const val METHOD_GET = "GET"
        private const val METHOD_POST = "POST"
        private val EMPTY_POST_BODY = ByteArray(0).toRequestBody(null)
    }
}

/**
 * 基于共享 `@VideoStreamClient OkHttpClient` 的 Media3 [HttpDataSource]（P6.5-4c / 根因 #5）：
 * 替换 Media3 默认无复用 `HttpURLConnection`，复用持久连接池并实时向 [SchedulingSignals] 汇报实测吞吐。
 */
@UnstableApi
internal class OkHttpStreamDataSource private constructor(
    callFactory: Call.Factory,
    schedulingSignals: SchedulingSignals?,
    userAgent: String?,
    headCacheLookup: ((String) -> CachedVideoHead?)?,
    private val defaultRequestProperties: HttpDataSource.RequestProperties?,
) : BaseDataSource(/* isNetwork = */ true), HttpDataSource {

    /** Media3 标准 Factory（支持设置全局默认请求头与视频头部纯内存缓存查找）。 */
    class Factory(
        private val callFactory: Call.Factory,
        private val schedulingSignals: SchedulingSignals? = null,
        private val userAgent: String? = null,
        private val headCacheLookup: ((String) -> CachedVideoHead?)? = null,
    ) : HttpDataSource.BaseFactory() {
        override fun createDataSourceInternal(
            defaultRequestProperties: HttpDataSource.RequestProperties,
        ): HttpDataSource = OkHttpStreamDataSource(
            callFactory = callFactory,
            schedulingSignals = schedulingSignals,
            userAgent = userAgent,
            headCacheLookup = headCacheLookup,
            defaultRequestProperties = defaultRequestProperties,
        )
    }

    private val requestProperties = HttpDataSource.RequestProperties()
    private val engine = OkHttpStreamEngine(
        callFactory = callFactory,
        schedulingSignals = schedulingSignals,
        userAgent = userAgent,
        headCacheLookup = headCacheLookup,
    )

    private var currentDataSpec: DataSpec? = null
    private var opened = false

    override fun getUri(): Uri? {
        val spec = currentDataSpec ?: return null
        val finalUrl = engine.resolvedUrl
        return if (finalUrl != null && finalUrl != spec.uri.toString()) {
            Uri.parse(finalUrl)
        } else {
            spec.uri
        }
    }

    override fun getResponseCode(): Int = engine.responseCode

    override fun getResponseHeaders(): Map<String, List<String>> = engine.responseHeaders

    override fun setRequestProperty(name: String, value: String) {
        requestProperties.set(name, value)
    }

    override fun clearRequestProperty(name: String) {
        requestProperties.remove(name)
    }

    override fun clearAllRequestProperties() {
        requestProperties.clear()
    }

    override fun open(dataSpec: DataSpec): Long {
        currentDataSpec = dataSpec
        transferInitializing(dataSpec)

        val mergedHeaders = LinkedHashMap<String, String>()
        defaultRequestProperties?.getSnapshot()?.let(mergedHeaders::putAll)
        mergedHeaders.putAll(requestProperties.getSnapshot())
        mergedHeaders.putAll(dataSpec.httpRequestHeaders)

        val method = when (dataSpec.httpMethod) {
            DataSpec.HTTP_METHOD_POST -> "POST"
            DataSpec.HTTP_METHOD_HEAD -> "HEAD"
            else -> "GET"
        }

        val length = try {
            engine.open(
                url = dataSpec.uri.toString(),
                httpMethod = method,
                httpBody = dataSpec.httpBody,
                requestHeaders = mergedHeaders,
                position = dataSpec.position,
                length = dataSpec.length,
                allowGzip = (dataSpec.flags and DataSpec.FLAG_ALLOW_GZIP) != 0,
            )
        } catch (ioe: IOException) {
            throw mapStreamIoException(ioe, dataSpec, HttpDataSource.HttpDataSourceException.TYPE_OPEN)
        }

        opened = true
        transferStarted(dataSpec)
        return length
    }

    override fun read(buffer: ByteArray, offset: Int, length: Int): Int {
        if (length == 0) return 0
        val spec = currentDataSpec ?: return C.RESULT_END_OF_INPUT
        val read = try {
            engine.read(buffer, offset, length)
        } catch (ioe: IOException) {
            throw mapStreamIoException(ioe, spec, HttpDataSource.HttpDataSourceException.TYPE_READ)
        }
        if (read == -1) return C.RESULT_END_OF_INPUT
        bytesTransferred(read)
        return read
    }

    private fun mapStreamIoException(
        error: IOException,
        dataSpec: DataSpec,
        type: @HttpDataSource.HttpDataSourceException.Type Int,
    ): IOException = when (classifyStreamIoException(error)) {
        StreamIoExceptionKind.HTTP_STATUS -> {
            val statusError = error as OkHttpHttpStatusException
            HttpDataSource.InvalidResponseCodeException(
                statusError.responseCode,
                statusError.responseMessage,
                null,
                statusError.responseHeaders,
                dataSpec,
                statusError.responseBody,
            )
        }

        StreamIoExceptionKind.POSITION_OUT_OF_RANGE ->
            DataSourceException(PlaybackException.ERROR_CODE_IO_READ_POSITION_OUT_OF_RANGE)

        StreamIoExceptionKind.GENERIC_IO ->
            HttpDataSource.HttpDataSourceException.createForIOException(error, dataSpec, type)
    }

    override fun close() {
        try {
            engine.close()
        } finally {
            currentDataSpec = null
            if (opened) {
                opened = false
                transferEnded()
            }
        }
    }
}
