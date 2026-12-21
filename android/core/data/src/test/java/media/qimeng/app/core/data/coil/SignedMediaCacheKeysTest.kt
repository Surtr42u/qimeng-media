package media.qimeng.app.core.data.coil

import org.junit.Assert.assertEquals
import org.junit.Assert.assertNotEquals
import org.junit.Assert.assertNull
import org.junit.Test

/**
 * [SignedMediaCacheKeys.stableKey] 行为锁定（任务U10-5 缓存键漂移根治；
 * 第三百六十五笔：键再剥 scheme/host——同实例换地址复用同一缓存）。
 *
 * 用例 URL 形态与服务端实际生成一致（`assets_media_url.go signedMediaURL`/`thumbURL`）：
 * `<base>/media/thumb/<uuid>?exp=<unix秒>&sig=<hex>&v=<表示版本>`、
 * `<base>/media/orig/<uuid>?exp=..&sig=..[&v=..]`。
 */
class SignedMediaCacheKeysTest {
    @Test
    fun `内容版本变化更换稳定键而签名轮换仍复用`() {
        val base = "http://example.test/media/thumb/a"
        assertEquals(
            SignedMediaCacheKeys.stableKey("$base?exp=1&sig=x&v=one"),
            SignedMediaCacheKeys.stableKey("$base?exp=2&sig=y&v=one"),
        )
        assertEquals(
            "/media/thumb/a?v=one",
            SignedMediaCacheKeys.stableKey("$base?exp=1&sig=x&v=one"),
        )
        assertNotEquals(
            SignedMediaCacheKeys.stableKey("$base?exp=1&sig=x&v=one"),
            SignedMediaCacheKeys.stableKey("$base?exp=1&sig=x&v=two"),
        )
    }

    // ---- 核心口径：同 path 不同 sig/exp → 同键（漂移免疫） ----

    @Test
    fun `缩略图URL仅exp与sig轮换时键稳定`() {
        val first = "http://192.0.2.8:8420/media/thumb/550e8400-e29b-41d4?exp=1000000000&sig=aaaa&v=v5hash"
        val second = "http://192.0.2.8:8420/media/thumb/550e8400-e29b-41d4?exp=1000002000&sig=bbbb&v=v5hash"
        assertEquals("/media/thumb/550e8400-e29b-41d4?v=v5hash", SignedMediaCacheKeys.stableKey(first))
        assertEquals(SignedMediaCacheKeys.stableKey(first), SignedMediaCacheKeys.stableKey(second))
    }

    @Test
    fun `原图URL仅exp与sig轮换时键稳定`() {
        val first = "http://192.0.2.8:8420/media/orig/550e8400-e29b-41d4?exp=1000000000&sig=aaaa"
        val second = "http://192.0.2.8:8420/media/orig/550e8400-e29b-41d4?exp=1000002000&sig=bbbb"
        assertEquals(SignedMediaCacheKeys.stableKey(first), SignedMediaCacheKeys.stableKey(second))
    }

    // ---- 第三百六十五笔：scheme/host 不进键——换地址访问同实例复用同一缓存 ----

    @Test
    fun `同实例换地址同资产同键`() {
        val viaUsb = SignedMediaCacheKeys.stableKey("http://127.0.0.1:8420/media/thumb/a?exp=1&sig=x&v=ver1")
        val viaWifi = SignedMediaCacheKeys.stableKey("http://192.0.2.8:8420/media/thumb/a?exp=2&sig=y&v=ver1")
        assertEquals(viaWifi, viaUsb)
        assertEquals("/media/thumb/a?v=ver1", viaUsb)
    }

    @Test
    fun `键为纯path不含scheme与host`() {
        assertEquals(
            "/media/orig/asset-a",
            SignedMediaCacheKeys.stableKey("http://192.0.2.8:8420/media/orig/asset-a?exp=1&sig=abc"),
        )
    }

    // ---- 非轮换参数不碰撞：剥签名但保留其他非轮换 query 参数 ----

