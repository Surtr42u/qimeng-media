"""研究工作流工具：research.image.* / research.author.probe / research.media.probe / research.avatar.fetch。

算法唯一实现仍在 `tools/research_kit/`（run_pipeline / lens_batch / yandex /
saucenao / fxtwitter / kemono / media_probe / avatar_fetch）；本模块只做：
- 输入校验与 argv 组装（始终列表 + shell=False，避免命令注入）；
- 路径边界：输入/输出必须是绝对路径，仓库内只允许被忽略的工作根
  （QIMENG_AI_RESEARCH_DIR，默认 tools/ai_maintenance/.work/research）；
- 子进程超时（默认 300s、上限 900s）与有界输出捕获（stdout/stderr 各 256KiB，
  只把摘要尾部放进工具结果，不回传完整日志）；
- 产物枚举：{exitCode, artifacts:[{path,sha256,bytes}], summary}。

方法学与证据分级见 [tools/IMAGE_RESEARCH.md](../../IMAGE_RESEARCH.md)、
[tools/AUTHOR_RESEARCH.md](../../AUTHOR_RESEARCH.md) 与 research_kit/README.md；
优先 Lens、再 Yandex/SauceNAO、最后才考虑作者探针（见 rules.json research 节）。
"""
from __future__ import annotations

import json
import os
import re
import shutil
import subprocess
import sys
import threading
import time
from pathlib import Path

from . import artifact_ref, errors, fileref, pathguard
from .runtime import ToolContext

REPO_ROOT = Path(__file__).resolve().parents[2]
RESEARCH_KIT_DIR = REPO_ROOT / "tools" / "research_kit"

DEFAULT_TIMEOUT_SECONDS = 300
MAX_TIMEOUT_SECONDS = 900
LOG_LIMIT_BYTES = 256 << 10
STDERR_TAIL_CHARS = 1200
STDOUT_TAIL_CHARS = 400
MAX_ARTIFACTS = 50
MAX_MEDIA_FILES = 50
MAX_AVATAR_URLS = 20

NODE_ENV = "QIMENG_RESEARCH_KIT_NODE"
SEARCH_SCRIPTS = ("lens", "yandex", "saucenao")
AUTHOR_SCRIPTS = ("fxtwitter", "kemono")
_FRAMES_RE = re.compile(r"^\d{1,3}(,\d{1,3}){0,3}$")


def _script(name: str) -> Path:
    path = RESEARCH_KIT_DIR / name
    if not path.is_file():
        raise errors.tool_not_implemented(
            "research", "research_kit 脚本缺失：" + name + "（随发行物安装后可用）")
    return path


def _timeout(payload: dict) -> int:
    value = payload.get("timeoutSeconds")
    if value is None:
        return DEFAULT_TIMEOUT_SECONDS
    if not isinstance(value, int) or isinstance(value, bool) or not 1 <= value <= MAX_TIMEOUT_SECONDS:
        raise errors.invalid_input(f"timeoutSeconds 必须在 1..{MAX_TIMEOUT_SECONDS}")
    return value


def _node_binary(env) -> str:
    configured = (env or {}).get(NODE_ENV, "") if env is not None else os.environ.get(NODE_ENV, "")
    if isinstance(configured, str) and configured.strip():
        candidate = Path(configured.strip())
        if candidate.is_file():
            return str(candidate)
        found = shutil.which(configured.strip())
        if found:
            return found
        raise errors.tool_not_implemented(
            "research.image.search", NODE_ENV + " 指向的 Node 可执行文件不存在")
    found = shutil.which("node")
    if not found:
        raise errors.tool_not_implemented(
            "research.image.search",
            "缺少 Node.js 24+（设置 " + NODE_ENV + " 或加入 PATH）；Lens 批处理无法启动")
    return found


def _input_path(ctx: ToolContext, value, kind: str) -> str:
    return str(pathguard.resolve_local_path(value, env=ctx.env, must_exist=True,
                                            kind=kind, mode="read"))


