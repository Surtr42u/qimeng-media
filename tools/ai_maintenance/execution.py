"""统一工具执行器：禁用策略、Schema 校验、能力核对、确认与 dispatch。

CLI 与 MCP 适配器共用这里的 execute_tool：
- 禁用：rules.json toolConfig.disabled ∪ QIMENG_AI_DISABLED_TOOLS，
  QIMENG_AI_READONLY=1 或 toolConfig.readOnlyMode 关闭全部非只读工具；
- 输入 Schema 校验失败 → INVALID_INPUT（不进入 handler）；
- planned/unavailable/incompatible 工具在发起网络请求前失败；
- 写工具 requires_confirmation 且 mode=always 时，confirm!=true 直接拒绝；
- handler 只收到 ToolContext；远程异常（HTTP/网络）原样抛出，由 CLI/MCP 适配层
  统一格式化为各自的错误结构（legacy CLI 保持既有 {status,error,body,target}）。
"""
from __future__ import annotations

import hashlib
import os
from pathlib import Path
import threading

from . import client as http_client
from . import errors, openapi, plans, registry, rulepack, schema, versions, task_controls
from .runtime import ToolContext

TRUE_VALUES = ("1", "true", "yes", "on")
DISABLED_TOOLS_ENV = "QIMENG_AI_DISABLED_TOOLS"
READONLY_ENV = "QIMENG_AI_READONLY"
OPENAPI_ENV = "QIMENG_AI_OPENAPI"
RULES_ENV = "QIMENG_AI_RULES"
GRANTED_PERMISSIONS_ENV = "QIMENG_AI_GRANTED_PERMISSIONS"
def known_permissions() -> frozenset[str]:
    """已声明权限全集；唯一权威是 registry.PERMISSIONS（含本地原语权限）。"""
    return frozenset(registry.PERMISSIONS.keys())


def _primitive_ids() -> frozenset[str]:
    """惰性读取原语 ID，避免 execution ↔ recipes 顶层循环导入。"""
    try:
        from . import recipes as recipes_module
        return frozenset(recipes_module.PRIMITIVE_SPECS)
    except (ImportError, AttributeError):
        return frozenset()


class RuntimeConfig:
    """一次调用使用的规则/OpenAPI/禁用配置快照（运行中不热加载）。"""

    def __init__(self, *, openapi_path: Path, rules_path: Path, rules: dict,
                 disabled: frozenset[str] = frozenset(), read_only_mode: bool = False,
                 granted_permissions: frozenset[str] | None = None):
        self.openapi_path = openapi_path
        self.rules_path = rules_path
        self.rules = rules
        self.disabled = disabled
        self.read_only_mode = read_only_mode
        # 首次绑定只读；额外权限必须来自可信配置，不能来自模型参数。
        self.granted_permissions = (frozenset({"read"})
                                    if granted_permissions is None else granted_permissions)
        self.budget = task_controls.SessionBudget({})
        self._openapi_lock = threading.Lock()
        self._document = None
        self._openapi_sha256 = ""
        self._openapi_paths: list[str] = []
        self._capability_cache: dict[str, list] = {}

    @property
    def rulepack_version(self) -> str:
        return str(self.rules.get("rulepackVersion") or "")

    @property
    def openapi_sha256(self) -> str:
        if self._document is None:
            self._load_openapi()
        return self._openapi_sha256

    @property
    def openapi_paths(self) -> list[str]:
        if self._document is None:
            self._load_openapi()
        return self._openapi_paths

    def document(self):
        if self._document is None:
            self._load_openapi()
        return self._document

    def capability_checks(self, spec: registry.ToolSpec) -> list:
        """按 spec.id 缓存当前不可变 OpenAPI 快照的能力核对结果，避免每次调用重复扫描。"""
        if not spec.requirements:
            return []
        with self._openapi_lock:
            cached = self._capability_cache.get(spec.id)
            if cached is not None:
                return cached
        doc = self.document()
        checks = registry.capability_checks(spec, doc)
        with self._openapi_lock:
            self._capability_cache[spec.id] = checks
        return checks

    def _load_openapi(self) -> None:
        with self._openapi_lock:
            if self._document is not None:
                return
            try:
                document, raw = openapi.parse_file(self.openapi_path)
            except openapi.OpenAPIParseError as exc:
                raise errors.configuration_error(str(exc)) from None
            sha256 = hashlib.sha256(raw).hexdigest()
            paths = document.paths()
            # 先写元数据再发布 _document，确保无锁快路径可见完整一致快照。
            self._openapi_sha256 = sha256
            self._openapi_paths = paths
            self._document = document


