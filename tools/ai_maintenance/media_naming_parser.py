"""作品编号命名引擎的数据模型、文件名解析与索引构建（从 media_naming.py 拆出）。

顶层只依赖标准库与 ``media_types``，不依赖 ``media_naming`` 或 ``media_naming_locks``，
保持严格无环 import DAG。
"""

from __future__ import annotations

import hashlib
import json
import os
import re
from dataclasses import dataclass
from typing import Any, Iterable, Mapping, Sequence

# ---------------------------------------------------------------------------
# 版本与工具契约
# ---------------------------------------------------------------------------

ENGINE_VERSION = "1.1.0"
PLAN_SCHEMA_VERSION = "2"
TOOL_PREPARE_ID = "media.organize.prepare"
TOOL_APPLY_ID = "media.organize.apply"

# ---------------------------------------------------------------------------
# 命名规则默认值（可在请求的 rules 中覆盖，但默认即用户口径）
# ---------------------------------------------------------------------------

DEFAULT_MIN_CONFIDENCE = 0.8
DEFAULT_MAX_WORK_NUMBER = 9999
DEFAULT_SEPARATOR = " "
DEFAULT_PAGE_BRACKET = ("(", ")")
MAX_GROUPS = 500
MAX_FILES_PER_GROUP = 200
MAX_FAMILY_LENGTH = 200
MAX_FILE_NAME_LENGTH = 255

# ---------------------------------------------------------------------------
# 错误码（与 registry 错误分类对齐；消息只描述规则，不夹带绝对路径/凭据）
# ---------------------------------------------------------------------------

ERR_INVALID_REQUEST = "invalid_request"
ERR_DUPLICATE_SOURCE = "duplicate_source"
ERR_UNKNOWN_SOURCE = "unknown_source"
ERR_INVALID_FAMILY = "invalid_family"
ERR_INVALID_CONFIDENCE = "invalid_confidence"
ERR_NEEDS_CONFIRMATION = "needs_confirmation"
ERR_STALE_PRECONDITION = "stale_precondition"
ERR_PLAN_FINGERPRINT = "plan_fingerprint_mismatch"
ERR_TARGET_CONFLICT = "target_conflict"
ERR_WORK_NUMBER_CONFLICT = "work_number_conflict"
ERR_WORK_NUMBER_GAP = "work_number_gap"
ERR_READBACK = "readback_mismatch"
ERR_LOCK_TIMEOUT = "lock_timeout"
ERR_LOCK_STALE = "lock_stale"


class NamingError(Exception):
    """命名规划/校验失败；code 为稳定机器可读错误码。"""

    def __init__(self, code: str, message: str = "", *, details: Mapping[str, Any] | None = None) -> None:
        self.code = code
        self.details = dict(details or {})
        super().__init__(message or code)


# ---------------------------------------------------------------------------
# 候选分组提案（AI 层输入；乱码文件名只出现在这里，不参与目标命名）
# ---------------------------------------------------------------------------


@dataclass(frozen=True)
class CandidateFile:
    """组内一个成员：库内现有文件名 + 可选资产 ID/证据摘要。"""

    name: str
    asset_id: str = ""
    evidence: str = ""

    @classmethod
    def from_mapping(cls, raw: Mapping[str, Any]) -> "CandidateFile":
        if not isinstance(raw, Mapping):
            raise NamingError(ERR_INVALID_REQUEST, "files 元素必须是对象")
        name = raw.get("name")
        if not isinstance(name, str) or not name:
            raise NamingError(ERR_INVALID_REQUEST, "files[].name 必填且为非空字符串")
        asset_id = raw.get("assetId")
        if asset_id is not None and not isinstance(asset_id, str):
            raise NamingError(ERR_INVALID_REQUEST, "files[].assetId 必须是字符串")
        evidence = raw.get("evidence")
        if evidence is not None and not isinstance(evidence, str):
            raise NamingError(ERR_INVALID_REQUEST, "files[].evidence 必须是字符串")
        return cls(name=name, asset_id=asset_id or "", evidence=evidence or "")