def _output_dir(ctx: ToolContext, value, tool_label: str, *, required: bool = False) -> Path:
    """输出目录：显式绝对路径或工作根下的默认目录；创建后返回。"""
    if value is None:
        if required:
            raise errors.invalid_input("缺少 outDir（必须是绝对路径）")
        root = pathguard.work_root(ctx.env) / tool_label
        directory = root / (time.strftime("%Y%m%dT%H%M%SZ", time.gmtime())
                            + "-" + os.urandom(4).hex())
    else:
        directory = pathguard.resolve_local_path(value, env=ctx.env, kind="outDir",
                                                  mode="write")
    return pathguard.ensure_directory(directory)


def _clean_env(ctx: ToolContext) -> dict:
    """子进程环境：剔除 QIMENG_API_*（研究脚本不需要服务端凭据）。"""
    source = ctx.env if isinstance(ctx.env, dict) else dict(os.environ)
    env = {key: value for key, value in source.items()
           if not key.startswith("QIMENG_API_")}
    env["PYTHONIOENCODING"] = "utf-8"
    env["PYTHONUTF8"] = "1"
    return env


def _pump(stream, sink: list[bytes], limit: int) -> None:
    total = 0
    try:
        while True:
            chunk = stream.read(64 << 10)
            if not chunk:
                break
            if total < limit:
                sink.append(chunk[: limit - total])
            total += len(chunk)
    except (OSError, ValueError):
        pass
    finally:
        try:
            stream.close()
        except (OSError, ValueError):
            pass


def _execute(argv: list, *, env: dict, timeout: int, cancel_event=None) -> dict:
    """运行 argv（列表，shell=False）；超时或收到取消信号立即 kill 并按 124 报告。"""
    try:
        process = subprocess.Popen(argv, stdout=subprocess.PIPE, stderr=subprocess.PIPE,
                                   stdin=subprocess.DEVNULL,
                                   cwd=str(REPO_ROOT), env=env, shell=False,
                                   creationflags=subprocess.CREATE_NO_WINDOW if os.name == "nt" else 0)
    except OSError:
        raise errors.tool_not_implemented(
            "research", "研究脚本无法启动（解释器/可执行文件不可用）") from None
    stdout_chunks: list[bytes] = []
    stderr_chunks: list[bytes] = []
    threads = [
        threading.Thread(target=_pump, args=(process.stdout, stdout_chunks, LOG_LIMIT_BYTES),
                         daemon=True),
        threading.Thread(target=_pump, args=(process.stderr, stderr_chunks, LOG_LIMIT_BYTES),
                         daemon=True),
    ]
    started = time.monotonic()
    for thread in threads:
        thread.start()
    timed_out = False
    cancelled = False
    deadline = started + timeout
    if cancel_event is None:
        try:
            exit_code = process.wait(timeout=timeout)
        except subprocess.TimeoutExpired:
            timed_out = True
            process.kill()
            try:
                exit_code = process.wait(timeout=10)
            except subprocess.TimeoutExpired:
                exit_code = 124
    else:
        exit_code = 124
        while True:
            if cancel_event.is_set():
                cancelled = True
                process.kill()
                try:
                    exit_code = process.wait(timeout=5)
                except subprocess.TimeoutExpired:
                    exit_code = 124
                break
            remaining = deadline - time.monotonic()
            if remaining <= 0:
                timed_out = True
                process.kill()
                try:
                    exit_code = process.wait(timeout=10)
                except subprocess.TimeoutExpired:
                    exit_code = 124
                break
            try:
                exit_code = process.wait(timeout=min(0.1, remaining))
                break
            except subprocess.TimeoutExpired:
                continue
    for thread in threads:
        thread.join(timeout=5)
    elapsed_ms = int((time.monotonic() - started) * 1000)
    return {
        "exitCode": 124 if (timed_out or cancelled) else exit_code,
        "timedOut": timed_out,
        "cancelled": cancelled,
        "elapsedMs": elapsed_ms,
        "stdout": b"".join(stdout_chunks),
        "stderr": b"".join(stderr_chunks),
    }


