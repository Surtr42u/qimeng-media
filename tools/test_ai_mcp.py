"""MCP stdio 适配器回归：两个独立合成客户端 + 协议错误/超时/取消/脱敏。

不启动真实 AI 客户端；仅在本机用 JSON-RPC 文本流与 stub HTTP 验证协议兼容。
Codex/Claude 等真实客户端接入未实测（见 README）。
"""
from __future__ import annotations

import io
import json
import threading
import time
import tempfile
import unittest
from pathlib import Path
from dataclasses import replace
from unittest.mock import patch
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer

from ai_maintenance import mcp_server, model_output, registry, tools_research, versions

TOKEN = "-".join(("synthetic", "mcp", "credential"))


class StubHandler(BaseHTTPRequestHandler):
    routes = {}

    def do_GET(self):
        status, payload = type(self).routes.get(self.path, (404, {"code": "NOT_FOUND"}))
        raw = json.dumps(payload, ensure_ascii=False).encode("utf-8")
        self.send_response(status)
        self.send_header("Content-Type", "application/json")
        self.send_header("Content-Length", str(len(raw)))
        self.end_headers()
        self.wfile.write(raw)

    def log_message(self, *args):
        pass


class SyntheticMcpClient:
    """合成客户端 A：完整 stdio 帧序列（initialize → initialized → list → call → ping）。"""

    def __init__(self, env):
        self.env = env
        self.stdout = io.StringIO()

    def run(self, messages):
        stdin = io.StringIO("".join(json.dumps(message, ensure_ascii=False) + "\n"
                                    for message in messages))
        server = mcp_server.McpServer(stdin=stdin, stdout=self.stdout, env=self.env)
        server.serve_forever()
        return [json.loads(line) for line in self.stdout.getvalue().splitlines() if line.strip()]


class DirectMcpClient:
    """合成客户端 B：直接逐条调用 handle_message（不同初始化序列与调用方式）。"""

    def __init__(self, env):
        self.server = mcp_server.McpServer(env=env)
        self.cancelled = set()

    def request(self, message):
        return self.server.handle_message(message, self.cancelled)


