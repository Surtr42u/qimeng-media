package media.qimeng.app.core.network

import okhttp3.HttpUrl
import okhttp3.HttpUrl.Companion.toHttpUrlOrNull

/**
 * 服务端地址规范化与局域网私网地址判定（唯一入口：登录页/设置页输入 → 本对象 → ServerConfigDataSource 持久化）。
 *
 * 为什么允许缺省协议：用户手输 `192.0.2.10:8420` 这类裸地址是高频输入，
 * 统一按局域网场景补 `http://` 前缀（显式带 `https://` 的原样保留）。
 */
object ServerAddress {

    /**
     * URL 协议前缀单源：地址规范化与 SDK 映射 absolutize 共用，避免多处手抄漂移。
     */
    const val SCHEME_HTTP = "http://"
    const val SCHEME_HTTPS = "https://"

    /** 缺省协议（裸地址自动补前缀；内网场景 http 为主，显式 https 不受影响）。 */
    private const val DEFAULT_SCHEME = SCHEME_HTTP

    /** Android 模拟器访问宿主机回环地址的别名——10.0.2.2 即开发机的 127.0.0.1（官方模拟器网络约定）。 */
    const val EMULATOR_LOOPBACK = "http://10.0.2.2:8420"

    /** 服务端默认端口（与部署文档和 PC 启动脚本一致）。 */
    const val DEFAULT_PORT = 8420

    /** 服务端确定性短备选端口池（与 Go `server/cmd/qimeng/listen_fallback.go` 逐项一致）。 */
    val FALLBACK_PORTS: List<Int> = listOf(DEFAULT_PORT, 18420, 28420, 38420)

    /** Tailscale IPv6 ULA 固定前缀（fd7a:115c:a1e0::/48），在蜂窝网络下经 VPN 可达，不算普通局域网私网。 */
    private const val TAILSCALE_IPV6_PREFIX = "fd7a:115c:a1e0:"

    /**
     * 规范化服务端地址：去首尾空白 → 补缺省协议 → HttpUrl 校验 → 去尾部 `/`。
     *
     * @return 规范化后的 base URL（如 `http://10.0.2.2:8420`）；非法输入返回 null（由调用方给中文错误文案）。
     */
    fun normalize(input: String): String? {
        val trimmed = input.trim()
        if (trimmed.isEmpty()) return null
        val withScheme = if (trimmed.contains("://")) trimmed else DEFAULT_SCHEME + trimmed
        val url = withScheme.toHttpUrlOrNull() ?: return null
        // 只接受 http(s)——ftp/file 等协议对媒体服务端无意义，直接判非法
        if (url.scheme != "http" && url.scheme != "https") return null
        if (url.host.isEmpty()) return null
        // 允许带路径前缀的地址吗？协议面路径由 SDK 拼 /api/v1/*，base 带路径会得到错误 URL——
        // 服务端从未部署在子路径下，这里直接判非法，避免静默 404 难排查
        if (url.encodedPath != "/") return null
        return url.toString().removeSuffix("/")
    }

    /**
     * 提取 [HttpUrl] 的规范化 origin（`scheme://host[:port]`，无尾斜杠，默认端口自动省略），
     * 与 [normalize] 产物同口径，用于拦截器把失败请求映射回所属服务端 base URL。
     */
    fun originOf(url: HttpUrl): String =
        url.newBuilder()
            .encodedPath("/")
            .query(null)
            .fragment(null)
            .build()
            .toString()
            .removeSuffix("/")

