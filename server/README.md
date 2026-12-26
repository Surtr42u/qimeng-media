# server - Go 服务端开发入口

> Go 模块化单体；完整模块依赖与工程门禁见 [ARCHITECTURE §5](../docs/ARCHITECTURE.md#5-服务端模块边界serverinternal)。只读本次影响模块，不默认通读 ADR。

## 定位任务（代码地图）

| 工作 | 入口包 / 关键文件 |
|---|---|
| 组合根 / CLI | `cmd/qimeng/`（配置 → 装配 → HTTP、`listen_fallback.go` 确定性端口池、`import_tag_sidecar.go` 受控标注导入、`ai-client` 管理含 `clean-retired-scopes`、`restore-snapshot` 离线恢复） |
| 协议 / 请求适配 | `internal/httpapi/`（标准库 ServeMux，先查 OpenAPI 与 API 专题；`middleware.go` 管安全/鉴权；全包零 `Begin`/`BeginTx`/`WithTx` 事务由 `internal/architecture/` AST 门禁锁定） |
| 鉴权 / AI 凭据 | `internal/auth/`（管理员会话/签名直链）、`internal/aiauth/`（AI token/scope/限流/审计与退役 scope 兼容） |
| 领域纯函数（零 IO） | `recommend`（含 `affinity.go`/`rerank.go` 推荐 v2）、`stats`、`sourcematcher`、`authoring`（AST 纯函数门禁与 `perceptualhash` 纯度白名单均在 `internal/architecture/`） |
| 持久化与迁移 | `internal/store/`（sqlc 生成代码、查询装载、`searchtoken` 全文谓词与 `natsort` 自然序 SQL 函数）、`migrations/`（ADR-0011 只增不改） |
| 扫描与目录监听 | `internal/scanner/`（全量/增量扫描、`reconcile.go` 移动/哈希保身份、可选 `bgbudget` 前台让路、动态监听、ADR-0004/0039） |
| 文件安全与写编排 | `internal/filing/`（双 `os.Root` 路径/大小写保护/恢复意图/容器完整性校验与 `ffprobe` 15s 超时重试）、`internal/mediawrite/`（上传/本机直入库/移动改名/回收站/恢复/无损替换/重复合并与成对忽略/相似聚类装配/批量整理/双域层级标签 `tags_tree.go` 与受控 sidecar 导入 `sidecar_import.go`/`sidecar_import_plan.go`） |
| 上传会话与字幕 | `internal/uploadsess/`（分片暂存与预算）、`internal/subtitle/`（「`5  字幕`」sidecar 解析与转 VTT） |
| 缩略图与预热 | `internal/thumbnail/`（`v5` 单档 `1024px` WebP 85 + 4 KiB 魔数探测）、`internal/thumbnailwarmup/`（回填/尺寸补算/孤儿对账） |
| 后台让路与哈希补算 | `internal/bgbudget/`（P0/P1/P2 让路与限速）、`internal/hashbackfill/`（SHA-256 补算）、`internal/perceptualhash/` & `internal/phashbackfill/`（Phase 6 dHash/pHash；`perceptualhash` 受 AST 纯度白名单约束） |
| 推荐/排行/统计装载 | `internal/recommendfeed/`（含每日展示计数批量事务）、`internal/ranking/`、`internal/statsread/`、`internal/eventstats/`（单条浏览事件写入编排与日统计重建）、`internal/discovery/` |
| 作者体系与公开档案 | `internal/authorattach/`（TXT 片段/镜像）、`internal/authoredit/`（六用例单事务）、`internal/authorimport/`（TXT 导入重建）、`internal/creatorprofile/`（公开档案/离线头像） |
| 热备、研究、监控与发现 | `internal/backup/`、`internal/research/`、`internal/applog/`（脱敏+轮转落盘+查询）、`internal/diagbundle/`（自动诊断包 `os.Root` 磁盘轮转存储）、`internal/sysmon/`、`internal/events/`、`internal/libraryrevision/`（库内容修订号单调计数，ADR-0026）、`internal/landiscovery/`、`internal/buildinfo/`、`internal/config/` |

---

## 开发、配置与核心工程契约

命令见仓库根 `Makefile`（`make server-run`/`server-test`/`make lint`），自动构建与全量单测走云端 CI（见 [协作规范](../AI_README_FIRST.md#验证与交付)）。**禁止向 `8420` 真库写测试数据**；协议/SQL 修改后推送分支触发云端 `codegen.yml` 回收 `api/sdk.lock` 与 `store/db/`，禁止手改生成物（保留 `httpapi/gen/dependencies.go` runtime 根包声明供 `go mod tidy`）。

- **错误处理、持久性与 SQLite 内存收敛**：区分正常结束的 `ErrTxDone` 与真实回滚失败；响应已开始后的写失败只记日志不重响应；关闭错误与主错误保在同一错误链。业务库 `store.Open` 固定 `WAL`/`synchronous(FULL)`（ADR-0048）+ `busy_timeout(15000)` + `_txlock=immediate` + `foreign_keys(1)`，单连接 `cache_size(-32000)`（32 MiB）、`journal_size_limit(64 MiB)`，连接池 `maxOpen=8` / `maxIdle=4` 并对落盘库设置 `SetConnMaxIdleTime(10m)`（面向 8 GiB+ NAS 如 DXP4800 Plus 与 PC，兼顾 facets 六路零排队并行与空闲页缓存归还）；migration `0032` 为 `view_events` 增设覆盖索引 `idx_view_events_recommend_cover (asset_id, day, kind, seconds, started_at)`，使推荐冷算与六支加权联想池零回表并消除 dated-event `GROUP BY` 临时树。
- **作者与查询要点**：AI 作者检索走 `GET /api/v1/authors/query`（keyset 分页，默认 20 / 上限 100）；`creatorprofile` 复用 `kv_settings` + 独立版本墓碑（`0021`/`0022`），HTML 解析用官方 `golang.org/x/net/html` tokenizer，离线头像仅在 `GET /profile/avatar` 返回（见 [作者 API](../docs/api/authors.md#作者公开档案与维护)、[SECURITY](../docs/SECURITY.md#作者公开资料出站访问)、[迁移专题](../docs/domain/migration.md#作者公开档案)）；列表/推荐/热榜查询策略见 [筛选专题](../docs/domain/filtering.md#查询执行策略与性能边界)、[推荐专题](../docs/domain/recommendation.md#16-输入装载策略与性能边界) 与 [统计专题](../docs/domain/statistics.md#热榜查询策略与性能边界)。
- **推荐共享计算与流控**：推荐共享冷算最多接纳 `min(2, GOMAXPROCS)` 个不同键，完成后移出登记再发完成信号（失败/超预算不缓存，见 [推荐后处理](../docs/domain/recommendation.md#14-排序后处理与隔离不变量)），关服前 `CloseRecommendCache` 收齐。
- **库文件指标刷新与流量计数**：`mediawrite` 单 worker 在变更后 1 秒合并刷新库指标（3 秒超时、无变更不轮询，关服收齐）；HTTP 入口单 `Server` 原子累计正文 `appRxBytes/appTxBytes`（见 [监控](../docs/OBSERVABILITY.md#影库服务流量范围)）。
- **优雅关服顺序**：`signal.NotifyContext` 前移并统一挂接富化自愈重算与全部后台任务；收到退出信号后先调用 `ShutdownSSE()` 立即释放活跃 SSE 长连接并拒绝新接入（503 `EVENTS_SHUTDOWN`），再限时执行 `http.Server.Shutdown`（`10s` 超时则记 Warn 并强制断开剩余连接），随后 `CloseRecommendCache()`，再将作者公开资料维护、媒体库扫描调度、富化自愈重算、缩略图及图片尺寸回填、存量 SHA-256 补算与感知哈希补算 6 项后台任务并发共享同一个新鲜 `10s` 超时上下文收敛（逐项超时记 Warn 不死等，最坏总关服 ≤`20s`，留出容器 `30s` 强杀余量），最后关闭缩略图工作池、在途上传会话、事件总线、库指标并按 PID 属主清理 `runtime-endpoint.json`，最终关数据库与结构化日志。
- **纯函数与包边界门禁（D-14）**：`recommend`/`stats`/`sourcematcher`/`authoring` 严守零 IO 纯算法边界，`perceptualhash` 仅允许纯内存/图像标准库与 `golang.org/x/image/webp`，由 `internal/architecture/purity_test.go`、`author_tx_boundaries_test.go`（`httpapi` 全包零事务）及 `server/.golangci.yml` `depguard` 强制；包整理按维护收益务实收口，不作无意义大搬移。
- **缩略图、内网直出与后台让路（D-22）**：`v5` 单档 `1024px` WebP 85 + 4 KiB 魔数探测、256 预算、缺失尺寸补算与 `os.Root` 孤儿对账详规见 [缩略图专题](../docs/domain/thumbnails.md#回填与并发) 与 [图片尺寸后台准备](../docs/domain/thumbnails.md#图片尺寸后台准备)；全 5 处 `ffmpeg` 抽帧/缩放/采样调用显式传 `-threads` 随 `GOMAXPROCS` 分档自适应（≤2 核→1、3–4 核→2、5–8 核→3、≥9 核→4），并发闸 `genSlots` 按核数收敛至 `1–4`（4 核→3），兼顾中端 NAS/PC 解码吞吐与播流/解码内存上限。`httpapi/media.go` 对 ≤ `8 MiB` 常规缩略图单次读盘算强 ETag（保留 `ADR-0040` 原件 `os.Stat` 二次版本复核），`origURL` 在 `contentVersion > 0` 时附 `&v=content_version`（**严守 `ADR-0027` `private, max-age=<ttl>`，禁改 1 年 `immutable`**）；`bgbudget` 协调 P0 前台、P1 缩略图预热（5s 活跃窗降并发 1）与 P2 SHA-256（进度 15s 短缓存 + `256 KiB` 复用缓冲）/ 感知哈希（单遍 `YCbCr` 快路径）单并发限速补算（10s 活跃窗让路），并支持 `scanner` 在 5s 前台活跃窗内温和步进让路；Linux/NAS 宿主机 `tcp_slow_start_after_idle = 0` 与 `GOMEMLIMIT` 调优见 [deploy/README](../deploy/README.md)。

### 关键配置速查

| 模块 | YAML 字段 | 环境变量 | 默认值与边界 |
|---|---|---|---|
| 缩略图 | `thumbnail.warmup_concurrency` / `long_side` / `warmup_delay` | `QIMENG_THUMBNAIL_WARMUP_CONCURRENCY` / `QIMENG_THUMBNAIL_WARMUP_DELAY` | 并发 `2`（1–16，兼容旧 `workers`）；长边 `0→1024`；静默窗 `60s` |
| 扫描 | `scanner.poll_interval` / `watch_enabled` | `QIMENG_SCANNER_POLL_INTERVAL` / `QIMENG_SCANNER_WATCH_ENABLED` | `5m` / `true`（网络挂载监听易静默失效，默认不自动拉长轮询） |
| 哈希补算 | `hash_backfill.rate_mbps` | `QIMENG_HASH_BACKFILL_MBPS` | `50` MiB/s（1–500；env 越界拒启，YAML 越界收敛） |
| 本机入库 | `ingest_local.read_roots` | `QIMENG_INGEST_LOCAL_ROOTS` | 空=默认关闭（独立于 AI 端 `QIMENG_AI_READ_ROOTS`，见 [files API](../docs/api/files.md#入库通道选型与本机直接入库2026-11-28)、[SECURITY](../docs/SECURITY.md#本机直接入库ingest-local2026-11-28)） |
| 研究网关 | `research.enabled` / `sidecar_endpoint` / `sidecar_token` / `provider_proxy` / `evidence_dir` / 预算 | `QIMENG_RESEARCH_*`（不继承系统 `HTTP_PROXY`） | 默认关闭；`sidecar` 仅 loopback；`provider_proxy` 空=直连+公网校验，非空仅 `http/https/socks5/socks5h` 且 fail-closed 脱敏 `userinfo`（见 [research API](../docs/api/research.md)、[SECURITY](../docs/SECURITY.md#研究-provider-网关出站与显式代理边界adr-00532026-11-30)）；预算 Lens `20/h, 100/d`、Provider `20/m` |
| 日志落盘 | `log_dir` / `log_level` | `QIMENG_LOG_DIR` / `QIMENG_LOG_LEVEL` | 默认 `<DataDir>/logs`（`_server-common.cmd` 设 `server/logs`，`off` 禁用落盘）；单文件 10 MiB 轮转、最多保留 7 份（≤70 MiB）；默认 `info` |
| 端口自动回退 | `port_auto_fallback` | `QIMENG_PORT_AUTO_FALLBACK` / `QIMENG_FALLBACK_PORTS` | 默认 `false`；开启后按「首选 `8420` → 确定性短备选池 `18420/28420/38420`（`QIMENG_FALLBACK_PORTS` 可覆写，跳过 `18421`）→ `:0` 兜底」绑定并原子写含 `instanceId` 的 `<DataDir>/runtime-endpoint.json`（`0600`） |
| 时区 | `time_zone` | `QIMENG_TIMEZONE` | 空=宿主本地时区；非法 IANA 时区拒启 |

---

## 媒体库后台扫描

- 后台主管每 30 秒核查启用库列表，管理监听注册/重挂（同根失败至多每 5 分钟重试）；删库或停用时经 `CancelLibraryScan(libraryID)` 非阻塞取消在途全量扫描与监听。
- 写事件单路径查 `size/mtime`；新增/删除/改名/移入合批整库对账（300ms 静默、最长 30s 合并，防抖回归用 `testing/synctest`）；整轮快照仅装载 `asset_id/rel_path/size_bytes/mtime/updated_at` 5 列并在短提交锁内回读实时行；`WalkDir` 对所有目录及新增/变更入库前文件仍全量走 `filing.PathWithinRoot`，对已通过父目录校验且未变更的常规文件跳过逐文件全祖先 `Lstat+Readlink` 以削减兜底空扫系统调用。并行轮询单库经 `safego.Run` 隔离 panic。
- **自动与手动并发**：`scan.workers=0` 自动按 `min(GOMAXPROCS/2, availMem/512MiB)` 收敛至 `1–8` 库（读失败回退 1）；手动 `1–32` 库，手动/轮询/监听共用可取消闸门。

---

## 上传与存储预算

`mediawrite` 同事务提交资产行与 7 天重放完成凭据（migration `0020`），`uploadsess` 只管未完成分片会话与预算；源修改时间在发布前应用（协议见 [files API](../docs/api/files.md#上传任务重放源时间与容量adr-0049)）。单文件业务大小上限已退役，保留声明长度、卷余量（直传每 8 MiB 复核）与暂存总预算；`readyz` 只读查卷余量，不影响 `healthz`。

| YAML `upload` 字段 | 环境变量（正整数，启动生效） | 默认回落 |
|---|---|---|
| `max_sessions` | `QIMENG_UPLOAD_MAX_SESSIONS` | `32` 个活动分片会话 |
| `max_temp_bytes` | `QIMENG_UPLOAD_MAX_TEMP_BYTES` | `8 GiB`（活动声明 + 孤儿分片） |
| `min_free_bytes` | `QIMENG_UPLOAD_MIN_FREE_BYTES` | `256 MiB`（上传前与 `readyz` 卷余量下限） |

---

## 构建身份

- 发布版本唯一源为 `internal/buildinfo/version.txt`（Android 同读；安装序号独立在 `android-version-code.txt`）。系统状态、SSE hello 与匿名 `GET /api/v1/instance`（返回持久化 `kv_settings.instance_id` UUID v4，`Cache-Control: no-store`，禁泄路径/内网）共用 `版本+短SHA[.dirty]`。`qimeng-server -version` 仅输出 JSON 退出（不读配置/不启库）。
- 日常 PC 出包走 [build-pc.yml](../.github/workflows/build-pc.yml)，NAS Linux（`amd64`/`arm64`）候选静态包与部署清单按需手动走 [build-nas.yml](../.github/workflows/build-nas.yml)（均为候选产物，正式部署须核对同 SHA 完整 CI/安全/文档门禁及目标硬件实机验收）；根目录启动 bat 共用 `_server-common.cmd` 直接运行已装二进制；「无头后端」复用已有健康后端作只读监测（关监测窗不停后台），新启动服务输出到控制台并追加启动横幅至 `server/console.log`。
- CI FFmpeg 依赖使用 Ubuntu 官方 archive 源替换 Azure 镜像（IPv4/超时重试，失败即阻断）。

---

## Windows 启动端口预检

Hyper-V/WSL2/Docker 的 `winnat` 会动态预留含 `8420` 的 TCP 端口段导致 `WSAEACCES`。`_server-common.cmd` 启服前（防双启）与桌面模式等就绪时均优先探测 `<DataDir>/runtime-endpoint.json` 或首选端口，须同时通过 `/readyz`（200）与 `/api/v1/instance`（200 且 JSON 含非空字符串 `instanceId` 与 `version`，禁重定向）联合核验后方认定为运行中的绮梦后端（防止误判占端口的其他服务、避免同库双实例），未运行时以 `-AutoFallback -PortFile <temp>` 调用 `tools/ensure-listen-port.ps1`（需 PowerShell 7.1+ `pwsh`，不回退 5.1）并向服务端注入 `QIMENG_PORT_AUTO_FALLBACK=1`：

- **自动回退模式（`-AutoFallback`，PC 启动器默认）**：首选端口可用则沿用；若被占用或命中 `winnat` 保留段，**不杀进程、不停 `winnat`**，Go 服务端与启动器统一优先按确定性短备选端口池 `18420, 28420, 38420`（`QIMENG_FALLBACK_PORTS` 可覆写，跳过 `18421`）尝试，全部不可用再兜底随机空闲端口并写入 `-PortFile`；监听成功后把真实地址传给 UDP 发现（`18421`）并原子落盘含 `instanceId` 的 `<DataDir>/runtime-endpoint.json`（`0600`，退出仅按 PID 属主清理），`desktop` 模式下非 `8420` 时透传 `--server-url`。
- **严格预检模式（不传 `-AutoFallback`，保留全部原有退出码）**：检查 `QIMENG_LISTEN`（默认 8420）：

| 退出码 | 含义 | 严格模式行为 |
|---|---|---|
| `0` | 端口可用，或无 WSL/Docker/Hyper-V 负载时已临时停 `winnat` 释放 | 继续启动 |
| `2` | 命中保留段且检测到活跃 WSL/Docker/Hyper-V | 不自动停服，打印手动命令并阻止启动 |
| `3` | 已被其他进程占用 | 打印 PID/进程名并阻止启动 |
| `4` | 释放失败、回退耗尽或缺少 `pwsh` | 打印保留段与 `QIMENG_LISTEN` 备选并阻止启动 |

排查：`netsh interface ipv4 show excludedportrange protocol=tcp` / `Get-Service winnat`；也可用 `QIMENG_LISTEN=:18420` 显式指定端口。

---

## 局域网发现

原生监听 `:端口` 或 `0.0.0.0:端口` 时，`landiscovery` 在 UDP `18421` 响应同网段单播探测（不广播、不缓存网卡、指定网卡/IPv6-only/纯回环不开启）。
- **线格式**：请求 ASCII `QIMENG_DISCOVER_V1:<32位小写hex nonce>` 尾补空格至 96 字节；回应 `QIMENG_SERVER_V1:<原nonce>:<HTTP端口>`（Go、Android `LanDiscoveryProtocol` 与 [tools/discover_lan.py](../tools/discover_lan.py) 须同步核对）；仅接受私网/链路本地/回环来源、限速 20 次/秒、结果未经认证绝不用于已登录切服。
- **选型四问**：相比引入第三方 mDNS 栈，两端标准 UDP 接口零新依赖实现固定小包引导；未来扩展 IPv6 或引入获批 mDNS 依赖时整件替换（部署/防火墙见 [deploy/README](../deploy/README.md#局域网自动发现)）。

---

## 本地上传时间校正

`QIMENG_UPLOAD_TIME_REPAIR_REQUEST` 指向本地 JSON（`from`/`to` ≤48h、`authorName`、`expectedCount` 1–32、`apply` 缺省 false 预览）在启动扫描前校正物理文件 `mtime` 为 `created_at`（不改身份/关联），先落 `.report.json`（禁入库），可选 `QIMENG_UPLOAD_TIME_REPAIR_ARCHIVE` 按 size + SHA-256 同步校正归档副本（≤4096 项、拒链接）。

- 媒体改名在文件回滚保护下同事务更新路径属性与作者 TXT 作品行并刷新镜像，保持作者关联可重建性。

---

## 离线快照恢复子命令（restore-snapshot）

停服后本机离线恢复入口，配合 `store.VacuumInto` / `backup.Manager` 原子热备（`.tmp` → `PRAGMA integrity_check` → `.sha256` → 原子 `Rename`）使用：

```bash
qimeng-server restore-snapshot --snapshot <qimeng-*.db> --data-dir <dir> [--remap-root <old>=<new> ...] [--dry-run]
```

流程：防原地覆盖 → 核对同路径 `.sha256` → `PRAGMA integrity_check` → `--dry-run` 仅预览零写入 → 正式执行时在暂存副本上两阶段更新 `libraries.root_path` 与 WAL checkpoint → 旧 `qimeng.db` 保护性备份为 `qimeng.db.pre-restore-<timestamp>` 并清 `-wal`/`-shm` → 原子转正并输出计数摘要（详见 [RESTORE](../docs/RESTORE.md#离线快照恢复restore-snapshot) 与 [备份专题](../docs/api/backup.md#备份热备)）。
