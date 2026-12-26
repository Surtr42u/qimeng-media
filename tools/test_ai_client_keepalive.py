"""Unit tests for ApiClient's pure-stdlib Keep-Alive HTTP/HTTPS connection pool."""
from __future__ import annotations

import hashlib
import http.client
import http.server
import io
import json
import select
import socket
import ssl
import tempfile
import threading
import time
import unittest
from pathlib import Path
from unittest import mock
from urllib import parse

from ai_maintenance import client as http_client

SYNTHETIC_TOKEN = "-".join(("synth", "pool", "token"))


class _CountingHTTPServer(http.server.ThreadingHTTPServer):
    allow_reuse_address = True
    daemon_threads = True

    def __init__(self, server_address, handler_cls):
        self.accepted_connections = 0
        self.count_lock = threading.Lock()
        super().__init__(server_address, handler_cls)

    def get_request(self):
        sock, addr = super().get_request()
        with self.count_lock:
            self.accepted_connections += 1
        return sock, addr


def _make_keepalive_handler(*, delay: float = 0.0, redirect_base: str = ""):
    state = {"ports": [], "requests": [], "lock": threading.Lock()}

    class _Handler(http.server.BaseHTTPRequestHandler):
        protocol_version = "HTTP/1.1"

        def _dispatch(self, method: str):
            length = int(self.headers.get("Content-Length") or 0)
            body = self.rfile.read(length) if length > 0 else b""
            parsed = parse.urlsplit(self.path)
            with state["lock"]:
                state["ports"].append(self.client_address[1])
                state["requests"].append((method, parsed.path, self.headers.get("Authorization"), body))
            if delay > 0:
                time.sleep(delay)

            if parsed.path.startswith("/api/v1/redirect/"):
                code = int(parsed.path.rsplit("/", 1)[1])
                payload = json.dumps({"echo": SYNTHETIC_TOKEN}).encode("utf-8")
                self.send_response(code)
                self.send_header("Location", f"{redirect_base}/api/v1/leaked")
                self.send_header("Content-Type", "application/json")
                self.send_header("Content-Length", str(len(payload)))
                self.end_headers()
                self.wfile.write(payload)
                return

            if parsed.path == "/api/v1/no-content":
                self.send_response(204)
                self.send_header("Content-Length", "0")
                self.end_headers()
                return

            if parsed.path == "/api/v1/invalid-json":
                payload = b"{not-json"
                self.send_response(200)
                self.send_header("Content-Type", "application/json")
                self.send_header("Content-Length", str(len(payload)))
                self.end_headers()
                self.wfile.write(payload)
                return

            if parsed.path == "/api/v1/slow":
                self.close_connection = True
                time.sleep(0.25)
                payload = b'{"ok":true}'
                try:
                    self.send_response(200)
                    self.send_header("Content-Type", "application/json")
                    self.send_header("Content-Length", str(len(payload)))
                    self.end_headers()
                    self.wfile.write(payload)
                except (BrokenPipeError, ConnectionResetError, ConnectionAbortedError):
                    pass
                return

            if parsed.path == "/api/v1/binary":
                payload = b"synthetic-binary-payload-" * 1024
                self.send_response(200)
                self.send_header("Content-Type", "application/octet-stream")
                self.send_header("Content-Length", str(len(payload)))
                self.end_headers()
                self.wfile.write(payload)
                return

            if parsed.path == "/api/v1/error400":
                payload = json.dumps({"code": "BAD", "token": SYNTHETIC_TOKEN}).encode("utf-8")
                self.send_response(400)
                self.send_header("Content-Type", "application/json")
                self.send_header("Content-Length", str(len(payload)))
                self.end_headers()
                self.wfile.write(payload)
                return

            if parsed.path == "/api/v1/conn-close":
                payload = b'{"closed":true}'
                self.send_response(200)
                self.send_header("Content-Type", "application/json")
                self.send_header("Connection", "close")
                self.send_header("Content-Length", str(len(payload)))
                self.end_headers()
                self.wfile.write(payload)
                return

            if parsed.path == "/api/v1/upload":
                payload = json.dumps({"size": len(body), "sha256": hashlib.sha256(body).hexdigest()}).encode("utf-8")
                try:
                    self.send_response(200)
                    self.send_header("Content-Type", "application/json")
                    self.send_header("Content-Length", str(len(payload)))
                    self.end_headers()
                    self.wfile.write(payload)
                except (BrokenPipeError, ConnectionResetError, ConnectionAbortedError):
                    pass
                return

            if parsed.path == "/api/v1/multipart":
                ctype = self.headers.get("Content-Type") or ""
                payload = json.dumps({"contentType": ctype, "size": len(body)}).encode("utf-8")
                self.send_response(200)
                self.send_header("Content-Type", "application/json")
                self.send_header("Content-Length", str(len(payload)))
                self.end_headers()
                self.wfile.write(payload)
                return

            payload = json.dumps({"method": method, "path": parsed.path, "size": len(body)}).encode("utf-8")
            self.send_response(200)
            self.send_header("Content-Type", "application/json")
            self.send_header("Content-Length", str(len(payload)))
            self.end_headers()
            self.wfile.write(payload)

        def do_GET(self):
            self._dispatch("GET")

        def do_POST(self):
            self._dispatch("POST")

        def do_PUT(self):
            self._dispatch("PUT")

        def do_PATCH(self):
            self._dispatch("PATCH")

        def do_DELETE(self):
            self._dispatch("DELETE")

        def log_message(self, *_args):
            pass

    return _Handler, state


