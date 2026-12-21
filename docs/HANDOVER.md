# HANDOVER - 当前工作交接

> 只记录当前形态、最新装机/源码基线、剩余非阻断事项与本地操作红线。能力缺口见 [能力地图](CAPABILITY_MAP.md)，架构见 [ARCHITECTURE](ARCHITECTURE.md)，规则按 [AGENTS](../AGENTS.md) 路由读取。维护日期：2026-12-21。

## 现行基线与结项状态（2026-12-21）

- **全轮重构与仓内待办已结项**：Phase 1–7、PR #88–#90 与 [PR #92](https://github.com/Surtr42u/qimeng-media/pull/92)（含 `BL-MCP-*`、`BL-DUP-1~3`、`BL-NAV-1`、`BL-AND-1`、`BL-DIAG-1` 与 `BL-PORT-1`）均已全绿合入 **`master@061ef641`**（schema **`0030`**，`0001`–`0030` 只增不改，下一可用编号 **`0031`**），随后合入 `vite 8.3.4 → 8.4.4` 补丁修复上游 `npm-vulnerabilities (web)` 告警。原重构总控书已退役归档至 [REFACTOR-RUNBOOK-ARCHIVE-20261221](history/REFACTOR-RUNBOOK-ARCHIVE-20261221.md)，各项长期规则已归位对应权威专题。
- **在途加固与下一步**：
  - **Wave 1（[PR #95](https://github.com/Surtr42u/qimeng-media/pull/95)，已合入 `master@5595a0b1`）**：Go 优雅关服并发收敛、SQLite/快照 `0600` 与备份目录 `0700` 加固、4 个零引用旧 AI 脚本清理（1,260 行）、`QIMENG_RUNTIME_ENDPOINT_FILE` 与启动器联合探活；终版 `19c5d613` 已取得 `ci`/`docs`/`security`/`ai-api-pilot` 四条工作流 **17/17 全绿**（Run ID 见 [CHANGELOG](CHANGELOG.md) 第七百六十一笔）并合入 `master`。
  - **Wave 2（[PR #96](https://github.com/Surtr42u/qimeng-media/pull/96)，已合入 `master@c498e12a`，规则包 `2026-12-21.1`）**：AI 工具层两轮累计净清理 **~2,840 行**死代码（Wave 1 删除 4 个零引用旧脚本 1,260 行 + Wave 2 清理 6 文件死代码净减 1,580 行）、3 大超长模块（`package.py`/`tools_research_work.py`/`twitter_engine.py`）Facade 拆分并新增 5 个子模块、`duplicate.manage` 对齐 `duplicate_ignores`（`ignores`/`ignore`/`unignore`，写操作仅限管理员会话）、2 处过时提示/死链修复及 3 项轻量防漂移守卫；当前 `tools/list` 紧凑体积 `15,575 B / 4,450 tokens`（上限 `4,500`），后续若再增字段须先压缩描述。终版 `2d5a3294` 已取得云端四条工作流 **17/17 全绿**（`ci` [`50754881350`](https://github.com/Surtr42u/qimeng-media/actions/runs/50754881350) 7/7、`docs` [`50754881364`](https://github.com/Surtr42u/qimeng-media/actions/runs/50754881364) 2/2、`security` [`50754881375`](https://github.com/Surtr42u/qimeng-media/actions/runs/50754881375) 7/7、`ai-api-pilot` [`50754881295`](https://github.com/Surtr42u/qimeng-media/actions/runs/50754881295) 1/1）并合入 `master@c498e12a`。本机 PC/桌面壳/真机 `NX721J` 已装运行包仍保持 `master@061ef641`（建议待 Phase 2b + Wave 3 收口后统一跑一次云端 `build-pc`/`build-apk` 更新）。
- **剩余非阻断事项（Wave 3 续接清单）**：
  1. **Phase 2b 缩略图协议与兼容代码彻底收口（用户 2026-12-21 已实测确认双端新版体验无问题，下个周期可直接开工）**：移除 `api/openapi.yaml` 过渡字段 `thumbUrlMd` 与 `size` 兼容别名 → 云端 `codegen.yml` 重生成三端 SDK → 清理 Go/Web/Android 兼容分支（含 `VideoStage.kt` 旧双层封面逻辑）。
  2. **`tools/ai_maintenance/` Wave 3 尾巴（触发：修改对应逻辑或迁移旧单测时按需清理）**：保留现有 3 大文件 `tools/ai_maintenance/recipes.py`（1,778 行）、`tools/ai_maintenance/media_naming.py`（1,625 行）、`tools/ai_maintenance/model_output.py`（1,190 行），以及仅旧单测调用符号 `tools/ai_maintenance/tools_author.py`（`author_create`/`_author_snapshot`）、`tools/ai_maintenance/tools_media.py`（`media_organize_prepare`）、`tools/ai_maintenance/catalog.py`（`platform_tool_describe`/`platform_rules`）；建议顺手压缩 19 工具 `tools/list` 描述以扩充当前仅剩 `175 B / 50 tokens` 的余量。
  3. **上游中低依赖告警核查（触发：下个周期按需跟进升级并在云端复验）**：GitHub Dependabot 当前 3 条 `web/package-lock.json` 中低告警（`#18` `minimatch` low `GHSA-3924-r96c-gp9w`、`#19` `terser` medium `GHSA-6jpm-p5cq-9q44`、`#20` `minimatch` medium `GHSA-c859-jr93-m5j4`），当前 `security.yml` 7/7 未阻断。
  4. **播放器大文件、`OBS-2` 与仓外/日常回归/未来硬件验收（触发：`BL-DIAG-1` 命中复现 / 日常使用 / 采购 NAS 后）**：`android/feature/detail/src/main/java/media/qimeng/app/feature/detail/video/BiliPlayerView.kt` 与 `web/src/components/media/video-player.tsx` 暂不提前拆；Android 偶发视频卡死依托新版 APK 内置自动诊断包留存现场证据后再修（采证参考见 [OBSERVABILITY](OBSERVABILITY.md#稳定性基线与现场取证参考)）。仓外 `shiguang-bot` 仓库按需处理 `BL-MCP-4` / `bot_recent_groups`；日常三端交互回归（PC/Web、Windows 桌面壳、真机 `NX721J`）、真实 FlClash 代理外部查询、蜂窝↔Wi-Fi 实网切网与离线 `restore-snapshot` 实机演练；未来购置 NAS 硬件后完成 Docker/静态包部署、掉电与 `0600`/`0700` 挂载卷权限实机复验。本机三端运行包仍保持 `061ef641`（建议待 Phase 2b + Wave 3 收口后统一跑一次云端 `build-pc`/`build-apk` 更新）。
- **主工作区未跟踪文件保护**：`inv2.json`、`server/.zcode-server.pid`、`server/console-buffer-20261207.txt` 为本机现场未跟踪文件，提交时一律使用显式 `git add <files>`，**严禁 `git add -A` 或覆盖删除**。

## 1. 当前使用形态

面向 NAS 的自托管多端媒体库（单中心 Go 服务端 + 纯客户端）。当前用户尚无 NAS，以常开 PC 原生服务端过渡部署，未来 NAS 硬件须另行部署验收；原 Android 内嵌服务端与旧纯本地项目均已退役/停用（已迁入个人浏览/收藏等历史数据完整保留）。

| 使用方式 | 入口与现行形态 |
|---|---|
| PC 日常服务端 | 根目录 `启动-浏览器.bat` / `启动-无头后端.bat`；默认 `8420`（遇占用或 `winnat` 保留段自动切换空闲随机端口并写 `qimeng-data/runtime-endpoint.json`），数据在 `qimeng-data/` |
| Web / PWA | 由 PC 服务端托管 `web/dist`（统一窗口全屏、统一返回/LIFO 弹层栈、搜索与重复体检叠加保态/成对允许/并排对比、自动诊断包查阅） |
| Android 纯客户端 | 轻量纯客户端 APK，支持局域网自动发现、最近 5 地址记忆、LAN ↔ Tailscale 主备自动切换、1:1 原图直出与自动诊断包上报（见 [android/README](../android/README.md)） |
| 桌面连接壳 | Tauri 2 薄壳加载同源 Web UI（保存前匿名探活 `/api/v1/instance`、完整 origin 守卫、侧键/`Alt+←/→` 返回与 `--server-url` 端口跟随，见 [desktop/README](../desktop/README.md)） |
| 外部 AI 工具平台 | 本机 CLI / stdio MCP（[`tools/ai_maintenance/`](../tools/ai_maintenance/README.md)，`3.0.0 / 4.0.0 / 2026-12-21.1`，19 工具 + 11 场景 `guide(scene)`）；凭据走独立 AI client token + scope 审计 |

## 2. 当前源码、运行包与验证边界

| 端 / 分支 | 当前基线与凭证 | 装机现状与未验边界 |
|---|---|---|
| **PC 服务端 + Web（本机常驻装机）** | `master@061ef641`（schema `0030`；`ci` [`50617960820`](https://github.com/Surtr42u/qimeng-media/actions/runs/50617960820) 7/7 ✓、`docs` [`50617960728`](https://github.com/Surtr42u/qimeng-media/actions/runs/50617960728) 2/2 ✓、`build-pc` [`50618017873`](https://github.com/Surtr42u/qimeng-media/actions/runs/50618017873) ✓） | 2026-12-21 已校验 `release-manifest.json` 全部 138 项 SHA-256 与 `-version`（`0.2.3+061ef641`，`modified=false`），备份旧程序与升级前 `0029` 库（`integrity_check = ok`）至 `build/prev-a72ff788/`，以 `启动-无头后端.bat` 后台静默常驻；实证 `winnat` 占 `8420` 自动切端口并写 `runtime-endpoint.json`，`/readyz`、`/api/v1/instance` 与 `/` 均 200，运行库 `schema_migrations = (30, 0)`；离线 `restore-snapshot`、真实 FlClash 代理与日常 UI 回归待按需实测 |
| **Android 真机（`NX721J`）** | `master@061ef641`（`build-apk` [`50617988349`](https://github.com/Surtr42u/qimeng-media/actions/runs/50617988349) ✓，`versionCode=38`，`versionName=0.2.3`） | 2026-12-21 已通过 USB ADB 显式指定真机保留数据覆盖安装（`app-release.apk` `11,616,984` 字节，`Success`，未触碰 `emulator-5554`）；新功能/播放体验与蜂窝↔Wi-Fi 实网切网待日常使用回归；`OBS-2` 延后待 `BL-DIAG-1` 自动诊断命中后再修 |
| **Tauri 2 桌面连接壳** | `master@061ef641`（`build-desktop` [`50617992649`](https://github.com/Surtr42u/qimeng-media/actions/runs/50617992649) ✓） | 2026-12-21 已静默安装 `绮梦影库_0.1.0_x64-setup.exe /S` 并同步 `qimeng-media-desktop.exe`（`13,454,848` 字节）至 `desktop/src-tauri/target/release/`；侧键/`Alt+←` 与 `--server-url` 端口跟随待日常开启窗口实测 |
| **依赖安全基线** | `vite 8.3.4 → 8.4.4`（[PR #93](https://github.com/Surtr42u/qimeng-media/pull/93) → `master@0f32773f`，`security` [`50650787268`](https://github.com/Surtr42u/qimeng-media/actions/runs/50650787268) 7/7 ✓） | 已修复 `web` 端既有 `GHSA-p4f5-76q4-ffq7` 告警；Dependabot 现存 3 条 `web/package-lock.json` 中低告警（`#18`/`#19`/`#20`，`security.yml` 7/7 未阻断）列 Wave 3 按需跟进 |
| **未来 NAS 硬件** | `deploy/` amd64/arm64 Compose 与 `build-nas.yml` | 当前无 NAS 硬件，未来设备须重新部署与掉电/权限验收 |

## 3. 本地操作与安全约定

- **红线**：`8420`（及当前运行真库目录 `qimeng-data/`）为日常生产真库，**严禁任何测试写入**；Android 必须显式指定 `qimeng_api35` AVD 或用户授权真机，**严禁触碰 `emulator-5554`（雷电模拟器）**；密钥、Token、设备序列号、真实内网拓扑与含本机用户名的绝对路径严禁入库或入文档。
- **云端构建优先**：自动编译、全量单测、SDK 生成与出包走 GitHub Actions（工作流矩阵见 [ARCHITECTURE §10](ARCHITECTURE.md#10-工程基础设施)）；本地仅做源码/文档编辑与轻量静态检查（`tools/check_docs.py`、`tools/check_privacy.py`、`tools/check_migrations.py`），交付结论必须以同一 commit SHA 的云端通过 Run URL 为准。
- **已知受限例外与供应链**：日常 PC 启动脚本的 dev 免密与局域网监听仅限受信家庭内网（见 [SECURITY](SECURITY.md)）；`glib` GHSA-wrw7-89jp-8q8g 现行边界见 [SECURITY 依赖与供应链](SECURITY.md#依赖与供应链)。

## 4. 历史交付归档

- [2026-11-30～12-21 原地重构总控流程书与进度台账归档（Phase 1–7、PR #88–#92）](history/REFACTOR-RUNBOOK-ARCHIVE-20261221.md)
- [2026-11-30～12-07 Phase 1–5 重构台账与任务卡归档](history/REFACTOR-PHASE-1-5.md)
- [2026-11-06～12-07 交付与 Phase 1–5 交接归档](history/DELIVERY-20261106-20261207.md)
- 更早阶段快照与分期变更记录见 [历史索引](history/INDEX.md)。
