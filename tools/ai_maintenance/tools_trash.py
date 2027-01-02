"""回收站统一工具：asset.trash（list 只读 / trash 高危需 confirm=true / restore 恢复）。

- 删除媒体只移入回收站，永久删除仅走独立管理操作，本模块绝不提供永久物理删除；
- action="trash" 未传 confirm=true 时返回目标资产预览与 CONFIRM_REQUIRED，绝不落盘。
"""
from __future__ import annotations

from urllib import parse

from . import client as http_client, errors
from .runtime import ToolContext

TRASH_PATH = "/api/v1/trash"


def _trash_id(payload: dict) -> str:
    value = payload.get("trashId")
    if not isinstance(value, str) or not value or len(value) > 512 \
            or any(ord(ch) < 32 for ch in value):
        raise errors.invalid_input("trashId 非法")
    return value


def _asset_id(payload: dict) -> str:
    value = payload.get("assetId")
    if not isinstance(value, str) or not value or len(value) > 512 \
            or any(ord(ch) < 32 for ch in value):
        raise errors.invalid_input("assetId 非法")
    return value


def _trash_items(ctx: ToolContext) -> list:
    data = ctx.client.get(TRASH_PATH)
    if not isinstance(data, list):
        raise errors.internal_error("回收站列表响应不是数组")
    return data


def _find(items: list, trash_id: str):
    for item in items:
        if isinstance(item, dict) and item.get("id") == trash_id:
            return item
    return None


def trash_restore(ctx: ToolContext, payload: dict) -> dict:
    trash_id = _trash_id(payload)
    before = _trash_items(ctx)
    entry = _find(before, trash_id)
    if entry is None:
        raise errors.precondition_failed(
            "回收站条目不存在或已恢复，未执行恢复",
            {"reason": "trash_item_not_found", "trashId": trash_id},
            mutation_rejected=True,
        )
    path = TRASH_PATH + "/" + parse.quote(trash_id, safe="") + "/restore"
    try:
        response = ctx.client.post(path)
    except http_client.HTTPStatusError as exc:
        if exc.status == 404:
            raise errors.precondition_failed("恢复时回收站条目已不存在，未写入",
                                             {"trashId": trash_id}) from None
        if exc.status == 409:
            raise errors.conflict("恢复被服务端拒绝（409），未确认写入结果",
                                  {"trashId": trash_id, "body": exc.body}) from None
        if exc.status == 403 and isinstance(exc.body, dict) \
                and exc.body.get("code") == "FORBIDDEN_SCOPE":
            raise errors.forbidden_scope("asset.trash", str(exc.body)[:500],
                                         {"status": exc.status}) from None
        raise
    after = _trash_items(ctx)
    if _find(after, trash_id) is not None:
        raise errors.readback_mismatch("恢复后条目仍在回收站", {"trashId": trash_id})
    return {
        "action": "restore",
        "status": "applied",
        "trashId": trash_id,
        "restored": {
            "fileName": entry.get("fileName"),
            "sizeBytes": entry.get("sizeBytes"),
            "deletedAt": entry.get("deletedAt"),
        },
        "result": response,
        "readback": {"stillInTrash": False, "remaining": len(after)},
    }


def _trash_move(ctx: ToolContext, payload: dict) -> dict:
    asset_id = _asset_id(payload)
    asset_path = "/api/v1/assets/" + parse.quote(asset_id, safe="")
    asset = ctx.client.get(asset_path)
    if not isinstance(asset, dict):
        raise errors.internal_error("资产详情响应不是对象")
    preview = {
        "assetId": asset_id,
        "fileName": asset.get("fileName"),
        "libraryId": asset.get("libraryId"),
        "relPath": asset.get("relPath"),
        "sizeBytes": asset.get("sizeBytes"),
        "note": "仅移入回收站，可通过 asset.trash(action='restore') 恢复。",
    }
    if payload.get("confirm") is not True:
        raise errors.confirm_required(
            "asset.trash",
            "移入回收站属于高危操作，请向用户展示 preview 并确认后传 confirm=true。",
            preview=preview,
        )
    ctx.client.delete(asset_path)
    gone = False
    try:
        ctx.client.get(asset_path)
    except http_client.HTTPStatusError as exc:
        if exc.status == 404:
            gone = True
        else:
            raise
    if not gone:
        raise errors.readback_mismatch("移入回收站后资产仍可读取", {"assetId": asset_id})
    out: dict = {
        "action": "trash",
        "status": "applied",
        "trashed": preview,
        "readback": {"assetRemovedFromLibrary": True},
    }
    file_name = asset.get("fileName")
    if isinstance(file_name, str) and file_name:
        from . import media_naming
        try:
            parsed = media_naming.parse_file_name(file_name)
        except media_naming.NamingError:
            parsed = None
        if parsed is not None and parsed.work_number is not None:
            out["nextAction"] = (
                f"原编号 {parsed.work_number} 已释放；若正在用合并版/新版替代旧件，"
                "先删完待替代旧分段再为新件强制补最小空号（如 1）；"
                "若新件已先入库为高序号，请立即调 asset.organize(namingPrefix=...) 强制回填最小空号。"
            )
    return out


def asset_trash_manage(ctx: ToolContext, payload: dict) -> dict:
    """回收站统一入口：list / trash（需 confirm=true） / restore。"""
    action = str(payload.get("action") or "list").strip()
    if action == "list":
        items = _trash_items(ctx)
        return {"action": "list", "count": len(items), "items": items}
    if action == "trash":
        return _trash_move(ctx, payload)
    if action == "restore":
        return trash_restore(ctx, payload)
    raise errors.invalid_input("action 必须是 list / trash / restore")
