"""只读查询/研究工具实现（Phase 5 §19 + 手机收件箱筛选 + 退役 maintenance 清理）。

- asset.query：透传 cosOnly/includeCos 与 missingAuthor/sourceOrigin/recentDays，
  传 COS libraryId 且省略 cosOnly/includeCos 时自动补查避免误返 0；
- author.query：支持 authorId 详情（COS 只读 profile.xProfile，绝不误调 400 的 sources）
  及 GET /api/v1/authors?type=...&q=...（匹配显示名/ID/别名/X handle）有界分页。
"""
from __future__ import annotations

import hashlib
import os
from pathlib import Path
import threading
import time
from urllib import parse

from . import artifact_ref, client as http_client, errors, fileref, pathguard

MAX_AUTHOR_PAGE_SIZE = 200
DEFAULT_AUTHOR_PAGE_SIZE = 50
MAX_AUTHOR_PAGE = 50
ASSET_LIMIT_MAX = 200
ASSET_DEFAULT_LIMIT = 60
MAX_ASSET_PAGE = 50
MAX_LENS_BYTES = 20 << 20
_AUTHORS_CACHE_TTL_SECONDS = 15.0
_AUTHORS_CACHE_LOCK = threading.Lock()
_AUTHORS_CACHE: dict[tuple[str, str], tuple[float, list]] = {}


def invalidate_authors_cache() -> None:
    """写工具执行后清空短 TTL 作者元数据缓存，确保后续详情查询读到最新状态。"""
    with _AUTHORS_CACHE_LOCK:
        _AUTHORS_CACHE.clear()


def _author_cache_key(ctx) -> tuple[str, str] | None:
    client = getattr(ctx, "client", None)
    base = getattr(client, "base", None)
    if not isinstance(base, str) or not base:
        return None
    token = getattr(client, "token", "")
    # 不存明文 token，仅用哈希区分同 origin 下不同凭据视角。
    token_fp = hashlib.sha256(str(token).encode("utf-8")).hexdigest()[:16] if token else ""
    return (base, token_fp)


def _list_authors_cached(ctx):
    key = _author_cache_key(ctx)
    now = time.monotonic()
    if key is not None:
        with _AUTHORS_CACHE_LOCK:
            entry = _AUTHORS_CACHE.get(key)
            if entry is not None and entry[0] > now:
                return entry[1]
    authors = ctx.client.get("/api/v1/authors")
    if key is not None and isinstance(authors, list):
        with _AUTHORS_CACHE_LOCK:
            _AUTHORS_CACHE[key] = (now + _AUTHORS_CACHE_TTL_SECONDS, authors)
    return authors

_ASSET_SORT_VALUES = ("default", "fileDate", "addedDate", "viewCount", "playCount",
                      "sizeBytes", "name", "favoriteAt")
_ASSET_MEDIA_TYPES = ("image", "animated_image", "video")
_SOURCE_ORIGINS = ("inferred", "explicit")
_TAG_MODES = ("fuzzy", "exact")


def _bool_query(value, name: str) -> str | None:
    if value is None:
        return None
    if not isinstance(value, bool):
        raise errors.invalid_input(f"{name} 必须是布尔值")
    return "true" if value else "false"


def _str_or_list(value, name: str):
    if value is None:
        return None
    if isinstance(value, str):
        return value
    if isinstance(value, list) and all(isinstance(item, str) for item in value):
        return value
    raise errors.invalid_input(f"{name} 必须是字符串或字符串数组")


def _asset_query_args(payload: dict) -> dict:
    limit = payload.get("limit")
    if limit is not None and (type(limit) is not int or not 1 <= limit <= ASSET_LIMIT_MAX):
        raise errors.invalid_input(f"limit 必须在 1..{ASSET_LIMIT_MAX}")
    media_type = payload.get("mediaType")
    if media_type is not None and media_type not in _ASSET_MEDIA_TYPES:
        raise errors.invalid_input("mediaType 必须是 image/animated_image/video")
    sort = payload.get("sort")
    if sort is not None and sort not in _ASSET_SORT_VALUES:
        raise errors.invalid_input("sort 取值不在 OpenAPI 枚举内")
    order = payload.get("order")
    if order is not None and order not in ("asc", "desc"):
        raise errors.invalid_input("order 必须是 asc 或 desc")
    source_origin = payload.get("sourceOrigin")
    if source_origin is not None and source_origin not in _SOURCE_ORIGINS:
        raise errors.invalid_input("sourceOrigin 必须是 inferred 或 explicit")
    tag_mode = payload.get("tagMode")
    if tag_mode is not None and tag_mode not in _TAG_MODES:
        raise errors.invalid_input("tagMode 必须是 fuzzy 或 exact")
    recent_days = payload.get("recentDays")
    if recent_days is not None and (type(recent_days) is not int or not 1 <= recent_days <= 365):
        raise errors.invalid_input("recentDays 必须在 1..365")
    return {
        "q": payload.get("q"),
        "libraryId": payload.get("libraryId"),
        "authorId": payload.get("authorId"),
        "directory": payload.get("directory"),
        "mediaType": media_type,
        "source": _str_or_list(payload.get("source"), "source"),
        "character": _str_or_list(payload.get("character"), "character"),
        "work": _str_or_list(payload.get("work"), "work"),
        "tagIds": _str_or_list(payload.get("tagIds"), "tagIds"),
        "tagMode": tag_mode,
        "sort": sort,
        "order": order,
        "includeCos": _bool_query(payload.get("includeCos"), "includeCos"),
        "cosOnly": _bool_query(payload.get("cosOnly"), "cosOnly"),
        "missingAuthor": _bool_query(payload.get("missingAuthor"), "missingAuthor"),
        "sourceOrigin": source_origin,
        "recentDays": recent_days,
    }


