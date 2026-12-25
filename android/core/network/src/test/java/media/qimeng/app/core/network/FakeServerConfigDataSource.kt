package media.qimeng.app.core.network

import kotlinx.coroutines.flow.Flow
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.map

/**
 * [ServerConfigDataSource] 的内存替身（单测专用）：语义与 DataStore 实现对齐——
 * 写穿内存缓存（与实现类的 @Volatile 同步语义一致），token 流与地址流基于同一可变状态。
 */
class FakeServerConfigDataSource(
    initialServerUrl: String = "",
    initialToken: String? = null,
    initialPrimaryServerUrl: String = initialServerUrl,
    initialFallbackServerUrl: String = "",
    initialBoundInstanceId: String? = null,
) : ServerConfigDataSource {

    private val serverUrlState = MutableStateFlow(initialServerUrl)
    private val primaryServerUrlState = MutableStateFlow(initialPrimaryServerUrl)
    private val fallbackServerUrlState = MutableStateFlow(initialFallbackServerUrl)
    private val boundInstanceIdState = MutableStateFlow(initialBoundInstanceId)
    private val savedEndpointsState = MutableStateFlow<List<SavedEndpoint>>(emptyList())
    private val tokenState = MutableStateFlow(initialToken)
    private val rememberedNasState = MutableStateFlow("")

    /** 测试观察口：当前内存缓存（对应实现类的 currentToken 写穿缓存）。 */
    var cachedTokenForTest: String? = initialToken
        private set

    override val serverUrl: Flow<String> = serverUrlState

    override val primaryServerUrl: Flow<String> = primaryServerUrlState

    override val fallbackServerUrl: Flow<String> = fallbackServerUrlState

    override val boundInstanceId: Flow<String?> = boundInstanceIdState

    override val savedEndpoints: Flow<List<SavedEndpoint>> = savedEndpointsState

    override val rememberedNasUrl: Flow<String> = rememberedNasState

    override val token: Flow<String?> = tokenState

    override fun currentToken(): String? = cachedTokenForTest

    override fun currentServerUrl(): String? = serverUrlState.value.ifEmpty { null }

    override fun currentPrimaryServerUrl(): String? =
        primaryServerUrlState.value.ifEmpty { null } ?: serverUrlState.value.ifEmpty { null }

    override fun currentFallbackServerUrl(): String? = fallbackServerUrlState.value.ifEmpty { null }

    override fun currentBoundInstanceId(): String? = boundInstanceIdState.value?.ifEmpty { null }

    override fun currentSavedEndpoints(): List<SavedEndpoint> = savedEndpointsState.value

    override suspend fun updateServerUrl(url: String) {
        serverUrlState.value = url
        primaryServerUrlState.value = url
    }

    override suspend fun switchActiveServerUrl(url: String) {
        if (primaryServerUrlState.value.isEmpty() && serverUrlState.value.isNotEmpty()) {
            primaryServerUrlState.value = serverUrlState.value
        }
        serverUrlState.value = url
    }

    override suspend fun updateFallbackServerUrl(url: String?) {
        fallbackServerUrlState.value = url?.trim().orEmpty()
    }

    override suspend fun updateSavedEndpoints(endpoints: List<SavedEndpoint>) {
        savedEndpointsState.value = endpoints
    }

    override suspend fun upsertSavedEndpoint(endpoint: SavedEndpoint, replaceUrl: String?) {
        val current = savedEndpointsState.value.toMutableList()
        val sameIdx = current.indexOfFirst { it.url == endpoint.url }
        val replaceIdx = replaceUrl?.let { target -> current.indexOfFirst { it.url == target } } ?: -1
        when {
            sameIdx >= 0 -> {
                current[sameIdx] = endpoint
                if (replaceIdx >= 0 && replaceIdx != sameIdx) current.removeAt(replaceIdx)
            }
            replaceIdx >= 0 -> current[replaceIdx] = endpoint
            else -> current += endpoint
        }
        savedEndpointsState.value = current
    }

    override suspend fun removeSavedEndpoint(url: String) {
        savedEndpointsState.value = savedEndpointsState.value.filterNot { it.url == url }
    }

    override suspend fun updateBoundInstanceId(instanceId: String?) {
        boundInstanceIdState.value = instanceId?.trim()?.ifEmpty { null }
    }

    override suspend fun rememberLoginAddress(url: String) {
        if (url.isEmpty()) return
        rememberedNasState.value = url
    }

    override suspend fun updateToken(token: String) {
        tokenState.value = token
        cachedTokenForTest = token
    }

    override suspend fun clearToken() {
        tokenState.value = null
        cachedTokenForTest = null
        boundInstanceIdState.value = null
    }
}

/** 测试便捷：token 流的非空布尔投影（与 AuthRepository.isLoggedIn 同口径，用于断言）。 */
val ServerConfigDataSource.isLoggedInForTest: Flow<Boolean>
    get() = token.map { it != null }
