"""原生 X/Twitter COS 博主归档通用引擎（自包含于 tools/ai_maintenance/）。

设计红线（Phase 5 D-18 / §19）：
- 100% 通用化、零硬编码本机路径、库 UUID、私人账号列表或 Cookie 内容；
- 所有外部路径与 Cookie 仅经 env_paths.py 读取环境变量：
  QIMENG_TWITTER_COOKIES_FILE / QIMENG_TWITTER_REGISTRY_FILE / QIMENG_TWITTER_STAGE_DIR；
- push 固定经 Go 服务端 POST /api/v1/libraries/{id}/ingest-local/batch 仅入电脑 COS 库，
  彻底移除旧式 ADB 同步手机逻辑；
- 保留完整账本与防呆保护：推文 ID+图序键（schema_version=2）、置顶乱序断点保护、
  待审暂存（stage）、拒收记录防复活（rejected_hashes）、[撤回珍藏] 保护、
  SHA-256 去重复用、目标别名匹配（大小写无关且容忍 @ 前缀）；
- 可选第三方依赖（gallery_dl / requests / Pillow）仅在 fetch 实际抓取时惰性导入，
  缺失时返回清晰结构化中文提示，绝不因 ImportError 拖垮 MCP server。
"""
from __future__ import annotations

import hashlib
import importlib
import importlib.util
import json
import os
import re
import shutil
import tempfile
import time
from datetime import datetime, timezone
from pathlib import Path
from typing import Any, Iterator
from urllib.parse import quote, urlsplit

from . import client as http_client
from . import env_paths, errors, pathguard

MEDIA_EXTS = frozenset({".jpg", ".jpeg", ".png", ".webp", ".gif", ".mp4", ".webm"})
LEDGER = "归档账本.json"
SOURCE = "1 来源.txt"
DESCRIPTION = "图片说明与对应推文.txt"
STAGING = ".staging_meta.json"
METADATA_LOG = ".metadata.jsonl"
REVIEW_NOTE = "待审推文说明.txt"
RECALL_MARKER = "[撤回珍藏]"
ALLOWED_CDN_HOSTS = frozenset({"pbs.twimg.com", "video.twimg.com"})
HANDLE_RE = re.compile(r"^[A-Za-z0-9_]{1,15}$")
MAX_PUSH_BATCH = 100
MAX_REVIEW_ITEMS_PER_AUTHOR = 50


class MediaAccessBlocked(RuntimeError):
    """遇到 401/403/429 鉴权或限流拦截时立即中止抓取，不推进断点。"""


class DependencyMissingError(RuntimeError):
    """缺少可选抓取依赖时抛出，由工具层转为结构化中文提示。"""

    def __init__(self, missing_packages: list[str]):
        self.missing_packages = list(missing_packages)
        joined = "、".join(self.missing_packages)
        super().__init__(
            f"缺少可选抓取依赖：{joined}。"
            "仅在执行 twitter.archive(action='fetch') 实时抓取时需要这些包；"
            "可在本机 Python 环境安装后重试，status/review/reject/push 不受影响。"
        )


def optional_dependencies_status() -> dict[str, bool]:
    """只读探测可选第三方抓取依赖，不触发模块导入。"""
    return {
        "gallery_dl": importlib.util.find_spec("gallery_dl") is not None,
        "requests": importlib.util.find_spec("requests") is not None,
        "Pillow": importlib.util.find_spec("PIL") is not None,
    }


def _require_fetch_deps():
    """惰性导入抓取依赖；缺失时抛出 DependencyMissingError，绝不拖垮 MCP。"""
    deps = optional_dependencies_status()
    missing = [name for name, ok in deps.items() if not ok]
    if missing:
        raise DependencyMissingError(missing)
    gdl_config = importlib.import_module("gallery_dl.config")
    gdl_extractor = importlib.import_module("gallery_dl.extractor")
    requests_mod = importlib.import_module("requests")
    pil_image = importlib.import_module("PIL.Image")
    return gdl_config, gdl_extractor, requests_mod, pil_image


def is_recall_protected(name: Any) -> bool:
    """判断文件名/路径是否带 [撤回珍藏] 保护标记。"""
    return RECALL_MARKER in str(name or "")


def normalize_handle(value: Any) -> str:
    """规范化 X/Twitter handle（去首尾空白与 @ 前缀）。"""
    text = str(value or "").strip().lstrip("@").strip()
    if not text or not HANDLE_RE.fullmatch(text):
        raise errors.invalid_input("请提供合法的 X/Twitter handle（1–15 位字母、数字或下划线）")
    return text


def target_matches(target: dict, needle: str) -> bool:
    """目标别名匹配（吸纳 2026-12-03 _matches 修复：覆盖 name / author_handle / aliases）。"""
    raw = str(needle or "").strip()
    if not raw:
        return True
    wanted = {raw.casefold(), raw.lstrip("@").casefold()}
    candidates: set[str] = set()
    for field in ("name", "author_handle"):
        val = str(target.get(field) or "").strip()
        if val:
            candidates.add(val.casefold())
            candidates.add(val.lstrip("@").casefold())
    for alias in target.get("aliases") or []:
        val = str(alias or "").strip()
        if val:
            candidates.add(val.casefold())
            candidates.add(val.lstrip("@").casefold())
    return bool(wanted & candidates)


def load_json(path: Path, default: dict | None = None) -> dict:
    path = Path(path)
    if not path.exists():
        return {} if default is None else dict(default)
    with path.open(encoding="utf-8-sig") as stream:
        value = json.load(stream)
    if not isinstance(value, dict):
        raise ValueError(f"JSON 顶层必须是对象：{path.name}")
    return value


def atomic_text(path: Path, text: str) -> None:
    path = Path(path)
    path.parent.mkdir(parents=True, exist_ok=True)
    fd, temporary = tempfile.mkstemp(prefix="." + path.name + ".", dir=path.parent)
    try:
        with os.fdopen(fd, "w", encoding="utf-8", newline="\n") as stream:
            stream.write(text)
            stream.flush()
            os.fsync(stream.fileno())
        os.replace(temporary, path)
    finally:
        if os.path.exists(temporary):
            os.unlink(temporary)


def atomic_json(path: Path, value: dict) -> None:
    atomic_text(path, json.dumps(value, ensure_ascii=False, indent=2) + "\n")


def sha256_file(path: Path) -> str:
    digest = hashlib.sha256()
    with open(path, "rb") as stream:
        for block in iter(lambda: stream.read(1024 * 1024), b""):
            digest.update(block)
    return digest.hexdigest()


def inside(root: Path, relative: str | Path) -> Path:
    root = Path(root).resolve()
    rel = Path(relative)
    if rel.is_absolute() or ".." in rel.parts:
        raise ValueError(f"不安全的相对路径：{rel}")
    result = (root / rel).resolve()
    if result == root or not result.is_relative_to(root):
        raise ValueError(f"路径越界：{rel}")
    return result


def media_files(root: Path) -> Iterator[Path]:
    root = Path(root)
    if not root.is_dir():
        return
    for directory, dirs, files in os.walk(root, followlinks=False):
        dirs[:] = [
            d for d in sorted(dirs)
            if not d.startswith(".") and not Path(directory, d).is_symlink()
        ]
        for name in sorted(files):
            path = Path(directory, name)
            if not name.startswith(".") and not path.is_symlink() and path.suffix.lower() in MEDIA_EXTS:
                yield path


def clean_filename(name: str) -> str:
    cleaned = re.sub(r'[\x00-\x1f\\/*?:"<>|]', "_", str(name)).strip().rstrip(". ")
    if not cleaned or cleaned in {".", ".."}:
        raise ValueError("空文件名")
    if re.match(r"^(CON|PRN|AUX|NUL|COM[1-9]|LPT[1-9])(?:\.|$)", cleaned, re.I):
        cleaned = "_" + cleaned
    path = Path(cleaned)
    return path.stem[:140] + path.suffix.lower()


