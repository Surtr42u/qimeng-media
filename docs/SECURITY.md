# SECURITY - 安全设计

> 威胁模型：纯内网单用户起步。防御目标 = 局域网内误访问与横向渗透（访客 WiFi、被入侵的智能设备）+ 未来远程访问的暴露面。不防御公网级 DDoS/爬虫。
> 安全要求通过机制与门禁验证，测试要求见本文「安全测试」；实际覆盖及未验收边界如实记录，不将文档声明当测试证据。
> 维护日期：2026-10-26。变更经过见 CHANGELOG 与 git 历史。

## 按任务读取

所有安全相关任务先读红线；再读对应鉴权/开发模式、上传、文件恢复/跨卷、同步、镜像、快照或缓存机制及相关已知边界。纯样式任务不默认通读安全全文。

## 红线清单（AI 改代码时逐条自查）

| # | 红线 | 机制 |
|---|---|---|
| 1 | 路径穿越 | 一切来自请求的路径参数：`filepath.Clean` 规范化 → 前缀校验限制在 Library 根内 → 拒绝 `../` 逃逸。统一在接口层拦截，handler 禁止自行拼接路径 |
| 2 | SQL 注入 | sqlc 全参数化，禁止字符串拼接 SQL（lint 规则卡） |
| 3 | 媒体误删 | DELETE 一律进回收站；物理删除仅在回收站内显式操作；Docker 中媒体目录挂载可写但回收站兜底 |
| 4 | 上传滥用 | 四道校验：扩展名白名单 + MIME 嗅探（读文件头）+ 声明大小/可用空间检查 + 目标路径穿越检查。写入用临时文件 + 原子 rename |
| 5 | 无鉴权访问 | 除健康检查（`/api/v1/healthz`、`/api/v1/readyz`）、实例身份（`GET /api/v1/instance`，仅返回持久化随机 `instanceId` 与 `version`、`Cache-Control: no-store`，严禁泄露内网 IP/路径/库名，仍受 `hostCheck` 保护）与认证端点（setup/login/dev-login）外全部 API 要求 Bearer token；媒体直链用短期 HMAC 签名 URL（默认 6h 有效），禁止裸直链 |
| 6 | 请求体滥用 | JSON body 上限 1MB（`httpapi/errors.go` 的 `decodeJSON` / `maxJSONBody`）；分页 size 上限；SSE 连接数上限。**2026-10-17 起全部 JSON 端点强制 `Content-Type: application/json`**：跨站"简单请求"（no-cors + text/plain 等 safelisted 类型）无需 preflight 即可打内网地址，不校验则任意网页可向免鉴权 setup 投递 JSON 抢注密码；强制后跨域请求触发 preflight 被无 CORS 的服务端拒绝（合法 SDK 本就声明 JSON，零行为变化） |
| 7 | 信息泄露 | 错误响应不含内部路径/堆栈（已实现）；访问日志脱敏（token 只记前 4 位）为规划项——访问日志本身尚未实现，见 OBSERVABILITY；/metrics 随全局 Bearer 门禁 |
| 8 | 公网暴露 | 永不开公网端口；远程访问只走 Tailscale/WireGuard 隧道（服务端零改动） |

## 文件移动 / 回收站的跨卷安全边界（2026-10-15）

跨卷移动的目标不是「尽量完成」，而是失败时不破坏源文件，也不误删本次操作未创建的目标。`filing.MoveFile` 的自动化测试与真实双挂载点验收分开记录：

| 验收场景 | 自动化门禁 | 真实部署验收 |
|---|---|---|
| 同卷 rename 成功 | Linux/Windows `filing` 单测覆盖快路径 | 非必须；真实双卷测试不能由同卷替代 |
| 跨卷复制成功后删源 | 内容/权限等复制行为单测；Windows 原生 job 覆盖 Windows build-tag | **必须**：源与目标分别放在不同挂载点/卷，确认目标字节一致后源才消失 |
| 目标已存在（包括同名文件/目录） | 单测断言返回冲突、源与既有目标内容都不变 | 必须至少在部署实际使用的文件系统验证一次 |
| 复制/写入中途失败或磁盘空间不足 | 可注入的复制错误由单测覆盖；不能据此声称覆盖真实掉电/设备断连 | **必须**：在隔离合成目录模拟目标卷不可写/空间不足，确认源保留、既有目标不变、无半成品被误认成功 |
| meta 写入失败 / 回滚清理失败 | HTTP/filing 测试检查失败分类与清理边界 | 必须在部署形态检查回收站条目、meta 与文件实体一致；清理失败须可观察，不能删除冲突目标 |
| 目标预检查与提交之间的并发创建（TOCTOU） | 现有单测覆盖操作前已存在目标，不证明跨进程竞态消除 | **已知边界**：Go `Lstat`→`os.Rename` 和 Android 归档的「存在性检查 → 改名/无覆盖发布（`File.renameTo` / `Files.move`）」都不是可依赖的跨进程原子 no-replace 原语；真实测试也不能证明所有竞争都安全。要消除此窗口，需要文件系统/平台原子 no-replace 操作或所有写入方共用的协调。 |

**部署验收操作限制**：只使用隔离的合成测试文件与临时目录，不拿真实媒体做故障注入；不在生产 NAS 上执行磁盘满、拔盘、强杀进程等破坏性测试。记录 OS、文件系统、源/目标挂载点、故障注入方式、HTTP 结果、源/目标/meta 最终状态。CI 的 Linux/Windows 单测通过不等于跨卷端到端验收通过。

## 文件访问与恢复一致性（ADR-0039）

- `PathWithinRoot` 在词法根内限制后，检查库根及所有现存父段，拒绝符号链接和 Windows junction（`Lstat` + `Readlink`）；不存在的末级路径允许后续安全创建。扫描、目录树及预热缺图投递均跳过链接；原件读取用 `os.OpenInRoot`，直传临时写入/落位、库内移动/回滚、新建目录、恢复目标建目录使用 `os.Root` 实际操作。
- **边界**：保留回收站跨根 `MoveFile` 与续传跨根硬链接的同卷快路径；这些绝对路径操作及 ffmpeg 路径输入，在检查后被外部进程恶意换链时仍有 TOCTOU 窗口。本次验证静态链接拒绝，不宣称全链路消除该竞争。`os.Root` 也不隔离 bind mount 或硬链接所共享的内容；媒体根、数据根与宿主挂载由管理员控制。根目录本身及其祖先为链接的库会被拒绝，需注册真实路径。
- 移动/改名由 mediawrite 编排，库锁内重读资产身份/库/根/路径并双查目标；路径检查或占用查询不能确认时不移动。前向和回滚共用 filing.RenameInRoot（根内 Lstat 拒绝已有目标，包括悬空链接，再 Rename）。SQL 失败且回滚原路径被外部新文件占用时，保留新文件与已搬动原件并报错，禁止盲目覆盖/清理；错误响应仍为脱敏的通用 500。此额外检查仍非跨进程原子 no-replace，Lstat→Rename 竞争与进程中断/掉电窗口未消除。
- 扫描失败不再把“不曾成功读取/入库”当成“已消失”：返回部分失败、保留本轮全部破坏性差集；已提交变更仍广播。扫描不持整库长锁，仅在单文件提交和逐条差集持库锁，视频探测留在锁外；合并的候选删除与旧身份更新为同一事务。候选按 size+mtime 分桶，避免批量改名引入平方级 SQL/Stat。
- 文件监听接收与串行处理分离，待处理路径有界；新增/删除/改名先合并为完整扫描，禁止单事件先删旧身份。递归监听跳过链接、隐藏/系统目录和服务数据目录；部分注册失败也退出并冷却重试，不能宣称监听完整。所有后台子 goroutine 经 safego 兜底（errgroup 使用 Run 返回错误），单库监听异常交主管重试；并行轮询各子任务独立恢复panic、释放并发名额，不取消同批其他库，失败库下一轮重试。注册成功不能证明网络挂载事件可靠；配置/资源边界见 server README。
- 恢复先保存 `restore_path/restore_size/restore_mtime` 意图，文件搬回且原资产 ID 持久化成功后才删除 meta。失败可重试同一落点；扫描通过显式意图索引避让，重启后从 meta 重建索引；后台到期清扫跳过此类条目。手动清空/物理删除仍会丢弃该回收站恢复依据，不会据意图物理删除库内媒体。回收站写操作串行防止清扫与提交互相删除 meta；缓存重建/发布与失效互斥，删除失败路径也失效。
- 上述回收站文件/meta/事务/清扫顺序现由 mediawrite 承载，HTTP 不再执行多步文件编排；原身份与单资产日统计仍同事务。失败注入只用于隔离测试，生产 main 使用真实 MoveFile，并与 HTTP 共用修订号服务；不据搬迁代码声称解决外部换链或掉电竞争。
- 意图的 size+mtime 仅为版本一致性检查，并非内容哈希证明；跨卷复制保留源 mtime，目标版本不一致时保留文件/meta并报错，避免猜测身份。原子 meta 替换保证普通进程中断下旧文件或新文件可见，**未声称通过真实掉电/磁盘满/跨挂载点验收**。
- 续传封存后拒绝追加；源 `.part` 保留到入库成功或明确放弃/过期。同卷优先硬链接预置，不支持硬链接及跨卷则流式复制。会话记住最终落点，入库失败重试不会生成第二个改名文件。complete、放弃、关闭按会话串行，清扫跳过正在 complete 的会话；已发布媒体不因放弃/清扫而被物理删除。未完成会话仍驻内存、重启失效；完成凭据与资产行同事务保存七天。凭据不级联删除，原资产已删除时返回 410，避免重试复活；不提供文件系统与数据库跨资源原子性。

## 鉴权设计

