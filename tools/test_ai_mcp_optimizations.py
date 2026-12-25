"""MCP 宿主兼容、只读裁剪、并发取消、asset.update 批量与 twitter localIngestReady 回归测试。"""
from __future__ import annotations

import json
import sys
import threading
import time
import unittest
from pathlib import Path
from unittest.mock import patch

ROOT = Path(__file__).resolve().parents[1]
if str(ROOT / "tools") not in sys.path:
    sys.path.insert(0, str(ROOT / "tools"))

from ai_maintenance import (  # noqa: E402
    errors,
    execution,
    mcp_server,
    registry,
    tools_asset,
    tools_query,
    tools_research,
    twitter_actions,
    twitter_engine,
)
from ai_maintenance.runtime import ToolContext  # noqa: E402


class _FakeApiClient:
    def __init__(self, *, libraries, authors=None, assets=None, tags=None, diagnostics=None):
        self.libraries = libraries
        self.authors = authors or []
        self.assets = dict(assets or {})
        self.tags = list(tags or [])
        self.diagnostics = diagnostics
        self.get_calls: list[str] = []
        self.put_calls: list[tuple[str, dict]] = []

    def get(self, path, query=None):
        self.get_calls.append(path)
        if path == "/api/v1/libraries":
            return self.libraries
        if path == "/api/v1/authors":
            return self.authors
        if path == "/api/v1/tags":
            return self.tags
        if path == "/api/v1/system/diagnostics":
            return self.diagnostics
        if path.startswith("/api/v1/assets/"):
            aid = path.split("/api/v1/assets/", 1)[1]
            if aid in self.assets:
                return dict(self.assets[aid])
            raise errors.not_found("asset not found")
        raise AssertionError(f"unexpected GET {path}")

    def put(self, path, json_body=None, timeout=None):
        self.put_calls.append((path, dict(json_body or {})))
        parts = path.split("/")
        aid = parts[4]
        action = parts[5]
        asset = self.assets[aid]
        if action == "tags":
            asset["tags"] = [{"id": t} for t in json_body["tagIds"]]
        elif action == "source-characters":
            if "source" in json_body:
                asset["source"] = json_body["source"]
            if "characters" in json_body:
                asset["characters"] = list(json_body["characters"])
        elif action == "authors":
            asset["authors"] = [{"id": a} for a in json_body["authorIds"]]
        return {"ok": True}


