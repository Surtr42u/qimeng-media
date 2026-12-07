"""本地 research_kit 适配回归：argv 组装、路径边界、超时与缺失脚本（v4 research.tool）。

全部使用合成数据、临时目录与 127.0.0.1 stub；不访问 8420、不联网、不要求
node/ffmpeg（研究工具的执行路径用假的 _execute 捕获 argv，另测超时与缺失）。
（原 2026-11-08 批次中已退役的 maintenance.* / 旧两阶段断言已按 D-01 移除。）
"""
from __future__ import annotations

import contextlib
import hashlib
import os
import shutil
import sys
import tempfile
import threading
import unittest
import uuid
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from pathlib import Path
from unittest.mock import patch

from ai_maintenance import errors, execution, pathguard, tools_research

ROOT = Path(__file__).resolve().parents[1]
OPENAPI = ROOT / "api" / "openapi.yaml"
RULES = ROOT / "tools" / "ai_maintenance" / "rules.json"
TOKEN = "-".join(("synthetic", "platform", "credential"))

_TEMP_ROOT = ROOT / "tools" / "ai_maintenance" / ".test-temp"
try:
    _TEMP_ROOT.mkdir(parents=True, exist_ok=True)
except OSError:
    _TEMP_ROOT = Path(tempfile.gettempdir())


@contextlib.contextmanager
def temp_dir():
    path = _TEMP_ROOT / ("platform-" + uuid.uuid4().hex)
    os.makedirs(path)
    try:
        yield path
    finally:
        shutil.rmtree(path, ignore_errors=True)


class StubHandler(BaseHTTPRequestHandler):
    seen = []

    def do_GET(self):
        type(self).seen.append(("GET", self.path))
        self.send_response(404)
        self.end_headers()

    def log_message(self, *args):
        pass


