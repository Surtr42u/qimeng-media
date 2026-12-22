"""AI 维护规则包与只读 CLI 回归；全部合成数据，不访问真实 8420 或外网。"""
from __future__ import annotations

import contextlib
import hashlib
import io
import json
import os
import socket
import shutil
import tempfile
import uuid
import threading
import unittest
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from pathlib import Path
from unittest.mock import Mock, patch
from urllib import error, parse
from urllib.error import HTTPError, URLError

from ai_maintenance import cli, rulepack, versions

ROOT = Path(__file__).resolve().parents[1]
OPENAPI = ROOT / "api" / "openapi.yaml"
RULES = ROOT / "tools" / "ai_maintenance" / "rules.json"
SYNTHETIC_TOKEN = "-".join(("synthetic", "test", "credential"))
PNG_BYTES = b"\x89PNG\r\n\x1a\n" + b"synthetic-image-marker"

_TEMP_ROOT = (Path(__file__).resolve().parents[1]
              / "tools" / "ai_maintenance" / ".test-temp")
try:
    _TEMP_ROOT.mkdir(parents=True, exist_ok=True)
except OSError:
    _TEMP_ROOT = Path(tempfile.gettempdir())


@contextlib.contextmanager
def temp_dir():
    """测试临时目录：本机沙箱对 mkdtemp(0700) 目录写入受限，改用默认权限目录。"""
    path = _TEMP_ROOT / ("case-" + uuid.uuid4().hex)
    os.makedirs(path)
    try:
        yield str(path)
    finally:
        shutil.rmtree(path, ignore_errors=True)



class StubHandler(BaseHTTPRequestHandler):
    routes = {}
    seen = []
    posts = []
    asset_page_responses = None
    author_page_responses = None

    def do_GET(self):
        self._handle("GET")

    def do_POST(self):
        self._handle("POST")

    def _handle(self, method):
        try:
            length = int(self.headers.get("Content-Length") or 0)
        except ValueError:
            length = 0
        body = self.rfile.read(length) if length > 0 else b""
        parsed = parse.urlsplit(self.path)
        type(self).seen.append((self.path, self.headers.get("Authorization")))
        type(self).posts.append({
            "method": method,
            "path": self.path,
            "authorization": self.headers.get("Authorization"),
            "content_type": self.headers.get("Content-Type"),
            "body": body,
        })
        if parsed.path == "/api/v1/assets" and type(self).asset_page_responses is not None:
            cursor = parse.parse_qs(parsed.query).get("cursor", [None])[0]
            status, payload, content_type = type(self).asset_page_responses.get(
                cursor, (200, {"items": [], "nextCursor": None}, "application/json")
            )
        elif parsed.path == "/api/v1/authors/query" and type(self).author_page_responses is not None:
            cursor = parse.parse_qs(parsed.query).get("cursor", [None])[0]
            status, payload, content_type = type(self).author_page_responses.get(
                cursor, (200, {"items": [], "nextCursor": None}, "application/json")
            )
        else:
            status, payload, content_type = type(self).routes.get(
                parsed.path, (404, {"code": "NOT_FOUND", "message": "synthetic"}, "application/json")
            )
        body = payload if isinstance(payload, bytes) else json.dumps(payload, ensure_ascii=False).encode("utf-8")
        try:
            self.send_response(status)
            self.send_header("Content-Type", content_type)
            self.send_header("Content-Length", str(len(body)))
            self.end_headers()
            self.wfile.write(body)
        except (BrokenPipeError, ConnectionResetError):
            pass

    def log_message(self, *args):
        pass


