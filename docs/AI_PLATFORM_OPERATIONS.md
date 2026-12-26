# 独立 AI 平台：部署、升级与运行边界

> [!NOTE]
> **现状对齐说明（2026-12-26）**：Phase 1–5 已退役 Android 内嵌 Go 服务、`deviceapply`、`portablebackup`、`localsync`/`syncchannel` 与重型 `maintenance` 异步队列（历史迁移 `0023`/`0024`/`0026` 保留）；当前工具包为 `platformVersion 3.0.0`、`toolContractVersion 4.0.0`、`rulepackVersion 2026-12-26.1`（**19 个高内聚工具** + **11 场景 `guide(scene)`**，内置纯标准库 Keep-Alive HTTP/HTTPS 连接池，支持双域层级标签树查询 `library.manage(action='tags')`、13 根图集标签树防打散引导、受控作用域打标 `asset.update`/`asset.ingest`、`PATCH`/`DELETE /tags/{id}` 管理员独占，以及 `runtime-endpoint.json` `instanceId` 与确定性备选端口池匿名探测），详见 [tools/ai_maintenance/README.md](../tools/ai_maintenance/README.md)、[AI_PLATFORM_API_GAPS](AI_PLATFORM_API_GAPS.md) 与 [HANDOVER](HANDOVER.md)。

> 本文说明独立 AI 工具平台的进程边界、配置、版本兼容与运行安全；协议以 [api/openapi.yaml](../api/openapi.yaml) 为准，决策见 [ADR-0056](adr/0056-独立AI接入平台架构.md) / [ADR-0057](adr/0057-AI客户端凭据与细粒度权限模型.md)，边界与任务族约定见 [AI_PLATFORM_TASKBOOK](AI_PLATFORM_TASKBOOK.md)。

## 1. 形态与进程边界

独立 AI 平台当前提供两种进程形态，**都不监听网络端口**：

| 形态 | 入口 | 用途 | 启动/停止 |
|---|---|---|---|
| CLI | `python -X utf8 tools/ai_maintenance/cli.py ...`（仓根短入口 `qai`/`qai.cmd`） | 人工/脚本/批处理调用；`version`/`tools list`/`task`/`run`/`tool call`/`admin task` | 单次进程，结束即停 |
| MCP stdio | `python -X utf8 tools/ai_maintenance/mcp_server.py` | 外部 AI 客户端通过 stdin/stdout JSON-RPC 调用 | 由 MCP 客户端启动，EOF 即停 |

- 远程 HTTP/Streamable MCP 尚未实现（后续独立范围）；Web/Desktop/Android 继续直连 Go API。**Go 侧**提供 AI 客户端管理（`/api/v1/ai-clients`、`/api/v1/ai-clients/clean-retired-scopes`）与审计查询（`/api/v1/ai-audit`），均仅限管理员会话访问。
- AI 平台不直写 SQLite/TXT、不复制领域规则；所有业务读写均经 Go `/api/v1` 与 `aiauth` scope 强制校验。
- PC/NAS Go 服务独立运行；Android 已收口为纯客户端（原内嵌 Go 服务与设备结果包 Worker 已随 Phase 1 退役）。

## 2. 配置

全部通过环境变量/本地忽略文件注入，严禁写入仓库或日志：