@dataclass(frozen=True)
class CandidateGroup:
    """一个候选作品分组：family 为该作品的基名，files 为待改名成员。"""

    family: str
    files: tuple[CandidateFile, ...]
    confidence: float = 0.0
    confirmed: bool = False
    evidence: tuple[str, ...] = ()
    order: tuple[str, ...] = ()
    existing_work_number: int | None = None

    @classmethod
    def from_mapping(cls, raw: Mapping[str, Any], index: int = 0) -> "CandidateGroup":
        if not isinstance(raw, Mapping):
            raise NamingError(ERR_INVALID_REQUEST, "groups 元素必须是对象", details={"group": index})
        family = raw.get("family")
        if not isinstance(family, str) or not family.strip():
            raise NamingError(ERR_INVALID_FAMILY, "groups[].family 必填且为非空字符串", details={"group": index})
        files_raw = raw.get("files")
        if not isinstance(files_raw, Sequence) or isinstance(files_raw, (str, bytes)) or not files_raw:
            raise NamingError(ERR_INVALID_REQUEST, "groups[].files 必须是非空数组", details={"group": index})
        if len(files_raw) > MAX_FILES_PER_GROUP:
            raise NamingError(
                ERR_INVALID_REQUEST,
                f"单组文件数超过上限 {MAX_FILES_PER_GROUP}",
                details={"group": index},
            )
        files = tuple(CandidateFile.from_mapping(item) for item in files_raw)
        confidence = raw.get("confidence", 0.0)
        if not isinstance(confidence, (int, float)) or isinstance(confidence, bool):
            raise NamingError(ERR_INVALID_CONFIDENCE, "confidence 必须是 0..1 数字", details={"group": index})
        confidence = float(confidence)
        if confidence < 0.0 or confidence > 1.0:
            raise NamingError(ERR_INVALID_CONFIDENCE, "confidence 必须落在 0..1", details={"group": index})
        confirmed = raw.get("confirmed", False)
        if not isinstance(confirmed, bool):
            raise NamingError(ERR_INVALID_REQUEST, "confirmed 必须是布尔值", details={"group": index})
        evidence_raw = raw.get("evidence", ())
        if evidence_raw is None:
            evidence_raw = ()
        if not isinstance(evidence_raw, Sequence) or isinstance(evidence_raw, (str, bytes)):
            raise NamingError(ERR_INVALID_REQUEST, "evidence 必须是字符串数组", details={"group": index})
        evidence = tuple(str(item) for item in evidence_raw)
        order_raw = raw.get("order", ())
        if order_raw is None:
            order_raw = ()
        if not isinstance(order_raw, Sequence) or isinstance(order_raw, (str, bytes)):
            raise NamingError(ERR_INVALID_REQUEST, "order 必须是文件名数组", details={"group": index})
        order = tuple(str(item) for item in order_raw)
        existing_raw = raw.get("existingWorkNumber")
        existing_work_number: int | None
        if existing_raw is None:
            existing_work_number = None
        elif isinstance(existing_raw, int) and not isinstance(existing_raw, bool) and existing_raw >= 1:
            existing_work_number = existing_raw
        else:
            raise NamingError(
                ERR_INVALID_REQUEST,
                "existingWorkNumber 必须是正整数（补图时指向既有作品编号）",
                details={"group": index},
            )
        return cls(
            family=family,
            files=files,
            confidence=confidence,
            confirmed=confirmed,
            evidence=evidence,
            order=order,
            existing_work_number=existing_work_number,
        )


