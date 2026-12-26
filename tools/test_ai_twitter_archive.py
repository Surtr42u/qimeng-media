"""原生 twitter.archive（全 5 动作：status / fetch / review / reject / push）单测。

全程使用临时目录 + 合成媒体 + mock HTTP/Go 客户端与 mock 可选依赖，零真实网络、零 ADB、零私人账号：
- status：全脱敏环境自检、可选依赖探测、符号链接目录过滤；
- fetch：置顶推文乱序绝不提前 break、v2 账本、SHA-256 去重复用、12-03 别名匹配、
  rejected_hashes 防复活、401/403/429 中止并保断点、可选依赖缺失返回结构化中文提示、目录穿越拦截；
- review：待审清单、人工删图识别、[撤回珍藏] 保护标记、零绝对路径回显；
- reject：显式 mediaKeys/filenames（经 execute_tool 校验 Schema）与本地删图固化、[撤回珍藏] 保护；
- push：严格仅经 Go POST /api/v1/libraries/{id}/ingest-local/batch 入电脑 COS 库（拒 normal 库）、
  duplicate_skipped 归入 alreadyPresent、errorCode/errorMessage 失败详情保留、篡改/未登记媒体拦截、
  正式账本与注册表断点同步、暂存区清理。
"""
from __future__ import annotations

import hashlib
import json
import os
import tempfile
import unittest
from pathlib import Path
from unittest.mock import patch

from ai_maintenance import env_paths, errors, execution, tools_twitter, twitter_engine
from ai_maintenance.runtime import ToolContext

ROOT = Path(__file__).resolve().parents[1]
OPENAPI = ROOT / "api" / "openapi.yaml"
RULES = ROOT / "tools" / "ai_maintenance" / "rules.json"

IMG_A = b"\x89PNG\r\n\x1a\n" + b"synthetic-image-alpha-0001"
IMG_B = b"\x89PNG\r\n\x1a\n" + b"synthetic-image-beta--0002"
IMG_C = b"\x89PNG\r\n\x1a\n" + b"synthetic-image-gamma-0003"


def _sha256(data: bytes) -> str:
    return hashlib.sha256(data).hexdigest()


class _FakeRequestException(Exception):
    def __init__(self, msg: str, status_code: int | None = None):
        super().__init__(msg)
        self.response = type("Resp", (), {"status_code": status_code})() if status_code else None


class _FakeResponse:
    def __init__(self, status_code: int, payload: bytes = b""):
        self.status_code = status_code
        self._payload = payload
        self.headers = {"Content-Length": str(len(payload))}

    def __enter__(self):
        return self

    def __exit__(self, *args):
        return False

    def raise_for_status(self):
        if self.status_code >= 400:
            raise _FakeRequestException(f"HTTP {self.status_code}", self.status_code)

    def iter_content(self, chunk_size=65536):
        if self._payload:
            yield self._payload


class _FakeRequestsMod:
    RequestException = _FakeRequestException

    def __init__(self, url_map: dict[str, tuple[int, bytes]]):
        self._url_map = dict(url_map)

    def Session(self):
        url_map = self._url_map

        class _Sess:
            def __init__(self):
                self.headers = {}

            def __enter__(self):
                return self

            def __exit__(self, *args):
                return False

            def get(self, url, **kwargs):
                status, data = url_map.get(url, (404, b""))
                return _FakeResponse(status, data)

        return _Sess()


class _FakePilImage:
    @staticmethod
    def open(path):
        class _Img:
            def __enter__(self):
                return self

            def __exit__(self, *args):
                return False

            def verify(self):
                raw = Path(path).read_bytes()
                if not raw.startswith(b"\x89PNG"):
                    raise ValueError("invalid fake png")

        return _Img()


class _FakeGdlConfig:
    def __init__(self):
        self.calls = []

    def set(self, path, key, value):
        self.calls.append((path, key, value))


class _FakeGdlExtractor:
    def __init__(self, messages_by_url: dict[str, list]):
        self.messages_by_url = dict(messages_by_url)

    def find(self, url: str):
        return list(self.messages_by_url.get(url, []))


