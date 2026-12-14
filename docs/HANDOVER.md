# HANDOVER - 当前工作交接

> 只记录当前形态、最新装机/源码边界和下一步。能力缺口见 [能力地图](CAPABILITY_MAP.md)，架构见 [ARCHITECTURE](ARCHITECTURE.md)，规则按 [AGENTS](../AGENTS.md) 路由读取。维护日期：2026-12-14。

<a id="00d-2026-12-11-phase-5-装机现场phase-6-pr-83-审查断点与-phase-65-冻结"></a>
## 0.0d 2026-12-14 Phase 5 装机现场、Phase 6 & 安全修复合入 master 与 Phase 6.5 全绿待合入

- **Phase 1–5（`master@fe7afaae`，schema `0028`）已于 2026-12-07 装机 PC 8420 与真机**：
  - **装机基线**：PC `qimeng-server 0.2.3 / fe7afaae / schema 28`（升级前真库冷备 `qimeng-data/backups/qimeng-pre-upgrade-phase5-20261207.db`，全库 SHA-256 补算 100% 完成，`/readyz` 正常）；Android 纯客户端 `0.2.3 / versionCode 38`（真机 `NX721J`，未触碰 `emulator-5554`）；Windows 桌面壳与未来 NAS 仍未装机验收。
  - **现场反馈与取证**：2026-12-07 现场记录的 `OBS-1`–`OBS-5`（含返回首页刷新门根因与切换视频 Surface 重建空窗记录，未复现 ANR/崩溃）保留于 [`REFACTOR_RUNBOOK.md §7`](REFACTOR_RUNBOOK.md#7-稳定性与可观测性专项2026-12-07-用户现场反馈obs-1obs-5)。
- **Phase 6（[PR #83](https://github.com/Surtr42u/qimeng-media/pull/83)）与上游安全修复（[PR #85](https://github.com/Surtr42u/qimeng-media/pull/85)）均已全绿合入 `master@3b4daaf9`**：
  - **PR #83 → `master@b8a8f9fb`**：`P6-1` + `P6-2` + 6 项收口（`ccde5c2c`）+ 台账（`c16f2edd`），`p6-verifier` 独立只读审查 **`0 P0 / 0 P1 / 0 P2 / 0 P3`**，合入前 `ci.yml`（[`49087650177`](https://github.com/Surtr42u/qimeng-media/actions/runs/49087650177) 7/7 ✓）、`docs.yml`（[`49088811341`](https://github.com/Surtr42u/qimeng-media/actions/runs/49088811341) 2/2 ✓）、`ai-api-pilot.yml`（[`49087650160`](https://github.com/Surtr42u/qimeng-media/actions/runs/49087650160) 1/1 ✓）全绿。
  - **PR #85 → `master@3b4daaf9`**：升级 `server/go.mod` 至 `go 1.27.5` / `golang.org/x/net v0.64.0`（`x/crypto v0.60.0`）及桌面/vendor glib 锁文件 `serde_json 1.0.157`（`glib` 补丁源码零改动），取得 **17/17 全绿**（含 `security.yml` [`49089848381`](https://github.com/Surtr42u/qimeng-media/actions/runs/49089848381) **7/7 全部转绿**）后合入 `master`。
  - **状态边界**：Phase 6 及 PR #85 均 **尚未装机 PC 8420 / Android 真机 / Windows 桌面壳 / 未来 NAS**。
- **Phase 6.5（[PR #86](https://github.com/Surtr42u/qimeng-media/pull/86)，分支 `refactor/phase-6.5-ux-perf`，基于 `master@3b4daaf9`）已全部 6 卡 + `OBS-1` 落地、终审清零并 17/17 全绿，待用户批准合入 `master`**：
  - 基于 2026-12-11 真机 `NX721J` 双频实测 12 条根因（[`REFACTOR_RUNBOOK.md §7.7`](REFACTOR_RUNBOOK.md#77-2026-12-11-双频24-ghz--5-ghz真机调度深潜实证与-12-条根因闭环)）全部落地：
    1. `P6.5-1`（`a28968e9`，`D-21` #1）：PC/Web 搜索页叠加保态与批次翻图，同步闭环 `CollectionPage` 筛选 URL 保态与 `RanksPage` 批次翻图；
    2. `P6.5-2`（`59c28536` + `codegen` [`49091314975`](https://github.com/Surtr42u/qimeng-media/actions/runs/49091314975) `a67dd460`，`D-21` #2）：纯 Go `natsort` + SQLite `qimeng_natural_sort_key` + 目录树/作者/Web/Android「文件名」排序，零 Migration；
    3. `P6.5-3`（`61f8caf7`，`D-22`）：Web `pointerdown` 抢跑 + 邻图 `img.decode()`、多标签 `BroadcastChannel` 共享 SSE、Go 原图 `v=content_version`、缩略图单次读盘、`scanner` 接入 `bgbudget` 与 NAS TCP 文档；
    4. `P6.5-4a`（`36dd0c56`，`D-23` #3/#5 + `OBS-1`）：Android `SchedulingSignals` + `Lane P0`–`P3`、网格 `PrefetchDiskProbe` 短路+Fling 暂停、打点前台防抖合并、详情 SWR/`PUT /progress` 去重/删死接口、`facets` 去重、冷启让路与 `OBS-1` 客户端刷新门；
    5. `P6.5-4b`（`af58b750`，`D-23` #1/#2/#6）：覆盖 Coil 3 默认 `4096` 静默缩图、缩略图解耦亮度采样恢复 `≤4096px` 硬件位图直出、`>4096px` 本地原件 `BitmapRegionDecoder` 1:1 瓦片渲染（44 MiB 有界 LRU、全程 `LAYER_TYPE_HARDWARE`）、彻底去除详情 `1024px` 占位改 `>150ms` 真实百分比进度环、`MemoryCache` 封顶（≤128/64 MiB）与 `onTrimMemory` 分级修剪、`Lane P1` 动态邻位预热，保留 `P5-6` 双池盘设置；
    6. `P6.5-4c` + `OBS-1` 服务端补全（`53544281` + `codegen` [`49122693162`](https://github.com/Surtr42u/qimeng-media/actions/runs/49122693162) `afff9160`，`D-23` #4）：视频海报态零 `ExoPlayer` + 全局单实例复用池（30s 闲置/`onTrimMemory` 释放）、独立连接池 `@VideoStreamClient` + `OkHttpStreamDataSource`、`AdaptiveVideoLoadControl` `24~32 MiB` 字节硬顶与重缓冲自动升档，以及 OpenAPI/SSE `LibraryChangedEvent.metadataOnly` 双端闭环；
    7. **终审与云端 17/17 实证**：`p65-verifier` 独立只读审查发现的 `0 P0 / 3 P1 / 3 P2 / 2 P3` 已全部由 `p65-fix`（`5886fa86`）清偿并经增量复核确认 **8/8 闭环（0 残留）**；代码头 **`85dbd137`** 取得 **17/17 全绿**：`ci.yml` [`49133222355`](https://github.com/Surtr42u/qimeng-media/actions/runs/49133222355) 7/7 ✓（含 `android` 6m50s 全绿）、`docs.yml` [`49133222681`](https://github.com/Surtr42u/qimeng-media/actions/runs/49133222681) 2/2 ✓、`security.yml` [`49133222358`](https://github.com/Surtr42u/qimeng-media/actions/runs/49133222358) 7/7 ✓、`ai-api-pilot.yml` [`49133222430`](https://github.com/Surtr42u/qimeng-media/actions/runs/49133222430) 1/1 ✓。
- **总控任务书瘦身与规范对齐**：已将结项的 Phase 1–5（`P1-1`–`P5-6`、`D-01`–`D-20`）完整退役归档至 [`docs/history/REFACTOR-PHASE-1-5.md`](history/REFACTOR-PHASE-1-5.md)，现行 [`docs/REFACTOR_RUNBOOK.md`](REFACTOR_RUNBOOK.md) 仅保留在途 Phase 6.5 / 7 与 §7 OBS。
- **当前接手清单与工作区提醒**：
  1. **主工作区保护**：用户本机若仍有未提交的 `docs/AI_PLATFORM_TASKBOOK.md`、`tools/ai_maintenance/`、`tools/twitter_skill/`、`tools/test_ai_*` 与未跟踪 `server/console-buffer-20261207.txt`，接手或合批时**严禁 `git add -A` 或覆盖用户未提交文件**；
  2. **下一步**：经用户批准合入 [PR #86](https://github.com/Surtr42u/qimeng-media/pull/86) 至 `master` → 合批云端出包（`build-pc.yml` / `build-apk.yml`）做 PC 8420 与真机 `NX721J` 验收（Phase 6 + Phase 6.5 均尚未装机），随后推进 Phase 7（`P7-1`/`P7-2`）与 `OBS-2`–`OBS-5`。

## 1. 当前使用形态

面向 NAS 的自托管多端媒体库（单中心 Go 服务端 + 纯客户端）。当前用户尚无 NAS，以常开 PC 原生服务端过渡部署，未来 NAS 硬件须另行部署验收；原 Android 内嵌服务端与旧纯本地项目均已退役/停用（已迁入个人浏览/收藏等历史数据完整保留）。

| 使用方式 | 入口与现行形态 |
|---|---|
| PC 日常服务端 | 根目录 `启动-浏览器.bat` / `启动-无头后端.bat`；监听 `8420`，数据在 `qimeng-data/` |
| Web / PWA | 由 PC 服务端托管 `web/dist`（含统一窗口全屏、收藏四维筛选、同指纹重复体检页） |
| Android 纯客户端 | 轻量纯客户端 APK，支持局域网自动发现、最近 5 地址记忆与 LAN ↔ Tailscale 主备自动切换（见 [android/README](../android/README.md)） |
| 桌面连接壳 | Tauri 2 薄壳加载同源 Web UI（保存前匿名探活 `/api/v1/instance` 与完整 origin 守卫，见 [desktop/README](../desktop/README.md)） |
| 外部 AI 工具平台 | 本机 CLI / stdio MCP（[`tools/ai_maintenance/`](../tools/ai_maintenance/README.md)，`3.0.0 / 4.0.0`，19 工具 + 11 场景 `guide(scene)`）；凭据走独立 AI client token + scope 审计 |

## 2. 当前源码、运行包与验证边界

| 端 / 分支 | 当前基线 | 状态与未验边界 |
|---|---|---|
| **PC 服务端 + Web（8420 真机装机）** | `master@fe7afaae`（`0.2.3 / schema 28`，2026-12-07 装机） | `/readyz` 正常、全库 SHA-256 补算 100% 完成；升级前冷备 `qimeng-pre-upgrade-phase5-20261207.db`；离线 `restore-snapshot` 实机恢复演练、真实 FlClash 代理外部查询与 `OBS-4` 日志落盘仍待验收/补齐 |
| **Android 真机（`NX721J`）** | `master@fe7afaae`（`0.2.3 / versionCode 38`，2026-12-07 装机） | 2026-12-11 完成 2.4 GHz / 5 GHz 双频只读实测（`0 ANR / 0 Crash`），12 条调度与渲染瓶颈已冻结进 Phase 6.5 `P6.5-4`；蜂窝↔Wi-Fi 实网切网、首帧字幕复验与 `OBS-2` 视频卡死取证待续 |
| **Tauri 2 桌面连接壳** | `master@fe7afaae`（源码已合入） | Windows 桌面壳尚未发新包实跑验收 |
| **Phase 6 & 安全修复（PR #83 / #85）** | `master@3b4daaf9`（PR #83 `b8a8f9fb` + PR #85 `3b4daaf9`，schema `0029`） | **均已 17/17 全绿合入 `master`（`security.yml` 7/7 ✓），尚未装机 PC 8420 / 真机 / 桌面壳 / 未来 NAS** |
| **Phase 6.5 待合入 PR** | [PR #86](https://github.com/Surtr42u/qimeng-media/pull/86)（`refactor/phase-6.5-ux-perf`，已验证代码头 `85dbd137`，零 Migration） | 全部 6 卡（`P6.5-1`–`P6.5-4c`）+ `OBS-1` 双端闭环已实现、独立只读终审清零（`p65-verifier` 8/8 闭环）且 **17/17 全绿**（`ci.yml` [`49133222355`](https://github.com/Surtr42u/qimeng-media/actions/runs/49133222355)）；**尚未合入 `master`、尚未装机 PC 8420 / 真机 / 桌面壳 / 未来 NAS** |
| **未来 NAS 硬件** | `deploy/` amd64 Compose | 当前无 NAS 硬件，未来设备须重新部署与掉电/权限验收 |

## 3. 本地操作与安全约定

- **红线**：`8420` 为日常生产真库，严禁任何测试写入；Android 必须显式指定 `qimeng_api35` AVD 或用户授权真机，**严禁触碰 `emulator-5554`（雷电模拟器）**；密钥、Token、设备序列号、真实内网拓扑与含本机用户名的绝对路径严禁入库或入文档。
- **云端构建优先**：自动编译、全量单测、SDK 生成与出包走 GitHub Actions；本地仅做源码/文档编辑与轻量静态检查（`tools/check_docs.py`、`tools/check_privacy.py`、`tools/check_migrations.py`），交付结论必须以同一 commit SHA 的云端通过 Run URL 为准。
- **已知受限例外与供应链**：日常 PC 启动脚本的 dev 免密与局域网监听仅限受信家庭内网（见 [SECURITY](SECURITY.md)）；`glib` GHSA-wrw7-89jp-8q8g 现行边界见 [SECURITY 依赖与供应链](SECURITY.md#依赖与供应链)。

## 4. 历史交付归档

- [2026-11-06～12-07 交付与 Phase 1–5 交接归档](history/DELIVERY-20261106-20261207.md)（含 Phase 1–5 装机/合入过程与早期 AI 平台交付明细）
- [2026-11-30～12-07 Phase 1–5 重构台账与任务卡归档](history/REFACTOR-PHASE-1-5.md)
- 更早阶段快照见 [历史索引](history/INDEX.md)（`DELIVERY-20261104-20261106` ～ `DELIVERY-20261020`）。
