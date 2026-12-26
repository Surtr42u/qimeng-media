## perf(server,tools,docs): 面向 DXP4800 Plus/PC 回调后端性能参数、新增 Migration 0032 覆盖索引并升级 MCP Keep-Alive 连接池与 2026-12-26.1 规则包（2026-12-26 第七百七十六笔）

执行 AI：Gemini Neon（高思考强度，蜂群主控、`w-nas-perf` 后端调优与 Migration 0032、`verifier-2` 独立只读终审、现网图集标签收拢与 PC 装机）+ Gemini Helium（极高思考强度，`w-mcp-opt` MCP Keep-Alive 连接池与 13 根图集标签规则升级）

- **前序主干合入与现网交付补录（不改写历史正文）**：[PR #108](https://github.com/Surtr42u/qimeng-media/pull/108) 取得全部 **16/16** 云端门禁通过（`ci` [`51965589031`](https://github.com/Surtr42u/qimeng-media/actions/runs/51965589031) **7/7 ✓**、`security` [`51965589003`](https://github.com/Surtr42u/qimeng-media/actions/runs/51965589003) **6/6 ✓**、`docs` [`51965589109`](https://github.com/Surtr42u/qimeng-media/actions/runs/51965589109) **2/2 ✓**、`ai-api-pilot` [`51965589001`](https://github.com/Surtr42u/qimeng-media/actions/runs/51965589001) **1/1 ✓**），合入 **`master@32fb61ae`**；已冷备旧版至 `build/prev-21cb2d9e-20261226.local/` 并部署云端 `build-pc` [`51967305385`](https://github.com/Surtr42u/qimeng-media/actions/runs/51967305385) ✓（`124/124` SHA-256 核验，`:8420` 升级至 `0.2.3+32fb61ae235b`）；云端 `build-apk` [`51967310270`](https://github.com/Surtr42u/qimeng-media/actions/runs/51967310270) ✓ 已落盘 `build/apk-32fb61ae-20261226.local/app-release.apk` 待真机插线直覆安装；现网经在线热备（`build/pre-tag-reorg-20261226.local/`）与官方 API 完成图集顶层标签 **`53 → 13`** 收拢（总 84 标签、713 资产祖先回填、`0` 缺失、`integrity_check = ok`）并经 `POST /api/v1/ai-clients/clean-retired-scopes` 清理 4 条活跃凭据退役 scope 与吊销 2 条纯退役旧凭据。
- **面向绿联 DXP4800 Plus（6 线程 / ≥8 GB DDR5）与 PC 的后端回调与 Migration `0032`（零 OpenAPI 变更）**：
  - `server/internal/store/store.go`（+ `store_test.go`）：回调 `pageCacheKiB` 至 `32000`（32 MiB/连接）、连接池放宽至 `8` 开/`4` 闲/`10m` 空闲回收，保持 `WAL`、`synchronous(FULL)`、`busy_timeout(15000)`、`_txlock=immediate`、`foreign_keys(1)` 与 `journal_size_limit(64 MiB)` 不变；
  - `server/internal/thumbnail/ffmpeg.go`（+ `protocol_test.go`）：`ffmpegThreadsForCPUs` 改为核数阶梯（≤2→1、3–4→2、5–8→3、≥9→4）；`server/internal/httpapi/facets.go` 将 `facetQueryConcurrency` 放宽至 `6`（与 `maxOpenConns=8` 对齐，六维聚合零排队）；
  - 新增只增 Migration `0032`（`server/migrations/0032_view_events_recommend_index.{up,down}.sql`）：创建覆盖索引 `idx_view_events_recommend_cover (asset_id, day, kind, seconds, started_at)`，经 `EXPLAIN QUERY PLAN` 实证将推荐冷算（`ListAssetsRecommend*`/`ListDatedViewEvents*`）与 6 组多信号推荐搜索查询全部转为 `USING COVERING INDEX`（零回表、零临时 B-tree）且其余 8 组查询族零退化；新增 `server/internal/store/db/recommend_plan_test.go` 锁定执行计划。
- **MCP 平台升级至 `2026-12-26.1`（Keep-Alive 连接池 + 5 处写后 `nextAction` 闭环 + 分级自进化规范教程）**：
  - `tools/ai_maintenance/client.py`：引入纯 Python 3.13 标准库线程安全 `_ConnectionPool`（`HTTPConnection`/`HTTPSConnection` 复用、流式上传 `Content-Length` 边界防 HTTP 帧失步、零 3xx 重定向跟随、默认 HTTPS 证书校验、`ssl.SSLEOFError`/`SSLZeroReturnError` 仅对幂等 `GET`/`HEAD` 单次重试、`BaseException` 立即回收套接字、100% 兼容自定义 `opener` 注入），新增 `tools/test_ai_client_keepalive.py`（16 组真实回环 `HTTP/1.1` 与边界单测）；
  - `tools/ai_maintenance/{tools_author_v2.py,tools_asset.py,tools_ingest_v2.py,tools_organize.py,twitter_actions.py,recipes/author.*.json}`：补齐 5 处写后条件化 Just-in-Time `nextAction` 闭环——① `author.upsert(create|profile)` 设/改非空 `avatarUrl` 必提醒 `research.tool(avatar_fetch)` → `author.avatar.update(..., verifyReadback=true)`；② `asset.update` 建扁平新根标签告警复用 13 根 L2/L3 子标签；③ `asset.ingest` 常规缺作者/标签或 COS 回读/头像提醒；④ `asset.organize` 系列改名回写 `characters` 与字幕警告提醒；⑤ `twitter.archive(push)` 补 COS `xProfile` 与离线头像提醒；
  - `tools/ai_maintenance/{EVOLUTION_GUIDE.md,rules.json,guides.py,versions.py,README.md}`：规则包升至 `2026-12-26.1`，新增面向能力参差 AI 的分级自进化教程 `EVOLUTION_GUIDE.md`（层级 A 纯对话/轻模型仅输标准 5 字段「MCP 纠偏提案卡」防改坏，层级 B 代码会话按 6 步 SOP 优先补 `nextAction` 并过 4 条硬门禁）并在 `guide("overview")` 挂常驻 1 句钩子，全部 11 场景 `guide(scene)` 仍 `<= 2,048 B UTF-8` 且 `tools/list` 维持 `19` 工具 / `4,191 tokens`。
- **文档与验证**：同步 `AGENTS.md`、`server/README.md`、`deploy/README.md`、`tools/README.md`、`docs/ARCHITECTURE.md`、`docs/HANDOVER.md`、`docs/CAPABILITY_MAP.md`、`docs/PROJECT_PLAN.md`、`docs/AI_PLATFORM_{TASKBOOK,OPERATIONS,API_GAPS}.md`、`docs/domain/{migration,thumbnails}.md`、`docs/adr/INDEX.md` 与本记录；本地已实跑 `gofmt`、`tools/check_docs.py`、`tools/check_migrations.py`、`tools/check_privacy.py`、Python 内存 SQLite 32 迁移与 `EXPLAIN` 对照及 448 项 MCP 单测，全量编译/单测/安全扫描交由云端 PR 工作流验证。

## feat(api,server,web,app,docs): 修复 Android 筛选分段胶囊居中、升级多信号智能推荐搜索并修正 OpenAPI 过时文案（2026-12-26 第七百七十五笔）

执行 AI：Gemini Neon（高思考强度，蜂群主控、`w-search-api` 服务端/Web/OpenAPI、`tag-analyst` 只读标签树分析与 `verifier` 独立只读终审）+ Gemini Helium（极高思考强度，`w-android` Android 胶囊居中修复与推荐搜索升级）

- **Android 筛选分段胶囊居中修复（`:core:ui`）**：根治 `ModalBottomSheet` 继承 `bodyLarge`（`lineHeight=24.sp`、`letterSpacing=0.5.sp`、`includeFontPadding=true`）导致 24dp/28dp 紧凑胶囊中文字垂偏与偏左的问题——`QimengSegmentedPill`（覆盖「含任一/含全部」「降序/升序」「视频标签/图集标签」）与 `QimengFilterSheetTags` 工具栏（「显示隐藏」「+ 添加」）显式设定紧贴行高、`letterSpacing = 0.sp`、`TextAlign.Center` 与 `LineHeightStyle(Center, Trim.Both)`，并将 `TAG_MODE_SEGMENTED_WIDTH` 放宽至 `120.dp` 兼顾放大字号。
- **空态推荐搜索升级为 16 条多信号智能混排（Go + SQL + Web + Android）**：
  - **服务端与 SQL（零新迁移）**：`suggestions.sql` 6 组加权查询升级为单次预聚合（全量 `open/play` + 近 30 天 `open/play` 与封顶 `dwell` 停留 + `favorites` 收藏 + `likes` 点赞）；`suggestions.go` 引入 70% 多信号个人偏好 + 30% 质量冷启动探索（优先 `asset_count >= 2` 未看/低频项）、跨维大小写不敏感去重、同父标签家族 `<= 2` 条上限、随机起始维轮询及 `limit=16` 下 4–5 条标签配额，补齐回归单测；
  - **双端交互**：Web（`use-suggestions.ts`、`TopBar.tsx`、`glass.css`）与 Android（`SearchViewModel.kt`、`SearchScreen.kt`、`SearchViewModelTest.kt`）空态推荐上限由 10 提至 **16**（输入联想保持 10）、保留服务端加权排序（移除 Android 空态 `.sortedShortestFirst()`）并双端提供「换一批」刷新（含代际防乱序与禁用态反馈）。
- **OpenAPI 过时文案对齐与云端代码生成回收**：修正 `api/openapi.yaml` 3 处过时描述（内置出处组 `130 → 133` 同步 `source_groups*.go` 注释、`cosOnly` `十维打分 → 动态自适应推荐算法 v2`），同步 `/api/v1/search/suggestions` 协议说明；经云端 `codegen.yml`（Run [`51964809488`](https://github.com/Surtr42u/qimeng-media/actions/runs/51964809488) ✓）回收 `api/sdk.lock` 与 `server/internal/store/db/suggestions.sql.go`。
- **文档同步与验证**：同分支合入前序第七百七十四笔全仓文档现态对齐，并同步 `docs/domain/filtering.md`、`docs/GUIDE_UI.md` 与本记录；独立只读 `verifier` 终审结论 `PASS`（0 P0/P1/P2）；本地已跑 `tools/check_docs.py`、`tools/check_migrations.py`、`tools/check_privacy.py` 与 Python 内存 SQLite 31 迁移 + `EXPLAIN QUERY PLAN` 校验，全量编译/单测/lint 交由 GitHub Actions PR 工作流验证；零触碰 `8420` 真库写操作与 `emulator-5554`。

## docs(repo): 巡查并对齐全仓现行文档至 master@21cb2d9e / schema 0031（2026-12-26 第七百七十四笔）

执行 AI：Gemini Helium（极高思考强度，主代理巡查与跨文档现态对齐）

- **过时描述修正与现态对齐**：
  - **交接、能力与计划基线**：[`HANDOVER.md`](HANDOVER.md) 补齐 [PR #107](https://github.com/Surtr42u/qimeng-media/pull/107)（`master@21cb2d9e`）并区分已装机产物（PC/桌面 `29a50b3e`、Android `303e6b45`）与已合入源码待重装内容；[`CAPABILITY_MAP.md`](CAPABILITY_MAP.md) 清除多处停留在 `061ef641`/`dbc84433`/`87a77cca` 与「`OBS-2` 待排查」的旧描述；[`PROJECT_PLAN.md`](PROJECT_PLAN.md) 补记 PR #106/#107 收官状态。
  - **架构与模块代码地图**：[`ARCHITECTURE.md`](ARCHITECTURE.md) 维护日期更新为 `2026-12-26`、`sourcematcher` 内置组数 `130 → 133`（核对 `source_groups_data.go` 实测 133 组），并补齐 `diagbundle`/`buildinfo`/`safego` 三包；[`server/README.md`](../server/README.md) 补齐 `internal/libraryrevision/`；[`desktop/README.md`](../desktop/README.md) 补齐 `diag.rs`；[`SECURITY.md`](SECURITY.md) 代码落点补齐 `endpoint_resolve.rs`。
  - **API / 领域 / 外部 AI 文档与历史外观留档**：[`docs/api/browse.md`](api/browse.md) 内置组数 `130 → 133`；[`docs/api/files.md`](api/files.md) 将 `asset.ingest(mode='upload')` 由旧「单文件纯上传、静默忽略元数据」对齐至现行批量 ≤100 项 + 自动串联 `asset.update` 与 `status="partial"`；[`docs/domain/authors.md`](domain/authors.md) 将 COS 推荐流说明由旧「十维打分」对齐至动态自适应推荐算法 v2；[`docs/domain/migration.md`](domain/migration.md) 历史迁移范围 `0001–0029 → 0001–0031`；[`docs/ANDROID_UI_TASKBOOK.md`](ANDROID_UI_TASKBOOK.md) 现行日间底色 `#F1F2F4 → #F7F8FA`；[`AI_PLATFORM_API_GAPS.md`](AI_PLATFORM_API_GAPS.md) 对齐 `schema 0031` / `ADR-0060` 并将 `tag.write` 收窄描述为仅创建（`PATCH`/`DELETE` 管理员独占）；[`AI_PLATFORM_TASKBOOK.md`](AI_PLATFORM_TASKBOOK.md) 与 [`AI_PLATFORM_OPERATIONS.md`](AI_PLATFORM_OPERATIONS.md) 更新为已合入主干状态并清除过期任务书与旧 SHA 引用。
- **范围边界与验证**：未改写任何历史档案、`docs/adr/` 或未跟踪本地文件，亦未修改 `api/openapi.yaml` 以避免无云端 `codegen.yml` 时破坏 `api/sdk.lock`（记录其 3 处描述词旧文案留待下次协议变更顺带更新）；已实跑 `python -X utf8 tools/check_docs.py` 与 `python -X utf8 tools/check_privacy.py`，未执行本地构建/业务测试、未触碰 `8420` 真库与 Android 设备。

## perf(app,server,docs): 落地 OBS-2 视频缓冲隔离与海报态限流、升级双端诊断抓包范围并收敛低算力 NAS 后端 CPU/内存占用（2026-12-26 第七百七十三笔）

执行 AI：Gemini Neon（超高思考强度，蜂群主控、分支集成、终审修补与权威文档同步）+ Gemini Helium（极高思考强度，`w-android-obs2` Android 视频缓冲与诊断升级）+ Gemini Neon（高思考强度，`w-server-perf` 服务端慢请求遥测与 NAS CPU/内存审计优化；`obs2-verifier` 独立只读终审）

- **前序主干合入补录（不改写历史正文）**：[PR #106](https://github.com/Surtr42u/qimeng-media/pull/106) 取得全部 **16/16** 云端门禁通过（`ci` [`51928323396`](https://github.com/Surtr42u/qimeng-media/actions/runs/51928323396) **7/7 ✓**、`security` [`51928323410`](https://github.com/Surtr42u/qimeng-media/actions/runs/51928323410) **6/6 ✓**、`docs` [`51928323451`](https://github.com/Surtr42u/qimeng-media/actions/runs/51928323451) **2/2 ✓**、`ai-api-pilot` [`51928323580`](https://github.com/Surtr42u/qimeng-media/actions/runs/51928323580) **1/1 ✓**），合入 **`master@5594406c`** 并清空全部 6 个 Dependabot PR 与远端残留分支。
- **Android `OBS-2` 低风险定向修补与全量诊断抓包升级（零 OpenAPI 变更）**：
  - `AdaptiveVideoLoadControl` 三档硬顶缓冲放宽至 `24 / 36 / 48 MiB`（维持 `prioritizeTimeOverSizeThresholds = false`），新增 `PlayerScopedAllocator` 按 `PlayerId` 隔离分配记账避免 `PlayerId.PRELOAD` 挤占活跃播放预算，并暴露只读分配观测方法；
  - `DetailPreloadPolicy.eligibleTargets` 新增 `isCurrentVideo` 参数跳过视频海报态下 `>16 MiB` 或 `>4096px` 邻位原图（保留普通图与视频海报），`DetailScreen` 视频海报态将邻位预载并发封顶为 `1`；
  - `DiagnosticDeviceContext` 将精确 `versionCode` 拼入 `appVersion`（如 `0.2.3 (42)`）；`DiagnosticBundleManager` 注入 `SchedulingSignals` 在诊断包末尾追加脱敏 `runtime_telemetry`（仍守 ≤200 条硬顶）；`PlayerBreadcrumbTracker` 新增 3s 实时 `BUFFERING` 协程停顿定时触发、60s 内 ≥2 次连续重缓冲升级（`player_rebuffer_burst`）、`onSeek`（`player_seek`）与遥测透传；`VideoPlayerPool` 接通 `buildPlaybackTelemetry` 与 `onSeek` 并补齐 6 组 JVM 单测。
- **Go 服务端慢请求诊断遥测与面向低算力/紧内存 NAS 的 CPU/内存优化（零 OpenAPI / SQL 迁移变更）**：
  - **慢请求诊断遥测**：`httpapi/metrics_middleware.go` 在 `statusRecorder` 新增 `writtenBytes` 与 `Unwrap()`（严格保留 `io.ReaderFrom` `sendfile` 零拷贝），`httpapi/system.go` `onSlowRequest` 补齐 `bytes`、`clientCanceled` 与条件脱敏 `range`（≤64 字符）；
  - **FFmpeg 线程与并发闸收敛**：`thumbnail/{ffmpeg,blackframe}.go` 全 5 处调用显式传 `-threads`（按 `GOMAXPROCS` 收敛：≤2 核→1、≥3 核→2），`thumbnail/semaphore.go` 将 `genSlots` 封顶为 `1–4`（4 核→3），消除低核 NAS 播流争抢与多核帧缓冲峰值；
  - **SQLite 稳态/峰值内存收敛**：`store/store.go` 严守 `WAL` + `synchronous(FULL)`（ADR-0048）+ `busy_timeout(15000)` + `_txlock=immediate` + `foreign_keys(1)`，单连接 `cache_size` 调至 `-16000`（16 MiB，6 连接峰值 192→96 MiB）、新增 `journal_size_limit(64 MiB)` 并对落盘库设置 `SetConnMaxIdleTime(2m)` 释放空闲连接页缓存；
  - **消除 STW 轮询与后台/热路径减负**：`sysmon/runtime.go` 用零 STW 的 `runtime/metrics.Read` 替代 `runtime.ReadMemStats`；`cmd/qimeng/wire.go` 为 `sysStatusAdapter` 增加 `2s` 短缓存 + `singleflight`；`hashbackfill/worker.go` 补 `15s` 进度缓存与 `256 KiB` 复用拷贝缓冲；`scanner/scanner.go` 对已过父目录校验的未变更普通文件跳过全祖先 `Lstat+Readlink`（目录与新/变文件仍全量 `PathWithinRoot`）；`perceptualhash/hash.go` 合并单遍灰度降采样并增加 `*image.YCbCr` 逐位一致快路径；`store/recommend_inputs.go` 与 `recommendfeed/page.go` 优化切片平铺分配与零分配时间戳快路径（不改任何 SQL 或推荐公式常量），同步补齐各包单测。
- **文档与验证**：同步更新 `android/README.md`、`server/README.md`、`deploy/README.md`、`docs/OBSERVABILITY.md`、`docs/HANDOVER.md` 与本记录；本地已执行 `gofmt`、`tools/check_docs.py` 与 `tools/check_privacy.py`，全量编译、单测、lint 与安全扫描由云端 PR 工作流验证，零触碰 `8420` 真库与 `emulator-5554`。

## chore(deps,desktop,docs): 合批升级全部 6 项 Dependabot 依赖、随 Tauri 2.13.0 退役 ADR-0047 本地 glib 补丁并登记生产库 sidecar 标签植入结项（2026-12-26 第七百七十二笔）

执行 AI：Gemini Neon（超高思考强度，受控 sidecar 标签植入与核验、6 项 Dependabot 依赖升级审阅、ADR-0047 退役与任务书归档）

- **前序主干合入与手机装机补录（不改写历史正文）**：[PR #105](https://github.com/Surtr42u/qimeng-media/pull/105) 终版 `3f4cc10b` 取得 `ci` [`51923646826`](https://github.com/Surtr42u/qimeng-media/actions/runs/51923646826) **7/7 ✓**、`docs` [`51923646805`](https://github.com/Surtr42u/qimeng-media/actions/runs/51923646805) ✓、`ai-api-pilot` [`51923646886`](https://github.com/Surtr42u/qimeng-media/actions/runs/51923646886) ✓，合入 **`master@303e6b45`** 并清理实验分支；随主干触发 `build-apk` [`51925659485`](https://github.com/Surtr42u/qimeng-media/actions/runs/51925659485) ✓ 并通过 USB 静默保留数据覆盖安装至真机 `NX721J`（`versionCode=42`，`Success`，未触碰 `emulator-5554`）。
- **生产库双域内置层级标签 sidecar 受控植入（`T-02` / §4.5 结项）**：先 `--dry-run` 预检确认 0 跳过后，执行 `qimeng-server.exe import-tag-sidecar --apply` 自动生成 `0600` 在线热备至 `build/pre-sidecar-20261226.local/qimeng-pre-sidecar.db`（`58,712,064` 字节 + `.sha256`），单事务成功植入图集 **77 标签 / 24 层级边 / 4,923 绑定（713 资产，含 `后入→后入式`、`束缚→拘束` 归一）** 与视频 **12 子标签（总计 37 视频标签 / 12 层级边 / 含 `连体丝袜`）**；只读校验 `PRAGMA integrity_check = ok`，跨类全文检索（`丝袜`、`黑丝`、`过膝靴`、`全裸`）与 `:8420` 现网服务即时生效；已结项任务书归档至 [`docs/history/NEXT_PHASE_TASKBOOK-ARCHIVE-20261226.md`](history/NEXT_PHASE_TASKBOOK-ARCHIVE-20261226.md)。
- **全部 6 项 Dependabot 依赖合批升级与 `ADR-0047` 正式退役（取代 PR #66/#67/#68/#79/#80/#103）**：
  - Web：`es-toolkit 1.52.0 → 1.54.0`（修复 `npm-vulnerabilities (web)` 高危告警）、`lucide-react 1.59.0 → 1.94.0`；
  - 服务端：`github.com/shirou/gopsutil/v4 v4.26.9 → v4.26.11`（含间接 `purego v0.11.3`、`perfstat`）；
  - 桌面壳：`@tauri-apps/cli 2.12.4 → 2.12.6`、`tauri 2.12.5 → 2.13.0`（上游 GTK 链原生升级至安全版本 **`glib 0.22.11`**）；
  - CI Actions：`.github/workflows/{ci,build-apk}.yml` 升级 `gradle/actions/setup-gradle` `v6.4.0 → v6.4.1`（固定完整 40 位 SHA `8da46b539cd8fe6ab27ca75128919a18d757604c`）；
  - **整件退役 `ADR-0047`**：按 `ADR-0047` 退役条件，移除 `desktop/vendor/`（121 文件 `glib 0.18.5` 补丁快照）、`desktop/src-tauri/Cargo.toml` `[patch.crates-io]`、`desktop/src-tauri/Cargo.lock` 残留 `[[patch.unused]]`、`tools/check_glib_patch.py`、`tools/test_check_glib_patch.py`、`tools/check_docs.py` 特例与 `.github/workflows/security.yml` `glib-regression` 专属门禁，继续由 `cargo-audit` 常规守护。
- **文档与验证**：同步更新 `AGENTS.md`、`README.md`、`llms.txt`、`desktop/README.md`、`tools/README.md`、`docs/SECURITY.md`、`docs/ARCHITECTURE.md`、`docs/HANDOVER.md`、`docs/CAPABILITY_MAP.md`、`docs/PROJECT_PLAN.md`、`docs/adr/0047-glib安全补丁回移植.md`、`docs/adr/INDEX.md`、`docs/history/INDEX.md` 与本记录；本地已跑 `python -X utf8 tools/check_docs.py`、`python -X utf8 -m unittest discover -s tools -p 'test_check_docs.py'` 与 `python -X utf8 tools/check_privacy.py`，全量编译、单测与依赖安全门禁由云端 PR 工作流验证。

## feat(api,server,web,app,docs): 三端 Obsidian Clean UI/UX 全面优化、全维度数据统计升级与 Android 实机体验收口（2026-12-26 第七百七十一笔 · PR #105）

执行 AI：Gemini Neon（超高思考强度，蜂群主控、跨端统计联调、PC/桌面/Android 出包装机与 Android 实机收口）+ 多子代理（三端 UI/UX 与统计并行实现及独立只读审查）

- **前序主干合入补录（不改写历史正文）**：[PR #104](https://github.com/Surtr42u/qimeng-media/pull/104) 已合入 **`master@00e4df8d`**（schema `0031`、`ADR-0060`、Android `versionCode=42`）。
- **协议与全维度统计扩展（OpenAPI + Go 服务端，零数据库迁移变更）**：
  - `api/openapi.yaml` 扩展 `StatsOverview` 新增 `libraryHealth`（静态库存已看/未看/作者/标签/待整理覆盖）、`engagement`（收藏/点赞存量与窗口新增）与 `libraryGrowth`（窗口新入库文件数与容量），经云端 `codegen.yml` 回收 `api/sdk.lock` 与 `server/internal/store/db/daily_stats.sql.go`；
  - 服务端 `server/internal/httpapi/stats*.go` 接入三组聚合查询并补齐回归单测，同步扩展 `tools/ui-preview/` 离线隔离预览夹具。
- **Web / 桌面端 Obsidian Clean 视觉与交互升级**：
  - 统一明暗双套 Obsidian Clean 清爽底幕、滑动小胶囊分段导航、`Ctrl+K`/`Cmd+K` 全局命令面板与顶部紧凑两行轻玻璃筛选栏；
  - 维护页保持顶部实时系统监控卡位置不变，下置 5 大高频维护入口与折叠补算就绪条；维护/榜单/回顾/编辑子页统一标题上方 `← 上级页` 返回头；设置页支持日夜滑动胶囊实时切主题；数据页与浏览回顾接入库健康进度条、互动与入库增长、常看 Top 5、环比徽标与近 90 天热力图。
- **Android 实机深度打磨与体验收口（严禁在手机端展示服务端硬件监控）**：
  - **配色与质感**：保留 Obsidian Clean 干净底幕（日 `#F7F8FA`/`#FFFFFF`、夜 `#111216`/`#181A20`），将全局 `primary` 回归温和中性墨灰/珠白（`#2B2E38`/`#DCE0EC`），柔蓝 `#53A4E8` 专用于进度条与数据可视化点缀，消除满屏刺眼蓝字/蓝图标；
  - **统计体验**：主页独立展示「库健康与互动」卡，分布统计详情聚焦类型与来源构成不再重复呈现（移除冗余 `StatsLibraryDetailCards.kt`）；`StatsViewModel.onVisible()` 在已有数据时改走 `loadRange(..., silent = true)` 静默刷新并缓存折线列表，根治子页返回重建趋势图闪烁卡顿；
  - **万能筛选面板紧凑一屏化**：`QimengFilterSheet` 合并「顺位（降序/升序）」至排序方式标题行右侧、合并「标签模式（含任一/含全部）」至标签标题行右侧、将「+ 添加」收进标签作用域工具栏右侧、统一播放次数文案与 `28dp × 9dp` 紧凑胶囊间距并补充顶栏草稿激活计数 `AlbumPanelDraft.activeFilterCount()`；
  - **详情原图居中锁定**：`QimengMotion.detailEnter`/`detailPopExit` 改用纯淡入淡出避免过渡缩放污染 `AndroidView(ZoomImageView)` 窗口坐标，`ZoomImageView` 仅在放大沉浸态触发 `preserveScreenPosition` 并在复位同步锚点，根治大图初入向右下方偏移错位（补 `ZoomResizePolicyTest` 与 `StatsViewModelTest`/`AlbumPanelFilterTest` 单测）。
- **装机现状、验证与文档同步**：
  - **PC + Tauri 桌面壳**：2026-12-26 已冷备旧版 `dbc84433`（`schema=30`）至 `build/prev-dbc84433-20261226.local/` 并在隔离副本演练 `0030 → 0031` 迁移通过后，完成 `29a50b3e` 云端产物部署（`build-pc` [`51912485307`](https://github.com/Surtr42u/qimeng-media/actions/runs/51912485307) ✓ 124/124 SHA-256 校验通过；`build-desktop` [`51912490981`](https://github.com/Surtr42u/qimeng-media/actions/runs/51912490981) ✓），现网 `qimeng.db` `integrity_check = ok`、`schema_migrations = (31, 0)`；
  - **Android 真机（`NX721J`）**：前序 `e39a9407`（`build-apk` [`51918022204`](https://github.com/Surtr42u/qimeng-media/actions/runs/51918022204) ✓）已 USB 实机验收，本批合入主干后随主干云端 `build-apk` 出包覆盖安装（零触碰 `emulator-5554`）；
  - 同步更新 `README.md`、`docs/GUIDE_UI.md`、`android/README.md`、`web/README.md`、`docs/api/engagement.md`、`tools/README.md`、`tools/ui-preview/README.md`、`docs/HANDOVER.md`、`docs/CAPABILITY_MAP.md`、`docs/PROJECT_PLAN.md` 与本记录；本地已跑 `python -X utf8 tools/check_docs.py` 与 `python -X utf8 tools/check_privacy.py`，编译/单测/lint 由 PR #105 云端工作流验证。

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

- **新增现行总控任务书**：创建 [`docs/NEXT_PHASE_TASKBOOK.md`](history/NEXT_PHASE_TASKBOOK-ARCHIVE-20261226.md)（后已归档），完整冻结经用户 2026-12-25 逐项拍板的 8 项裁决（`T-01`–`T-08`）、分波次 `/swarm` 无冲突任务卡、前置探路精确源码落点与验收清单，涵盖双域内置层级标签（`video`/`image` 含动图，Migration `0031` + 隐标签 + 删父 3 策略 + 跨类搜索 + 受控 sidecar 导入 CLI + MCP 支持 + `ADR-0060`）、搜索框 6 维加权补全/空态推荐、自适应动态智能推荐算法 v2 + 3 模式精简（去 9 小数滑块、严守常规/COS 物理隔离）、Web 详情 `goNeighbor` 返回逻辑修复及全场景多 Wi-Fi/端口占用/未来穿透网络连通（Go 短备选端口池、Android 同 `instanceId` 多端点池与 Wi-Fi UDP 自愈、Tauri 直接启动追端口）。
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

## AI 署名约定（沿用旧项目 QimengMedia 惯例）

- 每个变更条目标注实际执行该改动的 AI 模型完整名称与变体（如 GPT-6.1 Sol），以会话元数据或用户明确确认为据；Codex 仅作工具/客户端说明，不能代替模型名，具体版本也不能简写成模型系列。无法确认时注明未知，禁止猜测。
- 署名补全（2026-10-26，用户明确确认）：2026-10-20～26第五百四十八至第五百七十四笔、第五百八十九至第六百二十五笔原标未知，共64笔，补为GPT-6.1 Sol；原主代理/复核/GLM-5.3原实现分工及工具标记保留。该依据是用户本轮确认，不伪称已从运行时独立读取；本会话后续交付在此确认范围内沿用。
- 每个条目单独署名；多 AI 协作时各条目自行署名。
- 子代理执行的工作标注"（执行子代理）"，主对话直接完成的标注"（主代理）"。
- 署名自查（2026-09-05 补）：每条变更由执行会话先确认自身实际运行模型的真实名称再署名（GLM-5.3 与 GLM-5.3-Flash 是两个不同模型名），禁止沿用上一会话或上一条目的署名行；历史条目真实署名不动。
- 署名补全（2026-10-23，用户明确确认）：2026-10-22 第五百七十五至第五百八十四笔原标未知，补为 GPT-6.1 Sol；各笔执行分工和历史验证边界不变。
- 署名更正（2026-10-20，用户明确确认）：2026-10-19～20 的第五百三十八至第五百四十五笔原误署 GPT-6 或仅署 Codex，统一更正为 GPT-6.1 Sol；保留各条主代理/执行子代理及复核分工。
