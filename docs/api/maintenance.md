# API：持久维护任务队列（已于 Phase 5 `D-02` 退役）

> [API 目录与全局约定](../GUIDE_API.md)。历史背景见 [ADR-0054](../adr/0054-持久维护任务队列.md) 与 [Phase 1–5 重构归档](../history/REFACTOR-PHASE-1-5.md#2-phase-15-已结项架构裁决归档)（原裁决 `D-02`）。

## 退役说明（Phase 5 `P5-3`）

日常媒体库维护已确立由对话 AI 直接调用精简 MCP 工具 + Go 服务端权威原语完成（`D-18`），原重型异步维护任务队列与外部执行器租约通道已按 `D-02` 正式退役：

- **已移除的协议与服务端代码**：`/api/v1/maintenance/jobs*`、`/api/v1/maintenance/executor/*`、`server/internal/maintenance/`、`server/internal/httpapi/maintenance*.go`、`server/internal/store/queries/maintenance.sql` 与 `maintenance_worker` 配置项；
- **历史迁移保留（ADR-0011）**：`server/migrations/0023_maintenance_jobs.{up,down}.sql` 保持原样不改不删，存量 SQLite 表保留静默不读写；
- **存量 AI 凭据平滑兼容（`D-01`）**：`maintenance.read`、`maintenance.write`、`maintenance.execute` 已移出 `aiauth.knownScopes` 签发白名单并纳入 `retiredScopes`；存量凭据加载时显式剥离并记结构化 `Warn`，不阻断同凭据其余有效 scope；
- **替代能力**：常规入库、缺号自省、批量整理、重复体检合并与热备快照均直接走同步/有界 Go `/api/v1/*` 原语与 MCP 一步直执行通道。
