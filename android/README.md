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
| 详情、原图缩放与视频播放 | `:feature:detail` | [`DetailViewModel.kt`](feature/detail/src/main/java/media/qimeng/app/feature/detail/DetailViewModel.kt)、[`ZoomableOriginalImage.kt`](feature/detail/src/main/java/media/qimeng/app/feature/detail/ZoomableOriginalImage.kt)、[`TileViewportPlanner.kt`](feature/detail/src/main/java/media/qimeng/app/feature/detail/image/TileViewportPlanner.kt)、[`TiledOriginalImageController.kt`](feature/detail/src/main/java/media/qimeng/app/feature/detail/image/TiledOriginalImageController.kt)、[`TiledBaseBitmapCache.kt`](feature/detail/src/main/java/media/qimeng/app/feature/detail/image/TiledBaseBitmapCache.kt)、[`VideoStage.kt`](feature/detail/src/main/java/media/qimeng/app/feature/detail/VideoStage.kt)、[`VideoPlayerPool.kt`](feature/detail/src/main/java/media/qimeng/app/feature/detail/video/VideoPlayerPool.kt)、[`VideoHeadPrefetchCache.kt`](feature/detail/src/main/java/media/qimeng/app/feature/detail/video/VideoHeadPrefetchCache.kt)、[`AdaptiveVideoLoadControl.kt`](feature/detail/src/main/java/media/qimeng/app/feature/detail/video/AdaptiveVideoLoadControl.kt)、[`OkHttpStreamDataSource.kt`](feature/detail/src/main/java/media/qimeng/app/feature/detail/video/OkHttpStreamDataSource.kt)、[`VideoPlayerState.kt`](feature/detail/src/main/java/media/qimeng/app/feature/detail/video/VideoPlayerState.kt)、`BiliPlayerView`、`ZoomImageView`、`StatusBarLuminance`、`SubtitleFonts` |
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

> 本节为 Android 自适应调度（`P0`–`P3`）、**原图画质 100% 零让步 1:1 渲染（无加载圈、无 `1024px` 缩略图垫底直出）**、双池磁盘缓存隔离（严禁删除双池设置）与单实例视频复用池（`24~32 MiB` 硬顶缓冲）的唯一权威工程契约（原重构裁决 `D-23`）。

