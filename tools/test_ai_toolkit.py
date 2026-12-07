"""R1-R3 工具核心回归：分块 OpenAPI、能力降级、注册表、计划与受控写入。

全部合成数据/临时目录/127.0.0.1 stub；不访问真实 8420 或外网。
"""
from __future__ import annotations

import contextlib
import io
import json
import os
import shutil
import tempfile
import threading
import unittest
import uuid
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from pathlib import Path
from unittest.mock import patch
from urllib import parse

from ai_maintenance import (cli, errors, execution, openapi, plans, registry, rulepack,
                           schema, tools_media)

ROOT = Path(__file__).resolve().parents[1]
OPENAPI = ROOT / "api" / "openapi.yaml"
RULES = ROOT / "tools" / "ai_maintenance" / "rules.json"
TOKEN = "-".join(("synthetic", "toolkit", "credential"))

_TEMP_ROOT = ROOT / "tools" / "ai_maintenance" / ".test-temp"
try:
    _TEMP_ROOT.mkdir(parents=True, exist_ok=True)
except OSError:
    _TEMP_ROOT = Path(tempfile.gettempdir())


@contextlib.contextmanager
def temp_dir():
    path = _TEMP_ROOT / ("toolkit-" + uuid.uuid4().hex)
    os.makedirs(path)
    try:
        yield path
    finally:
        shutil.rmtree(path, ignore_errors=True)


class StubHandler(BaseHTTPRequestHandler):
    routes = {}
    seen = []

    def do_GET(self):
        self._handle("GET")

    def do_POST(self):
        self._handle("POST")

    def do_PUT(self):
        self._handle("PUT")

    def do_DELETE(self):
        self._handle("DELETE")

    def _handle(self, method):
        try:
            length = int(self.headers.get("Content-Length") or 0)
        except ValueError:
            length = 0
        body = self.rfile.read(length) if length > 0 else b""
        parsed = parse.urlsplit(self.path)
        type(self).seen.append({"method": method, "path": parsed.path,
                                "query": parse.parse_qs(parsed.query), "body": body,
                                "authorization": self.headers.get("Authorization")})
        route = type(self).routes.get((method, parsed.path), (404, {"code": "NOT_FOUND"}))
        if isinstance(route, list):
            status, payload = route.pop(0) if len(route) > 1 else route[0]
        else:
            status, payload = route
        raw = payload if isinstance(payload, bytes) else json.dumps(payload, ensure_ascii=False).encode("utf-8")
        try:
            self.send_response(status)
            self.send_header("Content-Type", "application/json")
            self.send_header("Content-Length", str(len(raw)))
            self.end_headers()
            self.wfile.write(raw)
        except (BrokenPipeError, ConnectionResetError):
            pass

    def log_message(self, *args):
        pass


def profile(author_id="a1", revision=0, **changes):
    body = {"authorId": author_id, "revision": revision, "nickname": "", "biography": "",
            "avatarUrl": "", "homepageUrl": "", "evidenceUrls": [], "status": "empty",
            "autoRefresh": False, "feedUrl": "", "trackUpdates": False,
            "candidate": {}, "updates": []}
    body.update(changes)
    return body


AUTHOR = {"id": "a1", "displayName": "Synthetic Author", "type": "regular", "fileCount": 0}