class RulepackTest(unittest.TestCase):
    def snapshot(self, directory):
        path = Path(directory) / "openapi.yaml"
        path.write_bytes(OPENAPI.read_bytes())
        return path

    def test_required_shape_hash_and_known_paths(self):
        with temp_dir() as directory:
            path = self.snapshot(directory)
            pack = rulepack.build_rulepack(openapi_path=path)
            raw = path.read_bytes()

        for key in (
            "schemaVersion", "rulesVersion", "rulepackVersion", "platformVersion",
            "toolContractVersion", "openapiSha256", "paths", "capabilities",
            "fields", "authorActions", "tags", "backup", "errors", "workflows",
            "permissions", "tools", "mediaNaming", "toolConfig", "compatibility",
        ):
            self.assertIn(key, pack)
        self.assertEqual(2, pack["schemaVersion"])
        self.assertNotIn("generatedAt", pack)
        self.assertEqual(hashlib.sha256(raw).hexdigest(), pack["openapiSha256"])
        rules_version = json.loads(RULES.read_text(encoding="utf-8"))["rulepackVersion"]
        self.assertEqual(versions.PLATFORM_VERSION, pack["platformVersion"])
        self.assertEqual(versions.TOOL_CONTRACT_VERSION, pack["toolContractVersion"])
        self.assertEqual(rules_version, pack["rulepackVersion"])
        self.assertEqual(pack["rulepackVersion"], pack["rulesVersion"])
        for known in (
            "/api/v1/healthz",
            "/api/v1/libraries",
            "/api/v1/assets",
            "/api/v1/authors",
            "/api/v1/authors/{authorId}/profile",
            "/api/v1/authors/{authorId}/sources",
            "/api/v1/research/context",
            "/api/v1/research/providers/{provider}/query",
            "/api/v1/research/lens",
        ):
            self.assertIn(known, pack["paths"])
        write = pack["capabilities"]["write"]
        for name in ("library.manage", "asset.update", "asset.ingest",
                     "asset.organize", "asset.trash", "duplicate.manage",
                     "author.upsert", "author.avatar.update"):
            self.assertEqual("supported", write[name]["status"], name)
            self.assertTrue(write[name].get("endpoint") or write[name].get("endpoints"), name)
        tool_ids = {tool["id"] for tool in pack["tools"]}
        self.assertEqual(19, len(tool_ids))
        for name in ("guide", "read_ref", "health.check", "library.manage",
                     "asset.query", "asset.ingest", "asset.organize",
                     "author.query", "author.upsert", "author.avatar.update",
                     "twitter.archive"):
            self.assertIn(name, tool_ids)
        for retired in ("maintenance.inventory", "maintenance.status", "maintenance.claim"):
            self.assertNotIn(retired, tool_ids)
        for tool in pack["tools"]:
            self.assertIn(tool["status"], ("supported", "unavailable", "incompatible", "planned"))
            self.assertIn("checks", tool)
        for name, entry in pack["capabilities"]["read"].items():
            if entry["status"] == "supported" and entry.get("endpoint"):
                self.assertTrue(entry.get("endpointPresent"), name)
        profile = pack["fields"]["authorProfile"]
        self.assertTrue(profile.get("endpointPresent"))
        self.assertTrue(profile.get("methodsPresent"))
        self.assertEqual("supported", profile.get("capabilityStatus"))
        self.assertEqual("CreatorProfileWrite", profile.get("putRequestSchema"))
        for name, action in pack["authorActions"].items():
            if action.get("apiStatus") == "available":
                self.assertTrue(action.get("endpointPresent"), name)
        self.assertIsInstance(pack["tags"], dict)
        self.assertTrue(pack["tags"])
        self.assertIsInstance(pack["backup"], dict)
        self.assertTrue(pack["backup"])
        self.assertGreaterEqual(len(pack["workflows"]), 1)
        self.assertEqual("QIMENG_API_TOKEN", pack["permissions"]["api"]["tokenEnv"])
        self.assertIn("sceneGuides", pack)
        self.assertEqual(11, len(pack["sceneGuides"]))

    def test_research_capabilities_follow_openapi_and_keep_lens_caveat(self):
        with temp_dir() as directory:
            pack = rulepack.build_rulepack(openapi_path=self.snapshot(directory))
        for path in (
            "/api/v1/research/context",
            "/api/v1/research/providers/{provider}/query",
            "/api/v1/research/lens",
        ):
            self.assertIn(path, pack["paths"])
        tools_by_id = {tool["id"]: tool for tool in pack["tools"]}
        self.assertEqual("supported", tools_by_id["research.work"]["status"])
        self.assertEqual("supported", tools_by_id["research.tool"]["status"])

    def test_merge_marker_follows_openapi_and_write_stays_planned(self):
        with temp_dir() as directory:
            pack = rulepack.build_rulepack(openapi_path=self.snapshot(directory))
        merge_paths = [path for path in pack["paths"] if path.startswith("/api/v1/authors") and path.endswith("/merge")]
        merge = pack["authorActions"]["merge"]
        self.assertEqual("implemented", merge["implementationStatus"])
        if merge_paths:
            self.assertEqual("available", merge["apiStatus"])
            self.assertIn(merge_paths[0], merge["endpoint"])
            self.assertTrue(merge["endpointPresent"])
        else:
            self.assertNotEqual("available", merge["apiStatus"])
            self.assertFalse(merge["endpointPresent"])

    def test_same_openapi_bytes_are_stable(self):
        with temp_dir() as directory:
            path = self.snapshot(directory)
            first = rulepack.build_rulepack(openapi_path=path)
            second = rulepack.build_rulepack(openapi_path=path)
            self.assertEqual(first["openapiSha256"], second["openapiSha256"])
            self.assertEqual(rulepack.dumps_pack(first), rulepack.dumps_pack(second))

            output = Path(directory) / "rulepack.json"
            rulepack.write_pack(first, output)
            loaded = rulepack.read_rulepack(output)
            self.assertEqual(first["openapiSha256"], loaded["openapiSha256"])

    def test_fingerprint_changes_when_openapi_bytes_change(self):
        with temp_dir() as directory:
            path = self.snapshot(directory)
            first = rulepack.build_rulepack(openapi_path=path)
            path.write_bytes(path.read_bytes() + b"\n# synthetic fingerprint probe\n")
            second = rulepack.build_rulepack(openapi_path=path)
        self.assertNotEqual(first["openapiSha256"], second["openapiSha256"])
        self.assertEqual(first["paths"], second["paths"])

    def test_unknown_endpoint_is_downgraded_instead_of_claimed(self):
        with temp_dir() as directory:
            rules = json.loads(RULES.read_text(encoding="utf-8"))
            rules["capabilities"]["read"]["synthetic.query"] = {
                "status": "supported",
                "endpoint": "GET /api/v1/does-not-exist",
            }
            rules_path = Path(directory) / "rules.json"
            rules_path.write_text(json.dumps(rules, ensure_ascii=False), encoding="utf-8")
            pack = rulepack.build_rulepack(openapi_path=self.snapshot(directory), rules_path=rules_path)
        entry = pack["capabilities"]["read"]["synthetic.query"]
        self.assertEqual("unavailable", entry["status"])
        self.assertEqual("endpoint_not_in_openapi", entry["statusReason"])
        self.assertFalse(entry["endpointPresent"])
        self.assertFalse(entry["methodsPresent"])

    def test_markdown_guide_reports_fingerprint_and_planned_writes(self):
        with temp_dir() as directory:
            pack = rulepack.build_rulepack(openapi_path=self.snapshot(directory))
        text = rulepack.render_markdown(pack)
        self.assertIn(pack["openapiSha256"], text)
        self.assertIn(pack["platformVersion"], text)
        self.assertIn(pack["rulepackVersion"], text)
        self.assertIn("工具状态", text)
        self.assertIn("tools list", text)
        self.assertIn("guide", text)
        self.assertNotIn("maintenance.claim", text)
        self.assertIn("context", text)
        self.assertIn("research context | provider | lens", text)
        self.assertNotIn("本切片未提供研究 CLI", text)