class _MockGoClient:
    def __init__(self, libraries, batch_handler=None, authors=None, profiles=None):
        self.libraries = list(libraries)
        self.batch_handler = batch_handler
        self.authors = list(authors or [])
        self.profiles = dict(profiles or {})
        self.posts = []

    def get(self, path, query=None):
        if path == "/api/v1/libraries":
            return list(self.libraries)
        if path == "/api/v1/authors":
            return list(self.authors)
        if path in self.profiles:
            return dict(self.profiles[path])
        raise AssertionError(f"unexpected GET {path}")

    def post(self, path, json_body=None, timeout=None):
        self.posts.append((path, json_body, timeout))
        if self.batch_handler is not None:
            return self.batch_handler(path, json_body)
        items = (json_body or {}).get("items") or []
        return {
            "total": len(items),
            "ingested": len(items),
            "failed": 0,
            "items": [
                {"status": "ingested", "assetId": f"asset-{i+1}", "relPath": f"{it.get('directory', '')}/{it.get('fileName')}"}
                for i, it in enumerate(items)
            ],
        }


def _tweet_msg(tweet_id: str, date: str, url: str, *, num: int = 1, content: str = "cos photo", ext: str = "png"):
    return (3, url, {"tweet_id": tweet_id, "date": date, "num": num, "count": 1, "content": content, "extension": ext})