def unique_path(directory: Path, name: str) -> Path:
    directory = Path(directory)
    name = clean_filename(name)
    if not directory.exists():
        return directory / name
    used = {p.name.casefold() for p in directory.iterdir()}
    path = Path(name)
    stem, suffix = path.stem, path.suffix
    if re.match(r"^\d{4}-\d{2}-\d{2}_\d{2}-\d{2}-\d{2}_\d+$", stem):
        candidate = name
        index = 2
        while candidate.casefold() in used:
            candidate = f"{stem}_{index}{suffix}"
            index += 1
        return directory / candidate
    match = re.match(r"^(.+)_(\d+)$", stem)
    base = match.group(1) if match else stem
    req_idx = int(match.group(2)) if match else None
    series_re = re.compile(rf"^{re.escape(base)}(?:_(\d+))?$", re.I)
    max_idx = 0
    for existing in directory.iterdir():
        m = series_re.match(existing.stem)
        if m:
            max_idx = max(max_idx, int(m.group(1)) if m.group(1) is not None else 1)
    if req_idx is not None and name.casefold() not in used:
        return directory / name
    if max_idx == 0 and name.casefold() not in used:
        return directory / name
    index = max(max_idx + 1, 2)
    candidate = f"{base}_{index}{suffix}"
    while candidate.casefold() in used:
        index += 1
        candidate = f"{base}_{index}{suffix}"
    return directory / candidate


def copy_new(source: Path, destination: Path) -> None:
    """原子发布副本，绝不覆盖既有文件。"""
    destination = Path(destination)
    destination.parent.mkdir(parents=True, exist_ok=True)
    fd, temporary = tempfile.mkstemp(prefix=".copy-", dir=destination.parent)
    os.close(fd)
    try:
        shutil.copy2(source, temporary)
        if os.name == "nt":
            os.rename(temporary, destination)
        else:
            os.link(temporary, destination)
    finally:
        if os.path.exists(temporary):
            os.unlink(temporary)


def date_value(value: Any) -> datetime | None:
    if not value or value == "未知":
        return None
    try:
        parsed = datetime.fromisoformat(str(value).strip().replace("Z", "+00:00"))
    except ValueError:
        raise ValueError(f"非法时间戳：{value}") from None
    if parsed.tzinfo is None:
        parsed = parsed.replace(tzinfo=timezone.utc)
    return parsed.astimezone(timezone.utc)


def date_string(value: Any) -> str | None:
    parsed = date_value(value)
    return parsed.strftime("%Y-%m-%d %H:%M:%S") if parsed else None


def utc_now() -> str:
    return datetime.now(timezone.utc).isoformat(timespec="seconds")


def media_key(item: dict) -> str:
    tweet_id = str(item.get("tweet_id") or "")
    num = int(item.get("num") or 1)
    if not tweet_id.isdigit() or num < 1:
        raise ValueError("媒体缺少合法的 tweet_id 或 num")
    return f"{tweet_id}:{num}"


def read_stage(path: Path) -> dict:
    value = load_json(path)
    if value.get("schema_version") == 2:
        value.setdefault("records", {})
        return value
    records: dict[str, dict] = {}
    for name, record in value.items():
        if not name.startswith("_") and isinstance(record, dict):
            records["legacy:" + name] = dict(record, filename=name, status="staged")
    return {
        "schema_version": 2,
        "records": records,
        "latest_scanned_tweet_date": value.get("_latest_tweet_date"),
        "latest_scanned_tweet_id": value.get("_latest_tweet_id"),
    }


def update_progress(state: dict) -> None:
    records = state.setdefault("media_records", {})
    archived = [r for r in records.values() if r.get("status") == "archived" and r.get("date")]
    if archived:
        latest = max(archived, key=lambda r: date_value(r["date"]) or datetime.min.replace(tzinfo=timezone.utc))
        previous = date_value(state.get("latest_archived_tweet_date"))
        latest_dt = date_value(latest["date"])
        if latest_dt is not None and (previous is None or latest_dt >= previous):
            state["latest_archived_tweet_date"] = latest["date"]
            state["latest_tweet_id"] = latest.get("tweet_id", "")
    state["schema_version"] = 2
    state["last_sync_time"] = utc_now()


def write_description(root: Path, state: dict) -> None:
    lines = [
        f"博主：@{state.get('author', '')}",
        "时间统一为 UTC；文件身份以推文 ID＋媒体序号记录。",
        "",
    ]
    for key, record in sorted(state.get("media_records", {}).items()):
        if record.get("status") == "archived":
            lines.extend([
                f"• {record.get('filename', '')}",
                f"   - 媒体键: {key}",
                f"   - 发布时间: {record.get('date', '')}",
                f"   - 推文: https://x.com/i/status/{record.get('tweet_id', '')}",
                f"   - 推文文案: {record.get('content', '')}",
                "",
            ])
    previous = Path(root) / DESCRIPTION
    legacy = Path(root) / "历史图片说明.txt"
    if previous.exists() and not legacy.exists():
        copy_new(previous, legacy)
    atomic_text(previous, "\n".join(lines))


class ContentIndex:
    """按文件大小桶索引，命中大小后复核当前 SHA-256 去重复用。"""

    def __init__(self, paths: list[Path]):
        self.paths_by_size: dict[int, list[Path]] = {}
        for path in dict.fromkeys(paths):
            if path.is_file() and not path.is_symlink():
                self.add(path)

    def add(self, path: Path) -> None:
        try:
            size = path.stat().st_size
        except OSError:
            return
        self.paths_by_size.setdefault(size, []).append(path)

    def find(self, size: int, digest: str) -> Path | None:
        for path in self.paths_by_size.get(size, ()):
            if path.is_file() and not path.is_symlink() and sha256_file(path) == digest:
                return path
        return None


def _optional_api_client(ctx) -> Any | None:
    """若 ctx 已注入 client 直接复用；否则按环境变量只读构造可选客户端。"""
    if getattr(ctx, "client", None) is not None:
        return ctx.client
    env = dict(getattr(ctx, "env", None) or {})
    base = str(env.get("QIMENG_API_BASE") or "").strip()
    token = str(env.get("QIMENG_API_TOKEN") or "").strip()
    if not base or not token:
        return None
    try:
        validated = http_client.validate_base_url(base)
        return http_client.ApiClient(validated, token, timeout=15.0)
    except Exception:
        return None


def resolve_cos_library(client, library_id: str | None = None) -> dict:
    """动态向 Go 服务端查询 COS 媒体库（绝不硬编码库 UUID）。"""
    libraries = client.get("/api/v1/libraries")
    if not isinstance(libraries, list):
        raise errors.internal_error("服务端库列表响应不是数组")
    cos_libs = [
        lib for lib in libraries
        if isinstance(lib, dict) and lib.get("kind") == "cos"
    ]
    if library_id:
        for lib in libraries:
            if isinstance(lib, dict) and lib.get("id") == library_id:
                if lib.get("kind") != "cos":
                    raise errors.invalid_input(
                        f"目标库 {library_id} 的 kind={lib.get('kind')!r}，twitter.archive 仅允许推入 kind='cos' 的电脑 COS 库。",
                        {"libraryId": library_id, "kind": lib.get("kind")},
                    )
                return lib
        raise errors.library_not_found(library_id)
    if len(cos_libs) == 1:
        return cos_libs[0]
    if not cos_libs:
        raise errors.precondition_failed(
            "服务端未找到 kind='cos' 的媒体库，请先在服务端配置 COS 库或显式传入 libraryId。",
            mutation_rejected=True,
        )
    raise errors.invalid_input(
        "服务端存在多个 kind='cos' 媒体库，请显式传入 libraryId。",
        {"cosLibraries": [{"id": lib.get("id"), "name": lib.get("name")} for lib in cos_libs]},
    )


