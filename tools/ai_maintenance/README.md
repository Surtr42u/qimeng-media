# 绮梦影库 AI 工具平台（R3+：查询、计划、受控写入与按需上下文）

> 本目录是外部 AI 的**独立工具核心**：规则包 + 显式工具注册表 + 统一 CLI + 计划与
> 受控写入 + stdio MCP 适配器。仅用 Python 3.13 标准库，不安装第三方依赖。
>
> 权威关系：协议以 [api/openapi.yaml](../../api/openapi.yaml) 为准；现行执行清单见
> [统一任务书 V2](../../docs/AI_PLATFORM_TASKBOOK.md)，架构决策见
> [ADR-0056](../../docs/adr/0056-独立AI接入平台架构.md)；本目录 `rules.json`
> 是 AI 工具层唯一手写规则源。旧
> [任务书](../../docs/AI_MAINTENANCE_TASKBOOK.md)只作历史需求与设计来源。

## 文件

| 文件 | 作用 |
| --- | --- |
| `rules.json` | 唯一手写领域规则源（`2026-12-06.1`）：11 场景隔离 `sceneGuides`、命名/整理/字幕/AV/作者/权限精简规范，零硬编码 UUID/路径/私人账号。 |
| `versions.py` | platformVersion（`3.0.0`）/ toolContractVersion（`4.0.0`）/ rulesVersion（`2026-12-06.1`）/ planVersion 常量。 |
| `env_paths.py` | 零硬编码环境变量声明与脱敏自检（`QIMENG_TWITTER_*`、`QIMENG_TG_*`、`SHIGUANG_BOT_ROOT`、`QIMENG_AV_LIBRARY_DIR`、`QIMENG_AI_STORAGES`）。 |
| `guides.py` | 两层漏斗导游 `guide(scene, topic?)`：11 规范场景 + 自然语言别名路由，单次响应严格 ≤2,048 字节 UTF-8。 |
| `twitter_engine.py` + `tools_twitter.py` | 原生自包含 `twitter.archive` 引擎（`status/fetch/review/reject/push`）：推文 ID+图序账本、置顶乱序断点保护、`[撤回珍藏]` 保护、SHA-256 去重与别名匹配，`push` 固定经 Go `ingest-local/batch` 仅入电脑 COS 库（零 ADB、可选依赖惰性导入）。 |
| `openapi.py` | OpenAPI **分块解析**（path → method → requestBody/parameters → schema required/properties）与按工具的能力核对；不引入 YAML 依赖。 |
| `registry.py` | 显式工具注册表：ID/版本/描述/输入输出 Schema/权限/只读/副作用/确认/超时/错误码/能力依赖/实现状态。 |
| `execution.py` | 统一 dispatch：禁用策略、Schema 校验、能力核对、确认门禁、错误分类。CLI 与 MCP 共用。 |
| `plans.py` | 计划结构、稳定指纹、幂等键与版本绑定校验。 |
| `client.py` | 唯一 HTTP 客户端：origin 校验、禁代理/重定向、超时、响应上限、token 脱敏。 |
| `validation.py` | 作者档案/URL/名称/跨字段约束的机器可读校验。 |
| `tools_query.py` | 只读查询与研究工具实现。 |
| `tools_author.py` | 作者档案 prepare/update、清理 prepare/apply、原子合并。 |
| `tools_asset.py` | 资产作者关联 prepare/apply、asset.trash、asset.tags.replace（标签整体替换）。 |
| `tools_library.py` / `tools_ingest_v2.py` / `tools_organize.py` / `tools_duplicates.py` / `tools_author_v2.py` | Phase 5/6 一步直执行核心处理器：动态查库/白名单、批量本机入库（含 `folder` 展开与 COS 门禁）、`batch-organize`/`sequence-gaps`、重复资产管理（`duplicate.manage` 支持 `list` 同指纹体检、`similar` 只读视觉相似审阅与 `merge` 同指纹合并）、作者检索/建档与 `author.avatar.update` 离线头像缓存写入。 |
| `tools_research.py` | research_kit 适配：argv 组装、路径/超时边界、产物枚举（算法仍在 `../research_kit/`）；`research.media.probe` 接受 `fileRefs`，为帧/JSONL 发布 `frameRefs`/`artifactRefs`，返回的 argv 对 fileRef/artifactRef 输入脱敏。 |
| `tools_research_work.py` | `research.work`：单图/视频只读作品研究；媒体探测/抽帧复用 `media_primitives`，Lens/provider 只作弱线索，输出 candidates/workSources/evidence/excluded/unresolved 且 `businessWrites=0`。 |
| `tools_files.py` | `files.storages` / `files.search`：授权存储枚举与有界文件搜索，返回不透明 `fileRef` 与相对路径，不返回物理绝对路径。 |
| `tools_ingest_local.py` | `asset.ingest.local.prepare` / `asset.ingest.local`：同机/同分区源文件移动入库（不经 HTTP 上传），源须在 `QIMENG_AI_STORAGES` 根内、不在库根内；逐文件 POST 后按 assetId 回读，already_present 幂等。 |
| `tools_trash.py` | trash.list / trash.restore（需确认 + 回读）。 |
| `pathguard.py` | 本地读写授权边界：`QIMENG_AI_READ_ROOTS`/`QIMENG_AI_WRITE_ROOTS`/媒体根/忽略工作根、链接与 reparse 检查、TOCTOU 复核与文件摘要。 |
| `safefile.py` | 本地文件安全发布：同文件/硬链接身份判断、同目录临时文件、无覆盖/原子覆盖发布；不承载业务规则。 |
| `fileref.py` | 逻辑存储与 `fileRef` 唯一实现：`QIMENG_AI_STORAGES`、自描述引用（storageId+相对路径+size+mtime）、失效校验与 path/fileRef 二选一解析。 |
| `artifact_ref.py` | 研究产物 `artifactRef`：复用 model-output 状态根/HMAC/TTL/锁，绑定实例+凭据+版本与授权根；抽帧/研究 JSONL/证据可跨工具接续，读取时复核路径/大小/SHA-256；不是 fileRef/resultRef/planRef。 |
| `measure_locator.py` | 隔离合成测量：路径式定位 vs `fileRef` 的调用次数、返回字符量、绝对路径暴露与定位正确率；不联网、不读真实媒体。 |
| `media_naming.py` | **组图命名纯规划/校验引擎**（作品索引、`(1)..(n)` 页码、计划指纹、`SerializedLocks`、回读报告）；ENGINE_VERSION=1.0.0。 |
| `media_scan.py` | **媒体批次内容扫描（只读）**：md5/可选 dHash64/视频时长+分辨率+抽帧、最大文件去重候选、序号延顺建议、根目录对齐与 contact sheet 计划；SCAN_ENGINE_VERSION=1.0.0。 |
| `media_primitives.py` | **媒体原语唯一实现**：ffprobe 元数据、dHash64、百分比抽帧、拼图生成与 `(path,size,mtime,参数)` 缓存；media_scan 与 recipe 共用。 |
| `targets.py` | 运行目标能力档案：pc / nas；recipe 执行前核对 api/ffmpeg/node/mediaRoots/research/lens。 |
| `recipes.py` + `recipes/` | **可执行编排配方**：JSON 步骤引用工具/原语，支持条件、人工门禁、断点续跑、产物落盘与任务卡。 |
| `tools_media.py` | media.organize.prepare 适配层：scan 模式调用内容扫描；libraryId+groups 模式调用命名引擎；apply 加锁逐步 move 并回读。 |
| `profile_import.py` | 作者公开档案受控填充的**唯一写入实现**；旧脚本 `../import_creator_profiles.py` 只转发。 |
| `rulepack.py` | 生成规则包（分离版本 + 工具状态 + 能力核对），稳定可比较。 |
| `cli.py` | 统一入口：任务卡/recipe/run + 兼容旧只读子命令 + `version`/`tools`/`tool call` + 可信端 `admin task status/list/reconcile/renew`（仓库根 `qai`/`qai.cmd` 为短入口）。 |
| `task_admin.py` | 可信端只读回读：按 uploadId/assetId/authorId/jobId 等原操作身份走 GET 查询，输出 confirmed_applied/confirmed_not_applied/uncertain；不调用 complete 或写接口。 |
| `package.py` | 最小可移植分发：build/verify/manifest/doctor；生成镜像仓库相对布局的 bundle、逐文件 SHA-256 来源清单与依赖诊断，不打包数据库/真实媒体/凭据。 |
| `mcp_server.py` | stdio MCP 适配器（JSON-RPC 2.0 最小子集），与 CLI 共用注册表与 dispatch；`platform.artifact.read` 图片内容以标准 MCP image content 块返回。 |
| [test_ai_maintenance.py](../test_ai_maintenance.py) | 规则包/旧 CLI 合同回归（合成数据、127.0.0.1 stub）。 |
| [test_ai_catalog.py](../test_ai_catalog.py) | 扩展性回归：精简领域目录/按需 describe+rules、惰性模块加载、模块缺失/废弃/禁用、权限与发现分离、并发、CLI/MCP 一致性（18 项）。 |
| [test_ai_toolkit.py](../test_ai_toolkit.py) | 分块解析、能力降级、注册表/禁用、计划指纹、作者/清理/合并/资产流程。 |
| [test_ai_mcp.py](../test_ai_mcp.py) | 两个独立合成 MCP 客户端的协议、超时、取消与脱敏回归。 |
| [test_media_naming.py](../test_media_naming.py) | 命名引擎纯函数回归（工作编号/页码/补图/缺页/锁/回读）。 |
| [test_ai_platform_20261108.py](../test_ai_platform_20261108.py) | 外部 AI 工具平台回归：执行器 200/204/409、研究 argv/边界/超时、回收站与标签。 |
| [test_ai_platform_20261110.py](../test_ai_platform_20261110.py) | 规则漂移（endpoint+method+必需字段、apiStatus/实现状态分离）、`platform.context` 输出/权限/CLI+MCP 一致性、media.organize scan 的对齐/去重/序号/越界与 apply planned。 |
| [test_ai_mcp_v4_contract.py](../test_ai_mcp_v4_contract.py) | Phase 5/6 v4 契约回归：19 工具清单与 token 预算、11 场景 `guide(scene)`、`env_paths` 全脱敏、高危确认护栏、§19 COS/本机入库、§21 离线头像校验与 Phase 6 `duplicate.manage(action='similar')` 只读视觉相似审阅回归。 |
| [test_ai_twitter_archive.py](../test_ai_twitter_archive.py) | 原生 `twitter.archive` 全 5 动作（`status`/`fetch`/`review`/`reject`/`push`）单测：置顶乱序、SHA-256 去重、别名匹配、`[撤回珍藏]` 保护、`rejected_hashes`、401/403/429 保断点与 Go COS 批量入库。 |
| [test_ai_recipes.py](../test_ai_recipes.py) | recipe/原语回归：任务卡边界、工具引用、门禁与续跑、条件跳过、能力缺失、author.create、name 查重、视频抽帧/dHash 缓存与拼图。 |
| [test_ai_files_refs.py](../test_ai_files_refs.py) | 本地执行域回归（39 项）：读写根授权、未授权/穿越/链接/junction 拒绝、fileRef 生成/失效/替换、原语只读/权限/门禁、transfer 覆盖与恢复幂等、产物篡改/running 步骤/版本变化、研究结果脱敏。 |
| [test_ai_contract_consistency.py](../test_ai_contract_consistency.py) | 契约一致性：领域发现与 MCP 元工具可见性、工具状态维度、规则点路径/截断、示例 Schema、playbook/recipe 引用、files 工具契约、版本同源。 |
| [test_ai_integration_local_files.py](../test_ai_integration_local_files.py) | 主代理跨模块验收：files.search → fileRef → media.probe/file.hash → recipe 复用、失效、分页与 MCP 领域过滤。 |
| [test_ai_pr53_fixes.py](../test_ai_pr53_fixes.py) | PR #53 安全回归：原语 partial/failed 停止与断点续跑、同文件/硬链接拒绝、安全覆盖与旧目标保留、probe 抽帧权限、Gate 范围。 |
| [test_ai_artifacts.py](../test_ai_artifacts.py) | artifactRef 回归：发布/分页读取、TTL、HMAC 篡改、同大小替换、跨凭据/实例/版本、根移除、链接/越界、容量上限、并发、probe→frame→lens 接续与 MCP 图片内容。 |
| [test_ai_research_work.py](../test_ai_research_work.py) | `research.work` 回归：纯图/视频、无 nameHint 可开始、frame/evidence 引用接续、候选不合并、provider 受限/研究关闭降级、零业务写入与旧 author.discover 兼容。 |
| [test_ai_mcp_research.py](../test_ai_mcp_research.py) | 真实 stdio MCP 研究回归（T01–T03）：合成图片/短视频经 MCP 抽帧、frameRefs/evidenceRef 接续、platform.artifact.read 文本/图片内容、research.lens 接受 artifactRef；云端 AI 闭环作业安装 ffmpeg 后执行，本地/缺依赖时跳过。 |
| [test_ai_task_recovery.py](../test_ai_task_recovery.py) | 可信端恢复回归：预算账本按实例/凭据隔离、pending identity 白名单、status 只读、reconcile 幂等/并发/跨账本拒绝、renew 只增不清零、upload/author/asset 读回三态。 |
| [test_ai_distribution.py](../test_ai_distribution.py) | 分发回归：bundle 布局、来源清单/verify、缺依赖 doctor、仓外运行、拒绝覆盖与失败无半成品。 |