def _parse_list(value: str) -> list[str]:
    return [item for item in value.replace(";", ",").replace(" ", ",").split(",") if item]


def load_config(env=None) -> RuntimeConfig:
    env = os.environ if env is None else env
    openapi_path = env.get(OPENAPI_ENV) or str(rulepack.DEFAULT_OPENAPI_PATH)
    rules_path = env.get(RULES_ENV) or str(rulepack.DEFAULT_RULES_PATH)
    rules = rulepack.load_rules(rules_path)
    tool_config = rules.get("toolConfig") if isinstance(rules.get("toolConfig"), dict) else {}
    disabled = set(tool_config.get("disabled") or [])
    if not isinstance(tool_config.get("disabled", []), list):
        raise errors.configuration_error("rules.json toolConfig.disabled 必须是数组")
    for tool_id in _parse_list(env.get(DISABLED_TOOLS_ENV, "")):
        disabled.add(tool_id)
    unknown = sorted(item for item in disabled
                     if registry.get(item) is None and item not in _primitive_ids())
    if unknown:
        raise errors.configuration_error("禁用列表包含未知工具/原语 ID：" + ", ".join(unknown))
    read_only_mode = bool(tool_config.get("readOnlyMode")) or \
        env.get(READONLY_ENV, "").strip().lower() in TRUE_VALUES
    granted = _parse_granted_permissions(env, tool_config)
    from . import model_output
    model_output.validate_output_config(env)
    config = RuntimeConfig(openapi_path=Path(openapi_path), rules_path=Path(rules_path),
                           rules=rules, disabled=frozenset(disabled),
                           read_only_mode=read_only_mode, granted_permissions=granted)
    config.budget = task_controls.SessionBudget(env)
    return config


def _parse_granted_permissions(env, tool_config: dict) -> frozenset[str]:
    """解析可信执行端授予的权限；首次未配置只授予 read。"""
    known = known_permissions()
    raw = env.get(GRANTED_PERMISSIONS_ENV, "").strip()
    configured = tool_config.get("grantedPermissions")
    if raw:
        values = [item.strip() for item in raw.replace(";", ",").split(",") if item.strip()]
    elif isinstance(configured, list):
        values = [str(item).strip() for item in configured if str(item).strip()]
    else:
        return frozenset({"read"})
    if values == ["all"]:
        return known
    unknown = sorted(item for item in values if item not in known)
    if unknown:
        raise errors.configuration_error(
            "授予列表包含未知权限：" + ", ".join(unknown) +
            "（合法值：" + ", ".join(sorted(known)) + "）")
    return frozenset(values)


def _policy_status(spec, config: RuntimeConfig, payload=None) -> tuple[str, str]:
    """工具与原语共用的拒绝规则；支持多动作工具按 action 精确判定权限与只读边界。"""
    name = str(getattr(spec, "id", "") or "")
    if isinstance(spec, registry.ToolSpec):
        permission, read_only, side_effects, _net = registry.effective_policy(spec, payload)
    else:
        permission = str(getattr(spec, "permission", "") or "")
        read_only = bool(getattr(spec, "read_only", False))
        side_effects = bool(getattr(spec, "side_effects", False))
    if name in config.disabled:
        return "disabled", "在 toolConfig.disabled / QIMENG_AI_DISABLED_TOOLS 中禁用"
    if config.read_only_mode and (side_effects or not read_only):
        return "readonly", "readOnlyMode 开启：禁止副作用工具/原语"
    if permission not in config.granted_permissions:
        return "permission", permission
    return "", ""