def _run_execute(ctx: ToolContext, argv: list, payload: dict) -> dict:
    """兼容仅接受 (argv, env, timeout) 的单测 monkeypatch，仅在存在 cancel_event 时透传。"""
    kwargs = {"env": _clean_env(ctx), "timeout": _timeout(payload)}
    if getattr(ctx, "cancel_event", None) is not None:
        kwargs["cancel_event"] = ctx.cancel_event
    return _execute(argv, **kwargs)


def _text(raw: bytes) -> str:
    return raw.decode("utf-8", "replace")


def _artifact(path: Path) -> dict | None:
    try:
        if not path.is_file() or path.is_symlink():
            return None
        sha256, size = pathguard.sha256_file(path)
    except errors.ToolError:
        return None
    return {"path": str(path), "sha256": sha256, "bytes": size}


def _artifacts(paths, *, limit: int = MAX_ARTIFACTS) -> list[dict]:
    rows: list[dict] = []
    seen: set[str] = set()
    for path in paths:
        if len(rows) >= limit:
            break
        key = str(Path(path))
        if key in seen:
            continue
        seen.add(key)
        row = _artifact(Path(path))
        if row:
            rows.append(row)
    return rows


def _directory_artifacts(directory: Path, *, limit: int = MAX_ARTIFACTS) -> list[Path]:
    """有界枚举目录内普通文件（按相对路径排序）；不跟随符号链接。

    返回路径列表而不是已序列化的工件字典：调用方会与其它路径合并后再交给
    ``_artifacts`` 统一去重/摘要，避免 dict 与 Path 混用。
    """
    collected: list[Path] = []
    for root, dirs, files in os.walk(directory):
        dirs.sort()
        for name in sorted(files):
            collected.append(Path(root) / name)
            if len(collected) >= limit:
                break
        if len(collected) >= limit:
            break
    return collected


def _frame_mime(path: Path) -> str:
    return {
        ".webp": "image/webp", ".jpg": "image/jpeg", ".jpeg": "image/jpeg",
        ".png": "image/png", ".gif": "image/gif", ".avif": "image/avif",
    }.get(path.suffix.lower(), "application/octet-stream")


def _safe_frame_name(raw) -> str:
    """帧记录里的 file 只允许 basename，拒绝越界/绝对路径。"""
    if not isinstance(raw, str) or not raw or raw != Path(raw).name:
        return ""
    if any(ord(ch) < 32 for ch in raw) or "/" in raw or "\\" in raw:
        return ""
    return raw


def _probe_artifact_entries(out: Path, frame_dir: Path) -> list[dict]:
    """只从 media-probe.jsonl 列出的帧提取产物，不枚举目录内任意文件。

    回退枚举曾会把调用方指定 frameDir 中的既有私有文件发布成可读 artifactRef，
    违反“引用不扩大读授权”。没有可解析帧记录时宁可返回空产物并报告不可用。
    """
    entries: list[dict] = []
    seen: set[str] = set()

    def add_entry(path: Path, *, percent=None, crop="full") -> None:
        key = str(path)
        if key in seen or not path.is_file():
            return
        seen.add(key)
        index = len([item for item in entries if item["kind"] == "frame"]) + 1
        crop_text = "" if crop in (None, "", "full") else " " + str(crop)
        label = "抽帧 " + (str(percent) + "%" if percent is not None else "")
        entries.append({
            "path": str(path), "kind": "frame",
            "label": (label + crop_text).strip(),
            "mime": _frame_mime(path),
            "sourceStep": "research.media.probe.extract_frames",
            "index": index, "percent": percent, "crop": crop,
        })

    try:
        if out.is_file() and out.stat().st_size <= 4 << 20:
            with out.open("r", encoding="utf-8", errors="replace") as handle:
                for line in handle:
                    line = line.strip()
                    if not line:
                        continue
                    try:
                        record = json.loads(line)
                    except ValueError:
                        continue
                    frames = record.get("frames") if isinstance(record, dict) else None
                    if not isinstance(frames, list):
                        continue
                    for frame in frames:
                        if not isinstance(frame, dict):
                            continue
                        name = _safe_frame_name(frame.get("file"))
                        if not name:
                            continue
                        add_entry(frame_dir / name, percent=frame.get("pct"),
                                  crop=frame.get("crop") or "full")
    except OSError:
        pass
    return entries


