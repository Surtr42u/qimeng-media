# 统计口径

> 本专题是领域规则正文；[领域目录](../DOMAIN_RULES.md)保留原 §编号。公式与常量保持原义，标记「逐字遵守」者未经用户明确要求不得改变。
> **代码落点**：`server/internal/stats/`（纯函数）、`server/internal/statsread/`、`server/internal/eventstats/`、`server/internal/httpapi/{stats,stats_review,stats_top,playback}.go`。

## 5. 统计口径

- 图片 viewCount：进入详情页 +1，**同一会话内只计一次**（横滑切走切回不重复计）。
- 视频 playCount：点击播放 +1，同会话只计一次（play 事件覆盖面=播放器起播路径 ∪ 原生 video play 兜底，同一次起播客户端防重只报一条；暂停后重新起播属新起播、逐条上报，同会话当日的重复起播去重由服务端幂等吸收）。
- 浏览时长：详情页停留秒数（段级上报：一次连续停留=恰好一条 dwell 事件，页面隐藏期间不计入；**不足 1s 的停留段不上报**——2026-09-12 W6 #45 用户拍板回退 V5 口径 B，恢复原口径：浏览 open 事件已计入访问，快速划过的零值停留段冗余、不上报）；秒数整数口径（2026-09-20 闭环）：客户端可上报小数秒，服务端入库时逐事件向零截断为整数（engagement.go int64 转换），聚合链路全整数。
- 点赞：每资产**每日可赞一次**，次日重置；累计 likeCount 永久保留。
- 收藏/关注：布尔标记，无次数。
- 底层数据 = **ViewEvent 事件流**（只追加），一切统计从事件聚合；按天聚合表是物化视图（可随时从事件流重建）。**唯一真相源口径 = 按「文件×天」聚合**（每文件每天一行，无限保留），数字卡、趋势、窗口排行全部同源同口径，主页面与详情页一致。
- **趋势图「全部」分桶口径**：按数据实际跨度动态选粒度（≤12 周按周 / 12 周~24 月按月 / 更长按季），从最早数据铺到当前周期**全量不丢弃**，各桶之和 = 全量总和；周对齐用"距周一回退"法（从周一算起，与系统 locale 无关）；数据不足 2 个周期时补前导 0 桶保证折线可画；空数据显示"暂无趋势数据"。
- **趋势图固定 range 窗口表**（GET /stats/trends 的 range 枚举，2026-09-03 补全）：day=近 30 天逐日、week=近 12 周、month=近 24 月、quarter=近 8 季、year=近 5 年、**7d=近 7 天逐日、90d=近 90 天逐日**（7d/90d 为 2026-09-03 新增档位）、all=「全部」动态粒度（见上）。
- **统计聚合榜单口径**（GET /stats/most-viewed、/stats/top-authors、/stats/top-tags，2026-09-09 协议批 P2 新增；range 窗口一律复用上方固定窗口表，起点=窗口首日本地日历日 00:00，all=不设窗口）：
  - **常看文件**：metric=views = 窗口内 kind='open' 事件次数倒序；metric=seconds = 窗口内 dwell 事件 seconds 累加倒序，**无 dwell 事件的文件不参与 seconds 榜**；榜单响应与 metric 对应（value 字段统一承载）。
  - **常看作者**：窗口内该作者关联资产的 open 次数倒序；资产×作者多对多，一次 open 对每个关联作者各计一次；**COS 作者按其 COS 关联资产计**（asset_authors 对 COS 作者只含 COS 关联，前缀隔离天然成立，无需额外过滤）。
  - **常看标签**：窗口内带该标签资产的 `open` 次数倒序，按 **`tags.id`（`tagId`）+ `scope`** 分别聚合（跨 `video`/`image` 同名标签分开计数，响应 `TopTagItem` 携带 `tagId`/`tag`/`scope`/`views`）。
  - **现存资产限定**：三个榜单一律内连接 assets——事件流无 FK、可能引用已删资产（ADR-0005），其历史计数仍由总览类纯计数承载，但榜单须返回文件信息，已删资产不可入榜。
  - **同分 tie-break** = 主键字典序升序（`assetId`/`authorId`/`tagId`），保证分页与跨端渲染排序确定。
- **来源桶口径**（/stats/trends 的 source 参数与 /stats/overview 的 sourceNormalCount/sourceCosCount，2026-09-09 协议批 P2 新增）：**引用 §6 既有分区判定，不新造口径**——normal=不关联 COS 作者的资产（NOT EXISTS asset_authors×authors type='cos'）、cos=关联 COS 作者的资产（EXISTS 同谓词）；库存两计数之和恒等于 totalFiles。
- **平均浏览次数**（/stats/overview 的 avgViewsPerFile，2026-09-09 协议批 P2 新增）：窗口内现存资产的 open 事件总数 ÷ 窗口内至少一次 open 的**不同**现存文件数；窗口由 overview 的 range 参数决定，缺省 all=全时段累计口径；**分母 0 → null**（不返回 0，空库/无浏览的空态语义）。
- **分类型大小**（/stats/overview 的 per_type_size_bytes，2026-09-14 新增）：现存资产按 media_type 分组各求和 size_bytes，键=image/video/animated_image 三协议值；image 键**不含** animated_image（与 imageCount「动图并入图片」的计数口径不同——大小是物理占用，动图独立成键才可与分类型行各值对账，per_type 各键之和 = totalSizeBytes）；空库/该类型无资产 → 0。
- **分来源大小**（/stats/overview 的 per_source_size_bytes，2026-09-14 新增）：现存资产按来源分区各求和 size_bytes，键=normal/cos；**引用 §6 既有分区判定，不新造口径**（与 sourceNormalCount/sourceCosCount 同谓词：normal=不关联 COS 作者、cos=关联 COS 作者），两键之和 = totalSizeBytes；空库/该来源无资产 → 0。

