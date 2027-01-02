# 推荐与排行

> 本专题是领域规则正文；[领域目录](../DOMAIN_RULES.md)保留原 §编号。2026-12-25 经用户拍板授权（[ADR-0060](../adr/0060-双域内置层级标签与动态自适应推荐.md)），§1 推荐算法由旧 10 维静态公式原位升级为**动态自适应推荐算法 v2 + 3 模式精简 + COS 物理隔离**；以下系数与常量须同步 `server/internal/recommend/`，未经用户明确要求不得改变。
> **代码落点**：`server/internal/recommend/{recommend,types,weights,scoring,affinity,rerank}.go`（纯函数无 IO）、`server/internal/recommendfeed/page.go`、`server/internal/ranking/`、`server/internal/discovery/`、`server/internal/store/recommend_inputs.go`、`server/internal/httpapi/{recommendations,rankings,recommend_cache,recommend_prewarm,prefs}.go`。

| 关注点 | 跳转章节 |
|---|---|
| v2 动态自适应核心机制、公式与常量 | [1.1 核心评分结构与常量](#11-核心评分结构与常量) |
| 显式信号密度自适应门控与权重归并 | [1.2 显式信号密度门控](#12-显式信号密度门控零浪费重分配) |
| 3 语义预设模式与旧 9 字段兼容映射 | [1.3 三模式预设与兼容映射](#13-三模式预设与旧-9-字段兼容映射) |
| 防连刷重排、COS 隔离、顺序快照与并发 | [1.4 排序后处理与隔离不变量](#14-排序后处理与隔离不变量) |
| 输入装载、性能边界与历史基准参考 | [1.5 冷启动原则](#15-冷启动原则) / [1.6 输入装载策略与性能边界](#16-输入装载策略与性能边界) / [1.7 短页与续页](#17-短页与续页) |
| 排行榜口径、旧端兼容与执行策略 | [2. 排行榜](#2-排行榜) / [排行执行策略与性能边界](#排行执行策略与性能边界) |

## 1. 推荐算法 v2（动态自适应引擎 + COS 物理隔离）

### 1.1 核心评分结构与常量

推荐引擎纯函数（`server/internal/recommend/`，零 IO）对当前候选池独立计算基础分，再叠加确定性扰动与每日展示惩罚：

```text
baseScore = explicitScore × w.explicit
          + implicitScore × w.implicit
          + affinityScore × w.affinity
          + rewarmScore   × w.rewarm
          + discoveryScore × w.discovery
          + freshnessScore × w.freshness

score     = baseScore + randomFactor(AssetID, seed) × w.maxRandom − 0.8 × shownToday
```

1. **分 `media_type` P90 `log1p` 分布归一化（抗单条极值压扁）**：
   - 按 `video` / `image` / `animated_image` 三个桶分别收集正值有效互动量 `effectiveEngage`（`open + play`）与有效停留秒数 `effectiveDwell`，实时计算桶内 **P90 顺序统计分位**（下取整索引，最小下限 `0.10`，低于 `0.35` 历史底色避免压扁存量单次行为桶；无正值样本时的安全正兜底：`engage=1.0`，`dwell` 为视频 `60.0s` / 静图 `15.0s` / 动图 `20.0s`）；
   - 执行 `min(log1p(x) / log1p(p90), 1.0)`；`implicitScore = 0.60 × engNorm + 0.40 × dwlNorm`（桶内无 dwell 样本时退化为 `engNorm`）。
2. **双层时间兴趣画像（捕捉口味变迁 + 兼容 legacy 历史）**：
   - 带精确 `day` 的行为按 **30 天半衰期**（`exp(-ln2 × ageDays / 30)`）指数衰减，且单条下限不低于历史底色 **`0.35`**；设全池近期带日操作占比为 `recentRatio`，则 `shortBoost = 1 + 0.50 × recentRatio`，权重为 `0.35 + (decay - 0.35) × shortBoost`；
   - 无精确 `day` 的历史迁入事件差值（`Stats - DatedEvents`）保留 **`0.35`** 长期底色下限。
3. **显式信号与综合喜爱度 `itemLove`**：
   - `explicitScore = min(1.0, 0.55×isFavorite + 0.35×log1pNorm(likeCount, p90Likes) + 0.35×hasFollowedAuthor)`；
   - `itemLove = min(1.0, implicitScore + explicitScore × (0.25 + 0.35 × gate))`（`gate` 见 §1.2）。
4. **多特征统一亲和引擎（`affinity.go`，留一法防自回声）**：
   - **分池 TF-IDF 层级标签**：按标签 `scope`（`video` / `image`）分别统计文档数 `N_scope` 与标签文档频次 `df`，计算 `IDF = log(1 + N_scope / (1 + df))`；若同一资产同时挂载父标签与其子/孙标签，祖先标签权重乘以 **`0.45`**（防服务端写时补祖造成双计）；
   - **6 维动态置信度融合**：同步构建标签（权重 `1.00`）、角色（`0.90`）、常规作者（`0.95`）、出处（`0.75`）、COS 作者（`1.00`）、COS 作品（`0.95`）亲和表；各维用拉普拉斯先验平滑 `m = 3.0`（留一扣除自身 `selfLove`）、置信度 `peerObs / (peerObs + 2.0)`，按资产**实际拥有的有效特征置信度**动态加权平均；最后除以 `max(maxRaw, 0.25)` 归一至 `[0, 1]`。
5. **冷却回温曲线（`rewarmScore`）**：
   - 从未浏览：`0.45`；
   - 刚打开 `< 12h`：轻度冷却线性过渡 `0.05 → 0.20`；
   - `12h–3d`：线性回升至 `0.45`；
   - `3d–30d` 经典回温窗口：`min(1.0, 0.45 + 0.55 × itemLove)`；
   - `> 30d` 怀旧缓衰减：`0.40 + 0.35 × itemLove × exp(-ln2 × (ageDays - 30) / 90)`。
6. **发现、新鲜度、扰动与每日惩罚**：
   - `discoveryScore = 1 − min(viewCount / 5.0, 1.0)`；
   - `freshnessScore = exp(-ln2 × ageDays / 14.0)`（按首次入库 `created_at` 计算）；
   - `randomFactor = (FNV-1a32(AssetID) xor seed) & 0xFFFF / 65535`（严格确定性可复现，**禁止真随机**）；
   - `dailyPenalty = 0.8 × shownToday`（今日已被推荐展示次数，零点自然归零）。

### 1.2 显式信号密度门控（零浪费重分配）

设候选池中具有任一显式信号（收藏、点赞 > 0 或关联作者已关注）的资产数为 `explicitActiveCount`：

```text
gate      = min(1.0, explicitActiveCount / 20.0)
effExp    = profile.explicitWeight × gate
reclaimed = profile.explicitWeight × (1.0 − gate)
effImp    = profile.implicitWeight + reclaimed × 0.40
effAff    = profile.affinityWeight + reclaimed × 0.60
```

当全库收藏/点赞/关注极稀疏时，未激活的显式槽位权重自动归并给隐式行为（40%）与多特征亲和（60%）；随着未来显式反馈积累，显式槽位自动平滑抬升至 100%，无需人工改代码。

### 1.3 三模式预设与旧 9 字段兼容映射

协议 `RecommendPrefs` 以 `mode: 'smart' | 'focused' | 'explore'` 为核心（默认 `smart`，Web 与 Android 统一为 3 张模式卡片，彻底移除 9 个小数滑块）：

| 模式 | 语义 | explicit | implicit | affinity | rewarm | discovery | freshness | maxRandom | 防连刷窗口 / 强度 |
|---|---|---:|---:|---:|---:|---:|---:|---:|---:|
| `smart`（默认） | 智能推荐：近期+长期均衡 + 经典回温 + 适度探索 | 0.18 | 0.20 | 0.28 | 0.14 | 0.14 | 0.06 | 0.18 | 7 / 0.18 |
| `focused` | 精准对味：强化近期高回看/长停留的标签/角色/作者亲和 | 0.22 | 0.26 | 0.34 | 0.10 | 0.05 | 0.03 | 0.08 | 6 / 0.12 |
| `explore` | 探索发现：大幅降低已常看权重，挖掘未看冷门与最新入库 | 0.10 | 0.06 | 0.20 | 0.12 | 0.36 | 0.16 | 0.28 | 8 / 0.24 |

- **存量兼容**：`kv_settings.recommend_prefs` 中遗留的旧 9 权重 JSON 或旧客户端仅传 9 字段时，经 `MapLegacyWeightsToMode` 平滑映射：`discovery ≥ 0.25 || maxRandom ≥ 0.35 → explore`；否则 `engagement ≥ 0.16 || recency ≥ 0.20 → focused`；其余 → `smart`。`GET /api/v1/recommendations/prefs` 同时回显生效 `mode` 及代表性已弃用数值字段保证旧客户端不崩，`PUT` 持久化精简 `{"mode":"..."}`。

### 1.4 排序后处理与隔离不变量

1. **COS 100% 物理隔离**：常规流（`cosOnly=false`）与 COS 独立页（`cosOnly=true`）的候选集、P90 分位、TF-IDF/亲和画像与顺序快照缓存键（`cosOnly` 入键）完全分离，**零交叉污染**。
2. **严格确定性可复现**：同 `(revision, day, seed, mediaType, cosOnly, mode)` 逐位可复现；`seed > 0` 时按桶首最高分 `0.05` 跨度执行确定性桶内打散（ADR-0045）。
3. **滑动窗口防连刷重排（`rerank.go`）**：在前瞻上限 **`32`** 条的池内贪心选取 `score − min(weight × overlap, 0.45)` 最高项（同分保序，惩罚上限 `0.45 < 0.8` 确保不压倒每日展示惩罚）；对滑动窗口（6–8 条）内重复出现的同作者 / 同 COS 作品 / 同角色 / 同出处施加距离递减惩罚（重叠上限 `2.0`）。
4. **视频/图片自然比例交错**：按剩余数量比例确定性交错取视频/图片，避免连续同类型分段。
5. **每日展示计数与顺序快照（ADR-0046）**：缓存键 `(revision, day, seed, mediaType, cosOnly, mode)`，最多 32 流 / 100,000 ID / 60s TTL，命中仅更新 LRU 不延长 TTL；单飞 `DoChan` + 并发冷算上限 `min(2, GOMAXPROCS)`，等待者取消不中止共享计算，结构变更推进代次阻止迟到回填；仅对实际返回项经 `recommendfeed.DailyShownWriter`（异步 `50ms` / `4,096` 键合并批量写事务，`CloseDailyShown()` 关服排空）累计 `shownToday`，`recommendPrefs` 配 30s 进程内短缓存（`PUT` 写后立即失效）。启动预热 App `seed=1` 与 Web `seed=0` 常规流（共用本轮输入及 `Prepared` 对象），预热不写展示计数。

### 1.5 冷启动原则

无历史时 `rewarmScore=0.45`、`discoveryScore=1.0` 保证未看内容不被忽略，新入库靠 14 天半衰期新鲜度获曝光，视频/图片交错与防连刷重排保障首屏多样性；一旦产生少量 `open`/`play`/`dwell` 或显式收藏/点赞/关注，亲和引擎与密度门控自动随数据演化。

### 1.6 输入装载策略与性能边界

`store.LoadRecommendationInputs` 负责只读输入装载（`recommend` 保持零 IO，并通过 `errgroup` 并行拉取多张只读子表与优化纯函数零额外分配）：同步读取候选元数据、收藏态、累计与按日行为 `DatedEvents`、层级标签 `TagDetails`（含 `id`/`scope`/`parentId`）、角色、作者（含 `author_type` 与关注态）及 `shownToday`。默认宽流保留顺序聚合；显式 `mediaType`/`cosOnly` 候选不超过总数一半时走候选索引窄查询，空候选不读标签。策略选择仅依据规模观察，实际查询仍重新校验启用库/媒体/COS 资格（ADR-0044）。

```bash
# 在 server/ 目录复跑推荐 v2 不变量测试与基准（合成数据）
go test ./internal/recommend ./internal/recommendfeed -count=1
go test ./internal/store -run TestRecommendInputs -count=1
```

<a id="17-算法评估与本轮调整"></a><a id="下标排序与限量混合2026-10-20-后续优化"></a>
> **历史基准参考**：v1 时代（2026-10）的 2 万合成候选装载/双 seed 预热/顺序快照对照基准见 git 历史；v2 引入 `DatedEvents`/`TagDetails`/6 维亲和与防连刷重排后的真实大库与目标 NAS 硬件耗时需另行实测。

### 1.7 短页与续页

推荐和排行响应恒带 `X-Qimeng-Next-Offset`：非负值是下一段原始顺序偏移，`-1` 表示到底。页摘要复核可能移除并发失效条目，短页/空页仍须按头续页；客户端按 `assetId` 去重。Android 首页默认 COS 流传 `cosOnly=true`，应用显式筛选/排序时切资产游标列表。

## 2. 排行榜

### 此刻发现（旧客户端兼容）

该区域已由[浏览回顾](statistics.md#浏览回顾独立于推荐和排行)取代，新 Web/桌面与 Android 数据页不再调用；弃用接口 `/discoveries` 仅保留给已安装旧客户端。

### 周期热度榜

- 热度 = **窗口内** `open + play`（取 `asset_daily_stats` 日物化表）+ 窗口内点赞（取 `likes` 表），降序；`period=all` 为全量累计；非 `all` 仅保留窗口热度 > 0 资产；同分按 `assets.mtime` 降序。
- 周期：日 / 周 / 月 / 季（近 90 天）/ 年 / 总。排行不使用个性化推荐。

### 排行执行策略与性能边界

`ranking.LoadPage` 编排只读取数、`recommend.RankTop` 最小堆选前 `K = offset + limit + 1` 项与页摘要装载（总榜投影热度键、周期榜聚日物化表，辅助空间 `O(K)`）。响应 `viewCount`/`playCount` 仍为累计值，不写展示计数，并发变更允许短页。

```bash
go test ./internal/recommend -run 'TestRank' -count=1
go test ./internal/ranking ./internal/store/db -run 'TestPage|TestRanking' -count=1
go test ./internal/httpapi -run TestRankings -count=1
```
