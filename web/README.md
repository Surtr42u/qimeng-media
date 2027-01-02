# web/ — React Web/PWA 开发入口

> 全局规则见 [AGENTS](../AGENTS.md)，跨端交互规范见 [GUIDE_UI](../docs/GUIDE_UI.md)，改 TopBar 须同步核对 [desktop/README](../desktop/README.md) `titlebar.js` 契约。本文只维护 **Web 代码地图、分层纪律与本端独有工程契约**。

## 1. 代码地图（改什么 → 开哪个文件）

| 功能域 | 路由 | 页面 / 入口文件 | 核心 Hooks / Lib / 组件 |
|---|---|---|---|
| 路由与叠加保态 | `/app/*` | [`src/router.tsx`](src/router.tsx) | [`components/layout/AssetOverlayGroupLayout.tsx`](src/components/layout/AssetOverlayGroupLayout.tsx)、[`components/shell/CommandPalette.tsx`](src/components/shell/CommandPalette.tsx)、[`components/ui/segmented-control.tsx`](src/components/ui/segmented-control.tsx)、[`lib/route-keys.ts`](src/lib/route-keys.ts)、[`lib/overlay-dismiss.ts`](src/lib/overlay-dismiss.ts)、[`lib/navigation-back.ts`](src/lib/navigation-back.ts)、[`hooks/use-overlay-dismiss.ts`](src/hooks/use-overlay-dismiss.ts)、[`hooks/use-sidebar-back.ts`](src/hooks/use-sidebar-back.ts) |
| 首页（推荐/COS/排行） | `/app`、`/app/ranks` | [`pages/HomePage.tsx`](src/pages/HomePage.tsx)、[`pages/RanksPage.tsx`](src/pages/RanksPage.tsx) | [`hooks/use-assets.ts`](src/hooks/use-assets.ts)、[`components/media/`](src/components/media) |
| 相册与四维筛选 | `/app/albums` | [`pages/AlbumsPage.tsx`](src/pages/AlbumsPage.tsx) | [`hooks/use-four-dim-filters.ts`](src/hooks/use-four-dim-filters.ts)、[`hooks/use-panel-filters.ts`](src/hooks/use-panel-filters.ts)、[`components/filters/FourDimFilterBar.tsx`](src/components/filters/FourDimFilterBar.tsx)、[`components/filters/PanelTagTree.tsx`](src/components/filters/PanelTagTree.tsx)、[`lib/tag-tree.ts`](src/lib/tag-tree.ts) |
| 搜索页 | `/app/search` | [`pages/SearchPage.tsx`](src/pages/SearchPage.tsx)、[`pages/search-state.ts`](src/pages/search-state.ts) | `use-assets.ts`、`components/detail/AssetFileName.tsx` |
| 详情、全屏、替换与字幕 | `/app/assets/:id` | [`pages/AssetDetailPage.tsx`](src/pages/AssetDetailPage.tsx)、[`pages/AssetEditPage.tsx`](src/pages/AssetEditPage.tsx) | [`components/detail/`](src/components/detail)（含 `TagManageDialog.tsx`、`TagNodeRow.tsx`、`TagActionDialogs.tsx`）、[`components/media/`](src/components/media)、[`hooks/use-progress.ts`](src/hooks/use-progress.ts)、[`hooks/use-dwell-report.ts`](src/hooks/use-dwell-report.ts)、`lib/asset-preload.ts`、`lib/sse.ts`、`lib/external-subtitles.ts` |
| 我的（关注/收藏/历史） | `/app/mine` | [`pages/MinePage.tsx`](src/pages/MinePage.tsx) | [`hooks/use-mine-workspace.ts`](src/hooks/use-mine-workspace.ts)、[`hooks/use-history.ts`](src/hooks/use-history.ts) |
| 数据统计与浏览回顾 | `/app/data`、`/app/data/review` | [`pages/DataPage.tsx`](src/pages/DataPage.tsx)、[`pages/BrowsingReviewPage.tsx`](src/pages/BrowsingReviewPage.tsx) | [`hooks/use-data-dashboard.ts`](src/hooks/use-data-dashboard.ts)、[`hooks/use-browsing-review.ts`](src/hooks/use-browsing-review.ts)、[`lib/stats-dashboard.ts`](src/lib/stats-dashboard.ts)、[`components/data/`](src/components/data) |
| 作者管理与公开档案 | `/app/authors`、`/app/collection/...` | [`pages/AuthorsPage.tsx`](src/pages/AuthorsPage.tsx)、[`pages/CollectionPage.tsx`](src/pages/CollectionPage.tsx)、[`pages/collection-state.ts`](src/pages/collection-state.ts)、[`pages/CreatorProfilePage.tsx`](src/pages/CreatorProfilePage.tsx) | [`hooks/use-authors.ts`](src/hooks/use-authors.ts)、[`hooks/use-creator-profile.ts`](src/hooks/use-creator-profile.ts)、[`components/author/`](src/components/author) |
| 上传与整理工作台 | `/app/maintenance/files/*` | [`pages/LibraryUploadPage.tsx`](src/pages/LibraryUploadPage.tsx)、[`pages/LibraryFilesPage.tsx`](src/pages/LibraryFilesPage.tsx)、[`pages/TrashPage.tsx`](src/pages/TrashPage.tsx) | `lib/upload-queue-store.ts`、`lib/upload-chunked.ts`、`lib/upload-attach.ts`、`lib/upload-persistence.ts`、`lib/manage-library-memory.ts`、[`hooks/use-file-ops.ts`](src/hooks/use-file-ops.ts)、[`components/manage/`](src/components/manage)（`UploadWorkbench`、`ManageWorkbenchTabs`） |
| 重复体检与维护仪表盘 | `/app/maintenance`、`/duplicates` | [`pages/MaintenancePage.tsx`](src/pages/MaintenancePage.tsx)、[`pages/DuplicatesPage.tsx`](src/pages/DuplicatesPage.tsx)、[`pages/StorageDetailsPage.tsx`](src/pages/StorageDetailsPage.tsx)、[`pages/ClientErrorsPage.tsx`](src/pages/ClientErrorsPage.tsx) | [`hooks/use-duplicates.ts`](src/hooks/use-duplicates.ts)、[`hooks/use-client-logs.ts`](src/hooks/use-client-logs.ts)、[`hooks/use-maintenance-monitor.ts`](src/hooks/use-maintenance-monitor.ts)、`lib/duplicates.ts`、`lib/similar-duplicates.ts`、`lib/diagnostic-bundles.ts`、[`components/maintenance/`](src/components/maintenance)、[`components/manage/`](src/components/manage)（`MaintenanceOverview`） |
| 设置、库/词表/资料目录 | `/app/settings`、`/app/maintenance/files/backup` | [`pages/SettingsPage.tsx`](src/pages/SettingsPage.tsx)、[`pages/LibraryRegistryPage.tsx`](src/pages/LibraryRegistryPage.tsx)、[`pages/VocabularyEditPage.tsx`](src/pages/VocabularyEditPage.tsx)、[`pages/BackupImportExportPage.tsx`](src/pages/BackupImportExportPage.tsx) | [`hooks/use-config-form.ts`](src/hooks/use-config-form.ts)、[`hooks/use-libraries.ts`](src/hooks/use-libraries.ts)、[`hooks/use-maintenance-folder.ts`](src/hooks/use-maintenance-folder.ts)、[`lib/recommend-modes.ts`](src/lib/recommend-modes.ts)、[`components/manage/`](src/components/manage)（`SourceVocabularyCard`、`VocabularyGroupsCard`） |

