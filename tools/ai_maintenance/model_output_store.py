"""模型输出本地结果存储、HMAC 封套、过期清理与分页续读（从 model_output.py 拆出）。

顶层不依赖 ``model_output``，脱敏回调由调用方显式传入，保持严格无环 import DAG。
"""
from __future__ import annotations

import hashlib
import hmac
import json
import os
import re
import secrets
import stat
import tempfile
import time
from pathlib import Path

from . import client, errors, local_state, pathguard, versions

STATE_DIR_ENV = "QIMENG_AI_STATE_DIR"
OUTPUT_BUDGET_ENV = "QIMENG_AI_OUTPUT_BUDGET_BYTES"
DEFAULT_OUTPUT_BUDGET = 12 * 1024
MAX_OUTPUT_BUDGET = 1024 * 1024
MAX_PAGE_BYTES = 12 * 1024
MAX_PAGE_ITEMS = 500
MAX_ARTIFACT_BYTES = 32 * 1024 * 1024
MAX_TOTAL_BYTES = 256 * 1024 * 1024
MAX_ARTIFACTS = 128
ARTIFACT_TTL_SECONDS = 24 * 60 * 60
ARTIFACT_FORMAT_VERSION = 1
_RESULT_REF = re.compile(r"^r1_([0-9a-f]{32})$")
_PLAN_REF = re.compile(r"^p1_([0-9a-f]{32})$")


class ModelOutputError(errors.ToolError):
    """可安全交给调用端的模型输出/本地 artifact 错误，不携带本机路径或凭据。"""

    def __init__(self, code: str, message: str):
        super().__init__(code, message, category="local_result", exit_code=2,
                         recovery="检查当前实例/版本配置；结果失效或完整性错误时重新执行查询。")


def _ctx_env(ctx) -> dict:
    value = getattr(ctx, "env", None)
    if value is None and isinstance(ctx, dict):
        value = ctx.get("env")
    return dict(os.environ if value is None else value)


def _ctx_rulepack_version(ctx) -> str:
    value = getattr(ctx, "rulepack_version", None)
    if value is None and isinstance(ctx, dict):
        value = ctx.get("rulepack_version")
    if not isinstance(value, str) or not value:
        raise ModelOutputError("RESULT_CONTEXT_INVALID", "当前上下文缺少规则版本，无法读取本地结果")
    return value


def _binding(env, rulepack_version: str, tool_id: str) -> dict:
    if not isinstance(tool_id, str) or not tool_id or len(tool_id) > 160:
        raise ModelOutputError("RESULT_CONTEXT_INVALID", "工具标识非法，无法读取本地结果")
    try:
        origin = client.resolve_api_base(env)
    except (client.ConfigError, TypeError):
        raise ModelOutputError("RESULT_CONTEXT_INVALID", "缺少有效 API 实例配置，无法读取本地结果") from None
    if not origin:
        raise ModelOutputError("RESULT_CONTEXT_INVALID", "缺少有效 API 实例配置，无法读取本地结果")
    token = env.get("QIMENG_API_TOKEN")
    if not isinstance(token, str) or not token or len(token) > client.TOKEN_MAX_LENGTH \
            or any(ord(ch) < 32 for ch in token) or token != token.strip():
        raise ModelOutputError("RESULT_CONTEXT_INVALID", "缺少有效 API 客户端配置，无法读取本地结果")
    return {
        "toolId": tool_id,
        "apiInstanceSha256": hashlib.sha256(origin.encode("utf-8")).hexdigest(),
        "credentialSha256": hashlib.sha256(token.encode("utf-8")).hexdigest(),
        "platformVersion": versions.PLATFORM_VERSION,
        "toolContractVersion": versions.TOOL_CONTRACT_VERSION,
        "rulepackVersion": rulepack_version,
    }


