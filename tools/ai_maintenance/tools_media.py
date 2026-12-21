"""媒体目录规范化辅助与遗留 media.organize.prepare 兼容层。

- `_directory` 被 `tools_ingest_v2.py` 与 `tools_organize.py` 生产复用；
- `media_organize_prepare` 保留供既有内容扫描/命名规划单测回归（实际整理写入已收敛到
  `asset.organize` / Go `POST /api/v1/assets/batch-organize`）。
"""
from __future__ import annotations

import re

from . import errors
from .runtime import ToolContext

MAX_LIST_PAGES = 20
ASSET_PAGE_LIMIT = 200


def engine_module():
    """返回 media_naming 模块；不存在时返回 None（不抛 ImportError）。"""
    try:
        from . import media_naming  # 局部导入：允许引擎晚于工具核心落地
        return media_naming
    except ImportError:
        return None


def engine_version() -> str:
    module = engine_module()
    return getattr(module, "ENGINE_VERSION", "") if module is not None else ""


def _require_engine():
    module = engine_module()
    if module is None:
        raise errors.tool_not_implemented(
            "media.organize.prepare/apply",
            "缺少 tools/ai_maintenance/media_naming.py 命名引擎（由发布物安装后可用）")
    return module


def _library_id(payload: dict) -> str:
    value = payload.get("libraryId")
    if not isinstance(value, str) or not value:
        raise errors.invalid_input("缺少 libraryId")
    if len(value) > 512 or any(ord(ch) < 32 for ch in value):
        raise errors.invalid_input("libraryId 非法")
    return value


_DRIVE_PREFIX = re.compile(r"^[A-Za-z]:")


def _directory(payload: dict) -> str:
    """规范化并校验库内相对目录（与 GET /assets 的 directory 参数语义对齐）。

    OpenAPI：directory 为空串=库根，只返回该目录的直接子文件、不递归；缺省=不
    过滤；绝对路径/盘符/../逃逸/保留设备名等由服务端 400。本地只做保守预检，
    最终仍以服务端校验为准——这里绝不把非法路径悄悄"修正"成另一个目录。
    """
    value = payload.get("directory", "")
    if not isinstance(value, str):
        raise errors.invalid_input("directory 必须是字符串")
    text = value.strip()
    if text == "":
        return ""
    if text.startswith(("/", "\\")) or _DRIVE_PREFIX.match(text):
        raise errors.invalid_input("directory 必须是库内相对路径（不能是绝对路径）")
    if "\\" in text:
        raise errors.invalid_input("directory 只能使用 / 分隔的库内相对路径")
    segments = text.split("/")
    if any(segment in ("", ".", "..") for segment in segments):
        raise errors.invalid_input("directory 不能包含空段、. 或 .. 路径段")
    return "/".join(segments)


def _list_library_files(ctx: ToolContext, library_id: str, directory: str) -> dict[str, str]:
    """有界翻页读取目标目录的直接子文件，返回 {fileName: assetId}。

    使用 GET /assets 的 directory 参数（库内相对目录精确匹配、不递归；空串=库根）
    让服务端做目录边界判断，避免客户端按 relPath 猜目录时把子目录文件或同前缀
    目录（a 与 ab）误选进来，也避免库根把全部递归文件当成候选。始终显式传
    directory（含空串），不依赖"缺省=不过滤"。页数有界，超限明确失败而不是静默截断。
    """
    files: dict[str, str] = {}
    cursor = None
    for _page in range(MAX_LIST_PAGES):
        data = ctx.client.get("/api/v1/assets", {"libraryId": library_id,
                                                "limit": ASSET_PAGE_LIMIT,
                                                "cursor": cursor,
                                                "directory": directory})
        if not isinstance(data, dict):
            raise errors.internal_error("资产列表响应不是对象")
        items = data.get("items")
        if not isinstance(items, list):
            raise errors.internal_error("资产列表 items 不是数组")
        for item in items:
            if not isinstance(item, dict):
                continue
            name = item.get("fileName")
            asset_id = item.get("id")
            if not isinstance(name, str) or not isinstance(asset_id, str):
                continue
            # 目录边界由服务端 directory 参数保证；返回条目都是该目录直接子文件。
            if name in files and files[name] != asset_id:
                raise errors.precondition_failed("目录内存在同名文件，无法安全规划命名",
                                                 {"fileName": name})
            files[name] = asset_id
        cursor = data.get("nextCursor")
        if not cursor:
            return files
    raise errors.invalid_input(
        f"目录资产超过 {MAX_LIST_PAGES * ASSET_PAGE_LIMIT} 个，超出命名规划上限；请缩小目录后再试")