def _publish_probe_artifacts(ctx: ToolContext, out: Path, frame_dir: Path) -> dict:
    """为 probe 产物发布 artifactRef；失败只降级状态，不影响原探测结果。"""
    entries: list[dict] = []
    if out.is_file():
        entries.append({
            "path": str(out), "kind": "media-probe-jsonl",
            "label": "media-probe.jsonl",
            "mime": "application/x-ndjson",
            "sourceStep": "research.media.probe.metadata",
        })
    entries.extend(_probe_artifact_entries(out, frame_dir))

    published: list[dict] = []
    frame_refs: list[dict] = []
    problems: list[dict] = []
    status = "available"
    status_code = ""
    status_message = ""
    for entry in entries:
        try:
            meta = artifact_ref.publish_file(
                entry["path"], env=ctx.env, tool_id="research.media.probe",
                rulepack_version=getattr(ctx, "rulepack_version", ""),
                kind=entry["kind"], label=entry["label"], mime=entry["mime"],
                source_step=entry["sourceStep"])
        except errors.ToolError as exc:
            if exc.code == "ARTIFACT_CONTEXT_INVALID":
                status = "unavailable"
                status_code = exc.code
                status_message = exc.message
                break
            status = "partial" if published else "unavailable"
            status_code = status_code or exc.code
            status_message = status_message or exc.message
            problems.append({"label": entry["label"], "code": exc.code,
                             "message": exc.message})
            continue
        row = {
            "kind": meta["kind"], "label": meta["label"],
            "artifactRef": meta["artifactRef"], "mime": meta["mime"],
            "bytes": meta["bytes"], "sha256": meta["sha256"],
            "sourceStep": meta["sourceStep"],
        }
        published.append(row)
        if entry["kind"] == "frame":
            frame_refs.append({
                "index": entry["index"], "percent": entry["percent"],
                "crop": entry["crop"], "artifactRef": meta["artifactRef"],
                "label": meta["label"], "mime": meta["mime"],
                "bytes": meta["bytes"], "sha256": meta["sha256"],
            })
    if not entries:
        status = "unavailable"
        status_code = status_code or "ARTIFACT_NOT_FOUND"
        status_message = status_message or "本次探测没有可发布的产物"
    result = {
        "status": status,
        "code": status_code,
        "message": status_message,
        "artifactRefs": published,
        "frameRefs": frame_refs,
    }
    if problems:
        result["errors"] = problems[:10]
    return result


def _write_log(directory: Path, name: str, raw: bytes) -> Path | None:
    if not raw:
        return None
    path = directory / name
    try:
        path.write_bytes(raw)
    except OSError:
        return None
    return path


def _summary(run: dict, *, script: str, args: list, artifacts: list[dict],
             notes: list[str]) -> dict:
    stdout_text = _text(run["stdout"])
    stderr_text = _text(run["stderr"])
    return {
        "script": script,
        "exitCode": run["exitCode"],
        "timedOut": run["timedOut"],
        "elapsedMs": run["elapsedMs"],
        "stdoutBytes": len(run["stdout"]),
        "stdoutTruncated": len(run["stdout"]) >= LOG_LIMIT_BYTES,
        "stdoutChars": len(stdout_text),
        "stdoutTail": stdout_text[-STDOUT_TAIL_CHARS:] if stdout_text else "",
        "stderrTail": stderr_text[-STDERR_TAIL_CHARS:] if stderr_text else "",
        "artifacts": [row["path"] for row in artifacts],
        "args": args,
        "notes": notes,
    }


