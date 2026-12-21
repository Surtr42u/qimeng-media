"""可执行 recipe / 原语 / author.create 回归（合成数据，不写真实库）。"""
from __future__ import annotations

import json
import os
import subprocess
import sys
import tempfile
import unittest
from pathlib import Path
from unittest import mock

TOOLS_DIR = Path(__file__).resolve().parent
sys.path.insert(0, str(TOOLS_DIR))

from ai_maintenance import (errors, media_primitives, mcp_server,  # noqa: E402
                            pathguard, recipes, registry, targets,
                            tools_author_v2, tools_query)


class _FakeClient:
    def __init__(self, authors=None, created=None):
        self.authors = authors or []
        self.created = created or {"id": "new-author"}
        self.posts = []

    def get(self, path, query=None):
        if path == "/api/v1/authors":
            return self.authors
        raise AssertionError("unexpected GET " + path)

    def post(self, path, json_body=None, **kwargs):
        self.posts.append((path, json_body))
        return self.created


class RecipeCatalogTests(unittest.TestCase):
    def test_all_recipes_validate_and_task_cards_are_bounded(self):
        items = recipes.list_recipes({})
        self.assertTrue(items)
        for item in items:
            self.assertEqual("ok", item["status"], item.get("error"))
            card = recipes.task_card(item["id"], {})
            encoded = json.dumps(card, ensure_ascii=False, separators=(",", ":"))
            self.assertLess(len(encoded), 5200, item["id"])
            step_ids = {step["id"] for step in card["steps"]}
            self.assertTrue(step_ids)

    def test_recipe_tool_references_are_registered(self):
        for item in recipes.list_recipes({}):
            recipe = recipes.get_recipe(item["id"], {})
            for step in recipe["steps"]:
                if "tool" in step:
                    self.assertIsNotNone(registry.get(step["tool"]), step["tool"])
                if "primitive" in step:
                    self.assertIn(step["primitive"], recipes.PRIMITIVES)

    def test_author_discover_declares_create_and_gate(self):
        recipe = recipes.get_recipe("author.discover", {})
        tools = [step.get("tool") for step in recipe["steps"]]
        self.assertIn("author.upsert", tools)
        self.assertIn("author.avatar.update", tools)
        self.assertTrue(any(step.get("gate") for step in recipe["steps"]))


