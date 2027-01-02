"""统一 HTTP 客户端与配置读取（标准库）。

安全约束（rules.json permissions / SECURITY）：
- token 只从 QIMENG_API_TOKEN 环境变量读取，不打印、不落盘、不进日志。
- 禁用环境代理与重定向，避免把 Bearer 带到其他主机。
- 默认通过纯标准库有界线程安全 HTTP/HTTPS Keep-Alive 连接池复用 TCP 连接，
  HTTPS 维持 ssl.create_default_context() 默认证书与主机名校验；
  注入自定义 opener 时 100% 沿用旧路径。
- 陈旧 keep-alive 套接字仅在写入任何字节前丢弃，或仅对幂等 GET/HEAD 重试 1 次；
  非幂等 POST/PUT/PATCH/DELETE 一旦开始发送绝不盲目重试。
- 错误只保留 host:port 目标标签；上游 body 输出前按 token 兜底脱敏。
- 响应有界（默认 2 MiB），超限明确报 response_too_large。

本模块同时供新工具 dispatch 与旧脚本 import_creator_profiles 的兼容入口使用，
保证只有一份请求/脱敏/错误分类实现。
"""
from __future__ import annotations

import atexit
import collections
import hashlib
import http.client
import ipaddress
import json
import os
import select
import socket
import ssl
import stat
import threading
import time
from urllib import error, parse, request

REQUEST_TIMEOUT_SECONDS = 20.0
LENS_TIMEOUT_SECONDS = 150.0
MAX_RESPONSE_BYTES = 2 << 20
TOKEN_MAX_LENGTH = 8192
API_BASE_ENV = "QIMENG_API_BASE"
API_TOKEN_ENV = "QIMENG_API_TOKEN"
RUNTIME_ENDPOINT_FILE_ENV = "QIMENG_RUNTIME_ENDPOINT_FILE"
FALLBACK_PORTS_ENV = "QIMENG_FALLBACK_PORTS"
# 与 server/cmd/qimeng/listen_fallback.go 保持一致：首选 8420 + 跨度 10000 短备选端口池，避开 18421 局域网发现端口。
DEFAULT_LOOPBACK_PORT = 8420
DEFAULT_FALLBACK_PORTS: tuple[int, ...] = (18420, 28420, 38420)
DISCOVERY_UDP_PORT = 18421
INSTANCE_PROBE_TIMEOUT_SECONDS = 2.0
INSTANCE_PROBE_MAX_BYTES = 64 << 10
MAX_INSTANCE_ID_LENGTH = 128
# 与 server/cmd/qimeng/listen_fallback.go runtimeEndpointMaxReadBytes 保持一致。
RUNTIME_ENDPOINT_MAX_BYTES = 16 << 10
# 流式落盘分块大小：不把大响应整块读进内存，也不使用
# 上面的 JSON 2MiB 响应上限；上限由调用方给出的预算单独强制。
STREAM_CHUNK_BYTES = 256 << 10
POOL_MAX_IDLE_PER_KEY = 6
POOL_IDLE_TTL_SECONDS = 60.0
POOL_MAX_KEYS = 16
_IDEMPOTENT_RETRY_METHODS = frozenset({"GET", "HEAD"})
_RETRYABLE_STALE_ERRORS = (
    http.client.RemoteDisconnected,
    http.client.BadStatusLine,
    ConnectionResetError,
    BrokenPipeError,
    ConnectionAbortedError,
    ssl.SSLEOFError,
    ssl.SSLZeroReturnError,
)

LENS_CONTENT_TYPES = {
    ".jpg": "image/jpeg",
    ".jpeg": "image/jpeg",
    ".png": "image/png",
    ".webp": "image/webp",
}


class ConfigError(Exception):
    """环境配置缺失或非法；消息只含变量名，不含值。"""


class OriginError(ValueError):
    """origin 解析失败的固定类别，供各入口映射为自身错误码。"""

    def __init__(self, kind: str):
        super().__init__(kind)
        self.kind = kind


class HTTPStatusError(Exception):
    def __init__(self, status: int, body):
        super().__init__(f"HTTP {status}")
        self.status = status
        self.body = body


class NetworkError(Exception):
    def __init__(self, kind: str):
        super().__init__(kind)
        self.kind = kind


class ResponseError(Exception):
    def __init__(self, kind: str):
        super().__init__(kind)
        self.kind = kind


class NoRedirect(request.HTTPRedirectHandler):
    """拒绝重定向，避免把 Bearer token 带到其他主机。"""

    def redirect_request(self, req, fp, code, msg, headers, newurl):
        return None


def _build_opener(scheme: str):
    """HTTP 目标不创建 HTTPS 上下文；避免无关的证书/SSL 环境影响只读查询。"""
    if scheme == "https":
        return request.build_opener(request.ProxyHandler({}), NoRedirect())
    opener = request.OpenerDirector()
    for handler in (
        request.ProxyHandler({}),
        request.HTTPHandler(),
        NoRedirect(),
        request.HTTPErrorProcessor(),
        request.HTTPDefaultErrorHandler(),
    ):
        opener.add_handler(handler)
    return opener


