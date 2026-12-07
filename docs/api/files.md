# API：上传、整理与回收站

> [API 目录与全局约定](../GUIDE_API.md)。本页解释用法，字段/路径/schema 以 [OpenAPI](../../api/openapi.yaml) 为准；正文日期只标记机制来源。

## 入库通道选型与本机直接入库（2026-11-28）

**选型（用户拍板）**：媒体库与源文件同机/同分区（含局域网挂载）→ 用本机直接入库
`POST /api/v1/libraries/{libraryId}/ingest-local`（移动/复制文件 + 建索引，毫秒~秒级）；
外网、手机 App、跨设备 → 继续用 `POST /assets/upload`（/uploads 分片，流式）。两者
索引结果一致（同一 `mediawrite` 入库管线：DB 行、视频探测、富化、`library.changed`、
文件数指标），区别只在文件如何进入库根——本机通道不经 HTTP 收流与边算摘要，
因此 3GB 级文件从「约 2 分钟」降到同盘 rename 的毫秒级。

请求 `{sourcePath, fileName, directory?, move?}`：
- `sourcePath` 必须是服务端配置的读根 `ingest_local.read_roots`（环境变量
  `QIMENG_INGEST_LOCAL_ROOTS`，逗号/分号分隔；空 = 端点一律拒绝）内的绝对路径；
  目标目录必须在库根内；文件名走既有清洗/扩展名白名单 + 内容魔数嗅探（与上传同源）。
- `move` 缺省 true：同分区直接 rename（原子零拷贝）；跨分区复制 → 长度+SHA256 复核
  → 建索引成功后才删源。`move=false` 只复制、源保留。任何失败都不丢源。
- **幂等**：目标已存在且 size+SHA256 一致 → `200 {status:"already_present"}`、源不动、
  返回既有资产 ID 与摘要；内容不同 → `409`（绝不覆盖）。本通道不删除库内资产，
  删除仍只走回收站端点。

