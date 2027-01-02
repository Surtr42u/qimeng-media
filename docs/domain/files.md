# 文件操作规则（新需求，2026-08-22 确认）

> 本专题是领域规则正文；[领域目录](../DOMAIN_RULES.md)保留原 §编号。公式与常量保持原义，标记「逐字遵守」者未经用户明确要求不得改变。
> **代码落点**：`server/internal/filing/`、`server/internal/mediawrite/`、`server/internal/scanner/`、`server/internal/hashbackfill/`、`server/internal/perceptualhash/`、`server/internal/phashbackfill/`、`server/internal/uploadsess/`、`tools/ai_maintenance/media_naming.py`。

| 主题 | 跳转 |
|---|---|
| 后台扫描、窄快照与外部变化 | [后台扫描与外部文件变化](#后台扫描与外部文件变化) |
| 内容 SHA-256 指纹与后台限速补算 | [内容 SHA-256 指纹与后台限速补算](#内容-sha-256-指纹与后台限速补算phase-4-d-08d-09migration-0027) |
| `file_intents` 崩溃恢复与双 `os.Root` 跨根 | [显式文件意图恢复、双 `os.Root` 跨根与仅大小写改名保护](#显式文件意图恢复双-osroot-跨根与仅大小写改名保护phase-4-d-10) |
| 扫描搬家保身份、结构化防重、无损替换与同指纹合并 | [扫描搬家按哈希保身份、结构化防重与原件无损替换](#扫描搬家按哈希保身份结构化防重与原件无损替换phase-4-p4-3) |
| 视觉相似感知哈希与候选聚类（Phase 6） | [视觉相似感知哈希与候选聚类](#视觉相似感知哈希与候选聚类phase-6-d-13migration-0029) |
| 上传、移动、回收站、恢复与作品名联想 | [文件操作与恢复](#文件操作与恢复) / [作品名联想执行策略与性能边界](#作品名联想执行策略与性能边界) |
| 作品编号、组图页码与系列命名 | [作品编号与组图页码](#作品编号与组图页码2026-11-07-用户补充) / [系列作品命名](#系列作品命名2026-12-07-用户确认) |
| 上传目标冻结、`sourceMtime`、7 天凭据与归档清理 | [上传目标、时间与重试边界](#上传目标时间与重试边界adr-00420049) |

## 9. 文件操作规则（新需求，2026-08-22 确认）

### 后台扫描与外部文件变化

- **窄快照与实时复核**：全轮扫描快照仅装载身份/路径/`size`/`mtime`/`updated_at` 5 列（移动候选沿用 `created_at`/`asset_id` tie-break）；差集短提交点重新读取完整实时行，不截断候选、不改成未变文件逐项 SQL。部分失败仍禁止差集删除。`Scan` 入库与 `reconcile` 删除均按微批次（最多 `64` 条 / `250ms`）在 `synchronous=FULL` 事务提交（失败回退逐项处理，COS 单轮 `UpsertAuthor` 去重且单文件/重算均包入 `runAssetTx`）。
- **事件作为线索**：已有路径按 `size+mtime` 检查更新；新增、删除、改名、目录移入与队列超限统一合并为整库扫描（沿用移动合并与不完整扫描保护）。**单个删除/改名事件不得先删旧行**，防止移动识别前级联丢失收藏/标签。跨库移动不属于同库身份合并保证。
- **监听、休眠与兜底**：监听注册后先对账一次；库列表变更由后台主管同步，监听失败重试（命中 Linux inotify `ENOSPC` 输出提示并退避 `30m`）。默认轮询 `5m` 独立兜底；仅本地存储且 `watch_enabled=true` 时允许 `QIMENG_SCANNER_POLL_INTERVAL=off|0` 开启机械盘休眠模式（全监听健康则跳过周期全盘轮询，异常库仍按 `5m` 兜底轮询）。网络挂载可能静默漏事件，不得关闭轮询。`SetTrashDir` 排除自定义回收站目录并读取其中恢复意图。默认周期与资源边界见 [server/README](../../server/README.md#媒体库后台扫描)。未变媒体不重跑视频探测与缩略图，无变更不广播 `library.changed`。

### 内容 SHA-256 指纹与后台限速补算（Phase 4 D-08/D-09，Migration `0027`）

- **库表落位（`0027_asset_content_hash`）**：`assets` 新增可空 `content_sha256`（64 位小写 hex，`idx_assets_content_sha256`）、`idx_assets_size_bytes`、`content_version`（`NOT NULL DEFAULT 1`，替换乐观锁）；同批建 `file_intents`（in-flight 物理意图账本，常态为空）与 `asset_merges`（不可篡改合并审计与幂等回执）。
- **写入与置空口径**：
  - **直传 & 分片**：写暂存流时同步流式算 SHA-256（零二次读盘；分片中断/回滚同步恢复 `sha256` 二进制状态），与资产行同事务落库。
  - **`ingest-local` 同盘快路径（D-09）**：`rename` 前查 `idx_assets_size_bytes`——无撞大小直接毫秒级 `rename` 入库（`content_sha256` 留 `NULL` 交后台补算）；仅撞大小、目标已存在幂等比对或跨盘校验复制时计算并落库。
  - **扫描变更置空**：未变文件仍走 `size+mtime` 零读盘快路径；`size`/`mtime` 变化更新行时将 `content_sha256` 置 `NULL` 交后台重算。
- **后台单并发限速补算（`hashbackfill`）**：按 `asset_id` 游标分批（≤256/批）经 `os.OpenRoot` 打开常规文件（拒符号链接）；接入 `bgbudget` P2 与 `RateLimitedReader`（默认 50 MiB/s，`hash_backfill.rate_mbps`/`QIMENG_HASH_BACKFILL_MBPS`，范围 1–500）；扫描中、缩略图忙碌或前台 10s 内活跃即让路；维护 `4,096` 条指数失败隔离表（`30m → 24h`，键为 `(assetID, sizeBytes, mtime)`）；写回前复核同一常规文件与 `size+mtime`，SQL 条件更新防覆盖并发修改。

### 显式文件意图恢复、双 `os.Root` 跨根与仅大小写改名保护（Phase 4 D-10）

- **单真相源边界**：`file_intents` 只记进行中写入（`upload_publish`/`move`/`replace`/`dedup_merge`/`ingest_local`），资产写事务内同事务 `DELETE`（常态空表）；7 天去重归 `upload_receipts`，回收站恢复归 `TrashMeta.RestorePath`，互不重叠。
- **启动崩溃恢复（`mediawrite.RecoverFileIntents`）**：在扫描与 HTTP 监听启动前同步收敛残留意图（持库锁 + `os.Root`）：
  1. 目标已落盘且 DB 已有行 → 清残留暂存并删意图；
  2. `upload_publish` 暂存残留且目标未落盘 → 清暂存并删意图；若目标已落盘未入库则保原件不删；
  3. `replace` 半途崩溃 → DB 版本/哈希已提交则清暂存删意图；未提交则先确认旧原件在回收站，再移除未提交新件、还原旧原件并删 meta/意图；
  4. `dedup_merge` 半途崩溃 → 副本 DB 行已删则删意图；未提交则从回收站还原副本原件；
  5. `move` 半途崩溃（目标已落盘、DB 仍在源路径）→ `RenameInRoot` 回滚回原位；
  6. `ingest_local` 半途崩溃（目标已落盘、DB 无行）→ 校验普通文件后补索引并同事务删意图；
  7. 路径越界、库不可用或符号链接 → 告警跳过，绝不误删原件。
- **双 `os.Root` 与 Windows 仅大小写改名**：`ingest-local`（读根→库根）与回收站移入/恢复（库根↔回收站根）均经双 `os.Root` 校验端点、防链接与防覆写（保留同卷 `os.Rename` 原子性）；`PathWithinRoot` 在 Unix 跳过冗余 `os.Readlink`。同目录仅大小写变更（`abc.png` → `ABC.png`）在 `os.SameFile` 确认同一物理文件时走 `.qimeng-case-rename-*.tmp` 两步中转（第二步失败自动回滚）；跨目录或不同物理文件仍拒绝覆盖。

### 扫描搬家按哈希保身份、结构化防重与原件无损替换（Phase 4 P4-3）

- **搬家按哈希续接身份（`scanner/reconcile.go`）**：差集发现「失踪旧资产 + 同大小新增文件」且旧资产有 `content_sha256` 时，锁外经 `os.OpenRoot` 计算同大小候选哈希精确比对——一致则续接原 `asset_id` 并同事务更新 `mtime`（保留全部关联与历史）；同大小不同哈希绝不误续接；旧资产哈希为空时回落 `size+mtime`。
- **三通道结构化防重**：直传、分片与 `ingest-local` 支持 `duplicatePolicy`（`allow`/`skip`/`reject`，缺省 `allow`），按启用库 `(size_bytes, content_sha256)` 返回重复摘要；`skip`/`reject` 不落盘、不新建资产、不删源并清暂存；`ingest-local` 保持 D-09 快路径。
- **原件无损替换（`mediawrite/replace.go`）**：`expectedContentVersion` 乐观锁 + `file_intents(replace)` + 双 `os.Root` 先移旧原件进回收站再原子转正新件，同事务递增 `content_version` 并同步作者 TXT 作品行；提交后清旧缩略图、发布库变更并安全迁移不冲突同茎字幕（冲突写 `warnings` 不覆盖）。清理回收站替换旧件时，若原 `asset_id` 存活则跳过活资产 TXT/缩略图清理；恢复该旧件则分配全新独立 `asset_id`，不覆盖活资产统计。
- **同指纹重复合并（D-11 / [ADR-0059](../adr/0059-同指纹重复合并与浏览事件归并例外.md)）**：`GET /duplicates` 经 `0033` 覆盖索引 `idx_assets_content_sha256_cover` 单遍按启用库非空 `content_sha256`（≥2 条）分组并 O(limit) 分页，返回 `subtitleCount`/语言列表（经 `subtitle.DirCache` 消除 N+1 读目录），跨 `normal`/`cos` 标 `crossKind=true`（跨 kind 重复仅在体检页只读提示）；`POST /duplicates/merge` 强制同 `library.kind`（`normal↔normal`、`cos↔cos`，杜绝 COS 作者污染常规库分区）与同非空哈希，单写事务并集全部关联（`asset_tags`/`asset_authors`/`asset_characters`/`likes`/`favorites`/`timeline_tags`/`daily_shown`/`last_position_seconds`）、受控归并 `view_events`（同会话同日 `open`/`play` 碰撞先删 `portable_event_identity` 再折叠冗余行）并调用 `eventstats.RebuildInTx` 按事件重算 `asset_daily_stats`（严禁直接相加日聚合行破坏同会话当日去重），同步作者 TXT 作品行与 `asset_merges` 不可篡改审计及幂等键；副本原件经双 `os.Root` 移入回收站并随迁不冲突同语言外挂字幕（`5  字幕`），避免静默失联。

### 视觉相似感知哈希与候选聚类（Phase 6 D-13，Migration `0029`）

- **库表落位（`0029_asset_perceptual_hash`）**：独立表 `asset_perceptual_hashes(asset_id PK CASCADE, thumb_rel_path, dhash64, phash64, algo_version='v1', computed_at)` 与 `idx_asset_phash_algo_asset(algo_version, asset_id)`，不改 `assets` 表；`thumb_rel_path` 与 `thumbnail.Generator.StoredRelPath` 同源，文件变更或缩略图升级自动过期重算。
- **零原件重解码、纯 Go 补算（`perceptualhash` + `phashbackfill`）**：P2 单并发（接入 `bgbudget` 让路、限速、256 游标、SQL 过滤待补算分页、防抖唤醒、15m 兜底、停机 `Wait`），仅通过 `os.OpenRoot(<dataDir>/thumbs)` 只读打开 `1024px` 缩略图（先 `DecodeConfig` 校 ≤4096×4096，拒链接/非普通文件，懒打开 `thumbs` 根），计算 `dHash64`（9×8 Rec.601 面积下采样水平梯度）与 `pHash64`（32×32→8×8 正交 DCT-II，直流 bit 63=0，63 交流位取中位数阈值）。绝不读原件、不启 `ffmpeg`；缺缩略图跳过计入 `missingThumbAssets`；写回前原子核对库启用态与 `size_bytes`/`mtime`/`updated_at`。
- **有界防漂移聚类（`ClusterSimilar`）**：单次上限 `50,000` 候选（超出置 `truncated=true`），服务端配 `8` 条 / `60s` TTL + `singleflight` 指纹缓存（随修订号/感知哈希/忽略记录变更失效），鸽笼多索引分桶（MIH）在 `0..20` 全阈值档位与暴力扫描 100% 精确召回，按保留优先级全序做锚点星型聚类（单组上限 `50`）。默认 `includeExact=false` 排除同 SHA-256 精确组；`recommendedKeepAssetId` 确定性次序：**分辨率 `width*height` → `sizeBytes` → 收藏 → 点赞 → 标签 → 浏览播放 → 停留时长 → `assetId`**；字幕摘要遵循 `<父>/5  字幕/<库名>/...`（D-19）。绝不自动删原件，不放宽合并的同 SHA-256 校验。
- **成对允许/忽略与版本自动失效（BL-DUP-3，Migration `0030`）**：独立表 `duplicate_ignores(asset_id_a, asset_id_b, scope, content_version_a, content_version_b, created_at)` 以 `PRIMARY KEY (asset_id_a, asset_id_b, scope)`、`CHECK (asset_id_a < asset_id_b)` 与 `ON DELETE CASCADE` 成对持久化同指纹（`exact`）及相似图（`similar`）人工允许记录；仅影响体检列表展示，绝不修改或删除任何真实资产。当任一资产无损替换递增 `content_version` 时忽略记录自动失效并重新提示；组内新增第 3 份未忽略重复时仍正常成组呈现，避免粗粒度整组隐藏漏检。

### 文件操作与恢复

- **导出备份与外挂字幕同级目录拓扑不变量（D-19）**：文件导出备份（含阅读/数据导出、作者镜像）与外挂字幕**严格沿用既有「`<库根父目录>` 同级编号目录结构」**（如既有的 `1  阅读记录`、`4 作者`、`5  字幕/<库名>/...` 与现有相对拓扑约定），**严禁另建分散或隐藏的新存储根路径**，确保用户随时在原目录树下直观找到全部数据、备份与字幕；合并、无损替换或改名涉及外挂字幕时按同拓扑校验并随迁不冲突的同语言字幕。
- **上传与写入完整性门禁**：扩展名白名单（图 `jpg/jpeg/png/gif/webp/avif`；视 `mp4/mkv/webm/mov/m4v/avi`）+ 魔数嗅探 + 纯 Go 容器完整性校验（`filing.ValidateMediaCompleteness`，校验 MP4/MOV/AVIF 顶层 box 与 `moov`/`meta`、WebP/AVI RIFF 长度、PNG `IEND`、JPEG `EOI`、GIF `0x3B`、MKV/WebM EBML 头；截断或空件拒收 `422 INCOMPLETE_MEDIA`）；`ingest-local` 另拒未完成下载临时后缀（`.part`/`.tmp`/`.crdownload`/`.tdl`/`.downloading`/`.aria2`/`.partial`）、对近 2s 修改文件做 250ms 稳定性复核及落位大小一致性回滚（写入中拒收 `409 SOURCE_BUSY`），视频由生产装配的 `ffprobe`（15s 超时 + 超时短退避 250ms 重试 1 次）兜底复核有效流与正时长，探测超时独立返回可重试 `503 VIDEO_PROBE_TIMEOUT`（不误报为文件截断）。**不设单文件业务大小上限**，保留存储余量与分片全局资源预算（见 [server/README](../../server/README.md#上传与存储预算)）；原样落盘**永不转码**；目标同名自动改名 `基名 (2).ext`；`media_type` 与扫描器同口径（gif/动态 WebP 归 `animated_image`）。
- **移动/重命名**：经 `mediawrite` 编排，保留 `asset_id` 与全部关联；目标已存在返回 409 不覆盖；COS 库按新首段目录重算作者映射，normal 库按新名重算出处/角色并在**同一事务**内将作者 TXT 作品行替换为新文件名（删除/回收站物理删除亦同事务清理 TXT 行，移入回收站不改 TXT）。SQL 失败先根内回滚，原路径出现外部新件时不覆盖也不删已搬动原件，保留两者报错供核对（不承诺掉电原子性）。
- **删除与回收站**：删除一律先移独立回收站目录（默认 `<DataDir>/trash`，支持 `trash.dir` / `QIMENG_TRASH_DIR` 迁至媒体同卷实现 `<1ms` 原子 `rename`，经 `TrashPathInDir` 与 `*RestoreIntentsInDir` 统一路由；按子树定位 `findTrashEntry` 为 O(1)、`SweepTrashOnce` 为 O(N)）；物理删除仅回收站显式操作或到期自动清扫。默认保留 30 天（`filing.DefaultTrashRetentionDays` = `config.DefaultTrashRetentionDays`，`trash.retention_days`/`QIMENG_TRASH_RETENTION_DAYS` 覆盖；`<1` 永不判过期），每 `trash.sweep_interval`（默认 1h）由 `filing.TrashExpired` 巡检并联动清理缩略图。
- **恢复语义与异常收敛（ADR-0039/0040）**：恢复保持原 `asset_id`、保留 `view_events` 并在同写事务内重建该资产 `asset_daily_stats`（全量重建亦在持写锁事务内执行，防覆盖并发增量）；**标签/收藏/点赞绑定不随恢复还原**（FK 级联清理，已知限制）；原位占用自动改名 `基名 (2).ext`。恢复前持久化目标/`size`/`mtime` 意图，提交成功才清 meta；失败保留意图与已搬回原件供同 `trashId` 重试，扫描不得抢注新 ID、到期清扫跳过未完成意图；手动清空可移除恢复依据。
- **新建目录**：库内任意层级幂等创建。
- **作品名序号联想（`SuggestSeriesNames` 纯函数）**：
  - **三级梯度**：Tier 1 前缀 > Tier 2 多词 Token 全包含 > Tier 3 中段子串；返回上限 `cap 8`。
  - **多风格序号与位宽**：解析 `()`/`（）`/`[]`/`【】` 及前缀标（`No.`/`#`/`EP`/`Vol.`），**强制优先填补最小未占用正整数空号**（如 `{1,3}`→`2`、`{3..7}`→`1`），无空号才取最大号 +1，仅对真正带前导零的编号保留位宽（`01`/`03`→`02`、`007`→`001`，`10`/`11`→`1` 不误变 `01`）；独立单文件角色经词边界检验推 `基名 + 2`（剥离 `（特写）` 等修饰符）；`{基名} {作品编号} ({页码})` 推**下一最小可用作品编号**而非下一页码。
  - **主体聚类平权轮转**：按角色/子实体聚类键首轮各主体首选平权曝光，次轮填补高频变体。
  - **别名/出处反查**：`sourcematcher/related.go` 模糊键（去标点空白小写）匹配内置 133 组角色别名/出处变体及自定义词表，生成 `extraQueries` 参与 `cleanFuzzy` 匹配（梯队 >3 不受无序号词边界过滤）；`GET /search/suggestions` 仅消费其中规范名档且逐条校验库内存在。

### 作品编号与组图页码（2026-11-07 用户补充）

**核心原则：作品编号与组图内部页码分离；作品编号按作品递增，不按图片文件数量递增。** 编号仅存于文件名（无作品表），由 `server/internal/filing/workname.go` 解析/联想、`tools/ai_maintenance/media_naming.py` 计划与回读。

- **图片与视频分序**：同实例/库/目录/family 下图片（含动图，跨扩展名合一序列）与视频（跨扩展名合一序列）独立续号；同组不得混装图/视。命名引擎 `1.1.0` / plan schema 2 拒绝旧计划；前置指纹与目标重名仍核对完整目录。
- **命名语法与双空格规范**：
  - 独立作品：`{出处}  {角色} {作品编号}.ext`（出处与角色间**两个半角空格**，基名与编号间**一个半角空格**，保留既有分隔与前导零位宽；《死或生》统一写 `生或死`，双出处用 `+` 连出处、`&` 连角色如 `生或死+拳皇  女天狗&不知火舞 1.png`）。
  - 组图页：`{基名} {作品编号} ({页码}).ext`，页码固定半角圆括号 `(1)`～`(n)`（禁止方括号/全角括号/裸数字）。如已有 1～10，新到 4 张同组图命为 `11 (1)`～`11 (4)`，下作从 12 起，**严禁占 11～14**。
- **三步分配优先级**（不得按文件逐个编号）：
  1. 先按来源/批次/内容识别作品分组（乱码旧名不参与目标命名）；
  2. 同 family、同媒体类别**全链路强制优先填补最小未占用正整数空号**（`name-suggestions`、`sequence-gaps.next`、`batch-organize(namingPrefix)` 与 `media_naming` 统一使用可变占用集合依次占满空号，无空号才取最大号 +1；补图指向既有作品编号）。**合并版/新版替代旧分段硬规则**：须**先删旧分段再分配编号**（如删 `1`、`2` 剩 `3..7` 时合并版强制占 `1` 而非 `8`）；若合并版已先入库为高号（如 `8`），删旧后须立即调 `asset.organize(namingPrefix=...)` 强制回填最小空号 `1`（无更小空号则原地保持 `unchanged`，绝不误升号）；
  3. 组内按确认页序 `(1)`～`(n)`，补图从既有最大页 +1 追加；**缺页保留现状不自动重排**；普通移动不改作品编号；确认重编号时资产 ID、作者 TXT 与关联同步。
- **旧括号序号消歧**：无主作品编号的 `{基名} (2).ext`（含上传自动改名产物）保持 `seriesSuffix` 语义、不占作品编号；仅当尾括号为纯正整数且前段能解出裸作品编号时按「作品 N 第 M 页」解析。方括号 `名【01】` 保持旧序。
- **AI 计划串行执行与回读**：计划须含前置文件名指纹、计划指纹、幂等键与预期回读；执行前核对前置指纹（变化即终止重规划），按 `instance+library+family` 串行锁（进程内+锁文件）；写入只走正式上传/移动 API，回读比对预期集合——**服务端自动改名（`基名 (2).ext`）、缺失、多余一律判失败**（自动改名仅是落盘兜底，非命名成功证据）。

### 系列作品命名（2026-12-07 用户确认）

同一系列多部作品（各部角色可以不同）统一为系列基名，不按角色拆族：

- **命名语法**：`{出处}  {系列名} {序号}.ext`，如 `最终幻想  蜂巢旅馆潜入 1.mp4`、`2.mp4`、`3.mp4`；序号按确认顺序连续占用。系列名放在基名第二段（角色位置），但**不是角色**，不参与角色推断。
- **角色落库**：每部实际出镜角色逐部写入显式 `characters`（`sourceOrigin=explicit`），不写进文件名；搜索与筛选胶囊读取该字段，因此搜「蒂法」只命中含蒂法的部、搜「爱丽丝」命中含爱丽丝的全部部。**改系列基名后必须回写 characters**，否则改名推断会把系列名当成角色（实测 `蜂巢旅馆潜入` 曾被推断为角色）。
- **同一作品多版本**：用同一作品编号 + 组内页码 ` ({版本序号})` 区分，如 `英雄联盟  拉克丝 3 (1).mp4`、`(2)`；不另占作品编号，下一部独立作品仍从 4 开始。
- **出处与作者**：`source` 仍填出处（最终幻想、古墓丽影等），不把系列名并入 source；作者关联按资产挂靠不变，改名/移动不会解除作者。
- **防覆盖**：已显式锁定出处/角色的资产，重扫、改名与引擎自愈不再覆盖；系列内角色差异不会互相污染。旧「仅括号序号」系列（如 `古墓丽影 拘束系列  劳拉 (1)`）迁移为统一基名 + 裸序号时，字幕随迁、角色逐部回写。

## 作品名联想执行策略与性能边界

- **边界查表聚类**：对规范化族键沿空格边界由短到长查现有族 map，命中即停（替代全族互扫）；禁止按任意字符前缀合并（不把「角色甲乙」并入「角色甲」）或取长中间层，保持 8 条上限与完整语义等价。
- **窄列文件名投影**：`ListFileNamesForSuggestions` 仅装载目标库 `file_name` 保留全量与原序，不用 SQL `LIKE` 预截；词条预归一化见 [matching](matching.md#反查词条预计算与性能边界)。
- **复跑验证（`server/` 合成基准）**：

```bash
go test ./internal/filing -run 'TestSuggestSeriesNames|TestShortestFamilyPrefix' -count=1
go test ./internal/filing -run '^$' -bench '^BenchmarkSuggestSeriesNamesFamilies$' -benchtime=500ms -count=3
go test ./internal/store/db -run TestSuggestionFileNameProjection -count=1
go test ./internal/store/db -run '^$' -bench '^BenchmarkSuggestionFileNames$' -benchtime=500ms -count=3
```

## 上传目标、时间与重试边界（ADR-0042/0049）

- **目标冻结与编排**：Web 目标与作者/来源在入队时刻冻结；库不可用或暂停接收时阻止新入队且不改既有任务；换作者清空旧批次来源。直传、分片与 `ingest-local` 编排统一归 `mediawrite`；未知长度直传有界流式收流、超限/余量不足拒绝发布并清临时件。
- **目标锁定与 `sourceMtime`**：Android 入队固定服务器 URL，切服或旧任务缺目标拒绝重传并提示重入队。首次上传固定入队时刻为 `sourceMtime`（不采信下载器原始 mtime），成功归档写入同刻，归档再传 PC/NAS 透传该时间；旧在途任务重试不改时；缺省用接收时间，`addedAt` 始终为当前实例入库时刻。
- **分片句柄、7 天去重与取消**：Android DataStore 持久化分片句柄（`localId`/`URL`/`sessionId`），重建先探测服务端权威 `offset`；`uploadId` 重试保持不变，完成凭据与资产同事务保留 7 天（同参重放原结果、异参 409、原资产已删 410；无 ID 旧直传、过期或发布后提交前崩溃不承诺去重；挂靠/归档等后处理不属该事务）。取消标记落 DataStore 后展示成功，Worker 仅在 WorkManager 持久终态后清理防复活。
- **Android 归档副本释放**：仅非回环服务端返回有效资产确认后删除归档根下库目录中的普通文件（不删目录、根散文件或链接，回环调试保留）；失败/取消/size+mtime 复核失败保留文件；清理失败仍算上传成功并提示，不自动重传（原手机内嵌库与本机同步通道已于 Phase 1 退役）。恢复验证见 [RESTORE](../RESTORE.md)。