def parse_origin(value: str) -> tuple[str, str, int | None]:
    """把字符串解析为 (scheme, host, port)；只接受 origin 形态。

    抛 OriginError(kind)，kind 属于固定词表：empty / invalid_url / userinfo /
    path / query / fragment / scheme / host / port。
    """
    if not isinstance(value, str) or not value.strip():
        raise OriginError("empty")
    raw = value.strip()
    try:
        parts = parse.urlsplit(raw)
    except ValueError:
        raise OriginError("invalid_url") from None
    if parts.scheme not in ("http", "https"):
        raise OriginError("scheme")
    if not parts.hostname:
        raise OriginError("host")
    if parts.username is not None or parts.password is not None:
        raise OriginError("userinfo")
    if parts.query:
        raise OriginError("query")
    if parts.fragment:
        raise OriginError("fragment")
    if parts.path not in ("", "/"):
        raise OriginError("path")
    try:
        port = parts.port
    except ValueError:
        raise OriginError("port") from None
    return parts.scheme, parts.hostname, port


def validate_base_url(value: str) -> str:
    """只接受 http(s) origin；http 仅限回环/私有地址。"""
    try:
        scheme, host, _port = parse_origin(value)
    except OriginError as exc:
        messages = {
            "empty": "QIMENG_API_BASE 未设置",
            "invalid_url": "QIMENG_API_BASE 不是合法 URL",
            "scheme": "QIMENG_API_BASE 必须是 http(s) origin，如 http://127.0.0.1:8420",
            "host": "QIMENG_API_BASE 必须是 http(s) origin，如 http://127.0.0.1:8420",
            "userinfo": "QIMENG_API_BASE 不能包含用户名或口令",
            "query": "QIMENG_API_BASE 只能是 origin，不能带子路径、查询或片段",
            "fragment": "QIMENG_API_BASE 只能是 origin，不能带子路径、查询或片段",
            "path": "QIMENG_API_BASE 只能是 origin，不能带子路径、查询或片段",
            "port": "QIMENG_API_BASE 端口非法",
        }
        raise ConfigError(messages.get(exc.kind, "QIMENG_API_BASE 非法")) from None

    host = host.lower()
    if scheme == "http":
        try:
            address = ipaddress.ip_address(host)
            trusted = address.is_loopback or address.is_private
        except ValueError:
            trusted = host == "localhost" or host.endswith(".localhost")
        if not trusted:
            raise ConfigError("http 仅允许回环或私有地址；远程请用 https 或既有隧道")
    parts = parse.urlsplit(value.strip())
    return parse.urlunsplit((parts.scheme, parts.netloc, "", "", "")).rstrip("/")


def target_label(base: str) -> str:
    """返回 host:port；默认端口显式补全，绝不包含凭据。"""
    parts = parse.urlsplit(base)
    host = parts.hostname or ""
    if ":" in host and not host.startswith("["):
        host = f"[{host}]"
    port = parts.port
    if port is None:
        port = 443 if parts.scheme == "https" else 80
    return f"{host}:{port}"


def _is_loopback_host(host: str) -> bool:
    normalized = host.lower()
    if normalized == "localhost":
        return True
    try:
        address = ipaddress.ip_address(normalized)
    except ValueError:
        return False
    # Python 3.13+ 将 ::ffff:127.0.0.1 的 is_loopback 判为 True；端点发现仅接受纯 IPv4/IPv6 回环且不含 zone ID。
    if getattr(address, "ipv4_mapped", None) is not None or getattr(address, "scope_id", None):
        return False
    return address.is_loopback


def _read_regular_bounded_bytes(path: str, max_bytes: int) -> bytes:
    """安全读取普通文件且拒绝符号链接/reparse point，防止路径泄露与 OOM。"""
    if not path or any(ord(ch) < 32 for ch in path):
        raise ConfigError(f"{RUNTIME_ENDPOINT_FILE_ENV} 包含非法控制字符")
    try:
        info = os.lstat(path)
    except OSError:
        raise ConfigError(f"{RUNTIME_ENDPOINT_FILE_ENV} 不存在或无法读取") from None
    reparse = getattr(stat, "FILE_ATTRIBUTE_REPARSE_POINT", 0)
    if stat.S_ISLNK(info.st_mode) or (reparse and getattr(info, "st_file_attributes", 0) & reparse):
        raise ConfigError(f"{RUNTIME_ENDPOINT_FILE_ENV} 不能是符号链接")
    if not stat.S_ISREG(info.st_mode):
        raise ConfigError(f"{RUNTIME_ENDPOINT_FILE_ENV} 必须是普通文件")
    if info.st_size > max_bytes:
        raise ConfigError(f"{RUNTIME_ENDPOINT_FILE_ENV} 超过大小上限")

    flags = os.O_RDONLY | getattr(os, "O_NOFOLLOW", 0) | getattr(os, "O_BINARY", 0)
    try:
        fd = os.open(path, flags)
    except OSError:
        raise ConfigError(f"{RUNTIME_ENDPOINT_FILE_ENV} 不能是符号链接或无法读取") from None
    try:
        fd_info = os.fstat(fd)
        if not stat.S_ISREG(fd_info.st_mode):
            raise ConfigError(f"{RUNTIME_ENDPOINT_FILE_ENV} 必须是普通文件")
        if info.st_ino and fd_info.st_ino and (fd_info.st_dev, fd_info.st_ino) != (info.st_dev, info.st_ino):
            raise ConfigError(f"{RUNTIME_ENDPOINT_FILE_ENV} 在读取期间发生变化")
        if fd_info.st_size > max_bytes:
            raise ConfigError(f"{RUNTIME_ENDPOINT_FILE_ENV} 超过大小上限")
        with os.fdopen(fd, "rb") as handle:
            fd = -1
            raw = handle.read(max_bytes + 1)
    except ConfigError:
        raise
    except OSError:
        raise ConfigError(f"{RUNTIME_ENDPOINT_FILE_ENV} 无法读取") from None
    finally:
        if fd >= 0:
            try:
                os.close(fd)
            except OSError:
                pass
    if len(raw) > max_bytes:
        raise ConfigError(f"{RUNTIME_ENDPOINT_FILE_ENV} 超过大小上限")
    return raw


