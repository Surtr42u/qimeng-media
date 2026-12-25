## feat(api,server,web,app,desktop,tools,docs): 下一阶段总控（T-01–T-08）双域内置层级标签、搜索补全与自适应推荐 v2、详情返回修复与全场景网络自愈（2026-12-25 第七百七十笔 · PR #104）

执行 AI：Gemini Neon（超高思考强度，蜂群主控、协议/CI 收口与审查修补）+ 多子代理（Wave A `W1`、Wave B `W2`–`W6` 与 Wave C 独立只读 `@verifier`）

- **全栈波次合入（`feat/next-phase-v2`，尚未合入 `master` / 未出包装机）**：
  - **Wave A（`4eb492a0` / `f91614fa`）**：`api/openapi.yaml`、`server/migrations/0031_scoped_hierarchical_tags.{up,down}.sql`（FK 安全双表重建）、5 组 `sqlc` 查询、`ADR-0060` 与单次云端 `codegen.yml`（Run [`51749812953`](https://github.com/Surtr42u/qimeng-media/actions/runs/51749812953) ✓）回收 `api/sdk.lock` + `server/internal/store/db/*.go`；
  - **Wave B（`W2`–`W6` 全量零冲突合入）**：`W2`（`7e49af09`：双域层级标签业务/受控 `import-tag-sidecar` CLI/AI 标签权限收口/确定性备选端口池 `18420/28420/38420`）；`W3`（`c3642651`：纯 Go 动态自适应推荐算法 v2 + 3 模式/6 维加权搜索补全与空态推荐/常看标签 `tagId`+`scope` 聚合）；`W4`（`efdc7cb1`：Web 双域层级标签 3 触点、搜索 `tag` 徽标、推荐 3 模式去 9 滑块、`T-07` 返回根修与 Vitest/Playwright）；`W5`（`824e519a`：Android `versionCode=42` 双域层级标签/搜索 `tag` 徽标/推荐 3 模式/同 `instanceId` 多端点池与 Wi-Fi 自愈，Tauri 桌面启动追端口与多端点回退）；`W6`（`20f6e3c1`：MCP 维持精确 19 工具与 `tools/list` `4,191 tokens`、新增 `library.manage(action="tags")`、修复 `asset.update`/`asset.ingest` 按 `scope` 建标、规则包 `2026-12-25.1` 及全量权威文档同步）。
- **Wave C 独立只读 `@verifier` 终审与云端验证（[PR #104](https://github.com/Surtr42u/qimeng-media/pull/104)）**：
  - 终审结论 **`PASS`（0 P0 / 0 P1）**，并同批清偿全部 5 项 P2 + 3 项 P3 改进（推荐文档 `minP90Floor=0.10` 口径对齐、Android `lastVerifiedAtMs` 改用 wall-clock、Android 详情与 Web 筛选恒拉含隐完整标签池且解绑父标签乐观级联移除子孙、Tauri 启动追端口总预算 `2800ms` 封顶、Web 级联删除文案统一、MCP `asset.update` 延迟至校验后建新标并补回归单测）；
  - 基线 `6f2a6102` 取得 PR #104 **16/17** 云端通过（`ci` [`51780160762`](https://github.com/Surtr42u/qimeng-media/actions/runs/51780160762) **7/7 ✓**、`docs` [`51780160757`](https://github.com/Surtr42u/qimeng-media/actions/runs/51780160757) **2/2 ✓**、`ai-api-pilot` [`51780160785`](https://github.com/Surtr42u/qimeng-media/actions/runs/51780160785) **1/1 ✓**、`security` [`51780160778`](https://github.com/Surtr42u/qimeng-media/actions/runs/51780160778) 6/7，唯一失败为 `master` 既有 `es-toolkit <1.53.1` 告警，对应未授权升级的 Dependabot PR #103）；修补提交随 PR #104 云端复验。零触碰 `8420` 真库、`emulator-5554` 及主工作区未跟踪文件。

## docs(repo): 撰写下一阶段总控任务书、清理现态文档过时基线并归档 CHANGELOG（2026-12-25 第七百六十九笔）

执行 AI：Gemini Neon（超高思考强度，需求对齐、只读真库统计分析、任务书起草与现态文档清理）

- **新增现行总控任务书**：创建 [`docs/NEXT_PHASE_TASKBOOK.md`](NEXT_PHASE_TASKBOOK.md)，完整冻结经用户 2026-12-25 逐项拍板的 8 项裁决（`T-01`–`T-08`）、分波次 `/swarm` 无冲突任务卡、前置探路精确源码落点与验收清单，涵盖双域内置层级标签（`video`/`image` 含动图，Migration `0031` + 隐标签 + 删父 3 策略 + 跨类搜索 + 受控 sidecar 导入 CLI + MCP 支持 + `ADR-0060`）、搜索框 6 维加权补全/空态推荐、自适应动态智能推荐算法 v2 + 3 模式精简（去 9 小数滑块、严守常规/COS 物理隔离）、Web 详情 `goNeighbor` 返回逻辑修复及全场景多 Wi-Fi/端口占用/未来穿透网络连通（Go 短备选端口池、Android 同 `instanceId` 多端点池与 Wi-Fi UDP 自愈、Tauri 直接启动追端口）。
- **清理过时描述与消除体积提醒**：同步 [`AGENTS.md`](../AGENTS.md)、[`README.md`](../README.md)、[`llms.txt`](../llms.txt)、[`docs/HANDOVER.md`](HANDOVER.md)、[`docs/PROJECT_PLAN.md`](PROJECT_PLAN.md)、[`docs/CAPABILITY_MAP.md`](CAPABILITY_MAP.md)、[`docs/ARCHITECTURE.md`](ARCHITECTURE.md)、[`docs/AI_PLATFORM_TASKBOOK.md`](AI_PLATFORM_TASKBOOK.md) 与 [`docs/AI_PLATFORM_OPERATIONS.md`](AI_PLATFORM_OPERATIONS.md) 至现态基线 `master@87a77cca`（补记 PR #100–#102 与 `OBS-2` 取证报告现状，清除旧“外挂 AI 标签三路径未拍板”草稿与过期入口链接，严守源码基线与装机记录分离）；原样归档本文件最旧 4 笔（第七百五十七～七百六十笔）至 [`docs/history/CHANGELOG-20261220-20261221.md`](history/CHANGELOG-20261220-20261221.md) 并登记 [`docs/history/INDEX.md`](history/INDEX.md)，精简 [`android/README.md`](../android/README.md) 冗余措辞保留全部代码落点与技术契约。
- **验证与边界**：纯文档与任务书交付，零业务代码/OpenAPI/SQL 改动，未向 `8420` 真库写测试数据，未触碰 Android 设备及主工作区既有未跟踪文件；本地实跑 `python -X utf8 tools/check_docs.py` 与 `python -X utf8 tools/check_privacy.py` 验证。

## perf(app,docs): Android v41 原生底层性能优化——Startup Profile DEX 排布、相册后台分组与 Compose CacheWindow、ImageDecoder 显存底图及 Media3 ScrubbingMode/PreloadManager（2026-12-22 第七百六十八笔）

执行 AI：Gemini 4 Neon（高思考强度，Android v41 四项原生底层性能优化、单测与审查清偿）

- **Startup Profile + DEX Layout Optimization + 全高频页 Baseline Profile（`:app`）**：更新 `android/app/src/main/baseline-prof.txt` 补齐 `feature/all/**`、`feature/author/**`、`feature/search/**`、`feature/favorite/**`、`feature/history/**` 规则；新增 `android/app/src/main/baselineProfiles/startup-prof.txt`（严格不含通配符的精确 `Lpkg/ClassName;` 冷启动→首页首帧核心类清单，供 AGP 9.3.1 与 R8 `HumanReadableArtProfileParser` 直接消费并触发 DEX Layout Optimization，无需额外 Gradle DSL）；`server/internal/buildinfo/android-version-code.txt` 递增 `40 → 41`。
- **120 Hz 网格主线程卸载与 Compose 1.12 `LazyLayoutCacheWindow`（`:core:ui`、`:feature:all`、`:feature:home`、`:feature:search`）**：`QimengMediaGrid` 新增 `rememberQimengMediaGridState()` 启用 Compose 1.12.1 原生 `rememberLazyGridState(cacheWindow = LazyLayoutCacheWindow(ahead = 560.dp, behind = 280.dp))`（覆盖全六网格页）并开放 `precomputedCells` 参数；`AlbumViewModel` 固定单次会话 `sessionNowMs`，在 `Dispatchers.Default` 通过 `distinctUntilChanged + mapLatest + stateIn(Eagerly)` 异步派生 `gridContent`（`groupByAlbumDim` + `flattenGridCells` + 同步对齐的 `reloadTick`），`AllScreen` 主线程零全量遍历且刷新/切维不闪空、翻页哨兵不抢跑（空页仅透传 `reloadTick` 复用缓存分组）；补齐 `AlbumViewModelTest` 后台分组、原子 `reloadTick` 同步与不闪空单测。
- **超大图底图升级 `ImageDecoder` + `ALLOCATOR_HARDWARE` 零拷贝（`:feature:detail`）**：`TiledOriginalImageController.decodeTiledBaseBitmap` 新增纯函数 `computeImageDecoderTargetSize`（补 `TiledBaseAndLazyDecoderTest` 单测），API 28+ 优先走 `ImageDecoder` + `ALLOCATOR_HARDWARE`（内置 EXIF 旋转与精确缩放直入 GPU 显存），失败或低版本无缝回退 `BitmapFactory`；审计并加固 `ZoomImageView.onDraw` 软件画布防崩溃守卫，且 `ZoomableOriginalImage` 对 `HARDWARE` 底图自动路由至 `48×48` 缓存缩略图取色避开 `getPixel()` 异常。
- **Media3 1.11 原生 `ScrubbingMode` + `DefaultPreloadManager` 内存预解复用（`:feature:detail`）**：`BiliPlayerView` 在水平手势拖拽与 `SeekBar` 拖动期启用 `setScrubbingModeEnabled(true)` + `CLOSEST_SYNC` 节流预览，并在结束/取消/切源/解绑/离窗及 `VideoPlayerPool.resetPlayerForPool` 全路径强制复位 `setScrubbingModeEnabled(false)` + `EXACT`；`VideoPlayerPool` 经共享 `DefaultPreloadManager.Builder` 统一构建 `DefaultPreloadManager` 与唯一 `ExoPlayer`，海报态在 `Lane P1` + `NORMAL` 内存 + 非 `SLOW` 弱网 + 非计费网 + 无活跃在播宿主门控下仅预解复用前 `2s` 入纯内存 `SampleQueue`（不再与 `VideoHeadPrefetchCache` 并发双发 HTTP），起播优先 `getMediaSource` 秒开并在离页/切源/内存压力/闲置时确定性 `reset()`/`release()`；补齐 `VideoPlayerPoolTest` 门控、预加载状态机与 `PlayerScrubbingState` 复位单测。
- **文档与边界**：零 OpenAPI / SDK / SQL / Go 业务代码 / Web / Gradle 依赖改动；同步更新 [`android/README.md`](../android/README.md) 与本记录；本地已跑 `python -X utf8 tools/check_docs.py` 与 `python -X utf8 tools/check_privacy.py`，编译/单测/lint 交由 GitHub Actions 云端验证；未触碰 `8420` 真库与 Android 设备。

## perf(app,docs): Android 超大图首帧与翻页预热、在途下载接力、120Hz 网格瘦身、常驻 Tab 幽灵双实例根治与视频秒开/拖拽跟手优化（2026-12-22 第七百六十七笔）

执行 AI：Gemini 4 Neon（高思考强度，主控编排与 Android 底层性能实现）

- **在途原图下载单飞接力 + 200ms 取消宽限（`OriginalFileStore.kt`）**：开启原图磁盘缓存且无进度回调时，按 `stableKey` 维护 `inFlightDiskDownloads` 单飞共享表与 `waiters` 引用计数；全部等待方结束/取消使 `waiters` 归零后启动 `200ms`（`INFLIGHT_HANDOFF_GRACE_MS`）宽限取消定时器，翻页取消邻位预载瞬间前景 `acquire(url)` 无缝接棒继承在途下载，避免 42MB 级超大图丢弃重下；超时无人接棒则取消底层 OkHttp `Call` 并 `editor.abort()`。`OFF` 档与非空 `onProgress` 路径保持原语义，补齐 `OriginalFileStoreTest` 接棒与宽限超时双单测。
- **超大图懒初始化 `BitmapRegionDecoder` + `+1` 适配底图内存预热（`:feature:detail`）**：
  - `TiledOriginalImageController` 首帧与 `BitmapRegionDecoder` 彻底解耦，仅解码 `≤ 2048px` 适配底图即刻上屏；仅当用户缩放至 `plan.sampleSize < baseLayerSampleSize` 时在后台单飞异步懒初始化 `BitmapRegionDecoder` 并重放最新视口瓦片，冷门不支持格式置 `decoderUnsupported` 保持底图降级展示；`release()` 不主动 `recycle()` 共享底图以防绘制竞态；
  - 新增 [`TiledBaseBitmapCache`](../android/feature/detail/src/main/java/media/qimeng/app/feature/detail/image/TiledBaseBitmapCache.kt)（有界 LRU 上限 2 张 / 32 MiB，非 `NORMAL` 内存水位及 `onTrimMemory` `TRIM_HALF`/`CLEAR` 立即清空）；`DetailPreloadPolicy` 新增 `PreloadMode.BASE_AND_DISK` 并将 `MAX_DISK_PRELOAD_BYTES` 放宽至 `128 MiB`（保留 `4.0s` 传输硬保护与 `2.5s` 底图预热保护），窗口内优先最近 `+1` 最多 1 张超大图预解底图，`OriginalImageLoaderPipeline` 对 `TiledBaseBitmapCache` + `openCached` 双命中走 `0ms` 快路径（`source=memory_base`）；补齐 `TiledBaseAndLazyDecoderTest` 并同步 `DetailPreloadPolicyTest` / `DetailViewModelTest`。
- **120 Hz 网格主线程瘦身、关闭 Coil 弱引用表与常驻 Tab 幽灵双实例根治**：
  - `QimengNavHost` 非 `HOME` 常驻 Tab 在专属 `NavBackStackEntry` 登记前绝不回落 `residentEntry`，消除首点切 Tab 时在 HOME `ViewModelStore` 泄漏幽灵 ViewModel 与重复首屏请求（补 `TopLevelDestinationTest` 单测）；
  - `QimengMediaGrid` 移除逐帧分配的 `GridScrollDeltaEvent` 与 `collectLatest` 协程取消重建，改为 `32ms` 节流采样 + 单复用停帧恢复协程，并在网格外层缓存共享 `cardShape`；`AllScreen` 用 `remember` 稳定卡片点击/长按回调；`QimengThumbnail` 缓存 `ColorPainter` 且 `paused = false` 时免写 `loaded` 消除每卡加载完成冗余重组；
  - `CoilModule` 配置 `MemoryCache.Builder().weakReferencesEnabled(false)`，防止滑出 128 MiB 强引用池的 Hardware Bitmap 滞留 `EGL mtrack`；`server/internal/buildinfo/android-version-code.txt` 递增 `39 → 40`。
- **视频头部 2 MiB 纯内存秒开预热与手势拖拽 `CLOSEST_SYNC` 跟手优化（`:feature:detail`）**：
  - 新增 [`VideoHeadPrefetchCache`](../android/feature/detail/src/main/java/media/qimeng/app/feature/detail/video/VideoHeadPrefetchCache.kt)（纯内存严禁落盘，上限 2 条 / 4 MiB，单条最多 `Range: bytes=0-2097151` 预读 `2 MiB`，按 `stableKey` 索引，非 `NORMAL` 水位与 `onTrimMemory` `TRIM_HALF`/`CLEAR` 立即清空）；`VideoStage` 海报态仅在 `NORMAL` 内存 + 非 `SLOW` 弱网 + 非计费网 + `Lane P1` 约束下经 `@VideoStreamClient` 异步单飞预热并在离页/点播时自动取消；`OkHttpStreamEngine` 命中前缀 `0ms` 内存吐出首段并在读穿前缀末尾时无缝发 HTTP `Range` 续接（跳尾读 `moov` 直走原 Range 路径），经 `VideoPlayerPool` 接线并补齐 `VideoHeadPrefetchCacheTest`；
  - `BiliPlayerView` 手势拖拽进度（`GESTURE_PROGRESS`）切至 `SeekParameters.CLOSEST_SYNC` 并按 `60ms` 节流实时 `seekTo`（进度条与时间文字逐帧实时更新），在 `ACTION_UP` / `ACTION_CANCEL`、`SeekBar.onStopTrackingTouch`、离窗/解绑与 `VideoPlayerPool.resetPlayerForPool` 统一恢复 `SeekParameters.EXACT` 后精准落位。
- **文档、验证与边界**：零 OpenAPI / SDK / SQL / Go 业务代码 / Web 改动；同步更新 [`android/README.md`](../android/README.md) 与本记录；本地已跑 `python -X utf8 tools/check_docs.py` 与 `python -X utf8 tools/check_privacy.py`（未在本地执行 Gradle 构建/单测，编译、单测、lint 与出包交由云端 GitHub Actions 验证；未触碰 `8420` 真库与 `emulator-5554`）。

## feat(tools,docs): MCP 宿主兼容性与调用优化、asset.update 批量化、本地字幕脚手架与启动器本机覆写入口（2026-12-21 第七百六十六笔）

执行 AI：Gemini Neon（高思考强度，MCP 宿主 Schema/注解/只读裁剪/协作取消/批量更新、本地 D-19 字幕脚手架与启动器本机覆写支持）

- **MCP 协议与调用逻辑优化**：`mcp_server.py` 新增单类型 `inputSchema` 投影（消除联合类型数组与无 `items` 数组，兼容 Antigravity/Gemini 等 OpenAPI 3.0 子集宿主）、精准化 `annotations`（仅高危确认 3 工具标 `destructiveHint=true`、只读工具标 `idempotentHint=true`）、`QIMENG_AI_READONLY=1` 与 `QIMENG_AI_DISABLED_TOOLS` 下裁剪 `tools/list` 纯写工具、只读调用取消/超时时经 `ToolContext.cancel_event` 协作终止 `tools_research._execute` 子进程；`execution.py` 按 `RuntimeConfig` 缓存 OpenAPI 能力核对结果；`registry.py` 补足高频复合工具易混参数短描述（全量 19 工具 `tools/list` 维持 ≤4,500 tokens）。
- **`asset.update` 批量支持与 `twitter.archive` 预检**：`tools_asset.py` 的 `asset.update`（`2.1.0`）新增 `assetIds`（共享字段批量 ≤100）与 `items`（逐项批量 ≤100），批内仅拉取 1 次库/作者索引并保持单件失败隔离与 §19 COS 门禁；`twitter_engine.py` / `twitter_actions.py` 在 `status` 与 `push(dryRun=true)` 联动探测服务端 `localIngestReady` 并输出明确提醒。
- **本地 D-19 字幕脚手架、安全边界补强与历史脚本清理**：新增 `tools/subtitle_kit/subtitle_tool.py`（`probe`/`transcribe`/`render`/`validate`，静默 `ffmpeg` + `local_files_only=True` 本地缓存 `faster-whisper`、按分辨率缩放 `PlayRes`/字号、默认拒覆与 D-19 校验）与单测 `tools/test_subtitle_kit.py`；`_server-common.cmd` 新增可选加载被 `.gitignore` 忽略的 `.env.local.cmd` 本机环境覆写入口；`tools_query.py` 的 `research_lens` 补齐直传 `file` 路径的 `pathguard`/`QIMENG_AI_STORAGES` 授权读根与链接段校验；清理 `tools/twitter_skill/scripts/` 下 10 个零引用历史单博主一次性脚本（对齐 `VENDORED.md`）。
- **验证与文档同步**：同步 `tools/ai_maintenance/README.md`、`tools/README.md` 与本记录；运行 `test_ai_*.py`、`test_subtitle_kit.py`、`twitter_skill/tests/test_regressions.py`、`check_docs.py` 与 `check_privacy.py`（均使用隔离合成数据，未向 `8420` 真库写测试数据）。

## docs(tools): 补充字幕/ASR 本地工具链规范并升级规则包至 2026-12-21.2（2026-12-21 第七百六十五笔）

执行 AI：opencode-go-chat/deepseek-v4.1-flash（字幕/ASR 规范补充、规则包版本同步与文档校验）

- **字幕/ASR 本地工具链规范补齐**：`tools/ai_maintenance/rules.json` 的 `subtitles` 与 `sceneGuides.subtitles` 增补本地工具链规则（MCP 19 工具不提供 ASR；生成前检查本机 Python `faster-whisper` 与 HuggingFace 缓存 `Systran/faster-whisper-large-v3`（主力）/ `-small`（快速初检），ffmpeg 静默抽取 16k 单声道 WAV 本地调用；勿重复下载已缓存模型、勿写入本机绝对路径），`tools/ai_maintenance/README.md` 同步增加「字幕 / ASR 本地执行约定（非 MCP 工具）」；规则包与 `rulesVersion` 升至 **`2026-12-21.2`**，同步更新 `versions.py`、现行权威文档版本引用及 4 份测试断言。
- **验证与边界**：纯规则/文档与版本常量调整，零业务代码、OpenAPI、Schema 与迁移变化；已运行 `python -X utf8 tools/check_docs.py` 与规则包静态校验（`guide("subtitles")` ≤2,048 B、版本一致）；按约定未在本地运行自动单测/构建，未触碰 `8420` 真库与 Android 设备。

## docs(repo): 登记 PR #98 主干合入（master@dbc84433）与 PC / 真机 NX721J 双端云端更新台账（2026-12-21 第七百六十四笔）

执行 AI：Gemini Neon（超高思考强度，PR #98 主干合入、云端双端出包、PC 服务端与真机覆盖装机及交接台账收口）

- **PR #98 终版合入凭证补录（不改写历史正文）**：[PR #98](https://github.com/Surtr42u/qimeng-media/pull/98) 终版 `80e3f4de` 取得四条云端工作流 **17/17 全绿**（`ci` [`50812222682`](https://github.com/Surtr42u/qimeng-media/actions/runs/50812222682) 7/7 ✓、`docs` [`50812222821`](https://github.com/Surtr42u/qimeng-media/actions/runs/50812222821) 2/2 ✓、`security` [`50812222738`](https://github.com/Surtr42u/qimeng-media/actions/runs/50812222738) 7/7 ✓、`ai-api-pilot` [`50812222683`](https://github.com/Surtr42u/qimeng-media/actions/runs/50812222683) 1/1 ✓）并合入 **`master@dbc84433`**；主干推送复验 `ci` [`50815165831`](https://github.com/Surtr42u/qimeng-media/actions/runs/50815165831) ✓、`docs` [`50815165980`](https://github.com/Surtr42u/qimeng-media/actions/runs/50815165980) ✓、`security` [`50815166036`](https://github.com/Surtr42u/qimeng-media/actions/runs/50815166036) ✓ 全绿，GitHub Dependabot 开放告警归 **`0`**。
- **双端云端出包与本机/真机装机（`master@dbc84433`，schema `0030`）**：
  - **PC 服务端 + Web**：云端 `build-pc` [`50815198722`](https://github.com/Surtr42u/qimeng-media/actions/runs/50815198722) ✓；逐文件校验 `release-manifest.json` 全部 **123 项** SHA-256/字节数及 `openapiSha256`/`sdkLockSha256`/`-version`（`0.2.3+dbc84433`，`modified=false`）；备份 `061ef641` 程序与 `web/dist` 至 `build/prev-061ef641/`，只读核验 `qimeng.db`（`integrity_check = ok`，`schema_migrations = (30, 0)`）；脱离终端会话常驻启动于 `:8420` 并跨会话复验 `/readyz`、`/api/v1/instance` 与 `/` 均返回 `200`。
  - **Android 真机（`NX721J`）**：云端 `build-apk` [`50815208334`](https://github.com/Surtr42u/qimeng-media/actions/runs/50815208334) ✓（`assembleRelease` + 单测 + `lintRelease` 全过）；已通过 USB ADB 显式匹配真机 `NX721J` 保留数据覆盖安装（`app-release.apk` `11,616,984` 字节，`versionCode=39`，`versionName=0.2.3`，`Success`，未触碰 `emulator-5554`）。
- **验证与边界**：纯文档台账更新，零业务代码改动；本地已跑 `python -X utf8 tools/check_docs.py`（0 错）与 `python -X utf8 tools/check_privacy.py --mode staged`；未向 `8420` 真库写入任何测试数据，未触碰 `emulator-5554` 及主工作区未跟踪文件。

## refactor(api,server,web,app,tools,docs): Phase 2b 缩略图协议收口、Wave 3 AI 工具层拆分精简与 Web 依赖安全告警修复（2026-12-21 第七百六十三笔）

执行 AI：Gemini Neon（超高思考强度，主控协调、分支集成、ADR-0056 `_meta.domain` 校准、云端 `codegen.yml` 回收与权威文档同步）+ Gemini Neon（高思考强度，Phase 2b 跨端收口与 Web 依赖告警子代理）+ Gemini Helium（极高思考强度，Wave 3 AI 工具层三大模块拆分、遗留单测符号清理与 `tools/list` 体积压缩子代理）

- **前序主干合入补录（不改写历史正文）**：[PR #97](https://github.com/Surtr42u/qimeng-media/pull/97) 已全绿合入 **`master@b590b730`**。
- **Phase 2b 缩略图协议与跨端兼容彻底收口（分支 `chore/phase2b-wave3-closing`，零数据库迁移变化，保持 `v5` 磁盘缓存键公式与旧布局清理不变）**：
  - **OpenAPI 与三端 SDK**：移除 `api/openapi.yaml` 中 `GET /media/thumb/{assetId}` 的 `size` 查询参数与 `AssetDetail.thumbUrlMd` 过渡兼容别名，更新 `/media/thumb/{assetId}` 与 `/api/v1/thumbnails/progress` 现态描述，并经云端 `codegen.yml`（Run [`50808976757`](https://github.com/Surtr42u/qimeng-media/actions/runs/50808976757)）重生成三端 SDK 并回收更新 `api/sdk.lock`；
  - **Go 服务端与 Android 版本号**：`server/internal/httpapi/assets_media_url.go` 移除 `canonicalThumbQuerySize`/`thumbSize` 并简化 `thumbURL(assetID, content...)` 统一下发 `/media/thumb/{assetId}?exp=...&sig=...&v=...`，`media.go` 直取 `s.thumbs.CanonicalSize()`，`assets_detail.go` 移除 `ThumbUrlMd` 赋值，全量同步调用点与 `browse_test`/`assets_media_url_window_test`/`duplicates_similar_test`/`round2_regression_test`；`server/internal/buildinfo/android-version-code.txt` 递增 `38 → 39`；
  - **Web 与 Android 客户端**：`web/src/pages/AssetEditPage.tsx` 移除 `detail.thumbUrlMd` 回退；Android 清理 `AssetDetailModels`/`SdkDetailMappers`/`MediaDetailFastCache`/`OriginalImageLoaderPipeline`/`ZoomableOriginalImage` 与 `VideoStage.kt` 旧双层封面逻辑（删 `VideoPosterLayeringTest.kt`），同步更新 `SignedMediaCacheKeys` 注释与单测、`SdkDetailMappersTest` 及 `DetailViewModelTest`。
- **Wave 3 `tools/ai_maintenance/` 彻底收官（规则包维持 `2026-12-21.1`）**：
  - **三大超长模块无环 Facade 拆分**：`recipes.py`（1,778 → 908 行）拆出 `recipes_primitives.py`（511 行）+ `recipes_validate.py`（441 行）；`media_naming.py`（1,625 → 810 行）拆出 `media_naming_parser.py`（662 行）+ `media_naming_locks.py`（236 行）；`model_output.py`（1,190 → 676 行）拆出 `model_output_store.py`（610 行）；5 个新子模块全部同步加入 `package.CORE_REQUIRED`，顶层 import DAG 严格无环且完整保留 monkeypatch 兼容点；
  - **遗留仅单测符号清理与测试平滑迁移**：移除 `tools_author.py` 的 `author_create`/`_author_snapshot`、`tools_media.py` 的 `media_organize_prepare`（及 7 个零调用私有辅助）与 `catalog.py` 的 `platform_tool_describe`/`platform_rules`，同步修正 `media_scan.py`/`model_output.py`/`mcp_server.py`/`catalog.py` 过时指引，并将 7 份单测平滑迁移至现行公共接口（`author.upsert`、`asset.organize`/`media_naming.prepare_plan`、`media_scan.build_scan_plan`、`guide`/`platform_catalog`/`platform_context`/`model_output`）；
  - **`tools/list` 体积扩容**：精炼 19 工具顶层与属性描述，同时遵守 ADR-0056 保留每工具 `_meta.domain`（高危 3 工具附加 `requiresConfirmation: true`），紧凑体积由 `15,575 B / 4,450 tokens` 降至 **`13,930 B / 3,980 tokens`**（余量由 `50` 扩至 **`520 tokens`**）。
- **Web 依赖安全告警修复（Dependabot `#18`/`#19`/`#20`）**：经 `npm update --package-lock-only minimatch terser` 精准更新 `web/package-lock.json`：`minimatch` `11.0.7 → 11.0.20`（`@isaacs/nonrecursive-glob-match` `1.1.0 → 1.1.9`）修复 `GHSA-3924-r96c-gp9w` / `GHSA-c859-jr93-m5j4`，`terser` `5.51.2 → 5.51.4` 修复 `GHSA-6jpm-p5cq-9q44`；`web/package.json` 零改动且 `filelist` 内部 `minimatch` `5.1.9` 未受影响。
- **独立终审、云端实证与现行边界**：独立只读审查员（`Gemini Neon` 高思考强度）核验全量 59 变更文件确认代码层面 **0 P0 / 0 P1 缺陷**，并顺手清偿其检出的 2 处文档口径偏差（`docs/api/browse.md` 两处残留旧 `size` 措辞与 6 处 `tools/list` 同口径 `13,930 B / 3,980 tokens`）；代码 SHA `682b04a1` 取得四条云端工作流 **17/17 全绿**：`ci` [`50809768758`](https://github.com/Surtr42u/qimeng-media/actions/runs/50809768758) **7/7 ✓**、`docs` [`50809768678`](https://github.com/Surtr42u/qimeng-media/actions/runs/50809768678) **2/2 ✓**、`security` [`50809768604`](https://github.com/Surtr42u/qimeng-media/actions/runs/50809768604) **7/7 ✓**、`ai-api-pilot` [`50809768734`](https://github.com/Surtr42u/qimeng-media/actions/runs/50809768734) **1/1 ✓**。同步更新 `docs/api/browse.md`、`docs/domain/thumbnails.md`、`docs/CAPABILITY_MAP.md`、`docs/PROJECT_PLAN.md`、`web/README.md`、`tools/ai_maintenance/README.md`、`tools/README.md`、`docs/AI_PLATFORM_TASKBOOK.md`、`docs/HANDOVER.md` 与本记录；合入主干后将由云端 `build-pc`/`build-apk` 统一出包更新 PC 与手机运行包。

## chore(web,docs): 清理 4 处 React lint 告警、归档 CHANGELOG 2026-12-14 条目并收口 Wave 3 交接（2026-12-21 第七百六十二笔）

执行 AI：Gemini 4 Neon（超高思考强度，主控协调与 PR 集成）+ Gemini Helium（极高思考强度，Swarm polish-w25 Web lint 清理、CHANGELOG 归档与交接同步）

- **PR #96 终版合入凭证补录（Wave 2，不改写历史正文）**：[PR #96](https://github.com/Surtr42u/qimeng-media/pull/96) 已全绿合入 **`master@c498e12a`**（终版 `2d5a3294`：`ci` [`50754881350`](https://github.com/Surtr42u/qimeng-media/actions/runs/50754881350) **7/7 ✓**、`docs` [`50754881364`](https://github.com/Surtr42u/qimeng-media/actions/runs/50754881364) **2/2 ✓**、`security` [`50754881375`](https://github.com/Surtr42u/qimeng-media/actions/runs/50754881375) **7/7 ✓**、`ai-api-pilot` [`50754881295`](https://github.com/Surtr42u/qimeng-media/actions/runs/50754881295) **1/1 ✓**）。
- **Web 端 4 处 React lint 告警清理（分支 `chore/web-lint-and-handover-polish`，最小精准修改，零交互回归）**：
  - `web/src/components/maintenance/DuplicateAssetRow.tsx`、`web/src/components/author/AuthorAvatar.tsx`：改用惰性初始化 `useState(() => typeof IntersectionObserver === 'undefined')` 并在 `useEffect` 早退，消除 effect 内同步 `setVisible(true)` 的级联渲染告警；
  - `web/src/pages/RanksPage.tsx`：将 `?? []` 收进 `useMemo` 并清理未再使用的局部变量 `tags`/`authors`，消除依赖抖动告警；
  - `web/src/hooks/use-client-logs.ts` 提取 `diagnosticBundleDetailQueryOptions` 并新增 `useFetchDiagnosticBundleDetail`（基于 `queryClient.fetchQuery`，遵守 `web/tests/architecture.test.ts` AST 边界）；`web/src/components/maintenance/DiagnosticBundlesPanel.tsx` 移除 `downloadTargetId` 状态与 `useEffect` 内同步 `setDownloadTargetId(null)`，改在 `handleDownload` 异步拉取后触发 `triggerJsonDownload` + `toast`（以 `downloadingId` 维护防连点与「准备中…」状态，下载未缓存包时照旧展开时间线并共享 Query 缓存/同飞去重）。
- **CHANGELOG 分期归档与 Wave 3 交接收口**：将本文件最旧 4 笔 2026-12-14 条目（第七百五十三～七百五十六笔）原样归档至 [`docs/history/CHANGELOG-20261214.md`](history/CHANGELOG-20261214.md) 并登记 [`docs/history/INDEX.md`](history/INDEX.md)，消除 35 KB 体积软提醒；更新 [`docs/HANDOVER.md`](HANDOVER.md) 将 Wave 2 更新为已合入 `master@c498e12a` 并收口 Wave 3 精确入口（Phase 2b 可开工、`tools/ai_maintenance/` 大文件/`TEST_ONLY`/描述压缩、Dependabot 3 条 `web/package-lock.json` 中低告警、播放器大文件/`OBS-2`/仓外/NAS 项及三端运行包仍保持 `061ef641`）。
- **验证与边界**：本地按约定不跑 `npm install`/`npm test`，已实跑 `python -X utf8 tools/check_docs.py --base master` 与 `python -X utf8 tools/check_privacy.py`；Web 构建、Lint、AST 边界与单测交云端 GitHub Actions CI 复验；未触碰 `8420` 真库、`qimeng-data/`、`emulator-5554` 及主工作区未跟踪文件。

## refactor(tools,docs): 第二波 AI 可维护性加固——死代码清理、三大超长模块拆分、duplicate_ignores 对齐与防漂移守卫（2026-12-21 第七百六十一笔）

执行 AI：Gemini 4 Neon（超高思考强度，主控协调与 PR 集成）+ Gemini 4 Neon（高思考强度，Swarm ai-audit-w2 架构审计、ai-dup-cleanup-w2 死代码清理与 duplicate_ignores 对齐、verifier-w2 独立只读终审）+ Gemini Helium（极高思考强度，Swarm ai-split-w2 三大模块拆分与 ai-polish-w2 文档台账同步）

- **PR #95 终版合入凭证补录（Wave 1，不改写历史正文）**：[PR #95](https://github.com/Surtr42u/qimeng-media/pull/95) 已全绿合入 **`master@5595a0b1`**（终版 `19c5d613`：`ci` [`50751320657`](https://github.com/Surtr42u/qimeng-media/actions/runs/50751320657) **7/7 ✓**、`docs` [`50751320646`](https://github.com/Surtr42u/qimeng-media/actions/runs/50751320646) **2/2 ✓**、`security` [`50751320626`](https://github.com/Surtr42u/qimeng-media/actions/runs/50751320626) **7/7 ✓**、`ai-api-pilot` [`50751320694`](https://github.com/Surtr42u/qimeng-media/actions/runs/50751320694) **1/1 ✓**）。
- **交付范围（PR #96，Wave 2，分支 `chore/wave2-ai-maintainability`，已同步主干至 `1a1132e0`，已验证代码 SHA `456c5d99`，零 Go/OpenAPI/SQL/Migration 变更）**：
  - **第二轮死代码清理与误导提示修复（`ai-dup-cleanup-w2`）**：按 AST 全仓可达性清理 `tools_author.py`、`tools_asset.py`、`tools_media.py`、`tools_query.py`、`tools_trash.py`、`targets.py` 共 6 文件死代码（净减 **~1,580 行**，与 Wave 1 删除的 4 个零引用旧脚本 1,260 行累计净减 **~2,840 行**），保留必留复用及 `TEST_ONLY` 旧单测符号；修复 `errors.py`（`source_in_library_root` 指引）与 `catalog.py`/`cli.py` 两处过时示例/死链。
  - **三大超长模块 Facade 拆分（`ai-split-w2`）**：拆解 `package.py` + `package_doctor.py`、`tools_research_work.py` + `research_work_urls.py` + `research_work_collector.py`、`twitter_engine.py` + `twitter_store.py` + `twitter_actions.py`，顶层符号与单测 monkeypatch 兼容点完整保留，顶层 import DAG 严格无环，并同步补齐 `package.CORE_REQUIRED`。
  - **MCP `duplicate.manage` 对齐 `duplicate_ignores` 与防漂移守卫（`ai-dup-cleanup-w2` / `ai-polish-w2`）**：`ApiClient.delete` 兼容可选 `query`；`duplicate.manage` 新增 `ignores`（只读查看免确认）、`ignore`（批量允许整组/单对，`dryRun=true`）与 `unignore`（幂等撤销单对，`dryRun=true`），写操作维持服务端管理员会话独占（AI 凭据透传 403 `FORBIDDEN_SCOPE` + `nextAction`）；规则包升至 **`2026-12-21.1`**（`tools/list` `15,575 B / 4,450 tokens`，上限 `4,500`）；`test_ai_contract_consistency.py` 增 3 项轻量守卫（禁孤儿 `tools_*.py`、19/19 工具对真实 OpenAPI `supported`、`TASK_ALIASES` playbook 存在性）；全仓测试与权威文档版本对齐 `2026-12-21.1`（`docs/HANDOVER.md` 原位收敛 Wave 3 续接清单）。
- **独立终审、云端实证与现行边界**：`verifier-w2` 独立只读审查确认 **0 P0 / P1 / P2 可确认缺陷**并放行；代码 SHA `456c5d99` 取得四条云端工作流 **17/17 全部通过**：`ci` [`50752711133`](https://github.com/Surtr42u/qimeng-media/actions/runs/50752711133) **7/7 ✓**、`docs` [`50752711124`](https://github.com/Surtr42u/qimeng-media/actions/runs/50752711124) **2/2 ✓**、`security` [`50752711121`](https://github.com/Surtr42u/qimeng-media/actions/runs/50752711121) **7/7 ✓**、`ai-api-pilot` [`50752711105`](https://github.com/Surtr42u/qimeng-media/actions/runs/50752711105) **1/1 ✓**。本批未改 OpenAPI/Schema，未更新三端本机运行包（仍保持 `061ef641`），未触碰 `8420` 真库与 Android 设备。

## AI 署名约定（沿用旧项目 QimengMedia 惯例）

- 每个变更条目标注实际执行该改动的 AI 模型完整名称与变体（如 GPT-6.1 Sol），以会话元数据或用户明确确认为据；Codex 仅作工具/客户端说明，不能代替模型名，具体版本也不能简写成模型系列。无法确认时注明未知，禁止猜测。
- 署名补全（2026-10-26，用户明确确认）：2026-10-20～26第五百四十八至第五百七十四笔、第五百八十九至第六百二十五笔原标未知，共64笔，补为GPT-6.1 Sol；原主代理/复核/GLM-5.3原实现分工及工具标记保留。该依据是用户本轮确认，不伪称已从运行时独立读取；本会话后续交付在此确认范围内沿用。
- 每个条目单独署名；多 AI 协作时各条目自行署名。
- 子代理执行的工作标注"（执行子代理）"，主对话直接完成的标注"（主代理）"。
- 署名自查（2026-09-05 补）：每条变更由执行会话先确认自身实际运行模型的真实名称再署名（GLM-5.3 与 GLM-5.3-Flash 是两个不同模型名），禁止沿用上一会话或上一条目的署名行；历史条目真实署名不动。
- 署名补全（2026-10-23，用户明确确认）：2026-10-22 第五百七十五至第五百八十四笔原标未知，补为 GPT-6.1 Sol；各笔执行分工和历史验证边界不变。
- 署名更正（2026-10-20，用户明确确认）：2026-10-19～20 的第五百三十八至第五百四十五笔原误署 GPT-6 或仅署 Codex，统一更正为 GPT-6.1 Sol；保留各条主代理/执行子代理及复核分工。
