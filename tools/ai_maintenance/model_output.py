"""有界模型输出、本地结果续读与无损计划引用（无环 Facade）。

完整工具结果只写入可信本机状态目录。模型收到小响应时保持原结构；超过预算时
收到语义摘要、resultRef 与 planRef，需查看完整数据时调用 ``read_ref``。
实现按职责拆分：
- ``model_output_store.py``：结果存储/HMAC 封套/过期清理/加锁落盘与分页读取；
- 本模块保留路径/凭据脱敏、摘要压缩、``presentation_failure``/``present_result``
  与完整 Facade 导出。
"""
from __future__ import annotations

import os
import re

from . import model_output_store as _store, versions

# Facade 透传：常量 / 错误 / 存储与封套函数
STATE_DIR_ENV = _store.STATE_DIR_ENV
OUTPUT_BUDGET_ENV = _store.OUTPUT_BUDGET_ENV
DEFAULT_OUTPUT_BUDGET = _store.DEFAULT_OUTPUT_BUDGET
MAX_OUTPUT_BUDGET = _store.MAX_OUTPUT_BUDGET
MAX_PAGE_BYTES = _store.MAX_PAGE_BYTES
MAX_PAGE_ITEMS = _store.MAX_PAGE_ITEMS
MAX_ARTIFACT_BYTES = _store.MAX_ARTIFACT_BYTES
MAX_TOTAL_BYTES = _store.MAX_TOTAL_BYTES
MAX_ARTIFACTS = _store.MAX_ARTIFACTS
ARTIFACT_TTL_SECONDS = _store.ARTIFACT_TTL_SECONDS
ARTIFACT_FORMAT_VERSION = _store.ARTIFACT_FORMAT_VERSION
_RESULT_REF = _store._RESULT_REF
_PLAN_REF = _store._PLAN_REF

ModelOutputError = _store.ModelOutputError
_ctx_env = _store._ctx_env
_ctx_rulepack_version = _store._ctx_rulepack_version
_binding = _store._binding
_state_root = _store._state_root
_results_dir = _store._results_dir
_json_bytes = _store._json_bytes
_json_size = _store._json_size
_output_budget = _store._output_budget
validate_output_config = _store.validate_output_config
_key_file = _store._key_file
_result_path = _store._result_path
_mac_payload = _store._mac_payload
_clean_expired = _store._clean_expired
_store_result = _store._store_result
_store_result_locked = _store._store_result_locked
_read_envelope = _store._read_envelope
_pointer_tokens = _store._pointer_tokens
_pointer_value = _store._pointer_value
_pointer_child = _store._pointer_child
_safe_pointer = _store._safe_pointer
_with_safe_pointer = _store._with_safe_pointer
_with_redaction_markers = _store._with_redaction_markers
_read_cursor = _store._read_cursor
resolve_plan_ref = _store.resolve_plan_ref

_SAFE_CODE = re.compile(r"^[A-Za-z0-9_.-]{1,80}$")
_BEARER = re.compile(r"(?i)\bBearer\s+[A-Za-z0-9._~+/-]+=*")
_WINDOWS_ABSOLUTE = re.compile(r"(?<![A-Za-z0-9_])[A-Za-z]:[\\/][^\s\"'<>]+")
_UNC_ABSOLUTE = re.compile(r"(?<!\S)\\\\[^\\/\s]+[\\/][^\s\"'<>]+")
_POSIX_ABSOLUTE = re.compile(r"(?<![:/\w])/(?!api(?:/|$))[^\s\"'<>]+")
_CREDENTIAL_NAMES = frozenset({
    "token", "accesstoken", "refreshtoken", "authorization", "password", "passwd",
    "secret", "clientsecret", "apikey", "credential", "credentials", "privatekey",
    "signingkey", "bearer",
})
_PERSISTED_SECRET_NAMES = _CREDENTIAL_NAMES | {"leasetoken"}
_PATH_NAMES = frozenset({
    "path", "filepath", "absolutepath", "outpath", "outdir", "outputpath",
    "outputdir", "directory", "rootpath", "rundir", "sourcepath", "targetpath",
})
_CONTEXT_LIST_KEYS = ("tools", "items", "domains", "steps", "recipes", "playbooks")
_SUMMARY_REQUIRED_KEYS = (
    "status", "error", "errorCode", "code", "message", "platformVersion",
    "toolContractVersion", "rulepackVersion", "planVersion", "count", "totalCount",
    "totalMatched", "toolCount", "requestedToolCount", "returned", "nextCursor", "cursor",
    "truncated", "task", "recipe",
    "playbook", "tool", "permissions", "tools", "next", "discovery", "items", "domains", "steps",
    "availableTasks", "availableRecipes", "availableDomains", "availablePlaybooks",
    "artifactRefs", "frameRefs", "artifactRefStatus",
)