def _start_server(handler_cls):
    server = _CountingHTTPServer(("127.0.0.1", 0), handler_cls)
    thread = threading.Thread(target=server.serve_forever, daemon=True)
    thread.start()
    return server, f"http://127.0.0.1:{server.server_address[1]}"


class KeepAlivePoolTests(unittest.TestCase):
    def test_sequential_requests_all_methods_reuse_single_tcp_connection(self):
        handler, state = _make_keepalive_handler()
        server, base = _start_server(handler)
        pool = http_client._ConnectionPool(max_idle_per_key=4, idle_ttl_seconds=30.0)
        try:
            with http_client.ApiClient(base, SYNTHETIC_TOKEN, pool=pool) as api:
                self.assertEqual("GET", api.get("/api/v1/healthz")["method"])
                self.assertEqual("POST", api.post("/api/v1/items", json_body={"a": 1})["method"])
                self.assertEqual("PUT", api.put("/api/v1/items/1", json_body={"a": 2})["method"])
                self.assertEqual("PATCH", api.patch("/api/v1/items/1", json_body={"a": 3})["method"])
                self.assertEqual("DELETE", api.delete("/api/v1/items/1")["method"])
                self.assertIsNone(api.get("/api/v1/no-content"))

                mp_body = b"--b\r\nContent-Disposition: form-data; name=\"file\"; filename=\"a.jpg\"\r\n\r\nDATA\r\n--b--\r\n"
                mp_res = api.post("/api/v1/multipart", data=mp_body, content_type="multipart/form-data; boundary=b")
                self.assertEqual(len(mp_body), mp_res["size"])
                self.assertIn("multipart/form-data", mp_res["contentType"])

                upload_bytes = b"stream-upload-bytes-" * 100
                up_res = api.upload(
                    "/api/v1/upload",
                    io.BytesIO(upload_bytes),
                    length=len(upload_bytes),
                    query={"libraryId": "lib-1", "filename": "x.bin"},
                )
                self.assertEqual(len(upload_bytes), up_res["size"])
                self.assertEqual(hashlib.sha256(upload_bytes).hexdigest(), up_res["sha256"])

                expected_bin = b"synthetic-binary-payload-" * 1024
                meta = api.get_binary_meta("/api/v1/binary")
                self.assertEqual(len(expected_bin), meta["sizeBytes"])
                self.assertEqual(hashlib.sha256(expected_bin).hexdigest(), meta["sha256"])

                with tempfile.TemporaryDirectory() as tmp:
                    target = Path(tmp) / "out.bin"
                    size, digest = api.download("/api/v1/binary", target, max_bytes=len(expected_bin) + 10)
                    self.assertEqual(len(expected_bin), size)
                    self.assertEqual(hashlib.sha256(expected_bin).hexdigest(), digest)
                    self.assertEqual(expected_bin, target.read_bytes())

                # 400 drained cleanly also keeps connection alive
                with self.assertRaises(http_client.HTTPStatusError) as caught:
                    api.get("/api/v1/error400")
                self.assertEqual(400, caught.exception.status)
                self.assertEqual("<redacted>", caught.exception.body["token"])

                self.assertEqual("GET", api.get("/api/v1/after-error")["method"])
                self.assertEqual(1, pool.idle_count(api._pool_key))
            self.assertEqual(0, pool.idle_count())
            self.assertEqual(1, server.accepted_connections)
            self.assertEqual(1, len(set(state["ports"])), f"expected 1 client port, got {state['ports']}")
        finally:
            server.shutdown()
            server.server_close()

    def test_sequential_apiclient_instances_reuse_default_shared_pool(self):
        handler, state = _make_keepalive_handler()
        server, base = _start_server(handler)
        key = http_client._pool_key_for_base(base)
        try:
            for i in range(5):
                api = http_client.ApiClient(base, SYNTHETIC_TOKEN)
                self.assertEqual(f"/api/v1/ping/{i}", api.get(f"/api/v1/ping/{i}")["path"])
            self.assertEqual(1, server.accepted_connections)
            self.assertEqual(1, len(set(state["ports"])))
            self.assertEqual(1, http_client._DEFAULT_POOL.idle_count(key))
            api.close()
            self.assertEqual(0, http_client._DEFAULT_POOL.idle_count(key))
        finally:
            http_client._DEFAULT_POOL.close_key(key)
            server.shutdown()
            server.server_close()

    def test_concurrent_requests_reuse_pooled_connections(self):
        handler, state = _make_keepalive_handler(delay=0.01)
        server, base = _start_server(handler)
        pool = http_client._ConnectionPool(max_idle_per_key=4, idle_ttl_seconds=30.0)
        errors_seen = []
        try:
            with http_client.ApiClient(base, SYNTHETIC_TOKEN, pool=pool) as api:
                def worker(idx: int):
                    try:
                        for step in range(6):
                            res = api.get(f"/api/v1/w/{idx}/{step}")
                            if res["path"] != f"/api/v1/w/{idx}/{step}":
                                raise AssertionError(f"mismatch: {res}")
                    except Exception as exc:  # noqa: BLE001
                        errors_seen.append(exc)

                threads = [threading.Thread(target=worker, args=(i,)) for i in range(4)]
                for t in threads:
                    t.start()
                for t in threads:
                    t.join(timeout=10)

                self.assertEqual([], errors_seen)
                self.assertEqual(24, len(state["requests"]))
                self.assertLessEqual(server.accepted_connections, 4)
                self.assertLess(len(set(state["ports"])), 24)
                self.assertLessEqual(pool.idle_count(api._pool_key), 4)
        finally:
            server.shutdown()
            server.server_close()

    def test_connection_close_header_discards_socket(self):
        handler, _state = _make_keepalive_handler()
        server, base = _start_server(handler)
        pool = http_client._ConnectionPool(max_idle_per_key=4, idle_ttl_seconds=30.0)
        try:
            with http_client.ApiClient(base, SYNTHETIC_TOKEN, pool=pool) as api:
                api.get("/api/v1/conn-close")
                self.assertEqual(0, pool.idle_count(api._pool_key))
                api.get("/api/v1/conn-close")
                self.assertEqual(2, server.accepted_connections)
        finally:
            server.shutdown()
            server.server_close()

    def test_stale_keepalive_recovery_for_get_and_no_blind_retry_for_post(self):
        listener = socket.socket(socket.AF_INET, socket.SOCK_STREAM)
        listener.bind(("127.0.0.1", 0))
        listener.listen(8)
        port = listener.getsockname()[1]
        base = f"http://127.0.0.1:{port}"
        log = {"accepts": 0, "post_attempts": 0}
        mode = {"step": "close_after_first"}

        def _read_http_req(conn: socket.socket) -> bytes:
            data = b""
            while b"\r\n\r\n" not in data:
                chunk = conn.recv(4096)
                if not chunk:
                    return data
                data += chunk
            head, rest = data.split(b"\r\n\r\n", 1)
            cl = 0
            for line in head.split(b"\r\n")[1:]:
                if line.lower().startswith(b"content-length:"):
                    cl = int(line.split(b":", 1)[1].strip())
            while len(rest) < cl:
                chunk = conn.recv(4096)
                if not chunk:
                    break
                rest += chunk
            return head + b"\r\n\r\n" + rest

        def serve():
            while True:
                try:
                    conn, _addr = listener.accept()
                except OSError:
                    break
                log["accepts"] += 1
                try:
                    if mode["step"] == "close_after_first":
                        req1 = _read_http_req(conn)
                        if req1:
                            body = b'{"n":1}'
                            conn.sendall(
                                b"HTTP/1.1 200 OK\r\nContent-Type: application/json\r\n"
                                + f"Content-Length: {len(body)}\r\n\r\n".encode()
                                + body
                            )
                        conn.close()
                        mode["step"] = "ok_second"
                    elif mode["step"] == "ok_second":
                        req = _read_http_req(conn)
                        if req.startswith(b"POST "):
                            log["post_attempts"] += 1
                        body = b'{"n":2}'
                        conn.sendall(
                            b"HTTP/1.1 200 OK\r\nContent-Type: application/json\r\n"
                            + f"Content-Length: {len(body)}\r\n\r\n".encode()
                            + body
                        )
                        # Keep open for subsequent POST drop test
                        req2 = _read_http_req(conn)
                        if req2.startswith(b"POST "):
                            log["post_attempts"] += 1
                        # Drop without replying to simulate mid-flight reset after POST bytes written
                        conn.close()
                except OSError:
                    conn.close()

        thread = threading.Thread(target=serve, daemon=True)
        thread.start()
        pool = http_client._ConnectionPool(max_idle_per_key=2, idle_ttl_seconds=30.0)
        try:
            with http_client.ApiClient(base, SYNTHETIC_TOKEN, pool=pool) as api:
                # 1) Prime pool, server closes socket #1 immediately after replying.
                self.assertEqual({"n": 1}, api.get("/api/v1/one"))
                deadline = time.monotonic() + 1.0
                while time.monotonic() < deadline:
                    with pool._lock:
                        sock = pool._idle[api._pool_key][0][0].sock
                    readable, _, _ = select.select([sock], [], [], 0.02)
                    if readable:
                        break

                # 2) Bypass pre-write select to prove mid-flight GET retry works once on RemoteDisconnected.
                with mock.patch.object(http_client, "_socket_looks_closed", return_value=False):
                    self.assertEqual({"n": 2}, api.get("/api/v1/two"))
                self.assertEqual(2, log["accepts"])

                # 3) On reused socket #2, server reads POST and drops without response: MUST NOT retry!
                with mock.patch.object(http_client, "_socket_looks_closed", return_value=False):
                    with self.assertRaises(http_client.NetworkError) as caught:
                        api.post("/api/v1/mutate", json_body={"x": 1})
                self.assertEqual("network_error", caught.exception.kind)
                self.assertEqual(1, log["post_attempts"])
                self.assertEqual(2, log["accepts"])
                self.assertEqual(0, pool.idle_count(api._pool_key))
        finally:
            listener.close()
            thread.join(timeout=2)

    def test_post_discards_preclosed_socket_before_writing_bytes(self):
        listener = socket.socket(socket.AF_INET, socket.SOCK_STREAM)
        listener.bind(("127.0.0.1", 0))
        listener.listen(4)
        port = listener.getsockname()[1]
        base = f"http://127.0.0.1:{port}"
        post_count = {"n": 0}

        def _read_http_req(conn: socket.socket) -> bytes:
            data = b""
            while b"\r\n\r\n" not in data:
                chunk = conn.recv(4096)
                if not chunk:
                    return data
                data += chunk
            head, rest = data.split(b"\r\n\r\n", 1)
            cl = 0
            for line in head.split(b"\r\n")[1:]:
                if line.lower().startswith(b"content-length:"):
                    cl = int(line.split(b":", 1)[1].strip())
            while len(rest) < cl:
                chunk = conn.recv(4096)
                if not chunk:
                    break
                rest += chunk
            return head + b"\r\n\r\n" + rest

        def serve():
            # Connection 1: serve GET then close immediately
            c1, _ = listener.accept()
            _read_http_req(c1)
            body1 = b'{"ok":1}'
            c1.sendall(
                b"HTTP/1.1 200 OK\r\nContent-Type: application/json\r\n"
                + f"Content-Length: {len(body1)}\r\n\r\n".encode()
                + body1
            )
            c1.close()
            # Connection 2: receive full POST request and reply 200
            c2, _ = listener.accept()
            req = _read_http_req(c2)
            if req.startswith(b"POST "):
                post_count["n"] += 1
            body2 = b'{"ok":2}'
            c2.sendall(
                b"HTTP/1.1 200 OK\r\nContent-Type: application/json\r\n"
                + f"Content-Length: {len(body2)}\r\n\r\n".encode()
                + body2
            )
            c2.close()

        thread = threading.Thread(target=serve, daemon=True)
        thread.start()
        pool = http_client._ConnectionPool(max_idle_per_key=2, idle_ttl_seconds=30.0)
        try:
            with http_client.ApiClient(base, SYNTHETIC_TOKEN, pool=pool) as api:
                self.assertEqual({"ok": 1}, api.get("/api/v1/prime"))
                deadline = time.monotonic() + 1.0
                while time.monotonic() < deadline:
                    with pool._lock:
                        sock = pool._idle[api._pool_key][0][0].sock
                    readable, _, _ = select.select([sock], [], [], 0.02)
                    if readable:
                        break
                self.assertEqual({"ok": 2}, api.post("/api/v1/create", json_body={"a": 1}))
                self.assertEqual(1, post_count["n"])
        finally:
            listener.close()
            thread.join(timeout=2)

    def test_redirects_are_not_followed_and_token_redacted(self):
        evil_handler, evil_state = _make_keepalive_handler()
        evil_server, evil_base = _start_server(evil_handler)
        handler, _state = _make_keepalive_handler(redirect_base=evil_base)
        server, base = _start_server(handler)
        pool = http_client._ConnectionPool(max_idle_per_key=2, idle_ttl_seconds=30.0)
        try:
            with http_client.ApiClient(base, SYNTHETIC_TOKEN, pool=pool) as api:
                for code in (301, 302, 307, 308):
                    with self.assertRaises(http_client.HTTPStatusError) as caught:
                        api.get(f"/api/v1/redirect/{code}")
                    self.assertEqual(code, caught.exception.status)
                    self.assertEqual("<redacted>", caught.exception.body["echo"])
                    self.assertNotIn(SYNTHETIC_TOKEN, json.dumps(caught.exception.body))
                    self.assertEqual(0, pool.idle_count(api._pool_key))
            self.assertEqual([], evil_state["requests"])
        finally:
            server.shutdown()
            server.server_close()
            evil_server.shutdown()
            evil_server.server_close()

    def test_custom_opener_injection_bypasses_pool(self):
        seen = []

        class _FakeResp:
            status = 200
            headers = {"Content-Type": "application/json"}

            def __init__(self, raw: bytes):
                self._buf = io.BytesIO(raw)

            def read(self, n=-1):
                return self._buf.read(n)

            def __enter__(self):
                return self

            def __exit__(self, *_args):
                return False

        class _CustomOpener:
            def open(self, req, timeout=None):
                seen.append((req.get_method(), req.full_url, timeout))
                if req.full_url.endswith("/api/v1/binary"):
                    return _FakeResp(b"abc123")
                return _FakeResp(b'{"via":"opener"}')

        pool = http_client._ConnectionPool(max_idle_per_key=2, idle_ttl_seconds=30.0)
        with mock.patch.object(http.client, "HTTPConnection", side_effect=AssertionError("pool must not be used")):
            api = http_client.ApiClient("http://127.0.0.1:18080", SYNTHETIC_TOKEN, timeout=7.0, opener=_CustomOpener(), pool=pool)
            self.assertEqual({"via": "opener"}, api.get("/api/v1/a"))
            self.assertEqual({"via": "opener"}, api.post("/api/v1/b", json_body={"x": 1}))
            self.assertEqual({"via": "opener"}, api.put("/api/v1/c", json_body={"x": 2}))
            self.assertEqual({"via": "opener"}, api.patch("/api/v1/d", json_body={"x": 3}))
            self.assertEqual({"via": "opener"}, api.delete("/api/v1/e"))
            self.assertEqual({"via": "opener"}, api.upload("/api/v1/f", io.BytesIO(b"hi"), length=2, query={}))
            meta = api.get_binary_meta("/api/v1/binary")
            self.assertEqual(6, meta["sizeBytes"])
            with tempfile.TemporaryDirectory() as tmp:
                dst = Path(tmp) / "f.bin"
                size, _sha = api.download("/api/v1/binary", dst, max_bytes=100)
                self.assertEqual(6, size)
                self.assertEqual(b"abc123", dst.read_bytes())
        self.assertEqual(8, len(seen))
        self.assertEqual(0, pool.idle_count())
        self.assertTrue(all(t == 7.0 for _m, _u, t in seen))

    def test_error_types_timeout_and_response_limits(self):
        handler, _state = _make_keepalive_handler()
        server, base = _start_server(handler)
        pool = http_client._ConnectionPool(max_idle_per_key=2, idle_ttl_seconds=30.0)
        try:
            with http_client.ApiClient(base, SYNTHETIC_TOKEN, timeout=5.0, pool=pool) as api:
                with self.assertRaises(http_client.ResponseError) as caught:
                    api.get("/api/v1/invalid-json")
                self.assertEqual("invalid_json_response", caught.exception.kind)

                with tempfile.TemporaryDirectory() as tmp:
                    dst = Path(tmp) / "too-big.bin"
                    with self.assertRaises(http_client.ResponseError) as caught:
                        api.download("/api/v1/binary", dst, max_bytes=16)
                    self.assertEqual("response_too_large", caught.exception.kind)
                    self.assertFalse(dst.exists())
                # Truncated stream must discard connection cleanly
                self.assertEqual(0, pool.idle_count(api._pool_key))

                # Prime keep-alive socket with long default timeout, then enforce short per-call timeout
                api.get("/api/v1/prime")
                with self.assertRaises(http_client.NetworkError) as caught:
                    api.post("/api/v1/slow", json_body={}, timeout=0.05)
                self.assertEqual("timeout", caught.exception.kind)
                self.assertEqual(0, pool.idle_count(api._pool_key))
        finally:
            server.shutdown()
            server.server_close()

    def test_pool_bounds_max_idle_max_keys_and_ttl(self):
        class _FakeConn:
            def __init__(self):
                self.sock = object()
                self.closed = False

            def close(self):
                self.closed = True
                self.sock = None

        pool = http_client._ConnectionPool(max_idle_per_key=2, idle_ttl_seconds=0.05, max_keys=2)
        c1, c2, c3 = _FakeConn(), _FakeConn(), _FakeConn()
        k1 = ("http", "127.0.0.1", 1001)
        k2 = ("http", "127.0.0.1", 1002)
        k3 = ("http", "127.0.0.1", 1003)

        pool.release(k1, c1)
        pool.release(k1, c2)
        pool.release(k1, c3)
        self.assertEqual(2, pool.idle_count(k1))
        self.assertTrue(c1.closed)
        self.assertFalse(c2.closed or c3.closed)

        c4, c5 = _FakeConn(), _FakeConn()
        pool.release(k2, c4)
        pool.release(k3, c5)
        self.assertEqual(0, pool.idle_count(k1))
        self.assertTrue(c2.closed and c3.closed)
        self.assertEqual(2, pool.idle_count())

        time.sleep(0.08)
        self.assertEqual(0, pool.idle_count())
        self.assertTrue(c4.closed and c5.closed)

    def test_https_uses_default_verified_ssl_context_and_http_skips_ssl(self):
        pool = http_client._ConnectionPool()
        captured = {}

        class _FakeHTTPS:
            def __init__(self, host, port, timeout=None, context=None):
                captured["host"] = host
                captured["port"] = port
                captured["timeout"] = timeout
                captured["context"] = context

        with mock.patch.object(ssl, "create_default_context", wraps=ssl.create_default_context) as ssl_mock:
            conn = pool._new_connection(("http", "127.0.0.1", 8420), timeout=3.0)
            self.assertIsInstance(conn, http.client.HTTPConnection)
            self.assertEqual(0, ssl_mock.call_count)

            with mock.patch.object(http.client, "HTTPSConnection", _FakeHTTPS):
                pool._new_connection(("https", "example.invalid", 443), timeout=9.0)
            self.assertEqual(1, ssl_mock.call_count)
            ctx = captured["context"]
            self.assertIsInstance(ctx, ssl.SSLContext)
            self.assertEqual(ssl.CERT_REQUIRED, ctx.verify_mode)
            self.assertTrue(ctx.check_hostname)

    def test_upload_stream_shorter_than_content_length_fails_fast_and_discards_conn(self):
        handler, _state = _make_keepalive_handler()
        server, base = _start_server(handler)
        pool = http_client._ConnectionPool(max_idle_per_key=2, idle_ttl_seconds=30.0)
        try:
            with http_client.ApiClient(base, SYNTHETIC_TOKEN, timeout=5.0, pool=pool) as api:
                started = time.monotonic()
                with self.assertRaises(http_client.NetworkError) as caught:
                    api.upload(
                        "/api/v1/upload",
                        io.BytesIO(b"abc"),
                        length=10,
                        query={"libraryId": "lib-1", "filename": "short.bin"},
                    )
                elapsed = time.monotonic() - started
                self.assertEqual("network_error", caught.exception.kind)
                self.assertLess(elapsed, 2.0)
                self.assertEqual(0, pool.idle_count(api._pool_key))
                self.assertEqual("/api/v1/after", api.get("/api/v1/after")["path"])
        finally:
            server.shutdown()
            server.server_close()

    def test_upload_stream_longer_than_content_length_never_desyncs_pool(self):
        handler, state = _make_keepalive_handler()
        server, base = _start_server(handler)
        pool = http_client._ConnectionPool(max_idle_per_key=2, idle_ttl_seconds=30.0)
        try:
            with http_client.ApiClient(base, SYNTHETIC_TOKEN, timeout=5.0, pool=pool) as api:
                self.assertEqual("/api/v1/prime", api.get("/api/v1/prime")["path"])
                with self.assertRaises(http_client.NetworkError) as caught:
                    api.upload(
                        "/api/v1/upload",
                        io.BytesIO(b"0123456789EXTRA"),
                        length=10,
                        query={"libraryId": "lib-1", "filename": "long.bin"},
                    )
                self.assertEqual("network_error", caught.exception.kind)
                self.assertEqual(0, pool.idle_count(api._pool_key))
                # Ensure a custom stream ignoring read(n) is also rejected before sending extra bytes.
                class _GreedyStream:
                    def __init__(self):
                        self.done = False

                    def read(self, _n=-1):
                        if self.done:
                            return b""
                        self.done = True
                        return b"0123456789EXTRA"

                with self.assertRaises(http_client.NetworkError) as caught2:
                    api.upload(
                        "/api/v1/upload",
                        _GreedyStream(),
                        length=10,
                        query={"libraryId": "lib-1", "filename": "greedy.bin"},
                    )
                self.assertEqual("network_error", caught2.exception.kind)
                self.assertEqual(0, pool.idle_count(api._pool_key))
                # Subsequent request must succeed cleanly without frame desync.
                self.assertEqual("/api/v1/after", api.get("/api/v1/after")["path"])
                # Verify no EXTRA bytes ever reached the server.
                for _m, path, _a, body in state["requests"]:
                    if path == "/api/v1/upload":
                        self.assertNotIn(b"EXTRA", body)
        finally:
            server.shutdown()
            server.server_close()

    def test_upload_stream_requires_valid_non_negative_content_length(self):
        pool = http_client._ConnectionPool(max_idle_per_key=1, idle_ttl_seconds=30.0)
        fake_conn = mock.Mock()
        fake_conn.sock = None
        for bad_headers in ({}, {"Content-Length": "-1"}, {"Content-Length": "abc"}):
            with self.assertRaises(ValueError):
                http_client._send_on_connection(
                    fake_conn,
                    method="POST",
                    target="/api/v1/upload",
                    headers=bad_headers,
                    body=io.BytesIO(b"x"),
                    timeout=1.0,
                )
        fake_conn.putrequest.assert_not_called()
        self.assertEqual(0, pool.idle_count())

    def test_https_stale_tls_errors_retry_get_once_and_never_retry_post(self):
        for exc_cls in (ssl.SSLEOFError, ssl.SSLZeroReturnError):
            with self.subTest(exc_cls=exc_cls.__name__):
                # 1) GET on reused TLS socket retries exactly once with force_fresh=True
                conn1, conn2 = mock.Mock(), mock.Mock()
                fake_resp = mock.Mock(status=200)
                discarded = []
                checkouts = []

                def _checkout(_key, *, timeout, force_fresh=False):
                    checkouts.append(force_fresh)
                    return (conn1, True) if len(checkouts) == 1 else (conn2, False)

                pool = mock.Mock()
                pool.checkout.side_effect = _checkout
                pool.discard.side_effect = discarded.append

                with mock.patch.object(
                    http_client,
                    "_send_on_connection",
                    side_effect=[exc_cls("stale tls"), fake_resp],
                ) as send_mock:
                    out_conn, out_resp = http_client._open_pooled_response(
                        pool,
                        ("https", "example.invalid", 443),
                        method="GET",
                        target="/api/v1/healthz",
                        headers={},
                        body=None,
                        timeout=5.0,
                    )
                self.assertIs(conn2, out_conn)
                self.assertIs(fake_resp, out_resp)
                self.assertEqual([False, True], checkouts)
                self.assertEqual([conn1], discarded)
                self.assertEqual(2, send_mock.call_count)

                # 2) POST on reused TLS socket discards and performs ZERO retries
                conn_post = mock.Mock()
                pool_post = mock.Mock()
                pool_post.checkout.return_value = (conn_post, True)
                with mock.patch.object(
                    http_client,
                    "_send_on_connection",
                    side_effect=exc_cls("stale tls during post"),
                ) as send_post:
                    with self.assertRaises(exc_cls):
                        http_client._open_pooled_response(
                            pool_post,
                            ("https", "example.invalid", 443),
                            method="POST",
                            target="/api/v1/mutate",
                            headers={},
                            body=b"{}",
                            timeout=5.0,
                        )
                self.assertEqual(1, send_post.call_count)
                pool_post.discard.assert_called_once_with(conn_post)

    def test_open_pooled_response_discards_conn_on_base_exception(self):
        conn = mock.Mock()
        pool = mock.Mock()
        pool.checkout.return_value = (conn, True)
        with mock.patch.object(http_client, "_send_on_connection", side_effect=KeyboardInterrupt):
            with self.assertRaises(KeyboardInterrupt):
                http_client._open_pooled_response(
                    pool,
                    ("http", "127.0.0.1", 8420),
                    method="GET",
                    target="/api/v1/healthz",
                    headers={},
                    body=None,
                    timeout=5.0,
                )
        pool.discard.assert_called_once_with(conn)


if __name__ == "__main__":
    unittest.main()
