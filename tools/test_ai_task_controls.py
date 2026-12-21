"""Behavioral regressions for default access, trusted grants, discovery and budgets."""
import io
import json
import tempfile
import time
import unittest
from pathlib import Path
from unittest.mock import patch

from ai_maintenance import errors, execution, mcp_server, registry, task_controls, recipes


class TrustedGrantTests(unittest.TestCase):
    def test_task_grant_also_covers_recipe_primitive(self):
        with tempfile.TemporaryDirectory() as directory:
            grant_path = Path(directory) / "grant.json"
            env = {"QIMENG_API_BASE": "http://127.0.0.1:18568",
                   "QIMENG_AI_AUTHORIZATION_FILE": str(grant_path),
                   "QIMENG_AI_GRANTED_PERMISSIONS": "read,local.files.write"}
            step = {"id": "transfer", "primitive": "media.transfer"}
            payload = {"source": "synthetic-a", "target": "synthetic-b"}
            ctx = recipes.RunContext(env, Path(directory) / "run")
            for allowed, expect_success in (("author.create", False), ("media.transfer", True)):
                grant_path.write_text(json.dumps({"version": 1, "apiBase": env["QIMENG_API_BASE"],
                    "expiresAt": time.time() + 60,
                    "allow": [{"tool": allowed, "arguments": {"source": "synthetic-a"}}]}), encoding="utf-8")
                config = execution.load_config(env)
                with patch.dict(recipes.PRIMITIVES, {"media.transfer": lambda *_: {"status": "ok"}}):
                    if expect_success:
                        result = recipes._run_step(step, {}, ctx, {}, {}, config, True,
                                                   payload=payload, authorized=True)
                        self.assertEqual("ok", result["status"])
                    else:
                        with self.assertRaises(errors.ToolError) as caught:
                            recipes._run_step(step, {}, ctx, {}, {}, config, True,
                                              payload=payload, authorized=True)
                        self.assertEqual("AUTHORIZATION_MISMATCH", caught.exception.code)
                self.assertEqual(0, config.budget.report()["pendingWrites"])

    def test_default_read_only_and_explicit_grants(self):
        config = execution.load_config({})
        self.assertEqual(frozenset({"read"}), config.granted_permissions)
        with self.assertRaises(errors.ToolError) as caught:
            execution.execute_tool("author.create", {"displayName": "synthetic", "confirm": True},
                                   env={}, config=config)
        self.assertEqual("PERMISSION_DENIED", caught.exception.code)
        self.assertIn("author.profile.write", execution.load_config(
            {"QIMENG_AI_GRANTED_PERMISSIONS": "read,author.profile.write"}).granted_permissions)

    def test_grant_binds_target_action_arguments_and_expiry(self):
        spec = registry.get("author.upsert")
        with tempfile.TemporaryDirectory() as directory:
            path = Path(directory) / "grant.json"
            grant = {"version": 1, "apiBase": "http://127.0.0.1:18568", "expiresAt": time.time() + 60,
                     "allow": [{"tool": spec.id, "arguments": {"action": "create", "displayName": "authorized"}}]}
            path.write_text(json.dumps(grant), encoding="utf-8")
            env = {"QIMENG_API_BASE": grant["apiBase"], "QIMENG_AI_AUTHORIZATION_FILE": str(path)}
            task_controls.authorize(spec, {"action": "create", "displayName": "authorized", "confirm": True}, env)
            for payload, override in [({"action": "create", "displayName": "other", "confirm": True}, {}),
                                      ({"action": "create", "displayName": "authorized"}, {"QIMENG_API_BASE": "http://127.0.0.1:18569"})]:
                with self.assertRaises(errors.ToolError) as caught:
                    task_controls.authorize(spec, payload, {**env, **override})
                self.assertEqual("AUTHORIZATION_MISMATCH", caught.exception.code)
            grant["expiresAt"] = time.time() - 1
            path.write_text(json.dumps(grant), encoding="utf-8")
            with self.assertRaises(errors.ToolError) as caught:
                task_controls.authorize(spec, {"action": "create", "displayName": "authorized"}, env)
            self.assertEqual("AUTHORIZATION_EXPIRED", caught.exception.code)

    def test_missing_and_malformed_grants_fail_closed(self):
        spec = registry.get("author.upsert")
        with tempfile.TemporaryDirectory() as directory:
            path = Path(directory) / "grant.json"
            for content in (None, "not json", "[]", '{"version":1,"expiresAt":true}'):
                if content is not None:
                    path.write_text(content, encoding="utf-8")
                with self.assertRaises(errors.ToolError):
                    task_controls.authorize(spec, {"action": "create", "confirm": True},
                        {"QIMENG_AI_AUTHORIZATION_FILE": str(path)})


