# 绮梦影库 AI 工具平台（`3.0.0` / 契约 `4.0.0` / 规则包 `2026-12-26.1` / 19 工具）

> 本目录是外部 AI 的**独立工具核心**（仅依赖 Python 3.13 标准库）：`rules.json` 规则源 + 19 个高内聚工具注册表 + 11 场景 `guide(scene)` 两层漏斗 + 统一 CLI / stdio MCP 适配器 + 原生 `twitter.archive` 引擎。
>
> - **权威关联**：协议以 [`api/openapi.yaml`](../../api/openapi.yaml) 为准，架构决策见 [`ADR-0056`](../../docs/adr/0056-独立AI接入平台架构.md) / [`ADR-0057`](../../docs/adr/0057-AI客户端凭据与细粒度权限模型.md)，运维边界见 [`AI_PLATFORM_TASKBOOK.md`](../../docs/AI_PLATFORM_TASKBOOK.md)（含 §19–§21），分发见 [`AI_PLATFORM_DISTRIBUTION.md`](../../docs/AI_PLATFORM_DISTRIBUTION.md)，完整环境变量模板见 [`INSTALL_TEMPLATE.md`](INSTALL_TEMPLATE.md)，纠偏沉淀 SOP 见 [`EVOLUTION_GUIDE.md`](EVOLUTION_GUIDE.md)。
> - **历史参考**：Phase 5 v4 精简重构前的旧工具面（56 工具，早期快照记为 54 工具）与已退役 `maintenance.*` 执行器说明已归档至 [`docs/history/AI_MAINTENANCE_README_PRE_V4.md`](../../docs/history/AI_MAINTENANCE_README_PRE_V4.md)。

## 1. 架构概览与 19 核心工具

Phase 5（`P5-4`）彻底移除已退役的 7 个 `maintenance.*` 工具与强制两段式壳，将工具面收口为 **19 个高内聚工具**（`2026-12-26.1` 补齐图集 13 根层级标签打标纪律并升级 `client.py` 纯标准库 Keep-Alive 连接池，`tools/list` 紧凑体积维持 **`14,667 B / 4,191 tokens`**，距 `4,500 tokens` 硬上限留有 `309 tokens` 余量）。普通写工具**一步直执行**并支持 `dryRun=true`；仅三项高危操作（`asset.trash`、`duplicate.manage(merge)`、`author.upsert(merge)`）强制 `confirm=true`。

| 领域 | 工具（19 个） | 职责摘要 |
|---|---|---|
| `system`（3） | `guide`、`read_ref`、`health.check` | 11 场景隔离作战清单（≤2,048 B UTF-8）、`resultRef`/`artifactRef` 有界续读、`healthz`/`readyz`、本机入库自检（`localIngestReady` + 脱敏 `localIngestWarnings`，默认 `includeEnv=true` 轻量探测 `/api/v1/system/diagnostics` 且失败优雅降级）及可选系统诊断（`includeDiagnostics`）、服务端日志（`includeServerLogs`）、客户端日志（`includeClientLogs`）与自动诊断包只读查阅（`includeDiagnosticBundles`/`diagnosticBundleId`/`trigger`，404/403/5xx 优雅降级；MCP `logLimit` 默认 `50` / 最大 `200`，且 `includeClientLogs=true` 时拒绝 `logLevel="debug"`；CLI/内部兼容别名 `system.diagnose`/`system.logs`/`client.logs`） |
| `media`（11） | `library.manage`、`asset.query`、`asset.detail`、`asset.update`、`asset.ingest`、`asset.organize`、`asset.sequence_gaps`、`asset.trash`、`duplicate.manage`、`files.browse`、`twitter.archive` | 库管理与白名单、**双域层级标签树查询（`library.manage(action='tags', scope='video'|'image', includeHidden=...)` 返回 `depth`/`path`/`childIds`）**、资产查询（含 `cosOnly`/`includeCos`/`tagIds`/`tagMode`/收件箱）、详情与字幕/批量改标签出处角色作者（`asset.update` 支持单件 `assetId` 或批量 `assetIds`/`items` ≤100 并在批内复用库/作者/标签索引；同时支持 `tagIds` 与 `tags` 名或 ID，按资产 `mediaType` 推导 `scope`、跨池 ID 直接拒 `INVALID_INPUT`、`dryRun` 预览新增/复用与预期补齐祖先、`apply` 按 `scope` 创建并回读核验祖先；新建标签需 `tag.write`）、入库（默认 `mode="local"` 整批 ≤100 项，支持 `folder` 展开、COS 门禁及临时后缀/0 字节前置拦截 `INCOMPLETE_MEDIA` 与 `skippedIncomplete`，Go 侧需 `library.write`；可选 `mode="upload"` 支持单文件与批量 ≤100 项兜底，Go 侧需 `asset.upload`，上传后按资产所属 `scope` 解析/建标并自动串联 `asset.update` 写元数据与回读校验，串联需 `asset.write`、新建标签需 `tag.write`，上传成功但元数据失败返 `status="partial"` 与指向 `asset.update` 的 `nextAction`）、批量整理/改名/缺号自省（`asset.sequence_gaps` 支持 `compact=true`）、回收站、重复资产管理（`list`/`similar`/`ignores`/`ignore`/`unignore`/`merge`；写操作维持管理员会话独占 403 `FORBIDDEN_SCOPE`、严禁自动删重或跨 SHA-256 合并）、本地授权文件 `fileRef` 发现（标 `likelyIncomplete`）、原生 X/Twitter COS 归档（`status`/`push(dryRun)` 探测 `localIngestReady`） |
| `author`（3） | `author.query`、`author.upsert`、`author.avatar.update` | 作者/X handle 检索（COS 只读 `profile.xProfile`）、建档/改名/档案更新/合并、离线头像缓存写入（魔数 ≤2 MiB + 乐观锁） |
| `research`（2） | `research.work`、`research.tool` | 单图/视频只读作品研究（零业务写入、候选恒 unconfirmed）、底层研究/抽帧原语适配 |