class CliContextTest(unittest.TestCase):
    def run_cli(self, argv, env=None):
        stdout, stderr = io.StringIO(), io.StringIO()
        with patch.dict(os.environ, env or {}, clear=True), contextlib.redirect_stdout(stdout), contextlib.redirect_stderr(stderr):
            status = cli.main(argv)
        return status, stdout.getvalue(), stderr.getvalue()

    def snapshot(self, directory):
        path = Path(directory) / "openapi.yaml"
        path.write_bytes(OPENAPI.read_bytes())
        return path

    def test_context_is_local_and_parseable(self):
        with temp_dir() as directory:
            path = self.snapshot(directory)
            status, stdout, stderr = self.run_cli(["context", "--openapi", str(path)])
        self.assertEqual(0, status)
        self.assertEqual("", stderr)
        pack = json.loads(stdout)
        self.assertIn("openapiSha256", pack)
        self.assertIn("/api/v1/authors", pack["paths"])
        self.assertNotIn(SYNTHETIC_TOKEN, stdout)

    def test_context_out_writes_same_document(self):
        with temp_dir() as directory:
            path = self.snapshot(directory)
            output = Path(directory) / "rulepack.json"
            status, stdout, stderr = self.run_cli(["context", "--openapi", str(path), "--out", str(output)])
            self.assertEqual(0, status)
            self.assertEqual("", stderr)
            self.assertEqual(stdout, output.read_text(encoding="utf-8"))

    def test_context_markdown(self):
        with temp_dir() as directory:
            path = self.snapshot(directory)
            status, stdout, stderr = self.run_cli(["context", "--openapi", str(path), "--markdown"])
        self.assertEqual(0, status)
        self.assertEqual("", stderr)
        self.assertIn("规则包", stdout)
        self.assertIn("SHA-256", stdout)

    def test_missing_or_invalid_config_exits_2_without_token(self):
        cases = (
            {},
            {"QIMENG_API_TOKEN": SYNTHETIC_TOKEN},
            {"QIMENG_API_BASE": "http://127.0.0.1:9"},
            {"QIMENG_API_BASE": "http://example.com", "QIMENG_API_TOKEN": SYNTHETIC_TOKEN},
        )
        for env in cases:
            status, stdout, stderr = self.run_cli(["health"], env=env)
            self.assertEqual(2, status)
            self.assertEqual("", stdout)
            self.assertNotIn(SYNTHETIC_TOKEN, stdout + stderr)
            payload = json.loads(stderr)
            self.assertEqual("configuration_error", payload["error"])

    def test_research_commands_need_config_without_echoing_token(self):
        for argv in (
            ["research", "context"],
            ["research", "provider", "--provider", "fxtwitter", "--operation", "author", "--target", "@synthetic"],
        ):
            status, stdout, stderr = self.run_cli(argv, env={"QIMENG_API_TOKEN": SYNTHETIC_TOKEN})
            self.assertEqual(2, status)
            self.assertEqual("", stdout)
            payload = json.loads(stderr)
            self.assertEqual("configuration_error", payload["error"])
            self.assertIn("QIMENG_API_BASE", payload["message"])
            self.assertNotIn(SYNTHETIC_TOKEN, stdout + stderr)


