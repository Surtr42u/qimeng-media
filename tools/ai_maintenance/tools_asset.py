"""资产详情与一步直执行元数据更新：asset.detail / asset.update（Phase 5 + ADR-0060 T-04）。

- asset.detail：只读读取单资产完整详情（外挂字幕摘要、sourceOrigin、characterEntries、指纹）；
- asset.update：一步直执行更新双域作用域标签（tagIds/tags，按媒体类型校验 scope、禁止跨池、
  支持 dryRun 预览补齐祖先与 apply 后回读核验）、显式出处/角色与常规作者；
  COS 库或 capabilities.authorAttach=false 的库强制拦截常规作者挂靠与常规出处/角色写入。
"""
from __future__ import annotations

from urllib import parse

from . import client as http_client, errors, media_types, validation
from .runtime import ToolContext

MAX_NEW_AUTHOR_NAMES = 20
MAX_TAG_IDS = 200
MAX_TAG_NAME_CHARS = 100
MAX_TAG_TREE_HOPS = 8
MAX_BATCH_UPDATE_ITEMS = 100
TAG_SCOPES = ("video", "image")
_UPDATE_FIELDS = (
    "tagIds",
    "tags",
    "source",
    "characters",
    "characterEntries",
    "resetToInferred",
    "authorIds",
    "newAuthorNames",
)


def _asset_path(asset_id: str) -> str:
    return "/api/v1/assets/" + parse.quote(asset_id, safe="")


def _asset_id(payload: dict) -> str:
    value = payload.get("assetId")
    if not isinstance(value, str) or not value:
        raise errors.invalid_input("缺少 assetId")
    if len(value) > 512 or any(ord(ch) < 32 for ch in value):
        raise errors.invalid_input("assetId 非法")
    return value


def _read_asset(ctx: ToolContext, asset_id: str) -> dict:
    asset = ctx.client.get(_asset_path(asset_id))
    if not isinstance(asset, dict):
        raise errors.internal_error("资产详情响应不是对象")
    return asset


def _authors_index(ctx: ToolContext) -> dict[str, dict]:
    data = ctx.client.get("/api/v1/authors")
    if not isinstance(data, list):
        raise errors.internal_error("作者列表响应不是数组")
    return {item["id"]: item for item in data
            if isinstance(item, dict) and isinstance(item.get("id"), str)}


def _library_map(ctx: ToolContext) -> dict[str, dict]:
    data = ctx.client.get("/api/v1/libraries")
    if not isinstance(data, list):
        raise errors.internal_error("库列表响应不是数组")
    return {item["id"]: item for item in data
            if isinstance(item, dict) and isinstance(item.get("id"), str)}


def _current_author_ids(asset: dict) -> list[str]:
    authors = asset.get("authors")
    if not isinstance(authors, list):
        return []
    ids = [item["id"] for item in authors
           if isinstance(item, dict) and isinstance(item.get("id"), str)]
    return sorted(set(ids))


def _normalized_request(payload: dict, index: dict[str, dict]) -> tuple[list[str], list[str]]:
    author_ids = payload.get("authorIds")
    if not isinstance(author_ids, list):
        raise errors.invalid_input("authorIds 必须是数组（可为空数组=解除全部关联）")
    ids: list[str] = []
    for position, author_id in enumerate(author_ids):
        if not isinstance(author_id, str) or not author_id:
            raise errors.invalid_input(f"authorIds[{position}] 必须是非空字符串")
        if author_id not in index:
            raise errors.precondition_failed("作者不存在", {"authorId": author_id})
        if index[author_id].get("type") != "regular":
            raise errors.invalid_input("COS 作者不参与资产作者关联端点",
                                       {"authorId": author_id})
        if author_id in ids:
            raise errors.invalid_input("authorIds 不可重复")
        ids.append(author_id)
    names = payload.get("newAuthorNames")
    clean_names: list[str] = []
    if names is not None:
        if not isinstance(names, list):
            raise errors.invalid_input("newAuthorNames 必须是数组")
        if len(names) > MAX_NEW_AUTHOR_NAMES:
            raise errors.invalid_input(f"newAuthorNames 最多 {MAX_NEW_AUTHOR_NAMES} 项")
        for position, name in enumerate(names):
            problems = validation.validate_author_name(name)
            if problems:
                raise errors.invalid_input(f"newAuthorNames[{position}] 非法", details=problems)
            clean_names.append(name)
    return ids, clean_names


