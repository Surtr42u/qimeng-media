# HANDOVER - 当前工作交接

> 只记录当前形态、最新装机/源码基线、在途任务书入口、剩余非阻断事项与本地操作红线。能力缺口见 [能力地图](CAPABILITY_MAP.md)，架构见 [ARCHITECTURE](ARCHITECTURE.md)，规则按 [AGENTS](../AGENTS.md) 路由读取。维护日期：2026-12-25。

## 现行基线与下一阶段入口（2026-12-25）

- **主干最新源码基线：`master@87a77cca`（schema `0030`，`0001`–`0030` 只增不改，下一可用编号 `0031`；Android `versionCode = 41`）**：
  - **2026-12-21 已结项重构与三波加固**：Phase 1–7、PR #88–#90、PR #92（`master@061ef641`，schema `0030`）、Wave 1–3（PR #95–#97）及 Phase 2b + Wave 3 收官（[PR #98](https://github.com/Surtr42u/qimeng-media/pull/98) `master@dbc84433`、`versionCode=39`，Dependabot 开放告警归 `0`）均已全绿合入；原重构总控书归档至 [REFACTOR-RUNBOOK-ARCHIVE-20261221](history/REFACTOR-RUNBOOK-ARCHIVE-20261221.md)。
  - **2026-12-22 增量演进（PR #100–#102，已合入 `master@87a77cca`）**：
    1. **PR #100（`a8b142ab`，Android `v40`）**：超大图首帧懒解与 `+1` 适配底图预热、在途原图下载单飞接力 + 200ms 取消宽限、120Hz 网格主线程瘦身与 Tab 防双实例、视频头部 2 MiB 纯内存秒开预热与拖拽 `CLOSEST_SYNC` 优化；
    2. **PR #101（`38a8e108`）**：MCP 宿主单类型 Schema 投影与协作取消、`asset.update` 批量化（`assetIds`/`items` ≤100）、本地 D-19 字幕脚手架 `tools/subtitle_kit/subtitle_tool.py` 及 `_server-common.cmd` 本机忽略覆写入口 `.env.local.cmd`；
    3. **PR #102（`87a77cca`，Android `v41`）**：Startup Profile DEX 排布、相册后台分组与 Compose 1.12 `LazyLayoutCacheWindow`、`ImageDecoder` + `ALLOCATOR_HARDWARE` 零拷贝底图、Media3 1.11 原生 `ScrubbingMode` + `DefaultPreloadManager` 内存预解复用（云端出包 Run `51069780197`）。
- **下一阶段研发集成进度（`feat/next-phase-v2` 进行中，尚未合入 `master` / 尚未出包装机）**：
  - 唯一执行总控：[**`docs/NEXT_PHASE_TASKBOOK.md`**](NEXT_PHASE_TASKBOOK.md)（`T-01`–`T-08`）。
  - **已合入集成分支 `feat/next-phase-v2`（Wave A + Wave B `W1`–`W6` 全量落盘）**：① Wave A（`4eb492a0` / `f91614fa`，schema `0031`、`ADR-0060`、OpenAPI、云端 `codegen.yml` Run `51749812953`）；② `W2`（`7e49af09`：双域层级标签业务/sidecar 导入 CLI/AI 标签权限收口/确定性备选端口池）；③ `W3`（`c3642651`：动态自适应推荐算法 v2/6 维搜索补全/常看标签 `tagId`+`scope` 聚合）；④ `W4`（`efdc7cb1`：Web 双域层级标签 UI、搜索 `tag` 徽标、推荐 3 模式卡片与 `T-07` 详情返回根修）；⑤ `W5`（`824e519a`：Android `versionCode=42` 双域层级标签/搜索 `tag` 徽标/推荐 3 模式/多端点自适应池与 Wi-Fi 同 `instanceId` 自愈，Tauri 桌面追端口与多端点回退）；⑥ `W6`（`20f6e3c1`：MCP `2026-12-25.1` 双域层级标签与端点发现适配、全量权威文档现态同步）。
  - **Wave C 终审与 PR #104 云端门禁**：独立只读 `@verifier` 终审结论 **`PASS`（0 P0 / 0 P1）**，5 项 P2 + 3 项 P3 改进已同批清偿；[PR #104](https://github.com/Surtr42u/qimeng-media/pull/104)（`6f2a6102`）取得 **16/17** 通过（`ci` 7/7 ✓、`docs` 2/2 ✓、`ai-api-pilot` 1/1 ✓、`security` 6/7，唯一失败为 `master` 既有 `es-toolkit <1.53.1` Dependabot PR #103），修补提交随后复验；**尚未合入 `master`、未出包装机，待用户授权后推进合入与 §4.5 生产部署/sidecar 导入**。