def read_runtime_endpoint(path: str) -> dict:
    """安全读取 Go 服务端 runtime-endpoint.json，返回 {localUrl, port, instanceId?}。

    仅接受 http 回环地址；instanceId 为可选字段（T-08）。错误消息仅引用变量名，
    绝不回显路径或文件内容。
    """
    raw = _read_regular_bounded_bytes(path, RUNTIME_ENDPOINT_MAX_BYTES)
    try:
        data = json.loads(raw.decode("utf-8"))
    except (UnicodeError, ValueError):
        raise ConfigError(f"{RUNTIME_ENDPOINT_FILE_ENV} 不是合法 UTF-8 JSON") from None
    if not isinstance(data, dict):
        raise ConfigError(f"{RUNTIME_ENDPOINT_FILE_ENV} 顶层必须是 JSON 对象")

    candidate = ""
    if "localUrl" in data and data["localUrl"] is not None:
        raw_url = data["localUrl"]
        if not isinstance(raw_url, str):
            raise ConfigError(f"{RUNTIME_ENDPOINT_FILE_ENV} localUrl 字段必须是字符串")
        candidate = raw_url.strip()
    if not candidate:
        port = data.get("port")
        if isinstance(port, bool) or not isinstance(port, int) or not 1 <= port <= 65535:
            raise ConfigError(f"{RUNTIME_ENDPOINT_FILE_ENV} 缺少有效的 localUrl 或 port")
        candidate = f"http://127.0.0.1:{port}"

    try:
        validated = validate_base_url(candidate)
        scheme, host, port = parse_origin(validated)
    except (ConfigError, OriginError):
        raise ConfigError(f"{RUNTIME_ENDPOINT_FILE_ENV} 中的端点 URL 非法") from None
    if scheme != "http" or not _is_loopback_host(host):
        raise ConfigError(f"{RUNTIME_ENDPOINT_FILE_ENV} 仅允许 http 回环地址")
    if port is not None and not 1 <= port <= 65535:
        raise ConfigError(f"{RUNTIME_ENDPOINT_FILE_ENV} 中的端点端口非法")

    result: dict = {"localUrl": validated, "port": port if port is not None else 80}
    raw_instance = data.get("instanceId")
    if raw_instance is not None:
        if not isinstance(raw_instance, str):
            raise ConfigError(f"{RUNTIME_ENDPOINT_FILE_ENV} instanceId 字段必须是字符串")
        inst = raw_instance.strip()
        if len(inst) > MAX_INSTANCE_ID_LENGTH or any(ord(ch) < 32 for ch in inst):
            raise ConfigError(f"{RUNTIME_ENDPOINT_FILE_ENV} instanceId 字段非法")
        if inst:
            result["instanceId"] = inst
    return result


def read_runtime_endpoint_url(path: str) -> str:
    """安全读取 Go 服务端 runtime-endpoint.json 并仅返回 http 回环 origin。

    错误消息仅引用 QIMENG_RUNTIME_ENDPOINT_FILE，绝不回显路径或文件内容。
    """
    return str(read_runtime_endpoint(path)["localUrl"])


def fallback_loopback_ports(env=None) -> tuple[int, ...]:
    """解析确定性短备选端口池（默认 18420/28420/38420，跳过 18421 局域网发现端口）。"""
    source = os.environ if env is None else env
    raw = str(source.get(FALLBACK_PORTS_ENV) or "").strip()
    if not raw:
        return DEFAULT_FALLBACK_PORTS
    ports: list[int] = []
    for token in raw.split(","):
        text = token.strip()
        if not text.isdigit():
            continue
        port = int(text)
        if 1 <= port <= 65535 and port != DISCOVERY_UDP_PORT and port not in ports:
            ports.append(port)
    return tuple(ports)


def loopback_candidate_urls(env=None, *, preferred_port: int = DEFAULT_LOOPBACK_PORT) -> list[str]:
    """返回确定性回环候选地址列表：首选端口 → 备选端口池（去重保序）。"""
    ordered: list[int] = []
    if 1 <= preferred_port <= 65535 and preferred_port != DISCOVERY_UDP_PORT:
        ordered.append(preferred_port)
    for port in fallback_loopback_ports(env):
        if port not in ordered:
            ordered.append(port)
    return [f"http://127.0.0.1:{port}" for port in ordered]


def _probe_anonymous_instance(url: str, *, opener=None, timeout: float = INSTANCE_PROBE_TIMEOUT_SECONDS) -> dict | None:
    """匿名 GET /api/v1/instance（零 Authorization、禁重定向、禁代理、有界 64 KiB）。"""
    active_opener = opener or _build_opener("http")
    req = request.Request(url.rstrip("/") + "/api/v1/instance", method="GET", headers={"Accept": "application/json"})
    try:
        data = send(active_opener, req, token="", timeout=timeout, max_bytes=INSTANCE_PROBE_MAX_BYTES)
    except (HTTPStatusError, NetworkError, ResponseError):
        return None
    if not isinstance(data, dict):
        return None
    inst = data.get("instanceId")
    ver = data.get("version")
    if not isinstance(inst, str) or not inst.strip() or not isinstance(ver, str) or not ver.strip():
        return None
    return {"instanceId": inst.strip(), "version": ver.strip()}