class RecipeRunnerTests(unittest.TestCase):
    def setUp(self):
        self.temp = tempfile.TemporaryDirectory()
        self.addCleanup(self.temp.cleanup)
        self.recipe_dir = Path(self.temp.name) / "recipes"
        self.recipe_dir.mkdir()
        self.recipe = {
            "schemaVersion": 1,
            "id": "test.flow",
            "version": "1.0.0",
            "title": "测试编排",
            "whenToUse": "测试",
            "requires": [],
            "inputs": {
                "type": "object",
                "properties": {
                    "name": {"type": "string"},
                    "doWrite": {"type": "boolean", "default": True},
                },
                "required": ["name"],
            },
            "steps": [
                {"id": "lookup", "tool": "author.query", "input": {"name": "$inputs.name"}},
                {"id": "gate", "gate": True, "message": "确认写入"},
                {
                    "id": "create",
                    "tool": "author.upsert",
                    "confirm": True,
                    "when": {"truthy": "$inputs.doWrite"},
                    "input": {"action": "create", "displayName": "$inputs.name"},
                },
            ],
        }
        (self.recipe_dir / "test.flow.json").write_text(
            json.dumps(self.recipe, ensure_ascii=False), encoding="utf-8")
        self.env = {"QIMENG_AI_RECIPE_DIR": str(self.recipe_dir),
                    "QIMENG_AI_GRANTED_PERMISSIONS": "read,author.profile.write"}
        self.calls = []

    def _fake_execute(self, tool_id, payload, env=None, config=None):
        self.calls.append((tool_id, payload))
        if tool_id == "author.query":
            return (None, {"items": [{"id": "a1", "displayName": payload.get("name")}],
                           "nextCursor": None})
        if tool_id == "author.upsert":
            return (None, {"status": "applied", "author": {"id": "a1"}})
        raise AssertionError("unexpected tool " + tool_id)

    def test_gate_blocks_then_resumes_with_confirm(self):
        run_dir = Path(self.temp.name) / "run"
        with mock.patch.object(recipes.execution, "execute_tool", side_effect=self._fake_execute):
            with self.assertRaises(recipes.RecipeError) as caught:
                recipes.run_recipe("test.flow", {"name": "Alice"}, env=self.env,
                                   state_dir=str(run_dir))
            self.assertEqual("RECIPE_CONFIRMATION_REQUIRED", caught.exception.code)
            result = recipes.run_recipe(
                "test.flow", {"name": "Alice"}, env=self.env, state_dir=str(run_dir),
                confirm=True, resume=True)
        self.assertEqual("completed", result["status"])
        self.assertEqual(["author.query", "author.upsert"], [item[0] for item in self.calls])
        self.assertTrue((run_dir / "state.json").is_file())
        artifacts = list((run_dir / "artifacts").glob("*.json"))
        self.assertEqual(3, len(artifacts))  # lookup + gate + create

    def test_one_gate_per_invocation(self):
        recipe = {
            "schemaVersion": 1,
            "id": "test.two-gates",
            "version": "1.0.0",
            "title": "两个门禁",
            "whenToUse": "测试",
            "requires": [],
            "inputs": {"type": "object", "properties": {"name": {"type": "string"}},
                       "required": ["name"]},
            "steps": [
                {"id": "lookup", "tool": "author.query", "input": {"name": "$inputs.name"}},
                {"id": "gateOne", "gate": True, "message": "第一道门"},
                {"id": "create", "tool": "author.upsert", "confirm": True,
                 "input": {"action": "create", "displayName": "$inputs.name"}},
                {"id": "gateTwo", "gate": True, "message": "第二道门"},
            ],
        }
        (self.recipe_dir / "test.two-gates.json").write_text(
            json.dumps(recipe, ensure_ascii=False), encoding="utf-8")
        run_dir = Path(self.temp.name) / "two-gates"
        with mock.patch.object(recipes.execution, "execute_tool", side_effect=self._fake_execute):
            with self.assertRaises(recipes.RecipeError) as caught:
                recipes.run_recipe("test.two-gates", {"name": "Alice"}, env=self.env,
                                   state_dir=str(run_dir), confirm=True)
            self.assertEqual("RECIPE_CONFIRMATION_REQUIRED", caught.exception.code)
            self.assertEqual("gateTwo", caught.exception.details["step"])
            result = recipes.run_recipe("test.two-gates", {"name": "Alice"}, env=self.env,
                                        state_dir=str(run_dir), confirm=True, resume=True)
        self.assertEqual("completed", result["status"])
        self.assertEqual(["author.query", "author.upsert"], [item[0] for item in self.calls])

    def test_skipped_step_does_not_call_tool(self):
        run_dir = Path(self.temp.name) / "skip"
        with mock.patch.object(recipes.execution, "execute_tool", side_effect=self._fake_execute):
            result = recipes.run_recipe(
                "test.flow", {"name": "Alice", "doWrite": False}, env=self.env,
                state_dir=str(run_dir), confirm=True)
        self.assertEqual("completed", result["status"])
        self.assertEqual(["author.query"], [item[0] for item in self.calls])

    def test_dry_run_marks_planned_without_calls(self):
        run_dir = Path(self.temp.name) / "dry"
        with mock.patch.object(recipes.execution, "execute_tool", side_effect=self._fake_execute):
            result = recipes.run_recipe(
                "test.flow", {"name": "Alice"}, env=self.env, state_dir=str(run_dir),
                dry_run=True)
        self.assertEqual("completed", result["status"])
        self.assertEqual([], self.calls)
        self.assertTrue(all(item["status"] == "planned" for item in result["steps"]))

    def test_primitive_error_is_wrapped(self):
        recipe = {
            "schemaVersion": 1,
            "id": "test.fail",
            "version": "1.0.0",
            "title": "原语错误包装",
            "whenToUse": "测试",
            "requires": [],
            "inputs": {"type": "object", "properties": {}},
            "steps": [{"id": "hash", "primitive": "file.hash", "input": {}}],
        }
        (self.recipe_dir / "test.fail.json").write_text(
            json.dumps(recipe, ensure_ascii=False), encoding="utf-8")
        with mock.patch.dict(recipes.PRIMITIVES, {
            "file.hash": mock.Mock(side_effect=RuntimeError("synthetic failure")),
        }):
            with self.assertRaises(recipes.RecipeError) as caught:
                recipes.run_recipe("test.fail", {}, env=self.env,
                                   state_dir=str(Path(self.temp.name) / "fail"))
        self.assertEqual("RECIPE_STEP_FAILED", caught.exception.code)

    def test_missing_capability_fails_before_steps(self):
        self.recipe["requires"] = ["lens"]
        (self.recipe_dir / "test.flow.json").write_text(
            json.dumps(self.recipe, ensure_ascii=False), encoding="utf-8")
        with mock.patch.object(recipes.execution, "execute_tool", side_effect=self._fake_execute):
            with self.assertRaises(recipes.RecipeError) as caught:
                recipes.run_recipe("test.flow", {"name": "Alice"}, env=self.env)
        self.assertEqual("RECIPE_CAPABILITY_MISSING", caught.exception.code)
        self.assertEqual([], self.calls)


