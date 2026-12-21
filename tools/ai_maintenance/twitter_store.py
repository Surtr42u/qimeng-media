"""X/Twitter 归档引擎的本地存储常量、异常、文件原语与去重索引。

纯本地实现，零网络与可选抓取依赖（gallery_dl/requests/Pillow）；
由 ``twitter_engine.py`` 完整 re-export。
"""
from __future__ import annotations

import hashlib
import json
import os
import re
import shutil
import tempfile
from datetime import datetime, timezone
from pathlib import Path
from typing import Any, Iterator

from . import errors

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
