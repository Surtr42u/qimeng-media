package media.qimeng.app.core.network

import androidx.datastore.core.DataStore
import androidx.datastore.preferences.core.Preferences
import androidx.datastore.preferences.core.edit
import androidx.datastore.preferences.core.stringPreferencesKey
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.flow.Flow
import kotlinx.coroutines.flow.distinctUntilChanged
import kotlinx.coroutines.flow.first
import kotlinx.coroutines.flow.map
import kotlinx.coroutines.flow.onEach
import kotlinx.coroutines.launch
import media.qimeng.app.core.network.di.ApplicationScope
import javax.inject.Inject
import javax.inject.Singleton

/**
 * [ServerConfigDataSource] 的 DataStore Preferences 实现（`server_config.preferences_pb`，随 App 数据持久）。
 *
 * token 内存缓存设计：`updateToken`/`clearToken` 写穿（写 DataStore 成功后立即刷新 @Volatile 缓存），
 * 启动时再从 DataStore 预热一次——保证 [currentToken] 在进程重启后的首批请求前已就绪，
 * 而 [AuthInterceptor] 全程零阻塞。
 *
 * **token 明文落盘的取舍（2026-09-06 审查补记，风险接受决策）**：DataStore Preferences 不提供加密，
 * 本文件有意不引入加密层——①威胁模型按 SECURITY.md 是纯内网单用户，防御目标是局域网误访问与
 * 横向渗透，不覆盖「物理拿到已解锁设备」的攻击者；该场景下明文 token 才构成实质风险；②官方加密
 * 方案 androidx.security-crypto（EncryptedSharedPreferences）已整体弃用，官方指向 Android Keystore
 * 自行封装——自造加密存储引入的出错面大于收益；③泄露可收敛：本设备登出走 POST /auth/logout
 * 吊销自己的会话，管理端「重置 token」一键吊销全部会话（ADR-0021 多会话模型，
 * SECURITY.md 鉴权设计）。远期若威胁模型升级（多用户/公网面），此处是
 * 改造点：换 Keystore 加密包装的存储实现，接口不变。
 */
