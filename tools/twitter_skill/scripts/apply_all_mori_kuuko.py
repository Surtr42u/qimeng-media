import os
import sys
import re
import json

sys.stdout.reconfigure(encoding='utf-8', line_buffering=True)

BASE_DIR = os.path.expanduser(r"~\Desktop\手机\1\HHH\2  图\2  cos图集")
target_dir_name = [d for d in os.listdir(BASE_DIR) if "Kuuko" in repr(d) or "Mori" in repr(d) or "𝑴" in d][0]
DIR_PATH = os.path.join(BASE_DIR, target_dir_name)
MEDIA_DIR = os.path.join(DIR_PATH, "幼态")
TXT_FILE = os.path.join(DIR_PATH, "图片说明与对应推文.txt")
MANIFEST_JSON = os.path.join(DIR_PATH, "归档账本.json")
REGISTRY_JSON = os.path.expanduser(r"~\Desktop\新建文件夹\AI技能_推特媒体全量抓取与撤回保护\targets_registry.json")

# 1. Existing verified 2021 and early 2022 sets from remark_mori_kuuko.py
HISTORIC_DATE_MAP = {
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

    # early 2022 sets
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

# 2. Load newly recognized 169 dates
with open("cleaned_final_map.json", "r", encoding="utf-8") as f:
    NEW_DATE_MAP = json.load(f)

# Combine maps
FULL_DATE_MAP = dict(HISTORIC_DATE_MAP)
FULL_DATE_MAP.update(NEW_DATE_MAP)

def classify_file(fname):
    # 1. 严格保护撤回珍藏
    if fname.startswith("[撤回"):
        return fname.rsplit('.', 1)[0]
    
    # 2. 检查日期映射
    for dt, tag in FULL_DATE_MAP.items():
        if dt in fname:
            return tag
            
    # 3. 原先已有角色名
    return fname.rsplit('.', 1)[0]

def plan_renames(execute=False):
    media_files = sorted([f for f in os.listdir(MEDIA_DIR) if not f.startswith('.')])
    print(f"[*] 目标目录: {MEDIA_DIR}")
    print(f"[*] 文件总数: {len(media_files)}")
    print(f"[*] 全量日期特征库词条数: {len(FULL_DATE_MAP)}")
    
    rename_plan = []
    for f in media_files:
        ext = os.path.splitext(f)[1]
        base = classify_file(f)
        
        # Clean trailing indices for grouping
        if any(dp in f for dp in FULL_DATE_MAP.keys()):
            base_clean = re.sub(r'_\d+$', '', base)
        else:
            base_clean = re.sub(r'_\d+$', '', base) if not re.search(r'\d{4}-\d{2}-\d{2}', base) else base

        rename_plan.append({
            "old": f,
            "base": base_clean,
            "ext": ext
        })

    # Count occurrences
    base_totals = {}
    for item in rename_plan:
        b = item["base"]
        base_totals[b] = base_totals.get(b, 0) + 1

    assigned_counts = {}
    final_plan = []
    renamed_count = 0
    
    for item in rename_plan:
        b = item["base"]
        ext = item["ext"]
        total = base_totals[b]
        
        if b.startswith("[撤回"):
            new_fname = item["old"]
        elif any(dp in item["old"] for dp in FULL_DATE_MAP.keys()):
            if total > 1:
                assigned_counts[b] = assigned_counts.get(b, 0) + 1
                idx = assigned_counts[b]
                new_fname = f"{b}_{idx}{ext}"
            else:
                new_fname = f"{b}{ext}"
        else:
            new_fname = item["old"]
            
        final_plan.append({
            "old": item["old"],
            "new": new_fname
        })
        if item["old"] != new_fname:
            renamed_count += 1

    print(f"[*] 计划重命名文件数: {renamed_count} / {len(media_files)}")
    
    if not execute:
        print("[*] 正在进行 Dry-Run 校验前 15 项:")
        for p in final_plan[:15]:
            print(f"    {p['old']} -> {p['new']}")
        return final_plan

    # Two-pass safe atomic rename
    print("[*] 正在执行 Phase 1: 写入中间临时文件名 (防止覆盖)...")
    temp_map = {}
    for idx, p in enumerate(final_plan):
        old_path = os.path.join(MEDIA_DIR, p["old"])
        if p["old"] != p["new"]:
            temp_name = f"__atomic_kuuko_{idx}_{p['new']}"
            temp_path = os.path.join(MEDIA_DIR, temp_name)
            os.rename(old_path, temp_path)
            temp_map[temp_path] = os.path.join(MEDIA_DIR, p["new"])

    print("[*] 正在执行 Phase 2: 落地为目标角色特征文件名...")
    for temp_path, target_path in temp_map.items():
        if os.path.exists(target_path):
            os.remove(target_path)
        os.rename(temp_path, target_path)

    print(f"[√] 物理文件落地重命名全部成功！累计落地重命名 {len(temp_map)} 个文件。")

    # Update 归档账本.json
    if os.path.exists(MANIFEST_JSON):
        with open(MANIFEST_JSON, "r", encoding="utf-8") as f:
            mf = json.load(f)
        mf["total_images_indexed"] = len(media_files)
        with open(MANIFEST_JSON, "w", encoding="utf-8") as f:
            json.dump(mf, f, ensure_ascii=False, indent=2)
        print(f"[√] 已同步更新账本: {MANIFEST_JSON}")

    # Update targets_registry.json
    if os.path.exists(REGISTRY_JSON):
        with open(REGISTRY_JSON, "r", encoding="utf-8") as f:
            reg = json.load(f)
        for t in reg.get("targets", []):
            if "Kuukow002" in t.get("author_handle", "") or "Kuuko" in t.get("name", ""):
                t["total_images_indexed"] = len(media_files)
        with open(REGISTRY_JSON, "w", encoding="utf-8") as f:
            json.dump(reg, f, ensure_ascii=False, indent=2)
        print(f"[√] 已同步更新中央注册表: {REGISTRY_JSON}")

    # Generate new 图片说明与对应推文.txt
    current_files = sorted([f for f in os.listdir(MEDIA_DIR) if not f.startswith('.')])
    cat_stats = {}
    for f in current_files:
        c = f.split("_")[0]
        cat_stats[c] = cat_stats.get(c, 0) + 1
        
    txt_lines = [
        f"博主：@Kuukow002 (𝑴𝒐𝒓𝒊 𝑲𝒖𝒖𝒌𝒐)\n",
        f"推特全量图片/媒体语义抓取与角色特征分类索引清单\n",
        f"==================================================\n",
        f"当前本地媒体文件总数: {len(current_files)} 张\n\n",
        f"【全量分类概览】:\n"
    ]
    for k, v in sorted(cat_stats.items(), key=lambda x: x[1], reverse=True):
        txt_lines.append(f"  • {k}: {v} 张\n")
    txt_lines.append(f"\n==================================================\n")
    txt_lines.append(f"【详细文件清单】:\n")
    for f in current_files:
        txt_lines.append(f"• {f}\n")

    with open(TXT_FILE, "w", encoding="utf-8") as f:
        f.writelines(txt_lines)
    print(f"[√] 已更新清单索引: {TXT_FILE}")

    print("\n【𝑴𝒐𝒓𝒊 𝑲𝒖𝒖𝒌𝒐 最终全量角色与分类统计】:")
    for k, v in sorted(cat_stats.items(), key=lambda x: x[1], reverse=True)[:25]:
        print(f"  • {k}: {v} 张")

if __name__ == '__main__':
    exec_flag = "--execute" in sys.argv
    plan_renames(execute=exec_flag)
