# 筛选体系（枚举全表）

> 本专题是领域规则正文；[领域目录](../DOMAIN_RULES.md)保留原 §编号。公式与常量保持原义，标记「逐字遵守」者未经用户明确要求不得改变。
> **代码落点**：`server/internal/store/{searchtoken,natsort}/`、`server/internal/store/queries/{browse,facets,search,suggestions,authors,name_suggestions}.sql`、`server/internal/search/`、`server/internal/httpapi/{assets,assets_filters,assets_list,facets,suggestions,dirs,authors}.go`。

## 3. 筛选体系（枚举全表）

筛选与搜索词（`q`）以 AND 叠加生效。

| 区域 | 选项与现行语义 |
|---|---|
| 搜索词 `q` | 空白分词、多词 AND；非数字词子串+尾数分词兼容，纯数字按独立数字段，括号词按组图页码（见下节） |
| 排序 `sort` | 默认（**= 文件日期 `mtime`**）、文件日期、添加日期、观看次数、播放次数、文件大小、名字（**全链路自然序**，见下节）、收藏时间（仅收藏筛选语义成立） |
| 顺位 | 降序、升序 |
| 观看 / 播放次数 | 全部、未观看(播)、`1-5`、`5-20`、`>20` |
| 文件大小 | 全部、`<1MB`、`1-10MB`、`10-50MB`、`>50MB` |
| 时间范围 | 全部、今天、本周、本月、近三月、本年、按年份区间 |
| 点赞 | 全部、已赞（`likes` 存在任意日行）、未赞 |
| 标签与模式 | 双域（`video`/`image`）层级多选；服务端自动将每个选中 `tagId` 展开为自身及全部子孙 `tagId`（含隐标签子树）：`fuzzy`=并集命中任一、`exact`=每个选中节点至少命中自身或其任一子孙 |
| 分区/作品/角色/作者 | 由来源匹配引擎与作者体系产出；`source`/`character`/`work` 为**数组参数，同维内 OR、跨维 AND**（单值兼容单元素数组；`source` 可含「其他」桶；`character` 元素内 `+` 仍为组合 AND） |

---

### 全文搜索口径（`q` 参数）

