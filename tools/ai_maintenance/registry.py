"""Phase 5 高内聚 MCP/CLI 工具注册表（≤19 个核心工具，两层漏斗 + 一步直执行）。

设计（ADR-0056 + Phase 5 D-02 / D-18）：
- 彻底移除已退役的 7 个 maintenance.* 工具与 maintenance.execute 权限；
- 56 个旧工具收口为 19 个高内聚工具（含 twitter.archive 占位），tools/list 严控 ≤4.2k tokens；
- 普通写改为单工具一步直执行 + 可选 dryRun=true；高危写（移回收站/合并重复/合并作者）
  由 handler 强制 confirm=true 并在未确认时返回预览 + CONFIRM_REQUIRED；
- 多动作工具通过 action_policies 精确区分只读与写入权限/网络依赖，避免只读模式误拦读动作。
"""
from __future__ import annotations

import importlib
import importlib.util
import os
import shutil
import threading
from dataclasses import dataclass, field, replace
from pathlib import Path

from . import client as http_client
from . import errors, openapi, versions

_HANDLER_CACHE: dict[str, object] = {}
_HANDLER_LOCK = threading.Lock()

TOOL_CONTRACT_VERSION = versions.TOOL_CONTRACT_VERSION
DEFAULT_TIMEOUT_SECONDS = 30.0
LENS_TOOL_TIMEOUT_SECONDS = 150.0

PERMISSIONS: dict[str, str] = {
    "read": "只读查询：不写业务数据，无需确认。",
    "research": "研究辅助：服务端研究网关或本机研究脚本，只产证据，不写业务数据。",
    "author.profile.write": "作者写入：新建常规作者、更新档案/来源区或离线头像缓存（支持 dryRun）。",
    "author.cleanup": "作者清理：常规作者改名（支持 dryRun）与原子合并（不可撤销，需 confirm=true）。",
    "asset.write": "资产写入：更新标签/显式出处角色/常规作者（支持 dryRun）与同指纹重复合并（需 confirm=true）。",
    "asset.upload": "媒体入库：批量本机直接入库或 HTTP 上传（支持 dryRun）。",
    "library.write": "媒体库写入：更新库级 allowedMediaTypes 白名单或触发库扫描。",
    "asset.delete": "移入回收站：删除资产一律先移回收站（需 confirm=true），不提供永久删除。",
    "trash.restore": "回收站恢复：从回收站恢复条目。",
    "media.organize": "媒体整理：批量移动/改名/缺号顺延补位与外挂字幕随迁（支持 dryRun）。",
    "local.files.write": "授权工作根内的本地文件写入（推特归档暂存等）：不直接修改已入库媒体。",
    "admin.maintenance": "管理员维护：数据库恢复等默认不向 AI 开放的高权能力。",
}

DOMAINS: tuple[dict, ...] = (
    {"id": "system", "label": "系统与导游", "summary": "场景导游、大结果/图片续读、服务健康与脱敏环境自检"},
    {"id": "media", "label": "媒体与整理", "summary": "媒体库管理、资产查询/详情/更新/入库/整理/缺号/回收站/去重与本地文件浏览"},
    {"id": "author", "label": "作者与头像", "summary": "常规与 COS 作者查询、建档/档案/来源/改名/合并与离线头像缓存写入"},
    {"id": "research", "label": "识图与研究", "summary": "单作品研究流水线与服务端/本地研究辅助工具"},
)

CONTRACT_AVAILABILITY = {
    "supported": "compatible",
    "unavailable": "unavailable",
    "incompatible": "incompatible",
    "not_checked": "not_checked",
}
RUNTIME_READY = "ready"
RUNTIME_UNCONFIGURED = "unconfigured"
RUNTIME_MISSING_DEPENDENCY = "missing_dependency"
RUNTIME_NOT_CHECKED = "not_checked"

COMMON_ERROR_CODES = (
    {"code": "UNKNOWN_TOOL", "category": "usage", "exitCode": 2,
     "recovery": "检查已注册工具列表。"},
    {"code": "TOOL_DISABLED", "category": "permission", "exitCode": 2,
     "recovery": "检查 QIMENG_AI_DISABLED_TOOLS / QIMENG_AI_READONLY。"},
    {"code": "TOOL_NOT_IMPLEMENTED", "category": "capability", "exitCode": 2,
     "recovery": "该能力尚未接入，不要假装执行。"},
    {"code": "PERMISSION_DENIED", "category": "permission", "exitCode": 2,
     "recovery": "检查 QIMENG_AI_GRANTED_PERMISSIONS。"},
    {"code": "FORBIDDEN_SCOPE", "category": "permission", "exitCode": 2,
     "recovery": "服务端 AI 客户端 scope 未覆盖该操作，需管理员补授。",
     "nextAction": errors.recovery_hint_for_code("FORBIDDEN_SCOPE")},
    {"code": "CONFIRM_REQUIRED", "category": "permission", "exitCode": 2,
     "recovery": "向用户展示 preview 并获确认后，带 confirm=true 重新调用。"},
    {"code": "INVALID_INPUT", "category": "usage", "exitCode": 2,
     "recovery": "按 message/details 修正输入后重试。"},
    {"code": "CONFIGURATION_ERROR", "category": "config", "exitCode": 2,
     "recovery": "按提示配置对应 QIMENG_* 环境变量；绝不回显密钥。"},
    {"code": "HTTP_ERROR", "category": "remote", "exitCode": 1,
     "recovery": "按 status 与 body.code（如 LIBRARY_MEDIA_TYPE_DISALLOWED）处理。"},
    {"code": "CONFLICT", "category": "conflict", "exitCode": 1,
     "recovery": "重新读取现状核对后再执行，不静默覆盖。",
     "nextAction": errors.recovery_hint_for_code("CONFLICT")},
    {"code": "TARGET_EXISTS", "category": "conflict", "exitCode": 1,
     "recovery": "目标路径已存在不同内容文件，不覆盖。",
     "nextAction": errors.recovery_hint_for_code("TARGET_EXISTS")},
    {"code": "FILE_REF_STALE", "category": "conflict", "exitCode": 1,
     "recovery": "源文件自上次浏览后已变动，需重新浏览获取新 fileRef。",
     "nextAction": errors.recovery_hint_for_code("FILE_REF_STALE")},
)