def _key_name(value) -> str:
    return re.sub(r"[^a-z0-9]", "", str(value).casefold())


def _replace_absolute_paths(value: str) -> tuple[str, bool]:
    if value.startswith("file://"):
        return "<本机路径已隐藏>", True
    output = _WINDOWS_ABSOLUTE.sub("<本机路径已隐藏>", value)
    output = _UNC_ABSOLUTE.sub("<本机路径已隐藏>", output)
    output = _POSIX_ABSOLUTE.sub("<本机路径已隐藏>", output)
    # A path-shaped value under a path key is hidden even when it is a relative path.
    return output, output != value


def _model_safe(value, *, token: str = "", path_key: bool = False):
    """递归脱敏模型可见数据；本机绝对路径和凭据字段永不从此函数返回。"""
    if isinstance(value, dict):
        cleaned = {}
        redacted_paths = False
        redacted_credentials = False
        for key, item in value.items():
            if _key_name(key) in _CREDENTIAL_NAMES:
                cleaned[key] = "<凭据已隐藏>"
                redacted_credentials = True
                continue
            safe_key, key_path_redacted = _replace_absolute_paths(str(key))
            if safe_key in cleaned:
                safe_key = safe_key + "<字段名已隐藏>"
            safe, flags = _model_safe(item, token=token, path_key=_key_name(key) in _PATH_NAMES)
            cleaned[safe_key] = safe
            redacted_paths = redacted_paths or key_path_redacted or flags.get("paths", False)
            redacted_credentials = redacted_credentials or flags.get("credentials", False)
        flags = {"paths": redacted_paths, "credentials": redacted_credentials}
        return cleaned, flags
    if isinstance(value, list):
        cleaned = []
        paths = credentials = False
        for item in value:
            safe, flags = _model_safe(item, token=token)
            cleaned.append(safe)
            paths = paths or flags.get("paths", False)
            credentials = credentials or flags.get("credentials", False)
        return cleaned, {"paths": paths, "credentials": credentials}
    if isinstance(value, str):
        output = value
        credentials = False
        if token:
            output = output.replace(token, "<凭据已隐藏>")
            credentials = output != value
        output, bearer_changed = _BEARER.subn("Bearer <凭据已隐藏>", output)
        credentials = credentials or bearer_changed > 0
        if path_key:
            # Keep URL and API route fields intact; only absolute local filesystem paths are redacted.
            if output.startswith("file://"):
                output = "<本机路径已隐藏>"
            elif output.startswith("/") and not output.startswith("/api/"):
                output = "<本机路径已隐藏>"
            elif re.match(r"^[A-Za-z]:[\\/]", output) or output.startswith("\\\\"):
                output = "<本机路径已隐藏>"
        else:
            output, path_changed = _replace_absolute_paths(output)
            return output, {"paths": path_changed, "credentials": credentials}
        return output, {"paths": output != value, "credentials": credentials}
    return value, {"paths": False, "credentials": False}


def _safe_omitted(entries: list[dict]) -> list[dict]:
    return _store._safe_omitted(entries, model_safe=_model_safe)


def _read_page(result_ref: str, target, path: str, cursor: int, limit: int,
               *, page_bytes=MAX_PAGE_BYTES) -> dict:
    return _store._read_page(result_ref, target, path, cursor, limit,
                             page_bytes=page_bytes, model_safe=_model_safe)


def read_result(ctx, payload: dict) -> dict:
    """读取本地结果的有界 JSON 页；path 使用 RFC 6901 JSON Pointer。"""
    return _store.read_result(ctx, payload, model_safe=_model_safe)