def _result(run: dict, *, script: str, args: list, artifact_paths,
            notes: list[str], directory: Path | None = None,
            log_prefix: str = "tool") -> dict:
    if directory is not None and run["exitCode"] != 0:
        log = _write_log(directory, log_prefix + ".stderr.log", run["stderr"])
        if log is not None:
            artifact_paths = list(artifact_paths) + [log]
    artifacts = _artifacts(artifact_paths)
    return {
        "status": "ok" if run["exitCode"] == 0 else ("partial" if run["exitCode"] == 1 else "failed"),
        "exitCode": run["exitCode"],
        "artifacts": artifacts,
        "summary": _summary(run, script=script, args=args, artifacts=artifacts,
                            notes=notes),
    }


def _python() -> list:
    return [sys.executable, "-X", "utf8"]


# --------------------------------------------------------------------------- #
# research.image.pipeline
# --------------------------------------------------------------------------- #

def research_image_pipeline(ctx: ToolContext, payload: dict) -> dict:
    jobs = _input_path(ctx, payload.get("jobsPath"), "jobsPath")
    directory = _output_dir(ctx, payload.get("outDir"), "image-pipeline")
    out = directory / "results.jsonl"
    script = _script("run_pipeline.py")
    argv = _python() + [str(script), "--jobs", jobs, "--out", str(out), "--json-summary"]
    stages = payload.get("stages")
    if stages is not None:
        argv += ["--stages", stages]
    for name, flag in (("maxLens", "--max-lens"), ("maxYandex", "--max-yandex"),
                       ("maxSaucenao", "--max-saucenao")):
        if payload.get(name) is not None:
            argv += [flag, str(payload[name])]
    if payload.get("deep") is True:
        argv.append("--deep")
    if payload.get("dryRun") is True:
        argv.append("--dry-run")
    run = _run_execute(ctx, argv, payload)
    artifact_paths = [out, out.with_name(out.name + ".failures.jsonl")]
    return _result(run, script="run_pipeline.py", args=argv[1:],
                   artifact_paths=artifact_paths, directory=directory,
                   notes=["按阶梯调度 Lens→Yandex→SauceNAO；预算由 maxLens/maxYandex/maxSaucenao 控制。",
                          "results.jsonl 为追加式结果；失败单列在 .failures.jsonl，不把 stdout 全量放进上下文。"])


# --------------------------------------------------------------------------- #
# research.image.search
# --------------------------------------------------------------------------- #

def _artifact_or_path(ctx: ToolContext, payload: dict, *, path_key: str, ref_key: str,
                      kind: str) -> tuple[str, str | None]:
    """path 与 artifactRef 二选一；返回 (可信路径, argv 脱敏占位符)。"""
    path_value = payload.get(path_key)
    ref_value = payload.get(ref_key)
    has_path = path_value not in (None, "")
    has_ref = ref_value not in (None, "")
    if has_path and has_ref:
        raise errors.invalid_input(f"{kind} 不能同时提供 {path_key} 与 {ref_key}")
    if not has_path and not has_ref:
        raise errors.invalid_input(f"{kind} 必须提供 {path_key} 或 {ref_key}")
    if not has_ref:
        return _input_path(ctx, path_value, path_key), None
    if not isinstance(ref_value, str):
        raise errors.artifact_ref_invalid("artifactRef 必须是字符串")
    if not getattr(ctx, "rulepack_version", ""):
        raise errors.artifact_context_invalid("当前上下文缺少规则版本，无法解析 artifactRef")
    resolved = artifact_ref.resolve_path(
        ref_value, env=ctx.env, rulepack_version=ctx.rulepack_version)
    return str(resolved), f"<{ref_key}:artifact>"


