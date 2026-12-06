# API：作者编辑与词表

> [API 目录与全局约定](../GUIDE_API.md)。本页解释用法，字段/路径/schema 以 [OpenAPI](../../api/openapi.yaml) 为准；正文日期只标记机制来源。

## 作者

### 作者公开档案与维护

`GET/PUT /authors/{authorId}/profile` 为普通/COS作者提供独立附属档案，不改变作者ID、显示名、TXT来源或作品关联。首次未配置档案返回revision=0；删除后同ID重建返回空字段及保留的更高版本，不能以revision是否0判断有无资料。PUT显式提交当前revision，过期版本409且不覆盖新资料；状态区分empty/candidate/verified，verified需HTTPS主页与非空有效证据链接。研究结果须以candidate写入供审阅，同名不等于同人。

档案新增可选 `remark`（特殊情况备注，≤500 字，缺省为空）：**仅用于特殊情况**——作者已退圈、X/Patreon 等官方账号全部删除、身份证据只能来自 Wayback 等存档；常规作者留空。写入省略或 null 时保留已有值（兼容未升级客户端），显式空字符串清空（随服务端 SQLite 热备完整持久化；原跨端 v2 JSON 备份通道已于 Phase 1 退役）。

| 字段 | 上限 | 使用规则 |
|---|---|---|
| `remark`（特殊情况备注） | 500 字（按 rune） | 仅用于上述特殊情况，常规作者留空；省略/null 保留原值，空字符串清空。 |

`POST /authors/{authorId}/profile/refresh` 从保存主页读取公开HTML元数据生成candidate，绝不自动覆盖人工昵称/简介/头像；不把og:image宣传图当作者头像。失败保留原资料、旧候选和最近成功时间，在lastError明示；刷新期间编辑导致revision变化时拒绝迟到结果。用户审阅候选并显式PUT才应用。需要登录/API凭据、跳转或无可用元数据时明确失败，不声称取得X/Pixiv完整资料。