def _clip_summary(value, *, depth: int = 0, max_string: int = 220):
    if isinstance(value, str):
        if len(value) <= max_string:
            return value
        return {"preview": value[:max_string], "truncated": True,
                "omittedChars": len(value) - max_string}
    if isinstance(value, list):
        limit = 4 if depth < 2 else 2
        clipped = [_clip_summary(item, depth=depth + 1, max_string=max_string)
                   for item in value[:limit]]
        if len(value) > limit:
            clipped.append({"truncated": True, "omittedItems": len(value) - limit})
        return clipped
    if isinstance(value, dict):
        if depth >= 4:
            return {"kind": "object", "truncated": True, "omittedKeys": len(value)}
        limit = 12 if depth < 2 else 6
        items = list(value.items())
        clipped = {key: _clip_summary(item, depth=depth + 1, max_string=max_string)
                   for key, item in items[:limit]}
        if len(items) > limit:
            clipped["_truncated"] = True
            clipped["_omittedKeys"] = len(items) - limit
        return clipped
    return value


def _compact_tool(item: dict) -> dict:
    keys = ("id", "version", "domain", "kind", "summary", "status", "reason", "availability",
            "permission", "permissionDescription", "permitted", "readOnly", "sideEffects",
            "requiresConfirmation", "confirmationMode", "disabled", "disabledReason", "exposedInConnection", "deprecated")
    result = {key: item[key] for key in keys if key in item}
    requirements = item.get("goApiRequirements")
    if isinstance(requirements, list):
        result["goApiRequirements"] = [
            {key: _clip_summary(requirement[key], max_string=100)
             for key in ("path", "method", "requiredBodyFields", "parameters")
             if key in requirement}
            for requirement in requirements[:3] if isinstance(requirement, dict)
        ]
        if len(requirements) > 3:
            result["requirementsTruncated"] = len(requirements) - 3
    if "schemaSummary" in item:
        result["schemaOnDemand"] = "tools/list"
    return {key: _clip_summary(value, max_string=180) for key, value in result.items()}


def _compact_schema(schema, *, depth: int = 0) -> dict:
    if not isinstance(schema, dict):
        return {"kind": type(schema).__name__, "truncated": True}
    result = {key: schema[key] for key in (
        "type", "additionalProperties", "minLength", "maxLength", "minimum", "maximum",
        "minItems", "maxItems",
    ) if key in schema}
    for key in ("required", "enum"):
        values = schema.get(key)
        if isinstance(values, list):
            result[key] = [_clip_summary(value, max_string=80) for value in values[:24]]
            if len(values) > 24:
                result[key + "Truncated"] = len(values) - 24
                result["truncated"] = True
    if "default" in schema:
        result["default"] = _clip_summary(schema["default"], max_string=80)
    description = schema.get("description")
    if isinstance(description, str):
        result["description"] = description[:160]
        if len(description) > 160:
            result["descriptionTruncated"] = len(description) - 160
    properties = schema.get("properties")
    if isinstance(properties, dict):
        selected = list(properties.items())[:18]
        if depth < 2:
            result["properties"] = {
                name: _compact_schema(value, depth=depth + 1)
                for name, value in selected
            }
        else:
            result["properties"] = [name for name, _value in selected]
        if len(properties) > len(selected):
            result["propertiesTruncated"] = len(properties) - len(selected)
            result["truncated"] = True
    if isinstance(schema.get("items"), dict):
        result["items"] = _compact_schema(schema["items"], depth=depth + 1)
    return result


def _compact_described_tool(item: dict) -> dict:
    keys = ("id", "version", "kind", "domain", "status", "permission", "readOnly",
            "sideEffects", "requiresConfirmation", "confirmationMode", "availability",
            "description", "reason", "capabilityStatus", "enabled", "disabledReason",
            "deprecated", "replacedBy", "handlerRef", "implementationAvailable", "exposedInConnection")
    result = {key: item[key] for key in keys if key in item}
    for key in ("inputSchema", "outputSchema"):
        if isinstance(item.get(key), dict):
            result[key] = _compact_schema(item[key])
    for key in ("examples", "goApiRequirements", "rulesRefs", "missingRuleSections"):
        values = item.get(key)
        if isinstance(values, list):
            result[key] = [_clip_summary(value, max_string=120) for value in values[:4]]
            if len(values) > 4:
                result[key + "Truncated"] = len(values) - 4
    if isinstance(item.get("rulesExcerpt"), dict):
        result["rulesExcerptAvailable"] = sorted(item["rulesExcerpt"].keys())
        result["rulesOnDemand"] = "guide(scene)"
    result["detailsOnDemand"] = "read_ref"
    return {key: _clip_summary(value, max_string=160) for key, value in result.items()}