@dataclass(frozen=True)
class NamingRules:
    """命名规则（用户需求默认值见字段默认；页码括号固定半角圆括号，其余可显式覆盖）。"""

    min_confidence: float = DEFAULT_MIN_CONFIDENCE
    require_confirmed: bool = True
    page_bracket: tuple[str, str] = DEFAULT_PAGE_BRACKET
    max_work_number: int = DEFAULT_MAX_WORK_NUMBER

    @classmethod
    def coerce(cls, rules: "NamingRules | Mapping[str, Any] | None") -> "NamingRules":
        if rules is None:
            return cls()
        if isinstance(rules, cls):
            return rules
        if not isinstance(rules, Mapping):
            raise NamingError(ERR_INVALID_REQUEST, "rules 必须是对象")
        min_confidence = rules.get("minConfidence", DEFAULT_MIN_CONFIDENCE)
        if not isinstance(min_confidence, (int, float)) or isinstance(min_confidence, bool):
            raise NamingError(ERR_INVALID_CONFIDENCE, "rules.minConfidence 必须是数字")
        min_confidence = float(min_confidence)
        if min_confidence < 0.0 or min_confidence > 1.0:
            raise NamingError(ERR_INVALID_CONFIDENCE, "rules.minConfidence 必须落在 0..1")
        require_confirmed = rules.get("requireConfirmed", True)
        if not isinstance(require_confirmed, bool):
            raise NamingError(ERR_INVALID_REQUEST, "rules.requireConfirmed 必须是布尔值")
        page_bracket = rules.get("pageBracket", DEFAULT_PAGE_BRACKET)
        if (
            not isinstance(page_bracket, Sequence)
            or isinstance(page_bracket, (str, bytes))
            or len(page_bracket) != 2
            or not all(isinstance(part, str) and part for part in page_bracket)
        ):
            raise NamingError(ERR_INVALID_REQUEST, "rules.pageBracket 必须是两个非空字符串")
        if (page_bracket[0], page_bracket[1]) != DEFAULT_PAGE_BRACKET:
            raise NamingError(
                ERR_INVALID_REQUEST,
                "组图页码固定半角圆括号 (1)…(n)，不支持自定义 pageBracket",
            )
        max_work_number = rules.get("maxWorkNumber", DEFAULT_MAX_WORK_NUMBER)
        if not isinstance(max_work_number, int) or isinstance(max_work_number, bool) or max_work_number < 1:
            raise NamingError(ERR_INVALID_REQUEST, "rules.maxWorkNumber 必须是正整数")
        return cls(
            min_confidence=min_confidence,
            require_confirmed=require_confirmed,
            page_bracket=DEFAULT_PAGE_BRACKET,
            max_work_number=max_work_number,
        )

    def as_dict(self) -> dict[str, Any]:
        return {
            "minConfidence": self.min_confidence,
            "requireConfirmed": self.require_confirmed,
            "pageBracket": list(self.page_bracket),
            "maxWorkNumber": self.max_work_number,
        }


# ---------------------------------------------------------------------------
# 文件名解析（与 server/internal/filing/workname.go 同语法）
# ---------------------------------------------------------------------------

_MARKERS = ("No.", "no.", "NO.", "No ", "no ", "NO ", "#", "EP", "ep", "EP.", "ep.", "Vol.", "vol.")
_PAGE_BRACKETS = (("(", ")"), ("（", "）"))
_LEGACY_BRACKETS = (("(", ")"), ("（", "）"), ("[", "]"), ("【", "】"))
_FAMILY_FORBIDDEN_RE = re.compile(r'[\x00-\x1f\x7f<>:"/\\|?*]')
_ASCII_LOWER_TABLE = str.maketrans("ABCDEFGHIJKLMNOPQRSTUVWXYZ", "abcdefghijklmnopqrstuvwxyz")


def _ascii_lower(text: str) -> str:
    """只折叠 ASCII 大小写（与 Go asciiLower 一致，保留中文/Unicode 原样）。"""
    return text.translate(_ASCII_LOWER_TABLE)


def _is_ascii_digits(text: str) -> bool:
    return bool(text) and all("0" <= ch <= "9" for ch in text)


def _is_ascii_letter(ch: str) -> bool:
    return ("a" <= ch <= "z") or ("A" <= ch <= "Z")


def normalize_family(family: str) -> str:
    """作品族键：空白折叠 + ASCII 小写；用于索引与锁 key，不改变展示名。"""
    return _ascii_lower(" ".join(family.split()))


def validate_family_name(family: str) -> str:
    """校验用于生成文件名的作品基名；返回折叠空白后的展示名。"""
    if not isinstance(family, str) or not family.strip():
        raise NamingError(ERR_INVALID_FAMILY, "family 必须是非空字符串")
    text = " ".join(family.split())
    if len(text) > MAX_FAMILY_LENGTH:
        raise NamingError(ERR_INVALID_FAMILY, f"family 超过 {MAX_FAMILY_LENGTH} 字符")
    if text in (".", ".."):
        raise NamingError(ERR_INVALID_FAMILY, "family 不能是 . 或 ..")
    if _FAMILY_FORBIDDEN_RE.search(text):
        raise NamingError(ERR_INVALID_FAMILY, "family 含文件名非法字符", details={"family": text})
    if text != text.rstrip(" ."):
        raise NamingError(ERR_INVALID_FAMILY, "family 不能以空格或点结尾")
    return text


def split_extension(file_name: str) -> tuple[str, str]:
    """拆分扩展名：与 Go path.Ext/stripExt 一致，最后一个点后的后缀为扩展名。"""
    stem, extension = os.path.splitext(file_name)
    if not stem:
        # 形如 ".gitignore"：整个名字视为无扩展名主体（与原 normNameBase 口径一致）。
        return file_name, ""
    return stem, extension


