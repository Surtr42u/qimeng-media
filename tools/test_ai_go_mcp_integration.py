"""真实隔离 Go + stdio MCP 行为回归（Phase 5 v4 19 工具 + §19 + §21）；由云端显式提供同 revision 二进制。

不使用生产地址/凭据；所有库、源文件与服务数据都由本测试创建在临时根内。
没有 QIMENG_TEST_SERVER_BINARY 时跳过，不回退已有服务。
"""
from __future__ import annotations

import base64
import json
import os
import queue
import secrets
import socket
import subprocess
import sys
import tempfile
import threading
import time
import unittest
import uuid
from pathlib import Path
from urllib import error, parse, request

from ai_maintenance import recipes, registry

ROOT = Path(__file__).resolve().parents[1]
PNG = base64.b64decode(
    "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mP8/x8AAwMCAO+jRZkAAAAASUVORK5CYII="
)
PNG_B64 = base64.b64encode(PNG).decode("ascii")


def stop(process):
    if process.poll() is None:
        process.terminate()
        try:
            process.wait(timeout=10)
        except subprocess.TimeoutExpired:
            process.kill()
            process.wait(timeout=5)


class StdioClient:
    def __init__(self, env):
        self.process = subprocess.Popen(
            [sys.executable, "-X", "utf8", str(ROOT / "tools/ai_maintenance/mcp_server.py")],
            stdin=subprocess.PIPE, stdout=subprocess.PIPE, stderr=subprocess.DEVNULL,
            text=True, encoding="utf-8", env=env, cwd=ROOT,
            creationflags=subprocess.CREATE_NO_WINDOW if os.name == "nt" else 0,
        )
        self.responses = queue.Queue()
        self.sequence = 0
        self.reader = threading.Thread(target=self.read, daemon=True)
        self.reader.start()
        self.send("initialize", {"protocolVersion": "2025-06-18", "capabilities": {},
                                 "clientInfo": {"name": "isolated-go-pilot-v4", "version": "1"}})

    def read(self):
        for line in self.process.stdout:
            self.responses.put(json.loads(line))

    def send(self, method, params):
        self.sequence += 1
        self.process.stdin.write(json.dumps({"jsonrpc": "2.0", "id": self.sequence,
                                            "method": method, "params": params}) + "\n")
        self.process.stdin.flush()
        while True:
            result = self.responses.get(timeout=30)
            if "id" not in result:  # Ignore server notifications such as tools/list_changed.
                continue
            if result.get("id") != self.sequence or "error" in result:
                raise AssertionError(f"MCP protocol response mismatch: {result}")
            return result["result"]

    def call(self, tool, arguments):
        return self.send("tools/call", {"name": tool, "arguments": arguments})

    def close(self):
        stop(self.process)
        for stream in (self.process.stdin, self.process.stdout):
            stream.close()
        self.reader.join(timeout=5)


