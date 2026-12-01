package media.qimeng.app.core.data.upload

import androidx.datastore.core.DataStore
import androidx.datastore.preferences.core.Preferences
import androidx.datastore.preferences.core.edit
import androidx.datastore.preferences.core.stringPreferencesKey
import javax.inject.Inject
import javax.inject.Singleton
import kotlinx.coroutines.flow.first
import media.qimeng.app.core.data.di.ClientPrefsDataStore
import media.qimeng.app.core.network.ServerRequestBinding

/**
 * 分片会话把手持久化，进程重建后先探测服务端权威 offset，不存本地断点或 token。
 * localId/目标地址同入队载荷绑定；同址换实例仍依靠服务端 404 重建，无法证明实例身份。
 * 只在会话创建成功后、发送字节前提交把手；写失败不发送新会话字节。
 */
@Singleton
class UploadSessionRegistry @Inject constructor(
    @ClientPrefsDataStore private val dataStore: DataStore<Preferences>,
) {
    suspend fun lookup(localId: String, target: String, instanceId: String? = null): String? {
        val prefs = dataStore.data.first()
        val storedTarget = prefs[targetKey(localId)] ?: return null
        val storedInstance = prefs[instanceKey(localId)]?.takeIf { it.isNotBlank() }
        val expectedInstance = instanceId?.trim()?.ifEmpty { null }
        // 同 URL 复用不同实例时拒绝复原旧分片把手
        if (storedInstance != null && expectedInstance != null && storedInstance != expectedInstance) {
            return null
        }
        val sameUrl = ServerRequestBinding(target).matches(storedTarget)
        val sameInstance = expectedInstance != null && storedInstance == expectedInstance
        if (!sameUrl && !sameInstance) return null
        return prefs[sessionKey(localId)]
    }

    suspend fun remember(localId: String, target: String, sessionId: String, instanceId: String? = null) {
        dataStore.edit { prefs ->
            prefs[targetKey(localId)] = target
            prefs[sessionKey(localId)] = sessionId
            val cleanInstance = instanceId?.trim()?.ifEmpty { null }
            if (cleanInstance == null) prefs.remove(instanceKey(localId)) else prefs[instanceKey(localId)] = cleanInstance
        }
    }

    suspend fun forget(localId: String) {
        dataStore.edit { prefs ->
            prefs.remove(targetKey(localId))
            prefs.remove(sessionKey(localId))
            prefs.remove(instanceKey(localId))
        }
    }

    private fun sessionKey(id: String) = stringPreferencesKey("upload_session_$id")
    private fun targetKey(id: String) = stringPreferencesKey("upload_session_target_$id")
    private fun instanceKey(id: String) = stringPreferencesKey("upload_session_instance_$id")
}
