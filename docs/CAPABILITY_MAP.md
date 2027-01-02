# CAPABILITY_MAP - 能力与缺口

> 新功能提案先查本表和相关 ADR。每域只维护能力状态/缺口，机制详情链接专题；装机来源、门禁与当前事项见 [HANDOVER](HANDOVER.md)，双域标签与推荐 v2 架构已结项归档见 [NEXT_PHASE_TASKBOOK-ARCHIVE-20261226](history/NEXT_PHASE_TASKBOOK-ARCHIVE-20261226.md)。维护日期：2026-12-26。

## 状态口径

**已有**表示已交付能力，不代表所有异常、硬件或迁移路径均已验收；**部分已有**区分可用基座与待完善项；**规划中**写触发条件，不承诺日期；**明确不做**须有决策依据。禁止把源码合入当已装机，也禁止把设计当实现。

现用形态为单中心 Go 服务端（PC 原生 / 未来 NAS）+ 纯客户端（arm64 Android 轻量 APK / Web / Tauri 2 桌面壳）；原 Android 内嵌服务端、`deviceapply`、`portablebackup`、`localsync`/`syncchannel` 与重型 `maintenance` 异步队列均已随 Phase 1 / Phase 5 退役（历史迁移 `0001`–`0033` 与个人数据完整保留）。主干已依次合入 `PR #104`–`#108` 与 Migration `0032`（`master@32fb61ae` 装机基线）；当前分支 `perf/nas-full-stack-optimization` 已在源码落地全栈 NAS 性能优化（SQLite 只读 WAL 池 + Migration `0033` + FTS5 预筛 + 单遍 `ffmpeg` + `sendfile(2)` ETag LRU + 扫描微批次/HDD 休眠/`QIMENG_TRASH_DIR` + `h2c`/内置 `-healthcheck`/嵌入 `time/tzdata` + Web/Desktop/Android/MCP/CI 全面调优与 `build-nas.yml` 可选 GHCR 推送），**尚待回收云端 `codegen.yml`（`store/db/*.sql.go`）、完成 `ci.yml`/`security.yml`/`docs.yml` 全绿与目标 NAS 硬件实机验收**；具体装机产物与验证边界见 [HANDOVER](HANDOVER.md)。

## 能力域

