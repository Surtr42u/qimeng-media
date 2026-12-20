package media.qimeng.app.core.network.di

import android.content.Context
import androidx.datastore.core.DataStore
import androidx.datastore.preferences.core.PreferenceDataStoreFactory
import androidx.datastore.preferences.core.Preferences
import androidx.datastore.preferences.preferencesDataStoreFile
import dagger.Binds
import dagger.Module
import dagger.Provides
import dagger.hilt.InstallIn
import dagger.hilt.android.qualifiers.ApplicationContext
import dagger.hilt.components.SingletonComponent
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.SupervisorJob
import media.qimeng.app.core.network.AndroidNetworkTransportProbe
import media.qimeng.app.core.network.AuthApiFactory
import media.qimeng.app.core.network.AuthInterceptor
import media.qimeng.app.core.network.DataStoreServerConfigDataSource
import media.qimeng.app.core.network.NetworkDiagnosticInterceptor
import media.qimeng.app.core.network.NetworkTransportProbe
import media.qimeng.app.core.network.OkHttpServerIdentityProbe
import media.qimeng.app.core.network.ReachabilityFailureListener
import media.qimeng.app.core.network.SdkAuthApiFactory
import media.qimeng.app.core.network.ServerConfigDataSource
import media.qimeng.app.core.network.ServerFailoverCoordinator
import media.qimeng.app.core.network.ServerIdentityProbe
import okhttp3.ConnectionPool
import okhttp3.Dispatcher
import okhttp3.OkHttpClient
import okhttp3.sse.EventSource
import okhttp3.sse.EventSources
import java.util.concurrent.TimeUnit
import javax.inject.Qualifier
import javax.inject.Singleton

/** 应用级协程作用域：活得比任何界面久、子协程互不连坐（SupervisorJob）——401 清 token 等后台动作挂它。 */
@Qualifier
@Retention(AnnotationRetention.RUNTIME)
annotation class ApplicationScope

/** 上传通道专用 OkHttpClient 标记（AssetUploader 注入；其余注入点拿默认 10s 读超时客户端）。 */
@Qualifier
@Retention(AnnotationRetention.RUNTIME)
annotation class UploadClient

/** 长超时通道专用 OkHttpClient 标记（CreatorProfileRepository 等长请求注入）。 */
@Qualifier
@Retention(AnnotationRetention.RUNTIME)
annotation class BackupClient

/** SSE 长流通道专用 OkHttpClient 标记（EventSource.Factory 生产绑定注入；ADR-0029 事件消费走此客户端）。 */
@Qualifier
@Retention(AnnotationRetention.RUNTIME)
annotation class SseClient

/**
 * 视频/外挂字幕流式传输专用 OkHttpClient 标记（P6.5-4c / D-23 #4）：
 * 与业务 API/Coil 隔离的持久连接池（不挂载 AuthInterceptor），专供签名直链媒体 Range 读取。
 */
@Qualifier
@Retention(AnnotationRetention.RUNTIME)
annotation class VideoStreamClient

/**
 * 匿名/安全探针专用 OkHttpClient 标记（Phase 3 D-07）：
 * 不挂载 AuthInterceptor、禁用重定向、短超时，专供 `/api/v1/instance` 匿名实例校验与
 * 实例匹配后的独立 `/api/v1/auth/verify` 探活使用，彻底隔离全局凭据注入链。
 */
@Qualifier
@Retention(AnnotationRetention.RUNTIME)
annotation class AnonymousProbeClient

/** 接口绑定（@Binds 必须在 abstract/interface 模块）。 */
@Module
@InstallIn(SingletonComponent::class)
interface NetworkBindingModule {

    @Binds
    fun bindServerConfigDataSource(impl: DataStoreServerConfigDataSource): ServerConfigDataSource

    @Binds
    fun bindAuthApiFactory(impl: SdkAuthApiFactory): AuthApiFactory

    @Binds
    fun bindServerIdentityProbe(impl: OkHttpServerIdentityProbe): ServerIdentityProbe

    @Binds
    fun bindNetworkTransportProbe(impl: AndroidNetworkTransportProbe): NetworkTransportProbe

    @Binds
    fun bindReachabilityFailureListener(impl: ServerFailoverCoordinator): ReachabilityFailureListener
}