def discover_loopback_api_base(env=None, *, expected_instance_id: str = "", opener=None) -> str:
    """按 runtime-endpoint.json → 8420/18420/28420/38420 匿名探测本机回环实例（绝不发 Bearer）。"""
    source = os.environ if env is None else env
    expected = expected_instance_id.strip()
    candidates: list[str] = []
    endpoint_file = str(source.get(RUNTIME_ENDPOINT_FILE_ENV) or "").strip()
    if endpoint_file:
        try:
            ep = read_runtime_endpoint(endpoint_file)
            candidates.append(str(ep["localUrl"]))
            if not expected and ep.get("instanceId"):
                expected = str(ep["instanceId"])
        except ConfigError:
            pass
    for url in loopback_candidate_urls(source):
        if url not in candidates:
            candidates.append(url)
    for url in candidates:
        info = _probe_anonymous_instance(url, opener=opener)
        if info is None:
            continue
        if expected and info["instanceId"] != expected:
            continue
        return url
    return ""


def resolve_api_base(env=None) -> str:
    """解析目标服务端 origin；QIMENG_API_BASE 未设置或为 auto 时可选读取运行时端点文件。"""
    source = os.environ if env is None else env
    raw_base = str(source.get(API_BASE_ENV) or "")
    stripped_base = raw_base.strip()
    if stripped_base and stripped_base.lower() != "auto":
        return validate_base_url(raw_base)
    endpoint_file = str(source.get(RUNTIME_ENDPOINT_FILE_ENV) or "").strip()
    if endpoint_file:
        return read_runtime_endpoint_url(endpoint_file)
    if stripped_base.lower() == "auto":
        raise ConfigError(f"{API_BASE_ENV}=auto 需要同时配置 {RUNTIME_ENDPOINT_FILE_ENV}")
    return ""


def read_config(env=None) -> tuple[str, str]:
    """读取并校验目标实例配置；错误只列变量名。"""
    source = os.environ if env is None else env
    base = resolve_api_base(source)
    token = str(source.get(API_TOKEN_ENV) or "")
    missing = [name for name, value in ((API_BASE_ENV, base), (API_TOKEN_ENV, token)) if not value]
    if missing:
        raise ConfigError("缺少环境变量：" + ", ".join(missing))
    if len(token) > TOKEN_MAX_LENGTH or any(ord(ch) < 32 for ch in token):
        raise ConfigError("QIMENG_API_TOKEN 非法：含控制字符或过长")
    if token != token.strip():
        raise ConfigError("QIMENG_API_TOKEN 首尾不能有空白")
    return base, token


def redact(value, secret: str):
    """兜底脱敏：即使上游错误体意外回显 token，也不输出到终端。"""
    if not secret:
        return value
    if isinstance(value, str):
        return value.replace(secret, "<redacted>")
    if isinstance(value, list):
        return [redact(item, secret) for item in value]
    if isinstance(value, dict):
        return {key: redact(item, secret) for key, item in value.items()}
    return value


def _read_http_error(exc: error.HTTPError) -> bytes:
    try:
        raw = exc.read(MAX_RESPONSE_BYTES + 1)
    except OSError:
        raw = b""
    finally:
        try:
            exc.close()
        except OSError:
            pass
    return raw[:MAX_RESPONSE_BYTES]


def decode_body(raw: bytes):
    if not raw:
        return ""
    try:
        return json.loads(raw.decode("utf-8"))
    except (UnicodeError, ValueError):
        return raw.decode("utf-8", "replace")


def _decode_json_redacted(raw: bytes, token: str):
    """JSON 解码与脱敏快路径：原始字节不含 token（且无 \\u 转义）时跳过整树深遍历。"""
    decoded = json.loads(raw.decode("utf-8"))
    if not token:
        return decoded
    token_bytes = token.encode("utf-8")
    if token_bytes not in raw and b"\\u" not in raw:
        return decoded
    return redact(decoded, token)


def send(opener, req, *, token: str, timeout: float, max_bytes: int = MAX_RESPONSE_BYTES):
    """执行请求并返回解码后的 JSON；错误分类统一且已脱敏。"""
    try:
        with opener.open(req, timeout=timeout) as response:
            raw = response.read(max_bytes + 1)
    except error.HTTPError as exc:
        body = redact(decode_body(_read_http_error(exc)), token)
        raise HTTPStatusError(exc.code, body) from None
    except (socket.timeout, TimeoutError):
        raise NetworkError("timeout") from None
    except error.URLError as exc:
        if isinstance(exc.reason, (socket.timeout, TimeoutError)):
            raise NetworkError("timeout") from None
        raise NetworkError("network_error") from None
    except (OSError, http.client.HTTPException):
        raise NetworkError("network_error") from None

    if len(raw) > max_bytes:
        raise ResponseError("response_too_large")
    if not raw:
        return None
    try:
        return _decode_json_redacted(raw, token)
    except (UnicodeError, ValueError):
        raise ResponseError("invalid_json_response") from None


def _close_quietly(obj) -> None:
    if obj is None:
        return
    try:
        obj.close()
    except OSError:
        pass


def _socket_looks_closed(conn: http.client.HTTPConnection) -> bool:
    """在写入任何请求字节前探测空闲明文 TCP 套接字是否已收到 FIN/RST/异常数据。

    跳过 TLS SSLSocket，避免将 TLS 1.3 NewSessionTicket 等控制帧误判为连接关闭。
    """
    sock = conn.sock
    if sock is None:
        return True
    if isinstance(sock, ssl.SSLSocket):
        return False
    try:
        readable, _, _ = select.select([sock], [], [], 0)
    except (OSError, ValueError):
        return True
    return bool(readable)


