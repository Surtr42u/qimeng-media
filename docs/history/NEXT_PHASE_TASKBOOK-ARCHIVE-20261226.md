> **归档说明（2026-12-26 已结项）**：本任务书全部架构目标（`T-01`–`T-08`）及 §4.5 生产库 sidecar 受控植入（77 图集标签 + 37 视频标签）均已交付合入 `master` 并完成三端装机；本文保留原任务书正文供追溯，现行规范见 [`../HANDOVER.md`](../HANDOVER.md) 与 [`../adr/0060-双域内置层级标签与动态自适应推荐.md`](../adr/0060-双域内置层级标签与动态自适应推荐.md)。

# 绮梦影库 · 新阶段总控任务书（内置双域层级标签 · 搜索与动态推荐 v2 · 体验与全场景连通）

> **文档角色**：供新会话主代理（Coordinator）与 `/swarm` 多代理并行执行的**唯一现行总控任务书**。所有产品决策与技术口径均已于 **2026-12-25** 经用户逐项拍板确认，新会话可直接按本文拆卡派发，无需重头讨论已冻结裁决。
>
> - **起跑基线**：`master@87a77cca`（schema **`0030`**，历史迁移 `0001`–`0030` 严禁改动，下一可用编号 **`0031`**；Android `android-version-code.txt` 当前 **`41`**；最新 ADR 为 `ADR-0059`，下一可用编号 **`ADR-0060`**）。
> - **权威边界**：协议以 [`api/openapi.yaml`](../../api/openapi.yaml) 为准，红线与审查口径以 [`AGENTS.md`](../../AGENTS.md) 为准，协作/模型分级/验证以 [`AI_README_FIRST.md`](../../AI_README_FIRST.md) 为准，装机基线与现场状态以 [`HANDOVER.md`](../HANDOVER.md) 为准。

---

## 0. 新会话 60 秒冷启动接手协议（Coordinator 必读）

新会话接手并由用户开启 `/swarm` 后，按以下顺序零损耗启动：

1. **只读核查基线**：`git status -sb`、`git log -n 5 --oneline`、`gh pr list --state open`。注意保留主工作区未跟踪现场文件（`inv2.json`、`server/.zcode-server.pid`、`server/console-buffer-20261207.txt` 及 `docs/OBS-2-EVIDENCE-20261222.md`），提交一律显式 `git add <files>`，**严禁 `git add -A`**。
2. **确认 6 条不可触碰红线**：
   - **真库禁写**：日常 `8420` 与 `qimeng-data/` 严禁测试写入；所有开发验证使用隔离临时实例与合成数据。生产导入仅在全量合入、出包并完成在线热备快照后，按 §4.5 受控执行。
   - **设备禁越界**：Android 仅允许显式指定 `qimeng_api35` AVD 或用户授权真机，**严禁触碰 `emulator-5554`（雷电模拟器）**。
   - **全云端构建测试**：自动编译、全量单测、SDK 生成与出包全部走 GitHub Actions；本地仅允许源码/文档编辑、轻量静态检查（`gofmt`、`py_compile`、内存 `sqlite3` 迁移校验、`tools/check_docs.py`、`tools/check_migrations.py`、`tools/check_privacy.py`）。
   - **OpenAPI 先行（ADR-0009）**：先改 `api/openapi.yaml` 与 SQL，经云端 `codegen.yml` **单次合批**生成并回收 `api/sdk.lock` 与 `server/internal/store/db/`；严禁手改生成物。
   - **Migration 只增不改（ADR-0011）**：新增 `0031`，严禁改动 `0001`–`0030`；索引变更须附同表查询族 `EXPLAIN QUERY PLAN` 前后对照测试。
   - **隐私零泄露**：口令、令牌、密钥、设备序列号、真实内网拓扑、含本机用户名的绝对路径、成人向媒体文件名/私有标注数据**严禁入库或写入仓库脚本/文档**。
3. **遵守编排与模型分工（见 `AI_README_FIRST.md`「多代理协同与子代理规范」）**：
   - 写代码 Worker 一律使用 `workspace:"share"`，只读审查 `@verifier` 使用 `workspace:"inherit"`；**严禁在 Brief 中写人为上下文/Token 限额**；严禁对外输出英文思考强度内部代号；
   - 高风险核心架构/协议/DB/推荐算法/独立审查使用 **`Neon 高`**（Gemini 4 Neon，高思考强度）；边界清晰的 Web/Android/桌面/MCP 端到端实现使用 **`Helium 极高`**（Gemini Helium，极高思考强度，遇卡点原地热切升级 `Neon 高`）；
   - 先落盘分支并核验提交再 `kill` Worker；严格遵循 §2 的 Wave 顺序（Wave A 锁死协议与 `codegen` → Wave B 按目录零冲突并行 → Wave C 独立终审与合入验收）。

---

## 1. 冻结产品决策与架构裁决（`T-01`–`T-08`）

以下 8 项裁决已由用户于 2026-12-25 逐项拍板，实施过程必须逐条落实，遇真实源码冲突须先上报用户，不得私自降级或改口径。

### `T-01` · 双域独立内置层级标签体系 + 隐标签（Schema `0031`）

- **产品正名**：不再称“外挂 AI 标签”；图集视觉标签正式内置为**图集标签池（`scope = 'image'`）**，与既有**视频标签池（`scope = 'video'`）**平行独立。
- **作用域归属**：
  - `video` → `scope = 'video'`（视频标签池）；
  - `image` 与 `animated_image`（动图）→ 统一归入 `scope = 'image'`（图集标签池）。
  - 现行生产库 25 个既有标签经只读核查 100% 只挂在 `video` 资产上（图片/动图关联数为 0），历史标签无损全归 `scope = 'video'` 并保留原 `tags.id` 与全部 `asset_tags` 关联。