def _extract_x_handle_from_url(url: str) -> str:
    if not isinstance(url, str) or not url.strip():
        return ""
    parts = urlsplit(url.strip())
    if (parts.hostname or "").lower() not in {"x.com", "www.x.com", "twitter.com", "www.twitter.com"}:
        return ""
    seg = parts.path.strip("/").split("/")[0] if parts.path.strip("/") else ""
    return seg if HANDLE_RE.fullmatch(seg) else ""


def _resolve_target_from_server(client, handle: str, cos_lib: dict | None) -> dict | None:
    """若注册表未命中，尝试向 Go 服务端动态检索 COS 作者档案（profile.xProfile）。"""
    if client is None or not handle:
        return None
    try:
        resp = client.get("/api/v1/authors", {"type": "cos", "q": handle.lstrip("@"), "limit": 20})
    except Exception:
        return None
    items = resp.get("items") if isinstance(resp, dict) else (resp if isinstance(resp, list) else [])
    if not isinstance(items, list):
        return None
    needle = handle.strip().lstrip("@").casefold()
    for author in items:
        if not isinstance(author, dict):
            continue
        author_id = author.get("id")
        display_name = str(author.get("displayName") or "").strip()
        x_handle = ""
        if author_id:
            try:
                profile = client.get(f"/api/v1/authors/{quote(str(author_id), safe='')}/profile")
            except Exception:
                profile = None
            if isinstance(profile, dict):
                x_prof = profile.get("xProfile") if isinstance(profile.get("xProfile"), dict) else {}
                x_handle = _extract_x_handle_from_url(str(x_prof.get("url") or ""))
                if not x_handle and isinstance(x_prof.get("handle"), str):
                    cand = x_prof["handle"].strip().lstrip("@")
                    if HANDLE_RE.fullmatch(cand):
                        x_handle = cand
        if needle in {display_name.casefold(), x_handle.casefold()}:
            chosen_handle = x_handle or (handle.lstrip("@") if HANDLE_RE.fullmatch(handle.lstrip("@")) else "")
            if not chosen_handle or not display_name:
                continue
            local_dir = ""
            if isinstance(cos_lib, dict) and isinstance(cos_lib.get("rootPath"), str) and cos_lib["rootPath"].strip():
                try:
                    local_dir = str(_safe_author_subdir(Path(cos_lib["rootPath"]), display_name, label="服务端 COS 目录名"))
                except errors.ToolError:
                    local_dir = ""
            return {
                "name": display_name,
                "author_handle": chosen_handle,
                "aliases": [],
                "local_dir": local_dir,
                "twitter_url": f"https://x.com/{chosen_handle}",
                "fromServer": True,
            }
    return None


def _try_registry_path(env) -> Path | None:
    source = dict(env or {})
    raw = str(source.get(env_paths.ENV_TWITTER_REGISTRY_FILE, "") or "").strip()
    if not raw:
        return None
    return env_paths.resolve_env_path(env_paths.ENV_TWITTER_REGISTRY_FILE, source, must_exist=False)


def _try_stage_dir(env, *, must_exist: bool = False) -> Path | None:
    source = dict(env or {})
    raw = str(source.get(env_paths.ENV_TWITTER_STAGE_DIR, "") or "").strip()
    if not raw:
        return None
    return env_paths.resolve_env_path(env_paths.ENV_TWITTER_STAGE_DIR, source, must_exist=must_exist)


def _load_registry_safe(reg_path: Path | None) -> dict:
    if reg_path is None or not reg_path.is_file():
        return {"targets": []}
    try:
        data = load_json(reg_path, {"targets": []})
    except (OSError, ValueError) as exc:
        raise errors.configuration_error(
            f"读取 {env_paths.ENV_TWITTER_REGISTRY_FILE} 失败：{exc}",
            mutation_rejected=True,
        ) from None
    if not isinstance(data.get("targets"), list):
        data["targets"] = []
    return data


def _safe_author_subdir(root: Path, name: Any, *, label: str = "博主目录名") -> Path:
    """校验单段博主目录名无路径分隔符/穿越，并限制在 root 内部。"""
    text = str(name or "").strip()
    if (
        not text
        or text in {".", ".."}
        or "/" in text
        or "\\" in text
        or ":" in text
        or any(ord(ch) < 32 for ch in text)
    ):
        raise errors.path_unsafe(f"{label} 非法或包含路径分隔符")
    try:
        return inside(root, text)
    except ValueError as exc:
        raise errors.path_unsafe(f"{label} 越界：{exc}") from None


def _is_safe_dir(path: Path) -> bool:
    return path.is_dir() and not path.is_symlink() and not pathguard.is_linkish(path)


def _resolve_target_local_dir(target: dict, cos_lib: dict | None) -> Path | None:
    raw = str(target.get("local_dir") or "").strip()
    if raw:
        return Path(raw).resolve()
    if isinstance(cos_lib, dict) and isinstance(cos_lib.get("rootPath"), str) and cos_lib["rootPath"].strip():
        name = str(target.get("name") or "").strip()
        if name:
            return _safe_author_subdir(Path(cos_lib["rootPath"]), name, label="正式 COS 目录名")
    return None


def _target_cos_directory(target: dict) -> str:
    explicit = str(target.get("directory") or "").strip().strip("/")
    if explicit:
        return explicit
    name = str(target.get("name") or "").strip().strip("/")
    sub = str(target.get("media_subfolder") or "").strip().strip("/")
    parts = [p for p in (name, sub) if p]
    return "/".join(parts)


def _extract_item(message) -> dict:
    data = message[2]
    value = {field: str(data.get(field) or "") for field in ("tweet_id", "content", "extension")}
    value.update(
        url=message[1],
        date=date_string(str(data.get("date") or "")),
        num=int(data.get("num") or 1),
        count=int(data.get("count") or 1),
        hashtags=list(data.get("hashtags") or []),
    )
    value["extension"] = value["extension"].lower() or "jpg"
    if "." + value["extension"] not in MEDIA_EXTS or not value["date"]:
        raise ValueError("不支持的媒体格式或缺少发布时间")
    media_key(value)
    return value


def _download_media(session, pil_image, requests_mod, item: dict, directory: Path, delay: float = 0.5) -> Path:
    parsed = urlsplit(item["url"])
    if parsed.scheme != "https" or parsed.hostname not in ALLOWED_CDN_HOSTS:
        raise ValueError("媒体 URL 必须来自 HTTPS 官方 Twitter CDN（pbs.twimg.com / video.twimg.com）")
    stamp = item["date"].replace(":", "-").replace(" ", "_")
    name = f"{stamp}_{item['num']}.{item['extension']}"
    last_error = None
    for attempt in range(3):
        fd, temporary = tempfile.mkstemp(prefix=".download-", dir=directory)
        os.close(fd)
        try:
            with session.get(item["url"], timeout=(10, 45), stream=True, allow_redirects=False) as response:
                response.raise_for_status()
                if response.status_code != 200:
                    raise ValueError(f"非预期 HTTP 状态码：{response.status_code}")
                size = 0
                with open(temporary, "wb") as output:
                    for chunk in response.iter_content(chunk_size=256 * 1024):
                        if chunk:
                            output.write(chunk)
                            size += len(chunk)
                expected = response.headers.get("Content-Length")
                if size == 0 or (expected and not response.headers.get("Content-Encoding") and size != int(expected)):
                    raise ValueError("下载内容不完整")
                if item["extension"] not in {"mp4", "webm"}:
                    with pil_image.open(temporary) as image:
                        image.verify()
                else:
                    with open(temporary, "rb") as stream:
                        header = stream.read(32)
                    if not (b"ftyp" in header or header.startswith(b"\x1aE\xdf\xa3")):
                        raise ValueError("无效的视频容器头")
                destination = unique_path(directory, name)
                copy_new(Path(temporary), destination)
                return destination
        except (OSError, ValueError, requests_mod.RequestException) as exc:
            last_error = exc
            status = getattr(getattr(exc, "response", None), "status_code", None)
            if status in {401, 403, 429}:
                raise MediaAccessBlocked(f"CDN 返回 HTTP {status}，已停止抓取以保护账号与断点") from exc
            if attempt < 2:
                time.sleep(min(2 ** attempt, 8))
        finally:
            if os.path.exists(temporary):
                os.unlink(temporary)
            time.sleep(max(delay, 0.0))
    raise RuntimeError(f"媒体下载在有限重试后失败：{last_error}")