def _compact_recipe(value):
    if not isinstance(value, dict):
        return _clip_summary(value)
    result = {key: value[key] for key in (
        "recipe", "id", "version", "title", "whenToUse", "target", "requires", "permissions",
        "inputs", "resumePolicy", "status",
    ) if key in value}
    for key in ("steps", "gates", "artifacts", "readback"):
        entries = value.get(key)
        if isinstance(entries, list):
            result[key] = [_clip_summary(item, max_string=150) for item in entries[:8]]
            if len(entries) > 8:
                result[key + "Omitted"] = len(entries) - 8
    return _clip_summary(result, max_string=180)


def _plan_summary(plan: dict) -> dict:
    """Create a non-executable preview; only planRef resolves to a submit-ready plan."""
    summary = {key: plan[key] for key in (
        "tool", "kind", "status", "planVersion", "planFingerprint",
    ) if key in plan}
    target = plan.get("target")
    if isinstance(target, dict):
        target_summary = {}
        library = target.get("library")
        if isinstance(library, dict):
            target_summary["library"] = {key: library[key] for key in ("id", "name") if key in library}
        objects = target.get("objects")
        if isinstance(objects, list):
            target_summary["objects"] = [
                {key: item[key] for key in ("type", "id", "displayName", "fileName") if key in item}
                for item in objects[:3] if isinstance(item, dict)
            ]
            target_summary["objectCount"] = len(objects)
            if len(objects) > 3:
                target_summary["objectsPreviewTruncated"] = len(objects) - 3
        if target_summary:
            summary["target"] = target_summary
    impact = plan.get("impact")
    if isinstance(impact, dict):
        summary["impact"] = _clip_summary(impact, max_string=100)
    for key in ("changes", "operations"):
        entries = plan.get(key)
        if isinstance(entries, list):
            summary[key + "Count"] = len(entries)
            summary[key + "Preview"] = [
                {field: item[field] for field in (
                    "field", "action", "fileName", "directory", "bytes", "assetId", "authorId",
                ) if field in item}
                for item in entries[:3] if isinstance(item, dict)
            ]
            if len(entries) > 3:
                summary[key + "PreviewTruncated"] = len(entries) - 3
    summary["executable"] = False
    return summary


def presentation_failure(tool_id: str, result, exc, *, payload=None, env=None) -> dict:
    """Return a bounded recovery notice when execution returned but rendering failed.

    This is for already-dispatched side effects only. It intentionally does not include the
    original result body: the caller must read back the operation before considering retry.
    """
    env = dict(os.environ if env is None else env)
    code = getattr(exc, "code", None)
    if not isinstance(code, str) or not _SAFE_CODE.fullmatch(code):
        code = "RESULT_PRESENTATION_FAILED"
    notice = {
        "executionCompleted": True,
        "resultPresentationFailed": True,
        "toolId": tool_id if isinstance(tool_id, str) and _SAFE_CODE.fullmatch(tool_id) else "unknown",
        "presentationErrorCode": code,
        "operationIds": [],
        "recovery": ("执行器已返回结果。请按原操作 ID 或资源 ID 回读确认最终状态；"
                     "不要自动重试或重复提交。"),
    }
    status = result.get("status") if isinstance(result, dict) else None
    if isinstance(status, str) and _SAFE_CODE.fullmatch(status):
        notice["originalStatus"] = status

    id_names = {
        "operationid": "operationId", "uploadid": "uploadId", "jobid": "jobId",
        "assetid": "assetId", "authorid": "authorId", "libraryid": "libraryId",
    }
    token = str(env.get("QIMENG_API_TOKEN") or "")
    found = set()

    def collect(value, depth=0):
        if depth > 3 or len(found) >= 8:
            return
        if isinstance(value, dict):
            for key, item in value.items():
                field = id_names.get(_key_name(key))
                if field and (isinstance(item, str) or type(item) is int):
                    text = str(item)
                    if len(text) <= 200 and not any(ord(ch) < 32 for ch in text):
                        safe_value, flags = _model_safe(text, token=token)
                        if not flags.get("paths") and not flags.get("credentials"):
                            found.add((field, safe_value))
                collect(item, depth + 1)
        elif isinstance(value, list):
            for item in value[:20]:
                collect(item, depth + 1)

    collect(result)
    collect(payload)
    notice["operationIds"] = [
        {"kind": field, "value": value}
        for field, value in sorted(found)[:8]
    ]
    try:
        budget = _output_budget(env)
    except ModelOutputError:
        budget = 1024
    while _json_size(notice) > budget and notice["operationIds"]:
        notice["operationIds"].pop()
        notice["operationIdsOmitted"] = True
    return notice