class StubServerTest(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        cls.server = ThreadingHTTPServer(("127.0.0.1", 0), StubHandler)
        cls.server.daemon_threads = True
        cls.thread = threading.Thread(target=cls.server.serve_forever, daemon=True)
        cls.thread.start()
        cls.base = f"http://127.0.0.1:{cls.server.server_port}"

    @classmethod
    def tearDownClass(cls):
        cls.server.shutdown()
        cls.server.server_close()
        cls.thread.join(timeout=5)

    def setUp(self):
        StubHandler.routes = {}
        StubHandler.seen = []

    def env(self):
        return {"QIMENG_API_BASE": self.base, "QIMENG_API_TOKEN": TOKEN, "QIMENG_AI_GRANTED_PERMISSIONS": "all", "QIMENG_AI_MCP_DISCOVERY": "full"}

    def config(self, **extra_env):
        env = dict(self.env(), **extra_env)
        return execution.load_config(env)

    def call(self, tool_id, payload, config=None):
        return execution.execute_tool(tool_id, payload, env=self.env(),
                                      config=config or self.config())


# --------------------------------------------------------------------------- #
# 分块 OpenAPI 解析与能力降级
# --------------------------------------------------------------------------- #

SYNTHETIC_OPENAPI = """openapi: 3.0.3
paths:
  /api/v1/authors/{authorId}/profile:
    parameters:
      - { name: authorId, in: path, required: true, schema: { type: string } }
    get:
      summary: read profile
      responses:
        "200": { description: OK }
    put:
      summary: write profile
      description: |
        这段描述里可能出现 /api/v1/fake/path: 与 requestBody: 字样，必须被跳过。
      requestBody:
        required: true
        content:
          application/json:
            schema: { $ref: "#/components/schemas/CreatorProfileWrite" }
      responses:
        "200": { description: OK }
  /api/v1/authors:
    get:
      summary: list authors
      parameters:
        - { name: limit, in: query, required: false, schema: { type: integer } }
      responses:
        "200": { description: OK }
    post:
      requestBody:
        required: true
        content:
          application/json:
            schema:
              type: object
              required: [displayName]
              properties:
                displayName: { type: string }
      responses:
        "200": { description: OK }
components:
  parameters:
    AuthorId: { name: authorId, in: path, required: true, schema: { type: string } }
  schemas:
    CreatorProfileWrite:
      type: object
      required: [revision, nickname]
      properties:
        revision: { type: integer }
        nickname: { type: string }
    Error:
      type: object
      required: [code, message]
      properties:
        code: { type: string }
        message: { type: string }
"""


class OpenApiParserTest(unittest.TestCase):
    def test_block_parser_locates_paths_methods_request_body_and_parameters(self):
        document = openapi.parse(SYNTHETIC_OPENAPI)
        self.assertEqual(["/api/v1/authors", "/api/v1/authors/{authorId}/profile"],
                         document.paths())
        operation = document.operation("/api/v1/authors/{authorId}/profile", "PUT")
        self.assertIsNotNone(operation)
        self.assertEqual("CreatorProfileWrite", operation.request_body.schema_ref)
        self.assertTrue(operation.request_body.required)
        parameters = {item.name for item in operation.parameters}
        self.assertIn("authorId", parameters)
        schema = document.schemas["CreatorProfileWrite"]
        self.assertEqual(("revision", "nickname"), schema.required)
        self.assertIn("nickname", schema.properties)
        inline = document.operation("/api/v1/authors", "POST").request_body
        self.assertEqual(("displayName",), inline.inline_required)

    def test_description_block_scalars_do_not_create_fake_paths(self):
        document = openapi.parse(SYNTHETIC_OPENAPI)
        self.assertNotIn("/api/v1/fake/path", document.operations)

    def test_requirement_check_reports_missing_method_schema_and_fields(self):
        document = openapi.parse(SYNTHETIC_OPENAPI)
        ok = openapi.ApiRequirement("/api/v1/authors/{authorId}/profile", "PUT",
                                    request_schema="CreatorProfileWrite",
                                    required_body_fields=("revision", "nickname"),
                                    body_required=True)
        self.assertEqual("supported", openapi.check_requirement(document, ok).status)
        missing_method = openapi.ApiRequirement("/api/v1/authors/{authorId}/profile", "DELETE")
        self.assertEqual("method_not_in_openapi",
                         openapi.check_requirement(document, missing_method).code)
        missing_path = openapi.ApiRequirement("/api/v1/does-not-exist", "GET")
        self.assertEqual("endpoint_not_in_openapi",
                         openapi.check_requirement(document, missing_path).code)
        missing_field = openapi.ApiRequirement("/api/v1/authors/{authorId}/profile", "PUT",
                                               request_schema="CreatorProfileWrite",
                                               required_body_fields=("avatarUrl",),
                                               body_required=True)
        self.assertEqual("required_field_missing",
                         openapi.check_requirement(document, missing_field).code)
        wrong_schema = openapi.ApiRequirement("/api/v1/authors/{authorId}/profile", "PUT",
                                              request_schema="Error",
                                              body_required=True)
        self.assertEqual("request_schema_mismatch",
                         openapi.check_requirement(document, wrong_schema).code)
        missing_schema = openapi.ApiRequirement("/api/v1/authors/{authorId}/profile", "PUT",
                                                request_schema="NoSuchSchema",
                                                body_required=True)
        self.assertEqual("request_schema_missing",
                         openapi.check_requirement(document, missing_schema).code)


class CapabilityTest(unittest.TestCase):
    def test_synthetic_document_only_degrades_tools_that_depend_on_missing_capability(self):
        document = openapi.parse(SYNTHETIC_OPENAPI)
        author_upsert = registry.get("author.upsert")
        library_manage = registry.get("library.manage")
        author_query = registry.get("author.query")
        self.assertEqual("unavailable", registry.tool_status(author_upsert, document)["status"])
        self.assertEqual("unavailable", registry.tool_status(library_manage, document)["status"])
        self.assertEqual("supported", registry.tool_status(author_query, document)["status"])

    def test_real_openapi_keeps_implemented_tools_supported(self):
        document, _raw = openapi.parse_file(OPENAPI)
        self.assertEqual(19, len(registry.TOOLS))
        for spec in registry.TOOLS:
            self.assertEqual("supported", registry.tool_status(spec, document)["status"], spec.id)


class RulepackTest(unittest.TestCase):
    def test_version_separation_and_stability(self):
        first = rulepack.build_rulepack()
        second = rulepack.build_rulepack()
        self.assertEqual(first["platformVersion"], "3.0.0")
        self.assertEqual(first["toolContractVersion"], "4.0.0")
        self.assertEqual(first["rulepackVersion"], "2026-12-06.1")
        self.assertNotEqual(first["platformVersion"], first["rulepackVersion"])
        self.assertEqual(rulepack.dumps_pack(first), rulepack.dumps_pack(second))
        self.assertEqual(len(first["tools"]), len(registry.TOOLS))

    def test_rule_source_version_drift_is_rejected(self):
        with temp_dir() as directory:
            rules = json.loads(RULES.read_text(encoding="utf-8"))
            rules["platform"]["toolContractVersion"] = "9.9.9"
            path = directory / "rules.json"
            path.write_text(json.dumps(rules, ensure_ascii=False), encoding="utf-8")
            with self.assertRaisesRegex(rulepack.RulepackError, "toolContractVersion"):
                rulepack.load_rules(path)

    def test_unrelated_openapi_bytes_change_keeps_tools_and_only_source_hash_moves(self):
        with temp_dir() as directory:
            path = directory / "openapi.yaml"
            path.write_bytes(OPENAPI.read_bytes())
            first = rulepack.build_rulepack(openapi_path=path)
            path.write_bytes(path.read_bytes() + b"\n# synthetic unrelated comment\n")
            second = rulepack.build_rulepack(openapi_path=path)
        self.assertNotEqual(first["openapiSha256"], second["openapiSha256"])
        first_status = {tool["id"]: tool["status"] for tool in first["tools"]}
        second_status = {tool["id"]: tool["status"] for tool in second["tools"]}
        self.assertEqual(first_status, second_status)
        self.assertTrue(all(status == "supported" for status in second_status.values()))

    def test_missing_endpoint_only_degrades_dependent_tools(self):
        with temp_dir() as directory:
            path = directory / "openapi.yaml"
            text = OPENAPI.read_text(encoding="utf-8").replace(
                "/api/v1/assets/batch-organize:", "/api/v1/assets/removed-organize:", 1)
            path.write_text(text, encoding="utf-8")
            pack = rulepack.build_rulepack(openapi_path=path)
        statuses = {tool["id"]: tool["status"] for tool in pack["tools"]}
        self.assertEqual("unavailable", statuses["asset.organize"])
        self.assertEqual("supported", statuses["asset.query"])
        self.assertEqual("supported", statuses["author.upsert"])


# --------------------------------------------------------------------------- #
# 注册表 / Schema / 禁用
# --------------------------------------------------------------------------- #

class RegistryTest(StubServerTest):
    def test_listing_exposes_contract_and_schema(self):
        listing = execution.tool_listing(self.config())
        self.assertEqual("3.0.0", listing["platformVersion"])
        self.assertEqual("4.0.0", listing["toolContractVersion"])
        by_id = {tool["id"]: tool for tool in listing["tools"]}
        self.assertEqual(set(by_id), set(registry.tool_ids()))
        sample = by_id["author.upsert"]
        for key in ("version", "status", "permission", "readOnly", "sideEffects",
                    "requiresConfirmation", "timeoutSeconds", "inputSchema",
                    "outputSchema", "errorCodes", "checks"):
            self.assertIn(key, sample)
        self.assertFalse(sample["readOnly"])
        self.assertTrue(sample["sideEffects"])
        self.assertTrue(sample["requiresConfirmation"])
        self.assertEqual("object", sample["inputSchema"]["type"])
        self.assertEqual("object", by_id["guide"]["inputSchema"]["type"])

    def test_disable_by_environment_and_rules(self):
        config = self.config(QIMENG_AI_DISABLED_TOOLS="library.manage")
        listing = execution.tool_listing(config)
        entry = next(tool for tool in listing["tools"] if tool["id"] == "library.manage")
        self.assertFalse(entry["enabled"])
        self.assertIn("禁用", entry["disabledReason"])
        with self.assertRaises(errors.ToolError) as caught:
            self.call("library.manage", {"action": "list"}, config=config)
        self.assertEqual("TOOL_DISABLED", caught.exception.code)
        with self.assertRaisesRegex(errors.ToolError, "未知工具"):
            execution.load_config(dict(self.env(), QIMENG_AI_DISABLED_TOOLS="no.such.tool"))

    def test_readonly_mode_blocks_side_effects_but_allows_reads(self):
        config = self.config(QIMENG_AI_READONLY="1")
        with self.assertRaises(errors.ToolError) as caught:
            self.call("author.upsert", {"action": "create", "displayName": "x"}, config=config)
        self.assertEqual("TOOL_DISABLED", caught.exception.code)
        StubHandler.routes[("GET", "/api/v1/healthz")] = (200, {"status": "alive"})
        StubHandler.routes[("GET", "/api/v1/system/hash-backfill")] = (200, {"pending": 0})
        _spec, result = execution.execute_tool("health.check", {}, env=self.env(), config=config)
        self.assertEqual({"status": "alive"}, result["service"])

    def test_rules_file_disabled_list(self):
        with temp_dir() as directory:
            rules = json.loads(RULES.read_text(encoding="utf-8"))
            rules["toolConfig"]["disabled"] = ["author.upsert"]
            path = directory / "rules.json"
            path.write_text(json.dumps(rules, ensure_ascii=False), encoding="utf-8")
            config = execution.load_config(dict(self.env(), QIMENG_AI_RULES=str(path)))
            listing = execution.tool_listing(config)
            entry = next(tool for tool in listing["tools"] if tool["id"] == "author.upsert")
            self.assertFalse(entry["enabled"])

    def test_input_schema_rejects_wrong_type_and_extra_fields(self):
        with self.assertRaises(errors.ToolError) as caught:
            self.call("health.check", {"ready": "yes"})
        self.assertEqual("INVALID_INPUT", caught.exception.code)
        with self.assertRaises(errors.ToolError) as caught:
            self.call("health.check", {"unknown": 1})
        self.assertEqual("INVALID_INPUT", caught.exception.code)

    def test_unknown_and_invalid_and_unconfirmed_tools(self):
        with self.assertRaises(errors.ToolError) as caught:
            self.call("no.such.tool", {})
        self.assertEqual("UNKNOWN_TOOL", caught.exception.code)
        with self.assertRaises(errors.ToolError) as caught:
            self.call("author.upsert", {})
        self.assertEqual("INVALID_INPUT", caught.exception.code)
        StubHandler.routes[("GET", "/api/v1/assets/a1")] = (
            200, {"id": "a1", "fileName": "a.jpg", "libraryId": "lib-1", "relPath": "a.jpg", "sizeBytes": 10})
        with self.assertRaises(errors.ToolError) as caught:
            self.call("asset.trash", {"action": "trash", "assetId": "a1", "confirm": False})
        self.assertEqual("CONFIRM_REQUIRED", caught.exception.code)

    def test_schema_validator_supports_nested_arrays_and_enums(self):
        payload = {"items": [{"action": "delete"}], "mode": "x"}
        definition = {"type": "object", "additionalProperties": False,
                      "properties": {
                          "items": {"type": "array", "minItems": 1,
                                    "items": {"type": "object", "required": ["action"],
                                              "properties": {"action": {"type": "string",
                                                                        "enum": ["delete", "merge"]}}}},
                          "mode": {"type": "string", "enum": ["x", "y"]}}}
        self.assertEqual([], schema.validate(payload, definition))
        errors_list = schema.validate({"items": [{"action": "no"}], "mode": "z"}, definition)
        self.assertTrue(any("action" in str(item) for item in errors_list))


# --------------------------------------------------------------------------- #
# 计划结构与指纹
# --------------------------------------------------------------------------- #

class PlanTest(unittest.TestCase):
    def make(self, **overrides):
        arguments = dict(
            tool="author.profile.update", tool_version="1.0.0", kind="profile.update",
            target={"instance": "127.0.0.1:8420", "library": None, "objects": []},
            changes=[{"field": "nickname", "oldValue": "", "newValue": "x"}],
            impact={"changedFieldCount": 1}, evidence=[{"source": "api"}],
            versions_info={"rulepackVersion": "r1", "openapiSha256": "a" * 64},
            confirmation={"required": True, "risk": "medium"},
            recoverable_steps=["无写入"], expected_readback=["revision+1"])
        arguments.update(overrides)
        return plans.make_plan(**arguments)

    def test_fingerprint_and_idempotency_are_stable_and_change_with_content(self):
        first = self.make()
        second = self.make()
        self.assertEqual(first["planFingerprint"], second["planFingerprint"])
        self.assertEqual(first["idempotencyKey"], second["idempotencyKey"])
        changed = self.make(changes=[{"field": "nickname", "oldValue": "", "newValue": "y"}])
        self.assertNotEqual(first["planFingerprint"], changed["planFingerprint"])
        self.assertNotIn("generatedAt", first)

    def test_tampered_plan_is_rejected(self):
        plan = self.make()
        plans.verify_plan(plan, tool_id="author.profile.update", rulepack_version="r1")
        tampered = json.loads(json.dumps(plan))
        tampered["changes"][0]["newValue"] = "tampered"
        with self.assertRaises(errors.ToolError) as caught:
            plans.verify_plan(tampered, tool_id="author.profile.update", rulepack_version="r1")
        self.assertEqual("PLAN_FINGERPRINT_MISMATCH", caught.exception.code)

    def test_stale_rule_version_is_rejected(self):
        plan = self.make()
        with self.assertRaises(errors.ToolError) as caught:
            plans.verify_plan(plan, tool_id="author.profile.update", rulepack_version="r2")
        self.assertEqual("PLAN_VERSION_MISMATCH", caught.exception.code)
        with self.assertRaises(errors.ToolError) as caught:
            plans.verify_plan(plan, tool_id="author.merge", rulepack_version="r1")
        self.assertEqual("PLAN_INVALID", caught.exception.code)



# --------------------------------------------------------------------------- #
# CLI：version / tools / tool call / 脱敏
# --------------------------------------------------------------------------- #

class CliToolTest(StubServerTest):
    def run_cli(self, argv, env=None):
        stdout, stderr = io.StringIO(), io.StringIO()
        with patch.dict(os.environ, env if env is not None else self.env(), clear=True), \
                contextlib.redirect_stdout(stdout), contextlib.redirect_stderr(stderr):
            status = cli.main(argv)
        return status, stdout.getvalue(), stderr.getvalue()

    def test_version_and_tools_list_are_machine_readable(self):
        status, stdout, stderr = self.run_cli(["version"])
        self.assertEqual(0, status)
        payload = json.loads(stdout)
        self.assertEqual("3.0.0", payload["platformVersion"])
        self.assertEqual("2026-12-06.1", payload["rulepackVersion"])
        self.assertIn("sha256", payload["openapi"])
        status, stdout, stderr = self.run_cli(["tools", "list", "--json"])
        self.assertEqual(0, status)
        listing = json.loads(stdout)
        self.assertEqual(len(registry.TOOLS), len(listing["tools"]))
        self.assertIn("inputSchema", listing["tools"][0])
        self.assertNotIn(TOKEN, stdout + stderr)

    def test_tools_show_and_unknown_tool(self):
        status, stdout, _stderr = self.run_cli(["tools", "show", "author.upsert"])
        self.assertEqual(0, status)
        payload = json.loads(stdout)
        self.assertEqual("author.upsert", payload["id"])
        status, stdout, stderr = self.run_cli(["tools", "show", "no.such.tool"])
        self.assertEqual(2, status)
        self.assertEqual("UNKNOWN_TOOL", json.loads(stderr)["error"])

    def test_tool_call_reads_input_and_returns_envelope(self):
        StubHandler.routes[("GET", "/api/v1/healthz")] = (200, {"status": "alive"})
        StubHandler.routes[("GET", "/api/v1/system/hash-backfill")] = (200, {"pending": 0})
        status, stdout, stderr = self.run_cli(
            ["tool", "call", "health.check", "--input-json", '{"ready": false}'])
        self.assertEqual(0, status)
        payload = json.loads(stdout)
        self.assertEqual("health.check", payload["tool"])
        self.assertEqual("ok", payload["status"])
        self.assertEqual({"status": "alive"}, payload["result"]["service"])
        self.assertNotIn(TOKEN, stdout + stderr)

    def test_tool_call_input_file_and_invalid_payload(self):
        with temp_dir() as directory:
            path = directory / "input.json"
            path.write_text(json.dumps({"ready": False}), encoding="utf-8")
            StubHandler.routes[("GET", "/api/v1/healthz")] = (200, {"status": "alive"})
            StubHandler.routes[("GET", "/api/v1/system/hash-backfill")] = (200, {"pending": 0})
            status, stdout, stderr = self.run_cli(
                ["tool", "call", "health.check", "--input-file", str(path)])
            self.assertEqual(0, status)
            self.assertEqual("ok", json.loads(stdout)["status"])
            path.write_text("not json", encoding="utf-8")
            status, stdout, stderr = self.run_cli(
                ["tool", "call", "health.check", "--input-file", str(path)])
            self.assertEqual(2, status)
            self.assertEqual("usage_error", json.loads(stderr)["error"])

    def test_tool_call_reports_invalid_and_disabled(self):
        status, stdout, stderr = self.run_cli(["tool", "call", "author.upsert", "--input-json", "{}"])
        self.assertEqual(2, status)
        self.assertEqual("INVALID_INPUT", json.loads(stderr)["error"])
        env = dict(self.env(), QIMENG_AI_DISABLED_TOOLS="health.check")
        status, stdout, stderr = self.run_cli(
            ["tool", "call", "health.check", "--input-json", "{}"], env=env)
        self.assertEqual(2, status)
        self.assertEqual("TOOL_DISABLED", json.loads(stderr)["error"])

    def test_http_error_redacts_token_in_tool_output(self):
        StubHandler.routes[("GET", "/api/v1/healthz")] = (
            500, {"code": "INTERNAL", "message": "echoed " + TOKEN})
        status, stdout, stderr = self.run_cli(
            ["tool", "call", "health.check", "--input-json", "{}"])
        self.assertEqual(1, status)
        self.assertNotIn(TOKEN, stdout + stderr)
        self.assertIn("<redacted>", stderr)




if __name__ == "__main__":
    unittest.main()
