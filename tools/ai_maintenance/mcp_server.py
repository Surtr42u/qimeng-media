"""MCP stdio 适配器（JSON-RPC 2.0 最小可用子集，标准库）。

与 CLI 共用同一注册表与 execution.execute_tool：工具发现、输入 Schema、
确认与错误语义完全一致；不注册 shell/任意 Python/任意文件执行工具，也
不新增写入通道。管理员 token 只由进程环境继承，工具参数中不允许出现 token，
任何响应/错误都不回显 token。

支持的方法：
- initialize：返回 protocolVersion/capabilities/serverInfo；
- notifications/initialized：无响应通知；
- ping：返回空结果；
- tools/list：从注册表导出 name/description/inputSchema；
- tools/call：dispatch 到注册表；结果以 content[0].text（结构化 JSON 文本）
  + structuredContent + isError 返回；工具调用有超时（默认至少120s，并覆盖声明的工具执行预算，可用
  QIMENG_AI_MCP_TIMEOUT 覆盖）并尽力响应 notifications/cancelled；
- 收到 tools/call 后由独立线程执行，主循环继续读取 stdin，因此调用期间仍能
  及时处理取消/初始化等通知；有副作用工具被取消时不提前返回（避免“已取消”
  与实际继续写入的不确定状态），只读工具可立即返回 -32800；
- 其他方法：-32601 Method not found；非法参数/未知工具：-32602。

默认full提供稳定完整工具清单；显式lazy时从发现工具开始，context/describe/recipe
成功后发布相关工具。lazy要求宿主刷新列表；实际 token/费用仍须
宿主遥测，不能由 JSON 字节推算。领域过滤时始终保留安全发现元工具（`guide`、`read_ref`、`files.browse`、`health.check`），
`tools/list` 与 `tools/call` 使用同一可见集合，不扩大任何执行权限。
"""
from __future__ import annotations

import json
import math
import os
import sys
import threading
import time

if __package__ in (None, ""):  # 支持 python tools/ai_maintenance/mcp_server.py 直接运行
    from pathlib import Path

    sys.path.insert(0, str(Path(__file__).resolve().parents[1]))
    __package__ = "ai_maintenance"

from . import client as http_client
from . import errors, execution, registry, model_output, versions

SERVER_NAME = "qimeng-ai-toolkit"
SERVER_VERSION = versions.PLATFORM_VERSION
PROTOCOL_VERSION = "2025-06-18"
SUPPORTED_PROTOCOL_VERSIONS = ("2024-11-05", "2025-03-26", "2025-06-18")
DEFAULT_CALL_TIMEOUT_SECONDS = 120.0
# Research cleanup can wait 10s for process exit and two 5s pipe pumps; leave 5s
# for output collection as well, rather than timing out while cleanup runs.
HANDLER_COMPLETION_GRACE_SECONDS = 25.0
CANCEL_REQUEST_METHOD = "notifications/cancelled"
INITIALIZED_NOTIFICATION = "notifications/initialized"
# 领域过滤下始终保留的安全发现元工具（只读、纯发现）：不因领域白名单隐藏，
# 否则客户端无法读取导游、续读引用、浏览授权存储根或做健康自检；它们不扩大执行权限。
DISCOVERY_META_TOOLS = frozenset({"guide", "read_ref", "files.browse", "health.check"})

PARSE_ERROR = -32700
INVALID_REQUEST = -32600
METHOD_NOT_FOUND = -32601
INVALID_PARAMS = -32602
INTERNAL_ERROR = -32603
CALL_TIMEOUT = -32001
CALL_CANCELLED = -32800


def _log(message: str) -> None:
    # 协议消息只走 stdout；诊断信息走 stderr，且不得包含 token/载荷正文。
    sys.stderr.write(message.rstrip() + "\n")


def _error_response(request_id, code: int, message: str, data=None) -> dict:
    error = {"code": code, "message": message}
    if data is not None:
        error["data"] = data
    return {"jsonrpc": "2.0", "id": request_id, "error": error}