- **11 个 `guide(scene)` 隔离场景**（支持自然语言别名）：`overview`、`regular_ingest`、`cos_pack_ingest`、`x_cos_archive`（别名 `twitter_archive`/`x cos`）、`av_library`、`external_tg_inbox`、`phone_inbox`、`subtitles`、`organize`、`duplicates`、`author`。
- **内置配方（6 个）**：`author.discover`、`author.profile`、`work.research`、`media.ingest`、`media.batch`、`pack.ingest`（位于 `recipes/`，可通过 `qai task <name>` / `qai run <name>` 执行）。

## 2. 核心模块分组

| 模块组 | 文件 | 职责 |
|---|---|---|
| 规则与版本 | `rules.json`、`versions.py`、`rulepack.py`、`guides.py`、`env_paths.py` | 唯一手写规则源（`2026-12-26.1`）、分离版本常量、11 场景 `guide(scene)` 与 `QIMENG_*` 环境变量脱敏声明 |
| 协议与执行 | `openapi.py`、`registry.py`、`execution.py`、`plans.py`、`client.py`、`validation.py` | OpenAPI 分块解析与逐工具能力核对、注册表/权限/确认/预算统一 dispatch、唯一安全 HTTP 客户端（内置有界线程安全 Keep-Alive 连接池，保留自定义 `opener` 注入兼容） |
| 业务处理器 | `tools_library.py`、`tools_ingest_v2.py`、`tools_organize.py`、`tools_duplicates.py`、`tools_author_v2.py`、`tools_query.py`、`tools_author.py`、`tools_asset.py`、`tools_files.py`、`tools_trash.py`、`tools_research.py`、`tools_research_work.py`、`research_work_urls.py`、`research_work_collector.py`、`twitter_engine.py`、`twitter_store.py`、`twitter_actions.py`、`tools_twitter.py`、`tools_media.py` | 19 个工具处理器、`research.work` URL 解析与采集器子模块、原生 `twitter.archive` 引擎与存储/动作子模块（零 ADB、仅入电脑 COS 库，抓取依赖惰性导入）及精简后的共享辅助模块 |
| 媒体与安全原语 | `media_naming.py`、`media_naming_parser.py`、`media_naming_locks.py`、`media_scan.py`、`media_primitives.py`、`pathguard.py`、`safefile.py`、`fileref.py`、`artifact_ref.py` | 组图编号纯规划引擎（Facade + 解析/索引 + 并发锁子模块）、只读内容扫描/抽帧/拼图、读写根与链接/TOCTOU 防护、`fileRef`/`artifactRef` |
| 入口与分发 | `cli.py`、`mcp_server.py`、`catalog.py`、`model_output.py`、`model_output_store.py`、`recipes.py`、`recipes_primitives.py`、`recipes_validate.py`、`task_admin.py`、`package.py`、`package_doctor.py`、`targets.py` | 统一 CLI（仓根 `qai`/`qai.cmd`）、stdio MCP 适配器、目录/上下文发现、有界结果脱敏与存储分页、配方编排（Facade + 原语 + 校验子模块）、可信端 `admin task` 恢复与可移植 bundle 打包/健康自检 |