def resolve_handler(spec: "ToolSpec") -> object | None:
    """按需惰性解析工具实现（module:attr）。"""
    ref = spec.handler_ref
    if not ref:
        return spec.handler if callable(spec.handler) else None
    cached = _HANDLER_CACHE.get(ref)
    if cached is not None:
        return cached
    with _HANDLER_LOCK:
        cached = _HANDLER_CACHE.get(ref)
        if cached is not None:
            return cached
        module_name, sep, attr = ref.partition(":")
        if not sep or not module_name or not attr:
            raise ValueError(f"非法 handler_ref：{ref}")
        module = importlib.import_module(module_name)
        handler = getattr(module, attr, None)
        if not callable(handler):
            raise AttributeError(f"实现缺失：{ref}")
        _HANDLER_CACHE[ref] = handler
        return handler


def handler_available(spec: "ToolSpec") -> bool:
    try:
        return resolve_handler(spec) is not None
    except (ImportError, AttributeError, ValueError):
        return False


def handler_module_available(spec: "ToolSpec") -> bool:
    ref = spec.handler_ref
    if not ref:
        return callable(spec.handler) or bool(spec.planned)
    module_name = ref.partition(":")[0]
    if not module_name:
        return False
    try:
        return importlib.util.find_spec(module_name) is not None
    except (ImportError, ValueError):
        return False


def _engine_version() -> str:
    try:
        if importlib.util.find_spec("ai_maintenance.media_naming") is None:
            return ""
        module = importlib.import_module("ai_maintenance.media_naming")
        return str(getattr(module, "ENGINE_VERSION", ""))
    except (ImportError, ValueError):
        return ""


@dataclass(frozen=True)
class ToolSpec:
    id: str
    version: str
    kind: str  # "read" | "write" | "mixed"
    domain: str
    description: str
    permission: str
    read_only: bool
    side_effects: bool
    requires_confirmation: bool = False
    confirmation_mode: str = "none"  # "none" | "always" | "action"
    network: bool = True
    timeout_seconds: float = DEFAULT_TIMEOUT_SECONDS
    business_side_effects: bool = True
    requirements: tuple = ()
    input_schema: dict = field(default_factory=dict)
    output_schema: dict = field(default_factory=lambda: {"type": "object"})
    handler: object = None
    handler_ref: str = ""
    planned: bool = False
    planned_reason: str = ""
    dynamic_planned: object = None
    deprecated: bool = False
    deprecated_reason: str = ""
    replaced_by: str = ""
    runtime_checks: tuple = ()
    error_codes: tuple = ()
    # 多动作工具策略映射：action -> (permission, side_effects, network)
    action_policies: dict = field(default_factory=dict)
    default_action: str = ""
    # confirmation_mode == "action" 时需要 confirm=true 的高危动作集合
    confirm_actions: frozenset[str] = frozenset()


def _obj(props: dict, req=(), additional: bool = False) -> dict:
    schema: dict = {"type": "object", "properties": props, "additionalProperties": additional}
    if req:
        schema["required"] = list(req)
    return schema


def _str(desc: str = "", *, enum=None, max_len: int | None = None) -> dict:
    s: dict = {"type": "string"}
    if desc:
        s["description"] = desc
    if enum:
        s["enum"] = list(enum)
    if max_len is not None:
        s["maxLength"] = max_len
    return s


def _int(desc: str = "", *, min_v: int | None = None, max_v: int | None = None) -> dict:
    s: dict = {"type": "integer"}
    if desc:
        s["description"] = desc
    if min_v is not None:
        s["minimum"] = min_v
    if max_v is not None:
        s["maximum"] = max_v
    return s


def _bool(desc: str = "") -> dict:
    return {"type": "boolean", "description": desc} if desc else {"type": "boolean"}


def _arr(items: dict, desc: str = "", *, max_items: int | None = None) -> dict:
    s: dict = {"type": "array", "items": items}
    if desc:
        s["description"] = desc
    if max_items is not None:
        s["maxItems"] = max_items
    return s


def _req(path: str, method: str, *, schema: str | None = None, fields=(), params=()) -> openapi.ApiRequirement:
    return openapi.ApiRequirement(
        path=path,
        method=method,
        request_schema=schema,
        required_body_fields=tuple(fields),
        parameters=tuple(params),
    )


_MEDIA_TYPE_ENUM = ("image", "animated_image", "video")
_DUP_POLICY_ENUM = ("allow", "skip", "reject")
_CHAR_ENTRY = _obj({"sourceName": _str(), "characterName": _str()}, req=("characterName",))

