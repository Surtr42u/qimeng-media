# `qimeng-media` 原地重构总控流程书与进度台账（Runbook & Ledger）

> **文档角色**：本轮 `qimeng-media` 原地重构（Phase 1–7）的唯一调度总控台、模块化任务卡集与实时进度台账。面向**主代理（调度/规划/验收）**与**跨会话/换模型无缝接手**设计。
>
> - **基线版本**：分支 `master`（`8f20740a`）+ PR #70 基线提交 `802a14ba`（含本流程书初版与 `tools/twitter_skill/`），当前数据库 schema `0026`
> - **目标形态**：单中心 Go 服务端（PC 原生 / 未来 NAS Docker）+ 纯客户端（Android / Web / Tauri 2 薄壳）+ 轻量外部 AI（MCP + Go 服务端硬约束）
> - **权威边界**：协议以 [`api/openapi.yaml`](../api/openapi.yaml) 为准，红线与审查口径以 [`AGENTS.md`](../AGENTS.md) 为准，协作与文档同步以 [`AI_README_FIRST.md`](../AI_README_FIRST.md) 为准，当前运行包与真机/PC 现场记录以 [`HANDOVER.md`](HANDOVER.md) 为准。

---

## 1. 60 秒冷启动接手协议（换 AI / 新会话必读）

任何新接手的主代理，**无需通读全仓**，按以下 5 步即可在 1 分钟内无缝接棒：

1. **只读核查现场状态**（仅执行只读命令）：
   - `git status -sb` 与 `git branch -vv`（确认当前分支与工作区洁净度）
   - `gh pr list --state open` 与 `gh run list --limit 10`（确认在途 PR 与云端 CI 状态）
2. **读取本文件 §2「实时进度总控看板」**：
   - 定位「当前活跃 Phase」「下一个状态为 `TODO` 或 `IN_PROGRESS` 的模块 ID」与「最近一次 `master` 绿灯 SHA」。
3. **读取本文件 §3「冻结架构裁决」中与当前模块相关的 `D-xx` 条目**：
   - 这些裁决已基于 `8f20740a` 源码核实并拍板，**严禁推翻或绕过**；确有新发现冲突时必须升级回报用户。
4. **按本文件 §4 对应「模块化子代理任务卡」派发子代理**：
   - 主代理**只做理解、拆解、调度派发、代码复核、云端 CI 跟踪与回写总账**，不亲自大段编写业务源码。
5. **严格遵守以下不可触碰的 6 条硬红线**：
   - **真库禁写**：日常 `8420` 端口与 `qimeng-data/` 为生产真库，**严禁任何测试写入**。
   - **设备禁越界**：Android 操作必须显式指定 `qimeng_api35` AVD 或用户授权真机，**严禁触碰 `emulator-5554`（雷电模拟器）**。
   - **全云端构建测试**：自动编译、全量单测、SDK 生成、APK/PC 打包一律走 GitHub Actions；**本地仅允许源码编辑、轻量静态检查（`tools/check_docs.py`、`tools/check_privacy.py`、`tools/check_migrations.py`）与 git/gh 调度**。
   - **OpenAPI 先行（ADR-0009）**：接口变更先改 `api/openapi.yaml`，再经云端 `codegen.yml` 生成并回收 `api/sdk.lock` 与 `server/internal/store/db/`；`httpapi/gen/`、`web/src/api/generated/`、`android/sdk/` 为忽略生成物，**禁止手改生成物**。
   - **Migration 只增不改（ADR-0011）**：`0001`–`0026` 严禁修改或删除；所有变更从 `0027` 起连续编号只增。
   - **隐私零泄露**：口令、令牌、密钥、设备序列号、真实内网地址、含本机用户名的绝对路径**禁止入库、禁止写入文档/测试/日志**。

### 1.1 主/子代理分工与模型约定（已启用 `/swarm` 团队模式）

