"""一步直执行媒体入库：asset.ingest（local 批量快路径 + folder 展开 + upload 兜底）。

设计（Phase 5 D-18 + §19）：
- 默认 mode="local" 走 POST /api/v1/libraries/{id}/ingest-local/batch（单批 ≤100 项），
  支持共享 defaults 与逐项初始元数据（authors/tags/source/characters/characterEntries/duplicatePolicy）；
- 支持 folder / storageId 直接安全展开目录中的媒体文件（落实 §19 cos_pack_ingest 快路径），
  拒绝符号链接、目录逃逸与库根内源文件；
- COS 库（kind=cos 或 authorAttach=false）传入常规作者或出处/角色时提前清晰拒绝；
- 保留服务端 LIBRARY_MEDIA_TYPE_DISALLOWED 返回的 detectedMediaType、allowedMediaTypes、
  suggestedLibraries，绝不吞错；
- 支持 dryRun=true 预检（不落盘、不发写入请求）。
"""
from __future__ import annotations

import os
import stat
import uuid
from pathlib import Path
from urllib.parse import quote

from . import client as http_client, errors, fileref, media_types, pathguard
from .runtime import ToolContext
from .tools_media import _directory as normalize_directory

MAX_BATCH_ITEMS = 100
MAX_PATH_CHARS = 1024
MAX_FOLDER_DEPTH = 4
DUPLICATE_POLICIES = ("allow", "skip", "reject")
_METADATA_KEYS = (
    "directory",
    "move",
    "duplicatePolicy",
    "source",
    "characters",
    "characterEntries",
    "tags",
    "authorIds",
    "newAuthorNames",
)
_COS_FORBIDDEN_KEYS = ("authorIds", "newAuthorNames", "source", "characters", "characterEntries")


def _within(path: Path, root: Path) -> bool:
    try:
        Path(path).relative_to(Path(root))
        return True
    except ValueError:
        return False


def _libraries(ctx: ToolContext) -> dict[str, dict]:
    data = ctx.client.get("/api/v1/libraries")
    if not isinstance(data, list):
        raise errors.internal_error("库列表响应不是数组")
    return {
        item["id"]: item
        for item in data
        if isinstance(item, dict) and isinstance(item.get("id"), str)
    }


def _storage_roots(ctx: ToolContext) -> dict[str, Path]:
    roots = fileref.storages(dict(ctx.env or {}))
    if not roots:
        raise errors.not_in_storage_root(
            "未配置本地存储根（QIMENG_AI_STORAGES），无法核验本机入库源路径。",
            {"envVar": fileref.STORAGES_ENV},
        )
    return roots


def _incomplete_reasons(file_name: str, size_bytes: int) -> list[str]:
    reasons: list[str] = []
    if media_types.is_incomplete_temp_name(file_name):
        reasons.append("未完成下载临时后缀")
    if size_bytes == 0:
        reasons.append("0 字节空文件")
    return reasons


def _assert_complete_local_file(file_name: str, size_bytes: int, label: str, *, storage_id: str = "") -> None:
    reasons = _incomplete_reasons(file_name, size_bytes)
    if not reasons:
        return
    details: dict = {
        "fileName": file_name,
        "sizeBytes": size_bytes,
        "reason": "；".join(reasons),
    }
    if storage_id:
        details["storageId"] = storage_id
    raise errors.incomplete_media(
        f"{label} 疑似未完成或空文件（{'；'.join(reasons)}），禁止入库",
        details=details,
    )


