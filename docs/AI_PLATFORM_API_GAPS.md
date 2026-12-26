# Go 业务 API 缺口与 AI 客户端权限模型

> [!NOTE]
> **现状与退役说明（2026-12-26，对齐 schema `0032` / `ADR-0060`）**：Phase 1–5 已**退役移除** `deviceapply`、`portablebackup`、`localsync`、`syncchannel`、`maintenance` 异步队列/执行器及其对应的 5 个 scope（`device.apply`、`backup.restore`、`maintenance.read`、`maintenance.write`、`maintenance.execute`）；`server/internal/aiauth/scope.go` 加载存量凭据时平滑剥离并记 Warn，历史迁移 `0023`/`0024`/`0026` 保留。现行活跃 scope 共 **15 个**（`PATCH`/`DELETE /api/v1/tags/{tagId}` 已按 `ADR-0060` 收口为管理员会话独占，AI 凭据 403）。协议权威以 [api/openapi.yaml](../api/openapi.yaml) 为准，安全细节见 [SECURITY](SECURITY.md)，装机与现行边界见 [HANDOVER](HANDOVER.md)（已结项重构台账归档于 [重构归档](history/REFACTOR-RUNBOOK-ARCHIVE-20261221.md)）。

> 决策记录见 [ADR-0057](adr/0057-AI客户端凭据与细粒度权限模型.md)。独立 AI 工具平台（[`tools/ai_maintenance/`](../tools/ai_maintenance/README.md)）仅做工具适配、规则导游与受控编排，不复制领域逻辑；权限最终由 Go 服务端强制。

## 1. 目标与边界

- 让**可信 AI** 在授权范围内自由调用、组合现有 Go 业务能力；工作流配方（`recipes/`）与 `guide(scene)` 只是引导与模板。
- 使用专用 AI 客户端凭据、细粒度 scope、可撤销与只增写审计；管理员 Bearer 不作为长期 AI 执行端凭据。
- 低风险写入（作者资料补全、媒体关联、整理、入库）可在授权 scope 内一步执行并支持 `dryRun=true`；高风险操作（删除、不可逆覆盖、合并）需独立 scope 与确认门禁。
- 不提供任意 SQL、无边界文件访问或任意服务器命令执行。

## 2. 现行 Go API 能力复核（按域）

| 域 | 现行能力（OpenAPI 证据） | 对 AI 的可用性 |
|---|---|---|
| 作者 | 列表/详情/查询/建议/新建/改名/删除、档案 GET/PUT（含 `revision`/候选/X 原文与译文）、离线头像缓存 `PUT /authors/{id}/profile/avatar`、来源区、原子合并、镜像配置、TXT 导入/导出/重建 | 完整；AI 侧由 `author.query`、`author.upsert`、`author.avatar.update` 封装 |
| 媒体/资产 | 分页检索（多值筛选/游标/自然序）、详情、直传/分片上传、无损替换、本机直入与批量入库 `ingest-local/batch`（含完整性门禁与 `503 VIDEO_PROBE_TIMEOUT` 独立错误）、移动、批量整理 `batch-organize`、缺号分析 `sequence-gaps`、回收站、标签、作者关联、出处角色显式标注、重复体检（精确/视觉相似 `duplicates/similar` 与成对忽略 `duplicates/ignores`）、缩略图/字幕/直链 | 完整；批量入库/整理已原生提供（1..100 项） |
| 库/目录 | 库列表/注册/启停/移除、库级媒体类型白名单 `allowed-media-types`、目录树、扫描状态 | 完整 |
| 热备快照 | `/api/v1/backups*` 库文件热备快照导出/列表/删除/校验（不含在线恢复；停服恢复见 [RESTORE](RESTORE.md)） | Go 端点保留，归属 `backup.export` scope（旧 MCP `backup.export` 工具已退役） |
| 研究 | provider/Lens 网关（默认关闭、SSRF 与显式代理边界）、研究上下文 | 可选；默认关闭 |
| 鉴权/审计/观测 | 管理员会话、`ai_clients` 凭据与 scope、HTTP 管理与 `clean-retired-scopes`（`OBS-5`）、`ai_audit` 写审计与查询、脱敏日志与运行诊断（`client-logs`/`diagnostics/bundles`/`system/logs`/`system/diagnostics` 含 `localIngestReady`/`system/phash-backfill`） | 完整 API 面；仍缺动作级确认凭据（复杂 Web 审批 UI 明确不做） |

### 已退役模块与端点（仅历史留痕，不可调用）

