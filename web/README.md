# web/ — React Web/PWA

> 本端开发入口；全局规则按 [AGENTS](../AGENTS.md) 读取。交互查 [GUIDE_UI](../docs/GUIDE_UI.md)，视觉改动读本文设计语言/分层；背景按需查 ADR-0008/0031。

数据页“浏览回顾”提供个人浏览摘要，通过`/app/data/review?range=...`进入探索/回访、兴趣变化和活跃时段报告，独立于首页推荐与周期榜。统计通过`useBrowsingReview`调用生成SDK，与统计共用缓存失效根；切窗口各自缓存，失败不伪装零记录。搜索、扫描和全屏约束见[UI指南](../docs/GUIDE_UI.md#浏览回顾与相关交互)。网页全屏沿用html zoom倒数补偿。
报告优先呈现参考图式的浏览时长卡：当前窗口、大号时长、24列类型堆叠柱形、顶部小时刻度与底部图片/视频/动图图例。悬停/点击或键盘左右/Home/End可读小时精确停留与open次数；类型时长从服务端返回。兴趣变化采用无图形、无图标的简洁卡片，按服务端changePoints正负分为更多关注/较少关注，组内保留返回顺序，无项目的组不显示。名称、作者/标签和份额增减为默认内容；每卡通过详情/收起独立展开上期/本期份额、浏览次数及百分点，支持键盘与展开语义。仅消费紫青/玻璃主题token，不改公式或另选榜单。

搜索页复用 `GET /assets` 的 `q` 语义（共享 Go 搜索层，客户端不重写匹配规则）；搜索结果标题取完整文件名（含作品编号/组图页码）并单行省略，普通浏览网格保持 cosWork 优先两行。换搜索词时以 settledQ 遮蔽旧词占位结果并显示「正在搜索…」，同词内筛选/分区切换保留 keepPreviousData 不闪；详情完整文件名由 `components/detail/AssetFileName` 展示与复制。


## 视频外挂字幕（2026-11-28）

播放器字幕数据源 = 详情响应 `AssetDetail.subtitles`（服务端按「5  字幕」目录约定解析的 sidecar 轨，
签名 URL 与视频直链同款，`fetch` 原样请求即可）。控制条「字幕」菜单把外挂轨与内嵌轨合并：`关闭` 恒第一项、
外挂在前，有中文外挂轨时默认选中。清晰度/倍速/字幕均为点击展开的常驻面板（再次点击、点选项、点面板外
或 ESC 关闭；面板打开期间控制条禁止自动隐藏），不再用 ArtPlayer 随 hover 收起的官方 selector；面板支持
键盘（Enter/Space 打开，↑↓/Home/End 移动，Enter/Space 选中，Esc 关闭并还焦点，Tab 移出收起）。
渲染分工：ass/ssa 走 `assjs`（纯前端 ASS 渲染，按脚本样式/定位/描边/黑边条绘制，不降级成 VTT 文本），
画布外层 `.qm-ass-subtitle-layer` 固定 z-index=20——不能把 z-index 写在 assjs 的 `.ASS-box` 上，它每次
resize 都用 cssText 重写内联样式会把 z-index 抹掉，画布掉到 `<video>`(z-index:10) 之下就会“完全不显示”；
srt 只把时间轴逗号换成点后以 blob `<track>` 交给浏览器原生渲染，vtt 原样。字幕位置按 ASS `MarginV`/
原生定位固定，控制条显隐不移动字幕（用户 2026-11-28 否决上移方案；条子可见时压住底部字幕可接受，
自动隐藏后原位置可见）。`assjs` 是新增运行时依赖（MIT，零传递依赖），仅本文件消费；专业限制见
CAPABILITY_MAP「外挂字幕」行。

字幕字体随包分发：`public/fonts/` 下 Noto Sans SC Bold（4.3 MB woff2）与 Liberation Sans Bold，`styles/subtitle-fonts.css` 用 @font-face 把家族名 `Microsoft YaHei`/`微软雅黑`/`Arial` 指过去，`lib/external-subtitles.ts` 的 `ensureSubtitleFonts()` 在 assjs 构造前 `document.fonts.load` 预载。许可、SHA-256、覆盖范围与已知差异见 [FONTS](../docs/FONTS.md)。

## 技术栈（定论，禁止擅改）

React + Vite + TypeScript(strict) + Tailwind CSS 4 + shadcn/ui + TanStack Query + PWA 插件。
动效零 JS 库（全 CSS / 原生 View Transition API，ADR-0031）。

## 设计语言（ADR-0031「绮梦流光 · Aurora Glass」，2026-10-02 起）

- **暗色优先**：无手动选择时默认深色（不再跟随系统）；浅色是完整度相同的「晨雾玻璃」变体。
  主题默认值在 `index.html` 首帧内联脚本与 `lib/theme.ts` 双写，改动须两处同步。
- **视觉规范源 = `src/tokens.css`（token 体系 v2）**：画布极光（`--qm-aurora`）、玻璃材质组
  （surface/strong/soft + glass-blur/saturate + glass-highlight）、文字四级、主色三件套、图表五色、
  阴影/圆角/动效时长/缓动/层级全 token 化；shadcn 主题变量在 `src/index.css` 从 `--qm-*` 反向桥接
  （shadcn ← qm 单向）。组件**只准消费 `--qm-*`**（旧名兼容别名仅供存量代码，新代码禁用）。
- **主题样式层 = `src/styles/glass.css`**（v1 `prototype.css` 已删）：类名契约与组件 DOM 不动，
  改视觉只动这个文件；backdrop-filter 不支持时经 `@supports` 整组退化为不透明面板（布局零变化）。
- 全局 `html { zoom: 1.1 }` 及其三处补偿（radix popper wrapper / 图片查看器 `--zoom-inverse` /
  `:fullscreen zoom:1`）是 load-bearing 实证修复，改动 zoom 须同步 glass.css 内注释标注的互指点。

## 分层纪律（铁律）

```
src/
├── api/        # make sdk 生成的客户端（禁止手改）
├── hooks/      # TanStack Query hooks：全部数据获取在此层
├── components/ # 纯渲染组件：禁止 import api、禁止业务规则
├── tokens.css  # 设计 token（颜色/玻璃材质/间距/圆角/动效/层级），组件只引用变量
├── styles/     # 主题样式层 glass.css（类名契约的视觉实现）
└── pages/
```

- 组件内出现 `fetch/axios/api.` = 违规
- `tests/architecture.test.ts` 随 `npm test` 用 TypeScript AST 自动检查 pages/components 的运行时 API 导入与直接请求；SDK 纯类型导入和非 API 组件懒加载允许。Node 源码检查/桌面契约测试位于 tests/，由 tsconfig.node 类型检查，不向浏览器代码引入 Node 全局类型。不把静态检查当作全调用链业务规则证明。
- 例外：`lib/upload-chunked.ts` 传输层 XHR 直连不走生成 SDK（abort 支持缺失+403 拦截器误伤，ADR-0028 记档）
- 上传链路 lib 内分工（2026-10-24 提取批）：队列状态（entries/XHR 句柄/取消旗标/恢复/订阅/终态推进）唯一持有在 `lib/upload-queue-store.ts`；「上传成功后挂靠」无状态服务（响应资产 id 解析、先 authors 替换后 sources append、失败转「已入库待挂靠」）在 `lib/upload-attach.ts`；分片传输在 `lib/upload-chunked.ts`；刷新持久化端口/装配在 `lib/upload-queue-persist*.ts`，IO 合并、失败重试与健康在 `lib/upload-persistence.ts`（不持传输状态）。纯提取，交互行为不变。
- 出现硬编码颜色 = 违规（一律 `var(--qm-*)`）
- 数据转换/业务判断放 hooks 或服务端，不进组件
- 设置的配置草稿/修订/提交快照由 `use-config-form` 单独持有；慢 PUT 只确认自己的版本，保存期间的新输入保留。保存前作废在途旧 GET，扫描workers接入实际全量扫描准入；thumbEdge仍为预留项。
- 开发代理目标默认 8420；隔离调试实例可用 `QIMENG_DEV_PROXY_TARGET=http://127.0.0.1:<port>` 覆盖

## 开发与验证

仓库根 `make web-dev`、`make web-test`，测试/构建脚本以 package.json 与 Makefile 为准；执行位置和验证范围见[协作规范](../AI_README_FIRST.md#验证与交付)。自动测试与构建走云端，日常后端托管的 web/dist 使用对应云端产物；仅在已授权范围内更新预览或部署，不因修改页面自行本地编译。验证受影响页面和行为；API/领域变化另补相关专题。修改 TopBar 时读 [desktop README](../desktop/README.md) 的 titlebar.js 类名/title/header 契约。

## 开发依赖安全

本轮收敛既有Dependabot候选：Vitest及配套mocker/spy 5.0.0→5.0.5（[上游修复说明](https://github.com/vitest-dev/vitest/releases/tag/v5.0.5)），锁文件同时采用其匹配的传递依赖；fast-uri 3.1.8→3.1.9（[URI解析安全修复](https://github.com/fastify/fast-uri/releases/tag/v3.1.9)），serialize-javascript 7.1.0→7.1.4（[序列化修复](https://github.com/yahoo/serialize-javascript/releases/tag/v7.1.4)）。均属现有开发/构建链，不增加应用运行时依赖，不改接口、UI或业务规则；合并后的锁文件须通过当前head的干净安装、SDK生成、Web构建/单测/浏览器及安全门禁。

新增 `npm run test:e2e` 使用锁定的 Playwright 1.64.1 和配套 Chromium，仅属开发依赖，不进入应用运行时；按 [官方 webServer](https://playwright.dev/docs/test-webserver) 与 [网络拦截](https://playwright.dev/docs/network) 使用静态预览、合成 API，无真实后端。CI在构建后运行慢保存、失败重试、迟到查询/焦点刷新和上传存储初始化失败→本地IO重试的四个DOM场景，失败保留trace/截图；其他交互矩阵见任务书§11。当前会话约定构建/测试只走云端；浏览器验证、纯函数单测与设备验收分别记录。保留现有 Vitest/AST 门禁，未覆盖交互见 HANDOVER。

PWA 图标生成器 2.x 与 vite-plugin-pwa 2.x 配套升级；后者的 peer 范围才接受生成器 2.x（[上游发布说明](https://github.com/vite-pwa/vite-plugin-pwa/releases/tag/v2.0.0)）。保留现有 ESM 配置、图标预设、manifest 与自动更新规则，升级后验证干净安装、SDK 生成、构建和隔离目录图标生成；不使用 force/legacy-peer-deps 绕过不兼容的 peer 约束。

shadcn/ui 组件及 components.json 保留；将唯一被构建消费的 dist/tailwind.css 按 shadcn@4.22.1 原样保存在 src/styles/shadcn-base.css（带原 SHA-256 与上游 MIT 许可），移除其 CLI 开发依赖，消除其 fast-glob/ts-morph/braces 漏洞链，避免无补丁传递依赖长期阻断安全门禁。现有组件和样式保持原实现，不自研替代；上游提供独立且可审计的样式包时复查并退役此快照。需要重新生成组件时先评估并固定已通过审计的 CLI，不执行未锁版本的在线命令。生成器链固定的旧 js-yaml 用 overrides 提升到 4.3.2，依据 [上游安全补丁](https://github.com/nodeca/js-yaml/releases/tag/4.3.2)；父包解除固定后复查并移除覆盖。协议仍用既定 openapi-ts 版本，不按 npm force 建议回退主版本。扫描结果及边界见 HANDOVER。

本轮处理默认分支 Dependabot 告警：[minimatch GHSA-g3hv-75wg-m249](https://github.com/advisories/GHSA-g3hv-75wg-m249) 与 [deepmerge GHSA-gcqx-w48m-w2h4](https://github.com/advisories/GHSA-gcqx-w48m-w2h4)（CVE-2026-93753）。workbox-build 固定的 glob 11 依赖受影响 minimatch 10；按上游配套关系用 overrides 将 glob 升至 14.0.4（依赖 minimatch ^11.0.5，锁到 11.0.7）。实测只把 minimatch 覆盖到 11 而保留 glob 11 会让 PWA 预缓存匹配为空（96→0 项），不可采用。deepmerge 无上游补丁版本且维护者拒绝修复，采用 `vendor/deepmerge` 回移植 [PR #274](https://github.com/TehShrike/deepmerge/pull/274) 的 `__proto__` 守卫（本地版本 4.3.2），经 workspaces 链接进依赖树，来源/许可/退役条件见该目录 README，knip 忽略该工作区。两者均属开发/构建链，不改应用运行时依赖与接口；验证 npm ci、SDK 生成、knip、tsc/build、vitest 391 项，修复后 `dist/sw.js` 与修复前干净构建逐字节一致，npm audit 0；Playwright 浏览器用例未在本地运行，Dependabot 告警状态需默认分支收到提交后更新。

2026-12-01 `security.yml` Web 依赖安全修复：`react-router` 由 `^8.3.1` 升级至 `^8.5.3`（锁 `8.5.3`），修复 GHSA-2rq8-3rm6-2w8f、GHSA-qhgm-jj2j-75wj 与 GHSA-mjj8-rxh9-q8f5；`overrides` 新增 `"cross-spawn": "7.1.2"` 修复 `@hey-api/openapi-ts` 传递链的 GHSA-ghv9-86vm-4v8m（保留 `@hey-api/openapi-ts` `0.99.0` 与 `vite-plugin-pwa` 不降级）；`overrides` 中 `"glob"` 由 `14.0.4` 补丁升级至 `14.0.7`，清零 GHSA-qxr8-q827-836c Moderate 告警。修改后 `npm audit --audit-level=high` 与 `npm audit` 均为 0 漏洞，并通过 `npm ci --ignore-scripts --dry-run` 锁文件一致性校验。

## 维护仪表盘

维护页使用紧凑概览：服务端运行时长、接收/发送小趋势、CPU小圆环、内存与存储条、SHA-256 指纹补算与感知哈希补算双进度卡、文件管理/回收站、上传/异常快捷入口。流量卡显示近两分钟趋势、峰值、累计与采样点提示；重复的完整网络图已移除。客户端异常表继续常驻；原服务器目录自动导入（`ServerImportPanel` / `local-sync`）已在 Phase 1 随单中心架构瘦身退役，原只读「维护任务中心」已于 Phase 5 按 D-02 正式拆除（对应服务端 `/api/v1/maintenance/*` 已下线）。颜色/玻璃材质仍消费既有 token，不新增主题或运行时依赖，不改 TopBar/桌面窗口契约。

`use-maintenance-monitor` 持有展示转换与最近两分钟、最多60点的网络窗口；成功采样按实际时间差求速率，零累计仍有效，计数器/运行时长回退重新取基线。未取得资源显示缺省符号，失败明确提示并可重试，不将旧读数或缺失值称为实时健康。存储为状态接口监控目录条目的原合计，明细保留全部路径；同卷目录可能重复计入，不称全机去重物理容量。`describeHashBackfill` 与 `describePhashBackfill`（复用 `lib/similar-duplicates` 的 `describePerceptualHashProgress` 单源口径）分别将 `SystemStatus.hashBackfill` 与 `SystemStatus.phashBackfill` 映射为进度条百分比、已算/待算/缺缩略图/总数、运行态与限速或算法版本，旧服务端缺字段或全算完时友好展示，不伪造零值。

## 重复文件体检与相似图候选（Phase 4 D-11 / Phase 6 D-13）

维护页「常用维护」与数据管理「迁移与恢复」均提供「重复文件体检」（`/app/maintenance/duplicates`）入口，顶部支持「同指纹重复（SHA-256）」与「相似图候选（dHash/pHash）」双标签页切换（同步 URL `?tab=exact|similar` 并保留 `from=service`）。数据获取全部收口在 `hooks/use-duplicates`（`useDuplicateGroups` / `useSimilarDuplicateGroups` / `useMergeDuplicateAssets`，查询键统一挂载于 `DUPLICATES_QUERY_KEY` 根下随 `invalidateLibraryContent` 同步失效），纯逻辑集中在 `lib/duplicates` 与 `lib/similar-duplicates`，组件与页面（`DuplicatesPage`、`components/maintenance/Duplicate*`、`SimilarDuplicate*`、`PerceptualHashProgressCard`）不直连 API。

- **同指纹重复（D-11）**：消费 `listDuplicateGroups` / `mergeDuplicateAssets`；资产行缩略图按视口经 `useAssetDetail` 懒取既有签名 `thumbUrl`。常规库（`normal`）与 COS 库（`cos`）严格隔离：`crossKind=true` 分组展示只读隔离提示，同类型不足 2 条（`mergeable=false`）禁用合并，混合组仅允许合并同类型≥2条的子集并将异类型标为保持不动。合并必须人工单选主保留项并通过 `ConfirmDialog` 二次确认，明确告知关联守恒归并、外挂字幕不冲突随动迁移及副本安全移入回收站（可从 `/app/maintenance/trash` 恢复），携带稳定 `idempotencyKey`，成功后刷新缓存并展示结构化回执与 `warnings`。
- **相似图候选（D-13 只读审阅）**：消费 `listSimilarDuplicateGroups`（有界 `limit=30` 无限分页 + `keepPreviousData` + 按 `groupId` 去重）；候选行直接渲染服务端下发的签名 1024px `item.thumbUrl`，绝不额外调用 `useAssetDetail`。支持 `PerceptualHashProgress` 补算进度条与 50,000 上限截断提示、库类型/媒体类型/相似度三档预设（具名常量定义，无裸魔法数）及 `includeExact` 开关；展示汉明距离范围、跨库类型只读警示、推荐保留锚点置顶与「建议保留」徽章、分辨率、体积、非空短 SHA-256、统计及外挂字幕轨/语言（D-19）。严禁自动删除，严禁对不同 SHA-256 资产调用 `mergeDuplicateAssets`；每条成员提供「查看详情 / 替换原件」跳至详情页人工处理，若组内检出共享同一非空 SHA-256 的成员则提供一键切至「同指纹重复」标签页的引导。

## 数据管理工作区

入口卡不带右上角跳转箭头，保留左侧图标及整卡链接。侧栏返回通过 `use-sidebar-back` 只消费壳内确认的历史键（最多64条），到首页后停用；直达、刷新或未知前序记录回落首页，不以全局history长度判断、不依赖Router私有state。未保存草稿仍走原路由blocker，浏览器原生后退不受该按钮约束。

入口按入库整理、作者词表、迁移恢复分组，管理子页共用 `ManagePageHeader`。上传与已入库文件整理分开，后者在 `/app/maintenance/files/browse`；原有上传、库、词表、回收站路由保持，TXT旧地址进入统一资料页的作者任务。目录整理按 `nextCursor` 手动续页，每页200条，显式库下包含COS，换库/目录不复用旧目录文件占位；批量选择明确只作用于已加载项。列表失败显示重试，不当空列表。

`use-upload-target` 持有目标/挂靠草稿；目标列表或配置未知/失败、目标库停用或移除、服务端暂停接收时只阻止新入队，已冻结的队列仍由原 store 持有。作者挂靠只读 `capabilities.authorAttach`，更换作者清空其批次来源。注册库与触发扫描在 `useRegisterAndScanLibrary` 分别记账，扫描失败只重试扫描，不重复注册。移除库失败保留确认目标，停用需说明并确认；库变更成功共用失效映射。

上传内部采用位置/关联设置与添加区双列、任务全宽的工作台，窄窗口顺序排布。`UploadDestinationCard` 默认库根，按需展开/读取目录并选择后收起，并在同卡提供重复文件策略选项（`duplicatePolicy`：`skip` 默认跳过重复 / `allow` 强制保留副本 / `reject` 拒绝并提示冲突 409），透传至直传（`buildUploadQuery`）与分片通道（`runChunkedUpload` 的 create/complete），并在 `PersistedUploadItem` 保留入队快照；`UploadMetadataCard` 默认折叠，折叠不丢作者/来源，右侧摘要始终显示本批目标与重复策略。回车产生没有已有作者ID的意图时阻止新入队，明确要求联想选定或清空，避免静默漏关联。`UploadQueueList` 以响应式任务卡替代六列表格，目标/作者/来源/跳过重复提示取入队快照与服务端回执（命中 `duplicateSkipped=true` 时标为「已跳过重复」且跳过作者挂靠与归档副本）；进度、失败全文、重选/移除及持久化降级重试仍接原store。清理已结束记录只清任务记录，不删已入库文件；没有新增暂存/二次开始步骤、自动重传或上传协议。

## 详情操作与四维消歧（Phase 4 / Phase 5）

- **原件无损替换**：详情页 `FileOpsButton` 挂载受控弹窗 `ReplaceAssetDialog`，经 `useReplaceAssetContent` 调用生成 SDK `replaceAssetContent`（`POST /api/v1/assets/{assetId}/replace`），携带 `expectedContentVersion` 乐观锁；遇 `409` 版本冲突时弹窗内提示并经 `useRefreshAssetDetail` 引导刷新版本号，成功后 toast 并刷新资产、回收站、重复体检、推荐、目录树与统计缓存，`AssetDetailPage` 舞台按 `contentVersion` 键值同步重挂媒体。
- **跨出处同名角色消歧胶囊（D-12）**：`lib/four-dim-filters.ts` 的 `formatFacetOptions` 统一服务相册/收藏四维栏（`useFourDimFacets` → `facetToOptions`）与作者集合页（`CollectionPage`）：仅当同一角色名在当前角色 facet 列表中跨 ≥2 个不同非空 `sourceName` 时渲染 `角色 (出处)`，其余保持原样 `角色`；`FourDimFilterBar` 与 `CollectionPage` React key 携带 `sourceName` 防重，选中消歧胶囊时精确判定 `active` 并在列表查询联动 `character` 与 `source`（URL 通过 `characterSource` 往返保态）。

来源词表/镜像初次查询失败不可保存空默认，保存期间锁定编辑、失败保留草稿；来源与镜像共用一个未保存离开/关闭保护，可明确放弃草稿。TXT 读取期间防重复选择；TXT 移除先确认重建关联的影响，失败保留确认框。TXT 冲突 keep/remove 及文件安全口径均不变。

## 数据新鲜度

库变更及 SSE 重连共用 query-invalidation 的失效映射，统计/排行/历史与推荐、资产同时校验。staleTime 只标陈旧，不是定时轮询。推荐初始 seed=0 与服务端 Web 预热互指；60 条分页共享最多 60 秒的顺序快照，跨失效边界仍按 ID 去重。推荐/排行按 `X-Qimeng-Next-Offset` 续页（-1 到底），短页/空页仍可继续；仅旧服务端无头时回退页长。每页完成后恢复触底观察，空页/全重复页不依赖网格高度变化才能继续；元数据留 hooks，页面仍消费数组。

## 备份与恢复边界（2026-11-30 Phase 1 瘦身）

便携跨端备份（`qimeng_backup.json` 浏览器导入/导出与 `useMaintenanceSync` 自动写回）已在 Phase 1 退役；移动端改为纯客户端直连单中心服务端。服务端数据库定期热备快照（原子落盘 + `.sha256`）与离线恢复由服务端本地快照与 `qimeng-server restore-snapshot` CLI 统一维护，详见 [RESTORE](../docs/RESTORE.md)。详情页标签与作者下方已按 2026-12-06 拍板简化为仅展示有效时间（`lib/provenance.ts`，不再展示 `'local-sync'` 等来源词；服务端与协议 `origin` 审计字段保留不动）。

## 上传任务恢复

上传页可选关联卡的作者建议面板启用Popover碰撞避让，位于窗口底部时可向上展开，避免建议存在但鼠标无法点选；其他作者字段沿用原入口的定位配置。

新队列项使用 UUID 本地键（兼容旧数字键），不依赖恢复完成先后，避免终态旧键过滤后被新任务复用；独立持久化 UUID uploadId 和 File.lastModified；直传/分片创建均透传，刷新恢复和会话重建保持任务 ID。重选文件校验名称、大小和已有修改时间；同 size/mtime 的内容替换仍不能检出。旧队列缺字段保持接收时间，并补一个新的任务 ID；旧请求成功窗口不能据此追溯去重。服务端重放期限及错误语义见 [上传 API](../docs/api/files.md#上传任务重放源时间与容量adr-0049)。IndexedDB 不可用或写入失败会在队列显示“本次任务仅当前页面有效/刷新可能无法恢复”，提供重试存储入口，不中断传输或重发业务请求。`upload-persistence` 只持 IO 意图/健康：单排空体按 ID 合并写删，终态删除排在旧写后，较晚进度不能复活；删除失败保留待删意图，尽力写 `terminal` 标记，恢复跳过并清理该标记。删除与标记均失败时，刷新仍可能出现旧条目，明确提示先核对入库事实；不可据此承诺永远恰好一次。重试恢复沿用 uploadId，七天完成凭据边界不变。共享 `idb.runTx` 只在事务 complete 后确认，request 成功后的 abort 仍拒绝；这也用于事件账本，浏览器回收/清理存储仍属平台边界。Playwright 的设置与队列降级场景使用合成 API，实际结果见 HANDOVER。

维护页流量消费`appRxBytes/appTxBytes`，只显示影库服务HTTP正文收发，计量边界见[监控](../docs/OBSERVABILITY.md#影库服务流量范围)；旧服务端显示需升级。视频双栏的舞台与右栏共用高度变量，作者卡下的推荐填充剩余高度、底边与播放框对齐；窄窗口仍上下排列。详情推荐列表内部滚动，换批/换资产重置滚动，加载/失败/空态分开；保留现有行式封面与导航语义。

## 统计消费

数据页按所选窗口读取 overview 汇总与同轴 trends；静图/动图/视频数量互斥，窗口浏览/播放分列。作者/标签统计榜调用服务端窗口端点，不从管理列表重排；查看榜单沿用窗口并标明上限。失败与真实空数据分开，新统计字段缺失明确提示服务端升级。口径与 Android 共用 [统计专题](../docs/domain/statistics.md#统计数据消费约束)。

`use-data-dashboard`统一请求与展示转换，页面只组织卡片；四个窗口指标、趋势/覆盖数量与当前库存分区，类型分布改为分段条，窗口浏览占比仍用环形图。range写URL且替换条目，完整榜单用真实Link沿用range，子页同风格并提供保持range的返回链接；各查询独立失败/重试并标记上次内容，不再因一个榜单失败隐藏整个页面。覆盖数量直接消费三个viewed计数，平均值null保留缺省，库存未知不伪零，既有统计计算及排序不改。

数据页底部标签榜、作者榜与作者总览共用紧凑单行，作者总览不再显示文件数副行；同排卡片的标题、说明、行边界与分隔线对齐，完整榜单页不受此密度调整影响。原内容候选卡已替换为浏览回顾摘要，详细统计在独立报告页展示。视频详情移除播放器左上角完成角标，完成判定与续播/进度上报仍走原逻辑，历史列表也去除完成角标，完成状态和进度保留。

首页顶部分类采用独立作用域的紧凑分段导航，COS文案统一大写，选中状态同时提供aria-pressed；仅调整呈现，tab/period URL和搜索逻辑不变。窄窗口分类与搜索分行，保留桌面窗口动作/拖动属性及侧栏布局。

## 浏览候选与虚拟预览

首页/相册共用`BrowseToolbar`呈现当前流的已加载数量与就近操作；换批仍走现有seed/刷新键，相册清空统一重置页面维度与`usePanelFilters`，失败/续页失败与空结果分开。共享`MediaCard`保留无外框样式，补齐键盘打开和焦点语义。

人工预览与浏览器回归复用[tools/ui-preview](../tools/ui-preview/README.md)的144项合成夹具；预览只运行云端Web产物，不连接真实库。该工具只在开发/验证使用，不进入应用运行时或生产包。4349c53e为历史安装记录；当前PC已于2026-11-04静默更新为3525cb6a并保持运行，包含作者档案、推荐偏好下方保存/退出、独立存储明细与完整异常页，服务端与115份Web的实际HTTP字节已核对；保留最终无图形兴趣卡片版回顾。源码合并与实际安装来源见[HANDOVER](../docs/HANDOVER.md#2-当前源码运行包与验证边界)。预览、安装和源码合并分别记录，不能把虚拟数据预览记为真实库验收。

## 我的内容工作区

环形图弧长仅由DonutCard按服务端数量占比生成，CSS颜色类不再写固定stroke-dasharray；零占比保留数字图例但不绘制圆头弧，避免显示不存在的浏览量。

`use-mine-workspace`持有现有关注/收藏/历史数据与分页/历史展示派生；收藏和历史仍仅活动分区加载，切隐藏分区不误触自动续页。媒体概况不虚构账户身份，三内容Tab、收藏四维筛选（与相册共用`lib/four-dim-filters.ts` / `useFourDimFacets` / `FourDimFilterBar`，facets传`favorite:true`）及历史筛选保存在URL（tab/q及四维参数），使用replace避免切Tab堆积返回记录。「我的」已接入详情叠加底衬组（`MINE_PATH`），收藏与历史进详情均注入可视序批次快照（`{ ids, index, backdrop: MINE_PATH }`），并在详情叠加期间冻结原页面查询串使返回不丢Tab、筛选与滚动位置。Tab可左右/Home/End切换，历史卡及榜单支持键盘激活；关注作者名可进入作品集合，取消关注失败保留列表并显示原因。收藏/历史失败区别于空内容，保留缓存并可重试，媒体库存失败不阻断个人内容。

历史q只按原groupHistory过滤已加载文件名，不增加服务端搜索参数；非空筛选期间停止自动续页、明确加载范围并提供手动“加载更多历史”，不自动扫描完整历史。非筛选继续用既有哨兵；手动/自动续页共用原游标且cancelRefetch=false防重叠取消。收藏时间排序、常规/COS合流及每文件最近一次历史语义不变；已看完徽标仅将既有派生从页面移入hook，原完成比较未改。


## 规模与状态所有权审查

上传队列保持模块级唯一传输/XHR/pump owner，挂靠和持久化IO分别复用独立服务；图片查看器已区分外层portal/焦点/chrome与ViewerCanvas手势现场，数学公式独立。Q08当前规模/保留依据和实际测试边界见[任务书结构结论](../docs/OPTIMIZATION_TASKBOOK_20261025.md)。不为行数增加同步状态，不扩张knip未用导出阻断范围。

设置扫描并发为0时由服务端按可用CPU/内存自动分配，手动范围1–32；只改变后续同时全库扫描的库数，缩略图长边仍预留。单文件上限设置撤下，旧SDK兼容字段不用于新服务的大小拦截；类型/路径/空间和暂存总预算保持。上传小返回使用已知来源from=service区分服务与维护/数据管理，作者管理共用小返回，未知来源回到数据管理。Phase 2（`P2-3`）配合服务端缩略图单档 `1024px` 收口，移除设置页冗余「缩略图清晰度」切换（`ThumbSizePills`、`lib/thumb-size`、`use-thumb-size` 及各组件 `applyThumbSize` 包装），全站直接消费服务端下发的 `thumbUrl`。

作者管理采用身份信息与操作分区的玻璃列表，常规作者的编辑资料弹层分别保存名称/别名和来源记录；失败保留输入、关闭草稿先确认，来源未读成功不可保存空默认。COS 作者只提供浏览和关注。设置页提供分类导航、作者资料与来源/镜像直达入口。跨端口径见 GUIDE_UI。


## 作者档案主页

详情作者链接与作者管理均进入原作者集合页，在作品筛选上方展示档案卡，详细资料进入独立只读概览。概览统一分X资料、基础资料、账号来源和作品订阅，各块单独编辑，保存或取消回概览，脏草稿关闭需确认。新链接显式携带 authorId，普通/COS同名时按身份读取；旧名称链接存在歧义则要求重新选择。普通与COS均可维护附属网络档案，但不改变TXT来源、目录身份或COS改名规则。

公开资料通过生成SDK hooks读写，保存使用revision冲突保护，失败保留草稿，背景回读不覆盖编辑。头像通过认证同源代理Blob展示，不外发token或直接请求第三方头像。刷新仅生成带证据候选，需明确填入草稿并保存；自动维护默认关闭，RSS/Atom动态仅在配置真实订阅源后检查，不自动下载媒体。

作者管理与媒体详情作者卡共用认证头像显示，列表仅挂载视口附近图片查询，离屏释放Blob与对象URL，缺图显示首字。管理列表使用独立玻璃卡片，COS标记和名称分开；主卡显示独立保存的X简介和中文译文，同排右侧切换语言；编辑页逐语言编辑、展示作者上下文及字数，无改动时保存禁用。X入口保留，其他平台、整理简介、ID、核验和编辑进入独立作者资料子页。下方以URL保存本地作品/作者新作分区，新作区读取作品发布专用订阅，暂无来源时提供发布入口。

设置保存与退出放在推荐偏好卡片下方，与该卡片共享右侧宽度，桌面按钮底边与左侧界面卡片底边对齐；窄屏随内容排列，不占独立侧栏或吸附覆盖设置卡片。原配置草稿/保存中编辑及未保存离开保护保持。浏览器回归见 `e2e/creator-profile.spec.ts` 与 `e2e/settings.spec.ts`；云端和可见验证结果见HANDOVER。

维护概览的存储明细与客户端异常分别进入独立子页：资源卡不原位展开，日志直接显示服务端保留的全部记录。设置顶部重复分类快捷栏移除；原设置卡、推荐偏好下方的保存操作和作者管理入口保持。新增子页沿既有 hooks 读取，缺失/失败与旧读数分别呈现。


## 统一资料目录

数据管理的「作者资料与归档」页（`/app/maintenance/files/backup`，保留原路由与 `/app/maintenance/files/authors-txt` 跳转兼容）提供「作者TXT」与「上传归档」两个任务标签，共用一个浏览器本地维护根目录。选择后创建 `当前/作者资料` 与 `上传归档`；目录句柄经 IndexedDB 事务提交后确认，权限需在用户动作内核对，切换来源不自动继承其他 origin 的目录。目录能力及授权行为依据[Chrome官方文档](https://developer.chrome.com/docs/capabilities/web-apis/file-system-access)。不支持目录读写时继续使用已有作者 TXT 文件导入与导出。

上传归档在入库和挂靠结束后单独保存原件副本，目标按入队时捕获的根目录、库名及目录；同名预检拒绝覆盖，失败显示在任务记录，不重新上传媒体。作者 TXT 导入支持从 `当前/作者资料`（兼容旧平铺 `作者资料` 目录，自动跳过历史旧代后缀文件）读取清单，也可直接选择外部 `.txt` 文件；服务端数据库热备与恢复由服务端独立维护，Web 不再执行跨端 `qimeng_backup.json` 自动写回或两代备份轮换。

目录选择先确认读写授权，失败原因持续显示在目录卡，不能以已创建子目录推断授权句柄已保存。