def _state_root(env, binding: dict) -> Path:
    raw = env.get(STATE_DIR_ENV)
    identity = (binding["apiInstanceSha256"][:20] + "-"
                + binding["credentialSha256"][:20])
    if raw:
        if not isinstance(raw, str) or any(ord(ch) < 32 for ch in raw):
            raise ModelOutputError("RESULT_STATE_DIR_INVALID", "QIMENG_AI_STATE_DIR 配置非法")
        candidate = Path(raw)
        if not candidate.is_absolute():
            raise ModelOutputError("RESULT_STATE_DIR_INVALID", "QIMENG_AI_STATE_DIR 必须是绝对路径")
        base = candidate
    else:
        base = Path(tempfile.gettempdir()) / "qimeng-ai"
    try:
        base.mkdir(parents=True, exist_ok=True)
        trusted_base = base.resolve(strict=True)
        instance_root = trusted_base / "model-output" / identity
        # A configured state root is trusted. Everything created below it is owned by
        # this module and may not redirect to a path outside that root.
        for directory in (trusted_base / "model-output", instance_root, instance_root / "results"):
            if directory.exists() and pathguard.is_linkish(directory):
                raise ModelOutputError("RESULT_STATE_DIR_INVALID", "本地结果目录包含链接或重解析点")
            directory.mkdir(exist_ok=True)
        root = instance_root.resolve(strict=True)
        results = (root / "results").resolve(strict=True)
        results.relative_to(root)
        return root
    except ModelOutputError:
        raise
    except (OSError, ValueError):
        raise ModelOutputError("RESULT_STATE_DIR_INVALID", "本地结果目录不可用或越过授权根") from None


def _results_dir(root: Path) -> Path:
    result = root / "results"
    if pathguard.is_linkish(result):
        raise ModelOutputError("RESULT_STATE_DIR_INVALID", "本地结果目录包含链接或重解析点")
    try:
        resolved = result.resolve(strict=True)
        resolved.relative_to(root)
    except (OSError, ValueError):
        raise ModelOutputError("RESULT_STATE_DIR_INVALID", "本地结果目录不可用或越过授权根") from None
    if not resolved.is_dir():
        raise ModelOutputError("RESULT_STATE_DIR_INVALID", "本地结果目录不可用")
    return resolved


def _json_bytes(value) -> bytes:
    try:
        return json.dumps(value, ensure_ascii=False, allow_nan=False, sort_keys=True,
                          separators=(",", ":")).encode("utf-8")
    except (TypeError, ValueError, UnicodeError):
        raise ModelOutputError("RESULT_NOT_JSON", "工具结果不是可保存的 JSON 数据") from None


def _json_size(value) -> int:
    # ASCII escaping gives a conservative bound for the UTF-8 JSON the CLI/MCP emits.
    try:
        return len(json.dumps(value, ensure_ascii=True, allow_nan=False, sort_keys=True,
                              separators=(",", ":")).encode("ascii"))
    except (TypeError, ValueError):
        raise ModelOutputError("RESULT_NOT_JSON", "工具结果不是合法 JSON 数据") from None


def _output_budget(env) -> int:
    raw = env.get(OUTPUT_BUDGET_ENV)
    if raw in (None, ""):
        return DEFAULT_OUTPUT_BUDGET
    try:
        value = int(raw)
    except (TypeError, ValueError):
        raise ModelOutputError("OUTPUT_BUDGET_INVALID", OUTPUT_BUDGET_ENV + " 必须是字节数") from None
    if not 1024 <= value <= MAX_OUTPUT_BUDGET:
        raise ModelOutputError("OUTPUT_BUDGET_INVALID", OUTPUT_BUDGET_ENV + " 必须在 1024..1048576")
    return value


def validate_output_config(env=None) -> None:
    """Validate presentation settings before any tool handler can perform side effects."""
    _output_budget(os.environ if env is None else env)