生成物默认输出到 stdout；`--out` 写入文件。本目录 `.gitignore` 已忽略 `rulepack.json`；
建议写到被忽略的 `build/ai-maintenance/`。

## 安装与运行

只需要 Python 3.13 标准库。在仓库根执行：

```powershell
# 仓库根提供短入口（Windows: qai.cmd；PC/NAS: ./qai），等价于下面的 python 入口
qai task author.discover
qai run media.batch --input-file input.json
qai recipes list

python -X utf8 tools/ai_maintenance/cli.py version
python -X utf8 tools/ai_maintenance/cli.py context --markdown
python -X utf8 tools/ai_maintenance/cli.py tools list
```

`context`/`version`/`tools list`/`tools show` 纯本地：不联网、不需要 token。
注意：`context` 输出完整规则包（约 490KB，面向排障/CI）；模型上下文请优先用
`task`（精简任务卡，当前体积见下文）或 `task-context --task ...`，不要默认整包读取。

## 配置

2026-12-06 Phase 5 两层漏斗重构（`P5-4`）：工具包 **`3.0.0`**、工具契约 **`4.0.0`**、规则包 **`2026-12-06.1`**。破坏性移除已退役的 7 个 `maintenance.*` 工具与 `maintenance.execute` 权限（`D-02`），将 56 工具收口为 **19 个高内聚工具**（4 领域：`system`/`media`/`author`/`research`，6 配方），`tools/list` 体积严控 ≤4.2k tokens；普通写改为一步直执行 + 可选 `dryRun=true`，高危写（`asset.trash(trash)` / `duplicate.manage(merge)` / `author.upsert(merge)`）强制 `confirm=true`。

Phase 6 视觉相似审阅扩展（`P6-2`，源码与纯 Python 单测交付，未装机验收）：保持总工具数 19 不变，在既有 `duplicate.manage` 中新增严格只读 `action="similar"`（调用 `GET /api/v1/duplicates/similar`，支持 `limit` `1..100` 默认 `30`、`offset` `>=0`、`libraryId`、`kind`、`mediaType`、`maxDhashDistance`/`maxPhashDistance` `0..20` 与 `includeExact`，`read` 权限放行且无需 `confirm`，并补充内部别名 `duplicate.similar` 与 `guide(scene="duplicates")` 审阅指引）。遵循 `D-13` 红线：基于 1024px 缩略图 dHash/pHash 仅引导人工对比或替换原件，严禁自动删重或绕过 `merge` 的同 SHA-256 限制。

### 19 个核心工具清单

| 领域 | 工具 |
| --- | --- |
| `system`（3） | `guide`、`read_ref`、`health.check` |
| `media`（11） | `library.manage`、`asset.query`、`asset.detail`、`asset.update`、`asset.ingest`、`asset.organize`、`asset.sequence_gaps`、`asset.trash`、`duplicate.manage`、`files.browse`、`twitter.archive` |
| `author`（3） | `author.query`、`author.upsert`、`author.avatar.update` |
| `research`（2） | `research.work`、`research.tool` |

### `guide(scene)` 两层漏斗与 11 隔离场景

按任务意图先调用 `guide(scene)` 仅加载单场景中文作战清单（严格 ≤2,048B UTF-8），避免跨场景规则污染上下文：`overview`、`regular_ingest`、`cos_pack_ingest`、`x_cos_archive`（别名 `twitter_archive`/`x cos`）、`av_library`、`external_tg_inbox`、`phone_inbox`、`subtitles`、`organize`、`duplicates`、`author`。

### 原生 `twitter.archive` 与 `QIMENG_*` 业务环境变量

`twitter.archive` 完全自包含在 `tools/ai_maintenance/`（`status` / `fetch` / `review` / `reject` / `push`，支持 `dryRun=true`），`push` 固定经 Go 服务端 `POST /api/v1/libraries/{id}/ingest-local/batch` 仅入电脑 COS 库，彻底移除老式 ADB 同步手机；可选抓取依赖（`gallery-dl`/`requests`/`Pillow`）仅在 `fetch` 实时抓取时惰性导入，缺失时优雅返回中文提示。

| 业务环境变量 | 用途 |
| --- | --- |
| `QIMENG_TWITTER_COOKIES_FILE` | X/Twitter 归档 Netscape Cookie 文件绝对路径（敏感，仅本机读取） |
| `QIMENG_TWITTER_REGISTRY_FILE` | X/Twitter 博主归档目标与断点注册表文件绝对路径 |
| `QIMENG_TWITTER_STAGE_DIR` | X/Twitter 待审暂存目录绝对路径 |
| `QIMENG_TG_INBOX_DIR` | 外部拾光 TG 机器人待整理入库区目录 |
| `QIMENG_TG_STAGING_DIR` | 外部 TG 大文件手动中转目录 |
| `SHIGUANG_BOT_ROOT` | 外部拾光 TG 机器人工作根目录（松耦合对接，独立进程） |
| `QIMENG_AV_LIBRARY_DIR` | 未建库独立 AV 媒体目录（未建库前严禁触发 `library.manage(scan)`） |

