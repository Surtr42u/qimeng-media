"""作者一步直执行写入与离线头像缓存更新：author.upsert / author.avatar.update。

设计（Phase 5 D-18 + §21.4 + #15 OpenAPI 契约）：
- author.upsert：
  - create：POST /api/v1/authors（按名新建/复用常规作者，支持 dryRun）
  - profile：GET+合并+PUT /api/v1/authors/{authorId}/profile（一步直执行，支持 dryRun）
  - sources：PUT /api/v1/authors/{authorId}/sources（仅常规作者，COS 提前清晰拒绝，支持 dryRun）
  - rename：PUT /api/v1/authors/{authorId}（仅常规作者，支持 dryRun）
  - merge：POST /api/v1/authors/merge（高危不可撤销，未传 confirm=true 返回预览 + CONFIRM_REQUIRED）
- author.avatar.update（§21.4）：
  - 接受授权本地 avatarPath / fileRef 或标准 RFC 4648 avatarDataBase64（拒 data: 前缀与空白）；
  - 本地严格校验 PNG/JPEG/GIF/WebP 魔数头与 ≤2 MiB（Base64 ≤2796204）；
  - 调用 PUT /api/v1/authors/{authorId}/profile/avatar（支持 expectedAvatarUrl/expectedRevision/dryRun）；
  - 可选 verifyReadback=true 调 GET /api/v1/authors/{authorId}/profile/avatar 校验 200+Content-Type
    （fake-IP 下离线直通，绝不把原始图片字节或 Base64 写入 MCP 响应）。
"""
from __future__ import annotations

import base64
import binascii
import json
from pathlib import Path
from urllib.parse import quote

from . import errors, fileref, pathguard, tools_author, validation
from .runtime import ToolContext

MAX_AVATAR_BYTES = 2 * 1024 * 1024  # 2 MiB（对齐 CreatorProfileAvatarWrite）
MAX_AVATAR_BASE64_LEN = 2796204
VALID_UPSERT_ACTIONS = ("create", "profile", "sources", "rename", "merge")
VALID_SOURCES_MODES = ("replace", "append")


def _sniff_avatar_mime(data: bytes) -> str | None:
    """仅允许 PNG / JPEG / GIF / WebP 魔数头（与服务端 creatorprofile 契约一致）。"""
    if len(data) < 12:
        return None
    if data.startswith(b"\x89PNG\r\n\x1a\n"):
        return "image/png"
    if data.startswith(b"\xff\xd8\xff"):
        return "image/jpeg"
    if data.startswith((b"GIF87a", b"GIF89a")):
        return "image/gif"
    if data[:4] == b"RIFF" and data[8:12] == b"WEBP":
        return "image/webp"
    return None


def _author_id(payload: dict, key: str = "authorId") -> str:
    value = payload.get(key)
    if not isinstance(value, str) or not value.strip() or len(value) > 512 \
            or any(ord(ch) < 32 for ch in value):
        raise errors.invalid_input(f"缺少合法 {key}")
    return value.strip()


def _avatar_cache_next_action(author_id: str, profile_obj, *, avatar_url_changed: bool) -> str:
    """当保存后存在非空 avatarUrl 且本次变更或明确未缓存时，返回强制闭环 nextAction。"""
    if not isinstance(profile_obj, dict):
        return ""
    avatar_url = str(profile_obj.get("avatarUrl") or "").strip()
    if not avatar_url:
        return ""
    avatar_cached = profile_obj.get("avatarCached")
    if avatar_url_changed or avatar_cached is False:
        encoded_url = json.dumps(avatar_url, ensure_ascii=False)
        encoded_id = json.dumps(author_id, ensure_ascii=False)
        return (
            f"必须补齐离线头像缓存：立即调 research.tool(action='avatar_fetch', urls=[{encoded_url}], "
            "outDir='<授权写根>') 下载到本地，再调 "
            f"author.avatar.update(authorId={encoded_id}, avatarPath='<下载后的本地文件>', verifyReadback=true) "
            "落盘并回读校验。"
        )
    return ""