def _key_file(root: Path) -> Path:
    path = root / ".model-output-integrity-key"
    if path.exists() and pathguard.is_linkish(path):
        raise ModelOutputError("RESULT_STORE_INVALID", "本地结果完整性校验失败")
    flags = os.O_WRONLY | os.O_CREAT | os.O_EXCL | getattr(os, "O_BINARY", 0)
    try:
        descriptor = os.open(path, flags, 0o600)
    except FileExistsError:
        pass
    except OSError:
        raise ModelOutputError("RESULT_STORE_UNAVAILABLE", "本地结果完整性校验不可用") from None
    else:
        try:
            os.write(descriptor, secrets.token_bytes(32))
            os.fsync(descriptor)
        finally:
            os.close(descriptor)
    if pathguard.is_linkish(path):
        raise ModelOutputError("RESULT_STORE_INVALID", "本地结果完整性校验失败")
    try:
        key = path.read_bytes()
    except OSError:
        raise ModelOutputError("RESULT_STORE_UNAVAILABLE", "本地结果完整性校验不可用") from None
    if len(key) != 32:
        raise ModelOutputError("RESULT_STORE_INVALID", "本地结果完整性校验失败")
    return key


def _result_path(root: Path, reference: str) -> Path:
    match = _RESULT_REF.fullmatch(reference) if isinstance(reference, str) else None
    if not match:
        raise ModelOutputError("RESULT_REF_INVALID", "resultRef 格式非法")
    directory = _results_dir(root)
    path = directory / (reference + ".json")
    if pathguard.is_linkish(path):
        raise ModelOutputError("RESULT_STORE_INVALID", "本地结果完整性校验失败")
    try:
        path.resolve(strict=True).relative_to(directory)
    except (OSError, ValueError):
        raise ModelOutputError("RESULT_NOT_FOUND", "本地结果不存在或已过期") from None
    return path


def _mac_payload(reference: str, binding: dict, created_at: int, result_sha256: str) -> bytes:
    return _json_bytes({
        "formatVersion": ARTIFACT_FORMAT_VERSION,
        "resultRef": reference,
        "binding": binding,
        "createdAt": created_at,
        "resultSha256": result_sha256,
    })


def _clean_expired(directory: Path, now: float) -> list[Path]:
    files = []
    for path in directory.glob("r1_*.json"):
        if pathguard.is_linkish(path):
            continue
        try:
            info = path.stat()
        except OSError:
            raise ModelOutputError("RESULT_STORE_UNAVAILABLE", "本地结果容量无法核对") from None
        if not stat.S_ISREG(info.st_mode):
            continue
        if now - info.st_mtime > ARTIFACT_TTL_SECONDS:
            try:
                path.unlink()
            except OSError:
                files.append(path)
            continue
        files.append(path)
    return files


def _store_result(result, binding: dict, env) -> tuple[str, str | None, int]:
    result_bytes = _json_bytes(result)
    if len(result_bytes) > MAX_ARTIFACT_BYTES:
        raise ModelOutputError("RESULT_TOO_LARGE", "本地结果超过单个 artifact 的 32 MiB 上限")
    root = _state_root(env, binding)
    try:
        with local_state.lock_file(root / ".store.lock"):
            return _store_result_locked(result, binding, root, result_bytes)
    except local_state.StateLockError:
        raise ModelOutputError("RESULT_STORE_UNAVAILABLE", "本地结果缓存被占用，未发布新结果引用") from None


