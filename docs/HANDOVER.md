# HANDOVER - 当前工作交接

> 只记录当前形态、最新装机/源码基线、在途事项、剩余非阻断事项与本地操作红线。能力缺口见 [能力地图](CAPABILITY_MAP.md)，架构见 [ARCHITECTURE](ARCHITECTURE.md)，规则按 [AGENTS](../AGENTS.md) 路由读取。维护日期：2026-12-29。

## 现行基线与近期交付（2026-12-29）

- **在途特性分支 `perf/nas-full-stack-optimization`（schema `0033`，`0001`–`0033` 只增不改，下一可用编号 `0034`；待云端门禁通过后合入 `master`）**：
  - **源码实现、独立复核与本地校验完成（明细见 [CHANGELOG](CHANGELOG.md) 第七百七十七笔）**：① Go 服务端 + `deploy/`：SQLite `temp_store(MEMORY)` 与 `store.OpenReadOnly` 只读池、Migration `0033`（4 组索引，含 `(id, type)`）、FTS5 `MATCH` 预筛与 sargable/单遍 SQL、只读短缓存族 + 异步 `DailyShownWriter`、`phashbackfill` 缩略图配置漂移检测、单遍 `ffmpeg` + 16k ETag LRU（`sendfile(2)`）、扫描 `64` 条/`250ms` 微批次 + HDD 休眠（`QIMENG_SCANNER_POLL_INTERVAL=off|0`）+ `ENOSPC` 退避 + 独立 `QIMENG_TRASH_DIR`、后台 `4,096` 条指数失败隔离、`h2c`/内置 `-healthcheck`/内嵌 `tzdata`/`Dockerfile` & `docker-compose.yml` NAS 适配，以及 `SuggestSeriesNames`/`SequenceGaps.Next`/`BatchOrganize(namingPrefix)` 全链路强制补最小空号；② Web/Desktop/Android/MCP/CI：Workbox 瘦身（仅缓存带 `?v=` 的 `/media/thumb/`）、Vite 8 Rolldown `codeSplitting.groups`、连切视频 `150ms` 停稳闸与显式释放、`.content` 内滚显式 `root` 的 `1200–2000px` 无感翻页与 `1600px` 封面预拉（`scroll-preload.ts`）；Desktop `3200ms` 并发追端口 / `150ms` UDP 早退 / 共享客户端 / `2 MiB` 日志轮转；Android `localeFilters` / 异步缓存预热 / `AtomicReference` 未计费门控 / 纯探活单次提交并发自愈 / 视频连切 `350ms` 停稳闸与海报键对齐；MCP 写超时线性中止 / `media_naming` `used_numbers` 多空号防冲突 / `asset.organize` 强制 `fillGaps=true` / `asset.trash` 合并版回填引导；CI 缓存收敛与 `build-nas.yml` 可选 GHCR。独立双审与合并前总审（Gemini 4 Neon 高思考强度）均已通过，P0/P1/P2/P3 清零。
  - **待云端与实机验收（禁止误写通过）**：因改动 `server/internal/store/queries/*.sql`、Migration `0033` 与 `api/openapi.yaml` 3 处描述/默认值，推送后须先跑云端 `codegen.yml` 回收 `server/internal/store/db/*.sql.go` 与 `api/sdk.lock`，再以 PR 上 `ci.yml`（全 7 job）、`security.yml`、`docs.yml` 全绿为准；目标 NAS 硬件（VA-API、`QIMENG_TRASH_DIR`、HDD 休眠、掉电）与真机 `NX721J` 仍待实机验收。
