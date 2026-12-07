"""内容扫描与命名工作流回归（media_scan / media_naming）。

全部使用合成数据/临时目录，不连接真实 8420、不读真实媒体库。
（原 2026-11-10 批次中退役的 v2 两阶段 prepare/apply 断言已按 D-01 精简。）
"""
from __future__ import annotations

import contextlib
import shutil
import subprocess
import tempfile
import unittest
import uuid
from pathlib import Path

from ai_maintenance import errors, media_naming, media_scan, tools_media
from ai_maintenance.runtime import ToolContext

ROOT = Path(__file__).resolve().parents[1]
OPENAPI = ROOT / "api" / "openapi.yaml"
RULES = ROOT / "tools" / "ai_maintenance" / "rules.json"
TEMP_ROOT = ROOT / "tools" / "ai_maintenance" / ".test-temp"
try:
    TEMP_ROOT.mkdir(parents=True, exist_ok=True)
except OSError:
    TEMP_ROOT = Path(__file__).resolve().parent
TOKEN = "synthetic-20261110-token"


@contextlib.contextmanager
def temp_dir_context(prefix: str = "platform-20261110-"):
    path = TEMP_ROOT / (prefix + uuid.uuid4().hex)
    path.mkdir(parents=True)
    try:
        yield path
    finally:
        shutil.rmtree(path, ignore_errors=True)


