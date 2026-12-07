# CHANGELOG 历史归档：2026-11-08

> 第七百零五～七百一十九笔，完整原文迁入；现行状态见 HANDOVER。

## feat(server): 设备结果包服务端权威状态校验（2026-11-08 第七百一十九笔）

执行 AI：DeepSeek V4.1 Flash（主代理：合并/Go 权限/执行器/设备核验/集成；子代理：AI 工具平台、Android、文档）

- manifest 新增可选 `expectedState`（assets/authors/assetAuthorRefs/tags/assetTagRefs/viewEvents，非负整数；未知键/负数 400）；回传结果时服务端读库内绝对计数逐键比较，并核对 `deviceLocalHashes` 与登记段摘要（少报/不符记 `hashVerified=false`，不改变回传状态码）。
- 结果新增 `authoritativeState`/`expectedStateMatches`/`expectedStateDiff`/`hashVerified`；migration `0026_device_apply_verification` 只增 nullable `verification_json`，`result_json` 仍是幂等重放比较基准，相同结果重放不重算、不产生 409，旧行保持 NULL。
- 文档：`docs/api/device.md`、OpenAPI/SDK 由同批提交维护。验证：deviceapply/httpapi 定向测试（临时 SQLite、合成包）。未安装、未真机、未向真实库回传。

## feat(server): 维护任务外部执行器受控通道与 worker 恢复修复（2026-11-08 第七百一十八笔）

执行 AI：DeepSeek V4.1 Flash（主代理：合并/Go 权限/执行器/设备核验/集成；子代理：AI 工具平台、Android、文档）

- 新增 `POST /api/v1/maintenance/executor/claim`（无任务 204）与 `jobs/{id}/heartbeat|steps|artifacts|complete` 五个端点，scope `maintenance.execute`；服务端每次领取生成 fencing `leaseToken`（30–1800 秒，默认 120），暂停/取消/终态/租约过期/重领后旧 token 一律 409 `LEASE_LOST`，步骤/工件在租约事务内校验后写。
- claim 返回**完整** `completedSteps`（步骤详情仍限 50 条）；worker 恢复按完整已完成/跳过步骤名跳过，修复 >50 步任务重跑已完成步骤的副作用。
- 文档：`docs/api/maintenance.md` 与 OpenAPI/SDK 同批。验证：maintenance/httpapi 定向 `go test`。未跑全量/race/云端 CI，未接真实外部执行器或 NAS。

## feat(server): AI 客户端按客户端令牌桶限流（2026-11-08 第七百一十七笔）

执行 AI：DeepSeek V4.1 Flash（主代理：合并/Go 权限/执行器/设备核验/集成；子代理：AI 工具平台、Android、文档）

- 每客户端默认 600 次/分、突发 120；`QIMENG_AI_RATE_LIMIT_PER_MINUTE`/`QIMENG_AI_RATE_LIMIT_BURST` 可调，0 关闭。超限 429 `RATE_LIMITED` + `Retry-After`；限流在 scope 检查之前，写请求照常记审计。
- 限流为进程内单实例实现（空闲桶 10 分钟回收）；重启清零，多实例共享配额未实现。
- 验证：aiauth/httpapi 定向测试；未安装、未做真实客户端压测。

## feat(server): AI 客户端 HTTP 管理、审计查询与写 scope 扩展（2026-11-08 第七百一十六笔）

执行 AI：DeepSeek V4.1 Flash（主代理：合并/Go 权限/执行器/设备核验/集成；子代理：AI 工具平台、Android、文档）

