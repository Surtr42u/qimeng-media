"""作品研究（research.work）的纯函数输入校验、URL/平台解析与媒体源解析。

由 ``tools_research_work.py`` 与 ``research_work_collector.py`` 复用；
保持无网络与无业务写入副作用。
"""
from __future__ import annotations

import re
from pathlib import Path
from urllib import parse

from . import artifact_ref, errors, fileref, media_primitives, media_scan, pathguard
from .runtime import ToolContext

DEFAULT_FRAME_PERCENTAGES = media_primitives.DEFAULT_FRAME_PERCENTAGES
DEFAULT_PROVIDER_LIMIT = 10
MAX_PROVIDER_LIMIT = 20
DEFAULT_TIMEOUT_SECONDS = 300
MAX_TIMEOUT_SECONDS = 900
MAX_FRAME_PERCENTAGES = 4

_AGGREGATE_SUFFIXES = (
    "bing.com", "google.com", "google.co.jp", "yandex.com", "yandex.ru",
    "saucenao.com", "tineye.com", "duckduckgo.com", "web.archive.org",
    "archive.org",
)
_IMAGE_MIMES = {
    ".jpg": "image/jpeg", ".jpeg": "image/jpeg", ".png": "image/png",
    ".webp": "image/webp", ".gif": "image/gif", ".avif": "image/avif",
}

_X_STATUS_RE = re.compile(
    r"^https?://(?:www\.|mobile\.)?(?:x|twitter)\.com/"
    r"([A-Za-z0-9_]{1,15})/status/(\d{1,25})(?:[/?].*)?$", re.IGNORECASE)
_X_PROFILE_RE = re.compile(
    r"^https?://(?:www\.|mobile\.)?(?:x|twitter)\.com/"
    r"([A-Za-z0-9_]{1,15})/?(?:\?.*)?$", re.IGNORECASE)
_PIXIV_USER_RE = re.compile(
    r"^https?://(?:www\.)?pixiv\.net/(?:en/)?users/(\d{1,20})(?:[/?].*)?$",
    re.IGNORECASE)
_PIXIV_WORK_RE = re.compile(
    r"^https?://(?:www\.)?pixiv\.net/(?:en/)?artworks/(\d{1,20})(?:[/?].*)?$",
    re.IGNORECASE)
_BSKY_PROFILE_RE = re.compile(
    r"^https?://bsky\.app/profile/([A-Za-z0-9._:-]{1,200})/?(?:\?.*)?$",
    re.IGNORECASE)
_BSKY_POST_RE = re.compile(
    r"^https?://bsky\.app/profile/([A-Za-z0-9._:-]{1,200})/post/"
    r"([A-Za-z0-9]{1,40})(?:[/?].*)?$", re.IGNORECASE)
_DANBOORU_POST_RE = re.compile(
    r"^https?://(?:www\.)?danbooru\.donmai\.us/posts/(\d{1,20})(?:[/?].*)?$",
    re.IGNORECASE)
_E621_POST_RE = re.compile(
    r"^https?://e621\.net/posts/(\d{1,20})(?:[/?].*)?$", re.IGNORECASE)
_IWARA_VIDEO_RE = re.compile(
    r"^https?://(?:www\.)?iwara\.tv/video/([A-Za-z0-9]{1,80})(?:[/?].*)?$",
    re.IGNORECASE)
_IWARA_PROFILE_RE = re.compile(
    r"^https?://(?:www\.)?iwara\.tv/profile/([A-Za-z0-9_.-]{1,100})(?:[/?].*)?$",
    re.IGNORECASE)
_FANBOX_POST_RE = re.compile(
    r"^https?://(?:www\.)?fanbox\.cc/@([A-Za-z0-9_.-]{1,100})/posts/"
    r"(\d{1,20})(?:[/?].*)?$", re.IGNORECASE)
_PATREON_USER_RE = re.compile(
    r"^https?://(?:www\.)?patreon\.com/user\?u=(\d{1,20})(?:&.*)?$",
    re.IGNORECASE)
_PATREON_PROFILE_RE = re.compile(
    r"^https?://(?:www\.)?patreon\.com/([A-Za-z0-9_.-]{1,100})/?(?:\?.*)?$",
    re.IGNORECASE)

_SENSITIVE_QUERY_KEYS = frozenset({
    "token", "access_token", "auth", "authorization", "apikey", "api_key",
    "key", "signature", "sig", "expires", "expiry", "password", "secret",
    "session", "sessionid", "cookie", "credential", "credentials",
})


def _timeout_seconds(payload: dict) -> int:
    value = payload.get("timeoutSeconds")
    if value is None:
        return DEFAULT_TIMEOUT_SECONDS
    if not isinstance(value, int) or isinstance(value, bool) \
            or not 1 <= value <= MAX_TIMEOUT_SECONDS:
        raise errors.invalid_input(
            f"timeoutSeconds 必须在 1..{MAX_TIMEOUT_SECONDS}")
    return value


