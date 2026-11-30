import os
import sys
import re
import json

sys.stdout.reconfigure(encoding='utf-8', line_buffering=True)

DIR_PATH = os.path.expanduser(r"~\Desktop\手机\1\HHH\2  图\2  cos图集\𝑴𝒐𝒓𝒊 𝑲𝒖𝒖𝒌𝒐")
MEDIA_DIR = os.path.join(DIR_PATH, "幼态")
TXT_FILE = os.path.join(DIR_PATH, "图片说明与对应推文.txt")
MANIFEST_JSON = os.path.join(DIR_PATH, "归档账本.json")

# Verified visual classification map for date timestamps
DATE_MAP = {
    # 2021 sets
    "2021-03-17": "原神_胡桃_泳装",
    "2021-03-19": "乳胶赛车服_双马尾",
    "2021-05-22": "粉色护士装",
    "2021-06-03": "原神_甘雨_奶牛水着",
    "2021-06-08": "碧蓝航线_大凤_束缚",
    "2021-06-10": "尼尔机械纪元_2B_水着水晶内衣",
    "2021-06-12": "原神_菲谢尔_泳装",
    "2021-06-13": "尼尔机械纪元_2B_水着水晶内衣",
    "2021-06-18": "Re从零开始的异世界生活_蕾姆_赛车服",
    "2021-06-22": "尼尔机械纪元_2B_水着水晶内衣",
    "2021-06-30": "长瀞同学_长瀞早濑_泳装晒痕",
    "2021-07-07": "小恶魔_魅魔双马尾",
    "2021-07-16": "原神_神里绫华_和风水着",
    "2021-07-21": "原神_神里绫华_和风水着",
    "2021-07-24": "原神_神里绫华_和风水着",
    "2021-08-20": "蔚蓝档案_砂狼白子_泳装",
    "2021-08-25": "原神_宵宫",
    "2021-09-14": "原神_神里绫华_和风水着",
    "2021-09-16": "Fate_尼托克丽丝_金饰泳装",
    "2021-10-11": "Fate_酒吞童子",
    "2021-10-24": "碧蓝航线_玛布尔黑德_泳装",
    "2021-10-31": "碧蓝航线_玛布尔黑德_泳装",
    "2021-11-02": "小恶魔_漆皮束缚双马尾",
    "2021-11-04": "猫耳装_肉垫猫爪",
    "2021-11-05": "小恶魔_漆皮束缚双马尾",
    "2021-11-23": "小恶魔_漆皮束缚双马尾",
    "2021-12-10": "原神_优菈_圣诞水着",

    # 2022 sets
    "2022-01-06": "原神_甘雨_恶魔水着",
    "2022-01-08": "原神_云堇",
    "2022-01-12": "原神_云堇",
    "2022-01-15": "原神_甘雨_恶魔水着",
    "2022-01-18": "原神_申鹤_改良旗袍",
    "2022-01-19": "原神_申鹤_改良旗袍",
    "2022-02-03": "原神_甘雨_恶魔水着",
    "2022-02-14": "更衣人偶_喜多川海梦_透明胶衣",
    "2022-02-23": "更衣人偶_喜多川海梦_透明胶衣",
    "2022-02-26": "更衣人偶_喜多川海梦_透明胶衣",
    "2022-03-08": "原神_雷电将军_泳装",
    "2022-03-09": "原神_雷电将军_泳装",
    "2022-03-14": "兽耳娘_狐耳项圈",
    "2022-03-18": "初音未来_兔女郎",
    "2022-03-21": "原神_雷电将军_泳装",
    "2022-03-27": "原神_雷电将军_泳装",
    "2022-04-04": "原神_神里绫华_和风水着",
    "2022-04-10": "原神_申鹤_改良旗袍",
    "2022-04-11": "原神_神里绫华_和风水着",
    "2022-04-13": "田园草帽_背带牛仔裤泳装"
}

def classify_kuuko(f):
    ext = os.path.splitext(f)[1]
    
    # 1. 保护撤回
    if f.startswith("[撤回"):
        return f.rsplit('.', 1)[0]
        
    # 2. 检查视觉已识别日期映射
    for date_prefix, mapped_tag in DATE_MAP.items():
        if date_prefix in f:
            return mapped_tag
            
    # 3. 保留已有名字符合项
    base = f.rsplit('.', 1)[0]
    return base

def run():
    media_files = sorted([f for f in os.listdir(MEDIA_DIR) if not f.startswith('.')])
    print(f"[*] 正在为 【𝑴𝒐𝒓𝒊 𝑲𝒖𝒖𝒌𝒐】 执行已识别图集物理落地重命名...")
    print(f"[*] 媒体文件总数: {len(media_files)}")

    # 1. Plan renames
    rename_plan = []
    for f in media_files:
        ext = os.path.splitext(f)[1]
        base = classify_kuuko(f)
        # clean trailing _d if mapped
        if any(dp in f for dp in DATE_MAP.keys()):
            base_clean = re.sub(r'_\d+$', '', base)
        else:
            base_clean = re.sub(r'_\d+$', '', base) if not re.search(r'\d{4}-\d{2}-\d{2}', base) else base

        rename_plan.append({
            "old": f,
            "base": base_clean,
            "ext": ext
        })

    # Count totals for each base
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
        
        # If it was transformed from a mapped date or needs indexing
        if b in DATE_MAP.values():
            assigned_counts[b] = assigned_counts.get(b, 0) + 1
            idx = assigned_counts[b]
            new_fname = f"{b}_{idx}{ext}" if total > 1 else f"{b}{ext}"
        elif re.search(r'\d{4}-\d{2}-\d{2}', b) or b.startswith("[撤回"):
            new_fname = item["old"]
        else:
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

    # Execute physical two-pass renaming
    renamed_count = 0
    temp_map = {}
    for idx, p in enumerate(final_plan):
        old_path = os.path.join(MEDIA_DIR, p["old"])
        if p["old"] != p["new"]:
            temp_name = f"__temp_kuuko_{idx}_{p['new']}"
            temp_path = os.path.join(MEDIA_DIR, temp_name)
            os.rename(old_path, temp_path)
            temp_map[temp_path] = os.path.join(MEDIA_DIR, p["new"])
            renamed_count += 1

    for temp_path, target_path in temp_map.items():
        if os.path.exists(target_path):
            os.remove(target_path)
        os.rename(temp_path, target_path)

    print(f"[√] Kuuko 物理文件落地重命名完成！本次精准重命名 {renamed_count} 个文件。")

    # Update 归档账本.json
    if os.path.exists(MANIFEST_JSON):
        with open(MANIFEST_JSON, "r", encoding="utf-8") as f:
            mf = json.load(f)
        mf["total_images_indexed"] = len(media_files)
        with open(MANIFEST_JSON, "w", encoding="utf-8") as f:
            json.dump(mf, f, ensure_ascii=False, indent=2)

    # Print summary categories
    print("\n【𝑴𝒐𝒓𝒊 𝑲𝒖𝒖𝒌𝒐 当前已归档与已备注概况】:")
    cat_stats = {}
    current_files = sorted([f for f in os.listdir(MEDIA_DIR) if not f.startswith('.')])
    for f in current_files:
        c = f.split("_")[0]
        cat_stats[c] = cat_stats.get(c, 0) + 1
    for k, v in sorted(cat_stats.items(), key=lambda x: x[1], reverse=True):
        print(f"  • {k}: {v} 张")

if __name__ == '__main__':
    run()