- **自适应信号中心与四级抢占通道（`P6.5-4a`）**：[`SchedulingSignals`](core/data/src/main/java/media/qimeng/app/core/data/prefetch/SchedulingSignals.kt) 维护 EWMA 带宽（`SLOW/MEDIUM/FAST`）、`onTrimMemory` + 双堆水位（`NORMAL/MODERATE/CRITICAL`）与交互态（`VIDEO_PLAYING > DETAIL_IMAGE > FLINGING > BROWSING > IDLE`）；[`SchedulingLaneCoordinator`](core/data/src/main/java/media/qimeng/app/core/data/prefetch/SchedulingLaneCoordinator.kt) 裁决 `Lane P0`>`P1`>`P2`>`P3`，`P0`/视频播放活跃时挂起 `P2`/`P3` 并使 `P1` 让路；`PreloadConcurrencyAdvisor` 动态驱动 `1..3` 路并发。
- **双池隔离磁盘缓存与内存池修剪（严禁删除双池设置）**：缩略图落 `image_cache_nas`（默认 `2GB`，可选 `512MB–10GB`）；原图盘池隔离在 `image_cache_original_nas`（`@OriginalImageLoader` 与 [`OriginalFileStore`](core/data/src/main/java/media/qimeng/app/core/data/coil/OriginalFileStore.kt)，`OFF / 512MB–4GB`，默认 `512MB`，视频不落盘；`OFF` 档走 `image_original_ephemeral/` 单页即用即删；`RealOriginalFileStore` `256 KiB` 流读、默认无进度回调零开销，开启盘缓存时按 `stableKey` 维护在途下载单飞共享表与 `200ms` 取消宽限窗，避免翻页取消邻位预载后丢弃已下载字节从零重下）。两套 `ImageLoader` 共享 `@CoilHttpClient`（`Dispatcher(64, 16 per host)`、`ConnectionPool(16, 5m)` + `TransferMetricsInterceptor`）与封顶 `MemoryCache`（[`CoilMemoryPolicy`](core/data/src/main/java/media/qimeng/app/core/data/coil/CoilMemoryPolicy.kt)：正常 ≤ `128 MiB`、低内存 ≤ `64 MiB`，且禁用弱引用表 `weakReferencesEnabled(false)` 防止淘汰 Hardware Bitmap 滞留 `EGL mtrack`；`onTrimMemory` 中压与 `UI_HIDDEN` 减半 `TRIM_HALF` 保热点缩略图，仅 `RUNNING_CRITICAL`/`COMPLETE`/`onLowMemory` `CLEAR`）。稳定键仅剥 `exp`/`sig`，保留 `size`/`v`。
- **原图 1:1 零让步渲染管线（`P6.5-4b` / `D-23` #1/#2）**：
  - 原图加载与邻位预载均设 `.size(Size.ORIGINAL)`、`.maxBitmapSize(Size.ORIGINAL)` 与 `.memoryCacheKey(stableKey)`，消除 Coil 3 默认 `4096` 缩图并确保邻位内存预热 100% 命中；
  - `StatusBarLuminance` 顶部取色在原图上屏后异步采样（缓存缩略图 `48×48` 软解或适配底图/小缩样，不阻塞首帧），`≤ 4096px` 静态原图走 `allowHardware(true)` GPU 直出且服务端已给精确尺寸时跳过冗余文件头探测；
  - `> 4096px` 静态超大图经 `OriginalFileStore` 持 `OriginalFileLease`，由 [`TiledOriginalImageController`](feature/detail/src/main/java/media/qimeng/app/feature/detail/image/TiledOriginalImageController.kt) 首帧仅解 `≤ 2048px` 底图即刻上屏（或双命中 [`TiledBaseBitmapCache`](feature/detail/src/main/java/media/qimeng/app/feature/detail/image/TiledBaseBitmapCache.kt) + 盘缓存 `0ms` 直出，有界 LRU 上限 2 张 / 32 MiB，非 `NORMAL` 水位及 `onTrimMemory` `TRIM_HALF`/`CLEAR` 立即清空），`BitmapRegionDecoder` 推迟至用户缩放至 `plan.sampleSize < baseLayerSampleSize` 时在后台单飞异步懒初始化并重放最新视口瓦片（不支持格式置 `decoderUnsupported` 保持底图安全展示），按 [`TileViewportPlanner`](feature/detail/src/main/java/media/qimeng/app/feature/detail/image/TileViewportPlanner.kt) 解 `inSampleSize = 1` 真 1:1 瓦片（每块 `≤ 1024px`，`LAYER_TYPE_HARDWARE` 120 Hz GPU，44 MiB LRU，支持 EXIF 与最大 `16x` 缩放）；动图走 `AnimatedImageDecoder`；
  - 详情图片/动图**原图直出、无 `1024px` 缩略图垫底、无进度圈遮挡**（加载期保持干净舞台底色，仅视频保留缓存海报提示）；脱敏日志写 `Log.d(QimengDetailPerf)`；
  - 智能邻位预热（`Lane P1`）：[`DetailPreloadPolicy`](feature/detail/src/main/java/media/qimeng/app/feature/detail/DetailPreloadPolicy.kt) 裁决 `SKIP`（`CRITICAL`、> `128 MiB` 或预计 > 4s）/ `BASE_AND_DISK`（`> 4096px` 非动图、盘缓存开启、`NORMAL` 水位、预计 `≤ 2.5s`，窗口内优先最近 `+1` 最多 1 张落盘并预解 `≤ 2048px` 底图进 `TiledBaseBitmapCache`）/ `DISK_ONLY`（其余超大图、`MODERATE`、> `16 MiB` 或 `2.5~4s` 仅落原图盘，上限 2 张）/ `MEMORY_AND_DISK`（`≤ 4096px`、`≤ 16 MiB` 且解码 `≤ 64 MiB`，覆盖 10 MB 级高清图）。
- **视频单实例复用池与字节封顶缓冲（`P6.5-4c` / `D-23` #4）**：
  - **海报态零 `ExoPlayer`、复用池与头部纯内存秒开预热**：[`VideoStage`](feature/detail/src/main/java/media/qimeng/app/feature/detail/VideoStage.kt) 懒借 [`VideoPlayerPool`](feature/detail/src/main/java/media/qimeng/app/feature/detail/video/VideoPlayerPool.kt) 唯一实例，切视频复用不毁 `MediaCodec`，离页 30s 闲置或 `onTrimMemory` 释放空闲实例；活跃播放占 `Lane P0` + `VIDEO_PLAYING`；海报态未点播时仅在 `MemoryPressure == NORMAL` + 非 `SLOW` 弱网 + 非计费网 + `Lane P1` 约束下由 [`VideoHeadPrefetchCache`](feature/detail/src/main/java/media/qimeng/app/feature/detail/video/VideoHeadPrefetchCache.kt) 纯内存单飞预读前 `2 MiB`（`Range: bytes=0-2097151`，上限 2 条 / 4 MiB，严禁落盘，离页/起播即取消，中压/临界/退后台 `onTrimMemory` 立即清空）；
  - **共享 `OkHttpStreamDataSource` 与手势跟手拖拽**：消费独立 `@VideoStreamClient`（不挂 `AuthInterceptor`），[`OkHttpStreamDataSource`](feature/detail/src/main/java/media/qimeng/app/feature/detail/video/OkHttpStreamDataSource.kt) 命中头部预热缓存时 `0ms` 吐出前缀并在越界时无缝发 `Range` 续接，跳尾读 `moov` 直走 `Range`/206/416 并上报吞吐；`BiliPlayerView` 手势横滑拖拽进度时切 `SeekParameters.CLOSEST_SYNC` + `60ms` 节流 `seekTo`（UI 逐帧更新），松手/取消/`SeekBar` 释放与离场先复位 `SeekParameters.EXACT` 再精准落位；
  - **字节硬顶 `LoadControl`**：[`AdaptiveVideoLoadControl`](feature/detail/src/main/java/media/qimeng/app/feature/detail/video/AdaptiveVideoLoadControl.kt) 显式转发 Media3 `LoadControl` 全非废弃方法至 `DefaultLoadControl`（禁 Kotlin 委托遗漏 Java `default` 方法）并在 `onStopped`/`onReleased` 清理状态；三档 `24/28/32 MiB` 硬顶（`prioritizeTimeOverSizeThresholds = false`）并支持重缓冲自动升档。
