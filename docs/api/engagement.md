# API：行为、标签、推荐与统计

> [API 目录与全局约定](../GUIDE_API.md)。本页解释用法，字段/路径/schema 以 [OpenAPI](../../api/openapi.yaml) 为准；正文日期只标记机制来源。
> **代码落点**：`server/internal/httpapi/{discoveries,recommendations,rankings,stats,stats_review,stats_top,tags,engagement,playback,history,prefs}.go`、`server/internal/{recommend,recommendfeed,ranking,stats,statsread}/`。

## 此刻发现（旧客户端兼容）

`GET /discoveries?seed=...&limit=6` 已弃用，仅兼容已安装旧客户端；新数据页使用浏览回顾。旧端点返回资产和发现理由，常规/COS 均可入选，保留规则见[推荐专题](../domain/recommendation.md)。该只读端点不写展示或浏览记录。

## 行为上报

端点：POST /events/view、PUT /assets/{id}/like、PUT /assets/{id}/favorite

ViewEvent 只追加（open/play 按 assetId+kind+sessionId+当日去重，dwell 不去重——秒数每次有效；
**2026-09-09 协议批：dwell `seconds` 加 format:double 根修序列化 400**——根修前 dwell 自 M4-3 起从未落库属已知少计缺口）；
**2026-09-09 任务L L5：ViewEventReport 增必填 `clientEventId`（UUID 客户端幂等键）**——客户端本地暂存持久携带同一 id，服务端唯一索引幂等：同 id 重发 202 但不重复入库/计数（dwell 秒数不重复累加）；
列可空，旧格式请求按 NULL 放行（migration 0010）；
点赞 toggle 每日一次；
收藏布尔；
打点同步累加 asset_daily_stats 物化表（可由事件流重建）；
**2026-10-11 跨库兜底重映射（ADR-0037）**：ViewEventReport 增可选 `fileName`/`relPath` 文件身份（本地优先队列事件被投递到与产生时不同的服务器时用），assetId 未命中本库且携带 fileName → 按文件名匹配本库资产（唯一命中，或经 relPath 精确等值消歧后唯一）→ 事件记入该资产并正常物化计统计，202 响应体 EventsViewAccepted `outcome=remapped`；
零命中/仍歧义/未携带 → 维持「已删资产迟到事件」口径（事件入库、统计跳过、`outcome=unmatched`）；
assetId 命中 → `outcome=ok`（带 fileName 也不重映射）；
202 响应体供 App 如实提示，旧客户端忽略响应体行为不变

## 播放

端点：PUT /assets/{id}/progress

断点续播进度上报（心跳式，只保留最新值；
**不进事件流、不计 playCount**，与 ViewEvent 的分工见「关键机制」；
**2026-09-09 协议批：`positionSeconds` 加 format:double 根修序列化 400**——根修前 App 端进度自 M4-3 起从未落库（断点续播起点回落 0），Web 端不受影响）

## 标签

端点：`GET/POST /tags`、**`PATCH /tags/{tagId}`**、`DELETE /tags/{tagId}`、`PUT /assets/{id}/tags`、`DELETE /assets/{id}/tags/{tag}`（[ADR-0060](../adr/0060-双域内置层级标签与动态自适应推荐.md) / Migration `0031`）

- **双域与层级**：`GET /tags` 支持可选 `scope=video|image` 与 `includeHidden=true`（默认过滤隐标签），返回 `{id, scope, name, parentId, hidden, fileCount}`；`POST /tags` 缺省 `scope=video`，同 `scope` 重名 `409 TAG_EXISTS`，跨池设父 / 自引用 / 成环 / 树深 > 3 返 `400 INVALID_PARAM`。
- **修改与隐标签**：`PATCH /tags/{tagId}` 支持 `name`、`parentId`（`clearParent: true` 显式升级顶级，优先于 `parentId`）与 `hidden`（隐标签默认不占选择器版面，搜索与推荐照常生效）；**`PATCH`/`DELETE /tags/{tagId}` 维持管理员会话独占，AI 凭据返回 `403 FORBIDDEN_SCOPE`**。
- **删父 3 策略**：`DELETE /tags/{tagId}` 若存在子标签且未传 `childPolicy`，返回 **`409 TAG_HAS_CHILDREN`**（`details` 含 `childCount`/`directChildCount`/`affectedAssetCount`）；传 `?childPolicy=promote` 升级子标签至原祖父/顶级，传 `?childPolicy=cascade` 连同全部子孙删除并刷新受影响资产 `tag_set_updated_at`。
- **资产绑定与单解绑**：`PUT /assets/{id}/tags`（整体替换，事务内校验同 `scope` 并自动补齐全部祖先、移除父时联动移除子孙）；`DELETE /assets/{id}/tags/{tag}` 按资产所属 `scope` 幂等解除单标签及其子孙，其余关联 `created_at` 不动（未挂载→204，资产不存在或该池无此名→404；含 `/` 名走 `PUT`）。详规见 [行为专题](../domain/engagement.md)。

## 时间轴

