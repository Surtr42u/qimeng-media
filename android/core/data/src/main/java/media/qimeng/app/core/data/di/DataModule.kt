package media.qimeng.app.core.data.di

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
import kotlinx.coroutines.CoroutineDispatcher
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.SupervisorJob
import media.qimeng.app.core.data.repository.AuthorRepository
import media.qimeng.app.core.data.repository.AppearancePrefsRepository
import media.qimeng.app.core.data.repository.DataStoreAppearancePrefsRepository
import media.qimeng.app.core.data.repository.DataStoreGridPrefsRepository
import media.qimeng.app.core.data.repository.DataStoreSearchHistoryRepository
import media.qimeng.app.core.data.repository.DetailRepository
import media.qimeng.app.core.data.repository.GridPrefsRepository
import media.qimeng.app.core.data.repository.HistoryRepository
import media.qimeng.app.core.data.repository.LibraryRepository
import media.qimeng.app.core.data.repository.LibraryRevisionRepository
import media.qimeng.app.core.data.repository.MediaRepository
import media.qimeng.app.core.data.repository.SdkAuthorRepository
import media.qimeng.app.core.data.repository.SdkDetailRepository
import media.qimeng.app.core.data.repository.SdkHistoryRepository
import media.qimeng.app.core.data.repository.SdkLibraryRepository
import media.qimeng.app.core.data.repository.SdkLibraryRevisionRepository
import media.qimeng.app.core.data.repository.SdkMediaRepository
import media.qimeng.app.core.data.repository.SearchHistoryRepository
import media.qimeng.app.core.data.repository.AssetOrigUrlResolver
import javax.inject.Qualifier
import javax.inject.Singleton

/** :core:data 接口绑定（Now in Android 范式：调用方依赖接口，实现在此收口）。 */
@Module
@InstallIn(SingletonComponent::class)
interface DataModule {

    @Binds
    fun bindLanServerDiscovery(impl: media.qimeng.app.core.data.repository.UdpLanServerDiscovery): media.qimeng.app.core.data.repository.LanServerDiscovery

    @Binds
    @Singleton
    fun bindAuthRepository(impl: media.qimeng.app.core.data.repository.AuthRepositoryImpl): media.qimeng.app.core.data.repository.AuthRepository

    @Binds
    @Singleton
    fun bindMediaRepository(impl: SdkMediaRepository): MediaRepository

    @Binds
    @Singleton
    fun bindHistoryRepository(impl: SdkHistoryRepository): HistoryRepository

    @Binds
    @Singleton
    fun bindAuthorRepository(impl: SdkAuthorRepository): AuthorRepository

    @Binds
    @Singleton
    fun bindDetailRepository(impl: SdkDetailRepository): DetailRepository

    @Binds
    @Singleton
    fun bindAssetOrigUrlResolver(
        impl: media.qimeng.app.core.data.repository.CachingAssetOrigUrlResolver,
    ): AssetOrigUrlResolver

    @Binds
    @Singleton
    fun bindSearchHistoryRepository(impl: DataStoreSearchHistoryRepository): SearchHistoryRepository

    @Binds
    @Singleton
    fun bindGridPrefsRepository(impl: DataStoreGridPrefsRepository): GridPrefsRepository

    // 外观偏好（2026-10-03 悬浮玻璃坞批）：外观模式/底栏材质两项手动开关的持久化数据面
    @Binds
    @Singleton
    fun bindAppearancePrefsRepository(
        impl: DataStoreAppearancePrefsRepository,
    ): AppearancePrefsRepository

    @Binds
    @Singleton
    fun bindUploadRepository(impl: media.qimeng.app.core.data.repository.SdkUploadRepository): media.qimeng.app.core.data.repository.UploadRepository

    // 上传暂存仓（2026-09-25 暂存区重做）：暂存条目/批次配置/收件箱路径持久化 + 收件箱
    // File 侧操作（扫描/失效探测/归档）的单一数据端口
    @Binds
    @Singleton
    fun bindStagingRepository(impl: media.qimeng.app.core.data.repository.DataStoreStagingRepository): media.qimeng.app.core.data.repository.StagingRepository

    // U10-6：媒体库管理（库列表/注册/删除/重扫/启停），我的页「数据管理」合并入口的数据面
    @Binds
    @Singleton
    fun bindLibraryRepository(impl: SdkLibraryRepository): LibraryRepository

    // 库修订号单值端口（2026-09-30 预取 revision 跳过批）：GET /library/revision，
    // 失败降级 null 的约定收口在实现内（预取跳过判定的取数面）
    @Binds
    @Singleton
    fun bindLibraryRevisionRepository(impl: SdkLibraryRevisionRepository): LibraryRevisionRepository

    // 词表维护：数据管理 hub「词表维护」子页的数据面，直连当前远端服务端 /sources/custom-groups
    @Binds
    @Singleton
    fun bindVocabularyEditRepository(
        impl: media.qimeng.app.core.data.repository.VocabularyEditRepositoryImpl,
    ): media.qimeng.app.core.data.repository.VocabularyEditRepository