def policy_denial(spec, config: RuntimeConfig, payload=None) -> str:
    """返回拒绝原因（空串表示允许）；工具与原语共用同一策略。"""
    return _policy_status(spec, config, payload)[1]


def policy_denied_error(spec, config: RuntimeConfig, payload=None):
    """把 policy_denial 的判定映射成稳定 ToolError；允许时返回 None。"""
    kind, reason = _policy_status(spec, config, payload)
    if not kind:
        return None
    name = str(getattr(spec, "id", "") or "")
    if kind == "permission":
        return errors.permission_denied(name, reason,
                                        sorted(config.granted_permissions))
    return errors.tool_disabled(name, reason)


def permission_reason(spec: registry.ToolSpec, config: RuntimeConfig, payload=None) -> str:
    """返回未授予权限的说明；空串表示允许执行。权限声明≠有权限，必须执行端强制。"""
    kind, reason = _policy_status(spec, config, payload)
    return reason if kind == "permission" else ""


def disabled_reason(spec: registry.ToolSpec, config: RuntimeConfig, payload=None) -> str:
    kind, reason = _policy_status(spec, config, payload)
    return reason if kind in ("disabled", "readonly") else ""


def _client_context(spec: registry.ToolSpec, env) -> ToolContext:
    try:
        validated, token = http_client.read_config(env)
    except http_client.ConfigError as exc:
        raise errors.configuration_error(str(exc)) from None
    return http_client.ApiClient(validated, token, timeout=spec.timeout_seconds)


# 未决写入的服务端自检白名单（2026-11-28 死锁修复）：这些工具的 identity 足以
# 在服务端按「库 + 文件名」回查目标是否已存在，从而把 TASK_OPERATION_PENDING
# 从「永久阻塞」改成「可判定即核销、判定不了仍拒绝并给核销指引」。
# 只做只读 GET，不触发任何写入；查询失败/缺 identity 一律视为「判定不了」。
PENDING_PROBE_TOOLS = frozenset({"asset.ingest", "asset.upload", "asset.ingest.local"})
PENDING_PROBE_TIMEOUT_SECONDS = 10.0


def _probe_pending_entry(entry, client):
    """返回 True=服务端已有该目标（视为已生效）、False=未找到、None=无法判定。"""
    identity = entry.get("identity") if isinstance(entry.get("identity"), dict) else {}
    library = identity.get("libraryId")
    name = identity.get("fileName")
    if not isinstance(library, str) or not library or not isinstance(name, str) or not name:
        return None
    stem = Path(name).stem
    try:
        page = client.get("/api/v1/assets", {"libraryId": library, "q": stem, "limit": 50})
    except Exception:
        return None
    items = page.get("items") if isinstance(page, dict) else None
    if not isinstance(items, list):
        return None
    suffix = Path(name).suffix
    for item in items:
        if not isinstance(item, dict):
            continue
        found = item.get("fileName")
        if not isinstance(found, str):
            continue
        # 精确名或冲突改名的变体（"stem (2).ext"）都算已生效：上传通道撞名时
        # 服务端按变体编号落盘，pending 身份里只有原名。
        if found == name or (suffix and found.startswith(stem + " (") and found.endswith(suffix)):
            return True
    return False


