> **已结项退役归档（2026-12-21）**：本轮 `qimeng-media` 原地重构（Phase 1–7、PR #88–#90 与 PR #92 §8 仓内全部待办 + `BL-PORT-1`）均已全绿合入 `master@061ef641`（schema `0030`）并完成 PC/Web、Windows 桌面壳与真机 `NX721J` 三端静默装机；原活跃流程书 `docs/REFACTOR_RUNBOOK.md` 正式退役并完整留档于此。
> - **长期有效裁决与规范已归位至对应权威文档**：
>   - 重复合并、视觉相似、成对忽略与同级目录拓扑（`D-11` / `D-13` / `D-19` / `BL-DUP-3`）：[文件操作规则](../domain/files.md)、[ADR-0059](../adr/0059-同指纹重复合并与浏览事件归并例外.md)
>   - 服务端纯函数门禁、云端工作流矩阵与架构不做清单（`D-14` / §1.2 / §6）：[ARCHITECTURE](../ARCHITECTURE.md)、[server/README](../../server/README.md)
>   - 代码规范警戒线与多代理协同/交接模板（`D-15` / §5）：[AI_README_FIRST](../../AI_README_FIRST.md)
>   - Web/Android 原图直出、自然序、搜索保态与自适应调度（`D-21` / `D-22` / `D-23`）：[GUIDE_UI](../GUIDE_UI.md)、[筛选规则](../domain/filtering.md)、[web/README](../../web/README.md)、[android/README](../../android/README.md)
>   - 稳定性基线、`retiredScopes` 边界、`BL-DIAG-1` 与延后项 `OBS-2` 现场采证参考（§7）：[OBSERVABILITY](../OBSERVABILITY.md)
>   - 当前装机基线与剩余非阻断事项：[HANDOVER](../HANDOVER.md)

# `qimeng-media` 原地重构总控流程书与进度台账（Runbook & Ledger）

> **文档角色**：本轮 `qimeng-media` 原地重构（Phase 1–7、PR #88–#90 与 PR #92 §8 仓内待办均已合入 `master@061ef641` 并完成三端静默装机；`OBS-2` 按用户拍板延后待自动诊断包捕获后再处理）的唯一调度总控台、现行裁决索引与实时进度台账。面向**主代理（调度/规划/验收）**与**跨会话/换模型无缝接手**设计。
>
> - **已结项归档**：已完成并全绿合入 `master@fe7afaae`（schema `0028`）的 **Phase 1–5** 详表、裁决与任务卡已退役归档至 [`docs/history/REFACTOR-PHASE-1-5.md`](REFACTOR-PHASE-1-5.md)，避免现行上下文膨胀。
>
> - **演进基线**：起点为 `master@8f20740a`（schema `0026`）+ PR #70 基线提交 `802a14ba`；Phase 1–5 基线为 `fe7afaae`（schema `0028`），Phase 6（[PR #83](https://github.com/Surtr42u/qimeng-media/pull/83)，schema **`0029`**）已合入 `master@b8a8f9fb`
> - **目标形态**：单中心 Go 服务端（PC 原生 / 未来 NAS Docker）+ 纯客户端（Android / Web / Tauri 2 薄壳）+ 轻量外部 AI（MCP + Go 服务端硬约束）
> - **权威边界**：协议以 [`api/openapi.yaml`](../../api/openapi.yaml) 为准，红线与审查口径以 [`AGENTS.md`](../../AGENTS.md) 为准，协作与文档同步以 [`AI_README_FIRST.md`](../../AI_README_FIRST.md) 为准，当前运行包与真机/PC 现场记录以 [`HANDOVER.md`](../HANDOVER.md) 为准。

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
   - **Migration 只增不改（ADR-0011）**：已落库的历史迁移（`0001`–`0030`）严禁修改或删除；后续新增变更从 `0031` 起连续编号只增。
   - **隐私零泄露**：口令、令牌、密钥、设备序列号、真实内网地址、含本机用户名的绝对路径**禁止入库、禁止写入文档/测试/日志**。

### 1.1 主/子代理分工、模式选型与模型约定

