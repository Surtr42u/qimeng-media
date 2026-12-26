"""唯一按需任务族导游（两层漏斗隔离入口，Phase 5 D-18）。

设计原则：
- 上层任务族严格隔离：每次调用 guide(scene, topic?) 仅加载单个场景的中文作战清单，
  单次响应严格 ≤ MAX_GUIDE_BYTES（2048 字节 UTF-8），避免规则膨胀污染上下文；
- 底层原语统一：所有场景终点收敛到 Go 服务端权威接口（动态查库、allowedMediaTypes
  魔数拦截、sequence-gaps、batch-organize、ingest-local/batch、D-19 字幕拓扑）；
- 零硬编码本机路径/UUID/私人账号：仓外目录与凭据一律引用 env_paths 环境变量名；
- 若 rules.json 提供 sceneGuides[scene]，优先按字节上限安全合并。
"""
from __future__ import annotations

import json

from . import errors, versions

MAX_GUIDE_BYTES = 2048

SCENES: tuple[str, ...] = (
    "overview",
    "regular_ingest",
    "cos_pack_ingest",
    "x_cos_archive",
    "av_library",
    "external_tg_inbox",
    "phone_inbox",
    "subtitles",
    "organize",
    "duplicates",
    "author",
)

# 精确与自然语言别名路由（覆盖 D-18 旧场景名与中英文口语意图）
SCENE_ALIASES: dict[str, str] = {
    "": "overview",
    "help": "overview",
    "all": "overview",
    "总览": "overview",
    "导游": "overview",
    "ingest": "regular_ingest",
    "batch_intake": "regular_ingest",
    "upload": "regular_ingest",
    "常规入库": "regular_ingest",
    "入库": "regular_ingest",
    "cos": "cos_pack_ingest",
    "cos_pack": "cos_pack_ingest",
    "pack": "cos_pack_ingest",
    "套图": "cos_pack_ingest",
    "cos套图": "cos_pack_ingest",
    "twitter": "x_cos_archive",
    "twitter_archive": "x_cos_archive",
    "x": "x_cos_archive",
    "x cos": "x_cos_archive",
    "x_cos": "x_cos_archive",
    "x_archive": "x_cos_archive",
    "cos_archive": "x_cos_archive",
    "推特": "x_cos_archive",
    "推特cos": "x_cos_archive",
    "推特归档": "x_cos_archive",
    "av": "av_library",
    "av_lib": "av_library",
    "番号": "av_library",
    "av库": "av_library",
    "tg": "external_tg_inbox",
    "tg_inbox": "external_tg_inbox",
    "telegram": "external_tg_inbox",
    "external_inbox": "external_tg_inbox",
    "shiguang": "external_tg_inbox",
    "拾光": "external_tg_inbox",
    "电报": "external_tg_inbox",
    "phone": "phone_inbox",
    "mobile": "phone_inbox",
    "手机": "phone_inbox",
    "手机收件箱": "phone_inbox",
    "收件箱": "phone_inbox",
    "subtitle": "subtitles",
    "ass": "subtitles",
    "字幕": "subtitles",
    "外挂字幕": "subtitles",
    "rename": "organize",
    "gaps": "organize",
    "sequence_gaps": "organize",
    "整理": "organize",
    "改名": "organize",
    "缺号": "organize",
    "duplicate": "duplicates",
    "dedup": "duplicates",
    "similar": "duplicates",
    "ignore": "duplicates",
    "ignores": "duplicates",
    "去重": "duplicates",
    "重复": "duplicates",
    "相似": "duplicates",
    "相似图": "duplicates",
    "忽略": "duplicates",
    "成对忽略": "duplicates",
    "authors": "author",
    "avatar": "author",
    "profile": "author",
    "作者": "author",
    "头像": "author",
    "档案": "author",
}