TOOLS: tuple[ToolSpec, ...] = (
    # 1. guide
    ToolSpec(
        id="guide",
        version="1.0.0",
        kind="read",
        domain="system",
        description="按场景加载精简中文作战清单（两层漏斗入口，单次 ≤2KB）。",
        permission="read",
        read_only=True,
        side_effects=False,
        network=False,
        input_schema=_obj({
            "scene": _str("场景或别名：overview/regular_ingest/cos_pack_ingest/x_cos_archive/av_library/external_tg_inbox/phone_inbox/subtitles/organize/duplicates/author"),
            "topic": _str("", max_len=100),
        }),
        handler_ref="ai_maintenance.guides:guide_tool",
    ),
    # 2. read_ref
    ToolSpec(
        id="read_ref",
        version="1.0.0",
        kind="read",
        domain="system",
        description="分页续读大结果 resultRef 或研究产物 artifactRef（支持图片标准返回）。",
        permission="read",
        read_only=True,
        side_effects=False,
        network=False,
        input_schema=_obj({
            "ref": _str("resultRef 或 artifactRef"),
            "resultRef": _str("兼容别名：大结果引用"),
            "artifactRef": _str("兼容别名：研究产物引用"),
            "kind": _str("", enum=("auto", "result", "artifact")),
            "path": _str(),
            "cursor": {"type": ["string", "integer"]},
            "offset": _int("", min_v=0),
            "limit": _int("", min_v=1),
            "includeImage": _bool(),
            "includeContent": _bool(),
        }),
        handler_ref="ai_maintenance.tools_core:read_ref",
    ),
    # 3. health.check
    ToolSpec(
        id="health.check",
        version="2.1.0",
        kind="read",
        domain="system",
        description="检查服务健康、本地权限、补算进度、脱敏环境/本机入库自检及可选诊断/日志/诊断包。",
        permission="read",
        read_only=True,
        side_effects=False,
        requirements=(_req("/api/v1/healthz", "GET"),),
        input_schema=_obj({
            "ready": _bool(),
            "includeBackfill": _bool(),
            "includeEnv": _bool(),
            "includeDiagnostics": _bool(),
            "includeServerLogs": _bool(),
            "includeClientLogs": _bool(),
            "includeDiagnosticBundles": _bool(),
            "diagnosticBundleId": _str("", max_len=64),
            "trigger": _str("", max_len=64),
            "logLevel": _str("", enum=("debug", "info", "warn", "error")),
            "since": _str("", max_len=64),
            "q": _str("", max_len=128),
            "logLimit": _int("", min_v=1, max_v=200),
            "sinceTs": _int("", min_v=0),
            "page": _str("", max_len=128),
            "deviceModel": _str("", max_len=64),
            "category": _str("", max_len=32),
        }),
        handler_ref="ai_maintenance.tools_core:health_check",
    ),
    # 4. library.manage
    ToolSpec(
        id="library.manage",
        version="2.0.0",
        kind="mixed",
        domain="media",
        description="媒体库管理：列库(list)、按白名单审计(audit)、改白名单(set_policy，支持 dryRun)与扫描(scan)。",
        permission="read",
        read_only=False,
        side_effects=True,
        requirements=(
            _req("/api/v1/libraries", "GET"),
            _req("/api/v1/libraries/{libraryId}/allowed-media-types", "PUT"),
            _req("/api/v1/libraries/{libraryId}/scan", "POST"),
        ),
        input_schema=_obj({
            "action": _str("", enum=("list", "audit", "set_policy", "scan")),
            "libraryId": _str(),
            "allowedMediaTypes": _arr(_str("", enum=_MEDIA_TYPE_ENUM)),
            "maxPerLibrary": _int("", min_v=1, max_v=2000),
            "dryRun": _bool(),
        }),
        default_action="list",
        action_policies={
            "list": ("read", False, True),
            "audit": ("read", False, True),
            "set_policy": ("library.write", True, True),
            "scan": ("library.write", True, True),
        },
        handler_ref="ai_maintenance.tools_library:library_manage",
    ),
    # 5. asset.query
    ToolSpec(
        id="asset.query",
        version="2.0.0",
        kind="read",
        domain="media",
        description="有界查资产，支持 cosOnly/includeCos 与收件箱筛选(missingAuthor/sourceOrigin/recentDays)。",
        permission="read",
        read_only=True,
        side_effects=False,
        requirements=(_req("/api/v1/assets", "GET"),),
        input_schema=_obj({
            "q": _str(),
            "libraryId": _str(),
            "authorId": _str(),
            "directory": _str(),
            "mediaType": _str("", enum=_MEDIA_TYPE_ENUM),
            "source": {"type": ["string", "array"]},
            "character": {"type": ["string", "array"]},
            "work": {"type": ["string", "array"]},
            "includeCos": _bool(),
            "cosOnly": _bool(),
            "missingAuthor": _bool(),
            "sourceOrigin": _str("", enum=("inferred", "explicit")),
            "recentDays": _int("", min_v=1, max_v=365),
            "sort": _str("", enum=("default", "fileDate", "addedDate", "viewCount", "playCount", "sizeBytes", "name", "favoriteAt")),
            "order": _str("", enum=("asc", "desc")),
            "limit": _int("", min_v=1, max_v=200),
            "cursor": _str(),
            "page": _int("", min_v=1, max_v=50),
        }),
        handler_ref="ai_maintenance.tools_query:asset_query",
    ),
    # 6. asset.detail
    ToolSpec(
        id="asset.detail",
        version="2.0.0",
        kind="read",
        domain="media",
        description="读单资产详情，自动含外挂字幕轨摘要、sourceOrigin、characterEntries 与指纹。",
        permission="read",
        read_only=True,
        side_effects=False,
        requirements=(_req("/api/v1/assets/{assetId}", "GET"),),
        input_schema=_obj({"assetId": _str()}, req=("assetId",)),
        handler_ref="ai_maintenance.tools_asset:asset_detail",
    ),
    # 7. asset.update
    ToolSpec(
        id="asset.update",
        version="2.0.0",
        kind="write",
        domain="media",
        description="一步改标签、显式出处/角色或常规作者（支持 dryRun，COS 库自动拦截作者/出处写入）。",
        permission="asset.write",
        read_only=False,
        side_effects=True,
        requirements=(
            _req("/api/v1/assets/{assetId}/source-characters", "PUT"),
            _req("/api/v1/assets/{assetId}/tags", "PUT"),
            _req("/api/v1/assets/{assetId}/authors", "PUT"),
        ),
        input_schema=_obj({
            "assetId": _str(),
            "dryRun": _bool(),
            "tagIds": _arr(_str()),
            "source": {"type": ["string", "null"], "maxLength": 100},
            "characters": _arr(_str(), max_items=64),
            "characterEntries": _arr(_CHAR_ENTRY, max_items=64),
            "resetToInferred": _bool(),
            "authorIds": _arr(_str()),
            "newAuthorNames": _arr(_str(), max_items=20),
        }, req=("assetId",)),
        handler_ref="ai_maintenance.tools_asset:asset_update",
    ),
    # 8. asset.ingest
    ToolSpec(
        id="asset.ingest",
        version="2.1.0",
        kind="write",
        domain="media",
        description="一步入库：local 批量(≤100，Go 需 library.write)或 upload 单/批量兜底(≤100，Go 需 asset.upload，自动串联 asset.update 写元数据)，支持 dryRun。",
        permission="asset.upload",
        read_only=False,
        side_effects=True,
        timeout_seconds=120.0,
        requirements=(
            _req("/api/v1/libraries/{libraryId}/ingest-local/batch", "POST"),
            _req("/api/v1/assets/upload", "POST"),
        ),
        input_schema=_obj({
            "libraryId": _str(),
            "mode": _str("", enum=("local", "upload")),
            "dryRun": _bool(),
            "paths": _arr(_str(), max_items=100),
            "folder": _str("展开目录（COS套图快路径）"),
            "storageId": _str(),
            "recursive": _bool(),
            "items": _arr({"type": "object"}, "逐项覆盖对象列表", max_items=100),
            "defaults": {"type": "object"},
            "operationId": _str("", max_len=128),
            "path": _str(),
            "fileRef": _str(),
            "fileName": _str(),
            "directory": _str(),
            "move": _bool(),
            "duplicatePolicy": _str("", enum=_DUP_POLICY_ENUM),
            "source": {"type": ["string", "null"]},
            "characters": _arr(_str()),
            "characterEntries": _arr(_CHAR_ENTRY),
            "tags": _arr(_str()),
            "authorIds": _arr(_str()),
            "newAuthorNames": _arr(_str()),
        }, req=("libraryId",)),
        handler_ref="ai_maintenance.tools_ingest_v2:asset_ingest",
        error_codes=(
            {"code": "SOURCE_BUSY", "category": "conflict", "exitCode": 1,
             "nextAction": errors.recovery_hint_for_code("SOURCE_BUSY")},
            {"code": "INCOMPLETE_MEDIA", "category": "usage", "exitCode": 2,
             "nextAction": errors.recovery_hint_for_code("INCOMPLETE_MEDIA")},
            {"code": "VIDEO_PROBE_TIMEOUT", "category": "remote", "exitCode": 1,
             "nextAction": errors.recovery_hint_for_code("VIDEO_PROBE_TIMEOUT")},
            {"code": "LIBRARY_MEDIA_TYPE_DISALLOWED", "category": "usage", "exitCode": 2,
             "nextAction": errors.recovery_hint_for_code("LIBRARY_MEDIA_TYPE_DISALLOWED")},
            {"code": "DUPLICATE_ASSET", "category": "conflict", "exitCode": 1,
             "nextAction": errors.recovery_hint_for_code("DUPLICATE_ASSET")},
            {"code": "CONFLICT", "category": "conflict", "exitCode": 1,
             "nextAction": errors.recovery_hint_for_code("CONFLICT")},
        ),
    ),
    # 9. asset.organize
    ToolSpec(
        id="asset.organize",
        version="2.0.0",
        kind="write",
        domain="media",
        description="一步批量移动/改名/跨库（≤100项，支持 namingPrefix+fillGaps 补号、字幕随迁、dryRun 与单件简写）。",
        permission="media.organize",
        read_only=False,
        side_effects=True,
        timeout_seconds=120.0,
        requirements=(_req("/api/v1/assets/batch-organize", "POST"),),
        input_schema=_obj({
            "dryRun": _bool(),
            "items": _arr({"type": "object"}, "每项含 assetId 及目标/命名字段", max_items=100),
            "assetId": _str(),
            "targetLibraryId": _str(),
            "targetDirectory": _str(),
            "newName": _str(),
            "namingPrefix": _str("", max_len=200),
            "fillGaps": _bool(),
        }),
        handler_ref="ai_maintenance.tools_organize:asset_organize",
    ),
    # 10. asset.sequence_gaps
    ToolSpec(
        id="asset.sequence_gaps",
        version="1.1.0",
        kind="read",
        domain="media",
        description="查权威编号序列、缺号、下一编号与字幕摘要（compact=true 省略 items 省 token）。",
        permission="read",
        read_only=True,
        side_effects=False,
        requirements=(_req("/api/v1/assets/sequence-gaps", "GET"),),
        input_schema=_obj({
            "libraryId": _str(),
            "source": _str(),
            "character": _str(),
            "directory": _str(),
            "mediaType": _str("", enum=_MEDIA_TYPE_ENUM),
            "limit": _int("", min_v=1, max_v=200),
            "compact": _bool(),
        }, req=("libraryId",)),
        handler_ref="ai_maintenance.tools_organize:asset_sequence_gaps",
    ),
    # 11. asset.trash
    ToolSpec(
        id="asset.trash",
        version="2.0.0",
        kind="mixed",
        domain="media",
        description="回收站：列条目(list)、移入(trash，高危需 confirm=true)与恢复(restore)。",
        permission="read",
        read_only=False,
        side_effects=True,
        requires_confirmation=True,
        confirmation_mode="action",
        requirements=(
            _req("/api/v1/trash", "GET"),
            _req("/api/v1/assets/{assetId}", "DELETE"),
            _req("/api/v1/trash/{trashId}/restore", "POST"),
        ),
        input_schema=_obj({
            "action": _str("", enum=("list", "trash", "restore")),
            "assetId": _str(),
            "trashId": _str(),
            "confirm": _bool(),
        }, req=("action",)),
        default_action="list",
        confirm_actions=frozenset({"trash"}),
        action_policies={
            "list": ("read", False, True),
            "trash": ("asset.delete", True, True),
            "restore": ("trash.restore", True, True),
        },
        handler_ref="ai_maintenance.tools_trash:asset_trash_manage",
    ),
    # 12. duplicate.manage
    ToolSpec(
        id="duplicate.manage",
        version="1.0.0",
        kind="mixed",
        domain="media",
        description="重复体检(list)、视觉相似(similar)、成对忽略(ignores/ignore/unignore)与合并(merge，需 confirm)；写操作仅管理员会话(AI 403)。",
        permission="read",
        read_only=False,
        side_effects=True,
        requires_confirmation=True,
        confirmation_mode="action",
        confirm_actions=frozenset({"merge"}),
        requirements=(
            _req("/api/v1/duplicates", "GET"),
            _req("/api/v1/duplicates/similar", "GET"),
            _req("/api/v1/duplicates/merge", "POST"),
            _req("/api/v1/duplicates/ignores", "GET"),
            _req("/api/v1/duplicates/ignores", "POST"),
            _req("/api/v1/duplicates/ignores", "DELETE"),
        ),
        input_schema=_obj({
            "action": _str("", enum=("list", "similar", "merge", "ignores", "ignore", "unignore")),
            "limit": _int("", min_v=1, max_v=200),
            "offset": _int("", min_v=0),
            "libraryId": _str(),
            "kind": _str("", enum=("normal", "cos")),
            "mediaType": _str("", enum=_MEDIA_TYPE_ENUM),
            "maxDhashDistance": _int("", min_v=0, max_v=20),
            "maxPhashDistance": _int("", min_v=0, max_v=20),
            "includeExact": _bool(),
            "keepAssetId": _str(),
            "mergeAssetIds": _arr(_str(), max_items=100),
            "idempotencyKey": _str("", max_len=128),
            "confirm": _bool(),
            "scope": _str("", enum=("exact", "similar")),
            "assetIds": _arr(_str(), max_items=50),
            "pairs": _arr(_obj({"assetIdA": _str(), "assetIdB": _str()}, req=("assetIdA", "assetIdB")), max_items=100),
            "assetIdA": _str(),
            "assetIdB": _str(),
            "dryRun": _bool(),
        }),
        default_action="list",
        action_policies={
            "list": ("read", False, True),
            "similar": ("read", False, True),
            "merge": ("asset.write", True, True),
            "ignores": ("read", False, True),
            "ignore": ("asset.write", True, True),
            "unignore": ("asset.write", True, True),
        },
        handler_ref="ai_maintenance.tools_duplicates:duplicate_manage",
    ),
    # 13. author.query
    ToolSpec(
        id="author.query",
        version="2.0.0",
        kind="read",
        domain="author",
        description="查作者列表(type/q 含 X handle)或单作者详情(COS 只读 profile.xProfile，不调 sources)。",
        permission="read",
        read_only=True,
        side_effects=False,
        requirements=(
            _req("/api/v1/authors", "GET"),
            _req("/api/v1/authors/{authorId}/profile", "GET"),
        ),
        input_schema=_obj({
            "authorId": _str(),
            "includeSources": _bool(),
            "type": _str("", enum=("regular", "cos")),
            "q": _str("", max_len=200),
            "limit": _int("", min_v=1, max_v=200),
            "offset": _int("", min_v=0),
            "page": _int("", min_v=1, max_v=50),
        }),
        handler_ref="ai_maintenance.tools_query:author_query",
    ),
    # 14. author.upsert
    ToolSpec(
        id="author.upsert",
        version="2.0.0",
        kind="write",
        domain="author",
        description="作者写入：create/profile/sources/rename 支持 dryRun；merge 不可撤销需 confirm=true。",
        permission="author.profile.write",
        read_only=False,
        side_effects=True,
        requires_confirmation=True,
        confirmation_mode="action",
        confirm_actions=frozenset({"merge"}),
        requirements=(
            _req("/api/v1/authors", "POST"),
            _req("/api/v1/authors/{authorId}/profile", "PUT"),
            _req("/api/v1/authors/{authorId}/sources", "PUT"),
            _req("/api/v1/authors/merge", "POST"),
        ),
        input_schema=_obj({
            "action": _str("", enum=("create", "profile", "sources", "rename", "merge")),
            "dryRun": _bool(),
            "confirm": _bool(),
            "authorId": _str(),
            "displayName": _str("", max_len=200),
            "profile": {"type": "object"},
            "sources": _arr(_str(), max_items=32),
            "mode": _str("", enum=("replace", "append")),
            "sourceAuthorId": _str(),
            "targetAuthorId": _str(),
        }, req=("action",)),
        action_policies={
            "create": ("author.profile.write", True, True),
            "profile": ("author.profile.write", True, True),
            "sources": ("author.profile.write", True, True),
            "rename": ("author.cleanup", True, True),
            "merge": ("author.cleanup", True, True),
        },
        handler_ref="ai_maintenance.tools_author_v2:author_upsert",
    ),
    # 15. author.avatar.update
    ToolSpec(
        id="author.avatar.update",
        version="1.0.0",
        kind="write",
        domain="author",
        description="写入作者离线头像缓存（本地路径/fileRef/标准Base64，校验魔数与 ≤2MiB，可选回读）。",
        permission="author.profile.write",
        read_only=False,
        side_effects=True,
        requirements=(_req("/api/v1/authors/{authorId}/profile/avatar", "PUT"),),
        input_schema=_obj({
            "authorId": _str(),
            "avatarPath": _str(),
            "fileRef": _str(),
            "avatarDataBase64": _str("", max_len=2796204),
            "expectedAvatarUrl": _str("", max_len=2000),
            "expectedRevision": _int("", min_v=0),
            "dryRun": _bool(),
            "verifyReadback": _bool(),
        }, req=("authorId",)),
        handler_ref="ai_maintenance.tools_author_v2:author_avatar_update",
    ),
    # 16. files.browse
    ToolSpec(
        id="files.browse",
        version="2.0.0",
        kind="read",
        domain="media",
        description="列授权存储根(storages)或有界搜索本地文件(search，自动标注 likelyIncomplete 半截/写入中文件)。",
        permission="read",
        read_only=True,
        side_effects=False,
        network=False,
        input_schema=_obj({
            "action": _str("", enum=("storages", "search")),
            "storageId": _str(),
            "query": _str(),
            "extensions": _arr(_str()),
            "recursive": _bool(),
            "maxDepth": _int("", min_v=0, max_v=10),
            "limit": _int("", min_v=1, max_v=200),
            "cursor": _str(),
        }),
        handler_ref="ai_maintenance.tools_files:files_browse",
    ),
    # 17. research.work
    ToolSpec(
        id="research.work",
        version="2.0.0",
        kind="read",
        domain="research",
        description="单图/视频只读研究（抽帧、dHash、Lens/Provider 弱线索与 artifactRef）。",
        permission="research",
        read_only=True,
        side_effects=False,
        network=True,
        timeout_seconds=LENS_TOOL_TIMEOUT_SECONDS,
        input_schema=_obj({
            "fileRef": _str(),
            "path": _str(),
            "artifactRef": _str(),
            "nameHint": _str(),
            "framePercentages": _arr(_int("", min_v=1, max_v=99), max_items=6),
            "providerLimit": _int("", min_v=1, max_v=20),
            "timeoutSeconds": _int("", min_v=10, max_v=600),
        }),
        handler_ref="ai_maintenance.tools_research_work:research_work",
    ),
    # 18. research.tool
    ToolSpec(
        id="research.tool",
        version="2.0.0",
        kind="read",
        domain="research",
        description="研究辅助：服务端 context/provider/lens 与本地 media_probe/image_pipeline/image_search/author_probe/avatar_fetch。",
        permission="research",
        read_only=True,
        side_effects=False,
        network=False,
        timeout_seconds=LENS_TOOL_TIMEOUT_SECONDS,
        input_schema=_obj({
            "action": _str("", enum=("context", "provider", "lens", "media_probe", "image_pipeline", "image_search", "author_probe", "avatar_fetch")),
            "provider": _str(),
            "operation": _str(),
            "target": _str(),
            "file": _str(),
            "artifactRef": _str(),
            "fileRefs": _arr(_str()),
            "urls": _arr(_str()),
            "limit": _int("", min_v=1, max_v=50),
            "timeoutSeconds": _int("", min_v=1, max_v=900),
        }, req=("action",), additional=True),
        action_policies={
            "context": ("research", False, True),
            "provider": ("research", False, True),
            "lens": ("research", False, True),
            "media_probe": ("research", False, False),
            "image_pipeline": ("research", False, False),
            "image_search": ("research", False, False),
            "author_probe": ("research", False, False),
            "avatar_fetch": ("research", False, False),
        },
        handler_ref="ai_maintenance.tools_research_v2:research_tool",
    ),
    # 19. twitter.archive
    ToolSpec(
        id="twitter.archive",
        version="1.0.0",
        kind="mixed",
        domain="media",
        description="原生 X/Twitter COS 博主归档（status/fetch/review/reject/push，仅经 Go 批量入电脑 COS 库）。",
        permission="read",
        read_only=False,
        side_effects=True,
        network=False,
        input_schema=_obj({
            "action": _str("", enum=("status", "fetch", "review", "push", "reject")),
            "handle": _str(),
            "maxTweets": _int("", min_v=1, max_v=500),
            "libraryId": _str(),
            "mediaKeys": _arr(_str()),
            "filenames": _arr(_str()),
            "dryRun": _bool(),
        }),
        default_action="status",
        action_policies={
            "status": ("read", False, False),
            "fetch": ("local.files.write", True, False),
            "review": ("read", False, False),
            "push": ("asset.upload", True, True),
            "reject": ("local.files.write", True, False),
        },
        handler_ref="ai_maintenance.tools_twitter:twitter_archive",
    ),
)