def _parse_bare_series(base: str) -> tuple[str, str, str, int, int] | None:
    """解析裸作品编号：返回 (family, separator, marker, number, width)。"""
    if not base:
        return None
    end = len(base)
    start = end
    while start > 0 and "0" <= base[start - 1] <= "9":
        start -= 1
    if start == end or start == 0:
        return None
    digit_str = base[start:end]
    number = int(digit_str)
    width = len(digit_str)

    rem = base[:start]
    marker = ""
    for candidate in _MARKERS:
        if rem.endswith(candidate):
            marker = candidate
            rem = rem[: len(rem) - len(candidate)]
            break

    stripped = rem.rstrip()
    if stripped == rem:
        separator = ""
        family = rem
    else:
        separator = rem[len(stripped):]
        family = stripped
    if not family:
        return None
    if not separator and not marker:
        # 无空白紧贴单个 ASCII 字母（如 v2）不按作品编号处理；中文紧贴/多位数字允许。
        if _is_ascii_letter(family[-1]) and width == 1 and len(family.encode("utf-8")) <= 2:
            return None
    return family, separator, marker, number, width


def _trailing_page_suffix(base: str) -> tuple[int, int, str] | None:
    """识别尾随组内页码；返回 (page, page_width, work_part)。"""
    for open_bracket, close_bracket in _PAGE_BRACKETS:
        if not base.endswith(close_bracket):
            continue
        open_index = base.rfind(open_bracket)
        if open_index <= 0:
            continue
        inner = base[open_index + len(open_bracket): len(base) - len(close_bracket)]
        if not _is_ascii_digits(inner):
            continue
        page = int(inner)
        if page <= 0:
            continue
        work_part = base[:open_index].rstrip()
        if not work_part:
            continue
        return page, len(inner), work_part
    return None


def _legacy_bracket_suffix(base: str) -> str | None:
    """识别旧「仅括号序号」格式（{基名} (2)），返回基名；不视为作品编号。"""
    for open_bracket, close_bracket in _LEGACY_BRACKETS:
        if not base.endswith(close_bracket):
            continue
        open_index = base.rfind(open_bracket)
        if open_index <= 0:
            continue
        inner = base[open_index + len(open_bracket): len(base) - len(close_bracket)].strip()
        if not _is_ascii_digits(inner):
            continue
        family = base[:open_index].rstrip()
        if family:
            return family
    return None


@dataclass(frozen=True)
class FileNameInfo:
    """单个库内文件名的解析结果；无法归属编号族时 family 为空串。"""

    file_name: str
    stem: str
    extension: str
    family: str
    family_key: str
    work_number: int | None
    work_width: int
    separator: str
    marker: str
    page_number: int | None
    page_width: int
    is_group_page: bool
    is_legacy_bracket_series: bool

    def as_dict(self) -> dict[str, Any]:
        return {
            "fileName": self.file_name,
            "family": self.family,
            "familyKey": self.family_key,
            "workNumber": self.work_number,
            "workWidth": self.work_width,
            "separator": self.separator,
            "marker": self.marker,
            "pageNumber": self.page_number,
            "pageWidth": self.page_width,
            "isGroupPage": self.is_group_page,
            "isLegacyBracketSeries": self.is_legacy_bracket_series,
        }


def parse_file_name(file_name: str) -> FileNameInfo:
    """解析既有库文件名（独立作品 / 组图页 / 旧括号序号 / 无结构）。"""
    if not isinstance(file_name, str) or not file_name:
        raise NamingError(ERR_INVALID_REQUEST, "file_name 必须是非空字符串")
    stem, extension = split_extension(file_name)
    base = stem

    def make(**kwargs: Any) -> FileNameInfo:
        defaults: dict[str, Any] = {
            "file_name": file_name,
            "stem": stem,
            "extension": extension,
            "family": "",
            "family_key": "",
            "work_number": None,
            "work_width": 0,
            "separator": "",
            "marker": "",
            "page_number": None,
            "page_width": 0,
            "is_group_page": False,
            "is_legacy_bracket_series": False,
        }
        defaults.update(kwargs)
        return FileNameInfo(**defaults)

    page_suffix = _trailing_page_suffix(base)
    if page_suffix is not None:
        page, page_width, work_part = page_suffix
        bare = _parse_bare_series(work_part)
        if bare is not None:
            family, separator, marker, number, width = bare
            return make(
                family=family,
                family_key=normalize_family(family),
                work_number=number,
                work_width=width,
                separator=separator,
                marker=marker,
                page_number=page,
                page_width=page_width,
                is_group_page=True,
            )
        legacy_family = _legacy_bracket_suffix(base)
        return make(
            family=legacy_family or "",
            family_key=normalize_family(legacy_family or ""),
            is_legacy_bracket_series=legacy_family is not None,
        )

    bare = _parse_bare_series(base)
    if bare is not None:
        family, separator, marker, number, width = bare
        return make(
            family=family,
            family_key=normalize_family(family),
            work_number=number,
            work_width=width,
            separator=separator,
            marker=marker,
        )

    legacy_family = _legacy_bracket_suffix(base)
    if legacy_family is not None:
        return make(
            family=legacy_family,
            family_key=normalize_family(legacy_family),
            is_legacy_bracket_series=True,
        )
    return make()