- 新增 scope `asset.write`/`asset.upload`/`asset.delete`/`tag.write`/`source.write`/`library.write`/`trash.restore`/`maintenance.execute`；method+path 映射扩展到上传、标签、来源、库、回收站与执行器端点，未映射写请求仍默认 deny。
- 新增 `GET/POST /api/v1/ai-clients`、`DELETE /api/v1/ai-clients/{id}`、`POST /{id}/rotate` 与 `GET /api/v1/ai-audit`：仅管理员会话可用，AI token 即使带 admin scope 也返回 403 `FORBIDDEN_SCOPE`；明文 token 只在创建/轮换响应出现一次，审计按客户端/动作/目标/结果/请求 ID 记录；撤销/轮换经 5 秒缓存生效。
- 文档：OpenAPI/SDK/`api/sdk.lock`、`docs/AI_PLATFORM_API_GAPS`、SECURITY 由同批提交维护。验证：aiauth/httpapi 定向 `go test`。未安装、未跑全量/CI、未接真实 AI 客户端；Web 管理 UI 未做。

## merge: 合并 PR #44 外部 AI 平台与 PR #45 作者 TXT 硬约束（2026-11-08 第七百一十五笔）

执行 AI：DeepSeek V4.1 Flash（主代理：合并/Go 权限/执行器/设备核验/集成；子代理：AI 工具平台、Android、文档）

- PR #44（外部 AI 接入平台、维护执行面、Android Worker 源码）与 PR #45（作者 TXT 作品行硬约束、研究工具包）合并入 master；唯一文档冲突 `docs/domain/migration.md` 按两代备份口径 + `authorProfileConflict=replace` 解析。
- 合并后本轮增量见第七百一十六～七百二十一笔；现装仍为 796d813f，新代码未构建安装，合并后云端 CI 待跑。

## fix(app): 设备领取本地前置与 claimed 恢复收尾、worker 测试 lint 修复（2026-11-08 第七百一十四笔）

执行 AI：DeepSeek V4.1 Flash（主代理；android-client 只读复核与实现）

- Android 设备领取复核（task-19）后修复：新增 DeviceApplyPreconditions，claim 前校验登录会话→维护根→所有文件访问，缺项只记录本机提示并结束、任务保持 pending（不再消耗成 failed 终态），授权后可「立即应用」重试；Remote 增 listByStatus，Runner 同查 pending+claimed（claimed 未过期按 claim 幂等继续/对账，终态跳过），Policy 按过期时间筛选；设置页令牌只显示已配置/替换清除，不回填明文 state；docs/api/device、android/README、docs/android-background-execution 修正未登录不领取、claimed 恢复、本机单机模式无令牌创建通道等口径；补 Preconditions/Policy JVM 测试。
- 修复 CI run 42389606438 服务端 lint 失败：worker_test.go:671 `||` 两侧相同表达式 SA4000，改为先赋值再判断，语义不变（ad5cf3da）。
- 验证：go test 定向 lint 用例通过；Android 复核/编译由子代理与 CI 复验；未跑全量、未真机/安装。

## docs(ai): 本轮收尾：9 项修复、AI 凭据 P1、Android 后台 Worker 与验证边界（2026-11-08 第七百一十三笔）

执行 AI：DeepSeek V4.1 Flash（主代理）

- 汇总并同步本轮交付：9 个 PR #44 Codex inline finding/用户报告问题的修复（工具层 5 项、Web 两代备份、Android 历史备份、Worker 租约、MCP 取消）、工具层按需工作流 `platform.playbook` 与 MCP 异步化、Go 侧 ADR-0057 P1 首批（AI 客户端凭据/scope/审计/设备级隔离/本地 CLI）、Android 后台设备结果包 Worker 源码。
- 文档：taskbook 增 §4.5（按需模板/独立部署）与 §9.6（Android 后台执行与 AI 权限适配）、§13 状态与 §14 矩阵；CAPABILITY_MAP 增 AI 凭据/设备级隔离与 Android Worker 行；ADR-0057 状态与实现补充、ADR INDEX；HANDOVER §9.1/§9.3 交付与边界；新增 [独立 AI 平台部署升级边界](../AI_PLATFORM_OPERATIONS.md) 与 [Android 后台执行分析](../android-background-execution.md)；tools/ai_maintenance/README、docs/SECURITY、docs/AI_PLATFORM_API_GAPS、docs/api/device、android/README 随各提交同步。
- 验证边界：本机定向通过（AI 工具 regression 12/catalog 22/MCP 11；Web vitest 24、tsc；Android JVM 34 + compileDebugKotlin、备份 28；Go build/vet + maintenance 定向；check_docs 147 文件 0 错误、check_privacy passed）；**未跑全量测试/云端 CI/真实库/真机/安装**，未合并 PR、未部署。待集中验收清单见 HANDOVER §9.2/§9.3。

