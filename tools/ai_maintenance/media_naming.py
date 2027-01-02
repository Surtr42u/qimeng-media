"""作品编号与组图页码命名规划/校验引擎（标准库、纯逻辑，无环 Facade）。

实现按职责拆分，保持严格无环 import DAG：
- ``media_naming_parser.py``：常量/错误码、候选分组与规则模型、文件名解析与作品索引；
- ``media_naming_locks.py``：进程内 + O_EXCL 跨进程锁原语；
- 本模块保留规划（``prepare_plan``）、指纹、校验（``validate_plan``）、步骤翻译、
  回读核对（``readback_report``）与完整 ``__all__`` Facade 导出。

命名语法（规则正文见 docs/domain/files.md「作品编号与组图页码」）：
- 独立作品：{基名} {作品编号}.ext
- 组图页：  {基名} {作品编号} ({页码}).ext
"""

from __future__ import annotations

import hashlib
import json
import re
from typing import Any, Mapping, Sequence

from . import media_naming_locks as _locks, media_naming_parser as _parser
from .media_types import numbering_category

# ---------------------------------------------------------------------------
# Facade 导出：常量 / 错误 / 数据模型 / 解析与索引 / 并发锁原语
# ---------------------------------------------------------------------------

ENGINE_VERSION = _parser.ENGINE_VERSION
PLAN_SCHEMA_VERSION = _parser.PLAN_SCHEMA_VERSION
TOOL_PREPARE_ID = _parser.TOOL_PREPARE_ID
TOOL_APPLY_ID = _parser.TOOL_APPLY_ID

DEFAULT_MIN_CONFIDENCE = _parser.DEFAULT_MIN_CONFIDENCE
DEFAULT_MAX_WORK_NUMBER = _parser.DEFAULT_MAX_WORK_NUMBER
DEFAULT_SEPARATOR = _parser.DEFAULT_SEPARATOR
DEFAULT_PAGE_BRACKET = _parser.DEFAULT_PAGE_BRACKET
MAX_GROUPS = _parser.MAX_GROUPS
MAX_FILES_PER_GROUP = _parser.MAX_FILES_PER_GROUP
MAX_FAMILY_LENGTH = _parser.MAX_FAMILY_LENGTH
MAX_FILE_NAME_LENGTH = _parser.MAX_FILE_NAME_LENGTH

DEFAULT_LOCK_TIMEOUT_SECONDS = _locks.DEFAULT_LOCK_TIMEOUT_SECONDS
DEFAULT_LOCK_STALE_SECONDS = _locks.DEFAULT_LOCK_STALE_SECONDS
LOCK_POLL_INTERVAL_SECONDS = _locks.LOCK_POLL_INTERVAL_SECONDS

ERR_INVALID_REQUEST = _parser.ERR_INVALID_REQUEST
ERR_DUPLICATE_SOURCE = _parser.ERR_DUPLICATE_SOURCE
ERR_UNKNOWN_SOURCE = _parser.ERR_UNKNOWN_SOURCE
ERR_INVALID_FAMILY = _parser.ERR_INVALID_FAMILY
ERR_INVALID_CONFIDENCE = _parser.ERR_INVALID_CONFIDENCE
ERR_NEEDS_CONFIRMATION = _parser.ERR_NEEDS_CONFIRMATION
ERR_STALE_PRECONDITION = _parser.ERR_STALE_PRECONDITION
ERR_PLAN_FINGERPRINT = _parser.ERR_PLAN_FINGERPRINT
ERR_TARGET_CONFLICT = _parser.ERR_TARGET_CONFLICT
ERR_WORK_NUMBER_CONFLICT = _parser.ERR_WORK_NUMBER_CONFLICT
ERR_WORK_NUMBER_GAP = _parser.ERR_WORK_NUMBER_GAP
ERR_READBACK = _parser.ERR_READBACK
ERR_LOCK_TIMEOUT = _parser.ERR_LOCK_TIMEOUT
ERR_LOCK_STALE = _parser.ERR_LOCK_STALE

NamingError = _parser.NamingError
CandidateFile = _parser.CandidateFile
CandidateGroup = _parser.CandidateGroup
NamingRules = _parser.NamingRules
FileNameInfo = _parser.FileNameInfo
FamilyIndex = _parser.FamilyIndex
WorkIndex = _parser.WorkIndex