def _reconcile_stage_deletions(author_stage: Path, working: dict, rejected_hashes: set[str]) -> tuple[list[Path], int]:
    """同步人工筛图删除：暂存文件已消失且非 [撤回珍藏] 时记为 rejected 并写入防复活哈希。"""
    records = working.setdefault("records", {})
    staged_files: list[Path] = []
    newly_rejected = 0
    for record in records.values():
        filename = record.get("filename")
        status = record.get("status")
        if filename and status in {"staged", "pending", "failed"}:
            path = inside(author_stage, filename)
            if path.is_file():
                staged_files.append(path)
            elif status == "staged" and not is_recall_protected(filename):
                record["status"] = "rejected"
                newly_rejected += 1
        if record.get("status") == "rejected" and record.get("sha256"):
            rejected_hashes.add(record["sha256"])
    return staged_files, newly_rejected


def _fetch_single_handle(
    *,
    author_stage: Path,
    formal_dir: Path | None,
    user: str,
    primary: str,
    aliases: list[str],
    cookie_path: Path,
    strict_min_date: str | None = None,
    incremental: bool = True,
    max_tweets: int | None = None,
    delay: float = 0.5,
    gdl_config=None,
    gdl_extractor=None,
    requests_mod=None,
    pil_image=None,
) -> dict:
    """对单个账号执行增量/全量暂存抓取（保持置顶乱序断点保护与 SHA-256 去重）。"""
    user = normalize_handle(user)
    primary = normalize_handle(primary)
    alias_set = {normalize_handle(a) for a in aliases if str(a).strip()}
    allowed = {primary, *alias_set}
    allowed_cf = {a.casefold() for a in allowed}

    formal_state = load_json(formal_dir / LEDGER) if formal_dir and (formal_dir / LEDGER).is_file() else {}
    if formal_state.get("author") and str(formal_state["author"]).casefold() not in allowed_cf:
        raise errors.conflict("目标正式账本的 author 与请求 handle/别名不一致")

    if formal_dir is not None:
        if author_stage == formal_dir or author_stage.is_relative_to(formal_dir) or formal_dir.is_relative_to(author_stage):
            raise errors.path_unsafe("暂存目录与正式库目录不能相同或嵌套")

    author_stage.mkdir(parents=True, exist_ok=True)
    working = read_stage(author_stage / STAGING)
    if working.get("author") and str(working["author"]).casefold() not in allowed_cf:
        raise errors.conflict("暂存目录已归属其他博主，拒绝混写")

    strict = date_value(strict_min_date or formal_state.get("strict_min_date"))
    progress = formal_state.get("handle_progress", {})
    cutoff = date_value(progress.get(user)) or date_value(
        formal_state.get("latest_scanned_tweet_date") or formal_state.get("latest_archived_tweet_date")
    )
    records = working.setdefault("records", {})
    if strict:
        working["strict_min_date"] = strict.strftime("%Y-%m-%d %H:%M:%S")
    working.update(schema_version=2, author=primary, twitter_url=f"https://x.com/{primary}")
    merged_aliases = sorted(allowed - {primary})
    if merged_aliases:
        working["aliases"] = merged_aliases

    formal_records = formal_state.get("media_records", {})
    rejected_hashes = set(formal_state.get("rejected_hashes", []))
    for rec in records.values():
        if rec.get("status") == "rejected" and rec.get("sha256"):
            rejected_hashes.add(rec["sha256"])

    staged_files, _ = _reconcile_stage_deletions(author_stage, working, rejected_hashes)
    content_index: ContentIndex | None = None
    stats = {"downloaded": 0, "reused": 0, "skipped": 0, "failed": 0}
    attempted: dict[str, int] = {}
    latest: dict | None = None
    completed = False
    truncated_by_max = False
    seen_tweet_ids: set[str] = set()

    def save() -> None:
        working["rejected_hashes"] = sorted(rejected_hashes)
        atomic_json(author_stage / STAGING, working)

    def ingest(item: dict, retry: bool = False) -> None:
        nonlocal latest, content_index
        key = media_key(item)
        if key in attempted:
            prev_attempt = records.get(key, {})
            if (
                attempted[key] >= 2
                or prev_attempt.get("status") != "failed"
                or prev_attempt.get("url") == item.get("url")
            ):
                return
        attempted[key] = attempted.get(key, 0) + 1
        moment = date_value(item["date"])
        if moment is None:
            return
        if strict and moment <= strict:
            return
        if latest is None or moment > (date_value(latest["date"]) or datetime.min.replace(tzinfo=timezone.utc)):
            latest = item

        previous = records.get(key) or formal_records.get(key)
        if (
            previous is records.get(key)
            and previous
            and previous.get("status") in {"pending", "failed"}
            and previous.get("filename")
            and previous.get("sha256")
        ):
            published = inside(author_stage, previous["filename"])
            if published.is_file():
                if sha256_file(published) != previous["sha256"]:
                    raise ValueError(f"中断恢复时暂存文件内容与记录摘要不符：{key}")
                previous["status"] = "staged"
                stats["reused"] += 1
                save()
                return

        if previous and previous.get("status") in {"rejected", "archived", "pc_archived", "staged"}:
            st = previous["status"]
            if st == "rejected":
                stats["skipped"] += 1
                return
            check_root = author_stage if st == "staged" else formal_dir
            path_name = previous.get("filename") if st == "staged" else (previous.get("target_filename") or previous.get("filename"))
            if check_root and path_name and inside(check_root, path_name).is_file():
                stats["skipped"] += 1
                return
            if st == "staged" and not is_recall_protected(path_name):
                records[key] = dict(previous, status="rejected")
                if previous.get("sha256"):
                    rejected_hashes.add(previous["sha256"])
                save()
                stats["skipped"] += 1
                return
            if is_recall_protected(path_name):
                stats["skipped"] += 1
                return

        if incremental and cutoff and moment < cutoff and not retry:
            stats["skipped"] += 1
            return

        records[key] = dict(item, status="pending")
        save()
        try:
            if content_index is None:
                formal_media = list(media_files(formal_dir)) if formal_dir else []
                content_index = ContentIndex([*formal_media, *staged_files])
            with tempfile.TemporaryDirectory(prefix=".ingest-", dir=author_stage) as scratch:
                incoming = _download_media(session, pil_image, requests_mod, item, Path(scratch), delay)
                digest = sha256_file(incoming)
                records[key]["sha256"] = digest
                if digest in rejected_hashes:
                    records[key]["status"] = "rejected"
                    stats["skipped"] += 1
                else:
                    matched = content_index.find(incoming.stat().st_size, digest)
                    if matched is None:
                        dest = unique_path(author_stage, incoming.name)
                        records[key]["filename"] = dest.relative_to(author_stage).as_posix()
                        save()
                        if os.name == "nt":
                            os.rename(incoming, dest)
                        else:
                            os.link(incoming, dest)
                        content_index.add(dest)
                        staged_files.append(dest)
                        stats["downloaded"] += 1
                        records[key].update(status="staged", filename=dest.relative_to(author_stage).as_posix())
                    else:
                        stats["reused"] += 1
                        if formal_dir and matched.is_relative_to(formal_dir):
                            records[key].update(
                                status="pc_archived",
                                target_filename=matched.relative_to(formal_dir).as_posix(),
                            )
                        else:
                            records[key].update(
                                status="staged",
                                filename=matched.relative_to(author_stage).as_posix(),
                            )
        except Exception as exc:
            records[key].update(status="failed", error=str(exc))
            stats["failed"] += 1
            if isinstance(exc, MediaAccessBlocked):
                save()
                raise
        save()

    gdl_config.set(("extractor", "twitter"), "cookies", str(cookie_path.resolve()))
    try:
        with requests_mod.Session() as session:
            session.headers.update({"User-Agent": "Mozilla/5.0", "Referer": "https://x.com/"})
            pending = dict(formal_records)
            pending.update(records)
            for rec in list(pending.values()):
                if rec.get("status") in {"failed", "pending"} and rec.get("url"):
                    ingest(rec, retry=True)
            stream = gdl_extractor.find(f"https://x.com/{user}/timeline")
            if stream is None:
                raise RuntimeError("gallery-dl 未提供 Twitter extractor")
            with (author_stage / METADATA_LOG).open("a", encoding="utf-8") as log:
                for message in stream:
                    if message[0] != 3:
                        continue
                    item = _extract_item(message)
                    tweet_id = item["tweet_id"]
                    if max_tweets is not None and tweet_id not in seen_tweet_ids and len(seen_tweet_ids) >= max_tweets:
                        truncated_by_max = True
                        break
                    seen_tweet_ids.add(tweet_id)
                    log.write(json.dumps(item, ensure_ascii=False) + "\n")
                    log.flush()
                    # 置顶推文可能乱序：只过滤旧条目，绝不提前 break
                    ingest(item)
            completed = not truncated_by_max
    finally:
        stats["failed"] = sum(1 for key in attempted if records.get(key, {}).get("status") == "failed")
        if completed and latest:
            if user.casefold() == primary.casefold():
                old_scan = date_value(working.get("latest_scanned_tweet_date"))
                new_scan = date_value(latest["date"])
                if new_scan is not None and (old_scan is None or new_scan >= old_scan):
                    working["latest_scanned_tweet_date"] = latest["date"]
                    working["latest_scanned_tweet_id"] = latest["tweet_id"]
            handle_progress = working.setdefault("handle_progress", {})
            old_h = date_value(handle_progress.get(user))
            new_h = date_value(latest["date"])
            if new_h is not None and (old_h is None or new_h >= old_h):
                handle_progress[user] = latest["date"]
        working["last_run_stats"] = stats
        working["scan_complete"] = completed
        save()
        lines = [
            "发布时间为 UTC；可删除不想要的媒体以拒收，请勿删除隐藏状态文件或带 [撤回珍藏] 的文件。",
            "",
        ]
        for key, rec in sorted(records.items()):
            fname = rec.get("filename") or rec.get("target_filename") or ""
            lines.append(f"{key} | {fname} | {rec.get('status')}\n{rec.get('content', '')}\n")
        atomic_text(author_stage / REVIEW_NOTE, "\n".join(lines))

    return {
        "handle": user,
        "stats": stats,
        "tweetsScanned": len(seen_tweet_ids),
        "scanComplete": completed,
        "truncatedByMaxTweets": truncated_by_max,
    }