# 内部 CLI / 旧名称兼容别名（不暴露于 MCP tools/list）
TOOL_ALIASES: dict[str, tuple[str, dict]] = {
    "library.query": ("library.manage", {"action": "list"}),
    "library.audit": ("library.manage", {"action": "audit"}),
    "library.scan": ("library.manage", {"action": "scan"}),
    "asset.subtitles.query": ("asset.detail", {}),
    "author.profile.read": ("author.query", {}),
    "author.sources.read": ("author.query", {"includeSources": True}),
    "author.create": ("author.upsert", {"action": "create"}),
    "author.merge": ("author.upsert", {"action": "merge"}),
    "trash.list": ("asset.trash", {"action": "list"}),
    "trash.restore": ("asset.trash", {"action": "restore"}),
    "duplicate.list": ("duplicate.manage", {"action": "list"}),
    "duplicate.similar": ("duplicate.manage", {"action": "similar"}),
    "duplicate.merge": ("duplicate.manage", {"action": "merge"}),
    "duplicate.ignores": ("duplicate.manage", {"action": "ignores"}),
    "duplicate.ignore": ("duplicate.manage", {"action": "ignore"}),
    "duplicate.unignore": ("duplicate.manage", {"action": "unignore"}),
    "files.storages": ("files.browse", {"action": "storages"}),
    "files.search": ("files.browse", {"action": "search"}),
    "research.context": ("research.tool", {"action": "context"}),
    "research.provider.query": ("research.tool", {"action": "provider"}),
    "research.lens": ("research.tool", {"action": "lens"}),
    "platform.result.read": ("read_ref", {"kind": "result"}),
    "platform.artifact.read": ("read_ref", {"kind": "artifact"}),
    "system.diagnose": ("health.check", {"includeDiagnostics": True}),
    "system.logs": ("health.check", {"includeServerLogs": True}),
    "client.logs": ("health.check", {"includeClientLogs": True}),
}