    @Binds
    @Singleton
    fun bindStatsRepository(impl: media.qimeng.app.core.data.repository.SdkStatsRepository): media.qimeng.app.core.data.repository.StatsRepository

    @Binds
    @Singleton
    fun bindRecommendPrefsRepository(impl: media.qimeng.app.core.data.repository.SdkRecommendPrefsRepository): media.qimeng.app.core.data.repository.RecommendPrefsRepository

    @Binds
    @Singleton
    fun bindSystemInfoRepository(impl: media.qimeng.app.core.data.repository.SdkSystemInfoRepository): media.qimeng.app.core.data.repository.SystemInfoRepository

    @Binds
    @Singleton
    fun bindDiskCachePrefsRepository(impl: media.qimeng.app.core.data.repository.DataStoreDiskCachePrefsRepository): media.qimeng.app.core.data.repository.DiskCachePrefsRepository

    @Binds
    @Singleton
    fun bindOriginalDiskCachePrefsRepository(impl: media.qimeng.app.core.data.repository.DataStoreOriginalDiskCachePrefsRepository): media.qimeng.app.core.data.repository.OriginalDiskCachePrefsRepository

    @Binds
    @Singleton
    fun bindCoilCacheManager(impl: media.qimeng.app.core.data.di.RealCoilCacheManager): media.qimeng.app.core.data.repository.CoilCacheManager

    @Binds
    @Singleton
    fun bindOriginalCoilCacheManager(impl: media.qimeng.app.core.data.di.RealOriginalCoilCacheManager): media.qimeng.app.core.data.repository.OriginalCoilCacheManager

    @Binds
    @Singleton
    fun bindOriginalImageLoaderAccess(impl: media.qimeng.app.core.data.di.RealOriginalImageLoaderAccess): media.qimeng.app.core.data.coil.OriginalImageLoaderAccess

    @Binds
    @Singleton
    fun bindPreloadConcurrencyAdvisor(impl: media.qimeng.app.core.data.prefetch.RealPreloadConcurrencyAdvisor): media.qimeng.app.core.data.prefetch.PreloadConcurrencyAdvisor

    @Binds
    @Singleton
    fun bindThumbnailProgressRepository(impl: media.qimeng.app.core.data.repository.SdkThumbnailProgressRepository): media.qimeng.app.core.data.repository.ThumbnailProgressRepository

    // 预取状态只读面（批S4 2026-09-19：预取为纯默认自动行为、手动按钮删除，外界只读状态）
    @Binds
    @Singleton
    fun bindThumbnailPrefetchMonitor(impl: media.qimeng.app.core.data.prefetch.ThumbnailPrefetcher): media.qimeng.app.core.data.prefetch.ThumbnailPrefetchMonitor

    // 预取避让面（问题B 2026-09-28）：列表 VM 下拉刷新时让预取暂停抢带宽，窄接口防误用控制柄
    @Binds
    @Singleton
    fun bindThumbnailPrefetchThrottle(impl: media.qimeng.app.core.data.prefetch.ThumbnailPrefetcher): media.qimeng.app.core.data.prefetch.ThumbnailPrefetchThrottle

    // 预取修订号持久仓（2026-09-30 revision 跳过批；P1 返工起接口化——缓存页清池失效接线也依赖）
    @Binds
    @Singleton
    fun bindPrefetchRevisionStore(impl: media.qimeng.app.core.data.prefetch.DataStorePrefetchRevisionStore): media.qimeng.app.core.data.prefetch.PrefetchRevisionStore
}

/** 客户端本地偏好 DataStore 限定符（与 :core:network 的 server_config DataStore 区分绑定） */
@Qualifier
@Retention(AnnotationRetention.RUNTIME)
annotation class ClientPrefsDataStore

/** IO 调度器限定符（ViewModel 注入用——可测性：测试传测试调度器，不在产品代码硬引用 Dispatchers.IO） */
@Qualifier
@Retention(AnnotationRetention.RUNTIME)
annotation class IoDispatcher

/** 客户端本地偏好 DataStore（搜索历史/网格列数；与 server_config 分文件——语义域不同） */
@Module
@InstallIn(SingletonComponent::class)
object ClientPrefsModule {

    @Provides
    @Singleton
    @ClientPrefsDataStore
    fun provideClientPrefsDataStore(
        @ApplicationContext context: Context,
    ): DataStore<Preferences> = PreferenceDataStoreFactory.create(
        scope = CoroutineScope(Dispatchers.IO + SupervisorJob()),
    ) {
        context.preferencesDataStoreFile(CLIENT_PREFS_FILE_NAME)
    }

    @Provides
    @IoDispatcher
    fun provideIoDispatcher(): CoroutineDispatcher = Dispatchers.IO

    @Provides
    @Singleton
    fun provideLanEndpointDiscoverer(
        discovery: media.qimeng.app.core.data.repository.LanServerDiscovery,
    ): media.qimeng.app.core.network.LanEndpointDiscoverer =
        media.qimeng.app.core.network.LanEndpointDiscoverer { hints -> discovery.discover(hints) }

    /** 客户端偏好持久化文件名（client_prefs.preferences_pb） */
    private const val CLIENT_PREFS_FILE_NAME = "client_prefs"
}