class BudgetTests(unittest.TestCase):
    def test_pending_write_blocks_other_client_until_completion(self):
        with tempfile.TemporaryDirectory() as directory:
            env = {"QIMENG_AI_TASK_ID": "synthetic-write", "QIMENG_AI_STATE_DIR": directory}
            first = task_controls.SessionBudget(env)
            key = first.reserve("write", {"id": "one"}, side_effects=True)
            second = task_controls.SessionBudget(env)
            with self.assertRaises(errors.ToolError) as caught:
                second.reserve("write", {"id": "two"}, side_effects=True)
            self.assertEqual("TASK_OPERATION_PENDING", caught.exception.code)
            read_key = second.reserve("readback", {"id": "one"})
            second.complete(read_key, {"status": "applied"})
            self.assertEqual(1, second.report()["pendingWrites"])
            first.complete(key, {"status": "applied"})
            second.reserve("write", {"id": "two"}, side_effects=True)

    def test_concurrent_read_reservations_count_towards_no_progress_limit(self):
        budget = task_controls.SessionBudget({"QIMENG_AI_MAX_UNCHANGED": "2"})
        first = budget.reserve("same", {})
        second = budget.reserve("same", {})
        with self.assertRaises(errors.ToolError) as caught:
            budget.reserve("same", {})
        self.assertEqual("TASK_NO_PROGRESS", caught.exception.code)
        budget.complete(first, {"value": 1})
        budget.complete(second, {"value": 1})

    def test_uncertain_write_remains_pending_and_preflight_error_does_not(self):
        config = execution.load_config({})
        with self.assertRaises(errors.ToolError):
            execution.execute_tool("author.create", {"confirm": True}, env={}, config=config)
        self.assertEqual(0, config.budget.report()["pendingWrites"])

        def interrupted(mark_started):
            mark_started()
            raise RuntimeError("synthetic disconnect after operation")

        with self.assertRaises(RuntimeError) as caught:
            execution.controlled_action("synthetic.write", {}, interrupted,
                                        env={}, config=config, side_effects=True)
        self.assertTrue(caught.exception.operation_may_have_completed)
        self.assertEqual(1, config.budget.report()["pendingWrites"])

    def test_handler_input_rejection_can_be_corrected_without_pending_write(self):
        config = execution.load_config({})

        def rejected(mark_started):
            mark_started()
            raise errors.invalid_input("synthetic invalid source")

        with self.assertRaises(errors.ToolError):
            execution.controlled_action("synthetic.write", {"bad": True}, rejected,
                env={}, config=config, side_effects=True)
        self.assertEqual(0, config.budget.report()["pendingWrites"])

    def test_task_budget_survives_new_client_instances(self):
        with tempfile.TemporaryDirectory() as directory:
            env = {"QIMENG_AI_TASK_ID": "synthetic-task", "QIMENG_AI_STATE_DIR": directory,
                   "QIMENG_AI_MAX_CALLS": "1"}
            first = task_controls.SessionBudget(env)
            first.reserve("query", {})
            second = task_controls.SessionBudget(env)
            self.assertEqual("task", second.report()["scope"])
            self.assertEqual(1, second.report()["calls"])
            with self.assertRaises(errors.ToolError) as caught:
                second.reserve("query", {"cursor": "new"})
            self.assertEqual("TASK_BUDGET_EXHAUSTED", caught.exception.code)

    def test_explicit_prewrite_rejection_does_not_lock_later_writes(self):
        for rejected in (errors.precondition_failed("source changed", mutation_rejected=True),
                         errors.lease_lost("maintenance.heartbeat")):
            config = execution.load_config({})
            def operation(mark_started):
                mark_started()
                raise rejected
            with self.assertRaises(errors.ToolError):
                execution.controlled_action("synthetic.write", {}, operation,
                    env={}, config=config, side_effects=True)
            self.assertEqual(0, config.budget.report()["pendingWrites"])

    def test_unqualified_precondition_can_follow_partial_effects(self):
        config = execution.load_config({})
        def operation(mark_started):
            mark_started()
            raise errors.precondition_failed("later step changed")
        with self.assertRaises(errors.ToolError):
            execution.controlled_action("synthetic.write", {}, operation,
                env={}, config=config, side_effects=True)
        self.assertEqual(1, config.budget.report()["pendingWrites"])

    def test_media_probe_denied_input_can_be_corrected_in_same_task(self):
        from ai_maintenance import tools_research
        config = execution.load_config({"QIMENG_AI_GRANTED_PERMISSIONS": "read,research"})
        for _ in range(2):
            with patch.object(tools_research, "_input_path", side_effect=errors.path_not_authorized("files[]")):
                with self.assertRaises(errors.ToolError) as caught:
                    execution.execute_tool(
                        "research.tool",
                        {"action": "media_probe", "files": ["synthetic-denied"]},
                        env={}, config=config)
            self.assertEqual("PATH_NOT_AUTHORIZED", caught.exception.code)
            self.assertEqual(0, config.budget.report()["pendingWrites"])

    def test_total_calls_are_reserved_before_side_effects(self):
        budget = task_controls.SessionBudget({"QIMENG_AI_MAX_CALLS": "2"})
        budget.reserve("query", {"cursor": "a"})
        budget.reserve("write", {"confirm": True})
        with self.assertRaises(errors.ToolError) as caught:
            budget.reserve("write", {"confirm": True})
        self.assertEqual("TASK_BUDGET_EXHAUSTED", caught.exception.code)
        self.assertEqual(2, budget.report()["calls"])

    def test_unchanged_results_stop_but_new_pages_continue(self):
        budget = task_controls.SessionBudget({"QIMENG_AI_MAX_UNCHANGED": "2"})
        for _ in range(2):
            key = budget.reserve("query", {})
            budget.complete(key, {"status": "pending"})
        with self.assertRaises(errors.ToolError) as caught:
            budget.reserve("query", {})
        self.assertEqual("TASK_NO_PROGRESS", caught.exception.code)
        budget.reserve("query", {"cursor": "next"})

    def test_changed_state_resets_no_progress_counter(self):
        budget = task_controls.SessionBudget({"QIMENG_AI_MAX_UNCHANGED": "2"})
        for status in ("queued", "running", "done"):
            key = budget.reserve("query", {})
            budget.complete(key, {"status": status})
        budget.reserve("query", {})

    def test_time_and_invalid_budget(self):
        with patch.object(task_controls.time, "monotonic", return_value=10):
            budget = task_controls.SessionBudget({"QIMENG_AI_MAX_SECONDS": "1"})
        with patch.object(task_controls.time, "monotonic", return_value=12):
            with self.assertRaises(errors.ToolError) as caught:
                budget.reserve("query", {})
        self.assertEqual("TASK_BUDGET_EXHAUSTED", caught.exception.code)
        for value in ("0", "x", "10001"):
            with self.assertRaises(errors.ToolError):
                task_controls.SessionBudget({"QIMENG_AI_MAX_CALLS": value})