- **单用户起步**：首次启动 `POST /api/v1/auth/setup` 设置管理密码 → 服务端用 `crypto/rand` 生成 token 返回（只显示一次）；后续请求 `Authorization: Bearer <token>`。
- **多设备并发会话（ADR-0021，2026-09-17 起）**：有效 token 哈希存 `auth_sessions` 表（migration 0011）——每次登录/setup/dev-login 签发一条独立会话，多端并存互不挤兑（旧「单 token 签发即重铸」模型废弃，它是手机反复掉线的根因）；`POST /auth/logout` 按请求 token 吊销单条会话，其他设备不受影响；每用户会话上限 16，超限自动裁最旧。升级兼容：旧模型唯一哈希由迁移回填成一条 legacy 会话，已登录设备不掉线。`users.token_hash` 列弃用不删（NOT NULL 兼容占位）。
- 用户表结构第一天就按多用户设计（id/名称/密码哈希/角色/token），实现先只放一行。密码哈希用 argon2id（标准库外选型写 ADR）。
- **auth 端点限速（2026-09-17 起；2026-10-17 计数口径修正）**：setup/login/dev-login 共享进程内固定窗口限速（默认 10 次/分钟，超限 429 `RATE_LIMITED`）——缓冲暴力猜解与 argon2id（m=64MB/次）的内存 DoS；Bearer 业务端点与 /auth/verify 不受限速影响。**计数只发生在真正进入凭据校验路径之前**：dev 模式关闭时的 404（及格式非法的廉价请求）不消耗共享配额——否则未鉴权方可把窗口打满、让管理员 setup/login 永久 429（2026-10-17 审计修复）。窗口仍是进程级共享（不区分客户端 IP），属已知可用性边界：单用户内网下接受，若未来多客户端形态出现再按 IP 分桶。
- **安全响应头基线（2026-09-17 起；2026-09-22 补 frame 头）**：全部响应带 `X-Content-Type-Options: nosniff`（MIME 嗅探防护）+ `X-Frame-Options: DENY`（点击劫持防护——SPA/验收页/管理页禁止被第三方 iframe 嵌套；`<img>`/`<video>` 标签消费媒体直链不受 framing 头影响）。
- **签名直链**：`/media/orig/...?exp=...&sig=HMAC(路径+过期时间, 服务端密钥)`——浏览器/播放器无需带 header 即可加载，但链接有时效。**exp 窗口对齐（ADR-0027，2026-10-01 起）**：exp = 下一窗口上界 + TTL（窗长=TTL=`token_ttl` 缺省 6h，对齐 Unix 纪元整点），同一窗口内所有响应签出**逐字节相同**的 URL（浏览器 HTTP 缓存/ETag 得以命中，URL 格式与参数未变、三端零适配）；有效期恒 ∈ (6h, 12h]，**吊销粒度=窗口级**——泄露直链最长存活约 2×TTL（粗于旧「请求级 6h」，风险接受换缓存命中），总闸不变 = 删除 media-secret 文件换密钥立即吊销全部存量直链。**外挂字幕直链（`/media/sub/{assetId}?lang=...`，2026-11-28）共用同一签名协议**：签名只覆盖路径，`lang` 与 thumb 的 `size` 同属「选择面」——只能选到该资产字幕目录（`<库根父目录>/5  字幕/<库文件夹名>/`，路径由库根+rel_path 推导并过 `PathWithinRoot`，目录项由 readdir 枚举）内已存在的文件，不构成新的越权面；`5  字幕` 是库根同级目录，不在扫描范围内。字幕正文统一转 UTF-8（仅文本编码归一，不转码媒体、不改内容语义；sub/sbv/lrc/smi→VTT 只在内存生成、不写回磁盘）；单文件读取上限 8 MiB（`subtitle.MaxFileBytes`，超限 413），防损坏/恶意文件打满内存。
- token 泄露应急（多会话模型口径）：受控设备直接 `POST /auth/logout` 吊销对应会话；**注意「自己再登录一次」不再吊销旧 token**（旧模型的挤兑行为已废除）。全部会话吊销 = 停服清空 `auth_sessions` 表（或删除数据目录重建）；直链吊销仍走删除 `media-secret` 文件。「管理端一键重置全部 token」为规划项。

## 独立 AI 客户端凭据、scope 与审计（ADR-0057 P1/P2，2026-11-08）

外部 AI 执行器不再只能持有全局管理员 Bearer。新增独立 AI 客户端身份（migration 0025 的
`ai_clients` 表），由服务端强制 scope 并把写操作记入只增审计表 `ai_audit`。管理员会话行为不变。
2026-11-08 P2 增补：HTTP 凭据管理/审计查询端点、写面 scope 扩展、按客户端限流与外部执行器
受控领取通道（ADR-0058）。

- **凭据与生命周期**：`ai_clients` 存 id/label/`token_hash`（SHA-256，复用 `auth.TokenHash`）/scope 集合/`device_ids`/created_at/expires_at/revoked_at/last_used_at。明文 token 只在创建/轮换响应或 `qimeng ai-client create|rotate` 的 stdout 输出一次，绝不写日志、文件或审计；库内任何查询都只返回哈希。过期、已撤销、scope 非法的客户端一律拒绝（未知 scope fail-closed）。
- **管理入口**：`GET/POST /api/v1/ai-clients`、`DELETE /api/v1/ai-clients/{clientId}`、`POST /api/v1/ai-clients/{clientId}/rotate` 与 `GET /api/v1/ai-audit` 只接受**管理员会话**；AI 客户端 Bearer 在这些路径上一律 403 `FORBIDDEN_SCOPE`（即使持有 `admin` scope，避免 AI 给自己发凭据/读审计）。本地 CLI `qimeng ai-client create|list|revoke|rotate` 继续可用（直接打开同一 SQLite）。
- **鉴权顺序**：仍然只有一条 `Authorization: Bearer` 通道。服务端先按管理员会话（auth_sessions）校验，未命中再按 AI 客户端凭据校验；两者身份分离、不能互相升级。失效 token 统一 401 `UNAUTHORIZED`（不暴露"这是 AI token 但已撤销"之类的细分）。
- **scope 强制（服务端，不依赖工具层声明）**：AI 客户端命中后按 method+path 映射所需 scope；未映射的写请求一律 403 `FORBIDDEN_SCOPE`（默认拒绝，新端点不会被 AI 自动继承）。读请求兜底要求 `read`，维护/备份/研究/设备等域使用各自 scope。管理员会话不受 scope 限制。scope 与映射（唯一权威在 `server/internal/httpapi/aiclient.go`）：

| scope | 允许动作 |
|---|---|
| `read` | GET/HEAD 业务只读查询（库/资产/作者/标签/统计/回收站列表等）；不含 `/metrics`、`/api/v1/client-logs`、`/api/v1/config`、`/api/v1/system/status` 等管理/诊断面 |
| `research` | 研究网关（`/api/v1/research/*`；服务端仍默认关闭） |
| `author.write` | 作者新建/改名/档案/来源区/导入镜像等可回读写入（不含删除/合并） |
| `author.destructive` | `POST /authors/merge` 与 `DELETE /authors/{id}` 等不可逆动作，需单独授予 |
| `asset.author.write` | `PUT /api/v1/assets/{id}/authors` 资产作者关联替换 |
| `asset.write` | 资产元数据编辑、标签关联、点赞/收藏/进度、时间轴标签、浏览事件；不含删除 |
| `asset.upload` | 上传通道（`POST /assets/upload`、`/uploads*` 会话/分片/完成/取消） |
| `asset.delete` | 删除资产（先进回收站）与回收站永久删除/清空（不可逆，需单独授予） |
| `tag.write` | 标签定义创建/删除 |
| `source.write` | 来源自定义词表与分组维护 |
| `library.write` | 库注册/扫描/启停/移除 |
| `media.organize` | `POST /api/v1/assets/{id}/move` 移动/命名整理、`POST /dirs` 建目录（不删除原件） |
| `trash.restore` | `POST /api/v1/trash/{id}/restore` 从回收站恢复（不删除/不清空） |
| `backup.export` | 快照列表/创建/下载/删除/调度管理（`/api/v1/backups*`） |
| `maintenance.read` / `maintenance.write` | 维护任务账本读 / 创建/暂停/恢复/取消（Phase 1 按 `D-02` 冻结保留） |
| `maintenance.execute` | 外部执行器受控通道：领取/续租/步骤/工件/终态（受租约 fencing 约束，见下） |
| `admin` | 管理面保留 scope；不开放任何业务路由，AI 即使持有也不能管理凭据/读审计 |

- **已退役 scope 升级兼容（2026-11-30，Phase 1 `D-01`）**：`device.apply` 与 `backup.restore` 已随设备结果包和便携备份端点退役并移出 `knownScopes` 签发白名单（新建凭据传入一律 400 拒绝）。加载存量 `ai_clients.scopes_json` 时，服务端对 `retiredScopes = {"device.apply", "backup.restore"}` 显式剥离并记结构化 `Warn`（不授予该权限，但保留同客户端其余有效 scope 正常鉴权）；若一条旧凭据剥离后已无任何剩余有效 scope，则鉴权与轮换严格拒绝，管理列表/撤销仍可正常清理。混入真正未知 scope 时维持 fail-closed 拒绝。
- **按客户端限流**：AI 客户端请求经过进程内令牌桶（默认 600 次/分钟、突发 120；`QIMENG_AI_RATE_LIMIT_PER_MINUTE` / `QIMENG_AI_RATE_LIMIT_BURST`，0 = 关闭）。超限返回 429 `RATE_LIMITED` + `Retry-After`（整数秒）；被拒绝的探测请求同样消耗配额。限流是单实例内存实现；多实例共享限流未实现，不能把它当成跨实例配额。
- **外部执行器租约（ADR-0058）**：`/api/v1/maintenance/executor/*` 的领取由服务端生成每次唯一的 fencing `leaseToken`（客户端不得自选）；续租/写步骤/工件/终态都必须携带该 token。暂停、取消、终态、租约过期或任务被重新领取后旧 token 一律 409 `LEASE_LOST`，旧执行器不能再续租或写任何证据。租约 30–1800 秒（默认 120）；`completedSteps` 返回账本全量已完成/跳过步骤名，执行器按名跳过副作用（详情端点的 50 条窗口不用于恢复判断）。
- **审计**：AI 客户端的所有写请求（含被 403 拒绝的）追加一行 `ai_audit`：client_id/method/path/action/status_code/request_id/created_at；不记录请求体/响应体。action 默认是所需 scope。request_id 优先取 `X-Request-Id`（有界可打印 ASCII），否则服务端随机生成。审计写失败只记错误日志、不阻断业务；管理员会话不写该表。`GET /api/v1/ai-audit` 支持 clientId/action 前缀/keyset 分页，仅管理员会话可读。
- **缓存生效窗口**：服务端内存缓存客户端最多 `DefaultCacheTTL = 5s`；本地 CLI 在另一进程改库后，撤销/轮换/新建最多约 5 秒生效。`last_used_at` 按分钟节流 best-effort 更新。鉴权缓存刷新失败按 401 处理（fail-closed），不让陈旧缓存继续放行。
- **已知边界/未实现**：无 Web 管理/审计 UI（HTTP 端点与 CLI 已有）；无多实例共享限流；高风险动作仍靠独立 scope，未加动作级确认凭据（G3）；管理员 Bearer 仍是全权凭据，AI 工具层应使用受限客户端 token；`ai_audit` 只增、无自动裁剪/归档（容量随写请求增长，当前单机规模接受，后续可加保留策略）；NAS 部署仍未验收。`ai_clients.device_ids_json` 为历史兼容保留字段（原设备结果包端点已于 Phase 1 退役）。