- **Migration `0031_scoped_hierarchical_tags`（SQLite 建表重建，参考 `0028` 模式）**：
  - `tags` 新结构：
    - `id TEXT PRIMARY KEY`
    - `scope TEXT NOT NULL CHECK (scope IN ('video', 'image'))`
    - `name TEXT NOT NULL`
    - `parent_id TEXT NULL REFERENCES tags(id) ON DELETE SET NULL`
    - `hidden INTEGER NOT NULL DEFAULT 0 CHECK (hidden IN (0, 1))`
    - `created_at TEXT NOT NULL`
    - 唯一约束从 `UNIQUE(name)` 改为 **`UNIQUE(scope, name)`**（解决视频与图集 8+ 个重名标签如 `丝袜`/`高跟鞋`/`口交`/`黑丝` 并存）。
  - 索引：`idx_tags_scope_parent(scope, parent_id, name)`；`asset_tags` 与既有 `assets_fts` 触发器必须完整保留/重建并通过 `EXPLAIN` 与 `store_test` 校验。
  - **层级与跨池硬校验（服务端 `mediawrite` / `store` 强制）**：
    - 最大树深度为 **3 级**（根=1、子=2、孙=3，覆盖 `高跟鞋 → 长靴 → 过膝靴/高跟靴`）；
    - 禁止自引用、禁止成环、禁止跨 `scope` 设置 `parent_id`；
    - `PUT /assets/{id}/tags`、`DELETE /assets/{id}/tags/{tag}`、`ingest-local` 初始 `tags` 一律按资产所属 `scope` 解析与校验，跨 `scope` 绑定直接返回 `400 INVALID_PARAM`。
- **父子联动与跨类搜索不变量**：
  - **写时补祖先 / 删父联删子孙**：给资产挂子/孙标签（如 `过膝靴`）时，服务端在事务内自动补齐其所有祖先标签（`长靴`、`高跟鞋`）；解除某父标签时，事务内联动解除该资产上该父标签的所有子孙标签（`PUT` 整体替换与 `DELETE` 单解绑均遵守同一纯函数规则）。
  - **查询子树展开**：`GET /api/v1/assets?tags=<tagIds>` 按标签 ID 筛选时，服务端先将选中 `tagId` 展开为自身及全部子孙 `tagId`（精确模式 `exact` 语义为“每个选中标签节点至少命中自身或其任一子孙”，模糊模式 `fuzzy` 为“并集命中任一”）。
  - **全文搜索 `q=` 必须跨类型同时命中（用户重点强调）**：`asset_search_text` / `assets_fts` 继续聚合 `t.name`，搜 `q=丝袜` / `q=黑丝` 时**视频与图集同时返回**，由搜索页现有的「全部 / 视频 / 图片 / 动图」类型胶囊按需收窄，**严禁出现搜 `丝袜` 只出一个媒体类型**。
- **隐标签（`hidden`）与删除父标签 3 策略**：
  - 任意标签可通过 `PATCH /api/v1/tags/{tagId}` 修改 `name`、`parentId`（含设为 `null` 升级顶级）或 `hidden`（隐标签开关）。
  - **隐标签语义**：`hidden = true` 的标签默认不在筛选面板与详情标签常用选择器展示（UI 角落提供「显示隐藏标签」切换用于管理/恢复），但**层级关系保持完整、`assets_fts` 全文搜索照常命中、推荐算法照常使用**。
  - **删除有子标签的父标签（`DELETE /api/v1/tags/{tagId}`）**：
    - 若目标标签存在子标签且请求未指定 `childPolicy`，服务端返回 `409 TAG_HAS_CHILDREN`（响应体附 `childCount` 与 `affectedAssetCount`），杜绝静默误删；
    - 前端弹窗提供 **3 选 1 清晰引导**：
      1. **转为隐标签继续使用**（调 `PATCH hidden=true`，不删数据不拆树，最温和推荐）；
      2. **仅删父标签，子标签升级为上一级/顶级标签**（`DELETE ?childPolicy=promote`，子标签 `parent_id` 改挂原祖父或 `NULL`，保留子标签及全部资产关联）；
      3. **连同全部子孙标签一起删除**（`DELETE ?childPolicy=cascade`，强提示受影响资产数并二次确认，事务内先记受影响 `asset_id` 再删标签并刷新 `TouchAssetTagSet`）。

### `T-02` · 既有本机 sidecar 标注受控植入与命名统一

- **仓库纯净边界**：`build/ai-sidecar/` 属于 `.gitignore` 本机私有实验产物（含 713 张图 × 77 图集标签 + 8 组树、169 个视频 × `丝袜`/`高跟鞋` 子孙集），**严禁把具体媒体文件名或私有标注硬编码进 `0031` SQL 迁移或仓库源码**。
- **独立受控导入 CLI**：新增 `qimeng import-tag-sidecar` 子命令（位于 `server/cmd/qimeng/`，核心事务逻辑下沉专职业务包），读取指定 `--image-db` 与 `--video-db` 只读 SQLite：
  - **命名对照视频统一**：导入图集标签时将 `后入 → 后入式`、`束缚 → 拘束` 自动归一（并同步映射其 `tag_hierarchy` 父子边）；其余重名（`丝袜`/`口交`/`百合`/`自慰`/`触手`/`足交`/`骑乘`/`高跟鞋`）在各自 `scope` 下独立建行，互不冲突；
  - **视频子集补全**：顺手将 `video-sidecar.db` 中的 `连体丝袜`（目前 0 个视频命中）建入视频 `丝袜` 子集备用；
  - **安全保护**：默认 `--dry-run` 输出统计摘要（新增标签数、层级边数、资产关联数、未匹配/跳过数）；真实写入前校验数据库完整并要求先生成在线/离线热备快照，全程单事务幂等（`INSERT OR IGNORE`）、自动补齐祖先、更新 `tag_set_updated_at` 并按需重建受影响资产的 `assets_fts`。