## 3. 快速上手与常用命令

```powershell
# 仓库根短入口（Windows: qai.cmd；PC/NAS: ./qai）
qai version
qai tools list
qai task author.discover
qai run media.batch --input-file input.json

# 调用单工具（推荐先 guide(scene) 再执行）
python -X utf8 tools/ai_maintenance/cli.py tool call guide --input-json '{"scene":"regular_ingest"}'
python -X utf8 tools/ai_maintenance/cli.py tool call health.check --input-json '{}'

# 可信端任务恢复与预算续期（仅 CLI，不暴露给 MCP）
python -X utf8 tools/ai_maintenance/cli.py admin task status --task-id <id> --state-dir <dir>
python -X utf8 tools/ai_maintenance/cli.py admin task reconcile --task-id <id> --state-dir <dir> --request-hash <sha256> --evidence-json '{"assetId":"<id>"}' --confirm
python -X utf8 tools/ai_maintenance/cli.py admin task renew --task-id <id> --state-dir <dir> --max-calls 200 --max-seconds 1800 --confirm

# 生成并校验独立可移植分发包
python -X utf8 tools/ai_maintenance/package.py build --out <空目录>
python -X utf8 tools/ai_maintenance/package.py verify --bundle <bundle>
python -X utf8 tools/ai_maintenance/package.py doctor --bundle <bundle>
```

退出码：`0` 成功；`1` 远程非 2xx / 冲突 / 回读不一致 / `partial|failed`；`2` 用法/参数/Schema/配置/能力/未确认/权限错误。启用 PC 端口自动回退（`BL-PORT-1`）后，可将 `QIMENG_API_BASE` 留空或设为 `auto` 并配合 `QIMENG_RUNTIME_ENDPOINT_FILE=<DataDir>/runtime-endpoint.json`，`cli.py`/`mcp_server.py`/`package.py doctor` 会自动跟踪回环端口，避免硬编码 `8420` 断连。

## 4. 环境变量与凭据配置

