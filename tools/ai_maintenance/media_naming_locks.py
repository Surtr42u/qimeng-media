"""作品命名引擎的并发串行锁原语（从 media_naming.py 拆出）。

顶层只依赖标准库与 ``media_naming_parser``，不依赖 ``media_naming``，
保持严格无环 import DAG。
"""

from __future__ import annotations

import contextlib
import hashlib
import json
import os
import threading
import time
from pathlib import Path
from typing import Any, Iterator

from .media_naming_parser import (
    ENGINE_VERSION,
    ERR_INVALID_REQUEST,
    ERR_LOCK_STALE,
    ERR_LOCK_TIMEOUT,
    NamingError,
    _coerce_library,
    _require_text,
    normalize_family,
)

# 并发原语：进程内锁 + 锁文件；锁文件只保存进程号/时间，不写实例地址或库名。
DEFAULT_LOCK_TIMEOUT_SECONDS = 10.0
DEFAULT_LOCK_STALE_SECONDS = 120.0
LOCK_POLL_INTERVAL_SECONDS = 0.05


def lock_scope(instance: str, library: Any, family: str = "") -> str:
    """锁作用域标识（不含凭据；用于日志/详情，不写库名到锁文件）。"""
    library_values = _coerce_library(library)
    instance_text = instance.strip() if isinstance(instance, str) else str(instance)
    return f"{instance_text}|{library_values['id']}|{normalize_family(family)}"


def _lock_file_name(scope: str) -> str:
    digest = hashlib.sha256(("lock-v1\n" + scope).encode("utf-8")).hexdigest()
    return digest[:32] + ".lock"