## fix(server): 维护 worker 租约丢失取消在途 handler、续租错误分类、Claim 失败释放租约（2026-11-08 第七百一十二笔）

执行 AI：DeepSeek V4.1 Flash（子代理 go-worker2）

- 依据 go-worker 对 7ce3bc79 的只读复核修复残余窗口：process 为每笔任务建 jobCtx，心跳 ErrLeaseLost/连续非租约失败/租约余量过小时 cancel，handler.Execute 改用 jobCtx；Execute 返回后按 jobCtx 判定 interrupted，不写终态、不误标 failed，已提交步骤保留、重领后重跑未完成步骤（P2-1）。
- 步骤边界心跳非租约错误不再 failJob（warn+cancel+停止本槽，等 TTL 重领）；AdvanceStatus/settleStages 临时错误同策略（P2-2）。Claim 提交后 Get 失败时新增 ReleaseMaintenanceLease 尽力释放本次租约再返回错误（P3-3）。main 等待 worker 收敛加 shutdownTimeout，超时记录后继续关库（P3-5）。
- 新增测试：Start+Concurrency=2+阻塞 handler+Pause/Resume 取消、瞬时心跳错误不 failed、领取后详情失败可立即重领；go build/vet/maintenance 定向测试通过。残余：取消依赖心跳发现（最长一个心跳间隔）；立即 resume 的极短窗口仍未完全消除，需后续协调/可重试语义评估；未改 API/协议/migration。

## fix(web): 两代备份写入中断恢复与轮换幂等（2026-11-08 第七百零八笔）

执行 AI：DeepSeek V4.1 Flash（主代理代提交；子代理 web-client 实现与定向验证）

- 根因：先整代轮换当前→上次再写新当前且无事务标记；中断后重复轮换/半成品被当上次代/正文摘要分开写导致永久摘要不符或丢失完整旧代。修复：新增 maintenance-generation.ts 两代写入原语与恢复判定；写快照前落 .两代轮换状态.json（old/next 摘要），整代轮换（相同跳过、缺摘要补）、写新当前（正文先摘要后）、最后删状态；下次写入按断点自愈，不可判定拒绝并保留现场；相同数据重复导出只刷新当前并修复过期摘要；旧 flat3 只读兼容不变。
- 验证：maintenance-folder.test.ts 24/24、tsc --noEmit、oxlint 0；未跑全量 vitest/Playwright/vite build/真实服务端。待测：真实浏览器崩溃中断自愈、真实 FS removeEntry 失败、跨浏览器差异。

## fix(server): 维护 worker 租约改为每次领取唯一 fencing token 并校验未过期租约（2026-11-08 第七百零九笔）

执行 AI：DeepSeek V4.1 Flash（子代理 go-worker2）

- 根因：Worker 实例 owner 跨领取复用，Claim/Heartbeat/Complete/Advance 只比较 owner 字符串；租约过期被重领后旧执行上下文仍可续租/覆盖步骤工件终态，同任务可并发执行。修复：实例身份 qimeng-worker-<pid>-<uuid> + 每次领取唯一 fencing token；Heartbeat/Finish/Advance SQL 增 lease_until 未过期条件；StepInput/ArtifactInput 增 LeaseOwner，在同一 _txlock=immediate 事务内校验 owner+未过期后写步骤/工件；ErrLeaseLost 只停止不误标 failed，暂停/取消进行中步骤保留 running。
- 验证：go test ./internal/maintenance/ -count=2、go vet、go build、gofmt、sqlc 重生成稳定；新增身份/token 唯一、同实例两次领取 token 不同、旧实例接管后不得覆盖、过期租约全链路围栏测试。未加 migration、未改 API/SDK/业务语义。

