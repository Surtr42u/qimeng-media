"""作品研究入口：只给一张图或一段视频即可开始只读研究（research.work）。

设计（S1，2026-11-14）：
- 输入只要求 path/fileRef/artifactRef 三选一；nameHint、authorId、assetId、
  profileChanges 都不是前提，不能为了凑配方补造作者名。
- 研究阶段零业务写入：只读媒体、复用 media_primitives 的缓存抽帧/dHash，
  抽帧写工作根并发布 artifactRef；完整研究证据用 publish_json 发布。
- 输出区分候选作者、作品来源（平台稳定 ID/URL）、采用的证据与等级、排除候选
  及原因、未解决条件、下一步动作；所有候选一律 unverified/unconfirmed。
- Lens topTitles/topDomains/links、provider 检索摘要、转载页、水印、同名账号
  最高只作 weak/medium 线索，不能写成 confirmed；写入阶段仍走 author.discover
  等现有工具，本模块不新建作者、不改档案、不关联资产。
- 401/403 等鉴权错误向上抛；研究关闭、sidecar 不可用、provider 受限、超时、
  网络失败等记录为 limitations 并降级为 partial/unresolved，不伪造空结果成功。
"""
from __future__ import annotations

import os
import time
from pathlib import Path

from . import artifact_ref, client as http_client, errors
from . import media_primitives, pathguard, tools_query
from .research_work_collector import (
    MAX_CANDIDATES,
    MAX_EVIDENCE,
    MAX_EXCLUDED,
    MAX_WORK_SOURCES,
    _Collector,
    _STRENGTH_ORDER,
)
from .research_work_urls import (
    DEFAULT_FRAME_PERCENTAGES,
    DEFAULT_PROVIDER_LIMIT,
    DEFAULT_TIMEOUT_SECONDS,
    MAX_FRAME_PERCENTAGES,
    MAX_PROVIDER_LIMIT,
    MAX_TIMEOUT_SECONDS,
    _AGGREGATE_SUFFIXES,
    _BSKY_POST_RE,
    _BSKY_PROFILE_RE,
    _DANBOORU_POST_RE,
    _E621_POST_RE,
    _FANBOX_POST_RE,
    _IMAGE_MIMES,
    _IWARA_PROFILE_RE,
    _IWARA_VIDEO_RE,
    _PATREON_PROFILE_RE,
    _PATREON_USER_RE,
    _PIXIV_USER_RE,
    _PIXIV_WORK_RE,
    _SENSITIVE_QUERY_KEYS,
    _X_PROFILE_RE,
    _X_STATUS_RE,
    _clean_text,
    _frame_percentages,
    _host,
    _is_aggregate,
    _media_type,
    _mime_for,
    _name_hint,
    _parse_platform_url,
    _platform_from_host,
    _profile_url,
    _provider_limit,
    _resolve_media,
    _safe_url,
    _timeout_seconds,
)
from .runtime import ToolContext

TOOL_ID = "research.work"
MAX_LIMITATIONS = 20
MAX_UNRESOLVED = 20
MAX_NEXT_ACTIONS = 20
PROVIDER_NAME = "bing"
PROVIDER_OPERATION = "search"

_LENS_STATUS_CODES = {
    "blocked": "LENS_BLOCKED",
    "timeout": "LENS_TIMEOUT",
    "upload_rejected": "LENS_UPLOAD_REJECTED",
    "sidecar_unavailable": "LENS_UNAVAILABLE",
}


# 输入解析、URL/平台解析与媒体源解析已拆分至 research_work_urls.py（上方 re-export）。


def _remaining(deadline: float) -> float:
    return max(0.0, deadline - time.monotonic())


def _add_limitation(limitations: list[dict], code: str, message: str,
                    stage: str) -> None:
    for item in limitations:
        if item["code"] == code and item["stage"] == stage:
            return
    if len(limitations) >= MAX_LIMITATIONS:
        if not any(item["code"] == "LIMITATIONS_TRUNCATED" for item in limitations):
            limitations[-1] = {
                "code": "LIMITATIONS_TRUNCATED", "stage": "output",
                "message": "限制项超过输出上限，只保留前若干条",
            }
        return
    limitations.append({"code": code, "message": message, "stage": stage})


def _error_code(body) -> str:
    if not isinstance(body, dict):
        return ""
    error = body.get("error")
    if isinstance(error, dict):
        code = error.get("code")
    elif isinstance(error, str):
        code = error
    else:
        code = None
    if not isinstance(code, str) or not code:
        code = body.get("code")
    if not isinstance(code, str):
        return ""
    return code[:64]


