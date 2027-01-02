package media.qimeng.app.core.data.repository

import dagger.Binds
import dagger.Module
import dagger.hilt.InstallIn
import dagger.hilt.components.SingletonComponent
import java.io.ByteArrayOutputStream
import java.io.IOException
import java.util.concurrent.atomic.AtomicLong
import javax.inject.Inject
import javax.inject.Singleton
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.withContext
import media.qimeng.app.core.model.CreatorProfile
import media.qimeng.app.core.model.CreatorProfileCandidate
import media.qimeng.app.core.model.CreatorProfileDraft
import media.qimeng.app.core.model.CreatorUpdate
import media.qimeng.app.core.model.CreatorXProfile
import media.qimeng.app.core.network.boundToServer
import media.qimeng.app.core.network.di.BackupClient
import okhttp3.HttpUrl.Companion.toHttpUrlOrNull
import okhttp3.OkHttpClient
import okhttp3.Request

/** 共享作者头像缓存查询结果：区分「未缓存」与「已确认无图（null）」。 */
sealed interface AvatarCacheLookup {
    data object Miss : AvatarCacheLookup
    data class Hit(val bytes: ByteArray?) : AvatarCacheLookup
}

/** 进程级有界作者头像 LRU 缓存（256 条 / 16 MiB），供作者列表与详情作者抽屉共享复用。 */
@Singleton
class AuthorAvatarCache @Inject constructor() {
    private val lock = Any()
    private val entries = LinkedHashMap<String, ByteArray?>(16, 0.75f, true)
    private var totalBytes = 0

    fun get(key: String): AvatarCacheLookup = synchronized(lock) {
        if (!entries.containsKey(key)) AvatarCacheLookup.Miss
        else AvatarCacheLookup.Hit(entries[key])
    }

    fun put(key: String, bytes: ByteArray?) = synchronized(lock) {
        if (entries.containsKey(key)) {
            totalBytes -= entries.remove(key)?.size ?: 0
        }
        entries[key] = bytes
        totalBytes += bytes?.size ?: 0
        while (entries.size > MAX_ENTRIES || totalBytes > MAX_BYTES) {
            val oldest = entries.entries.iterator()
            if (!oldest.hasNext()) break
            totalBytes -= oldest.next().value?.size ?: 0
            oldest.remove()
        }
    }

    fun clear() = synchronized(lock) {
        entries.clear()
        totalBytes = 0
    }

    companion object {
        const val MAX_ENTRIES = 256
        const val MAX_BYTES = 16 * 1024 * 1024
    }
}

interface CreatorProfileRepository {
    /** 当前实例/服务与本进程资料写入代次组成的不透明缓存域（同实例 LAN↔Tailscale 稳定复用）。 */
    fun avatarScope(): String
    suspend fun profile(authorId: String): CreatorProfile
    suspend fun save(authorId: String, draft: CreatorProfileDraft): CreatorProfile
    suspend fun refresh(authorId: String): CreatorProfile
    suspend fun avatar(authorId: String): ByteArray

    /** 读取共享进程级头像缓存（默认未命中，兼容既有测试替身）。 */
    fun cachedAvatar(key: String): AvatarCacheLookup = AvatarCacheLookup.Miss

    /** 写入共享进程级头像缓存（默认空操作，兼容既有测试替身）。 */
    fun putCachedAvatar(key: String, bytes: ByteArray?) {}

    /** 主动使头像缓存失效（如作者列表下拉刷新）。 */
    fun invalidateAvatars() {}
}

