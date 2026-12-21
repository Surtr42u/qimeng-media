# SECURITY - 安全设计与边界（唯一权威）

> **威胁模型**：纯内网单用户起步；防局域网误访问/横向渗透（访客 WiFi、受入侵设备）+ 未来远程隧道暴露面，不防公网级 DDoS/爬虫。文档声明不等于验收证据，安全验证以 CI 安全测试与实际交付记录为准。

## 按任务跳转与代码落点

所有安全相关改动先查 [红线清单](#红线清单ai-改代码时逐条自查)，再按任务跳对应小节（纯视觉任务不需通读全文）：

| 改动领域 | 对应章节 | 核心源码落点 |
|---|---|---|
| 鉴权、会话、开发免密、签名直链 | [鉴权设计](#鉴权设计) / [开发模式](#开发模式红线-5-的受限例外) | `server/internal/auth/`、`server/internal/httpapi/middleware.go` |
| AI 客户端凭据、scope、审计与本地执行根 | [独立 AI 客户端凭据](#独立-ai-客户端凭据scope-与审计adr-0057) | `server/internal/aiauth/`、`server/internal/httpapi/aiclient.go`、`tools/ai_maintenance/{pathguard,fileref,artifact_ref}.py` |
| 上传、本机入库、移动改名、回收站、重复合并 | [文件安全与跨卷恢复](#文件访问与跨卷恢复一致性adr-0039--d-10) / [上传安全](#上传安全与客户端归档) / [本机直接入库](#本机直接入库ingest-local) / [同指纹合并与无损替换](#同指纹重复合并与原件无损替换安全边界) | `server/internal/filing/`、`server/internal/mediawrite/`、`server/internal/uploadsess/`、`android/core/data/src/main/java/media/qimeng/app/core/data/upload/` |
| 出站访问（作者档案 / 研究代理） | [作者公开资料出站访问](#作者公开资料出站访问) / [研究 provider 网关](#研究-provider-网关出站与显式代理边界adr-0053) | `server/internal/creatorprofile/`、`server/internal/research/` |
| Host 校验、桌面壳、热备、作者镜像、发现 | [Host、桌面壳与网络边界](#host-校验桌面壳与局域网发现) / [热备快照与作者镜像](#备份快照与作者总表镜像) | `server/internal/httpapi/middleware.go`、`desktop/src-tauri/src/{probe,server_config,main}.rs`、`server/internal/backup/`、`server/internal/landiscovery/` |
| 依赖供应链、仓库卫生与已知风险接受 | [依赖与供应链](#依赖与供应链) / [仓库卫生](#仓库卫生密钥与隐私不入库) / [安全测试与已知边界](#安全测试与已知边界) | `.github/workflows/security.yml`、`.githooks/`、`tools/check_privacy.py` |

---

## 红线清单（AI 改代码时逐条自查）

| # | 红线 | 强制机制 |
|---|---|---|
| 1 | 路径穿越 | 所有请求路径先 `filepath.Clean` + 前缀校验限库根内，拒 `../` 与符号链接/junction（`PathWithinRoot` / `os.Root`）；handler 禁手拼路径 |
| 2 | SQL 注入 | sqlc 全参数化，禁字符串拼接 SQL（lint 强检） |
| 3 | 媒体误删 | `DELETE` 一律移回收站；物理删除仅走回收站显式管理操作或到期自动清扫 |
| 4 | 上传滥用 | 四道校验：扩展名白名单 + 文件头魔数嗅探 + 声明大小/卷余量与暂存总预算 + 目标路径防穿越；流式写临时文件 + 原子 `rename` |
| 5 | 无鉴权访问 | 除 `/api/v1/healthz`、`/api/v1/readyz`、`GET /api/v1/instance`（仅返随机 `instanceId` + `version`，`no-store`，仍过 `hostCheck`）与 auth 端点（setup/login/dev-login）外全部要求 Bearer；媒体与字幕直链走短期 HMAC 签名，禁裸直链 |
| 6 | 请求体与跨站滥用 | JSON body 上限 1 MiB（`decodeJSON`）；全量 JSON 端点强制 `Content-Type: application/json`（阻断跨站 no-cors 简单请求抢注 setup/login）；分页 size 与 SSE 连接数有界 |
| 7 | 信息泄露 | 错误响应不含内部路径/堆栈；明文 token 响应固定 `Cache-Control: no-store`；`/metrics` 随全局 Bearer 门禁；服务端落盘日志与客户端日志均经 `applog.RedactString` 脱敏且诊断端点禁曝宿主机绝对路径 |
| 8 | 公网暴露 | 永不开公网端口映射；远程访问仅走 Tailscale/WireGuard 隧道 |

---

## 鉴权设计

- **多设备并发会话（ADR-0021）**：首次 `POST /api/v1/auth/setup` 设密码（argon2id）；有效 token SHA-256 存 `auth_sessions`（每用户上限 16，超限裁最旧），每次登录签独立会话，多端互不挤兑；`POST /auth/logout` 仅吊销当前会话（**重新登录不再吊销旧 token**；应急全量吊销须停服清空 `auth_sessions`）。
- **认证端点限速**：`setup`/`login`/`dev-login` 共享进程内固定窗口（默认 10 次/分，429 `RATE_LIMITED`）；仅在真正进入凭据校验前计数（dev 关闭 404 与格式非法不消耗配额）；按进程共享不区分 IP 属单用户内网已知边界。
- **安全响应头**：全站固定 `X-Content-Type-Options: nosniff` + `X-Frame-Options: DENY`（防 MIME 嗅探与 iframe 点击劫持）。
- **窗口对齐 HMAC 签名直链（ADR-0027）**：`/media/orig/...` 与 `/media/sub/{assetId}?lang=...` 共用签名（仅签路径+`exp`），`exp = 下一窗口上界 + TTL`（默认 6h，实际有效期 ∈ `(6h, 12h]`），同窗签出逐字节一致 URL 以命中浏览器缓存；原件直链在 `contentVersion > 0` 时另附 `&v=<contentVersion>`（不入签名，仅用于无损替换后同窗驱逐脏缓存），响应头仍严守 `Cache-Control: private, max-age=<ttl>` 短 TTL 边界（不改 `immutable`）；总闸吊销 = 删除 `media-secret` 文件换密钥。外挂字幕只从 `<库根父目录>/5  字幕/<库名>/` 经 `PathWithinRoot` 与目录枚举读取，单文件上限 `8 MiB`（超限 413），转码 UTF-8/VTT 仅在内存完成不写盘。

---

## 开发模式（红线 5 的受限例外）

- **默认关闭**：`auth_dev_mode` / `QIMENG_AUTH_DEV_MODE` 默认 `false`（关闭时 `/auth/dev-login` 恒 404）；开启时免密签发独立会话（Android 登录空密码自动走该端点）。
- **共享密钥门禁**：配置 `auth_dev_shared_secret` / `QIMENG_AUTH_DEV_SHARED_SECRET` 时校验 `X-Qimeng-Dev-Secret`（`subtle.ConstantTimeCompare`）；校验顺序严格为 **`dev 关闭 404 → 限速 → 共享密钥 401 → 自动建户`**，未配置时零校验。
- **用户拍板例外边界**：仓库根 `_server-common.cmd` 默认启用 `QIMENG_AUTH_DEV_MODE=1` + `:8420` LAN 监听，**仅限用户受信家庭内网**；生产、访客网、Docker compose 或远程隧道部署**必须关闭 dev 模式**。

---

<a id="独立-ai-客户端凭据scope-与审计adr-0057-p1p22026-11-08"></a>
## 独立 AI 客户端凭据、scope 与审计（ADR-0057）

- **凭据与隔离**：`ai_clients` 仅存 token SHA-256，明文仅创建/轮换输出一次（不落日志/审计）；服务端先验管理员会话、未命中再验 AI 凭据（统一 401，互不升级），进程缓存 `DefaultCacheTTL = 5s`（刷新失败 fail-closed 401）。`GET/POST/DELETE /api/v1/ai-clients*`（含 `POST /api/v1/ai-clients/clean-retired-scopes`）与 `GET /api/v1/ai-audit` **仅限管理员会话**（AI token 即使含 `admin` scope 亦 403）；本地 CLI `qimeng ai-client create|list|rotate|revoke|clean-retired-scopes` 可用。
- **服务端强制 scope（唯一权威 `server/internal/httpapi/aiclient.go`）**：未映射写请求一律默认 403 `FORBIDDEN_SCOPE`；读兜底 `read`（OBS-3/OBS-4/BL-DIAG-1/BL-DUP-3 起允许 AI `read` scope 只读访问已脱敏的 `GET /api/v1/client-logs`、`GET /api/v1/diagnostics/bundles*`、`GET /api/v1/system/logs`、零宿主机路径的 `GET /api/v1/system/diagnostics`（含 `localIngestReady`/`localIngestRootCount` 不回显路径）与 `GET /api/v1/duplicates/ignores`；`POST /api/v1/client-logs`、`POST /api/v1/diagnostics/bundles`、`POST/DELETE /api/v1/duplicates/ignores`、`/metrics`、`/api/v1/config`、`/api/v1/system/status`、`/api/v1/ai-clients*`、`/api/v1/ai-audit` 仍严格仅限管理员会话）；高危动作 `author.destructive`（合并/删作者）与 `asset.delete`（删资产/永久删回收站）须显式单独授予，常规写分域为 `research`/`author.write`/`asset.author.write`/`asset.write`/`asset.upload`/`tag.write`/`source.write`/`library.write`/`media.organize`/`trash.restore`/`backup.export`。
- **已退役 scope 兼容与存量清理（Phase 1 `D-01` / Phase 5 `D-02` / OBS-5）**：`device.apply`、`backup.restore` 与 `maintenance.{read,write,execute}` 均已移出签发白名单（新建 400）；加载存量 `ai_clients` 时平滑剥离并记 `Warn`，不阻断同凭据其余有效 scope；剥离后无有效 scope 则拒绝鉴权；混入未知 scope 仍 fail-closed 拒绝。运维可通过本机 CLI `qimeng ai-client clean-retired-scopes` 或仅管理员会话的 `POST /api/v1/ai-clients/clean-retired-scopes`（均默认 `dryRun=true`）幂等剥离存量退役 scope 并刷新缓存；仅含退役 scope 的客户端仅在显式 `revokeRetiredOnly=true` 且非 `dryRun` 时撤销，绝不删除任何客户端行。
- **限流与审计**：单实例令牌桶默认 600 次/分、突发 120（`QIMENG_AI_RATE_LIMIT_*`，0 关闭，429 + `Retry-After`）；所有 AI 写请求（含 403）只增写入 `ai_audit`（不记请求/响应体，管理员不写）。已知缺口：无 Web 管理 UI、无动作级确认 token、无多实例共享限流、`ai_audit` 无自动裁剪。

### AI 本地执行根、`fileRef`/`artifactRef` 与可信恢复

- **读写根分离**：AI 工具层在受信执行端直接操作未入库文件，严格隔离 `QIMENG_AI_READ_ROOTS`、`QIMENG_AI_WRITE_ROOTS`、`QIMENG_AI_STORAGES`（仅读授权；写还须入写根）与包内忽略工作根；拒绝 `..`、根下符号链接/junction/reparse 与仓库源码树；复制/哈希前后复核 TOCTOU（`media.transfer` 拒同文件/硬链接 `SOURCE_TARGET_SAME`，原子临时文件发布）。已入库资产写操作严禁本地直改，必须走 Go `/api/v1`。
- **`fileRef` 与 `artifactRef`**：`fileRef` 自描述编码 `storageId + 相对路径 + size + mtime`（变更报 `FILE_REF_STALE`，不暴露物理绝对路径）；`artifactRef` 经本机状态根 HMAC/TTL（24h）绑定实例+凭据+版本+文件 SHA-256，读取复核且不扩大写/执行权限。
- **权限、预算与可信恢复**：`QIMENG_AI_READONLY` / `QIMENG_AI_GRANTED_PERMISSIONS`（默认仅 `read`）与可选任务授权文件在调用前强制校验；`confirm=true` 与计划指纹不等于用户授权。副作用执行前落未决预留，中断后由可信执行端 CLI `admin task reconcile` 只发 GET 回读核销（证据不足保持 `uncertain` 阻断写入）；`package.py` 分发包不携带数据库、真实媒体、凭据或绝对路径；标签维持明文（ADR-0052 取消标签加密）。

---

## 文件访问与跨卷恢复一致性（ADR-0039 / D-10）

- **路径与 `os.Root` 锚定**：`PathWithinRoot` 校验词法根内并逐段 `Lstat`/`Readlink` 拒符号链接与 Windows junction；原件读取用 `os.OpenInRoot`，直传/落位/库内移动/建目录/回收站/恢复等全部用 `os.Root`（跨根操作用源/目标**双 `os.Root` 句柄** `MoveFileBetweenRoots`/`CopyFileVerifiedBetweenRoots`）；库根自身或其祖先为链接时拒绝注册。
- **移动、回滚与 Windows 大小写改名**：`mediawrite` 在库锁内复核身份/路径并用 `filing.RenameInRoot`（`Lstat` 拒既有目标含悬空链接再 `Rename`）；同目录且 `os.SameFile` 确认为同一物理文件时，Windows 仅大小写改名走可恢复两步临时名（`source -> .qimeng-case-rename-<uuid>.tmp -> target`，失败自动回滚）；SQL 失败且原路径被外部占用时双保留并报脱敏 500。
- **崩溃恢复意图（`file_intents`，零双状态源）**：仅记录进行中物理操作（`upload_publish`/`move`/`replace`/`ingest_local`），成功提交同事务 `DELETE`（常态为空表），启动前经 `mediawrite.RecoverFileIntents` 幂等收敛残留态（越界/链接拦截跳过不误删）；与已完成 7 天回执 `upload_receipts` 及回收站 `TrashMeta.RestorePath` 职责分离。
- **扫描、监听与回收站安全**：扫描部分失败保留本轮破坏性差集，视频探测置库锁外；监听递归跳过链接/系统/数据目录，结构事件合并整库对账防先删旧身份；回收站位于 `/data/trash/` 与库隔离，恢复先写 `restore_*` 意图再搬回、成功后删 meta，后台按 `trash.retention_days`（默认 30 天，<1 永不过期）巡检清除并联动清缩略图。
- **跨卷与已知边界**：跨卷移动复制采用 `O_EXCL` 独占建目标、失败保留源与既有目标；Go `Lstat→Rename`、跨根快路径与 `ffmpeg` 路径输入在外部恶意换链/跨进程并发创建与真实掉电场景仍存在 TOCTOU 已知边界（`MoveFile` 4 处 `golangci-lint G703` 跨函数污点误报仅局部注释放行，不关规则、不豁免 `depguard`）。真实双挂载点部署须用隔离合成文件做跨卷/空间不足端到端验收。

---

## 媒体库注册（allowed_library_roots）

`allowed_library_roots` / `QIMENG_ALLOWED_LIBRARY_ROOTS` 为空默认不限制；非空时 `POST /api/v1/libraries` 强制 `rootPath` 落在白名单前缀内（大小写不敏感、白名单外不探测文件系统防存在性侧信道），仅约束新注册。NAS/Docker 部署务必收敛至已挂载媒体卷。

<a id="本机直接入库ingest-local2026-11-28"></a>
## 本机直接入库（ingest-local）

- 源必须落在服务端独立配置的 `ingest_local.read_roots` / `QIMENG_INGEST_LOCAL_ROOTS`（空=默认 403 关闭，不读 AI 进程环境），复用 `PathWithinRoot` 与库根内 `os.Root` 建目录；继承 Bearer / AI scope 鉴权。
- 三硬约束：① 源/目标均在授权根内；② 绝不静默覆盖（同内容 `already_present`、不同内容 409）；③ 不删库内资产。`move=true` 仅在扩展名+魔数、容器完整性校验、跨分区 SHA-256 复核与建索引全部成功后删源（删源失败报 `sourceKept=true`）。
- **防写入中抢跑与容器完整性硬门禁（`filing/completeness.go` + `mediawrite`）**：拒绝常见未完成下载临时后缀（`.part`/`.tmp`/`.crdownload`/`.tdl`/`.downloading`/`.aria2`/`.partial`）；近 2s 内修改的源文件延迟 250ms 复核 `Lstat` 并在复制/rename 落位后核对大小，变化即回滚暂存并返回 `409 SOURCE_BUSY`；本机入库、直传、分片完成与无损替换均在落盘/转正前执行纯 Go 容器完整性校验（MP4/MOV 顶层 box 零越界且含 `moov`、AVIF 含 `meta`/零越界、WebP/AVI RIFF 长度、PNG `IEND`、JPEG `FF D9`、GIF `0x3B`、MKV/WebM EBML 头），本机入库与上传/替换视频另由生产装配的 `ffprobe`（带 `-protocol_whitelist file`、单次 15s 超时 + 超时短退避 250ms 重试 1 次，缺失则降级）校验有效音视频流与正时长；容器截断拒收 `422 INCOMPLETE_MEDIA`，而探测超时独立返回可重试 `503 VIDEO_PROBE_TIMEOUT`（不再误导删除或重新下载）。

---

## 上传安全与客户端归档

- **四道校验、完整性硬门禁与分片分布（ADR-0028）**：扩展名白名单（`jpg/jpeg/png/gif/webp/avif`、`mp4/mkv/webm/mov/m4v/avi`）+ 文件头魔数嗅探 + 声明大小/卷余量（直传每 8 MiB 复核）与暂存预算（配置见 [server/README](../server/README.md#上传与存储预算)，单文件业务上限已退役）+ 文件名清洗（显式改名另拒坏 UTF-8/`U+FFFD`）+ 落盘前纯 Go 容器完整性校验（截断/空件返 `422 INCOMPLETE_MEDIA`）。分片创建做前置三道 + `upload.autoAccept` 门禁，分片落 `DataDir/uploads-tmp/*.part`（24h 过期清扫，绝不入库面），`complete` 做整文件魔数与容器完整性终检（失败保留可重试，同卷优先硬链接，7 天完成凭据不级联删除防复活）。上传挂靠参数已退役（ADR-0024），作者编辑全部由服务端构造 TXT 行防注入。
- **`ffmpeg/ffprobe` 协议白名单**：缩略图/抽帧/探测统一带 `-protocol_whitelist file`，阻断恶意媒体经 HLS/concat 触发 SSRF 或读本机文件。
- **Android 持久上传与归档释放**：入队固化目标 `baseUrl`（关重定向，切服拒发未发请求）；归档库目录须为归档根真实直接子目录，同卷无覆盖 `File.renameTo`、跨卷 `.part` 受控复制（禁用会抛 `SecurityException` 的 `Files.getFileStore` 与自动删源的 `Files.move`，ADR-0038）；仅传向非回环服务端且收到有效资产确认后，经逐段拒链接 + `size/mtime` 复核方删除手机归档副本（变化/失败保留不重传，不宣称原子 compare-delete）；本地时间校正边界见 [server/README](../server/README.md#本地上传时间校正)。

## 同指纹重复合并与原件无损替换安全边界

- **权限**：`GET /api/v1/duplicates*`（含 `GET /api/v1/duplicates/ignores`）放行 AI `read` scope；`POST /api/v1/duplicates/merge` 与 `POST/DELETE /api/v1/duplicates/ignores` **仅限管理员会话**（AI token 403）；`POST /api/v1/assets/{assetId}/replace` 放行管理员会话与 `asset.upload` scope。
- **隔离与回收站**：合并强制同 `library.kind`（跨 `normal`/`cos` 拒 `409 CROSS_LIBRARY_KIND_MERGE_FORBIDDEN`）且非空 `content_sha256` 一致，写不可篡改 `asset_merges`（含幂等键）；副本与被替换旧原件均经双 `os.Root` 入回收站，无任何自动静默删重；外挂字幕仅操作镜像字幕根普通文件、跳链接、不覆盖冲突。

## 本机同步通道（ADR-0030，Phase 1 已退役）

原 `QIMENG_LOCAL_SYNC_*`、`/api/v1/local-sync/*` 与 `localsync`/`syncchannel` 包已于 Phase 1 `P1-2` 整体移除，对应攻击面归零；历史行 `origin='local-sync'` 仅保留只读展示。

---

## Host 校验、桌面壳与局域网发现

- **Host 校验（DNS rebinding 防御）**：最外层中间件默认只放行 IPv4/IPv6 字面量、`localhost` 与空 Host（HTTP/1.0），其余 403 `INVALID_PARAM`；域名访问（如 Tailscale MagicDNS）须显式加入 `trusted_hosts` / `QIMENG_TRUSTED_HOSTS`（`host_check_test.go` 锁定伪 IP 域名拒绝）。
- **桌面壳探活、临时地址参数与 origin 守卫（P3-4 / BL-PORT-1）**：设置窗锁定 CSP `connect-src ipc: http://ipc.localhost` 且服务端零 CORS；保存前 Rust 侧匿名探活 `/api/v1/instance`（5s/禁重定向/64 KiB/校验 `instanceId`），失败不覆盖配置；主窗支持可选命令行 `--server-url <url>` 仅作本次会话临时地址（经同款 `normalize_server_url` 校验且绝不覆写 `server.json`，非法值忽略回退）；主窗与受管子窗均按完整 origin `(scheme, host, port_or_known_default)` 守卫，切服关闭全部旧服子窗。
- **局域网发现（UDP 18421）与 PC 端口自动回退（BL-PORT-1）**：仅通配 IPv4 监听时开放，96 字节定长请求、小包单播回应、仅私网/链路本地/回环来源、限速 20 次/秒、无状态表增长、不含任何业务/路径/凭据数据；回包未经认证，**仅作登录页候选，严禁用于已登录会话切服**（详见 [server/README](../server/README.md#局域网发现)）。`QIMENG_PORT_AUTO_FALLBACK` 默认关闭（仅 PC 启动脚本开启），回退时绑定 OS 空闲端口并把真实绑定端口接入局域网发现；`<DataDir>/runtime-endpoint.json` 经 `os.Root` 原子以 `0600` 写入并在退出时按 PID 属主清理，仅含本机端口/PID 元信息，不含任何凭据或路径隐私；AI 工具层通过可选 `QIMENG_RUNTIME_ENDPOINT_FILE`（配合 `QIMENG_API_BASE` 未设或 `auto`）读取该文件时仅接受普通文件（拒符号链接/reparse point、校验 dev/ino、≤`16 KiB`），仅放行纯 `http` 回环地址（`localhost` / 回环 IP，拒 IPv4-mapped IPv6 与 zone ID），校验失败 fail-closed 且报错仅含变量名不泄路径或文件内容；无 `QIMENG_AI_TASK_ID` 的纯内存会话预算在端点文件暂不可用（如停服期间）时放行 MCP `tools/list` 与离线工具，而持久化账本、授权核验与网络请求仍严格 fail-closed，`renew` 按需重读最新端点防重启端口漂移。

---

## 备份快照与作者总表镜像

- **数据库热备快照与文件权限**：SQLite 主库及已存在的 `-wal`/`-shm` 伴生文件（`store.Open`）、热备快照本体与 `.sha256` sidecar（`VACUUM INTO` 转正前）、离线恢复落盘库与 `pre-restore` 保护备份（`restore-snapshot`）均收紧至 `0600`，`DataDir/backups/` 目录在创建及每次快照时收紧至 `0700`（不支持 POSIX 权限的挂载卷或 Windows 仅记 Warn 降级不阻断；未来 NAS 实机挂载权限待复验）。快照含 argon2id 口令哈希与全库数据（高密级，放 `DataDir/backups/`，异地传输自行加密）；`/api/v1/backups*` 需 Bearer、文件名严格匹配 `^qimeng-\d{8}-\d{6}\.db$` 并经 `os.Root` 锚定；`DELETE` 直接物理删快照；扫描自噬防线自动排除 DataDir；在线无恢复端点，离线恢复见 [RESTORE](RESTORE.md#新环境恢复步骤)。SQLite 默认 `WAL/FULL`（ADR-0048）优先保已提交行为数据，但仍不替代独立副本。
- **作者总表镜像（ADR-0023，唯一例外写点）**：`PUT /api/v1/authors/mirror` 需 Bearer 且仅接受绝对路径（默认空=关闭）；**配置后服务端具备向该路径原子覆写 UTF-8 文本的能力（高权限原语）**，路径须仅指向本机 TXT 文件、严禁指向脚本/配置/`authorized_keys`；单向尽力而为（失败记 Warn 不回滚业务）。
- **Web 浏览器本地维护目录**：仅操作当前 origin 明确授权的 `DirectoryHandle`（IndexedDB 事务 complete 确认），上传归档副本同名拒覆盖；原手机内嵌两代维护目录与跨端 `qimeng_backup.json` 已于 Phase 1 退役。

---

## 作者公开资料出站访问

- **强出站防 SSRF**：主页/证据/头像仅允许无 `userinfo`/`fragment` 的标准 443 端口 `https://` URL，禁环境代理与重定向，每次先解析并校验全部 IP 为公网单播（拒私网/回环/链路本地/保留段）再直拨已验 IP（TLS 验原域名）。单次限流：网页/RSS ≤ 1 MiB、头像 ≤ 2 MiB、15s 超时、共享最多 2 并发、维护每作者 ≥ 24h 间隔；HTML 用官方 `golang.org/x/net/html` tokenizer 不执行脚本，RSS 最多 30 条禁外部实体。
- **离线头像与 X 档案**：`PUT /api/v1/authors/{authorId}/profile/avatar`（3 MiB JSON 体、AI 需 `author.write`）校验 Base64 ≤ 2 MiB 与 PNG/JPEG/GIF/WebP 魔数及 `expectedAvatarUrl`/`expectedRevision`，写入后 `GET /profile/avatar` 优先读缓存不拨公网、换源/清空同步清缓存（普通 `GET /profile` 不含图片正文；历史 v2 规则见 [迁移专题](domain/migration.md#作者公开档案)）。`xProfile` 原文 ≤ 1000 字符、译文 ≤ 2000 字符，校验非帖/搜索路径；一次性导入脚本 `tools/import_creator_profiles.py` 默认 dry-run，不覆写人工字段，真实清单仅留本地忽略目录。

---

<a id="研究-provider-网关出站与显式代理边界adr-00532026-11-30"></a>
## 研究 provider 网关出站与显式代理边界（ADR-0053）

- **统一底线**：默认关闭（`research.enabled=false`）；仅允许固定 7 站白名单 `https://` URL（无 `userinfo`）、恒拒重定向、20s 超时、2 MiB 响应硬上限、禁用连接复用、**绝不读取系统环境代理变量**。
- **直连 vs 显式代理**：`research.provider_proxy` 为空时走公网单播 IP 校验（拦截 `198.18.0.0/15` 等保留段）；非空时仅接受 `http/https/socks5/socks5h` 纯权威地址（含显式端口、禁 path/query/fragment），自定义 `DialContext` 严格锁定仅拨配置代理地址，代理不可达直接失败（**fail-closed 绝不静默降级直连**）；潜在 `userinfo` 仅由 env/`*.local` 注入且日志与错误统一脱敏为 `scheme://host:port`。Lens sidecar（`sidecar.go`）完全独立，固定 loopback + Bearer token，不受代理配置影响。

---

## 依赖与供应链

- **工具链与扫描**：Go 最低版本随安全公告补丁升级（当前 1.27.5，覆盖 GO-2026-7037–7052 等安全补丁）；Dependabot 每周提常规与安全升级 PR（不自动合并，须过完整门禁）；`security.yml` 固定扫描工具版本、`high` 起阻断、Actions 固定 40 位提交 SHA 与 `contents: read`（由 `check_docs.py` 强检）。本项目无 PHP 运行链，不适用 PHP-FPM/FastCGI 类风险。
- **Docker 与桌面补丁**：基础镜像 `debian:bookworm-slim` 固定 SHA-256 digest，提供非 root / `cap_drop ALL` 叠加配置（见 `deploy/README.md`）；Linux GTK 链 `glib 0.18` 采用 `desktop/vendor/glib` 官方归档 + 上游 #1343 两行回移植（ADR-0047），由 CI 来源校验与 Linux release 回归验证，不伪造版本或关闭告警。
- **签名密钥与 PC 出包**：Android 云端签名使用 GitHub Encrypted Secret `QIMENG_DEBUG_KEYSTORE_B64`（严禁提交/回显/入 artifact；Secret 名称与公开指纹引用不属泄露）；日常 PC 产物经 `build-pc.yml` 出包并逐文件校验哈希清单。

---

## 仓库卫生（密钥与隐私不入库）

- **零入库红线**：明文口令/令牌/密钥、设备序列号、内网拓扑、含本机用户名的绝对路径、个人媒体/数据库/精确使用统计与审计报告，严禁进入任何受跟踪文件或提交记录；配置走 `QIMENG_*` 或忽略的 `*.local`，测试口令用合成值，Git 身份用 GitHub noreply。
- **本地与云端门禁**：本机设 `core.hooksPath=.githooks`（`pre-commit` 扫 staged + Gitleaks、`pre-push` 扫候选/可达历史/作者元数据，工具方法见 [tools/README](../tools/README.md#隐私与密钥门禁)），命中只报类别与数量；云端 `security.yml(privacy)` + GitHub Secret Scanning / Push Protection 兜底。凭据一旦外传须先撤销轮换再清理。

---

## 安全测试与已知边界

### CI 安全测试清单（全绿才许合并）
1. 无 token 访问业务 API → 401；过期/伪造签名直链 → 403；
2. `../`、绝对路径、URL 编码穿越 → 400 且零文件读写；超大 body / 超限分页 / 非 JSON Content-Type → 413/400/415；
3. 白名单外扩展名或伪造魔数（`.jpg` 实为 `.exe`）→ 400；删除资产进入回收站而非物理消失；
4. AI 凭据：缺 scope / 未映射写 / 访问管理或审计端点 → 403；撤销/过期/轮换旧 token → 401；AI 写落 `ai_audit`、管理员不落；退役 scope 平滑剥离记 Warn、纯退役拒绝、未知 scope fail-closed；按客户端超限 → 429 + `Retry-After`。

### 已知安全边界（风险接受，非遗漏）
- **App 全局明文 HTTP**（`usesCleartextTraffic`）：纯内网直连部署刚需，远程访问走 Tailscale/WireGuard 隧道（红线 8）；陌生 WiFi 空口明文属用户责任边界。
- **App token 明文 DataStore / Web `localStorage`**：Android 已在 `dataExtractionRules`/`fullBackupContent` 排除 `server_config.preferences_pb` 与 `qimeng_events.db*`（防云备份外带）；Web 多会话模型下泄露收敛为单会话可独立 logout 吊销。
- **Termux 历史可选路径**：`deploy/termux/qimeng-start.sh` 绑定回环 `127.0.0.1:18430` 且开启 `dev_mode` 无共享密钥，仅限单机私有调试并尽快设密关 dev。
- **SPA 静态目录兜底与运行时资源边界**：相对 `web.static_dir` 按工作目录 → 可执行目录兜底（仍受 `os.Root` 约束）；缩略图 256 预算/单飞、推荐 `min(2, GOMAXPROCS)` / 32 流上限、连接池上限与 `safego` 兜底详规见对应领域专题与 `server/README.md`；IndexedDB 事务等待 `complete`，浏览器清理存储仍属平台边界。
