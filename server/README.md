# server - Go 服务端开发入口

> Go 模块化单体；完整模块依赖与工程门禁见 [ARCHITECTURE §5](../docs/ARCHITECTURE.md#5-服务端模块边界serverinternal)。只读本次影响模块，不默认通读 ADR。

## 定位任务（代码地图）

| 工作 | 入口包 / 关键文件 |
|---|---|
| 组合根 / CLI | `cmd/qimeng/`（配置装配、`timezone.go` `time/tzdata`、`healthcheck.go` `-healthcheck`、`wire_disk_{unix,other}.go`、`listen_fallback.go`、`import_tag_sidecar.go`、`ai-client`、`restore-snapshot`） |
| 协议 / 请求适配 | `internal/httpapi/`（ServeMux、`middleware.go`、`gzip_middleware.go`；全包零事务由 `internal/architecture/` AST 锁死） |
| 鉴权 / AI 凭据 | `internal/auth/`（管理员会话/签名直链）、`internal/aiauth/`（AI token/scope/限流/审计与退役 scope 兼容） |
| 领域纯函数（零 IO） | `recommend`（`affinity.go`/`rerank.go` 推荐 v2）、`stats`、`sourcematcher`、`authoring`（AST 纯度门禁见 `internal/architecture/`） |
| 持久化与迁移 | `internal/store/`（sqlc、`OpenReadOnly` 只读 WAL 池、`searchtoken`、`natsort`）、`internal/search/`（`BuildFTSMatch`）、`migrations/`（`0001`–`0033`，ADR-0011 只增不改） |
| 扫描与目录监听 | `internal/scanner/`（64 条/250ms 微批次、`reconcile.go`、`bgbudget` 让路、HDD 休眠、动态监听、ADR-0004/0039） |
| 文件安全与写编排 | `internal/filing/`（双 `os.Root`/大小写保护/恢复意图/容器校验、`ffprobe` 15s 重试）、`internal/mediawrite/`（上传/本机直入库/移动/独立回收站/恢复/替换/合并/忽略/相似聚类缓存/标签树 `tags_tree.go`/`sidecar_import*.go`） |
| 上传会话与字幕 | `internal/uploadsess/`（分片暂存与预算）、`internal/subtitle/`（「`5  字幕`」sidecar 解析、`DirCache` 与转 VTT） |
| 缩略图与预热 | `internal/thumbnail/`（`v5` `1024px` WebP 85、单遍 `ffmpeg`、`etag_cache.go` 16,384 条 LRU、4 KiB 魔数）、`internal/thumbnailwarmup/`（回填/尺寸/失败隔离/孤儿对账） |
| 后台让路与哈希补算 | `internal/bgbudget/`（P0/P1/P2）、`internal/hashbackfill/`（SHA-256 与失败隔离）、`internal/perceptualhash/` & `internal/phashbackfill/`（dHash/pHash） |
| 推荐/排行/统计装载 | `internal/recommendfeed/`（异步合并 `DailyShownWriter`）、`internal/ranking/`、`internal/statsread/`（并行总览/回顾）、`internal/eventstats/`、`internal/discovery/` |
| 作者体系与公开档案 | `internal/authorattach/`、`internal/authoredit/`、`internal/authorimport/`、`internal/creatorprofile/`（公开档案/离线头像） |
| 热备、研究、监控与发现 | `internal/backup/`、`internal/research/`、`internal/applog/`、`internal/diagbundle/`、`internal/sysmon/`、`internal/events/`、`internal/libraryrevision/`、`internal/landiscovery/`、`internal/buildinfo/`、`internal/config/` |

---

## 开发、配置与核心工程契约

命令见 `Makefile`（`make server-run`/`server-test`/`make lint`），自动构建与单测走云端 CI（[协作规范](../AI_README_FIRST.md#验证与交付)）。**禁向 `8420` 真库写测试数据**；改协议/SQL 后触发云端 `codegen.yml` 回收 `api/sdk.lock` 与 `store/db/`，禁手改生成物（保留 `httpapi/gen/dependencies.go`）。

- **SQLite 读写分离与索引**：写库 `store.Open` 固定 `WAL`/`synchronous(FULL)`（ADR-0048）+ `busy_timeout(15000)` + `_txlock=immediate` + `foreign_keys(1)` + `cache_size(-32000)` + `journal_size_limit(64 MiB)` + `temp_store(MEMORY)`（`maxOpen=8`/`maxIdle=4`/`10m`）；落盘库另开只读池 `store.OpenReadOnly`（`mode=ro`、`query_only(1)`、同参数，`:memory:` 返回 `(nil, nil)` 回落写池），经 `httpapi.Deps.{ReadConn,ReadQueries}` 隔离高频只读接口。Migration `0032` 增 `idx_view_events_recommend_cover`；`0033` 增 `idx_timeline_tags_asset`、`idx_assets_source`、`idx_authors_id_type`（刻意 `(id, type)` 防翻转 `EXISTS` 连接顺序）与 `idx_assets_content_sha256_cover`。
- **热路径查询、缓存与异步落盘**：`search.BuildFTSMatch` 为列表/`facets` 提供 FTS5 `MATCH` 预筛（≥3 字符）配 `qimeng_search_token` 精确复核；年份/目录前缀/增长 SQL 改为 sargable，收敛 `SummarizeAssetInventory`/`SummarizeAssetViewEvents`/`SummarizeAssetLikes` 单遍查询；`fillListExtras`/`fetchAssetDetailData`/`statsread`/`LoadRecommendInputs`/`suggestions` 六池并行 `errgroup`；`ListDuplicateGroups` 单遍覆盖索引分页，`phashbackfill` SQL 过滤待补算，`creatorprofile` 单条 `kv_settings` 范围扫描，字幕配 `subtitle.DirCache`。只读缓存随 `TopicLibraryChanged` 与同步写中间件失效：`facets`（64 条 LRU + `singleflight` + 弱 `ETag`/`304`，动态子集 `15s`）、`stats`（`15s`）、`suggestions`（`45s`）、`similar`（`8` 条/`60s`）、`recommendPrefs`（`30s`）、`ListAllTags` 与 `dirsCache` 代际 `singleflight`。`DailyShownWriter` 异步合并（`50ms`/`4,096` 键，`CloseDailyShown()` 排空）。
- **推荐、作者与 HTTP 协议**：作者检索 `GET /api/v1/authors/query`（keyset 20/100），`creatorprofile` 走 `kv_settings` + `0021`/`0022`（见 [作者 API](../docs/api/authors.md#作者公开档案与维护)、[SECURITY](../docs/SECURITY.md#作者公开资料出站访问)）；查询策略见 [筛选](../docs/domain/filtering.md#查询执行策略与性能边界)、[推荐](../docs/domain/recommendation.md#16-输入装载策略与性能边界)、[统计](../docs/domain/statistics.md#热榜查询策略与性能边界)。推荐冷算并发 `min(2, GOMAXPROCS)`，关服 `CloseRecommendCache`。`http.Server` 启用原生 `http.Protocols`（HTTP/1.1 + `h2c`）；`gzip_middleware.go` 用 `gzip.BestSpeed` + `sync.Pool`，压缩 `/media/sub/` 并跳过 `/api/v1/backups/*/file`、`Range` 与二进制静态文件；`/fonts/` 设 `immutable`；`sysStatusAdapter` 含 `2s` 状态缓存与 `30s` 磁盘（`statfs`）去重缓存；`mediawrite` 1s 合并刷新库指标；入口原子累计 `appRxBytes/appTxBytes`（[监控](../docs/OBSERVABILITY.md#影库服务流量范围)）。
- **优雅关服顺序**：`ShutdownSSE()`（503 `EVENTS_SHUTDOWN`）→ `http.Server.Shutdown`（`10s`）→ `CloseRecommendCache()` + `CloseDailyShown()` → 6 项后台任务共享 `10s` ctx 并发收敛 → `thumbs.CloseContext`（`8s`，总计 ≤ `28s` 对齐容器 `stop_grace_period: 30s`）→ 上传会话/事件总线/库指标/`runtime-endpoint.json` → 数据库与日志。
- **纯函数门禁与缩略图直出**：`recommend`/`stats`/`sourcematcher`/`authoring` 零 IO，`perceptualhash` 受白名单约束（`internal/architecture/` 与 `depguard`）。`v5` 单档 `1024px` WebP 85 + 单遍 `ffmpeg`（`-filter_complex split=2`、`-an -sn -dn`、`-max_pixels 100000000`、可选 `VA-API` 回落 CPU）+ `-threads`（≤2→1、3–4→2、5–8→3、≥9→4）+ `genSlots`（`1–4`）+ `4,096` 条指数失败隔离（详规见 [缩略图](../docs/domain/thumbnails.md#回填与并发)）。`httpapi/media.go` 配 `16,384` 条强 ETag LRU（`etag_cache.go`），命中直传 `*os.File` 走 `sendfile(2)` 与 `304`（未命中 ≤ `8 MiB` 预分配读盘；`/media/orig` 强 `ETag`，守 `ADR-0040` 与 `ADR-0027` 短 TTL）；`bgbudget` 协调 P0/P1/P2（`hashbackfill` 进度 `15s` 缓存 + `256 KiB` 缓冲 + `4,096` 条失败隔离）；内核调优与 `GOMEMLIMIT` 见 [deploy/README](../deploy/README.md)。

### 关键配置速查

| 模块 | YAML 字段 | 环境变量 | 默认值与边界 |
|---|---|---|---|
| 缩略图 | `thumbnail.warmup_concurrency` / `long_side` / `warmup_delay` / `hwaccel` | `QIMENG_THUMBNAIL_WARMUP_CONCURRENCY` / `QIMENG_THUMBNAIL_WARMUP_DELAY` / `QIMENG_THUMBNAIL_HWACCEL` | 并发 `2`（1–16，兼容 `workers`）；`0→1024`；静默 `60s`；`hwaccel`: `off`/`vaapi`/`auto`（默认 `off`） |
| 扫描 | `scanner.poll_interval` / `watch_enabled` | `QIMENG_SCANNER_POLL_INTERVAL` / `QIMENG_SCANNER_WATCH_ENABLED` | `5m`/`true`；仅 `watch_enabled=true` 支持 `off`/`0`（HDD 休眠，异常回落 `5m`） |
| 回收站 | `trash.dir` / `retention_days` / `sweep_interval` | `QIMENG_TRASH_DIR` / `QIMENG_TRASH_RETENTION_DAYS` / `QIMENG_TRASH_SWEEP_INTERVAL` | 空=`<DataDir>/trash`（`EffectiveTrashDir()`）；`30` 天；`1h` |
| 哈希补算 | `hash_backfill.rate_mbps` | `QIMENG_HASH_BACKFILL_MBPS` | `50` MiB/s（1–500） |
| 本机入库 | `ingest_local.read_roots` | `QIMENG_INGEST_LOCAL_ROOTS` | 空=关闭（[files API](../docs/api/files.md#入库通道选型与本机直接入库2026-11-28)、[SECURITY](../docs/SECURITY.md#本机直接入库ingest-local2026-11-28)） |
| 研究网关 | `research.enabled` / `sidecar_endpoint` / `sidecar_token` / `provider_proxy` / `evidence_dir` / 预算 | `QIMENG_RESEARCH_*`（不继承 `HTTP_PROXY`） | 默认关；`sidecar` 仅 loopback；`provider_proxy` fail-closed；Lens `20/h, 100/d`、Provider `20/m` |
| 日志落盘 | `log_dir` / `log_level` | `QIMENG_LOG_DIR` / `QIMENG_LOG_LEVEL` | `<DataDir>/logs`（`off` 禁用）；10 MiB×7；默认 `info` |
| 端口回退 | `port_auto_fallback` | `QIMENG_PORT_AUTO_FALLBACK` / `QIMENG_FALLBACK_PORTS` | 默认 `false`；池 `18420/28420/38420`（跳过 `18421`）→ `:0`，写 `runtime-endpoint.json`（`0600`） |
| 时区 | `time_zone` | `QIMENG_TIMEZONE`（或 `TZ`） | 空=本地；内嵌 `time/tzdata`；非法 IANA 拒启 |

---

## 媒体库后台扫描

- 主管每 30s 核查启用库，管理监听（失败退避 `5m`，`ENOSPC` 提示并退避 `30m`）；`CancelLibraryScan` 取消在途任务；`SetTrashDir` 排除自定义回收站并读恢复意图。
- 写事件查 `size/mtime`；增/删/改/移合批对账（300ms 静默、30s 上限）；入库与删除按微批次（`64` 条/`250ms`）`synchronous=FULL` 提交（失败逐项回退，COS 去重 `UpsertAuthor` 并包 `runAssetTx`）；快照 5 列，`WalkDir` 目录及变更文件走 `PathWithinRoot`（Unix 跳冗余 `os.Readlink`），未变常规文件跳祖先校验；`poll_interval=off|0` + `watch_enabled=true` 时仅监听异常库执行 `5m` 兜底轮询。`scan.workers=0` 自动收敛 `1–8` 库（手动 `1–32`）。

---

## 上传与存储预算

`mediawrite` 同事务提交资产行与 7 天完成凭据（`0020`），`uploadsess` 管未完成分片；单文件大小上限已退役，保留声明长度、卷余量与总预算；`readyz` 只读查卷余量。

| YAML `upload` | 环境变量 | 默认值 |
|---|---|---|
| `max_sessions` | `QIMENG_UPLOAD_MAX_SESSIONS` | `32` 活动分片会话 |
| `max_temp_bytes` | `QIMENG_UPLOAD_MAX_TEMP_BYTES` | `8 GiB` |
| `min_free_bytes` | `QIMENG_UPLOAD_MIN_FREE_BYTES` | `256 MiB` |

---

## 构建身份

版本唯一源 `internal/buildinfo/version.txt`（安装序号 `android-version-code.txt`），匿名 `GET /api/v1/instance`（`Cache-Control: no-store`）返回 `instanceId`；`qimeng-server -version` 仅输出 JSON；内置 `-healthcheck`（`-healthcheck-url`，`4s` 超时、禁用代理）供容器探活。日常 PC 出包走 [build-pc.yml](../.github/workflows/build-pc.yml)，NAS 候选包/可选 GHCR 推送走 [build-nas.yml](../.github/workflows/build-nas.yml)（须同 SHA 门禁与实机验收）；`_server-common.cmd` 直跑已装二进制。

---

## Windows 启动端口预检

`_server-common.cmd` 启服/桌面启动先联合探测 `/readyz` 与 `/api/v1/instance`（含非空 `instanceId`/`version`，禁重定向），未运行时调 `tools/ensure-listen-port.ps1 -AutoFallback -PortFile <temp>`（`pwsh` 7.1+）并注 `QIMENG_PORT_AUTO_FALLBACK=1`，首选 `8420` 被占或命中 `winnat` 时按 `18420, 28420, 38420`（`QIMENG_FALLBACK_PORTS` 可覆写，跳过 `18421`）→ `:0` 绑定并落盘 `runtime-endpoint.json`（`0600`）。

| 严格模式退出码 | 含义 |
|---|---|
| `0` | 可用，或无 WSL/Docker/Hyper-V 时已临时停 `winnat` 释放 |
| `2` | 命中保留段且有活跃 WSL/Docker/Hyper-V |
| `3` | 被其他进程占用 |
| `4` | 释放失败、回退耗尽或缺少 `pwsh` |

---

## 局域网发现

通配监听 `:端口`/`0.0.0.0:端口` 时，`landiscovery` 在 UDP `18421` 响应单播探测（不广播、限速 20 次/秒、结果不用于已登录切服）：请求 `QIMENG_DISCOVER_V1:<32位hex nonce>` 补空格至 96B，回应 `QIMENG_SERVER_V1:<原nonce>:<HTTP端口>`（Go、`LanDiscoveryProtocol` 与 [discover_lan.py](../tools/discover_lan.py) 同步；部署见 [deploy/README](../deploy/README.md#局域网自动发现)）。

---

## 本地上传时间校正

`QIMENG_UPLOAD_TIME_REPAIR_REQUEST` 指向本地 JSON（`from`/`to` ≤48h、`authorName`、`expectedCount` 1–32、`apply` 缺省 false）校正物理文件 `mtime`（先落 `.report.json`，可选 `QIMENG_UPLOAD_TIME_REPAIR_ARCHIVE` 同步归档）；媒体改名同事务更新作者 TXT 作品行。

---

## 离线快照恢复子命令（restore-snapshot）

停服后校验 `.sha256` 与 `PRAGMA integrity_check`，暂存副本更新 `libraries.root_path` 与 WAL checkpoint，旧库备份为 `qimeng.db.pre-restore-<timestamp>` 并清 `-wal`/`-shm` 后原子转正（详见 [RESTORE](../docs/RESTORE.md#离线快照恢复restore-snapshot)）：

```bash
qimeng-server restore-snapshot --snapshot <qimeng-*.db> --data-dir <dir> [--remap-root <old>=<new> ...] [--dry-run]
```
