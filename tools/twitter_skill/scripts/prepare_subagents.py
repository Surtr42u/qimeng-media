import json
import os

with open("worker_groups.json", "r", encoding="utf-8") as f:
    workers = json.load(f)

subagent_payloads = []

for wid, data in workers.items():
    worker_id = data["worker_id"]
    date_range = data["date_range"]
    tasks = data["tasks"]
    
    task_lines = []
    for t in tasks:
        task_lines.append(f'- 日期: {t["date"]} -> 图片路径: {t["sample_path"]}')
    tasks_text = "\n".join(task_lines)
    
    prompt = f"""你是负责动漫/游戏 Coser 图片视觉识别与归类的子代理 (Worker {worker_id}，负责日期区间：{date_range}，共 {len(tasks)} 个日期)。

【任务目标】:
针对以下分配给你的每一个日期和图片路径，使用 `view_file` 工具查看图片（你可以单次调用查看多张图片以大幅提升效率），识别其中的 Cosplay 角色、所属作品以及服装特征标签。

【分配的任务清单】:
{tasks_text}

【命名规范】:
1. 若为已知动漫/游戏角色，格式为: `作品_角色名_服装/特征` (如: `原神_神里绫华_和风水着`, `原神_雷电将军_泳装`, `崩坏星穹铁道_流萤_白裙`, `蔚蓝档案_霞泽美游`, `绝区零_简杜_旗袍` 等；若为默认经典服装可省略特征，如 `原神_宵宫`)
2. 若为非特定角色的原创/私服/情趣服饰，格式为: `服装/特征_细节` (如: `粉色护士装`, `猫耳装_肉垫猫爪`, `乳胶赛车服_双马尾`, `白丝旗袍_双马尾` 等)
3. 保持与现有命名风格一致。

【输出要求】:
全部图片识别完成后，请回复包含所有 {len(tasks)} 个日期的完整 JSON 字典，格式严格如下：
```json
{{
  "2022-04-25": "作品_角色名_服装/特征",
  ...
}}
```
"""
    subagent_payloads.append({
        "TypeName": "research",
        "Role": f"Kuuko Visual Worker {worker_id} ({date_range})",
        "Prompt": prompt,
        "Model": "inherit"
    })

with open("subagents_to_launch.json", "w", encoding="utf-8") as f:
    json.dump(subagent_payloads, f, ensure_ascii=False, indent=2)

print(f"Successfully generated {len(subagent_payloads)} subagent configs!")