normalize_family = _parser.normalize_family
validate_family_name = _parser.validate_family_name
split_extension = _parser.split_extension
parse_file_name = _parser.parse_file_name
build_work_index = _parser.build_work_index
file_names_fingerprint = _parser.file_names_fingerprint

_format_work_number = _parser._format_work_number
_build_target_name = _parser._build_target_name
_normalize_directory = _parser._normalize_directory
_require_text = _parser._require_text
_coerce_library = _parser._coerce_library
_validate_source_file_name = _parser._validate_source_file_name
_coerce_current_file_names = _parser._coerce_current_file_names

lock_scope = _locks.lock_scope
_lock_file_name = _locks._lock_file_name
SerializedLocks = _locks.SerializedLocks


# ---------------------------------------------------------------------------
# 规划（prepare）：识别分组 -> 分配作品编号 -> 生成页码/目标名 -> 计划 JSON
# ---------------------------------------------------------------------------


def prepare_plan(
    groups: Sequence[Mapping[str, Any] | CandidateGroup],
    current_file_names: Sequence[str],
    *,
    instance: str,
    library: str | Mapping[str, Any],
    directory: str = "",
    rules: NamingRules | Mapping[str, Any] | None = None,
    revision: int | str | None = None,
) -> dict[str, Any]:
    """生成机器可读命名计划（不写任何文件/不调用 API）。

    分组提案中的乱码原始文件名只出现在 changes 的旧名与素材证据里，目标名只由
    family + 作品编号 + 页码 + 原扩展名决定；同 family 多组按提案顺序连续
    分配作品编号（每组只占一个），confidence 不足或未 confirmed 时计划返回
    needs_confirmation，apply 入口必须拒绝。
    """
    instance_text = _require_text(instance, "instance")
    library_value = _coerce_library(library)
    directory_text = _normalize_directory(directory)
    rule_set = NamingRules.coerce(rules)

    current = _coerce_current_file_names(current_file_names)
    current_set = set(current)

    if isinstance(groups, (str, bytes)) or not isinstance(groups, Sequence) or not groups:
        raise NamingError(ERR_INVALID_REQUEST, "groups 必须是非空数组")
    if len(groups) > MAX_GROUPS:
        raise NamingError(ERR_INVALID_REQUEST, f"分组数超过上限 {MAX_GROUPS}")
    candidate_groups: list[CandidateGroup] = []
    for index, raw_group in enumerate(groups):
        if isinstance(raw_group, CandidateGroup):
            coerced = raw_group
        else:
            coerced = CandidateGroup.from_mapping(raw_group, index)
        candidate_groups.append(
            CandidateGroup(
                family=validate_family_name(coerced.family),
                files=coerced.files,
                confidence=coerced.confidence,
                confirmed=coerced.confirmed,
                evidence=coerced.evidence,
                order=coerced.order,
                existing_work_number=coerced.existing_work_number,
            )
        )

    source_names: set[str] = set()
    for index, group in enumerate(candidate_groups):
        names = [item.name for item in group.files]
        for name in names:
            _validate_source_file_name(name)
            if name in source_names:
                raise NamingError(ERR_DUPLICATE_SOURCE, "同一文件出现在多个分组", details={"fileName": name})
            source_names.add(name)
            if name not in current_set:
                raise NamingError(
                    ERR_UNKNOWN_SOURCE,
                    "分组文件不在目标库/目录当前文件名中（先上传入库再准备改名计划）",
                    details={"fileName": name, "group": index},
                )
        if group.order:
            if len(group.order) != len(set(group.order)) or set(group.order) != set(names):
                raise NamingError(
                    ERR_INVALID_REQUEST,
                    "order 必须且只能列出该组全部文件各一次",
                    details={"group": index},
                )

    # 保留整个目录的前置指纹/重名检查；只有编号索引按图片/视频分开。
    indexes = {category: build_work_index([name for name in current
                                          if numbering_category(name) == category])
               for category in {numbering_category(name) for name in current}}
    assignments: list[dict[str, Any]] = []
    used_targets: set[str] = set()
    used_numbers: dict[tuple[str, str], set[int]] = {}

    for group in candidate_groups:
        family_key = normalize_family(group.family)
        categories = {numbering_category(item.name) for item in group.files}
        if len(categories) != 1 or "other" in categories:
            raise NamingError(ERR_INVALID_REQUEST, "一个编号组必须属于图片或视频同一类别")
        category = next(iter(categories))
        numbering_key = (family_key, category)
        family_index = indexes[category].families.get(family_key)
        used = used_numbers.setdefault(
            numbering_key,
            set(family_index.work_numbers) if family_index and family_index.work_numbers else set(),
        )
        ordered_names = list(group.order) if group.order else [item.name for item in group.files]
        file_by_name = {item.name: item for item in group.files}

        if group.existing_work_number is not None:
            work_number = group.existing_work_number
            if family_index is None or work_number not in family_index.work_numbers:
                raise NamingError(
                    ERR_INVALID_REQUEST,
                    "补图的既有作品编号在该 family 下不存在",
                    details={"family": group.family, "workNumber": work_number},
                )
            kind = "group"
            existing_work_number = True
            pages_start = family_index.max_page(work_number) + 1
            work_width = family_index.work_width
            separator = family_index.separator
        else:
            kind = "group" if len(ordered_names) > 1 else "standalone"
            existing_work_number = False
            pages_start = 1 if kind == "group" else 0
            if family_index is not None:
                work_width = family_index.work_width
                separator = family_index.separator
            else:
                work_width = 1
                separator = DEFAULT_SEPARATOR
            work_number = 1
            while work_number in used:
                work_number += 1
            if work_number > rule_set.max_work_number:
                raise NamingError(
                    ERR_WORK_NUMBER_CONFLICT,
                    "作品编号超过规则上限",
                    details={"family": group.family, "workNumber": work_number},
                )
            used.add(work_number)

        number_str = _format_work_number(work_number, work_width)
        pages: list[dict[str, Any]] = []
        for page_index, source_name in enumerate(ordered_names):
            member = file_by_name[source_name]
            _stem, extension = split_extension(source_name)
            if kind == "group":
                page_number: int | None = pages_start + page_index
            else:
                page_number = None
            target_name = _build_target_name(
                family=group.family,
                separator=separator,
                number_str=number_str,
                extension=extension,
                page_number=page_number,
                page_bracket=rule_set.page_bracket,
            )
            if len(target_name) > MAX_FILE_NAME_LENGTH:
                raise NamingError(
                    ERR_TARGET_CONFLICT,
                    "目标文件名超长",
                    details={"family": group.family, "targetName": target_name},
                )
            if target_name in used_targets:
                raise NamingError(
                    ERR_TARGET_CONFLICT,
                    "计划内目标文件名重复",
                    details={"targetName": target_name},
                )
            used_targets.add(target_name)
            pages.append(
                {
                    "sourceName": source_name,
                    "pageNumber": page_number,
                    "targetName": target_name,
                    "assetId": member.asset_id or None,
                    "evidence": member.evidence,
                }
            )
        assignments.append(
            {
                "family": group.family,
                "familyKey": family_key,
                "numberingCategory": category,
                "kind": kind,
                "workNumber": work_number,
                "workNumberStyle": {"separator": separator, "width": work_width},
                "existingWorkNumber": existing_work_number,
                "confidence": group.confidence,
                "confirmed": group.confirmed,
                "evidence": list(group.evidence),
                "pages": pages,
            }
        )

    changes: list[dict[str, Any]] = []
    for assignment in assignments:
        for page in assignment["pages"]:
            if page["sourceName"] == page["targetName"]:
                continue  # 已符合计划，幂等重跑不产生变更
            if page["targetName"] in current_set:
                raise NamingError(
                    ERR_TARGET_CONFLICT,
                    "目标文件名已被目标目录其他文件占用",
                    details={"targetName": page["targetName"]},
                )
            changes.append(
                {
                    "sourceName": page["sourceName"],
                    "targetName": page["targetName"],
                    "assetId": page["assetId"],
                    "instance": instance_text,
                    "library": library_value,
                    "targetDir": directory_text,
                    "action": "move-rename",
                    "family": assignment["family"],
                    "evidence": page["evidence"],
                }
            )

    sources = {change["sourceName"] for change in changes}
    targets = {change["targetName"] for change in changes}
    expected_names = sorted((current_set - sources) | targets)

    reasons: list[dict[str, Any]] = []
    for assignment in assignments:
        if assignment["confidence"] < rule_set.min_confidence:
            reasons.append(
                {
                    "code": "low_confidence",
                    "family": assignment["family"],
                    "confidence": assignment["confidence"],
                    "threshold": rule_set.min_confidence,
                }
            )
        if rule_set.require_confirmed and not assignment["confirmed"]:
            reasons.append(
                {
                    "code": "unconfirmed",
                    "family": assignment["family"],
                    "confidence": assignment["confidence"],
                }
            )

    grouped_files = sum(len(a["pages"]) for a in assignments if a["kind"] == "group")
    standalone_files = sum(len(a["pages"]) for a in assignments if a["kind"] == "standalone")
    appended_pages = sum(len(a["pages"]) for a in assignments if a["existingWorkNumber"])

    plan: dict[str, Any] = {
        "schemaVersion": PLAN_SCHEMA_VERSION,
        "engineVersion": ENGINE_VERSION,
        "tool": {"id": TOOL_PREPARE_ID, "version": ENGINE_VERSION},
        "status": "needs_confirmation" if reasons else "ready",
        "target": {"instance": instance_text, "library": library_value, "directory": directory_text},
        "rules": rule_set.as_dict(),
        "precondition": {
            "fileNames": sorted(current),
            "fingerprint": file_names_fingerprint(current),
            "revision": revision,
        },
        "planFingerprint": "",
        "idempotencyKey": "",
        "permissions": {
            "required": [TOOL_APPLY_ID],
            "confirmationRequired": bool(reasons),
            "confirmed": not reasons,
            "reasons": reasons,
        },
        "noOp": not changes,
        "impact": {
            "groups": len(assignments),
            "works": len(assignments),
            "files": sum(len(a["pages"]) for a in assignments),
            "groupedFiles": grouped_files,
            "standaloneFiles": standalone_files,
            "appendedPages": appended_pages,
            "workNumbers": [a["workNumber"] for a in assignments],
            "renamed": len(changes),
        },
        "groups": assignments,
        "changes": changes,
        "expectedReadback": {
            "directory": directory_text,
            "fileNames": expected_names,
            "removedFileNames": sorted(sources),
        },
        "preview": [],
    }
    plan["preview"] = _build_preview(plan)
    fingerprint = plan_fingerprint(plan)
    plan["planFingerprint"] = fingerprint
    plan["idempotencyKey"] = _build_idempotency_key(plan, fingerprint)
    return plan


