"""Phase 5 v4（3.0.0 / 4.0.0 / 2026-12-06.1）MCP 契约与 §19/§20/§21 核心单测。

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

from ai_maintenance import (
    client as http_client,
    env_paths,
    errors,
    execution,
    fileref,
    guides,
    mcp_server,
    registry,
    rulepack,
    schema,
    tools_author_v2,
    tools_ingest_v2,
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

    def delete(self, path):
        return self._resolve(self.delete_map, "DELETE", path, None)

    def get_bytes(self, path, timeout=None):
        return self._resolve(self.raw_get_map, "GET_BYTES", path, None)

    def get_binary_meta(self, path, max_bytes=None, timeout=None):
        data, ctype = self._resolve(self.raw_get_map, "GET_BINARY_META", path, None)
        return {"status": 200, "contentType": ctype, "sizeBytes": len(data)}


class V4ContractAndBudgetTests(unittest.TestCase):
    def test_exact_19_tools_versions_and_zero_unavailable_noise(self):
        self.assertEqual("3.0.0", versions.PLATFORM_VERSION)
        self.assertEqual("4.0.0", versions.TOOL_CONTRACT_VERSION)
        self.assertEqual("2026-12-06.1", versions.RULES_VERSION)
        self.assertEqual("2026-12-06.1", versions.RULEPACK_VERSION)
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
        self.assertIn("管理员会话", dup_desc)
        self.assertIn("403", dup_desc)

    def test_strict_version_lock_and_zero_consistency_problems(self):
        rules = rulepack.load_rules(RULES)
        self.assertEqual("3.0.0", rules["platform"]["platformVersion"])
        self.assertEqual("4.0.0", rules["platform"]["toolContractVersion"])
        self.assertEqual("2026-12-06.1", rules["rulepackVersion"])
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
            self.assertEqual("2026-12-06.1", card["rulesVersion"])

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
        # 绝不自造 tg purge MCP 工具
        self.assertFalse(any("purge" in tool_id for tool_id in registry.tool_ids()))

    def test_duplicates_guide_documents_admin_session_boundary(self):
        rules = rulepack.load_rules(RULES)
        card = guides.render_guide("duplicates", rules=rules)
        joined = "\n".join(card["rules"])
        self.assertIn("管理员会话", joined)
        self.assertIn("403", joined)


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


if __name__ == "__main__":
    unittest.main()