# --------------------------------------------------------------------------- #
# 研究上下文 / Lens / provider
# --------------------------------------------------------------------------- #

def _context_summary(data: dict) -> dict:
    sidecar = data.get("sidecar") if isinstance(data.get("sidecar"), dict) else {}
    providers = []
    raw_providers = data.get("providers")
    if isinstance(raw_providers, list):
        for item in raw_providers[:20]:
            if not isinstance(item, dict):
                continue
            operations = []
            raw_operations = item.get("operations")
            if isinstance(raw_operations, list):
                operations = [_clean_text(op, 64) for op in raw_operations[:12]
                              if isinstance(op, str)]
            providers.append({
                "name": _clean_text(item.get("name"), 64),
                "enabled": item.get("enabled") is True,
                "operations": operations,
            })
    limits = {}
    raw_limits = data.get("limits")
    if isinstance(raw_limits, dict):
        for key in ("lensPerHour", "lensPerDay"):
            value = raw_limits.get(key)
            if isinstance(value, int) and not isinstance(value, bool):
                limits[key] = value
    return {
        "status": "ok",
        "enabled": data.get("enabled") is True,
        "sidecar": {
            "configured": sidecar.get("configured") is True,
            "available": sidecar.get("available") is True,
        },
        "providers": providers,
        "limits": limits,
    }


def _unavailable_context() -> dict:
    return {
        "status": "unavailable",
        "enabled": None,
        "sidecar": {"configured": False, "available": False},
        "providers": [],
        "limits": {},
    }


def _fetch_context(ctx: ToolContext, limitations: list[dict],
                   deadline: float) -> dict:
    if ctx.client is None:
        _add_limitation(limitations, "RESEARCH_CONTEXT_UNAVAILABLE",
                        "缺少 API 客户端，未读取研究上下文", "context")
        return _unavailable_context()
    if _remaining(deadline) <= 0:
        _add_limitation(limitations, "RESEARCH_TIMEOUT_BUDGET",
                        "研究时间预算已用尽，未读取研究上下文", "context")
        return _unavailable_context()
    try:
        data = ctx.client.get("/api/v1/research/context")
    except http_client.HTTPStatusError as exc:
        if exc.status in (401, 403):
            raise
        code = _error_code(exc.body)
        if exc.status == 503 and code == "RESEARCH_DISABLED":
            _add_limitation(limitations, "RESEARCH_DISABLED",
                            "研究网关已关闭（research.enabled=false），未执行 Lens/provider 查询",
                            "context")
        else:
            _add_limitation(limitations, "RESEARCH_CONTEXT_UNAVAILABLE",
                            "研究上下文读取失败（HTTP " + str(exc.status) + "）",
                            "context")
        return _unavailable_context()
    except http_client.NetworkError:
        _add_limitation(limitations, "RESEARCH_CONTEXT_NETWORK",
                        "研究上下文网络请求失败，未执行 Lens/provider 查询", "context")
        return _unavailable_context()
    except http_client.ResponseError:
        _add_limitation(limitations, "RESEARCH_CONTEXT_INVALID_RESPONSE",
                        "研究上下文响应不可解析，未执行 Lens/provider 查询", "context")
        return _unavailable_context()
    if not isinstance(data, dict) or not isinstance(data.get("enabled"), bool):
        _add_limitation(limitations, "RESEARCH_CONTEXT_INVALID",
                        "研究上下文缺少布尔 enabled 字段，按不可用处理", "context")
        return _unavailable_context()
    summary = _context_summary(data)
    if summary["enabled"] is not True:
        _add_limitation(limitations, "RESEARCH_DISABLED",
                        "研究网关已关闭（research.enabled=false），未执行 Lens/provider 查询",
                        "context")
    return summary


def _provider_entry(research: dict, name: str) -> dict | None:
    for item in research.get("providers") or []:
        if isinstance(item, dict) and item.get("name") == name:
            return item
    return None


def _provider_items(data: dict) -> list[dict]:
    raw = data.get("items")
    if not isinstance(raw, list):
        return []
    return [item for item in raw[:20] if isinstance(item, dict)]