TOOL_RULES_REFS: dict[str, tuple[str, ...]] = {
    "guide": ("guide",),
    "asset.ingest": ("ingestLocal", "mediaNaming"),
    "asset.organize": ("mediaOrganize", "mediaNaming"),
    "author.upsert": ("authorActions", "fields"),
    "author.avatar.update": ("authorActions",),
    "research.work": ("research", "researchArtifacts"),
    "research.tool": ("research", "researchArtifacts"),
}

TOOL_EXAMPLES: dict[str, tuple[dict, ...]] = {
    "guide": ({"scene": "regular_ingest"},),
    "library.manage": ({"action": "list"}, {"action": "audit"}),
    "asset.query": ({"missingAuthor": True, "sourceOrigin": "inferred", "recentDays": 14},),
    "asset.organize": ({"dryRun": True, "items": [{"assetId": "<id>", "namingPrefix": "作品 角色", "fillGaps": True}]},),
    "author.avatar.update": ({"authorId": "<id>", "avatarPath": "<authorized-file>", "dryRun": True},),
}

DOMAIN_RULE_SECTIONS: dict[str, tuple[str, ...]] = {
    "author": ("authorActions", "fields", "permissions"),
    "media": ("mediaOrganize", "mediaNaming", "localFiles", "workflows", "permissions"),
    "research": ("research", "researchArtifacts", "permissions"),
    "system": ("permissions", "workflows"),
}

