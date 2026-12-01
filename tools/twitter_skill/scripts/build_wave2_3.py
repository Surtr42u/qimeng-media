import json

with open("remaining_batches.json", "r", encoding="utf-8") as f:
    batches = json.load(f)

def build_prompt(batch):
    b_id = batch["batch_id"]
    items = batch["items"]
    d_range = f"{items[0]['date']} ~ {items[-1]['date']}"
    
    lines = [f"- {it['date']}: {it['path']}" for it in items]
    items_text = "\n".join(lines)
    
    prompt = f"""你是专业的动漫/游戏 Cosplay 视觉识别专家 (Batch {b_id}，负责：{d_range}，共 {len(items)} 个日期)。

【核心纪律】:
1. 绝对不要调用 `search_web` 或 `run_command`。
2. 仅使用 `view_file` 工具查看图片，单次调用可并发查看多个图片路径以节省回合数。
3. 仔细辨识发型发色、服装特征、瞳色、饰品、武器/道具，精准识别具体作品、角色名与特征。

【关键要求】:
必须明确识别出具体角色名，绝对不要只写游戏名（例如绝不能写“原神_泳装”，必须写出如“原神_神里绫华_和风水着”、“原神_雷电将军_泳装”、“间谍过家家_约尔”等）。若为原创情趣/私服，写明特征细节（如“白丝旗袍_双马尾”、“黑丝女仆装”）。

【分配任务】:
{items_text}

【输出要求】:
查看完成后，直接回复严格格式的标准 JSON（无其他闲聊）：
```json
{{
  "{items[0]['date']}": "作品_角色名_服装/特征",
  ...
}}
```
"""
    return {
        "TypeName": "research",
        "Role": f"Fast Vision Batch {b_id} ({d_range})",
        "Prompt": prompt,
        "Model": "inherit"
    }

wave2 = [build_prompt(b) for b in batches[4:8]]
with open("wave2_agents.json", "w", encoding="utf-8") as f:
    json.dump(wave2, f, ensure_ascii=False, indent=2)

wave3 = [build_prompt(b) for b in batches[8:13]]
with open("wave3_agents.json", "w", encoding="utf-8") as f:
    json.dump(wave3, f, ensure_ascii=False, indent=2)

print(f"Generated {len(wave2)} configs for Wave 2, {len(wave3)} configs for Wave 3!")
