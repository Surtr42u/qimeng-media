# API：库文件热备快照

> [API 目录与全局约定](../GUIDE_API.md)。本页解释用法，字段/路径/schema 以 [OpenAPI](../../api/openapi.yaml) 为准；正文日期只标记机制来源。跨端 JSON 便携导入导出端点（`POST /import/qimeng-backup`、`GET /export/qimeng-backup`）已于 Phase 1 退役，历史记录见 [便携迁移退役说明](../domain/migration.md)。
> **代码落点**：`server/internal/httpapi/backups.go`、`server/internal/backup/`、`server/internal/store/vacuum.go`、`server/cmd/qimeng/`（`restore-snapshot`）。

## 备份热备

端点：POST/GET /backups、PUT /backups/schedule、GET /backups/{name}/file、DELETE /backups/{name}

**2026-09-19 新增（任务Q 批B），2026-11-30 原子落盘与校验加固**：SQLite 库文件级在线快照（`VACUUM INTO`，WAL 下安全不停服，SQLite ≥3.27），存 `DataDir/backups/qimeng-YYYYMMDD-HHMMSS.db`（本地时间命名）。创建流程固定为**先写同目录 `.tmp` 临时文件 → 只读连接（`mode=ro&_query_only=1`）执行全量 `PRAGMA integrity_check` → 流式计算并写 `.sha256.tmp` 刷盘（标准 `sha256sum` 格式，权限 `0600`）→ 再次确认目标不存在后依次原子 `os.Rename` 转正 `.sha256` 与 `.db`**；任意一步失败均清理本次 `.tmp`/`.sha256.tmp`（转正冲突不伤已有健康快照或其 `.sha256`），绝不暴露半成品、绝不覆盖已有健康快照。POST 手动触发（201 返回 BackupInfo{name,sizeBytes,createdAt}；
**409 BACKUP_IN_PROGRESS** = 已有快照进行中——定时调度与手动共用防重入闸）；
GET 一次往返拿全 `{items, schedule{enabled,intervalHours,retention}}`（`items` 仅列出已转正的正式 `.db` 快照，绝不暴露 `.tmp` 或 `.sha256`；schedule 回显**当前生效值**：含 PUT /backups/schedule 覆盖值，未覆盖时为启动配置；
默认 true/24h/7 份）。**PUT /backups/schedule（2026-10-03 第四百四十笔，热生效批）**：全量提交三键 `{enabled, intervalHours(1–8760), retention(1–365)}`，服务端**先持久化再热生效、无需重启**——写 kv_settings（键 backup_schedule，migrations/0003 既有 KV 机制）后立即驱动调度器（interval 变更重置周期计时=从保存时刻重新起算；
enabled=false 只停定时面，手动触发仍可用；
retention 即时作用于下次轮转）；
校验失败 400 且两步都不做（无「看似生效、重启回退」半态）。**优先级：本端点保存值 > env `QIMENG_BACKUP_*` > yaml `backup:` > 默认**——保存过一次后 env/yaml 对调度三键不再生效，重新 PUT 即改写（覆盖值损坏时启动回落 env/yaml，不锁死调度）；
GET …/file 下载 `application/octet-stream` + Content-Disposition attachment（支持 Range）；
DELETE 删除单份（物理删除，204；快照可再生不走回收站）与自动轮转 `rotate()` 均**联动清理对应的 `.sha256` sidecar**（缺失忽略，避免遗留孤儿校验文件）。{name} 严格白名单 `^qimeng-\d{8}-\d{6}\.db$`（非法 400 INVALID_PARAM，天然拒绝 `.tmp`/`.sha256`）+ 服务端 os.Root 锚定备份目录；
**快照含 argon2 口令哈希 = 敏感数据**，全端点 Bearer 鉴权（见 SECURITY.md「备份快照」节）。**恢复 = 停服后执行离线 CLI `qimeng-server restore-snapshot`（见 [离线快照恢复](../RESTORE.md#离线快照恢复restore-snapshot)，支持 `.sha256`/`integrity_check` 校验、`--dry-run`、旧库保护性备份与 `--remap-root` 路径重映射，不开放在线恢复 HTTP 端点）**。**Web 管理面撤下（2026-10-04，用户拍板「用不到」）**：维护页「库文件快照备份」卡移除——服务端端点与自动备份调度原样运行（快照继续按计划生成/轮转），下载/删除单份可通过已鉴权 API 或受控读取 backups 目录；调度参数通过 API 热更新，未保存过覆盖值时也可用 `QIMENG_BACKUP_*`。

## 快照调度与 UI 状态

快照调度 PUT 热生效，API 可读写；Web 调度卡已撤下。快照只含库文件，不含原件；恢复需停服替换库文件。停服恢复、独立原件副本、WAL 隔离及可重复演练见 [恢复指南](../RESTORE.md)；设备剩余验收见能力地图。