def _validate_local_file(raw_path: str, roots: dict[str, Path], libraries: dict[str, dict], label: str) -> dict:
    if not isinstance(raw_path, str) or not raw_path.strip():
        raise errors.invalid_input(f"{label} 必须是非空路径字符串")
    text = raw_path.strip()
    if len(text) > MAX_PATH_CHARS or any(ord(ch) < 32 for ch in text):
        raise errors.path_unsafe(f"{label} 路径超长或含控制字符")
    candidate = Path(text)
    if not candidate.is_absolute():
        raise errors.invalid_input(f"{label} 必须是绝对路径")
    if ".." in candidate.parts:
        raise errors.path_unsafe(f"{label} 不能包含 .. 路径段")
    resolved = candidate.resolve(strict=False)
    matches = [
        (len(root.parts), sid, root)
        for sid, root in roots.items()
        if _within(resolved, root) or _within(candidate, root)
    ]
    if not matches:
        raise errors.not_in_storage_root(f"{label} 不在任何已授权的 QIMENG_AI_STORAGES 存储根内")
    _depth, storage_id, root = max(matches, key=lambda item: (item[0], item[1]))
    target_for_links = candidate if _within(candidate, root) else resolved
    pathguard.assert_no_link_segments(target_for_links, root, kind=label)
    try:
        info = os.lstat(candidate)
    except OSError:
        raise errors.invalid_input(f"{label} 指向的文件不存在或不可访问") from None
    if stat.S_ISLNK(info.st_mode) or pathguard.is_linkish(candidate):
        raise errors.path_unsafe(f"{label} 是符号链接/junction，禁止入库")
    if not stat.S_ISREG(info.st_mode):
        raise errors.invalid_input(f"{label} 必须是普通文件")
    for lib in libraries.values():
        lib_root = lib.get("rootPath")
        if isinstance(lib_root, str) and lib_root.strip():
            resolved_lib = Path(lib_root).resolve(strict=False)
            if _within(resolved, resolved_lib) or _within(candidate, resolved_lib):
                raise errors.source_in_library_root(
                    f"{label} 位于已注册媒体库 {lib.get('id')} 根内，请改用 asset.organize",
                    {"libraryId": lib.get("id")},
                )
    size_bytes = int(info.st_size)
    _assert_complete_local_file(candidate.name, size_bytes, label, storage_id=storage_id)
    return {
        "sourcePath": str(candidate),
        "fileName": candidate.name,
        "storageId": storage_id,
        "sizeBytes": size_bytes,
    }


def _resolve_folder(folder: str, storage_id: str | None, roots: dict[str, Path]) -> tuple[Path, Path, str]:
    if not isinstance(folder, str) or not folder.strip():
        raise errors.invalid_input("folder 必须是非空字符串")
    text = folder.strip()
    if len(text) > MAX_PATH_CHARS or any(ord(ch) < 32 for ch in text):
        raise errors.path_unsafe("folder 路径超长或含控制字符")

    if storage_id:
        if storage_id not in roots:
            raise errors.not_in_storage_root(
                f"storageId={storage_id!r} 未在 QIMENG_AI_STORAGES 中配置",
                {"availableStorages": sorted(roots.keys())},
            )
        root = roots[storage_id]
        raw_p = Path(text)
        candidate = raw_p if raw_p.is_absolute() else (root / text)
        if ".." in raw_p.parts:
            raise errors.path_unsafe("folder 不能包含 .. 路径段")
        resolved = candidate.resolve(strict=False)
        if not (_within(resolved, root) or _within(candidate, root)):
            raise errors.not_in_storage_root("folder 超出指定 storageId 授权根")
        target = candidate if _within(candidate, root) else resolved
        pathguard.assert_no_link_segments(target, root, kind="folder")
        return candidate, root, storage_id

    candidate = Path(text)
    if not candidate.is_absolute():
        raise errors.invalid_input("未传 storageId 时，folder 必须是绝对路径")
    if ".." in candidate.parts:
        raise errors.path_unsafe("folder 不能包含 .. 路径段")
    resolved = candidate.resolve(strict=False)
    matches = [
        (len(root.parts), sid, root)
        for sid, root in roots.items()
        if _within(resolved, root) or _within(candidate, root)
    ]
    if not matches:
        raise errors.not_in_storage_root("folder 不在任何已授权的 QIMENG_AI_STORAGES 存储根内")
    _depth, sid, root = max(matches, key=lambda item: (item[0], item[1]))
    target = candidate if _within(candidate, root) else resolved
    pathguard.assert_no_link_segments(target, root, kind="folder")
    return candidate, root, sid