_TOOL_INDEX = {tool.id: tool for tool in TOOLS}


def get(tool_id: str) -> ToolSpec | None:
    return _TOOL_INDEX.get(tool_id)


def resolve_alias(tool_id: str, payload: dict | None = None) -> tuple[str, dict]:
    """将内部 CLI 兼容别名映射为规范工具 ID 与默认参数；未知名称原样返回。"""
    body = dict(payload) if isinstance(payload, dict) else {}
    mapped = TOOL_ALIASES.get(tool_id)
    if mapped is None:
        return tool_id, body
    canonical_id, defaults = mapped
    merged = {**defaults, **body}
    return canonical_id, merged


def effective_policy(spec: ToolSpec, payload=None) -> tuple[str, bool, bool, bool]:
    """返回本次调用生效的 (permission, read_only, side_effects, network)。"""
    if spec.action_policies:
        action = ""
        if isinstance(payload, dict) and isinstance(payload.get("action"), str):
            action = payload["action"].strip()
        if not action:
            action = spec.default_action
        entry = spec.action_policies.get(action)
        if entry is not None:
            perm, side_fx, net = entry
            return perm, (not side_fx), side_fx, net
    return spec.permission, spec.read_only, spec.side_effects, spec.network


def is_unconfirmed_preview(spec: ToolSpec, payload=None) -> bool:
    """高危确认动作在未传 confirm=true 时仅执行只读预览并抛出 CONFIRM_REQUIRED。"""
    if not spec.requires_confirmation:
        return False
    if isinstance(payload, dict) and payload.get("confirm") is True:
        return False
    if spec.confirmation_mode == "always":
        return True
    if spec.confirmation_mode == "action":
        action = ""
        if isinstance(payload, dict) and isinstance(payload.get("action"), str):
            action = payload["action"].strip()
        if not action:
            action = spec.default_action
        return action in spec.confirm_actions
    return False


