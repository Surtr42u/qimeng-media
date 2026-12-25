"""目录规范化与计划实例绑定回归（v4 精简版）。

保留非退役的核心安全回归：目录路径穿越拦截、plans 跨实例绑定校验。
（已退役的 v2 两阶段 author.cleanup.* / asset.authors.apply 回归按 D-01 移除。）
"""
from __future__ import annotations

import unittest

from ai_maintenance import errors, media_naming, plans, tools_media, tools_organize
from ai_maintenance.runtime import ToolContext

MEDIA_FAMILY = "守望先锋 朱诺"


class _FakeClient:
    def __init__(self, assets_page, libraries):
        self.assets_page = assets_page
        self.libraries = libraries
        self.seen = []
        self.posts = []

    def get(self, path, query=None):
        self.seen.append((path, dict(query or {})))
        if path == "/api/v1/libraries":
            return self.libraries
        if path == "/api/v1/assets":
            return self.assets_page
        raise AssertionError("unexpected path: " + path)

    def post(self, path, json_body=None, timeout=None):
        self.posts.append((path, dict(json_body or {})))
        return {"applied": len((json_body or {}).get("items") or []), "failed": 0, "items": []}


class MediaDirectoryTest(unittest.TestCase):
    RAW = ["browser_a.png", "browser_b.png"]

    def current_names(self):
        return [f"{MEDIA_FAMILY} 1.png", *self.RAW]

    def groups(self):
        return [{"family": MEDIA_FAMILY,
                 "files": [{"name": name} for name in self.RAW],
                 "confidence": 1.0, "confirmed": True}]

    def test_subdirectory_filter_and_plan_directory(self):
        self.assertEqual("合集/朱诺", tools_media._directory({"directory": "合集/朱诺"}))
        plan = media_naming.prepare_plan(
            self.groups(), self.current_names(),
            instance="127.0.0.1:18080", library={"id": "lib-1", "name": "合成库"},
            directory="合集/朱诺")
        self.assertEqual([2], plan["impact"]["workNumbers"])
        self.assertEqual("合集/朱诺", plan["target"]["directory"])

        client = _FakeClient({"items": [], "nextCursor": None}, [{"id": "lib-1", "name": "合成库"}])
        ctx = ToolContext(client=client, rules={"mediaOrganize": {}}, env={},
                          target="127.0.0.1:18080", rulepack_version="2026-12-25.1")
        result = tools_organize.asset_organize(
            ctx, {"assetId": "raw-1", "targetDirectory": "合集/朱诺", "dryRun": True})
        self.assertEqual("dry_run", result["status"])
        self.assertEqual("合集/朱诺", client.posts[0][1]["items"][0]["targetDirectory"])

    def test_root_directory_normalizes_to_empty_string(self):
        self.assertEqual("", tools_media._directory({}))
        plan = media_naming.prepare_plan(
            self.groups(), self.current_names(),
            instance="127.0.0.1:18080", library={"id": "lib-1", "name": "合成库"})
        self.assertEqual([2], plan["impact"]["workNumbers"])
        self.assertEqual("", plan["target"]["directory"])

        client = _FakeClient({"items": [], "nextCursor": None}, [{"id": "lib-1", "name": "合成库"}])
        ctx = ToolContext(client=client, rules={"mediaOrganize": {}}, env={},
                          target="127.0.0.1:18080", rulepack_version="2026-12-25.1")
        result = tools_organize.asset_organize(
            ctx, {"assetId": "raw-1", "targetDirectory": "", "dryRun": True})
        self.assertEqual("dry_run", result["status"])
        self.assertEqual("", client.posts[0][1]["items"][0]["targetDirectory"])

    def test_invalid_directory_is_rejected_before_any_call(self):
        client = _FakeClient({"items": [], "nextCursor": None}, [{"id": "lib-1", "name": "合成库"}])
        ctx = ToolContext(client=client, rules={"mediaOrganize": {}}, env={},
                          target="127.0.0.1:18080", rulepack_version="2026-12-25.1")
        for value in ("../escape", "/abs/path", "C:\\media", "a//b", "a/./b"):
            with self.assertRaises(errors.ToolError) as caught:
                tools_media._directory({"directory": value})
            self.assertEqual("INVALID_INPUT", caught.exception.code)
            with self.assertRaises(errors.ToolError) as caught:
                tools_organize.asset_organize(
                    ctx, {"assetId": "raw-1", "targetDirectory": value, "dryRun": True})
            self.assertEqual("INVALID_INPUT", caught.exception.code)
        self.assertEqual([], client.posts)


class PlanInstanceBindingTest(unittest.TestCase):
    def make_plan(self, instance):
        return plans.make_plan(
            tool="author.upsert", tool_version="2.0.0", kind="profile.update",
            target={"instance": instance, "library": None, "objects": []},
            changes=[], impact={}, evidence=[],
            versions_info={"rulepackVersion": "r1", "openapiSha256": ""},
            confirmation={"required": False}, recoverable_steps=[], expected_readback=[])

    def test_verify_plan_rejects_cross_instance(self):
        plan = self.make_plan("127.0.0.1:18080")
        plans.verify_plan(plan, tool_id="author.upsert",
                          rulepack_version="r1", instance="127.0.0.1:18080")
        with self.assertRaises(errors.ToolError) as caught:
            plans.verify_plan(plan, tool_id="author.upsert",
                              rulepack_version="r1", instance="127.0.0.1:1")
        self.assertEqual("PRECONDITION_FAILED", caught.exception.code)
        self.assertEqual("instance_mismatch", caught.exception.details["reason"])


if __name__ == "__main__":
    unittest.main()