响应 `IngestLocalResult {status, assetId, libraryId, relPath, fileName, mediaType,
sizeBytes, sha256?, sourceKept}`；`status=ingested` 为 201。MCP 侧对应工具
`asset.ingest.local.prepare`（只读计划，源须在 AI 侧 `QIMENG_AI_STORAGES` 根内、
不在库根内，单次 ≤50 文件/64GiB）与 `asset.ingest.local`（确认后逐文件调用本端点，
再用返回 assetId `GET /assets/{id}` 回读库/relPath/sizeBytes；`already_present`
视为幂等成功，回读不一致报 `READBACK_MISMATCH`），见
[工具 README](../../tools/ai_maintenance/README.md#本机直接入库assetingestlocal2026-11-28)。
服务端读根 `QIMENG_INGEST_LOCAL_ROOTS` 与 AI 侧存储根是两套配置，不能互相替代。

## 上传整理

当前实现：`mediawrite` 负责直传/会话创建/完成的文件、事务、富化和通知，httpapi 负责请求/响应/错误映射；会话注册表仍为 uploadsess，协议与重启失效边界不变。此处不将结构调整描述为新增 API 能力。

Web工作台将位置/可选关联、添加文件及任务结果分区，目录选择按需展开，折叠设置不清除批次值，上传区常显本批摘要。作者关联仍只接受已有作者ID：未匹配的回车文本不会静默按无作者上传，须先联想选定或清空。任务列表显示入队目标/作者/来源快照，换当前设置不改旧任务；清理已结束记录不删除服务端媒体。直传/分片、类型/空间拦截、选入即上传、刷新重选和失败保留语义不变。

按用户明确要求取消单文件业务大小上限，旧upload.max_bytes及ClientConfig.maxBytesMb不再收紧上传；API保留后者的正数不限哨兵以兼容旧SDK。直传声明长度与可用空间、类型/MIME、路径检查继续；未知长度收流每8MiB复核空间余量，失败清理临时件。分片活动会话数、暂存总预算（默认32会话/8GiB，可配置）与恢复/完成保护保持，它们是全局存储资源预算，未被此次取消单文件上限一并移除。

端点：POST /assets/upload、**POST /uploads、GET/PATCH/DELETE /uploads/{id}、POST /uploads/{id}/complete**、POST /assets/{id}/move、GET/POST /dirs

直传 NAS（流式；
四道校验；
libraryId 必填查询参数，同名自动重命名 "名 (2).ext"，上限 upload.max_bytes 默认 2GB）；
**2026-10-01 断点续传批（ADR-0028，弱网大文件续传地基）**：新增 POST /uploads（创建会话：body {libraryId, fileName, size 必填, contentType/dir 可选——dir 与直传 dir 参数逐字同语义：库内相对路径、空/缺省=库根，create 校验规范化〔直传同一入口，非法路径 400〕后存入会话、complete 按其落位子目录}，创建即做文件名清洗/dir 目标目录/扩展名白名单/size 上限/库存在且启用/autoAccept 同闸六道前置校验，201 回 UploadSession{id,offset,size}）；
GET /uploads/{id}（断点探测权威 offset；已完成七天内返回 offset=size，再 complete 取原资产；未知/已过期 404）；
PATCH /uploads/{id}?offset=（追加分片 octet-stream：offset 不等权威值 **409 响应体即权威 UploadSession**〔重同步后重发〕、累计超声明 size 400、单片超 32MB 413、磁盘 IO 错误 500 且会话保留）；
POST /uploads/{id}/complete（对拼装完成的整文件复跑直传四道终检〔魔数嗅探/扩展名/最终大小/路径穿越〕与同一入库管线——library.changed 照发、修订号照 bump、富化照跑，201 回与直传同构 AssetDetail；
**同名自动重命名 "名 (2).ext" 与直传逐字一致、同名不报 409（任务 ID 参数冲突另报 409）**；
未传完 400、终检失败会话保留可重试）；
DELETE /uploads/{id}（放弃 204）。会话服务端持有（内存注册表 + DataDir/uploads-tmp 分片文件，未完成会话随服务端重启失效、客户端重建；完成凭据跨重启保存七天），无活动 24h 过期清扫连临时文件回收（清扫不 bump 修订号）；
全部操作 Bearer 鉴权；
**直传业务语义保持，双端按 size 阈值分流——Android/Web 双端已接入（create 透传 dir，≥16MB 分片）**；
**2026-09-25 资产编辑批（ADR-0024）：原上传挂靠批（ADR-0023）增的可选 query `authorId`/`authorName`/`source` 三参数退役删除——上传回归纯上传（参数面仅 libraryId/dir/filename），挂靠入口迁资产编辑页（PUT /assets/{id}/authors，见「资产浏览」行与「关键机制」作者挂靠编辑）**；
移动/重命名保关联（目标冲突 409）；
业务编排在 mediawrite，HTTP 保留既有校验/错误映射。库行更新失败返回通用 500 并尝试无覆盖回滚；回滚受阻保留原件供恢复核对，不据失败响应自动判断文件一定仍在旧位置，底层路径/SQL 诊断只进日志；
目录树与新建（幂等）；
**2026-09-25 上传暂存批 / 2026-10-09 智能推荐增强：GET /assets/name-suggestions（作品名序号联想——三级匹配前缀>分词全包含>子串包含、支持中段角色命中；
序号解析扩充全半角圆括号/方括号/前缀标如No.等并保留原始位宽与前导零；
**2026-11-07 组图页语义补充（响应 schema 不变）**：命中 `{基名} {作品编号} ({页码})`（组图页）时，同一作品编号的组内页归入同一作品族、只占一个作品编号，建议**下一作品编号**而不是下一页码（如已有 `守望先锋 朱诺 11 (1)`～`(4)`，建议 `守望先锋 朱诺 12`）；仅括号序号 `{基名} (2)` 保持旧序号语义。命名执行与回读规则见[文件规则「作品编号与组图页码」](../domain/files.md#作品编号与组图页码2026-11-07-用户补充)；上传同名自动改名只是落盘冲突兜底，不得作为命名成功依据；
主体聚类轮转平权曝光不同角色彻底防单角色垄断；
无序号独立角色推基名+2；
cap 扩容至 8；
Android 端已在上传页与资产编辑页全面接线防抖调用；
**2026-10-09 第五百零九笔别名/出处反查**：输入角色别名（`女武神`/`Malenia`）或出处昵称（`老头环`）时先按模糊键（去标点/分隔符/空白后小写）反查内置词表，得角色别名与出处变体后以 cleanFuzzy 形态参与匹配（关联词命中不受无序号词边界过滤限制）；
`GET /search/suggestions` 同源反查只补**规范名**（角色/出处 canonical）且逐条校验库内存在；
libraryId 空 400/库不存在 404）**

## 上传任务重放、源时间与容量（ADR-0049）

AI 工具可用 `asset.upload.prepare` → 核对计划 → `asset.upload`：流式调用现有直传端点，绑定授权源摘要/大小/时间、实例/库/目录和最终名；持久化 operationId（UUID）作为稳定 uploadId，同一操作重试不换 ID，新操作用新 ID。回读资产路径/大小/modifiedAt，自动改名不能静默算命名成功。直接上传已完成入库，不自动重复扫描；只有文件已投放在库内的流程才用 `library.scan`，202/accepted 仅受理，须查询扫描状态并按预期清单核验。工具源 SHA-256 不能冒充服务端内容哈希校验。入口及权限见 [工具 README](../../tools/ai_maintenance/README.md)。

显式 `POST /assets/{id}/move` 的 newName 含 U+FFFD 或无效 UTF-8 时，写入前返回 400 `INVALID_FILENAME`，文件、路径/TXT 与富化均不改变。上传现有清洗规则不因此改为全面拒绝控制字符。

直传 query 与分片创建 body 可选 uploadId（UUID）和 sourceMtime（Unix 毫秒）。双端新任务持久保留 uploadId，重试不得换 ID；参数变更须新建任务。调用方未提供时间时使用接收时间；Android首次上传固定本次入队时间，归档副本写入同刻，归档再传PC/NAS沿用该时间，未知归档时间省略。addedAt 仍为当前接收实例的入库时间，日期展示/分组使用modifiedAt；详细语义见[文件规则](../domain/files.md#上传目标时间与重试边界adr-00420049)。完成凭据与资产行同事务提交，七天内重复请求返回原资产，不重复计数、富化或发通知；任务参数冲突 409 UPLOAD_ID_CONFLICT，原资产已删除 410 UPLOAD_ASSET_GONE。旧无 ID 直传仍兼容但不保证去重；未提交资产的文件发布中断不属于完成凭据保障。

Web 队列存储故障可见并能重试本地 IO，不因此重发上传或改 uploadId。终态删除失败尽力写本地 terminal 标记，恢复跳过它；删除和标记都失败时旧条目仍可能出现，应核对已入库事实。该标记只属客户端 IndexedDB 元数据，不改变服务端协议或七天凭据保障；本地存储提交以事务 complete 确认为准，不能据 request 成功承诺可恢复。

会话数/声明总字节预算包含孤儿分片实际占用，超额 429 UPLOAD_CAPACITY；目录或余量不可用 507 STORAGE_UNAVAILABLE。配置项和默认值见 [服务端入口](../../server/README.md#上传与存储预算)。预检不预留操作系统磁盘，也不证明目录可写；外部占盘与跨卷预置的 IO 失败仍按原失败重试路径处理。完成凭据不因 DELETE 放弃会话被清除，放弃不能撤销已经提交的媒体。

## 上传整理（本机同步，Phase 1 已退役）

> **退役说明（2026-11-30，Phase 1 `P1-2`）**：`GET /local-sync/status`、`POST /local-sync/trigger`、`localsync`/`syncchannel` 包及 `QIMENG_LOCAL_SYNC_*` 配置已于 Phase 1 整体移除，不再提供 30s 目录轮询同步通道与 Web「服务器目录自动导入」入口。当前同机/局域网大文件批量入库统一走上文 **`POST /api/v1/libraries/{libraryId}/ingest-local`**（见 ADR-0030 退役注记与 [SECURITY](../SECURITY.md#本机同步通道adr-0030phase-1-已退役)）。下方保留历史接口说明供排查旧文档对照。

原端点（已移除）：`GET /local-sync/status`、`POST /local-sync/trigger`（原 ADR-0030 本机文件夹自动同步通道）。

## 回收站

当前文件/meta/恢复事务、缩略图联动、指标及到期清扫统一由 mediawrite 编排，HTTP 仅映射列表和业务失败；物理删除仍显式推进共享修订号，不另发库变更事件。结构调整不扩大删除权限或改变恢复关联数据的既有边界。

端点：GET /trash、POST /trash/{id}/restore、DELETE /trash/{id}、DELETE /trash

恢复（冲突自动重命名）/单个物理删除/清空（均二次确认场景）

## 本机自动同步通道（历史留档，已退役）

> 原 `syncchannel` 与 `localsync` 已于 Phase 1 `P1-2` 移除；`assets`/`authors` 既有历史行中的 `origin='local-sync'` 溯源标记原样保留只读展示。以下为退役前历史规格留档。

（2026-10-01，ADR-0030）：服务端轮询监测本地同步根目录（`QIMENG_LOCAL_SYNC_ROOT`，空=关），结构 = `<同步根>/<库名>/媒体…`（直接子文件夹名=库名，媒体**递归**入库、子目录相对路径映射库内子目录，成功后源文件 move 入库根=从同步源消失）+ `<同步根>/*.txt`（根级 TXT 走 importTxt 统一重建，成功后移 `<同步根>/.synced/` 内部归档目录——点前缀，扫描与同步均不处理，同名只留最新，按 ADR-0030 的 2026-10-11 用户修订）。**语义要点**：库名匹配 = sanitize（trim + `\/:*?"<>|` 九字符→`_`，锚点 App 归档 `InboxFileStore.sanitizeLibraryDirName`）后与库 name 精确比对（大小写敏感），0 命中/多命中/库停用/COS 库=失败原地保留绝不猜；
稳定门槛 = 文件 mtime 年龄≥stable_age 且跨轮 size/mtime 不变才处理（防半截拷贝）；
媒体走直传同款四道校验 + autoAccept 闸（false 时媒体暂停、TXT 不受影响）+ maxBytes，同名自动改名 "名 (2).ext" 同名不报 409（任务 ID 参数冲突另报 409）（DOMAIN_RULES §9 同款复用），成功调用 mediawrite.IngestPlacedUpload（sysmon/upload.done/library.changed/修订号/富化全同款）；
失败 = 文件原地保留每轮重试、status items 可见；
TXT 恒 keep（无人值守绝不 remove）、仅 UTF-8（剥 BOM）、10MB 护栏（实际读取也有界，防扫描后增长）；
安全 = 同步根与库根/DataDir 双向重叠禁令、隐藏条目与符号链接不处理、根不存在不建目录（详见 SECURITY.md「本机同步通道」）。**配置三键**：`QIMENG_LOCAL_SYNC_ROOT`（空=关）/ `QIMENG_LOCAL_SYNC_INTERVAL`（默认 30s）/ `QIMENG_LOCAL_SYNC_STABLE_AGE`（默认 60s），yaml `local_sync.root/interval/stable_age` 同名。**错误码**：`LOCAL_SYNC_DISABLED`（trigger 在未启用时 409）。**Web入口**：上传页高级「服务器目录自动导入」（状态/失败/忽略/最近成功/立即同步），折叠停止前端定时轮询；维护首页不再常驻。它是无人值守目录投放通道，成功后移走源文件，能提取媒体信息/处理作者TXT，但不提供手动上传的逐批作者/来源选择。后端配置、轮询与安全语义未退役。

## 文件操作失败重试

恢复返回500时保留回收站meta及已确定落点，可用同一trashId重试，原ID提交后才移除条目。续传complete入库失败时会话保留已发布路径及分片源，重试同一会话不会再生成改名副本；封存后PATCH返回既有400，客户端应继续重试complete或明确放弃。未完成会话仍在服务端重启后失效；已提交凭据按上节七天重放。路径包含静态符号链接/junction时拒绝写入；根目录及其祖先是链接时需注册真实路径。部署与外部换链边界见SECURITY。

## 结构化防重与原件无损替换（Phase 4 P4-3）

### 三通道结构化防重（`duplicatePolicy`）

直传（`POST /api/v1/assets/upload` query）、分片创建与完成（`POST /api/v1/uploads` body / `POST /api/v1/uploads/{id}/complete` query，complete 可覆盖创建时策略）与本机直接入库（`POST /api/v1/libraries/{libraryId}/ingest-local` body）均支持可选参数 `duplicatePolicy`（枚举 `allow` / `skip` / `reject`，**缺省 `allow`**，保持对旧客户端 100% 向后兼容）：

- **`allow`（默认）**：照常落盘入库返回 `201`；若命中启用库内同内容指纹（`size_bytes + content_sha256`）资产，响应通过 `duplicateMatches: DuplicateAssetSummary[]`（`assetId`/`libraryId`/`libraryKind`/`path`/`sizeBytes`/`contentSha256`）提示已有资产摘要。
- **`skip`**：命中同指纹时不落盘、不新建资产、清理上传暂存/会话（`ingest-local` 无论 `move` 为 `true`/`false` 均不删源且 `sourceKept=true`），返回 `200` 及 `duplicateSkipped=true`、`duplicateMatches`（`ingest-local` 同时返回 `status=duplicate_skipped`）。
- **`reject`**：命中同指纹时不落盘、不入库（`ingest-local` 不删源），返回 `409 Conflict`、`code=DUPLICATE_ASSET` 及 `details.duplicates`。
- `ingest-local` 严格遵守 D-09 快路径：未撞 `size_bytes` 直接毫秒级 `rename` 不读全文件，仅撞 `size_bytes` 时计算源 SHA-256 并按 `duplicatePolicy` 执行精确防重。

## 库级媒体类型白名单、编号序列、批量整理与批量入库（Phase 5 D-18 / D-19）

- **库级允许媒体类型白名单（`PUT /api/v1/libraries/{libraryId}/allowed-media-types`）**：支持在 `POST /api/v1/libraries` 创建时或通过专用 `PUT` 配置 `allowedMediaTypes`（`image` / `animated_image` / `video`，空数组=不限制；`GET /api/v1/libraries` 回显）。直传、分片上传（创建前置扩展名拦截 + 完成终检魔数拦截）、本机入库及批量跨库整理在写入前均按文件头魔数强制校验（GIF 与带 `VP8X` ANIM 标志位的动态 WebP 归 `animated_image`），拦截时返回 `400 LIBRARY_MEDIA_TYPE_DISALLOWED` 并在 `details` 附 `detectedMediaType`、`allowedMediaTypes` 与按同类型优先排序的 `suggestedLibraries`。
- **同作品/角色/目录编号序列与缺号分析（`GET /api/v1/assets/sequence-gaps`）**：按 `libraryId`（必填）与可选 `source`/`character`/`directory`/`mediaType`/`limit`（默认 100，最大 200）复用 `internal/filing` 既有作品编号与组图页码解析器返回 `existing`、`gaps`（上限 200 截断保护）、`next` 与各资产外挂字幕数量及规范 BCP 47 语言码（严格遵循 `<库根父目录>/5  字幕/<库文件夹名>/...` 拓扑，D-19）。
- **批量移动/重命名/跨库整理（`POST /api/v1/assets/batch-organize`）**：单次 1..100 项，支持 `dryRun=true` 纯预演、跨库双 `os.Root` 校验移动、按库 ID 升序加锁防死锁、`namingPrefix` + `fillGaps` 顺序补号、目标库白名单校验、视频外挂字幕随迁（D-19，失败回滚）与单事务路径/作者 TXT 更新。
- **本机入库初始元数据与批量本机入库（`POST /api/v1/libraries/{libraryId}/ingest-local/batch`）**：单条与批量（1..100 项，支持 `defaults` 共享默认值）均允许附带可选 `source`、`characters`/`characterEntries`（落库为 `source_origin='explicit'`）、`tags`、`authorIds`/`newAuthorNames`（仅常规库支持，COS 库传入拒绝）。批量接口逐项报告 `ingested`/`already_present`/`duplicate_skipped`/`failed`（单项命中 `LIBRARY_MEDIA_TYPE_DISALLOWED` 或目标冲突不中断整批，仍保留 D-09 未撞大小零读盘 `rename` 快路径）。

### 原件无损替换（`POST /api/v1/assets/{assetId}/replace`）

- `AssetDetail` 新增可选字段 `contentSha256`（64 位小写 hex 或 `null`）与 `contentVersion`（正整数乐观锁版本号，初始 1，每次替换成功单调递增）。
- 请求体为 `multipart/form-data`：必填 `file`（流式接收，沿用扩展名白名单 + 魔数嗅探 + 磁盘余量检查，不设单文件大小业务上限）与 `expectedContentVersion`，可选 `filename`（缺省沿用原文件名，仅允许换名/换扩展名，禁止路径分隔符）。
- 鉴权：管理员会话，或持有既有 `asset.upload` scope 的 AI 客户端。
- 执行语义：强校验 `assets.content_version == expectedContentVersion`（不符返回 `409 CONTENT_VERSION_CONFLICT`）；经 `file_intents`（`kind=replace`）与双 `os.Root` 先将旧原件移入回收站（绝不静默销毁），再原子转正新原件并同事务更新资产元数据、递增 `content_version`、清理 `file_intents`；提交后失效旧缩略图缓存并发布 `library.changed`。
- 路径/扩展名变化联动：文件名变化时同事务同步作者 TXT 作品行，提交后安全迁移同茎不冲突的外挂字幕；冲突或异常字幕在响应 `warnings` 中明确提示，绝不覆盖或静默丢失。
- 响应 `200 ReplaceAssetResult` 返回 `assetId`、`path`、`fileName`、`mediaType`、`sizeBytes`、`contentSha256`、`contentVersion`、`previousTrashId`、`warnings`。
- 回收站恢复替换旧版本（`previousTrashId`）：因原 `assetId` 仍存活，恢复时自动为旧版本分配独立新 `assetId` 并按同名冲突改名规则落回库内，不触碰活资产的统计与作者 TXT。

## 同指纹重复体检与事务合并（Phase 4 D-11 / ADR-0059）

- **`GET /api/v1/duplicates`**（`listDuplicateGroups`，支持 `limit` 1–200、`offset`、`libraryId`、`kind`）：按启用库非空 `content_sha256`（组内 ≥ 2 条）返回重复分组及总组数/可释放字节数；每条成员附库名/库类型/路径/大小/版本/标签数/作者名/点赞收藏/浏览统计与外挂字幕数量及语言列表；跨 `normal`/`cos` 组标记 `crossKind=true`，仅组内存在 ≥ 2 条同 `library.kind` 资产时 `mergeable=true`。AI 客户端持 `read` scope 可只读核查。
- **`POST /api/v1/duplicates/merge`**（`mergeDuplicateAssets`，仅管理员会话）：请求体 `{keepAssetId, mergeAssetIds, idempotencyKey?}`（亦支持 `Idempotency-Key` 请求头兜底）。强制所有资产属启用库、哈希非空且一致、且同属相同 `library.kind`（跨 kind 返回 `409 CROSS_LIBRARY_KIND_MERGE_FORBIDDEN`，哈希缺失或不一致返回 `409 CONTENT_HASH_MISMATCH`，幂等键参数不一致返回 `409 IDEMPOTENCY_CONFLICT`）；同键重放返回 `200` 且 `replayed=true`。单写事务内并集全部关联、按 [ADR-0059](../adr/0059-同指纹重复合并与浏览事件归并例外.md) 归并 `view_events` 并重算 `asset_daily_stats`、同步作者 TXT、写不可篡改 `asset_merges` 审计；副本原件必经双 `os.Root` 移入回收站，同茎不冲突外挂字幕随动迁移（冲突写入 `warnings`）。

## 视觉相似候选体检与感知哈希补算进度（Phase 6 D-13 / P6-1）

- **`GET /api/v1/duplicates/similar`**（`listSimilarDuplicateGroups`，只读，AI `read` scope 可访问）：
  - 查询参数：`limit`（1–100，默认 30）、`offset`（≥0，默认 0）、`libraryId`、`kind`（`normal`/`cos`）、`mediaType`（`image`/`animated_image`/`video`）、`maxDhashDistance`（0–20，默认 8）、`maxPhashDistance`（0–20，默认 10）、`includeExact`（布尔，默认 `false` 跳过全组共享同一非空 `content_sha256` 的精确同指纹组）。
  - 响应 `SimilarDuplicateGroupList` 返回 `totalGroups`、`truncated`（超出 50,000 候选上限标记）、`scannedAssets`、`progress`（`PerceptualHashProgress`）与 `groups`（`SimilarDuplicateGroup[]`，含确定性 `groupId`、相对锚点的 `min/max` dHash/pHash 距离、`libraryKinds`、`crossKind`、`recommendedKeepAssetId` 只读启发式建议与 `items`；每条成员附 `width`/`height`、`contentSha256`、复用 Phase 2 `v5` 策略的签名 `thumbUrl`、相对推荐锚点的 `dhashDistance`/`phashDistance`、关联计数与遵循 D-19 `5  字幕` 拓扑的外挂字幕摘要）。
  - 严守红线：本端点仅提供人工审阅对比建议，绝不自动删除原件，也不放宽 `POST /api/v1/duplicates/merge` 的同 SHA-256（`CONTENT_HASH_MISMATCH`）与管理员会话限制。
- **`GET /api/v1/system/phash-backfill`**（`getApiV1SystemPhashBackfill`，只读，AI `read` scope 可访问）：返回 `PerceptualHashProgress`（`totalAssets`、`hashedAssets`、`pendingAssets`、`missingThumbAssets`、`progressPercent`、`running`、`algoVersion`）；同时以可选字段 `phashBackfill` 透出至 `GET /api/v1/system/status`。