def _resolve_pending_writes(config, env):
    """自检未决写入：返回 (可核销的 requestHash 列表, 仍无法判定的条目)。

    没有可用 API 客户端时全部视为无法判定（保守：保持原拒绝），绝不因为自检
    设施缺失就放行——放行只发生在服务端状态已能证明已生效/未生效之后。
    """
    entries = config.budget.pending_side_effects()
    if not entries:
        return [], []
    client = None
    try:
        base, token = http_client.read_config(env)
        client = http_client.ApiClient(base, token, timeout=PENDING_PROBE_TIMEOUT_SECONDS)
    except (http_client.ConfigError, ValueError):
        client = None
    resolved, unresolved = [], []
    for entry in entries:
        if entry.get("tool") not in PENDING_PROBE_TOOLS or client is None:
            unresolved.append(entry)
            continue
        applied = _probe_pending_entry(entry, client)
        if applied is None:
            unresolved.append(entry)
            continue
        resolved.append(entry["requestHash"])
    return resolved, unresolved


def _reserve_with_recovery(tool_id, payload, *, env, config, side_effects):
    """预算预留；未决写入先做服务端自检，可判定即核销并重试，否则带上核销指引拒绝。"""
    try:
        return config.budget.reserve(tool_id, payload, side_effects=side_effects)
    except errors.ToolError as exc:
        if exc.code != "TASK_OPERATION_PENDING" or not side_effects:
            raise
        resolved, unresolved = _resolve_pending_writes(config, env)
        for request_hash in resolved:
            config.budget.discard_pending(request_hash, reason="server-readback")
        if unresolved:
            details = dict(exc.details or {})
            details["pendingWrites"] = [
                {"tool": entry.get("tool") or "", "requestHash": entry["requestHash"]}
                for entry in unresolved
            ]
            details["reconcileCommand"] = (
                "qimeng-ai admin task reconcile --task <taskId>（账本已持久化时）；"
                "内存账本（未配置 QIMENG_AI_TASK_ID/QIMENG_AI_STATE_DIR）需重启执行进程释放"
            )
            raise errors.ToolError(
                exc.code, exc.message, category=exc.category, exit_code=exc.exit_code,
                recovery="先按 pendingWrites 逐项回读服务端结果；无法判定时勿循环重试。",
                details=details,
            ) from None
        return config.budget.reserve(tool_id, payload, side_effects=side_effects)


def controlled_action(tool_id, payload, operation, *, env, config, side_effects=False):
    """One lifecycle for registered tools and recipe primitives, including pending writes."""
    request_key = _reserve_with_recovery(tool_id, payload, env=env, config=config,
                                         side_effects=side_effects)
    started = False

    def mark_started():
        nonlocal started
        started = True

    try:
        result = operation(mark_started)
    except Exception as exc:
        # INVALID_INPUT / mutation_rejected 是明确的写前拒绝；
        # 服务端显式返回的 4xx（408 Request Timeout 除外，如 400/403/404/409/413/422）
        # 表示服务端已同步拒单，不应锁死后续写预算（如 409 乐观锁冲突或 400 换库重试）；
        # 408 / 5xx / 网络中断 / 超时 / 未知异常保持保守（uncertain=True）。
        rejected_input = isinstance(exc, errors.ToolError) and (
            exc.code == "INVALID_INPUT" or exc.mutation_rejected)
        rejected_http = (
            isinstance(exc, http_client.HTTPStatusError)
            and 400 <= exc.status < 500
            and exc.status != 408
        )
        uncertain = side_effects and started and not (rejected_input or rejected_http)
        config.budget.fail(request_key, {"error": getattr(exc, "code", type(exc).__name__),
                                         "status": getattr(exc, "status", None)}, uncertain=uncertain)
        if uncertain:
            exc.operation_may_have_completed = True
        elif isinstance(exc, http_client.HTTPStatusError) and isinstance(exc.body, dict):
            hint = errors.recovery_hint_for_code(exc.body.get("code"))
            if hint:
                exc.next_action = hint
        raise
    result = errors.enrich_result_next_actions(result)
    try:
        config.budget.complete(request_key, result)
    except errors.ToolError as exc:
        if not side_effects or not isinstance(result, dict):
            raise
        result = {**result, "executorWarnings": [exc.to_dict()], "executorStopped": True}
    return result


