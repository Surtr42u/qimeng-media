"""系统基础工具：read_ref（统一续读 resultRef/artifactRef）与 health.check（健康+补算+脱敏环境+可选诊断/日志）。"""
from __future__ import annotations

import re
from urllib.parse import quote

from . import artifact_ref, client as http_client, env_paths, errors, model_output, versions
from .runtime import ToolContext

DEFAULT_LOG_LIMIT = 50
MAX_LOG_LIMIT = 200
MAX_DIAGNOSTIC_BUNDLE_LIMIT = 100
_SERVER_LOG_LEVELS = ("debug", "info", "warn", "error")
_CLIENT_LOG_LEVELS = ("info", "warn", "error")
_BUNDLE_ID_RE = re.compile(r"^[A-Za-z0-9_-]{1,64}$")


def read_ref(ctx: ToolContext, payload: dict) -> dict:
    """统一分页续读 resultRef 或 artifactRef（图片 artifact 自动支持 MCP image block）。"""
    ref = payload.get("ref")
    result_ref = payload.get("resultRef")
    art_ref = payload.get("artifactRef")
    kind = str(payload.get("kind") or "auto").strip().lower()
    if kind not in ("auto", "result", "artifact"):
        raise errors.invalid_input("kind 必须是 auto / result / artifact")

    provided = [value for value in (ref, result_ref, art_ref) if value not in (None, "")]
    if len(provided) != 1:
        raise errors.invalid_input("必须且只能提供 ref、resultRef 或 artifactRef 之一")

    if art_ref or kind == "artifact" or (
        kind == "auto" and isinstance(ref, str) and ref.startswith(artifact_ref.ARTIFACT_REF_PREFIX)
    ):
        target_ref = art_ref or ref
        art_payload = {"artifactRef": target_ref}
        for key in ("offset", "limit"):
            if key in payload and payload[key] is not None:
                art_payload[key] = payload[key]
        include_img = payload.get("includeImage")
        if include_img is None:
            include_img = payload.get("includeContent")
        if include_img is not None:
            art_payload["includeContent"] = include_img
        result = artifact_ref.read_artifact(ctx, art_payload)
        if isinstance(result, dict):
            result.setdefault("refKind", "artifact")
        return result

    target_ref = result_ref or ref
    res_payload = {"resultRef": target_ref}
    for key in ("path", "cursor", "limit"):
        if key in payload and payload[key] is not None:
            res_payload[key] = payload[key]
    result = model_output.read_result(ctx, res_payload)
    if isinstance(result, dict):
        result.setdefault("refKind", "result")
    return result


def _optional_bool(payload: dict, key: str, *, default: bool = False) -> bool:
    if key not in payload or payload[key] is None:
        return default
    val = payload[key]
    if not isinstance(val, bool):
        raise errors.invalid_input(f"{key} 必须是布尔值")
    return val


def _optional_str(payload: dict, key: str, *, max_len: int) -> str | None:
    if key not in payload or payload[key] is None:
        return None
    val = payload[key]
    if not isinstance(val, str):
        raise errors.invalid_input(f"{key} 必须是字符串")
    if any(ord(ch) < 32 for ch in val):
        raise errors.invalid_input(f"{key} 不能包含控制字符")
    text = val.strip()
    if not text:
        return None
    if len(text) > max_len:
        raise errors.invalid_input(f"{key} 长度不能超过 {max_len} 字符")
    return text


def _optional_get(ctx: ToolContext, path: str, query: dict | None = None):
    """按需只读探测诊断/日志端点；老服务端返回 404/403/5xx 时优雅降级而非整次报错。"""
    try:
        return ctx.client.get(path, query) if query else ctx.client.get(path)
    except http_client.HTTPStatusError as exc:
        if exc.status in (403, 404) or 500 <= exc.status < 600:
            return {
                "available": False,
                "status": exc.status,
                "error": exc.body,
            }
        raise


