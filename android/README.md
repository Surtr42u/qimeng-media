# android/ — Android 客户端（M4 · Compose 重建路线，ADR-0014）

> 本端开发入口；全局规则按 [AGENTS](../AGENTS.md) 读取，现行交互查 [GUIDE_UI](../docs/GUIDE_UI.md)。日常任务不要求通读交接或全部 ADR；架构变化再查 ADR-0008/0014/0015。

## 技术栈（2026-09-04 二次定论，ADR-0014：先进优先，Compose 全新实现）

- Kotlin + Jetpack Compose（Material 3）+ Hilt + Coroutine/Flow + Navigation Compose
- Coil 3（签名直链：缩略图/原图）、Media3/ExoPlayer（直链播放；BiliPlayerView 手势语义 Compose 复刻或 AndroidView 桥接）
- Room（客户端缓存/事件队列，非数据源）+ DataStore（登录/配置）+ WorkManager（队列）
- make sdk 生成的 Kotlin 客户端（`media.qimeng.sdk`）；namespace `media.qimeng.app`；minSdk 26
- 架构：Now in Android 范式多模块（`:app` + `:core:model/network/data/ui` + `:feature:*`），依赖单向 feature→core

## 职责边界（薄客户端纪律）

- 列表/搜索/推荐/统计：调 API，客户端不复制任何算法——服务端 M3 已实现全部领域算法
- 图片/视频：签名直链交给 Coil / ExoPlayer，客户端不做解码管线
- 行为上报：事件本地排队，联网补传（离线不丢）
- 上传（核心功能）：系统分享接收 + 系统文件（SAF）唯一入口（2026-09-29 直传化）+ 直传/分片双通道 + 归档文件夹一键上传（2026-10-01）+ 队列进度——"手机采集端"主通道
- 本地持久化：登录/偏好配置、可设上限的媒体缓存（LRU）、离线事件队列和传输任务元数据；权威业务数据由连接的服务端维护
- SDK 隔离（2026-10-24 词表批）：feature 生产源码零 `media.qimeng.sdk` 引用（`:app` 单测 FeatureSdkIsolationTest 扫描强制）；编辑域模型（词表 `core:model` 的 EditableVocabulary 族）在 `:core:data` 边缘与生成 SDK 双向映射（VocabularyEditMappers），页面/VM 只见端内非 null 模型
- 当前交互约束见本仓 [GUIDE_UI](../docs/GUIDE_UI.md)，旧仓规格仅历史参考；实现全部 Compose 新写（禁搬旧 Kotlin，AndroidView 桥接例外记交付清单）

## 连接架构（纯客户端，Phase 1 收口）

服务器地址只经 `ServerConfigDataSource`（M4-1）单点流转。Android 端已收口为**纯客户端轻量 APK**：原内嵌 Go 服务端（`embedded/`、18430 本机回环、`deploy/embedded/`）、设备结果包后台领取（`DeviceApply*`）、手机端跨端备份/双代维护根目录（`BackupRepository`/`AutoBackupRunner`/`Maintenance*`）、充电扫描门（`ScanCharge*`）与双端词表同步（`VocabularySync*`）均已退役。

