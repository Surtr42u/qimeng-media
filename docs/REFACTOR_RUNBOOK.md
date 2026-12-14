# `qimeng-media` 原地重构总控流程书与进度台账（Runbook & Ledger）

> **文档角色**：本轮 `qimeng-media` 原地重构（当前在途 Phase 6 / Phase 6.5 / Phase 7 与 §7 稳定性专项）的唯一调度总控台、模块化任务卡集与实时进度台账。面向**主代理（调度/规划/验收）**与**跨会话/换模型无缝接手**设计。
>
> - **已结项归档**：已完成并全绿合入 `master@fe7afaae`（schema `0028`）的 **Phase 1–5** 详表、裁决与任务卡已退役归档至 [`docs/history/REFACTOR-PHASE-1-5.md`](history/REFACTOR-PHASE-1-5.md)，避免现行上下文膨胀。
>
> - **演进基线**：起点为 `master@8f20740a`（schema `0026`）+ PR #70 基线提交 `802a14ba`；Phase 1–5 基线为 `fe7afaae`（schema `0028`），Phase 6（[PR #83](https://github.com/Surtr42u/qimeng-media/pull/83)，schema **`0029`**）已合入 `master@b8a8f9fb`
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
   - **Migration 只增不改（ADR-0011）**：已落库的历史迁移（`master` 的 `0001`–`0028`，及 Phase 6 已占用的 `0029`）严禁修改或删除；后续新增变更从 `0030` 起连续编号只增。
   - **隐私零泄露**：口令、令牌、密钥、设备序列号、真实内网地址、含本机用户名的绝对路径**禁止入库、禁止写入文档/测试/日志**。

### 1.1 主/子代理分工、模式选型与模型约定