@Singleton
class DataStoreServerConfigDataSource @Inject constructor(
    private val dataStore: DataStore<Preferences>,
    @ApplicationScope appScope: CoroutineScope, // 只为启动预热，构造完不留引用
) : ServerConfigDataSource {

    @Volatile
    private var cachedToken: String? = null

    @Volatile
    private var cachedServerUrl: String? = null

    @Volatile
    private var cachedPrimaryServerUrl: String? = null

    @Volatile
    private var cachedFallbackServerUrl: String? = null

    @Volatile
    private var cachedBoundInstanceId: String? = null

    @Volatile
    private var cachedSavedEndpoints: List<SavedEndpoint> = emptyList()

    init {
        // 进程冷启动预热：把持久化的 token/主备地址/端点池/实例身份灌进内存缓存
        appScope.launch {
            hydrateCaches(dataStore.data.first())
        }
    }

    /**
     * 任何 Flow 订阅方读到 DataStore 快照前均先同步刷新全部内存缓存，
     * 消除冷启动期「token 流先发射而 init 协程尚未完成预热，导致切网协调器同步读 current*() 拿到 null」的竞态。
     */
    private val syncedData: Flow<Preferences> = dataStore.data.onEach(::hydrateCaches)

    private fun hydrateCaches(snapshot: Preferences) {
        val activeUrl = snapshot[KEY_SERVER_URL]?.ifEmpty { null }
        val primaryUrl = snapshot[KEY_PRIMARY_SERVER_URL]?.ifEmpty { null } ?: activeUrl
        val fallbackUrl = snapshot[KEY_FALLBACK_SERVER_URL]?.ifEmpty { null }
        cachedToken = snapshot[KEY_TOKEN]
        cachedServerUrl = activeUrl
        cachedPrimaryServerUrl = primaryUrl
        cachedFallbackServerUrl = fallbackUrl
        cachedBoundInstanceId = snapshot[KEY_BOUND_INSTANCE_ID]?.ifEmpty { null }
        cachedSavedEndpoints = resolveEndpoints(snapshot, primaryUrl, fallbackUrl)
    }

    private fun resolveEndpoints(
        snapshot: Preferences,
        primaryUrl: String?,
        fallbackUrl: String?,
    ): List<SavedEndpoint> {
        val decoded = SavedEndpointCodec.decode(snapshot[KEY_SAVED_ENDPOINTS])
        if (decoded.isNotEmpty()) return decoded
        // 无缝迁移老配置：将既有 primary_server_url 与 fallback_server_url 推导为 SavedEndpoint 列表
        return buildList {
            listOfNotNull(primaryUrl, fallbackUrl)
                .mapNotNull(ServerAddress::normalize)
                .distinct()
                .forEach { url ->
                    val kind = EndpointKind.inferFromUrl(url)
                    add(SavedEndpoint(url = url, kind = kind, label = SavedEndpoint.defaultLabelFor(kind)))
                }
        }
    }

    private fun writeEndpointsAndSyncLegacy(
        prefs: androidx.datastore.preferences.core.MutablePreferences,
        endpoints: List<SavedEndpoint>,
    ) {
        val cleaned = endpoints
            .mapNotNull { ep ->
                val norm = ServerAddress.normalize(ep.url) ?: return@mapNotNull null
                ep.copy(
                    url = norm,
                    label = ep.label.trim().ifEmpty { SavedEndpoint.defaultLabelFor(ep.kind) },
                )
            }
            .distinctBy { it.url }
            .take(SavedEndpoint.MAX_SAVED_ENDPOINTS)
        if (cleaned.isEmpty()) {
            prefs.remove(KEY_SAVED_ENDPOINTS)
            cachedSavedEndpoints = emptyList()
            return
        }
        prefs[KEY_SAVED_ENDPOINTS] = SavedEndpointCodec.encode(cleaned)
        val existingPrimaryUrl = prefs[KEY_PRIMARY_SERVER_URL]?.ifEmpty { null }
        val primary = cleaned.firstOrNull { it.url == existingPrimaryUrl }
            ?: cleaned.firstOrNull { it.kind.isLanLike() }
            ?: cleaned.first()
        val fallback = cleaned.firstOrNull { it.url != primary.url }
        prefs[KEY_PRIMARY_SERVER_URL] = primary.url
        cachedPrimaryServerUrl = primary.url
        if (fallback != null) {
            prefs[KEY_FALLBACK_SERVER_URL] = fallback.url
            cachedFallbackServerUrl = fallback.url
        } else {
            prefs.remove(KEY_FALLBACK_SERVER_URL)
            cachedFallbackServerUrl = null
        }
        cachedSavedEndpoints = cleaned
    }

    // distinctUntilChanged：DataStore 的 data Flow 在任一键变更时都会重发射整个 preferences 快照，
    // 去重避免 token 变更触发只关心地址的订阅方空转。
    override val serverUrl: Flow<String> =
        syncedData.map { it[KEY_SERVER_URL].orEmpty() }.distinctUntilChanged()

    override val primaryServerUrl: Flow<String> = syncedData
        .map { prefs -> prefs[KEY_PRIMARY_SERVER_URL]?.ifEmpty { null } ?: prefs[KEY_SERVER_URL].orEmpty() }
        .distinctUntilChanged()

    override val fallbackServerUrl: Flow<String> =
        syncedData.map { it[KEY_FALLBACK_SERVER_URL].orEmpty() }.distinctUntilChanged()

    override val boundInstanceId: Flow<String?> =
        syncedData.map { it[KEY_BOUND_INSTANCE_ID]?.ifEmpty { null } }.distinctUntilChanged()

    override val savedEndpoints: Flow<List<SavedEndpoint>> = syncedData
        .map { prefs ->
            val activeUrl = prefs[KEY_SERVER_URL]?.ifEmpty { null }
            val primaryUrl = prefs[KEY_PRIMARY_SERVER_URL]?.ifEmpty { null } ?: activeUrl
            val fallbackUrl = prefs[KEY_FALLBACK_SERVER_URL]?.ifEmpty { null }
            resolveEndpoints(prefs, primaryUrl, fallbackUrl)
        }
        .distinctUntilChanged()

    override val rememberedNasUrl: Flow<String> =
        syncedData.map { it[KEY_REMEMBERED_NAS_URL].orEmpty() }.distinctUntilChanged()

    override val rememberedNasUrls: Flow<List<String>> = syncedData.map { prefs ->
        (listOfNotNull(prefs[KEY_REMEMBERED_NAS_URL]) +
            prefs[KEY_NAS_HISTORY].orEmpty().split('\n'))
            .filter(String::isNotEmpty).distinct().take(NAS_HISTORY_LIMIT)
    }.distinctUntilChanged()

    override val token: Flow<String?> = syncedData.map { it[KEY_TOKEN] }.distinctUntilChanged()

    override fun currentToken(): String? = cachedToken

    override fun currentServerUrl(): String? = cachedServerUrl?.ifEmpty { null }

    override fun currentPrimaryServerUrl(): String? =
        cachedPrimaryServerUrl?.ifEmpty { null } ?: cachedServerUrl?.ifEmpty { null }

    override fun currentFallbackServerUrl(): String? = cachedFallbackServerUrl?.ifEmpty { null }

    override fun currentBoundInstanceId(): String? = cachedBoundInstanceId?.ifEmpty { null }

    override fun currentSavedEndpoints(): List<SavedEndpoint> = cachedSavedEndpoints

    override suspend fun updateServerUrl(url: String) {
        dataStore.edit { prefs ->
            prefs[KEY_SERVER_URL] = url
            if (url.isEmpty()) prefs.remove(KEY_PRIMARY_SERVER_URL) else prefs[KEY_PRIMARY_SERVER_URL] = url
        }
        val normalized = url.ifEmpty { null }
        cachedServerUrl = normalized
        cachedPrimaryServerUrl = normalized
    }

    override suspend fun switchActiveServerUrl(url: String) {
        dataStore.edit { prefs ->
            // 若旧存量数据尚未单独落盘主地址，切换活跃地址前先锁定原活跃地址为主地址，防止回切丢主址。
            val existingActive = prefs[KEY_SERVER_URL]
            if (prefs[KEY_PRIMARY_SERVER_URL].isNullOrEmpty() && !existingActive.isNullOrEmpty()) {
                prefs[KEY_PRIMARY_SERVER_URL] = existingActive
                cachedPrimaryServerUrl = existingActive
            }
            prefs[KEY_SERVER_URL] = url
        }
        cachedServerUrl = url.ifEmpty { null }
    }

    override suspend fun updateFallbackServerUrl(url: String?) {
        val clean = url?.trim()?.ifEmpty { null }
        dataStore.edit { prefs ->
            val oldFallback = prefs[KEY_FALLBACK_SERVER_URL]?.ifEmpty { null }
            val activeUrl = prefs[KEY_SERVER_URL]?.ifEmpty { null }
            val primaryUrl = prefs[KEY_PRIMARY_SERVER_URL]?.ifEmpty { null } ?: activeUrl
            val existing = resolveEndpoints(prefs, primaryUrl, oldFallback)
            if (clean == null) {
                prefs.remove(KEY_FALLBACK_SERVER_URL)
                cachedFallbackServerUrl = null
                val remaining = if (oldFallback != null && oldFallback != primaryUrl) {
                    existing.filterNot { it.url == oldFallback }
                } else {
                    existing
                }
                if (prefs[KEY_SAVED_ENDPOINTS] != null) {
                    writeEndpointsAndSyncLegacy(prefs, remaining)
                }
            } else {
                prefs[KEY_FALLBACK_SERVER_URL] = clean
                cachedFallbackServerUrl = clean
                val normalized = ServerAddress.normalize(clean)
                if (normalized != null) {
                    val kind = EndpointKind.inferFromUrl(normalized)
                    val updated = existing.toMutableList()
                    val existingIdx = updated.indexOfFirst { it.url == normalized }
                    if (existingIdx < 0) {
                        updated += SavedEndpoint(
                            url = normalized,
                            kind = kind,
                            label = SavedEndpoint.defaultLabelFor(kind),
                        )
                    }
                    writeEndpointsAndSyncLegacy(prefs, updated)
                }
            }
        }
    }

    override suspend fun updateSavedEndpoints(endpoints: List<SavedEndpoint>) {
        dataStore.edit { prefs ->
            writeEndpointsAndSyncLegacy(prefs, endpoints)
        }
    }

    override suspend fun upsertSavedEndpoint(endpoint: SavedEndpoint, replaceUrl: String?) {
        val normUrl = ServerAddress.normalize(endpoint.url) ?: return
        val normReplace = replaceUrl?.let(ServerAddress::normalize)
        dataStore.edit { prefs ->
            val activeUrl = prefs[KEY_SERVER_URL]?.ifEmpty { null }
            val primaryUrl = prefs[KEY_PRIMARY_SERVER_URL]?.ifEmpty { null } ?: activeUrl
            val fallbackUrl = prefs[KEY_FALLBACK_SERVER_URL]?.ifEmpty { null }
            val list = resolveEndpoints(prefs, primaryUrl, fallbackUrl).toMutableList()
            val clean = endpoint.copy(
                url = normUrl,
                label = endpoint.label.trim().ifEmpty { SavedEndpoint.defaultLabelFor(endpoint.kind) },
            )
            val existingSameIdx = list.indexOfFirst { it.url == normUrl }
            val replaceIdx = normReplace?.let { target -> list.indexOfFirst { it.url == target } } ?: -1
            when {
                existingSameIdx >= 0 -> {
                    val prev = list[existingSameIdx]
                    list[existingSameIdx] = clean.copy(
                        label = endpoint.label.trim().ifEmpty { prev.label },
                        lastVerifiedAtMs = maxOf(prev.lastVerifiedAtMs, clean.lastVerifiedAtMs),
                    )
                    if (replaceIdx >= 0 && replaceIdx != existingSameIdx) {
                        list.removeAt(replaceIdx)
                    }
                }
                replaceIdx >= 0 -> {
                    list[replaceIdx] = clean
                }
                else -> {
                    list += clean
                }
            }
            writeEndpointsAndSyncLegacy(prefs, list)
        }
    }

    override suspend fun removeSavedEndpoint(url: String) {
        val target = ServerAddress.normalize(url) ?: url.trim()
        dataStore.edit { prefs ->
            val activeUrl = prefs[KEY_SERVER_URL]?.ifEmpty { null }
            val primaryUrl = prefs[KEY_PRIMARY_SERVER_URL]?.ifEmpty { null } ?: activeUrl
            val fallbackUrl = prefs[KEY_FALLBACK_SERVER_URL]?.ifEmpty { null }
            val remaining = resolveEndpoints(prefs, primaryUrl, fallbackUrl).filterNot { it.url == target }
            writeEndpointsAndSyncLegacy(prefs, remaining)
        }
    }

    override suspend fun updateBoundInstanceId(instanceId: String?) {
        val clean = instanceId?.trim()?.ifEmpty { null }
        dataStore.edit { prefs ->
            if (clean == null) prefs.remove(KEY_BOUND_INSTANCE_ID) else prefs[KEY_BOUND_INSTANCE_ID] = clean
        }
        cachedBoundInstanceId = clean
    }

    override suspend fun rememberLoginAddress(url: String) {
        if (url.isEmpty()) return
        dataStore.edit { prefs ->
            val history = (listOf(url) + listOfNotNull(prefs[KEY_REMEMBERED_NAS_URL]) +
                prefs[KEY_NAS_HISTORY].orEmpty().split('\n'))
                .filter(String::isNotEmpty).distinct().take(NAS_HISTORY_LIMIT)
            prefs[KEY_REMEMBERED_NAS_URL] = url
            prefs[KEY_NAS_HISTORY] = history.joinToString("\n")
        }
    }

    override suspend fun updateToken(token: String) {
        dataStore.edit { it[KEY_TOKEN] = token }
        cachedToken = token
    }

    override suspend fun clearToken() {
        dataStore.edit { prefs ->
            prefs.remove(KEY_TOKEN)
            prefs.remove(KEY_BOUND_INSTANCE_ID)
        }
        cachedToken = null
        cachedBoundInstanceId = null
    }

    private companion object {
        const val NAS_HISTORY_LIMIT = 5
        val KEY_NAS_HISTORY = stringPreferencesKey("remembered_nas_urls")

        /** 当前活跃服务端地址键（ServerAddress.normalize 的产物，规范化 base URL）。 */
        val KEY_SERVER_URL = stringPreferencesKey("server_url")

        /** 主服务器地址键（缺省时向后兼容回退到 KEY_SERVER_URL）。 */
        val KEY_PRIMARY_SERVER_URL = stringPreferencesKey("primary_server_url")

        /** 备用服务器地址键（如 Tailscale / 远程隧道地址，仅保存用户显式配置且通过实例核验的值）。 */
        val KEY_FALLBACK_SERVER_URL = stringPreferencesKey("fallback_server_url")

        /** 当前会话绑定的服务端实例 UUID（GET /api/v1/instance 持久化身份，清会话同步清除）。 */
        val KEY_BOUND_INSTANCE_ID = stringPreferencesKey("bound_instance_id")

        /** 同实例已保存多端点列表（SavedEndpoint JSON 数组；T-08 第 2 层）。 */
        val KEY_SAVED_ENDPOINTS = stringPreferencesKey("saved_endpoints")

        /** 登录 token 键（POST /auth/login 返回；ADR-0021 多设备并发会话）。 */
        val KEY_TOKEN = stringPreferencesKey("token")

        /** 最近一次成功登录的服务器地址记忆槽（兼容升级前的旧单槽键）。 */
        val KEY_REMEMBERED_NAS_URL = stringPreferencesKey("remembered_nas_url")
    }
}