/**
 * 网络层装配：OkHttp 单例（带 AuthInterceptor）+ ServerConfig 的 DataStore + 应用级协程作用域。
 * Now in Android 范式（ADR-0014）：装配只在本模块，业务模块只见接口。
 */
@Module
@InstallIn(SingletonComponent::class)
object NetworkModule {

    @Provides
    @Singleton
    @ApplicationScope
    fun provideApplicationScope(): CoroutineScope = CoroutineScope(SupervisorJob() + Dispatchers.Default)

    @Provides
    @Singleton
    fun provideOkHttpClient(
        authInterceptor: AuthInterceptor,
        networkDiagnosticInterceptor: NetworkDiagnosticInterceptor,
    ): OkHttpClient =
        OkHttpClient.Builder()
            .dispatcher(
                Dispatcher().apply {
                    maxRequests = API_MAX_REQUESTS
                    maxRequestsPerHost = API_MAX_REQUESTS_PER_HOST
                },
            )
            .connectionPool(
                ConnectionPool(
                    API_CONNECTION_POOL_MAX_IDLE,
                    API_CONNECTION_POOL_KEEP_ALIVE_MINUTES,
                    TimeUnit.MINUTES,
                ),
            )
            .addInterceptor(authInterceptor)
            .addInterceptor(networkDiagnosticInterceptor)
            .connectTimeout(CONNECT_TIMEOUT_SECONDS, TimeUnit.SECONDS)
            .readTimeout(READ_TIMEOUT_SECONDS, TimeUnit.SECONDS)
            .writeTimeout(WRITE_TIMEOUT_SECONDS, TimeUnit.SECONDS)
            .build()

    /**
     * 匿名实例探测与切网验证专用客户端（Phase 3 D-07）：
     * - 绝不挂载 AuthInterceptor，保证匿名 `GET /api/v1/instance` 物理层零 Authorization 头；
     * - 禁用 HTTP / HTTPS 重定向，防止伪造服务端将请求或凭据引导至第三方目标；
     * - 短连接/读/总超时（3s / 3s / 4s），避免切网探测拖慢主链路。
     */
    @Provides
    @Singleton
    @AnonymousProbeClient
    fun provideAnonymousProbeOkHttpClient(): OkHttpClient =
        OkHttpClient.Builder()
            .followRedirects(false)
            .followSslRedirects(false)
            .connectTimeout(PROBE_CONNECT_TIMEOUT_SECONDS, TimeUnit.SECONDS)
            .readTimeout(PROBE_READ_TIMEOUT_SECONDS, TimeUnit.SECONDS)
            .writeTimeout(PROBE_WRITE_TIMEOUT_SECONDS, TimeUnit.SECONDS)
            .callTimeout(PROBE_CALL_TIMEOUT_SECONDS, TimeUnit.SECONDS)
            .build()

    /**
     * 上传通道专用客户端：从全局单例派生（共享 AuthInterceptor 与连接池等其余配置），只放大
     * 读超时、禁用总时限。为什么：大文件请求体发完后，服务端还要落盘 + 建库行（含媒体探测），
     * 全程可远超默认 10s 读超时——一旦读超时抛 SocketTimeout，WorkManager 会对整个文件重传
     * （此前大文件「上传完却报失败重传」的根因）。callTimeout=0 是 OkHttp 语义「不设总时限」：
     * 传输时长只由读/写超时管（对齐 CoilModule BUG-A 的 60s 先例口径）。
     */
    @Provides
    @Singleton
    @UploadClient
    fun provideUploadOkHttpClient(okHttpClient: OkHttpClient): OkHttpClient =
        okHttpClient.newBuilder()
            .readTimeout(UPLOAD_READ_TIMEOUT_SECONDS, TimeUnit.SECONDS)
            .callTimeout(CALL_TIMEOUT_DISABLED, TimeUnit.MILLISECONDS)
            .build()

