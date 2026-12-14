# HANDOVER - 当前工作交接

> 只记录当前形态、最新装机/源码边界和下一步。能力缺口见 [能力地图](CAPABILITY_MAP.md)，架构见 [ARCHITECTURE](ARCHITECTURE.md)，规则按 [AGENTS](../AGENTS.md) 路由读取。维护日期：2026-12-14。

<a id="00d-2026-12-11-phase-5-装机现场phase-6-pr-83-审查断点与-phase-65-冻结"></a>
## 0.0d 2026-12-14 Phase 6/6.5 合入与双端云端出包就绪、Phase 7（PR #87）全绿待合入

- **生产装机基线（Phase 1–5，`master@fe7afaae`，schema `0028`，2026-12-07 装机）**：
  - PC `qimeng-server 0.2.3 / fe7afaae / schema 28`（升级前真库冷备 `qimeng-data/backups/qimeng-pre-upgrade-phase5-20261207.db`，全库 SHA-256 补算 100% 完成，`/readyz` 正常）；Android 纯客户端 `0.2.3 / versionCode 38`（真机 `NX721J`，未触碰 `emulator-5554`）；Windows 桌面壳与未来 NAS 仍未装机验收。
  - 2026-12-07 现场记录的 `OBS-2`–`OBS-5` 保留于 [`REFACTOR_RUNBOOK.md §7`](REFACTOR_RUNBOOK.md#7-稳定性与可观测性专项2026-12-07-用户现场反馈obs-1obs-5)（`OBS-1` 已随 Phase 6.5 合入 `master` 待真机回归）。
- **Phase 6（[PR #83](https://github.com/Surtr42u/qimeng-media/pull/83)）、上游安全修复（[PR #85](https://github.com/Surtr42u/qimeng-media/pull/85)）与 Phase 6.5（[PR #86](https://github.com/Surtr42u/qimeng-media/pull/86)，含 `OBS-1`）均已全绿合入 `master@e507b707`（schema `0029`）**：
  - 主线合入后门禁全绿：`ci.yml` [`49235356153`](https://github.com/Surtr42u/qimeng-media/actions/runs/49235356153) 7/7 ✓、`docs.yml` [`49235356071`](https://github.com/Surtr42u/qimeng-media/actions/runs/49235356071) 2/2 ✓、`security.yml` [`49235356081`](https://github.com/Surtr42u/qimeng-media/actions/runs/49235356081) 6/6 ✓。
  - **双端云端候选包已于 `master@e507b707` 构建就绪**（7 天保留，**尚未装机 PC 8420 / 真机 `NX721J` / Windows 桌面壳 / 未来 NAS**）：
    - Windows 服务端 + Web（`pc-windows-amd64`）：`build-pc.yml` [`49235425259`](https://github.com/Surtr42u/qimeng-media/actions/runs/49235425259) ✓
    - Android 纯客户端 Release APK（`app-release-apk`，同签名 + 单测 + Release Lint 全过）：`build-apk.yml` [`49235429551`](https://github.com/Surtr42u/qimeng-media/actions/runs/49235429551) ✓
- **Phase 7（[PR #87](https://github.com/Surtr42u/qimeng-media/pull/87)，分支 `refactor/phase-7-package-cleanup`，基于 `master@e507b707`）已完成实施、独立终审清零与 17/17 全绿，待用户批准合入 `master`**：
  - **`P7-1`（`716cfbb8` → `0fa07389`，零协议/SQL/Schema 变更）**：将 `httpapi` 最后 3 处 `BeginTx`/`WithTx` 事务编排下沉至 `eventstats.RecordViewEvent`、`mediawrite.Service.ReplaceAssetTags` 与 `recommendfeed.RecordDailyShown`，删除 `Server.rollbackTx` 并拆分 `scanner_iface.go` 使 `server.go` 降至 525 行；升级 `TestAllHTTPAPIHandlersDoNotOwnTransactions`（全 `httpapi` 73 文件零事务 AST 门禁）与 `TestPerceptualHashDependencies` 纯度门禁；清偿 `server/.golangci.yml` 两处陈旧排除与未用变量 `pngHead`。
  - **`P7-2`（`385aa994` → `0fa07389` + NSIS P2 修正）**：新增两条手动 `workflow_dispatch` 候选出包流水线 `.github/workflows/build-nas.yml`（Linux `amd64`/`arm64` 静态二进制 + `web-dist` + `deploy/` + `release-manifest.json`）与 `.github/workflows/build-desktop.yml`（先跑 `cargo test --locked` 阻断门禁，再显式 `npx tauri build --bundles nsis` 输出 Unicode NSIS 安装包规避 WiX `LGHT0311`）；终版对齐 `CAPABILITY_MAP.md`、`ARCHITECTURE.md` 及 `server`/`deploy`/`desktop` README，并归档最旧 5 笔 `CHANGELOG` 消除全部软告警。
  - **独立终审与云端验收**：`p7-verifier` 独立只读复核结论 **`0 P0 / 0 P1 / 0 P2 / 0 P3`**（原 1 项 `build-desktop.yml` WiX 代码页 P2 已修并增量确认）；代码头 `0fa07389` 取得 **17/17 全绿**（`ci.yml` [`49237489463`](https://github.com/Surtr42u/qimeng-media/actions/runs/49237489463) 7/7 ✓、`docs.yml` [`49237489498`](https://github.com/Surtr42u/qimeng-media/actions/runs/49237489498) 2/2 ✓、`security.yml` [`49237489578`](https://github.com/Surtr42u/qimeng-media/actions/runs/49237489578) 7/7 ✓、`ai-api-pilot.yml` [`49237489456`](https://github.com/Surtr42u/qimeng-media/actions/runs/49237489456) 1/1 ✓）。两条新手动工作流需合入 `master` 后按需手动触发实跑。
- **当前接手清单与工作区提醒**：
  1. **主工作区保护**：用户本机仍保留未提交的 `docs/AI_PLATFORM_TASKBOOK.md`、`tools/ai_maintenance/`、`tools/twitter_skill/`、`tools/test_ai_*` 与未跟踪 `server/console-buffer-20261207.txt`，操作时**严禁 `git add -A` 或覆盖**；
  2. **下一步**：经用户批准合入 [PR #87](https://github.com/Surtr42u/qimeng-media/pull/87) 至 `master`（Phase 1–7 原地重构路线图收官）→ 按用户意愿执行 `master` 候选包在 8420 PC 与真机 `NX721J` 装机验收（及按需手动验证 `build-nas.yml`/`build-desktop.yml`），并视需要另切分支推进 `OBS-2`–`OBS-5`。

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
| **Phase 6 + 6.5 & 安全修复（已合入 `master`）** | `master@e507b707`（PR #83 + PR #85 + PR #86，schema `0029`） | **主线全套门禁全绿且双端候选包已就绪**（`build-pc.yml` [`49235425259`](https://github.com/Surtr42u/qimeng-media/actions/runs/49235425259) ✓、`build-apk.yml` [`49235429551`](https://github.com/Surtr42u/qimeng-media/actions/runs/49235429551) ✓）；**尚未装机 PC 8420 / 真机 `NX721J` / Windows 桌面壳 / 未来 NAS** |
| **Phase 7 待合入 PR** | [PR #87](https://github.com/Surtr42u/qimeng-media/pull/87)（`refactor/phase-7-package-cleanup`，已验证代码头 `0fa07389`，零协议/Migration 变更） | `P7-1` + `P7-2` 已实现、独立终审清零（`p7-verifier` `0 P0/P1/P2/P3`）且 **17/17 全绿**（`ci.yml` [`49237489463`](https://github.com/Surtr42u/qimeng-media/actions/runs/49237489463)）；**尚未合入 `master`、新建 `build-nas.yml`/`build-desktop.yml` 尚未在云端手动触发实跑** |
| **未来 NAS 硬件** | `deploy/` amd64 Compose | 当前无 NAS 硬件，未来设备须重新部署与掉电/权限验收 |

## 3. 本地操作与安全约定

- **红线**：`8420` 为日常生产真库，严禁任何测试写入；Android 必须显式指定 `qimeng_api35` AVD 或用户授权真机，**严禁触碰 `emulator-5554`（雷电模拟器）**；密钥、Token、设备序列号、真实内网拓扑与含本机用户名的绝对路径严禁入库或入文档。
- **云端构建优先**：自动编译、全量单测、SDK 生成与出包走 GitHub Actions；本地仅做源码/文档编辑与轻量静态检查（`tools/check_docs.py`、`tools/check_privacy.py`、`tools/check_migrations.py`），交付结论必须以同一 commit SHA 的云端通过 Run URL 为准。
- **已知受限例外与供应链**：日常 PC 启动脚本的 dev 免密与局域网监听仅限受信家庭内网（见 [SECURITY](SECURITY.md)）；`glib` GHSA-wrw7-89jp-8q8g 现行边界见 [SECURITY 依赖与供应链](SECURITY.md#依赖与供应链)。

## 4. 历史交付归档

- [2026-11-06～12-07 交付与 Phase 1–5 交接归档](history/DELIVERY-20261106-20261207.md)（含 Phase 1–5 装机/合入过程与早期 AI 平台交付明细）
- [2026-11-30～12-07 Phase 1–5 重构台账与任务卡归档](history/REFACTOR-PHASE-1-5.md)
- 更早阶段快照见 [历史索引](history/INDEX.md)（`DELIVERY-20261104-20261106` ～ `DELIVERY-20261020`）。
