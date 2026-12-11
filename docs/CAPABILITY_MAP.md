# CAPABILITY_MAP - 能力与缺口

> 新功能提案先查本表和相关 ADR。每域只维护能力状态/缺口，机制详情链接专题；当前事项见 HANDOVER。维护日期：2026-12-06。

本表描述已实现能力与真正缺口；PC/手机的实际安装来源、现场结果、最近源码门禁及审查结论只在[HANDOVER](HANDOVER.md)维护，不把源码合并当已安装，也不把单项成功当完整验收。

Phase 1（PR #71，分支源码实现与云端 CI 已通过、8420 PC / 真机未安装验收）已将现用形态收口为单中心 Go 服务端（PC 原生 / 未来 NAS）+ 纯客户端（Android 轻量 APK / Web / Tauri 2 桌面壳）：原 Android 内嵌服务端、`deviceapply`、`portablebackup`、`localsync`/`syncchannel` 已随 Phase 1 退役；数据库历史迁移 `0001`–`0026` 与已迁入个人数据完整保留。旧纯本地项目早已停用、旧 v1 备份映射仅作历史；旧项目 App 卸载和残留数据不自动清理。

2026-12-06 Phase 5（`P5-4`）AI 接入平台两层漏斗重构：工具包版本 **`3.0.0`** / 工具契约 **`4.0.0`** / 规则 **`2026-12-06.1`**，彻底移除已退役 `maintenance.*` 工具与 `maintenance.execute` 权限（`D-02`），将 56 工具收口为 **19 个高内聚工具**（4 领域、6 配方），新增 **11 场景隔离 `guide(scene)`**（每张 ≤2,048B UTF-8）、普通写一步直执行 + `dryRun`（三项高危写强制 `confirm=true`）、原生自包含 `twitter.archive` 引擎（`push` 固定经 Go `ingest-local/batch` 仅入电脑 COS 库，零 ADB）、`author.avatar.update` 离线头像缓存写入（§21.4）与 `QIMENG_*` 脱敏环境变量抽象。当前处于 Phase 5 分支源码实现阶段，8420 PC 未部署验收；历史基线证据与边界见 [HANDOVER §0.2](HANDOVER.md#02-2026-12-01-phase-1-大瘦身本地恢复-cli-与研究代理出口pr-71-已合入-master--未装机)，要求与剩余边界见[平台任务书 §1.6](AI_PLATFORM_TASKBOOK.md#16-上述优化的现项目实现与验收入口2026-11-14)。下表历史版本/工具计数不作为当前安装/验收结论。

## 状态口径

**已有**表示已交付功能，不代表所有异常、硬件和迁移路径均已验收；**部分已有**区分可用基座与待完善项；**规划中**写触发条件，不承诺日期；**明确不做**须有决策依据。三端差异及实测范围单独说明，禁止把设计当实现或把自动化当设备验收。

当前维护优先保障 PC 服务端 / Web / PWA、arm64 Android 纯客户端和 Windows 桌面壳（Android 内嵌模式已随 Phase 1 退役；Termux 为既有可选路径；`qimeng_api35` 用于连接模式验证）。NAS/其他目标环境另行验收，不重启此前已关闭事项。

[优化任务书](OPTIMIZATION_TASKBOOK_20261025.md)已选代码/职责整理及首批自动化已实施；原专项量化、逐阶段故障和扩展交互未全覆盖，缺口见任务书§11，R01–R07仍待选。用户不承担手动维护步骤；审查执行见[AGENTS](../AGENTS.md#review-guidelines)。

## 能力域

2026-11-12 AI 工具增量：新增 `asset.upload.prepare`/`asset.upload`/`library.scan` 与 `media.ingest`，命名计划图片/视频分序及旧计划失效，显式改名编码防错，并保留 MCP 远程错误语义；平台/契约 1.5.0。真实 Go+stdio MCP 六项与本次模型手动调用已验证，完整范围/构建/CI/双端安装状态见 [HANDOVER](HANDOVER.md)，不能沿用以下历史计数/测试记录当作当前 head 的通过或安装证据。

| 能力域 | 已有能力与依据 | 真缺口/触发条件 | 状态 |
|---|---|---|---|
| 媒体库 | 注册、全量/增量扫描、日期网格、相册、目录与回收站；Phase 3（`P3-1`，已合入 `master@0a6e0e9c`）补齐删库/停用主动非阻塞取消在途扫描与监听；Phase 4（`P4-1`–`P4-4`，PR #77）新增 Migration `0027`（`content_sha256`、`content_version`、`file_intents`、`asset_merges`）、`bgbudget` 三级后台 I/O 调度器与低优单并发限速 SHA-256 补算、崩溃恢复意图与双 `os.Root`/Windows 大小写改名保护、扫描搬家哈希保身份（`reconcile` 升级）、乐观锁无损替换 `POST /api/v1/assets/{assetId}/replace`、同指纹重复体检与同 `library.kind` 事务合并（[ADR-0059](adr/0059-同指纹重复合并与浏览事件归并例外.md)）及 Web `/app/maintenance/duplicates` 体检页（跨 `kind` 严格隔离、二次确认并副本入回收站）；Phase 6（`P6-1`/`P6-2`）新增 Migration `0029` 基于 1024px 缩略图的 dHash/pHash 后台补算、只读视觉相似候选聚类 `GET /api/v1/duplicates/similar` 与 MCP `duplicate.manage(action="similar")` 只读审阅（严禁自动删重或跨 SHA-256 合并）；[文件规则](domain/files.md) | 动态库监听/结构事件保身份对账和有界队列已通过云端验证并曾部署至旧 PC/arm64 包（Phase 1 起 Android 已收口为纯客户端），删库取消在途扫描与 Phase 4 内容指纹/文件安全/重复体检合并已过云端 `-race` 与 Windows 原生门禁（PR #77，8420 PC 未装机验证）；Phase 6 感知哈希补算、视觉相似候选 API 与 MCP 审阅处于分支源码/测试交付阶段，8420 PC 未装机验收；虚拟合集、多库切换体验待具体需求 | 源码/测试交付（Phase 4 已合入、Phase 6 分支交付）；8420 PC 未装机验收 |
| 检索/筛选 | FTS5、出处/角色/作者维度、建议补全；Phase 3（`P3-1` / `P3-2b`，PR #75 待合入）新增 `searchtoken.Match` 尾数分词兼容（`天使15` 命中 `天使 15`、防误命中 `天使 150`、`2B`/`MP4`/`H264`/`(15)` 零回归，列表/总数/facets 同谓词），Android 搜索框支持 `TextFieldValue` 保留 IME 组词与中间光标、点击词丸置尾及右侧 `×` 清空保焦点；Web 搜索结果文件名可辨认、详情完整文件名；Android 搜索结果缩略图下短名单行省略、详情完整名与复制；[筛选](domain/filtering.md)、[匹配](domain/matching.md) | 检索高亮；数字段判定为 ASCII 邻接，单个数字关键词仍偏宽（已文档化）；PR #75 待合入，双端真机搜索 IME/现场验收待发包 | 源码与云端门禁交付（PR #75 待合入）；安装/真机验收见 HANDOVER |
| 作品编号与组图命名 | 命名约定「作品名 作品编号 (页码)」：一组多图只占一个作品编号、页码独立；Go 命名解析纯函数（server/internal/filing/workname.go）区分主编号/页号，`GET /assets/name-suggestions` 对组图页建议下一作品编号而非页码；AI 工具层规划引擎按「识别分组→分配作品编号→生成页码→预览确认→写入回读」执行，补图只追加页码、缺页不重排、并发回读校验；[文件规则](domain/files.md)、[任务书 §6.6](AI_PLATFORM_TASKBOOK.md) | 真实批量整理/并发执行、乱码名与 AI 分组证据的现场验收；服务端无作品表（编号仍是文件名约定，未来影视/剧集需要时再走领域设计） | 源码与合成测试交付；现场未验收 |
| 缩略图 | 单档 `1024px` WebP（策略 `v5`，`webpQuality=85`，缺 libwebp 降级 JPEG）、封面/代表帧策略、EXIF `-noautorotate` + 显式滤镜转正、4 KiB 容器魔数探测（兼容 `.mkv` 伪装 `.mp4` 等错配容器）、`warmup_concurrency=2` 低并发后台预热、`os.Root` 孤儿缓存估算与 1 小时周期自动对账清理；过渡期 `size=sm|md|lg` 全映射 `1024px` 且 `thumbUrl == thumbUrlMd`，Web 已去冗余清晰度切换，Android 网格邻位预取改仅磁盘预热且默认 `DiskCacheQuota` 升至 `2GB`；[缩略图](domain/thumbnails.md) | PR #74 已合入 `master@b8f2479b`（8420 PC 与真机未装机实测）；Phase 2b 协议正式删除 `size`/`thumbUrlMd` 留待双端新包稳定后执行 | 已合入 `master@b8f2479b`；装机实测待发包 |
| 桌面播放 | Tauri WebView2 + 标准 ArtPlayer，共享 Web UI；Phase 3（`P3-4`，PR #75 待合入）新增保存服务器前 Rust 侧 `.no_proxy()` 匿名探活 `GET /api/v1/instance`（5s/禁重定向/≤64 KiB/校验 `instanceId`，失败不覆盖配置）、主/受管子窗完整 origin `(scheme, host, port_or_known_default)` 守卫（`on_navigation` + `on_new_window`）与切服自动关闭旧服子窗；[桌面说明](../desktop/README.md) | 无自动更新器（自用接受）；libmpv 路线已废弃，不列未来接线任务；PR #75 待合入且 Windows 桌面壳实跑待发包后验收 | 已有（P3-4 PR #75 待合入） |
| 局域网连接 | Android 连接服务端（最近 5 个成功地址记忆、历史优先及 IPv4 UDP 发现；原 Android 本机内嵌切换已随 Phase 1 退役）；Phase 3（`P3-2a` + `P3-3`，PR #75 待合入）新增服务端匿名只读 `GET /api/v1/instance`（持久化 `instanceId`）与 Android LAN ↔ Tailscale 主/备地址无感自动切换（严格 `{primary, fallback}` 白名单、蜂窝跳过私网、先匿名核验 `instanceId` 再 `POST /api/v1/auth/verify`、禁 UDP 发现切登录态、同实例上传续传与 SSE 重连）；[连接说明](../android/README.md#登录与局域网连接) | IPv6-only/容器 bridge 走手填，跨 Wi-Fi/网线与 NAS 设备另验；PR #75 待合入，蜂窝↔Wi-Fi Tailscale 真机切网待发包验收 | 已有（P3-3 PR #75 待合入） |
| 外网访问 | 隧道访问架构已决策；SECURITY 远程访问节 | Tailscale 实际启用/引导待远程需求，不能写成已部署 | 设计已定；启用规划中 |
| 多用户 | 表结构预留，当前单用户实现 | 多用户运行时能力；用户需求触发 | 规划中 |
| 便携备份/迁移 | 原 `qimeng_backup.json` 跨端导入导出与 `server/internal/portablebackup` 已随 Phase 1（`P1-2`）退役；数据库历史迁移 `0001`–`0026`、已迁入个人数据与服务端《作者总表.txt》两代镜像布局完整保留；[历史规则与保留口径](domain/migration.md) | 不再维护跨端 JSON 备份同步；灾备与跨机迁移统一走「库文件快照与本地恢复」 | 已随 Phase 1 退役（历史迁移与个人数据保留） |
| 库文件快照与本地恢复 | 在线 SQLite 热备快照（`VACUUM INTO` + 写 `.tmp` → `PRAGMA integrity_check` → 写 `.sha256` → 原子转正，轮转联动清理 `.sha256`）、定时轮转、API 调度热生效；Phase 1（`P1-1`）新增离线快照恢复 CLI（`qimeng-server restore-snapshot`，支持 `--dry-run`、`--remap-root` 跨机路径重映射、`.sha256` 与完整性校验及旧库保护备份）；[备份 API](api/backup.md)、[恢复指南](RESTORE.md) | Web 调度卡按用户要求撤下，不列接口缺口；`restore-snapshot` 与原子热备已过 PR #71 云端 Linux `-race` 与 Windows 回归，**尚未在 8420 PC 安装或实机恢复验收**；远端/异地备份与未来 NAS 恢复待验收 | 源码实现 + 云端门禁已通过（PR #71）；8420 PC 未安装验收 |
| 统计/推荐 | 事件流、物化趋势、周期排行榜、个人浏览回顾、可调推荐；[统计](domain/statistics.md)、[推荐](domain/recommendation.md) | 双端消费精确计数/窗口汇总/同轴趋势；浏览回顾替代重复候选区（首访/回访、等长窗口兴趣变化、24小时停留/媒体类型构成），失败与空态分开，见 [消费约束](domain/statistics.md#统计数据消费约束)；当前 head 云端验证及部署边界见 HANDOVER；真实大库/设备验收另计 | 已有 |
| Android | 纯客户端浏览/播放/上传/整理、离线事件队列、单池 `image_cache_nas` 磁盘缓存（安全清理废弃 `image_cache_local`）、Media3 外挂字幕播放；Phase 1（`P1-3`）移除内嵌 Go 服务端（`libqimeng.so`/arm64 ffmpeg 打包）、`DeviceApply*`、`LOCAL` 缓存池与手机端跨端备份，云端 `build-apk.yml`（`46446153534`）已产出纯客户端轻量 APK；[Android 入口](../android/README.md) | 纯客户端源码与云端 `android` / `build-apk` 门禁通过（PR #71），**真机尚未安装新纯客户端 APK**（日常真机仍运行旧版 0.2.3/code38，见 HANDOVER §0.2）；真机首帧字幕、后台上传与长期运行待装机验收 | 源码实现 + 云端门禁已通过（PR #71）；真机未安装验收 |
| 上传/同步/整理 | 直传、双端分片续传、目录拖拽、SAF/分享、归档一键上传（原 `localsync` 已随 Phase 1 退役）；Phase 4（`P4-3`，PR #77 待合入）在直传/分片/ingest-local 三通道补齐结构化 `duplicatePolicy`（`allow`/`skip`/`reject`，返 `duplicateMatches` / `409 DUPLICATE_ASSET`）与原件无损替换 `POST /api/v1/assets/{assetId}/replace`（强校验 `content_version`，旧原件入回收站）；[API files](api/files.md) | 首次手机上传使用本次时间、归档再传PC/NAS保留，七天完成凭据、会话预算和手机归档外部上传后释放已云端验证并部署，状态见 HANDOVER；三通道防重与无损替换已过 PR #77 云端门禁待合入与现场实测；真实设备全流程另验收 | 已有；PR #77 待合入 |
| 本机同步 | 原 `server/internal/localsync` 与 `syncchannel` 已随 Phase 1（`P1-2`）整体退役；历史表与溯源值 `local-sync` 保留 | 同机媒体批量入库由 `POST /libraries/{id}/ingest-local` 或常规上传承接，不再维护 30s 目录轮询同步通道 | 已随 Phase 1 退役 |
| 标签/收藏/点赞/时间轴 | 各端管理和事件联动；[行为规则](domain/engagement.md) | 2026-11-06 第二批需求取消标签加密、外部代号与 AI 标签维护（[ADR-0052](adr/0052-外部AI维护需求修订.md)）；标签维持现行明文/FTS/UNIQUE 与搜索筛选关联语义，不再做隐私增强 | 基础能力已有；加密明确不做 |
| 作者/词表 | TXT/COS双体系、资产编辑、作者新建/改名/删除、词表维护与并集合并；附属公开档案、候选审核、认证头像代理与可选资料/RSS检查；[作者](domain/authors.md) | 档案Web/API已随3525cb6a部署，Android code23已静默安装但按要求未启动验收；真实身份资料仍需审核且本轮未填充；重复作者合并端点已实现（第六百九十一笔；不可撤销）；本轮 AI 工具层已交付作者批量清理/去重（cleanup prepare/apply、merge、档案 prepare/update）与人工字段保护/计划指纹/回读，现场未验收（[ADR-0052](adr/0052-外部AI维护需求修订.md)）；COS由目录管理，手工改名/删除不适用 | 已有；AI 清理工具源码交付、安装/真实库未验收；安装范围见HANDOVER |
| 监控/探针 | 内置状态、指标、维护页；[监控](OBSERVABILITY.md) | Grafana 长期曲线后置；访问日志及脱敏；readyz 媒体根/磁盘检查已云端验证并部署，边界见 HANDOVER | 已有；增强待办 |
| 部署 | amd64 Docker/compose 与 fnOS 历史彩排；[部署](../deploy/README.md) | 当前无 NAS，未来设备重新验收；arm64 按需储备 | 已有交付；目标设备待验收 |
| 新库类型 | normal/cos 接口与分派基座（ADR-0012） | 其他 kind 按实际目录需求接入 | 基座已有 |
| 本机直接入库（2026-11-28） | `POST /libraries/{id}/ingest-local`：读根内源文件移动/复制 + 同管线索引入库（探测/富化/library.changed/文件数指标与 upload 一致）；同分区 rename、跨分区复制+长度/SHA256 复核后删源；目标同内容 `already_present`（源不动）、不同内容 409、绝不覆盖；Phase 4（`P4-1`/`P4-3`，PR #77 待合入）补齐同盘快路径按 `size_bytes` 预检（无撞大小毫秒 rename、撞大小同步计算 SHA-256）与 `duplicatePolicy` 防重；MCP 工具 `asset.ingest.local.prepare`/`asset.ingest.local`（计划 + 确认 + 逐文件 POST + assetId 回读，复用 `asset.upload` 权限，不新增权限门）；[files API](api/files.md)、[SECURITY](SECURITY.md) | 真实大文件/局域网挂载实测与双端 UI 入口未做（AI/脚本直接调 HTTP 或 MCP 工具即可用）；AI 侧存储根 `QIMENG_AI_STORAGES` 与服务端读根 `QIMENG_INGEST_LOCAL_ROOTS` 需分别配置 | 服务端端点、MCP 工具、单测与隔离实测交付；PR #77 待合入；真实大文件/现场验收待做 |
| 外挂字幕（2026-11-28，第二批扩宽） | 服务端按「5  字幕」目录约定解析 sidecar：原生 ass/ssa/srt/vtt 原样发，sub/sbv/lrc/smi 服务端转 WebVTT 后下发（客户端零改动）；语言段放宽（zh/zh_cn/chs/GB→zh-Hans、zh_tw/cht/big5→zh-Hant、eng/jp/jpn/kor 等）并统一成 BCP 47，无语言段的纯 xxx.ass 记 und；正文编码统一转 UTF-8（BOM 优先，回退 GB18030→Big5→Shift-JIS，单文件上限 8 MiB）；`GET /assets/{id}` 下发 `subtitles[]`（lang/format/sizeBytes/url/isDefault/label，签名直链 `GET /media/sub/{id}?lang=`，Range/缓存头与原件同款）；随包字体接管 .ass 的 Microsoft YaHei→Noto Sans SC Bold、Arial→Liberation Sans Bold（[FONTS](FONTS.md)，含 SHA-256/许可）；Web/桌面 ArtPlayer 用 assjs 渲染 ASS（画布外层 `.qm-ass-subtitle-layer` 固定 z-index，规避 assjs resize 重写 `.ASS-box` 内联样式抹掉 z-index 导致字幕被视频盖住）、srt/vtt 走原生 track、字体经 @font-face 别名+`document.fonts.load` 预载；清晰度/倍速/字幕为点击常驻面板（非 hover selector），字幕位置固定、控制条显隐不位移；Android Media3 以 `MediaItem.SubtitleConfiguration` 挂轨（isDefault 标默认）、视频尺寸回调前隐藏 SubtitleView 防首帧字号过大，并在设置面板按服务端 label 选轨；[browse API](api/browse.md) | ASS 高级特性（矢量绘图 `\p`、卡拉 OK 时序、HTML 样式）assjs 与 Media3 SsaParser 均不完整；Android 的 SSA 解析器不保留 Fontname，只能做视图级 typeface 覆盖（与 Web 按名分发的差异见 FONTS 已知差异）；Big5/Shift-JIS 在 GB18030 之后探测，多数会被 GB18030 先「成功」解出错字（尽力而为）；MicroDVD 无帧率指令时按 25fps；字幕文件增删不触发库扫描（详情实时读目录）；控制条可见时允许压住底部字幕（用户 2026-11-28 否决上移方案，条子隐藏后原位置可见）；Android 首帧尺寸修复待真机复验 | 源码与本地单测交付；Web 桌面 Chromium 已走查（含生产 dist），Android 真机走查待做 |
| 视频画质/插帧 | Web/桌面 HTML5 视频与 Android Media3 原片播放 | 未接入视频超分、HDR 增强或插帧；Go 可调度外部处理，实时增强须适配播放器帧/GPU 管线及目标硬件，不能按 Go 插件加载等同处理。用户 2026-10-22 决定暂时不做，PC/手机均不列入当前实施计划；重提时再评估 | 暂缓；未实现 |
| 插件/外部扩展 | OpenAPI 与三端 SDK 可作外部工具接入契约；内部模块、库 kind 可按源码扩展（ADR-0012/0019） | 无通用插件安装器、运行时注册/加载、独立权限和兼容版本协议；第三方插件须按其具体协议评估适配，不能直接通用安装 | 接口基座已有；插件运行时未实现 |
| 外部AI接入平台（AI 工具层） | 按[统一任务书 V2](AI_PLATFORM_TASKBOOK.md)与 [ADR-0056](adr/0056-独立AI接入平台架构.md) 交付；Phase 5（`P5-4`）收口为版本 **`3.0.0`** / 工具契约 **`4.0.0`** / 规则 **`2026-12-06.1`**（**19 个高内聚工具**、4 领域、6 配方），彻底移除已退役 `maintenance.*`（`D-02`），建立 **11 场景隔离 `guide(scene)`**（≤2KB/张）、普通写一步直执行 + `dryRun`（三项高危强制 `confirm=true`）、`asset.ingest` 批量本机入库与 `folder` 展开快路径、原生自包含 `twitter.archive` 引擎（仅经 Go `ingest-local/batch` 入电脑 COS 库，零 ADB）、`author.avatar.update` 离线头像缓存写入（§21.4）与 `env_paths.py` 脱敏 `QIMENG_*` 环境变量抽象；Phase 6（`P6-2`）保持 19 工具不变，扩展 `duplicate.manage(action="similar")`（`GET /api/v1/duplicates/similar`，`read` 放行无需 `confirm`）与 `guide(scene="duplicates")` 支持基于 1024px 缩略图 dHash/pHash 的只读视觉相似候选审阅（严禁自动删重或跨 SHA-256 合并）；保留只读查询、研究、受控产物 `artifactRef` 与可信端任务恢复 | 真实 AI 客户端盲测、Windows 客户端写入现场验收、NAS 执行器与多执行器验收；Web 无 AI 客户端管理 UI、无动作级确认 token、无多实例共享限流；Phase 6 `duplicate.manage(action="similar")` 为分支源码/纯 Python 单测交付，与真实 Go 服务端联调及 8420 PC 装机验收待闭环 | 源码/测试交付（3.0.0/4.0.0/2026-12-06.1，19 工具，含 Phase 6 `similar` 只读审阅）；8420 PC 未装机验收 |
| AI 作品研究/受控产物/可信恢复/分发（2026-11-14 后续） | `research.work` 单图/视频只读研究（nameHint 可选、候选恒 unconfirmed、`businessWrites=0`）；`artifactRef` 抽帧/研究 JSONL/证据跨工具接续（HMAC/TTL/实例+凭据+版本绑定，拒替换/篡改/跨上下文）；`admin task status/list/reconcile/renew` 可信端恢复（GET 回读三态、预算按实例/凭据隔离、只核销可验证预留、续期只增不清零）；`package.py` 最小可移植 bundle、逐文件来源清单与基础/可选依赖 doctor | 真实 Lens/provider 作者识别率与外部 provider 受限仍只能如实 unresolved；远程 Streamable HTTP MCP、动作级确认 token、真实 NAS/多执行器与独立模型测试边界见 HANDOVER | 源码交付；云端门禁与实际验收状态见 HANDOVER |
| Go 细粒度权限与 AI 客户端凭据 | [Go API 缺口与 AI 客户端权限模型](AI_PLATFORM_API_GAPS.md) + [ADR-0057](adr/0057-AI客户端凭据与细粒度权限模型.md)：G1/G2/G8（凭据/scope/撤销/审计）与 G4（外部执行器领取）已落地源码——migration 0025/0026、aiauth、method+path scope 强制、未映射写默认 deny、管理端点仅管理员会话、审计查询、按客户端限流；Phase 1（`D-01`）在 `aiauth` 对存量已退役 `device.apply` scope 做显式降级忽略并打 Warn，防止旧凭据触发 fail-closed 阻断 | 动作级确认 token、多实例共享限流、Web 管理 UI、未来作品模型（G7）、真实管理员验收与越权测试；设备结果包相关 scope 已随 `deviceapply` 退役 | 源码实现 + 云端门禁已通过（PR #71）；8420 PC 未装新包 |
| 独立 AI 客户端凭据/scope/审计（ADR-0057 P1/P2） | migration 0025（ai_clients/ai_audit）+ server/internal/aiauth + httpapi 鉴权分支：管理员会话行为不变，AI 客户端独立 token/scope/写审计，未映射写默认 403；按客户端令牌桶 600/分、突发 120（0 关闭，429 + Retry-After）；`qimeng ai-client` 本地管理，明文 token 只输出一次；Phase 1（`D-01`）对存量 `device.apply` scope 兼容忽略不阻断其余有效 scope | Web 管理 UI、动作级确认 token、多实例共享限流、真实 AI 客户端接入与真实库验收；撤销/轮换约 5 秒缓存生效 | 基础能力已随旧包安装；Phase 1 `D-01` 兼容改动已过 PR #71 云端门禁，8420 PC 未装新包 |
| Android 后台设备任务 Worker | 原 Android `DeviceApply*` Worker/页面与本地内嵌拉起链路已随 Phase 1（`P1-3`）整体移除；原分析文档见 `docs/android-background-execution.md`（历史留档） | 不再维护手机后台结果包应用通道 | 已随 Phase 1 退役 |
| 维护任务队列 | `server/internal/maintenance` 账本 + migration 0023 三表 + `/api/v1/maintenance/jobs` 与 `/api/v1/maintenance/executor/*` 通道、Web 任务中心；Phase 1 按裁决 `D-02` 冻结不扩、完整保留源码与测试。[维护任务 API](api/maintenance.md)、[ADR-0054](adr/0054-持久维护任务队列.md) | 留待 Phase 5（`P5-3`）结合 AI 工具收敛终审整件退役（保留旧迁移表）或极简保留；真实外部执行器与 NAS 未验收 | Phase 1 冻结保留（待 Phase 5 终审） |
| 设备结果包 API | 原 `server/internal/deviceapply` 包与 `/api/v1/device/apply-tasks*` 端点已随 Phase 1（`P1-2`）整体退役；数据库 migration `0024`/`0026` 历史表保留不动（`D-01` 同步保旧凭据兼容）；历史设计见 [设备结果包 API](api/device.md)、[ADR-0055](adr/0055-手机无前台维护结果包协议.md) | 不再维护跨端结果包分发协议 | 已随 Phase 1 退役（历史迁移与表数据保留） |
| 研究/核验 API | 服务端 provider 网关与 Lens 代理：`GET /api/v1/research/context`、`POST /providers/{provider}/query`（fxtwitter/pixiv/yandere/e621/wayback/steam/bing 固定矩阵）、`POST /lens`（multipart，loopback sidecar，未触碰 `sidecar.go`）；Phase 1（`P1-5`、`D-17`）新增显式代理出口配置 `research.provider_proxy` / `QIMENG_RESEARCH_PROVIDER_PROXY`（默认空 100% 保持原直连+公网校验，配置后经显式代理规避 TUN fake-IP `198.18.0.0/15` 拦截，继续强制 HTTPS-only、域名白名单、禁重定向、超时、响应体大小上限、代理凭据脱敏与代理不可达 fail-closed 绝不静默直连）；[研究 API](api/research.md)、[ADR-0053](adr/0053-研究流水线API集成.md) | 默认关闭；显式代理出口与正反单测矩阵已通过 PR #71 云端 `-race` 与 Windows 门禁，**尚未在 8420 PC 装机验证真实 FlClash 代理与外部平台查询**；Bing/第三方接口改版只能回退；Lens `links` 常空；证据目录无自动轮转 | 源码实现 + 云端门禁已通过（PR #71）；真实代理/8420 PC 未装机验收 |

## 可靠性与工程待办

| 范围 | 当前结论 | 仍需处理 |
|---|---|---|
| 本轮性能与可靠性源码 | S01–S08/Q01–Q10实现与结构审查已在[PR #12](https://github.com/Surtr42u/qimeng-media/pull/12)，现用192ebaaa精简包已安装PC/原手机，本次隔离后端验证旧版本拒绝与v2不重复；旧九组为8f6a3a3c历史证据；具体职责与验证见[任务书](OPTIMIZATION_TASKBOOK_20261025.md)§10/§11 | 安装已核对同源完整门禁/身份/签名，用户不等新增自动审查；反复大批量上传不属此次个人验收，专项量化/逐阶段故障/扩展交互未齐事实保留（任务书§11）。Q06真实失败阻断/正常成功上传均已验证（工件为5eaa181c，未部署）。Q09仅四个合成浏览器场景及确定性Android单测，设备/窗口/NAS另验；R01–R07产品候选待选 |
| 扫描/恢复 | ADR-0039 自动化通过；静态链接拒绝、恢复意图和固定落点重试 | 本机真实两卷成功/冲突/中断已测；NAS 卷权限/掉电验收仍待执行；外部换链仍是 SECURITY 接受边界 |
| 备份/统计 | ADR-0040 身份守恒、事务重建、并发/失败重试回归通过 | 旧聚合不擅自清洗；真实设备迁移/恢复验证 |
| 缩略图/预取 | 表示身份贯通（`v5` 单档 `1024px`）、预取检测策略指纹 `thumbnailVersion`；缺失尺寸后台准备、`os.Root` 孤儿对账与指标、Web 精简冗余档位、Android 仅磁盘邻位预取与默认 `2GB` 缓存上限；PR #74 已过云端门禁，装机及合成验证边界见 HANDOVER | 相同 size/mtime 原件改写属检测边界；PR #74 待合入与真机/大库实测 |
| 原件灾备 | PC 完整副本和必要数据/9 个原件样本恢复曾核对通过；本轮额外备份已按用户要求删除，两个批次目录均不存在 | 历史验收不等于当前持有可用副本；不自动重建或扩大测试。手机备份/恢复本轮不做；未来需释放原件时重新确认独立副本（RESTORE） |
| 鉴权/数据权限 | 多会话和单会话登出已有 | 远程吊销端点、401 专用错误码；设备退役/远程常态化触发。DB/WAL/快照 0600 加固待办 |
| 容器/CI 供应链 | 基础构建与 CI 已有 | Actions SHA/只读权限、镜像 digest、出包 Go 补丁与 sdk.lock 门禁已对齐；非 root/降权叠加配置已提供，当前镜像构建和目标卷权限待验收 |
| 依赖漏洞门禁 | 五类生态、六个目录配置的每周候选及自动安全升级 PR 已恢复；人工审阅后合并，门禁与开关规则见 [SECURITY](SECURITY.md#依赖与供应链) | #2～#15 已合并，glib 上游补丁及 release 回归通过；2026-10-20 核验基线 70764391 的主分支 CI/安全/文档成功、GitHub 未解决漏洞告警为 0。后续新 PR、扫描与运行包部署分别核验，不能据此声称所有 Cargo 警告为 0 |
| 服务端结构/查询 | 作者预聚合，上传/回收站/同步/TXT/便携备份编排下沉；列表先定页、限定日期索引路径、总数/分桶合并（ADR-0042/0043） | 存量写入编排渐进处理；复杂筛选、稀疏库、冷缓存与真实库测量，见 [查询策略](domain/filtering.md#查询执行策略与性能边界) |
| 统计热榜性能 | 按资产窗口聚合 open 再展开关联；旧 SQL 字段/顺序对照与索引计划通过（ADR-0044） | [合成共享场景已测](domain/statistics.md#热榜查询策略与性能边界)；真实库分布、窗口与目标硬件另验收 |
| 推荐冷启动性能 | 已安装基线具备ID快照跨页复用/双seed输入复用及store宽窄装载（ADR-0044/0046）；现用精简包保留直接ID、seed无关准备复用、逐项LRU和可取消共享生命周期；上轮个人规模电脑分页证据见HANDOVER历史记录 | [窄/宽/空/半量及双 seed 合成基准已测](domain/recommendation.md#16-输入装载策略与性能边界)；完整顺序冷算/双 seed 预热有分配和 CPU 代价，容量淘汰会重排，真实库与目标硬件需复测 |
| 推荐排序质量 | 规则评分及有界同分桶打散；修正相邻分差链式吞桶，标签与缓冲优化（ADR-0045） | [评估边界](domain/recommendation.md#17-算法评估与本轮调整)：作者/出处去重、时间衰减/负反馈未实现，实际偏好质量仍需反馈对照 |
| 作品名联想性能 | 命名族按空格边界查表取最短已有前缀，避免全族互扫；[合成基准与原算法对照](domain/files.md#作品名联想执行策略与性能边界) | 文件名专用投影与快照词条预归一化已落地，旧结果/并发词层对照及合成基准见专题；真实设备端点性能待测；本批部署状态见 HANDOVER |
| 排行小页排序 | 标准库堆选择前 offset+limit 项，热度/mtime/同分稳定序及分页回归通过；[边界与基准](domain/recommendation.md#排行执行策略与性能边界) | 专用热度键与当前页累计计数装配已落地，周期榜不先读全量原始事件；总榜/日统计聚合仍随规模增长，深页/真实设备待测；本批部署状态见 HANDOVER |

## 明确不做

| 项目 | 依据 |
|---|---|
| 公网裸端口映射/自管 HTTPS 直连 | ADR-0006，只走隧道 |
| 实时转码、查看时按需缩放原件 | ADR-0002 与用户查看原件要求；远程按需转码档位仅为 PROJECT_PLAN 储备，不能自动实施 |
| 原生AI识别引擎/人脸聚类、iOS、公网多租户 SaaS | ADR-0002 与产品定位；外部AI研究维护按ADR-0051/0052纳入规划 |
| 跨端 UI 框架（Flutter/RN/Compose Multiplatform） | ADR-0008 |
| 旧 UI 协议扩展组：收藏/历史多选筛选、history 作品维、统计旧口径组、标签逐条即时移除、facets 作者收窄（原台账 #29～#34）及榜单批次播种入口（#21） | 用户 2026-09-20 放弃全量旧交互复刻；本条记录放弃范围，已独立交付的相关端点不因此退役，端点现状查 OpenAPI/API 专题 |

## 维护

只改受影响域；功能、实现状态、自动化验证、设备验收分开表述。缺口销项直接更新本表，过程进 CHANGELOG；不在文件头累积更新记录，不在 HANDOVER 复制完整待办。未来储备及里程碑见 PROJECT_PLAN，提案先查 ADR 状态。
