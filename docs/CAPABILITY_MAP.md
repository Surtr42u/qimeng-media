# CAPABILITY_MAP - 能力与缺口

> 新功能提案先查本表和相关 ADR。每域只维护能力状态/缺口，机制详情链接专题；装机来源、门禁与当前事项见 [HANDOVER](HANDOVER.md)，双域标签与推荐 v2 架构已结项归档见 [NEXT_PHASE_TASKBOOK-ARCHIVE-20261226](history/NEXT_PHASE_TASKBOOK-ARCHIVE-20261226.md)。维护日期：2026-12-26。

## 状态口径

**已有**表示已交付能力，不代表所有异常、硬件或迁移路径均已验收；**部分已有**区分可用基座与待完善项；**规划中**写触发条件，不承诺日期；**明确不做**须有决策依据。禁止把源码合入当已装机，也禁止把设计当实现。

现用形态为单中心 Go 服务端（PC 原生 / 未来 NAS）+ 纯客户端（arm64 Android 轻量 APK / Web / Tauri 2 桌面壳）；原 Android 内嵌服务端、`deviceapply`、`portablebackup`、`localsync`/`syncchannel` 与重型 `maintenance` 异步队列均已随 Phase 1 / Phase 5 退役（历史迁移 `0001`–`0032` 与个人数据完整保留）。主干已依次合入 `PR #104`（`master@00e4df8d`，`T-01`–`T-08`、schema `0031` / `ADR-0060`）、`PR #105`（`master@303e6b45`，三端 Obsidian Clean UI/UX 与全维度统计）、`PR #106`（`master@5594406c`，生产库 sidecar 植入结项与 6 项 Dependabot 升级 / `ADR-0047` 退役）、`PR #107`（`master@21cb2d9e`，`OBS-2` 定向修补、诊断升级与后端慢请求/减负）与 `PR #108`（`master@32fb61ae`，Android 分段胶囊居中、16 条多信号智能推荐搜索与 OpenAPI 对齐）；本批同步面向 DXP4800 Plus/PC 的性能回调、Migration `0032`（`view_events` 推荐覆盖索引）与 MCP `2026-12-26.1`（Keep-Alive 连接池 + 13 根图集标签树引导）；具体装机产物与待重装范围见 [HANDOVER](HANDOVER.md)。

## 能力域

