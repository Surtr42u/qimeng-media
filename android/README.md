# android/ — Android 纯客户端开发入口（Compose · ADR-0014）

> 全局规则见 [AGENTS](../AGENTS.md)，跨端交互规范见 [GUIDE_UI](../docs/GUIDE_UI.md)，视觉背景对比记录见 [ANDROID_UI_TASKBOOK](../docs/ANDROID_UI_TASKBOOK.md)。本文只维护 **Android 模块与代码地图、薄客户端纪律与本端独有工程契约**。

## 1. 模块与代码地图（改什么 → 开哪个文件）

架构为 Now in Android 多模块单向依赖（`:app` → `:feature:*` → `:core:*`），`feature` 生产源码严禁直接引用生成 SDK `media.qimeng.sdk`（由 `:app` 单测 `FeatureSdkIsolationTest` 强制）。

| 功能域 | 模块 | 核心源码入口 |
|---|---|---|
| 启动与导航装配 | `:app` | [`QimengApplication.kt`](app/src/main/java/media/qimeng/app/QimengApplication.kt)、[`QimengNavHost.kt`](app/src/main/java/media/qimeng/app/navigation/QimengNavHost.kt) |
| 网络、鉴权与主备切网 | `:core:network` | [`NetworkModule.kt`](core/network/src/main/java/media/qimeng/app/core/network/di/NetworkModule.kt)、[`DataStoreServerConfigDataSource.kt`](core/network/src/main/java/media/qimeng/app/core/network/DataStoreServerConfigDataSource.kt)、`ServerEndpointSelector`、`LanServerDiscovery` |
| Coil 双池缓存、自适应调度、预取、SSE、事件与诊断 | `:core:data` | [`CoilModule.kt`](core/data/src/main/java/media/qimeng/app/core/data/di/CoilModule.kt)、[`CoilMemoryPolicy.kt`](core/data/src/main/java/media/qimeng/app/core/data/coil/CoilMemoryPolicy.kt)、[`OriginalFileStore.kt`](core/data/src/main/java/media/qimeng/app/core/data/coil/OriginalFileStore.kt)、[`SplitDiskCache.kt`](core/data/src/main/java/media/qimeng/app/core/data/coil/SplitDiskCache.kt)、[`SchedulingSignals.kt`](core/data/src/main/java/media/qimeng/app/core/data/prefetch/SchedulingSignals.kt)、[`SchedulingLaneCoordinator.kt`](core/data/src/main/java/media/qimeng/app/core/data/prefetch/SchedulingLaneCoordinator.kt)、[`GridPrefetchCoordinator.kt`](core/data/src/main/java/media/qimeng/app/core/data/prefetch/GridPrefetchCoordinator.kt)、[`ThumbnailPrefetcher.kt`](core/data/src/main/java/media/qimeng/app/core/data/prefetch/ThumbnailPrefetcher.kt)、[`EventSyncScheduler.kt`](core/data/src/main/java/media/qimeng/app/core/data/events/EventSyncScheduler.kt)、[`ServerEventConsumer.kt`](core/data/src/main/java/media/qimeng/app/core/data/events/ServerEventConsumer.kt)、[`ClientLogRecorder.kt`](core/data/src/main/java/media/qimeng/app/core/data/diagnostics/ClientLogRecorder.kt)、[`SdkDetailRepository.kt`](core/data/src/main/java/media/qimeng/app/core/data/repository/SdkDetailRepository.kt) |
| 上传 Worker 与归档 | `:core:data` / `:feature:upload` | [`UploadWorker.kt`](core/data/src/main/java/media/qimeng/app/core/data/upload/UploadWorker.kt)、`SdkUploadRepository`、`UploadSessionRegistry`、`InboxFileStore` |
| 共享 UI 组件与主题 | `:core:ui` / `:core:model` | [`QimengMediaGrid.kt`](core/ui/src/main/java/media/qimeng/app/core/ui/component/QimengMediaGrid.kt)、[`GridPrefetchPort.kt`](core/ui/src/main/java/media/qimeng/app/core/ui/component/GridPrefetchPort.kt)、`QimengThumbnail`、`FourDimPills`、`QimengSettingsCard` |
| 首页与相册（四维筛选） | `:feature:home` / `:feature:all` | [`HomeScreen.kt`](feature/home/src/main/java/media/qimeng/app/feature/home/HomeScreen.kt)、[`HomeViewModel.kt`](feature/home/src/main/java/media/qimeng/app/feature/home/HomeViewModel.kt)、[`AllScreen.kt`](feature/all/src/main/java/media/qimeng/app/feature/all/AllScreen.kt)、[`AlbumViewModel.kt`](feature/all/src/main/java/media/qimeng/app/feature/all/AlbumViewModel.kt) |
| 搜索 | `:feature:search` | [`SearchScreen.kt`](feature/search/src/main/java/media/qimeng/app/feature/search/SearchScreen.kt) |
| 详情、原图缩放与视频播放 | `:feature:detail` | [`DetailViewModel.kt`](feature/detail/src/main/java/media/qimeng/app/feature/detail/DetailViewModel.kt)、[`ZoomableOriginalImage.kt`](feature/detail/src/main/java/media/qimeng/app/feature/detail/ZoomableOriginalImage.kt)、[`TileViewportPlanner.kt`](feature/detail/src/main/java/media/qimeng/app/feature/detail/image/TileViewportPlanner.kt)、[`TiledOriginalImageController.kt`](feature/detail/src/main/java/media/qimeng/app/feature/detail/image/TiledOriginalImageController.kt)、[`VideoStage.kt`](feature/detail/src/main/java/media/qimeng/app/feature/detail/VideoStage.kt)、[`VideoPlayerPool.kt`](feature/detail/src/main/java/media/qimeng/app/feature/detail/video/VideoPlayerPool.kt)、[`AdaptiveVideoLoadControl.kt`](feature/detail/src/main/java/media/qimeng/app/feature/detail/video/AdaptiveVideoLoadControl.kt)、[`OkHttpStreamDataSource.kt`](feature/detail/src/main/java/media/qimeng/app/feature/detail/video/OkHttpStreamDataSource.kt)、[`VideoPlayerState.kt`](feature/detail/src/main/java/media/qimeng/app/feature/detail/video/VideoPlayerState.kt)、`BiliPlayerView`、`ZoomImageView`、`StatusBarLuminance`、`SubtitleFonts` |
| 收藏/历史/作者/统计/管理/设置/登录 | `:feature:favorite` / `history` / `author` / `stats` / `manage` / `settings` / `login` | 各自模块 `Screen` + `ViewModel`（详见对应 `feature/` 目录） |

