"""服务端权威批量整理与缺号自省：asset.organize / asset.sequence_gaps（Phase 5 D-18/D-19）。

- asset.sequence_gaps：调用 GET /api/v1/assets/sequence-gaps 返回 existing/gaps/next 与字幕摘要；
- asset.organize：一步直执行 + 可选 dryRun=true，对接 POST /api/v1/assets/batch-organize
  （≤100 项改名/移动/namingPrefix+fillGaps 自动补号/字幕随迁），兼容单件参数简写。
"""
from __future__ import annotations

from . import errors
from .runtime import ToolContext

MAX_ORGANIZE_ITEMS = 100
MAX_GAPS_LIMIT = 200
_VALID_MEDIA_TYPES = ("image", "animated_image", "video")
_SINGLE_ITEM_KEYS = ("assetId", "targetLibraryId", "targetDirectory", "newName", "namingPrefix", "fillGaps")


def asset_sequence_gaps(ctx: ToolContext, payload: dict) -> dict:
    """查询同库/出处/角色/目录的权威编号序列、缺号与外挂字幕摘要。"""
    library_id = payload.get("libraryId")
    if not isinstance(library_id, str) or not library_id.strip():
        raise errors.invalid_input("缺少 libraryId")
    media_type = payload.get("mediaType")
    if media_type is not None and media_type not in _VALID_MEDIA_TYPES:
        raise errors.invalid_input("mediaType 必须是 image/animated_image/video")
    limit = payload.get("limit", 100)
    if type(limit) is not int or not 1 <= limit <= MAX_GAPS_LIMIT:
        raise errors.invalid_input(f"limit 必须在 1..{MAX_GAPS_LIMIT}")
    query: dict = {
        "libraryId": library_id.strip(),
        "source": payload.get("source"),
        "character": payload.get("character"),
        "directory": payload.get("directory"),
        "mediaType": media_type,
        "limit": limit,
    }
    data = ctx.client.get("/api/v1/assets/sequence-gaps", query)
    if not isinstance(data, dict):
        raise errors.internal_error("sequence-gaps 响应不是对象")
    return data


def _normalize_organize_items(payload: dict) -> list[dict]:
    items = payload.get("items")
    if items is None and payload.get("assetId"):
        items = [{key: payload[key] for key in _SINGLE_ITEM_KEYS if key in payload and payload[key] is not None}]
    if not isinstance(items, list) or not 1 <= len(items) <= MAX_ORGANIZE_ITEMS:
        raise errors.invalid_input(
            f"必须提供 1..{MAX_ORGANIZE_ITEMS} 项 items，或单件简写 assetId"
        )
    cleaned: list[dict] = []
    for idx, entry in enumerate(items):
        if not isinstance(entry, dict):
            raise errors.invalid_input(f"items[{idx}] 必须是对象")
        asset_id = entry.get("assetId")
        if not isinstance(asset_id, str) or not asset_id.strip():
            raise errors.invalid_input(f"items[{idx}].assetId 必须是非空字符串")
        item: dict = {"assetId": asset_id.strip()}
        for key in ("targetLibraryId", "targetDirectory", "newName", "namingPrefix"):
            if key in entry and entry[key] is not None:
                if not isinstance(entry[key], str):
                    raise errors.invalid_input(f"items[{idx}].{key} 必须是字符串")
                item[key] = entry[key]
        if "fillGaps" in entry and entry["fillGaps"] is not None:
            if not isinstance(entry["fillGaps"], bool):
                raise errors.invalid_input(f"items[{idx}].fillGaps 必须是布尔值")
            item["fillGaps"] = entry["fillGaps"]
        cleaned.append(item)
    return cleaned


def asset_organize(ctx: ToolContext, payload: dict) -> dict:
    """批量移动/重命名/按缺号补位（支持 dryRun=true，同步迁移外挂字幕）。"""
    items = _normalize_organize_items(payload)
    dry_run = bool(payload.get("dryRun"))
    body = {"dryRun": dry_run, "items": items}
    timeout = max(30.0, min(180.0, 15.0 + len(items) * 1.5))
    result = ctx.client.post("/api/v1/assets/batch-organize", json_body=body, timeout=timeout)
    if not isinstance(result, dict):
        raise errors.internal_error("batch-organize 响应不是对象")
    status = "dry_run" if dry_run else ("applied" if result.get("failed", 0) == 0 else "partial")
    return {"status": status, **result}