def _summary(result, *, tool_id: str, result_ref: str | None,
             plan_ref: str | None, raw_bytes: int, budget: int, token: str = "",
             store_error: ModelOutputError | None = None,
             plan_summary: dict | None = None) -> dict:
    safe, flags = _model_safe(result, token=token)
    summary: dict = {"truncated": True, "toolId": tool_id, "resultBytes": raw_bytes}
    if result_ref:
        summary["resultRef"] = result_ref
    if plan_ref:
        summary["planRef"] = plan_ref
    if plan_summary is not None:
        summary["planSummary"] = plan_summary
        summary["planPreviewOnly"] = True
    if isinstance(safe, list):
        summary.update({"kind": "list", "count": len(safe),
                        "sample": [_clip_summary(item) for item in safe[:3]]})
        if len(safe) > 3:
            summary["omittedItems"] = len(safe) - 3
    elif isinstance(safe, dict):
        for key in _SUMMARY_REQUIRED_KEYS:
            if key not in safe:
                continue
            value = safe[key]
            if key == "tools" and isinstance(value, list):
                summary[key] = [_compact_tool(item) if isinstance(item, dict)
                                else _clip_summary(item) for item in value[:16]]
                if len(value) > 16:
                    summary["omittedCounts"] = {**summary.get("omittedCounts", {}),
                                                "tools": len(value) - 16}
            elif key == "tool" and isinstance(value, dict):
                summary[key] = _compact_described_tool(value)
            elif key in ("recipe", "playbook"):
                summary[key] = _compact_recipe(value) if key == "recipe" else _clip_summary(value)
            elif key in _CONTEXT_LIST_KEYS and isinstance(value, list):
                summary[key] = [_clip_summary(item) for item in value[:8]]
                if len(value) > 8:
                    summary["omittedCounts"] = {**summary.get("omittedCounts", {}),
                                                key: len(value) - 8}
            else:
                summary[key] = _clip_summary(value)
        counts = {}
        omitted_fields = []
        for key, value in safe.items():
            if key not in summary:
                omitted_fields.append(key)
            if isinstance(value, list):
                counts[key] = len(value)
        if counts:
            summary["collectionCounts"] = counts
        if omitted_fields:
            summary["omittedFields"] = omitted_fields[:50]
            if len(omitted_fields) > 50:
                summary["omittedFieldCount"] = len(omitted_fields)
    else:
        summary["kind"] = type(safe).__name__
        summary["value"] = _clip_summary(safe)
    if flags.get("paths"):
        summary["localPathsRedacted"] = True
    if flags.get("credentials"):
        summary["credentialsRedacted"] = True
    if not result_ref:
        summary["continuationUnavailable"] = {
            "code": store_error.code if store_error else "RESULT_STORE_LIMIT",
            "message": store_error.message if store_error else "本地结果无法保存续读副本，请缩小查询范围后重试",
        }
    if not plan_ref and isinstance(result, dict) and isinstance(result.get("plan"), dict):
        summary["planRefUnavailable"] = {
            "code": store_error.code if store_error else "PLAN_REF_UNAVAILABLE",
            "message": "完整计划未能保存在本地，当前摘要不可执行；请重新 prepare",
        }
        summary["executable"] = False

    # Fit within the configured budget by trimming optional samples/sections, never JSON text.
    for key in ("rules", "guardrails", "availableAliases", "availableRecipes", "availableTasks",
                "availableDomains", "availablePlaybooks", "playbook"):
        if _json_size(summary) <= budget:
            break
        if key in summary:
            del summary[key]
            summary.setdefault("omittedFields", []).append(key)
    for list_key in ("tools", "items", "domains", "steps", "recipes", "playbooks", "next", "sample"):
        while _json_size(summary) > budget and isinstance(summary.get(list_key), list) \
                and len(summary[list_key]) > 1:
            summary[list_key].pop()
            summary["truncatedSummary"] = True
            omitted_counts = summary.setdefault("summaryOmittedCounts", {})
            omitted_counts[list_key] = omitted_counts.get(list_key, 0) + 1
    if _json_size(summary) > budget and isinstance(summary.get("tools"), list):
        summary["tools"] = [_compact_tool(item) for item in summary["tools"][:1]]
    if _json_size(summary) > budget and isinstance(summary.get("tool"), dict):
        tool = summary["tool"]
        for key in ("examples", "goApiRequirements", "rulesRefs", "rulesExcerptAvailable",
                    "runtimeChecks", "errorCodes", "outputSchema", "availability",
                    "description", "permissionDescription", "reason", "deprecatedReason"):
            tool.pop(key, None)
        schema_summary = tool.get("inputSchema")
        if isinstance(schema_summary, dict) and isinstance(schema_summary.get("properties"), dict):
            properties = schema_summary["properties"]
            names = list(properties)[:8]
            schema_summary["properties"] = {name: properties[name] for name in names}
            if len(properties) > len(names):
                schema_summary["propertiesTruncated"] = len(properties) - len(names)
            required = schema_summary.get("required")
            if isinstance(required, list) and len(required) > 8:
                schema_summary["required"] = required[:8]
                schema_summary["requiredTruncated"] = len(required) - 8
            schema_summary["truncated"] = True
    if _json_size(summary) > budget and isinstance(summary.get("planSummary"), dict):
        preview = summary["planSummary"]
        omitted_preview_fields = []
        for key in ("target", "impact", "changesPreview", "operationsPreview"):
            if key in preview:
                preview.pop(key)
                omitted_preview_fields.append(key)
        for key in ("changesPreviewTruncated", "operationsPreviewTruncated"):
            if key in preview:
                preview.pop(key)
                omitted_preview_fields.append(key)
        if omitted_preview_fields:
            preview["truncated"] = True
            preview["omittedFields"] = omitted_preview_fields
    # The irreducible metadata is small; if user configured an unusually small budget, fail
    # explicitly instead of slicing a JSON string or dropping status/version/ref fields.
    if _json_size(summary) > budget:
        raise ModelOutputError("OUTPUT_BUDGET_TOO_SMALL", "输出预算不足以保留必需摘要字段")
    return summary


