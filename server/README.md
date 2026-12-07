# server - Go 服务端开发入口

> Go 模块化单体；当前模块和依赖边界见 [ARCHITECTURE §5](../docs/ARCHITECTURE.md#5-服务端模块边界serverinternal)。只读本次影响模块，不默认通读 ADR。

## 定位任务

| 工作 | 入口 |
|---|---|
| 组合根/装配 | cmd/qimeng/；配置 → 模块装配 → HTTP；含本地管理子命令 `ai-client` 与离线恢复子命令 `restore-snapshot` |
| 协议/请求适配 | internal/httpapi/；先查 OpenAPI 与 API 专题 |
| 领域纯函数 | recommend、stats、sourcematcher、authoring；先查领域专题 |
| 持久化 | internal/store/、migrations/；ADR-0011 迁移纪律 |
| 扫描/身份合并 | internal/scanner/；ADR-0004、0039 |
| 文件操作/恢复意图 | internal/filing/；SECURITY 文件边界、领域 files |
| 移动/改名 | internal/mediawrite/move.go；先文件后库行、冲突拒绝、失败无覆盖回滚，根内改名保护在 filing/move_root.go |
| 回收站/恢复/清扫 | internal/mediawrite/trash_*；HTTP 只协议适配，filing 保留低层路径/意图机制 |
| 推荐流装载 | internal/recommendfeed/；限容量 ID 顺序快照跨页共享、取页重新校验资格；双 seed 启动预热仅本轮复用输入和 seed 无关准备，独立评分；返回原始下一 offset（-1 到底），短页不截断续页，见推荐专题与 ADR-0046 |
| 排行页装载 | internal/ranking/；专用热度键 → recommend 纯函数选页 → 当前页元数据/累计计数，见推荐专题 |
| 作者 TXT 导入/保护/重建 | internal/authorimport/；跨手动入口复用事务，片段存取在 authorattach |
| 作者编辑用例 | internal/authoredit/；词表预填/来源区替换/作者建改删/资产作者替换六用例的单事务编排，Commit 成功后才刷新镜像（2026-10-24 Q1 事务下沉）；HTTP 只协议校验与哨兵映射 |
| 统计只读装载 | internal/statsread/；总览/趋势/榜单/浏览回顾共用窗口；日/类型/来源聚合及精确全量数，stats 仍为纯函数 |
| 事件统计编排 | internal/eventstats/；事务内读真相/重建，stats 保持纯函数（ADR-0040） |
| 上传/入库 | mediawrite 负责编排直传、分片会话创建/完成、本机直接入库与共用建索引；uploadsess 管分片会话 |
| 后台 I/O 调度与哈希补算 | internal/bgbudget/（P0/P1/P2 三级让路与流式限速）、internal/hashbackfill/（存量 SHA-256 单并发限速补算 Worker）、internal/perceptualhash/（纯 Go 缩略图 dHash/pHash 与有界 MIH 相似聚类）、internal/phashbackfill/（P2 缩略图感知哈希后台补算 Worker） |

此表是定位入口，完整包职责只维护在架构边界表。HTTP 路由使用标准库 ServeMux，废弃的 M0 初始化清单不再适用。

## 开发与验证

作者AI查询使用正式 `GET /api/v1/authors/query`：SQL执行显示名/ID检索与稳定keyset
分页，默认20条、最多100条，游标绑定过滤词；紧凑结果避免关联聚合和客户端全量
筛选。旧 `/authors` 数组接口仍服务既有客户端。协议与语义见[作者专题](../docs/api/authors.md)，
生成来源与实际验证状态见 HANDOVER；查询代码依旧由固定版本sqlc云端生成。

作者离线头像随附属档案持久化，普通资料JSON排除图片正文；认证头像接口优先读本地图，头像来源变更同时清图。历史跨端 v2 备份兼容口径与已退役端点说明见[迁移专题](../docs/domain/migration.md#作者公开档案)。

作者公开档案由`internal/creatorprofile`承接，HTTP只适配协议、main显式装配与取消收齐维护任务。复用kv_settings独立JSON键，0021删除资料、0022推进独立持久版本墓碑，避免删除后同ID重建的迟到写入；无既有索引变化。刷新只产生待审候选，RSS/Atom才可追踪动态；认证头像代理和请求预算见[安全专题](../docs/SECURITY.md#作者公开资料出站访问)，协议/备份见[作者API](../docs/api/authors.md#作者公开档案与维护)。HTML解析采用[官方HTML5 tokenizer](https://pkg.go.dev/golang.org/x/net@v0.59.0/html)，沿用依赖图版本v0.59.0，不升级crypto/sys；不以XML或自造正则解析网页。公开页不等于平台API，不承诺受限资料可读。

仓库根 `make server-run`、`make server-test`、`make lint`，具体目标以 Makefile 为准；这些是命令用途，不是每轮全量运行清单。执行位置和验证范围见[协作规范](../AI_README_FIRST.md#验证与交付)：构建/自动测试走云端，局部变更验证受影响行为，广泛服务端影响才扩至 `go test ./...`；文件平台行为需对应 CI/目标环境。生成接口层不可手改；SDK 生成见根入口。

事务正常结束的 ErrTxDone 与真实回滚失败区别处理；响应已开始后的写失败只留日志，不重复响应或重试业务。复制/数据库打开失败中的关闭错误与主错误保留在同一错误链，不能用注释豁免吞错。

推荐共享冷算的完成信号须在本轮共享登记移除后发布；失败或超预算不缓存的结果不能被随后新请求复用。真正重叠的请求仍共享结果，取消/关闭与预算边界见[推荐专题](../docs/domain/recommendation.md#14-排序后处理既有机制必须保留)。

测试只用临时数据库、合成媒体、临时目录及隔离端口，禁止写入 8420 真库。扫描差集/恢复/续传失败重试边界见 [文件规则](../docs/domain/files.md) 与 [SECURITY](../docs/SECURITY.md)，便携v2与v1退役边界见 [迁移](../docs/domain/migration.md)。

## 缩略图回填

同一有界回填主管会补齐缺失的静图/动图尺寸，包含已有缩略图的旧资产；常见格式只读图片头，其他格式复用后台优先准入的受限ffprobe。候选分页256项，已知尺寸不再打开原件；仅覆盖进度查询不读原件、不写元数据。测量前后核对原件，写入只更新同库/同根/同路径/同size+mtime/同updated_at的缺失尺寸，不改源时间与业务身份；一轮合并发库变更刷新，停机等待主管退出后再关库。规则与边界见[缩略图专题](../docs/domain/thumbnails.md#图片尺寸后台准备)。

队列/外层集合/单表示生成共用256个不同缓存路径预算，外层集合元数据亦有界；后台新增表示最多255，为新前台保留1格，同键加入不另计数。前台准入最多60s且可取消，后台满载维持 ErrQueueFull 重试；已接纳任务使用服务生命周期。Close 同时关闭准入、取消外部进程和闸等待、收齐工作池与两层续生体，默认最多60s并报告超期；画质、抽帧、键和 HTTP 响应码不变。

`thumbnail` 自策略 `v5`（D-05）起全库统一生成唯一 `1024px` 单档（WebP 质量 85，缺失 libwebp 降级 mjpeg q2），所有 `sm`/`md`/`lg` 请求均归一至同一物理缓存、同一单飞组与同一格预算；视频探测与抽帧在 `-protocol_whitelist file` 基础上增加 4 KiB 受限魔数头嗅探（`os.OpenInRoot` 只读常规文件），修复 `.mkv` 伪装 `.mp4` 等容器与扩展名错配问题。后台预热工作池并发默认与 `runtime.NumCPU()` 解耦为机械盘友好的低并发上限：

| YAML thumbnail 字段 | 环境变量 | 默认/校验与边界 |
|---|---|---|
| warmup_concurrency | QIMENG_THUMBNAIL_WARMUP_CONCURRENCY | 2（机械盘友好）；范围 1–16，环境变量越界/非整数拒启，YAML 缺省兼容旧 `workers`、超上限收敛 |
| long_side | — | 0（回落单档规范像素 `SizeDefault=1024`） |
| warmup_delay | QIMENG_THUMBNAIL_WARMUP_DELAY | 60s（开机静默窗，0 关闭） |

`thumbnail` 统一合并前台/后台的同表示生成，拿到生成闸位后再查缓存；`thumbnailwarmup` 负责有界资产/库/全量待办（256 范围键，超限提升；对账起点至少间隔 30s）、开机/独立周期全量回填、覆盖进度与全量孤儿缓存对账（`EstimateOrphans` 只读估算 / `ReconcileOrphans` 安全清理；`os.OpenRoot(dataDir/thumbs)` 限定且禁跟符号链接，完整分页快照 + 在途租约 + 5 分钟宽限窗三重避让，全量回填成功后按 1 小时冷却周期自动回收历史旧缓存），HTTP 只做生命周期及响应映射。候选按 ID 每页 256 条，已缓存资产仅检查扫描元数据对应的单档文件，缺图时校验安全路径后流式投递，队列满时可取消背压重试；生成侧保留多核前台余量，单核优先前台等候者，同表示后台任务可被提升，进程级总并发仍受 GOMAXPROCS 限制。覆盖口径、扫描延迟及优先调度边界见[缩略图专题](../docs/domain/thumbnails.md#回填与并发)。

内部 events.LibraryChangeScope 不进入 SSE Payload：已知单资产变更使用 ID 点查，扫描等使用单库游标，信息缺失退全量。范围查询同样校验启用库；缺图仍作根内/链接检查，生成侧仍复核原件版本。局部结果不发布全库覆盖数，进度计算等待闸可取消，旧快照不能覆盖新快照。范围预算及失败重入见缩略图专题。

## 媒体库后台扫描

并行轮询的每个单库任务独立经`safego.Run`恢复panic并记录错误，正常释放扫描名额；单库失败不取消其他库，下一轮可重试。

防抖合批回归用标准库[testing/synctest](https://pkg.go.dev/testing/synctest)虚拟时钟驱动真实接收器，严格核对末次事件重新计时、窗口前不发布、窗口后仅一批；真实文件监听另验最后一次写入内容和单一资产身份，不把Sleep的最短等待误当作调度间隔上限。仅测试隔离，不改变生产防抖窗口或扫描入口。

后台主管启动已有启用库监听，每 30 秒只查库列表，管理新增/移除、启停切换、根路径变化和失败重试；同根注册失败至多每 5 分钟重试，避免句柄上限下反复遍历。删库或停用库（`enabled=false`）时立即通过 `CancelLibraryScan(libraryID)` 非阻塞取消该库在途全量扫描（含准入排队、遍历探测与对账）与动态监听，不影响其他正常库，且停用库自动跳过后续轮询与监听直至重新启用。监听注册后先对账一次，补停机和注册窗口内的变化。已有文件的写事件只查该路径并比较 size/mtime；新增、删除、改名和目录整体移入的事件合并后整库对账，保留移动合并身份及关联数据。事件接收与处理分离，同库只保留一个有界待处理批次；通常等 300ms 静默后处理，连续写入最长合并 30s，避免拷贝大视频时反复全扫或探测；后台全量扫描跨库串行，避免同时装载大快照。API 手动扫描仍保留按库并发语义。

| YAML scanner 字段 | 环境变量 | 默认/兜底 |
|---|---|---|
| poll_interval | QIMENG_SCANNER_POLL_INTERVAL | 5m；非正值回落默认，启动生效 |
| watch_enabled | QIMENG_SCANNER_WATCH_ENABLED | true；false 时仅轮询，启动生效 |

文件监听可能在网络挂载上静默失效，所以注册成功不代表事件可靠，默认不自动延长轮询。确认本地监听可靠且能接受漏事件后更晚发现时，可显式设置如 `30m`，全量轮询次数由每小时 12 次降为 2 次；这是延迟与 I/O 的取舍，不是自动性能保证。应用上传即时入库、手动扫描不等此周期。配置值格式非法会报错；关闭监听不关闭轮询。

扫描仍逐目录/媒体文件读取元数据，整轮快照只装载 asset_id/rel_path/size_bytes/mtime/updated_at 五列；路径索引仅保存快照下标，短提交锁内重新读取完整实时行。保留整库差集视野、未变文件零逐项 SQL、size+mtime 与 updated_at 复核、候选 tie-break 和部分失败保护。完整行查询保留给其他调用者；没有 schema/索引变化。`BenchmarkScanSnapshotLoad` 对比相同两万合成行的 SQL 装载与索引构建，与只测索引及完整扫描的口径分开。`BenchmarkScanSnapshotIndex` 以两万合成记录比较旧索引与新索引，只测索引构建的时间/分配，不包含 SQL、磁盘遍历或探测。云端 CI 运行该基准以及 Linux race、Windows 原生扫描回归；实库/NAS 性能须另验，不能从索引比例推算整个扫描加速比例。日志级别和耗时字段见 [监控](../docs/OBSERVABILITY.md#日志)。 首轮 f9ed404b 的[云端基准](https://github.com/Surtr42u/qimeng-media/actions/runs/40108840986/job/120916094406)三轮中位数为 3.267ms→0.754ms、额外分配 7,273,733B→873,728B（约减少 88%），分配次数 20,065→65；硬件/缓存与整库成本不包含在该比例内。

推荐顺序的请求等待可取消，计算不再依附首个 HTTP 请求。服务最多同时接纳 min(2,GOMAXPROCS) 个不同键，同键共享，其他请求可取消地等候准入；main 在 HTTP 停接后、关库前调用 CloseRecommendCache，取消 SQL 并收齐已接纳计算。结构失效继续只阻止旧结果发布，不使共享前台收到预热中止错误；无新增响应码、公式或 TTL 变化。

### 自动与手动扫描并发

客户端scan.workers=0为默认自动模式：按runtime.GOMAXPROCS可用CPU额度的一半、可用内存每512MiB一个扫描预算，保守取较小值并限制1–8库；读取资源失败回退1库。该预算是个人设备的保守估计，不是磁盘吞吐基准或内存硬预留。手动1–32库。每次准入读取持久化值，手动/轮询/监听共用可取消闸门，降低上限不取消正在运行的任务；轮询也并行调度多个库。单库处理顺序、差集完整性与身份复核不变。

## 库文件指标刷新

上传/回收站/恢复及 library.changed（含后台扫描、监听和库操作）只投递一个脏位；mediawrite 单 worker 在首个信号后一秒合并查询，不因连续通知滑动延期。开机立即查询，查询期间的新变更留到下一轮；单次仍限三秒，失败保留上次 gauge 并按相同节奏重试，不改变业务成功结果。main 显式启动，关闭时取消并等待在途查询后才关数据库；无变更不执行轮询 SQL。计数继续从数据库分组真相读取，不靠内存加减估计。

## 数据库持久性

业务库通过 `store.Open` 使用 WAL/FULL，每条池连接和重连均带同步设置。收藏/事件不能由媒体重扫恢复，默认优先持久性；代价、基准和硬件边界见 [ADR-0048](../docs/adr/0048-SQLite提交持久性优先.md)。

## 上传与存储预算

mediawrite 把完成凭据与资产行同事务提交（migration 0020），七天内重放结果；uploadsess 只管理未完成会话、预留预算和分片生命周期，不持有业务资产真相。源修改时间在库内预置文件发布前应用。协议/兼容边界见 [上传 API](../docs/api/files.md#上传任务重放源时间与容量adr-0049)。

| YAML upload 字段 | 环境变量 | 非正值/缺省回落 |
|---|---|---|
| max_sessions | QIMENG_UPLOAD_MAX_SESSIONS | 32 个活动分片会话 |
| max_temp_bytes | QIMENG_UPLOAD_MAX_TEMP_BYTES | 8 GiB；活动声明总量加孤儿分片实际大小 |
| min_free_bytes | QIMENG_UPLOAD_MIN_FREE_BYTES | 256 MiB；上传前和 readyz 的卷余量下限 |

环境变量必须为正整数；配置启动生效，不加入客户端设置页。单文件max_bytes及设置页大小限制已退役，不再按min收紧；声明长度/可用空间校验与分片暂存总预算保持。直传每8MiB复核安全余量并在失败时清理临时件。预算不包含目标卷临时复制、直传临时件或其他进程占用，空间预检不等同于磁盘预留。readyz 只读检查，healthz 不受存储状态影响。

### 本机直接入库读根

`POST /api/v1/libraries/{libraryId}/ingest-local` 只接受落在配置读根内的源文件；空配置 = 端点一律拒绝（默认关闭）。

| YAML ingest_local 字段 | 环境变量 | 含义 |
|---|---|---|
| read_roots | QIMENG_INGEST_LOCAL_ROOTS | 允许作为入库源的绝对目录列表（逗号/分号分隔）；判定含 `..` 与符号链接逃逸拒绝 |

与 AI 平台 `QIMENG_AI_READ_ROOTS` 各自独立配置（服务端不读 AI 进程环境）。同分区 rename（按 `size_bytes` 预检撞表才算 SHA-256，未撞表留空交后台补算）、跨分区复制+摘要复核后删源、目标不覆盖等边界见 [上传 API](../docs/api/files.md#入库通道选型与本机直接入库2026-11-28)、[文件规则](../docs/domain/files.md) 与 [SECURITY](../docs/SECURITY.md#本机直接入库ingest-local2026-11-28)。

### 后台 I/O 让路与存量 SHA-256 / 感知哈希补算（hash_backfill，Phase 4 D-08 / Phase 6 D-13）

进程内 `bgbudget` 协调 P0 前台直链/列表详情（无锁原子记录）、P1 缩略图预热（前台 5s 活跃窗降并发 1 + 步进退避）与 P2 存量 SHA-256 / 感知哈希补算（严格单并发 + 流式读限速；遇扫描、缩略图忙碌或前台 10s 内活跃即暂停让路）。感知哈希补算（`internal/phashbackfill`）复用 `hash_backfill.rate_mbps` 限速与 `thumbnail.warmup_delay` 开机静默窗，仅经 `os.Root(dataDir/thumbs)` 纯 Go 解码 `1024px` 缩略图（引入 `golang.org/x/image/webp`，无 CGo），不读原件、不启 `ffmpeg`，进度经 `GET /api/v1/system/phash-backfill` 与 `SystemStatus.phashBackfill` 暴露。

| YAML hash_backfill 字段 | 环境变量 | 默认/校验与边界 |
|---|---|---|
| rate_mbps | QIMENG_HASH_BACKFILL_MBPS | 50（单位：MiB/s）；范围 1–500，环境变量越界/非整数拒启，YAML <=0 回落 50、>500 收敛至 500 |

### 研究流水线配置（research）

研究流水线默认关闭（`research.enabled=false`，见 [ADR-0053](../docs/adr/0053-研究流水线API集成.md)）。provider 网关与 Lens sidecar 独立配置，绝不继承系统代理环境变量（`HTTP_PROXY`/`HTTPS_PROXY`/`ALL_PROXY`）：

| YAML research 字段 | 环境变量 | 默认/校验与边界 |
|---|---|---|
| enabled | QIMENG_RESEARCH_ENABLED | false；关闭时 context 仍可读，查询/Lens 返回 503 |
| sidecar_endpoint | QIMENG_RESEARCH_SIDECAR_ENDPOINT | 空；仅 `http://127.0.0.1:<port>` 或 `http://[::1]:<port>`（不受代理配置影响） |
| sidecar_token | QIMENG_RESEARCH_SIDECAR_TOKEN | 空；配置 endpoint 时必填，仅从 env 或忽略的 `*.local` 注入 |
| provider_proxy | QIMENG_RESEARCH_PROVIDER_PROXY | 空（直连 + 公网 IP 校验）；非空仅允许 `http`/`https`/`socks5`/`socks5h` 且含主机与端口，禁 path/query/fragment；不可达时严格 fail-closed 绝不静默直连，日志与错误脱敏 `userinfo` |
| evidence_dir | QIMENG_RESEARCH_EVIDENCE_DIR | 空（回落 `DataDir/research-evidence`） |
| lens_per_hour / lens_per_day | QIMENG_RESEARCH_LENS_PER_HOUR / QIMENG_RESEARCH_LENS_PER_DAY | 20 / 100（正整数，进程内 UTC 窗口预算） |
| provider_per_minute | QIMENG_RESEARCH_PROVIDER_PER_MINUTE | 20（单 provider 每分钟预算） |

详细契约与安全边界见 [研究 API 专题](../docs/api/research.md) 与 [SECURITY](../docs/SECURITY.md#研究-provider-网关出站与显式代理边界adr-00532026-11-30)。

HTTP入口的应用流量计数由单个Server持有，原子累计实际读取/写出的正文，经SystemStatus的appRxBytes/appTxBytes提供；保留全机net字段，计量与ReaderFrom/Flusher边界见[监控](../docs/OBSERVABILITY.md#影库服务流量范围)。

## 构建身份

完整CI的FFmpeg依赖准备使用Ubuntu官方archive源替换runner的Azure镜像，覆盖普通源文件及mirror+file使用的apt-mirrors列表；检查无Azure残留并输出下载计划，保留APT签名校验，仅安装必需依赖并检查ffmpeg/ffprobe均可执行。IPv4下载、30秒连接/数据超时和2次重试、单步8分钟上限用于避免镜像慢下载耗尽45分钟服务端检查预算。任何依赖准备失败仍阻断后续门禁，不降级或跳过race/静态检查；配置仅作用云端runner，不修改日常服务器或生产镜像的软件源。

日常 PC 出包走 [.github/workflows/build-pc.yml](../.github/workflows/build-pc.yml)：手动触发或推送 `codex/build-pc/**` 专用分支，在 Windows runner 生成 Windows amd64 服务端、Web 和发布清单，下载后由 AI 核对同一提交的完整门禁并整体部署。根目录三份启动 bat 共用 `_server-common.cmd`，只检查并运行已安装程序，不再启动时本地编译；产物缺失时由 AI 补交云端包。部署保留原数据、配置与旧程序，实际包身份见 HANDOVER。

“无头后端”入口保留普通黑色后端控制台及任务栏入口，不打开浏览器或 Tauri 桌面端，不新增图形状态窗口。未运行时在控制台直接运行服务端并显示输出；退出后保留停止/退出码提示。已有健康后端时复用该进程，控制台只读监测 RUNNING/NOT READY，不重复打开数据目录/抢占端口；关闭这个监测窗口不停止原有后台进程。新启动服务所在的控制台则遵循通常的 Ctrl+C/关闭语义。健康探测不提供同时首次启动的原子互斥；启动横幅仍追加到 `server/console.log`，本入口的新服务输出直接显示在控制台。

发布版本唯一源为 `internal/buildinfo/version.txt`；Android 同读该文件，安装序号独立维护在相邻 `android-version-code.txt`（必须递增）。API info.version 是协议版本，不随应用内部维护强制改动。服务端系统状态、SSE hello 与匿名只读 `GET /api/v1/instance` 共用 `发布版本+提交短号[.dirty]`；`GET /api/v1/instance` 另返回由 `store.EnsureInstanceID` 并发幂等初始化并持久化在 `kv_settings.instance_id` 的不可预测 UUID v4（固定 `Cache-Control: no-store`，严禁泄露路径/内网地址/库名）。`qimeng-server -version` 输出 JSON 后退出，不加载配置、不打开数据库、不监听端口；适合 AI 核对待部署/备份二进制。Go 原生 VCS 元数据缺失时显示 unknown，提交时间叫 sourceTime，不冒称构建时间；正式交付应从干净检出 `go build` 并核对身份及产物哈希，不能据源码版本推定设备已安装。

`internal/httpapi/gen/dependencies.go` 只声明生成代码使用的 runtime 根包依赖，不实现协议。生成文件不入库，Dependabot/干净检出中的 `go mod tidy` 也必须保留该依赖及其间接校验和；升级依赖后重新生成接口层，再执行 tidy 与服务端门禁。

列表查询策略、核心 SQL/HTTP 基准和隔离复跑命令见 [筛选专题](../docs/domain/filtering.md#查询执行策略与性能边界)。同构投影、窄查询白名单与计划锁防止加速引入漏筛选；协议/schema 不变（ADR-0043）。

统计热榜先按资产聚合再汇总关联；`store.LoadRecommendationInputs` 负责推荐输入的只读装载与规模选路，`recommend` 仍只做纯函数评分。默认宽流保留两次读取，显式媒体/COS 流的额外规模判断与窄候选收益见 [推荐专题](../docs/domain/recommendation.md#16-输入装载策略与性能边界)，热榜基准见 [统计专题](../docs/domain/statistics.md#热榜查询策略与性能边界)（ADR-0044）。

恢复/真实跨卷演练见 [RESTORE](../docs/RESTORE.md)。TXT 事务在 authorimport。作者列表预聚合与原计数口径一致，合成基准不能替代真实大库验收（ADR-0042）。

`mediawrite` 是媒体写入的业务编排入口，生产在 main 注入数据库、配置、视频探测、扫描富化及与 HTTP 共享的 libraryrevision 服务；不依赖 HTTP 或 SDK 对象。上传/本机直接入库/移动/改名/回收站/恢复/清扫在此编排；直传/会话完成共用其 IngestPlacedUpload 和实时 UploadPolicy。HTTP 层仅解码、调用和协议错误/签名响应映射；移动/改名也由该服务编排，库锁内实时复核后执行，前向/回滚都拒绝已有目标；SQL 失败不发成功通知，回滚受阻保留原件供核对。其他存量 handler 仍按实际任务迁移，不据此宣称所有写入已下沉。

云端生成：向 `codex/codegen/**` 专用分支推送协议/SQL 后，codegen workflow 固定版本执行 sqlc 和 make sdk，下载 generated-sources artifact 取回生成物与 sdk.lock，禁止手改生成文件。随后把锁和受版本控制的 sqlc 输出与实现同批交付，现有完整 CI 仍重算校验；未绕过生成锁门禁。


## Windows 启动端口预检

Windows 上 Hyper-V/WSL2/Docker 的 `winnat` 驱动会动态预留 TCP 端口段（实测常见 `8380–8479`，8420 落在其中）。此时 Go 监听 `:8420` 会返回 `WSAEACCES`，启动日志为 `bind: An attempt was made to access a socket in a way forbidden by its access permissions`。端口段由系统动态分配，重启或 NAT 服务重启后可能变化，必须每次启动重新检查。

根目录 `_server-common.cmd` 在拉起新的 `qimeng-server.exe` 前调用 `tools/ensure-listen-port.ps1`（需要 **PowerShell 7.1+**，命令 `pwsh`；缺失时启动器报错并停止，不回退 Windows PowerShell 5.1）。未设置 `QIMENG_LISTEN` 时检查默认 8420；已设置时按其中端口检查且不修改该变量。脚本先检查现有 IPv4/IPv6 监听，再对 `0.0.0.0` 做绑定测试，退出码语义：

| 退出码 | 含义 | 启动器行为 |
|---|---|---|
| 0 | 端口可用，或已在无 WSL/Docker/Hyper-V 负载时临时停止 `winnat` 释放端口 | 继续启动 |
| 2 | 端口在保留段，且检测到 `vmmem`/`vmwp`/`docker`/`wsl` 或运行中的 WSL 发行版 | 不自动停服务，打印手动命令后阻止启动 |
| 3 | 端口已被其他进程监听 | 打印 PID/进程名，不结束进程，阻止启动 |
| 4 | 保留段未命中、释放失败、停止 `winnat` 失败或缺少 `pwsh` | 打印保留段与 `QIMENG_LISTEN` 备选，阻止启动 |

排查命令：

```powershell
netsh interface ipv4 show excludedportrange protocol=tcp
Get-Service winnat
```

确认没有 WSL/Docker/Hyper-V 负载时，可在管理员 PowerShell 临时执行 `Stop-Service winnat -Force`，启动后端后再执行 `Start-Service winnat`。停止 `winnat` 会短暂中断 WSL2/Docker 的 NAT 网络；有活跃容器或发行版时脚本不会自动停止它。也可以设置 `QIMENG_LISTEN=:18420`（或 `127.0.0.1:18420` 仅本机）改用其他端口，预检会自动检查该端口；**所有启动入口均不自动打开浏览器**，就绪探测仍按 8420，使用其他端口时请自行访问对应地址或直接运行 `qimeng-server.exe`。

## 规模与所有权审查

Q04便携备份业务已下沉，Q08将Server的安全/鉴权请求管线移到middleware.go，保留唯一Server与显式装配顺序；原阶段输入/错误/响应与中间件顺序保持。各超线文件的保留/提取理由和云端验证边界见[任务书结构结论](../docs/OPTIMIZATION_TASKBOOK_20261025.md)。

## 局域网发现

原生PC/NAS服务监听`:端口`或`0.0.0.0:端口`时，独立`landiscovery`在UDP 18421回应同网段客户端。回包只含随机请求标记与当前HTTP端口；IP由收到回包的来源地址确定，不缓存启动时网卡列表，Wi-Fi/网线换址后重新查找即可。服务无需定时向全网广播；App发起有界查询，主机单播回应。发现未启动或停止会记录警告，手填HTTP登录仍可用。指定网卡、IPv6-only及纯回环监听不开放发现；多实例共享18421时仅能有一台回应，其余需手填。

线格式是地址引导协议，不属于HTTP业务API：请求为ASCII `QIMENG_DISCOVER_V1:<32位小写十六进制随机nonce>`，尾补空格到96字节；回应为`QIMENG_SERVER_V1:<原nonce>:<HTTP端口>`，端口1–65535。Go、Android `LanDiscoveryProtocol`及[AI发现工具](../tools/discover_lan.py)必须同批核对。请求严格限长，回应小于请求，来源仅私网/链路本地/回环，进程最多20次回应/秒，无来源表增长；客户端最多32候选，每历史地址300ms（最多5个），广播3秒、每秒一次，100ms检查取消。候选未经认证，不证明原实例身份，不能据此自动迁移token或上传目标。

选型四问：通行方案是mDNS/DNS-SD；Android有NSD，但现有Go/Windows产物没有mDNS发布依赖或守护进程，采用完整第三方DNS栈会增加本次运行时依赖面。本轮只用两端标准UDP接口实现固定小包地址引导，不自研DNS。若扩展IPv6/跨平台系统发现或已有获批mDNS依赖，重新评估；统一mDNS发布与客户端可交付后整体退役此协议及工具。平台接口依据：[Go UDPConn](https://pkg.go.dev/net#UDPConn)、[Android DatagramSocket](https://developer.android.com/reference/java/net/DatagramSocket)。部署/防火墙和容器边界见[部署说明](../deploy/README.md#局域网自动发现)。

## 本地上传时间校正

`QIMENG_UPLOAD_TIME_REPAIR_REQUEST` 显式指定本地 JSON 请求时，启动扫描/监听前执行小批维护；默认不启用，不改变 OpenAPI/schema。字段为 `from`/`to`（带时区 RFC3339，左闭右开、最多48小时）、`authorName`（作者关联展示名精确匹配，不区分大小写）、`expectedCount`（精确1–32项）、`apply`（缺省false预览）。不符数量或原件 size/mtime 变化即拒绝。请求路径旁 `.report.json` 先保存原件改前元数据与内容SHA-256，成功后移除请求，报告留本地，禁止入库。

`apply=true` 以各资产既有 created_at 校正物理文件 mtime，启动扫描随后按正常流程更新资产元数据；不重建身份、不改收藏/作者/事件。可选 `QIMENG_UPLOAD_TIME_REPAIR_ARCHIVE` 指定归档根，仅在对应库一级目录最多4096项中，对相同大小且流式 SHA-256 相同的普通文件校时，拒绝子路径链接；归档根允许 Android 系统别名。报告含本机路径，属于私有运维材料。失败可按同一请求重入，已校正文件被识别；逐文件执行不承诺整批原子性或外部写入者下的原子 compare-update。

作者档案可选xProfile独立保存X简介原文与账号来源。旧PUT省略时保留，显式对象逐字段校验；v2为既有已核实同账号档案补缺省原文，其他人工值保留。实现与原档案共用KV、版本墓碑及作者段事务。

作者关联与TXT作品行保持可重建一致性。v2导入常规作者关联后，在同一作者事务中用实际匹配资产的当前文件名补入TXT并保护条目；不修改既有来源和关联成立时间。媒体改名在文件回滚保护下，事务提交路径属性及作者作品行，提交后刷新镜像。旧作品行可能仍供其他同名资产使用，保留并追加当前文件名。对应回归覆盖改名后的TXT与关联溯源、备份恢复后重新匹配不丢作者。

PC/NAS 服务端可通过 YAML `time_zone` 或 `QIMENG_TIMEZONE` 环境变量显式设置 IANA 时区，Go 在启动数据库及后台任务前将 `time.Local` 设为该时区，缺省沿宿主本地时区；非法时区阻止启动（原 Android 内嵌服务启动时区注入与跨端 v2 导入通道均已随 Phase 1 退役；日统计与事件口径见[统计专题](../docs/domain/statistics.md)）。

## 离线快照恢复子命令（restore-snapshot）

`qimeng-server restore-snapshot` 为服务端停服后的本机离线恢复入口（不启 HTTP 服务），配合热备快照的原子落盘与校验链使用（`store.VacuumInto` 先写 `.tmp` → 只读 `PRAGMA integrity_check` → 写 `.sha256` → 原子 `os.Rename` 转正；`backup.Manager` 的轮转与删除联动清理 `.sha256`，列表与打开仅暴露已转正 `.db`）：

```bash
qimeng-server restore-snapshot \
  --snapshot <path/to/qimeng-*.db> \
  --data-dir <dir> \
  [--remap-root <old>=<new> ...] \
  [--dry-run]
```

流程与安全边界：校验参数与目标目录无冲突（拒绝原地覆盖快照本身）→ 存在同路径 `.sha256` 时严格比对摘要 → 只读执行 `PRAGMA integrity_check` → 校验 `--remap-root`（可重复传入，支持精确匹配与目录边界前缀映射；非 `--dry-run` 校验新根路径存在且为目录）→ `--dry-run` 仅输出预览与摘要、零写入 → 正式执行时先在目标目录生成暂存副本，存在 `--remap-root` 时先在暂存副本上单事务两阶段更新 `libraries.root_path` 并做 WAL checkpoint（失败零触碰旧库），再将已有 `qimeng.db` 保护性备份为 `qimeng.db.pre-restore-<timestamp>` 并清理残留 `-wal`/`-shm` → 原子转正新 `qimeng.db` → 输出恢复后库列表与资产/作者/事件计数核验摘要。完整操作与原件灾备边界见 [RESTORE](../docs/RESTORE.md#离线快照恢复restore-snapshot) 与 [备份专题](../docs/api/backup.md#备份热备)。