class TwitterArchiveTests(unittest.TestCase):
    def setUp(self):
        self._tmp = tempfile.TemporaryDirectory(prefix="synth-tw-secret99-")
        self.root = Path(self._tmp.name)
        self.cookies = self.root / "cookies.txt"
        self.cookie_marker = "-".join(("synthetic", "tw", "cookie"))
        self.cookies.write_text("# Netscape HTTP Cookie File\n" + self.cookie_marker + "\n", encoding="utf-8")
        self.stage = self.root / "stage"
        self.stage.mkdir()
        self.cos_root = self.root / "cos_lib"
        self.cos_root.mkdir()
        self.formal_dir = self.cos_root / "CoserAlpha"
        self.formal_dir.mkdir()
        self.registry_path = self.root / "targets_registry.json"
        self.registry_data = {
            "targets": [
                {
                    "name": "CoserAlpha",
                    "author_handle": "SynthAlpha",
                    "aliases": ["AltHandle_99"],
                    "local_dir": str(self.formal_dir),
                    "twitter_url": "https://x.com/SynthAlpha",
                }
            ]
        }
        self.registry_path.write_text(json.dumps(self.registry_data, ensure_ascii=False, indent=2), encoding="utf-8")
        self.env = {
            env_paths.ENV_TWITTER_COOKIES_FILE: str(self.cookies),
            env_paths.ENV_TWITTER_REGISTRY_FILE: str(self.registry_path),
            env_paths.ENV_TWITTER_STAGE_DIR: str(self.stage),
            "QIMENG_AI_OPENAPI": str(OPENAPI),
            "QIMENG_AI_RULES": str(RULES),
            "QIMENG_AI_GRANTED_PERMISSIONS": "all",
        }
        self.cos_lib = {"id": "lib-cos-1", "name": "COS库", "kind": "cos", "rootPath": str(self.cos_root)}
        self.normal_lib = {"id": "lib-norm-1", "name": "常规库", "kind": "normal", "rootPath": str(self.root / "norm")}

    def tearDown(self):
        self._tmp.cleanup()

    def _ctx(self, client=None):
        return ToolContext(client=client, rules={}, env=dict(self.env))

    def test_status_redacts_paths_and_ignores_symlink_stage_dirs(self):
        outside = self.root / "outside_dir"
        outside.mkdir()
        link = self.stage / "linked_author"
        try:
            link.symlink_to(outside, target_is_directory=True)
        except (OSError, NotImplementedError):
            link = None

        res = tools_twitter.twitter_archive(self._ctx(), {"action": "status"})
        self.assertEqual("status", res["action"])
        self.assertTrue(res["ready"])
        self.assertEqual("go_ingest_local_batch_cos_only", res["pushMode"])
        self.assertEqual(1, res["registryTargetCount"])
        encoded = json.dumps(res, ensure_ascii=False)
        self.assertNotIn("synth-tw-secret99-", encoded)
        self.assertNotIn(self.cookie_marker, encoded)
        if link is not None:
            self.assertNotIn("linked_author", [a["name"] for a in res["stagedAuthors"]])

    def test_alias_matching_case_and_at_prefix(self):
        target = self.registry_data["targets"][0]
        for needle in ("CoserAlpha", "coseralpha", "SynthAlpha", "@synthalpha", "ALTHANDLE_99", "@AltHandle_99"):
            self.assertTrue(twitter_engine.target_matches(target, needle), needle)
        self.assertFalse(twitter_engine.target_matches(target, "other_user"))

    def test_missing_optional_dependencies_returns_structured_chinese_hint(self):
        with patch.object(
            twitter_engine,
            "optional_dependencies_status",
            return_value={"gallery_dl": False, "requests": True, "Pillow": False},
        ):
            # dryRun 预览不要求可选依赖
            dry = tools_twitter.twitter_archive(self._ctx(), {"action": "fetch", "handle": "@AltHandle_99", "dryRun": True})
            self.assertEqual("dry_run", dry["status"])
            self.assertEqual(["gallery_dl", "Pillow"], dry["missingDependencies"])

            # 实际抓取返回结构化中文提示，不因 ImportError 崩溃
            with self.assertRaises(errors.ToolError) as caught:
                tools_twitter.twitter_archive(self._ctx(), {"action": "fetch", "handle": "SynthAlpha"})
            self.assertEqual("CONFIGURATION_ERROR", caught.exception.code)
            self.assertEqual(["gallery_dl", "Pillow"], caught.exception.details["missingDependencies"])
            self.assertIn("缺少可选抓取依赖", caught.exception.message)

    def test_fetch_pinned_out_of_order_dedupe_and_rejected_hash_protection(self):
        # 正式目录已有 IMG_B（用于 SHA-256 跨推文复用），且账本记录了 cutoff 与 IMG_C 拒收哈希
        (self.formal_dir / "existing_b.png").write_bytes(IMG_B)
        formal_ledger = {
            "schema_version": 2,
            "author": "SynthAlpha",
            "latest_archived_tweet_date": "2026-12-01 00:00:00",
            "rejected_hashes": [_sha256(IMG_C)],
            "media_records": {},
        }
        twitter_engine.atomic_json(self.formal_dir / twitter_engine.LEDGER, formal_ledger)

        url_pinned = "https://pbs.twimg.com/media/pinned.png"
        url_new = "https://pbs.twimg.com/media/new_a.png"
        url_dup = "https://pbs.twimg.com/media/dup_b.png"
        url_rej = "https://pbs.twimg.com/media/rej_c.png"

        # 流顺序：第 1 条是 2024 旧置顶推文（< cutoff），其后是 2026-12 新推文 -> 绝不能提前 break！
        messages = {
            "https://x.com/SynthAlpha/timeline": [
                _tweet_msg("100001", "2024-01-01T00:00:00Z", url_pinned, content="pinned old"),
                _tweet_msg("200001", "2026-12-05T10:00:00Z", url_new, content="brand new"),
                _tweet_msg("200002", "2026-12-05T11:00:00Z", url_dup, content="duplicate of formal"),
                _tweet_msg("200003", "2026-12-05T12:00:00Z", url_rej, content="previously rejected"),
            ],
            "https://x.com/AltHandle_99/timeline": [],
        }
        fake_deps = (
            _FakeGdlConfig(),
            _FakeGdlExtractor(messages),
            _FakeRequestsMod({url_new: (200, IMG_A), url_dup: (200, IMG_B), url_rej: (200, IMG_C)}),
            _FakePilImage,
        )
        with patch.object(twitter_engine, "_require_fetch_deps", return_value=fake_deps), \
                patch.object(twitter_engine, "optional_dependencies_status", return_value={"gallery_dl": True, "requests": True, "Pillow": True}), \
                patch.object(twitter_engine.time, "sleep"):
            res = tools_twitter.twitter_archive(self._ctx(), {"action": "fetch", "handle": "@AltHandle_99"})

        self.assertEqual("applied", res["status"])
        self.assertEqual(1, res["totals"]["downloaded"])
        self.assertEqual(1, res["totals"]["reused"])
        self.assertEqual(2, res["totals"]["skipped"])  # 置顶旧推文 + 拒收哈希防复活

        stage_meta = twitter_engine.read_stage(self.stage / "CoserAlpha" / twitter_engine.STAGING)
        self.assertEqual(2, stage_meta["schema_version"])
        self.assertEqual("staged", stage_meta["records"]["200001:1"]["status"])
        self.assertEqual("pc_archived", stage_meta["records"]["200002:1"]["status"])
        self.assertEqual("rejected", stage_meta["records"]["200003:1"]["status"])
        self.assertEqual("2026-12-05 12:00:00", stage_meta["latest_scanned_tweet_date"])

    def test_fetch_401_403_429_aborts_and_preserves_checkpoint(self):
        for code in (401, 403, 429):
            with self.subTest(http_status=code):
                stage_dir = self.stage / "CoserAlpha"
                if stage_dir.exists():
                    for p in stage_dir.iterdir():
                        p.unlink()
                url_block = f"https://pbs.twimg.com/media/block_{code}.png"
                messages = {
                    "https://x.com/SynthAlpha/timeline": [
                        _tweet_msg("300001", "2026-12-06T08:00:00Z", url_block),
                    ],
                }
                fake_deps = (
                    _FakeGdlConfig(),
                    _FakeGdlExtractor(messages),
                    _FakeRequestsMod({url_block: (code, b"")}),
                    _FakePilImage,
                )
                with patch.object(twitter_engine, "_require_fetch_deps", return_value=fake_deps), \
                        patch.object(twitter_engine, "optional_dependencies_status", return_value={"gallery_dl": True, "requests": True, "Pillow": True}), \
                        patch.object(twitter_engine.time, "sleep"):
                    with self.assertRaises(errors.ToolError) as caught:
                        tools_twitter.twitter_archive(self._ctx(), {"action": "fetch", "handle": "SynthAlpha"})
                self.assertEqual("TWITTER_ACCESS_BLOCKED", caught.exception.code)
                meta = twitter_engine.read_stage(stage_dir / twitter_engine.STAGING)
                self.assertFalse(meta.get("scan_complete"))
                self.assertIsNone(meta.get("latest_scanned_tweet_date"))
                self.assertEqual("failed", meta["records"]["300001:1"]["status"])

    def test_fetch_rejects_path_traversal_author_name(self):
        bad_reg = {"targets": [{"name": "../escape_dir", "author_handle": "SynthAlpha", "aliases": []}]}
        self.registry_path.write_text(json.dumps(bad_reg, ensure_ascii=False), encoding="utf-8")
        fake_deps = (_FakeGdlConfig(), _FakeGdlExtractor({}), _FakeRequestsMod({}), _FakePilImage)
        with patch.object(twitter_engine, "_require_fetch_deps", return_value=fake_deps), \
                patch.object(twitter_engine, "optional_dependencies_status", return_value={"gallery_dl": True, "requests": True, "Pillow": True}):
            with self.assertRaises(errors.ToolError) as caught:
                tools_twitter.twitter_archive(self._ctx(), {"action": "fetch", "handle": "SynthAlpha"})
        self.assertEqual("PATH_UNSAFE", caught.exception.code)

    def test_review_and_reject_with_recall_protection_and_schema(self):
        author_stage = self.stage / "CoserAlpha"
        author_stage.mkdir()
        keep_file = author_stage / "2026-12-05_10-00-00_1.png"
        rej_file = author_stage / "2026-12-05_10-01-00_1.png"
        recall_file = author_stage / "[撤回珍藏] 2026-12-05_10-02-00_1.png"
        keep_file.write_bytes(IMG_A)
        rej_file.write_bytes(IMG_B)
        recall_file.write_bytes(IMG_C)
        meta = {
            "schema_version": 2,
            "author": "SynthAlpha",
            "records": {
                "400001:1": {"tweet_id": "400001", "num": 1, "date": "2026-12-05 10:00:00", "filename": keep_file.name, "sha256": _sha256(IMG_A), "status": "staged"},
                "400002:1": {"tweet_id": "400002", "num": 1, "date": "2026-12-05 10:01:00", "filename": rej_file.name, "sha256": _sha256(IMG_B), "status": "staged"},
                "400003:1": {"tweet_id": "400003", "num": 1, "date": "2026-12-05 10:02:00", "filename": recall_file.name, "sha256": _sha256(IMG_C), "status": "staged"},
            },
        }
        twitter_engine.atomic_json(author_stage / twitter_engine.STAGING, meta)

        # review 只读且不泄露绝对路径
        rev = tools_twitter.twitter_archive(self._ctx(), {"action": "review", "handle": "SynthAlpha"})
        self.assertEqual(3, rev["totalStagedOnDisk"])
        self.assertNotIn("synth-tw-secret99-", json.dumps(rev, ensure_ascii=False))
        recall_item = next(it for it in rev["authors"][0]["items"] if it["mediaKey"] == "400003:1")
        self.assertTrue(recall_item["recallProtected"])

        # 经 execute_tool 调用 reject（验证 #32 registry.py Schema 允许 mediaKeys / filenames）
        config = execution.load_config(self.env)
        _spec, rej = execution.execute_tool(
            "twitter.archive",
            {"action": "reject", "handle": "SynthAlpha", "mediaKeys": ["400002:1", "400003:1"]},
            env=self.env,
            config=config,
        )
        self.assertEqual("applied", rej["status"])
        self.assertEqual(1, rej["newlyRejectedCount"])
        self.assertEqual(1, rej["protectedSkippedCount"])
        self.assertFalse(rej_file.exists())
        self.assertTrue(recall_file.exists())  # [撤回珍藏] 绝不被删
        self.assertTrue(keep_file.exists())
        updated = twitter_engine.read_stage(author_stage / twitter_engine.STAGING)
        self.assertIn(_sha256(IMG_B), updated["rejected_hashes"])
        self.assertEqual("staged", updated["records"]["400003:1"]["status"])

    def test_push_cos_only_duplicate_skipped_and_error_code_preservation(self):
        author_stage = self.stage / "CoserAlpha"
        author_stage.mkdir()
        f1 = author_stage / "2026-12-05_10-00-00_1.png"
        f2 = author_stage / "2026-12-05_10-01-00_1.png"
        f3 = author_stage / "[撤回珍藏] 2026-12-05_10-02-00_1.png"
        f1.write_bytes(IMG_A)
        f2.write_bytes(IMG_B)
        f3.write_bytes(IMG_C)
        meta = {
            "schema_version": 2,
            "author": "SynthAlpha",
            "latest_scanned_tweet_date": "2026-12-05 10:02:00",
            "latest_scanned_tweet_id": "500003",
            "records": {
                "500001:1": {"tweet_id": "500001", "num": 1, "date": "2026-12-05 10:00:00", "filename": f1.name, "sha256": _sha256(IMG_A), "status": "staged"},
                "500002:1": {"tweet_id": "500002", "num": 1, "date": "2026-12-05 10:01:00", "filename": f2.name, "sha256": _sha256(IMG_B), "status": "staged"},
                "500003:1": {"tweet_id": "500003", "num": 1, "date": "2026-12-05 10:02:00", "filename": f3.name, "sha256": _sha256(IMG_C), "status": "staged"},
            },
        }
        twitter_engine.atomic_json(author_stage / twitter_engine.STAGING, meta)

        # 1) 拒绝推入非 COS 库（normal 库）
        client_norm = _MockGoClient([self.cos_lib, self.normal_lib])
        with self.assertRaises(errors.ToolError) as caught:
            tools_twitter.twitter_archive(self._ctx(client_norm), {"action": "push", "libraryId": "lib-norm-1"})
        self.assertEqual("INVALID_INPUT", caught.exception.code)
        self.assertEqual([], client_norm.posts)

        # 2) #32 item 4：Go 返回 ingested + duplicate_skipped（必须归入 alreadyPresent，不是 failed！）
        def batch_ok(_path, body):
            items = body["items"]
            self.assertEqual(3, len(items))
            self.assertEqual("skip", body["duplicatePolicy"])
            self.assertFalse(body["move"])
            return {
                "total": 3,
                "ingested": 2,
                "failed": 0,
                "items": [
                    {"status": "ingested", "assetId": "asset-1", "relPath": "CoserAlpha/" + f1.name},
                    {"status": "duplicate_skipped", "assetId": "asset-dup", "relPath": "CoserAlpha/" + f2.name},
                    {"status": "ingested", "assetId": "asset-3", "relPath": "CoserAlpha/" + f3.name},
                ],
            }

        client = _MockGoClient([self.cos_lib, self.normal_lib], batch_handler=batch_ok)
        res = tools_twitter.twitter_archive(self._ctx(client), {"action": "push", "handle": "SynthAlpha"})
        self.assertEqual("applied", res["status"])
        self.assertEqual("go_ingest_local_batch_cos_only", res["pushMode"])
        self.assertEqual("lib-cos-1", res["libraryId"])
        self.assertEqual(2, res["totals"]["ingested"])
        self.assertEqual(1, res["totals"]["alreadyPresent"])
        self.assertEqual(0, res["totals"]["failed"])
        self.assertTrue(res["authors"][0]["stageCleaned"])
        # 仅调 Go ingest-local/batch
        self.assertEqual(1, len(client.posts))
        self.assertEqual("/api/v1/libraries/lib-cos-1/ingest-local/batch", client.posts[0][0])
        # 普通暂存文件已安全清理，[撤回珍藏] 保留在磁盘，正式账本已落盘
        self.assertFalse(f1.exists())
        self.assertFalse(f2.exists())
        self.assertTrue(f3.exists())
        ledger = twitter_engine.load_json(self.formal_dir / twitter_engine.LEDGER)
        self.assertEqual(2, ledger["schema_version"])
        self.assertEqual("archived", ledger["media_records"]["500002:1"]["status"])
        self.assertTrue((self.formal_dir / twitter_engine.SOURCE).is_file())
        self.assertTrue((self.formal_dir / twitter_engine.DESCRIPTION).is_file())
        self.assertIn("author.query(type='cos'", res["nextAction"])
        self.assertIn("avatar_fetch", res["nextAction"])
        self.assertIn("author.avatar.update", res["nextAction"])
        self.assertIn("verifyReadback=true", res["nextAction"])

    def test_push_preserves_go_error_code_and_message_on_item_failure(self):
        author_stage = self.stage / "CoserAlpha"
        author_stage.mkdir()
        f1 = author_stage / "2026-12-06_01-00-00_1.png"
        f1.write_bytes(IMG_A)
        meta = {
            "schema_version": 2,
            "author": "SynthAlpha",
            "records": {
                "600001:1": {"tweet_id": "600001", "num": 1, "date": "2026-12-06 01:00:00", "filename": f1.name, "sha256": _sha256(IMG_A), "status": "staged"},
            },
        }
        twitter_engine.atomic_json(author_stage / twitter_engine.STAGING, meta)

        def batch_fail(_path, _body):
            return {
                "total": 1,
                "ingested": 0,
                "failed": 1,
                "items": [{"status": "failed", "errorCode": "PATH_ESCAPE", "errorMessage": "不在允许目录根内"}],
            }

        client = _MockGoClient([self.cos_lib], batch_handler=batch_fail)
        res = tools_twitter.twitter_archive(self._ctx(client), {"action": "push", "handle": "SynthAlpha"})
        self.assertEqual("partial", res["status"])
        self.assertEqual(1, res["totals"]["failed"])
        self.assertFalse(res["authors"][0]["stageCleaned"])
        failed_item = res["authors"][0]["failedItems"][0]
        self.assertEqual("PATH_ESCAPE", failed_item["error"])
        self.assertEqual("不在允许目录根内", failed_item["message"])
        self.assertTrue(f1.exists())  # 失败项绝不删除暂存副本
        self.assertNotIn("nextAction", res)


if __name__ == "__main__":
    unittest.main()