def _probe_diagnostics_quiet(ctx: ToolContext) -> dict | None:
    """隐式探测 /api/v1/system/diagnostics：任意非 2xx/网络/响应异常均优雅降级，不拖垮 health.check。"""
    try:
        data = ctx.client.get("/api/v1/system/diagnostics")
    except http_client.HTTPStatusError as exc:
        return {"available": False, "status": exc.status, "error": exc.body}
    except (http_client.NetworkError, http_client.ResponseError) as exc:
        return {"available": False, "error": exc.kind}
    return data if isinstance(data, dict) else {"available": False, "error": "invalid_response"}


def _evaluate_local_ingest(env_status: list[dict], diag: dict | None) -> tuple[bool, list[str]]:
    """结合本机脱敏环境状态与服务端诊断，生成 localIngestReady 与纯脱敏中文提示（绝不含路径）。"""
    by_var = {item["envVar"]: item for item in env_status if isinstance(item, dict) and "envVar" in item}
    storages_entry = by_var.get(env_paths.ENV_AI_STORAGES) or {}
    client_configured = bool(storages_entry.get("configured"))
    client_exists = bool(storages_entry.get("exists"))
    client_ok = client_configured and client_exists

    warnings: list[str] = []
    if not client_configured:
        warnings.append(
            "本机未配置存储根（QIMENG_AI_STORAGES），无法核验本机入库源路径；请改用 mode='upload' 兜底上传。"
        )
    elif not client_exists:
        warnings.append(
            "本机 QIMENG_AI_STORAGES 配置无效或存在不可访问目录（已脱敏）；请检查本机配置或改用 mode='upload' 兜底上传。"
        )

    if isinstance(diag, dict) and diag.get("available") is not False and isinstance(diag.get("localIngestReady"), bool):
        server_ready = diag["localIngestReady"]
        if not server_ready:
            warnings.append(
                "服务端未配置本机入库读根（QIMENG_INGEST_LOCAL_ROOTS），请改用 mode='upload' 兜底上传。"
            )
        return (server_ready and client_ok), warnings

    if isinstance(diag, dict) and diag.get("available") is False:
        warnings.append(
            "未能读取服务端本机入库诊断状态（老版本服务端或无权限）；localIngestReady 暂仅反映本机 QIMENG_AI_STORAGES 状态，若 local 入库不可用请改用 mode='upload' 兜底上传。"
        )
    else:
        warnings.append(
            "服务端诊断未包含 localIngestReady 字段（可能为老版本服务端）；localIngestReady 暂仅反映本机 QIMENG_AI_STORAGES 状态，若 local 入库不可用请改用 mode='upload' 兜底上传。"
        )
    return client_ok, warnings


def _validate_bundle_id(raw: str | None) -> str | None:
    if raw is None:
        return None
    if not _BUNDLE_ID_RE.match(raw):
        raise errors.invalid_input("diagnosticBundleId 格式非法（仅允许字母/数字/_- 且长度 1..64）")
    return raw


