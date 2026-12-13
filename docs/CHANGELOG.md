## feat(phase6.5): Phase 6.5 体验修复、全链路自然序、内网原图提速与 Android 智能调度/1:1 原图渲染大改（含 OBS-1）（2026-12-14 第七百五十三笔）

执行 AI：Gemini 4 Neon（超高思考强度，主控协调与 CI 收口）+ Gemini 4 Neon（高思考强度，`natsort` / `P6.5-4b` 原图 1:1 瓦片管线 / 独立只读终审）+ Gemini 4 Hydrogen（极高思考强度，Web 搜索叠加与提速 / `P6.5-4a` 调度底座 / `P6.5-4c` 视频复用池与 `OBS-1` / 终审 8 项清偿）

- **交付范围**（[PR #86](https://github.com/Surtr42u/qimeng-media/pull/86)，分支 `refactor/phase-6.5-ux-perf`，基于 `master@3b4daaf9` 至已验证代码 SHA `85dbd137`，零 Schema Migration、零新增外部三方依赖）：
  - **`P6.5-1`（`a28968e9`，`D-21` #1）**：将 `SEARCH_PATH` 纳入 `AssetOverlayGroupLayout` / `OVERLAY_LIST_PATHS`，叠加期冻结 `activeSearch`、`partition`/`type` 同步 URL 并注入批次导航；同步闭环 `CollectionPage` 筛选 URL 保态与 `RanksPage` 批次翻图。
  - **`P6.5-2`（`59c28536` + `codegen` [`49091314975`](https://github.com/Surtr42u/qimeng-media/actions/runs/49091314975) `a67dd460`，`D-21` #2）**：新增纯 Go `server/internal/store/natsort` 注册确定性 SQLite 函数 `qimeng_natural_sort_key`，贯通 `GET /api/v1/assets?sort=name`（兼容 Keyset 游标分页）、目录树、作者作品及 Web/Android 筛选面板「文件名」自然序。
  - **`P6.5-3`（`61f8caf7`，`D-22`）**：Web 卡片 `pointerdown` 详情预取 + 方向感知邻图 `img.decode()` 预载（PC/Web 严守不做 `1024px` 垫底）+ 多标签 `BroadcastChannel`/Web Locks 共享单条 SSE；Go 原图直链附 `v=content_version`（严守 `ADR-0027` 缓存头）、`media.go` 缩略图单次读盘（不跳过 `ADR-0040` 原件复核）、`scanner` 接入 `bgbudget` 与 Linux/NAS TCP 调优文档。
  - **`P6.5-4a`（`36dd0c56`，`D-23` #3/#5 + `OBS-1`）**：Android 落地 `SchedulingSignals`（EWMA 带宽 + `onTrimMemory`/双堆水位 + 交互态）与四级抢占通道 `Lane P0`–`P3`；网格 `PrefetchDiskProbe` 短路 + Fling 暂停；打点改前台 4s 防抖合并并清理退役 `qm-device-apply*` 孤儿任务；详情 SWR / `PUT /progress` 去重原地更新 / 删死接口 `/timeline-tags`；`loadFacets()` 同批去重单飞；冷启预取延迟 4s 让路；双端闭环 `OBS-1` 首页返回刷新门。
  - **`P6.5-4b`（`af58b750`，`D-23` #1/#2/#6）**：覆盖 Coil 3 默认 `4096` 静默缩图（`maxBitmapSize(Size.ORIGINAL)`）；`StatusBarLuminance` 解耦至缓存缩略图/小缩样，恢复 `≤4096px` 静态原图 `allowHardware(true)`；`>4096px` 静态超大图经 `OriginalFileStore`（复用 `image_cache_original_nas`，`OFF` 档走单页即用即删临时文件）+ `BitmapRegionDecoder` / `TileViewportPlanner` 全程 `LAYER_TYPE_HARDWARE` 1:1 像素瓦片渲染（44 MiB 有界 LRU）；彻底去除详情 `1024px` 占位改 `>150 ms` 真实百分比进度环；`MemoryCache` 封顶（≤128/64 MiB）与 `onTrimMemory` 分级修剪；`Lane P1` 动态邻位预热，保留 `P5-6` 双池盘设置。
  - **`P6.5-4c` + 服务端 `OBS-1`（`53544281` + `codegen` [`49122693162`](https://github.com/Surtr42u/qimeng-media/actions/runs/49122693162) `afff9160`，`D-23` #4）**：视频海报态零 `ExoPlayer` + 全局单实例复用池 `VideoPlayerPool`（30s 闲置与 `onTrimMemory` 空闲释放）；独立持久连接池 `@VideoStreamClient`（不挂 `AuthInterceptor`）+ `OkHttpStreamDataSource`；`AdaptiveVideoLoadControl` `24~32 MiB` 字节硬顶（`prioritizeTimeOverSizeThresholds=false`）与重缓冲自动升档；OpenAPI/SSE 新增 `LibraryChangedEvent.metadataOnly` 闭环 `OBS-1` 双端。
  - **独立只读终审与清偿（`5886fa86` / `88bb13d9` / `85dbd137`）**：`p65-verifier` 独立审查确认 Go 与 Web 端 **0 缺陷**，Android 发现的 `0 P0 / 3 P1 / 3 P2 / 2 P3` 全部清偿并复核清零（`ServerEventConsumer` 改无反射 `JsonReader` 免疫 Release R8、瓦片/取色取消零泄漏、`OkHttpStreamEngine` 仅按实际读耗时计 EWMA、`OriginalFileStore` 单写入口、`EventSyncScheduler` `finally` 防锁死、`DetailViewModel` SWR 代际守卫、EXIF tag 5/7 修正与 `inFlightJobs` 按引用移除）。
- **云端验收与现行边界**：代码头 `85dbd137` 取得 **17/17 全绿**：`ci.yml` [`49133222355`](https://github.com/Surtr42u/qimeng-media/actions/runs/49133222355)（7/7 ✓，含 `android` 6m50s 全绿）、`docs.yml` [`49133222681`](https://github.com/Surtr42u/qimeng-media/actions/runs/49133222681)（2/2 ✓）、`security.yml` [`49133222358`](https://github.com/Surtr42u/qimeng-media/actions/runs/49133222358)（7/7 ✓）、`ai-api-pilot.yml` [`49133222430`](https://github.com/Surtr42u/qimeng-media/actions/runs/49133222430)（1/1 ✓）；当前待用户批准合入 `master`，**尚未合入、尚未装机 PC 8420 / Android 真机 / Windows 桌面壳 / 未来 NAS**。

## chore(security): PR #83 合入 master 与上游 Go/Cargo 依赖安全修复（2026-12-13 第七百五十二笔）

执行 AI：Gemini 4 Hydrogen（极高思考强度，Swarm release-ops）

- **PR #83 正式合入 `master`**：[PR #83](https://github.com/Surtr42u/qimeng-media/pull/83)（`c16f2edd` 通过 `ci.yml` [`49087650177`](https://github.com/Surtr42u/qimeng-media/actions/runs/49087650177) 7/7、`docs.yml` [`49088811341`](https://github.com/Surtr42u/qimeng-media/actions/runs/49088811341) 2/2、`ai-api-pilot.yml` [`49087650160`](https://github.com/Surtr42u/qimeng-media/actions/runs/49087650160) 1/1）已解除 Draft 并保留历史合入 `master@b8a8f9fb`（schema `0029`；仍未装机 8420 PC / Android 真机 / Windows 桌面壳 / 未来 NAS）。
- **上游依赖安全修复**（分支 `chore/security-deps-20261213`，基于 `master@b8a8f9fb`）：
  - `server/go.mod` / `server/go.sum`：`go` 从 `1.27.4` 升至 `1.27.5`，`golang.org/x/net` 从 `v0.59.0` 升至 `v0.64.0`（最小关联同步 `golang.org/x/crypto` `v0.57.0 -> v0.60.0`），覆盖 `GO-2026-7037`/`7038`/`7039`/`7049`/`7051`/`7052`；
  - `desktop/src-tauri/Cargo.lock` 与 `desktop/vendor/glib/Cargo.lock`：`serde_json` 从 `1.0.154` 精准升级至 `1.0.157`，覆盖 `RUSTSEC-2026-0649`/`0650`/`0659`（未改动 `desktop/vendor/glib/` 补丁快照）。
- **文档与本地门禁**：同步 `docs/SECURITY.md`、`docs/REFACTOR_RUNBOOK.md`、`docs/HANDOVER.md` 与本记录；本地通过 `check_docs.py` 与 `check_privacy.py`，云端 4 条工作流待 PR 验证。

## feat(phase6): Phase 6 视觉相似图去重（dHash/pHash）全栈落地、审查收口与云端全绿（2026-12-13 第七百五十一笔）

执行 AI：Gemini 4 Neon（超高思考强度，主控协调与收口实现）+ Gemini 4 Neon（高思考强度，独立只读审查）+ Gemini 4 Hydrogen（极高思考强度，台账文档同步）；前序 `3c418c92`–`15c6e935` 阶段提交由当轮阶段子代理（Gemini 4 Neon）完成，全仓文档瘦身 `1c1d61a5` 沿用其既有署名。

- **交付范围**（[PR #83](https://github.com/Surtr42u/qimeng-media/pull/83)，分支 `refactor/phase-6-perceptual-hash`，基于 `master@fe7afaae` 至已验证代码 SHA `ccde5c2c`，仅新增 Migration `0029`，历史迁移 `0001`–`0028` 零改动）：
  - **`P6-1`（`3c418c92` / `47184fde` / `5e8e0b0d` / `1b3d0734`，`D-13`/`D-11`/`D-19`）**：新增 Migration `0029_asset_perceptual_hash`（`asset_perceptual_hashes` 独立表及索引）；落地纯 Go `server/internal/perceptualhash`（`golang.org/x/image v0.48.0`，仅解码 `1024px` 缩略图计算 `dHash64`/`pHash64`、MIH 6 档精确召回与锚点星型聚类、默认排除纯同 SHA-256 组）；`server/internal/phashbackfill` `os.Root(dataDir/thumbs)` P2 限速后台补算；新增只读 `GET /api/v1/duplicates/similar`、`GET /api/v1/system/phash-backfill` 与 `SystemStatus.phashBackfill`，回收云端 `codegen` [`47771575820`](https://github.com/Surtr42u/qimeng-media/actions/runs/47771575820) 并修复 `resample1D`、`dhashZeroEpsilon`、VP8L 样本与迁移单测兼容性。
  - **`P6-2`（`bc6e0f49` / `15c6e935`，`D-13`）**：Web 扩展 `/app/maintenance/duplicates?tab=exact|similar`「相似图候选」标签页与 `MaintenanceOverview` `phashBackfill` 进度卡片（仅人工审阅并引导替换/同指纹合并）；MCP 扩展 `duplicate.manage` 只读 `action="similar"`（`read` scope、无需确认，保持 `merge` 四重红线）。
  - **审查收口（`ccde5c2c`）**：完成全部 6 项收口——修复 `server/internal/perceptualhash/hash_test.go` 超大 PNG 夹具 IHDR IEEE CRC32；`server/internal/httpapi/media.go` `GetMediaThumbAssetId` 改为仅缩略图未命中缓存触发懒生成时调用 `phashBackfill.Notify()` 并补 `TestMediaThumbNotifyOnlyOnLazyGeneration`（`P2-1`）；`server/internal/mediawrite/dedup_similar.go` 过滤陈旧路径前前置判定 `sqlTruncated`（`P3-1`）并在二阶段切换 `keepID` 时校验星型汉明距离上限及补 4 场景单测（`P3-2`）；微调 `PerceptualHashProgressCard.tsx` 截断提示文案（`P3-3`）与对齐 `tools/test_ai_mcp_v4_contract.py` `PerceptualHashProgress` 字段（`P3-4`）。
- **审查、云端验收与现行边界**：
  - `p6-verifier` 独立只读审查结论：**`0 P0 / 0 P1 / 0 P2 / 0 P3`**，满足合入 `master` 放行条件；
  - `ccde5c2c` 云端 GitHub Actions 验收：`ci.yml` [`49085973191`](https://github.com/Surtr42u/qimeng-media/actions/runs/49085973191) **7/7 全部通过**（`openapi` / `server-windows-filing` / `sdk-chain` / `desktop` / `web` / `server` `-race` + lint / `android`）、`docs.yml` [`49085973209`](https://github.com/Surtr42u/qimeng-media/actions/runs/49085973209) **2/2 全部通过**、`ai-api-pilot.yml` [`49085973182`](https://github.com/Surtr42u/qimeng-media/actions/runs/49085973182) **1/1 通过**、`security.yml` [`49085973301`](https://github.com/Surtr42u/qimeng-media/actions/runs/49085973301) **5/7 通过**（`privacy` / `dependency-review` / `npm(web)` / `npm(desktop)` / `glib-regression` 全绿；失败 2 项已逐条核实均为 `master` 既有上游依赖告警：`go-vulnerabilities` 为 Go 1.27.4 标准库 6 项 + `x/net`，零 `golang.org/x/image` 漏洞；`cargo-vulnerabilities` 为桌面端 `serde_json 1.0.154` 3 项，PR #83 未改 Rust 依赖）；
  - **未合入 / 未装机边界**：本收口同步于分支 `p6/docs-close` 更新 `docs/REFACTOR_RUNBOOK.md`、`docs/HANDOVER.md` 与本记录；PR #83 当前处于「全绿待用户批准合入 `master`」状态，**尚未合入 `master`、尚未装机 8420 PC / Android 真机 / Windows 桌面壳 / 未来 NAS**，Phase 6.5 仍为冻结规划，待 PR #83 合入后启动。

## docs(repo): 全仓文档瘦身、代码地图全覆盖、Phase 6.5 规划冻结与文档门禁防漂移加固（2026-12-11 第七百五十笔）

执行 AI：未知（当前会话元数据未暴露实际模型型号；主会话直接完成全仓文档瘦身、历史归档与 `tools/check_docs.py` 门禁增强，未派发子代理）

- **交付范围**（`refactor/phase-6-perceptual-hash` PR #83，纯文档与工具门禁改进，未修改业务运行时代码，零历史删除）：
  - **历史归档与大瘦身**：将已结项 Phase 1–5 重构台账与 8 份旧任务书、6 份长篇交付/变更/现场审计详录完整归档至 `docs/history/` 并重写全部相对链接；活跃文档由 76 份 / 1,554.0 KB 精简至 68 份 / ~725 KB（-53%），消除 `GUIDE_UI.md` 与端 README 三方复制粘贴及 `domain/files.md`/`api/files.md` 中 3 处已退役口径冲突，并完整保留用户确认的「系列作品命名」条款。
  - **代码地图全覆盖与按需目录**：`web/`、`android/`、`server/`、`tools/README.md` 顶部建代码地图表；10/10 活跃领域专题与 7/7 活跃 API 专题顶部统一补齐 `> **代码落点**`；`AI_README_FIRST.md`、`ARCHITECTURE.md`、`SECURITY.md`、`GUIDE_UI.md`、`domain/recommendation.md` 补齐按任务速跳目录，典型 AI 任务按需冷启动读取体积降低 70%–87%。
  - **Phase 6.5 规格冻结与 P6-2/P6-3 对齐**：在 `REFACTOR_RUNBOOK.md` 与 `HANDOVER.md` 固化 2026-12-11 双频（2.4 GHz / 5 GHz）真机只读实测结论与 Phase 6.5（`D-21`–`D-23`、`P6.5-1`–`P6.5-4c`）冻结规格，并融合 `bc6e0f49`/`15c6e935` 的 Phase 6 Web/MCP 文档更新。
  - **防漂移与防回弹门禁**：扩展 `tools/check_docs.py` 增加 `check_code_maps`（强校验代码地图/`代码落点`含花括号路径的磁盘存在性）与 `check_doc_budgets`（核心文档体积软告警），补齐 `tools/test_check_docs.py` 3 项单测，并在 `AI_README_FIRST.md` 写入「现态覆写原则」。
- **验证与限制**：本地通过 `unittest tools/test_check_docs.py`（9 项 OK）、`python -X utf8 tools/check_docs.py`（174 文件 0 错误 0 提醒）与 `python -X utf8 tools/check_privacy.py --mode worktree`（`passed`）；未做本地业务构建，PR #83 云端 `docs`/`privacy` 门禁及 Phase 6 残余收口（`hash_test.go:206` 与 `P2-1`）另行核验。

## refactor(all): Phase 5 出处角色真相化、MCP 两层漏斗重构、原生推特归档与双端体验性能收口（2026-12-07 第七百四十九笔）

执行 AI：Gemini 4 Neon（超高思考强度，协调与小修）+ Gemini 4 Neon（高思考强度，服务端核心/头像/MCP 重构与独立审查）+ Gemini 4 Hydrogen（极高思考强度，Web/Android 体验与性能及文档台账）

- 交付范围（[PR #81](https://github.com/Surtr42u/qimeng-media/pull/81)，分支 `refactor/phase-5-metadata-ai` 已合入 `master@fe7afaae`，基于 `master@ed2c970a` 到最终验证 SHA `dc2dbb1f`，含蓝图定稿 `b893cf6e`；历史迁移 `0001`–`0027` 零改动）：
  - `P5-1`（`c11c61fb` / `642b11a7` / `44fbce04`，`D-12`/`D-18`）：新增 Migration `0028_source_character_truth`（`assets.source_origin`、`asset_characters` 改用暂存表无 `RENAME` 重建并携带非空 `source_name` 与复合主键/FTS 触发器/重立 `VIEW asset_search_text`/双复合覆盖索引 EXPLAIN 断言、`libraries.allowed_media_types`）。
  - `P5-2`（`86315865` / `44fbce04`，`D-12`）：新增 `PUT /api/v1/assets/{assetId}/source-characters` 显式标注与 `resetToInferred`；`explicit` 出处/角色在重扫、改名与自愈中永不被覆盖；词表降级为“兜底 + 别名自动归一”（`NormalizeSource`/`NormalizeCharacter`/`MatchAllEntries`）。
  - `P5-3a` / `P5-3b` / `P5-3c`（`1404488b` / `da240c22` / `782c3cf3` / `2c1eefab` / `dc973e8e` / `f7f8bec8` / `88053887`，`D-01`/`D-02`/`D-18`/`D-19`/`D-20` #8）：
    - **破坏性/退役**：按 `D-02` 整件拆除 `server/internal/maintenance/`、移除全部 `/api/v1/maintenance/*` HTTP 端点、SQL 查询与配置，并清理残留 `maintenance.sql.go` 与 `maintenance_test.go`（`server/` 整阶段净删减 421 行，拆除队列含测试与生成物共删 6,945 行）；历史迁移 `0023` 原样保留，存量 `maintenance.*` AI scope 按 `D-01` 移入 `retiredScopes` 平滑剥离并记 Warn 不阻断；
    - 落地库级 `allowed_media_types` 魔数拦截与 `suggestedLibraries`（含无损替换端）、`GET /api/v1/assets/sequence-gaps`、`POST /api/v1/assets/batch-organize`（≤100 项、`dryRun`、双 `os.Root`/跨库恢复/`LIBRARY_DISABLED`/跨 `kind` 拦截/TOCTOU/`5  字幕` 随迁与回滚）、整批 `ingest-local/batch` 一步带初始元数据与 COS `authorAttach=false` 门禁、`GET /api/v1/assets` 手机收件箱（`missingAuthor`/`sourceOrigin`/`recentDays`）与 `cosOnly`/`includeCos`、`GET /api/v1/authors` `type`/`q` 检索、`GET /api/v1/system/hash-backfill` 进度、按需 JSON `gzip` 与 `bgbudget` 心跳，以及 `PUT /api/v1/authors/{authorId}/profile/avatar` 离线头像缓存写入（魔数 ≤2MiB，解决 TUN fake-IP 502 缺口）；两批云端 `codegen`（`47623851405` / `47669692620`）回收 `api/sdk.lock` 与 `store/db/`。
  - `P5-4a` / `P5-4b` / `P5-4c`（`d1691da8` / `1753edd9` / `0676c497`，`D-16`/`D-18`）：
    - **破坏性/升级**：MCP 工具平台升级 **`3.0.0` / 契约 `4.0.0` / 规则 `2026-12-06.1`**，移除 7 个已退役 `maintenance.*` 工具与旧强制两阶段壳，56→**19** 个高内聚工具（`tools/list` ~13.6KB / `13,600 B`，`P5-4c` 补全 Schema 后 `14,029 B`、≤4,500 tokens，清除 `unavailable` 噪声）；
    - `rules.json` 由 `139,965 B`（本地备份）/ `115,422 B`（基线）缩减至 **`33,965 B`**（缩减 **75.7%**，`P5-4c` 补注后 `34,024 B`）；注入 **11 场景隔离 `guide(scene)`**（`sceneGuides` 均 ≤**1,221 B**，0 截断）；`env_paths.py` 7 个 `QIMENG_*`/`SHIGUANG_BOT_ROOT` 抽象路径零硬编码与全脱敏；普通写一步直执行 + `dryRun`（3 项高危保留 `confirm:true`，未确认预览免写锁预算）；原生自包含 `twitter.archive` 引擎（5 动作、置顶乱序防断、SHA-256、12-03 别名、`[撤回珍藏]`、`rejected_hashes`，固定经 Go `ingest-local/batch` 仅入电脑 COS 库，零 ADB）；`author.avatar.update` 离线写入与回读；
    - 脱敏落地 `AI_PLATFORM_TASKBOOK.md` §19（任务族分层）、§20（收敛外部 `shiguang-bot` `bot_archive_group`/`bot_purge_groups` 先入库再清理四件套）与 §21（离线头像缓存写入）；同步 `INSTALL_TEMPLATE.md`、`package.py` 与 `tools/test_*.py`（增 `test_ai_mcp_v4_contract.py` 含 `PilotRegressionTests`、`test_ai_twitter_archive.py` 9 项，删退役 `test_ai_platform_20261128.py`，对齐 19 份测试）；收口合入 `975686be`（`ai-api-pilot` 4 项真实联调根因修复：`recipes.py` 可选 `None` 引用、`tools_organize.py` `../` 本地拦截、`tools_author._merge_profile` 透传 `revision`、`execution.py` 4xx 不误锁 `pendingWrites`、`_load_avatar_bytes` 链接段校验关闭 P3）与 `72e95f93`（`test_ai_go_mcp_integration.py` 非 ASCII `author_id` URL 编码）。
  - `P5-5a` / `P5-5b-web`（`e4fd34f0` / `2a62b1be`，`D-20` #1–#6、`D-12`、`D-02`）：落地用户 UX `#1–#6`（收藏四维筛选胶囊与 URL query 持久化、紧凑复制文件名胶囊、标签/作者纯时间注记去来源词、收藏/历史详情上一件下一件批次导航与 `MINE_PATH` 底衬保态、图片↔视频统一窗口全屏方案 A），拆除 Web 维护任务中心（删 6 文件 + 剥离挂载），补齐状态页 SHA-256 进度、详情页无损替换（409 乐观锁）、上传 `duplicatePolicy` 与跨出处同名角色消歧胶囊（`角色 (出处)`）。
  - `P5-6` / `P5-5b-android`（`daab4454` / `88053887` / `5dff40d2`，`D-20` #8、`D-04`/`D-12`）：落地用户需求 `#8`（详情原图到达前 `1024px` 本地缓存缩略图瞬时垫底、静态图 `allowHardware(true)` 并隔离 `ZoomImageView`/`getPixel`/动图、双池盘缓存 `image_cache_nas` 扩至 10GB + 隔离原图池 `image_cache_original_nas` OFF/512MB–4GB、OkHttp `maxRequestsPerHost=16`/`ConnectionPool(16, 5m)`、详情页让路 `ThumbnailPrefetchThrottle`、Wi-Fi 2 路预载与并发 `origUrl` 预取、Media3 `DefaultLoadControl` 与脱敏耗时日志），并落地跨出处同名角色消歧胶囊与 Kotlin SDK 签名兼容核查。
- 审查、云端验证与合入实证：
  - `p5-verifier` 三轮独立只读审查全部闭环：Round 1（`#23`）5 项服务端缺陷经 `p5-fix-r1`（`88053887`）闭环，Round 2a/2b-1（`#29`/`#31`）6 项 MCP 小修经 `P5-4c`（`0676c497`）闭环，Round 2b-2（`#37`）与增量复核（`#45`）均确认 **`0 P0–P2`**；
  - PR #81 最终验证 SHA **`dc2dbb1f`**（`dc2dbb1f1cf956fb13f491f0c398b60c62ddb814`）取得 **17/17 全绿**：`ci.yml`（7/7 ✓）[`47759502314`](https://github.com/Surtr42u/qimeng-media/actions/runs/47759502314)、`docs.yml`（2/2 ✓，含 484 项纯 Python 单测）[`47759502342`](https://github.com/Surtr42u/qimeng-media/actions/runs/47759502342)、`security.yml`（7/7 ✓）[`47759502298`](https://github.com/Surtr42u/qimeng-media/actions/runs/47759502298)、`ai-api-pilot.yml`（1/1 ✓，真实 Go 7 项 MCP 闭环联调含 §19 COS 与 §21 离线头像往返 + 409 乐观锁）[`47759502312`](https://github.com/Surtr42u/qimeng-media/actions/runs/47759502312)；`codegen.yml` `47623851405` / `47669692620` 已回收；
  - 已正式合并至 `master` Merge Commit **`fe7afaae`**（`fe7afaae7209426c9ec443654486de1f83f493c5`），合并后 `master` CI 全绿：`ci.yml` [`47763376396`](https://github.com/Surtr42u/qimeng-media/actions/runs/47763376396)、`docs.yml` [`47763376509`](https://github.com/Surtr42u/qimeng-media/actions/runs/47763376509)、`security.yml` [`47763376391`](https://github.com/Surtr42u/qimeng-media/actions/runs/47763376391)；
  - **未装机边界**：Phase 5 尚未装机 8420 PC / Android 真机 / Windows 桌面壳 / 未来 NAS、未向 8420 写测试数据、未触碰雷电模拟器 `emulator-5554`。
- 同步文档与归档：前序提交已同步 `api/openapi.yaml`、`docs/ARCHITECTURE.md`、`docs/SECURITY.md`、`docs/OBSERVABILITY.md`、`docs/GUIDE_UI.md`、`docs/CAPABILITY_MAP.md`、`docs/AI_PLATFORM_TASKBOOK.md`、`docs/domain/matching.md`、`docs/api/{authors,browse,files,maintenance}.md`、`web/README.md`、`android/README.md`、`tools/README.md`、`tools/ai_maintenance/{README,INSTALL_TEMPLATE}.md`、`docs/REFACTOR_RUNBOOK.md`、`docs/HANDOVER.md`；`14eb5769` 已将第七百一十九笔（2026-11-08）原样归档至 `docs/history/CHANGELOG-20261108.md`（维持最近 30 笔），后续在 `p6/docs-align` 补齐合入 `master@fe7afaae` 与 `17/17` 实证回填（不新增第 31 笔）。

## refactor(all): Phase 4 内容 SHA-256 指纹、文件安全机制、原件无损替换与同指纹重复体检合并（2026-12-02 第七百四十八笔）

执行 AI：Gemini 4 Neon（超高思考强度主控）+ Gemini 4 Neon (High) / Gemini 4 Hydrogen (High)

- 交付范围（PR #77，分支 `refactor/phase-4-hash-safety`，基于 `master@0a6e0e9c` 到代码 HEAD `8758299c`，共 112 files changed, +12301 / -427；历史迁移 `0001`–`0026` 零改动）：
  - `P4-1`（`6f8ab17d` / `bd2475d4`，`D-08`/`D-09`）：新增 Migration `0027_asset_content_hash`（`content_sha256`、`content_version`、`file_intents`、`asset_merges`）；实现 `internal/bgbudget` 后台 I/O 三级让路调度器（P0 前台请求零阻塞、P1 缩略图预热退让、P2 存量 SHA-256 严格单并发 + 流式读限速 `QIMENG_HASH_BACKFILL_MBPS`）；打通直传/分片/扫描与 `ingest-local` 按 `size_bytes` 预检快路径（无撞大小毫秒级 rename、撞大小同步计算 SHA-256）。
  - `P4-2`（`cdab4992` / `843e19d4`，`D-10`）：实现 `file_intents` 进行中物理操作崩溃恢复与同事务清理（零双状态源），补齐跨根双 `os.Root` 句柄与 `fsync`、移动死锁修复与暂存清理，以及 Windows 仅大小写改名可恢复两步改名保护。
  - `P4-3`（`c8d6660b` / `8f9c72f7`）：升级扫描 `reconcile` 按内容 SHA-256 跨目录搬家/改名/mtime 变化保身份；直传/分片/ingest-local 三通道补齐 `duplicatePolicy`（`allow`/`skip`/`reject`，返 `duplicateMatches` / `409 DUPLICATE_ASSET`）；新增乐观锁 `content_version` 无损替换端点 `POST /api/v1/assets/{assetId}/replace`（旧原件安全移入回收站，核对字幕与作者 TXT）。
  - `P4-4`（`a19ec74f` / `60d544f7` / `ccaafe1d` / `8f9c72f7` / `8758299c`，`D-11`）：新增 `GET /api/v1/duplicates` 与 `POST /api/v1/duplicates/merge`（强制同 `library.kind` 隔离、幂等键防重放冲突、按 ADR-0059 例外归并 `view_events` 并重算 `asset_daily_stats`、同步作者 TXT、不冲突外挂字幕随动迁移、副本入回收站），新增 [ADR-0059](adr/0059-同指纹重复合并与浏览事件归并例外.md)；Web 新增 `/app/maintenance/duplicates`「重复文件体检页」（常规/COS 严格隔离、混合组仅允许同类型子集、二次确认告知回收站边界与结构化回执/warnings 展示）；移除 `DuplicatePolicy` schema 冗余 `default: allow` 解决 Android Kotlin 生成枚举编译失败并同步 `api/sdk.lock`。
- 云端验证（代码 SHA `8758299c` 全部 **17/17** 绿灯通过）：`codegen.yml` `46702457330`（及前置 `46696911646`，已更新 `api/sdk.lock` 与 `store/db/`）、`ci.yml` `46703317922`（7/7：`openapi` / `server` `-race` / `server-windows-filing` / `web` / `sdk-chain` / `android` / `desktop`）、`docs.yml` `46703312388`（2/2）、`security.yml` `46703312419`（7/7）、`ai-api-pilot.yml` `46703312296`（1/1）。
- 同步文档与边界：前序与本收尾提交已同步 `api/openapi.yaml`、`docs/adr/0059-*.md`、`docs/api/`、`docs/domain/`、`docs/SECURITY.md`、`docs/GUIDE_UI.md`、`server/README.md`、`web/README.md`、`docs/REFACTOR_RUNBOOK.md`、`docs/HANDOVER.md`、`docs/CAPABILITY_MAP.md`，并将第七百一十八笔归档至 `docs/history/CHANGELOG-20261108.md`（维持最近 30 笔）。当前 PR #77（及 PR #76）尚未合并至 `master`、未装机 8420 PC / Android 真机 / Windows 桌面壳、未向 8420 写测试数据、未触碰雷电模拟器 `emulator-5554`。

## refactor(all): Phase 3 快赢体验批——搜索尾数分词、删库取消扫描、匿名实例接口、Android 搜索/切网与桌面壳增强（2026-12-01 第七百四十七笔）

执行 AI：Gemini 4 Neon（超高思考强度主代理调度 + HY 高/Neon 高分级复用与跨阶段换血 Swarm 团队：p3-server / p3-ui-desktop / p3-android-net / p3-verifier）

- 交付范围（PR #75，分支 `refactor/phase-3-ux-polish`，基于 `master@b8f2479b` 到代码 HEAD `e76bf2b7`，共 74 files changed, +4886 / -264；历史迁移 `0001`–`0026` 零改动）：
  - `P3-1`（`6cc1b6e3`，`D-06`）：`searchtoken.Match` 新增原词优先后的尾数分词回落（`天使15` → `天使 15`/`朱诺19`/`DVA34`，`2B`/`MP4`/`H264`/`(15)` 零回归，`matchBareNumber` 防 `天使15` 误命中 `天使 150`，列表/总数/6 路 facets 同口径）；`scanner/cancel.go` 实现 `CancelLibraryScan`，删库/禁用时非阻塞主动取消目标库在途扫描与监听。
  - `P3-2`（`6cc1b6e3` / `733f8e36` / `74215652` / `40826f88`）：OpenAPI 新增匿名只读 `GET /api/v1/instance`（复用 `kv_settings.instance_id` 并发幂等持久化 + `Cache-Control: no-store` + `hostCheck` 守卫，云端 `codegen` 更新 `api/sdk.lock` 至 `733f8e36`）；Android `QimengCapsuleTextField` 新增 `TextFieldValue` 重载（保留 `String` 签名零破坏兼容），`SearchScreen` 手打保留 IME `composition` 与中间光标（与本地前态比对防同帧连击回写），点选词丸置尾清组词，非空右侧展示 `×` 清空按钮并保持焦点与键盘。
  - `P3-3`（`66adf6f5` / `3c6384f3`，`D-07`）：Android LAN ↔ Tailscale 主/备地址无感自动切换——严格限 `{primary, fallback}` 白名单（`LanServerDiscovery` 绝不介入已登录会话），蜂窝网络自动跳过私网主地址；切网前经独立 `@AnonymousProbeClient`（禁重定向、8 KiB 上限）先匿名核验 `GET /api/v1/instance` `instanceId` 与 `boundInstanceId` 一致，再 `POST /api/v1/auth/verify` 校验凭据并原子切网，401/403 永不触发切服，支持同实例上传续传与 SSE 重连。
  - `P3-4`（`0ee571d1` / `40826f88`）：Tauri 2 桌面壳 `save_server_url` 改异步并在落盘/改状态前于 Rust 侧向 `<normalized>/api/v1/instance` 发起匿名探活（`reqwest` `.no_proxy()`、5s 超时、禁重定向、≤64 KiB、校验 HTTP 200 与非空 `instanceId`，不放宽 CSP/CORS）；`navigation_allowed` 升级为完整 origin `(scheme, host, port_or_known_default)` 判定并同步覆盖主窗与 `on_new_window` 受管子窗；切服自动关闭旧服子窗口。
- 云端验证（代码 SHA `e76bf2b7` 首轮全部 **17/17** 一次全绿）：`codegen.yml` `46599921711`（`api/sdk.lock` → `733f8e36`）、`ci.yml` `46636112964`（7/7：`openapi`/`server` `-race` 11m24s/`server-windows-filing` 1m44s/`web` 2m30s/`sdk-chain` 1m12s/`android` 4m52s/`desktop` 2m45s）、`docs.yml` `46636112983`（2/2）、`security.yml` `46636112948`（7/7）、`ai-api-pilot.yml` `46636113153`（1/1）。
- 同步文档与边界：前序提交已同步 `docs/domain/filtering.md`、`docs/api/browse.md`、`docs/api/auth-system.md`、`docs/GUIDE_UI.md`、`docs/SECURITY.md`、`server/README.md`、`android/README.md`、`desktop/README.md`；本收尾提交同步 `docs/REFACTOR_RUNBOOK.md`、`docs/HANDOVER.md`、`docs/CAPABILITY_MAP.md`，并将第七百一十七笔归档至 `docs/history/CHANGELOG-20261108.md`（维持最近 30 笔）。当前 PR #75 尚未合并 `master`、未装机 8420 PC / Android 真机 / Windows 桌面壳、未向 8420 写测试数据、未触碰雷电模拟器 `emulator-5554`；真机搜索 IME、蜂窝↔Wi-Fi Tailscale 切网、外挂字幕与桌面壳实跑待发包后验收。

## refactor(all): Phase 2 缩略图单档 1024px、异常容器容错、孤儿对账与双端优化（2026-12-01 第七百四十六笔）

执行 AI：Gemini 4 Neon（超高思考强度主代理调度 + HY 高/Neon 高分级复用 Swarm 团队：core-dev / light-ops / verifier）

- 交付范围（PR #74，分支 `refactor/phase-2-thumb-v5`，基于 `master@b0023e8b` 到代码 HEAD `8b7ed5d8`，共 54 files changed, +2197 / -442；未改 `api/openapi.yaml`、`server/migrations/` 与 `qimeng-data/`）：
  - `P2-1`（`595f21e7` / `c016f8c5` / `8b7ed5d8`，`D-05`）：缩略图策略升 `v4 → v5`，全库唯一生成 `1024px` WebP（`webpQuality=85`，缺 `libwebp` 降级 JPEG）；过渡期（Phase 2a）`size=sm|md|lg` 及缺省均映射 `1024px` 且列表/详情统一签发完全一致的规范 URL（`thumbUrl == thumbUrlMd`），老包 `VideoStage` 零闪烁兼容且 Android 磁盘缓存不重复；新增 `thumbnail.warmup_concurrency` / `QIMENG_THUMBNAIL_WARMUP_CONCURRENCY`（默认 `2`，上限 `16`）解耦后台预热并发；视频探测/抽帧前对常规文件做 4 KiB `os.OpenInRoot` 只读魔数探测，覆盖 EBML/ISO BMFF 视频（显式排除 `heic`/`avif`/`jp2`/`jpx`/`jpm`/`jxl`/`webp` 静图）/FLV/AVI/Ogg/ASF/MPEG-TS，错配时传白名单 `-f <demuxer>` 并修复 Matroska `DURATION` 解析与负零时长边界。
  - `P2-2`（`b228b32a` / `b472f362`）：新增 `os.Root(dataDir/thumbs)` 限定全量孤儿缓存对账（拒绝符号链接与超限深度、零触碰媒体原件、永不按数量上限驱逐有效缓存），结合 256 游标全库校验、`Generator` 租约避让与 5 分钟宽限窗（`DefaultOrphanMinAge`）安全清理历史 `v1–v4`/旧分片/孤儿临时件，支持 `EstimateOrphans` 只读估算、全回填后 1 小时冷却周期自动对账与 `thumb_orphan_*` 指标。
  - `P2-3`（`6c059db0`）：Web 移除设置页冗余「缩略图清晰度」档位切换（`ThumbSizePills`、`lib/thumb-size`、`use-thumb-size` 与 6 处 `applyThumbSize` 包装）；Android `QimengMediaGrid` 邻位滚动预取移除 `Size.ORIGINAL` 并改为 `memoryCachePolicy(CachePolicy.DISABLED)` 仅做磁盘预热，默认 `DiskCacheQuota` 由 `1GB` 提升至 `2GB`（保留已有持久化配置与 4 档选项）。
- 云端验证（代码 SHA `8b7ed5d8` 全部 **17/17** 通过）：`ci.yml` `46593315729`（7/7：`openapi`/`server` `-race` 7m36s/`server-windows-filing` 2m9s/`web` 2m0s/`sdk-chain` 50s/`android` 4m38s/`desktop` 1m13s）、`docs.yml` `46593315793`（2/2）、`security.yml` `46593315694`（7/7）、`ai-api-pilot.yml` `46593315772`（1/1）。
- 同步文档与边界：前序提交已同步 `docs/domain/thumbnails.md`、`docs/api/browse.md`、`docs/OBSERVABILITY.md`、`server/README.md`、`web/README.md`、`android/README.md`、`docs/GUIDE_UI.md`；本收尾提交同步 `docs/REFACTOR_RUNBOOK.md`、`docs/HANDOVER.md`、`docs/CAPABILITY_MAP.md` 与历史归档。当前 PR #74 尚未合并 `master`、未在 8420 PC 或真机安装、未向 8420 写测试数据、未触碰雷电模拟器 `emulator-5554`；Phase 2b 协议正式删除 `size`/`thumbUrlMd` 留待双端新包稳定后执行。

## fix(web): 修复 Web npm audit 安全告警并恢复 security.yml 全绿（2026-12-01 第七百四十五笔）

执行 AI：Gemini 4 Neon（超高思考强度主代理调度 + HY 高 Worker light-ops 实施）

- 背景与修复（PR #73，分支 `chore/fix-web-npm-audit-20261201` `986938c9`，已合入 `master@b0023e8b`）：
  - `react-router`：`^8.3.1` 升级至 `^8.5.3`（锁 `8.5.3`，新增 `@remix-run/route-pattern@0.22.1`），修复 GHSA-2rq8-3rm6-2w8f（High）、GHSA-qhgm-jj2j-75wj（High）、GHSA-mjj8-rxh9-q8f5（Moderate）。
  - `overrides."cross-spawn"`：新增 `"7.1.2"`（`7.0.6 → 7.1.2`），修复 `@hey-api/openapi-ts` → `@hey-api/shared` 传递链的 Critical GHSA-ghv9-86vm-4v8m（不执行 `npm audit fix --force`，保持 `@hey-api/openapi-ts` `0.99.0` 与 `vite-plugin-pwa` `^2.0.0` 不降级）。
  - `overrides."glob"`：`"14.0.4"` 补丁升级至 `"14.0.7"`，清零 Moderate GHSA-qxr8-q827-836c。
- 验证与边界：合入后 `master@b0023e8b` 使 `security.yml` 恢复 7/7 全绿（`npm audit --audit-level=high` 与全量 `npm audit` 均为 0 漏洞）；仅更新 `web/package.json`、`web/package-lock.json` 与 `web/README.md`，未改动业务代码、未在 8420 PC 装包。

## refactor(all): Phase 1 原地重构大瘦身、本地恢复 CLI 与研究网关显式代理（2026-12-01 第七百四十四笔）

执行 AI：Gemini 4 Neon（超高思考强度主代理调度 + 高思考强度 Swarm 执行与独立审查团队：backup-cli / server-slim / android-slim / web-ai-slim / research-proxy / ci-fix / docs-closer / verifier）

- 交付范围（PR #71，分支 `refactor/phase-1-slimdown`，相对基线 `802a14ba..04bfd02d` 删 31,220 行、增 4,835 行，净减约 2.6 万行；schema 仍 `0026`，迁移 `0001`–`0026` 零改动）：
  - `P1-1`（`681b5f20`，`D-03`）：新增 `qimeng-server restore-snapshot` 离线恢复子命令（`--dry-run`/`--remap-root`/`.sha256`+`PRAGMA integrity_check`/旧库保护备份）；在线热备升级为写 `.tmp` → 完整性校验 → 写 `.sha256` → 原子转正与轮转联动清理。
  - `P1-2`（`da013bab` / `7618b2d0` / `023fa341`，`D-01`/`D-02`）：裁减 OpenAPI 退役跨端端点，移除 `deviceapply`/`portablebackup`/`localsync`/`syncchannel` 四包与对应查询；`aiauth` 对存量 `device.apply` scope 做降级忽略防 fail-closed 阻断；`maintenance` 冻结保留至 Phase 5 终审；云端 `codegen` 回收 `api/sdk.lock` 与 `sqlc` 生成物；保留本地热备、《作者总表.txt》镜像/导入导出、外挂字幕与历史表个人数据。
  - `P1-3`（`99234cf9`，`D-04`）：Android 瘦身为纯客户端（移除内嵌 Go、`DeviceApply*`、`LOCAL` 缓存池与手机端跨端备份，保留单池 `image_cache_nas` 并安全清理废弃 `image_cache_local`）；`build-apk.yml` 移除 `libqimeng.so`/arm64 ffmpeg 打包。
  - `P1-4`（`a35e31b2` / `04bfd02d`，`D-02`）：Web 移除退役跨端入口；AI 工具层升至 `2.0.0` / 契约 `3.0.0` / 规则 `2026-11-30.1`（54 工具，去跨端/ADB/内嵌分支）；`04bfd02d` 修正 `test_ai_platform_20261110.py` 的 `platform.context` 别名单测。
  - `P1-5`（`f2cf2ef2`，`D-17`）：研究 provider 网关新增显式代理出口 `research.provider_proxy` / `QIMENG_RESEARCH_PROVIDER_PROXY`（默认空行为不变，配置后规避 FlClash TUN fake-IP 拦截；强制 HTTPS-only、域名白名单、禁重定向、超时、响应体上限、凭据脱敏与代理不可达 fail-closed 禁静默直连，未动 `sidecar.go`）。
- 云端验证（代码 SHA `04bfd02d` 及前置生成/出包）：`codegen.yml` `46441229034`、`build-apk.yml` `46446153534`（纯客户端 APK）、`ci.yml` `46456996843`（全 7 作业绿灯）、`security.yml` `46456996890`（全 6 作业绿灯）、`ai-api-pilot.yml` `46456997063` 全部通过；本笔纯文档收尾已过本地 `check_docs.py --base origin/master`、`check_migrations.py --base origin/master` 与 `check_privacy.py --mode staged`，`docs.yml` 待推送后转绿。
- 同步文档与限制：本笔同步 `docs/api/authors.md`、`docs/CAPABILITY_MAP.md`、`docs/HANDOVER.md`、`docs/REFACTOR_RUNBOOK.md` 并归档第七百一十四笔至 `docs/history/CHANGELOG-20261108.md`（前序提交已同步 `RESTORE`/API/架构/安全/各端 README/`ADR-0053`/`AI_PLATFORM_TASKBOOK`）。当前仍在 PR #71 分支，未合并 `master`、未部署 8420 PC 或真机、未向 8420 写测试数据、未触碰雷电模拟器；真实 FlClash 代理外部查询与纯客户端 APK 真机实跑待合入发包后验收。

## feat(tools): 固化 Twitter/X 媒体归档技能副本（2026-11-30 第七百四十三笔）

执行 AI：ZCode 主代理（opencode-go-chat/deepseek-v4.1-flash，负责技能固化、路径清洗与推送）

- 新增 `tools/twitter_skill/`：Twitter/X 媒体归档技能（暂存→人工筛选→入库、断点续跑、角色命名辅助、可选 ADB 同步），含脚本、参考文档、回归测试与示例注册表。
- 隐私清洗：6 个脚本的本机绝对路径改为 `os.path.expanduser("~...")`；`VENDORED.md` 来源路径改为 `%USERPROFILE%`；`targets_registry.json` 是本机权威注册表且含绝对路径，按技能自身打包白名单排除，并加入技能目录 `.gitignore` 不入库。
- 验证：`tools/twitter_skill` 下 `python -m unittest discover -s tests` 52 项通过；改动脚本 `py_compile` 通过；`check_privacy.py --mode worktree` 与 `--mode history --gitleaks` 均 passed；`check_docs.py` 0 错误。

## docs(refactor): 新增原地重构总控流程书与进度台账（2026-11-30 第七百四十二笔）

执行 AI：ZCode 主代理（opencode-go-chat/deepseek-v4.1-flash，负责文档整理与提交推送）

- 新增 `docs/REFACTOR_RUNBOOK.md`：Phase 1–7 原地重构的冷启动接手协议、实时进度看板、`D-01`–`D-14` 冻结架构裁决与模块化子代理任务卡；基线 `master@8f20740a`，schema `0026`。
- `AGENTS.md` 按需读取表与 `llms.txt` 导航新增入口；未改变既有红线与权威边界。
- 验证：`python -X utf8 tools/check_docs.py` 0 错误。纯文档改动，未运行应用构建。

## AI 署名约定（沿用旧项目 QimengMedia 惯例）

- 每个变更条目标注实际执行该改动的 AI 模型完整名称与变体（如 GPT-6.1 Sol），以会话元数据或用户明确确认为据；Codex 仅作工具/客户端说明，不能代替模型名，具体版本也不能简写成模型系列。无法确认时注明未知，禁止猜测。
- 署名补全（2026-10-26，用户明确确认）：2026-10-20～26第五百四十八至第五百七十四笔、第五百八十九至第六百二十五笔原标未知，共64笔，补为GPT-6.1 Sol；原主代理/复核/GLM-5.3原实现分工及工具标记保留。该依据是用户本轮确认，不伪称已从运行时独立读取；本会话后续交付在此确认范围内沿用。
- 每个条目单独署名；多 AI 协作时各条目自行署名。
- 子代理执行的工作标注"（执行子代理）"，主对话直接完成的标注"（主代理）"。
- 署名自查（2026-09-05 补）：每条变更由执行会话先确认自身实际运行模型的真实名称再署名（GLM-5.3 与 GLM-5.3-Flash 是两个不同模型名），禁止沿用上一会话或上一条目的署名行；历史条目真实署名不动。
- 署名补全（2026-10-23，用户明确确认）：2026-10-22 第五百七十五至第五百八十四笔原标未知，补为 GPT-6.1 Sol；各笔执行分工和历史验证边界不变。
- 署名更正（2026-10-20，用户明确确认）：2026-10-19～20 的第五百三十八至第五百四十五笔原误署 GPT-6 或仅署 Codex，统一更正为 GPT-6.1 Sol；保留各条主代理/执行子代理及复核分工。