def _expand_folder_media(folder_path: Path, root: Path, *, recursive: bool) -> tuple[list[Path], int, list[dict]]:
    """安全展开目录内常规媒体文件（跳过隐藏/符号链接/非媒体/未完成或0字节文件），按相对路径稳定排序。"""
    try:
        info = os.lstat(folder_path)
    except OSError:
        raise errors.invalid_input("folder 不存在或不可访问") from None
    if stat.S_ISLNK(info.st_mode) or pathguard.is_linkish(folder_path):
        raise errors.path_unsafe("folder 不能是符号链接/junction")
    if not stat.S_ISDIR(info.st_mode):
        raise errors.invalid_input("folder 必须是目录")

    found: list[Path] = []
    skipped_incomplete: list[dict] = []

    def walk(current: Path, depth: int) -> None:
        try:
            entries = sorted(os.scandir(current), key=lambda e: e.name.lower())
        except OSError:
            return
        for entry in entries:
            if entry.name.startswith("."):
                continue
            entry_path = Path(entry.path)
            if entry.is_symlink() or pathguard.is_linkish(entry_path):
                continue
            if entry.is_file(follow_symlinks=False):
                ext = entry_path.suffix.lower()
                is_temp = media_types.is_incomplete_temp_name(entry.name)
                if not is_temp and ext not in media_types.MEDIA_EXTENSIONS:
                    continue
                try:
                    file_stat = entry.stat(follow_symlinks=False)
                except OSError:
                    continue
                size_bytes = int(file_stat.st_size)
                reasons = _incomplete_reasons(entry.name, size_bytes)
                if reasons:
                    skipped_incomplete.append({
                        "relativePath": entry_path.relative_to(folder_path).as_posix(),
                        "name": entry.name,
                        "sizeBytes": size_bytes,
                        "reason": "；".join(reasons),
                        "hint": "疑似未完成或空文件，已自动跳过；请等待下载完整后重试，严禁触发外部清理。",
                    })
                    continue
                found.append(entry_path)
            elif recursive and depth < MAX_FOLDER_DEPTH and entry.is_dir(follow_symlinks=False):
                pathguard.assert_no_link_segments(entry_path, root, kind="folder")
                walk(entry_path, depth + 1)

    walk(folder_path, 0)
    total = len(found)
    return found[:MAX_BATCH_ITEMS], total, skipped_incomplete


def _assert_cos_guard(library: dict, defaults: dict, items: list[dict]) -> None:
    """§19 门禁：COS 库 authorAttach=false，禁止传常规作者或出处/角色字段。"""
    caps = library.get("capabilities") if isinstance(library.get("capabilities"), dict) else {}
    is_cos = library.get("kind") == "cos" or caps.get("authorAttach") is False
    if not is_cos:
        return
    violating = [k for k in _COS_FORBIDDEN_KEYS if defaults.get(k) not in (None, [], "")]
    for item in items:
        for k in _COS_FORBIDDEN_KEYS:
            if item.get(k) not in (None, [], "") and k not in violating:
                violating.append(k)
    if violating:
        raise errors.invalid_input(
            f"目标库为 COS 库（authorAttach=false），禁止传入 {', '.join(violating)}；"
            "COS 作者与作品由目录结构（directory='作者/作品'）扫描自动生成。",
            {"libraryId": library.get("id"), "forbiddenFields": violating},
        )


def _clean_metadata(obj: dict) -> dict:
    cleaned: dict = {}
    for key in _METADATA_KEYS:
        if key not in obj or obj[key] is None:
            continue
        val = obj[key]
        if key == "directory":
            val = normalize_directory({"directory": val})
        elif key == "duplicatePolicy" and val not in DUPLICATE_POLICIES:
            raise errors.invalid_input(f"duplicatePolicy 必须是 {' / '.join(DUPLICATE_POLICIES)}")
        cleaned[key] = val
    return cleaned


