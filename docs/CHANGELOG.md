## refactor(all): Phase 5 出处角色真相化、MCP 两层漏斗重构、原生推特归档与双端体验性能收口（2026-12-07 第七百四十九笔）

执行 AI：Gemini 4 Neon（超高思考强度，协调与小修）+ Gemini 4 Neon（高思考强度，服务端核心/头像/MCP 重构与独立审查）+ Gemini 4 Hydrogen（极高思考强度，Web/Android 体验与性能及文档台账）

- 交付范围（[PR #81](https://github.com/Surtr42u/qimeng-media/pull/81)，分支 `refactor/phase-5-metadata-ai` 已合入 `master@fe7afaae`，基于 `master@ed2c970a` 到最终验证 SHA `dc2dbb1f`，含蓝图定稿 `b893cf6e`；历史迁移 `0001`–`0027` 零改动）：
  - `P5-1`（`c11c61fb` / `642b11a7` / `44fbce04`，`D-12`/`D-18`）：新增 Migration `0028_source_character_truth`（`assets.source_origin`、`asset_characters` 改用暂存表无 `RENAME` 重建并携带非空 `source_name` 与复合主键/FTS 触发器/重立 `VIEW asset_search_text`/双复合覆盖索引 EXPLAIN 断言、`libraries.allowed_media_types`）。
  - `P5-2`（`86315865` / `44fbce04`，`D-12`）：新增 `PUT /api/v1/assets/{assetId}/source-characters` 显式标注与 `resetToInferred`；`explicit` 出处/角色在重扫、改名与自愈中永不被覆盖；词表降级为“兜底 + 别名自动归一”（`NormalizeSource`/`NormalizeCharacter`/`MatchAllEntries`）。
  - `P5-3a` / `P5-3b` / `P5-3c`（`1404488b` / `da240c22` / `782c3cf3` / `2c1eefab` / `dc973e8e` / `f7f8bec8` / `88053887`，`D-01`/`D-02`/`D-18`/`D-19`/`D-20` #8）：
    - **破坏性/退役**：按 `D-02` 整件拆除 `server/internal/maintenance/`、移除全部 `/api/v1/maintenance/*` HTTP 端点、SQL 查询与配置，并清理残留 `maintenance.sql.go` 与 `maintenance_test.go`（`server/` 整阶段净删减 421 行，拆除队列含测试与生成物共删 6,945 行）；历史迁移 `0023` 原样保留，存量 `maintenance.*` AI scope 按 `D-01` 移入 `retiredScopes` 平滑剥离并记 Warn 不阻断；
    - 落地库级 `allowed_media_types` 魔数拦截与 `suggestedLibraries`（含无损替换端）、`GET /api/v1/assets/sequence-gaps`、`POST /api/v1/assets/batch-organize`（≤100 项、`dryRun`、双 `os.Root`/跨库恢复/`LIBRARY_DISABLED`/跨 `kind` 拦截/TOCTOU/`5  字幕` 随迁与回滚）、整批 `ingest-local/batch` 一步带初始元数据与 COS `authorAttach=false` 门禁、`GET /api/v1/assets` 手机收件箱（`missingAuthor`/`sourceOrigin`/`recentDays`）与 `cosOnly`/`includeCos`、`GET /api/v1/authors` `type`/`q` 检索、`GET /api/v1/system/hash-backfill` 进度、按需 JSON `gzip` 与 `bgbudget` 心跳，以及 `PUT /api/v1/authors/{authorId}/profile/avatar` 离线头像缓存写入（魔数 ≤2MiB，解决 TUN fake-IP 502 缺口）；两批云端 `codegen`（`47623851405` / `47669692620`）回收 `api/sdk.lock` 与 `store/db/`。
  - `P5-4a` / `P5-4b` / `P5-4c`（`d1691da8` / `1753edd9` / `0676c497`，`D-16`/`D-18`）：
    - **破坏性/升级**：MCP 工具平台升级 **`3.0.0` / 契约 `4.0.0` / 规则 `2026-12-06.1`**，移除 7 个已退役 `maintenance.*` 工具与旧强制两阶段壳，56→**19** 个高内聚工具（`tools/list` ~13.6KB / `13,600 B`，`P5-4c` 补全 Schema 后 `14,029 B`、≤4,500 tokens，清除 `unavailable` 噪声）；
    - `rules.json` 由 `139,965 B`（本地备份）/ `115,422 B`（基线）缩减至 **`33,965 B`**（缩减 **75.7%**，`P5-4c` 补注后 `34,024 B`）；注入 **11 场景隔离 `guide(scene)`**（`sceneGuides` 均 ≤**1,221 B**，0 截断）；`env_paths.py` 7 个 `QIMENG_*`/`SHIGUANG_BOT_ROOT` 抽象路径零硬编码与全脱敏；普通写一步直执行 + `dryRun`（3 项高危保留 `confirm:true`，未确认预览免写锁预算）；原生自包含 `twitter.archive` 引擎（5 动作、置顶乱序防断、SHA-256、12-03 别名、`[撤回珍藏]`、`rejected_hashes`，固定经 Go `ingest-local/batch` 仅入电脑 COS 库，零 ADB）；`author.avatar.update` 离线写入与回读；
    - 脱敏落地 `AI_PLATFORM_TASKBOOK.md` §19（任务族分层）、§20（收敛外部 `shiguang-bot` `bot_archive_group`/`bot_purge_groups` 先入库再清理四件套）与 §21（离线头像缓存写入）；同步 `INSTALL_TEMPLATE.md`、`package.py` 与 `tools/test_*.py`（增 `test_ai_mcp_v4_contract.py` 含 `PilotRegressionTests`、`test_ai_twitter_archive.py` 9 项，删退役 `test_ai_platform_20261128.py`，对齐 19 份测试）；收口合入 `975686be`（`ai-api-pilot` 4 项真实联调根因修复：`recipes.py` 可选 `None` 引用、`tools_organize.py` `../` 本地拦截、`tools_author._merge_profile` 透传 `revision`、`execution.py` 4xx 不误锁 `pendingWrites`、`_load_avatar_bytes` 链接段校验关闭 P3）与 `72e95f93`（`test_ai_go_mcp_integration.py` 非 ASCII `author_id` URL 编码）。
  - `P5-5a` / `P5-5b-web`（`e4fd34f0` / `2a62b1be`，`D-20` #1–#6、`D-12`、`D-02`）：落地用户 UX `#1–#6`（收藏四维筛选胶囊与 URL query 持久化、紧凑复制文件名胶囊、标签/作者纯时间注记去来源词、收藏/历史详情上一件下一件批次导航与 `MINE_PATH` 底衬保态、图片↔视频统一窗口全屏方案 A），拆除 Web 维护任务中心（删 6 文件 + 剥离挂载），补齐状态页 SHA-256 进度、详情页无损替换（409 乐观锁）、上传 `duplicatePolicy` 与跨出处同名角色消歧胶囊（`角色 (出处)`）。
  - `P5-6` / `P5-5b-android`（`daab4454` / `88053887` / `5dff40d2`，`D-20` #8、`D-04`/`D-12`）：落地用户需求 `#8`（详情原图到达前 `1024px` 本地缓存缩略图瞬时垫底、静态图 `allowHardware(true)` 并隔离 `ZoomImageView`/`getPixel`/动图、双池盘缓存 `image_cache_nas` 扩至 10GB + 隔离原图池 `image_cache_original_nas` OFF/512MB–4GB、OkHttp `maxRequestsPerHost=16`/`ConnectionPool(16, 5m)`、详情页让路 `ThumbnailPrefetchThrottle`、Wi-Fi 2 路预载与并发 `origUrl` 预取、Media3 `DefaultLoadControl` 与脱敏耗时日志），并落地跨出处同名角色消歧胶囊与 Kotlin SDK 签名兼容核查。
- 审查、云端验证与合入实证：
  - `p5-verifier` 三轮独立只读审查全部闭环：Round 1（`#23`）5 项服务端缺陷经 `p5-fix-r1`（`88053887`）闭环，Round 2a/2b-1（`#29`/`#31`）6 项 MCP 小修经 `P5-4c`（`0676c497`）闭环，Round 2b-2（`#37`）与增量复核（`#45`）均确认 **`0 P0–P2`**；
  - PR #81 最终验证 SHA **`dc2dbb1f`**（`dc2dbb1f1cf956fb13f491f0c398b60c62ddb814`）取得 **17/17 全绿**：`ci.yml`（7/7 ✓）[`47759502314`](https://github.com/Surtr42u/qimeng-media/actions/runs/47759502314)、`docs.yml`（2/2 ✓，含 484 项纯 Python 单测）[`47759502342`](https://github.com/Surtr42u/qimeng-media/actions/runs/47759502342)、`security.yml`（7/7 ✓）[`47759502298`](https://github.com/Surtr42u/qimeng-media/actions/runs/47759502298)、`ai-api-pilot.yml`（1/1 ✓，真实 Go 7 项 MCP 闭环联调含 §19 COS 与 §21 离线头像往返 + 409 乐观锁）[`47759502312`](https://github.com/Surtr42u/qimeng-media/actions/runs/47759502312)；`codegen.yml` `47623851405` / `47669692620` 已回收；
  - 已正式合并至 `master` Merge Commit **`fe7afaae`**（`fe7afaae7209426c9ec443654486de1f83f493c5`），合并后 `master` CI 全绿：`ci.yml` [`47763376396`](https://github.com/Surtr42u/qimeng-media/actions/runs/47763376396)、`docs.yml` [`47763376509`](https://github.com/Surtr42u/qimeng-media/actions/runs/47763376509)、`security.yml` [`47763376391`](https://github.com/Surtr42u/qimeng-media/actions/runs/47763376391)；
  - **未装机边界**：Phase 5 尚未装机 8420 PC / Android 真机 / Windows 桌面壳 / 未来 NAS、未向 8420 写测试数据、未触碰雷电模拟器 `emulator-5554`。
- 同步文档与归档：前序提交已同步 `api/openapi.yaml`、`docs/ARCHITECTURE.md`、`docs/SECURITY.md`、`docs/OBSERVABILITY.md`、`docs/GUIDE_UI.md`、`docs/CAPABILITY_MAP.md`、`docs/AI_PLATFORM_TASKBOOK.md`、`docs/domain/matching.md`、`docs/api/{authors,browse,files,maintenance}.md`、`web/README.md`、`android/README.md`、`tools/README.md`、`tools/ai_maintenance/{README,INSTALL_TEMPLATE}.md`、`docs/REFACTOR_RUNBOOK.md`、`docs/HANDOVER.md`；`14eb5769` 已将第七百一十九笔（2026-11-08）原样归档至 `docs/history/CHANGELOG-20261108.md`（维持最近 30 笔），后续在 `p6/docs-align` 补齐合入 `master@fe7afaae` 与 `17/17` 实证回填（不新增第 31 笔）。

## refactor(all): Phase 4 内容 SHA-256 指纹、文件安全机制、原件无损替换与同指纹重复体检合并（2026-12-02 第七百四十八笔）

执行 AI：Gemini 4 Neon（超高思考强度主控）+ Gemini 4 Neon (High) / Gemini 4 Hydrogen (High)

- 交付范围（PR #77，分支 `refactor/phase-4-hash-safety`，基于 `master@0a6e0e9c` 到代码 HEAD `8758299c`，共 112 files changed, +12301 / -427；历史迁移 `0001`–`0026` 零改动）：
  - `P4-1`（`6f8ab17d` / `bd2475d4`，`D-08`/`D-09`）：新增 Migration `0027_asset_content_hash`（`content_sha256`、`content_version`、`file_intents`、`asset_merges`）；实现 `internal/bgbudget` 后台 I/O 三级让路调度器（P0 前台请求零阻塞、P1 缩略图预热退让、P2 存量 SHA-256 严格单并发 + 流式读限速 `QIMENG_HASH_BACKFILL_MBPS`）；打通直传/分片/扫描与 `ingest-local` 按 `size_bytes` 预检快路径（无撞大小毫秒级 rename、撞大小同步计算 SHA-256）。
  - `P4-2`（`cdab4992` / `843e19d4`，`D-10`）：实现 `file_intents` 进行中物理操作崩溃恢复与同事务清理（零双状态源），补齐跨根双 `os.Root` 句柄与 `fsync`、移动死锁修复与暂存清理，以及 Windows 仅大小写改名可恢复两步改名保护。
  - `P4-3`（`c8d6660b` / `8f9c72f7`）：升级扫描 `reconcile` 按内容 SHA-256 跨目录搬家/改名/mtime 变化保身份；直传/分片/ingest-local 三通道补齐 `duplicatePolicy`（`allow`/`skip`/`reject`，返 `duplicateMatches` / `409 DUPLICATE_ASSET`）；新增乐观锁 `content_version` 无损替换端点 `POST /api/v1/assets/{assetId}/replace`（旧原件安全移入回收站，核对字幕与作者 TXT）。
  - `P4-4`（`a19ec74f` / `60d544f7` / `ccaafe1d` / `8f9c72f7` / `8758299c`，`D-11`）：新增 `GET /api/v1/duplicates` 与 `POST /api/v1/duplicates/merge`（强制同 `library.kind` 隔离、幂等键防重放冲突、按 ADR-0059 例外归并 `view_events` 并重算 `asset_daily_stats`、同步作者 TXT、不冲突外挂字幕随动迁移、副本入回收站），新增 [ADR-0059](adr/0059-同指纹重复合并与浏览事件归并例外.md)；Web 新增 `/app/maintenance/duplicates`「重复文件体检页」（常规/COS 严格隔离、混合组仅允许同类型子集、二次确认告知回收站边界与结构化回执/warnings 展示）；移除 `DuplicatePolicy` schema 冗余 `default: allow` 解决 Android Kotlin 生成枚举编译失败并同步 `api/sdk.lock`。
- 云端验证（代码 SHA `8758299c` 全部 **17/17** 绿灯通过）：`codegen.yml` `46702457330`（及前置 `46696911646`，已更新 `api/sdk.lock` 与 `store/db/`）、`ci.yml` `46703317922`（7/7：`openapi` / `server` `-race` / `server-windows-filing` / `web` / `sdk-chain` / `android` / `desktop`）、`docs.yml` `46703312388`（2/2）、`security.yml` `46703312419`（7/7）、`ai-api-pilot.yml` `46703312296`（1/1）。
- 同步文档与边界：前序与本收尾提交已同步 `api/openapi.yaml`、`docs/adr/0059-*.md`、`docs/api/`、`docs/domain/`、`docs/SECURITY.md`、`docs/GUIDE_UI.md`、`server/README.md`、`web/README.md`、`docs/REFACTOR_RUNBOOK.md`、`docs/HANDOVER.md`、`docs/CAPABILITY_MAP.md`，并将第七百一十八笔归档至 `docs/history/CHANGELOG-20261108.md`（维持最近 30 笔）。当前 PR #77（及 PR #76）尚未合并至 `master`、未装机 8420 PC / Android 真机 / Windows 桌面壳、未向 8420 写测试数据、未触碰雷电模拟器 `emulator-5554`。

## refactor(all): Phase 3 快赢体验批——搜索尾数分词、删库取消扫描、匿名实例接口、Android 搜索/切网与桌面壳增强（2026-12-01 第七百四十七笔）

执行 AI：Gemini 4 Neon（超高思考强度主代理调度 + HY 高/Neon 高分级复用与跨阶段换血 Swarm 团队：p3-server / p3-ui-desktop / p3-android-net / p3-verifier）

- 交付范围（PR #75，分支 `refactor/phase-3-ux-polish`，基于 `master@b8f2479b` 到代码 HEAD `e76bf2b7`，共 74 files changed, +4886 / -264；历史迁移 `0001`–`0026` 零改动）：
  - `P3-1`（`6cc1b6e3`，`D-06`）：`searchtoken.Match` 新增原词优先后的尾数分词回落（`天使15` → `天使 15`/`朱诺19`/`DVA34`，`2B`/`MP4`/`H264`/`(15)` 零回归，`matchBareNumber` 防 `天使15` 误命中 `天使 150`，列表/总数/6 路 facets 同口径）；`scanner/cancel.go` 实现 `CancelLibraryScan`，删库/禁用时非阻塞主动取消目标库在途扫描与监听。
  - `P3-2`（`6cc1b6e3` / `733f8e36` / `74215652` / `40826f88`）：OpenAPI 新增匿名只读 `GET /api/v1/instance`（复用 `kv_settings.instance_id` 并发幂等持久化 + `Cache-Control: no-store` + `hostCheck` 守卫，云端 `codegen` 更新 `api/sdk.lock` 至 `733f8e36`）；Android `QimengCapsuleTextField` 新增 `TextFieldValue` 重载（保留 `String` 签名零破坏兼容），`SearchScreen` 手打保留 IME `composition` 与中间光标（与本地前态比对防同帧连击回写），点选词丸置尾清组词，非空右侧展示 `×` 清空按钮并保持焦点与键盘。
  - `P3-3`（`66adf6f5` / `3c6384f3`，`D-07`）：Android LAN ↔ Tailscale 主/备地址无感自动切换——严格限 `{primary, fallback}` 白名单（`LanServerDiscovery` 绝不介入已登录会话），蜂窝网络自动跳过私网主地址；切网前经独立 `@AnonymousProbeClient`（禁重定向、8 KiB 上限）先匿名核验 `GET /api/v1/instance` `instanceId` 与 `boundInstanceId` 一致，再 `POST /api/v1/auth/verify` 校验凭据并原子切网，401/403 永不触发切服，支持同实例上传续传与 SSE 重连。
  - `P3-4`（`0ee571d1` / `40826f88`）：Tauri 2 桌面壳 `save_server_url` 改异步并在落盘/改状态前于 Rust 侧向 `<normalized>/api/v1/instance` 发起匿名探活（`reqwest` `.no_proxy()`、5s 超时、禁重定向、≤64 KiB、校验 HTTP 200 与非空 `instanceId`，不放宽 CSP/CORS）；`navigation_allowed` 升级为完整 origin `(scheme, host, port_or_known_default)` 判定并同步覆盖主窗与 `on_new_window` 受管子窗；切服自动关闭旧服子窗口。
- 云端验证（代码 SHA `e76bf2b7` 首轮全部 **17/17** 一次全绿）：`codegen.yml` `46599921711`（`api/sdk.lock` → `733f8e36`）、`ci.yml` `46636112964`（7/7：`openapi`/`server` `-race` 11m24s/`server-windows-filing` 1m44s/`web` 2m30s/`sdk-chain` 1m12s/`android` 4m52s/`desktop` 2m45s）、`docs.yml` `46636112983`（2/2）、`security.yml` `46636112948`（7/7）、`ai-api-pilot.yml` `46636113153`（1/1）。
- 同步文档与边界：前序提交已同步 `docs/domain/filtering.md`、`docs/api/browse.md`、`docs/api/auth-system.md`、`docs/GUIDE_UI.md`、`docs/SECURITY.md`、`server/README.md`、`android/README.md`、`desktop/README.md`；本收尾提交同步 `docs/REFACTOR_RUNBOOK.md`、`docs/HANDOVER.md`、`docs/CAPABILITY_MAP.md`，并将第七百一十七笔归档至 `docs/history/CHANGELOG-20261108.md`（维持最近 30 笔）。当前 PR #75 尚未合并 `master`、未装机 8420 PC / Android 真机 / Windows 桌面壳、未向 8420 写测试数据、未触碰雷电模拟器 `emulator-5554`；真机搜索 IME、蜂窝↔Wi-Fi Tailscale 切网、外挂字幕与桌面壳实跑待发包后验收。

## refactor(all): Phase 2 缩略图单档 1024px、异常容器容错、孤儿对账与双端优化（2026-12-01 第七百四十六笔）

执行 AI：Gemini 4 Neon（超高思考强度主代理调度 + HY 高/Neon 高分级复用 Swarm 团队：core-dev / light-ops / verifier）

- 交付范围（PR #74，分支 `refactor/phase-2-thumb-v5`，基于 `master@b0023e8b` 到代码 HEAD `8b7ed5d8`，共 54 files changed, +2197 / -442；未改 `api/openapi.yaml`、`server/migrations/` 与 `qimeng-data/`）：
  - `P2-1`（`595f21e7` / `c016f8c5` / `8b7ed5d8`，`D-05`）：缩略图策略升 `v4 → v5`，全库唯一生成 `1024px` WebP（`webpQuality=85`，缺 `libwebp` 降级 JPEG）；过渡期（Phase 2a）`size=sm|md|lg` 及缺省均映射 `1024px` 且列表/详情统一签发完全一致的规范 URL（`thumbUrl == thumbUrlMd`），老包 `VideoStage` 零闪烁兼容且 Android 磁盘缓存不重复；新增 `thumbnail.warmup_concurrency` / `QIMENG_THUMBNAIL_WARMUP_CONCURRENCY`（默认 `2`，上限 `16`）解耦后台预热并发；视频探测/抽帧前对常规文件做 4 KiB `os.OpenInRoot` 只读魔数探测，覆盖 EBML/ISO BMFF 视频（显式排除 `heic`/`avif`/`jp2`/`jpx`/`jpm`/`jxl`/`webp` 静图）/FLV/AVI/Ogg/ASF/MPEG-TS，错配时传白名单 `-f <demuxer>` 并修复 Matroska `DURATION` 解析与负零时长边界。
  - `P2-2`（`b228b32a` / `b472f362`）：新增 `os.Root(dataDir/thumbs)` 限定全量孤儿缓存对账（拒绝符号链接与超限深度、零触碰媒体原件、永不按数量上限驱逐有效缓存），结合 256 游标全库校验、`Generator` 租约避让与 5 分钟宽限窗（`DefaultOrphanMinAge`）安全清理历史 `v1–v4`/旧分片/孤儿临时件，支持 `EstimateOrphans` 只读估算、全回填后 1 小时冷却周期自动对账与 `thumb_orphan_*` 指标。
  - `P2-3`（`6c059db0`）：Web 移除设置页冗余「缩略图清晰度」档位切换（`ThumbSizePills`、`lib/thumb-size`、`use-thumb-size` 与 6 处 `applyThumbSize` 包装）；Android `QimengMediaGrid` 邻位滚动预取移除 `Size.ORIGINAL` 并改为 `memoryCachePolicy(CachePolicy.DISABLED)` 仅做磁盘预热，默认 `DiskCacheQuota` 由 `1GB` 提升至 `2GB`（保留已有持久化配置与 4 档选项）。
- 云端验证（代码 SHA `8b7ed5d8` 全部 **17/17** 通过）：`ci.yml` `46593315729`（7/7：`openapi`/`server` `-race` 7m36s/`server-windows-filing` 2m9s/`web` 2m0s/`sdk-chain` 50s/`android` 4m38s/`desktop` 1m13s）、`docs.yml` `46593315793`（2/2）、`security.yml` `46593315694`（7/7）、`ai-api-pilot.yml` `46593315772`（1/1）。
- 同步文档与边界：前序提交已同步 `docs/domain/thumbnails.md`、`docs/api/browse.md`、`docs/OBSERVABILITY.md`、`server/README.md`、`web/README.md`、`android/README.md`、`docs/GUIDE_UI.md`；本收尾提交同步 `docs/REFACTOR_RUNBOOK.md`、`docs/HANDOVER.md`、`docs/CAPABILITY_MAP.md` 与历史归档。当前 PR #74 尚未合并 `master`、未在 8420 PC 或真机安装、未向 8420 写测试数据、未触碰雷电模拟器 `emulator-5554`；Phase 2b 协议正式删除 `size`/`thumbUrlMd` 留待双端新包稳定后执行。

## fix(web): 修复 Web npm audit 安全告警并恢复 security.yml 全绿（2026-12-01 第七百四十五笔）

执行 AI：Gemini 4 Neon（超高思考强度主代理调度 + HY 高 Worker light-ops 实施）

- 背景与修复（PR #73，分支 `chore/fix-web-npm-audit-20261201` `986938c9`，已合入 `master@b0023e8b`）：
  - `react-router`：`^8.3.1` 升级至 `^8.5.3`（锁 `8.5.3`，新增 `@remix-run/route-pattern@0.22.1`），修复 GHSA-2rq8-3rm6-2w8f（High）、GHSA-qhgm-jj2j-75wj（High）、GHSA-mjj8-rxh9-q8f5（Moderate）。
  - `overrides."cross-spawn"`：新增 `"7.1.2"`（`7.0.6 → 7.1.2`），修复 `@hey-api/openapi-ts` → `@hey-api/shared` 传递链的 Critical GHSA-ghv9-86vm-4v8m（不执行 `npm audit fix --force`，保持 `@hey-api/openapi-ts` `0.99.0` 与 `vite-plugin-pwa` `^2.0.0` 不降级）。
  - `overrides."glob"`：`"14.0.4"` 补丁升级至 `"14.0.7"`，清零 Moderate GHSA-qxr8-q827-836c。
- 验证与边界：合入后 `master@b0023e8b` 使 `security.yml` 恢复 7/7 全绿（`npm audit --audit-level=high` 与全量 `npm audit` 均为 0 漏洞）；仅更新 `web/package.json`、`web/package-lock.json` 与 `web/README.md`，未改动业务代码、未在 8420 PC 装包。

## refactor(all): Phase 1 原地重构大瘦身、本地恢复 CLI 与研究网关显式代理（2026-12-01 第七百四十四笔）

执行 AI：Gemini 4 Neon（超高思考强度主代理调度 + 高思考强度 Swarm 执行与独立审查团队：backup-cli / server-slim / android-slim / web-ai-slim / research-proxy / ci-fix / docs-closer / verifier）

- 交付范围（PR #71，分支 `refactor/phase-1-slimdown`，相对基线 `802a14ba..04bfd02d` 删 31,220 行、增 4,835 行，净减约 2.6 万行；schema 仍 `0026`，迁移 `0001`–`0026` 零改动）：
  - `P1-1`（`681b5f20`，`D-03`）：新增 `qimeng-server restore-snapshot` 离线恢复子命令（`--dry-run`/`--remap-root`/`.sha256`+`PRAGMA integrity_check`/旧库保护备份）；在线热备升级为写 `.tmp` → 完整性校验 → 写 `.sha256` → 原子转正与轮转联动清理。
  - `P1-2`（`da013bab` / `7618b2d0` / `023fa341`，`D-01`/`D-02`）：裁减 OpenAPI 退役跨端端点，移除 `deviceapply`/`portablebackup`/`localsync`/`syncchannel` 四包与对应查询；`aiauth` 对存量 `device.apply` scope 做降级忽略防 fail-closed 阻断；`maintenance` 冻结保留至 Phase 5 终审；云端 `codegen` 回收 `api/sdk.lock` 与 `sqlc` 生成物；保留本地热备、《作者总表.txt》镜像/导入导出、外挂字幕与历史表个人数据。
  - `P1-3`（`99234cf9`，`D-04`）：Android 瘦身为纯客户端（移除内嵌 Go、`DeviceApply*`、`LOCAL` 缓存池与手机端跨端备份，保留单池 `image_cache_nas` 并安全清理废弃 `image_cache_local`）；`build-apk.yml` 移除 `libqimeng.so`/arm64 ffmpeg 打包。
  - `P1-4`（`a35e31b2` / `04bfd02d`，`D-02`）：Web 移除退役跨端入口；AI 工具层升至 `2.0.0` / 契约 `3.0.0` / 规则 `2026-11-30.1`（54 工具，去跨端/ADB/内嵌分支）；`04bfd02d` 修正 `test_ai_platform_20261110.py` 的 `platform.context` 别名单测。
  - `P1-5`（`f2cf2ef2`，`D-17`）：研究 provider 网关新增显式代理出口 `research.provider_proxy` / `QIMENG_RESEARCH_PROVIDER_PROXY`（默认空行为不变，配置后规避 FlClash TUN fake-IP 拦截；强制 HTTPS-only、域名白名单、禁重定向、超时、响应体上限、凭据脱敏与代理不可达 fail-closed 禁静默直连，未动 `sidecar.go`）。
- 云端验证（代码 SHA `04bfd02d` 及前置生成/出包）：`codegen.yml` `46441229034`、`build-apk.yml` `46446153534`（纯客户端 APK）、`ci.yml` `46456996843`（全 7 作业绿灯）、`security.yml` `46456996890`（全 6 作业绿灯）、`ai-api-pilot.yml` `46456997063` 全部通过；本笔纯文档收尾已过本地 `check_docs.py --base origin/master`、`check_migrations.py --base origin/master` 与 `check_privacy.py --mode staged`，`docs.yml` 待推送后转绿。
- 同步文档与限制：本笔同步 `docs/api/authors.md`、`docs/CAPABILITY_MAP.md`、`docs/HANDOVER.md`、`docs/REFACTOR_RUNBOOK.md` 并归档第七百一十四笔至 `docs/history/CHANGELOG-20261108.md`（前序提交已同步 `RESTORE`/API/架构/安全/各端 README/`ADR-0053`/`AI_PLATFORM_TASKBOOK`）。当前仍在 PR #71 分支，未合并 `master`、未部署 8420 PC 或真机、未向 8420 写测试数据、未触碰雷电模拟器；真实 FlClash 代理外部查询与纯客户端 APK 真机实跑待合入发包后验收。

## feat(tools): 固化 Twitter/X 媒体归档技能副本（2026-11-30 第七百四十三笔）

执行 AI：ZCode 主代理（opencode-go-chat/deepseek-v4.1-flash，负责技能固化、路径清洗与推送）

- 新增 `tools/twitter_skill/`：Twitter/X 媒体归档技能（暂存→人工筛选→入库、断点续跑、角色命名辅助、可选 ADB 同步），含脚本、参考文档、回归测试与示例注册表。
- 隐私清洗：6 个脚本的本机绝对路径改为 `os.path.expanduser("~...")`；`VENDORED.md` 来源路径改为 `%USERPROFILE%`；`targets_registry.json` 是本机权威注册表且含绝对路径，按技能自身打包白名单排除，并加入技能目录 `.gitignore` 不入库。
- 验证：`tools/twitter_skill` 下 `python -m unittest discover -s tests` 52 项通过；改动脚本 `py_compile` 通过；`check_privacy.py --mode worktree` 与 `--mode history --gitleaks` 均 passed；`check_docs.py` 0 错误。

## docs(refactor): 新增原地重构总控流程书与进度台账（2026-11-30 第七百四十二笔）

执行 AI：ZCode 主代理（opencode-go-chat/deepseek-v4.1-flash，负责文档整理与提交推送）

- 新增 `docs/REFACTOR_RUNBOOK.md`：Phase 1–7 原地重构的冷启动接手协议、实时进度看板、`D-01`–`D-14` 冻结架构裁决与模块化子代理任务卡；基线 `master@8f20740a`，schema `0026`。
- `AGENTS.md` 按需读取表与 `llms.txt` 导航新增入口；未改变既有红线与权威边界。
- 验证：`python -X utf8 tools/check_docs.py` 0 错误。纯文档改动，未运行应用构建。

## feat(ai): MCP 工具 asset.ingest.local 本机直接入库（2026-11-28 第七百四十一笔）

执行 AI：ZCode 主代理（opencode-go-chat/deepseek-v4.1-flash，负责工具实现/规则/文档与隔离实测）

- 工具：新增 `asset.ingest.local.prepare`（只读计划）与 `asset.ingest.local`（确认后逐文件执行），复用 `POST /api/v1/libraries/{libraryId}/ingest-local`。prepare 校验库存在、源在 AI 侧存储根 `QIMENG_AI_STORAGES` 内、源不在任何库根内（`SOURCE_IN_LIBRARY_ROOT`）、单次 ≤50 文件/64GiB，拒绝相对路径/`..`/符号链接/junction 逃逸，并给出每个文件的目标相对路径、字节数、源时间与预期状态（`move`/`already_present`/`conflict`/`unknown`）；不做全文件哈希（保留毫秒级入库），摘要由服务端在复制/幂等比对路径回传。apply 重新核对库根与每个源（大小/时间/摘要），逐文件 POST 后用返回 assetId `GET /assets/{id}` 回读库/relPath/sizeBytes，不一致即 `READBACK_MISMATCH`；`already_present` 视为幂等成功，内容不同 `TARGET_EXISTS`（409 不覆盖），失败即停止并在 details.completed 列出已完成文件；403/404/405/409/507 分别映射 `NOT_IN_STORAGE_ROOT`/`API_UNAVAILABLE`/`LIBRARY_NOT_FOUND`/`TARGET_EXISTS`/`STORAGE_UNAVAILABLE`，确定未写入的拒绝标记 `mutation_rejected` 不进入未决写入。
- 审查修复（1.0.1）：单请求超时按 60s 基础 + 每 GiB 60s（封顶 600s）计算，注册表声明取封顶值，跨分区大文件不再被 20s 客户端超时打断；所有失败出口统一附 `details.completed=[{assetId,status,relPath}]`；401 鉴权与 403 FORBIDDEN_SCOPE 在服务端任何文件操作前拒绝，标 `mutation_rejected` 不进未决；`status=ingested` 但 `sourceKept=true` 报 `SOURCE_NOT_REMOVED`，`already_present` 用服务端 sha256 与本地源复算不符报 `CONTENT_MISMATCH`、缺摘要报 `READBACK_MISMATCH`（纯 rename 快路径仍不算全文件哈希）。
- 规则与元数据：`rules.json` 新增 `ingestLocal` 节（选型、invariants、workflow、readback、错误码、risk、env），`permissions.toolPermissions.asset.upload` 说明覆盖上传与本机移动两种通道；工具复用 `asset.upload` 权限，按用户要求**不新增权限门/预算闸门**，服务端硬不变量不变。版本：工具包 `1.8.1`、工具契约 `2.2.0`、规则 `2026-11-28.2`；`platform.catalog`/`platform.tool.describe` 可见两工具（domain=media）。
- 入参：`libraryId`、`paths[]`、可选 `directory`（库内相对目录）、可选 `operationId`（持久化 UUID，写入计划供重跑定位；幂等由计划指纹 + 服务端 already_present 保证）。
- 文档：`tools/ai_maintenance/README.md` 新增「本机直接入库」节（何时用 ingest.local/upload、为什么本地不要上传）、工具目录与测试表行；`docs/api/files.md` 补 MCP 工具衔接与两套读根说明；`docs/CAPABILITY_MAP.md` 更新实现状态；`docs/AI_PLATFORM_TASKBOOK.md`、`tools/README.md` 同步版本与边界。
- 验证：`python -m unittest discover -s tools -p 'test_*.py'` 569 项通过（新增 `tools/test_ai_platform_20261128.py` 37 项：入参/上限、`..`/符号链接逃逸/库根内源拒绝、计划预期状态、确认/指纹/实例、already_present 幂等、回读不一致、超时预算与按字节传入、401/403 不入未决、SOURCE_NOT_REMOVED、CONTENT_MISMATCH、缺 sha256、回读失败保留 completed、403/404/405/409/507 映射与部分失败上报；既有 532 项保持通过，7 跳过）；`python -X utf8 tools/check_docs.py` 0 错误。隔离实例（同 revision Go 二进制、临时 data/库根/读根、独立端口、dev-login、合成 PNG）实测真移动入库→幂等回读 `already_present`（sha256 回传、sourceKept=true、源保留、资产数 1）→同名不同内容 409 `TARGET_EXISTS` 且源保留；stub 慢响应验证 25s 跨分区预算、401/403 未决标记与 SOURCE_NOT_REMOVED/CONTENT_MISMATCH。未向 8420/qimeng-data 写入。
- 限制：真实 3GB 级文件/局域网挂载与真实「跨分区删源失败」未在真机复现（以 stub 慢响应与合成小文件模拟）；AI 侧存储根与服务端读根 `QIMENG_INGEST_LOCAL_ROOTS` 是两套配置，服务端未配时端点 403；工具不改名（文件名取源文件名，正式编号命名用 `asset.rename`）；不支持单文件 >64GiB（单次调用总字节上限，可分批）。

## fix(app): 播放器字幕完全不显示/首帧过大/播控面板三修（2026-11-28 第七百四十笔）

执行 AI：ZCode 主代理（opencode-go-chat/deepseek-v4.1-flash，负责 Web/Android 实现、Playwright 实拍验证与文档）

- Web/桌面“字幕完全不显示”根因：assjs 每次 resize 用 `cssText` 重写 `.ASS-box` 内联样式，原代码只写一次的 `z-index:20` 被抹掉，画布落回 `<video>`（z-index:10）之下；DOM 与 `media/sub` 请求都正常（200 `text/x-ssa`），但视觉上被视频完全盖住。修法=新增 `.qm-ass-subtitle-layer` 外层固定 z-index=20（位置仍按 ASS `MarginV`），不再把层级写在 assjs 节点上。
- Web/桌面播控：清晰度/倍速/字幕由官方 hover selector 改为点击常驻面板（复用 `.art-control-selector`/`.art-selector-list` 视觉类与主题变量，带 `role="menu"`/`aria-expanded`）；点按钮/选项/面板外/ESC 关闭，面板打开期间控制条禁止自动隐藏，关闭后 3s 自动隐藏恢复。字幕菜单语义不变：关闭恒第一项、外挂在前、内嵌在后、默认中文轨；`applySubtitle` 与 `ext:`/`emb:` 编码不变。面板键盘可达：roving tabindex，打开聚焦首项，↑↓/Home/End 移动，Enter/Space 选中，Esc 关闭并还焦点给按钮，Tab 移出自动收起。
- 外挂层并发防护（审查必修）：`applySubtitle` 每次递增挂载令牌，异步 fetch/字体回调只认自己的令牌；挂载前再无条件拆旧层，保证 A→关闭→A 或加载中重复选同轨时 `.ASS-box`/`<track>` 至多一个、关闭后无残留。令牌收敛纯函数 `createSubtitleApplyGate` 并补单测。
- 字幕位置：按用户 2026-11-28 明确否决，撤销“控制条可见时上移字幕”方案（Web assjs/原生 track 与 Android SubtitleView 均无位移）；控制条可见时允许压住底部字幕，自动隐藏后字幕在原位置可见。
- Android 首帧：SubtitleView 先 `INVISIBLE`，等有效视频尺寸且播放器离开 IDLE（与 PlayerView 采用比例同口径）后再显示，避免按全舞台高度换算 ASS 相对字号（NX721J 首帧大 3~4 倍、左缘裁切）；adopt 已 READY 播放器时 `setPlayer` 立即补判定。纯函数 `subtitleViewportReady` 单测锁定。
- 验证：Web 8421 dev 与 `npm run build` 后静态托管 dist 均用 Edge/Playwright 实拍（4.5s 字幕、控制条隐藏/划回字幕 Y 不变、面板打开 10s 不隐藏、面板关闭 3.5s 内恢复隐藏；`media/sub` 200 `text/x-ssa`，无 console error）；审查补验：延迟字幕响应下 A→关闭→A 后 `.ASS-box`/外挂 track 均 1 个、关闭后 0 个，键盘 Enter 开面板→首项聚焦→↑↓→Enter 选中→焦点回按钮、Esc 回按钮、Tab 收起；截图与 JSON 证据在 `audit/`（未入库）。Web `npx tsc --noEmit`、`npx vitest run`（403 项）、`npm run build`、`npx oxlint src`（0 errors）；Android `:app:assembleDebug` + `:feature:detail:testDebugUnitTest`（JDK 17 / API 35 SDK）通过。
- 文档：GUIDE_UI 视频字幕、web/README 外挂字幕、android/README 外挂字幕、CAPABILITY_MAP 外挂字幕行、本 CHANGELOG。未改 OpenAPI/SDK/生成物。

## feat(server): 本机直接入库 ingest-local 与未决写入可恢复（2026-11-28 第七百三十九笔）

执行 AI：ZCode 主代理（opencode-go-chat/deepseek-v4.1-flash，负责服务端端点/预算恢复/文档与隔离实测；MCP 工具接线按用户决定延后）

- 背景（用户实测）：媒体库与源同机同分区时，`asset.upload` 把 3GB 文件入库要 ~2 分钟（HTTP 流式 + 边算摘要），实际只需同盘 rename；中止上传后 `TASK_OPERATION_PENDING` 在 MCP 进程内形成死锁（账本未持久化、reconcile 够不着），只能重启进程。
- 服务端：新增 `POST /api/v1/libraries/{libraryId}/ingest-local`（body `{sourcePath, fileName, directory?, move?}`，`move` 缺省 true）。源必须落在新配置读根 `ingest_local.read_roots`（`QIMENG_INGEST_LOCAL_ROOTS`，空=端点拒绝）内，目标必须在库根内；文件名沿用清洗+扩展名白名单并加魔数嗅探；同分区 `os.Rename`，跨分区 `filing.CopyFileVerified`（O_EXCL、边复制边算 SHA-256、回读复核）后才删源；`move=false` 只复制。目标已存在且 size+SHA256 一致 → 200 `already_present`（源不动）并返回既有资产；内容不同 → 409 不覆盖。建索引复用 `mediawrite.IngestPlacedLocal`（同一管线：DB 行/视频探测/富化/library.changed/文件数指标，但不计 upload 指标、不发 upload.done）。新增 `filing.CopyFileVerified`/`FileSHA256`/`IsCrossDeviceError` 原语并在 `mediawrite` 增 `IngestRename` 测试钩子。
- 未决写入可恢复（保留权限门与预算默认值）：`SessionBudget` 新增 `pending_side_effects()`/`discard_pending()`；`execution.controlled_action` 在 `TASK_OPERATION_PENDING` 时先对 `asset.upload`/`asset.ingest.local` 做服务端**只读**回查（同库按文件名，含撞名变体 `名 (n).ext`），能判定就已核销并重试；判定不了保持拒绝，并在 details 附 `pendingWrites` 与 `reconcileCommand`。权限门、调用数/时长/重复预算默认值未放宽。
- 文档：`docs/api/files.md` 新增「入库通道选型」（本机/局域网→ingest-local 移动；外网/手机/跨设备→upload 流式；索引结果一致）、SECURITY 新增 ingest-local 边界（三条硬约束）、CAPABILITY_MAP 与 server/README 配置表同步。
- 验证：`go test ./...`、`gofmt`、`go vet`、`golangci-lint v2.15.0`、`make sdk`；tools 侧 `test_ai_task_controls`（含 5 个新增恢复用例）、`test_ai_task_recovery`/`test_ai_mcp`/`test_ai_regressions` 通过；隔离实例（临时库/临时数据目录/独立端口）实测真移动入库→幂等回读 `already_present`→回收站删除；`check_docs` 通过。云端 build-apk 见交付说明。
- 限制：MCP 工具 `asset.ingest.local` 未接入（`tools/ai_maintenance` 有用户未提交的本地改动，按用户决定本轮不动该目录）；未决写入回查按文件名启发式（跨库同名/事后被移动可能误判，判定不了仍拒绝）；读根需在服务端配置（与 AI 平台读根相互独立）；真实 3GB/局域网挂载与双端 UI 入口未实测。

## feat(app): 外挂字幕第二批——随包字体、编码归一、语言/格式矩阵扩宽（2026-11-28 第七百三十八笔）

执行 AI：ZCode 主代理（opencode-go-chat/deepseek-v4.1-flash）

- 字体：随包 Noto Sans SC Bold 与 Liberation Sans Bold（均 SIL OFL 1.1；来源、SHA-256、许可全文与已知差异见 `docs/FONTS.md`）。Web/桌面用 `@font-face` 家族名别名（`Microsoft YaHei`→Noto、`Arial`→Liberation），assjs 构造前 `document.fonts.load` 预载；Android API 29+ 用 `Typeface.CustomFallbackBuilder` 组「拉丁→Liberation、汉字→Noto」备用链、API 26–28 统一 Noto，经 `CaptionStyleCompat.typeface` 交给 SubtitleView。Media3 SSA 解析器不保留 Fontname、无按名注入 API，故 Android 为视图级覆盖（取舍已记档）。
- 编码：新增 `subtitle.DecodeToUTF8`——BOM 优先（UTF-8/UTF-16LE/BE），无 BOM 时严格 UTF-8 校验失败后依次 GB18030→Big5→Shift-JIS；下发恒 `charset=utf-8`；单文件读取上限 8 MiB（超限 413，防内存打满）。
- 语言：`NormalizeLang` 放宽并统一 BCP 47（zh/zh_cn/chs/GB→zh-Hans，zh_tw/cht/big5/zh-hk→zh-Hant，eng→en、jp/jpn→ja、kor→ko；无语言段=und 仍列）；`label`（中文（简体）/English…）与 `isDefault`（简体>繁体）由服务端下发，Web/Android 预选与菜单文案改为消费这两个字段，不再各自判断。
- 格式：新增 `sub`(MicroDVD)/`sbv`/`lrc`/`smi`(SAMI) 服务端转 WebVTT 下发（优先级 ass>ssa>srt>vtt>sub>sbv>lrc>smi）；协议 `format` 为下发格式（转换轨恒 vtt），客户端零改动。转换仅内存生成、不写回磁盘。
- 协议：`AssetSubtitle` 增 `isDefault`/`label` 必填字段，字幕路径描述补编码/格式/语言矩阵；`make sdk` 三端再生 + `api/sdk.lock` 同批更新。
- 验证：`go test ./...`（新增编码四形态、语言归一矩阵、四种转换格式、HTTP 端到端 GB18030/VTT 用例）、`gofmt`、`go vet`、`golangci-lint v2.15.0`（0 issues）、`make sdk`、Web `tsc`/`vitest`/`build`/`oxlint`/`knip`、Android `assembleDebug testDebugUnitTest`（JDK 21）、`check_docs` 全部通过；云端 build-apk 见交付说明。
- 限制：Big5/Shift-JIS 排在 GB18030 之后，多数会被 GB18030 先「成功」解出错字（尽力而为）；MicroDVD 无帧率指令按 25fps；SAMI 只保留时间轴+文本；Noto SC 子集不含韩文与扩展 B 区生僻字；ASS 矢量绘图/卡拉 OK 两端仍不支持。

## feat(app): 外挂字幕 sidecar（5  字幕）三端加载（2026-11-28 第七百三十七笔）

执行 AI：ZCode 主代理（opencode-go-chat/deepseek-v4.1-flash）

- 服务端：新增 `internal/subtitle` 目录约定解析（`<库根父目录>/5  字幕/<库文件夹名>/<资产相对路径>.<lang>.ass`，文件名主干逐字节匹配，语言取 `.ass` 前最后一段扩展名；同语言多格式按 ass > ssa > srt > vtt 取一条，避免叠加渲染）与 `GET /media/sub/{assetId}?lang=&exp=&sig=`（`http.ServeContent` 原生 Range/206，Content-Type 按格式，签名与 `/media/orig` 同款，`PathWithinRoot` + readdir 枚举双重限界）；`GET /assets/{assetId}` 的视频资产新增可选 `subtitles[]`（lang/format/sizeBytes/url），无字幕时字段缺省、旧客户端零感知。「5  字幕」是库根同级目录，scanner 只遍历库根，不经索引。
- Web/桌面：桌面 Tauri 壳托管的即本 Web UI，故只改 `web/src/components/media/video-player.tsx`——字幕菜单合并外挂（`AssetDetail.subtitles`）与内嵌轨，`关闭` 恒第一项、外挂在前、有中文默认选中；ASS/SSA 由 assjs 按脚本样式/定位/描边渲染（新增运行时依赖 assjs，MIT、零传递依赖），SRT 仅换时间轴逗号后转 blob `<track>`，VTT 原样。
- Android：`DetailSubtitle`/`SubtitleFormat` 领域模型 + SDK 映射；`VideoPlayerState` 以 `MediaItem.SubtitleConfiguration` 挂轨（ass/ssa→TEXT_SSA、srt→APPLICATION_SUBRIP、vtt→TEXT_VTT，zh 标 `SELECTION_FLAG_DEFAULT` 并显式置 preferredTextLanguage）；`BiliPlayerView` 给播放器自带 SubtitleView 配可读默认样式，设置面板新增「字幕」行（关闭 + 当前媒体全部文本轨语言，`TrackSelectionParameters` 选轨不重装媒体源）。
- 验证：`go test ./internal/subtitle ./internal/httpapi`（新增路径推导/语言解析/多语言/缺目录/签名与语言码穿越用例）、`gofmt`、`make sdk`（三端再生 + `api/sdk.lock` 389 项）；Web `npx tsc --noEmit`、`npx vitest run`、`npm run lint`、`npm run build`；Android 本地 JDK 21 `./gradlew assembleDebug testDebugUnitTest` 通过；文档 `python tools/check_docs.py`。云端完整 CI 与 APK 出包记录见本次交付说明。
- 限制：ASS 高级特性（矢量绘图 `\p`、卡拉 OK 时序、字体嵌入）assjs 与 Media3 SsaParser 均不完整，字体依赖系统已装；内嵌轨与同名外挂轨同语言并存时由播放器轨道选择裁决（无强制外挂优先）；Web 端 ASS 层 z-index 依赖 assjs 的 `.ASS-box` 结构类名，升级 assjs 需复核叠层。

## fix(server): SPA 静态目录按可执行文件位置兜底（2026-11-16 第七百三十六笔）

执行 AI：ZCode 主代理（opencode-go-chat/deepseek-v4.1-flash）

- 桌面端显示最早 M1 验收页的根因：8420 上的后端不是从 `server/` 工作目录启动，默认相对路径 `../web/dist` 未命中，服务端按设计回退内嵌验收页。服务端在相对 `web.static_dir` 于当前工作目录未命中时，再按可执行文件所在目录解析一次（绝对路径与正常命中语义不变）；启动脚本同时把 `QIMENG_WEB_STATIC_DIR` 固定到 checkout 的 `web/dist`。新增 `resolveStaticDir` 单测，覆盖 cwd 命中、exe 目录兜底、都未命中与绝对路径。
- 本批数据修正：`守望先锋  DVA 34.mp4` → `守望先锋  朱诺 19.mp4`（FPSBlyck 关联保持）；`守望先锋  DVA 35.mp4` 与 `生化危机  格蕾丝 5.mp4` 关联既有常规作者 `其他搁置`，不再留空。手机端已通过设备结果包 `d9ef9fc2-6ffd-4e7f-8f09-18bafeecbf75` 应用：权威计数 assets 7851/authors 178/assetAuthorRefs 8003/tags 21/assetTagRefs 1258/viewEvents 22756，`hashVerified=true`；手机回读 `朱诺 19` 存在、`DVA 34` 不存在，上述两个作品作者均为 `其他搁置`，作者总表 SHA-256 与 PC 完全一致。
- 上传配方与作者规则：`media.ingest` 明确 `fileName` 必须是 `{出处}  {角色} {作品编号}.ext` 的最终名、不得沿用源文件原名，未识别作者的作品必须关联 `其他搁置`；同步 `tools/ai_maintenance/README.md` 与 `docs/domain/authors.md`。
- 本机 MCP 配置补充 `author.profile.write`/`library.write`/`backup.export`/`device.apply` 权限与真实批次/维护目录媒体根（配置在仓外，不随仓库分发；MCP 重启后生效），减少再次用管理员会话绕过工具权限的情况。手机原设备令牌失效后已用 PC 新签发的 `device.apply`/`phone-main` 专用令牌替换。
- 验证：`gofmt`；`go test ./internal/httpapi -run 'TestResolveStaticDir|TestSPA' -count=1` 通过；按 `server/` 工作目录重启后 `/` 与 `web/dist/index.html` SHA-256 一致，healthz/readyz 200；另在仓库根以默认相对路径启动隔离实例（端口 18421、临时数据目录）仍投放同一 React Web，证明 exe 目录兜底生效。云端 PC 包 run 43873526041 安装 revision `74597408`（exe SHA-256 `0a44a554…`），APK run 43873579739 同签名覆盖安装 0.2.3/code38（候选与已安装 base.apk SHA-256 均为 `72cd0c69…`）。

## fix(ai): 固定命名页码与批次扫描工作流（2026-11-15 第七百三十五笔）

执行 AI：opencode-go-chat/deepseek-v4.1-flash（主代理负责实现、数据操作与测试；子代理负责 MCP scope/凭据排查）

- 命名引擎：组图页码固定半角圆括号 `(1)`–`(n)`，`NamingRules` 拒绝自定义 `pageBracket`；作品编号改为**优先补最小空号**（prepare/validate 同步），无空号才取最大+1。同步 `docs/domain/files.md`（两空格基名、`生或死` 统一、双出处 `+`/`&` 示例、空号回收）与 `docs/domain/authors.md`（COS 作品目录命名）。
- 批次扫描：`media.scan` 对本地批次根生成**全量分组 contactSheets**（不再只覆盖重复组）；akiryo 批次实测 43 张拼图覆盖 83 个文件。库根扫描仍只给重复组，避免大库拼图爆炸。
- recipe 权限预检：按输入条件过滤确定不会执行的步骤；`media.batch` 仅扫描/拼图时不再要求设备推送权限（仍需要 `local.files.write`），完整运行仍要求对应权限。新增 `test_scan_only_batch_does_not_require_device_permissions`。
- MCP 预算：`TASK_BUDGET_EXHAUSTED` details 增加 `seconds/maxSeconds/reason`；本机 MCP 配置提高到 500 次/3600 秒（重启后生效）。工具 README 补充长批次 CLI/recipe 建议、上传后作者关联需单独 `asset.authors.prepare → apply`、COS 作者由目录扫描派生。
- 真机实操：akiryo 批次 83 个文件上传并关联（作者 90 资产：78 图 + 12 视频）；手机 654 图/532 视频、旧名 0 残留；视频 9 以 14 秒帧封装内嵌封面并回读；PC/手机 cos 目录 `生或死5 → 生或死`，手机当前备份 `生或死5` 为 0。第二个设备结果包手机数据已应用但账本仍 `claimed`，恢复路径已写入 `docs/api/device.md`（App 设备领取页「立即应用」或下一轮 Worker，禁止重复登记）。
- 验证：`check_docs` 160 文件 0 错误；tools 全量单测 527 项通过（7 跳过），含 `test_ai_platform_20261110`、`test_media_naming`、`test_ai_toolkit.MediaOrganizeTest`、`test_ai_files_refs`、`test_ai_task_recovery`；改动模块 `py_compile` 通过。未改 OpenAPI/SDK/Go 服务端与历史迁移；改动未涉及真实库测试写入。

## fix(app): 标签弹层按内容收起并固定新建行位置（2026-11-15 第七百三十四笔）

执行 AI：ZCode 主代理（opencode-go-chat/deepseek-v4.1-flash）

- Android 详情标签管理弹层由固定屏幕 80% 高度改为最大 80%：内容少时按内容高度收起、内容多时候选池内部滚动；“新建标签/添加”行移出候选池滚动区，固定在保存栏上方，消除用户截图中的大块空白。同步 `docs/GUIDE_UI.md` 与 `android/README.md`。PR #62 合并 `c84bff91`；云端 Android assembleDebug/test/lint 与完整 CI 通过。
- 按用户要求重编并同签名覆盖安装 0.2.3/code38 最终 APK（run 43695963988，APK SHA-256 `f483a395…`，内嵌 revision `c84bff91`）；firstInstallTime 保持，用户确认修复。双端安装、PC 0.2.3/`38e98062` 与 ZCode MCP 接入记录见 HANDOVER §0.1；未改 OpenAPI/SDK/服务端。

## feat(ai): 纯素材研究、受控产物与可信恢复（2026-11-14 第七百三十三笔）

执行 AI：Codex（主代理完整模型名称及变体未知，负责执行控制、接线与交付）

- 工具包1.7.1/契约2.1.0/规则2026-11-15.1：新增 `research.work` 纯素材只读研究（path/fileRef/artifactRef 三选一，nameHint 可选；候选/作品来源/证据/排除/未解决条件，候选恒 unconfirmed、`businessWrites=0`），写入仍走原 `author.discover`，旧输入/恢复语义不变。审查后补齐：probe 不枚举任意 frameDir、planRef 在预算预留前解析、研究本地副作用不进入业务未决写入、artifact 文本 fd 校验与孤儿清理、pending 模型摘要隐藏媒体名、upload 回读校验 addedAt。
- 新增 `artifactRef` 与 `platform.artifact.read`：抽帧/研究 JSONL/证据复用 model-output 状态根、HMAC/TTL/锁与原子发布，绑定实例/凭据/版本/授权根/SHA-256；文本分页、图片标准 MCP image content；替换/篡改/过期/跨上下文/根移除拒绝。`research.media.probe` 输出 frameRefs/artifactRefs，lens/search 接受 artifactRef/jobsRef。
- 新增可信端 `admin task status/list/reconcile/renew`：预算按 taskId+实例+凭据摘要隔离，pending 仅存有界定位信息；核销只接受可验证 GET 回读 applied/not_applied，unknown 保持阻断；续期只提高上限，不清零计数/观察/未决项；不注册为 MCP 工具。
- 新增 `package.py` 最小可移植分发（build/verify/manifest/doctor）与 `docs/AI_PLATFORM_DISTRIBUTION.md`；不打包数据库/真实媒体/凭据/Go 业务实现，来源清单逐文件 SHA-256。
- 同步工具 README、平台任务书、HANDOVER、SECURITY、ADR-0056、CAPABILITY_MAP。自动构建/单测/基准仅走云端；首轮门禁通过后按独立审查修复 P1/P2 边界并重跑最终门禁，实际结果、失败保留与独立模型限制见 HANDOVER §0。

## feat(api): 落实有界AI上下文与可信执行控制（2026-11-14 第七百三十二笔）

执行 AI：Codex（主代理完整模型名称及变体未知，负责执行控制、接线与交付）；GPT-6 Luna max（前期参与实现已停止，主代理核对修正；后续仅独立测试/反馈）

- 按用户交接要求编制[后续优化与合并任务书](AI_PLATFORM_OPTIMIZATION_MERGE_TASKBOOK.md)，明确纯素材研究、产物引用、可信恢复、分发与验收/最终合并阶段；本次仅文档编制，不继续实现、部署或合并。编制时PR60 HEAD281eac38全量门禁已通过，仍为草稿未合并。
- 后续按用户要求优化通用MCP兼容：默认full稳定清单，lazy显式可选；默认等待覆盖声明/合法请求预算与收尾时间，显式上限保留，超时不隐瞒可能已发生的写入。337项AI回归（12跳过）/7项真实Go+MCP通过；无discovery配置的原生Codex54项查询及同视频MCP三帧1.21秒复测通过。Windows后台子进程/非零退出错误传播一起修复，具体来源与失败保留见HANDOVER。
- 工具包1.6.0/契约2.0.0/规则2026-11-14.1：默认read、MCP lazy/full、展示预算/resultRef续读、原计划planRef、可信任务授权、调用/时间/无进展预算；作者检索与稳定分页下沉正式API，保留旧全量业务端点。
- 应用候选0.2.3/code38，协议/SQL/三端SDK严格经云端生成；首轮先行协议快照因缺handler在make sdk内编译失败，第二轮补齐handler后生成成功，保留失败与后续验证记录。云端完整CI/安全/文档和333项AI回归、7项真实Go+MCP闭环通过；应用便携安装/模拟器验收与工具层独立来源见HANDOVER。
- 原库只读抽样5份图/视频并逐一核对副本哈希，测试写入仅允许隔离数据/媒体根；独立新AI使用简短任务，主代理按正式API/文件回读判定。原库33张表全行摘要及5份原件哈希/大小/修改时间核验一致；不将实现协作或历史31次调用计为新版本盲测。
- 实测补齐精确改名工具并修复误留未决状态；查作者、简介修改/清空、改名回读和上传关联完成。原生Codex lazy未刷新，full54项兼容通过；识图存在外部网络/证据与中断限制，保留失败、不报全场景通过。同步工具说明、平台任务书、安全/架构与能力入口；本轮不推进仓外Next实施。模型token/费用不从字节估造；Go动作级确认token、维护opaque leaseRef、其他程序消费控制仍不是本轮已实现承诺。

## docs(ai): 复核上下文与消耗边界并同步重构规划（2026-11-13 第七百三十一笔）

执行 AI：Codex（完整模型名称及变体：本会话未提供可核实元数据；负责定向只读复核与文档更新）

- 对照前笔原生 Codex MCP 隔离实测，复核发现/上下文/查询/摘要/计划/权限实现；平台任务书 §1.5 记录静态 JSON 体积、已有措施、C01–C07 缺口与后续验收。确认接入和已测写入链路可用，未将按需入口或协议成功表述成整体低消耗/模型自主任务已验收。
- 明确默认全工具定义 45,295 UTF-8 字节、五张任务卡 1,975–5,909 字节，纠正 2–4KB 硬保证误读；补默认全量查询、组合总额、摘要续读、默认权限/确认非授权、任务预算和实际模型用量证据边界。字节不等于 token/费用，不承诺节省百分比。
- 仓外 Next 四份规划同步基线 PLN-20261113-06、草案 §6.7 与 S33–S36；保持授权内正常新增自动完成、单一 Go 业务权威与手机纯客户端，未启动 T01–T07。仓内同步平台任务书、工具 README 和 HANDOVER；不改历史 R0 审计或工具契约/实现，不修改应用、服务配置或真实数据。
- 验证：文档、仓外规划链接/锚点/编号与只读差异/隐私检查；无服务请求、新模型任务、应用构建/自动业务测试。模型消耗与自主完成验收仍待后续授权执行，先前 31 次调用不重复计为本轮测试。

## docs(ai): 实际 Codex MCP 接入闭环与权限边界核验（2026-11-13 第七百三十笔）

执行 AI：Codex（完整模型名称及变体：本会话未提供可核实元数据；负责配置、逐次调用与结果核对）

- 用实际 Codex App Server 0.167.0-alpha.4.1 原生 MCP 客户端接入现有工具包 1.5.0，隔离 Go 云端产物 ab37e0c7 与合成数据；51 个工具可发现、31 次调用（23 正常、8 预期拒绝），完整结果与边界见 HANDOVER。未改应用实现、未用业务 HTTP 绕过 MCP 证明任务完成。
- 覆盖只读查询、参数/未知工具、404 传播、工具只读与服务端 scope、prepare 无写入、确认与指纹门禁、revision 0→1 回读、同计划无重复写入、全新连接读回、撤销后 401。8 个临时 AI 凭据全部撤销，进程/端口已清理，未修改长期 Codex 配置或真实媒体。
- 首次独立客户端继承桌面定制 node_repl transport 启动失败，进程级只加载本次 MCP 后通过；保留失败记录。当前实现者逐次选工具、额外模型 turn 为 0，不计为新 AI 自然语言盲测；桌面 GUI 热挂载、其他客户端、全工具及 NAS 长期运行未验收。
- 同步工具 README、HANDOVER、平台任务书验证入口；只运行文档/隐私/差异检查，不重跑应用构建与自动单测。最旧第七百笔移入 CHANGELOG-20261107，正文保持、仅修正相对链接。

## fix(app): 标签取消勾选图标并将当前标签置顶（2026-11-13 第七百二十九笔）

执行 AI：Codex（完整模型名称及变体：本会话未提供可核实元数据；负责实现与验证）

- 按用户要求移除候选标签的勾选图标及空位，仅用边框与底色表示选中；保留复选状态读屏语义与短颜色过渡。
- 当前标签移至候选池上方，固定内容区高度、超出内部滚动；下方候选池独立滚动，避免选中/取消或摘要换行推动候选位置。名称自然排序、保存/解绑语义保持。
- 同步 GUIDE_UI 与 Android README；源码 `a4cbf188` 的[云端检查 43418766498](https://github.com/Surtr42u/qimeng-media/actions/runs/43418766498)首轮通过 Release 构建、内嵌完整性、Android 单测与 Release Lint。指定 qimeng_api35/隔离服务/24 个合成标签核验浅深色新包，确认无勾和空位、当前标签在上；从 6 项选到 10 项、上方内容滚动后，24 个候选与底栏坐标均未变，取消后仍恢复已保存六项。截图/坐标记录留忽略目录 build/tag-preview.local；文档检查 156 文件 0 错误，差异与隐私检查通过，未合并或更新现用手机。
- 本轮预览结束已移除临时测试用户 10（回到用户 0，列表只剩 Owner）、停止隔离服务并关闭模拟器；上一笔未完成的临时用户清理本轮已完成。最旧第六百九十九笔移入 CHANGELOG-20261107，正文保持、相对链接随路径修正。

## fix(app): 标签视觉层级与名称自然排序（2026-11-13 第七百二十八笔）

执行 AI：Codex（完整模型名称及变体：本会话未提供可核实元数据；负责实现、文档与验证）

- 手机详情标签池改为 14sp 中等字重、36dp 最小高度、12dp 圆角与细描边，选中采用主色容器底和固定勾选；增大行距，标题左对齐并展示已选数量，新建按钮使用「添加」文字。固定弹层/底部按钮及选中不移位沿用上一笔。
- 在标签编辑逻辑中统一按中文拼音/数字自然顺序排列；打开和新建时排序，勾选不重排，不改服务端/备份中的标签顺序。新增排序回归，现有 VM 场景覆盖乱序打开、新建插入与勾选顺序保持。
- 同步 Android README、GUIDE_UI；工具 README 按 ZCode 官方文档补充 MCP 添加入口、绝对路径、只读凭据示例和验证边界；Telegram token 与绮梦凭据分开。未修改 ZCode 设置/机器人、未签发真实凭据或创建自动任务。
- 文档检查 156 文件 0 错误、差异与隐私检查通过；源码 `349bd6ce` 的[云端检查 43403527356](https://github.com/Surtr42u/qimeng-media/actions/runs/43403527356)第二次通过 Release 构建、内嵌完整性、Android 单测（含新增排序回归）与 Release Lint。首轮未修改的 BackupViewModelTest「目录有文件导入走校验确认链路」失败，未跳过/修改用例，同源码复跑通过；保留首轮记录，不把第一次写成全绿。
- 指定 qimeng_api35、隔离服务（旧云端 Go 产物）、合成图片与 24 个标签完成新包浅/深色呈现、连续选中及摘要换行后候选/底栏坐标不变、保存六项后重开及取消草稿恢复的交互核验；证据留忽略目录 build/tag-preview.local。未向 8420 写测试数据，未合并/安装至现用手机。隔离服务已停、模拟器已关闭；临时用户 10 的移除返回失败，重新启动模拟器清理的组合命令被自动审批拦截（仅返回 blocked by policy），本轮未完成该用户清理。
- 最旧第六百九十八笔原样归档至 CHANGELOG-20261107，近期保持 30 笔。

## fix(app): 标签选择保留位置与短过渡（2026-11-13 第七百二十七笔）

执行 AI：Codex（完整模型名称及变体：本会话未提供可核实元数据；负责定位、实现与验证）

- Android 详情标签管理将全量池置于勾选摘要之前，选中不从池中移走，避免其余标签补位和摘要换行推动候选；弹层固定 80% 屏高、标题/底部固定、正文独立滚动，避免内容增长使底部锚定的整层上移；勾选图标固定占位，主色/文字作 120ms 过渡，并提供复选状态语义。
- 普通点选仍为保存前草稿，摘要 × 仍立即解绑已有文件关联；未改业务接口、Web 标签池或全局导航动画，未复制 Telegram 源码或增加依赖。
- 同步 GUIDE_UI 与 Android README。文档检查 156 文件 0 错误、只读隐私扫描与差异空白检查通过；源码 `97387790` 的[云端检查 43400494175](https://github.com/Surtr42u/qimeng-media/actions/runs/43400494175)通过 Release 构建、内嵌三件套断言、既有 Android 单测（含 core:model）与 Release Lint；实际呈现与设备交互未验收，未合并/安装至现用手机。
- 最旧第六百九十七笔原样归档至 CHANGELOG-20261107，近期保持 30 笔。

## fix(api): AI 工作流分序、改名防错与真实 MCP 闭环（2026-11-12 第七百二十六笔）

执行 AI：Codex（完整模型名称及变体：本会话未提供可核实元数据；负责实现、定向核对与验证）

- 显式资产改名在任何副作用前拒绝 U+FFFD/坏 UTF-8，沿用 INVALID_FILENAME；OpenAPI 同步 400，SDK 由云端 make sdk 生成并回收摘要锁。
- 命名引擎 1.1.0 / plan schema 2 按图片/视频分别续号与补页，类别参与指纹/验证，旧计划重新 prepare；完整目录占用检查保留。
- 平台/工具契约 1.5.0、规则 2026-11-12.1：新增 asset.upload.prepare/asset.upload/library.scan、media.ingest，复用统一 HTTP、计划、权限、读根与业务端点；流式上传稳定 uploadId，回读路径/大小/时间，扫描受理不冒充完成。
- 新增云端同 revision 临时 Go + 真正 stdio MCP 受限凭据集成，六项通过；命名 42 项、AI 回归 291 项及 Python 全集 395 项通过（后两者各 11 跳过，范围不同不叠加计数）。真实服务回归发现 MCP 吞掉远程 HTTP 错误，已保留状态/服务端 code/脱敏正文并补回归。SDK 来自云端 make sdk 43196658612；完整 CI 及文档门禁见 HANDOVER/PR，不沿用旧 head。
- 本次模型后台手动 stdio 调用 15 次（12 成功、3 预期拒绝），完成合成上传/fileRef/重放与作者 revision 回读；云端 Windows 产物身份与功能提交一致，临时资源已清理。该隔离验证阶段未触碰真实库/手机；本地未运行应用构建或自动单测，未宣称新 AI 盲测或其他客户端接入通过。
- 后续按用户“手机和电脑一起更新”授权，已安装同源 `9137ce0a` 云端产物：手机 0.2.2/code37 同签名保留数据覆盖，已安装 APK 回拉摘要一致；PC exe/Web 整体更新并隐藏启动，实际端口响应进程、healthz/readyz、Web 字节及 schema26/六表计数核对通过。同 SHA 完整 CI/安全/文档/MCP/双端出包全绿，签名/内嵌三件套与 artifact 摘要均匹配。未拉前台、未向真实库写测试数据；仅安装核验手机，未验收后台/SAF/Doze；详情和旧包留存见 HANDOVER。未来 Next 仍无手机端后端。
- 用户随后授权实际双端数据合并：手机新导出与 PC 快照全部匹配 7758 项，35 项标签组新增差异经正式 v2 导入使 PC 标签关联 1200→1258、增加 385 条原身份事件；回读标签/关联/22432 条便携事件及资料内容一致，手机已含电脑本次便携范围原有状态，无需反向重复导入。未查看私人内容、未改真实媒体，快照与回执留忽略目录；实例内 revision 和已知/未知标签时间各自保留，不把本次新增合并当严格最新覆盖/清空场景验收。Next 仓外规划补 R23/设计 §6.6/S31–S32（PLN-20261112-05），明确单后端版本校验、删除/清空保护与旧数据时间边界；未实施 Next 代码。
- 专题同步：领域 files、API files、SECURITY、工具 README、平台任务书、ADR-0056、HANDOVER/CAPABILITY_MAP；未来 Next 业务流程规划在独立仓外文件同步，不将现项目内嵌服务带入目标架构。最旧第六百九十六笔原样移入历史档，近期保持 30 笔。

## fix(deps): 修复 npm 告警并升级 Go 工具链到 1.27.4（2026-11-11 第七百二十五笔）

执行 AI：DeepSeek V4.1 Flash（主代理：依赖链定位/回移植/验证/文档）

- minimatch（GHSA-g3hv-75wg-m249）：workbox-build→glob 11 固定 minimatch 10（受影响 <11.0.1）。实测只覆盖 minimatch 11 而保留 glob 11 会使 PWA 预缓存匹配为空（96→0 项）；改为 overrides 将 glob 11.1.0→14.0.4（上游配套 minimatch ^11.0.5，锁到 11.0.7），filelist 的 minimatch 5 不在受影响范围且保持不变。
- deepmerge（GHSA-gcqx-w48m-w2h4 / CVE-2026-93753）：上游 4.3.1 后无新版本、维护者关闭修复 PR。新增 `web/vendor/deepmerge`，按发布产物 dist/cjs.js 回移植 [PR #274](https://github.com/TehShrike/deepmerge/pull/274) 的 `__proto__` 守卫，版本标为本地补丁 4.3.2，经 package.json workspaces 链接替换依赖树中的 4.3.1；来源/许可/退役条件见 vendor README，knip 忽略该工作区。
- Go 工具链（GO-2026-6859）：PR 门禁在 Go 1.27.3 上命中 net/http 标准库漏洞，官方修复版本为 1.27.4；`server/go.mod` 最低工具链升至 1.27.4，SECURITY 与 ARCHITECTURE 同步，不关闭或忽略扫描。
- npm 两项均属开发/构建链，不增加应用运行时依赖，不改接口、UI、业务规则；Go 仅补丁版本提升，不扩展为依赖批量升级。
- 验证：npm ci 干净安装、SDK 生成、knip 0 孤儿、tsc/build、vitest 41 文件 391 项通过；修复后 dist/sw.js 与修复前干净 HEAD 构建逐字节一致；npm audit 0 漏洞；go1.27.4 下 go build/vet 通过，govulncheck v1.9.0 0 可达漏洞（另有 2 个未调用包、6 个未调用模块告警）。Playwright 浏览器用例未在本地运行；Dependabot 告警需推送后由 GitHub 重新扫描，未在本笔声称已关闭。

## fix(tools): PR #53 本地执行安全与 Recipe 失败一致性（2026-11-10 第七百二十四笔）

执行 AI：DeepSeek V4.1 Flash（主代理：审查修复/集成/文档；子代理 A/B 修复范围见 PR #53）

- P0 原语部分失败：工具与原语结果统一在 recipe 循环检查；`partial`/`failed` 写入 artifact（保留成功/失败项）后停止后续步骤，不再记为 ok。恢复只重跑非 ok 步骤，`media.transfer` 对已成功且内容一致的目标、`device.push` 对已推送且远端大小一致的条目按 `alreadyPresent` 跳过，只重试失败项；执行前被策略拒绝的步骤标 failed 而非不确定。
- P0 覆盖安全：`media.transfer` 在任何写入前用 `os.path.samefile`/`dev+ino` 拒绝源目标同路径、硬链接或同一底层文件（`overwrite=true` 不能绕过，避免先截断后读取）；覆盖改为同目录临时文件 + size/SHA-256 校验 + `os.replace`，失败保留旧目标并清理临时文件；无覆盖发布优先硬链接，不支持时退回排他占位 + 原子替换。新增 `safefile.py` 承载文件身份/临时文件/发布，不复制业务逻辑。
- P1 只读一致性：`media.probe` 仅在含 `frames` 时提升为 `local.files.write` 条件副作用；纯元数据/dHash 查询仍只读；只读模式关闭 probe/fingerprint/scan 的媒体缓存写入，避免“声明只读、实际写盘”。
- P1 Gate 范围：Gate 只授权其后的具体步骤（显式 `authorizes`，否则到下一道 gate 之前）；恢复时核对 `authorizedSteps`，范围漂移拒绝续跑；条件跳过的 gate 沿用此前已完成 gate 的授权以保持既有 recipe 流程；一次 `--yes` 仍只通过一个门禁。
- P1 ADB 拉取：`device.pull` 默认拒绝已有本地目标；先拉同目录临时文件、核对远端大小后安全发布；失败/链接目标/未授权根不破坏旧文件；仍强制显式 `QIMENG_ADB_SERIAL` 并拒绝默认模拟器。
- 可选：transfer 对 fileRef 源不再回显绝对路径（返回 `sourceFileRef`/`sourceName`/`targetName`）；`files.search` 仍无状态 cursor、每页有界重扫并排序，超过 20000 条目只提示收窄，未改为索引/缓存（记录为已知限制）。
- 版本：`platformVersion` 1.4.1、`rulepackVersion` 2026-11-10.4；`media.probe`/`media.transfer` 原语 1.1.0、`ADB_PRIMITIVE_VERSION` 1.1.0、`RECIPE_ENGINE_VERSION` 1.1.0；`author.discover` 1.0.1 增加 `local.files.write`。
- 验证：`python -X utf8 -m unittest discover -s tools -p "test_ai_*.py"` 288 项通过（新增 `test_ai_pr53_fixes.py` 22 项，覆盖部分失败/恢复、同文件/硬链接、安全覆盖、probe 权限、Gate 范围、模拟 ADB 拉取）；`check_docs` 0 错误、隐私检查通过、规则一致性 0 条。未接真实设备/NAS/真实媒体；普通路径检查与 `os.replace` 之间仍有极短竞态窗口，ffprobe/ffmpeg 读取换链窗口未消除。

## feat(tools): AI 接入层本地文件引用、执行权限与工具契约规范化（2026-11-10 第七百二十三笔）

执行 AI：DeepSeek V4.1 Flash（主代理：接口协调/集成/文档/验收；子代理 A：本地权限、fileRef、Recipe；子代理 B：注册表、按需上下文、规则、MCP）

- 本地执行域：新增 `QIMENG_AI_READ_ROOTS`/`QIMENG_AI_WRITE_ROOTS` 读写根分离（默认拒绝未授权目录，媒体根计入读根，工作根/`.test-temp/`/`build/` 始终可用）；写路径拒绝根以下符号链接/junction/reparse 与 `..` 逃逸，哈希/复制前后复核，默认不覆盖、不删源。未入库文件可在授权目录直接处理；已入库资产/作者/标签/业务关联仍只走 Go `/api/v1`。
- 逻辑存储与 fileRef：新增 `QIMENG_AI_STORAGES`、`fileref.py` 与 `files.storages`/`files.search`；只返回 storageId/相对路径/不透明引用（storageId+相对路径+size+mtime），不返回物理绝对路径；文件变化返回 `FILE_REF_STALE`，伪造/越界 `FILE_REF_INVALID`，storage 移除 `FILE_REF_UNAVAILABLE`。`media.probe`/`file.hash`/`media.transfer` 源/`research.media.probe.fileRefs` 可复用 fileRef，原 `path` 参数兼容。
- 原语统一契约：`PrimitiveSpec` 声明权限/只读/副作用/确认/超时；`execution.policy_denied_error` 对有副作用原语强制 `QIMENG_AI_READONLY`、`QIMENG_AI_DISABLED_TOOLS`（支持原语 ID）与 `QIMENG_AI_GRANTED_PERMISSIONS`，新增 `local.files.write`/`local.device`。recipe 恢复校验产物 bytes/SHA-256、running 副作用步骤返回 `RECIPE_STEP_UNCERTAIN`、工具/原语版本变化拒绝续跑；transfer 仅恢复上下文对相同内容幂等，`TARGET_EXISTS` 语义保持。
- 工具发现与规则：`files.*` 归 media 域；MCP 领域过滤始终保留 `platform.*` 与 `files.storages`，`tools/list`/`tools/call` 同源；`platform.rules` 支持有界点路径；catalog/context/describe 统一 `truncated` 标记，`platform.context` 优先加载 permissions/localFiles，再按需截断通用规则；工具状态拆分 registered/implemented/contract/runtime/locallyAuthorized/serverVerified；`rulepack.consistency_problems()` 自动检查规则引用、示例 Schema、playbook/recipe 权限覆盖与版本；`schema.py` 关键字与实际实现对齐并拦截未支持关键字。
- 修复 `research_kit` 目录工件与路径混用：`_directory_artifacts` 返回 `Path` 列表而不是已序列化字典，避免 `research.media.probe`/`research.avatar.fetch` 成功返回时 `TypeError`；新增 fileRef 成功探测回归。
- 版本/文档：`platformVersion`/`toolContractVersion` 1.4.0、`rulesVersion`/`rulepackVersion` 2026-11-10.3、48 个工具；`tools/ai_maintenance/README`、`docs/AI_PLATFORM_OPERATIONS`、`docs/AI_PLATFORM_TASKBOOK` §1.4/§4.4/§11、`docs/SECURITY`、ADR-0056 补充、HANDOVER/CAPABILITY_MAP 同批更新。
- 验证：`python -X utf8 -m unittest discover -s tools -p "test_ai_*.py"` 266 项通过（A 39 项、B 24 项、主代理跨模块 6 项）；`python tools/check_docs.py` 0 错误；`consistency_problems` 0 条。隔离合成测量（60 文件/3 层/真实 1 秒 mp4）：路径式 5 次调用/1799 字符/2 次绝对路径暴露 vs fileRef 3 次/1447 字符/0 次，两次流程均定位正确且 `media.probe` 成功；重复 probe+hash 载荷 508→546 字符（fileRef 字符串比短路径长），收益在调用次数、路径隐藏与复用，不宣称固定 token 百分比。
- 限制：未安装、未接真实 AI 客户端/MCP 客户端、未对真实媒体/8420/NAS/真机执行；stateless cursor 在 20000 条目扫描上限处只能提示收窄而不能翻完；ffprobe/ffmpeg 外部进程读取仍有检查后换链窗口；fileRef 是配置内自描述引用而非签名令牌。

## fix(tools): Windows 启动前预检 winnat 保留端口（2026-11-10 第七百二十二笔）

执行 AI：DeepSeek V4.1 Flash（子代理：Windows 启动端口预检）

- 新增 `tools/ensure-listen-port.ps1`（PowerShell 7.1+，无 5.1 回退）：启动前检查已有 IPv4/IPv6 监听与 `0.0.0.0` 绑定，识别 WSAEACCES 和 `netsh` 保留段；仅在确认无 WSL/Docker/Hyper-V 负载时临时停止 `winnat`，有负载时只打印手动命令，绝不结束进程。
- `_server-common.cmd` 三种启动模式在拉起新服务前调用预检（使用 `pwsh`，缺失时明确报错并停止）；设置 `QIMENG_LISTEN` 时保持用户值，预检按其中端口检查。启动器回归夹具同步复制预检脚本；新增合成 `netsh` 解析测试并接入 Windows CI。
- 文档：`server/README.md` 新增故障排查（保留段、`winnat`、退出码、`QIMENG_LISTEN`），`deploy/README.md`/`tools/README.md` 补入口。验证：真实 8420 占用识别（exit 3）、空闲 18420（exit 0）、合成保留段解析（pwsh 7.6.9）；未在活跃 WSL/Docker 环境验证自动停服分支。

## feat(tools): AI 工具平台 1.1.0：43 工具、执行器/设备/研究/回收站能力（2026-11-08 第七百二十一笔）

执行 AI：DeepSeek V4.1 Flash（主代理：合并/Go 权限/执行器/设备核验/集成；子代理：AI 工具平台、Android、文档）

- 工具注册表 29→43：新增 `maintenance.claim/heartbeat/step.record/artifact.record/complete`、`research.image.pipeline/search`、`research.author.probe/media.probe/avatar.fetch`、`trash.list/restore`、`asset.trash`、`asset.tags.replace`；`backup.export` 与 `device.apply.prepare/submit/status` 由 planned 转 supported。`platformVersion`/`toolContractVersion` 升 1.1.0，`rulesVersion`/`rulepackVersion` 升 `2026-11-08.2`。
- 错误目录新增 `PERMISSION_DENIED`/`TOOL_DEPRECATED`/`FORBIDDEN_SCOPE`/`LEASE_LOST`；工具权限与 Go scope 对齐（asset.write/asset.upload/asset.delete/tag.write/source.write/library.write/trash.restore/maintenance.execute），执行器工具以 `leaseToken` 作为能力凭据，只在 claim 结果出现。
- 文档：`tools/ai_maintenance/README`、`rules.json`、`docs/AI_PLATFORM_OPERATIONS`、`docs/AI_PLATFORM_API_GAPS` 与 HANDOVER §10、CAPABILITY_MAP 同批。验证：Python 164 项通过；未接真实 AI 客户端、未安装、未对真实库执行写入。

## fix(app): 设备任务全量翻页与本机模式设备令牌自助生成（2026-11-08 第七百二十笔）

执行 AI：DeepSeek V4.1 Flash（主代理：合并/Go 权限/执行器/设备核验/集成；子代理：AI 工具平台、Android、文档）

- 领取/待办列表改为沿 `nextCursor` 读到底（100 条/页，20 页硬上限 2000），修复只读第一页导致第 51 条之后任务永远轮不到；本地/远端共用同一 runner。
- 本机单机模式新增「生成本机设备令牌」：用内嵌实例管理员会话先 `GET /ai-clients` 复用/轮换，必要时创建 `android-local-<device>`（device.apply + deviceIds 绑定），明文 token 只写设置存储，不回填 UI/日志/state；远端模式不提供该入口。
- 设置页新增只读「最近设备任务」卡（20 条，设备令牌），不参与领取/应用；README 同步边界。
- 验证：`:core:data` device/token 测试 50 项通过，`:feature:manage`/`:app` `compileDebugKotlin` + `hiltJavaCompileDebug` 成功。未安装、未真机/模拟器验证；Doze/FGS/SAF 仍未验。

# CHANGELOG - 变更历史

本文件只保留最近 30 笔；更早条目按 [历史索引](history/INDEX.md) 查询。历史条目正文及署名不改写，当前状态看 HANDOVER/能力地图与现行规范。

## AI 署名约定（沿用旧项目 QimengMedia 惯例）

- 每个变更条目标注实际执行该改动的 AI 模型完整名称与变体（如 GPT-6.1 Sol），以会话元数据或用户明确确认为据；Codex 仅作工具/客户端说明，不能代替模型名，具体版本也不能简写成模型系列。无法确认时注明未知，禁止猜测。
- 署名补全（2026-10-26，用户明确确认）：2026-10-20～26第五百四十八至第五百七十四笔、第五百八十九至第六百二十五笔原标未知，共64笔，补为GPT-6.1 Sol；原主代理/复核/GLM-5.3原实现分工及工具标记保留。该依据是用户本轮确认，不伪称已从运行时独立读取；本会话后续交付在此确认范围内沿用。
- 每个条目单独署名；多 AI 协作时各条目自行署名。
- 子代理执行的工作标注"（执行子代理）"，主对话直接完成的标注"（主代理）"。
- 署名自查（2026-09-05 补）：每条变更由执行会话先确认自身实际运行模型的真实名称再署名（GLM-5.3 与 GLM-5.3-Flash 是两个不同模型名），禁止沿用上一会话或上一条目的署名行；历史条目真实署名不动。
- 署名补全（2026-10-23，用户明确确认）：2026-10-22 第五百七十五至第五百八十四笔原标未知，补为 GPT-6.1 Sol；各笔执行分工和历史验证边界不变。
- 署名更正（2026-10-20，用户明确确认）：2026-10-19～20 的第五百三十八至第五百四十五笔原误署 GPT-6 或仅署 Codex，统一更正为 GPT-6.1 Sol；保留各条主代理/执行子代理及复核分工。
