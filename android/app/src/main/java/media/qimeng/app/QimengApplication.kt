package media.qimeng.app

import android.app.Application
import androidx.hilt.work.HiltWorkerFactory
import androidx.work.Configuration
import coil3.ImageLoader
import coil3.PlatformContext
import coil3.SingletonImageLoader
import dagger.hilt.android.HiltAndroidApp
import javax.inject.Inject
import kotlinx.coroutines.flow.Flow
import kotlinx.coroutines.launch
import media.qimeng.app.core.data.diagnostics.DiagnosticBundleManager
import media.qimeng.app.core.data.diagnostics.DiagnosticsBootstrapper
import media.qimeng.app.core.data.diagnostics.FrameJankTracker
import media.qimeng.app.core.data.events.EventSyncBootstrapper
import media.qimeng.app.core.data.events.ServerEventConsumer
import media.qimeng.app.core.data.prefetch.GridPrefetchCoordinator
import media.qimeng.app.core.data.prefetch.SchedulingSignals
import media.qimeng.app.core.data.prefetch.ThumbnailPrefetcher
import media.qimeng.app.core.network.ServerFailoverCoordinator
import media.qimeng.app.core.ui.component.GridPrefetchPort
import media.qimeng.app.core.ui.component.GridPrefetchPortProvider

/**
 * Hilt 应用入口：全 App 依赖注入的根（ADR-0014：新依赖一律走 Hilt，禁手写单例容器）。
 *
 * Coil 3 单例 ImageLoader（M4-6 起）：装配全部收敛到 :core:data 的 CoilModule
 * （磁盘缓存 LRU 档位 + GIF 解码器 + 内存缓存），此处只实现官方的
 * SingletonImageLoader.Factory 回调把 Hilt 单例接给 Coil——保证全 App 唯一实例，
 * 设置页的档位/清空操作与本处是同一个 ImageLoader。
 *
 * WorkManager 自定义初始化（M4-5 上传队列）：Application 实现 Configuration.Provider
 * 注入 HiltWorkerFactory（@HiltWorker 官方姿势）；默认初始化器已在 manifest 用 merge rule 移除。
 *
 * 行为上报离线队列（M4-4）：onCreate 一次接好补传三通道中的②③——周期兜底注册 +
 * ProcessLifecycleOwner ON_START（启动进前台/回前台即补传），接线细节在 EventSyncBootstrapper。
 *
 * 客户端异常上报（2026-09-18）：onCreate 挂 DiagnosticsBootstrapper——全局未捕获异常
 * 上报 + 回前台补发（POST /api/v1/client-logs，Web 端 lib/client-logs.ts 同款策略），
 * Coil 图片加载错误在 CoilModule 经 CoilErrorLogListener 汇入同一通道。
 *
 * 缩略图预取（2026-09-18）：onCreate 构造 ThumbnailPrefetcher 挂上登录态观察——
 * 登录后自动把全库缩略图预取进 Coil 磁盘缓存（逻辑全在 :core:data prefetch 包）。
 *
 * 服务端 SSE 事件消费（ADR-0029，2026-10-01）：onCreate 构造 ServerEventConsumer 挂
 * 登录态观察——登录即连 GET /api/v1/events、断线退避重连，favorite/like/library 三类
 * 变更事件汇入 DataFreshnessSignal 供收藏/点赞跳过门收敛（逻辑全在 :core:data events 包）。
 */
@HiltAndroidApp
class QimengApplication :
    Application(),
    Configuration.Provider,
    SingletonImageLoader.Factory,
    GridPrefetchPortProvider {

    @Inject
    lateinit var workerFactory: HiltWorkerFactory

    @Inject
    lateinit var imageLoader: ImageLoader

    @Inject
    lateinit var eventSyncBootstrapper: EventSyncBootstrapper

    /** 客户端异常上报接线（2026-09-18）：构造即挂全局崩溃处理器 + 回前台补传 */
    @Inject
    lateinit var diagnosticsBootstrapper: DiagnosticsBootstrapper

    /** 自动诊断包管理器与窗口帧卡顿监测（`BL-DIAG-1`） */
    @Inject
    lateinit var diagnosticBundleManager: DiagnosticBundleManager

    @Inject
    lateinit var frameJankTracker: FrameJankTracker

    /** 缩略图预取器（2026-09-18）：此处唯一作用是进程启动即构造，让登录态观察挂上电 */
    @Inject
    lateinit var thumbnailPrefetcher: ThumbnailPrefetcher

    /** SSE 事件消费接线（ADR-0029）：进程启动即构造，登录态变化驱动长连/断开 */
    @Inject
    lateinit var serverEventConsumer: ServerEventConsumer

    /** 主/备地址无感切网协调器（Phase 3 D-07）：监听网络切换与老会话实例身份绑定 */
    @Inject
    lateinit var serverFailoverCoordinator: ServerFailoverCoordinator

    /** 自适应调度信号中心与网格预热协调器（Phase 6.5 P6.5-4a） */
    @Inject
    lateinit var schedulingSignals: SchedulingSignals

    @Inject
    lateinit var gridPrefetchCoordinator: GridPrefetchCoordinator

    @Inject
    lateinit var diskCache: dagger.Lazy<coil3.disk.DiskCache>

    @Inject
    lateinit var originalDiskCacheHolder: dagger.Lazy<media.qimeng.app.core.data.di.OriginalDiskCacheHolder>

    @Inject
    @media.qimeng.app.core.network.di.ApplicationScope
    lateinit var appScope: kotlinx.coroutines.CoroutineScope

    override val gridPrefetchPort: GridPrefetchPort by lazy {
        object : GridPrefetchPort {
            override fun isThumbnailDiskCached(url: String): Boolean =
                gridPrefetchCoordinator.isThumbnailDiskCached(url)

            override fun observeGridPrefetchPaused(): Flow<Boolean> =
                gridPrefetchCoordinator.observeGridPrefetchPaused()

            override fun onFlingStateChanged(sourceKey: String, flinging: Boolean) {
                gridPrefetchCoordinator.onFlingStateChanged(sourceKey, flinging)
            }

            override fun beginGridPrefetch(): AutoCloseable =
                gridPrefetchCoordinator.beginGridPrefetch()
        }
    }

    override val workManagerConfiguration: Configuration
        get() = Configuration.Builder()
            .setWorkerFactory(workerFactory)
            .build()

    override fun onCreate() {
        super.onCreate()
        appScope.launch(kotlinx.coroutines.Dispatchers.IO) {
            runCatching { diskCache.get() }
            runCatching { originalDiskCacheHolder.get() }
        }
        serverFailoverCoordinator.onAppCreate()
        eventSyncBootstrapper.onAppCreate()
        diagnosticsBootstrapper.onAppCreate()
        registerActivityLifecycleCallbacks(frameJankTracker)
        thumbnailPrefetcher.onAppCreate()
        serverEventConsumer.onAppCreate()
    }

    override fun onTrimMemory(level: Int) {
        super.onTrimMemory(level)
        if (::schedulingSignals.isInitialized) {
            schedulingSignals.onTrimMemory(level)
        }
        if (::diagnosticBundleManager.isInitialized) {
            diagnosticBundleManager.onTrimMemory(level)
        }
    }

    override fun newImageLoader(context: PlatformContext): ImageLoader = imageLoader
}
