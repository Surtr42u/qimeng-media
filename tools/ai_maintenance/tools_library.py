"""媒体库与标签池管理工具：library.manage（list / audit / set_policy / scan / tags）。

设计（Phase 5 D-18 + ADR-0060 T-04）：
- 彻底移除旧 tools_library_policy.py 中基于 rules.json 的硬编码库 UUID 表；
- list 动态读取 GET /api/v1/libraries（含 kind、allowedMediaTypes、capabilities）；
- audit 以服务端权威 allowedMediaTypes 为准分页巡检越界资产，对 kind=cos 自动附带
  includeCos=true 避免 §19 误报 0 项；
- set_policy 一步调用 PUT /api/v1/libraries/{libraryId}/allowed-media-types（支持 dryRun）；
- scan 触发 POST /api/v1/libraries/{libraryId}/scan 并回读 scanState；
- tags 只读读取双域层级标签树（GET /api/v1/tags，可选 scope / includeHidden）。
"""
from __future__ import annotations

from urllib.parse import quote

from . import errors
from .runtime import ToolContext

VALID_MEDIA_TYPES = ("image", "animated_image", "video")
VALID_TAG_SCOPES = ("video", "image")
DEFAULT_AUDIT_MAX_PER_LIBRARY = 500
MAX_AUDIT_PER_LIBRARY = 2000
MAX_TAG_TREE_DEPTH = 3


def _libraries(ctx: ToolContext) -> list[dict]:
    data = ctx.client.get("/api/v1/libraries")
    if not isinstance(data, list):
        raise errors.internal_error("库列表响应不是数组")
    return [item for item in data if isinstance(item, dict)]


def _find_library(libraries: list[dict], library_id: str) -> dict:
    for item in libraries:
        if item.get("id") == library_id:
            return item
    raise errors.library_not_found(library_id)


def _require_library_id(payload: dict) -> str:
    value = payload.get("libraryId")
    if not isinstance(value, str) or not value.strip() or any(ord(ch) < 32 for ch in value):
        raise errors.invalid_input("缺少合法 libraryId")
    return value.strip()


def _page_library_assets(ctx: ToolContext, library: dict, limit: int) -> tuple[list[dict], bool]:
    library_id = str(library.get("id") or "")
    is_cos = library.get("kind") == "cos"
    items: list[dict] = []
    cursor = None
    while True:
        query: dict = {"libraryId": library_id, "limit": 200}
        if is_cos:
            query["includeCos"] = "true"
        if cursor:
            query["cursor"] = cursor
        page = ctx.client.get("/api/v1/assets", query)
        if not isinstance(page, dict):
            raise errors.internal_error("资产列表响应不是对象")
        batch = page.get("items") or []
        if isinstance(batch, list):
            items.extend(batch)
        cursor = page.get("nextCursor")
        if not cursor:
            return items[:limit], False
        if len(items) >= limit:
            return items[:limit], True


def _action_list(ctx: ToolContext) -> dict:
    libraries = _libraries(ctx)
    return {"action": "list", "count": len(libraries), "libraries": libraries}


def _action_audit(ctx: ToolContext, payload: dict) -> dict:
    only_id = payload.get("libraryId")
    max_per = payload.get("maxPerLibrary", DEFAULT_AUDIT_MAX_PER_LIBRARY)
    if type(max_per) is not int or not 1 <= max_per <= MAX_AUDIT_PER_LIBRARY:
        raise errors.invalid_input(f"maxPerLibrary 必须在 1..{MAX_AUDIT_PER_LIBRARY}")
    libraries = _libraries(ctx)
    selected = [_find_library(libraries, only_id)] if only_id else libraries
    results = []
    for lib in selected:
        raw_allowed = lib.get("allowedMediaTypes")
        allowed = [str(item) for item in raw_allowed] if isinstance(raw_allowed, list) and raw_allowed else []
        allowed_set = set(allowed) if allowed else None
        items, truncated = _page_library_assets(ctx, lib, max_per)
        counts: dict[str, int] = {}
        violations = []
        for asset in items:
            if not isinstance(asset, dict):
                continue
            media_type = str(asset.get("mediaType") or "unknown")
            counts[media_type] = counts.get(media_type, 0) + 1
            if allowed_set is not None and media_type not in allowed_set:
                violations.append({
                    "assetId": asset.get("id"),
                    "fileName": asset.get("fileName"),
                    "mediaType": media_type,
                })
        results.append({
            "libraryId": lib.get("id"),
            "name": lib.get("name"),
            "kind": lib.get("kind"),
            "allowedMediaTypes": allowed,
            "fileCount": lib.get("fileCount"),
            "scanned": len(items),
            "truncated": truncated,
            "counts": counts,
            "violationCount": len(violations),
            "violations": violations[:50],
        })
    return {
        "action": "audit",
        "libraries": results,
        "summary": {
            "libraries": len(results),
            "violations": sum(item["violationCount"] for item in results),
            "unrestrictedLibraries": sum(1 for item in results if not item["allowedMediaTypes"]),
        },
    }