def _upsert_create(ctx: ToolContext, payload: dict) -> dict:
    display_name = payload.get("displayName")
    problems = validation.validate_author_name(display_name)
    if problems:
        raise errors.invalid_input("displayName 非法", details=problems)
    if payload.get("dryRun") is True:
        return {
            "action": "create",
            "status": "dry_run",
            "dryRun": True,
            "displayName": display_name,
        }
    created = ctx.client.post("/api/v1/authors", json_body={"displayName": display_name})
    created_id = (
        created.get("id").strip()
        if isinstance(created, dict) and isinstance(created.get("id"), str) and created.get("id").strip()
        else "<authorId>"
    )
    return {
        "action": "create",
        "status": "applied",
        "author": created,
        "nextAction": (
            f"请立即调 author.upsert(action='profile', authorId={json.dumps(created_id, ensure_ascii=False)}, "
            "profile=...) 补齐公开档案；若含非空 avatarUrl，须紧接着调 "
            "research.tool(action='avatar_fetch', urls=[<avatarUrl>], outDir='<授权写根>') 本地下载并调 "
            f"author.avatar.update(authorId={json.dumps(created_id, ensure_ascii=False)}, "
            "avatarPath='<下载后的本地文件>', verifyReadback=true) 写入离线头像缓存。"
        ),
    }


def _upsert_profile(ctx: ToolContext, payload: dict) -> dict:
    author_id = _author_id(payload)
    changes = payload.get("profile")
    if not isinstance(changes, dict) or not changes:
        raise errors.invalid_input("action='profile' 必须提供非空 profile 对象")
    encoded = quote(author_id, safe="")
    current_raw = ctx.client.get(f"/api/v1/authors/{encoded}/profile")
    current = tools_author._normalize_profile(current_raw)
    merged, notices = tools_author._merge_profile(current, changes)
    diff = tools_author._diff_profile(current, merged)
    changed_fields = [item["field"] for item in diff]
    if payload.get("dryRun") is True:
        res: dict = {
            "action": "profile",
            "status": "dry_run",
            "dryRun": True,
            "authorId": author_id,
            "revision": current.get("revision"),
            "changedFields": changed_fields,
            "diff": diff,
        }
        if notices:
            res["notices"] = notices
        return res
    if not diff:
        res = {
            "action": "profile",
            "status": "unchanged",
            "authorId": author_id,
            "revision": current.get("revision"),
            "profile": current_raw,
        }
        next_action = _avatar_cache_next_action(author_id, current_raw, avatar_url_changed=False)
        if next_action:
            res["avatarCacheRequired"] = True
            res["nextAction"] = next_action
        return res
    submission = tools_author._submission(merged)
    updated = ctx.client.put(f"/api/v1/authors/{encoded}/profile", submission)
    res = {
        "action": "profile",
        "status": "applied",
        "authorId": author_id,
        "changedFields": changed_fields,
        "profile": updated,
    }
    if notices:
        res["notices"] = notices
    effective_profile = updated if isinstance(updated, dict) else merged
    next_action = _avatar_cache_next_action(
        author_id,
        effective_profile,
        avatar_url_changed=("avatarUrl" in changed_fields),
    )
    if next_action:
        res["avatarCacheRequired"] = True
        res["nextAction"] = next_action
    return res


