"""系统基础工具：read_ref（统一续读 resultRef/artifactRef）与 health.check（健康+补算+脱敏环境）。"""
from __future__ import annotations

from . import artifact_ref, client as http_client, env_paths, errors, model_output, versions
from .runtime import ToolContext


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


def health_check(ctx: ToolContext, payload: dict) -> dict:
    """服务健康、本地授予权限、SHA-256 补算进度与脱敏环境变量自检。"""
    ready = bool(payload.get("ready"))
    include_backfill = payload.get("includeBackfill", True) is not False
    include_env = payload.get("includeEnv", True) is not False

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
        result["envStatus"] = env_paths.describe_env_status(ctx.env)
    return result