- **主干已合入基线（schema `0032`，Android `versionCode = 42`）**：
  - **2026-12-21～12-22 重构与性能演进（已合入 `master`）**：Phase 1–7 原地重构（[REFACTOR-RUNBOOK-ARCHIVE-20261221](history/REFACTOR-RUNBOOK-ARCHIVE-20261221.md)）、PR #95–#98（`master@dbc84433`）与 PR #100–#102（`master@87a77cca`，Android `v40`/`v41` 启动/网格/显存底图/预解复用、MCP 宿主适配与本地字幕脚手架）均已全绿合入。
  - **2026-12-25 下一阶段总控（[PR #104](https://github.com/Surtr42u/qimeng-media/pull/104)，已合入 `master@00e4df8d`）**：按已结项归档的 [NEXT_PHASE_TASKBOOK-ARCHIVE-20261226](history/NEXT_PHASE_TASKBOOK-ARCHIVE-20261226.md)（`T-01`–`T-08`）交付双域内置层级标签（Migration `0031`、`ADR-0060`、`import-tag-sidecar` CLI）、6 维加权搜索补全与空态推荐、动态自适应推荐算法 v2 + 3 模式（去 9 滑块、常规/COS 物理隔离）、Web `goNeighbor` 返回根修、全场景多端点网络自愈（Go 备选端口池、Android 同 `instanceId` 多端点池与 Wi-Fi UDP 自愈、Tauri 启动追端口）及 MCP `2026-12-25.1`。
  - **2026-12-26 三端 UI/UX 全面优化与全维度统计升级（[PR #105](https://github.com/Surtr42u/qimeng-media/pull/105)，已合入 `master@303e6b45`）**：
    1. 三端统一 `Obsidian Clean` 清爽底幕（Web `#F7F8FA`/`#FFFFFF` + `#111216`/`#181A20`，Android 中性墨灰主色 `#2B2E38`/`#DCE0EC` 配柔蓝图表点缀 `#53A4E8`）、滑动小胶囊分段导航、Web 顶部紧凑两行轻玻璃筛选栏与 `Ctrl+K` 命令面板、维护页保留顶部实时监控卡并收拢 5 大高频运维入口、统一子页 `← 上级页` 返回头；
    2. 全栈扩展 `StatsOverview` 静态库健康（`libraryHealth`）、互动汇总（`engagement`）与窗口入库增长（`libraryGrowth`），同步升级 Web 数据页/浏览回顾与 Android 统计页（主页独立「库健康与互动」卡，分布详情聚焦类型/来源构成不重复呈现，返回静默刷新消除折线重建卡顿）；
    3. Android 实机深度打磨：详情原图转场改为纯淡入并在 `ZoomImageView` 锁定未缩放居中消除偏移错位、万能筛选弹层紧凑一屏化（顺位并入排序标题行、标签模式并入标签标题行、工具栏收拢「显示隐藏」与「+ 添加」、统一 28dp 紧凑胶囊间距）。
  - **2026-12-26 生产库 sidecar 标签植入、全部 Dependabot 依赖升级与 `ADR-0047` 退役（[PR #106](https://github.com/Surtr42u/qimeng-media/pull/106)，已合入 `master@5594406c`）**：
    1. **双域标签 sidecar 植入完成**：写前自动生成 `0600` 在线热备快照至 `build/pre-sidecar-20261226.local/qimeng-pre-sidecar.db`（含 `.sha256`），单事务幂等植入图集 **77 标签（24 条层级边、4,923 条绑定覆盖 713 资产，含 `后入→后入式`、`束缚→拘束` 归一）** 与视频 **12 子标签（总计 37 视频标签、12 条层级边、含 `连体丝袜`）**，只读校验 `PRAGMA integrity_check = ok` 且跨类全文检索（`丝袜`/`黑丝`/`过膝靴`/`全裸`）即时生效；
    2. **全部 6 项 Dependabot 依赖合批升级并退役本地 `vendor/glib`**：升级 `web/es-toolkit 1.54.0`（修复最后 1 条 Dependabot 安全告警）、`web/lucide-react 1.94.0`、`server/gopsutil v4.26.11`、`desktop/@tauri-apps/cli 2.12.6`、`desktop/tauri 2.13.0`（原生升级至安全上游 `glib 0.22.11`，按 `ADR-0047` 退役条件整件移除 `desktop/vendor/glib/`、`[patch.crates-io]`、`tools/check_glib_patch.py` 与 `security.yml` `glib-regression`）与 `.github/workflows` `setup-gradle v6.4.1`；原 `docs/NEXT_PHASE_TASKBOOK.md` 已移入 `docs/history/` 归档。
  - **2026-12-26 `OBS-2` 视频缓冲/邻位限流、双端诊断抓包升级与 NAS/PC 后端性能调优（[PR #107](https://github.com/Surtr42u/qimeng-media/pull/107) + [PR #108](https://github.com/Surtr42u/qimeng-media/pull/108) + `perf/nas-tuning-m0032-mcp-keepalive`）**：
    1. **Android `OBS-2` 与筛选/搜索收口**：视频缓冲硬顶 `24/36/48 MiB` + `PlayerScopedAllocator` 隔离、视频海报态跳过大图预载与全量 `runtime_telemetry`/停顿/重缓冲诊断；[PR #108](https://github.com/Surtr42u/qimeng-media/pull/108)（`master@32fb61ae`）根治 `QimengSegmentedPill` 筛选分段胶囊居中偏移，双端空态推荐搜索升至 16 条多信号智能混排 +「换一批」刷新，并对齐 `api/openapi.yaml` 3 处旧文案；
    2. **Go 服务端面向绿联 DXP4800 Plus（6 线程 / ≥8 GB DDR5）与 PC 的性能调优及 Migration `0032`**：保留零 STW `runtime/metrics`、`sysStatusAdapter` 2s 缓存、`scanner` 未变文件跳过冗余祖先校验、`perceptualhash` `YCbCr` 快路径与慢请求 `bytes`/`clientCanceled`/`range` 遥测；将 SQLite 回调至 `cache_size(-32000)`（32 MiB/连接）、连接池 `8` 开/`4` 闲/`10m` 回收（维持 WAL/FULL/`journal_size_limit(64 MiB)`）、FFmpeg `-threads` 改为核数阶梯（≤2→1、3–4→2、5–8→3、≥9→4）、`facetQueryConcurrency=6`；新增只增 Migration `0032`（`idx_view_events_recommend_cover (asset_id, day, kind, seconds, started_at)`）消除推荐冷算与多信号搜索推荐全表回表及临时 B-tree；
    3. **现网图集标签树收拢、退役凭据清理与 MCP `2026-12-26.1`**：现网经热备（`build/pre-tag-reorg-20261226.local/`）与官方 API 完成图集顶层标签 `53 → 13` 收拢（总 84 标签、713 资产祖先回填、`0` 缺失、`integrity_check = ok`），并经 `clean-retired-scopes` 清理 4 条活跃凭据退役 scope 与吊销 2 条纯退役旧凭据；MCP 工具层升级纯标准库线程安全 Keep-Alive HTTP/HTTPS 连接池与 `2026-12-26.1` 13 根标签树防打散引导。
- **独立旁路 / 硬件外置事项**：
  1. **播放器大文件、仓外项目与未来 NAS 验收**：`BiliPlayerView.kt` 与 `video-player.tsx` 暂不提前拆；仓外 `shiguang-bot` 按需处理；真实 FlClash 代理、蜂窝↔Wi-Fi 实网切网、离线 `restore-snapshot` 实机演练与未来购置 NAS 硬件后的部署/掉电/`0600`/`0700` 权限复验仍按需推进。
- **主工作区未跟踪文件保护**：`inv2.json`、`server/.zcode-server.pid`、`server/console-buffer-20261207.txt` 及 `docs/OBS-2-EVIDENCE-20261222.md` 为本机现场未跟踪文件，提交时一律使用显式 `git add <files>`，**严禁 `git add -A` 或覆盖删除**。

## 1. 当前使用形态

面向 NAS 的自托管多端媒体库（单中心 Go 服务端 + 纯客户端）。当前用户尚无 NAS，以常开 PC 原生服务端过渡部署，未来 NAS 硬件须另行部署验收；原 Android 内嵌服务端与旧纯本地项目均已退役/停用（已迁入个人浏览/收藏等历史数据完整保留）。

| 使用方式 | 入口与现行形态 |
|---|---|
| PC 日常服务端 | 根目录 `启动-浏览器.bat` / `启动-无头后端.bat`（支持忽略文件 `.env.local.cmd` 本机覆写）；默认 `8420`（遇占用或 `winnat` 保留段自动切入备选端口池 `18420/28420/38420` 并写 `qimeng-data/runtime-endpoint.json`），数据在 `qimeng-data/` |
| Web / PWA | 由 PC 服务端托管 `web/dist`（Obsidian Clean 清爽视觉、两行轻玻璃筛选、统一窗口全屏、统一返回/LIFO 弹层栈、全维度数据统计与自动诊断包查阅） |
| Android 纯客户端 | 轻量纯客户端 APK（`versionCode=42`），支持同 `instanceId` 多端点自适应池、Wi-Fi UDP 自愈、1:1 原图直出、紧凑筛选弹层与自动诊断包上报（见 [android/README](../android/README.md)） |
| 桌面连接壳 | Tauri 2 薄壳加载同源 Web UI（启动追端口与多端点回退、保存前匿名探活 `/api/v1/instance`、完整 origin 守卫与侧键/`Alt+←/→` 返回，见 [desktop/README](../desktop/README.md)） |
| 外部 AI 工具平台 | 本机 CLI / stdio MCP（[`tools/ai_maintenance/`](../tools/ai_maintenance/README.md)，`2026-12-26.1`，19 工具 + 11 场景 `guide(scene)`，内置纯标准库 Keep-Alive 连接池、双域标签树与备选端口探测）；凭据走独立 AI client token + scope 审计 |

## 2. 当前源码、运行包与验证边界

| 端 / 范围 | 运行包来源与基线 | 装机现状与未验边界 |
|---|---|---|
| **PC 服务端 + Web（本机装机）** | 云端 `build-pc` [`51967305385`](https://github.com/Surtr42u/qimeng-media/actions/runs/51967305385) ✓（`master@32fb61ae`，schema `0031`，`124/124` SHA-256 核验）；现网已完成图集 `53 → 13` 顶层标签收拢（热备 `build/pre-tag-reorg-20261226.local/`）与退役 AI 凭据清理 | 2026-12-26 已冷备旧版至 `build/prev-21cb2d9e-20261226.local/` 并更新上线 `0.2.3+32fb61ae235b`（含 PR #106–#108 全部变更），实测 16 条多信号推荐搜索与 13 根图集标签树即时生效；前序 Migration `0032` 与本批 `perf/nas-full-stack-optimization`（Migration `0033`）待云端门禁通过后按需再次出包；离线 `restore-snapshot` 与真实 FlClash 代理按需实测 |
| **Tauri 2 桌面连接壳（本机装机）** | 云端 `build-desktop` [`51912490981`](https://github.com/Surtr42u/qimeng-media/actions/runs/51912490981) ✓（`29a50b3e`） | 2026-12-26 已静默覆盖安装至本机用户程序目录并同步至 `desktop/src-tauri/target/release/`，包含 `T-08` 启动追端口与多端点回退；依赖升级 `tauri 2.13.0`（[PR #106](https://github.com/Surtr42u/qimeng-media/pull/106)）合入后按需再出包 |
| **Android 真机（`NX721J`）** | 已装机 `master@303e6b45`（`versionCode=42`）；最新候选包 `master@32fb61ae` 已由云端 `build-apk` [`51967310270`](https://github.com/Surtr42u/qimeng-media/actions/runs/51967310270) ✓ 出包并落盘 `build/apk-32fb61ae-20261226.local/app-release.apk` | `32fb61ae` 候选包已含 `PR #107`（`OBS-2` 缓冲/诊断）与 `PR #108`（分段胶囊居中 + 16 条推荐搜索），待真机 `NX721J` 插线后保留数据直覆安装并实机目视验收（严禁触碰 `emulator-5554`）；实网切网按需推进 |
| **依赖安全基线** | 全部 6 项 Dependabot 升级合批过 `ci`/`docs`/`security` 全绿（`es-toolkit 1.54.0` 归零安全告警，`tauri 2.13.0` 原生升级 `glib 0.22.11` 退役 `ADR-0047`） | 后续仍按 Dependabot 每周候选 + 人工审阅过门禁推进 |
| **未来 NAS 硬件** | `deploy/` amd64/arm64 Compose 与 `build-nas.yml` | 当前无 NAS 硬件，未来设备须重新部署与掉电/权限验收 |

## 3. 本地操作与安全约定

- **红线**：`8420`（及当前运行真库目录 `qimeng-data/`）为日常生产真库，**严禁任何测试写入**；Android 必须显式指定 `qimeng_api35` AVD 或用户授权真机，**严禁触碰 `emulator-5554`（雷电模拟器）**；密钥、Token、设备序列号、真实内网拓扑与含本机用户名的绝对路径严禁入库或入文档。
- **云端构建优先**：自动编译、全量单测、SDK 生成与出包走 GitHub Actions（工作流矩阵见 [ARCHITECTURE §10](ARCHITECTURE.md#10-工程基础设施)）；本地仅做源码/文档编辑与轻量静态检查（`tools/check_docs.py`、`tools/check_privacy.py`、`tools/check_migrations.py`），交付结论必须以同一 commit SHA 的云端通过 Run URL 为准。
- **已知受限例外与供应链**：日常 PC 启动脚本的 dev 免密与局域网监听仅限受信家庭内网（见 [SECURITY](SECURITY.md)）；`ADR-0047` `glib` 本地补丁已随 `tauri 2.13.0` 升级至上游 `glib 0.22.11` 整件退役。

## 4. 历史交付归档

- [2026-12-25～12-26 下一阶段总控任务书归档（`T-01`–`T-08` 与 sidecar 植入结项）](history/NEXT_PHASE_TASKBOOK-ARCHIVE-20261226.md)

- [2026-11-30～12-21 原地重构总控流程书与进度台账归档（Phase 1–7、PR #88–#92）](history/REFACTOR-RUNBOOK-ARCHIVE-20261221.md)
- [2026-11-30～12-07 Phase 1–5 重构台账与任务卡归档](history/REFACTOR-PHASE-1-5.md)
- [2026-11-06～12-07 交付与 Phase 1–5 交接归档](history/DELIVERY-20261106-20261207.md)
- 更早阶段快照与分期变更记录见 [历史索引](history/INDEX.md)。