---

## 2. 技术栈与分层铁律

- **技术栈（禁擅改）**：React + Vite + TypeScript(strict) + Tailwind CSS 4 + shadcn/ui + TanStack Query + PWA 插件；动效零 JS 库（全 CSS / 原生 View Transition API，ADR-0031）。
- **目录边界**：`src/api/`（`make sdk` 生成，禁手改）→ `src/hooks/`（唯一数据获取层）→ `src/components/` & `src/pages/`（纯渲染，禁 `fetch`/`axios`/运行时 SDK 导入，由 `tests/architecture.test.ts` AST 自动门禁校验；允许 SDK 纯类型与懒加载）。
- **唯一传输例外**：`lib/upload-chunked.ts` 直接走 XHR（规避生成客户端缺 abort 与 403 拦截误伤，ADR-0028）。
- **设计语言（Obsidian Clean · 净澈暗炭 + 轻玻璃浮层，演进自 ADR-0031）**：
  - 暗色优先（默认净澈暗炭 `#111216`，浅色净澈浅灰白 `#F7F8FA`）；主题默认值在 `index.html` 内联脚本、`vite.config.ts` 与 `lib/theme.ts` 同步维护；
  - 视觉规范唯一源 = `src/tokens.css`（组件一律用 `var(--qm-*)`，禁硬编码颜色），静态卡片走不透明实底 `--qm-panel`，磨砂玻璃仅用于漂浮层（顶栏/侧栏/筛选条/弹层/命令面板/FAB），`src/styles/glass.css` 支持 `@supports` 无模糊降级与 `prefers-reduced-motion`；
  - 已彻底移除历史全局 `html { zoom: 1.1 }` 及全部反向 zoom 补偿，全站与全屏/查看器统一 1:1 逻辑像素坐标。