端点：GET/POST /assets/{id}/timeline-tags、**PUT** /assets/{id}/timeline-tags/{tagId}、DELETE /assets/{id}/timeline-tags/{tagId}

视频内时间点标记，独立于文件标签；
**2026-09-09 协议批 P2 颜色协议化**（#32）：TimelineTag 增可选 `color`（hex 6 位如 "#d6336c"；
缺省/空=服务端不存颜色，客户端自兜底；
预设类型不入协议），创建/更新/响应三处透传，非 hex6 → 400；
**PUT 为本批新增更新入口**（全量替换语义：timeMillis/name 必填、color 省略=清除，tagId 不属于该资产→404）

## 推荐排行

端点：GET /recommendations、GET /rankings、GET/PUT /recommendations/prefs

动态自适应推荐算法 v2（`seed` 控制确定性打散，`cosOnly` 实现常规与 COS 候选/分位/亲和/快照键 100% 物理隔离；`offset`+`limit` 切片共享 60s 顺序快照，详规见 [推荐专题](../domain/recommendation.md)）；纯热度排行（日/周/月/年/季/总，`limit` 1–200，响应填充 `viewCount`/`playCount`）。`RecommendPrefs` 升级为以 `mode: smart|focused|explore`（默认 `smart`）为核心，`GET /recommendations/prefs` 回显 `mode` 与代表性已弃用 9 权重字段兼容旧端，`PUT` 接受 `mode`（非法 `400`）或旧 9 字段平滑映射并持久化精简 `{"mode":"..."}`。

推荐和排行成功响应恒带 `X-Qimeng-Next-Offset`：非负值为下一段原始顺序偏移，-1 到底。资格复核可使中间页缩短甚至为空，客户端仍须按头继续，不能按条数提前结束。响应数组结构保留；新客户端对无该头的旧服务端才回退页长判断，新服务端须配套更新 Web，旧 Web 不具备短页续载能力。