真实值严禁写入仓库、任务记录或模型上下文；完整填写示例见 [`INSTALL_TEMPLATE.md`](INSTALL_TEMPLATE.md#5-状态读写根与本机环境变量对照表)。

| 变量 | 用途与约束 |
|---|---|
| `QIMENG_API_BASE` / `QIMENG_API_TOKEN` | 必填 origin（`http` 仅限回环/私网，远程走 `https`/隧道；配置 `QIMENG_RUNTIME_ENDPOINT_FILE` 时 `QIMENG_API_BASE` 可留空或设为 `auto`）与独立 AI 客户端 Bearer token（推荐用 `qimeng ai-client create` 按最小 scope 签发，见 [SECURITY](../../docs/SECURITY.md#独立-ai-客户端凭据scope-与审计adr-0057-p1p22026-11-08)） |
| `QIMENG_RUNTIME_ENDPOINT_FILE` / `QIMENG_FALLBACK_PORTS` | 可选；`runtime-endpoint.json`（现含可选 `instanceId`）仅在 `QIMENG_API_BASE` 未设或为 `auto` 时安全只读本机 `http` 回环地址（仅普通文件、拒符号链接/reparse point、≤16 KiB、报错仅含变量名不泄路径；`client.py` 提供 `read_runtime_endpoint` 与零 Bearer 匿名探活 `discover_loopback_api_base` 对齐确定性短备选端口池 `8420/18420/28420/38420`，`QIMENG_FALLBACK_PORTS` 可覆写且自动跳过 `18421`）。无 `QIMENG_AI_TASK_ID` 的纯内存会话预算在停服期放行 MCP `tools/list` 与离线工具；持久化账本、授权核验与网络请求仍 fail-closed，`renew` 按需重读最新端点防漂移 |
| `QIMENG_AI_READONLY` / `QIMENG_AI_GRANTED_PERMISSIONS` / `QIMENG_AI_DISABLED_TOOLS` | 本地一刀切只读、最小权限白名单（未配默认仅 `read`，看见工具 ≠ 有权执行）与按 ID 禁用 |
| `QIMENG_AI_STORAGES` / `QIMENG_AI_READ_ROOTS` / `QIMENG_AI_WRITE_ROOTS` / `QIMENG_AI_MEDIA_ROOTS` | 逻辑存储（`storageId=绝对路径`，兼作读授权）与严格分离的本地读写/扫描授权根；拒绝 `..`、符号链接/junction 与仓库源码树 |
| `QIMENG_AI_STATE_DIR` / `QIMENG_AI_TASK_ID` / `QIMENG_AI_AUTHORIZATION_FILE` | 私有状态根（存 `resultRef`/`artifactRef`/预算账本）、跨 CLI/MCP 共享预算 ID 与可选可信任务授权文件 |
| `QIMENG_AI_MAX_CALLS` / `QIMENG_AI_MAX_SECONDS` / `QIMENG_AI_MAX_UNCHANGED` / `QIMENG_AI_OUTPUT_BUDGET_BYTES` | 会话预算（默认 `100` / `900s` / `3`）与展示结果上限（默认 `12288 B`，超限返 `resultRef` 经 `read_ref` 续读） |
| `QIMENG_AI_MCP_DISCOVERY` / `QIMENG_AI_MCP_DOMAINS` / `QIMENG_AI_MCP_TIMEOUT` | MCP 发现模式（默认 `full` 兼容不刷新宿主）、领域过滤白名单（始终保留只读发现元工具 `guide`/`read_ref`/`files.browse`/`health.check`，不扩大执行权限）与调用硬超时 |
| `QIMENG_TWITTER_*` / `QIMENG_TG_*` / `SHIGUANG_BOT_ROOT` / `QIMENG_AV_LIBRARY_DIR` | 原生 `twitter.archive`（`COOKIES_FILE`/`REGISTRY_FILE`/`STAGE_DIR`）、外部拾光 TG 机器人松耦合对接（`INBOX_DIR`/`STAGING_DIR`/`SHIGUANG_BOT_ROOT`）与未建库 AV 目录（未建库前严禁扫描） |

## 5. `fileRef`、`artifactRef` 与安全边界

- **`fileRef`**（`files.browse` 生成）：自描述编码 `storageId + relativePath + size + mtime`，不暴露物理绝对路径；源文件变更返回 `FILE_REF_STALE`，不绕过 `QIMENG_AI_WRITE_ROOTS`。
- **`artifactRef`**（`research.work`/`research.tool` 发布）：`a1_<32hex>`，复用 `QIMENG_AI_STATE_DIR` 的 HMAC/TTL（24h）与实例+凭据+版本绑定；经 `read_ref` 分页读取文本（≤12 KiB/页）或图片（≤2 MiB，MCP 返标准 `image` content 块）；**不是**文件写或计划执行授权。
- **业务与安全红线**：
  - 所有已入库资产写操作必须走 Go `/api/v1`（禁止直写 SQLite/TXT）；同机大文件入库走 `asset.ingest(mode='local')`（复用 Go `ingest-local/batch` 同盘毫秒 `rename` + 魔数拦截，服务端需配 `QIMENG_INGEST_LOCAL_ROOTS`、Go scope 为 **`library.write`**），`localIngestReady=false` 或跨设备/外网兜底走 `asset.ingest(mode='upload')`（支持单/批量 ≤100 项，Go scope 为 **`asset.upload`**，自动串联 `asset.update` 写元数据并回读校验，串联需 **`asset.write`**、建新标签需 **`tag.write`**，半成功返 `status="partial"` 严禁重复上传）；
  - token 只读环境、全程脱敏、子进程研究脚本剥离 `QIMENG_API_*` 且 `shell=False`；
  - 副作用执行前落未决预留，中断后由可信端 `admin task reconcile` 只读 GET 回读核销，不自动重放写请求；`8420` 真库严禁测试写入。

### 字幕 / ASR 本地执行约定（非 MCP 工具）

19 个 MCP 工具不包含 ASR/音频转写能力，字幕转写由可信本机静默执行（优先使用标准化脚手架 [`tools/subtitle_kit/subtitle_tool.py`](../subtitle_kit/subtitle_tool.py) 的 `probe` / `transcribe` / `render` / `validate`）：生成前先检查本机系统 Python 已安装 `faster-whisper` 且 HuggingFace 缓存存在 `Systran/faster-whisper-large-v3`（正式转写主力）或 `Systran/faster-whisper-small`（快速初检/短片判断），用 ffmpeg 抽取 16k 单声道 WAV 后本地调用，不重复下载已缓存模型。自带硬字幕作品按画面字幕时间窗转写，仅生成 `.zh.ass` 中文翻译（`Original Script` 标注硬字幕来源、`Timing Source` 标注硬字幕时间窗）；普通英语对白生成 `.zh.ass` + `.en.ass`，格式、样式与落盘拓扑严格按 `guide("subtitles")` / D-19 执行。不得把本机绝对路径或私人目录写入仓库。

## 6. MCP stdio 适配器配置

`mcp_server.py` 暴露 JSON-RPC 2.0 over stdio（`initialize`/`ping`/`tools/list`/`tools/call`/`notifications/cancelled`），与 CLI 共用同一注册表、权限门禁与错误结构；对宿主自动投影并缓存单类型 `_mcp_input_schema`（`tools/list` 懒加载、消除联合类型数组与无 `items` 数组，兼容 Antigravity/Gemini 等 OpenAPI 3.0 子集宿主）、仅高危确认工具标 `destructiveHint=true`、只读/禁用模式自动裁剪 `tools/list` 纯写工具、通过 `threading.Condition` 等待与 `_cancel_cond` + `_write_tool_lock` 线性化写入超时/取消判定（未开跑即超时的排队写任务直接中止并返回 `operationMayHaveCompleted: false`）、按锁保护的不可变快照缓存 OpenAPI 能力核对（`execution.py` 写后失效 `tools_query.py` `15s` TTL 作者列表缓存，`client.py` 启用含 `\u` 转义校验的脱敏字节快路径，`tools_ingest_v2.py` 批内预解析库根），并在只读调用取消或超时时协作终止本地研究子进程。建议先以只读配置验证连接（占位符不含真实 token）：

```json
{
  "mcpServers": {
    "qimeng-ai": {
      "command": "python",
      "args": ["-X", "utf8", "D:/path/to/qimeng-media/tools/ai_maintenance/mcp_server.py"],
      "env": {
        "QIMENG_API_BASE": "http://127.0.0.1:8420",
        "QIMENG_API_TOKEN": "<scope-read-ai-client-token>",
        "QIMENG_AI_READONLY": "1",
        "QIMENG_AI_GRANTED_PERMISSIONS": "read"
      }
    }
  }
}
```

接入后先调用 `guide(scene="overview")` 与 `library.manage` 验证连通性；更多部署、升级与运行边界见 [`AI_PLATFORM_OPERATIONS.md`](../../docs/AI_PLATFORM_OPERATIONS.md)。

## 7. 版本分离、测试与边界

| 版本字段 | 含义 | 变化影响 |
|---|---|---|
| `platformVersion` (`3.0.0`) | 工具包发行版本 | 新增/修复工具；不单独使计划失效 |
| `toolContractVersion` (`4.0.0`) | 工具 ID/Schema/错误契约 | 变化后旧计划拒绝（`PLAN_VERSION_MISMATCH`） |
| `rulepackVersion` (`2026-12-26.1`) | `rules.json` 规则版本 | 规则变化后旧计划须重建 |
| `openapiSha256` | OpenAPI 字节指纹 | 仅来源追踪；工具按各自声明端点/字段独立核对兼容性 |

- **Just-in-Time `nextAction` 自愈引导**：`errors.py`（`recovery_hint_for_code`）与 `execution.py`/`mcp_server.py`/`tools_ingest_v2.py` 统一为 `SOURCE_BUSY`、`INCOMPLETE_MEDIA`、`VIDEO_PROBE_TIMEOUT`（HTTP 503 探测超时可重试，勿误判截断或重下）、`LIBRARY_MEDIA_TYPE_DISALLOWED`、`DUPLICATE_ASSET`、`TARGET_EXISTS`、`CONFLICT`、`FILE_REF_STALE`、`FORBIDDEN_SCOPE` 注入可执行的中文 `nextAction`；`rules.json` 同步记录 `TAG_HAS_CHILDREN` 管理员处置提示。

- **测试入口**（全用合成数据与 `127.0.0.1` stub，含 `test_ai_mcp_v4_contract.py` 对 `duplicate.manage` `similar`/`ignores`/`ignore`/`unignore` 回归与 `test_ai_contract_consistency.py` 对无孤儿 `tools_*.py`、全量 19 工具 OpenAPI `supported` 及 `TASK_ALIASES` playbook 有效性的防漂移守卫；实际门禁以云端 `docs.yml` 与 `ai-api-pilot.yml` 为准）：
  - `python -m unittest discover -s tools -p 'test_ai_*.py'`
  - `python -m unittest discover -s tools -p 'test_media_naming.py'`
  - `python -X utf8 tools/check_docs.py`
- **当前未实现 / 边界**：无远程 Streamable HTTP MCP、无 Web AI 客户端管理 UI、无动作级确认 token、无多实例共享限流、不支持任意 shell/SQL 执行或修改/删除标签池结构（`PATCH`/`DELETE /api/v1/tags/{tagId}` 仅限管理员会话，ADR-0060）；管理员 Bearer 仍可绕过工具层，生产执行端应使用 scope 收窄的 AI 客户端 token。