# ---------------------------------------------------------------------------
# 既有库作品索引（family -> 已占作品编号/位宽风格/已占页号）
# ---------------------------------------------------------------------------


@dataclass
class FamilyIndex:
    """一个作品族在目标库/目录中已占用的作品编号与页码。"""

    family: str
    family_key: str
    work_numbers: dict[int, tuple[int, ...]]
    work_width: int
    separator: str
    marker: str

    def next_work_number(self) -> int:
        """下一可用作品编号：优先补最小空号；无空号时取最大编号 +1。

        2026-11-15 用户确认回收空号：改名/删除后不保留空号，新作品优先补位；
        批量重编号由确认后的命名计划把后续作品顺延。
        """
        if not self.work_numbers:
            return 1
        number = 1
        while number in self.work_numbers:
            number += 1
        return number

    def max_page(self, work_number: int) -> int:
        pages = self.work_numbers.get(work_number, ())
        return max(pages) if pages else 0

    def as_dict(self) -> dict[str, Any]:
        return {
            "family": self.family,
            "workNumbers": sorted(self.work_numbers),
            "maxWorkNumber": max(self.work_numbers) if self.work_numbers else 0,
            "workWidth": self.work_width,
            "separator": self.separator,
            "marker": self.marker,
            "pages": {str(number): list(pages) for number, pages in sorted(self.work_numbers.items())},
        }


@dataclass
class WorkIndex:
    """既有库目录的作品索引（纯数据；precondition 指纹另算）。"""

    file_names: tuple[str, ...]
    files: tuple[FileNameInfo, ...]
    families: dict[str, FamilyIndex]

    def family(self, family: str) -> FamilyIndex | None:
        return self.families.get(normalize_family(family))

    def next_work_number(self, family: str) -> int:
        found = self.family(family)
        return found.next_work_number() if found else 1

    def max_page(self, family: str, work_number: int) -> int:
        found = self.family(family)
        return found.max_page(work_number) if found else 0

    def as_dict(self) -> dict[str, Any]:
        return {
            "fileNames": list(self.file_names),
            "families": {
                key: value.as_dict() for key, value in sorted(self.families.items())
            },
        }


def build_work_index(file_names: Iterable[str]) -> WorkIndex:
    """从库内现有文件名构建作品索引（组内页只记页码，不占额外作品编号）。"""
    names = tuple(file_names)
    files = tuple(parse_file_name(name) for name in names)

    grouped: dict[str, list[FileNameInfo]] = {}
    for info in files:
        if info.work_number is None or not info.family_key:
            continue
        grouped.setdefault(info.family_key, []).append(info)

    families: dict[str, FamilyIndex] = {}
    for family_key, infos in grouped.items():
        work_numbers: dict[int, list[int]] = {}
        for info in infos:
            assert info.work_number is not None
            pages = work_numbers.setdefault(info.work_number, [])
            if info.is_group_page and info.page_number is not None and info.page_number not in pages:
                pages.append(info.page_number)
        # 位宽/分隔风格取「最大作品编号 + 最大位宽 + 字典序最小文件名」的观测，
        # 保证同一库同样输入得到确定结果（不依赖文件名传入顺序）。
        max_number = max(work_numbers)
        style_candidates = [info for info in infos if info.work_number == max_number]
        style = sorted(style_candidates, key=lambda item: (-item.work_width, item.file_name))[0]
        families[family_key] = FamilyIndex(
            family=style.family,
            family_key=family_key,
            work_numbers={number: tuple(sorted(pages)) for number, pages in work_numbers.items()},
            work_width=style.work_width,
            separator=style.separator,
            marker=style.marker,
        )
    return WorkIndex(file_names=names, files=files, families=families)


