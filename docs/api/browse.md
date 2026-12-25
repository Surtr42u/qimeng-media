# API：媒体浏览、检索与直链

> [API 目录与全局约定](../GUIDE_API.md)。本页解释用法，字段/路径/schema 以 [OpenAPI](../../api/openapi.yaml) 为准；正文日期只标记机制来源。
> **代码落点**：`server/internal/httpapi/{libraries,assets,assets_list,assets_detail,assets_subtitle,facets,suggestions,media,dirs}.go`、`server/internal/{scanner,subtitle,thumbnail}/`。

## 库管理

端点：GET/POST /libraries、DELETE /libraries/{id}、PUT /libraries/{id}/enabled、PUT /libraries/{id}/allowed-media-types、POST /libraries/{id}/scan

注册媒体目录、触发全量扫描（进度走 SSE）；
POST 可选 `kind`（normal 默认 / cos——COS 作者库按 `作者/作品/文件` 目录结构扫描建 cos_ 作者，DOMAIN_RULES §6）与 `allowedMediaTypes`（`image`/`animated_image`/`video` 数组，空或省略=不限制，Phase 5 D-18）；
DELETE 删库登记（级联清该库全部资产及关联——标签/作者关联/收藏/点赞/统计物化，事件流保留，磁盘文件与回收站不动，主动非阻塞取消该库在途扫描与监听而不影响其他库，404=库不存在）；
PUT 启用/停用开关（enabled=false 仅从浏览列表/搜索/推荐隐藏，记录/事件流/统计/回收站/磁盘全保留，详情与签名直链不过滤；停用时立即非阻塞取消该库在途扫描与监听并跳过后续后台轮询/监听，404=库不存在）；
POST 重复根路径 409 CONFLICT（UNIQUE(root_path)，服务端已实现，2026-09-20 审计清偿批 R6 补声明）

Web「注册并扫描」依次调用注册与扫描两条端点；注册成功、扫描触发失败时保留库登记并单独重试扫描，不重复注册，也不把202受理称为扫描完成。移除/启停成功主动失效共用库内容缓存，不仅依赖SSE。文件整理页按显式libraryId+directory读取含COS的目录文件，使用既有nextCursor手动续页；换目录不保留旧目录行占位，批量操作只对已加载选集执行，不修改浏览面的默认分区口径。

## 实时推送

端点：GET /events

SSE：scan.progress / library.changed / thumbnail.progress / upload.done / **favorite.changed / like.changed**（2026-10-01 ADR-0029：收藏/点赞变更通知，载荷同构 `{"assetId": string}`——写路径成功后发布、失败路径零发布、重复收藏幂等 no-op 照发；
**不 bump 修订号**，ADR-0026 语义边界不变；
事件是变更信号不是状态面，消费方收到后重拉权威状态；
仅图片尺寸等元数据回填触发的 `library.changed` 携带可选布尔字段 `metadataOnly: true`（必填计数为 `0`，客户端可据此跳过全量列表刷新，普通无计数广播仍容忍 `data: null`）；Web 在库变更与重连时失效统计/排行榜/历史等缓存，持续挂载的页面即时重取。
运行时事件面不入 openapi，客户端按事件名解析——未知事件名按 SSE 规范忽略，零害）

## 资产浏览

端点：GET /assets、GET /assets/facets、GET/DELETE /assets/{id}、**PUT /assets/{id}/authors**、**PUT /assets/{id}/source-characters**、GET /sources、GET/PUT /sources/custom、GET/PUT /sources/custom-groups