@unittest.skipUnless(os.environ.get("QIMENG_TEST_SERVER_BINARY"), "仅云端提供隔离 Go 二进制时运行")
class GoMcpIntegration(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        cls.temp = tempfile.TemporaryDirectory(prefix="qimeng-ai-pilot-")
        cls.addClassCleanup(cls.temp.cleanup)
        cls.root = Path(cls.temp.name)
        cls.media = cls.root / "media"
        cls.cos_media = cls.root / "cos_media"
        cls.sources = cls.root / "sources"
        cls.cos_pack = cls.sources / "cos_pack"
        for directory in (cls.media, cls.cos_media, cls.sources, cls.cos_pack):
            directory.mkdir(parents=True, exist_ok=True)
        cls.source = cls.sources / "输入.png"
        cls.source.write_bytes(PNG)
        (cls.cos_pack / "01.png").write_bytes(PNG)
        (cls.cos_pack / "02.png").write_bytes(PNG + b"\x00")
        with socket.socket() as sock:
            sock.bind(("127.0.0.1", 0))
            port = sock.getsockname()[1]
        if port == 8420:
            raise AssertionError("不能使用生产端口")
        cls.base = f"http://127.0.0.1:{port}"
        cls.secret = secrets.token_urlsafe(32)
        config = cls.root / "config.json"
        # JSON 同时是 YAML；路径来自本测试新建根，不读取本机配置。
        config.write_text(json.dumps({
            "listen": f"127.0.0.1:{port}",
            "data_dir": str(cls.root / "data"),
            "auth_dev_mode": True,
            "auth_dev_shared_secret": cls.secret,
            "allowed_library_roots": [str(cls.media), str(cls.cos_media)],
            "backup": {"enabled": False},
            "scanner": {"poll_interval": "1h", "watch_enabled": False},
        }), encoding="utf-8")
        cls.env = {k: v for k, v in os.environ.items() if not k.startswith("QIMENG_")}
        cls.server_env = dict(cls.env, QIMENG_INGEST_LOCAL_ROOTS=str(cls.sources))
        log = (cls.root / "server.log").open("wb")
        cls.addClassCleanup(log.close)
        cls.server = subprocess.Popen(
            [os.environ["QIMENG_TEST_SERVER_BINARY"], "-config", str(config)],
            cwd=cls.root, env=cls.server_env, stdout=log, stderr=log,
            creationflags=subprocess.CREATE_NO_WINDOW if os.name == "nt" else 0,
        )
        cls.addClassCleanup(stop, cls.server)
        for _ in range(200):
            try:
                if cls.http("GET", "/api/v1/readyz")[0] == 200:
                    break
            except OSError:
                pass
            if cls.server.poll() is not None:
                raise AssertionError("隔离 Go 服务启动失败；不回退生产服务")
            time.sleep(0.1)
        else:
            raise AssertionError("隔离服务未就绪")
        status, auth = cls.http("POST", "/api/v1/auth/dev-login", {},
                                headers={"X-Qimeng-Dev-Secret": cls.secret})
        if status != 200:
            raise AssertionError("隔离管理员初始化失败")
        cls.admin = auth["token"]
        status, library = cls.http(
            "POST", "/api/v1/libraries",
            {"name": "合成库", "rootPath": str(cls.media), "kind": "normal"},
            cls.admin,
        )
        if status != 201:
            raise AssertionError("合成常规库创建失败")
        cls.library = library["id"]
        status, cos_lib = cls.http(
            "POST", "/api/v1/libraries",
            {"name": "合成COS库", "rootPath": str(cls.cos_media), "kind": "cos"},
            cls.admin,
        )
        if status != 201:
            raise AssertionError("合成 COS 库创建失败")
        cls.cos_library = cos_lib["id"]

    @classmethod
    def http(cls, method, path, body=None, token=None, headers=None):
        request_headers = {"Content-Type": "application/json", **(headers or {})}
        if token:
            request_headers["Authorization"] = "Bearer " + token
        req = request.Request(
            cls.base + path,
            data=None if body is None else json.dumps(body).encode(),
            method=method,
            headers=request_headers,
        )
        try:
            response = request.urlopen(req, timeout=10)
        except error.HTTPError as exc:
            response = exc
        with response:
            raw = response.read()
            return response.status, json.loads(raw) if raw else None

    @classmethod
    def http_bytes(cls, path, token=None):
        request_headers = {}
        if token:
            request_headers["Authorization"] = "Bearer " + token
        req = request.Request(cls.base + path, method="GET", headers=request_headers)
        try:
            response = request.urlopen(req, timeout=10)
        except error.HTTPError as exc:
            response = exc
        with response:
            return response.status, response.headers.get("Content-Type", ""), response.read()

    def client(self, *, scopes=None, permissions=None, readonly=False):
        scopes = scopes or [
            "read",
            "author.write",
            "asset.upload",
            "asset.write",
            "asset.author.write",
            "library.write",
            "media.organize",
            "asset.delete",
            "trash.restore",
        ]
        status, secret = self.http(
            "POST", "/api/v1/ai-clients",
            {"label": "pilot-" + secrets.token_hex(6), "scopes": scopes},
            self.admin,
        )
        self.assertEqual(201, status)
        env = dict(
            self.env,
            QIMENG_API_BASE=self.base,
            QIMENG_API_TOKEN=secret["token"],
            QIMENG_AI_STORAGES=f"sources={self.sources}",
            QIMENG_AI_READ_ROOTS=str(self.sources),
            QIMENG_AI_GRANTED_PERMISSIONS=permissions or "all",
            QIMENG_AI_MCP_DISCOVERY="full",
        )
        if readonly:
            env["QIMENG_AI_READONLY"] = "1"
        client = StdioClient(env)
        self.addCleanup(client.close)
        return client, env

    def result(self, client, tool, arguments):
        response = client.call(tool, arguments)
        failure = response.get("structuredContent") or {}
        error_code = failure.get("error") or failure.get("code")
        if not error_code and isinstance(failure.get("body"), dict):
            error_code = failure["body"].get("code")
        if not isinstance(error_code, str) or not error_code \
                or len(error_code) > 80 \
                or not all(ch.isascii() and (ch.isalnum() or ch in "_.-") for ch in error_code):
            error_code = "unknown"
        self.assertFalse(response["isError"], f"{tool}: {error_code}")
        return response["structuredContent"]["result"]

    def test_v4_19_tools_discovery_guide_and_health(self):
        client, _ = self.client()
        listing = client.send("tools/list", {})
        names = [tool["name"] for tool in listing["tools"]]
        self.assertEqual(19, len(names))
        self.assertEqual(registry.tool_ids(), names)
        for tool in listing["tools"]:
            self.assertNotIn("unavailable", tool["description"].lower())

        overview = self.result(client, "guide", {"scene": "overview"})
        self.assertEqual("overview", overview["scene"])
        self.assertEqual(11, len(overview["scenes"]))

        health = self.result(client, "health.check", {"ready": True, "includeEnv": True})
        self.assertEqual("/api/v1/readyz", health["probe"])
        self.assertIn("envStatus", health)

    def test_ingest_local_batch_upload_fallback_and_scan(self):
        client, _ = self.client()
        local_src = self.sources / "本机批量 1.png"
        local_src.write_bytes(PNG)

        # dryRun 预检不落盘
        dry = self.result(client, "asset.ingest", {
            "libraryId": self.library,
            "mode": "local",
            "paths": [str(local_src)],
            "move": False,
            "directory": "常规批次",
            "source": "合成作品",
            "characters": ["合成角色"],
            "dryRun": True,
        })
        self.assertEqual("dry_run", dry["status"])
        self.assertFalse((self.media / "常规批次" / "本机批量 1.png").exists())

        # 一步本机批量入库
        applied = self.result(client, "asset.ingest", {
            "libraryId": self.library,
            "mode": "local",
            "paths": [str(local_src)],
            "move": False,
            "directory": "常规批次",
            "source": "合成作品",
            "characters": ["合成角色"],
        })
        self.assertEqual("applied", applied["status"])
        self.assertEqual(1, applied["ingested"])
        self.assertEqual(PNG, (self.media / "常规批次" / "本机批量 1.png").read_bytes())

        # HTTP upload 兜底
        uploaded = self.result(client, "asset.ingest", {
            "libraryId": self.library,
            "mode": "upload",
            "path": str(self.source),
            "fileName": "合成上传 1.png",
            "operationId": str(uuid.uuid4()),
        })
        self.assertEqual("applied", uploaded["status"])
        self.assertEqual(PNG, (self.media / "合成上传 1.png").read_bytes())

        scan = self.result(client, "library.manage", {"action": "scan", "libraryId": self.library})
        self.assertEqual("accepted", scan["status"])

    def test_section19_cos_folder_ingest_asset_query_and_author_query(self):
        client, _ = self.client()

        # COS 库禁止传常规作者/出处字段（本地门禁早拒）
        rejected = client.call("asset.ingest", {
            "libraryId": self.cos_library,
            "mode": "local",
            "folder": "cos_pack",
            "storageId": "sources",
            "directory": "SynthCoser/Pack1",
            "authorIds": ["au-illegal"],
        })
        self.assertTrue(rejected["isError"])
        self.assertEqual("INVALID_INPUT", rejected["structuredContent"]["error"])

        # folder→paths 展开入 COS 库
        ingested = self.result(client, "asset.ingest", {
            "libraryId": self.cos_library,
            "mode": "local",
            "folder": "cos_pack",
            "storageId": "sources",
            "directory": "SynthCoser/Pack1",
            "move": False,
        })
        self.assertEqual("applied", ingested["status"])
        self.assertEqual(2, ingested["ingested"])
        self.assertTrue((self.cos_media / "SynthCoser" / "Pack1" / "01.png").is_file())

        # §19 asset.query cosOnly=true 命中 COS 资产
        cos_assets = self.result(client, "asset.query", {
            "libraryId": self.cos_library,
            "cosOnly": True,
            "limit": 20,
        })
        self.assertGreaterEqual(len(cos_assets["items"]), 2)

        # 扫描 COS 库派生 COS 作者并验证 author.query 不误调 /sources
        self.result(client, "library.manage", {"action": "scan", "libraryId": self.cos_library})
        cos_author = None
        for _ in range(50):
            found = self.result(client, "author.query", {"type": "cos", "q": "SynthCoser"})
            if found["items"]:
                cos_author = found["items"][0]
                break
            time.sleep(0.1)
        self.assertIsNotNone(cos_author, "COS 扫描后应派生 SynthCoser 作者")
        detail = self.result(client, "author.query", {"authorId": cos_author["id"], "includeSources": True})
        self.assertEqual("cos", detail["type"])
        self.assertIsNone(detail["sources"])
        self.assertIn("xProfile", detail["sourcesSkippedReason"])

    def test_section21_author_avatar_offline_cache_roundtrip_and_optimistic_lock(self):
        client, _ = self.client()
        created = self.result(client, "author.upsert", {
            "action": "create",
            "displayName": "头像测试作者",
        })
        author_id = created["author"]["id"]

        # 先通过 author.upsert(action="profile") 写入 avatarUrl 与简介
        avatar_url = "https://example.invalid/synth-avatar.png"
        updated = self.result(client, "author.upsert", {
            "action": "profile",
            "authorId": author_id,
            "profile": {"biography": "合成简介", "avatarUrl": avatar_url},
        })
        self.assertEqual("applied", updated["status"])
        rev = updated["profile"]["revision"]

        # dryRun 乐观锁校验
        dry = self.result(client, "author.avatar.update", {
            "authorId": author_id,
            "avatarDataBase64": PNG_B64,
            "expectedAvatarUrl": avatar_url,
            "expectedRevision": rev,
            "dryRun": True,
        })
        self.assertEqual("dry_run", dry["status"])
        self.assertEqual("image/png", dry["detectedContentType"])

        # PUT -> GET 离线头像缓存往返（verifyReadback=True）
        applied = self.result(client, "author.avatar.update", {
            "authorId": author_id,
            "avatarDataBase64": PNG_B64,
            "expectedAvatarUrl": avatar_url,
            "expectedRevision": rev,
            "verifyReadback": True,
        })
        self.assertEqual("applied", applied["status"])
        self.assertTrue(applied["readback"]["ok"])
        self.assertEqual("image/png", applied["readback"]["contentType"])
        self.assertEqual(len(PNG), applied["readback"]["sizeBytes"])
        self.assertNotIn(PNG_B64, json.dumps(applied, ensure_ascii=False))

        # 直接 HTTP GET /profile/avatar 验证字节完全一致
        encoded_author = parse.quote(author_id, safe="")
        status, ctype, raw_bytes = self.http_bytes(
            f"/api/v1/authors/{encoded_author}/profile/avatar", self.admin
        )
        self.assertEqual(200, status)
        self.assertTrue(ctype.startswith("image/png"))
        self.assertEqual(PNG, raw_bytes)

        # 乐观锁冲突：错误 expectedRevision / 错误 expectedAvatarUrl 均返回 409 CONFLICT
        stale_rev = client.call("author.avatar.update", {
            "authorId": author_id,
            "avatarDataBase64": PNG_B64,
            "expectedRevision": rev + 99,
        })
        self.assertTrue(stale_rev["isError"])
        self.assertEqual(409, stale_rev["structuredContent"]["status"])

        wrong_url = client.call("author.avatar.update", {
            "authorId": author_id,
            "avatarDataBase64": PNG_B64,
            "expectedAvatarUrl": "https://example.invalid/other.png",
        })
        self.assertTrue(wrong_url["isError"])
        self.assertEqual(409, wrong_url["structuredContent"]["status"])

    def test_server_scope_and_local_readonly_reject_writes(self):
        client, _ = self.client(scopes=["read"])
        denied = client.call("library.manage", {"action": "scan", "libraryId": self.library})
        self.assertTrue(denied["isError"])
        self.assertEqual(403, denied["structuredContent"]["status"])
        client, _ = self.client(readonly=True)
        self.assertTrue(client.call("library.manage", {"action": "scan", "libraryId": self.library})["isError"])
        client, _ = self.client(permissions="read")
        self.assertTrue(client.call("library.manage", {"action": "scan", "libraryId": self.library})["isError"])

    def test_batch_organize_sequence_gaps_and_trash_confirm_guard(self):
        client, _ = self.client()
        uploaded = self.result(client, "asset.ingest", {
            "libraryId": self.library,
            "mode": "upload",
            "path": str(self.source),
            "fileName": "原名.png",
            "operationId": str(uuid.uuid4()),
        })
        asset_id = uploaded["asset"]["id"]

        gaps = self.result(client, "asset.sequence_gaps", {"libraryId": self.library})
        self.assertIn("next", gaps)

        # dryRun + 一步改名
        dry_org = self.result(client, "asset.organize", {
            "dryRun": True,
            "assetId": asset_id,
            "newName": "精确  名称 1.png",
        })
        self.assertEqual("dry_run", dry_org["status"])
        self.assertTrue((self.media / "原名.png").is_file())

        renamed = self.result(client, "asset.organize", {
            "assetId": asset_id,
            "newName": "精确  名称 1.png",
        })
        self.assertEqual("applied", renamed["status"])
        self.assertEqual(PNG, (self.media / "精确  名称 1.png").read_bytes())
        self.assertFalse((self.media / "原名.png").exists())

        # 非法路径穿越改名被拒
        bad_org = client.call("asset.organize", {"assetId": asset_id, "newName": "../逃逸.png"})
        self.assertTrue(bad_org["isError"])

        # 高危移回收站未传 confirm=true 返回 CONFIRM_REQUIRED 且不删文件
        unconfirmed = client.call("asset.trash", {"action": "trash", "assetId": asset_id})
        self.assertTrue(unconfirmed["isError"])
        self.assertEqual("CONFIRM_REQUIRED", unconfirmed["structuredContent"]["error"])
        self.assertTrue((self.media / "精确  名称 1.png").is_file())

        # 确认后移入回收站并可恢复
        trashed = self.result(client, "asset.trash", {"action": "trash", "assetId": asset_id, "confirm": True})
        self.assertEqual("applied", trashed["status"])
        self.assertFalse((self.media / "精确  名称 1.png").exists())
        trash_list = self.result(client, "asset.trash", {"action": "list"})
        entry = next(item for item in trash_list["items"] if item.get("fileName") == "精确  名称 1.png")
        restored = self.result(client, "asset.trash", {"action": "restore", "trashId": entry["id"]})
        self.assertEqual("applied", restored["status"])
        self.assertTrue((self.media / "精确  名称 1.png").is_file())

    def test_recipe_gate_and_resume_on_real_go(self):
        _, env = self.client()
        state = self.root / "recipe"
        inputs = {
            "libraryId": self.library,
            "mode": "upload",
            "path": str(self.source),
            "fileName": "配方 1.png",
        }
        with self.assertRaises(recipes.RecipeError) as gate:
            recipes.run_recipe("media.ingest", inputs, env=env, state_dir=state)
        self.assertEqual("RECIPE_CONFIRMATION_REQUIRED", gate.exception.code)
        self.assertFalse((self.media / "配方 1.png").exists())
        recipes.run_recipe("media.ingest", inputs, env=env, state_dir=state, confirm=True, resume=True)
        self.assertEqual(PNG, (self.media / "配方 1.png").read_bytes())


if __name__ == "__main__":
    unittest.main()
