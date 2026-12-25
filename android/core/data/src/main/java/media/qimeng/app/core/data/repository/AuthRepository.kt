package media.qimeng.app.core.data.repository

import kotlinx.coroutines.flow.Flow
import kotlinx.coroutines.flow.flowOf
import kotlinx.coroutines.flow.map
import media.qimeng.app.core.network.EndpointKind
import media.qimeng.app.core.network.SavedEndpoint

/** 登录失败分类：驱动登录页分文案（「地址不通」与「密码错」必须分开给中文提示，M4-1 冻结口径）。 */
sealed interface LoginError {
    /** 地址格式非法（无法解析为 http(s) base URL）。 */
    data object InvalidAddress : LoginError

    /** 地址不通：探活/登录请求未到达服务端（网络不可达、连接拒绝、响应的不是绮梦服务端）。 */
    data object ServerUnreachable : LoginError

    /** 服务端明确拒绝：密码错误（POST /auth/login 401）。 */
    data object WrongPassword : LoginError

    /** 免密不可用：空密码走 dev-login 但服务端未开启开发模式（404），提示改用密码登录（2026-09-06）。 */
    data object DevLoginUnavailable : LoginError

    /** 其他失败（服务端 5xx 等），[detail] 用于日志排查不直接展示给用户。 */
    data class Other(val detail: String) : LoginError
}

/** 登录结果：成功仅表达「token 已持久化」，跳壳由 isLoggedIn 状态流驱动。 */
sealed interface LoginResult {
    data object Success : LoginResult
    data class Failure(val error: LoginError) : LoginResult
}

/** 保存备用服务器地址（Tailscale / 远程隧道）的结果分类（Phase 3 D-07）。 */
sealed interface FallbackAddressSaveResult {
    /** 已通过匿名 `/api/v1/instance` 实例核验并保存备用地址，或成功清除备用地址。 */
    data object Saved : FallbackAddressSaveResult

    /** 备用地址格式非法。 */
    data object InvalidAddress : FallbackAddressSaveResult

    /** 备用地址与主地址相同。 */
    data object SameAsPrimary : FallbackAddressSaveResult

    /** 备用地址不可达、超时或对端不支持 `/api/v1/instance`。 */
    data object Unreachable : FallbackAddressSaveResult

    /** 备用地址返回的 `instanceId` 与当前会话绑定实例不一致，已拒绝绑定以防凭据泄露。 */
    data object InstanceMismatch : FallbackAddressSaveResult

    /** 当前主地址尚未绑定实例身份且当前无法匿名确认，拒绝盲绑备用地址。 */
    data object CurrentInstanceUnbound : FallbackAddressSaveResult
}

/**
 * 认证仓库（:core:data）：地址/token 的读写与清除对外只经本接口（HANDOVER_APP M4-1 冻结架构）。
 * 服务端定位的持久化真相在 [media.qimeng.app.core.network.ServerConfigDataSource]（全 App 唯一定位点，
 * ADR-0015 单机形态只改那一处指向 localhost）。
 */
interface AuthRepository {

    /** 当前活跃服务端 base URL（登录页「记忆上次」与业务请求数据源；退出登录后仍有值）。 */
    val serverUrl: Flow<String>

    /** 主服务器地址（兼容旧单地址升级：未单独配置时等同 [serverUrl]）。 */
    val primaryServerUrl: Flow<String>
        get() = serverUrl

    /** 用户显式配置并经实例校验保存的备用服务器地址（如 Tailscale）；空串 = 未配置。 */
    val fallbackServerUrl: Flow<String>
        get() = flowOf("")

    /** 当前登录会话绑定的服务端实例 UUID；null = 未绑定或未登录。 */
    val boundInstanceId: Flow<String?>
        get() = flowOf(null)

    /** 同实例已保存多端点列表（T-08 第 2 层）。 */
    val savedEndpoints: Flow<List<SavedEndpoint>>
        get() = flowOf(emptyList())