### `T-03` · Web 与 Android 标签 UI 改造边界

- **不新建独立顶层标签页**（用户拍板）：聚焦把现有 3 个核心触点做直观：
  1. **筛选面板（Web `PanelFilters.tsx` / Android `QimengFilterSheet`）**：
     - 增加「视频标签 / 图集标签」作用域切换胶囊；当筛选面板已选定媒体类型（`video` 或 `image`/`animated_image`）时自动跟随切至对应标签池，切回「全部」时允许手动切换池；
     - **树形渐进展示**：默认只铺开一级（根）标签胶囊，带子集的标签附展开角标与子集计数，点击展开二级/三级子标签（避免 77 个图集标签铺满整屏）；默认过滤 `hidden = true` 标签，右上角提供「显示隐藏」开关；
     - 排序延续既有中文拼音 + 数字自然序（同级内有序）。
  2. **详情页标签管理（Web `AssetTagRow.tsx` / Android `DetailTagSheet.kt`）**：
     - **仅展示当前资产所属 `scope` 的标签池**（看图片/动图只见图集池，看视频只见视频池）；
     - 候选池支持父→子展开勾选、新建顶级标签或指定父标签新建子标签、右键/长按/更多菜单支持「设为/取消隐标签」「调整父级」「删除（有子标签时弹出 3 选 1 引导框）」；
     - 选中子标签提交后同步显示补齐的父标签；已挂标签维持既有按关联时间倒序（`created_at DESC`）契约。
  3. **数据统计「常看标签」（`/api/v1/stats/top-tags`、Web `DataPage`/`RanksPage`、Android `StatsScreen`）**：
     - 协议 `TopTag` 增 `tagId` 与 `scope`（`video`/`image`）字段，后端按 `t.id` 聚合不再按 `t.name` 合并，前端对同名标签可展示轻徽标区分视频/图集。

### `T-04` · 外部 AI 平台（MCP）同步支持与 `ADR-0060`

- **架构决策**：新增 [`docs/adr/0060-双域内置层级标签与动态自适应推荐.md`](../adr/INDEX.md)（登记 `docs/adr/INDEX.md`），正式取代 [`ADR-0052`](../adr/0052-外部AI维护需求修订.md) 中“取消 AI 写入标签 / 不扩展标签体系”的旧条款，确立**受控作用域打标边界**：AI 仅能经 Go API + `aiauth` scope 读取标签树与为资产写入合法 `scope` 的标签，**仍禁止跨池混挂、禁止无授权删除标签池**（删除/改树结构维持管理员会话独占或显式高危权限）。
- **MCP 能力升级（`tools/ai_maintenance/`）**：
  - 复用既有工具面（不膨胀工具数量，保持 `tools/list` 紧凑体积 **≤ 4,500 tokens** 硬上限）：
    - 扩展查询工具支持按 `scope`（`video`/`image`）与 `includeHidden` 读取完整层级标签树（含 `id`/`scope`/`name`/`parentId`/`hidden`/`fileCount`）；
    - 扩展 `asset.update` / `asset.ingest` 对 `tags`（支持名称或 ID，按资产所属 `scope` 解析与自动补齐祖先）进行显式校验与回读核验；
    - 更新 `rules.json` / `guides.py`（补图集/视频分池打标口径，升级 `rulepackVersion`）及契约防漂移单测 `test_ai_contract_consistency.py`。

### `T-05` · 搜索框补全与空态推荐逻辑升级（`GET /api/v1/search/suggestions`）

- **协议扩展**：`SearchSuggestionType` 在现有 5 维（`source`/`character`/`cosAuthor`/`cosWork`/`author`）基础上新增 **`tag`**，并在 `SearchSuggestion` 上增加可选展示字段 `parentName`（子标签归属父名，用于徽标如「丝袜 · 子集」；顶级标签显示「标签」）。
- **跨池同名去重与点击行为**：
  - 搜索框下拉列表对跨 `video`/`image` 同名标签（如 `丝袜`、`黑丝`）**合并去重为 1 条**（不重复占坑）；
  - 用户点击任意标签/子集推荐词时，**直接以关键词 `q=<标签名>` 进入搜索页**，命中带标签及文件名含该词的全类型资产，再由搜索页「全部 / 视频 / 图片 / 动图」胶囊细分。
- **输入补全（`q` 非空）升级**：
  - 候选纳入所有有关联资产的标签（含隐标签与子/孙集）；
  - 排序由纯 `length(name)` 升级为 **三阶相关度**：① 匹配等级（精确匹配 > 前缀匹配 > 子串匹配）→ ② 有效热度/关联资产数（`log1p` 轻权重）→ ③ 名称短优先 + 字典序；
  - **父→子联动展开**：当输入精确或前缀命中带子集的父标签（如 `丝袜`、`高跟鞋`、`内衣`）且返回条数未满 `limit` 时，自动按关联数补入 2–4 个高频子集供一键收窄。