def _query_provider(ctx: ToolContext, name_hint: str, limit: int,
                    research: dict, limitations: list[dict],
                    queries: list[dict], deadline: float) -> list[dict]:
    if not name_hint:
        return []
    if research.get("enabled") is not True:
        return []
    provider = _provider_entry(research, PROVIDER_NAME)
    if provider is None or provider.get("enabled") is not True \
            or PROVIDER_OPERATION not in (provider.get("operations") or []):
        _add_limitation(limitations, "PROVIDER_NOT_AVAILABLE",
                        "文字线索 provider 未启用或不在矩阵内，未执行检索", "provider")
        return []
    remaining = _remaining(deadline)
    if remaining <= 0:
        _add_limitation(limitations, "RESEARCH_TIMEOUT_BUDGET",
                        "研究时间预算已用尽，未执行文字线索检索", "provider")
        return []
    body = {"operation": PROVIDER_OPERATION, "target": name_hint,
            "options": {"limit": limit}}
    try:
        data = ctx.client.post(
            "/api/v1/research/providers/" + PROVIDER_NAME + "/query",
            json_body=body,
            timeout=min(remaining, http_client.REQUEST_TIMEOUT_SECONDS),
        )
    except http_client.HTTPStatusError as exc:
        if exc.status in (401, 403):
            raise
        code = _error_code(exc.body)
        if exc.status == 503 and code == "RESEARCH_DISABLED":
            _add_limitation(limitations, "RESEARCH_DISABLED",
                            "研究网关已关闭，未完成文字线索检索", "provider")
        elif exc.status == 429 or code == "RATE_LIMITED":
            _add_limitation(limitations, "PROVIDER_RATE_LIMITED",
                            "文字线索 provider 达到限速预算，未完成检索", "provider")
        elif exc.status == 504:
            _add_limitation(limitations, "PROVIDER_TIMEOUT",
                            "文字线索 provider 查询超时，未完成检索", "provider")
        elif exc.status == 404:
            _add_limitation(limitations, "PROVIDER_NOT_AVAILABLE",
                            "文字线索 provider 端点不可用（HTTP 404）", "provider")
        else:
            _add_limitation(limitations, "PROVIDER_UNAVAILABLE",
                            "文字线索 provider 查询失败（HTTP " + str(exc.status) + "）",
                            "provider")
        queries.append({"provider": PROVIDER_NAME, "operation": PROVIDER_OPERATION,
                        "status": "http_error", "itemCount": 0,
                        "errorCode": code or ("HTTP_" + str(exc.status))})
        return []
    except http_client.NetworkError:
        _add_limitation(limitations, "PROVIDER_NETWORK",
                        "文字线索 provider 网络请求失败，未完成检索", "provider")
        queries.append({"provider": PROVIDER_NAME, "operation": PROVIDER_OPERATION,
                        "status": "network_error", "itemCount": 0,
                        "errorCode": "NETWORK_ERROR"})
        return []
    except http_client.ResponseError:
        _add_limitation(limitations, "PROVIDER_INVALID_RESPONSE",
                        "文字线索 provider 响应不可解析，未完成检索", "provider")
        queries.append({"provider": PROVIDER_NAME, "operation": PROVIDER_OPERATION,
                        "status": "invalid_response", "itemCount": 0,
                        "errorCode": "INVALID_RESPONSE"})
        return []
    if not isinstance(data, dict) or not isinstance(data.get("status"), str):
        _add_limitation(limitations, "PROVIDER_INVALID_RESPONSE",
                        "文字线索 provider 响应结构不符，未采用任何条目", "provider")
        queries.append({"provider": PROVIDER_NAME, "operation": PROVIDER_OPERATION,
                        "status": "invalid_response", "itemCount": 0,
                        "errorCode": "INVALID_RESPONSE"})
        return []
    status = data["status"]
    items = _provider_items(data) if status == "ok" else []
    queries.append({"provider": PROVIDER_NAME, "operation": PROVIDER_OPERATION,
                    "status": _clean_text(status, 64), "itemCount": len(items),
                    "errorCode": _error_code(data.get("error"))})
    if status == "ok":
        return items
    if status == "not_found":
        return []
    if status == "blocked":
        _add_limitation(limitations, "PROVIDER_BLOCKED",
                        "文字线索 provider 被平台拒绝或需要登录，未取得条目", "provider")
    elif status == "rate_limited":
        _add_limitation(limitations, "PROVIDER_RATE_LIMITED",
                        "文字线索 provider 达到限速预算，未取得条目", "provider")
    elif status == "provider_unavailable":
        _add_limitation(limitations, "PROVIDER_UNAVAILABLE",
                        "文字线索 provider 上游不可用，未取得条目", "provider")
    else:
        _add_limitation(limitations, "PROVIDER_UNEXPECTED_STATUS",
                        "文字线索 provider 返回未知状态：" + _clean_text(status, 64),
                        "provider")
    return []