def _is_cos_library(ctx, library_id: str) -> bool:
    """只读探测目标 libraryId 是否为 COS 库，用于 §19 漏传 includeCos 防误返 0。"""
    try:
        libraries = ctx.client.get("/api/v1/libraries")
    except (http_client.HTTPStatusError, http_client.NetworkError, http_client.ResponseError):
        return False
    if not isinstance(libraries, list):
        return False
    for lib in libraries:
        if isinstance(lib, dict) and lib.get("id") == library_id:
            return lib.get("kind") == "cos"
    return False


def _fetch_asset_page(ctx, filters: dict, *, limit, cursor, page) -> dict:
    if page is None:
        data = ctx.client.get("/api/v1/assets", dict(filters, limit=limit, cursor=cursor))
        if not isinstance(data, dict):
            raise errors.internal_error("资产列表响应不是对象")
        return data
    if cursor:
        raise errors.invalid_input("page 与 cursor 不能同时使用")
    if type(page) is not int or not 1 <= page <= MAX_ASSET_PAGE:
        raise errors.invalid_input(f"page 必须在 1..{MAX_ASSET_PAGE}")
    page_limit = limit if limit is not None else ASSET_DEFAULT_LIMIT
    next_cursor = None
    for _ in range(page - 1):
        current = ctx.client.get("/api/v1/assets", dict(filters, limit=page_limit, cursor=next_cursor))
        if not isinstance(current, dict):
            raise errors.internal_error("资产列表响应不是对象")
        next_cursor = current.get("nextCursor")
        if not next_cursor:
            empty = {"items": [], "nextCursor": None}
            if "totalMatched" in current:
                empty["totalMatched"] = current["totalMatched"]
            return empty
        if not isinstance(next_cursor, str):
            raise errors.internal_error("nextCursor 不是字符串")
    data = ctx.client.get("/api/v1/assets", dict(filters, limit=page_limit, cursor=next_cursor))
    if not isinstance(data, dict):
        raise errors.internal_error("资产列表响应不是对象")
    return data


def asset_query(ctx, payload: dict) -> dict:
    filters = _asset_query_args(payload)
    limit = payload.get("limit")
    cursor = payload.get("cursor")
    page = payload.get("page")
    data = _fetch_asset_page(ctx, filters, limit=limit, cursor=cursor, page=page)

    # §19 防呆：传了 COS libraryId 但未显式指定 includeCos/cosOnly 且命中 0 条时，
    # 自动探测库 kind 并带 includeCos=true 重查一次，避免把 COS 库误判为空。
    if (
        filters.get("libraryId")
        and filters.get("includeCos") is None
        and filters.get("cosOnly") is None
        and not data.get("items")
        and _is_cos_library(ctx, str(filters["libraryId"]))
    ):
        retry_filters = dict(filters, includeCos="true")
        data = _fetch_asset_page(ctx, retry_filters, limit=limit, cursor=cursor, page=page)
        data = {
            **data,
            "cosAutoIncluded": True,
            "hint": "目标库为 COS 库，已自动附加 includeCos=true；建议显式传 includeCos=true 或 cosOnly=true。",
        }
    return data


def _author_id(payload: dict) -> str:
    value = payload.get("authorId")
    if not isinstance(value, str) or not value:
        raise errors.invalid_input("缺少作者 ID")
    if len(value) > 512 or any(ord(ch) < 32 for ch in value):
        raise errors.invalid_input("作者 ID 非法")
    return value