### 本地 AI 执行器路径与文件引用（2026-11-10）

AI 工具平台在**受信执行端进程内**直接处理未入库文件；这条路径独立于 Go 库根校验，边界由执行端强制：

- **读写根分离**：`QIMENG_AI_READ_ROOTS` / `QIMENG_AI_WRITE_ROOTS`（逗号/分号分隔绝对路径）；`QIMENG_AI_MEDIA_ROOTS` 计入读根；包内忽略工作根（`QIMENG_AI_RESEARCH_DIR`、`.test-temp/`、`build/`）始终可读写。未配置目录默认拒绝，模型参数不能扩大授权。仓库源码树仍拒绝（只允许忽略工作根）。
- **符号链接/reparse**：授权根本身允许是用户配置的链接/junction（解析为真实路径）；根以下的写目标与父段拒绝符号链接/junction/reparse，读路径最终 resolve 必须仍在真实根内。哈希/复制在打开前后重新 resolve 复核（TOCTOU）；ffprobe/ffmpeg 外部进程读取仍存在检查后被换链的窗口，与 Go 侧同类边界一致。
- **逻辑存储**：`QIMENG_AI_STORAGES=storageId=绝对路径;...` 是可信配置。storage 根本身即读授权；写入该存储还要求根在 `QIMENG_AI_WRITE_ROOTS` 内。`files.storages`/`files.search` 只返回 storageId/相对路径/不透明 `fileRef`，不返回物理绝对路径；扫描跳过链接/隐藏项，单次最多 20000 条目、每页最多 50 条。
- **fileRef**：自描述（storageId + 相对路径 + size + mtime），无落盘索引；解析时重新校验 storage、相对路径规范化、根内约束、存在性与 size/mtime。删除/替换/修改 → `FILE_REF_STALE`；伪造/越界 → `FILE_REF_INVALID`；storage 移除 → `FILE_REF_UNAVAILABLE`。引用不能绕过写授权。
- **原语权限**：`local.files.write`/`local.device` 与业务写权限分开；`QIMENG_AI_READONLY`、`QIMENG_AI_DISABLED_TOOLS`、`QIMENG_AI_GRANTED_PERMISSIONS` 对有副作用原语同样在执行前强制检查。`media.probe` 仅在含 `frames` 时按写操作检查；纯元数据查询与只读模式不写缓存。
- **覆盖与复制安全**：`media.transfer` 拒绝源/目标同路径、硬链接或同一底层文件（`SOURCE_TARGET_SAME`，`overwrite=true` 不能绕过）；覆盖先写同目录临时文件、校验 size/SHA-256 后原子替换，失败保留旧目标并清理临时文件。`device.pull` 默认拒绝覆盖本地已有文件，拉取到临时文件并核对大小后发布；失败、链接目标与未授权根不破坏旧文件。
- **部分失败与确认范围**：原语 `partial`/`failed` 不再被记为成功，后续步骤停止，artifact 保留成功/失败项；恢复只重试失败项。Gate 只授权其后的具体步骤（显式 `authorizes` 或到下一道 gate 之前），恢复时核对记录范围；条件跳过的 gate 沿用此前已完成 gate 的授权，一次 `--yes` 只通过一个门禁。
- **边界**：本地工具不得修改已入库资产的索引、作者、标签、业务关联或正式媒体路径；这些只能走 Go `/api/v1` 的计划/确认/回读。`--state-dir` 由操作者提供，只把该运行目录追加为本次运行的写根，不授权其他媒体目标。
- **未覆盖**：真实 NAS/多用户目录、网络文件系统语义、跨卷复制失败恢复、fileRef 的加密完整性（当前为配置内可达即可读，非签名令牌）未做现场验收；`QIMENG_AI_STORAGES` 中的路径本身仍由管理员保护。

### 研究产物引用、可信恢复与分发边界（2026-11-14）

- **artifactRef 不是文件授权**：研究抽帧、JSONL 与证据的 `artifactRef` 绑定 API
  origin、凭据摘要、平台/工具契约/规则版本、来源工具、授权根、相对路径、大小、
  SHA-256、MIME 与 TTL。清单用本机状态目录的 HMAC 密钥校验，不含绝对路径、token
  或原始大载荷；读取时重新核对根授权、路径/链接段、文件 size+SHA-256。跨实例/
  凭据/版本、替换、篡改、过期、根移除均拒绝。模型不能因为持有引用而读取未发布
  的任意文件，`platform.artifact.read` 只读且不扩大原权限。
- **可信端恢复入口与模型工具分离**：`admin task status/list/reconcile/renew` 只在
  可信执行端 CLI，不注册为 MCP 工具，不提供通用 `budget.reset`/无限续期。持久
  预算按 `(taskId, apiBase, 凭据摘要)` 隔离；pending 只保存白名单、有界的最小
  操作定位信息（uploadId、assetId+planFingerprint、authorId+expectedRevision、
  jobId/step 等），不保存绝对路径、token、完整 plan 或大载荷。为核销上传，内部
  状态可能含相对目录/文件名，仅供可信端回读；模型可见的预算摘要只保留稳定定位
  ID，不回显媒体名/目录。
- **核销只认可验证回读**：reconcile 只发 GET 回读原操作身份（upload 会话/资产、
  author profile revision、asset authors/tags/fileName、maintenance job），只有
  `confirmed_applied`/`confirmed_not_applied` 才解除对应预留；HTTP/网络/解析失败
  或证据不足返回 `uncertain` 并继续阻断写入。重复核销幂等，并发只成功一次，跨
  任务/实例/凭据不能核销。`renew` 只提高上限，保留已用计数、观察、未决项与开始
  时间，不因 resume 清零或恢复过期授权；可选授权文件必须实例匹配、未过期且明确
  包含 `{"tool":"budget.renew"}`。
- **分发物不携带秘密或业务数据**：`package.py` 只打包工具核心、recipes、rules、
  OpenAPI 快照、可选 research_kit、安装说明与逐文件来源清单；不打包数据库、真实
  媒体、凭据、日志或 Go 业务实现。清单只含 POSIX 相对路径、长度与 SHA-256，不含
  本机用户名/工作区绝对路径。`doctor` 区分基础依赖（Python/API 配置）与可选研究
  依赖（Node/ffmpeg/ffprobe/browser/adb），缺可选依赖只报告能力不可用，不伪装
  成功。分发物默认仍只读、只连显式配置的 API；8420 真库禁止测试写入。

## 开发模式（红线 5 的受限例外）

- **默认关闭**：`config.auth_dev_mode`（env `QIMENG_AUTH_DEV_MODE`）默认 false；关闭时 `POST /api/v1/auth/dev-login` 恒 404，所有 API 依旧要求 Bearer token——生产/默认部署零行为变化。
- **开启时语义**：`/auth/dev-login` 免密码直接签发 token（未初始化自动创建 admin 占位用户；多会话语义与 /auth/login 相同，ADR-0021——签发独立会话，既有会话不失效）。
- **App 端免密通道（2026-09-06 起）**：Android 客户端登录时**密码留空即走 dev-login**（`AuthRepositoryImpl` 空密码分支）；服务端未开启 dev 模式时 404 → App 提示「该服务器未开启免密模式，请输入密码登录」并要求密码，生产部署零影响。纯客户端行为，协议面无改动（dev-login 端点 2026-09-03 即有）。
- **内嵌形态共享密钥门禁（2026-09-30 批A）**：服务端配置 `auth_dev_shared_secret`（env `QIMENG_AUTH_DEV_SHARED_SECRET`）时，`/auth/dev-login` 须携带 `X-Qimeng-Dev-Secret` 请求头且匹配（`subtle.ConstantTimeCompare` 恒时比对）否则 401。**校验顺序（2026-10-17 起）= dev 模式 404 → 限速 → 共享密钥 401**：404 语义优先、不泄露密钥配置状态；404 在限速之前，使生产形态下未鉴权请求无法靠打恒 404 端点耗尽共享限速配额；401 在自动建户之前，越权者触发不了占位用户创建。**未配置密钥时零校验零影响**（Web 端 bat 免密/日常开发完全不变）。Android 内嵌形态由 `EmbeddedServerConfig.generateDevSharedSecret()` 每次拉起子进程随机生成（SecureRandom 32 字节 URL-safe，256bit 熵下限），经 ServerConfigDataSource **内存槽**（不落盘不进日志，生命周期=子进程）供 devLogin 同源带出。
- **适用边界**：默认仅本机调试；日常 PC 启动链的 dev 免密 + LAN 监听是用户明确接受的受信家庭内网例外（见「通用响应与后台可靠性」）。同 LAN 不可信设备可免密取得 admin token，例外不适用于访客网络、生产或远程/隧道访问；这些场景必须关闭 dev。非回环监听的 Warn 仅提醒，不是防护或拦截。
- **本机开发脚本**：仓库根 `_server-common.cmd`（两份 `启动服务端*.bat` 共用的启动链单点）已默认带 `QIMENG_AUTH_DEV_MODE=1`（2026-09-03 起）——生产/远程部署**必须移除该行**（或改回 `0`）。
- 部署清单检查项：docker-compose / 生产 yaml **不得**出现 `auth_dev_mode: true`（CI 不做强制 gate，靠部署者自查 + 文档双签）。

## 媒体库注册（allowed_library_roots）

- **配置键**：`allowed_library_roots`（yaml）/ `QIMENG_ALLOWED_LIBRARY_ROOTS`（env，路径列表，`;` 或本平台 `os.PathListSeparator` 分隔）。
- **空 = 关闭**：默认空列表，注册行为与本开关引入前一致——任意服务端可访问的绝对目录均可注册（本地零配置开发不受影响）。
- **非空 = 强制**：`POST /api/v1/libraries` 的 `rootPath` 必须位于任一允许前缀之下（含前缀本身，路径 Clean + 大小写不敏感），否则 400 `INVALID_PARAM`「库路径不在允许的根目录白名单内」。白名单外路径不探测文件系统，避免存在性侧信道。
- **生产建议**：NAS/Docker 部署务必配置，把注册面收敛到已挂载的媒体卷（如 `/media`、`/mnt/photos`），防止误把 `/`、系统目录或无关共享挂进扫描/直链管线。该白名单只约束**新注册**；已入库的库不受影响（改配置不会追溯删除既有库）。

