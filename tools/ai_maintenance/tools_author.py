"""作者链共享辅助与遗留单测入口。

- 共享辅助（供 tools_author_v2.py 与 task_admin.py 复用）：
  `PROFILE_FIELDS`/`X_PROFILE_FIELDS`、`_read_authors`、`_authors_index`、
  `_author_or_fail`、`_author_id`、`_normalize_profile`、`_flat_view`、
  `_merge_profile`、`_diff_profile`、`_submission`。
- `author_create` 与 `_author_snapshot` 仅作既有配方单测兼容保留。
"""
from __future__ import annotations

from . import errors, validation
from .runtime import ToolContext

PROFILE_FIELDS = ("nickname", "biography", "avatarUrl", "homepageUrl", "evidenceUrls",
                  "status", "autoRefresh", "feedUrl", "trackUpdates")
X_PROFILE_FIELDS = ("url", "biography", "biographyZh")


# --------------------------------------------------------------------------- #
# 通用读取与档案归一/合并/比较
# --------------------------------------------------------------------------- #

def _read_authors(client) -> list[dict]:
    data = client.get("/api/v1/authors")
    if not isinstance(data, list):
        raise errors.internal_error("作者列表响应不是数组")
    for author in data:
        if not isinstance(author, dict) or not isinstance(author.get("id"), str):
            raise errors.internal_error("作者列表包含非法条目")
    return data


def _authors_index(client) -> dict[str, dict]:
    return {author["id"]: author for author in _read_authors(client)}


def _author_or_fail(index: dict, author_id: str) -> dict:
    author = index.get(author_id)
    if author is None:
        raise errors.precondition_failed("作者不存在或已被删除", {"authorId": author_id})
    return author


def _author_id(payload: dict, key: str = "authorId") -> str:
    value = payload.get(key)
    if not isinstance(value, str) or not value:
        raise errors.invalid_input(f"缺少 {key}")
    if len(value) > 512 or any(ord(ch) < 32 for ch in value):
        raise errors.invalid_input(f"{key} 非法")
    return value


def _author_snapshot(author: dict) -> dict:
    return {
        "id": author.get("id"),
        "displayName": author.get("displayName"),
        "type": author.get("type"),
        "fileCount": author.get("fileCount"),
        "followed": author.get("followed"),
    }


def _normalize_profile(profile) -> dict:
    """把服务端档案归一为可比较/可提交的完整字段集合。"""
    if not isinstance(profile, dict):
        raise errors.internal_error("档案响应不是对象")
    evidence = profile.get("evidenceUrls")
    if not isinstance(evidence, list):
        evidence = []
    normalized = {
        "nickname": profile.get("nickname") or "",
        "biography": profile.get("biography") or "",
        "avatarUrl": profile.get("avatarUrl") or "",
        "homepageUrl": profile.get("homepageUrl") or "",
        "evidenceUrls": [item for item in evidence if isinstance(item, str)],
        "status": profile.get("status") or "empty",
        "autoRefresh": bool(profile.get("autoRefresh")),
        "feedUrl": profile.get("feedUrl") or "",
        "trackUpdates": bool(profile.get("trackUpdates")),
    }
    x_profile = profile.get("xProfile")
    if isinstance(x_profile, dict):
        normalized["xProfile"] = {
            "url": x_profile.get("url") or "",
            "biography": x_profile.get("biography") or "",
            "biographyZh": x_profile.get("biographyZh") if x_profile.get("biographyZh") is not None else None,
        }
    else:
        normalized["xProfile"] = None
    revision = profile.get("revision")
    if not isinstance(revision, int) or isinstance(revision, bool) or revision < 0:
        raise errors.internal_error("档案 revision 非法")
    normalized["revision"] = revision
    return normalized


def _flat_view(normalized: dict) -> dict:
    """展平为比较用视图；xProfile 缺失时按空对象处理。"""
    view = {field: normalized.get(field) for field in PROFILE_FIELDS}
    x_profile = normalized.get("xProfile") or {"url": "", "biography": "", "biographyZh": None}
    for field in X_PROFILE_FIELDS:
        view["xProfile." + field] = x_profile.get(field)
    return view


