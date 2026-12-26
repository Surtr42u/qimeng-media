# 绮梦影库 · 外部 AI 接入平台现行任务与边界契约

> [!NOTE]
> **现状与归档说明（2026-12-26）**：[PR #104](https://github.com/Surtr42u/qimeng-media/pull/104)（`master@00e4df8d`）已合入双域内置层级标签支持（`T-04` / [ADR-0060](adr/0060-双域内置层级标签与动态自适应推荐.md)）与端点 `instanceId`/备选端口池适配（`T-08`），[PR #106](https://github.com/Surtr42u/qimeng-media/pull/106) 已登记生产库 sidecar 标签植入结项；工具平台现行基线 `3.0.0 / 4.0.0 / 2026-12-26.1`（19 工具 + 11 场景 `guide(scene)`，`tools/list` 为 `14,667 B / 4,191 tokens ≤ 4,500 tokens`，内置纯标准库 Keep-Alive HTTP/HTTPS 连接池与 13 根图集标签树防打散引导，详见 [`HANDOVER.md`](HANDOVER.md)）。已彻底退役 Android 内嵌 Go 服务端、`deviceapply`、`portablebackup`、`localsync`/`syncchannel` 与重型 `maintenance` 异步队列（历史迁移 `0023`/`0024`/`0026` 保留）。原 2026-11-07 平台基线任务书的历史指令（`§0`–`§18`）已归档至 [`history/AI_PLATFORM_TASKBOOK_V2_ARCHIVE.md`](history/AI_PLATFORM_TASKBOOK_V2_ARCHIVE.md)，本文仅保留现行生效的架构边界、命名/整理硬契约与 `§19`–`§21` 运维约束。

- **唯一权威关联**：协议见 [`api/openapi.yaml`](../api/openapi.yaml)，架构决策见 [`ADR-0056`](adr/0056-独立AI接入平台架构.md) / [`ADR-0057`](adr/0057-AI客户端凭据与细粒度权限模型.md)，工具实现与配置清单见 [`tools/ai_maintenance/README.md`](../tools/ai_maintenance/README.md)，分发见 [`AI_PLATFORM_DISTRIBUTION.md`](AI_PLATFORM_DISTRIBUTION.md)，现行装机与待验收边界见 [`HANDOVER.md`](HANDOVER.md)（已结项重构台账归档见 [`重构归档`](history/REFACTOR-RUNBOOK-ARCHIVE-20261221.md)）。

## 现行平台基线（`3.0.0 / 4.0.0 / 2026-12-26.1`）

1. **两层漏斗与 19 个高内聚工具**：`tools/ai_maintenance/` 仅用 Python 3.13 标准库，将工具面收口为 19 个工具（`system`/`media`/`author`/`research` 四域）与 **11 场景隔离 `guide(scene)`**（单次响应 ≤2,048 B UTF-8）；`health.check` 默认 `includeEnv=true` 轻量探测 `/api/v1/system/diagnostics` 输出脱敏 `localIngestReady`/`localIngestWarnings`，并可选按需挂载系统诊断（`includeDiagnostics`）、服务端日志（`includeServerLogs`）、客户端日志（`includeClientLogs`）与自动诊断包只读查阅（`includeDiagnosticBundles`/`diagnosticBundleId`/`trigger`，老服务端 404/403/5xx 优雅降级为 `available=false`，兼容别名 `system.diagnose`/`system.logs`/`client.logs`）；`rules.json` 为唯一手写规则源（`toolCatalog.version` `3.0.0`，`fields.authorProfile.requiredForPut` 与 OpenAPI `CreatorProfileWrite` 对齐且含 `remark`，11 场景 `tools` 列表与 `guides.py` 严格同源），严禁硬编码库 UUID、本机绝对路径、私人账号或 Cookie（仓外路径统一走 `QIMENG_*` / `SHIGUANG_BOT_ROOT` 环境变量抽象）。
2. **Go 硬兜底 + 受控写入与防呆自愈**：所有业务写操作一律经 Go `/api/v1` 与 `aiauth` scope 校验（禁止直写 SQLite/TXT）。普通写工具一步直执行并支持 `dryRun=true`；高危写（`asset.trash` / `duplicate.manage(merge)` / `author.upsert(merge)`）强制 `confirm=true`；`duplicate.manage` 已对齐 `duplicate_ignores`（`ignores` 只读查看无需 `confirm`、`ignore` 批量允许整组/单对支持 `dryRun=true`、`unignore` 幂等撤销单对支持 `dryRun=true`，两类写操作维持服务端管理员会话独占边界，AI 凭据透传 403 `FORBIDDEN_SCOPE` + `nextAction`）；`files.browse(search)` 主动标注 `ageSeconds`/`likelyIncomplete`/`incompleteReason` 与页级 `incompleteCount`/`warning`，`asset.ingest` 本地快路径前置拦截/跳过临时后缀与 0 字节文件（`INCOMPLETE_MEDIA` / `skippedIncomplete`，Go 侧校验 `library.write`），`mode="upload"` 支持单文件与批量 ≤100 项兜底（Go 侧校验 `asset.upload`）并自动串联 `asset.update` 写入元数据与回读校验（半成功返 `status="partial"` 严禁重复上传），全工具错误与批量失败项统一附 Just-in-Time `nextAction` 自愈引导（含 `VIDEO_PROBE_TIMEOUT` 可重试提示，严禁误判截断或重下）；命名与缺号自省走 `GET /assets/sequence-gaps`（`asset.sequence_gaps` 支持 `compact=true` 省略 `items`）与 `POST /assets/batch-organize`（`D-19` 保持 `<库根父目录>` 同级 `5  字幕` 等目录拓扑）。
3. **作品编号与组图命名（原 `§6.6`）**：沿用「`作品名 作品编号 (页码)`」约定（一组多图共占一个作品编号、页码独立、补图追加页码、缺页不重排）；纯函数解析以 Go [`server/internal/filing/workname.go`](../server/internal/filing/workname.go) 与 [`docs/domain/files.md`](domain/files.md) 为准。
4. **研究、产物、端点发现与可信恢复**：`research.work` 保持纯只读零业务写入；`fileRef`/`artifactRef` 绑定授权根与 HMAC/TTL 且不暴露物理绝对路径；工具层支持可选 `QIMENG_RUNTIME_ENDPOINT_FILE`（配合 `QIMENG_API_BASE` 未设或 `auto` 时安全只读 ≤16 KiB 普通文件 `runtime-endpoint.json`，拒符号链接/非回环且报错不泄路径，显式 `QIMENG_API_BASE` 优先，`client.py`/`package.py doctor`/`task_controls.py` 未设或 `auto` 分支同源），解决 `BL-PORT-1` 自动切端口后 AI 工具断连；未决写入核销与预算续期仅走可信执行端 CLI `admin task status/list/reconcile/renew`（已移除退役 `maintenance.*` 回读处理器）。
5. **轻量契约防漂移守卫**：`tools/test_ai_contract_consistency.py` 维护 3 项低维护成本守卫：① 禁止孤儿 `tools_*.py`（须被 `registry.TOOLS[*].handler_ref` 引用或被非测试模块导入）；② 全量 19 个注册工具对真实 `api/openapi.yaml` 均须保持 `supported`；③ `catalog.TASK_ALIASES` 中声明的 `playbook` 均须真实存在于 `rules["playbooks"]`。

## 19. 尾章：任务族分层缺口与 P0 止血（2026-12-05 用户反馈）

### 19.1 用户反馈

X/Twitter COS 归档是特例：按账号增量抓取、暂存筛图、断点/拒收/`[撤回珍藏]` 保护；其他 COS 通常是“给一个文件夹的图包”，走批量扫描/展开/入库。两者工作流、状态、凭据、失败语义不同，应在基底分开，不应共用任务入口；混用会让 AI 加载无关上下文、选错工具，把两类任务都做错。

### 19.2 历史止血背景（规则层隔离）

早期止血曾通过分离 `x.cos.archive` 规则与 `recipes/pack.ingest.json`（明确不走 HTTP 上传）并声明单一注册表权威来暂时缓解任务族混淆，但尚未从工具契约与查询层解决根本分叉。

### 19.3 原计划未覆盖的实际问题

早期工具层把数据层已存在的任务族分叉抹平了：

- 数据层已分开：`authors.type=cos/regular`、`libraries.kind=cos/normal`、COS 库 `authorAttach=false`、COS 作者由目录扫描创建且不走删除/改名/合并/来源/资产作者关联。
- 工具层曾未把分叉暴露出来：`asset.query` 未透传 `cosOnly`/`includeCos` 导致 COS 库查询默认返 0；`author.query` 只能按显示名/ID 搜而无法按 `type`/`q` 命中 X handle；对 COS 作者误调 `/sources` 直接 400，而 X 链接实际在 `profile.xProfile`。
- 任务层曾混用：`media.ingest` 假设“HTTP 上传 + 常规命名 + 关联作者”，但 COS 库 `authorAttach=false`；自然语言场景别名未打通；`pack.ingest` 无法直接传目录 `folder` 展开。
- 外部脚本注册表多副本易漂移，亟需环境变量单点抽象与原生内建引擎。

结论：缺口不只是“缺一个 X 抓取工具”，而是**任务族入口、场景隔离与类型门禁必须建在工具与导游层**。

> **落地状态**：已由 Phase 5（`P5-3c` / `P5-4`）正式实现：MCP 收口为 19 个高内聚工具与 11 场景隔离 `guide(scene)`（单次 ≤2KB，含 `x cos`/`twitter_archive` 等自然语言别名）；`asset.query` 透传 `cosOnly`/`includeCos`；`author.query` 透传 `type`/`q` 且 COS 只读 `profile.xProfile`；`asset.ingest` 支持 `folder` 展开快路径与 COS `authorAttach=false` 门禁；原生 `twitter.archive` 引擎已内置于 `tools/ai_maintenance/` 并通过 `QIMENG_TWITTER_*` 环境变量抽象。

## 20. 外部拾光 TG 机器人 MCP 清理接口与边界收敛（2026-12-06）

> 范围：外部 `shiguang-bot` MCP server 与拾光 TG 机器人，不是绮梦 `tools/ai_maintenance` MCP 本体。重构时保持两者严格分离：外部机器人仍为独立长驻进程、独立 Token，仅通过环境变量松耦合对接待整理区与混合中转目录。

### 20.1 外部 `shiguang-bot` 新增 MCP 工具 `bot_purge_groups`

- 位置：外部 `shiguang-bot` MCP server（`SHIGUANG_BOT_ROOT` 对应工程内的 `server.py`）。
- 作用：硬删除机器人账本记录，不可恢复；执行前自动备份 SQLite（`data/backups/state-before-purge-batch-*.sqlite3`）。
- 参数：`group_id` / `group_ids` / `all_groups` / `confirm`（默认 false，只预览）/ `include_tasks`（默认 true）/ `force`（默认 false）。
- 默认删除：`work_groups`、`work_group_items`、`group_cards`、`group_suggestions`、`group_autofetch`、`group_events`；`include_tasks=true` 时一并清理关联任务/媒体/笔记账本表。
- 不删除：磁盘媒体文件与 Telegram 聊天卡片（卡片仍由 `bot_clear_cards` 独立负责，受 Telegram 48 小时删除限制）。
- 安全门四件套：**先自动备份 + dry-run（`confirm=false`）+ pending guard（存在未移出待传区的组时默认拒绝，须先 `bot_archive_group` 或传 `force=true`）+ `all_groups=true` 必须同时 `force=true`**。

### 20.2 机器人菜单清理入口边界

- 外部 bot 提供底部菜单交互清理与后台异步线程卡片清理，清理账本前先备份 SQLite，且仅清理通知/输入暂存键，绝不触碰 owner 绑定、Token 或磁盘媒体文件。
- Telegram 超过 48 小时的历史卡片无法全员撤回属平台预期行为，不视为故障；卡片清理保持后台线程非阻塞执行。

### 20.3 收敛与重构红线

- **先入库后清理**：必须先经绮梦 Go `asset.ingest` 实际入库并拿到真实 `assetId`（含回读确认），才可触发外部机器人清理，严禁入库前预删。
- **源文件完整性闸门（2026-12-13 增补）**：TG 下载文件入库前必须确认下载器已释放文件句柄、大小/mtime 稳定，并用 `ffmpeg -v error -i <file> -f null -` 全量解码零错误；禁止仅凭文件大小或 ffprobe 元数据判定完整，截断/半截文件一律不入库并重下。
- **多版本按已下载数量命名（2026-12-13 增补）**：不等待未下载的版本；实际下载并校验通过 2 个及以上版本时，按同编号 `(1)/(2)` 命名；只下载 1 个版本时按普通单版本命名，不带版本序号。
- **`bot_archive_group` vs `bot_purge_groups` 分离**：`bot_archive_group` 保持“移出待传区（可恢复）”语义；`bot_purge_groups` 是不可恢复硬删除，必须保留“先备份 + dry-run + pending guard + force”四件套。
- **单一清理入口**：不在绮梦 MCP 侧另造第二套 purge 路径；统一由 `guide("external_tg_inbox")` 约束工作流与顺序，支持机器人直接下载组及大文件手动中转混合流。
- **隐私与解耦**：外部机器人源码、Token、具体私人组名与本机绝对路径绝不写入绮梦仓库，统一经 `QIMENG_TG_INBOX_DIR` / `QIMENG_TG_STAGING_DIR` / `SHIGUANG_BOT_ROOT` 环境变量抽象。

> **落地状态**：已由 Phase 5（`P5-4`）正式实现并随 `2026-12-26.1` 规则包持续维护：`rules.json` 与 `guide("external_tg_inbox")` 收敛先入库拿 `assetId` 再复用外部 `shiguang-bot` `bot_archive_group` / `bot_purge_groups` 四件套的唯一清理语义，补齐 `localIngestReady=false` 回退 `asset.ingest(mode='upload')` 与独立 AV 番号分流 `guide('av_library')` 指引，并在 `env_paths.py` 与 `INSTALL_TEMPLATE.md` 完成三个环境变量的脱敏声明与自检接线；当前已前置对齐 `files.browse` `likelyIncomplete` 标注、`asset.ingest` 本地临时后缀/0 字节拦截（`INCOMPLETE_MEDIA`/`skippedIncomplete`）以及 `SOURCE_BUSY`/`INCOMPLETE_MEDIA`/`VIDEO_PROBE_TIMEOUT` Just-in-Time `nextAction` 提示（禁用半截文件触发外部清理）。

## 21. 新作者头像离线缓存写入缺口（2026-12-06）

> 范围：绮梦 `tools/ai_maintenance` 作者档案工具与 Go `creatorprofile` 头像接口。外部拾光机器人只是触发来源，不是问题本体；不要把本节结论写成“机器人头像失败”。

### 21.1 触发场景

- 新建常规作者并补齐公开资料（`nickname` / `biography` / `homepageUrl` / `evidenceUrls` / `avatarUrl` / `xProfile`）后，按 `AUTHOR_RESEARCH.md` 下载并本地校验平台头像，再回读认证头像接口。

### 21.2 实际结果与根因

- `GET /api/v1/authors/{authorId}/profile/avatar` 在本机代理环境下返回 `502 INVALID_PARAM 头像来源暂不可用`，而同一头像 URL 在直连真实公网 IP 时可返回 200。
- **根因一（本机网络）**：本机 TUN 代理使用 fake-IP DNS，`pbs.twimg.com` 解析为 `198.18.0.0/15`；`server/internal/creatorprofile/fetch.go` 的 `blockedNetworks` 明确拒绝该网段（防 SSRF / DNS rebinding），请求在拨号前即失败。
- **根因二（平台写入路径缺失）**：旧版规则提示“写入档案缓存 `avatarData`”，但当时 OpenAPI `CreatorProfileWrite` 只有 `avatarUrl`，`avatarData` 唯一旧入口是已随 Phase 1 退役的 v2 便携备份导入，导致在 fake-IP 代理仍开启的前提下无法完成离线头像缓存写入与 200 回读。

### 21.3 不采用的全局绕过方式

- hosts 固定公网 IP、修改 VPN DNS 模式或临时关闭 VPN 均属于系统级网络绕过，不能作为持久化修复。

### 21.4 实现方案与验收口径

1. OpenAPI 新增受控头像写入端点 `PUT /api/v1/authors/{authorId}/profile/avatar`，服务端校验 PNG/JPEG/GIF/WebP 魔数、≤2MiB，并持久化至 `creatorprofile.storedProfile.avatarData`；保持普通 `GET /profile` 不返回图片正文、换源或清空 `avatarUrl` 时清除旧缓存、`GET /profile/avatar` 优先读缓存。
2. MCP 新增 `author.avatar.update`，本地校验魔数与 ≤2MiB，支持 `dryRun=true` 与 `verifyReadback=true` 离线回读（零二进制进文本）；同步移除 `rules.json` 中指向退役 v2 导入的过时表述。
3. 验收口径：在 fake-IP 代理保持开启的前提下，写入离线头像缓存后 `GET /profile/avatar` 返回 200 且 `Content-Type` 为图片；换 `avatarUrl` 后旧缓存清除；重复写入幂等；普通 `GET /profile` 不含图片正文。

> **落地状态**：已由 Phase 5（`P5-3c` / `P5-4`）正式实现：OpenAPI 与 Go 服务端已交付 `PUT /api/v1/authors/{authorId}/profile/avatar` 离线头像缓存写入；MCP 工具 `author.avatar.update` 已完成本地魔数/≤2MiB 校验与离线回读接线；`rules.json` 与 `guide("author")` 已彻底替换掉退役 v2 导入表述。