# --------------------------------------------------------------------------- #
# 5 个动作入口：status / fetch / review / reject / push
# --------------------------------------------------------------------------- #

def action_status(ctx) -> dict:
    """脱敏环境自检 + 依赖状态 + 注册表与暂存区只读概览（绝不回显真实路径或 Cookie）。"""
    env = dict(getattr(ctx, "env", None) or {})
    status = env_paths.describe_twitter_status(env)
    deps = optional_dependencies_status()
    missing_deps = [k for k, ok in deps.items() if not ok]

    reg_path = _try_registry_path(env)
    reg_targets: list[dict] = []
    if reg_path is not None and reg_path.is_file():
        try:
            reg = _load_registry_safe(reg_path)
            for t in reg.get("targets", []):
                if isinstance(t, dict) and t.get("name"):
                    reg_targets.append({
                        "name": str(t["name"]),
                        "aliasCount": len(t.get("aliases") or []),
                        "latestArchivedTweetDate": t.get("latest_archived_tweet_date"),
                        "totalImagesIndexed": t.get("total_images_indexed"),
                    })
        except errors.ToolError:
            reg_targets = []

    stage_root = _try_stage_dir(env)
    staged_summary: list[dict] = []
    if stage_root is not None and _is_safe_dir(stage_root):
        for author_dir in sorted(p for p in stage_root.iterdir() if _is_safe_dir(p) and not p.name.startswith(".")):
            meta_file = author_dir / STAGING
            counts = {"staged": 0, "pc_archived": 0, "rejected": 0, "failed": 0, "pending": 0}
            if meta_file.is_file():
                try:
                    meta = read_stage(meta_file)
                    for rec in meta.get("records", {}).values():
                        st = rec.get("status")
                        if st in counts:
                            counts[st] += 1
                except Exception:
                    pass
            staged_summary.append({
                "name": author_dir.name,
                "mediaFilesOnDisk": len(list(media_files(author_dir))),
                "counts": counts,
            })

    return {
        "action": "status",
        "implemented": True,
        "actions": ["status", "fetch", "review", "reject", "push"],
        **status,
        "optionalDependencies": deps,
        "missingDependencies": missing_deps,
        "fetchReady": bool(status["ready"] and not missing_deps),
        "registryTargetCount": len(reg_targets),
        "registryTargets": reg_targets,
        "stagedAuthors": staged_summary,
        "pushMode": "go_ingest_local_batch_cos_only",
    }