/** 资料与图片均经当前服务的认证SDK/OkHttp，不把凭据送到作者外站。 */
@Singleton
class SdkCreatorProfileRepository @Inject constructor(
    private val factory: BusinessApiFactory,
    @BackupClient private val client: OkHttpClient,
    private val avatarCache: AuthorAvatarCache,
) : CreatorProfileRepository {
    private val avatarRevision = AtomicLong()

    override fun avatarScope(): String {
        val instanceOrUrl = factory.currentBoundInstanceId()?.takeIf { it.isNotBlank() }
            ?: factory.currentBaseUrl()
        return "$instanceOrUrl|${avatarRevision.get()}"
    }

    override fun cachedAvatar(key: String): AvatarCacheLookup = avatarCache.get(key)

    override fun putCachedAvatar(key: String, bytes: ByteArray?) = avatarCache.put(key, bytes)

    override fun invalidateAvatars() {
        avatarRevision.incrementAndGet()
        avatarCache.clear()
    }

    override suspend fun profile(authorId: String) = atCurrentServer { bound ->
        bound.create().apiV1AuthorsAuthorIdProfileGet(authorId).toDomain()
    }

    override suspend fun save(authorId: String, draft: CreatorProfileDraft) = atCurrentServer { bound ->
        bound.create().apiV1AuthorsAuthorIdProfilePut(
            authorId,
            media.qimeng.sdk.models.CreatorProfileWrite(
                revision = draft.revision, nickname = draft.nickname, biography = draft.biography,
                avatarUrl = draft.avatarUrl, homepageUrl = draft.homepageUrl,
                evidenceUrls = draft.evidenceUrls.map(String::trim).filter(String::isNotBlank).distinct(),
                status = media.qimeng.sdk.models.CreatorProfileWrite.Status.valueOf(draft.status),
                autoRefresh = draft.autoRefresh, feedUrl = draft.feedUrl, trackUpdates = draft.trackUpdates,
                xProfile = draft.xProfile?.let { media.qimeng.sdk.models.CreatorXProfile(it.url, it.biography, it.biographyZh) },
            ),
        ).toDomain()
    }.also { invalidateAvatars() }

    override suspend fun refresh(authorId: String) = atCurrentServer { bound ->
        bound.createWith(client).apiV1AuthorsAuthorIdProfileRefreshPost(authorId).toDomain()
    }.also { invalidateAvatars() }

    /**
     * 直接从 OkHttp 响应流有界读入内存，消除 SDK 生成物「落临时文件 → readBytes → delete」中转。
     * 端点契约：api/openapi.yaml GET /api/v1/authors/{authorId}/profile/avatar（上限 2 MiB）。
     */
    override suspend fun avatar(authorId: String): ByteArray = atCurrentServer { bound ->
        val baseUrl = bound.currentBaseUrl()
        val url = baseUrl.toHttpUrlOrNull()?.newBuilder()
            ?.addPathSegments("api/v1/authors")
            ?.addPathSegment(authorId)
            ?.addPathSegments("profile/avatar")
            ?.build()
            ?: throw IOException("头像地址无效")
        val request = Request.Builder().url(url).get().build()
        client.boundToServer(baseUrl).newCall(request).execute().use { response ->
            if (!response.isSuccessful) {
                throw IOException("作者头像读取失败: HTTP ${response.code}")
            }
            val body = response.body ?: throw IOException("作者头像响应为空")
            val contentLength = body.contentLength()
            if (contentLength > MAX_AVATAR_BYTES) {
                throw IOException("作者头像超过大小限制")
            }
            val initialCapacity = if (contentLength in 1..MAX_AVATAR_BYTES) {
                contentLength.toInt()
            } else {
                DEFAULT_STREAM_BUFFER_BYTES
            }
            val out = ByteArrayOutputStream(initialCapacity)
            val buffer = ByteArray(DEFAULT_STREAM_BUFFER_BYTES)
            var total = 0L
            body.byteStream().use { input ->
                while (true) {
                    val read = input.read(buffer)
                    if (read < 0) break
                    total += read
                    if (total > MAX_AVATAR_BYTES) {
                        throw IOException("作者头像超过大小限制")
                    }
                    out.write(buffer, 0, read)
                }
            }
            out.toByteArray()
        }
    }

    private suspend fun <T> atCurrentServer(block: (BusinessApiFactory) -> T): T {
        val target = factory.currentBaseUrl()
        return withContext(Dispatchers.IO) {
            val value = block(factory.forServer(target))
            if (factory.currentBaseUrl() != target) throw CancellationException("服务连接已切换")
            value
        }
    }

    private companion object {
        const val MAX_AVATAR_BYTES = 2L * 1024 * 1024
        const val DEFAULT_STREAM_BUFFER_BYTES = 8 * 1024
    }
}

private fun media.qimeng.sdk.models.CreatorProfile.toDomain() = CreatorProfile(
    authorId, revision, nickname, biography, avatarUrl, homepageUrl, evidenceUrls, status.value,
    autoRefresh, feedUrl, trackUpdates, lastCheckedAt, lastSuccessAt, lastError,
    CreatorProfileCandidate(candidate.nickname, candidate.biography, candidate.avatarUrl, candidate.homepageUrl, candidate.evidenceUrls),
    updates.map { CreatorUpdate(it.id, it.title, it.url, it.publishedAt) },
    xProfile?.let { CreatorXProfile(it.url, it.biography, it.biographyZh) },
)

@Module
@InstallIn(SingletonComponent::class)
abstract class CreatorProfileModule {
    @Binds abstract fun bindCreatorProfileRepository(impl: SdkCreatorProfileRepository): CreatorProfileRepository
}