- **冷启与网格防风暴**：`ThumbnailPrefetcher` 冷启延迟 `4s` 经 `Lane P3` + `BlackholeDecoder` 仅落盘；[`QimengMediaGrid`](core/ui/src/main/java/media/qimeng/app/core/ui/component/QimengMediaGrid.kt) 经 [`GridPrefetchPort`](core/ui/src/main/java/media/qimeng/app/core/ui/component/GridPrefetchPort.kt) 先 `PrefetchDiskProbe` 短路已落盘条目再 ≤2 并发仅落盘预热，高速 Fling 以 `32ms` 节流采样 + 单复用停帧恢复协程暂缓后台 `P2/P3` 预取（绝不阻断可见 `AssetCard` 出图）并在网格外层缓存共享圆角 `RoundedCornerShape`，`QimengThumbnail` 缓存 `ColorPainter` 且 `paused = false` 时零额外重组（`paused = true` 时仅 `networkCachePolicy(DISABLED)` 保缓存 0 灰块瞬出）；`QimengNavHost` 非 `HOME` 常驻 Tab 等待专属 `NavBackStackEntry` 登记后挂载以根治首点幽灵双 ViewModel 与重复首屏请求；详情主加载走 SWR，`PUT /progress` 原地更新并去重，`AlbumViewModel.loadFacets()` 同查询单飞合并。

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
- **搜索直焦输入（`BL-AND-1`）**：[`SearchScreen`](feature/search/src/main/java/media/qimeng/app/feature/search/SearchScreen.kt) 经 `shouldAutoFocusSearchEntry` 仅在无携词空白入口态首次进入（布局挂接后下一帧）自动聚焦并弹键盘，`rememberSaveable` 防详情返回重弹，携词深链不遮挡结果。
- **诊断上报与自动诊断包（`OBS-3` / `OBS-2` / `BL-DIAG-1`）**：[`ClientLogRecorder`](core/data/src/main/java/media/qimeng/app/core/data/diagnostics/ClientLogRecorder.kt) 经 [`ClientLogRedactor`](core/data/src/main/java/media/qimeng/app/core/data/diagnostics/ClientLogRedactor.kt) 脱敏并补齐 `eventId`/设备/网络/播放状态后由 [`FileClientLogStore`](core/data/src/main/java/media/qimeng/app/core/data/diagnostics/ClientLogStore.kt) 无反射落盘 `filesDir/diagnostics/client_logs.json`（500 条/512 KiB，坏 JSON 自愈）；非 400 失败 30s→60s→5m 退避及 `ON_START` 补传，400 丢坏批，204 删已发；崩溃先落盘再 ≤1.5s 补发。[`DiagnosticTimelineBuffer`](core/data/src/main/java/media/qimeng/app/core/data/diagnostics/DiagnosticTimelineBuffer.kt)（200 条脱敏滚动时间线）、[`FrameJankTracker`](core/data/src/main/java/media/qimeng/app/core/data/diagnostics/FrameJankTracker.kt)（`OnFrameMetricsAvailableListener` 10s 滑窗掉帧/冻结帧）、[`MainThreadWatchdog`](core/data/src/main/java/media/qimeng/app/core/data/diagnostics/MainThreadWatchdog.kt)、[`PlayerBreadcrumbTracker`](core/data/src/main/java/media/qimeng/app/core/data/diagnostics/PlayerBreadcrumbTracker.kt)（3s 缓冲停顿与播放异常）、[`CoilErrorLogListener`](core/data/src/main/java/media/qimeng/app/core/data/diagnostics/CoilErrorLogListener.kt)（1.5s/3s 慢图与解码失败）、[`NetworkDiagnosticInterceptor`](core/network/src/main/java/media/qimeng/app/core/network/NetworkDiagnosticInterceptor.kt)（5s 慢请求/5xx/IO 失败，跳过诊断端点防递归）与 `QimengNavHost` 路由模式变更统一汇入 [`DiagnosticBundleManager`](core/data/src/main/java/media/qimeng/app/core/data/diagnostics/DiagnosticBundleManager.kt)（冷却 5m / 指纹去重 15m / 6 包/h / 20 包/d），经 [`FileDiagnosticBundleStore`](core/data/src/main/java/media/qimeng/app/core/data/diagnostics/DiagnosticBundleStore.kt)（`filesDir/diagnostics/bundles/`，10 份 / 单包 ≤192 KiB）落盘并异步上传 `POST /api/v1/diagnostics/bundles`（崩溃同步落盘下次启动补传）。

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
