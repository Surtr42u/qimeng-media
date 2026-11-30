import os
import sys
import re
import json

sys.stdout.reconfigure(encoding='utf-8', line_buffering=True)

DIR_PATH = os.path.expanduser(r"~\Desktop\手机\1\HHH\2  图\2  cos图集\綠惡魔")
MEDIA_DIR = os.path.join(DIR_PATH, "少女")
TXT_FILE = os.path.join(DIR_PATH, "图片说明与对应推文.txt")
MANIFEST_JSON = os.path.join(DIR_PATH, "归档账本.json")

def load_entries():
    with open(TXT_FILE, "r", encoding="utf-8") as f:
        content = f.read()
    pattern = r"(?:•|\d+\.)\s*([^\n]+)\n\s+-\s+发布时间:\s*([^\n]*)\n\s+-\s+推文ID:\s*([^\n]*)\n\s+-\s+推文文案:\s*([^\n]*)"
    return {m[0].strip(): {"date": m[1].strip(), "tweet_id": m[2].strip(), "text": m[3].strip()} for m in re.findall(pattern, content)}

def classify(filename, date_str, text):
    t = text.lower()
    ext = os.path.splitext(filename)[1]
    
    # Specific Character mapping
    if "调月莉音" in text or "莉音" in text:
        th = "_女仆装" if ("女仆" in text or "妹抖" in text or "maid" in t) else ""
        return f"蔚蓝档案_调月莉音{th}"
    if "一之濑明日奈" in text or "明日奈" in text:
        return "蔚蓝档案_一之濑明日奈"
    if "早濑优香" in text or "早瀨優香" in text:
        return "蔚蓝档案_早濑优香"
    if "生盐诺亚" in text or "生塩ノア" in text:
        th = "_兔女郎" if ("兔" in text or "bunny" in t) else ""
        return f"蔚蓝档案_生盐诺亚{th}"
    if "浦和花子" in text or "ハナコ" in text:
        return "蔚蓝档案_浦和花子"
    if "春日椿" in text or "小椿" in text or ("椿" in text and "百鬼夜行" in text):
        return "蔚蓝档案_春日椿"
    if "桐生桔梗" in text or "桔梗" in text:
        return "蔚蓝档案_桐生桔梗_猫咪"
    if "鬼方佳代子" in text or "佳代子" in text:
        return "蔚蓝档案_鬼方佳代子"
    if "黑江雫" in text:
        return "更衣人偶_黑江雫"
    if "喜多川海梦" in text or "着せ恋" in text:
        th = "_兔女郎" if ("兔" in text) else ""
        return f"更衣人偶_喜多川海梦{th}"
    if "角楯花凛" in text or "花凛" in text:
        th = "_女仆装" if ("女仆" in text or "maid" in t or "cleaning" in t) else ""
        return f"蔚蓝档案_角楯花凛{th}"
    if "爱德" in text or "爱德兔" in text:
        return "妮姬_爱德_兔女郎"
    if "mihara" in t or "米哈拉" in text:
        return "妮姬_米哈拉"
    if "rapi" in t or "拉毗" in text:
        return "妮姬_拉毗"
    if "海盗" in text or "玛斯特" in text:
        return "妮姬_玛斯特_女仆海盗"
    if "紫雲清夏" in text:
        return "学园偶像大师_紫云清夏"
    if "艾莲" in text or "ellenjoe" in t or "エレン" in text:
        return "绝区零_艾莲乔"
    if "散华礼弥" in text or "さんかれあ" in text:
        return "散华礼弥"
    if "cinderella" in t or "灰姑娘" in text:
        return "偶像大师灰姑娘_泳装试穿"
    if "命运石之门" in filename or "红莉栖" in text:
        return "命运石之门_牧濑红莉栖"
    if "女仆教育" in filename or "メイド教育" in text:
        return "女仆教育_女仆装"
    if "malymoon" in filename.lower() or "malymoon" in t:
        return "Malymoon_内衣女仆"
    if "rupa" in t or "tomo" in t or "girlsbandcry" in t:
        return "少女乐队哭_rupa"

    # Specific Themes
    if "妹抖" in text or "冷脸女仆" in text or "狗修金" in text:
        if "妹抖妹抖" in text: return "女仆装_比基尼"
        if "冷脸女仆" in text: return "女仆装_冷脸"
        if "狗修金" in text: return "女仆装_主人样"
        return "女仆装"
    if "丝袜" in text or "光泽" in text or "丝滑" in text:
        return "黑丝光泽袜"
    if "後ろ" in text or "后背" in text:
        return "露背服饰"
    if "猫" in text or "nya" in t or "咪咪" in text:
        return "猫娘萌态"
    if "jk" in t or "樱花树下" in text or "学姐" in text:
        return "JK制服_日常"
    if "双眼皮" in text or "傲娇" in text:
        return "日常自拍"
    if "两万粉" in text:
        return "两万粉谢礼自拍"
    if "周年礼服" in text or "princess" in t or "お姫様" in text:
        return "妮姬_礼服公主"
    if "水着" in text or "泳装" in text:
        return "泳装"

    # Default fallback
    base = filename.rsplit('.', 1)[0]
    return base

