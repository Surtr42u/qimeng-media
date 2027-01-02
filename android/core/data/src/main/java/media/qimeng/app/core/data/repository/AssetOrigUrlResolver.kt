package media.qimeng.app.core.data.repository

import android.util.LruCache
import javax.inject.Inject
import javax.inject.Singleton
import kotlinx.coroutines.CompletableDeferred
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.flow.distinctUntilChanged
import kotlinx.coroutines.launch
import kotlinx.coroutines.sync.Mutex
import kotlinx.coroutines.sync.withLock
import media.qimeng.app.core.data.coil.SignedMediaCacheKeys
import media.qimeng.app.core.network.ServerConfigDataSource
import media.qimeng.app.core.network.di.ApplicationScope

/**
 * [AssetOrigUrlResolver] 实现：
 * - 内存 LRU 缓存解析结果并校验 `exp` TTL（预留安全余量，避免长会话后动图直链过期 403）；
 * - 监听 [ServerConfigDataSource.serverUrl] 变化，LAN ↔ Tailscale 切服时立即清空缓存；
 * - 按 `assetId` 合并并发同飞请求，避免同屏重复出网。
 */
@Singleton
class CachingAssetOrigUrlResolver internal constructor(
    private val mediaRepository: MediaRepository,
    private val serverConfig: ServerConfigDataSource,
    appScope: CoroutineScope,
    private val clockEpochSeconds: () -> Long,
) : AssetOrigUrlResolver {

    @Inject
    constructor(
        mediaRepository: MediaRepository,
        serverConfig: ServerConfigDataSource,
        @ApplicationScope appScope: CoroutineScope,
    ) : this(
        mediaRepository = mediaRepository,
        serverConfig = serverConfig,
        appScope = appScope,
        clockEpochSeconds = { System.currentTimeMillis() / MILLIS_PER_SECOND },
    )

    private data class CachedEntry(
        val url: String,
        val expEpochSeconds: Long?,
    ) {
        fun isFresh(nowEpochSeconds: Long): Boolean {
            val exp = expEpochSeconds ?: return true
            return exp - nowEpochSeconds > EXP_SAFETY_MARGIN_SECONDS
        }
    }

    private val lock = Mutex()
    private val cache = object : LruCache<String, CachedEntry>(CACHE_MAX_ENTRIES) {}
    private val inFlight = HashMap<String, CompletableDeferred<String?>>()

    @Volatile
    private var lastServerUrl: String? = serverConfig.currentServerUrl()

    init {
        appScope.launch {
            serverConfig.serverUrl.distinctUntilChanged().collect { nextUrl ->
                evictIfServerChanged(nextUrl.ifBlank { null })
            }
        }
    }

    override suspend fun origUrl(assetId: String): String? {
        val currentServer = serverConfig.currentServerUrl()
        evictIfServerChanged(currentServer)

        val nowSec = clockEpochSeconds()
        val existingDeferred: CompletableDeferred<String?>?
        val ownerDeferred: CompletableDeferred<String?>?
        lock.withLock {
            val cached = cache.get(assetId)
            if (cached != null && cached.isFresh(nowSec)) {
                return cached.url
            }
            if (cached != null) {
                cache.remove(assetId)
            }
            val active = inFlight[assetId]
            if (active != null) {
                existingDeferred = active
                ownerDeferred = null
            } else {
                existingDeferred = null
                ownerDeferred = CompletableDeferred<String?>().also { inFlight[assetId] = it }
            }
        }
        if (existingDeferred != null) {
            return existingDeferred.await()
        }
        val deferred = checkNotNull(ownerDeferred)
        var completed = false
        try {
            val url = try {
                mediaRepository.assetOrigUrl(assetId)
            } catch (e: kotlinx.coroutines.CancellationException) {
                throw e
            } catch (_: Exception) {
                null
            }
            val stillSameServer = serverConfig.currentServerUrl() == currentServer
            lock.withLock {
                if (inFlight[assetId] === deferred) {
                    inFlight.remove(assetId)
                }
                if (url != null && stillSameServer) {
                    cache.put(assetId, CachedEntry(url = url, expEpochSeconds = parseExpEpochSeconds(url)))
                }
            }
            val result = if (stillSameServer) url else null
            deferred.complete(result)
            completed = true
            return result
        } finally {
            if (!completed) {
                deferred.complete(null)
                kotlinx.coroutines.withContext(kotlinx.coroutines.NonCancellable) {
                    lock.withLock {
                        if (inFlight[assetId] === deferred) {
                            inFlight.remove(assetId)
                        }
                    }
                }
            }
        }
    }

    private suspend fun evictIfServerChanged(nextServerUrl: String?) {
        if (nextServerUrl == lastServerUrl) return
        lock.withLock {
            if (nextServerUrl != lastServerUrl) {
                lastServerUrl = nextServerUrl
                cache.evictAll()
            }
        }
    }

    companion object {
        /** 缓存条目上限（动图在网格中同屏量级小，500 足够覆盖滚动会话） */
        const val CACHE_MAX_ENTRIES = 500

        /** 签名过期安全余量（秒）：提前 60s 主动重签，防止发起图片请求时恰好过期 403。 */
        const val EXP_SAFETY_MARGIN_SECONDS = 60L

        private const val MILLIS_PER_SECOND = 1_000L

        internal fun parseExpEpochSeconds(url: String): Long? {
            val queryStart = url.indexOf('?')
            if (queryStart < 0 || queryStart == url.lastIndex) return null
            val prefix = "${SignedMediaCacheKeys.PARAM_EXP}="
            url.substring(queryStart + 1).split('&').forEach { part ->
                if (part.startsWith(prefix)) {
                    return part.removePrefix(prefix).toLongOrNull()
                }
            }
            return null
        }
    }
}