class MediaScanTest(unittest.TestCase):
    def _env(self, roots):
        return {
            "QIMENG_API_BASE": "http://127.0.0.1:1",
            "QIMENG_API_TOKEN": TOKEN,
            "QIMENG_AI_OPENAPI": str(OPENAPI),
            "QIMENG_AI_RULES": str(RULES),
            "QIMENG_AI_MEDIA_ROOTS": ",".join(str(item) for item in roots),
            "QIMENG_AI_GRANTED_PERMISSIONS": "read,media.organize",
        }

    def _scan_plan(self, env, payload):
        return media_scan.build_scan_plan(payload, env=env, cache=False)

    def test_scan_aligns_content_dedupes_largest_and_continues_sequence(self):
        with temp_dir_context() as root, temp_dir_context() as target:
            (root / "a.png").write_bytes(b"A" * 400)
            (root / "b copy.png").write_bytes(b"A" * 400)
            (root / "variant NSFW.png").write_bytes(b"N" * 300)
            (root / "seq 1 (1).png").write_bytes(b"1" * 100)
            (root / "seq 1 (2).png").write_bytes(b"2" * 100)
            (root / "seq 1 (3).png").write_bytes(b"3" * 100)
            (root / "seq 1.png").write_bytes(b"4" * 100)
            (root / "authors.txt").write_bytes(b"author-table")
            (root / "authors copy.txt").write_bytes(b"author-table")
            (target / "a.png").write_bytes(b"A" * 400)
            (target / "c.png").write_bytes(b"Z" * 100)
            env = self._env([root, target])
            before = sorted(item.name for item in root.iterdir())
            first = self._scan_plan(env, {
                "scan": {"root": str(root), "targetRoot": str(target),
                         "perceptualLimit": 0}})
            second = self._scan_plan(env, {
                "scan": {"root": str(root), "targetRoot": str(target),
                         "perceptualLimit": 0}})
            self.assertEqual("needs_confirmation", first["status"])
            self.assertEqual(first["planFingerprint"], second["planFingerprint"])
            self.assertEqual(before, sorted(item.name for item in root.iterdir()))
            duplicates = first["duplicates"]
            self.assertEqual(1, len(duplicates))
            self.assertEqual("a.png", duplicates[0]["keep"]["fileName"])
            self.assertEqual(["b copy.png"],
                             [item["fileName"] for item in duplicates[0]["removeCandidates"]])
            self.assertFalse(any(item["fileName"].endswith(".txt")
                                 for group in duplicates
                                 for item in [group["keep"], *group["removeCandidates"]]))
            sequence = next(item for item in first["sequences"]
                            if item["baseKey"] == "seq 1")
            self.assertEqual([1, 2, 3], sequence["pages"])
            self.assertEqual(4, sequence["nextPage"])
            self.assertEqual(4, sequence["suggestedPages"]["seq 1.png"])
            alignment = first["alignment"]
            self.assertTrue(alignment["mergeAllowed"])
            self.assertEqual(1, alignment["onlyInTargetCount"])
            self.assertEqual("target_to_source",
                             alignment["suggestedCopies"][0]["direction"])
            self.assertEqual("c.png",
                             alignment["suggestedCopies"][0]["file"]["fileName"])
            self.assertEqual("planned", first["apply"]["status"])

    def test_alignment_conflict_blocks_bulk_merge_and_keeps_largest(self):
        with temp_dir_context() as source, temp_dir_context() as target:
            (source / "a.png").write_bytes(b"A" * 400)
            (source / "b.png").write_bytes(b"B" * 10)
            (target / "a.png").write_bytes(b"X" * 100)
            (target / "b.png").write_bytes(b"B" * 10)
            (target / "c.png").write_bytes(b"C" * 10)
            env = self._env([source, target])
            plan = self._scan_plan(env, {
                "scan": {"root": str(source), "targetRoot": str(target),
                         "perceptualLimit": 0}})
            alignment = plan["alignment"]
            self.assertFalse(alignment["mergeAllowed"])
            self.assertEqual("blocked", plan["status"])
            self.assertEqual(1, alignment["conflictCount"])
            self.assertEqual("source", alignment["conflicts"][0]["keep"])
            self.assertEqual([], alignment["suggestedCopies"])
            self.assertTrue(alignment["blockedCopies"])

    def test_exact_duplicate_across_variants_is_flagged_not_silently_merged(self):
        files = [
            {"relPath": "x SFW.png", "fileName": "x SFW.png", "sizeBytes": 10,
             "mediaType": "image", "md5": "0" * 32,
             "variantSignature": ["sfw"], "pageNumber": None},
            {"relPath": "x NSFW.png", "fileName": "x NSFW.png", "sizeBytes": 10,
             "mediaType": "image", "md5": "0" * 32,
             "variantSignature": ["nsfw"], "pageNumber": None},
        ]
        groups = media_scan._duplicate_groups(files, "exact")
        self.assertEqual(1, len(groups))
        self.assertTrue(groups[0]["variantMismatch"])
        self.assertTrue(groups[0]["requiresConfirmation"])

    def test_variant_tokens_prevent_perceptual_merges(self):
        base = {
            "mediaType": "image", "dimensions": {"width": 100, "height": 100},
            "perceptual": {"frames": ["0000000000000000"]},
            "variantSignature": ["sfw"], "sizeBytes": 10,
        }
        other = dict(base)
        other["variantSignature"] = ["nsfw"]
        self.assertEqual((False, 64), media_scan._perceptual_similar(base, other))
        same = dict(base)
        same["perceptual"] = {"frames": ["0000000000000000"]}
        self.assertEqual((True, 0), media_scan._perceptual_similar(base, same))
        self.assertIn("sfw", media_scan.variant_signature("x SFW.png"))
        self.assertIn("v2", media_scan.variant_signature("x v2.png"))
        self.assertIn("4k", media_scan.variant_signature("x 4K.png"))

    @unittest.skipUnless(shutil.which("ffmpeg") and shutil.which("ffprobe"),
                         "ffmpeg/ffprobe 未安装，跳过感知哈希集成用例")
    def test_perceptual_hash_detects_same_image(self):
        with temp_dir_context() as root:
            source = root / "src.png"
            subprocess.run(["ffmpeg", "-v", "error", "-f", "lavfi",
                            "-i", "testsrc=size=64x64:duration=1",
                            "-frames:v", "1", str(source)], check=True)
            shutil.copy(source, root / "copy.png")
            env = self._env([root])
            result = media_scan.scan_directory(str(root), env=env, perceptual_limit=5)
            hashes = [item["perceptual"]["frames"][0] for item in result["files"]]
            self.assertEqual(2, len(hashes))
            self.assertEqual(hashes[0], hashes[1])
            groups = media_scan._duplicate_groups(result["files"], "perceptual")
            self.assertTrue(any(group["reason"] == "exact-md5" for group in groups))

    def test_choose_keeper_prefers_largest(self):
        small = {"fileName": "small.png", "sizeBytes": 10, "relPath": "a/small.png"}
        large = {"fileName": "large.png", "sizeBytes": 20, "relPath": "a/large.png"}
        self.assertIs(large, media_scan.choose_keeper([small, large]))

    def test_outside_authorized_root_is_rejected(self):
        with temp_dir_context() as authorized, tempfile.TemporaryDirectory() as outside:
            Path(outside, "x.png").write_bytes(b"x")
            env = self._env([authorized])
            with self.assertRaises(errors.ToolError) as caught:
                self._scan_plan(env, {"scan": {"root": outside, "perceptualLimit": 0}})
            self.assertEqual("PATH_NOT_AUTHORIZED", caught.exception.code)

    def test_scan_can_read_library_root_path(self):
        with temp_dir_context() as root:
            (root / "x.png").write_bytes(b"x")
            env = self._env([root])

            class FakeClient:
                def get(self, path, query=None):
                    self.last = (path, query)
                    return [{"id": "lib-1", "name": "合成库", "rootPath": str(root)}]

            ctx = ToolContext(client=FakeClient(), env=env, rules={"mediaOrganize": {}})
            result = tools_media.media_organize_prepare(
                ctx, {"scan": {"libraryId": "lib-1", "perceptualLimit": 0}})
            self.assertEqual("content-scan", result["diagnostics"]["mode"])
            self.assertEqual("lib-1", result["plan"]["roots"]["source"]["libraryId"])
            self.assertEqual(1, result["plan"]["impact"]["sourceFileCount"])