class McpOptimizationTests(unittest.TestCase):
    def test_mcp_tools_list_has_no_union_types_or_itemsless_arrays(self):
        server = mcp_server.McpServer(env={"QIMENG_AI_MCP_DISCOVERY": "full"})
        tools = server._tools_list()["tools"]
        self.assertEqual(19, len(tools))

        def check_node(node, path):
            if not isinstance(node, dict):
                return
            t = node.get("type")
            self.assertNotIsInstance(t, list, f"{path} 不应暴露联合类型数组：{t}")
            if t == "array":
                self.assertIn("items", node, f"{path} array 缺少 items")
            for k, v in (node.get("properties") or {}).items():
                check_node(v, f"{path}.{k}")
            if isinstance(node.get("items"), dict):
                check_node(node["items"], f"{path}[]")

        for tool in tools:
            check_node(tool["inputSchema"], tool["name"])

    def test_mcp_annotations_mark_destructive_only_for_confirm_tools(self):
        server = mcp_server.McpServer(env={"QIMENG_AI_MCP_DISCOVERY": "full"})
        by_name = {item["name"]: item for item in server._tools_list()["tools"]}
        destructive = {name for name, item in by_name.items() if item["annotations"]["destructiveHint"]}
        self.assertEqual({"asset.trash", "duplicate.manage", "author.upsert"}, destructive)
        self.assertFalse(by_name["asset.ingest"]["annotations"]["destructiveHint"])
        self.assertFalse(by_name["asset.update"]["annotations"]["destructiveHint"])
        self.assertFalse(by_name["library.manage"]["annotations"]["destructiveHint"])
        self.assertTrue(by_name["asset.query"]["annotations"]["idempotentHint"])
        self.assertFalse(by_name["asset.update"]["annotations"]["idempotentHint"])

    def test_readonly_and_disabled_prune_tools_list(self):
        ro_server = mcp_server.McpServer(env={
            "QIMENG_AI_MCP_DISCOVERY": "full",
            "QIMENG_AI_READONLY": "1",
        })
        ro_names = {item["name"] for item in ro_server._tools_list()["tools"]}
        for write_only in ("asset.update", "asset.ingest", "asset.organize", "author.upsert", "author.avatar.update"):
            self.assertNotIn(write_only, ro_names)
        # mixed 与只读工具保留
        self.assertIn("library.manage", ro_names)
        self.assertIn("duplicate.manage", ro_names)
        self.assertIn("guide", ro_names)

        dis_server = mcp_server.McpServer(env={
            "QIMENG_AI_MCP_DISCOVERY": "full",
            "QIMENG_AI_DISABLED_TOOLS": "twitter.archive",
        })
        dis_names = {item["name"] for item in dis_server._tools_list()["tools"]}
        self.assertNotIn("twitter.archive", dis_names)

    def test_capability_checks_cached_on_runtime_config(self):
        config = execution.load_config({})
        spec = registry.get("asset.detail")
        with patch.object(registry, "capability_checks", wraps=registry.capability_checks) as mocked:
            first = config.capability_checks(spec)
            second = config.capability_checks(spec)
            self.assertEqual(first, second)
            self.assertEqual(1, mocked.call_count)

    def test_research_execute_kills_subprocess_on_cancel_event(self):
        cancel = threading.Event()
        timer = threading.Timer(0.15, cancel.set)
        timer.start()
        try:
            started = time.monotonic()
            run = tools_research._execute(
                [sys.executable, "-c", "import time; time.sleep(10)"],
                env={},
                timeout=10,
                cancel_event=cancel,
            )
            elapsed = time.monotonic() - started
        finally:
            timer.cancel()
        self.assertTrue(run["cancelled"])
        self.assertEqual(124, run["exitCode"])
        self.assertLess(elapsed, 3.0)

    def test_asset_update_batch_shared_and_partial_isolation(self):
        client = _FakeApiClient(
            libraries=[
                {"id": "lib-norm", "kind": "normal", "capabilities": {"authorAttach": True}},
                {"id": "lib-cos", "kind": "cos", "capabilities": {"authorAttach": False}},
            ],
            authors=[{"id": "auth-1", "type": "regular", "displayName": "A1"}],
            assets={
                "a1": {"id": "a1", "libraryId": "lib-norm", "mediaType": "image", "fileName": "1.png", "tags": [], "authors": []},
                "a2": {"id": "a2", "libraryId": "lib-norm", "mediaType": "image", "fileName": "2.png", "tags": [], "authors": []},
                "a3": {"id": "a3", "libraryId": "lib-cos", "mediaType": "image", "fileName": "3.png", "tags": [], "authors": []},
            },
            tags=[
                {"id": "t1", "scope": "image", "name": "黑丝", "parentId": None, "hidden": False},
                {"id": "t2", "scope": "image", "name": "白丝", "parentId": None, "hidden": False},
            ],
        )
        ctx = ToolContext(client=client)

        # 共享批量更新：2 个普通库成功 + 1 个 COS 库被门禁拦截（隔离不中断整批）
        res = tools_asset.asset_update(ctx, {
            "assetIds": ["a1", "a2", "a3"],
            "source": "作品A",
            "authorIds": ["auth-1"],
        })
        self.assertEqual("partial", res["status"])
        self.assertEqual({"total": 3, "succeeded": 2, "failed": 1}, res["counts"])
        # 库与作者索引在整批中各只拉取 1 次
        self.assertEqual(1, client.get_calls.count("/api/v1/libraries"))
        self.assertEqual(1, client.get_calls.count("/api/v1/authors"))
        self.assertEqual("applied", res["items"][0]["status"])
        self.assertEqual("applied", res["items"][1]["status"])
        self.assertEqual("failed", res["items"][2]["status"])
        self.assertEqual("INVALID_INPUT", res["items"][2]["code"])

        # 逐项 items + dryRun
        dry = tools_asset.asset_update(ctx, {
            "dryRun": True,
            "items": [
                {"assetId": "a1", "tagIds": ["t1"]},
                {"assetId": "a2", "tagIds": ["t2"]},
            ],
        })
        self.assertEqual("dry_run", dry["status"])
        self.assertEqual(2, dry["counts"]["succeeded"])

    def test_twitter_status_reports_local_ingest_not_ready_warning(self):
        client = _FakeApiClient(libraries=[], diagnostics={"localIngestReady": False})
        ctx = ToolContext(client=client, env={})
        status = twitter_engine.action_status(ctx)
        self.assertFalse(status["localIngestReady"])
        self.assertFalse(status["pushReady"])
        self.assertIn("QIMENG_INGEST_LOCAL_ROOTS", status["pushWarning"])

    def test_research_lens_requires_authorized_read_root_or_storage(self):
        import tempfile
        with tempfile.TemporaryDirectory() as tmp:
            img = Path(tmp) / "sample.png"
            img.write_bytes(b"\x89PNG\r\n\x1a\n" + b"\x00" * 16)
            # 未授权读根：拒绝读取
            ctx_denied = ToolContext(client=None, env={})
            with self.assertRaises(errors.ToolError) as caught:
                tools_query.research_lens(ctx_denied, {"file": str(img)})
            self.assertEqual("PATH_NOT_AUTHORIZED", caught.exception.code)

            # 经 QIMENG_AI_STORAGES 授权：放行到 client.post
            class _LensClient:
                def __init__(self):
                    self.posted = False

                def post(self, path, data=None, content_type=None, timeout=None):
                    self.posted = True
                    return {"status": "ok"}

            client = _LensClient()
            ctx_ok = ToolContext(client=client, env={"QIMENG_AI_STORAGES": f"tmp={tmp}"})
            res = tools_query.research_lens(ctx_ok, {"file": str(img)})
            self.assertEqual({"status": "ok"}, res)
            self.assertTrue(client.posted)


if __name__ == "__main__":
    unittest.main()