| 已退役域 | 退役模块/端点 | 替代方式 / 备注 |
|---|---|---|
| 本机同步 | `localsync` / `syncchannel`、`GET /local-sync/status`、`POST /local-sync/trigger` | Phase 1 退役；同机入库改走 `ingest-local` / `ingest-local/batch` |
| 便携备份 | `portablebackup`、v2 JSON 导入导出 | Phase 1 退役；灾备改走热备快照与停服恢复 |
| 维护异步队列与执行器 | `maintenance` ledger / Go Worker、`/api/v1/maintenance/executor`（原 ADR-0058） | Phase 1/5 退役；不再有外部执行器租约领取通道 |
| 设备结果包 | `deviceapply`、设备结果包 Worker/API | Phase 1 退役；Android 收口为纯客户端 |

## 3. 缺口清单（现状更新）

| 编号 | 缺口 | 现状与影响 | 优先级 / 状态 |
|---|---|---|---|
| G1 | AI 客户端凭据与 scope | 已实现 `ai_clients` 凭据 + 服务端 scope 强制 + `/api/v1/ai-clients` HTTP 管理（仅管理员会话；创建/列表/撤销/轮换 + `OBS-5` `clean-retired-scopes`） | **已实现**（无管理 UI） |
| G2 | 业务操作审计与归属 | 已实现 `ai_audit` 只增写审计（AI 写请求含被拒绝；管理员不写）及 `GET /api/v1/ai-audit` 只读查询 | **已实现**（无查询 UI） |
| G3 | 服务端强制高风险确认 | 已有独立高风险 scope（`author.destructive`/`asset.delete`/`admin`）与 MCP 层 `confirm=true`；动作级短期确认 token 尚未实现 | P2（部分） |
| G4 | 外部执行器领取协议 | 历史 ADR-0058 通道（`/api/v1/maintenance/executor`）已随 Phase 1/5 退役，当前不再维护外部队列领取模型 | **已退役** |
| G5 | 外部 AI 大批量组合操作 | **Phase 5 已落地** `POST /api/v1/assets/batch-organize` 与 `POST /api/v1/libraries/{id}/ingest-local/batch`（单批 1..100 项，复用领域服务，逐项返回结果）；其余操作继续保持可组合单对象端点 | **已按需落地**（Phase 5） |
| G6 | 设备身份/配对 | 随设备结果包与 Android 内嵌模式退役，当前仅保留可选 `device_ids` 历史字段；独立设备配对非当前优先级 | P3（低优） |
| G7 | 作品/组图/剧集数据模型 | 作品编号仍以纯函数文件名约定为准，不建第二套实体表 | 未来 |
| G8 | 限流与费用/资源预算 | 已实现按客户端进程内令牌桶（默认 600/min、突发 120，超限 429 `RATE_LIMITED` + `Retry-After`）；多实例共享配额与按客户端并发配额未实现 | P2（限流已实现） |

## 4. AI 客户端权限模型

### 4.1 凭据

- 表 `ai_clients`（migration `0025`）：`id`、名称、密钥哈希（明文仅创建/轮换时输出一次）、`scopes_json`、`device_ids_json`（历史字段）、`expires_at`/`revoked_at`/`last_used_at`。
- 鉴权：管理员会话优先、AI 客户端 Bearer 其次，禁止互相升级；AI 命中后按 `method + path` 强制 scope，未映射写请求默认 403 `FORBIDDEN_SCOPE`。
- 撤销/轮换经内存缓存约 5s TTL 传播到同进程其他请求。

### 4.2 现行 Scope 清单（15 个活跃 + 5 个已退役）

权威定义见 [`server/internal/aiauth/scope.go`](../server/internal/aiauth/scope.go) 与 `api/openapi.yaml`；路由映射见 [`server/internal/httpapi/aiclient.go`](../server/internal/httpapi/aiclient.go)：

| 活跃 scope | 允许操作面 | 风险 |
|---|---|---|
| `read` | 库/资产/作者/标签/统计/精确及视觉相似重复体检与已允许列表、脱敏 `client-logs`/`diagnostics/bundles`/`system/logs`/`system/diagnostics`/`system/hash-backfill`/`system/phash-backfill` 只读查询 | 低 |
| `research` | `/api/v1/research/*` 研究网关（服务端仍默认关闭） | 低 |
| `author.write` | 作者新建/改名、档案与离线头像缓存写入、来源区维护（不含删除/合并） | 中 |
| `author.destructive` | 作者删除与原子合并（不可逆） | 高 |
| `asset.author.write` | `PUT /api/v1/assets/{id}/authors` 替换资产作者关联 | 中 |
| `asset.write` | 资产元数据/出处角色标注、标签/时间轴关联（含解除关联）、点赞/收藏/进度、浏览事件 | 中 |
| `asset.upload` | `POST /assets/upload`、`/uploads*` 分片会话、`POST /assets/{id}/replace` 原件无损替换 | 中 |
| `asset.delete` | `DELETE /assets/{id}`（移回收站）与回收站永久删除/清空 | 高 |
| `tag.write` | 创建标签定义（`POST /api/v1/tags`；`PATCH`/`DELETE /api/v1/tags/{tagId}` 仅限管理员会话，AI 凭据 403，`ADR-0060`） | 中 |
| `source.write` | 维护来源自定义词表与自定义出处组 | 中 |
| `library.write` | 注册/扫描/启停/移除库、库级白名单，以及 `POST /libraries/{id}/ingest-local` 与 `ingest-local/batch` | 中 |
| `media.organize` | `POST /assets/{id}/move`、`POST /assets/batch-organize`、`POST /dirs` | 中 |
| `trash.restore` | `POST /trash/{id}/restore` 从回收站恢复资产 | 中 |
| `backup.export` | `/api/v1/backups*` 热备快照导出/列表/管理（不含在线恢复） | 中 |
| `admin` | 管理面保留 scope；当前未映射任何 AI 可调用管理写端点（仍 403 `FORBIDDEN_SCOPE`） | 高（保留） |