---

## 3. 本端核心工程契约

- **数据新鲜度、SSE 与无感预加载分页**：库变更及 SSE 重连共用 `query-invalidation` 映射（`staleTime` 仅标陈旧不轮询），`SseBridge` 合并批处理失效并跳过冗余刷新；推荐初始 `seed=0` 与服务端预热互指，60 条分页共享 60s 顺序快照；推荐/排行按 `X-Qimeng-Next-Offset`（`-1` 到底）续页，短/空页继续观察触底；`SearchPage` 移除冗余 `useAssetsTotal`。因壳层由 `.content` 内滚（`html/body { overflow: hidden }`），`scroll-preload.ts` 与 `use-auto-more.ts` 显式以 `.content` 为 `IntersectionObserver` `root`（修正 `root: null` 裁剪致提前量退化为 `0px`），按 `clamp(视口高 × 1.8, 1200, 2000)px` 提前无感续页并在全部 5 个列表页翻页后重装观察器；`MediaCard` 共享观察器在 `.content` 下方 `1600px` 提前区将封面 `<img loading>` 由 `lazy` 切为 `eager`；`.album-group`/`.hist-group2` 不启用 `content-visibility: auto`，`.card` 改为 `contain: layout style`，相册仅首组播卡片进场 stagger。
- **PWA 缓存、首屏分包与视频连切防卡顿**：Workbox 仅预缓存 UI 静态产物与 `assets/*.woff2`（排除 4.2 MB `public/fonts/NotoSansSC-Bold.woff2` 与已移除的未引用 `web/public/covers/`），`/fonts/`（16 条 / 1 年）与带 `?v=` 版本指纹的 `/media/thumb/`（500 条 / 30 天 / `purgeOnQuotaError: true`，对齐 ADR-0040）走 `CacheFirst` runtimeCaching（`/media/orig/` 永不入 SW 缓存）；`pwa.ts` 延后至 `window` `load` 后注册 SW；Vite 8 / Rolldown 分包采用 `build.rolldownOptions.output.codeSplitting.groups`；`assjs`、`VideoPlayer`、`CommandPalette`、`LoginGate` 按需懒加载，`MaintenanceOverview` 采用内联 SVG 趋势图（不引入 `recharts`），`tokens.css` 将 `'Microsoft YaHei'` 替换为 `'Microsoft YaHei UI'`。`VideoPlayer` 使用 `preload: 'metadata'` 并在卸载前显式按 W3C 规范释放 `<video>`（`pause`/`removeAttribute('src')`/清子节点/`load()`）；连续视频→视频切换设 `150ms` 停稳闸（首开/图切视 `0ms`，依赖原始键防止 SWR/SSE 刷新冻结封面）并展示缓存封面，`useNeighborAssetPreload` 同步 `150ms` 停稳。
- **内网直出提速、共享 SSE 与搜索叠加保态（D-21 / D-22）**：
  - Web 详情**不做 `1024px` 缩略图垫底**（直出原图）；进详情入口 `pointerdown` 预取元数据，详情按方向预载邻图 `N+1`/`N-1`（≤ `30 MiB` 非视频，原生 `Image` + `img.decode()`，`AbortController` 取消释放）；多标签页经 `lib/sse.ts` 的 `BroadcastChannel`（Web Locks / 心跳选主降级）共享单条 SSE 并在登出/鉴权失效同步清理；明确不做 JS 3 槽队列、Worker `ImageBitmap` LRU、SSE `server_pressure` 反压或 PC 自签 CA；
  - `/app/search` 纳入 `AssetOverlayGroupLayout` / `OVERLAY_LIST_PATHS` 叠加保态，叠加期冻结 `activeSearch`、`partition`/`type` 同步 URL（`replace`）并注入 `{ ids, index, backdrop }` 批次快照；未索引本地维护目录预览（`maintenance-folder.ts`）与服务端 `natsort` 保持自然序对齐。