def _action_set_policy(ctx: ToolContext, payload: dict) -> dict:
    library_id = _require_library_id(payload)
    raw = payload.get("allowedMediaTypes")
    if not isinstance(raw, list):
        raise errors.invalid_input("set_policy 必须提供 allowedMediaTypes 数组（空数组表示不限制）")
    cleaned: list[str] = []
    for item in raw:
        if not isinstance(item, str) or item not in VALID_MEDIA_TYPES:
            raise errors.invalid_input(
                f"allowedMediaTypes 仅允许 {', '.join(VALID_MEDIA_TYPES)}，收到：{item!r}"
            )
        if item not in cleaned:
            cleaned.append(item)
    library = _find_library(_libraries(ctx), library_id)
    current = list(library.get("allowedMediaTypes") or [])
    if payload.get("dryRun") is True:
        return {
            "action": "set_policy",
            "status": "dry_run",
            "dryRun": True,
            "libraryId": library_id,
            "libraryName": library.get("name"),
            "before": current,
            "after": cleaned,
        }
    updated = ctx.client.put(
        "/api/v1/libraries/" + quote(library_id, safe="") + "/allowed-media-types",
        {"allowedMediaTypes": cleaned},
    )
    return {
        "action": "set_policy",
        "status": "applied",
        "libraryId": library_id,
        "libraryName": library.get("name"),
        "before": current,
        "after": updated.get("allowedMediaTypes", cleaned) if isinstance(updated, dict) else cleaned,
    }


def _action_scan(ctx: ToolContext, payload: dict) -> dict:
    library_id = _require_library_id(payload)
    _find_library(_libraries(ctx), library_id)
    ctx.client.post("/api/v1/libraries/" + quote(library_id, safe="") + "/scan")
    refreshed = _find_library(_libraries(ctx), library_id)
    return {
        "action": "scan",
        "status": "accepted",
        "libraryId": library_id,
        "libraryName": refreshed.get("name"),
        "scanState": refreshed.get("scanState"),
        "note": "202 仅表示扫描已受理，请通过 library.manage(action='list') 或资产回读确认完成。",
    }


def _build_tag_tree_summary(raw_tags: list[dict], *, scope: str | None, include_hidden: bool) -> dict:
    """将扁平标签数组装配为带路径、深度与子节点 ID 的紧凑树摘要（防成环死循环）。"""
    by_id: dict[str, dict] = {}
    children_by_parent: dict[str, list[str]] = {}
    for item in raw_tags:
        if not isinstance(item, dict):
            continue
        tid = item.get("id")
        if not isinstance(tid, str) or not tid:
            continue
        by_id[tid] = item
    for tid, item in by_id.items():
        pid = item.get("parentId")
        if isinstance(pid, str) and pid and pid in by_id and pid != tid:
            children_by_parent.setdefault(pid, []).append(tid)

    def _lineage(tid: str) -> tuple[list[str], int]:
        parts = [str(by_id[tid].get("name") or tid)]
        seen = {tid}
        cur = by_id[tid].get("parentId")
        while isinstance(cur, str) and cur and cur in by_id and cur not in seen and len(seen) <= MAX_TAG_TREE_DEPTH + 4:
            seen.add(cur)
            parts.append(str(by_id[cur].get("name") or cur))
            cur = by_id[cur].get("parentId")
        parts.reverse()
        return parts, len(parts)

    enriched: list[dict] = []
    by_scope: dict[str, int] = {"video": 0, "image": 0}
    roots: list[str] = []
    for tid, item in by_id.items():
        sc = str(item.get("scope") or "")
        if sc in by_scope:
            by_scope[sc] += 1
        pid = item.get("parentId")
        norm_pid = pid if isinstance(pid, str) and pid else None
        path_parts, depth = _lineage(tid)
        child_ids = sorted(children_by_parent.get(tid, ()))
        if norm_pid is None or norm_pid not in by_id:
            roots.append(tid)
        enriched.append({
            "id": tid,
            "scope": sc,
            "name": str(item.get("name") or ""),
            "parentId": norm_pid,
            "hidden": bool(item.get("hidden")),
            "fileCount": int(item.get("fileCount") or 0),
            "depth": depth,
            "path": "/".join(path_parts),
            "childIds": child_ids,
        })
    enriched.sort(key=lambda row: (row["scope"], row["path"], row["name"], row["id"]))
    roots.sort(key=lambda rid: (str(by_id[rid].get("scope") or ""), str(by_id[rid].get("name") or ""), rid))
    result: dict = {
        "action": "tags",
        "includeHidden": include_hidden,
        "count": len(enriched),
        "byScope": by_scope,
        "roots": roots,
        "tags": enriched,
    }
    if scope:
        result["scope"] = scope
    return result


def _action_tags(ctx: ToolContext, payload: dict) -> dict:
    raw_scope = payload.get("scope")
    scope: str | None = None
    if raw_scope is not None:
        if not isinstance(raw_scope, str) or raw_scope not in VALID_TAG_SCOPES:
            raise errors.invalid_input("scope 必须是 video 或 image")
        scope = raw_scope
    raw_hidden = payload.get("includeHidden")
    if raw_hidden is not None and not isinstance(raw_hidden, bool):
        raise errors.invalid_input("includeHidden 必须是布尔值")
    include_hidden = bool(raw_hidden)

    query: dict = {}
    if scope is not None:
        query["scope"] = scope
    if include_hidden:
        query["includeHidden"] = "true"
    data = ctx.client.get("/api/v1/tags", query or None)
    if not isinstance(data, list):
        raise errors.internal_error("标签列表响应不是数组")
    return _build_tag_tree_summary(data, scope=scope, include_hidden=include_hidden)


def library_manage(ctx: ToolContext, payload: dict) -> dict:
    """统一媒体库与标签池管理入口：list / audit / set_policy / scan / tags。"""
    action = str(payload.get("action") or "list").strip()
    if action == "list":
        return _action_list(ctx)
    if action == "audit":
        return _action_audit(ctx, payload)
    if action == "set_policy":
        return _action_set_policy(ctx, payload)
    if action == "scan":
        return _action_scan(ctx, payload)
    if action == "tags":
        return _action_tags(ctx, payload)
    raise errors.invalid_input("action 必须是 list / audit / set_policy / scan / tags")
