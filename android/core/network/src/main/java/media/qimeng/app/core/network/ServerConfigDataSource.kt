package media.qimeng.app.core.network

import kotlinx.coroutines.flow.Flow
import kotlinx.coroutines.flow.flowOf
import kotlinx.coroutines.flow.map

/**
 * 服务端定位单点：全 App 唯一知晓「服务端主/备地址、当前活跃地址、绑定实例与 token」的地方。
 *
 * 接口化而非直接暴露 DataStore 实现：① AuthInterceptor/AuthRepository 单测需要内存替身；
 * ② 持久化载体（当前 DataStore Preferences）是实现细节，不该泄漏到依赖方。
 *
 * Phase 3（D-07）主/备地址语义：
 * - [serverUrl]：当前活跃 base URL（业务请求、SSE、上传均读取此单点）；
 * - [primaryServerUrl]：主服务器地址（通常为局域网地址；旧版本单地址数据自动回退为 [serverUrl]）；
 * - [fallbackServerUrl]：用户显式保存的备用服务器地址（如 Tailscale / 远程隧道，空串 = 未配置）；
 * - [boundInstanceId]：当前登录会话绑定的服务端持久 UUID（匿名 GET /api/v1/instance 核对用）。
 */
interface ServerConfigDataSource {

    /** 当前活跃服务端 base URL；空串 = 从未配置（首次安装）。地址在退出登录后保留（「记忆上次」）。 */
    val serverUrl: Flow<String>

    /** 主服务器地址（兼容旧单地址升级：缺省时等同 [serverUrl]）。 */
    val primaryServerUrl: Flow<String>
        get() = serverUrl

    /** 用户显式配置并经实例身份校验保存的备用服务器地址（如 Tailscale）；空串 = 未配置。 */
    val fallbackServerUrl: Flow<String>
        get() = flowOf("")

    /** 当前登录会话绑定的服务端实例 UUID；null = 未登录或旧服务端/旧会话尚未绑定。 */
    val boundInstanceId: Flow<String?>
        get() = flowOf(null)

    /** 同实例已保存多端点列表（T-08 第 2 层；旧配置自动从 primary/fallback 迁移）。 */
    val savedEndpoints: Flow<List<SavedEndpoint>>
        get() = flowOf(emptyList())

    /** 最近一次成功登录的服务器地址记忆；空串 = 从未有过。 */
    val rememberedNasUrl: Flow<String>

    /** 最近五个成功连接的服务器地址，新到旧；旧存储只有单槽时直接沿用。 */
    val rememberedNasUrls: Flow<List<String>>
        get() = rememberedNasUrl.map { listOf(it).filter(String::isNotEmpty) }

    /** 当前登录 token；null = 未登录。此流驱动壳层登录态分支与 401 跳登录。 */
    val token: Flow<String?>

    /**
     * 拦截器同步读 token（内存缓存，非阻塞）。
     * 为什么不用 Flow：OkHttp 拦截器运行在请求线程，DataStore 首读是磁盘 IO，
     * 阻塞等待会拖慢每个请求；缓存由实现方在写入时即时刷新 + 启动时从 DataStore 预热。
     */
    fun currentToken(): String?

    /**
     * 同步读当前活跃服务端 base URL（业务 Repository 构造 SDK API 用）；null = 从未配置。
     * 与 [currentToken] 同一缓存机制：登录成功写穿 + 启动预热，业务请求零阻塞等待。
     */
    fun currentServerUrl(): String?

    /** 同步读主服务器地址；null = 从未配置。旧存储未写主地址键时回退 [currentServerUrl]。 */
    fun currentPrimaryServerUrl(): String? = currentServerUrl()

    /** 同步读备用服务器地址；null = 未配置。 */
    fun currentFallbackServerUrl(): String? = null

    /** 同步读当前会话绑定的服务端实例 UUID；null = 未绑定。 */
    fun currentBoundInstanceId(): String? = null

    /** 同步读同实例已保存多端点列表。 */
    fun currentSavedEndpoints(): List<SavedEndpoint> = emptyList()

    /**
     * 更新主服务器地址并同步置为当前活跃地址（首次登录新服或手动换服预置时调用；
     * 退出登录不清除——下次登录自动带出）。
     */
    suspend fun updateServerUrl(url: String)

    /**
     * 仅切换当前活跃地址（保留既有主/备地址配置与端点池），严格用于经实例校验通过后的
     * 多端点/主备无感切网，或重登已有同实例端点池中的任一成员。
     */
    suspend fun switchActiveServerUrl(url: String) = updateServerUrl(url)

    /** 保存或清除用户显式配置的备用服务器地址（null 或空串 = 清除）。 */
    suspend fun updateFallbackServerUrl(url: String?) = Unit

    /** 全量覆写同实例已保存多端点列表（并保持兼容同步 primary/fallback 键）。 */
    suspend fun updateSavedEndpoints(endpoints: List<SavedEndpoint>) = Unit

    /** 新增或原地更新同实例端点；若指定 [replaceUrl]，替换匹配旧槽位以保持多 Wi-Fi 顺序稳定。 */
    suspend fun upsertSavedEndpoint(endpoint: SavedEndpoint, replaceUrl: String? = null) = Unit

    /** 从同实例端点池移除指定 URL。 */
    suspend fun removeSavedEndpoint(url: String) = Unit

    /** 保存或清除当前会话绑定的服务端实例 UUID（null 或空串 = 清除）。 */
    suspend fun updateBoundInstanceId(instanceId: String?) = Unit

    /**
     * 成功登录时记入历史服务器地址列表（去重、新到旧，最多保留 5 条）。
     * 只在登录成功路径（含 dev-login 免密链路）调用；未确认的换址预置不写记忆。
     */
    suspend fun rememberLoginAddress(url: String)

    /** 保存登录 token（登录成功时调用）。 */
    suspend fun updateToken(token: String)

    /** 清除 token 与会话绑定的 instanceId（退出登录 / 401 失效时调用）；地址保留。 */
    suspend fun clearToken()
}