class McpDomainFilterTests(unittest.TestCase):
    def test_domain_filter_limits_visible_tools(self):
        server = mcp_server.McpServer(env={"QIMENG_AI_MCP_DOMAINS": "author", "QIMENG_AI_MCP_DISCOVERY": "full"})
        visible = server._visible_tools()
        ids = {spec.id for spec in visible}
        self.assertTrue(visible)
        # 业务工具按领域收窄；安全发现元工具（guide/read_ref/files.browse/health.check）始终可见，
        # 否则 MCP 客户端在过滤后无法读取导游/续读/健康自检。它们不扩大执行权限。
        self.assertTrue(all(spec.domain == "author"
                            or spec.id in mcp_server.DISCOVERY_META_TOOLS for spec in visible))
        self.assertIn("author.query", ids)
        self.assertIn("author.upsert", ids)
        self.assertIn("guide", ids)
        self.assertIn("read_ref", ids)
        self.assertIn("files.browse", ids)
        self.assertNotIn("asset.query", ids)
        self.assertNotIn("asset.organize", ids)
        unfiltered = mcp_server.McpServer(env={"QIMENG_AI_MCP_DISCOVERY": "full"})._visible_tools()
        self.assertGreater(len(unfiltered), len(visible))


class AuthorToolTests(unittest.TestCase):
    def test_author_query_name_filter(self):
        class Client:
            def __init__(self):
                self.calls = []

            def get(self, path, query=None):
                self.calls.append((path, query))
                return [{"id": "a1", "displayName": "Alice", "type": "regular"}]

        client = Client()
        ctx = type("Ctx", (), {"client": client})()

        result = tools_query.author_query(ctx, {"name": "ali"})
        self.assertEqual([{"id": "a1", "displayName": "Alice", "type": "regular"}], result["items"])
        self.assertEqual(1, result["totalMatched"])
        self.assertFalse(result["hasMore"])
        self.assertEqual([("/api/v1/authors", {"q": "ali"})], client.calls)

    def test_author_query_page_convenience_follows_server_cursor(self):
        class Client:
            def __init__(self):
                self.calls = []

            def get(self, path, query=None):
                self.calls.append((path, query))
                return [{"id": "a1"}, {"id": "a2"}]

        client = Client()
        ctx = type("Ctx", (), {"client": client})()
        result = tools_query.author_query(ctx, {"q": "name", "page": 2, "size": 1})
        self.assertEqual([{"id": "a2"}], result["items"])
        self.assertEqual(2, result["totalMatched"])
        self.assertEqual(1, result["offset"])
        self.assertFalse(result["hasMore"])
        self.assertEqual([("/api/v1/authors", {"q": "name"})], client.calls)

    def test_author_query_rejects_unbounded_or_ambiguous_paging(self):
        class Client:
            def get(self, path, query=None):
                raise AssertionError("invalid input must not call the API")

        ctx = type("Ctx", (), {"client": Client()})()
        for payload in ({"limit": 1000}, {"page": 2, "offset": 1},
                        {"q": "a", "name": "b"}, {"limit": 5, "size": 5}):
            with self.subTest(payload=payload), self.assertRaises(errors.ToolError):
                tools_query.author_query(ctx, payload)

    def test_author_create_dry_run_and_reads_back(self):
        client = _FakeClient(authors=[{"id": "a1", "displayName": "Alice", "type": "regular",
                                       "fileCount": 0}],
                             created={"id": "a1", "displayName": "Alice", "type": "regular"})
        ctx = type("Ctx", (), {"client": client})()
        preview = tools_author_v2.author_upsert(
            ctx, {"action": "create", "displayName": "Alice", "dryRun": True})
        self.assertEqual("dry_run", preview["status"])
        self.assertEqual([], client.posts)
        result = tools_author_v2.author_upsert(
            ctx, {"action": "create", "displayName": "Alice"})
        self.assertEqual("applied", result["status"])
        self.assertEqual("a1", result["author"]["id"])
        self.assertEqual([("/api/v1/authors", {"displayName": "Alice"})], client.posts)
        queried = tools_query.author_query(ctx, {"q": "Alice"})
        self.assertEqual("a1", queried["items"][0]["id"])