唯一列表口径（筛选/排序/搜索全参数化；
**2026-09-09 协议批：`source`/`character`/`work` 多值化**——数组参数，**同维内 OR、与其余筛选维 AND**，`source` 可含「其他」桶，`character` 每元素仍为 `a+b` 组合出镜表达式，单值=单元素数组向后兼容；
详见 DOMAIN_RULES §3 多值段）；
2026-09-06 加 `directory` 目录过滤——库内相对目录精确匹配只含**直接子文件**（不含递归子目录），空串=库根、缺省=不过滤，文件管理页目录树「文件行」数据源，非法路径 400 INVALID_PARAM；
Phase 5 D-18 加 `missingAuthor`（按是否缺少作者关联筛选，手机收件箱/AI 巡检）、`sourceOrigin`（`inferred`/`explicit`，按出处来源筛选）与 `recentDays`（1..365，按最近 N 天入库 `created_at` 筛选），三者均与既有筛选维 AND 叠加且在启用时回退完整查询路径；
2026-09-03 加 `liked` 点赞筛选与 `sort=favoriteAt` 收藏时间排序、`cosOnly`/`work` 参数——COS 隔离升级三态开关，见「关键机制」；
**2026-09-05 起 `favorite=true` 缺省含 COS**〔收藏流缺省=常规∪COS，1A 拍板；
显式 includeCos=false 仍切常规、cosOnly 优先逻辑不变，非收藏流缺省排除不变〕）；
DELETE=进回收站；
**facets**（2026-09-03 新增，第五笔（历史档）语义修正）：相册四维筛选候选计数（partitions 恒三项 all/常规/COS、types 固定四项；
**作者行=常规出处分组 ∪ COS 作者**〔常规分区只出处、COS 分区只 COS 作者、all 合并；
出处分组排除 COS 关联资产，NULL source=「其他」桶；
常规 TXT 作者不进本行〕、**角色行**〔常规=角色名、COS=cos_work 作品名、all 合并〕），每候选带 **kind**（source/author/character/work）=回传哪个筛选参数；
**排自身口径**——计每维候选时忽略该维自身选择（前端每维独立请求各缺自身参数；
**2026-09-09 协议批起 source/authorId 对全部行照常收窄**——作者集合页固定传 authorId 即可让作品维候选按作者收窄）；
**子集约束**（2026-09-05 S-1）：`favorite=1`/`history=1` 非四维之一，传入时对全部四维含分区栏统一收窄（收藏页分区芯片=收藏子集内 all/常规/COS）；
出处列表（按规范名分组的文件计数，fileCount 降序，name=null=无出处文件，默认排除 COS）；
自定义出处整体替换（见「关键机制」）；
**2026-09-25 资产编辑批（ADR-0024）新增** PUT /assets/{id}/authors——整体替换资产作者关联（body `{authorIds, newAuthorNames?}`，空数组=解除全部常规关联；可选 `newAuthorNames` 上限 20 项、单项 ≤200 字符，按规范身份命中复用或新建常规作者；
编辑页保存，同事务更新 asset_authors；
语义见「关键机制」作者挂靠编辑）

## 列表计数与执行边界