def _local_ingest(ctx: ToolContext, payload: dict, library: dict, libraries: dict[str, dict]) -> dict:
    roots = _storage_roots(ctx)
    defaults = _clean_metadata(payload)
    if isinstance(payload.get("defaults"), dict):
        defaults.update(_clean_metadata(payload["defaults"]))

    raw_items: list[dict] = []
    truncated_from = 0
    skipped_incomplete: list[dict] = []

    if payload.get("folder"):
        folder_path, root, _sid = _resolve_folder(
            payload["folder"], payload.get("storageId"), roots
        )
        expanded, total_found, skipped_incomplete = _expand_folder_media(
            folder_path, root, recursive=bool(payload.get("recursive"))
        )
        if not expanded:
            if skipped_incomplete:
                raise errors.incomplete_media(
                    "folder 内仅发现未完成或空文件，已全部跳过，禁止入库",
                    details={"skippedIncomplete": skipped_incomplete},
                )
            raise errors.invalid_input("folder 内未找到可入库的媒体文件")
        if total_found > MAX_BATCH_ITEMS:
            truncated_from = total_found
        for file_path in expanded:
            raw_items.append({"sourcePath": str(file_path)})
    elif isinstance(payload.get("paths"), list) and payload["paths"]:
        for raw_p in payload["paths"]:
            raw_items.append({"sourcePath": raw_p})
    elif isinstance(payload.get("items"), list) and payload["items"]:
        raw_items = list(payload["items"])
    else:
        raise errors.invalid_input("mode='local' 必须提供 paths、items 或 folder 之一")

    if len(raw_items) > MAX_BATCH_ITEMS:
        raise errors.invalid_input(f"单批最多入库 {MAX_BATCH_ITEMS} 项，当前 {len(raw_items)} 项")

    batch_items: list[dict] = []
    preview_items: list[dict] = []
    for idx, entry in enumerate(raw_items):
        if not isinstance(entry, dict):
            raise errors.invalid_input(f"items[{idx}] 必须是对象")
        src = entry.get("sourcePath") or entry.get("path")
        if not src and entry.get("fileRef"):
            resolved_ref = fileref.resolve_input(None, entry["fileRef"], env=ctx.env)
            src = str(resolved_ref)
        checked = _validate_local_file(src, roots, libraries, f"items[{idx}]")
        file_name = entry.get("fileName") or checked["fileName"]
        if not isinstance(file_name, str) or file_name != os.path.basename(file_name) \
                or any(c in file_name for c in ("/", "\\", "\ufffd")):
            raise errors.invalid_input(f"items[{idx}].fileName 必须是无路径有效文件名")
        item_meta = _clean_metadata(entry)
        req_item = {
            "sourcePath": checked["sourcePath"],
            "fileName": file_name,
            **item_meta,
        }
        batch_items.append(req_item)
        preview_items.append({
            "fileName": file_name,
            "directory": item_meta.get("directory", defaults.get("directory", "")),
            "sizeBytes": checked["sizeBytes"],
            "storageId": checked["storageId"],
        })

    _assert_cos_guard(library, defaults, batch_items)

    if payload.get("dryRun") is True:
        res: dict = {
            "mode": "local",
            "status": "dry_run",
            "dryRun": True,
            "libraryId": library.get("id"),
            "libraryName": library.get("name"),
            "libraryKind": library.get("kind"),
            "allowedMediaTypes": library.get("allowedMediaTypes") or [],
            "count": len(batch_items),
            "defaults": defaults,
            "items": preview_items,
        }
        if truncated_from:
            res["folderTruncated"] = True
            res["folderTotalMedia"] = truncated_from
        if skipped_incomplete:
            res["skippedIncomplete"] = skipped_incomplete
            res["warning"] = (
                f"已自动跳过 {len(skipped_incomplete)} 个未完成或空文件，请勿强行入库或触发外部清理。"
            )
        return res

    body: dict = {"items": batch_items}
    if "move" in defaults:
        body["move"] = bool(defaults["move"])
    else:
        body["move"] = True
    if "duplicatePolicy" in defaults:
        body["duplicatePolicy"] = defaults["duplicatePolicy"]
    if defaults:
        body["defaults"] = defaults

    library_id = str(library["id"])
    timeout = max(60.0, min(300.0, 20.0 + len(batch_items) * 2.0))
    served = ctx.client.post(
        "/api/v1/libraries/" + quote(library_id, safe="") + "/ingest-local/batch",
        json_body=body,
        timeout=timeout,
    )
    if not isinstance(served, dict):
        raise errors.internal_error("批量本机入库响应不是对象")
    result: dict = {
        "mode": "local",
        "status": "applied" if served.get("failed", 0) == 0 else "partial",
        "libraryId": library_id,
        **served,
    }
    if truncated_from:
        result["folderTruncated"] = True
        result["folderTotalMedia"] = truncated_from
    if skipped_incomplete:
        result["skippedIncomplete"] = skipped_incomplete
        result["warning"] = (
            f"已自动跳过 {len(skipped_incomplete)} 个未完成或空文件，请勿强行入库或触发外部清理。"
        )
    return errors.enrich_result_next_actions(result)


