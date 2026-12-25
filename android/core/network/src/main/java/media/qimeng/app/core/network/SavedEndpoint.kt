package media.qimeng.app.core.network

import com.squareup.moshi.JsonReader
import com.squareup.moshi.JsonWriter
import okio.Buffer

/** 已保存同实例连接端点的分类（T-08 第 2 层）。 */
enum class EndpointKind(
    val apiValue: String,
    val label: String,
) {
    LAN(apiValue = "lan", label = "局域网"),
    TAILSCALE(apiValue = "tailscale", label = "Tailscale"),
    TUNNEL(apiValue = "tunnel", label = "穿透域名"),
    CUSTOM(apiValue = "custom", label = "自定义");

    fun isLanLike(): Boolean = this == LAN

    companion object {
        fun fromApiValue(raw: String?): EndpointKind =
            entries.firstOrNull { it.apiValue == raw } ?: CUSTOM

        fun inferFromUrl(rawUrl: String): EndpointKind {
            val normalized = ServerAddress.normalize(rawUrl) ?: return CUSTOM
            return when {
                ServerAddress.isTailscaleAddress(normalized) -> TAILSCALE
                ServerAddress.isPrivateLanAddress(normalized) -> LAN
                normalized.startsWith(ServerAddress.SCHEME_HTTPS) -> TUNNEL
                else -> CUSTOM
            }
        }
    }
}

/**
 * 同实例已保存端点条目（持久化于 DataStore `saved_endpoints` JSON）。
 * 严禁存放 token/密码，仅保存规范化 base URL 与展示元信息。
 */
data class SavedEndpoint(
    val url: String,
    val kind: EndpointKind = EndpointKind.inferFromUrl(url),
    val label: String = defaultLabelFor(kind),
    val lastVerifiedAtMs: Long = 0L,
) {
    companion object {
        const val MAX_SAVED_ENDPOINTS = 16

        fun defaultLabelFor(kind: EndpointKind): String = kind.label
    }
}

/** 使用 Moshi 流式 JsonReader/JsonWriter 编解码 `saved_endpoints`（零反射、无新依赖、JVM 直测）。 */
object SavedEndpointCodec {
    private const val FIELD_URL = "url"
    private const val FIELD_KIND = "kind"
    private const val FIELD_LABEL = "label"
    private const val FIELD_LAST_VERIFIED_AT_MS = "lastVerifiedAtMs"

    fun encode(endpoints: List<SavedEndpoint>): String {
        val buffer = Buffer()
        val writer = JsonWriter.of(buffer)
        writer.beginArray()
        endpoints.forEach { ep ->
            writer.beginObject()
            writer.name(FIELD_URL).value(ep.url)
            writer.name(FIELD_KIND).value(ep.kind.apiValue)
            writer.name(FIELD_LABEL).value(ep.label)
            writer.name(FIELD_LAST_VERIFIED_AT_MS).value(ep.lastVerifiedAtMs)
            writer.endObject()
        }
        writer.endArray()
        writer.flush()
        return buffer.readUtf8()
    }

    fun decode(rawJson: String?): List<SavedEndpoint> {
        if (rawJson.isNullOrBlank()) return emptyList()
        return try {
            val buffer = Buffer().writeUtf8(rawJson)
            val reader = JsonReader.of(buffer)
            val parsed = mutableListOf<SavedEndpoint>()
            reader.beginArray()
            while (reader.hasNext()) {
                var url: String? = null
                var kindRaw: String? = null
                var label: String? = null
                var verifiedAt = 0L
                reader.beginObject()
                while (reader.hasNext()) {
                    when (reader.nextName()) {
                        FIELD_URL -> if (reader.peek() == JsonReader.Token.STRING) {
                            url = reader.nextString()
                        } else {
                            reader.skipValue()
                        }
                        FIELD_KIND -> if (reader.peek() == JsonReader.Token.STRING) {
                            kindRaw = reader.nextString()
                        } else {
                            reader.skipValue()
                        }
                        FIELD_LABEL -> if (reader.peek() == JsonReader.Token.STRING) {
                            label = reader.nextString()
                        } else {
                            reader.skipValue()
                        }
                        FIELD_LAST_VERIFIED_AT_MS -> if (reader.peek() == JsonReader.Token.NUMBER) {
                            verifiedAt = reader.nextLong()
                        } else {
                            reader.skipValue()
                        }
                        else -> reader.skipValue()
                    }
                }
                reader.endObject()
                val normalized = url?.let(ServerAddress::normalize) ?: continue
                val kind = kindRaw?.let(EndpointKind::fromApiValue) ?: EndpointKind.inferFromUrl(normalized)
                val finalLabel = label?.trim()?.takeIf { it.isNotEmpty() } ?: SavedEndpoint.defaultLabelFor(kind)
                if (parsed.none { it.url == normalized }) {
                    parsed += SavedEndpoint(
                        url = normalized,
                        kind = kind,
                        label = finalLabel,
                        lastVerifiedAtMs = verifiedAt.coerceAtLeast(0L),
                    )
                }
            }
            reader.endArray()
            parsed.take(SavedEndpoint.MAX_SAVED_ENDPOINTS)
        } catch (_: Exception) {
            emptyList()
        }
    }
}