编排模式选型（`Orchestrator` / 普通 Subagents / `/boost` / `/swarm` / `/teamwork` / `/run-workflow`）、**禁止人为上下文/Token 限额**（超宽任务按文件/子模块拆分新子代理）、Brief 三要素、确定性验证闭环、跨模型对抗审查、撞额度手动唤醒与工作区安全红线，均以 [`AI_README_FIRST.md`「多代理协同与子代理规范」](../../AI_README_FIRST.md#多代理协同与子代理规范) 为全仓唯一权威定义；本节仅约定本轮重构中的角色映射与命名示例。

| 角色 | 职责范围 | 工作区模式 | 模型策略 |
|---|---|---|---|
| **主代理（Coordinator）** | 项目理解、按适用模式选型（宽并行开 `/swarm`、单卡难而不宽用 `/boost`/常规 Subagent）、前置探路注入零盲搜 Brief、维护本流程书、审阅回执、合批调度 `codegen`/CI、组织合入与汇报放行（**不亲自下场写业务代码**） | 主工作区 | 主控协调（超高思考强度） |
| **核心重构 Worker（`core-dev` / `p<N>-core-*`）** | 按单张任务卡精准实施核心服务端/协议/架构重构、编写单测、同步受影响权威文档与执行本地静态检查（不写人为 token 限额，过宽则拆新子代理；按 `AI_README_FIRST.md` 复用与轮换上限执行，严格 ≤2 活跃并发） | 并行/写代码一律使用 `workspace:"share"` 隔离工作副本，提交落盘后再供合入 | **`Neon 高`**（Gemini 4 Neon，高思考强度） |
| **主力执行 Worker（`light-ops` / `p<N>-web-*` / `p<N>-android-*`）** | 承担边界清晰的端到端实现（Web 交互、Android UI 与性能/缓存调优、常规 CRUD/筛选透传）、安全补丁与文档/台账收尾（配合零盲搜 Brief + `Neon 高` 终审；**严禁私自降档用户锁定的极高思考强度**，遇卡点原地切档升级 `Neon 高`；与核心任务共用并发 ≤2 上限） | 写改时使用 `workspace:"share"`（只读核查复用现有热工作区） | **`Helium 极高`**（Gemini Helium，极高思考强度） |
| **独立审查 / 验证 Worker（`verifier` / `p<N>-verifier`）** | 按 `AGENTS.md` Review guidelines 做只读 diff 审查、检查裁决 `D-xx` 与 `D-15` 落实情况、盯云端 GitHub Actions 验收结果（每 2–4 个执行 Worker 配 1 名，优先**跨模型对抗审查**；同阶段复用，跨阶段换血） | `workspace:"inherit"`（只读，不修改业务文件） | **`Neon 高`**（Gemini 4 Neon，高思考强度） |
| **防卡顿监控（`monitor`）** | 按内置 `swarm_monitor` 规则仅在全员停摆时唤醒对应成员（`waiting` 零 Token 消耗；撞额度暂停后需板面 `@mention` / App `Members` / CLI `@worker` 私聊或原地热切 `model` 唤醒） | `workspace:"inherit"` | 沿用系统默认 |

### 1.2 云端工作流矩阵（GitHub Actions）

所有交付的“已完成”判定**必须以当前 commit SHA 对应的云端实际通过 Run URL 为唯一凭证**，严禁以旧 SHA 或本地肉眼检查冒充已验证：

| 工作流文件 | 触发方式 | 覆盖范围与门禁作用 |
|---|---|---|
| [`.github/workflows/codegen.yml`](../../.github/workflows/codegen.yml) | 推送 `codex/codegen/**` 分支或 `gh workflow run codegen.yml --ref <branch>` | 运行 `sqlc@v1.31.1 generate` 与 `make sdk`，产出 `generated-sources` artifact（保留 7 天）。用 `gh run download <run-id> -n generated-sources` 回收后，**将 `api/sdk.lock` 与 `server/internal/store/db/*.sql.go`/`models.go` 提交入库** |
| [`.github/workflows/ci.yml`](../../.github/workflows/ci.yml) | `push` / `pull_request` | 7 个核心作业：`openapi`、`server`（Go 测试 + race + lint/depguard + AST 纯函数门禁）、`server-windows-filing`（Windows 原生文件/路径回归）、`web`、`sdk-chain`、`android`、`desktop` |
| [`.github/workflows/docs.yml`](../../.github/workflows/docs.yml) | `push(master)` / `pull_request` | 全量 `tools/test_*.py`、`tools/check_migrations.py`、`tools/check_docs.py`（链接/索引/PR 改动文档影响）、Windows 审计与隐私单测 |
| [`.github/workflows/security.yml`](../../.github/workflows/security.yml) | `push` / `pull_request` / 手动 | `privacy`（隐私与密钥扫描）、`go/npm/cargo-vulnerabilities`、`glib-regression`、`dependency-review` |
| [`.github/workflows/ai-api-pilot.yml`](../../.github/workflows/ai-api-pilot.yml) | `pull_request` / 手动 | Go + stdio MCP 真实闭环集成测试与命名/研究回归 |
| [`.github/workflows/build-pc.yml`](../../.github/workflows/build-pc.yml) | `push` / 手动 | 输出 PC Windows `qimeng-server.exe` + `web/dist` 与 `release-manifest.json` |
| [`.github/workflows/build-apk.yml`](../../.github/workflows/build-apk.yml) | 手动 `workflow_dispatch` | 输出签名 Android APK（Phase 1 瘦身后为纯客户端轻量包） |

---

## 2. 实时进度总控看板（Live Ledger）

> **更新铁律**：每当任意子模块状态跃迁（派发、提审、等待 CI、合并完成、遇到阻塞）或发生换班交接前，**主代理必须第一时间原位更新本节**。

### 2.1 当前指针（断点快照）

| 字段 | 当前值 |
|---|---|
| **当前阶段** | **Phase 1–7、PR #88–#90 与 PR #92（§8 仓内全部待办 + `BL-PORT-1` 端口自动回退）已全部合入 `master@061ef641`（schema `0030`），完成三端云端出包与本机/桌面壳/`NX721J` 静默装机；`OBS-2` 按用户拍板延后待 `BL-DIAG-1` 自动诊断上报命中后再修** |
| **当前活跃分支 / PR** | `chore/vite-8.4.4-and-ledger`（升级 `vite 8.3.4 → 8.4.4` 修复既有 `npm-vulnerabilities (web)` 告警并收口 `061ef641` 合入与装机台账；主工作区既有 3 个未跟踪文件保持原位不动） |
| **最近一次 `master` 基线** | **`061ef641`**（PR #92 合并提交，schema **`0030`**；`ci` [`50617960820`](https://github.com/Surtr42u/qimeng-media/actions/runs/50617960820) 7/7 ✓、`docs` [`50617960728`](https://github.com/Surtr42u/qimeng-media/actions/runs/50617960728) 2/2 ✓、`build-pc` [`50618017873`](https://github.com/Surtr42u/qimeng-media/actions/runs/50618017873) ✓、`build-apk` [`50617988349`](https://github.com/Surtr42u/qimeng-media/actions/runs/50617988349) ✓、`build-desktop` [`50617992649`](https://github.com/Surtr42u/qimeng-media/actions/runs/50617992649) ✓） |
| **当前活跃子代理** | 无（全部 Swarm Worker 与 `verifier` 已核验落盘并安全退役） |
| **当前已占用的最新 Migration** | `0030_duplicate_ignores`（已随 PR #92 合入 `master@061ef641` 并于本机运行库落库；历史 `0001`–`0030` 零改动；下一可用编号：**`0031`**） |
| **下一跳动作 / 换班接手点** | 合入 `vite 8.4.4` + 台账收口 PR 令 `security.yml` 全绿 → 后续仅剩日常使用回归、双端稳跑后再做 Phase 2b 清理 `size`/`thumbUrlMd`、未来 NAS 硬件部署验收、仓外 `shiguang-bot` 仓库按需处理 `BL-MCP-4`/`bot_recent_groups`，以及若日后 `BL-DIAG-1` 捕获到视频卡死再推进 `OBS-2` |

### 2.2 全阶段模块化进度总表

状态枚举：`TODO`（未开始）｜`IN_PROGRESS`（子代理实施中）｜`REVIEW`（主代理/独立审查中）｜`CI_PENDING`（云端验证中）｜`DONE`（已验收合并）｜`BLOCKED`（阻塞）｜`DEFERRED`（明确延后）

#### 已合入阶段与热修总览（Phase 1–7 + PR #88–#90，详细任务卡已精简收拢至此）

> Phase 1–5（28 个子模块）历史明细归档至 [`docs/history/REFACTOR-PHASE-1-5.md`](REFACTOR-PHASE-1-5.md#1-phase-15-模块化进度总表归档)；Phase 6–7 与 PR #88–#90 的核心交付、关键边界与 CI 凭证已浓缩合入下表，原逐卡详表已清理。

| 阶段 / 批次 | 核心交付与重要约束（已浓缩） | 状态 | 合入 PR / `master` SHA | Schema | CI 凭证与装机/验收现状 |
|---|---|---|---|---|---|
| **Phase 1** | 单中心瘦身（去 Android 内嵌/`deviceapply`/`portablebackup`/`localsync`）、本地恢复 CLI `restore-snapshot`、原子热备 `.sha256`、研究网关显式代理出口（`D-01`–`D-04`/`D-17`） | `DONE` | PR #71 (`4ed24a08`) / PR #73 (`b0023e8b`) | `0026` | 已随 `master@fe7afaae` 装机 8420 PC/真机；真实 FlClash 代理与离线恢复演练待现场验 |
| **Phase 2** | 缩略图单档 `1024px`（策略 `v5` WebP 85）、4 KiB 容器魔数探测、低并发预热与全量孤儿缓存对账清理（`D-05`） | `DONE` | PR #74 (`b8f2479b`) | `0026` | 已装机；Phase 2b 删 `size`/`thumbUrlMd` 留待双端稳定后收口 |
| **Phase 3** | 搜索尾数分词（`D-06`）、删库取消在途扫描、匿名 `/api/v1/instance`、Android 搜索框优化与 LAN ↔ Tailscale 主/备无感切网（`D-07`）、Tauri 2 桌面壳探活与 origin 守卫 | `DONE` | PR #75 (`0a6e0e9c`) | `0026` | 已装机 PC/真机；蜂窝↔Wi-Fi 实网切网与 Windows 桌面壳另验 |
| **Phase 4** | 内容 SHA-256 指纹与 `content_version`、`bgbudget` 三级让路与限速补算、`file_intents` 崩溃恢复与双 `os.Root`/Windows 大小写改名、三通道防重、无损替换与同指纹重复体检合并（`D-08`–`D-11` / ADR-0059） | `DONE` | PR #77 (`3954fa33`) | `0027` | 已装机 8420 PC/真机，全库 SHA-256 补算 100% 完成（见 [PERF-AUDIT 归档](PERF-AUDIT-20261207-20261211.md#76-2026-12-07-现场取证结果参考不构成根因结论)） |
| **Phase 5** | 出处/角色真相化与消歧胶囊（`D-12`）、按 `D-02` 拆除重型 `maintenance` 队列、Go `D-18` 整理/防重/头像原语、MCP `3.0.0/4.0.0` 两层漏斗 56→19 工具与原生 `twitter.archive`、Web 6 项 UX 与 Android 双池缓存初版（`D-20`） | `DONE` | [PR #81](https://github.com/Surtr42u/qimeng-media/pull/81) (`fe7afaae`) | `0028` | 已于 2026-12-07 装机 8420 PC 与真机；Android 调度与原图渲染由 Phase 6.5（`D-23`）升级 |
| **Phase 6**（`P6-1`/`P6-2`） | **视觉相似去重**：Migration `0029`（`asset_perceptual_hashes`）；纯 Go `perceptualhash`（`golang.org/x/image v0.48.0`）仅解 `1024px` 缩略图、MIH 6 档召回 + 星型锚点聚类；`phashbackfill` `os.Root(dataDir/thumbs)` P2 补算且仅懒生成缩略图时 `Notify()`；`GET /duplicates/similar`、`GET /system/phash-backfill`、`SystemStatus.phashBackfill`（含过滤前 `sqlTruncated` 与切换 `keepID` 距离守卫）；Web `/app/maintenance/duplicates?tab=exact\|similar` 只读审阅（直用 `thumbUrl`，零 `useAssetDetail`）；MCP `duplicate.manage(action="similar")`（`read` scope，严守 `D-13`/`D-19` 禁自动删重/禁跨指纹合并） | `DONE` | [PR #83](https://github.com/Surtr42u/qimeng-media/pull/83) (`b8a8f9fb`) | `0029` | `codegen` [`47771575820`](https://github.com/Surtr42u/qimeng-media/actions/runs/47771575820) ✓；`c16f2edd`：`ci` [`49087650177`](https://github.com/Surtr42u/qimeng-media/actions/runs/49087650177) 7/7 ✓、`docs` [`49088811341`](https://github.com/Surtr42u/qimeng-media/actions/runs/49088811341) 2/2 ✓、`ai-api-pilot` [`49087650160`](https://github.com/Surtr42u/qimeng-media/actions/runs/49087650160) 1/1 ✓（`security` `49085973301` 仅既有上游告警）；`p6-verifier` 0 发现；已随 Phase 7 装机 PC，真机/桌面/NAS 待验 |
| **Phase 6.5**（`P6.5-1`–`4c` + `OBS-1`） | **体验/自然序/提速/Android 调度大改**：① `SEARCH_PATH` 纳入 `AssetOverlayGroupLayout`、冻结 `activeSearch`、`partition`/`type` 同步 URL 并传 `{ids,index,backdrop}`（`D-21` #1）；② 纯 Go `natsort` + SQLite `qimeng_natural_sort_key` 贯通 browse/dirs/authors/Web 预览，兼容 Keyset 零 Migration（`D-21` #2）；③ Web 直出原图不做 `1024px` 垫底、`pointerdown` 预取+邻图 `img.decode()`、`BroadcastChannel` 共享 SSE、`v=content_version`（保 `private, max-age`）、`media.go` 去双读盘保原件复核、`scanner` 接 `bgbudget` 与 NAS TCP 文档（`D-22`）；④ Android `SchedulingSignals` EWMA+四级抢占 `P0`–`P3`、`PrefetchDiskProbe` 短路空解码、打点前台防抖合并+清孤儿 `qm-device-apply`、SWR 详情/`PUT /progress` 去重/删死接口 `timeline-tags`/`facets` 8→1/冷启延迟、`OBS-1` 区分 `metadataOnly` 刷新门；Coil 3 `maxBitmapSize(ORIGINAL)`、亮度取色解耦→`≤4096` 硬件直出、`>4096` `BitmapRegionDecoder` 1:1 瓦片（动图走 `AnimatedImageDecoder`）、`MemoryCache` 封顶并保留 `P5-6` 双池盘设置；视频海报零 `ExoPlayer`+全局单实例复用池+共享 `OkHttpDataSource`+`24~32 MiB` 硬顶自适应缓冲（`D-23`） | `DONE` | [PR #86](https://github.com/Surtr42u/qimeng-media/pull/86) (`e507b707`) | `0029` | `codegen` [`49091314975`](https://github.com/Surtr42u/qimeng-media/actions/runs/49091314975) / [`49122693162`](https://github.com/Surtr42u/qimeng-media/actions/runs/49122693162) ✓；`4e3db894` 四工作流全绿 + `master@e507b707` `ci` [`49235356153`](https://github.com/Surtr42u/qimeng-media/actions/runs/49235356153) ✓、`build-pc` `49235425259` / `build-apk` [`49235429551`](https://github.com/Surtr42u/qimeng-media/actions/runs/49235429551) ✓；PC 已随 Phase 7 装机，**真机 `NX721J` 待回归验收** |
| **Phase 7**（`P7-1`/`P7-2`） | **收口与出包流水线**：服务端包结构务实合并与 `httpapi` 残余编排下沉（严守 `D-14` `purity_test`/depguard 与 `D-19` 目录拓扑，零协议/Schema 改动）；权威文档/能力地图终版同步、`CHANGELOG` 归档降容，新增可选 `build-nas.yml` / `build-desktop.yml` | `DONE` | [PR #87](https://github.com/Surtr42u/qimeng-media/pull/87) (`a3c7c1ac`) | `0029` | `0fa07389` 四工作流 **17/17 ✓**（`ci` [`49237489463`](https://github.com/Surtr42u/qimeng-media/actions/runs/49237489463) / `docs` [`49237489498`](https://github.com/Surtr42u/qimeng-media/actions/runs/49237489498) / `security` [`49237489578`](https://github.com/Surtr42u/qimeng-media/actions/runs/49237489578) / `ai-api-pilot` [`49237489456`](https://github.com/Surtr42u/qimeng-media/actions/runs/49237489456)）；`p7-verifier` 0 发现；已装机 8420 PC，桌面壳/NAS 待实机验 |
| **PR #88** | 修复 Android `DetailViewModel`/`AlbumViewModel` 构造期 `init` 顺序崩溃 | `DONE` | PR #88 (`3bf7fd6d`) | `0029` | 已合入 `master`；待随新 APK 装机回归 |
| **PR #89**（`OBS-3`/`4`/`5` + 完整性门禁 + MCP + 标签排序） | `OBS-3`（Android `ClientLogRecorder` 异步盘缓冲 500 条/512 KiB、崩溃 `recordSync`、单调时钟退避、`MainThreadWatchdog` `generation` 门控、服务端 `POST/GET /api/v1/client-logs` 1000 条环缓冲+限速+AI 只读查）；`OBS-4`（Go `applog.RotatingStore` 10 MiB×7 JSONL + `GET /api/v1/system/{logs,diagnostics}` + `SystemStatus.runtime`）；`OBS-5`（`clean-retired-scopes` CLI/端点幂等剥离存量退役 scope；`retiredScopes` 系兼容必需代码，重启 Go 不会消 WARN，未知 scope 仍 fail-closed）；Go 媒体完整性硬门禁（`409 SOURCE_BUSY` / `422 INCOMPLETE_MEDIA` + `ffprobe` 5s 兜底）；MCP `2026-12-14.1` 自愈（`likelyIncomplete`/`nextAction`/`CONFLICT`）；双端标签多选池拼音+自然序对齐；顺带修复 `build-nas.yml` | `DONE` | [PR #89](https://github.com/Surtr42u/qimeng-media/pull/89) (`a72ff788`) | `0029` | `master@a72ff788`：`ci` [`49299401344`](https://github.com/Surtr42u/qimeng-media/actions/runs/49299401344) ✓、`docs` [`49299401450`](https://github.com/Surtr42u/qimeng-media/actions/runs/49299401450) ✓、`security` [`49299401318`](https://github.com/Surtr42u/qimeng-media/actions/runs/49299401318) ✓、`build-pc` [`49299457956`](https://github.com/Surtr42u/qimeng-media/actions/runs/49299457956) ✓、`build-apk` [`49299467609`](https://github.com/Surtr42u/qimeng-media/actions/runs/49299467609) ✓、`build-nas` [`49299472707`](https://github.com/Surtr42u/qimeng-media/actions/runs/49299472707) ✓；PC/真机待装机验收 |
| **PR #90**（Android 播放/缩略图/原图热修） | `AdaptiveVideoLoadControl` 改显式转发全部 Media3 `LoadControl` 方法（修 `getBackBufferDurationUs` 闪退）；网格恢复可见 `AssetCard` `paused=false` + `QimengThumbnail` 暂停态 `networkCachePolicy(DISABLED)` + `TRIM_HALF`（修已缓存缩略图滑动变灰重解）；移除 `OriginalLoadingOverlay` 加载圈且保持无 `1024px` 缩略图垫底（干净舞台底色→1:1 原图直出）；`OriginalFileStore` 256 KiB 流读、`memoryCacheKey(stableKey)`、`HARDWARE_BITMAP` 跳过冗余头探测、`TILED_ORIGINAL` 并行建索引/解底图、`DetailPreloadPolicy` 16/64 MiB | `DONE` | [PR #90](https://github.com/Surtr42u/qimeng-media/pull/90) (`bbc0eb50`) | `0029` | `master@bbc0eb50`：`ci` [`49311763522`](https://github.com/Surtr42u/qimeng-media/actions/runs/49311763522) ✓、`docs` [`49311763357`](https://github.com/Surtr42u/qimeng-media/actions/runs/49311763357) ✓、`security` [`49311763219`](https://github.com/Surtr42u/qimeng-media/actions/runs/49311763219) ✓、`build-apk` [`49311882864`](https://github.com/Surtr42u/qimeng-media/actions/runs/49311882864) ✓；已随 `061ef641` 装机真机 `NX721J`，待日常使用回归 |
| **PR #92**（§8 仓内全部待办 + `BL-PORT-1`） | MCP `localIngestReady`/批量上传自串联/`VIDEO_PROBE_TIMEOUT` 503/精简序号/AV 分流与 §8.7 全部 6 项收口（规则包 `2026-12-20.1`）；Migration `0030_duplicate_ignores` 与双 Tab 成对允许忽略/并排对比/保态；Web LIFO 弹层关闭栈 + 统一返回 + Tauri 侧键/`Alt+←`/`--server-url`；Android 搜索空白直焦（`BL-AND-1`）+ 零三方依赖自动诊断包（`BL-DIAG-1`）；Go `QIMENG_PORT_AUTO_FALLBACK` + `runtime-endpoint.json` + UDP 真实端口广播与启动脚本空闲端口自动回退（`BL-PORT-1`） | `DONE` | [PR #92](https://github.com/Surtr42u/qimeng-media/pull/92) (`061ef641`) | `0030` | `master@061ef641`：`ci` [`50617960820`](https://github.com/Surtr42u/qimeng-media/actions/runs/50617960820) 7/7 ✓、`docs` [`50617960728`](https://github.com/Surtr42u/qimeng-media/actions/runs/50617960728) 2/2 ✓、`build-pc` [`50618017873`](https://github.com/Surtr42u/qimeng-media/actions/runs/50618017873) ✓、`build-apk` [`50617988349`](https://github.com/Surtr42u/qimeng-media/actions/runs/50617988349) ✓、`build-desktop` [`50617992649`](https://github.com/Surtr42u/qimeng-media/actions/runs/50617992649) ✓；`verifier` 0 缺陷；2026-12-21 已完成 PC（后台常驻 + schema 30 + 自动避让 8420）、桌面壳静默安装与真机 `NX721J` 覆盖装机 |

#### 未完成事项入口（均已转延后 / 仓外）

- **`OBS-2`**（P1，`DEFERRED`）：Android 视频卡死取证与根因修复 — 按用户 2026-12-21 拍板，不再单独阻塞做手动复现，依赖已装机的 `BL-DIAG-1` 自动诊断上报在日后若复现时抓取现场后再修 → 见 **§7**
- **§8 后续体验、MCP 与诊断待办池**：仓内全部待办与 `BL-PORT-1` 已在 [PR #92](https://github.com/Surtr42u/qimeng-media/pull/92)（`master@061ef641`）合入并完成三端装机；仅剩仓外 `shiguang-bot` 仓库项（`BL-MCP-4`、`bot_recent_groups`）→ 见 **§8**

---

## 3. 现行冻结架构裁决与风险补丁（`D-11`、`D-13`–`D-15`、`D-19`、`D-21`–`D-23`）

以下裁决均已在对应阶段源码核实与真机实测基础上拍板。子代理实施相关模块时**必须逐条落实，不得私自更改**。

> 已随 Phase 1–5 全绿合入 `master@fe7afaae` 并落地为现行实现的早期裁决（`D-01`–`D-10`、`D-12`、`D-16`–`D-18`、`D-20`）已完整归档至 [`docs/history/REFACTOR-PHASE-1-5.md`](REFACTOR-PHASE-1-5.md#2-phase-15-已结项架构裁决归档)；下文保留其核心不变量速查入口及全部在途/跨阶段现行裁决。

| 编号 | 生效阶段 | 裁决主题 | 具体执行口径与源码依据 |
|---|---|---|---|
| `D-01`–`D-10` / `D-12` / `D-16`–`D-18` / `D-20` | Phase 1–5（已结项归档） | **已落地核心不变量速查** | 详见 [`history/REFACTOR-PHASE-1-5.md`](REFACTOR-PHASE-1-5.md#2-phase-15-已结项架构裁决归档)。后续改动不得回退已落地底线：退役 scope 平滑兼容（`D-01`）、`maintenance` 队列已拆除且 `0023` 留存（`D-02`）、原子热备 `.sha256` 与 `restore-snapshot`（`D-03`）、Android `image_cache_nas` + `image_cache_original_nas` 双池隔离（`D-04`/`D-20` #5，调度与渲染由 `D-23` 升级）、`v5` `1024px` 单档缩略图（`D-05`）、`searchtoken` 尾数分词（`D-06`）、LAN ↔ Tailscale 主/备白名单与 `/api/v1/instance` 校验（`D-07`）、`bgbudget` 三级让路与 `ingest-local` 大小快路径（`D-08`/`D-09`）、`file_intents` 仅存进行中意图与双 `os.Root`（`D-10`）、`explicit` 出处/角色防覆盖与跨出处同名角色消歧（`D-12`）、研究显式代理 fail-closed（`D-17`）、MCP 19 工具两层漏斗与 Go 批量/魔数原语（`D-16`/`D-18`）。 |
| `D-11` | Phase 4 / 持续生效 | **重复文件合并红线（COS 隔离 + `view_events` 例外 ADR + 字幕联动）** | ① **跨库类型隔离**：合并端点强制要求被合并资产同属相同 `library.kind`（`normal` 只合 `normal`，`cos` 只合 `cos`），杜绝 COS 作者污染常规库分区（见 [`facets.sql`](../../server/internal/store/queries/facets.sql)）；跨 kind 重复仅在体检页只读展示提示。② **事件与统计守恒**：[ADR-0059](../adr/0059-同指纹重复合并与浏览事件归并例外.md) 明确授权「显式人工触发的同指纹合并」为 `view_events` 受控改写归属的唯一例外；`asset_merges` 记录不可篡改审计痕与幂等键；合并事务内迁移 `view_events.asset_id` 后**按事件重算 `keep_id` 的 `asset_daily_stats`**（禁止直接相加聚合行破坏同会话当日去重）；同步并集 `asset_tags`/`asset_authors`（刷新作者 TXT 作品行）/`likes`/`favorites`/`timeline_tags`/`daily_shown`/`last_position_seconds`。③ **外挂字幕联动**：体检接口返回 `subtitleCount`/语言列表；合并、原件替换或改名涉及 [`5  字幕`](../../server/internal/subtitle/subtitle.go) 时，明确校验并随动迁移不冲突的同语言字幕，避免静默失联。 |
| `D-13` | Phase 6 | **视觉相似去重直接复算 `1024px` 缩略图** | Phase 6 计算 dHash/pHash **直接读取 Phase 2 生成的 `1024px` WebP 缩略图**并用纯 Go 解码计算，静图与视频一次全覆盖、不重读原件、不额外启动 ffmpeg 子进程；Web 体检页「相似图候选」仅提供人工审阅合并/替换，严禁自动删原件。 |
| `D-14` | Phase 7 | **服务端包整理守住纯函数门禁、按收益务实收口** | 合并包时保持 `recommend`/`stats`/`authoring`/`sourcematcher` 纯算法零 IO 边界，同步维护 [`purity_test.go`](../../server/internal/architecture/purity_test.go) 与 `depguard`；优先合并确实细碎的领域组（如 `author*`、`thumbnail*`），不为凑包数制造无意义的大范围搬移噪音。 |
| `D-15` | 全阶段 | **代码规范、简洁性与架构清晰度强制门禁** | 所有执行 Worker 必须严守 [`AI_README_FIRST.md`](../../AI_README_FIRST.md) 代码规范与卫生约束：① 单职责与规模警戒线（Go 函数 ≤100 行 / 文件 ≤600 行、React 渲染 ≤300 行 / 文件 ≤500 行、无无谓过度抽象）；② 零死代码、零注释掉的废弃块、零裸魔法数（常量/config 具名并注单位）；③ 错误处理清晰显式、早返回减少深嵌套、中文注释解释“为什么/契约”而非复述代码；④ 禁止在 `httpapi` 堆业务编排或在 UI 复制服务端规则。`verifier` 必须把代码洁净度、可读性与架构边界作为阻断级审查项，不达标直接打回重构。 |
| `D-19` | Phase 5–7 | **导出备份与外挂字幕目录拓扑不变量** | 文件导出备份（含阅读/数据导出、作者镜像）与外挂字幕**严格沿用既有「`<库根父目录>` 同级编号目录结构」**（如既有的 `1  阅读记录`、`4 作者`、`5  字幕/<库名>/...` 与现有相对拓扑约定），**严禁另建分散或隐藏的新存储根路径**，确保用户随时在原目录树下直观找到所有数据、备份与字幕。 |
| `D-21` | Phase 6.5 | **Web 搜索叠加保态与全链路文件名自然序** | ① **Web 搜索保态（`P6.5-1`）**：将 `SEARCH_PATH = '/app/search'` 纳入 [`AssetOverlayGroupLayout`](../../web/src/components/layout/AssetOverlayGroupLayout.tsx) 与 [`OVERLAY_LIST_PATHS`](../../web/src/lib/route-keys.ts)，叠加期冻结 `activeSearch`、`partition`/`type` 同步 URL，点卡注入批次快照补齐上一件/下一件。② **自然序（`P6.5-2`）**：新建纯 Go `natsort`（数字自然序 + ASCII 大小写不敏感 + 原始名 tie-break，零拼音重依赖）注册确定性 SQLite 函数 `qimeng_natural_sort_key(file_name)` 接通 `browse.sql` `sort='name'`（零 Migration，兼容 Keyset 游标），同步目录树、作者作品与 Web 目录预览。 |
| `D-22` | Phase 6.5 | **Web 与 Go 服务端纯内网零改动提速边界** | **必做（`P6.5-3`）**：PC/Web 端**不做 `1024px` 垫底**（直出原图）；卡片 `pointerdown` 预取 + 邻图 `N+1`/`N-1` 受控预载/`img.decode()`；多标签页 `BroadcastChannel` 共享 SSE；原图 URL 附 `v=content_version`（**严守 ADR-0027 `private, max-age=<ttl>`，禁改 1 年 `immutable`**）；`media.go` 缩略图命中去双读盘（不跳过原件复核）；评估 `scanner` 温和接 `bgbudget` 与 NAS TCP 调优文档。<br>**明确不做/延后**：JS 3 槽队列、Worker `ImageBitmap` LRU、AIMD/SSE `server_pressure` 反压、PC 自签 CA；**严禁删 Android `P5-6` 双池缓存设置**。 |
| `D-23` | Phase 6.5 | **Android 智能自适应调度、原图 1:1 瓦片渲染与无遮挡直出** | 基于 §7.6 双频实测 12 条根因，**原图画质 100% 零让步**（已合入 §2.2 Phase 6.5 / PR #90）：① 覆盖 Coil 3 默认 4096 静默缩图（`maxBitmapSize(ORIGINAL)`），`StatusBarLuminance` 解耦至缩略图/小缩样并在上屏后异步采样，`≤4096px` 恢复 `allowHardware(true)`（且已知精确尺寸时跳过冗余文件头探测），`>4096px` 静态图落地本地原件 `BitmapRegionDecoder` 1:1 像素瓦片渲染（`open` 并行建索引与解底图、每块 `≤1024px`、120 Hz GPU），动图走 `AnimatedImageDecoder`；② **详情原图直出、无 `1024px` 缩略图垫底、无进度圈遮挡**（2026-12-14 真机 `NX721J` 热修 `hotfix/android-playback-image-thumb-20261214` 增补：用户拍板去掉 `OriginalLoadingOverlay` 加载圈且不恢复缩略图垫底，加载期保持干净舞台底色、原图就绪直接 1:1 上屏；同步升级 `OriginalFileStore` 256 KiB 流读/默认零进度回调、`tryMemoryCacheHit` 补 `memoryCacheKey(stableKey)`、`DetailPreloadPolicy` 放宽至 `16 MiB / 64 MiB` 像素覆盖 10 MB 高清图）；③ 搭建 `SchedulingSignals`（EWMA 带宽 + Native/`onTrimMemory` + 交互态）与 `Lane P0`–`P3` 抢占，网格 `PrefetchDiskProbe` 短路且高速 Fling 仅暂停后台 `P2/P3` 预取不阻断可见 `AssetCard` 出图（`QimengThumbnail` 暂停态仅 `networkCachePolicy(DISABLED)` 保缓存 0 灰块），`MemoryCache` 封顶（Strong ≤128/64 MiB）且 `TRIM_MEMORY_UI_HIDDEN` 改 `TRIM_HALF` 保热点缩略图，打点改前台协程防抖合并，清理冗余详情/facets 请求；④ 海报态零 `ExoPlayer`，全局单实例复用池 + 共享 `OkHttpDataSource` + `AdaptiveVideoLoadControl` 显式实现全部 `LoadControl` 方法（禁止 Kotlin 委托遗漏 Java `default` 方法导致 `getBackBufferDurationUs` 崩溃）及 `24~32 MiB` 硬顶自适应缓冲；同步保留 `P5-6` 双池设置。 |

---

## 4. 新阶段任务卡槽位（Phase 1–7 已结项清理）

> **Phase 1–5** 详细任务卡已归档至 [`docs/history/REFACTOR-PHASE-1-5.md`](REFACTOR-PHASE-1-5.md#3-phase-15-模块化任务卡与交付记录归档)；**Phase 6、Phase 6.5、Phase 7 与 PR #88–#90** 均已合入 `master@bbc0eb50`，原逐卡正文的核心结论、关键边界与 CI 凭证已浓缩回填至 **§2.2 总表**（架构不变量保留在 **§3**），此处不再保留已完成的冗余待办清单。后续从 **§8** 拆解正式任务卡时在此新增。

---

## 5. 主代理调度 SOP 与子代理标准模板

### 5.1 单个模块的标准执行闭环

```text
主代理读任务卡并前置探路（定位精确路径、既有权威函数/SQL 约束、ADR 与 D-xx 裁决）
   ↓ 更新 §2 状态为 IN_PROGRESS，按任务属性选择编排模式（Orchestrator/Subagent/boost/swarm）与模型（Neon 高 / Helium 极高）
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
【模型与工作区】模型：<Neon 高（Gemini 4 Neon，高思考强度）/ Helium 极高（Gemini Helium，极高思考强度）>；工作区：workspace:"share"；分支：<基于当前 HEAD 新建分支>；复用边界：<仅承接本卡 / 接续同子系统第 N 张卡（≤2–3 中长或 ≤4 短任务）；严禁私自降档用户锁定的思考强度>。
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
- ❌ 不推翻已落库的历史数据库迁移（`0001`–`0030`，下一可用 `0031`）与已迁入的个人历史浏览/收藏数据

---

## 7. 稳定性与可观测性专项（仅剩 `OBS-2` 待取证；`OBS-1`/`3`/`4`/`5` 已合入）

> `OBS-1`（PR #86 `e507b707`）与 `OBS-3`/`OBS-4`/`OBS-5`（PR #89 `a72ff788`）的源码均已合入 `master`（核心交付与边界见 **§2.2**），已完成任务卡正文已清理；本节仅保留 **待办 `OBS-2`** 及仍具参考价值的后端基线/取证说明。

### 7.1 现行基线与已合入结论速记

- **后端基线**：[`server/cmd/qimeng/main.go`](../../server/cmd/qimeng/main.go) 未设全局 HTTP `ReadTimeout`/`WriteTimeout`（仅 SSE 单帧写截止 15s），不存在“固定超时掐断长视频流”配置；2026-12-07 升级时唯一 ERROR（`Dirty database version 28`）系并发启动同一 `DataDir` 竞争，运行库早已恢复 clean。
- **`OBS-1` 已合入（PR #86）**：根因为 `LikeMutationTracker` 5 分钟 TTL、`ServerEventConsumer` 不区分 `library.changed` 的 `MetadataOnly: true` 及 SSE 重连无条件 +1；已改为区分 `metadataOnly` 与资产集合变化（待真机回归）。
- **`OBS-5` 注意事项（PR #89）**：[`server/internal/aiauth/scope.go`](../../server/internal/aiauth/scope.go) 的 `retiredScopes` 是 `D-01`/`D-02` 兼容必需代码，重启 Go 不会消除存量 WARN；若旧库仍打印退役 scope WARN，须执行 `qimeng ai-client clean-retired-scopes` / `POST /api/v1/ai-clients/clean-retired-scopes`（未知 scope 仍 fail-closed）。
- **`OBS-2` 当前状态**：`DEFERRED`（用户 2026-12-21 拍板：新版 APK 已内置 `BL-DIAG-1` 自动诊断上报，暂不做手动复现取证，待日后自动诊断捕获现场后再定位修复）。

### 7.2 剩余任务卡：`OBS-2`（已延后）

| 模块 ID | 优先级 | 任务 | 依赖 | 状态 |
|---|---|---|---|---|
| `OBS-1` | P1 | 首页返回刷新门修正（PR #86 `e507b707`，详见 §2.2） | — | `DONE`（已装机，待日常回归） |
| `OBS-2` | P1 | Android 视频卡死复现、取证与根因修复（logcat/ANR/dropbox/播放器状态） | `OBS-3` + `BL-DIAG-1` 已装机 | `DEFERRED`（待自动诊断命中） |
| `OBS-3` / `OBS-4` / `OBS-5` | P1/P2 | Android 异步错误上报、Go JSONL 轮转诊断暴露、退役 AI scope 清理（PR #89 `a72ff788`，详见 §2.2） | — | `DONE`（已装机） |

#### `OBS-2`：视频卡死取证与修复
- **改动范围**：`android/feature/detail/`（`VideoStage`/`BiliPlayerView`/全屏覆盖层）、`android/core/data/diagnostics/`、必要时服务端媒体流与 `bgbudget` 诊断字段。
- **核心任务**：在真机复现卡死，抓取 `logcat`、`dumpsys dropbox`、`dumpsys meminfo`、`dumpsys activity processes`、播放器状态（ExoPlayer state/buffer/decoder/surface 交接/全屏切换）；补充客户端面包屑；后端同步记录流请求与错误。**根因未证实前不得改播放器行为或宣称已修复。**
- **验收**：给出可复现步骤、卡死时刻的客户端/服务端证据、根因定位、修复后同场景回归；不新增 ANR/崩溃。

### 7.3 `OBS-2` 复现与取证步骤（用户现场执行）

1. 手机 USB 连接并授权 adb（禁止 `emulator-5554`）；`adb -s <真机序列号> logcat -c` 清缓冲。
2. 打开 App，连续播放多个视频，交替全屏/退出/返回，直到卡死；记录视频 ID、时间点、是否全屏、网络类型。
3. 卡死后立刻执行：
   - `adb -s <真机序列号> logcat -d -v time > logcat.txt`
   - `adb -s <真机序列号> shell dumpsys dropbox --print data_app_anr`
   - `adb -s <真机序列号> shell dumpsys dropbox --print data_app_crash`
   - `adb -s <真机序列号> shell dumpsys meminfo media.qimeng.app`
   - `adb -s <真机序列号> shell dumpsys activity processes | grep -i qimeng`
4. 服务端同步取证：`server/logs/`、`/api/v1/system/logs`、`/metrics`（管理员会话）、DB/WAL 大小与磁盘占用。
5. **设备未连接或未复现时只记录“未取得证据”，不得推断根因。**

### 7.4 `OBS-2` 收尾要求

收口时必须同时写清：① 确认/未确认情况及证据（时间、SHA、日志片段、设备/服务端状态）；② 改动范围与是否触发 `codegen.yml`/Migration；③ 精确复现步骤（真机序列号占位）；④ 脱敏日志/ANR/崩溃栈（无证据写“未取得”）；⑤ 同一 head 的云端 CI 与真机回归结论；⑥ 不写 8420 真库、不碰 `emulator-5554`、零敏感泄露。

### 7.5 2026-12-07 现场取证摘要（详录已归档）

> 完整原始取证详录（含 5 次 Surface 销毁/重建时间戳、设备内存/温度/LMK 读数、服务端 `/healthz`/`DB`/进程数据与忽略目录文件清单）已归档至 [`docs/history/PERF-AUDIT-20261207-20261211.md`](PERF-AUDIT-20261207-20261211.md#76-2026-12-07-现场取证结果参考不构成根因结论)。

- **核心结论（`master@fe7afaae` 真机 `NX721J` 实测）**：切换视频黑屏（最长 `9.72s` 空窗）由客户端 `SurfaceView`/`VideoStage`/`ExoPlayer` 冷建毁叠加引起，**无** Go 后端视频流错误、`PlaybackException`、ANR 或 Crash；App 峰值 RSS `386 MB`、系统曾记录 LMK 内存压缩但未杀进程；`OBS-2` 卡死未复现，仍待前台按 §7.3 补取 ANR 证据。

### 7.6 2026-12-11 双频（2.4 GHz / 5 GHz）真机调度深潜实证与 12 条根因闭环

> 完整双频对比基线表与 12 条源码级根因详录（真机 `NX721J` 2.4 GHz `130 Mbps` vs 5 GHz `866 Mbps`，`0 ANR / 0 Crash`，全脱敏）已归档至 [`docs/history/PERF-AUDIT-20261207-20261211.md`](PERF-AUDIT-20261207-20261211.md#77-2026-12-11-双频24-ghz--5-ghz真机调度深潜实证与-12-条根因闭环)。

- **核心实测瓶颈**：① 5 GHz 52~63 MB 原图耗时 `1.17~1.40s` 中 **~80%（~1.0s）耗在本地整图 CPU 软解**，且 100% 被 Coil 3.6.2 默认 `maxBitmapSize=4096` 静默缩图；② 无提示 `1024px` 占位致 3 次在原图到达前误划走；③ 视频无 `targetBufferBytes` 硬顶，5 GHz 90s 狂拉 `1,933 MiB`、单视频切走丢弃 `71~115 MB` LOS 堆垃圾，叠加 `768 MB×30%` 内存池与双份拷贝共触发多次 LMK；④ 与带宽无关的网格空解码（`196~256 HWUI/s`）、打点 SQLite/Worker 风暴（`2,378~3,945` 次）、`facets` 8 连发与冷启抢跑。
- **12 条根因任务卡归属**：
  - `P6.5-4a`：#1 网格无 `PrefetchDiskProbe` 空解码与无防护滚动/预取（注：旧 `paused=false` 属早期问题记录，PR #90 已恢复可见 `AssetCard` `paused=false` 并改由暂停态 `networkCachePolicy(DISABLED)` 保缓存，见 §2.2 PR #90）、#6 打点每事件唤起 WorkManager + 孤儿 `DeviceApplyWorker`、#7 详情绕过 60s 缓存/`PUT /progress` 双发自毁/死接口 `timeline-tags`、#8 `AlbumViewModel.loadFacets()` 8 连发、#9 冷启 0ms 盘扫抢跑（顺带闭环 §7.1 `OBS-1`）；
  - `P6.5-4b`：#2 `StatusBarLuminance` 耦合迫使原图全量软解致 CPU+GPU 双份 120 MB、#3 超大图整图 CPU 解码 ~1s 与 insets 抖动、#12 Coil 3 默认 4096 静默缩图与无提示缩略图占位；
  - `P6.5-4c`：#4 海报态建毁 `ExoPlayer`（46s 8 次）、#5 未接共享 `OkHttpDataSource` 与写死 `LoadControl`、#11 缺 `setTargetBufferBytes` 狂吸 1.93 GB / 115 MB LOS；
  - `P6-1`（P2-1）+ `P6.5-3`：#10 服务端 `media.go` 缩略图缓存命中双读盘与误唤醒 `phashBackfill.Notify()`。
- **落地后预期量化验收目标（对标 `P6.5-4` 回归）**：`>4096px` 原图 **100% 真 1:1 原始像素无损呈现**、原去缩略图占位改 `>150 ms` 进度环目标已由 **PR #90** 更新为移除加载圈（保持干净舞台底色 → 1:1 原图直出）；5 GHz 1~15 MB 原图 `50~180 ms`（预热 `0~30 ms`）、55~63 MB 巨图 JPEG/WebP 冷开 `250~500 ms`（PNG `550~950 ms`，预热 `0~50 ms`）；峰值 PSS `686 MB → 220~340 MB`（LMK `0 次`）；已落盘空解码归 `0`、SQLite 查询降 `95%~98%`、5 GHz 无效视频流量降 `65%~80%`（堆封顶 `24~32 MB`）、冗余元数据请求降 `60%~85%`。

---

## 8. 后续体验、MCP 与诊断待办池（2026-12-19 用户反馈，待技术选型与排期）

> **定位与现状对齐**：本节汇总 2026-12-19 用户实测反馈（基于 `master@bbc0eb50` 核查源码，PR #89 `a72ff788` 与 PR #90 `bbc0eb50` 已合入），**专门先把“实际痛点、代码根因、用户拍板口径与未定选型”写清楚，避免后续 AI 误解需求或描述漂移**。除非下方标注「已拍板」，其余技术方案均标为「待选型」，需在正式派发编码前确认。
>
> **状态（已合入并装机）**：仓内全部待办（`BL-MCP-1/2/3/5(本仓)/6`、`BL-DUP-1/2/3`、`BL-NAV-1`、`BL-AND-1`、`BL-DIAG-1`、§8.7 全部 6 项及 **`BL-PORT-1` 端口占用/保留段自动切换空闲随机端口**）已在 [PR #92](https://github.com/Surtr42u/qimeng-media/pull/92) 合入 **`master@061ef641`**（schema **`0030`**），主干云端门禁与三端出包全绿（`ci` [`50617960820`](https://github.com/Surtr42u/qimeng-media/actions/runs/50617960820) 7/7 ✓、`docs` [`50617960728`](https://github.com/Surtr42u/qimeng-media/actions/runs/50617960728) 2/2 ✓、`build-pc` [`50618017873`](https://github.com/Surtr42u/qimeng-media/actions/runs/50618017873) ✓、`build-apk` [`50617988349`](https://github.com/Surtr42u/qimeng-media/actions/runs/50617988349) ✓、`build-desktop` [`50617992649`](https://github.com/Surtr42u/qimeng-media/actions/runs/50617992649) ✓），并于 2026-12-21 完成 PC 后台静默更新、Windows 桌面壳静默安装与真机 `NX721J` 覆盖装机；既有上游 `vite 8.3.4` 告警随 `vite 8.4.4` 升级收口；仓外 `shiguang-bot` 仓库项（`BL-MCP-4`、`bot_recent_groups`）不在本仓范围。

### 8.1 总览表（按域归属）

| 编号 | 归属端 | 主题（大白话） | 决定状态 |
|---|---|---|---|
| `BL-MCP-1` | 绮梦 MCP + Go 服务端 | 本机入库不可用时无法自检，AI 要靠读源码/环境变量才发现 | 需求明确，待定字段位置 |
| `BL-MCP-2` | 绮梦 MCP（或含 Go） | `asset.ingest(mode="upload")` 静默忽略元数据且只能单文件，容易误丢元数据并浪费调用次数 | **待技术选型** |
| `BL-MCP-3` | Go 服务端 | `ffprobe` 固定 5 秒超时被误报成 `INCOMPLETE_MEDIA`（「未完成/请重新下载」） | 需求明确，待定重试/错误码细节 |
| `BL-MCP-4` | 外部 `shiguang-bot` MCP（不在本仓） | `bot_align_files` 同名文件会选错 task；评论区手动下载（仅预览图无资源 task）缺线索 | 需求明确，须在外部仓库改 |
| `BL-MCP-5` | 绮梦 MCP + 外部 `shiguang-bot` MCP | 输出太长浪费 token：`asset_sequence_gaps` 与 `bot_recent_groups` 缺精简模式 | 需求明确（两侧分改） |
| `BL-MCP-6` | 绮梦 MCP 规则与指引 | `external_tg_inbox` guide 缺“AV 番号文件改走 `av_library`”跨场景分流提示 | 需求明确 |
| `BL-DUP-1` | Web 前端 | 重复/相似体检页进详情再返回，滚动位置跳回顶部 | 需求明确 |
| `BL-DUP-2` | Web 前端 | 重复/相似体检页不能直接翻页/切换对比同组其他文件，要反复退回重进 | 需求明确，待定交互形态 |
| `BL-DUP-3` | Go 服务端 + SQLite + Web | 缺少「允许/批准（忽略命中）」按钮，多差分图/视频会长期堆积 | **已拍板口径**（双Tab均支持、成对落库） |
| `BL-NAV-1` | Web 前端 + Tauri 桌面壳 | 彻查桌面端返回逻辑，解决“每加新页面就出现新返回怪行为”，统一返回交互 | **已拍板范围**（Web + Tauri 壳） |
| `BL-AND-1` | Android 客户端 | 点搜索后还要再点一次输入框才能打字，不能点开直接输入 | 需求明确 |
| `BL-DIAG-1` | Android 客户端 + Go 服务端 + Web/AI | 偶发难以复现的卡顿与异常，需更详细自动抓取并**自动打包上传** Go 后端留存 | **已拍板触发方式**（自动上报） |

---

### 8.2 MCP 指引与入库工具断层（`BL-MCP-1`～`BL-MCP-6`）

> 总体评价（用户转述实测）：规则文本本身清晰（7/10），`guide("external_tg_inbox")`、`bot_health`/`health_check`/`bot_align_files`、`dryRun` 与回读校验体验好；真正浪费 token 和步骤的是下面 6 处断层。

#### `BL-MCP-1`：本地入库前置条件不可自检
- **实际痛点**：当前机器未配置 `QIMENG_TG_INBOX_DIR`、`QIMENG_TG_STAGING_DIR` 与 Go 服务端 `QIMENG_INGEST_LOCAL_ROOTS`，AI 端 `QIMENG_AI_STORAGES` 只映射了媒体库根。`local` 批量入库其实用不了，但工具没有直接提醒，AI 被迫翻了大量源码、MCP 配置和进程环境才改走 `mode="upload"`。
- **已核实代码位置**：
  - [`tools/ai_maintenance/tools_core.py`](../../tools/ai_maintenance/tools_core.py)（`health_check` 当前只调 `env_paths.describe_env_status(ctx.env)`，看不到 Go 服务端进程有没有配 `QIMENG_INGEST_LOCAL_ROOTS`）
  - [`server/internal/config/config.go`](../../server/internal/config/config.go)（读取 `QIMENG_INGEST_LOCAL_ROOTS`）
  - [`tools/ai_maintenance/env_paths.py`](../../tools/ai_maintenance/env_paths.py)
- **目标需求**：
  1. `health_check` 返回明确的 `localIngestReady` 布尔结论及脱敏警告（例如“服务端未配置本机入库读根”，严禁回显真实本机路径）；
  2. `external_tg_inbox` guide 在检测到相关变量未配置或不可用时，直接说明可回退到 `mode="upload"`。
- **待定细节**：`localIngestReady` 是放进现有 `/api/v1/system/diagnostics` 还是 `/api/v1/readyz`/`/api/v1/healthz`（需兼顾 AI read scope 与脱敏要求）。

#### `BL-MCP-2`：`asset.ingest(mode="upload")` 静默忽略元数据且只能单文件
- **实际痛点**：guide 容易让人以为 `asset.ingest` 一次就能传 `source`/`characters`/`tags`/`authorIds`/`newAuthorNames`；但实际上 `mode="upload"` 只处理路径、文件名和目录，其他元数据会被**静默丢弃**（入库后变成默认 `source="其他"`），而且每次只能传 1 个文件。结果 6 个视频被迫执行 `6 次 upload + 6 次 asset.update = 12 次调用`。
- **已核实代码位置**：[`tools/ai_maintenance/tools_ingest_v2.py`](../../tools/ai_maintenance/tools_ingest_v2.py)（`_upload_ingest` 仅读取 `path`/`fileRef`/`fileName`/`directory`/`duplicatePolicy`，完全忽略 `_METADATA_KEYS` 其余字段）。
- **目标需求**：消除“按 guide 传了元数据却不报错、静默丢失”的陷阱，并让多文件兜底上传流程更透明。
- **候选方案（待技术选型，未拍板）**：
  - 方案 A（最小改动）：`mode="upload"` 收到初始元数据字段时直接拒绝报错，明确提示“改用 `mode='local'` 或上传后调用 `asset.update`”；
  - 方案 B（MCP 串联）：先 `upload` 拿 `assetId`，再自动调用 `asset.update` 写入元数据并回读校验（需明确定义“上传成功但元数据写入失败”的半成功返回与重试语义）；
  - 方案 C（扩服务端协议）：扩展 Go 上传接口一次性接受初始元数据（改动最重，涉及 OpenAPI/SDK/服务端）。

#### `BL-MCP-3`：`INCOMPLETE_MEDIA` 把探测超时误报成文件截断
- **实际痛点**：完整且经 `ffmpeg` 全片解码零错误的视频（约 27 MB）首次上传时返回 `422`：「视频容器探测超时（文件可能未完成写入或磁盘无响应）」，重试立刻成功。磁盘或 CPU 稍忙就误判为半截文件，且下游提示引导“重新下载/等待下载完成”，容易误导 AI。
- **已核实代码位置**：
  - [`server/internal/filing/completeness.go`](../../server/internal/filing/completeness.go)（`videoProbeTimeout = 5 * time.Second`；`ProbeVideoContainerCompleteWithBin` 在 `context.DeadlineExceeded` 时直接包装成 `IncompleteMediaError`）
  - [`server/internal/mediawrite/ingest_local_batch.go`](../../server/internal/mediawrite/ingest_local_batch.go)（统一返回 `INCOMPLETE_MEDIA` 与「请等待下载完成后重试」）
- **目标需求**：
  1. 区分“探测超时（可重试）”与“真实容器截断/损坏”，避免误导 AI 去重新下载；
  2. 考虑超时后短重试一次，或适当放宽探测超时（具体阈值/是否拆新错误码待设计时确认）。

#### `BL-MCP-4`：外部 `bot_align_files` 重名文件选错 task & 评论区文件缺线索
- **仓库归属注意**：`bot_health`、`bot_align_files`、`bot_recent_groups` **不在 `qimeng-media` 仓库内**，属于外部 `shiguang-bot` MCP（按松耦合边界，禁止把外部机器人源码/Token/私人组名写入本仓）。本条记录为外部仓库联动待办，避免后续 AI 在本仓空找。
- **实际痛点**：
  1. **重名文件误匹配**：同一组存在两条同名视频 task 时，工具只按文件名命中了第一个 task，但实际下载文件字节数匹配的是另一条 task；且 `candidates` 只返回 `group_id`/`task_id`/文件名，不带各自 `card_size`，被迫直接查机器人 SQLite 才能确认。
  2. **评论区手动下载文件（边界）**：对应组里只有预览图、没有资源 task，`bot_align_files` 直接标为 `unmatched`，只能人工翻 caption 关键字对照。
- **目标需求（待在外部 `shiguang-bot` 仓库实施）**：
  1. `bot_align_files` 优先按「文件名 + 文件大小」双命中排序，`candidates` 附带 `card_size` / `matched_size`；
  2. `unmatched` 项尽量附带相似预览组的 caption 线索，减少人工翻库。

#### `BL-MCP-5`：长结果缺精简模式（浪费 token）
- **实际痛点**：
  1. `asset.sequence_gaps`：有时只想拿一个 `next` 编号，却把 20–26 条完整资产列表（`assetId`/`relPath`/字幕数）全部返回，连续调用几次占掉大量输出 token。
  2. `bot_recent_groups`（外部 `shiguang-bot`）：把每个预览图空项也全部返回，实际通常只需要资源项与摘要。
- **已核实代码位置**：[`tools/ai_maintenance/tools_organize.py`](../../tools/ai_maintenance/tools_organize.py)（`asset_sequence_gaps` 原样透传 Go 响应，无精简开关）。
- **目标需求**：
  1. 绮梦本仓：`asset.sequence_gaps` 增加 `compact: true`（是否设为默认待确认），精简模式仅返回 `{existing, gaps, next, total}`；
  2. 外部 `shiguang-bot`：`bot_recent_groups` 增加 `resourcesOnly: true` / `summary: true` 过滤预览图空项。

#### `BL-MCP-6`：`external_tg_inbox` guide 缺跨场景 AV 分流提示
- **实际痛点**：`external_tg_inbox` 只说了常规媒体库入库，未提示“按来源/番号特征属于未建库独立 AV 目录的视频，不要混入常规媒体库，应转看 `av_library` guide”。
- **已核实代码位置**：[`tools/ai_maintenance/guides.py`](../../tools/ai_maintenance/guides.py) 与 [`tools/ai_maintenance/rules.json`](../../tools/ai_maintenance/rules.json)（注意 `render_guide` 优先读取 `rules.json['sceneGuides']`，**两处必须同步更新**，且遵守单次返回 ≤ 2 KB UTF-8 预算）。
- **目标需求**：在 `external_tg_inbox` 规则中补一句清晰的 AV 番号分流指引，指向 `guide("av_library")`。

---

### 8.3 哈希 / 重复体检页查阅与处理体验（`BL-DUP-1`～`BL-DUP-3`）

> 对应页面：`/app/maintenance/duplicates`（[`web/src/pages/DuplicatesPage.tsx`](../../web/src/pages/DuplicatesPage.tsx)）。

#### `BL-DUP-1`：点进详情再返回会跳回顶部
- **代码根因（已核实）**：`MAINTENANCE_DUPLICATES_PATH` 不在 [`OVERLAY_LIST_PATHS`](../../web/src/lib/route-keys.ts) 与 [`AssetOverlayGroupLayout`](../../web/src/components/layout/AssetOverlayGroupLayout.tsx) 内；点击某条资产跳详情会卸载 `DuplicatesPage`，返回后不仅丢失滚动位置，还可能丢失已展开页数/筛选状态（`kindFilter`、`similarFilters` 目前都在组件 `useState` 里，只有 `tab` 在 URL）。
- **目标需求**：从「同指纹重复」或「相似图候选」任一项点入详情再返回时，保留原来的滚动位置、当前标签页、筛选条件与已加载页数（需与 `BL-NAV-1` 统一返回/保态方案协同设计）。

#### `BL-DUP-2`：不能直接连续对比/翻看同组其他文件
- **代码根因（已核实）**：[`SimilarDuplicateAssetRow.tsx`](../../web/src/components/maintenance/SimilarDuplicateAssetRow.tsx) 与 [`DuplicateAssetRow.tsx`](../../web/src/components/maintenance/DuplicateAssetRow.tsx) 的 `<Link to={assetDetail(item.assetId)}>` 均**未传递** `{ ids, index }`（`AssetNavState`）批次上下文；因此点进第 1 张看细节后，想看第 2 张只能退出→滚动找到→再点进去，非常麻烦。
- **目标需求**：让用户在同一重复组 / 相似组内能顺滑连续查看和对比多份文件。
- **待定交互细节**：优先落地「点进详情时带入同组 `ids/index`，直接用上一件/下一件连续翻看对比」（与现有详情查看器一致），并评估是否额外在体检页内提供并排原图/信息对比弹层。

#### `BL-DUP-3`：增加「允许 / 批准（忽略命中）」选项（已拍板核心口径）
- **实际痛点**：图片或视频经常存在多差分版本，感知哈希（dHash/pHash）或特意保留的同文件会被反复命中；没有「允许/批准」入口的话，后期列表会越积越多，真正需要处理的新重复反而会被淹没。
- **已核实库表**：[`server/migrations/0029_asset_perceptual_hash.up.sql`](../../server/migrations/0029_asset_perceptual_hash.up.sql) 目前只有 `asset_perceptual_hashes`，尚无忽略/白名单记录表；下一可用迁移编号为 **`0030`**。
- **用户已拍板口径**：
  1. **覆盖范围**：「相似图候选（dHash/pHash）」**与**「同指纹重复（SHA-256）」**两个标签页都要提供「允许 / 批准（忽略）」操作**；
  2. **落库粒度**：底层按**成对资产**（`assetA ↔ assetB`，规范有序）持久化存储，避免整组粗粒度忽略把以后新增的第 3 份疑似重复也一起藏掉；UI 可按需提供“忽略当前pair”和“一键允许整组（底层展开为成对记录）”。
- **待选型/补充确认细节**：
  - 当成对中任一文件被无损替换（`content_version` / 哈希变化）时，是否自动失效并重新提示（推荐失效重提示，避免漏检）；
  - 是否需要「查看已允许 / 撤销允许」列表入口、以及 MCP `duplicate.manage` 是否同步透出/支持过滤；
  - 严守红线：「允许/忽略」仅影响重复体检展示，绝不修改或删除任何真实资产或关联数据。

---

### 8.4 桌面端返回逻辑全面排查与统一（`BL-NAV-1`）

- **实际痛点**：每次新增页面或子功能，返回逻辑就会出现不一致或反直觉的行为，怀疑各个页面都是各自写死返回逻辑，缺乏统一交互规则。
- **已核实代码根因（确实各自为政，共 6 处分散机制）**：
  1. **侧栏全局返回**：[`use-sidebar-back.ts`](../../web/src/hooks/use-sidebar-back.ts) 维护最多 64 条 `location.key` 栈并调 `navigate(-1)`（无前序历史时回落 `/app/home`）；
  2. **管理子页返回**：[`ManagePageHeader.tsx`](../../web/src/components/manage/ManagePageHeader.tsx) / [`manage-origin.ts`](../../web/src/lib/manage-origin.ts) 只认 `?from=service`（回 `/app/maintenance`），其余一律硬编码回 `/app/maintenance/files`，不认真实来源页；
  3. **列表叠加保态仅限 4 页**：[`AssetOverlayGroupLayout.tsx`](../../web/src/components/layout/AssetOverlayGroupLayout.tsx) + [`route-keys.ts`](../../web/src/lib/route-keys.ts) 只包含 `home`/`albums`/`mine`/`search`；[`AppShell.tsx`](../../web/src/components/shell/AppShell.tsx) 仅在 `backdrop === listKeyFromPath(pathname)` 时跳过 `scrollTo(0, 0)`，其余如 `duplicates`/`collection`/`ranks`/`authors`/`data` 返回时行为各异或直接丢滚动/筛选态；
  4. **编辑页返回硬编码**：[`AssetEditPage.tsx`](../../web/src/pages/AssetEditPage.tsx) 写死 `assetId ? navigate(assetDetail(assetId)) : navigate(-1)`，可能把浏览历史叠重并丢失原本详情页的底衬上下文；
  5. **榜单页返回硬编码**：[`RanksPage.tsx`](../../web/src/pages/RanksPage.tsx) 写死 `<Link to="/app/data?...">`；
  6. **弹层/`Esc` 与桌面壳按键缺乏统一优先级**：[`image-viewer.tsx`](../../web/src/components/media/image-viewer.tsx)、[`FullscreenTransition.tsx`](../../web/src/components/media/FullscreenTransition.tsx) 与各 Dialog 各自监听关闭，没有统一的“最顶层先关”返回/关闭栈；Tauri 桌面壳（[`desktop/src-tauri/src/main.rs`](../../desktop/src-tauri/src/main.rs)）目前没有任何鼠标侧键或 `Alt+←` 返回适配。
- **用户已拍板范围**：**Web 前端统一返回交互与保态机制 + Tauri 桌面壳核查鼠标侧键与 `Alt+←`**。
- **目标需求（设计时细化）**：
  1. 梳理并画清全站页面与弹层的层级地图（最顶层弹层/全屏查看器 → 详情叠加层 → 子页 → 主导航页 → 首页终点）；
  2. 统一「左上角/页内返回按钮」「侧栏返回」「浏览器后退」「`Esc`」「Tauri 桌面壳鼠标侧键 / `Alt+←`」的语义与优先级，避免出现“点了返回反而压入新历史记录”或“不知道会跳回哪页”；
  3. 让新增页面只需接入统一契约即可天然获得正确的返回目的地、滚动位置与筛选保态，不再各写一套硬编码。

---

### 8.5 Android 搜索点击即输入（`BL-AND-1`）

- **实际痛点**：每次在 App 里点搜索进入搜索页后，还要再点一次输入框才能弹出键盘开始输入，不符合“点搜索直接就能打字”的直觉。
- **已核实代码根因**：[`SearchScreen.kt`](../../android/feature/search/src/main/java/media/qimeng/app/feature/search/SearchScreen.kt) 中 `focusRequester.requestFocus()` 与 `keyboardController?.show()` **仅在两个地方调用**：结果态点按搜索栏（`currentOnFieldTap`）和点 `×` 清空按钮；**首次无词进入 `SearchPhase.EMPTY` 入口态时从未自动聚焦拉起键盘**。
- **目标需求**：
  1. 从首页/主入口无词点击搜索进入 `SearchScreen`（`EMPTY` 态）时，自动聚焦输入框并弹出软键盘，做到点一次就能直接输入；
  2. **边界保护**：从标签/外部深链带 `initialQuery` 直达结果态时**不要**自动弹键盘遮挡结果；从详情页返回搜索结果态也不要误弹键盘；同时注意真机软键盘弹出时机（避免首帧未挂接导致 `requestFocus` 失效）。

---

### 8.6 Android 偶发卡顿与异常详细抓取 + 自动打包上传 Go 后端（`BL-DIAG-1`）

- **现状对齐（`PR #89` / `OBS-3` 已合入 `master@bbc0eb50`）**：
  - Android **已有**基础诊断框架：[`ClientLogRecorder.kt`](../../android/core/data/src/main/java/media/qimeng/app/core/data/diagnostics/ClientLogRecorder.kt)（本地环形盘缓冲 500 条 / 512 KiB，异步落盘，崩溃时 `recordSync` 同步落盘，指数退避上传 `POST /api/v1/client-logs`）、[`MainThreadWatchdog.kt`](../../android/core/data/src/main/java/media/qimeng/app/core/data/diagnostics/MainThreadWatchdog.kt)（仅主线程完全卡死 **`≥ 2.5s` / `≥ 5s`** 时采集一次堆栈，冷却 **60s**）、[`PlayerBreadcrumbTracker.kt`](../../android/core/data/src/main/java/media/qimeng/app/core/data/diagnostics/PlayerBreadcrumbTracker.kt)（仅保留最近 **20 条 / 256 字符**快照）；
  - Go 服务端 [`clientlogs.go`](../../server/internal/httpapi/clientlogs.go) 已有 `POST/GET /api/v1/client-logs`（存 `kv_settings` 环形缓冲 1000 条，单批 1~50 条，单条 ≤2000 字，限速 60 次/分）及 AI 只读查询 `health.check(includeClientLogs=true)`。
- **为什么现有能力还抓不住“偶发、难以复现的卡顿和问题”**：
  1. **短卡顿/掉帧盲区**：100 ms～2.4 s 的偶发掉帧、滑动卡顿、慢图解码、慢接口、短暂播放缓冲停顿都低于 2.5 s 阈值，**完全不会触发上报**；
  2. **上下文太短太碎**：20 条 / 256 字符快照还原不了“卡顿前到底点了什么、从哪页切到哪页、哪几个请求/图片/播放器动作撞在一起、内存水位与 GC 怎样”；
  3. **载体受限**：目前只能发单条短文本进 `kv_settings`（1000 条封顶，易被普通错误挤掉），没有“事件触发时打包一份完整时间线快照”上传到 Go 后端独立留存的通道，每次排查仍依赖连手机或反复复现。
- **用户已拍板触发方式**：**无需手动操作**，App 检测到微卡顿 / 异常 / 播放卡滞 / 严重慢请求后，**自动打包诊断上下文上传到 Go 后端留存**（供 Web 维护页与 AI 直接调阅，免去查手机和反复复现）。
- **目标需求与硬边界（待设计选型）**：
  1. **更细的采集面**：补充主线程微卡顿 / 掉帧（如 `FrameMetrics` / `JankStats` 或同类轻量方案）、网络慢请求/失败摘要、图片加载/解码慢事件、播放器状态与缓冲停顿轨迹、页面路由切换轨迹、内存水位/`onTrimMemory`；
  2. **事发前上下文打包**：触发事件时附带事件前一段时间内的滚动面包屑时间线（替代仅 256 字符的极短快照），以及构建版本、revision、机型/API、网络类型；
  3. **自动上传防风暴与隐私红线**：必须有**冷却窗口、同因合并/去重、单包大小上限、每日/每小时上传配额、后端磁盘保留上限与轮转清理**（避免刷爆流量与后端存储）；继续全量脱敏 Token、Cookie、Authorization、真实路径与设备序列号；
  4. **后端独立载入与查阅**：评估在 Go 后端独立目录/文件落盘保存诊断包（不撑爆 `kv_settings`），并提供受控查询/下载接口给 Web 维护页和 AI 只读工具读取。

---

### 8.7 文档审查顺带留下的未改动项与未提交文档（2026-12-19，大白话清单）

> **先用两句话说清楚当时是什么意思**：
> 1. **“40 个文档留在本地工作区、还没提交”**：今天已经把 40 个 `.md` 文档改好保存在你电脑里，静态检查也全通过了，只是**还没有执行 `git commit` 存进 Git 历史**；等你明天额度恢复后，决定“现在提交”即可（提交时要单独指定这 40 个 `.md`，**不要用 `git add -A`**，以免把原来的 3 个无关未跟踪文件混进去）。
> 2. **“有意未动的几项”**：审查文档时顺带发现了下面 6 处问题，它们不是普通说明文档，而是**程序代码、MCP 规则 JSON、接口契约 OpenAPI 或历史变更日志**。为了避免没跑测试就动代码、触发云端 SDK 重新生成、或违规改写旧日志，今天刻意没碰它们，先全部记在这里，明天按需要安排。

#### A. 本地待决定是否提交的文档

| 项目 | 当前状态 | 明天要做的事 |
|---|---|---|
| 40 个已对齐的 `.md` 文档（覆盖 `AGENTS.md`、`docs/`、`README` 等） | 已保存在本地硬盘，`check_docs.py` 与 `check_privacy.py --mode worktree` 均通过；**尚未 `git commit`** | 确认没问题后，只把这 40 个 `.md` 文件显式 `git add` 后提交；**跳过**原有 3 个未跟踪文件（`inv2.json`、`server/.zcode-server.pid`、`server/console-buffer-20261207.txt`） |

#### B. 刻意未动的代码 / 配置 / 接口 / 历史记录（6 项）

| 涉及文件 | 现在有什么问题（大白话） | 今天为啥没动 | 明天怎么处理 |
|---|---|---|---|
| [`tools/ai_maintenance/rules.json`](../../tools/ai_maintenance/rules.json)、[`tools/ai_maintenance/guides.py`](../../tools/ai_maintenance/guides.py)、[`tools/ai_maintenance/recipes/media.ingest.json`](../../tools/ai_maintenance/recipes/media.ingest.json) | 都是 MCP 运行时会直接读取的规则/导游卡/配方，存在多处与现状不一致：① `toolCatalog.version`（L616）仍写 `"2.0.0"`（现行是 `3.0.0` / `4.0.0`）；② `fields.authorProfile.requiredForPut`（L360）为空 `[]`，但 `openapi.yaml` `CreatorProfileWrite` 有 10 个必填项，且 `editableFields`（L361–377）漏列了 `remark`；③ `asset.trash` 与 `duplicate.manage`（L687–695）只标了 `"permission": "read"`；④ `rules.json["sceneGuides"]` 与 `guides.py` `SCENE_CARDS` 有 7/11 个场景的 `tools` 列表不一致（`author`、`duplicates`、`external_tg_inbox`、`organize`、`regular_ingest`、`subtitles`、`x_cos_archive`；其中 `subtitles` 在 `guides.py` 少了 `duplicate.manage`）；⑤ `rules.json` L490 把 `asset.ingest` 写进 `asset.upload` 说明，但 Go 端 `ingest-local/batch` 实际校验 `library.write`（见 `server/internal/httpapi/aiclient_admin_test.go:174`）；⑥ `recipes/media.ingest.json`（L16–22、L30–40、L52–62）在 `mode="upload"` 分支仍透传元数据（实际会被静默忽略）。 | 属于运行时行为数据，改了要配套跑 MCP 单测 | 明天与 **`BL-MCP-1` / `BL-MCP-2` / `BL-MCP-6`** 一起修（AV 分流指引也须同时改 `rules.json` 和 `guides.py`） |
| [`tools/ai_maintenance/mcp_server.py`](../../tools/ai_maintenance/mcp_server.py)（L24、L58、L212） | `QIMENG_AI_MCP_DOMAINS` 过滤时“始终保留的发现元工具”常量 `DISCOVERY_META_PREFIX` 与注释仍写着已退役的 `platform.*` 和 `files.storages`。 | 属于运行代码与过滤器常量，不属纯文档 | 核对实际工具过滤逻辑后，一并清理代码常量与注释并跑单测 |
| [`tools/ai_maintenance/versions.py`](../../tools/ai_maintenance/versions.py)（L32–34） | 仍留着 `P5-4b` 过渡注释以及旧版 `"2.0.0"` / `"3.0.0"` 兼容允许集合。 | 属于版本校验代码 | 确认没有旧规则包依赖后，随 MCP 收口一起清理 |
| [`api/openapi.yaml`](../../api/openapi.yaml)（L2872） | `thumbUrlMd` 字段注释还写着旧版 `512` 档且“`lg` 不在预生成范围”。 | 改 `openapi.yaml` 会触发 ADR-0009 流程（须走云端 `codegen.yml` 并回收 `api/sdk.lock`） | 等下次要改接口（或做 Phase 2b 清理 `thumbUrlMd`）时顺带修 |
| [`VideoStage.kt`](../../android/feature/detail/src/main/java/media/qimeng/app/feature/detail/VideoStage.kt)（L108–109） | 注释还写着旧版 `md` 512 档、`lg` 1024 不在预生成范围。 | 属于 Android 源码 | 等下次改详情播放器或做 Phase 2b 时顺带更新注释 |
| [`docs/CHANGELOG.md`](../CHANGELOG.md)（L1–22） | 最新两条记录（第 755、756 笔）还写着 PR #89、PR #90 “尚待合并”。 | 仓库规则禁止直接改写旧历史条目，且本会话没有这两条的云端 CI Run URL（不能编造） | 明天用 `gh` 补查 PR #89 / PR #90 的真实云端 CI Run URL 后，再按新事实补注“已合入 `master`” |