def _upload_ingest(ctx: ToolContext, payload: dict, library: dict) -> dict:
    """HTTP 流式上传兜底（仅非同机/小文件，完整透传服务端白名单拒绝与 suggestedLibraries）。"""
    path = fileref.resolve_input(payload.get("path"), payload.get("fileRef"), env=ctx.env)
    info = path.stat()
    _assert_complete_local_file(path.name, int(info.st_size), "源文件")
    file_name = payload.get("fileName") or path.name
    if not isinstance(file_name, str) or file_name != os.path.basename(file_name) \
            or any(c in file_name for c in ("/", "\\", "\ufffd")):
        raise errors.invalid_input("fileName 必须是无路径的有效 UTF-8 文件名")
    directory = normalize_directory({"directory": payload.get("directory", "")})
    dup_policy = payload.get("duplicatePolicy")
    if dup_policy is not None and dup_policy not in DUPLICATE_POLICIES:
        raise errors.invalid_input(f"duplicatePolicy 必须是 {' / '.join(DUPLICATE_POLICIES)}")

    if payload.get("dryRun") is True:
        return {
            "mode": "upload",
            "status": "dry_run",
            "dryRun": True,
            "libraryId": library.get("id"),
            "libraryName": library.get("name"),
            "fileName": file_name,
            "directory": directory,
            "sizeBytes": int(info.st_size),
        }

    upload_id = payload.get("operationId") or str(uuid.uuid4())
    query: dict = {
        "libraryId": library["id"],
        "dir": directory,
        "filename": file_name,
        "uploadId": upload_id,
        "sourceMtime": info.st_mtime_ns // 1_000_000,
    }
    if dup_policy:
        query["duplicatePolicy"] = dup_policy
    with path.open("rb") as stream:
        saved = ctx.client.upload("/api/v1/assets/upload", stream, length=int(info.st_size), query=query)
    if not isinstance(saved, dict):
        raise errors.internal_error("上传响应不是对象")
    return {
        "mode": "upload",
        "status": "applied",
        "libraryId": library["id"],
        "uploadId": upload_id,
        "asset": saved,
    }


def asset_ingest(ctx: ToolContext, payload: dict) -> dict:
    """统一媒体入库入口：默认 local 批量直入，可选 upload 兜底，支持 dryRun。"""
    library_id = payload.get("libraryId")
    if not isinstance(library_id, str) or not library_id.strip():
        raise errors.invalid_input("缺少 libraryId")
    library_id = library_id.strip()
    libraries = _libraries(ctx)
    library = libraries.get(library_id)
    if library is None:
        raise errors.library_not_found(library_id)

    mode = str(payload.get("mode") or "local").strip().lower()
    if mode == "local":
        return _local_ingest(ctx, payload, library, libraries)
    if mode == "upload":
        return _upload_ingest(ctx, payload, library)
    raise errors.invalid_input("mode 必须是 local 或 upload")