_KEYWORD_ROUTES: tuple[tuple[tuple[str, ...], str], ...] = (
    (("推特", "twitter", "x.com", "handle"), "x_cos_archive"),
    (("套图", "cos包", "cos_pack", "pack"), "cos_pack_ingest"),
    (("拾光", "shiguang", "tg", "telegram", "电报"), "external_tg_inbox"),
    (("番号", "av", "jav"), "av_library"),
    (("手机", "收件箱", "phone"), "phone_inbox"),
    (("字幕", "subtitle", ".ass", ".srt"), "subtitles"),
    (("缺号", "整理", "改名", "命名", "移动"), "organize"),
    (("重复", "去重", "合并副本", "duplicate", "相似", "similar", "ignore", "忽略"), "duplicates"),
    (("作者", "头像", "档案", "avatar", "author"), "author"),
    (("入库", "上传", "ingest", "upload"), "regular_ingest"),
)

# 精简权威场景骨架；rules.json["sceneGuides"] 可覆盖并保持 tools 列表同源
SCENE_CARDS: dict[str, dict] = {
    "overview": {
        "title": "绮梦影库 MCP 总览",
        "tools": ["guide", "health.check", "library.manage", "files.browse", "read_ref"],
        "rules": [
            "两层漏斗：按任务先调 guide(scene) 加载单场景清单，勿一次读全量规则。",
            "动态查库/标签：library.manage(list) 取实时库属性；library.manage(tags, scope='video'|'image') 查双域 3 级标签树。",
            "一步直执行：普通写 dryRun=true 预演后直跑；移回收站/合并重复/合并作者必须 confirm=true；改/删标签池仅管理员会话。",
            "诊断与续读：health.check(includeDiagnostics/includeServerLogs/includeClientLogs) 排障；大结果/图片用 read_ref。",
            "安全红线：禁测试写 8420 真库，禁回显密钥或本机绝对路径。",
            "纠偏沉淀：遇漏步先补业务，再按 tools/ai_maintenance/EVOLUTION_GUIDE.md 分级改进（轻模型只出提案卡，禁直改规则/源码）。",
        ],
    },
    "regular_ingest": {
        "title": "常规媒体库批量入库",
        "tools": ["library.manage", "files.browse", "asset.sequence_gaps", "asset.ingest", "author.query"],
        "rules": [
            "先 library.manage(list) 核 kind=normal 与 allowedMediaTypes；asset.sequence_gaps(compact=true) 查缺号；打标先 library.manage(tags, scope='video'|'image')（image/动图归 image 池，禁跨池）。",
            "files.browse 标 likelyIncomplete=true 禁急入库；默认 asset.ingest(mode='local'，≤100，Go 需 library.write) 传元数据。",
            "硬门禁与自愈：SOURCE_BUSY/INCOMPLETE_MEDIA/VIDEO_PROBE_TIMEOUT/LIBRARY_MEDIA_TYPE_DISALLOWED/DUPLICATE_ASSET/TARGET_EXISTS 按 nextAction 处置。",
            "localIngestReady=false 或跨机兜底 mode='upload'（≤100 串联 asset.update，Go 需 asset.upload）；未识别作者关联「其他搁置」。",
            "图集打标纪律：先 library.manage(action='tags', scope='image') 查 13 根层级树；优先选具体 L2/L3 子/孙标签（Go 自动补齐祖先），严禁另造扁平根标签割裂顶层分类。",
            "新建作者闭环：author.upsert(create→profile) 若设 avatarUrl，必跑 research.tool(avatar_fetch)→author.avatar.update(..., verifyReadback=true) 缓存离线头像。",
        ],
    },
    "cos_pack_ingest": {
        "title": "COS 套图包快速入库",
        "tools": ["library.manage", "files.browse", "asset.ingest", "asset.query"],
        "rules": [
            "目标库必须 kind=cos；按目录拓扑 directory='作者/作品' 落位，COS 作者由目录扫描派生。",
            "快路径：asset.ingest(mode='local', folder=..., storageId=..., directory='作者/作品') 自动展开媒体文件。",
            "红线：COS 库 authorAttach=false，禁止传 authorIds/newAuthorNames/source/characters。",
            "查询 COS 资产时 asset.query 须传 cosOnly=true 或 includeCos=true。",
            "图集打标：如需打标，先 library.manage(action='tags', scope='image') 查 13 根层级树；优先选 L2/L3 子/孙标签（Go 自动补齐祖先），禁造扁平根标签。",
        ],
    },
    "x_cos_archive": {
        "title": "X/Twitter COS 博主归档",
        "tools": ["twitter.archive", "author.query", "author.upsert", "author.avatar.update", "library.manage"],
        "rules": [
            "凭据与目录只读环境变量：QIMENG_TWITTER_COOKIES_FILE / QIMENG_TWITTER_REGISTRY_FILE / QIMENG_TWITTER_STAGE_DIR。",
            "先 twitter.archive(action='status') 自检环境，再抓暂存→人工过目→批量本机入库。",
            "查博主用 author.query(type='cos', q=handle)，读档案看 profile.xProfile，禁调常规 sources。",
            "设 avatarUrl 后必跑 research.tool(avatar_fetch)→author.avatar.update(..., verifyReadback=true) 落盘离线头像缓存（魔数 ≤2MiB）。",
        ],
    },
    "av_library": {
        "title": "未建库独立 AV 媒体目录",
        "tools": ["health.check", "files.browse", "guide"],
        "rules": [
            "根目录只读环境变量 QIMENG_AV_LIBRARY_DIR（或授权 storageId），禁硬编码本机路径。",
            "独立建库前严禁对未注册 AV 目录触发 library.manage(action='scan') 或混入常规库。",
            "保持番号主茎命名与同茎外挂字幕配对，待后续建库后统一纳管。",
        ],
    },
    "external_tg_inbox": {
        "title": "外部拾光 TG 机器人待整理区",
        "tools": ["health.check", "files.browse", "asset.ingest", "asset.organize", "author.upsert"],
        "rules": [
            "松耦合与回退：目录仅读 QIMENG_TG_INBOX_DIR / QIMENG_TG_STAGING_DIR / SHIGUANG_BOT_ROOT；health.check 显示 localIngestReady=false 或未配本地收件箱变量时，直接回退 asset.ingest(mode='upload')。",
            "AV 分流：按来源或番号特征属于未建库独立 AV 目录的视频，严禁混入常规媒体库，应转看 guide('av_library')。",
            "完整性硬门禁：files.browse 标 likelyIncomplete=true 时等下载完并确认大小/mtime 稳定及 ffmpeg 全解码零错；asset.ingest 按 SOURCE_BUSY/INCOMPLETE_MEDIA/VIDEO_PROBE_TIMEOUT 返回 nextAction（超时可重试勿误删重下）。",
            "多版本命名：实下校验通过 ≥2 版同编号加 (1)/(2)，仅 1 版按单版本命名。",
            "先入库后清理：须先 asset.ingest 拿真实 assetId 回读确认，再调外部 bot_archive_group / bot_purge_groups 四件套（半截失败禁清理）；严禁源码/Token/私人组名/本机绝对路径入库。",
        ],
    },
    "phone_inbox": {
        "title": "手机随手上传收件箱整理",
        "tools": ["asset.query", "research.work", "asset.sequence_gaps", "asset.organize", "asset.update"],
        "rules": [
            "拉待整理项：asset.query(missingAuthor=true, sourceOrigin='inferred', recentDays=14)。",
            "识图归属用 research.work；查目标库同作品缺号用 asset.sequence_gaps。",
            "一步整理改名/跨库用 asset.organize(dryRun=true→直执行)；显式出处/角色/作者用 asset.update。",
        ],
    },
    "subtitles": {
        "title": "外挂字幕查询与 D-19 拓扑",
        "tools": ["asset.detail", "asset.sequence_gaps", "asset.organize", "duplicate.manage"],
        "rules": [
            "严格遵循 D-19：外挂字幕位于 <库根父目录>/5  字幕/<库名>/...，与媒体同茎匹配，禁另建隐藏根。",
            "查单件字幕轨用 asset.detail（自动含 subtitles 与 subtitleSummary）；批量查用 asset.sequence_gaps。",
            "asset.organize 改名/移动与 duplicate.manage 合并自动随迁不冲突字幕，冲突报 warnings 绝不覆盖。",
        ],
    },
    "organize": {
        "title": "批量整理、改名与缺号补位",
        "tools": ["asset.sequence_gaps", "asset.organize", "asset.update", "library.manage"],
        "rules": [
            "先 asset.sequence_gaps(libraryId, source/character/directory) 拿权威 existing/gaps/next。",
            "用 asset.organize 批量改名/移动（≤100项），支持 namingPrefix + fillGaps 自动补号与字幕随迁。",
            "建议先 dryRun=true 核对目标路径、冲突与白名单建议，再直执行。",
            "图集补标纪律：改标先 library.manage(action='tags', scope='image') 查 13 根层级树；优先选 L2/L3 子/孙标签（Go 自动补齐祖先），严禁另造扁平根标签割裂顶层分类。",
        ],
    },
    "duplicates": {
        "title": "重复体检、视觉相似审阅与安全合并",
        "tools": ["duplicate.manage", "asset.detail", "asset.trash"],
        "rules": [
            "先 duplicate.manage(action='list') 查看同 SHA-256 分组、字幕数与 crossKind/mergeable 标记。",
            "视觉相似审阅：duplicate.manage(action='similar') 基于 1024px 缩略图 dHash/pHash 只读列出相似候选，仅引导人工对比/替换原件，严禁自动删重或跨 SHA-256 合并。",
            "红线：仅允许同 library.kind 合并（normal↔normal / cos↔cos），跨 kind 仅只读展示。",
            "高危确认与权限红线：duplicate.manage(action='merge') 必须 confirm=true 且仅限管理员会话（AI 客户端凭据 fail-closed 返 403 FORBIDDEN_SCOPE）；副本移入回收站并迁移不冲突字幕。",
            "成对忽略：duplicate.manage(action='ignores') 只读查已忽略记录（AI read 放行）；action='ignore'/'unignore'（支持 dryRun=true）仅限管理员会话（AI 403），仅影响体检展示、不改动资产。",
        ],
    },
    "author": {
        "title": "作者查询、建档与离线头像",
        "tools": ["author.query", "author.upsert", "author.avatar.update", "research.tool"],
        "rules": [
            "列表/检索：author.query(type='regular'|'cos', q=...) 匹配显示名/ID/别名/X handle。",
            "单作者详情：author.query(authorId=...)；COS 作者只读 profile.xProfile，绝不误调 sources。",
            "建档/改档案/改来源/改名用 author.upsert（支持 dryRun）；合并作者必须 confirm=true。",
            "头像必闭环：凡设非空 avatarUrl，须紧接 research.tool(action='avatar_fetch', urls=[...], outDir=...) 本地下载，再调 author.avatar.update(..., verifyReadback=true) 落盘离线缓存（PNG/JPEG/GIF/WebP ≤2MiB），勿只存外链 URL。",
        ],
    },
}