def action_fetch(ctx, *, handle: str | None = None, max_tweets: int | None = None, dry_run: bool = False) -> dict:
    """增量抓取时间轴媒体到暂存目录（支持 dryRun 预览、置顶乱序保护、别名合并与 SHA-256 去重）。"""
    env = dict(getattr(ctx, "env", None) or {})
    stage_root = env_paths.resolve_env_path(env_paths.ENV_TWITTER_STAGE_DIR, env, must_exist=False)
    cookie_path = env_paths.resolve_env_path(
        env_paths.ENV_TWITTER_COOKIES_FILE, env, must_exist=not dry_run
    )
    reg_path = _try_registry_path(env)
    registry = _load_registry_safe(reg_path)

    api_client = _optional_api_client(ctx)
    cos_lib = None
    if api_client is not None:
        try:
            cos_lib = resolve_cos_library(api_client)
        except Exception:
            cos_lib = None

    all_targets = [t for t in registry.get("targets", []) if isinstance(t, dict) and t.get("name")]
    matched = [t for t in all_targets if not handle or target_matches(t, handle)]
    if not matched and handle:
        dynamic_target = _resolve_target_from_server(api_client, handle, cos_lib)
        if dynamic_target is not None:
            matched = [dynamic_target]
    if not matched:
        hint = (
            f"未在 {env_paths.ENV_TWITTER_REGISTRY_FILE} 或服务端 COS 作者中找到匹配目标"
            + (f"（handle={handle!r}）" if handle else "；请先配置注册表或传入 handle")
        )
        raise errors.precondition_failed(hint, mutation_rejected=True)

    deps = optional_dependencies_status()
    missing_deps = [k for k, ok in deps.items() if not ok]

    if dry_run:
        previews = []
        for target in matched:
            handles = [target["author_handle"], *(target.get("aliases") or [])]
            formal_dir = _resolve_target_local_dir(target, cos_lib)
            ledger = load_json(formal_dir / LEDGER) if formal_dir and (formal_dir / LEDGER).is_file() else {}
            previews.append({
                "name": target["name"],
                "handleCount": len(handles),
                "hasAliases": bool(target.get("aliases")),
                "strictMinDate": target.get("strict_min_date") or ledger.get("strict_min_date"),
                "latestScannedTweetDate": ledger.get("latest_scanned_tweet_date") or ledger.get("latest_archived_tweet_date"),
                "formalLedgerExists": bool(formal_dir and (formal_dir / LEDGER).is_file()),
                "source": "server_dynamic" if target.get("fromServer") else "registry",
            })
        return {
            "action": "fetch",
            "status": "dry_run",
            "dryRun": True,
            "targetCount": len(previews),
            "targets": previews,
            "maxTweets": max_tweets,
            "optionalDependencies": deps,
            "missingDependencies": missing_deps,
            "cookieConfigured": cookie_path.is_file(),
        }

    gdl_config, gdl_extractor, requests_mod, pil_image = _require_fetch_deps()
    results = []
    totals = {"downloaded": 0, "reused": 0, "skipped": 0, "failed": 0}
    for target in matched:
        primary = str(target.get("author_handle") or "").strip().lstrip("@")
        aliases = [str(a).strip().lstrip("@") for a in (target.get("aliases") or []) if str(a).strip()]
        handles = [primary, *[a for a in aliases if a.casefold() != primary.casefold()]]
        formal_dir = _resolve_target_local_dir(target, cos_lib)
        author_stage = _safe_author_subdir(stage_root, target["name"], label="暂存博主目录名")
        per_handle = []
        for h in handles:
            run = _fetch_single_handle(
                author_stage=author_stage,
                formal_dir=formal_dir,
                user=h,
                primary=primary,
                aliases=aliases,
                cookie_path=cookie_path,
                strict_min_date=target.get("strict_min_date"),
                incremental=True,
                max_tweets=max_tweets,
                gdl_config=gdl_config,
                gdl_extractor=gdl_extractor,
                requests_mod=requests_mod,
                pil_image=pil_image,
            )
            per_handle.append(run)
            for k in totals:
                totals[k] += int(run["stats"].get(k, 0))
        results.append({
            "name": target["name"],
            "handlesProcessed": len(per_handle),
            "runs": per_handle,
        })

    return {
        "action": "fetch",
        "status": "applied" if totals["failed"] == 0 else "partial",
        "targetCount": len(results),
        "totals": totals,
        "targets": results,
    }


def _select_stage_authors(stage_root: Path, registry: dict, handle: str | None) -> list[tuple[Path, dict | None]]:
    lookup_by_name = {
        str(t.get("name")): t
        for t in registry.get("targets", [])
        if isinstance(t, dict) and t.get("name")
    }
    selected: list[tuple[Path, dict | None]] = []
    if not _is_safe_dir(stage_root):
        return selected
    for author_dir in sorted(p for p in stage_root.iterdir() if _is_safe_dir(p) and not p.name.startswith(".")):
        target = lookup_by_name.get(author_dir.name)
        if not handle:
            selected.append((author_dir, target))
            continue
        meta_author = ""
        meta_aliases: list[str] = []
        if (author_dir / STAGING).is_file():
            try:
                meta = read_stage(author_dir / STAGING)
                meta_author = str(meta.get("author") or "")
                meta_aliases = list(meta.get("aliases") or [])
            except Exception:
                pass
        probe = target or {"name": author_dir.name, "author_handle": meta_author, "aliases": meta_aliases}
        if target_matches(probe, handle):
            selected.append((author_dir, target))
    return selected


def action_review(ctx, *, handle: str | None = None) -> dict:
    """只读查看暂存区待审媒体清单、人工删图状态与 [撤回珍藏] 保护项（不回显绝对路径）。"""
    env = dict(getattr(ctx, "env", None) or {})
    stage_root = env_paths.resolve_env_path(env_paths.ENV_TWITTER_STAGE_DIR, env, must_exist=True)
    reg_path = _try_registry_path(env)
    registry = _load_registry_safe(reg_path)
    selected = _select_stage_authors(stage_root, registry, handle)

    authors_out = []
    total_staged = 0
    total_deleted_locally = 0
    for author_dir, target in selected:
        meta_path = author_dir / STAGING
        has_manifest = meta_path.is_file()
        meta = read_stage(meta_path) if has_manifest else {"schema_version": 2, "records": {}}
        records = meta.get("records", {})
        known_files = {r.get("filename") for r in records.values() if r.get("filename")}
        untracked = [
            p.relative_to(author_dir).as_posix()
            for p in media_files(author_dir)
            if p.relative_to(author_dir).as_posix() not in known_files
        ]
        counts = {"staged": 0, "pc_archived": 0, "rejected": 0, "failed": 0, "pending": 0, "archived": 0}
        deleted_locally = 0
        items_preview = []
        for key, rec in sorted(records.items()):
            st = str(rec.get("status") or "unknown")
            if st in counts:
                counts[st] += 1
            fname = rec.get("filename") or rec.get("target_filename") or ""
            present = bool(rec.get("filename") and inside(author_dir, rec["filename"]).is_file())
            is_deleted = (st == "staged" and not present)
            if is_deleted:
                deleted_locally += 1
            if st == "staged" and present:
                total_staged += 1
            if len(items_preview) < MAX_REVIEW_ITEMS_PER_AUTHOR:
                items_preview.append({
                    "mediaKey": key,
                    "filename": fname,
                    "status": st,
                    "filePresent": present,
                    "deletedLocally": is_deleted,
                    "recallProtected": is_recall_protected(fname),
                    "date": rec.get("date"),
                    "tweetUrl": f"https://x.com/i/status/{rec['tweet_id']}" if rec.get("tweet_id") else None,
                    "contentPreview": str(rec.get("content") or "")[:120],
                })
        total_deleted_locally += deleted_locally
        authors_out.append({
            "name": author_dir.name,
            "registered": target is not None,
            "hasManifest": has_manifest,
            "counts": counts,
            "deletedLocallyCount": deleted_locally,
            "untrackedFiles": untracked[:20],
            "untrackedCount": len(untracked),
            "items": items_preview,
            "itemsTruncated": len(records) > MAX_REVIEW_ITEMS_PER_AUTHOR,
        })

    return {
        "action": "review",
        "authorCount": len(authors_out),
        "totalStagedOnDisk": total_staged,
        "totalDeletedLocally": total_deleted_locally,
        "authors": authors_out,
    }