def _resolve_plan_ref_payload(tool_id, payload, *, env, config):
    """在预算预留前把 planRef 解析成完整 plan，避免未决写入只有 planRefDigest。

    解析只发生在可信执行端，仍由 resolve_plan_ref 校验实例/版本/工具；解析失败
    直接拒绝，不创建 pending。解析后的 plan 与直接传 plan 走同一 Schema/指纹/
    授权路径，requestHash 也基于完整计划。
    """
    if not isinstance(payload, dict) or "planRef" not in payload:
        return payload
    if "plan" in payload:
        raise errors.invalid_input("必须且只能提供 plan 或 planRef 之一")
    from . import model_output
    resolved = dict(payload)
    reference = resolved.pop("planRef")
    resolved["plan"] = model_output.resolve_plan_ref(
        reference, env=env, rulepack_version=config.rulepack_version, tool_id=tool_id)
    return resolved


def execute_tool(tool_id: str, payload, *, env=None, config: RuntimeConfig | None = None,
                 skip_capability: bool = False, cancel_event=None) -> tuple[registry.ToolSpec, object]:
    """Validate and execute through the same trusted lifecycle as recipe primitives."""
    env = os.environ if env is None else env
    config = config or load_config(env)
    if registry.get(tool_id) is None and tool_id in registry.TOOL_ALIASES:
        tool_id, payload = registry.resolve_alias(tool_id, payload)
    spec = registry.get(tool_id)
    if spec is not None and "plan" in spec.input_schema.get("properties", {}):
        payload = _resolve_plan_ref_payload(tool_id, payload, env=env, config=config)

    def operation(mark_started):
        kwargs = {
            "env": env,
            "config": config,
            "skip_capability": skip_capability,
            "mark_started": mark_started,
        }
        if cancel_event is not None:
            kwargs["cancel_event"] = cancel_event
        _, result = _execute_tool(tool_id, payload, **kwargs)
        return result

    effective_side_fx = False
    if spec is not None:
        _, _, action_side_fx, _ = registry.effective_policy(spec, payload)
        dry_run = isinstance(payload, dict) and payload.get("dryRun") is True
        unconfirmed_preview = registry.is_unconfirmed_preview(spec, payload)
        effective_side_fx = bool(
            action_side_fx and spec.business_side_effects
            and not dry_run and not unconfirmed_preview
        )

    result = controlled_action(
        tool_id, payload, operation, env=env, config=config,
        side_effects=effective_side_fx)
    return spec, result