- **分词与分区**：按空白拆词、多词 AND（空白串视为未搜索）。**API 默认分区**：`GET /api/v1/assets` 未传分区参数（`includeCos`/`cosOnly` 均缺省）时默认 = **常规**（即 `includeCos=false`，排除 COS；仅 `favorite=true` 且未显式传分区参数时特例默认含 COS）。**UI 搜索默认分区**：Web 搜索页默认选中「全部（常规 ∪ COS）」，请求时显式传入 `includeCos=true`；切到「常规」时不传分区参数，切到「COS」传 `cosOnly=true`（`cosOnly` 优先于 `includeCos`）。
- **6 维命中面**（每词命中任一即算）：① 文件名（`file_name`）、② 文件夹路径（`rel_path` 目录段）、③ 标签名（**跨 `video` 与 `image` 双池同时命中且含隐标签**，如搜 `丝袜`/`黑丝` 同时返回视频与图集，再由类型胶囊收窄）、④ 作者 `display_name`（常规/COS）、⑤ 角色规范名（`asset_characters`）、⑥ 出处规范名（`source`）。
- **统一匹配函数**：列表、计数（`totalMatched`/`dateCounts`）与分面（`GET /assets/facets`）共用唯一 SQL 标量函数 **`qimeng_search_token(all_text, token)`**（`internal/store/searchtoken`，禁止另写第二份判断）：
  1. **非数字词**：先按任意长度子串匹配（ASCII 大小写不敏感，`%`/`_`/`\` 为字面字符）。原词未命中且形如 `prefix + trailingDigits`（`prefix` 不以 `(`/（/`[`/【 结尾）时，若满足 ① `prefix` 含至少 1 个非 ASCII 字符（如 `天使15` → `天使 15`，排除 `天使 150`/`天使 (15)`），或 ② `prefix` 为纯 ASCII、长 `≥2`、含字母且原词不在技术词黑名单（`mp4`/`mp3`/`h264`/`h265`/`x264`/`x265`/`av1`/`vp8`/`vp9`/`m4a`/`m4v`/`utf8`/`utf16`/`sha256`/`md5`，覆盖 `DVA34` → `DVA 34`），则走 `Match(text, prefix) && 独立数字段匹配(trailingDigits)`（Phase 3 D-06）。
  2. **纯数字编号词**：独立数字段匹配（前后非 ASCII 数字），`11` 不命中 `110`/`2011`/`1080`；`1080p`/`.mp4` 内数字仍算独立段。
  3. **组图页码词**（`(2)`/`（2）`/`[2]`/`【2】`）：括号全半角互认；裸数字不命中紧跟开括号之后的页码。
- **索引实现**：FTS5 trigram 表（`migrations/0002_search_fts`）由迁移触发器维护；列表与 `facets` 先经 `search.BuildFTSMatch(tokens)`（`internal/search/`）提取确定 ≥3 字符子串做 FTS5 `MATCH` 预筛，再由 `qimeng_search_token` 精确复核（两字中文词与不满足触发条件词条无损回落全量谓词，不漏检）；叠加 keyset 游标分页与 `totalMatched` 同口径。

### 文件名自然排序口径（`sort=name` 及目录/作者链路，Phase 6.5 D-21 #2）

- **唯一实现与 SQLite 函数**：由纯 Go 包 `internal/store/natsort` 提供 `Key(s)` 与 `Compare(a, b)`（严格同序：`Compare(a, b) == strings.Compare(Key(a), Key(b))`），启动时向 SQLite 注册确定性标量函数 **`qimeng_natural_sort_key(text)`**（零 Schema Migration，兼容 `(sort_key, asset_id)` Keyset 游标往返，不含 NUL 字节）。
- **排序规则**：
  1. **数字自然序**：连续 ASCII 数字段按去前导零后的任意精度非负整数比较（不溢出 `uint64`，满足 `朱诺 2.jpg < 朱诺 10.jpg`、`(2) < (10)`、`（2）<（10）`）；数字段编码落入非数字段绝不出现的 `'0'..'9'` 区间且前缀无关，不跨段串扰。
  2. **ASCII 大小写不敏感**：非数字段仅折叠 ASCII `A-Z → a-z`，中文与 Unicode 保留原样 UTF-8 字节序（零拼音重依赖）。
  3. **确定性 tie-break**：主比较段后接 `\x01` 分隔符与原始字符串（仅逃逸控制字节），确保前导零（`01.jpg` 与 `1.jpg`）与大小写差异（`A.jpg` 与 `a.jpg`）具备稳定全序，防止相同 `sort_key` 破坏分页确定性。
- **全链路覆盖**：`GET /api/v1/assets?sort=name`（`browse.sql`）、作者作品导出（`authors.sql` `ExportListAssets`）、编号序列分析扫描（`name_suggestions.sql` `ListAssetsForSequenceGaps`）、目录树 `GET /api/v1/dirs`（`dirs.go`）、已导入 TXT 列表 `GET /api/v1/authors/import-txt`（`authors.go`）及 Web 未索引本地维护 TXT 目录扫描（`maintenance-folder.ts`）统一采用自然序；Web 与 Android 筛选面板均开放「文件名」排序档位。

### 关联聚合与补全端点

- **出处列表（`GET /sources`）**：按出处规范名计数降序（`name=null` 显示“其他”），默认排除 COS，`includeCos=true` 包含。
- **相册四维分面（`GET /assets/facets`）**：
  - `partitions` 恒三项（`all`/`regular`/`cos`，`regular = all - cos`）；`types` 恒四项（`all`/`image`/`animated_image`/`video`）；
  - **作者行** = 常规出处分组（只计非 COS，`NULL` 归「其他」桶）∪ COS 作者（`kind` 区分 `source`/`author`，常规 TXT 作者不进此行）；
  - **角色行** = 常规角色规范名（`kind=character`）∪ COS 作品名 `cos_work`（`kind=work`，`NULL` 排除）；
  - **排自身与子集**：前端每维独立缺自身参数请求，服务端对传入的 `source`/`authorId` 均照常收窄（支撑作者集合页收窄作品维）；`favorite=1` / `history=1` 为全局子集约束，同时收窄含分区栏在内的全部四维。服务端走只读 WAL 池，配 `64` 条 LRU + `singleflight` + 弱 `ETag`/`304`（按修订号失效，`favorite`/`history` 动态子集另加 `15s` TTL）。
- **搜索补全与空态推荐（`GET /search/suggestions`，[ADR-0060](../adr/0060-双域内置层级标签与动态自适应推荐.md)）**：6 维候选（`source`/`character`/`cosAuthor`/`cosWork`/`author`/`tag`），跨 `video`/`image` 同名标签合并去重为 1 条，子标签附可选 `parentName`（默认 10、上限 50）；加权联想池走只读 WAL 池 + `errgroup` 六池并行装载，配 `45s` TTL + `singleflight` 缓存：
  - **输入补全（`q` 非空）**：纳入全部有关联资产的标签（含隐标签与子/孙集）；按**三阶相关度**排序（① 精确匹配 > 前缀匹配 > 子串匹配 → ② `log1p(assetCount)` 热度降序 → ③ 名称字符数升序 + 字典序）；当精确/前缀命中带子集的父标签时自动补入 **2–4 个**高频子集（已满 `limit` 且精确命中时至多置换尾部 2 条低优先级子串槽位）。
  - **空态推荐（`q` 空且 `recommend=1`）**：采用 **「70% 多信号个人偏好加权抽样 + 30% 质量冷启动探索抽样」**：
    - **多信号偏好（70%）**：融合近 30 天互动（`view_events` 中 `open`/`play` 与封顶 `dwell` 停留加权，显著高于陈旧历史打开）、显式偏好（`favorites` 收藏与 `likes` 点赞）及资产厚度；
    - **质量冷启动探索（30%）**：抑制高频已看/近期常看/已收藏项，优先挖掘未看或轻度看过且具有一定资产厚度（`asset_count >= 2` 优于孤立 1 条噪声）的候选项；
    - **多样性与配额**：跨维大小写不敏感去重（同一批次不重复同名胶囊）、标签同父家族至多 **2 条**上限防刷屏、每次刷新随机打乱非标签维起始轮询顺序；按 `limit` 动态控比可见高区分度标签/子集（默认 `limit=10` 混入 **2–3 条**，`limit=16` 混入 **4–5 条**；子集权重 `×1.45`、带子集父标签 `×1.20`，压低占比超 50% 的泛化顶层标签防占坑；Web / Android 双端空态面板默认请求 16 条、保留服务端加权混排顺序并提供「换一批」刷新）。点击任意标签词直接以 `q=<标签名>` 跨类型搜索。

---

## 查询执行策略与性能边界

- **先定页、再装配（ADR-0043）**：通用查询在单 SQL CTE 内完成筛选/排序/游标/LIMIT 后再按主键装配本页列与收藏/点赞（仅投影列表所需列，Go 同构转换防漂移）；排序/筛选必需的事件计数留在候选阶段。年份筛选与目录前缀过滤改写为 sargable 范围条件（`a.mtime` 区间、`a.rel_path` `CASE` 前缀边界）以利索引 Seek；列表额外字段经 `errgroup` 并行装载且直接投影 `a.cos_work`。
- **限定日期索引快路径**：`sort=default|fileDate` 且仅限库与 COS 分区时，直接走 `(mtime, asset_id)` 索引首屏/游标 seek（无日期哨兵，升降序与 tie-break 不变）；**白名单外任一额外筛选一律回落通用查询**（不得为提速漏筛选；稀疏库仍可能扫较多候选）。
- **首屏计数合并**：请求 `dateCounts` 时单次分组扫描同时产出 `totalMatched`（内部含 `NULL` 日期桶，响应排除该桶）；翻页不重算计数。
- **隔离性能基准复跑（`server/` 目录）**：
  ```bash
  go test ./internal/store/db -run 'TestFileDate|TestGenericBrowse' -bench 'BenchmarkBrowse(LargeLibrary|DateCountsLargeLibrary)$' -benchtime=300ms -count=1
  ```
  ```powershell
  $env:QIMENG_TEST_LARGE_LIBRARY = '1'; go test ./internal/httpapi -run '^TestAssetsLargeLibraryPerformanceProbe$' -count=1 -v; Remove-Item Env:QIMENG_TEST_LARGE_LIBRARY
  ```