| 变量 | 说明 |
|---|---|
| `QIMENG_API_BASE` | Go 服务 origin（本机/局域网/NAS）；HTTP 仅限回环/私网，远程必须 HTTPS 或既有隧道 |
| `QIMENG_API_TOKEN` | 受信执行端持有的凭据；优先使用最小 scope 的专用 AI 客户端令牌（`/api/v1/ai-clients` 或 `qimeng ai-client` 生成），避免长期使用管理员 Bearer |
| `QIMENG_AI_GRANTED_PERMISSIONS` | 本地工具/原语层权限白名单（未配置默认仅 `{"read"}`；写入须显式授予） |
| `QIMENG_AI_DISABLED_TOOLS` / `QIMENG_AI_READONLY` | 按工具 ID 禁用或一刀切只读开关；只读模式阻止全部副作用工具与原语 |
| `QIMENG_AI_OPENAPI` / `QIMENG_AI_RULES` | 排障时覆盖 OpenAPI / 规则源路径 |
| `QIMENG_AI_LOCK_DIR` | 整理锁目录（受限沙箱可指向可写目录） |
| `QIMENG_AI_READ_ROOTS` | 本地只读授权根（逗号/分号分隔绝对路径）；未显式授权目录默认拒绝，模型传参不能扩大授权 |
| `QIMENG_AI_WRITE_ROOTS` | 本地写入授权根；与读根分开授权，写操作不能借读根落盘 |
| `QIMENG_AI_MEDIA_ROOTS` | 允许只读内容扫描的媒体根（同时计入读根；未配置时拒绝扫描） |
| `QIMENG_AI_STORAGES` | 逻辑存储 `storageId=绝对路径`（分号/逗号分隔）；storage 根本身即读授权，写入仍需加入 `QIMENG_AI_WRITE_ROOTS`；`files.browse` 用它生成/解析 `fileRef` |
| `QIMENG_AI_STATE_DIR` / `QIMENG_AI_TASK_ID` | 执行端私有状态根（`resultRef`/`artifactRef`/预算账本）与跨 CLI/MCP 共享预算 ID |
| `QIMENG_AI_RATE_LIMIT_PER_MINUTE` | Go 服务端单 AI 客户端每分钟请求上限（默认 600；`0` 关闭限流；config `ai.rate_limit_per_minute`） |
| `QIMENG_AI_RATE_LIMIT_BURST` | Go 服务端令牌桶突发容量（默认 120；须为正整数；config `ai.rate_limit_burst`） |