def _result_response(request_id, result) -> dict:
    return {"jsonrpc": "2.0", "id": request_id, "result": result}


def _mcp_input_schema(node):
    """将含 JSON Schema 联合类型（type: [...]）或无 items 数组的节点投影为单类型 Schema。

    保持运行时 schema.validate 完整兼容，同时确保 Gemini/Antigravity 等 OpenAPI 3.0
    子集宿主能稳定解析全部工具声明。
    """
    if not isinstance(node, dict):
        return node
    out: dict = {}
    for key, value in node.items():
        if key == "properties" and isinstance(value, dict):
            out[key] = {prop_k: _mcp_input_schema(prop_v) for prop_k, prop_v in value.items()}
        elif key == "items" and isinstance(value, dict):
            out[key] = _mcp_input_schema(value)
        elif key == "additionalProperties" and isinstance(value, dict):
            out[key] = _mcp_input_schema(value)
        else:
            out[key] = value
    raw_type = out.get("type")
    if isinstance(raw_type, list):
        non_null = [t for t in raw_type if isinstance(t, str) and t != "null"]
        if "array" in non_null:
            out["type"] = "array"
            out.setdefault("items", {"type": "string"})
        elif "string" in non_null:
            out["type"] = "string"
        elif non_null:
            out["type"] = non_null[0]
        else:
            out["type"] = "string"
    if out.get("type") == "array" and "items" not in out:
        out["items"] = {"type": "string"}
    return out


_MCP_INPUT_SCHEMA_CACHE: dict[str, dict] = {}
_MCP_INPUT_SCHEMA_CACHE_LOCK = threading.Lock()


def _cached_mcp_input_schema(spec: registry.ToolSpec) -> dict:
    with _MCP_INPUT_SCHEMA_CACHE_LOCK:
        cached = _MCP_INPUT_SCHEMA_CACHE.get(spec.id)
        if cached is not None:
            return cached
        projected = _mcp_input_schema(spec.input_schema)
        _MCP_INPUT_SCHEMA_CACHE[spec.id] = projected
        return projected


def _tool_descriptor(spec: registry.ToolSpec, document, *,
                     granted_permissions=None, env=None) -> dict:
    # Phase 5 D-18 / Wave 3：遵守 ADR-0056 保留 _meta.domain 分组字段，仅高危工具附加 requiresConfirmation。
    # annotations 精准区分破坏性操作：仅需 confirm=true 的删除/不可逆合并标 destructiveHint=True，
    # 避免普通入库/改标签/查询在宿主 UI 频繁触发高危确认弹窗。
    annotations = {
        "readOnlyHint": spec.read_only,
        "destructiveHint": bool(spec.requires_confirmation),
        "idempotentHint": bool(spec.read_only),
    }
    meta: dict[str, object] = {"domain": spec.domain}
    if spec.requires_confirmation:
        meta["requiresConfirmation"] = True
    return {
        "name": spec.id,
        "description": spec.description,
        "inputSchema": _cached_mcp_input_schema(spec),
        "annotations": annotations,
        "_meta": meta,
    }


def _is_discovery_meta_tool(tool_id: str) -> bool:
    """安全发现元工具：guide / read_ref / files.browse / health.check（只读发现，不扩权）。"""
    return tool_id in DISCOVERY_META_TOOLS


