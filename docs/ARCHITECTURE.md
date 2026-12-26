# ARCHITECTURE - 架构总纲

> 本文维护当前系统结构与模块边界。协议、安全、领域分别由各自规范负责；不以本文覆盖其语义。技术选型的"为什么"见 `docs/adr/`，业务规则见 `docs/DOMAIN_RULES.md`。
> 维护日期：2026-12-26。变更经过见 CHANGELOG 与 git 历史。

## 阅读范围

只读任务命中章节；当前使用形态与验证边界见 [HANDOVER](HANDOVER.md)，历史决策先查 [ADR 索引](adr/INDEX.md)。

| 关注问题 | 跳转章节 |
|---|---|
| 产品定位、十条需求与不做清单 | [§1 需求起源与产品定位](#1-需求起源与产品定位) |
| 总体形态、技术栈与三层 UI 解耦 | [§2 总体形态](#2-总体形态) / [§3 技术选型定论](#3-技术选型定论) / [§4 三层 UI 解耦](#4-三层-ui-解耦需求-2-的落地) |
| Go 服务端包职责、依赖方向与 `depguard` 门禁 | [§5 服务端模块边界](#5-服务端模块边界serverinternal) / [§5.1 模块边界强制与防漂移](#51-模块边界强制与防漂移adr-0010--adr-0009--adr-0011--adr-0019) |
| `asset_id` 身份守恒与数据流模型 | [§6 数据身份机制](#6-数据身份机制adr0004本项目最重要的设计) / [§7 数据流模型](#7-数据流模型与旧项目的本质差异) |
| Web / Android / 桌面端职责矩阵与部署形态 | [§8 客户端矩阵与职责](#8-客户端矩阵与职责) / [§9 部署与运行环境](#9-部署与运行环境) |
| CI 门禁清单与数据迁移一致性 | [§10 工程基础设施](#10-工程基础设施) / [§11 数据迁移与表示一致性](#11-数据迁移与表示一致性) |
| 外部 AI 接入平台（CLI/MCP）与退役说明 | [外部 AI 接入平台与维护执行面](#外部-ai-接入平台与维护执行面) |

## 1. 需求起源与产品定位

用户十条核心需求（2026-08-22 确认）：

| # | 需求 | 架构落点 |
|---|---|---|
| 1 | 解放手机/电脑存储 | 媒体全存 NAS，客户端零库存储（仅可控缓存） |
| 2 | 工具与 UI 解耦、多模块 | §4 三层解耦 + §5 模块边界 |
| 3 | 网络安全 | `SECURITY.md` 全文 + 安全测试进 CI |
| 4 | UI 可重做、改得快、支持动效 | UI 是最便宜可换层；Web 用 React+shadcn+设计 token+CSS/原生动效 |
| 5 | 先用飞牛 fnOS 虚拟机测试 | M5 里程碑，VirtualBox 桥接网络 |
| 6 | 领域规则继承、技术全面更新 | `DOMAIN_RULES.md` + 新技术栈 |
| 7 | 保留原图主旨 | 原图永不转码；缩略图/预览副本存独立数据目录 |
| 8 | 架构与项目管理完整 | 本文档 + ADR + 里程碑 + 文档体系 |
| 9 | 服务端有负载/流量监控 | `OBSERVABILITY.md` |
| 10 | AI 友好、记录完备 | `AI_README_FIRST.md` + ADR 制度 |

产品形态：**内网（可扩展 Tailscale 远程）自托管家庭媒体库**。单用户起步，表结构预留多用户。

**长期架构“不做清单”（防范围蔓延）**：
- 明确排除（详见 `adr/0002`）：内置 AI 识别/人脸聚类、实时转码/查看时缩放原件、公网裸端口/多租户 SaaS、iOS；
- 不迁纯 Rust 原生桌面 UI（维持 Tauri 2 + WebView2 加载同源 Web UI）；
- 不更换 SQLite 为 PostgreSQL / Redis / Elasticsearch；
- 不做复杂 Web AI 权限审批管理 UI（维持 Go 服务端硬约束 + 静态凭据 + `ai_audit` 审计表）；
- 不做搜索结果关键词高亮；
- 不做全自动静默删重（SHA-256 与 dHash/pHash 均须显式人工确认，物理删除必经回收站）；
- 不推翻已落库的历史数据库迁移（`0001`–`0031`，只增不改）与已迁入的个人历史浏览/收藏数据。

上表是需求起点，NAS 集中存储是目标形态。Phase 1 已收口为单中心 Go 服务端（PC 原生过渡部署 / 未来 NAS Docker）+ 纯客户端（Android 轻量客户端 / Web / Tauri 2 桌面壳，仅持有本地配置、可控缓存、离线事件队列与上传任务元数据；原 Android 内嵌单机形态已退役）。实际安装、硬件与验收状态统一见 [HANDOVER](HANDOVER.md)。

## 2. 总体形态

```
                      ┌──────────────────────────────────────┐
                      │  NAS / fnOS / 任意常开电脑 (Docker)     │
                      │  qimeng-server (Go 单进程)             │
手机 App (Compose) ───┤  ├─ scanner    扫描器(fsnotify+轮询兜底) │
浏览器/PWA (React) ───┤  ├─ thumbnail  缩略图管线(ffmpeg+工作池) │
桌面壳 (Tauri)     ───┤  ├─ search     FTS5 全文检索            │
未来: TV           ───┤  ├─ recommend 推荐算法(纯函数)           │
                      │  ├─ stats      统计聚合(纯函数)           │
                      │  ├─ sourcematcher 出处/角色匹配(纯函数)   │
                      │  ├─ authoring  作者TXT解析/匹配(纯函数)   │
                      │  ├─ filing     文件操作(上传/移动/回收站)  │
                      │  ├─ httpapi    oapi-codegen 生成的接口层  │
                      │  ├─ store      sqlc 数据访问 + migrations │
                      │  ├─ events     进程内事件总线 + SSE 推送   │
                      │  └─ sysmon     系统监控(gopsutil)        │
                      │  （其他包未画入图：auth/aiauth 鉴权/备份快照 backup/
                      │   配置 config/库修订号 libraryrevision/
                      │   断点续传会话 uploadsess/作者挂靠 authorattach/
                      │   事件统计 eventstats——职责见 §5 边界表）                  │
                      │  SQLite(单文件) + 数据目录(缩略图/回收站)   │
                      │  /media 媒体库目录(可写,受控操作)          │
                      └──────────────────────────────────────┘
                                 ▲
                          openapi.yaml（协议宪法）
                          自动生成 Go接口层 / TS / Kotlin 三端 SDK
```

核心原则：列表/搜索/推荐/统计的领域计算与权威业务数据在服务端；客户端负责展示、直链播放、行为上报及自身队列/缓存编排，不在 UI 重复实现算法（原 Android 内嵌单机形态已随 Phase 1 退役）。

图示为单中心连接模式。Docker 是部署选项；当前可先在 PC 原生运行 Windows 服务端供各纯客户端连接，不要求先拥有 NAS 或启动 Docker。

## 3. 技术选型定论

| 层 | 选型 | 一句话理由（详见对应 ADR） |
|---|---|---|
| 服务端语言 | Go 1.27 | 单二进制、低内存、交叉编译、AI 生成质量最稳（PhotoPrism/Gitea/Syncthing 同路线） |
| HTTP 路由 | 标准库 Go 1.22+ ServeMux | oapi-codegen std-http-server 生成模式直接注册（v0 曾选 chi，代码已无引用、go.mod 2026-08-31 tidy 移除，此处如实记录） |
| 接口层生成 | oapi-codegen | 从 openapi.yaml 生成 server 接口与类型 |
| 数据库 | SQLite（modernc.org/sqlite 纯 Go 驱动） | 零运维单文件；无 CGO 交叉编译无痛（adr/0003） |
| 数据访问 | sqlc | SQL 先写，类型安全 Go 代码生成 |
| 数据库演进 | golang-migrate | 版本化迁移，schema 只能这样改 |
| 目录监听 | fsnotify + 定时轮询兜底 | scanner 后台主管管理动态库/重挂/重试；结构事件合并整库对账，内容写入单路径更新；网络盘漏事件由轮询补齐 |
| 媒体处理 | ffmpeg（镜像内置）+ Go 图像库 | 缩略图/抽帧离线管线 |
| 实时推送 | SSE（进程内事件总线） | 扫描进度/库变更实时到端 |
| 系统监控 | gopsutil + prometheus client | 内置仪表盘 + 标准 /metrics（OBSERVABILITY.md） |
| Web | React + Vite + TypeScript + shadcn/ui + Tailwind + TanStack Query；CSS/原生 View Transition 动效（ADR-0031） | AI 语料最大；组件生态解决 UI 美观；动效生态成熟 |
| Android | Kotlin + Jetpack Compose + Coil 3 + Media3 | 用户 Kotlin 经验延续；Coil/ExoPlayer 原生支持 HTTP 直链 |
| 客户端 SDK | openapi-generator（TS: @hey-api；Kotlin: 生成器） | 协议改动三端自动同步（adr/0001） |
| 部署 | Docker 镜像（`deploy/` 三件套，支持 `build-nas.yml` 导出 `linux/amd64` 与 `linux/arm64` 候选包） | 复用服务端实现；迁移需核对库根、权限与配置，目标硬件另行验收（`deploy/README.md`） |

## 4. 三层 UI 解耦（需求 #2 的落地）

1. **服务端与 UI 分层**：API 返回领域数据（排好序的列表、算好分的推荐），不返回 UI 结构；禁止为某端开专属接口（BFF）。换 UI/加 TV 端优先复用现有协议；新数据需求仍需按 OpenAPI 流程扩展，不能承诺服务端零改动。
2. **协议生成层共享**：openapi.yaml 生成的 SDK 是三端共享的数据接入层，天然一致。
3. **客户端内部逻辑/UI 分层**：Web 端数据获取全部走 TanStack Query hooks（组件零请求代码）；Android 端 ViewModel 管状态、Compose 只渲染。UI 组件禁止直接调 API、禁止内嵌业务规则。

换皮可以复用领域逻辑和数据获取层，但布局、交互、无障碍及桌面契约仍需验证，相关 UI 测试随行为调整。分层减少改动面，不代表切换视觉无需验证。

## 5. 服务端模块边界（server/internal/）

| 包 | 职责 | 禁止 |
|---|---|---|
| `httpapi` | 请求校验、鉴权、调编排服务、序列化 | 业务规则 |
| `mediawrite` | 上传、本机直入库（`ingest-local`）、移动/改名与回收站/恢复/到期清扫、共用入库、实时上传策略、完成凭据同事务提交、双域层级标签池与祖先联动事务（`tags.go`/`tags_tree.go`）、受控 sidecar 标注导入（`sidecar_import.go`/`sidecar_import_plan.go`）、同 `library.kind` 重复体检合并与相似聚类装配、存储诊断、库变更事件及单 worker 的脏位合并指标刷新（main 启停/关库前收齐）；生产在 main 显式装配并与 HTTP 共用修订号服务 | HTTP/SDK 类型、领域公式、第二份业务数据 |
| `authorimport` | 作者 TXT 导入/重导保护/移除/统一重建事务；片段存取复用 authorattach | HTTP/SDK 类型、修改解析与匹配算法 |
| `scanner` | 全量/增量扫描、变更检测、移动合并、动态监听生命周期及后台全扫跨库限并发；配置/成本边界见 server README | 直接写库（经 store） |
| `thumbnail` | 缩略图生成队列（256 表示预算、服务级关闭收齐续生、有界工作池、前台优先准入/同任务提升、懒生成、策略 `v5` 单档 `1024px` WebP 85 + 4 KiB 容器魔数探测，缺失 libwebp 降级 mjpeg q2） | 无界接纳；后台Submit阻塞业务请求（前台图片请求可限时等待自身生成） |
| `thumbnailwarmup` | 开机/库变更/周期回填（低并发 `warmup_concurrency=2`）、缺失图片尺寸的有界测量与版本条件写入、`EstimateOrphans`/`ReconcileOrphans` 全量孤儿缓存对账清理，游标批读与版本缓存覆盖进度；接入 `bgbudget` P1 前台活跃窗退避；HTTP 仅通知及协议映射 | 媒体出口授权、原件变化发现、无界候选/缺图清单 |
| `bgbudget` | 进程内后台 I/O 三级让路调度器与流式读限速（Phase 4 D-08）：P0 前台无锁原子记录、P1 缩略图预热 5s 活跃窗降并发 1 + 步进退避、P2 存量 SHA-256 与感知哈希补算限速及扫描/缩略图/10s 前台活跃让路 | HTTP/业务包反向依赖（仅依赖标准库与外部只读探针闭包） |
| `hashbackfill` | P2 存量资产 SHA-256 后台单并发限速补算 Worker（游标 ≤256/页、`os.Root` 拒符号链接/非普通文件、写回前版本复核与 SQL 条件更新、停机 Wait 收敛） | HTTP 依赖、并发扇出、绕过 `bgbudget` 让路或覆盖已有哈希 |
| `perceptualhash` | 纯 Go 缩略图感知哈希（dHash64/pHash64，WebP/JPEG/PNG `DecodeConfig` 像素上限保护）与有界防链式漂移视觉相似聚类（鸽笼多索引 MIH + 锚点星型聚类，Phase 6 D-13）；`purity_test.go` AST 锁定仅依赖纯内存/图像标准库与 `golang.org/x/image/webp` | HTTP/DB/`os`/`os/exec`/`net` 依赖、调用 ffmpeg、触碰原件或自动删除 |
| `phashbackfill` | P2 感知哈希后台单并发补算 Worker：仅经 `os.Root(dataDir/thumbs)` 只读打开 Phase 2 `1024px` 缩略图补算 `asset_perceptual_hashes`（256 游标、防抖唤醒、15m 兜底、停机 Wait 收敛） | HTTP 依赖、读取媒体原件、启动 ffmpeg 或绕过 `bgbudget` 让路 |
| `search` | FTS5 索引维护与查询 | — |
| `recommend` | 动态自适应推荐 v2（`affinity.go`/`rerank.go` 等纯函数）与排行算法 | **任何 IO**（纯函数，输入输出领域结构体） |
| `recommendfeed` | 推荐输入装载、启动多 seed 复用本轮输入及 seed 无关准备并独立评分、有限不同键准入/服务级计算生命周期、可取消等待、限容量短期 ID 顺序快照、当前页资格/元数据装载及每日展示计数批量事务记账（`RecordDailyShown`） | HTTP/协议对象、修改评分公式、改写资产或用户行为事实 |
| `discovery` | 独立混合发现的纯选择与只读候选/摘要编排；HTTP仅签名序列化，双端不评分 | HTTP/SDK对象、写入展示或行为数据、修改周期排行公式 |
| `ranking` | 只读排行榜热度键装载、调用 recommend 选页、按页装配元数据/累计计数；httpapi 仅适配协议 | 写入业务数据、HTTP 依赖、复制热度公式 |
| `stats` | 统计聚合、趋势分桶、同轴维度补零与总量守恒 | **任何 IO** |
| `statsread` | 统计总览/日维度/浏览回顾只读装载与共用窗口；精确全量数，客户端不反推 | HTTP/SDK 类型、写入、重复领域公式 |
| `sourcematcher` | 出处/角色匹配引擎（133 组内置检索表 + 前缀匹配） | **任何 IO**（纯函数；内置表数据文件除外） |
| `authoring` | 作者 TXT 三格式解析、作者-文件匹配规则、authorId 生成 | **任何 IO**（纯函数） |
| `authorattach` | 作者挂靠编辑与本地镜像编排（上传挂靠参数已随 ADR-0024 退役；ADR-0023/0024，ADR-0019 首个新流程落地）：TXT 片段存取单一来源 + 挂靠写入与资产作者/来源编辑编排（编辑走 edit.go，在调用方事务内）+ 重导入保护元数据 + 本地总表镜像及合成主表（尽力而为原子写）；依赖 store/authoring/creatorprofile的已保存链接读取，被 httpapi、mediawrite、authoredit 调用 | 绕过调用方事务自行提交；片段本体之外的第二真相存储 |
| `creatorprofile` | 独立公开档案、revision保护、待审候选、安全公开来源读取与有界维护；main装配并取消收齐，作者改名事务迁移，0021删除资料、0022推进独立版本墓碑，v2恢复关闭维护 | TXT/作者核心身份、HTTP/SDK依赖、按同名合并或自动覆盖人工资料 |
| `research` | 媒体研究流水线：固定 7 站纯 HTTP provider 网关（显式 `provider_proxy` fail-closed，默认关闭）、本机 loopback Lens sidecar 代理与研究证据落盘 | 任意 URL 抓取、读取系统环境代理、静默直连降级或替代人工核验结论 |
| `authoredit` | 作者编辑类用例的事务宿主（2026-10-24 Q1 事务下沉）：词表预填、作者来源区替换/并入、作者建/改名/删除、资产作者整体替换六个用例，单事务内组合 authorattach 原语并在 Commit 成功后刷新镜像；哨兵仅新增资产不存在/不支持库类型两个，其余原样透传 authorattach 身份 | HTTP/SDK 依赖、协议校验（留 httpapi）、重复刷新镜像或新增库事件/修订号变化 |
| `filing` | 上传、移动、重命名、回收站 | 绕过路径安全校验 |
| `subtitle` | 外挂字幕 sidecar（「`5  字幕`」镜像目录）路径推导、目录枚举、语言/格式归并、UTF-8 归一与 WebVTT 转换（单文件上限 8 MiB） | HTTP/DB 依赖、把字幕目录纳入媒体库索引或提供入库入口 |
| `store` | sqlc 生成代码、migrations、`natsort` 自然序 SQL 函数（`qimeng_natural_sort_key`）与只读装载策略（推荐输入的计划选择/标签装载） | SQL 字符串拼接、领域评分、HTTP 依赖 |
| `eventstats` | 单条浏览/播放事件写入编排（`RecordViewEvent`：跨库目标解析与 ADR-0037 重映射、open/play 日去重、幂等落库、`asset_daily_stats` 累加与外键 787 `unmatched` 提交）及事件日统计持写锁事务重建，单资产恢复与全量管理重建共用；调用 stats 纯函数与 store | HTTP 依赖、事务外读真相再替换 |
| `events` | 进程内事件总线、SSE | 模块间直接函数调用（跨模块通知走事件） |
| `auth` | token 签发/校验、签名直链 | — |
| `aiauth` | 独立 AI 客户端凭据（仅存 token SHA-256）、method/path scope 校验、退役 scope 平滑兼容与存量清理（`clean-retired-scopes`）、`ai_audit` 只增写审计 | HTTP/路由感知（scope 映射留 `httpapi`）、明文 token 入库或与管理员会话互升 |
| `applog` | 结构化 JSON 日志脱敏（`RedactString` 供服务端与 `clientlogs` 共用）、按日/10 MiB 轮转落盘（≤7 份）、内存 500 条环形缓冲与近期文件回读查询、15 分钟错误/慢请求窗口计数（OBS-3/OBS-4） | HTTP/DB/业务包反向依赖、暴露宿主机绝对路径或明文凭据 |
| `diagbundle` | 客户端自动诊断包独立磁盘轮转存储与只读检索（`<DataDir>/diagnostics/bundles/`，`os.Root` 锚定、白名单 `bundleId`、256 KiB/100 份/20 MiB 上限与双端脱敏，BL-DIAG-1） | 写入 `kv_settings`、HTTP/DB 反向依赖或暴露宿主机绝对路径 |
| `sysmon` | 系统指标采集与只读运行内核采样（`runtime/metrics` 零 STW goroutine/heap/GC 与 DB-WAL 字节数，不暴露路径） | — |
| `backup` | 库文件热备快照调度：VACUUM INTO 在线快照 + 定时调度 + 轮转保留 + 快照目录管理 | 碰媒体库文件与业务表（只管 DataDir/backups 快照） |
| `libraryrevision` | 库内容修订号单调计数（kv_settings 持久化唯一真相源，ADR-0026） | 语义扩展到资产集合之外的变更面 |
| `uploadsess` | 断点续传上传会话：内存注册表、会话数/字节预算（含孤儿）+ DataDir/uploads-tmp 分片暂存与过期清扫（ADR-0028/0049） | HTTP/协议语义与入库编排（在 mediawrite） |
| `landiscovery` | 独立IPv4 UDP地址发现，main装配/关闭，不缓存网卡地址、不接触业务数据或认证；契约见server入口 | HTTP/SDK、store、凭据、业务数据 |
| `buildinfo` | 发布版本（`version.txt`）与 Android `versionCode` 单源读取及 `-version` JSON 身份装配 | 读取配置/业务库或暴露路径 |
| `safego` | 后台 goroutine panic 恢复与结构化任务名日志兜底 | 吞掉非 panic 业务错误或反向依赖业务包 |
| `config` | 配置加载（env + yaml） | 任何硬编码路径 |

依赖方向：`httpapi → 各业务模块 → store`；业务模块之间通过 `events` 解耦；`recommend`/`stats`/`sourcematcher`/`authoring` 不依赖任何其他业务模块（只依赖领域类型定义包）。scanner 在扫描入库时调用 sourcematcher/authoring 做出处/角色/作者富化（§4/§6「匹配发生在服务端扫描入库时」）。

### 5.1 模块边界强制与防漂移（ADR-0010 / ADR-0009 / ADR-0011 / ADR-0019）

**编排下沉（ADR-0019）**：多步业务编排（上传落盘入库、移动先文件后库行、统计事件重建等）必须放在专职编排包（如 `mediawrite`、`authoredit`、`authorimport` 等等价 app 层，不要求固定 `orchestration` 目录），`httpapi` 禁止业务编排，只保留鉴权、参数校验、序列化与对编排入口的一次调用。既有厚 handler 增量迁移；新增多步流一律不得在 httpapi 落地。不引入编排框架，`cmd/qimeng` 仍为唯一组合根。
**当前迁移与边界收口状态（Phase 7 收口）**：以等价业务包落实编排层，不要求固定 orchestration 目录。Phase 7（`P7-1`）已清空 `httpapi` 包中残余的最后 3 处事务所有权——`engagement.go`（单条浏览事件写入）下沉至 `eventstats`、`tags.go`（资产标签整体替换）下沉至 `mediawrite`、`recommendations.go`（推荐每日展示计数批量记账）下沉至 `recommendfeed`，`httpapi` 全包已实现零 `Begin`/`BeginTx`/`WithTx`（由 `internal/architecture/author_tx_boundaries_test.go` 遍历 `httpapi` 全部非测试 `.go` 文件以 AST 门禁锁定防回流）。服务端优雅关服先调用 `ShutdownSSE()` 释放活跃 SSE 长连接并拒新接入（503 `EVENTS_SHUTDOWN`），再执行 `http.Server.Shutdown`（`10s` 超时强关），随后并发共享新鲜 `10s` 上下文收敛 6 项后台任务（总上限 ≤`20s`），最后关闭工作池、上传会话、事件总线、库指标与数据库（详见 [server/README](../server/README.md#开发配置与核心工程契约)）。服务端包整理守住纯函数零 IO 边界（同步维护 `internal/architecture/purity_test.go` 与 `depguard`），优先合并细碎领域组，不为凑包数制造大范围搬移噪音；`authoredit` / `authorimport` / `mediawrite` / `thumbnailwarmup` / `ranking` / `discovery` / `statsread` 等清晰包界按收益务实保留（原 `D-14`）；原 `deviceapply` / `portablebackup` / `localsync` / `syncchannel` 已随 Phase 1 `P1-2` 退役删除，`maintenance` 队列已于 Phase 5 `P5-3a` 拆除（历史迁移 `0023` 按 ADR-0011 保留）。

边界不是口头约定，是**三层机器强制**（决策见 ADR-0010）：

1. **Go `internal/` 编译器边界**：所有业务包都在 `server/internal/` 下，Go 编译器保证仓库外任何模块无法 import——物理隔离第一层。
2. **depguard 两条红线**（`server/.golangci.yml`，golangci-lint v2.15.0 强制执行）：
   - `httpapi/gen`（oapi-codegen 生成接口层）只允许 `httpapi` 包引用；
   - 业务包与 sysmon **禁止反向依赖 `httpapi`**，唯一例外 `cmd/qimeng`（main 组合根，依赖注入只在 main 发生）。
3. **golangci-lint 门禁**：11 个 linter 进 CI server job 与本机 `make lint`，违规即失败（见 §10）。

额外边界回归：`internal/architecture` 用 Go AST 检查四个纯算法包（`recommend`/`stats`/`authoring`/`sourcematcher`）及 `perceptualhash` 的全部非测试源码（包括其他平台文件），纯算法包仅允许明确列出的内存算法/文本/时间标准包，`perceptualhash` 仅允许纯内存/图像标准库与 `golang.org/x/image/webp`（禁止 `os`/`os/exec`/`net`/`database/sql` 及其他业务包），防止经第三方或其他业务包绕入 IO；`author_tx_boundaries_test.go` 同时遍历 `httpapi` 全包非测试源码锁定零 `Begin`/`BeginTx`/`WithTx` 事务调用。Web 的 `tests/architecture.test.ts` 使用 TypeScript AST 检查 pages/components，禁止运行时 SDK 导入与直接请求，允许 SDK 纯类型及组件懒加载。两者分别随 Go/Web 测试进 CI；只证明列出的直接依赖约束，不是完整形式化纯度证明。

防漂移配套纪律：

- **SDK 生成物不入库**（ADR-0009）：`server/internal/httpapi/gen/*.gen.go`、`web/src/api/generated/`、`android/sdk/**` 全部 .gitignore；CI `sdk-chain` job 从 `api/openapi.yaml` 重建验证可生成。**AI 禁止手改任何生成物**——协议改动只改 openapi.yaml 后 `make sdk`。
- **迁移纪律**（ADR-0011）：schema 演进只经 golang-migrate **新增**文件（只加不改不删）；改/删既有结构走 expand-migrate-contract 两步迁移，禁止手改历史迁移文件与运行中的库。`tools/check_migrations.py` 对 PR base/push before 检查既有 SQL 文件不被修改、删除或改名，本机默认对 HEAD 检查暂存/工作区。

**文件一致性实现（2026-10-19，ADR-0039）**：`scanner/reconcile.go` 单独承载差集实时复核与事务合并；`filing/restore_intent.go` 负责从既有回收站meta读取未完成恢复路径索引及显式失效，供scanner在库锁内避让。filing路径层含文件系统链接检查，不再是纯词法函数；库内实际文件操作优先os.Root。上传会话记录已发布路径并封存源，跨根搬移的边界见SECURITY。上传/回收站现由 mediawrite 编排，未引入新框架。

## 6. 数据身份机制（adr/0004，本项目最重要的设计）

旧项目教训：「完整文件名做主键」在文件改名/移动/多目录同名时断链。本项目：

- **主键 = `asset_id`**（数据库生成，UUIDv7，终身不变）
- **路径是属性**（`library_id` + 规范化相对路径，唯一索引）
- **变更检测 = size + mtime**，不一致即重新探测元数据并清空旧 `content_sha256`（由后台补算重算）
- **内容哈希（Migration `0027`，Phase 4 D-08/D-09）**：`assets.content_sha256`（64 位小写 hex + 索引 `idx_assets_content_sha256` / `idx_assets_size_bytes`）与 `assets.content_version`（默认 1，乐观锁）；直传与分片上传在写暂存流时边写边算（零二次读盘），`ingest-local` 同盘移动按 `size_bytes` 预检撞表才算、未撞表毫秒级 rename 留 `NULL`，存量缺失项由 `hashbackfill` 单并发限速后台补算；同迁移预置 `file_intents`（in-flight 物理文件意图恢复表，D-10）与 `asset_merges`（同指纹合并审计/幂等回执表，D-11）
- **出处/角色真相化与库级媒体类型白名单（Migration `0028`，Phase 5 D-12/D-18）**：`assets.source_origin`（`inferred`/`explicit` 约束，默认 `inferred`）使人工/AI 显式标注在重扫、改名与引擎自愈中免疫覆盖；`asset_characters` 在迁移事务内升级为非空 `source_name TEXT NOT NULL DEFAULT ''`（存量回填 `COALESCE(assets.source, '')`）与复合主键 `(asset_id, source_name, character_name)`，重建 FTS 触发器并新增两组复合覆盖索引 `idx_asset_characters_source_char_asset` / `idx_asset_characters_char_source_asset`（由 `store/migration_0028_test.go` EXPLAIN 计划断言锁定）；同批为 `libraries` 新增可选列 `allowed_media_types`（`TEXT NOT NULL DEFAULT ''`，空=不限制，供上传/入库魔数硬拦截）
- **视觉感知哈希（Migration `0029`，Phase 6 D-13）**：独立新建 `asset_perceptual_hashes(asset_id PRIMARY KEY ON DELETE CASCADE, thumb_rel_path, dhash64, phash64, algo_version, computed_at)` 及索引 `idx_asset_phash_algo_asset`，不修改 `assets` 表；由 `phashbackfill` 仅经 `os.Root(dataDir/thumbs)` 纯 Go 解码 `1024px` 缩略图后台补算，供 `GET /api/v1/duplicates/similar` 只读聚类审阅
- **重复成对忽略（Migration `0030`，BL-DUP-3）**：独立新建 `duplicate_ignores(asset_id_a, asset_id_b, scope, content_version_a, content_version_b, created_at)`（`asset_id_a < asset_id_b`，`ON DELETE CASCADE`），支持同指纹与相似图双域成对人工允许，任一资产无损替换递增 `content_version` 自动失效重提示，绝不修改或删除真实资产
- **双域内置层级标签与隐标签（Migration `0031`，[ADR-0060](adr/0060-双域内置层级标签与动态自适应推荐.md)）**：`tags` 重建为 `scope`（`video` / `image`，动图归 `image`）、`parent_id`（`ON DELETE SET NULL`，硬上限 3 级）、`hidden`（`0/1`），唯一约束演进为 `UNIQUE(scope, name)` 并建索引 `idx_tags_scope_parent`；既有历史标签无损归入 `video` 池，`asset_tags` 与 `assets_fts` 触发器完整重建保留；`server/cmd/qimeng/import_tag_sidecar.go` 提供默认 `--dry-run` 的受控私有 sidecar 导入子命令（写入前自动 `0600` 在线热备）。
- **导出备份与外挂字幕目录拓扑不变量（D-19）**：导出备份（阅读/数据导出、作者镜像）与外挂字幕严格沿用既有「`<库根父目录>` 同级编号目录结构」（如 `1  阅读记录`、`4 作者`、`5  字幕/<库名>/...`），严禁另建分散或隐藏的新存储根路径（详见 [文件操作规则](domain/files.md)）
- **移动合并**：
  - App/API 主动移动 → 服务端直接改路径属性，标签/作者/统计/收藏全部无感保留
  - 用户绕过系统直接在 NAS 文件管理器移动 → 扫描器发现「旧路径消失 + 新路径出现 + size/mtime 一致」→ 自动判定移动并合并（启发式，可配置关闭）

## 7. 数据流模型（与旧项目的本质差异）

旧项目单进程零拷贝（直查库、直读文件，优化靠本地 IO）；本项目跨网络，**优化靠缓存设计与减少往返**：

- 列表永远服务端分页（cursor 式），客户端永不持有全库。查询先定页再装配，只投影实际消费字段；无额外筛选的日期页复用 mtime 索引，白名单之外回退完整筛选。首屏日期桶与总数合并扫描，未知日期不漏总数（ADR-0043；[性能范围](domain/filtering.md#查询执行策略与性能边界)）。不为本次提速新增缓存/失效链或索引。
- 统计热榜先按资产汇总事件再展开作者/标签关联；推荐默认宽流保留顺序聚合，显式媒体/COS 流按规模选择候选事件/标签读取或宽查询，全部合格候选仍送纯函数评分。计划选择在 store，推荐顺序缓存、分页装载及每日展示计数批量事务记账均在 recommendfeed；代价与基准见 [统计](domain/statistics.md#热榜查询策略与性能边界)、[推荐](domain/recommendation.md#16-输入装载策略与性能边界)（ADR-0044）。
- 排行由 ranking 编排：总榜装载累计热度键，周期榜装载窗口日统计/点赞键，完整合格候选送 recommend.RankTop；仅读返回页的元数据和累计卡片计数，摘要再校验存在/启用库/非 COS。并发变更允许短页，无跨查询快照承诺。见 [排行执行策略](domain/recommendation.md#排行执行策略与性能边界)。
- 缩略图：服务端预生成 + 标准 HTTP 缓存头（ETag/Cache-Control immutable），客户端 URL 直取
- 原图：直链 + HTTP Range（视频拖动无缝）。**查看永远发原件，不做任何按需缩放**（用户明确要求：点开就是原汁原味，超大图也全量传原图——2026-08-22 确认）
- 行为数据（浏览/点赞/收藏）客户端上报 → 服务端写 **ViewEvent 事件流**（只追加不修改，adr/0005）→ 统计从事件流聚合，口径变更可全量重算

## 8. 客户端矩阵与职责

| 端 | 技术 | 职责边界 |
|---|---|---|
| Web/PWA | React | 全功能：浏览/播放/上传/文件整理/管理/监控面板 |
| Android | Compose | 全功能：浏览/播放/上传（含系统分享接收，"手机采集端"主通道）/整理 |
| 桌面壳 | Tauri 2 连接模式（ADR-0020，`desktop/`，2026-09-16 交付） | 薄壳：记住服务器地址→开窗加载服务端 Web UI + 托盘/导航守卫；UI 零独立实现 |
| TV（后置） | 未定 | 协议已就绪，UI 另做 |

客户端可持久化登录/偏好配置、可控媒体缓存、离线事件队列与传输任务元数据；这些不构成第二份权威业务库（原 Android 内嵌单机形态已随 Phase 1 退役）。具体边界见各端 README 与领域专题。

## 9. 部署与运行环境

- **开发期**：PC 直跑（`make server-run` / `make web-dev`，见根 Makefile），媒体目录指向小样本库，手机同 WiFi 联调
- **验收期**：fnOS 虚拟机（VirtualBox 桥接）+ Docker Compose 部署，手机真机访问虚拟机 IP
- **生产期**：真 NAS 上 Docker 部署，compose 卷：`/media`（媒体库，可写但受控）、`/data`（数据库+缩略图+回收站，服务端私有）
- **远程**：Tailscale 隧道，服务端零改动（adr/0006）

构建/扫描的 Go 补丁版本统一读取 server/go.mod（当前 1.27.5）；golangci-lint 固定 v2.15.0，使用同一 Go 从源码构建，避免旧预编译工具无法读取新补丁导出格式。依赖 PR 仍须通过文档影响检查、构建和安全扫描，不按机器人身份豁免。

## 10. 工程基础设施

以下记录已配置的 CI 与合并/发布门禁，不要求每次编辑后手动重跑全套。任务内验证的选择、停止条件和本地/云端执行边界统一见[协作规范](../AI_README_FIRST.md#验证与交付)；不因此跳过必需门禁或修改现有工作流。**所有交付的“已完成”判定必须以当前 commit SHA 对应的云端实际通过 Run URL 为唯一凭证**，严禁以旧 SHA 或本地肉眼检查冒充已验证。

### 云端工作流矩阵（GitHub Actions）

| 工作流文件 | 触发方式 | 覆盖范围与门禁作用 |
|---|---|---|
| [`.github/workflows/codegen.yml`](../.github/workflows/codegen.yml) | 推送 `codex/codegen/**` 分支或 `gh workflow run codegen.yml --ref <branch>` | 运行 `sqlc@v1.31.1 generate` 与 `make sdk`，产出 `generated-sources` artifact（7 天保留）；回收后仅将 `api/sdk.lock` 与 `server/internal/store/db/*.sql.go`/`models.go` 提交入库 |
| [`.github/workflows/ci.yml`](../.github/workflows/ci.yml) | `push` / `pull_request` | 7 个核心作业：`openapi`、`server`（Go 测试 + `-race` + lint/depguard + AST 纯函数/零事务门禁）、`server-windows-filing`、`web`、`sdk-chain`、`android`、`desktop` |
| [`.github/workflows/docs.yml`](../.github/workflows/docs.yml) | `push(master)` / `pull_request` | 全量 `tools/test_*.py`、`tools/check_migrations.py`、`tools/check_docs.py`、Windows 审计与隐私单测 |
| [`.github/workflows/security.yml`](../.github/workflows/security.yml) | `push` / `pull_request` / 手动 | `privacy`、`go/npm/cargo-vulnerabilities`、`dependency-review` |
| [`.github/workflows/ai-api-pilot.yml`](../.github/workflows/ai-api-pilot.yml) | `pull_request` / 手动 | Go + stdio MCP 真实闭环集成测试与命名/研究回归 |
| [`.github/workflows/build-pc.yml`](../.github/workflows/build-pc.yml) | `push` / 手动 | 输出 PC Windows `qimeng-server.exe` + `web-dist/` 与 `release-manifest.json`（`pc-windows-amd64`，7 天保留） |
| [`.github/workflows/build-apk.yml`](../.github/workflows/build-apk.yml) | 手动 `workflow_dispatch` | 输出纯客户端轻量签名 Release APK（`app-release-apk`），以单测 + `lintRelease` 为上传阻断门禁 |
| [`.github/workflows/build-desktop.yml`](../.github/workflows/build-desktop.yml) | 手动 `workflow_dispatch` | `windows-latest` 先跑 `cargo test --locked`，再 `npx tauri build --bundles nsis` 输出 `desktop-windows-x64` 候选包 |
| [`.github/workflows/build-nas.yml`](../.github/workflows/build-nas.yml) | 手动 `workflow_dispatch` | 输出 `linux/amd64` 与 `linux/arm64` 静态二进制、`web-dist/`、`deploy/` 清单与 `release-manifest.json`（`arm64` 经 QEMU 核验 `-version`） |

- **CI（GitHub Actions，`.github/workflows/ci.yml`）七 job**，push/PR 全绿才许合并：
  1. `openapi`：redocly 协议校验（error 失败，warning 不阻塞）
  2. `server`：Linux runner 上重建 Go 接口层 → golangci-lint（静态检查 + depguard 模块边界）→ go vet → go test（-race）→ 两万合成记录的扫描路径索引基准（仅索引构建）→ go build
  3. `server-windows-filing`：Windows 原生 runner 上运行 filing/scanner/config/thumbnail/thumbnailwarmup/mediawrite 包测试及隔离启动脚本回归，覆盖文件操作、fsnotify 生命周期/身份保护、配置和缩略图资源边界；不代表真实网络盘验收
  4. `web`：npm ci → openapi-ts 重建 TS 客户端 → knip → tsc --noEmit → oxlint → npm run build → npm test（vitest，ADR-0017）→ 锁定 Playwright/Chromium 的合成 API 浏览器交互回归
  5. `sdk-chain`：`make sdk` 三端生成链可重建（生成物防漂移的结构性门禁，ADR-0009）
  6. `android`：复用 sdk-chain 生成的 android/sdk → temurin 21 + gradle wrapper 缓存 → assembleDebug + Debug 单测 + core:model:test + Debug/Release Lint；Release 出包同样以单测/Lint 成功作为候选包上传前提
  7. `desktop`：Tauri 2 壳 cargo test + build（windows runner + rust-cache，debug 链不出安装包；第四端门禁，ADR-0020，2026-10-03 补）
- **安全与文档流水线**：安全行为用例仍随 server 的 go test 运行；`security.yml` 另做 govulncheck、Web/desktop npm audit、桌面 Cargo audit 及 PR dependency-review（high 起阻断），`docs.yml` 检查链接/ADR/归档/入口/Actions 固定与权限、PR 专题同步。配置已落地不等于本地/远端扫描全绿；当前结果见 HANDOVER。所有外部 Actions 固定完整 SHA，顶层 contents: read，checkout 不保留写凭据。
- **手动多端云端出包流水线（仅按需触发，不增加日常 PR CI 耗时）**：
  - [`.github/workflows/build-pc.yml`](../.github/workflows/build-pc.yml)：Windows `amd64` 服务端（`qimeng-server.exe`）+ `web-dist/` + `release-manifest.json`（artifact `pc-windows-amd64`，7 天保留）。
  - [`.github/workflows/build-apk.yml`](../.github/workflows/build-apk.yml)：手动 `workflow_dispatch` 输出纯客户端轻量 Release APK（`app-release-apk`），以 `testDebugUnitTest` + `:core:model:test` + `lintRelease` 为上传阻断门禁。
  - [`.github/workflows/build-nas.yml`](../.github/workflows/build-nas.yml)：手动 `workflow_dispatch`（可选 `all` / `amd64` / `arm64`，默认 `all`），在 `ubuntu-latest` 重建 Go/Web 接口层与构建后静态交叉编译（`CGO_ENABLED=0 GOOS=linux GOARCH=<arch>`），装配 `web-dist/`、`deploy/{Dockerfile,config-docker.yaml,docker-compose.yml,docker-compose.hardened.yml}` 与 `release-manifest.json`（`arm64` 经 `qemu-user-binfmt` 仿真核验 `-version`），输出 `nas-linux-amd64` / `nas-linux-arm64`（7 天保留）。
  - [`.github/workflows/build-desktop.yml`](../.github/workflows/build-desktop.yml)：手动 `workflow_dispatch`，在 `windows-latest` 先跑阻断门禁 `cargo test --locked`（`desktop/src-tauri`），再运行 `npm ci` + `npx tauri build --bundles nsis` 输出 Windows 桌面壳 NSIS 候选安装包 `desktop-windows-x64`（7 天保留，不含自动更新器，规避中文 `productName` 的 WiX `LGHT0311` 代码页问题）。
  - 以上流水线产物**仅为候选产物**，正式部署/使用前须核对同一 commit SHA 的完整 `ci.yml`/`security.yml`/`docs.yml` 门禁，并在对应 PC/真机/Windows 桌面/目标 NAS 硬件完成实机验收。
- **镜像构建**：`make docker-build` 构建 amd64 镜像（debian-slim + ffmpeg + 静态二进制 + SPA，deploy/Dockerfile），2026-09-22 fnOS 虚拟机彩排记录保留；`build-nas.yml` 已提供 `linux/amd64` 与 `linux/arm64` 候选静态包与部署清单导出，但当前无 NAS 硬件，未来设备须另行镜像构建与实机验收；基础镜像已固定清单 digest
- **依赖更新**：按用户最新要求恢复 Dependabot 每周版本升级及自动安全升级 PR；每个更新配置（生态 + 目录）最多 1 个常规待处理 PR，只自动提出候选，人工审阅且当前 head 完整门禁通过后才合并，不启用自动合并。漏洞告警和安全 CI 保留，规则见 SECURITY（`ADR-0047` glib 临时补丁已随 `tauri 2.13.0` 升级至上游 `glib 0.22.11` 整件退役）。
- **Makefile 一键命令**：`make docs-check / sdk / lint / server-run / server-test / web-dev / web-test / docker-build`（lint = redocly + golangci-lint + TS 三连）
- **版本策略**：API `/api/v1` 前缀；镜像 tag 当前手动（qimeng-media:1.0），semver 规则随 CI 镜像 job 一并落定

## 11. 数据迁移与表示一致性

SQLite 业务库默认 WAL/FULL（ADR-0048），以每次提交同步 WAL 换取提交持久性；连接池新连接和重连均由 DSN 保持。SQLite 主库及已存在的 `-wal`/`-shm` 伴生文件、热备快照本体与 `.sha256`、离线恢复落盘库与 `pre-restore` 保护备份均收紧至 `0600`，`DataDir/backups/` 备份目录收紧至 `0700`（不支持 POSIX 权限的挂载卷或 Windows 降级记 Warn 不阻断；未来 NAS 实机权限待复验）。原件/回收站 meta 与 DB 不因此成为跨系统原子事务，真实掉电/设备验证单列。

原跨端便携 JSON 迁移（`qimeng-backup` 与 `portablebackup` 包）已于 Phase 1 `P1-2` 退役；现行灾备与跨机迁移统一采用本地 SQLite 在线热备快照（`VACUUM INTO` + `.sha256`）与 `qimeng-server restore-snapshot` 离线恢复命令（见 [恢复指南](RESTORE.md) 与 [备份快照 API](api/backup.md)）。历史迁移 `0001`–`0031` 与已迁入事件身份原样保留（后续新增从 `0032` 起连续只增），历史跨端规则留档见 [迁移专题](domain/migration.md)。

eventstats 编排在写事务内读取真相并重建派生统计；stats/materialize 保持纯函数。回收站恢复在原资产事务内调用单资产重建；缩略图表示版本贯通 URL/磁盘/客户端预取，规则见 [缩略图专题](domain/thumbnails.md)。
## 外部 AI 接入平台与维护执行面

用户按 ADR-[0051](adr/0051-外部AI维护与标签隐私.md)、[0052](adr/0052-外部AI维护需求修订.md) 确认外部工具、规则包、持久后台执行与本地维护权限方向；2026-11-07 统一下发[外部 AI 接入平台统一任务书 V2](AI_PLATFORM_TASKBOOK.md)，并以 ADR-[0056](adr/0056-独立AI接入平台架构.md) 冻结分层。原[外部 AI 维护任务书](history/AI_MAINTENANCE_TASKBOOK.md)与 [P0 底稿](history/AI_MAINTENANCE_P0.md)转为历史需求来源，不再作为并行执行清单。

```text
外部 AI（Codex / 其他工具型 AI / 未来模型）
        │  CLI / MCP stdio（可选未来 HTTP：独立契约，不入三端 OpenAPI）
        ▼
独立 AI 工具层  tools/ai_maintenance/（Python 3.13 标准库，可独立启动/更新）
  rules.json 规则源 → rulepack/context 能力核对 → tool registry
  → plans/确认/执行/回读 → 结构化报告；凭据只在此进程环境
        │  正式业务 API /api/v1（管理员 Bearer 由可信执行端持有）
        ▼
Go 业务核心（领域服务唯一实现：作者、文件、备份、研究网关）
        ▼
SQLite / TXT / 媒体文件 / 备份

Web / Windows / Android ──→ 同一 /api/v1（不强制经过 AI 工具层）
```

边界（ADR-0056）：

- **两层接口独立**：AI 工具名/参数/工作流/版本可独立演进；主 API 仍由 [OpenAPI](../api/openapi.yaml) 定义。AI 工具层只做适配、计划、安全与核验，不复制业务规则，不直写 SQLite/TXT，不建第二事实。新增普通 AI 工具不改三端。
- **规则与版本分离**：规则源 `rules.json` + 生成器 `rulepack.py` + CLI/MCP 共用同一 dispatch；平台版本、工具契约版本、规则包版本、OpenAPI 来源指纹各自独立；工具按声明的端点+方法+字段独立核对，缺失即 unavailable/incompatible，路径存在不等于可用。
- **受控写入**：查询现状 → 生成计划（影响数量/旧新值/证据/前置版本/指纹/幂等键/预期回读）→ 确认 → 正式 API 执行 → 回读 → 结构化报告；作者链复用既有原子合并端点与档案 revision 语义，人工字段优先保护；高风险操作先预览影响。工具层声明权限不等于服务端已实现最小权限，正式开放 AI 写入前仍需评审受限凭据或不可绕过的执行端隔离。
- **维护任务队列（Phase 5 已退役）**：原 `server/internal/maintenance` 与 `/api/v1/maintenance/*` 异步队列/执行器通道已于 Phase 5 `P5-3a` 按 `D-02` 正式拆除（日常维护由对话 AI 通过 19 个高内聚 MCP 工具直调 Go 权威原语完成）；历史迁移 `0023` 三表按 ADR-0011 原样保留，存量 `maintenance.*` scope 由 `aiauth` 平滑剥离并记 Warn，详情见 [maintenance API](api/maintenance.md)。
- **跨设备结果包（Phase 1 已退役）**：原 `server/internal/deviceapply` 与 `/api/v1/device/apply-tasks` 已随 Phase 1 `P1-2` 移除；历史表迁移 0024/0026 按 ADR-0011 保持不变，详情留档见 [device API](api/device.md)。
- **两代备份布局**：维护目录统一为 `当前/` 与 `上次/`（各含作者资料与完整备份及独立摘要）；服务端作者镜像按已配置 path 的祖先目录命名（`当前`/`current`）推导上一代 `上次`/`previous` 同根兄弟路径，推导失败保持旧 flat3 三代语义并保留回退；Web/Android 使用同一约定；旧布局迁移只读核对+复制，不自动删除历史文件。
- **组图命名与作品编号**：作品编号按作品递增、组内页码独立（`作品名 11 (1).ext` … `11 (n).ext`，一组只占一个作品编号）；命名解析是共享 Go 纯函数（文件族/主编号/页号），AI 工具层负责计划、预览与执行校验；写入后回读实际文件名，服务端自动改名不得当作成功。组图内部页码不进入作品编号序列。
- **搜索语义**：共享 Go 搜索层对「名称 + 合同编号」按独立数字段匹配，`(n)` 定位组图页码；非数字关键词保持既有文件名/文件夹/标签/作者/角色/出处多字段子串搜索；Web/Android 使用同一 API 语义，客户端不重复实现匹配规则。
- **研究边界**：本地历史探针退役；Go provider/Lens 网关为可选能力且默认关闭；不为 Fake-IP 放行地址段、不放宽 SSRF、不新增默认外网抓取；Lens sidecar 未使用不自动运行。外部 AI 自身联网研究优先，结果只通过受控业务工具写入。

实施状态（已验证/已安装分开记录，详见 [HANDOVER](HANDOVER.md)）：独立 AI 工具层现已演进至 `3.0.0 / 4.0.0 / 2026-12-26.1`（19 工具 + 11 场景 `guide(scene)`，内置纯标准库 Keep-Alive HTTP/HTTPS 连接池、双域层级标签树查询 `library.manage(action='tags')` 与 13 根防打散引导、写后即时 `nextAction` 闭环与 `EVOLUTION_GUIDE.md` 分级自进化规范、受控作用域打标 `asset.update`/`asset.ingest`，以及 `runtime-endpoint.json` `instanceId` 与确定性备选端口池匿名探测），原 Go 维护 worker 与设备结果包通道已分别于 Phase 5 / Phase 1 退役；现行边界与工具契约见 [AI 平台现行任务书](AI_PLATFORM_TASKBOOK.md) 与 [工具手册](../tools/ai_maintenance/README.md)，真实新模型盲测、NAS 执行器与真机整理仍待现场验收。

### 维护任务账本与设备结果包（历史表保留，代码与端点已退役）

migration 0023 对应的 `maintenance_jobs`/`maintenance_steps`/`maintenance_artifacts` 历史表按 ADR-0011 原样保留不改不删，原 `server/internal/maintenance` 包、Go worker 与 `/api/v1/maintenance/*` 端点已于 Phase 5 `P5-3a` 按 `D-02` 正式退役移除（详见 [maintenance API](api/maintenance.md)）。同理，原 migration 0024/0026 对应的 `device_apply_tasks`/`device_apply_segments` 历史表按 ADR-0011 保留不改，服务端 `deviceapply` 包与 `/api/v1/device/apply-tasks*` 端点已于 Phase 1 `P1-2` 退役移除（详见 [device API](api/device.md)）。