def _current_tag_ids(asset: dict) -> list[str]:
    tags = asset.get("tags") if isinstance(asset.get("tags"), list) else []
    ids = [item["id"] for item in tags
           if isinstance(item, dict) and isinstance(item.get("id"), str)]
    return sorted(set(ids))


def _tag_ids(payload: dict) -> list[str]:
    values = payload.get("tagIds")
    if not isinstance(values, list):
        raise errors.invalid_input("tagIds 必须是数组（空数组=清空标签）")
    if len(values) > MAX_TAG_IDS:
        raise errors.invalid_input(f"tagIds 最多 {MAX_TAG_IDS} 项")
    ids: list[str] = []
    for position, tag_id in enumerate(values):
        if not isinstance(tag_id, str) or not tag_id:
            raise errors.invalid_input(f"tagIds[{position}] 必须是非空字符串")
        if len(tag_id) > 512 or any(ord(ch) < 32 for ch in tag_id):
            raise errors.invalid_input(f"tagIds[{position}] 非法")
        if tag_id in ids:
            raise errors.invalid_input("tagIds 不可重复")
        ids.append(tag_id)
    return ids


# --------------------------------------------------------------------------- #
# Phase 5 统一资产只读详情与一步直执行更新（D-12 / D-18 / §19）
# --------------------------------------------------------------------------- #

def asset_detail(ctx: ToolContext, payload: dict) -> dict:
    """读取单资产完整详情（自动附外挂字幕摘要、sourceOrigin、characterEntries、指纹）。"""
    asset_id = _asset_id(payload)
    asset = _read_asset(ctx, asset_id)
    subtitles = asset.get("subtitles") if isinstance(asset.get("subtitles"), list) else []
    langs = [str(item.get("lang")) for item in subtitles
             if isinstance(item, dict) and item.get("lang")]
    default_lang = next(
        (str(item.get("lang")) for item in subtitles
         if isinstance(item, dict) and item.get("isDefault") and item.get("lang")),
        None,
    )
    return {
        **asset,
        "subtitles": subtitles,
        "subtitleSummary": {
            "count": len(subtitles),
            "langs": langs,
            "defaultLang": default_lang,
        },
        "sourceOrigin": asset.get("sourceOrigin"),
        "characterEntries": asset.get("characterEntries") or [],
        "contentVersion": asset.get("contentVersion"),
        "contentSha256": asset.get("contentSha256"),
    }


def _has_source_update(payload: dict) -> bool:
    return any(
        key in payload
        for key in ("source", "characters", "characterEntries", "resetToInferred")
    )


def _has_author_update(payload: dict) -> bool:
    return "authorIds" in payload or "newAuthorNames" in payload


def tag_scope_for_media_type(media_type: str | None) -> str:
    """按资产媒体类型推导唯一允许的标签作用域：video -> video；image/animated_image -> image。"""
    if media_type == "video":
        return "video"
    if media_type in ("image", "animated_image"):
        return "image"
    return ""


def infer_asset_tag_scope(asset: dict, *, fallback_file_name: str = "") -> str:
    """优先依据资产权威 mediaType 推导标签池；响应省略时退回扩展名推断（兼容精简桩）。"""
    scope = tag_scope_for_media_type(asset.get("mediaType"))
    if scope:
        return scope
    for candidate in (asset.get("fileName"), fallback_file_name):
        if isinstance(candidate, str) and candidate.strip():
            cat = media_types.numbering_category(candidate.strip())
            if cat in TAG_SCOPES:
                return cat
    return ""


def fetch_tags_catalog(ctx: ToolContext) -> list[dict]:
    """读取含隐标签在内的完整双域标签目录（GET /api/v1/tags?includeHidden=true）。"""
    data = ctx.client.get("/api/v1/tags", {"includeHidden": "true"})
    if not isinstance(data, list):
        raise errors.internal_error("标签列表响应不是数组")
    return [item for item in data if isinstance(item, dict)]