def _search_argv(ctx: ToolContext, payload: dict, directory: Path) -> tuple:
    script_name = payload.get("script")
    out = directory / (script_name + "-results.jsonl")
    replacements: dict[str, str] = {}
    if script_name == "lens":
        jobs, placeholder = _artifact_or_path(
            ctx, payload, path_key="jobsPath", ref_key="jobsRef", kind="lens")
        if placeholder:
            replacements[jobs] = placeholder
        node = _node_binary(ctx.env)
        argv = [node, str(_script("lens_batch.mjs")), "--jobs", jobs, "--out", str(out)]
        if payload.get("limit") is not None:
            argv += ["--limit", str(payload["limit"])]
        if payload.get("maxAgeHours") is not None:
            argv += ["--max-age-hours", str(payload["maxAgeHours"])]
        return argv, out, "lens_batch.mjs", replacements
    if script_name == "yandex":
        image, placeholder = _artifact_or_path(
            ctx, payload, path_key="imagePath", ref_key="artifactRef", kind="yandex")
        if placeholder:
            replacements[image] = placeholder
        argv = _python() + [str(_script("yandex_cbir.py")), image, "--out", str(out)]
        if payload.get("maxAgeHours") is not None:
            argv += ["--max-age-hours", str(payload["maxAgeHours"])]
        return argv, out, "yandex_cbir.py", replacements
    jobs, placeholder = _artifact_or_path(
        ctx, payload, path_key="jobsPath", ref_key="jobsRef", kind="saucenao")
    if placeholder:
        replacements[jobs] = placeholder
    argv = _python() + [str(_script("saucenao_batch.py")), "--jobs", jobs, "--out", str(out)]
    if payload.get("limit") is not None:
        argv += ["--limit", str(payload["limit"])]
    if payload.get("maxAgeHours") is not None:
        argv += ["--max-age-hours", str(payload["maxAgeHours"])]
    return argv, out, "saucenao_batch.py", replacements


def research_image_search(ctx: ToolContext, payload: dict) -> dict:
    script_name = payload.get("script")
    if script_name not in SEARCH_SCRIPTS:
        raise errors.invalid_input("script 必须是 " + "/".join(SEARCH_SCRIPTS))
    if script_name == "yandex":
        if payload.get("imagePath") is None and payload.get("artifactRef") is None:
            raise errors.invalid_input("yandex 需要 imagePath 或 artifactRef")
        if payload.get("jobsPath") is not None or payload.get("jobsRef") is not None:
            raise errors.invalid_input("yandex 只接受 imagePath/artifactRef，不接受 jobsPath/jobsRef")
    else:
        if payload.get("jobsPath") is None and payload.get("jobsRef") is None:
            raise errors.invalid_input(script_name + " 需要 jobsPath 或 jobsRef")
        if payload.get("imagePath") is not None or payload.get("artifactRef") is not None:
            raise errors.invalid_input(script_name + " 只接受 jobsPath/jobsRef，不接受 imagePath/artifactRef")
    directory = _output_dir(ctx, payload.get("outDir"), "image-search")
    argv, out, script_file, replacements = _search_argv(ctx, payload, directory)
    run = _run_execute(ctx, argv, payload)
    display_args = [replacements.get(item, item) for item in argv[1:]]
    return _result(run, script=script_file, args=display_args, artifact_paths=[out],
                   directory=directory,
                   notes=["Lens 优先、结果仅作线索；links/topTitles 为空不代表失败，也不能单独支撑作者核验。",
                          "限速/预算由脚本自身（Lens 间隔、SauceNAO 4 次/30s 与日上限）控制，不要并发重试。",
                          "artifactRef 输入在 args 中以占位符显示，不把本机绝对路径放进结果。"])


# --------------------------------------------------------------------------- #
# research.author.probe
# --------------------------------------------------------------------------- #

