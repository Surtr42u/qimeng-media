package media.qimeng.app.core.data.repository

import media.qimeng.app.core.model.FacetParamKind
import media.qimeng.app.core.model.SuggestionKind
import media.qimeng.app.core.model.TagScope
import media.qimeng.sdk.models.FacetBucket
import media.qimeng.sdk.models.SearchSuggestion
import media.qimeng.sdk.models.SearchSuggestionType
import media.qimeng.sdk.models.Tag
import media.qimeng.sdk.models.TagScope as SdkTagScope
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test

/** 锁定 FacetBucket → FacetOption 映射（含 Phase 5 D-12 sourceName 规范化透传）。 */
class SdkMappersTest {

    @Test
    fun `toFacetOption 透传并规范化 sourceName 与全枚举 kind`() {
        val character = SdkMappers.toFacetOption(
            FacetBucket(
                key = "红莲",
                name = "红莲",
                fileCount = 3,
                sourceName = "  胜利女神  ",
                kind = FacetBucket.Kind.character,
            ),
        )
        assertEquals("红莲", character.key)
        assertEquals("红莲", character.name)
        assertEquals(3, character.fileCount)
        assertEquals(FacetParamKind.CHARACTER, character.kind)
        assertEquals("胜利女神", character.sourceName)

        val blankSource = SdkMappers.toFacetOption(
            FacetBucket(
                key = "爱丽丝",
                name = "爱丽丝",
                fileCount = 1,
                sourceName = "   ",
                kind = FacetBucket.Kind.character,
            ),
        )
        assertNull(blankSource.sourceName)

        assertEquals(
            FacetParamKind.WORK,
            SdkMappers.toFacetOption(
                FacetBucket(key = "w", name = "w", fileCount = 2, kind = FacetBucket.Kind.work),
            ).kind,
        )
        assertEquals(
            FacetParamKind.AUTHOR,
            SdkMappers.toFacetOption(
                FacetBucket(key = "a", name = "a", fileCount = 2, kind = FacetBucket.Kind.author),
            ).kind,
        )
        assertEquals(
            FacetParamKind.SOURCE,
            SdkMappers.toFacetOption(
                FacetBucket(key = "s", name = "s", fileCount = 2, kind = null),
            ).kind,
        )
    }

    @Test
    fun `toNameSuggestion 映射全部六维与父标签提示`() {
        val tagChild = SdkMappers.toNameSuggestion(
            SearchSuggestion(
                type = SearchSuggestionType.SearchSuggestionTypeTag,
                name = "黑丝",
                parentName = "  丝袜  ",
            ),
        )
        assertEquals(SuggestionKind.TAG, tagChild.kind)
        assertEquals("黑丝", tagChild.name)
        assertEquals("丝袜", tagChild.parentName)

        val tagRoot = SdkMappers.toNameSuggestion(
            SearchSuggestion(
                type = SearchSuggestionType.SearchSuggestionTypeTag,
                name = "丝袜",
                parentName = "   ",
            ),
        )
        assertEquals(SuggestionKind.TAG, tagRoot.kind)
        assertNull(tagRoot.parentName)

        assertEquals(
            SuggestionKind.CHARACTER,
            SdkMappers.toNameSuggestion(
                SearchSuggestion(type = SearchSuggestionType.SearchSuggestionTypeCharacter, name = "角色"),
            ).kind,
        )
    }

    @Test
    fun `toTagSummary 与 TagErrorParser 映射双域层级与409子标签详情`() {
        val mapped = SdkMappers.toTagSummary(
            Tag(
                id = "t-sub",
                scope = SdkTagScope.TagScopeImage,
                name = "过膝靴",
                parentId = "t-boot",
                hidden = true,
                fileCount = 12,
            ),
        )
        assertEquals(TagScope.IMAGE, mapped.scope)
        assertEquals("t-boot", mapped.parentId)
        assertTrue(mapped.hidden)
        assertEquals(12, mapped.fileCount)

        val fallbackMapped = SdkMappers.toTagSummary(Tag(id = "t-old", name = "旧标签"))
        assertEquals(TagScope.VIDEO, fallbackMapped.scope)
        assertFalse(fallbackMapped.hidden)

        val err = media.qimeng.sdk.infrastructure.ClientException(
            message = "conflict",
            statusCode = 409,
            response = media.qimeng.sdk.infrastructure.ClientError<String>(
                body = """{"code":"TAG_HAS_CHILDREN","message":"有子标签","details":{"childCount":3,"affectedAssetCount":42}}""",
                statusCode = 409,
            ),
        )
        val parsed = TagErrorParser.parseHasChildren("t-parent", err)!!
        assertEquals("t-parent", parsed.tagId)
        assertEquals(3, parsed.childCount)
        assertEquals(42, parsed.affectedAssetCount)
        assertFalse(TagErrorParser.isTagExistsConflict(err))
    }
}
