package media.qimeng.app.core.data.diagnostics

import javax.inject.Inject
import javax.inject.Singleton

/**
 * 诊断包滚动时间线中的单条事件（纯 Kotlin 模型，脱敏后落盘与上传，对齐 OpenAPI `DiagnosticBundleEvent`）。
 */
data class TimelineEvent(
    val tsMs: Long,
    val kind: String,
    val name: String,
    val durationMs: Long? = null,
    val level: String? = null,
    val detail: String? = null,
    val page: String? = null,
)

/**
 * 线程安全有界滚动事件时间线缓冲区（`BL-DIAG-1`）：
 * - 上限 [MAX_EVENTS]（200 条），超限丢弃最旧事件；
 * - 所有字符串字段入队时统一经 [ClientLogRedactor.redact] 脱敏并按 OpenAPI 长度上限截断，
 *   确保 Token、Cookie、Authorization、查询串凭据、本机路径与设备序列号零进入时间线；
 * - 同时维护最近一次导航路由模式（[latestPage]），供触发诊断包自动关联页面位置。
 */
@Singleton
class DiagnosticTimelineBuffer internal constructor(
    private val clockMs: () -> Long,
    private val maxEvents: Int,
) {
    @Inject
    constructor() : this(
        clockMs = System::currentTimeMillis,
        maxEvents = MAX_EVENTS,
    )

    private val lock = Any()
    private val events = ArrayDeque<TimelineEvent>(maxEvents.coerceAtLeast(1))

    @Volatile
    private var currentPage: String? = null

    fun recordRoute(routePattern: String) {
        val cleanRoute = ClientLogRedactor.redact(routePattern.trim())
            .take(PAGE_MAX_CHARS)
            .ifEmpty { return }
        currentPage = cleanRoute
        record(
            kind = KIND_ROUTE,
            name = "route_changed",
            level = LEVEL_INFO,
            detail = cleanRoute,
            page = cleanRoute,
        )
    }

    fun record(
        kind: String,
        name: String,
        durationMs: Long? = null,
        level: String? = LEVEL_INFO,
        detail: String? = null,
        page: String? = null,
        tsMs: Long = clockMs(),
    ) {
        val sanitized = sanitizeTimelineEvent(
            TimelineEvent(
                tsMs = tsMs,
                kind = kind,
                name = name,
                durationMs = durationMs,
                level = level,
                detail = detail,
                page = page ?: currentPage,
            ),
        )
        synchronized(lock) {
            events.addLast(sanitized)
            while (events.size > maxEvents) {
                events.removeFirst()
            }
        }
    }

    fun snapshot(): List<TimelineEvent> = synchronized(lock) {
        events.toList()
    }

    fun latestPage(): String? = currentPage

    fun size(): Int = synchronized(lock) { events.size }

    fun clear() {
        synchronized(lock) {
            events.clear()
            currentPage = null
        }
    }

    companion object {
        const val MAX_EVENTS = 200
        const val KIND_MAX_CHARS = 32
        const val NAME_MAX_CHARS = 128
        const val LEVEL_MAX_CHARS = 16
        const val DETAIL_MAX_CHARS = 2_000
        const val PAGE_MAX_CHARS = 256

        const val KIND_ROUTE = "route"
        const val KIND_FRAME = "frame"
        const val KIND_IMAGE = "image"
        const val KIND_PLAYER = "player"
        const val KIND_NETWORK = "network"
        const val KIND_MEMORY = "memory"
        const val KIND_ERROR = "error"

        const val LEVEL_INFO = "info"
        const val LEVEL_WARN = "warn"
        const val LEVEL_ERROR = "error"

        internal fun sanitizeTimelineEvent(raw: TimelineEvent): TimelineEvent {
            val cleanKind = ClientLogRedactor.redact(raw.kind.trim())
                .take(KIND_MAX_CHARS)
                .ifEmpty { KIND_ERROR }
            val cleanName = ClientLogRedactor.redact(raw.name.trim())
                .take(NAME_MAX_CHARS)
                .ifEmpty { "event" }
            val cleanLevel = raw.level?.trim()
                ?.takeIf { it.isNotEmpty() }
                ?.let { ClientLogRedactor.redact(it).take(LEVEL_MAX_CHARS) }
            val cleanDetail = raw.detail?.trim()
                ?.takeIf { it.isNotEmpty() }
                ?.let { ClientLogRedactor.redact(it).take(DETAIL_MAX_CHARS) }
            val cleanPage = raw.page?.trim()
                ?.takeIf { it.isNotEmpty() }
                ?.let { ClientLogRedactor.redact(it).take(PAGE_MAX_CHARS) }
            return TimelineEvent(
                tsMs = raw.tsMs,
                kind = cleanKind,
                name = cleanName,
                durationMs = raw.durationMs?.coerceAtLeast(0L),
                level = cleanLevel,
                detail = cleanDetail,
                page = cleanPage,
            )
        }
    }
}
