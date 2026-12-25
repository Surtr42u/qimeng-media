"""统一 HTTP 客户端与配置读取（标准库）。

安全约束（rules.json permissions / SECURITY）：
- token 只从 QIMENG_API_TOKEN 环境变量读取，不打印、不落盘、不进日志。
- 禁用环境代理与重定向，避免把 Bearer 带到其他主机。
- 错误只保留 host:port 目标标签；上游 body 输出前按 token 兜底脱敏。
- 响应有界（默认 2 MiB），超限明确报 response_too_large。

本模块同时供新工具 dispatch 与旧脚本 import_creator_profiles 的兼容入口使用，
保证只有一份请求/脱敏/错误分类实现。
"""
from __future__ import annotations

import http.client
import ipaddress
import json
import os
import socket
import stat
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
        return redact(json.loads(raw.decode("utf-8")), token)
    except (UnicodeError, ValueError):
        raise ResponseError("invalid_json_response") from None


class ApiClient:
    """正式 API 客户端：所有业务写入只能经这里走 /api/v1。"""

    def __init__(self, base: str, token: str, timeout: float = REQUEST_TIMEOUT_SECONDS, opener=None):
        self.base = validate_base_url(base)
        self.token = token
        self.timeout = timeout
        self.target = target_label(self.base)
        self.opener = opener or _build_opener(parse.urlsplit(self.base).scheme)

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

    def get(self, path: str, query: dict | None = None):
        req = request.Request(self._url(path, query), method="GET", headers=self._headers())
        return send(self.opener, req, token=self.token, timeout=self.timeout)

    def post(self, path: str, json_body=None, data: bytes | None = None,
             content_type: str | None = None, timeout: float | None = None):
        """POST JSON 或已编码的请求体；timeout 只用于需要长等待的命令（Lens）。"""
        headers = self._headers()
        if json_body is not None:
            body = json.dumps(json_body, ensure_ascii=False).encode("utf-8")
            headers["Content-Type"] = "application/json"
        elif data is not None:
            body = data
            headers["Content-Type"] = content_type or "application/octet-stream"
        else:
            body = b""
        req = request.Request(self._url(path), data=body, method="POST", headers=headers)
        return send(self.opener, req, token=self.token,
                    timeout=self.timeout if timeout is None else timeout)

    def put(self, path: str, json_body, timeout: float | None = None):
        body = json.dumps(json_body, ensure_ascii=False).encode("utf-8")
        headers = dict(self._headers(), **{"Content-Type": "application/json"})
        req = request.Request(self._url(path), data=body, method="PUT", headers=headers)
        return send(self.opener, req, token=self.token,
                    timeout=self.timeout if timeout is None else timeout)

    def upload(self, path: str, stream, *, length: int, query: dict):
        """有声明长度的流式上传；沿用统一 origin/代理/重定向/错误脱敏边界。"""
        headers = dict(self._headers(), **{"Content-Type": "application/octet-stream",
                                         "Content-Length": str(length)})
        req = request.Request(self._url(path, query), data=stream, method="POST", headers=headers)
        return send(self.opener, req, token=self.token, timeout=self.timeout)

    def delete(self, path: str, query: dict | None = None, timeout: float | None = None):
        req = request.Request(self._url(path, query), method="DELETE", headers=self._headers())
        return send(self.opener, req, token=self.token,
                    timeout=self.timeout if timeout is None else timeout)

    def get_binary_meta(self, path: str, *, max_bytes: int = 3 << 20,
                        timeout: float | None = None) -> dict:
        """只读流式校验二进制端点（如作者离线头像回读），仅返回元数据，绝不返回原始字节。"""
        import hashlib

        headers = {"Authorization": "Bearer " + self.token, "Accept": "*/*"}
        req = request.Request(self._url(path), method="GET", headers=headers)
        hasher = hashlib.sha256()
        total = 0
        try:
            with self.opener.open(req, timeout=self.timeout if timeout is None else timeout) as resp:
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
        import hashlib

        req = request.Request(self._url(path), method="GET", headers=self._headers())
        hasher = hashlib.sha256()
        total = 0
        truncated = False
        try:
            with self.opener.open(req, timeout=self.timeout if timeout is None else timeout) as response:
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
        if truncated:
            try:
                os.unlink(target)
            except OSError:
                pass
            raise ResponseError("response_too_large")
        return total, hasher.hexdigest()