def research_author_probe(ctx: ToolContext, payload: dict) -> dict:
    script_name = payload.get("script")
    if script_name not in AUTHOR_SCRIPTS:
        raise errors.invalid_input("script 必须是 " + "/".join(AUTHOR_SCRIPTS))
    directory = _output_dir(ctx, payload.get("outDir"), "author-probe")
    out = directory / (script_name + "-result.json")
    if script_name == "fxtwitter":
        target = payload.get("target")
        if not isinstance(target, str) or not target.strip() or len(target) > 500:
            raise errors.invalid_input("fxtwitter 需要 target（handle/主页 URL/帖子 ID）")
        argv = _python() + [str(_script("fxtwitter_probe.py")), target.strip(),
                            "--out", str(out)]
        run = _run_execute(ctx, argv, payload)
        return _result(run, script="fxtwitter_probe.py", args=argv[1:],
                       artifact_paths=[out], directory=directory,
                       notes=["平台字段（昵称/数字 ID/简介/头像 URL）来自 FxTwitter 公开接口。",
                              "昵称或头像相似只是弱线索，verified 需要主页与至少 1 条证据。"])
    service = payload.get("service")
    creator = payload.get("creator")
    if not isinstance(service, str) or not service.strip():
        raise errors.invalid_input("kemono 需要 service（如 patreon/fanbox）")
    if not isinstance(creator, str) or not creator.strip() or len(creator) > 200:
        raise errors.invalid_input("kemono 需要 creator（服务内作者 ID）")
    argv = _python() + [str(_script("kemono_probe.py")), "--service", service.strip(),
                        "--creator", creator.strip(), "--pretty"]
    run = _run_execute(ctx, argv, payload)
    result_path = directory / "kemono-result.json"
    if run["exitCode"] == 0 and run["stdout"]:
        _write_log(directory, result_path.name, run["stdout"])
    return _result(run, script="kemono_probe.py", args=argv[1:],
                   artifact_paths=[result_path], directory=directory,
                   notes=["Kemono 只用于公开 API 元数据；不访问付费内容、不登录。",
                          "脚本不支持 --out 时把 stdout 存为 kemono-result.json 工件（有界捕获）。"])


# --------------------------------------------------------------------------- #
# research.media.probe
# --------------------------------------------------------------------------- #

