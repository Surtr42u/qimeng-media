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

from . import client as http_client, errors, fileref, media_types, pathguard, tools_asset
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
_UPLOAD_CHAINED_META_KEYS = (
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


def _resolve_library_roots(libraries: dict[str, dict]) -> list[tuple[object, Path]]:
    resolved: list[tuple[object, Path]] = []
    for lib in libraries.values():
        lib_root = lib.get("rootPath")
        if isinstance(lib_root, str) and lib_root.strip():
            resolved.append((lib.get("id"), Path(lib_root).resolve(strict=False)))
    return resolved


def _validate_local_file(
    raw_path: str,
    roots: dict[str, Path],
    libraries: dict[str, dict],
    label: str,
    *,
    resolved_libraries: list[tuple[object, Path]] | None = None,
) -> dict:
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
    lib_roots = resolved_libraries if resolved_libraries is not None else _resolve_library_roots(libraries)
    for lib_id, resolved_lib in lib_roots:
        if _within(resolved, resolved_lib) or _within(candidate, resolved_lib):
            raise errors.source_in_library_root(
                f"{label} 位于已注册媒体库 {lib_id} 根内，请改用 asset.organize",
                {"libraryId": lib_id},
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

    resolved_libraries = _resolve_library_roots(libraries)
    batch_items: list[dict] = []
    preview_items: list[dict] = []
    for idx, entry in enumerate(raw_items):
        if not isinstance(entry, dict):
            raise errors.invalid_input(f"items[{idx}] 必须是对象")
        src = entry.get("sourcePath") or entry.get("path")
        if not src and entry.get("fileRef"):
            resolved_ref = fileref.resolve_input(None, entry["fileRef"], env=ctx.env)
            src = str(resolved_ref)
        checked = _validate_local_file(
            src, roots, libraries, f"items[{idx}]",
            resolved_libraries=resolved_libraries,
        )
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
        preview_item: dict = {
            "fileName": file_name,
            "directory": item_meta.get("directory", defaults.get("directory", "")),
            "sizeBytes": checked["sizeBytes"],
            "storageId": checked["storageId"],
        }
        inferred_scope = media_types.numbering_category(file_name)
        if inferred_scope in tools_asset.TAG_SCOPES:
            preview_item["assetScope"] = inferred_scope
        effective_tags = item_meta.get("tags", defaults.get("tags"))
        if effective_tags:
            preview_item["tags"] = effective_tags
        preview_items.append(preview_item)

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
    result = errors.enrich_result_next_actions(result)
    if result.get("status") == "applied" and not result.get("nextAction"):
        lib_kind = str(library.get("kind") or "").lower()
        if lib_kind == "normal":
            has_author = bool(
                defaults.get("authorIds") or defaults.get("newAuthorNames")
                or any(it.get("authorIds") or it.get("newAuthorNames") for it in batch_items)
            )
            has_tags = bool(
                defaults.get("tags") or defaults.get("tagIds")
                or any(it.get("tags") or it.get("tagIds") for it in batch_items)
            )
            if not has_author or not has_tags:
                result["nextAction"] = (
                    "入库已完成，请按需调 asset.update 补齐 source/characters/tags 与 authorIds"
                    "（未确认作者先关联常规作者「其他搁置」，打标前先调 library.manage(action='tags') 复用 L2/L3 子/孙标签）；"
                    "若来源于外部拾光 TG 待整理区，仅在确认真实 assetId 后再调 bot_archive_group / bot_purge_groups。"
                )
        elif lib_kind == "cos":
            result["nextAction"] = (
                "COS 入库已完成：回读查询须传 asset.query(cosOnly=true 或 includeCos=true)；"
                "若出现新 COS 博主，请核查 profile.xProfile，设非空 avatarUrl 后必跑 "
                "research.tool(action='avatar_fetch', urls=[<avatarUrl>], outDir='<授权写根>') → "
                "author.avatar.update(..., verifyReadback=true) 写入离线头像缓存。"
            )
    return result


def _extract_upload_metadata(effective_meta: dict) -> dict:
    """提取需在上传后串联调用 asset.update 写入的非空元数据字段。"""
    chained: dict = {}
    for key in _UPLOAD_CHAINED_META_KEYS:
        if key not in effective_meta or effective_meta[key] is None:
            continue
        val = effective_meta[key]
        if key == "source":
            if not isinstance(val, str):
                raise errors.invalid_input("source 必须是字符串")
            if val != "":
                chained[key] = val
        elif key in ("characters", "tags", "authorIds", "newAuthorNames"):
            if not isinstance(val, list):
                raise errors.invalid_input(f"{key} 必须是字符串数组")
            for idx, item in enumerate(val):
                if not isinstance(item, str) or not item.strip():
                    raise errors.invalid_input(f"{key}[{idx}] 必须是非空字符串")
            if val:
                chained[key] = [item.strip() for item in val]
        elif key == "characterEntries":
            if not isinstance(val, list):
                raise errors.invalid_input("characterEntries 必须是数组")
            if val:
                chained[key] = val
    return chained


def _resolve_tag_ids(
    ctx: ToolContext,
    tag_tokens: list[str],
    tag_cache: list[dict] | None,
    *,
    asset_scope: str,
) -> tuple[list[str], list[dict]]:
    """按资产所属 scope 查找/新建标签并解析为 tagIds（禁止跨池创建或混挂）。"""
    plan, updated_cache = tools_asset.resolve_asset_tags(
        ctx,
        asset_scope=asset_scope,
        tag_ids_in=None,
        tag_tokens_in=tag_tokens,
        catalog_cache=tag_cache,
        dry_run=False,
    )
    return plan["requestedIds"], updated_cache


def _format_metadata_error(exc: Exception) -> dict:
    if isinstance(exc, errors.ToolError):
        return {"code": exc.code, "message": exc.message}
    if isinstance(exc, http_client.HTTPStatusError):
        body = exc.body
        code = body.get("code") if isinstance(body, dict) and body.get("code") else "HTTP_ERROR"
        msg = (
            body.get("message")
            if isinstance(body, dict) and isinstance(body.get("message"), str) and body.get("message")
            else f"HTTP {exc.status}"
        )
        return {"code": str(code), "status": exc.status, "message": msg}
    if isinstance(exc, (http_client.NetworkError, http_client.ResponseError)):
        return {"code": exc.kind, "message": f"元数据写入网络或响应异常：{exc.kind}"}
    return {"code": "INTERNAL_ERROR", "message": f"元数据写入异常：{type(exc).__name__}"}


def _apply_upload_metadata(
    ctx: ToolContext,
    asset_id: str | None,
    meta_to_apply: dict,
    tag_cache: list[dict] | None,
    *,
    saved_asset: dict | None = None,
    fallback_file_name: str = "",
) -> tuple[bool, dict | None, dict | None, str, list[dict] | None]:
    """串联写入上传后元数据并回读校验；失败时返回清晰半成功指引，绝不误导重新上传。"""
    fields_list = ", ".join(sorted(meta_to_apply.keys()))
    if not isinstance(asset_id, str) or not asset_id.strip():
        return (
            False,
            None,
            {"code": "MISSING_ASSET_ID", "message": "上传响应缺少 assetId，无法自动串联写入元数据"},
            f"文件可能已上传成功，严禁重复上传；请先用 asset.query 核对刚入库资产的 assetId，再调用 asset.update 补写：{fields_list}。",
            tag_cache,
        )
    aid = asset_id.strip()
    update_payload: dict = {"assetId": aid}
    for key in ("source", "characters", "characterEntries", "authorIds", "newAuthorNames"):
        if key in meta_to_apply:
            update_payload[key] = meta_to_apply[key]
    try:
        if "tags" in meta_to_apply:
            asset_scope = tools_asset.infer_asset_tag_scope(
                saved_asset or {}, fallback_file_name=fallback_file_name
            )
            if not asset_scope:
                raise errors.invalid_input("无法推导已上传资产的标签作用域，请改用 asset.update 显式核对后补写标签")
            tag_ids, tag_cache = _resolve_tag_ids(
                ctx, meta_to_apply["tags"], tag_cache, asset_scope=asset_scope
            )
            update_payload["tagIds"] = tag_ids
        update_res = tools_asset.asset_update(ctx, update_payload)
        return True, update_res, None, "", tag_cache
    except Exception as exc:  # noqa: BLE001 - 半成功绝不吞掉已上传 assetId
        err_info = _format_metadata_error(exc)
        next_action = (
            f"文件已上传成功（assetId={aid}），严禁重复上传；"
            f"请直接调用 asset.update(assetId='{aid}', ...) 补写失败的元数据字段：{fields_list}。"
        )
        return False, None, err_info, next_action, tag_cache


def _format_upload_failure_item(idx: int, file_name: str, upload_id: str, exc: Exception) -> dict:
    item: dict = {
        "index": idx,
        "fileName": file_name,
        "uploadId": upload_id,
        "uploadSucceeded": False,
        "status": "failed",
    }
    if isinstance(exc, errors.ToolError):
        item["errorCode"] = exc.code
        item["message"] = exc.message
        if exc.recovery:
            item["recovery"] = exc.recovery
    elif isinstance(exc, http_client.HTTPStatusError):
        item["httpStatus"] = exc.status
        body = exc.body
        if isinstance(body, dict):
            if body.get("code"):
                item["errorCode"] = str(body["code"])
            if isinstance(body.get("message"), str):
                item["message"] = body["message"]
            details = body.get("details")
            if isinstance(details, dict):
                for key in ("detectedMediaType", "allowedMediaTypes", "suggestedLibraries"):
                    if key in details:
                        item[key] = details[key]
        item.setdefault("errorCode", "HTTP_ERROR")
        next_hint = getattr(exc, "next_action", "") or ""
        if next_hint:
            item["nextAction"] = next_hint
    elif isinstance(exc, (http_client.NetworkError, http_client.ResponseError)):
        item["errorCode"] = exc.kind
        item["message"] = f"上传网络或响应异常：{exc.kind}"
        if getattr(exc, "operation_may_have_completed", False):
            item["operationMayHaveCompleted"] = True
            item["recovery"] = "上传结果未知；请先按 assetId 或文件名回读目标库，勿盲目重传。"
    else:
        item["errorCode"] = "INTERNAL_ERROR"
        item["message"] = f"上传异常：{type(exc).__name__}"
    return item


def _normalize_upload_uuid(op_prefix: str | None, index: int | None = None) -> str:
    """将可选 operationId 归一为符合 OpenAPI format: uuid 的确定性合法 UUID。"""
    prefix = op_prefix.strip() if isinstance(op_prefix, str) else ""
    if not prefix:
        return str(uuid.uuid4())
    if index is not None:
        return str(uuid.uuid5(uuid.NAMESPACE_URL, f"qimeng-upload:{prefix}:{index}"))
    try:
        return str(uuid.UUID(prefix))
    except ValueError:
        return str(uuid.uuid5(uuid.NAMESPACE_URL, f"qimeng-upload:{prefix}"))


def _upload_ingest(ctx: ToolContext, payload: dict, library: dict) -> dict:
    """HTTP 流式上传兜底：支持单文件与批量（≤100 项）并串联 asset.update 写入元数据。"""
    defaults = _clean_metadata(payload)
    if isinstance(payload.get("defaults"), dict):
        defaults.update(_clean_metadata(payload["defaults"]))

    is_batch = bool(payload.get("folder")) or (
        isinstance(payload.get("paths"), list) and len(payload["paths"]) > 0
    ) or (
        isinstance(payload.get("items"), list) and len(payload["items"]) > 0
    )

    raw_items: list[dict] = []
    truncated_from = 0
    skipped_incomplete: list[dict] = []
    if payload.get("folder"):
        roots = _storage_roots(ctx)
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
            raw_items.append({"path": str(file_path)})
    elif isinstance(payload.get("paths"), list) and payload["paths"]:
        for raw_p in payload["paths"]:
            raw_items.append({"path": raw_p})
    elif isinstance(payload.get("items"), list) and payload["items"]:
        raw_items = list(payload["items"])
    else:
        raw_items = [{
            "path": payload.get("path"),
            "fileRef": payload.get("fileRef"),
            "fileName": payload.get("fileName"),
        }]

    if len(raw_items) > MAX_BATCH_ITEMS:
        raise errors.invalid_input(f"单批最多上传 {MAX_BATCH_ITEMS} 项，当前 {len(raw_items)} 项")

    prepared: list[dict] = []
    for idx, entry in enumerate(raw_items):
        if not isinstance(entry, dict):
            raise errors.invalid_input(f"items[{idx}] 必须是对象")
        src_path = entry.get("path") or entry.get("sourcePath")
        file_ref = entry.get("fileRef")
        path = fileref.resolve_input(src_path, file_ref, env=ctx.env)
        info = path.stat()
        label = f"items[{idx}]" if is_batch else "源文件"
        _assert_complete_local_file(path.name, int(info.st_size), label)
        file_name = entry.get("fileName") or path.name
        if not isinstance(file_name, str) or file_name != os.path.basename(file_name) \
                or any(c in file_name for c in ("/", "\\", "\ufffd")):
            raise errors.invalid_input(f"{label}.fileName 必须是无路径的有效 UTF-8 文件名" if is_batch else "fileName 必须是无路径的有效 UTF-8 文件名")
        item_meta = _clean_metadata(entry) if is_batch else {}
        effective_meta = {**defaults, **item_meta}
        chained_meta = _extract_upload_metadata(effective_meta)
        prepared.append({
            "path": path,
            "info": info,
            "fileName": file_name,
            "directory": effective_meta.get("directory", ""),
            "duplicatePolicy": effective_meta.get("duplicatePolicy"),
            "moveIgnored": effective_meta.get("move") is True,
            "itemMeta": item_meta,
            "chainedMeta": chained_meta,
        })

    _assert_cos_guard(library, defaults, [item["itemMeta"] for item in prepared])

    if not is_batch:
        single = prepared[0]
        if payload.get("dryRun") is True:
            res: dict = {
                "mode": "upload",
                "status": "dry_run",
                "dryRun": True,
                "libraryId": library.get("id"),
                "libraryName": library.get("name"),
                "fileName": single["fileName"],
                "directory": single["directory"],
                "sizeBytes": int(single["info"].st_size),
            }
            if single["chainedMeta"]:
                res["metadataToApply"] = single["chainedMeta"]
            if single["moveIgnored"]:
                res["warning"] = "mode='upload' 为流式上传，不会移动或删除本地源文件；move=true 已忽略。"
            return res

        upload_id = _normalize_upload_uuid(payload.get("operationId"))
        query: dict = {
            "libraryId": library["id"],
            "dir": single["directory"],
            "filename": single["fileName"],
            "uploadId": upload_id,
            "sourceMtime": single["info"].st_mtime_ns // 1_000_000,
        }
        if single["duplicatePolicy"]:
            query["duplicatePolicy"] = single["duplicatePolicy"]
        with single["path"].open("rb") as stream:
            saved = ctx.client.upload(
                "/api/v1/assets/upload",
                stream,
                length=int(single["info"].st_size),
                query=query,
            )
        if not isinstance(saved, dict):
            raise errors.internal_error("上传响应不是对象")
        base_res: dict = {
            "mode": "upload",
            "status": "applied",
            "libraryId": library["id"],
            "uploadId": upload_id,
            "asset": saved,
        }
        if single["moveIgnored"]:
            base_res["warning"] = "mode='upload' 为流式上传，不会移动或删除本地源文件；move=true 已忽略。"
        if saved.get("duplicateSkipped") is True:
            base_res["status"] = "skipped"
            base_res["duplicateSkipped"] = True
            base_res["metadataApplied"] = False
            asset_id = saved.get("id") or saved.get("assetId")
            if isinstance(asset_id, str) and asset_id.strip():
                base_res["assetId"] = asset_id.strip()
            return base_res
        if not single["chainedMeta"]:
            return base_res

        asset_id = saved.get("id") or saved.get("assetId")
        ok, meta_res, meta_err, next_action, _tag_cache = _apply_upload_metadata(
            ctx,
            asset_id,
            single["chainedMeta"],
            None,
            saved_asset=saved,
            fallback_file_name=single["fileName"],
        )
        base_res["uploadSucceeded"] = True
        if isinstance(asset_id, str) and asset_id.strip():
            base_res["assetId"] = asset_id.strip()
        base_res["metadataApplied"] = ok
        if ok:
            base_res["metadata"] = meta_res
        else:
            base_res["status"] = "partial"
            base_res["metadataError"] = meta_err
            base_res["nextAction"] = next_action
        return base_res

    if payload.get("dryRun") is True:
        preview_items = []
        for item in prepared:
            entry_preview: dict = {
                "fileName": item["fileName"],
                "directory": item["directory"],
                "sizeBytes": int(item["info"].st_size),
            }
            if item["chainedMeta"]:
                entry_preview["metadataToApply"] = item["chainedMeta"]
            preview_items.append(entry_preview)
        dry_res: dict = {
            "mode": "upload",
            "status": "dry_run",
            "dryRun": True,
            "libraryId": library.get("id"),
            "libraryName": library.get("name"),
            "libraryKind": library.get("kind"),
            "allowedMediaTypes": library.get("allowedMediaTypes") or [],
            "count": len(preview_items),
            "defaults": defaults,
            "items": preview_items,
        }
        warnings_list: list[str] = []
        if truncated_from:
            dry_res["folderTruncated"] = True
            dry_res["folderTotalMedia"] = truncated_from
        if skipped_incomplete:
            dry_res["skippedIncomplete"] = skipped_incomplete
            warnings_list.append(
                f"已自动跳过 {len(skipped_incomplete)} 个未完成或空文件，请勿强行入库或触发外部清理。"
            )
        if any(item["moveIgnored"] for item in prepared):
            warnings_list.append("mode='upload' 为流式上传，不会移动或删除本地源文件；move=true 已忽略。")
        if warnings_list:
            dry_res["warning"] = "；".join(warnings_list)
        return dry_res

    op_prefix = payload.get("operationId")
    results: list[dict] = []
    ingested_count = 0
    skipped_count = 0
    failed_count = 0
    metadata_failed_count = 0
    tag_cache: list[dict] | None = None

    for idx, item in enumerate(prepared):
        upload_id = _normalize_upload_uuid(op_prefix, None if len(prepared) == 1 else idx)
        query = {
            "libraryId": library["id"],
            "dir": item["directory"],
            "filename": item["fileName"],
            "uploadId": upload_id,
            "sourceMtime": item["info"].st_mtime_ns // 1_000_000,
        }
        if item["duplicatePolicy"]:
            query["duplicatePolicy"] = item["duplicatePolicy"]
        try:
            with item["path"].open("rb") as stream:
                saved = ctx.client.upload(
                    "/api/v1/assets/upload",
                    stream,
                    length=int(item["info"].st_size),
                    query=query,
                )
            if not isinstance(saved, dict):
                raise errors.internal_error("上传响应不是对象")
        except Exception as exc:  # noqa: BLE001 - 批量逐项保留结果，不丢已成功上传项
            failed_count += 1
            results.append(_format_upload_failure_item(idx, item["fileName"], upload_id, exc))
            continue

        asset_id = saved.get("id") or saved.get("assetId")
        if saved.get("duplicateSkipped") is True:
            skipped_count += 1
            skipped_entry: dict = {
                "index": idx,
                "fileName": item["fileName"],
                "uploadId": upload_id,
                "uploadSucceeded": False,
                "duplicateSkipped": True,
                "metadataApplied": False,
                "status": "skipped",
                "asset": saved,
            }
            if isinstance(asset_id, str) and asset_id.strip():
                skipped_entry["assetId"] = asset_id.strip()
            results.append(skipped_entry)
            continue

        ingested_count += 1
        entry_res: dict = {
            "index": idx,
            "fileName": item["fileName"],
            "uploadId": upload_id,
            "uploadSucceeded": True,
            "status": "ingested",
            "asset": saved,
        }
        if isinstance(asset_id, str) and asset_id.strip():
            entry_res["assetId"] = asset_id.strip()
        if item["chainedMeta"]:
            ok, meta_res, meta_err, next_action, tag_cache = _apply_upload_metadata(
                ctx,
                asset_id,
                item["chainedMeta"],
                tag_cache,
                saved_asset=saved,
                fallback_file_name=item["fileName"],
            )
            entry_res["metadataApplied"] = ok
            if ok:
                entry_res["metadata"] = meta_res
            else:
                metadata_failed_count += 1
                entry_res["status"] = "partial"
                entry_res["metadataError"] = meta_err
                entry_res["nextAction"] = next_action
        results.append(entry_res)

    if failed_count == 0 and metadata_failed_count == 0:
        status = "applied"
    elif ingested_count == 0:
        status = "failed"
    else:
        status = "partial"

    batch_res: dict = {
        "mode": "upload",
        "status": status,
        "libraryId": library["id"],
        "total": len(prepared),
        "ingested": ingested_count,
        "skipped": skipped_count,
        "failed": failed_count,
        "metadataFailed": metadata_failed_count,
        "items": results,
    }
    if metadata_failed_count > 0:
        batch_res["nextAction"] = (
            "部分文件已上传成功但元数据写入失败；严禁重新上传已成功项，请按 items[].nextAction 调用 asset.update 补写。"
        )
    warnings_list = []
    if truncated_from:
        batch_res["folderTruncated"] = True
        batch_res["folderTotalMedia"] = truncated_from
    if skipped_incomplete:
        batch_res["skippedIncomplete"] = skipped_incomplete
        warnings_list.append(
            f"已自动跳过 {len(skipped_incomplete)} 个未完成或空文件，请勿强行入库或触发外部清理。"
        )
    if any(item["moveIgnored"] for item in prepared):
        warnings_list.append("mode='upload' 为流式上传，不会移动或删除本地源文件；move=true 已忽略。")
    if warnings_list:
        batch_res["warning"] = "；".join(warnings_list)
    return errors.enrich_result_next_actions(batch_res)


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