def _compute_ancestor_ids(tag_id: str, by_id: dict[str, dict]) -> list[str]:
    ancestors: list[str] = []
    seen = {tag_id}
    cur = by_id.get(tag_id, {}).get("parentId")
    hops = 0
    while isinstance(cur, str) and cur and cur in by_id and cur not in seen and hops < MAX_TAG_TREE_HOPS:
        seen.add(cur)
        ancestors.append(cur)
        cur = by_id[cur].get("parentId")
        hops += 1
    return ancestors


def _tag_entry_summary(tag: dict) -> dict:
    return {
        "id": tag.get("id"),
        "name": tag.get("name"),
        "scope": tag.get("scope") or "",
        "parentId": tag.get("parentId"),
    }


def _tag_names_or_ids(payload: dict) -> list[str]:
    values = payload.get("tags")
    if not isinstance(values, list):
        raise errors.invalid_input("tags 必须是字符串数组（空数组=清空标签）")
    if len(values) > MAX_TAG_IDS:
        raise errors.invalid_input(f"tags 最多 {MAX_TAG_IDS} 项")
    tokens: list[str] = []
    for position, raw in enumerate(values):
        if not isinstance(raw, str) or not raw.strip():
            raise errors.invalid_input(f"tags[{position}] 必须是非空字符串")
        token = raw.strip()
        if len(token) > MAX_TAG_NAME_CHARS or any(ord(ch) < 32 for ch in token):
            raise errors.invalid_input(f"tags[{position}] 非法或超过 {MAX_TAG_NAME_CHARS} 字符")
        if token not in tokens:
            tokens.append(token)
    return tokens


def _validate_tag_scope_match(tag: dict, asset_scope: str, *, field_label: str) -> None:
    tag_scope = str(tag.get("scope") or "")
    if asset_scope and tag_scope and tag_scope != asset_scope:
        raise errors.invalid_input(
            f"{field_label} 指向的标签属于 {tag_scope} 标签池，不能挂载到 {asset_scope} 资产",
            {
                "tagId": tag.get("id"),
                "tagName": tag.get("name"),
                "tagScope": tag_scope,
                "assetScope": asset_scope,
            },
        )


