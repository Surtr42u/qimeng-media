"""目录规范化与计划实例绑定回归（v4 精简版）。

保留非退役的核心安全回归：目录路径穿越拦截、plans 跨实例绑定校验。
（已退役的 v2 两阶段 author.cleanup.* / asset.authors.apply 回归按 D-01 移除。）
"""
from __future__ import annotations

import unittest

from ai_maintenance import errors, plans, tools_media
from ai_maintenance.runtime import ToolContext

MEDIA_FAMILY = "守望先锋 朱诺"


class _FakeClient:
    def __init__(self, assets_page, libraries):
        self.assets_page = assets_page
        self.libraries = libraries
        self.seen = []

    def get(self, path, query=None):
        self.seen.append((path, dict(query or {})))
        if path == "/api/v1/libraries":
            return self.libraries
        if path == "/api/v1/assets":
            return self.assets_page
        raise AssertionError("unexpected path: " + path)


class MediaDirectoryTest(unittest.TestCase):
    RAW = ["browser_a.png", "browser_b.png"]

    def assets_page(self):
        items = [{"id": "old-1", "fileName": f"{MEDIA_FAMILY} 1.png"},
                 {"id": "raw-1", "fileName": self.RAW[0]},
                 {"id": "raw-2", "fileName": self.RAW[1]}]
        return {"items": items, "nextCursor": None}

    def groups(self):
        return [{"family": MEDIA_FAMILY,
                 "files": [{"name": name} for name in self.RAW],
                 "confidence": 1.0, "confirmed": True}]

    def test_subdirectory_filter_is_sent_to_server(self):
        client = _FakeClient(self.assets_page(), [{"id": "lib-1", "name": "合成库"}])
        ctx = ToolContext(client=client, rules={"mediaOrganize": {}}, env={}, target="127.0.0.1:18080", rulepack_version="2026-12-06.1")
        result = tools_media.media_organize_prepare(
            ctx, {"libraryId": "lib-1", "directory": "合集/朱诺", "groups": self.groups()})
        queries = [q for p, q in client.seen if p == "/api/v1/assets"]
        self.assertEqual("合集/朱诺", queries[0]["directory"])
        self.assertEqual([2], result["plan"]["impact"]["workNumbers"])
        self.assertEqual("合集/朱诺", result["plan"]["target"]["directory"])

    def test_root_directory_sends_empty_string_and_keeps_files_without_relpath(self):
        client = _FakeClient(self.assets_page(), [{"id": "lib-1", "name": "合成库"}])
        ctx = ToolContext(client=client, rules={"mediaOrganize": {}}, env={}, target="127.0.0.1:18080", rulepack_version="2026-12-06.1")
        result = tools_media.media_organize_prepare(
            ctx, {"libraryId": "lib-1", "groups": self.groups()})
        queries = [q for p, q in client.seen if p == "/api/v1/assets"]
        self.assertEqual("", queries[0]["directory"])
        self.assertEqual([2], result["plan"]["impact"]["workNumbers"])

    def test_invalid_directory_is_rejected_before_any_listing(self):
        client = _FakeClient(self.assets_page(), [{"id": "lib-1", "name": "合成库"}])
        ctx = ToolContext(client=client, rules={"mediaOrganize": {}}, env={}, target="127.0.0.1:18080", rulepack_version="2026-12-06.1")
        for value in ("../escape", "/abs/path", "C:\\media", "a//b", "a/./b"):
            with self.assertRaises(errors.ToolError) as caught:
                tools_media.media_organize_prepare(
                    ctx, {"libraryId": "lib-1", "directory": value, "groups": self.groups()})
            self.assertEqual("INVALID_INPUT", caught.exception.code)
        self.assertFalse([p for p, _ in client.seen if p == "/api/v1/assets"])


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
