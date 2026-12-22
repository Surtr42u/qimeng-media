"""subtitle_kit 本地字幕与 D-19 规范校验单元测试（全用合成临时文件，不碰真实库）。"""
from __future__ import annotations

import json
import sys
import tempfile
import unittest
from pathlib import Path

ROOT = Path(__file__).resolve().parents[1]
if str(ROOT / "tools" / "subtitle_kit") not in sys.path:
    sys.path.insert(0, str(ROOT / "tools" / "subtitle_kit"))

import subtitle_tool  # noqa: E402


class SubtitleKitTests(unittest.TestCase):
    def test_compute_ass_layout_landscape_and_portrait(self):
        land = subtitle_tool.compute_ass_layout(1920, 1080)
        self.assertEqual(1920, land["playResX"])
        self.assertEqual(1080, land["playResY"])
        self.assertEqual(54, land["fontSize"])

        port = subtitle_tool.compute_ass_layout(1080, 1920)
        self.assertEqual(1080, port["playResX"])
        self.assertEqual(1920, port["playResY"])
        self.assertLess(port["fontSize"], land["fontSize"])

    def test_format_ass_timestamp(self):
        self.assertEqual("0:00:00.00", subtitle_tool.format_ass_timestamp(0))
        self.assertEqual("0:01:05.25", subtitle_tool.format_ass_timestamp(65.254))
        self.assertEqual("1:02:03.50", subtitle_tool.format_ass_timestamp(3723.5))

    def test_compute_d19_paths_and_existing_detection(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            lib_root = root / "1  3D"
            sub_dir = root / subtitle_tool.SUBTITLE_DIR_NAME / "1  3D" / "合集"
            (lib_root / "合集").mkdir(parents=True)
            sub_dir.mkdir(parents=True)
            video = lib_root / "合集" / "作品  角色 1.mp4"
            video.write_bytes(b"synthetic")
            existing = sub_dir / "作品  角色 1.zh.ass"
            existing.write_text("stub", encoding="utf-8")

            d19 = subtitle_tool.compute_d19_paths(video, lib_root)
            self.assertEqual(str(sub_dir), d19["subtitleDir"])
            self.assertTrue(d19["targets"]["zh"]["exists"])
            self.assertFalse(d19["targets"]["en"]["exists"])
            self.assertEqual(["作品  角色 1.zh.ass"], d19["existingMatchingFiles"])

    def test_render_and_validate_d19_roundtrip_and_no_overwrite(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            lib_root = root / "1  3D"
            sub_dir = root / subtitle_tool.SUBTITLE_DIR_NAME / "1  3D"
            lib_root.mkdir(parents=True)
            sub_dir.mkdir(parents=True)
            video = lib_root / "示例 1 (1).mp4"
            video.write_bytes(b"synthetic")
            seg_json = root / "segs.json"
            seg_json.write_text(json.dumps({
                "videoStem": video.stem,
                "width": 1280,
                "height": 720,
                "segments": [
                    {"index": 1, "start": 0.5, "end": 2.75, "zh": "第一行\n第二行", "en": "Line 1"},
                ],
            }, ensure_ascii=False), encoding="utf-8")

            out_ass = sub_dir / f"{video.stem}.zh.ass"
            rc = subtitle_tool.main([
                "render", "--segments", str(seg_json), "--out", str(out_ass), "--text-field", "zh",
            ])
            self.assertEqual(0, rc)
            text = out_ass.read_text(encoding="utf-8")
            self.assertIn(f"Title: {video.stem}", text)
            self.assertIn("PlayResX: 1280", text)
            self.assertIn(r"第一行\N第二行", text)

            # 默认拒绝覆盖已有字幕
            rc_dup = subtitle_tool.main([
                "render", "--segments", str(seg_json), "--out", str(out_ass), "--text-field", "zh",
            ])
            self.assertEqual(1, rc_dup)

            # validate 应通过
            verdict = subtitle_tool.validate_subtitle(video, out_ass)
            self.assertTrue(verdict["ok"], verdict)
            self.assertEqual("zh", verdict["lang"])
            self.assertEqual(video.stem, verdict["assTitle"])

            # 改坏主干应报不匹配
            bad_ass = sub_dir / "错误主干.zh.ass"
            bad_ass.write_text(text, encoding="utf-8")
            bad = subtitle_tool.validate_subtitle(video, bad_ass)
            self.assertFalse(bad["ok"])
            self.assertTrue(any("主干" in msg for msg in bad["issues"]))

    def test_detect_cached_models_reads_only_local_snapshots(self):
        with tempfile.TemporaryDirectory() as tmp:
            hub = Path(tmp)
            snap = hub / "models--Systran--faster-whisper-small" / "snapshots" / "abc123"
            snap.mkdir(parents=True)
            (snap / "model.bin").write_bytes(b"fake")
            found = subtitle_tool.detect_cached_models({"HF_HUB_CACHE": str(hub)})
            self.assertFalse(found["large-v3"])
            self.assertTrue(found["small"])


if __name__ == "__main__":
    unittest.main()