def _build_idempotency_key(plan: Mapping[str, Any], fingerprint: str) -> str:
    target = plan["target"]
    material = json.dumps(
        ["idempotency-v1", TOOL_APPLY_ID, target["instance"], target["library"], target["directory"], fingerprint],
        ensure_ascii=False,
        sort_keys=True,
        separators=(",", ":"),
    )
    return "sha256:" + hashlib.sha256(material.encode("utf-8")).hexdigest()


def plan_fingerprint(plan: Mapping[str, Any]) -> str:
    """计划指纹：同一逻辑计划稳定（与输入顺序无关的部分已排序）。"""
    groups = []
    for assignment in plan.get("groups", ()):
        pages = [
            {
                "sourceName": page["sourceName"],
                "pageNumber": page["pageNumber"],
                "targetName": page["targetName"],
            }
            for page in assignment.get("pages", ())
        ]
        pages.sort(key=lambda page: (page["pageNumber"] is None, page["pageNumber"] or 0, page["sourceName"]))
        groups.append(
            {
                "familyKey": assignment["familyKey"],
                "numberingCategory": assignment.get("numberingCategory"),
                "kind": assignment["kind"],
                "workNumber": assignment["workNumber"],
                "existingWorkNumber": assignment["existingWorkNumber"],
                "pages": pages,
            }
        )
    groups.sort(key=lambda item: (item["familyKey"], item["workNumber"], item["kind"]))
    changes = [
        {
            "sourceName": change["sourceName"],
            "targetName": change["targetName"],
            "assetId": change.get("assetId"),
        }
        for change in plan.get("changes", ())
    ]
    changes.sort(key=lambda item: (item["sourceName"], item["targetName"]))
    material = {
        "schemaVersion": plan.get("schemaVersion"),
        "engineVersion": plan.get("engineVersion"),
        "target": plan.get("target"),
        "rules": plan.get("rules"),
        "preconditionFingerprint": plan.get("precondition", {}).get("fingerprint"),
        "groups": groups,
        "changes": changes,
    }
    encoded = json.dumps(material, ensure_ascii=False, sort_keys=True, separators=(",", ":"))
    return "sha256:" + hashlib.sha256(("plan-v1\n" + encoded).encode("utf-8")).hexdigest()