    /**
     * 备份通道专用客户端：同样从全局单例派生（newBuilder 共享 AuthInterceptor 与连接池，
     * 鉴权不丢），只放大读超时、禁用总时限。为什么：备份导出/导入是同步长处理——导入
     * POST /import/qimeng-backup 在服务端逐条幂等合并（真库 6341 资产在手机端是分钟级），
     * 导出 GET /export/qimeng-backup 大库同为长响应，主客户端 10s 读超时必掐断（2026-09-19
     * 用户手机实测跨端导入失败的根因，与上传通道「上传完却报失败重传」同款、当时只修了
     * 上传）。callTimeout=0 是 OkHttp 语义「不设总时限」，时长只由读/写超时管——
     * UploadClient 60s 先例的加长版。
     */
    @Provides
    @Singleton
    @BackupClient
    fun provideBackupOkHttpClient(okHttpClient: OkHttpClient): OkHttpClient =
        okHttpClient.newBuilder()
            .readTimeout(BACKUP_READ_TIMEOUT_SECONDS, TimeUnit.SECONDS)
            .callTimeout(CALL_TIMEOUT_DISABLED, TimeUnit.MILLISECONDS)
            .build()

    /**
     * SSE 长流通道专用客户端（ADR-0029，2026-10-01）：同样从全局单例派生（newBuilder 共享
     * AuthInterceptor 与连接池——**token 注入零第二份逻辑**，SSE 请求鉴权与业务请求同一条
     * 拦截器链）。服务端每 15 秒发心跳（server/internal/events/sse.go DefaultHeartbeat，
     * 两侧改动须同步）；读空闲上限为四个周期。注释心跳同样是字节读取，健康空闲连接
     * 不会因没有业务事件而超时；静默黑洞超过该窗口会走 onFailure、退避重连和缓存失效。
     * callTimeout 不另设：RealEventSource 连接成功后本就取消 call 超时（okhttp-sse 官方行为，
     * sources jar 实读确认），且总时限对长流语义同样错误。写超时继承不动：GET 无请求体。
     */
    @Provides
    @Singleton
    @SseClient
    fun provideSseOkHttpClient(okHttpClient: OkHttpClient): OkHttpClient =
        okHttpClient.newBuilder()
            .readTimeout(SSE_IDLE_TIMEOUT_SECONDS, TimeUnit.SECONDS)
            .build()

    /**
     * okhttp-sse 事件源工厂单例：绑定 [provideSseOkHttpClient] 的长流客户端（官方装配姿势，
     * EventSources.createFactory；工厂自动补 `Accept: text/event-stream` 头）。消费方
     * （core:data ServerEventConsumer）只注入本工厂，不持有 OkHttpClient——通道配置收口
     * 在网络层，与 UploadClient/BackupClient 同款装配边界。
     */
    @Provides
    @Singleton
    fun provideEventSourceFactory(@SseClient okHttpClient: OkHttpClient): EventSource.Factory =
        EventSources.createFactory(okHttpClient)

    /**
     * 视频流与外挂字幕专用客户端（P6.5-4c / D-23 #4，根因 #5）：
     * - 绝不挂载 AuthInterceptor：视频与外挂字幕均走服务端 HMAC 签名直链（ADR-0002），
     *   避免无谓携带 Bearer 头，且防止签名过期返回 401/403 时误触发全局凭据清空登出；
     * - 独立持久连接池（16 槽保活 5 分钟）与并发上限（64 / 单主机 16），替换 Media3 默认无复用
     *   HttpURLConnection，并设 15s 连接 / 60s 读超时、callTimeout=0（不掐断长视频或大码率拖动）。
     */
    @Provides
    @Singleton
    @VideoStreamClient
    fun provideVideoStreamOkHttpClient(): OkHttpClient =
        OkHttpClient.Builder()
            .dispatcher(
                Dispatcher().apply {
                    maxRequests = VIDEO_STREAM_MAX_REQUESTS
                    maxRequestsPerHost = VIDEO_STREAM_MAX_REQUESTS_PER_HOST
                },
            )
            .connectionPool(
                ConnectionPool(
                    VIDEO_STREAM_CONNECTION_POOL_MAX_IDLE,
                    VIDEO_STREAM_CONNECTION_POOL_KEEP_ALIVE_MINUTES,
                    TimeUnit.MINUTES,
                ),
            )
            .connectTimeout(VIDEO_STREAM_CONNECT_TIMEOUT_SECONDS, TimeUnit.SECONDS)
            .readTimeout(VIDEO_STREAM_READ_TIMEOUT_SECONDS, TimeUnit.SECONDS)
            .callTimeout(CALL_TIMEOUT_DISABLED, TimeUnit.MILLISECONDS)
            .build()