autoRefresh默认关闭，开启需verified与明确主页；main每小时检查一次，每作者至少24小时检查间隔，串行遍历、全局最多2次外部读取。trackUpdates默认关闭，开启需verified及明确RSS/Atom feedUrl，返回最多30个去重公开条目；无订阅源的平台不能仅凭开关产生动态，不自动下载媒体。关闭追踪时清空已显示条目。手动刷新只访问已保存地址。外部请求边界见[安全专题](../SECURITY.md#作者公开资料出站访问)。

头像通过认证`GET /authors/{authorId}/profile/avatar`读取保存图片或来源地址，无任意URL参数；响应`Cache-Control: no-store`，避免修改头像后复用旧HTTP缓存，类型只接受PNG/JPEG/GIF/WebP，失败502或无头像404。客户端不得把源avatarUrl直接嵌入页面产生跨站请求。认证头像接口优先读服务端本地持久图片，缺图时才读取保存来源；普通档案JSON不含图片正文，改换或清空头像来源会清除旧图。原跨端 v2 备份（`profileJson`/离线头像传输）已于 Phase 1 退役，历史字段语义见[备份专题](../domain/migration.md#作者公开档案)。

离线头像缓存通过受控端点 `PUT /authors/{authorId}/profile/avatar` 写入（管理员会话或持有 `author.write` scope 的 AI 凭据；`GET` 走 `read`）：请求体 `CreatorProfileAvatarWrite` 须提供标准 Base64（RFC 4648，不含 `data:` URI 前缀与空白）的 `avatarDataBase64`（解码后 ≤2 MiB，魔数头仅允许 PNG/JPEG/GIF/WebP；JSON 请求体上限 3 MiB，超限 413 `TOO_LARGE`），可选提供 `expectedAvatarUrl` 与 `expectedRevision`。目标作者须存在（404）且档案已保存非空 `avatarUrl`（400），`expectedAvatarUrl` 或 `expectedRevision` 不一致返回 409 `CONFLICT`；内容变更时写入 `storedProfile.avatarData` 并递增 `revision`（`updated=true`），重复写入完全相同字节时幂等返回 200（`updated=false`、`revision` 不递增），响应 `CreatorProfileAvatarResult`（`authorId`/`revision`/`avatarUrl`/`contentType`/`sizeBytes`/`updated`）绝不含图片正文。写入后即使处于本机 TUN fake-IP 等禁止直连公网环境，`GET /authors/{authorId}/profile/avatar` 仍直接命中本地缓存返回 200 及正确 `Content-Type`，后续 `PUT /profile` 换源或清空 `avatarUrl` 会自动清除旧缓存。

### 作者核心与TXT

TXT 导入/保护/移除/统一重建事务在 authorimport（原便携备份与本机同步入口已于 Phase 1 退役，现仅由手动 HTTP 通道调用并写 `store.OriginTXT`）；HTTP 只校验参数、映射领域结果和冲突载荷，协议字段不变。

端点：GET /authors、**GET /authors/query、POST /authors、PUT/DELETE /authors/{id}、POST /authors/merge**、**GET /authors/suggest、GET/PUT /authors/source-vocabulary、GET/PUT /authors/{id}/sources**、POST/GET/DELETE /authors/import-txt、**GET /authors/import-txt/export**、POST /authors/import-txt/rebuild、**GET/PUT /authors/mirror**、PUT /authors/{id}/follow

`GET /authors/query` 是 AI/轻量查重使用的有界查询，保持既有 `GET /authors` 全量响应不变。Phase 5 D-18 起 `GET /authors` 新增可选查询参数 `type`（`regular`/`cos`）与 `q`（≤200 字符，大小写不敏感子串匹配 `displayName`、`authorId` 及公开档案 `nickname`/`homepageUrl`/`xProfile` handle，支持带或不带 `@` 前缀，单次前缀范围扫描 `kv_settings` 无 N+1；缺省参数时行为逐字节不变）。`GET /authors/query` 的 `q`（最多200字符）trim 后对显示名或 ID 做 literal 子串匹配；ASCII 字母大小写不敏感，非 ASCII 大小写敏感。结果按显示名、ID 的 SQLite BINARY 升序，ID 作为同名稳定次序；`limit` 缺省 20、范围 1..100。`cursor` 传上页 `nextCursor` 继续 keyset 分页，且绑定上次查询的 q，换 q 返回 400；响应为 `{items:[{id,displayName,type}],nextCursor}`，游标为空值表示到底。响应不包含计数、关注态、记录时间等列表附加字段。

作者 TXT 手动导入沿用普通 JSON 请求 **1 MiB** 上限（`httpapi.maxJSONBody`；原同步通道与跨端便携备份已于 Phase 1 退役）；限制包含 filename/content/conflictResolution 的整个 UTF-8 JSON 及转义开销。Android 在数据层先校验文件名/声明大小，再按原始字节上限+1 截止并核对实际 SDK 序列化大小；Web 读前检查 File 大小、出网前核对 JSON 字节。超限不提交片段，失败可重选。保留各端既有 UTF-8 解码策略，不增加编码支持；服务端拒绝仍为最后防线。本项澄清已有上限，不新增协议字段/schema 或限制。

常规/COS 双体系（type 区分）；
TXT 三格式自动识别统一重建（GET=已导入片段列表〔**2026-09-25 起条目带 `importedAt`**（RFC3339，旧数据零值=最旧）〕、DELETE=移除片段并从剩余片段重建〔204/404〕，第五笔（历史档）新增——旧版数据管理「TXT导入作者」卡数据源；
POST …/rebuild=用已存片段幂等重放重建关联〔不增删片段，2026-09-04 新增——库重建后常规关联丢失的自救入口〕）；
**2026-09-25 上传挂靠批四新路径**：`GET /authors/suggest`（q 对 displayName 子串匹配 ASCII 大小写不敏感——displayName 含 " / " 连接别名、别名片段命中同一人；
只返回常规作者（type=regular，含零关联）；
q trim 空→空列表；
limit 缺省 10、1..50 越界 400；
displayName 升序）；
`GET /authors/sources`（全部片段来源区去重词表 {name,authorCount}，authorCount 降序、name 升序=常用优先；
**与资产出处分区（SourceMatcher/custom_sources）互不相干禁止混用**，DOMAIN_RULES §6）→ **2026-09-25 资产编辑批（ADR-0024）退役删除**（个人片段词表，随上传挂靠参数批），改由以下两组承载——`GET/PUT /authors/source-vocabulary`（通用来源词表=**来源建议唯一数据源**：kv_settings `author_source_vocabulary`；
GET 无记录=空数组；
PUT 整体替换——trim+去重后即生效词表、空数组=清空，单项含控制字符/超 500 rune 400 INVALID_PARAM、**原始数组超 32 项 400**；
服务端手动维护小清单，Web 设置页维护卡；
来源=「获取渠道/平台名」非 §4 作品出处，**与资产出处分区（SourceMatcher/custom_sources）互不相干禁止混用**，DOMAIN_RULES §6；
**出厂自动预填一次**〔2026-09-25 上传暂存批：kv 键不存在时——片段来源区按不同作者数统计、≥2 保留〔单作者个人地址排除〕、排除链接形态〔http/www./含点号域名〕、authorCount 降序 name 升序 cap 20、有结果才写键；
PUT 恒写键故用户清空不复活〕）；
`GET/PUT /authors/{id}/sources`（常规作者片段来源区读写——GET=作者块所在片段来源区〔无块=空数组；
作者不存在 404；
COS 作者 400〕、PUT 带 `mode=replace\|append`〔缺省 replace=整体替换该作者块来源区；
append=并入去重永不覆盖〔上传流程自动挂靠语义〕〕〔无块=最近导入片段新建块，无片段自动建「上传自动挂靠.txt」〕，校验同通用词表）；
`GET /authors/import-txt/export?filename=`（片段原文 text/plain 下载，Content-Disposition attachment + filename*=UTF-8''转码；
匿名片段 filename 空/缺省=最近一份、下载名「作者清单.txt」；
404=不存在；
导出内容往返可再导入不触发 409）；
`GET/PUT /authors/mirror`（{path, fragmentFilename}；
path 空=关闭（默认）、非空必须绝对路径否则 400；
path 祖先目录遵循「当前/current → 上次/previous」约定时按两代目录轮换，否则保持旧三代同目录行为（见下「作者总表镜像的两代分代目录」）；
fragmentFilename 空=最近导入的片段；
PUT 成功即尝试一次镜像刷新；
SECURITY.md「作者总表镜像」）；
**2026-10-13 作者管理族（ADR-0024 修订 5）**：`POST /authors`（body {displayName}，maxLength 200）按名新建作者——仅作者行不关联文件〔规范身份命中已有常规作者则复用并返回既有行真实计数；
未命中新建 origin=client；
别名分隔=两个以上空白或「 / 」，身份取首别名 GenerateAuthorID；
非法名 400 带原因、与 COS 行撞名 409〕；
`PUT /authors/{id}`（body {displayName}）改名——TXT 全部片段的块编号行原地重写 + 身份迁移〔新 id 时 followed/created_at/origin 随迁、asset_authors 关联改挂、上传条目改指〕，同身份幂等 200、撞其他既有作者 409 不合并、COS 400；
`DELETE /authors/{id}` 删除——TXT 块 + 关联 + 作者行三清、文件保留〔DOMAIN_RULES §6〕，不触发统一重建（终态等价）、不存在 404、COS 400；
三端点共用 403 之外同款鉴权。**回写身份自洽（同日事故修复）**：程序化写块的别名列表由 `authoring.AliasesForAuthorID` 唯一重建，保证块回读 id == 目标作者行 id（修复「选了来源后保存无效」——显示名单别名含「 / 」被盲目拆分致块 id 漂移）；
**别名分隔修订**：CanonicalAuthorNames 现按两个以上空白与「 / 」拆分（显示名往返恒等），无空白斜杠不拆。**重导入保护**：POST import-txt 增可选 `conflictResolution=keep\|remove`（其他值 400）——同文件名重导入且新内容缺少上传写入条目时缺省 **409 TxtImportConflict**{filename, authors[{authorId, displayName, works[], sources[]}]}（只列缺失项，禁止静默丢弃），keep=缺失条目自动并回新内容后替换落库（响应 `mergedUploadEntries`=并回行数）、remove=按明示移除（元数据一并清除）；
格式 C 不触发（不存片段）；
关注布尔；
2026-09-03 响应加 viewCount（作者作品累计浏览次数）

### 作者合并（2026-11-06）

`POST /authors/merge`（body `{sourceAuthorId, targetAuthorId}`）把重复身份 source 原子并入 target：**不可撤销**——合并即删除 source 身份，没有撤销端点，也不保留可恢复的源身份快照。两端都必须是常规作者且存在、不能相同：COS 作者 400 INVALID_PARAM（目录扫描自动管理）、任一不存在 404 NOT_FOUND、同 ID/空 ID 400 INVALID_PARAM。

语义（同一事务，任一步失败整体回滚）：source 在全部 TXT 片段中的块移除，块内别名/作品行/来源词按「target 现有顺序 + source 未出现者」保序去重并入 target 块（target 块留在目标片段原位置；target 无块时在首个 source 块所在片段新建目标块）；`asset_authors` 中 source→target，同一资产双端都关联时保留 target 原有行（origin/created_at 不动）、删除 source 行，其余迁移行保留原 origin/created_at（ADR-0032 不伪造溯源）；target.followed = target.followed OR source.followed；附属档案 target 有非空档案时完整保留，源档案非空则不合并、随源删除并置 `sourceProfileDiscarded=true`（不静默覆盖人工资料）；target 无档案/空档案而源非空则把源档案迁到 target（revision 递增、`profileMoved=true`）；`imported_txt_upload_entries` 的 source 条目改指 target 并随目标块所在片段合并去重（Names/DisplayName 同步），避免重导入误报 409；删除 source 作者行，媒体文件与资产本体保留。提交成功后刷新作者镜像。

响应 `AuthorMergeResult` 含 sourceAuthorId/targetAuthorId、assetsMoved、associationsDeduped、worksMerged、sourcesMerged、aliasesMerged、followsMerged、profileMoved、sourceProfileDiscarded、uploadEntriesMoved、deletedSource；计数均为本次实际变更量（去重后）。重复调用（source 已删）→ 404；并发改名撞身份仍走改名端点 409，本端点不新建身份。

**与 author.cleanup 的关系**：任务书/ADR-0052 设计的 `author.cleanup.prepare`（只读候选、影响数量、计划指纹）与 `author.cleanup.apply` 目前仍是 planned，本批规则包/CLI 只提供只读查询、未实现 cleanup 工具。确认计划后由本端点一次原子执行，不得用「删除 + 改名 + 改挂」拼装模拟事务性合并。本端点没有 dry-run 参数，调用前的影响预览只能由只读查询（或未来的 prepare）给出；作者管理页应在调用前向用户明示「源身份将删除、不可撤销」。

## 详情面关联溯源 `origin`/`createdAtMillis`

（2026-10-02，ADR-0032 独立提案落地）：`GET /assets/{id}`（及同响应模型的 `PUT /assets/{id}/authors` 200、上传 201）的 `tags`/`authors` 条目由 Tag/Author 扩展为 `AssetDetailTag`/`AssetDetailAuthor`（allOf 叠加，既有字段不动）——新增可空 `origin`（ADR-0032 受控词表 client/txt/import/local-sync/scanner/legacy，单源见 `server/internal/store/provenance.go`；其中 `import`/`local-sync` 为 Phase 1 退役通道的历史留存值）+ 可空 `createdAtMillis`（关联成立毫秒）；
null/缺省=不可考（存量行 NULL/epoch 哨兵如实记不可考，绝不落 1970 字面量）。**纯透传、口径零变化**（DOMAIN_RULES §10 裁决语义不涉读取面）；
`characters` 兼容数组仍为 `string[]`，Phase 5 `D-12`（Migration `0028`）起由 `AssetSummary.sourceOrigin`（`inferred`/`explicit`）与 `AssetDetail.characterEntries`（携带 `sourceName`）表达出处/角色真相来源与跨出处归属（`PUT /assets/{id}/source-characters` 显式标注行在 `asset_characters.origin` 记 `client`，扫描推断行记 `scanner`）。详情条目专属视图——标签池 `GET /tags` 与作者列表 `GET /authors` 仍返回原 Tag/Author 不带溯源。

## 作者挂靠编辑（2026-09-25，ADR-0023/0024）

ADR-0023 的上传挂靠参数（`authorId`/`authorName`/`source`）已随 ADR-0024 退役——上传回归纯上传，挂靠入口迁资产编辑页；
TXT 片段本体=唯一真相、写入内容与手工片段同构、统一重建/重放后不丢不重、挂靠与入库同事务等语义不变。**编辑端点三件套**：`PUT /assets/{id}/authors`（body `{authorIds, newAuthorNames?}` 整体替换资产作者关联，字段都空/缺省=解除全部常规关联；
**2026-10-11 修订：可按名新建**——newAuthorNames 逐名按规范身份匹配已有常规作者则复用（沿用显示名不重复建行）、未命中才新建（作者行 origin=client + 作者块 + 作品行），非法名/超 20 项 400，ADR-0024 修订 4；
新增=把资产**当前文件名**作为作品行追加进对应作者块——落点：作者块所在数组序第一个片段，未命中并入最近导入片段，无片段自动建「上传自动挂靠.txt」，已存在行不重复追加；
**块不存在时新建块，新块与上一块之间空三行**——纯排版约定，解析器跳过空行，2026-10-10 规范；
**保存自愈**=对作者全集逐位幂等追加作品行（关联在而文本缺行的漂移保存即愈，行已存在零写入）；
移除=遍历**全部**片段删该资产作品行——行文本精确匹配优先、trim+小写+去空格归一匹配回退，**归一保留扩展名**，png/mp4 同名互不误伤；
同事务更新 asset_authors，200 回 AssetDetail；
仅 `capabilities.authorAttach=true` 的库接受否则 400）；
`GET/PUT /authors/{id}/sources`（作者片段来源区读写，PUT 带 `mode=replace\|append`——缺省 replace=整体替换该作者块来源区〔编辑页语义〕、append=并入去重永不覆盖既有来源〔上传流程自动挂靠语义，重复提交幂等零写入〕，落点规则同上，校验同通用词表）；
`GET/PUT /authors/source-vocabulary`（通用来源词表，见「作者」行）。**上传流程自动挂靠（ADR-0024 修订）**：上传协议保持纯上传；
App 上传单文件 201 后客户端依次调 `PUT /assets/{id}/authors`（authorIds 单项，新资产零关联无覆盖风险）与 `PUT /authors/{id}/sources`（mode=append）；
挂靠失败不重试上传（防文件重复入库），条目落「已入库待挂靠」态由编辑页补挂；
批次默认（库/作者/来源）持久化、入队时刻快照继承；
暂存列表/逐项编辑已随 2026-09-29 直传化退役，选完即传。**kv 上传条目修剪与登记（2026-10-11 修订）**：编辑变更成功后同步修剪 `imported_txt_upload_entries` 中内容已不存在的登记条目（编辑是有意变更，防重导入 409 误报）；
编辑路径本次实际新追加的作品行同上传口径**登记**（2026-10-11 起，重导入保护范围 = 上传写入条目 + 编辑写入作品行；
来源区写入仍不登记）。**来源口径**：来源=「获取渠道/平台名」（如「论坛乙」），**不是** §4 的作品出处；
来源建议唯一数据源=通用来源词表（服务端手动维护小清单，个人片段来源区词表退出建议场景）；
来源仅记录永不参与匹配，与资产出处分区（SourceMatcher/custom_sources）互不相干（DOMAIN_RULES §6）。**重导入保护**：同文件名重导入新内容缺登记条目→缺省 409 二选一（keep 自动并回/remove 明示移除，见「作者」行）；
保护范围=上传写入条目 + 2026-10-11 起编辑写入的作品行（见上「kv 上传条目修剪与登记」）。**镜像**：GET/PUT /authors/mirror 配置本地 txt 绝对路径，服务端→本地单向投影、临时文件+rename 原子写、尽力而为（失败仅告警绝不阻塞核心操作，SECURITY.md「作者总表镜像」；
挂点含资产作者/来源编辑保存后、TXT 导入落库后、作者改名/合并/删除后、片段删除后、镜像配置保存后；原便携备份导入与本机同步通道挂点已于 Phase 1 退役）。**改名/移动/物理删除的 TXT 回写（2026-11-08 起）**：服务端在文件与库行变更的同一事务内把作品行由旧文件名替换为新文件名（物理删除时移除）；旧「已知缺口①」已消除，重建不再依赖残留行兜底；
同片段跨块同名作者 RemoveWorks 只清首遇块（与解析器身份口径一致）

## 作者加入顺序与记录时间

作者列表保留默认名称顺序，新增的加入顺序使用服务端返回的`txtOrder`。该值按已存片段数组及块的首次出现顺序生成，复用TXT解析器和内部身份规则，忽略排版编号与重复作者。COS及未出现在片段中的作者不提供该值，客户端在有清单顺序的作者之后按记录创建时间、ID稳定排序，倒序分别反转清单及记录时间组，未入清单及未知时间仍置后。

`addedAtMillis`是作者记录首次入库时刻，重导入与改名不重置。历史批量导入时间不能当作作者原始加入日期，资料页分别展示清单顺序和入库记录时间，并注明历史边界。新建作者自然记录实际创建时刻，无需补造历史日期。

### 合成作者总表镜像

GET/PUT authors/mirror增加mode字段。master按现存常规作者、全部TXT片段及实际资产关联生成单一总表，fragment使用指定片段原文。统一维护目录使用master，不要求事先存在某个固定片段（原跨端 v2 JSON 备份导出已于 Phase 1 退役；服务端灾备与跨机迁移统一走 SQLite 热备快照与 `qimeng-server restore-snapshot`，见[恢复指南](../RESTORE.md)）。

### 作者总表镜像的两代分代目录（2026-11-07）

维护目录的两代布局为 `资料维护/当前/{作者资料,备份}` 与 `资料维护/上次/{作者资料,备份}`：每代独立保存正文与同目录 `.sha256`，当前与上次不共用路径（依据 [AI_MAINTENANCE_P0](../AI_MAINTENANCE_P0.md) 4.4 与 [任务书](../AI_PLATFORM_TASKBOOK.md) 9.4）。**本轮不新增协议字段**（未改 OpenAPI/SDK）：上一代写点仍由唯一配置 `path` 按目录命名约定推导。

- **适用模式**：两代目录轮换只作用于 master 模式（合成作者总表）；fragment 模式是片段原文导出，仍按单文件原子写，不轮换。
- **推导规则**：`path` 必须是绝对路径，且其祖先目录**恰好有一段**名为 `当前` 或 `current`；把该段替换为同文种兄弟段 `上次` / `previous`，其余路径不变。例如 `…/资料维护/当前/作者资料/作者总表.txt` 的上一代为 `…/资料维护/上次/作者资料/作者总表.txt`。推导结果用 `filepath.Clean` 与相对路径比较确认仍在同一维护根内。相对路径、没有代目录段、代目录段多于一段（歧义）、代目录直接位于盘符/共享根（维护根越界）或推导越界时**不推导**，回退旧行为并只打 debug 日志。
- **旧 flat3 兼容**：不遵循上述约定的配置（含现有三代同目录用户）行为不变——仍在配置文件同目录轮换 `作者总表.txt` / `（上次）` / `（上上次）` 及其摘要；改动只对采用新路径的配置生效，回退 = 把 `path` 改回旧位置。
- **两代轮换**：内容变化时先把当前代正文（按正文复算摘要，每代独立）提交为上次代，成功后再写新当前代；相同数据重导出只刷新当前代，不轮换、不挤掉上次代。写入沿用临时文件+rename 原子写；首次需要轮换时按约定创建 `上次/` 目录。
- **拒覆盖与外部编辑保护**：上次目标已存在且正文与待提交内容不同时，只有该正文自带可复算匹配的 `.sha256` 才覆盖；摘要缺失/不符或正文不可读时拒绝轮换并 slog.Warn——绝不删除或覆盖来历不明的文件，由用户核对后手工处理。当前代外部编辑保护保持不变：正文既不是本次导出的总表也不属于已导入片段、且与当前 `.sha256` 不符时拒绝写回，需先导入主表。
- **失败语义**：镜像仍是尽力而为单向投影，全部写入失败只 slog.Warn，不阻塞/回滚作者编辑、TXT 导入等核心操作；路径恢复后下一次变更自动补写。
- **迁移与回退点**：旧三代布局用 [tools/migrate_backup_layout.py](../../tools/migrate_backup_layout.py) 处理——`python -X utf8 tools/migrate_backup_layout.py --root <维护根>` 默认只读核对（可读性、`.sha256` 复算、新旧对应建议，输出机器可读 JSON）；确认后追加 `--apply` 复制生成 `当前/`（旧最新）与 `上次/`（旧「上次」），旧「上上次」只列入可清理清单、不复制。工具**绝不删除**旧文件：迁移后把 `PUT /authors/mirror` 的 path 切到 `…/当前/作者资料/作者总表.txt` 并观察一个导出周期，再由用户决定是否清理旧文件；清理前的回退 = 恢复旧 path（必要时改回旧 flat3 路径），旧文件与旧配置都保留，数据不丢。

## 面向AI的规则发现与离线头像写入

工具主动解释作者身份、完整 `PUT /profile`、`revision`、头像地址与受控离线头像缓存（`PUT /authors/{authorId}/profile/avatar`）、来源链接、X 原文及中文译文的写法；服务端受控离线头像缓存写入端点已落地，现行契约与字段上限以 [OpenAPI](../../api/openapi.yaml) 与 [任务书](../AI_PLATFORM_TASKBOOK.md) 为准（历史规则包设计见[历史任务书](../AI_MAINTENANCE_TASKBOOK.md#5-让ai理解规范的规则包)）。
