"""Phase 5 v4（3.0.0 / 4.0.0 / 2026-12-26.1）MCP 契约与 §19/§20/§21/OBS/BL-MCP/T-04 核心单测。

覆盖：
- 精确 19 工具清单、tools/list 体积与估算 token ≤ 4,500、零 unavailable 噪音、严格版本锁；
- 11 场景 guide(scene) 全量 ≤ 2,048 B UTF-8、0 截断、别名路由、§20 TG 收敛、rulepack 0 一致性问题；
- env_paths.py 全部 QIMENG_* / SHIGUANG_BOT_ROOT 解析与全脱敏（正常与报错绝不回显真实路径/密钥）；
- 一步直执行 + dryRun、3 项高危 confirm=true 护栏、未确认预览态不占写预算/锁且超时不误报已执行；
- §19：asset.query cosOnly/includeCos 防误返 0、COS author.query 绝不误调 /sources、
  asset.ingest folder→paths 展开与越界/符号链接/库根内拦截、COS authorAttach=false 门禁、
  LIBRARY_MEDIA_TYPE_DISALLOWED 透传；
- §21：author.avatar.update base64/≤2MiB/魔数 MIME 校验、expectedAvatarUrl/expectedRevision 乐观锁、
  dryRun 冲突检测与 verifyReadback 零字节泄露；
- #30 补齐：read_ref（ref/resultRef/artifactRef/includeImage/includeContent/str|int cursor）、
  asset.ingest（defaults/operationId）、duplicate.manage 管理员会话红线说明。
"""
from __future__ import annotations

import base64
import copy
import http.server
import io
import json
import os
import shutil
import tempfile
import threading
import time
import unittest
from pathlib import Path
from unittest.mock import patch
from urllib import parse as urlparse

from ai_maintenance import (
    client as http_client,
    env_paths,
    errors,
    execution,
    fileref,
    guides,
    mcp_server,
    recipes,
    registry,
    rulepack,
    schema,
    tools_author_v2,
    tools_core,
    tools_duplicates,
    tools_files,
    tools_ingest_v2,
    tools_organize,
    tools_query,
    versions,
)
from ai_maintenance.runtime import ToolContext

ROOT = Path(__file__).resolve().parents[1]
OPENAPI = ROOT / "api" / "openapi.yaml"
RULES = ROOT / "tools" / "ai_maintenance" / "rules.json"

EXPECTED_19_TOOLS = (
    "guide",
    "read_ref",
    "health.check",
    "library.manage",
    "asset.query",
    "asset.detail",
    "asset.update",
    "asset.ingest",
    "asset.organize",
    "asset.sequence_gaps",
    "asset.trash",
    "duplicate.manage",
    "author.query",
    "author.upsert",
    "author.avatar.update",
    "files.browse",
    "research.work",
    "research.tool",
    "twitter.archive",
)

PNG_BYTES = b"\x89PNG\r\n\x1a\n" + b"\x00" * 32
JPEG_BYTES = b"\xff\xd8\xff\xe0" + b"\x00" * 32
GIF_BYTES = b"GIF89a" + b"\x00" * 32
WEBP_BYTES = b"RIFF\x20\x00\x00\x00WEBP" + b"\x00" * 24


class _StubClient:
    def __init__(self, *, get_map=None, post_map=None, put_map=None, delete_map=None, raw_get_map=None):
        self.get_map = dict(get_map or {})
        self.post_map = dict(post_map or {})
        self.put_map = dict(put_map or {})
        self.delete_map = dict(delete_map or {})
        self.raw_get_map = dict(raw_get_map or {})
        self.calls = []

    def _resolve(self, mapping, method, path, extra=None):
        self.calls.append((method, path, extra))
        if path not in mapping:
            raise AssertionError(f"unexpected {method} {path} ({extra})")
        val = mapping[path]
        if callable(val):
            return val(path, extra)
        if isinstance(val, list) and val and isinstance(val[0], tuple) and val[0][0] == "__seq__":
            return val.pop(0)[1]
        return val

    def get(self, path, query=None):
        return self._resolve(self.get_map, "GET", path, dict(query or {}))

    def post(self, path, json_body=None, timeout=None):
        return self._resolve(self.post_map, "POST", path, json_body)

    def put(self, path, json_body=None, timeout=None):
        return self._resolve(self.put_map, "PUT", path, json_body)

    def delete(self, path, query=None, timeout=None):
        extra = dict(query) if query is not None else None
        return self._resolve(self.delete_map, "DELETE", path, extra)

    def get_bytes(self, path, timeout=None):
        return self._resolve(self.raw_get_map, "GET_BYTES", path, None)

    def get_binary_meta(self, path, max_bytes=None, timeout=None):
        data, ctype = self._resolve(self.raw_get_map, "GET_BINARY_META", path, None)
        return {"status": 200, "contentType": ctype, "sizeBytes": len(data)}


class V4ContractAndBudgetTests(unittest.TestCase):
    def test_exact_19_tools_versions_and_zero_unavailable_noise(self):
        self.assertEqual("3.0.0", versions.PLATFORM_VERSION)
        self.assertEqual("4.0.0", versions.TOOL_CONTRACT_VERSION)
        self.assertEqual("2026-12-26.1", versions.RULES_VERSION)
        self.assertEqual("2026-12-26.1", versions.RULEPACK_VERSION)
        self.assertEqual(list(EXPECTED_19_TOOLS), registry.tool_ids())
        self.assertEqual(19, len(registry.TOOLS))
        for retired in (
            "maintenance.claim", "maintenance.heartbeat", "maintenance.inventory",
            "maintenance.status", "author.profile.prepare", "media.organize.prepare",
            "tg.purge", "bot.purge",
        ):
            self.assertIsNone(registry.get(retired), f"退役或禁止工具不应注册：{retired}")

        server = mcp_server.McpServer(env={"QIMENG_AI_MCP_DISCOVERY": "full"})
        tools_list = server._tools_list()
        tools = tools_list["tools"]
        self.assertEqual(list(EXPECTED_19_TOOLS), [item["name"] for item in tools])
        raw_json = json.dumps(tools_list, ensure_ascii=False, separators=(",", ":"))
        utf8_bytes = len(raw_json.encode("utf-8"))
        # 保守按 3.5 bytes/token 与 4 chars/token 双重估算，均严格 ≤ 4,500 tokens
        self.assertLessEqual(utf8_bytes / 3.5, 4500, f"tools/list bytes={utf8_bytes}")
        self.assertLessEqual(len(raw_json) / 4, 4500)
        for item in tools:
            self.assertNotIn("unavailable", item["description"].lower())
            self.assertNotIn("当前状态", item["description"])

        dup_desc = next(item["description"] for item in tools if item["name"] == "duplicate.manage")
        self.assertIn("similar", dup_desc)
        self.assertIn("管理员会话", dup_desc)
        self.assertIn("403", dup_desc)

    def test_strict_version_lock_and_zero_consistency_problems(self):
        rules = rulepack.load_rules(RULES)
        self.assertEqual("3.0.0", rules["platform"]["platformVersion"])
        self.assertEqual("4.0.0", rules["platform"]["toolContractVersion"])
        self.assertEqual("2026-12-26.1", rules["rulepackVersion"])
        self.assertEqual([], rulepack.consistency_problems(rules))

        with tempfile.TemporaryDirectory() as tmp:
            for field, bad_val in (("platformVersion", "2.0.0"), ("toolContractVersion", "3.0.0")):
                drifted = copy.deepcopy(rules)
                drifted["platform"][field] = bad_val
                p = Path(tmp) / f"drift-{field}.json"
                p.write_text(json.dumps(drifted, ensure_ascii=False), encoding="utf-8")
                with self.assertRaises(rulepack.RulepackError):
                    rulepack.load_rules(p)

    def test_schema_accepts_p2_aligned_fields(self):
        # #30: read_ref 支持 ref/resultRef/artifactRef/includeImage/includeContent 及 str/int cursor
        read_ref_schema = registry.get("read_ref").input_schema
        self.assertEqual([], schema.validate({"ref": "r1_abc", "cursor": "500"}, read_ref_schema))
        self.assertEqual([], schema.validate({"resultRef": "r1_abc", "cursor": 0}, read_ref_schema))
        self.assertEqual([], schema.validate({"artifactRef": "a1_abc", "includeImage": True}, read_ref_schema))
        self.assertEqual([], schema.validate({"artifactRef": "a1_abc", "includeContent": True}, read_ref_schema))

        # #30: asset.ingest 支持 defaults 与 operationId
        ingest_schema = registry.get("asset.ingest").input_schema
        self.assertEqual(
            [],
            schema.validate(
                {"libraryId": "lib-1", "paths": ["/tmp/a.jpg"], "defaults": {"move": False}, "operationId": "op-1"},
                ingest_schema,
            ),
        )

        # #32: twitter.archive 支持 mediaKeys 与 filenames
        tw_schema = registry.get("twitter.archive").input_schema
        self.assertEqual(
            [],
            schema.validate(
                {"action": "reject", "handle": "synthetic_coser", "mediaKeys": ["123:1"], "filenames": ["a.jpg"]},
                tw_schema,
            ),
        )

        # P6-2: duplicate.manage 支持 action="similar" 及视觉相似筛选参数 + 别名映射
        dup_schema = registry.get("duplicate.manage").input_schema
        self.assertEqual(
            [],
            schema.validate(
                {
                    "action": "similar",
                    "limit": 30,
                    "offset": 0,
                    "libraryId": "lib-1",
                    "kind": "normal",
                    "mediaType": "image",
                    "maxDhashDistance": 8,
                    "maxPhashDistance": 10,
                    "includeExact": False,
                },
                dup_schema,
            ),
        )
        self.assertEqual(
            ("duplicate.manage", {"action": "similar", "limit": 20}),
            registry.resolve_alias("duplicate.similar", {"limit": 20}),
        )
        # Wave 2: duplicate.manage 支持 ignores / ignore / unignore 及别名映射
        self.assertEqual(
            [],
            schema.validate({"action": "ignores", "scope": "similar", "limit": 50, "offset": 0}, dup_schema),
        )
        self.assertEqual(
            [],
            schema.validate(
                {
                    "action": "ignore",
                    "scope": "exact",
                    "assetIds": ["a1", "a2"],
                    "pairs": [{"assetIdA": "a1", "assetIdB": "a3"}],
                    "dryRun": True,
                },
                dup_schema,
            ),
        )
        self.assertEqual(
            [],
            schema.validate(
                {"action": "unignore", "scope": "similar", "assetIdA": "a1", "assetIdB": "a2", "dryRun": True},
                dup_schema,
            ),
        )
        self.assertEqual(
            ("duplicate.manage", {"action": "ignores", "scope": "exact"}),
            registry.resolve_alias("duplicate.ignores", {"scope": "exact"}),
        )
        self.assertEqual(
            ("duplicate.manage", {"action": "ignore", "scope": "exact", "assetIds": ["a1", "a2"]}),
            registry.resolve_alias("duplicate.ignore", {"scope": "exact", "assetIds": ["a1", "a2"]}),
        )
        self.assertEqual(
            ("duplicate.manage", {"action": "unignore", "scope": "similar", "assetIdA": "a1", "assetIdB": "a2"}),
            registry.resolve_alias("duplicate.unignore", {"scope": "similar", "assetIdA": "a1", "assetIdB": "a2"}),
        )


class GuideScenesAndTgBoundaryTests(unittest.TestCase):
    def test_all_11_scenes_under_2048_bytes_with_zero_truncation(self):
        rules = rulepack.load_rules(RULES)
        self.assertEqual(11, len(guides.SCENES))
        for scene in guides.SCENES:
            card = guides.render_guide(scene, rules=rules)
            raw = json.dumps(card, ensure_ascii=False, separators=(",", ":")).encode("utf-8")
            self.assertLessEqual(len(raw), guides.MAX_GUIDE_BYTES, f"{scene} exceeded 2048B: {len(raw)}")
            self.assertFalse(card.get("truncated", False), f"{scene} unexpectedly truncated")
            self.assertEqual(scene, card["scene"])
            self.assertEqual("2026-12-26.1", card["rulesVersion"])

    def test_scene_aliases_and_unknown_scene(self):
        cases = (
            (None, "overview"),
            ("", "overview"),
            ("x cos", "x_cos_archive"),
            ("twitter_archive", "x_cos_archive"),
            ("推特归档", "x_cos_archive"),
            ("tg", "external_tg_inbox"),
            ("拾光", "external_tg_inbox"),
            ("套图", "cos_pack_ingest"),
            ("番号", "av_library"),
            ("手机收件箱", "phone_inbox"),
            ("字幕", "subtitles"),
            ("缺号", "organize"),
            ("去重", "duplicates"),
            ("similar", "duplicates"),
            ("相似图", "duplicates"),
            ("ignore", "duplicates"),
            ("忽略", "duplicates"),
            ("头像", "author"),
        )
        for alias, expected in cases:
            canonical, _ = guides.resolve_scene(alias)
            self.assertEqual(expected, canonical, f"alias={alias!r}")

        with self.assertRaises(errors.ToolError) as caught:
            guides.resolve_scene("unknown_scene_xyz")
        self.assertEqual("INVALID_INPUT", caught.exception.code)
        self.assertEqual(list(guides.SCENES), caught.exception.details["availableScenes"])

    def test_section20_external_tg_inbox_converges_to_bot_tools(self):
        rules = rulepack.load_rules(RULES)
        card = guides.render_guide("external_tg_inbox", rules=rules)
        joined = "\n".join(card["rules"])
        self.assertIn("bot_archive_group", joined)
        self.assertIn("bot_purge_groups", joined)
        self.assertIn("likelyIncomplete", joined)
        self.assertIn("SOURCE_BUSY", joined)
        self.assertIn("INCOMPLETE_MEDIA", joined)
        self.assertIn("VIDEO_PROBE_TIMEOUT", joined)
        self.assertIn("localIngestReady", joined)
        self.assertIn("mode='upload'", joined)
        self.assertIn("guide('av_library')", joined)
        # 绝不自造 tg purge MCP 工具
        self.assertFalse(any("purge" in tool_id for tool_id in registry.tool_ids()))

        # guides.py 内置兜底卡片也同步包含 AV 分流与 upload 回退，且严格 ≤ 2048 B
        fallback_tg = guides.render_guide("external_tg_inbox", rules={})
        fb_raw = json.dumps(fallback_tg, ensure_ascii=False, separators=(",", ":")).encode("utf-8")
        self.assertLessEqual(len(fb_raw), guides.MAX_GUIDE_BYTES)
        self.assertFalse(fallback_tg.get("truncated", False))
        fb_joined = "\n".join(fallback_tg["rules"])
        self.assertIn("localIngestReady", fb_joined)
        self.assertIn("mode='upload'", fb_joined)
        self.assertIn("guide('av_library')", fb_joined)
        self.assertIn("VIDEO_PROBE_TIMEOUT", fb_joined)

        overview = guides.render_guide("overview", rules=rules)
        overview_joined = "\n".join(overview["rules"])
        self.assertIn("includeDiagnostics=true", overview_joined)
        self.assertIn("includeServerLogs=true", overview_joined)
        self.assertIn("includeClientLogs=true", overview_joined)

        regular = guides.render_guide("regular_ingest", rules=rules)
        regular_joined = "\n".join(regular["rules"])
        self.assertIn("likelyIncomplete", regular_joined)
        self.assertIn("SOURCE_BUSY", regular_joined)
        self.assertIn("INCOMPLETE_MEDIA", regular_joined)
        self.assertIn("nextAction", regular_joined)

    def test_duplicates_guide_documents_admin_session_boundary(self):
        rules = rulepack.load_rules(RULES)
        for source_rules in (rules, {}):
            card = guides.render_guide("duplicates", rules=source_rules)
            raw = json.dumps(card, ensure_ascii=False, separators=(",", ":")).encode("utf-8")
            self.assertLessEqual(len(raw), guides.MAX_GUIDE_BYTES)
            self.assertFalse(card.get("truncated", False))
            joined = "\n".join(card["rules"])
            self.assertIn("管理员会话", joined)
            self.assertIn("403", joined)
            self.assertIn("action='similar'", joined)
            self.assertIn("1024px", joined)
            self.assertIn("严禁自动删重", joined)
            self.assertIn("跨 SHA-256", joined)
            self.assertIn("action='ignores'", joined)
            self.assertIn("action='ignore'", joined)

    def test_gallery_13_root_tag_hygiene_in_ingest_and_organize_guides(self):
        rules = rulepack.load_rules(RULES)
        self.assertIn("13 根", rules["tags"]["policy"])
        self.assertIn("L2/L3", rules["tags"]["policy"])
        self.assertIn("library.manage(action='tags'", rules["tags"]["aiBoundary"])
        for scene in ("regular_ingest", "cos_pack_ingest", "organize"):
            for source_rules in (rules, {}):
                card = guides.render_guide(scene, rules=source_rules)
                raw = json.dumps(card, ensure_ascii=False, separators=(",", ":")).encode("utf-8")
                self.assertLessEqual(len(raw), guides.MAX_GUIDE_BYTES, f"{scene} exceeded 2048B")
                self.assertFalse(card.get("truncated", False), f"{scene} truncated")
                joined = "\n".join(card["rules"])
                self.assertIn("library.manage(action='tags', scope='image')", joined)
                self.assertIn("13 根", joined)
                self.assertIn("L2/L3", joined)
                self.assertIn("扁平根标签", joined)

    def test_avatar_cache_closure_guidance_in_author_ingest_and_x_cos_guides(self):
        rules = rulepack.load_rules(RULES)
        for scene in ("author", "regular_ingest", "x_cos_archive"):
            for source_rules in (rules, {}):
                card = guides.render_guide(scene, rules=source_rules)
                raw = json.dumps(card, ensure_ascii=False, separators=(",", ":")).encode("utf-8")
                self.assertLessEqual(len(raw), guides.MAX_GUIDE_BYTES, f"{scene} exceeded 2048B")
                self.assertFalse(card.get("truncated", False), f"{scene} truncated")
                joined = "\n".join(card["rules"])
                self.assertIn("avatar_fetch", joined, scene)
                self.assertIn("author.avatar.update", joined, scene)
                self.assertIn("verifyReadback=true", joined, scene)


class EnvPathsRedactionTests(unittest.TestCase):
    SEVEN_VARS = (
        env_paths.ENV_TWITTER_COOKIES_FILE,
        env_paths.ENV_TWITTER_REGISTRY_FILE,
        env_paths.ENV_TWITTER_STAGE_DIR,
        env_paths.ENV_TG_INBOX_DIR,
        env_paths.ENV_TG_STAGING_DIR,
        env_paths.ENV_SHIGUANG_BOT_ROOT,
        env_paths.ENV_AV_LIBRARY_DIR,
    )

    def test_all_7_env_vars_resolved_and_fully_redacted(self):
        dir_marker = "synth-dir-marker"
        with tempfile.TemporaryDirectory(prefix=dir_marker + "-") as tmp:
            root = Path(tmp)
            cookies = root / "synth_cookies.txt"
            cookie_marker = "-".join(("synthetic", "cookie", "value"))
            cookies.write_text("# Netscape placeholder\n" + cookie_marker + "\n", encoding="utf-8")
            reg = root / "targets_registry.json"
            reg.write_text('{"targets":[]}\n', encoding="utf-8")
            stage = root / "stage"
            tg_in = root / "tg_in"
            tg_st = root / "tg_st"
            bot = root / "bot"
            av = root / "av"
            for d in (stage, tg_in, tg_st, bot, av):
                d.mkdir()

            env = {
                env_paths.ENV_TWITTER_COOKIES_FILE: str(cookies),
                env_paths.ENV_TWITTER_REGISTRY_FILE: str(reg),
                env_paths.ENV_TWITTER_STAGE_DIR: str(stage),
                env_paths.ENV_TG_INBOX_DIR: str(tg_in),
                env_paths.ENV_TG_STAGING_DIR: str(tg_st),
                env_paths.ENV_SHIGUANG_BOT_ROOT: str(bot),
                env_paths.ENV_AV_LIBRARY_DIR: str(av),
                env_paths.ENV_AI_STORAGES: f"inbox={tg_in}",
            }

            # 正常解析与状态汇报
            for var in self.SEVEN_VARS:
                resolved = env_paths.resolve_env_path(var, env, must_exist=True)
                self.assertTrue(resolved.exists())

            status = env_paths.describe_env_status(env)
            encoded = json.dumps(status, ensure_ascii=False)
            self.assertNotIn(dir_marker, encoded)
            self.assertNotIn(cookie_marker, encoded)
            by_var = {item["envVar"]: item for item in status}
            for var in self.SEVEN_VARS:
                self.assertTrue(by_var[var]["configured"], var)
                self.assertTrue(by_var[var]["exists"], var)

            # 报错路径同样绝不回显真实绝对路径或密钥
            missing_dir = root / "missing_target_dir"
            bad_env = {
                env_paths.ENV_TWITTER_COOKIES_FILE: str(missing_dir / "missing.txt"),
                env_paths.ENV_TG_INBOX_DIR: f"relative/{dir_marker}",
                env_paths.ENV_AV_LIBRARY_DIR: str(root / ".." / dir_marker),
            }
            bad_status = json.dumps(env_paths.describe_env_status(bad_env), ensure_ascii=False)
            self.assertNotIn(dir_marker, bad_status)
            for var, expected_code in (
                (env_paths.ENV_TWITTER_COOKIES_FILE, "CONFIGURATION_ERROR"),
                (env_paths.ENV_TG_INBOX_DIR, "CONFIGURATION_ERROR"),
                (env_paths.ENV_AV_LIBRARY_DIR, "PATH_UNSAFE"),
                (env_paths.ENV_TWITTER_STAGE_DIR, "CONFIGURATION_ERROR"),
            ):
                with self.assertRaises(errors.ToolError) as caught:
                    env_paths.resolve_env_path(var, bad_env, must_exist=True)
                self.assertEqual(expected_code, caught.exception.code)
                err_text = json.dumps(caught.exception.to_dict(), ensure_ascii=False)
                self.assertIn(var, err_text)
                self.assertNotIn(dir_marker, err_text)


