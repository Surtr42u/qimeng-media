import os
import sys
import re
import json

sys.stdout.reconfigure(encoding='utf-8', line_buffering=True)

DIR_PATH = os.path.expanduser(r"~\Desktop\手机\1\HHH\2  图\2  cos图集\咪娅酱")
MEDIA_DIR = os.path.join(DIR_PATH, "少女态")
TXT_FILE = os.path.join(DIR_PATH, "图片说明与对应推文.txt")
MANIFEST_JSON = os.path.join(DIR_PATH, "归档账本.json")

def load_existing_txt():
    if not os.path.exists(TXT_FILE):
        return {}
    with open(TXT_FILE, "r", encoding="utf-8") as f:
        content = f.read()
    pattern = r"(?:•|\d+\.)\s*([^\n]+)\n\s+-\s+发布时间:\s*([^\n]*)\n\s+-\s+推文ID:\s*([^\n]*)\n\s+-\s+推文文案:\s*([^\n]*)"
    return {m[0].strip(): {"date": m[1].strip(), "tweet_id": m[2].strip(), "text": m[3].strip()} for m in re.findall(pattern, content)}

def classify_miya(f):
    ext = os.path.splitext(f)[1]
    
    # 1. 铃兰 series (2026-10-11 to 2026-10-17)
    if "明日方舟_2026-10-1" in f or "2026-10-12_16-08-18" in f or "明日方舟_铃兰" in f:
        return "明日方舟_铃兰_温泉浴巾"
    
    # 2. 阿米娅 series (2026-10-01 to 2026-10-06)
    if "明日方舟_2026-10-0" in f:
        return "明日方舟_阿米娅"
        
    # 3. 下江小春 (误标绝区零的 2026-04-04 ~ 04-14 以及 2026-09-26 泳装系列)
    if f.startswith("绝区零_2026-04") or "2026-09-26_05-07-44" in f:
        return "蔚蓝档案_下江小春_泳装"
        
    # 4. 生日与粉丝谢礼
    if "2026-10-08_15-24-48" in f:
        return "日常自拍_生日礼物开箱"
    if "2026-10-06_17-28-35" in f:
        return "日常自拍_四十万粉感谢"
    if "2026-06-13_11-29-43" in f:
        return "蔚蓝档案_周边展示"

    # 5. 保留已有精准命名的前缀 (如 Hololive_宝钟玛琳, 蔚蓝档案_天童爱丽丝, 蔚蓝档案_砂狼白子, 蔚蓝档案_龙华妃姬, 葬送的芙莉莲, 绝区零_艾莲乔, 物语系列_忍野忍, 原创_白虎娘, 女仆教育)
    base = f.rsplit('.', 1)[0]
    return base

def run():
    media_files = sorted([f for f in os.listdir(MEDIA_DIR) if not f.startswith('.')])
    print(f"[*] 正在为 【咪娅酱】 执行语义深度做备注与精准重命名...")
    print(f"[*] 媒体文件总数: {len(media_files)}")

    txt_data = load_existing_txt()

    # Plan renames
    rename_plan = []
    base_counter = {}

    for f in media_files:
        ext = os.path.splitext(f)[1]
        base = classify_miya(f)
        
        # Clean existing trailing indices
        base_clean = re.sub(r'_\d+$', '', base)
        base_counter[base_clean] = base_counter.get(base_clean, 0) + 1
        rename_plan.append({
            "old": f,
            "base": base_clean,
            "ext": ext
        })

    # Count totals
    base_totals = {}
    for item in rename_plan:
        b = item["base"]
        base_totals[b] = base_totals.get(b, 0) + 1

    assigned_counts = {}
    final_plan = []
    for item in rename_plan:
        b = item["base"]
        ext = item["ext"]
        total = base_totals[b]
        if total > 1:
            assigned_counts[b] = assigned_counts.get(b, 0) + 1
            idx = assigned_counts[b]
            new_fname = f"{b}_{idx}{ext}"
        else:
            new_fname = f"{b}{ext}"
        final_plan.append({
            "old": item["old"],
            "new": new_fname
        })

    # Execute physical file renaming
    renamed_count = 0
    temp_map = {}
    for idx, p in enumerate(final_plan):
        old_path = os.path.join(MEDIA_DIR, p["old"])
        if p["old"] != p["new"]:
            temp_name = f"__temp_miya_{idx}_{p['new']}"
            temp_path = os.path.join(MEDIA_DIR, temp_name)
            os.rename(old_path, temp_path)
            temp_map[temp_path] = os.path.join(MEDIA_DIR, p["new"])
            renamed_count += 1

    for temp_path, target_path in temp_map.items():
        if os.path.exists(target_path):
            os.remove(target_path)
        os.rename(temp_path, target_path)

    print(f"[√] 物理文件重命名完成！共变更 {renamed_count} 个文件名。")

    # Update 归档账本.json
    if os.path.exists(MANIFEST_JSON):
        with open(MANIFEST_JSON, "r", encoding="utf-8") as f:
            mf = json.load(f)
        mf["total_images_indexed"] = len(media_files)
        with open(MANIFEST_JSON, "w", encoding="utf-8") as f:
            json.dump(mf, f, ensure_ascii=False, indent=2)

    # Print summary categories
    print("\n【咪娅酱 精准语义做备注成果】:")
    cat_stats = {}
    for p in final_plan:
        c = p["new"].split("_")[0]
        cat_stats[c] = cat_stats.get(c, 0) + 1
    for k, v in sorted(cat_stats.items(), key=lambda x: x[1], reverse=True):
        print(f"  • {k}: {v} 张")

if __name__ == '__main__':
    run()
