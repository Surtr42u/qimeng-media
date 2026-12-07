"""同指纹重复资产管理：duplicate.manage（list 只读体检 / merge 高危事务合并）。

设计（Phase 4 D-11 + Phase 5 D-18）：
- list：调用 GET /api/v1/duplicates，返回同 SHA-256 重复组、字幕摘要与 crossKind/mergeable 提示；
- merge：高危写操作，未传 confirm=true 时先读预览并返回 CONFIRM_REQUIRED（绝不落盘）；
  确认后调用 POST /api/v1/duplicates/merge，副本移入回收站并随迁不冲突字幕，透传
  409 CROSS_LIBRARY_KIND_MERGE_FORBIDDEN / CONTENT_HASH_MISMATCH / IDEMPOTENCY_CONFLICT。
"""
from __future__ import annotations

from urllib.parse import quote

from . import client as http_client, errors
from .runtime import ToolContext

MAX_DUPLICATE_LIST_LIMIT = 200
MAX_MERGE_ASSETS = 100


def _asset_summary_best_effort(ctx: ToolContext, asset_id: str) -> dict:
    try:
        data = ctx.client.get("/api/v1/assets/" + quote(asset_id, safe=""))
        if isinstance(data, dict):
            return {
                "assetId": data.get("id") or asset_id,
                "fileName": data.get("fileName"),
                "libraryId": data.get("libraryId"),
                "relPath": data.get("relPath"),
                "sizeBytes": data.get("sizeBytes"),
                "subtitleCount": len(data.get("subtitles") or []),
            }
    except (http_client.HTTPStatusError, http_client.NetworkError, http_client.ResponseError):
        pass
    return {"assetId": asset_id}


def _action_list(ctx: ToolContext, payload: dict) -> dict:
    limit = payload.get("limit", 50)
    offset = payload.get("offset", 0)
    if type(limit) is not int or not 1 <= limit <= MAX_DUPLICATE_LIST_LIMIT:
        raise errors.invalid_input(f"limit 必须在 1..{MAX_DUPLICATE_LIST_LIMIT}")
    if type(offset) is not int or offset < 0:
        raise errors.invalid_input("offset 必须是 ≥0 的整数")
    kind = payload.get("kind")
    if kind is not None and kind not in ("normal", "cos"):
        raise errors.invalid_input("kind 必须是 normal 或 cos")
    query = {
        "limit": limit,
        "offset": offset,
        "libraryId": payload.get("libraryId"),
        "kind": kind,
    }
    data = ctx.client.get("/api/v1/duplicates", query)
    if not isinstance(data, dict):
        raise errors.internal_error("重复文件列表响应不是对象")
    return {"action": "list", **data}


def _action_merge(ctx: ToolContext, payload: dict) -> dict:
    keep_id = payload.get("keepAssetId")
    merge_ids = payload.get("mergeAssetIds")
    if not isinstance(keep_id, str) or not keep_id.strip():
        raise errors.invalid_input("merge 必须提供非空 keepAssetId")
    keep_id = keep_id.strip()
    if not isinstance(merge_ids, list) or not 1 <= len(merge_ids) <= MAX_MERGE_ASSETS:
        raise errors.invalid_input(f"mergeAssetIds 必须是 1..{MAX_MERGE_ASSETS} 项的非空数组")
    cleaned_merge: list[str] = []
    for pos, item in enumerate(merge_ids):
        if not isinstance(item, str) or not item.strip():
            raise errors.invalid_input(f"mergeAssetIds[{pos}] 必须是非空字符串")
        val = item.strip()
        if val == keep_id:
            raise errors.invalid_input("mergeAssetIds 不能包含 keepAssetId")
        if val in cleaned_merge:
            raise errors.invalid_input("mergeAssetIds 不能有重复项")
        cleaned_merge.append(val)

    idempotency_key = payload.get("idempotencyKey")
    if idempotency_key is not None and (not isinstance(idempotency_key, str) or len(idempotency_key) > 128):
        raise errors.invalid_input("idempotencyKey 必须是最多 128 字符的字符串")

    if payload.get("confirm") is not True:
        preview = {
            "keep": _asset_summary_best_effort(ctx, keep_id),
            "mergeToTrash": [_asset_summary_best_effort(ctx, aid) for aid in cleaned_merge[:10]],
            "mergeCount": len(cleaned_merge),
            "rule": "要求同 library.kind 且同 SHA-256；副本移入回收站，并集关联与浏览事件并随迁不冲突字幕。",
        }
        raise errors.confirm_required(
            "duplicate.manage",
            "合并重复资产属于高危操作，请向用户展示 preview 并确认后传 confirm=true。",
            preview=preview,
        )

    body: dict = {"keepAssetId": keep_id, "mergeAssetIds": cleaned_merge}
    if idempotency_key:
        body["idempotencyKey"] = idempotency_key
    result = ctx.client.post("/api/v1/duplicates/merge", json_body=body)
    if not isinstance(result, dict):
        raise errors.internal_error("重复资产合并响应不是对象")
    return {"action": "merge", "status": "applied", **result}


def duplicate_manage(ctx: ToolContext, payload: dict) -> dict:
    """同指纹重复资产统一入口：list / merge。"""
    action = str(payload.get("action") or "list").strip()
    if action == "list":
        return _action_list(ctx, payload)
    if action == "merge":
        return _action_merge(ctx, payload)
    raise errors.invalid_input("action 必须是 list 或 merge")