def verify_plan_fingerprint(plan: Mapping[str, Any]) -> bool:
    """校验计划未被外部篡改（apply 前必查）。"""
    try:
        expected = plan.get("planFingerprint")
        return isinstance(expected, str) and expected == plan_fingerprint(plan)
    except (KeyError, TypeError):
        return False


def _build_preview(plan: Mapping[str, Any]) -> list[str]:
    status_label = "可执行" if plan.get("status") == "ready" else "待确认"
    target = plan["target"]
    impact = plan["impact"]
    library = target["library"]
    library_label = " / ".join(
        part for part in (library.get("id"), library.get("name")) if part
    ) if isinstance(library, Mapping) else str(library)
    lines = [
        f"作品命名计划（{status_label}）",
        f"目标：实例 {target['instance']} · 库 {library_label} · 目录 {target['directory'] or '（库根）'}",
        f"现状：{len(plan['precondition']['fileNames'])} 个文件名 · 指纹 {plan['precondition']['fingerprint']}",
        (
            f"影响：{impact['groups']} 个作品 / {impact['files']} 个文件 / "
            f"实际改名 {impact['renamed']} 个 / 补图 {impact['appendedPages']} 页"
        ),
    ]
    for assignment in plan["groups"]:
        pages = assignment["pages"]
        if assignment["kind"] == "group":
            page_desc = (
                f"第{pages[0]['pageNumber']}–{pages[-1]['pageNumber']}页"
                if len(pages) > 1
                else f"第{pages[0]['pageNumber']}页"
            )
            prefix = "补图 " if assignment["existingWorkNumber"] else "组图 "
            lines.append(f"- {prefix}{assignment['family']} · 作品编号 {assignment['workNumber']} · {page_desc}")
        else:
            lines.append(f"- 独立作品 {assignment['family']} · 作品编号 {assignment['workNumber']}")
        for page in pages:
            arrow = "（已符合）" if page["sourceName"] == page["targetName"] else "->"
            lines.append(f"    {page['sourceName']} {arrow} {page['targetName']}")
    if plan.get("noOp"):
        lines.append("（无需改名：现状已符合计划）")
    if plan["permissions"]["reasons"]:
        lines.append("需确认：")
        for reason in plan["permissions"]["reasons"]:
            if reason["code"] == "low_confidence":
                lines.append(
                    f"  · {reason['family']} 置信度 {reason['confidence']:.2f} < {reason['threshold']:.2f}"
                )
            else:
                lines.append(f"  · {reason['family']} 尚未确认分组")
    return lines


