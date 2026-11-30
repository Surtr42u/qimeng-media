import json
import re

with open("completed_map.json", "r", encoding="utf-8") as f:
    cmap = json.load(f)

def sanitize_tag(t):
    # Normalize IP names
    t = t.replace("崩坏：星穹铁道", "崩坏星穹铁道")
    t = t.replace("星穹铁道", "崩坏星穹铁道")
    t = t.replace("崩坏崩坏星穹铁道", "崩坏星穹铁道")
    t = t.replace("碧蓝档案", "蔚蓝档案")
    t = t.replace("Fate/Grand Order", "Fate")
    t = t.replace("Fate/stay night", "Fate")
    t = t.replace("胜利女神：妮姬", "妮姬")
    t = t.replace("宝可梦：朱/紫", "宝可梦_朱紫")
    t = t.replace("孤独摇滚！", "孤独摇滚")
    t = t.replace("赛博朋克：边缘行者", "赛博朋克边缘行者")
    t = t.replace("主播女孩重度依赖", "主播女孩重度依赖")
    
    # Remove illegal chars for windows: \ / : * ? " < > |
    t = re.sub(r'[\\/*?:"<>|]', '_', t)
    t = re.sub(r'_+', '_', t).strip('_')
    return t

clean_map = {}
for dt, tag in cmap.items():
    clean_map[dt] = sanitize_tag(tag)

with open("cleaned_final_map.json", "w", encoding="utf-8") as f:
    json.dump(clean_map, f, ensure_ascii=False, indent=2)

print(f"Cleaned map generated! Total: {len(clean_map)}")
for k in list(clean_map.keys())[:20]:
    print(f"  {k} -> {clean_map[k]}")
