# 绮梦影库 MCP 自我纠偏与演进指南（防呆 SOP）

> 适用对象：在真实任务中收到用户纠偏反馈（例如「忘了拉取离线头像缓存」「新建了扁平根标签」「改了系列名忘了回写角色」）的外部 AI、协作者与维护者。
>
> 核心目标：**把一次纠偏稳定沉淀为未来所有模型都不会再漏的护栏**，同时防止能力参差不齐的模型把规则包改膨胀、改坏或泄露隐私。

---

## 1. 三条核心原则

1. **业务优先**：先按用户纠偏把当前真实任务补救闭环并回读确认，**再**回头改进 MCP。
2. **共性沉淀**：只沉淀**可复现、跨任务通用**的流程缺口；单次偶发理解失误、个案偏好或临时路径**不要**写进 MCP。
3. **分级写入**：依据模型与环境权限严格区分「只提提案卡（层级 A）」与「改代码提 PR（层级 B）」，宁可少改、绝不改坏。

---

## 2. 分级权限门禁（防弱模型改坏）

### 层级 A：纯对话 / 无仓内代码权限 / 轻量模型 AI

- **禁止**直接修改 `rules.json`、`guides.py`、`versions.py`、任何 `tools/ai_maintenance/*.py` 或提交 git。
- **只需**在补完当前业务后，向用户输出 1 张固定格式的 **「MCP 纠偏提案卡」**（见 §5 模板），可选追加到本机忽略文件 `build/mcp-feedback-inbox.local.md`（若目录不存在则直接贴在回复中，绝不写入受跟踪文档）。

### 层级 B：具备代码权限且能跑通本地硬门禁的 AI

严格按以下 **6 步防呆 SOP** 执行，任一步不满足即停止并降级为层级 A 提案卡：

1. **复盘归因**：定位本次漏步属于哪一类根因——缺工具返回值引导（`nextAction`）、缺场景规则（`rules.json`/`guides.py`）、缺配方说明（`recipes/*.json`），还是既有工具实现缺陷。
2. **按黄金优先级选改点**（越靠前越防弱模型健忘、越省常驻 token）：
   - **① 首选：工具返回条件化 Just-in-Time `nextAction`**（零常驻 token 开销，精准在漏步发生前一刻出现，例如 `author.upsert` 存了 `avatarUrl` 后立刻提醒 `avatar_fetch → author.avatar.update`）。
   - **② 其次：精炼更新 `rules.json` + `guides.py` 对应场景**（两处**同步修改**，每条限 1–2 句中文，不跨场景重复堆砌）。
   - **③ 最后：必要时更新 `recipes/*.json`**（同步 `inputs` 描述与步骤 `note`，不破坏既有 `when` 条件兼容性）。
3. **同步版本**：若改了规则语义或导游清单，递增 `tools/ai_maintenance/versions.py` 与 `tools/ai_maintenance/rules.json` 的 `RULEPACK_VERSION` / `rulesVersion`（及对应单测与 README 版本号；同批未合入的特性分支可共用同一新版本号）。
4. **补充回归单测**：至少锁定新增 `nextAction` 的触发与静默边界（正常触发 / `dryRun` 不触发 / 不适用条件不触发），或锁定 `guide(scene)` 关键字与字节上限。
5. **跑通 4 条硬门禁命令**（全部 `exit 0` 才能提交）：
   ```powershell
   # 1) 全量 MCP Python 单元测试（合成桩，严禁碰 8420 真库）
   python -X utf8 -m unittest discover -s tools -p "test_ai_*.py"

   # 2) 隐私红线检查（无 Token / UUID / 真实作者名 / 本机路径泄露）
   python -X utf8 tools/check_privacy.py

   # 3) 文档链接与规范检查
   python -X utf8 tools/check_docs.py

   # 4) 工具数（=19）、tools/list token（<=4,500）与全部 11 场景 guide 字节（<=2,048 B UTF-8）预算校验
   python -X utf8 -c "import sys,json; sys.path.insert(0,'tools'); from ai_maintenance import guides,rulepack,mcp_server; r=rulepack.load_rules(); bad=[(s,len(json.dumps(guides.render_guide(s,rules=r),ensure_ascii=False,separators=(',',':')).encode())) for s in guides.SCENES]; fb=[(s,len(json.dumps(guides.render_guide(s,rules={}),ensure_ascii=False,separators=(',',':')).encode())) for s in guides.SCENES]; tl=mcp_server.McpServer(env={'QIMENG_AI_MCP_DISCOVERY':'full'})._tools_list(); rb=len(json.dumps(tl,ensure_ascii=False,separators=(',',':')).encode()); assert len(tl['tools'])==19 and rb/3.5<=4500 and all(b<=2048 for _,b in bad+fb); print('OK',len(tl['tools']),rb,round(rb/3.5,1),max(b for _,b in bad),max(b for _,b in fb))"
   ```