def _query_lens(ctx: ToolContext, lens_path: Path | None, research: dict,
                limitations: list[dict], deadline: float) -> dict | None:
    if research.get("enabled") is not True:
        return None
    sidecar = research.get("sidecar") or {}
    if sidecar.get("available") is not True:
        _add_limitation(limitations, "LENS_UNAVAILABLE",
                        "Lens sidecar 未配置或不可达，未执行视觉反查", "lens")
        return None
    if lens_path is None:
        _add_limitation(limitations, "LENS_NO_INPUT",
                        "没有可用于 Lens 的图片或视频帧", "lens")
        return None
    remaining = _remaining(deadline)
    if remaining <= 0:
        _add_limitation(limitations, "RESEARCH_TIMEOUT_BUDGET",
                        "研究时间预算已用尽，未执行视觉反查", "lens")
        return None
    try:
        body, content_type = tools_query.lens_multipart(str(lens_path))
    except errors.ToolError as exc:
        _add_limitation(limitations, "LENS_INPUT_REJECTED",
                        "Lens 输入预检未通过（" + exc.code + "），未执行视觉反查",
                        "lens")
        return None
    try:
        data = ctx.client.post(
            "/api/v1/research/lens",
            data=body,
            content_type=content_type,
            timeout=min(remaining, http_client.LENS_TIMEOUT_SECONDS),
        )
    except http_client.HTTPStatusError as exc:
        if exc.status in (401, 403):
            raise
        code = _error_code(exc.body)
        if exc.status == 503 and code == "RESEARCH_SIDECAR_DISABLED":
            _add_limitation(limitations, "LENS_UNAVAILABLE",
                            "研究网关关闭或 Lens sidecar 未配置，未执行视觉反查",
                            "lens")
        elif exc.status == 503:
            _add_limitation(limitations, "LENS_UNAVAILABLE",
                            "Lens sidecar 不可达，未完成视觉反查", "lens")
        elif exc.status == 504:
            _add_limitation(limitations, "LENS_TIMEOUT",
                            "Lens 网关等待超时，未完成视觉反查", "lens")
        elif exc.status == 429 or code == "RATE_LIMITED":
            _add_limitation(limitations, "LENS_RATE_LIMITED",
                            "Lens 预算或 sidecar 并发已满，未完成视觉反查", "lens")
        elif exc.status == 502:
            _add_limitation(limitations, "LENS_UPSTREAM_ERROR",
                            "Lens sidecar 返回异常响应，未完成视觉反查", "lens")
        else:
            _add_limitation(limitations, "LENS_UNAVAILABLE",
                            "Lens 请求失败（HTTP " + str(exc.status) + "）", "lens")
        return None
    except http_client.NetworkError:
        _add_limitation(limitations, "LENS_NETWORK",
                        "Lens 网络请求失败，未完成视觉反查", "lens")
        return None
    except http_client.ResponseError:
        _add_limitation(limitations, "LENS_INVALID_RESPONSE",
                        "Lens 响应不可解析，未完成视觉反查", "lens")
        return None
    if not isinstance(data, dict) or not isinstance(data.get("status"), str):
        _add_limitation(limitations, "LENS_INVALID_RESPONSE",
                        "Lens 响应结构不符，未采用任何条目", "lens")
        return None
    status = data["status"]
    if status != "ok":
        _add_limitation(limitations, _LENS_STATUS_CODES.get(status, "LENS_UNKNOWN_STATUS"),
                        "Lens 未完成识别（status=" + _clean_text(status, 64) + "），不当作成功",
                        "lens")
        return data
    links = data.get("links")
    if not isinstance(links, list) or not links:
        _add_limitation(limitations, "LENS_LINKS_EMPTY",
                        "Lens 返回 ok 但没有稳定外链；标题/域名只作弱线索，不当作识别成功",
                        "lens")
    return data


def _lens_summary(data: dict | None) -> dict:
    if not isinstance(data, dict):
        return {"attempted": False}
    links = data.get("links") if isinstance(data.get("links"), list) else []
    cites = data.get("cites") if isinstance(data.get("cites"), list) else []
    titles = data.get("topTitles") if isinstance(data.get("topTitles"), list) else []
    domains = data.get("topDomains") if isinstance(data.get("topDomains"), list) else []
    result_url = _safe_url(data.get("resultUrl"))
    return {
        "attempted": True,
        "status": _clean_text(data.get("status"), 64),
        "frameSha256": _clean_text(data.get("frameSha256"), 64),
        "topTitleCount": len(titles),
        "topDomainCount": len(domains),
        "citeCount": len(cites),
        "linkCount": len(links),
        "elapsedMs": data.get("elapsedMs") if isinstance(data.get("elapsedMs"), int) else None,
        "resultUrl": result_url,
    }