class TargetTests(unittest.TestCase):
    def test_targets_only_declare_pc_and_nas_without_adb(self):
        self.assertEqual({"pc", "nas"}, set(targets.TARGETS))
        self.assertNotIn("adb", targets.CAPABILITY_HINTS)
        self.assertNotIn("adbDevice", targets.CAPABILITY_HINTS)
        detected = targets.check(["lens"], {})
        self.assertIn("lens", detected["missing"])
        self.assertEqual("pc", targets.target_name({"QIMENG_AI_TARGET": "android-embedded"}))


class MediaPrimitiveTests(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        if not media_primitives.find_ffmpeg():
            raise unittest.SkipTest("ffmpeg not available")
        cls.temp = tempfile.TemporaryDirectory()
        cls.root = Path(cls.temp.name)
        cls.video = cls.root / "clip.mp4"
        subprocess.run(
            [media_primitives.find_ffmpeg(), "-v", "error", "-y", "-f", "lavfi",
             "-i", "testsrc=size=160x120:rate=10:duration=2", "-pix_fmt", "yuv420p",
             str(cls.video)], check=True)

    @classmethod
    def tearDownClass(cls):
        cls.temp.cleanup()

    def test_video_perceptual_records_three_frames_and_cache(self):
        first = media_primitives.perceptual_record(self.video, "video", cache=False)
        self.assertEqual("ok", first["status"])
        self.assertEqual(3, len(first["frames"]))
        second = media_primitives.perceptual_record(self.video, "video")
        self.assertEqual(first["frames"], second["frames"])

    def test_extract_frames_seeks_by_percentage(self):
        result = media_primitives.extract_frames(
            self.video, self.root / "frames", percentages=(15, 85))
        self.assertEqual("ok", result["status"])
        self.assertEqual([300, 1700], [item["seekMs"] for item in result["frames"]])
        self.assertTrue(all(Path(item["path"]).is_file() for item in result["frames"]))

    def test_media_transfer_copies_and_refuses_overwrite(self):
        source = self.root / "source.txt"
        source.write_text("hello", encoding="utf-8")
        target = self.root / "target.txt"
        ctx = recipes.RunContext({}, self.root)
        result = recipes._primitive_media_transfer(
            {"items": [{"source": str(source), "target": str(target)}]}, ctx)
        self.assertEqual("ok", result["status"])
        self.assertEqual("hello", target.read_text(encoding="utf-8"))
        again = recipes._primitive_media_transfer(
            {"items": [{"source": str(source), "target": str(target)}]}, ctx)
        self.assertEqual("failed", again["status"])
        self.assertEqual("TARGET_EXISTS", again["failed"][0]["code"])

    def test_contact_sheet_renders_labeled_grid(self):
        images = []
        for index, color in enumerate(("red", "blue", "green")):
            target = self.root / f"{index}.png"
            subprocess.run(
                [media_primitives.find_ffmpeg(), "-v", "error", "-y", "-f", "lavfi",
                 "-i", f"color=c={color}:s=160x120:d=1", "-frames:v", "1", str(target)],
                check=True)
            images.append({"path": str(target), "label": f"test {index + 1}"})
        result = media_primitives.build_contact_sheet(images, self.root / "sheet.png",
                                                      columns=2)
        self.assertEqual("ok", result["status"])
        self.assertTrue((self.root / "sheet.png").is_file())


if __name__ == "__main__":
    unittest.main()
