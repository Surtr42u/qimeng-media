package media.qimeng.app.core.data.repository

import kotlinx.coroutines.test.runTest
import media.qimeng.app.core.model.STATS_PROTOCOL_UPDATE_MESSAGE
import okhttp3.OkHttpClient
import okhttp3.Protocol
import okhttp3.Response
import okhttp3.ResponseBody.Companion.toResponseBody
import org.junit.Assert.*
import org.junit.Test

class SdkStatsRepositoryTest {
    @Test fun `浏览回顾通过真实SDK保留服务端窗口与份额变化`() = runTest {
        val hours = (0..23).joinToString(",") { """{"hour":$it,"seconds":120,"imageSeconds":60,"videoSeconds":30,"animatedSeconds":30,"views":${if (it == 12) 6 else 0}}""" }
        val body = """{"range":"day","fromDay":"2026-09-29","toDay":"2026-10-28",
          "previousFromDay":"2026-08-30","previousToDay":"2026-09-28","viewCount":6,"uniqueFiles":3,
          "seconds":2880,"imageSeconds":1440,"videoSeconds":720,"animatedSeconds":720,"firstViews":2,"repeatViews":4,"activeDays":3,"previousViewCount":4,"comparisonAvailable":true,
          "interests":[{"kind":"author","id":"synthetic","name":"甲","currentViews":3,"previousViews":4,"currentShare":50,"previousShare":100,"changePoints":-50}],"hours":[$hours]}"""
        val value = repository(body) { assertTrue(it.contains("/stats/review?range=day")) }.browsingReview("day")
        assertEquals("2026-08-30", value.previousFromDay)
        assertEquals(2L, value.firstViews)
        assertEquals(4L, value.repeatViews)
        assertEquals(-50.0, value.interests.single().changePoints, 0.0)
        assertEquals(24, value.hours.size)
        assertEquals(6L, value.hours[12].views)
        assertEquals(2880L, value.seconds)
        assertEquals(30L, value.hours[12].animatedSeconds)
    }

    @Test fun `发现SDK保留理由并以请求来源补全签名缩略图地址`() = runTest {
        val path = "/media/thumb/synthetic?size=md&v=v4&exp=9&sig=synthetic"
        val body = """[{"asset":{"id":"10000000-0000-4000-8000-000000000001","fileName":"合成作品","thumbUrl":"$path"},"reason":"rediscover"}]"""
        val entry = repository(body) { url ->
            assertTrue(url.contains("/discoveries"))
            assertTrue(url.contains("seed=42"))
        }.discoveries(42, 6).single()
        assertEquals("rediscover", entry.reason)
        assertEquals("合成作品", entry.title)
        assertEquals(ReadOnlyTestServerConfig().currentServerUrl()!!.trimEnd('/') + path, entry.thumbUrl)
    }
    private val total = """{"viewCount":8,"playCount":2,"seconds":90}"""
    private val types = """{"image":$total,"video":$total,"animated_image":$total}"""
    private val sources = """{"normal":$total,"cos":$total}"""
    private fun repository(body: String, inspect: (String) -> Unit = {}): SdkStatsRepository {
        val client = OkHttpClient.Builder().addInterceptor { chain ->
            inspect(chain.request().url.toString())
            Response.Builder().request(chain.request()).protocol(Protocol.HTTP_1_1)
                .code(200).message("OK").body(body.toResponseBody()).build()
        }.build()
        return SdkStatsRepository(BusinessApiFactory(ReadOnlyTestServerConfig(), client))
    }

    @Test fun `真实生成SDK透传精确分类和未截断全量数`() = runTest {
        val body = """{"totalFiles":10,"imageCount":7,"stillImageCount":5,"animatedImageCount":2,"videoCount":3,
            "viewedFilesCount":64,"viewedAuthorsCount":35,"viewedTagsCount":27,
            "windowTotals":$total,"mediaTypeWindowTotals":$types,"sourceWindowTotals":$sources}"""
        val value = repository(body) { assertTrue(it.contains("range=7d")) }.overview("7d")
        assertEquals(5, value.stillImageCount)
        assertEquals(2, value.animatedImageCount)
        assertEquals(64, value.viewedFilesCount)
        assertEquals(35, value.viewedAuthorsCount)
        assertEquals(27, value.viewedTagsCount)
        assertEquals(90, value.windowTotals.seconds)
        assertEquals(8, value.mediaTypeWindowTotals.getValue("animated_image").viewCount)
        assertNull(value.libraryHealth)
        assertNull(value.engagement)
        assertNull(value.libraryGrowth)
    }