排行榜使用 ranking 专用装载与选页，周期榜热度取日物化统计/窗口点赞，响应 viewCount/playCount 仍为累计值；仅返回页装配元数据及累计计数，额外选取一个热度键判断续页，不读取额外摘要。并发失去资格可不足一页。范围见 [排行策略](../domain/recommendation.md#排行执行策略与性能边界)。

推荐输入装载由 store 按候选规模选择计划，完整候选与评分不变；60s 顺序快照跨分页复用，展示计数仍只对实际返回项回写；策略、额外 COUNT 代价和测量范围见 [推荐专题](../domain/recommendation.md#16-输入装载策略与性能边界)。

`seed > 0` 的同分打散按桶首最高分限制 `0.05` 跨度，避免相邻小分差链式吞并，随后执行滑动窗口防连刷重排；完整公式与不变量见 [推荐专题](../domain/recommendation.md#14-排序后处理与隔离不变量)。

## 统计

端点：GET /stats/overview、GET /stats/trends、**GET /stats/most-viewed、GET /stats/top-authors、GET /stats/top-tags**

总览面板（animated_image 计入 imageCount；
旧字段 todayViews/totalViews 直接数 open 事件流，含已删资产历史——事件流无 FK 设计；新窗口汇总只计现存资产，与趋势日统计同源，具体口径见 [统计消费约束](../domain/statistics.md#统计数据消费约束)；
**2026-09-09 协议批 P2 扩展**（#31）：响应增 `sourceNormalCount`/`sourceCosCount`（来源库存，normal+cos=totalFiles）与可空 `avgViewsPerFile`（窗口内 open 总数÷有 open 的不同现存文件数，range 参数定窗口缺省 all、分母 0→null）；
**2026-09-14 响应再增分类型/分来源大小**：`per_type_size_bytes`（image/video/animated_image 各自 size_bytes 求和，image 不含动图——物理占用口径与 imageCount 计数不同）与 `per_source_size_bytes`（normal/cos，谓词同来源库存），两组各键之和 = totalSizeBytes，无资产的键=0（DOMAIN_RULES §5））；
趋势按 asset_daily_stats 物化表（仅现存资产，随资产删除级联清理、可由事件流全量重建），**P2 增可选 `source=normal|cos` 来源桶过滤**（口径同 §6 分区判定）；
分桶：range=day/week/month/quarter/year 固定粒度 + 2026-09-03 新增 7d（近 7 天逐日）/90d（近 90 天逐日），all 按数据跨度动态选粒度（≤12 周周 / 12 周~24 月月 / 更长季）全量不丢弃、总和守恒（DOMAIN_RULES §5）；
**P2 新增三榜单端点**（事件流聚合、range 窗口与 trends 同款、limit 缺省 20 上限 50、仅现存资产入榜）：most-viewed（metric=views 按窗口 open 次数 / metric=seconds 按窗口 dwell 秒累计，无 dwell 不进 seconds 榜）、top-authors（作者资产 open 次数，COS 作者按 COS 资产计）、top-tags（按 **`tagId` + `scope`** 聚合带标签资产 `open` 次数，`TopTagItem` 必填 `tagId`/`tag`/`scope`/`views`，跨池同名标签分开计数）；
秒数全链路整数口径（2026-09-20 R7 闭环）：客户端可上报小数秒、服务端逐事件向零截断入库，物化/榜单/趋势聚合全整数（DOMAIN_RULES §5）

作者/标签热榜先按资产汇总 open 后展开关联，避免共享作品放大事件中间行；窗口、共享归属与同分顺序仍按 [统计专题](../domain/statistics.md#热榜查询策略与性能边界)。

统计总览新增互斥静图/动图数量、有浏览文件/作者/标签全量数、窗口总量及类型/来源汇总，均由服务端给出，客户端不以均值或 Top N 反推；2026-12 增补可选对象 `libraryHealth`（静态库存已看/未看/作者/标签/待整理文件数，`everViewedFilesCount + neverViewedFilesCount = totalFiles`）、`engagement`（现存收藏与窗口新增收藏、累计/窗口点赞与获赞文件数）与 `libraryGrowth`（窗口新入库文件数与字节数，`all` 窗口等于全量；均只计现存资产，零迁移且旧服务端缺省兼容）。趋势每桶携带同轴的 mediaTypes/sources 维度计数；双端通过一次未过滤趋势请求绘制多系列，不再各拉各自粒度的数据后按下标拼接。旧字段/数组形态保持兼容。

## 标签排序

`GET /tags` 按名称升序（筛选面板等）；
资产详情 `tags` 按关联时间倒序（详情弹窗"最近添加置顶"——PUT 整体替换即刷新全部关联时间），两者口径不同不要混用

## 会话去重

`ViewEventReport.sessionId` 由客户端生成（App 会话/浏览器标签页），服务端按 (assetId, kind, sessionId, 当日) 去重（DOMAIN_RULES §5）

## 客户端幂等键

（任务L L5，2026-09-09）：`ViewEventReport.clientEventId`（必填 UUID）由客户端在事件产生时生成并随本地暂存持久（App Room 队列 / Web IndexedDB 账本），重试/补传/导出再 POST 携带同一 id；
服务端 view_events.client_event_id 唯一索引（migration 0010）+ INSERT OR IGNORE 路线：同 id 重复提交 202 成功返回但不入库不计数——支撑客户端「发送成功（2xx）才删本地暂存」与断网重传不双计；
历史数据/旧格式请求 id 为零值/缺失按 NULL 入库放行（唯一索引多 NULL 不冲突），幂等仅对携带 id 的事件生效

## 点赞初始态字段 `likedToday`

（2026-09-05，Q2-1 拍板）：AssetSummary/AssetDetail 新增可选布尔（Detail 经 allOf 继承 Summary），口径=当日（本地日历日）是否已点赞——与 `PUT /assets/{assetId}/like` 响应 `LikeState.likedToday` 完全同口径（likes 表 (asset_id, day) 行存在性，每资产每日一次、次日重置；
曾赞非今日 → false 但 `likeCount` 累计保留）。用途=详情页点赞按钮初始态；
`GET /assets` 与 `GET /assets/{id}` 两出口恒填充，其余返回 AssetSummary 的端点（推荐流/排行榜/历史）可省略

## 播放进度与编码字段

（M4 播放端基座，migration 0006）：`PUT /assets/{id}/progress` 心跳式上报断点续播位置（建议 10s 间隔 + 暂停/离开播放页各补一次），服务端只保留 `assets.last_position_seconds` 最新值——**进度是"最新状态"而非统计事实**，不写 ViewEvent 事件流、不参与 playCount（播放计数仍走 play 事件 + 会话去重），上报也不 bump updated_at；
"已看完"徽标 = lastPositionSeconds >= durationMs/1000，由客户端推导。AssetSummary/AssetDetail 新增播放字段：`durationMs`（上移至 Summary，列表/详情同源）、`lastPositionSeconds`（Summary，未播过=null）、`videoCodec`/`audioCodec`（Detail，ffprobe codec_name）——codec 仅 VIDEO 扫描时探测，探测失败/存量资产未重探（size+mtime 变更检测跳过 ffprobe）=null，消费方按"尝试播放、失败再兜底"处理

## 统计重建事务

回收站恢复以原身份与单资产日统计同事务提交；全量统计重建从同一写事务快照派生，避免覆盖新增量。stats 保持纯函数，eventstats 负责事务编排（ADR-0040）。

## 浏览回顾

`GET /api/v1/stats/review?range=7d|day|90d|all`返回首次/再次浏览、不同内容数、活跃天数、前期比较与24小时活动分布。无可比记录时comparisonAvailable=false，不伪造涨幅；确切口径见[统计专题](../domain/statistics.md#浏览回顾独立于推荐和排行)。此接口只读，旧`/discoveries`保留供旧版已安装客户端兼容，新数据页停止使用。

浏览回顾新增`seconds/imageSeconds/videoSeconds/animatedSeconds`，报告与每小时均返回，表示dwell整数秒及静图/视频/动图构成；按记录开始小时归桶，不拆分跨小时段。视频为详情停留，非播放时长。原open次数及兴趣份额口径不变。