class PendingWriteRecoveryTests(unittest.TestCase):
    """TASK_OPERATION_PENDING 可恢复（2026-11-28 死锁修复）：服务端自检可判定即
    核销并继续；判定不了保持拒绝并给出 pendingWrites/核销指引；权限与预算未放宽。"""

    def _config_with_pending(self, directory, tool="asset.upload", payload=None):
        env = {"QIMENG_AI_TASK_ID": "recover-write", "QIMENG_AI_STATE_DIR": directory}
        config = execution.load_config(env)
        payload = payload or {"fileName": "a.png", "directory": "sub", "libraryId": "lib-1"}
        key = config.budget.reserve(tool, payload, side_effects=True)
        config.budget.fail(key, {"error": "INTERRUPTED"}, uncertain=True)
        return env, config, key, payload

    def test_pending_side_effects_are_listed_and_discardable(self):
        with tempfile.TemporaryDirectory() as directory:
            _env, config, key, _payload = self._config_with_pending(directory)
            entries = config.budget.pending_side_effects()
            self.assertEqual(1, len(entries))
            self.assertEqual(key, entries[0]["requestHash"])
            self.assertNotIn("path", entries[0]["identity"])
            self.assertTrue(config.budget.discard_pending(key, reason="server-readback"))
            self.assertEqual([], config.budget.pending_side_effects())
            self.assertEqual(0, config.budget.report()["pendingWrites"])
            self.assertFalse(config.budget.discard_pending(key))

    def test_controlled_action_runs_after_probe_resolves_pending(self):
        with tempfile.TemporaryDirectory() as directory:
            env, config, key, payload = self._config_with_pending(directory)
            with patch.object(execution, "_resolve_pending_writes",
                              return_value=([key], [])):
                result = execution.controlled_action(
                    "asset.upload", payload, lambda mark: {"status": "applied"},
                    env=env, config=config, side_effects=True)
            self.assertEqual("applied", result["status"])

    def test_controlled_action_keeps_blocking_when_probe_undetermined(self):
        with tempfile.TemporaryDirectory() as directory:
            env, config, key, payload = self._config_with_pending(directory)
            entry = config.budget.pending_side_effects()[0]
            with patch.object(execution, "_resolve_pending_writes",
                              return_value=([], [entry])):
                with self.assertRaises(errors.ToolError) as caught:
                    execution.controlled_action(
                        "asset.upload", {"fileName": "other.png"},
                        lambda mark: {"status": "applied"},
                        env=env, config=config, side_effects=True)
            self.assertEqual("TASK_OPERATION_PENDING", caught.exception.code)
            self.assertEqual([{"tool": "asset.upload", "requestHash": key}],
                             caught.exception.details["pendingWrites"])
            self.assertIn("reconcileCommand", caught.exception.details)

    def test_no_api_client_keeps_pending_unresolved(self):
        with tempfile.TemporaryDirectory() as directory:
            _env, config, _key, _payload = self._config_with_pending(directory)
            resolved, unresolved = execution._resolve_pending_writes(config, {})
            self.assertEqual([], resolved)
            self.assertEqual(1, len(unresolved))

    def test_probe_matches_exact_and_conflict_variant_names(self):
        class FakeClient:
            def __init__(self, items):
                self.items = items

            def get(self, path, query=None):
                return {"items": self.items}

        entry = {"identity": {"libraryId": "lib", "fileName": "a.png", "directory": "sub"}}
        self.assertTrue(execution._probe_pending_entry(
            entry, FakeClient([{"fileName": "a.png"}])))
        self.assertTrue(execution._probe_pending_entry(
            entry, FakeClient([{"fileName": "a (2).png"}])))
        self.assertFalse(execution._probe_pending_entry(
            entry, FakeClient([{"fileName": "b.png"}])))
        self.assertIsNone(execution._probe_pending_entry(
            {"identity": {}}, FakeClient([{"fileName": "a.png"}])))