# ---------------------------------------------------------------------------
# 指纹与格式化工具
# ---------------------------------------------------------------------------


def file_names_fingerprint(file_names: Iterable[str]) -> str:
    """前置状态指纹：对目录内文件名全集（排序后）取 SHA-256。"""
    payload = json.dumps(sorted(file_names), ensure_ascii=False, separators=(",", ":"))
    digest = hashlib.sha256(("file-names-v1\n" + payload).encode("utf-8")).hexdigest()
    return "sha256:" + digest


def _format_work_number(number: int, width: int) -> str:
    digits = str(number)
    if width > len(digits):
        return digits.zfill(width)
    return digits


def _build_target_name(
    family: str,
    separator: str,
    number_str: str,
    extension: str,
    page_number: int | None,
    page_bracket: tuple[str, str],
) -> str:
    if page_number is None:
        return f"{family}{separator}{number_str}{extension}"
    open_bracket, close_bracket = page_bracket
    return f"{family}{separator}{number_str} {open_bracket}{page_number}{close_bracket}{extension}"


def _normalize_directory(directory: str) -> str:
    if not isinstance(directory, str):
        raise NamingError(ERR_INVALID_REQUEST, "directory 必须是字符串")
    text = directory.strip()
    if not text or text in ("/", "\\"):
        return ""
    if _FAMILY_FORBIDDEN_RE.search(text.replace("/", "").replace("\\", "")):
        raise NamingError(ERR_INVALID_REQUEST, "directory 含非法控制字符")
    normalized = text.replace("\\", "/").strip("/")
    segments = normalized.split("/")
    if any(segment in ("", ".", "..") for segment in segments):
        raise NamingError(ERR_INVALID_REQUEST, "directory 必须是库内规范化相对路径")
    if re.match(r"^[A-Za-z]:", normalized):
        raise NamingError(ERR_INVALID_REQUEST, "directory 必须是库内相对路径，不能是绝对路径")
    return normalized


def _require_text(value: Any, field_name: str) -> str:
    if not isinstance(value, str) or not value.strip():
        raise NamingError(ERR_INVALID_REQUEST, f"{field_name} 必须是非空字符串")
    return value.strip()


def _coerce_library(library: Any) -> dict[str, str]:
    """库标识：接受 {"id","name"} 或纯字符串，统一为稳定字典（id 必有）。"""
    if isinstance(library, Mapping):
        raw_id = library.get("id", "")
        raw_name = library.get("name", "")
        library_id = raw_id.strip() if isinstance(raw_id, str) else ""
        library_name = raw_name.strip() if isinstance(raw_name, str) else ""
        if not library_id and not library_name:
            raise NamingError(ERR_INVALID_REQUEST, "library 必须包含非空 id 或 name")
        return {"id": library_id or library_name, "name": library_name or library_id}
    if isinstance(library, str) and library.strip():
        text = library.strip()
        return {"id": text, "name": text}
    raise NamingError(ERR_INVALID_REQUEST, "library 必须是库标识对象 {id,name} 或字符串")


def _validate_source_file_name(name: str) -> None:
    if not isinstance(name, str) or not name.strip():
        raise NamingError(ERR_INVALID_REQUEST, "文件名必须是非空字符串")
    if "/" in name or "\\" in name:
        raise NamingError(ERR_INVALID_REQUEST, "文件名不能包含路径分隔符", details={"fileName": name})
    if _FAMILY_FORBIDDEN_RE.search(name):
        raise NamingError(ERR_INVALID_REQUEST, "文件名含控制字符或 Windows 非法字符", details={"fileName": name})
    if len(name) > MAX_FILE_NAME_LENGTH:
        raise NamingError(ERR_INVALID_REQUEST, "文件名超长", details={"fileName": name})


def _coerce_current_file_names(file_names: Iterable[str]) -> tuple[str, ...]:
    if isinstance(file_names, (str, bytes)) or not isinstance(file_names, Sequence):
        raise NamingError(ERR_INVALID_REQUEST, "current_file_names 必须是字符串数组")
    names = tuple(file_names)
    for name in names:
        _validate_source_file_name(name)
    if len(set(names)) != len(names):
        raise NamingError(ERR_INVALID_REQUEST, "current_file_names 存在重复文件名")
    return names