| 能力域 | 已有能力与权威专题 | 真缺口 / 触发条件 | 状态 |
|---|---|---|---|
| 媒体库 | 注册、全量/增量扫描（64 条/250ms 微批次提交、`poll_interval=off|0` HDD 休眠、`ENOSPC` 30m 退避）、监听、目录/独立回收站（`QIMENG_TRASH_DIR`、O(1) 子树查找/O(N) 巡检）、SHA-256 指纹与 `bgbudget` 限速补算（4,096 条失败隔离）、`file_intents` 崩溃恢复与双 `os.Root`/Windows 大小写改名、扫描搬家哈希保身份、同 `library.kind` 重复体检合并（[ADR-0059](adr/0059-同指纹重复合并与浏览事件归并例外.md)）、库级 `allowed_media_types` 魔数拦截与 `sequence-gaps`/`batch-organize`；Migration `0029` dHash/pHash 补算与相似图聚类缓存（8 条/60s）、Migration `0030` `duplicate_ignores`、Migration `0033` 覆盖索引 `idx_assets_content_sha256_cover` 单遍查重与 `subtitle.DirCache`；[文件规则](domain/files.md) | PC 现网停留在 `32fb61ae` 基线，`perf/nas-full-stack-optimization` 源码待云端 `codegen.yml` + CI 通过后按需出包装机；日常回归与未来 NAS 硬件待验；虚拟合集/多库切换按需 | 已有（新优化源码待云端验收） |
| 检索/筛选 | FTS5（`search.BuildFTSMatch` ≥3 字符 `MATCH` 预筛 + `qimeng_search_token` 精确复核，跨 `video`/`image` 标签同时命中且含隐标签）、sargable 年份/目录前缀边界、子树展开 `tagIds`/`tagMode`、`facets` 64 条 LRU+弱 `ETag`/`304`、`suggestions` 45s TTL+`errgroup` 六池并行、6 维搜索补全、出处/角色/作者维度、`searchtoken.Match` 尾数分词、角色消歧、Web 顶部两行轻玻璃筛选与收藏四维筛选、Android 一屏化紧凑筛选弹层、搜索/重复叠加保态、Web `goNeighbor` `replace: true` / `UpNextList` 乒乓折叠 / 删后走 `performAppBack`（`T-07`）、全链路 `natsort`；[筛选](domain/filtering.md)、[匹配](domain/matching.md) | 检索高亮（明确不做）；本批优化待云端 `codegen.yml` + CI；日常大库体验与未来 NAS 验收按需 | 已有（新优化源码待云端验收） |
| 作品编号与组图命名 | 「`作品名 作品编号 (页码)`」纯函数解析（`workname.go`）、`name-suggestions` 建议下一作品编号、AI 组图规划/并发锁/回读；[文件规则](domain/files.md)、[AI 平台契约](AI_PLATFORM_TASKBOOK.md) | 真实大规模批量整理现场验收；服务端无独立作品表（影视/剧集需求触发时再设计） | 源码与合成测试交付 |
| 缩略图 | 策略 `v5` 单档 `1024px` WebP 85（缺 libwebp 降级 JPEG）、单遍 `ffmpeg`（`-filter_complex split=2`、`-an -sn -dn`、`-max_pixels 100000000`、可选 `VA-API` 自动回落 CPU）、4 KiB 容器魔数探测、`warmup_concurrency=2` + `bgbudget` P1 让路 + 4,096 条失败隔离、`os.Root` 1h 孤儿对账（无变更跳过空扫）；`etag_cache.go` 16,384 条强 ETag LRU（命中走 `sendfile(2)` 零拷贝与 `304`）及 `/media/orig` 强 `ETag`（保留 `ADR-0040` 复核与 `ADR-0027` 短 TTL）；[缩略图](domain/thumbnails.md) | `perf/nas-full-stack-optimization` 单遍 `ffmpeg` 与 ETag LRU 待云端 CI（真实 FFmpeg 集成测）通过后按需重装 | 已有（新优化源码待云端验收） |
| 桌面播放 | Tauri 2 WebView2 + ArtPlayer（共享 Web UI）、图片↔视频统一窗口全屏（方案 A）、Web LIFO 弹层关闭栈与统一返回、桌面壳鼠标侧键/`Alt+←/→`、`--server-url` 端口跟随及并发追端口与多端点回退（`3200ms` 总预算、`150ms` UDP 早退、共享 `reqwest::Client`、`#111216` 底色、`diag.rs` 2 MiB 轮转）、保存前匿名探活 `/api/v1/instance`、完整 origin 守卫与切服关子窗；手动云端出包流水线 `.github/workflows/build-desktop.yml`；[桌面说明](../desktop/README.md) | 无自动更新器（自用接受）；本批桌面端待 `build-desktop.yml` 验证重装 | 已有（新优化源码待云端验收） |
| 局域网连接 | Android 同 `instanceId` 多端点自适应池（`lan`/`tailscale`/`tunnel`/`custom`）、最近 5 地址记忆、Wi-Fi 断联按并发备选端口 `8420/18420/28420/38420`→其他 LAN→UDP `18421`（200ms 早退）→远程端（`700ms` 优先窗后错峰）自愈、蜂窝直连远程与匿名 `/api/v1/instance` 强校验（`T-08`）；[Android 说明](../android/README.md#登录与局域网连接) | 蜂窝↔Wi-Fi 实网切网与未来 NAS 验收另验 | 已有（已装机；实网切网待验） |
| 外网访问 | 隧道访问架构已决策；见 [SECURITY](SECURITY.md) | Tailscale 实际启用待远程需求 | 设计已定；启用规划中 |
| 多用户 | 表结构预留，当前单用户 | 多用户运行时能力（用户需求触发） | 规划中 |
| 库文件快照与本地恢复 | 在线 `VACUUM INTO` 原子热备（`.tmp` → `integrity_check` → `.sha256` → 原子转正）+ 定时轮转 + 离线恢复 CLI `restore-snapshot`（`--dry-run`/`--remap-root`）；[备份 API](api/backup.md)、[恢复指南](RESTORE.md) | 离线实机恢复演练、异地备份与未来 NAS 恢复待验收；原 `qimeng-backup` 跨端迁移已随 Phase 1 退役（见 [迁移口径](domain/migration.md)） | 已有（已装 PC）；实机恢复演练待验 |
| 统计/推荐 | 事件流、物化趋势、周期排行榜、浏览回顾、全维度库健康（单遍 `SummarizeAssetInventory`）与互动/入库增长总览（15s 缓存）、常看标签按 `tagId`+`scope` 聚合；**动态自适应推荐算法 v2 + 3 模式 + COS 100% 物理隔离**（[ADR-0060](adr/0060-双域内置层级标签与动态自适应推荐.md)）、`DailyShownWriter` 异步合并落盘（50ms/4,096 键）与 `recommendPrefs` 30s 缓存；[统计](domain/statistics.md)、[推荐](domain/recommendation.md) | 本批优化待云端 `codegen.yml` + CI 通过；真实大库长期运行与未来 NAS 性能按需复测 | 已有（新优化源码待云端验收） |
| Android | 纯客户端浏览/播放/上传/整理、Obsidian Clean 中性配色与平滑转场、紧凑筛选弹层、统计主页独立库健康卡与静默返回刷新、离线事件队列（首 `RETRY` 短路 + 批删）、Media3 外挂字幕、角色消歧与双池盘缓存隔离（异步 IO 预热免主线程阻塞）、自适应四级抢占调度（`P0`–`P3` + 未计费网严格门控）、1:1 无遮挡原图直出与居中锁定、Startup Profile DEX 排布、`localeFilters` 裁剪、后台相册/收藏/历史/作者分组 + Compose `LazyLayoutCacheWindow`、共享 `AuthorAvatarCache` 流式直读、单实例视频复用池与 `ScrubbingMode`/`DefaultPreloadManager`、搜索直焦与自动诊断包上报；[Android 说明](../android/README.md) | `versionCode=42`（`master@303e6b45`）已真机安装；`32fb61ae` 与本批 `perf/nas-full-stack-optimization` 待云端 CI/`build-apk.yml` 验证出包后插线复验；实网切网按需验证 | 已有（新优化源码待云端验收） |
| 上传/本机入库/整理 | 直传、双端分片续传、SAF/归档上传、`POST /libraries/{id}/ingest-local(/batch)`（同盘按大小预检毫秒 `rename`、魔数拦截）、三通道 `duplicatePolicy` 与乐观锁无损替换；防写入中抢跑（`409 SOURCE_BUSY`）、纯 Go 容器完整性校验（`422 INCOMPLETE_MEDIA`）与 `ffprobe` 15s+短重试探测超时独立区分（`503 VIDEO_PROBE_TIMEOUT`，`BL-MCP-3`）；[文件 API](api/files.md)、[SECURITY](SECURITY.md) | 2026-12-21 已装机 PC；真实大文件/局域网挂载实测未做；原 `localsync` 轮询同步已随 Phase 1 退役 | 已有（已装机；挂载实测待验） |
| 标签/收藏/点赞/时间轴 | **双域内置层级标签池（Migration `0031`）**：`video`/`image`（含动图）独立、`UNIQUE(scope,name)`、3 级树、隐标签、写补祖/删父联删子孙、删父 3 策略与 `409 TAG_HAS_CHILDREN`、独立受控 `import-tag-sidecar` CLI（已完成生产库 77 图集 + 37 视频标签植入）、双端筛选/详情/常看标签 3 触点（不新建顶层标签页）；候选池中文拼音 + 数字自然序；`idx_timeline_tags_asset` 索引补齐；[行为规则](domain/engagement.md)、[交互规范](GUIDE_UI.md) | 加密明确不做 | 已有（三端装机且生产库 sidecar 已植入） |
| 作者/词表 | TXT/COS 双体系、词表维护/并集合并、附属公开档案与候选审核（`creatorprofile` 单条 `kv_settings` 范围扫描）、认证头像代理与离线头像缓存写入 `PUT .../profile/avatar`；[作者](domain/authors.md) | 真实身份资料审核与 AI 大规模清理现场验收；COS 作者由目录派生，不支持手工改名/删除 | 已有（已装机） |
| 外挂字幕 | 服务端解析「`5  字幕`」sidecar（ass/ssa/srt/vtt 原样，sub/sbv/lrc/smi 转 WebVTT，编码自动归一 UTF-8，`/media/sub/` gzip 压缩与 `/fonts/` `immutable`，随包字体见 [FONTS](FONTS.md)）；Web/桌面 `assjs` 懒加载 + 常驻播控面板；Android Media3 挂轨与首帧隐藏防放大；[浏览 API](api/browse.md) | ASS 高级矢量/卡拉 OK 不完整；Android SSA 视图级字体限制；Big5/Shift-JIS 在 GB18030 后尽力探测；字幕增删不触发扫描；Android 首帧修复待真机复验 | 已有；Android 真机走查待做 |
| 监控/探针 | 内置仪表盘、`/metrics`、`/readyz`、内置 `qimeng-server -healthcheck`（免 `curl`）、`sysStatusAdapter` `2s` 系统状态 + `30s` 磁盘容量去重缓存、`hashBackfill`/`phashBackfill` 进度；`OBS-3` 客户端持久化日志、`OBS-4` 服务端 JSON 轮转落盘、`BL-DIAG-1` 自动诊断包；[监控](OBSERVABILITY.md) | 已装机三端；`perf/nas-full-stack-optimization` 磁盘缓存与内置 `-healthcheck` 待云端验收；Grafana 长期曲线后置 | 已有（新优化源码待云端验收） |
| 部署与新库类型 | `deploy/` Docker/compose（`STOPSIGNAL SIGTERM`、`stop_grace_period: 30s`、`TZ` 内嵌 `time/tzdata`、NVMe `/data` 与 HDD `/media` 分卷建议、`QIMENG_TRASH_DIR`/`QIMENG_SCANNER_POLL_INTERVAL=off`/`QIMENG_THUMBNAIL_HWACCEL` + `/dev/dri`、`fs.inotify.max_user_watches=524288`、`tcp_slow_start_after_idle = 0`）、`normal`/`cos` 库 kind 分派（ADR-0012）、备选端口池与反代穿透指引；`build-nas.yml` 支持 `-ldflags="-s -w"` 与可选 `publish_ghcr` 多架构 GHCR 推送；[deploy/README](../deploy/README.md) | 当前无 NAS 硬件，候选包、GHCR 推送、VA-API 直通、反代穿透与非 root/降权/`arm64`/掉电均**尚未在目标 NAS 硬件实机验收** | 基座已有（PC 已装机）；目标 NAS 待验 |
| 外部 AI 接入平台 | `tools/ai_maintenance/`（`3.0.0 / 4.0.0 / 2026-12-26.1`，**19 工具** + **11 场景 `guide(scene)`**、`tools/list` `≤4,500 tokens`）：内置纯标准库 Keep-Alive 连接池、脱敏字节快路径、`15s` 作者列表缓存、`_cancel_cond`+`_write_tool_lock` 写超时中止保护、`tools/list` 懒加载、`library.manage(action='tags')`、`asset.query`/`asset.update`/`asset.ingest`、原生 `twitter.archive`、离线头像写入、`QIMENG_*` 脱敏、`research.work`/`artifactRef`/`admin task`/`package.py` 与本地 `tools/subtitle_kit`；[平台手册](../tools/ai_maintenance/README.md)、[ADR-0056](adr/0056-独立AI接入平台架构.md)、[ADR-0060](adr/0060-双域内置层级标签与动态自适应推荐.md) | 仓外 `shiguang-bot` 不在本仓；真实新模型盲测、NAS 执行器与远程 Streamable HTTP MCP 待验收 | 已有（19 工具，`2026-12-26.1`） |
| Go AI 客户端凭据与细粒度权限 | `ai_clients`/`ai_audit`、独立 token + method/path scope 强制、未映射写默认 403、按客户端令牌桶限流（600/分）、`qimeng ai-client` CLI 与管理员 HTTP 管理端点、退役 scope 平滑剥离与 `OBS-5` `clean-retired-scopes` 幂等清理；[ADR-0057](adr/0057-AI客户端凭据与细粒度权限模型.md)、[SECURITY](SECURITY.md) | 复杂 Web 审批管理 UI（明确不做）；动作级确认 token、多实例共享限流按需 | 已有（已装机） |
| 研究/核验 API | 服务端 provider 网关（7 站矩阵）与 Lens sidecar 代理（默认关闭），Phase 1 补齐显式代理出口 `research.provider_proxy`（规避 TUN fake-IP、强校验 fail-closed）；[研究 API](api/research.md)、[ADR-0053](adr/0053-研究流水线API集成.md) | 真实 FlClash 代理现场验收待做；第三方改版与 Lens 弱线索属预期边界 | 已有（已装 PC）；真代理待验 |
| 扩展与视频画质 | OpenAPI/三端 SDK 作外部契约；HTML5/Media3 原片播放 | 无通用插件运行时/市场；视频超分/HDR/插帧已暂缓（2026-10-22 决定不做） | 基座已有 / 暂缓 |
| 已退役模块（留档） | 原 `deviceapply`（Phase 1，[device API](api/device.md)）、`maintenance` 异步队列（Phase 5，[maintenance API](api/maintenance.md)）、`portablebackup`/`localsync`/Android 内嵌后端均已移除；遗留 Android WorkManager 孤儿任务已清理并装机生效 | 历史迁移 `0023`/`0024`/`0026` 与个人数据按 ADR-0011 保留不动 | 已退役（历史表保留） |

## 可靠性与工程待办

| 范围 | 当前结论 | 仍需处理 |
|---|---|---|
| 扫描/恢复/灾备 | ADR-0039/0040 自动化通过；静态链接拒绝、`file_intents` 恢复、原子热备 `.sha256` 及 `0600`/`0700` 权限加固已合入；`perf/nas-full-stack-optimization` 补齐微批次提交、独立 `QIMENG_TRASH_DIR` 与 `stop_grace_period: 30s` 优雅收尾 | 云端 CI 验收后，未来 NAS 卷权限/掉电、`QIMENG_TRASH_DIR` 同卷原子 `rename` 与 `restore-snapshot` 实机恢复验收；外部换链属 SECURITY 接受边界 |
| 缩略图/预取与调度 | `v5` 单档 `1024px`、孤儿对账、Android 双池盘缓存与自适应调度/1:1 无遮挡原图直出/单实例视频复用池，及本批单遍 `ffmpeg`、`etag_cache.go` `sendfile(2)`、Web Workbox 缓存策略均已写入源码 | 待云端 CI 与按需重出包装机后结合真机 `NX721J` 与未来 NAS 复验；相同 `size/mtime` 外部改写属检测边界 |
| 鉴权/供应链 | 多会话/单会话登出、Dependabot 与安全门禁已有；2026-12-26 合批升级 `es-toolkit 1.54.0`、`lucide-react 1.94.0`、`gopsutil v4.26.11`、`@tauri-apps/cli 2.12.6`、`tauri 2.13.0`（上游 `glib 0.22.11` 退役 `ADR-0047`）与 `setup-gradle v6.4.1`，全部 Dependabot 开放告警与 PR 归零（见 [SECURITY](SECURITY.md#依赖与供应链)） | 远程吊销端点；每次新 PR 与出包独立核验漏洞告警 |
| 服务端查询与算法性能 | 作者预聚合、列表先定页、热榜窗口聚合、推荐共享冷算/LRU、作品名联想按空格边界查表、排行堆选择（ADR-0042～0046）；本批新增 SQLite 只读 WAL 池、Migration `0033`、FTS5 `MATCH` 预筛、sargable 范围 SQL 与只读短缓存族 | 待云端 `codegen.yml` + `ci.yml` 全量基准与单测验证，复杂筛选/深页在未来 NAS 与真实大库复测 |

## 明确不做

| 项目 | 依据 |
|---|---|
| 公网裸端口映射 / 自管 HTTPS 直连 | ADR-0006，只走隧道 |
| 实时转码、查看时按需缩放原件 | ADR-0002 与用户查看原件要求；远程按需转码档位仅为 [PROJECT_PLAN](PROJECT_PLAN.md) 储备 |
| 原生 AI 识别引擎 / 人脸聚类、iOS、公网多租户 SaaS | ADR-0002 与产品定位；外部 AI 维护按 ADR-0056 走独立工具层 |
| 跨端 UI 框架（Flutter / RN / Compose Multiplatform） | ADR-0008 |
| 纯 Rust 原生桌面 UI / 替换 SQLite（PostgreSQL/Redis/ES） | 维持 Tauri 2 + WebView2 共享 Web UI（ADR-0020）与 SQLite 单文件零运维（ADR-0003） |
| 全自动静默删重 / 复杂 Web AI 审批 UI / 搜索关键词高亮 | 去重须人工确认且必经回收站（[文件规则](domain/files.md)）；AI 权限由 Go 服务端硬约束 + `ai_audit` 承担；其余详见 [ARCHITECTURE §1](ARCHITECTURE.md#1-需求起源与产品定位) |
| 旧 UI 协议扩展组（原台账 #29～#34 及 #21） | 用户 2026-09-20 放弃全量旧交互复刻；已独立交付端点不因此退役 |

## 维护

只改受影响域；功能、实现状态、自动化验证、设备验收分开表述。缺口销项直接更新本表，过程进 [CHANGELOG](CHANGELOG.md)；不在文件头累积更新流水账。
