package media.qimeng.app.core.data.repository

import media.qimeng.app.core.model.FacetParamKind
import media.qimeng.sdk.models.FacetBucket
import org.junit.Assert.assertEquals
import org.junit.Assert.assertNull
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
}
