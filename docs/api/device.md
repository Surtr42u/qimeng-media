# API：设备结果包（PC→手机无前台维护，Phase 1 已退役）

> [API 目录与全局约定](../GUIDE_API.md)。历史背景见 [ADR-0055](../adr/0055-手机无前台维护结果包协议.md) 与 [Phase 1–5 重构归档](../history/REFACTOR-PHASE-1-5.md) 裁决 `D-01`；原完整协议与退役前 Android Worker 设计留档见 [API-DEVICE-RETIRED](../history/API-DEVICE-RETIRED.md)。

## 退役说明（Phase 1 `P1-2` / `P1-3`）

项目已收口为单中心 Go 服务端 + 纯客户端架构，原跨端设备结果包协议与手机后台应用通道已整体退役移除：

- **已移除的协议与代码**：7 个 `/api/v1/device/apply-tasks*` 端点、`server/internal/deviceapply/` 包、Android `DeviceApply*` Worker/页面及 `device.apply.*` AI 工具；
- **历史迁移保留（ADR-0011）**：`server/migrations/0024_device_apply_tasks` 与 `0026_device_apply_verification` 保持原样不改不删，存量表保留静默不读写；
- **存量 AI 凭据平滑兼容（`D-01`）**：`device.apply` 已移出 `aiauth.knownScopes` 签发白名单并纳入 `retiredScopes`；存量凭据加载时平滑剥离并记 `Warn`，不阻断同客户端其余有效 scope（见 [SECURITY](../SECURITY.md)）。
