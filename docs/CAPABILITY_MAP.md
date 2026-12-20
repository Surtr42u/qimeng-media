# CAPABILITY_MAP - 能力与缺口

> 新功能提案先查本表和相关 ADR。每域只维护能力状态/缺口，机制详情链接专题；装机来源、门禁与当前事项见 [HANDOVER](HANDOVER.md)。维护日期：2026-12-19。

## 状态口径

**已有**表示已交付能力，不代表所有异常、硬件或迁移路径均已验收；**部分已有**区分可用基座与待完善项；**规划中**写触发条件，不承诺日期；**明确不做**须有决策依据。禁止把源码合入当已装机，也禁止把设计当实现。

现用形态为单中心 Go 服务端（PC 原生 / 未来 NAS）+ 纯客户端（arm64 Android 轻量 APK / Web / Tauri 2 桌面壳）；原 Android 内嵌服务端、`deviceapply`、`portablebackup`、`localsync`/`syncchannel` 与重型 `maintenance` 异步队列均已随 Phase 1 / Phase 5 退役（归档见 [REFACTOR-PHASE-1-5](history/REFACTOR-PHASE-1-5.md)，历史迁移 `0001`–`0029` 与个人数据完整保留）。**Phase 1–7**（含 Phase 6 [PR #83](https://github.com/Surtr42u/qimeng-media/pull/83)、安全修复 [PR #85](https://github.com/Surtr42u/qimeng-media/pull/85)、Phase 6.5 [PR #86](https://github.com/Surtr42u/qimeng-media/pull/86)、Phase 7 [PR #87](https://github.com/Surtr42u/qimeng-media/pull/87) `master@a3c7c1ac`）已合入主干并装机 8420 PC；[PR #88](https://github.com/Surtr42u/qimeng-media/pull/88)（`master@3bf7fd6d`）、**PR #89**（`master@a72ff788`，整合 `OBS-3`/`OBS-4`/`OBS-5`、Go 媒体完整性硬门禁 `409 SOURCE_BUSY` / `422 INCOMPLETE_MEDIA`、MCP 自愈优化与双端标签多选池排序对齐）与 **PR #90**（`master@bbc0eb50`，Android 视频起播/缩略图缓存/无遮挡原图直出与 10 MB 管线调优）均已合入 `master`（按 [REFACTOR_RUNBOOK](REFACTOR_RUNBOOK.md) 登记），待补回云端 CI Run URL 并完成 PC/真机装机验收。

## 能力域

| 能力域 | 已有能力与权威专题 | 真缺口 / 触发条件 | 状态 |
|---|---|---|---|
| 媒体库 | 注册、全量/增量扫描、监听、目录/回收站、SHA-256 指纹与 `bgbudget` 限速补算、`file_intents` 崩溃恢复与双 `os.Root`/Windows 大小写改名、扫描搬家哈希保身份、同 `library.kind` 重复体检合并（[ADR-0059](adr/0059-同指纹重复合并与浏览事件归并例外.md)）、库级 `allowed_media_types` 魔数拦截与 `sequence-gaps`/`batch-organize`；Phase 6（PR #83 → `master@b8a8f9fb`）交付 Migration `0029` dHash/pHash 补算、`GET /api/v1/duplicates/similar`、Web 相似图标签页与 MCP `duplicate.manage(action="similar")` 只读审阅；Phase 6.5（PR #86 → `master@e507b707`）交付目录树/作者/媒体库全链路文件名自然排序与 `scanner` 温和接入 `bgbudget`；[文件规则](domain/files.md) | Phase 6 / 6.5 已随 `master@a3c7c1ac` 装机 8420 PC，**真机 `NX721J` / 桌面 / NAS 待验收**；虚拟合集/多库切换按需 | 已有（Phase 6/6.5 已装 8420 PC；真机/桌面/NAS 待验） |
| 检索/筛选 | FTS5、出处/角色/作者维度、`searchtoken.Match` 尾数分词兼容、Android `TextFieldValue` 搜索框、显式出处/角色真相（`source_origin`/`asset_characters.source_name`）、双端跨出处同名角色消歧胶囊与 Web 收藏四维筛选；Phase 6.5（PR #86 → `master@e507b707`）交付 PC/Web 搜索页（`SEARCH_PATH`）叠加保态、URL 同步分区/类型与详情上一件/下一件（含 `CollectionPage` 筛选保态与 `RanksPage` 批次翻图）及纯 Go `natsort` + SQLite `qimeng_natural_sort_key` 全链路「文件名」自然排序（`sort=name`）；[筛选](domain/filtering.md)、[匹配](domain/matching.md) | 检索高亮（明确不做）；单数字词偏宽；Phase 6.5 搜索保态与自然序已随 `master@a3c7c1ac` 装机 8420 PC，**真机 `NX721J` 待验收** | 已有（Phase 6.5 已装 8420 PC；真机待验） |
| 作品编号与组图命名 | 「`作品名 作品编号 (页码)`」纯函数解析（`workname.go`）、`name-suggestions` 建议下一作品编号、AI 组图规划/并发锁/回读；[文件规则](domain/files.md)、[AI 平台契约](AI_PLATFORM_TASKBOOK.md) | 真实大规模批量整理现场验收；服务端无独立作品表（影视/剧集需求触发时再设计） | 源码与合成测试交付 |
| 缩略图 | 策略 `v5` 单档 `1024px` WebP 85（缺 libwebp 降级 JPEG）、4 KiB 容器魔数探测、`warmup_concurrency=2` + `bgbudget` P1 让路、`os.Root` 1h 孤儿对账清理、过渡期 `sm/md/lg` 统一映射；Phase 6.5（PR #86 → `master@e507b707`）交付 `media.go` 缩略图命中单次读盘算强 ETag（保留 `ADR-0040` 原件复核）、Web `pointerdown` 预取/邻图 `img.decode()` 预载与原图 `v=content_version`（保留 `ADR-0027` 短 TTL）；[缩略图](domain/thumbnails.md) | Phase 2b 协议移除 `size`/`thumbUrlMd` 留待双端稳定后执行；Phase 6.5 热路径优化已随 `master@a3c7c1ac` 装机 8420 PC，**真机 `NX721J` 待验收** | 已有（Phase 6.5 优化已装 8420 PC；真机待验） |
| 桌面播放 | Tauri 2 WebView2 + ArtPlayer（共享 Web UI）、图片↔视频统一窗口全屏（方案 A）、保存前匿名探活 `/api/v1/instance`、完整 origin 守卫与切服关子窗；Phase 7 收口新增手动云端出包流水线 `.github/workflows/build-desktop.yml`（`windows-latest`，`cargo test --locked` 阻断门禁后出 `desktop-windows-x64` 候选包）；[桌面说明](../desktop/README.md) | 无自动更新器（自用接受）；libmpv 已废弃；Windows 桌面壳**尚未安装新包实跑验收** | 已有（含手动云端出包流水线；桌面壳待装机验收） |
| 局域网连接 | Android 最近 5 地址记忆、IPv4 UDP 发现、匿名 `/api/v1/instance` 与 LAN ↔ Tailscale 主/备无感自动切换（严禁 UDP 切登录态）；[Android 说明](../android/README.md#登录与局域网连接) | IPv6-only/容器 bridge 走手填；蜂窝↔Wi-Fi Tailscale 实网切网与 NAS 另验 | 已有（已装机）；实网切网待验收 |
| 外网访问 | 隧道访问架构已决策；见 [SECURITY](SECURITY.md) | Tailscale 实际启用待远程需求 | 设计已定；启用规划中 |
| 多用户 | 表结构预留，当前单用户 | 多用户运行时能力（用户需求触发） | 规划中 |
| 库文件快照与本地恢复 | 在线 `VACUUM INTO` 原子热备（`.tmp` → `integrity_check` → `.sha256` → 原子转正）+ 定时轮转 + 离线恢复 CLI `restore-snapshot`（`--dry-run`/`--remap-root`）；[备份 API](api/backup.md)、[恢复指南](RESTORE.md) | 离线实机恢复演练、异地备份与未来 NAS 恢复待验收；原 `qimeng-backup` 跨端迁移已随 Phase 1 退役（见 [迁移口径](domain/migration.md)） | 已有（已装 PC）；实机恢复演练待验 |
| 统计/推荐 | 事件流、物化趋势、周期排行榜、浏览回顾、10 维可调推荐；[统计](domain/statistics.md)、[推荐](domain/recommendation.md) | 真实大库与未来 NAS 硬件复测；作者/出处去重与时间衰减/负反馈未实现 | 已有 |
| Android | 纯客户端浏览/播放/上传/整理、离线事件队列、Media3 外挂字幕、角色消歧与双池盘缓存隔离（`image_cache_nas` ≤10GB + `image_cache_original_nas` OFF/512MB–4GB）；Phase 6.5（PR #86 → `master@e507b707`，含双端 `OBS-1`）与 PR #88（`master@3bf7fd6d`）已合入；PR #89（已合入 `master@a72ff788`）补齐 `OBS-3` 异步持久化诊断/崩溃同步落盘/`generation` 门控 ANR Watchdog/单调退避及筛选面板标签拼音+数字自然序（`orderTagsByName`）；PR #90（已合入 `master@bbc0eb50`）修复 `AdaptiveVideoLoadControl` 委托闪退、已缓存缩略图滑动变灰重解、移除 `OriginalLoadingOverlay` 加载圈（保持干净舞台底色→1:1 原图直出，无缩略图垫底）并调优 10 MB 原图管线（256 KiB 流读/`memoryCacheKey(stableKey)`/`HARDWARE_BITMAP` 跳过冗余头探测/瓦片并行建索引与解底图/`DetailPreloadPolicy` 16/64 MiB）；[Android 说明](../android/README.md) | Phase 6.5/`OBS-1`/PR #88–#90 尚待补回 PR #89/#90 CI 凭证并发新 APK 装机真机 `NX721J` 实测验收；`OBS-2` 视频卡死现场取证待续 | 已有（Phase 5 已装真机；Phase 6.5/PR #88–#90 已合入 `master` 待发新 APK 回归） |
| 上传/本机入库/整理 | 直传、双端分片续传、SAF/归档上传、`POST /libraries/{id}/ingest-local(/batch)`（同盘按大小预检毫秒 `rename`、魔数拦截）、三通道 `duplicatePolicy` 与乐观锁无损替换；PR #89（已合入 `master@a72ff788`）落地防写入中抢跑（临时后缀/近 2s 修改 250ms 复核，`409 SOURCE_BUSY`）与纯 Go 容器完整性校验 + `ffprobe` 兜底（截断/空件 `422 INCOMPLETE_MEDIA`）；[文件 API](api/files.md)、[SECURITY](SECURITY.md) | 真实大文件/局域网挂载实测、PR #89 补 CI 凭证与装机验收及双端 `ingest-local` UI 未做；原 `localsync` 轮询同步已随 Phase 1 退役 | 已有（完整性硬门禁随 PR #89 已合入 `master`，待补验装机） |
| 标签/收藏/点赞/时间轴 | 各端管理与事件联动；PR #89（已合入 `master@a72ff788`）将双端筛选面板与详情标签管理弹窗候选池统一为中文拼音 + 数字自然序（`orderTagsByName` / `sortTagsByName`，详情已挂标签保持关联时间倒序）；[行为规则](domain/engagement.md)、[交互规范](GUIDE_UI.md) | 标签维持明文语义（[ADR-0052](adr/0052-外部AI维护需求修订.md) 取消标签加密/AI 标签维护） | 已有；加密明确不做 |
| 作者/词表 | TXT/COS 双体系、词表维护/并集合并、附属公开档案与候选审核、认证头像代理与离线头像缓存写入 `PUT .../profile/avatar`；[作者](domain/authors.md) | 真实身份资料审核与 AI 大规模清理现场验收；COS 作者由目录派生，不支持手工改名/删除 | 已有（已装机） |
| 外挂字幕 | 服务端解析「`5  字幕`」sidecar（ass/ssa/srt/vtt 原样，sub/sbv/lrc/smi 转 WebVTT，编码自动归一 UTF-8，随包字体见 [FONTS](FONTS.md)）；Web/桌面 assjs + 常驻播控面板；Android Media3 挂轨与首帧隐藏防放大；[浏览 API](api/browse.md) | ASS 高级矢量/卡拉 OK 不完整；Android SSA 视图级字体限制；Big5/Shift-JIS 在 GB18030 后尽力探测；字幕增删不触发扫描；Android 首帧修复待真机复验 | 已有；Android 真机走查待做 |
| 监控/探针 | 内置仪表盘、`/metrics`、`/readyz` 与 `hashBackfill` 进度；Phase 6（PR #83 → `master@b8a8f9fb`）交付 `phashBackfill` API 与 Web 仪表盘卡；PR #89（已合入 `master@a72ff788`）落地 `OBS-3` 客户端持久化日志留存（`POST/GET /api/v1/client-logs`）与 `OBS-4` 服务端结构化 JSON 轮转落盘（`applog.RotatingStore`）+ `GET /api/v1/system/{logs,diagnostics}` 及 `SystemStatus.runtime` 内核诊断；[监控](OBSERVABILITY.md) | PR #89 已合入 `master`，待补 CI 凭证与装机验收；Grafana 长期曲线后置 | 已有（`OBS-3/4` 随 PR #89 已合入 `master`，待补验装机） |
| 部署与新库类型 | `deploy/` Docker/compose（`amd64` 虚拟机彩排通过）、`normal`/`cos` 库 kind 分派基座（ADR-0012）、Linux/NAS `tcp_slow_start_after_idle = 0` 调优说明（PR #86 → `master@e507b707`）；Phase 7 收口新增手动云端出包流水线 `.github/workflows/build-nas.yml`（`nas-linux-amd64` / `nas-linux-arm64` 候选包，含 `web-dist/`、`deploy/` 与 `release-manifest.json`）；[deploy/README](../deploy/README.md) | 当前无 NAS 硬件，候选包与非 root/降权、`arm64` 及掉电均**尚未在目标 NAS 硬件实机验收** | 基座已有（含手动云端出包流水线）；目标 NAS 设备待验 |
| 外部 AI 接入平台 | `tools/ai_maintenance/`（`3.0.0 / 4.0.0 / 2026-12-14.1`，**19 工具** + **11 场景 `guide(scene)`**、一步直执行 + `dryRun` / 3 高危 `confirm=true`、原生 `twitter.archive`、离线头像写入、`QIMENG_*` 脱敏、`research.work`/`artifactRef`/`admin task`/`package.py`）；Phase 6（PR #83）扩展 `duplicate.manage(action="similar")`；PR #89（已合入 `master@a72ff788`）补齐 `health.check` 诊断与日志查询、`files.browse` `likelyIncomplete`、`asset.ingest` 未完成拦截及含 `CONFLICT` 在内的 `nextAction` 自愈引导；[平台手册](../tools/ai_maintenance/README.md)、[ADR-0056](adr/0056-独立AI接入平台架构.md) | PR #89 待补验/装机；真实新模型盲测、NAS 执行器、远程 Streamable HTTP MCP 待验收 | 已有（19 工具，规则包 `2026-12-14.1` 随 PR #89 已合入 `master`，待补验） |
| Go AI 客户端凭据与细粒度权限 | `ai_clients`/`ai_audit`、独立 token + method/path scope 强制、未映射写默认 403、按客户端令牌桶限流（600/分）、`qimeng ai-client` CLI 与管理员 HTTP 管理端点、退役 scope 平滑剥离；PR #89（已合入 `master@a72ff788`）落地 `OBS-5` `qimeng ai-client clean-retired-scopes` / `POST /api/v1/ai-clients/clean-retired-scopes` 幂等清理存量退役 scope；[ADR-0057](adr/0057-AI客户端凭据与细粒度权限模型.md)、[SECURITY](SECURITY.md) | Web 管理 UI、动作级确认 token、多实例共享限流；PR #89 尚待补验装机与真库清理执行 | 已有（`OBS-5` 随 PR #89 已合入 `master`，待补验装机） |
| 研究/核验 API | 服务端 provider 网关（7 站矩阵）与 Lens sidecar 代理（默认关闭），Phase 1 补齐显式代理出口 `research.provider_proxy`（规避 TUN fake-IP、强校验 fail-closed）；[研究 API](api/research.md)、[ADR-0053](adr/0053-研究流水线API集成.md) | 真实 FlClash 代理现场验收待做；第三方改版与 Lens 弱线索属预期边界 | 已有（已装 PC）；真代理待验 |
| 扩展与视频画质 | OpenAPI/三端 SDK 作外部契约；HTML5/Media3 原片播放 | 无通用插件运行时/市场；视频超分/HDR/插帧已暂缓（2026-10-22 决定不做） | 基座已有 / 暂缓 |
| 已退役模块（留档） | 原 `deviceapply`（Phase 1，[device API](api/device.md)）、`maintenance` 异步队列（Phase 5，[maintenance API](api/maintenance.md)）、`portablebackup`/`localsync`/Android 内嵌后端均已移除；遗留 Android WorkManager 孤儿任务已随 Phase 6.5（PR #86 → `master@e507b707`）清理（待装机真机生效） | 历史迁移 `0023`/`0024`/`0026` 与个人数据按 ADR-0011 保留不动 | 已退役（历史表保留） |

## 可靠性与工程待办

| 范围 | 当前结论 | 仍需处理 |
|---|---|---|
| 扫描/恢复/灾备 | ADR-0039/0040 自动化通过；静态链接拒绝、`file_intents` 恢复与原子热备 `.sha256` 已交付 | 未来 NAS 卷权限/掉电与 `restore-snapshot` 实机恢复验收；外部换链属 SECURITY 接受边界；释放原件前须确认独立副本（[RESTORE](RESTORE.md)） |
| 缩略图/预取与调度 | `v5` 单档 `1024px`、孤儿对账与 Android 双池盘缓存已装机；2026-12-11 双频实测暴露的 12 条根因及 `OBS-1` 已随 Phase 6.5（PR #86 → `master@e507b707`）合入并通过云端 17/17 门禁 | Phase 6.5 已随 `master@a3c7c1ac` 装机 8420 PC；**真机 `NX721J` 待回归验收**（PR #90 已合入 `master@bbc0eb50` 进一步修复缓存缩略图变灰与原图直出性能，待发包回归）；相同 `size/mtime` 外部改写属检测边界 |
| 鉴权/供应链 | 多会话/单会话登出、Dependabot 与安全门禁已有；PR #85（`master@3b4daaf9`）升级 Go `1.27.5` / `x/net v0.64.0` / `serde_json 1.0.157` 取得 `security.yml` 7/7 全绿（见 [SECURITY](SECURITY.md#依赖与供应链)） | 远程吊销端点、DB/WAL/快照 `0600` 加固；安全更新尚未装机；每次新 PR 与出包独立核验漏洞告警 |
| 服务端查询与算法性能 | 作者预聚合、列表先定页、热榜窗口聚合、推荐共享冷算/LRU、作品名联想按空格边界查表、排行堆选择（ADR-0042～0046） | 复杂筛选/深页在未来 NAS 与真实大库复测；历史优化任务与 R01–R07 候选见归档 [OPTIMIZATION_TASKBOOK_20261025](history/OPTIMIZATION_TASKBOOK_20261025.md) |

## 明确不做

| 项目 | 依据 |
|---|---|
| 公网裸端口映射 / 自管 HTTPS 直连 | ADR-0006，只走隧道 |
| 实时转码、查看时按需缩放原件 | ADR-0002 与用户查看原件要求；远程按需转码档位仅为 [PROJECT_PLAN](PROJECT_PLAN.md) 储备 |
| 原生 AI 识别引擎 / 人脸聚类、iOS、公网多租户 SaaS | ADR-0002 与产品定位；外部 AI 维护按 ADR-0056 走独立工具层 |
| 跨端 UI 框架（Flutter / RN / Compose Multiplatform） | ADR-0008 |
| 旧 UI 协议扩展组（原台账 #29～#34 及 #21） | 用户 2026-09-20 放弃全量旧交互复刻；已独立交付端点不因此退役 |

## 维护

只改受影响域；功能、实现状态、自动化验证、设备验收分开表述。缺口销项直接更新本表，过程进 [CHANGELOG](CHANGELOG.md)；不在文件头累积更新流水账。
