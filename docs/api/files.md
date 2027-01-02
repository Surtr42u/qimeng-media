# API：上传、整理与回收站

> [API 目录与全局约定](../GUIDE_API.md)。本页解释用法，字段/路径/schema 以 [OpenAPI](../../api/openapi.yaml) 为准；正文日期只标记机制来源。
> **代码落点**：`server/internal/httpapi/{upload,uploads,ingest_local,filing,batch_organize,replace,duplicates,trash,assets_namesuggest,assets_sequence_gaps}.go`、`server/internal/{mediawrite,filing,uploadsess,perceptualhash}/`。

## 入库通道选型与本机直接入库（2026-11-28）

- **选型原则**：源文件与媒体库同机/同分区（含局域网挂载）→ 走本机直接入库 `POST /api/v1/libraries/{libraryId}/ingest-local`（同盘 `rename` 毫秒级）；外网、手机 App、跨设备 → 走 `POST /assets/upload` / `POST /uploads` 分片流式上传。两者共用 `mediawrite` 入库管线，索引结果完全一致。
- **请求 `{sourcePath, fileName, directory?, move?}`**：
  - `sourcePath` 须位于 `ingest_local.read_roots`（`QIMENG_INGEST_LOCAL_ROOTS`，空则一律拒绝）内绝对路径；目标目录限库根内；文件名走清洗/扩展名白名单 + 魔数嗅探。
  - **防写入中抢跑与容器完整性硬门禁**：拒绝未完成下载临时后缀（`.part`/`.tmp`/`.crdownload`/`.tdl`/`.downloading`/`.aria2`/`.partial`）；近 2s 修改源文件复核写入稳定性与落位大小，变动中返回 `409 SOURCE_BUSY`；本机入库、直传、分片完成与无损替换均在落盘前执行纯 Go 容器完整性校验（视频另走可选 `ffprobe` 15s 超时兜底 + 250ms 短退避重试 1 次），不完整/截断返回 `422 INCOMPLETE_MEDIA`，连续探测超时独立返回 `503 VIDEO_PROBE_TIMEOUT`（明确提示磁盘或系统繁忙、文件未必损坏，可稍后重试，绝不误报为截断）；批量本机入库单项命中 `SOURCE_BUSY`/`INCOMPLETE_MEDIA`/`VIDEO_PROBE_TIMEOUT` 时写入单项错误码且不中断同批其他完整文件。
  - `move` 默认 `true`：同分区原子 `rename`；跨分区复制 → 长度+SHA256 复核 → 建索引成功后删源。`move=false` 仅复制保源；任意失败不丢源。
  - **幂等与防覆盖**：目标已存在且 size+SHA256 一致 → `200 {status:"already_present"}`（源不动）；内容不同 → `409`（绝不覆盖）。本通道不删库内资产。