def render_preview(plan: Mapping[str, Any]) -> str:
    """人读预览（计划中的 preview 已是人读行，可等宽/中文直接打印）。"""
    preview = plan.get("preview")
    if isinstance(preview, Sequence) and not isinstance(preview, (str, bytes)) and preview:
        return "\n".join(str(line) for line in preview)
    return "\n".join(_build_preview(plan))


# ---------------------------------------------------------------------------
# 校验（apply 前）：重新取现状 -> 前置指纹/计划指纹/占用/编号连续性
# ---------------------------------------------------------------------------


def validate_plan(
    plan: Mapping[str, Any],
    current_file_names: Sequence[str],
    *,
    confirmed: bool = True,
) -> dict[str, Any]:
    """apply 前强制校验；返回 {"ok", "errors": [...], "warnings": [...]}。

    调用方必须重新查询目标目录现状后调用：前置状态指纹变化、计划被改动、
    目标重名/占用、同 family 作品编号重复或人为跳号、未确认计划都会失败。
    """
    errors: list[dict[str, Any]] = []
    warnings: list[dict[str, Any]] = []

    def fail(code: str, message: str, **details: Any) -> None:
        item = {"code": code, "message": message}
        item.update(details)
        errors.append(item)

    if not isinstance(plan, Mapping):
        fail(ERR_INVALID_REQUEST, "plan 必须是对象")
        return {"ok": False, "errors": errors, "warnings": warnings}

    if plan.get("schemaVersion") != PLAN_SCHEMA_VERSION or plan.get("engineVersion") != ENGINE_VERSION:
        fail(ERR_INVALID_REQUEST, "命名规则版本已变化，请重新 prepare")
        return {"ok": False, "errors": errors, "warnings": warnings}

    try:
        rule_set = NamingRules.coerce(plan.get("rules"))
        precondition = plan["precondition"]
        target = plan["target"]
        groups = plan["groups"]
        changes = plan["changes"]
        expected_readback = plan["expectedReadback"]
    except (KeyError, TypeError):
        fail(ERR_INVALID_REQUEST, "plan 缺少必需字段")
        return {"ok": False, "errors": errors, "warnings": warnings}

    if not verify_plan_fingerprint(plan):
        fail(ERR_PLAN_FINGERPRINT, "计划指纹不一致：计划内容已被修改，必须重新 prepare")
    if plan.get("status") != "ready":
        fail(ERR_NEEDS_CONFIRMATION, "计划尚未确认，不允许执行")
    if plan.get("permissions", {}).get("confirmationRequired") and not confirmed:
        fail(ERR_NEEDS_CONFIRMATION, "计划需要用户确认后才能执行")

    try:
        current = _coerce_current_file_names(current_file_names)
    except NamingError as exc:
        fail(exc.code, str(exc))
        return {"ok": False, "errors": errors, "warnings": warnings}
    current_set = set(current)
    observed_fingerprint = file_names_fingerprint(current)
    if observed_fingerprint != precondition.get("fingerprint"):
        fail(
            ERR_STALE_PRECONDITION,
            "目标目录文件名已变化：计划前置指纹失效，必须重新 prepare",
            expected=precondition.get("fingerprint"),
            observed=observed_fingerprint,
        )

    sources: list[str] = []
    targets: list[str] = []
    for change in changes:
        source = change.get("sourceName")
        target_name = change.get("targetName")
        if not isinstance(source, str) or not isinstance(target_name, str):
            fail(ERR_INVALID_REQUEST, "changes 缺 sourceName/targetName")
            continue
        sources.append(source)
        targets.append(target_name)
        if source not in current_set:
            fail(ERR_UNKNOWN_SOURCE, "待改名文件已不在目标目录", fileName=source)
        if change.get("targetDir", target.get("directory")) != target.get("directory"):
            fail(ERR_INVALID_REQUEST, "change.targetDir 与计划目标目录不一致", fileName=source)
    if len(sources) != len(set(sources)):
        fail(ERR_INVALID_REQUEST, "changes.sourceName 重复")
    if len(targets) != len(set(targets)):
        fail(ERR_TARGET_CONFLICT, "计划内目标文件名重复")
    for change in changes:
        target_name = change.get("targetName")
        if isinstance(target_name, str) and target_name in current_set and target_name != change.get("sourceName"):
            fail(ERR_TARGET_CONFLICT, "目标文件名已被其他现存文件占用", targetName=target_name)

    # 编号回收/占用复核：新作品优先补当前最小空号；补图必须指向该
    # family 既有作品编号且页号从既有最大页 +1 起连续。
    current_indexes = {category: build_work_index([name for name in current
                                                 if numbering_category(name) == category])
                       for category in {numbering_category(name) for name in current}}
    used_numbers: dict[tuple[str, str], set[int]] = {}
    for group in groups:
        family = group.get("family")
        family_key = group.get("familyKey")
        work_number = group.get("workNumber")
        if not isinstance(family, str) or not isinstance(family_key, str) or not isinstance(work_number, int):
            fail(ERR_INVALID_REQUEST, "groups 缺 family/familyKey/workNumber")
            continue
        category = group.get("numberingCategory")
        sources_categories = {numbering_category(str(page.get("sourceName", "")))
                              for page in group.get("pages", ())}
        if category not in ("image", "video") or sources_categories != {category}:
            fail(ERR_INVALID_REQUEST, "编号类别与源文件不符", family=family)
            continue
        numbering_key = (family_key, category)
        category_index = current_indexes.get(category)
        family_index = category_index.families.get(family_key) if category_index is not None else None
        used = used_numbers.setdefault(
            numbering_key,
            set(family_index.work_numbers) if family_index and family_index.work_numbers else set(),
        )
        if group.get("existingWorkNumber"):
            if family_index is None or work_number not in family_index.work_numbers:
                fail(ERR_WORK_NUMBER_CONFLICT, "补图作品编号不存在", family=family, workNumber=work_number)
                continue
            expected_start = family_index.max_page(work_number) + 1
            pages = [page.get("pageNumber") for page in group.get("pages", ())]
            expected_pages = list(range(expected_start, expected_start + len(pages)))
            if pages != expected_pages:
                fail(ERR_WORK_NUMBER_CONFLICT, "补图页码必须从既有最大页 +1 起连续", family=family)
        else:
            if work_number in used:
                fail(ERR_WORK_NUMBER_CONFLICT, "作品编号与已占编号冲突", family=family, workNumber=work_number)
            else:
                expected = 1
                while expected in used:
                    expected += 1
                if work_number > expected:
                    fail(ERR_WORK_NUMBER_GAP, "作品编号不得人为跳号", family=family, workNumber=work_number)
                else:
                    used.add(work_number)
        if work_number > rule_set.max_work_number:
            fail(ERR_WORK_NUMBER_CONFLICT, "作品编号超过规则上限", family=family)
        group_pages = list(group.get("pages") or ())
        if group.get("kind") == "group":
            if not group_pages:
                fail(ERR_INVALID_REQUEST, "组图组缺少页码", family=family)
        elif group.get("kind") == "standalone":
            # 独立作品只有 1 个成员且 pageNumber 必须为空（页码仅属于组图页）。
            if len(group_pages) != 1 or group_pages[0].get("pageNumber") is not None:
                fail(ERR_INVALID_REQUEST, "独立作品应恰好一个文件且无组内页码", family=family)
        else:
            fail(ERR_INVALID_REQUEST, "group.kind 必须是 group 或 standalone", family=family)

    # 目标文件名必须能由 family/workNumber/page 重建（防直接篡改 targetName 绕过）
    page_bracket = rule_set.page_bracket
    for group in groups:
        family = group.get("family")
        style = group.get("workNumberStyle") or {}
        separator = style.get("separator", DEFAULT_SEPARATOR)
        width = style.get("width", 1)
        number_str = _format_work_number(int(group.get("workNumber", 0)), int(width))
        for page in group.get("pages", ()):
            source = page.get("sourceName", "")
            _stem, extension = split_extension(str(source))
            rebuilt = _build_target_name(
                family=str(family),
                separator=str(separator),
                number_str=number_str,
                extension=extension,
                page_number=page.get("pageNumber"),
                page_bracket=page_bracket,
            )
            if rebuilt != page.get("targetName"):
                fail(ERR_PLAN_FINGERPRINT, "组内目标文件名与作品编号/页码不一致", targetName=page.get("targetName"))

    computed_expected = sorted((current_set - set(sources)) | set(targets))
    if sorted(expected_readback.get("fileNames", ())) != computed_expected:
        fail(ERR_INVALID_REQUEST, "expectedReadback 与计划变更不一致")
    if not changes:
        warnings.append({"code": "no_op", "message": "计划没有实际改名动作（现状已符合）"})

    return {"ok": not errors, "errors": errors, "warnings": warnings}


