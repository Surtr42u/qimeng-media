# `qimeng-media` 原地重构 Phase 1–5 已结项台账、裁决与任务卡归档

> **归档状态（2026-12-11 从现行总控书退役）**：本文件完整保留 2026-11-30～2026-12-07 期间已全绿合入 `master@fe7afaae`（schema `0026 → 0028`）并于 2026-12-07 装机 8420 PC 与真机的 **Phase 1–5** 进度总表（`P1-1`–`P5-6`）、架构裁决（`D-01`–`D-10`、`D-12`、`D-16`–`D-18`、`D-20`）与详细任务卡交付记录，避免现行流程书上下文膨胀。
> - **现行总控入口**：仍在途与待启动的 Phase 6 / Phase 6.5 / Phase 7、跨阶段现行裁决（`D-11`、`D-13`–`D-15`、`D-19`、`D-21`–`D-23`）与 §7 稳定性专项请见 [`docs/REFACTOR_RUNBOOK.md`](REFACTOR-RUNBOOK-ARCHIVE-20261221.md)。
> - **历史不覆盖现状**：`D-20` #5 中涉及 Android 详情缩略图垫底、全量软解与无字节上限视频缓冲的早期条款，已于 2026-12-11 由现行总控书 `D-23` 正式升级替代；现行实现与交付边界以 [`HANDOVER.md`](../HANDOVER.md) 及各领域权威文档为准。

---

