package media.qimeng.app.core.testing

import kotlinx.coroutines.CompletableDeferred
import kotlinx.coroutines.flow.Flow
import kotlinx.coroutines.flow.MutableSharedFlow
import kotlinx.coroutines.flow.MutableStateFlow
import media.qimeng.app.core.data.repository.AuthRepository
import media.qimeng.app.core.data.repository.FallbackAddressSaveResult
import media.qimeng.app.core.data.repository.LoginResult
import media.qimeng.app.core.network.EndpointKind
import media.qimeng.app.core.network.SavedEndpoint

/**
 * [AuthRepository] 内存替身（AuthRepositoryImpl 的全链路行为测试在 :core:data 自带；
 * 本替身服务于 ViewModel/壳层测试——只须可编程地回放登录结果与登录态翻转）。
 *
 * 语义与真实实现对齐：登录成功 = token 持久化 = isLoggedIn 翻 true；
 * 退出登录 = isLoggedIn 翻 false 且地址保留。
 */
class FakeAuthRepository(
    initialServerUrl: String = "",
    initialLoggedIn: Boolean = false,
    initialRememberedNasUrl: String = "",
    initialPrimaryServerUrl: String = initialServerUrl,
    initialFallbackServerUrl: String = "",
    initialBoundInstanceId: String? = null,
) : AuthRepository {

    /** 一次登录调用的参数记录（断言「ViewModel 原样透传用户输入」用）。 */
    data class LoginCall(val rawAddress: String, val password: String)

    val loginCalls = mutableListOf<LoginCall>()

    val saveFallbackCalls = mutableListOf<String>()
    val addEndpointCalls = mutableListOf<Triple<String, EndpointKind?, String?>>()
    val removedEndpointUrls = mutableListOf<String>()
    val activatedEndpointUrls = mutableListOf<String>()
    var discoverAddedCount = 0

    /** logout 调用次数（断言退出登录入口确实触达仓库层）。 */
    var logoutCount = 0
        private set

    /** 可编程：下一次 login() 的返回结果（默认成功）。 */
    var nextLoginResult: LoginResult = LoginResult.Success

    /** 可编程：下一次 saveFallbackServerUrl() 的返回结果（默认成功并落内存态）。 */
    var nextFallbackSaveResult: FallbackAddressSaveResult = FallbackAddressSaveResult.Saved

    /** 可编程：非空时 login() 挂起直到测试放行（测「提交中防重复提交」）。 */
    var loginGate: CompletableDeferred<Unit>? = null

    private val serverUrlState = MutableStateFlow(initialServerUrl)
    private val primaryServerUrlState = MutableStateFlow(initialPrimaryServerUrl)
    private val fallbackServerUrlState = MutableStateFlow(initialFallbackServerUrl)
    private val boundInstanceIdState = MutableStateFlow(initialBoundInstanceId)
    private val savedEndpointsState = MutableStateFlow<List<SavedEndpoint>>(
        buildList {
            listOf(initialPrimaryServerUrl, initialFallbackServerUrl)
                .map { it.trim() }
                .filter { it.isNotEmpty() }
                .distinct()
                .forEach { url ->
                    val kind = EndpointKind.inferFromUrl(url)
                    add(SavedEndpoint(url = url, kind = kind, label = SavedEndpoint.defaultLabelFor(kind)))
                }
        },
    )
    private val loggedInState = MutableStateFlow(initialLoggedIn)
    private val rememberedNasState = MutableStateFlow(initialRememberedNasUrl)
    private val unauthorizedFlow = MutableSharedFlow<Unit>(extraBufferCapacity = 1)

    override val serverUrl: Flow<String> = serverUrlState

    override val primaryServerUrl: Flow<String> = primaryServerUrlState

    override val fallbackServerUrl: Flow<String> = fallbackServerUrlState

    override val boundInstanceId: Flow<String?> = boundInstanceIdState

    override val savedEndpoints: Flow<List<SavedEndpoint>> = savedEndpointsState

    override val rememberedNasUrl: Flow<String> = rememberedNasState

    override val isLoggedIn: Flow<Boolean> = loggedInState

    override val unauthorizedEvents: Flow<Unit> = unauthorizedFlow

    override suspend fun login(rawAddress: String, password: String): LoginResult {
        loginCalls += LoginCall(rawAddress, password)
        loginGate?.await()
        return nextLoginResult
    }

    override suspend fun saveFallbackServerUrl(rawAddress: String): FallbackAddressSaveResult {
        saveFallbackCalls += rawAddress
        val result = nextFallbackSaveResult
        if (result == FallbackAddressSaveResult.Saved) {
            fallbackServerUrlState.value = rawAddress.trim()
        }
        return result
    }

    override suspend fun addSavedEndpoint(
        rawAddress: String,
        kind: EndpointKind?,
        label: String?,
    ): FallbackAddressSaveResult {
        addEndpointCalls += Triple(rawAddress, kind, label)
        val result = nextFallbackSaveResult
        if (result == FallbackAddressSaveResult.Saved) {
            val clean = rawAddress.trim()
            val finalKind = kind ?: EndpointKind.inferFromUrl(clean)
            val finalLabel = label?.trim()?.takeIf { it.isNotEmpty() } ?: SavedEndpoint.defaultLabelFor(finalKind)
            val updated = savedEndpointsState.value.filterNot { it.url == clean } +
                SavedEndpoint(url = clean, kind = finalKind, label = finalLabel)
            savedEndpointsState.value = updated
        }
        return result
    }

    override suspend fun activateSavedEndpoint(url: String): FallbackAddressSaveResult {
        activatedEndpointUrls += url
        val result = nextFallbackSaveResult
        if (result == FallbackAddressSaveResult.Saved) {
            serverUrlState.value = url
        }
        return result
    }

    override suspend fun removeSavedEndpoint(url: String) {
        removedEndpointUrls += url
        savedEndpointsState.value = savedEndpointsState.value.filterNot { it.url == url }
    }

    override suspend fun discoverAndAddLanEndpoints(): Int = discoverAddedCount

    override suspend fun logout() {
        logoutCount++
        loggedInState.value = false
        boundInstanceIdState.value = null
    }

    override suspend fun logoutWithStagedUrl(url: String) {
        logoutCount++
        serverUrlState.value = url
        primaryServerUrlState.value = url
        loggedInState.value = false
        boundInstanceIdState.value = null
    }

    /** 测试驱动：模拟登录成功（token 已持久化）。 */
    fun setLoggedIn(value: Boolean) {
        loggedInState.value = value
    }

    /** 测试驱动：预置服务器地址记忆。 */
    fun setRememberedNasUrl(value: String) {
        rememberedNasState.value = value
    }

    /** 测试驱动：模拟主/备无感切网更新当前活跃地址。 */
    fun setActiveServerUrl(value: String) {
        serverUrlState.value = value
    }

    /** 测试驱动：模拟 AuthInterceptor 收到 401 后广播的鉴权失效事件。 */
    fun emitUnauthorized() {
        unauthorizedFlow.tryEmit(Unit)
    }
}