class NamingWorkflowFixTest(unittest.TestCase):
    def test_page_bracket_is_fixed_to_ascii_parentheses(self):
        rules = media_naming.NamingRules.coerce({})
        self.assertEqual(("(", ")"), rules.page_bracket)
        with self.assertRaises(media_naming.NamingError) as caught:
            media_naming.NamingRules.coerce({"pageBracket": ["【", "】"]})
        self.assertEqual(media_naming.ERR_INVALID_REQUEST, caught.exception.code)

    def test_next_work_number_reclaims_smallest_gap(self):
        index = media_naming.build_work_index([
            "拳皇  不知火舞 1.png",
            "拳皇  不知火舞 3.png",
            "拳皇  不知火舞 4.png",
        ])
        self.assertEqual(2, index.next_work_number("拳皇  不知火舞"))
        dense = media_naming.build_work_index([
            "拳皇  不知火舞 1.png",
            "拳皇  不知火舞 2.png",
        ])
        self.assertEqual(3, dense.next_work_number("拳皇  不知火舞"))

    def test_review_sheets_cover_single_and_date_groups(self):
        files = [
            {"relPath": "210825 1.png", "fileName": "210825 1.png",
             "mediaType": "image", "sizeBytes": 1},
            {"relPath": "210825 2.png", "fileName": "210825 2.png",
             "mediaType": "image", "sizeBytes": 1},
            {"relPath": "230514.png", "fileName": "230514.png",
             "mediaType": "image", "sizeBytes": 1},
            {"relPath": "post-video-1_chf3_prob3.mp4",
             "fileName": "post-video-1_chf3_prob3.mp4",
             "mediaType": "video", "sizeBytes": 1},
        ]
        sheets = media_scan._review_sheets(files, [])
        by_label = {sheet["label"]: sheet for sheet in sheets}
        self.assertEqual(2, by_label["210825"]["fileCount"])
        self.assertEqual(1, by_label["230514"]["fileCount"])
        self.assertEqual(4, sum(sheet["fileCount"] for sheet in sheets))
        self.assertTrue(any(
            any(item["relPath"].startswith("post-video") for item in sheet["files"])
            for sheet in sheets
        ))


if __name__ == "__main__":
    unittest.main()