通用模型分级选型、3 场景复用阈值、并发上限与工作区安全红线以 [`AI_README_FIRST.md`「多代理协同与子代理规范」](../AI_README_FIRST.md#多代理协同与子代理规范) 为全仓唯一权威定义；本节仅约定本轮重构中的角色映射与命名示例。

| 角色 | 职责范围 | 工作区模式 | 模型策略 |
|---|---|---|---|
| **主代理（Coordinator）** | 项目理解、前置探路注入零盲搜 Brief、维护本流程书与 Swarm Overview、拆解派发任务卡、审阅回执、合批调度 `codegen`/CI、组织合入与汇报放行（**不亲自下场写业务代码**） | 主工作区 | 主控协调（超高思考强度） |
| **核心重构 Worker（`core-dev` / `p<N>-core-*`）** | 按单张任务卡精准实施核心服务端/协议/架构重构、编写单测、同步受影响权威文档与执行本地静态检查（按 `AI_README_FIRST.md` 复用与轮换上限执行，严格 ≤2 活跃并发） | 并行/写代码一律使用 `workspace:"share"` 隔离工作副本，提交落盘后再供合入 | **`gemini-4-neon-high`**（Neon 高） |
| **主力执行 Worker（`light-ops` / `p<N>-web-*` / `p<N>-android-*`）** | 承担边界清晰的端到端实现（Web 交互、Android UI 与性能/缓存调优、常规 CRUD/筛选透传）、安全补丁与文档/台账收尾（配合零盲搜 Brief + `Neon 高` 终审；遇卡点原地升档 `Neon 高` 不销毁重建；与核心任务共用并发 ≤2 上限） | 写改时使用 `workspace:"share"`（只读核查复用现有热工作区） | **`HY 极高`**（Gemini 4 Hydrogen，极高思考强度） |
| **独立审查 / 验证 Worker（`verifier` / `p<N>-verifier`）** | 按 `AGENTS.md` Review guidelines 做只读 diff 审查、检查裁决 `D-xx` 与 `D-15` 落实情况、盯云端 GitHub Actions 验收结果（同阶段复用，跨阶段换血） | `workspace:"inherit"`（只读，不修改业务文件） | **`gemini-4-neon-high`**（Neon 高） |
| **防卡顿监控（`monitor`）** | 按内置 `swarm_monitor` 规则仅在全员停摆时唤醒对应成员 | `workspace:"inherit"` | 沿用系统默认 |

### 1.2 云端工作流矩阵（GitHub Actions）

所有交付的“已完成”判定**必须以当前 commit SHA 对应的云端实际通过 Run URL 为唯一凭证**，严禁以旧 SHA 或本地肉眼检查冒充已验证：

| 工作流文件 | 触发方式 | 覆盖范围与门禁作用 |
|---|---|---|
| [`.github/workflows/codegen.yml`](../.github/workflows/codegen.yml) | 推送 `codex/codegen/**` 分支或 `gh workflow run codegen.yml --ref <branch>` | 运行 `sqlc@v1.31.1 generate` 与 `make sdk`，产出 `generated-sources` artifact（保留 7 天）。用 `gh run download <run-id> -n generated-sources` 回收后，**将 `api/sdk.lock` 与 `server/internal/store/db/*.sql.go`/`models.go` 提交入库** |
| [`.github/workflows/ci.yml`](../.github/workflows/ci.yml) | `push` / `pull_request` | 7 个核心作业：`openapi`、`server`（Go 测试 + race + lint/depguard + AST 纯函数门禁）、`server-windows-filing`（Windows 原生文件/路径回归）、`web`、`sdk-chain`、`android`、`desktop` |
| [`.github/workflows/docs.yml`](../.github/workflows/docs.yml) | `push(master)` / `pull_request` | 全量 `tools/test_*.py`、`tools/check_migrations.py`、`tools/check_docs.py`（链接/索引/PR 改动文档影响）、Windows 审计与隐私单测 |
| [`.github/workflows/security.yml`](../.github/workflows/security.yml) | `push` / `pull_request` / 手动 | `privacy`（隐私与密钥扫描）、`go/npm/cargo-vulnerabilities`、`glib-regression`、`dependency-review` |
| [`.github/workflows/ai-api-pilot.yml`](../.github/workflows/ai-api-pilot.yml) | `pull_request` / 手动 | Go + stdio MCP 真实闭环集成测试与命名/研究回归 |
| [`.github/workflows/build-pc.yml`](../.github/workflows/build-pc.yml) | `push` / 手动 | 输出 PC Windows `qimeng-server.exe` + `web/dist` 与 `release-manifest.json` |
| [`.github/workflows/build-apk.yml`](../.github/workflows/build-apk.yml) | 手动 `workflow_dispatch` | 输出签名 Android APK（Phase 1 瘦身后为纯客户端轻量包） |

---

## 2. 实时进度总控看板（Live Ledger）

> **更新铁律**：每当任意子模块状态跃迁（派发、提审、等待 CI、合并完成、遇到阻塞）或发生换班交接前，**主代理必须第一时间原位更新本节**。

### 2.1 当前指针（断点快照）

| 字段 | 当前值 |
|---|---|
| **当前阶段** | **Phase 5 Wave 2a 已启动（小卡切分防顶满：`P5-3c` 作者头像离线缓存 + `maintenance.sql.go` 清理 ‖ `P5-5b-web` Web 协议消费与任务中心拆除），分支 `refactor/phase-5-metadata-ai`** |
| **当前活跃分支 / PR** | `refactor/phase-5-metadata-ai`（已推送至 `2c1eefab`，含 Wave 1/1.5 与 `codegen 47623851405` ✓） |
| **最近一次 `master` 绿灯基线** | `ed2c970a`（PR #78 蓝图文档定稿；最近代码基线 `3954fa33` 含 Phase 4 PR #77 17/17 全绿，schema `0027`） |
| **当前并行执行模块** | `p5-avatar-cleanup`（`Neon 高`：`P5-3c`）‖ `p5-web-5b`（`HY 极高`：`P5-5b-web`）；严格 ≤2 活跃并发 |
| **当前已占用的最新 Migration** | `0028_source_character_truth`（已落盘且通过云端 `sqlc` + `go build` 校验；下一可用编号：`0029`） |
| **下一跳动作 / 换班接手点** | `P5-3c` 落盘后补跑 1 次云端 `codegen.yml` → Wave 2b：`P5-4a`/`P5-4b`（MCP 两层漏斗 + 原生 `twitter.archive` + `author.avatar.update` + §20 `bot_purge_groups` 收敛 + `QIMENG_*` 零硬编码 + 吸纳并脱敏清理本地未提交改动）‖ `P5-5b-android`（Android 角色消歧胶囊）→ Wave 3：`p5-verifier` 独立只读审查 → 17/17 云端 CI 全绿 |

### 2.2 全阶段模块化进度总表

状态枚举：`TODO`（未开始）｜`IN_PROGRESS`（子代理实施中）｜`REVIEW`（主代理/独立审查中）｜`CI_PENDING`（云端验证中）｜`DONE`（已验收合并）｜`BLOCKED`（阻塞）｜`DEFERRED`（明确延后）

| 模块 ID | 所属阶段 | 模块名称 | 前置依赖 | 可并行组 | 状态 | 分支 / PR | 已验证 SHA | 云端 CI 凭证 | 备注 / 剩余未验边界 |
|---|---|---|---|---|---|---|---|---|---|
| `P1-1` | Phase 1 | 服务端本地恢复 CLI（`restore-snapshot`）+ 热备原子落盘与 `.sha256` | 无 | `G1-A` | `DONE` | `master` (PR #71) | `681b5f20` / `4ed24a08` | `ci` `46456996843`（7/7 ✓）/ `security` `46456996890` ✓ | 已合入 `master@4ed24a08`；`verifier` 通过（`#17`），满足 `D-03`/`D-15`；8420 PC 未装机验收 |
| `P1-2` | Phase 1 | OpenAPI 协议裁减 + 服务端瘦身（去 `deviceapply`/`portablebackup`/`localsync`/`syncchannel`） | 无（仅 `main.go` 入口整合） | `G1-A` | `DONE` | `master` (PR #71) | `da013bab` / `023fa341` / `4ed24a08` | `codegen` `46441229034` ✓ / `ci` `46456996843` ✓ / `security` `46456996890` ✓ | 已合入 `master@4ed24a08`；`verifier` 通过（`#21`），满足 `D-01`/`D-02` |
| `P1-3` | Phase 1 | Android 瘦身（去内嵌 Go、`DeviceApply*`、`LOCAL` 缓存池与手机端跨端备份）+ 轻量 APK CI | `P1-2`（协议冻结） | `G1-B` | `DONE` | `master` (PR #71) | `99234cf9` / `4ed24a08` | `ci(android)` `46456996843` ✓ / `build-apk` `46446153534` ✓ | 已合入 `master@4ed24a08`；`verifier` 通过（`#29`），净删 13,313 行，纯客户端 APK 出包成功（`D-04`）；真机未装机 |
| `P1-4` | Phase 1 | Web 与 `tools/ai_maintenance` 退役入口清理 + 部署/Makefile 清理 | `P1-2`（协议冻结） | `G1-B` | `DONE` | `master` (PR #71) | `a35e31b2` / `4ed24a08` | `ci(web)` `46456996843` ✓ / `ai-api-pilot` `46456997063` ✓ | 已合入 `master@4ed24a08`；`verifier` 通过（`#24`），净删 3,473 行，AI 工具层 `2.0.0`/`3.0.0`/`2026-11-30.1`（54 工具，`D-02`） |
| `P1-5` | Phase 1 | 研究 provider 网关显式代理出口支持 + 拓展优化 + ADR-0053 决策记录 | `P1-2`（避免 `config` 冲突） | `G1-C` | `DONE` | `master` (PR #71) | `f2cf2ef2` / `4ed24a08` | `ci(server/win)` `46456996843` ✓ / `security` `46456996890` ✓ / `ai-api-pilot` `46456997063` ✓ | 已合入 `master@4ed24a08`；`verifier` 通过（`#27`），零新增依赖、fail-closed 不动 `sidecar.go`（`D-17`）；真实 FlClash 代理未装机验收 |
| `P1-6` | Phase 1 | Phase 1 云端 `codegen` + 全套 CI 验收、独立只读审查与文档同步（含 PR #73 补齐 Web 安全门禁） | `P1-1..P1-5` | 串行收口 | `DONE` | `master` (PR #71 / PR #73) | `4ed24a08` / `b0023e8b` | PR #71 全绿合入 `4ed24a08`；PR #73 (`986938c9`→`b0023e8b`) 使 `security.yml` 7/7 恢复全绿 | PR #71 已合入 `master@4ed24a08`；PR #73（`b0023e8b`）修复 `react-router`/`cross-spawn`/`glob` 告警，未向 8420 写测试数据、未触碰 `emulator-5554` |
| `P2-1` | Phase 2 | 服务端缩略图单档 `1024px`（策略 `v5`、异常视频容器头探测、后台低并发、兼容映射） | Phase 1 `DONE` | `G2-A` | `DONE` | `master` (PR #74) | `595f21e7` / `c016f8c5` / `8b7ed5d8` / `b8f2479b` | `ci` `46593315729`（7/7 ✓：`server` `-race` 7m36s、`server-windows-filing` 2m9s、`openapi`、`sdk-chain` 50s）/ `docs` `46593315793`（2/2 ✓）/ `security` `46593315694`（7/7 ✓）/ `ai-api-pilot` `46593315772`（1/1 ✓） | 已合入 `master@b8f2479b`；`v5` `1024px` WebP (`webpQuality=85`)、4 KiB 容器头魔数探测、`warmup_concurrency=2`、`size=sm/md/lg` 映射 `1024px` 且 `thumbUrl == thumbUrlMd`；未装 8420 PC |
| `P2-2` | Phase 2 | 缩略图全量孤儿缓存对账清理（仅扫 `dataDir/thumbs/`，租约避让，零触碰原件） | `P2-1` | `G2-B` | `DONE` | `master` (PR #74) | `b228b32a` / `b472f362` / `8b7ed5d8` / `b8f2479b` | `ci` `46593315729`（7/7 ✓）/ `docs` `46593315793`（2/2 ✓）/ `security` `46593315694`（7/7 ✓）/ `ai-api-pilot` `46593315772`（1/1 ✓） | 已合入 `master@b8f2479b`；`os.Root(dataDir/thumbs)` + 256 游标 + 租约与 5m 宽限窗避让 + `EstimateOrphans`/1h 周期清理与 `thumb_orphan_*` 指标；未在真实大库装机验收 |
| `P2-3` | Phase 2 | Web / Android 缩略图消费核查（Coil 网格下采样/缓存上限、移除双层冗余）+ Phase 2 收口 | `P2-1`, `P2-2` | 串行收口 | `DONE` | `master` (PR #74) | `6c059db0` / `8b7ed5d8` / `b8f2479b` | `ci` `46593315729`（`web` 2m0s、`android` 4m38s、`desktop` 1m13s 全 ✓）/ `docs` `46593315793`（2/2 ✓）/ `security` `46593315694`（7/7 ✓） | 已合入 `master@b8f2479b`；Web 去冗余清晰度档位切换、Android `QimengMediaGrid` 邻位预取改仅磁盘预热与默认 `DiskCacheQuota` 升 `2GB`；未在 8420 PC/真机安装，Phase 2b 删 `size`/`thumbUrlMd` 留待双端新包稳定后执行 |
| `P3-1` | Phase 3 | 服务端搜索分词增强（`天使15` 命中 `天使 15`）+ 删库主动 `cancel()` 在途扫描 | Phase 2 `DONE` | `G3-A` | `DONE` | PR #75 | `6cc1b6e3` / `e76bf2b7` | `ci` `46636112964`（7/7 ✓：`server` `-race` 11m24s、`server-windows-filing` 1m44s）/ `docs` `46636112983`（2/2 ✓）/ `security` `46636112948`（7/7 ✓）/ `ai-api-pilot` `46636113153`（1/1 ✓） | 分支 17/17 一次全绿待 PR #75 合入；`searchtoken.Match` 纯函数尾数分词（`D-06`）+ `CancelLibraryScan` 删库/禁用主动取消在途扫描；未合入 `master`/未装 8420 PC/未向 8420 写测试数据 |
| `P3-2` | Phase 3 | 服务端 `/api/v1/instance`（稳定 `instanceId`）+ Android 搜索输入框光标置尾与 `×` 清空 | Phase 2 `DONE` | `G3-A` | `DONE` | PR #75 | `6cc1b6e3` / `733f8e36` / `40826f88` / `e76bf2b7` | `codegen` `46599921711`（`api/sdk.lock` → `733f8e36`）/ `ci` `46636112964`（7/7 ✓：`openapi`、`sdk-chain` 1m12s、`android` 4m52s、`web` 2m30s）/ `docs` `46636112983` ✓ / `security` `46636112948` ✓ | 分支 17/17 一次全绿待 PR #75 合入；匿名 `GET /api/v1/instance`（`kv_settings` 持久化 `instanceId` + `Cache-Control: no-store`）+ Android `QimengCapsuleTextField`/`SearchScreen` `TextFieldValue` 保留 IME composition、词丸置尾与 `×` 清空保焦点；真机搜索 IME 与外挂字幕待发包验收 |
| `P3-3` | Phase 3 | Android LAN ↔ Tailscale 主/备地址无感自动切换 | `P3-2` | `G3-B` | `DONE` | PR #75 | `66adf6f5` / `3c6384f3` / `e76bf2b7` | `ci` `46636112964`（`android` 4m52s ✓）/ `docs` `46636112983` ✓ / `security` `46636112948` ✓ | 分支 17/17 一次全绿待 PR #75 合入；严格主/备白名单、禁 UDP 发现切登录态、蜂窝跳过私网、先匿名验 `/api/v1/instance` 再 `POST /api/v1/auth/verify`（`D-07`）；未装真机（未触碰 `emulator-5554`），蜂窝↔Wi-Fi Tailscale 实网切网待发包验收 |
| `P3-4` | Phase 3 | Tauri 2 桌面壳轻量增强（保存前 `/api/v1/instance` 探活 + 完整 origin 守卫 + 切服关子窗） | `P3-2` | `G3-B` | `DONE` | PR #75 | `0ee571d1` / `40826f88` / `e76bf2b7` | `ci` `46636112964`（`desktop` 2m45s ✓）/ `docs` `46636112983` ✓ / `security` `46636112948`（`cargo` / `dependency-review` ✓） | 分支 17/17 一次全绿待 PR #75 合入；Rust 侧 `.no_proxy()` 匿名探活（5s/禁重定向/≤64 KiB）、`navigation_allowed` 完整 origin 与 `on_new_window` 守卫、切服关闭旧子窗；Windows 桌面壳实跑待发包后验收 |
| `P3-5` | Phase 3 | Phase 3 云端全套 CI（含 Windows/Android/Desktop）与外挂字幕回归核查、收口汇报 | `P3-1..P3-4` | 串行收口 | `DONE` | PR #75 | `e76bf2b7` | `codegen` `46599921711` ✓ / `ci` `46636112964`（7/7 ✓）/ `docs` `46636112983`（2/2 ✓）/ `security` `46636112948`（7/7 ✓）/ `ai-api-pilot` `46636113153`（1/1 ✓） | 首轮 **17/17** 一次全绿待合入 `master`；未装机 8420 PC/Android 真机/Windows 桌面壳，未向 8420 写测试数据、未触碰 `emulator-5554`，真机搜索 IME/蜂窝↔Wi-Fi Tailscale 切网/外挂字幕/桌面壳实跑待发包后验收；汇报并请示放行 Phase 4 |
| `P4-1` | Phase 4 | Migration `0027`（`content_sha256`、`content_version`、`file_intents`、`asset_merges`）+ 后台 I/O 三级让路调度器 | Phase 3 `DONE` | `G4-A` | `DONE` | `master` (PR #77) | `6f8ab17d` / `bd2475d4` / `8758299c` / `3954fa33` | `codegen` `46644369367` / `46702457330` ✓ / `ci` `46703317922` ✓ / `docs` `46703312388` ✓ / `security` `46703312419` ✓ / `ai-api-pilot` `46703312296` ✓ | 已合入 `master@3954fa33`；含存量后台低速单并发补算 Worker 与 `ingest-local` 大小快路径（`D-08`/`D-09`） |
| `P4-2` | Phase 4 | 显式文件意图恢复 + 双 `os.Root` 补齐 + Windows 仅大小写改名保护 | `P4-1` | `G4-B` | `DONE` | `master` (PR #77) | `cdab4992` / `843e19d4` / `8758299c` / `3954fa33` | `ci` `46703317922`（`server` `-race` + `server-windows-filing` ✓）/ `docs` `46703312388` ✓ / `security` `46703312419` ✓ | 已合入 `master@3954fa33`；常态空表仅崩溃恢复，移动死锁/暂存清理/大小写两步恢复/fsync 已加固（`D-10`） |
| `P4-3` | Phase 4 | 扫描按哈希保身份（`reconcile` 升级）+ 上传/入库防重 + 原件无损替换端点 | `P4-2` | `G4-C` | `DONE` | `master` (PR #77) | `c8d6660b` / `8f9c72f7` / `8758299c` / `3954fa33` | `codegen` `46696911646` / `46702457330` ✓ / `ci` `46703317922` ✓ / `docs` `46703312388` ✓ / `security` `46703312419` ✓ | 已合入 `master@3954fa33`；搬家改名哈希保身份、三通道 `duplicatePolicy`、乐观锁 `content_version` 无损替换（旧原件入回收站） |
| `P4-4` | Phase 4 | 同指纹重复体检只读接口 + 事务合并端点（含 `view_events` ADR 例外、字幕提示与回收站）+ Web 体检页 | `P4-2`, `P4-3` | `G4-D` | `DONE` | `master` (PR #77) | `a19ec74f` / `60d544f7` / `ccaafe1d` / `8f9c72f7` / `8758299c` / `3954fa33` | `codegen` `46696911646` / `46702457330` ✓ / `ci` `46703317922`（`web` + `sdk-chain` + `android` + `server` ✓）/ `docs` `46703312388` ✓ / `security` `46703312419` ✓ | 已合入 `master@3954fa33`；ADR-0059、强制同 `library.kind` 合并、重算 `asset_daily_stats`、Web `/maintenance/duplicates` 体检页（`D-11`） |
| `P4-5` | Phase 4 | Phase 4 云端 Linux race + Windows 原生文件 CI + 独立只读审查 + 收口汇报 | `P4-1..P4-4` | 串行收口 | `DONE` | `master` (PR #77) | `8758299c` / `0c7b1753` / `3954fa33` | 代码基线 `8758299c` 与终稿 `0c7b1753` 均 17/17 云端 CI 全绿：`ci.yml` `46706514709`（7/7 ✓）/ `docs.yml` `46706514763`（2/2 ✓）/ `security.yml` `46706514732`（7/7 ✓）/ `ai-api-pilot.yml` `46706514997`（1/1 ✓）/ `codegen.yml` `46702457330` ✓ | 已合入 `master@3954fa33`；2026-12-02 已完成 PC/Android 静默装机（均保持未启动待用户自行启机验收） |
| `P5-1` | Phase 5 | Migration `0028`：出处/角色真相化（`source_origin` + `asset_characters.source_name` 复合主键/FTS/覆盖索引 EXPLAIN 断言）+ `libraries.allowed_media_types` | Phase 4 `DONE` | `G5-A` | `CI_PENDING` | `refactor/phase-5-metadata-ai` | `c11c61fb` | `codegen` `47623851405` ✓（待 PR CI） | 已合入并推送；非空 `source_name DEFAULT ''`，双覆盖索引 + EXPLAIN 断言（见 `D-12`/`D-18`） |
| `P5-2` | Phase 5 | 显式出处/角色标注 API、重扫防覆盖、词表降级为“兜底+别名归一”、Web/Android 跨出处同名角色消歧胶囊 | `P5-1` | `G5-B` | `IN_PROGRESS` | `refactor/phase-5-metadata-ai` | `86315865`（服务端） | `codegen` `47623851405` ✓（待 PR CI） | 服务端+OpenAPI 已合入并过 `go build`；Web/Android 消歧胶囊并入 Wave 2 `P5-5b`（见 `D-12`） |
| `P5-3` | Phase 5 | Go 服务端 AI/整理原语与瘦身（按 `D-02` 拆除 `maintenance` 队列；`allowed_media_types` 魔数拦截与 `suggestedLibraries`、`sequence-gaps`、`batch-organize`、整批 `ingest-local` 一步带初始元数据、`GET /api/v1/assets` 手机收件箱与 `cosOnly`/`includeCos` 核查、作者 `type`/X handle 查询、`hashbackfill` 进度、JSON `gzip` 与 `bgbudget` 心跳核查） | `P5-2` | `G5-C` | `CI_PENDING` | `refactor/phase-5-metadata-ai` | `1404488b` / `da240c22` / `782c3cf3` | `codegen` `47623851405` ✓（待 PR CI） | 已合入并过 `go build`（`0023` 保留，旧 `maintenance.*` scope 平滑忽略） |
| `P5-3c` | Phase 5 | 新作者头像离线缓存写入端点 `PUT /api/v1/authors/{authorId}/profile/avatar`（解决任务书 §21 TUN fake-IP 502 缺口）+ 清理残留 `store/db/maintenance.sql.go` 与 `store/maintenance_test.go` | `P5-3` | `G5-D` | `IN_PROGRESS` | `refactor/phase-5-metadata-ai` | — | — | `p5-avatar-cleanup`（`Neon 高`）小卡实施中；校验 PNG/JPEG/GIF/WebP ≤2MiB，复用 `storedProfile.avatarData` |
| `P5-4` | Phase 5 | MCP 两层漏斗架构瘦身、原生内建 `twitter.archive`、头像缓存写入与外部 TG 机器人桥梁（上层任务族隔离 `guide(scene)` 含 `cos_pack_ingest`/`x_cos_archive`/`av_library`/`external_tg_inbox` 收敛 §20 `bot_purge_groups` + 底层 Go 原语统一 + `QIMENG_*` 零硬编码；56→~18 工具 / ≤4.5k tokens、一步直执行、吸纳全部本地改动与 §19–§21 缺口） | `P5-3c` | `G5-E` | `TODO` | — | — | — | 拆 `P5-4a`（核心工具集+§19/§21）/ `P5-4b`（隔离导游+原生 `twitter.archive`+§20 收敛+测试）控上下文 ≤250k |
| `P5-5a` | Phase 5 | Web 6 项体验修复（#1 收藏四维筛选胶囊、#2 复制文件名紧凑单行胶囊、#3/#6 标签与作者仅显示时间去来源词、#4 收藏与历史详情上一件/下一件、#5 图片↔视频统一窗口全屏方案 A） | 无（独立于 `0028`） | `G5-A` | `CI_PENDING` | `refactor/phase-5-metadata-ai` | `e4fd34f0` | 待 CI + `verifier` | 已快进合入特性分支（28 文件，`check_docs`/`check_privacy` 0 错，见 `D-20`） |
| `P5-5b` | Phase 5 | Web/Android Phase 5 协议消费补齐（删 Web 任务中心 7 文件、状态页 SHA-256 补算进度、详情页无损替换、上传页 `duplicatePolicy`、Web/Android 跨出处消歧胶囊）+ Phase 5 收口验收 | `P5-3`, `P5-5a`, `P5-6` | `G5-D` / 收口 | `IN_PROGRESS` | `refactor/phase-5-metadata-ai` | — | — | `P5-5b-web` 由 `p5-web-5b`（`HY 极高`）实施中；Android 消歧胶囊拆小卡 `P5-5b-android` 紧接推进 |
| `P5-6` | Phase 5 | Android 原图秒开、加大缓存与内网传输优化（`1024px` 缩略图瞬时垫底、静态图硬件位图、有界原图临时 LRU 盘缓存与缩略图档位扩容、OkHttp 并发/连接池扩容、进详情暂停网格预热、Wi-Fi 2 路预载与减少 `origUrl` RTT、轻量阶段耗时日志） | Phase 4 `DONE` | `G5-C` | `CI_PENDING` | `refactor/phase-5-metadata-ai` | `daab4454` | 待 CI + `verifier` | 已快进合入特性分支（39 文件，双池隔离 `image_cache_nas` 最大 10GB + `image_cache_original_nas` OFF/512MB–4GB，见 `D-20`） |
| `P6-1` | Phase 6 | Migration `0029`：感知哈希（dHash/pHash）基于 `1024px` 缩略图纯 Go 后台补算与聚类 API（同步暴露 MCP `duplicate.list` 视觉相似候选只读审阅） | Phase 5 `DONE` | `G6-A` | `TODO` | — | — | — | 零重解码原件、静图+视频统一覆盖，永不自动删原件（见 `D-13`/`D-19`） |
| `P6-2` | Phase 6 | Web 重复体检页「相似图候选」视图 + MCP 视觉相似只读审阅联调 + Phase 6 验收收口 | `P6-1` | 串行收口 | `TODO` | — | — | — | 仅人工审阅合并/替换建议，严守 `D-13`/`D-19` |
| `P7-1` | Phase 7 | 服务端包结构务实收口 + `httpapi` 残余编排下沉 | Phase 6 `DONE` | `G7-A` | `TODO` | — | — | — | 守住 `purity_test.go` 与 `depguard`，无未授权功能/协议/Schema 变动（见 `D-14`/`D-19`） |
| `P7-2` | Phase 7 | 权威文档/能力地图终版同步、全套云端收口 + 可选「NAS Linux（amd64/arm64）与 Tauri 2 桌面壳云端出包流水线」评估/落地 | `P7-1` | 串行收口 | `TODO` | — | — | — | 全套 `ci`/`docs`/`security`/`ai-api-pilot` 验收通过后汇报终版交付 |

---

## 3. 冻结架构裁决与风险补丁（`D-01`–`D-20`）

以下裁决均已在 `8f20740a` 源码核实基础上拍板。子代理实施相关模块时**必须逐条落实，不得私自更改**。

| 编号 | 生效阶段 | 裁决主题 | 具体执行口径与源码依据 |
|---|---|---|---|
| `D-01` | Phase 1 | **`device.apply` 存量凭据防 fail-closed 炸弹** | [`aiauth/scope.go`](../server/internal/aiauth/scope.go) 对未知 scope 采取 fail-closed（直接拒绝整条凭据），而生产库可能已有含 `"device.apply"` 的 `ai_clients` 记录。移除 `deviceapply` 时，**严禁仅删除 `knownScopes` 常量了事**——必须在加载/解析旧凭据时对已退役 scope 列表做显式忽略（打 Warn、不授予对应权限、不阻断该客户端其余有效 scope 鉴权），或提供幂等清理路径。 |
| `D-02` | Phase 1 / Phase 5 | **`maintenance` 包去留裁决（Phase 1 冻结、Phase 5 正式拆除）** | Phase 1 按原策略冻结 `server/internal/maintenance`（已于 `P5-3a` 正式拆除）避免联动爆炸；**用户已拍板**：日常维护以对话 AI 调 MCP 为主力，**Phase 5（`P5-3` / `P5-4`）正式拆除重型 `maintenance` 外部执行器队列**——移除 `server/internal/maintenance/`、对应 HTTP 路由/Web 任务中心入口及 7 个 `maintenance.*` MCP 工具与冗余队列测试；历史迁移 `0023` 按 ADR-0011 保持原样不改不删。 |
| `D-03` | Phase 1 | **退役 `portablebackup` 前先立本地恢复闭环与热备原子转正** | 既然 Phase 1 退役 `qimeng-backup`，必须同批补齐唯一恢复闭环：① 在 `qimeng-server` 新增子命令 `restore-snapshot --snapshot <db> --data-dir <dir> [--remap-root <old>=<new> ...] [--dry-run]`，支持 `.sha256` + `PRAGMA integrity_check` 校验、保护性备份旧库、清理 `-wal/-shm`、替换并批量重映射 `libraries.root_path`（直接打通 PC → 未来 NAS 迁移）；② 升级 [`store/vacuum.go`](../server/internal/store/vacuum.go) 与 [`backup/manager.go`](../server/internal/backup/manager.go)：从现有直接写最终名 + `quick_check` 升级为「写 `.tmp` → `PRAGMA integrity_check` → 写 `.sha256` → 原子 `Rename` 转正」，且轮转/删除联动清理 `.sha256`。 |
| `D-04` | Phase 1 | **Android 缓存池收口保存量** | 移除 Android 内嵌后端时，同步清理 [`SplitDiskCache.kt`](../android/core/data/src/main/java/media/qimeng/app/core/data/coil/SplitDiskCache.kt) 的 `LOCAL` 池路由与 `MaintenanceLayoutMigration` 手机端备份迁移；**保留 `image_cache_nas` 物理目录作为唯一磁盘缓存目录**（避免升级后用户存量缓存全部失效），安全清理废弃的 `image_cache_local`。 |
| `D-05` | Phase 2 | **缩略图单档 `1024px` 两步协议收口与流量/并发防线** | ① **两步收口**：Phase 2a 服务端将 `sm/md/lg` 全部映射到唯一 `1024px` 缓存，且响应中下发**完全相同**的 `thumbUrl` 与 `thumbUrlMd`——现有 Android [`VideoStage.kt`](../android/feature/detail/src/main/java/media/qimeng/app/feature/detail/VideoStage.kt) 已按 `thumbUrl != thumbUrlMd` 控制二次切换，老包无需改动即可零闪烁兼容；双端稳定后再在 Phase 2b 正式移除 `size`/`thumbUrlMd`。② **体积与内存防线**：策略升 `v5`，对比验证 `webpQuality` 85 vs 90 实测体积与观感；核实 Android Coil 网格按视图格子像素下采样解码并复核磁盘缓存上限；将后台预热并发从 [`thumbnail/pool.go`](../server/internal/thumbnail/pool.go) 默认 `runtime.NumCPU()` 解耦为机械盘友好的低并发默认值（如 1–2）。 |
| `D-06` | Phase 3 | **搜索 `天使15` 分词精确边界** | 改动严格收敛在 [`searchtoken.go`](../server/internal/store/searchtoken/searchtoken.go) 的 `Match(text, token)` 纯函数（保证列表、总数与 6 路 facets 天然一致）。主支先跑原词 `strings.Contains(hay, hayToken)`（`2B`/`MP4`/`H264` 零回归）；原词未命中且 token 为 `prefix + trailingDigits`（`prefix` 不以开括号结尾）时，仅当满足：① `prefix` 含至少 1 个非 ASCII 字符（CJK/假名等，覆盖 `天使15`/`凛15`）；或 ② `prefix` 为纯 ASCII 且长度 `>= 2`、至少含 1 个字母且不在常见技术词黑名单（如 `mp4`/`h264`/`h265`/`x264`/`x265`/`av1`/`vp9`/`m4a`/`utf8`）时，走 `Match(text, prefix) && matchBareNumber(hay, trailingDigits)`。 |
| `D-07` | Phase 3 | **LAN ↔ Tailscale 自动切换防凭据窃取红线** | ① 自动切换**严格限定在用户显式配置并保存的主/备地址之间**；[`landiscovery`](../server/internal/landiscovery/discovery.go) UDP 广播永远只填登录页候选地址，**绝不参与已登录会话自动切换**。② 移动蜂窝网络下直接跳过私网主地址，直连 Tailscale 备用地址。③ 切向另一已保存地址前，先发无 Token 的 `GET /api/v1/instance` 核对持久化 `instanceId`（存 `kv_settings`）与当前会话 `boundInstanceId` 严格一致，再复用 Bearer Token 探活 `/api/v1/auth/me`。 |
| `D-08` | Phase 4 | **后台 I/O 三级让路调度器（防机械盘打满）** | 新增轻量进程内协调器（如 `internal/bgbudget`）：HTTP 媒体流/懒缩略图/查询无锁刷新 `lastForegroundAt`。三级优先级：`P0` 前台请求零阻塞；`P1` 缩略图预热在前台 5s 活跃窗内降为并发 1 + 步进退避；`P2` 存量 SHA-256 补算**严格单并发 + 流式读限速（默认 40–60 MB/s，可配 `QIMENG_HASH_BACKFILL_MBPS`）**，检测到扫描进行中、缩略图队列非空或前台 10s 内活跃即暂停让路。 |
| `D-09` | Phase 4 | **`ingest-local` 同盘快路径按 `size_bytes` 预检防重** | [`ingest_local.go`](../server/internal/mediawrite/ingest_local.go) 同盘移动核心价值是毫秒级零拷贝 `rename`。为避免 3 GB 视频阻塞 HTTP 数十秒：同盘移动前先按 `size_bytes` 查询库内是否存在同大小资产——**无撞大小直接毫秒级 `rename` 入库，SHA-256 交后台 Worker 补算**；仅存在同大小资产时同步计算源 SHA-256 做精确防重拦截。 |
| `D-10` | Phase 4 | **文件意图、上传回执与回收站三者零双状态源** | `file_intents` 只记录**进行中（in-flight）**的物理文件操作（`upload_publish`/`move`/`replace`/`ingest_local`），成功提交时**同事务 `DELETE`**（常态为空表，仅崩溃启动时恢复）；[`upload_receipts`](../server/internal/mediawrite/upload_receipts.go) 继续只做**已完成态**的 7 天重试回执；回收站恢复沿用现有 [`TrashMeta.RestorePath`](../server/internal/filing/restore_intent.go)。跨根操作（读根→库根、库根→回收站）使用双 `os.Root` 句柄；Windows 仅大小写改名走同卷可恢复两步改名。 |
| `D-11` | Phase 4 | **重复文件合并红线（COS 隔离 + `view_events` 例外 ADR + 字幕联动）** | ① **跨库类型隔离**：合并端点强制要求被合并资产同属相同 `library.kind`（`normal` 只合 `normal`，`cos` 只合 `cos`），杜绝 COS 作者污染常规库分区（见 [`facets.sql`](../server/internal/store/queries/facets.sql)）；跨 kind 重复仅在体检页只读展示提示。② **事件与统计守恒**：新增 ADR 明确授权「显式人工触发的同指纹合并」为 `view_events` 受控改写归属的唯一例外；新增 `asset_merges` 表记录不可篡改审计痕与幂等键；合并事务内迁移 `view_events.asset_id` 后**按事件重算 `keep_id` 的 `asset_daily_stats`**（禁止直接相加聚合行破坏同会话当日去重）；同步并集 `asset_tags`/`asset_authors`（刷新作者 TXT 作品行）/`likes`（按日）/`favorites`（OR）/`timeline_tags`/`daily_shown`（求和）/`last_position_seconds`（取大值）。③ **外挂字幕联动**：体检接口返回每条资产的 `subtitleCount`/语言列表；合并、原件替换或改名涉及 [`5  字幕`](../server/internal/subtitle/subtitle.go) 时，明确校验并随动迁移不冲突的同语言字幕，避免静默失联。 |
| `D-12` | Phase 5 | **出处/角色真相化 Schema 与消歧展示** | `assets` 增 `source_origin TEXT NOT NULL DEFAULT 'inferred'`（`explicit` 免疫扫描/改名覆盖）；在事务迁移中将 `asset_characters` 演进为携带非空 `source_name TEXT NOT NULL DEFAULT ''`（存量回填 `COALESCE(assets.source, '')`，**禁 `NULL`**），主键 `(asset_id, source_name, character_name)`，同步重建 FTS 触发器并补复合覆盖索引 `(source_name, character_name, asset_id)` 与 `(character_name, source_name, asset_id)`（附 EXPLAIN 计划断言）。前端胶囊**仅当同一角色名在当前结果中跨 ≥2 个出处时显示 `角色 (出处)` 消歧**。 |
| `D-13` | Phase 6 | **视觉相似去重直接复算 `1024px` 缩略图** | Phase 6 计算 dHash/pHash **直接读取 Phase 2 生成的 `1024px` WebP 缩略图**并用纯 Go 解码计算，静图与视频一次全覆盖、不重读原件、不额外启动 ffmpeg 子进程；Web 体检页「相似图候选」仅提供人工审阅合并/替换，严禁自动删原件。 |
| `D-14` | Phase 7 | **服务端包整理守住纯函数门禁、按收益务实收口** | 合并包时保持 `recommend`/`stats`/`authoring`/`sourcematcher` 纯算法零 IO 边界，同步维护 [`purity_test.go`](../server/internal/architecture/purity_test.go) 与 `depguard`；优先合并确实细碎的领域组（如 `author*`、`thumbnail*`），不为凑包数制造无意义的大范围搬移噪音。 |
| `D-15` | 全阶段 | **代码规范、简洁性与架构清晰度强制门禁** | 所有执行 Worker 必须严守 [`AI_README_FIRST.md`](../AI_README_FIRST.md) 代码规范与卫生约束：① 单职责与规模警戒线（Go 函数 ≤100 行 / 文件 ≤600 行、React 渲染 ≤300 行 / 文件 ≤500 行、无无谓过度抽象）；② 零死代码、零注释掉的废弃块、零裸魔法数（常量/config 具名并注单位）；③ 错误处理清晰显式、早返回减少深嵌套、中文注释解释“为什么/契约”而非复述代码；④ 禁止在 `httpapi` 堆业务编排或在 UI 复制服务端规则。`verifier` 必须把代码洁净度、可读性与架构边界作为阻断级审查项，不达标直接打回重构。 |
| `D-16` | Phase 1 / Phase 5 | **MCP 与 AI API 专项优化路线** | 分两步推进：① **Phase 1 (`P1-4`) 先止血做减法**：砍除已退役的跨端/ADB/内嵌设备工具与分支，显著压低工具数与误调用面；② **Phase 5 (`P5-3` + `P5-4`) 全面按 `D-18` 协同规范落地**：Go 服务端按 `D-02` 拆除 `maintenance` 重型队列，补齐库媒体类型魔数硬拦截、`sequence-gaps`、`batch-organize`、整批 `ingest-local` 一步带初始元数据、手机收件箱过滤与显式出处/角色标注；MCP 侧压至 ~18 个高内聚工具（`tools/list` ≤4–4.5k tokens）、合并为唯一按需导游 `guide(scene)` + `read_ref` 与 `research.work` + `research.tool`、普通写改为一步直执行 + 可选 `dryRun: true`、清理 `unavailable` 噪声与冗余 `rules.json` 膨胀、吸纳主工作区本地改动、原生内建 `twitter.archive` 彻底告别外部 Skill 并松耦合对接外部 TG 机器人待整理区（两处口径 100% 一致）。 |
| `D-17` | Phase 1 | **研究 provider 网关显式代理出口（FlClash TUN fake-IP 兼容 + fail-closed）** | 针对 [`server/internal/research/client.go`](../server/internal/research/client.go) 在 FlClash TUN（`198.18.0.0/15` fake-IP）下被公网 IP 校验阻断（`ADDRESS_BLOCKED`）的问题：① 在 `research` 配置新增显式代理地址（如 `QIMENG_RESEARCH_PROVIDER_PROXY` / `research.provider_proxy`，默认空）；② **不配置时 100% 保持现状**（禁用环境代理 + 公网 IP 拨号前校验），不改 Clash/DNS/hosts/系统代理环境变量，**绝对不动 `sidecar.go`（Lens sidecar 链路）**；③ 配置显式代理后（支持 `http`/`https` CONNECT，按 `go.mod` 依赖条件评估兼容 `socks5`/`socks5h`），请求经代理远端解析目标域名，**严禁放松 HTTPS-only、域名白名单、禁重定向、超时与响应体大小上限，不改现有 API 响应结构**；④ **代理 fail-closed**：构造期强校验代理 URL 合法性（禁止空 host/非法 scheme/path/query/fragment），运行期代理拨号器仅允许连接配置的代理地址，代理不可用/握手失败/超时必须返回失败错误，**绝不静默降级直连**；⑤ 拓展优化：日志与错误对代理 URL 中潜在 `userinfo` 凭据强制脱敏、启动日志明确出口模式与脱敏代理地址，并在 [`ADR-0053`](adr/0053-研究流水线API集成.md)、`docs/SECURITY.md`、`docs/api/research.md`、`server/README.md` 同步记录决策与边界。 |
| `D-18` | Phase 5 | **MCP「轻导游 + 一步直通」与 Go「硬兜底 + 批量/缺号原语」协同规范** | **1. 定位与瘦身目标**：日常整理以 MCP 为主力、手机主要用于浏览与偶尔随手上传。MCP 暴露工具从 56 个（~17.4k tokens）压至 **~18 个高内聚工具（`tools/list` ≤4–4.5k tokens，省 75%+）**；9 个重叠元发现工具合并为 **2 个**：唯一按需工作流导游 `guide(scene)`（支持 `overview`/`ingest`/`author`/`organize`/`subtitles`/`duplicates`/`phone_inbox`/`batch_intake`/`external_inbox`/`twitter_archive` 场景，每次只返 ≤1–2 KB 中文精简作战清单）与 `read_ref(ref, offset, limit)`；9 个重叠研究工具合并为 `research.work` + `research.tool`；清理 `tools/list` 描述尾部的 `（当前状态：unavailable）` 噪声与冗余 120 KB `rules.json` 膨胀。<br>**2. 去除多余 AI 约束**：取消普通写操作（入库、改名/移动、改标签、补作者档案与关联、显式标注出处/角色）的强制 `prepare → planFingerprint → apply` 两段式审批，改为**单工具一步直执行 + 可选 `dryRun: true`**；仅高危删除/合并（移入回收站、合并作者、合并重复资产）保留 `confirm: true`。<br>**3. Go 后端硬兜底与会指路的报错**：① Migration `0028` 同批为 `libraries` 增可选列 `allowed_media_types`（JSON 数组或逗号白名单，空=不限制），全端生效（MCP / Web / 手机上传）；嗅探真实文件头越界时硬拒绝返回 `LIBRARY_MEDIA_TYPE_DISALLOWED`，附 `detectedMediaType`、`allowedMediaTypes` 与 **`suggestedLibraries`**（自动推荐可收该类型的库）让 AI 秒切正确库；② 新增服务端权威命名与缺号自省端点 **`GET /api/v1/assets/sequence-gaps`**（按库 + `{出处}` / `{角色}` 或目录返回 `existing`、`gaps`、`next` 与条目/字幕摘要，专治如 `1,2,4,5` 缺 `3` 的排查与补位）；③ 新增一步到位批量整理原语 **`POST /api/v1/assets/batch-organize`**（单次批量改名/移动/结构化按缺口顺延命名，几十毫秒内经 `os.Root` + Windows 大小写保护原子完成，同批同步 DB、作者 TXT 作品行与外挂字幕，失败回滚），兼顾“像直接改文件夹一样快”与 100% 规范；同时保留“特殊场景硬盘直改后 `library.scan` 走 Phase 4 SHA-256 保身份”兼容兜底；④ 增强 `ingest-local` 与上传端点支持**整批高吞吐入库（单批 50–100 项）** + **一步携带初始元数据（`authors`/`tags`/`source`/`characters`/`duplicatePolicy`）**，将 6 轮往返压为 1 轮，大批量同盘移动走 Phase 4 `D-09` 毫秒级 `rename` + 无撞大小零读盘快路径，单批返回逐项结构化汇总（成功/跳过重复/错库建议/冲突），不因单条错库炸整批。<br>**4. 手机上传收件箱闭环**：为 `GET /api/v1/assets` 补轻量筛选参数（如 `missingAuthor=true`、`sourceOrigin=inferred`、`recentDays`），配合 `guide("phone_inbox")` 让用户回电脑后一句话把近期手机随手传的资产一键识图→查缺号→规范命名与归档。<br>**5. 原生内建推特全量抓取 & 松耦合外部 TG 机器人待整理区**：① **安全隔离红线**：严禁把外部机器人源码/Token、Cookie、私人历史脚本或本机绝对路径写入本仓；Cookie（如 `QIMENG_TWITTER_COOKIES_FILE`）与外部机器人可选路径仅通过本机环境变量或忽略的 `*.local` 读取，严禁入库、打印或写日志，未配置时优雅提示不报错；② **推特全量抓取原生内建进本仓 MCP（彻底告别外部 Skill 目录）**：将通用抓取引擎能力（时间轴全量/增量抓取、推文 ID+图序账本、置顶乱序断点、待审暂存过目、拒收记录防复活、`[撤回珍藏]` 保护、SHA-256 复用，固定仅入电脑库不再跑老式 ADB 同步手机）原生整合进 `tools/ai_maintenance/`（MCP 原生工具 **`twitter.archive`** + **`guide("twitter_archive")`**）；Cookie 仅从本机环境变量读取，博主档案与库路径直接复用 Go 服务端，不再维护独立的私人路径注册表，实施时仅迁移通用抓取与账本逻辑（严禁带入外部私人 Cookie、历史一次性脚本或私人配置）；配置后用户只需对接入 MCP 的 AI 直接发 X/Twitter 账号 ID 或链接（彻底无需再附带外部 Skill 文件夹），AI 自动暂存抓取 → 用户过目后自动 `author.upsert` 建档 + Go 整批 `ingest-local` 高速入库；③ **外部 TG 机器人待整理区（保持独立长驻进程松耦合对接）**：外部 TG 机器人因属独立长驻 Bot 进程与独立 Token，仍保持独立进程松耦合对接（环境变量挂接待整理区与手动中转目录）；同时支持机器人直接下载完整作品组（媒体+字幕+原文/标签/明示作者角色/来源/备注）与**混合流**（机器人受下载大小限制仅存作品组元数据卡片，用户通过手机/电脑 TG 下载大文件放入本地中转文件夹，AI 结合中转文件与元数据关联写入，未来解除下载限制后无缝切回全自动）；**防重复硬要求**：必须等 Go 服务端实际入库成功并返回真实 `assetId` 后，才清理/删除外部机器人中已消费的对应待整理记录（严禁入库前预删；实施前须先核对外部机器人数据锁/安全清理方式，绝不破坏其运行态账本，并叠加 Phase 4 SHA-256 防重双保险）。<br>**6. 两层漏斗隔离、抽象路径零硬编码与正式吸纳本地全部改动（2026-12-06 用户确认）**：采用「**上层任务族严格隔离、底层 Go 权威原语统一**」设计——做某一类任务时 `guide(scene)` 只加载该任务族独立规则包，避免上下文污染（`regular_ingest` / `cos_pack_ingest` / `x_cos_archive` / `av_library` / `external_tg_inbox` / `phone_inbox` / `subtitles` / `organize` / `duplicates` / `author`），终点全部收敛到共享 Go 命名/缺号/防重/库类型硬拦截/字幕拓扑底座。**抽象指引（零硬编码绝对路径/UUID）**：① 已入库媒体库与作者运行时直接向 Go 服务端动态查询（清理旧 `rules.json` 中硬写的真实库 UUID）；② 字幕/作者总表/备份按 `D-19` 相对 `<库根父目录>` 拓扑推导；③ 仓外路径、Cookie、私人注册表、外部机器人与未建库目录（如 AV）一律通过 `QIMENG_*` 环境变量或逻辑 `storageId` 别名解析（如 `QIMENG_TWITTER_COOKIES_FILE`、`QIMENG_TWITTER_REGISTRY_FILE`、`QIMENG_TWITTER_STAGE_DIR`、`QIMENG_TG_INBOX_DIR`、`QIMENG_TG_STAGING_DIR`），缺配或路径不存在时返回清晰中文提示且绝不回显敏感原文。补齐 `docs/AI_PLATFORM_TASKBOOK.md` §19 暴露的 4 项工具层分叉缺口：① `asset.query` 透传 `cosOnly`/`includeCos`；② `author.query` 支持 `type` 与 X handle 检索、COS 读取 `profile.xProfile`（不再误调 400 的 `author.sources.read`）；③ `ingest-local` 支持直接传入文件夹展开 `folder→paths`（`cos_pack_ingest` 快路径），COS 库 `authorAttach=false` 拒绝误走 `media.ingest` 上传+绑作者；④ 自然语言场景别名路由。全面吸纳主工作区本地改动：`library.audit`、`asset.subtitles.query`、`libraryPolicies`、`subtitles`、**`avLibrary`（未建库独立番号命名/刮削/字幕规范，建库前不触碰 `library.scan`）**、`x.cos.archive`、`recipes/pack.ingest.json` 及 `tools/twitter_skill/` 近期脚本修复；私人目标账号清单、具体 handle 与 Cookie 一律脱敏外置，严禁入库。 |
| `D-19` | Phase 5–7 | **导出备份与外挂字幕目录拓扑不变量** | 文件导出备份（含阅读/数据导出、作者镜像）与外挂字幕**严格沿用既有「`<库根父目录>` 同级编号目录结构」**（如既有的 `1  阅读记录`、`4 作者`、`5  字幕/<库名>/...` 与现有相对拓扑约定），**严禁另建分散或隐藏的新存储根路径**，确保用户随时在原目录树下直观找到所有数据、备份与字幕。 |
| `D-20` | Phase 5 | **Web 体验统一、溯源简化与 Android 原图性能/缓存优化（2026-12-06 用户拍板）** | **1. Web 收藏与历史（#1/#4）**：Web「我的 → 收藏作品」复用相册四维筛选胶囊（分区/作者/角色/类型，参数写 URL query，服务端 `facets.sql` 已支持 `favorite_subset`）；收藏与浏览历史进详情均注入 `{ ids, index, backdrop }` 批次快照，支持「上一件 / 下一件」与返回原 tab/筛选。<br>**2. Web 复制文件名胶囊（#2）**：`AssetFileName` 改为单行 `inline-flex` 紧凑胶囊（图标与文字不换行，收紧 padding/字号）。<br>**3. 详情溯源展示（#3/#6）**：保留后端 DB/API `origin` 审计字段不动；Web 标签与作者下方**均去掉来源词**（`备份导入`/`客户端`/`TXT 导入`/`本机同步`/`扫描器`），**仅保留有效时间**（无有效时间则不渲染）。<br>**4. Web/桌面端统一窗口全屏（#5 方案 A）**：`AssetDetailPage` 的 `viewerOpen` 升级为图/视频统一的窗口内全屏浏览态——图片走 `ImageViewer`，切到视频自动同步进入网页全屏，提供一致的左右换件（按钮 + 键盘 `←/→`）与 `Esc`/`×` 一次退出回到默认尺寸，不再来回跳回默认尺寸。<br>**5. Android 原图秒开、加大缓存与内网传输优化（#8，100% 保持原图不降画质）**：① 详情原图到达前先用内存/磁盘已命中的 `1024px` 缩略图瞬时垫底（零额外流量），原图解完无缝替换；② 静态缩略图/常规静态图恢复 `allowHardware(true)`，仅对动图与超大图（>4096）保留软件解码；③ **加大缓存**：新增有界原图临时 LRU 盘缓存（默认 512 MB、设置页可选更大档位如 1 GB/2 GB，独立目录与缩略图缓存隔离并支持清理），同时评估放宽缩略图磁盘缓存档位上限（如补 `10GB` 档）；④ **内网传输与预载**：提升 OkHttp `Dispatcher.maxRequestsPerHost`（如 16）与 `ConnectionPool` 保活槽位；进入详情时暂停后台 `ThumbnailPrefetcher` 给原图让路；Wi-Fi 下相邻预载放宽至受控 2 路并发，并优化 `origUrl` 预取以减少串行 RTT；Go 服务端核查列表/facets JSON `gzip` 压缩（媒体原件禁二次压缩）与原图/Range 请求刷新 `bgbudget` 前台心跳；⑤ 附轻量阶段耗时诊断日志（API/网络/解码/上屏 ms）。 |

---

## 4. 分阶段模块化子代理任务卡（Work Packages）

> 每个 Phase 对应 **1 个特性分支 + 1 个主 PR**（如 `refactor/phase-1-slimdown`），由主代理在 Phase 完成后向用户汇报云端验收结果，经用户批准合并后再开启下一 Phase。

### Phase 1：大瘦身 + 本地灾备恢复闭环（分支 `refactor/phase-1-slimdown`）

- **阶段目标**：彻底切除 Android 内嵌后端、跨端同步与旧双端备份，同时在退役前补齐本地热备原子落盘与 `restore-snapshot` 恢复 CLI，保证纯客户端与单中心 C/S 无退化。
- **不改旧迁移**：`0001`–`0026` 保持零改动；`device_apply_tasks` / `device_apply_segments` 等历史表本期仅删代码与 API。

#### `P1-1`：本地恢复 CLI + 热备原子落盘与 `.sha256`
- **依赖**：无
- **改动范围**：`server/cmd/qimeng/`、`server/internal/store/vacuum.go`、`server/internal/backup/`、`docs/RESTORE.md`、`docs/api/backup.md`、`server/README.md`
- **禁止触碰**：`server/migrations/`、`api/openapi.yaml`、`qimeng-data/`
- **核心任务**：按 `D-03` 实现 `qimeng-server restore-snapshot` 子命令（含 `--dry-run`、`--remap-root`、校验与旧库保护备份）；将 `VacuumInto` + `backup.Manager` 升级为写 `.tmp` → `PRAGMA integrity_check` → 写 `.sha256` → 原子转正，轮转/删除同步清 `.sha256`；补齐损坏快照拦截与恢复重映射单测。
- **云端验收**：`ci.yml`（`server`、`server-windows-filing`）、`docs.yml`、`security.yml`。

#### `P1-2`：OpenAPI 协议裁减 + Go 服务端瘦身
- **依赖**：`P1-1`
- **改动范围**：`api/openapi.yaml`、`server/internal/deviceapply/`（删）、`server/internal/portablebackup/`（删）、`server/internal/localsync/`（删）、`server/internal/syncchannel/`（删）、`server/internal/httpapi/`（删对应路由/handler 与兼容测试）、`server/internal/aiauth/`（按 `D-01` 处理退役 `device.apply` scope）、`server/internal/store/queries/`（删仅服务上述四包的查询）、`server/cmd/qimeng/`（摘除装配）、`server/internal/config/`、`docs/api/`、`docs/domain/migration.md`、`docs/SECURITY.md`、`docs/ARCHITECTURE.md`
- **禁止触碰**：`server/migrations/0001..0026`、`server/internal/maintenance/`（见 `D-02`）、`server/internal/backup/`、`server/internal/authorattach/`、`server/internal/subtitle/`、`ingest-local` 链路
- **核心任务**：删除退役端点与 4 个服务端包；保留后端本地 SQLite 热备、《作者总表.txt》镜像/导入导出、全部历史表数据；触发云端 `codegen.yml` 回收最新 `api/sdk.lock` 与 `server/internal/store/db/`。
- **云端验收**：`codegen.yml`、`ci.yml`（`openapi`、`server`、`server-windows-filing`、`sdk-chain`）。

#### `P1-3`：Android 纯客户端瘦身 + 轻量 APK 工作流（可与 `P1-4` 并行，用 `share` 工作区）
- **依赖**：`P1-2`（协议与 SDK 锁稳定）
- **改动范围**：`android/`（移除 `embedded/`、`device/DeviceApply*`、`feature/manage/DeviceApply*`、本机模式 18430 回环与手机端 SAF 跨端导出，按 `D-04` 收口 `SplitDiskCache` 仅留 `image_cache_nas`）、`deploy/embedded/`（删）、`.github/workflows/build-apk.yml`（去掉 `libqimeng.so` 与 arm64 ffmpeg/ffprobe 打包）、`Makefile`（删 `app-embedded-*`）、`android/README.md`、`docs/GUIDE_UI.md`
- **禁止触碰**：局域网发现、历史地址记忆、上传队列（直传/分片/分享/SAF/归档）、离线浏览事件补传、Media3 外挂字幕播放（含首帧字号修复）、标签弹层、作者档案与统计页
- **云端验收**：`ci.yml`（`android`）、`build-apk.yml`（手动验证产出纯客户端 APK 体积显著缩小）。

#### `P1-4`：Web 退役入口清理 + AI 工具层瘦身（可与 `P1-3` 并行，用 `share` 工作区）
- **依赖**：`P1-2`
- **改动范围**：`web/src/`（移除跨端 `qimeng-backup` 导入导出与 `local-sync` 管理入口，保留本地热备与作者总表入口）、`tools/ai_maintenance/` 与对应 `tools/test_ai_*.py`（移除 `device.apply.*`、`device.info/push/pull`、`backup.sync`/`device.sync`、`android-embedded` 目标分支；更新版本与工具清单）、`web/README.md`、`tools/ai_maintenance/README.md`、`tools/README.md`、`docs/AI_PLATFORM_TASKBOOK.md`
- **禁止触碰**：`tools/ai_maintenance` 中的只读查询、研究、命名规划、`ingest-local`、作者维护工具与 `maintenance` 相关保留测试（见 `D-02`）
- **云端验收**：`ci.yml`（`web`）、`docs.yml`（全量 `tools/test_*.py`）、`ai-api-pilot.yml`。

#### `P1-5`：研究 provider 网关显式代理出口支持 + 拓展优化 + ADR-0053 记录
- **依赖**：`P1-2`（合入后基于同一 `server/internal/config` 实施，避免配置冲突）
- **改动范围**：`server/internal/research/client.go`、`server/internal/research/client_test.go`、`server/internal/research/service*.go`、`server/internal/config/`、`server/cmd/qimeng/main.go`（仅透传配置）、`docs/adr/0053-研究流水线API集成.md`、`docs/SECURITY.md`、`docs/api/research.md`、`server/README.md`
- **禁止触碰**：`server/internal/research/sidecar.go`（Lens sidecar 独立链路，完全不动）、`api/openapi.yaml`（不改现有 API 响应结构）、系统代理环境变量读取
- **核心任务**：严格落实 `D-17` 与 `D-15`——新增显式 `research.provider_proxy` / `QIMENG_RESEARCH_PROVIDER_PROXY` 配置（默认空行为 100% 不变）；配置代理时经显式代理出口完成 HTTPS 请求（规避 TUN fake-IP `198.18.0.0/15` 本地直连拦截），同时继续强制执行 HTTPS-only、域名白名单、禁重定向、超时、响应体大小上限、URL 凭据脱敏与代理不可达 fail-closed（绝不静默直连）；补全正反单测矩阵（代理可用、代理关闭/不可达 fail-closed 不直连、非法代理 URL 拒绝、白名单/重定向/大小上限仍拦截、未配置时原公网校验不变、凭据脱敏）。
- **云端验收**：`ci.yml`（`server`、`server-windows-filing`）、`docs.yml`、`security.yml`、`ai-api-pilot.yml`。

#### `P1-6`：Phase 1 集成收口与验收
- **主代理动作**：合并各隔离工作区（`P1-1`–`P1-5`）→ 触发最终 `codegen.yml` 核对 `api/sdk.lock` → 本地跑 `check_docs.py` & `check_privacy.py` → 推 PR 盯 `ci.yml` + `docs.yml` + `security.yml` + `ai-api-pilot.yml` 全绿 → 派发独立只读审查过审 → 同步 `docs/CHANGELOG.md`、`docs/HANDOVER.md`、`docs/CAPABILITY_MAP.md` 与本文件 §2 → **向用户汇报并请示合并**。

---

### Phase 2：缩略图单档 `1024px` + 容错 + 孤儿清理（分支 `refactor/phase-2-thumb-single`）

#### `P2-1`：单档 `1024px` 生成/预热 + 异常视频容器容错 + 兼容映射
- **改动范围**：`server/internal/thumbnail/`、`server/internal/thumbnailwarmup/`、`server/internal/httpapi/`（缩略图路由与详情 URL 映射）、`server/internal/config/`、`docs/domain/thumbnails.md`、`docs/api/browse.md`
- **核心任务**：按 `D-05` 落地策略版本 `v4 → v5`、唯一 `1024px` WebP（缺 `libwebp` 降级 JPEG）、过渡期 `sm/md/lg` 全映射 `1024px` 且 `thumbUrl == thumbUrlMd`；独立后台预热低并发配置；探测视频/抽帧按文件头（魔数）与流探测而非硬绑扩展名，修复 `.mkv` 伪装 MP4 失败缺陷并补合成回归测试。

#### `P2-2`：全量孤儿缓存对账清理
- **改动范围**：`server/internal/thumbnail/`、`server/internal/thumbnailwarmup/`、`server/internal/httpapi/`（如需只读估算/触发端点则先改 `api/openapi.yaml`）、`docs/domain/thumbnails.md`、`docs/OBSERVABILITY.md`
- **核心任务**：限定在 `dataDir/thumbs/` 内扫描，对照启用库有效资产键集合与在途生成租约集合，只删确认失效/孤儿文件；永不按数量上限驱逐有效缓存，绝不触碰媒体原件；支持只读估算与安全清理；补并发生成与删除竞态单测。

#### `P2-3`：Web / Android 消费核查与 Phase 2 收口
- **改动范围**：`web/src/`（核对网格与 `AssetEditPage`/视频海报无多余档位切换）、`android/`（核实 Coil 网格下采样尺寸参数与 `image_cache_nas` 容量上限），同步文档并跑全套云端 CI 与独立只读审查；待双端新包稳定后记录协议正式删 `size`/`thumbUrlMd` 的收口节点（可在 Phase 2 尾 commit 或 Phase 3 前完成）。

---

### Phase 3：快赢体验批（搜索 / 切网 / 桌面预检 / 删库取消扫描）（分支 `refactor/phase-3-ux-polish`）

#### `P3-1`：服务端搜索分词增强 + 删库取消在途扫描
- **改动范围**：`server/internal/store/searchtoken/`、`server/internal/httpapi/libraries.go`、`server/internal/scanner/`、`docs/domain/filtering.md`、`docs/api/browse.md`
- **核心任务**：按 `D-06` 在 `searchtoken.Match` 实现 `天使15` → `天使 15` 兼容并补全边界矩阵单测（`天使15`/`天使 15`/`朱诺19`/`DVA34`/`2B`/`9S`/`MP4`/`H264`/`150`/`(15)`）；删库/禁用库时主动 `cancel()` 该库在途扫描 context。

#### `P3-2`：`/api/v1/instance` 端点 + Android 搜索输入框光标置尾与清空按钮
- **改动范围**：`api/openapi.yaml`（新增匿名只读 `GET /api/v1/instance` 返回持久化 `instanceId` 与版本）、`server/internal/httpapi/`、`server/internal/store/`（初始化并持久化 `instanceId` 至 `kv_settings`）、`android/feature/search/` 与 `android/core/ui/`（`SearchTopBar` / `QimengCapsuleTextField` 支持 `TextFieldValue`，手打保输入法组词，点选词丸光标置尾 + 右侧 `×` 清空并保焦点）、`docs/api/auth-system.md`、`docs/GUIDE_UI.md`

#### `P3-3`：Android LAN ↔ Tailscale 主/备地址无感自动切换（可与 `P3-4` 并行）
- **依赖**：`P3-2`
- **改动范围**：`android/core/network/`、`android/core/data/`、`android/feature/auth/`、`android/feature/settings/`、`android/README.md`、`docs/SECURITY.md`
- **核心任务**：严格落实 `D-07`（仅用户显式保存的主/备地址对、蜂窝跳过私网、先匿名验 `instanceId` 再复用 Token/Coil 缓存/上传队列、禁 UDP 发现自动切换已登录态），补切网状态机单测。

#### `P3-4`：Tauri 2 桌面壳轻量增强（可与 `P3-3` 并行）
- **依赖**：`P3-2`
- **改动范围**：`desktop/src-tauri/src/`、`desktop/README.md`、`docs/SECURITY.md`
- **核心任务**：保存服务器地址前匿名探活 `/api/v1/instance`（失败不覆盖旧可用配置并给出清晰中文错误）；收紧主窗与原件子窗的完整 origin 授权与导航守卫；切换服务器自动关闭旧子窗；补 Rust 纯函数单测。

#### `P3-5`：Phase 3 验收与外挂字幕回归核查
- 云端 `codegen.yml` + `ci.yml`（全 7 作业）+ `docs.yml` + `security.yml` 全绿 + 独立只读审查 → 汇报用户放行 Phase 4。

---

### Phase 4：SHA-256 指纹 + 文件安全加固 + 重复体检合并 + 无损替换（分支 `refactor/phase-4-hash-safety`）

#### `P4-1`：Migration `0027` + 后台 I/O 调度器 + 三路 SHA-256 计算
- **改动范围**：`server/migrations/0027_asset_content_hash.{up,down}.sql`、`server/internal/store/queries/`、`server/internal/bgbudget/`（新建，按 `D-08`）、`server/internal/mediawrite/`、`server/internal/scanner/`、`docs/ARCHITECTURE.md`、`docs/domain/files.md`
- **核心任务**：新增 `assets.content_sha256`（含普通索引 `idx_assets_content_sha256`）与 `assets.content_version NOT NULL DEFAULT 1`，以及 `file_intents` 与 `asset_merges` 表；实现直传/分片流式算哈希、`ingest-local` 按 `size_bytes` 撞表快路径（见 `D-09`）、日常扫描 `size+mtime` 快路径不变、后台单并发限速低优补算 Worker（写回前条件更新 `(asset_id, size_bytes, mtime, updated_at)` 防写旧值）。

#### `P4-2`：显式文件意图恢复 + 双 `os.Root` 补齐 + Windows 大小写改名保护
- **依赖**：`P4-1`
- **改动范围**：`server/internal/filing/`、`server/internal/mediawrite/`、`server/cmd/qimeng/`（启动恢复挂载）、`docs/SECURITY.md`、`docs/domain/files.md`
- **核心任务**：严格落实 `D-10`，补齐服务重启意图恢复单测与 `server-windows-filing` 大小写改名（`abc.png` → `ABC.png`）原生回归测试。

#### `P4-3`：扫描搬家按哈希保身份 + 上传/入库精确防重 + 原件无损替换
- **依赖**：`P4-2`
- **改动范围**：`api/openapi.yaml`、`server/internal/scanner/reconcile.go`、`server/internal/mediawrite/`、`server/internal/httpapi/`、`docs/api/files.md`、`docs/domain/files.md`
- **核心任务**：`reconcile.go` 优先按 `size_bytes + content_sha256` 续接 `asset_id`（存量未算完回落 `size+mtime`）；上传/入库返回结构化重复结果（含已有资产摘要，支持跳过或显式保留）；新增管理员/AI 原件无损替换端点（强校验 `asset_id` + 预期 `content_version`，旧原件入回收站，递增 `content_version`，扩展名变化时联动检查 TXT 作品行与外挂字幕）。

#### `P4-4`：同指纹重复体检与事务合并（后端 + Web 体检页）
- **依赖**：`P4-2`, `P4-3`
- **改动范围**：`api/openapi.yaml`、`docs/adr/0058-*.md`（及 `docs/adr/INDEX.md`，按 `D-11` 记录 `view_events` 受控归并例外）、`server/internal/mediawrite/`（或独立 `dedup` 编排包）、`server/internal/httpapi/`、`web/src/`（新增「重复文件体检页」）、`docs/api/files.md`、`docs/GUIDE_UI.md`
- **核心任务**：严格落实 `D-11`（按 `content_sha256` 只读分组接口附带库类型/路径/关联与外挂字幕摘要；事务合并强制同 `library.kind`，幂等回执写 `asset_merges`，重算 `asset_daily_stats`，并集所有关联与刷新作者 TXT，副本物理文件移入回收站，永不静默销毁）。

#### `P4-5`：Phase 4 验收与收口
- 云端 `codegen.yml` + `ci.yml`（重点核对 Linux `-race` 与 `server-windows-filing`）+ `docs.yml` + `security.yml` + `ai-api-pilot.yml` 全绿 + 独立只读审查 → 汇报用户放行 Phase 5。

---

### Phase 5：出处/角色真相化 + 词表降级 + AI 工具层与 Go 整理原语重构（分支 `refactor/phase-5-metadata-ai`）

> **Phase 5 执行波次与并发调度（严格 ≤2 活跃并发、对齐 Google Gemini 4 Orchestrator 分工）**：
> - **Wave 1（双线并行启动）**：`p5-core`（`Neon 高`，`share`）承接 `P5-1`（Migration `0028`）→ `P5-2` 服务端 + OpenAPI ‖ `p5-web-ux`（`HY 极高`，`share`）并行承接 **`P5-5a`（Web 6 项体验修复 #1–#6，零协议依赖）**。
> - **Wave 1.5（无缝接力，仍 ≤2 并发）**：`p5-core`（`Neon 高`，热复用）续接 `P5-3`（拆 `maintenance` 队列 + Go 硬兜底/批量/缺号/COS 与收件箱透传/JSON gzip 核查）‖ `p5-android-perf`（`HY 极高`，`share`；遇阻塞原地升档 `Neon 高`）承接 **`P5-6`（Android 原图秒开、加大缓存与内网提速）**；`p5-core` 完成后统一跑 **1 次云端 `codegen.yml`** 回收 `api/sdk.lock` 与 `store/db/`。
> - **Wave 2（双线并行）**：`p5-mcp`（`Neon 高`，`share`）承接 `P5-4`（两层漏斗 MCP 56→~18 工具 + 原生 `twitter.archive` + `av_library`/`cos_pack_ingest` + 外部 TG 机器人 + §19 缺口 + 吸纳本地改动）‖ 复用 `p5-web-ux` / `p5-android-perf`（`HY 极高`）补齐 **`P5-5b`**（SHA-256 进度/无损替换/上传 `duplicatePolicy` + 双端跨出处消歧胶囊）。
> - **Wave 3（合批验收收口）**：`p5-verifier`（`Neon 高`，`inherit`）错峰独立只读审查 → 合批推 PR 跑 17/17 云端 CI → 台账文档收尾 → 汇报用户审批放行 Phase 6。

#### `P5-1`：Migration `0028`（出处/角色显式真相 + 库级媒体类型白名单）
- **改动范围**：`server/migrations/0028_source_character_truth.{up,down}.sql`、`server/internal/store/queries/`、`server/internal/store/`（索引 EXPLAIN 断言测试）、`docs/domain/matching.md`、`docs/ARCHITECTURE.md`
- **核心任务**：按 `D-12` 落地 `assets.source_origin` 与 `asset_characters(asset_id, source_name, character_name)` 复合主键、重建 FTS 触发器及覆盖索引（带 EXPLAIN 计划断言，验证 6 路 facets 与 browse 查询无退化）；按 `D-18` 同批为 `libraries` 增加可选列 `allowed_media_types`（JSON 数组或逗号白名单，空=不限制）。

#### `P5-2`：显式标注 API、重扫防覆盖、词表降级与跨出处同名消歧胶囊
- **依赖**：`P5-1`
- **改动范围**：`api/openapi.yaml`、`server/internal/scanner/enrich.go`、`server/internal/sourcematcher/`、`server/internal/httpapi/`、`web/src/`、`android/`、`docs/domain/matching.md`、`docs/api/authors.md`、`docs/GUIDE_UI.md`
- **核心任务**：`explicit` 出处/角色在重扫、改名与引擎自愈中永不被覆盖（支持显式清空回退 `inferred`）；词表降级为“兜底 + 别名自动归一”；Web/Android 胶囊按 `D-12` 仅在同角色名跨 ≥2 个出处时显示 `角色 (出处)` 消歧。

#### `P5-3`：Go 服务端 AI/整理原语与瘦身（拆除 `maintenance` 队列 + 硬兜底 + 批量/缺号原语）
- **依赖**：`P5-2`
- **改动范围**：`api/openapi.yaml`、`server/internal/maintenance/`（整件拆除）、`server/internal/aiauth/`、`server/internal/mediawrite/`、`server/internal/filing/`、`server/internal/subtitle/`、`server/internal/httpapi/`、`web/src/`（移除退役任务中心入口）、`docs/SECURITY.md`、`docs/api/`、`docs/domain/files.md`
- **核心任务**：
  1. 按 `D-02` 正式拆除重型 `maintenance` 外部执行器队列（移除 `server/internal/maintenance/` 约 1,507 行 Go 代码、对应 HTTP 路由与 Web 任务中心入口；历史迁移 `0023` 按 ADR-0011 保持原样不改不删）。
  2. 按 `D-18` 落地库级 `allowed_media_types` 魔数头硬拦截（全端生效：MCP / Web / 手机上传），越界拒绝返回 `LIBRARY_MEDIA_TYPE_DISALLOWED`（附 `detectedMediaType`、`allowedMediaTypes`、`suggestedLibraries`）。
  3. 新增 `GET /api/v1/assets/sequence-gaps`（按库 + `{出处}` / `{角色}` 或目录返回 `existing`、`gaps`、`next` 与条目/字幕摘要）。
  4. 新增 `POST /api/v1/assets/batch-organize`（单次请求批量改名/移动/按缺口顺延命名，经 `os.Root` + Windows 大小写保护原子完成，同步 DB、作者 TXT 作品行与外挂字幕，失败回滚；保留 `library.scan` 走 Phase 4 SHA-256 保身份兼容兜底）。
  5. 增强 `ingest-local` 与上传端点支持整批高吞吐入库（单批 50–100 项）+ 一步携带初始元数据（`authors`/`tags`/`source`/`characters`/`duplicatePolicy`），大批量同盘移动走 Phase 4 `D-09` 毫秒级 `rename` + 无撞大小零读盘快路径，返回逐项结构化汇总；为 `GET /api/v1/assets` 补轻量手机收件箱筛选（`missingAuthor=true`、`sourceOrigin=inferred`、`recentDays`）；补齐 `hashbackfill` 后台补算进度只读查询接口。
  6. 所有文件导出备份与外挂字幕联动严格遵守 `D-19`（沿用既有 `<库根父目录>` 同级编号目录结构，严禁另建分散或隐藏根路径）。

#### `P5-4`：MCP 彻底瘦身、原生内建 `twitter.archive` 与外部 TG 机器人桥梁（严格落实 `D-18`）
- **依赖**：`P5-3`
- **改动范围**：`tools/ai_maintenance/`、`tools/test_ai_*.py`、`docs/AI_PLATFORM_TASKBOOK.md`、`tools/ai_maintenance/README.md`、`tools/README.md`
- **核心任务**：
  1. **核对并吸纳本地改动**：实施前先向用户核对主工作区未提交的 `tools/ai_maintenance/` 改动（含 `library.audit` 与 `asset.subtitles.query`），将库类型策略升格由 Go 服务端硬拦截，将字幕查询并入 `asset.detail` / `subtitle.manage` 并清理残留脏文件。
  2. **极简工具集与轻导游**：移除 7 个 `maintenance.*` MCP 工具；56 个工具（~17.4k tokens）压至 ~18 个高内聚工具（`tools/list` ≤4–4.5k tokens）；9 个重叠元发现工具合并为唯一按需导游 `guide(scene)`（覆盖 `overview`/`ingest`/`author`/`organize`/`subtitles`/`duplicates`/`phone_inbox`/`batch_intake`/`external_inbox`/`twitter_archive` 场景，每次 ≤1–2 KB 中文清单）+ `read_ref(ref, offset, limit)`；9 个研究工具合并为 `research.work` + `research.tool`；清除描述尾部 `（当前状态：unavailable）` 噪声与冗余 120 KB `rules.json` 膨胀。
  3. **一步直执行**：取消普通写操作强制 `prepare → planFingerprint → apply` 两段式审批，改为单工具一步直执行 + 可选 `dryRun: true`；仅高危删除/合并（移入回收站、合并作者、合并重复资产）保留 `confirm: true`。
  4. **原生内建推特抓取 + 松耦合外部 TG 机器人桥梁**：① 将推特通用抓取引擎与账本能力（时间轴全量/增量、推文 ID+图序账本、置顶乱序断点、待审暂存、拒收防复活、`[撤回珍藏]` 保护、SHA-256 复用，固定仅入电脑库不再跑老式 ADB 同步手机）原生整合进 `tools/ai_maintenance/`（MCP 原生工具 `twitter.archive` + `guide("twitter_archive")`），彻底告别外部 Skill 目录；Cookie 仅通过本机环境变量（如 `QIMENG_TWITTER_COOKIES_FILE`）读取，严禁入库/打印/写日志，博主档案与库路径直接复用 Go 服务端（严禁带入外部私人 Cookie、历史一次性脚本或私人配置）；② 外部 TG 机器人保持独立长驻进程松耦合对接（环境变量挂接待整理区与手动中转目录，严禁源码/Token/本机绝对路径入库），支持全自动与混合手动中转流，且严格遵守“Go 服务端实际入库成功返回真实 `assetId` 后才安全清理已消费记录”（实施前先核对外部机器人数据锁/安全清理方式，叠加 SHA-256 防重）。

> **2026-12-06 外部拾光 TG 机器人先行现状**：外部 `shiguang-bot` MCP 已新增 `bot_purge_groups`（硬删账本，先备份、默认 dry-run、待传组需 `force`），机器人菜单已加“清理”（先预览再确认，后台删聊天卡片，受 Telegram 48h 限制）。实施 `external_tg_inbox` / P5-4 时按 `docs/AI_PLATFORM_TASKBOOK.md` §20 的语义收敛，不要另造第二套 purge 路径，也不要把外部 bot 源码/Token/绝对路径写入本仓。

#### `P5-5a`：Web 6 项体验修复（`D-20` #1–#6，零协议依赖，Wave 1 并行）
- **依赖**：无
- **改动范围**：`web/src/pages/MinePage.tsx`、`web/src/hooks/use-mine-workspace.ts`、`web/src/components/detail/AssetFileName.tsx`、`web/src/lib/provenance.ts`、`web/src/lib/provenance.test.ts`、`web/src/pages/AssetDetailPage.tsx`、`web/src/components/media/video-player.tsx`、`web/src/lib/player-fullscreen.ts`、`web/src/styles/glass.css`、可复用筛选胶囊组件、`docs/GUIDE_UI.md`
- **核心任务**：严格落实 `D-20` 第 1–4 条：① Web 收藏作品补四维筛选胶囊（URL query 持久化）；② 复制文件名改为单行紧凑胶囊；③ 标签与作者下方去掉来源词、仅保留有效时间（不动后端 `origin`）；④ 收藏与浏览历史打开详情补 `{ ids, index, backdrop }` 上一件/下一件批次导航；⑤ 图片↔视频统一窗口全屏（**方案 A**）。

#### `P5-5b`：Web/Android Phase 5 协议消费补齐与收口验收
- **依赖**：`P5-1`..`P5-4`、`P5-5a`、`P5-6`
- **改动范围**：`web/src/`、`android/`（消歧胶囊）、`docs/GUIDE_UI.md`、`docs/CAPABILITY_MAP.md`、`docs/HANDOVER.md`、`docs/REFACTOR_RUNBOOK.md`
- **核心任务**：Web 系统状态页展示 SHA-256 后台补算进度；资产详情页接入「无损替换原件」；上传页接入 `duplicatePolicy` 开关；双端落地 `D-12` 跨出处同名角色消歧胶囊；触发云端 `codegen.yml` 核对 `api/sdk.lock` 与 `store/db/`，确认 `ci.yml` + `docs.yml` + `security.yml` + `ai-api-pilot.yml`（17/17）全绿 + 独立只读审查过审 → 汇报用户放行 Phase 6。

#### `P5-6`：Android 原图秒开、加大缓存与内网传输优化（`D-20` #8）
- **依赖**：Phase 4 `DONE`（服务端 JSON `gzip` 与 `bgbudget` 心跳在 `P5-3` 协同核查）
- **改动范围**：`android/core/data/`（`CoilModule.kt`、缓存管理、预取协调）、`android/core/network/`（`NetworkModule.kt` 并发与连接池）、`android/core/model/`（缓存档位枚举）、`android/feature/detail/`（`ZoomableOriginalImage.kt`、`DetailScreen.kt`、`DetailPreloadQueue.kt`、`DetailViewModel.kt`）、`android/feature/settings/`（原图缓存档位/清理入口）、`android/README.md`、`docs/GUIDE_UI.md`
- **核心任务**：严格落实 `D-20` 第 5 条（100% 保持原图不降画质）：`1024px` 已缓存缩略图瞬时垫底、静态图恢复 `allowHardware(true)`（动图/超大图保留软解）、新增有界原图临时 LRU 盘缓存（默认 512 MB 可配更大档位）与缩略图档位扩容、OkHttp `maxRequestsPerHost` 与连接池扩容、进详情暂停后台网格预热、Wi-Fi 受控 2 路预载与减少 `origUrl` 串行 RTT、轻量阶段耗时诊断日志。

---

### Phase 6：二期视觉相似图去重（dHash/pHash）（分支 `refactor/phase-6-perceptual-hash`）

#### `P6-1`：Migration `0029` + 基于 `1024px` 缩略图的感知哈希后台补算与聚类 API
- **改动范围**：`server/migrations/0029_asset_perceptual_hash.{up,down}.sql`、`api/openapi.yaml`、`server/internal/store/queries/`、哈希计算与聚类服务、`tools/ai_maintenance/`、`docs/api/files.md`、`docs/domain/files.md`
- **核心任务**：按 `D-13` 复用 `1024px` WebP 缩略图纯 Go 解码计算视觉指纹（接入 `bgbudget` 最低优限速），提供只读相似候选聚类接口（含分辨率/文件大小/库类型/外挂字幕对比），并在 MCP 侧 `duplicate.list` 同步暴露视觉相似候选（只读审阅，永不自动删除），严格遵守 `D-13`/`D-19`。

#### `P6-2`：Web 体检页「相似图候选」标签页 + MCP 相似候选联调 + Phase 6 收口
- **依赖**：`P6-1`
- **改动范围**：`web/src/`、`tools/test_ai_*.py`、`docs/GUIDE_UI.md`、`docs/CAPABILITY_MAP.md`
- **核心任务**：复用 Phase 4 Web 体检页展示相似图候选与人工合并/无损替换引导，联调 MCP `duplicate.list` 视觉相似只读审阅，保持 `D-13`/`D-19`；全套云端 CI 绿灯 + 独立只读审查 → 汇报用户放行 Phase 7。

---

### Phase 7：服务端包结构务实收口、终版同步与可选打包评估（分支 `refactor/phase-7-package-cleanup`）

#### `P7-1`：服务端包结构整理与残余编排下沉
- **前置条件**：Phase 1–6 全部合并且 `master` 云端 CI 连续全绿；**本阶段严禁夹带未授权的功能、协议或 Schema 变更**。
- **改动范围**：`server/internal/`、`server/internal/architecture/`、`.golangci.yml`（如有包路径同步）
- **核心任务**：按 `D-14` 合并确实细碎的领域包、保留纯算法零 IO 子包（守住 `purity_test.go` 与 `depguard`）、下沉 `httpapi` 残余编排，保持 `D-19` 目录拓扑不变量。

#### `P7-2`：权威文档/能力地图终版同步、全套云端验收与可选多端流水线评估
- **依赖**：`P7-1`
- **改动范围**：`.github/workflows/`（如评估落地可选出包流水线）、`deploy/`、`desktop/`、`server/README.md`、`docs/ARCHITECTURE.md`、`docs/CAPABILITY_MAP.md`、`docs/HANDOVER.md`
- **核心任务**：完成权威文档与能力地图终版对齐、全套 `ci.yml` / `docs.yml` / `security.yml` / `ai-api-pilot.yml` 零差异通过；在收口中评估并按需落地可选的「NAS Linux（amd64/arm64）与 Tauri 2 桌面壳云端出包流水线」，向用户汇报终版交付。

---

## 5. 主代理调度 SOP 与子代理标准模板

### 5.1 单个模块的标准执行闭环

```text
主代理读任务卡并前置探路（定位精确路径、既有权威函数/SQL 约束、ADR 与 D-xx 裁决）
   ↓ 更新 §2 状态为 IN_PROGRESS，按任务属性选择模型（Neon 高 / HY 极高）与工作区
派发执行子代理（注入零盲搜 Brief；写代码用 workspace:"share"，严格 ≤2 活跃并发）
   ↓ 接收回执并核验提交已落盘共享分支（跨领域/达复用上限时，先确认落盘再 kill 轮换）
主代理复核 diff/红线/裁决 → 合入特性分支（可与下一关联卡错峰并行只读审查）
   ↓
[若改了 OpenAPI 或 SQL] 同阶段/同批尽量合批推分支触发单次云端 codegen.yml → 下载并提交 api/sdk.lock 与 store/db
   ↓
本地轻量静态检查（gofmt / check_docs.py / check_privacy.py / check_migrations.py）
   ↓
推送特性分支 / 开 PR → 同阶段尽量合批触发并盯云端 ci.yml + docs.yml + security.yml (+ ai-api-pilot.yml) 全绿
   ↓
独立只读审查子代理（verifier，workspace:"inherit"，按 AGENTS.md Review guidelines）终审 → 修复发现并重跑受影响云端 CI
   ↓
更新本文件 §2（记录已验证 SHA 与 CI Run URL）→ Phase 完结时向用户汇报并请示合并（跨 Phase 轮换 verifier）
```

### 5.2 子代理标准派发提示词模板（执行类）

主代理派发写代码子代理时，固定注入以下 8 段上下文，确保零盲搜、不偏题、可安全落盘：

```markdown
【任务卡】<模块 ID：如 P4-1> —— <模块名称>
【模型与复用边界】模型：<Neon 高 (gemini-4-neon-high) / HY 极高（Gemini 4 Hydrogen 极高思考强度）>；工作区：workspace:"share"；复用边界：<仅承接本卡 / 接续同子系统第 N 张卡（≤2-3 中长或 ≤4 短任务），完成后等待核验再决定复用或退役>。
【权威参考】先按需读取 docs/REFACTOR_RUNBOOK.md 的 §3 相关裁决（<D-xx>）与 §4 本卡规格，以及 AGENTS.md 路由命中的专题文档；协同红线遵守 AI_README_FIRST.md「多代理协同与子代理规范」。
【前置探路结论】
- 精确路径/既有入口：<列出已定位的文件路径、核心函数/结构体/SQL 查询名与 ADR 编号>
- 关键约束与反例：<列出不可绕过的边界或既有调用契约，避免盲搜全仓>
【允许改动范围】<显式列出目录/文件>
【严禁触碰】8420 真库、emulator-5554、历史迁移 0001-0026、手改生成物、本卡外的无关重构、主工作区或工作区中与本卡无关的未提交改动。
【执行纪律】
1. 不在本地运行重型编译/全量单测/打包（构建与单测全部交由云端 GitHub Actions）；仅做源码修改、单测编写、文档同步与轻量静态核查（gofmt / python -X utf8 tools/check_docs.py / check_privacy.py / check_migrations.py）。
2. 提交一律使用显式路径 `git add <files>`，严禁 `git add -A`；先确保提交已落盘目标分支再汇报，勿提前清理任何非本卡文件。
【回执要求】完成后按以下格式汇报：
1. 已落盘分支名与 commit SHA（供主代理核验后再决定复用或 kill）；
2. 修改/新增/删除文件清单；
3. 涉及的 D-xx 裁决逐条自检结果；
4. 是否修改了 api/openapi.yaml 或 SQL（是否需要主代理合批触发云端 codegen.yml）；
5. 已同步的权威文档及原因（按 tools/check_docs.py IMPACT_RULES）；
6. 遗留风险、未覆盖边界或需要主代理特别复核的位置。
```

### 5.3 换班 / 额度耗尽前的应急交接动作

当主代理察觉上下文过长、额度接近上限或用户要求暂停换 AI 时，**必须在结束当前回合前完成以下 4 步**：
1. **先核验落盘再退役**：核对所有在途子代理状态与提交结果，**切勿在分支或提交未核验落盘前 `kill` `share` worktree**（`kill` 会永久销毁独立工作区）；未完成部分记清所在分支/worktree 与断点；
2. **显式路径安全提交**：将当前已验证或半成品进度使用显式 `git add <files>`（**严禁 `git add -A`**，**禁止触碰或清理主工作区用户未提交的脏改动**）提交至当前特性分支（半成品前缀 `wip:`，绝不直接污染 `master`）；
3. **原位更新总控看板**：更新本文件 **§2.1「当前指针」与 §2.2「进度总表」**，写明精确 SHA、在途 PR/Run 链接与下一跳动作；
4. **交接提示**：在交付摘要中写明在途 Worker 状态、活跃模型及继续派发建议，确保新 AI 打开本文件即可零损耗接手。

---

## 6. 已明确的“不做清单”（防范围蔓延）

以下事项在整轮重构期间**一律不做**，任何子代理不得擅自扩展范围：

- ❌ 不迁纯 Rust 原生桌面 UI（维持 Tauri 2 + WebView2 加载同源 Web UI）
- ❌ 不更换 SQLite 为 PostgreSQL / Redis / Elasticsearch
- ❌ 不做复杂 Web AI 权限审批管理 UI（维持 Go 服务端硬约束 + 极简静态凭据 + `ai_audit` 审计表）
- ❌ 不做搜索结果关键词高亮
- ❌ 不做全自动静默删重（SHA-256 与 dHash/pHash 均须显式人工确认，物理删除必经回收站）
- ❌ 本轮不纳入 Android 端“长按多选批量整理”
- ❌ 不推翻现有 `0001`–`0026` 历史数据库迁移与已迁入的个人历史浏览/收藏数据
