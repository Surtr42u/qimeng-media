# 维护与验证工具

测试/门禁只处理源码、文档或隔离合成数据，不访问8420真库。以下命令是工具用法；执行位置以 [AI_README_FIRST「验证与交付」](../AI_README_FIRST.md#验证与交付) 为准：自动构建/单测/基准走云端，本地允许文档静态检查和只读隐私扫描/hook。电脑隔离后端产物运行验证与历史只读运维的授权/证据见[HANDOVER](../docs/HANDOVER.md)，不通过API向真库写测试数据。

## AI 工具平台任务卡与可执行 recipe

2026-12-06 工具包 **`3.0.0`** / 契约 **`4.0.0`** / 规则 **`2026-12-06.1`**（Phase 5 两层漏斗大瘦身 `P5-4`）：彻底移除已退役的 `maintenance.*` 工具与 `maintenance.execute` 权限（`D-02`），将 56 工具收口为 **19 个高内聚工具**（4 领域：`system`/`media`/`author`/`research`，6 配方，详见 [ai_maintenance/README.md](ai_maintenance/README.md)）；引入 **11 场景隔离 `guide(scene)`** 两层漏斗（每张 ≤2,048B UTF-8）、普通写一步直执行 + `dryRun`（三项高危操作强制 `confirm=true`）、原生自包含 `twitter.archive`（`status/fetch/review/reject/push` 经 Go `ingest-local/batch` 仅入电脑 COS 库，零 ADB）、`author.avatar.update` 离线头像缓存写入（§21.4）与 `env_paths.py` 脱敏 `QIMENG_*` 环境变量抽象。

2026-11-30 工具包 2.0.0/契约 3.0.0/规则 2026-11-30.1（Phase 1 瘦身 `P1-4`）：破坏性移除已退役的 `backup.export`、`device.apply.{prepare,submit,status}`、`device.info/push/pull`、`device.sync` 配方与 `android-embedded` 运行目标（历史基线，已由 Phase 5 `3.0.0/4.0.0/2026-12-06.1` 收口替代）。

2026-11-28 工具包1.8.1/契约2.2.0/规则2026-11-28.2：新增本机直接入库
`asset.ingest.local.prepare` → `asset.ingest.local`（媒体库与源文件同机/同分区时
直接移动入库并建索引，替代本地大文件的 HTTP 流式上传；源须在 `QIMENG_AI_STORAGES`
根内且不在库根内，单次 ≤50 文件/64GiB；`already_present` 幂等、逐 assetId 回读、
不同内容 409 不覆盖）。复用 `asset.upload` 权限，不新增权限门；手机/外网/跨设备继续
走 `asset.upload`。审查修复（1.8.1）：单请求超时按 60s+60s/GiB（封顶 600s）放大、
所有失败附 `details.completed`、401/403 等确定未写入不进未决、move 后源未删报
`SOURCE_NOT_REMOVED`、already_present 本地复算 sha256 不符报 `CONTENT_MISMATCH`。
边界见[工具说明「本机直接入库」](ai_maintenance/README.md#本机直接入库assetingestlocal2026-11-28)。

2026-11-15 工具包1.7.1/契约2.1.0/规则2026-11-22.1：在默认只读、稳定MCP清单与
可选按需发布、作者正式检索分页、有界展示/续读/planRef、可信任务授权与调用/时间/
无进展预算之上，新增纯素材作品研究 `research.work`、受控研究产物 `artifactRef`
（抽帧/证据可跨工具接续）、可信端未决写入核销/预算续期（`admin task`）与可移植
分发（`package.py`）。用简短任务取相关上下文，不需要先读源码或整包规则；原规则
摘录超长还可从原始规则单节分页续读。配置与兼容边界集中见
[工具说明](ai_maintenance/README.md#配置)，分发见
[AI 工具平台分发与接入](../docs/AI_PLATFORM_DISTRIBUTION.md)，实际云端/独立模型/
隔离交互结果见 HANDOVER；真实内容仅在用户授权的副本上验证，不写原库。

2026-11-12 新增正式入库配方 `media.ingest`（`asset.upload.prepare` → gate → `asset.upload`），输入包含持久化 operationId；直接上传已入库，`library.scan` 只用于已投放文件的异步扫描。图片/视频编号政策与计划校验同源。`test_ai_go_mcp_integration.py` 由云端显式提供同 revision 的 Go 二进制，创建隔离目录/受限凭据，经真正 stdio MCP 验证上传、回读、权限、租约及配方恢复；未配置二进制时跳过，不回退现装服务。调用结果及模型手动实调边界见 [HANDOVER](../docs/HANDOVER.md)，详细契约见 [工具 README](ai_maintenance/README.md)。

外部 AI 的默认入口不是完整规则包，而是精简任务卡：`qai task author.discover` / `qai task media.batch`。任务卡给出输入、步骤、工具/原语、人工门禁、产物与执行命令；执行 `qai run <recipe>` 时只读步骤先跑，遇到 gate 停下，人工核对产物后同一 `--state-dir` 带 `--yes` 通过下一个门禁（多门禁需逐级确认）。每步产物写入运行目录（JSON + sha256），模型只拿有界摘要。

内置配方（6 个）：未知作者 `author.discover`、纯素材只读研究 `work.research`、已有作者 `author.profile`、常规媒体入库 `media.ingest`、COS 套图目录快路径 `pack.ingest`（`asset.ingest` 传 `folder` 直接展开）、已入库批量补号整理 `media.batch`。外部 AI 优先调用 `guide(scene)` 按场景加载 ≤2KB 清单；原生 `twitter.archive` 已内置于 `tools/ai_maintenance/`，不依赖外部 `tools/twitter_skill/` 目录，所有本机目录与凭据仅通过 `QIMENG_*` / `SHIGUANG_BOT_ROOT` 环境变量配置。详见 [AI 工具平台 README](ai_maintenance/README.md) 与 [统一任务书](../docs/AI_PLATFORM_TASKBOOK.md)。

2026-11-15 工作流修正：组图页码固定半角圆括号 `(1)`–`(n)`；作品编号优先补最小空号（prepare/validate 同步），无空号才取最大 +1。`media.scan` 对本地批次根生成全量 `contactSheets`，库根仍只给重复组。recipe 权限按输入条件过滤；`TASK_BUDGET_EXHAUSTED` details 含 `seconds/maxSeconds/reason`。上传/转移不自动关联作者，normal 库需 `asset.authors.prepare → apply`。

2026-11-16 工作流补充：`media.ingest` 的 `fileName` 必须是已确定的库命名 `{出处}  {角色} {作品编号}.ext`（组图页再加 ` ({页码})`），不得沿用源文件原名；未识别作者的作品必须关联库内既有常规作者 `其他搁置`，不得留空。详见 [工具 README](ai_maintenance/README.md) 与[作者规则](../docs/domain/authors.md)。

## 虚拟UI预览

UI虚拟数据与独立预览服务器固定维护在[ui-preview](ui-preview/README.md)，与真实库完全隔离；夹具可供人工预览和Web浏览器回归共同复用。云端产物、当前候选清单和截图固定放忽略的`build/ui-preview.local/`，不再为每次视觉调整复制一套测试数据。

“浏览回顾”演示通过内存API返回固定合成报告，供Web摘要→详情、窗口切换、零记录/无比较与失败重试回归；夹具不复制生产统计公式，不代表真实数据或视频解码验证。

## 历史数据只读对账

Python 3.13 标准库工具 `audit_library.py` 检查 SQLite quick_check/外键、全部登记资产的路径安全/普通文件/大小、事件便携身份和事件→日统计的一致性，并计数上传暂存文件。通过 `mode=ro`、`query_only=ON` 和 deferred 读事务读取包含已提交 WAL 的同一快照，在文件属性检查前关闭数据库连接；不修复数据、不重扫入库、不启动界面，也不读取或解码媒体内容。请在用户上传/移动完成后执行；在线文件属性与数据库不是跨介质原子快照，变化时需等待操作完成后复核。统计日界使用执行机本地时区，必须与服务端一致。

```powershell
python -X utf8 tools/audit_library.py --db <数据目录>/qimeng.db
python -X utf8 tools/audit_library.py --db <数据目录>/qimeng.db --backup <备份目录>/qimeng_backup.json
```

可选备份仅支持便携 v2，逐条核对媒体唯一映射/大小/类型、事件身份与原字段、作者/标签及关联、收藏/关注、时间轴、最后点赞日、TXT 全文和显式携带的推荐偏好。目标增量事件允许存在并单独计数；可变数据差异仅提示复核，不自动判定丢失。v2 的旧聚合兼容段不重复回放/比较；不声称逐字段审计全部溯源、设备配置或点赞历史（旧段只保留最后一天）。无备份明确标记未比对，旧 v1/非法或不可读输入以 incomplete 退出，不能冒充通过。

输出 JSON 只有计数和问题类别/序号，不含媒体名、作者名、路径或事件正文；重定向报告须放被忽略的 `build/*.local/`，禁止提交个人备份/报告。退出码 0=检查范围内一致，1=发现差异，2=输入/数据库不可读或不支持。上传暂存非空可能仍在传输，单独报告而非直接判损坏。快速属性校验不检测同大小内容修改、不证明手机队列已排空，也不覆盖媒体目录中尚未登记的文件。需要原件字节一致性时另做用户授权的源/目标哈希对比。

`test_audit_library.py` 仅在云端用临时合成库/文件验证不写库、WAL 可见、统计/外键/缺失关联/身份冲突检测和路径拒绝；文档 workflow 在 Linux 和 Windows 执行相关测试，随后执行文档门禁。真实数据只读运行是运维对账，不代替合成测试。

## 作者公开档案受控填充

公开身份研究、平台来源、判定口径、头像核验与跨 AI 证据交接见[作者资料研究指南](AUTHOR_RESEARCH.md)；识图优先序、作品归属证据分级与低 token 抓取约定见[识图与作品归属核实](IMAGE_RESEARCH.md)。通用方法随仓库维护，真实作者名单、查询缓存和待复核交接包保留在忽略的本地 audit 目录。

`import_creator_profiles.py`仅通过正式API填充研究报告中的公开档案，不读取媒体、数据库或凭据文件。输入是忽略目录中的JSON报告；默认离线dry-run，只输出候选/跳过数量，不输出作者名、链接或令牌：

```powershell
python -X utf8 tools/import_creator_profiles.py audit/authors-public-research.local
```

实际写入须显式`--apply`及`--base-url`（或`QIMENG_BASE_URL`），Bearer仅从`QIMENG_API_TOKEN`环境读取。客户端禁环境代理与HTTP重定向，单请求20秒、响应最多2MiB。执行前先GET作者列表，将本批所有候选的内部ID、原名与普通/COS类型逐项核对；任一不匹配整轮零写入。逐条GET档案，存在人工资料/待审候选则跳过；空资料（含删除重建后的非0版本）使用GET返回的当前revision提交，409单独计数，失败不中断后续项，不覆盖既有TXT来源或身份。输出仅计数与固定错误类别，不回显上游错误正文。部分成功不是全量完成，冲突/失败使退出码为1，输入或目标预检失败为2。

只有已搜索、存在安全HTTPS平台链接和证据的候选可填充；未解决条目不猜测。研究子代理标记verified仍按candidate写入。主代理逐项复核后可提供`--reviewed-ids <忽略的JSON名单>`（字符串ID数组）才写verified；只有额外显式`--enable-auto-refresh`才为这些已复核条目开启资料维护。默认autoRefresh/trackUpdates均关闭，不导入自动动态订阅；缺少平台或证据的条目即使在审核名单中也不生成资料。实际apply必须处于用户当前真实资料维护授权范围，并由主代理复核报告与目标部署后执行，不能把示例数据写入8420。

`test_import_creator_profiles.py`使用合成报告与API替身，验证错库预检、COS隔离、人工字段保留、审核状态、dry-run无网络及重定向/错误脱敏；随文档workflow在云端运行。

## 隐私与密钥门禁

`check_privacy.py` 用标准库补充私人文件路径/个人邮箱/设备标识/实际库汇总和 Git 作者元数据检查（外挂字幕随包字体按**精确文件名**放行，来源/许可/SHA-256 登记在 `docs/FONTS.md`，不放行整个目录）；密钥规则复用 [Gitleaks](https://github.com/gitleaks/gitleaks) **8.30.1** 默认规则，`.gitleaks.toml` 只对 auth 测试的一条明确合成 token 作精确放行，不豁免测试目录。扫描器云端下载经过固定 SHA-256 核对，不引入应用运行时依赖。

AI 负责本机安装预编译扫描器，配置 `git config privacy.gitleaksPath <扫描器路径>`（或 `QIMENG_GITLEAKS`），再设置 `git config core.hooksPath .githooks`。本机额外标识放忽略的 `.privacy-policy.local.json` 的 `privateIdentifiers` 字符串数组，只在本机读取，不写规则源码/测试/文档。重新检出后须重新启用 Git 本地 hooks 配置；CI 同时兜底，但云端检查发生在推送之后，不能代替本地拦截。

Windows 的 Git hook 子进程若不能正确定位 Python 标准库，AI 在 Git 本地配置设置 `privacy.pythonHome` 为已安装 Python 根目录；hook 只在自身子进程导出 `PYTHONHOME`，不修改系统环境。该个人路径不进入被跟踪文件。

- `--mode staged --gitleaks`：提交前读取 index 中将被提交的真实内容，防止工作区改回安全文本掩盖 staged 泄露；即使强制加入忽略文件，也按路径/载荷拒绝。
- `--mode worktree`：核对 tracked + 未忽略的新文件和当前 Git 身份，只读，不遍历被忽略的数据目录；媒体按路径清单处理，不打开/解码。
- `--mode history --gitleaks`：推送前核对全部本地可达文本历史和作者/提交者邮箱；Gitleaks 输出全量遮罩，程序不转发匹配原文，临时报告只在本机临时目录并自动清理。

退出码 0=所检规则通过，1=拦截，2=未完成；缺少固定版本扫描器或读取失败不能通过。`.githooks` 是可绕过的本地预防，不能保证所有可能的敏感文本都被识别；用户原件和运行配置继续依赖不入库纪律。`test_check_privacy.py` 只在云端用合成 Git 仓库验证强制加入拦截、staged/工作区差异与历史作者信息，不运行本机回归。

签名用 debug keystore 也属于私钥，不作文件名例外；SQLite 旁文件/改名数据库、日志和私人 JSON 改扩展名同样拦截。媒体只检查路径清单：现有应用图标/公开静态素材目录及已登记图标路径允许，其余媒体路径默认拦截，不读取画面。新增公开素材须按用户授权复核来源与用途后调整路径名单，不能把私人媒体复制进公开素材目录规避检查。

## 文档门禁

文档交付在仓库根执行 `python -X utf8 tools/check_docs.py`。仅修改检查工具实现或相关行为时，按云端自动测试约定运行适用自测（全套命令为 `python -m unittest discover -s tools -p 'test_*.py'`）；普通文档修改不要求运行工具单测。无需安装 Python 运行时依赖。

检查本地内联 Markdown 链接/章节、ADR 唯一编号和索引、AGENTS 路径、近期 CHANGELOG 上限、外部 Actions 完整 SHA 与顶层只读权限基线；后两项是文本规则，不替代 YAML/actionlint 或 GitHub 执行。支持本仓现用语法，不解析所有 Markdown 扩展；不证明正文语义准确。

PR CI 额外运行 `python tools/check_docs.py --base <base-sha> --event-path <event-json>`：按代码目录提示相关专题；没有更新专题时要求 PR 正文提供“文档影响：无；原因：具体依据”。只更新 CHANGELOG 不通过相关专题检查，内部重构不强制伪造文档变化。目录映射集中在工具的 IMPACT_RULES，调整文档职责时同步它和协作规范。

本地不指定 --base 只做静态检查；base 模式比较已提交的 base..HEAD，不包含工作区未提交改动。CI 使用 pull_request 事件、只读权限，不执行 pull_request_target、不写评论或外部消息。项目语义与验证边界仍须按 AI_README_FIRST 复核。

## 协议检查工具来源

Redocly CLI 固定为 Makefile 的 `REDOCLY_VERSION`（2.71.0）；CI、sdk-validate、lint 共用该值。CI 直接调用 `make openapi-lint`，保留 error 阻断和 warning 级别；完整输出留日志，下载/校验失败不会被过滤掉。版本由 npm 官方包元数据核对，Node 24 满足其 engines；使用方式见 [官方说明](https://redocly.com/docs/cli/installation)。生成器版本与 SDK 锁不随此项改变。其余主动下载工具继续固定版本/摘要，npm 工具走对应锁文件；runner 的 Node/JDK/系统软件是平台工具链来源，不把它们误作未锁的项目运行时包。

Go 合成基准分开输出完整 ID 出口、seed 准备/每 seed 排序/整轮、实际 LoadPage 冷首屏与命中续页、扫描 SQL 快照装载和纯索引构建；分配是每次累计 B/op，不是 RSS。相同运行中的旧 Item 出口与新 ID 出口、逐 seed 准备与复用准备可直接对照；跨 SHA/历史硬件的数据不得据此推算同环境端点加速比例。

## 其他可靠性门禁

服务端CI的FFmpeg依赖准备有独立下载预算，失败仍阻断后续完整静态/race/构建检查；真实ffmpeg/ffprobe验证与仅云端生效的下载策略见[服务端构建身份](../server/README.md#构建身份)。不把依赖下载成功当作代码门禁通过，也不修改日常服务器的软件源。

Web CI 在 build/Vitest 后运行锁定 Playwright 的 Chromium 交互回归；静态预览只监听隔离回环端口，测试拦截全部 API 为合成响应，不连接 8420 或真实数据。失败上传 trace/截图到短期 artifact，定位信息与场景见 [Web 入口](../web/README.md#开发依赖安全)。此项是实际浏览器验证，Android/原生窗口/设备验收仍单独记录；不降低现有检查。

`test_windows_launcher.ps1` 只允许在 GitHub Actions 的 Windows runner 执行：把真实无头启动脚本复制到临时目录，编译无数据库的合成 HTTP 程序，检查冷启动就绪且控制台保持、重复调用显示 RUNNING 并只保留一个后端。运行前拒绝已占用端口，结束时仅清理本轮合成程序与启动器进程树；CI 的 Windows 文件操作 job 同批执行。不在开发机运行，不访问现用数据，也不把合成回归当本机 `.lnk` 双击验收。

`ensure-listen-port.ps1` 是 Windows 启动前的监听端口预检（**PowerShell 7.1+ `pwsh` 必需**，无 5.1 回退），由根目录 `_server-common.cmd` 在拉起新服务前调用。默认检查 8420；设置 `QIMENG_LISTEN` 时检查其中端口且不修改变量。它识别 `Get-NetTCPConnection` 的已有 IPv4/IPv6 监听、`0.0.0.0` 绑定失败和 `netsh` 保留段；只有确认没有 WSL/Docker/Hyper-V 负载时才临时停止 `winnat`，否则只打印手动命令，绝不结束用户进程。退出码与排查见 [Windows 启动端口预检](../server/README.md#windows-启动端口预检)。`test_ensure_listen_port.ps1` 只用合成 `netsh` 文本验证保留段解析和 `QIMENG_LISTEN` 端口提取，不读取或修改本机保留段、服务或进程，随 Windows CI 用 `pwsh` 运行。

`release_manifest.py` 校验本机服务端 `-version` 与当前 Git/发布版本身份，生成 schema/协议/SDK 锁及产物哈希清单，默认拒绝 dirty 正式交付；`--development` 仅记录工作区验证。`cold_backup.py create/verify/restore` 复用标准库复制/哈希，停写确认后创建副本并只恢复到不存在的目录。执行顺序、安全边界与命令见 [恢复与升级](../docs/RESTORE.md#ai-升级与回退执行清单)，均不自动部署或操作运行库。自测只使用合成临时目录。

`migrate_backup_layout.py --root <维护根>` 只读核对旧三代维护目录，并仅在显式 `--apply` 时复制生成「当前/上次」两代布局（当前=旧最新，上次=旧「（上次）」；「（上上次）」只列入可清理清单）。默认 `--check` 输出 JSON 核对可读性与 `.sha256`；**绝不删除或移动**旧文件，目标已存在且内容不同时拒绝覆盖，退出码 0=通过（可含警告）/1=阻塞问题或复制失败/2=输入参数错误。迁移步骤、回退路径与旧 flat3 兼容见[作者镜像两代分代目录](../docs/api/authors.md#作者总表镜像的两代分代目录2026-11-07)，测试只用临时合成目录。

`python tools/check_migrations.py` 对 HEAD 检查暂存/工作区的历史 SQL；`--base <sha>` 同时覆盖基线之后提交的改动。PR CI 用 base SHA，master push 用 before SHA，新增 migration 允许，既有 SQL 修改/删除/改名失败；缺失基线报错而非静默跳过。测试仅建立临时合成 Git 仓库。

Go `go test ./internal/architecture` 和 Web `npm test` 的 architecture 测试负责直接依赖边界，口径见 ARCHITECTURE §5.1。执行模型无可靠完整名称/变体时，交付记录如实标记未知，不沿用旧署名。当前维护状态见 [HANDOVER](../docs/HANDOVER.md)。

security.yml固定govulncheck v1.9.0/cargo-audit 0.22.2；后者MSRV 1.88，Cargo扫描job使用Rust 1.90，glib回归job的工具链另见下节。npm audit high起阻断，不用force或统一忽略压下失败。这些检查按当前约定走云端；网络失败不是扫描通过。恢复和真实跨卷命令见[RESTORE](../docs/RESTORE.md)。

Go 安全扫描及各构建工作流的 Go 版本来自 server/go.mod；lint 固定版本源码在该工具链下执行。Dependabot 已按用户最新要求恢复每周升级候选与自动安全升级 PR；每个更新配置（生态 + 目录）最多 1 个常规待处理 PR，不自动合并。机器人或人工发起的依赖更新均需逐项审查并提供具体文档影响说明，不绕过门禁。

## glib 安全补丁验证

`python tools/check_glib_patch.py` 校验官方快照的全部原始文件（含两行已修复源码）及桌面 Cargo 的本地补丁来源，拒绝文件漂移和重新引入注册表 glib；自测与文档工具共用 unittest discover。第三方 README 的 rustdoc 符号链接不按本地路径解析，普通失效链接仍检查。

安全 CI 在 Linux/Rust 1.98.1 下执行上游 `variant_iter::tests` 的 release 优化测试：临时恢复经哈希核实的原始源码确认运行时失败，再恢复固定补丁并运行相同测试；网络/编译失败不算缺陷复现。快照许可、锁文件及整件退役规则见 [补丁说明](../desktop/vendor/README.md)。


## 候选包门禁回归

`test_release_gate.py`随既有docs云端unittest运行，固定检查APK模板的完整单测/Lint命令、默认success条件和上传先后；受控错误配置覆盖吞退出码、continue-on-error、always上传和提前上传。它是本仓文本契约，不是YAML通用解析器，也不等于Release整包失败注入；交付继续核对同SHA完整检查、签名/内嵌哈希，新增自动审查边界按用户当前授权和[部署入口](../deploy/README.md#android-候选包与发布资格)处理。

Web 云端浏览器检查将合成作者管理场景的窄屏/桌面截图与失败 trace 保存为 `web-browser-evidence` artifact（CI 无论成功失败均尝试上传 `web/test-results/`）。截图仅使用合成 API，不读取真实媒体或凭据；用于界面检查，不替代 Android 实机验证。

推荐标签选择的云端对照基准为`BenchmarkTopTagsSelection`：50/20000个合成标签，旧两次全量排序与固定Top-20候选保持同输出，记录时间和分配；不作为整页延迟或推荐质量证明。

## 局域网发现调试接口

`python -X utf8 tools/discover_lan.py --json`输出`{status, servers}`，退出码0=找到、1=未找到、2=网络/参数错误。重复`--prefer http://192.0.2.8:8420`按顺序优先查最多五个地址，`--broadcast 192.0.2.255`可选指定网卡广播地址（示例为文档测试网段）。默认广播255.255.255.255，多网卡调试可显式指定广播地址。与App/Go共用[发现线协议](../server/README.md#局域网发现)，不登录、不发送token、不请求业务库。优先历史的单播与广播均有界，地址输出是本机隐私，落盘只放忽略的`build/*.local/`；它不证明密码、媒体访问或目标实例身份正确。

[媒体复核与双端整理](MEDIA_RESEARCH_IMPORT.md)说明新目录逐文件清单、Google/Lens留证、命名延续、正式入库、标签同步及作者总表当天增量交付；身份查询继续以[作者研究指南](AUTHOR_RESEARCH.md)为入口。

外部AI接入平台与维护系统的现行执行清单、工具契约、本地维护权限、作者清理与无前台跨端维护见[统一任务书 V2](../docs/AI_PLATFORM_TASKBOOK.md)与[ADR-0056](../docs/adr/0056-独立AI接入平台架构.md)；旧[外部 AI 维护任务书](../docs/AI_MAINTENANCE_TASKBOOK.md)只作历史需求与设计来源。

AI 工具平台（显式工具注册表、规则包、统一 CLI、计划与受控写入、本机直接入库、外部执行器受控领取、research_kit 适配、stdio MCP 适配器）见 [ai_maintenance/README.md](ai_maintenance/README.md)。旧脚本 [import_creator_profiles.py](import_creator_profiles.py) 已转发到统一实现，仅保留兼容入口。研究产物默认写 `ai_maintenance/.work/`（已忽略），不进入源码树。

组图命名（作品编号按作品递增、组内页码独立）的唯一实现是 [ai_maintenance/media_naming.py](ai_maintenance/media_naming.py) 纯规划/校验引擎（计划指纹、并发锁、回读报告；测试 [test_media_naming.py](test_media_naming.py)）；工具层 media.organize.prepare/apply 只做适配、加锁执行与回读，不复制第二套命名算法。

研究用途的 Google Lens/Google 文本搜索 sidecar（loopback + token，仅 PC/NAS，默认不启用，嵌入式/移动端禁用）见 [research_sidecar/README.md](research_sidecar/README.md)。

低 token 识图/作者核实批处理工具包（Lens/Yandex/SauceNAO/FxTwitter/Kemono/ffprobe/dHash/头像/编排）见 [research_kit/README.md](research_kit/README.md)；结果、帧与缓存只放忽略目录，不写媒体库或数据库。

Twitter/X 博主媒体暂存归档、审核入库与反向同步技能包见 [twitter_skill/README.md](twitter_skill/README.md)（入口 [twitter_skill/SKILL.md](twitter_skill/SKILL.md)）；默认先暂存待审、不直改正式库，分发包白名单不包含凭据或私人注册表。