def _execute_tool(tool_id, payload, *, env, config, skip_capability, mark_started, cancel_event=None):
    spec = registry.get(tool_id)
    if spec is None:
        raise errors.unknown_tool(tool_id)
    if spec.deprecated:
        raise errors.tool_deprecated(tool_id, spec.deprecated_reason, spec.replaced_by)
    reason = disabled_reason(spec, config, payload)
    if reason:
        raise errors.tool_disabled(tool_id, reason)
    missing_permission = permission_reason(spec, config, payload)
    if missing_permission:
        raise errors.permission_denied(tool_id, missing_permission,
                                       sorted(config.granted_permissions))
    if isinstance(payload, dict) and "plan" in spec.input_schema.get("properties", {}):
        if ("plan" in payload) == ("planRef" in payload):
            raise errors.invalid_input("必须且只能提供 plan 或 planRef 之一")
        if "planRef" in payload:
            from . import model_output
            payload = dict(payload)
            reference = payload.pop("planRef")
            payload["plan"] = model_output.resolve_plan_ref(
                reference, env=env, rulepack_version=config.rulepack_version, tool_id=tool_id)
    problems = schema.validate(payload, spec.input_schema)
    if problems:
        raise errors.invalid_input("工具输入不符合 Schema", details=problems)
    if spec.planned or (callable(spec.dynamic_planned) and spec.dynamic_planned()[0]):
        reason = spec.planned_reason or (spec.dynamic_planned()[0] and spec.dynamic_planned()[1]) or "未实现"
        raise errors.tool_not_implemented(tool_id, reason)
    if spec.requires_confirmation and spec.confirmation_mode == "always" and payload.get("confirm") is not True:
        raise errors.not_confirmed(tool_id)
    task_controls.authorize(spec, payload, env)
    document = None
    if not skip_capability and spec.requirements:
        document = config.document()
        checks = config.capability_checks(spec)
        overall = openapi.overall_status(checks)
        if overall == "unavailable":
            raise errors.capability_unavailable(tool_id, [check.to_dict() for check in checks])
        if overall == "incompatible":
            raise errors.capability_incompatible(tool_id, [check.to_dict() for check in checks])
    elif spec.requirements:
        try:
            document = config.document()
        except errors.ToolError:
            document = None
    _, _, _, needs_network = registry.effective_policy(spec, payload)
    client = _client_context(spec, env) if needs_network else None
    try:
        handler = registry.resolve_handler(spec)
    except (ImportError, AttributeError, ValueError):
        raise errors.tool_not_implemented(
            tool_id, "实现模块/函数缺失：" + (spec.handler_ref or "handler")) from None
    if not callable(handler):
        raise errors.tool_not_implemented(tool_id, "实现缺失：" + (spec.handler_ref or "handler"))
    context = ToolContext(
        client=client,
        document=document,
        openapi_sha256=config.openapi_sha256 if document is not None else "",
        rulepack_version=config.rulepack_version,
        target=client.target if client is not None else "",
        env=dict(env),
        rules=config.rules,
        disabled_tools=config.disabled,
        read_only_mode=config.read_only_mode,
        granted_permissions=config.granted_permissions,
        extras={"executorBudget": config.budget.report(include_identity=False)},
        cancel_event=cancel_event,
    )
    mark_started()
    try:
        result = handler(context, payload)
    finally:
        if not spec.read_only or spec.side_effects:
            from . import tools_query
            tools_query.invalidate_authors_cache()
    output_problems = schema.validate(result, spec.output_schema)
    if output_problems:
        raise errors.internal_error("工具输出不符合声明的 outputSchema",
                                    details=output_problems)
    return spec, result


def version_report(config: RuntimeConfig | None = None) -> dict:
    from . import versions

    config = config or load_config()
    return {
        "platformVersion": versions.PLATFORM_VERSION,
        "toolContractVersion": versions.TOOL_CONTRACT_VERSION,
        "rulepackVersion": config.rulepack_version,
        "rulepackSchemaVersion": config.rules.get("schemaVersion"),
        "planVersion": versions.PLAN_VERSION,
        "python": ".".join(str(part) for part in __import__("sys").version_info[:3]),
        "openapi": {
            "sha256": config.openapi_sha256,
            "pathCount": len(config.openapi_paths),
        },
    }


def tool_listing(config: RuntimeConfig | None = None) -> dict:
    config = config or load_config()
    document = config.document()
    tools = []
    for spec in registry.TOOLS:
        tools.append(registry.tool_summary(spec, document, disabled_reason(spec, config)))
    return {
        "platformVersion": _platform_version(),
        "toolContractVersion": registry.contracts_version(),
        "rulepackVersion": config.rulepack_version,
        "openapi": {"sha256": config.openapi_sha256, "pathCount": len(config.openapi_paths)},
        "permissions": registry.PERMISSIONS,
        "domains": list(registry.DOMAINS),
        "discovery": {
            "guide": "guide",
            "readRef": "read_ref",
            "note": "两层漏斗入口：按场景先调 guide(scene) 取 ≤2KB 精简作战清单；大结果与图片用 read_ref 续读。",
        },
        "tools": tools,
        "disabledTools": sorted(config.disabled),
        "readOnlyMode": config.read_only_mode,
    }


def _platform_version() -> str:
    return versions.PLATFORM_VERSION