class _ConnectionPool:
    """纯标准库有界线程安全 HTTP/HTTPS Keep-Alive 连接池。

    - 按 (scheme, host, port) 分桶，不缓存凭据（Authorization 每次请求单独发送）。
    - 每桶最多保留 max_idle_per_key 条空闲连接、全局最多 max_keys 桶，
      超闲置 TTL（默认 60s）在 checkout/release 时惰性淘汰。
    - 锁仅保护内存队列，建连、探测、收发与关闭全部在锁外执行。
    """

    def __init__(
        self,
        *,
        max_idle_per_key: int = POOL_MAX_IDLE_PER_KEY,
        idle_ttl_seconds: float = POOL_IDLE_TTL_SECONDS,
        max_keys: int = POOL_MAX_KEYS,
    ):
        self.max_idle_per_key = max(1, int(max_idle_per_key))
        self.idle_ttl_seconds = float(idle_ttl_seconds)
        self.max_keys = max(1, int(max_keys))
        self._lock = threading.Lock()
        self._idle: collections.OrderedDict[
            tuple[str, str, int],
            collections.deque[tuple[http.client.HTTPConnection, float]],
        ] = collections.OrderedDict()
        self._ssl_context: ssl.SSLContext | None = None

    def _get_ssl_context(self) -> ssl.SSLContext:
        with self._lock:
            if self._ssl_context is None:
                # 仅在首次建立 HTTPS 连接时创建，避免 HTTP 目标受本地证书环境影响。
                self._ssl_context = ssl.create_default_context()
            return self._ssl_context

    def _new_connection(self, key: tuple[str, str, int], timeout: float) -> http.client.HTTPConnection:
        scheme, host, port = key
        if scheme == "https":
            return http.client.HTTPSConnection(
                host, port, timeout=timeout, context=self._get_ssl_context()
            )
        return http.client.HTTPConnection(host, port, timeout=timeout)

    def _pop_expired_locked(self, key: tuple[str, str, int], now: float) -> list[http.client.HTTPConnection]:
        bucket = self._idle.get(key)
        if not bucket:
            self._idle.pop(key, None)
            return []
        expired: list[http.client.HTTPConnection] = []
        while bucket and now - bucket[0][1] >= self.idle_ttl_seconds:
            conn, _ts = bucket.popleft()
            expired.append(conn)
        if not bucket:
            self._idle.pop(key, None)
        return expired

    def checkout(
        self,
        key: tuple[str, str, int],
        *,
        timeout: float,
        force_fresh: bool = False,
    ) -> tuple[http.client.HTTPConnection, bool]:
        if not force_fresh:
            while True:
                to_close: list[http.client.HTTPConnection] = []
                candidate: http.client.HTTPConnection | None = None
                now = time.monotonic()
                with self._lock:
                    to_close.extend(self._pop_expired_locked(key, now))
                    bucket = self._idle.get(key)
                    if bucket:
                        candidate, _ts = bucket.pop()
                        if not bucket:
                            self._idle.pop(key, None)
                        else:
                            self._idle.move_to_end(key)
                for dead in to_close:
                    _close_quietly(dead)
                if candidate is None:
                    break
                if _socket_looks_closed(candidate):
                    _close_quietly(candidate)
                    continue
                candidate.timeout = timeout
                try:
                    if candidate.sock is not None:
                        candidate.sock.settimeout(timeout)
                except OSError:
                    _close_quietly(candidate)
                    continue
                return candidate, True
        return self._new_connection(key, timeout), False

    def release(self, key: tuple[str, str, int], conn: http.client.HTTPConnection) -> None:
        if conn.sock is None:
            _close_quietly(conn)
            return
        to_close: list[http.client.HTTPConnection] = []
        now = time.monotonic()
        with self._lock:
            to_close.extend(self._pop_expired_locked(key, now))
            bucket = self._idle.get(key)
            if bucket is None:
                while len(self._idle) >= self.max_keys:
                    _old_key, old_bucket = self._idle.popitem(last=False)
                    for old_conn, _ts in old_bucket:
                        to_close.append(old_conn)
                bucket = collections.deque()
                self._idle[key] = bucket
            else:
                self._idle.move_to_end(key)
            bucket.append((conn, now))
            while len(bucket) > self.max_idle_per_key:
                old_conn, _ts = bucket.popleft()
                to_close.append(old_conn)
        for dead in to_close:
            _close_quietly(dead)

    def discard(self, conn: http.client.HTTPConnection) -> None:
        _close_quietly(conn)

    def close_key(self, key: tuple[str, str, int]) -> None:
        with self._lock:
            bucket = self._idle.pop(key, None)
        if bucket:
            for conn, _ts in bucket:
                _close_quietly(conn)

    def close(self) -> None:
        with self._lock:
            buckets = list(self._idle.values())
            self._idle.clear()
        for bucket in buckets:
            for conn, _ts in bucket:
                _close_quietly(conn)

    def idle_count(self, key: tuple[str, str, int] | None = None) -> int:
        now = time.monotonic()
        to_close: list[http.client.HTTPConnection] = []
        with self._lock:
            if key is not None:
                to_close.extend(self._pop_expired_locked(key, now))
                count = len(self._idle.get(key, ()))
            else:
                for k in list(self._idle.keys()):
                    to_close.extend(self._pop_expired_locked(k, now))
                count = sum(len(bucket) for bucket in self._idle.values())
        for dead in to_close:
            _close_quietly(dead)
        return count