## 1. Phase 1–5 模块化进度总表（归档）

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
| `P3-1` | Phase 3 | 服务端搜索分词增强（`天使15` 命中 `天使 15`）+ 删库主动 `cancel()` 在途扫描 | Phase 2 `DONE` | `G3-A` | `DONE` | `master` (PR #75) | `6cc1b6e3` / `e76bf2b7` | `ci` `46636112964`（7/7 ✓）/ `docs` `46636112983`（2/2 ✓）/ `security` `46636112948`（7/7 ✓）/ `ai-api-pilot` `46636113153`（1/1 ✓） | 已合入 `master`；`searchtoken.Match` 纯函数尾数分词（`D-06`）+ `CancelLibraryScan` 删库/禁用主动取消在途扫描 |
| `P3-2` | Phase 3 | 服务端 `/api/v1/instance`（稳定 `instanceId`）+ Android 搜索输入框光标置尾与 `×` 清空 | Phase 2 `DONE` | `G3-A` | `DONE` | `master` (PR #75) | `6cc1b6e3` / `733f8e36` / `40826f88` / `e76bf2b7` | `codegen` `46599921711` ✓ / `ci` `46636112964`（7/7 ✓）/ `docs` `46636112983` ✓ / `security` `46636112948` ✓ | 已合入 `master`；匿名 `GET /api/v1/instance`（`kv_settings` 持久化 `instanceId` + `Cache-Control: no-store`）+ Android `SearchScreen` 光标置尾与 `×` 清空保焦点 |
| `P3-3` | Phase 3 | Android LAN ↔ Tailscale 主/备地址无感自动切换 | `P3-2` | `G3-B` | `DONE` | `master` (PR #75) | `66adf6f5` / `3c6384f3` / `e76bf2b7` | `ci` `46636112964`（`android` 4m52s ✓）/ `docs` `46636112983` ✓ / `security` `46636112948` ✓ | 已合入 `master`；严格主/备白名单、禁 UDP 发现切登录态、蜂窝跳过私网、先匿名验 `/api/v1/instance`（`D-07`）；蜂窝↔Wi-Fi Tailscale 实网切网待实网回归 |
| `P3-4` | Phase 3 | Tauri 2 桌面壳轻量增强（保存前 `/api/v1/instance` 探活 + 完整 origin 守卫 + 切服关子窗） | `P3-2` | `G3-B` | `DONE` | `master` (PR #75) | `0ee571d1` / `40826f88` / `e76bf2b7` | `ci` `46636112964`（`desktop` 2m45s ✓）/ `docs` `46636112983` ✓ / `security` `46636112948` ✓ | 已合入 `master`；Rust 侧 `.no_proxy()` 匿名探活、`navigation_allowed` 完整 origin 与 `on_new_window` 守卫、切服关闭旧子窗；Windows 桌面壳待另行出包验收 |
| `P3-5` | Phase 3 | Phase 3 云端全套 CI（含 Windows/Android/Desktop）与外挂字幕回归核查、收口汇报 | `P3-1..P3-4` | 串行收口 | `DONE` | `master` (PR #75) | `e76bf2b7` | `codegen` `46599921711` ✓ / `ci` `46636112964`（7/7 ✓）/ `docs` `46636112983`（2/2 ✓）/ `security` `46636112948`（7/7 ✓）/ `ai-api-pilot` `46636113153`（1/1 ✓） | 已 17/17 全绿合入 `master`；未向 8420 写测试数据、未触碰 `emulator-5554` |
| `P4-1` | Phase 4 | Migration `0027`（`content_sha256`、`content_version`、`file_intents`、`asset_merges`）+ 后台 I/O 三级让路调度器 | Phase 3 `DONE` | `G4-A` | `DONE` | `master` (PR #77) | `6f8ab17d` / `bd2475d4` / `8758299c` / `3954fa33` | `codegen` `46644369367` / `46702457330` ✓ / `ci` `46703317922` ✓ / `docs` `46703312388` ✓ / `security` `46703312419` ✓ / `ai-api-pilot` `46703312296` ✓ | 已合入 `master@3954fa33`；含存量后台低速单并发补算 Worker 与 `ingest-local` 大小快路径（`D-08`/`D-09`） |
| `P4-2` | Phase 4 | 显式文件意图恢复 + 双 `os.Root` 补齐 + Windows 仅大小写改名保护 | `P4-1` | `G4-B` | `DONE` | `master` (PR #77) | `cdab4992` / `843e19d4` / `8758299c` / `3954fa33` | `ci` `46703317922`（`server` `-race` + `server-windows-filing` ✓）/ `docs` `46703312388` ✓ / `security` `46703312419` ✓ | 已合入 `master@3954fa33`；常态空表仅崩溃恢复，移动死锁/暂存清理/大小写两步恢复/fsync 已加固（`D-10`） |
| `P4-3` | Phase 4 | 扫描按哈希保身份（`reconcile` 升级）+ 上传/入库防重 + 原件无损替换端点 | `P4-2` | `G4-C` | `DONE` | `master` (PR #77) | `c8d6660b` / `8f9c72f7` / `8758299c` / `3954fa33` | `codegen` `46696911646` / `46702457330` ✓ / `ci` `46703317922` ✓ / `docs` `46703312388` ✓ / `security` `46703312419` ✓ | 已合入 `master@3954fa33`；搬家改名哈希保身份、三通道 `duplicatePolicy`、乐观锁 `content_version` 无损替换（旧原件入回收站） |
| `P4-4` | Phase 4 | 同指纹重复体检只读接口 + 事务合并端点（含 `view_events` ADR 例外、字幕提示与回收站）+ Web 体检页 | `P4-2`, `P4-3` | `G4-D` | `DONE` | `master` (PR #77) | `a19ec74f` / `60d544f7` / `ccaafe1d` / `8f9c72f7` / `8758299c` / `3954fa33` | `codegen` `46696911646` / `46702457330` ✓ / `ci` `46703317922`（`web` + `sdk-chain` + `android` + `server` ✓）/ `docs` `46703312388` ✓ / `security` `46703312419` ✓ | 已合入 `master@3954fa33`；ADR-0059、强制同 `library.kind` 合并、重算 `asset_daily_stats`、Web `/maintenance/duplicates` 体检页（`D-11`） |
| `P4-5` | Phase 4 | Phase 4 云端 Linux race + Windows 原生文件 CI + 独立只读审查 + 收口汇报 | `P4-1..P4-4` | 串行收口 | `DONE` | `master` (PR #77) | `8758299c` / `0c7b1753` / `3954fa33` | 代码基线 `8758299c` 与终稿 `0c7b1753` 均 17/17 云端 CI 全绿：`ci.yml` `46706514709`（7/7 ✓）/ `docs.yml` `46706514763`（2/2 ✓）/ `security.yml` `46706514732`（7/7 ✓）/ `ai-api-pilot.yml` `46706514997`（1/1 ✓）/ `codegen.yml` `46702457330` ✓ | 已合入 `master@3954fa33`；2026-12-02 已完成 PC/Android 静默装机（均保持未启动待用户自行启机验收） |
| `P5-1` | Phase 5 | Migration `0028`：出处/角色真相化（`source_origin` + `asset_characters` 无 `RENAME` 重建与复合主键/FTS/`VIEW asset_search_text`/覆盖索引 EXPLAIN 断言）+ `libraries.allowed_media_types` | Phase 4 `DONE` | `G5-A` | `DONE` | `master` ([PR #81](https://github.com/Surtr42u/qimeng-media/pull/81)) | `c11c61fb` / `642b11a7` / `44fbce04` / `dc2dbb1f` / `fe7afaae` | `codegen` `47623851405` ✓ / PR #81 `dc2dbb1f` 17/17 ✓（`ci` [`47759502314`](https://github.com/Surtr42u/qimeng-media/actions/runs/47759502314) 7/7、`docs` [`47759502342`](https://github.com/Surtr42u/qimeng-media/actions/runs/47759502342) 2/2、`security` [`47759502298`](https://github.com/Surtr42u/qimeng-media/actions/runs/47759502298) 7/7、`ai-api-pilot` [`47759502312`](https://github.com/Surtr42u/qimeng-media/actions/runs/47759502312) 1/1）/ `master@fe7afaae` ✓（`47763376396`/`47763376509`/`47763376391`） | 已合入 `master@fe7afaae` 并于 2026-12-07 装机 8420 PC/真机（见 §7.1）；未来 NAS 硬件待另行验收 |
| `P5-2` | Phase 5 | 显式出处/角色标注 API（`PUT /assets/{id}/source-characters`）、重扫/改名防覆盖、词表降级为“兜底+别名归一” | `P5-1` | `G5-B` | `DONE` | `master` ([PR #81](https://github.com/Surtr42u/qimeng-media/pull/81)) | `86315865` / `44fbce04` / `dc2dbb1f` / `fe7afaae` | `codegen` `47623851405` ✓ / PR #81 `dc2dbb1f` 17/17 ✓（`47759502314`/`47759502342`/`47759502298`/`47759502312`）/ `master@fe7afaae` ✓（`47763376396`/`47763376509`/`47763376391`） | 已合入 `master@fe7afaae` 并于 2026-12-07 装机（双端消歧胶囊见 `P5-5b-web`/`P5-5b-android`）；未来 NAS 硬件待另行验收 |
| `P5-3a` | Phase 5 | 按 `D-02` 拆除 `maintenance` 外部执行器队列（移除 `server/internal/maintenance/`、HTTP 路由、SQL 与配置）+ `aiauth` 平滑退役旧 scope（`D-01`） | `P5-2` | `G5-C` | `DONE` | `master` ([PR #81](https://github.com/Surtr42u/qimeng-media/pull/81)) | `1404488b` / `dc2dbb1f` / `fe7afaae` | `codegen` `47623851405` ✓ / PR #81 `dc2dbb1f` 17/17 ✓（`47759502314`/`47759502342`/`47759502298`/`47759502312`）/ `master@fe7afaae` ✓（`47763376396`/`47763376509`/`47763376391`） | 已合入 `master@fe7afaae`；`server/` 全阶段净删减 421 行（拆除队列含生成物与测试共删 6,945 行），`0023` 原样保留 |
| `P5-3b` | Phase 5 | `D-18` Go 服务端原语（`allowed_media_types` 魔数拦截与 `suggestedLibraries`、`sequence-gaps`、`batch-organize`、整批 `ingest-local/batch` 一步带初始元数据、收件箱/COS 与作者 `type`/`q`）+ `hashbackfill` 进度 + JSON `gzip` | `P5-3a` | `G5-C` | `DONE` | `master` ([PR #81](https://github.com/Surtr42u/qimeng-media/pull/81)) | `da240c22` / `782c3cf3` / `2c1eefab` / `88053887` / `dc2dbb1f` / `fe7afaae` | `codegen` `47623851405` ✓ / PR #81 `dc2dbb1f` 17/17 ✓（`47759502314`/`47759502342`/`47759502298`/`47759502312`）/ `master@fe7afaae` ✓（`47763376396`/`47763376509`/`47763376391`） | 已合入 `master@fe7afaae`；`p5-fix-r1`（`88053887`）闭环跨库崩溃恢复、`LIBRARY_DISABLED`/跨 `kind` 拦截、TOCTOU、`ingest-local` 校验与 `replace` 白名单 5 项审查缺陷 |
| `P5-3c` | Phase 5 | 作者离线头像缓存写入端点 `PUT /api/v1/authors/{authorId}/profile/avatar`（§21 TUN fake-IP 502 闭环）+ 清理残留 `maintenance.sql.go` 与 `maintenance_test.go` | `P5-3a`, `P5-3b` | `G5-D` | `DONE` | `master` ([PR #81](https://github.com/Surtr42u/qimeng-media/pull/81)) | `dc973e8e` / `f7f8bec8` / `642b11a7` / `dc2dbb1f` / `fe7afaae` | `codegen` `47669692620` ✓ / PR #81 `dc2dbb1f` 17/17 ✓（`47759502314`/`47759502342`/`47759502298`/`47759502312`）/ `master@fe7afaae` ✓（`47763376396`/`47763376509`/`47763376391`） | 已合入 `master@fe7afaae`；魔数 ≤2MiB、`expectedAvatarUrl`/`expectedRevision` 乐观锁、清除残留生成物 934 行 |
| `P5-4a` | Phase 5 | MCP 核心工具面两层漏斗重构（56→19 工具、`tools/list` ~13.6KB / ≤4,500 tokens、一步直执行 + `dryRun` / 3 项高危 `confirm:true`、`env_paths.py` 零硬编码 `QIMENG_*`、`guides.py`、§19/§21 接线） | `P5-3c` | `G5-E` | `DONE` | `master` ([PR #81](https://github.com/Surtr42u/qimeng-media/pull/81)) | `d1691da8` / `dc2dbb1f` / `fe7afaae` | PR #81 `dc2dbb1f` 17/17 ✓（`docs` `47759502342` 484 项纯 Python ✓、`ai-api-pilot` `47759502312` 7 项真实 Go+MCP ✓）/ `master@fe7afaae` ✓ | 已合入 `master@fe7afaae`；版本 `3.0.0`/`4.0.0`/`2026-12-06.1`，去 `unavailable` 噪声，零硬编码 `QIMENG_*` 抽象路径 |
| `P5-4b` | Phase 5 | 11 场景隔离 `guide(scene)` 规则包（`rules.json` 139,965B → 33,965B 缩减 75.7%、11 场景 `sceneGuides` ≤1,221B）+ 原生自包含 `twitter.archive` 引擎（零 ADB）+ `AI_PLATFORM_TASKBOOK.md` §19–§21 脱敏落地 | `P5-4a` | `G5-E` | `DONE` | `master` ([PR #81](https://github.com/Surtr42u/qimeng-media/pull/81)) | `1753edd9` / `dc2dbb1f` / `fe7afaae` | PR #81 `dc2dbb1f` 17/17 ✓（`docs` `47759502342`、`ai-api-pilot` `47759502312`）/ `master@fe7afaae` ✓ | 已合入 `master@fe7afaae`；原生 `twitter.archive` 零 ADB 仅入电脑 COS 库，§20 收敛 `shiguang-bot` 四件套 |
| `P5-4c` | Phase 5 | 19 工具 MCP 测试套件对齐（增 2 / 删 1 / 改 19）、`package.py` 清单更新与 `*.bak-*` 排除、§19–§21 / `twitter.archive` 单测 + 收口修复（`975686be` / `72e95f93`） | `P5-4b` | `G5-E` | `DONE` | `master` ([PR #81](https://github.com/Surtr42u/qimeng-media/pull/81)) | `0676c497` / `975686be` / `72e95f93` / `dc2dbb1f` / `fe7afaae` | PR #81 `dc2dbb1f` 17/17 ✓（`docs` `47759502342` 含 484 项纯 Python ✓、`ai-api-pilot` `47759502312` 含 §19/§21/409 真实 Go 7 项闭环 ✓）/ `master@fe7afaae` ✓ | 已合入 `master@fe7afaae`；`975686be`（4 项联调根因修复 + 链接段 P3 闭环）与 `72e95f93`（非 ASCII `author_id` URL 编码），`p5-verifier` `#45` 复核 `0 P0–P2` |
| `P5-5a` | Phase 5 | Web 6 项体验修复（`D-20` #1–#6：收藏四维筛选胶囊、紧凑复制文件名胶囊、标签/作者纯时间注记去来源词、收藏与历史详情上一件/下一件、图片↔视频统一窗口全屏方案 A） | 无（独立于 `0028`） | `G5-A` | `DONE` | `master` ([PR #81](https://github.com/Surtr42u/qimeng-media/pull/81)) | `e4fd34f0` / `dc2dbb1f` / `fe7afaae` | PR #81 `dc2dbb1f` 17/17 ✓（`ci` `47759502314` `web` ✓、`docs` `47759502342` ✓、`security` `47759502298` ✓）/ `master@fe7afaae` ✓ | 已合入 `master@fe7afaae` 并于 2026-12-07 装机 8420 PC；28 文件、`p5-verifier` `0 P0–P2` |
| `P5-5b-web` | Phase 5 | Web 拆除维护任务中心（删 6 文件 + 剥离挂载）+ 状态页 SHA-256 补算进度 + 详情页无损替换 + 上传 `duplicatePolicy` + 跨出处同名角色消歧胶囊（`D-12`） | `P5-3b`, `P5-5a` | `G5-D` | `DONE` | `master` ([PR #81](https://github.com/Surtr42u/qimeng-media/pull/81)) | `2a62b1be` / `dc2dbb1f` / `fe7afaae` | PR #81 `dc2dbb1f` 17/17 ✓（`ci` `47759502314` `web` ✓、`docs` `47759502342` ✓、`security` `47759502298` ✓）/ `master@fe7afaae` ✓ | 已合入 `master@fe7afaae` 并于 2026-12-07 装机 8420 PC；35 文件、`p5-verifier` `0 P0–P2` |
| `P5-5b-android` | Phase 5 | Android 跨出处同名角色消歧胶囊（`D-12`）+ Phase 5 Kotlin SDK 签名兼容核查 | `P5-2`, `P5-6` | `G5-D` | `DONE` | `master` ([PR #81](https://github.com/Surtr42u/qimeng-media/pull/81)) | `5dff40d2` / `dc2dbb1f` / `fe7afaae` | PR #81 `dc2dbb1f` 17/17 ✓（`ci` `47759502314` `android` ✓、`docs` `47759502342` ✓、`security` `47759502298` ✓）/ `master@fe7afaae` ✓ | 已合入 `master@fe7afaae` 并于 2026-12-07 装机真机（`0.2.3/code38`，见 §7.1）；14 文件、`p5-verifier` `0 P0–P2` |
| `P5-6` | Phase 5 | Android 原图秒开、双池扩展缓存与内网传输优化（`D-20` #8：双池 LRU、OkHttp 并发与预取让路、Wi-Fi 2 路预载、耗时日志） | Phase 4 `DONE` | `G5-C` | `DONE` | `master` ([PR #81](https://github.com/Surtr42u/qimeng-media/pull/81)) | `daab4454` / `88053887` / `dc2dbb1f` / `fe7afaae` | PR #81 `dc2dbb1f` 17/17 ✓（`ci` `47759502314` `android` ✓、`docs` `47759502342` ✓、`security` `47759502298` ✓）/ `master@fe7afaae` ✓ | 已合入并装机真机（§7.1）；2026-12-11 双频实测证实双池隔离有效但暴露 12 条深层瓶颈（§7.7），调度与渲染管线将由 `P6.5-4`（`D-23`）全面升级 |

---

## 2. Phase 1–5 已结项架构裁决（归档）

> 跨阶段持续生效的 `D-11`（重复合并红线）、`D-13`–`D-15`、`D-19`（导出备份与外挂字幕同级目录拓扑）与 Phase 6.5 `D-21`–`D-23` 保留在现行 [`REFACTOR_RUNBOOK.md`](REFACTOR-RUNBOOK-ARCHIVE-20261221.md) §3。

| 编号 | 生效阶段 | 裁决主题 | 具体执行口径与源码依据 |
|---|---|---|---|
| `D-01` | Phase 1 | **`device.apply` 存量凭据防 fail-closed 炸弹** | [`aiauth/scope.go`](../../server/internal/aiauth/scope.go) 对未知 scope 采取 fail-closed（直接拒绝整条凭据），而生产库可能已有含 `"device.apply"` 的 `ai_clients` 记录。移除 `deviceapply` 时，**严禁仅删除 `knownScopes` 常量了事**——必须在加载/解析旧凭据时对已退役 scope 列表做显式忽略（打 Warn、不授予对应权限、不阻断该客户端其余有效 scope 鉴权），或提供幂等清理路径。 |
| `D-02` | Phase 1 / Phase 5 | **`maintenance` 包去留裁决（Phase 1 冻结、Phase 5 正式拆除）** | Phase 1 按原策略冻结 `server/internal/maintenance`（已于 `P5-3a` 正式拆除）避免联动爆炸；**用户已拍板**：日常维护以对话 AI 调 MCP 为主力，**Phase 5（`P5-3` / `P5-4`）正式拆除重型 `maintenance` 外部执行器队列**——移除 `server/internal/maintenance/`、对应 HTTP 路由/Web 任务中心入口及 7 个 `maintenance.*` MCP 工具与冗余队列测试；历史迁移 `0023` 按 ADR-0011 保持原样不改不删。 |
| `D-03` | Phase 1 | **退役 `portablebackup` 前先立本地恢复闭环与热备原子转正** | 既然 Phase 1 退役 `qimeng-backup`，必须同批补齐唯一恢复闭环：① 在 `qimeng-server` 新增子命令 `restore-snapshot --snapshot <db> --data-dir <dir> [--remap-root <old>=<new> ...] [--dry-run]`，支持 `.sha256` + `PRAGMA integrity_check` 校验、保护性备份旧库、清理 `-wal/-shm`、替换并批量重映射 `libraries.root_path`（直接打通 PC → 未来 NAS 迁移）；② 升级 [`store/vacuum.go`](../../server/internal/store/vacuum.go) 与 [`backup/manager.go`](../../server/internal/backup/manager.go)：从现有直接写最终名 + `quick_check` 升级为「写 `.tmp` → `PRAGMA integrity_check` → 写 `.sha256` → 原子 `Rename` 转正」，且轮转/删除联动清理 `.sha256`。 |
| `D-04` | Phase 1 | **Android 缓存池收口保存量** | 移除 Android 内嵌后端时，同步清理 [`SplitDiskCache.kt`](../../android/core/data/src/main/java/media/qimeng/app/core/data/coil/SplitDiskCache.kt) 的 `LOCAL` 池路由与 `MaintenanceLayoutMigration` 手机端备份迁移；**保留 `image_cache_nas` 物理目录作为唯一磁盘缓存目录**（避免升级后用户存量缓存全部失效），安全清理废弃的 `image_cache_local`。 |
| `D-05` | Phase 2 | **缩略图单档 `1024px` 两步协议收口与流量/并发防线** | ① **两步收口**：Phase 2a 服务端将 `sm/md/lg` 全部映射到唯一 `1024px` 缓存，且响应中下发**完全相同**的 `thumbUrl` 与 `thumbUrlMd`——现有 Android [`VideoStage.kt`](../../android/feature/detail/src/main/java/media/qimeng/app/feature/detail/VideoStage.kt) 已按 `thumbUrl != thumbUrlMd` 控制二次切换，老包无需改动即可零闪烁兼容；双端稳定后再在 Phase 2b 正式移除 `size`/`thumbUrlMd`。② **体积与内存防线**：策略升 `v5`，对比验证 `webpQuality` 85 vs 90 实测体积与观感；核实 Android Coil 网格按视图格子像素下采样解码并复核磁盘缓存上限；将后台预热并发从 [`thumbnail/pool.go`](../../server/internal/thumbnail/pool.go) 默认 `runtime.NumCPU()` 解耦为机械盘友好的低并发默认值（如 1–2）。 |
| `D-06` | Phase 3 | **搜索 `天使15` 分词精确边界** | 改动严格收敛在 [`searchtoken.go`](../../server/internal/store/searchtoken/searchtoken.go) 的 `Match(text, token)` 纯函数（保证列表、总数与 6 路 facets 天然一致）。主支先跑原词 `strings.Contains(hay, hayToken)`（`2B`/`MP4`/`H264` 零回归）；原词未命中且 token 为 `prefix + trailingDigits`（`prefix` 不以开括号结尾）时，仅当满足：① `prefix` 含至少 1 个非 ASCII 字符（CJK/假名等，覆盖 `天使15`/`凛15`）；或 ② `prefix` 为纯 ASCII 且长度 `>= 2`、至少含 1 个字母且不在常见技术词黑名单（如 `mp4`/`h264`/`h265`/`x264`/`x265`/`av1`/`vp9`/`m4a`/`utf8`）时，走 `Match(text, prefix) && matchBareNumber(hay, trailingDigits)`。 |
| `D-07` | Phase 3 | **LAN ↔ Tailscale 自动切换防凭据窃取红线** | ① 自动切换**严格限定在用户显式配置并保存的主/备地址之间**；[`landiscovery`](../../server/internal/landiscovery/discovery.go) UDP 广播永远只填登录页候选地址，**绝不参与已登录会话自动切换**。② 移动蜂窝网络下直接跳过私网主地址，直连 Tailscale 备用地址。③ 切向另一已保存地址前，先发无 Token 的 `GET /api/v1/instance` 核对持久化 `instanceId`（存 `kv_settings`）与当前会话 `boundInstanceId` 严格一致，再复用 Bearer Token 探活 `/api/v1/auth/me`。 |
| `D-08` | Phase 4 | **后台 I/O 三级让路调度器（防机械盘打满）** | 新增轻量进程内协调器（如 `internal/bgbudget`）：HTTP 媒体流/懒缩略图/查询无锁刷新 `lastForegroundAt`。三级优先级：`P0` 前台请求零阻塞；`P1` 缩略图预热在前台 5s 活跃窗内降为并发 1 + 步进退避；`P2` 存量 SHA-256 补算**严格单并发 + 流式读限速（默认 40–60 MB/s，可配 `QIMENG_HASH_BACKFILL_MBPS`）**，检测到扫描进行中、缩略图队列非空或前台 10s 内活跃即暂停让路。 |
| `D-09` | Phase 4 | **`ingest-local` 同盘快路径按 `size_bytes` 预检防重** | [`ingest_local.go`](../../server/internal/mediawrite/ingest_local.go) 同盘移动核心价值是毫秒级零拷贝 `rename`。为避免 3 GB 视频阻塞 HTTP 数十秒：同盘移动前先按 `size_bytes` 查询库内是否存在同大小资产——**无撞大小直接毫秒级 `rename` 入库，SHA-256 交后台 Worker 补算**；仅存在同大小资产时同步计算源 SHA-256 做精确防重拦截。 |
| `D-10` | Phase 4 | **文件意图、上传回执与回收站三者零双状态源** | `file_intents` 只记录**进行中（in-flight）**的物理文件操作（`upload_publish`/`move`/`replace`/`ingest_local`），成功提交时**同事务 `DELETE`**（常态为空表，仅崩溃启动时恢复）；[`upload_receipts`](../../server/internal/mediawrite/upload_receipts.go) 继续只做**已完成态**的 7 天重试回执；回收站恢复沿用现有 [`TrashMeta.RestorePath`](../../server/internal/filing/restore_intent.go)。跨根操作（读根→库根、库根→回收站）使用双 `os.Root` 句柄；Windows 仅大小写改名走同卷可恢复两步改名。 |
| `D-11` | Phase 4 / 持续生效 | **重复文件合并红线（仍属跨阶段现行红线）** | 本裁决在 Phase 6 相似图审阅与日常合并中持续生效，完整条款保留于现行总控书 [`docs/REFACTOR_RUNBOOK.md`](REFACTOR-RUNBOOK-ARCHIVE-20261221.md) §3（并见 [ADR-0059](../adr/0059-同指纹重复合并与浏览事件归并例外.md)）。 |
| `D-12` | Phase 5 | **出处/角色真相化 Schema 与消歧展示** | `assets` 增 `source_origin TEXT NOT NULL DEFAULT 'inferred'`（`explicit` 免疫扫描/改名覆盖）；在事务迁移中将 `asset_characters` 演进为携带非空 `source_name TEXT NOT NULL DEFAULT ''`（存量回填 `COALESCE(assets.source, '')`，**禁 `NULL`**），主键 `(asset_id, source_name, character_name)`，同步重建 FTS 触发器并补复合覆盖索引 `(source_name, character_name, asset_id)` 与 `(character_name, source_name, asset_id)`（附 EXPLAIN 计划断言）。前端胶囊**仅当同一角色名在当前结果中跨 ≥2 个出处时显示 `角色 (出处)` 消歧**。 |
| `D-16` | Phase 1 / Phase 5 | **MCP 与 AI API 专项优化路线** | 分两步推进：① **Phase 1 (`P1-4`) 先止血做减法**：砍除已退役的跨端/ADB/内嵌设备工具与分支，显著压低工具数与误调用面；② **Phase 5 (`P5-3` + `P5-4`) 全面按 `D-18` 协同规范落地**：Go 服务端按 `D-02` 拆除 `maintenance` 重型队列，补齐库媒体类型魔数硬拦截、`sequence-gaps`、`batch-organize`、整批 `ingest-local` 一步带初始元数据、手机收件箱过滤与显式出处/角色标注；MCP 侧压至 ~18 个高内聚工具（`tools/list` ≤4–4.5k tokens）、合并为唯一按需导游 `guide(scene)` + `read_ref` 与 `research.work` + `research.tool`、普通写改为一步直执行 + 可选 `dryRun: true`、清理 `unavailable` 噪声与冗余 `rules.json` 膨胀、吸纳主工作区本地改动、原生内建 `twitter.archive` 彻底告别外部 Skill 并松耦合对接外部 TG 机器人待整理区（两处口径 100% 一致）。 |
| `D-17` | Phase 1 | **研究 provider 网关显式代理出口（FlClash TUN fake-IP 兼容 + fail-closed）** | 针对 [`server/internal/research/client.go`](../../server/internal/research/client.go) 在 FlClash TUN（`198.18.0.0/15` fake-IP）下被公网 IP 校验阻断（`ADDRESS_BLOCKED`）的问题：① 在 `research` 配置新增显式代理地址（如 `QIMENG_RESEARCH_PROVIDER_PROXY` / `research.provider_proxy`，默认空）；② **不配置时 100% 保持现状**（禁用环境代理 + 公网 IP 拨号前校验），不改 Clash/DNS/hosts/系统代理环境变量，**绝对不动 `sidecar.go`（Lens sidecar 链路）**；③ 配置显式代理后（支持 `http`/`https` CONNECT，按 `go.mod` 依赖条件评估兼容 `socks5`/`socks5h`），请求经代理远端解析目标域名，**严禁放松 HTTPS-only、域名白名单、禁重定向、超时与响应体大小上限，不改现有 API 响应结构**；④ **代理 fail-closed**：构造期强校验代理 URL 合法性（禁止空 host/非法 scheme/path/query/fragment），运行期代理拨号器仅允许连接配置的代理地址，代理不可用/握手失败/超时必须返回失败错误，**绝不静默降级直连**；⑤ 拓展优化：日志与错误对代理 URL 中潜在 `userinfo` 凭据强制脱敏、启动日志明确出口模式与脱敏代理地址，并在 [`ADR-0053`](../adr/0053-研究流水线API集成.md)、`docs/SECURITY.md`、`docs/api/research.md`、`server/README.md` 同步记录决策与边界。 |
| `D-18` | Phase 5 | **MCP「轻导游 + 一步直通」与 Go「硬兜底 + 批量/缺号原语」协同规范** | **1. 定位与瘦身目标**：日常整理以 MCP 为主力、手机主要用于浏览与偶尔随手上传。MCP 暴露工具从 56 个（~17.4k tokens）压至 **~18 个高内聚工具（`tools/list` ≤4–4.5k tokens，省 75%+）**；9 个重叠元发现工具合并为 **2 个**：唯一按需工作流导游 `guide(scene)`（支持 `overview`/`ingest`/`author`/`organize`/`subtitles`/`duplicates`/`phone_inbox`/`batch_intake`/`external_inbox`/`twitter_archive` 场景，每次只返 ≤1–2 KB 中文精简作战清单）与 `read_ref(ref, offset, limit)`；9 个重叠研究工具合并为 `research.work` + `research.tool`；清理 `tools/list` 描述尾部的 `（当前状态：unavailable）` 噪声与冗余 120 KB `rules.json` 膨胀。<br>**2. 去除多余 AI 约束**：取消普通写操作（入库、改名/移动、改标签、补作者档案与关联、显式标注出处/角色）的强制 `prepare → planFingerprint → apply` 两段式审批，改为**单工具一步直执行 + 可选 `dryRun: true`**；仅高危删除/合并（移入回收站、合并作者、合并重复资产）保留 `confirm: true`。<br>**3. Go 后端硬兜底与会指路的报错**：① Migration `0028` 同批为 `libraries` 增可选列 `allowed_media_types`（JSON 数组或逗号白名单，空=不限制），全端生效（MCP / Web / 手机上传）；嗅探真实文件头越界时硬拒绝返回 `LIBRARY_MEDIA_TYPE_DISALLOWED`，附 `detectedMediaType`、`allowedMediaTypes` 与 **`suggestedLibraries`**（自动推荐可收该类型的库）让 AI 秒切正确库；② 新增服务端权威命名与缺号自省端点 **`GET /api/v1/assets/sequence-gaps`**（按库 + `{出处}` / `{角色}` 或目录返回 `existing`、`gaps`、`next` 与条目/字幕摘要，专治如 `1,2,4,5` 缺 `3` 的排查与补位）；③ 新增一步到位批量整理原语 **`POST /api/v1/assets/batch-organize`**（单次批量改名/移动/结构化按缺口顺延命名，几十毫秒内经 `os.Root` + Windows 大小写保护原子完成，同批同步 DB、作者 TXT 作品行与外挂字幕，失败回滚），兼顾“像直接改文件夹一样快”与 100% 规范；同时保留“特殊场景硬盘直改后 `library.scan` 走 Phase 4 SHA-256 保身份”兼容兜底；④ 增强 `ingest-local` 与上传端点支持**整批高吞吐入库（单批 50–100 项）** + **一步携带初始元数据（`authors`/`tags`/`source`/`characters`/`duplicatePolicy`）**，将 6 轮往返压为 1 轮，大批量同盘移动走 Phase 4 `D-09` 毫秒级 `rename` + 无撞大小零读盘快路径，单批返回逐项结构化汇总（成功/跳过重复/错库建议/冲突），不因单条错库炸整批。<br>**4. 手机上传收件箱闭环**：为 `GET /api/v1/assets` 补轻量筛选参数（如 `missingAuthor=true`、`sourceOrigin=inferred`、`recentDays`），配合 `guide("phone_inbox")` 让用户回电脑后一句话把近期手机随手传的资产一键识图→查缺号→规范命名与归档。<br>**5. 原生内建推特全量抓取 & 松耦合外部 TG 机器人待整理区**：① **安全隔离红线**：严禁把外部机器人源码/Token、Cookie、私人历史脚本或本机绝对路径写入本仓；Cookie（如 `QIMENG_TWITTER_COOKIES_FILE`）与外部机器人可选路径仅通过本机环境变量或忽略的 `*.local` 读取，严禁入库、打印或写日志，未配置时优雅提示不报错；② **推特全量抓取原生内建进本仓 MCP（彻底告别外部 Skill 目录）**：将通用抓取引擎能力（时间轴全量/增量抓取、推文 ID+图序账本、置顶乱序断点、待审暂存过目、拒收记录防复活、`[撤回珍藏]` 保护、SHA-256 复用，固定仅入电脑库不再跑老式 ADB 同步手机）原生整合进 `tools/ai_maintenance/`（MCP 原生工具 **`twitter.archive`** + **`guide("twitter_archive")`**）；Cookie 仅从本机环境变量读取，博主档案与库路径直接复用 Go 服务端，不再维护独立的私人路径注册表，实施时仅迁移通用抓取与账本逻辑（严禁带入外部私人 Cookie、历史一次性脚本或私人配置）；配置后用户只需对接入 MCP 的 AI 直接发 X/Twitter 账号 ID 或链接（彻底无需再附带外部 Skill 文件夹），AI 自动暂存抓取 → 用户过目后自动 `author.upsert` 建档 + Go 整批 `ingest-local` 高速入库；③ **外部 TG 机器人待整理区（保持独立长驻进程松耦合对接）**：外部 TG 机器人因属独立长驻 Bot 进程与独立 Token，仍保持独立进程松耦合对接（环境变量挂接待整理区与手动中转目录）；同时支持机器人直接下载完整作品组（媒体+字幕+原文/标签/明示作者角色/来源/备注）与**混合流**（机器人受下载大小限制仅存作品组元数据卡片，用户通过手机/电脑 TG 下载大文件放入本地中转文件夹，AI 结合中转文件与元数据关联写入，未来解除下载限制后无缝切回全自动）；**防重复硬要求**：必须等 Go 服务端实际入库成功并返回真实 `assetId` 后，才清理/删除外部机器人中已消费的对应待整理记录（严禁入库前预删；实施前须先核对外部机器人数据锁/安全清理方式，绝不破坏其运行态账本，并叠加 Phase 4 SHA-256 防重双保险）。<br>**6. 两层漏斗隔离、抽象路径零硬编码与正式吸纳本地全部改动（2026-12-06 用户确认）**：采用「**上层任务族严格隔离、底层 Go 权威原语统一**」设计——做某一类任务时 `guide(scene)` 只加载该任务族独立规则包，避免上下文污染（`regular_ingest` / `cos_pack_ingest` / `x_cos_archive` / `av_library` / `external_tg_inbox` / `phone_inbox` / `subtitles` / `organize` / `duplicates` / `author`），终点全部收敛到共享 Go 命名/缺号/防重/库类型硬拦截/字幕拓扑底座。**抽象指引（零硬编码绝对路径/UUID）**：① 已入库媒体库与作者运行时直接向 Go 服务端动态查询（清理旧 `rules.json` 中硬写的真实库 UUID）；② 字幕/作者总表/备份按 `D-19` 相对 `<库根父目录>` 拓扑推导；③ 仓外路径、Cookie、私人注册表、外部机器人与未建库目录（如 AV）一律通过 `QIMENG_*` 环境变量或逻辑 `storageId` 别名解析（如 `QIMENG_TWITTER_COOKIES_FILE`、`QIMENG_TWITTER_REGISTRY_FILE`、`QIMENG_TWITTER_STAGE_DIR`、`QIMENG_TG_INBOX_DIR`、`QIMENG_TG_STAGING_DIR`），缺配或路径不存在时返回清晰中文提示且绝不回显敏感原文。补齐 `docs/AI_PLATFORM_TASKBOOK.md` §19 暴露的 4 项工具层分叉缺口：① `asset.query` 透传 `cosOnly`/`includeCos`；② `author.query` 支持 `type` 与 X handle 检索、COS 读取 `profile.xProfile`（不再误调 400 的 `author.sources.read`）；③ `ingest-local` 支持直接传入文件夹展开 `folder→paths`（`cos_pack_ingest` 快路径），COS 库 `authorAttach=false` 拒绝误走 `media.ingest` 上传+绑作者；④ 自然语言场景别名路由。全面吸纳主工作区本地改动：`library.audit`、`asset.subtitles.query`、`libraryPolicies`、`subtitles`、**`avLibrary`（未建库独立番号命名/刮削/字幕规范，建库前不触碰 `library.scan`）**、`x.cos.archive`、`recipes/pack.ingest.json` 及 `tools/twitter_skill/` 近期脚本修复；私人目标账号清单、具体 handle 与 Cookie 一律脱敏外置，严禁入库。 |
| `D-20` | Phase 5 | **Web 体验统一、溯源简化与 Android 原图性能/缓存优化（2026-12-06 用户拍板）** | **1. Web 收藏与历史（#1/#4）**：Web「我的 → 收藏作品」复用相册四维筛选胶囊（分区/作者/角色/类型，参数写 URL query，服务端 `facets.sql` 已支持 `favorite_subset`）；收藏与浏览历史进详情均注入 `{ ids, index, backdrop }` 批次快照，支持「上一件 / 下一件」与返回原 tab/筛选。<br>**2. Web 复制文件名胶囊（#2）**：`AssetFileName` 改为单行 `inline-flex` 紧凑胶囊（图标与文字不换行，收紧 padding/字号）。<br>**3. 详情溯源展示（#3/#6）**：保留后端 DB/API `origin` 审计字段不动；Web 标签与作者下方**均去掉来源词**（`备份导入`/`客户端`/`TXT 导入`/`本机同步`/`扫描器`），**仅保留有效时间**（无有效时间则不渲染）。<br>**4. Web/桌面端统一窗口全屏（#5 方案 A）**：`AssetDetailPage` 的 `viewerOpen` 升级为图/视频统一的窗口内全屏浏览态——图片走 `ImageViewer`，切到视频自动同步进入网页全屏，提供一致的左右换件（按钮 + 键盘 `←/→`）与 `Esc`/`×` 一次退出回到默认尺寸，不再来回跳回默认尺寸。<br>**5. Android 双池磁盘缓存与内网传输初版（#8，已于 `P5-6` 落地）**：双池物理隔离 `image_cache_nas`（≤10 GB）+ `image_cache_original_nas`（OFF/512 MB–4 GB）与 OkHttp 并发/耗时日志均已保留；**演进说明**：本条中「Android 详情 `1024px` 缩略图垫底」「原图一律 `allowHardware(false)`」「二值 Wi-Fi 预载并发」及「无字节上限 50s 视频缓冲」已由 2026-12-11 双频实测证实存在缺陷，自 Phase 6.5 起由 **`D-23`** 正式升级替代。 |

---

## 3. Phase 1–5 模块化任务卡与交付记录（归档）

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
- **改动范围**：`api/openapi.yaml`、`docs/adr/0059-同指纹重复合并与浏览事件归并例外.md`（及 `docs/adr/INDEX.md`，按 `D-11` 记录 `view_events` 受控归并例外）、`server/internal/mediawrite/`（或独立 `dedup` 编排包）、`server/internal/httpapi/`、`web/src/`（新增「重复文件体检页」）、`docs/api/files.md`、`docs/GUIDE_UI.md`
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