def action_reject(
    ctx,
    *,
    handle: str | None = None,
    media_keys: list[str] | None = None,
    filenames: list[str] | None = None,
    dry_run: bool = False,
) -> dict:
    """固化拒收记录并写入 rejected_hashes 防复活（自动跳过 [撤回珍藏] 保护文件）。"""
    env = dict(getattr(ctx, "env", None) or {})
    stage_root = env_paths.resolve_env_path(env_paths.ENV_TWITTER_STAGE_DIR, env, must_exist=True)
    reg_path = _try_registry_path(env)
    registry = _load_registry_safe(reg_path)
    selected = _select_stage_authors(stage_root, registry, handle)
    if not selected:
        raise errors.precondition_failed("暂存区未找到匹配的博主目录", mutation_rejected=True)

    explicit_keys = {str(k).strip() for k in (media_keys or []) if str(k).strip()}
    explicit_files = {str(f).strip().casefold() for f in (filenames or []) if str(f).strip()}
    api_client = _optional_api_client(ctx)
    cos_lib = None
    if api_client is not None:
        try:
            cos_lib = resolve_cos_library(api_client)
        except Exception:
            cos_lib = None

    summary = []
    total_rejected = 0
    total_protected = 0

    for author_dir, target in selected:
        meta_path = author_dir / STAGING
        if not meta_path.is_file():
            continue
        meta = read_stage(meta_path)
        records = meta.get("records", {})
        formal_dir = _resolve_target_local_dir(target, cos_lib) if target else None
        formal_state = load_json(formal_dir / LEDGER) if formal_dir and (formal_dir / LEDGER).is_file() else None
        rejected_hashes = set(meta.get("rejected_hashes", []))
        if formal_state:
            rejected_hashes.update(formal_state.get("rejected_hashes", []))

        to_reject: list[tuple[str, dict, str, Path | None]] = []
        protected_skipped: list[str] = []

        for key, rec in sorted(records.items()):
            if rec.get("status") != "staged":
                continue
            fname = str(rec.get("filename") or "")
            fpath = inside(author_dir, fname) if fname else None
            missing_on_disk = fpath is None or not fpath.is_file()
            explicit = (key in explicit_keys) or (fname.casefold() in explicit_files)
            if not missing_on_disk and not explicit:
                continue
            if is_recall_protected(fname):
                protected_skipped.append(key)
                continue
            reason = "deleted_locally" if missing_on_disk else "explicit"
            to_reject.append((key, rec, reason, fpath))

        if not dry_run and to_reject:
            for key, rec, reason, fpath in to_reject:
                if fpath is not None and fpath.is_file():
                    if not rec.get("sha256"):
                        rec["sha256"] = sha256_file(fpath)
                    fpath.unlink()
                rec["status"] = "rejected"
                rec["rejectedReason"] = reason
                if rec.get("sha256"):
                    rejected_hashes.add(rec["sha256"])
            meta["rejected_hashes"] = sorted(rejected_hashes)
            atomic_json(meta_path, meta)
            if formal_dir and formal_state is not None:
                formal_state["rejected_hashes"] = sorted(rejected_hashes)
                formal_records = formal_state.setdefault("media_records", {})
                for key, rec, _reason, _fpath in to_reject:
                    if formal_records.get(key, {}).get("status") != "archived":
                        formal_records[key] = dict(rec, status="rejected")
                atomic_json(formal_dir / LEDGER, formal_state)

        remaining_staged = sum(
            1 for r in records.values()
            if r.get("status") == "staged"
            and (dry_run or r.get("status") == "staged")
        )
        if dry_run:
            remaining_staged -= len(to_reject)
        total_rejected += len(to_reject)
        total_protected += len(protected_skipped)
        summary.append({
            "name": author_dir.name,
            "newlyRejectedCount": len(to_reject),
            "newlyRejectedKeys": [k for k, _, _, _ in to_reject[:50]],
            "protectedSkipped": protected_skipped,
            "remainingStaged": max(0, remaining_staged),
            "rejectedHashCount": len(rejected_hashes),
            "formalLedgerSynced": bool(not dry_run and to_reject and formal_dir and formal_state is not None),
        })

    return {
        "action": "reject",
        "status": "dry_run" if dry_run else "applied",
        "dryRun": dry_run,
        "newlyRejectedCount": total_rejected,
        "protectedSkippedCount": total_protected,
        "authors": summary,
    }