- **独立旁路 / 硬件外置非阻断事项**：
  1. **`OBS-2` Android 视频偶发卡顿/重缓冲**：2026-12-22 已整理只读取证报告 `docs/OBS-2-EVIDENCE-20261222.md`（暂存主工作区未提交），记录了 12-22 21:46–21:48 两条 `Video rebuffer`、服务端 `/media/orig` 慢请求与相关代码事实；独立排期，不与下一阶段总控任务书耦合。
  2. **播放器大文件、仓外项目与未来 NAS 验收**：`BiliPlayerView.kt` 与 `video-player.tsx` 暂不提前拆；仓外 `shiguang-bot` 仓库按需处理 `BL-MCP-4` / `bot_recent_groups`；日常三端交互回归、真实 FlClash 代理研究、蜂窝↔Wi-Fi 实网切网、离线 `restore-snapshot` 实机演练与未来购置 NAS 硬件后的部署/掉电/`0600`/`0700` 挂载卷权限复验仍按需推进。
- **主工作区未跟踪文件保护**：`inv2.json`、`server/.zcode-server.pid`、`server/console-buffer-20261207.txt` 及 `docs/OBS-2-EVIDENCE-20261222.md` 为本机现场未跟踪文件，提交时一律使用显式 `git add <files>`，**严禁 `git add -A` 或覆盖删除**。

## 1. 当前使用形态

面向 NAS 的自托管多端媒体库（单中心 Go 服务端 + 纯客户端）。当前用户尚无 NAS，以常开 PC 原生服务端过渡部署，未来 NAS 硬件须另行部署验收；原 Android 内嵌服务端与旧纯本地项目均已退役/停用（已迁入个人浏览/收藏等历史数据完整保留）。

| 使用方式 | 入口与现行形态 |
|---|---|
| PC 日常服务端 | 根目录 `启动-浏览器.bat` / `启动-无头后端.bat`（支持忽略文件 `.env.local.cmd` 本机覆写）；默认 `8420`（遇占用或 `winnat` 保留段自动切换空闲端口并写 `qimeng-data/runtime-endpoint.json`），数据在 `qimeng-data/` |
| Web / PWA | 由 PC 服务端托管 `web/dist`（统一窗口全屏、统一返回/LIFO 弹层栈、搜索与重复体检叠加保态/成对允许/并排对比、自动诊断包查阅） |
| Android 纯客户端 | 轻量纯客户端 APK，支持局域网自动发现、最近 5 地址记忆、LAN ↔ Tailscale 主备自动切换、1:1 原图直出与自动诊断包上报（见 [android/README](../android/README.md)） |
| 桌面连接壳 | Tauri 2 薄壳加载同源 Web UI（保存前匿名探活 `/api/v1/instance`、完整 origin 守卫、侧键/`Alt+←/→` 返回与 `--server-url` 端口跟随，见 [desktop/README](../desktop/README.md)） |
| 外部 AI 工具平台 | 本机 CLI / stdio MCP（[`tools/ai_maintenance/`](../tools/ai_maintenance/README.md)，主干 `2026-12-21.2` / `W6` 分支 `2026-12-25.1`，19 工具 + 11 场景 `guide(scene)`）；凭据走独立 AI client token + scope 审计 |

## 2. 当前源码、运行包与验证边界

| 端 / 分支 | 主干源码基线 / 已登记装机凭证 | 装机现状与未验边界 |
|---|---|---|
| **PC 服务端 + Web（本机常驻装机）** | 主干源码 `master@87a77cca`（PR #100/#102 无 Go/Web 改动，PR #101 仅更新本机脚本与 Python 工具）；已登记装机包 `master@dbc84433`（`build-pc` [`50815198722`](https://github.com/Surtr42u/qimeng-media/actions/runs/50815198722) ✓，schema `0030`） | 2026-12-21 已逐文件校验 `release-manifest.json` 123 项并备份旧版至 `build/prev-061ef641/`，只读校验 `qimeng.db`（`integrity_check = ok`，`schema_migrations = (30, 0)`）并常驻运行；离线 `restore-snapshot`、真实 FlClash 代理与日常 UI 回归待按需实测 |
| **Android 真机（`NX721J`）** | 主干源码 `master@87a77cca`（`versionCode=41`，云端 `build-apk` Run `51069780197` ✓）；已登记 USB 装机台账 `master@dbc84433`（`versionCode=39`，Run [`50815208334`](https://github.com/Surtr42u/qimeng-media/actions/runs/50815208334) ✓） | 2026-12-21 已通过 USB ADB 显式匹配真机 `NX721J` 保留数据覆盖安装 `v39`（未触碰 `emulator-5554`）；`v40`/`v41` 源码已合入并出包，真机实装回归与 `OBS-2` 排障按实际设备状态推进 |
| **Tauri 2 桌面连接壳** | 主干源码与已装机 `master@061ef641`（`build-desktop` [`50617992649`](https://github.com/Surtr42u/qimeng-media/actions/runs/50617992649) ✓） | 薄壳自动加载服务端同源 Web UI；直接双击启动自动追端口将在下一阶段任务书 `T-08` 补齐 |
| **依赖安全基线** | `master@dbc84433`（`security` [`50815166036`](https://github.com/Surtr42u/qimeng-media/actions/runs/50815166036) ✓） | `vite 8.4.4` 与 `web/package-lock.json` `minimatch 11.0.20` / `terser 5.51.4` 均已合入主干；后续每次 PR 独立核验依赖告警 |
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