- **空态推荐词（`q=""` 且 `recommend=true`）升级**：
  - 摒弃纯 `ORDER BY random()` 盲抽，改为 **「70% 个人偏好与资产热度加权抽样 + 30% 冷门探索抽样」**；
  - 将「标签/子集」作为第 6 维候选池，**动态控比**：默认 10 条推荐中混入 **2–3 条标签或子集**（优先含子集与中高区分度标签，排除过于泛化的顶层词如 `单人`/`室内` 占坑），既常出现标签/子集又不挤占角色/作者/出处。

### `T-06` · 自适应动态智能推荐算法 v2 + 3 预设精简 + COS 严格隔离

> 本裁决经用户明确授权升级原 `DOMAIN_RULES §1` 公式常量；实施时须同步覆写 [`docs/domain/recommendation.md`](../domain/recommendation.md) 并纳入 `ADR-0060`（或独立 `ADR-0061`）。

- **硬红线 1 — COS 独立页物理隔离**：常规流（`cosOnly=false`）与 COS 独立浏览页（`cosOnly=true`）的候选集合、统计分位数、特征偏好画像、顺序快照缓存键（`cosOnly` 入键）**100% 物理隔离，严禁交叉污染**。
- **硬红线 2 — 工程不变量延续**：`server/internal/recommend/` 保持**纯 Go 无 IO**；同 `(revision, day, seed, mediaType, cosOnly, mode)` **严格确定性可复现**（禁止真随机）；保留既有 60s 顺序快照、单飞、并发闸门、`X-Qimeng-Next-Offset`、视频/图片自然比例交错与每日展示递增惩罚（`-0.8 × shownToday`）。
- **硬红线 3 — 动态自适应引擎（随用户未来习惯变迁自动演化，免人工调参）**：
  1. **行为信号自适应门控（显式+隐式自动配权）**：
     - 综合喜爱度同时采集 `open`、`play`、分媒体类型 `dwell`（停留秒数）以及 `favorite`、`like`、`authorFollowed`；
     - 显式信号（收藏/点赞/关注）的权重采用**密度平滑激活门控**（如 `gate = min(1, explicitActiveCount / K)`）：当前全库仅 3 收藏/1 点赞/0 关注时，权重自动无感归并给隐式行为与特征亲和（**绝不浪费权重**）；未来用户若开始频繁收藏/点赞/关注作者，算法自动平滑抬升显式信号权重，无需改代码。
  2. **分布自适应归一化（无硬编码死阈值）**：
     - 每次冷算对当前合格候选按 `media_type`（`video` / `image` / `animated_image`）分桶实时计算 `dwell` 与 `open+play` 的 **P90 分位软上限**，执行 `min(log1p(x) / log1p(p90), 1.0)`，彻底根治单视频 `18,262s` 极值压扁其余 90% 资产的问题；未来观看习惯变快/变慢时自动跟随校准。
  3. **双层时间兴趣画像（捕捉口味变迁 + 兼容 legacy 历史）**：
     - 近期带精确 `day` 的事件按 **30 天半衰期指数衰减**（捕捉当下想看什么）；
     - 远期及 `day IS NULL` 的历史迁入事件（当前占 83%）保留 **`0.35` 长期底色下限**，不丢失经典口味；随着近期行为密度增长，短期画像比重按平滑函数自动提升，自动跟随喜好变迁。
  4. **多特征统一亲和引擎（TF-IDF 层级标签 + 角色 + 作者 + 出处 + COS 作品）**：
     - **层级标签分池 TF-IDF**：`video` 与 `image` 标签分别计算逆文档频率 `IDF = log(1 + N / (1 + df))`，自动压低 `单人`/`室内`/`着衣` 等高频泛标签，突出 `黑丝`/`过膝靴`/`兔女郎` 等细分子集；若资产同时带父子标签，父标签权重温和折减防重复计分；
     - **全特征自动融合**：同步构建「角色 / 常规作者 / 出处 / COS 作者 / COS 作品」亲和表，单资产按其**实际拥有的有效特征置信度**动态加权平均——常规流融合标签+角色+作者+出处，COS 流自动以 COS 作者+COS 作品发力；未来若给 COS 也补了标签，无需改代码即自动纳入。
  5. **冷却回温曲线（取代反直觉的旧 `recency`）**：
     - 刚打开过（`< 12h`）轻度冷却避免刚看完又推；
     - 3–30 天高喜爱度（高回看/长停留）内容进入**回温窗口**自然浮现供重温；
     - 从未看过的内容获得中性基础分 + 特征预测分 + 探索发现加成。
  6. **滑动窗口防连刷重排（Anti-Clustering）**：
     - 在保持高分主导与同分桶 `seed` 打散的前提下，引入轻量贪心窗口重排（窗口长度如 6–8 条），对窗口内重复出现的**同作者 / 同 COS 作品 / 同角色 / 同出处**施加递减惩罚，解决头部作者/出处占比 38%–42% 导致的连续刷屏问题；仍严格确定性可复现。