def _author_detail(ctx, author_id: str, *, include_sources: bool) -> dict:
    """读取单作者详情：COS 作者读 profile.xProfile，绝不误调会返 400 的 /sources。"""
    encoded = parse.quote(author_id, safe="")
    profile = ctx.client.get(f"/api/v1/authors/{encoded}/profile")
    author_meta = None
    try:
        authors = _list_authors_cached(ctx)
        if isinstance(authors, list):
            for item in authors:
                if isinstance(item, dict) and item.get("id") == author_id:
                    author_meta = item
                    break
    except (http_client.HTTPStatusError, http_client.NetworkError, http_client.ResponseError):
        author_meta = None

    author_type = (author_meta or {}).get("type")
    if not author_type:
        author_type = "cos" if author_id.startswith("cos_") else "regular"

    result: dict = {
        "authorId": author_id,
        "type": author_type,
        "author": author_meta,
        "profile": profile,
    }
    if include_sources:
        if author_type == "cos":
            result["sources"] = None
            result["sourcesSkippedReason"] = (
                "COS 作者由目录扫描派生，不支持 /sources 端点；请查看 profile.xProfile。"
            )
        else:
            result["sources"] = ctx.client.get(f"/api/v1/authors/{encoded}/sources")
    return result


def author_query(ctx, payload: dict) -> dict:
    """作者统一查询（§19）：支持 authorId 详情读取与 GET /api/v1/authors(type, q) 检索。"""
    if payload.get("authorId"):
        return _author_detail(
            ctx,
            _author_id(payload),
            include_sources=bool(payload.get("includeSources")),
        )

    author_type = payload.get("type")
    if author_type is not None and author_type not in ("regular", "cos"):
        raise errors.invalid_input("type 必须是 regular 或 cos")

    q = payload.get("q")
    legacy_name = payload.get("name")
    if q is not None and legacy_name is not None:
        raise errors.invalid_input("q 与旧参数 name 不能同时使用")
    q = legacy_name if q is None else q
    if q is not None and (not isinstance(q, str) or len(q) > 200):
        raise errors.invalid_input("q 必须是最多 200 个字符的字符串")
    q = q.strip() if isinstance(q, str) else ""

    limit = payload.get("limit")
    legacy_size = payload.get("size")
    if limit is not None and legacy_size is not None:
        raise errors.invalid_input("limit 与旧参数 size 不能同时使用")
    limit = legacy_size if limit is None else limit
    if limit is None:
        limit = DEFAULT_AUTHOR_PAGE_SIZE
    if type(limit) is not int or not 1 <= limit <= MAX_AUTHOR_PAGE_SIZE:
        raise errors.invalid_input(f"limit/size 必须在 1..{MAX_AUTHOR_PAGE_SIZE}")

    offset = payload.get("offset")
    page = payload.get("page")
    if offset is not None and page is not None:
        raise errors.invalid_input("offset 与 page 不能同时使用")
    if page is not None:
        if type(page) is not int or not 1 <= page <= MAX_AUTHOR_PAGE:
            raise errors.invalid_input(f"page 必须在 1..{MAX_AUTHOR_PAGE}")
        offset = (page - 1) * limit
    elif offset is None:
        offset = 0
    elif type(offset) is not int or offset < 0:
        raise errors.invalid_input("offset 必须是 ≥0 的整数")

    params: dict = {}
    if author_type:
        params["type"] = author_type
    if q:
        params["q"] = q
    data = ctx.client.get("/api/v1/authors", params or None)
    if not isinstance(data, list):
        raise errors.internal_error("作者列表响应不是数组")
    total = len(data)
    sliced = data[offset: offset + limit]
    return {
        "items": sliced,
        "totalMatched": total,
        "limit": limit,
        "offset": offset,
        "hasMore": offset + len(sliced) < total,
        "nextCursor": None,
    }


def research_context(ctx, payload: dict) -> dict:
    return ctx.client.get("/api/v1/research/context")


def _research_provider_name(value) -> str:
    if not isinstance(value, str):
        raise errors.invalid_input("provider 必须是字符串")
    value = value.strip()
    if not value:
        raise errors.invalid_input("provider 不能为空")
    if len(value) > 64 or any(ord(ch) < 33 or ord(ch) > 126 for ch in value):
        raise errors.invalid_input("provider 只能使用 1..64 个可打印 ASCII 字符")
    return value


def research_provider_query(ctx, payload: dict) -> dict:
    provider = _research_provider_name(payload.get("provider"))
    body = {"operation": payload.get("operation"), "target": payload.get("target")}
    limit = payload.get("limit")
    if limit is not None:
        body["options"] = {"limit": limit}
    return ctx.client.post(
        "/api/v1/research/providers/" + parse.quote(provider, safe="") + "/query",
        json_body=body,
    )