def resolve_scene(raw_scene) -> tuple[str, str]:
    """解析规范场景名，返回 (canonical_scene, matched_by)。"""
    if raw_scene is None:
        return "overview", "default"
    if not isinstance(raw_scene, str):
        raise errors.invalid_input("scene 必须是字符串")
    key = raw_scene.strip().lower()
    if not key:
        return "overview", "default"
    if key in SCENES:
        return key, "exact"
    if key in SCENE_ALIASES:
        return SCENE_ALIASES[key], "alias"
    for keywords, target in _KEYWORD_ROUTES:
        if any(word in key for word in keywords):
            return target, "keyword"
    raise errors.invalid_input(
        f"未知场景：{raw_scene}；可选场景：{', '.join(SCENES)}",
        {"availableScenes": list(SCENES)},
    )


def _utf8_bytes(value: dict) -> int:
    return len(json.dumps(value, ensure_ascii=False, separators=(",", ":")).encode("utf-8"))


def _trim_to_budget(payload: dict, max_bytes: int = MAX_GUIDE_BYTES) -> dict:
    """强制单次返回 ≤ 2 KB UTF-8；超限时按规则条目逐条裁剪并标记 truncated。"""
    if _utf8_bytes(payload) <= max_bytes:
        return payload
    trimmed = dict(payload)
    rules = list(trimmed.get("rules") or [])
    while rules and _utf8_bytes(trimmed) > max_bytes:
        rules.pop()
        trimmed["rules"] = rules
        trimmed["truncated"] = True
    if _utf8_bytes(trimmed) > max_bytes and "envVars" in trimmed:
        trimmed.pop("envVars", None)
        trimmed["truncated"] = True
    if _utf8_bytes(trimmed) > max_bytes and "extra" in trimmed:
        trimmed.pop("extra", None)
        trimmed["truncated"] = True
    if _utf8_bytes(trimmed) > max_bytes and "scenes" in trimmed:
        trimmed.pop("scenes", None)
        trimmed["truncated"] = True
    return trimmed


