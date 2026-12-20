# API：作者编辑与词表

> [API 目录与全局约定](../GUIDE_API.md)。本页解释用法，字段/路径/schema 以 [OpenAPI](../../api/openapi.yaml) 为准；正文日期只标记机制来源。
> **代码落点**：`server/internal/httpapi/{authors,authors_manage,authors_query,authors_suggest,author_edit,creator_profile,source_groups}.go`、`server/internal/{authoring,authorattach,authoredit,authorimport,creatorprofile}/`。

## 作者

### 作者公开档案与维护

- **`GET/PUT /authors/{authorId}/profile`**：常规/COS 作者独立附属档案，不改作者 ID、显示名、TXT 来源或作品关联。未配置时 `revision=0`；删除同 ID 重建返回空字段与保留更高版本（不能以 `revision==0` 判有无资料）。`PUT` 显式提交当前 `revision`，过期返回 `409`；状态为 `empty`/`candidate`/`verified`（`verified` 需 HTTPS 主页与非空有效证据链接；研究结果以 `candidate` 写入供审阅，同名不等于同人）。
- **特殊备注 `remark`**：可选，上限 **500 字（按 rune）**，仅用于作者退圈/官方号删除/仅存 Wayback 等特殊情况，常规留空；省略或 `null` 保留原值，显式空串清空（随服务端 SQLite 热备持久化）。
- **`POST /authors/{authorId}/profile/refresh`**：读取已保存主页公开 HTML 元数据生成 `candidate`，绝不自动覆盖人工字段、不把 `og:image` 宣传图当头像；失败保留原资料/旧候选并记 `lastError`，刷新期间 `revision` 变化则拒绝迟到结果；需登录/跳转/无元数据时显式失败。
- **自动刷新与动态追踪**：`autoRefresh` 默认关（开启需 `verified` + 主页，每小时巡检、每作者 ≥24h 间隔、串行、全局 ≤2 次外链）；`trackUpdates` 默认关（开启需 `verified` + RSS/Atom `feedUrl`，≤30 条去重公开条目，关闭即清空，绝不自动下媒体）。出站边界见 [SECURITY](../SECURITY.md#作者公开资料出站访问)。
- **认证头像读取 `GET /authors/{authorId}/profile/avatar`**：优先读本地持久图，缺图才读保存来源（无任意 URL 参数）；响应 `Cache-Control: no-store`，仅接受 PNG/JPEG/GIF/WebP（失败 502 / 无头像 404）；客户端禁止直嵌源 `avatarUrl`。普通档案 JSON 不含图正文；`PUT /profile` 换源或清空 `avatarUrl` 自动清旧缓存（历史 v2 备份语义见 [migration](../domain/migration.md#作者公开档案)）。
- **受控离线头像缓存 `PUT /authors/{authorId}/profile/avatar`**：需管理员会话或 `author.write` scope（`GET` 走 `read`）。请求体 `CreatorProfileAvatarWrite` 传标准 RFC 4648 Base64（无 `data:` 前缀/空白，解码 ≤2 MiB，魔数仅 PNG/JPEG/GIF/WebP；JSON 总长 ≤3 MiB 否则 413 `TOO_LARGE`），可选 `expectedAvatarUrl`/`expectedRevision`（不符 409 `CONFLICT`；作者不存在 404；未存非空 `avatarUrl` 400）。变更写 `storedProfile.avatarData` 并递增 `revision`（`updated=true`），同字节幂等 200（`updated=false`）；响应不含图片正文；写入后即使在 TUN fake-IP 等禁直连环境 `GET` 仍直接 200 命中本地缓存。

### 作者核心与TXT

> TXT 导入/保护/移除/统一重建事务归 `authorimport`（Phase 1 起仅手动 HTTP 写 `store.OriginTXT`）；HTTP 仅校验与错误映射。

- **端点清单**：`GET/POST /authors`、`GET /authors/query`、`PUT/DELETE /authors/{id}`、`POST /authors/merge`、`GET /authors/suggest`、`GET/PUT /authors/source-vocabulary`、`GET/PUT /authors/{id}/sources`、`POST/GET/DELETE /authors/import-txt`、`GET /authors/import-txt/export`、`POST /authors/import-txt/rebuild`、`GET/PUT /authors/mirror`、`PUT /authors/{id}/follow`。
- **全量与有界查询**：
  - `GET /authors`（带 `viewCount`）：Phase 5 D-18 新增可选 `type`（`regular`/`cos`）与 `q`（≤200 字符，大小写不敏感子串匹配 `displayName`/`authorId` 及公开档案 `nickname`/`homepageUrl`/`xProfile`，兼容有无 `@`，单次前缀扫描 `kv_settings` 无 N+1；缺参逐字节兼容）。
  - `GET /authors/query`：轻量/AI 查重专用，`q`（≤200）对显示名/ID 做 literal 子串匹配（ASCII 忽略大小写），按 `displayName, id` BINARY 升序 keyset 分页（`limit` 默认 20，1..100；`cursor` 绑定 `q`，换 `q` 返回 400）；仅返回 `{id, displayName, type}`，不含计数/关注态。
  - `GET /authors/suggest`：仅常规作者（含零关联），`q` 空返空表，`limit` 默认 10（1..50 越界 400），别名片段可命中同一人。
- **作者 CRUD**：
  - `POST /authors`（`{displayName}` ≤200）：按两空格或 ` / ` 拆别名，首别名取 `GenerateAuthorID`；命中常规作者复用，未命中建 `origin=client`；非法名 400、撞 COS 409。
  - `PUT /authors/{id}`：重写全片段块编号行并迁移身份（`followed`/`created_at`/`origin`/资产关联/上传条目随迁）；同身份幂等 200，撞他人 409，COS 400。程序化写块由 `authoring.AliasesForAuthorID` 唯一重建防 ID 漂移。
  - `DELETE /authors/{id}`：清 TXT 块 + 关联 + 作者行，保留媒体文件；不存在 404，COS 400。
- **来源词表与来源区**（来源=「获取渠道/平台名」，**严禁与作品出处 `SourceMatcher` 混用**）：
  - `GET/PUT /authors/source-vocabulary`：唯一来源建议数据源（`kv_settings` `author_source_vocabulary`）；`PUT` 整体替换（单项无控制字符且 ≤500 rune、原始数组 ≤32 项，否则 400）。出厂键不存在时自动预填一次（片段来源 ≥2 位不同作者、排除链接形态、按作者数降序取 cap 20）；`PUT` 后恒写键，用户清空不复活。
  - `GET/PUT /authors/{id}/sources`：读写常规作者块来源区（不存在 404，COS 400）；`PUT` `mode=replace`（缺省，编辑页）或 `append`（并入去重，上传自动挂靠）；无块则入最近片段或自动建 `上传自动挂靠.txt`。
- **TXT 导入、导出、重建与重导入保护**：
  - `POST /authors/import-txt` 沿用普通 JSON **1 MiB** 上限（含转义开销，双端前置校验、服务端兜底）；支持三格式自动识别；`GET` 列表含 `importedAt`（旧数据零值=最旧），`DELETE` 删片段并从余片段重建（204/404）；`POST .../rebuild` 幂等重放重建关联；`GET .../export?filename=` 导出 `text/plain` 附件（空名取最近片段下载为 `作者清单.txt`，往返不触发 409）。
  - **重导入保护**：同文件名重导入缺少已登记条目（上传写入 + 编辑新增作品行；来源不登记；格式 C 不触发）时缺省返回 **`409 TxtImportConflict`**（仅列缺失项）；调用方显式传 `conflictResolution=keep`（自动并回，响应 `mergedUploadEntries`）或 `remove`（明示移除并清元数据）。

### 作者合并（2026-11-06）

- `POST /authors/merge`（`{sourceAuthorId, targetAuthorId}`）：**不可撤销**原子合并，两端必为不同常规作者（COS/同 ID/空 ID 返回 400，任一不存在 404，重复调用 404）。
- **单事务语义**：移除全部片段中的 source 块并把别名/作品行/来源词按「target 现序 + source 新增」保序去重并入 target 块（target 无块则在首个 source 块所在片段新建）；`asset_authors` 改挂 target（双端均有保留 target 原行，其余保留原 `origin`/`created_at`）；`followed` 取 OR；target 有非空档案时保留原档并置 `sourceProfileDiscarded=true`，仅 target 空而 source 非空时迁档递增 `revision` 置 `profileMoved=true`；迁移并去重 `imported_txt_upload_entries`；删除 source 行（媒体资产保留）；提交后刷新作者镜像。
- **与 `author.cleanup` 权限概念关系**：`author.cleanup` 是 `tools/ai_maintenance` 的权限/策略概念而非工具名（现行工具为 `author.upsert(action='rename'|'merge')`）；无 dry-run 端点参数，合并前需由只读查询预览并向用户明示不可撤销（MCP `merge` 强制 `confirm=true`）；严禁用「删除+改名+改挂」拼装模拟事务合并。

## 详情面关联溯源 `origin`/`createdAtMillis`

- `GET /assets/{id}`（及 `PUT /assets/{id}/authors`、上传 201）的 `tags`/`authors` 扩展为 `AssetDetailTag`/`AssetDetailAuthor`：附可空 `origin`（受控词表 `client`/`txt`/`import`/`local-sync`/`scanner`/`legacy`，单源 `server/internal/store/provenance.go`，`import`/`local-sync` 为 Phase 1 历史留存值）与 `createdAtMillis`（不可考时返回 `null`，绝不落 1970）。
- Phase 5 `D-12`（Migration `0028`）新增 `AssetSummary.sourceOrigin`（`inferred`/`explicit`）与 `AssetDetail.characterEntries`（携带 `sourceName`；显式标注 `origin=client`，扫描推断 `origin=scanner`）；`characters: string[]` 保持兼容。标签池 `GET /tags` 与作者列表 `GET /authors` 不带溯源字段。

## 作者挂靠编辑（ADR-0024）

- 上传协议保持纯上传（原 ADR-0023 上传挂靠参数已退役）；资产编辑入口为 `PUT /assets/{id}/authors`（`{authorIds, newAuthorNames?}`，仅 `capabilities.authorAttach=true` 的库接受，否则 400）：
  - 整体替换资产常规作者关联（全空即解除）；`newAuthorNames`（≤20 项）按规范身份命中复用、未命中新建 `origin=client` + 作者块 + 作品行。
  - **新增与自愈**：把资产当前文件名幂等追加至作者块（落块所在首片段，无块入最近片段或建 `上传自动挂靠.txt`，新块与上块空三行）；保存时对全集逐位自愈缺行。
  - **移除**：遍历全片段删该资产作品行（精确优先、去空格小写回退且**保留扩展名**，png/mp4 互不误伤；同片段跨块同名只清首遇块）。
  - **登记、修剪与改名回写**：新增作品行登记入重导入保护，编辑移除则修剪 `imported_txt_upload_entries` 防 409 误报；资产改名/移动/物理删除在同事务内同步替换/移除 TXT 作品行。
- **客户端上传后自动挂靠**：上传 201 后依次调 `PUT /assets/{id}/authors` 与 `PUT /authors/{id}/sources?mode=append`；挂靠失败不重传文件，条目落「已入库待挂靠」态补挂。

## 作者加入顺序与记录时间

- `txtOrder` 按已存片段数组及块首次出现顺序生成（忽略排版编号与重复；COS 与未入片段作者为空）；客户端排序在 `txtOrder` 之后按 `addedAtMillis`、ID 稳定排序（未入清单与未知时间置后）。
- `addedAtMillis` 记录首次入库时刻，重导入与改名不重置；历史批量导入时间不得当作原始加入日期，资料页分别展示清单顺序与入库时间。

### 合成作者总表镜像

- `GET/PUT /authors/mirror`（`{path, fragmentFilename, mode}`）：`path` 空=关闭，非空必为绝对路径（否则 400）；`PUT` 成功即触发一次尽力刷新。`mode=master` 按现存常规作者、全部 TXT 片段与资产关联合成单一总表（统一维护目录推荐）；`fragment` 导出指定片段原文（不轮换）。灾备与跨机迁移统一走 SQLite 热备快照与 `qimeng-server restore-snapshot`（见 [RESTORE](../RESTORE.md)）。
- 刷新挂点：资产作者/来源编辑保存、TXT 导入落库、作者改名/合并/删除、片段删除与镜像配置保存后单向投影。

### 作者总表镜像的两代分代目录（2026-11-07）

维护目录两代布局：`资料维护/当前/{作者资料,备份}` 与 `资料维护/上次/{作者资料,备份}`，每代独立正文与同目录 `.sha256`（不新增协议字段，由 `path` 目录约定推导）：

- **适用与推导**：仅作用于 `master` 模式。`path` 为绝对路径且祖先目录**恰好有一段**名为 `当前` 或 `current` 时，将该段替换为同文种兄弟段 `上次` / `previous`（`filepath.Clean` 校仍在同一维护根内）；无代段、多代段歧义或直接位于盘符/共享根时不推导并回退旧行为。
- **旧 flat3 兼容**：不遵循新目录约定者保持同目录三代轮换（`作者总表.txt` / `（上次）` / `（上上次）`），回退仅需把 `path` 改回旧位置。
- **两代轮换与保护**：内容变化时先将当前代正文（独立复算摘要）提交为上次代，再写新当前代（均用临时文件+rename 原子写，首次自动建 `上次/`）；相同数据仅刷新当前代不挤掉上次代。上次目标存在异内容时仅当自带匹配 `.sha256` 才覆盖，否则拒绝并 `slog.Warn`；当前代遭外部编辑且摘要不符时拒绝写回，须先导入主表。全部写入失败仅 `slog.Warn`，绝不阻塞核心事务。
- **迁移工具**：`python -X utf8 tools/migrate_backup_layout.py --root <维护根>` 默认只读核对并输出 JSON，确认后加 `--apply` 复制生成 `当前/` 与 `上次/`（**绝不删除旧文件**；切新 `path` 观察一周期后再由用户决定是否清理）。

## 面向AI的规则发现与离线头像写入

AI 工具平台主动提供作者身份、完整 `PUT /profile`、`revision`、受控离线头像缓存（`PUT /authors/{authorId}/profile/avatar`）及来源/译文写法指引；现行契约以 [OpenAPI](../../api/openapi.yaml) 与 [AI_PLATFORM_TASKBOOK](../AI_PLATFORM_TASKBOOK.md) 为准。