def resolve_asset_tags(
    ctx: ToolContext,
    *,
    asset_scope: str,
    tag_ids_in: list[str] | None,
    tag_tokens_in: list[str] | None,
    catalog_cache: list[dict] | None,
    dry_run: bool,
) -> tuple[dict, list[dict]]:
    """按资产作用域校验 tagIds/tags（ID 或名），dryRun 预览祖先补齐，apply 按 scope 建新标。"""
    catalog = list(catalog_cache) if catalog_cache is not None else fetch_tags_catalog(ctx)
    by_id: dict[str, dict] = {}
    by_scope_name: dict[tuple[str, str], dict] = {}
    by_unscoped_name: dict[str, dict] = {}
    for item in catalog:
        tid = item.get("id")
        if isinstance(tid, str) and tid:
            by_id[tid] = item
        name = item.get("name")
        sc = str(item.get("scope") or "")
        if isinstance(name, str) and name:
            if sc:
                by_scope_name[(sc, name)] = item
            else:
                by_unscoped_name[name] = item

    requested_ids: list[str] = []
    reused: list[dict] = []
    to_create: list[str] = []

    def _add_existing(tag: dict) -> None:
        tid = str(tag["id"])
        if tid not in requested_ids:
            requested_ids.append(tid)
            reused.append(_tag_entry_summary(tag))

    for tid in (tag_ids_in or []):
        tag = by_id.get(tid)
        if tag is None:
            raise errors.invalid_input(
                f"标签 ID 不存在：{tid}",
                {"tagId": tid, "assetScope": asset_scope},
            )
        _validate_tag_scope_match(tag, asset_scope, field_label="tagIds")
        _add_existing(tag)

    for token in (tag_tokens_in or []):
        if token in by_id:
            tag = by_id[token]
            _validate_tag_scope_match(tag, asset_scope, field_label="tags")
            _add_existing(tag)
            continue
        matched = by_scope_name.get((asset_scope, token)) if asset_scope else None
        if matched is None:
            matched = by_unscoped_name.get(token)
        if matched is not None:
            _validate_tag_scope_match(matched, asset_scope, field_label="tags")
            _add_existing(matched)
            continue
        if not asset_scope:
            raise errors.invalid_input(
                f"无法推导资产标签作用域，禁止按名称创建标签：{token}",
                {"tagName": token},
            )
        if token not in to_create:
            to_create.append(token)

    created: list[dict] = []
    if not dry_run and to_create:
        for name in to_create:
            resp = ctx.client.post("/api/v1/tags", json_body={"name": name, "scope": asset_scope})
            if not isinstance(resp, dict) or not isinstance(resp.get("id"), str) or not resp["id"]:
                raise errors.internal_error(f"创建标签 {name!r} 响应缺少 id")
            entry = {
                "id": resp["id"],
                "name": str(resp.get("name") or name),
                "scope": str(resp.get("scope") or asset_scope),
                "parentId": resp.get("parentId"),
                "hidden": bool(resp.get("hidden")),
            }
            catalog.append(entry)
            by_id[entry["id"]] = entry
            by_scope_name[(entry["scope"], entry["name"])] = entry
            created.append(_tag_entry_summary(entry))
            if entry["id"] not in requested_ids:
                requested_ids.append(entry["id"])

    expected_ancestors: list[dict] = []
    expected_final_ids: list[str] = []
    requested_set = set(requested_ids)
    for tid in requested_ids:
        if tid not in expected_final_ids:
            expected_final_ids.append(tid)
        for anc_id in _compute_ancestor_ids(tid, by_id):
            anc_tag = by_id[anc_id]
            if asset_scope and str(anc_tag.get("scope") or "") not in ("", asset_scope):
                continue
            if anc_id not in expected_final_ids:
                expected_final_ids.append(anc_id)
            if anc_id not in requested_set and not any(a["id"] == anc_id for a in expected_ancestors):
                expected_ancestors.append(_tag_entry_summary(anc_tag))

    plan = {
        "assetScope": asset_scope,
        "requestedIds": requested_ids,
        "reused": reused,
        "toCreate": to_create,
        "created": created,
        "expectedAncestors": expected_ancestors,
        "expectedFinalIds": sorted(expected_final_ids),
    }
    return plan, catalog