- **上传队列与持久化**：
  - 状态所有权拆分为 `upload-queue-store.ts`（唯一传输/XHR/pump）、`upload-attach.ts`（入库后作者/来源挂靠）、`upload-chunked.ts`（分片）、`upload-persistence.ts`（单排空体合并 IO，`terminal` 终态标记防刷新复活，复用 `idb.runTx` 事务 complete 语义）；
  - 每项独立持久化 UUID 本地键、`uploadId`（跨刷新/七天重放凭据，见 [files API](../docs/api/files.md#上传任务重放源时间与容量adr-0049)）、`File.lastModified` 与 `duplicatePolicy` 快照；IndexedDB 故障降级为仅当前页有效并可单独重试存储。
- **外挂字幕与随包字体**：`assjs`（MIT 零传递依赖，动态 `import('assjs')` 懒加载）渲染 ASS/SSA，**必须把 `z-index:20` 写在画布外层 `.qm-ass-subtitle-layer`**（`assjs` resize 会重写 `.ASS-box` 内联 `cssText` 导致画布掉到 `<video>` 之下）；SRT 转 VTT 走原生 `<track>`；`public/fonts/` + `styles/subtitle-fonts.css` + `lib/external-subtitles.ts` 的 `ensureSubtitleFonts()` 预载字体（见 [FONTS](../docs/FONTS.md)）。
- **统一资料目录（File System Access）**：`BackupImportExportPage.tsx` 仅承接「作者 TXT」与「上传归档」（跨端 `qimeng_backup.json` 已于 Phase 1 退役），在本地授权根创建 `当前/作者资料` 与 `上传归档`（IndexedDB 存句柄，按用户动作检权，不支持时退回文件下载/选择）。
- **跨出处消歧与无损替换**：`lib/four-dim-filters.ts` 的 `formatFacetOptions` 统一驱动相册/收藏/作者集合页角色消歧（URL `characterSource` 保态）；`ReplaceAssetDialog` 经 `useReplaceAssetContent` 携 `expectedContentVersion` 乐观锁，成功后按 `contentVersion` 键值重挂详情舞台。
- **配置草稿与监控窗口**：`use-config-form` 以修订快照防慢 PUT/旧 GET 覆盖编辑；`use-maintenance-monitor` 持 2 分钟 60 点 HTTP 正文流量窗（只读 `appRxBytes/appTxBytes`）与 `describeHashBackfill` / `describePhashBackfill`（复用 `lib/similar-duplicates.ts` 单源口径）双补算进度转换。
- **重复体检与相似图候选（D-11 / D-13 / BL-DUP-1~3）**：数据获取收口 `hooks/use-duplicates.ts`（`DUPLICATES_QUERY_KEY` 随 `invalidateLibraryContent` 失效，含 `listDuplicateIgnores` / `createDuplicateIgnores` / `deleteDuplicateIgnore` 成对忽略与撤销），纯逻辑归 `lib/duplicates.ts` 与 `lib/similar-duplicates.ts`；`/app/maintenance/duplicates` 已纳入 `AssetOverlayGroupLayout` 叠加组保态（透传 `ids/index/backdrop` 与查询串支持组内连看），提供 `DuplicateCompareDialog` 并排对比与 `IgnoredDuplicatesPanel` 已允许列表；同指纹行懒取 `useAssetDetail` 签名图，相似图行直接渲染 `item.thumbUrl`（禁再调 `useAssetDetail`），严禁对不同 SHA-256 资产调用 `mergeDuplicateAssets`。
- **客户端异常与自动诊断包（BL-DIAG-1）**：`hooks/use-client-logs.ts` 同时封装异常日志与诊断包列表/详情查询，`pages/ClientErrorsPage.tsx` 提供「异常日志」（默认）与「自动诊断包」（`DiagnosticBundlesPanel`，支持原因/设备筛选、时间线展开与 Blob JSON 下载）双标签。
- **统一关闭栈、返回调度与双域标签/推荐模式（BL-NAV-1 / T-03 / T-06 / T-07）**：`lib/overlay-dismiss.ts`（`useOverlayDismiss`）维护全局 LIFO 弹层关闭栈（接入 `ImageViewer`、`FullscreenTransition`、`VideoPlayer` 网页全屏、`ConfirmDialog` 与 `DuplicateCompareDialog`）；`lib/navigation-back.ts` 维护唯一壳内最多 64 条历史键（`AppShell` 挂载 `window.__QIMENG_NAV_BACK__` / `__QIMENG_NAV_FORWARD__` 与全局 `Esc`，并保普通列表 `POP` 滚动位）；`AssetDetailPage` 的 `goNeighbor` 使用 `replace: true`、`UpNextList` 走 `resolveUpNextNavigation` 折叠乒乓循环、`FileOpsButton` 删后走 `performAppBack({ skipOverlays: true, excludePathname })`。双域层级标签纯树与中文自然序收口 `lib/tag-tree.ts`，推荐 3 模式定义收口 `lib/recommend-modes.ts`；开发代理默认 `8420`，隔离调试设 `QIMENG_DEV_PROXY_TARGET=http://127.0.0.1:<port>`。

---

## 4. 开发、验证与预览

命令见仓库根 `Makefile`（`make web-dev`、`make web-test`）与 `package.json`；自动构建/单测/Playwright E2E 走云端 CI（见 [协作规范](../AI_README_FIRST.md#验证与交付)）。人工浏览器预览复用 [tools/ui-preview](../tools/ui-preview/README.md) 144 项合成夹具（仅开发验证，不进运行时，不连真实库）；当前装机与验证边界见 [HANDOVER](../docs/HANDOVER.md#2-当前源码运行包与验证边界)。

## 开发依赖安全

仅作用于开发/构建链，不改变应用运行时依赖与接口（`npm audit` 归零，改动须保持 `npm ci` 与 `dist/sw.js` 稳定）：

| 机制 / 固定件 | 现行契约与复查条件 |
|---|---|
| `src/styles/shadcn-base.css` | 锁定 `shadcn@4.22.1` 编译产物（含 SHA-256 与 MIT），移除 shadcn CLI 开发依赖避免无补丁传递漏洞；上游出独立可审计样式包时退役 |
| `vendor/deepmerge`（workspaces 4.3.2） | 回移植上游 PR #274 `__proto__` 守卫修复 GHSA-gcqx-w48m-w2h4，knip 忽略该工作区 |
| `package.json` `overrides` 与锁文件安全升级 | `js-yaml` `4.3.2`、`glob` `14.0.7`（匹配 `minimatch` `11.0.20`，禁单独降 `glob` 11 致 PWA 预缓存归零，且保持 `filelist` 内部 `minimatch` `5.1.9` 不受影响）、`cross-spawn` `7.1.2`；锁文件同步升级 `minimatch` `11.0.20` 与 `terser` `5.51.4` 修复 Dependabot `#18`/`#19`/`#20`；父包解除固定后复查移除 |
| `react-router` / `vite-plugin-pwa` / `Playwright` | `react-router` `^8.5.3`；`vite-plugin-pwa` 与图标生成器配套 `2.x`（禁 `--force`）；`npm run test:e2e` 锁定 Playwright 1.64.1 跑静态预览合成 API 4 场景 |