## fix(app): 修复两代布局历史备份恢复读取（上次代跨目录/旧 flat3 只读回退）（2026-11-08 第七百零七笔）

执行 AI：DeepSeek V4.1 Flash（主代理代提交；子代理 android-client 实现与 JVM 验证）

- 根因：上次代在独立目录 上次/备份/影库备份.json，恢复入口仍按当前目录+影库备份（上次）.json 拼路径，历史恢复永远读不到；偏好改指当前代后旧 flat3 历史文件也不可达。修复：新增纯 JVM MaintenanceBackupSlots 按槽解析真实文件（两代优先/旧 flat3 只读回退/摘要核对）；MaintenanceFolderRepository 增 readManagedBackup+managedBackupStatus；AutoBackupRunner.readBackup 返回真实文件名+字节，BackupViewModel 以真实名进 v2 校验链并按上次/上上次分槽提示；维护/备份页三代文案改两代。
- 验证：本机 kotlinc+JUnit 28 项 JVM 通过（临时目录）；未跑 Gradle/CI/真机。待测：恢复上次成功路径、旧 flat3 回退、64MB 摘要、SAF 旧目录回退；UI 历史列表/迁移入口未接线。

## fix(tools): 修复计划实例绑定、删除前复检、合并参数、作者名回读与媒体目录筛选（2026-11-08 第七百零六笔）

执行 AI：DeepSeek V4.1 Flash（主代理代提交；子代理 ai-core 实现与定向验证）

- 对应 PR #44 Codex inline finding/用户报告 1/2/4/5/6：1) 媒体目录筛选改用 GET /assets directory（精确、不递归、空串=库根），修正 AssetSummary 无 relPath 导致的子目录恒空/根目录误选；_directory 拒绝绝对路径/盘符/反斜杠/空段/./..，media 能力声明补 directory。2) plans.verify_plan 增 instance 校验，跨实例计划抛 PRECONDITION_FAILED(instance_mismatch)，profile/cleanup/asset apply 传 ctx.target，media apply 等价校验。3) cleanup apply 的 inventory 签名扩展 profile revision/status/empty/hasXProfile+sources，执行前整体复检、delete 前逐项复检，变化拒绝并保留已执行步骤。4) cleanup merge 分支不再无条件读 authorId，按动作读取必填参数修复 KeyError。5) asset.authors apply 回读按服务端别名保守归一与 PUT 前作者索引识别按名解析/复用作者，其余额外 id 仍 READBACK_MISMATCH。
- 验证：新增 test_ai_regressions 12 项 + 受影响 24 项通过；未跑全套/CI/真实库。

## feat(tools): 按需工作流模板 platform.playbook、MCP 调用异步化与独立部署文档（2026-11-08 第七百零五笔）

执行 AI：DeepSeek V4.1 Flash（主代理）