## 本机直接入库（ingest-local，2026-11-28）

- 源必须落在显式配置的读根 `ingest_local.read_roots`（`QIMENG_INGEST_LOCAL_ROOTS`，逗号/分号分隔绝对路径）内；未配置 = 端点一律拒绝（403）。服务端不读取 AI 进程的 `QIMENG_AI_READ_ROOTS`，避免跨进程隐式授权；判定复用 `filing.PathWithinRoot`（拒绝 `..`、盘符重写与符号链接逃逸），目标必须在库根内。
- 三条硬约束不放宽：① 源/目标都在授权根内；② 绝不静默覆盖已存在文件（同内容 `already_present`、不同内容 409，不自动改名覆盖）；③ 本通道不删除库内资产，删除仍只走回收站。
- `move=true` 只删除**已通过扩展名+魔数嗅探、跨分区摘要复核、并已建索引**的源文件；任何失败都不丢源。删除源失败保留源并如实回报 `sourceKept=true`。同分区 rename 与复制路径都带库根内 `os.Root` 目录创建，不接受目标目录穿越。
- 继承认证：Bearer / AI 客户端 scope；不新增免鉴权口。

## 上传安全（对应需求：手机直传 NAS）

上传安全和文件/事务编排现集中在 mediawrite，httpapi 不重复实现落盘/入库流程。收流与跨卷预置继续在库锁外，冲突解析/发布在库锁内；分片完成保持独占、保留源和已发布落点。用户明确取消单文件业务上限后，直传仍流式有界缓冲，声明大小先作空间预检；接收期间每8MiB复核安全余量，空间不足中止并清理临时件；此结构调整不消除外部换链竞争或提供掉电原子性，既有文件边界继续适用。

Android 持久上传任务在入队固化服务器 base URL；分片会话把手同目标 URL 在客户端 DataStore 保存，不存 token/本地断点，跨目标不得复用；直传、分片会话及后续作者/来源挂靠绑定同址，切服/旧任务无目标则拒绝并显示失败，不向新端续传，且关闭自动重定向。已发出的请求仍可能在原端完成；绑定请求的迟到 401 核对当前地址和 token 后才处理。此措施不提供同 URL 下的服务端 UUID 识别，也不承诺条件清 token 的原子性。测试与设备边界见 ADR-0042/RESTORE。