### 统计数据消费约束

Web/Android 共用服务端 `statsread` 装载与 `stats` 纯函数，不维护独立的统计计算：

- `overview.imageCount` 保留包含动图的旧兼容语义。新增 `stillImageCount`（静图）与 `animatedImageCount`（动图）；与 videoCount 构成互斥分类，数量、物理大小及窗口浏览按相同媒体键展示，不用 total-image-video 反推。
- `viewedFilesCount/viewedAuthorsCount/viewedTagsCount` 分别是窗口内至少一次 open 的不同现存文件及其当前关联作者/标签全量数；与平均浏览的分子/分母在同一 SQL 语句求得，独立于榜单 limit。客户端不以均值或 Top N 长度反推。零活动返回精确 0，平均值分母 0 仍为 null。
- `windowTotals/mediaTypeWindowTotals/sourceWindowTotals` 由服务端日统计按窗口汇总，类型恒带 image/video/animated_image，来源恒带 normal/cos；`viewCount` 只计 open，`playCount` 单列播放，`seconds` 是整数停留秒数。「浏览」字段不再与播放混加。库存与窗口选择正交。
- `libraryHealth`（静态现存资产库存健康度，不随 `range` 变化）：全部限定现存 `assets`（已删资产及孤儿事件不计入）；`everViewedFilesCount`（历史至少 1 次 `open`）+ `neverViewedFilesCount`（历史 0 次 `open`）恒等于 `totalFiles`；`authoredFilesCount` 为至少关联 1 位作者（常规或 COS）的现存文件数，`taggedFilesCount` 为至少带 1 个标签的现存文件数，`unorganizedFilesCount` 为既无作者也无标签的待整理文件数；空库全部返回精确 `0`。
- `engagement`（现存资产收藏与点赞汇总）：内连接现存 `assets`；收藏侧 `favoriteFilesCount` 为当前已收藏总数、`windowFavoritesCount` 按 `favorites.created_at >= fromTs` 计窗口新增（`all` 等于全量）；点赞侧 `totalLikesCount` 为累计点赞总次、`likedFilesCount` 为至少获赞 1 次的不同文件数、`windowLikesCount` 按 `likes.day` 落入服务端本地日窗口 `[fromDay, toDay]` 计增量（`all` 等于 `totalLikesCount`）；空库全部返回精确 `0`。
- `libraryGrowth`（窗口入库增量）：统计现存资产中 `assets.created_at >= fromTs` 的文件数 `windowAddedFilesCount` 与字节总和 `windowAddedSizeBytes`（`all` 窗口等于 `totalFiles` 与 `totalSizeBytes`）；空库返回精确 `0`。
- `trends` 每桶增加 `mediaTypes/sources`，一次未过滤请求提供全部同轴维度。服务端只选一次整体数据的日期轴及 all 动态粒度，各维度按真实 start/end 归桶并补零；不逐维选择粒度、按下标拼不同响应。原过滤参数与数组响应仍兼容，过滤后的维度之和等于该响应总量。没有日统计时返回 []。
- `statsread` 按天/类型/来源读取 SQL 聚合行，不装载全量资产或原始事件；窗口及日界由同一入口供总览、趋势、各榜单复用。为避免现有数据库 immediate 事务取得写锁，只读多查询不另开事务；不承诺总览、趋势与榜单跨请求的严格快照，同一窗口持续写入时允许正常变化。
- 双端请求失败显示明确错误和同档重试，不把故障显示成零值/空态。新版客户端遇旧服务端缺少新字段时明确提示同步更新服务端；不回退错误反推。旧客户端仍可消费原字段，新服务端无需修改事件/schema 或重建历史。
- Web数据页分别呈现窗口活动与当前库存，覆盖数量直接读取三个viewed计数，平均浏览仍消费服务端值；单一板块失败可独立重试，缓存标记旧内容而非声称实时成功。类型条/环形弧长只是原数量百分比的展示，未变更领域计算或服务端查询。

### 浏览回顾（独立于推荐和排行）

用户2026-10-28要求双端以“浏览回顾”替换数据页的混合发现入口。报告只读，窗口沿用7d/day/90d/all（含今日的7/30/90个服务端本地日历日/全部），不写浏览或推荐计数，不改变既有统计、推荐及周期榜公式。