- **Coil 双目录隔离缓存（D-04 + P5-6）**：缩略图继续收口为唯一目录 `image_cache_nas`（保留 `migrateLegacyImageCacheDir` 承接存量缓存），初始化时安全静默清理废弃的 `image_cache_local` 目录，移除 `CachePool.LOCAL` 与 `CachePoolBinder`；详情原图与原图预载使用物理隔离目录 `image_cache_original_nas`（`OriginalDiskCacheQuota`，默认 `512MB`），绝不将数千张缩略图挤出 LRU，视频源文件仍严禁落盘。
- **词表维护**：`VocabularyEditRepositoryImpl` 经 `BusinessApiFactory` 直连当前已连接服务端的 `/api/v1/sources/custom-groups` 进行词表编辑与保存。
- **上传归档权限保留**：`MANAGE_EXTERNAL_STORAGE` 仍保留用于「上传归档文件夹」（`InboxFileStore`/`StagingRepository`/`UploadWorker`）目录浏览与上传后按库名归档原件。
- **媒体扫描**：完全由所连接的 PC/NAS 服务端执行，客户端仅通过库管理页面触发扫描，不重复遍历或计算。调度与边界见 [服务端扫描说明](../server/README.md#媒体库后台扫描)。

## 详情原图加载与预取

详情图片坚持 100% 原件、`Size.ORIGINAL` 不降画质，接入独立有界原图临时 LRU 盘缓存（`image_cache_original_nas`，`@OriginalImageLoader`，关闭档运行时立即停止写盘并跳过磁盘索引创建）；视频源文件仍严禁落盘。加载链在请求原图前先检查共享 `MemoryCache`，未命中则**零额外网络流量**（`networkCachePolicy(CachePolicy.DISABLED)`）读取本地已缓存的 `1024px` 缩略图即时垫底（详情 JSON 在途期间亦同步消费 `MediaDetailFastCache` 登记的 `previewHint`），原图就绪后经 `ZoomImageView.setUpgradedImageDrawable` 保留当前缩放视口无缝替换；垫底缩略图不提前启动动图播放、不误触发 `onImageLoaded` / 状态栏取色，且原图解码/传输失败仍正常弹出错误覆盖层与重试。状态栏亮度继续从已解码原图顶部 1/3 有界采样。

精细化硬件位图（`allowHardware`）：全局缩略图 `ImageLoader` 默认开启 `allowHardware(true)` 降低静态网格/海报/头像的 CPU 软解与堆占用，`MediaKind.ANIMATED_IMAGE`（GIF/动图）在 `QimengThumbnail` 与过渡预览中显式关为 `false` 防退化为静态首帧；`@OriginalImageLoader`、`ZoomableOriginalImage` 与非视频邻位预载保持 `allowHardware(false)`，避免 `ZoomImageView`（长边 >4096 回退 `LAYER_TYPE_SOFTWARE`）与 `StatusBarLuminance`（`Bitmap.getPixel`）崩溃。原图加载记录脱敏阶段耗时日志（`Log.d(QimengDetailPerf)`，仅记录耗时/来源/字节数/宽高，禁记文件名/URL/签名参数）。

生命周期与并发控制：请求由页面协程持有，`repeatOnLifecycle(RESUMED)` 暂停取消在途请求与动图，`CancellableCoilNetworkClient` 覆盖响应体消费期以 `Call.cancel` 打断阻塞读；恢复优先复用已持结果，取消迟到回调不得改写状态。进入详情与发起原图加载均调用 `ThumbnailPrefetchThrottle.pauseForForegroundRefresh()` 让路后台全库预取；邻位元数据拉取复用 60s 短 TTL/写即失效/按服务域隔离的 `MediaDetailFastCache` 快照并用有界并发 `async`（上限 3）减少串行 RTT。邻位媒体预载维持已加载批次前 1 后 2 窗口（当前图就绪后启动，由 `PreloadConcurrencyAdvisor` 动态分配并发：非计费 Wi-Fi/以太网 2 路、计费/蜂窝 1 路；内存预算 8MiB 压缩/32MiB ARGB8888/0.6 堆阈值不变，预算不限制用户查看原件）。视频播放使用 Media3 `DefaultLoadControl` 收窄起播/重缓冲窗口（1000ms/2000ms，最小/最大缓冲保持 15s/50s）。

## 视频外挂字幕（2026-11-28）

详情响应 `AssetDetail.subtitles` 的每条轨在 `VideoPlayerState` 装配为 `MediaItem.SubtitleConfiguration`
（ass/ssa→`MimeTypes.TEXT_SSA`、srt→`APPLICATION_SUBRIP`、vtt→`TEXT_VTT`，语言码原样），与视频同一次
`setMediaItem` 装入；签名 URL 原样使用，不追加 header。中文轨标 `SELECTION_FLAG_DEFAULT` 并显式置
preferredTextLanguage（默认选中）；`BiliPlayerView` 给 PlayerView 自带 SubtitleView 配可读默认样式
（白字 + 半透明黑底，ASS 自带样式优先），设置面板「字幕」行列出当前媒体全部文本轨语言 + 关闭档
（`TrackSelectionParameters` 选轨，不重装媒体源；菜单文案用服务端 `label`，默认轨用服务端 `isDefault`）。无外挂字幕时行为与旧版一致。

首帧尺寸：SubtitleView 先 `INVISIBLE`，等 Media3 回调有效视频尺寸（且播放器离开 IDLE，与 PlayerView
采用画面比例的时机同口径）后再显示——视频尺寸未知时 `exo_content_frame` 比例为 0、SubtitleView 铺满
全舞台，Media3 会按该高度换算 ASS 相对字号，真机实测首帧大 3~4 倍并裁掉左缘；adopt 复挂已 READY 的
播放器时在 `setPlayer` 立即补判定。字幕位置保持 ASS/Media3 自身定位，控制条显隐不做任何上移/内边距
补偿（用户 2026-11-28 明确否决抬升方案；条子可见时压住底部字幕可接受，自动隐藏后原位置可见）。

字幕字体随包分发：`feature:detail` 的 `res/font/` 放 Noto Sans SC Bold 与 Liberation Sans Bold，`SubtitleFonts.kt` 在 API 29+ 用 `Typeface.CustomFallbackBuilder` 组「拉丁→Liberation、汉字→Noto」备用链，API 26–28 统一 Noto；typeface 经 `CaptionStyleCompat` 传给 SubtitleView。许可/SHA-256/已知差异见 [FONTS](../docs/FONTS.md)（Media3 SSA 解析器不保留 Fontname，只能视图级覆盖）。

## 缩略图表示版本与单池缓存

稳定键继续只剥 `exp`/`sig`，保留 `size`/`v`。预取 revision 快照携带 thumbnailVersion，DataStore 与上次完成 revision 同次写入；策略指纹变化或旧记录无指纹时重拉，避免策略升级后错误跳过。缩略图磁盘缓存按 `D-04` 收口为唯一目录 `image_cache_nas`（启动静默清理退役 `image_cache_local`），默认上限 `DiskCacheQuota.DEFAULT = 2GB` 并扩展大库档位（`512MB/1GB/2GB/5GB/8GB/10GB`，保留历史 DataStore 持久化映射兼容）；原图临时盘池按 `image_cache_original_nas` 物理隔离（`OriginalDiskCacheQuota`：`关闭/512MB/1GB/2GB/4GB`，默认 `512MB`）。两套 `ImageLoader` 共享单一 `MemoryCache`（`largeHeap` 常规机 30%、`isLowRamDevice` 20%）与 `@CoilHttpClient OkHttpClient`；`NetworkModule` 与 `CoilModule` 统一配置 `Dispatcher(maxRequests=64, maxRequestsPerHost=16)` 及 `ConnectionPool(16 空闲, 5 分钟)` 消除 HTTP/1.1 同主机 5 并发排队瓶颈。`QimengMediaGrid` 邻位滚动预取仍为仅磁盘预热（`memoryCachePolicy(DISABLED)`、不传 `Size.ORIGINAL`）。

数据页“浏览回顾”仅显示名称入口，点击后进入StatsDetailMode.REVIEW，按所选7/30天或全部窗口经core:data→生成SDK加载独立报告；主页面不预取回顾。报告呈现首次/再次浏览、兴趣份额变化和24小时活跃时段，公式保留在服务端；失败明确重试，零记录与无可比时段分别说明。旧发现接口映射仅为已安装客户端兼容保留，新数据页不再请求或展示候选。现有播放器桥增全屏右上退出入口、暂停保留控制栏和鼠标底边唤醒；不新增AndroidView桥，实机验证边界仍单列。
回顾详情优先呈现参考图式浏览时长卡：窗口标题/大号时长、顶部小时刻度、24列蓝黄绿类型堆叠和底部图片/视频/动图图例，点柱形读精确小时。兴趣变化采用无图形、无图标的简洁卡片，按服务端changePoints正负分为更多关注/较少关注，组内保持返回顺序，空组不显示。每卡默认显示名称、作者/标签和份额增减，通过详情/收起独立展开上期/本期份额、浏览次数及百分点，并提供读屏展开状态。沿用中性主题、圆角卡面及轻描边，不改公式或另选榜单。统计由服务端返回，主页仍仅标题入口。


## 构建与设备验证

应用 versionName 读取 `server/internal/buildinfo/version.txt`，versionCode 读取相邻 `android-version-code.txt`；发布时 AI 同步递增安装序号，签名和 applicationId 保持。纯客户端轻量包不再打包 `jniLibs` / `libqimeng.so` / `ffmpeg`，构建与云端出包见 `Makefile`（`make app-build` / `app-test` / `app-lint`）及 [build-apk.yml](../.github/workflows/build-apk.yml)。

外观优化见 [Android 背景对比度记录](../docs/ANDROID_UI_TASKBOOK.md)：按用户2026-11-05追加要求，日间页面采用均匀浅灰#F1F2F4、卡面保持#FFFFFF，强化页面与卡片对比；深色页底#141414与卡面#242424分层，沿用无渐变、无双向高光的中性视觉，SoftDaylight 只保留低强度中性灰影（Compose 原生 API，无新依赖），辅助面使用中性灰；两档次级文字提高可读性，系统栏跟随 App 主题。首页顶行三处入口、推荐/COS/排行榜三胶囊及相册维度/值胶囊仅复用日间卡片轻影，恢复原白色玻璃，撤去灰色染色与硬描边；真采样/静态分支共用修饰符，其他玻璃件不变。统计详情的摘要、洞察、分布/榜单外卡及内部排行行同样复用轻影，避免白卡融入白底。此前取消的首页布局/比例/动效方案仍不恢复；本轮“我的”及管理子页按下节重新优化。不改原件或服务端缩略图。

模拟器验收见 [emulator-verify](../deploy/emulator-verify/README.md)。必须显式指定 `qimeng_api35` 或用户指定真机；严禁向雷电 `emulator-5554` 安装/启动本项目或执行 wm/settings。编译、单测、实机/NAS 验收分别记录，当前交付边界见 [HANDOVER](../docs/HANDOVER.md)。

## 详情标签选择

标签管理弹层最大高度为屏幕 80%，内容少时按内容高度收起、内容多时候选池内部滚动，标题/底部操作固定，避免新建行与保存之间出现整块空白或勾选后整层位移；“新建标签/添加”行固定在候选池滚动区之外、保存栏之上。上方显示当前标签，内容区固定 76dp、超出后内部滚动，避免选中/取消和摘要换行推动下方候选；候选池按中文拼音与数字自然顺序排列（2 在 10 前，同名按 ID 稳定）；打开时及新建成功时排序，点选不重排。池内采用 14sp 文字、36dp 最小高度、圆角描边与较柔和的主色容器选中底，以边框/底色区分选中并保留 120ms 颜色过渡，不显示勾选图标或预留空位；顶部显示已选数量，新建按钮显示「添加」。普通点选仍为保存前草稿，摘要 × 仍立即解除已有文件关联。只调整此弹层，不改页面导航动效或引入动画依赖。构建/交互验收边界按当前交付记录说明，不沿用历史设备验收。

## 我的与管理子页

“我的”与数据管理共用 `core:ui` 的 QimengSettingsCard/Group/Row：白色卡面、日间 SoftDaylight 轻影、深色主题适配，分组标题与中性图标建立层级；不复制 Web 的 CSS 玻璃或引入材质依赖。副文允许换行，行高为最小值，触控/键盘入口有按钮语义，版本信息只读。

收藏/历史/作者入口仍走原页面与导航，计数读取当前服务端库存，不虚构账号身份。外观提取为无状态 AppearanceScreen，主题和底栏材质沿用原 DataStore 流，纵向单选避免窄屏挤压；主列表状态在子页分支外保留。推荐偏好沿用四预设与原权重，只增加弹层滚动、单选语义和就地保存反馈。退出登录确认后才调用既有 logout。

服务器卡复用日间轻影，展示当前连接地址与最近记忆历史并支持切换或登出重新发现；键盘弹出时内容可滚动避让。数据管理按任务分为三组：入库与整理（上传文件、库管理、上传归档文件夹）、词表与关联（作者 TXT 导入、词表维护）、缓存与同步（缓存管理 + 离线浏览事件同步卡，`ViewEventSyncViewModel` 保留待上传计数与手动补传能力）。缓存管理页（`ThumbnailCacheScreen`）分卡展示「本机缩略图缓存（512MB～10GB）」与「本机原图临时缓存（关闭/512MB～4GB）」的 `.1` 文件数、占用、重启生效提示与各自一键清空（清空原图池不失效缩略图预取修订号）。各管理子页默认内容卡共用白卡轻影，错误/结果横幅保留语义颜色；归档页顶栏固定、目录操作独立滚动。云端构建与设备验证结果分别见 HANDOVER。

上传页按位置、可选作者来源、添加文件、归档与任务结果分卡；作者来源默认收起但保留配置与摘要，长权限/格式说明按需展开。空库可直达库管理，归档未配置可直达设置；库列表失败区别于空库并可重试，刷新列表不清空已选目录或待传文件。目录树的选择/展开及新建、SAF选择后编辑文件名再开始上传、系统分享直传和归档确认语义保持。

推荐偏好保存提示与进度条使用常驻状态区域，开始/结束保存不推动选项位置；点击已生效预设不发重复PUT。成功前仍保留原已保存项，等待期间防重入，失败保留原项，权重与网络调用层不变。

## 持久上传的目标归属

入队保存目标 base URL，不保存 token；直传、分片和挂靠使用同址的请求工厂并关闭重定向。切服后尚未发送的请求拒绝；旧记录无目标时显示失败，用户确认目标后重新入队。业务目标拒绝不取消后续队列，已发请求可能在原端完成。URL 不能识别同址更换实例；定向单测与 Kotlin 编译已验证，设备重启/切服场景仍待验收（ADR-0042）。

## 归档清理与分片把手

归档一键上传：PC/NAS 确认入库后清理已上传的手机归档副本。清理前核对归档范围与入队 size/mtime，拒绝链接；文件变化、旧载荷缺时间或清理失败则保留并在完成通知/持久队列提示，不重传文件。确认弹窗说明释放行为，范围与已知竞态见 SECURITY「客户端归档与服务端文件移动」。

分片把手与目标地址保存在既有客户端 DataStore，App 进程重建后 GET 权威 offset 续传；新建会话先提交把手再发字节。成功后的清理失败不能转上传重试。未完成会话重启/过期仍按 404 重建；新任务用持久 localId 作为 uploadId，服务端完成凭据七天内可跨重启重放同一资产。首次上传以本次入队时间作为 sourceMtime，忽略下载文件自带的旧日期，并随 WorkManager 载荷固定；成功归档的副本写入同一时间，归档一键上传继续透传其时间，使隔天传到 PC/NAS 仍与 App 一致。源文件时间仍用于归档条目清理前的版本核对。取消采用 DataStore，提交成功才发布取消状态；Worker 发送前恢复，WorkManager 确认终态后清理，写入失败提示重试。服务端提交前中断、凭据过期和客户端挂靠/归档后处理不等同于全链路恰好一次。

SSE 客户端读空闲超时为 60 秒（服务端 15 秒心跳的四周期）；注释心跳字节同样续期，静默超时沿既有退避重连，并在重连成功后失效缓存。保留五分钟 TTL 及前台恢复兜底，不承诺系统冻结时仍按墙钟准时调度。

## 维护定位

首页/搜索的 suspend 业务调用经 `core:data/util/runSuspendCatching` 区分取消与普通失败；库管理调用链显式重抛取消。列表写回和 loading 清理都检查请求代际，返回搜索入口作废旧代；库列表在途时合并保留一轮后续刷新，写入成功后的复核不能被旧 GET 吞掉；注册成功先记录，再触发扫描，后续取消不伪报注册失败。此纪律不要求替换纯解析/平台探测的普通 `runCatching`。

作者 TXT 读取在可注入的 `core:data/authorimport`，UI 只交 URI。读前校验扩展名/声明大小，流至多读取 1 MiB+1，再用实际 SDK JSON 字节核对 1 MiB 请求上限（含文件名与转义）；大小未知或假报仍受流上限保护。保留既有 UTF-8 解码（BOM 不特判、非法字节替换），不增加编码支持。合成流/JVM 与浏览器验证不代替 SAF provider/设备验收。

统计主/详情页的窗口总量、互斥分类、有浏览文件/作者/标签总数均直接读服务端；多系列趋势一次读取同轴维度，不再逐维请求或用均值/榜单长度反推。并发取数由请求代际与取消保护，失败显示明确错误和同档重试。SDK 缺少新统计字段时提示同步更新服务端，不回退伪零值。

统计主页、分类型及来源趋势共用 QimengTrendLineChart：显示折线、面积、数据点与日期标签，不绘制背景水平网格线；此次仅改变 Android 图表渲染，不改变事件、窗口或统计公式。

首页默认 COS 与常规推荐共用同一取数/分批/换轮状态机，分别保留 seed 和清单，COS 请求显式 `cosOnly=true`。下拉换批不报“已是最新”；推荐公式未变，小库/评分约束下仍可能同序。非默认筛选/排序继续使用 COS 资产游标列表，重置面板恢复推荐；切模式、刷新及缓存标脏都会作废旧代响应，保留常规/COS 隔离。

- 导航：QimengNavHost 保留会话分支、路由装配与常驻层 owner/saveable 状态；Routes 管路由/编码，TabNavigationPolicy 管点击防抖/回顶/顶层跳转，ResidentTabScreen 与 ClassicBottomBar 只渲染各自部分。恢复/隐藏屏生命周期与触摸隔离顺序保持。
- 详情：DetailUiState 独立声明；DetailTagEditor 接受 VM 的同一 StateFlow、scope 和详情重拉回调，集中标签草稿/乐观解绑/失败回滚，不增第二份资产态。生命周期、批次与播放打点仍归 DetailViewModel。
- 播放：VideoStage 持有播放器/状态机/方向与 surface 交接，TimelineTagDialogs 仅接位置快照与动作，不读取播放器、不建第二实例。
- 上传：SdkUploadRepository 负责 SDK 与 WorkManager 入队，UploadQueuePresenter 只做 WorkInfo→显示状态和顺序/名称映射；业务失败、取消、挂靠失败保持原终态。新任务的纯文件名 tag 随 WorkManager 保存，重建后未执行条目也可显示原名；旧任务继续原回退，不放源 URI/路径或凭据。

这些是职责提取，不引入新框架或跨 ViewModel 状态同步。导航装配与播放器控制仍有规模，需要按实际改动继续收敛；不按行数机械切分，也不宣称技术债归零。无视觉/手势/协议规则改变；可见设备回归仍须单独执行。

视频增强能力：现有 Media3 原片播放未接入视频超分或插帧；这需要播放器帧/GPU 管线适配，不等于 Go 动态插件加载。用户已决定暂缓，当前不安排实现；状态与触发条件见 [能力地图](../docs/CAPABILITY_MAP.md)，没有引入增强 SDK 或变更播放内核。


## 规模与状态所有权审查

Q08已将统计详情的无状态展示行/文案提取到StatsDetailPresentation；VM与页面交互状态不转移。播放器、详情页、首页与导航保留单一资源/状态owner的具体理由、当前行数和测试边界见[任务书结构结论](../docs/OPTIMIZATION_TASKBOOK_20261025.md)。策略/VM单测、编译与Lint不代替手势/窗口设备验收；已登记AndroidView桥接和冻结参数保持。

上传配置的maxBytesMb保留旧SDK兼容哨兵2147483647；新客户端识别为不限单文件大小，仍遵守服务端类型/空间/暂存总预算及autoAccept。连接旧服务端时仍按其有限值预检，避免无效上传；本次没有设备安装或验收。

作者管理使用独立中性卡片、细描边和无额外投影，48dp头像、紧凑描边关注按钮；来源/改名/删除菜单使用中性卡面圆角浮层与图标，删除分隔并标红，排序菜单同色同圆角。头像按可见行经ViewModel→CreatorProfileRepository读取，同屏最多两路，离屏取消并释放状态；本机离线图片走同一认证接口。缺图保留首字，名称单行省略，COS标记独立于名称并与文件数同排；常规作者菜单提供改名、来源/出处、删除，COS 作者由目录管理。来源编辑经 AuthorViewModel→AuthorRepository 读取/整体替换，先读取再保存、失败留草稿、关闭未保存修改先确认；改名与来源均在弹层内回显错误。我的页外观入口显示当前主题/导航材质，推荐入口显示当前预设或读取状态。

## 作者档案与公开资料维护

作者管理和媒体详情沿原 `AuthorCollectionRoutes` 进入同一作者作品页；主卡与原筛选/日期网格共用滚动区，完整平台、核验和维护移入全屏详情子页，不增加底部 Tab。普通/COS 的内部 ID 各自定位附属档案，昵称、公开简介与网络主页不覆盖原作者名、TXT 来源词或作品关联。无头像时显示姓名首字；头像由认证 SDK 读取服务端受限代理，不向外站发送登录凭据。

主卡显示X简介与X入口，可用译文默认中文，同排右侧可切原文。编辑页按语言切换输入框、保留切换中的草稿，卡片化字段配字数与修改状态，未修改保存禁用。X原文以可选xProfile独立保存，已有整理简介继续在详情子页可读。下方分本地作品和作者新作，本地筛选/网格保留，新作仅消费作品发布专用订阅；暂无可用来源时显示作者发布入口。详情子页沿用父ViewModel，默认以X资料、基础资料、账号来源和作品订阅四张只读卡展示。每块独立进入全屏编辑页，只显示该块字段；正文滚动、底部固定保存/取消，适配键盘及安全区。保存或取消返回概览，脏草稿取消需确认。完整核验说明和检查记录按需展开，候选审阅独立展示受影响字段。关注与订阅独立，订阅记录默认三条、可展开全部，点击在外部浏览器打开 HTTPS 原帖；记录数不冒称未读数，不推断是否已收藏或入库。本地作品保留原筛选、日期网格与详情浏览，筛选结果不冒充作者总库存。

编辑携带读取时的 revision，保存失败保留草稿；候选更新先进入编辑草稿，再显式保存。公开资料自动检查和 RSS/Atom 新作追踪分别可选；无公开订阅源不伪称支持 X 动态抓取。资料请求失败不阻塞原作品浏览。服务端机制与备份边界见[作者 API](../docs/api/authors.md)，源码、云端检查和实际安装状态分别记录于 HANDOVER。

## 登录与局域网连接

登录页采用纯客户端连接模式（PC/NAS）：先找最近成功地址，再按顺序查其余记忆地址，最后广播查当前 IPv4 局域网。只找到一个候选时自动填入，多候选需点选；候选和成功历史分开标记，历史不代表在线。DataStore 保留最近 5 个成功登录地址（去重、新到旧），兼容旧单地址槽；未确认预置不污染历史，不保存密码。

地址/密码/当前 token 仍经原 `AuthRepository` 与 `ServerConfigDataSource` 流转。发现只产生候选，不自动登录、切换已登录端或迁移上传目标；Wi-Fi/网线切换后点重新寻找即可；已登录时服务器设置提供切换地址与退出重新发现入口。手填与显式选择不被迟到候选覆盖；页面失去前台或提交时取消发现，恢复前台重新查找。冷启动自动发现等壳层权限请求结束、页面恢复前台且已授权才发包，避免两份权限请求并发；局域网无法互通/隔离、IPv6-only、旧服务端或容器 bridge 时可用折叠的手填入口；具体协议与部署条件见[服务端入口](../server/README.md#局域网发现)。

MainActivity 显式使用 `adjustResize`，按[Android边到边适配说明](https://developer.android.com/develop/ui/compose/system/setup-e2e)接收 IME insets，由页面 padding/滚动让位键盘，避免系统整窗平移把标题顶入状态栏。

布局沿用中性主题和日间轻影，标题、连接卡、密码和主操作建立层级；内容可滚动以适应窄屏/键盘，地址允许换行，状态不伪称登录成功。

## 网格加载与搜索短文件名

作者管理头像在当前页面会话使用 256 条 / 16MiB 有界 LRU，回滚到已加载行同步使用图片与稳定 Coil 键。请求仍限制两并发，首次加载阶段显示空白圆形底，确认无图后显示首字；列表刷新失效并推进代次，切服和迟到结果按服务/会话/代次隔离；资料保存/检查成功推进仓储缓存域，返回列表使用新键。

相册解除拖动及惯性滚动中的新缩略图暂停，减少占位等待；后台预取和分页仍复用现有实现。

搜索结果缩略图下显示一行短文件名（去扩展名、单行省略，保留作品编号与组图页码，2026-11-07 需求），详情「详细信息」弹窗展示完整文件名并提供复制；搜索框通过 `TextFieldValue` 透传手打输入法组词态与中间光标，外部词丸/深链写词时将光标置尾并清空组词，文本非空时右侧展示 `×` 清空按钮并在清空后保持输入框焦点；搜索语义由共享 Go 层提供，App 不另写匹配规则；换词提交即清空旧结果并用查询代际丢弃在途旧响应，保留双指缩放 2～5 列、分页、滚动与返回行为。

### 主/备地址无感切网（Phase 3）

遵循 `D-07` 防凭据窃取红线，Android 端支持在用户显式配置并核验的**主/备地址对**（如家庭局域网主地址 ↔ Tailscale / 远程隧道备用地址）之间无感自动切网，无需重登：

- **持久化与兼容**：`ServerConfigDataSource` / `DataStoreServerConfigDataSource` 扩展持久化主地址（`primary_server_url`，旧单地址存量数据自动回退 `server_url`）、备用地址（`fallback_server_url`）与当前会话绑定的服务端实例 UUID（`bound_instance_id`，登出/401/手动换服同步清除）。
- **严格白名单与零发现污染**：自动切网仅在已保存的主/备地址之间切换，绝不切向未保存地址；局域网 UDP 发现（`LanServerDiscovery`）严格限定用于登录页候选填充，永不参与已登录会话切网。
- **蜂窝直跳私网主地址**：`ServerEndpointSelector` + `NetworkTransportProbe` 在仅移动蜂窝网络（含蜂窝叠加 Tailscale VPN，无 Wi-Fi/以太网）下识别 RFC1918/本机/mDNS 私网地址（排除 Tailscale CGNAT `100.64.0.0/10`、`fd7a:115c:a1e0::/48` 与公网/`*.ts.net`），直接跳过私网主地址切向备用地址；回到 Wi-Fi/以太网时自动尝试切回主地址。
- **两步零泄露校验**：切换前与设置页保存备用地址前，第一步经独立 `@AnonymousProbeClient`（零 `AuthInterceptor`、禁用重定向、短超时、8 KiB 响应体上限）发绝对匿名 `GET /api/v1/instance` 核对 `instanceId == boundInstanceId`（老会话未绑定时先且仅先向当前已登录活跃端匿名锁定，失败中止绝不盲切；不匹配/失败立即中止且零发送 Bearer Token）；第二步实例匹配后再经 `POST /api/v1/auth/verify` 验证当前会话有效，方原子更新活跃 `serverUrl`（并发单飞 + 失败冷却 + 401/403 永不触发切服）。
- **业务无感续接**：活跃地址切换后，后续 API 请求、Coil 磁盘缓存（`SignedMediaCacheKeys` 已剥离 origin）、SSE 实时流（`ServerEventConsumer` 随活跃地址变更立即重连）、离线浏览事件补传队列与携带同 `targetInstanceId` 的持久上传队列（`UploadWorkSpec.resolveTargetServerUrl` / `UploadSessionRegistry`）均自动无缝续接；手动切换到全新不同实例仍清除旧会话与旧 `boundInstanceId`。

### 跨出处同名角色消歧胶囊（Phase 5 D-12）

- **单源模型与映射**：`FacetOption.sourceName` 经 `SdkMappers.toFacetOption` 从生成 SDK `FacetBucket.sourceName`（trim 后空串归 `null`）透传；`FourDimPills` 对相册/收藏/浏览历史/作者集合四页统一执行 D-12 消歧规则——仅当同一常规角色（`kind = CHARACTER`）在当前角色候选中跨 ≥2 个不同非空 `sourceName` 时显示 `角色 (出处)`，其余保持原样 `角色`。
- **精确高亮与查询联动**：`AlbumFilter.isCharacterActive` 与 `toggleMembership` 按 `key + kind + sourceName` 区分同名不同出处；当作者/作品行未显式选择时，`AlbumFilter.resolvedSourceParam`（供相册/收藏 `toAssetQuery`、`HistoryViewModel` 与 `AuthorCollectionFilter` 共用）将消歧角色的 `sourceName` 联动为 `source` 参数收窄列表，切作者/切分区/清行时干净剥离或清空。