def _store_result_locked(result, binding, root, result_bytes):
    directory = _results_dir(root)
    now = int(time.time())
    # The exclusive cache lock means these are abandoned temp files, not active writers.
    for temporary in directory.glob(".result-*.tmp"):
        try:
            temporary.unlink()
        except OSError:
            raise ModelOutputError("RESULT_STORE_UNAVAILABLE", "本地结果临时文件无法清理") from None
    files = _clean_expired(directory, now)
    current_bytes = 0
    for path in files:
        try:
            current_bytes += path.stat().st_size
        except OSError:
            raise ModelOutputError("RESULT_STORE_UNAVAILABLE", "本地结果容量无法核对") from None
    if len(files) >= MAX_ARTIFACTS:
        raise ModelOutputError("RESULT_STORE_LIMIT", "本地结果缓存达到容量限制，请缩小查询范围后重试")

    key = _key_file(root)
    result_ref = "r1_" + secrets.token_hex(16)
    digest = hashlib.sha256(result_bytes).hexdigest()
    mac = hmac.new(key, _mac_payload(result_ref, binding, now, digest), hashlib.sha256).hexdigest()
    envelope = {
        "formatVersion": ARTIFACT_FORMAT_VERSION,
        "resultRef": result_ref,
        "binding": binding,
        "createdAt": now,
        "resultSha256": digest,
        "integrityMac": mac,
        "result": result,
    }
    envelope_bytes = _json_bytes(envelope)
    if len(envelope_bytes) > MAX_ARTIFACT_BYTES:
        raise ModelOutputError("RESULT_TOO_LARGE", "本地结果超过单个 artifact 的 32 MiB 上限")
    if current_bytes + len(envelope_bytes) > MAX_TOTAL_BYTES:
        raise ModelOutputError("RESULT_STORE_LIMIT", "本地结果缓存达到容量限制，请缩小查询范围后重试")
    target = directory / (result_ref + ".json")
    descriptor = None
    temporary = None
    try:
        descriptor, name = tempfile.mkstemp(prefix=".result-", suffix=".tmp", dir=str(directory))
        temporary = Path(name)
        with os.fdopen(descriptor, "wb") as handle:
            descriptor = None
            handle.write(envelope_bytes)
            handle.flush()
            os.fsync(handle.fileno())
        if target.exists() or pathguard.is_linkish(target):
            raise ModelOutputError("RESULT_STORE_INVALID", "本地结果标识冲突，未覆盖已有数据")
        # Hard-link publication is atomic and does not overwrite a pre-existing artifact.
        os.link(temporary, target)
        temporary.unlink()
        temporary = None
    except ModelOutputError:
        raise
    except OSError:
        raise ModelOutputError("RESULT_STORE_UNAVAILABLE", "本地结果无法安全保存") from None
    finally:
        if descriptor is not None:
            os.close(descriptor)
        if temporary is not None:
            try:
                temporary.unlink()
            except OSError:
                pass
    plan_ref = "p1_" + result_ref[3:] if isinstance(result, dict) and isinstance(result.get("plan"), dict) else None
    return result_ref, plan_ref, len(result_bytes)


def _read_envelope(reference: str, binding: dict, env, *, source_tool_any: bool = False) -> dict:
    root = _state_root(env, binding)
    path = _result_path(root, reference)
    try:
        info = path.stat()
        if info.st_size > MAX_ARTIFACT_BYTES or not stat.S_ISREG(info.st_mode):
            raise ModelOutputError("RESULT_STORE_INVALID", "本地结果完整性校验失败")
        raw = path.read_bytes()
        envelope = json.loads(raw.decode("utf-8"))
    except ModelOutputError:
        raise
    except (OSError, UnicodeError, ValueError):
        raise ModelOutputError("RESULT_STORE_INVALID", "本地结果完整性校验失败") from None
    if not isinstance(envelope, dict) or envelope.get("formatVersion") != ARTIFACT_FORMAT_VERSION \
            or envelope.get("resultRef") != reference:
        raise ModelOutputError("RESULT_BINDING_MISMATCH", "本地结果与当前实例、工具或版本不匹配")
    stored_binding = envelope.get("binding")
    if source_tool_any:
        source_tool = stored_binding.get("toolId") if isinstance(stored_binding, dict) else None
        if not isinstance(source_tool, str) or not source_tool:
            raise ModelOutputError("RESULT_BINDING_MISMATCH", "本地结果与当前实例、工具或版本不匹配")
        expected_binding = _binding(env, binding["rulepackVersion"], source_tool)
    else:
        expected_binding = binding
    if stored_binding != expected_binding:
        raise ModelOutputError("RESULT_BINDING_MISMATCH", "本地结果与当前实例、工具或版本不匹配")
    result = envelope.get("result")
    result_bytes = _json_bytes(result)
    digest = hashlib.sha256(result_bytes).hexdigest()
    expected_mac = hmac.new(
        _key_file(root),
        _mac_payload(reference, expected_binding, envelope.get("createdAt"), digest),
        hashlib.sha256,
    ).hexdigest()
    if not hmac.compare_digest(str(envelope.get("resultSha256") or ""), digest) \
            or not hmac.compare_digest(str(envelope.get("integrityMac") or ""), expected_mac):
        raise ModelOutputError("RESULT_TAMPERED", "本地结果完整性校验失败；请重新执行原查询")
    if int(time.time()) - int(envelope.get("createdAt") or 0) > ARTIFACT_TTL_SECONDS:
        raise ModelOutputError("RESULT_EXPIRED", "本地结果已过期，请重新执行原查询")
    return result