- 工具发现遵循两层漏斗：优先调用 `guide(scene)` 加载单场景隔离清单（11 场景、单次 ≤2,048 B UTF-8），再直接调用 19 个高内聚工具；大结果 `resultRef` 与研究图片 `artifactRef` 统一经 `read_ref` 分页续读。
- 本地未入库文件：`files.browse` 返回 `fileRef` / 相对路径 / 分页游标与 `likelyIncomplete` 完整性标注，不向模型暴露物理绝对路径；已入库资产/作者/标签/关联仍只走 Go `/api/v1`。
- `QIMENG_AI_MCP_DOMAINS` 只收窄业务工具暴露面，安全发现元工具（`guide`、`read_ref`、`files.browse`、`health.check`）保持可见；标准 MCP 客户端仍可能拉取 `tools/list`，过滤仅降低暴露面而非权限边界。
- 诊断与日志（`OBS-3`/`OBS-4`/`BL-MCP-1`/`BL-DIAG-1`）：`health.check` 默认轻量核验服务端与本机存储根并输出脱敏 `localIngestReady`/`localIngestWarnings`，并支持按需挂载 `includeDiagnostics`（`GET /api/v1/system/diagnostics`）、`includeServerLogs`（`GET /api/v1/system/logs`）、`includeClientLogs`（`GET /api/v1/client-logs`）及 `includeDiagnosticBundles`/`diagnosticBundleId`（`GET /api/v1/diagnostics/bundles*`，自动封顶 `limit<=100`），老服务端返回 404/403/5xx 时优雅降级为 `available=false`。
- MCP 客户端占位配置示例见 [tools/ai_maintenance/README.md](../tools/ai_maintenance/README.md#6-mcp-stdio-适配器配置)。

## 3. 版本与兼容

| 版本 | 来源 | 兼容规则 |
|---|---|---|
| `platformVersion` (`3.0.0`) | `versions.py` | 工具包发行版本，独立升级 |
| `toolContractVersion` (`4.0.0`) | `versions.py` | 工具 ID/Schema/错误契约版本；变化后旧计划按 `PLAN_VERSION_MISMATCH` 拒绝 |
| `rulepackVersion` (`2026-12-26.1`) | `rules.json` / `versions.py` | 规则包版本；变化后须按新规则重新预演/构建 |
| `openapiSha256` | 目标 Go 实例 | 仅用于来源/构建追踪；单工具按端点+方法+字段独立核对兼容性 |
| Go API 版本 | `/api/v1/instance` / `/api/v1/system/status` | 只增协议优先；AI 平台按工具能力核对降级，不猜测旧参数 |

- 升级 AI 工具包：替换 `tools/ai_maintenance/`（或可移植分发包）后运行 `qai version` / `qai tools list` 自检；无需重建三端。
- 升级 Go：先发布协议与实现，再按需更新 AI 工具包；旧工具包与新服务端间通过逐工具端点/字段核对报告可用性。
- 工具变更：新增/废弃仅在注册表与对应实现维护；普通写工具一步直执行并支持 `dryRun=true`，仅 `asset.trash`、`duplicate.manage(merge)`、`author.upsert(merge)` 三项高危写强制 `confirm=true`。

## 4. 运行、并发取消与安全

- **凭据与脱敏**：token 仅注入可信执行端进程环境，不进入模型上下文/工具参数/日志；输出与子进程研究脚本自动脱敏/剥离 `QIMENG_API_*` 且 `shell=False`。
- **双层授权**：工具层 `QIMENG_AI_GRANTED_PERMISSIONS`（默认仅 `read`）只是本地收窄；**最终权限由 Go `aiauth` 强制**（15 个活跃 scope 见 [AI_PLATFORM_API_GAPS](AI_PLATFORM_API_GAPS.md#42-现行-scope-清单15-个活跃--5-个已退役)，未映射写请求默认 403 `FORBIDDEN_SCOPE`）。管理员 Bearer 仅用于人工管理，风险背景见 [ADR-0056](adr/0056-独立AI接入平台架构.md) §5 与 [ADR-0057](adr/0057-AI客户端凭据与细粒度权限模型.md)。
- **AI 客户端管理与退役 scope 清理（`OBS-5`）**：创建/列表/撤销/轮换与 `POST /api/v1/ai-clients/clean-retired-scopes` 均**仅接受管理员会话**（AI Bearer 即使持 `admin` scope 也返回 403 `FORBIDDEN_SCOPE`）。明文 token 仅在创建/轮换响应出现一次，服务端只存哈希；撤销/轮换经约 5s 内存缓存窗口传播。存量库加载 `scopes_json` 时自动剥离 5 个已退役 scope 并记 Warn；管理员可先以 `{dryRun: true}` 调用 `clean-retired-scopes` 预览，确认后幂等清理（纯退役客户端仅在显式 `revokeRetiredOnly=true` 且非 `dryRun` 时撤销、绝不删行）。
- **限流**：按 AI 客户端进程内令牌桶（默认 600/min、burst 120），超限返回 429 `RATE_LIMITED` + `Retry-After`；多实例部署不共享配额。
- **并发与取消**：MCP stdio 收到 `tools/call` 后在独立线程执行，主循环继续读取 stdin 以响应 `notifications/cancelled`；只读工具取消可立即返回 `-32800`，**有副作用工具被取消时不提前返回**（防止“已取消”与实际继续写入产生不确定状态）。副作用写入中断后不自动重放，由可信端 CLI `admin task status/list/reconcile/renew` 基于只读回读核销。
- **审计**：Go 侧 `ai_audit` 记录 AI 写请求（含被拒绝）的客户端/方法/路径/动作/状态/请求 ID（仅元数据、不记正文），管理员会话经 `GET /api/v1/ai-audit` 查询。
- **禁止**：任意 SQL、无边界文件访问、任意 shell/服务器命令；`8420` 真库严禁测试写入。

## 5. 部署形态（未来 NAS）

- NAS 上 Go 服务作为稳定业务底座；AI 平台可独立安装目录、独立升级/回滚，不要求容器化或插件市场。
- NAS 场景可把 CLI / stdio MCP 放在受信执行端（如 NAS 本机或运维机），通过 `QIMENG_API_BASE` 指向 NAS Go 服务（同机入库还需在**服务端进程**配置 `QIMENG_INGEST_LOCAL_ROOTS`）；长期常驻或远程 AI 接入属于后续独立范围，须另行评审凭据隔离与网络边界。
- PC 与 Android 保持独立运行；Android 为纯客户端，不承载服务端或本地 AI 执行器。

## 6. 当前未实现 / 待验证边界

- 远程 Streamable HTTP MCP、OAuth、常驻守护进程、容器编排、Web AI 客户端管理 UI、动作级确认 token 与多实例共享限流均未实现。
- 真实 NAS 硬件验收、网络文件系统/跨卷复制/多用户权限下的 `fileRef` 验收尚未完成；stateless cursor 在扫描上限处仅提示收窄。
- `ffprobe`/`ffmpeg` 外部子进程读取本地媒体时仍存在检查后换链窗口（TOCTOU 理论边界）。
- 主干已推进至 `master@21cb2d9e`（含 PR #104–#107；原下一阶段总控任务书已结项归档至 [NEXT_PHASE_TASKBOOK-ARCHIVE-20261226](history/NEXT_PHASE_TASKBOOK-ARCHIVE-20261226.md)），各端装机凭证与未验边界统一见 [HANDOVER](HANDOVER.md)。