- **3 个语义模式（双端彻底移除 9 个小数滑块）**：
  - 协议 `RecommendPrefs` 升级为以 `mode: 'smart' | 'focused' | 'explore'` 为核心（默认 `smart`）；保留对 `kv_settings` 中旧 9 字段 JSON 的容错读取（旧配置自动平滑映射至 `smart` 或最接近模式，绝不报错 500）。
  - **3 模式定义**：
    - `smart`（**智能推荐 · 默认**）：近期+长期兴趣动态均衡 + 经典回温 + 适度未看探索 + 防连刷打散；
    - `focused`（**精准对味**）：强化近期高回看/长停留对应的标签子集、角色、作者与作品亲和度；
    - `explore`（**探索发现**）：大幅降低已常看权重，优先挖掘未看冷门、久别老内容与最新入库，提高打散探索度。
  - Web [`SettingsPage.tsx`](../../web/src/pages/SettingsPage.tsx) 移除 9 个底层权重滑块，与 Android [`SettingsCards.kt`](../../android/feature/settings/src/main/java/media/qimeng/app/feature/settings/SettingsCards.kt) 统一为 3 个清晰模式卡片。

### `T-07` · Web 详情切换与返回逻辑修复（补齐原 `BL-NAV-1` / `BL-DUP-2` 缺口）

- **核心修复**：[`web/src/pages/AssetDetailPage.tsx`](../../web/src/pages/AssetDetailPage.tsx) 中 `goNeighbor` 改为 **`navigate(assetDetailWithSearch(nav.ids[target], search), { state: nextState, replace: true })`**——无论在重复/相似体检页或任意列表中通过上一件/下一件/查看器左右切反复对比 `1 ↔ 2` 多少次，按一次返回（侧栏返回 / 鼠标侧键 / `Alt+←` / 浏览器后退 / `Esc`）**一步直接回到上级列表页**。
- **两处关联收口**：
  1. [`web/src/components/detail/UpNextList.tsx`](../../web/src/components/detail/UpNextList.tsx)（「接下来播放」）跳详情保留逐步回溯语义，但在 [`web/src/lib/navigation-back.ts`](../../web/src/lib/navigation-back.ts) 中对连续来回乒乓（如 `A → B → A`）做折叠保护或跳转替换，防止无限堆叠循环栈；
  2. [`web/src/components/detail/FileOpsButton.tsx`](../../web/src/components/detail/FileOpsButton.tsx) 资产移入回收站后走统一 `performAppBack`（而非裸 `navigate(-1)`），且当处于叠加详情列表上下文时正确退回上级列表或干净切出，不退回已删除条目。

### `T-08` · 全场景网络 / 多 Wi-Fi / 端口占用 / 未来穿透一步到位（补齐 `BL-PORT-1` & 修订 `D-07`）

- **第 1 层 · Go 服务端（确定性端口池 + 穿透/反代友好）**：
  - [`server/cmd/qimeng/listen_fallback.go`](../../server/cmd/qimeng/listen_fallback.go)：监听回退策略从「`8420` → 直接随机 `:0`」改为 **「首选配置端口（默认 `8420`）→ 确定性短备选端口池（默认 `18420, 28420, 38420`，跨度大避开连续 100 端口 `winnat` 块，可通过 `QIMENG_FALLBACK_PORTS` 覆写）→ 全部被占才兜底 `:0`（避开 `18421`）」**；
  - `runtime-endpoint.json` 新增 `instanceId` 字段（保持 `0600` 原子写入与 PID 退出清理），同步适配 `_server-common.cmd` 与 `tools/ai_maintenance/` 端点自动发现；
  - **穿透 / 反向代理就绪核查**：核对并补齐反向代理场景必需边界——确认全部媒体直链/缩略图 URL 使用站内相对路径（自动继承 HTTPS 穿透域名与端口）、SSE 响应头补 `X-Accel-Buffering: no`（防 Nginx/FRP 缓冲）、`Host`/Origin 校验与 CORS/Cookie 边界兼容 HTTPS 穿透域名（详见 `docs/SECURITY.md` 同步），并在 `deploy/README.md` 补充 Windows 可选 `netsh` 永久保留 `8420` 防 `winnat` 抢占与 FRP/Tailscale Serve/Cloudflare Tunnel 对接说明。
- **第 2 层 · Android 端（同实例多端点自适应池 + Wi-Fi 局域网无感自愈）**：
  - **数据模型升级**：[`DataStoreServerConfigDataSource.kt`](../../android/core/network/src/main/java/media/qimeng/app/core/network/DataStoreServerConfigDataSource.kt) 从固定 `primary/fallback` 2 槽升级为 **同实例多端点列表 `saved_endpoints`**（每个端点含 `url`、`kind: lan|tailscale|tunnel|custom`、`label`、`lastVerifiedAt`；兼容无缝迁移既有 `primary_server_url`/`fallback_server_url`），设置页「服务器连接」升级为直观的**多端点管理列表**（支持新增多个：家主 Wi-Fi、其他 Wi-Fi、Tailscale、公网穿透 HTTPS 域名 + 一键局域网发现补入）。
  - **修订 Phase 3 `D-07` 边界（零 Token 泄露前提下允许局域网同实例自愈）**：
    - 在 **Wi-Fi/以太网** 下活跃端点不可达时，[`ServerFailoverCoordinator.kt`](../../android/core/network/src/main/java/media/qimeng/app/core/network/ServerFailoverCoordinator.kt) 按序尝试：① 池内其他已存局域网端点 → ② 同局域网主机短备选端口（`8420/18420/28420/38420`）→ ③ **UDP `18421` 局域网广播发现**（获取 PC 换 IP 或换端口后的最新地址）→ ④ 若局域网全不可达则回退池内 Tailscale/穿透端点；
    - 在 **纯蜂窝 / 外部网络** 下直接跳过私网局域网端点，按优先级探活池内 Tailscale / 公网 HTTPS 穿透端点；切回 Wi-Fi 时自动探测并切回低延迟局域网端点；
    - **铁律不变**：任何候选地址切换前**必须先经独立 `@AnonymousProbeClient`（零 Auth、禁重定向）匿名 `GET /api/v1/instance` 严格校验 `instanceId == boundInstanceId`**，不匹配立即中止（零发送 Token）；校验一致后再 `POST /api/v1/auth/verify` 验证会话有效，方原子切换活跃地址并自动原地更新/记住该局域网端点（单飞 + 失败冷却防风暴，401/403 绝不触发切服）。