class McpServer:
    """可注入 stdin/stdout/execute 的 MCP 服务实现，便于合成客户端测试。"""

    def __init__(self, stdin=None, stdout=None, env=None, execute=None, timeout_seconds=None):
        self.stdin = stdin or sys.stdin
        self.stdout = stdout or sys.stdout
        self.env = dict(os.environ if env is None else env)
        self._execute = execute or self._default_execute
        self.timeout_seconds = float(
            timeout_seconds if timeout_seconds is not None
            else self.env.get("QIMENG_AI_MCP_TIMEOUT", DEFAULT_CALL_TIMEOUT_SECONDS))
        if not math.isfinite(self.timeout_seconds) or self.timeout_seconds <= 0:
            raise errors.configuration_error("QIMENG_AI_MCP_TIMEOUT 必须是有限正数秒")
        self._explicit_timeout = timeout_seconds is not None or "QIMENG_AI_MCP_TIMEOUT" in self.env
        self.config = None
        self._config_lock = threading.Lock()
        self.discovery = self.env.get("QIMENG_AI_MCP_DISCOVERY", "full")
        if self.discovery not in ("lazy", "full"):
            raise errors.configuration_error("QIMENG_AI_MCP_DISCOVERY 必须为 lazy 或 full")
        self._published = {spec.id for spec in registry.TOOLS
                           if _is_discovery_meta_tool(spec.id)}
        self._publication_lock = threading.Lock()
        self._initialized = False
        # 写 stdout 与工具执行线程分离：调用期间主循环仍可处理取消通知。
        self._write_lock = threading.Lock()
        self._pending_calls: list[threading.Thread] = []
        self._shutdown_deadline = 0.0
        # 并发上限：主循环异步化后可能同时堆积多个 tools/call；默认 4，可用
        # QIMENG_AI_MCP_MAX_CONCURRENCY 调整。有副作用工具串行执行，避免两个
        # 写计划同时通过前置校验后并发落盘。
        try:
            max_concurrency = int(self.env.get("QIMENG_AI_MCP_MAX_CONCURRENCY", "4"))
        except ValueError:
            max_concurrency = 4
        self._call_slots = threading.Semaphore(max(1, min(max_concurrency, 32)))
        self._write_tool_lock = threading.Lock()
        self._cancel_cond = threading.Condition()

    # ---- 协议无关的辅助 ---------------------------------------------------- #

    def _load_config(self):
        with self._config_lock:
            if self.config is None:
                self.config = execution.load_config(self.env)
            return self.config

    def _default_execute(self, tool_id: str, payload: dict, *, cancel_event=None):
        return execution.execute_tool(
            tool_id, payload, env=self.env, config=self._load_config(),
            cancel_event=cancel_event,
        )

    def handle_message(self, message: dict, cancelled: set) -> dict | None:
        """处理一条 JSON-RPC 消息；通知返回 None。异常在内部转为错误响应。"""
        if not isinstance(message, dict) or message.get("jsonrpc") != "2.0":
            return _error_response(None, INVALID_REQUEST, "Invalid Request")
        method = message.get("method")
        request_id = message.get("id")
        is_notification = "id" not in message
        try:
            if method == CANCEL_REQUEST_METHOD:
                params = message.get("params") or {}
                cancel_id = params.get("requestId")
                if cancel_id is not None:
                    with self._cancel_cond:
                        cancelled.add(cancel_id)
                        self._cancel_cond.notify_all()
                return None
            if method == INITIALIZED_NOTIFICATION:
                self._initialized = True
                return None
            if is_notification:
                return None
            if method == "initialize":
                return _result_response(request_id, self._initialize(message.get("params") or {}))
            if method == "ping":
                return _result_response(request_id, {})
            if method == "tools/list":
                return _result_response(request_id, self._tools_list())
            if method == "tools/call":
                return self._tools_call(request_id, message.get("params") or {}, cancelled)
            return _error_response(request_id, METHOD_NOT_FOUND, f"Method not found: {method}")
        except errors.ToolError as exc:
            return _error_response(request_id, INVALID_PARAMS, exc.message, exc.to_dict())
        except Exception as exc:  # noqa: BLE001 - 协议层兜底，不输出敏感正文
            _log("internal error: " + type(exc).__name__)
            return _error_response(request_id, INTERNAL_ERROR, "Internal error")

    def _initialize(self, params: dict) -> dict:
        requested = params.get("protocolVersion")
        if requested in SUPPORTED_PROTOCOL_VERSIONS:
            version = requested
        else:
            version = PROTOCOL_VERSION
        self._initialized = True
        return {
            "protocolVersion": version,
            "capabilities": {"tools": {"listChanged": self.discovery == "lazy"}},
            "serverInfo": {"name": SERVER_NAME, "version": SERVER_VERSION},
            "instructions": (
                "绮梦影库 AI 工具平台（Phase 5 两层漏斗）。"
                "先调 guide(scene) 加载当前任务族的 ≤2KB 精简中文清单"
                "（overview/regular_ingest/cos_pack_ingest/x_cos_archive/av_library/"
                "external_tg_inbox/phone_inbox/subtitles/organize/duplicates/author）。"
                "动态查库用 library.manage(action='list')，禁止硬编码库 UUID 或本机路径。"
                "普通写支持 dryRun=true 预演后一步直执行；高危写（移回收站/合并重复/合并作者）必须 confirm=true。"
                "大结果 resultRef 或研究图片 artifactRef 用 read_ref 分页续读。"
                "不得在参数中放 token，严禁测试写入生产库。"
            ),
        }

    def _allowed_tools(self) -> list:
        """QIMENG_AI_MCP_DOMAINS 只暴露相关领域，减少 tools/list 与误调用面。

        安全发现元工具（guide / read_ref / files.browse / health.check）始终可见：
        它们仅用于只读发现与自检，不扩大执行权限；tools/list 与 tools/call 共用本方法。
        """
        raw = str(self.env.get("QIMENG_AI_MCP_DOMAINS", "")).strip()
        if not raw:
            return list(registry.TOOLS)
        allowed = {item.strip() for item in raw.split(",") if item.strip()}
        return [spec for spec in registry.TOOLS
                if spec.domain in allowed or _is_discovery_meta_tool(spec.id)]

    def _visible_tools(self) -> list:
        tools = self._allowed_tools()
        if self.discovery == "full":
            return tools
        with self._publication_lock:
            return [spec for spec in tools if spec.id in self._published]

    def _publish_discovered(self, tool_id, result):
        if self.discovery != "lazy" or not isinstance(result, dict):
            return
        ids = []
        if tool_id == "guide":
            ids = [item for item in result.get("tools", []) if isinstance(item, str)]
        elif tool_id == "platform.context":
            ids = [item.get("id") for item in result.get("tools", [])]
        elif tool_id == "platform.recipe":
            card = result.get("card") or {}
            ids = [item.get("action") for item in card.get("steps", [])]
        allowed = {spec.id for spec in self._allowed_tools()}
        with self._publication_lock:
            added = set(ids) & allowed - self._published
            self._published.update(added)
        if added:
            self._write({"jsonrpc": "2.0", "method": "notifications/tools/list_changed"})

    def _scope_discovery_result(self, tool_id, result):
        if tool_id not in ("platform.catalog", "platform.context") \
                or not isinstance(result, dict):
            return result
        if not self.env.get("QIMENG_AI_MCP_DOMAINS", "").strip():
            return result
        allowed = {spec.id for spec in self._allowed_tools()}

        def annotated(item):
            if not isinstance(item, dict):
                return item
            visible = item.get("id") in allowed
            projected = {**item, "exposedInConnection": visible}
            if not visible:
                projected.update(disabled=True, enabled=False,
                                 disabledReason="当前MCP领域配置未暴露此工具；目录可见不代表本连接可调用")
            return projected

        projected = dict(result)
        if isinstance(result.get("tools"), list):
            projected["tools"] = [annotated(item) for item in result["tools"]]
        if isinstance(result.get("tool"), dict):
            projected["tool"] = annotated(result["tool"])
        if isinstance(result.get("next"), list):
            projected["next"] = [name for name in result["next"] if name in allowed]
        return projected

    def _tools_list(self) -> dict:
        config = self._load_config()
        tools = []
        for spec in self._visible_tools():
            if spec.id in config.disabled:
                continue
            # 只读模式下不暴露纯写工具（kind=="write"），省 token 且避免模型误调；
            # mixed 工具（含只读动作）保留，其写动作仍由执行端 TOOL_DISABLED 拦截。
            if config.read_only_mode and spec.kind == "write":
                continue
            tools.append(_tool_descriptor(
                spec, None,
                granted_permissions=config.granted_permissions,
                env=self.env,
            ))
        return {"tools": tools}

    def _call_timeout(self, spec, arguments):
        if self._explicit_timeout:
            return self.timeout_seconds
        handler_timeout = spec.timeout_seconds
        declared = spec.input_schema.get("properties", {}).get("timeoutSeconds", {})
        requested = arguments.get("timeoutSeconds")
        if declared and type(requested) is int \
                and declared.get("minimum", 1) <= requested <= declared.get("maximum", 900):
            handler_timeout = max(handler_timeout, requested)
        return max(self.timeout_seconds, handler_timeout + HANDLER_COMPLETION_GRACE_SECONDS)

    def _tools_call(self, request_id, params: dict, cancelled: set) -> dict:
        name = params.get("name")
        arguments = params.get("arguments", {})
        if not isinstance(name, str) or not name:
            return _error_response(request_id, INVALID_PARAMS, "tools/call 缺少 name")
        if not isinstance(arguments, dict):
            return _error_response(request_id, INVALID_PARAMS, "arguments 必须是对象")
        with self._cancel_cond:
            if request_id in cancelled:
                cancelled.discard(request_id)
                return _error_response(request_id, CALL_CANCELLED, "Request cancelled")
        spec = registry.get(name)
        visible = {item.id for item in self._visible_tools()}
        if spec is None or name not in visible:
            return _error_response(request_id, INVALID_PARAMS,
                                   "Unknown tool: " + name)

        _, _, action_side_fx, _ = registry.effective_policy(spec, arguments)
        unconfirmed_preview = registry.is_unconfirmed_preview(spec, arguments)
        is_write_call = bool(
            action_side_fx and arguments.get("dryRun") is not True
            and not unconfirmed_preview
        )

        cancel_event = threading.Event()
        timed_out = threading.Event()
        started = threading.Event()
        result_holder: list[tuple[str, object]] = []

        def _publish(kind: str, payload) -> None:
            with self._cancel_cond:
                result_holder.append((kind, payload))
                self._cancel_cond.notify_all()

        def _invoke():
            if self._execute == self._default_execute:
                return self._default_execute(name, arguments, cancel_event=cancel_event)
            return self._execute(name, arguments)

        def worker():
            try:
                if is_write_call:
                    # 有副作用工具全局串行：异步 dispatch 后不允许两个写入同时落盘。
                    with self._write_tool_lock:
                        # 与主线程超时分支共用 _cancel_cond 线性化：排队期间若已超时，
                        # 立即放弃执行并保持 operationMayHaveCompleted=False。
                        with self._cancel_cond:
                            if timed_out.is_set():
                                result_holder.append(("aborted_timeout", None))
                                self._cancel_cond.notify_all()
                                return
                            started.set()
                        _publish("ok", _invoke())
                else:
                    _publish("ok", _invoke())
            except errors.ToolError as exc:
                _publish("tool_error", exc)
            except (http_client.HTTPStatusError, http_client.NetworkError, http_client.ResponseError) as exc:
                _publish("remote_error", exc)
            except Exception as exc:  # noqa: BLE001
                _publish("error", exc)

        thread = threading.Thread(target=worker, daemon=True, name="mcp-tool-call")
        thread.start()
        deadline = time.monotonic() + self._call_timeout(spec, arguments)
        cancel_noted = False
        with self._cancel_cond:
            while not result_holder:
                if request_id in cancelled:
                    if is_write_call:
                        if not cancel_noted:
                            _log("cancel ignored for side-effect tool: " + name)
                            cancel_noted = True
                    else:
                        cancel_event.set()
                        return _error_response(request_id, CALL_CANCELLED, "Request cancelled")
                remaining = deadline - time.monotonic()
                if remaining <= 0:
                    timed_out.set()
                    if not is_write_call:
                        cancel_event.set()
                    may_have_completed = bool(is_write_call and started.is_set())
                    _log("tool call timeout: " + name)
                    return _error_response(
                        request_id,
                        CALL_TIMEOUT,
                        "Tool call timed out: " + name,
                        {"operationMayHaveCompleted": may_have_completed,
                         "recovery": "按原操作ID回读结果，勿换ID或盲目重试。"},
                    )
                self._cancel_cond.wait(timeout=remaining)
            kind, payload = result_holder[0]
            cancelled.discard(request_id)
        thread.join(timeout=0.1)
        if kind == "aborted_timeout":
            return _error_response(
                request_id,
                CALL_TIMEOUT,
                "Tool call timed out: " + name,
                {"operationMayHaveCompleted": False,
                 "recovery": "按原操作ID回读结果，勿换ID或盲目重试。"},
            )
        if kind == "tool_error":
            return _result_response(request_id, _tool_error_result(payload))
        if kind == "remote_error":
            try:
                base = http_client.resolve_api_base(self.env)
            except http_client.ConfigError:
                base = ""
            target = http_client.target_label(base) if base else "unknown"
            if isinstance(payload, http_client.HTTPStatusError):
                body = payload.body
                failure = {"error": "http_error", "status": payload.status,
                           "body": body, "target": target}
                if isinstance(body, dict):
                    if body.get("code"):
                        failure["code"] = body.get("code")
                    details = body.get("details")
                    if isinstance(details, dict):
                        for key in ("detectedMediaType", "allowedMediaTypes", "suggestedLibraries"):
                            if key in details:
                                failure[key] = details[key]
            else:
                failure = {"error": payload.kind, "target": target}
            if getattr(payload, "operation_may_have_completed", False):
                failure["operationMayHaveCompleted"] = True
                failure["recovery"] = "按原操作ID回读，勿换ID或盲目重试。"
            else:
                next_action = getattr(payload, "next_action", "") or ""
                if next_action:
                    failure["nextAction"] = next_action
                else:
                    errors.attach_next_action(failure)
            return _result_response(request_id, _error_result(failure))
        if kind == "error":
            _log("tool failure: " + name + " " + type(payload).__name__)
            return _result_response(request_id, _tool_error_result(
                errors.internal_error("工具调用内部错误")))
        spec, result = payload
        result = errors.enrich_result_next_actions(result)
        result = self._scope_discovery_result(spec.id, result)
        self._publish_discovered(spec.id, result)
        is_error = isinstance(result, dict) and result.get("status") in ("partial", "failed")
        image_block = None
        if spec.id in ("read_ref", "platform.artifact.read") and isinstance(result, dict):
            # 图片内容走标准 MCP image content block；structuredContent/result 只保留
            # 元数据，避免把 base64 同时塞进文本与结构载荷。
            encoded = result.pop("imageBase64", None)
            if isinstance(encoded, str) and encoded:
                mime = result.get("mime")
                if isinstance(mime, str) and mime.startswith("image/"):
                    image_block = {"type": "image", "data": encoded, "mimeType": mime}
                    result["imageContentIncluded"] = True
                else:
                    result["imageContentOmitted"] = True
        try:
            result = model_output.present_result(
                spec.id, result, env=self.env,
                rulepack_version=self._load_config().rulepack_version)
            text = json.dumps({"tool": spec.id, "toolVersion": spec.version,
                               "status": "error" if is_error else "ok", "result": result},
                              ensure_ascii=False)
        except Exception as exc:  # presentation occurs after a handler may have written data
            if spec.side_effects or not spec.read_only:
                result = model_output.presentation_failure(
                    spec.id, payload[1], exc, payload=arguments, env=self.env)
                _log("result presentation failed after execution: " + spec.id + " "
                     + result["presentationErrorCode"])
                text = json.dumps({"tool": spec.id, "toolVersion": spec.version,
                                   "status": "error" if is_error else "ok", "result": result},
                                  ensure_ascii=False)
            elif isinstance(exc, errors.ToolError):
                return _result_response(request_id, _tool_error_result(exc))
            else:
                return _result_response(request_id, _tool_error_result(
                    errors.internal_error("工具结果无法安全呈现")))
        content = [{"type": "text", "text": text}]
        if image_block is not None:
            content.append(image_block)
        return _result_response(request_id, {
            "content": content,
            "structuredContent": {"tool": spec.id, "status": "error" if is_error else "ok",
                                  "result": result},
            "isError": bool(is_error),
        })

    # ---- stdio 主循环 ------------------------------------------------------ #

    def serve_forever(self) -> int:
        cancelled: set = set()

        def dispatch(message: dict, needs_slot: bool) -> None:
            if needs_slot:
                self._call_slots.acquire()
            try:
                try:
                    response = self.handle_message(message, cancelled)
                except Exception as exc:  # noqa: BLE001 - 线程内兜底，不让进程静默退出
                    _log("dispatch error: " + type(exc).__name__)
                    response = _error_response(
                        message.get("id") if isinstance(message, dict) else None,
                        INTERNAL_ERROR, "Internal error")
                if response is not None:
                    self._write(response)
            finally:
                if needs_slot:
                    self._call_slots.release()

        for line in self.stdin:
            line = line.strip()
            if not line:
                continue
            try:
                message = json.loads(line)
            except ValueError:
                self._write(_error_response(None, PARSE_ERROR, "Parse error"))
                continue
            is_async = (isinstance(message, dict)
                        and message.get("method") == "tools/call"
                        and "id" in message)
            if is_async:
                params = message.get("params") or {}
                name = params.get("name") if isinstance(params, dict) else None
                spec = registry.get(name) if isinstance(name, str) else None
                arguments = params.get("arguments", {}) if isinstance(params, dict) else {}
                if spec is not None and isinstance(arguments, dict):
                    self._shutdown_deadline = max(self._shutdown_deadline,
                        time.monotonic() + self._call_timeout(spec, arguments))
                # 工具调用独立线程执行，主循环不阻塞；notifications/cancelled 等
                # 通知在调用进行中即可被读取并写入共享 cancelled 集合。
                thread = threading.Thread(target=dispatch, args=(message, True),
                                          daemon=True, name="mcp-call-dispatch")
                thread.start()
                self._pending_calls.append(thread)
                self._pending_calls = [item for item in self._pending_calls if item.is_alive()]
            else:
                dispatch(message, False)
        # stdin 结束：给仍在执行的调用留出收尾/写出响应的机会（不无限等待）。
        deadline = max(time.monotonic() + max(1.0, self.timeout_seconds), self._shutdown_deadline)
        for thread in self._pending_calls:
            thread.join(timeout=max(0.0, deadline - time.monotonic()))
        return 0

    def _write(self, payload: dict) -> None:
        serialized = json.dumps(payload, ensure_ascii=False)
        with self._write_lock:
            self.stdout.write(serialized + "\n")
            self.stdout.flush()


def _tool_error_result(exc: errors.ToolError) -> dict:
    return _error_result(exc.to_dict())


def _error_result(payload: dict) -> dict:
    text = json.dumps(payload, ensure_ascii=False)
    return {
        "content": [{"type": "text", "text": text}],
        "structuredContent": payload,
        "isError": True,
    }


def main(argv=None) -> int:
    server = McpServer()
    return server.serve_forever()


if __name__ == "__main__":
    sys.exit(main())