- **响应、Go Scope 分叉与 AI 侧边界**：`IngestLocalResult` 成功入库返回 `201`（`status=ingested`）。**Go `aiauth` scope 分叉**：`POST /api/v1/libraries/{libraryId}/ingest-local` 与 `POST /api/v1/libraries/{libraryId}/ingest-local/batch` 归属 `/api/v1/libraries/` 写路由，需 **`library.write`** scope；而 `POST /api/v1/assets/upload`、`/api/v1/uploads*` 与 `POST /api/v1/assets/{id}/replace` 需 **`asset.upload`** scope（以 `server/internal/httpapi/aiclient.go` 为准）。MCP 侧现行统一入口为 `asset.ingest(mode='local')`（单批 ≤100 项，支持 `paths`/`items`/`folder` 展开、`dryRun=true` 预演，底层调用 `ingest-local/batch`，源须在 `QIMENG_AI_STORAGES` 内且不在库根内），见 [ai_maintenance/README](../../tools/ai_maintenance/README.md#5-filerefartifactref-与安全边界)；服务端 `QIMENG_INGEST_LOCAL_ROOTS` 与 AI 侧 `QIMENG_AI_STORAGES` 独立配置，不可互代。

## 上传整理

> `mediawrite` 负责文件/事务/富化/通知，`uploadsess` 持有分片会话，`httpapi` 仅协议与错误映射。

- **容量边界**：已取消单文件业务大小上限（`ClientConfig.maxBytesMb` 保留正数哨兵兼容旧 SDK）；保留声明长度/可用空间检查（未知长度收流每 8 MiB 复核余量）、扩展名+魔数+路径四道校验，以及分片全局存储资源预算（默认 32 活跃会话 / 8 GiB 暂存，可配置）。
- **核心端点**：
  - `POST /assets/upload`：流式直传（`libraryId` 必填，`dir`/`filename` 可选，原 ADR-0023 挂靠参数已退役）；同名自动改名 `名 (2).ext`，原样落盘不转码。
  - **断点续传（ADR-0028，双端 ≥16 MB 自动分片）**：
    - `POST /uploads`（`{libraryId, fileName, size, contentType?, dir?}`）：创建即跑文件名/路径/扩展名/库可用/`autoAccept`/空间预算前置校验，201 返回 `UploadSession{id, offset, size}`。
    - `GET /uploads/{id}`：探测权威 `offset`；7 天内已完成返回 `offset=size`，未知/过期 404。
    - `PATCH /uploads/{id}?offset=`：追加 `octet-stream` 分片；offset 不等返回 **409 + 权威 `UploadSession`**，超声明 size 400，单片超 32 MB 413，IO 错 500 且保会话。
    - `POST /uploads/{id}/complete`：复跑四道终检并入库，201 返回 `AssetDetail`；同名自动改名不报 409（仅 `uploadId` 参数冲突 409）；未传完 400，终检失败保会话可重试。
    - `DELETE /uploads/{id}`：放弃未完成会话（204，不清除已提交的 7 天完成凭据）。未完成会话内存持有（重启失效、无活动 24h 清扫），完成凭据跨重启存 7 天。
  - `POST /assets/{id}/move`：移动/改名保留关联与 ID，目标冲突 409；`newName` 含 U+FFFD 或无效 UTF-8 写入前报 400 `INVALID_FILENAME`；SQL 失败返回 500 并尝试无覆盖回滚（回滚受阻保留原件供核对）。
  - `GET/POST /dirs`：目录树查询与幂等新建目录。
  - `GET /assets/name-suggestions`（`libraryId` 必填，空 400/不存在 404）：作品名与序号联想（三级梯度、多风格位宽、组图页推下一作品编号、主体轮转、别名反查、cap 8），完整规则见 [domain/files](../domain/files.md#作品编号与组图页码2026-11-07-用户补充)。
- **Web 队列摘要**：上传工作台入队时冻结目标/作者/来源快照，未匹配作者文本不静默按无作者上传，清已结束记录不删服务端媒体。

## 上传任务重放、源时间与容量（ADR-0049）

- **`uploadId` 与 7 天去重**：直传 query 与分片创建 body 可选 `uploadId`（UUID）与 `sourceMtime`（Unix 毫秒）。新任务重试不得换 `uploadId`；完成凭据与资产同事务保留 7 天，同参重放原资产（不重计数/富化/通知），参数冲突 `409 UPLOAD_ID_CONFLICT`，原资产已删 `410 UPLOAD_ASSET_GONE`。旧无 ID 直传仍兼容但不承诺去重。
- **`sourceMtime` 约定**：缺省取接收时间；Android 首次上传固定入队时间并同步写归档副本、再传透传该时间；`addedAt` 始终为当前实例入库时刻，日期筛选用 `modifiedAt`（详述见 [domain/files](../domain/files.md#上传目标时间与重试边界adr-00420049)）。
- **容量与存储错误码**：会话数/暂存总预算含孤儿分片，超额 `429 UPLOAD_CAPACITY`；目录/余量不可用 `507 STORAGE_UNAVAILABLE`（配置见 [server/README](../../server/README.md#上传与存储预算)）。
- **客户端持久化与 AI 工具**：Web IndexedDB 故障可见且支持本地 IO 重试（不重发上传/换 ID），终态删失败写本地 `terminal` 标记；AI 侧现行上传入口为 `asset.ingest(mode='upload')`（支持单文件与批量 ≤100 项，Go scope 为 `asset.upload`，用稳定 `operationId` 派生 `uploadId` 并支持 `dryRun=true`；上传后按资产所属 `scope` 自动串联 `asset.update` 写入元数据并回读校验，串联需 `asset.write`、新建标签需 `tag.write`，半成功返 `status="partial"` 与 `nextAction`，严禁重复上传）；仅库内已投放文件才调 `library.manage(action='scan')` 并查状态核验。

## 上传整理（本机同步，Phase 1 已退役）

> **已于 Phase 1 `P1-2`（2026-11-30）整体移除**：原 `GET /local-sync/status`、`POST /local-sync/trigger`、`localsync`/`syncchannel` 包及 `QIMENG_LOCAL_SYNC_*` 配置全部退役，仅历史资产/作者行中的 `origin='local-sync'` 溯源值保留只读展示。同机批量入库统一走 `POST /api/v1/libraries/{libraryId}/ingest-local`（退役依据见 [ADR-0030](../adr/0030-local-folder-sync.md) 与 [SECURITY](../SECURITY.md#本机同步通道adr-0030phase-1-已退役)）。

## 回收站

- **端点**：`GET /trash`、`POST /trash/{id}/restore`、`DELETE /trash/{id}`、`DELETE /trash`（单删与清空均需二次确认）。
- **语义**：由 `mediawrite` 编排文件/meta/恢复事务、缩略图联动与到期清扫；恢复目标冲突自动改名，物理删除显式推进共享修订号（不另发 `library.changed`）。

## 文件操作失败重试

- 恢复返回 500 时保留回收站 meta 与已定落点，可用同 `trashId` 重试至提交成功。
- 续传 `complete` 入库失败保留已发布路径与分片源，重试同会话不再生成改名副本；封存后 `PATCH` 返回 400，应续调 `complete` 或放弃。
- 路径含静态符号链接/junction 一律拒绝写入；根目录须注册真实路径（边界见 [SECURITY](../SECURITY.md#文件访问与跨卷恢复一致性adr-0039--d-10)）。

## 结构化防重与原件无损替换（Phase 4 P4-3）

### 三通道结构化防重（`duplicatePolicy`）

直传（query）、分片创建/完成（body / query，complete 可覆盖创建策略）与 `ingest-local`（body）均支持 `duplicatePolicy`（`allow`/`skip`/`reject`，**缺省 `allow`**）：

| 策略 | 命中启用库同 `(size_bytes, content_sha256)` 时的行为 |
|---|---|
| `allow`（默认） | 照常落盘入库 `201`，响应附 `duplicateMatches: DuplicateAssetSummary[]` 提示已有副本 |
| `skip` | 不落盘、不建行、清暂存（`ingest-local` 不删源且 `sourceKept=true`），返回 `200` + `duplicateSkipped=true` + `duplicateMatches`（`ingest-local` `status=duplicate_skipped`） |
| `reject` | 不落盘、不入库、不删源，返回 `409 Conflict`、`code=DUPLICATE_ASSET` + `details.duplicates` |

> `ingest-local` 严格遵守 D-09：未撞 `size_bytes` 直接毫秒级 `rename`，仅撞大小时才算源 SHA-256。

### 原件无损替换（`POST /api/v1/assets/{assetId}/replace`）

- **契约与鉴权**：`AssetDetail` 含 `contentSha256` 与 `contentVersion`（正整数乐观锁，初始 1）。请求为 `multipart/form-data`（必填 `file`、`expectedContentVersion`，可选无路径分隔符的 `filename`）；鉴权需管理员会话或 `asset.upload` scope。
- **执行与联动**：版本不符返回 `409 CONTENT_VERSION_CONFLICT`；经 `file_intents(replace)` 与双 `os.Root` 先移旧件进回收站再原子转正新件，同事务更新元数据、递增 `content_version`、改名时同步作者 TXT；提交后清旧缩略图、发 `library.changed` 并安全迁移不冲突同茎字幕（冲突入 `warnings`）。
- **响应与旧件恢复**：`200 ReplaceAssetResult` 含 `previousTrashId` 与 `warnings`；从回收站恢复 `previousTrashId` 时因原 `assetId` 存活，自动分配全新独立 `assetId` 且不碰活资产统计与 TXT。

## 库级媒体类型白名单、编号序列、批量整理与批量入库（Phase 5 D-18 / D-19）

- **库级媒体白名单 `PUT /api/v1/libraries/{libraryId}/allowed-media-types`**（亦可建库指定，`GET /libraries` 回显）：数组值 `image`/`animated_image`/`video`（空=不限）。写入前按文件头魔数拦截（GIF 与动画 WebP 归 `animated_image`），拒收返回 `400 LIBRARY_MEDIA_TYPE_DISALLOWED` 并附 `detectedMediaType`/`allowedMediaTypes`/`suggestedLibraries`。
- **编号与缺号分析 `GET /api/v1/assets/sequence-gaps`**：必填 `libraryId`，可选 `source`/`character`/`directory`/`mediaType`/`limit`（默认 100，最大 200）；复用 `internal/filing` 返回 `existing`/`gaps`（上限 200 截断）/`next`（**强制优先最小缺号 `gaps[0]`**，无缺号才取最大正常编号 +1）及外挂字幕摘要（严格遵循 `<库父>/5  字幕/<库名>/...`，D-19）。
- **批量整理 `POST /api/v1/assets/batch-organize`**：单次 1..100 项，支持 `dryRun=true`、跨库双 `os.Root` 校验移动、按库 ID 升序加锁防死锁、`namingPrefix` 强制启用 `fillGaps=true`（按 `(libraryId, mediaBucket, normPrefix)` 精确前缀隔离并优先补最小空号，高序号在存在更小空号时强制回填、无更小空号原地 `unchanged`）、白名单校验、字幕随迁（失败回滚）与单事务路径/TXT 更新。
- **批量本机入库 `POST /api/v1/libraries/{libraryId}/ingest-local/batch`**：单条与批量（1..100 项，支持 `defaults`）均支持初始 `source`/`characters`/`characterEntries`（`source_origin='explicit'`）/`tags`/`authorIds`/`newAuthorNames`（仅常规库）。逐项报告 `ingested`/`already_present`/`duplicate_skipped`/`failed`，单项失败不中断整批，保留 D-09 快路径。

## 同指纹重复体检与事务合并（Phase 4 D-11 / ADR-0059）

- **`GET /api/v1/duplicates`**（`limit` 1–200/`offset`/`libraryId`/`kind`，AI `read` scope 可读）：按启用库非空 `content_sha256`（≥2 条）分组并返回可释放字节数、关联计数与字幕摘要；跨 `normal`/`cos` 标 `crossKind=true`，仅组内有 ≥2 条同 `kind` 时 `mergeable=true`。
- **`POST /api/v1/duplicates/merge`**（仅管理员会话，`{keepAssetId, mergeAssetIds, idempotencyKey?}` 及 `Idempotency-Key` 头兜底）：强校验启用库、非空同哈希、同 `kind`（错则 `409 CROSS_LIBRARY_KIND_MERGE_FORBIDDEN` / `CONTENT_HASH_MISMATCH` / `IDEMPOTENCY_CONFLICT`；同键重放 `200 replayed=true`）。单事务全量并集关联、按 [ADR-0059](../adr/0059-同指纹重复合并与浏览事件归并例外.md) 归并 `view_events` 并重算 `asset_daily_stats`、同步 TXT 与 `asset_merges` 审计；副本原件经双 `os.Root` 移入回收站并随迁不冲突字幕。

## 视觉相似候选体检与感知哈希补算进度（Phase 6 D-13 / P6-1）

- **`GET /api/v1/duplicates/similar`**（只读，AI `read` scope 可读）：支持 `limit`（1–100 默认 30）/`offset`/`libraryId`/`kind`/`mediaType`/`maxDhashDistance`（0–20 默认 8）/`maxPhashDistance`（0–20 默认 10）/`includeExact`（默认 `false` 排除同 SHA-256 精确组）。返回 `totalGroups`/`truncated`（50,000 候选上限）/`scannedAssets`/`progress` 与 `groups`（含 `recommendedKeepAssetId` 只读建议、相对锚点 dHash/pHash 距离、`v5` 签名 `thumbUrl` 与 D-19 字幕摘要）。仅人工审阅参考，绝不自动删原件、不放宽合并的同 SHA-256 与管理员鉴权红线。
- **`GET /api/v1/system/phash-backfill`**（只读，AI `read` scope 可读）：返回 `PerceptualHashProgress`（`totalAssets`/`hashedAssets`/`pendingAssets`/`missingThumbAssets`/`progressPercent`/`running`/`algoVersion`），并作为可选 `phashBackfill` 透出至 `GET /api/v1/system/status`。

## 重复/相似成对允许与忽略（BL-DUP-3，Migration `0030`）

- **落库与自动失效**：`duplicate_ignores` 按规范有序资产对 `(min(a,b), max(a,b))` 与作用域（`exact`/`similar`）持久化，并记录忽略时双方 `content_version`。仅影响重复体检展示，绝不修改或删除任何真实资产；任一资产被无损替换递增 `content_version` 或被删除后，该条忽略自动失效并重新参与体检。
- **过滤语义**：同指纹组内全部两两对均被忽略时隐藏该组；组内新增第 3 份未忽略重复时仅保留参与至少一条未忽略边的资产并重算 `reclaimableBytes`/`totalGroups`；相似图聚类过滤有效忽略对，新增第 3 份相似图仍可与未忽略项成组。
- **端点与权限**：
  - `GET /api/v1/duplicates/ignores`（可选 `scope`/`limit` 1–200 默认 50/`offset`，管理员会话与 AI `read` scope 可读）：仅返回当前仍有效的成对忽略记录（含双方 `thumbUrl`）。
  - `POST /api/v1/duplicates/ignores`（仅管理员会话，AI 写 403）：提交 `scope` 及 `pairs`（≤100 对）或 `assetIds`（2..50 项展开为全部两两有序对），返回 `{scope, createdOrUpdated}`。
  - `DELETE /api/v1/duplicates/ignores`（仅管理员会话，AI 写 403，必填 query `scope`/`assetIdA`/`assetIdB`）：幂等撤销单条成对忽略（`204`）。