    /** DataStore 单例：IO 专用作用域（DataStore 内部磁盘读写全挂它，NIA 同款装配）。 */
    @Provides
    @Singleton
    fun provideServerConfigDataStore(
        @ApplicationContext context: Context,
    ): DataStore<Preferences> = PreferenceDataStoreFactory.create(
        scope = CoroutineScope(Dispatchers.IO + SupervisorJob()),
    ) {
        context.preferencesDataStoreFile(DATASTORE_FILE_NAME)
    }

    /** ServerConfig 持久化文件名（`server_config.preferences_pb` 落在 App 数据目录）。 */
    private const val DATASTORE_FILE_NAME = "server_config"

    /**
     * API 全局并发与连接池上限（P5-6 / D-20 第 5 条）：
     * OkHttp 默认单主机仅允许 5 条并发请求、空闲连接池仅 5 槽；内网切网/快滑详情并发拉邻位详情 + 列表分页 +
     * 后台上传/SSE 共用此 Dispatcher 与 ConnectionPool 时易触发单主机 5 并发排队，提升至 16/64 与 16 槽保活 5 分钟。
     */
    private const val API_MAX_REQUESTS = 64
    private const val API_MAX_REQUESTS_PER_HOST = 16
    private const val API_CONNECTION_POOL_MAX_IDLE = 16
    private const val API_CONNECTION_POOL_KEEP_ALIVE_MINUTES = 5L

    /** 连接超时（秒）：NAS/局域网场景，10s（OkHttp 默认值）足够覆盖最慢的握手，不再放大。 */
    private const val CONNECT_TIMEOUT_SECONDS = 10L

    /** 读超时（秒）：覆盖登录/探活这类小响应足够；大流量通道单独设置（上传走 UploadClient 客户端、缩略图走 CoilModule）。 */
    private const val READ_TIMEOUT_SECONDS = 10L

    /** 服务端 DefaultHeartbeat=15s 的四个周期；注释心跳也会重置底层读空闲计时。 */
    private const val SSE_IDLE_TIMEOUT_SECONDS = 60L

    /** 写超时（秒）：与读对称。 */
    private const val WRITE_TIMEOUT_SECONDS = 10L

    /** 上传读超时（秒）：等的是「请求体发完→服务端落盘+建库行」这段无数据回传的窗口，60s 给足（见 provideUploadOkHttpClient 注释）。 */
    private const val UPLOAD_READ_TIMEOUT_SECONDS = 60L

    /** 备份读超时（秒）：导入是服务端同步长处理（逐条幂等合并，6341 资产手机端分钟级）、导出大库同为长响应，10s 必超时——300s 给足（见 provideBackupOkHttpClient 注释）。 */
    private const val BACKUP_READ_TIMEOUT_SECONDS = 300L

    /** 总时限禁用值（毫秒）：OkHttp 语义 callTimeout=0 =「不设总时限」，时长只由读/写超时管。上传/备份两条长通道共用（卫生约束 5：0 在此并非自明值，CoilModule NETWORK_CALL_TIMEOUT_DISABLED 同款口径）。 */
    private const val CALL_TIMEOUT_DISABLED = 0L

    /** 匿名实例探针连接/读/写/总超时（秒）：短超时保证主/备无感切网不拖慢业务首屏与切网切换。 */
    private const val PROBE_CONNECT_TIMEOUT_SECONDS = 3L
    private const val PROBE_READ_TIMEOUT_SECONDS = 3L
    private const val PROBE_WRITE_TIMEOUT_SECONDS = 3L
    private const val PROBE_CALL_TIMEOUT_SECONDS = 4L

    /** 视频流专用客户端并发、连接池与超时参数（P6.5-4c：长流不设 callTimeout 总时限）。 */
    private const val VIDEO_STREAM_MAX_REQUESTS = 64
    private const val VIDEO_STREAM_MAX_REQUESTS_PER_HOST = 16
    private const val VIDEO_STREAM_CONNECTION_POOL_MAX_IDLE = 16
    private const val VIDEO_STREAM_CONNECTION_POOL_KEEP_ALIVE_MINUTES = 5L
    private const val VIDEO_STREAM_CONNECT_TIMEOUT_SECONDS = 15L
    private const val VIDEO_STREAM_READ_TIMEOUT_SECONDS = 60L
}