def present_result(tool_id: str, result, *, env=None, rulepack_version: str):
    """对工具成功结果实施统一响应预算，并保存需要续读或执行的完整结果。"""
    env = dict(os.environ if env is None else env)
    if tool_id == "platform.result.read":
        # Read pages must not be stored again; that would create a ref recursion loop.
        return result
    if not isinstance(rulepack_version, str) or not rulepack_version:
        raise ModelOutputError("RESULT_CONTEXT_INVALID", "当前上下文缺少规则版本，无法生成结果引用")
    token = str(env.get("QIMENG_API_TOKEN") or "")
    safe, flags = _model_safe(result, token=token)
    budget = _output_budget(env)
    is_plan = isinstance(result, dict) and isinstance(result.get("plan"), dict)
    try:
        safe_bytes = _json_bytes(result)
        display = safe
        if (flags.get("paths") or flags.get("credentials")) and not isinstance(display, dict):
            display = {"value": display}
        if flags.get("paths") and isinstance(display, dict):
            display = dict(display)
            display.setdefault("localPathsRedacted", True)
        if flags.get("credentials") and isinstance(display, dict):
            display = dict(display)
            display.setdefault("credentialsRedacted", True)
        safe_size = _json_size(display)
    except ModelOutputError:
        raise
    reference = None
    plan_ref = None
    store_error = None
    plan_summary = _plan_summary(safe.get("plan")) if is_plan and isinstance(safe, dict) else None
    if safe_size > budget or is_plan:
        try:
            binding = _binding(env, rulepack_version, tool_id)
            # Artifact values preserve original plans; credential-like fields are rejected
            # inside a plan because replacing them would violate the no-loss execution contract.
            if is_plan:
                _reject_plan_credentials(result["plan"])
            artifact_result, _artifact_flags = _strip_credentials(result, token=token)
            reference, plan_ref, artifact_size = _store_result(artifact_result, binding, env)
        except ModelOutputError as exc:
            store_error = exc
            artifact_size = len(safe_bytes)
    else:
        artifact_size = len(safe_bytes)

    if safe_size <= budget and not is_plan:
        # Preserve normal small response fields and ordering; only add the opaque planRef.
        output = display
        if store_error:
            if isinstance(output, dict):
                output["planRefUnavailable"] = store_error.to_dict()
            return output
        return output

    if is_plan and plan_ref:
        output = dict(display) if isinstance(display, dict) else {"value": display}
        if flags.get("paths") or flags.get("credentials"):
            # A redacted plan is a preview only; never leave it under the executable `plan` key.
            output.pop("plan", None)
            output["planSummary"] = plan_summary
            output["planPreviewOnly"] = True
            output["truncated"] = True
            omitted_fields = output.get("omittedFields")
            if not isinstance(omitted_fields, list):
                omitted_fields = []
                output["omittedFields"] = omitted_fields
            if "plan" not in omitted_fields:
                omitted_fields.append("plan")
        output["planRef"] = plan_ref
        if _json_size(output) <= budget:
            return output
    if is_plan and store_error and safe_size <= budget \
            and not flags.get("paths") and not flags.get("credentials"):
        # This is still a complete small plan. Keep the legacy plain-plan route available;
        # add a terse note only when it fits the same response budget.
        output = dict(display) if isinstance(display, dict) else {"value": display}
        marked = dict(output)
        marked["planRefUnavailable"] = True
        return marked if _json_size(marked) <= budget else output

    if reference:
        try:
            binding = _binding(env, rulepack_version, tool_id)
            # Use the persisted credential-free copy's size as the stable resultBytes value.
            persisted = _read_envelope(reference, binding, env)
            artifact_size = len(_json_bytes(persisted))
        except ModelOutputError:
            # A freshly written artifact must be readable; fail closed if the filesystem changed.
            raise ModelOutputError("RESULT_STORE_INVALID", "本地结果保存后无法通过完整性校验") from None
    output = _summary(result, tool_id=tool_id, result_ref=reference,
                      plan_ref=plan_ref, raw_bytes=artifact_size, budget=budget,
                      token=token, store_error=store_error, plan_summary=plan_summary)
    return output