def _update_single_asset(
    ctx: ToolContext,
    payload: dict,
    *,
    libraries_cache: dict[str, dict] | None = None,
    authors_cache: dict[str, dict] | None = None,
    tags_cache: list[dict] | None = None,
    dry_run: bool = False,
) -> tuple[dict, list[dict] | None]:
    """单资产更新核心；批量调用时复用库/作者/标签索引避免 N 次重复 GET。"""
    asset_id = _asset_id(payload)
    has_tag_ids = "tagIds" in payload and payload["tagIds"] is not None
    has_tag_tokens = "tags" in payload and payload["tags"] is not None
    wants_tags = has_tag_ids or has_tag_tokens
    wants_source = _has_source_update(payload)
    wants_authors = _has_author_update(payload)
    if not (wants_tags or wants_source or wants_authors):
        raise errors.invalid_input(
            "至少提供一组更新字段：tagIds/tags / (source|characters|characterEntries|resetToInferred) / (authorIds|newAuthorNames)"
        )

    asset = _read_asset(ctx, asset_id)
    library_id = asset.get("libraryId")
    if library_id:
        lib_map = libraries_cache if libraries_cache is not None else _library_map(ctx)
        library = lib_map.get(library_id)
    else:
        library = None
    caps = (library or {}).get("capabilities") if isinstance((library or {}).get("capabilities"), dict) else {}
    is_cos = (library or {}).get("kind") == "cos"

    # §19 硬门禁：COS 库或 authorAttach=false 的库禁止绑定常规作者或写常规出处/角色。
    if wants_authors and (is_cos or caps.get("authorAttach") is False):
        raise errors.invalid_input(
            "该资产所属库为 COS 库或 capabilities.authorAttach=false，不支持手动绑定常规作者；"
            "COS 作者由目录结构（作者/作品/文件）扫描自动生成。",
            {"assetId": asset_id, "libraryId": library_id, "libraryKind": (library or {}).get("kind")},
        )
    if wants_source and is_cos:
        raise errors.invalid_input(
            "COS 库资产不进入常规出处/角色体系，服务端拒绝 PUT /source-characters。",
            {"assetId": asset_id, "libraryId": library_id},
        )

    planned: dict = {}
    asset_scope = ""
    tag_plan: dict | None = None
    next_tags_cache = tags_cache
    tag_ids_in: list[str] | None = None
    tag_tokens_in: list[str] | None = None
    if wants_tags:
        tag_ids_in = _tag_ids(payload) if has_tag_ids else None
        tag_tokens_in = _tag_names_or_ids(payload) if has_tag_tokens else None
        asset_scope = infer_asset_tag_scope(asset)
        # 校验与规划阶段先以 dry_run=True 预解析，待 source/authors 全部校验通过后再执行建新标，
        # 避免同请求后续字段校验失败时留下孤立新建标签。
        tag_plan, next_tags_cache = resolve_asset_tags(
            ctx,
            asset_scope=asset_scope,
            tag_ids_in=tag_ids_in,
            tag_tokens_in=tag_tokens_in,
            catalog_cache=tags_cache,
            dry_run=True,
        )
        planned["tags"] = {
            "assetScope": asset_scope,
            "before": _current_tag_ids(asset),
            "after": tag_plan["expectedFinalIds"],
            "reused": tag_plan["reused"],
            "toCreate": tag_plan["toCreate"],
            "expectedAncestors": tag_plan["expectedAncestors"],
        }

    source_body: dict | None = None
    if wants_source:
        source_body = {}
        if payload.get("resetToInferred") is True:
            source_body["resetToInferred"] = True
        else:
            if "source" in payload:
                source_body["source"] = payload["source"]
            if "characters" in payload and payload["characters"] is not None:
                source_body["characters"] = payload["characters"]
            if "characterEntries" in payload and payload["characterEntries"] is not None:
                source_body["characterEntries"] = payload["characterEntries"]
        planned["sourceCharacters"] = {
            "before": {
                "source": asset.get("source"),
                "sourceOrigin": asset.get("sourceOrigin"),
                "characters": asset.get("characters") or [],
            },
            "request": source_body,
        }

    author_ids: list[str] | None = None
    new_names: list[str] | None = None
    if wants_authors:
        index = authors_cache if authors_cache is not None else _authors_index(ctx)
        author_payload = {
            "authorIds": payload.get("authorIds", _current_author_ids(asset)),
            "newAuthorNames": payload.get("newAuthorNames"),
        }
        author_ids, new_names = _normalized_request(author_payload, index)
        planned["authors"] = {
            "before": _current_author_ids(asset),
            "afterAuthorIds": author_ids,
            "newAuthorNames": new_names,
        }

    if dry_run:
        dry_out: dict = {
            "status": "dry_run",
            "dryRun": True,
            "assetId": asset_id,
            "fileName": asset.get("fileName"),
            "libraryId": library_id,
            "planned": planned,
        }
        if asset_scope:
            dry_out["assetScope"] = asset_scope
        return dry_out, next_tags_cache

    applied_ops: list[str] = []
    if source_body is not None:
        ctx.client.put(_asset_path(asset_id) + "/source-characters", source_body)
        applied_ops.append("source-characters")
    if tag_plan is not None:
        if tag_plan["toCreate"]:
            tag_plan, next_tags_cache = resolve_asset_tags(
                ctx,
                asset_scope=asset_scope,
                tag_ids_in=tag_ids_in,
                tag_tokens_in=tag_tokens_in,
                catalog_cache=next_tags_cache,
                dry_run=False,
            )
        ctx.client.put(_asset_path(asset_id) + "/tags", {"tagIds": tag_plan["requestedIds"]})
        applied_ops.append("tags")
    if author_ids is not None:
        body: dict = {"authorIds": author_ids}
        if new_names:
            body["newAuthorNames"] = new_names
        ctx.client.put(_asset_path(asset_id) + "/authors", body)
        applied_ops.append("authors")

    readback = _read_asset(ctx, asset_id)
    res_out: dict = {
        "status": "applied",
        "assetId": asset_id,
        "applied": applied_ops,
        "readback": {
            "fileName": readback.get("fileName"),
            "source": readback.get("source"),
            "sourceOrigin": readback.get("sourceOrigin"),
            "characters": readback.get("characters") or [],
            "characterEntries": readback.get("characterEntries") or [],
            "tags": readback.get("tags") or [],
            "authors": readback.get("authors") or [],
        },
    }
    if tag_plan is not None:
        requested_set = set(tag_plan["requestedIds"])
        final_tags = readback.get("tags") if isinstance(readback.get("tags"), list) else []
        auto_filled = [
            _tag_entry_summary(t) for t in final_tags
            if isinstance(t, dict) and isinstance(t.get("id"), str) and t["id"] not in requested_set
        ]
        res_out["assetScope"] = asset_scope
        res_out["tagVerification"] = {
            "assetScope": asset_scope,
            "createdTags": tag_plan["created"],
            "expectedAncestors": tag_plan["expectedAncestors"],
            "autoFilledAncestors": auto_filled,
            "finalTagIds": _current_tag_ids(readback),
        }
        if tag_plan["created"]:
            created_names = [str(t["name"]) for t in tag_plan["created"] if t.get("name")]
            scope_hint = asset_scope or "image"
            res_out["nextAction"] = (
                f"新建了顶层扁平根标签（{'、'.join(created_names)}，AI tag.write 不可设 parentId）。"
                f"后续打标请先调 library.manage(action='tags', scope='{scope_hint}') 优先复用 L2/L3 子/孙标签；"
                "若新标签应归属现有父级，请提示用户在 Web/App 或管理员会话调整父级（AI 凭据调 PATCH /tags/{id} 会返 403）。"
            )
    return res_out, next_tags_cache


