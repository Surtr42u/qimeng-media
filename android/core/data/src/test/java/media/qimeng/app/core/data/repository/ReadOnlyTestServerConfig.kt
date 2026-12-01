package media.qimeng.app.core.data.repository

import kotlinx.coroutines.flow.MutableStateFlow
import media.qimeng.app.core.network.ServerConfigDataSource

internal class ReadOnlyTestServerConfig : ServerConfigDataSource {
    override val serverUrl = MutableStateFlow("http://qimeng.test")
    override val rememberedNasUrl = MutableStateFlow("")
    override val token = MutableStateFlow<String?>(null)
    override fun currentServerUrl(): String = serverUrl.value
    override fun currentToken(): String? = token.value
    override suspend fun updateServerUrl(url: String) = Unit
    override suspend fun rememberLoginAddress(url: String) = Unit
    override suspend fun updateToken(token: String) = Unit
    override suspend fun clearToken() = Unit
}