- **第 3 层 · Tauri 桌面壳（直接启动自动追端口 + 多端点回退）**：
  - [`desktop/src-tauri/src/server_config.rs`](../../desktop/src-tauri/src/server_config.rs) 与 [`desktop/src-tauri/src/main.rs`](../../desktop/src-tauri/src/main.rs)：
    - `server.json` 兼容扩展保存 `instanceId` 与可选 `fallbackUrls`（兼容老格式单 `serverUrl`）；
    - 当用户**直接双击桌面快捷方式**启动（未传 `--server-url`）且已保存主地址探活失败时：① 若为本机回环地址，自动按安全规则读取约定 `runtime-endpoint.json` 并探短备选端口（`8420/18420/28420/38420`）；② 若为局域网 IP，执行轻量 UDP `18421` 发现；③ 仍不可达时尝试已保存的穿透/备用地址；
    - 同样强制先匿名 `GET /api/v1/instance` 校验 `instanceId` 匹配后再导航加载，并确保导航守卫同步跟随实际生效 origin。

---

## 2. `/swarm` 并行执行波次与任务卡拆分（无文件写冲突）

新会话开启 `/swarm` 后，按 **Wave A → 云端 `codegen` → Wave B（严格按文件边界并行，遵守同时活跃 ≤2–3 节奏或按额度可控并行）→ Wave C 终审收官** 顺序执行：

| 波次 / 任务卡 ID | 建议模型 | 工作区 | 独占负责范围（写边界） | 关键交付与产出 |
|---|---|---|---|---|
| **Wave A · `W1-protocol-db`** | **`Neon 高`** | `share` | `api/openapi.yaml`、`server/migrations/0031_*`、`server/internal/store/queries/{tags,suggestions,browse,recommend,stats_top}.sql`、`docs/adr/0060-*.md`、`docs/adr/INDEX.md` | 完成全部协议变更（标签 `scope`/`parentId`/`hidden`/删父 `childPolicy`/`PATCH /tags/{id}`、`SearchSuggestionType.tag`+`parentName`、`TopTag.scope`/`tagId`、`RecommendPrefs.mode`）、Migration `0031`、sqlc 查询与 `ADR-0060`；推分支触发**单次云端 `codegen.yml`** 并回收 `api/sdk.lock` 与 `server/internal/store/db/` |
| **Wave B · `W2-go-tags-net`** | **`Neon 高`** | `share` | `server/internal/{mediawrite,httpapi,store,search}/`（标签/筛选/导入/反代头相关）、`server/cmd/qimeng/`（`listen_fallback.go` + `import-tag-sidecar` CLI）、`_server-common.cmd`、`tools/test_windows_launcher.ps1` | 双域层级标签 CRUD/祖先联动/隐标签/删父 3 策略/子树筛选/FTS 跨类搜索、受控 sidecar 导入 CLI、`listen_fallback` 短候选端口池 + `runtime-endpoint.json` `instanceId` + SSE `X-Accel-Buffering: no` + 单测与 `EXPLAIN` 断言 |
| **Wave B · `W3-go-reco-suggest`** | **`Neon 高`** | `share` | `server/internal/recommend/`、`server/internal/recommendfeed/`、`server/internal/httpapi/{suggestions,recommendations,prefs,stats_top}.go` 与对应测试 | 推荐算法 v2 纯函数（动态自适应门控/分类型 P90 `log1p`/双层时间画像/分池 TF-IDF 多特征亲和/冷却回温/防连刷重排/COS 严格隔离）、3 模式偏好兼容、`suggestions.go` 6 维加权与父→子展开、`top-tags` 分 `tag_id`/`scope` + 单测与基准 |
| **Wave B · `W4-web-all`** | **`Helium 极高`** | `share` | `web/` 全目录 | 筛选面板双域标签切换+树形展开+隐标签开关、详情页作用域锁定标签管理+新建/改父/隐藏/删父 3 选 1 弹窗、常看标签作用域区分、TopBar 搜索框 `tag` 徽标、SettingsPage 精简 3 模式卡片（删 9 滑块）、`T-07` 返回逻辑修复（`AssetDetailPage` `replace: true` / `UpNextList` / `FileOpsButton`）+ Vitest 单测 |
| **Wave B · `W5-android-desktop`** | **`Helium 极高`** | `share` | `android/`、`desktop/`、`server/internal/buildinfo/android-version-code.txt`（递增至 `42`） | Android 双域层级标签筛选/详情管理/删父引导/常看标签、搜索框 `tag` 徽标、Settings 3 模式卡片、`T-08` 多端点池 + Wi-Fi 同 `instanceId` UDP 自愈；Tauri 桌面壳直接启动自动追端口与多端点回退 + JVM/Rust 单测 |
| **Wave B · `W6-mcp-docs`** | **`Helium 极高`** | `share` | `tools/ai_maintenance/`、`tools/test_ai_*.py`、受影响权威文档（`docs/domain/{engagement,filtering,recommendation}.md`、`docs/api/*.md`、`docs/GUIDE_UI.md`、`docs/SECURITY.md`、`docs/ARCHITECTURE.md`、`docs/CAPABILITY_MAP.md`、`docs/HANDOVER.md`、`docs/CHANGELOG.md`、各端 `README.md`、`deploy/README.md`） | MCP 按 `scope` 读层级标签树 & 受控打标（`tools/list` ≤4,500 tokens，规则包版本升级）、更新契约防漂移单测、全量权威文档现态同步与 `check_docs.py` / `check_privacy.py` 零告警 |
| **Wave C · `@verifier`** | **`Neon 高`** | `inherit` | 只读审查全量集成 diff | 按 `AGENTS.md` Review guidelines 逐项阻断审查：迁移安全性与 EXPLAIN、COS 隔离、跨类搜索不漏类、Token 零泄露（Android/Desktop 追端口必须先匿名验 `instanceId`）、Web 返回无循环/无退已删项、代码规模警戒线、文档同步与云端 CI 凭证 |