# ---------------------------------------------------------------------------
# 执行编排所需纯逻辑（adapter 按此逐步调用正式移动 API）
# ---------------------------------------------------------------------------


def plan_steps(plan: Mapping[str, Any]) -> list[dict[str, Any]]:
    """把计划翻译成逐资产移动步骤；未确认/非 ready 计划直接拒绝执行。"""
    if not isinstance(plan, Mapping):
        raise NamingError(ERR_INVALID_REQUEST, "plan 必须是对象")
    if plan.get("status") != "ready":
        raise NamingError(ERR_NEEDS_CONFIRMATION, "计划尚未确认，apply 拒绝执行")
    if plan.get("permissions", {}).get("confirmationRequired"):
        raise NamingError(ERR_NEEDS_CONFIRMATION, "计划需要用户确认，apply 拒绝执行")
    target = plan.get("target", {})
    steps: list[dict[str, Any]] = []
    for index, change in enumerate(plan.get("changes", ()), start=1):
        asset_id = change.get("assetId")
        steps.append(
            {
                "index": index,
                "family": change.get("family"),
                "assetId": asset_id,
                "sourceName": change["sourceName"],
                "targetDir": change["targetDir"],
                "targetName": change["targetName"],
                "method": "POST",
                "pathTemplate": "/api/v1/assets/{assetId}/move",
                "resolution": "assetId" if asset_id else "byFileName",
                "body": {"targetDir": change["targetDir"], "newName": change["targetName"]},
                "library": target.get("library"),
                "instance": target.get("instance"),
                "onConflict": "abort",
                "expectedReadback": {
                    "directory": target.get("directory", ""),
                    "fileName": change["targetName"],
                },
            }
        )
    return steps