def _merge_profile(normalized: dict, changes: dict) -> tuple[dict, list[str]]:
    """把本次明确修改合并进当前档案，返回（目标档案，notice 列表）。"""
    target = {field: normalized.get(field) for field in PROFILE_FIELDS}
    if "revision" in normalized:
        target["revision"] = normalized["revision"]
    target["evidenceUrls"] = list(normalized.get("evidenceUrls") or [])
    target["xProfile"] = normalized.get("xProfile")
    notices: list[str] = []
    for field in PROFILE_FIELDS:
        if field in changes:
            target[field] = changes[field]
    if "xProfile" in changes:
        patch = changes["xProfile"]
        base = normalized.get("xProfile") or {"url": "", "biography": "", "biographyZh": None}
        url = patch.get("url", base.get("url", ""))
        biography = patch.get("biography", base.get("biography", ""))
        if "biographyZh" in patch:
            biography_zh = patch["biographyZh"]
        elif url == base.get("url", "") and biography == base.get("biography", ""):
            biography_zh = base.get("biographyZh")
        else:
            biography_zh = ""
            notices.append("X 账号或原文已变化且未提供译文：显式清空 biographyZh，避免译文与原文错配。")
        target_x: dict = {"url": url, "biography": biography}
        if biography_zh is not None:
            target_x["biographyZh"] = biography_zh
        target["xProfile"] = target_x
    return target, notices


def _diff_profile(current: dict, target: dict) -> list[dict]:
    """逐字段（含 xProfile 子字段）比较，返回变更列表。"""
    old_view = _flat_view(current)
    new_view = _flat_view(target)
    changes = []
    for field in PROFILE_FIELDS + tuple("xProfile." + name for name in X_PROFILE_FIELDS):
        if old_view.get(field) != new_view.get(field):
            changes.append({
                "field": field,
                "oldValue": old_view.get(field),
                "newValue": new_view.get(field),
            })
    return changes


def _submission(normalized: dict) -> dict:
    """从归一档案构造完整 CreatorProfileWrite 载荷（去掉候选/更新等服务端字段）。"""
    body = {
        "revision": normalized["revision"],
        "nickname": normalized["nickname"],
        "biography": normalized["biography"],
        "avatarUrl": normalized["avatarUrl"],
        "homepageUrl": normalized["homepageUrl"],
        "evidenceUrls": list(normalized["evidenceUrls"]),
        "status": normalized["status"],
        "autoRefresh": bool(normalized["autoRefresh"]),
        "feedUrl": normalized["feedUrl"],
        "trackUpdates": bool(normalized["trackUpdates"]),
    }
    if isinstance(normalized.get("xProfile"), dict):
        body["xProfile"] = dict(normalized["xProfile"])
    return body


# --------------------------------------------------------------------------- #
# 新建作者（既有配方单测兼容保留）
# --------------------------------------------------------------------------- #

def author_create(ctx: ToolContext, payload: dict) -> dict:
    """POST /authors：按名新建或复用常规作者（只建作者行，不写 TXT/不关联文件）。"""
    if payload.get("confirm") is not True:
        raise errors.not_confirmed("author.create")
    display_name = payload.get("displayName")
    problems = validation.validate_author_name(display_name)
    if problems:
        raise errors.invalid_input("作者名校验失败", details=problems)
    created = ctx.client.post("/api/v1/authors", {"displayName": display_name})
    if not isinstance(created, dict) or not isinstance(created.get("id"), str):
        raise errors.internal_error("新建作者响应缺少 id")
    author_id = created["id"]
    index = _authors_index(ctx.client)
    author = index.get(author_id)
    if author is None:
        raise errors.readback_mismatch("新建作者未出现在作者列表", {"authorId": author_id})
    return {
        "status": "applied",
        "tool": "author.create",
        "summary": "已按名新建或复用作者（未写 TXT、未关联文件）",
        "authorId": author_id,
        "author": _author_snapshot(author),
        "readback": {
            "authorId": author_id,
            "displayName": author.get("displayName"),
            "type": author.get("type"),
            "fileCount": author.get("fileCount"),
        },
    }