def _default_rules() -> dict | None:
    try:
        from . import rulepack
        return rulepack.load_rules()
    except Exception:
        return None


def render_guide(scene: str, *, topic: str | None = None, rules: dict | None = None) -> dict:
    """渲染单场景导游卡；优先读取 rules.json['sceneGuides']，单次严格 ≤2048B UTF-8。"""
    canonical, matched_by = resolve_scene(scene)
    card = SCENE_CARDS[canonical]
    effective_rules = rules if isinstance(rules, dict) else _default_rules()
    rule_items = list(card["rules"])
    extra_card = None
    if isinstance(effective_rules, dict):
        scene_guides = effective_rules.get("sceneGuides")
        if isinstance(scene_guides, dict) and isinstance(scene_guides.get(canonical), dict):
            extra_card = scene_guides[canonical]
            if isinstance(extra_card.get("rules"), list) and extra_card["rules"]:
                rule_items = [str(item) for item in extra_card["rules"][:12]]
    if topic:
        t = topic.strip().lower()
        focused = [item for item in rule_items if t in item.lower()]
        if focused:
            rule_items = focused
    result: dict = {
        "scene": canonical,
        "matchedBy": matched_by,
        "title": str((extra_card or {}).get("title") or card["title"]),
        "rulesVersion": str(
            (effective_rules or {}).get("rulesVersion")
            or (effective_rules or {}).get("rulepackVersion")
            or versions.RULES_VERSION
        ),
        "tools": list((extra_card or {}).get("tools") or card["tools"]),
        "rules": rule_items,
    }
    if isinstance(extra_card, dict) and isinstance(extra_card.get("envVars"), list) and extra_card["envVars"]:
        result["envVars"] = [str(v) for v in extra_card["envVars"][:10]]
    if topic:
        result["topic"] = topic.strip()
    if canonical == "overview":
        result["scenes"] = list(SCENES)
    return _trim_to_budget(result, MAX_GUIDE_BYTES)


def guide_tool(ctx, payload: dict) -> dict:
    """MCP/CLI 导游工具入口：guide(scene, topic?)。"""
    scene = payload.get("scene")
    topic = payload.get("topic")
    if topic is not None and (not isinstance(topic, str) or len(topic) > 100):
        raise errors.invalid_input("topic 必须是最多 100 字符的字符串")
    return render_guide(scene, topic=topic, rules=getattr(ctx, "rules", None))