def _build_batch_entries(payload: dict) -> list[dict]:
    """展开 assetIds（共享字段）或 items（逐项字段）为标准化更新条目列表。"""
    shared = {k: payload[k] for k in _UPDATE_FIELDS if k in payload}
    raw_ids = payload.get("assetIds")
    if raw_ids is not None:
        if not isinstance(raw_ids, list) or not 1 <= len(raw_ids) <= MAX_BATCH_UPDATE_ITEMS:
            raise errors.invalid_input(f"assetIds 必须是 1..{MAX_BATCH_UPDATE_ITEMS} 项非空数组")
        if not shared:
            raise errors.invalid_input(
                "批量 assetIds 模式至少提供一组更新字段：tagIds / (source|characters|characterEntries|resetToInferred) / (authorIds|newAuthorNames)"
            )
        seen: set[str] = set()
        entries: list[dict] = []
        for idx, aid in enumerate(raw_ids):
            if not isinstance(aid, str) or not aid.strip():
                raise errors.invalid_input(f"assetIds[{idx}] 必须是非空字符串")
            clean = aid.strip()
            if clean in seen:
                raise errors.invalid_input(f"assetIds 包含重复项：{clean}")
            seen.add(clean)
            entries.append({"assetId": clean, **shared})
        return entries

    raw_items = payload.get("items")
    if not isinstance(raw_items, list) or not 1 <= len(raw_items) <= MAX_BATCH_UPDATE_ITEMS:
        raise errors.invalid_input(f"items 必须是 1..{MAX_BATCH_UPDATE_ITEMS} 项非空数组")
    entries = []
    for idx, entry in enumerate(raw_items):
        if not isinstance(entry, dict):
            raise errors.invalid_input(f"items[{idx}] 必须是对象")
        aid = entry.get("assetId")
        if not isinstance(aid, str) or not aid.strip():
            raise errors.invalid_input(f"items[{idx}].assetId 必须是非空字符串")
        merged = {**shared, **entry, "assetId": aid.strip()}
        entries.append(merged)
    return entries