编排模式选型（`Orchestrator` / 普通 Subagents / `/boost` / `/swarm` / `/teamwork` / `/run-workflow`）、**禁止人为上下文/Token 限额**（超宽任务按文件/子模块拆分新子代理）、Brief 三要素、确定性验证闭环、跨模型对抗审查、撞额度手动唤醒与工作区安全红线，均以 [`AI_README_FIRST.md`「多代理协同与子代理规范」](../AI_README_FIRST.md#多代理协同与子代理规范) 为全仓唯一权威定义；本节仅约定本轮重构中的角色映射与命名示例。

| 角色 | 职责范围 | 工作区模式 | 模型策略 |
|---|---|---|---|
| **主代理（Coordinator）** | 项目理解、按适用模式选型（宽并行开 `/swarm`、单卡难而不宽用 `/boost`/常规 Subagent）、前置探路注入零盲搜 Brief、维护本流程书、审阅回执、合批调度 `codegen`/CI、组织合入与汇报放行（**不亲自下场写业务代码**） | 主工作区 | 主控协调（超高思考强度） |
| **核心重构 Worker（`core-dev` / `p<N>-core-*`）** | 按单张任务卡精准实施核心服务端/协议/架构重构、编写单测、同步受影响权威文档与执行本地静态检查（不写人为 token 限额，过宽则拆新子代理；按 `AI_README_FIRST.md` 复用与轮换上限执行，严格 ≤2 活跃并发） | 并行/写代码一律使用 `workspace:"share"` 隔离工作副本，提交落盘后再供合入 | **`Neon 高`**（Gemini 4 Neon，高思考强度） |
| **主力执行 Worker（`light-ops` / `p<N>-web-*` / `p<N>-android-*`）** | 承担边界清晰的端到端实现（Web 交互、Android UI 与性能/缓存调优、常规 CRUD/筛选透传）、安全补丁与文档/台账收尾（配合零盲搜 Brief + `Neon 高` 终审；**严禁私自降档用户锁定的极高思考强度**，遇卡点原地切档升级 `Neon 高`；与核心任务共用并发 ≤2 上限） | 写改时使用 `workspace:"share"`（只读核查复用现有热工作区） | **`HY 极高`**（Gemini 4 Hydrogen，极高思考强度） |
| **独立审查 / 验证 Worker（`verifier` / `p<N>-verifier`）** | 按 `AGENTS.md` Review guidelines 做只读 diff 审查、检查裁决 `D-xx` 与 `D-15` 落实情况、盯云端 GitHub Actions 验收结果（每 2–4 个执行 Worker 配 1 名，优先**跨模型对抗审查**；同阶段复用，跨阶段换血） | `workspace:"inherit"`（只读，不修改业务文件） | **`Neon 高`**（Gemini 4 Neon，高思考强度） |
| **防卡顿监控（`monitor`）** | 按内置 `swarm_monitor` 规则仅在全员停摆时唤醒对应成员（`waiting` 零 Token 消耗；撞额度暂停后需板面 `@mention` / App `Members` / CLI `@worker` 私聊或原地热切 `model` 唤醒） | `workspace:"inherit"` | 沿用系统默认 |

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
| **当前阶段** | **Phase 1–5 已装机 8420 PC 与真机（`master@fe7afaae`，schema `0028`）；Phase 6（[PR #83](https://github.com/Surtr42u/qimeng-media/pull/83)）、上游安全修复（[PR #85](https://github.com/Surtr42u/qimeng-media/pull/85)）与 Phase 6.5（[PR #86](https://github.com/Surtr42u/qimeng-media/pull/86)，含 `OBS-1`）均已 17/17 全绿合入 `master@e507b707`（schema `0029`）并完成双端云端候选出包（`build-pc.yml` `49235425259` ✓ / `build-apk.yml` `49235429551` ✓，尚未装机）；Phase 7（`P7-1` + `P7-2`）已在 [PR #87](https://github.com/Surtr42u/qimeng-media/pull/87) 完成实现、独立只读终审清零（`p7-verifier` `0 P0 / 0 P1 / 0 P2 / 0 P3`）与云端 17/17 全绿，现待用户批准合入 `master`** |
| **当前活跃分支 / PR** | `refactor/phase-7-package-cleanup` / [PR #87](https://github.com/Surtr42u/qimeng-media/pull/87)（基于 `master@e507b707`，已验证代码头 **`0fa07389`** 取得 17/17 全绿，加 P2 NSIS 修正与本台账收口提交）；本机主工作区含用户未提交的 `docs/AI_PLATFORM_TASKBOOK.md`、`tools/ai_maintenance/`、`tools/twitter_skill/`、`tools/test_ai_*` 与未跟踪 `server/console-buffer-20261207.txt`，操作时严禁 `git add -A` 或覆盖 |
| **最近一次 `master` 绿灯基线** | **`e507b707`**（合入 PR #86 Phase 6.5 后主线门禁全绿：`ci.yml` [`49235356153`](https://github.com/Surtr42u/qimeng-media/actions/runs/49235356153) 7/7 ✓、`docs.yml` [`49235356071`](https://github.com/Surtr42u/qimeng-media/actions/runs/49235356071) 2/2 ✓、`security.yml` [`49235356081`](https://github.com/Surtr42u/qimeng-media/actions/runs/49235356081) 6/6 ✓；同 SHA 双端云端出包已完成：`build-pc.yml` [`49235425259`](https://github.com/Surtr42u/qimeng-media/actions/runs/49235425259) ✓、`build-apk.yml` [`49235429551`](https://github.com/Surtr42u/qimeng-media/actions/runs/49235429551) ✓；schema **`0029`**） |
| **当前活跃子代理** | **0 个活跃执行/审查子代理**（`p7-server-cleanup`、`p7-docs-pipelines`、`p7-verifier` 均已核验落盘并安全退役） |
| **当前已占用的最新 Migration** | `0029_asset_perceptual_hash`（随 PR #83 合入 `master@b8a8f9fb`；Phase 6.5 与 Phase 7 均零 Migration；下一可用编号：**`0030`**） |
| **下一跳动作 / 换班接手点** | 等待用户批准合入 **[PR #87](https://github.com/Surtr42u/qimeng-media/pull/87)** 至 `master`（Phase 1–7 原地重构路线图全面完结）→ 按用户意愿决定：① 立即下载已就绪的 `master@e507b707`（或合入 PR #87 后新包）PC/APK 候选包并在 8420 PC 与真机 `NX721J` 装机实测验收 Phase 6 + 6.5，以及按需手动触发验证新建 `build-nas.yml` / `build-desktop.yml`；② 另切 `hotfix/obs-...` 推进剩余稳定性与可观测性专项 `OBS-3`–`OBS-5`（`OBS-2` 待真机取证，注意用户本机 `tools/ai_maintenance/` 已有未提交改动须先协调） |

### 2.2 全阶段模块化进度总表

状态枚举：`TODO`（未开始）｜`IN_PROGRESS`（子代理实施中）｜`REVIEW`（主代理/独立审查中）｜`CI_PENDING`（云端验证中）｜`DONE`（已验收合并）｜`BLOCKED`（阻塞）｜`DEFERRED`（明确延后）

#### 已结项阶段摘要（Phase 1–5，已退役归档）

> 全部 28 个已结项模块（`P1-1`–`P5-6`）的逐项 SHA、CI Run URL 与交付明细已完整归档至 [`docs/history/REFACTOR-PHASE-1-5.md`](history/REFACTOR-PHASE-1-5.md#1-phase-15-模块化进度总表归档)。

| 阶段 | 核心交付范围 | 状态 | 合入 PR / `master` SHA | Schema | 装机与验收现状 |
|---|---|---|---|---|---|
| **Phase 1** | 单中心瘦身（去 Android 内嵌/`deviceapply`/`portablebackup`/`localsync`）、本地恢复 CLI `restore-snapshot`、原子热备 `.sha256`、研究网关显式代理出口（`D-01`–`D-04`/`D-17`） | `DONE` | PR #71 (`4ed24a08`) / PR #73 (`b0023e8b`) | `0026` | 已随 `master@fe7afaae` 装机 8420 PC/真机；真实 FlClash 代理与离线恢复演练待现场验 |
| **Phase 2** | 缩略图单档 `1024px`（策略 `v5` WebP 85）、4 KiB 容器魔数探测、低并发预热与全量孤儿缓存对账清理（`D-05`） | `DONE` | PR #74 (`b8f2479b`) | `0026` | 已装机；Phase 2b 删 `size`/`thumbUrlMd` 留待双端稳定后收口 |
| **Phase 3** | 搜索尾数分词（`D-06`）、删库取消在途扫描、匿名 `/api/v1/instance`、Android 搜索框优化与 LAN ↔ Tailscale 主/备无感切网（`D-07`）、Tauri 2 桌面壳探活与 origin 守卫 | `DONE` | PR #75 (`0a6e0e9c`) | `0026` | 已装机 PC/真机；蜂窝↔Wi-Fi 实网切网与 Windows 桌面壳另验 |
| **Phase 4** | 内容 SHA-256 指纹与 `content_version`、`bgbudget` 三级让路与限速补算、`file_intents` 崩溃恢复与双 `os.Root`/Windows 大小写改名、三通道防重、无损替换与同指纹重复体检合并（`D-08`–`D-11` / ADR-0059） | `DONE` | PR #77 (`3954fa33`) | `0027` | 已装机 8420 PC/真机，全库 SHA-256 补算 100% 完成（见 §7.6.3） |
| **Phase 5** | 出处/角色真相化与消歧胶囊（`D-12`）、按 `D-02` 拆除重型 `maintenance` 队列、Go `D-18` 整理/防重/头像原语、MCP `3.0.0/4.0.0` 两层漏斗 56→19 工具与原生 `twitter.archive`、Web 6 项 UX 与 Android 双池缓存初版（`D-20`） | `DONE` | [PR #81](https://github.com/Surtr42u/qimeng-media/pull/81) (`fe7afaae`) | `0028` | 已于 2026-12-07 装机 8420 PC 与真机（见 §7.1）；Android 调度与原图渲染由 `P6.5-4`（`D-23`）全面升级 |

#### 在途与待启动模块（Phase 6 / Phase 6.5 / Phase 7）

| 模块 ID | 所属阶段 | 模块名称 | 前置依赖 | 可并行组 | 状态 | 分支 / PR | 已验证 SHA | 云端 CI 凭证 | 备注 / 剩余未验边界 |
|---|---|---|---|---|---|---|---|---|---|
| `P6-1` | Phase 6 | Migration `0029`：感知哈希（dHash/pHash）基于 `1024px` 缩略图纯 Go 后台补算与视觉相似聚类 API（`GET /duplicates/similar`、`GET /system/phash-backfill`、`SystemStatus.phashBackfill`） | Phase 5 `DONE` | `G6-A` | `DONE` | `refactor/phase-6-perceptual-hash` ([PR #83](https://github.com/Surtr42u/qimeng-media/pull/83) → `master@b8a8f9fb`) | `3c418c92` / `47184fde` / `5e8e0b0d` / `1b3d0734` / `ccde5c2c` / `c16f2edd` | `codegen` [`47771575820`](https://github.com/Surtr42u/qimeng-media/actions/runs/47771575820) ✓；`ccde5c2c`：`ci.yml` [`49085973191`](https://github.com/Surtr42u/qimeng-media/actions/runs/49085973191) 7/7 ✓、`docs.yml` [`49085973209`](https://github.com/Surtr42u/qimeng-media/actions/runs/49085973209) 2/2 ✓、`ai-api-pilot.yml` [`49085973182`](https://github.com/Surtr42u/qimeng-media/actions/runs/49085973182) 1/1 ✓、`security.yml` [`49085973301`](https://github.com/Surtr42u/qimeng-media/actions/runs/49085973301) 5/7 ✓（仅既有上游告警）；`c16f2edd`：`ci.yml` [`49087650177`](https://github.com/Surtr42u/qimeng-media/actions/runs/49087650177) **7/7 ✓**、`docs.yml` [`49088811341`](https://github.com/Surtr42u/qimeng-media/actions/runs/49088811341) **2/2 ✓**、`ai-api-pilot.yml` [`49087650160`](https://github.com/Surtr42u/qimeng-media/actions/runs/49087650160) **1/1 ✓** | 已合入 `master@b8a8f9fb`（`p6-verifier` **`0 P0 / 0 P1 / 0 P2 / 0 P3`**）；**尚未装机 PC 8420 / Android 真机 / Windows 桌面壳 / 未来 NAS** |
| `P6-2` | Phase 6 | Web 体检页「相似图候选」标签页（`/app/maintenance/duplicates`）+ MCP `duplicate.manage(action="similar")` 只读审阅联调 + Phase 6 终审收口 | `P6-1` | `G6-B` | `DONE` | `refactor/phase-6-perceptual-hash` ([PR #83](https://github.com/Surtr42u/qimeng-media/pull/83) → `master@b8a8f9fb`) | `bc6e0f49` / `15c6e935` / `ccde5c2c` / `c16f2edd` | 同 `ccde5c2c`/`c16f2edd` 全套 Run（[`49087650177`](https://github.com/Surtr42u/qimeng-media/actions/runs/49087650177) 7/7 ✓、[`49088811341`](https://github.com/Surtr42u/qimeng-media/actions/runs/49088811341) 2/2 ✓、[`49087650160`](https://github.com/Surtr42u/qimeng-media/actions/runs/49087650160) 1/1 ✓；本地 MCP 单测 `383 OK / 7 skipped`） | 已合入 `master@b8a8f9fb`（`p6-verifier` **`0 P0 / 0 P1 / 0 P2 / 0 P3`**）；严守 `D-13`/`D-19`；**尚未装机 PC 8420 / Android 真机 / Windows 桌面壳 / 未来 NAS** |
| `P6.5-1` | Phase 6.5 | PC/Web 搜索页叠加保态（纳入 `AssetOverlayGroupLayout` + URL 同步分区/类型 + 详情页上一件/下一件）与相关列表页返回保态排查 | Phase 6 `DONE` | `G6.5-A` | `DONE` | `refactor/phase-6.5-ux-perf` ([PR #86](https://github.com/Surtr42u/qimeng-media/pull/86) → `master@e507b707`) | `a28968e9` / `85dbd137` / `4e3db894` | `4e3db894`：`ci.yml` [`49134375244`](https://github.com/Surtr42u/qimeng-media/actions/runs/49134375244) **7/7 ✓**、`docs.yml` [`49134375349`](https://github.com/Surtr42u/qimeng-media/actions/runs/49134375349) **2/2 ✓**、`security.yml` [`49134375273`](https://github.com/Surtr42u/qimeng-media/actions/runs/49134375273) **7/7 ✓**、`ai-api-pilot.yml` [`49134375234`](https://github.com/Surtr42u/qimeng-media/actions/runs/49134375234) **1/1 ✓**；`master@e507b707` `ci.yml` [`49235356153`](https://github.com/Surtr42u/qimeng-media/actions/runs/49235356153) ✓ | 已合入 `master@e507b707` 且双端出包完成（`build-pc` `49235425259` / `build-apk` `49235429551`）；**尚未装机**（`D-21` #1） |
| `P6.5-2` | Phase 6.5 | 媒体库全链路文件名自然排序（纯 Go `natsort` + SQLite `qimeng_natural_sort_key` + 目录树/作者作品/前端对齐，治末尾 `1 2 ... 10` 字节序） | Phase 6 `DONE` | `G6.5-A` | `DONE` | `refactor/phase-6.5-ux-perf` ([PR #86](https://github.com/Surtr42u/qimeng-media/pull/86) → `master@e507b707`) | `59c28536` / `a67dd460` / `4e3db894` | `codegen.yml` [`49091314975`](https://github.com/Surtr42u/qimeng-media/actions/runs/49091314975) ✓；`4e3db894` / `master@e507b707` 全绿（Run 同 `P6.5-1`） | 已合入 `master@e507b707`，零 Migration；**尚未装机**（`D-21` #2） |
| `P6.5-3` | Phase 6.5 | Web 与 Go 服务端纯内网原图零改动务实提速（Web 意图抢跑 + 邻图 `img.decode()` 预载 + 多标签页 SSE 共享 + 原图 URL `v=content_version` + 缩略图去双读盘 + `scanner` 接入 `bgbudget` + NAS TCP 文档） | Phase 6 `DONE` | `G6.5-B` | `DONE` | `refactor/phase-6.5-ux-perf` ([PR #86](https://github.com/Surtr42u/qimeng-media/pull/86) → `master@e507b707`) | `61f8caf7` / `cd6150e9` / `4e3db894` | `4e3db894` / `master@e507b707` 全绿（Run 同 `P6.5-1`） | 已合入 `master@e507b707`；PC/Web 严守不做 `1024px` 垫底与 `ADR-0027`/`ADR-0040`；**尚未装机**（`D-22`） |
| `P6.5-4a` | Phase 6.5 | Android 智能自适应调度底座与高频风暴根治（`SchedulingSignals` EWMA+内存+交互态、四级抢占通道、网格 `PrefetchDiskProbe` 短路+Fling 暂停、打点前台防抖合并、详情 SWR/`PUT /progress` 去重/删死接口、`facets` 8→1 去重、冷启预取让路、`OBS-1` 首页刷新门） | Phase 6 `DONE` | `G6.5-B` | `DONE` | `refactor/phase-6.5-ux-perf` ([PR #86](https://github.com/Surtr42u/qimeng-media/pull/86) → `master@e507b707`) | `36dd0c56` / `5886fa86` / `88bb13d9` / `4e3db894` | `4e3db894` / `master@e507b707` 全绿 + `build-apk.yml` [`49235429551`](https://github.com/Surtr42u/qimeng-media/actions/runs/49235429551) ✓ | 已合入 `master@e507b707` 且云端 Release APK 就绪；**尚未装机真机回归**（`D-23` #3/#5 + `OBS-1`） |
| `P6.5-4b` | Phase 6.5 | Android 原图零让步 1:1 像素无损渲染管线与去除缩略图占位（修 Coil 3 `maxBitmapSize(ORIGINAL)`、缩略图解耦亮度采样、`≤4096` 硬件直出、`>4096` 本地原件 `BitmapRegionDecoder` 1:1 分块瓦片渲染、去 `1024px` 垫底改 `>150ms` 真实百分比进度环、`MemoryCache` 封顶与 `onTrimMemory`） | `P6.5-4a` | `G6.5-C` | `DONE` | `refactor/phase-6.5-ux-perf` ([PR #86](https://github.com/Surtr42u/qimeng-media/pull/86) → `master@e507b707`) | `af58b750` / `5886fa86` / `4e3db894` | `4e3db894` / `master@e507b707` 全绿 + `build-apk.yml` [`49235429551`](https://github.com/Surtr42u/qimeng-media/actions/runs/49235429551) ✓ | 已合入 `master@e507b707` 且保留 `P5-6` 双池盘设置；**尚未装机真机回归**（`D-23` #1/#2/#6） |
| `P6.5-4c` | Phase 6.5 | Android 视频单实例复用池 + 共享 `OkHttpDataSource` + 字节封顶自适应缓冲 + 服务端 `OBS-1` `metadataOnly` 载荷闭环 | `P6.5-4a` | `G6.5-C` | `DONE` | `refactor/phase-6.5-ux-perf` ([PR #86](https://github.com/Surtr42u/qimeng-media/pull/86) → `master@e507b707`) | `53544281` / `afff9160` / `5886fa86` / `4e3db894` | `codegen.yml` [`49122693162`](https://github.com/Surtr42u/qimeng-media/actions/runs/49122693162) ✓；`4e3db894` / `master@e507b707` 全绿 + `build-apk.yml` [`49235429551`](https://github.com/Surtr42u/qimeng-media/actions/runs/49235429551) ✓ | 已合入 `master@e507b707`；**尚未装机真机回归**（`D-23` #4 + `OBS-1`） |
| `P7-1` | Phase 7 | 服务端包结构务实收口 + `httpapi` 残余编排下沉与 AST 门禁升级 | Phase 6.5 `DONE` | `G7-A` | `REVIEW` | `refactor/phase-7-package-cleanup` ([PR #87](https://github.com/Surtr42u/qimeng-media/pull/87)) | `716cfbb8` / `0fa07389` | `0fa07389`：`ci.yml` [`49237489463`](https://github.com/Surtr42u/qimeng-media/actions/runs/49237489463) **7/7 ✓**、`docs.yml` [`49237489498`](https://github.com/Surtr42u/qimeng-media/actions/runs/49237489498) **2/2 ✓**、`security.yml` [`49237489578`](https://github.com/Surtr42u/qimeng-media/actions/runs/49237489578) **7/7 ✓**、`ai-api-pilot.yml` [`49237489456`](https://github.com/Surtr42u/qimeng-media/actions/runs/49237489456) **1/1 ✓** | 清空 `httpapi` 最后 3 处事务（`eventstats`/`mediawrite`/`recommendfeed`）、全包零事务 AST 门禁 + `perceptualhash` 纯度门禁、清 2 条陈旧 `.golangci.yml` 排除；`p7-verifier` **`0 P0/P1/P2/P3`**；零协议/Schema 改动，待批准合入 `master`（`D-14`/`D-15`/`D-19`） |
| `P7-2` | Phase 7 | 权威文档/能力地图终版同步、`CHANGELOG` 归档降容与可选多端云端出包流水线（`build-nas.yml` / `build-desktop.yml`） | `P7-1` | `G7-A` | `REVIEW` | `refactor/phase-7-package-cleanup` ([PR #87](https://github.com/Surtr42u/qimeng-media/pull/87)) | `385aa994` / `0fa07389` | 同 `0fa07389` 全套 **17/17 ✓**（`check_docs.py` 174 文件 0 错误 0 提醒） | 同步 `CAPABILITY_MAP`/`ARCHITECTURE`/端 README、归档 5 笔旧 CHANGELOG；新增手动 `build-nas.yml`（`amd64`/`arm64`）与 `build-desktop.yml`（显式 Unicode NSIS，已清偿 `p7-verifier` P2）；新工作流尚未在云端手动触发实跑，待合入后按需验证 |

---

## 3. 现行冻结架构裁决与风险补丁（`D-11`、`D-13`–`D-15`、`D-19`、`D-21`–`D-23`）

以下裁决均已在对应阶段源码核实与真机实测基础上拍板。子代理实施相关模块时**必须逐条落实，不得私自更改**。

> 已随 Phase 1–5 全绿合入 `master@fe7afaae` 并落地为现行实现的早期裁决（`D-01`–`D-10`、`D-12`、`D-16`–`D-18`、`D-20`）已完整归档至 [`docs/history/REFACTOR-PHASE-1-5.md`](history/REFACTOR-PHASE-1-5.md#2-phase-15-已结项架构裁决归档)；下文保留其核心不变量速查入口及全部在途/跨阶段现行裁决。

| 编号 | 生效阶段 | 裁决主题 | 具体执行口径与源码依据 |
|---|---|---|---|
| `D-01`–`D-10` / `D-12` / `D-16`–`D-18` / `D-20` | Phase 1–5（已结项归档） | **已落地核心不变量速查** | 详见 [`history/REFACTOR-PHASE-1-5.md`](history/REFACTOR-PHASE-1-5.md#2-phase-15-已结项架构裁决归档)。后续改动不得回退已落地底线：退役 scope 平滑兼容（`D-01`）、`maintenance` 队列已拆除且 `0023` 留存（`D-02`）、原子热备 `.sha256` 与 `restore-snapshot`（`D-03`）、Android `image_cache_nas` + `image_cache_original_nas` 双池隔离（`D-04`/`D-20` #5，调度与渲染由 `D-23` 升级）、`v5` `1024px` 单档缩略图（`D-05`）、`searchtoken` 尾数分词（`D-06`）、LAN ↔ Tailscale 主/备白名单与 `/api/v1/instance` 校验（`D-07`）、`bgbudget` 三级让路与 `ingest-local` 大小快路径（`D-08`/`D-09`）、`file_intents` 仅存进行中意图与双 `os.Root`（`D-10`）、`explicit` 出处/角色防覆盖与跨出处同名角色消歧（`D-12`）、研究显式代理 fail-closed（`D-17`）、MCP 19 工具两层漏斗与 Go 批量/魔数原语（`D-16`/`D-18`）。 |
| `D-11` | Phase 4 / 持续生效 | **重复文件合并红线（COS 隔离 + `view_events` 例外 ADR + 字幕联动）** | ① **跨库类型隔离**：合并端点强制要求被合并资产同属相同 `library.kind`（`normal` 只合 `normal`，`cos` 只合 `cos`），杜绝 COS 作者污染常规库分区（见 [`facets.sql`](../server/internal/store/queries/facets.sql)）；跨 kind 重复仅在体检页只读展示提示。② **事件与统计守恒**：[ADR-0059](adr/0059-同指纹重复合并与浏览事件归并例外.md) 明确授权「显式人工触发的同指纹合并」为 `view_events` 受控改写归属的唯一例外；`asset_merges` 记录不可篡改审计痕与幂等键；合并事务内迁移 `view_events.asset_id` 后**按事件重算 `keep_id` 的 `asset_daily_stats`**（禁止直接相加聚合行破坏同会话当日去重）；同步并集 `asset_tags`/`asset_authors`（刷新作者 TXT 作品行）/`likes`/`favorites`/`timeline_tags`/`daily_shown`/`last_position_seconds`。③ **外挂字幕联动**：体检接口返回 `subtitleCount`/语言列表；合并、原件替换或改名涉及 [`5  字幕`](../server/internal/subtitle/subtitle.go) 时，明确校验并随动迁移不冲突的同语言字幕，避免静默失联。 |
| `D-13` | Phase 6 | **视觉相似去重直接复算 `1024px` 缩略图** | Phase 6 计算 dHash/pHash **直接读取 Phase 2 生成的 `1024px` WebP 缩略图**并用纯 Go 解码计算，静图与视频一次全覆盖、不重读原件、不额外启动 ffmpeg 子进程；Web 体检页「相似图候选」仅提供人工审阅合并/替换，严禁自动删原件。 |
| `D-14` | Phase 7 | **服务端包整理守住纯函数门禁、按收益务实收口** | 合并包时保持 `recommend`/`stats`/`authoring`/`sourcematcher` 纯算法零 IO 边界，同步维护 [`purity_test.go`](../server/internal/architecture/purity_test.go) 与 `depguard`；优先合并确实细碎的领域组（如 `author*`、`thumbnail*`），不为凑包数制造无意义的大范围搬移噪音。 |
| `D-15` | 全阶段 | **代码规范、简洁性与架构清晰度强制门禁** | 所有执行 Worker 必须严守 [`AI_README_FIRST.md`](../AI_README_FIRST.md) 代码规范与卫生约束：① 单职责与规模警戒线（Go 函数 ≤100 行 / 文件 ≤600 行、React 渲染 ≤300 行 / 文件 ≤500 行、无无谓过度抽象）；② 零死代码、零注释掉的废弃块、零裸魔法数（常量/config 具名并注单位）；③ 错误处理清晰显式、早返回减少深嵌套、中文注释解释“为什么/契约”而非复述代码；④ 禁止在 `httpapi` 堆业务编排或在 UI 复制服务端规则。`verifier` 必须把代码洁净度、可读性与架构边界作为阻断级审查项，不达标直接打回重构。 |
| `D-19` | Phase 5–7 | **导出备份与外挂字幕目录拓扑不变量** | 文件导出备份（含阅读/数据导出、作者镜像）与外挂字幕**严格沿用既有「`<库根父目录>` 同级编号目录结构」**（如既有的 `1  阅读记录`、`4 作者`、`5  字幕/<库名>/...` 与现有相对拓扑约定），**严禁另建分散或隐藏的新存储根路径**，确保用户随时在原目录树下直观找到所有数据、备份与字幕。 |
| `D-21` | Phase 6.5 | **Web 搜索叠加保态与全链路文件名自然序** | ① **Web 搜索保态（`P6.5-1`）**：将 `SEARCH_PATH = '/app/search'` 纳入 [`AssetOverlayGroupLayout`](../web/src/components/layout/AssetOverlayGroupLayout.tsx) 与 [`OVERLAY_LIST_PATHS`](../web/src/lib/route-keys.ts)，叠加期冻结 `activeSearch`、`partition`/`type` 同步 URL，点卡注入批次快照补齐上一件/下一件。② **自然序（`P6.5-2`）**：新建纯 Go `natsort`（数字自然序 + ASCII 大小写不敏感 + 原始名 tie-break，零拼音重依赖）注册确定性 SQLite 函数 `qimeng_natural_sort_key(file_name)` 接通 `browse.sql` `sort='name'`（零 Migration，兼容 Keyset 游标），同步目录树、作者作品与 Web 目录预览。 |
| `D-22` | Phase 6.5 | **Web 与 Go 服务端纯内网零改动提速边界** | **必做（`P6.5-3`）**：PC/Web 端**不做 `1024px` 垫底**（直出原图）；卡片 `pointerdown` 预取 + 邻图 `N+1`/`N-1` 受控预载/`img.decode()`；多标签页 `BroadcastChannel` 共享 SSE；原图 URL 附 `v=content_version`（**严守 ADR-0027 `private, max-age=<ttl>`，禁改 1 年 `immutable`**）；`media.go` 缩略图命中去双读盘（不跳过原件复核）；评估 `scanner` 温和接 `bgbudget` 与 NAS TCP 调优文档。<br>**明确不做/延后**：JS 3 槽队列、Worker `ImageBitmap` LRU、AIMD/SSE `server_pressure` 反压、PC 自签 CA；**严禁删 Android `P5-6` 双池缓存设置**。 |
| `D-23` | Phase 6.5 | **Android 智能自适应调度、原图 1:1 瓦片渲染与去缩略图占位** | 基于 §7.7 双频实测 12 条根因，**原图画质 100% 零让步**（完整执行项见 §4 `P6.5-4a/4b/4c`）：① 覆盖 Coil 3 默认 4096 静默缩图（`maxBitmapSize(ORIGINAL)`），`StatusBarLuminance` 解耦至缩略图，`≤4096px` 恢复 `allowHardware(true)`，`>4096px` 静态图落地本地原件 `BitmapRegionDecoder` 1:1 像素瓦片渲染（每块 `≤1024px`、120 Hz GPU），动图走 `AnimatedImageDecoder`；② **彻底去除详情 `1024px` 缩略图占位**，改为仅耗时 **`>150 ms`** 时显轻量真实百分比进度环；③ 搭建 `SchedulingSignals`（EWMA 带宽 + Native/`onTrimMemory` + 交互态）与 `Lane P0`–`P3` 抢占，网格先 `PrefetchDiskProbe` 短路+Fling 暂停，打点改前台协程防抖合并（WorkManager 仅离线/重启兜底），清理冗余详情/facets 请求，`MemoryCache` 按物理 RAM 封顶（Strong ≤96~128 MB）；④ 海报态零 `ExoPlayer`，全局单实例复用池 + 共享 `OkHttpDataSource` + `setTargetBufferBytes` 硬顶（24~32 MB）自适应缓冲；同步保留 `P5-6` 双池设置。 |

---

## 4. 在途与待启动阶段任务卡（Phase 6 / Phase 6.5 / Phase 7）

> 每个 Phase 对应 **1 个特性分支 + 1 个主 PR**，由主代理在 Phase 完成后向用户汇报云端验收结果，经用户批准合并后再开启下一 Phase。已结项并合入 `master@fe7afaae` 的 **Phase 1–5（`P1-1`–`P5-6`）** 详细任务卡与交付记录已归档至 [`docs/history/REFACTOR-PHASE-1-5.md`](history/REFACTOR-PHASE-1-5.md#3-phase-15-模块化任务卡与交付记录归档)。

### Phase 6：二期视觉相似图去重（dHash/pHash）（分支 `refactor/phase-6-perceptual-hash`，[PR #83](https://github.com/Surtr42u/qimeng-media/pull/83)）

#### `P6-1`：Migration `0029` + 基于 `1024px` 缩略图的感知哈希后台补算与聚类 API——`3c418c92` / `47184fde` / `5e8e0b0d` / `1b3d0734` / `ccde5c2c` / `c16f2edd`（已合入 `master@b8a8f9fb`）
- **改动范围**：`server/migrations/0029_asset_perceptual_hash.{up,down}.sql`、`api/openapi.yaml`、`api/sdk.lock`、`server/go.mod`、`server/go.sum`、`server/internal/perceptualhash/`、`server/internal/phashbackfill/`、`server/internal/store/{perceptual_hash.go,dedup.go,db/models.go}`、`server/internal/mediawrite/dedup_similar*.go`、`server/internal/httpapi/{duplicates.go,duplicates_similar_test.go,system.go,aiclient.go,server.go,media.go}`、`server/cmd/qimeng/`、`docs/api/files.md`、`docs/domain/files.md`、`docs/OBSERVABILITY.md`、`docs/ARCHITECTURE.md`、`server/README.md`
- **已落盘交付**：
  - **`3c418c92` / `47184fde` / `5e8e0b0d` / `1b3d0734`**：完成 Migration `0029`、纯 Go `perceptualhash`（`golang.org/x/image v0.48.0`，仅解码 `1024px` 缩略图、MIH 6 档精确召回与星型锚点聚类）、`phashbackfill` `os.Root(dataDir/thumbs)` P2 限速后台补算、`GET /api/v1/duplicates/similar`、`GET /api/v1/system/phash-backfill`、`SystemStatus.phashBackfill`、云端 `codegen` [`47771575820`](https://github.com/Surtr42u/qimeng-media/actions/runs/47771575820) 及首轮 CI 修复（`resample1D`/`dhashZeroEpsilon`/VP8L 样本/Migration `0029` 升降级单测）。
  - **`ccde5c2c`（收口落盘）**：修复 `hash_test.go` 超大 PNG 夹具 IHDR IEEE CRC32（命中 `ErrImageDimensionsExceeded`）；`media.go` `GetMediaThumbAssetId` 仅缩略图未命中缓存触发懒生成时唤醒 `phashBackfill.Notify()` 并补 `TestMediaThumbNotifyOnlyOnLazyGeneration`（`P2-1`）；`dedup_similar.go` 补齐过滤陈旧路径前的 `sqlTruncated` 前置判定（`P3-1`）与二阶段切换 `keepID` 星型汉明距离上限守卫及 4 场景单测（`P3-2`）。
- **审查与验收结论**：`p6-verifier` 独立只读审查 **`0 P0 / 0 P1 / 0 P2 / 0 P3`**；云端 `ccde5c2c` 取得 `ci.yml` [`49085973191`](https://github.com/Surtr42u/qimeng-media/actions/runs/49085973191)（7/7 ✓）、`docs.yml` [`49085973209`](https://github.com/Surtr42u/qimeng-media/actions/runs/49085973209)（2/2 ✓）、`ai-api-pilot.yml` [`49085973182`](https://github.com/Surtr42u/qimeng-media/actions/runs/49085973182)（1/1 ✓）、`security.yml` [`49085973301`](https://github.com/Surtr42u/qimeng-media/actions/runs/49085973301)（5/7 ✓；`go-vulnerabilities` 仅 Go 1.27.4 标准库 6 项 + `x/net` 零 `x/image` 漏洞、`cargo-vulnerabilities` 仅桌面端 `serde_json 1.0.154` 3 项，均为 `master` 既有上游告警）；台账头 `c16f2edd` 取得 `ci.yml` [`49087650177`](https://github.com/Surtr42u/qimeng-media/actions/runs/49087650177) 7/7 ✓、`docs.yml` [`49088811341`](https://github.com/Surtr42u/qimeng-media/actions/runs/49088811341) 2/2 ✓、`ai-api-pilot.yml` [`49087650160`](https://github.com/Surtr42u/qimeng-media/actions/runs/49087650160) 1/1 ✓。**已合入 `master@b8a8f9fb`，尚未装机。**

#### `P6-2`：Web 体检页「相似图候选」标签页 + MCP `duplicate.manage(action="similar")`——`bc6e0f49` / `15c6e935` / `ccde5c2c` / `c16f2edd`（已合入 `master@b8a8f9fb`）
- **已落盘交付**：
  - **`bc6e0f49`（`p6/web-similar`，16 文件）**：扩展 `web/src/pages/DuplicatesPage.tsx`（`/app/maintenance/duplicates?tab=exact|similar` 双标签惰性拉取，保留 `from=service`）、`useSimilarDuplicateGroups`、`PerceptualHashProgressCard`、`SimilarDuplicateGroupCard`、`SimilarDuplicateAssetRow`（直用 `item.thumbUrl`，零 `useAssetDetail`）、`MaintenanceOverview` `phashBackfill` 卡片及 Vitest 单测，严守仅人工审阅与引导替换/同指纹合并红线（`D-13`）；同步 `docs/GUIDE_UI.md` 与 `web/README.md`。
  - **`15c6e935`（`p6/mcp-similar`，7 文件）**：扩展 `duplicate.manage` 只读 `action="similar"`（`read` scope、无需确认、参数边界对齐 OpenAPI），保持 `merge` 四重红线；更新 `guides.py`/`registry.py`/`rules.json`、`tools/test_ai_mcp_v4_contract.py`、`tools/ai_maintenance/README.md` 与 `docs/CAPABILITY_MAP.md`。
  - **`ccde5c2c`（收口落盘与验收）**：微调 `PerceptualHashProgressCard.tsx` 截断提示文案为「建议按媒体类型收窄筛选后再审阅」（`P3-3`），并对齐 `tools/test_ai_mcp_v4_contract.py` `PerceptualHashProgress` 测试桩 7 个必填字段（`P3-4`）。同批通过 `p6-verifier` **`0 P0 / 0 P1 / 0 P2 / 0 P3`** 与 `ccde5c2c`/`c16f2edd` 云端核心全绿（Run URL 同 `P6-1`），**已合入 `master@b8a8f9fb`，尚未装机。**

---

### Phase 6.5：体验修复、文件名自然序、Web/服务端内网提速与 Android 智能自适应调度大改（分支 `refactor/phase-6.5-ux-perf`，插在 Phase 7 纯结构收口前）

> **定位**：赶在 Phase 7（严禁夹带功能变更的纯包结构整理）之前，将 2026-12-11 用户拍板的 Web 搜索保态、全链路文件名自然序、Web/服务端纯内网提速，以及基于 §7.7 双频真机实测（2.4 GHz / 5 GHz）查明的 12 条根因落地为 **Android 智能自适应调度 + 原图零让步 1:1 像素无损渲染**；完成后连同 Phase 6 合批云端出包并真机/PC 验收。

#### `P6.5-1`：PC/Web 搜索页叠加保态与批次翻图（`D-21` #1）
- **依赖**：Phase 6 `DONE`
- **改动范围**：`web/src/router.tsx`、`web/src/components/layout/AssetOverlayGroupLayout.tsx`、`web/src/lib/route-keys.ts`、`web/src/pages/SearchPage.tsx`、`web/src/pages/search-state.ts`、对应 Vitest 单测与 `docs/GUIDE_UI.md`
- **核心任务**：将 `SEARCH_PATH = '/app/search'` 纳入叠加组（与 `AlbumsPage`/`MinePage` 同构），详情叠加期间冻结 `activeSearch` 防误触发换词重置；点开详情注入 `{ ids, index, backdrop: SEARCH_PATH }` 补齐「上一件/下一件」与统一窗口全屏连看；将 `partition`/`type` 写入 URL query（`q` 变化时仍整体重置）；顺手排查 `CollectionPage` / `RanksPage` 详情返回是否丢态并记录或一并闭环。
- **验收**：搜索后切「常规」或「COS」→ 点开详情浏览/换件 → 点左上角返回，分区、类型 tab、更多筛选与滚动位置 100% 保留；Web 单测与云端 `ci.yml(web)` 通过。

#### `P6.5-2`：媒体库全链路文件名自然排序（`D-21` #2）
- **依赖**：Phase 6 `DONE`（可与 `P6.5-1` 并行）
- **改动范围**：`server/internal/store/natsort/`（新建纯 Go 包，注册 SQLite 确定性标量函数 `qimeng_natural_sort_key`）、`server/internal/store/store.go`、`server/internal/store/queries/browse.sql`（经云端 `codegen.yml` 重建 `store/db/`）、`server/internal/httpapi/dirs.go`、`server/internal/httpapi/authors.go`、`web/src/lib/maintenance-folder.ts`、`web/src/lib/panel-filters.ts` / Android 筛选面板（按需补齐「文件名」排序档位）、`docs/domain/filtering.md`、`docs/api/browse.md`
- **核心任务**：实现纯 Go 数字自然序归一化键与比较器（`朱诺 2.jpg < 朱诺 10.jpg`、ASCII 大小写不敏感、原始名确定 tie-break，零 Schema Migration，与 Keyset 游标分页 `(sort_key, asset_id)` 严丝合缝）；同步改造 `GET /api/v1/assets?sort=name`、目录树 `GET /api/v1/dirs`、作者作品清单与前端目录预览；补齐含 `1/2/10/100`、前导零 `01/1`、组图页 `(2)/(10)`、中英混合与大小写边界矩阵单测及分页不漏行/不重复回归测试。

#### `P6.5-3`：Web 与 Go 服务端纯内网原图零改动务实提速（`D-22`）
- **依赖**：Phase 6 `DONE`（可与 `P6.5-4a` 并行）
- **改动范围**：`web/src/pages/AssetDetailPage.tsx`、`web/src/components/media/`、`web/src/lib/sse.ts`、`server/internal/httpapi/assets_media_url.go`、`server/internal/httpapi/media.go`、`server/internal/scanner/`（评估温和接入 `bgbudget`）、`deploy/`（补 Linux/NAS `tcp_slow_start_after_idle = 0`）；同步 `docs/GUIDE_UI.md`、`docs/OBSERVABILITY.md`、`docs/SECURITY.md`
- **核心任务**：按 `D-22` 严格落地高 ROI 项：① Web 卡片 `pointerdown` 详情预取 + 详情页方向感知 `N+1`/`N-1` 受控预载与原生 `img.decode()` 预解码（跳过视频与 >30 MB 巨图、切走即 `AbortController` 取消、**PC/Web 端不做 `1024px` 缩略图垫底**）；② Web 多标签页 `BroadcastChannel` 共享单条 SSE 释放 HTTP/1.1 槽位；③ 原图直链 URL 附 `v=content_version` 防无损替换同窗脏缓存（严守 `ADR-0027` `Cache-Control: private, max-age=<ttl>`）；④ 优化 `media.go` 缩略图命中热路径避免双重全量读盘（单次读出校验 ETag 并写出，不跳过 `ADR-0040` 原件复核）；⑤ 评估 `scanner` 后台温和接入 `bgbudget` 与补充 Linux/NAS TCP 调优说明。严守不做 JS 3 槽队列、Worker `ImageBitmap` LRU、AIMD、SSE 反压协议与本地自签 CA。

#### `P6.5-4a`：Android 智能自适应调度底座、高频风暴根治与 `OBS-1` 刷新门修正（`D-23` #3/#5）
- **依赖**：Phase 6 `DONE`（零新增三方依赖，可与 `P6.5-3` 并行）
- **改动范围**：`android/core/data/prefetch/`（新建 `SchedulingSignals` / EWMA 带宽估算器 / 内存水位与交互态状态机 / 四级抢占协调器、`ThumbnailPrefetcher.kt`）、`android/core/data/events/`（前台协程防抖合并 drain、`EventSyncScheduler.kt`、`ServerEventConsumer.kt`、清理遗留 `DeviceApplyWorker` 孤儿任务）、`android/core/data/repository/`（`SdkDetailRepository.kt`、`MediaDetailFastCache.kt`、`LikeMutationTracker.kt`）、`android/core/ui/component/QimengMediaGrid.kt`、`android/feature/detail/`（`DetailViewModel.kt`、`ProgressThrottlePolicy.kt`）、`android/feature/all/AlbumViewModel.kt`、`android/feature/home/`、`android/README.md`
- **核心任务**：
  1. 搭建 **`SchedulingSignals`（EWMA 实测带宽 + Native/`onTrimMemory` 内存水位 + 交互态）与四级抢占通道 `Lane P0`–`P3`**，替换静态 `WIFI_OR_LAN` 二值并发判断；
  2. **根治网格滚动空解码风暴（根因 #1）**：`QimengMediaGrid` 邻位预热必先经 `PrefetchDiskProbe` 短路已落盘条目、仅对未落盘项低并发落盘（严禁无 target 空解码）；高速 Fling 自动激活 `QimengThumbnail(paused = true)` 暂缓新请求；
  3. **根治 SQLite / WorkManager 调度风暴（根因 #6）**：浏览打点保持先落 `qimeng_events.db` 防丢，前台由单协程 3~5s 防抖合并后直接批量 drain（离场/退后台 flush），WorkManager 仅在失败离线/进程重启/15m 周期兜底，启动时一次性清理历史 `qm-device-apply` 孤儿任务；
  4. **消除冗余元数据请求（根因 #7/#8/#9）**：详情主加载改 SWR（命中 60s `MediaDetailFastCache` 瞬开舞台、后台静默刷新）；`ProgressThrottlePolicy` 对相同进度去重，`PUT /progress` 仅原地更新缓存进度不清整条快照；移除已退役的 `GET /timeline-tags`；`AlbumViewModel.loadFacets()` 按相同 `FacetsQuery` 去重合并（8 次→1 次）；`ThumbnailPrefetcher` 冷启动延迟 3~5s 待首屏空闲再跑，遇 `P0`/视频播放自动挂起；
  5. **顺手闭环 `OBS-1`（§7.2）**：`ServerEventConsumer` 解析 `library.changed` 的 `metadataOnly` 字段，`MetadataOnly` 与 SSE 重连不再误触首页返回刷新。
- **验收**：单测覆盖 EWMA 带宽分档、网格 `PrefetchDiskProbe` 短路、事件防抖合并、SWR 缓存、`facets` 去重与 `OBS-1` 刷新门矩阵；真机回归滚动 `0` 次已落盘空解码、90s SQLite 查询降 `>95%`、视频返回首页不误刷。

#### `P6.5-4b`：Android 原图零让步 1:1 像素无损渲染管线与去除缩略图占位（`D-23` #1/#2/#6）
- **依赖**：`P6.5-4a`（可与 `P6.5-4c` 错峰并行，注意均涉及 `feature/detail` 边界隔离）
- **改动范围**：`android/core/data/di/CoilModule.kt`、`android/core/data/coil/`（原图下载进度回调与本地文件读取支持）、`android/feature/detail/`（`ZoomableOriginalImage.kt`、`DetailScreen.kt`、`DetailPreloadPolicy.kt`、`StatusBarLuminance.kt`、`image/ZoomImageView.kt` 或受控分块瓦片渲染层）、`android/README.md`、`docs/GUIDE_UI.md`
- **核心任务**：
  1. **修复 Coil 3 默认 `4096` 静默缩图（根因 #12）**：原图请求显式配置 `.maxBitmapSize(Size.ORIGINAL)`；
  2. **消灭 CPU+GPU 双份 120 MB 内存（根因 #2）**：将 `StatusBarLuminance` 顶部 `48×16` 取色解耦至已缓存缩略图（或极小降采样副本），使 `≤ 4096px` 静态原图全部改回 **`allowHardware(true)`** 硬件位图直出 GPU；
  3. **超大图 1:1 像素无损分块瓦片渲染（根因 #3）**：对 `> 4096px` 静态原图（JPEG/PNG/WebP/HEIC），先落本地原图盘（`OFF` 档走单页即用即删临时文件），由 `BitmapRegionDecoder` 先快速解出屏幕适配底图、缩放任意倍率按视口动态解码 `inSampleSize = 1` 原始像素瓦片（每块 `≤ 1024px`，全程 120 Hz GPU 硬件加速、稳控 30~50 MB RAM）；动图保持 `AnimatedImageDecoder`；
  4. **去除详情页 `1024px` 缩略图占位（用户 2026-12-11 拍板）**：详情进入原图未就绪时不再显示糊缩略图；`< 150 ms` 就绪零提示直出真原图，仅耗时 **`> 150 ms`** 时居中展示轻量**真实下载/解码百分比进度环（`原图加载中 XX%`）**；
  5. **智能邻位预热与内存封顶**：`Lane P1` 按 `estimatedSec = sizeBytes / ewmaBytesPerSec` 动态决定“预热内存/底图”或“仅落原图盘不占 RAM”；`MemoryCache` 按物理 RAM 合理封顶（如 Strong ≤ 96~128 MB，告别 `768 MB × 30% = 230 MB`）并接入 `onTrimMemory` 分级修剪；保留 `P5-6` 双池磁盘缓存设置。
- **验收**：单测覆盖分流路由（`≤4096` 硬件位图 / `>4096` 瓦片 / 动图）、`>150 ms` 进度环门控、动态预热决策与 `MemoryCache` 封顶；真机实测 55~63 MB 原图放大呈现真 1:1 原始像素、峰值 PSS 稳控 `220~340 MB`、LMK `0` 触发。

#### `P6.5-4c`：Android 视频单实例复用池 + 共享 `OkHttpDataSource` + 字节封顶自适应缓冲（`D-23` #4）
- **依赖**：`P6.5-4a`
- **改动范围**：`android/feature/detail/VideoStage.kt`、`android/feature/detail/video/{VideoPlayerState.kt,BiliPlayerView.kt}`、`android/feature/detail/VideoFullScreenOverlay.kt`、`android/core/network/`（复用/派生视频流 `OkHttpClient`）、`android/README.md`
- **核心任务**：
  1. **海报态零 `ExoPlayer` 实例 + 全局单实例复用池（根因 #4）**：浏览视频海报与快滑划过时绝不新建 `ExoPlayer`；点播时从全局单实例复用池借用，切视频只执行 `stop + clearMediaItems + setMediaItem`（不冷销毁/重建 `MediaCodec`），退出详情闲置超时或 `onTrimMemory` 时释放；
  2. **接入共享 `OkHttpDataSource`（根因 #5）**：替换 Media3 默认 `HttpURLConnection`，共享连接池并实时向 `SchedulingSignals` EWMA 汇报吞吐；
  3. **字节封顶自适应 `LoadControl`（根因 #11）**：强制配置 **`setTargetBufferBytes` 硬顶（24~32 MB）** 与自适应缓冲窗——5 GHz 下保持轻量 `10~15s` 且 `≤ 24~32 MB` 避免 90 秒狂拉 1.93 GB 与切视频倒掉 115 MB Java LOS 垃圾；2.4 GHz/弱网探测到重缓冲后自动抬高本次会话缓冲门槛消除频繁抽搐。
- **验收**：单测覆盖复用池借还/闲置释放、自适应缓冲窗升降档与字节上限配置；真机回归快滑视频海报 `0` 个 `ExoPlayer` 建毁、5 GHz 同场景无效流量降 `65%~80%`、单视频堆抖动 `≤ 32 MB`。

---

### Phase 7：服务端包结构务实收口、终版同步与可选打包评估（分支 `refactor/phase-7-package-cleanup`）

#### `P7-1`：服务端包结构整理与残余编排下沉
- **前置条件**：Phase 1–6.5 全部合并且 `master` 云端 CI 连续全绿；**本阶段严禁夹带未授权的功能、协议或 Schema 变更**。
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
   ↓ 更新 §2 状态为 IN_PROGRESS，按任务属性选择编排模式（Orchestrator/Subagent/boost/swarm）与模型（Neon 高 / HY 极高）
派发执行子代理（注入 Brief 三要素：负责边界/禁碰边界/验收标准；写代码用 workspace:"share"；严禁写 token 上限，过宽直接拆新子代理）
   ↓ 接收回执并核验提交已落盘共享分支（跨领域/达复用上限时，先确认落盘再 kill 轮换）
主代理复核 diff/红线/裁决 → 合入特性分支（每 2–4 个 Worker 配 1 名跨模型只读 @verifier 错峰并行审查）
   ↓
[若改了 OpenAPI 或 SQL] 同阶段/同批尽量合批推分支触发单次云端 codegen.yml → 下载并提交 api/sdk.lock 与 store/db
   ↓
本地轻量静态检查（gofmt / check_docs.py / check_privacy.py / check_migrations.py / 内存 sqlite3 迁移校验）
   ↓
推送特性分支 / 开 PR → 同阶段尽量合批触发并盯云端 ci.yml + docs.yml + security.yml (+ ai-api-pilot.yml) 全绿
   ↓
独立只读审查子代理（verifier，workspace:"inherit"，按 AGENTS.md Review guidelines）终审 → 修复发现并重跑受影响云端 CI
   ↓
更新本文件 §2（记录已验证 SHA 与 CI Run URL）→ Phase 完结时向用户汇报并请示合并（跨 Phase 轮换 verifier）
```

### 5.2 子代理标准派发提示词模板（执行类）

主代理派发写代码子代理时，固定注入以下 **Brief 三要素（负责文件/模块边界、禁碰边界、完成验收标准）** 与前置探路上下文；**严禁写入“严格控上下文 / 目标 <XXXk tokens”或“禁止通读必要调用链”等人为限额**（单卡过宽时直接按文件/子模块拆开派给新子代理）：

```markdown
【任务卡】<模块 ID：如 P6-2> —— <模块名称>
【模型与工作区】模型：<Neon 高（Gemini 4 Neon，高思考强度）/ HY 极高（Gemini 4 Hydrogen，极高思考强度）>；工作区：workspace:"share"；分支：<基于当前 HEAD 新建分支>；复用边界：<仅承接本卡 / 接续同子系统第 N 张卡（≤2–3 中长或 ≤4 短任务）；严禁私自降档用户锁定的思考强度>。
【权威参考】先按需读取 docs/REFACTOR_RUNBOOK.md 的 §3 相关裁决（<D-xx>）与 §4 本卡规格，以及 AGENTS.md 路由命中的专题文档；协同红线遵守 AI_README_FIRST.md「多代理协同与子代理规范」（不设人为上下文/Token 限额，按需通读必要调用链）。
【前置探路结论】
- 精确路径/既有入口：<列出已定位的文件路径、核心函数/结构体/SQL 查询名与 ADR 编号>
- 关键约束与反例：<列出不可绕过的边界或既有调用契约，避免盲搜全仓>
【负责文件/模块边界】<显式列出允许改动的目录/文件与职责边界>
【禁碰边界】8420 真库、emulator-5554、历史迁移 0001-<最新已锁定编号>、手改生成物、本卡外的无关重构、主工作区或工作区中与本卡无关的未提交改动；严禁输出英文思考强度内部代号。
【完成验收标准与确定性闭环】
1. 不在本地运行重型编译/全量单测/打包（构建与单测全部交由云端 GitHub Actions）；仅做源码修改、单测编写、文档同步与轻量确定性校验（gofmt / py_compile / 内存 sqlite3 迁移校验 / python -X utf8 tools/check_docs.py / check_privacy.py / check_migrations.py）。
2. 提交一律使用显式路径 `git add <files>`，严禁 `git add -A`；先确保提交已落盘目标分支再汇报，勿提前清理任何非本卡文件。
【回执要求】完成后 `@coordinator [done]` 并按以下格式汇报：
1. 已落盘分支名与 commit SHA（供主代理核验后再决定复用或 kill）；
2. 修改/新增/删除文件清单；
3. 涉及的 D-xx 裁决与验收标准逐条自检结果；
4. 是否修改了 api/openapi.yaml 或 SQL（是否需要主代理合批触发云端 codegen.yml）；
5. 已同步的权威文档及原因（按 tools/check_docs.py IMPACT_RULES）；
6. 遗留风险、未覆盖边界或需要主代理特别复核的位置。
```

### 5.3 换班 / 额度耗尽前的应急交接动作

当主代理察觉上下文过长（可先在里程碑后用 `/compact <重点>` 压缩）、额度接近上限或用户要求暂停换 AI 时，**必须在结束当前回合前完成以下 4 步**：
1. **先核验落盘再退役**：核对所有在途子代理状态与提交结果，**切勿在分支或提交未核验落盘前 `kill` `share` worktree**（`kill` 会永久销毁独立工作区）；未完成部分记清所在分支/worktree 与断点（注意：撞额度暂停的 Worker 不会在额度刷新后自动重启，需新会话显式 `@mention`/私聊或原地切模唤醒）；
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
- ❌ 不推翻已落库的历史数据库迁移（`0001`–`0028` 及后续已合入迁移）与已迁入的个人历史浏览/收藏数据

---

## 7. 稳定性与可观测性专项（2026-12-07 用户现场反馈，`OBS-1`～`OBS-5`）

> **定位**：本节独立于 Phase 6/7 的验收顺序，记录 2026-12-07 Phase 5 装机后的 Android 现场问题、日志取证缺口与修复任务。建议从最新 `master`（Phase 6 合并后）切 `hotfix/obs-20261207` 执行，不夹带 Phase 6 功能改动；所有结论必须有同一 head 的运行证据，不以旧包、旧 head 或猜测替代。

### 7.1 现场基线与已确认事实

- **装机基线**：PC `qimeng-server 0.2.3 / fe7afaae / schema 28`；Android `0.2.3 / versionCode 38`（真机 NX721J，序列号不入库）；升级前真库冷备 `qimeng-data/backups/qimeng-pre-upgrade-phase5-20261207.db`，当前 `schema_migrations=(28,0)`，`/readyz` 正常。
- **后端日志事实**：
  - `server/console.log` 只记录到 2026-12-07 17:05:06；当前 `nobrowser` 进程日志只写可见控制台，未落盘，运行期问题无法回查。
  - 唯一 ERROR：17:05:06 `Dirty database version 28. Fix and force version.`；[`server/cmd/qimeng/main.go`](../server/cmd/qimeng/main.go) 迁移失败会 `os.Exit(1)`。当前库已 clean 28 且服务健康，判断为升级当刻重复/并发启动同一 DataDir 的启动期竞争，不是运行时视频错误。
  - 可读控制台最后约 31 行只有退役 AI scope WARN；没有视频流、panic、超时或连接中断 ERROR。
  - `kv_settings.client_logs` 环形缓冲 200 条全部是 Web `Image load failed: g92: HTTP 404`，没有 Android 视频/卡死记录。
  - 服务端未设置全局 `ReadTimeout`/`WriteTimeout`（[`server/cmd/qimeng/main.go`](../server/cmd/qimeng/main.go) 的注释明确避免掐断大文件传输），SSE 仅单帧写截止 15s；不存在“固定超时掐断长视频流”的后端配置。
- **当前结论**：
  - 问题 2「返回首页触发刷新」已定位到客户端刷新门，有代码证据（§7.2）。
  - 问题 1「频繁看视频不定时卡死」后端无证据；当前 adb 未连接设备，缺 logcat/ANR，不能下结论（§7.4）。
  - 截图两条 WARN 是退役 scope 兼容路径，不是残留代码；重启 Go 不会消失，需清理存量 `ai_clients` 数据（`OBS-5`）。

### 7.2 已确认根因：返回首页刷新

沿用代码事实：

1. [`HomeScreen.kt`](../android/feature/home/src/main/java/media/qimeng/app/feature/home/HomeScreen.kt) 注册 `LifecycleEventEffect(ON_RESUME) { viewModel.onHomeResumed() }`；从视频详情返回首页必触发 `ON_RESUME`。
2. `HomeViewModel.onHomeResumed()` 用 `LikeMutationTracker.isListFetchFresh()` 做跳过门：
   - 距上次成功列表拉取超过 **5 分钟**（[`LikeMutationTracker.kt`](../android/core/data/src/main/java/media/qimeng/app/core/data/repository/LikeMutationTracker.kt) 的 `STALE_AFTER_MS = 5 * 60 * 1000`）→ 判为陈旧，重拉；
   - `like.changed` / `library.changed` 计数较上次拉取采样增长 → 判为陈旧，重拉。
3. [`ServerEventConsumer.kt`](../android/core/data/src/main/java/media/qimeng/app/core/data/events/ServerEventConsumer.kt) 对每一条 `library.changed` 都直接 bump 计数，**不解析事件 payload**。
4. 服务端 [`thumbnailwarmup/service.go`](../server/internal/thumbnailwarmup/service.go) 会在补齐图片尺寸/元数据后发布 `library.changed`，并带 `MetadataOnly: true`；客户端把这个“只改元数据”的事件也当成资产集合变化。
5. `DataFreshnessSignal.onStreamOpened()` 在每次 SSE 重连成功时把三个计数一起 +1；看视频期间网络抖动导致 SSE 断线重连，返回首页也会刷新。

**因此“看视频返回首页刷新”的具体触发条件是：看视频超过 5 分钟（TTL 过期），或后台缩略图/元数据补算发布 `MetadataOnly` 的 `library.changed`，或 SSE 中途重连。** 不是后端异常，是刷新门按当前口径放行了一次重拉。

### 7.3 任务卡

| 模块 ID | 优先级 | 任务 | 依赖 | 状态 |
|---|---|---|---|---|
| `OBS-1` | P1 | Android 首页返回刷新门修正：区分 `MetadataOnly` 与资产集合变化，视频返回不误刷，跨端点赞/资产变更仍需刷新（已随 `P6.5-4a`/`4c` 在 [PR #86](https://github.com/Surtr42u/qimeng-media/pull/86) 合入 `master@e507b707` 且云端包就绪，待装机真机回归） | Phase 6 合并后的 `master` | `DONE` |
| `OBS-2` | P1 | Android 视频卡死复现、取证与根因修复（logcat/ANR/dropbox/播放器状态），后端日志同步补齐 | `OBS-3` 至少先具备客户端上报 | `TODO` |
| `OBS-3` | P1 | Android 客户端错误/ANR/非致命日志本地上报、服务端留存与 AI 可读查询 | 无 | `TODO` |
| `OBS-4` | P1 | Go 服务端结构化日志落盘 + 运行内核数据暴露（goroutine/heap/GC/CPU/磁盘/DB-WAL/SSE/队列/bgbudget）与 AI 只读诊断工具 | 无 | `TODO` |
| `OBS-5` | P2 | 退役 AI scope 存量清理（数据层）：幂等剥离/撤销旧 `ai_clients` scope，保留兼容 WARN 与 fail-closed | 无 | `TODO` |

#### `OBS-1`：首页返回刷新门修正
- **改动范围**：`android/core/data/events/`、`android/core/data/repository/LikeMutationTracker.kt`、`android/feature/home/`、对应单测。
- **核心任务**：SSE 事件解析区分 `library.changed` 的 `metadataOnly`；元数据-only 事件不 bump 列表失效计数（或单独计数）；`onStreamOpened` 的重连补偿不得无条件让首页在纯视频返回时刷新；5 分钟 TTL 仅作为断线兜底，不与“返回详情”绑定。保留跨端点赞、收藏、资产增删改的刷新能力。
- **验收**：单测覆盖“纯视频返回不刷新”“metadata-only 不刷新”“资产增删/点赞仍刷新”“SSE 重连不误刷”“超过 TTL 的兜底行为”；真机回归连续看视频返回首页无自动刷新。

#### `OBS-2`：视频卡死取证与修复
- **改动范围**：`android/feature/detail/`（`VideoStage`/`BiliPlayerView`/全屏覆盖层）、`android/core/data/diagnostics/`、必要时服务端媒体流与 `bgbudget` 诊断字段。
- **核心任务**：在真机复现卡死，抓取 `logcat`、`dumpsys dropbox`、`dumpsys meminfo`、`dumpsys activity processes`、播放器状态（ExoPlayer state/buffer/decoder/surface 交接/全屏切换）；补充客户端面包屑（播放状态、surface attach/detach、缓冲、首帧、全屏、主线程卡顿）；后端同步记录流请求与错误。**根因未证实前不得改播放器行为或宣称已修复。**
- **验收**：给出可复现步骤、卡死时刻的客户端/服务端证据、根因定位、修复后同场景回归；不新增 ANR/崩溃。

#### `OBS-3`：Android 错误上报与日志留存
- **改动范围**：`android/core/data/diagnostics/ClientLogRecorder.kt`、Android 网络层、`server/internal/httpapi/clientlogs.go`、`api/openapi.yaml`（如新增查询参数/字段）、`docs/api/`、`tools/ai_maintenance/`（AI 只读查询）。
- **核心任务**：本地环形缓冲持久化（崩溃/ANR/非致命异常/播放器错误/网络错误），附构建版本、revision、设备型号/API、网络类型、页面、播放器状态；批量重试上传到现有 `POST /api/v1/client-logs`；服务端扩大保留容量/按时间与级别过滤；新增 AI 只读查询工具；严格脱敏 token、Cookie、Authorization、真实路径、设备序列号；有界大小与速率限制。
- **验收**：断网/重启后日志不丢；重复上报幂等；敏感字段零泄露；AI 能按时间/级别/页面/设备读取最近日志；旧 Web 上报不回归。

#### `OBS-4`：服务端日志落盘与运行内核数据暴露
- **改动范围**：`server/internal/`（日志/诊断）、`server/cmd/qimeng/`、`server/console.log` 启动器、`api/openapi.yaml`、`docs/OBSERVABILITY.md`、`docs/SECURITY.md`、`tools/ai_maintenance/`。
- **核心任务**：`nobrowser`/`console` 模式将结构化 JSON 日志落盘到 `server/logs/`（按日/大小轮转，保留上限）；新增受控只读诊断接口（如 `GET /api/v1/system/logs` 与扩展 `system-status`），返回 goroutine 数、heap/GC、CPU/磁盘、DB/WAL 大小、SSE 连接数、扫描/缩略图/SHA-256/pHash 队列与 `bgbudget` 状态、慢请求与错误摘要；AI 侧提供 `system.diagnose`/日志查询工具，read scope、时间窗/条数/字段白名单、全量脱敏。
- **验收**：运行期日志可回查；卡死/慢请求能定位到时间点与请求 ID；AI 工具输出有界且无密钥/真实路径；`docs.yml`/`security.yml` 不回归。

#### `OBS-5`：退役 AI scope 存量清理
- **现状**：[`server/internal/aiauth/scope.go`](../server/internal/aiauth/scope.go) 的 `retiredScopes` 是 D-01/D-02 的**兼容必需代码**，不是残留；只要 `ai_clients.scopes_json` 还含 `device.apply`/`backup.restore`/`maintenance.*`，每次加载都会 WARN。重启 Go 不会清除。
- **核心任务**：提供幂等清理路径（管理 CLI 或受控端点）剥离退役 scope，保留其余有效 scope；纯退役 scope 的客户端按显式撤销/重新签发处理；保留未知 scope 的 fail-closed；不自动删除有效客户端，删除/撤销需用户确认。
- **验收**：清理后正常客户端不再出现退役 scope WARN；仅含退役 scope 的客户端按明确策略处理；新签发仍拒绝退役 scope；`aiauth` 回归测试全绿。

### 7.4 复现与取证步骤（用户现场执行）

**问题 2（返回首页刷新）**
1. 打开 App 首页，记录当前列表加载时间；进入任一视频详情，连续播放 ≥5 分钟（或让服务端同时进行缩略图/元数据补算）。
2. 返回首页，观察是否自动刷新/重拉；重复多次，记录每次间隔。
3. 取证：`adb -s <真机序列号> logcat -v time -s SSE HomeVM qimeng`；服务端控制台/落盘日志；数据库 `kv_settings.client_logs`；必要时看 `library.changed` 事件计数。

**问题 1（视频卡死）**
1. 手机 USB 连接并授权 adb（禁止 `emulator-5554`）；`adb -s <真机序列号> logcat -c` 清缓冲。
2. 打开 App，连续播放多个视频，交替全屏/退出/返回，直到卡死；记录视频 ID、时间点、是否全屏、网络类型。
3. 卡死后立刻执行：
   - `adb -s <真机序列号> logcat -d -v time > logcat.txt`
   - `adb -s <真机序列号> shell dumpsys dropbox --print data_app_anr`
   - `adb -s <真机序列号> shell dumpsys dropbox --print data_app_crash`
   - `adb -s <真机序列号> shell dumpsys meminfo media.qimeng.app`
   - `adb -s <真机序列号> shell dumpsys activity processes | grep -i qimeng`
4. 服务端同步取证：控制台/`server/logs`、`/api/v1/system/logs`（`OBS-4` 落地后）、`/metrics`（管理员会话）、DB/WAL 大小与磁盘占用。
5. **设备未连接或未复现时只记录“未取得证据”，不得推断根因。**

**截图 WARN（退役 scope）**
1. 任意 AI 客户端加载/调用时出现；核对 `ai_clients.scopes_json` 是否含退役 scope。
2. 重启 Go 不会消失；执行 `OBS-5` 清理后才停止。

### 7.5 收尾要求（明确写入交付）

`OBS-1`～`OBS-5` 收口时必须同时写清：

1. **情况**：哪些问题已确认、哪些未确认；对应证据（时间、SHA、日志片段/文件、设备/服务端状态），不得用旧包或旧 head 冒充当前结果。
2. **内容**：改了哪些文件/协议/迁移；是否触发 `codegen.yml` 与 `api/sdk.lock`；是否新增 migration（只增不改）；是否影响 Web/Android/桌面。
3. **复现**：问题 1/2 的精确步骤、前置条件（真机序列号用占位符，不入库）、预期现象与实际现象。
4. **报错与日志**：复现后客户端/服务端关键日志原文（脱敏）、时间窗、请求 ID、ANR/崩溃栈；没有证据就明确写“未取得”。
5. **验证**：同一 head 的 `ci.yml`/`docs.yml`/`security.yml`/`ai-api-pilot.yml` 结果、真机回归结论、未覆盖边界；不得把“已实现”写成“已验证/已安装”。
6. **权限与边界**：不向 8420 写测试数据、不触碰 `emulator-5554`、不在日志中输出 token/密钥/真实路径/设备序列号。

### 7.6 2026-12-07 现场取证摘要（详录已归档）

> 完整原始取证详录（含 5 次 Surface 销毁/重建时间戳、设备内存/温度/LMK 读数、服务端 `/healthz`/`DB`/进程数据与忽略目录文件清单）已归档至 [`docs/history/PERF-AUDIT-20261207-20261211.md`](history/PERF-AUDIT-20261207-20261211.md#76-2026-12-07-现场取证结果参考不构成根因结论)。

- **核心结论（`master@fe7afaae` 真机 `NX721J` 实测）**：切换视频黑屏（最长 `9.72s` 空窗）由客户端 `SurfaceView`/`VideoStage`/`ExoPlayer` 冷建毁叠加引起，**无** Go 后端视频流错误、`PlaybackException`、ANR 或 Crash；App 峰值 RSS `386 MB`、系统曾记录 LMK 内存压缩但未杀进程；`OBS-2` 卡死未复现，仍待前台按 §7.4 补取 ANR 证据。

### 7.7 2026-12-11 双频（2.4 GHz / 5 GHz）真机调度深潜实证与 12 条根因闭环

> 完整双频对比基线表与 12 条源码级根因详录（真机 `NX721J` 2.4 GHz `130 Mbps` vs 5 GHz `866 Mbps`，`0 ANR / 0 Crash`，全脱敏）已归档至 [`docs/history/PERF-AUDIT-20261207-20261211.md`](history/PERF-AUDIT-20261207-20261211.md#77-2026-12-11-双频24-ghz--5-ghz真机调度深潜实证与-12-条根因闭环)。

- **核心实测瓶颈**：① 5 GHz 52~63 MB 原图耗时 `1.17~1.40s` 中 **~80%（~1.0s）耗在本地整图 CPU 软解**，且 100% 被 Coil 3.6.2 默认 `maxBitmapSize=4096` 静默缩图；② 无提示 `1024px` 占位致 3 次在原图到达前误划走；③ 视频无 `targetBufferBytes` 硬顶，5 GHz 90s 狂拉 `1,933 MiB`、单视频切走丢弃 `71~115 MB` LOS 堆垃圾，叠加 `768 MB×30%` 内存池与双份拷贝共触发多次 LMK；④ 与带宽无关的网格空解码（`196~256 HWUI/s`）、打点 SQLite/Worker 风暴（`2,378~3,945` 次）、`facets` 8 连发与冷启抢跑。
- **12 条根因任务卡归属**：
  - `P6.5-4a`：#1 网格无 `PrefetchDiskProbe` 空解码与 `paused=false`、#6 打点每事件唤起 WorkManager + 孤儿 `DeviceApplyWorker`、#7 详情绕过 60s 缓存/`PUT /progress` 双发自毁/死接口 `timeline-tags`、#8 `AlbumViewModel.loadFacets()` 8 连发、#9 冷启 0ms 盘扫抢跑（顺带闭环 §7.2 `OBS-1`）；
  - `P6.5-4b`：#2 `StatusBarLuminance` 耦合迫使原图全量软解致 CPU+GPU 双份 120 MB、#3 超大图整图 CPU 解码 ~1s 与 insets 抖动、#12 Coil 3 默认 4096 静默缩图与无提示缩略图占位；
  - `P6.5-4c`：#4 海报态建毁 `ExoPlayer`（46s 8 次）、#5 未接共享 `OkHttpDataSource` 与写死 `LoadControl`、#11 缺 `setTargetBufferBytes` 狂吸 1.93 GB / 115 MB LOS；
  - `P6-1`（P2-1）+ `P6.5-3`：#10 服务端 `media.go` 缩略图缓存命中双读盘与误唤醒 `phashBackfill.Notify()`。
- **落地后预期量化验收目标（对标 `P6.5-4` 回归）**：`>4096px` 原图 **100% 真 1:1 原始像素无损呈现**、去缩略图占位改 `>150 ms` 真实百分比进度环；5 GHz 1~15 MB 原图 `50~180 ms`（预热 `0~30 ms`）、55~63 MB 巨图 JPEG/WebP 冷开 `250~500 ms`（PNG `550~950 ms`，预热 `0~50 ms`）；峰值 PSS `686 MB → 220~340 MB`（LMK `0 次`）；已落盘空解码归 `0`、SQLite 查询降 `95%~98%`、5 GHz 无效视频流量降 `65%~80%`（堆封顶 `24~32 MB`）、冗余元数据请求降 `60%~85%`。