_DEFAULT_POOL = _ConnectionPool()
atexit.register(_DEFAULT_POOL.close)


def _pool_key_for_base(base: str) -> tuple[str, str, int]:
    parts = parse.urlsplit(base)
    scheme = parts.scheme.lower()
    host = (parts.hostname or "").lower()
    port = parts.port
    if port is None:
        port = 443 if scheme == "https" else 80
    return scheme, host, port


def _origin_request_target(url: str) -> str:
    parts = parse.urlsplit(url)
    path = parts.path or "/"
    return f"{path}?{parts.query}" if parts.query else path


def _send_on_connection(
    conn: http.client.HTTPConnection,
    *,
    method: str,
    target: str,
    headers: dict,
    body,
    timeout: float,
) -> http.client.HTTPResponse:
    conn.timeout = timeout
    if conn.sock is not None:
        conn.sock.settimeout(timeout)
    lower_keys = {k.lower() for k in headers}
    is_stream = body is not None and not isinstance(body, (bytes, bytearray, memoryview))
    expected_length: int | None = None
    if is_stream:
        for key, value in headers.items():
            if key.lower() == "content-length":
                try:
                    expected_length = int(str(value).strip())
                except ValueError as exc:
                    raise ValueError("invalid Content-Length for streaming body") from exc
                break
        if expected_length is None or expected_length < 0:
            raise ValueError("streaming body requires non-negative Content-Length")

    conn.putrequest(
        method,
        target,
        skip_host="host" in lower_keys,
        skip_accept_encoding="accept-encoding" in lower_keys,
    )
    for key, value in headers.items():
        conn.putheader(key, value)
    if is_stream:
        # 流式上传严格按声明 Content-Length 发送并校验 EOF，防止并发增减破坏 Keep-Alive 帧边界。
        assert expected_length is not None
        conn.endheaders()
        remaining = expected_length
        while remaining > 0:
            chunk = body.read(min(STREAM_CHUNK_BYTES, remaining))
            if not chunk:
                raise http.client.HTTPException("upload stream shorter than declared Content-Length")
            if len(chunk) > remaining:
                raise http.client.HTTPException("upload stream longer than declared Content-Length")
            conn.send(chunk)
            remaining -= len(chunk)
        if body.read(1):
            raise http.client.HTTPException("upload stream longer than declared Content-Length")
    else:
        raw_body = b"" if body is None else bytes(body)
        if raw_body and "content-length" not in lower_keys:
            conn.putheader("Content-Length", str(len(raw_body)))
        elif method in ("POST", "PUT", "PATCH") and "content-length" not in lower_keys:
            conn.putheader("Content-Length", "0")
        conn.endheaders(raw_body)
    return conn.getresponse()


def _open_pooled_response(
    pool: _ConnectionPool,
    key: tuple[str, str, int],
    *,
    method: str,
    target: str,
    headers: dict,
    body,
    timeout: float,
) -> tuple[http.client.HTTPConnection, http.client.HTTPResponse]:
    """执行一次池化请求；仅对复用空闲连接上的幂等 GET/HEAD 做 1 次陈旧连接重试。"""
    upper_method = method.upper()
    for attempt in range(2):
        conn, reused = pool.checkout(key, timeout=timeout, force_fresh=(attempt > 0))
        try:
            response = _send_on_connection(
                conn,
                method=upper_method,
                target=target,
                headers=headers,
                body=body,
                timeout=timeout,
            )
            return conn, response
        except _RETRYABLE_STALE_ERRORS:
            pool.discard(conn)
            if reused and attempt == 0 and upper_method in _IDEMPOTENT_RETRY_METHODS:
                continue
            raise
        except BaseException:
            pool.discard(conn)
            raise
    raise NetworkError("network_error")


def _can_reuse_response(response: http.client.HTTPResponse, *, headers: dict, allow_4xx: bool = True) -> bool:
    if any(k.lower() == "connection" and "close" in str(v).lower() for k, v in headers.items()):
        return False
    if response.will_close or not response.isclosed():
        return False
    status = int(response.status)
    if 200 <= status < 300:
        return True
    if allow_4xx and 400 <= status < 500:
        return True
    return False


def _finalize_pooled(
    pool: _ConnectionPool,
    key: tuple[str, str, int],
    conn: http.client.HTTPConnection,
    response: http.client.HTTPResponse,
    *,
    reusable: bool,
) -> None:
    if reusable:
        try:
            response.close()
        except OSError:
            pool.discard(conn)
            return
        pool.release(key, conn)
    else:
        _close_quietly(response)
        pool.discard(conn)


def _read_bounded_error_bytes(response: http.client.HTTPResponse) -> tuple[bytes, bool]:
    """有界读取非 2xx 响应体，返回 (截断至上限的字节, 是否完整读完 EOF)。"""
    try:
        raw = response.read(MAX_RESPONSE_BYTES + 1)
    except (OSError, http.client.HTTPException):
        return b"", False
    return raw[:MAX_RESPONSE_BYTES], len(raw) <= MAX_RESPONSE_BYTES