- 白名单：图片 jpg/jpeg/png/gif/webp/avif；视频 mp4/mkv/webm/mov/m4v/avi。
- MIME 嗅探按文件头魔数判断（不信 Content-Type 声明）。
- **ffmpeg/ffprobe 输入协议白名单（2026-10-17 起）**：缩略图/抽帧/探测调用统一带 `-protocol_whitelist file`（输入只允许本机文件协议）。库内媒体属不可信输入（互联网下载/手机直传），ffmpeg 按内容选 demuxer，HLS/concat 等可引用外部 URL 或本地路径——不加限制时恶意媒体可让 ffmpeg 抓取内网 URL（SSRF）或读取服务端本地文件，并经"缩略图成功/404"形成侧信道，同时扩大解码器 CVE 暴露面。新增输入形态（如管道）须在此扩展并同步测试。
- 文件名清洗：去路径分隔符、控制字符、Windows 非法字符 `:*?"<>|`；冲突自动追加序号。
- 显式资产改名额外拒绝 U+FFFD/坏 UTF-8，400 `INVALID_FILENAME`，在文件/库行/TXT/富化写入前完成校验；不改变上传既有清洗语义。AI 上传复用正式流式端点，源读根/fileRef、计划指纹与确认分别校验，同计划 uploadId 的七天重放仍受服务端完成凭据约束；不由工具权限推导服务端 scope。
- 流式落盘（禁止整个读进内存），临时目录写入完成后原子 rename 到目标。
- 挂靠参数退役注记（2026-09-25，ADR-0024）：上传曾有的可选作者/来源 query（`authorId`/`authorName`/`source`，ADR-0023 曾设收流前 fail-fast 校验：互斥/依附/上限/能力限定/控制字符拒绝）已**整体删除**——上传回归纯四道校验路径，参数面为 libraryId/dir/filename，另有可选 uploadId/sourceMtime（ADR-0049），原「控制字符可向 TXT 片段注入任意行」的注入面随参数一并消失。程序化写 TXT 的新入口是作者编辑端点（PUT /assets/{id}/authors、PUT /authors/{id}/sources、PUT /authors/source-vocabulary，ADR-0024）：资产作者关联只接受既有作者 ID（不接受自由文本新建），来源词仍逐项拒绝控制字符（单项超 500 rune/原始数组超 32 项 400）——行文本一律由服务端构造，不存在用户自由文本拼行面；既有四道校验与上传行为不变。
- 在途分片会话数量和声明总字节有界，孤儿分片按实际字节纳入同一暂存预算；限额、最小余量配置见 [服务端入口](../server/README.md#上传与存储预算)。直传和分片创建/完成检查目录与空间，预检不代替流写错误处理，不保证外部进程不会随后占盘；直传并发/上传速率限流仍未实现。
- **分片续传通道的四道校验分布（ADR-0028，2026-10-01）**：`POST /uploads` 创建会话时做**可前置的三道**——文件名清洗（第④道规则，禁止路径穿越）、扩展名白名单（第①道）、声明大小有效性与可用空间检查（第③道，会话数量/暂存总预算仍生效，不设单文件业务大小上限），另与直传同闸 `upload.autoAccept`（false 时两通道一起 403，防分片通道成为直传被关后的旁路）并要求库存在且启用；`POST /uploads/{id}/complete` 对拼装完成的整文件做**终检**——魔数嗅探（第②道，读拼装文件头）+ 四道复跑（`filing.ValidateUpload` 同一函数）+ 目标路径穿越检查，终检失败会话保留可重试。分片字节落 `DataDir/uploads-tmp/`（服务端私有数据根，**不入库目录**——未过四道校验的半成品绝不进媒体面；.part 后缀在媒体白名单外，目录误配进库也不会被扫描器收）；入库走与直传完全相同的管线（临时文件+原子 rename、单写事务）。会话/分片生命周期：无活动 24h 过期清扫连临时文件回收、关停尽力清理；全部操作 Bearer 鉴权（无匿名豁免）。同名冲突语义与直传一致：自动重命名；任务 ID 参数不一致另报 409。sourceMtime 仅接受协议范围内的毫秒值，经已打开的库根更新预置文件时间，不接受额外路径，不作为内容身份或可信拍摄时间。

## 客户端归档与服务端文件移动（2026-10-15 边界加固）

- 本地时间校正只接受显式环境变量或 App 专属外部 files 请求文件，不开放网络或导出 Intent；至多48小时时间窗及1–32项精确数量，原件版本/根内路径复核后才校时。归档副本仅对流式内容哈希相同文件校时，改前元数据先留本地报告，流程与非原子边界见[服务端入口](../server/README.md#本地上传时间校正)。新上传归档写入本次上传时间；归档再传的 size/mtime 清理保护不变。

- **归档上传后释放（2026-10-23，用户明确要求）**：仅归档一键上传到非回环服务器且收到有效资产确认后删除手机采集归档副本；本机上传、失败/取消和无法确认资产时保留。清理限制在配置归档根下的库目录，逐段拒绝符号链接、拒绝目录与根下散文件，并复核入队 size/mtime；归档根可用 Android 系统别名。缺 mtime 或配置/文件变化时保留并持久提示，清理失败不重传、不删服务端资产。元数据核对不能识别同 size/mtime 的内容替换，检查与删除之间仍有外部写入竞态；不宣称原子 compare-delete 或内容哈希验证。

- Android 归档的库目录必须是归档根的真实直接子目录：通过规范化路径检查拒绝 `..` 逃逸与指向根外/其他库的符号链接目录别名。源/目标文件名拒绝路径分隔符、控制字符及 Windows 非法字符，降低手机端归档复制到桌面系统后路径含义改变的风险。
- 同卷归档优先**无覆盖改名**（存在性检查 + `File.renameTo`，瞬时且绝不复制）；跨卷才走受控复制（唯一 `.part` 临时名 + 无覆盖发布 + 失败只清本次临时文件）。**不用 `Files.getFileStore` 判定卷**：Android 上它恒抛 `SecurityException`（AOSP SELinux 策略），吞异常后会把每次归档静默退化成整文件复制（2026-10-15 审查缺陷，见 ADR-0038）；也**不把跨卷交给 `Files.move`**——libcore 会自行 copy+删源，绕开受控路径。
- 对 `content://` 归档，目标先写入 `.part` 再改名；目标同名且内容不同则使用冲突序号，绝不覆盖。发现同内容目标时保留目标；由于通用 SAF URI 无法可靠判定是否与目标是同一物理文件，不尝试删除该 URI，避免把归档本体一并删除（代价是可能保留重复源文件）。
- 服务端跨卷搬移在调用 `os.Rename` 前拒绝已存在目标，复制回退通过 `O_EXCL` 独占创建目标；回收站清理逻辑识别目标冲突后不把既有目标当作本次半截副本清理。复制失败后的残留清理仍使用保守的文件大小判定。
- **跨根双 `os.Root` 句柄与显式文件意图恢复（Phase 4 D-10）**：
  - 所有跨根文件操作（`ingest-local` 读根 → 库根、回收站移入库根 → 回收站根、回收站恢复回收站根 → 库根）均对源根与目标根分别打开独立 `os.Root` 句柄（`filing.CopyFileVerifiedBetweenRoots` / `filing.MoveFileBetweenRoots` / `filing.RemovePartialCopyBetweenRoots`），双端强制校验普通文件（拒绝符号链接逃逸）与防覆写保护，同时保留同卷 `os.Rename` 原子性。
  - `file_intents` 表仅记录进行中（in-flight）的物理操作（`upload_publish` / `move` / `replace` / `ingest_local`），成功提交同事务 `DELETE`（常态为空表），与已完成态 `upload_receipts` 及回收站 `TrashMeta.RestorePath` 严格零双状态源；进程重启时在扫描器与 HTTP 启动前经 `mediawrite.RecoverFileIntents` 按库锁与 `os.Root` 幂等收敛残留暂存/半途崩溃态，遇越界路径或符号链接一律拦截跳过并保留原件，绝不误删。
  - **Windows / 不区分大小写文件系统仅大小写改名保护**：`filing.RenameInRoot` 与 `mediawrite.MoveAsset` 仅在同目录且经 `os.SameFile` 确认为同一物理文件时走可恢复两步改名（`source -> .qimeng-case-rename-<uuid>.tmp -> target`，第二步失败自动回滚回原名）；跨目录或指向不同物理文件仍严格返回 `ErrMoveTargetExists` 拒绝覆盖。
- **边界说明**：标准跨平台 `os.Rename` 的目标预检查与重命名之间并非所有操作系统都提供原子 no-replace 语义。应用内通过文件/库操作协调缩小竞争窗口，跨卷 copy 使用 `O_EXCL` 二次保护；但对同一文件系统上由外部进程在检查后并发创建目标的极小竞态，不宣称已完全消除。涉及真实双挂载点的部署仍应做端到端验证。

## 本机同步通道（ADR-0030，Phase 1 已退役）

本机文件夹自动同步通道（`QIMENG_LOCAL_SYNC_*`、`/api/v1/local-sync/*`、`localsync`/`syncchannel` 包）已于 2026-11-30 随 Phase 1 `P1-2` 整体移除，对应攻击面归零。本机/局域网入库统一走 `ingest-local`（见上节）或 HTTP 上传通道；`assets`/`authors` 既有历史行中的 `origin='local-sync'` 溯源标记原样保留只读展示。

## 回收站（可写目录的安全补偿）

- 位置：数据目录内（`/data/trash/`），与媒体库隔离。
- 结构：保留原相对路径结构 + 元数据 JSON（原路径/删除时间/asset_id）。
- 恢复：原路径被占用时冲突重命名。
- **到期自动物理清除（2026-09-22 实现原规划项）**：后台清扫按 `trash.sweep_interval`（默认 1h，env `QIMENG_TRASH_SWEEP_INTERVAL`）巡检，超过 `trash.retention_days`（默认 30 天，env `QIMENG_TRASH_RETENTION_DAYS`）的条目物理清除并联动清理缩略图缓存；trash 列表 ExpiresAt 按生效保留天数返回（DOMAIN_RULES §9）。误配兜底：retention <1 永不判过期（`filing.TrashExpired`）。
- 清空回收站 = 二次确认的显式管理操作。

## Host 校验（DNS rebinding 防御，2026-09-22 起）

- **威胁形态**：恶意页面把自有域名解析到内网 IP，其页面对本服务的请求在浏览器同源判定下"看起来同源"——本服务无 CORS 输出、Bearer 走 Authorization 头，正常跨域读取默认被拒，但 rebinding 伪同源绕过这层；dev 免密形态下 `dev-login` 等于凭空送出 admin token，未初始化形态下 `setup` 可被抢跑。
- **机制**：最外层中间件校验 Host 头——默认白名单 = IP 直连（v4/v6 字面量）+ `localhost`，其余一律 403 `INVALID_PARAM`。局域网/隧道的既定访问形态全是 IP 或本机名，**默认零配置零影响**；空 Host（HTTP/1.0 古董客户端）放行（rebinding 必须携带攻击者域名，空 Host 不构成该向量）。
- **域名访问**：需要域名（如 Tailscale MagicDNS 主机名）访问的部署，把主机名加入 `trusted_hosts`（yaml）/ `QIMENG_TRUSTED_HOSTS`（env，`,` 或 `;` 分隔）；匹配大小写不敏感。
- 测试锁定：`httpapi/host_check_test.go`（判定表驱动 + 中间件端到端，含伪 IP 域名 `192.0.2.5.evil.com` 拒绝用例）。

## 桌面壳连接探活与完整 origin 守卫（P3-4）

- **设置窗 CSP 与 Rust 侧探活**：桌面壳设置窗继续锁定 `connect-src ipc: http://ipc.localhost` 且服务端保持零 CORS；保存服务器地址前在 Rust 侧发起匿名 `GET /api/v1/instance` 探活（5 秒超时、禁用重定向、响应体上限 64 KiB，校验 HTTP 200 与非空 `instanceId`），探活失败不覆盖既有 `server.json` 与运行态。
- **完整 origin 守卫与切服清理**：主窗及 `window.open` 产生的受管子窗均通过 `on_navigation` / `on_new_window` 按完整 origin `(scheme, host, port_or_known_default)` 校验（处理 `http:80` / `https:443` 等价，保留 `about:blank` 兜底，拒绝跨 scheme、不同端口、不同主机及非法 scheme）；切换服务器地址后自动关闭全部非主窗/非设置窗的旧服子窗口。

## 备份快照（库文件热备，2026-09-19 任务Q 批B 起）

离线完整副本与升级回退工具见 [RESTORE](RESTORE.md#ai-升级与回退执行清单)。冷副本必须先停服停写，包含完整 DataDir/全部媒体根/独立密钥和配置，目标不可覆盖运行库；哈希核对不证明异盘或掉电安全。清单/副本按敏感数据保管，真实路径映射只存忽略的本地记录；实际介质、部署与恢复验收范围见 HANDOVER，不用工具存在代替执行证据。

- **快照是敏感数据**：快照 = 完整 SQLite 库文件（VACUUM INTO 产出），内含 argon2id 口令哈希与全部行为/库登记数据——拿到快照 ≈ 拿到整库（离线爆破口令哈希面）。备份目录位于 `DataDir/backups/`，不出服务端私有数据根；运维做异地保管/上传网盘时自行承担同等密级责任，建议加密后传输。
- **端点面三道防线**（POST/GET /backups、GET /backups/{name}/file、DELETE /backups/{name}）：
  1. **鉴权**：全部走既有 Bearer 中间件（无 security: [] 豁免；无 token 401，进 CI 安全测试清单）；
  2. **文件名白名单**：{name} 严格匹配 `^qimeng-\d{8}-\d{6}\.db$`，任何带路径分隔符/扩展名变体/目录段的输入一律 400 INVALID_PARAM（快照名完全由服务端生成，白名单外的都当穿越探测处理）；
  3. **os.Root 目录锚定**：下载/删除的文件访问经 `os.Root` 打开并锚定在备份目录内（Go 1.24+，原生拒绝绝对路径与 `..` 段），白名单误放行时的第二道闸（与 spa.go/trash.go 同一标准库底座）。
- **删除语义**：DELETE /backups/{name} 是物理删除（快照可由 VACUUM INTO 随时再生，不走回收站——铁律 4 的「媒体文件回收站」语义不覆盖服务端自产的库文件副本）。
- **扫描自噬**：备份目录在 DataDir 内，若 DataDir 被误注册为媒体库，既有扫描自噬两道防线已将其排除（与缩略图/回收站同待遇），快照文件不会被扫进媒体面。
- **恢复流程**：由 AI 按 [RESTORE](RESTORE.md#新环境恢复步骤) 在新空 DataDir 恢复并验证，不覆盖运行库、不混用旧 WAL，也不通过删除真实 WAL 修复。v1 无在线恢复端点（防止误覆盖现库）；快照恢复与完整副本恢复按各自范围核对原件和密钥。

## 作者总表镜像（唯一例外写点，2026-09-25 起，ADR-0023）

- **路径由用户显式配置**：`GET/PUT /api/v1/authors/mirror` 配置镜像目标（持久化 kv_settings `author_mirror`）；path 空=关闭（默认），非空必须是**绝对路径**（相对路径 400 INVALID_PARAM），PUT 走既有 Bearer 门禁。**能力口径（2026-10-17 审计修正）**：配置生效后，服务端确实获得「向该绝对路径原子覆写 UTF-8 文本」的能力——这是本项目服务端写「数据目录/媒体库之外」路径的唯一例外，属**认证后的高权限原语**（等价于可覆盖任意文本文件），不是"仅在数据目录内"的受限功能；因此镜像路径必须只指向本机 TXT 数据文件，**禁止指向可执行文件/启动脚本/配置文件/`authorized_keys` 等敏感目标**。无配置即无写点，配置动作本身有鉴权；token 保护等级按最高档执行（见「token 泄露应急」）。
- **写法与故障语义**：镜像单向（服务端→本地），本地 txt 手改会被下一次服务端变更覆盖；写入=临时文件+rename 原子落盘，**尽力而为**——失败仅 slog Warn，绝不阻塞/回滚资产作者/来源编辑、TXT 导入等核心操作；未配置或目标片段不存在时跳过，路径恢复后下一次变更自动补写。刷新挂点=资产作者/来源编辑保存后（ADR-0024，上传挂靠入口已退役）/TXT 导入落库后（含 keep/remove 结果）/片段删除后/镜像配置保存后/作者公开档案保存后（rebuild 不改片段不挂）。

## 作者公开资料出站访问

一次性研究资料填充使用`tools/import_creator_profiles.py`：默认离线dry-run，仅显式apply经指定API写入；Bearer只取环境，不读凭据文件、禁代理/重定向。写前核对所有候选的ID、原名、普通/COS类型，已有档案/人工字段不覆盖，revision冲突单独计数。子代理自标verified不构成确认，默认写candidate；只有主代理复核的本地ID名单才可标verified，且另有显式开关才启用维护。研究报告/名单保留忽略目录，日志仅计数/固定错误类别；不得把真实作者清单、链接、token或上游响应正文写日志/仓库。

主页、证据与头像只允许无userinfo/fragment的HTTPS URL及标准443端口，拒绝localhost、私有/回环/链路本地/共享地址、文档/基准网段与特殊IPv6转换范围。读取时禁环境代理与重定向，每次连接先解析并校验全部地址，再直接拨已验证IP（TLS仍校验原域名），防DNS重绑。无平台凭据时只读取可直接访问公开页，不绕登录、付费或访问限制。

公开页/RSS每次最多1MiB、头像2MiB、15秒总超时；主页与头像共享最多2并发，维护串行且每作者至少24小时检查一次，停机取消并等待退出。HTML使用官方golang.org/x/net/html的HTML5 tokenizer提取meta候选，不执行脚本，不把og:image宣传图当头像；RSS/Atom最多30条且不解析外部实体。失败保留人工字段。认证头像代理读取已保存的本地图片或来源地址，嗅探确认PNG/JPEG/GIF/WebP并设nosniff，不转发cookie/用户令牌，不自动下载作品。研究清单与现场报告只放忽略的本地审计目录，不入库；外部研究默认仅发送公开名称/主页；用户明确授权指定作品截图反向搜图时，可将该范围截图上传到指定检索服务，并在忽略的本地证据中保存授权范围、文件摘要及检索结果。浏览记录、令牌与私有配置仍不外传。v2恢复不启用维护，须人工核实后另行开启。

作者v2备份的可选离线头像仅接受标准Base64，编码长度与解码后2MiB预算、PNG/JPEG/GIF/WebP嗅探及同条档案的头像来源均在业务写入前校验。图片内嵌保存在作者附属档案，普通资料响应排除正文；认证头像接口可直接返回本地图片，缺图时沿用公开来源出站校验。既有资料仅在来源相同且缺图时补图，改换来源即清旧图；身份迁移、删除和版本冲突保护沿用同一档案事务。备份请求64MiB总预算继续适用，规则见[迁移专题](domain/migration.md#作者公开档案)。

## 研究 provider 网关出站与显式代理边界（ADR-0053，2026-11-30）

研究流水线默认关闭（`research.enabled=false`）；启用后 provider 网关与本机 Lens sidecar 两条链路严格分离：

- **统一安全底线（直连与代理模式均强制执行）**：只允许固定 provider 矩阵内的 `https://` URL（禁止 `userinfo`、禁止非白名单主机、不提供任意 URL 抓取面）；`CheckRedirect` 恒拒重定向；20s 拨号/TLS/总超时；`io.LimitReader` 2MiB 响应体硬上限；禁用连接复用；**绝不读取系统环境代理变量**（`HTTP_PROXY`/`HTTPS_PROXY`/`ALL_PROXY`，禁止 `http.ProxyFromEnvironment`）。
- **默认直连模式（`research.provider_proxy` 为空）**：每次请求在拨号前解析全部 IP 并校验为公网单播地址（拒绝私网、回环、链路本地及 `198.18.0.0/15` 等保留/基准网段，防 SSRF 与 DNS rebinding），随后直接拨已验证 IP。
- **显式代理模式（`research.provider_proxy` / `QIMENG_RESEARCH_PROVIDER_PROXY` 非空）**：面向本机 TUN fake-IP（`198.18.0.0/15`）或容器经显式宿主机代理出网场景；仅接受 `http://`、`https://`（CONNECT）、`socks5://`、`socks5h://` 且含可见 ASCII 主机与显式端口（1–65535）的纯权威地址，拒绝 `path`/`query`/`fragment`/`opaque`，配置加载与客户端构造期校验失败即拒绝启动。目标域名由代理远端解析，不走本机 DNS 校验。
- **fail-closed 防旁路直连**：代理模式下的自定义 `DialContext` 严格校验拨号目标 `addr` 等于已配置的 `proxyAddr`，非代理地址一律拒绝；代理关闭、拒绝连接、超时或 CONNECT 返回非 200 时直接失败（`status=provider_unavailable`、`code=PROXY_UNAVAILABLE`/`UPSTREAM_TIMEOUT`），**绝不静默降级直连上游**。
- **凭据脱敏与 sidecar 隔离**：若代理 URL 携带 `user:pass@`，仅允许经环境变量或被忽略的 `*.local` 注入，不得入库；启动诊断日志、运行期告警日志与构造/传输错误统一脱敏为 `scheme://host:port`（绝不输出凭据明文）。显式代理**不影响 Lens sidecar**（`server/internal/research/sidecar.go` 独立维持 loopback `http://127.0.0.1:<port>`/`http://[::1]:<port>` + Bearer token 契约）。
- **信托边界**：显式代理属于部署方显式配置的受信出网组件；代理自身转发到何处及目标网络的访问控制由部署方管理，服务端继续强制目标域名白名单、HTTPS 证书校验、禁重定向与响应上限。

## 依赖与供应链

云端安全门禁先后确认 Go 1.27.2 命中 [GO-2026-6809](https://pkg.go.dev/vuln/GO-2026-6809)（证书验证）与 1.27.3 命中 [GO-2026-6859](https://pkg.go.dev/vuln/GO-2026-6859)（net/http）；工具链最低版本按官方修复版本依次提升，当前为 1.27.4。各云端构建继续读取 go.mod，不关闭或忽略扫描；仅补丁版本修复，不扩展为依赖批量升级。

- 日常 PC 更新由 build-pc.yml 云端生成 Windows 服务端、Web 与逐文件发布清单；AI 核对来源提交的完整门禁、artifact 摘要和清单哈希后部署，不包含或上传用户配置与数据。日常启动链只运行已安装程序，不再本地编译；该出包通道不自动部署、不替代完整门禁，操作与兼容边界见 deploy/README 和 RESTORE。
- PHP 风险适用性（2026-10-22）：[php2shell-checker](https://github.com/openai/php2shell-checker) 只依据 PHP 版本判断补丁状态，隐藏版本返回 UNKNOWN，不能用没有 PHP 响应头证明安全。本项目服务端为 Go，Web 为静态 React，Android 内嵌 Go 与 ffmpeg/ffprobe；源码、依赖及部署定义没有 PHP/PHP-FPM/FastCGI 运行链，媒体上传白名单不接受 PHP，故当前交付形态不适用该 PHP 风险。此结论不覆盖宿主上其他 PHP 应用、未来另加的 PHP 代理或其他类型漏洞；引入这些组件须重新核对。
- 按用户 2026-10-20 最新要求恢复 Dependabot 每周版本升级候选及自动安全升级 PR；覆盖 Docker、Go、Web/desktop npm、桌面 Cargo 和 GitHub Actions，每个更新配置（生态 + 目录）最多 1 个常规待处理 PR（安全更新使用 GitHub 独立额度）。只自动提出 PR，仓库不启用自动合并；合并须审阅兼容性并通过当前 head 的完整门禁；GitHub 自动生成的 PR 正文不豁免文档影响说明，必要时由维护者补齐后重新检查。保留 Dependency Graph、漏洞告警及人工安全修复。security.yml 扫描 Go、Web/desktop npm、桌面/补丁测试 Cargo 锁文件与 PR 依赖变化，并对 glib 回移植补丁做来源校验和 Linux release 回归。npm/Cargo 按锁文件，扫描工具固定版本，high 起阻断，不自动忽略既有漏洞；实际扫描结果及受限状态见 HANDOVER；不能仅凭配置存在声称检查通过，告警清零也不表示没有未知漏洞。Actions 固定完整 SHA，顶层 contents: read，checkout 不保留凭据；规则由文档门禁检查。
- Debian bookworm-slim 基础镜像已固定官方 registry 清单 SHA-256 digest，并核对响应内容哈希；apt 包仍随仓库更新，完整镜像复现与 CI 镜像构建为待办；旧 fnOS 记录仅虚拟机彩排。基础 compose 维持原权限，新增显式 hardened 叠加配置要求部署者指定 UID/GID，并 cap_drop ALL/no-new-privileges；先核对挂载卷权限，见 deploy/README。配置不等于目标 NAS 已验收。
- GTK3 链的 glib 0.18 使用官方归档加上游 #1343 两行回移植（[ADR-0047](adr/0047-glib安全补丁回移植.md)）；不伪造版本、不配置告警忽略或手工 dismiss。CI 验证快照及 Cargo 实际来源，原版运行时失败和修复版优化测试通过共同构成修复证据；不能仅凭注册表来源消失或扫描不再提示宣称修复。来源、许可及退役条件见 [补丁说明](../desktop/vendor/README.md)。
- 引入依赖先核对官方维护/兼容信息和已知漏洞，再按 [AI_README_FIRST「选型约束」](../AI_README_FIRST.md#选型约束) 区分重大选型与轻量通道；不把所有补丁/开发工具更新一律要求为新 ADR，也不豁免现有安全门禁。
- Android 云端同签名构建使用仓库级 GitHub Actions 加密 Secret `QIMENG_DEBUG_KEYSTORE_B64` 还原既有 keystore；Base64 只是编码，保密性来自 Secrets 的存储与访问控制。真实值不得提交、回显（含 `set -x`）或作为日志/artifact 上传；候选包上传路径不得包含还原目录或其他密钥材料。Secret 名称、变量引用和公开证书指纹不等于私钥泄露，不能据此删除正常签名接线。普通审查/文档维护不默认创建、更换或重新上传密钥。

## 仓库卫生（密钥与隐私不入库，2026-09-30 开源前审计建立）

- **红线**：明文口令/令牌/密钥/共享密钥、设备序列号、内网拓扑细节、含用户名的本机绝对路径，一律不得进入任何被跟踪文件——代码、配置、测试、文档（CHANGELOG/HANDOVER 等记录性文档一视同仁）。
- **正确姿势**：密钥只经 `QIMENG_*` 环境变量注入或运行时生成并持久化到数据目录（如 media-secret、`QIMENG_AUTH_DEV_SHARED_SECRET`）；部署差异走 gitignore 的 `*.local`；测试口令必须是明显合成值（如 `test-password-001`）。
- **提交前自查**：使用下述隐私 hook/Gitleaks 及相关改动的人工核对，输出只保留脱敏类别/计数，不把匹配正文再复制进报告或审查意见。真实凭据若已外传，先撤销/轮换，再清理文件并核对 Git 历史、PR、日志与产物；历史重写不等于凭据失效。需要改写远端历史时先明确范围并取得相应授权，遵守分支保护，不把强推当普通维护步骤；未确认隔离/移除前不恢复公开。
- 2026-09-30 开源前审计实录：CHANGELOG 曾明文记录真实管理口令与真机序列号（连同全部历史版本），已 filter-repo 全历史重写清除；测试口令换合成值。

- **个人使用数据同等保护**：原始媒体、数据库、便携备份、文件/作者明细、现场审计报告以及实际库规模/行为数量等汇总只保存在忽略的本地目录。公开交付记录只写检查范围和定性结论，不复制用户数据或精确使用统计；Git 作者/提交者使用 GitHub noreply 身份，个人邮箱也属于历史审计范围。
- **防止再次入库**：`.gitignore` 补充数据库/旁文件、私人备份/报告、环境配置变体和私钥容器；已跟踪文件及 `git add -f` 仍需门禁。AI 在本机设置 `core.hooksPath=.githooks`：pre-commit 检查真正的 staged 内容并调用 Gitleaks，pre-push 检查工作区候选文件、全部可达历史和作者元数据。扫描器固定版本和摘要，安装路径/本机额外敏感标识只存 Git 本地配置及忽略的 `.privacy-policy.local.json`，不复制入库；方法见 [工具入口](../tools/README.md#隐私与密钥门禁)。缺少扫描器或扫描不完整时拒绝提交/推送，命中只输出类别与数量。
- **GitHub 身份与仓库保护**：账号同时开启“Keep my email addresses private”和“Block command line pushes that expose my email”，本机作者使用该账号 noreply；创建 PR 后仍须扫描 GitHub 自动生成的合并检查提交，不能只检查本地作者。master 要求 privacy/docs 通过且禁止强推/删除；同名公开仓库启用 GitHub 密钥扫描与推送保护。防护代码已合入主分支，分支保护与本机 hook 已启用；未安装 hook 的其他克隆仍须自行接线，不能用一次扫描代替长期门禁。
- **云端兜底与边界**：security workflow 的 privacy job 只读检出源码，执行合成回归及 Gitleaks/隐私检查，不上传命中报告或私人材料；扫描结果不能保证未知格式或人为绕过 hook 绝不泄露。本地只读隐私运维、提交/推送 hook 和文档静态检查的执行范围见 [协作规范](../AI_README_FIRST.md#验证与交付)，自动构建/单测/基准仍走云端。公开后移除敏感数据须审计分支、标签、PR 引用、作者信息、讨论及产物；force push 不能清理 GitHub 的只读旧 PR/缓存，未确认隔离或移除前不恢复公开，也不能声称抹掉他人既有副本。

## 通用响应与后台可靠性

SQLite 默认 WAL/FULL：通过连接 DSN 对每条连接设置同步，优先保留已提交收藏、事件和手工编辑（[ADR-0048](adr/0048-SQLite提交持久性优先.md)）。旧 NORMAL 可能在断电/系统崩溃时丢已提交事务，不能把行为真相误写为重扫可恢复。FULL 增加提交 IO，不保证设备故障、跨文件系统原子性或真实掉电验收，独立副本仍按 RESTORE 执行；本轮源码改动未等同日常包已更新。

以下是现行机制；实施经过见 CHANGELOG 第五百三十六笔。

- **JSON Content-Type 强制**（红线 6 已同步）：全部 JSON 端点拒绝非 `application/json` 请求体，关闭跨站简单请求打未鉴权 setup/登录的伪造面。
- **auth 限速计数顺序修正**：dev 模式 404 与格式非法请求不再消耗共享配额；窗口仍为进程级共享（不区分 IP）的已知可用性边界已记档。
- **明文 token 响应加 `Cache-Control: no-store`**（setup/login/dev-login 三处统一 `writeAuthToken`）。
- **ffmpeg/ffprobe 输入加 `-protocol_whitelist file`**：阻断不可信媒体的外部 URL/本地路径引用面。
- **local-sync trigger 409 脱敏**：通道级 lastErr（可能含绝对路径）只进服务端日志，响应固定文案。
- **可靠性同批**（非攻击面，但影响可用性与数据安全兜底）：后台任务统一 `safego` panic 兜底、优雅关闭超时不再 `os.Exit(1)` 跳过清理、HTTP Server 增 IdleTimeout/MaxHeaderBytes、SQLite 连接池显式上限（每连接 32MiB 页缓存 × 不限连接的内存放大）、facets 并发限 4、缩略图预热单飞、回收站恢复残留清理补 `ErrMoveDidNotCreateTarget` 哨兵（ADR-0038 三调用点一致）。
- **用户拍板保留项**：日常本机启动链的 `QIMENG_AUTH_DEV_MODE=1`（`_server-common.cmd`）与 `:8420` 局域网监听**保持现状**（用户本人使用）。这仍是「免密登录通道暴露给整个局域网」的风险接受项：仅限受信家庭内网，生产/远程部署必须关闭 dev 模式（见「开发模式」节）；同 LAN 的不可信设备（访客 WiFi）可免密取得 admin 的风险由用户承担。

## 安全测试（进 CI，全绿才许合并）

1. 无 token 访问任意 API → 401
2. 过期/伪造签名的直链 → 403
3. `../`、绝对路径、URL 编码穿越变体 → 400 且无文件读写发生
4. 超大 body、超限分页 → 413/400
5. 白名单外扩展名、伪造扩展名（.jpg 实为 .exe）→ 400
6. 删除资产 → 文件出现在回收站而非消失
7. AI 客户端：缺少 scope / 未映射写请求 → 403 `FORBIDDEN_SCOPE`；过期、撤销、轮换后的旧 token → 401；AI 写请求（含被拒绝）落 `ai_audit`，管理员请求不落；存量凭据含已退役 scope（`device.apply`/`backup.restore`）平滑剥离并记 Warn，纯退役凭据拒绝鉴权，未知 scope 仍 fail-closed；按客户端限流超限 → 429 `RATE_LIMITED` + `Retry-After`；外部执行器租约失效 → 409 `LEASE_LOST` 且不能续租/写步骤/回传终态；AI 客户端访问凭据管理/审计端点 → 403（仅管理员会话）

## 已知安全边界（2026-09-17 全检审计记档，均为风险接受而非遗漏）

- **App 全局明文 HTTP**（`usesCleartextTraffic`，无 network_security_config）：局域网 http 是既定部署形态（本机 18430 与 LAN 8420 都是 http），远程访问走隧道兜底（红线 8）。network_security_config 只能按域名放行明文、无法表达「任意私网 IP 放行、其余拒绝」，收窄会直接断掉核心场景，故维持现状；陌生 WiFi 下连局域网地址时 token/媒体明文过空口属用户责任边界。
- **Android 内嵌形态回环共享风险的现行缓解**：Android loopback 全设备共享。App 拉起子进程时随机生成 256bit 共享密钥并经内存槽注入；dev-login 校验 `X-Qimeng-Dev-Secret`，不匹配 401。不能因为地址是 127.0.0.1 就认为同机其他 App 不可访问；Termux 未覆盖该缓解的边界见下一条。
- **Termux 形态 A dev-login 是共享密钥缓解的漏网路径**（2026-10-03 记档）：`deploy/termux/qimeng-start.sh` 同样以 `QIMENG_AUTH_DEV_MODE=1` 绑 127.0.0.1:18430，与上条同一台设备共享回环，但**没有**共享密钥门禁——同机恶意 App 可直接 `POST /auth/dev-login` 免密取得 admin token（后果同上条）。内嵌形态 B 已用随机共享密钥缓解（`X-Qimeng-Dev-Secret`），Termux 形态 A 是该缓解未覆盖的路径。理论缓解 = 密钥落 `~/.qimeng/`（权限 0600）+ App 侧取用，但 App 跨沙箱读 Termux 私有目录无标准通道、如何把密钥交给 App 需产品决策——暂记边界待立项。
- **App token 明文 DataStore**：2026-09-06 风险接受决策（代码注释记档）。2026-09-17 补备份排除规则（`dataExtractionRules`/`fullBackupContent` 排除 `server_config.preferences_pb`）——明文本机落盘在接受范围，随系统/云备份外带不在，已关闭。2026-10-03 审查批扩排除面：暂存浏览事件 Room 库（`databases/qimeng_events.db` 及 `-wal`/`-shm` 三文件，两规则文件同集排除）——行为数据随系统/云备份外带面一并关闭；`client_prefs`（UI 偏好 + 搜索历史）维持可备份（低敏感口径，风险接受）。
- **web token 存 localStorage**：Bearer-SPA 常见取舍（XSS 可读面）；多会话模型下泄露后果收敛为单会话（可 logout 吊销），维持现状，有实测需求再动协议（cookie/刷新机制）。
- **SPA 静态目录相对路径兜底**：`web.static_dir` 为相对路径时先按启动工作目录解析，未命中再按可执行文件所在目录解析；只影响托管目录选择，不绕过 `os.Root` 的根内约束，也不接受请求参数指定目录。可执行文件目录被替换等同于替换程序本体，属于部署完整性边界。

## 远程访问姿势（将来启用）

NAS 与手机均装 Tailscale（免费档够用），登录同一账号组成虚拟内网。服务端 HTTP 不变，加密由隧道保证。**禁止**自行在路由器做端口映射 + 反代裸露服务。

Web 上传队列与事件账本的 IndexedDB 封装等待事务 complete 才确认请求结果（[平台提交事件](https://developer.mozilla.org/en-US/docs/Web/API/IDBTransaction/complete_event)）；提交期 abort 继续抛错。队列将初始化/恢复/写入/终态删除故障与服务端成功事实区分，重试只重放本地 IO；旧任务终态标记仅尽力落盘，双重失败/浏览器清理仍可丢失刷新恢复依据，不能外推为媒体重复上传永远不发生或设备持久性保证。

## 缓存与运行时资源边界（ADR-0040）

原跨端便携备份端点与 `portablebackup` 服务已于 Phase 1 `P1-2` 退役（不再暴露 64MiB 导入/导出入口），已入库历史表与事件身份原样保留。以下缩略图、推荐与上传资源预算边界继续有效：

缩略图不同表示待处理预算由队列/集合/尺寸生成共用引用，至多256键；外层集合元数据单独限256；后台新增表示最多255，为新前台保留一格准入，同键加入不重复计数。前台准入等待可取消且限60s，未接纳不续生；后台满载保留 ErrQueueFull 重试。请求取消不取消已接纳生成；服务关闭停止准入并取消根 context、收齐续生体，默认最多等待60s，超期明确记录而不静默宣称结束。

缩略图局部回填使用内部事件范围（不进入对外 SSE）：资产/库待办超限提升全量，信息缺失也全量，独立十分钟全量兜底保留；局部结果不冒充全库覆盖。所有范围查询仍过滤启用库，进度等待可取消且取消不缓存。缩略图回填/覆盖进度使用扫描元数据定位当前表示，只读检查缓存，尺寸已知且缩略图命中时不再逐个触碰原件或祖先目录；仅缺失图片尺寸的后台测量允许安全根内有界读头，测量前后核对同一文件及扫描版本，持久化时再以库/根/路径/版本/updated_at作条件更新，不改变源时间和身份；仅尺寸更新的内部事件标记不进入SSE载荷、不推进资产集合修订号；覆盖进度请求不触发测量或写入。缺图投递仍经 PathWithinRoot 拒绝越界/链接，实际生成和媒体出口仍读取并核对原件版本。快照不充当授权或原件真实性证明，扫描发现变化前的统计延迟与外部换链竞争边界保留；不同版本/孤儿不得计入覆盖。共用生成的原件复核与失效缓存清理在后台续生体内完成，不被等待者取消跳过。

缩略图过期版本响应 no-store，未带版本的旧直链须重验证；版本选择不扩大媒体签名授权，路径/过期时间验签不变。表示版本依赖扫描器 size+mtime，不能证明相同大小/时间戳的恶意原件改写；内容哈希仅作为实际缩略图强验证器。

推荐冷算的服务级 context 与请求等待分离，不同键最多 min(2,GOMAXPROCS) 个，同键共享；候选未装载的准入等待可取消，不预注册无限量后台计算体。关停停止准入、取消 SQL 并收齐后关库；Clear 仍只阻止迟到发布，取消不缓存为业务结果。推荐启动多 seed 仅临时复用同环境输入及 seed 无关的只读准备，结构性失效后停止复用，迟到结果不得回填新一代；输入不进入常驻缓存，seed 的顺序身份不合并。推荐顺序缓存最多 32 流/100000 个 ID，先清过期项再逐个淘汰冷项，命中不延长 60 秒 TTL；单流超预算不截断候选，仅退回冷算且不清空已有流。快照页重新检查存在/启用库/媒体/COS 资格，协议响应和签名 URL 不持久缓存（ADR-0046）。Go 构建与扫描读取 go.mod 的安全补丁版本，lint 使用同工具链从固定源码构建；Web 已移除未使用的 shadcn CLI 漏洞链，安全扫描不添加忽略项。

Go 1.27.2 的导出格式要求升级 lint 至 v2.15.0；新增 G703 污点检查对 MoveFile 的四个底层文件调用给出跨函数校验误报。只在这四行标注 G703 及调用方 NormalizeRelPath/PathWithinRoot 依据，不关闭规则，不豁免 depguard，也不把既有外部换链风险写成已解决。根边界和跨卷场景继续由 filing/httpapi 的安全回归覆盖。

单文件大小配置upload.max_bytes与客户端maxBytesMb已按用户要求退役；兼容输入仍解析，但不作为业务大小上限。分片会话数量/暂存总预算、类型/MIME/路径与存储安全余量均保留；不将取消单文件上限解释为取消存储资源预算或格式校验。

## 局域网地址发现

IPv4 UDP18421仅在HTTP通配IPv4监听时开放，内嵌回环服务不回应；不携带主机名、库名、路径、凭据或业务数据。96字节定长随机标记请求、小于请求的回应、私网/链路本地/回环来源及每进程20回应/秒限制反射和资源占用；没有按来源无限增长的状态表。发现出错记录警告，HTTP不因此停止。不要把该端口映射到公网。

发现回包与历史IP均不构成服务身份验证。App只填候选，用户确认后走原登录链；不根据发现自动转发旧token/密码、切换已登录会话、离线事件或上传目标。历史仅保留5个成功地址于原客户端DataStore，不保存密码；退出登录仍保留地址，与旧行为一致。AI调试工具只发发现包、不访问媒体库；输出含现场地址，不得提交，报告放忽略目录。协议与范围见[服务端说明](../server/README.md#局域网发现)。

X简介原文通过xProfile绑定已核对的HTTPS X/Twitter账号主页，原文1000字符、中文译文2000字符且绑定同一原文，账号路径校验排除帖子、搜索与站内功能路径。简介作为文本展示，旧客户端省略保留原值；便携补充要求与本端已核实账号对应。电脑公开资料采集的原文、账号ID复核和失败证据保留在忽略的本地审计目录。


## 设备资料目录

统一维护目录是用户选择的设备本地目录，备份含私有资料与离线头像，不进入源码或公开构建产物。Android复用所有文件访问授权，只允许主共享存储内的现存子目录；固定子目录及输出名逐一校验，canonical路径不得经链接越界。派生备份URI、上传归档位置及维护根同时提交偏好，旧SAF备份仍支持。目录编排串行，单文件AtomicFile写入，失败保留错误；单文件成功不能当作整轮全部成功，完整v2可用于恢复资料。TXT与备份读取沿原字节预算。

Web只操作浏览器明确授权的DirectoryHandle，句柄限当前origin并用IndexedDB完成事务确认。导出前校验全部TXT文件名与重复名，保留原文；自动槽不写手动槽，片段索引限定当前有效片段。浏览器缺少目录能力或拒绝授权时保留文件下载/导入流程。上传完成后的本地原件副本独立记结果，同名拒绝覆盖，不把归档失败变成上传重试。媒体原件由既有上传、归档和回收站边界维护。

Android本机模式选择统一根目录时，以master镜像模式绑定作者资料/作者总表.txt，先导入TXT再选目录及以后更换目录都将当前作者和实际关联写到新位置。原目录文件保留。远程连接不把手机路径写给远端。偏好提交失败会恢复先前镜像配置，补偿失败与原错误一并保留。主表摘要识别尚未导入的外部编辑，自动写回暂停并提示先导入；确认导入后的原文可由服务端片段识别，继续合成主表。

目录SHA-256按备份原始字节计算，校验文件上限1KiB。摘要为文件一致性检查，不能认证备份来源。导入前本机状态保存失败则不提交导入，保存按「当前/上次」两代目录轮换（旧 flat3 三代布局兼容读取）；自动备份通过摘要拒绝覆盖被外部替换的待导入文件。Web自动写回只查询已有授权，不在后台弹权限；单文件提交及摘要分开，未完成的配对由读前校验拒绝，不宣称目录跨文件原子性。

Android目录编排的镜像配置同步SDK调用及路径解析均在IO上下文内执行，主线程只呈现状态；导入前快照沿同一边界。

## 外部AI维护与本地权限的已确认需求

2026-11-14 工具执行端增量（源码，部署/验收见 HANDOVER）：首次工具权限默认 read，
额外权限必须显式授予；可选可信任务授权文件绑定 API 实例、有效期、工具和输入
字段精确值。confirm=true 和普通 SHA-256 计划指纹不是用户授权证明，Go AI scope、
对象版本及本地路径边界继续强制；授权内操作可自动完成。工具会话有调用/时间/
无进展限额，显式 TASK_ID+STATE_DIR 时跨进程共享有界预算记录，不保存业务事实。
长结果和原计划仅存私有本机状态目录，引用绑定实例、凭据摘要和规则/工具版本并做
完整性/有效期校验；模型只取有界脱敏摘要/续读，planRef 由执行端无损解析再校验。
这不承诺服务端动作级确认 token、多实例总费用或未接入执行器的外部消费已受控；
现有维护 leaseToken 仍须按受控执行器的短期能力凭据边界保管。

任务授权覆盖注册工具与 recipe 原语的全部副作用；read scope 仍是实例级读取，
不把参数约束文件描述成按作者/库隔离的读权限。未决写入在操作前持久预留，跨客户端
不得越过未决项重新派发写入；读取可用于核验，可信端回读后再核销。缓存发布与容量
核对使用跨进程互斥；本机路径须先对完整字符串脱敏，再按字符分页，防止拆页重建。
展示预算在执行前校验；业务返回后发生呈现故障，明确报告执行已返回及原业务状态，
不伪装成未执行，也不把不确定操作换 ID 重试。

2026-11-06第二批需求调整了原方向，[ADR-0052](adr/0052-外部AI维护需求修订.md)取代ADR-0051的标签加密部分：取消标签加密、外部代号与AI标签维护，标签维持现行明文存储、FTS5与UNIQUE约束，搜索、筛选、排序及关联语义不变；不新增加密、代号、密钥与迁移工作，标签隐私增强不再列入范围。实施规范见[任务书](AI_MAINTENANCE_TASKBOOK.md)（标签范围见第1、3节；本地权限与无前台桥接见第6节）。

- **本地维护权限**：PC/NAS上的可信执行端可只读访问服务端数据目录（`qimeng-data/`的SQLite/WAL与备份快照），用于核对与备份，读取不授权改写运行中的库；可在用户授权的资料维护目录内读写。业务数据写入一律走正式API（Bearer admin，凭据只放忽略的本地配置），不开放数据库直写，不向外部模型导出密钥/令牌，8420真库禁止测试写入。
- **无前台跨端通道（PC→手机单向）**：手机本机模式与PC 8420是两个独立实例，没有服务端→手机单机库的在线回写通道。手机后台worker（WorkManager，必要时带通知的前台服务）在充电与Wi-Fi约束下主动拉取PC任务：先自动导出两代备份与摘要 → 校验版本/指纹 → 分段应用主表TXT对齐或v2导入 → 回读核对 → 回传结果。不需要手机前台、不需要USB；手机主动连电脑，手机不新增监听面；离线、授权失效或进程被杀后可恢复，状态含`waiting_authorization`、`waiting_device`。
- **导入语义与保护**：主表TXT只含作品与来源，不含头像、简介和译文；完整资料必须走v2导入。v2分段合并维持现有语义（事件身份、收藏/关注并集、作者档案保留本端并补缺、TXT keep重建、appPrefs覆盖；标签组时间裁决沿用现行迁移规则）。导入前先导出是规范保护，桥接必须自动执行，保存失败即中止。
- **数据处理**：外部网页、文件名、媒体元数据与模型输出均按不可信数据处理，模型输出先过结构校验与允许动作清单再进入正式API；任务授权绑定实例、输入根、动作、字段与出站样本范围，实际外发字段逐项记录，现有鉴权、路径、回收站、原件及隧道边界继续适用。

实施前现行机制不变：当前装机仍是三代备份、标签明文与无桥接，上述权限、桥接与两代布局尚待实现（详见任务书与[ADR-0052](adr/0052-外部AI维护需求修订.md)）。

## 同指纹重复合并与原件无损替换安全边界（Phase 4 D-10/D-11/ADR-0059）

- **权限分级**：`GET /api/v1/duplicates` 属只读核查面（AI 凭据持 `read` scope 可读）；`POST /api/v1/duplicates/merge` 为高风险人工确认合并操作，**仅限管理员会话**（未映射至 AI scope，AI 客户端调用默认 `403 FORBIDDEN_SCOPE`）；`POST /api/v1/assets/{assetId}/replace` 接受管理员会话与持有既有 `asset.upload` scope 的 AI 客户端。
- **跨库隔离与回收站硬约束**：合并强制同 `library.kind`（跨 `normal`/`cos` 拒绝 `409 CROSS_LIBRARY_KIND_MERGE_FORBIDDEN`）且强制非空 `content_sha256` 严格一致；被合并副本与被替换旧原件一律经双 `os.Root` 句柄移入回收站并写 `TrashMeta`（配合 `file_intents` 崩溃恢复），永不静默物理销毁；所有合并记录不可篡改写入 `asset_merges`（含幂等键冲突拦截）。
- **无自动删重**：系统不提供任何自动静默删除重复原件路径；外挂字幕迁移仅操作镜像字幕根内普通文件、跳过符号链接，且目标冲突绝不覆盖。