- 用户 2026-11-07 补充要求：统一管理操作提示词/业务规范/工作流、减少对源码与完整文档依赖、MCP 调用期间处理取消、平台独立部署与版本。新增 platform.playbook（按领域列模板或按名取单个，规则节选有界，模板可选不强制路径）；rules.json 增 playbooks（author.profile/media.organize/author.cleanup/maintenance.jobs/backup.rotate）与 toolCatalog.discovery，版本升 2026-11-07.6；CLI 增 playbook 子命令，MCP initialize 指引更新。
- MCP serve_forever 改为 tools/call 独立线程 dispatch + 写锁 + 并发上限（QIMENG_AI_MCP_MAX_CONCURRENCY，默认 4）+ 有副作用工具全局串行；取消通知在调用期间可处理，只读工具立即 -32800、有副作用工具等真实结果（避免误以为未执行）；完成后清理取消标记防 request id 复用误判；新增/更新 MCP 取消与串行化测试。新增 docs/AI_PLATFORM_OPERATIONS.md（CLI/MCP 独立启动停止、配置、版本兼容、升级、NAS 边界）。
- 验证：test_ai_catalog 22、test_ai_mcp 11、test_ai_toolkit 47、test_ai_maintenance 31 通过；未跑全量与 CI。

## feat(server): 独立 AI 客户端凭据、scope 强制校验与写审计（2026-11-08 第七百一十笔）

执行 AI：DeepSeek V4.1 Flash（子代理 go-worker 实现与本地定向验证）

- ADR-0057 P1 首批（不改 OpenAPI/sdk.lock/三端、不加 HTTP 管理端点）：migration 0025 只增 ai_clients（token_hash 唯一、scopes_json/device_ids_json、expires/revoked/last_used）与 ai_audit（只增、无外键）；新包 server/internal/aiauth（scope 白名单/未知拒绝、token 生成+auth.TokenHash、过期/撤销 fail-closed、5s 缓存+Reload、审计、Create/List/Revoke/Rotate）。
- httpapi：管理员会话先行验证（行为不变），未命中再验 AI 凭据；AI 按 method+path 强制 scope（GET/HEAD 兜底 read，维护/备份/研究/设备各自 scope，未映射写默认 403 FORBIDDEN_SCOPE），管理员不受限；AI 写请求含被拒写审计；设备级隔离 device.apply + ai_clients.device_ids，列表/详情/领取/段/回传/取消校验 targetDevice，越权不改状态。
- 管理入口：qimeng ai-client create|list|revoke|rotate -config，直接打开同一 SQLite（先幂等 migration），明文 token 只 stdout 一次；撤销幂等、轮换旧 token 立即失效。验证：go build/vet、aiauth/httpapi/cmd 定向测试通过；未跑全量/CI/真实库。边界：协议化 scope、HTTP 管理端点、限流预算、审计查询、设备配对未实现；异地撤销约 5s 缓存生效。

## feat(app): Android 后台设备结果包 Worker、设备级令牌与 SAF/权限适配（2026-11-08 第七百一十一笔）

执行 AI：DeepSeek V4.1 Flash（主代理代提交；独立子代理实现与 JVM 验证）

- 复用设备结果包协议与维护账本实现后台 Worker：core/data/device 14 个文件（Runner 编排领取-校验-应用-回读-回传；Worker/Scheduler/WorkSpec 15min 周期+一次性、CONNECTED、unique work+Mutex；Remote/Policy/Authorization/SegmentVerifier/ResultPlanner/LocalBackup/Readback/SettingsRepository/Models）；feature/manage 设备领取页/VM 与维护页入口（设备标签、口令式设备令牌、后台开关、立即应用、最近摘要）。
- 设备授权：专用 AI 令牌（device.apply + device_ids）只用于设备端点，无令牌不回退会话 token；本机模式先拉起内嵌服务；维护根+所有文件访问门禁，缺失回 failed 并提示 UI 授权；先导出两代备份再 import-txt/qimeng-backup，按 expectedReadback 回读比较后回传 result，清理临时段；409 先对账终态不覆盖。
- 验证：:core:data:testDebugUnitTest device.* 34 tests 通过、feature:manage/app compileDebugKotlin 通过、check_docs 0 错误、check_privacy passed。未安装、未真机；Doze/厂商后台、后台拉起内嵌 FGS、SAF/存储授权撤回、PC→手机端到端、断网/进程被杀恢复待验证；无段级进度持久化，进程强杀可能重下整包。