def tool_ids() -> list[str]:
    return [tool.id for tool in TOOLS]


def contracts_version() -> str:
    return TOOL_CONTRACT_VERSION


def capability_checks(spec: ToolSpec, document) -> list:
    if not spec.requirements:
        return []
    return list(openapi.check_requirements(document, spec.requirements))


def tool_status(spec: ToolSpec, document) -> dict:
    dynamic = spec.dynamic_planned() if callable(spec.dynamic_planned) else None
    if dynamic and dynamic[0]:
        checks = capability_checks(spec, document) if document is not None else []
        return {"status": "planned", "reason": dynamic[1], "checks": [c.to_dict() for c in checks],
                "capabilityStatus": openapi.overall_status(checks) if checks else "supported"}
    if spec.planned:
        return {"status": "planned", "reason": spec.planned_reason,
                "checks": [], "capabilityStatus": "not_checked"}
    if spec.handler_ref and not handler_module_available(spec):
        return {"status": "unavailable",
                "reason": "实现模块缺失：" + spec.handler_ref.partition(":")[0],
                "checks": [], "capabilityStatus": "not_checked"}
    checks = capability_checks(spec, document) if document is not None else []
    overall = openapi.overall_status(checks) if checks else "supported"
    return {"status": overall,
            "reason": "" if overall == "supported" else "OpenAPI 能力核对未通过",
            "checks": [check.to_dict() for check in checks],
            "capabilityStatus": overall}


def _implemented_status(spec: ToolSpec, deep: bool = False) -> bool:
    if spec.planned:
        return False
    if not spec.handler_ref:
        return callable(spec.handler)
    return handler_available(spec) if deep else handler_module_available(spec)