def _provider_limit(payload: dict) -> int:
    value = payload.get("providerLimit")
    if value is None:
        return DEFAULT_PROVIDER_LIMIT
    if not isinstance(value, int) or isinstance(value, bool) \
            or not 1 <= value <= MAX_PROVIDER_LIMIT:
        raise errors.invalid_input(
            f"providerLimit 必须在 1..{MAX_PROVIDER_LIMIT}")
    return value


def _frame_percentages(payload: dict) -> tuple[int, ...]:
    raw = payload.get("framePercentages")
    if raw is None:
        raw = payload.get("frames")
    if raw is None or raw == "":
        return tuple(DEFAULT_FRAME_PERCENTAGES)
    values: list[int] = []
    if isinstance(raw, str):
        try:
            values = list(media_primitives.parse_percentages(raw))
        except ValueError as exc:
            raise errors.invalid_input("frames 非法：" + str(exc)) from None
        if len(values) > MAX_FRAME_PERCENTAGES:
            raise errors.invalid_input(
                f"frames 最多 {MAX_FRAME_PERCENTAGES} 个百分比")

    elif isinstance(raw, list):
        if not raw or len(raw) > MAX_FRAME_PERCENTAGES:
            raise errors.invalid_input(
                f"frames 数组必须为 1..{MAX_FRAME_PERCENTAGES} 项")
        for item in raw:
            if not isinstance(item, int) or isinstance(item, bool) \
                    or not 0 <= item <= 100:
                raise errors.invalid_input("frames 每项必须是 0..100 的整数")
            values.append(item)
    else:
        raise errors.invalid_input("frames 必须是逗号分隔字符串或整数数组")
    unique = tuple(dict.fromkeys(values))
    if not unique:
        raise errors.invalid_input("frames 不能为空")
    return unique


def _name_hint(payload: dict) -> str:
    value = payload.get("nameHint")
    if value is None:
        return ""
    if not isinstance(value, str) or len(value) > 200 \
            or any(ord(ch) < 32 for ch in value):
        raise errors.invalid_input("nameHint 必须是最多 200 字符的文本")
    return value.strip()


def _clean_text(value, limit: int = 300) -> str:
    if not isinstance(value, str):
        return ""
    text = "".join(" " if ord(ch) < 32 else ch for ch in value).strip()
    return text[:limit]


def _safe_url(value) -> str:
    """只接受 http(s)、无凭据/控制字符的公开 URL；敏感查询参数整段丢弃。"""
    if not isinstance(value, str):
        return ""
    text = value.strip()
    if not text or len(text) > 2000 or any(ord(ch) < 32 for ch in text) \
            or " " in text:
        return ""
    try:
        parts = parse.urlsplit(text)
    except ValueError:
        return ""
    if parts.scheme.lower() not in ("http", "https") or not parts.hostname:
        return ""
    if parts.username or parts.password:
        return ""
    query = parts.query
    if query:
        try:
            pairs = parse.parse_qsl(query, keep_blank_values=True)
        except ValueError:
            return ""
        if any(key.lower() in _SENSITIVE_QUERY_KEYS for key, _value in pairs):
            query = ""
    return parse.urlunsplit((parts.scheme.lower(), parts.netloc,
                             parts.path, query, ""))


def _host(url: str) -> str:
    try:
        return (parse.urlsplit(url).hostname or "").lower().rstrip(".")
    except ValueError:
        return ""


def _platform_from_host(host: str) -> str:
    host = (host or "").lower().rstrip(".")
    if host in ("x.com", "twitter.com") or host.endswith((".x.com", ".twitter.com")):
        return "x"
    if host == "pixiv.net" or host.endswith(".pixiv.net"):
        return "pixiv"
    if host == "bsky.app":
        return "bluesky"
    if host == "danbooru.donmai.us":
        return "danbooru"
    if host == "e621.net":
        return "e621"
    if host == "iwara.tv" or host.endswith(".iwara.tv"):
        return "iwara"
    if host == "fanbox.cc" or host.endswith(".fanbox.cc"):
        return "fanbox"
    if host == "patreon.com" or host.endswith(".patreon.com"):
        return "patreon"
    return host


def _is_aggregate(url: str) -> bool:
    host = _host(url)
    return any(host == suffix or host.endswith("." + suffix)
               for suffix in _AGGREGATE_SUFFIXES)


