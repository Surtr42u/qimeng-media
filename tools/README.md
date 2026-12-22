# 维护与验证工具总入口

> 所有测试/门禁仅操作源码、文档或隔离合成数据，**严禁向 `8420` 真库写测试数据**。执行位置以 [AI_README_FIRST「验证与交付」](../AI_README_FIRST.md#验证与交付) 为准：自动构建/全量单测/基准走云端 CI，本地仅跑轻量静态检查与只读隐私扫描/hook。

## 工具速查表

| 工具 / 目录 | 作用 | 入口 / 详细说明 |
|---|---|---|
| `tools/ai_maintenance/` | 独立 AI 工具平台（`3.0.0 / 4.0.0`，19 工具 + 11 场景 `guide(scene)` + 原生 `twitter.archive` + 6 配方 + CLI/MCP + `package.py`） | [ai_maintenance/README.md](ai_maintenance/README.md)、[AI_PLATFORM_TASKBOOK.md](../docs/AI_PLATFORM_TASKBOOK.md) |
| `tools/check_docs.py` | 仓库文档门禁（链接/章节锚点/代码地图路径实盘核验/ADR 索引/`AGENTS.md` 路由/`CHANGELOG` 上限/核心文档体积软告警/Actions SHA/PR 文档影响） | `python -X utf8 tools/check_docs.py` |
| `tools/check_privacy.py` | 隐私与密钥门禁（标准库敏感路径/邮箱/元数据 + 固定 Gitleaks 8.30.1） | [隐私与密钥门禁](#隐私与密钥门禁) |
| `tools/check_migrations.py` | 数据库迁移只增不改门禁（ADR-0011） | `python -X utf8 tools/check_migrations.py [--base <sha>]` |
| `tools/check_glib_patch.py` | 桌面端 `desktop/vendor/glib` 补丁来源与哈希校验 | 见 [desktop/vendor/README.md](../desktop/vendor/README.md) |
| `tools/audit_library.py` | 历史数据与 SQLite 只读对账（`mode=ro`，支持可选旧 v2 备份对照） | [历史数据只读对账](#历史数据只读对账) |
| `tools/import_creator_profiles.py` | 作者公开档案受控填充兼容入口（转发 `ai_maintenance/profile_import.py`） | [作者公开档案受控填充](#作者公开档案受控填充) |
| `tools/ensure-listen-port.ps1` | Windows 启服前 `8420`/`winnat` 保留段预检与可选 `-AutoFallback` 空闲端口回退（必需 `pwsh` 7.1+） | 见 [server/README](../server/README.md#windows-启动端口预检) |
| `tools/release_manifest.py` / `cold_backup.py` | 发布版本清单校验 / 停服冷备与恢复辅助 | 见 [docs/RESTORE.md](../docs/RESTORE.md#ai-升级与回退执行清单) |
| `tools/migrate_backup_layout.py` | 旧三代维护目录只读核对与 `--apply` 复制升两代布局（永不删除旧文件） | 见 [authors API](../docs/api/authors.md#作者总表镜像的两代分代目录2026-11-07) |
| `tools/discover_lan.py` | 局域网 UDP 18421 发现调试客户端（不发 token） | 见 [server/README](../server/README.md#局域网发现) |
| `tools/ui-preview/` | Web 144 项合成夹具独立预览服务器（不连真库） | [ui-preview/README.md](ui-preview/README.md) |
| `tools/research_kit/` / `research_sidecar/` | 低 token 识图/作者核实批处理工具包 & 本机 Google Lens sidecar | [research_kit/README.md](research_kit/README.md)、[research_sidecar/README.md](research_sidecar/README.md) |
| `tools/subtitle_kit/` | 本机外挂字幕与静默 `faster-whisper` ASR 脚手架（`probe`/`transcribe`/`render`/`validate`，遵循 D-19 拓扑） | [subtitle_kit/README.md](subtitle_kit/README.md) |
| `tools/twitter_skill/` | 外部参考技能副本（Phase 5 起原生抓取已内置 `ai_maintenance` `twitter.archive`） | [twitter_skill/README.md](twitter_skill/README.md) |

---

## AI 工具平台与研究指引

- **现行入口（`3.0.0 / 4.0.0 / 2026-12-21.2`）**：优先用 `guide(scene)` 按场景加载 ≤2 KB 作战清单或 `qai task <recipe>` 取精简任务卡（6 配方：`author.discover`/`work.research`/`author.profile`/`media.ingest`/`pack.ingest`/`media.batch`），已补 `duplicate.manage` 成对忽略对齐（`ignores`/`ignore`/`unignore`，写操作仅限管理员会话），并在 Wave 2–3 完成 6 大超长模块无环 Facade 拆分（`package`/`tools_research_work`/`twitter_engine`/`recipes`/`media_naming`/`model_output`）、遗留仅单测符号清理与 `tools/list` 体积压缩（`13,930 B / 3,980 tokens`，保留 `_meta.domain`）；详细配置、19 工具、本机入库自检/诊断包查阅、upload 批量串联元数据、`sequence_gaps(compact=true)` 与 `nextAction` 自愈边界（含 `SOURCE_BUSY`/`INCOMPLETE_MEDIA`/`VIDEO_PROBE_TIMEOUT`/`CONFLICT`）见 [工具说明](ai_maintenance/README.md#4-环境变量与凭据配置) 与 [工具说明「本机入库与安全边界」](ai_maintenance/README.md#5-filerefartifactref-与安全边界)，分发见 [AI_PLATFORM_DISTRIBUTION.md](../docs/AI_PLATFORM_DISTRIBUTION.md)。支持可选 `QIMENG_RUNTIME_ENDPOINT_FILE` 跟随 `BL-PORT-1` 自动回退端口（`QIMENG_API_BASE` 未设或为 `auto` 时安全只读本机 `http` 回环 `runtime-endpoint.json`，详见 [SECURITY](../docs/SECURITY.md#host-校验桌面壳与局域网发现)）。
- **命名与研究规范**：组图命名纯规划引擎位于 [ai_maintenance/media_naming.py](ai_maintenance/media_naming.py)（半角圆括号 `(1)..(n)`、补最小空号，常规未识别作者归 `其他搁置`）；识图与作者核实方法学见 [IMAGE_RESEARCH.md](IMAGE_RESEARCH.md)、[AUTHOR_RESEARCH.md](AUTHOR_RESEARCH.md) 与 [MEDIA_RESEARCH_IMPORT.md](MEDIA_RESEARCH_IMPORT.md)。

---

## 历史数据只读对账

`audit_library.py`（Python 3.13 标准库）以 `mode=ro` + `query_only=ON` 核对 SQLite `quick_check`/外键、全部登记资产路径/大小、事件便携身份与日统计一致性，并计数上传暂存（不修复、不重扫、不解码媒体；统计日界需与服务端时区一致）：

```powershell
python -X utf8 tools/audit_library.py --db <数据目录>/qimeng.db
python -X utf8 tools/audit_library.py --db <数据目录>/qimeng.db --backup <备份目录>/qimeng_backup.json
```

输出 JSON 仅含计数与问题类别（不含路径/媒体名/作者名），落盘报告须放忽略目录 `build/*.local/`；退出码 `0` 一致、`1` 发现差异、`2` 不可读/不支持（旧 v1 报 incomplete）。

---

## 作者公开档案受控填充

`import_creator_profiles.py` 转发至 `ai_maintenance/profile_import.py`，仅经正式 API 写入，默认离线 dry-run（不输出作者名/链接/token）：

```powershell
python -X utf8 tools/import_creator_profiles.py audit/authors-public-research.local
```

- 实际写入须显式 `--apply` + `--base-url`（token 仅读 `QIMENG_API_TOKEN`，禁代理/重定向，20s / 2 MiB 上限）；先全量核对本批 ID/原名/类型（任一不匹配整轮零写入），跳过已有人工资料/候选，仅按 GET `revision` 写入空档案。
- 子代理标记 `verified` 默认按 `candidate` 写入；主代理逐项复核后传 `--reviewed-ids <忽略 JSON>` 才写 `verified`，且需显式 `--enable-auto-refresh` 才启自动维护。退出码 `1` 冲突/部分失败、`2` 预检失败。

---

## 隐私与密钥门禁

`check_privacy.py` 结合标准库规则（私人路径/邮箱/设备标识/库汇总/Git 作者/数据库/私钥，外挂随包字体仅按 `docs/FONTS.md` 精确文件名放行）与固定版本 **Gitleaks 8.30.1**（`.githooks` 本地拦截 + 云端 `security.yml` 兜底）：

- 本机启用：`git config privacy.gitleaksPath <path>`（或 `QIMENG_GITLEAKS`）+ `git config core.hooksPath .githooks`（Windows hook 若需指定 Python 标准库设 `git config privacy.pythonHome <dir>`）；本机额外敏感词写忽略的 `.privacy-policy.local.json` `privateIdentifiers` 数组。
- 模式：`--mode staged --gitleaks`（`pre-commit`）、`--mode worktree`（只读工作区）、`--mode history --gitleaks`（`pre-push` 扫全可达历史与作者元数据）；只输出脱敏类别与数量，退出码 `0` 通过、`1` 拦截、`2` 扫描未完成。

---

## 文档、协议与云端门禁约定

- **文档门禁**：`python -X utf8 tools/check_docs.py`（静态检查链接/锚点/ADR/AGENTS/CHANGELOG/Actions SHA）；PR CI 额外跑 `--base <sha> --event-path <json>` 依据 `IMPACT_RULES` 检查专题同步（仅改 CHANGELOG 不通过；确无语义影响在 PR 正文写 `文档影响：无；原因：...`）。
- **协议与漏洞扫描工具**：Redocly CLI 固定 `REDOCLY_VERSION=2.71.0`；`security.yml` 固定 `govulncheck v1.9.0`、`cargo-audit 0.22.2`、`npm audit` high 阻断；`check_glib_patch.py` 与 Linux release 回归校验 `desktop/vendor/glib`。
- **云端 CI 专项脚本**：`test_windows_launcher.ps1`（仅 GitHub Actions Windows runner 验证无头启动器）、`test_ensure_listen_port.ps1`、`test_release_gate.py`（检查 APK 模板门禁顺序，见 [deploy/README](../deploy/README.md#android-候选包与发布资格)）、Web Playwright 静态合成回归（见 [web/README](../web/README.md#开发依赖安全)）、服务端 FFmpeg 准备（见 [server/README](../server/README.md#构建身份)）。
- **局域网发现调试**：`python -X utf8 tools/discover_lan.py --json [--prefer URL] [--broadcast IP]`（输出地址属本机隐私，仅放忽略目录，退出码 `0` 找到/`1` 未找到/`2` 错误）。