def _runtime_status(spec: ToolSpec, env) -> str:
    if spec.planned:
        return RUNTIME_NOT_CHECKED
    source = env if env is not None else os.environ
    if spec.id == "files.browse":
        try:
            available = importlib.util.find_spec("ai_maintenance.fileref") is not None
        except (ImportError, ValueError):
            available = False
        return RUNTIME_READY if available else RUNTIME_MISSING_DEPENDENCY
    if spec.network:
        has_token = bool(str(source.get(http_client.API_TOKEN_ENV) or "").strip())
        base_raw = str(source.get(http_client.API_BASE_ENV) or "").strip()
        if base_raw and base_raw.lower() != "auto":
            has_base = True
        else:
            endpoint_raw = str(source.get(http_client.RUNTIME_ENDPOINT_FILE_ENV) or "").strip()
            if endpoint_raw:
                try:
                    has_base = bool(http_client.resolve_api_base(source))
                except http_client.ConfigError:
                    has_base = False
            else:
                has_base = False
        return RUNTIME_READY if (has_base and has_token) else RUNTIME_UNCONFIGURED
    return RUNTIME_READY


def availability(spec: ToolSpec, document, *, granted_permissions=None, env=None,
                 deep: bool = False) -> dict:
    status = tool_status(spec, document)
    contract = CONTRACT_AVAILABILITY.get(
        str(status.get("capabilityStatus") or "not_checked"), "not_checked")
    authorized = None if granted_permissions is None else spec.permission in granted_permissions
    return {
        "registered": True,
        "implemented": _implemented_status(spec, deep=deep),
        "contract": contract,
        "runtime": _runtime_status(spec, env),
        "locallyAuthorized": authorized,
        "serverVerified": False,
    }


def _compact_availability(full: dict) -> dict:
    return {key: full[key] for key in ("implemented", "contract", "runtime", "locallyAuthorized")}


def tool_summary(spec: ToolSpec, document, disabled_reason: str = "", *,
                 granted_permissions=None, env=None) -> dict:
    status = tool_status(spec, document)
    return {
        "id": spec.id,
        "version": spec.version,
        "implementationVersion": spec.version,
        "kind": spec.kind,
        "domain": spec.domain,
        "description": spec.description,
        "status": status["status"],
        "reason": status.get("reason", ""),
        "capabilityStatus": status.get("capabilityStatus", "supported"),
        "availability": availability(spec, document, granted_permissions=granted_permissions, env=env),
        "checks": status.get("checks", []),
        "permission": spec.permission,
        "permissionDescription": PERMISSIONS.get(spec.permission, ""),
        "readOnly": spec.read_only,
        "sideEffects": spec.side_effects,
        "requiresConfirmation": spec.requires_confirmation,
        "confirmationMode": spec.confirmation_mode,
        "timeoutSeconds": spec.timeout_seconds,
        "network": spec.network,
        "deprecated": bool(spec.deprecated),
        "deprecatedReason": spec.deprecated_reason,
        "replacedBy": spec.replaced_by,
        "runtimeChecks": list(spec.runtime_checks),
        "inputSchema": spec.input_schema,
        "outputSchema": spec.output_schema,
        "errorCodes": list(COMMON_ERROR_CODES) + list(spec.error_codes),
        "enabled": not disabled_reason,
        "disabledReason": disabled_reason,
    }


def compact_summary(spec: ToolSpec, document, disabled_reason: str = "", *,
                    granted_permissions=None, env=None) -> dict:
    status = tool_status(spec, document)
    return {
        "id": spec.id,
        "domain": spec.domain,
        "version": spec.version,
        "summary": spec.description,
        "kind": spec.kind,
        "status": status["status"],
        "reason": status.get("reason", ""),
        "availability": _compact_availability(
            availability(spec, document, granted_permissions=granted_permissions, env=env)),
        "permission": spec.permission,
        "readOnly": spec.read_only,
        "sideEffects": spec.side_effects,
        "requiresConfirmation": spec.requires_confirmation,
        "enabled": not disabled_reason,
        "disabledReason": disabled_reason,
        "deprecated": bool(spec.deprecated),
    }


def describe_spec(spec: ToolSpec, document, disabled_reason: str = "", rules: dict | None = None,
                  rules_excerpt_chars: int = 4000, *, granted_permissions=None,
                  env=None) -> dict:
    summary = tool_summary(spec, document, disabled_reason,
                           granted_permissions=granted_permissions, env=env)
    summary["availability"] = availability(spec, document,
                                           granted_permissions=granted_permissions,
                                           env=env, deep=True)
    refs = TOOL_RULES_REFS.get(spec.id, ())
    excerpts = {}
    missing_sections = []
    if rules is not None:
        for section in refs:
            value = rules.get(section)
            if value is None:
                missing_sections.append(section)
                continue
            excerpts[section] = _bounded_json(value, rules_excerpt_chars)
    requirements = [{
        "path": req.path, "method": req.method,
        "requestSchema": req.request_schema,
        "requiredBodyFields": list(req.required_body_fields or ()),
        "parameters": list(req.parameters or ()),
        "requiredParameters": list(req.required_parameters or ()),
    } for req in spec.requirements]
    summary.update({
        "modelResultContract": {
            "completeOutputSchema": "outputSchema 校验执行端完整结果；模型展示可能是有界摘要",
            "continuation": "truncated/resultRef/artifactRef → read_ref",
        },
        "examples": [dict(example) for example in TOOL_EXAMPLES.get(spec.id, ())],
        "rulesRefs": list(refs),
        "rulesExcerpt": excerpts,
        "missingRuleSections": missing_sections,
        "goApiRequirements": requirements,
        "handlerRef": spec.handler_ref,
        "implementationAvailable": handler_available(spec),
    })
    return summary


def _bounded_json(value, limit: int) -> object:
    import json as _json
    try:
        encoded = _json.dumps(value, ensure_ascii=False)
    except (TypeError, ValueError):
        return {"truncated": True, "reason": "规则节无法序列化"}
    if len(encoded) <= limit:
        return value
    return {"truncated": True, "chars": limit, "preview": encoded[:limit]}
