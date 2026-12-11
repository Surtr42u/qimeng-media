# android/ — Android 纯客户端开发入口（Compose · ADR-0014）

> 全局规则见 [AGENTS](../AGENTS.md)，跨端交互规范见 [GUIDE_UI](../docs/GUIDE_UI.md)，视觉背景对比记录见 [ANDROID_UI_TASKBOOK](../docs/ANDROID_UI_TASKBOOK.md)。本文只维护 **Android 模块与代码地图、薄客户端纪律与本端独有工程契约**。

## 1. 模块与代码地图（改什么 → 开哪个文件）

架构为 Now in Android 多模块单向依赖（`:app` → `:feature:*` → `:core:*`），`feature` 生产源码严禁直接引用生成 SDK `media.qimeng.sdk`（由 `:app` 单测 `FeatureSdkIsolationTest` 强制）。

| 功能域 | 模块 | 核心源码入口 |
|---|---|---|
| 启动与导航装配 | `:app` | [`QimengApplication.kt`](app/src/main/java/media/qimeng/app/QimengApplication.kt)、[`QimengNavHost.kt`](app/src/main/java/media/qimeng/app/navigation/QimengNavHost.kt) |
| 网络、鉴权与主备切网 | `:core:network` | [`NetworkModule.kt`](core/network/src/main/java/media/qimeng/app/core/network/di/NetworkModule.kt)、[`DataStoreServerConfigDataSource.kt`](core/network/src/main/java/media/qimeng/app/core/network/DataStoreServerConfigDataSource.kt)、`ServerEndpointSelector`、`LanServerDiscovery` |
| Coil 双池缓存、预取、SSE 与事件 | `:core:data` | [`CoilModule.kt`](core/data/src/main/java/media/qimeng/app/core/data/di/CoilModule.kt)、[`SplitDiskCache.kt`](core/data/src/main/java/media/qimeng/app/core/data/coil/SplitDiskCache.kt)、[`ThumbnailPrefetcher.kt`](core/data/src/main/java/media/qimeng/app/core/data/prefetch/ThumbnailPrefetcher.kt)、[`EventSyncScheduler.kt`](core/data/src/main/java/media/qimeng/app/core/data/events/EventSyncScheduler.kt)、[`ServerEventConsumer.kt`](core/data/src/main/java/media/qimeng/app/core/data/events/ServerEventConsumer.kt)、[`SdkDetailRepository.kt`](core/data/src/main/java/media/qimeng/app/core/data/repository/SdkDetailRepository.kt) |
| 上传 Worker 与归档 | `:core:data` / `:feature:upload` | [`UploadWorker.kt`](core/data/src/main/java/media/qimeng/app/core/data/upload/UploadWorker.kt)、`SdkUploadRepository`、`UploadSessionRegistry`、`InboxFileStore` |
| 共享 UI 组件与主题 | `:core:ui` / `:core:model` | [`QimengMediaGrid.kt`](core/ui/src/main/java/media/qimeng/app/core/ui/component/QimengMediaGrid.kt)、`QimengThumbnail`、`FourDimPills`、`QimengSettingsCard` |
| 首页与相册（四维筛选） | `:feature:home` / `:feature:all` | [`HomeScreen.kt`](feature/home/src/main/java/media/qimeng/app/feature/home/HomeScreen.kt)、[`HomeViewModel.kt`](feature/home/src/main/java/media/qimeng/app/feature/home/HomeViewModel.kt)、[`AllScreen.kt`](feature/all/src/main/java/media/qimeng/app/feature/all/AllScreen.kt)、[`AlbumViewModel.kt`](feature/all/src/main/java/media/qimeng/app/feature/all/AlbumViewModel.kt) |
| 搜索 | `:feature:search` | [`SearchScreen.kt`](feature/search/src/main/java/media/qimeng/app/feature/search/SearchScreen.kt) |
| 详情、原图缩放与视频播放 | `:feature:detail` | [`DetailViewModel.kt`](feature/detail/src/main/java/media/qimeng/app/feature/detail/DetailViewModel.kt)、[`ZoomableOriginalImage.kt`](feature/detail/src/main/java/media/qimeng/app/feature/detail/ZoomableOriginalImage.kt)、[`VideoStage.kt`](feature/detail/src/main/java/media/qimeng/app/feature/detail/VideoStage.kt)、[`VideoPlayerState.kt`](feature/detail/src/main/java/media/qimeng/app/feature/detail/video/VideoPlayerState.kt)、`BiliPlayerView`、`ZoomImageView`、`StatusBarLuminance`、`SubtitleFonts` |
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

> 本节忠实记录当前 `master@fe7afaae`（Phase 5 `P5-6`）实现；2026-12-11 双频实测暴露的 12 条调度/渲染瓶颈已立项至 Phase 6.5 `P6.5-4`（详见 [REFACTOR_RUNBOOK](../docs/REFACTOR_RUNBOOK.md) `D-23`），未实现前不提前改写本节。

- **双池隔离磁盘缓存**：缩略图统一落 `image_cache_nas`（启动静默清退役 `image_cache_local`，默认 `2GB`，可选 `512MB–10GB`）；原图临时盘池物理隔离在 `image_cache_original_nas`（`@OriginalImageLoader`，`OFF / 512MB–4GB`，默认 `512MB`，视频源文件绝不落盘）。两套 `ImageLoader` 共享单一 `MemoryCache`（`largeHeap` 30% / 低内存机 20%）与 `@CoilHttpClient`（`Dispatcher(64, 16 per host)`、`ConnectionPool(16, 5m)`）；稳定缓存键仅剥离 `exp`/`sig`，保留 `size`/`v`，预取 revision 同时绑定 `thumbnailVersion`。
- **现行加载与硬件位图**：详情检查内存缓存未命中时，先零流量（`networkCachePolicy(DISABLED)`）读本地 `1024px` 缩略图垫底，再升 `Size.ORIGINAL` 并经 `ZoomImageView.setUpgradedImageDrawable` 保留视口无缝替换；全局缩略图 `allowHardware(true)`（动图除外），`@OriginalImageLoader` / `ZoomableOriginalImage` / 邻位预载当前保持 `allowHardware(false)` 以兼容 `ZoomImageView` 软件层与 `StatusBarLuminance` `Bitmap.getPixel`；脱敏阶段日志写 `Log.d(QimengDetailPerf)`（禁记文件名/URL/签名）。
- **生命周期与并发**：`repeatOnLifecycle(RESUMED)` 暂停取消在途请求与动图，`CancellableCoilNetworkClient` 覆盖响应体读流取消；进详情调 `ThumbnailPrefetchThrottle.pauseForForegroundRefresh()` 让路全库预取；邻位元数据复用 60s `MediaDetailFastCache`（并发上限 3）；邻位媒体预载前 1 后 2 窗口（`PreloadConcurrencyAdvisor`：非计费 Wi-Fi 2 路 / 蜂窝 1 路，内存预算 8 MiB 压缩 / 32 MiB ARGB / 0.6 堆阈值）；Media3 `DefaultLoadControl` 起播/重缓冲 `1000ms/2000ms`、最小/最大缓冲 `15s/50s`。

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
- **SSE 与刷新**：SSE 读空闲超时 60s（4 倍服务端 15s 心跳），断线退避重连后失效缓存，保留 5 分钟 TTL 与前台恢复兜底（`OBS-1` 改进计划见 `REFACTOR_RUNBOOK` §7.2）。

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