class McpProtocolTest(unittest.TestCase):
    def test_http_failure_keeps_status_server_code_and_redacts_token(self):
        path = "/api/v1/authors/synthetic-http-error/profile"
        StubHandler.routes[path] = (403, {"code": "FORBIDDEN_SCOPE", "message": TOKEN})
        client = DirectMcpClient(self.env())
        client.request({"jsonrpc": "2.0", "id": 1, "method": "initialize",
                        "params": {"protocolVersion": "2025-06-18"}})
        response = client.request({"jsonrpc": "2.0", "id": 2, "method": "tools/call",
                                   "params": {"name": "author.query",
                                              "arguments": {"authorId": "synthetic-http-error"}}})["result"]
        self.assertTrue(response["isError"])
        self.assertEqual(403, response["structuredContent"]["status"])
        self.assertEqual("FORBIDDEN_SCOPE", response["structuredContent"]["body"]["code"])
        self.assertNotIn(TOKEN, json.dumps(response))

    @classmethod
    def setUpClass(cls):
        cls.http = ThreadingHTTPServer(("127.0.0.1", 0), StubHandler)
        cls.http.daemon_threads = True
        cls.thread = threading.Thread(target=cls.http.serve_forever, daemon=True)
        cls.thread.start()
        cls.base = f"http://127.0.0.1:{cls.http.server_port}"

    @classmethod
    def tearDownClass(cls):
        cls.http.shutdown()
        cls.http.server_close()
        cls.thread.join(timeout=5)

    def env(self):
        return {"QIMENG_API_BASE": self.base, "QIMENG_API_TOKEN": TOKEN, "QIMENG_AI_GRANTED_PERMISSIONS": "all", "QIMENG_AI_MCP_DISCOVERY": "full"}

    def test_stdio_client_initializes_lists_and_calls_tools(self):
        responses = SyntheticMcpClient(self.env()).run([
            {"jsonrpc": "2.0", "id": 1, "method": "initialize",
             "params": {"protocolVersion": "2024-11-05", "capabilities": {},
                        "clientInfo": {"name": "synthetic-a", "version": "0.1"}}},
            {"jsonrpc": "2.0", "method": "notifications/initialized"},
            {"jsonrpc": "2.0", "id": 2, "method": "tools/list"},
            {"jsonrpc": "2.0", "id": 3, "method": "tools/call",
             "params": {"name": "guide", "arguments": {"scene": "overview"}}},
            {"jsonrpc": "2.0", "id": 4, "method": "ping"},
        ])
        self.assertEqual(4, len(responses))
        # tools/call 在独立线程执行，响应允许与 ping 乱序（JSON-RPC 以 id 匹配）；
        # 这里按 id 取响应，不依赖到达顺序。
        by_id = {response["id"]: response for response in responses}
        self.assertEqual({1, 2, 3, 4}, set(by_id))
        initialize, listing, call, ping = (by_id[1], by_id[2], by_id[3], by_id[4])
        self.assertEqual("2024-11-05", initialize["result"]["protocolVersion"])
        self.assertEqual("qimeng-ai-toolkit", initialize["result"]["serverInfo"]["name"])
        self.assertIn("tools", initialize["result"]["capabilities"])
        tool_names = [tool["name"] for tool in listing["result"]["tools"]]
        self.assertEqual([spec.id for spec in registry.TOOLS], tool_names)
        self.assertEqual(19, len(tool_names))
        upsert_tool = next(tool for tool in listing["result"]["tools"]
                           if tool["name"] == "author.upsert")
        self.assertEqual(registry.get("author.upsert").input_schema,
                         upsert_tool["inputSchema"])
        self.assertFalse(upsert_tool["annotations"]["readOnlyHint"])
        content = call["result"]["content"][0]
        self.assertEqual("text", content["type"])
        self.assertFalse(call["result"]["isError"])
        guide_result = call["result"]["structuredContent"]["result"]
        self.assertEqual("overview", guide_result["scene"])
        self.assertFalse(guide_result.get("truncated", False))
        self.assertLessEqual(
            len(json.dumps(guide_result, ensure_ascii=False, separators=(",", ":")).encode("utf-8")),
            2048,
        )

        # 大结果续读：通过 model_output 落盘后用 read_ref 分页续读。
        big_payload = {"markdown": "工具状态：" + ("合成长内容\n" * 600)}
        presented = model_output.present_result(
            "guide", big_payload, env=self.env(), rulepack_version=versions.RULEPACK_VERSION)
        self.assertTrue(presented["truncated"])
        self.assertIn("resultRef", presented)
        reader = DirectMcpClient(self.env())
        reader.request({"jsonrpc": "2.0", "id": 9, "method": "initialize",
                        "params": {"protocolVersion": "2025-06-18"}})
        markdown_parts = []
        cursor = None
        for index in range(100):
            arguments = {
                "ref": presented["resultRef"], "path": "/markdown", "limit": 500,
            }
            if cursor is not None:
                arguments["cursor"] = cursor
            read_call = reader.request({
                "jsonrpc": "2.0", "id": 10 + index, "method": "tools/call",
                "params": {"name": "read_ref", "arguments": arguments},
            })["result"]
            self.assertFalse(read_call["isError"], read_call)
            page = read_call["structuredContent"]["result"]
            self.assertLessEqual(
                len(json.dumps(page, ensure_ascii=True, separators=(",", ":")).encode("ascii")),
                model_output.MAX_PAGE_BYTES,
            )
            markdown_parts.append(page["value"])
            cursor = page["nextCursor"]
            if cursor is None:
                break
        else:
            self.fail("read_ref 未在 100 页内完成")
        self.assertIn("工具状态", "".join(markdown_parts))
        self.assertEqual({}, ping["result"])
        self.assertNotIn(TOKEN, json.dumps(responses, ensure_ascii=False))

    def test_direct_client_dispatch_and_protocol_errors(self):
        StubHandler.routes["/api/v1/healthz"] = (200, {"status": "alive"})
        StubHandler.routes["/api/v1/system/hash-backfill"] = (200, {"pending": 0, "done": 1})
        client = DirectMcpClient(self.env())
        initialized = client.request({"jsonrpc": "2.0", "id": 1, "method": "initialize",
                                      "params": {"protocolVersion": "2025-06-18"}})
        self.assertEqual("2025-06-18", initialized["result"]["protocolVersion"])
        called = client.request({"jsonrpc": "2.0", "id": 2, "method": "tools/call",
                                 "params": {"name": "health.check",
                                            "arguments": {"ready": False}}})
        health_res = called["result"]["structuredContent"]["result"]
        self.assertEqual({"status": "alive"}, health_res["service"])
        self.assertEqual("/api/v1/healthz", health_res["probe"])
        unknown_method = client.request({"jsonrpc": "2.0", "id": 3, "method": "no/such"})
        self.assertEqual(-32601, unknown_method["error"]["code"])
        unknown_tool = client.request({"jsonrpc": "2.0", "id": 4, "method": "tools/call",
                                       "params": {"name": "no.such.tool", "arguments": {}}})
        self.assertEqual(-32602, unknown_tool["error"]["code"])
        bad_arguments = client.request({"jsonrpc": "2.0", "id": 5, "method": "tools/call",
                                        "params": {"name": "health.check", "arguments": []}})
        self.assertEqual(-32602, bad_arguments["error"]["code"])
        invalid_schema = client.request({"jsonrpc": "2.0", "id": 6, "method": "tools/call",
                                         "params": {"name": "health.check",
                                                    "arguments": {"ready": "yes"}}})
        self.assertTrue(invalid_schema["result"]["isError"])
        self.assertEqual("INVALID_INPUT",
                         invalid_schema["result"]["structuredContent"]["error"])

    def test_write_tool_without_confirmation_is_error_result(self):
        StubHandler.routes["/api/v1/assets/asset-1"] = (
            200, {"id": "asset-1", "fileName": "a.jpg", "libraryId": "lib-1", "relPath": "a.jpg", "sizeBytes": 10},
        )
        client = DirectMcpClient(self.env())
        response = client.request({"jsonrpc": "2.0", "id": 1, "method": "tools/call",
                                   "params": {"name": "asset.trash",
                                              "arguments": {"action": "trash", "assetId": "asset-1", "confirm": False}}})
        self.assertTrue(response["result"]["isError"])
        self.assertEqual("CONFIRM_REQUIRED",
                         response["result"]["structuredContent"]["error"])
        invalid = client.request({"jsonrpc": "2.0", "id": 2, "method": "tools/call",
                                  "params": {"name": "author.upsert", "arguments": {}}})
        self.assertTrue(invalid["result"]["isError"])
        self.assertEqual("INVALID_INPUT",
                         invalid["result"]["structuredContent"]["error"])

    def test_unknown_protocol_version_falls_back_to_latest(self):
        client = DirectMcpClient(self.env())
        response = client.request({"jsonrpc": "2.0", "id": 1, "method": "initialize",
                                   "params": {"protocolVersion": "1999-01-01"}})
        self.assertEqual(mcp_server.PROTOCOL_VERSION, response["result"]["protocolVersion"])

    def test_parse_error_and_invalid_request(self):
        stdout = io.StringIO()
        server = mcp_server.McpServer(
            stdin=io.StringIO("not json\n" + json.dumps({"id": 1, "method": "ping"}) + "\n"),
            stdout=stdout, env=self.env())
        server.serve_forever()
        responses = [json.loads(line) for line in stdout.getvalue().splitlines() if line.strip()]
        self.assertEqual(-32700, responses[0]["error"]["code"])
        self.assertEqual(-32600, responses[1]["error"]["code"])

    def test_default_connection_can_call_tools_without_list_refresh(self):
        server = mcp_server.McpServer(env={}, stdout=io.StringIO(),
            execute=lambda name, args: (registry.get(name), {"items": [], "nextCursor": None}))
        before = server._tools_list()["tools"]
        self.assertIn("author.query", {tool["name"] for tool in before})
        self.assertFalse(server._initialize({})["capabilities"]["tools"]["listChanged"])
        response = server._tools_call(1, {"name": "author.query", "arguments": {}}, set())
        self.assertFalse(response["result"]["isError"])
        self.assertEqual(before, server._tools_list()["tools"])

    def test_default_deadline_covers_long_handler_and_explicit_limit_still_applies(self):
        original = registry.get("asset.ingest")
        spec = replace(original, timeout_seconds=.3)
        def execute(name, args):
            time.sleep(.12)
            return spec, {"status": "applied"}
        packet = {"jsonrpc": "2.0", "id": 1, "method": "tools/call",
                  "params": {"name": spec.id, "arguments": {"libraryId": "lib-1"}}}
        with patch.object(mcp_server, "DEFAULT_CALL_TIMEOUT_SECONDS", .02), \
             patch.object(mcp_server, "HANDLER_COMPLETION_GRACE_SECONDS", .01), \
             patch.object(registry, "get", return_value=spec):
            server = mcp_server.McpServer(env={}, execute=execute)
            self.assertFalse(server.handle_message(packet, set())["result"]["isError"])
            capped = mcp_server.McpServer(env={}, execute=execute, timeout_seconds=.02)
            failure = capped.handle_message(packet, set())["error"]
            self.assertEqual(mcp_server.CALL_TIMEOUT, failure["code"])
            self.assertTrue(failure["data"]["operationMayHaveCompleted"])

    def test_declared_research_budget_includes_completion_time(self):
        server = mcp_server.McpServer(env={})
        spec = registry.get("research.tool")
        self.assertGreater(server._call_timeout(spec, {"timeoutSeconds": 900}), 900)
        self.assertLess(server._call_timeout(spec, {"timeoutSeconds": 100000}), 100000)

    def test_research_script_failures_are_tool_errors_with_diagnostics(self):
        with tempfile.TemporaryDirectory() as directory:
            source = Path(directory) / "synthetic.mp4"
            source.write_bytes(b"synthetic input; subprocess is stubbed")
            server = mcp_server.McpServer(env={
                "QIMENG_AI_GRANTED_PERMISSIONS": "read,research",
                "QIMENG_AI_READ_ROOTS": directory, "QIMENG_AI_RESEARCH_DIR": directory})
            for code, status in ((0, "ok"), (1, "partial"), (2, "failed"), (124, "failed")):
                run = {"exitCode": code, "timedOut": code == 124, "elapsedMs": 1,
                       "stdout": b"", "stderr": b"synthetic diagnostic"}
                with patch.object(tools_research, "_execute", return_value=run):
                    response = server._tools_call(code, {"name": "research.tool",
                        "arguments": {"action": "media_probe", "files": [str(source)]}}, set())["result"]
                self.assertEqual(code != 0, response["isError"])
                self.assertEqual(response["structuredContent"]["status"],
                                 json.loads(response["content"][0]["text"])["status"])
                result = response["structuredContent"]["result"]
                self.assertEqual(status, result["status"])
                self.assertEqual(code, result["exitCode"])
                self.assertEqual(code == 124, result["summary"]["timedOut"])

    def test_tool_call_timeout(self):
        def slow_execute(tool_id, payload):
            time.sleep(0.3)
            return registry.get("guide"), {"ok": True}

        server = mcp_server.McpServer(env=self.env(), execute=slow_execute,
                                      timeout_seconds=0.05)
        response = server.handle_message(
            {"jsonrpc": "2.0", "id": 9, "method": "tools/call",
             "params": {"name": "guide", "arguments": {"scene": "overview"}}}, set())
        self.assertEqual(mcp_server.CALL_TIMEOUT, response["error"]["code"])
        self.assertFalse(response["error"]["data"]["operationMayHaveCompleted"])

    def test_tool_call_cancellation_is_best_effort(self):
        def slow_execute(tool_id, payload):
            time.sleep(0.4)
            return registry.get("guide"), {"ok": True}

        server = mcp_server.McpServer(env=self.env(), execute=slow_execute,
                                      timeout_seconds=5)
        cancelled = set()
        result = {}

        def run():
            result.update(server.handle_message(
                {"jsonrpc": "2.0", "id": 7, "method": "tools/call",
                 "params": {"name": "guide", "arguments": {"scene": "overview"}}}, cancelled))

        thread = threading.Thread(target=run)
        thread.start()
        time.sleep(0.1)
        server.handle_message(
            {"jsonrpc": "2.0", "method": mcp_server.CANCEL_REQUEST_METHOD,
             "params": {"requestId": 7}},
            cancelled,
        )
        thread.join(timeout=3)
        self.assertEqual(mcp_server.CALL_CANCELLED, result["error"]["code"])

    def test_stdio_processes_cancellation_while_call_in_flight(self):
        def slow_execute(tool_id, payload):
            time.sleep(0.5)
            return registry.get(tool_id), {"ok": True}

        class TimedStdin:
            def __init__(self, lines, delay):
                self.lines = lines
                self.delay = delay

            def __iter__(self):
                for line in self.lines:
                    time.sleep(self.delay)
                    yield line

        stdout = io.StringIO()
        stdin = TimedStdin([
            json.dumps({"jsonrpc": "2.0", "id": 7, "method": "tools/call",
                        "params": {"name": "guide", "arguments": {"scene": "overview"}}}) + "\n",
            json.dumps({"jsonrpc": "2.0", "method": "notifications/cancelled",
                        "params": {"requestId": 7}}) + "\n",
        ], delay=0.05)
        server = mcp_server.McpServer(stdin=stdin, stdout=stdout, env=self.env(),
                                      execute=slow_execute, timeout_seconds=2)
        started = time.monotonic()
        server.serve_forever()
        elapsed = time.monotonic() - started
        responses = [json.loads(line) for line in stdout.getvalue().splitlines() if line.strip()]
        self.assertEqual(1, len(responses))
        self.assertEqual(mcp_server.CALL_CANCELLED, responses[0]["error"]["code"])
        # 取消通知在 0.5s 的调用结束前就被处理（否则要等满调用耗时）
        self.assertLess(elapsed, 0.4)

    def test_side_effect_tool_cancellation_waits_for_real_result(self):
        def slow_execute(tool_id, payload):
            time.sleep(0.25)
            return registry.get(tool_id), {"status": "applied"}

        class TimedStdin:
            def __init__(self, lines, delay):
                self.lines = lines
                self.delay = delay

            def __iter__(self):
                for line in self.lines:
                    time.sleep(self.delay)
                    yield line

        stdout = io.StringIO()
        stdin = TimedStdin([
            json.dumps({"jsonrpc": "2.0", "id": 8, "method": "tools/call",
                        "params": {"name": "asset.organize", "arguments": {}}}) + "\n",
            json.dumps({"jsonrpc": "2.0", "method": "notifications/cancelled",
                        "params": {"requestId": 8}}) + "\n",
        ], delay=0.03)
        server = mcp_server.McpServer(stdin=stdin, stdout=stdout, env=self.env(),
                                      execute=slow_execute, timeout_seconds=2)
        started = time.monotonic()
        server.serve_forever()
        elapsed = time.monotonic() - started
        responses = [json.loads(line) for line in stdout.getvalue().splitlines() if line.strip()]
        self.assertEqual(1, len(responses))
        # 有副作用工具不提前返回“已取消”，而是等待真实结果（避免调用方误以为未执行）
        self.assertNotIn("error", responses[0])
        self.assertEqual("ok", responses[0]["result"]["structuredContent"]["status"])
        self.assertGreaterEqual(elapsed, 0.2)

    def test_side_effect_tool_calls_are_serialized(self):
        guard = threading.Lock()
        state = {"active": 0, "max": 0}

        def slow_execute(tool_id, payload):
            with guard:
                state["active"] += 1
                state["max"] = max(state["max"], state["active"])
            time.sleep(0.15)
            with guard:
                state["active"] -= 1
            return registry.get(tool_id), {"status": "applied"}

        stdout = io.StringIO()
        stdin = io.StringIO(
            json.dumps({"jsonrpc": "2.0", "id": 11, "method": "tools/call",
                        "params": {"name": "asset.organize", "arguments": {}}}) + "\n" +
            json.dumps({"jsonrpc": "2.0", "id": 12, "method": "tools/call",
                        "params": {"name": "asset.organize", "arguments": {}}}) + "\n")
        server = mcp_server.McpServer(stdin=stdin, stdout=stdout, env=self.env(),
                                      execute=slow_execute, timeout_seconds=5)
        server.serve_forever()
        responses = [json.loads(line) for line in stdout.getvalue().splitlines() if line.strip()]
        self.assertEqual(2, len(responses))
        for response in responses:
            self.assertEqual("ok", response["result"]["structuredContent"]["status"])
        # 两个有副作用调用不能重叠执行（写工具全局串行）
        self.assertEqual(1, state["max"])

    def test_same_dispatch_as_cli(self):
        StubHandler.routes["/api/v1/healthz"] = (200, {"status": "alive"})
        env = self.env()
        from ai_maintenance import execution
        _spec, cli_result = execution.execute_tool("health.check", {}, env=env,
                                                   config=execution.load_config(env))
        client = DirectMcpClient(env)
        response = client.request({"jsonrpc": "2.0", "id": 1, "method": "tools/call",
                                   "params": {"name": "health.check", "arguments": {}}})
        self.assertEqual(cli_result, response["result"]["structuredContent"]["result"])
        self.assertNotIn(TOKEN, json.dumps(response, ensure_ascii=False))

    def test_queued_write_tool_timeout_aborts_before_execution(self):
        first_started = threading.Event()
        release_first = threading.Event()
        calls: list[str] = []
        calls_lock = threading.Lock()

        def execute(tool_id, payload):
            tag = str(payload.get("targetDirectory") or "first")
            with calls_lock:
                calls.append(tag)
            if tag == "first":
                first_started.set()
                release_first.wait(timeout=2.0)
            return registry.get(tool_id), {"status": "applied"}

        server = mcp_server.McpServer(env=self.env(), execute=execute, timeout_seconds=0.15)
        first_resp: list[dict] = []

        def run_first():
            first_resp.append(server.handle_message(
                {"jsonrpc": "2.0", "id": 101, "method": "tools/call",
                 "params": {"name": "asset.organize", "arguments": {"targetDirectory": "first"}}},
                set(),
            ))

        t1 = threading.Thread(target=run_first)
        t1.start()
        self.assertTrue(first_started.wait(timeout=1.0))

        # 第二个写操作在 _write_tool_lock 上排队超时：必须明确标记 operationMayHaveCompleted=False，
        # 且在首个写操作释放锁后绝不能静默执行。
        second_resp = server.handle_message(
            {"jsonrpc": "2.0", "id": 102, "method": "tools/call",
             "params": {"name": "asset.organize", "arguments": {"targetDirectory": "second"}}},
            set(),
        )
        self.assertEqual(mcp_server.CALL_TIMEOUT, second_resp["error"]["code"])
        self.assertFalse(second_resp["error"]["data"]["operationMayHaveCompleted"])

        release_first.set()
        t1.join(timeout=2.0)
        time.sleep(0.05)
        self.assertEqual(["first"], calls)
        self.assertEqual(mcp_server.CALL_TIMEOUT, first_resp[0]["error"]["code"])
        self.assertTrue(first_resp[0]["error"]["data"]["operationMayHaveCompleted"])

    def test_runtime_config_load_openapi_is_thread_safe_and_complete(self):
        from ai_maintenance import execution, openapi
        config = execution.load_config(self.env())
        parse_count = 0
        parse_lock = threading.Lock()
        real_parse = openapi.parse_file

        def counting_parse(path):
            nonlocal parse_count
            time.sleep(0.02)
            with parse_lock:
                parse_count += 1
            return real_parse(path)

        barrier = threading.Barrier(6)
        results: list[tuple[str, int]] = []
        res_lock = threading.Lock()

        def worker():
            barrier.wait()
            sha = config.openapi_sha256
            count = len(config.openapi_paths)
            with res_lock:
                results.append((sha, count))

        with patch.object(openapi, "parse_file", side_effect=counting_parse):
            threads = [threading.Thread(target=worker) for _ in range(6)]
            for t in threads:
                t.start()
            for t in threads:
                t.join(timeout=5.0)
        self.assertEqual(1, parse_count)
        self.assertEqual(6, len(results))
        self.assertTrue(all(sha and count > 0 for sha, count in results))

    def test_tools_list_is_lazy_and_skips_openapi_parse(self):
        server = mcp_server.McpServer(env=self.env())
        config = server._load_config()
        with patch.object(config, "document", side_effect=AssertionError("tools/list must not parse OpenAPI")):
            listing = server._tools_list()
        self.assertGreater(len(listing["tools"]), 0)
        self.assertIsNone(config._document)

    def test_decode_json_redacted_fast_path_and_escape_safety(self):
        from ai_maintenance import client as http_client
        marker = "aaabbbccc"
        clean_raw = json.dumps({"items": [{"name": "ok"}]}).encode("utf-8")
        with patch.object(http_client, "redact", wraps=http_client.redact) as mock_redact:
            self.assertEqual({"items": [{"name": "ok"}]}, http_client._decode_json_redacted(clean_raw, marker))
            mock_redact.assert_not_called()

        leaked_raw = json.dumps({"error": f"bad {marker}"}).encode("utf-8")
        self.assertEqual({"error": "bad <redacted>"}, http_client._decode_json_redacted(leaked_raw, marker))

        escaped_raw = b'{"error": "\\u0061aabbbccc"}'
        self.assertEqual({"error": "<redacted>"}, http_client._decode_json_redacted(escaped_raw, marker))

    def test_authors_cache_reuses_within_ttl_and_invalidates_on_write(self):
        from types import SimpleNamespace
        from ai_maintenance import tools_query
        tools_query.invalidate_authors_cache()
        calls: list[str] = []

        class StubClient:
            base = "http://127.0.0.1:8420"
            token = "demo"

            def get(self, path):
                calls.append(path)
                if path == "/api/v1/authors":
                    return [{"id": "a1", "type": "regular", "displayName": "Alice"}]
                return {"authorId": "a1"}

        ctx = SimpleNamespace(client=StubClient())
        tools_query._author_detail(ctx, "a1", include_sources=False)
        tools_query._author_detail(ctx, "a1", include_sources=False)
        self.assertEqual(1, calls.count("/api/v1/authors"))

        tools_query.invalidate_authors_cache()
        tools_query._author_detail(ctx, "a1", include_sources=False)
        self.assertEqual(2, calls.count("/api/v1/authors"))
        tools_query.invalidate_authors_cache()


if __name__ == "__main__":
    unittest.main()