class ConfirmGuardrailAndPreviewPolicyTests(unittest.TestCase):
    def test_high_risk_actions_require_confirm_and_return_preview(self):
        client = _StubClient(
            get_map={
                "/api/v1/assets/a1": {"id": "a1", "fileName": "a.jpg", "libraryId": "lib-1", "relPath": "a.jpg", "sizeBytes": 10},
                "/api/v1/assets/a2": {"id": "a2", "fileName": "b.jpg", "libraryId": "lib-1", "relPath": "b.jpg", "sizeBytes": 10},
                "/api/v1/authors": [
                    {"id": "au-1", "displayName": "Src", "type": "regular", "fileCount": 1},
                    {"id": "au-2", "displayName": "Dst", "type": "regular", "fileCount": 2},
                ],
            }
        )
        ctx = ToolContext(client=client, rules={}, env={})

        from ai_maintenance import tools_duplicates, tools_trash

        for fn, payload in (
            (tools_trash.asset_trash_manage, {"action": "trash", "assetId": "a1"}),
            (tools_duplicates.duplicate_manage, {"action": "merge", "keepAssetId": "a1", "mergeAssetIds": ["a2"]}),
            (tools_author_v2.author_upsert, {"action": "merge", "sourceAuthorId": "au-1", "targetAuthorId": "au-2"}),
        ):
            with self.assertRaises(errors.ToolError) as caught:
                fn(ctx, payload)
            self.assertEqual("CONFIRM_REQUIRED", caught.exception.code)
            self.assertIn("preview", caught.exception.details)
        # 确认前零写请求
        self.assertTrue(all(method == "GET" for method, _, _ in client.calls))

    def test_unconfirmed_preview_does_not_take_write_budget_or_report_may_have_completed(self):
        # #30 item 2: 未传 confirm=true 的高危预览调用不占写预算、不误报 operationMayHaveCompleted
        trash_spec = registry.get("asset.trash")
        dup_spec = registry.get("duplicate.manage")
        upsert_spec = registry.get("author.upsert")
        self.assertTrue(registry.is_unconfirmed_preview(trash_spec, {"action": "trash", "assetId": "a1"}))
        self.assertFalse(registry.is_unconfirmed_preview(trash_spec, {"action": "trash", "assetId": "a1", "confirm": True}))
        self.assertFalse(registry.is_unconfirmed_preview(trash_spec, {"action": "restore", "trashId": "t1"}))
        self.assertTrue(registry.is_unconfirmed_preview(dup_spec, {"action": "merge"}))
        self.assertTrue(registry.is_unconfirmed_preview(upsert_spec, {"action": "merge"}))
        self.assertFalse(registry.is_unconfirmed_preview(upsert_spec, {"action": "create", "displayName": "x"}))

        def slow_preview(tool_id, payload):
            time.sleep(0.2)
            raise errors.confirm_required(tool_id, "preview", preview={})

        server = mcp_server.McpServer(
            env={"QIMENG_AI_MCP_DISCOVERY": "full"},
            execute=slow_preview,
            timeout_seconds=0.05,
        )
        preview_timeout = server.handle_message(
            {
                "jsonrpc": "2.0", "id": 1, "method": "tools/call",
                "params": {"name": "asset.trash", "arguments": {"action": "trash", "assetId": "a1"}},
            },
            set(),
        )
        self.assertEqual(mcp_server.CALL_TIMEOUT, preview_timeout["error"]["code"])
        self.assertFalse(preview_timeout["error"]["data"]["operationMayHaveCompleted"])

        confirmed_timeout = server.handle_message(
            {
                "jsonrpc": "2.0", "id": 2, "method": "tools/call",
                "params": {"name": "asset.trash", "arguments": {"action": "trash", "assetId": "a1", "confirm": True}},
            },
            set(),
        )
        self.assertEqual(mcp_server.CALL_TIMEOUT, confirmed_timeout["error"]["code"])
        self.assertTrue(confirmed_timeout["error"]["data"]["operationMayHaveCompleted"])