def _parse_platform_url(url: str) -> dict | None:
    """保守解析平台稳定 ID/URL；无法识别时返回 None，不猜。"""
    match = _X_STATUS_RE.match(url)
    if match:
        handle, post_id = match.group(1), match.group(2)
        return {"platform": "x", "kind": "work", "stableId": post_id,
                "handle": handle, "canonicalUrl":
                "https://x.com/" + handle + "/status/" + post_id}
    match = _X_PROFILE_RE.match(url)
    if match:
        handle = match.group(1)
        return {"platform": "x", "kind": "author", "stableId": None,
                "handle": handle,
                "canonicalUrl": "https://x.com/" + handle}
    match = _PIXIV_USER_RE.match(url)
    if match:
        user_id = match.group(1)
        return {"platform": "pixiv", "kind": "author", "stableId": user_id,
                "handle": "", "canonicalUrl":
                "https://www.pixiv.net/users/" + user_id}
    match = _PIXIV_WORK_RE.match(url)
    if match:
        work_id = match.group(1)
        return {"platform": "pixiv", "kind": "work", "stableId": work_id,
                "handle": "", "canonicalUrl":
                "https://www.pixiv.net/artworks/" + work_id}
    match = _BSKY_POST_RE.match(url)
    if match:
        handle, post_id = match.group(1), match.group(2)
        return {"platform": "bluesky", "kind": "work", "stableId": post_id,
                "handle": handle, "canonicalUrl":
                "https://bsky.app/profile/" + handle + "/post/" + post_id}
    match = _BSKY_PROFILE_RE.match(url)
    if match:
        handle = match.group(1)
        stable = handle if handle.lower().startswith("did:") else None
        return {"platform": "bluesky", "kind": "author", "stableId": stable,
                "handle": handle,
                "canonicalUrl": "https://bsky.app/profile/" + handle}
    match = _DANBOORU_POST_RE.match(url)
    if match:
        post_id = match.group(1)
        return {"platform": "danbooru", "kind": "work", "stableId": post_id,
                "handle": "", "canonicalUrl":
                "https://danbooru.donmai.us/posts/" + post_id}
    match = _E621_POST_RE.match(url)
    if match:
        post_id = match.group(1)
        return {"platform": "e621", "kind": "work", "stableId": post_id,
                "handle": "", "canonicalUrl":
                "https://e621.net/posts/" + post_id}
    match = _IWARA_VIDEO_RE.match(url)
    if match:
        video_id = match.group(1)
        return {"platform": "iwara", "kind": "work", "stableId": video_id,
                "handle": "", "canonicalUrl":
                "https://www.iwara.tv/video/" + video_id}
    match = _IWARA_PROFILE_RE.match(url)
    if match:
        handle = match.group(1)
        return {"platform": "iwara", "kind": "author", "stableId": None,
                "handle": handle,
                "canonicalUrl": "https://www.iwara.tv/profile/" + handle}
    match = _FANBOX_POST_RE.match(url)
    if match:
        handle, post_id = match.group(1), match.group(2)
        return {"platform": "fanbox", "kind": "work", "stableId": post_id,
                "handle": handle, "canonicalUrl":
                "https://www.fanbox.cc/@" + handle + "/posts/" + post_id}
    match = _PATREON_USER_RE.match(url)
    if match:
        user_id = match.group(1)
        return {"platform": "patreon", "kind": "author", "stableId": user_id,
                "handle": "", "canonicalUrl":
                "https://www.patreon.com/user?u=" + user_id}
    match = _PATREON_PROFILE_RE.match(url)
    if match:
        handle = match.group(1)
        if handle.lower() == "user":
            return None
        return {"platform": "patreon", "kind": "author", "stableId": None,
                "handle": handle,
                "canonicalUrl": "https://www.patreon.com/" + handle}
    return None


def _profile_url(platform: str, handle: str) -> str:
    if not handle:
        return ""
    if platform == "x":
        return "https://x.com/" + handle
    if platform == "bluesky":
        return "https://bsky.app/profile/" + handle
    if platform == "iwara":
        return "https://www.iwara.tv/profile/" + handle
    if platform == "fanbox":
        return "https://www.fanbox.cc/@" + handle
    if platform == "patreon":
        return "https://www.patreon.com/" + handle
    return ""


def _media_type(path: Path) -> str:
    extension = media_scan.split_extension(path.name)[1]
    if extension == ".gif":
        return "animated_image"
    kind = media_scan.media_type(path.name)
    if kind in ("image", "video"):
        return kind
    raise errors.invalid_input("仅支持图片/视频/动图（按扩展名识别）")


def _mime_for(path: Path) -> str:
    return _IMAGE_MIMES.get(path.suffix.lower(), "application/octet-stream")


def _resolve_media(ctx: ToolContext, payload: dict) -> tuple[Path, str]:
    """path/fileRef/artifactRef 三选一；返回 (可信路径, 来源类型)。"""
    supplied = [(key, payload.get(key)) for key in ("path", "fileRef", "artifactRef")
                if payload.get(key) not in (None, "")]
    if len(supplied) != 1:
        raise errors.invalid_input("path、fileRef、artifactRef 必须且只能提供一个")
    key, value = supplied[0]
    if key == "path":
        path = pathguard.resolve_local_path(
            value, env=ctx.env, must_exist=True, kind="媒体文件", mode="read")
        source_kind = "path"
    elif key == "fileRef":
        path = fileref.resolve_ref(value, env=ctx.env, mode="read")
        source_kind = "fileRef"
    else:
        if not getattr(ctx, "rulepack_version", ""):
            raise errors.artifact_context_invalid(
                "当前上下文缺少规则版本，无法解析 artifactRef")
        path = artifact_ref.resolve_path(
            value, env=ctx.env, rulepack_version=ctx.rulepack_version)
        source_kind = "artifactRef"
    if not path.is_file():
        raise errors.invalid_input("媒体源必须是普通文件")
    return path, source_kind
