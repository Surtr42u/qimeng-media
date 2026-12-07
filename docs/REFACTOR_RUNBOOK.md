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
| **当前阶段** | **Phase 5（PR #81）已全绿合入 `master@fe7afaae`；Phase 6 `P6-1` 源码、OpenAPI 与 `codegen` 产物回收完成（`5e8e0b0d`），按用户要求在 `P6-1` 收尾后暂停等待加额度与新模型接棒 `P6-2`** |
| **当前活跃分支 / PR** | `refactor/phase-6-perceptual-hash`（当前基线 `5e8e0b0d`，含本次文档对齐分支 `p6/docs-align`；Phase 5 [PR #81](https://github.com/Surtr42u/qimeng-media/pull/81) 已合入 `master` 并完成旧分支清理） |
| **最近一次 `master` 绿灯基线** | **`fe7afaae`**（PR #81 合并后 `master` CI 全绿：`ci.yml` `47763376396`、`docs.yml` `47763376509`、`security.yml` `47763376391`；PR 终推 `dc2dbb1f` 17/17 全绿；`master` schema `0028`，当前 Phase 6 分支已演进至 `0029`） |
| **当前并行执行模块** | `P6-1` 源码与生成产物回收完成（`3c418c92`、`47184fde`、`5e8e0b0d`）；`P6-1-docs`（`p6/docs-align`，Gemini 4 Hydrogen，极高思考强度）完成官方文档经验沉淀与断点对齐；`P6-2` 尚未开始 |
| **当前已占用的最新 Migration** | `0029_asset_perceptual_hash`（已在 `P6-1` `3c418c92` 完成本地 `0001`–`0029` `UP→DOWN→RE-UP` 与 `check_migrations.py` 校验，待 `P6-1` 全量云端 CI 验收；下一可用编号：**`0030`**） |
| **下一跳动作 / 换班接手点** | 待用户加额度及新模型上线后：① 核验 Draft PR（`refactor/phase-6-perceptual-hash`）全量 `ci.yml`/`docs.yml`/`security.yml` 门禁结果并派发独立只读 `@verifier` 审查 `P6-1` → ② 启动 **`P6-2`**（Web `/app/maintenance/duplicates`「相似图候选」标签页 + MCP `duplicate.manage(action="similar")` + Phase 6 终审收口）；Phase 5/6 均未装机 8420 PC / 手机真机 / 未来 NAS |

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
| `P5-1` | Phase 5 | Migration `0028`：出处/角色真相化（`source_origin` + `asset_characters` 无 `RENAME` 重建与复合主键/FTS/`VIEW asset_search_text`/覆盖索引 EXPLAIN 断言）+ `libraries.allowed_media_types` | Phase 4 `DONE` | `G5-A` | `DONE` | `master` ([PR #81](https://github.com/Surtr42u/qimeng-media/pull/81)) | `c11c61fb` / `642b11a7` / `44fbce04` / `dc2dbb1f` / `fe7afaae` | `codegen` `47623851405` ✓ / PR #81 `dc2dbb1f` 17/17 ✓（`ci` [`47759502314`](https://github.com/Surtr42u/qimeng-media/actions/runs/47759502314) 7/7、`docs` [`47759502342`](https://github.com/Surtr42u/qimeng-media/actions/runs/47759502342) 2/2、`security` [`47759502298`](https://github.com/Surtr42u/qimeng-media/actions/runs/47759502298) 7/7、`ai-api-pilot` [`47759502312`](https://github.com/Surtr42u/qimeng-media/actions/runs/47759502312) 1/1）/ `master@fe7afaae` ✓（`47763376396`/`47763376509`/`47763376391`） | 已合入 `master@fe7afaae`；无 `RENAME` 暂存表重建 + 双复合覆盖索引断言（`D-12`/`D-18`）；未装 8420 PC / 真机 / NAS |
| `P5-2` | Phase 5 | 显式出处/角色标注 API（`PUT /assets/{id}/source-characters`）、重扫/改名防覆盖、词表降级为“兜底+别名归一” | `P5-1` | `G5-B` | `DONE` | `master` ([PR #81](https://github.com/Surtr42u/qimeng-media/pull/81)) | `86315865` / `44fbce04` / `dc2dbb1f` / `fe7afaae` | `codegen` `47623851405` ✓ / PR #81 `dc2dbb1f` 17/17 ✓（`47759502314`/`47759502342`/`47759502298`/`47759502312`）/ `master@fe7afaae` ✓（`47763376396`/`47763376509`/`47763376391`） | 已合入 `master@fe7afaae`；服务端+OpenAPI（双端消歧胶囊见 `P5-5b-web`/`P5-5b-android`）；未装 8420 PC / 真机 / NAS |
| `P5-3a` | Phase 5 | 按 `D-02` 拆除 `maintenance` 外部执行器队列（移除 `server/internal/maintenance/`、HTTP 路由、SQL 与配置）+ `aiauth` 平滑退役旧 scope（`D-01`） | `P5-2` | `G5-C` | `DONE` | `master` ([PR #81](https://github.com/Surtr42u/qimeng-media/pull/81)) | `1404488b` / `dc2dbb1f` / `fe7afaae` | `codegen` `47623851405` ✓ / PR #81 `dc2dbb1f` 17/17 ✓（`47759502314`/`47759502342`/`47759502298`/`47759502312`）/ `master@fe7afaae` ✓（`47763376396`/`47763376509`/`47763376391`） | 已合入 `master@fe7afaae`；`server/` 全阶段净删减 421 行（拆除队列含生成物与测试共删 6,945 行），`0023` 原样保留 |
| `P5-3b` | Phase 5 | `D-18` Go 服务端原语（`allowed_media_types` 魔数拦截与 `suggestedLibraries`、`sequence-gaps`、`batch-organize`、整批 `ingest-local/batch` 一步带初始元数据、收件箱/COS 与作者 `type`/`q`）+ `hashbackfill` 进度 + JSON `gzip` | `P5-3a` | `G5-C` | `DONE` | `master` ([PR #81](https://github.com/Surtr42u/qimeng-media/pull/81)) | `da240c22` / `782c3cf3` / `2c1eefab` / `88053887` / `dc2dbb1f` / `fe7afaae` | `codegen` `47623851405` ✓ / PR #81 `dc2dbb1f` 17/17 ✓（`47759502314`/`47759502342`/`47759502298`/`47759502312`）/ `master@fe7afaae` ✓（`47763376396`/`47763376509`/`47763376391`） | 已合入 `master@fe7afaae`；`p5-fix-r1`（`88053887`）闭环跨库崩溃恢复、`LIBRARY_DISABLED`/跨 `kind` 拦截、TOCTOU、`ingest-local` 校验与 `replace` 白名单 5 项审查缺陷 |
| `P5-3c` | Phase 5 | 作者离线头像缓存写入端点 `PUT /api/v1/authors/{authorId}/profile/avatar`（§21 TUN fake-IP 502 闭环）+ 清理残留 `maintenance.sql.go` 与 `maintenance_test.go` | `P5-3a`, `P5-3b` | `G5-D` | `DONE` | `master` ([PR #81](https://github.com/Surtr42u/qimeng-media/pull/81)) | `dc973e8e` / `f7f8bec8` / `642b11a7` / `dc2dbb1f` / `fe7afaae` | `codegen` `47669692620` ✓ / PR #81 `dc2dbb1f` 17/17 ✓（`47759502314`/`47759502342`/`47759502298`/`47759502312`）/ `master@fe7afaae` ✓（`47763376396`/`47763376509`/`47763376391`） | 已合入 `master@fe7afaae`；魔数 ≤2MiB、`expectedAvatarUrl`/`expectedRevision` 乐观锁、清除残留生成物 934 行 |
| `P5-4a` | Phase 5 | MCP 核心工具面两层漏斗重构（56→19 工具、`tools/list` ~13.6KB / ≤4,500 tokens、一步直执行 + `dryRun` / 3 项高危 `confirm:true`、`env_paths.py` 零硬编码 `QIMENG_*`、`guides.py`、§19/§21 接线） | `P5-3c` | `G5-E` | `DONE` | `master` ([PR #81](https://github.com/Surtr42u/qimeng-media/pull/81)) | `d1691da8` / `dc2dbb1f` / `fe7afaae` | PR #81 `dc2dbb1f` 17/17 ✓（`docs` `47759502342` 484 项纯 Python ✓、`ai-api-pilot` `47759502312` 7 项真实 Go+MCP ✓）/ `master@fe7afaae` ✓ | 已合入 `master@fe7afaae`；版本 `3.0.0`/`4.0.0`/`2026-12-06.1`，去 `unavailable` 噪声，零硬编码 `QIMENG_*` 抽象路径 |
| `P5-4b` | Phase 5 | 11 场景隔离 `guide(scene)` 规则包（`rules.json` 139,965B → 33,965B 缩减 75.7%、11 场景 `sceneGuides` ≤1,221B）+ 原生自包含 `twitter.archive` 引擎（零 ADB）+ `AI_PLATFORM_TASKBOOK.md` §19–§21 脱敏落地 | `P5-4a` | `G5-E` | `DONE` | `master` ([PR #81](https://github.com/Surtr42u/qimeng-media/pull/81)) | `1753edd9` / `dc2dbb1f` / `fe7afaae` | PR #81 `dc2dbb1f` 17/17 ✓（`docs` `47759502342`、`ai-api-pilot` `47759502312`）/ `master@fe7afaae` ✓ | 已合入 `master@fe7afaae`；原生 `twitter.archive` 零 ADB 仅入电脑 COS 库，§20 收敛 `shiguang-bot` 四件套 |
| `P5-4c` | Phase 5 | 19 工具 MCP 测试套件对齐（增 2 / 删 1 / 改 19）、`package.py` 清单更新与 `*.bak-*` 排除、§19–§21 / `twitter.archive` 单测 + 收口修复（`975686be` / `72e95f93`） | `P5-4b` | `G5-E` | `DONE` | `master` ([PR #81](https://github.com/Surtr42u/qimeng-media/pull/81)) | `0676c497` / `975686be` / `72e95f93` / `dc2dbb1f` / `fe7afaae` | PR #81 `dc2dbb1f` 17/17 ✓（`docs` `47759502342` 含 484 项纯 Python ✓、`ai-api-pilot` `47759502312` 含 §19/§21/409 真实 Go 7 项闭环 ✓）/ `master@fe7afaae` ✓ | 已合入 `master@fe7afaae`；`975686be`（4 项联调根因修复 + 链接段 P3 闭环）与 `72e95f93`（非 ASCII `author_id` URL 编码），`p5-verifier` `#45` 复核 `0 P0–P2` |
| `P5-5a` | Phase 5 | Web 6 项体验修复（`D-20` #1–#6：收藏四维筛选胶囊、紧凑复制文件名胶囊、标签/作者纯时间注记去来源词、收藏与历史详情上一件/下一件、图片↔视频统一窗口全屏方案 A） | 无（独立于 `0028`） | `G5-A` | `DONE` | `master` ([PR #81](https://github.com/Surtr42u/qimeng-media/pull/81)) | `e4fd34f0` / `dc2dbb1f` / `fe7afaae` | PR #81 `dc2dbb1f` 17/17 ✓（`ci` `47759502314` `web` ✓、`docs` `47759502342` ✓、`security` `47759502298` ✓）/ `master@fe7afaae` ✓ | 已合入 `master@fe7afaae`；28 文件、`p5-verifier` `0 P0–P2`；未装 8420 PC |
| `P5-5b-web` | Phase 5 | Web 拆除维护任务中心（删 6 文件 + 剥离挂载）+ 状态页 SHA-256 补算进度 + 详情页无损替换 + 上传 `duplicatePolicy` + 跨出处同名角色消歧胶囊（`D-12`） | `P5-3b`, `P5-5a` | `G5-D` | `DONE` | `master` ([PR #81](https://github.com/Surtr42u/qimeng-media/pull/81)) | `2a62b1be` / `dc2dbb1f` / `fe7afaae` | PR #81 `dc2dbb1f` 17/17 ✓（`ci` `47759502314` `web` ✓、`docs` `47759502342` ✓、`security` `47759502298` ✓）/ `master@fe7afaae` ✓ | 已合入 `master@fe7afaae`；35 文件、`p5-verifier` `0 P0–P2`；未装 8420 PC |
| `P5-5b-android` | Phase 5 | Android 跨出处同名角色消歧胶囊（`D-12`）+ Phase 5 Kotlin SDK 签名兼容核查 | `P5-2`, `P5-6` | `G5-D` | `DONE` | `master` ([PR #81](https://github.com/Surtr42u/qimeng-media/pull/81)) | `5dff40d2` / `dc2dbb1f` / `fe7afaae` | PR #81 `dc2dbb1f` 17/17 ✓（`ci` `47759502314` `android` ✓、`docs` `47759502342` ✓、`security` `47759502298` ✓）/ `master@fe7afaae` ✓ | 已合入 `master@fe7afaae`；14 文件、`p5-verifier` `0 P0–P2`；未装真机、未触碰 `emulator-5554` |
| `P5-6` | Phase 5 | Android 原图秒开、双池扩展缓存与内网传输优化（`D-20` #8：瞬时 `1024px` 垫底、静态图硬件位图、双池 LRU、OkHttp 并发与预取让路、Wi-Fi 2 路预载、耗时日志） | Phase 4 `DONE` | `G5-C` | `DONE` | `master` ([PR #81](https://github.com/Surtr42u/qimeng-media/pull/81)) | `daab4454` / `88053887` / `dc2dbb1f` / `fe7afaae` | PR #81 `dc2dbb1f` 17/17 ✓（`ci` `47759502314` `android` ✓、`docs` `47759502342` ✓、`security` `47759502298` ✓）/ `master@fe7afaae` ✓ | 已合入 `master@fe7afaae`；双池隔离 `image_cache_nas`（≤10GB）+ `image_cache_original_nas`（OFF/512MB–4GB），未装真机 |
| `P6-1` | Phase 6 | Migration `0029`：感知哈希（dHash/pHash）基于 `1024px` 缩略图纯 Go 后台补算与视觉相似聚类 API（`GET /duplicates/similar`、`GET /system/phash-backfill`、`SystemStatus.phashBackfill`） | Phase 5 `DONE` | `G6-A` | `CI_PENDING` | `refactor/phase-6-perceptual-hash` | `3c418c92` / `47184fde` / `5e8e0b0d` | `codegen` [`47771575820`](https://github.com/Surtr42u/qimeng-media/actions/runs/47771575820) ✓（已回收 `api/sdk.lock` 与 `store/db/models.go`）；Draft PR 全量 `ci`/`docs`/`security` 进行中 | 已完成代码、OpenAPI 与生成产物回收（`golang.org/x/image v0.48.0`、零原件重解码、零自动删重）；**已暂停待加额度/新模型，待全量 CI 与独立只读审查** |
| `P6-2` | Phase 6 | Web 体检页「相似图候选」标签页（`/app/maintenance/duplicates`）+ MCP `duplicate.manage(action="similar")` 只读审阅联调 + Phase 6 终审收口 | `P6-1` | 串行收口 | `TODO` | — | — | — | 仅人工审阅与引导替换/同指纹合并，严守 `D-13`/`D-19` |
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

### Phase 5：出处/角色真相化 + 词表降级 + AI 工具层与 Go 整理原语重构（[PR #81](https://github.com/Surtr42u/qimeng-media/pull/81)，已全绿合入 `master@fe7afaae`）

> **Phase 5 执行总结（PR #81 已于 `dc2dbb1f` 17/17 全绿合入 `master@fe7afaae`）**：
> - **Wave 1（`b893cf6e` 冻结裁决后双线启动）**：`p5-core`（Gemini 4 Neon，高思考强度）完成 `P5-1`（`c11c61fb`）与 `P5-2` 服务端+OpenAPI（`86315865`）‖ `p5-web-ux`（Gemini 4 Hydrogen，极高思考强度）完成 `P5-5a` Web 6 项 UX `#1–#6`（`e4fd34f0`）。
> - **Wave 1.5（无缝接力）**：`p5-core`（Gemini 4 Neon，高思考强度）完成 `P5-3a`（`1404488b` 拆 `maintenance` 队列）与 `P5-3b`（`da240c22` `D-18` 服务端原语、`782c3cf3`）‖ `p5-android-perf`（Gemini 4 Hydrogen，极高思考强度）完成 `P5-6`（`daab4454` 原图秒开、双池缓存与内网优化）；合批回收云端 `codegen.yml` `47623851405`（`2c1eefab`）。
> - **Wave 2a/2b（小卡并行收尾）**：`p5-avatar-cleanup`（Gemini 4 Neon，高思考强度）完成 `P5-3c`（`dc973e8e` 离线头像端点 + 清理残留 `maintenance.sql.go`，`codegen 47669692620` → `f7f8bec8`）‖ `p5-web-5b`（Gemini 4 Hydrogen，极高思考强度）完成 `P5-5b-web`（`2a62b1be`）；`p5-android-5b`（Gemini 4 Hydrogen，极高思考强度）完成 `P5-5b-android`（`5dff40d2`）；`p5-mcp-core` / `p5-mcp-guides` / `p5-mcp-tests`（Gemini 4 Neon，高思考强度）依次完成 `P5-4a`（`d1691da8`）/ `P5-4b`（`1753edd9`）/ `P5-4c`（`0676c497`）。
> - **Wave 3（独立审查、联调收口与合并清理）**：`p5-verifier`（Gemini 4 Neon，高思考强度）三轮只读审查闭环（Round 1 `#23` 经 `88053887` 闭环、Round 2 `#29`/`#31`/`#37` 经 `0676c497` 闭环、`#45` 复核 `0 P0–P2`）；`p5-mcp-tests` 提交 `975686be`（`ai-api-pilot` 4 项真实联调根因修复：`recipes.py` 可选 `None` 引用、`tools_organize.py` `../` 本地拦截、`tools_author._merge_profile` 透传 `revision`、`execution.py` 4xx 不误锁 `pendingWrites`、`_load_avatar_bytes` 链接段校验关闭 P3）与 `72e95f93`（`test_ai_go_mcp_integration.py` 非 ASCII `author_id` URL 编码）；终推 SHA **`dc2dbb1f`**（`dc2dbb1f1cf956fb13f491f0c398b60c62ddb814`）**17/17 全绿**（`ci` `47759502314`、`docs` `47759502342`、`security` `47759502298`、`ai-api-pilot` `47759502312`），合入 **`master@fe7afaae`** 后 CI 全绿（`ci` `47763376396`、`docs` `47763376509`、`security` `47763376391`），并已完成远端/本地旧分支清理（patch 归档于忽略目录 `build/local-uncommitted-backup-20261206.local/archived-branches/`，本机 `targets_registry.json` 原样保留）。

#### `P5-1`：Migration `0028`（出处/角色显式真相 + 库级媒体类型白名单）——`c11c61fb` / `642b11a7` / `44fbce04`（已随 PR #81 合入 `master@fe7afaae`）
- **改动范围**：`server/migrations/0028_source_character_truth.{up,down}.sql`、`server/internal/store/queries/`、`server/internal/store/`（索引 EXPLAIN 断言测试）、`docs/domain/matching.md`、`docs/ARCHITECTURE.md`
- **交付成果**：按 `D-12` 落地 `assets.source_origin` 与 `asset_characters(asset_id, source_name, character_name)` 复合主键（`642b11a7` 改用暂存表 `asset_characters_staging` 无 `RENAME` 重建并先删后重建 `VIEW asset_search_text`）、FTS 触发器与双复合覆盖索引（含 6 路 facets/browse EXPLAIN 断言，`44fbce04` 对齐计划测试）；按 `D-18` 同批为 `libraries` 新增 `allowed_media_types`（空=不限制）；历史迁移 `0001`–`0027` 零改动。

#### `P5-2`：显式标注 API、重扫防覆盖与词表降级——`86315865` / `44fbce04`（已随 PR #81 合入 `master@fe7afaae`）
- **依赖**：`P5-1`
- **改动范围**：`api/openapi.yaml`、`server/internal/scanner/enrich.go`、`server/internal/sourcematcher/`、`server/internal/mediawrite/source_characters.go`、`server/internal/httpapi/`、`docs/domain/matching.md`、`docs/api/browse.md`、`docs/api/authors.md`
- **交付成果**：新增 `PUT /api/v1/assets/{assetId}/source-characters`（支持显式清空与 `resetToInferred`）；`explicit` 出处/角色在重扫、改名与引擎自愈中永不被覆盖；词表降级为“兜底 + 别名自动归一”（`NormalizeSource`/`NormalizeCharacter`/`MatchAllEntries`，`44fbce04` 对齐字典序单测）；跨出处同名角色消歧胶囊落地于 `P5-5b-web` 与 `P5-5b-android`。

#### `P5-3a`：按 `D-02` 拆除 `maintenance` 外部执行器队列——`1404488b`（已随 PR #81 合入 `master@fe7afaae`）
- **依赖**：`P5-2`
- **改动范围**：`api/openapi.yaml`、`server/internal/maintenance/`（整件拆除 11 文件 / 4,506 行）、`server/internal/httpapi/maintenance*.go`（删）、`server/internal/store/queries/maintenance.sql`（删）、`server/internal/aiauth/scope.go`、`docs/api/maintenance.md`、`docs/SECURITY.md`
- **交付成果**：按 `D-02` 整件移除 `maintenance` 外部执行器队列与全部 `/api/v1/maintenance/*` HTTP 端点（`server/` 全阶段合计实现净删减 421 行，拆除队列含生成物与测试共删除 6,945 行）；历史迁移 `0023` 按 ADR-0011 保持原样；按 `D-01` 将存量 `maintenance.*` AI scope 移入 `retiredScopes` 平滑剥离并记 Warn，不阻断旧凭据。

#### `P5-3b`：Go 服务端 `D-18` 硬兜底与批量/缺号/传输原语——`da240c22` / `782c3cf3` / `2c1eefab` / `88053887`（已随 PR #81 合入 `master@fe7afaae`）
- **依赖**：`P5-3a`
- **改动范围**：`api/openapi.yaml`、`server/internal/mediawrite/`、`server/internal/filing/`、`server/internal/hashbackfill/`、`server/internal/httpapi/`、`server/internal/store/queries/`、`docs/SECURITY.md`、`docs/OBSERVABILITY.md`、`docs/api/`
- **交付成果**：落地库级 `allowed_media_types` 魔数拦截与 `suggestedLibraries`（覆盖直传/分片/`ingest-local`/`batch-organize` 及 `replace`）、`GET /api/v1/assets/sequence-gaps`（含 `5  字幕` 摘要，严守 `D-19`）、`POST /api/v1/assets/batch-organize`（≤100 项、`dryRun`、双 `os.Root`/Windows 大小写两步改名/字幕随迁与失败回滚）、整批 `ingest-local/batch` 一步带初始元数据与 COS `authorAttach=false` 门禁、`GET /api/v1/assets` 手机收件箱（`missingAuthor`/`sourceOrigin`/`recentDays`）与 `cosOnly`/`includeCos`、`GET /api/v1/authors` `type`/`q` 检索、`GET /api/v1/system/hash-backfill` 进度、按需 JSON `gzip` 中间件（绕过 `/media/*`/SSE/206）与 `bgbudget` 前台心跳；`88053887`（`p5-fix-r1`）闭环跨库恢复 `payload_json`、`LIBRARY_DISABLED`/跨 `kind` 拦截、锁内 TOCTOU 复核、后置元数据失败 `assetId`/`sourceKept` 如实回报与 `replace` 白名单 5 项审查缺陷。

#### `P5-3c`：新作者头像离线缓存写入端点（§21）+ 清理残留生成物——`dc973e8e` / `f7f8bec8` / `642b11a7`（已随 PR #81 合入 `master@fe7afaae`）
- **依赖**：`P5-3a`, `P5-3b`
- **改动范围**：`api/openapi.yaml`、`server/internal/creatorprofile/`、`server/internal/httpapi/creator_profile*.go`、`server/internal/httpapi/aiclient*.go`、`server/internal/store/db/maintenance.sql.go`（删）、`server/internal/store/maintenance_test.go`（删）、`docs/api/authors.md`、`docs/SECURITY.md`
- **交付成果**：新增 `PUT /api/v1/authors/{authorId}/profile/avatar`（校验 PNG/JPEG/GIF/WebP 魔数 ≤2 MiB、`expectedAvatarUrl`/`expectedRevision` 乐观锁、3 MiB body 上限、写入 `storedProfile.AvatarData`，解决 TUN fake-IP 502 缺口，复用 `author.write` scope）；删除残留 `maintenance.sql.go` 与 `maintenance_test.go`（934 行）；云端 `codegen 47669692620` 已回收 `api/sdk.lock`（`f7f8bec8`）。

#### `P5-4a`：MCP 核心工具面两层漏斗重构——`d1691da8`（已随 PR #81 合入 `master@fe7afaae`）
- **依赖**：`P5-3c`
- **改动范围**：`tools/ai_maintenance/*.py`（删除 `tools_maintenance.py`，新增 `env_paths.py`、`guides.py`、`tools_twitter.py` 占位等，共 25 文件）
- **交付成果**：版本升级 `3.0.0` / `4.0.0` / `2026-12-06.1`；工具面由 56 压至 **19** 个高内聚工具，移除 `unavailable` 噪声，`tools/list` 体积压至 **~13.6KB**（`13,600 B`；`P5-4c` 补全 Schema 后 `14,029 B`，均 **≤4,500 tokens**，较原 17.4k tokens 节省约 77%+）；`env_paths.py` 集中抽象 `QIMENG_TWITTER_*` / `QIMENG_TG_*` / `SHIGUANG_BOT_ROOT` / `QIMENG_AV_LIBRARY_DIR` / `QIMENG_AI_STORAGES` 实现**零硬编码 `QIMENG_*` 抽象路径**且全脱敏；普通写改一步直执行 + `dryRun`，仅 3 项高危保留 `confirm: true`；完整接线 §19 与 §21.4。

#### `P5-4b`：11 场景隔离 `guide(scene)` 规则包与原生 `twitter.archive` 引擎——`1753edd9`（已随 PR #81 合入 `master@fe7afaae`）
- **依赖**：`P5-4a`
- **改动范围**：`tools/ai_maintenance/{twitter_engine.py,tools_twitter.py,guides.py,rulepack.py,rules.json,recipes/,INSTALL_TEMPLATE.md,README.md}`、`tools/README.md`、`docs/AI_PLATFORM_TASKBOOK.md`、`docs/CAPABILITY_MAP.md`
- **交付成果**：`rules.json` 由 `139,965 B`（本地备份）/ `115,422 B`（`master` 基线）瘦身至 **`33,965 B`**（缩减 **75.7%**，清除全部硬编码库 UUID/私人 handle/本机路径/`maintenance.*`/退役 v2 头像导入表述）；注入 **11 场景隔离 `sceneGuides`**（每张严格 ≤2,048 B UTF-8，实测最大 **`1,221 B`**，0 截断）；原生自包含 `twitter.archive` 引擎（全 5 动作：置顶乱序防断、SHA-256、12-03 别名、`[撤回珍藏]`、`rejected_hashes`、固定经 Go `ingest-local/batch` 仅入电脑 COS 库、**零 ADB**）；脱敏合入 `AI_PLATFORM_TASKBOOK.md` §19–§21 并收敛 §20 `shiguang-bot` 清理语义，补齐 `INSTALL_TEMPLATE.md` `QIMENG_*` 对照表。

#### `P5-4c`：19 工具 MCP 测试套件对齐、打包清单与审查/联调收口——`0676c497` / `975686be` / `72e95f93`（已随 PR #81 合入 `master@fe7afaae`）
- **依赖**：`P5-4b`
- **改动范围**：`tools/test_ai*.py`（增 2 / 删 1 / 改 19）、`tools/ai_maintenance/{package.py,recipes.py,tools_organize.py,tools_author.py,tools_author_v2.py,execution.py}` 及 15 份测试暴露小修与收口修复
- **交付成果**：`package.py` 纳入新模块与 `pack.ingest.json` 并排除 `*.bak-*`；移除退役 `test_ai_platform_20261128.py` 并对齐 19 份旧测试（含 `test_ai_go_mcp_integration.py` 真实 Go §19/§21 往返），新增 `test_ai_mcp_v4_contract.py`（含 `PilotRegressionTests`）与 `test_ai_twitter_archive.py`（9 项）；闭环 `#30`/`#32` 与 `ai-api-pilot` 4 项真实联调根因修复（`975686be`、`72e95f93`），云端 `docs.yml` `47759502342` 484 项纯 Python 单测与 `ai-api-pilot.yml` `47759502312` 真实 Go 7 项 MCP 联调全绿，`p5-verifier` `#37`/`#45` 确认 `0 P0–P2`。

#### `P5-5a`：Web 6 项体验修复（`D-20` #1–#6，零协议依赖）——`e4fd34f0`（已随 PR #81 合入 `master@fe7afaae`）
- **依赖**：无
- **改动范围**：`web/src/`（26 文件，新增 `FourDimFilterBar.tsx`/`use-four-dim-filters.ts`/`four-dim-filters.ts`/`FullscreenTransition.tsx`/`fullscreen-nav.ts`/`desktop-window.ts` 等）、`docs/GUIDE_UI.md`、`web/README.md`
- **交付成果**：落实用户 UX `#1–#6`：① 收藏四维筛选胶囊（URL query 持久化，`regular` 分区显式 `includeCos:false`）；② 复制文件名紧凑单行胶囊；③ 标签/作者下方去来源词仅保留有效时间；④ 收藏与浏览历史打开详情补 `{ ids, index, backdrop }` 批次导航与 `MINE_PATH` 底衬保态；⑤ 图片↔视频统一窗口全屏（**方案 A**，双向同步、过渡舞台防闪回小窗、全屏键盘切件与 `Shift+←/→` 5 秒快进保留）。

#### `P5-5b-web`：Web 任务中心拆除、Phase 5 协议消费与角色消歧胶囊——`2a62b1be`（已随 PR #81 合入 `master@fe7afaae`）
- **依赖**：`P5-3b`, `P5-5a`
- **改动范围**：`web/src/`（33 文件：删 6 个退役任务中心文件、新增 `ReplaceAssetDialog.tsx` 与单测）、`docs/GUIDE_UI.md`、`web/README.md`
- **交付成果**：按 `D-02` 彻底删除 Web 维护任务中心 6 文件并剥离 `MaintenancePage.tsx`/样式引用；系统状态页展示 `hashBackfill` SHA-256 补算进度；详情页接入「替换原件」（携带 `expectedContentVersion` 乐观锁与 `409` 刷新引导）；上传配置卡接入 `duplicatePolicy`（`skip`/`allow`/`reject`）贯通直传与分片结果提示；跨出处同名角色胶囊按 `D-12` 仅在同角色跨 `>= 2` 非空 `sourceName` 时显示 `角色 (出处)` 并精确联动 `character`+`source` URL 态。

#### `P5-5b-android`：Android 跨出处同名角色消歧胶囊与 SDK 签名兼容核查——`5dff40d2`（已随 PR #81 合入 `master@fe7afaae`）
- **依赖**：`P5-2`, `P5-6`
- **改动范围**：`android/core/model/`、`android/core/data/`、`android/feature/`（`AllScreen.kt` / `AuthorCollectionFilter.kt` / `HistoryViewModel.kt` 等，12 文件含 5 份单测）、`android/README.md`、`docs/GUIDE_UI.md`
- **交付成果**：`FacetOption` / `SdkMappers` / `FourDimPills` / `AlbumFilter` 统一按 `D-12` 实现同常规角色跨 `>= 2` 不同非空 `sourceName` 时展示 `角色 (出处)`（保留退化后已选出处的反选能力），`AllScreen` 分组计数按出处去重；全量核对 Phase 5 Kotlin SDK 签名兼容且 `android/` 源码对 `Maintenance` 零残留引用。

#### `P5-6`：Android 原图秒开、双池扩展缓存与内网传输优化（`D-20` #8）——`daab4454` / `88053887`（已随 PR #81 合入 `master@fe7afaae`）
- **依赖**：Phase 4 `DONE`
- **改动范围**：`android/core/model/`、`android/core/network/`、`android/core/data/`、`android/core/ui/`、`android/feature/detail/`、`android/feature/manage/`、`android/README.md`、`docs/GUIDE_UI.md`
- **交付成果**：100% 保持原图不降画质——详情加载先以本地缓存 `1024px` 缩略图瞬时垫底（零额外流量）再无缝升级 `Size.ORIGINAL`；主 `ImageLoader` 静态缩略图恢复 `allowHardware(true)` 并严格隔离 `ZoomImageView`/`StatusBarLuminance.getPixel`/动图走 `allowHardware(false)`；双池磁盘隔离 `image_cache_nas`（最高 `10GB`）+ 原图临时 LRU 盘缓存 `image_cache_original_nas`（`OFF`/512MB–4GB，设置页独立管理清空且视频绝不落盘）；OkHttp `Dispatcher(maxRequests=64, maxRequestsPerHost=16)` + `ConnectionPool(16, 5min)`、`DetailViewModel` 接入 `ThumbnailPrefetchThrottle` 让路、邻位并发详情预取 + Wi-Fi 2 路预载、Media3 `DefaultLoadControl` 与脱敏耗时日志 `DetailImageMetrics`；`88053887` 清理 2 处多余 `networkCachePolicy` import。

---

### Phase 6：二期视觉相似图去重（dHash/pHash）（分支 `refactor/phase-6-perceptual-hash`）

#### `P6-1`：Migration `0029` + 基于 `1024px` 缩略图的感知哈希后台补算与聚类 API——`3c418c92` / `47184fde` / `5e8e0b0d`（代码与生成回收完成，待全量 CI 与独立审查）
- **改动范围**：`server/migrations/0029_asset_perceptual_hash.{up,down}.sql`、`api/openapi.yaml`、`api/sdk.lock`、`server/go.mod`、`server/go.sum`、`server/internal/perceptualhash/`、`server/internal/phashbackfill/`、`server/internal/store/{perceptual_hash.go,dedup.go,db/models.go}`、`server/internal/mediawrite/dedup_similar.go`、`server/internal/httpapi/{duplicates.go,system.go,aiclient.go,server.go,media.go}`、`server/cmd/qimeng/`、`docs/api/files.md`、`docs/domain/files.md`、`docs/OBSERVABILITY.md`、`docs/ARCHITECTURE.md`、`server/README.md`（共 30 文件 + YAML 修复 + `codegen` 回收）
- **交付成果**：
  - **`3c418c92`（`p6-core`，Gemini 4 Neon，高思考强度）**：新增 Migration `0029_asset_perceptual_hash` 独立表与 `idx_asset_phash_algo_asset`（历史迁移 `0001`–`0028` 零改动）；新增纯 Go `perceptualhash`（引入 `golang.org/x/image v0.48.0` 无 CGo，仅解码 `1024px` WebP/JPEG/PNG 缩略图，`DecodeConfig` ≤4096×4096、dHash64/pHash64 与有界 50,000 候选 MIH 鸽笼多索引 + 锚点星型聚类防链式漂移）及黄金向量/暴力对拍单测；新增 `phashbackfill` `os.Root(dataDir/thumbs)` P2 单并发限速后台补算 Worker（接入 `bgbudget` 让路、防抖唤醒与 15m 兜底、15s 进度短缓存、停机 `Wait` 收敛）；新增 `GET /api/v1/duplicates/similar`、`GET /api/v1/system/phash-backfill` 与可选 `SystemStatus.phashBackfill`，向 AI `read` scope 放行，严守 `POST /api/v1/duplicates/merge` 同 SHA-256 与管理员会话红线（遵守 `D-11`/`D-13`/`D-15`/`D-19`）。
  - **`47184fde`**：修复 `api/openapi.yaml:2949` `SimilarDuplicateGroupList.truncated` 描述 YAML 引号。
  - **`5e8e0b0d`**：回收云端 `codegen.yml` [Run `47771575820`](https://github.com/Surtr42u/qimeng-media/actions/runs/47771575820)（PASS，含 `sqlc` + `oapi-codegen` + 三端 SDK + `go build ./...`）产物至 `api/sdk.lock` 与 `server/internal/store/db/models.go`（三端生成物副本留存于忽略目录 `build/codegen-47771575820.local/`）。
- **尚未完成边界**：Draft PR 全量 `ci.yml`/`docs.yml`/`security.yml` 门禁正在进行中，`P6-1` 尚未经独立只读 `@verifier` 审查；未装机 8420 PC / 手机真机 / NAS。

#### `P6-2`：Web 体检页「相似图候选」标签页 + MCP `duplicate.manage(action="similar")` + Phase 6 终审收口（`TODO`，暂停待接手）
- **依赖**：`P6-1`（待全量 CI 与独立 `@verifier` 复核闭环）
- **精确接手入口**：
  - **Web 侧**：复用 `web/src/pages/DuplicatesPage.tsx`（`/app/maintenance/duplicates`）、`web/src/hooks/use-duplicates.ts`、`web/src/lib/duplicates.ts` 与 `web/src/components/maintenance/Duplicate*.tsx` 扩展「相似图候选」标签页，消费 `listSimilarDuplicateGroups`（`GET /api/v1/duplicates/similar`）与 `PerceptualHashProgress`，仅提供人工审阅对比、跳转详情「替换原件」或同 SHA-256 合并引导，严禁自动删重；
  - **MCP 侧**：扩展 `tools/ai_maintenance/tools_duplicates.py`、`registry.py`、`guides.py`（`duplicates` 场景）、`rules.json` 与 `tools/test_ai*.py`，为 `duplicate.manage` 增加只读 `action="similar"`（调用 `GET /api/v1/duplicates/similar`），保留 `action="merge"` 的 `confirm: true` 与管理员会话硬边界；
  - **验收收口**：同步 `docs/GUIDE_UI.md`、`docs/CAPABILITY_MAP.md`、`tools/ai_maintenance/README.md`，跑通 Phase 6 独立只读 `@verifier` 与 17/17 云端全量门禁，经用户批准后合并至 `master` 再启动 Phase 7。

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
- ❌ 不推翻现有 `0001`–`0026` 历史数据库迁移与已迁入的个人历史浏览/收藏数据