def _upsert_sources(ctx: ToolContext, payload: dict) -> dict:
    author_id = _author_id(payload)
    sources = payload.get("sources")
    if not isinstance(sources, list) or len(sources) > 32:
        raise errors.invalid_input("sources 必须是最多 32 项的字符串数组")
    cleaned: list[str] = []
    for pos, item in enumerate(sources):
        if not isinstance(item, str) or not item.strip() or len(item) > 500 or any(ord(c) < 32 for c in item):
            raise errors.invalid_input(f"sources[{pos}] 非法")
        cleaned.append(item.strip())
    mode = str(payload.get("mode") or "replace").strip()
    if mode not in VALID_SOURCES_MODES:
        raise errors.invalid_input("mode 必须是 replace 或 append")

    index = tools_author._authors_index(ctx.client)
    author = tools_author._author_or_fail(index, author_id)
    if author.get("type") != "regular":
        raise errors.invalid_input(
            "COS 作者不支持来源区（/sources）；COS 作者公开链接请写入 profile.xProfile。",
            {"authorId": author_id, "type": author.get("type")},
        )
    encoded = quote(author_id, safe="")
    before = ctx.client.get(f"/api/v1/authors/{encoded}/sources")
    if payload.get("dryRun") is True:
        return {
            "action": "sources",
            "status": "dry_run",
            "dryRun": True,
            "authorId": author_id,
            "mode": mode,
            "before": before,
            "sources": cleaned,
        }
    updated = ctx.client.put(f"/api/v1/authors/{encoded}/sources", {"sources": cleaned, "mode": mode})
    return {
        "action": "sources",
        "status": "applied",
        "authorId": author_id,
        "mode": mode,
        "result": updated,
    }


def _upsert_rename(ctx: ToolContext, payload: dict) -> dict:
    author_id = _author_id(payload)
    display_name = payload.get("displayName")
    problems = validation.validate_author_name(display_name)
    if problems:
        raise errors.invalid_input("displayName 非法", details=problems)
    index = tools_author._authors_index(ctx.client)
    author = tools_author._author_or_fail(index, author_id)
    if author.get("type") != "regular":
        raise errors.invalid_input(
            "COS 作者由目录扫描派生，禁止改名。",
            {"authorId": author_id, "type": author.get("type")},
        )
    if payload.get("dryRun") is True:
        return {
            "action": "rename",
            "status": "dry_run",
            "dryRun": True,
            "authorId": author_id,
            "beforeDisplayName": author.get("displayName"),
            "afterDisplayName": display_name,
        }
    encoded = quote(author_id, safe="")
    updated = ctx.client.put(f"/api/v1/authors/{encoded}", {"displayName": display_name})
    return {"action": "rename", "status": "applied", "author": updated}


def _upsert_merge(ctx: ToolContext, payload: dict) -> dict:
    source_id = _author_id(payload, "sourceAuthorId")
    target_id = _author_id(payload, "targetAuthorId")
    if source_id == target_id:
        raise errors.invalid_input("sourceAuthorId 与 targetAuthorId 不能相同")
    index = tools_author._authors_index(ctx.client)
    source = tools_author._author_or_fail(index, source_id)
    target = tools_author._author_or_fail(index, target_id)
    for label, entry in (("sourceAuthorId", source), ("targetAuthorId", target)):
        if entry.get("type") != "regular":
            raise errors.invalid_input(
                f"{label} 必须是常规作者（COS 作者不可合并）",
                {"authorId": entry.get("id"), "type": entry.get("type")},
            )
    preview = {
        "source": {
            "id": source_id,
            "displayName": source.get("displayName"),
            "fileCount": source.get("fileCount"),
        },
        "target": {
            "id": target_id,
            "displayName": target.get("displayName"),
            "fileCount": target.get("fileCount"),
        },
        "warning": "合并作者不可撤销：源作者行将被永久删除，其关联/别名/作品行并入目标作者。",
    }
    if payload.get("confirm") is not True:
        raise errors.confirm_required(
            "author.upsert",
            "合并作者属于高危不可撤销操作，请向用户展示 preview 并确认后传 confirm=true。",
            preview=preview,
        )
    merged = ctx.client.post(
        "/api/v1/authors/merge",
        json_body={"sourceAuthorId": source_id, "targetAuthorId": target_id},
    )
    return {"action": "merge", "status": "applied", "result": merged}