| 能力域 | 已有能力与权威专题 | 真缺口 / 触发条件 | 状态 |
|---|---|---|---|
| 媒体库 | 注册、全量/增量扫描、监听、目录/回收站、SHA-256 指纹与 `bgbudget` 限速补算、`file_intents` 崩溃恢复与双 `os.Root`/Windows 大小写改名、扫描搬家哈希保身份、同 `library.kind` 重复体检合并（[ADR-0059](adr/0059-同指纹重复合并与浏览事件归并例外.md)）、库级 `allowed_media_types` 魔数拦截与 `sequence-gaps`/`batch-organize`；Migration `0029` dHash/pHash 补算与只读相似图聚类、Migration `0030` `duplicate_ignores` 双域成对允许忽略（`content_version` 自动失效）与 Web 叠加保态/并排对比、全链路文件名自然排序与 `scanner` 温和接入 `bgbudget`；[文件规则](domain/files.md) | 2026-12-26 已完成三端装机（详见 [HANDOVER](HANDOVER.md)），`PR #107` 扫描跳过未变普通文件冗余祖先校验与 SQLite 内存收敛待按需重装；日常回归与未来 NAS 硬件待验；虚拟合集/多库切换按需 | 已有（已装机；日常回归与 NAS 待验） |
| 检索/筛选 | FTS5（跨 `video`/`image` 标签同时命中且含隐标签）、子树展开 `tagIds`/`tagMode`、6 维搜索补全（`tag`+`parentName` 去重、三阶相关度+父→子展开、70%/30% 空态推荐混入 2–3 条标签/子集）、出处/角色/作者维度、`searchtoken.Match` 尾数分词、角色消歧、Web 顶部两行轻玻璃筛选与收藏四维筛选、Android 一屏化紧凑筛选弹层、搜索/重复叠加保态、Web `goNeighbor` `replace: true` / `UpNextList` 乒乓折叠 / 删后走 `performAppBack`（`T-07`）、全链路 `natsort`；[筛选](domain/filtering.md)、[匹配](domain/matching.md) | 检索高亮（明确不做）；日常大库体验与未来 NAS 验收按需 | 已有（三端已装机） |
| 作品编号与组图命名 | 「`作品名 作品编号 (页码)`」纯函数解析（`workname.go`）、`name-suggestions` 建议下一作品编号、AI 组图规划/并发锁/回读；[文件规则](domain/files.md)、[AI 平台契约](AI_PLATFORM_TASKBOOK.md) | 真实大规模批量整理现场验收；服务端无独立作品表（影视/剧集需求触发时再设计） | 源码与合成测试交付 |
| 缩略图 | 策略 `v5` 单档 `1024px` WebP 85（缺 libwebp 降级 JPEG）、4 KiB 容器魔数探测、`warmup_concurrency=2` + `bgbudget` P1 让路、`os.Root` 1h 孤儿对账清理；Phase 2b 已彻底移除协议 `size` 参数、`thumbUrlMd` 兼容别名及 Android `VideoStage` 旧双层封面逻辑（列表/详情/排行/去重全站统一下发 `/media/thumb/{assetId}?exp=...&sig=...&v=...`）；`media.go` 缩略图命中单次读盘算强 ETag（保留 `ADR-0040` 原件复核）、Web `pointerdown` 预取/邻图 `img.decode()` 预载与原图 `v=content_version`（保留 `ADR-0027` 短 TTL）；[缩略图](domain/thumbnails.md) | 2026-12-26 已更新装机（详见 [HANDOVER](HANDOVER.md)），`PR #107` 全 5 处 `ffmpeg -threads` 与 `genSlots` 封顶已合入源码待重装；日常使用回归待验 | 已有（已装机；`PR #107` 待重装） |
| 桌面播放 | Tauri 2 WebView2 + ArtPlayer（共享 Web UI）、图片↔视频统一窗口全屏（方案 A）、Web LIFO 弹层关闭栈与统一返回、桌面壳鼠标侧键/`Alt+←/→`、`--server-url` 端口跟随及直接启动追端口与多端点回退（`T-08`）、保存前匿名探活 `/api/v1/instance`、完整 origin 守卫与切服关子窗；手动云端出包流水线 `.github/workflows/build-desktop.yml`；[桌面说明](../desktop/README.md) | 无自动更新器（自用接受）；日常使用持续回归 | 已有（已装机） |
| 局域网连接 | Android 同 `instanceId` 多端点自适应池（`lan`/`tailscale`/`tunnel`/`custom`）、最近 5 地址记忆、Wi-Fi 断联按 LAN→备选端口 `8420/18420/28420/38420`→UDP `18421`→远程端自愈、蜂窝直连远程与匿名 `/api/v1/instance` 强校验（`T-08`）；[Android 说明](../android/README.md#登录与局域网连接) | 蜂窝↔Wi-Fi 实网切网与未来 NAS 验收另验 | 已有（已装机；实网切网待验） |
| 外网访问 | 隧道访问架构已决策；见 [SECURITY](SECURITY.md) | Tailscale 实际启用待远程需求 | 设计已定；启用规划中 |
| 多用户 | 表结构预留，当前单用户 | 多用户运行时能力（用户需求触发） | 规划中 |
| 库文件快照与本地恢复 | 在线 `VACUUM INTO` 原子热备（`.tmp` → `integrity_check` → `.sha256` → 原子转正）+ 定时轮转 + 离线恢复 CLI `restore-snapshot`（`--dry-run`/`--remap-root`）；[备份 API](api/backup.md)、[恢复指南](RESTORE.md) | 离线实机恢复演练、异地备份与未来 NAS 恢复待验收；原 `qimeng-backup` 跨端迁移已随 Phase 1 退役（见 [迁移口径](domain/migration.md)） | 已有（已装 PC）；实机恢复演练待验 |
| 统计/推荐 | 事件流、物化趋势、周期排行榜、浏览回顾、全维度库健康（已看/未看/作者/标签/待整理）与互动/入库增长总览、常看标签按 `tagId`+`scope` 聚合；**动态自适应推荐算法 v2 + 3 模式（`smart`/`focused`/`explore`，去 9 滑块）+ COS 100% 物理隔离**（密度门控/分类型 P90 `log1p`/双层时间画像/分池 TF-IDF 多特征亲和/冷却回温/防连刷重排，[ADR-0060](adr/0060-双域内置层级标签与动态自适应推荐.md)）；[统计](domain/statistics.md)、[推荐](domain/recommendation.md) | 真实大库长期运行与未来 NAS 性能按需复测 | 已有（三端已装机） |
| Android | 纯客户端浏览/播放/上传/整理、Obsidian Clean 中性配色与平滑转场、紧凑筛选弹层、统计主页独立库健康卡与静默返回刷新、离线事件队列、Media3 外挂字幕、角色消歧与双池盘缓存隔离（`image_cache_nas` ≤10GB + `image_cache_original_nas` OFF/512MB–4GB）、自适应四级抢占调度（`P0`–`P3`）、1:1 无遮挡原图直出与居中锁定、Startup Profile DEX 排布、后台相册分组 + Compose `LazyLayoutCacheWindow`、`ImageDecoder` 显存底图、单实例视频复用池与 `ScrubbingMode`/`DefaultPreloadManager`、搜索直焦（`BL-AND-1`）与自动诊断包上报（`BL-DIAG-1`）；[Android 说明](../android/README.md) | `versionCode=42`（`master@303e6b45`）已真机覆盖安装；`OBS-2` 定向修补（`24/36/48 MiB` + `PlayerId` 隔离、海报态跳过大图预载）与诊断升级（`versionCode` + `runtime_telemetry` + 3s 停顿定时 + 重缓冲升级 + `player_seek`）已随 `PR #107`（`master@21cb2d9e`）合入源码，待重新云端出包安装真机复验；实网切网按需验证 | 已有（`v42` 已装机；`PR #107` 待重装复验） |
| 上传/本机入库/整理 | 直传、双端分片续传、SAF/归档上传、`POST /libraries/{id}/ingest-local(/batch)`（同盘按大小预检毫秒 `rename`、魔数拦截）、三通道 `duplicatePolicy` 与乐观锁无损替换；防写入中抢跑（`409 SOURCE_BUSY`）、纯 Go 容器完整性校验（`422 INCOMPLETE_MEDIA`）与 `ffprobe` 15s+短重试探测超时独立区分（`503 VIDEO_PROBE_TIMEOUT`，`BL-MCP-3`）；[文件 API](api/files.md)、[SECURITY](SECURITY.md) | 2026-12-21 已装机 PC；真实大文件/局域网挂载实测未做；原 `localsync` 轮询同步已随 Phase 1 退役 | 已有（已装机；挂载实测待验） |
| 标签/收藏/点赞/时间轴 | **双域内置层级标签池（Migration `0031`）**：`video`/`image`（含动图）独立、`UNIQUE(scope,name)`、3 级树、隐标签、写补祖/删父联删子孙、删父 3 策略与 `409 TAG_HAS_CHILDREN`、独立受控 `import-tag-sidecar` CLI（已完成生产库 77 图集 + 37 视频标签植入）、双端筛选/详情/常看标签 3 触点（不新建顶层标签页）；候选池中文拼音 + 数字自然序；[行为规则](domain/engagement.md)、[交互规范](GUIDE_UI.md) | 加密明确不做 | 已有（三端装机且生产库 sidecar 已植入） |
| 作者/词表 | TXT/COS 双体系、词表维护/并集合并、附属公开档案与候选审核、认证头像代理与离线头像缓存写入 `PUT .../profile/avatar`；[作者](domain/authors.md) | 真实身份资料审核与 AI 大规模清理现场验收；COS 作者由目录派生，不支持手工改名/删除 | 已有（已装机） |
| 外挂字幕 | 服务端解析「`5  字幕`」sidecar（ass/ssa/srt/vtt 原样，sub/sbv/lrc/smi 转 WebVTT，编码自动归一 UTF-8，随包字体见 [FONTS](FONTS.md)）；Web/桌面 assjs + 常驻播控面板；Android Media3 挂轨与首帧隐藏防放大；[浏览 API](api/browse.md) | ASS 高级矢量/卡拉 OK 不完整；Android SSA 视图级字体限制；Big5/Shift-JIS 在 GB18030 后尽力探测；字幕增删不触发扫描；Android 首帧修复待真机复验 | 已有；Android 真机走查待做 |
| 监控/探针 | 内置仪表盘、`/metrics`、`/readyz`、`hashBackfill`/`phashBackfill` 进度；`OBS-3` 客户端持久化日志留存（`POST/GET /api/v1/client-logs`）、`OBS-4` 服务端结构化 JSON 轮转落盘（`applog.RotatingStore`）+ `GET /api/v1/system/{logs,diagnostics}`（含 `localIngestReady`/`localIngestRootCount`）；`BL-DIAG-1` 独立磁盘轮转自动诊断包（`POST/GET /api/v1/diagnostics/bundles*`，`<DataDir>/diagnostics/bundles/`）+ Android 自动采集与 Web 维护页查阅/下载；[监控](OBSERVABILITY.md) | 已装机三端；`PR #107` 慢请求 `bytes`/`clientCanceled`/`range`、零 STW `runtime/metrics`、`sysStatusAdapter` 2s 缓存+`singleflight` 及诊断包 `versionCode`/`runtime_telemetry` 升级已合入源码待重装；Grafana 长期曲线后置 | 已有（已装机；`PR #107` 待重装） |
| 部署与新库类型 | `deploy/` Docker/compose（`amd64` 虚拟机彩排通过）、`normal`/`cos` 库 kind 分派基座（ADR-0012）、Linux/NAS `tcp_slow_start_after_idle = 0` 与 Windows `netsh` 保留 `8420`/FRP/Tailscale Serve/Cloudflare Tunnel 反代指引；手动云端出包流水线 `build-nas.yml`；PC 启动器与 Go 服务端支持**确定性备选端口池** `18420/28420/38420`（`QIMENG_FALLBACK_PORTS` 可覆写，避开 `18421`）+ `runtime-endpoint.json` `instanceId` + SSE `X-Accel-Buffering: no`；[deploy/README](../deploy/README.md) | 当前无 NAS 硬件，候选包、反代穿透与非 root/降权/`arm64`/掉电均**尚未在目标 NAS 硬件实机验收** | 基座已有（PC 已装机）；目标 NAS 待验 |
| 外部 AI 接入平台 | `tools/ai_maintenance/`（`3.0.0 / 4.0.0 / 2026-12-26.1`，**19 工具** + **11 场景 `guide(scene)`**、`tools/list` `≤4,500 tokens`）：内置纯标准库线程安全 HTTP/HTTPS Keep-Alive 连接池，支持 `library.manage(action='tags')` 读双域标签树与 13 根图集层级防打散引导、`asset.query(tagIds, tagMode)`、`asset.update`（`tagIds`/`tags` 作用域校验/祖先预览回读/跨池拒 `INVALID_INPUT`）、`asset.ingest` 分池建标修复、`runtime-endpoint.json` `instanceId` 与备选端口池匿名探测；原生 `twitter.archive`、离线头像写入、`QIMENG_*` 脱敏、`research.work`/`artifactRef`/`admin task`/`package.py` 与本地 `tools/subtitle_kit`；[平台手册](../tools/ai_maintenance/README.md)、[ADR-0056](adr/0056-独立AI接入平台架构.md)、[ADR-0060](adr/0060-双域内置层级标签与动态自适应推荐.md) | 仓外 `shiguang-bot` 不在本仓；真实新模型盲测、NAS 执行器与远程 Streamable HTTP MCP 待验收 | 已有（19 工具，`2026-12-26.1`） |
| Go AI 客户端凭据与细粒度权限 | `ai_clients`/`ai_audit`、独立 token + method/path scope 强制、未映射写默认 403、按客户端令牌桶限流（600/分）、`qimeng ai-client` CLI 与管理员 HTTP 管理端点、退役 scope 平滑剥离与 `OBS-5` `clean-retired-scopes` 幂等清理；[ADR-0057](adr/0057-AI客户端凭据与细粒度权限模型.md)、[SECURITY](SECURITY.md) | 复杂 Web 审批管理 UI（明确不做）；动作级确认 token、多实例共享限流按需 | 已有（已装机） |
| 研究/核验 API | 服务端 provider 网关（7 站矩阵）与 Lens sidecar 代理（默认关闭），Phase 1 补齐显式代理出口 `research.provider_proxy`（规避 TUN fake-IP、强校验 fail-closed）；[研究 API](api/research.md)、[ADR-0053](adr/0053-研究流水线API集成.md) | 真实 FlClash 代理现场验收待做；第三方改版与 Lens 弱线索属预期边界 | 已有（已装 PC）；真代理待验 |
| 扩展与视频画质 | OpenAPI/三端 SDK 作外部契约；HTML5/Media3 原片播放 | 无通用插件运行时/市场；视频超分/HDR/插帧已暂缓（2026-10-22 决定不做） | 基座已有 / 暂缓 |
| 已退役模块（留档） | 原 `deviceapply`（Phase 1，[device API](api/device.md)）、`maintenance` 异步队列（Phase 5，[maintenance API](api/maintenance.md)）、`portablebackup`/`localsync`/Android 内嵌后端均已移除；遗留 Android WorkManager 孤儿任务已清理并装机生效 | 历史迁移 `0023`/`0024`/`0026` 与个人数据按 ADR-0011 保留不动 | 已退役（历史表保留） |

## 可靠性与工程待办

| 范围 | 当前结论 | 仍需处理 |
|---|---|---|
| 扫描/恢复/灾备 | ADR-0039/0040 自动化通过；静态链接拒绝、`file_intents` 恢复、原子热备 `.sha256` 及 SQLite 主库/WAL/SHM、热备快照本体与 `.sha256`、离线恢复落盘库与 `pre-restore` 保护备份 `0600`（备份目录 `0700`）加固代码已合入（不支持 POSIX 权限的挂载卷/Windows 降级记 Warn） | 未来 NAS 卷权限（含 `0600`/`0700` 实机复验）/掉电与 `restore-snapshot` 实机恢复验收；外部换链属 SECURITY 接受边界；释放原件前须确认独立副本（[RESTORE](RESTORE.md)） |
| 缩略图/预取与调度 | `v5` 单档 `1024px`、孤儿对账、Android 双池盘缓存与自适应调度/1:1 无遮挡原图直出/单实例视频复用池，及 `PR #107`（`master@21cb2d9e`）`OBS-2` 定向修补、诊断升级与 NAS 后端 `ffmpeg`/SQLite/扫描/哈希减负均已合入源码 | 待按需重出包装机并结合真机 `NX721J` 日常回归复验；相同 `size/mtime` 外部改写属检测边界 |
| 鉴权/供应链 | 多会话/单会话登出、Dependabot 与安全门禁已有；2026-12-26 合批升级 `es-toolkit 1.54.0`、`lucide-react 1.94.0`、`gopsutil v4.26.11`、`@tauri-apps/cli 2.12.6`、`tauri 2.13.0`（上游 `glib 0.22.11` 退役 `ADR-0047`）与 `setup-gradle v6.4.1`，全部 Dependabot 开放告警与 PR 归零（见 [SECURITY](SECURITY.md#依赖与供应链)） | 远程吊销端点；每次新 PR 与出包独立核验漏洞告警 |
| 服务端查询与算法性能 | 作者预聚合、列表先定页、热榜窗口聚合、推荐共享冷算/LRU、作品名联想按空格边界查表、排行堆选择（ADR-0042～0046） | 复杂筛选/深页在未来 NAS 与真实大库复测；历史优化任务与 R01–R07 候选见归档 [OPTIMIZATION_TASKBOOK_20261025](history/OPTIMIZATION_TASKBOOK_20261025.md) |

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