class StubServerTest(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        cls.http = ThreadingHTTPServer(("127.0.0.1", 0), StubHandler)
        cls.http.daemon_threads = True
        cls.thread = threading.Thread(target=cls.http.serve_forever, daemon=True)
        cls.thread.start()
        cls.base = f"http://127.0.0.1:{cls.http.server_port}"

    @classmethod
    def tearDownClass(cls):
        cls.http.shutdown()
        cls.http.server_close()
        cls.thread.join(timeout=5)

    def setUp(self):
        StubHandler.seen = []

    def env(self, **extra):
        values = {
            "QIMENG_API_BASE": self.base,
            "QIMENG_API_TOKEN": TOKEN,
            "QIMENG_AI_OPENAPI": str(OPENAPI),
            "QIMENG_AI_RULES": str(RULES),
            "QIMENG_AI_GRANTED_PERMISSIONS": "all",
        }
        values.update(extra)
        return values

    def config(self, **extra):
        return execution.load_config(self.env(**extra))


def _sha256(data: bytes) -> str:
    return hashlib.sha256(data).hexdigest()


def _fake_run(argv, *, env, timeout):
    return {"exitCode": 0, "timedOut": False, "elapsedMs": 3,
            "stdout": b'{"ok":true}', "stderr": b""}


class ResearchAdapterTest(StubServerTest):
    def _files(self, directory: Path):
        jobs = directory / "jobs.jsonl"
        jobs.write_text('{"id":"job-1","file":"synthetic.webp"}\n', encoding="utf-8")
        image = directory / "frame.webp"
        image.write_bytes(b"synthetic-image")
        video = directory / "clip.mp4"
        video.write_bytes(b"synthetic-video")
        return jobs, image, video

    def _config(self, work):
        self._work_env = {"QIMENG_AI_RESEARCH_DIR": str(work)}
        return self.config(**self._work_env)

    def call_research(self, action, payload, config=None):
        env = self.env(**getattr(self, "_work_env", {}))
        return execution.execute_tool(
            "research.tool",
            {"action": action, **payload},
            env=env,
            config=config or execution.load_config(env),
        )

    def test_pipeline_builds_list_argv_and_returns_artifacts(self):
        captured = {}

        def fake(argv, *, env, timeout):
            captured.update({"argv": argv, "env": env, "timeout": timeout})
            Path(argv[argv.index("--out") + 1]).write_text('{"id":"job-1"}\n',
                                                           encoding="utf-8")
            return _fake_run(argv, env=env, timeout=timeout)

        with temp_dir() as directory, temp_dir() as work:
            jobs, _image, _video = self._files(directory)
            with patch.object(tools_research, "_execute", side_effect=fake):
                _spec, result = self.call_research("image_pipeline", {
                    "jobsPath": str(jobs), "maxLens": 5, "dryRun": True,
                    "outDir": str(work),
                }, config=self._config(work))
            argv = captured["argv"]
            self.assertIsInstance(argv, list)
            self.assertTrue(all(isinstance(item, str) for item in argv))
            self.assertIn("--dry-run", argv)
            self.assertEqual("5", argv[argv.index("--max-lens") + 1])
            self.assertEqual(300, captured["timeout"])
            self.assertNotIn("QIMENG_API_TOKEN", captured["env"])
            self.assertEqual(0, result["exitCode"])
            self.assertEqual(1, len(result["artifacts"]))
            self.assertEqual(_sha256(Path(result["artifacts"][0]["path"]).read_bytes()),
                             result["artifacts"][0]["sha256"])
            self.assertNotIn("stdout", result)
            self.assertIn("summary", result)

    def test_search_variants_build_expected_argv(self):
        captured = []

        def fake(argv, *, env, timeout):
            captured.append(list(argv))
            return _fake_run(argv, env=env, timeout=timeout)

        with temp_dir() as directory, temp_dir() as work:
            jobs, image, _video = self._files(directory)
            config = self._config(work)
            with patch.object(tools_research, "_execute", side_effect=fake), \
                    patch.object(tools_research, "_node_binary", return_value="/fake/node"):
                self.call_research("image_search",
                                   {"script": "lens", "jobsPath": str(jobs), "limit": 3},
                                   config=config)
                self.call_research("image_search",
                                   {"script": "yandex", "imagePath": str(image),
                                    "maxAgeHours": 24}, config=config)
                self.call_research("image_search",
                                   {"script": "saucenao", "jobsPath": str(jobs)}, config=config)
            lens, yandex, saucenao = captured
            self.assertEqual("/fake/node", lens[0])
            self.assertIn("lens_batch.mjs", lens[1])
            self.assertEqual("3", lens[lens.index("--limit") + 1])
            self.assertIn("yandex_cbir.py", " ".join(yandex))
            self.assertIn(str(image), yandex)
            self.assertEqual("24", yandex[yandex.index("--max-age-hours") + 1])
            self.assertIn("saucenao_batch.py", " ".join(saucenao))

    def test_search_rejects_mismatched_inputs(self):
        with temp_dir() as directory, temp_dir() as work:
            jobs, image, _video = self._files(directory)
            config = self._config(work)
            with self.assertRaises(errors.ToolError) as caught:
                self.call_research("image_search",
                                   {"script": "yandex", "jobsPath": str(jobs)}, config=config)
            self.assertEqual("INVALID_INPUT", caught.exception.code)
            with self.assertRaises(errors.ToolError) as caught:
                self.call_research("image_search",
                                   {"script": "lens", "jobsPath": str(jobs),
                                    "imagePath": str(image)}, config=config)
            self.assertEqual("INVALID_INPUT", caught.exception.code)

    def test_lens_without_node_is_not_implemented(self):
        with temp_dir() as directory, temp_dir() as work:
            jobs, _image, _video = self._files(directory)
            with patch.object(tools_research.shutil, "which", return_value=None):
                with self.assertRaises(errors.ToolError) as caught:
                    self.call_research("image_search",
                                       {"script": "lens", "jobsPath": str(jobs)},
                                       config=self._config(work))
            self.assertEqual("TOOL_NOT_IMPLEMENTED", caught.exception.code)

    def test_author_probe_captures_stdout_artifact_when_script_has_no_out(self):
        captured = {}

        def fake(argv, *, env, timeout):
            captured["argv"] = list(argv)
            return dict(_fake_run(argv, env=env, timeout=timeout),
                        stdout=b'{"creator":"synthetic"}')

        with temp_dir() as work:
            config = self._config(work)
            with patch.object(tools_research, "_execute", side_effect=fake):
                _spec, result = self.call_research("author_probe", {
                    "script": "kemono", "service": "patreon", "creator": "synthetic"},
                    config=config)
            argv = captured["argv"]
            self.assertIn("kemono_probe.py", [Path(item).name for item in argv])
            self.assertIn("--service", argv)
            self.assertIn("patreon", argv)
            self.assertIn("--creator", argv)
            paths = [item["path"] for item in result["artifacts"]]
            self.assertTrue(any(path.endswith("kemono-result.json") for path in paths))

    def test_media_probe_and_avatar_fetch_argv(self):
        captured = []

        def fake(argv, *, env, timeout):
            captured.append(list(argv))
            return _fake_run(argv, env=env, timeout=timeout)

        with temp_dir() as directory, temp_dir() as work:
            _jobs, _image, video = self._files(directory)
            config = self._config(work)
            with patch.object(tools_research, "_execute", side_effect=fake):
                self.call_research("media_probe",
                                   {"files": [str(video)], "frames": "15,50"}, config=config)
                self.call_research("avatar_fetch",
                                   {"urls": ["https://example.com/a.png"], "outDir": str(work)},
                                   config=config)
            media, avatar = captured
            self.assertIn(str(video), media)
            self.assertIn("--frame-dir", media)
            self.assertEqual("15,50", media[media.index("--frames") + 1])
            self.assertIn("--url", avatar)
            self.assertIn("https://example.com/a.png", avatar)
            self.assertIn("--out-dir", avatar)

    def test_avatar_requires_single_input_source(self):
        with temp_dir() as directory, temp_dir() as work:
            jobs, _image, _video = self._files(directory)
            config = self._config(work)
            with self.assertRaises(errors.ToolError) as caught:
                self.call_research("avatar_fetch", {"jobsPath": str(jobs)}, config=config)
            self.assertEqual("INVALID_INPUT", caught.exception.code)
            with self.assertRaises(errors.ToolError) as caught:
                self.call_research("avatar_fetch",
                                   {"jobsPath": str(jobs), "urls": ["https://example.com/a.png"],
                                    "outDir": str(work)}, config=config)
            self.assertEqual("INVALID_INPUT", caught.exception.code)

    def test_relative_and_repo_paths_are_rejected(self):
        with temp_dir() as work:
            config = self._config(work)
            with self.assertRaises(errors.ToolError) as caught:
                self.call_research("image_pipeline", {"jobsPath": "relative/jobs.jsonl"},
                                   config=config)
            self.assertEqual("INVALID_INPUT", caught.exception.code)
            with self.assertRaises(errors.ToolError) as caught:
                self.call_research("image_pipeline", {"jobsPath": str(RULES)},
                                   config=config)
            self.assertEqual("INVALID_INPUT", caught.exception.code)
            self.assertEqual([], StubHandler.seen)

    def test_missing_script_is_reported_not_implemented(self):
        with temp_dir() as directory, temp_dir() as work, temp_dir() as empty_kit:
            jobs, _image, _video = self._files(directory)
            with patch.object(tools_research, "RESEARCH_KIT_DIR", empty_kit):
                with self.assertRaises(errors.ToolError) as caught:
                    self.call_research("image_pipeline", {"jobsPath": str(jobs)},
                                       config=self._config(work))
            self.assertEqual("TOOL_NOT_IMPLEMENTED", caught.exception.code)

    def test_execute_enforces_timeout(self):
        run = tools_research._execute(
            [sys.executable, "-c", "import time; time.sleep(5)"],
            env={"PYTHONIOENCODING": "utf-8"}, timeout=1)
        self.assertTrue(run["timedOut"])
        self.assertEqual(124, run["exitCode"])

    def test_pathguard_allows_ignored_work_roots_only(self):
        with temp_dir() as directory:
            allowed = pathguard.resolve_local_path(str(directory), env={})
            self.assertTrue(str(allowed).startswith(str(_TEMP_ROOT)))
            with self.assertRaises(errors.ToolError):
                pathguard.resolve_local_path(str(ROOT / "server" / "x.txt"), env={})


if __name__ == "__main__":
    unittest.main()