def _strip_credentials(value, *, token: str = ""):
    """本地 artifact 不保留凭据字段或当前进程的 API token。"""
    flags = {"credentials": False}
    if isinstance(value, dict):
        result = {}
        for key, item in value.items():
            if _key_name(key) in _PERSISTED_SECRET_NAMES:
                flags["credentials"] = True
                continue
            cleaned, nested = _strip_credentials(item, token=token)
            result[key] = cleaned
            flags["credentials"] = flags["credentials"] or nested["credentials"]
        return result, flags
    if isinstance(value, list):
        result = []
        for item in value:
            cleaned, nested = _strip_credentials(item, token=token)
            result.append(cleaned)
            flags["credentials"] = flags["credentials"] or nested["credentials"]
        return result, flags
    if isinstance(value, str):
        if token and token in value or _BEARER.search(value):
            raise ModelOutputError("RESULT_CREDENTIAL_PRESENT", "结果包含凭据，已拒绝持久化")
        return value, flags
    return value, flags


def _reject_plan_credentials(plan: dict) -> None:
    if isinstance(plan, dict):
        for key, value in plan.items():
            if _key_name(key) in _PERSISTED_SECRET_NAMES:
                raise ModelOutputError("PLAN_CREDENTIAL_PRESENT", "计划包含凭据，已拒绝创建 planRef")
            _reject_plan_credentials(value)
    elif isinstance(plan, list):
        for item in plan:
            _reject_plan_credentials(item)
    elif isinstance(plan, str) and _BEARER.search(plan):
        raise ModelOutputError("PLAN_CREDENTIAL_PRESENT", "计划包含凭据，已拒绝创建 planRef")


__all__ = [
    "STATE_DIR_ENV",
    "OUTPUT_BUDGET_ENV",
    "DEFAULT_OUTPUT_BUDGET",
    "MAX_OUTPUT_BUDGET",
    "MAX_PAGE_BYTES",
    "MAX_PAGE_ITEMS",
    "MAX_ARTIFACT_BYTES",
    "MAX_TOTAL_BYTES",
    "MAX_ARTIFACTS",
    "ARTIFACT_TTL_SECONDS",
    "ARTIFACT_FORMAT_VERSION",
    "ModelOutputError",
    "validate_output_config",
    "presentation_failure",
    "present_result",
    "read_result",
    "resolve_plan_ref",
    "versions",
]