完整填写对照表另见 [INSTALL_TEMPLATE.md](INSTALL_TEMPLATE.md#5-状态读写根与本机环境变量对照表)。

2026-11-30 Phase 1 瘦身（`P1-4`）：工具包 `2.0.0`、工具契约 `3.0.0`、规则 `2026-11-30.1`（历史基线，已由 Phase 5 `3.0.0 / 4.0.0 / 2026-12-06.1` 演进替代）。

2026-11-28 本机直接入库新增 `asset.ingest.local.prepare`/`asset.ingest.local`（规则节
`ingestLocal`），工具包 `1.8.1`、工具契约 `2.2.0`、规则 `2026-11-28.2`；同一
`asset.upload` 权限覆盖上传与本机移动两种入库通道，不新增权限门。

2026-11-15 审查修复后源码契约更新：工具包 `1.7.1`、工具契约 `2.1.0`、规则
`2026-11-22.1`。新增纯素材作品研究 `research.work`、受控研究产物引用
`artifactRef`（`platform.artifact.read`）、可信端未决写入核销/预算续期入口与
可移植分发工具包；旧计划须重新 prepare。默认权限仍为仅 `read`；自动化写入须在
可信配置中明确授予权限，并由服务端 AI scope 再次约束。`author.query` 返回分页
对象（默认20条），旧 `authors` 子命令保留数组形状但默认只取一页。当前构建、
安装与验收状态见 HANDOVER。

| 配置 | 默认与用途 |
|---|---|
| `QIMENG_AI_MCP_DISCOVERY` | 默认 `full`：稳定完整清单，兼容不刷新工具列表的宿主；显式 `lazy`：按context/describe/recipe发布并通知list_changed，仅供已验证会刷新的宿主 |
| `QIMENG_AI_OUTPUT_BUDGET_BYTES` | 12288：MCP/通用 tool call 与任务上下文的展示 result 上限；不包括协议外壳和宿主可能重复呈现的 text/structuredContent |
| `QIMENG_AI_STATE_DIR` | 私有执行端状态根；未设时结果续读用系统临时目录。完整计划保存在本机，不入源码或公开报告 |
| `QIMENG_AI_TASK_ID` | 与显式 STATE_DIR 一起配置后，同任务跨 CLI/MCP 客户端共享预算；不是模型参数，不建立第二套业务任务账本 |
| `QIMENG_AI_MAX_CALLS` / `QIMENG_AI_MAX_SECONDS` / `QIMENG_AI_MAX_UNCHANGED` | 100 / 900 / 3；含工具错误的调用计数、时间与相同请求无新结果停止。未绑定持久任务时只约束当前执行会话 |
| `QIMENG_AI_AUTHORIZATION_FILE` | 可选的可信任务授权文件，进一步收窄实例、工具、参数和有效期；模型不能靠 confirm=true 或自算指纹扩权 |

任务授权文件（占位示例；`expiresAt` 用实际 Unix 秒，不从模型参数接受）：

```json
{"version":1,"apiBase":"http://127.0.0.1:18568","expiresAt":1800000000,
 "allow":[{"tool":"author.create","arguments":{"displayName":"已授权的测试作者"}}]}
```

授权文件约束副作用工具和 recipe 原语；读取仍受实例级 read scope/本地读根约束，不是按作者或库隔离的读授权。

`arguments` 是输入字段点路径的精确匹配，例如 `plan.planFingerprint`；省略该对象
表示可信端授予该工具的范围内委托，不是动作级用户确认凭据。权限、Go scope、对象
版本及本地读写根继续生效。普通授权内可连续完成，不因内部计划步骤重新询问。

超过展示预算时返回 `truncated`、省略信息及 `resultRef`；用 `platform.result.read`
按 RFC6901 JSON Pointer（如 `/tools/0`）、游标与条数续读，每页最多12KiB。
有 `planRef` 时 apply/update 直接传 `{ "planRef":"<原引用>", "confirm":true }`，
执行端读取完整原计划再验证版本/指纹/前置条件。不要从预览或脱敏路径重造计划。
规则节原先已在 handler 摘录时截断，续读该摘录不能取回原文；因此 `platform.rules`
另支持单个 `sections` 配合 `offset=0,limit=1000`，按 `nextOffset` 读取原始规则 JSON
片段，供必要时补全规范；不会把缺失的后半段当成已读，也不将片段作为执行计划。
结果引用绑定实例、凭据摘要、工具/规则版本，24小时过期；单对象32MiB、总额256MiB、
最多128项，超限明确给出无法续读/不可执行原因。引用也不扩大原始权限。

业务 API token 与本机路径不会展示给模型；现有维护执行器的短期 fencing leaseToken
仍是原受控通道的能力参数，须由可信执行器保管，不能转发到其他模型或日志；本轮未
引入该通道的 opaque leaseRef。模型 token/费用仍以宿主实际遥测为准，缺失就标未测。

相同任务的副作用在执行前持久预留；存在未决写入时不派发新写操作，允许读取核验。
上传前源文件校验拒绝、媒体探测在创建输出/启动子进程前的输入解析拒绝、服务端明确拒绝旧租约时释放本次预留；一般前置条件异常
可能发生在多步操作之后，仍保留未决状态，不能仅凭错误类别假定没有副作用。
进程中断或执行后无法确定结果时保留未决记录，可信端先按原操作身份回读，再核销继续；
不把新进程或新参数当作自动重试授权。输出预算在执行前校验；业务已返回但呈现失败时
明确报告 executionCompleted/resultPresentationFailed 与原业务状态，不伪装成未执行。

只从环境变量读取，不提供命令行 token 参数：

| 变量 | 必填 | 说明 |
| --- | --- | --- |
| `QIMENG_API_BASE` | 网络工具必填 | `http://127.0.0.1:8420` 形式的 origin；不能带子路径、查询、片段或用户信息。`http` 只允许回环/私有地址，远程用 `https` 或既有隧道。 |
| `QIMENG_API_TOKEN` | 网络工具必填 | Bearer token：管理员会话 token 或独立 AI 客户端 token（推荐，见下节）；只从环境读取，不打印、不写日志、不写入规则包/结果。 |
| `QIMENG_AI_DISABLED_TOOLS` | 可选 | 逗号分隔的工具或原语 ID（如 `media.transfer`），单独禁用。 |
| `QIMENG_AI_READONLY` | 可选 | 取 `1/true` 时在发起请求/执行原语前拒绝全部有副作用工具与原语。 |
| `QIMENG_AI_OPENAPI` / `QIMENG_AI_RULES` | 可选 | 排障/验证时覆盖 OpenAPI 与规则源路径。 |
| `QIMENG_AI_MCP_TIMEOUT` | 可选 | 显式设置MCP单次调用上限（有限正数秒）。未设置时至少120秒，且覆盖工具声明/合法timeoutSeconds预算并留25秒收尾（进程退出/管道回收与结果收集）；设置值为可信端硬上限，长任务须相应配置宿主超时。 |
| `QIMENG_AI_MCP_DOMAINS` | 可选 | 逗号分隔的领域白名单；只暴露这些域的业务工具与 `files.storages`，减少误调用面。全部 `platform.*` 安全发现元工具始终可见（只读、不扩大权限）。标准 MCP 客户端仍可能加载完整 `tools/list`，此过滤不是上下文节省保证。 |
| `QIMENG_AI_TARGET` | 可选 | 运行目标：`pc` / `nas`（默认 pc）；recipe 据此核对能力。 |
| `QIMENG_AI_RECIPE_DIR` | 可选 | recipe 目录覆盖（默认 `tools/ai_maintenance/recipes`）。 |
| `QIMENG_AI_MEDIA_CACHE` | 可选 | 媒体原语缓存目录（默认 `build/ai-maintenance/cache/media`）；按 path/size/mtime/参数失效；目录不在写授权根时静默禁用缓存，不影响主流程。 |
| `QIMENG_AI_FFMPEG` / `QIMENG_AI_FFPROBE` / `QIMENG_AI_FONT` | 可选 | ffmpeg/ffprobe/拼图字体覆盖；也兼容旧的 `QIMENG_FFMPEG`/`QIMENG_FFPROBE`。 |
| `QIMENG_AI_LOCK_DIR` | 可选 | media.organize.apply 的命名锁目录（默认系统临时目录）；受限沙箱下可指向可写目录。 |
| `QIMENG_AI_RESEARCH_DIR` | 可选 | research.* 与写盘工具的忽略工作根（默认 `tools/ai_maintenance/.work/research`，已加入 `.gitignore`）；必须是绝对路径。 |
| `QIMENG_AI_READ_ROOTS` | 本地读取必填 | 逗号/分号分隔的绝对路径：允许读取/扫描的目录。未配置的目录默认拒绝；`QIMENG_AI_MEDIA_ROOTS` 同样计入读根。 |
| `QIMENG_AI_WRITE_ROOTS` | 本地写入必填 | 逗号/分号分隔的绝对路径：允许复制/整理/抽帧/拼图等写操作。与读根分开授权；未配置的目录默认拒绝。 |
| `QIMENG_AI_MEDIA_ROOTS` | media.organize scan 必填 | 逗号/分号分隔的绝对路径：允许 `media.organize.prepare` scan 模式只读扫描的媒体/维护根，并计入读根。未配置时拒绝本地扫描；仓库内只允许忽略工作根。 |
| `QIMENG_AI_STORAGES` | 本地文件发现必填 | `storageId=绝对路径` 形式（分号/逗号分隔），声明逻辑存储；storageId 需匹配 `^[a-z][a-z0-9_-]{1,31}$`。storage 根**本身即读授权**；写入该存储还需把根加入 `QIMENG_AI_WRITE_ROOTS`。 |
| `QIMENG_AI_GRANTED_PERMISSIONS` | 可选 | 逗号分隔的已授予权限（read/research/author.profile.write/author.cleanup/asset.authors.write/asset.write/asset.upload/library.write/asset.delete/trash.restore/media.organize/maintenance.execute/admin.maintenance/local.files.write 或 all）。未配置=仅授予 read；写入须显式配置最小权限。工具可见≠有权执行，execute_tool 与原语策略在调用前强制检查。 |

```powershell
$env:QIMENG_API_BASE = "http://127.0.0.1:8420"
$env:QIMENG_API_TOKEN = "<admin-token>"
```

真实值不要写进仓库、任务记录、结果包或外部模型上下文。缺配置时退出码为 2，
错误只列变量名，不回显值。

本地路径默认拒绝：只有显式配置的读根、写根、媒体根、storage 与包内忽略工作根
（`QIMENG_AI_RESEARCH_DIR`、`.test-temp/`、`build/`）可用。模型传参不能扩大授权。
普通下载目录的典型配置：

```powershell
$env:QIMENG_AI_READ_ROOTS = "D:\Downloads"
$env:QIMENG_AI_WRITE_ROOTS = "D:\Downloads\organized"
$env:QIMENG_AI_STORAGES = "downloads=D:\Downloads"
```

### 独立 AI 客户端 token（ADR-0057 P1，推荐）

生产/受信执行端应使用独立 AI 客户端 token，而不是管理员 Bearer：

```powershell
# 在服务端本机（PC/NAS）创建；明文 token 只输出一次，不写日志/文件/数据库
cd server
go run ./cmd/qimeng ai-client create -config <config.yaml> -label ai-executor -scopes read,author.write -device-ids phone-main
# list 查看公开信息（不含 token/hash）；rotate 轮换后旧 token 立即失效；revoke 撤销
go run ./cmd/qimeng ai-client list -config <config.yaml>
go run ./cmd/qimeng ai-client rotate -config <config.yaml> -id <clientId>
go run ./cmd/qimeng ai-client revoke -config <config.yaml> -id <clientId>
```

把 create/rotate 输出的 token 放进执行端环境变量（变量名不变）：

```powershell
$env:QIMENG_API_TOKEN = "<ai-client-token>"
```

服务端先验管理员会话、未命中再验 AI 凭据，因此同一套工具无需改代码即可切换；管理员 Bearer 仍可全权使用，但不应长期下发给模型。AI 客户端按 scope 受限：
- 只读工具需要 `read`（维护/研究域使用 `maintenance.read`/`research`）；
- 写工具按域授权：`author.write`、`asset.author.write`、`media.organize`、`maintenance.write`、`asset.upload`/`asset.write`/`asset.delete`/`trash.restore`/`library.write`；删除/合并需 `author.destructive`；
- 未映射的写请求默认 403 `FORBIDDEN_SCOPE`；可用 `-scopes` 逗号列表显式收窄（未知 scope 创建时报错）；
- AI 写请求会写入 `ai_audit`（含被拒绝的），审计失败不阻断业务；管理员请求不写；
- 撤销/轮换在服务端进程缓存 TTL（约 5 秒）内生效；本地管理命令先跑幂等 migration，不需要停服。

scope 与强制矩阵的权威说明见 [SECURITY「独立 AI 客户端凭据」](../../docs/SECURITY.md#独立-ai-客户端凭据scope-与审计adr-0057-p1p22026-11-08) 与 [ADR-0057](../../docs/adr/0057-AI客户端凭据与细粒度权限模型.md)。2026-11-08 起同时提供管理员会话专用的 HTTP 管理端点（`/api/v1/ai-clients*`、`/api/v1/ai-audit`，AI token 一律 403）；本地 CLI 继续可用。

## 本地文件、逻辑存储与 fileRef

本地文件能力与 Go 业务 API 的边界：

| 对象 | 允许方式 | 禁止 |
| --- | --- | --- |
| 未入库文件（下载/待整理） | 在显式授权的读/写根内直接搜索、哈希、抽帧、拼图、复制、命名整理 | 绕过授权根、删除源文件、默认覆盖、写入仓库源码树 |
| 已入库资产（索引/作者/标签/业务关联/正式媒体路径） | 现有 Go `/api/v1` 正式工具（计划→确认→执行→回读） | 本地工具直接写 SQLite/TXT、直接改库内文件或建立第二份业务事实 |

`files.storages` / `files.search` 只做未入库文件的发现；它们不是全盘搜索，也不替代
`asset.*` / `author.*` / `media.organize.apply`。搜索有界：默认每页 20、上限 50，
单次扫描最多 20000 个目录条目，递归深度上限 8，默认跳过符号链接/junction/隐藏项；
`truncated`/`scanned.scanLimitReached` 必须为真时才表示结果不完整。当前 cursor 无状态，每页会重新有界扫描并排序（不建索引/缓存）；超大目录应先收窄 storage/query/extensions，不要依赖连续翻页遍历全部文件。

推荐流程（不把物理路径交给模型）：

```text
1. files.storages                          → 取 storageId / writable
2. files.search {storageId, query, ...}    → 候选 + fileRef + relativePath + nextCursor
3. media.probe / file.hash {fileRef}       → 复用已定位文件（也可在 recipe 中引用）
4. 需要写入时：media.transfer {sourceFileRef, target}（target 必须是写根内路径）
```

- `fileRef` 自描述、无落盘索引：编码 storageId、相对路径、size 与 mtime；解析时重新
  校验 storage 配置、相对路径规范化、根内约束、存在性与 size/mtime。删除/替换/修改后
  返回 `FILE_REF_STALE`，重新 `files.search` 即可；伪造/越界返回 `FILE_REF_INVALID`，
  storage 未配置返回 `FILE_REF_UNAVAILABLE`。
- `fileRef` 不能绕过写授权：读只需要 storage 配置；写仍要求目标存储根在
  `QIMENG_AI_WRITE_ROOTS` 内。原 `path` 参数完全兼容，不要求一次性迁移。
- `research.media.probe` 接受 `files`（绝对路径）与 `fileRefs` 二选一或合并；fileRef
  输入在返回摘要中以 `<fileRef:N>` 占位，不回显解析后的物理路径。
- 原语与工具共用同一策略：`QIMENG_AI_READONLY`、`QIMENG_AI_DISABLED_TOOLS`、
  `QIMENG_AI_GRANTED_PERMISSIONS` 在调用前强制检查。`media.contact_sheet` 是派生图
  （`local.files.write`，无需确认）；`media.transfer` 需要
  本次运行已通过人工 gate。默认不覆盖、不删除源；复制后回读大小与 SHA-256。
- `media.probe` 仅在**含 `frames`** 时抽帧写盘，此时按 `local.files.write` 与写根
  强制检查；纯元数据/dHash 查询保持只读。只读模式下媒体缓存写入也关闭，避免
  “声明只读、实际写缓存”。
- `media.transfer` 先判断源/目标是否同路径、硬链接或同一底层文件，命中一律
  `SOURCE_TARGET_SAME`（`overwrite=true` 也不能绕过）；覆盖时先写同目录临时文件、
  校验后原子替换，失败保留旧目标并清理临时文件；恢复时只对“目标存在且内容一致”
  幂等跳过。
- Gate 只授权其后的具体步骤（显式 `authorizes`，否则到下一道 gate 之前）；恢复时
  核对记录范围，范围变化拒绝续跑；条件跳过的 gate 沿用此前已完成 gate 的授权，
  保持既有 recipe 流程。一次 `--yes` 仍只通过一个门禁。
- recipe 恢复：`partial`/`failed` 统一停止后续写入并保留 artifact 中的成功/失败项；
  恢复时校验已完成/部分完成产物的 bytes/SHA-256；上次停在副作用步骤（`running`）
  时返回 `RECIPE_STEP_UNCERTAIN`，要求回读/人工核对后新建运行；工具或原语版本变化
  返回 `RECIPE_STATE_VERSION`。`partial` 续跑会跳过已成功的 transfer 目标，只重试
  失败项。

隔离合成测量（`python -X utf8 tools/ai_maintenance/measure_locator.py --json`，60 个文件/
3 层/同名干扰项/真实 1 秒 mp4）：路径式基线 5 次调用、返回 1799 字符、暴露 2 次物理
绝对路径；fileRef 流程 3 次调用、1447 字符、0 次绝对路径暴露；两条流程均正确定位并
完成 `media.probe`（`scanStatus=ok`）。重复 probe+hash 的载荷 508→546 字符（fileRef
字符串比短路径长），收益在调用次数、绝对路径隐藏与跨步骤复用，而不是重复载荷本身。
以上为合成环境实测，不代表所有目录规模或 token 比例。

## 研究产物 artifactRef（2026-11-14）

`research.media.probe` 与 `research.work` 为抽帧、研究 JSONL 与完整研究证据发布
`artifactRef`（`a1_<32hex>`）。它与 `fileRef`（输入文件）、`resultRef`（完整结果
续读）、`planRef`（完整计划）语义分开，**不是文件写入或计划执行授权**：

- **存储与绑定**：复用 `QIMENG_AI_STATE_DIR` 下同一 model-output 状态根、HMAC
  密钥、跨进程锁与原子发布；绑定 API origin/凭据摘要、平台/工具契约/规则版本、
  来源工具、授权根、相对路径、大小、SHA-256、MIME、标签、来源步骤和有效期。
  清单不含绝对路径、token 或原始大载荷。
- **发布**：只接受 `QIMENG_AI_MEDIA_ROOTS`/`QIMENG_AI_READ_ROOTS`/
  `QIMENG_AI_WRITE_ROOTS` 与仓库忽略工作根内的普通文件；拒绝目录、链接/
  junction/reparse、越界和超限文件。默认 TTL 24h，单 artifact ≤32MiB，清单最多
  256 个，私有副本合计 ≤64MiB；过期清理有界。
- **读取**：`platform.artifact.read` 是唯一模型入口（只读、纯本地、permission=read）。
  文本按字节偏移分页，单页 ≤12KiB，返回 `nextOffset/truncated`；图片默认只给
  元数据，`includeContent=true` 时有界返回 ≤2MiB base64，MCP 适配为标准 image
  content 块。读取时重新核对实例/凭据/版本、HMAC、TTL、根授权、路径与文件
  size+SHA-256；替换/篡改/过期/跨上下文/根移除分别返回稳定错误码。
- **接续**：`research.media.probe` 返回 `frameRefs[].artifactRef` 与
  `artifactRefs`；帧引用可直接传给 `research.image.search`（yandex 的
  `artifactRef`）或 `research.lens`（`artifactRef`），jobs JSONL 用 `jobsRef`。
  `research.work` 还返回完整证据的 `evidenceRef`。probe 只发布 `media-probe.jsonl`
  明确列出的帧，不枚举调用方指定目录内的其他文件；文本读取使用同一 fd 完成
  fstat/SHA-256 校验与分页，避免校验后被链接替换。模型不需要知道物理路径，也不能
  因为引用合法而读取未发布的任意文件。

## 可信端任务恢复与预算续期（admin task）

未决写入与持久预算的正式管理入口只在可信执行端 CLI，不注册为 MCP 工具：

```powershell
# 只读查询：调用数/期限/未决项最小定位信息（不回显 token、完整请求或媒体路径）
python -X utf8 tools/ai_maintenance/cli.py admin task status --task-id <taskId> --state-dir <stateDir>
python -X utf8 tools/ai_maintenance/cli.py admin task list --state-dir <stateDir>

# 按原操作身份回读后核销；只有 confirmed_applied / confirmed_not_applied 才解除对应预留
python -X utf8 tools/ai_maintenance/cli.py admin task reconcile --task-id <taskId> \
  --state-dir <stateDir> --request-hash <sha256> --evidence-json '{"assetId":"<id>"}' --confirm

# 可信端授权后提高预算上限；保留 calls/observations/pending/startedAt，不清零
python -X utf8 tools/ai_maintenance/cli.py admin task renew --task-id <taskId> \
  --state-dir <stateDir> --max-calls 200 --max-seconds 1800 --confirm
```

- 持久账本按 `(taskId, apiBase, 凭据摘要)` 隔离；同一 taskId 在不同实例/凭据下是
  不同账本。状态只保存白名单、有界的最小操作定位信息（如 uploadId、assetId+
  planFingerprint、authorId+expectedRevision、jobId/step），不保存绝对路径、
  token、完整 plan 或大载荷；内部回读所需的相对媒体名/目录不回显到模型可见的
  `executorBudget`/预算摘要。
- 回读只发 GET：upload 查询会话/资产、author profile revision、asset
  authors/tags/fileName、maintenance job/step/artifact。任何 HTTP/网络/解析失败
  或证据不足都返回 `uncertain` 并保持写入阻断，不把“查不到”当已执行。重复核销
  幂等；并发核销只有一次成功；跨任务/实例/凭据不能核销。
- `renew` 只允许提高上限（绝对上限 10000 次/86400 秒），保留已用计数、重复观察、
  未决项与开始时间；不因 resume 自动清零或恢复过期授权。`--authorization-file`
  可选，提供时要求合法有效期/实例且 allow 明确包含 `{"tool":"budget.renew"}`。

## 可移植分发与依赖检查

`tools/ai_maintenance/package.py` 生成可从仓库外空目录运行的最小工具包（工具核心、
recipes、rules、OpenAPI 快照、可选 research_kit、安装说明与逐文件来源清单），
不打包数据库、真实媒体、凭据或 Go 业务实现：

```powershell
python -X utf8 tools/ai_maintenance/package.py build --out <空目录>
python -X utf8 tools/ai_maintenance/package.py verify --bundle <bundle>
python -X utf8 tools/ai_maintenance/package.py doctor --bundle <bundle>
```

完整布局、清单字段、基础/可选依赖分级、启动/停止、凭据撤销与升级/回退说明见
[分发与接入说明](../../docs/AI_PLATFORM_DISTRIBUTION.md) 与包内 `INSTALL.md`。
`doctor` 缺基础依赖（Python/API 配置）exit 2，缺 Node/ffmpeg/ffprobe/browser
等可选研究依赖只 warning 并明确能力不可用；`--online` 只 GET healthz/readyz。

## 版本与兼容

| 版本 | 含义 | 变化时的影响 |
| --- | --- | --- |
| `platformVersion` | 工具包发行版本 | 新增/修复工具；不单独使计划失效。 |
| `toolContractVersion` | 工具 ID/Schema/错误语义契约 | 变化后旧计划被拒绝（`PLAN_VERSION_MISMATCH`）。 |
| `rulepackVersion` | `rules.json` 规则版本 | 规则变化后旧计划需重新 prepare。 |
| `openapiSha256` | OpenAPI 原始字节指纹 | 仅来源/构建追踪；**不单独决定工具失效**。 |

每个工具按自己声明的「端点 + 方法 + 请求 schema/必需字段 + 参数」独立核对：
supported / unavailable / incompatible / planned。OpenAPI 中「路径存在」不等于
工具可用；无关 API 字段变化不会让全部工具失效。

## CLI

### 兼容的只读子命令（参数/JSON/退出码保持旧契约）

```powershell
python -X utf8 tools/ai_maintenance/cli.py health [--ready]
python -X utf8 tools/ai_maintenance/cli.py libraries
python -X utf8 tools/ai_maintenance/cli.py assets [--page N | --cursor C] [--limit N] [--q TEXT]
python -X utf8 tools/ai_maintenance/cli.py authors [--page N] [--size N]
python -X utf8 tools/ai_maintenance/cli.py author-profile --author-id <authorId>
python -X utf8 tools/ai_maintenance/cli.py author-sources --author-id <authorId>
python -X utf8 tools/ai_maintenance/cli.py research context|provider|lens ...
```

`assets` 的 `--page` 只是按 `nextCursor` 顺序取页，不向服务端发送 `page` 参数；
`authors` 的 `--page/--size` 沿服务端游标取页，默认只返回一页20条。research 默认人读摘要，全局 `--json`
（子命令前后都可）输出原始 JSON。

### 通用机器可读入口

```powershell
python -X utf8 tools/ai_maintenance/cli.py version
python -X utf8 tools/ai_maintenance/cli.py tools list --json
python -X utf8 tools/ai_maintenance/cli.py tools show author.profile.update
python -X utf8 tools/ai_maintenance/cli.py tool call author.profile.read --input-json '{"authorId": "<authorId>"}'
python -X utf8 tools/ai_maintenance/cli.py tool call author.profile.prepare --input-file plan-input.json
```

### 任务卡与可执行 recipe（优先入口）

不需要先读项目文档：先取精简任务卡，按卡上的步骤/输入/门禁执行；执行到某步
再按需查看该工具 Schema。

体积与效果边界：原 2–4KB 是目标而非硬限额；2026-11-13 五张内置卡的紧凑 JSON
为 1,975–5,909 UTF-8 字节，完整 MCP 清单为 45,295 字节。按需入口已有实现，但
这是优化前快照；2026-11-14 已实现展示预算、服务端分页与续读，实际验收状态见 HANDOVER。历史证据集中在
[平台任务书 §1.5](../../docs/AI_PLATFORM_TASKBOOK.md#15-当前-ai-api-的效果上下文与待补验收2026-11-13)。

```powershell
# 1) 列配方 / 看任务卡（默认紧凑 JSON，不加载完整规则包）
python -X utf8 tools/ai_maintenance/cli.py recipes list
python -X utf8 tools/ai_maintenance/cli.py task author.discover

# 2) 执行：只读步骤先跑，遇到人工门禁停下
python -X utf8 tools/ai_maintenance/cli.py run author.discover --input-file input.json
# 3) 人工核对产物后，同一 --state-dir 带 --yes 通过“下一个”门禁；多门禁需重复确认
python -X utf8 tools/ai_maintenance/cli.py run author.discover --state-dir <runDir> --yes
```

内置配方（5 个）：
- `author.discover`：未知作者——抽帧/Lens → 搜索/查重 → `author.create` → candidate 档案 → 关联 → 回读
- `author.profile`：已有作者补档案
- `work.research`：单图/视频只读作品研究（零业务写入）
- `media.ingest`：正式上传入库（源摘要计划 → 确认 → 流式入库与回读）
- `media.batch`：内容扫描 → 拼图目检 → 命名/转移 → 回读

工作流补充（2026-11-15 实际批次后固定）：
- `media.scan` 的 `contactSheets` 覆盖所有图片/视频分组（含单文件），不再只覆盖重复组；按日期/名称前缀生成，供全批目检。
- `asset.upload`/`media.transfer` 只写文件，**不会自动建立作者关联**；normal 库上传/转移后需对目标资产调用 `asset.authors.prepare → apply`（权限 `asset.authors.write`，维护作者 TXT 作品行）。COS 作者由目录扫描派生，不走该关联工具。
- 上传的 `fileName` 必须是已确定的库命名 `{出处}  {角色} {作品编号}.ext`（组图页再加 ` ({页码})`），**不得直接沿用源文件原名**；`media.ingest` 的确认门禁会复核。未识别作者的作品必须关联库内既有常规作者 `其他搁置`，不得让新上传资产保持零作者。
- `media.batch` 的启动权限检查按输入条件过滤确定不会执行的步骤（依赖 `$steps/$run` 输出的条件仍保守计入）；只做扫描/拼图时需要 `read` 与 `local.files.write`，不要求 `media.organize`。
- MCP 交互会话默认预算 100 次/900 秒（`QIMENG_AI_MAX_CALLS`/`QIMENG_AI_MAX_SECONDS`）；长批次建议用 CLI/recipe（每进程独立会话）或显式提高预算。`TASK_BUDGET_EXHAUSTED` 的 details 现含 `seconds`/`maxSeconds`/`reason`。

执行器把每步产物写到 `<runDir>/artifacts/*.json`（含 sha256），模型只拿到有界摘要；
写入步骤必须先过 gate 再带 `--yes`；一次 `--yes` 只通过下一个门禁，工具自身仍校验 plan 指纹与 confirm。配方是数据：
新增编排只加 `recipes/*.json`（必要时加一个原语），不改 CLI/MCP。

`tool call` 成功输出 `{"tool","toolVersion","status":"ok","result":...}`；写入工具
的结果含 `planFingerprint`/`idempotencyKey`/`steps`/`readback`。`--input-json -`
或 `--input-file -` 从 stdin 读取。

### 精简目录与按需发现（工具数增长时优先）

工具数量增长后，不建议把完整规则包和全部工具 Schema 一次性塞进模型上下文。
平台提供三层按需发现，CLI 与 MCP 共用同一注册表/执行器：

```powershell
# 1) 精简领域目录：工具 id/版本/摘要/状态/权限，不含 Schema（默认隐藏已废弃工具）
python -X utf8 tools/ai_maintenance/cli.py catalog
python -X utf8 tools/ai_maintenance/cli.py catalog --domain author --json
python -X utf8 tools/ai_maintenance/cli.py tools list --compact --json

# 2) 按任务/领域一次取相关工具、Schema 摘要、规则节、playbook 与权限
python -X utf8 tools/ai_maintenance/cli.py task-context --task media.organize
python -X utf8 tools/ai_maintenance/cli.py task-context --task author.cleanup --no-schemas
python -X utf8 tools/ai_maintenance/cli.py task-context --task backup.sync --max-tools 8

# 3) 按需取单个工具的完整 Schema/示例/规则摘录/Go API 依赖
python -X utf8 tools/ai_maintenance/cli.py tools show author.profile.prepare

# 4) 按需读取规则节，不加载完整 rules.json
python -X utf8 tools/ai_maintenance/cli.py tool call platform.rules --input-json '{"sections":["mediaNaming","permissions"]}'

# 5) 按需读取工作流模板（可选模板，不是唯一路径）
python -X utf8 tools/ai_maintenance/cli.py playbook --name media.organize
```

- 领域：author/media/research/backup/device/maintenance/system；目录按领域分组并给
  tools 扁平列表，toolCount/domains 由注册表实时计算。
- `platform.recipe`（任务卡）/ `platform.context` / `platform.catalog` /
  `platform.tool.describe` / `platform.rules` / `platform.playbook` 与业务工具同一
  dispatch、同一权限与禁用检查；MCP tools/list 可用 `QIMENG_AI_MCP_DOMAINS` 收窄，
  客户端也可调用元工具做分类发现。
- `platform.context` 只返回相关子集（默认最多 12 个工具），含工具版本、Schema 摘要、
  规则节摘录、playbook、示例、`permitted`/副作用/确认要求；不返回全量 rules/tools。
- 任务解析顺序：playbook 名 → 领域名 → 工具 ID/前缀 → 别名（`backup.sync` 等）；
  无法解析返回 `INVALID_INPUT`，不猜测。
- 惰性加载：注册表只保有 module:handler 引用，目录/状态计算不导入实现模块；首次
  执行/描述时才导入对应 tools_*.py / media_naming.py。实现模块缺失时工具状态为
  unavailable，执行返回 TOOL_NOT_IMPLEMENTED，不会假装成功。
- 权限与发现分离：catalog/describe 只声明权限；execute_tool 按
  QIMENG_AI_GRANTED_PERMISSIONS 或 rules.json toolConfig.grantedPermissions 在
  Schema/计划前强制拒绝（PERMISSION_DENIED），CLI 与 MCP 同一条路径。

### 退出码

| 退出码 | 含义 |
| --- | --- |
| 0 | 成功；apply 结果 `status=applied/already_applied`。 |
| 1 | 远程失败/HTTP 非 2xx、冲突、前置条件变化、回读不一致、apply 返回 partial/failed。 |
| 2 | 用法/参数/Schema/配置/能力不可用/未确认/未知或禁用工具/planned 工具。 |

错误输出结构化 JSON（`error` 稳定 code、`category`、`recovery`）；HTTP 错误为
`{status,error:"http_error",body,target}`，`target` 只有 host:port，任何输出不含 token。

## 本机直接入库（asset.ingest.local，2026-11-28）

**什么时候用 ingest.local**：媒体库与源文件**同机/同分区**（含内网挂载）时，入库
本质是「移动文件 + 建索引」。本地下载/整理好的目录直接用
`asset.ingest.local.prepare` → 确认 → `asset.ingest.local`，服务端同盘 `rename`
零拷贝并复用上传的入库管线（DB 行/视频探测/富化/`library.changed`/文件数指标）。

**什么时候用 upload**：手机 App、外网、跨设备，或源文件不在服务端读根可见范围内
（服务端只接受本机读根 `QIMENG_INGEST_LOCAL_ROOTS` 内的源）→ 继续
`asset.upload.prepare`/`asset.upload` 流式上传。两者索引结果一致，区别只在文件
如何进入库根。

**为什么本地不要上传**：本机已有文件时上传要多绕 HTTP 收流并边算摘要（3GB 约
2 分钟），还额外占用暂存空间与一份临时副本——这些开销在本机入库里都是白花的
（同盘移动即可）。这也是用户 2026-11-28 的明确取舍：上传只服务手机/外网/跨设备。

**边界与流程**：

- 源必须落在 AI 侧授权存储根 `QIMENG_AI_STORAGES`（与 `files.search` 同源）内；
  拒绝相对路径、`..`、符号链接/junction/reparse 段与解析逃逸；源不得位于任何媒体
  库根内（库内文件走 `media.organize`/`asset.rename`/回收站）。
- 服务端另有独立读根 `QIMENG_INGEST_LOCAL_ROOTS`（环境变量）；未配置时端点一律
  403 —— AI 侧授权不能替代服务端配置。
- 单次上限 50 个文件 / 64 GiB（`MAX_PATHS_PER_CALL`/`MAX_TOTAL_BYTES`）；更多分批，
  `already_present` 可安全重跑。
- `prepare` 只读并给出每个文件的目标相对路径、字节数、源时间与预期状态
  （`move`/`already_present`/`conflict`/`unknown`）；不做全文件哈希（那会把毫秒级
  入库变回分钟级），摘要由服务端在复制/幂等比对路径计算并回传。
- 请求超时预算：60s 基础 + 每 GiB 60s（不足 1 GiB 按 1 GiB 计），封顶 600s；声明的
  `timeout_seconds` 取封顶值（MCP/CLI 外壳按 max(默认120, 声明+25) 放行），跨分区大
  文件不会被默认 20s 客户端超时打断，也不会「客户端先超时、服务端还在复制」。
- `apply` 重新核对库根与每个源（大小/时间/摘要），逐文件 POST，然后用返回的
  `assetId` 逐个 `GET /assets/{id}` 回读库/`relPath`/`sizeBytes`；不一致即
  `READBACK_MISMATCH`，不静默成功。任何失败都在 `details.completed` 带已完成文件的
  `{assetId,status,relPath}`，供按 assetId 回读而不是整批重传。
- 目标同名同内容 → `already_present`（源不动，幂等成功），并用服务端回传的 `sha256`
  与本地源复算比对，不一致报 `CONTENT_MISMATCH`；不同内容 → `TARGET_EXISTS`
  （409，绝不覆盖）。`status=ingested` 但源仍在原位（跨分区删源失败）报
  `SOURCE_NOT_REMOVED`：资产已入库，不要重复入库，确认后手工清理源。
- 本通道不删除库内资产。
- 文件名取源文件名：本工具不改名。要正式编号命名时先在源侧命名，或入库后用
  `asset.rename.prepare`/`asset.rename.apply` 精确改名。
- 错误码：`NOT_IN_STORAGE_ROOT`、`SOURCE_IN_LIBRARY_ROOT`、`TARGET_EXISTS`、
  `LIBRARY_NOT_FOUND`、`API_UNAVAILABLE`、`STORAGE_UNAVAILABLE`、
  `SOURCE_NOT_REMOVED`、`CONTENT_MISMATCH`、`READBACK_MISMATCH`（规则节
  `ingestLocal` 有同口径说明）。401 鉴权/403 scope 等确定未写入的拒绝标
  `mutation_rejected`，不进入未决写入。
- 不新增权限门：两个工具复用 `asset.upload` 权限，仍受服务端 AI scope 约束；服务端
  硬不变量（库根内、不覆盖、不跟随符号链接）不变。

```powershell
qai tool call asset.ingest.local.prepare --input-json '{"libraryId":"<libId>","paths":["D:\\inbox\\合成 1.png"],"directory":"合成目录","operationId":"<持久化 UUID>"}'
qai tool call asset.ingest.local --input-json '{"planRef":"<prepare 返回的 planRef>","confirm":true}'
```

## 工具目录

2026-11-12 增量：platform/toolContract 1.5.0、rules 2026-11-12.1；新增 `asset.upload.prepare` / `asset.upload` / `library.scan` 和 `media.ingest` recipe。工具 permission `asset.upload` 对应服务端 `read`（库/资产回读）+ `asset.upload`；`library.write` 对应 `read` + `library.write`。服务端凭据必须另行签发，工具许可不代替 scope。

`qai task media.ingest` 返回上传任务卡，`qai run media.ingest --input-file <input.json>` 接受 `{"upload":{"libraryId":"<id>","operationId":"<持久化 UUID>","fileRef":"<files.search 返回值>","directory":"","fileName":"合成 1.png"}}`；也可用授权读根内的 `path` 代替 fileRef。prepare 绑定源摘要/时间和目标；人工 gate 后上传，回读 ID/路径/大小/时间。新操作须生成并持久化 operationId（UUID），本操作重试保持不变，另一次独立操作使用新 ID。同计划的稳定 uploadId 在七天完成凭据窗口内重放，不自动重试或换键；自动改名/源变化如实报错。直接上传已入库；扫描是已投放文件的另一条入口，不能把 accepted 当 completed。备份导入仍未封装，scope 为独立的高风险 `backup.restore`。

命名规划/校验引擎 1.1.0、plan schema 2：图片与视频独立续号，类别进入指纹；补图不跨类别读取页数，混合类别的单组拒绝，旧计划需重建。全目录占用检查不变。图片各扩展名及动图共用图片序列。

云端新增 `AI API 隔离真实服务闭环`：同 revision 的临时 Go 服务、受限 AI token 与真正 stdio MCP 子进程，验证上传重放/回读、作者确认/revision、权限/只读拒绝、租约围栏与 recipe gate/恢复。没有显式 `QIMENG_TEST_SERVER_BINARY` 时该集成测试跳过，不回退 8420；执行结果以实际 CI 为准，不能用测试存在宣称已通过。

工具数较多时先用 catalog 取精简领域目录，再 tools show <id> 按需取完整 Schema/示例/
规则摘录；tools list --json 保留完整清单（MCP tools/list 同源）。这里是用途摘要。

| 工具 | 状态 | 说明 |
| --- | --- | --- |
| `project.context` | supported | 规则包/版本/工具状态（纯本地）。 |
| `health.check` | supported | healthz/readyz。 |
| `library.query` / `asset.query` / `author.query` | supported | 有界分页查询。 |
| `author.profile.read` / `author.sources.read` | supported | 读档案/来源区。 |
| `maintenance.inventory` / `maintenance.status` | supported | 只读清点与任务账本查询（不领取/不执行）。 |
| `research.context` / `research.provider.query` / `research.lens` | supported | 研究网关（服务端默认关闭，Lens 需本机 sidecar）。 |
| `author.profile.prepare` | supported | 只读生成档案计划（revision、人工字段保护、影响预览）。 |
| `author.profile.update` | supported（需确认） | 按计划完整 PUT + revision 并回读；409 不覆盖。 |
| `author.cleanup.prepare` | supported | 只读候选/显式动作清点与计划指纹；零关联不能单条件删除。 |
| `author.cleanup.apply` | supported（需确认） | 删除/改名/原子合并，逐项回读；失败保留已执行步骤。 |
| `author.merge` | supported（需确认） | confirm=false 出计划；confirm=true 校验指纹后 POST /authors/merge。 |
| `asset.authors.prepare` / `asset.authors.apply` | supported（apply 需确认） | 资产作者关联替换；校验库 `capabilities.authorAttach`。 |
| `media.organize.prepare` / `media.organize.apply` | supported（apply 需确认） | 两种 prepare 模式：`scan` 只读内容扫描（md5/可选 dHash64/视频时长+分辨率+抽帧 → 对齐/最大文件去重/序号延顺/contact sheet 计划，扫描根需 `QIMENG_AI_MEDIA_ROOTS`）；`libraryId+groups` 生成组图命名计划。apply 只执行已绑定库的命名计划（计划指纹+前置文件名指纹+并发锁+逐步 move+回读），本地 scan 计划的受控合并仍为 planned。 |
| `maintenance.claim` / `heartbeat` / `step.record` / `artifact.record` / `complete` | supported | 外部 AI 执行器控制面（ADR-0058）：领取租约/fencing token、续租、幂等步骤、工件元数据、终态回传；409 统一映射 `LEASE_LOST`（Phase 1 按 D-02 冻结保留）。 |
| `research.image.pipeline` / `research.image.search` | supported | research_kit 适配：Lens→Yandex→SauceNAO 阶梯与单工具调用，只返回退出码/产物/有界摘要。 |
| `files.storages` / `files.search` | supported | 本地文件发现：授权 storage 枚举、有界搜索、分页与不透明 `fileRef`；只读、不返回物理绝对路径。 |
| `asset.ingest.local.prepare` / `asset.ingest.local` | supported（apply 需确认） | 本机/同分区直接入库：源在 `QIMENG_AI_STORAGES` 根内、不在库根内，单次 ≤50 文件/64GiB；apply 逐文件 POST ingest-local 并按 assetId 回读；`already_present` 幂等、不同内容 409 不覆盖；外网/手机/跨设备仍用 upload。 |
| `research.author.probe` / `research.media.probe` / `research.avatar.fetch` | supported | fxtwitter/kemono 公开字段、ffprobe 抽帧、头像下载；算法在 `../research_kit/`；`research.media.probe` 支持 `fileRefs` 并发布 `frameRefs`/`artifactRefs`。 |
| `trash.list` / `trash.restore` | supported | 回收站只读列表与恢复（需 confirm、前置检查与回读）。 |
| `asset.trash` / `asset.tags.replace` | supported | 删除一律进回收站（回读 404）；标签整体替换（读详情出计划、确认指纹、回读）。 |
| `research.work` | supported | 单图/视频只读作品研究：path/fileRef/artifactRef 三选一，nameHint 可选；抽帧/dHash、Lens/provider 弱线索、候选/作品来源/证据/排除/未解决条件；研究阶段零业务写入，候选恒 unconfirmed。 |
| `platform.artifact.read` | supported | 按 artifactRef 分页读研究产物；文本 ≤12KiB/页、图片可有界 image content；只读、纯本地，不是文件写入或计划授权。 |
| `platform.context` / `platform.catalog` / `platform.tool.describe` / `platform.rules` / `platform.playbook` | supported | 按任务/领域取相关工具、Schema 摘要、规则节、示例与 playbook；精简领域目录；按需工具 Schema/示例/规则摘录；可选工作流模板（纯本地、只读；不写业务数据）。 |

## 计划与受控写入

固定流程：**查询现状 → 生成计划 → 校验前置 revision/版本/授权 → 确认 →
正式 API 执行 → 回读 → 结构化报告**。

```powershell
# 1) prepare：只读生成计划（含 fingerprint/idempotencyKey/影响/前置摘要）
python -X utf8 tools/ai_maintenance/cli.py tool call author.profile.prepare \
  --input-json '{"authorId":"<id>","changes":{"homepageUrl":"https://example.com/a","status":"candidate"}}'

# 2) 人工核对 plan（protectedFields、changes、impact、expectedReadback）

# 3) update：把上一步返回的 plan 原样放进 apply 输入，并 confirm=true
python -X utf8 tools/ai_maintenance/cli.py tool call author.profile.update --input-file apply-input.json
```

- 计划不含生成时刻，相同现状与输入生成相同指纹；apply 重新计算并比对指纹与版本，
  伪造/过期计划直接拒绝（`PLAN_FINGERPRINT_MISMATCH`/`PLAN_VERSION_MISMATCH`）。
- 人工已填字段默认列入 `protectedFields` 不写入；确实要覆盖时显式
  `allowProtectedOverwrite=true`。服务端无法区分「人工清空」与「从未填写」，
  空值补填需证据判断。
- apply 先重新读取现状（profile revision、作者快照、资产作者集合、目录文件名摘要），
  变化即 `CONFLICT`/`PRECONDITION_FAILED`，不静默覆盖、不盲目重试。
- 删除/合并不可撤销；执行前导出 v2 备份，失败时保留已执行步骤与回读结果。

## 安全边界

- 业务写工具全部走正式 `/api/v1`，禁止直连 SQLite/TXT、绕过领域服务或客户端拼事务；
  本地文件原语只写 `QIMENG_AI_WRITE_ROOTS` 内的未入库文件/派生图，不写业务数据，
  也不直接改已入库资产。默认不覆盖目标、不删除源文件。
- 本地读写根默认拒绝：读根/写根分离，storage 配置本身是读授权；仓库源码树仍拒绝。
  写路径的根以下链接/junction/reparse 段、`..` 逃逸与控制字符一律拒绝；复制后回读
  目标仍在写根内且 size/SHA-256 一致。
- token 只来自 `QIMENG_API_TOKEN`；CLI/MCP 参数中不允许出现 token，输出/错误/日志
  不回显 token（上游错误体也按 token 兜底脱敏）。
- 未确认计划不得执行；`QIMENG_AI_READONLY=1` 或 `rules.json` `toolConfig.readOnlyMode`
  可在本地一刀关闭全部副作用工具与原语。
- 8420 真库禁止测试写入；测试只用临时目录、合成数据与 127.0.0.1 stub。
- **权限与发现分离**：catalog/describe 只声明权限；`execute_tool` 与原语策略在
  Schema/计划/远程请求/文件操作之前按 `QIMENG_AI_GRANTED_PERMISSIONS`（或
  `rules.json` `toolConfig.grantedPermissions`）强制拒绝未授权工具/原语
  （`PERMISSION_DENIED`）。未配置时默认仅授予 read；生产执行器
  应显式收窄并审计。看见工具≠有权执行，CLI 与 MCP 走同一检查。
- **受限凭据（ADR-0057 P1 已实现）**：服务端新增独立 AI 客户端凭据与 scope 强制（`qimeng ai-client` 本地管理、`ai_audit` 写审计）。生产执行端应使用 `-scopes` 收窄的 AI token，而不是管理员 Bearer；未映射写请求默认 403，删除/合并/恢复需各自高风险 scope。工具层隐藏 token 仍不能阻止“执行环境直接调 Go API”：管理员 Bearer 仍是全权凭据，只注入可信执行端进程环境、不下发给模型，AI 写入只用于受信本机维护；模型侧可见的只是工具声明。剩余边界与路线见 [Go API 缺口与 AI 客户端权限模型](../../docs/AI_PLATFORM_API_GAPS.md)、[ADR-0057](../../docs/adr/0057-AI客户端凭据与细粒度权限模型.md)、[SECURITY](../../docs/SECURITY.md#独立-ai-客户端凭据scope-与审计adr-0057-p1p22026-11-08)。
- 本机沙箱若限制系统临时目录/目录权限，测试临时目录放在被忽略的
  `tools/ai_maintenance/.test-temp/`。

## MCP stdio 适配器

`mcp_server.py` 以 JSON-RPC 2.0 over stdio 暴露同一注册表：

- 方法：`initialize`、`notifications/initialized`、`ping`、`tools/list`、
  `tools/call`、`notifications/cancelled`（尽力取消）；未知方法 `-32601`，
  未知工具/非法参数 `-32602`，超时 `-32001`，取消 `-32800`。
- `tools/list` 的 `name/description/inputSchema` 与 CLI/注册表完全一致；
  `tools/call` 返回 `content[0].text`（结构化 JSON 文本）+ `structuredContent` +
  `isError`，业务失败（如未确认/planned/工具错误）以 `isError=true` 返回，
  协议错误以 JSON-RPC error 返回。`platform.artifact.read` 的
  `includeContent=true` 图片结果额外返回标准 `{"type":"image",...}` 内容块；
  元数据仍保留在文本/结构载荷中，base64 不重复写入 `structuredContent`。
- 不注册任意 shell/Python/文件执行工具；不新增写入通道；写工具仍走计划/确认/
  执行/回读。
- 远程 HTTP/网络/响应错误沿用 CLI 的结构化字段（HTTP 为 status/error/body/target），
  在 MCP 中标记 isError=true；保留服务端错误码与脱敏正文，不统一吞为 INTERNAL_ERROR。
- token 由 MCP 服务进程继承环境变量，不出现在工具参数或响应中。
- 工具分类发现：默认full稳定列出全部已暴露工具，不要求动态刷新；显式lazy按任务/工具发布后通过标准list_changed通知；
  `full` 兼容模式返回全部工具与 `inputSchema`。任务开始时客户端可先
  调用 `platform.context`（task/domain）取相关工具、Schema 摘要、规则节与 playbook；工具较多时
  再调用 `platform.catalog`（精简领域目录）与 `platform.tool.describe` 取单个工具 Schema/
  示例，用 `platform.rules` 按需读规则节、`platform.playbook` 读可选模板；descriptor 附带
  `_meta.domain` 便于分组展示。MCP 调用独立线程执行、有副作用工具串行，调用期间仍处理取消通知。
- `QIMENG_AI_MCP_DOMAINS` 只收窄业务工具；全部 `platform.*` 与 `files.storages` 安全发现
  元工具始终可见，`tools/list` 与 `tools/call` 使用同一可见集合，不扩大执行权限。标准 MCP
  客户端通常会在初始化时加载完整 `tools/list`，因此**服务端过滤不能承诺减少客户端上下文**；
  真正的按需加载来自客户端主动调用 `platform.context` / `catalog` / `recipe`。
- `initialize` 的 instructions 已提示“先 platform.context / catalog 后 describe”的发现顺序、
  fileRef 失效需重新搜索，以及权限边界。

### MCP 客户端配置示例（占位符，不含真实 token）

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

### 在 ZCode 添加（先只读）

按 [ZCode 官方 MCP 文档](https://zcode.z.ai/cn/docs/mcp-services)，进入「设置 → MCP 服务器 → 新建 MCP 服务器」：选择需要使用的用户/工作区作用域，名称 `qimeng-ai`，类型 `stdio（本地命令）`；命令 `python`，参数采用上面的绝对脚本路径（替换项目目录）。也可在「完整配置」模式粘贴上述 JSON，展开环境变量填入当前绮梦地址和专用只读凭据，然后启用。若 Python 不在该应用的 PATH 中，命令改为已安装 Python 3.13 的完整路径。

绮梦凭据与 Telegram BotFather token 不同，不能互填。由管理员用现有服务端二进制的 `ai-client create -config <当前配置文件> -label zcode-readonly -scopes read` 签发凭据，再在本机界面填写一次返回的 token；配置须指向当前服务实例的数据目录，不能误建另一实例。这里不自动签发真实凭据、不修改 ZCode 配置；示例只用于只读接入，不表示已允许自动整理或删除。

启用后新开/重连会话，先让 Agent 读取 `platform.catalog`，再列出媒体库以验证实际连接。通过 Telegram 操作时，选用配置了该 MCP 的同一工作区；是否正确透传工具以实际 ZCode 会话验证为准。尚未完成 ZCode 真实接入验收，不把配置示例当作兼容认证。

**验证状态**：已在协议层用两个独立合成客户端（完整 stdio 帧序列 / 直接逐条
JSON-RPC）验证 initialize、tools/list、tools/call、ping、错误、超时、取消与脱敏；
2026-11-13 已用实际 Codex App Server 0.167.0-alpha.4.1 原生 MCP 客户端完成隔离接入核验：发现 51 个工具，31 次调用（23 正常、8 预期拒绝），覆盖只读查询、参数/未知工具、404、只读及 scope 拦截、合成作者计划确认/指纹拒绝/写后回读、同计划重放、重连及撤销后 401；8 个测试凭据均撤销，进程已清理。调用由当前实现者逐次选择、未启动额外模型 turn，不计为新 AI 无源码自然语言盲测；桌面 GUI 热挂载、ZCode/Claude、全部业务工具与 NAS 仍未验收。首次继承桌面定制 node_repl 配置的独立客户端启动失败，改用仅包含本次 MCP 的进程级配置后通过，未修改用户长期配置。证据与边界见 [HANDOVER](../../docs/HANDOVER.md) 当前记录；远程接入仍遵守隧道策略。

## 独立部署与升级

AI 平台以 CLI 与 MCP stdio 两种进程形态独立运行，不监听网络端口；配置、版本兼容、升级与运行边界见
[独立 AI 平台：部署、升级与运行边界](../../docs/AI_PLATFORM_OPERATIONS.md)。新增/废弃工具只改本包与规则，不需要三端发版。
可移植发行物用 `package.py build/verify/doctor` 生成和检查，布局、来源清单与最小接入
说明见[分发与接入说明](../../docs/AI_PLATFORM_DISTRIBUTION.md)。

## 测试与门禁

```powershell
python -m unittest discover -s tools -p 'test_ai_*.py'
python -m unittest discover -s tools -p 'test_import_creator_profiles.py'
python -X utf8 tools/check_docs.py
```

测试覆盖：分块解析行为（含描述块标量跳过）、合成 OpenAPI 变更只让相关工具降级、
版本/指纹稳定、工具列举/禁用/只读模式、输入 Schema 非法、计划指纹与版本校验、
人工字段保护、409 传播、清理多信号候选、原子合并指纹确认、资产作者关联、旧 CLI
合同、旧脚本转发统一实现、MCP 两客户端协议与脱敏、media.organize 端到端
（11 (1)..(4) 作品编号/页码、锁内执行、回读失败与篡改计划拒绝），以及扩展性回归
（精简目录不含 Schema 且显著小于完整清单、120 个合成工具仍有界、按需 describe/rules/playbook、
惰性模块加载与缺失模块降级、废弃/禁用工具、权限与发现分离、规则版本变化、24 路并发、
CLI/MCP 目录与完整 tools list 一致）。2026-11-08 批次另覆盖：备份导出 3MiB 流式
落盘（超过旧 2MiB JSON 上限）与摘要、覆盖/预算拒绝、设备 prepare→submit（multipart
capture）→status 与源文件漂移、执行器 200/204/409 LEASE_LOST 与 token 不落错误、
研究 argv/路径边界/超时/缺失脚本、回收站与标签计划-确认-回读。2026-11-10 批次另覆盖
本地读写根/链接与 reparse 拒绝、fileRef 生成/失效/替换、原语只读/权限/门禁、recipe
产物篡改与 running 步骤、规则一致性/MCP 元工具可见性、files.search 分页与状态维度。
全部使用合成数据与回环 stub；命名引擎自身另跑 `python -m unittest test_media_naming`。
2026-11-14 批次另覆盖 artifactRef 生命周期/越权/篡改/过期/替换/并发、`research.work`
纯素材研究与降级、可信端 reconcile/renew 与读回三态、可移植分发与仓外运行；新增测试
与既有回归统一由云端执行，实际通过数量与失败保留以 HANDOVER 和 CI 记录为准，不在
本地用“手动测试”替代。2026-11-28 批次（`test_ai_platform_20261128.py`，30 项）覆盖
本机直接入库：入参与数量/总字节上限、`..`/符号链接逃逸/库根内源拒绝、计划预期状态、
确认/指纹/实例、already_present 幂等、回读不一致、服务端 403/404/405/409/507 映射与
部分失败上报（合成文件 + 回环 stub，不移动真实媒体）。

## 外部执行器控制面

- `maintenance.claim/heartbeat/step.record/artifact.record/complete` 是外部 AI 执行器
  控制面（ADR-0058）的薄封装（Phase 1 按 `D-02` 冻结保留，Phase 5 `P5-3` 终审去留）：claim 返回 `leaseToken`、`leaseUntil` 与
  `completedSteps`（204 → `claimed=false`）；其余调用原样回传 `leaseToken`。
  **leaseToken 是 fencing token/能力凭据**：只在 claim 的工具结果出现一次，不得写入
  日志、任务记录、证据包或转发到其他模型上下文；工具错误只带 jobId/状态码，不回显
  token。服务端 409 `LEASE_LOST` 统一映射为稳定错误码 `LEASE_LOST`（退出码 1），
  不自动重领或重试旧 token；恢复时按 `completedSteps` 跳过已完成步骤。
- 原便携备份导出（`backup.export`）与跨端设备结果包（`device.apply.*`、`device.info/push/pull`）已在 2026-11-30 Phase 1 瘦身中退役；服务端热备与恢复统一走本地 SQLite 快照与 `qimeng-server restore-snapshot` CLI。

## 已测宿主兼容性

2026-11-14 原生 Codex App Server 0.167.0-alpha.4.1 实测：lazy 连接初始化为9项，
describe 后宿主列表仍为9项，未观察到动态刷新；现已把默认改为`full`，无需为该宿主额外配置。显式lazy只用于已验证支持刷新的宿主。full 在该宿主实测54项且查询成功；该数字是当时版本，增删工具后以注册表/目录实时计数为准（2026-11-30 Phase 1 瘦身后为54项），不把历史计数写成永久常量。服务端通知和通用
MCP传输的按需发现不代表每个宿主都会刷新；此兼容模式不能声称节省初始Schema上下文。

## 单文件精确改名

单文件按指定名称改名使用 `asset.rename.prepare` → `asset.rename.apply`（支持 `planRef`），
保留内部空格与扩展名，不追加作品编号；权限沿用 `media.organize`，调用已有 Go move API，
资产 ID 与常规作者关联回读一致，同计划重放不再写入。COS 文件名决定派生归属，此入口
明确拒绝 COS，沿用媒体整理流程。批量组图编号仍使用 `media.organize.*`，不改变领域公式。

## 研究工具包接入（research.*）

`research.image.pipeline/search`、`research.author.probe`、`research.media.probe`、
`research.avatar.fetch` 只做 research_kit 的适配，不复制识别算法：

- argv 始终是列表并以 `shell=False` 启动；stdin关闭，Windows不创建控制台窗口；工作目录固定仓库根（脚本默认缓存落
  `build/research-kit.local/`），子进程环境剔除 `QIMENG_API_*`，研究脚本拿不到服务端 token。
- 输入/输出路径必须是绝对路径；仓库内只允许被忽略工作根（`QIMENG_AI_RESEARCH_DIR`，
  默认 `tools/ai_maintenance/.work/research`，已忽略）。相对路径、源码树内路径直接拒绝。
- 子进程退出码0/1/其他分别报告ok/partial/failed，MCP对非零退出码设置isError，CLI/recipe沿用失败停止；诊断和已生成工件保留。
- 超时默认 300s、上限 900s（超时 kill 并按退出码 124 报告）；stdout/stderr 各捕获
  至多 256KiB，工具结果只返回退出码、产物 `{path,sha256,bytes}` 与有界摘要，不返回完整日志。
- 方法学与预算（Lens 优先 → Yandex → SauceNAO；Lens 8s 间隔、SauceNAO 4 次/30s 与日上限）
  以 [tools/IMAGE_RESEARCH.md](../IMAGE_RESEARCH.md)、[tools/AUTHOR_RESEARCH.md](../AUTHOR_RESEARCH.md)
  与 [research_kit/README.md](../research_kit/README.md) 为准；rules.json `research` 节只做摘要与引用。

## 回收站与标签

- `trash.list` 只读；`trash.restore` 需 `confirm=true`，先确认条目仍在回收站，恢复后
  回读条目消失（同名冲突由服务端自动改名，工具不猜测实际文件名）。
- `asset.trash` = `DELETE /assets/{assetId}`：删除一律移入回收站（非物理删除），需确认
  并回读 404；永久删除只走独立管理操作。
- `asset.tags.replace`：confirm=false 先读资产详情并返回带指纹的计划；confirm=true 需
  `planFingerprint` 一致、重新读取标签摘要后 `PUT /assets/{assetId}/tags` 并回读 tagIds。
  整体替换会刷新全部标签关联时间；不新建/删除标签池条目。

## 组图命名集成（media.organize.*）

`media_naming.py`（ENGINE_VERSION=1.0.0）负责：识别分组 → 每组一个作品编号
（同 family 现有最大编号+1，补图从现有最大页+1）→ 组内 `(1)..(n)` 页码 → 计划
指纹/幂等键/预览 → `validate_plan`（锁内双检）→ `plan_steps` → `readback_report`。

- `media.organize.prepare` 只读：有界翻页 `GET /assets` 取目标目录现状（最多
  20 页 × 200），生成计划与 preview；confidence 不足或未确认时 `needs_confirmation`。
- `media.organize.apply` 需 `confirm=true`：在 `instance+library` 级
  `SerializedLocks` 内重新取现状、核对计划指纹/前置文件名指纹、逐步
  `POST /api/v1/assets/{assetId}/move`、回读实际文件名；服务端同名自动改名
  （`基名 (2).ext`）按冲突终止，不得当作成功。锁超时/失效返回 `CONFLICT`，
  stale 锁不自动删除；锁文件只写 pid/时间/引擎版本。
- 本地受限沙箱若不能在新建目录写锁文件，请设 `QIMENG_AI_LOCK_DIR` 到可写目录；
  本地 apply 集成测试会把锁目录 patch 到工作区临时目录。

## 媒体批次内容扫描（M71：根目录对齐/最大文件去重/序号延顺/拼图核验/受控合并）

`media.organize.prepare` 的 `scan` 模式是**只读**内容扫描；命名执行仍走
`libraryId+groups` 模式与 `media_naming.py`，不复制第二套命名算法。

```powershell
$env:QIMENG_AI_MEDIA_ROOTS = "<授权媒体根1>,<授权目标根2>"
python -X utf8 tools/ai_maintenance/cli.py task-context --task media.organize
python -X utf8 tools/ai_maintenance/cli.py tool call media.organize.prepare \
  --input-json '{"scan":{"root":"<授权媒体根>","targetRoot":"<授权目标根>","perceptualLimit":100}}'
```

- 内容对齐：md5（精确）+ 图片 dHash64（ffmpeg 可选）+ 视频时长/分辨率/15·50·85%
  抽帧；文件名只作来源/批次/序列线索，不作为同一内容的证据。
- 去重：重复内容保留最大文件，其余只输出 `review_remove` 候选
  （`requiresConfirmation=true`、`safety=no-auto-delete`）；SFW/NSFW、v1/v2、
  P1/P2、4K/2K、voice/unblur 等变体不因感知相似互删；跨变体只有 md5 完全一致才
  列为候选并标 `variantMismatch`。
- 序号延顺：已有 `1 (1)..1 (3)` 时新变体建议 `1 (4)`；缺页保留、未确认不重排；
  `suggestedPages` 只作建议，真正命名仍由命名引擎执行。
- 根目录对齐：共同文件内容一致时 `suggestedCopies` 给出缺失项（本地 a b /
  文件夹 a b c → 补 c）；内容不一致时 `mergeAllowed=false`、`conflicts` 以最大文件
  为准并停止批量合并。
- 拼图目检：`contactSheets` 按组给序号/文件名/页码标签，供生成带标签拼图后逐张
  确认顺序/重复/变体。
- 边界：scan 根必须在 `QIMENG_AI_MEDIA_ROOTS`（或仓库忽略工作根）内；路径规范化
  后拒绝越界、`..`、盘符/UNC 与符号链接逃逸；扫描不写文件、不移动、不删除、不请求
  业务写入 API。本地 scan 计划的受控合并仍为 planned（`apply.status=planned`）；
  不得用脚本直接写 SQLite/TXT。

## 当前未实现（planned/未验证）

- v2 导入（`backup.import`）：分段导入与回滚仍走独立管理员流程，不向 AI 开放。
- 设备配对/设备证明与 Android 真机后台同步：Worker 源码已有并通过 JVM/编译检查，但未安装、未真机验收；工具只到 PC 登记/查询与手机侧领取，不宣称已应用。
- 标签池新建/删除、标签组、任意 SQL/文件/shell 执行、通用插件市场、远程 HTTP AI API。
- 服务端最小权限/受限凭据与独立执行端隔离已完成 P1（ADR-0057）与 P2（ADR-0058：管理员会话专属 HTTP 管理/审计、按客户端限流、执行器受控领取）；管理员 Bearer 仍可绕过工具层，生产执行端应使用 scope 收窄的 AI 客户端 token（见安全边界）。