- 只统计现存资产的open，包含常规/COS和停用库，与现存资产统计一致。首次浏览按该资产已记录最早open所属本地日是否落入窗口，每资产最多一次；再次浏览=窗口open总次数−首次浏览次数，包含同窗口内再次打开的新内容。首次/再次均以次数呈现、两者之和等于窗口open总量；另列不同文件数与活跃日期数。日汇总来自既有asset_daily_stats，不复制原始事件到内存。
- 前期为当前窗口前紧邻、等长的日历日区间，包含今日的当前窗口会随使用继续增长；all不造前期，前后任一窗口无open则明确暂不可比较。作者/标签份额=关联open次数÷该窗口全部open次数×100%；一个open可关联多个作者/标签，各项不是互斥构成。变化单位为百分点，按变化绝对值降序、kind/id字典序打破同分，最多6项；同份额不列变化项。SQL共享资产窗口聚合并在数据库内精确选出有界结果，stats纯函数负责份额和变化计算，客户端只展示。
- 浏览习惯呈现活跃天数和0–23时共24项的open次数；另提供dwell整数秒总量及image/video/animated_image互斥类型秒数，小时按记录开始时刻整段归入对应小时（不跨小时拆段），窗口总量复用日物化统计，允许无新open但有dwell的日期。视频秒数指详情停留，不冒称播放时长。记录以标准UTC时间存储，小时按SQLite localtime转换为服务端本地时间；只统计可解析的记录时间，导入历史以保存的时间为准。没有浏览时显示真实零值/空态，不把读取失败当作零数据。
- 复用既有索引和只读查询，无migration/历史重建；多次查询不另开取得写锁的事务，不承诺持续写入时严格跨查询快照。Web与Android只消费同一报告，不各算份额或另选前期。旧/discoveries保留给当前已安装旧客户端，新数据页不调用。

### 热榜查询策略与性能边界

作者/标签热榜先对有关联的资产按窗口聚合 open，再连接现存 assets 与作者/标签，求各自计数之和；避免每条事件先按关联数展开再 GROUP。仍对每位关联者完整计数，窗口起点含边界，零事件不入榜、已删资产不入榜、同分按主键升序。停用库资产仍按原热榜口径参与，不能套用推荐的启用库过滤。复用既有索引，无 schema/协议/缓存变化（ADR-0044）。

合成验证（2026-10-20，Windows）：500 资产、5 万 open、150 作者/15000 作者关联、100 标签/10000 标签关联，查询前 20 行。旧 SQL 与当前查询在同一基准对照，`-benchtime=1s -count=3` 三次中位数：作者约 1387ms→17.34ms，标签约 774.9ms→12.57ms。收益来自共享关联较多的负载，不能当作真实库、短窗口或整个 HTTP 请求的加速倍数。

基线测试逐字段/顺序比较窗口边界、共享/COS/停用库/已删资产与空榜；计划断言约束事件按资产索引读取，不依赖 CTE 是否展开。在 server 目录复跑，全部使用临时合成数据：

```bash
go test ./internal/store/db -run 'TestHotAggregates|TestCandidateAggregate' -bench '^BenchmarkHotAggregatesSharedWorks$' -benchtime=1s -count=3
```

### 跨库浏览记录兜底重映射（ADR-0037，2026-10-11）

本地优先队列的浏览事件可能被投递到**与产生时不同的服务器**（历史跨实例同步或切换服务端实例后）：事件的 assetId 属于源库、目标库不存在（原 Android 内嵌单机模式已于 Phase 1 退役，但实时上报通道 `POST /events/view` 的兜底重映射语义继续有效）。处置口径如下：

- **assetId 命中本库** → 原路径：事件记入该资产、正常计统计，202 响应 `outcome=ok`（即使请求携带 fileName 也不重映射——不误配）。
- **assetId 未命中且携带 fileName** → 按文件名匹配本库资产：**唯一命中**，或（多命中时）经 relPath **精确等值**消歧后唯一 → 事件记入该资产、正常物化计统计（跨库合并）、202 响应 `outcome=remapped`。
- **零命中 / 仍歧义 / 未携带 fileName** → 维持既有「已删资产迟到事件」口径：事件入库（真相源 `view_events`）、统计跳过（物化外键拒绝）、202 响应 `outcome=unmatched`。
- **与 §10 备份导入匹配的差异**：导入通道同名多命中取**最早入库行**宽松兜底（legacy 批量通道的历史约束）；实时通道**从严——歧义不猜、宁少勿错**（误配会把甲文件的浏览计到乙文件，污染推荐输入，少计优于误配）。
- **会话去重、幂等键口径不因重映射改变**：去重键 = **重映射后的目标资产**（同会话同 target 的第二发被会话去重挡下，回复 ok、不双计）；clientEventId 幂等命中同样回复 ok。响应 outcome 只透出处置结果、不落库。

PC/NAS 服务端可通过配置 `time_zone` 或环境变量 `QIMENG_TIMEZONE` 显式设置 IANA 时区，Go 在启动数据库及后台任务前将 `time.Local` 设为该时区，缺省沿宿主本地时区；非法时区阻止启动（原 Android 内嵌服务启动时区注入与跨端 v2 导入通道均已随 Phase 1 退役）。