6. **显式暂存与分支提交**：创建独立特性分支，**只用显式 `git add <files>`**（严禁 `git add -A`），发起 PR 经独立审查与 CI 通过后合入；**严禁直推 `master`**。

---

## 3. 一页决策速查表

| 场景 / 反馈类型 | 推荐动作 | 禁止动作 |
|---|---|---|
| 调完 A 工具后常忘记接着调 B 工具（如 `avatarUrl` 后漏头像缓存、入库后漏补元数据、改系列名后漏回写角色） | 在 A 工具返回中加条件化 `nextAction`（`dryRun` 不触发） | 写一大段长文档塞进 `tools/list` 描述（会超 4,500 tokens） |
| 某类任务缺少统一口径/红线（如 13 根图集标签树、COS 库隔离、TG 完整性门禁） | 精炼 1–2 句同步写入 `rules.json` 与 `guides.py` 对应场景 | 把同一条规则复制到所有 11 个场景导游卡 |
| 配方步骤提示含糊（如把闭环步骤写成「可选」） | 改对应 `recipes/*.json` 的 `description` / `note` | 随意改写输入字段名或破坏 `when` 条件 |
| 单次模型手滑、某张图的个案判断、本机临时路径 | 当场修正业务即可，**不改 MCP** | 把真实作者名、真实库 UUID、私人组名、本机绝对路径、Token/Cookie 写进仓库 |
| 涉及 OpenAPI 协议、Go 服务端权限或 DB schema | 转正常研发流程（改 OpenAPI → `make sdk` → 独立 PR） | 在 Python MCP 层硬绕权限或直写 SQLite |

---

## 4. 硬预算红线（任何改进不得突破）

- **工具总数**：严格 `19` 个（不因新增流程提醒随意拆出第 20 个工具）。
- **`tools/list` 体积**：估算 `<= 4,500 tokens`（保守按 `utf8_bytes / 3.5` 计算）。
- **单场景 `guide(scene)`**：全部 11 场景（含 `rules.json` 与 `guides.py` 兜底卡片）均严格 `<= 2,048 B UTF-8` 且 `truncated=False`。
- **生产与隐私红线**：零直连 `8420` 生产库测试写入；零真实路径/UUID/私人账号/密钥入库。

---

## 5. 标准「MCP 纠偏提案卡」复制模板（供层级 A 使用）

```markdown
### MCP 纠偏提案卡
- **触发场景**：<例如：author / regular_ingest / organize / x_cos_archive>
- **漏做动作**：<具体少了哪一步调用或检查，如「保存非空 avatarUrl 后未拉取并上传离线头像缓存」>
- **根因归类**：<缺 nextAction / 缺场景规则 / 缺配方说明 / 工具缺陷 / 单次偶发（无需改 MCP）>
- **建议改点**：<首选哪个工具的哪条条件加 nextAction，或哪个 sceneGuide 加哪 1 句规则；无代码权限留作建议>
- **隐私自检**：<确认未含真实 Token、Cookie、库 UUID、私人账号、本机绝对路径或 8420 生产写入指令>
```