def health_check(ctx: ToolContext, payload: dict) -> dict:
    """服务健康、本地授予权限、SHA-256 补算进度、脱敏环境/本机入库自检及可选诊断/日志/诊断包。"""
    ready = bool(payload.get("ready"))
    include_backfill = payload.get("includeBackfill", True) is not False
    include_env = payload.get("includeEnv", True) is not False
    include_diagnostics = _optional_bool(payload, "includeDiagnostics", default=False)
    include_server_logs = _optional_bool(payload, "includeServerLogs", default=False)
    include_client_logs = _optional_bool(payload, "includeClientLogs", default=False)
    include_diagnostic_bundles = _optional_bool(payload, "includeDiagnosticBundles", default=False)
    diagnostic_bundle_id = _validate_bundle_id(
        _optional_str(payload, "diagnosticBundleId", max_len=64)
    )
    trigger = _optional_str(payload, "trigger", max_len=64)

    log_limit = payload.get("logLimit")
    if log_limit is None:
        log_limit = DEFAULT_LOG_LIMIT
    elif type(log_limit) is not int or not 1 <= log_limit <= MAX_LOG_LIMIT:
        raise errors.invalid_input(f"logLimit 必须在 1..{MAX_LOG_LIMIT}")

    log_level = _optional_str(payload, "logLevel", max_len=16)
    if log_level is not None:
        log_level = log_level.lower()
        if log_level not in _SERVER_LOG_LEVELS:
            raise errors.invalid_input("logLevel 必须是 debug / info / warn / error")
        if include_client_logs and log_level not in _CLIENT_LOG_LEVELS:
            raise errors.invalid_input("client-logs 的 logLevel 仅支持 info / warn / error")

    since = _optional_str(payload, "since", max_len=64)
    q_text = _optional_str(payload, "q", max_len=128)
    since_ts = payload.get("sinceTs")
    if since_ts is not None and (type(since_ts) is not int or since_ts < 0):
        raise errors.invalid_input("sinceTs 必须是非负整数（Unix 毫秒）")
    page = _optional_str(payload, "page", max_len=128)
    device_model = _optional_str(payload, "deviceModel", max_len=64)
    category = _optional_str(payload, "category", max_len=32)

    probe_path = "/api/v1/readyz" if ready else "/api/v1/healthz"
    service = ctx.client.get(probe_path)

    hash_backfill = None
    if include_backfill:
        try:
            hash_backfill = ctx.client.get("/api/v1/system/hash-backfill")
        except http_client.HTTPStatusError as exc:
            hash_backfill = {
                "available": False,
                "status": exc.status,
                "error": exc.body,
            }

    diagnostics_data = None
    if include_diagnostics:
        diagnostics_data = _optional_get(ctx, "/api/v1/system/diagnostics")
    elif include_env:
        diagnostics_data = _probe_diagnostics_quiet(ctx)

    result: dict = {
        "probe": probe_path,
        "service": service,
        "target": ctx.target,
        "readOnlyMode": ctx.read_only_mode,
        "grantedPermissions": sorted(ctx.granted_permissions),
        "versions": {
            **versions.version_info(),
            "loadedRulepackVersion": ctx.rulepack_version or versions.RULES_VERSION,
        },
    }
    if include_backfill:
        result["hashBackfill"] = hash_backfill
    if include_env:
        env_status = env_paths.describe_env_status(ctx.env)
        result["envStatus"] = env_status
        local_ingest_ready, local_ingest_warnings = _evaluate_local_ingest(env_status, diagnostics_data)
        result["localIngestReady"] = local_ingest_ready
        result["localIngestWarnings"] = local_ingest_warnings
    if include_diagnostics:
        result["diagnostics"] = diagnostics_data
    if include_server_logs:
        server_query: dict = {"limit": log_limit}
        if log_level is not None:
            server_query["level"] = log_level
        if since is not None:
            server_query["since"] = since
        if q_text is not None:
            server_query["q"] = q_text
        result["serverLogs"] = _optional_get(ctx, "/api/v1/system/logs", server_query)
    if include_client_logs:
        client_query: dict = {"limit": log_limit}
        if log_level is not None:
            client_query["level"] = log_level
        if since_ts is not None:
            client_query["sinceTs"] = since_ts
        if page is not None:
            client_query["page"] = page
        if device_model is not None:
            client_query["deviceModel"] = device_model
        if category is not None:
            client_query["category"] = category
        result["clientLogs"] = _optional_get(ctx, "/api/v1/client-logs", client_query)
    if include_diagnostic_bundles:
        bundles_query: dict = {"limit": min(log_limit, MAX_DIAGNOSTIC_BUNDLE_LIMIT)}
        if trigger is not None:
            bundles_query["trigger"] = trigger
        if device_model is not None:
            bundles_query["deviceModel"] = device_model
        if since_ts is not None:
            bundles_query["sinceTs"] = since_ts
        result["diagnosticBundles"] = _optional_get(ctx, "/api/v1/diagnostics/bundles", bundles_query)
    if diagnostic_bundle_id is not None:
        result["diagnosticBundle"] = _optional_get(
            ctx,
            "/api/v1/diagnostics/bundles/" + quote(diagnostic_bundle_id, safe=""),
        )
    return result
