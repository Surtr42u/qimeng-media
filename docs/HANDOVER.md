# HANDOVER - 当前工作交接

> 只记录当前形态、近期交付边界和下一步。能力缺口见 [能力地图](CAPABILITY_MAP.md)，架构见 [ARCHITECTURE](ARCHITECTURE.md)，规则按 [AGENTS](../AGENTS.md) 路由读取。维护日期：2026-12-07。

## 0.0c 2026-12-07 Phase 5 合入 `master` 与 Phase 6 `P6-1` 暂停断点交接（分支 `refactor/phase-6-perceptual-hash`）

- **Phase 5（[PR #81](https://github.com/Surtr42u/qimeng-media/pull/81)）已全绿合入 `master@fe7afaae`**：
  - **收口修正与独立审查**：`p5-mcp-tests` 提交 `975686be`（`ai-api-pilot` 4 项真实联调根因修复：`recipes.py` 可选 `None` 引用、`tools_organize.py` `../` 本地拦截、`tools_author._merge_profile` 透传 `revision`、`execution.py` 4xx 不误锁 `pendingWrites`、`_load_avatar_bytes` 链接段校验关闭 P3）与 `72e95f93`（`test_ai_go_mcp_integration.py` 非 ASCII `author_id` URL 编码），`p5-verifier` `#45` 复核确认 **`0 P0–P2`**。
  - **PR #81 最终验证 SHA `dc2dbb1f`（`dc2dbb1f1cf956fb13f491f0c398b60c62ddb814`）17/17 全绿**：
    - `ci.yml`（7/7 ✓）：[`47759502314`](https://github.com/Surtr42u/qimeng-media/actions/runs/47759502314)
    - `docs.yml`（2/2 ✓，含 484 项纯 Python 单测）：[`47759502342`](https://github.com/Surtr42u/qimeng-media/actions/runs/47759502342)
    - `security.yml`（7/7 ✓）：[`47759502298`](https://github.com/Surtr42u/qimeng-media/actions/runs/47759502298)
    - `ai-api-pilot.yml`（1/1 ✓，真实 Go 7 项 MCP 闭环联调含 §19 COS 与 §21 离线头像往返 + 409 乐观锁）：[`47759502312`](https://github.com/Surtr42u/qimeng-media/actions/runs/47759502312)
  - **合入后 `master` Merge Commit `fe7afaae`（`fe7afaae7209426c9ec443654486de1f83f493c5`）CI 全绿**：`ci.yml` [`47763376396`](https://github.com/Surtr42u/qimeng-media/actions/runs/47763376396)、`docs.yml` [`47763376509`](https://github.com/Surtr42u/qimeng-media/actions/runs/47763376509)、`security.yml` [`47763376391`](https://github.com/Surtr42u/qimeng-media/actions/runs/47763376391)。
- **仓库分支与工作区清理一致**：
  - 已删除 `origin/refactor/phase-5-metadata-ai`、全部 11 个 `p5/*`、`refactor/phase-3-ux-polish`，以及经核验已被覆盖的 `local/wip-twitter-cox`（`5a3fe0e5`）、`docs/refactor-runbook-20261130`（`fcad4c24`）与 `origin/docs/refactor-runbook-20261130`（两个旧分支 patch 归档在忽略目录 `build/local-uncommitted-backup-20261206.local/archived-branches/`）；
  - 原始 24 个本地未提交文件完整备份在忽略目录 `build/local-uncommitted-backup-20261206.local/`；本机忽略文件 `tools/twitter_skill/targets_registry.json` 原样保留。
- **Phase 6 `P6-1` 暂停断点（分支 `refactor/phase-6-perceptual-hash`，代码基线 `5e8e0b0d` + `p6/docs-align`）**：
  - `3c418c92`（`p6-core`，Gemini 4 Neon 高思考强度）：完成 30 文件——Migration `0029_asset_perceptual_hash` 独立表、纯 Go `perceptualhash` + `golang.org/x/image v0.48.0` 仅解码 `1024px` 缩略图（WebP/JPEG/PNG）、`phashbackfill` `os.Root(dataDir/thumbs)` P2 后台补算（15s 进度短缓存）、`store/perceptual_hash.go`、`mediawrite/dedup_similar.go`、`GET /api/v1/duplicates/similar`、`GET /api/v1/system/phash-backfill` 与可选 `SystemStatus.phashBackfill`（AI `read` scope 放行，严守 `POST /api/v1/duplicates/merge` 同 SHA-256 与管理员会话红线）；同步 `docs/api/files.md`、`docs/domain/files.md`、`docs/OBSERVABILITY.md`、`docs/ARCHITECTURE.md`、`server/README.md`；
  - `47184fde`：修复 `api/openapi.yaml:2949` `SimilarDuplicateGroupList.truncated` 描述 YAML 引号；
  - `5e8e0b0d`：回收云端 `codegen.yml` [Run `47771575820`](https://github.com/Surtr42u/qimeng-media/actions/runs/47771575820)（PASS，含 `sqlc` + `oapi-codegen` + 三端 SDK + `go build ./...`）产物至 `api/sdk.lock` 与 `server/internal/store/db/models.go`（三端生成物副本留存于忽略目录 `build/codegen-47771575820.local/`）；
  - `p6/docs-align`（Gemini 4 Hydrogen，极高思考强度）：将 Antigravity 官方调度经验与「禁止人为上下文/Token 限额」规范写入 `AI_README_FIRST.md` 与 `docs/REFACTOR_RUNBOOK.md`，对齐 `REFACTOR_RUNBOOK.md`、`HANDOVER.md`、`CHANGELOG.md` 并交叉核查 `P6-1` 同步文档。
- **尚未完成与真实边界（禁止误报）**：
  - `P6-1` 的 Draft PR 全量 `ci.yml`/`docs.yml`/`security.yml` 门禁正在进行中，`P6-1` 尚未经独立只读 `@verifier` 审查；
  - **`P6-2`（Web「相似图候选」标签页 + MCP `duplicate.manage(action="similar")` + Phase 6 终审）尚未开始**；
  - **Phase 5 与 Phase 6 均未装机部署到 PC 8420 / Android 真机 / Windows 桌面壳 / 未来 NAS**，未向 8420 写测试数据、未触碰 `emulator-5554`。
- **新会话 / 加额度后接手清单**：
  1. 阅读 [`AGENTS.md`](../AGENTS.md)、[`AI_README_FIRST.md`「多代理协同与子代理规范」](../AI_README_FIRST.md#多代理协同与子代理规范) 与 [`docs/REFACTOR_RUNBOOK.md`](REFACTOR_RUNBOOK.md) `§2` / `§3` (`D-11`/`D-13`/`D-15`/`D-19`) / `§4` (`P6-1`–`P6-2`)；
  2. 核对 `refactor/phase-6-perceptual-hash` Draft PR 上 `P6-1` 的全量云端 `ci.yml`/`docs.yml`/`security.yml` 门禁状态，并派发独立只读 `@verifier` 审查 `P6-1`（如有 P0–P2 先修复闭环）；
  3. 派发 **`P6-2`**：Web 复用 [`DuplicatesPage.tsx`](../web/src/pages/DuplicatesPage.tsx)（`/app/maintenance/duplicates`）与 `use-duplicates.ts` 增加「相似图候选」标签页（仅人工审阅对比/引导替换或同指纹合并，绝不自动删重），MCP 扩展 [`tools_duplicates.py`](../tools/ai_maintenance/tools_duplicates.py) / `registry.py` / `guides.py` / `rules.json` 支持 `duplicate.manage(action="similar")` 只读审阅并补齐单测；
  4. 完成 Phase 6 终审 `@verifier` 与 17/17 云端全量门禁，经用户批准合并至 `master` 后按需发包或启动 Phase 7。

## 0.0b 2026-12-07 Phase 5 交付与归档记录（已随 PR #81 全绿合入 `master@fe7afaae`，见 §0.0c）

Phase 5（`P5-1`–`P5-6` 全部模块、`p5-verifier` 三轮独立只读审查及 `975686be`/`72e95f93` 联调收口）已于终推 SHA `dc2dbb1f` 取得 **17/17** 云端全绿并合入 `master@fe7afaae`（当前交接与 Phase 6 `P6-1` 断点见上节 §0.0c）：

- **合入分支与 PR**：原分支 `refactor/phase-5-metadata-ai` 已随 [PR #81](https://github.com/Surtr42u/qimeng-media/pull/81)（最终验证 SHA `dc2dbb1f`，基于 `master@ed2c970a`，schema 演进至 `0028`；历史迁移 `0001`–`0027` 零改动）合入 `master@fe7afaae`，`p5/*` 与 `origin/refactor/phase-5-metadata-ai` 已清理。
- **核心源码交付摘要**：
  - **服务端与 OpenAPI**：Migration `0028`（`source_origin`、`asset_characters.source_name` 无 `RENAME` 重建与双覆盖索引、`libraries.allowed_media_types`）、显式出处/角色标注与防覆盖、按 `D-02` 拆除重型 `maintenance` 队列（`server/` 整阶段净删减 421 行，拆除队列含生成物与测试共删 6,945 行；保留 `0023` 迁移与平滑剥离旧 scope）、`D-18` 魔数拦截与 `suggestedLibraries`/`sequence-gaps`/`batch-organize`/整批 `ingest-local/batch`/收件箱与作者 `type`/`q` 筛选、`hashbackfill` 进度、按需 JSON `gzip`、`PUT /api/v1/authors/{authorId}/profile/avatar` 离线头像缓存写入（§21）；`codegen.yml` `47623851405` 与 `47669692620` 已回收 `api/sdk.lock` 与 `store/db/`。
  - **AI 工具平台（`3.0.0 / 4.0.0 / 2026-12-06.1`）**：MCP 56→**19** 工具（`tools/list` ~13.6KB–14.0KB / ≤4,500 tokens，清除 `unavailable` 噪声）、`rules.json` 139,965B（本地备份）/ 115,422B（基线）→ **33,965B**（缩减 75.7%；`P5-4c` 补注后 34,024B）、**11 场景隔离 `guide(scene)` ≤1,221B**、`env_paths.py` 7 个 `QIMENG_*` 环境变量零硬编码与全脱敏、一步直执行（3 项高危保留 `confirm: true`）、原生自包含 `twitter.archive` 引擎（零 ADB、仅入电脑 COS 库）、`AI_PLATFORM_TASKBOOK.md` §19–§21 脱敏落地与 §20 外部机器人清理收敛。
  - **Web & Android**：Web 6 项 UX `#1–#6`（`P5-5a`）、拆除维护任务中心、状态页 SHA-256 补算进度、详情页无损替换（409 乐观锁）、上传 `duplicatePolicy`；Android 原图秒开（`1024px` 瞬时垫底）、双池缓存隔离（`image_cache_nas` 最高 10GB + `image_cache_original_nas` OFF/512MB–4GB）与内网并发优化（`P5-6`）；双端跨出处同名角色消歧胶囊（`P5-5b-web` / `P5-5b-android`）。
- **主工作区洁净与本地备份**：主工作区已 100% 干净对齐当前分支，原用户未提交本地改动已吸纳有效规则与脚本修复并完整备份在忽略目录 `build/local-uncommitted-backup-20261206.local/`（保护本地未提交资产与用户配置）。
- **验证现状与未装机边界**：
  - `p5-verifier` 三轮独立只读审查收口：Round 1（`#23`）5 项服务端缺陷经 `p5-fix-r1`（`88053887`）闭环；Round 2a/2b-1（`#29`/`#31`）6 项 MCP 小修经 `P5-4c`（`0676c497`）闭环；Round 2b-2（`#37`）与收口增量复核（`#45`）确认 **`0 P0–P2`**。
  - PR #81 最终验证 SHA `dc2dbb1f` 通过 17/17 全量门禁并已合并 `master@fe7afaae`（Run IDs 见 §0.0c）；Phase 5/6 仍**未装机 8420 PC / Android 真机 / Windows 桌面壳 / 未来 NAS、未向 8420 写测试数据、未触碰 `emulator-5554`**。
- **Phase 6 接续**：见上节 `§0.0c` 与 `docs/REFACTOR_RUNBOOK.md` `§2.1`。

## 0.0a 2026-12-02 跨会话交接（Phases 1–4 全绿收口 + 双端静默装机 + Phase 5 蓝图定稿）

Phases 1–4 与子代理治理规范已全部完成云端门禁收口并依次推进至 `master@3954fa33`（Phase 5 源码现已交付至 PR #81，当前交接见 §0.0b）：

- **已合入 `master` 里程碑**：
  - **PR #71（Phase 1，`4ed24a08`）**：单中心瘦身、本地恢复 CLI `restore-snapshot`、热备原子转正与 `.sha256`、研究网关显式代理出口（`D-01`–`D-04`/`D-17`）。
  - **PR #73（Web 安全补丁，`b0023e8b`）**：修复 `react-router`/`cross-spawn`/`glob` 安全告警，`security.yml` 7/7 恢复全绿。
  - **PR #74（Phase 2，`b8f2479b`）**：缩略图单档 `1024px`（策略 `v5`）、4 KiB 容器魔数探测、低并发预热与全量孤儿缓存对账清理（`D-05`）。
  - **PR #75（Phase 3，`0a6e0e9c`）**：搜索尾数分词（`D-06`）、删库取消在途扫描、匿名 `/api/v1/instance`、Android 搜索框优化与 LAN ↔ Tailscale 主/备无感切网（`D-07`）、Tauri 2 桌面壳探活与 origin 守卫。
  - **PR #76（子代理规范与文档清查，`8f5b6020`）**：落地 `AI_README_FIRST.md`「多代理协同与子代理规范」及 29 份现行文档一致性对齐。
  - **PR #77（Phase 4，`refactor/phase-4-hash-safety` → `master@3954fa33`）**：Migration `0027`（`content_sha256`/`content_version`/`file_intents`/`asset_merges`）、`bgbudget` 三级让路调度器与低优限速 SHA-256 补算、`ingest-local` 大小快路径（`D-08`/`D-09`）、崩溃恢复意图与双 `os.Root`/Windows 大小写改名保护（`D-10`）、扫描按哈希保身份、三通道 `duplicatePolicy`、乐观锁无损替换、`GET /api/v1/duplicates` + `POST /api/v1/duplicates/merge`（[ADR-0059](adr/0059-同指纹重复合并与浏览事件归并例外.md)、`D-11`）与 Web `/app/maintenance/duplicates` 体检页；已合并 `origin/master`（`8f5b6020` 后合入终稿 `0c7b1753` 至 `3954fa33`）。

- **Phase 4 云端 CI 实证**（代码基线 `8758299c` 与终稿 `0c7b1753` 均 **17/17** 全绿）：
  - [codegen.yml `46702457330`](https://github.com/Surtr42u/qimeng-media/actions/runs/46702457330)（产物已回收更新 `api/sdk.lock` 与 `store/db/`）
  - [ci.yml `46706514709`](https://github.com/Surtr42u/qimeng-media/actions/runs/46706514709)（7/7 ✓）、[docs.yml `46706514763`](https://github.com/Surtr42u/qimeng-media/actions/runs/46706514763)（2/2 ✓）、[security.yml `46706514732`](https://github.com/Surtr42u/qimeng-media/actions/runs/46706514732)（7/7 ✓）、[ai-api-pilot.yml `46706514997`](https://github.com/Surtr42u/qimeng-media/actions/runs/46706514997)（1/1 ✓）

- **2026-12-02 双端静默装机凭证（基于 `master@3954fa33`）**：
  - **PC 服务端 + Web**：来源云端 [build-pc.yml `46719604211`](https://github.com/Surtr42u/qimeng-media/actions/runs/46719604211)（132/132 文件 SHA-256 与 `release-manifest.json` 全匹配，`qimeng-server.exe -version` 核验 `0.2.3 / 3954fa33 / modified=false / schemaVersion=27`）；按用户要求**静默替换并全程保持关闭**（零启动、零缩略图与 SHA-256 补算，待次日用户自行启动）；升级前真库冷备已校验落盘至 `qimeng-data/backups/qimeng-pre-upgrade-phase4-20261202.db`。
  - **Android 纯客户端轻量 Release APK**：来源云端 [build-apk.yml `46719619541`](https://github.com/Surtr42u/qimeng-media/actions/runs/46719619541)（`app-release.apk`，`11,485,512` 字节 / 11.48 MB，SHA-256 前缀 `BF7D1366`），同签名（`89d1475d`）静默覆盖安装至真机 `NX721J`（保留全部本地数据、未拉起 App、未触碰 `emulator-5554`）。

- **Phase 5 冷启动指引同步**：
  - [`docs/REFACTOR_RUNBOOK.md`](REFACTOR_RUNBOOK.md) 已完成 Phase 5–7 深化架构蓝图定稿：更新 `D-02`（Phase 5 `P5-3` 正式拆除重型 `maintenance` 外部执行器队列，保留历史迁移 `0023`）与 `D-16`，并新增 **`D-18`**（MCP「轻导游 + 一步直通」与 Go「硬兜底 + 批量/缺号原语」协同规范：56→~18 工具 / `tools/list` ≤4–4.5k tokens、唯一 `guide(scene)` + `read_ref`、`research.work` + `research.tool`、普通写取消强制两段式、库级 `allowed_media_types` 魔数拦截与 `suggestedLibraries`、`sequence-gaps`、`batch-organize`、整批 `ingest-local` 一步带初始元数据、手机收件箱筛选；**推特全量抓取原生内建 `twitter.archive` + `guide("twitter_archive")` 彻底告别外部 Skill 目录，Cookie 仅读环境变量如 `QIMENG_TWITTER_COOKIES_FILE` 且博主档案/库路径复用 Go 服务端**；外部 TG 机器人保持独立长驻进程松耦合对接待整理/混合中转流，并在真实入库返回 `assetId` 后安全清理已消费记录）与 **`D-19`**（文件导出备份与外挂字幕严格沿用既有 `<库根父目录>` 同级编号目录结构，严禁另建分散或隐藏根路径），`§4` Phase 5 顶部已附可直接铺开的 **Wave 1–3 执行波次（≤2 并发）**，新会话按 **`P5-1`–`P5-5`** 顺序推进。

- **新会话冷启动 3 步清单**：
  1. 读取 [`AGENTS.md`](../AGENTS.md) 与 [`AI_README_FIRST.md`「多代理协同与子代理规范」](../AI_README_FIRST.md#多代理协同与子代理规范)。
  2. 读取 [`docs/REFACTOR_RUNBOOK.md`](REFACTOR_RUNBOOK.md) `§2`（实时进度看板）、`§3`（`D-02`/`D-12`/`D-16`/`D-18`/`D-19`）与 `§4`（`P5-1`–`P5-5`）。
  3. 全新启用 Phase 5 子代理：高风险核心架构/安全与独立审查（`verifier`）用 **`Neon 高`**，边界清晰的端到端实现（Web/Android/常规透传/文档）用 **`HY 极高`**（遇卡点原地升档 `Neon 高`）；严格 **≤2 并发**，严守**本地零重型构建**与**先核验落盘再 `kill`**。

- **安全与现场提醒**：
  1. **真库/设备/部署边界**：`8420` 生产真库严禁测试写入；Android 严禁触碰 `emulator-5554`（仅可指定 `qimeng_api35` 或用户授权真机）；PC 服务端与 Android 真机已完成 2026-12-02 基于 `master@3954fa33` 的静默装机且均保持关闭/未拉起状态待用户自行启动验收，Windows 桌面壳尚未部署装机。
  2. **原主工作区本地未提交改动归档说明**：2026-12-02 时主工作区留存的 `tools/ai_maintenance/` 等未提交改动，已于 Phase 5 全面吸纳有效能力并原样备份至忽略目录 `build/local-uncommitted-backup-20261206.local/`，当前主工作区已 100% 干净。

## 0.0 2026-12-01 Phase 3 快赢体验批（PR #75，已合入 master@0a6e0e9c / 未装机）

按 [原地重构总控流程书](REFACTOR_RUNBOOK.md) 完成 Phase 3（分支 `refactor/phase-3-ux-polish` → PR #75，基于 `master@b8f2479b` 到代码基线 SHA `e76bf2b7`，数据库 schema 仍 `0026`，历史迁移 `0001`–`0026` 零改动）：

- **`P3-1` 搜索尾数分词增强与删库/停用取消在途扫描**（`6cc1b6e3`，`D-06`）：`searchtoken.Match` 新增原词优先后的可控尾数拆词回落（`天使15` → `天使 15`/`朱诺19`/`DVA34`，`2B`/`MP4`/`H264`/`(15)` 零回归，`matchBareNumber` 防 `天使15` 误命中 `天使 150`，列表/总数/6 路 facets 同口径）；`scanner/cancel.go` 实现 `CancelLibraryScan`，删库/禁用时非阻塞主动取消目标库在途扫描与监听。
- **`P3-2` 匿名 `/api/v1/instance` 与 Android 搜索框交互增强**（`6cc1b6e3` / `733f8e36` / `74215652` / `40826f88`）：OpenAPI 新增匿名只读 `GET /api/v1/instance`（复用 `kv_settings.instance_id` 并发幂等持久化 + `Cache-Control: no-store` + `hostCheck` 守卫，云端 `codegen` 更新 `api/sdk.lock` 至 `733f8e36`）；Android `QimengCapsuleTextField` 新增 `TextFieldValue` 重载（保留 `String` 签名零破坏兼容），`SearchScreen` 手打保留 IME `composition` 与中间光标（比对本地前态防同帧连击回写），点选词丸置尾并清除组词，文本非空右侧展示 `×` 清空按钮并在清空后保持焦点与键盘。
- **`P3-3` Android LAN ↔ Tailscale 主/备地址无感切网**（`66adf6f5` / `3c6384f3`，`D-07`）：仅在用户显式保存的 `{primary, fallback}` 之间切换（`LanServerDiscovery` 绝不介入已登录会话），蜂窝网络自动跳过私网主地址；切换前经独立 `@AnonymousProbeClient`（禁重定向、8 KiB 上限）先匿名核验 `GET /api/v1/instance` `instanceId` 与 `boundInstanceId` 一致，再 `POST /api/v1/auth/verify` 校验凭据并原子切网，401/403 永不触发切服，同实例上传续传与 SSE 重连就位。
- **`P3-4` Tauri 2 桌面壳轻量增强**（`0ee571d1` / `40826f88`）：`save_server_url` 改异步并在落盘/改状态前于 Rust 侧向 `<normalized>/api/v1/instance` 发起匿名探活（`reqwest` `.no_proxy()`、5s 超时、禁重定向、64 KiB 上限、校验 HTTP 200 与非空 `instanceId`），不放宽设置窗 CSP 或服务端 CORS；`navigation_allowed` 升级为完整 origin `(scheme, host, port_or_known_default)` 判定并同步覆盖主窗与 `on_new_window` 受管子窗；切换服务器自动关闭全部旧服子窗口。

云端门禁实证（代码 SHA `e76bf2b7` 首轮全部 **17/17** 一次全绿）：

- [codegen.yml `46599921711`](https://github.com/Surtr42u/qimeng-media/actions/runs/46599921711)（产物已回收更新 `api/sdk.lock` 至 `733f8e36`）
- [ci.yml `46636112964`](https://github.com/Surtr42u/qimeng-media/actions/runs/46636112964)（全 7 作业绿灯：`openapi` / `server` `-race` 11m24s / `server-windows-filing` 1m44s / `web` 2m30s / `sdk-chain` 1m12s / `android` 4m52s / `desktop` 2m45s）
- [docs.yml `46636112983`](https://github.com/Surtr42u/qimeng-media/actions/runs/46636112983)（2/2 绿灯：`docs` / `audit-windows`）
- [security.yml `46636112948`](https://github.com/Surtr42u/qimeng-media/actions/runs/46636112948)（7/7 绿灯：`privacy` / `go` / `npm web` / `npm desktop` / `cargo` / `glib-regression` / `dependency-review`）
- [ai-api-pilot.yml `46636113153`](https://github.com/Surtr42u/qimeng-media/actions/runs/46636113153)（1/1 绿灯）

**验证与部署边界**：本节仅为分支/PR 源码与云端 CI 交付——**PR #75 尚未合并至 `master`、未装机 8420 PC / Android 真机 / Windows 桌面壳、未向 8420 写入任何测试数据、未触碰雷电模拟器（`emulator-5554`）**；真机搜索 IME、蜂窝↔Wi-Fi Tailscale 切网、外挂字幕与桌面壳实跑待合入发包后按需验收。下一阶段（Phase 4 `P4-1` Migration `0027` + 后台 I/O 调度器 + 三路 SHA-256）详见 [REFACTOR_RUNBOOK.md](REFACTOR_RUNBOOK.md)。

## 0.1 2026-12-01 Phase 2 缩略图单档 1024px、异常容器容错、孤儿对账与双端优化（PR #74 已合入 master b8f2479b / 未装机）

按 [原地重构总控流程书](REFACTOR_RUNBOOK.md) 完成 Phase 2（分支 `refactor/phase-2-thumb-v5` → PR #74 已合入 `master@b8f2479b`，代码基线 SHA `8b7ed5d8`，数据库 schema 仍 `0026`，历史迁移 `0001`–`0026` 与 `api/openapi.yaml` 零改动）：

- **`P2-1` 单档 `1024px` 缩略图（策略 `v5`）、低并发预热与容器头探测**（`595f21e7` / `c016f8c5` / `8b7ed5d8`，`D-05`）：策略段升 `v4 → v5`，全库唯一生成 `1024px` WebP（`webpQuality=85`，缺 `libwebp` 降级 JPEG）；过渡期（Phase 2a）`size=sm|md|lg` 及缺省全映射至 `1024px` 且列表/详情统一签发完全一致的规范 URL（`thumbUrl == thumbUrlMd`），老包 `VideoStage` 零闪烁兼容且 Android 缓存不重复；新增 `thumbnail.warmup_concurrency` / `QIMENG_THUMBNAIL_WARMUP_CONCURRENCY`（默认 `2`，上限 `16`）解耦后台预热并发；ffprobe/ffmpeg 前对常规文件做 4 KiB `os.OpenInRoot` 只读魔数探测（识别 EBML/ISO BMFF 视频/FLV/AVI/Ogg/ASF/MPEG-TS，排除 `heic`/`avif`/`jp2`/`jpx`/`jpm`/`jxl`/`webp` 静图），仅当真实容器与扩展名不符时显式传 `-f <demuxer>` 并修复 Matroska `DURATION` 解析与负零时长防御。
- **`P2-2` 缩略图全量孤儿缓存对账清理**（`b228b32a` / `b472f362`）：严格通过 `os.OpenRoot(dataDir/thumbs)` 限定在缓存根内（拒符号链接/越界深度，零触碰媒体原件、永不按数量上限驱逐有效缓存），配合 256 游标全库有效资产校验、`Generator` 在途生成租约避让与 5 分钟宽限窗（`DefaultOrphanMinAge`）安全回收旧版 `v1–v4`/旧分片/孤儿临时件，支持 `EstimateOrphans` 只读估算、全回填后 1 小时冷却周期自动清理与 `thumb_orphan_*` 指标。
- **`P2-3` Web / Android 消费核查与收口**（`6c059db0`）：Web 移除设置页冗余「缩略图清晰度」档位切换（`ThumbSizePills`、`lib/thumb-size`、`use-thumb-size` 及 6 处 `applyThumbSize` 包装）；Android 修复 `QimengMediaGrid` 邻位滚动预取传 `Size.ORIGINAL` 的内存膨胀问题，改为显式 `memoryCachePolicy(CachePolicy.DISABLED)` 仅做磁盘预热，并将默认 `DiskCacheQuota` 由 `1GB` 提升至 `2GB`（保留用户已持久化配置与 4 档选项）。

云端门禁实证（代码 SHA `8b7ed5d8` 全部 **17/17** 通过，已随 PR #74 合入 `master@b8f2479b`）：

- [ci.yml `46593315729`](https://github.com/Surtr42u/qimeng-media/actions/runs/46593315729)（全 7 作业绿灯：`openapi` / `server` `-race` 7m36s / `server-windows-filing` 2m9s / `web` 2m0s / `sdk-chain` 50s / `android` 4m38s / `desktop` 1m13s）
- [docs.yml `46593315793`](https://github.com/Surtr42u/qimeng-media/actions/runs/46593315793)（2/2 绿灯：`docs` / `audit-windows`）
- [security.yml `46593315694`](https://github.com/Surtr42u/qimeng-media/actions/runs/46593315694)（7/7 绿灯：`privacy` / `go` / `npm web` / `npm desktop` / `cargo` / `glib-regression` / `dependency-review`）
- [ai-api-pilot.yml `46593315772`](https://github.com/Surtr42u/qimeng-media/actions/runs/46593315772)（1/1 绿灯）

**验证与部署边界**：PR #74 已合并至 `master@b8f2479b`——**仍未在日常 8420 PC 或真机安装、未向 8420 写入任何测试数据、未触碰雷电模拟器（`emulator-5554`）**；真实大库 `v4→v5` 迁移回收与双端实机缩略图观感待发包后按需验收。Phase 2b 协议正式删除 `size` / `thumbUrlMd` 留待双端新包稳定后执行；当前 Phase 3 交付见 `§0.0`。

## 0.2 2026-12-01 Phase 1 大瘦身、本地恢复 CLI 与研究代理出口（PR #71 已合入 master / 未装机）

按 [原地重构总控流程书](REFACTOR_RUNBOOK.md) 完成 Phase 1（分支 `refactor/phase-1-slimdown` → PR #71 已合入 `master@4ed24a08`；随后 PR #73 `986938c9` 已合入 `master@b0023e8b` 修复 `web` 的 `react-router`/`cross-spawn`/`glob` npm audit 告警使 `security.yml` 恢复 7/7 全绿；数据库 schema 仍 `0026`，历史迁移 `0001`–`0026` 零改动）：

- **`P1-1` 本地恢复 CLI 与原子热备**（`681b5f20`，`D-03`）：新增 `qimeng-server restore-snapshot` 离线恢复子命令（支持 `--dry-run`、`--remap-root` 跨机路径重映射、`.sha256` 与 `PRAGMA integrity_check` 校验、旧库保护备份与清理 `-wal/-shm`）；在线热备升级为写 `.tmp` → `PRAGMA integrity_check` → 写 `.sha256` → 原子转正，轮转联动清理 `.sha256`。
- **`P1-2` 协议裁减与服务端瘦身**（`da013bab` / `7618b2d0` / `023fa341`，`D-01`/`D-02`）：OpenAPI 裁减并移除 `deviceapply`、`portablebackup`、`localsync`、`syncchannel` 四包及对应查询；`aiauth` 对存量已退役 `device.apply` scope 做显式降级忽略并打 Warn（防旧凭据 fail-closed 阻断）；`maintenance` 按 `D-02` 冻结保留至 Phase 5 终审；保留本地热备、《作者总表.txt》镜像/导入导出、外挂字幕与历史表数据。
- **`P1-3` Android 纯客户端瘦身与轻量 APK**（`99234cf9`，`D-04`）：移除内嵌 Go 服务端、`DeviceApply*`、`LOCAL` 缓存池与手机端跨端备份，保留单池 `image_cache_nas` 磁盘缓存并安全清理废弃 `image_cache_local`；`build-apk.yml` 移除 `libqimeng.so` 与 arm64 ffmpeg/ffprobe 打包。
- **`P1-4` Web 与 AI 工具层瘦身**（`a35e31b2` / `04bfd02d`，`D-02`）：Web 移除跨端 `qimeng-backup` 与 `local-sync` 管理入口；`tools/ai_maintenance/` 升级至版本 `2.0.0` / 契约 `3.0.0` / 规则 `2026-11-30.1`（54 个工具，去跨端/ADB/内嵌分支）；`04bfd02d` 修正 `test_ai_platform_20261110.py` 中 `platform.context` 别名截断单测。
- **`P1-5` 研究 provider 网关显式代理出口**（`f2cf2ef2`，`D-17`）：新增 `research.provider_proxy` / `QIMENG_RESEARCH_PROVIDER_PROXY`（默认空行为 100% 不变，配置后规避 FlClash TUN fake-IP `198.18.0.0/15` 本地直连拦截）；继续强制 HTTPS-only、域名白名单、禁重定向、超时、响应体上限、代理凭据脱敏与代理不可达 fail-closed（绝不静默直连），未触碰 `sidecar.go`。

云端门禁实证（代码 SHA `04bfd02d` 及对应产出）：

- [codegen.yml `46441229034`](https://github.com/Surtr42u/qimeng-media/actions/runs/46441229034)（产物已回收至 `023fa341`：`api/sdk.lock` 与 `sqlc` 生成物）
- [build-apk.yml `46446153534`](https://github.com/Surtr42u/qimeng-media/actions/runs/46446153534)（纯客户端轻量 APK 出包成功）
- [ci.yml `46456996843`](https://github.com/Surtr42u/qimeng-media/actions/runs/46456996843)（全 7 作业绿灯：`openapi`/`server`/`server-windows-filing`/`web`/`sdk-chain`/`android`/`desktop`）
- [security.yml `46456996890`](https://github.com/Surtr42u/qimeng-media/actions/runs/46456996890)（全 6 作业绿灯）
- [ai-api-pilot.yml `46456997063`](https://github.com/Surtr42u/qimeng-media/actions/runs/46456997063)（Go + stdio MCP 真实闭环绿灯）
- `docs.yml`（随 PR #71 文档收口转绿后已随 `4ed24a08` 合并入 `master`）。

**验证与部署边界**：Phase 1 PR #71（`4ed24a08`）、Web 安全修复 PR #73（`b0023e8b`）与 Phase 2 PR #74（`b8f2479b`）均已合并至 `master`——**仍未在日常 8420 PC 或真机安装、未向 8420 写入任何测试数据、未触碰雷电模拟器（`emulator-5554`）**；真实 FlClash 代理外部研究查询与纯客户端轻量 APK 真机实跑待发包后按需验收。日常 PC / 真机现装旧运行包记录仍以历史装机记录为准；当前 Phase 3 交付见 `§0.0`，Phase 2 交付见 `§0.1`。

## 0. 2026-11-14 后续优化与合并（本轮执行记录）

按[后续优化与合并任务书](AI_PLATFORM_OPTIMIZATION_MERGE_TASKBOOK.md)接手 S0–S6 与
M1–M5。当前分支 `codex/ai-api-context-20261114`（PR #60），最终代码 HEAD
`f3942a28`（审查修复后；交付记录文档提交在其后）；S1–S5 源码已实现：

- `research.work`：单图/视频只读研究，path/fileRef/artifactRef 三选一，nameHint 可选；
  抽帧/dHash、Lens/provider 弱线索、候选/作品来源/证据/排除/未解决条件，候选恒
  unconfirmed、`businessWrites=0`；写入仍走原 `author.discover`。
- `artifactRef`：抽帧/研究 JSONL/证据的不透明受控引用，绑定实例/凭据/版本/授权根/
  SHA-256 与 TTL；`platform.artifact.read` 文本分页、图片标准 MCP image content。
- `admin task status/list/reconcile/renew`：可信端预算查询、GET 回读核销与续期；
  预算按 taskId+实例+凭据摘要隔离，pending 只存有界定位信息，unknown 保持阻断。
- `package.py`：最小可移植 bundle、逐文件来源清单、`verify` 与基础/可选依赖 `doctor`。

最终代码 HEAD 云端门禁全部通过（17/17）：

- [完整 CI（服务端/Web/Android/SDK/Windows 文件操作/桌面/协议）](https://github.com/Surtr42u/qimeng-media/actions/runs/43615760640)
- [AI 隔离闭环（含 MCP 真实抽帧/artifactRef 接续）](https://github.com/Surtr42u/qimeng-media/actions/runs/43615760543)
- [文档/审计](https://github.com/Surtr42u/qimeng-media/actions/runs/43615760540)
- [依赖安全/隐私](https://github.com/Surtr42u/qimeng-media/actions/runs/43615760525)

测试结果：AI 闭环 42 项命名 + 419 项 AI 回归（8 跳过；MCP 研究回归在作业安装
ffmpeg 后实际执行，不是跳过项）+ 7 项真实 Go+MCP；文档作业全 `tools/test_*.py`
517 项（13 跳过）。首轮失败保留：docs 曾因并发 artifact 读取测试把图片当文本、以及
核销路径证据直接抛错而 2 项失败，已分别修正为文本夹具/结构化 `rejected` 且保留
pending（859f0212）；MCP 研究首轮因合成 X 账号 16 字符不匹配保守正则而失败，补诊断
后修正为合法账号（097c5988）；审查修复后 CLI 上传回读夹具缺 `addedAt` 又失败 1 项，
补齐后通过（f3942a28）。以上均为云端合成数据/临时目录，未向 8420 写入测试数据。

独立只读审查（M1）发现并已修复：P1 研究 probe 不再枚举调用方 frameDir 的任意文件；
planRef 在预算预留前解析，未决写入可核销；研究本地副作用不再进入业务未决写入。
P2 补齐 upload 回读 `addedAt` 防预存资产误判、artifact 文本同 fd 校验防链接替换、
模型可见预算摘要隐藏媒体名、frames 字符串上限、并发 report 快照、规则默认 full、
`newAuthorNames` 回读；P3 同步能力图版本/工具数、分发排除日志/.env 变体、清理孤儿
blob、STATE_DIR 绝对路径与 API base 规范化。相关回归已加入并随上述云端作业执行。

未完成/受限：本机未配置 GPT-6 Luna max，独立模型盲测未执行，不以同一主代理回归冒充
盲测；真实外部 provider/Lens 网络、真实作者原帖确证、NAS/真机、远程 Streamable HTTP
MCP 仍未验收；分发物只在云端测试中构建/校验，未在仓库外长期环境实际安装。工具包/
契约/规则版本为 `1.7.1`/`2.1.0`/`2026-11-22.1`。

M4/M5：PR #60 已合并到 master，merge commit `38e98062`（包含 `fc815e45`）；合并后
ci/文档/依赖安全均成功。`codex/ai-api-context-20261114` 与
`codex/tag-picker-stable-20261113` 远程/本地分支已删除；未合并的 dependabot 分支
属于独立依赖 PR，保留。

## 0.1 2026-11-15 双端 0.2.3 安装与 ZCode MCP

用户要求构建并安装最新双端，同时把 MCP 接入 ZCode；构建全部在 GitHub Actions 完成，
未在本地编译或跑单测。以下为实际安装记录，`§2` 的 2026-11-12 表格是历史来源，不再代表
当前已装版本。

- **PC 构建**：[build-pc run 43692155432](https://github.com/Surtr42u/qimeng-media/actions/runs/43692155432)
  成功；artifact `pc-windows-amd64` ZIP SHA-256 `05a1b7a5…`、16,209,116 bytes。
  解包后 121 个清单项（服务端 1 + Web 120）逐文件 SHA-256/大小与 `release-manifest.json`
  一致；服务端 `-version` 为 `0.2.3`、revision `38e98062`、`modified=false`、schema26；
  OpenAPI/SDK 锁摘要与 master 一致。
- **PC 安装**：未发现 8420 旧进程；整体替换 `server/qimeng-server.exe` 与 `web/dist`，
  原 exe/Web 保留在忽略的 `build/deploy-latest-20261115/old-pc/`，`qimeng-data/`、
  配置和媒体根未移动。启动后 `healthz/readyz` 均 200，HTTP 返回的 `index.html`
  SHA-256 与已安装 `web/dist/index.html` 一致；进程路径为
  `server/qimeng-server.exe`。日常启动脚本会复用健康后端，不重复启动。
- **Android 构建**：首轮 [build-apk run 43692157676](https://github.com/Surtr42u/qimeng-media/actions/runs/43692157676)
  出 0.2.3/code38 并安装；随后按用户截图修复标签弹层（PR #62，merge `c84bff91`），
  最终重新构建 [build-apk run 43695963988](https://github.com/Surtr42u/qimeng-media/actions/runs/43695963988)
  成功。最终 artifact ZIP SHA-256 `c34f6547…`；APK 34,587,827 bytes、SHA-256
  `f483a395…`，包名 `media.qimeng.app`、versionName `0.2.3`/versionCode 38，
  签名证书 SHA-256 `8f62ba55…`，内嵌 `libqimeng.so` 含 revision `c84bff91`。
- **标签弹层修复**：`DetailTagSheet` 由固定屏幕 80% 高度改为最大 80%（内容少时
  按内容收起、内容多时候选池内部滚动）；“新建标签/添加”行移出滚动区、固定在保存栏
  上方，消除用户截图中的大块空白。同步 `GUIDE_UI` 与 `android/README`；云端
  Android assembleDebug/test/lint 与完整 CI 通过。
- **Android 安装**：按用户指定安装到已连接真机 NX721J（arm64，未使用默认设备或
  雷电模拟器）；两次 `adb install -r` 均成功，未卸载、未清数据。升级前为
  0.2.2/code37；最终 firstInstallTime `2026-09-12 13:08:45` 保持不变，
  lastUpdateTime `2026-11-15 16:57:21`；回拉已安装 base.apk 的 SHA-256 与最终
  候选 APK `f483a395…` 完全一致；启动过一次用于标签弹层视觉复核，用户确认修复。
  后台/Doze/SAF 仍未验收。
- **ZCode MCP**：在用户级 `~/.zcode/cli/config.json` 增加 stdio 服务 `qimeng-ai`
  （未写仓库、未改工作区配置；原配置备份为 `config.json.bak-20261115`）。使用新签发
  的只读+研究 AI 客户端凭据（scope `read,research`，明文只在用户级环境，未打印/未入库）；
  MCP 进程实测发现 56 项工具，`author.query`、`research.context`、`health.check`
  均成功。当前 ZCode 会话在配置写入前启动，新会话/重启 ZCode 后生效；撤销入口为
  服务端 `ai-client revoke`（同 DataDir）。
- **数据与清理**：本轮没有向 8420 写测试数据；AI 客户端凭据创建是本次 MCP 接入的
  正式配置写。`local-sync/` 仅有已处理的 `.synced/作者总表.txt`，无待导入文件；
  Android 未卸载/清数据。未删除 `server/console.err`。

## 0.2 2026-11-16 桌面端旧界面修复、双端安装与本批数据同步

用户报告桌面端启动显示最早的 M1 验收页，并要求修正 `DVA 34` 归属（实际为朱诺）、未识别作者归入 `其他搁置`、修复实际操作问题后云端编译安装。

- **根因与修复**：8420 上的后端由上一轮手动启动，工作目录不是 `server/`，默认相对静态目录 `../web/dist` 未命中，按设计回退内嵌 M1 验收页。源码 `74597408` 在相对 `web.static_dir` 于 cwd 未命中时按可执行文件目录再解析一次；`_server-common.cmd` 同时固定绝对 `QIMENG_WEB_STATIC_DIR=%~dp0web\dist`。新增 `resolveStaticDir` 单测；另用隔离实例（端口 18421、临时数据目录、cwd=仓库根、默认相对路径）实测仍投放与 `web/dist/index.html` SHA-256 一致的 React Web。
- **PC 构建/安装**：[build-pc run 43873526041](https://github.com/Surtr42u/qimeng-media/actions/runs/43873526041) 成功，安装 revision `74597408`、`modified=false`、0.2.3/schema26；exe SHA-256 `0a44a5540d5cc2f1bfa91c18d7216f8eba45b8a5a6f69e860be6839e6d1a4873`，Web 120 文件。旧 exe/Web 保留在忽略的 `build/cloud-pc-20261116/previous/`；`qimeng-data/`、配置和媒体根未移动。启动后 healthz/readyz 200，`/` 与 `web/dist/index.html` SHA-256 一致；桌面壳加载该地址即新 React Web。
- **APK 构建/安装**：[build-apk run 43873579739](https://github.com/Surtr42u/qimeng-media/actions/runs/43873579739) 成功，0.2.3/code38，签名证书 SHA-256 `8f62ba55…`；候选与安装后回拉 base.apk 的 SHA-256 均为 `72cd0c695e888877a8f07f27486c308b1b0bf8179e57e90dabf19adb384dc84a`（34,587,355 bytes）。按用户指定安装到真机 NX721J（未使用默认设备/雷电模拟器），未卸载、未清数据；firstInstallTime 保持 `2026-09-12 13:08:45`，lastUpdateTime `2026-11-16 21:16:54`。
- **数据修正**：PC 通过正式 API 把 `守望先锋  DVA 34.mp4` 改为 `守望先锋  朱诺 19.mp4`（FPSBlyck 关联保持）；`守望先锋  DVA 35.mp4` 与 `生化危机  格蕾丝 5.mp4` 关联既有常规作者 `其他搁置`。手机磁盘先改名（大小 34,395,127、mtime `1794831480` 保持），再由设备结果包应用。
- **手机同步**：设备结果包任务 `d9ef9fc2-6ffd-4e7f-8f09-18bafeecbf75` 状态 `applied`，`hashVerified=true`；authoritativeState assets 7851/authors 178/assetAuthorRefs 8003/tags 21/assetTagRefs 1258/viewEvents 22756；手机当前备份 SHA-256 `d269442feb94acad65d506246ae88a8fa5b9a5a6443fbadaa0f33613280d0a70`，sidecar 一致。回读：`朱诺 19` 存在、`DVA 34` 不存在；`DVA 35` 与 `格蕾丝 5` 的作者均为 `其他搁置`；`朱诺 18/19` 仍为 FPSBlyck；作者总表 SHA-256 `fba82690…` 与 PC 完全一致。FPSBlyck 档案与离线头像仍在备份中。
- **操作问题**：本机 MCP 配置（仓外 `~/.zcode/cli/config.json`）补充 `author.profile.write`/`library.write`/`backup.export`/`device.apply` 权限与 `akiryo`、`新建文件夹`、`资料维护` 媒体根；MCP 重启后生效。手机原设备令牌失效，已用 PC 新签发的 `device.apply`/`phone-main` 专用令牌替换；旧令牌未回显、未入库。
- **验证边界**：本分支完整 CI/文档/依赖安全由 PR 触发，结果以 PR 为准；桌面壳未做窗口级截图验收，以服务端投放字节一致和用户实际打开为准；手机后台 Worker/Doze/SAF 仍沿用既有未验收边界。

## 1. 当前使用形态

本轮分工已按用户2026-11-14纠正：后续代码实现与审查由主代理负责；GPT-6 Luna max
仅用于独立执行测试和反馈报告。前期 Luna 参与过实现/只读审查，已停止该分工，
已有代码由主代理逐段核对并补充授权/未决操作/缓存及呈现边界，不将 Luna 审查当作验收证据。

2026-11-14 后续通用MCP优化代码24d2b23e：默认full稳定清单，lazy仅显式可选；默认超时覆盖工具/合法请求预算并留25秒收尾，显式上限不被覆盖，副作用超时保留原ID回读提示。Windows研究子进程关闭stdin/不创建控制台；脚本非零退出映射partial/failed，MCP的isError、文字与结构状态一致，CLI/recipe停止失败任务。沿用标准stdio，不新增私有MCP或远程HTTP入口。

- 代码24d2b23e[AI闭环](https://github.com/Surtr42u/qimeng-media/actions/runs/43572051430)与[文档工作流](https://github.com/Surtr42u/qimeng-media/actions/runs/43572051421)通过：337项AI回归（12跳过）、7项真实Go+MCP和42项命名；全量应用CI/安全状态查看PR #60，不借旧head宣称全部门禁通过。
- 实际Codex无discovery配置即发现54项，查询成功，不依赖刷新；同一视频通过MCP在1.21秒生成元数据及15/50/85%三张帧，源SHA256一致、无警告。运行来源39706da2，后续24仅统一失败文字状态并由云端回归保护；便携工具已刷新至24，清单分别记录安装与实测来源。先前仅加长等待仍跑满300秒，后台启动修正后才成功，保留失败，不能只归因于120秒外层限制。
- 13套隔离数据库的测试AI凭据全部撤销，原库33表及5份原件守恒，进程/端口关闭。仅复制媒体与隔离实例；真实作者归属、provider地址限制、其他宿主及NAS仍未验收。私有报告build/ai-acceptance-20261114.local/MCP-COMPATIBILITY.md。下面保留前一轮验收来源。

2026-11-14 现项目 AI API 优化已实现并完成指定隔离场景，范围见[平台任务书 §1.6](AI_PLATFORM_TASKBOOK.md#16-上述优化的现项目实现与验收入口2026-11-14)。工具包1.6.0/契约2.0.0/规则2026-11-14.1，54项工具；代码来源10753707。默认只读、任务授权/持久预算、结果有界续读/planRef、作者查询稳定分页已接线，补单文件精确改名，未改批量编号公式。

- 云端代码10753707的[完整CI](https://github.com/Surtr42u/qimeng-media/actions/runs/43483449014)、[文档](https://github.com/Surtr42u/qimeng-media/actions/runs/43483448895)、[安全](https://github.com/Surtr42u/qimeng-media/actions/runs/43483448974)、[AI闭环](https://github.com/Surtr42u/qimeng-media/actions/runs/43483448982)全部通过：AI回归333项（12跳过），独立真实Go+MCP7项通过，另有命名42项。跳过项不冒充通过；实际Go测试在专用作业执行。
- 应用0.2.3/code38来源73c1b26a：[PC出包](https://github.com/Surtr42u/qimeng-media/actions/runs/43471005233)、[APK出包](https://github.com/Surtr42u/qimeng-media/actions/runs/43471011043)成功，121份云端文件逐项核对。之后仅改独立工具层/文档，OpenAPI与SDK锁摘要一致，不重标应用来源。安装到独立便携目录与指定qimeng_api35测试用户；未覆盖日常PC或真实手机。
- 全新Luna max只做黑盒测试：查作者及关联文件、未命中查询、只读权限判断、简介修改/清空均完成；精确改名首轮发现工具缺口，补入口后实际写成但返回缺tool字段，修正后回读同ID/作者/哈希；上传并关联作者成功，主代理独立核对只新增一份、大小/哈希/作者一致。首次失败和复测分开，不能写成全部首轮通过。模型token/费用未取得遥测，不据JSON字节估造降耗比例。
- 当前Codex原生App Server0.167.0-alpha.4.1：lazy初始化9项，describe后仍9项，未观察到宿主刷新；full模式54项且查询成功，故该宿主用full兼容。该项为实现者手动接入、0模型turn，与Luna自然语言测试分开；未改长期Codex配置。
- 手机标签实测24项候选点选前后位置全部一致、数字自然排序、当前标签置顶且内部滚动，取消/保存重开与浅深色核验；不显示候选勾选图标。Web相册/详情/标签取消/整理入口完成实际交互，无页面错误日志；未将浏览器测试冒充Tauri原生全交互验收。
- 实测发现并修复上传源校验、旧租约拒绝与媒体探测输入拒绝误留未决预留；网络/超时等不确定写入仍保留待核验项。中断后任务时间预算过期由可信端核对结果再续期，未重置调用计数。精确改名普通资产不追加编号，COS仍沿用整理流程。
- 识图采用同一个新Luna max、不同作者的图/视频副本、全类别MCP权限和后台搜索；首次路径授权配置、误锁和外部provider ADDRESS_BLOCKED、用量中断均保留。候选与可靠归属分开，不能把搜索返回200或原库既有关联当作原帖证据；完整私有记录见本机忽略目录报告。
- 原库33张表全行摘要、最初3份原件及后来图/视频2份原件的哈希/大小/修改时间核对一致，8420无测试写入。私有证据和报告位于忽略目录build/ai-acceptance-20261114.local；测试凭据/进程清理结果另见该报告。NAS、真实手机后台和长期服务仍未验收。

2026-11-13 后续只读复核：AI 按需入口已实现，但尚无端到端低消耗/新模型自主任务验收。静态测得默认 51 工具 Schema 45,295 UTF-8 字节，五张任务卡 1,975–5,909 字节；发现默认全量、作者默认全返、组合输出无统一总额、摘要续读、兼容性全授予与确认非授权、统一任务预算等缺口及后续验收见[平台任务书 §1.5](AI_PLATFORM_TASKBOOK.md#15-当前-ai-api-的效果上下文与待补验收2026-11-13)。仓外 Next 规划已同步技术建议与 S33–S36；本轮只改文档，无应用实现、服务/媒体操作、新模型任务或重构实施。该静态大小不代表模型 token/费用。

2026-11-13 用户要求实际 Codex 接入测试并补全闭环。用 Codex App Server 0.167.0-alpha.4.1 原生 MCP 客户端、工具包/契约 1.5.0 与隔离 Go 云端产物 `ab37e0c7`（modified=false），发现 51 个工具；31 次实际调用中 23 次正常、8 次预期拒绝。已核验目录/Schema、隔离库和合成资产查询、参数/未知工具与 404 传播、工具只读及服务端 403、合成作者 prepare 无写入、确认/指纹门禁、revision 0→1 回读、同计划 already_applied、全新连接读回和撤销缓存窗口后 401。8 个测试凭据全部撤销，目标端口关闭、未发现本轮残留进程；未改全局 Codex 配置、未向 8420 写测试数据。脱敏记录与摘要留忽略目录 `build/codex-mcp-trial.local/`。

测试由当前实现者逐次经官方 `mcpServer/tool/call` 选择调用，没有让测试客户端读项目源码或原始媒体；未启动额外模型 turn，不冒充全新 AI 自然语言盲测。首次独立客户端继承桌面定制 node_repl transport 后启动失败，改用仅加载测试 MCP 的进程级配置后通过，未改原配置。桌面 GUI 热挂载、其他客户端、全部业务工具与 NAS 长期运行未验收；本轮无应用实现修改或部署。

2026-11-12 用户明确要求手机和电脑一起更新，已完成同源 `9137ce0a` 云端产物安装：PC 0.2.2/schema26 后台运行，arm64 真机 0.2.2/code37 同签名保留数据覆盖安装。完整门禁、实际安装字节、PC 健康与数据回读见 §2；未打开浏览器、桌面壳或手机 App。此为现项目手机内嵌过渡形态维护；Next 仍为 PC/NAS 单核心、手机纯客户端。

2026-11-12 AI API 定向修复：显式改名拒绝编码替换符；命名计划按图片/视频独立编号，类别绑定校验/指纹；工具包/契约 1.5.0、规则 2026-11-12.1，新增正式上传 prepare/apply、异步扫描工具和 media.ingest。真实服务验证还发现并修复 MCP 吞掉 HTTP/网络错误的问题，现保留状态/服务端 code/脱敏正文，与 CLI 语义一致。隔离修复验证未操作手机或现装实例；后续按上述授权完成双端部署，始终未向 8420 写测试数据。现项目修复与仓外 Next 规划分别交付。

- 功能提交 `ab37e0c722b575589e49408f7669ea632d3c705e`：[真实 Go+stdio MCP 云端集成](https://github.com/Surtr42u/qimeng-media/actions/runs/43197531163) 六项全部通过；命名 42 项、AI 回归 291 项（11 跳过）通过；[文档工作流](https://github.com/Surtr42u/qimeng-media/actions/runs/43197531028) Python 全集 395 项（11 跳过）通过，文档影响检查因缺 tools/README 同步失败，已在后续文档提交补齐，不能把该次工作流写成全绿。SDK 由[云端 make sdk](https://github.com/Surtr42u/qimeng-media/actions/runs/43196658612)生成，摘要锁已回收；总 CI 状态按 PR 当前 head 核对。
- 同 revision 的 Windows 云端产物 `-version` 确认 revision/clean 状态；本次模型经后台隔离服务和 stdio MCP 控制台逐次选择 15 次工具调用：发现/任务卡、fileRef 定位、上传确认拦截/执行/同 ID 重放、资产回读、作者单字段计划/确认/写入/回读及未授予权限拒绝。12 次正常返回、3 次预期拒绝；作者 revision 0→1，上传重放返回同一资产且查询仅一项。临时进程和数据已清理，未改全局 MCP 配置。此为实现者手动实调，不能冒充全新 AI 无源码盲测或其他客户端接入验收。

面向未来 NAS 的自托管多端媒体库，当前用户尚无 NAS，以手机单机与 PC 过渡使用。Android 可运行内嵌 Go 服务端；Web/PWA 和 Tauri 连接 PC/服务器。M0–M6 的历史收官记录保留在 PROJECT_PLAN，不能当作当前版本在未来具体 NAS 硬件上已验收的证据。

用户2026-10-25明确：现在实际使用的是本项目的App和Web；另一个项目的纯本地旧App已经停用，不列为现用客户端或持续同步端。旧项目只保留历史交互/领域依据；当前源码和本次已安装包均按用户要求退役v1备份导入，见ADR-0050及§2的实际装机记录；已经迁入本项目的浏览、收藏等历史记录仍是本项目数据，停用旧App不表示应删除这些记录。旧App是否卸载、遗留文件是否仍落盘本次未核验，也未授权清理。

| 使用方式 | 入口 |
|---|---|
| PC 日常服务端 | 根目录 `启动-浏览器.bat` / `启动-无头后端.bat`；8420，数据在 `qimeng-data/` |
| Android 连接 PC/未来 NAS | 登录页NAS/电脑模式自动发现、最近成功地址记忆；手填为备用 |
| Android 单机 | App 本机模式；回环 `127.0.0.1:18430`，详见 android/README |
| 桌面连接壳 | 设置窗填写服务器地址，配置见 desktop/README |
| 本机同步（可选） | `local-sync/<库名>/`；开启条件、成功移走语义见 API files 专题 |
| 外部 AI 工具平台（可选） | 本机 CLI / stdio MCP（`tools/ai_maintenance/`）；AI 客户端凭据与审计管理为 8420 管理员端点，已随当前 PC 包安装；未改全局 MCP 配置，未在真实库试写 |

## 2. 当前源码、运行包与验证边界

### 双端实际安装

| 端 | 已安装来源 | 实际核验 |
|---|---|---|
| PC 服务端与 Web | 9137ce0a，0.2.2/schema26（2026-11-12 安装） | release-manifest revision=9137ce0a、modified=false；exe SHA-256 778d8a1d…（27,763,712 bytes），Web 120 文件逐一匹配清单；后台实际响应进程路径/端口连接归属已核对，healthz/readyz 均 200，HTTP index 与资源字节匹配；schema26 和六表计数升级前后一致 |
| arm64 手机内嵌 | 9137ce0a，0.2.2/code37（2026-11-12 安装） | 同签名（证书 SHA-256 8f62ba55…）`adb install -r` 成功；versionCode37/versionName0.2.2，firstInstallTime 保持 2026-09-12，lastUpdateTime 2026-11-12 19:12；已安装 base.apk 回拉 SHA-256 fb3804b9…与候选完全一致；内嵌 Go revision=9137ce0a/clean/android/arm64，ffmpeg/ffprobe 固定摘要匹配；安装阶段未启动 App，后续由用户本机导出本轮合并输入；后台/SAF/Doze 仍未验收 |
| 桌面连接壳 | 原壳加载PC托管Web | 本轮更新共享Web，沿用现有壳 |

2026-11-12 安装来源完整 SHA 为 `9137ce0ab7e0fd335707eec1326e79d414c50987`：[完整 CI](https://github.com/Surtr42u/qimeng-media/actions/runs/43204036891)、[安全](https://github.com/Surtr42u/qimeng-media/actions/runs/43204037341)、[文档](https://github.com/Surtr42u/qimeng-media/actions/runs/43204036896)、[MCP 集成](https://github.com/Surtr42u/qimeng-media/actions/runs/43204036915)、[PC 出包](https://github.com/Surtr42u/qimeng-media/actions/runs/43204294915)与[APK 出包](https://github.com/Surtr42u/qimeng-media/actions/runs/43204026708)全部同 SHA 通过。原始 artifact ZIP 摘要匹配 GitHub digest，安装后的 exe/Web/APK 再次比对清单。后补文档提交不重标安装来源；[PR #59](https://github.com/Surtr42u/qimeng-media/pull/59)已合并（bceb1540；本轮草稿为PR #60）。

本次 PC 更新前现场 exe 实际为 `d977ece8`（旧表 `0b951acc` 只代表 11 月 8 日历史记录），按正常控制台信号停服并确认退出后整体替换程序与 Web，保留原 DataDir、配置、媒体根和本机同步环境。升级前后：assets7758、authors177、asset_authors7910、tags21、asset_tags1200、view_events22334；启用库根均可达。旧 exe/Web、旧手机 APK、两份云端包及去敏前核验材料保存在忽略目录 `build/deploy-ai-api-20261112/`；同 schema 普通更新未做全量媒体/DB 副本，不承诺仅换回旧程序即可完整数据回退。手机首轮安装会话被系统拒绝，USB 离线恢复后同签名安装成功；未改手机权限或常亮设置、未卸载/清数据。

历史 2026-11-08 同源 0b951acc 的[完整 CI](https://github.com/Surtr42u/qimeng-media/actions/runs/42464337155)、[依赖安全](https://github.com/Surtr42u/qimeng-media/actions/runs/42464337173)（privacy 首轮下载 gitleaks 504，重跑通过）、[文档](https://github.com/Surtr42u/qimeng-media/actions/runs/42464337149)、[PC 出包](https://github.com/Surtr42u/qimeng-media/actions/runs/42464677564)、[APK 出包](https://github.com/Surtr42u/qimeng-media/actions/runs/42464680279)均通过；该次安装记录见 §10。

历史 796d813f 的[完整CI](https://github.com/Surtr42u/qimeng-media/actions/runs/42263379160)、[安全](https://github.com/Surtr42u/qimeng-media/actions/runs/42263379165)、[文档](https://github.com/Surtr42u/qimeng-media/actions/runs/42263379174)、[PC出包](https://github.com/Surtr42u/qimeng-media/actions/runs/42263417541)、[APK出包](https://github.com/Surtr42u/qimeng-media/actions/runs/42263427121)均通过；CI 首轮 Windows 文件操作作业因环境清理失败，重跑同一作业后通过（同 SHA 门禁）。APK 版本 0.2.1/code35，证书 SHA-256 与既有安装一致；实际安装字节与核验记录在忽略目录。

### 2026-11-08 增量（已安装 0.2.2 于双端）

2026-11-08 合并 PR #44/#45 并在工作区继续交付以下能力；当时安装为 0b951acc/0.2.2（PC schema26、手机 code36），当前已安装来源见 §2。真机后台、Doze/FGS、SAF 撤回、断网恢复等运行期事项仍未验收：

- Go AI 权限：新增 8 个写 scope（asset.write/asset.upload/asset.delete/tag.write/source.write/library.write/trash.restore/maintenance.execute）与方法+路径映射，未映射写仍默认拒绝；AI 客户端管理与审计查询 HTTP 端点仅管理员会话可用，AI token（含 admin scope）403；撤销/轮换约 5 秒缓存生效。
- 按客户端令牌桶限流（默认 600/分、突发 120，0 关闭，429 + Retry-After），进程内单实例。
- 维护任务外部执行器受控通道（claim/heartbeat/steps/artifacts/complete + fencing leaseToken，30–1800 秒），worker 恢复按完整已完成步骤跳过（修复 >50 步重复副作用）。
- 设备结果包服务端权威校验：manifest 可选 expectedState，回传时读库绝对计数并与段摘要核对，结果新增 authoritativeState/expectedStateMatches/expectedStateDiff/hashVerified，migration 0026 只增 verification_json。
- Android：领取/待办按 nextCursor 全量翻页（100/页、上限 2000）；本机模式自助签发设备令牌；设置页只读最近任务卡。
- AI 工具 1.4.1：48 个工具、toolContract 1.4.0、rulesVersion 2026-11-10.4；本地文件发现 `files.storages`/`files.search` 与 fileRef、读写根分离、原语统一权限/恢复校验、MCP 发现元工具常驻、规则一致性检查。

验证、未完成项与下一步测试清单见 §10。

### 数据与实际功能

- 2026-11-12 用户另行授权双端数据更新，重点为最新标签修改。用户在本机模式明确导出成功后，拉取 20:12 最新 v2 并核对远端摘要；与电脑导入前快照按正式身份规则全部匹配 7758 项。35 项标签组差异均为手机新增，未出现电脑独有关联被移除的分歧。本次经正式 `POST /import/qimeng-backup?authorProfileConflict=keep` 合入电脑，标签关联 1200→1258，新增 385 条原身份事件；未改名、整理或查看媒体内容，模型仅接收统计核验结果。
- 导入后与手机快照机器回读：标签组/词表、7910 条作者关联、22432 条便携事件的原身份及字段、点赞/时间轴、TXT、关注、偏好和作者资料/离线头像内容均一致；手机已包含电脑本次可便携导出的原有数据，无需反向重复导入。173 位作者的实例内 revision 各自保留，不当作资料差异；标签组已知修改时间仍分别保留（PC 1 项、手机 120 项），不伪造或用导出时间补齐。电脑实际 DB 为 assets7758、authors177、asset_authors7910、tags21、asset_tags1258、view_events22719；其中既有 287 条未入本次便携导出的历史仍保留。库根可达，healthz/readyz 200，唯一导入提示为固定的库根核对提醒。
- 最新手机快照在比较结束时摘要未变；导入前双端快照、电脑合并后导出、回执及去敏前计数记录保存在忽略目录 `build/sync-tags-20261112/`。这是本次回读时点的对齐，不是持续自动双向同步或手机后台 Worker 验收。当前“较新且两端时间已知则替换，其余并集”规则未修改；空组/旧备份删除保护未由本轮全新增场景验证，不能承诺严格最新覆盖。仓外 Next 规划已补 R23、设计 §6.6、S31/S32，基线 PLN-20261112-05，单 PC/NAS 后端与手机纯客户端不变。

- 2026-11-06 历史核验：手机最新状态先导出，再经正式v2双向合并。最终以界面明确完成后的真实导出核对，7246个媒体的作品身份、类型、大小和尺寸，153位作者业务档案、7385条作者关联、20个标签及1135条标签关联、21402条浏览事件、14785条历史条目、1659条逐日统计、839条累计统计、时间轴、点赞收藏、关注和推荐权重一致。包含135份离线头像、120份中文译文。设备目录、登录与运行配置沿用各端实际位置。
- 本轮15份媒体已按现有命名规范入库，后补手机新增作品已核对原件并同步电脑。作者名称规范化为ATE_Toon，重复旧作者行已在正常界面删除，7条旧关联均已由9条规范作者关联覆盖。未确认作品继续保留待审，Dmon 3在双端均无作者关联，不能自动挂靠。
- 当前作者资料默认分组只读，按组进入编辑，保留X原文及中文切换，其他来源进入详细资料。列表、详情弹窗均使用离线头像。维护页为紧凑目录卡与三任务入口；所有共享媒体网格统一连续加载及邻近窗口有界缩略图预取。
- 手机主TXT与完整备份内authorMasterTxt一致。主TXT含已核实主页、X主页和证据链接；简介、译文、离线头像及完整业务元数据由v2承接。原始审计、设备信息、逐文件摘要和应用结果只保存在忽略目录。

### 三代保存与时区收尾（2026-11-06）

- 作者主表与完整备份各保留最新、上次、上上次三代，采用中文文件名。自动、手动和导入前保护共用同一备份链；原始TXT仍由v2内部保存，目录停止额外输出片段与历史副本。两端维护目录均核对为三份TXT、三份JSON及其摘要，加阅读版、索引与说明共15个文件，旧生成文件已清理。上传归档继续采用现有原件副本规则。
- 手机实际连续两次导出，相同数据未轮换上次/上上次，历史两份摘要保持，最新备份摘要及主TXT与authorMasterTxt一致。六次混合手动/自动写入的三代上限、外部待导入文件保护及Go主表轮换均有云端回归。新维护页面和两个历史恢复入口已在真机查看，截图和逐项证据只留忽略目录。
- 安装前复核发现一轮误把待覆盖暂存文件当成手机导出，原先的全字段一致证据已撤回。最终改为等待明确完成提示、确认文件更新并校验摘要后回读，实际手机新增事件已正式合入电脑。
- Android内嵌Go原默认UTC，已通过手机系统IANA时区注入及启动设置time.Local修正。正常v2导入从原事件重建日统计，双端北京时间日界与逐日明细实际对齐，跨日启动回归及完整门禁通过。
- 一致性按业务内容核对。跨实例资产ID、本机入库记录、关联溯源时间、维护修订、标签组已知/未知编辑时间及物理文件时间分别保留其真实来源；Windows文件时间精度及历史副本mtime不同不能据此改写事件或伪造加入日期。标签组仍执行迁移专题的时间裁决，完整备份字节无需跨设备相同。

### 保留的限制

Web内置浏览器目录选择仍返回AbortError，页面持续显示未绑定。实际维护目录内的主TXT、阅读版与完整备份已核对，PC服务端主表镜像绑定与浏览器授权是两个独立状态。用户明确要求保留现场以后自行处理，本轮停止重试；尚未对照普通浏览器，根因不能确认。浏览器自动备份目录写回未验收。

当前自动新作筛选尚未接入，作者新作区提供发布入口。x86_64内嵌SQLite SIGSYS、长期后台、真实网络切换与未来NAS硬件不在本轮验收范围。旧阶段记录与失败证据完整保留于[2026-11-04～06交付归档](history/DELIVERY-20261104-20261106.md)，更早记录见[2026-10-26～31归档](history/DELIVERY-20261026-20261031.md)。

外部 AI 平台尚无 Web 管理 UI；动作级确认 token、多实例共享限流、backup.import、Android 设备配对/设备身份证明与临时包清理仍未实现；研究 provider 仍受本机 fake-IP DNS 影响（未放宽 SSRF）。新增能力的验证边界与下一步测试见 §10。

## 3. 当前维护结果与后续边界

PR #59 已于2026-11-12合并（bceb1540；当前本轮草稿为 PR #60）；早期草稿 PR42 的交付来源仍保留历史记录，后补文档不重标已安装包。数据一致性是各次回读时点的结果，两套单机服务之后各自新增数据仍须通过现有同步流程合并。常规维护不自动重启旧任务书或已暂停的身份研究。两代备份、Android Worker、设备结果包 API、服务端权威回读、外部执行器通道与 AI 客户端 HTTP 管理已包含在 §2 当前安装包中；真实维护目录未执行两代迁移，标签按既定要求保持明文。设备配对、包清理与真机后台同步仍未实现/未验收，端到端桥接不能写成已具备，具体边界见 §9.3/§10。

## 4. 本地操作约定

- 8420 为真库，禁止写测试脏数据；隔离验证不重用其数据目录。Android 显式选择 `qimeng_api35` 或用户指定真机，禁止操作雷电 `emulator-5554`。
- 自动构建/单测/基准走云端，本地文档静态检查与只读隐私扫描/hook按[协作规范](../AI_README_FIRST.md#验证与交付)执行。此前获授权的隔离云端产物运行验证不构成长期设备/真实数据测试许可；日常由后端托管web/dist，同源门禁、安装字节和现场结果分开记录。
- 部署核对产物同SHA的完整CI/安全/文档及签名/身份；审查遵守[Review guidelines](../AGENTS.md#review-guidelines)，结果按提交记录。某次安装不等新增审查的历史范围不作永久豁免，不主动重复触发或修改额度设置。
- 日常启动链保留 dev 免密及局域网监听是已接受例外，仅限受信家庭内网；生产/远程关闭 dev。机制、风险与适用范围统一见 SECURITY「开发模式」。
- 密钥、真实设备标识和个人环境详情不得入库。

glib GHSA-wrw7-89jp-8q8g / RUSTSEC-2024-0429 的现行处理见[SECURITY依赖与供应链](SECURITY.md#依赖与供应链)，历史证据见本节上方链接的交付归档。Cargo audit 通过或 GitHub 告警来源变化本身不证明缺陷已修复，必须同时保留源码来源、实际依赖解析及优化回归证据；不迁移 GTK/Tauri 主栈、不手工关闭告警。

## 5. 外部AI维护任务交接（2026-11-06）

> 2026-11-07 更新：现行执行清单已迁移到[外部 AI 接入平台统一任务书 V2](AI_PLATFORM_TASKBOOK.md)与 [ADR-0056](adr/0056-独立AI接入平台架构.md)；本节保留历史交接记录，最新状态见 §9。2026-11-08 更新：外部执行器通道、AI 客户端 HTTP 管理/审计/限流与设备权威回读增量见 §10；当前安装见 §2。

用户要求混合媒体下载后由外部AI研究、校对命名、补作者/头像/链接/双语简介并执行清理与关联维护，任务后台执行、双端可用，未来延伸到NAS云端模型。第二批需求（2026-11-06）重新划定范围：[ADR-0052](adr/0052-外部AI维护需求修订.md)取代ADR-0051的标签加密部分，取消标签加密、外部代号与AI标签维护；新增本地维护权限（只读服务端数据目录、授权维护目录读写、业务写入走正式API）、无前台 PC→手机桥接、作者清理/去重、两代备份分代目录与可发现规则包。

交接入口为[详细任务书](AI_MAINTENANCE_TASKBOOK.md)，含用户场景、工具契约、本地维护权限与无前台跨端通道、规则包、后台任务、两代备份及阶段验收。规则包/只读 CLI（第六百九十二笔）、作者合并端点（第六百九十一笔）、持久任务账本端点（第六百九十六笔，[ADR-0054](adr/0054-持久维护任务队列.md)）与 PC→手机设备结果包服务端 API（第六百九十七笔，[ADR-0055](adr/0055-手机无前台维护结果包协议.md)）已实现；worker 执行器、Android Worker/配对、Web 任务中心、作者清理工具和两代备份布局仍未实现，现行三代备份与标签明文继续有效。

该节记录时运行包为796d813f（PC 0.2.1/schema22、arm64 APK code35；当前见 §2）；后续实现者按任务书P0核对现状与缺口再逐阶段推进，不把文档完成当作代码或装机完成。P0 底稿见[现状、缺口与最小方案](AI_MAINTENANCE_P0.md)：P1 规则包/CLI、P2 作者合并与 P3 持久账本已落地；P4 第一刀（设备结果包服务端 API）已交付源码与 SDK 但**未安装**（2026-11-08 更新：worker 执行器、Web 任务中心、Android Worker 与两代布局均已实现源码；设备配对、包清理、真机与安装仍未完成，见 §10）。后续项目重构须继承任务书记录的场景、权限、恢复及数据不变量。

## 6. 研究流水线（2026-11-06）

服务端 provider 网关与本机 Lens sidecar 代理已按 [ADR-0053](adr/0053-研究流水线API集成.md) 集成：`GET /api/v1/research/context`、`POST /api/v1/research/providers/{provider}/query`（fxtwitter/pixiv/yandere/e621/wayback/steam/bing 固定矩阵）、`POST /api/v1/research/lens`（multipart，loopback sidecar）。安全 HTTP 出口（仅 https、域名白名单、禁重定向与环境代理、DNS 后校验公网地址、超时与响应上限）、provider/minute 与 Lens/hour/day 进程内预算、证据落盘（剥会话参数、不入库）同批落地；协议先改 OpenAPI，SDK 与 `api/sdk.lock` 由 `make sdk` 生成。

**实际状态：已随 796d813f 安装，并完成一次真实实例试验（2026-11-07）。** PC 以临时 `QIMENG_RESEARCH_*` 环境启动（日常启动 bat 不带这些变量，研究仍默认关闭）：`GET /research/context` 返回 `enabled=true`、sidecar available、7 个 provider；`POST /research/lens` 真实返回 200/约 13 秒，`frameSha256` 与真实库图片一致，但 `links=[]`、top 域多为噪声（再次验证 best-effort）。`POST /providers/fxtwitter/query` 返回 `provider_unavailable / ADDRESS_BLOCKED`：本机 DNS 把域名解析到 `198.18.1.x`（保留测试段，常见于代理 fake-IP 模式），被安全出口的 SSRF 校验拦截；未为打通而放宽安全策略，需本机切真实 DNS/redir-host 或后续另立显式逃生配置再验。真实 429/503/504 映射仍未触发。已知缺陷与限制见[研究 API 专题](api/research.md)。

## 7. 持久维护任务队列（2026-11-07）

> 2026-11-07 本轮补充：Go worker（租约/心跳/逐步记录/恢复/按 kind 领取）、同幂等键不同载荷 409 冲突保护与 Web 任务中心已实现源码，见 §9；本节其余描述为上一轮交付时点的历史状态。2026-11-08：外部执行器受控通道（`/api/v1/maintenance/executor/*`，fencing leaseToken）与 worker 恢复修复已实现源码，见 §10。

维护任务账本已按 [ADR-0054](adr/0054-持久维护任务队列.md) 落地 P3 第一刀：migration `0023_maintenance_jobs` 新增 `maintenance_jobs/maintenance_steps/maintenance_artifacts` 三表；`server/internal/maintenance` 提供状态机、幂等、租约字段与步骤/工件索引；OpenAPI 新增 `POST/GET /api/v1/maintenance/jobs`、`GET /api/v1/maintenance/jobs/{id}` 与 `POST …/{id}/pause|resume|cancel` 六个端点，SDK 三端与 `api/sdk.lock` 同批生成（331 项）。创建幂等（同 key 返回既有任务，201/200），非法迁移/终态 409 `STATE_CONFLICT`，不存在 404；任务载荷/预算为有上限的 JSON 对象，工件正文不入库。

**2026-11-07 当时状态：已实现、未安装；当前安装见 §2。** 本轮未在现装 PC/手机部署，也未对真实库创建任务；现装仍为上文 796d813f。worker 执行器尚未实现——没有进程消费 queued 任务，租约 `Claim/Heartbeat/Complete` 与步骤/工件写入只是包内原语、无 HTTP 端点；Web 任务中心、PC→手机桥接、`author.cleanup.prepare/apply` 与 MCP 适配仍未做（2026-11-08 更新：worker、外部执行器通道、Web 任务中心、Android Worker 与两代布局已实现源码，见 §10；设备配对/包清理与真机仍未做）。业务 `go test` 按仓库规定走云端 CI，本地已跑 `go build ./...`、`gofmt`、`go vet` 与 `make sdk`。端点无独立开关，但因无 worker，创建后任务只会停在 queued（或人工暂停/取消）。

## 8. 设备结果包 / PC→手机无前台维护服务端（2026-11-07）

按 [ADR-0055](adr/0055-手机无前台维护结果包协议.md) 与 [AI 维护 P0](AI_MAINTENANCE_P0.md) §4.5 落地 P4 第一刀（仅服务端）：migration `0024_device_apply_tasks` 新增 `device_apply_tasks`/`device_apply_segments` 两表与索引；`server/internal/deviceapply` 提供 manifest 校验、段文件落盘与 SHA-256 复算、状态机、惰性过期、领取/回传/取消幂等；OpenAPI 新增 `POST/GET /api/v1/device/apply-tasks`、`GET …/{id}`、`POST …/{id}/claim`、`GET …/{id}/segments/{kind}`、`POST …/{id}/result`、`POST …/{id}/cancel` 七个端点，SDK 三端与 `api/sdk.lock` 同批生成（355 项）。包体为 manifest JSON + masterTxt ≤1MiB + v2Backup ≤64MiB，整体 66MiB 上限；段字节落 `<dataDir>/device-apply-packages/<taskId>/`，数据库只存元数据；声明字节数或 SHA-256 不符在任何写库前拒绝。领取对已 claimed 任务幂等（无领取者身份），回传仅对完全相同的归一化结果幂等，其余终态变更 409。

**2026-11-07 当时状态：已实现、未安装；当前安装见 §2。** 本轮未在现装 PC/手机部署，也未对真实库登记/领取/回传任何包；现装仍为上文 796d813f。Android Worker（WorkManager 周期拉取、充电+Wi-Fi、前台立即应用、回读与清理临时包）、配对/设备身份、真机后台领取/应用/回传、包字节清理与 Web 结果包界面均未实现（2026-11-08 更新：Worker 源码、服务端权威回读、全量翻页与本机设备令牌已交付，见 §10；配对/包清理与真机仍未做）；`targetDeviceId` 只是不透明标签，不能当作设备授权。业务 `go test` 按仓库规定走云端 CI，本地已跑 `make sdk`（含 `go build ./...`）、`gofmt`、`go vet`、文档/隐私/迁移检查；测试只用临时 SQLite、临时包目录与合成字节。

## 9. 外部 AI 接入平台与维护执行面（2026-11-07 本轮交付）

本轮按[统一任务书 V2](AI_PLATFORM_TASKBOOK.md)（R0–R7）与 [ADR-0056](adr/0056-独立AI接入平台架构.md) 交付源码、测试与文档；本节记录 2026-11-07 的源码交付范围。2026-11-08 已把后续增量构建为 0.2.2 并安装到 PC 与手机（§2、§10）；本节区分「源码交付 / 本机验证 / 云端 CI / 安装 / 真实数据与设备验收」。

### 9.1 源码交付范围

| 阶段 | 交付 |
|---|---|
| R0 | [AI 接入平台 R0 审计](AI_PLATFORM_AUDIT.md)：脚本清单、三分类、复用/退役映射、规则漂移 A1–A9、最小变更计划；[统一任务书 V2](AI_PLATFORM_TASKBOOK.md) 纳入仓库并取代旧任务书作为现行清单；旧任务书/P0 标记历史来源；ADR-0056 与索引、AGENTS/AI_README_FIRST/llms/ARCHITECTURE/CAPABILITY_MAP 入口同步 |
| R1–R3 | `tools/ai_maintenance/` 统一工具核心：分离版本（platform/toolContract/rulepack/openapiSha）、25 个显式注册工具（supported/planned 如实）、分块 OpenAPI 能力核对（端点+方法+必需字段）、统一 CLI（保留旧只读子命令与 `--json`/退出码，新增 version/tools list/tool call）、计划指纹/确认/执行/回读框架、作者链受控写入（档案 prepare/update、cleanup prepare/apply、merge、asset.authors prepare/apply）、人工字段保护与 409 处理；旧 `tools/import_creator_profiles.py` 转发统一实现（环境变量兼容映射，不回显 token） |
| R4 | `tools/ai_maintenance/mcp_server.py` stdio MCP 适配器：JSON-RPC 2.0 子集（initialize/notifications/ping/tools.list/tools.call/取消与超时），与 CLI 共用同一 dispatch 与工具 Schema；协议层用两个独立合成客户端验证；**真实 AI 客户端（Codex/Claude 等）接入未实测**，README 已如实说明。扩展性增量（2026-11-07 用户补充）：精简领域目录 `platform.catalog`、按需 `platform.tool.describe`/`platform.rules`、注册表只存惰性 `module:handler` 引用、模块缺失/废弃/禁用降级、权限与发现分离（`QIMENG_AI_GRANTED_PERMISSIONS` 在 `execute_tool` 强制）、MCP 完整 `tools/list` 保留；管理员 Bearer 绕过风险已在 README/ADR/rules 记录为正式开放 AI 写入前的隔离前置项 |
| R5 | `server/internal/maintenance` Go worker：按注册 handler 的 kind 领取、租约 TTL+心跳、有界并发、逐步骤记录、暂停/取消后停止并保留已提交步骤、租约过期/重启后从已完成步骤续跑不重复副作用、panic 兜底、`backup_export` 内置 handler（复用 `backup.Manager`）与工件记录；同幂等键不同载荷指纹返回 409；由 `cmd/qimeng` 组合根以 `safego.Go` 启动，参数为具名配置/`QIMENG_*`；无 handler 的 kind 保持 queued 供未来外部 AI 执行器，未开放 HTTP 领取端点（2026-11-08 更新：已开放受控执行器通道，见 §10） |
| R7 | 两代备份布局：`server/internal/authorattach` 作者镜像在 `path` 祖先目录为 `当前`/`current` 时按同根兄弟 `上次`/`previous` 推导上一代，两代独立摘要、先提交当前再写新当前、相同数据不轮换、上次代摘要不符/不可读拒覆盖、旧 flat3 行为不变；`tools/migrate_backup_layout.py` 默认只读核对、`--apply` 复制生成两代、绝不删除；Web `maintenance-folder.ts` 与 Android `MaintenanceFolderRepository` 同约定两代轮换并保留旧布局只读兼容；文档见 [作者镜像两代分代目录](api/authors.md#作者总表镜像的两代分代目录2026-11-07) |
| 追加需求 2（2026-11-07 第二轮） | 9 个已报告问题修复（PR #44 Codex inline finding）：媒体目录筛选改用 GET /assets directory、计划绑定/校验实例、作者删除前复检档案/来源、cleanup merge 参数、按作者名回读、MCP 取消与写串行、Android 两代历史备份读取、Worker 租约 fencing（每次领取唯一 token + 未过期校验 + 步骤/工件事务围栏）；工具层按需工作流 `platform.playbook` 与 MCP async；Go 侧 ADR-0057 P1 首批（migration 0025 ai_clients/ai_audit、aiauth scope/审计、设备级 device.apply+device_ids、本地 `qimeng ai-client` 管理）；Android 后台设备结果包 Worker（WorkManager、设备令牌、SAF/所有文件访问门禁、领取/下载/应用/回读/回传）源码与 JVM 测试 |
| 追加需求 | 组图命名与作品编号（§6.6）：Go 命名解析纯函数（`server/internal/filing/workname.go`）区分主作品编号与组内页码、`/assets/name-suggestions` 对组图页建议下一作品编号；AI 工具层 `media_naming.py` 规划/校验/回读引擎与 `media.organize.prepare/apply` 适配（计划确认后才执行，自动改名判失败）；搜索语义与文件名显示（§6.7）：共享 Go 谓词 `qimeng_search_token`（数字按独立数字段、组图页码 `(n)` 定位、列表/计数/分面同口径），Web 搜索结果完整文件名/换词加载态/详情复制与 Android 搜索缩略图下短名/详情完整名+复制（Lead 直接实现并补 JVM 单测）同批交付 |

### 9.2 本机验证与云端 CI

- 本机实际执行：`python -m unittest discover -s tools -p 'test_*.py'`（142 项）、AI toolkit/MCP/命名/迁移工具单测、`check_docs.py`（142 文件 0 错误）、`check_privacy.py --mode worktree`（passed）、server 下 `go build ./...`、`go vet ./...`、定向 `go test`（maintenance/authorattach/filing/store/search/httpapi 相关）、sqlc v1.31.1 重新生成比对；Web 侧 vitest（维护库/任务中心）与 `tsc --noEmit`；Android 未构建（云端 CI 为编译门禁）。
- **云端 CI（HEAD ed712fcd）**：[ci 42376690218](https://github.com/Surtr42u/qimeng-media/actions/runs/42376690218) 七 job 全绿（服务端 go vet/golangci-lint/go test -race/go build、Web tsc/build/vitest/Playwright、Android assembleDebug+单测+Lint、SDK 生成链、桌面壳、Windows 原生文件操作、redocly）；[文档 42376690202](https://github.com/Surtr42u/qimeng-media/actions/runs/42376690202) 与 [依赖安全 42376690209](https://github.com/Surtr42u/qimeng-media/actions/runs/42376690209) 通过。基础交付 d1ef39f9 的 ci 42370683863 亦全绿。
- 未执行：全量 `go test ./...`（按仓库约定走云端 CI）、Android Gradle 构建/单测、vite build、真实服务端联调。
- **2026-11-08 合并/增量提交的云端 CI 尚未运行**：PR #44/#45 合并后的新提交与本条记录的 2026-11-07 门禁不是同一 SHA，不能沿用为已通过证据；本轮状态见 §10。

### 9.3 未验收边界（安装状态见 §2/§10）

- 2026-11-08 已安装 0.2.2 到 PC/手机；以下为仍待运行期验收的边界：两代维护目录未迁移真实维护目录（迁移工具只在合成目录验证）；组图命名与媒体整理未在真实媒体库执行；AI 工具未对真实实例运行写入；MCP 未接真实 AI 客户端；Android 搜索文件名/详情复制未真机走查；搜索修复未在真实大库与内嵌模式做性能/行为验收。
- **9 个已报告问题的修复均只在本机做定向验证**：AI 工具 5 项（新增 test_ai_regressions 12 项）、Web 两代备份 24 项、Android 历史备份 28 项、Worker fencing 定向 go test；未跑全量、未接真实库/真实维护目录。
- **Go AI 客户端凭据（ADR-0057 P1/P2）已随 §2 当前包安装，真实库接入未验收**：P1 本地 `qimeng ai-client`、scope/审计/设备级隔离；2026-11-08 增 HTTP 管理端点（仅管理员会话）、审计查询、8 个写 scope 与按客户端限流（见 §10）。Web 管理 UI、动作级确认 token、多实例共享限流、真实管理员/AI 客户端验收仍未做；进程缓存使异地撤销/轮换约 5 秒生效。
- **Android 后台 Worker 已随 §2 当前包安装，未真机验收**：历史 JVM 单测 device 纯逻辑 37 项、compileDebugKotlin，以及后续增翻页/本机令牌/最近任务的记录见 §10；本次安装来源的云端 Android 编译/单测/Lint 门禁均已通过。Doze/厂商后台限制、后台拉起内嵌 FGS、SAF/所有文件访问授权撤回、真实 PC→手机端到端、断网/进程被杀恢复均未验证；无段级进度持久化（进程强杀可能重下整包）；claimed 恢复已按 nextCursor 全量翻页（2026-11-08）；readback 默认仍是导入响应增量，manifest 可声明 expectedState 由服务端做绝对计数校验（见 §10）；设备令牌依赖服务端 ADR-0057 P1（旧服务端会 401，本实现不回退会话 token）；本机内嵌单机模式已可自助生成设备令牌（2026-11-08，仅内嵌实例预设地址）。
- 外部 AI 执行器受控通道已实现源码（fencing leaseToken/租约围栏，见 §10），但真实外部执行器、多执行器并发与 NAS 未验收；Android 设备配对（短码/二维码）与临时包清理未实现；2026-11-08 已安装 0.2.2（PC schema26、手机 code36），运行期后台/SAF/Doze 仍待真机验收。

## 10. 2026-11-08 外部 AI 平台与执行面增量（已安装 0.2.2）

合并 PR #44（外部 AI 平台、维护执行面、Android Worker 源码）与 PR #45（作者 TXT 硬约束、研究工具包）后，本轮继续交付并在 2026-11-08 构建安装 0.2.2。**PC 与手机已安装 0b951acc/0.2.2（PC schema26、手机 code36），业务计数升级前后一致；未做真机后台/Doze/SAF 运行期验收，未向真实维护目录执行设备包回传或外部执行器领取。** 0b951acc 的云端 CI/安全/文档/出包均绿，链接与产物哈希见 §2。

### 10.1 源码交付与本机验证

| 范围 | 交付 | 本机验证 |
|---|---|---|
| Go AI 权限 | 新增 asset.write/asset.upload/asset.delete/tag.write/source.write/library.write/trash.restore/maintenance.execute；方法+路径映射扩展，未映射写默认 deny；AI 客户端管理/审计查询仅管理员会话，AI token 即使带 admin scope 也 403 | aiauth/httpapi 定向 `go test`；未跑全量/race |
| 限流 | 每客户端 600/分、突发 120，`QIMENG_AI_RATE_LIMIT_PER_MINUTE`/`_BURST` 可调，0 关闭；429 `RATE_LIMITED` + `Retry-After` | aiauth/httpapi 定向测试；未压测 |
| 外部执行器 | `/api/v1/maintenance/executor/claim`（无任务 204）与 `jobs/{id}/{heartbeat,steps,artifacts,complete}`；fencing `leaseToken` 30–1800 秒（默认 120）；旧 token 409 `LEASE_LOST`；完整 completedSteps | maintenance/httpapi 定向 `go test` |
| 设备权威回读 | manifest 可选 expectedState；服务端绝对计数 + deviceLocalHashes 核对；结果暴露 authoritativeState/expectedStateMatches/expectedStateDiff/hashVerified；migration 0026 只增 verification_json | deviceapply/httpapi 定向测试（临时 SQLite、合成包） |
| Android | 领取/待办按 nextCursor 全量翻页（100/页、上限 2000）；本机模式设备令牌自助签发；只读最近任务卡（20 条）；本地/远端共用 runner | `:core:data` device/token 50 项通过；`:feature:manage`/`:app` compileDebugKotlin + hiltJavaCompileDebug 成功 |
| AI 工具 1.4.1 | 48 工具（新增 `files.storages`/`files.search`、fileRef 与本地权限）；错误目录新增 7 码；rulesVersion 2026-11-10.4；读写根分离、原语统一策略与覆盖/恢复安全修复 | Python 288 项通过；未接真实客户端/未安装 |

### 10.2 明确未做/未验收

- 已于 2026-11-08 构建并安装 0.2.2/code36（PC schema26）；0b951acc 云端 CI/安全/文档/出包均绿。仍未做真机后台/Doze/SAF 运行期验收。
- 未真机/模拟器验证 Android 后台（Doze/厂商后台、FGS、SAF 授权撤回、断网/进程被杀恢复）；未验证设备配对/设备身份证明与临时包 GC。
- 未对真实库/真实维护目录执行设备包回传、权威计数比对或外部执行器领取；未验证多执行器并发与租约竞争。
- Web 无 AI 客户端管理 UI（HTTP 端点已存在）；无动作级确认 token（当前仅 scope）；无多实例共享限流；backup.import 仍为规划；研究 provider fxtwitter 仍受本机 fake-IP DNS 拦截（未放宽 SSRF）；无 NAS 硬件验收。

### 10.3 下一步测试清单

1. ~~合并提交云端 CI 转绿~~（2026-11-08 已完成：0b951acc 的 CI/安全/文档全绿，链接见 §2）。
2. 隔离实例验证 AI 客户端管理：创建/列表/轮换/撤销、明文 token 只返回一次、AI token 访问管理端点 403、审计 keyset 分页、限流 429 + Retry-After。
3. 隔离实例验证执行器：claim/204、心跳、步骤/工件幂等、暂停/取消/过期/重领后 409 `LEASE_LOST`、>50 步恢复不重复副作用。
4. 隔离实例验证设备包：expectedState 命中/不符/未声明、deviceLocalHashes 少报/不符、相同结果重放不产生 409。
5. ~~构建并安装到 PC 与 arm64 手机~~（2026-11-08 已完成：PC 0.2.2/schema26，手机 0.2.2/code36，同签名保留数据；证据见 §2）；后续升级仍按 §4 记录安装字节与来源。
6. Android 真机（显式 `qimeng_api35` 或用户指定设备）：充电+Wi-Fi 后台领取→导出→应用→回读→回传；Doze、进程被杀、授权撤回、本机模式令牌生成。
7. 设备配对/设备身份证明与临时包 GC 实现后再验跨设备误领/结果冒用。
8. 研究 provider 在本机真实 DNS 下复验 fxtwitter；不为此放宽 SSRF。