def _safe_filename(name: str) -> str:
    """multipart 头部的文件名只保留 ASCII 安全字符，避免 CR/LF 注入。"""
    cleaned = "".join(ch if ch.isascii() and (ch.isalnum() or ch in "._-") else "_" for ch in name)
    cleaned = cleaned.strip("._") or "image"
    return cleaned[:120]


def lens_multipart(file_path: str) -> tuple[bytes, str]:
    """本地预检扩展名与 20MiB 上限后编码 multipart；不把图片内容写进错误。"""
    if not isinstance(file_path, str) or not file_path:
        raise errors.invalid_input("缺少 file")
    name = os.path.basename(file_path) or "image"
    content_type = http_client.LENS_CONTENT_TYPES.get(os.path.splitext(name)[1].lower())
    if content_type is None:
        raise errors.invalid_input("file 仅支持 JPEG/PNG/WebP：扩展名须为 .jpg/.jpeg/.png/.webp")
    try:
        size = os.path.getsize(file_path)
    except OSError:
        raise errors.invalid_input("file 无法读取：文件不存在或不可访问") from None
    if size == 0:
        raise errors.invalid_input("file 是空文件")
    if size > MAX_LENS_BYTES:
        raise errors.invalid_input("file 超过 20MiB 上限")
    try:
        with open(file_path, "rb") as handle:
            payload = handle.read(MAX_LENS_BYTES + 1)
    except OSError:
        raise errors.invalid_input("file 无法读取：文件不存在或不可访问") from None
    if len(payload) > MAX_LENS_BYTES:
        raise errors.invalid_input("file 超过 20MiB 上限")
    boundary = "qimeng" + os.urandom(16).hex()
    head = (
        f"--{boundary}\r\n"
        f'Content-Disposition: form-data; name="file"; filename="{_safe_filename(name)}"\r\n'
        f"Content-Type: {content_type}\r\n\r\n"
    ).encode("utf-8")
    tail = f"\r\n--{boundary}--\r\n".encode("utf-8")
    return head + payload + tail, "multipart/form-data; boundary=" + boundary


def _resolve_lens_file_path(ctx, raw_path) -> str:
    """校验直传 file 位于 QIMENG_AI_READ_ROOTS 或 QIMENG_AI_STORAGES 授权根内且无链接段。"""
    if not isinstance(raw_path, str) or not raw_path.strip():
        raise errors.invalid_input("缺少 file")
    env = dict(getattr(ctx, "env", None) or {})
    try:
        resolved = pathguard.resolve_local_path(
            raw_path, env=env, must_exist=False, kind="file", mode="read"
        )
        return str(resolved)
    except errors.ToolError as first_err:
        roots = fileref.storages(env)
        if not roots:
            raise first_err
        candidate = Path(raw_path.strip())
        if not candidate.is_absolute() or ".." in candidate.parts:
            raise first_err
        cand_resolved = candidate.resolve(strict=False)
        matched_root = None
        for root in roots.values():
            try:
                cand_resolved.relative_to(root)
                matched_root = root
                break
            except ValueError:
                continue
        if matched_root is None:
            raise first_err
        try:
            candidate.relative_to(matched_root)
            link_target = candidate
        except ValueError:
            link_target = cand_resolved
        pathguard.assert_no_link_segments(link_target, matched_root, kind="file")
        if candidate.exists() and (candidate.is_symlink() or pathguard.is_linkish(candidate)):
            raise errors.path_unsafe("file 不能是符号链接/junction")
        return str(cand_resolved)


def research_lens(ctx, payload: dict) -> dict:
    file_value = payload.get("file")
    ref_value = payload.get("artifactRef")
    has_file = file_value not in (None, "")
    has_ref = ref_value not in (None, "")
    if has_file and has_ref:
        raise errors.invalid_input("file 与 artifactRef 只能提供一个")
    if not has_file and not has_ref:
        raise errors.invalid_input("必须提供 file 或 artifactRef")
    if has_ref:
        if not getattr(ctx, "rulepack_version", ""):
            raise errors.artifact_context_invalid("当前上下文缺少规则版本，无法解析 artifactRef")
        file_value = str(artifact_ref.resolve_path(
            ref_value, env=ctx.env, rulepack_version=ctx.rulepack_version))
    else:
        file_value = _resolve_lens_file_path(ctx, file_value)
    body, content_type = lens_multipart(file_value)
    return ctx.client.post(
        "/api/v1/research/lens",
        data=body,
        content_type=content_type,
        timeout=http_client.LENS_TIMEOUT_SECONDS,
    )
