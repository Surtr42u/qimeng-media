"""服务端权威批量整理与缺号自省：asset.organize / asset.sequence_gaps（Phase 5 D-18/D-19）。

- asset.sequence_gaps：调用 GET /api/v1/assets/sequence-gaps 返回 existing/gaps/next 与字幕摘要；
- asset.organize：一步直执行 + 可选 dryRun=true，对接 POST /api/v1/assets/batch-organize
  （≤100 项改名/移动/namingPrefix+fillGaps 自动补号/字幕随迁），兼容单件参数简写。
"""
from __future__ import annotations

import os

from . import errors
from .runtime import ToolContext
from .tools_media import _directory as normalize_directory

MAX_ORGANIZE_ITEMS = 100
MAX_GAPS_LIMIT = 200
MAX_FILENAME_CHARS = 255
_VALID_MEDIA_TYPES = ("image", "animated_image", "video")
_SINGLE_ITEM_KEYS = ("assetId", "targetLibraryId", "targetDirectory", "newName", "namingPrefix", "fillGaps")
_ILLEGAL_FILENAME_CHARS = set(':*?"<>|')


def _validate_filename_fragment(value: str, label: str, *, allow_empty: bool = False) -> str:
    """严格拦截路径穿越、分隔符、控制字符与非法文件名字符，避免下游静默清洗。"""
    if not value:
        if allow_empty:
            return ""
        raise errors.invalid_input(f"{label} 不能为空")
    if len(value) > MAX_FILENAME_CHARS:
        raise errors.invalid_input(f"{label} 超过 {MAX_FILENAME_CHARS} 字符上限")
    if "\ufffd" in value or any(ord(ch) < 32 or ord(ch) == 127 for ch in value):
        raise errors.invalid_input(f"{label} 包含控制字符或编码替换符")
    if "/" in value or "\\" in value or os.path.basename(value) != value:
        raise errors.invalid_input(f"{label} 不能包含路径分隔符或目录穿越段")
    if value in (".", "..") or value.strip(" .") == "":
        raise errors.invalid_input(f"{label} 不能为相对目录段或纯空白/点")
    if any(ch in _ILLEGAL_FILENAME_CHARS for ch in value):
        raise errors.invalid_input(f"{label} 包含非法文件名字符（:*?\"<>|）")
    return value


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
    compact = payload.get("compact", False)
    if compact is None:
        compact = False
    elif not isinstance(compact, bool):
        raise errors.invalid_input("compact 必须是布尔值")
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
    if not compact:
        return data
    out: dict = {}
    for key in ("libraryId", "libraryName", "directory", "prefix", "existing", "gaps", "gapsTruncated", "next"):
        if key in data:
            out[key] = data[key]
    out.setdefault("libraryId", library_id.strip())
    if "directory" not in out and payload.get("directory") is not None:
        out["directory"] = payload.get("directory")
    if "total" in data:
        out["total"] = data["total"]
    elif "totalScanned" in data:
        out["total"] = data["totalScanned"]
    return out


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
                val = entry[key]
                if key == "newName":
                    val = _validate_filename_fragment(val, f"items[{idx}].newName", allow_empty=False)
                elif key == "namingPrefix":
                    val = _validate_filename_fragment(val, f"items[{idx}].namingPrefix", allow_empty=True)
                elif key == "targetDirectory":
                    if "\ufffd" in val or any(ord(ch) < 32 or ord(ch) == 127 for ch in val):
                        raise errors.invalid_input(f"items[{idx}].targetDirectory 包含控制字符或编码替换符")
                    val = normalize_directory({"directory": val})
                elif key == "targetLibraryId":
                    if not val.strip() or any(ord(ch) < 32 or ord(ch) == 127 for ch in val):
                        raise errors.invalid_input(f"items[{idx}].targetLibraryId 非法")
                    val = val.strip()
                item[key] = val
        if "fillGaps" in entry and entry["fillGaps"] is not None:
            if not isinstance(entry["fillGaps"], bool):
                raise errors.invalid_input(f"items[{idx}].fillGaps 必须是布尔值")
            item["fillGaps"] = entry["fillGaps"]
        if item.get("namingPrefix"):
            # 强制补最小空号：任何非空 namingPrefix 均强制启用 fillGaps=True，
            # 无论调用方漏传或显式传 false。
            item["fillGaps"] = True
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
    failed = int(result.get("failed", 0) or 0)
    applied = int(result.get("applied", 0) or 0)
    if dry_run:
        status = "dry_run"
    elif failed == 0:
        status = "applied"
    elif applied == 0:
        status = "failed"
    else:
        status = "partial"
    out: dict = {"status": status, **result}
    if not dry_run and status in ("applied", "partial"):
        resp_items = result.get("items") if isinstance(result.get("items"), list) else []
        has_warnings = bool(result.get("warnings")) or any(
            isinstance(it, dict) and bool(it.get("warnings")) for it in resp_items
        )
        has_renamed = any(
            isinstance(it, dict)
            and it.get("status") != "failed"
            and (
                bool(it.get("renamed"))
                or bool(it.get("newName"))
                or (
                    it.get("fromRelPath")
                    and it.get("toRelPath")
                    and it.get("fromRelPath") != it.get("toRelPath")
                )
                or (
                    it.get("beforeName")
                    and it.get("afterName")
                    and it.get("beforeName") != it.get("afterName")
                )
                or it.get("action") in ("rename", "move", "renamed", "moved")
            )
            for it in resp_items
        ) or (
            applied > 0
            and any(bool(it.get("newName") or it.get("namingPrefix")) for it in items)
        )
        hints: list[str] = []
        if has_renamed:
            hints.append("若修改了系列基名，请调 asset.update 显式回写 characters，避免推断器把系列名误作角色")
        if has_warnings:
            hints.append("检测到外挂字幕冲突 warnings，请人工核查且严禁静默覆盖既有字幕")
        if hints:
            out["nextAction"] = "；".join(hints) + "。"
    return out
