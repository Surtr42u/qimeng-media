package media.qimeng.app.core.data.repository

import media.qimeng.app.core.data.events.FreshnessSnapshot
import media.qimeng.app.core.model.AssetDetail
import media.qimeng.app.core.model.MediaAsset
import media.qimeng.app.core.model.MediaKind
import org.junit.Assert.assertEquals
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertNull
import org.junit.Test

/** [MediaDetailFastCache] 隔离、TTL、写失效与预览线索命中行为测试。 */
class MediaDetailFastCacheTest {

    private fun asset(id: String, thumb: String? = "http://nas/media/thumb/$id?size=md") = MediaAsset(
        id = id,
        fileName = "$id.jpg",
        title = "$id.jpg",
        mediaType = MediaKind.IMAGE,
        thumbUrl = thumb,
        source = null,
        characters = emptyList(),
        isFavorite = false,
        authorNames = emptyList(),
        modifiedAtMs = null,
        durationMs = null,
        viewCount = null,
        playCount = null,
        lastViewedAtMs = null,
    )

    private fun detail(id: String) = AssetDetail(
        id = id,
        fileName = "$id.jpg",
        title = "$id.jpg",
        mediaType = MediaKind.IMAGE,
        sizeBytes = 1024L,
        modifiedAtMs = null,
        source = null,
        isFavorite = false,
        likeCount = 0,
        likedToday = false,
        thumbUrl = "http://nas/media/thumb/$id?size=md",
        origUrl = "http://nas/media/orig/$id",
        durationMs = null,
        cosWork = null,
        lastPositionSeconds = null,
        viewCount = null,
        playCount = null,
        width = 1920,
        height = 1080,
        tags = emptyList(),
        authors = emptyList(),
    )

    @Test
    fun `缩略图线索与详情快照隔离服务器且遵循TTL与失效`() {
        var now = 1_000L
        val cache = MediaDetailFastCache { now }
        val freshness = FreshnessSnapshot.ZERO

        cache.recordThumbHints("http://nas-a", listOf(asset("a")))
        val hintA = cache.getPreviewHint("http://nas-a", "a", freshness)
        assertNotNull(hintA)
        assertEquals("http://nas/media/thumb/a?size=md", hintA?.thumbUrl)
        assertNull(hintA?.origUrl)
        assertNull(cache.getPreviewHint("http://nas-b", "a", freshness))

        cache.putDetail("http://nas-a", detail("a"), freshness)
        assertNotNull(cache.getFreshDetail("http://nas-a", "a", freshness))
        assertEquals("http://nas/media/orig/a", cache.getPreviewHint("http://nas-a", "a", freshness)?.origUrl)
        assertNull(cache.getFreshDetail("http://nas-b", "a", freshness))
        assertNull(cache.getFreshDetail("http://nas-a", "a", freshness.copy(library = 1L)))

        now += MediaDetailFastCache.DETAIL_SNAPSHOT_TTL_MS + 1L
        assertNull(cache.getFreshDetail("http://nas-a", "a", freshness))

        cache.putDetail("http://nas-a", detail("a"), freshness)
        cache.invalidateDetail("a")
        assertNull(cache.getFreshDetail("http://nas-a", "a", freshness))
    }
}