def _lens_usable(data: dict | None) -> bool:
    """只有 status=ok 且至少一条外链时才把 Lens 正文/链接当线索使用。"""
    if not isinstance(data, dict) or data.get("status") != "ok":
        return False
    links = data.get("links")
    return isinstance(links, list) and bool(links)


# 候选/作品来源/证据汇总器 _Collector 已拆分至 research_work_collector.py（上方 re-export）。


# --------------------------------------------------------------------------- #
# 本地媒体与证据发布
# --------------------------------------------------------------------------- #

def _local_frames(ctx: ToolContext, path: Path, media_type: str,
                  percentages: tuple[int, ...], frame_dir: Path,
                  limitations: list[dict], media_failed: bool) -> tuple[list[dict], bool]:
    """返回 (帧元数据, 媒体是否失败)；帧内路径只用于发布，不进入结果。"""
    frames: list[dict] = []
    if media_type not in ("video", "animated_image"):
        return frames, media_failed
    ffmpeg = media_primitives.find_ffmpeg(ctx.env)
    if not ffmpeg:
        _add_limitation(limitations, "FFMPEG_MISSING",
                        "缺少 ffmpeg，无法抽帧或计算 dHash；未返回伪造帧", "frames")
        return frames, media_failed
    try:
        record = media_primitives.extract_frames(
            path, frame_dir, percentages=percentages, kind="video",
            env=ctx.env, cache=True)
    except errors.ToolError:
        raise
    except (OSError, ValueError):
        _add_limitation(limitations, "FRAME_EXTRACTION_FAILED",
                        "抽帧过程失败；未把空帧当作识别结果", "frames")
        return frames, True
    status = record.get("status") if isinstance(record, dict) else ""
    if status == "unavailable":
        _add_limitation(limitations, "FRAME_EXTRACTION_UNAVAILABLE",
                        "抽帧依赖不可用；未返回伪造帧", "frames")
        return frames, media_failed
    raw_frames = record.get("frames") if isinstance(record, dict) else None
    if not isinstance(raw_frames, list) or not raw_frames:
        _add_limitation(limitations, "FRAME_EXTRACTION_EMPTY",
                        "没有取得可用采样帧；未把空结果当作已识别", "frames")
        return frames, media_failed or status == "error"
    root = pathguard.work_root(ctx.env).resolve()
    for item in raw_frames[:MAX_FRAME_PERCENTAGES + 2]:
        if not isinstance(item, dict):
            continue
        raw_path = item.get("path")
        if not isinstance(raw_path, str):
            continue
        try:
            frame_path = Path(raw_path).resolve(strict=True)
            frame_path.relative_to(root)
        except (OSError, ValueError):
            _add_limitation(limitations, "FRAME_PATH_UNSAFE",
                            "抽帧产物不在研究工作根内，已跳过", "frames")
            continue
        if pathguard.is_linkish(frame_path) or not frame_path.is_file():
            _add_limitation(limitations, "FRAME_PATH_UNSAFE",
                            "抽帧产物不是普通文件，已跳过", "frames")
            continue
        percent = item.get("percentage")
        if not isinstance(percent, int) or isinstance(percent, bool):
            percent = None
        index = len(frames) + 1
        frames.append({
            "index": index,
            "percent": percent,
            "seekMs": item.get("seekMs") if isinstance(item.get("seekMs"), int) else None,
            "label": "抽帧 " + (str(percent) + "%" if percent is not None else ""),
            "mime": _mime_for(frame_path),
            "bytes": item.get("bytes") if isinstance(item.get("bytes"), int) else None,
            "sha256": _clean_text(item.get("sha256"), 64),
            "_path": frame_path,
        })
    if not frames:
        _add_limitation(limitations, "FRAME_EXTRACTION_EMPTY",
                        "采样帧均不可用；未把空结果当作已识别", "frames")
        return frames, media_failed or status == "error"
    return frames, media_failed


