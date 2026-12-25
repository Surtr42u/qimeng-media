package media.qimeng.app.core.data.repository

import com.squareup.moshi.JsonReader
import media.qimeng.sdk.infrastructure.ClientError
import media.qimeng.sdk.infrastructure.ClientException
import okio.Buffer

/**
 * 标签写操作 409 错误体流式解析（零反射，兼容 R8 与纯 JVM 单测）。
 * 对应 `api/openapi.yaml` `Error { code, message, details: { childCount, affectedAssetCount } }`。
 */
internal object TagErrorParser {
    private const val HTTP_CONFLICT = 409
    private const val CODE_TAG_HAS_CHILDREN = "TAG_HAS_CHILDREN"
    private const val CODE_TAG_EXISTS = "TAG_EXISTS"

    fun parseHasChildren(tagId: String, error: ClientException): TagHasChildrenException? {
        if (error.statusCode != HTTP_CONFLICT) return null
        val body = (error.response as? ClientError<*>)?.body as? String ?: return null
        val parsed = parseErrorBody(body) ?: return null
        if (parsed.code != CODE_TAG_HAS_CHILDREN) return null
        return TagHasChildrenException(
            tagId = tagId,
            childCount = parsed.childCount,
            affectedAssetCount = parsed.affectedAssetCount,
        )
    }

    fun isTagExistsConflict(error: ClientException): Boolean {
        if (error.statusCode != HTTP_CONFLICT) return false
        val body = (error.response as? ClientError<*>)?.body as? String ?: return true
        val parsed = parseErrorBody(body) ?: return true
        return parsed.code == null || parsed.code == CODE_TAG_EXISTS
    }

    private data class ParsedError(
        val code: String?,
        val childCount: Int,
        val affectedAssetCount: Int,
    )

    private fun parseErrorBody(body: String): ParsedError? = try {
        var code: String? = null
        var childCount = 0
        var affectedAssetCount = 0
        val reader = JsonReader.of(Buffer().writeUtf8(body))
        reader.beginObject()
        while (reader.hasNext()) {
            when (reader.nextName()) {
                "code" -> if (reader.peek() == JsonReader.Token.STRING) {
                    code = reader.nextString()
                } else {
                    reader.skipValue()
                }
                "details" -> if (reader.peek() == JsonReader.Token.BEGIN_OBJECT) {
                    reader.beginObject()
                    while (reader.hasNext()) {
                        when (reader.nextName()) {
                            "childCount" -> if (reader.peek() == JsonReader.Token.NUMBER) {
                                childCount = reader.nextInt()
                            } else {
                                reader.skipValue()
                            }
                            "affectedAssetCount" -> if (reader.peek() == JsonReader.Token.NUMBER) {
                                affectedAssetCount = reader.nextInt()
                            } else {
                                reader.skipValue()
                            }
                            else -> reader.skipValue()
                        }
                    }
                    reader.endObject()
                } else {
                    reader.skipValue()
                }
                else -> reader.skipValue()
            }
        }
        reader.endObject()
        ParsedError(code = code, childCount = childCount, affectedAssetCount = affectedAssetCount)
    } catch (_: Exception) {
        null
    }
}