GET /assets 首屏返回 totalMatched；dateCounts=true 时同一次分组查询生成有效日期桶和总数，未知/非法 mtime 仍计入总数但不输出日期桶，时区偏移与既有日界口径不变。翻页不重复总数/分桶。无额外筛选的默认/日期页走现有索引，其他筛选严格回退完整查询；调用参数、游标和响应未变。策略与可重复性能验证见 [筛选专题](../domain/filtering.md#查询执行策略与性能边界)。

## 搜索补全

端点：GET /search/suggestions

- **标签筛选与子树展开（ADR-0060）**：`tagIds` 自动将每个选中 ID 展开为自身及全部子孙 `tagId`（含隐标签子树）；`tagMode=fuzzy`（默认，并集命中任一）/`exact`（交集，每个选中节点至少命中自身或其任一子孙）。
- **搜索补全与空态推荐（`GET /search/suggestions`，[ADR-0060](../adr/0060-双域内置层级标签与动态自适应推荐.md)）**：6 维候选（`source`/`character`/`cosAuthor`/`cosWork`/`author`/`tag`），跨 `video`/`image` 同名标签合并去重为 1 条，子标签附可选 `parentName`（默认 10、上限 50）。`q` 非空纳入全部有关联资产标签（含隐标签与子/孙集），按三阶相关度（精确 > 前缀 > 子串 → `log1p(assetCount)` → 短名优先 + 字典序）排序，精确/前缀命中父标签时自动补入 2–4 个高频子集；`q` 空且 `recommend=true` 改为「70% 偏好与热度加权 + 30% 冷门探索」抽样，默认 10 条动态混入 2–3 条高区分度可见标签/子集（详见 [筛选专题](../domain/filtering.md#关联聚合与补全端点)）。

## 观看历史

Web“我的”将分区及本地筛选保存为tab/q页面参数；q只过滤已加载记录的文件名，不传作历史API搜索条件。筛选时手动续页以明确加载范围，不静默扫全量；接口游标、每文件最近一次及常规/COS缺省范围保持。

端点：GET /history

2026-09-03 新增：每资产最近一次 open 事件时间倒序（每资产一条），点击产生；
排除已删资产；
cursor 分页；
响应 HistoryItem = AssetSummary + lastViewedAt。**2026-09-05 起 COS 缺省全部**（常规∪COS 合并，1A 拍板）：includeCos schema default=true，显式 false 切常规分区；
`cosOnly`/`work`/`character`/`mediaType` 筛选（与 GET /assets 同名参数同语义，历史子集内叠加）；
**2026-09-09 协议批：work/character 多值化（数组，同维内 OR、跨维 AND）+ 增可选 `source`/`authorId`**（#30，语义同 GET /assets 同名参数）

## 媒体文件

端点：GET /media/orig、/media/thumb

HMAC 签名直链；
原图/视频支持 Range，查看始终发送原件，不按需缩放。缩略图缓存和旧版本 URL 的行为见本页「缩略图表示版本」。`GET /media/orig/{assetId}`、`GET /media/thumb/{assetId}`、`GET /media/sub/{assetId}` 与 `GET /assets`、`GET /assets/{assetId}`、`GET /assets/facets` 均在入口无锁刷新服务端 P0 前台活跃标记（Phase 4 D-08 / Phase 5 D-20，`bgbudget`），促使后台缩略图预热（5s 窗）与存量 SHA-256 补算（10s 窗）自动让路，对响应契约零影响。API JSON/文本响应（≥1024 字节且客户端声明 `Accept-Encoding: gzip`）经服务端 `sync.Pool` gzip 中间件按需压缩并附 `Vary: Accept-Encoding`，`/media/*` 与 `/api/v1/events` 直通不压缩。

## 排序

`sort` 八键（default/fileDate/addedDate/viewCount/playCount/sizeBytes/name/favoriteAt——favoriteAt=收藏时间，仅 favorite 筛选时语义成立）+ `order`，语义见 DOMAIN_RULES §3。其中 `sort=name` 通过确定性 SQLite 标量函数 `qimeng_natural_sort_key(file_name)`（`internal/store/natsort`，零 Schema Migration，兼容 `(sort_key, asset_id)` Keyset 游标分页）执行文件名自然排序（数字自然序 + ASCII 大小写不敏感 + 原始名确定性 tie-break）；目录树 `GET /api/v1/dirs` 与已导入 TXT 列表 `GET /api/v1/authors/import-txt` 同步沿用同一 `natsort.Compare` 自然序，Web 与 Android 筛选面板均提供「文件名」排序档位（详规见 [筛选专题](../domain/filtering.md#文件名自然排序口径sortname-及目录作者链路phase-65-d-21-2)）。

## COS 隔离（三态开关，2026-09-03 起）

`includeCos=1`→全量（不限制）、`cosOnly=1`→只 COS、两者皆 0→常规（排除 COS 作者关联文件，历史默认）；
`cosOnly` 与 `includeCos` 同真时 **cosOnly 优先**。`work`（COS 作品名，migration 0008 `assets.cos_work` 列）与 `cosOnly` 组合即 COS 分区按作品筛。DOMAIN_RULES §6 隔离口径的端点面。**缺省口径差异（2026-09-05 用户拍板）**：/assets 非收藏流与 GET /sources、GET /recommendations 维持缺省排除；
**/history 与 /assets favorite=true 收藏流缺省改为全部**（常规∪COS 合并；
/history 的 includeCos schema default=true，/assets 的 default 保持 false——收藏流特例在服务端分支实现）

## COS 卡片标题字段 `cosWork`

（2026-09-05）：AssetSummary 新增可空字符串（`assets.cos_work`，migration 0008；
仅 COS 库扫描赋值）。`GET /assets` 与 `GET /recommendations`（含 cosOnly）出口经批量装配填充；
常规资产与无作品子目录（`作者/文件` 平铺）的 COS 资产为 null——客户端卡片标题优先取本字段、null 回退 fileName（用户口径：COS 卡显示作品文件夹名而非裸文件名）

## 列表与详情统一缩略图直链 `thumbUrl`

（2026-12-01 D-05 Phase 2a 单档 1024px；2026-12-21 Phase 2b 协议彻底收口）：策略 `v5` 全库统一 `1024px` 单档 WebP 缩略图。`GET /assets/{id}` 仅返回唯一规范字段 `thumbUrl`（过渡兼容别名 `thumbUrlMd` 与 `GET /media/thumb/{assetId}` 的 `size` 查询参数已于 Phase 2b 移除），与列表 `AssetSummary.thumbUrl`、排行及去重接口下发完全一致的规范直链（`/media/thumb/{assetId}?exp=...&sig=...&v=...`），移动端与浏览器跨页 100% 共享同一份缓存且服务端忽略任何历史冗余 `size` 查询参数、恒命中 `CanonicalSize()` 单档缓存。

## 最近浏览时刻毫秒整型 `lastViewedAt`

（2026-09-20 审计清偿批 R8 响应侧根修）：AssetDetail.lastViewedAt 由 date-time 字符串统一为 int64 Unix 毫秒（nullable，null=从未浏览），与 HistoryItem.lastViewedAt 同型——原字符串面经全客户端检索零消费（Web 仅消费 HistoryItem 毫秒面、Android 未映射该字段），三端 SDK 同批再生无兼容面；
先例：lastPositionSeconds format double 根修

## 搜索与筛选叠加

`q`（FTS5 全文）与全部筛选参数同时生效；标签名检索跨 `video`/`image` 双池同时命中且含隐标签（再由类型胶囊收窄）。实现状态：M2 已实现（迁移 0002 建 FTS5 trigram 索引+聚合视图+触发器全集自动同步，0031 完整重建保留），`internal/search` 负责关键词解析与索引重建；详细语义见 DOMAIN_RULES §3 全文搜索口径。

2026-11-07 修订数字编号语义（用户反馈搜索「朱诺 11」返回 110/2011 等不相关内容）：纯数字关键词按独立数字段匹配（命中位置前后非 ASCII 数字），裸数字不命中组图页码，`(2)` 等括号页码词定位组图页；非数字关键词先走子串匹配，未命中且为受控「前缀+尾部数字」形态时（Phase 3 D-06，如 `天使15`/`朱诺19`/`DVA34`，排除 `2B`/`MP4`/`H264` 等技术词与开括号前缀）降级为「前缀匹配 + 独立数字段匹配」（仍排除 `天使 150` 与组图页码）。列表、`totalMatched`、`dateCounts` 与 facets 共用同一 `qimeng_search_token` 谓词（实现 `internal/store/searchtoken`），不接受客户端或其它服务端路径旁路。

## 出处/角色富化与显式标注

（M3 起扫描推断；Phase 5 `D-12` 升级真相化）：扫描入库与移动/重命名时服务端对 `source_origin='inferred'` 的常规库资产按文件名匹配出处表（`internal/sourcematcher`），写 `assets.source` 与携带非空 `source_name` 的 `asset_characters`；未命中 source 为 NULL，显示层兜底"其他"。作者双体系（TXT 导入 + COS 目录扫描）见 DOMAIN_RULES §6。

- **显式标注端点 `PUT /assets/{id}/source-characters`**（Phase 5 `D-12`，AI 权限归属 `asset.write`）：支持写入人工/AI 显式出处与角色（`source_origin='explicit'`，后续重扫/改名/词表重算/引擎自愈永不覆盖），出处与角色自动经匹配引擎做别名归一、未收录新词原样保留；支持 `source: null/""` 清空出处并保持锁定，或传 `resetToInferred: true` 显式解除锁定并按当前文件名立即重新推断；仅常规库可用（COS 库 400），成功返回 200 最新 `AssetDetail`。
- **列表/详情与 facets 消歧字段**：`AssetSummary`（列表与详情）返回 `sourceOrigin`（`inferred`/`explicit`）；`AssetDetail` 在保留兼容 `characters: string[]`（去重）的同时补充 `characterEntries: [{sourceName?, characterName}]`；`GET /assets/facets` 的 `kind=character` 角色桶按 `(character_name, source_name)` 分组并携带可选 `sourceName`，前端在同一角色名跨 ≥2 个出处时显示 `角色 (出处)` 消歧。

## 自定义出处

（`GET/PUT /sources/custom`，M3 收尾）：用户手动添加的分区名自动加入识别（DOMAIN_RULES §4）。PUT 为整体替换，服务端规范化（trim+去空+去重+升序）后持久化到 kv_settings `custom_sources`，存储形态=匹配引擎生效形态；
空数组=清空。PUT 成功后：运行中匹配引擎立即替换，且服务端**后台自动对全部常规库资产重算出处/角色**（资产 size+mtime 未变时全量扫描只跳过，不显式重算 stock 数据不会更新）——重算完成发 `library.changed` 事件，客户端收到后刷新即可；
重算期间源/角色写以匹配引擎当前名单为准，与扫描并发不破坏最终一致性

## 自定义出处组（检索词表维护，2026-10-03，ADR-0033）

`GET/PUT /sources/custom-groups`——带角色检索表的词层（canonical+variants+characters），与内置 130 组及裸名层按 canonical **合并**（同名=并入扩变体/角色，新名=追加新组）。PUT 整体替换，服务端规范化（trim+去空+去重+重复 canonical 取首个+**canonical 自并入自身变体与别名**）后持久化 kv_settings `custom_source_groups`（存储形态=引擎输入形态）；
空数组=清空回退内置基线。生效与存量重算同「自定义出处」（引擎同步替换+后台全常规库重算+`library.changed`）。容量上限（组 256/变体 64/角色 128/别名 32/单串 100 rune）超限 400 INVALID_PARAM；
**词条含乱码替换符（U+FFFD）同样 400**（2026-10-03 加固：非 UTF-8 载荷被 JSON 解码器静默替换后落库=永不命中的死词条）。设计给 AI/运维随时补词条（如新角色），无需改代码重编译。**stopWords 可选字段（2026-10-03 停用词层）**：兜底提取跳过的描述词（触手/白丝类，内置基线 触手/白丝/婚纱/多角色/多角色酒吧 恒生效），GET 返回用户追加层；
PUT 缺省=保持现值、显式空数组=清空回基线（与 groups 整体替换语义不同，防忘带误清空）；
存储键 kv_settings.custom_stop_words，变更同样触发全库重算；
**2026-10-04 起 App 端消费本端点——「词表合并同步」（备份页一键：两端 GET → 客户端并集合并〔折叠键 union、同键组并入、变体/角色/别名/停用词并集去重，词表只增不删故合并无损〕→ 合并结果显式 PUT 回两端收敛同一并集，取代 0034 覆盖式下发，ADR-0035）与「词表维护」直接编辑（本机通道整体 PUT，ADR-0035），协议零变化**；
**同日 Web 端消费——「词表维护」子页**（用户拍板「移植到文件管理中，功能和 ui 布局和 app 的一致」：数据管理 hub 文件管理域 `/app/maintenance/files/vocabulary-edit`，GET 回显 + 内存编辑 + 整体 PUT + useBlocker 放弃确认，ADR-0035 web 移植；
编辑对象=**当前连接服务器**（标准鉴权），非 App 的本机通道；
与「来源词表」子页 /authors/source-vocabulary 是两张不同的表）**

## 缩略图表示版本

GET `/media/thumb/{assetId}` 携带表示版本 `v`：当前版本（策略 `v5`，唯一 `1024px` 单档，WebP 质量 85 / 缺失 libwebp 降级 mjpeg q2）使用 `immutable`；旧版本返回 `410/no-store`，缺省 `v` 返回 `private/no-cache`。Phase 2b 移除协议 `size` 参数后，服务端忽略任何历史冗余 `size` 查询参数，恒命中唯一 `1024px`（`CanonicalSize()`）单档缓存与相同强 ETag（含实际输出字节哈希），交由 ServeContent 处理条件请求。表示版本随原件 size+mtime、策略、输出格式及 `long_side` 配置变化。

## 外挂字幕轨 `subtitles` 与 `GET /media/sub/{assetId}`

（2026-11-28，用户拍板：字幕以独立 `.ass` 等文件放在视频目录之外，三端加载；第二批扩宽字体/编码/语言/格式）：
字幕按固定目录约定存放，不入库、不参与索引——`<库根父目录>/5  字幕/<库文件夹名>/<资产相对路径>.ass`
（目录名 = 数字 5 + 两个空格 + 字幕；文件名主干与视频逐字节一致）。`5  字幕` 是库根的同级目录，
scanner 只遍历库根，天然不会收录。

**语言**：扩展名前的最后一段是语言段（`.zh.ass`/`.chs.srt`/`.zh_cn.lrc`），服务端放宽后统一成 BCP 47：
`zh`/`zh-cn`/`zh_cn`/`zh-hans`/`chs`/`sc`/`gb` → `zh-Hans`；`zh-tw`/`zh_tw`/`zh-hant`/`cht`/`tc`/`big5`/`zh-hk` → `zh-Hant`；
`en`/`eng` → `en`，`ja`/`jp`/`jpn` → `ja`，`ko`/`kor` → `ko`；无语言段的纯 `xxx.ass` → `und`（仍出现在列表中）。
列表按规范化语言去重，同语言多格式按 `ass > ssa > srt > vtt > sub > sbv > lrc > smi` 只下发一条。

**格式**：原生 `ass`/`ssa`/`srt`/`vtt` 原样下发；`sub`(MicroDVD)、`sbv`、`lrc`、`smi`(SAMI) 由服务端转成 WebVTT
再下发（尽力而为：样式/定位/字体丢弃，MicroDVD 无帧率指令时按 25fps，SAMI 结束时间取下一段起点）。
协议里的 `format` 是**下发格式**：转换轨恒为 `vtt`，客户端按 `vtt` 挂轨即可。

**编码**：服务端读文件时统一转 UTF-8 再下发——BOM 优先（UTF-8 / UTF-16LE / UTF-16BE），无 BOM 时严格
UTF-8 校验失败则依次尝试 GB18030 → Big5 → Shift-JIS（后两者为尽力而为：GB18030 双字节空间覆盖广，
可能先“成功”解出错字）。单文件读取上限 8 MiB（超限 413），编码无法识别返回 400。

`GET /assets/{assetId}` 的视频资产新增可选 `subtitles: AssetSubtitle[]`
（`lang`/`format`/`sizeBytes`/`url`/`isDefault`/`label`）：`isDefault` 由服务端给（简体中文优先、其次繁体，
都没有则全 false），三端统一按它预选；`label` 是服务端人类可读标签（中文（简体）/中文（繁体）/English/
日本語/한국어/未标注），三端直接展示、不再各自造词表；`sizeBytes` 是源文件大小（转换轨同）。
`url` 是签名直链 `/media/sub/{assetId}?lang=...&exp=...&sig=...`，与 `/media/orig` 同一签名协议（ADR-0027）：
`lang` 只用于与本资产字幕目录项比对（先规范化，`?lang=chs` 等价 `zh-Hans`）、不参与路径拼接，签名仍只锚定路径。
响应支持 HTTP Range（播放器断点续读），`Content-Type` 按下发格式：ass/ssa=`text/x-ssa`、srt=`application/x-subrip`、
vtt=`text/vtt`（均 `charset=utf-8`），缓存头与原件直链同款（`private, max-age=token_ttl`）。
未知语言/无该语言字幕 404，缺签名/签名无效 403（与 `/media/**` 同款）。