def _naming_error(module, exc: Exception):
    """把引擎 NamingError 映射为工具错误码，保留 code 供自动化判断。"""
    code = getattr(exc, "code", "") or "engine_error"
    message = str(exc)
    details = {"code": code}
    if code == "lock_timeout":
        return errors.ToolError(
            "CONFLICT", message, category="conflict", exit_code=1,
            recovery=("另一批次可能正在对该库执行命名；稍后重试。锁目录不可写时可设 "
                      "QIMENG_AI_LOCK_DIR 指向可写目录；stale 锁需人工确认后清理，工具不自动删除。"),
            details=details)
    if code == "lock_stale":
        return errors.ToolError(
            "CONFLICT", message, category="conflict", exit_code=1,
            recovery="锁文件超过失效时限：人工确认没有进程持有后清理锁文件，再重新 prepare/apply。",
            details=details)
    mapping = {
        "invalid_request": errors.invalid_input,
        "duplicate_source": errors.invalid_input,
        "unknown_source": errors.invalid_input,
        "invalid_family": errors.invalid_input,
        "invalid_confidence": errors.invalid_input,
        "needs_confirmation": errors.not_confirmed,
        "stale_precondition": errors.precondition_failed,
        "plan_fingerprint_mismatch": errors.plan_fingerprint_mismatch,
        "target_conflict": errors.precondition_failed,
        "work_number_conflict": errors.precondition_failed,
        "work_number_gap": errors.precondition_failed,
        "readback_mismatch": errors.readback_mismatch,
    }
    factory = mapping.get(code)
    if factory is errors.plan_fingerprint_mismatch:
        return factory("plan", "plan")
    if factory is errors.not_confirmed:
        return factory("media.organize.apply")
    if factory is not None:
        return factory(message, details)
    return errors.internal_error("命名引擎错误：" + message, details)


def _engine_call(module, label: str, call):
    """调用引擎函数并把 NamingError 映射为工具错误；其他异常按内部缺陷处理。"""
    try:
        return call()
    except Exception as exc:  # noqa: BLE001
        if getattr(exc, "code", None):
            raise _naming_error(module, exc) from None
        raise errors.internal_error(label + "失败") from exc


def media_organize_prepare(ctx: ToolContext, payload: dict) -> dict:
    if payload.get("scan") is not None:
        # 本地内容扫描（M71）：只读对齐/去重/序号建议，不需要命名引擎，也不写业务数据。
        from . import media_scan  # 局部导入：仅 scan 模式需要内容指纹模块
        scan_payload = dict(payload)
        scan = dict(payload.get("scan") or {})
        root = scan.get("root")
        library_id = scan.get("libraryId")
        if root and library_id:
            raise errors.invalid_input("scan.root 与 scan.libraryId 只能提供一个")
        if library_id:
            library_id = _library_id({"libraryId": library_id})
            libraries = ctx.client.get("/api/v1/libraries") if ctx.client is not None else None
            if not isinstance(libraries, list):
                raise errors.internal_error("库列表响应不是数组")
            library = next((item for item in libraries
                            if isinstance(item, dict) and item.get("id") == library_id), None)
            if not isinstance(library, dict):
                raise errors.invalid_input("未找到指定库", details={"libraryId": library_id})
            root_path = library.get("rootPath")
            if not isinstance(root_path, str) or not root_path.strip():
                raise errors.invalid_input("库没有可扫描的 rootPath",
                                           details={"libraryId": library_id})
            scan["root"] = root_path
            scan_payload["scan"] = scan
        try:
            scan_plan = media_scan.build_scan_plan(scan_payload, env=ctx.env or {})
        except errors.ToolError:
            raise
        except Exception as exc:  # noqa: BLE001
            raise errors.internal_error("内容扫描失败") from exc
        return {
            "plan": scan_plan,
            "diagnostics": {
                "mode": "content-scan",
                "engineVersion": media_scan.SCAN_ENGINE_VERSION,
                "planStatus": scan_plan.get("status"),
                "impact": scan_plan.get("impact"),
                "suggestions": scan_plan.get("suggestions") or [],
                "notices": [
                    "内容扫描只读：不写文件、不移动、不删除、不请求业务写入 API。",
                    "review_remove 只是候选，必须人工逐条确认；变体标记不同的文件不得互删。",
                    "本地内容扫描的受控合并尚未实现（apply planned）；命名执行请用 libraryId+groups 模式。",
                ],
            },
        }
    module = _require_engine()
    library_id = _library_id(payload)
    directory = _directory(payload)
    groups = payload.get("groups")
    if not isinstance(groups, list) or not groups:
        raise errors.invalid_input("groups 必须是非空数组")
    current_files = _list_library_files(ctx, library_id, directory)
    library = None
    libraries = ctx.client.get("/api/v1/libraries")
    if isinstance(libraries, list):
        for item in libraries:
            if isinstance(item, dict) and item.get("id") == library_id:
                library = item
                break
    plan = _engine_call(
        module, "命名引擎 prepare_plan",
        lambda: module.prepare_plan(
            groups,
            sorted(current_files),
            instance=ctx.target,
            library={"id": library_id, "name": (library or {}).get("name")},
            directory=directory,
        ))
    if not isinstance(plan, dict):
        raise errors.internal_error("命名引擎返回的计划不是对象")
    return {"plan": plan, "diagnostics": {
        "engineVersion": engine_version(),
        "libraryId": library_id,
        "directory": directory,
        "currentFileCount": len(current_files),
        "planStatus": plan.get("status"),
        "preview": plan.get("preview") or [],
        "notices": [
            "命名计划必须人工确认；needs_confirmation 时不得直接 apply。",
            "apply 会重新读取目录现状并核对前置指纹，变化即拒绝。",
            "服务端同名自动改名视为冲突终止，不得当作命名成功。",
        ],
    }}