    /**
     * 判定地址是否属于本地/局域网私有地址（纯词法判定，零 DNS 阻塞 IO）。
     *
     * 用途（Phase 3 D-07）：设备仅处于移动蜂窝网络（无 Wi-Fi / 以太网）时，跳过不可达的
     * RFC1918/本机/mDNS 局域网地址，直接切换至已保存的非私网备用地址（如 Tailscale CGNAT
     * `100.64.0.0/10`、Tailscale IPv6 `fd7a:115c:a1e0::/48`、MagicDNS `*.ts.net` 或公网域名）。
     */
    fun isPrivateLanAddress(rawUrl: String): Boolean {
        val normalized = normalize(rawUrl) ?: return false
        val host = normalized.toHttpUrlOrNull()?.host?.lowercase()?.trimEnd('.') ?: return false
        if (host == "localhost" || host.endsWith(".local") || host.endsWith(".lan") || host.endsWith(".home.arpa")) {
            return true
        }
        parseIpv4Octets(host)?.let { (a, b, _, _) ->
            return when {
                a == 10 -> true // RFC1918 10.0.0.0/8
                a == 172 && b in 16..31 -> true // RFC1918 172.16.0.0/12
                a == 192 && b == 168 -> true // RFC1918 192.168.0.0/16
                a == 127 -> true // Loopback 127.0.0.0/8
                a == 169 && b == 254 -> true // Link-local 169.254.0.0/16
                else -> false // 含 Tailscale CGNAT 100.64.0.0/10 与公网 IPv4
            }
        }
        if (host.contains(':')) {
            if (host == "::1") return true
            if (host.startsWith(TAILSCALE_IPV6_PREFIX)) return false
            val firstGroup = host.substringBefore(':').toIntOrNull(16) ?: return false
            val isLinkLocal = (firstGroup and 0xFFC0) == 0xFE80 // fe80::/10
            val isUniqueLocal = (firstGroup and 0xFE00) == 0xFC00 // fc00::/7
            return isLinkLocal || isUniqueLocal
        }
        return false
    }

    /** 判定地址是否属于 Tailscale（CGNAT `100.64.0.0/10`、IPv6 `fd7a:115c:a1e0::/48` 或 `*.ts.net`）。 */
    fun isTailscaleAddress(rawUrl: String): Boolean {
        val normalized = normalize(rawUrl) ?: return false
        val host = normalized.toHttpUrlOrNull()?.host?.lowercase()?.trimEnd('.') ?: return false
        if (host.endsWith(".ts.net")) return true
        parseIpv4Octets(host)?.let { (a, b, _, _) ->
            return a == 100 && b in 64..127
        }
        return host.contains(':') && host.startsWith(TAILSCALE_IPV6_PREFIX)
    }

    /** 仅对私网局域网地址生成同主机确定性短备选端口候选（跳过当前已失败端口）。 */
    fun candidatePortUrls(rawUrl: String): List<String> {
        val normalized = normalize(rawUrl) ?: return emptyList()
        if (!isPrivateLanAddress(normalized)) return emptyList()
        val httpUrl = normalized.toHttpUrlOrNull() ?: return emptyList()
        val currentPort = httpUrl.port
        return FALLBACK_PORTS
            .filter { it != currentPort }
            .map { port ->
                httpUrl.newBuilder()
                    .port(port)
                    .build()
                    .toString()
                    .removeSuffix("/")
            }
    }

    /** 判断两个 URL 是否指向同一主机名/IP（忽略协议与端口，用于原地替换同主机备选端口）。 */
    fun isSameHost(urlA: String, urlB: String): Boolean {
        val hostA = normalize(urlA)?.toHttpUrlOrNull()?.host?.lowercase()?.trimEnd('.') ?: return false
        val hostB = normalize(urlB)?.toHttpUrlOrNull()?.host?.lowercase()?.trimEnd('.') ?: return false
        return hostA == hostB
    }

    private fun parseIpv4Octets(host: String): IntArray? {
        val parts = host.split('.')
        if (parts.size != 4) return null
        val octets = IntArray(4)
        for (i in 0 until 4) {
            val part = parts[i]
            if (part.isEmpty() || part.length > 3 || !part.all(Char::isDigit)) return null
            val value = part.toIntOrNull() ?: return null
            if (value !in 0..255) return null
            octets[i] = value
        }
        return octets
    }
}