def action_push(
    ctx,
    *,
    handle: str | None = None,
    library_id: str | None = None,
    dry_run: bool = False,
) -> dict:
    """将人工复核后的暂存媒体经 Go 服务端 POST /api/v1/libraries/{id}/ingest-local/batch 推入电脑 COS 库。"""
    if getattr(ctx, "client", None) is None:
        raise errors.configuration_error(
            "twitter.archive(action='push') 需要连接 Go 服务端（QIMENG_API_BASE / QIMENG_API_TOKEN）。",
            mutation_rejected=True,
        )
    env = dict(getattr(ctx, "env", None) or {})
    stage_root = env_paths.resolve_env_path(env_paths.ENV_TWITTER_STAGE_DIR, env, must_exist=True)
    reg_path = _try_registry_path(env)
    registry = _load_registry_safe(reg_path)

    cos_lib = resolve_cos_library(ctx.client, library_id)
    resolved_lib_id = str(cos_lib["id"])
    selected = _select_stage_authors(stage_root, registry, handle)
    if not selected:
        raise errors.precondition_failed("暂存区未找到可推送的博主目录", mutation_rejected=True)

    authors_result = []
    totals = {"ingested": 0, "alreadyPresent": 0, "rejected": 0, "failed": 0}

    for author_dir, target in selected:
        meta_path = author_dir / STAGING
        if not meta_path.is_file():
            raise errors.precondition_failed(
                f"暂存目录 {author_dir.name} 缺少 {STAGING}，拒绝推送未识别媒体。",
                mutation_rejected=True,
            )
        meta = read_stage(meta_path)
        records = meta.get("records", {})
        known = {r.get("filename") for r in records.values() if r.get("filename")}
        extras = [
            p.relative_to(author_dir).as_posix()
            for p in media_files(author_dir)
            if p.relative_to(author_dir).as_posix() not in known
        ]
        if extras:
            raise errors.conflict(
                f"暂存目录 {author_dir.name} 存在未登记媒体，请先人工核对：{extras[:10]}"
            )

        effective_target = target or {
            "name": author_dir.name,
            "author_handle": str(meta.get("author") or ""),
            "aliases": list(meta.get("aliases") or []),
        }
        cos_directory = _target_cos_directory(effective_target)
        formal_dir = _resolve_target_local_dir(effective_target, cos_lib)
        if formal_dir is not None:
            if formal_dir == author_dir or formal_dir.is_relative_to(author_dir) or author_dir.is_relative_to(formal_dir):
                raise errors.path_unsafe("暂存目录与正式 COS 库目录重叠")

        formal_state = load_json(formal_dir / LEDGER) if formal_dir and (formal_dir / LEDGER).is_file() else {}
        formal_records = formal_state.setdefault("media_records", {})
        rejected_hashes = set(formal_state.get("rejected_hashes", []))
        rejected_hashes.update(meta.get("rejected_hashes", []))

        ordered_items = sorted(
            records.items(),
            key=lambda kv: (kv[1].get("date") or "", int(kv[1].get("num") or 0), kv[0]),
        )

        # 收集本博主待推批次、待拒收项与已归档项
        push_queue: list[tuple[str, dict, Path, str]] = []
        auto_rejected: list[tuple[str, dict]] = []
        already_archived_keys: list[str] = []

        for key, rec in ordered_items:
            st = rec.get("status")
            if st in {"failed", "pending"}:
                continue
            if st == "rejected":
                if rec.get("sha256"):
                    rejected_hashes.add(rec["sha256"])
                continue
            if st in {"pc_archived", "archived"}:
                already_archived_keys.append(key)
                continue
            if st != "staged":
                raise errors.conflict(f"未知的暂存状态：{st!r}（{key}）")
            fname = rec.get("filename")
            if not fname:
                raise errors.conflict(f"暂存记录缺少 filename：{key}")
            src = inside(author_dir, fname)
            if not src.is_file():
                if is_recall_protected(fname):
                    continue
                auto_rejected.append((key, rec))
                continue
            actual_hash = sha256_file(src)
            if rec.get("sha256") and actual_hash != rec["sha256"]:
                raise errors.conflict(f"暂存文件自下载后被修改，拒绝推送：{fname}")
            push_queue.append((key, rec, src, actual_hash))

        if dry_run:
            authors_result.append({
                "name": author_dir.name,
                "cosDirectory": cos_directory,
                "toPushCount": len(push_queue),
                "toPushPreview": [
                    {"mediaKey": k, "fileName": src.name, "directory": cos_directory}
                    for k, _, src, _ in push_queue[:30]
                ],
                "autoRejectDeletedCount": len(auto_rejected),
                "alreadyArchivedCount": len(already_archived_keys),
            })
            totals["ingested"] += len(push_queue)
            totals["rejected"] += len(auto_rejected)
            totals["alreadyPresent"] += len(already_archived_keys)
            continue

        # 1) 固化人工删除的拒收项
        for key, rec in auto_rejected:
            rec["status"] = "rejected"
            if rec.get("sha256"):
                rejected_hashes.add(rec["sha256"])
            formal_records[key] = dict(rec, status="rejected")
            totals["rejected"] += 1
        if auto_rejected:
            meta["rejected_hashes"] = sorted(rejected_hashes)
            atomic_json(meta_path, meta)

        # 2) 按 ≤100 批调用 Go 服务端 POST /api/v1/libraries/{id}/ingest-local/batch
        author_ingested = 0
        author_already = len(already_archived_keys)
        author_failed = 0
        failed_details: list[dict] = []
        asset_ids: list[str] = []

        for offset in range(0, len(push_queue), MAX_PUSH_BATCH):
            chunk = push_queue[offset : offset + MAX_PUSH_BATCH]
            req_items = [
                {
                    "sourcePath": str(src),
                    "fileName": src.name,
                    "directory": cos_directory,
                }
                for _, _, src, _ in chunk
            ]
            body = {
                "move": False,
                "duplicatePolicy": "skip",
                "defaults": {"directory": cos_directory, "move": False, "duplicatePolicy": "skip"},
                "items": req_items,
            }
            timeout = max(60.0, min(300.0, 20.0 + len(chunk) * 2.0))
            served = ctx.client.post(
                "/api/v1/libraries/" + quote(resolved_lib_id, safe="") + "/ingest-local/batch",
                json_body=body,
                timeout=timeout,
            )
            if not isinstance(served, dict):
                raise errors.internal_error("Go 服务端批量本机入库响应不是对象")
            resp_items = served.get("items") or served.get("results") or []
            if not isinstance(resp_items, list) or len(resp_items) != len(chunk):
                raise errors.internal_error("Go 服务端批量本机入库返回项数与请求不一致")

            for (key, rec, src, digest), outcome in zip(chunk, resp_items):
                st_out = str((outcome or {}).get("status") or "").lower()
                if st_out in {"ingested", "ok", "created", "already_present", "skipped", "duplicate_skipped"}:
                    asset_id = (outcome or {}).get("assetId") or (outcome or {}).get("id")
                    rel_path = (outcome or {}).get("relPath") or f"{cos_directory}/{src.name}".strip("/")
                    if asset_id:
                        asset_ids.append(str(asset_id))
                    rec.update(
                        sha256=digest,
                        status="archived",
                        assetId=asset_id,
                        target_filename=rel_path,
                    )
                    formal_records[key] = dict(rec, filename=rel_path, status="archived")
                    if st_out in {"already_present", "skipped", "duplicate_skipped"}:
                        author_already += 1
                    else:
                        author_ingested += 1
                    # 确认服务端已入库且哈希一致后，安全清理暂存副本（绝不删 [撤回珍藏]）
                    if src.is_file() and not is_recall_protected(src.name):
                        if sha256_file(src) == digest:
                            src.unlink()
                else:
                    author_failed += 1
                    err_code = (
                        (outcome or {}).get("errorCode")
                        or (outcome or {}).get("code")
                        or (outcome or {}).get("error")
                        or "INGEST_FAILED"
                    )
                    err_msg = str((outcome or {}).get("errorMessage") or "").strip()
                    rec["lastPushError"] = str(err_code)
                    detail = {"mediaKey": key, "fileName": src.name, "error": str(err_code)}
                    if err_msg:
                        detail["message"] = err_msg
                    failed_details.append(detail)
            atomic_json(meta_path, meta)

        # 3) 同步正式账本与注册表断点
        if formal_dir is not None and formal_dir.is_dir():
            author_handle = str(effective_target.get("author_handle") or meta.get("author") or "")
            if meta.get("aliases"):
                formal_state["aliases"] = sorted({*formal_state.get("aliases", []), *meta["aliases"]})
            if meta.get("handle_progress"):
                formal_state.setdefault("handle_progress", {}).update(meta["handle_progress"])
            formal_state.update(
                author=author_handle,
                twitter_url=effective_target.get("twitter_url") or (f"https://x.com/{author_handle}" if author_handle else ""),
                rejected_hashes=sorted(rejected_hashes),
            )
            for field in ("latest_scanned_tweet_date", "strict_min_date"):
                proposed = meta.get(field)
                if proposed and (
                    not formal_state.get(field)
                    or (date_value(proposed) or datetime.min.replace(tzinfo=timezone.utc))
                    > (date_value(formal_state[field]) or datetime.min.replace(tzinfo=timezone.utc))
                ):
                    formal_state[field] = proposed
                    if field == "latest_scanned_tweet_date":
                        formal_state["latest_scanned_tweet_id"] = meta.get("latest_scanned_tweet_id")
            update_progress(formal_state)
            formal_state["total_images_indexed"] = len(list(media_files(formal_dir)))
            atomic_json(formal_dir / LEDGER, formal_state)
            if formal_state.get("twitter_url"):
                atomic_text(formal_dir / SOURCE, formal_state["twitter_url"] + "\n")
            write_description(formal_dir, formal_state)
            if target is not None:
                for field in ("latest_archived_tweet_date", "latest_tweet_id", "total_images_indexed", "last_sync_time"):
                    if field in formal_state:
                        target[field] = formal_state[field]

        # 4) 若该博主暂存区已无待处理/失败项，清理本引擎生成的元数据文件
        remaining = any(r.get("status") in {"failed", "pending", "staged"} for r in records.values())
        if not remaining and author_failed == 0:
            for gen_file in (STAGING, METADATA_LOG, REVIEW_NOTE):
                p = author_dir / gen_file
                if p.is_file():
                    p.unlink()
            try:
                if not any(author_dir.iterdir()):
                    author_dir.rmdir()
            except OSError:
                pass

        totals["ingested"] += author_ingested
        totals["alreadyPresent"] += author_already
        totals["failed"] += author_failed
        authors_result.append({
            "name": author_dir.name,
            "cosDirectory": cos_directory,
            "ingested": author_ingested,
            "alreadyPresent": author_already,
            "rejected": len(auto_rejected),
            "failed": author_failed,
            "assetIds": asset_ids[:50],
            "failedItems": failed_details[:20],
            "stageCleaned": not remaining and author_failed == 0,
        })

    if not dry_run and reg_path is not None and reg_path.is_file() and registry.get("targets"):
        registry["updated_at"] = utc_now()
        atomic_json(reg_path, registry)

    return {
        "action": "push",
        "status": "dry_run" if dry_run else ("applied" if totals["failed"] == 0 else "partial"),
        "dryRun": dry_run,
        "pushMode": "go_ingest_local_batch_cos_only",
        "libraryId": resolved_lib_id,
        "libraryName": cos_lib.get("name"),
        "libraryKind": cos_lib.get("kind"),
        "totals": totals,
        "authors": authors_result,
    }
