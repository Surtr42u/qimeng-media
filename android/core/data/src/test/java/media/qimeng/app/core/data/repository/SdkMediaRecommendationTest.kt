package media.qimeng.app.core.data.repository

import kotlinx.coroutines.test.runTest
import okhttp3.HttpUrl
import okhttp3.MediaType.Companion.toMediaTypeOrNull
import okhttp3.OkHttpClient
import okhttp3.Protocol
import okhttp3.Response
import okhttp3.ResponseBody.Companion.toResponseBody
import org.junit.Assert.assertEquals
import org.junit.Test

/** 真生成 SDK 与 Repository 映射，socket 由内存拦截器替代。 */
class SdkMediaRecommendationTest {
    @Test
    fun `COS与常规请求只切换候选分区且seed原样发送`() = runTest {
        val urls = mutableListOf<HttpUrl>()
        val client = OkHttpClient.Builder().addInterceptor { chain ->
            urls += chain.request().url
            Response.Builder().request(chain.request()).protocol(Protocol.HTTP_1_1)
                .code(200).message("OK").body("[]".toResponseBody()).build()
        }.build()
        val repository = SdkMediaRepository(BusinessApiFactory(ReadOnlyTestServerConfig(), client))
        repository.recommendations(1, 200, null)
        repository.recommendations(2, 200, null, cosOnly = true)
        assertEquals(listOf("false", "true"), urls.map { it.queryParameter("cosOnly") })
        assertEquals(listOf("1", "2"), urls.map { it.queryParameter("seed") })
        assertEquals(listOf("/api/v1/recommendations", "/api/v1/recommendations"), urls.map { it.encodedPath })
    }

    @Test
    fun `tags 返回全量标签按中文拼音与数字自然序排列且同名按 id 稳定序`() = runTest {
        val payload = """
            [
              {"id":"t-blue","name":"蓝色","fileCount":3},
              {"id":"t-10","name":"标签10","fileCount":1},
              {"id":"t-dup-b","name":"同名","fileCount":2},
              {"id":"t-2","name":"标签2","fileCount":5},
              {"id":"t-white","name":"白色","fileCount":4},
              {"id":"t-dup-a","name":"同名","fileCount":1}
            ]
        """.trimIndent()
        val client = OkHttpClient.Builder().addInterceptor { chain ->
            Response.Builder()
                .request(chain.request())
                .protocol(Protocol.HTTP_1_1)
                .code(200)
                .message("OK")
                .body(payload.toResponseBody("application/json".toMediaTypeOrNull()))
                .build()
        }.build()
        val repository = SdkMediaRepository(BusinessApiFactory(ReadOnlyTestServerConfig(), client))
        val ordered = repository.tags()
        assertEquals(
            listOf("t-white", "t-2", "t-10", "t-blue", "t-dup-a", "t-dup-b"),
            ordered.map { it.id },
        )
    }
}