# --------------------------------------------------------------------------- #
# JSON Pointer 与分页续读
# --------------------------------------------------------------------------- #

def _pointer_tokens(path: str) -> list[str]:
    if path == "":
        return []
    if not isinstance(path, str) or len(path) > 2048 or not path.startswith("/"):
        raise ModelOutputError("RESULT_PATH_INVALID", "path 必须是 JSON Pointer（空字符串表示根结果）")
    tokens = []
    for token in path[1:].split("/"):
        if re.search(r"~(?![01])", token):
            raise ModelOutputError("RESULT_PATH_INVALID", "path 的 JSON Pointer 转义非法")
        tokens.append(token.replace("~1", "/").replace("~0", "~"))
    return tokens


def _pointer_value(value, tokens: list[str]):
    current = value
    for token in tokens:
        if isinstance(current, dict) and token in current:
            current = current[token]
        elif isinstance(current, list) and re.fullmatch(r"0|[1-9][0-9]*", token) and int(token) < len(current):
            current = current[int(token)]
        else:
            raise ModelOutputError("RESULT_PATH_NOT_FOUND", "path 在本地结果中不存在")
    return current


def _pointer_child(path: str, segment) -> str:
    escaped = str(segment).replace("~", "~0").replace("/", "~1")
    return path + "/" + escaped


def _safe_pointer(path: str) -> tuple[str | None, bool]:
    """Keep JSON Pointer useful while preventing a pointer from disclosing path-like keys."""
    tokens = _pointer_tokens(path)
    for token in tokens:
        if token.startswith("file://") or re.match(r"^[A-Za-z]:[\\/]", token) \
                or token.startswith("\\\\") \
                or (token.startswith("/") and not token.startswith("/api/")):
            return None, True
    return path, False


def _safe_omitted(entries: list[dict], *, model_safe) -> list[dict]:
    result = []
    for entry in entries:
        safe_entry, _ = model_safe({key: value for key, value in entry.items() if key != "path"})
        pointer = entry.get("path")
        if isinstance(pointer, str):
            safe_path, redacted = _safe_pointer(pointer)
            if safe_path is not None:
                safe_entry["path"] = safe_path
            elif redacted:
                safe_entry["pathRedacted"] = True
        result.append(safe_entry)
    return result


def _with_safe_pointer(response: dict, path: str) -> dict:
    safe_path, redacted = _safe_pointer(path)
    if safe_path is not None:
        response["path"] = safe_path
    elif redacted:
        response["pathRedacted"] = True
    return response


def _with_redaction_markers(response: dict, flags: dict) -> dict:
    if flags.get("paths"):
        response["localPathsRedacted"] = True
    if flags.get("credentials"):
        response["credentialsRedacted"] = True
    return response


def _read_cursor(value) -> int:
    if value in (None, ""):
        return 0
    if not isinstance(value, str) or not re.fullmatch(r"o:[0-9]{1,12}", value):
        raise ModelOutputError("RESULT_CURSOR_INVALID", "cursor 格式非法")
    return int(value[2:])