> **关键集成纪律**：
> - `W2` 与 `W3` 均在 `server/internal/httpapi/` 有文件，但分工文件不重叠（`W2` 改 `tags.go`/`assets*.go`/`events` 头，`W3` 改 `suggestions.go`/`recommendations.go`/`prefs.go`/`stats_top.go`）；若共用 `server/internal/store/recommend_loader.go` 等，先由主控在 Wave A 后核清接口签名再并行派发，零合并冲突。
> - Wave A 完成后**只触发一次云端 `codegen.yml`** 回收 `api/sdk.lock` 与 `store/db/` 合入集成分支，Wave B 全员基于该同一 commit 分叉，避免反复重跑 SDK 生成。

---

## 3. 前置探路精确代码落点速查（零盲搜）

| 模块 | 核心源码路径（已核实存在） |
|---|---|
| 标签表、FTS 与 SQL | `server/migrations/0001_init.up.sql`、`server/migrations/0002_search_fts.up.sql`、`server/migrations/0028_source_character_truth.up.sql`（建表重建范本）、`server/internal/store/queries/tags.sql`、`server/internal/store/queries/browse.sql`、`server/internal/store/queries/search.sql` |
| 标签 API 与写事务 | `server/internal/httpapi/tags.go`、`server/internal/httpapi/assets_filters.go`、`server/internal/httpapi/stats_top.go`、`server/internal/mediawrite/tags.go`、`server/internal/mediawrite/ingest_local_batch.go` |
| 搜索建议 | `server/internal/httpapi/suggestions.go`、`server/internal/store/queries/suggestions.sql`、`web/src/components/shell/TopBar.tsx`、`web/src/hooks/use-suggestions.ts`、`android/feature/search/src/main/java/media/qimeng/app/feature/search/SearchScreen.kt`、`SearchViewModel.kt`、`android/core/model/src/main/java/media/qimeng/app/core/model/AuthorRows.kt`、`android/core/data/src/main/java/media/qimeng/app/core/data/repository/SdkMappers.kt` |
| 推荐算法与偏好 | `server/internal/recommend/{recommend,scoring,weights,types}.go`、`server/internal/recommendfeed/`、`server/internal/store/queries/recommend.sql`、`server/internal/httpapi/{recommendations,prefs}.go`、`web/src/hooks/use-prefs.ts`、`web/src/pages/SettingsPage.tsx`、`android/core/model/src/main/java/media/qimeng/app/core/model/RecommendPresets.kt`、`android/feature/settings/src/main/java/media/qimeng/app/feature/settings/{SettingsViewModel,SettingsCards}.kt` |
| 标签 UI（Web / Android） | `web/src/components/filters/PanelFilters.tsx`、`web/src/components/detail/AssetTagRow.tsx`、`web/src/hooks/{use-tags,use-panel-filters}.ts`、`web/src/pages/RanksPage.tsx`；`android/core/ui/src/main/java/media/qimeng/app/core/ui/component/{QimengFilterSheet,QimengFilterSheetSections}.kt`、`android/feature/detail/src/main/java/media/qimeng/app/feature/detail/{DetailTagSheet,DetailTagEditor,DetailTagOrder}.kt`、`android/feature/all/src/main/java/media/qimeng/app/feature/all/AlbumViewModel.kt` |
| Web 返回逻辑（`T-07`） | `web/src/pages/AssetDetailPage.tsx`（`goNeighbor`）、`web/src/components/detail/UpNextList.tsx`、`web/src/components/detail/FileOpsButton.tsx`、`web/src/lib/navigation-back.ts`、`web/src/lib/navigation-back.test.ts` |
| 端口与全场景网络（`T-08`） | `server/cmd/qimeng/listen_fallback.go`、`server/internal/landiscovery/discovery.go`、`_server-common.cmd`、`android/core/network/src/main/java/media/qimeng/app/core/network/{ServerFailoverCoordinator,DataStoreServerConfigDataSource,ServerConfigDataSource,ServerIdentityProbe,NetworkTransportProbe}.kt`、`android/core/data/src/main/java/media/qimeng/app/core/data/repository/LanServerDiscovery.kt`、`android/feature/login/src/main/java/media/qimeng/app/feature/login/LoginViewModel.kt`、`desktop/src-tauri/src/{main,server_config,probe}.rs` |
| MCP 工具层 | `tools/ai_maintenance/{registry,rules.json,guides,tools_asset,tools_query,tools_ingest_v2,versions,client}.py`、`tools/test_ai_contract_consistency.py` |