    /** 最近一次成功登录的服务器地址记忆（透传自 ServerConfigDataSource）。 */
    val rememberedNasUrl: Flow<String>

    val rememberedNasUrls: Flow<List<String>>
        get() = rememberedNasUrl.map { listOf(it).filter(String::isNotEmpty) }

    /** 登录态：token 非空且已持久化。壳层据此决定起始页（杀进程重启仍登录=直进壳）。 */
    val isLoggedIn: Flow<Boolean>

    /** 鉴权失效事件（透传自网络层 SessionEventBus；401 跳登录由壳层收集本流实现）。 */
    val unauthorizedEvents: Flow<Unit>

    /**
     * 登录：规范化地址 → `GET /api/v1/healthz` 探活 → 登录 → 匿名读取 `/api/v1/instance` 锁定实例身份 → 持久化地址+token。
     * 探活在登录前：先确认「这是可达的绮梦服务端」，密码错误才不会被误报成地址不通。
     * 密码非空走 `POST /auth/login`；空密码走 `POST /auth/dev-login` 免密通道（仅服务端开启
     * auth_dev_mode 时可用，未开启报 [LoginError.DevLoginUnavailable]）。
     */
    suspend fun login(rawAddress: String, password: String): LoginResult

    /**
     * 校验并保存（或传空串清除）备用服务器地址（Phase 3 D-07）：
     * 保存前强制发零凭据匿名 `GET /api/v1/instance` 核对目标实例 UUID 与当前会话绑定实例严格一致，
     * 拒绝绑定不同实例或未绑定实例的候选地址。
     */
    suspend fun saveFallbackServerUrl(rawAddress: String): FallbackAddressSaveResult =
        FallbackAddressSaveResult.Saved

    /** 校验并新增/更新一个同实例端点（强制匿名 instanceId 校验，零发 Token）。 */
    suspend fun addSavedEndpoint(
        rawAddress: String,
        kind: EndpointKind? = null,
        label: String? = null,
    ): FallbackAddressSaveResult = saveFallbackServerUrl(rawAddress)

    /** 校验并手动切换至端点池内指定地址（先匿名验 instanceId，再验证 Token）。 */
    suspend fun activateSavedEndpoint(url: String): FallbackAddressSaveResult =
        FallbackAddressSaveResult.Saved

    /** 移除一个已保存端点（非当前活跃端点）。 */
    suspend fun removeSavedEndpoint(url: String) = Unit

    /** 执行一次局域网 UDP 发现，仅补入匿名 instanceId 与当前实例一致的候选端点，返回新增条数。 */
    suspend fun discoverAndAddLanEndpoints(): Int = 0

    /**
     * 退出登录：先尽力吊销当前服务端会话（ADR-0021 多设备并发会话——不吊销则这条
     * auth_sessions 会话会活到过期；「尽力」= 失败/超时忽略，登出不被旧地址停机阻塞，
     * 见实现），再清 token、保留地址（下次登录自动回填）。
     */
    suspend fun logout()

    /**
     * 登出并预置下次登录的服务器地址（任务T T3 本机模式快捷入口专用；地址仍只经
     * ServerConfigDataSource 单点流转，ADR-0015）。预置值是「登录页带出的未提交输入」，
     * 用户在登录页确认（走 [login] 既有探活→登录→持久化）才真正切换。
     * 吊销时机：切地址前先对当前旧地址尽力吊销旧会话（此刻 token/地址都还是旧值）。
     * 为什么先写地址再清 token：token 流翻 false 壳层立即切登录页并回填「记忆上次」，
     * 若先清 token，回填可能抢在地址写入前读到旧值（顺序换确定性）。窗口如实记档：
     * updateServerUrl 与 clearToken 两个连续挂起调用之间确有短暂窗口（业务 API 构造
     * 动态读 currentServerUrl），但窗口极短且目标为本机回环——服务端未启动时连接拒绝、
     * 已启动自家服务端时 401 走既有 clearToken 幂等路径，无实害。
     */
    suspend fun logoutWithStagedUrl(url: String)
}