def readback_report(
    plan: Mapping[str, Any],
    actual_file_names: Sequence[str],
    *,
    committed_steps: Sequence[Mapping[str, Any]] = (),
) -> dict[str, Any]:
    """执行后回读核对：预期文件名集合 vs 目标目录实际文件名集合。

    缺失、多余、服务端同名自动改名（基名 (2).ext）任一出现即失败；
    committed_steps 原样保留，供失败报告记录已提交步骤。
    """
    if not isinstance(plan, Mapping):
        raise NamingError(ERR_INVALID_REQUEST, "plan 必须是对象")
    try:
        precondition_names = set(plan["precondition"]["fileNames"])
        changes = plan["changes"]
    except (KeyError, TypeError):
        raise NamingError(ERR_INVALID_REQUEST, "plan 缺少 precondition/changes") from None
    if isinstance(actual_file_names, (str, bytes)) or not isinstance(actual_file_names, Sequence):
        raise NamingError(ERR_INVALID_REQUEST, "actual_file_names 必须是字符串数组")
    actual = sorted({str(name) for name in actual_file_names})

    sources = {change["sourceName"] for change in changes}
    target_names = {change["targetName"] for change in changes}
    expected = sorted((precondition_names - sources) | target_names)
    expected_set = set(expected)
    actual_set = set(actual)

    missing = sorted(expected_set - actual_set)
    extra_candidates = set(actual_set - expected_set)
    auto_renamed: list[dict[str, str]] = []
    still_missing: list[str] = []
    for expected_name in missing:
        stem, extension = split_extension(expected_name)
        pattern = re.compile(r"^" + re.escape(stem) + r" \(\d+\)" + re.escape(extension) + r"$")
        matches = sorted(name for name in extra_candidates if pattern.match(name))
        if matches:
            auto_renamed.append({"expected": expected_name, "actual": matches[0]})
            extra_candidates.discard(matches[0])
        else:
            still_missing.append(expected_name)

    unexpected = sorted(extra_candidates)
    ok = not still_missing and not unexpected and not auto_renamed
    if auto_renamed:
        reason = "auto_renamed"
    elif still_missing:
        reason = "missing"
    elif unexpected:
        reason = "unexpected"
    else:
        reason = None
    return {
        "ok": ok,
        "status": "verified" if ok else "failed",
        "expected": expected,
        "actual": actual,
        "missing": still_missing,
        "unexpected": unexpected,
        "autoRenamed": auto_renamed,
        "reason": reason,
        "committedSteps": [dict(step) for step in committed_steps],
        "expectedFingerprint": file_names_fingerprint(expected),
        "actualFingerprint": file_names_fingerprint(actual),
    }


__all__ = [
    "ENGINE_VERSION",
    "PLAN_SCHEMA_VERSION",
    "TOOL_PREPARE_ID",
    "TOOL_APPLY_ID",
    "DEFAULT_MIN_CONFIDENCE",
    "DEFAULT_MAX_WORK_NUMBER",
    "DEFAULT_SEPARATOR",
    "DEFAULT_PAGE_BRACKET",
    "DEFAULT_LOCK_TIMEOUT_SECONDS",
    "DEFAULT_LOCK_STALE_SECONDS",
    "NamingError",
    "CandidateFile",
    "CandidateGroup",
    "NamingRules",
    "FileNameInfo",
    "FamilyIndex",
    "WorkIndex",
    "parse_file_name",
    "build_work_index",
    "normalize_family",
    "validate_family_name",
    "split_extension",
    "file_names_fingerprint",
    "prepare_plan",
    "plan_fingerprint",
    "verify_plan_fingerprint",
    "render_preview",
    "validate_plan",
    "plan_steps",
    "readback_report",
    "lock_scope",
    "SerializedLocks",
]