class LazyDiscoveryTests(unittest.TestCase):
    def test_long_original_rule_is_readable_beyond_excerpt(self):
        from ai_maintenance import catalog as catalog_mod, model_output
        from ai_maintenance.runtime import ToolContext
        with tempfile.TemporaryDirectory(prefix="qimeng-rule-page-") as tmp:
            env = {
                "QIMENG_API_BASE": "http://127.0.0.1:8420",
                "QIMENG_API_TOKEN": "synthetic-token-rule",
                "QIMENG_AI_STATE_DIR": tmp,
            }
            config = execution.load_config(env)
            original = {"text": "规则后半段也必须可读取" * 500}
            config.rules["mediaOrganize"] = original
            ctx = ToolContext(client=None, rules=config.rules, env=env,
                              rulepack_version=config.rulepack_version)
            excerpt = catalog_mod.platform_context(ctx, {"domain": "media"})
            self.assertTrue(excerpt["truncated"])
            self.assertIn("mediaOrganize", excerpt["truncatedSections"])

            presented = model_output.present_result(
                "guide", original, env=env, rulepack_version=config.rulepack_version)
            self.assertTrue(presented["truncated"])
            self.assertIn("resultRef", presented)
            fragments = []
            cursor = None
            while True:
                page = model_output.read_result(
                    ctx,
                    {"resultRef": presented["resultRef"], "path": "/text",
                     "cursor": cursor, "limit": 500},
                )
                self.assertLess(len(json.dumps(page, ensure_ascii=False).encode()), 12288)
                fragments.append(page["value"])
                cursor = page["nextCursor"]
                if cursor is None:
                    break
            self.assertEqual(original["text"], "".join(fragments))

    def test_cold_discovery_is_small_and_requested_tool_is_published(self):
        output = io.StringIO()
        server = mcp_server.McpServer(env={"QIMENG_AI_MCP_DISCOVERY": "lazy"}, stdout=output)
        cold = server._tools_list()["tools"]
        full = mcp_server.McpServer(env={"QIMENG_AI_MCP_DISCOVERY": "full"})._tools_list()["tools"]
        self.assertLess(len(json.dumps(cold)), len(json.dumps(full)) / 2)
        self.assertNotIn("author.query", {item["name"] for item in cold})
        result = server._tools_call(1, {"name": "guide",
                                     "arguments": {"scene": "author"}}, set())
        self.assertFalse(result["result"]["isError"])
        self.assertIn("author.query", {item["name"] for item in server._tools_list()["tools"]})
        self.assertEqual("notifications/tools/list_changed", json.loads(output.getvalue())["method"])

    def test_discovery_does_not_expand_domain_or_grant_permission(self):
        server = mcp_server.McpServer(env={"QIMENG_AI_MCP_DOMAINS": "media"}, stdout=io.StringIO())
        server._publish_discovered("guide", {"tools": ["author.upsert"]})
        self.assertNotIn("author.upsert", {spec.id for spec in server._visible_tools()})
        self.assertIn("read_ref", {spec.id for spec in server._visible_tools()})
        catalog_view = server._scope_discovery_result("platform.catalog",
            {"tools": [{"id": "author.upsert", "enabled": True}]})
        self.assertFalse(catalog_view["tools"][0]["exposedInConnection"])
        self.assertTrue(catalog_view["tools"][0]["disabled"])
        context = server._scope_discovery_result("platform.context",
            {"tools": [{"id": "author.upsert"}], "next": ["author.upsert"]})
        self.assertEqual([], context["next"])
        with self.assertRaises(errors.ToolError) as caught:
            execution.execute_tool("author.upsert", {"action": "create", "displayName": "synthetic"}, env={})
        self.assertEqual("PERMISSION_DENIED", caught.exception.code)


if __name__ == "__main__":
    unittest.main()