def run():
    entries = load_entries()
    media_files = sorted([f for f in os.listdir(MEDIA_DIR) if not f.startswith('.')])
    print(f"[*] 正在为 【綠惡魔】 执行语义做备注与精准重命名...")
    print(f"[*] 媒体文件总数: {len(media_files)}")

    # Plan renames
    rename_plan = []
    base_counter = {}

    for f in media_files:
        ext = os.path.splitext(f)[1]
        info = entries.get(f, {"date": "", "tweet_id": "", "text": ""})
        base = classify(f, info["date"], info["text"])
        
        # Check if base already has number or date
        if re.search(r'_\d+$', base):
            base_clean = re.sub(r'_\d+$', '', base)
        else:
            base_clean = base

        base_counter[base_clean] = base_counter.get(base_clean, 0) + 1
        rename_plan.append({
            "old": f,
            "base": base_clean,
            "ext": ext,
            "info": info
        })

    # Count totals per base
    base_totals = {}
    for item in rename_plan:
        b = item["base"]
        base_totals[b] = base_totals.get(b, 0) + 1

    # Assign distinct new filenames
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
            "new": new_fname,
            "info": item["info"]
        })

    # Execute physical file renaming
    renamed_count = 0
    # Two-pass renaming via temp to prevent collision
    temp_map = {}
    for idx, p in enumerate(final_plan):
        old_path = os.path.join(MEDIA_DIR, p["old"])
        if p["old"] != p["new"]:
            temp_name = f"__temp_rename_{idx}_{p['new']}"
            temp_path = os.path.join(MEDIA_DIR, temp_name)
            os.rename(old_path, temp_path)
            temp_map[temp_path] = os.path.join(MEDIA_DIR, p["new"])
            renamed_count += 1

    for temp_path, target_path in temp_map.items():
        if os.path.exists(target_path):
            os.remove(target_path)
        os.rename(temp_path, target_path)

    print(f"[√] 物理文件重命名完成！共变更 {renamed_count} 个文件名。")

    # Update 图片说明与对应推文.txt
    new_txt_blocks = [
        "博主：@amitsuisback\n推特全量图片/媒体抓取与精准语义命名索引清单\n==================================================\n\n"
    ]
    for p in final_plan:
        info = p["info"]
        block = f"• {p['new']}\n"
        if info["date"]:
            block += f"   - 发布时间: {info['date']}\n"
        if info["tweet_id"]:
            block += f"   - 推文ID: {info['tweet_id']}\n"
        if info["text"]:
            block += f"   - 推文文案: {info['text']}\n"
        new_txt_blocks.append(block + "\n")

    with open(TXT_FILE, "w", encoding="utf-8") as f:
        f.writelines(new_txt_blocks)
    print(f"[√] 已更新索引清单: {TXT_FILE}")

    # Update 归档账本.json
    if os.path.exists(MANIFEST_JSON):
        with open(MANIFEST_JSON, "r", encoding="utf-8") as f:
            mf = json.load(f)
        mf["total_images_indexed"] = len(media_files)
        with open(MANIFEST_JSON, "w", encoding="utf-8") as f:
            json.dump(mf, f, ensure_ascii=False, indent=2)

    # Print summary categories
    print("\n【綠惡魔 精准语义做备注成果】:")
    cat_stats = {}
    for p in final_plan:
        c = p["new"].split("_")[0]
        cat_stats[c] = cat_stats.get(c, 0) + 1
    for k, v in sorted(cat_stats.items(), key=lambda x: x[1], reverse=True):
        print(f"  • {k}: {v} 张")

if __name__ == '__main__':
    run()