class CliHTTPTest(unittest.TestCase):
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
        StubHandler.routes = {
            "/api/v1/healthz": (200, {"status": "alive"}, "application/json"),
            "/api/v1/readyz": (200, {"status": "ready"}, "application/json"),
            "/api/v1/libraries": (200, [{"id": "lib", "name": "合成库"}], "application/json"),
            "/api/v1/assets": (200, {"items": [], "nextCursor": None}, "application/json"),
            "/api/v1/authors": (200, [{"id": f"a{index}", "displayName": f"合成作者{index}"} for index in range(1, 6)], "application/json"),
            "/api/v1/authors/synthetic%20id/profile": (200, {"authorId": "synthetic id", "revision": 0}, "application/json"),
            "/api/v1/authors/synthetic%20id/sources": (200, {"sources": []}, "application/json"),
            "/api/v1/research/context": (
                200,
                {
                    "enabled": False,
                    "sidecar": {"configured": False, "available": False},
                    "providers": [
                        {
                            "name": "fxtwitter",
                            "operations": ["author", "post"],
                            "enabled": True,
                            "limits": {"perMinute": 20, "perDay": 0},
                        },
                        {
                            "name": "bing",
                            "operations": ["search"],
                            "enabled": True,
                            "limits": {"perMinute": 20, "perDay": 0},
                        },
                    ],
                    "limits": {"lensPerHour": 20, "lensPerDay": 100},
                    "fetchedAt": "2026-11-07T00:00:00Z",
                },
                "application/json",
            ),
            "/api/v1/research/providers/fxtwitter/query": (
                200,
                {
                    "provider": "fxtwitter",
                    "operation": "author",
                    "target": "@synthetic",
                    "status": "ok",
                    "fetchedAt": "2026-11-07T00:00:00Z",
                    "latencyMs": 42,
                    "items": [{"title": "合成作者主页", "url": "https://example.invalid/synthetic"}],
                },
                "application/json",
            ),
            "/api/v1/research/lens": (
                200,
                {
                    "status": "ok",
                    "frameSha256": "a" * 64,
                    "topDomains": [],
                    "topTitles": [{"title": "合成标题", "domain": "example.invalid"}],
                    "cites": [],
                    "links": [],
                    "elapsedMs": 17000,
                },
                "application/json",
            ),
        }
        StubHandler.seen = []
        StubHandler.posts = []
        StubHandler.asset_page_responses = None
        StubHandler.author_page_responses = None

    def run_cli(self, argv, env=None):
        stdout, stderr = io.StringIO(), io.StringIO()
        with patch.dict(os.environ, env if env is not None else self.api_env(), clear=True), contextlib.redirect_stdout(stdout), contextlib.redirect_stderr(stderr):
            status = cli.main(argv)
        return status, stdout.getvalue(), stderr.getvalue()

    def api_env(self):
        return {
            "QIMENG_API_BASE": self.base,
            "QIMENG_API_TOKEN": SYNTHETIC_TOKEN,
            "QIMENG_AI_GRANTED_PERMISSIONS": "read,research",
        }

    def test_health_and_libraries_send_expected_path_and_bearer(self):
        status, stdout, stderr = self.run_cli(["health"])
        self.assertEqual(0, status)
        self.assertEqual("", stderr)
        health_out = json.loads(stdout)
        self.assertEqual({"status": "alive"}, health_out["service"])
        self.assertEqual("/api/v1/healthz", health_out["probe"])
        self.assertIn("/api/v1/healthz", [p for p, _ in StubHandler.seen])
        self.assertEqual("Bearer " + SYNTHETIC_TOKEN, StubHandler.seen[-1][1])

        status, stdout, stderr = self.run_cli(["health", "--ready"])
        self.assertEqual(0, status)
        self.assertIn("/api/v1/readyz", [p for p, _ in StubHandler.seen])

        status, stdout, stderr = self.run_cli(["libraries"])
        self.assertEqual(0, status)
        self.assertEqual("/api/v1/libraries", StubHandler.seen[-1][0])
        self.assertEqual("Bearer " + SYNTHETIC_TOKEN, StubHandler.seen[-1][1])
        self.assertNotIn(SYNTHETIC_TOKEN, stdout + stderr)

    def test_assets_uses_openapi_query_names(self):
        status, stdout, stderr = self.run_cli([
            "assets", "--size", "2", "--q", "合成", "--media-type", "image",
            "--sort", "fileDate", "--order", "asc", "--library-id", "lib-1",
        ])
        self.assertEqual(0, status)
        self.assertEqual("", stderr)
        asset_calls = [p for p, _ in StubHandler.seen if p.startswith("/api/v1/assets")]
        self.assertTrue(asset_calls)
        query = parse.parse_qs(parse.urlsplit(asset_calls[0]).query)
        self.assertEqual(["2"], query["limit"])
        self.assertEqual(["合成"], query["q"])
        self.assertEqual(["image"], query["mediaType"])
        self.assertEqual(["fileDate"], query["sort"])
        self.assertEqual(["asc"], query["order"])
        self.assertEqual(["lib-1"], query["libraryId"])
        self.assertNotIn("page", query)

    def test_authors_page_size_uses_server_cursor_and_keeps_legacy_array(self):
        StubHandler.responses["/api/v1/authors"] = (
            200,
            [{"id": "a1"}, {"id": "a2"}, {"id": "a3"}, {"id": "a4"}],
            "application/json",
        )
        status, stdout, stderr = self.run_cli(["authors", "--page", "2", "--size", "2"])
        self.assertEqual(0, status)
        self.assertEqual("", stderr)
        self.assertEqual(["a3", "a4"], [item["id"] for item in json.loads(stdout)])
        paths = [parse.urlsplit(path).path for path, _ in StubHandler.seen]
        self.assertIn("/api/v1/authors", paths)

    def test_author_profile_and_sources_quote_author_id(self):
        for argv, expected in (
            (["author-profile", "synthetic id"], "/api/v1/authors/synthetic%20id/profile"),
            (["author-sources", "--author-id", "synthetic id"], "/api/v1/authors/synthetic%20id/sources"),
        ):
            StubHandler.seen.clear()
            status, stdout, stderr = self.run_cli(argv)
            self.assertEqual(0, status)
            self.assertEqual("", stderr)
            self.assertIn(expected, [p for p, _ in StubHandler.seen])

    def test_token_is_redacted_even_if_upstream_echoes_it(self):
        StubHandler.routes["/api/v1/healthz"] = (
            500,
            {"code": "INTERNAL", "message": "upstream echoed " + SYNTHETIC_TOKEN},
            "application/json",
        )
        status, stdout, stderr = self.run_cli(["health"])
        self.assertEqual(1, status)
        self.assertEqual("", stdout)
        self.assertNotIn(SYNTHETIC_TOKEN, stderr)
        self.assertIn("<redacted>", stderr)

    def test_http_error_has_status_error_body_on_stderr(self):
        StubHandler.routes["/api/v1/healthz"] = (409, {"code": "CONFLICT", "message": "合成冲突"}, "application/json")
        status, stdout, stderr = self.run_cli(["health"])
        self.assertEqual(1, status)
        self.assertEqual("", stdout)
        payload = json.loads(stderr)
        self.assertEqual(409, payload["status"])
        self.assertEqual("http_error", payload["error"])
        self.assertEqual({"code": "CONFLICT", "message": "合成冲突"}, payload["body"])
        self.assertIn(str(self.server.server_port), payload["target"])
        self.assertNotIn(SYNTHETIC_TOKEN, stderr)

    def test_redirect_is_not_followed(self):
        StubHandler.routes["/api/v1/healthz"] = (302, b"", "text/plain")
        status, stdout, stderr = self.run_cli(["health"])
        self.assertEqual(1, status)
        self.assertEqual("", stdout)
        payload = json.loads(stderr)
        self.assertEqual(302, payload["status"])
        self.assertEqual("http_error", payload["error"])
        self.assertEqual(1, len([item for item in StubHandler.seen if item[0].startswith("/api/v1/healthz")]))

    def test_network_and_timeout_are_classified(self):
        client = cli.ApiClient(self.base, SYNTHETIC_TOKEN)
        client.opener = Mock()
        client.opener.open.side_effect = URLError(ConnectionRefusedError(111, "synthetic refused"))
        with self.assertRaises(cli.NetworkError) as caught:
            client.get("/api/v1/healthz")
        self.assertEqual("network_error", caught.exception.kind)

        client.opener.open.side_effect = URLError(socket.timeout())
        with self.assertRaises(cli.NetworkError) as caught:
            client.get("/api/v1/healthz")
        self.assertEqual("timeout", caught.exception.kind)

    def test_http_error_is_classified_without_response_leak(self):
        client = cli.ApiClient(self.base, SYNTHETIC_TOKEN)
        client.opener = Mock()
        client.opener.open.side_effect = HTTPError(
            "http://127.0.0.1/synthetic", 401, "unauthorized", {},
            io.BytesIO(b'{"code":"UNAUTHORIZED","message":"synthetic"}'),
        )
        with self.assertRaises(cli.HTTPStatusError) as caught:
            client.get("/api/v1/healthz")
        self.assertEqual(401, caught.exception.status)
        self.assertEqual({"code": "UNAUTHORIZED", "message": "synthetic"}, caught.exception.body)

    def test_assets_page_follows_cursor_without_page_parameter(self):
        StubHandler.asset_page_responses = {
            None: (200, {"items": [{"id": "first"}], "nextCursor": "cursor-2", "totalMatched": 2}, "application/json"),
            "cursor-2": (200, {"items": [{"id": "second"}], "nextCursor": None, "totalMatched": 2}, "application/json"),
        }
        status, stdout, stderr = self.run_cli(["assets", "--page", "2", "--size", "1"])
        self.assertEqual(0, status)
        self.assertEqual("", stderr)
        self.assertEqual(["second"], [item["id"] for item in json.loads(stdout)["items"]])
        paths = [item[0] for item in StubHandler.seen]
        self.assertEqual(2, len(paths))
        first = parse.parse_qs(parse.urlsplit(paths[0]).query)
        second = parse.parse_qs(parse.urlsplit(paths[1]).query)
        self.assertNotIn("page", first)
        self.assertNotIn("page", second)
        self.assertEqual(["1"], first["limit"])
        self.assertNotIn("cursor", first)
        self.assertEqual(["cursor-2"], second["cursor"])

    def test_unknown_assets_parameter_is_rejected(self):
        stdout, stderr = io.StringIO(), io.StringIO()
        with patch.dict(os.environ, self.api_env(), clear=True), contextlib.redirect_stdout(stdout), contextlib.redirect_stderr(stderr):
            with self.assertRaises(SystemExit) as caught:
                cli.main(["assets", "--unknown-option", "1"])
        self.assertEqual(2, caught.exception.code)

    def test_limit_bounds_are_rejected(self):
        for value in ("0", "201"):
            status, stdout, stderr = self.run_cli(["assets", "--limit", value])
            self.assertEqual(2, status)
            self.assertEqual("usage_error", json.loads(stderr)["error"])


    def test_research_context_summary_reports_gate_matrix_and_limits(self):
        status, stdout, stderr = self.run_cli(["research", "context"])
        self.assertEqual(0, status)
        self.assertEqual("", stderr)
        self.assertEqual("/api/v1/research/context", StubHandler.seen[-1][0])
        self.assertEqual("Bearer " + SYNTHETIC_TOKEN, StubHandler.seen[-1][1])
        self.assertIn("研究：未启用", stdout)
        self.assertIn("sidecar：未配置，不可用", stdout)
        self.assertIn("RESEARCH_SIDECAR_DISABLED", stdout)
        self.assertIn("- fxtwitter：author、post；每分钟 20 次", stdout)
        self.assertIn("Lens 限额：每小时 20 次，每日 100 次", stdout)
        self.assertNotIn(SYNTHETIC_TOKEN, stdout + stderr)
        with self.assertRaises(json.JSONDecodeError):
            json.loads(stdout)

        status, stdout, stderr = self.run_cli(["--json", "research", "context"])
        self.assertEqual(0, status)
        self.assertEqual("", stderr)
        payload = json.loads(stdout)
        self.assertFalse(payload["enabled"])
        self.assertEqual(["author", "post"], payload["providers"][0]["operations"])

        StubHandler.routes["/api/v1/research/context"] = (
            200,
            {
                "enabled": True,
                "sidecar": {"configured": True, "available": True, "pending": 1},
                "providers": [],
                "limits": {"lensPerHour": 20, "lensPerDay": 100},
            },
            "application/json",
        )
        status, stdout, stderr = self.run_cli(["research", "context", "--json"])
        self.assertEqual(0, status)
        self.assertTrue(json.loads(stdout)["enabled"])

        status, stdout, stderr = self.run_cli(["research", "context"])
        self.assertEqual(0, status)
        self.assertIn("研究：已启用", stdout)
        self.assertIn("sidecar：已配置，可用，在途 1", stdout)

    def test_research_provider_posts_json_body_and_summarizes(self):
        status, stdout, stderr = self.run_cli([
            "research", "provider", "--provider", "fxtwitter", "--operation", "author",
            "--target", "@synthetic", "--limit", "3",
        ])
        self.assertEqual(0, status)
        self.assertEqual("", stderr)
        post = StubHandler.posts[-1]
        self.assertEqual("POST", post["method"])
        self.assertEqual("/api/v1/research/providers/fxtwitter/query", post["path"])
        self.assertEqual("Bearer " + SYNTHETIC_TOKEN, post["authorization"])
        self.assertEqual("application/json", post["content_type"])
        self.assertEqual(
            {"operation": "author", "target": "@synthetic", "options": {"limit": 3}},
            json.loads(post["body"]),
        )
        self.assertIn("status：ok", stdout)
        self.assertIn("items：1 条", stdout)
        self.assertIn("耗时：42 ms", stdout)
        self.assertIn("合成作者主页", stdout)
        self.assertNotIn(SYNTHETIC_TOKEN, stdout + stderr)

        status, stdout, stderr = self.run_cli([
            "research", "provider", "--provider", "fxtwitter", "--operation", "author", "--target", "@synthetic",
        ])
        self.assertEqual(0, status)
        self.assertNotIn("options", json.loads(StubHandler.posts[-1]["body"]))

        status, stdout, stderr = self.run_cli([
            "research", "provider", "--provider", "fxtwitter", "--operation", "author",
            "--target", "@synthetic", "--json",
        ])
        self.assertEqual(0, status)
        self.assertEqual("fxtwitter", json.loads(stdout)["provider"])

    def test_research_provider_server_errors_pass_through(self):
        StubHandler.routes["/api/v1/research/providers/unknown/query"] = (
            400, {"code": "INVALID_PARAM", "message": "未知 provider"}, "application/json",
        )
        status, stdout, stderr = self.run_cli([
            "research", "provider", "--provider", "unknown", "--operation", "author", "--target", "x",
        ])
        self.assertEqual(1, status)
        self.assertEqual("", stdout)
        payload = json.loads(stderr)
        self.assertEqual(400, payload["status"])
        self.assertEqual("http_error", payload["error"])
        self.assertEqual("INVALID_PARAM", payload["body"]["code"])
        self.assertIn(str(self.server.server_port), payload["target"])

        StubHandler.routes["/api/v1/research/providers/bing/query"] = (
            503, {"code": "RESEARCH_DISABLED", "message": "研究流水线未启用"}, "application/json",
        )
        status, stdout, stderr = self.run_cli([
            "research", "provider", "--provider", "bing", "--operation", "search", "--target", "合成关键词",
        ])
        self.assertEqual(1, status)
        payload = json.loads(stderr)
        self.assertEqual(503, payload["status"])
        self.assertEqual("RESEARCH_DISABLED", payload["body"]["code"])

    def test_research_lens_posts_multipart_and_summarizes_counts(self):
        with temp_dir() as directory:
            image = Path(directory) / "synthetic.png"
            image.write_bytes(PNG_BYTES)
            env = dict(self.api_env(), QIMENG_AI_READ_ROOTS=str(directory))
            status, stdout, stderr = self.run_cli(["research", "lens", "--file", str(image)], env=env)
            self.assertEqual(0, status)
            self.assertEqual("", stderr)
            post = StubHandler.posts[-1]
            self.assertEqual("POST", post["method"])
            self.assertEqual("/api/v1/research/lens", post["path"])
            self.assertEqual("Bearer " + SYNTHETIC_TOKEN, post["authorization"])
            self.assertTrue(post["content_type"].startswith("multipart/form-data; boundary="))
            self.assertIn(b'name="file"', post["body"])
            self.assertIn(b'filename="synthetic.png"', post["body"])
            self.assertIn(PNG_BYTES, post["body"])
            self.assertIn("status：ok", stdout)
            self.assertIn("frameSha256：" + "a" * 64, stdout)
            self.assertIn("topTitles：1 条", stdout)
            self.assertIn("links：0 条", stdout)
            self.assertIn("耗时：17000 ms", stdout)
            self.assertNotIn("synthetic-image-marker", stdout)
            self.assertNotIn(SYNTHETIC_TOKEN, stdout + stderr)

            status, stdout, stderr = self.run_cli(["research", "lens", "--file", str(image), "--json"], env=env)
            self.assertEqual(0, status)
            payload = json.loads(stdout)
            self.assertEqual("ok", payload["status"])
            self.assertEqual(1, len(payload["topTitles"]))

    def test_research_lens_errors_are_classified_and_redacted(self):
        StubHandler.routes["/api/v1/research/lens"] = (
            502,
            {"code": "RESEARCH_SIDECAR_ERROR", "message": "sidecar echoed " + SYNTHETIC_TOKEN},
            "application/json",
        )
        with temp_dir() as directory:
            image = Path(directory) / "synthetic.jpg"
            image.write_bytes(PNG_BYTES)
            env = dict(self.api_env(), QIMENG_AI_READ_ROOTS=str(directory))
            status, stdout, stderr = self.run_cli(["research", "lens", "--file", str(image)], env=env)
        self.assertEqual(1, status)
        self.assertEqual("", stdout)
        payload = json.loads(stderr)
        self.assertEqual(502, payload["status"])
        self.assertEqual("RESEARCH_SIDECAR_ERROR", payload["body"]["code"])
        self.assertNotIn(SYNTHETIC_TOKEN, stderr)
        self.assertIn("<redacted>", stderr)
        self.assertNotIn("synthetic-image-marker", stderr)

    def test_research_lens_local_precheck_rejects_before_request(self):
        before = len(StubHandler.posts)
        with temp_dir() as directory:
            wrong = Path(directory) / "synthetic.gif"
            wrong.write_bytes(PNG_BYTES)
            empty = Path(directory) / "empty.png"
            empty.write_bytes(b"")
            oversized = Path(directory) / "oversized.webp"
            with open(oversized, "wb") as handle:
                handle.truncate(cli.MAX_LENS_BYTES + 1)
            missing = Path(directory) / "missing.jpg"
            env = dict(self.api_env(), QIMENG_AI_READ_ROOTS=str(directory))
            for path, hint in (
                (str(wrong), "JPEG/PNG/WebP"),
                (str(empty), "空文件"),
                (str(oversized), "20MiB"),
                (str(missing), "无法读取"),
            ):
                status, stdout, stderr = self.run_cli(["research", "lens", "--file", path], env=env)
                self.assertEqual(2, status)
                self.assertEqual("", stdout)
                payload = json.loads(stderr)
                self.assertEqual("usage_error", payload["error"])
                self.assertIn(hint, payload["message"])
                self.assertNotIn(SYNTHETIC_TOKEN, stdout + stderr)
        self.assertEqual(before, len(StubHandler.posts))

    def test_research_provider_rejects_non_ascii_provider_name(self):
        before = len(StubHandler.posts)
        status, stdout, stderr = self.run_cli([
            "research", "provider", "--provider", "合成 provider", "--operation", "author", "--target", "x",
        ])
        self.assertEqual(2, status)
        self.assertEqual("", stdout)
        self.assertEqual("usage_error", json.loads(stderr)["error"])
        self.assertEqual(before, len(StubHandler.posts))


if __name__ == "__main__":
    unittest.main()