---

## 2. 技术栈与纯客户端边界

- **技术栈**：Kotlin + Jetpack Compose (M3) + Hilt + Coroutine/Flow + Navigation Compose + Coil 3 + Media3/ExoPlayer + Room（客户端离线事件队列，非业务数据源）+ DataStore + WorkManager + 生成 SDK `media.qimeng.sdk`（`minSdk 26`，`namespace media.qimeng.app`）。
- **纯客户端收口（Phase 1）**：Android 仅连接 PC/NAS 服务端，不复制推荐/统计/筛选/匹配算法；原内嵌 Go 服务（`embedded/`、`18430` 回环、`jniLibs`/`ffmpeg`）、`DeviceApply*`、跨端备份、充电扫描与双端词表同步均已退役。保留 `MANAGE_EXTERNAL_STORAGE` 专用于「上传归档文件夹」；媒体扫描完全由服务端执行（见 [服务端扫描说明](../server/README.md#媒体库后台扫描)）。
- **外观与键盘基线**：日间页底 `#F1F2F4` / 卡面 `#FFFFFF`（SoftDaylight 轻影），深色 `#141414` / `#242424`（无渐变高光）；`MainActivity` 显式 `adjustResize` 接管 IME insets 防标题被顶入状态栏。
- **视频外挂字幕**：`VideoPlayerState` 将 `AssetDetail.subtitles` 装配为 `MediaItem.SubtitleConfiguration`（ass/ssa→`TEXT_SSA`、srt→`APPLICATION_SUBRIP`、vtt→`TEXT_VTT`，直用签名 URL 与服务端 `label`/`isDefault`）；视频尺寸回调且离开 IDLE 前先 `INVISIBLE` 隐藏 `SubtitleView` 防首帧字号放大 3~4 倍；`SubtitleFonts.kt` 经 `Typeface.CustomFallbackBuilder`（API 29+）配置拉丁→Liberation、汉字→Noto 备用链（见 [FONTS](../docs/FONTS.md)）。
- **角色消歧（D-12）**：`SdkMappers.toFacetOption` 透传 `sourceName`，`FourDimPills` 与 `AlbumFilter.resolvedSourceParam` 统一驱动相册/收藏/历史/作者集合四页的 `角色 (出处)` 消歧与查询联动。

---

## 详情原图加载与预取

> 本节记录自适应调度底座（Phase 6.5 `P6.5-4a`）、原图 1:1 无损渲染管线（`P6.5-4b`）与视频单实例复用池及字节封顶缓冲（`P6.5-4c`），完整架构裁决见 [REFACTOR_RUNBOOK](../docs/REFACTOR_RUNBOOK.md) `D-23`。

- **自适应信号中心与四级抢占通道（`P6.5-4a`）**：[`SchedulingSignals`](core/data/src/main/java/media/qimeng/app/core/data/prefetch/SchedulingSignals.kt) 维护线程安全 EWMA 实测带宽估算（`recordTransfer`/`estimatedTransferSeconds` 分档 `SLOW / MEDIUM / FAST`）、`onTrimMemory` + JVM/Native 双堆水位分级（`NORMAL / MODERATE / CRITICAL`）与作用域化交互态（`VIDEO_PLAYING > DETAIL_IMAGE > FLINGING > BROWSING > IDLE`）；[`SchedulingLaneCoordinator`](core/data/src/main/java/media/qimeng/app/core/data/prefetch/SchedulingLaneCoordinator.kt) 裁决 `Lane P0`（当前屏原图/视频点播）>`P1`（邻位预热）>`P2`（网格邻位盘预热）>`P3`（全库后台预热）：`P0` 或 `VIDEO_PLAYING` 活跃时自动挂起 `P2`/`P3` 并使 `P1` 让路或降级；`PreloadConcurrencyAdvisor` 保持旧接口并由信号动态驱动 `1..3` 路并发。
- **双池隔离磁盘缓存与内存池封顶修剪（`P5-6` + `P6.5-4b`）**：缩略图统一落 `image_cache_nas`（启动静默清退役 `image_cache_local`，默认 `2GB`，可选 `512MB–10GB`）；原图临时盘池物理隔离在 `image_cache_original_nas`（`@OriginalImageLoader` 与 [`OriginalFileStore`](core/data/src/main/java/media/qimeng/app/core/data/coil/OriginalFileStore.kt)，`OFF / 512MB–4GB`，默认 `512MB`，视频源文件绝不落盘；`OFF` 档走 `image_original_ephemeral/` 单页即用即删临时文件并在启动时清扫残留）。两套 `ImageLoader` 共享 `@CoilHttpClient`（`Dispatcher(64, 16 per host)`、`ConnectionPool(16, 5m)`，Coil 派生客户端挂载 `TransferMetricsInterceptor` 向 `SchedulingSignals.recordTransfer` 汇报吞吐）与封顶 `MemoryCache`（[`CoilMemoryPolicy`](core/data/src/main/java/media/qimeng/app/core/data/coil/CoilMemoryPolicy.kt)：正常设备按堆 20% 封顶 `≤ 128 MiB`，低内存设备按 15% 封顶 `≤ 64 MiB`，并在 `applicationContext` 注册 `ComponentCallbacks2` 分级响应 `onTrimMemory`：中压减半 `trimToSize(maxSize / 2)`、临界与 `UI_HIDDEN` 清空 `clear()`）。稳定缓存键仅剥离 `exp`/`sig`，保留 `size`/`v`，预取 revision 同时绑定 `thumbnailVersion`。
- **原图 1:1 零让步渲染管线与去除缩略图占位（`P6.5-4b` / `D-23` #1/#2）**：
  - 所有原图加载与邻位预载请求显式设置 `.size(Size.ORIGINAL)` 与 `.maxBitmapSize(Size.ORIGINAL)`，彻底覆盖 Coil 3 默认 `4096` 静默缩图；
  - `StatusBarLuminance` 顶部 `48×16` 取色解耦至已缓存缩略图 `48×48` 轻量软解（`networkCachePolicy(DISABLED)`）或超大图轻量适配底图/小缩样，`@OriginalImageLoader` 与 `≤ 4096px` 静态原图全部恢复 `allowHardware(true)` GPU 硬件位图直出；
  - `> 4096px` 静态超大图（服务端缺宽高时先落本地以 `inJustDecodeBounds` 探测真尺寸后分流）经 `OriginalFileStore` 持可关闭 `OriginalFileLease`（防 LRU 驱逐），由 [`TiledOriginalImageController`](feature/detail/src/main/java/media/qimeng/app/feature/detail/image/TiledOriginalImageController.kt) 先解屏幕适配底图（长边 `≤ 2048px`）即刻上屏，缩放/拖动按 [`TileViewportPlanner`](feature/detail/src/main/java/media/qimeng/app/feature/detail/image/TileViewportPlanner.kt) 后台解码 `inSampleSize = 1` 真 1:1 原始像素瓦片（每块 `≤ 1024px`，`ZoomImageView` 全程保持 `LAYER_TYPE_HARDWARE` 120 Hz GPU 渲染、瓦片 LRU 稳控 `44 MiB` 并随 `MODERATE/CRITICAL` 与离窗即时回收、支持 EXIF 方向校正、冷门格式如 AVIF 优雅降级整图解码，并动态放宽最大缩放倍率至 `max(5f, 1/baseScale × 1.5)` 上限 `16x`）；动图保持 `AnimatedImageDecoder`；
  - 详情页图片/动图加载期彻底移除 `1024px` 缩略图占位（仅视频保留缓存海报提示），改为 [`OriginalProgressGate`](feature/detail/src/main/java/media/qimeng/app/feature/detail/image/OriginalImagePipelinePolicy.kt) 延迟门控：`< 150 ms` 就绪零提示直出原图，仅 `≥ 150 ms` 居中显轻量真实进度环（有 `Content-Length` 显 `原图加载中 XX%`、解码期显解码态、无总长走不确定环）；脱敏阶段日志写 `Log.d(QimengDetailPerf)`（禁记文件名/URL/签名）；
  - 智能邻位预热（`Lane P1`）：[`DetailPreloadPolicy`](feature/detail/src/main/java/media/qimeng/app/feature/detail/DetailPreloadPolicy.kt) 融合 `MemoryPressure` 与 `SchedulingSignals.estimatedTransferSeconds(sizeBytes)` 裁决 `SKIP`（`CRITICAL` 或预计耗时 > 4s）/ `DISK_ONLY`（`> 4096px` 超大图、`MODERATE` 水位或大文件仅落 `image_cache_original_nas`，`OFF` 档跳过）/ `MEMORY_AND_DISK`（常规 `≤ 4096px` 内存+盘预热）。
- **视频单实例复用池、共享 `OkHttpDataSource` 与字节封顶自适应缓冲（`P6.5-4c` / `D-23` #4）**：
  - **海报态零 `ExoPlayer` 与全局单实例复用池**：[`VideoStage`](feature/detail/src/main/java/media/qimeng/app/feature/detail/VideoStage.kt) 经 `@EntryPoint VideoPlaybackEntryPoint` 按需懒借用 [`VideoPlayerPool`](feature/detail/src/main/java/media/qimeng/app/feature/detail/video/VideoPlayerPool.kt) 唯一 `ExoPlayer` 实例，海报态 `player == null` 零建毁；切视频只做 `stop + clearMediaItems + setMediaItem` 复用不冷销毁 `MediaCodec`，保留 G8 初始静音、同页 `exitToChromeBrowseMode()` 续播与 `VideoFullScreenOverlay` 双视图 surface 交接；离页归还池内 30s 闲置自动释放，并通过 `applicationContext.registerComponentCallbacks` 在 `onTrimMemory` 时立即释放空闲实例（不中断在播宿主）；活跃播放占位 `SchedulingLane.P0` + `InteractionState.VIDEO_PLAYING`；
  - **共享视频流 `OkHttpStreamDataSource`**：`:feature:detail` 单向依赖 `:core:network` 与锁定 `okhttp`，消费独立持久连接池 `@VideoStreamClient`（不挂 `AuthInterceptor`，防签名直链 401 误清全局会话）；[`OkHttpStreamDataSource`](feature/detail/src/main/java/media/qimeng/app/feature/detail/video/OkHttpStreamDataSource.kt) 完整支持 `Range`/206/416 并将真实吞吐分批汇报至 `SchedulingSignals.recordTransfer`；
  - **字节硬顶自适应 `LoadControl`**：[`AdaptiveVideoLoadControl`](feature/detail/src/main/java/media/qimeng/app/feature/detail/video/AdaptiveVideoLoadControl.kt) 按 `BandwidthTier` 配置 `FAST`（10s/15s、`24 MiB`）、`MEDIUM`（12s/20s、`28 MiB`）、`SLOW`（15s/30s、`32 MiB`）三档，强制 `prioritizeTimeOverSizeThresholds = false` 使 `24~32 MiB` 成为硬顶；会话内探测到非 seek 重缓冲后自动抬高缓冲下限（仍在 `≤ 32 MiB` 硬顶内）。
- **冷启与网格防风暴**：`ThumbnailPrefetcher` 冷启动延迟 `4s` 待首屏空闲再启动，经 `Lane P3` 受控动态 `1/2/4` 并发且单条用 `BlackholeDecoder.Factory()` 仅落盘不解码；[`QimengMediaGrid`](core/ui/src/main/java/media/qimeng/app/core/ui/component/QimengMediaGrid.kt) 经 [`GridPrefetchPort`](core/ui/src/main/java/media/qimeng/app/core/ui/component/GridPrefetchPort.kt) 先过 `PrefetchDiskProbe` 短路已落盘条目、仅对未落盘条目 ≤2 并发发仅落盘预热，并在高速 Fling 期间暂缓 `QimengThumbnail` 新图解码；详情主加载改 SWR（命中 60s `MediaDetailFastCache` 瞬开舞台、后台静默刷新，失败不打断浏览），`PUT /progress` 成功原地更新 `lastPositionSeconds` 并由 `ProgressThrottlePolicy` 对未变位置去重，已移除退役 `/timeline-tags` 请求；`AlbumViewModel.loadFacets()` 按 `FacetsQuery` 去重单飞合并。

---

## 维护定位

- **取消与代际**：首页/搜索经 `core:data/util/runSuspendCatching` 区分取消与业务失败；库管理显式重抛取消、列表合并一轮在途刷新、注册与扫描分步记账；所有列表与统计查询带请求代际防迟到响应覆写。
- **核心模块职责**：
  - 导航：`QimengNavHost` 持会话/常驻层状态，`Routes` 管路由编码，`TabNavigationPolicy` 管防抖/回顶；
  - 详情：`DetailViewModel` 管生命周期/批次/打点，`DetailTagEditor` 集中标签草稿与回滚，`VideoStage` 持播放器与 surface 交接，`TimelineTagDialogs` 只收位置快照；
  - 上传：`SdkUploadRepository` 负责入队，`UploadQueuePresenter` 映射 `WorkInfo` 显示态（仅存纯文件名 tag，禁存 URI/凭据）；
  - 作者 TXT：`core:data/authorimport` 读前检扩展名与大小、流上限 `1 MiB+1` 并复核实际 JSON 请求体 ≤ 1 MiB；作者管理会话头像缓存 256 条 / 16 MiB（2 并发、按服务/代次隔离）。
- **持久上传、分片续传与归档清理**：
  - 入队固化目标 `baseUrl`（不存 token，关重定向），切服拒发未发出请求；分片把手与取消状态存 DataStore，重启经 `GET` 权威 offset 续传，7 天完成凭据复用 `localId` 作 `uploadId`；首次上传以入队时间固定 `sourceMtime` 并透传至归档副本；
  - 归档一键上传在 PC/NAS 确认入库后清理本地归档副本，清理前核对范围与 `size/mtime` 并拒链接，变化或清理失败保留并提示（见 [SECURITY](../docs/SECURITY.md)）；旧 SDK `maxBytesMb=2147483647` 视为无单文件上限，仍守服务端空间/类型/暂存总预算。
- **SSE 与刷新（`OBS-1`）**：SSE 读空闲超时 60s（4 倍服务端 15s 心跳），`ServerEventConsumer` 解析 `library.changed` 的 `metadataOnly` 布尔键，`metadataOnly == true` 不触发首页/收藏列表失效；`onStreamOpened()` 区分首次/短时断线（<5m）重连与长时断线重连（≥5m 才补偿失效），5 分钟 TTL 仅在 SSE 断线/离线时作为兜底生效（SSE 在线时久看视频返回不误刷，跨端点赞/收藏/真实资产增删改照常立即刷新）。
- **行为事件队列与孤儿任务清理**：`SdkDetailRepository.reportViewEvent` 先落 `qimeng_events.db` 防丢，再由 `EventSyncScheduler` 单协程 4s 防抖合并直连出网，离场/退后台 `flushNow()` 立即冲刷；WorkManager 仅在发送失败、冷启库内仍有积压或 15 分钟周期兜底时入队；`EventSyncBootstrapper.onAppCreate()` 一次性清理历史退役 `qm-device-apply*` 孤儿任务。
- **诊断上报（`OBS-3` / `OBS-2`）**：[`ClientLogRecorder`](core/data/src/main/java/media/qimeng/app/core/data/diagnostics/ClientLogRecorder.kt) 经 [`ClientLogRedactor`](core/data/src/main/java/media/qimeng/app/core/data/diagnostics/ClientLogRedactor.kt) 脱敏并补齐 `eventId`/设备/网络/播放状态后由 [`FileClientLogStore`](core/data/src/main/java/media/qimeng/app/core/data/diagnostics/ClientLogStore.kt) 无反射落盘 `filesDir/diagnostics/client_logs.json`（500 条/512 KiB，坏 JSON 自愈）；非 400 失败 30s→60s→5m 退避及 `ON_START` 补传，400 丢坏批，204 删已发；崩溃先落盘再 ≤1.5s 补发；[`MainThreadWatchdog`](core/data/src/main/java/media/qimeng/app/core/data/diagnostics/MainThreadWatchdog.kt) 与 [`PlayerBreadcrumbTracker`](core/data/src/main/java/media/qimeng/app/core/data/diagnostics/PlayerBreadcrumbTracker.kt) 汇入卡顿与播放异常面包屑。

---

## 登录与局域网连接

- **局域网发现与地址记忆**：DataStore 记忆最近 5 个成功地址（去重、新到旧，不存密码）。登录页先探记忆地址，再广播 IPv4 局域网（协议见 [服务端局域网发现](../server/README.md#局域网发现)）；冷启动等权限完成后再发包，手填/显式选择不被迟到发现覆盖，发现仅填登录候选、绝不自动登录或切服。
- **LAN ↔ Tailscale 主/备无感自动切网（Phase 3 `D-07`）**：
  - **严格白名单**：`DataStoreServerConfigDataSource` 持久化 `primary_server_url`、`fallback_server_url` 与当前会话 `bound_instance_id`（登出/401/换新实例清除），自动切网仅在已保存主/备间发生，绝不用 UDP 发现切已登录态；
  - **蜂窝跳私网**：`ServerEndpointSelector` + `NetworkTransportProbe` 在纯蜂窝（含蜂窝叠加 Tailscale）下识别私网主地址（排除 Tailscale CGNAT `100.64.0.0/10` / `fd7a:115c:a1e0::/48` 与 `*.ts.net`）直接切备用，回 Wi-Fi/以太网自动切回主地址；
  - **两步零泄露校验**：先用独立 `@AnonymousProbeClient`（零 Auth、禁重定向、8 KiB 上限）匿名 `GET /api/v1/instance` 校验 `instanceId == boundInstanceId`（不匹配即中止、零发 Token），匹配后再 `POST /api/v1/auth/verify` 验证会话方原子更新活跃地址（并发单飞 + 失败冷却，401/403 永不触发切服）；
  - **无感续接**：切址后 API、Coil 缓存（已剥 origin）、SSE、离线事件队列与同 `targetInstanceId` 上传队列自动续接。

---

## 构建与设备验证

版本读取 `server/internal/buildinfo/version.txt`，安装序号读取 `android-version-code.txt`（发布递增）；云端出包见 [build-apk.yml](../.github/workflows/build-apk.yml)，模拟器流程见 [emulator-verify](../deploy/emulator-verify/README.md)。**必须显式指定 `qimeng_api35` AVD 或用户授权真机，严禁操作雷电 `emulator-5554`**；当前装机与验证边界见 [HANDOVER](../docs/HANDOVER.md)。
