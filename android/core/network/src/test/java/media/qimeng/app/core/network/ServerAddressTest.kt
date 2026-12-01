package media.qimeng.app.core.network

import okhttp3.HttpUrl.Companion.toHttpUrl
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test

/** 地址规范化与私网局域网判定单测：登录页输入宽容度、origin 提取与蜂窝私网跳过分类。 */
class ServerAddressTest {

    @Test
    fun `裸地址补默认 http 协议`() {
        assertEquals("http://192.0.2.10:8420", ServerAddress.normalize("192.0.2.10:8420"))
    }

    @Test
    fun `localhost 与 127_0_0_1 写法均合法（M6 单机形态预留）`() {
        assertEquals("http://localhost:8420", ServerAddress.normalize("localhost:8420"))
        assertEquals("http://127.0.0.1:8420", ServerAddress.normalize("http://127.0.0.1:8420"))
    }

    @Test
    fun `模拟器回路地址原样通过`() {
        assertEquals(ServerAddress.EMULATOR_LOOPBACK, ServerAddress.normalize(ServerAddress.EMULATOR_LOOPBACK))
    }

    @Test
    fun `首尾空白与尾部斜杠被清理`() {
        assertEquals("http://10.0.2.2:8420", ServerAddress.normalize("  http://10.0.2.2:8420/ "))
    }

    @Test
    fun `显式 https 保留不被改写`() {
        assertEquals("https://nas.example.com:8420", ServerAddress.normalize("https://nas.example.com:8420"))
    }

    @Test
    fun `非法输入返回 null`() {
        assertNull(ServerAddress.normalize(""))
        assertNull(ServerAddress.normalize("   "))
        assertNull(ServerAddress.normalize("not a url"))
        // 非 http(s) 协议对媒体服务端无意义
        assertNull(ServerAddress.normalize("ftp://10.0.2.2:8420"))
        // base 带路径会拼出错误 API 地址，直接判非法
        assertNull(ServerAddress.normalize("http://10.0.2.2:8420/qimeng"))
    }

    @Test
    fun `originOf 提取规范化协议主机端口且剥离路径与查询串`() {
        assertEquals(
            "http://192.0.2.10:8420",
            ServerAddress.originOf("http://192.0.2.10:8420/api/v1/assets?limit=20".toHttpUrl()),
        )
        assertEquals(
            "https://nas.example.com",
            ServerAddress.originOf("https://nas.example.com:443/api/v1/instance".toHttpUrl()),
        )
    }

    @Test
    fun `RFC1918与本机局域网地址被识别为私网`() {
        val privateUrls = listOf(
            "http://10.0.0.2:8420",
            "http://172.16.0.5:8420",
            "http://172.31.255.254:8420",
            "http://192.168.0.10:8420",
            "http://127.0.0.1:8420",
            "http://169.254.1.5:8420",
            "http://localhost:8420",
            "http://nas.local:8420",
            "http://nas.lan:8420",
            "http://[::1]:8420",
            "http://[fe80::1]:8420",
            "http://[fd00::1]:8420",
        )
        privateUrls.forEach { url ->
            assertTrue("应识别为私网地址: $url", ServerAddress.isPrivateLanAddress(url))
        }
    }

    @Test
    fun `Tailscale与公网地址不被误判为局域网私网`() {
        val nonPrivateUrls = listOf(
            "http://100.64.0.10:8420",
            "http://100.127.255.254:8420",
            "http://[fd7a:115c:a1e0::1]:8420",
            "https://nas.example.ts.net",
            "https://nas.example.com:8420",
            "http://192.0.2.10:8420",
            "http://172.15.0.1:8420",
            "http://172.32.0.1:8420",
            "http://192.169.0.1:8420",
        )
        nonPrivateUrls.forEach { url ->
            assertFalse("不应识别为局域网私网: $url", ServerAddress.isPrivateLanAddress(url))
        }
    }
}