    @Test
    fun `同资产不同非轮换查询参数键互异且原样保留`() {
        val base = "http://10.0.2.2:8421/media/thumb/550e8400-e29b-41d4?exp=1&sig=x"
        val variantA = SignedMediaCacheKeys.stableKey("$base&v=a")!!
        val variantB = SignedMediaCacheKeys.stableKey("$base&v=b")!!
        val withExtra = SignedMediaCacheKeys.stableKey("$base&v=a&fmt=webp")!!
        assertEquals("/media/thumb/550e8400-e29b-41d4?v=a", variantA)
        assertEquals("/media/thumb/550e8400-e29b-41d4?v=a&fmt=webp", withExtra)
        assertNotEquals(variantA, variantB)
        assertNotEquals(variantA, withExtra)
    }

    // ---- 不同 path → 不同键 ----

    @Test
    fun `不同资产与不同家族path键互异`() {
        val thumb = "http://h:8420/media/thumb/asset-a?exp=1&sig=x"
        val orig = "http://h:8420/media/orig/asset-a?exp=1&sig=x"
        val otherAsset = "http://h:8420/media/thumb/asset-b?exp=1&sig=x"
        val a = SignedMediaCacheKeys.stableKey(thumb)!!
        assertNotEquals(a, SignedMediaCacheKeys.stableKey(orig))
        assertNotEquals(a, SignedMediaCacheKeys.stableKey(otherAsset))
    }

    // ---- 无 query URL：键 = 纯 path ----

    @Test
    fun `无query的URL键为纯path`() {
        assertEquals(
            "/media/thumb/asset-a",
            SignedMediaCacheKeys.stableKey("http://192.0.2.8:8420/media/thumb/asset-a"),
        )
    }

    @Test
    fun `query仅含exp与sig时键为纯path`() {
        assertEquals(
            "/media/orig/asset-a",
            SignedMediaCacheKeys.stableKey("http://h:8420/media/orig/asset-a?exp=1&sig=abc"),
        )
    }

    // ---- 参数顺序与未知参数：只剥 exp/sig，其余原样保序 ----

    @Test
    fun `exp与sig位置不同仍剥净且未知参数保序`() {
        val stripped = SignedMediaCacheKeys.stableKey("http://h/media/thumb/a?fmt=webp&exp=1&sig=x&v=2")
        assertEquals("/media/thumb/a?fmt=webp&v=2", stripped)
        assertEquals(
            SignedMediaCacheKeys.stableKey("http://h/media/thumb/a?exp=1&sig=x&v=2"),
            SignedMediaCacheKeys.stableKey("http://h/media/thumb/a?v=2&exp=1&sig=x"),
        )
    }

    // ---- 非 http(s) 与非签名家族：回 null 交回 Coil 默认键 ----

    @Test
    fun `file与content协议返回null`() {
        assertNull(SignedMediaCacheKeys.stableKey("file:///storage/emulated/0/media/pic.jpg"))
        assertNull(SignedMediaCacheKeys.stableKey("content://media/external/images/1?exp=1&sig=x"))
    }

    @Test
    fun `非media家族的httpURL返回null`() {
        assertNull(SignedMediaCacheKeys.stableKey("https://example.com/api/v1/assets?exp=1&sig=x"))
        assertNull(SignedMediaCacheKeys.stableKey("https://example.com/page"))
    }

    // ---- 空/异常输入安全兜底 ----

    @Test
    fun `空串与blank返回null`() {
        assertNull(SignedMediaCacheKeys.stableKey(""))
        assertNull(SignedMediaCacheKeys.stableKey("   "))
    }

    @Test
    fun `畸形输入不抛异常`() {
        // 非 media 家族无 query → null（交回默认键，行为等价于原样）
        assertNull(SignedMediaCacheKeys.stableKey("http://"))
        assertNull(SignedMediaCacheKeys.stableKey("?"))
        // 只有分隔符没有参数值也不炸
        assertEquals("/media/thumb/a?", SignedMediaCacheKeys.stableKey("http://h/media/thumb/a?"))
    }
}