---

## 4. 分域验收标准与收官清单

### 4.1 标签与跨类搜索验收
- [ ] `0031` 迁移在空库、旧库（含既有 25 视频标签）及回滚（down）验证全绿；既有 25 标签完整归 `video` 且关联零丢失。
- [ ] 同名标签（如视频 `丝袜` 与图集 `丝袜`）可共存；跨 `scope` 挂标/设父级、树深度 >3、成环均返回 `400`。
- [ ] 挂 `过膝靴` 自动补齐 `长靴` + `高跟鞋`；解绑 `高跟鞋` 联动解绑 `长靴` + `过膝靴`；按父标签筛选正确命中子/孙集。
- [ ] 搜索页搜 `丝袜` / `黑丝` 同时返回视频与图集，点击顶部「视频 / 图片 / 动图」胶囊可准确过滤；隐标签可搜到且不占默认选择器版面；删除有子标签的父标签按 3 策略（隐标签 / `promote` / `cascade`）行为准确。

### 4.2 搜索框补全与推荐算法 v2 验收
- [ ] 输入 `丝袜` 在补全列表中出现去重后的 `丝袜` 及其高频子集（`黑丝`/`白丝`/`过膝袜`）；空态推荐词（`recommend=true`）稳定混入 2–3 条高区分度标签/子集，点击直接走 `q=` 跨类搜索。
- [ ] 推荐算法 v2 纯函数单测锁定：① 同 `seed` 严格可复现；② `cosOnly=false` 与 `cosOnly=true` 物理隔离零污染；③ 无点赞/收藏/关注时显式信号权重自动归并零浪费，有显式信号后自动平滑激活；④ P90 `log1p` 抗极值与 TF-IDF 泛标签抑制生效；⑤ 相邻窗口同作者/同 COS 作品防连刷生效；⑥ 老 9 字段 `recommend_prefs` JSON 平滑兼容；⑦ Web & Android 设置页统一为 3 模式卡片无滑块。

### 4.3 Web 返回 & 全场景网络连通验收
- [ ] Web 重复/相似体检页进入详情反复切换 `1 ↔ 2` 多次后，按一次返回直接回到重复体检页且保留滚动位与筛选；删文件后不退回已删项。
- [ ] Go `listenWithFallback` 占用 `8420` 时确定性依次回退至 `18420/28420/38420` 再兜底随机端口，`runtime-endpoint.json` 含 `instanceId`；SSE 响应带 `X-Accel-Buffering: no`。
- [ ] Android 多端点池单测锁定：① Wi-Fi 断联时按「其他局域网端点 → 短候选端口 → UDP 发现 → 远程回退」自愈；② 任意候选 `instanceId` 不匹配立即中止且**零发送 Bearer Token**；③ 蜂窝下跳过私网直连 Tailscale/穿透 HTTPS 域名；④ 老 `primary/fallback` 配置无损迁移。
- [ ] Tauri 桌面壳单测锁定：无 `--server-url` 且主地址不可达时，本机回环读 `runtime-endpoint.json`/探短候选端口、局域网扫 UDP 并校验 `instanceId` 自动重连。

### 4.4 云端门禁与独立终审
- [ ] 云端 `codegen.yml` 回收 `api/sdk.lock` 与 `store/db/`；
- [ ] 同一 HEAD SHA 取得 `ci.yml`（7/7）、`docs.yml`（2/2）、`security.yml`（全绿）、`ai-api-pilot.yml`（1/1）全部通过；
- [ ] `@verifier` 独立只读审查确认 **0 P0 / 0 P1** 缺陷；
- [ ] 本地运行 `python -X utf8 tools/check_docs.py`（0 错误、0 提醒）与 `python -X utf8 tools/check_privacy.py`（passed）。

### 4.5 合入后生产升级与 sidecar 植入步骤（仅在 PR 全绿合入 `master` 后按用户授权执行）
1. 触发云端 `build-pc.yml`、`build-apk.yml`（`versionCode=42`）、`build-desktop.yml` 并校验产物哈希；
2. 停旧 PC 进程前通过在线快照或冷备保留 `0030` `qimeng.db` 备份；部署新版 PC 服务端完成 `0030 → 0031` 迁移并只读校验 `PRAGMA integrity_check = ok`；
3. 先执行 `qimeng import-tag-sidecar --dry-run` 核对 713 图 + 169 视频（含 `后入→后入式`、`束缚→拘束`、`连体丝袜`）计数，无误后正式执行植入并抽检搜 `丝袜`/`黑丝`/`过膝靴`/`全裸` 跨类命中与标签池隔离；
4. 按设备红线更新 Windows 桌面壳与真机 `NX721J`（严禁触碰 `emulator-5554`），更新 `docs/HANDOVER.md` 与 `docs/CHANGELOG.md` 装机台账，并在本任务书结项后移入 `docs/history/` 归档。

---

## 5. 明确不混入本轮的旁路事项

- **`OBS-2` Android 视频偶发卡顿/rebuffer**：已有独立只读取证报告 `docs/OBS-2-EVIDENCE-20261222.md`（本机暂存未提交），单独按需排查修复，不与本轮大改造耦合。
- **仓外 `shiguang-bot` 仓库待办**：`BL-MCP-4`（重名按大小对齐与评论区线索）及 `bot_recent_groups` 精简模式属外部独立仓库，不在本仓范围。
- **未来 NAS 硬件部署、掉电与 `0600`/`0700` 挂载卷权限验收**：待购置 NAS 硬件后另行验收。