def asset_update(ctx: ToolContext, payload: dict) -> dict:
    """一步直执行更新资产元数据（支持单件 assetId、共享批量 assetIds 或逐项 items ≤100，支持 dryRun=true）。"""
    selectors = [
        name for name in ("assetId", "assetIds", "items")
        if payload.get(name) is not None
    ]
    if len(selectors) == 0:
        raise errors.invalid_input("必须提供 assetId、assetIds 或 items 之一")
    if len(selectors) > 1:
        raise errors.invalid_input(
            "assetId、assetIds、items 不能同时提供，请只选一种模式",
            {"provided": selectors},
        )

    dry_run = payload.get("dryRun") is True
    if selectors[0] == "assetId":
        single_res, _ = _update_single_asset(ctx, payload, dry_run=dry_run)
        return single_res

    entries = _build_batch_entries(payload)
    # 批内只拉一次库/作者/标签索引，避免 N 次重复 GET。
    libraries_cache = _library_map(ctx)
    needs_authors = any(_has_author_update(item) for item in entries)
    authors_cache = _authors_index(ctx) if needs_authors else None
    needs_tags = any(
        ("tagIds" in item and item["tagIds"] is not None) or ("tags" in item and item["tags"] is not None)
        for item in entries
    )
    tags_cache = fetch_tags_catalog(ctx) if needs_tags else None

    results: list[dict] = []
    ok_count = 0
    fail_count = 0
    for entry in entries:
        aid = entry["assetId"]
        try:
            item_res, tags_cache = _update_single_asset(
                ctx,
                entry,
                libraries_cache=libraries_cache,
                authors_cache=authors_cache,
                tags_cache=tags_cache,
                dry_run=dry_run,
            )
            results.append(item_res)
            ok_count += 1
        except errors.ToolError as exc:
            fail_count += 1
            results.append({
                "assetId": aid,
                "status": "failed",
                "code": exc.code,
                "message": exc.message,
                **({"details": exc.details} if exc.details is not None else {}),
            })
        except http_client.HTTPStatusError as exc:
            fail_count += 1
            body = exc.body if isinstance(exc.body, dict) else {}
            results.append({
                "assetId": aid,
                "status": "failed",
                "httpStatus": exc.status,
                "code": body.get("code") or f"HTTP_{exc.status}",
                "message": body.get("message") or str(exc),
            })
        except (http_client.NetworkError, http_client.ResponseError) as exc:
            fail_count += 1
            results.append({
                "assetId": aid,
                "status": "failed",
                "code": exc.kind,
                "message": str(exc),
            })

    if dry_run:
        overall = "dry_run" if fail_count == 0 else ("partial" if ok_count > 0 else "failed")
    elif fail_count == 0:
        overall = "applied"
    elif ok_count > 0:
        overall = "partial"
    else:
        overall = "failed"

    batch_out = errors.enrich_result_next_actions({
        "status": overall,
        "dryRun": dry_run,
        "counts": {
            "total": len(entries),
            "succeeded": ok_count,
            "failed": fail_count,
        },
        "items": results,
    })
    if overall == "applied" and not batch_out.get("nextAction"):
        created_names: list[str] = []
        created_scopes: set[str] = set()
        for item in results:
            tv = item.get("tagVerification") if isinstance(item, dict) else None
            if not isinstance(tv, dict):
                continue
            for tag in tv.get("createdTags") or []:
                name = str(tag.get("name") or "").strip() if isinstance(tag, dict) else ""
                if name and name not in created_names:
                    created_names.append(name)
            if tv.get("assetScope"):
                created_scopes.add(str(tv["assetScope"]))
        if created_names:
            scope_hint = "/".join(sorted(created_scopes)) if created_scopes else "image"
            batch_out["nextAction"] = (
                f"本批新建了顶层扁平根标签（{'、'.join(created_names)}，AI tag.write 不可设 parentId）。"
                f"后续打标请先调 library.manage(action='tags', scope='{scope_hint}') 优先复用 L2/L3 子/孙标签；"
                "若新标签应归属现有父级，请提示用户在 Web/App 或管理员会话调整父级（AI 凭据调 PATCH /tags/{id} 会返 403）。"
            )
    return batch_out
