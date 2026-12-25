"""BL-PORT-1 runtime-endpoint.json 自动发现与安全校验单测（纯临时目录与合成数据）。"""
from __future__ import annotations

import json
import os
import tempfile
import time
import unittest
from pathlib import Path
from unittest.mock import patch

from ai_maintenance import (
    client,
    env_paths,
    errors,
    execution,
    mcp_server,
    model_output,
    package,
    registry,
    targets,
    task_admin,
    task_controls,
)

TOKEN = "-".join(("synthetic", "endpoint", "token"))


class RuntimeEndpointDiscoveryTests(unittest.TestCase):
    def _write_endpoint(self, directory: Path, content: str | bytes, name: str = "runtime-endpoint.json") -> Path:
        path = directory / name
        if isinstance(content, bytes):
            path.write_bytes(content)
        else:
            path.write_text(content, encoding="utf-8")
        return path

    def _assert_fails_without_leak(self, endpoint_path: Path, secret_marker: str = ""):
        env = {
            client.RUNTIME_ENDPOINT_FILE_ENV: str(endpoint_path),
            client.API_TOKEN_ENV: TOKEN,
        }
        with self.assertRaises(client.ConfigError) as caught:
            client.read_config(env)
        message = str(caught.exception)
        self.assertIn(client.RUNTIME_ENDPOINT_FILE_ENV, message)
        self.assertNotIn(str(endpoint_path), message)
        self.assertNotIn(endpoint_path.name, message)
        self.assertNotIn(TOKEN, message)
        if secret_marker:
            self.assertNotIn(secret_marker, message)

    def test_explicit_api_base_takes_precedence(self):
        with tempfile.TemporaryDirectory() as directory:
            missing = Path(directory) / "does-not-exist.json"
            env = {
                client.API_BASE_ENV: "http://127.0.0.1:8420/",
                client.RUNTIME_ENDPOINT_FILE_ENV: str(missing),
                client.API_TOKEN_ENV: TOKEN,
            }
            base, token = client.read_config(env)
            self.assertEqual("http://127.0.0.1:8420", base)
            self.assertEqual(TOKEN, token)

    def test_unset_and_auto_read_valid_loopback_endpoints(self):
        cases = (
            ("", {"localUrl": "http://127.0.0.1:49123"}, "http://127.0.0.1:49123"),
            ("auto", {"localUrl": "http://localhost:49124/"}, "http://localhost:49124"),
            ("AUTO", {"localUrl": "http://[::1]:49125"}, "http://[::1]:49125"),
            ("", {"port": 49126}, "http://127.0.0.1:49126"),
            ("auto", {"localUrl": "", "port": 49127}, "http://127.0.0.1:49127"),
        )
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            for idx, (base_setting, payload, expected) in enumerate(cases):
                ep = self._write_endpoint(root, json.dumps(payload), f"ep-{idx}.json")
                env = {
                    client.RUNTIME_ENDPOINT_FILE_ENV: str(ep),
                    client.API_TOKEN_ENV: TOKEN,
                }
                if base_setting:
                    env[client.API_BASE_ENV] = base_setting
                base, token = client.read_config(env)
                self.assertEqual(expected, base)
                self.assertEqual(TOKEN, token)

    def test_unset_both_preserves_legacy_missing_error(self):
        with self.assertRaises(client.ConfigError) as caught:
            client.read_config({client.API_TOKEN_ENV: TOKEN})
        self.assertEqual("缺少环境变量：QIMENG_API_BASE", str(caught.exception))

        with self.assertRaises(client.ConfigError) as caught_both:
            client.read_config({})
        self.assertEqual("缺少环境变量：QIMENG_API_BASE, QIMENG_API_TOKEN", str(caught_both.exception))

    def test_auto_without_endpoint_file_fails_closed(self):
        with self.assertRaises(client.ConfigError) as caught:
            client.read_config({client.API_BASE_ENV: "auto", client.API_TOKEN_ENV: TOKEN})
        self.assertIn(client.RUNTIME_ENDPOINT_FILE_ENV, str(caught.exception))

    def test_rejects_non_loopback_and_invalid_urls_without_leak(self):
        bad_payloads = (
            {"localUrl": "http://192.168.1.10:8420"},
            {"localUrl": "http://10.0.0.5:8420"},
            {"localUrl": "http://0.0.0.0:8420"},
            {"localUrl": "http://example.com:8420"},
            {"localUrl": "http://evil.localhost:8420"},
            {"localUrl": "http://[::ffff:127.0.0.1]:8420"},
            {"localUrl": "https://127.0.0.1:8420"},
            {"localUrl": "http://127.0.0.1:8420/api"},
            {"localUrl": "http://user:pass@127.0.0.1:8420"},
            {"localUrl": "http://127.0.0.1:8420?x=1"},
            {"localUrl": "http://192.168.1.10:8420", "port": 49123},
            {"localUrl": 12345},
            {"localUrl": "http://127.0.0.1:0"},
            {"port": 0},
            {"port": 70000},
            {"port": True},
            {"port": "49123"},
            {},
        )
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            for idx, payload in enumerate(bad_payloads):
                ep = self._write_endpoint(root, json.dumps(payload), f"bad-{idx}.json")
                marker = str(payload.get("localUrl") or "")
                self._assert_fails_without_leak(ep, marker)

    def test_rejects_missing_corrupt_oversized_directory_and_control_chars(self):
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            self._assert_fails_without_leak(root / "missing-secret-dir.json", "missing-secret-dir")
            self._assert_fails_without_leak(root, root.name)

            bad_json = self._write_endpoint(root, "{secret-marker-not-json", "corrupt.json")
            self._assert_fails_without_leak(bad_json, "secret-marker-not-json")

            bad_utf8 = self._write_endpoint(root, b"\xff\xfe\xfd", "bad-utf8.json")
            self._assert_fails_without_leak(bad_utf8)

            non_obj = self._write_endpoint(root, json.dumps(["http://127.0.0.1:8420"]), "array.json")
            self._assert_fails_without_leak(non_obj, "127.0.0.1")

            padding = " " * (client.RUNTIME_ENDPOINT_MAX_BYTES + 1)
            oversized = self._write_endpoint(
                root,
                '{"localUrl":"http://127.0.0.1:8420"}' + padding,
                "huge.json",
            )
            self._assert_fails_without_leak(oversized)

            with self.assertRaises(client.ConfigError) as caught_ctrl:
                client.read_config({
                    client.RUNTIME_ENDPOINT_FILE_ENV: str(bad_json) + "\nsecret",
                    client.API_TOKEN_ENV: TOKEN,
                })
            self.assertIn(client.RUNTIME_ENDPOINT_FILE_ENV, str(caught_ctrl.exception))
            self.assertNotIn("secret", str(caught_ctrl.exception))

    def test_rejects_symlink(self):
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            target = self._write_endpoint(
                root,
                json.dumps({"localUrl": "http://127.0.0.1:49128"}),
                "real-endpoint.json",
            )
            link = root / "link-endpoint.json"
            try:
                os.symlink(target, link)
            except (OSError, NotImplementedError):
                self.skipTest("当前平台/权限不允许创建符号链接")
            self._assert_fails_without_leak(link, "real-endpoint")

    def test_callers_reuse_endpoint_discovery(self):
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            ep = self._write_endpoint(
                root,
                json.dumps({"localUrl": "http://127.0.0.1:49129", "port": 49129}),
            )
            env = {
                client.API_BASE_ENV: "auto",
                client.RUNTIME_ENDPOINT_FILE_ENV: str(ep),
                client.API_TOKEN_ENV: TOKEN,
            }
            with patch.dict(os.environ, env, clear=True):
                self.assertEqual(("http://127.0.0.1:49129", TOKEN), client.read_config())

            spec = registry.get("health.check")
            self.assertEqual("http://127.0.0.1:49129", execution._client_context(spec, env).base)
            self.assertEqual("http://127.0.0.1:49129", task_admin._client(env).base)
            self.assertEqual(registry.RUNTIME_READY, registry._runtime_status(spec, env))
            self.assertTrue(targets.detect(env)["capabilities"]["api"])
            self.assertEqual("http://127.0.0.1:49129", task_controls.SessionBudget(env).api_base)
            # 显式非私网测试 URL 在离线预算/授权匹配中保留原语义，不被额外拦截。
            self.assertEqual(
                "http://example.test:8420",
                task_controls.SessionBudget({client.API_BASE_ENV: "http://example.test:8420/"}).api_base,
            )
            self.assertIn("apiInstanceSha256", model_output._binding(env, "1.0.0", "health.check"))

            doctor_ok = package.doctor(env=env)
            api_check = next(item for item in doctor_ok["checks"] if item["id"] == "api.base")
            self.assertEqual("ok", api_check["status"])
            self.assertNotIn(str(ep), json.dumps(api_check, ensure_ascii=False))
            self.assertNotIn("49129", json.dumps(api_check, ensure_ascii=False))

            env_status = env_paths.describe_env_status(env, group="api")
            encoded = json.dumps(env_status, ensure_ascii=False)
            self.assertNotIn(str(ep), encoded)
            self.assertEqual(client.RUNTIME_ENDPOINT_FILE_ENV, env_status[0]["envVar"])
            self.assertTrue(env_status[0]["configured"])
            self.assertTrue(env_status[0]["exists"])

            bad_env = {
                client.API_BASE_ENV: "auto",
                client.RUNTIME_ENDPOINT_FILE_ENV: str(root / "missing.json"),
                client.API_TOKEN_ENV: TOKEN,
            }
            doctor_bad = package.doctor(env=bad_env)
            bad_api_check = next(item for item in doctor_bad["checks"] if item["id"] == "api.base")
            self.assertEqual("error", bad_api_check["status"])
            self.assertIn(client.RUNTIME_ENDPOINT_FILE_ENV, bad_api_check["message"])
            self.assertNotIn(str(root), bad_api_check["message"])
            doctor_ws = package.doctor(env={
                client.API_BASE_ENV: " http://127.0.0.1:8420",
                client.API_TOKEN_ENV: TOKEN,
            })
            ws_check = next(item for item in doctor_ws["checks"] if item["id"] == "api.base")
            self.assertEqual("error", ws_check["status"])
            self.assertEqual("QIMENG_API_BASE 首尾不能有空白", ws_check["message"])
            self.assertEqual(registry.RUNTIME_UNCONFIGURED, registry._runtime_status(spec, bad_env))
            self.assertFalse(targets.detect(bad_env)["capabilities"]["api"])
            with self.assertRaises(errors.ToolError) as caught:
                task_admin._client(bad_env)
            self.assertEqual("CONFIGURATION_ERROR", caught.exception.code)
            self.assertNotIn(str(root), caught.exception.message)

    def test_missing_endpoint_allows_mcp_handshake_and_offline_tools_only(self):
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            missing_ep = root / "stopped-runtime-endpoint.json"
            stopped_env = {
                client.API_BASE_ENV: "auto",
                client.RUNTIME_ENDPOINT_FILE_ENV: str(missing_ep),
                client.API_TOKEN_ENV: TOKEN,
            }
            # 服务端未启动（端点文件缺失）时，MCP tools/list 与离线 guide 仍须可用。
            server = mcp_server.McpServer(env=stopped_env)
            listing = server._tools_list()
            self.assertTrue(listing.get("tools"))
            config = execution.load_config(stopped_env)
            self.assertEqual("", config.budget.api_base)
            _spec, guide_result = execution.execute_tool("guide", {"scene": "overview"}, env=stopped_env, config=config)
            self.assertIsInstance(guide_result, dict)

            # 网络工具与持久化任务预算仍必须 fail-closed 且不泄露路径。
            with self.assertRaises(errors.ToolError) as net_err:
                execution.execute_tool("health.check", {}, env=stopped_env, config=config)
            self.assertEqual("CONFIGURATION_ERROR", net_err.exception.code)
            self.assertIn(client.RUNTIME_ENDPOINT_FILE_ENV, net_err.exception.message)
            self.assertNotIn(str(root), net_err.exception.message)

            with self.assertRaises(errors.ToolError) as budget_err:
                task_controls.SessionBudget({
                    **stopped_env,
                    "QIMENG_AI_TASK_ID": "task-stopped",
                    "QIMENG_AI_STATE_DIR": str(root),
                })
            self.assertEqual("CONFIGURATION_ERROR", budget_err.exception.code)
            self.assertIn(client.RUNTIME_ENDPOINT_FILE_ENV, budget_err.exception.message)
            self.assertNotIn(str(root), budget_err.exception.message)

    def test_budget_renew_reresolves_rotated_endpoint_port(self):
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            ep = self._write_endpoint(root, json.dumps({"localUrl": "http://127.0.0.1:49129"}))
            env = {
                client.API_BASE_ENV: "auto",
                client.RUNTIME_ENDPOINT_FILE_ENV: str(ep),
                client.API_TOKEN_ENV: TOKEN,
                "QIMENG_AI_TASK_ID": "task-rotate",
                "QIMENG_AI_STATE_DIR": str(root),
            }
            budget = task_controls.SessionBudget(env)
            self.assertEqual("http://127.0.0.1:49129", budget.api_base)

            # 模拟服务端重启并回退到新端口：授权必须按最新端点文件比对，而非缓存的旧端口。
            self._write_endpoint(root, json.dumps({"localUrl": "http://127.0.0.1:49130"}))
            grant_path = root / "grant.json"
            grant_path.write_text(json.dumps({
                "version": 1,
                "apiBase": "http://127.0.0.1:49129",
                "expiresAt": time.time() + 60,
                "allow": [{"tool": "budget.renew"}],
            }), encoding="utf-8")
            with self.assertRaises(errors.ToolError) as mismatch:
                budget._renew_authorization_digest(str(grant_path))
            self.assertEqual("AUTHORIZATION_MISMATCH", mismatch.exception.code)

            grant_path.write_text(json.dumps({
                "version": 1,
                "apiBase": "http://127.0.0.1:49130",
                "expiresAt": time.time() + 60,
                "allow": [{"tool": "budget.renew"}],
            }), encoding="utf-8")
            digest = budget._renew_authorization_digest(str(grant_path))
            self.assertEqual(64, len(digest))

    def test_runtime_endpoint_instance_id_and_anonymous_fallback_pool_probe(self):
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            ep = self._write_endpoint(
                root,
                json.dumps({"localUrl": "http://127.0.0.1:18420", "port": 18420, "instanceId": "inst-abc"}),
            )
            info = client.read_runtime_endpoint(str(ep))
            self.assertEqual("http://127.0.0.1:18420", info["localUrl"])
            self.assertEqual("inst-abc", info["instanceId"])
            self.assertEqual("http://127.0.0.1:18420", client.read_runtime_endpoint_url(str(ep)))

            bad_inst = self._write_endpoint(root, json.dumps({"port": 8420, "instanceId": 123}), "bad-inst.json")
            self._assert_fails_without_leak(bad_inst)

            self.assertEqual((18420, 28420, 38420), client.fallback_loopback_ports({}))
            self.assertEqual(
                (19000, 29000),
                client.fallback_loopback_ports({client.FALLBACK_PORTS_ENV: "19000,18421,bad,29000,19000"}),
            )
            self.assertEqual(
                ["http://127.0.0.1:8420", "http://127.0.0.1:18420", "http://127.0.0.1:28420", "http://127.0.0.1:38420"],
                client.loopback_candidate_urls({}),
            )

            seen_auth_headers: list[str | None] = []

            class _Resp:
                def __init__(self, body: dict):
                    self._raw = json.dumps(body).encode("utf-8")

                def read(self, _n=-1):
                    return self._raw

                def __enter__(self):
                    return self

                def __exit__(self, *_args):
                    return False

            class _Opener:
                def open(self, req, timeout=None):
                    seen_auth_headers.append(req.headers.get("Authorization"))
                    if ":8420/" in req.full_url:
                        return _Resp({"instanceId": "wrong-inst", "version": "1.0.0"})
                    if ":18420/" in req.full_url:
                        return _Resp({"instanceId": "inst-abc", "version": "1.0.0"})
                    raise client.NetworkError("network_error")

            found = client.discover_loopback_api_base(
                {client.API_TOKEN_ENV: TOKEN},
                expected_instance_id="inst-abc",
                opener=_Opener(),
            )
            self.assertEqual("http://127.0.0.1:18420", found)
            self.assertTrue(all(h is None for h in seen_auth_headers), f"probe must never send Bearer: {seen_auth_headers}")


if __name__ == "__main__":
    unittest.main()