def research_media_probe(ctx: ToolContext, payload: dict) -> dict:
    files = payload.get("files")
    file_refs = payload.get("fileRefs")
    if files is None:
        files = []
    if file_refs is None:
        file_refs = []
    if not isinstance(files, list):
        raise errors.invalid_input("files 必须是数组")
    if not isinstance(file_refs, list):
        raise errors.invalid_input("fileRefs 必须是数组")
    if not files and not file_refs:
        raise errors.invalid_input("files 或 fileRefs 必须提供非空数组")
    if len(files) + len(file_refs) > MAX_MEDIA_FILES:
        raise errors.invalid_input(f"files+fileRefs 最多 {MAX_MEDIA_FILES} 项")
    resolved = []
    placeholders: dict[str, str] = {}
    try:
        for index, item in enumerate(files, 1):
            path = _input_path(ctx, item, "files[]")
            resolved.append(path)
            placeholders.setdefault(path, f"<media:{index}>")
        for index, item in enumerate(file_refs, 1):
            path = str(fileref.resolve_input(None, item, env=ctx.env, mode="read",
                                             kind="fileRefs[]"))
            resolved.append(path)
            placeholders.setdefault(path, f"<fileRef:{index}>")
    except errors.ToolError as exc:
        # Input resolution is read-only and precedes output creation/subprocesses.
        exc.mutation_rejected = True
        raise
    directory = _output_dir(ctx, None, "media-probe")
    out = directory / "media-probe.jsonl"
    if payload.get("frameDir") is None:
        frame_dir = pathguard.ensure_directory(directory / "frames")
    else:
        frame_dir = pathguard.ensure_directory(
            pathguard.resolve_local_path(payload.get("frameDir"), env=ctx.env,
                                         kind="frameDir", mode="write"))
    argv = _python() + [str(_script("media_probe.py"))] + resolved + [
        "--out", str(out), "--frame-dir", str(frame_dir)]
    frames = payload.get("frames")
    if frames is not None:
        if not isinstance(frames, str) or not _FRAMES_RE.match(frames):
            raise errors.invalid_input("frames 必须是逗号分隔的百分比，如 15,50,85")
        argv += ["--frames", frames]
    run = _run_execute(ctx, argv, payload)
    artifact_paths = [out] + _directory_artifacts(frame_dir, limit=MAX_ARTIFACTS - 2)
    display_args = argv[1:]
    notes = ["帧抽到 <frameDir>/frames（默认工作根），只作识图输入，不入媒体库。",
             "缺少 ffmpeg/ffprobe 时脚本以退出码 2 报环境错误；不要把它当识别结果。"]
    if file_refs:
        # fileRef 输入的隐私收益：展示用 args 把已解析媒体路径替换成占位符，
        # 不替换脚本/输出目录/抽帧目录等执行元数据。
        display_args = [placeholders.get(item, item) for item in argv[1:]]
        notes.append("fileRef 输入不会把物理路径放进结果；args 中媒体路径以 <fileRef:N>/<media:N> 显示。")
    result = _result(run, script="media_probe.py", args=display_args,
                     artifact_paths=artifact_paths, directory=directory, notes=notes)
    # 产物引用只影响接续能力：发布失败（例如未配置 API 凭据）时保留原探测结果，
    # 并明确报告 artifactRefStatus，绝不伪造空引用。
    references = _publish_probe_artifacts(ctx, out, frame_dir)
    result["artifactRefs"] = references.pop("artifactRefs")
    result["frameRefs"] = references.pop("frameRefs")
    result["artifactRefStatus"] = references
    return result


# --------------------------------------------------------------------------- #
# research.avatar.fetch
# --------------------------------------------------------------------------- #

def research_avatar_fetch(ctx: ToolContext, payload: dict) -> dict:
    urls = payload.get("urls")
    jobs = payload.get("jobsPath")
    if urls is None and jobs is None:
        raise errors.invalid_input("urls 与 jobsPath 至少提供一个")
    if urls is not None and jobs is not None:
        raise errors.invalid_input("urls 与 jobsPath 不能同时使用")
    directory = _output_dir(ctx, payload.get("outDir"), "avatar-fetch", required=True)
    manifest = directory / "manifest.jsonl"
    if jobs is not None:
        argv = _python() + [str(_script("avatar_fetch.py")), "--jobs",
                            _input_path(ctx, jobs, "jobsPath")]
    else:
        if not isinstance(urls, list) or not urls:
            raise errors.invalid_input("urls 必须是非空数组")
        if len(urls) > MAX_AVATAR_URLS:
            raise errors.invalid_input(f"urls 最多 {MAX_AVATAR_URLS} 项")
        argv = _python() + [str(_script("avatar_fetch.py"))]
        for position, url in enumerate(urls):
            if not isinstance(url, str) or not url.lower().startswith(("http://", "https://")):
                raise errors.invalid_input(f"urls[{position}] 必须是 http(s) URL")
            argv += ["--url", url]
    argv += ["--out-dir", str(directory), "--manifest", str(manifest)]
    run = _run_execute(ctx, argv, payload)
    artifact_paths = [manifest] + _directory_artifacts(directory, limit=MAX_ARTIFACTS - 1)
    return _result(run, script="avatar_fetch.py", args=argv[1:],
                   artifact_paths=artifact_paths, directory=directory,
                   notes=["头像只下载到显式 outDir；尺寸/格式/摘要以 manifest.jsonl 为准。",
                          "不把头像 URL 或字节写进仓库；真实作者资料只放忽略目录。"])