def _read_page(result_ref: str, target, path: str, cursor: int, limit: int, *,
               page_bytes=MAX_PAGE_BYTES, model_safe) -> dict:
    if isinstance(target, dict):
        entries = list(target.items())
        kind = "object"
    elif isinstance(target, list):
        entries = list(enumerate(target))
        kind = "array"
    else:
        if isinstance(target, str):
            # Redact the complete value before slicing: character-sized requests must
            # never reconstruct a physical path or credential across multiple pages.
            target, source_flags = model_safe(target)
            if cursor > len(target):
                raise ModelOutputError("RESULT_CURSOR_INVALID", "cursor 超出当前展示值范围")
            if cursor == len(target):
                response = {"resultRef": result_ref, "kind": "string", "count": len(target),
                            "offset": cursor, "value": "", "nextCursor": None, "truncated": False}
                return _with_redaction_markers(_with_safe_pointer(response, path), source_flags)
            start = cursor
            high = min(len(target), start + limit)
            # A string is returned as valid JSON text in code-point-safe chunks.
            while high > start:
                value = target[start:high]
                response = {"resultRef": result_ref, "kind": "string",
                            "count": len(target), "offset": start, "value": value,
                            "nextCursor": f"o:{high}" if high < len(target) else None,
                            "truncated": high < len(target)}
                response = _with_safe_pointer(response, path)
                response["value"] = value
                response = _with_redaction_markers(response, source_flags)
                if _json_size(response) <= page_bytes:
                    return response
                high -= max(1, (high - start) // 4)
            raise ModelOutputError("RESULT_PAGE_ITEM_TOO_LARGE", "字符串片段无法放入续读页")
        if cursor != 0:
            raise ModelOutputError("RESULT_CURSOR_INVALID", "标量结果不接受分页偏移")
        response = {"resultRef": result_ref, "kind": "scalar", "count": 1,
                    "value": target, "nextCursor": None, "truncated": False}
        response = _with_safe_pointer(response, path)
        safe_value, flags = model_safe(target)
        response["value"] = safe_value
        response = _with_redaction_markers(response, flags)
        safe = response
        if _json_size(safe) > page_bytes:
            raise ModelOutputError("RESULT_PAGE_ITEM_TOO_LARGE", "结果项超过续读页预算，请使用更深的 path")
        return safe

    if cursor > len(entries):
        raise ModelOutputError("RESULT_CURSOR_INVALID", "cursor 超出本地结果范围")
    end = min(len(entries), cursor + limit)
    selected = {}
    omitted = []
    index = cursor
    while index < end:
        key, item = entries[index]
        candidate = dict(selected)
        candidate[key] = item
        response = {
            "resultRef": result_ref,
            "kind": kind,
            "count": len(entries),
            "offset": cursor,
            "value": candidate if kind == "object" else list(candidate.values()),
            "omitted": omitted,
            "nextCursor": f"o:{index + 1}" if index + 1 < len(entries) else None,
            "truncated": index + 1 < len(entries),
        }
        response = _with_safe_pointer(response, path)
        safe_value, flags = model_safe(response["value"])
        safe_omitted = _safe_omitted(response["omitted"], model_safe=model_safe)
        safe_response = {**response, "value": safe_value, "omitted": safe_omitted}
        safe_response = _with_redaction_markers(safe_response, flags)
        if _json_size(safe_response) > page_bytes:
            if not selected:
                pointer = _pointer_child(path, key)
                safe_child, path_redacted = _safe_pointer(pointer)
                entry = {"path": safe_child, "itemBytes": _json_size(item), "readAtPath": True}
                if path_redacted:
                    entry.pop("path", None)
                    entry["pathRedacted"] = True
                attempted = omitted + [entry]
                attempted_response = _with_safe_pointer({
                    "resultRef": result_ref, "kind": kind, "count": len(entries),
                    "offset": cursor,
                    "value": selected if kind == "object" else list(selected.values()),
                    "omitted": _safe_omitted(attempted, model_safe=model_safe),
                    "nextCursor": f"o:{index + 1}" if index + 1 < len(entries) else None,
                    "truncated": index + 1 < len(entries) or bool(attempted),
                }, path)
                if _json_size(attempted_response) > page_bytes:
                    break
                omitted.append(entry)
                index += 1
                continue
            break
        selected = candidate
        index += 1

    # If the page only contains omitted oversize values, advance past them and make the
    # point path explicit so no data disappears silently.
    if index == cursor and index < len(entries) and not selected and not omitted:
        raise ModelOutputError("RESULT_PAGE_ITEM_TOO_LARGE", "本页无法包含续读指针，请缩小源查询或指定更深的 path")
    next_offset = index
    value = selected if kind == "object" else list(selected.values())
    response = {
        "resultRef": result_ref,
        "kind": kind,
        "count": len(entries),
        "offset": cursor,
        "value": value,
        "omitted": omitted,
        "nextCursor": f"o:{next_offset}" if next_offset < len(entries) else None,
        "truncated": next_offset < len(entries) or bool(omitted),
    }
    response = _with_safe_pointer(response, path)
    safe_value, flags = model_safe(response["value"])
    safe_omitted = _safe_omitted(response["omitted"], model_safe=model_safe)
    safe_response = {**response, "value": safe_value, "omitted": safe_omitted}
    safe_response = _with_redaction_markers(safe_response, flags)
    if _json_size(safe_response) > page_bytes:
        raise ModelOutputError("RESULT_PAGE_TOO_LARGE", "续读页超过 12 KiB，请减小 limit")
    return safe_response


def read_result(ctx, payload: dict, *, model_safe) -> dict:
    """读取本地结果的有界 JSON 页；path 使用 RFC 6901 JSON Pointer。"""
    if not isinstance(payload, dict):
        raise ModelOutputError("RESULT_INPUT_INVALID", "result.read 输入必须是对象")
    result_ref = payload.get("resultRef")
    if not isinstance(result_ref, str) or not _RESULT_REF.fullmatch(result_ref):
        raise ModelOutputError("RESULT_REF_INVALID", "resultRef 格式非法")
    env = _ctx_env(ctx)
    rulepack_version = _ctx_rulepack_version(ctx)
    binding = _binding(env, rulepack_version, "platform.result.read")
    result = _read_envelope(result_ref, binding, env, source_tool_any=True)
    path = payload.get("path", "")
    if not isinstance(path, str):
        raise ModelOutputError("RESULT_PATH_INVALID", "path 必须是 JSON Pointer 字符串")
    target = _pointer_value(result, _pointer_tokens(path))
    cursor = _read_cursor(payload.get("cursor"))
    limit = payload.get("limit", MAX_PAGE_ITEMS)
    if type(limit) is not int or not 1 <= limit <= MAX_PAGE_ITEMS:
        raise ModelOutputError("RESULT_LIMIT_INVALID", "limit 必须在 1..500")
    return _read_page(result_ref, target, path, cursor, limit,
                      page_bytes=min(MAX_PAGE_BYTES, _output_budget(env)),
                      model_safe=model_safe)


def resolve_plan_ref(ref, *, env=None, rulepack_version: str, tool_id: str) -> dict:
    """由可信执行端还原原始完整 plan；不返回模型上下文、不截断或重建计划。"""
    match = _PLAN_REF.fullmatch(ref) if isinstance(ref, str) else None
    if not match:
        raise ModelOutputError("PLAN_REF_INVALID", "planRef 格式非法")
    result_ref = "r1_" + match.group(1)
    env = dict(os.environ if env is None else env)
    binding = _binding(env, rulepack_version, tool_id)
    result = _read_envelope(result_ref, binding, env, source_tool_any=True)
    plan = result.get("plan") if isinstance(result, dict) else None
    if not isinstance(plan, dict):
        raise ModelOutputError("PLAN_REF_INVALID", "planRef 对应结果不含完整 plan")
    if plan.get("tool") != tool_id:
        raise ModelOutputError("PLAN_REF_TOOL_MISMATCH", "planRef 与当前执行工具不匹配")
    return plan