**已退役 scope（历史兼容表，仅剥离不授信）**：

| 已退役 scope | 退役原因 | 存量兼容行为 |
|---|---|---|
| `device.apply` | Phase 1 退役 `deviceapply` | `parseStoredScopes` 自动剥离并记 Warn；新建凭据严格拒绝；可通过管理员 `POST /api/v1/ai-clients/clean-retired-scopes` 清理 |
| `backup.restore` | Phase 1 退役在线便携恢复 | 同上 |
| `maintenance.read` | Phase 1/5 退役 `maintenance` 异步队列 | 同上 |
| `maintenance.write` | 同上 | 同上 |
| `maintenance.execute` | Phase 1/5 退役外部执行器通道 | 同上 |

### 4.3 强制点与管理面保护

- HTTP 中间件：认证 → 身份类型（管理员/AI 客户端）→ `requiredAIScope` 映射检查 → handler；未授权 403 `FORBIDDEN_SCOPE`。
- 管理面（`/api/v1/ai-clients*`、`/api/v1/ai-audit*`、`/metrics`、`GET/PUT /api/v1/config`、`GET /api/v1/system/status`、`POST /api/v1/client-logs`）对 AI Bearer 一律拒绝。
- 日常 AI 使用最小 scope 的专用客户端凭据；管理员 Bearer 仅保留给人工管理（风险边界见 [ADR-0056](adr/0056-独立AI接入平台架构.md) §5 与 [ADR-0057](adr/0057-AI客户端凭据与细粒度权限模型.md)）。
- 审计：`ai_audit` 只记录 AI 写请求元数据（不含正文与凭据）；`ai-clients/clean-retired-scopes` 支持 `dryRun` 与显式 `revokeRetiredOnly`。

## 5. 与 AI 工具平台的分工

- Go：业务规则唯一实现、事务/并发/文件/热备、权限与审计强制。
- AI 工具平台：19 个高内聚工具、11 场景 `guide(scene)`、CLI/stdio MCP、预演/回读与本地 `fileRef`/`artifactRef` 封装；**不复制**领域逻辑、不建第二套业务数据库或队列。
- NAS：Go 服务为稳定底座；AI 平台独立更新/部署；Android 为纯客户端。

## 6. 分阶段演进摘要

| 阶段 | 内容 | 状态 |
|---|---|---|
| P0 | 方案与 ADR-0057 基线设计 | **已历史完成**（2026-11-07） |
| P1 | `ai_clients` 凭据 + scope + `ai_audit` + CLI 管理 | **已交付**（2026-11-07） |
| P2 | HTTP 管理、审计查询、限流与外部执行器通道 | **HTTP 管理/审计/限流已保留；外部执行器通道已于 Phase 1/5 退役**；动作级确认凭据仍待选型 |
| P3 / Phase 5–PR #92 | `batch-organize`、`ingest-local/batch`、`clean-retired-scopes`、`localIngestReady`、`diagnostics/bundles`、`duplicates/ignores` 等按需能力 | **已合入 `master@061ef641` 并装机**（含 PR #89 / PR #92） |
| PR #104–#108 + 本批 | 双域层级标签作用域校验与管理员独占收口（schema `0031`→`0032` / `ADR-0060`）、sidecar 植入与 13 根图集标签树收拢、退役凭据 `clean-retired-scopes` 现网清理、MCP `2026-12-26.1`（Keep-Alive 连接池 + 防打散引导）与 `OBS-2`/NAS 后端性能调优 | **PR #104–#108 已合入 `master@32fb61ae` 并更新 PC 装机**（详见 [HANDOVER](HANDOVER.md)） |
| 未来 | 作品/季/剧集模型（G7）、NAS 常驻执行器、管理 UI | 独立设计与硬件验收，不在当前范围 |

## 7. 非目标

- 任意 SQL、无边界文件系统访问、任意服务器命令/shell 执行；
- 默认授予 AI 管理员权限或恢复/迁移能力；
- 在 AI 层重建业务规则、维护队列或设备结果包协议；
- 为尚未存在的需求提前建设插件市场、分布式执行器或作品/剧集数据库。
