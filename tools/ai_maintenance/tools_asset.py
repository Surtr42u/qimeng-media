"""资产详情与一步直执行元数据更新：asset.detail / asset.update（Phase 5 D-12 / D-18 / §19）。

- asset.detail：只读读取单资产完整详情（外挂字幕摘要、sourceOrigin、characterEntries、指纹）；
- asset.update：一步直执行更新标签、显式出处/角色与常规作者，支持 dryRun=true；
  COS 库或 capabilities.authorAttach=false 的库强制拦截常规作者挂靠与常规出处/角色写入。
"""
from __future__ import annotations

from urllib import parse

from . import client as http_client, errors, validation
from .runtime import ToolContext

MAX_NEW_AUTHOR_NAMES = 20
MAX_TAG_IDS = 200
MAX_BATCH_UPDATE_ITEMS = 100
_UPDATE_FIELDS = (
    "tagIds",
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


def _update_single_asset(
    ctx: ToolContext,
    payload: dict,
    *,
    libraries_cache: dict[str, dict] | None = None,
    authors_cache: dict[str, dict] | None = None,
    dry_run: bool = False,
) -> dict:
    """单资产更新核心；批量调用时复用库/作者索引避免 N 次重复 GET。"""
    asset_id = _asset_id(payload)
    wants_tags = "tagIds" in payload and payload["tagIds"] is not None
    wants_source = _has_source_update(payload)
    wants_authors = _has_author_update(payload)
    if not (wants_tags or wants_source or wants_authors):
        raise errors.invalid_input(
            "至少提供一组更新字段：tagIds / (source|characters|characterEntries|resetToInferred) / (authorIds|newAuthorNames)"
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
    tag_ids: list[str] | None = None
    if wants_tags:
        tag_ids = _tag_ids(payload)
        planned["tags"] = {"before": _current_tag_ids(asset), "after": sorted(set(tag_ids))}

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
        return {
            "status": "dry_run",
            "dryRun": True,
            "assetId": asset_id,
            "fileName": asset.get("fileName"),
            "libraryId": library_id,
            "planned": planned,
        }

    applied_ops: list[str] = []
    if source_body is not None:
        ctx.client.put(_asset_path(asset_id) + "/source-characters", source_body)
        applied_ops.append("source-characters")
    if tag_ids is not None:
        ctx.client.put(_asset_path(asset_id) + "/tags", {"tagIds": tag_ids})
        applied_ops.append("tags")
    if author_ids is not None:
        body: dict = {"authorIds": author_ids}
        if new_names:
            body["newAuthorNames"] = new_names
        ctx.client.put(_asset_path(asset_id) + "/authors", body)
        applied_ops.append("authors")

    readback = _read_asset(ctx, asset_id)
    return {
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
        return _update_single_asset(ctx, payload, dry_run=dry_run)

    entries = _build_batch_entries(payload)
    # 批内只拉一次库列表；仅当批次内有作者更新时拉一次作者索引，避免 N 次重复 GET。
    libraries_cache = _library_map(ctx)
    needs_authors = any(_has_author_update(item) for item in entries)
    authors_cache = _authors_index(ctx) if needs_authors else None

    results: list[dict] = []
    ok_count = 0
    fail_count = 0
    for entry in entries:
        aid = entry["assetId"]
        try:
            item_res = _update_single_asset(
                ctx,
                entry,
                libraries_cache=libraries_cache,
                authors_cache=authors_cache,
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

    return {
        "status": overall,
        "dryRun": dry_run,
        "counts": {
            "total": len(entries),
            "succeeded": ok_count,
            "failed": fail_count,
        },
        "items": results,
    }