def _publish_artifacts(ctx: ToolContext, frames: list[dict],
                       evidence_payload: dict) -> tuple[list[dict], list[dict], str, dict]:
    refs: list[dict] = []
    frame_refs: list[dict] = []
    evidence_ref = ""
    status = "available"
    code = ""
    message = ""
    problems: list[dict] = []
    rulepack_version = getattr(ctx, "rulepack_version", "")
    for frame in frames:
        try:
            meta = artifact_ref.publish_file(
                frame["_path"], env=ctx.env, tool_id=TOOL_ID,
                rulepack_version=rulepack_version, kind="frame",
                label=frame["label"], mime=frame["mime"],
                source_step="research.work.frames")
        except errors.ToolError as exc:
            if exc.code == "ARTIFACT_CONTEXT_INVALID":
                status = "unavailable"
                code = code or exc.code
                message = message or exc.message
                break
            status = "partial" if refs else "unavailable"
            code = code or exc.code
            message = message or exc.message
            if len(problems) < 10:
                problems.append({"label": frame["label"], "code": exc.code,
                                 "message": exc.message})
            continue
        refs.append({
            "usage": "frame", "kind": meta["kind"], "label": meta["label"],
            "artifactRef": meta["artifactRef"], "mime": meta["mime"],
            "bytes": meta["bytes"], "sha256": meta["sha256"],
            "sourceStep": meta["sourceStep"],
        })
        frame_refs.append({
            "index": frame["index"], "percent": frame["percent"],
            "crop": "full", "artifactRef": meta["artifactRef"],
            "label": meta["label"], "mime": meta["mime"],
            "bytes": meta["bytes"], "sha256": meta["sha256"],
        })
    if status != "unavailable":
        stored_payload = dict(evidence_payload)
        # 证据 JSON 自包含已发布的帧引用，便于只拿到 evidenceRef 时继续接续。
        stored_payload["frameRefs"] = frame_refs
        stored_payload["artifactRefs"] = refs
        try:
            meta = artifact_ref.publish_json(
                stored_payload, env=ctx.env, tool_id=TOOL_ID,
                rulepack_version=rulepack_version, kind="research-evidence",
                label="作品研究证据", source_step="research.work.evidence")
        except errors.ToolError as exc:
            status = "partial" if refs else "unavailable"
            code = code or exc.code
            message = message or exc.message
            if len(problems) < 10:
                problems.append({"label": "作品研究证据", "code": exc.code,
                                 "message": exc.message})
        else:
            evidence_ref = meta["artifactRef"]
            refs.append({
                "usage": "evidence", "kind": meta["kind"], "label": meta["label"],
                "artifactRef": meta["artifactRef"], "mime": meta["mime"],
                "bytes": meta["bytes"], "sha256": meta["sha256"],
                "sourceStep": meta["sourceStep"],
            })
    if not refs and status == "available":
        status = "unavailable"
        code = code or "ARTIFACT_NOT_FOUND"
        message = message or "本次研究没有可发布的产物"
    result = {
        "status": status, "code": code, "message": message,
        "evidenceRef": evidence_ref,
    }
    if problems:
        result["errors"] = problems[:10]
    return refs, frame_refs, evidence_ref, result


def _public_frames(frames: list[dict]) -> list[dict]:
    return [{key: value for key, value in frame.items() if key != "_path"}
            for frame in frames]


def _unresolved_items(*, research: dict, name_hint: str, lens: dict | None,
                      queries: list[dict], media_type: str,
                      work_sources: list[dict], candidates: list[dict],
                      frames: list[dict], limitations: list[dict]) -> list[str]:
    items = ["未取得原帖/作品页与作者主页互证，所有候选均未确认"]
    if not name_hint:
        items.append("未提供 nameHint，未执行文字反查（nameHint 不是开始研究的前提）")
    if research.get("status") == "unavailable":
        items.append("研究上下文不可用，Lens/provider 状态与预算未知")
    elif research.get("enabled") is not True:
        items.append("研究网关关闭，未执行 Lens/provider 查询")
    else:
        sidecar = research.get("sidecar") or {}
        if sidecar.get("available") is not True:
            items.append("Lens sidecar 不可用，未完成视觉反查")
    if isinstance(lens, dict) and lens.get("status") not in (None, "", "ok"):
        items.append("Lens 未完成识别：status=" + _clean_text(lens.get("status"), 64))
    elif isinstance(lens, dict) and lens.get("status") == "ok" \
            and not lens.get("linkCount"):
        items.append("Lens 未返回稳定原帖/作品链接")
    for query in queries:
        if query.get("status") in ("blocked", "rate_limited", "provider_unavailable",
                                   "http_error", "network_error", "invalid_response"):
            items.append("文字线索 provider 受限或失败：status="
                         + _clean_text(query.get("status"), 64))
            break
    if media_type in ("image", "animated_image") \
            and not any(item.get("stableId") for item in work_sources):
        items.append("图片未解析出平台稳定作品 ID/URL")
    if media_type in ("video", "animated_image") and not frames:
        items.append("视频未取得可用采样帧")
    if work_sources and not candidates:
        items.append("作品来源未关联到可核对的作者主页")
    if candidates and not any(item.get("stableId") or item.get("handle")
                              for item in candidates):
        items.append("候选只有名称/标题线索，缺少稳定账号或主页 URL")
    if limitations:
        codes = [item["code"] for item in limitations]
        if "RESULT_TRUNCATED" in codes or "LIMITATIONS_TRUNCATED" in codes:
            items.append("本次证据/候选超过输出上限，只保留前若干条")
    unique: list[str] = []
    for item in items[:MAX_UNRESOLVED]:
        if item not in unique:
            unique.append(item)
    return unique


