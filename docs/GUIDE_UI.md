# GUIDE_UI - 当前 UI 交互约束（双端唯一权威）

> 本文只维护**现行交互约束**（一处维护正文，模块 README 只保留代码地图与本端工程契约）。业务规则见 [领域专题](DOMAIN_RULES.md)，协议见 [OpenAPI](../api/openapi.yaml)，视觉与本端实现见 [web/README](../web/README.md) / [android/README](../android/README.md) / [desktop/README](../desktop/README.md)。

**按专题跳转**：[共同约束](#共同约束) ｜ [浏览、搜索与筛选](#浏览搜索与筛选) ｜ [详情、全屏与视频外挂字幕](#详情全屏与视频外挂字幕) ｜ [浏览回顾与相关交互](#浏览回顾与相关交互) ｜ [收藏、历史与我的工作区](#收藏历史与我的工作区) ｜ [作者管理与公开档案](#作者管理与公开档案) ｜ [上传、整理、重复体检与资料目录](#上传整理重复体检与资料目录) ｜ [设置、维护与登录连接](#设置维护与登录连接) ｜ [桌面壳与端特有契约](#桌面壳与端特有契约)

---

## 共同约束

- **分层红线**：UI 只渲染状态和触发逻辑层动作，不直调 API、不复算推荐/统计/匹配/筛选规则。
- **状态与保护**：加载、空态、失败、重试、未保存离开确认与防重复提交按流程成对实现；多步保存按成功步骤记账，失败保留草稿并可重试。
- **原件与缩略图**：原件查看保持原始字节与直链；缩略图是独立 `1024px` 预览。Web 详情直出原图不做 `1024px` 垫底，入口 `pointerdown` 预取元数据，详情按方向预载邻图（≤ `30 MiB` 非视频、`Image`+`decode()`、`AbortController` 取消释放），同源多标签经 `BroadcastChannel` 共享单条 SSE 并在登出/鉴权失效清理。Android 详情图片/动图同样**原图直出、无 `1024px` 垫底、无进度圈遮挡**（仅视频保留缓存海报），静态原图画质 100% 零让步（`≤4096px` GPU 直出、`>4096px` 本地原件 1:1 分块瓦片），动图走 `AnimatedImageDecoder`，状态栏取色上屏后异步采样（详见 [Android 详情原图加载与预取](../android/README.md#详情原图加载与预取)）。
- **共享网格预取**：所有媒体网格（推荐/COS/排行/搜索/相册/作者）拖动与惯性滚动期间均持续加载进视口缩略图，沿滚动方向预取邻近最多 `2×列数`（上限 16、全局 2 并发、仅磁盘预热不占内存不传 `Size.ORIGINAL`，跳过组头与动图原件），窗口变化/离页取消、失焦暂停。
- **标签多选池与双域层级树（ADR-0060，不新建顶层标签页）**：全量标签候选池统一按中文拼音与数字自然序排列（打开/新建排序、点选不重排，TS/Kotlin 平行实现）；仅改造 3 处触点：① **筛选面板**增「视频/图集」池切换（选定媒体类型自动跟随，切回全部可手切），默认仅铺一级根标签、点击展开 2–3 级子集，默认隐去 `hidden` 并附「显示隐藏」开关；② **详情页标签管理**锁定当前资产所属 `scope`（动图归图集池），支持展开勾选、指定父级新建、设为/取消隐标签、调父与删除（有子标签时弹 **3 选 1**：转为隐标签 / `promote` 升级子标签 / `cascade` 连同子孙删除并强提示受影响资产数）；选中子标签提交后同步显示补齐祖先，已挂标签维持关联时间倒序，`×` 立即解绑（连同子孙）；③ **常看标签**按 `tagId`+`scope` 独立显示并加轻徽标区分视频/图集。Android 弹层最高 80% 屏高，底部操作栏固定。
- **跨出处同名角色消歧（D-12，双端）**：相册、收藏、浏览历史与作者集合页角色胶囊，**仅当同一角色名在当前角色候选中跨 ≥2 个不同非空 `sourceName` 时**显示 `角色 (出处)`，否则显示 `角色`；选中时精确联动 `character` 与 `source`，切作者/切分区/点全部时清冲突出处。

---

## 浏览、搜索与筛选

> 代码入口：Web [`HomePage.tsx`](../web/src/pages/HomePage.tsx) / [`AlbumsPage.tsx`](../web/src/pages/AlbumsPage.tsx) / [`SearchPage.tsx`](../web/src/pages/SearchPage.tsx) / [`FourDimFilterBar.tsx`](../web/src/components/filters/FourDimFilterBar.tsx)；Android `feature/home` / `feature/all` / `feature/search`。

- **首页与推荐**：推荐/COS 顶部常驻「换一批」、热榜常驻「刷新榜单」（Android 下拉换 seed 重排，不用“已是最新”解释）；COS 默认走服务端推荐，显式筛选/排序时切游标列表、重置回推荐。Web 顶栏采用三段式流式布局配滑动小胶囊分段导航，窄窗口不碰撞且不遮挡桌面窗口按钮，并提供全局 `Ctrl+K`/`Cmd+K` 命令面板直达各页/动作/搜索。
- **相册与筛选**：标题区分服务端匹配数与已加载数；Web 相册与搜索页采用「顶部紧凑两行轻玻璃筛选栏」（滑动小胶囊切换「分类维度 / 更多筛选」、同行展示已选摘要芯片并可单点 `×` 取消，子面板互斥展开、六行属性收紧为双列 Grid）；Android 筛选弹层将「顺位」「标签模式」行内收拢至对应标题栏、「+ 添加」收进标签工具栏并统一紧凑胶囊间距；提供一键清空全维度与高级筛选；首屏失败顶部提示，续页失败在列表末尾重试并保留已有条目。
- **搜索交互**：
  - 入口/建议/结果三态；结果区固定媒体类型（综合/视频/动图/图片）与分区（全部/常规/COS），切选项回顶、换词重置默认档位，换词期间显示「正在搜索…」遮蔽旧结果，同词切筛选保留列表不闪。
  - **Web 叠加保态与批次翻图（D-21 #1）**：Web 搜索页纳入列表↔详情叠加组（`/app/search`），分区/类型双向同步 URL query（`partition=regular|cos`、`type=video|animated_image|image`，默认「全部/综合」省略，切换使用 `replace` 不污染返回栈）；点卡进详情注入 `{ ids, index, backdrop: '/app/search' }` 批次快照，支持上一件/下一件与统一窗口全屏连看；详情期间冻结搜索串防误重置，返回保留筛选、已加载分页与滚动位置，顶栏提交新词仍重置全部筛选。
  - **文件名展示**：Web 搜索结果卡标题显示完整文件名（单行省略，悬停/读屏可见完整名），普通浏览网格保持 `cosWork` 优先两行；Android 搜索结果缩略图下显示一行短文件名（去扩展名、保留作品编号与组图页码），详情弹窗展示完整名与复制。
  - **搜索补全与标签词（T-05）**：下拉兼容第 6 维 `tag`（跨池同名去重，子标签附「`父名 · 子集`」徽标，顶级显「标签」）；Web / Android 双端空态「推荐搜索」默认请求 **16 条**（多信号个人偏好 + 探索混排，按 `limit` 动态混入可见标签/子集，`limit=16` 混入 4–5 条），保留服务端加权排序并提供「换一批」刷新，点击直接以 `q=<标签名>` 跨类型搜索。
  - **输入框**：Web 长词预留清空与放大镜区、清空保焦点；Android 用 `TextFieldValue` 保 IME 组词，点词丸置尾，非空显 `×` 清空保焦点；仅主页无携词首次进空白入口态自动聚焦弹键盘（`BL-AND-1`）。
- **取消与代际**：挂起查询传播取消不弹失败，返回搜索入口即作废在途旧结果。

---

## 详情、全屏与视频外挂字幕

> 代码入口：Web [`AssetDetailPage.tsx`](../web/src/pages/AssetDetailPage.tsx) / [`components/detail/`](../web/src/components/detail) / [`components/media/`](../web/src/components/media)；Android `feature/detail`（`DetailViewModel` / `ZoomableOriginalImage` / `VideoStage` / `BiliPlayerView`）。

- **文件名与溯源**：Web 详情文件名旁提供单行紧凑「复制文件名」胶囊（COS 资产主标题显示作品名、另行展示完整文件名）；标签胶囊与作者下方**仅展示有效时间（`M-D HH:mm`）**，无有效时间不渲染，不展示来源词（后端 `origin` 字段保留）。
- **无损替换原件（Web）**：详情操作区提供受控「替换原件」，明确提示旧原件移入回收站且保留全部关联，携带 `contentVersion` 乐观锁；遇 `409` 引导一键刷新版本号，成功后刷新详情/列表/回收站/重复体检缓存。
- **统一窗口全屏（Web/桌面方案 A）**：图片查看器与视频网页全屏共用同一 `viewerOpen` 状态——全屏内上一件/下一件遇视频自动进网页全屏，手动开关双向同步（退出一次即回默认尺寸）；视频全屏叠加序号与左右换件按钮，有批次上下文时裸 `←/→`（`PageUp`/`PageDown`）换件、`Shift+←/→` 保留 5 秒快进/退（非全屏或无批次上下文保留 ArtPlayer 原生 `←/→`），目标视频时间轴加载期间显深色过渡层不闪回小窗；Web 已清除全局 `html zoom` 历史放大债，全屏与查看器均工作在 1:1 逻辑像素坐标系。Android 播放器同样提供右上退出全屏、暂停保控制栏与底边悬停唤出。
- **视频双栏与推荐列表（Web）**：双栏宽屏右侧作者与推荐顶/底对齐舞台，推荐列表内部滚动，换批/换资产结束强制归顶（即使缓存复用同对象），并支持宽屏一键收起/展开侧栏进入沉浸宽舞台；详情与历史均不显示左上“已看完”角标（完成判定与续播保留）。
- **视频外挂字幕（三端）**：
  - 菜单合并外挂（服务端 `AssetDetail.subtitles`）与内嵌轨，**`关闭` 恒第一项、外挂在前**，默认选中按服务端 `isDefault`（简中 > 繁中），文案直用服务端 `label`；字幕位置按 ASS `MarginV`/原生定位固定，**控制条显隐不上移字幕**（用户 2026-11-28 否决抬升）。
  - Web/桌面：清晰度/倍速/字幕均为**点击展开的常驻面板**（打开期间控制条不隐藏，支持完整键盘导航与 `Esc` 还焦点）；ASS/SSA 走 `assjs`（外层 `.qm-ass-subtitle-layer` 固定 `z-index:20` 防 `assjs` 重写内联样式被视频盖住），SRT/VTT 走原生 `<track>`，随包字体见 [FONTS](FONTS.md)。
  - Android：Media3 以 `MediaItem.SubtitleConfiguration` 挂轨；视频尺寸回调且离开 IDLE 前先 `INVISIBLE` 隐藏 `SubtitleView` 防首帧字号放大 3~4 倍；视图级字体备用链见 [FONTS](FONTS.md)。

---

## 浏览回顾与相关交互

> 代码入口：Web [`DataPage.tsx`](../web/src/pages/DataPage.tsx) / [`BrowsingReviewPage.tsx`](../web/src/pages/BrowsingReviewPage.tsx) / [`use-browsing-review.ts`](../web/src/hooks/use-browsing-review.ts)；Android `feature/stats`。

- **定位与窗口**：数据页以“浏览回顾”取代旧“此刻发现”；Web/桌面展示首访/回访/浏览内容/活跃天数摘要与环比徽标，进报告页保留 `7/30/90天/全部` 窗口并采用 `← 数据` 顶部返回头；Android 数据主页保留入口不预取，详情按所选窗口加载并同步环比徽标、探索/回访占比条与默认峰值活跃时段。所有计数均直用服务端值，失败单独重试且不伪造零记录或兴趣升降。
- **24 小时浏览时长卡与近 90 天热力图**：总时长 + `00/06/12/18` 刻度 + 24 列互斥类型堆叠柱（蓝图片/黄视频/绿动图）+ 图例，默认选中峰值小时并标峰值徽标；悬停/点击（Web 支持左右/`Home`/`End`）查小时停留与 open 次数（注记为详情停留非播放时长）。Web 报告页另含近 90 天日历热力图与探索/回访占比条。
- **兴趣变化卡片**：纯卡片按 `changePoints` 正负分「更多关注 / 较少关注」（空组隐藏、保服务端顺序）；默认显名称、类别与份额增减，展开见上/本期份额、次数与百分点（可多关联）。
- **数据页图表、库健康与榜单**：Web 统计活动与库存分区，含四视角趋势图（浏览播放/类型/常规·COS/停留）、媒体库概览（类型/来源 × 数量/空间）、浏览分布环图（类型/来源）、库健康进度条（已看/未看/作者/标签/待整理）、互动与入库增长卡（`all` 切全量文案）、常看 Top 5（次数/时长直达详情），标签榜支持双域（全部/视频/图集）快筛，作者总览显真实文件数与关注态；Android 主页独立展示「库健康与互动」卡（旧服务端缺省隐藏），分布详情聚焦类型与来源构成不再重复展示，**绝不在 Android 放服务端硬件监控**，折线图无水平网格线；浏览事件确认后失效统计/排行/历史与回顾缓存。

---

## 收藏、历史与我的工作区

> 代码入口：Web [`MinePage.tsx`](../web/src/pages/MinePage.tsx) / [`use-mine-workspace.ts`](../web/src/hooks/use-mine-workspace.ts)；Android `feature/favorite` / `feature/history`。

- **Web「我的」**：保留关注/收藏/历史三 Tab 与原分页/排序，Tab、收藏四维筛选（复用相册 `FourDimFilterBar`，传 `favorite: true`）与历史 `q` 写 URL 并用 `replace` 替换条目；点收藏/历史卡片进详情注入 `{ ids, index, backdrop: '/app/mine' }` 批次快照与底衬保态，支持上一件/下一件且返回保 Tab/筛选/滚动位。历史筛选明确仅查已加载文件名，筛选期间停自动续页、提供手动加载更多。
- **Android「我的」**：按我的内容 / 影库与连接 / 使用偏好 / 关于分组卡面，库存计数归属当前库、未取得显缺省，登出须确认。

---

## 作者管理与公开档案

> 代码入口：Web [`AuthorsPage.tsx`](../web/src/pages/AuthorsPage.tsx) / [`CreatorProfilePage.tsx`](../web/src/pages/CreatorProfilePage.tsx) / [`CollectionPage.tsx`](../web/src/pages/CollectionPage.tsx)；Android `feature/author`。

- **作者管理**：常规作者支持新建/改名/别名/来源编辑（来源=获取渠道，不参与作品匹配；先读后开放整体替换、保存中禁重入、失败留草稿、脏草稿关闭须确认）/关注/删除（保留媒体文件）；COS 作者由目录派生，仅浏览与关注。提供加入较早/较晚排序（清单作者按 `txtOrder`，未入清单按创建时间与 ID 稳定排置后）。列表按可见项懒读认证头像（Android 复用会话缓存，加载中圆形占位、确认无图才显首字）。
- **作者公开档案**：直接融入原作者作品集合页（不增底部 Tab），普通/COS 均独立维护网络档案且不覆盖 TXT/目录身份。主卡显头像、身份、X 简介（有译文默认中文，右侧切原文）、关注与本地文件数；详细资料进独立只读子页，统一分 **X 资料 / 基础资料 / 账号来源 / 作品订阅** 四块各自独立编辑（脏草稿离开确认、revision 冲突保护、刷新生成待审候选不自动覆盖人工字段）。
- **本地作品与作者新作**：下方分本地作品与作者新作两区；Web 作者集合页角色/作品（含 D-12 消歧出处）与类型筛选双向同步 URL 查询串（`replace` 替换，保留 `authorId`/`section`，切作者/标签自动不继承旧参数），点卡进详情传入 `{ ids, index }` 批次导航支持上一件/下一件且返回保留筛选；完整内容榜同步传入 `{ ids, index }` 并依赖 URL `rank`/`?range=` 返回保态。新作仅消费显式配置的作品发布专用 RSS/Atom 订阅（默认 3 条可展开，外链打开原帖），区分无源/关闭/未检查/失败/空记录，不自动下载作品。

---

## 上传、整理、重复体检与资料目录

> 代码入口：Web [`LibraryUploadPage.tsx`](../web/src/pages/LibraryUploadPage.tsx) / [`LibraryFilesPage.tsx`](../web/src/pages/LibraryFilesPage.tsx) / [`DuplicatesPage.tsx`](../web/src/pages/DuplicatesPage.tsx) / [`BackupImportExportPage.tsx`](../web/src/pages/BackupImportExportPage.tsx)；Android `feature/upload` / `feature/manage`。

- **上传工作台（双端）**：按位置/可选作者关联/添加文件/任务结果分卡，作者关联默认折叠不丢草稿；仅向已知启用库入队，未确认已有作者身份的自由输入阻止入队。Web 同卡提供重复策略 `duplicatePolicy`（`skip` 默认 / `allow` / `reject`），命中跳过时提示且不改写已有资产或写归档副本；清理已结束任务不删媒体；刷新重选文件校验名称/大小/mtime；持久化失败明示风险并可仅重试本地存储。
- **Android 归档上传**：保留 SAF（先预览改名再传）与系统分享（直传）；归档一键上传确认框明示 PC/NAS 确认入库后删除手机归档副本（回环调试地址保留；文件变化/清理失败保留并提示，不重传）；单任务取消持久化成功后展示“已取消”且不级联取消后续任务。
- **数据管理与整理**：Web 上传与已入库整理（`/app/maintenance/files/browse`，200 条手动续页、批量仅作用于已加载项）分离；上传/作者管理小返回按 `from` 参数回到来源工作区。库注册与扫描分步记账，停用/移除先确认影响；来源词表/镜像读取失败不开放保存并带未保存离开保护；Android 词表维护直连 `/api/v1/sources/custom-groups` 并以**客户端草稿修订号**（`readGeneration` 请求代际 + 本地 `draftRevision`，非服务端乐观锁）保护保存后静默回读。
- **重复文件体检（Web `/app/maintenance/duplicates`，可从服务与维护或数据管理进入）**：已纳入 `AssetOverlayGroupLayout` 叠加组保态（`BL-DUP-1`），顶部提供「同指纹重复（SHA-256）」「相似图候选（dHash/pHash）」「已允许（忽略列表）」三标签页并同步 URL `?tab=exact|similar|ignored`（保 `from=service`，支持左右/`Home`/`End` 键盘切换）。进入详情时透传 `{ ids, index, backdrop: '/app/maintenance/duplicates' }` 与查询串（`BL-DUP-2`），支持组内上一件/下一件连续翻看与返回保滚动/筛选/页数；卡片提供受管「并排对比」弹层（接入 LIFO 关闭栈）与「允许整组（忽略）」，成员超过 2 项时非锚点行提供「仅允许此对」，「已允许」页支持作用域筛选与一键「撤销允许」（`BL-DUP-3`）：
  - **同指纹重复（D-11）**：按非空 SHA-256 分组展示可回收空间、库类型筛选、统计与外挂字幕摘要；**严禁跨 `library.kind`（常规↔COS）合并**，混合组仅允许同类型子集合并；合并须人工单选主保留项并二次确认，带幂等键，副本移入回收站。
  - **相似图候选（Phase 6 D-13 只读审阅）**：展示 `PerceptualHashProgress` 补算进度（含算法版本、待算与缺 1024px 缩略图计数）及超 50,000 上限截断警示；支持库类型、媒体类型、三档预设（严格 `d≤4,p≤6` / 标准 `d≤8,p≤10` / 宽松 `d≤12,p≤14`）与 `includeExact` 开关，`limit=30` 有界分页；组卡展示汉明距离范围、跨库类型只读警示、推荐保留锚点置顶+「建议保留」徽章、直出 1024px 签名 `thumbUrl`、分辨率/体积/短 SHA-256/统计与外挂字幕（D-19）；严禁自动删重或跨指纹合并，提供「查看详情 / 替换原件」与同 SHA-256 组一键跳转「同指纹重复」引导。
  - **已允许（忽略列表，BL-DUP-3）**：只影响体检展示，绝不修改或删除真实资产；任意一方无损替换递增 `content_version` 或删除后自动失效，撤销允许后立即恢复命中。
- **资料目录边界（Phase 1 收口）**：Web「作者资料与归档」仅保留「作者 TXT」与「上传归档」两项（兼容 `当前/作者资料` 与旧平铺目录，不再做跨端 `qimeng_backup.json` 同步）；Android 仅保留独立的「上传归档文件夹」与「作者 TXT 导入」（跨端备份与设备结果包入口已退役）。

---

## 设置、维护与登录连接

> 代码入口：Web [`SettingsPage.tsx`](../web/src/pages/SettingsPage.tsx) / [`MaintenancePage.tsx`](../web/src/pages/MaintenancePage.tsx) / [`StorageDetailsPage.tsx`](../web/src/pages/StorageDetailsPage.tsx) / [`ClientErrorsPage.tsx`](../web/src/pages/ClientErrorsPage.tsx)；Android `feature/settings` / `feature/manage` / `feature/login`。

- **设置页**：Web 界面与推荐偏好并排，界面卡内置实时同步的「深色 / 浅色」滑动胶囊开关，预留缩略图长边弱化标注暂不生效，底部「保存设置」主按钮与危险描边「退出登录」分离；保存期允许继续编辑不覆盖新草稿；**双端推荐偏好统一为 3 个语义模式卡片（智能推荐 `smart` 默认 / 精准对味 `focused` / 探索发现 `explore`，彻底移除 9 个小数滑块）**；扫描自动/手动切换即提交，撤下业务大小上限、冗余缩略图档位与快照调度卡。Android 外观页纵向单选并保返回滚动位。
- **Web 维护页与统一返回头**：实时系统监控卡（运行时长/流量只读 `appRxBytes/appTxBytes`/CPU/内存/存储）**固定在页顶便于直视**；指纹（`hashBackfill`）与感知哈希（`phashBackfill`）100% 空闲时收起为紧凑就绪条，活跃时展开进度、限速/版本、待算与缺缩略图计数；下方收拢 5 个高频维护入口（上传/数据管理/重复体检/回收站/客户端异常，附状态徽标）。重复体检与客户端异常（`/app/maintenance/client-errors` 含日志级别快筛与诊断包时间线/JSON 下载）顶部标签升级滑动胶囊并保留 `tablist`/`?tab=` 契约；维护/榜单/回顾/编辑子页统一标题上方 `← 上级页` 返回头；原 `local-sync` 与「维护任务中心」已拆除。
- **Android 缓存与数据管理**：按入库与整理 / 词表与关联 / 缓存与同步分组；缓存管理页分卡展示本机缩略图缓存（512MB–10GB + 预取进度 + 清空）与原图临时缓存（关闭 / 512MB–4GB + 独立清空，视频绝不落盘），保留离线事件待传计数与手动补传。
- **Android 登录与多端点连接（T-08）**：纯客户端连接模式，优先探最近成功地址再广播 IPv4 局域网，单候选自动填入、多候选供选。设置页「服务器连接」升级为**同实例多端点管理列表**（`lan`/`tailscale`/`tunnel`/`custom`）；Wi-Fi 断联按「其他局域网端点 → 短备选端口 `8420/18420/28420/38420` → UDP `18421` → 远程端点」自愈，蜂窝跳过私网直连远程，任何切换必先匿名校验 `instanceId`（零发 Token、401/403 不切服，详见 [Android 说明](../android/README.md#登录与局域网连接)）。

---

## 桌面壳与端特有契约

- **Web 统一返回与弹层关闭栈（BL-NAV-1 / T-07）**：`ImageViewer`、`FullscreenTransition`、`VideoPlayer` 网页全屏、`ConfirmDialog` 与并排对比弹层共享 `overlay-dismiss` LIFO 关闭栈；`Esc`、侧栏返回与桌面壳侧键/快捷键统一遵循「先关顶层弹层 → 壳内 `navigate(-1)` → 逻辑父路由兜底」。**详情页 `goNeighbor` 上一件/下一件统一使用 `replace: true`**（重复体检/列表中往返对比 `1 ↔ 2` 任意次，按一次返回直回上级列表）；`UpNextList` 跳转折叠连续乒乓循环（`A→B→A` 不无限堆叠）；删文件后走统一 `performAppBack` 并跳过已删条目（不退回已删项）。叠加组底衬及列表 `POP` 返回均保留滚动位。
- **Android 导航与桥接**：常驻层与跳板路由隔离四 Tab 0ms 瞬切状态，pushed 覆盖页统一配不透明主题底幕以安全启用平滑进退场转场与系统预测性返回手势（`enableOnBackInvokedCallback`），悬浮胶囊底栏空白区消费触摸防穿透；复杂自绘 View 经 `AndroidView` 桥接属 ADR-0014 例外须记交付清单，禁搬旧 Kotlin 页面；职责定位见 [Android 维护定位](../android/README.md#维护定位)。
- **Tauri 桌面壳**：共享 Web UI 与 ArtPlayer（ADR-0036 libmpv 已废弃）；修改 Web `TopBar` 必须核对 [desktop/README](../desktop/README.md) 的 `titlebar.js` 动作属性、鼠标侧键/`Alt+←/→` 导航契约与旧壳兼容契约。

## 验证与维护

视觉改动核对 token/主题与受影响页面，交互变化覆盖加载/失败/重试/返回路径；新交互直接原位更新对应小节，不向文末追加覆盖补丁。
