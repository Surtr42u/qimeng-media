# 绮梦影库 MCP 自我纠偏与演进指南

> 适用场景：日常使用中用户指出漏步或口径偏差（如「忘了拉头像缓存」「新建了扁平根标签」「改系列名忘了回写角色」）时，在补完当前业务后顺手把 MCP 规范/提示修正到位，避免下次再犯。

---

## 1. 工作流（简单两步）

1. **先补当下业务**：按用户反馈把本次任务补齐并回读确认。
2. **再判断是否沉淀到 MCP**：
   - 属于**可复用的共性漏步** → **有仓库写权限直接顺手改好 MCP 并走下方 3 条检查**；无仓库写权限（纯聊天客户端）则输出一张简短 **「MCP 纠偏提案卡」**（可选记入本机忽略文件 `build/mcp-feedback-inbox.local.md`），等进代码会话时一并吸收。
   - 属于**单次偶发失误或个案** → 补完业务即可，不必改规则。

---

## 2. 怎么改最有效（优先级从高到低）

1. **首选：工具返回条件化 `nextAction`**（最管用、不占常驻 token）：在容易漏下一步的工具返回里按条件附 1 句 `nextAction`（例如 `author.upsert` 存了非空 `avatarUrl` 后直接提示 `avatar_fetch → author.avatar.update`；`dryRun` 不触发）。
2. **其次：同步补 1–2 句到 `rules.json` 与 `guides.py`** 对应场景（两处保持一致，别跨场景复制粘贴）。
3. **按需：更新 `recipes/*.json`** 中的参数说明或步骤 `note`（不破坏既有 `when` 条件），规则语义变化时同步递增 `versions.py` / `rules.json` 的规则包版本号。

---

## 3. 三条简单底线（改完顺手跑一下）

1. **不泄隐私**：不把真实作者名、私人目录、库 UUID、Token、Cookie 写进规则、代码或单测；单测一律用合成桩，不碰 `8420` 真库。
2. **不超预算**：维持 `19` 工具、`tools/list <= 4,500 tokens`、11 个 `guide(scene)` 均 `<= 2,048 B UTF-8`（`truncated=False`）。
3. **跑通验证再提分支**：补对应单测，确保下面 3 条命令通过后再用显式 `git add <files>` 提交到特性分支（不直推 `master`）：

```powershell
python -X utf8 -m unittest discover -s tools -p "test_ai_*.py"
python -X utf8 tools/check_privacy.py
python -X utf8 tools/check_docs.py
```

---

## 4. 纯聊天无写权限时的简短「MCP 纠偏提案卡」模板

```markdown
### MCP 纠偏提案卡
- **场景与漏步**：<如 author：写完 avatarUrl 漏拉本地头像缓存>
- **建议改点**：<优先哪个工具补 nextAction，或哪个 sceneGuide 补 1 句规则>
- **备注**：<无真实路径/UUID/账号/Token>
```
