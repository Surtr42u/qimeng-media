# HANDOVER - 当前工作交接

> 只记录当前形态、最新装机/源码边界和下一步。能力缺口见 [能力地图](CAPABILITY_MAP.md)，架构见 [ARCHITECTURE](ARCHITECTURE.md)，规则按 [AGENTS](../AGENTS.md) 路由读取。维护日期：2026-12-11。

## 0.0d 2026-12-11 Phase 5 装机现场、Phase 6 PR #83 审查断点与 Phase 6.5 冻结

- **Phase 1–5（`master@fe7afaae`，schema `0028`）已于 2026-12-07 装机 PC 8420 与真机**：
  - **装机基线**：PC `qimeng-server 0.2.3 / fe7afaae / schema 28`（升级前真库冷备 `qimeng-data/backups/qimeng-pre-upgrade-phase5-20261207.db`，全库 SHA-256 补算 100% 完成，`/readyz` 正常）；Android 纯客户端 `0.2.3 / versionCode 38`（真机 `NX721J`，未触碰 `emulator-5554`）；Windows 桌面壳与未来 NAS 仍未装机验收。
  - **现场反馈与取证**：2026-12-07 现场记录的 `OBS-1`–`OBS-5`（含返回首页刷新门根因与切换视频 Surface 重建空窗记录，未复现 ANR/崩溃）保留于 [`REFACTOR_RUNBOOK.md §7`](REFACTOR_RUNBOOK.md#7-稳定性与可观测性专项2026-12-07-用户现场反馈obs-1obs-5)。
- **Phase 6（[PR #83](https://github.com/Surtr42u/qimeng-media/pull/83)，分支 `refactor/phase-6-perceptual-hash` 远端 HEAD `15c6e935`）代码与独立审查已完成，待极简收口**：
  - **`P6-1` + `P6-2` 已落盘远端**：含 `1b3d0734`（`p6/fix-ci` 服务端单测修复）、`bc6e0f49`（Web `/app/maintenance/duplicates?tab=exact|similar` 相似图候选标签页与 `phashBackfill` 进度卡片）与 `15c6e935`（MCP `duplicate.manage(action="similar")` 只读审阅，本地纯 Python `383 OK / 7 skipped`，`tools/list` 14,322 B）；严守 `D-13`/`D-19` 仅人工审阅不自动删重。
  - **云端 CI（`15c6e935`）与 `P6 Verifier` 独立只读审查**：
    - `ci.yml` [`48750351356`](https://github.com/Surtr42u/qimeng-media/actions/runs/48750351356) **6/7 ✓**（`server-windows-filing`/`openapi`/`sdk-chain`/`web`/`android`/`desktop` 全 ✓；仅 `server` 报 `server/internal/perceptualhash/hash_test.go:206` 合成超大 PNG 夹具 IHDR CRC 校验和 1 处 fail）；
    - `docs.yml` [`48750351320`](https://github.com/Surtr42u/qimeng-media/actions/runs/48750351320) ✓、`ai-api-pilot.yml` [`48750351304`](https://github.com/Surtr42u/qimeng-media/actions/runs/48750351304) ✓；
    - `security.yml` [`48750351337`](https://github.com/Surtr42u/qimeng-media/actions/runs/48750351337)（`privacy`/`npm`/`glib`/`dependency-review` ✓，`go-vulnerabilities`/`cargo-vulnerabilities` 待核查）；
    - `P6 Verifier` 独立只读审查结论：**`0 P0 / 0 P1 / 1 P2 / 4 P3`**（核心 `P2-1` 为 `server/internal/httpapi/media.go:190-203` 缩略图缓存命中不应唤醒 `phashBackfill.Notify()`）。
  - **状态边界**：PR #83 尚未合入 `master`、尚未装机 PC/真机；所有子代理均已回收（当前 **0 个活跃子代理**）。
- **2026-12-11 Android 双频真机调度深潜与 Phase 6.5 冻结（`D-21`–`D-23`）**：
  - 在真机 `NX721J` 上完成 2.4 GHz（`130 Mbps`）与 5 GHz（`866 Mbps`）两轮只读实测取证并源码逐行定位 12 条深层瓶颈（脱敏实证与预期量化收益见 [`REFACTOR_RUNBOOK.md §7.7`](REFACTOR_RUNBOOK.md#77-2026-12-11-双频24-ghz--5-ghz真机调度深潜实证与-12-条根因闭环)），按用户拍板在 Phase 7 纯结构收口前插入 **Phase 6.5（`P6.5-1`–`P6.5-4c`，当前仅为冻结规划，尚未写业务代码）**：
    1. `P6.5-1`（`D-21` #1）：PC/Web 搜索页纳入叠加保态（解决选「常规/COS」看详情返回退回「全部」缺陷，同步获得上一件/下一件）；
    2. `P6.5-2`（`D-21` #2）：全链路文件名自然排序（纯 Go `natsort` + SQLite 确定性函数 `qimeng_natural_sort_key`，零 Migration，根治末尾 `1 2 ... 10` 字节序）；
    3. `P6.5-3`（`D-22`）：Web/Go 服务端纯内网原图零改动提速（PC 端不做 `1024px` 缩略图垫底、多标签共享 SSE、原图 URL 附 `v=content_version`、缩略图命中去双读盘）；
    4. `P6.5-4a/4b/4c`（`D-23`）：Android 闭环自适应调度（`SchedulingSignals` EWMA+内存+交互态+四级通道）、原图零让步 1:1 像素无损渲染（覆盖 Coil 3 默认 4096 上限、`≤4096` 硬件直出、`>4096` `BitmapRegionDecoder` 1:1 分块瓦片）、彻底去除详情 `1024px` 缩略图占位改 `>150 ms` 真实百分比进度环、视频单实例复用池 + 共享 `OkHttpDataSource` + `24~32 MB` 字节封顶缓冲，并顺带闭环 `OBS-1`、网格空解码、打点 SQLite 风暴与 `facets` 8→1 去重。
- **总控任务书瘦身与规范对齐**：已将结项的 Phase 1–5（`P1-1`–`P5-6`、`D-01`–`D-20`）完整退役归档至 [`docs/history/REFACTOR-PHASE-1-5.md`](history/REFACTOR-PHASE-1-5.md)，现行 [`docs/REFACTOR_RUNBOOK.md`](REFACTOR_RUNBOOK.md) 仅保留在途 Phase 6 / 6.5 / 7 与 §7 OBS。
- **下周额度恢复后接手清单与工作区提醒**：
  1. **主工作区保护**：本地 `refactor/phase-6-perceptual-hash` 已追平远端并推送全仓文档瘦身与 `check_docs.py` 代码地图防漂移加固；用户本机若仍有未提交的 `tools/ai_maintenance/rules.json`、`tools/twitter_skill/` 与未跟踪 `server/console-buffer-20261207.txt`，接手时**严禁 `git add -A` 或覆盖用户未提交文件**；
  2. **极简收口 PR #83**：修 `hash_test.go:206` PNG CRC 夹具 + `P6 Verifier` `P2-1`（顺收 `P3-1`–`P3-4`）+ 核查 `go`/`cargo-vulnerabilities` → 云端全绿后请示合入 `master`；
  3. **按 `docs/REFACTOR_RUNBOOK.md §4` 启动 Phase 6.5**（`refactor/phase-6.5-ux-perf`，严格 ≤2 并发），完成后连同 Phase 6 合批云端出包并做 PC/真机验收，随后再推进 `OBS-2`–`OBS-5` 与 Phase 7 纯包结构收口。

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
| **Phase 6 在途分支（PR #83）** | `refactor/phase-6-perceptual-hash` 远端 `15c6e935`（schema `0029`） | 未合入 `master`、未装机；`P6 Verifier` 结论 `0 P0 / 0 P1 / 1 P2 / 4 P3`，待修 `hash_test.go:206` PNG CRC 夹具 + `P2-1` 后全绿合入 |
| **Phase 6.5（已冻结规划）** | `D-21`–`D-23`（`P6.5-1`–`P6.5-4c`） | 仅文档冻结，**尚未编写业务代码**；待 Phase 6 合入后按 [`REFACTOR_RUNBOOK.md §4`](REFACTOR_RUNBOOK.md) 启动 |
| **未来 NAS 硬件** | `deploy/` amd64 Compose | 当前无 NAS 硬件，未来设备须重新部署与掉电/权限验收 |

## 3. 本地操作与安全约定

- **红线**：`8420` 为日常生产真库，严禁任何测试写入；Android 必须显式指定 `qimeng_api35` AVD 或用户授权真机，**严禁触碰 `emulator-5554`（雷电模拟器）**；密钥、Token、设备序列号、真实内网拓扑与含本机用户名的绝对路径严禁入库或入文档。
- **云端构建优先**：自动编译、全量单测、SDK 生成与出包走 GitHub Actions；本地仅做源码/文档编辑与轻量静态检查（`tools/check_docs.py`、`tools/check_privacy.py`、`tools/check_migrations.py`），交付结论必须以同一 commit SHA 的云端通过 Run URL 为准。
- **已知受限例外与供应链**：日常 PC 启动脚本的 dev 免密与局域网监听仅限受信家庭内网（见 [SECURITY](SECURITY.md)）；`glib` GHSA-wrw7-89jp-8q8g 现行边界见 [SECURITY 依赖与供应链](SECURITY.md#依赖与供应链)。

## 4. 历史交付归档

- [2026-11-06～12-07 交付与 Phase 1–5 交接归档](history/DELIVERY-20261106-20261207.md)（含 Phase 1–5 装机/合入过程与早期 AI 平台交付明细）
- [2026-11-30～12-07 Phase 1–5 重构台账与任务卡归档](history/REFACTOR-PHASE-1-5.md)
- 更早阶段快照见 [历史索引](history/INDEX.md)（`DELIVERY-20261104-20261106` ～ `DELIVERY-20261020`）。