class SerializedLocks:
    """按 instance+library 串行化 apply 的并发原语（可再细化到 family）。

    用法一（库级，apply 适配层推荐）::

        with SerializedLocks(lock_dir, instance, library):
            # 取现状 -> validate_plan -> 逐步 move -> 回读
            ...

    用法二（显式加锁）::

        locks = SerializedLocks(lock_dir, instance, library)
        locks.acquire(timeout=5)
        try:
            ...
        finally:
            locks.release()

    用法三（只串行化该作品族；内部仍先占库级锁，保证与库级用法互斥）::

        with locks.family("守望先锋 朱诺"):
            ...

    - 进程内：每个作用域一个 threading.Lock，防同进程并发；
    - 跨进程：锁目录下 O_CREAT|O_EXCL 锁文件，第二个持有者等待/超时失败；
    - 锁文件只写 pid/时间/引擎版本，不写实例地址、库名、令牌；
    - 锁 mtime 超过 stale_after 视为失效但**不自动删除**，抛 lock_stale
      供人工核对清理（避免误删仍存活进程的锁）。
    """

    def __init__(
        self,
        lock_dir: str | os.PathLike[str],
        instance: str,
        library: Any,
        *,
        timeout: float = DEFAULT_LOCK_TIMEOUT_SECONDS,
        stale_after: float = DEFAULT_LOCK_STALE_SECONDS,
    ) -> None:
        self._dir = Path(lock_dir)
        self._instance = _require_text(instance, "instance")
        self._library = _coerce_library(library)
        if not isinstance(timeout, (int, float)) or isinstance(timeout, bool) or timeout <= 0:
            raise NamingError(ERR_INVALID_REQUEST, "timeout 必须是正数")
        if not isinstance(stale_after, (int, float)) or isinstance(stale_after, bool) or stale_after <= 0:
            raise NamingError(ERR_INVALID_REQUEST, "stale_after 必须是正数")
        self._timeout = float(timeout)
        self._stale_after = float(stale_after)
        self._guard = threading.Lock()
        self._in_process: dict[str, threading.Lock] = {}
        self._apply_scope = lock_scope(self._instance, self._library, "")
        self._held: tuple[threading.Lock, Path] | None = None

    def _in_process_lock(self, scope: str) -> threading.Lock:
        with self._guard:
            lock = self._in_process.get(scope)
            if lock is None:
                lock = threading.Lock()
                self._in_process[scope] = lock
            return lock

    def scope(self, family: str = "") -> str:
        """作用域标识；family 为空串即库级 apply 锁。"""
        return lock_scope(self._instance, self._library, family)

    def _ensure_idle(self) -> None:
        if self._held is not None:
            raise NamingError(ERR_INVALID_REQUEST, "锁实例已被持有，不能重复加锁")

    def _acquire_one(self, scope: str, deadline: float) -> tuple[threading.Lock, Path]:
        in_process = self._in_process_lock(scope)
        remaining = deadline - time.monotonic()
        if remaining <= 0 or not in_process.acquire(timeout=remaining):
            raise NamingError(
                ERR_LOCK_TIMEOUT,
                "同进程内命名锁等待超时",
                details={"scope": scope},
            )
        try:
            lock_file = self._acquire_file_lock(scope, deadline)
        except BaseException:
            in_process.release()
            raise
        return in_process, lock_file

    @staticmethod
    def _release_one(in_process: threading.Lock, lock_file: Path) -> None:
        try:
            SerializedLocks._release_file_lock(lock_file)
        finally:
            in_process.release()

    def acquire(self, timeout: float | None = None) -> dict[str, str]:
        """获取库级 apply 锁；已持有则报 invalid_request，超时抛 lock_timeout。"""
        self._ensure_idle()
        effective = self._timeout if timeout is None else timeout
        if not isinstance(effective, (int, float)) or isinstance(effective, bool) or effective <= 0:
            raise NamingError(ERR_INVALID_REQUEST, "timeout 必须是正数")
        deadline = time.monotonic() + float(effective)
        held = self._acquire_one(self._apply_scope, deadline)
        self._held = held
        return {"scope": self._apply_scope, "lockFile": held[1].name, "engineVersion": ENGINE_VERSION}

    def release(self) -> None:
        held = self._held
        if held is None:
            return
        self._held = None
        self._release_one(*held)

    def __enter__(self) -> "SerializedLocks":
        self.acquire()
        return self

    def __exit__(self, exc_type: Any, exc: Any, traceback: Any) -> bool:
        self.release()
        return False

    @contextlib.contextmanager
    def family(self, family: str) -> Iterator[dict[str, str]]:
        """只串行化指定作品族（内部先占库级锁，与库级用法互斥）。"""
        self._ensure_idle()
        scopes = (self._apply_scope, self.scope(family))
        deadline = time.monotonic() + self._timeout
        held: list[tuple[threading.Lock, Path]] = []
        try:
            for scope in scopes:
                held.append(self._acquire_one(scope, deadline))
            yield {"scope": scopes[-1], "lockFile": held[-1][1].name, "engineVersion": ENGINE_VERSION}
        finally:
            for in_process, lock_file in reversed(held):
                self._release_one(in_process, lock_file)

    def _acquire_file_lock(self, scope: str, deadline: float) -> Path:
        try:
            self._dir.mkdir(parents=True, exist_ok=True)
        except OSError as exc:
            raise NamingError(
                ERR_LOCK_TIMEOUT,
                "无法准备锁目录",
                details={"error": type(exc).__name__},
            ) from None
        path = self._dir / _lock_file_name(scope)
        while True:
            try:
                fd = os.open(str(path), os.O_CREAT | os.O_EXCL | os.O_WRONLY, 0o600)
            except FileExistsError:
                try:
                    age = time.time() - path.stat().st_mtime
                except OSError:
                    age = 0.0
                if age > self._stale_after:
                    raise NamingError(
                        ERR_LOCK_STALE,
                        "命名锁已超过失效时限但未自动删除；请人工确认无进程持有后清理锁文件",
                        details={"lockFile": path.name, "ageSeconds": round(age, 3)},
                    )
                remaining = deadline - time.monotonic()
                if remaining <= 0:
                    raise NamingError(
                        ERR_LOCK_TIMEOUT,
                        "目标作品族的命名锁被其他批次持有，等待超时",
                        details={"lockFile": path.name},
                    )
                time.sleep(min(LOCK_POLL_INTERVAL_SECONDS, remaining))
            except OSError as exc:
                raise NamingError(
                    ERR_LOCK_TIMEOUT,
                    "无法创建命名锁文件",
                    details={"lockFile": path.name, "error": type(exc).__name__},
                ) from None
            else:
                try:
                    payload = json.dumps(
                        {"pid": os.getpid(), "createdAt": round(time.time(), 3), "engineVersion": ENGINE_VERSION}
                    )
                    os.write(fd, payload.encode("utf-8"))
                finally:
                    os.close(fd)
                return path

    @staticmethod
    def _release_file_lock(path: Path) -> None:
        try:
            path.unlink()
        except FileNotFoundError:
            return
        except OSError:
            # 释放失败不吞错误会掩盖残留锁；抛给调用方在退出/人工清理时可见。
            raise NamingError(ERR_LOCK_TIMEOUT, "释放命名锁文件失败", details={"lockFile": path.name}) from None
