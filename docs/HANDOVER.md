# HANDOVER - 当前工作交接

> 只记录当前形态、最新装机/源码边界和下一步。能力缺口见 [能力地图](CAPABILITY_MAP.md)，架构见 [ARCHITECTURE](ARCHITECTURE.md)，规则按 [AGENTS](../AGENTS.md) 路由读取。维护日期：2026-12-21。

<a id="00d-2026-12-11-phase-5-装机现场phase-6-pr-83-审查断点与-phase-65-冻结"></a>
## 0.0d 2026-12-21 Phase 1–7、PR #88–#90 与 PR #92 已合入 `master@061ef641` 并完成三端静默装机

- **主干合入与三端装机现状**：
  - **Phase 1–7**（[PR #87](https://github.com/Surtr42u/qimeng-media/pull/87) → `master@a3c7c1ac`，schema `0029`）、[PR #88](https://github.com/Surtr42u/qimeng-media/pull/88)（`master@3bf7fd6d`）、[PR #89](https://github.com/Surtr42u/qimeng-media/pull/89)（`master@a72ff788`）、[PR #90](https://github.com/Surtr42u/qimeng-media/pull/90)（`master@bbc0eb50`）以及 **[PR #92](https://github.com/Surtr42u/qimeng-media/pull/92)**（`master@061ef641`，schema **`0030`**，`ci` [`50617960820`](https://github.com/Surtr42u/qimeng-media/actions/runs/50617960820) 7/7 ✓、`docs` [`50617960728`](https://github.com/Surtr42u/qimeng-media/actions/runs/50617960728) 2/2 ✓、`build-pc` [`50618017873`](https://github.com/Surtr42u/qimeng-media/actions/runs/50618017873) ✓、`build-apk` [`50617988349`](https://github.com/Surtr42u/qimeng-media/actions/runs/50617988349) ✓、`build-desktop` [`50617992649`](https://github.com/Surtr42u/qimeng-media/actions/runs/50617992649) ✓）均已合入 `master`。
  - **2026-12-21 三端静默装机记录（来源 `master@061ef641`）**：
    - **PC 服务端 + Web**：已校验 `release-manifest.json` 全部 138 项文件 SHA-256 与 `-version`（`0.2.3+061ef641`，`modified=false`），先停服备份旧二进制、`web/dist` 与升级前 `0029` 数据库副本（`PRAGMA integrity_check = ok`）至 `build/prev-a72ff788/`，覆盖更新后通过官方 `启动-无头后端.bat` 在后台无窗常驻启动；因本机 `winnat` 保留段占用 `8374–8473`，`BL-PORT-1` 自动切换空闲随机端口并写入 `qimeng-data/runtime-endpoint.json`，`/readyz`、`/api/v1/instance` 与首页 `/` 均返回 200，只读复核运行库 `schema_migrations = (30, 0)` 且 `duplicate_ignores` 表就绪。
    - **Windows 桌面连接壳**：已静默执行 `绮梦影库_0.1.0_x64-setup.exe /S`（退出码 0，无前台弹窗），并将安装后的 `qimeng-media-desktop.exe`（`13,454,848` 字节）同步至 `desktop/src-tauri/target/release/qimeng-media-desktop.exe`，保证桌面快捷方式与 `启动-桌面端.bat` 一致运行 `061ef641`；桌面壳交互功能待日常开启使用实测。
    - **Android 真机（`NX721J`）**：已通过 USB ADB 显式指定真机（未触碰 `emulator-5554`）执行保留数据覆盖安装 `app-release.apk`（`11,616,984` 字节，`versionCode=38`，`versionName=0.2.3`，`Success`）；真机页面/播放与自动诊断体验待日常使用回归。
    - **`OBS-2` 用户拍板延后**：按用户 2026-12-21 拍板，不再单独阻塞做手动视频卡死取证，由新版 APK 内置的 `BL-DIAG-1` 自动诊断上报在日后若复现时直接留存现场证据后再定位。
  - **依赖安全收口**：合入 `web/package.json` 与 `web/package-lock.json` 的 `vite 8.3.4 → 8.4.4` 升级（替代 Dependabot PR #91），消除 `security.yml` `npm-vulnerabilities (web)` 的 `GHSA-p4f5-76q4-ffq7` 告警。
- **PR #89（已合入 `master@a72ff788`；`ci` [`49299401344`](https://github.com/Surtr42u/qimeng-media/actions/runs/49299401344) / `docs` [`49299401450`](https://github.com/Surtr42u/qimeng-media/actions/runs/49299401450) / `security` [`49299401318`](https://github.com/Surtr42u/qimeng-media/actions/runs/49299401318) / `build-pc` [`49299457956`](https://github.com/Surtr42u/qimeng-media/actions/runs/49299457956) / `build-apk` [`49299467609`](https://github.com/Surtr42u/qimeng-media/actions/runs/49299467609) / `build-nas` [`49299472707`](https://github.com/Surtr42u/qimeng-media/actions/runs/49299472707) 全绿；待装机验收）**：
  - **`OBS-3`**：Android `ClientLogRecorder` 异步落盘（`buildEntry` 在调用线程完成轻量脱敏快照、`store.append` 与 flush 调度下沉 `Dispatchers.IO` + `writeMutex`，新增 `recordSync` 供 `DiagnosticsBootstrapper` 崩溃处理器同步落盘）、`SystemClock::elapsedRealtime` 单调时钟退避（+ 重试定时器 `ignoreBackoff = true` 防 NTP 回拨/提前唤醒中断）、`MainThreadWatchdog` `generation` 门控与单调 `tickId` 防前后台切换竞态，并修复 `DiagnosticsAndWatchdogTest` / `ClientLogRecorderTest` 2 条 CI 失败单测；服务端扩展 `POST/GET /api/v1/client-logs` 持久化留存与 AI 只读查询。
  - **`OBS-4` / `OBS-5`**：Go `applog.RotatingStore`（10 MiB × 7 份 JSONL 轮转）+ `GET /api/v1/system/{logs,diagnostics}` 与 `SystemStatus.runtime` 运行内核诊断暴露；`qimeng ai-client clean-retired-scopes` / `POST /api/v1/ai-clients/clean-retired-scopes` 幂等剥离存量退役 AI scope（同步 `build-nas.yml` 修复）。
  - **Go 媒体完整性硬门禁**：`filing/completeness.go` + `mediawrite` 落地防写入中抢跑（临时后缀/近 2s 修改 250ms 复核，返 `409 SOURCE_BUSY`）与纯 Go 容器完整性校验 + `ffprobe` 兜底（截断/空件返 `422 INCOMPLETE_MEDIA`）。
  - **MCP 自愈优化（规则包 `2026-12-14.1`）**：`health.check` 接入服务端/客户端日志与运行诊断，`files.browse` 标注 `likelyIncomplete`，`asset.ingest` 本地拦截未完成文件，`errors.py` `RECOVERY_NEXT_ACTIONS` 补齐 `CONFLICT` 等 Just-in-Time `nextAction` 自愈引导。
  - **双端标签多选池排序对齐**：Android（`core/model/TagOrder.kt` `orderTagsByName` 覆盖 `DetailTagOrder`、`SdkMediaRepositories.tags()`、`HomeViewModel`、`AlbumViewModel`）与 Web（`web/src/lib/tag-order.ts` `sortTagsByName` 覆盖 `useTags`、`PanelFilters`、`AssetTagRow`）统一按中文拼音 + 数字自然序排列，保留详情已挂载标签关联时间倒序。
- **PR #90（已合入 `master@bbc0eb50`；`ci` [`49311763522`](https://github.com/Surtr42u/qimeng-media/actions/runs/49311763522) / `docs` [`49311763357`](https://github.com/Surtr42u/qimeng-media/actions/runs/49311763357) / `security` [`49311763219`](https://github.com/Surtr42u/qimeng-media/actions/runs/49311763219) / `build-apk` [`49311882864`](https://github.com/Surtr42u/qimeng-media/actions/runs/49311882864) 全绿；零 Migration，待真机装机回归）**：
  - **视频起播闪退（P0）**：`AdaptiveVideoLoadControl` 移除 Kotlin 接口委托 `: LoadControl by delegate`，改为显式转发 Media3 1.11.1 `LoadControl` 全部非废弃方法并在 `onStopped`/`onReleased` 清理播放器状态，根治 `getBackBufferDurationUs not implemented` 崩溃并补齐生命周期回归单测；
  - **缩略图已缓存滑动变灰重解**：`QimengMediaGrid` 恢复可见 `AssetCard` `paused = false`（`isFastFling` 仅停后台 `P2/P3` 预取），`QimengThumbnail` 在 `paused = true` 时改 `networkCachePolicy(DISABLED)` 保缓存 0 灰块，`CoilMemoryPolicy` 将 `TRIM_MEMORY_UI_HIDDEN` 从 `CLEAR` 改为 `TRIM_HALF`；
  - **原图无遮挡直出与 10 MB 原图 4 处底层瓶颈**：按用户最新拍板彻底移除 `OriginalLoadingOverlay` 加载圈及未用字符串且不恢复缩略图垫底（加载期保持干净舞台底色、原图就绪直接 1:1 上屏）；`OriginalFileStore` 升级 `256 KiB` 流读与默认零回调、`OriginalImageLoaderPipeline` 补 `memoryCacheKey(stableKey)` / `HARDWARE_BITMAP` 跳过冗余文件头探测 / `TILED_ORIGINAL` 首帧不阻塞亮度采样、`TiledOriginalImageController.open` 并行建索引与解底图、`DetailPreloadPolicy` 放宽至 `16 MiB` / `64 MiB` 像素。
- **当前接手清单与工作区提醒**：
  1. **主工作区保护**：`inv2.json`、`server/.zcode-server.pid`、`server/console-buffer-20261207.txt` 为未跟踪现场文件，操作时**严禁 `git add -A` 或覆盖**；
  2. **当前剩余（非阻断）**：日常使用回归（PC/Web/桌面壳/真机 `NX721J` 新功能与早期未验的离线 `restore-snapshot` 演练、真实 FlClash 代理外部查询、蜂窝↔Wi-Fi 实网切网）；`OBS-2` 延后待 `BL-DIAG-1` 自动诊断包捕获复现再修；Phase 2b（移除过渡字段 `size`/`thumbUrlMd`）待双端稳跑新版后收口；仓外 `shiguang-bot` 仓库按需另行处理 `BL-MCP-4` / `bot_recent_groups`；未来 NAS 硬件购置后另行部署验收。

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
| **PC 服务端 + Web（本机常驻装机）** | `master@061ef641`（`build-pc` [`50618017873`](https://github.com/Surtr42u/qimeng-media/actions/runs/50618017873)，schema `0030`） | 2026-12-21 已静默升级并后台常驻运行（`/readyz`、`/api/v1/instance` 与首页 200，已实证 `winnat` 占用 8420 时自动切换空闲随机端口并写 `runtime-endpoint.json`，已保留 `build/prev-a72ff788/` 旧二进制与 `0029` DB 副本）；离线 `restore-snapshot` 实机恢复演练、真实 FlClash 代理外部查询与日常 UI 交互回归待按需实测 |
| **Android 真机（`NX721J`）** | `master@061ef641`（`build-apk` [`50617988349`](https://github.com/Surtr42u/qimeng-media/actions/runs/50617988349)，`versionCode=38`） | 2026-12-21 已通过 USB ADB 保留数据覆盖安装（`app-release.apk` `11,616,984` 字节）；Phase 6.5 / `OBS-1` / PR #88–#90 / PR #92（搜索直焦 + `BL-DIAG-1` 自动诊断上报）及蜂窝↔Wi-Fi 实网切网待日常使用回归；`OBS-2` 已按用户拍板延后，等自动诊断上报命中后再修 |
| **Tauri 2 桌面连接壳** | `master@061ef641`（`build-desktop` [`50617992649`](https://github.com/Surtr42u/qimeng-media/actions/runs/50617992649)） | 2026-12-21 已静默安装 `绮梦影库_0.1.0_x64-setup.exe /S` 并同步 `qimeng-media-desktop.exe` 至 `desktop/src-tauri/target/release/`；侧键/`Alt+←` 与 `--server-url` 端口跟随待日常开启窗口实测 |
| **最近已合入功能/安全批次** | **PR #92**（`master@061ef641`，schema `0030`）与 `vite 8.4.4` 安全收口 | PR #92 主干 `ci`/`docs`/三端出包全绿并已完成三端静默装机；`vite 8.3.4 → 8.4.4` 补丁修复既有 `npm-vulnerabilities (web)` 告警 |
| **未来 NAS 硬件** | `deploy/` amd64 Compose | 当前无 NAS 硬件，未来设备须重新部署与掉电/权限验收 |

## 3. 本地操作与安全约定

- **红线**：`8420` 为日常生产真库，严禁任何测试写入；Android 必须显式指定 `qimeng_api35` AVD 或用户授权真机，**严禁触碰 `emulator-5554`（雷电模拟器）**；密钥、Token、设备序列号、真实内网拓扑与含本机用户名的绝对路径严禁入库或入文档。
- **云端构建优先**：自动编译、全量单测、SDK 生成与出包走 GitHub Actions；本地仅做源码/文档编辑与轻量静态检查（`tools/check_docs.py`、`tools/check_privacy.py`、`tools/check_migrations.py`），交付结论必须以同一 commit SHA 的云端通过 Run URL 为准。
- **已知受限例外与供应链**：日常 PC 启动脚本的 dev 免密与局域网监听仅限受信家庭内网（见 [SECURITY](SECURITY.md)）；`glib` GHSA-wrw7-89jp-8q8g 现行边界见 [SECURITY 依赖与供应链](SECURITY.md#依赖与供应链)。

## 4. 历史交付归档

- [2026-11-06～12-07 交付与 Phase 1–5 交接归档](history/DELIVERY-20261106-20261207.md)（含 Phase 1–5 装机/合入过程与早期 AI 平台交付明细）
- [2026-11-30～12-07 Phase 1–5 重构台账与任务卡归档](history/REFACTOR-PHASE-1-5.md)
- 更早阶段快照见 [历史索引](history/INDEX.md)（`DELIVERY-20261104-20261106` ～ `DELIVERY-20261020`）。