def author_upsert(ctx: ToolContext, payload: dict) -> dict:
    """作者统一写入入口：create / profile / sources / rename（支持 dryRun）与 merge（需 confirm）。"""
    action = str(payload.get("action") or "").strip()
    if action not in VALID_UPSERT_ACTIONS:
        raise errors.invalid_input(f"action 必须是 {' / '.join(VALID_UPSERT_ACTIONS)}")
    if action == "create":
        return _upsert_create(ctx, payload)
    if action == "profile":
        return _upsert_profile(ctx, payload)
    if action == "sources":
        return _upsert_sources(ctx, payload)
    if action == "rename":
        return _upsert_rename(ctx, payload)
    return _upsert_merge(ctx, payload)


# --------------------------------------------------------------------------- #
# §21.4 离线头像缓存写入：author.avatar.update
# --------------------------------------------------------------------------- #

def _load_avatar_bytes(ctx: ToolContext, payload: dict) -> tuple[bytes, str, str]:
    """解析头像输入源，返回 (raw_bytes, standard_base64, source_kind)。"""
    raw_path = payload.get("avatarPath")
    file_ref = payload.get("fileRef")
    b64_text = payload.get("avatarDataBase64")
    provided = [
        kind for kind, val in (
            ("avatarPath", raw_path),
            ("fileRef", file_ref),
            ("avatarDataBase64", b64_text),
        )
        if val not in (None, "")
    ]
    if len(provided) != 1:
        raise errors.invalid_input("必须且只能提供 avatarPath、fileRef 或 avatarDataBase64 之一")

    kind = provided[0]
    if kind == "avatarDataBase64":
        if not isinstance(b64_text, str):
            raise errors.invalid_input("avatarDataBase64 必须是字符串")
        if b64_text.startswith("data:") or any(ch.isspace() for ch in b64_text):
            raise errors.invalid_input("avatarDataBase64 必须是纯标准 RFC 4648 Base64（不含 data: 前缀或空白）")
        if len(b64_text) > MAX_AVATAR_BASE64_LEN:
            raise errors.invalid_input(f"avatarDataBase64 超过长度上限 {MAX_AVATAR_BASE64_LEN}")
        try:
            raw = base64.b64decode(b64_text, validate=True)
        except (binascii.Error, ValueError):
            raise errors.invalid_input("avatarDataBase64 不是合法的标准 Base64") from None
        if not raw:
            raise errors.invalid_input("头像内容不能为空")
        if len(raw) > MAX_AVATAR_BYTES:
            raise errors.invalid_input("头像解码后超过 2 MiB 上限")
        return raw, b64_text, kind

    if kind == "fileRef":
        resolved = fileref.resolve_input(None, file_ref, env=ctx.env)
    else:
        # 优先按 pathguard 授权读根解析；若配置了 QIMENG_AI_STORAGES 亦允许存储根内安全文件。
        try:
            resolved = pathguard.resolve_local_path(
                raw_path, env=ctx.env, must_exist=True, kind="avatarPath", mode="read"
            )
        except errors.ToolError as first_err:
            roots = fileref.storages(dict(ctx.env or {}))
            if not roots or not isinstance(raw_path, str) or not raw_path.strip():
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
            pathguard.assert_no_link_segments(link_target, matched_root, kind="avatarPath")
            if pathguard.is_linkish(candidate) or not candidate.is_file():
                raise errors.path_unsafe("avatarPath 不能是符号链接或非普通文件")
            resolved = cand_resolved

    try:
        size = resolved.stat().st_size
    except OSError:
        raise errors.invalid_input("头像本地文件不存在或不可读取") from None
    if size <= 0:
        raise errors.invalid_input("头像文件为空")
    if size > MAX_AVATAR_BYTES:
        raise errors.invalid_input("头像文件超过 2 MiB 上限")
    try:
        with resolved.open("rb") as handle:
            raw = handle.read(MAX_AVATAR_BYTES + 1)
    except OSError:
        raise errors.invalid_input("头像本地文件无法读取") from None
    if len(raw) > MAX_AVATAR_BYTES:
        raise errors.invalid_input("头像文件超过 2 MiB 上限")
    encoded = base64.b64encode(raw).decode("ascii")
    return raw, encoded, kind