class ApiClient:
    """正式 API 客户端：所有业务写入只能经这里走 /api/v1。"""

    def __init__(
        self,
        base: str,
        token: str,
        timeout: float = REQUEST_TIMEOUT_SECONDS,
        opener=None,
        *,
        pool: _ConnectionPool | None = None,
    ):
        self.base = validate_base_url(base)
        self.token = token
        self.timeout = timeout
        self.target = target_label(self.base)
        self.opener = opener
        self._pool_key = _pool_key_for_base(self.base)
        self._owns_pool = pool is not None
        self._pool = _DEFAULT_POOL if pool is None else pool

    def __enter__(self) -> "ApiClient":
        return self

    def __exit__(self, *_args) -> bool:
        self.close()
        return False

    def close(self) -> None:
        """释放当前连接池（私有池全关；默认共享池仅清理当前 origin 的空闲连接）。"""
        if self._owns_pool:
            self._pool.close()
        else:
            self._pool.close_key(self._pool_key)

    def _headers(self) -> dict:
        return {"Authorization": "Bearer " + self.token, "Accept": "application/json"}

    def _url(self, path: str, query: dict | None = None) -> str:
        if not path.startswith("/api/v1/"):
            raise ValueError("path must start with /api/v1/")
        url = self.base + path
        if query:
            clean = {key: value for key, value in query.items() if value is not None}
            if clean:
                url += "?" + parse.urlencode(clean, doseq=True)
        return url

    def _request_json(
        self,
        method: str,
        url: str,
        *,
        headers: dict,
        body=None,
        timeout: float | None = None,
        max_bytes: int = MAX_RESPONSE_BYTES,
    ):
        effective_timeout = self.timeout if timeout is None else timeout
        if self.opener is not None:
            req = request.Request(url, data=body, method=method, headers=headers)
            return send(self.opener, req, token=self.token,
                        timeout=effective_timeout, max_bytes=max_bytes)

        target = _origin_request_target(url)
        conn: http.client.HTTPConnection | None = None
        response: http.client.HTTPResponse | None = None
        reusable = False
        try:
            conn, response = _open_pooled_response(
                self._pool,
                self._pool_key,
                method=method,
                target=target,
                headers=headers,
                body=body,
                timeout=effective_timeout,
            )
            status = int(response.status)
            if not 200 <= status < 300:
                raw_err, drained = _read_bounded_error_bytes(response)
                reusable = drained and _can_reuse_response(response, headers=headers, allow_4xx=True)
                err_body = redact(decode_body(raw_err), self.token)
                raise HTTPStatusError(status, err_body) from None
            raw = response.read(max_bytes + 1)
            reusable = len(raw) <= max_bytes and _can_reuse_response(response, headers=headers)
        except HTTPStatusError:
            raise
        except (socket.timeout, TimeoutError):
            raise NetworkError("timeout") from None
        except (OSError, http.client.HTTPException):
            raise NetworkError("network_error") from None
        finally:
            if conn is not None and response is not None:
                _finalize_pooled(self._pool, self._pool_key, conn, response, reusable=reusable)

        if len(raw) > max_bytes:
            raise ResponseError("response_too_large")
        if not raw:
            return None
        try:
            return _decode_json_redacted(raw, self.token)
        except (UnicodeError, ValueError):
            raise ResponseError("invalid_json_response") from None

    def get(self, path: str, query: dict | None = None):
        return self._request_json("GET", self._url(path, query), headers=self._headers())

    def post(self, path: str, json_body=None, data: bytes | None = None,
             content_type: str | None = None, timeout: float | None = None):
        """POST JSON 或已编码的请求体（含 multipart）；timeout 只用于长等待命令（Lens）。"""
        headers = self._headers()
        if json_body is not None:
            body = json.dumps(json_body, ensure_ascii=False).encode("utf-8")
            headers["Content-Type"] = "application/json"
        elif data is not None:
            body = data
            headers["Content-Type"] = content_type or "application/octet-stream"
        else:
            body = b""
        return self._request_json("POST", self._url(path), headers=headers, body=body, timeout=timeout)

    def put(self, path: str, json_body, timeout: float | None = None):
        body = json.dumps(json_body, ensure_ascii=False).encode("utf-8")
        headers = dict(self._headers(), **{"Content-Type": "application/json"})
        return self._request_json("PUT", self._url(path), headers=headers, body=body, timeout=timeout)

    def patch(self, path: str, json_body, timeout: float | None = None):
        body = json.dumps(json_body, ensure_ascii=False).encode("utf-8")
        headers = dict(self._headers(), **{"Content-Type": "application/json"})
        return self._request_json("PATCH", self._url(path), headers=headers, body=body, timeout=timeout)

    def upload(self, path: str, stream, *, length: int, query: dict):
        """有声明长度的流式上传；沿用统一 origin/代理/重定向/错误脱敏边界。"""
        headers = dict(self._headers(), **{"Content-Type": "application/octet-stream",
                                         "Content-Length": str(length)})
        return self._request_json("POST", self._url(path, query), headers=headers, body=stream)

    def delete(self, path: str, query: dict | None = None, timeout: float | None = None):
        return self._request_json("DELETE", self._url(path, query), headers=self._headers(), timeout=timeout)

    def get_binary_meta(self, path: str, *, max_bytes: int = 3 << 20,
                        timeout: float | None = None) -> dict:
        """只读流式校验二进制端点（如作者离线头像回读），仅返回元数据，绝不返回原始字节。"""
        headers = {"Authorization": "Bearer " + self.token, "Accept": "*/*"}
        effective_timeout = self.timeout if timeout is None else timeout
        url = self._url(path)
        hasher = hashlib.sha256()
        total = 0
        if self.opener is not None:
            req = request.Request(url, method="GET", headers=headers)
            try:
                with self.opener.open(req, timeout=effective_timeout) as resp:
                    status = int(getattr(resp, "status", 200) or 200)
                    content_type = str(resp.headers.get("Content-Type") or "").split(";", 1)[0].strip()
                    while True:
                        chunk = resp.read(STREAM_CHUNK_BYTES)
                        if not chunk:
                            break
                        total += len(chunk)
                        if total > max_bytes:
                            raise ResponseError("response_too_large")
                        hasher.update(chunk)
            except error.HTTPError as exc:
                body = redact(decode_body(_read_http_error(exc)), self.token)
                raise HTTPStatusError(exc.code, body) from None
            except (socket.timeout, TimeoutError):
                raise NetworkError("timeout") from None
            except error.URLError as exc:
                if isinstance(exc.reason, (socket.timeout, TimeoutError)):
                    raise NetworkError("timeout") from None
                raise NetworkError("network_error") from None
            except (OSError, http.client.HTTPException):
                raise NetworkError("network_error") from None
        else:
            conn: http.client.HTTPConnection | None = None
            resp: http.client.HTTPResponse | None = None
            reusable = False
            try:
                conn, resp = _open_pooled_response(
                    self._pool,
                    self._pool_key,
                    method="GET",
                    target=_origin_request_target(url),
                    headers=headers,
                    body=None,
                    timeout=effective_timeout,
                )
                status = int(resp.status)
                if not 200 <= status < 300:
                    raw_err, drained = _read_bounded_error_bytes(resp)
                    reusable = drained and _can_reuse_response(resp, headers=headers, allow_4xx=True)
                    raise HTTPStatusError(status, redact(decode_body(raw_err), self.token)) from None
                content_type = str(resp.getheader("Content-Type") or "").split(";", 1)[0].strip()
                while True:
                    chunk = resp.read(STREAM_CHUNK_BYTES)
                    if not chunk:
                        break
                    total += len(chunk)
                    if total > max_bytes:
                        raise ResponseError("response_too_large")
                    hasher.update(chunk)
                reusable = _can_reuse_response(resp, headers=headers)
            except (HTTPStatusError, ResponseError):
                raise
            except (socket.timeout, TimeoutError):
                raise NetworkError("timeout") from None
            except (OSError, http.client.HTTPException):
                raise NetworkError("network_error") from None
            finally:
                if conn is not None and resp is not None:
                    _finalize_pooled(self._pool, self._pool_key, conn, resp, reusable=reusable)
        return {
            "status": status,
            "contentType": content_type,
            "sizeBytes": total,
            "sha256": hasher.hexdigest(),
        }

    def download(self, path: str, target, *, max_bytes: int,
                 timeout: float | None = None) -> tuple[int, str]:
        """流式 GET 写入 target，返回 (字节数, SHA-256 十六进制)。

        与 send() 不同：不把正文读进内存、不受 2MiB JSON 上限约束，改用调用方
        给定的字节预算（超限抛 ResponseError("response_too_large") 并删除半成品）。
        target 由调用方保证是同目录临时文件；本方法不做改名/覆盖判断，原子
        rename 由调用方在成功返回后执行。错误分类与 send() 一致且已脱敏。
        """
        headers = self._headers()
        effective_timeout = self.timeout if timeout is None else timeout
        url = self._url(path)
        hasher = hashlib.sha256()
        total = 0
        truncated = False
        if self.opener is not None:
            req = request.Request(url, method="GET", headers=headers)
            try:
                with self.opener.open(req, timeout=effective_timeout) as response:
                    with open(target, "wb") as handle:
                        while True:
                            chunk = response.read(STREAM_CHUNK_BYTES)
                            if not chunk:
                                break
                            total += len(chunk)
                            if total > max_bytes:
                                truncated = True
                                break
                            hasher.update(chunk)
                            handle.write(chunk)
            except error.HTTPError as exc:
                body = redact(decode_body(_read_http_error(exc)), self.token)
                raise HTTPStatusError(exc.code, body) from None
            except (socket.timeout, TimeoutError):
                raise NetworkError("timeout") from None
            except error.URLError as exc:
                if isinstance(exc.reason, (socket.timeout, TimeoutError)):
                    raise NetworkError("timeout") from None
                raise NetworkError("network_error") from None
            except (OSError, http.client.HTTPException):
                raise NetworkError("network_error") from None
        else:
            conn: http.client.HTTPConnection | None = None
            response: http.client.HTTPResponse | None = None
            reusable = False
            try:
                conn, response = _open_pooled_response(
                    self._pool,
                    self._pool_key,
                    method="GET",
                    target=_origin_request_target(url),
                    headers=headers,
                    body=None,
                    timeout=effective_timeout,
                )
                status = int(response.status)
                if not 200 <= status < 300:
                    raw_err, drained = _read_bounded_error_bytes(response)
                    reusable = drained and _can_reuse_response(response, headers=headers, allow_4xx=True)
                    raise HTTPStatusError(status, redact(decode_body(raw_err), self.token)) from None
                with open(target, "wb") as handle:
                    while True:
                        chunk = response.read(STREAM_CHUNK_BYTES)
                        if not chunk:
                            break
                        total += len(chunk)
                        if total > max_bytes:
                            truncated = True
                            break
                        hasher.update(chunk)
                        handle.write(chunk)
                reusable = (not truncated) and _can_reuse_response(response, headers=headers)
            except HTTPStatusError:
                raise
            except (socket.timeout, TimeoutError):
                raise NetworkError("timeout") from None
            except (OSError, http.client.HTTPException):
                raise NetworkError("network_error") from None
            finally:
                if conn is not None and response is not None:
                    _finalize_pooled(self._pool, self._pool_key, conn, response, reusable=reusable)
        if truncated:
            try:
                os.unlink(target)
            except OSError:
                pass
            raise ResponseError("response_too_large")
        return total, hasher.hexdigest()