class Section19CosAndIngestTests(unittest.TestCase):
    def test_asset_query_cos_only_include_cos_and_auto_fallback(self):
        # 1) 显式透传 cosOnly / includeCos / 收件箱参数
        client = _StubClient(
            get_map={
                "/api/v1/assets": {"items": [{"id": "c1"}], "nextCursor": None},
            }
        )
        ctx = ToolContext(client=client, rules={}, env={})
        res = tools_query.asset_query(
            ctx,
            {"cosOnly": True, "missingAuthor": True, "sourceOrigin": "inferred", "recentDays": 14},
        )
        self.assertEqual(1, len(res["items"]))
        self.assertEqual("true", client.calls[0][2]["cosOnly"])
        self.assertEqual("true", client.calls[0][2]["missingAuthor"])
        self.assertEqual("inferred", client.calls[0][2]["sourceOrigin"])
        self.assertEqual(14, client.calls[0][2]["recentDays"])

        # 2) 传 COS libraryId 且省略 cosOnly/includeCos 时，首查返回空会自动附加 includeCos=true 重查
        calls = []

        def fake_assets(_path, query):
            calls.append(dict(query))
            if query.get("includeCos") == "true":
                return {"items": [{"id": "cos-asset-1"}], "nextCursor": None}
            return {"items": [], "nextCursor": None}

        client2 = _StubClient(
            get_map={
                "/api/v1/assets": fake_assets,
                "/api/v1/libraries": [{"id": "lib-cos", "name": "COS", "kind": "cos"}],
            }
        )
        res2 = tools_query.asset_query(ToolContext(client=client2, rules={}, env={}), {"libraryId": "lib-cos"})
        self.assertTrue(res2["cosAutoIncluded"])
        self.assertEqual(1, len(res2["items"]))
        self.assertEqual("true", calls[1]["includeCos"])

    def test_cos_author_query_never_calls_sources(self):
        client = _StubClient(
            get_map={
                "/api/v1/authors/cos_synth/profile": {
                    "authorId": "cos_synth",
                    "xProfile": {"url": "https://x.com/synthetic_coser", "biography": "bio"},
                },
                "/api/v1/authors": [{"id": "cos_synth", "displayName": "SynthCoser", "type": "cos"}],
            }
        )
        ctx = ToolContext(client=client, rules={}, env={})
        detail = tools_query.author_query(ctx, {"authorId": "cos_synth", "includeSources": True})
        self.assertEqual("cos", detail["type"])
        self.assertIsNone(detail["sources"])
        self.assertIn("xProfile", detail["sourcesSkippedReason"])
        self.assertFalse(any("/sources" in path for _, path, _ in client.calls))

    def test_asset_ingest_folder_expansion_guards_and_cos_author_attach_gate(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            storage = root / "inbox"
            pack = storage / "pack01"
            pack.mkdir(parents=True)
            (pack / "01.jpg").write_bytes(JPEG_BYTES)
            (pack / "02.png").write_bytes(PNG_BYTES)
            (pack / ".hidden.jpg").write_bytes(JPEG_BYTES)
            (pack / "readme.txt").write_text("ignore", encoding="utf-8")

            lib_root = root / "cos_library"
            lib_root.mkdir()
            in_lib_file = lib_root / "inside.jpg"
            in_lib_file.write_bytes(JPEG_BYTES)

            outside = root / "outside"
            outside.mkdir()
            (outside / "escape.jpg").write_bytes(JPEG_BYTES)

            cos_lib = {
                "id": "lib-cos",
                "name": "COS",
                "kind": "cos",
                "rootPath": str(lib_root),
                "allowedMediaTypes": ["image", "video"],
                "capabilities": {"authorAttach": False},
            }
            normal_lib = {
                "id": "lib-normal",
                "name": "Normal",
                "kind": "normal",
                "rootPath": str(root / "normal_lib"),
                "allowedMediaTypes": ["image"],
                "capabilities": {"authorAttach": True},
            }
            env = {"QIMENG_AI_STORAGES": f"inbox={storage};cosroot={lib_root}"}

            client = _StubClient(
                get_map={"/api/v1/libraries": [cos_lib, normal_lib]},
                post_map={
                    "/api/v1/libraries/lib-cos/ingest-local/batch": lambda _p, body: {
                        "total": len(body["items"]),
                        "ingested": len(body["items"]),
                        "failed": 0,
                        "items": [{"status": "ingested", "assetId": f"a-{i}"} for i in range(len(body["items"]))],
                    }
                },
            )
            ctx = ToolContext(client=client, rules={}, env=env)

            # 1) folder→paths 展开 + dryRun
            dry = tools_ingest_v2.asset_ingest(
                ctx,
                {"libraryId": "lib-cos", "folder": "pack01", "storageId": "inbox", "directory": "作者A/作品1", "dryRun": True},
            )
            self.assertEqual("dry_run", dry["status"])
            self.assertEqual(2, dry["count"])
            self.assertEqual(["01.jpg", "02.png"], [it["fileName"] for it in dry["items"]])
            self.assertFalse(any(m == "POST" for m, _, _ in client.calls))

            # 2) COS authorAttach=false 门禁：禁传 authorIds / newAuthorNames / source / characters
            for forbidden in (
                {"authorIds": ["au-1"]},
                {"newAuthorNames": ["NewAuthor"]},
                {"source": "作品"},
                {"characters": ["角色"]},
            ):
                with self.assertRaises(errors.ToolError) as caught:
                    tools_ingest_v2.asset_ingest(
                        ctx,
                        {"libraryId": "lib-cos", "folder": "pack01", "storageId": "inbox", **forbidden},
                    )
                self.assertEqual("INVALID_INPUT", caught.exception.code)
                self.assertIn("forbiddenFields", caught.exception.details)

            # 3) 越界路径拦截（.. 与存储根外）
            with self.assertRaises(errors.ToolError) as caught:
                tools_ingest_v2.asset_ingest(ctx, {"libraryId": "lib-cos", "folder": "../outside", "storageId": "inbox"})
            self.assertEqual("PATH_UNSAFE", caught.exception.code)

            with self.assertRaises(errors.ToolError) as caught:
                tools_ingest_v2.asset_ingest(ctx, {"libraryId": "lib-cos", "paths": [str(outside / "escape.jpg")]})
            self.assertEqual("NOT_IN_STORAGE_ROOT", caught.exception.code)

            # 4) 源文件位于已注册库根内被拦截
            with self.assertRaises(errors.ToolError) as caught:
                tools_ingest_v2.asset_ingest(ctx, {"libraryId": "lib-cos", "paths": [str(in_lib_file)]})
            self.assertEqual("SOURCE_IN_LIBRARY_ROOT", caught.exception.code)

            # 5) 正常执行调用 Go /ingest-local/batch
            applied = tools_ingest_v2.asset_ingest(
                ctx,
                {"libraryId": "lib-cos", "folder": "pack01", "storageId": "inbox", "directory": "作者A/作品1"},
            )
            self.assertEqual("applied", applied["status"])
            self.assertEqual(2, applied["ingested"])


class Section21AvatarUpdateTests(unittest.TestCase):
    def test_avatar_validation_mime_size_base64_and_optimistic_lock(self):
        b64_png = base64.b64encode(PNG_BYTES).decode("ascii")
        b64_webp = base64.b64encode(WEBP_BYTES).decode("ascii")

        put_bodies = []

        def fake_put(_path, body):
            put_bodies.append(dict(body))
            return {"authorId": "au-1", "contentType": "image/png", "sizeBytes": len(PNG_BYTES), "revision": 3}

        client = _StubClient(
            get_map={
                "/api/v1/authors/au-1/profile": {
                    "authorId": "au-1",
                    "avatarUrl": "https://example.invalid/avatar.png",
                    "revision": 2,
                },
            },
            put_map={"/api/v1/authors/au-1/profile/avatar": fake_put},
            raw_get_map={"/api/v1/authors/au-1/profile/avatar": (PNG_BYTES, "image/png")},
        )
        ctx = ToolContext(client=client, rules={}, env={})

        # 1) 非法 base64 / data: 前缀 / 非法魔数 / >2MiB 均在本地拒绝，零网络请求
        for bad_payload in (
            {"authorId": "au-1", "avatarDataBase64": "data:image/png;base64," + b64_png},
            {"authorId": "au-1", "avatarDataBase64": b64_png + "\n"},
            {"authorId": "au-1", "avatarDataBase64": "not-valid-base64!!!"},
            {"authorId": "au-1", "avatarDataBase64": base64.b64encode(b"<svg>not allowed</svg>").decode("ascii")},
            {"authorId": "au-1", "avatarDataBase64": base64.b64encode(PNG_BYTES + b"\x00" * (2 * 1024 * 1024)).decode("ascii")},
            {"authorId": "au-1"},
        ):
            with self.assertRaises(errors.ToolError) as caught:
                tools_author_v2.author_avatar_update(ctx, bad_payload)
            self.assertEqual("INVALID_INPUT", caught.exception.code)
        self.assertEqual([], client.calls)

        # 2) dryRun 乐观锁冲突检测
        with self.assertRaises(errors.ToolError) as caught:
            tools_author_v2.author_avatar_update(
                ctx,
                {"authorId": "au-1", "avatarDataBase64": b64_webp, "expectedRevision": 99, "dryRun": True},
            )
        self.assertEqual("CONFLICT", caught.exception.code)

        with self.assertRaises(errors.ToolError) as caught:
            tools_author_v2.author_avatar_update(
                ctx,
                {"authorId": "au-1", "avatarDataBase64": b64_webp, "expectedAvatarUrl": "https://example.invalid/other.png", "dryRun": True},
            )
        self.assertEqual("CONFLICT", caught.exception.code)

        # 3) 正常写入转发 expectedAvatarUrl & expectedRevision，并做离线回读校验且不回显原始字节/Base64
        result = tools_author_v2.author_avatar_update(
            ctx,
            {
                "authorId": "au-1",
                "avatarDataBase64": b64_png,
                "expectedAvatarUrl": "https://example.invalid/avatar.png",
                "expectedRevision": 2,
                "verifyReadback": True,
            },
        )
        self.assertEqual("applied", result["status"])
        self.assertEqual("image/png", result["detectedContentType"])
        self.assertEqual(1, len(put_bodies))
        self.assertEqual("https://example.invalid/avatar.png", put_bodies[0]["expectedAvatarUrl"])
        self.assertEqual(2, put_bodies[0]["expectedRevision"])
        self.assertTrue(result["readback"]["ok"])
        self.assertEqual("image/png", result["readback"]["contentType"])
        encoded_result = json.dumps(result, ensure_ascii=False)
        self.assertNotIn(b64_png, encoded_result)

    def test_avatar_from_local_path_validates_file_and_mime(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            good = root / "avatar.gif"
            good.write_bytes(GIF_BYTES)
            bad = root / "fake.png"
            bad.write_bytes(b"plain text not an image at all")
            env = {"QIMENG_AI_STORAGES": f"avatars={root}"}
            client = _StubClient(
                get_map={
                    "/api/v1/authors/au-2/profile": {
                        "authorId": "au-2",
                        "avatarUrl": "https://example.invalid/a.gif",
                        "revision": 1,
                    }
                }
            )
            ctx = ToolContext(client=client, rules={}, env=env)
            dry = tools_author_v2.author_avatar_update(
                ctx, {"authorId": "au-2", "avatarPath": str(good), "dryRun": True}
            )
            self.assertEqual("dry_run", dry["status"])
            self.assertEqual("image/gif", dry["detectedContentType"])

            with self.assertRaises(errors.ToolError) as caught:
                tools_author_v2.author_avatar_update(
                    ctx, {"authorId": "au-2", "avatarPath": str(bad), "dryRun": True}
                )
            self.assertEqual("INVALID_INPUT", caught.exception.code)

    def test_author_upsert_create_and_profile_emit_avatar_cache_next_action(self):
        avatar_url = "https://example.invalid/u.png"
        base_profile = {
            "authorId": "au-1",
            "revision": 1,
            "nickname": "Orig",
            "biography": "",
            "avatarUrl": "",
            "homepageUrl": "",
            "evidenceUrls": [],
            "status": "empty",
            "autoRefresh": False,
            "feedUrl": "",
            "trackUpdates": False,
        }

        # 1) create applied -> emits nextAction naming profile + avatar_fetch + author.avatar.update
        client = _StubClient(
            post_map={"/api/v1/authors": {"id": "au-new", "displayName": "NewAuthor"}},
        )
        ctx = ToolContext(client=client, rules={}, env={})
        dry_create = tools_author_v2.author_upsert(ctx, {"action": "create", "displayName": "NewAuthor", "dryRun": True})
        self.assertNotIn("nextAction", dry_create)
        created = tools_author_v2.author_upsert(ctx, {"action": "create", "displayName": "NewAuthor"})
        self.assertEqual("applied", created["status"])
        self.assertIn("author.upsert(action='profile'", created["nextAction"])
        self.assertIn("avatar_fetch", created["nextAction"])
        self.assertIn("author.avatar.update", created["nextAction"])
        self.assertIn("verifyReadback=true", created["nextAction"])
        self.assertIn("au-new", created["nextAction"])

        # 2) profile applied with changed non-empty avatarUrl -> avatarCacheRequired=True + nextAction
        prof_with_url = dict(base_profile, avatarUrl=avatar_url, revision=2)
        c2 = _StubClient(
            get_map={"/api/v1/authors/au-1/profile": dict(base_profile)},
            put_map={"/api/v1/authors/au-1/profile": dict(prof_with_url)},
        )
        dry_prof = tools_author_v2.author_upsert(
            ToolContext(client=c2, rules={}, env={}),
            {"action": "profile", "authorId": "au-1", "profile": {"avatarUrl": avatar_url}, "dryRun": True},
        )
        self.assertNotIn("nextAction", dry_prof)
        self.assertNotIn("avatarCacheRequired", dry_prof)
        applied_prof = tools_author_v2.author_upsert(
            ToolContext(client=c2, rules={}, env={}),
            {"action": "profile", "authorId": "au-1", "profile": {"avatarUrl": avatar_url}},
        )
        self.assertTrue(applied_prof["avatarCacheRequired"])
        self.assertIn("research.tool(action='avatar_fetch'", applied_prof["nextAction"])
        self.assertIn(avatar_url, applied_prof["nextAction"])
        self.assertIn("author.avatar.update", applied_prof["nextAction"])
        self.assertIn("verifyReadback=true", applied_prof["nextAction"])

        # 3) profile applied with empty avatarUrl -> NO nextAction / NO avatarCacheRequired
        c_empty = _StubClient(
            get_map={"/api/v1/authors/au-1/profile": dict(base_profile)},
            put_map={"/api/v1/authors/au-1/profile": dict(base_profile, biography="bio", revision=2)},
        )
        applied_empty = tools_author_v2.author_upsert(
            ToolContext(client=c_empty, rules={}, env={}),
            {"action": "profile", "authorId": "au-1", "profile": {"biography": "bio"}},
        )
        self.assertNotIn("nextAction", applied_empty)
        self.assertNotIn("avatarCacheRequired", applied_empty)

        # 4) profile unchanged with avatarCached=False -> emits nextAction; avatarCached=True -> silent
        c_uncached = _StubClient(
            get_map={"/api/v1/authors/au-1/profile": dict(prof_with_url, avatarCached=False)},
        )
        unchanged_uncached = tools_author_v2.author_upsert(
            ToolContext(client=c_uncached, rules={}, env={}),
            {"action": "profile", "authorId": "au-1", "profile": {"avatarUrl": avatar_url}},
        )
        self.assertEqual("unchanged", unchanged_uncached["status"])
        self.assertTrue(unchanged_uncached["avatarCacheRequired"])
        self.assertIn("avatar_fetch", unchanged_uncached["nextAction"])

        c_cached = _StubClient(
            get_map={"/api/v1/authors/au-1/profile": dict(prof_with_url, avatarCached=True)},
        )
        unchanged_cached = tools_author_v2.author_upsert(
            ToolContext(client=c_cached, rules={}, env={}),
            {"action": "profile", "authorId": "au-1", "profile": {"avatarUrl": avatar_url}},
        )
        self.assertEqual("unchanged", unchanged_cached["status"])
        self.assertNotIn("nextAction", unchanged_cached)
        self.assertNotIn("avatarCacheRequired", unchanged_cached)

        # 5) profile applied modifying biography only while avatarCached=False -> emits nextAction
        c_bio_uncached = _StubClient(
            get_map={"/api/v1/authors/au-1/profile": dict(prof_with_url, avatarCached=False)},
            put_map={"/api/v1/authors/au-1/profile": dict(prof_with_url, biography="bio2", avatarCached=False, revision=3)},
        )
        bio_res = tools_author_v2.author_upsert(
            ToolContext(client=c_bio_uncached, rules={}, env={}),
            {"action": "profile", "authorId": "au-1", "profile": {"biography": "bio2"}},
        )
        self.assertTrue(bio_res["avatarCacheRequired"])
        self.assertIn("author.avatar.update", bio_res["nextAction"])


def _start_loopback_stub(handler_cls):
    server = http.server.ThreadingHTTPServer(("127.0.0.1", 0), handler_cls)
    thread = threading.Thread(target=server.serve_forever, daemon=True)
    thread.start()
    return server, f"http://127.0.0.1:{server.server_address[1]}"


def _make_mcp_server(env: dict):
    server = mcp_server.McpServer(stdin=io.StringIO(), stdout=io.StringIO(), env=env)
    server.handle_message(
        {"jsonrpc": "2.0", "id": 0, "method": "initialize", "params": {"protocolVersion": "2025-03-26"}},
        set(),
    )
    return server


def _call_mcp_tool(server, name: str, arguments: dict) -> dict:
    resp = server.handle_message(
        {"jsonrpc": "2.0", "id": 1, "method": "tools/call", "params": {"name": name, "arguments": arguments}},
        set(),
    )
    return resp["result"]


class PilotRegressionTests(unittest.TestCase):
    """覆盖 ai-api-pilot 联调暴露的 3 类根因回归（纯 Python，零 Go 构建）。"""

    def test_recipe_media_ingest_omits_unset_optional_inputs_and_resumes(self):
        uploaded_records = []

        class Handler(http.server.BaseHTTPRequestHandler):
            def log_message(self, *_args):
                return

            def do_GET(self):
                parsed = urlparse.urlsplit(self.path)
                if parsed.path == "/api/v1/libraries":
                    body = json.dumps([
                        {
                            "id": "lib-1",
                            "name": "合成常规库",
                            "kind": "normal",
                            "rootPath": "/synth/lib",
                            "allowedMediaTypes": ["image", "video"],
                            "capabilities": {"authorAttach": True},
                        }
                    ]).encode("utf-8")
                    self.send_response(200)
                    self.send_header("Content-Type", "application/json")
                    self.send_header("Content-Length", str(len(body)))
                    self.end_headers()
                    self.wfile.write(body)
                    return
                self.send_response(404)
                self.end_headers()

            def do_POST(self):
                parsed = urlparse.urlsplit(self.path)
                length = int(self.headers.get("Content-Length") or "0")
                raw = self.rfile.read(length) if length > 0 else b""
                if parsed.path == "/api/v1/assets/upload":
                    qs = urlparse.parse_qs(parsed.query)
                    uploaded_records.append({"query": qs, "bytes": raw})
                    body = json.dumps({
                        "id": "asset-recipe-1",
                        "libraryId": qs.get("libraryId", [""])[0],
                        "relPath": qs.get("filename", [""])[0],
                        "sizeBytes": len(raw),
                    }).encode("utf-8")
                    self.send_response(201)
                    self.send_header("Content-Type", "application/json")
                    self.send_header("Content-Length", str(len(body)))
                    self.end_headers()
                    self.wfile.write(body)
                    return
                self.send_response(404)
                self.end_headers()

        srv, base_url = _start_loopback_stub(Handler)
        self.addCleanup(srv.server_close)
        self.addCleanup(srv.shutdown)

        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            src_dir = root / "sources"
            src_dir.mkdir()
            src_file = src_dir / "source.png"
            src_file.write_bytes(PNG_BYTES)
            state_dir = root / "recipe_state"
            env = {
                "QIMENG_API_BASE": base_url,
                "QIMENG_API_TOKEN": "unit-loopback-bearer-001",
                "QIMENG_AI_STORAGES": f"sources={src_dir}",
                "QIMENG_AI_READ_ROOTS": str(src_dir),
                "QIMENG_AI_GRANTED_PERMISSIONS": "all",
            }
            inputs = {
                "libraryId": "lib-1",
                "mode": "upload",
                "path": str(src_file),
                "fileName": "配方 1.png",
            }
            with self.assertRaises(recipes.RecipeError) as gate:
                recipes.run_recipe("media.ingest", inputs, env=env, state_dir=state_dir)
            self.assertEqual("RECIPE_CONFIRMATION_REQUIRED", gate.exception.code)
            self.assertEqual([], uploaded_records, "dryRun 阶段不得触发实际上传")

            state = json.loads((state_dir / "state.json").read_text(encoding="utf-8"))
            self.assertEqual("ok", state["steps"]["dryRun"]["status"])
            ingest_recipe = recipes.get_recipe("media.ingest", env)
            self.assertFalse(recipes._step_side_effects(ingest_recipe["steps"][0], {"dryRun": True}))
            self.assertTrue(recipes._step_side_effects(ingest_recipe["steps"][2], {"dryRun": False}))

            done = recipes.run_recipe(
                "media.ingest", inputs, env=env, state_dir=state_dir, confirm=True, resume=True
            )
            self.assertEqual("completed", done["status"])
            self.assertEqual(1, len(uploaded_records))
            self.assertEqual(["配方 1.png"], uploaded_records[0]["query"]["filename"])
            self.assertEqual(PNG_BYTES, uploaded_records[0]["bytes"])

        # 同时核验 media.batch 省略可选 source/character 时解析结果通过 asset.sequence_gaps Schema
        batch_recipe = recipes.get_recipe("media.batch", {})
        filled = recipes._fill_defaults(
            {"libraryId": "lib-1", "items": [{"assetId": "a-1", "newName": "新名 1.png"}]},
            batch_recipe["inputs"],
        )
        ctx = recipes.RunContext({}, Path("."), capabilities={})
        gaps_payload = recipes._resolve_step_input(
            batch_recipe["steps"][0]["input"], filled, {}, ctx, omit_none_refs=True
        )
        self.assertEqual({"libraryId": "lib-1"}, gaps_payload)
        self.assertEqual([], schema.validate(gaps_payload, registry.get("asset.sequence_gaps").input_schema))

    def test_asset_organize_rejects_path_traversal_and_maps_failed_status(self):
        client = _StubClient(
            post_map={
                "/api/v1/assets/batch-organize": lambda _p, body: {
                    "dryRun": body["dryRun"],
                    "applied": 1,
                    "skipped": 0,
                    "failed": 0,
                    "items": [{"assetId": body["items"][0]["assetId"], "status": "applied"}],
                }
            }
        )
        ctx = ToolContext(client=client, rules={}, env={})

        # 1) 路径穿越、路径分隔符、控制字符、\ufffd、Windows 非法字符与越界 targetDirectory 全部在本地拒绝，零 HTTP 调用
        for bad_payload in (
            {"assetId": "a-1", "newName": "../逃逸.png"},
            {"assetId": "a-1", "newName": "..\\逃逸.png"},
            {"assetId": "a-1", "newName": "sub/escape.png"},
            {"assetId": "a-1", "newName": ".."},
            {"assetId": "a-1", "newName": "bad\ufffd.png"},
            {"assetId": "a-1", "newName": "bad:name.png"},
            {"assetId": "a-1", "newName": "bad\x00.png"},
            {"assetId": "a-1", "newName": "   "},
            {"assetId": "a-1", "targetDirectory": "../outside"},
            {"assetId": "a-1", "targetDirectory": "/abs/dir"},
            {"assetId": "a-1", "namingPrefix": "bad/prefix"},
        ):
            with self.assertRaises(errors.ToolError) as caught:
                tools_organize.asset_organize(ctx, bad_payload)
            self.assertEqual("INVALID_INPUT", caught.exception.code)
        self.assertEqual([], client.calls)

        # 2) 合法带双空格正式文件名正常放行
        ok = tools_organize.asset_organize(ctx, {"assetId": "a-1", "newName": "精确  名称 1.png"})
        self.assertEqual("applied", ok["status"])
        self.assertEqual(1, len(client.calls))

        # 2b) 非空 namingPrefix 强制带 fillGaps=True（无论漏传或显式传 false）
        tools_organize.asset_organize(ctx, {"assetId": "a-1", "namingPrefix": "原神  甘雨"})
        tools_organize.asset_organize(ctx, {"assetId": "a-1", "namingPrefix": "原神  甘雨", "fillGaps": False})
        self.assertTrue(client.calls[-2][2]["items"][0]["fillGaps"])
        self.assertTrue(client.calls[-1][2]["items"][0]["fillGaps"])

        # 3) 通过真实 MCPServer：非法改名返回 isError=True + INVALID_INPUT；服务端 failed>0 返回 isError=True
        env = {
            "QIMENG_API_BASE": "http://127.0.0.1:18080",
            "QIMENG_API_TOKEN": "unit-loopback-bearer-001",
            "QIMENG_AI_GRANTED_PERMISSIONS": "all",
            "QIMENG_AI_MCP_DISCOVERY": "full",
        }
        server = _make_mcp_server(env)
        bad_resp = _call_mcp_tool(server, "asset.organize", {"assetId": "a-1", "newName": "../逃逸.png"})
        self.assertTrue(bad_resp["isError"])
        self.assertEqual("INVALID_INPUT", bad_resp["structuredContent"]["error"])

        partial_client = _StubClient(
            post_map={
                "/api/v1/assets/batch-organize": {
                    "dryRun": False,
                    "applied": 0,
                    "skipped": 0,
                    "failed": 1,
                    "items": [{"assetId": "a-1", "status": "failed", "errorCode": "INVALID_FILENAME"}],
                }
            }
        )
        failed_res = tools_organize.asset_organize(
            ToolContext(client=partial_client, rules={}, env={}),
            {"assetId": "a-1", "newName": "valid.png"},
        )
        self.assertEqual("failed", failed_res["status"])

    def test_author_upsert_profile_preserves_revision_and_avatar_roundtrip_via_real_http(self):
        state = {
            "profile": {
                "authorId": "au-1",
                "revision": 0,
                "nickname": "原昵称",
                "biography": "",
                "avatarUrl": "",
                "homepageUrl": "",
                "evidenceUrls": [],
                "status": "empty",
                "autoRefresh": False,
                "feedUrl": "",
                "trackUpdates": False,
                "lastCheckedAt": "",
                "lastSuccessAt": "",
                "lastError": "",
                "candidate": {"nickname": "", "biography": "", "avatarUrl": "", "homepageUrl": "", "evidenceUrls": []},
                "updates": [],
            },
            "avatar_bytes": None,
            "put_profile_bodies": [],
        }

        class Handler(http.server.BaseHTTPRequestHandler):
            def log_message(self, *_args):
                return

            def _send_json(self, code: int, payload: dict):
                raw = json.dumps(payload, ensure_ascii=False).encode("utf-8")
                self.send_response(code)
                self.send_header("Content-Type", "application/json")
                self.send_header("Content-Length", str(len(raw)))
                self.end_headers()
                self.wfile.write(raw)

            def do_GET(self):
                if self.path == "/api/v1/authors/au-1/profile":
                    self._send_json(200, state["profile"])
                    return
                if self.path == "/api/v1/authors/au-1/profile/avatar":
                    if not state["avatar_bytes"]:
                        self._send_json(404, {"code": "NOT_FOUND", "message": "no avatar"})
                        return
                    raw = state["avatar_bytes"]
                    self.send_response(200)
                    self.send_header("Content-Type", "image/png")
                    self.send_header("Content-Length", str(len(raw)))
                    self.end_headers()
                    self.wfile.write(raw)
                    return
                self._send_json(404, {"code": "NOT_FOUND"})

            def do_PUT(self):
                length = int(self.headers.get("Content-Length") or "0")
                body = json.loads(self.rfile.read(length).decode("utf-8"))
                if self.path == "/api/v1/authors/au-1/profile":
                    state["put_profile_bodies"].append(body)
                    if body.get("revision") != state["profile"]["revision"]:
                        self._send_json(409, {"code": "CONFLICT", "message": "revision mismatch"})
                        return
                    for key in ("nickname", "biography", "avatarUrl", "homepageUrl", "evidenceUrls",
                                "status", "autoRefresh", "feedUrl", "trackUpdates"):
                        if key not in body:
                            self._send_json(400, {"code": "INVALID_PARAM", "message": f"missing {key}"})
                            return
                        state["profile"][key] = body[key]
                    state["profile"]["revision"] += 1
                    self._send_json(200, state["profile"])
                    return
                if self.path == "/api/v1/authors/au-1/profile/avatar":
                    if "expectedRevision" in body and body["expectedRevision"] != state["profile"]["revision"]:
                        self._send_json(409, {"code": "CONFLICT", "message": "revision conflict"})
                        return
                    if "expectedAvatarUrl" in body and body["expectedAvatarUrl"] != state["profile"]["avatarUrl"]:
                        self._send_json(409, {"code": "CONFLICT", "message": "avatarUrl conflict"})
                        return
                    raw = base64.b64decode(body["avatarDataBase64"], validate=True)
                    state["avatar_bytes"] = raw
                    state["profile"]["revision"] += 1
                    self._send_json(200, {
                        "authorId": "au-1",
                        "revision": state["profile"]["revision"],
                        "avatarUrl": state["profile"]["avatarUrl"],
                        "contentType": "image/png",
                        "sizeBytes": len(raw),
                        "updated": True,
                    })
                    return
                self._send_json(404, {"code": "NOT_FOUND"})

        srv, base_url = _start_loopback_stub(Handler)
        self.addCleanup(srv.server_close)
        self.addCleanup(srv.shutdown)

        env = {
            "QIMENG_API_BASE": base_url,
            "QIMENG_API_TOKEN": "unit-loopback-bearer-001",
            "QIMENG_AI_GRANTED_PERMISSIONS": "all",
            "QIMENG_AI_MCP_DISCOVERY": "full",
        }
        server = _make_mcp_server(env)
        avatar_url = "https://example.invalid/synth-avatar.png"

        # 1) author.upsert(action="profile") 保留 revision 与未改动字段，不报 KeyError/INTERNAL_ERROR
        prof_resp = _call_mcp_tool(server, "author.upsert", {
            "action": "profile",
            "authorId": "au-1",
            "profile": {"biography": "合成简介", "avatarUrl": avatar_url},
        })
        self.assertFalse(prof_resp["isError"], prof_resp)
        prof_result = prof_resp["structuredContent"]["result"]
        self.assertEqual("applied", prof_result["status"])
        self.assertEqual(["biography", "avatarUrl"], prof_result["changedFields"])
        self.assertEqual(1, prof_result["profile"]["revision"])
        self.assertEqual(0, state["put_profile_bodies"][0]["revision"])
        self.assertEqual("原昵称", state["put_profile_bodies"][0]["nickname"])

        # 2) author.avatar.update 走真实 ApiClient PUT + GET get_binary_meta 往返校验
        b64_png = base64.b64encode(PNG_BYTES).decode("ascii")
        av_resp = _call_mcp_tool(server, "author.avatar.update", {
            "authorId": "au-1",
            "avatarDataBase64": b64_png,
            "expectedAvatarUrl": avatar_url,
            "expectedRevision": 1,
            "verifyReadback": True,
        })
        self.assertFalse(av_resp["isError"], av_resp)
        av_result = av_resp["structuredContent"]["result"]
        self.assertEqual("applied", av_result["status"])
        self.assertTrue(av_result["readback"]["ok"])
        self.assertEqual("image/png", av_result["readback"]["contentType"])
        self.assertEqual(len(PNG_BYTES), av_result["readback"]["sizeBytes"])
        self.assertNotIn(b64_png, json.dumps(av_result, ensure_ascii=False))

        # 3) 409 CONFLICT 透传 status=409
        stale_rev = _call_mcp_tool(server, "author.avatar.update", {
            "authorId": "au-1",
            "avatarDataBase64": b64_png,
            "expectedRevision": 99,
        })
        self.assertTrue(stale_rev["isError"])
        self.assertEqual(409, stale_rev["structuredContent"]["status"])

        wrong_url = _call_mcp_tool(server, "author.avatar.update", {
            "authorId": "au-1",
            "avatarDataBase64": b64_png,
            "expectedAvatarUrl": "https://example.invalid/other.png",
        })
        self.assertTrue(wrong_url["isError"])
        self.assertEqual(409, wrong_url["structuredContent"]["status"])


class DuplicateSimilarReviewTests(unittest.TestCase):
    """Phase 6 P6-2：duplicate.manage(action="similar") 只读视觉相似审阅回归。"""

    def test_similar_forward_defaults_filters_and_response_validation(self):
        sample_resp = {
            "totalGroups": 1,
            "truncated": False,
            "scannedAssets": 12,
            "progress": {
                "totalAssets": 12,
                "hashedAssets": 12,
                "pendingAssets": 0,
                "missingThumbAssets": 0,
                "progressPercent": 100.0,
                "running": False,
                "algoVersion": "v1",
            },
            "groups": [
                {
                    "groupId": "0123456789abcdef",
                    "minDhashDistance": 2,
                    "maxDhashDistance": 2,
                    "minPhashDistance": 3,
                    "maxPhashDistance": 3,
                    "libraryKinds": ["normal"],
                    "crossKind": False,
                    "recommendedKeepAssetId": "a1",
                    "items": [],
                }
            ],
        }
        client = _StubClient(
            get_map={
                "/api/v1/duplicates/similar": sample_resp,
                "/api/v1/duplicates": {"totalGroups": 0, "groups": []},
            }
        )
        ctx = ToolContext(client=client, rules={}, env={})

        # 1) 默认参数：limit=30, offset=0，不透传未传的 None 键
        res_default = tools_duplicates.duplicate_manage(ctx, {"action": "similar"})
        self.assertEqual("similar", res_default["action"])
        self.assertEqual(1, res_default["totalGroups"])
        self.assertEqual(12, res_default["scannedAssets"])
        self.assertEqual("0123456789abcdef", res_default["groups"][0]["groupId"])
        self.assertEqual(
            ("GET", "/api/v1/duplicates/similar", {"limit": 30, "offset": 0}),
            client.calls[0],
        )

        # 2) 全量参数透传（含边界值 0 / 20 / 100、libraryId 去首尾空白、includeExact=True/False）
        tools_duplicates.duplicate_manage(
            ctx,
            {
                "action": "similar",
                "limit": 100,
                "offset": 10,
                "libraryId": "  lib-cos  ",
                "kind": "cos",
                "mediaType": "animated_image",
                "maxDhashDistance": 0,
                "maxPhashDistance": 20,
                "includeExact": True,
            },
        )
        self.assertEqual(
            (
                "GET",
                "/api/v1/duplicates/similar",
                {
                    "limit": 100,
                    "offset": 10,
                    "libraryId": "lib-cos",
                    "kind": "cos",
                    "mediaType": "animated_image",
                    "maxDhashDistance": 0,
                    "maxPhashDistance": 20,
                    "includeExact": "true",
                },
            ),
            client.calls[1],
        )

        tools_duplicates.duplicate_manage(ctx, {"action": "similar", "includeExact": False})
        self.assertEqual("false", client.calls[2][2]["includeExact"])

        # 3) action="list" 零回归：仍允许 limit=200 并走 GET /api/v1/duplicates
        res_list = tools_duplicates.duplicate_manage(ctx, {"action": "list", "limit": 200})
        self.assertEqual("list", res_list["action"])
        self.assertEqual("/api/v1/duplicates", client.calls[3][1])
        self.assertEqual(200, client.calls[3][2]["limit"])

        # 4) 非对象响应报错 INTERNAL_ERROR
        bad_client = _StubClient(get_map={"/api/v1/duplicates/similar": []})
        with self.assertRaises(errors.ToolError) as caught:
            tools_duplicates.duplicate_manage(ToolContext(client=bad_client, rules={}, env={}), {"action": "similar"})
        self.assertEqual("INTERNAL_ERROR", caught.exception.code)

    def test_similar_rejects_invalid_inputs_without_network_call(self):
        client = _StubClient()
        ctx = ToolContext(client=client, rules={}, env={})
        bad_payloads = (
            {"action": "similar", "limit": 0},
            {"action": "similar", "limit": 101},
            {"action": "similar", "limit": True},
            {"action": "similar", "limit": "30"},
            {"action": "similar", "offset": -1},
            {"action": "similar", "offset": False},
            {"action": "similar", "libraryId": ""},
            {"action": "similar", "libraryId": "   "},
            {"action": "similar", "libraryId": 123},
            {"action": "similar", "kind": "unknown"},
            {"action": "similar", "mediaType": "audio"},
            {"action": "similar", "mediaType": "gif"},
            {"action": "similar", "maxDhashDistance": -1},
            {"action": "similar", "maxDhashDistance": 21},
            {"action": "similar", "maxDhashDistance": True},
            {"action": "similar", "maxPhashDistance": -1},
            {"action": "similar", "maxPhashDistance": 21},
            {"action": "similar", "maxPhashDistance": False},
            {"action": "similar", "includeExact": 1},
            {"action": "similar", "includeExact": 0},
            {"action": "similar", "includeExact": "true"},
            {"action": "similar", "includeExact": "false"},
            {"action": "auto_delete"},
        )
        for payload in bad_payloads:
            with self.assertRaises(errors.ToolError, msg=f"payload={payload!r}") as caught:
                tools_duplicates.duplicate_manage(ctx, payload)
            self.assertEqual("INVALID_INPUT", caught.exception.code, f"payload={payload!r}")
        self.assertEqual([], client.calls)

    def test_similar_readonly_no_confirm_and_merge_guard_via_mcp(self):
        dup_spec = registry.get("duplicate.manage")
        self.assertEqual(("read", True, False, True), registry.effective_policy(dup_spec, {"action": "similar"}))
        self.assertFalse(registry.is_unconfirmed_preview(dup_spec, {"action": "similar"}))
        self.assertTrue(registry.is_unconfirmed_preview(dup_spec, {"action": "merge"}))

        recorded_queries: list[dict] = []

        class Handler(http.server.BaseHTTPRequestHandler):
            def log_message(self, *_args):
                return

            def _send_json(self, code: int, payload: dict):
                raw = json.dumps(payload, ensure_ascii=False).encode("utf-8")
                self.send_response(code)
                self.send_header("Content-Type", "application/json")
                self.send_header("Content-Length", str(len(raw)))
                self.end_headers()
                self.wfile.write(raw)

            def do_GET(self):
                parsed = urlparse.urlsplit(self.path)
                if parsed.path == "/api/v1/duplicates/similar":
                    recorded_queries.append(urlparse.parse_qs(parsed.query))
                    self._send_json(
                        200,
                        {
                            "totalGroups": 0,
                            "truncated": False,
                            "scannedAssets": 5,
                            "progress": {
                                "totalAssets": 5,
                                "hashedAssets": 5,
                                "pendingAssets": 0,
                                "missingThumbAssets": 0,
                                "progressPercent": 100.0,
                                "running": False,
                                "algoVersion": "v1",
                            },
                            "groups": [],
                        },
                    )
                    return
                if parsed.path in ("/api/v1/assets/a1", "/api/v1/assets/a2"):
                    aid = parsed.path.rsplit("/", 1)[-1]
                    self._send_json(200, {"id": aid, "fileName": f"{aid}.jpg", "libraryId": "lib-1", "relPath": f"{aid}.jpg", "sizeBytes": 100})
                    return
                self._send_json(404, {"code": "NOT_FOUND"})

        srv, base_url = _start_loopback_stub(Handler)
        self.addCleanup(srv.server_close)
        self.addCleanup(srv.shutdown)

        # 1) read 权限 + QIMENG_AI_READONLY=1 下：similar 无需 confirm 直接放行，且正确编码查询串
        ro_env = {
            "QIMENG_API_BASE": base_url,
            "QIMENG_API_TOKEN": "unit-loopback-bearer-001",
            "QIMENG_AI_GRANTED_PERMISSIONS": "read",
            "QIMENG_AI_READONLY": "1",
            "QIMENG_AI_MCP_DISCOVERY": "full",
        }
        ro_server = _make_mcp_server(ro_env)
        sim_resp = _call_mcp_tool(
            ro_server,
            "duplicate.manage",
            {
                "action": "similar",
                "mediaType": "image",
                "maxDhashDistance": 6,
                "maxPhashDistance": 8,
                "includeExact": False,
            },
        )
        self.assertFalse(sim_resp["isError"], sim_resp)
        sim_result = sim_resp["structuredContent"]["result"]
        self.assertEqual("similar", sim_result["action"])
        self.assertEqual(5, sim_result["scannedAssets"])
        self.assertEqual(1, len(recorded_queries))
        self.assertEqual(
            {
                "limit": ["30"],
                "offset": ["0"],
                "mediaType": ["image"],
                "maxDhashDistance": ["6"],
                "maxPhashDistance": ["8"],
                "includeExact": ["false"],
            },
            recorded_queries[0],
        )

        # 2) MCP 层非法参数被拦截（limit>100 / maxDhashDistance>20 / 非法 mediaType / includeExact 非 bool），零额外 HTTP
        for bad_args in (
            {"action": "similar", "limit": 101},
            {"action": "similar", "maxDhashDistance": 21},
            {"action": "similar", "mediaType": "audio"},
            {"action": "similar", "includeExact": "true"},
        ):
            bad_resp = _call_mcp_tool(ro_server, "duplicate.manage", bad_args)
            self.assertTrue(bad_resp["isError"], bad_args)
            self.assertEqual("INVALID_INPUT", bad_resp["structuredContent"]["error"])
        self.assertEqual(1, len(recorded_queries))

        # 3) 只读模式或仅 read 权限下 merge 被拦截（similar 仍放行）；授予全部权限但未传 confirm=true 时仍要求 CONFIRM_REQUIRED
        denied_merge = _call_mcp_tool(
            ro_server,
            "duplicate.manage",
            {"action": "merge", "keepAssetId": "a1", "mergeAssetIds": ["a2"], "confirm": True},
        )
        self.assertTrue(denied_merge["isError"])
        self.assertEqual("TOOL_DISABLED", denied_merge["structuredContent"]["error"])

        read_only_perm_server = _make_mcp_server({
            "QIMENG_API_BASE": base_url,
            "QIMENG_API_TOKEN": "unit-loopback-bearer-001",
            "QIMENG_AI_GRANTED_PERMISSIONS": "read",
            "QIMENG_AI_MCP_DISCOVERY": "full",
        })
        sim_read_perm = _call_mcp_tool(read_only_perm_server, "duplicate.manage", {"action": "similar"})
        self.assertFalse(sim_read_perm["isError"], sim_read_perm)
        merge_read_perm = _call_mcp_tool(
            read_only_perm_server,
            "duplicate.manage",
            {"action": "merge", "keepAssetId": "a1", "mergeAssetIds": ["a2"], "confirm": True},
        )
        self.assertTrue(merge_read_perm["isError"])
        self.assertEqual("PERMISSION_DENIED", merge_read_perm["structuredContent"]["error"])

        rw_server = _make_mcp_server({
            "QIMENG_API_BASE": base_url,
            "QIMENG_API_TOKEN": "unit-loopback-bearer-001",
            "QIMENG_AI_GRANTED_PERMISSIONS": "all",
            "QIMENG_AI_MCP_DISCOVERY": "full",
        })
        unconfirmed_merge = _call_mcp_tool(
            rw_server,
            "duplicate.manage",
            {"action": "merge", "keepAssetId": "a1", "mergeAssetIds": ["a2"]},
        )
        self.assertTrue(unconfirmed_merge["isError"])
        self.assertEqual("CONFIRM_REQUIRED", unconfirmed_merge["structuredContent"]["error"])
        self.assertIn("preview", unconfirmed_merge["structuredContent"]["details"])


class DuplicateIgnoresTests(unittest.TestCase):
    """Wave 2：duplicate.manage 对齐 PR #92 duplicate_ignores（ignores / ignore / unignore）。"""

    def test_ignores_ignore_unignore_forwarding_and_dry_run(self):
        client = _StubClient(
            get_map={"/api/v1/duplicates/ignores": {"total": 1, "items": [{"scope": "exact"}]}},
            post_map={"/api/v1/duplicates/ignores": {"scope": "exact", "createdOrUpdated": 3}},
            delete_map={"/api/v1/duplicates/ignores": None},
        )
        ctx = ToolContext(client=client, rules={}, env={})

        # 1) ignores 默认与带 scope 过滤
        res_default = tools_duplicates.duplicate_manage(ctx, {"action": "ignores"})
        self.assertEqual("ignores", res_default["action"])
        self.assertEqual(1, res_default["total"])
        self.assertEqual(("GET", "/api/v1/duplicates/ignores", {"limit": 50, "offset": 0}), client.calls[0])

        tools_duplicates.duplicate_manage(ctx, {"action": "ignores", "scope": "similar", "limit": 200, "offset": 10})
        self.assertEqual(
            ("GET", "/api/v1/duplicates/ignores", {"limit": 200, "offset": 10, "scope": "similar"}),
            client.calls[1],
        )

        # 2) ignore dryRun=true 不发起网络写入
        dry_ignore = tools_duplicates.duplicate_manage(
            ctx,
            {"action": "ignore", "scope": "exact", "assetIds": [" a1 ", "a2", "a3"], "dryRun": True},
        )
        self.assertEqual("ignore", dry_ignore["action"])
        self.assertEqual("dry_run", dry_ignore["status"])
        self.assertTrue(dry_ignore["dryRun"])
        self.assertEqual({"scope": "exact", "assetIds": ["a1", "a2", "a3"]}, dry_ignore["request"])
        self.assertEqual(2, len(client.calls))

        # 3) ignore 实际写入（assetIds 与 pairs）
        applied_ignore = tools_duplicates.duplicate_manage(
            ctx,
            {"action": "ignore", "scope": "exact", "assetIds": ["a1", "a2", "a3"]},
        )
        self.assertEqual("ignore", applied_ignore["action"])
        self.assertEqual("applied", applied_ignore["status"])
        self.assertEqual(3, applied_ignore["createdOrUpdated"])
        self.assertEqual(
            ("POST", "/api/v1/duplicates/ignores", {"scope": "exact", "assetIds": ["a1", "a2", "a3"]}),
            client.calls[2],
        )

        tools_duplicates.duplicate_manage(
            ctx,
            {"action": "ignore", "scope": "similar", "pairs": [{"assetIdA": " a1 ", "assetIdB": "a2"}]},
        )
        self.assertEqual(
            (
                "POST",
                "/api/v1/duplicates/ignores",
                {"scope": "similar", "pairs": [{"assetIdA": "a1", "assetIdB": "a2"}]},
            ),
            client.calls[3],
        )

        # 4) unignore dryRun=true 与实际撤销
        dry_unignore = tools_duplicates.duplicate_manage(
            ctx,
            {"action": "unignore", "scope": "similar", "assetIdA": "a1", "assetIdB": "a2", "dryRun": True},
        )
        self.assertEqual("unignore", dry_unignore["action"])
        self.assertEqual("dry_run", dry_unignore["status"])
        self.assertEqual({"scope": "similar", "assetIdA": "a1", "assetIdB": "a2"}, dry_unignore["request"])
        self.assertEqual(4, len(client.calls))

        applied_unignore = tools_duplicates.duplicate_manage(
            ctx,
            {"action": "unignore", "scope": "exact", "assetIdA": " a1 ", "assetIdB": " a2 "},
        )
        self.assertEqual(
            {"action": "unignore", "status": "applied", "scope": "exact", "assetIdA": "a1", "assetIdB": "a2"},
            applied_unignore,
        )
        self.assertEqual(
            ("DELETE", "/api/v1/duplicates/ignores", {"scope": "exact", "assetIdA": "a1", "assetIdB": "a2"}),
            client.calls[4],
        )

        # 5) 非对象响应报错 INTERNAL_ERROR
        bad_get = _StubClient(get_map={"/api/v1/duplicates/ignores": []})
        with self.assertRaises(errors.ToolError) as caught:
            tools_duplicates.duplicate_manage(ToolContext(client=bad_get, rules={}, env={}), {"action": "ignores"})
        self.assertEqual("INTERNAL_ERROR", caught.exception.code)

        bad_post = _StubClient(post_map={"/api/v1/duplicates/ignores": []})
        with self.assertRaises(errors.ToolError) as caught:
            tools_duplicates.duplicate_manage(
                ToolContext(client=bad_post, rules={}, env={}),
                {"action": "ignore", "scope": "exact", "assetIds": ["a1", "a2"]},
            )
        self.assertEqual("INTERNAL_ERROR", caught.exception.code)

    def test_ignores_ignore_unignore_reject_invalid_inputs_without_network(self):
        client = _StubClient()
        ctx = ToolContext(client=client, rules={}, env={})
        bad_payloads = (
            {"action": "ignores", "scope": "unknown"},
            {"action": "ignores", "limit": 0},
            {"action": "ignores", "limit": 201},
            {"action": "ignores", "limit": True},
            {"action": "ignores", "offset": -1},
            {"action": "ignore", "assetIds": ["a1", "a2"]},
            {"action": "ignore", "scope": "bad", "assetIds": ["a1", "a2"]},
            {"action": "ignore", "scope": "exact"},
            {"action": "ignore", "scope": "exact", "assetIds": ["a1"]},
            {"action": "ignore", "scope": "exact", "assetIds": [f"a{i}" for i in range(51)]},
            {"action": "ignore", "scope": "exact", "assetIds": ["a1", "a1"]},
            {"action": "ignore", "scope": "exact", "assetIds": ["a1", "   "]},
            {"action": "ignore", "scope": "exact", "pairs": []},
            {"action": "ignore", "scope": "exact", "pairs": [{"assetIdA": "a1", "assetIdB": "a1"}]},
            {"action": "ignore", "scope": "exact", "pairs": [{"assetIdA": "", "assetIdB": "a2"}]},
            {"action": "ignore", "scope": "exact", "assetIds": ["a1", "a2"], "dryRun": "true"},
            {"action": "unignore", "assetIdA": "a1", "assetIdB": "a2"},
            {"action": "unignore", "scope": "bad", "assetIdA": "a1", "assetIdB": "a2"},
            {"action": "unignore", "scope": "exact", "assetIdA": "a1", "assetIdB": ""},
            {"action": "unignore", "scope": "exact", "assetIdA": "a1", "assetIdB": "a1"},
            {"action": "unignore", "scope": "exact", "assetIdA": "a1", "assetIdB": "a2", "dryRun": 1},
        )
        for payload in bad_payloads:
            with self.assertRaises(errors.ToolError, msg=f"payload={payload!r}") as caught:
                tools_duplicates.duplicate_manage(ctx, payload)
            self.assertEqual("INVALID_INPUT", caught.exception.code, f"payload={payload!r}")
        self.assertEqual([], client.calls)

    def test_ignores_mcp_readonly_policy_delete_query_and_403_passthrough(self):
        dup_spec = registry.get("duplicate.manage")
        self.assertEqual(("read", True, False, True), registry.effective_policy(dup_spec, {"action": "ignores"}))
        self.assertEqual(("asset.write", False, True, True), registry.effective_policy(dup_spec, {"action": "ignore"}))
        self.assertEqual(("asset.write", False, True, True), registry.effective_policy(dup_spec, {"action": "unignore"}))
        self.assertFalse(registry.is_unconfirmed_preview(dup_spec, {"action": "ignores"}))
        self.assertFalse(registry.is_unconfirmed_preview(dup_spec, {"action": "ignore"}))
        self.assertFalse(registry.is_unconfirmed_preview(dup_spec, {"action": "unignore"}))

        recorded: list[tuple[str, str, dict]] = []
        mode = {"forbid_writes": False}

        class Handler(http.server.BaseHTTPRequestHandler):
            def log_message(self, *_args):
                return

            def _send_json(self, code: int, payload: dict):
                raw = json.dumps(payload, ensure_ascii=False).encode("utf-8")
                self.send_response(code)
                self.send_header("Content-Type", "application/json")
                self.send_header("Content-Length", str(len(raw)))
                self.end_headers()
                self.wfile.write(raw)

            def do_GET(self):
                parsed = urlparse.urlsplit(self.path)
                if parsed.path == "/api/v1/duplicates/ignores":
                    recorded.append(("GET", parsed.path, urlparse.parse_qs(parsed.query)))
                    self._send_json(200, {"total": 0, "items": []})
                    return
                self._send_json(404, {"code": "NOT_FOUND"})

            def do_POST(self):
                parsed = urlparse.urlsplit(self.path)
                length = int(self.headers.get("Content-Length") or 0)
                body = json.loads(self.rfile.read(length).decode("utf-8")) if length else {}
                if parsed.path == "/api/v1/duplicates/ignores":
                    recorded.append(("POST", parsed.path, body))
                    if mode["forbid_writes"]:
                        self._send_json(403, {"code": "FORBIDDEN_SCOPE", "message": "admin session required"})
                        return
                    self._send_json(200, {"scope": body.get("scope", "exact"), "createdOrUpdated": 1})
                    return
                self._send_json(404, {"code": "NOT_FOUND"})

            def do_DELETE(self):
                parsed = urlparse.urlsplit(self.path)
                if parsed.path == "/api/v1/duplicates/ignores":
                    recorded.append(("DELETE", parsed.path, urlparse.parse_qs(parsed.query)))
                    if mode["forbid_writes"]:
                        self._send_json(403, {"code": "FORBIDDEN_SCOPE", "message": "admin session required"})
                        return
                    self.send_response(204)
                    self.end_headers()
                    return
                self._send_json(404, {"code": "NOT_FOUND"})

        srv, base_url = _start_loopback_stub(Handler)
        self.addCleanup(srv.server_close)
        self.addCleanup(srv.shutdown)

        # 1) read 权限 + READONLY=1：ignores 无需 confirm 放行；ignore/unignore 被 TOOL_DISABLED 拦截
        ro_server = _make_mcp_server({
            "QIMENG_API_BASE": base_url,
            "QIMENG_API_TOKEN": "unit-loopback-bearer-001",
            "QIMENG_AI_GRANTED_PERMISSIONS": "read",
            "QIMENG_AI_READONLY": "1",
            "QIMENG_AI_MCP_DISCOVERY": "full",
        })
        ign_list = _call_mcp_tool(ro_server, "duplicate.manage", {"action": "ignores", "scope": "exact"})
        self.assertFalse(ign_list["isError"], ign_list)
        self.assertEqual("ignores", ign_list["structuredContent"]["result"]["action"])
        self.assertEqual(("GET", "/api/v1/duplicates/ignores", {"limit": ["50"], "offset": ["0"], "scope": ["exact"]}), recorded[0])

        for write_args in (
            {"action": "ignore", "scope": "exact", "assetIds": ["a1", "a2"]},
            {"action": "unignore", "scope": "exact", "assetIdA": "a1", "assetIdB": "a2"},
        ):
            blocked = _call_mcp_tool(ro_server, "duplicate.manage", write_args)
            self.assertTrue(blocked["isError"])
            self.assertEqual("TOOL_DISABLED", blocked["structuredContent"]["error"])

        # 2) 非 READONLY 但仅 read 权限：ignore/unignore 返 PERMISSION_DENIED
        read_perm_server = _make_mcp_server({
            "QIMENG_API_BASE": base_url,
            "QIMENG_API_TOKEN": "unit-loopback-bearer-001",
            "QIMENG_AI_GRANTED_PERMISSIONS": "read",
            "QIMENG_AI_MCP_DISCOVERY": "full",
        })
        for write_args in (
            {"action": "ignore", "scope": "exact", "assetIds": ["a1", "a2"]},
            {"action": "unignore", "scope": "exact", "assetIdA": "a1", "assetIdB": "a2"},
        ):
            denied = _call_mcp_tool(read_perm_server, "duplicate.manage", write_args)
            self.assertTrue(denied["isError"])
            self.assertEqual("PERMISSION_DENIED", denied["structuredContent"]["error"])

        # 3) 授予 asset.write 权限：dryRun 零写请求；正常管理员会话直执行（免 confirm）且 DELETE 正确编码 query
        rw_server = _make_mcp_server({
            "QIMENG_API_BASE": base_url,
            "QIMENG_API_TOKEN": "unit-loopback-bearer-001",
            "QIMENG_AI_GRANTED_PERMISSIONS": "read,asset.write",
            "QIMENG_AI_MCP_DISCOVERY": "full",
        })
        dry_res = _call_mcp_tool(
            rw_server,
            "duplicate.manage",
            {"action": "ignore", "scope": "similar", "assetIds": ["a1", "a2"], "dryRun": True},
        )
        self.assertFalse(dry_res["isError"], dry_res)
        self.assertEqual("dry_run", dry_res["structuredContent"]["result"]["status"])
        self.assertEqual(1, len(recorded))

        ok_ignore = _call_mcp_tool(
            rw_server,
            "duplicate.manage",
            {"action": "ignore", "scope": "exact", "assetIds": ["a1", "a2"]},
        )
        self.assertFalse(ok_ignore["isError"], ok_ignore)
        self.assertEqual("applied", ok_ignore["structuredContent"]["result"]["status"])

        ok_unignore = _call_mcp_tool(
            rw_server,
            "duplicate.manage",
            {"action": "unignore", "scope": "exact", "assetIdA": "a1", "assetIdB": "a2"},
        )
        self.assertFalse(ok_unignore["isError"], ok_unignore)
        self.assertEqual("applied", ok_unignore["structuredContent"]["result"]["status"])
        self.assertEqual(
            ("DELETE", "/api/v1/duplicates/ignores", {"scope": ["exact"], "assetIdA": ["a1"], "assetIdB": ["a2"]}),
            recorded[-1],
        )

        # 4) 服务端 403 FORBIDDEN_SCOPE（AI 凭据调用写路径）自然透传 + nextAction
        mode["forbid_writes"] = True
        for write_args in (
            {"action": "ignore", "scope": "exact", "assetIds": ["a3", "a4"]},
            {"action": "unignore", "scope": "exact", "assetIdA": "a3", "assetIdB": "a4"},
        ):
            forb = _call_mcp_tool(rw_server, "duplicate.manage", write_args)
            self.assertTrue(forb["isError"])
            self.assertEqual("FORBIDDEN_SCOPE", forb["structuredContent"]["code"])
            self.assertEqual(
                errors.recovery_hint_for_code("FORBIDDEN_SCOPE"),
                forb["structuredContent"]["nextAction"],
            )


class ObsHealthDiagnosticsTests(unittest.TestCase):
    """OBS-3/OBS-4：health.check 可选诊断/日志接入、优雅降级与别名路由。"""

    def test_default_health_check_keeps_legacy_contract_and_openapi_supported(self):
        from ai_maintenance import openapi as openapi_mod
        document, _ = openapi_mod.parse_file(OPENAPI)
        self.assertEqual("supported", registry.tool_status(registry.get("health.check"), document)["status"])

        client = _StubClient(
            get_map={
                "/api/v1/healthz": {"status": "alive"},
                "/api/v1/system/hash-backfill": {"pendingAssets": 0},
                "/api/v1/system/diagnostics": {"localIngestReady": False, "localIngestRootCount": 0},
            }
        )
        res = tools_core.health_check(ToolContext(client=client, rules={}, env={}), {})
        self.assertEqual("/api/v1/healthz", res["probe"])
        self.assertNotIn("diagnostics", res)
        self.assertNotIn("serverLogs", res)
        self.assertNotIn("clientLogs", res)
        self.assertNotIn("diagnosticBundles", res)
        self.assertNotIn("diagnosticBundle", res)
        self.assertFalse(res["localIngestReady"])
        self.assertTrue(res["localIngestWarnings"])
        self.assertEqual(
            [
                ("GET", "/api/v1/healthz", {}),
                ("GET", "/api/v1/system/hash-backfill", {}),
                ("GET", "/api/v1/system/diagnostics", {}),
            ],
            client.calls,
        )

    def test_diagnostics_server_logs_and_client_logs_forwarding_and_aliases(self):
        client = _StubClient(
            get_map={
                "/api/v1/healthz": {"status": "alive"},
                "/api/v1/system/hash-backfill": {"pendingAssets": 0},
                "/api/v1/system/diagnostics": {"goroutines": 42, "heapAllocBytes": 102400},
                "/api/v1/system/logs": {"items": [{"level": "warn", "msg": "slow"}], "totalMatched": 1},
                "/api/v1/client-logs": {"items": [{"level": "error", "category": "player", "message": "stall"}]},
            }
        )
        ctx = ToolContext(client=client, rules={}, env={})
        res = tools_core.health_check(
            ctx,
            {
                "includeDiagnostics": True,
                "includeServerLogs": True,
                "includeClientLogs": True,
                "logLevel": "warn",
                "since": "2026-12-14T00:00:00Z",
                "q": "timeout",
                "logLimit": 120,
                "sinceTs": 1700000000000,
                "page": "/detail/1",
                "deviceModel": "Pixel 9",
                "category": "player",
            },
        )
        self.assertEqual(42, res["diagnostics"]["goroutines"])
        self.assertEqual(1, res["serverLogs"]["totalMatched"])
        self.assertEqual("player", res["clientLogs"]["items"][0]["category"])

        calls_by_path = {path: query for _m, path, query in client.calls}
        self.assertEqual({}, calls_by_path["/api/v1/system/diagnostics"])
        self.assertEqual(
            {"limit": 120, "level": "warn", "since": "2026-12-14T00:00:00Z", "q": "timeout"},
            calls_by_path["/api/v1/system/logs"],
        )
        self.assertEqual(
            {
                "limit": 120,
                "level": "warn",
                "sinceTs": 1700000000000,
                "page": "/detail/1",
                "deviceModel": "Pixel 9",
                "category": "player",
            },
            calls_by_path["/api/v1/client-logs"],
        )

        # 默认 logLimit=50；client-logs 拒绝 logLevel='debug'
        client2 = _StubClient(
            get_map={
                "/api/v1/healthz": {"status": "alive"},
                "/api/v1/system/logs": {"items": []},
            }
        )
        tools_core.health_check(
            ToolContext(client=client2, rules={}, env={}),
            {"includeBackfill": False, "includeEnv": False, "includeServerLogs": True, "logLevel": "debug"},
        )
        self.assertEqual({"limit": 50, "level": "debug"}, client2.calls[1][2])
        with self.assertRaises(errors.ToolError) as caught:
            tools_core.health_check(
                ToolContext(client=client2, rules={}, env={}),
                {"includeClientLogs": True, "logLevel": "debug"},
            )
        self.assertEqual("INVALID_INPUT", caught.exception.code)
        with self.assertRaises(errors.ToolError):
            tools_core.health_check(ToolContext(client=client2, rules={}, env={}), {"logLimit": 201})

        # 兼容别名映射（不膨胀 tools/list 的 19 工具面）
        self.assertEqual(19, len(registry.TOOLS))
        self.assertEqual(("health.check", {"includeDiagnostics": True}), registry.resolve_alias("system.diagnose"))
        self.assertEqual(("health.check", {"includeServerLogs": True, "logLimit": 25}), registry.resolve_alias("system.logs", {"logLimit": 25}))
        self.assertEqual(("health.check", {"includeClientLogs": True}), registry.resolve_alias("client.logs"))

    def test_old_server_404_403_5xx_gracefully_degrades_without_failing_health_check(self):
        def raise_status(status: int, code: str):
            def _fn(_path, _query):
                raise http_client.HTTPStatusError(status, {"code": code, "message": f"http {status}"})
            return _fn

        client = _StubClient(
            get_map={
                "/api/v1/healthz": {"status": "alive"},
                "/api/v1/system/hash-backfill": raise_status(404, "NOT_FOUND"),
                "/api/v1/system/diagnostics": raise_status(404, "NOT_FOUND"),
                "/api/v1/system/logs": raise_status(403, "FORBIDDEN_SCOPE"),
                "/api/v1/client-logs": raise_status(503, "UNAVAILABLE"),
            }
        )
        res = tools_core.health_check(
            ToolContext(client=client, rules={}, env={}),
            {"includeDiagnostics": True, "includeServerLogs": True, "includeClientLogs": True},
        )
        self.assertEqual({"status": "alive"}, res["service"])
        for key, expected_status in (("hashBackfill", 404), ("diagnostics", 404), ("serverLogs", 403), ("clientLogs", 503)):
            self.assertFalse(res[key]["available"], key)
            self.assertEqual(expected_status, res[key]["status"], key)
            self.assertIn("code", res[key]["error"], key)

        # 通过真实 HTTP + McpServer 验证 isError=False 与 alias 执行
        class Handler(http.server.BaseHTTPRequestHandler):
            def log_message(self, *_args):
                return

            def do_GET(self):
                parsed = urlparse.urlsplit(self.path)
                if parsed.path == "/api/v1/healthz":
                    raw = b'{"status":"alive"}'
                    code = 200
                else:
                    raw = b'{"code":"NOT_FOUND","message":"not deployed"}'
                    code = 404
                self.send_response(code)
                self.send_header("Content-Type", "application/json")
                self.send_header("Content-Length", str(len(raw)))
                self.end_headers()
                self.wfile.write(raw)

        srv, base_url = _start_loopback_stub(Handler)
        self.addCleanup(srv.server_close)
        self.addCleanup(srv.shutdown)
        env = {"QIMENG_API_BASE": base_url, "QIMENG_API_TOKEN": "unit-loopback-bearer-001", "QIMENG_AI_MCP_DISCOVERY": "full"}
        server = _make_mcp_server(env)
        resp = _call_mcp_tool(
            server,
            "health.check",
            {"includeDiagnostics": True, "includeServerLogs": True, "includeClientLogs": True},
        )
        self.assertFalse(resp["isError"], resp)
        body = resp["structuredContent"]["result"]
        self.assertFalse(body["diagnostics"]["available"])
        self.assertEqual(404, body["diagnostics"]["status"])
        self.assertFalse(body["serverLogs"]["available"])
        self.assertFalse(body["clientLogs"]["available"])

        _spec, alias_res = execution.execute_tool("system.diagnose", {}, env=env)
        self.assertFalse(alias_res["diagnostics"]["available"])


class FilesBrowseIncompleteAndIngestGuardTests(unittest.TestCase):
    """files.browse 半截/写入中标注与 asset.ingest 本地快路径前置拦截。"""

    def test_files_browse_marks_zero_byte_temp_suffix_and_recent_writes(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            ready = root / "settled.jpg"
            ready.write_bytes(JPEG_BYTES)
            old_ts = time.time() - 120
            os.utime(ready, (old_ts, old_ts))

            zero = root / "empty.jpg"
            zero.write_bytes(b"")
            os.utime(zero, (old_ts, old_ts))

            fresh = root / "writing.jpg"
            fresh.write_bytes(JPEG_BYTES)

            temp_files = (
                "a.mp4.part",
                "b.tmp",
                "c.CRDOWNLOAD",
                "d.tdl",
                "e.downloading",
                "f.aria2",
                "g.Partial",
            )
            for fname in temp_files:
                p = root / fname
                p.write_bytes(JPEG_BYTES)
                os.utime(p, (old_ts, old_ts))

            env = {"QIMENG_AI_STORAGES": f"inbox={root}"}
            ctx = ToolContext(client=None, rules={}, env=env)
            res = tools_files.files_browse(ctx, {"action": "search", "storageId": "inbox", "limit": 50})
            self.assertEqual(10, res["count"])
            self.assertEqual(9, res["incompleteCount"])
            self.assertIn("warning", res)
            self.assertIn("9 个", res["warning"])

            by_name = {item["name"]: item for item in res["files"]}
            self.assertFalse(by_name["settled.jpg"]["likelyIncomplete"])
            self.assertGreaterEqual(by_name["settled.jpg"]["ageSeconds"], 100)
            self.assertNotIn("incompleteReason", by_name["settled.jpg"])

            self.assertTrue(by_name["empty.jpg"]["likelyIncomplete"])
            self.assertIn("0 字节空文件", by_name["empty.jpg"]["incompleteReason"])

            self.assertTrue(by_name["writing.jpg"]["likelyIncomplete"])
            self.assertLess(by_name["writing.jpg"]["ageSeconds"], 3)
            self.assertIn("3 秒内刚被修改", by_name["writing.jpg"]["incompleteReason"])

            for fname in temp_files:
                self.assertTrue(by_name[fname]["likelyIncomplete"], fname)
                self.assertIn("未完成下载临时后缀", by_name[fname]["incompleteReason"], fname)

            # 仅搜索 settled.jpg 时 incompleteCount==0 且无 warning
            clean = tools_files.files_browse(ctx, {"action": "search", "storageId": "inbox", "query": "settled"})
            self.assertEqual(1, clean["count"])
            self.assertEqual(0, clean["incompleteCount"])
            self.assertNotIn("warning", clean)

    def test_asset_ingest_guards_single_files_and_skips_incomplete_in_folder(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            storage = root / "inbox"
            pack = storage / "mix"
            pack.mkdir(parents=True)
            good1 = pack / "01.jpg"
            good1.write_bytes(JPEG_BYTES)
            zero_img = pack / "02.png"
            zero_img.write_bytes(b"")
            part_vid = pack / "03.mp4.PART"
            part_vid.write_bytes(b"partial-bytes")
            aria_file = pack / "04.mkv.aria2"
            aria_file.write_bytes(b"ctrl")

            only_bad = storage / "only_bad"
            only_bad.mkdir()
            (only_bad / "half.mp4.crdownload").write_bytes(b"x")
            (only_bad / "zero.jpg").write_bytes(b"")

            normal_lib = {
                "id": "lib-normal",
                "name": "Normal",
                "kind": "normal",
                "rootPath": str(root / "normal_lib"),
                "allowedMediaTypes": ["image", "video"],
                "capabilities": {"authorAttach": True},
            }
            posted_bodies = []

            def fake_post(_path, body):
                posted_bodies.append(body)
                return {
                    "total": len(body["items"]),
                    "ingested": len(body["items"]),
                    "failed": 0,
                    "items": [{"status": "ingested", "assetId": "a-1"}],
                }

            client = _StubClient(
                get_map={"/api/v1/libraries": [normal_lib]},
                post_map={"/api/v1/libraries/lib-normal/ingest-local/batch": fake_post},
            )
            env = {"QIMENG_AI_STORAGES": f"inbox={storage}", "QIMENG_AI_READ_ROOTS": str(storage)}
            ctx = ToolContext(client=client, rules={}, env=env)

            # 1) 单文件 paths：0 字节与临时后缀均直接抛 INCOMPLETE_MEDIA + nextAction
            for bad_path in (zero_img, part_vid, aria_file):
                with self.assertRaises(errors.ToolError) as caught:
                    tools_ingest_v2.asset_ingest(ctx, {"libraryId": "lib-normal", "paths": [str(bad_path)]})
                self.assertEqual("INCOMPLETE_MEDIA", caught.exception.code)
                self.assertTrue(caught.exception.mutation_rejected)
                err_dict = caught.exception.to_dict()
                self.assertEqual(errors.recovery_hint_for_code("INCOMPLETE_MEDIA"), err_dict["nextAction"])
            self.assertEqual([], posted_bodies)

            # 2) upload 单文件模式同样拦 0 字节
            with self.assertRaises(errors.ToolError) as caught:
                tools_ingest_v2.asset_ingest(ctx, {"libraryId": "lib-normal", "mode": "upload", "path": str(zero_img)})
            self.assertEqual("INCOMPLETE_MEDIA", caught.exception.code)

            # 3) folder dryRun 与实际执行均自动跳过未完成/0字节文件并在 skippedIncomplete 列出相对路径与提示
            dry = tools_ingest_v2.asset_ingest(
                ctx, {"libraryId": "lib-normal", "folder": "mix", "storageId": "inbox", "dryRun": True}
            )
            self.assertEqual("dry_run", dry["status"])
            self.assertEqual(1, dry["count"])
            self.assertEqual(["01.jpg"], [it["fileName"] for it in dry["items"]])
            self.assertEqual({"02.png", "03.mp4.PART", "04.mkv.aria2"}, {it["relativePath"] for it in dry["skippedIncomplete"]})
            self.assertTrue(all(it.get("hint") and it.get("reason") for it in dry["skippedIncomplete"]))
            self.assertIn("warning", dry)
            self.assertEqual([], posted_bodies)

            applied = tools_ingest_v2.asset_ingest(
                ctx, {"libraryId": "lib-normal", "folder": "mix", "storageId": "inbox"}
            )
            self.assertEqual("applied", applied["status"])
            self.assertEqual(1, len(posted_bodies))
            self.assertEqual(["01.jpg"], [it["fileName"] for it in posted_bodies[0]["items"]])
            self.assertEqual(3, len(applied["skippedIncomplete"]))

            # 4) 全为未完成文件的 folder 直接抛 INCOMPLETE_MEDIA + skippedIncomplete + nextAction
            with self.assertRaises(errors.ToolError) as caught:
                tools_ingest_v2.asset_ingest(
                    ctx, {"libraryId": "lib-normal", "folder": "only_bad", "storageId": "inbox"}
                )
            self.assertEqual("INCOMPLETE_MEDIA", caught.exception.code)
            self.assertEqual(2, len(caught.exception.details["skippedIncomplete"]))
            self.assertIn("nextAction", caught.exception.to_dict())


class NextActionRecoveryTests(unittest.TestCase):
    """全工具报错与批量失败条目 Just-in-Time nextAction 自愈引导回归。"""

    def test_recovery_hint_for_code_and_tool_error_injection(self):
        expected_codes = (
            "SOURCE_BUSY",
            "INCOMPLETE_MEDIA",
            "VIDEO_PROBE_TIMEOUT",
            "LIBRARY_MEDIA_TYPE_DISALLOWED",
            "DUPLICATE_ASSET",
            "TARGET_EXISTS",
            "CONFLICT",
            "FILE_REF_STALE",
            "FORBIDDEN_SCOPE",
        )
        for code in expected_codes:
            hint = errors.recovery_hint_for_code(code)
            self.assertTrue(hint, f"missing hint for {code}")
            self.assertTrue(errors.recovery_hint_for_code(code.lower()))
        self.assertEqual("", errors.recovery_hint_for_code("NO_SUCH_CODE"))
        self.assertEqual("", errors.recovery_hint_for_code(None))

        for exc in (
            errors.source_busy(),
            errors.incomplete_media(),
            errors.target_exists(),
            errors.conflict("target conflict"),
            errors.file_ref_stale(),
            errors.forbidden_scope("duplicate.manage"),
        ):
            payload = exc.to_dict()
            self.assertEqual(errors.recovery_hint_for_code(exc.code), payload["nextAction"])

        uncertain_exc = errors.target_exists()
        uncertain_exc.operation_may_have_completed = True
        self.assertNotIn("nextAction", uncertain_exc.to_dict())

    def test_mcp_http_errors_and_ingest_batch_items_include_next_action(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            src_dir = root / "src"
            src_dir.mkdir()
            f1 = src_dir / "a.mp4"
            f2 = src_dir / "b.jpg"
            f1.write_bytes(b"fake-mp4-content")
            f2.write_bytes(JPEG_BYTES)

            lib_normal = {
                "id": "lib-img",
                "name": "ImageLib",
                "kind": "normal",
                "rootPath": str(root / "img_lib"),
                "allowedMediaTypes": ["image"],
                "capabilities": {"authorAttach": True},
            }

            class Handler(http.server.BaseHTTPRequestHandler):
                mode = "batch_partial"

                def log_message(self, *_args):
                    return

                def _send(self, status: int, body):
                    raw = json.dumps(body, ensure_ascii=False).encode("utf-8")
                    self.send_response(status)
                    self.send_header("Content-Type", "application/json")
                    self.send_header("Content-Length", str(len(raw)))
                    self.end_headers()
                    self.wfile.write(raw)

                def do_GET(self):
                    if self.path == "/api/v1/libraries":
                        self._send(200, [lib_normal])
                        return
                    self._send(404, {"code": "NOT_FOUND"})

                def do_POST(self):
                    parsed_path = urlparse.urlsplit(self.path).path
                    if parsed_path == "/api/v1/duplicates/merge":
                        self._send(403, {"code": "FORBIDDEN_SCOPE", "message": "admin only"})
                        return
                    if parsed_path == "/api/v1/assets/upload":
                        self._send(
                            400,
                            {
                                "code": "LIBRARY_MEDIA_TYPE_DISALLOWED",
                                "message": "disallowed",
                                "details": {
                                    "detectedMediaType": "video",
                                    "allowedMediaTypes": ["image"],
                                    "suggestedLibraries": [{"id": "lib-vid", "name": "Videos"}],
                                },
                            },
                        )
                        return
                    if parsed_path == "/api/v1/libraries/lib-img/ingest-local/batch":
                        self._send(
                            200,
                            {
                                "total": 6,
                                "ingested": 0,
                                "failed": 6,
                                "items": [
                                    {
                                        "index": 0,
                                        "fileName": "a.mp4",
                                        "status": "failed",
                                        "errorCode": "LIBRARY_MEDIA_TYPE_DISALLOWED",
                                        "detectedMediaType": "video",
                                        "suggestedLibraries": [{"id": "lib-vid"}],
                                    },
                                    {
                                        "index": 1,
                                        "fileName": "b.jpg",
                                        "status": "failed",
                                        "errorCode": "DUPLICATE_ASSET",
                                        "duplicateMatches": [{"assetId": "existing-1"}],
                                    },
                                    {
                                        "index": 2,
                                        "fileName": "c.mp4",
                                        "status": "failed",
                                        "errorCode": "SOURCE_BUSY",
                                    },
                                    {
                                        "index": 3,
                                        "fileName": "d.mp4",
                                        "status": "failed",
                                        "errorCode": "INCOMPLETE_MEDIA",
                                    },
                                    {
                                        "index": 4,
                                        "fileName": "e.jpg",
                                        "status": "failed",
                                        "errorCode": "TARGET_EXISTS",
                                    },
                                    {
                                        "index": 5,
                                        "fileName": "f.jpg",
                                        "status": "failed",
                                        "errorCode": "CONFLICT",
                                    },
                                ],
                            },
                        )
                        return
                    self._send(404, {"code": "NOT_FOUND"})

            srv, base_url = _start_loopback_stub(Handler)
            self.addCleanup(srv.server_close)
            self.addCleanup(srv.shutdown)
            env = {
                "QIMENG_API_BASE": base_url,
                "QIMENG_API_TOKEN": "unit-loopback-bearer-001",
                "QIMENG_AI_STORAGES": f"src={src_dir}",
                "QIMENG_AI_READ_ROOTS": str(src_dir),
                "QIMENG_AI_GRANTED_PERMISSIONS": "all",
                "QIMENG_AI_MCP_DISCOVERY": "full",
            }
            server = _make_mcp_server(env)

            # 1) HTTP 403 FORBIDDEN_SCOPE -> nextAction
            forb = _call_mcp_tool(
                server,
                "duplicate.manage",
                {"action": "merge", "keepAssetId": "a1", "mergeAssetIds": ["a2"], "confirm": True},
            )
            self.assertTrue(forb["isError"])
            self.assertEqual("FORBIDDEN_SCOPE", forb["structuredContent"]["code"])
            self.assertEqual(
                errors.recovery_hint_for_code("FORBIDDEN_SCOPE"),
                forb["structuredContent"]["nextAction"],
            )

            # 2) HTTP 400 LIBRARY_MEDIA_TYPE_DISALLOWED -> nextAction + suggestedLibraries preserved
            disallowed = _call_mcp_tool(
                server,
                "asset.ingest",
                {"libraryId": "lib-img", "mode": "upload", "path": str(f1)},
            )
            self.assertTrue(disallowed["isError"])
            self.assertEqual("LIBRARY_MEDIA_TYPE_DISALLOWED", disallowed["structuredContent"]["code"])
            self.assertEqual([{"id": "lib-vid", "name": "Videos"}], disallowed["structuredContent"]["suggestedLibraries"])
            self.assertEqual(
                errors.recovery_hint_for_code("LIBRARY_MEDIA_TYPE_DISALLOWED"),
                disallowed["structuredContent"]["nextAction"],
            )

            # 3) asset.ingest batch items[].nextAction
            batch = _call_mcp_tool(
                server,
                "asset.ingest",
                {"libraryId": "lib-img", "mode": "local", "paths": [str(f1), str(f2)]},
            )
            self.assertTrue(batch["isError"])
            items = batch["structuredContent"]["result"]["items"]
            self.assertEqual(
                errors.recovery_hint_for_code("LIBRARY_MEDIA_TYPE_DISALLOWED"),
                items[0]["nextAction"],
            )
            self.assertEqual(
                errors.recovery_hint_for_code("DUPLICATE_ASSET"),
                items[1]["nextAction"],
            )
            self.assertEqual(
                errors.recovery_hint_for_code("SOURCE_BUSY"),
                items[2]["nextAction"],
            )
            self.assertEqual(
                errors.recovery_hint_for_code("INCOMPLETE_MEDIA"),
                items[3]["nextAction"],
            )
            self.assertEqual(
                errors.recovery_hint_for_code("TARGET_EXISTS"),
                items[4]["nextAction"],
            )
            self.assertEqual(
                errors.recovery_hint_for_code("CONFLICT"),
                items[5]["nextAction"],
            )

            # 4) fileRef 失效 -> FILE_REF_STALE + nextAction
            ref_info = fileref.make_ref(f2, env=env)
            f2.write_bytes(JPEG_BYTES + b"\x00\x01")
            stale_resp = _call_mcp_tool(
                server,
                "asset.ingest",
                {"libraryId": "lib-img", "mode": "upload", "fileRef": ref_info["fileRef"]},
            )
            self.assertTrue(stale_resp["isError"])
            self.assertEqual("FILE_REF_STALE", stale_resp["structuredContent"]["error"])
            self.assertEqual(
                errors.recovery_hint_for_code("FILE_REF_STALE"),
                stale_resp["structuredContent"]["nextAction"],
            )


class Wave1BMcpBacklogAndCleanupTests(unittest.TestCase):
    """覆盖 BL-MCP-1/2/3/5/6、BL-DIAG-1 只读诊断包及 §8.7 3 项清理回归。"""

    def test_bl_mcp_1_local_ingest_ready_matrix_and_redaction(self):
        path_marker = "secret-local-root-marker"
        with tempfile.TemporaryDirectory(prefix=path_marker + "-") as tmp:
            storage = Path(tmp) / "inbox"
            storage.mkdir()
            env_with_storage = {env_paths.ENV_AI_STORAGES: f"inbox={storage}"}

            # 1) 服务端 ready=true + 本机已配置 -> True, 无警告
            diag_calls = []

            def diag_ok(_p, _q):
                diag_calls.append(1)
                return {"localIngestReady": True, "localIngestRootCount": 2}

            client_ok = _StubClient(
                get_map={
                    "/api/v1/healthz": {"status": "alive"},
                    "/api/v1/system/diagnostics": diag_ok,
                }
            )
            res_ok = tools_core.health_check(
                ToolContext(client=client_ok, rules={}, env=env_with_storage),
                {"includeBackfill": False},
            )
            self.assertTrue(res_ok["localIngestReady"])
            self.assertEqual([], res_ok["localIngestWarnings"])
            self.assertNotIn("diagnostics", res_ok)
            self.assertEqual(1, len(diag_calls))
            self.assertNotIn(path_marker, json.dumps(res_ok, ensure_ascii=False))

            # 1b) includeDiagnostics=True 时只探测一次 /api/v1/system/diagnostics
            res_both = tools_core.health_check(
                ToolContext(client=client_ok, rules={}, env=env_with_storage),
                {"includeBackfill": False, "includeDiagnostics": True},
            )
            self.assertTrue(res_both["localIngestReady"])
            self.assertEqual(2, res_both["diagnostics"]["localIngestRootCount"])
            self.assertEqual(2, len(diag_calls))

            # 2) 服务端 localIngestReady=false -> False + 提示 QIMENG_INGEST_LOCAL_ROOTS 与 mode='upload'
            client_srv_false = _StubClient(
                get_map={
                    "/api/v1/healthz": {"status": "alive"},
                    "/api/v1/system/diagnostics": {"localIngestReady": False, "localIngestRootCount": 0},
                }
            )
            res_srv_false = tools_core.health_check(
                ToolContext(client=client_srv_false, rules={}, env=env_with_storage),
                {"includeBackfill": False},
            )
            self.assertFalse(res_srv_false["localIngestReady"])
            joined = "\n".join(res_srv_false["localIngestWarnings"])
            self.assertIn("QIMENG_INGEST_LOCAL_ROOTS", joined)
            self.assertIn("mode='upload'", joined)
            self.assertNotIn(path_marker, json.dumps(res_srv_false, ensure_ascii=False))

            # 3) 服务端 ready=true 但本机缺 QIMENG_AI_STORAGES -> False + 脱敏提示
            res_cli_missing = tools_core.health_check(
                ToolContext(client=client_ok, rules={}, env={}),
                {"includeBackfill": False},
            )
            self.assertFalse(res_cli_missing["localIngestReady"])
            cli_joined = "\n".join(res_cli_missing["localIngestWarnings"])
            self.assertIn("QIMENG_AI_STORAGES", cli_joined)
            self.assertIn("mode='upload'", cli_joined)

            # 4) 老服务端无 localIngestReady 字段或 404/网络错误 -> 优雅降级并附提示
            client_old_fields = _StubClient(
                get_map={
                    "/api/v1/healthz": {"status": "alive"},
                    "/api/v1/system/diagnostics": {"goroutines": 10},
                }
            )
            res_old = tools_core.health_check(
                ToolContext(client=client_old_fields, rules={}, env=env_with_storage),
                {"includeBackfill": False},
            )
            self.assertTrue(res_old["localIngestReady"])
            self.assertIn("localIngestReady", "\n".join(res_old["localIngestWarnings"]))

            def raise_404(_p, _q):
                raise http_client.HTTPStatusError(404, {"code": "NOT_FOUND"})

            client_404 = _StubClient(
                get_map={
                    "/api/v1/healthz": {"status": "alive"},
                    "/api/v1/system/diagnostics": raise_404,
                }
            )
            res_404 = tools_core.health_check(
                ToolContext(client=client_404, rules={}, env={}),
                {"includeBackfill": False},
            )
            self.assertFalse(res_404["localIngestReady"])
            self.assertTrue(any("老版本服务端" in w for w in res_404["localIngestWarnings"]))

            def raise_net(_p, _q):
                raise http_client.NetworkError("timeout")

            client_net = _StubClient(
                get_map={
                    "/api/v1/healthz": {"status": "alive"},
                    "/api/v1/system/diagnostics": raise_net,
                }
            )
            res_net = tools_core.health_check(
                ToolContext(client=client_net, rules={}, env=env_with_storage),
                {"includeBackfill": False},
            )
            self.assertTrue(res_net["localIngestReady"])
            self.assertTrue(any("老版本服务端" in w for w in res_net["localIngestWarnings"]))

    def test_bl_mcp_2_upload_single_metadata_chain_partial_and_batch(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            src = root / "src"
            pack = src / "pack"
            pack.mkdir(parents=True)
            f1 = pack / "01.jpg"
            f2 = pack / "02.png"
            f_zero = pack / "03.jpg"
            f1.write_bytes(JPEG_BYTES)
            f2.write_bytes(PNG_BYTES)
            f_zero.write_bytes(b"")

            normal_lib = {
                "id": "lib-normal",
                "name": "Normal",
                "kind": "normal",
                "rootPath": str(root / "normal_lib"),
                "allowedMediaTypes": ["image", "video"],
                "capabilities": {"authorAttach": True},
            }
            cos_lib = {
                "id": "lib-cos",
                "name": "COS",
                "kind": "cos",
                "rootPath": str(root / "cos_lib"),
                "allowedMediaTypes": ["image"],
                "capabilities": {"authorAttach": False},
            }
            state = {
                "upload_count": 0,
                "uploads": [],
                "assets": {},
                "tags": [{"id": "tag-existing", "name": "既有标签"}],
                "created_tags": [],
                "fail_authors_for": set(),
                "fail_upload_names": set(),
            }

            class Handler(http.server.BaseHTTPRequestHandler):
                def log_message(self, *_args):
                    return

                def _send(self, status: int, body):
                    raw = json.dumps(body, ensure_ascii=False).encode("utf-8")
                    self.send_response(status)
                    self.send_header("Content-Type", "application/json")
                    self.send_header("Content-Length", str(len(raw)))
                    self.end_headers()
                    self.wfile.write(raw)

                def do_GET(self):
                    path = urlparse.urlsplit(self.path).path
                    if path == "/api/v1/libraries":
                        self._send(200, [normal_lib, cos_lib])
                        return
                    if path == "/api/v1/tags":
                        self._send(200, state["tags"])
                        return
                    if path == "/api/v1/authors":
                        self._send(200, [{"id": "au-1", "displayName": "作者甲", "type": "regular"}])
                        return
                    if path.startswith("/api/v1/assets/"):
                        aid = path.rsplit("/", 1)[-1]
                        asset = state["assets"].get(aid)
                        if asset is None:
                            self._send(404, {"code": "NOT_FOUND"})
                            return
                        self._send(200, asset)
                        return
                    self._send(404, {"code": "NOT_FOUND"})

                def do_POST(self):
                    parsed = urlparse.urlsplit(self.path)
                    length = int(self.headers.get("Content-Length") or "0")
                    raw = self.rfile.read(length) if length > 0 else b""
                    if parsed.path == "/api/v1/assets/upload":
                        qs = urlparse.parse_qs(parsed.query)
                        fname = qs.get("filename", [""])[0]
                        if fname in state["fail_upload_names"]:
                            self._send(503, {"code": "VIDEO_PROBE_TIMEOUT", "message": "probe timeout"})
                            return
                        state["upload_count"] += 1
                        aid = f"asset-{state['upload_count']}"
                        state["uploads"].append({"id": aid, "fileName": fname, "dir": qs.get("dir", [""])[0]})
                        asset = {
                            "id": aid,
                            "libraryId": qs.get("libraryId", [""])[0],
                            "fileName": fname,
                            "source": None,
                            "sourceOrigin": "inferred",
                            "characters": [],
                            "characterEntries": [],
                            "tags": [],
                            "authors": [],
                        }
                        state["assets"][aid] = asset
                        self._send(201, asset)
                        return
                    if parsed.path == "/api/v1/tags":
                        body = json.loads(raw.decode("utf-8"))
                        tid = f"tag-new-{len(state['created_tags']) + 1}"
                        state["created_tags"].append(body["name"])
                        entry = {"id": tid, "name": body["name"]}
                        state["tags"].append(entry)
                        self._send(201, entry)
                        return
                    self._send(404, {"code": "NOT_FOUND"})

                def do_PUT(self):
                    path = urlparse.urlsplit(self.path).path
                    length = int(self.headers.get("Content-Length") or "0")
                    body = json.loads(self.rfile.read(length).decode("utf-8"))
                    parts = path.split("/")
                    aid = parts[4]
                    sub = parts[5]
                    asset = state["assets"][aid]
                    if sub == "source-characters":
                        asset["source"] = body.get("source")
                        asset["sourceOrigin"] = "explicit"
                        asset["characters"] = body.get("characters") or []
                        asset["characterEntries"] = body.get("characterEntries") or []
                        self._send(200, asset)
                        return
                    if sub == "tags":
                        asset["tags"] = [{"id": tid, "name": tid} for tid in body.get("tagIds", [])]
                        self._send(204, {})
                        return
                    if sub == "authors":
                        if aid in state["fail_authors_for"]:
                            self._send(403, {"code": "FORBIDDEN_SCOPE", "message": "missing asset.write"})
                            return
                        asset["authors"] = [{"id": x, "displayName": x} for x in body.get("authorIds", [])]
                        self._send(200, asset)
                        return
                    self._send(404, {"code": "NOT_FOUND"})

            srv, base_url = _start_loopback_stub(Handler)
            self.addCleanup(srv.server_close)
            self.addCleanup(srv.shutdown)
            env = {
                "QIMENG_API_BASE": base_url,
                "QIMENG_API_TOKEN": "unit-loopback-bearer-001",
                "QIMENG_AI_STORAGES": f"src={src}",
                "QIMENG_AI_READ_ROOTS": str(src),
                "QIMENG_AI_GRANTED_PERMISSIONS": "all",
                "QIMENG_AI_MCP_DISCOVERY": "full",
            }
            server = _make_mcp_server(env)

            # 1) 单文件无元数据：保持既有向后兼容字段
            plain = _call_mcp_tool(server, "asset.ingest", {"libraryId": "lib-normal", "mode": "upload", "path": str(f1)})
            self.assertFalse(plain["isError"], plain)
            plain_res = plain["structuredContent"]["result"]
            self.assertEqual("upload", plain_res["mode"])
            self.assertEqual("applied", plain_res["status"])
            self.assertIn("uploadId", plain_res)
            self.assertIn("asset", plain_res)
            self.assertNotIn("metadata", plain_res)
            self.assertNotIn("uploadSucceeded", plain_res)

            # 2) 单文件 dryRun 预览元数据且零上传
            before_uploads = state["upload_count"]
            dry = _call_mcp_tool(
                server,
                "asset.ingest",
                {
                    "libraryId": "lib-normal",
                    "mode": "upload",
                    "path": str(f1),
                    "source": "作品A",
                    "characters": ["角色1"],
                    "tags": ["既有标签", "新标签"],
                    "authorIds": ["au-1"],
                    "dryRun": True,
                },
            )
            self.assertFalse(dry["isError"], dry)
            dry_res = dry["structuredContent"]["result"]
            self.assertEqual("dry_run", dry_res["status"])
            self.assertEqual(["既有标签", "新标签"], dry_res["metadataToApply"]["tags"])
            self.assertEqual(before_uploads, state["upload_count"])

            # 3) COS 门禁在 upload 前拦截
            cos_blocked = _call_mcp_tool(
                server,
                "asset.ingest",
                {"libraryId": "lib-cos", "mode": "upload", "path": str(f1), "authorIds": ["au-1"]},
            )
            self.assertTrue(cos_blocked["isError"])
            self.assertEqual("INVALID_INPUT", cos_blocked["structuredContent"]["error"])
            self.assertEqual(before_uploads, state["upload_count"])

            # 4) 单文件 upload + 全套元数据串联成功并回读
            chained = _call_mcp_tool(
                server,
                "asset.ingest",
                {
                    "libraryId": "lib-normal",
                    "mode": "upload",
                    "path": str(f1),
                    "directory": "子目录",
                    "source": "作品A",
                    "characters": ["角色1"],
                    "tags": ["既有标签", "新标签"],
                    "authorIds": ["au-1"],
                },
            )
            self.assertFalse(chained["isError"], chained)
            chained_res = chained["structuredContent"]["result"]
            self.assertEqual("applied", chained_res["status"])
            self.assertTrue(chained_res["uploadSucceeded"])
            self.assertTrue(chained_res["metadataApplied"])
            self.assertEqual(["新标签"], state["created_tags"])
            self.assertEqual("作品A", chained_res["metadata"]["readback"]["source"])
            self.assertEqual(["角色1"], chained_res["metadata"]["readback"]["characters"])
            self.assertEqual(["au-1"], [a["id"] for a in chained_res["metadata"]["readback"]["authors"]])
            self.assertEqual(2, len(chained_res["metadata"]["readback"]["tags"]))

            # 5) 单文件上传成功但元数据写入失败 -> status=partial + isError=True + nextAction 指回 asset.update
            next_aid = f"asset-{state['upload_count'] + 1}"
            state["fail_authors_for"].add(next_aid)
            partial = _call_mcp_tool(
                server,
                "asset.ingest",
                {
                    "libraryId": "lib-normal",
                    "mode": "upload",
                    "path": str(f2),
                    "source": "作品B",
                    "authorIds": ["au-1"],
                },
            )
            self.assertTrue(partial["isError"])
            partial_res = partial["structuredContent"]["result"]
            self.assertEqual("partial", partial_res["status"])
            self.assertTrue(partial_res["uploadSucceeded"])
            self.assertEqual(next_aid, partial_res["assetId"])
            self.assertFalse(partial_res["metadataApplied"])
            self.assertEqual("FORBIDDEN_SCOPE", partial_res["metadataError"]["code"])
            self.assertIn(f"asset.update(assetId='{next_aid}'", partial_res["nextAction"])
            self.assertIn("严禁重复上传", partial_res["nextAction"])

            # 6) 批量 folder 展开 dryRun 跳过 0 字节文件
            dry_batch = _call_mcp_tool(
                server,
                "asset.ingest",
                {
                    "libraryId": "lib-normal",
                    "mode": "upload",
                    "folder": "pack",
                    "storageId": "src",
                    "defaults": {"source": "批量作品", "tags": ["新标签"]},
                    "dryRun": True,
                },
            )
            self.assertFalse(dry_batch["isError"], dry_batch)
            dry_b = dry_batch["structuredContent"]["result"]
            self.assertEqual(2, dry_b["count"])
            self.assertEqual(1, len(dry_b["skippedIncomplete"]))

            # 7) 批量 items 混合：1 成功（复用已建标签缓存）+ 1 上传 503 VIDEO_PROBE_TIMEOUT
            state["fail_upload_names"].add("slow.png")
            batch_res = _call_mcp_tool(
                server,
                "asset.ingest",
                {
                    "libraryId": "lib-normal",
                    "mode": "upload",
                    "defaults": {"tags": ["新标签"]},
                    "items": [
                        {"path": str(f1), "fileName": "ok.jpg", "source": "系列"},
                        {"path": str(f2), "fileName": "slow.png"},
                    ],
                },
            )
            self.assertTrue(batch_res["isError"])
            br = batch_res["structuredContent"]["result"]
            self.assertEqual("partial", br["status"])
            self.assertEqual(2, br["total"])
            self.assertEqual(1, br["ingested"])
            self.assertEqual(1, br["failed"])
            self.assertEqual(0, br["metadataFailed"])
            self.assertEqual(["新标签"], state["created_tags"])
            self.assertTrue(br["items"][0]["metadataApplied"])
            self.assertEqual("VIDEO_PROBE_TIMEOUT", br["items"][1]["errorCode"])
            self.assertEqual(
                errors.recovery_hint_for_code("VIDEO_PROBE_TIMEOUT"),
                br["items"][1]["nextAction"],
            )

            # 8) >100 项在上传前被拒绝
            with self.assertRaises(errors.ToolError) as caught:
                tools_ingest_v2.asset_ingest(
                    ToolContext(client=_StubClient(get_map={"/api/v1/libraries": [normal_lib]}), rules={}, env=env),
                    {"libraryId": "lib-normal", "mode": "upload", "paths": [str(f1)] * 101},
                )
            self.assertEqual("INVALID_INPUT", caught.exception.code)

    def test_asset_ingest_upload_duplicate_skip_and_uuid_normalization(self):
        import uuid

        u_valid = "123E4567-E89B-12D3-A456-426614174000"
        self.assertEqual(str(uuid.UUID(u_valid)), tools_ingest_v2._normalize_upload_uuid(u_valid))
        non_uuid_single = tools_ingest_v2._normalize_upload_uuid("manual-op-42")
        self.assertEqual(non_uuid_single, tools_ingest_v2._normalize_upload_uuid("manual-op-42"))
        self.assertEqual(str(uuid.UUID(non_uuid_single)), non_uuid_single)
        batch_0 = tools_ingest_v2._normalize_upload_uuid(u_valid, 0)
        batch_1 = tools_ingest_v2._normalize_upload_uuid(u_valid, 1)
        self.assertEqual(batch_0, tools_ingest_v2._normalize_upload_uuid(u_valid, 0))
        self.assertNotEqual(batch_0, batch_1)
        self.assertEqual(str(uuid.UUID(batch_0)), batch_0)
        self.assertEqual(str(uuid.UUID(batch_1)), batch_1)
        rand_id = tools_ingest_v2._normalize_upload_uuid(None)
        self.assertEqual(str(uuid.UUID(rand_id)), rand_id)

        with tempfile.TemporaryDirectory() as tmp:
            src = Path(tmp) / "src"
            src.mkdir()
            f_dup = src / "dup.jpg"
            f_new = src / "new.jpg"
            f_dup.write_bytes(b"dup-image")
            f_new.write_bytes(b"new-image")

            normal_lib = {
                "id": "lib-normal",
                "name": "普通图库",
                "kind": "normal",
                "rootPath": str(Path(tmp) / "normal_lib"),
                "allowedMediaTypes": ["image"],
                "capabilities": {"authorAttach": True},
            }
            existing_asset = {
                "id": "existing-1",
                "libraryId": "lib-normal",
                "fileName": "refined.jpg",
                "source": "原始出处",
                "sourceOrigin": "explicit",
                "characters": ["原角色"],
                "characterEntries": [],
                "tags": [{"id": "tag-orig", "name": "原标签"}],
                "authors": [{"id": "au-orig", "displayName": "原作者"}],
            }
            state = {
                "assets": {"existing-1": dict(existing_asset)},
                "upload_ids": [],
                "tag_gets": 0,
                "metadata_puts": [],
                "upload_seq": 0,
            }

            class Handler(http.server.BaseHTTPRequestHandler):
                def log_message(self, *_args):
                    return

                def _send(self, status: int, body):
                    raw = json.dumps(body, ensure_ascii=False).encode("utf-8")
                    self.send_response(status)
                    self.send_header("Content-Type", "application/json")
                    self.send_header("Content-Length", str(len(raw)))
                    self.end_headers()
                    self.wfile.write(raw)

                def do_GET(self):
                    path = urlparse.urlsplit(self.path).path
                    if path == "/api/v1/libraries":
                        self._send(200, [normal_lib])
                        return
                    if path == "/api/v1/tags":
                        state["tag_gets"] += 1
                        self._send(200, [{"id": "tag-1", "name": "覆盖标签"}])
                        return
                    if path == "/api/v1/authors":
                        self._send(200, [{"id": "au-new", "displayName": "新作者", "type": "regular"}])
                        return
                    if path.startswith("/api/v1/assets/"):
                        aid = path.rsplit("/", 1)[-1]
                        asset = state["assets"].get(aid)
                        if asset is None:
                            self._send(404, {"code": "NOT_FOUND"})
                            return
                        self._send(200, asset)
                        return
                    self._send(404, {"code": "NOT_FOUND"})

                def do_POST(self):
                    parsed = urlparse.urlsplit(self.path)
                    length = int(self.headers.get("Content-Length") or "0")
                    if length > 0:
                        self.rfile.read(length)
                    if parsed.path == "/api/v1/assets/upload":
                        qs = urlparse.parse_qs(parsed.query)
                        uid = qs.get("uploadId", [""])[0]
                        uuid.UUID(uid)
                        state["upload_ids"].append(uid)
                        fname = qs.get("filename", [""])[0]
                        if qs.get("duplicatePolicy", [""])[0] == "skip" and fname == "dup.jpg":
                            skipped_payload = dict(state["assets"]["existing-1"])
                            skipped_payload["duplicateSkipped"] = True
                            self._send(200, skipped_payload)
                            return
                        state["upload_seq"] += 1
                        aid = f"new-{state['upload_seq']}"
                        created = {
                            "id": aid,
                            "libraryId": qs.get("libraryId", [""])[0],
                            "fileName": fname,
                            "source": None,
                            "sourceOrigin": "inferred",
                            "characters": [],
                            "characterEntries": [],
                            "tags": [],
                            "authors": [],
                        }
                        state["assets"][aid] = created
                        self._send(201, created)
                        return
                    self._send(404, {"code": "NOT_FOUND"})

                def do_PUT(self):
                    path = urlparse.urlsplit(self.path).path
                    length = int(self.headers.get("Content-Length") or "0")
                    body = json.loads(self.rfile.read(length).decode("utf-8"))
                    parts = path.split("/")
                    aid, sub = parts[4], parts[5]
                    state["metadata_puts"].append((aid, sub))
                    asset = state["assets"][aid]
                    if sub == "source-characters":
                        asset["source"] = body.get("source")
                        asset["sourceOrigin"] = "explicit"
                        asset["characters"] = body.get("characters") or []
                        self._send(200, asset)
                        return
                    if sub == "tags":
                        asset["tags"] = [{"id": tid, "name": tid} for tid in body.get("tagIds", [])]
                        self._send(204, {})
                        return
                    if sub == "authors":
                        asset["authors"] = [{"id": x, "displayName": x} for x in body.get("authorIds", [])]
                        self._send(200, asset)
                        return
                    self._send(404, {"code": "NOT_FOUND"})

            srv, base_url = _start_loopback_stub(Handler)
            self.addCleanup(srv.server_close)
            self.addCleanup(srv.shutdown)
            env = {
                "QIMENG_API_BASE": base_url,
                "QIMENG_API_TOKEN": "unit-loopback-bearer-001",
                "QIMENG_AI_STORAGES": f"src={src}",
                "QIMENG_AI_READ_ROOTS": str(src),
                "QIMENG_AI_GRANTED_PERMISSIONS": "all",
                "QIMENG_AI_MCP_DISCOVERY": "full",
            }
            server = _make_mcp_server(env)

            # 1) 单文件 duplicateSkipped=true + 非 UUID operationId：跳过元数据写入，返回 status=skipped
            single = _call_mcp_tool(
                server,
                "asset.ingest",
                {
                    "libraryId": "lib-normal",
                    "mode": "upload",
                    "path": str(f_dup),
                    "duplicatePolicy": "skip",
                    "operationId": "single-op-token",
                    "source": "错误覆盖",
                    "characters": ["错角色"],
                    "tags": ["覆盖标签"],
                    "authorIds": ["au-new"],
                },
            )
            self.assertFalse(single["isError"], single)
            s_res = single["structuredContent"]["result"]
            self.assertEqual("skipped", s_res["status"])
            self.assertTrue(s_res["duplicateSkipped"])
            self.assertFalse(s_res["metadataApplied"])
            self.assertEqual("existing-1", s_res["assetId"])
            self.assertEqual("existing-1", s_res["asset"]["id"])
            self.assertEqual(tools_ingest_v2._normalize_upload_uuid("single-op-token"), s_res["uploadId"])
            self.assertEqual(0, state["tag_gets"])
            self.assertEqual([], state["metadata_puts"])
            self.assertEqual("原始出处", state["assets"]["existing-1"]["source"])

            # 2) 批量 2 项混合（1 skipped + 1 ingested）+ UUID operationId：
            #    派生确定性合法 UUID5，跳过项不覆写且计入 skipped，新项正常写入元数据。
            batch = _call_mcp_tool(
                server,
                "asset.ingest",
                {
                    "libraryId": "lib-normal",
                    "mode": "upload",
                    "operationId": u_valid,
                    "defaults": {
                        "duplicatePolicy": "skip",
                        "source": "批次新出处",
                        "tags": ["覆盖标签"],
                        "authorIds": ["au-new"],
                    },
                    "items": [
                        {"path": str(f_dup), "fileName": "dup.jpg"},
                        {"path": str(f_new), "fileName": "new.jpg"},
                    ],
                },
            )
            self.assertFalse(batch["isError"], batch)
            b_res = batch["structuredContent"]["result"]
            self.assertEqual("applied", b_res["status"])
            self.assertEqual(2, b_res["total"])
            self.assertEqual(1, b_res["ingested"])
            self.assertEqual(1, b_res["skipped"])
            self.assertEqual(0, b_res["failed"])
            self.assertEqual(0, b_res["metadataFailed"])
            self.assertEqual("skipped", b_res["items"][0]["status"])
            self.assertTrue(b_res["items"][0]["duplicateSkipped"])
            self.assertFalse(b_res["items"][0]["metadataApplied"])
            self.assertFalse(b_res["items"][0]["uploadSucceeded"])
            self.assertEqual(batch_0, b_res["items"][0]["uploadId"])
            self.assertEqual("ingested", b_res["items"][1]["status"])
            self.assertTrue(b_res["items"][1]["uploadSucceeded"])
            self.assertTrue(b_res["items"][1]["metadataApplied"])
            self.assertEqual(batch_1, b_res["items"][1]["uploadId"])
            self.assertEqual("原始出处", state["assets"]["existing-1"]["source"])
            self.assertEqual("批次新出处", state["assets"]["new-1"]["source"])
            self.assertTrue(all(aid != "existing-1" for aid, _sub in state["metadata_puts"]))
            for uid in state["upload_ids"]:
                self.assertEqual(str(uuid.UUID(uid)), uid)

    def test_bl_mcp_3_video_probe_timeout_hint_and_rules_sync(self):
        hint = errors.recovery_hint_for_code("VIDEO_PROBE_TIMEOUT")
        self.assertIn("503", hint)
        self.assertIn("重试", hint)
        self.assertIn("严禁误判", hint)
        rules = rulepack.load_rules(RULES)
        self.assertEqual(hint, rules["errors"]["VIDEO_PROBE_TIMEOUT"])
        ingest_codes = {item["code"]: item["nextAction"] for item in registry.get("asset.ingest").error_codes}
        self.assertEqual(hint, ingest_codes["VIDEO_PROBE_TIMEOUT"])
        enriched = errors.enrich_result_next_actions(
            {"status": "partial", "items": [{"status": "failed", "errorCode": "VIDEO_PROBE_TIMEOUT"}]}
        )
        self.assertEqual(hint, enriched["items"][0]["nextAction"])

    def test_bl_mcp_5_sequence_gaps_compact_mode(self):
        full_payload = {
            "libraryId": "lib-1",
            "libraryName": "合成库",
            "directory": "作品A",
            "prefix": "作品A 角色",
            "existing": [1, 3],
            "gaps": [2],
            "gapsTruncated": False,
            "next": 4,
            "totalScanned": 2,
            "items": [{"assetId": f"a-{i}", "relPath": f"作品A/{i}.jpg"} for i in range(25)],
        }
        client = _StubClient(get_map={"/api/v1/assets/sequence-gaps": full_payload})
        ctx = ToolContext(client=client, rules={}, env={})

        default_res = tools_organize.asset_sequence_gaps(ctx, {"libraryId": "lib-1"})
        self.assertIn("items", default_res)
        self.assertEqual(25, len(default_res["items"]))

        compact_res = tools_organize.asset_sequence_gaps(ctx, {"libraryId": "lib-1", "compact": True})
        self.assertNotIn("items", compact_res)
        self.assertEqual("lib-1", compact_res["libraryId"])
        self.assertEqual("作品A", compact_res["directory"])
        self.assertEqual("作品A 角色", compact_res["prefix"])
        self.assertEqual([1, 3], compact_res["existing"])
        self.assertEqual([2], compact_res["gaps"])
        self.assertEqual(4, compact_res["next"])
        self.assertEqual(2, compact_res["total"])
        self.assertEqual("合成库", compact_res["libraryName"])

        with self.assertRaises(errors.ToolError) as caught:
            tools_organize.asset_sequence_gaps(ctx, {"libraryId": "lib-1", "compact": "true"})
        self.assertEqual("INVALID_INPUT", caught.exception.code)
        self.assertEqual([], schema.validate({"libraryId": "lib-1", "compact": True}, registry.get("asset.sequence_gaps").input_schema))

    def test_bl_diag_1_diagnostic_bundles_readonly_and_degradation(self):
        client = _StubClient(
            get_map={
                "/api/v1/healthz": {"status": "alive"},
                "/api/v1/system/diagnostics": {"localIngestReady": False},
                "/api/v1/diagnostics/bundles": {"items": [{"bundleId": "b-001", "trigger": "jank"}]},
                "/api/v1/diagnostics/bundles/b-001": {"bundleId": "b-001", "timeline": [{"ev": "frame_drop"}]},
            }
        )
        ctx = ToolContext(client=client, rules={}, env={})
        res = tools_core.health_check(
            ctx,
            {
                "includeBackfill": False,
                "includeDiagnosticBundles": True,
                "diagnosticBundleId": "b-001",
                "trigger": "jank",
                "deviceModel": "Pixel 9",
                "sinceTs": 1700000000000,
                "logLimit": 15,
            },
        )
        self.assertEqual("b-001", res["diagnosticBundles"]["items"][0]["bundleId"])
        self.assertEqual("frame_drop", res["diagnosticBundle"]["timeline"][0]["ev"])
        calls_by_path = {path: q for _m, path, q in client.calls}
        self.assertEqual(
            {"limit": 15, "trigger": "jank", "deviceModel": "Pixel 9", "sinceTs": 1700000000000},
            calls_by_path["/api/v1/diagnostics/bundles"],
        )

        # logLimit > 100 时对 /api/v1/diagnostics/bundles 自动封顶为 100（对齐 Go 契约）
        capped = tools_core.health_check(
            ctx,
            {"includeBackfill": False, "includeDiagnosticBundles": True, "logLimit": 150},
        )
        self.assertEqual("b-001", capped["diagnosticBundles"]["items"][0]["bundleId"])
        self.assertEqual(
            {"limit": 100},
            client.calls[-1][2],
        )

        # 非法 bundleId 拒绝（严格对齐 Go ^[A-Za-z0-9_-]{1,64}$，防路径穿越/点号/超长/查询注入），零 HTTP 调用
        empty_client = _StubClient()
        for bad_id in ("../secret", "a/b", "id?x=1", "has space", ".dot", "a.b", "x" * 65):
            with self.assertRaises(errors.ToolError) as caught:
                tools_core.health_check(
                    ToolContext(client=empty_client, rules={}, env={}),
                    {"diagnosticBundleId": bad_id},
                )
            self.assertEqual("INVALID_INPUT", caught.exception.code)
        self.assertEqual([], empty_client.calls)

        # 老服务端 404 优雅降级
        def raise_404(_p, _q):
            raise http_client.HTTPStatusError(404, {"code": "NOT_FOUND"})

        old_client = _StubClient(
            get_map={
                "/api/v1/healthz": {"status": "alive"},
                "/api/v1/system/diagnostics": raise_404,
                "/api/v1/diagnostics/bundles": raise_404,
                "/api/v1/diagnostics/bundles/b-404": raise_404,
            }
        )
        degraded = tools_core.health_check(
            ToolContext(client=old_client, rules={}, env={}),
            {"includeBackfill": False, "includeDiagnosticBundles": True, "diagnosticBundleId": "b-404"},
        )
        self.assertFalse(degraded["diagnosticBundles"]["available"])
        self.assertFalse(degraded["diagnosticBundle"]["available"])

    def test_section_8_7_rules_guides_mcp_server_and_versions_cleanup(self):
        rules = rulepack.load_rules(RULES)
        self.assertEqual("3.0.0", rules["toolCatalog"]["version"])

        expected_required = [
            "revision", "nickname", "biography", "avatarUrl", "homepageUrl",
            "evidenceUrls", "status", "autoRefresh", "feedUrl", "trackUpdates",
        ]
        self.assertEqual(expected_required, rules["fields"]["authorProfile"]["requiredForPut"])
        self.assertIn("remark", rules["fields"]["authorProfile"]["editableFields"])

        pack = rulepack.build_rulepack(openapi_path=OPENAPI, rules_path=RULES)
        self.assertEqual("supported", pack["fields"]["authorProfile"]["capabilityStatus"])

        by_id = {entry["id"]: entry for entry in rules["toolCatalog"]["tools"]}
        self.assertEqual(
            {"list": "read", "trash": "asset.delete", "restore": "trash.restore"},
            by_id["asset.trash"]["actionPermissions"],
        )
        self.assertEqual(
            {
                "list": "read",
                "similar": "read",
                "merge": "asset.write",
                "ignores": "read",
                "ignore": "asset.write",
                "unignore": "asset.write",
            },
            by_id["duplicate.manage"]["actionPermissions"],
        )
        self.assertIn("library.write", rules["permissions"]["toolPermissions"]["asset.upload"])
        self.assertIn("asset.upload", rules["permissions"]["toolPermissions"]["asset.upload"])
        self.assertIn("ingest-local/batch", rules["permissions"]["toolPermissions"]["library.write"])

        # 全部 11 场景 rules.json 与 guides.py tools 列表 0 漂移
        for scene in guides.SCENES:
            self.assertEqual(
                rules["sceneGuides"][scene]["tools"],
                guides.SCENE_CARDS[scene]["tools"],
                f"scene {scene} tools drift",
            )

        # mcp_server.py 已清理退役 DISCOVERY_META_PREFIX
        self.assertFalse(hasattr(mcp_server, "DISCOVERY_META_PREFIX"))
        self.assertEqual(
            frozenset({"guide", "read_ref", "files.browse", "health.check"}),
            mcp_server.DISCOVERY_META_TOOLS,
        )

        # versions.py 已清理 P5-4b 旧兼容集合
        self.assertFalse(hasattr(versions, "COMPATIBLE_RULE_PLATFORM_VERSIONS"))
        self.assertFalse(hasattr(versions, "COMPATIBLE_RULE_CONTRACT_VERSIONS"))

        # recipes/media.ingest.json 已更新为 3.0.0 并暴露 upload 批量与串联元数据字段
        recipe = recipes.get_recipe("media.ingest", {})
        self.assertEqual("3.0.0", recipe["version"])
        for prop in ("paths", "folder", "tags", "newAuthorNames"):
            self.assertIn(prop, recipe["inputs"]["properties"])


class ScopedHierarchicalTagsMcpTests(unittest.TestCase):
    """T-04：双域内置层级标签查询、受控作用域打标、祖先预览/回读与跨池拒绝。"""

    def test_library_manage_tags_tree_and_asset_query_filters(self):
        captured: list[tuple[str, dict]] = []
        raw_tags = [
            {"id": "v-root", "scope": "video", "name": "高跟鞋", "parentId": None, "hidden": False, "fileCount": 5},
            {"id": "v-child", "scope": "video", "name": "长靴", "parentId": "v-root", "hidden": False, "fileCount": 3},
            {"id": "v-grand", "scope": "video", "name": "过膝靴", "parentId": "v-child", "hidden": True, "fileCount": 1},
            {"id": "i-root", "scope": "image", "name": "丝袜", "parentId": None, "hidden": False, "fileCount": 8},
        ]

        def get_tags(_path, query):
            captured.append(("tags", dict(query or {})))
            out = list(raw_tags)
            if query and query.get("scope"):
                out = [t for t in out if t["scope"] == query["scope"]]
            if not (query and query.get("includeHidden") == "true"):
                out = [t for t in out if not t["hidden"]]
            return out

        def get_assets(_path, query):
            captured.append(("assets", dict(query or {})))
            return {"items": [], "nextCursor": None}

        stub = _StubClient(get_map={"/api/v1/tags": get_tags, "/api/v1/assets": get_assets})
        ctx = ToolContext(client=stub, rules={}, env={})

        from ai_maintenance import tools_library

        tree = tools_library.library_manage(ctx, {"action": "tags", "scope": "video", "includeHidden": True})
        self.assertEqual("tags", tree["action"])
        self.assertEqual("video", tree["scope"])
        self.assertEqual(3, tree["count"])
        self.assertEqual({"video": 3, "image": 0}, tree["byScope"])
        by_id = {t["id"]: t for t in tree["tags"]}
        self.assertEqual("高跟鞋/长靴/过膝靴", by_id["v-grand"]["path"])
        self.assertEqual(3, by_id["v-grand"]["depth"])
        self.assertTrue(by_id["v-grand"]["hidden"])
        self.assertEqual(["v-child"], by_id["v-root"]["childIds"])

        # asset.query 透传 tagIds 与 tagMode
        tools_query.asset_query(ctx, {"tagIds": ["v-root", "v-child"], "tagMode": "exact"})
        self.assertEqual(["v-root", "v-child"], captured[-1][1]["tagIds"])
        self.assertEqual("exact", captured[-1][1]["tagMode"])

        with self.assertRaises(errors.ToolError) as bad_scope:
            tools_library.library_manage(ctx, {"action": "tags", "scope": "audio"})
        self.assertEqual("INVALID_INPUT", bad_scope.exception.code)

        with self.assertRaises(errors.ToolError) as bad_mode:
            tools_query.asset_query(ctx, {"tagMode": "invalid"})
        self.assertEqual("INVALID_INPUT", bad_mode.exception.code)

    def test_asset_update_blocks_cross_scope_previews_ancestors_and_verifies_readback(self):
        with tempfile.TemporaryDirectory() as tmp:
            src = Path(tmp)
            norm_lib = {"id": "lib-n", "name": "常规", "kind": "normal", "capabilities": {"authorAttach": True}}
            tags = [
                {"id": "v-heel", "scope": "video", "name": "高跟鞋", "parentId": None, "hidden": False},
                {"id": "v-boot", "scope": "video", "name": "长靴", "parentId": "v-heel", "hidden": False},
                {"id": "v-over", "scope": "video", "name": "过膝靴", "parentId": "v-boot", "hidden": False},
                {"id": "v-silk", "scope": "video", "name": "丝袜", "parentId": None, "hidden": False},
                {"id": "i-silk", "scope": "image", "name": "丝袜", "parentId": None, "hidden": False},
            ]
            assets = {
                "a-vid": {"id": "a-vid", "libraryId": "lib-n", "mediaType": "video", "fileName": "clip.mp4", "tags": [], "authors": []},
                "a-img": {"id": "a-img", "libraryId": "lib-n", "mediaType": "animated_image", "fileName": "loop.gif", "tags": [], "authors": []},
            }
            created_bodies: list[dict] = []
            put_tag_bodies: list[dict] = []
            deny_create = {"on": False}

            class Handler(http.server.BaseHTTPRequestHandler):
                def log_message(self, *_args):
                    return

                def _send(self, status: int, body):
                    raw = json.dumps(body, ensure_ascii=False).encode("utf-8")
                    self.send_response(status)
                    self.send_header("Content-Type", "application/json")
                    self.send_header("Content-Length", str(len(raw)))
                    self.end_headers()
                    self.wfile.write(raw)

                def do_GET(self):
                    path = urlparse.urlsplit(self.path).path
                    if path == "/api/v1/libraries":
                        self._send(200, [norm_lib])
                        return
                    if path == "/api/v1/tags":
                        self._send(200, tags)
                        return
                    if path == "/api/v1/authors":
                        self._send(200, {"items": [], "total": 0})
                        return
                    if path.startswith("/api/v1/assets/"):
                        aid = path.rsplit("/", 1)[-1]
                        self._send(200, assets[aid])
                        return
                    self._send(404, {"code": "NOT_FOUND"})

                def do_POST(self):
                    path = urlparse.urlsplit(self.path).path
                    length = int(self.headers.get("Content-Length") or "0")
                    body = json.loads(self.rfile.read(length).decode("utf-8"))
                    if path == "/api/v1/tags":
                        if deny_create["on"]:
                            self._send(403, {"code": "FORBIDDEN_SCOPE", "message": "missing tag.write"})
                            return
                        created_bodies.append(body)
                        entry = {"id": f"new-{body['scope']}-{len(created_bodies)}", "scope": body["scope"], "name": body["name"], "parentId": None, "hidden": False}
                        tags.append(entry)
                        self._send(201, entry)
                        return
                    self._send(404, {"code": "NOT_FOUND"})

                def do_PUT(self):
                    path = urlparse.urlsplit(self.path).path
                    length = int(self.headers.get("Content-Length") or "0")
                    body = json.loads(self.rfile.read(length).decode("utf-8"))
                    parts = path.split("/")
                    aid = parts[4]
                    if parts[5] == "tags":
                        put_tag_bodies.append({"assetId": aid, **body})
                        by_id = {t["id"]: t for t in tags}
                        final: list[dict] = []
                        seen: set[str] = set()
                        for tid in body.get("tagIds", []):
                            cur = tid
                            while cur and cur not in seen and cur in by_id:
                                seen.add(cur)
                                final.append(by_id[cur])
                                cur = by_id[cur].get("parentId")
                        assets[aid]["tags"] = final
                        self._send(204, {})
                        return
                    self._send(404, {"code": "NOT_FOUND"})

            srv, base_url = _start_loopback_stub(Handler)
            self.addCleanup(srv.server_close)
            self.addCleanup(srv.shutdown)
            env = {
                "QIMENG_API_BASE": base_url,
                "QIMENG_API_TOKEN": "unit-scoped-tag-token",
                "QIMENG_AI_STORAGES": f"src={src}",
                "QIMENG_AI_GRANTED_PERMISSIONS": "all",
                "QIMENG_AI_MCP_DISCOVERY": "full",
            }
            server = _make_mcp_server(env)

            # 1) 跨 scope 标签 ID 直接拒绝 INVALID_INPUT，不发 PUT
            cross = _call_mcp_tool(server, "asset.update", {"assetId": "a-img", "tagIds": ["v-silk"]})
            self.assertTrue(cross["isError"])
            self.assertEqual("INVALID_INPUT", cross["structuredContent"]["error"])
            self.assertEqual([], put_tag_bodies)

            # 2) dryRun 预览 assetScope、复用/新建标签与预期自动补齐的祖先标签，不发 POST/PUT
            dry = _call_mcp_tool(server, "asset.update", {"assetId": "a-vid", "tags": ["过膝靴", "丝袜", "新视频标签"], "dryRun": True})
            self.assertFalse(dry["isError"], dry)
            dry_res = dry["structuredContent"]["result"]
            self.assertEqual("video", dry_res["assetScope"])
            self.assertEqual(["新视频标签"], dry_res["planned"]["tags"]["toCreate"])
            anc_ids = sorted(a["id"] for a in dry_res["planned"]["tags"]["expectedAncestors"])
            self.assertEqual(["v-boot", "v-heel"], anc_ids)
            self.assertEqual([], created_bodies)
            self.assertEqual([], put_tag_bodies)

            # 3) apply 写入并回读核验祖先补齐与新标签按 scope 创建
            applied = _call_mcp_tool(server, "asset.update", {"assetId": "a-vid", "tags": ["过膝靴", "丝袜", "新视频标签"]})
            self.assertFalse(applied["isError"], applied)
            app_res = applied["structuredContent"]["result"]
            self.assertEqual([{"name": "新视频标签", "scope": "video"}], created_bodies)
            self.assertEqual("video", app_res["tagVerification"]["assetScope"])
            self.assertEqual(["v-boot", "v-heel"], sorted(a["id"] for a in app_res["tagVerification"]["autoFilledAncestors"]))
            self.assertIn("v-heel", app_res["tagVerification"]["finalTagIds"])
            self.assertIn("v-boot", app_res["tagVerification"]["finalTagIds"])
            self.assertIn("v-over", app_res["tagVerification"]["finalTagIds"])

            # 4) animated_image 归 image 池；按名新建返回 403 FORBIDDEN_SCOPE 时诚实透传
            deny_create["on"] = True
            denied = _call_mcp_tool(server, "asset.update", {"assetId": "a-img", "tags": ["丝袜", "图集新标"]})
            self.assertTrue(denied["isError"])
            self.assertEqual("FORBIDDEN_SCOPE", denied["structuredContent"]["code"])
            deny_create["on"] = False

            # 5) 批量 dryRun 复用一次 /api/v1/tags 且同名“丝袜”在动图资产精确匹配 image 池
            img_ok = _call_mcp_tool(server, "asset.update", {"assetId": "a-img", "tags": ["丝袜"]})
            self.assertFalse(img_ok["isError"], img_ok)
            self.assertEqual("image", img_ok["structuredContent"]["result"]["assetScope"])
            self.assertEqual(["i-silk"], img_ok["structuredContent"]["result"]["tagVerification"]["finalTagIds"])

            # 6) 后续字段校验失败时不得提前 POST /api/v1/tags 留下孤立新建标签
            before_created = len(created_bodies)
            bad_author = _call_mcp_tool(
                server,
                "asset.update",
                {"assetId": "a-vid", "tags": ["不应落盘的孤立新标"], "authorIds": ["missing-author-id"]},
            )
            self.assertTrue(bad_author["isError"])
            self.assertEqual(before_created, len(created_bodies))

    def test_asset_ingest_upload_creates_tag_in_asset_scope_not_video_default(self):
        with tempfile.TemporaryDirectory() as tmp:
            src = Path(tmp)
            img_file = src / "photo.png"
            img_file.write_bytes(PNG_BYTES)
            norm_lib = {"id": "lib-n", "name": "图库", "kind": "normal", "allowedMediaTypes": ["image"], "capabilities": {"authorAttach": True}}
            tags = [{"id": "v-silk", "scope": "video", "name": "丝袜", "parentId": None, "hidden": False}]
            created_bodies: list[dict] = []
            assets: dict[str, dict] = {}

            class Handler(http.server.BaseHTTPRequestHandler):
                def log_message(self, *_args):
                    return

                def _send(self, status: int, body):
                    raw = json.dumps(body, ensure_ascii=False).encode("utf-8")
                    self.send_response(status)
                    self.send_header("Content-Type", "application/json")
                    self.send_header("Content-Length", str(len(raw)))
                    self.end_headers()
                    self.wfile.write(raw)

                def do_GET(self):
                    path = urlparse.urlsplit(self.path).path
                    if path == "/api/v1/libraries":
                        self._send(200, [norm_lib])
                        return
                    if path == "/api/v1/tags":
                        self._send(200, tags)
                        return
                    if path.startswith("/api/v1/assets/"):
                        self._send(200, assets[path.rsplit("/", 1)[-1]])
                        return
                    self._send(404, {"code": "NOT_FOUND"})

                def do_POST(self):
                    parsed = urlparse.urlsplit(self.path)
                    length = int(self.headers.get("Content-Length") or "0")
                    raw = self.rfile.read(length) if length > 0 else b""
                    if parsed.path == "/api/v1/assets/upload":
                        aid = "img-1"
                        asset = {
                            "id": aid,
                            "libraryId": "lib-n",
                            "mediaType": "image",
                            "fileName": "photo.png",
                            "tags": [],
                            "authors": [],
                        }
                        assets[aid] = asset
                        self._send(201, asset)
                        return
                    if parsed.path == "/api/v1/tags":
                        body = json.loads(raw.decode("utf-8"))
                        created_bodies.append(body)
                        entry = {"id": "i-silk-new", "scope": body["scope"], "name": body["name"], "parentId": None, "hidden": False}
                        tags.append(entry)
                        self._send(201, entry)
                        return
                    self._send(404, {"code": "NOT_FOUND"})

                def do_PUT(self):
                    path = urlparse.urlsplit(self.path).path
                    length = int(self.headers.get("Content-Length") or "0")
                    body = json.loads(self.rfile.read(length).decode("utf-8"))
                    if path.endswith("/tags"):
                        by_id = {t["id"]: t for t in tags}
                        for tid in body["tagIds"]:
                            if by_id[tid]["scope"] != "image":
                                self._send(400, {"code": "INVALID_PARAM", "message": "cross scope"})
                                return
                        assets["img-1"]["tags"] = [by_id[tid] for tid in body["tagIds"]]
                        self._send(204, {})
                        return
                    self._send(404, {"code": "NOT_FOUND"})

            srv, base_url = _start_loopback_stub(Handler)
            self.addCleanup(srv.server_close)
            self.addCleanup(srv.shutdown)
            env = {
                "QIMENG_API_BASE": base_url,
                "QIMENG_API_TOKEN": "unit-ingest-tag-token",
                "QIMENG_AI_STORAGES": f"src={src}",
                "QIMENG_AI_READ_ROOTS": str(src),
                "QIMENG_AI_GRANTED_PERMISSIONS": "all",
                "QIMENG_AI_MCP_DISCOVERY": "full",
            }
            server = _make_mcp_server(env)
            res = _call_mcp_tool(server, "asset.ingest", {
                "libraryId": "lib-n",
                "mode": "upload",
                "path": str(img_file),
                "tags": ["丝袜"],
            })
            self.assertFalse(res["isError"], res)
            self.assertEqual([{"name": "丝袜", "scope": "image"}], created_bodies)
            self.assertEqual(["i-silk-new"], res["structuredContent"]["result"]["metadata"]["tagVerification"]["finalTagIds"])


class SilentClosureNextActionAndEvolutionGuideTests(unittest.TestCase):
    """覆盖 4 个静默闭环 nextAction 提醒与 EVOLUTION_GUIDE.md 入口钩子。"""

    def test_asset_update_created_flat_root_tag_emits_next_action(self):
        from ai_maintenance import tools_asset

        assets = {
            "img-1": {"id": "img-1", "libraryId": "lib-n", "mediaType": "image", "fileName": "a.jpg", "tags": [], "authors": []},
            "img-2": {"id": "img-2", "libraryId": "lib-n", "mediaType": "image", "fileName": "b.jpg", "tags": [], "authors": []},
        }
        tags = [{"id": "t-existing", "name": "已有子标", "scope": "image", "parentId": "p-root", "hidden": False}]

        def fake_get(path, _q=None):
            if path == "/api/v1/libraries":
                return [{"id": "lib-n", "kind": "normal", "capabilities": {"authorAttach": True}}]
            if path == "/api/v1/tags":
                return list(tags)
            if path.startswith("/api/v1/assets/"):
                return dict(assets[path.rsplit("/", 1)[1]])
            raise AssertionError(f"unexpected GET {path}")

        def fake_post(path, body):
            self.assertEqual("/api/v1/tags", path)
            new_tag = {"id": "t-new", "name": body["name"], "scope": body["scope"], "parentId": None, "hidden": False}
            tags.append(new_tag)
            return new_tag

        def fake_put(path, body):
            aid = path.split("/")[4]
            by_id = {t["id"]: t for t in tags}
            assets[aid]["tags"] = [by_id[tid] for tid in body["tagIds"]]
            return {"ok": True}

        client = _StubClient(get_map={
            "/api/v1/libraries": fake_get,
            "/api/v1/tags": fake_get,
            "/api/v1/assets/img-1": fake_get,
            "/api/v1/assets/img-2": fake_get,
        }, post_map={"/api/v1/tags": fake_post}, put_map={
            "/api/v1/assets/img-1/tags": fake_put,
            "/api/v1/assets/img-2/tags": fake_put,
        })
        ctx = ToolContext(client=client, rules={}, env={})

        # 1) Reuse existing tag -> NO nextAction
        reused = tools_asset.asset_update(ctx, {"assetId": "img-1", "tags": ["已有子标"]})
        self.assertEqual("applied", reused["status"])
        self.assertNotIn("nextAction", reused)

        # 2) Single create brand-new flat root tag -> warns with library.manage & 403
        created = tools_asset.asset_update(ctx, {"assetId": "img-1", "tags": ["新扁平根"]})
        self.assertIn("nextAction", created)
        self.assertIn("library.manage(action='tags', scope='image')", created["nextAction"])
        self.assertIn("403", created["nextAction"])
        self.assertIn("新扁平根", created["nextAction"])

        # 3) Batch create brand-new flat root tag -> top-level nextAction attached
        batch = tools_asset.asset_update(ctx, {"assetIds": ["img-1", "img-2"], "tags": ["批量扁平根"]})
        self.assertEqual("applied", batch["status"])
        self.assertIn("nextAction", batch)
        self.assertIn("批量扁平根", batch["nextAction"])

    def test_asset_ingest_local_emits_lightweight_closure_next_action(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            storage = root / "inbox"
            storage.mkdir()
            f = storage / "01.jpg"
            f.write_bytes(JPEG_BYTES)
            env = {"QIMENG_AI_STORAGES": f"inbox={storage}"}
            normal_lib = {"id": "lib-n", "name": "Normal", "kind": "normal", "rootPath": str(root / "lib_n"), "allowedMediaTypes": ["image"], "capabilities": {"authorAttach": True}}
            cos_lib = {"id": "lib-c", "name": "COS", "kind": "cos", "rootPath": str(root / "lib_c"), "allowedMediaTypes": ["image"], "capabilities": {"authorAttach": False}}
            client = _StubClient(
                get_map={"/api/v1/libraries": [normal_lib, cos_lib]},
                post_map={
                    "/api/v1/libraries/lib-n/ingest-local/batch": {"total": 1, "ingested": 1, "failed": 0, "items": [{"status": "ingested", "assetId": "a1"}]},
                    "/api/v1/libraries/lib-c/ingest-local/batch": {"total": 1, "ingested": 1, "failed": 0, "items": [{"status": "ingested", "assetId": "c1"}]},
                },
            )
            ctx = ToolContext(client=client, rules={}, env=env)

            # 1) dryRun -> NO nextAction
            dry = tools_ingest_v2.asset_ingest(ctx, {"libraryId": "lib-n", "paths": [str(f)], "dryRun": True})
            self.assertNotIn("nextAction", dry)

            # 2) normal without authors/tags -> emits metadata + 其他搁置 + bot_archive_group reminder
            norm_bare = tools_ingest_v2.asset_ingest(ctx, {"libraryId": "lib-n", "paths": [str(f)]})
            self.assertIn("asset.update", norm_bare["nextAction"])
            self.assertIn("其他搁置", norm_bare["nextAction"])
            self.assertIn("bot_archive_group", norm_bare["nextAction"])

            # 3) normal with both authorIds & tags -> NO nextAction
            norm_full = tools_ingest_v2.asset_ingest(ctx, {"libraryId": "lib-n", "paths": [str(f)], "authorIds": ["au-1"], "tags": ["黑丝"]})
            self.assertNotIn("nextAction", norm_full)

            # 4) cos -> emits cosOnly + avatar_fetch + author.avatar.update reminder
            cos_res = tools_ingest_v2.asset_ingest(ctx, {"libraryId": "lib-c", "paths": [str(f)], "directory": "A/W1"})
            self.assertIn("cosOnly=true", cos_res["nextAction"])
            self.assertIn("avatar_fetch", cos_res["nextAction"])
            self.assertIn("author.avatar.update", cos_res["nextAction"])

    def test_asset_organize_emits_series_and_subtitle_warning_next_action(self):
        client = _StubClient(
            post_map={
                "/api/v1/assets/batch-organize": [
                    ("__seq__", {"applied": 1, "failed": 0, "items": [{"assetId": "a1", "status": "applied", "fromRelPath": "old.mp4", "toRelPath": "new.mp4", "warnings": ["subtitle conflict"]}]}),
                    ("__seq__", {"applied": 0, "failed": 0, "items": [{"assetId": "a1", "status": "planned"}]}),
                    ("__seq__", {"applied": 1, "failed": 0, "items": [{"assetId": "a2", "status": "applied", "fromRelPath": "same.jpg", "toRelPath": "same.jpg"}]}),
                ]
            }
        )
        ctx = ToolContext(client=client, rules={}, env={})

        applied = tools_organize.asset_organize(ctx, {"assetId": "a1", "newName": "new.mp4"})
        self.assertIn("characters", applied["nextAction"])
        self.assertIn("warnings", applied["nextAction"])

        dry = tools_organize.asset_organize(ctx, {"assetId": "a1", "newName": "new.mp4", "dryRun": True})
        self.assertNotIn("nextAction", dry)

        no_rename = tools_organize.asset_organize(ctx, {"assetId": "a2", "targetDirectory": "sub"})
        self.assertNotIn("nextAction", no_rename)

    def test_overview_guide_links_evolution_guide_and_stays_under_budget(self):
        guide_path = ROOT / "tools" / "ai_maintenance" / "EVOLUTION_GUIDE.md"
        self.assertTrue(guide_path.is_file())
        guide_text = guide_path.read_text(encoding="utf-8")
        for marker in ("MCP 纠偏提案卡", "build/mcp-feedback-inbox.local.md", "nextAction", "check_privacy.py", "check_docs.py"):
            self.assertIn(marker, guide_text)

        rules = rulepack.load_rules(RULES)
        for source_rules in (rules, {}):
            card = guides.render_guide("overview", rules=source_rules)
            raw = json.dumps(card, ensure_ascii=False, separators=(",", ":")).encode("utf-8")
            self.assertLessEqual(len(raw), guides.MAX_GUIDE_BYTES)
            self.assertFalse(card.get("truncated", False))
            self.assertIn("tools/ai_maintenance/EVOLUTION_GUIDE.md", "\n".join(card["rules"]))


if __name__ == "__main__":
    unittest.main()