def author_avatar_update(ctx: ToolContext, payload: dict) -> dict:
    """写入作者离线头像缓存（PUT /api/v1/authors/{authorId}/profile/avatar），支持 dryRun 与回读校验。"""
    author_id = _author_id(payload)
    raw_bytes, b64_text, source_kind = _load_avatar_bytes(ctx, payload)
    mime = _sniff_avatar_mime(raw_bytes)
    if mime is None:
        raise errors.invalid_input("头像文件魔数非法：仅允许 PNG / JPEG / GIF / WebP")

    expected_url = payload.get("expectedAvatarUrl")
    if expected_url is not None and (not isinstance(expected_url, str) or len(expected_url) > 2000):
        raise errors.invalid_input("expectedAvatarUrl 必须是最多 2000 字符的字符串")
    expected_rev = payload.get("expectedRevision")
    if expected_rev is not None and (type(expected_rev) is not int or expected_rev < 0):
        raise errors.invalid_input("expectedRevision 必须是 ≥0 的整数")

    encoded_id = quote(author_id, safe="")
    if payload.get("dryRun") is True:
        profile = ctx.client.get(f"/api/v1/authors/{encoded_id}/profile")
        current_url = (profile.get("avatarUrl") if isinstance(profile, dict) else "") or ""
        current_rev = profile.get("revision") if isinstance(profile, dict) else None
        if not current_url:
            raise errors.precondition_failed(
                "目标作者档案当前无非空 avatarUrl，服务端 PUT /profile/avatar 会返回 400；请先用 author.upsert(action='profile') 保存 avatarUrl。",
                {"authorId": author_id},
                mutation_rejected=True,
            )
        if expected_url is not None and expected_url != current_url:
            raise errors.conflict(
                "expectedAvatarUrl 与当前档案 avatarUrl 不一致",
                {"expectedAvatarUrl": expected_url, "currentAvatarUrl": current_url},
            )
        if expected_rev is not None and expected_rev != current_rev:
            raise errors.conflict(
                "expectedRevision 与当前档案 revision 不一致",
                {"expectedRevision": expected_rev, "currentRevision": current_rev},
            )
        return {
            "status": "dry_run",
            "dryRun": True,
            "authorId": author_id,
            "sourceKind": source_kind,
            "detectedContentType": mime,
            "sizeBytes": len(raw_bytes),
            "avatarUrl": current_url,
            "currentRevision": current_rev,
        }

    body: dict = {"avatarDataBase64": b64_text}
    if expected_url is not None:
        body["expectedAvatarUrl"] = expected_url
    if expected_rev is not None:
        body["expectedRevision"] = expected_rev

    written = ctx.client.put(f"/api/v1/authors/{encoded_id}/profile/avatar", body)
    if not isinstance(written, dict):
        raise errors.internal_error("头像写入响应不是对象")

    result: dict = {
        "status": "applied",
        "sourceKind": source_kind,
        "detectedContentType": mime,
        "result": written,
    }
    if payload.get("verifyReadback", True) is not False:
        meta = ctx.client.get_binary_meta(
            f"/api/v1/authors/{encoded_id}/profile/avatar",
            max_bytes=MAX_AVATAR_BYTES + 1024,
        )
        ok = (
            meta.get("status") == 200
            and str(meta.get("contentType") or "").startswith("image/")
            and int(meta.get("sizeBytes") or 0) == len(raw_bytes)
        )
        result["readback"] = {
            "ok": ok,
            "status": meta.get("status"),
            "contentType": meta.get("contentType"),
            "sizeBytes": meta.get("sizeBytes"),
        }
        if not ok:
            raise errors.readback_mismatch("头像离线缓存写入后回读校验不一致", result["readback"])
    return result