def _next_actions(*, research: dict, name_hint: str, candidates: list[dict],
                  work_sources: list[dict], limitations: list[dict],
                  evidence_ref: str) -> list[str]:
    actions = [
        "可用外部 AI 自己的公开搜索核对候选；项目 provider 受限不是唯一入口",
        "核对候选作者主页与原帖/作品页是否互链，排除同名账号、转载页与水印误导",
        "确认作者前保持 candidate/unconfirmed，不把检索摘要或 Lens 页面当已确认作者",
    ]
    if any(item.get("url") for item in work_sources):
        actions.append("打开作品来源 URL 核对原帖/官方作品页、平台稳定 ID 与发布时间")
    elif work_sources:
        actions.append("当前只有标题/域名线索；继续公开检索补作品 ID/原帖 URL 后再核作者")
    if candidates:
        actions.append("逐个核对候选主页的稳定账号 ID、简介与作品列表；不同平台 ID 不合并")
    if not name_hint:
        actions.append("可选补充 nameHint 后重新运行 research.work 获取文字线索")
    if limitations:
        actions.append("按 limitations 区分研究关闭、provider 受限、网络失败与缺依赖，"
                       "不要用空结果冒充识别成功")
    if evidence_ref:
        actions.append("用 platform.artifact.read 按 offset/limit 读取 evidenceRef，"
                       "分页查看完整研究证据")
    else:
        actions.append("本次 evidenceRef 不可用；按 artifactRefStatus/limitations 排查后重试")
    actions.append("确认候选作者后，仍以用户确认的 nameHint/profileChanges 调用 "
                   "author.discover 完成查重、建档与关联；写入不在本工具内")
    return actions[:MAX_NEXT_ACTIONS]


# --------------------------------------------------------------------------- #
# 主入口
# --------------------------------------------------------------------------- #