    @Test fun `统计总览完整映射库健康与互动及入库增长新字段`() = runTest {
        val body = """{"totalFiles":100,"imageCount":70,"stillImageCount":55,"animatedImageCount":15,"videoCount":30,
            "totalSizeBytes":4096,"viewedFilesCount":64,"viewedAuthorsCount":35,"viewedTagsCount":27,
            "windowTotals":$total,"mediaTypeWindowTotals":$types,"sourceWindowTotals":$sources,
            "libraryHealth":{"everViewedFilesCount":64,"neverViewedFilesCount":36,"authoredFilesCount":82,"taggedFilesCount":71,"unorganizedFilesCount":12},
            "engagement":{"favoriteFilesCount":18,"windowFavoritesCount":4,"totalLikesCount":256,"likedFilesCount":45,"windowLikesCount":19},
            "libraryGrowth":{"windowAddedFilesCount":11,"windowAddedSizeBytes":1024}}"""
        val value = repository(body) { assertTrue(it.contains("range=day")) }.overview("day")
        assertEquals(64, value.libraryHealth?.everViewedFilesCount)
        assertEquals(36, value.libraryHealth?.neverViewedFilesCount)
        assertEquals(82, value.libraryHealth?.authoredFilesCount)
        assertEquals(71, value.libraryHealth?.taggedFilesCount)
        assertEquals(12, value.libraryHealth?.unorganizedFilesCount)
        assertEquals(18, value.engagement?.favoriteFilesCount)
        assertEquals(4, value.engagement?.windowFavoritesCount)
        assertEquals(256L, value.engagement?.totalLikesCount)
        assertEquals(45, value.engagement?.likedFilesCount)
        assertEquals(19, value.engagement?.windowLikesCount)
        assertEquals(11, value.libraryGrowth?.windowAddedFilesCount)
        assertEquals(1024L, value.libraryGrowth?.windowAddedSizeBytes)
    }

    @Test fun `真实SDK保留日期桶身份和同轴维度计数`() = runTest {
        val body = """[{"label":"10/22","start":"2026-10-22","end":"2026-10-22",
            "viewCount":8,"playCount":2,"seconds":90,"mediaTypes":$types,"sources":$sources}]"""
        val point = repository(body).trends("all").single()
        assertEquals("2026-10-22", point.start)
        assertEquals("2026-10-22", point.end)
        assertEquals(8, point.mediaTypes.getValue("video").viewCount)
        assertEquals(8, point.sources.getValue("cos").viewCount)
    }

    @Test fun `旧服务端缺字段明确报兼容错误而非伪造零值`() = runTest {
        val result = runCatching { repository("""{"totalFiles":10,"imageCount":7}""").overview("7d") }
        assertEquals(STATS_PROTOCOL_UPDATE_MESSAGE, result.exceptionOrNull()?.message)
    }

    @Test fun `常看标签透传 tagId 与 scope 且跨池同名不合并`() = runTest {
        val body = """[
            {"tagId":"t-vid","tag":"丝袜","scope":"video","views":9},
            {"tagId":"t-img","tag":"丝袜","scope":"image","views":5}
        ]"""
        val items = repository(body) { assertTrue(it.contains("/stats/top-tags")) }.topTags("7d", 10)
        assertEquals(listOf("t-vid", "t-img"), items.map { it.tagId })
        assertEquals(
            listOf(media.qimeng.app.core.model.TagScope.VIDEO, media.qimeng.app.core.model.TagScope.IMAGE),
            items.map { it.scope },
        )
        assertEquals(listOf(9, 5), items.map { it.views })
    }

    @Test fun `推荐偏好v2仅提交mode且缺省回落SMART`() = runTest {
        var capturedPutBody = ""
        val client = OkHttpClient.Builder().addInterceptor { chain ->
            if (chain.request().method == "PUT") {
                val buffer = okio.Buffer()
                chain.request().body?.writeTo(buffer)
                capturedPutBody = buffer.readUtf8()
                Response.Builder().request(chain.request()).protocol(Protocol.HTTP_1_1)
                    .code(200).message("OK").body("""{"mode":"focused"}""".toResponseBody()).build()
            } else {
                Response.Builder().request(chain.request()).protocol(Protocol.HTTP_1_1)
                    .code(200).message("OK").body("""{}""".toResponseBody()).build()
            }
        }.build()
        val prefsRepo = SdkRecommendPrefsRepository(BusinessApiFactory(ReadOnlyTestServerConfig(), client))
        assertEquals(media.qimeng.app.core.model.RecommendMode.SMART, prefsRepo.prefs())
        prefsRepo.putPrefs(media.qimeng.app.core.model.RecommendMode.FOCUSED)
        assertEquals("""{"mode":"focused"}""", capturedPutBody)
    }
}