def research_work(ctx: ToolContext, payload: dict) -> dict:
    """research.work：单图/视频只读研究，输出候选、证据、排除与未解决条件。"""
    if not isinstance(payload, dict):
        raise errors.invalid_input("research.work 输入必须是对象")
    try:
        path, source_kind = _resolve_media(ctx, payload)
        media_type = _media_type(path)
        name_hint = _name_hint(payload)
        percentages = _frame_percentages(payload)
        provider_limit = _provider_limit(payload)
        timeout_seconds = _timeout_seconds(payload)
    except errors.ToolError as exc:
        # 输入解析/类型/参数校验都发生在抽帧和产物发布之前：不得记为可能已写入。
        exc.mutation_rejected = True
        raise
    deadline = time.monotonic() + timeout_seconds

    limitations: list[dict] = []
    queries: list[dict] = []
    research = _fetch_context(ctx, limitations, deadline)
    research_enabled = research.get("enabled") is True

    ffprobe = media_primitives.find_ffprobe(ctx.env)
    probe = media_primitives.probe_media(path, ffprobe or None, env=ctx.env)
    if not isinstance(probe, dict):
        probe = {}
    if not ffprobe:
        _add_limitation(limitations, "FFPROBE_MISSING",
                        "缺少 ffprobe，未取得媒体时长/分辨率", "media")
    elif not probe:
        _add_limitation(limitations, "MEDIA_METADATA_UNAVAILABLE",
                        "媒体元数据不可读（仍继续尝试抽帧/识图，不伪造成已识别）", "media")

    perceptual = media_primitives.perceptual_record(
        path, "video" if media_type in ("video", "animated_image") else "image",
        env=ctx.env)
    if not isinstance(perceptual, dict):
        perceptual = {"status": "error", "frames": []}
    if perceptual.get("status") != "ok":
        _add_limitation(limitations, "PERCEPTUAL_UNAVAILABLE",
                        "dHash 不可用或失败，未返回伪造哈希", "media")

    run_id = time.strftime("%Y%m%dT%H%M%SZ", time.gmtime()) + "-" + os.urandom(4).hex()
    work_root = pathguard.ensure_directory(
        pathguard.work_root(ctx.env) / "research-work" / run_id)
    frame_dir = pathguard.ensure_directory(work_root / "frames")

    media_failed = False
    frames, media_failed = _local_frames(
        ctx, path, media_type, percentages, frame_dir, limitations, media_failed)

    lens_input: Path | None = None
    if media_type == "image":
        if path.suffix.lower() in http_client.LENS_CONTENT_TYPES:
            lens_input = path
        else:
            _add_limitation(limitations, "LENS_INPUT_UNSUPPORTED",
                            "图片扩展名不在 Lens 支持的 JPEG/PNG/WebP 内，未执行视觉反查",
                            "lens")
    elif frames:
        lens_input = frames[0]["_path"]
    elif path.suffix.lower() in http_client.LENS_CONTENT_TYPES:
        lens_input = path

    lens_data = _query_lens(ctx, lens_input, research, limitations, deadline) \
        if research_enabled else None
    lens_summary = _lens_summary(lens_data)
    provider_items = _query_provider(
        ctx, name_hint, provider_limit, research, limitations, queries, deadline)

    collector = _Collector()
    if _lens_usable(lens_data):
        collector.add_lens(lens_data)
    if provider_items:
        collector.add_provider_items(provider_items, PROVIDER_NAME)
    if collector.truncated:
        _add_limitation(limitations, "RESULT_TRUNCATED",
                        "候选/证据超过单次输出上限，只保留前若干条", "output")

    evidence_count = len(collector.evidence)
    if media_failed and evidence_count == 0:
        status = "failed"
    elif limitations:
        status = "partial" if evidence_count else "unresolved"
    else:
        status = "ok" if evidence_count else "unresolved"

    if status == "failed":
        summary = "媒体探测/抽帧失败，作品研究未完成；未返回伪造识别结果"
    elif status == "ok":
        summary = "作品研究流程完成；候选均未确认，确认后才可进入写入阶段"
    elif status == "partial":
        summary = "作品研究部分完成；存在受限步骤或缺失证据，候选均未确认"
    else:
        summary = "作品研究未取得可复核线索（unresolved），候选/证据不足以确认作者"

    public_frames = _public_frames(frames)
    media = {
        "mediaType": media_type,
        "label": "媒体 1",
        "sourceKind": source_kind,
        "bytes": path.stat().st_size,
        "mime": _mime_for(path),
        "dimensions": probe.get("dimensions") if isinstance(probe.get("dimensions"), dict) else None,
        "durationMs": probe.get("durationMs") if isinstance(probe.get("durationMs"), int) else None,
        "perceptual": {
            "status": _clean_text(perceptual.get("status"), 64),
            "hashKind": _clean_text(perceptual.get("hashKind"), 32),
            "frameCount": len(perceptual.get("frames") or [])
            if isinstance(perceptual.get("frames"), list) else 0,
        },
    }

    unresolved = _unresolved_items(
        research=research, name_hint=name_hint, lens=lens_summary,
        queries=queries, media_type=media_type,
        work_sources=collector.work_sources, candidates=collector.candidates,
        frames=public_frames, limitations=limitations)

    evidence_payload = {
        "schemaVersion": 1,
        "tool": TOOL_ID,
        "status": status,
        "summary": summary,
        "media": media,
        "research": research,
        "lens": lens_summary,
        "frames": public_frames,
        "candidates": collector.candidates,
        "workSources": collector.work_sources,
        "evidence": collector.evidence,
        "excluded": collector.excluded,
        "unresolved": unresolved,
        "limitations": limitations,
        "queries": queries,
        "businessWrites": 0,
        "writePhase": "not_started",
        "confirmed": False,
        "truncated": collector.truncated,
    }
    artifact_refs, frame_refs, evidence_ref, artifact_status = _publish_artifacts(
        ctx, frames, evidence_payload)
    next_actions = _next_actions(
        research=research, name_hint=name_hint, candidates=collector.candidates,
        work_sources=collector.work_sources, limitations=limitations,
        evidence_ref=evidence_ref)

    return {
        "status": status,
        "summary": summary,
        "media": media,
        "research": research,
        "lens": lens_summary,
        "frames": public_frames,
        "frameRefs": frame_refs,
        "candidates": collector.candidates,
        "workSources": collector.work_sources,
        "evidence": collector.evidence,
        "excluded": collector.excluded,
        "unresolved": unresolved,
        "nextActions": next_actions,
        "limitations": limitations,
        "queries": queries,
        "artifactRefs": artifact_refs,
        "artifactRefStatus": artifact_status,
        "evidenceRef": evidence_ref,
        "businessWrites": 0,
        "writePhase": "not_started",
        "confirmed": False,
        "truncated": collector.truncated,
    }
