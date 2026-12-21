"""最小可移植 AI 工具包的依赖诊断子模块（仅标准库）。

由 ``package.py`` 对外 re-export 并委托调用；不在模块顶层导入 ``package``，
以避免循环导入并保持 ``python -X utf8 tools/ai_maintenance/package.py`` 直接执行语义。
"""
from __future__ import annotations

import hashlib
import importlib.util
import json
import os
import re
import shutil
import subprocess
import sys
import tempfile
import urllib.error
import urllib.request
from datetime import datetime, timezone
from pathlib import Path, PurePosixPath

from . import client as http_client


def _load_package():
    from . import package
    return package


def _token_problem(value: str, *, max_token_length: int | None = None) -> str:
    limit = _load_package().MAX_TOKEN_LENGTH if max_token_length is None else max_token_length
    if not value:
        return "QIMENG_API_TOKEN 未设置"
    if len(value) > limit or any(ord(ch) < 32 for ch in value):
        return "QIMENG_API_TOKEN 非法：含控制字符或过长"
    if value != value.strip():
        return "QIMENG_API_TOKEN 首尾不能有空白"
    return ""


def _probe_cli(root: Path, arguments: list[str], env: dict) -> dict:
    script = root / "tools" / "ai_maintenance" / "cli.py"
    if not script.is_file():
        return {"ok": False, "exitCode": None, "error": "script_missing"}
    clean = {
        key: value for key, value in env.items()
        if key not in ("PYTHONPATH", "PYTHONHOME", "PYTHONSAFEPATH")
        and not key.startswith("QIMENG_")
    }
    clean["PYTHONIOENCODING"] = "utf-8"
    clean["PYTHONUTF8"] = "1"
    clean["PYTHONDONTWRITEBYTECODE"] = "1"  # 诊断不得在包内留下 __pycache__
    try:
        process = subprocess.run(
            [sys.executable or "python", "-B", "-X", "utf8", str(script), *arguments],
            cwd=tempfile.gettempdir(), env=clean, capture_output=True,
            encoding="utf-8", errors="replace", timeout=30,
        )
    except (OSError, subprocess.SubprocessError) as exc:
        return {"ok": False, "exitCode": None, "error": type(exc).__name__}
    if process.returncode != 0:
        return {"ok": False, "exitCode": process.returncode, "error": "nonzero_exit"}
    try:
        payload = json.loads(process.stdout)
    except ValueError:
        return {"ok": False, "exitCode": process.returncode, "error": "invalid_json"}
    return {"ok": True, "exitCode": 0, "data": payload}


def _parse_openapi_from_root(root: Path, *, error_cls=None):
    err_cls = _load_package().PackageError if error_cls is None else error_cls
    script = root / "tools" / "ai_maintenance" / "openapi.py"
    if not script.is_file():
        raise err_cls("OPENAPI_MODULE_MISSING", "工具核心缺少 openapi.py")
    spec = importlib.util.spec_from_file_location("_qimeng_bundle_openapi_probe", script)
    if spec is None or spec.loader is None:
        raise err_cls("OPENAPI_MODULE_INVALID", "无法加载 OpenAPI 解析器")
    module = importlib.util.module_from_spec(spec)
    sys.modules[spec.name] = module
    previous = sys.dont_write_bytecode
    sys.dont_write_bytecode = True  # 诊断不得在包内写入 __pycache__
    try:
        spec.loader.exec_module(module)
    finally:
        sys.dont_write_bytecode = previous
        sys.modules.pop(spec.name, None)
    return module.parse_file(root / "api" / "openapi.yaml")


def _which(env: dict, name: str) -> str:
    return shutil.which(name, path=env.get("PATH") or "") or ""


def _detect_binary(env: dict, override_keys: tuple[str, ...], name: str) -> dict:
    for key in override_keys:
        raw = str(env.get(key) or "").strip()
        if not raw:
            continue
        candidate = Path(raw)
        if candidate.is_file():
            return {"available": True, "binary": candidate.name, "_path": str(candidate)}
        found = shutil.which(raw, path=env.get("PATH") or "")
        if found:
            return {"available": True, "binary": Path(found).name, "_path": found}
        return {"available": False, "binary": None,
                "reason": key + " 指向的可执行文件不存在"}
    found = _which(env, name)
    if found:
        return {"available": True, "binary": Path(found).name, "_path": found}
    return {"available": False, "binary": None, "reason": "未找到 " + name}


def _binary_version(path: str, arguments: list[str]) -> str:
    try:
        process = subprocess.run(
            [path, *arguments], capture_output=True, text=True,
            encoding="utf-8", errors="replace", timeout=5,
        )
    except (OSError, subprocess.SubprocessError):
        return ""
    text = ((process.stdout or "") + "\n" + (process.stderr or "")).strip()
    match = re.search(r"(\d+\.\d+(?:\.\d+)?)", text)
    return match.group(1) if match else ""


def _detect_browser(env: dict) -> dict:
    for key in ("QIMENG_RESEARCH_KIT_EDGE", "QIMENG_RESEARCH_SIDECAR_EDGE"):
        raw = str(env.get(key) or "").strip()
        if not raw:
            continue
        candidate = Path(raw)
        return {
            "available": candidate.is_file(),
            "binary": candidate.name if candidate.is_file() else None,
            "reason": "" if candidate.is_file() else key + " 指向的浏览器不存在",
        }
    candidates = (
        r"C:\Program Files (x86)\Microsoft\Edge\Application\msedge.exe",
        r"C:\Program Files\Microsoft\Edge\Application\msedge.exe",
        r"C:\Program Files\Google\Chrome\Application\chrome.exe",
        r"C:\Program Files (x86)\Google\Chrome\Application\chrome.exe",
        "/usr/bin/microsoft-edge",
        "/usr/bin/microsoft-edge-stable",
        "/usr/bin/google-chrome",
        "/usr/bin/google-chrome-stable",
        "/usr/bin/chromium",
        "/usr/bin/chromium-browser",
    )
    for candidate in candidates:
        if os.path.isfile(candidate):
            return {"available": True, "binary": Path(candidate).name, "reason": ""}
    return {"available": False, "binary": None,
            "reason": "未找到 Edge/Chrome/Chromium；Lens 批处理无法启动"}


def _online_get(base: str, token: str, path: str) -> dict:
    class _NoRedirect(urllib.request.HTTPRedirectHandler):
        def redirect_request(self, req, fp, code, msg, headers, newurl):
            return None

    url = base.rstrip("/") + path
    request = urllib.request.Request(
        url,
        headers={"Authorization": "Bearer " + token, "Accept": "application/json"},
        method="GET",
    )
    opener = urllib.request.build_opener(
        urllib.request.ProxyHandler({}), _NoRedirect()
    )
    started = datetime.now(timezone.utc)
    try:
        with opener.open(request, timeout=5) as response:
            status = getattr(response, "status", 0)
            response.read(1)  # 只读 1 字节，确认响应可读；不输出正文
    except urllib.error.HTTPError as exc:
        status = exc.code
        try:
            exc.close()
        except Exception:  # noqa: BLE001 - 关闭失败不影响诊断
            pass
    except (urllib.error.URLError, TimeoutError, OSError) as exc:
        return {"ok": False, "status": None, "error": type(exc).__name__,
                "latencyMs": int((datetime.now(timezone.utc) - started).total_seconds() * 1000)}
    except Exception as exc:  # noqa: BLE001 - 诊断不因单个请求构造异常中断
        return {"ok": False, "status": None, "error": type(exc).__name__,
                "latencyMs": int((datetime.now(timezone.utc) - started).total_seconds() * 1000)}
    latency = int((datetime.now(timezone.utc) - started).total_seconds() * 1000)
    return {"ok": 200 <= status < 300, "status": status, "error": "",
            "latencyMs": latency}


def doctor(bundle: str | Path | None = None, *, online: bool = False,
           env: dict | None = None, _pkg=None) -> dict:
    """检查基础/可选依赖与工具包完整性；返回可 JSON 化的报告。

    退出码语义：0=通过（可选依赖缺失只 warning）；2=基础依赖/完整性失败；
    显式 --online 且 health 不通过时为 1。
    """
    pkg = _load_package() if _pkg is None else _pkg
    source_env = dict(os.environ if env is None else env)
    root = Path(bundle) if bundle is not None else pkg.REPO_ROOT
    mode = "bundle" if bundle is not None else "source"
    checks: list[dict] = []

    def add(check_id: str, category: str, status: str, code: str, message: str) -> None:
        checks.append({
            "id": check_id, "class": category, "status": status,
            "code": code, "message": message,
        })

    if pkg._is_linkish(root) or not root.is_dir():
        add("bundle.root", "base", "error", "ROOT_INVALID",
            "工具包目录不存在或不是普通目录")
        return _doctor_report(mode, checks, {}, None, 2)
    root = root.resolve()  # 允许 --bundle .；探测子进程的 cwd 不在原目录

    if sys.version_info >= pkg.MIN_PYTHON:
        add("python", "base", "ok", "PYTHON_OK",
            "Python " + ".".join(str(part) for part in sys.version_info[:3]))
    else:
        add("python", "base", "error", "PYTHON_VERSION",
            f"需要 Python {pkg.MIN_PYTHON[0]}.{pkg.MIN_PYTHON[1]}+，当前版本过低")

    required = list(pkg.CORE_REQUIRED) + (list(pkg.BUNDLE_REQUIRED) if mode == "bundle" else [])
    missing_required: list[str] = []
    for rel in required:
        path = root.joinpath(*PurePosixPath(rel).parts)
        if rel == "tools/ai_maintenance/recipes":
            if not path.is_dir() or not any(path.glob("*.json")):
                missing_required.append(rel + "/*.json")
        elif pkg._is_linkish(path) or not path.is_file():
            missing_required.append(rel)
    if missing_required:
        add("files.required", "base", "error", "REQUIRED_FILE_MISSING",
            "缺少必需文件：" + ", ".join(missing_required))
    else:
        add("files.required", "base", "ok", "REQUIRED_FILES_OK",
            "工具核心、recipes、rules 与 OpenAPI 快照齐全")

    manifest_info = None
    if mode == "bundle":
        try:
            manifest_info = pkg.verify_bundle(root)
        except (pkg.PackageError, OSError) as exc:
            code = exc.code if isinstance(exc, pkg.PackageError) else "MANIFEST_UNREADABLE"
            add("manifest.integrity", "base", "error", code,
                "来源清单不可用：" + pkg._sanitize_detail(exc, root))
        else:
            if manifest_info["missing"] or manifest_info["modified"]:
                detail = []
                if manifest_info["missing"]:
                    detail.append("missing=" + str(len(manifest_info["missing"])))
                if manifest_info["modified"]:
                    detail.append("modified=" + str(len(manifest_info["modified"])))
                sample = (manifest_info["missing"] + [item["path"] for item in manifest_info["modified"]])[:3]
                add("manifest.integrity", "base", "error", "MANIFEST_MISMATCH",
                    "清单不一致（" + ", ".join(detail) + "）：" + ", ".join(sample))
            else:
                add("manifest.integrity", "base", "ok", "MANIFEST_OK",
                    f"{manifest_info['checked']} 个文件与清单一致")
            if manifest_info["extra"]:
                sample = manifest_info["extra"][:3]
                add("manifest.extra", "base", "error", "MANIFEST_EXTRA",
                    "包内存在清单外文件（可能为本地状态或人工添加）：" + ", ".join(sample))

    openapi_sha = ""
    try:
        document, raw = pkg._parse_openapi_from_root(root)
        openapi_sha = hashlib.sha256(raw).hexdigest()
        paths = document.paths()
        if not paths:
            add("openapi.parse", "base", "error", "OPENAPI_EMPTY",
                "OpenAPI 可解析但没有找到 /api/v1 路径")
        else:
            add("openapi.parse", "base", "ok", "OPENAPI_OK",
                f"OpenAPI 可解析，/api/v1 路径 {len(paths)} 个")
        if manifest_info and manifest_info.get("openapiSha256") != openapi_sha:
            add("openapi.sha256", "base", "error", "OPENAPI_SHA_MISMATCH",
                "OpenAPI 快照与来源清单指纹不一致")
    except Exception as exc:  # noqa: BLE001 - 解析器/文件错误都按基础失败报告
        add("openapi.parse", "base", "error", "OPENAPI_PARSE_FAILED",
            "OpenAPI 无法解析：" + pkg._sanitize_detail(str(exc) or type(exc).__name__, root))

    version_probe = _probe_cli(root, ["version", "--json"], source_env)
    if not version_probe["ok"]:
        add("rules.load", "base", "error", "TOOLKIT_LOAD_FAILED",
            "工具核心/规则加载失败（退出码 "
            + str(version_probe.get("exitCode") or "unknown") + "）")
    elif not isinstance(version_probe.get("data"), dict):
        add("rules.load", "base", "error", "TOOLKIT_OUTPUT_INVALID",
            "工具核心 version 输出不是 JSON 对象")
    else:
        version_data = version_probe["data"]
        add("rules.load", "base", "ok", "RULES_OK",
            "规则包 " + str(version_data.get("rulepackVersion") or "unknown") + " 可加载")
        if manifest_info:
            mismatches = []
            for key in ("platformVersion", "toolContractVersion", "rulepackVersion"):
                if version_data.get(key) != manifest_info.get(key):
                    mismatches.append(key)
            if openapi_sha and manifest_info.get("openapiSha256") != openapi_sha:
                mismatches.append("openapiSha256")
            if mismatches:
                add("version.consistency", "base", "error", "VERSION_DRIFT",
                    "工具核心输出与清单不一致：" + ", ".join(mismatches))
            else:
                add("version.consistency", "base", "ok", "VERSION_OK",
                    "工具核心输出与清单版本一致")

    recipes_probe = _probe_cli(root, ["recipes", "list", "--json"], source_env)
    if not recipes_probe["ok"]:
        add("recipes.load", "base", "error", "RECIPES_LOAD_FAILED",
            "recipes 加载失败（退出码 " + str(recipes_probe.get("exitCode") or "unknown") + "）")
    else:
        payload = recipes_probe.get("data") if isinstance(recipes_probe.get("data"), dict) else {}
        items = payload.get("recipes") if isinstance(payload.get("recipes"), list) else []
        invalid = [str(item.get("id") or "?") for item in items
                   if isinstance(item, dict) and item.get("status") != "ok"]
        if not items:
            add("recipes.load", "base", "error", "RECIPES_EMPTY", "没有可加载的 recipe")
        elif invalid:
            add("recipes.load", "base", "error", "RECIPES_INVALID",
                "recipe 校验失败：" + ", ".join(invalid[:5]))
        else:
            add("recipes.load", "base", "ok", "RECIPES_OK",
                f"{len(items)} 个 recipe 可加载")

    base_value = str(source_env.get(http_client.API_BASE_ENV) or "")
    stripped_base = base_value.strip()
    endpoint_value = str(source_env.get(http_client.RUNTIME_ENDPOINT_FILE_ENV) or "").strip()
    token_value = str(source_env.get(http_client.API_TOKEN_ENV) or "")
    api_ok = True
    resolved_base = ""
    using_endpoint_file = (not stripped_base or stripped_base.lower() == "auto") and bool(endpoint_value)
    if stripped_base and stripped_base.lower() != "auto" and stripped_base != base_value:
        base_problem = "QIMENG_API_BASE 首尾不能有空白"
    else:
        try:
            resolved_base = http_client.resolve_api_base(source_env)
        except http_client.ConfigError as exc:
            base_problem = str(exc)
        else:
            base_problem = "" if resolved_base else "QIMENG_API_BASE 未设置"
    if base_problem:
        add("api.base", "base", "error", "API_BASE_INVALID", base_problem)
        api_ok = False
    elif using_endpoint_file:
        add("api.base", "base", "ok", "API_BASE_OK",
            "QIMENG_RUNTIME_ENDPOINT_FILE 已解析（未显示路径或地址）")
    else:
        add("api.base", "base", "ok", "API_BASE_OK",
            "QIMENG_API_BASE 已配置（未显示值）")
    token_problem = _token_problem(token_value, max_token_length=pkg.MAX_TOKEN_LENGTH)
    if token_problem:
        add("api.token", "base", "error", "API_TOKEN_INVALID", token_problem)
        api_ok = False
    else:
        add("api.token", "base", "ok", "API_TOKEN_OK",
            "QIMENG_API_TOKEN 已配置（未显示值）")

    research_kit_dir = root / "tools" / "research_kit"
    research_kit = research_kit_dir.is_dir()
    kit_scripts = {
        name: (research_kit_dir / name).is_file() for name in pkg.RESEARCH_KIT_SCRIPTS
    }
    if research_kit and all(kit_scripts.values()):
        add("optional.research_kit", "optional", "ok", "RESEARCH_KIT_OK",
            "research_kit 已包含")
    elif research_kit:
        missing_scripts = [name for name, present in kit_scripts.items() if not present]
        add("optional.research_kit", "optional", "warning", "RESEARCH_KIT_INCOMPLETE",
            "research_kit 缺少脚本：" + ", ".join(missing_scripts)
            + "；对应 research.* 能力不可用")
    else:
        add("optional.research_kit", "optional", "warning", "RESEARCH_KIT_ABSENT",
            "research_kit 未包含：research.* 本地工具会返回明确的不可用原因，不会伪装成功")

    node = _detect_binary(source_env, ("QIMENG_RESEARCH_KIT_NODE", "QIMENG_AI_NODE"), "node")
    node_kit = _detect_binary(source_env, ("QIMENG_RESEARCH_KIT_NODE",), "node")
    node_ok = bool(node["available"])
    node_version = ""
    node_major = 0
    if node_ok:
        node_version = _binary_version(node["_path"], ["--version"])
        match = re.match(r"(\d+)", node_version)
        node_major = int(match.group(1)) if match else 0
    kit_version = ""
    kit_major = 0
    if node_kit["available"]:
        kit_version = _binary_version(node_kit["_path"], ["--version"])
        kit_match = re.match(r"(\d+)", kit_version)
        kit_major = int(kit_match.group(1)) if kit_match else 0
    if not node_ok:
        add("optional.node", "optional", "warning", "NODE_MISSING",
            node.get("reason", "未找到 node")
            + "：Lens 批处理不可用；Yandex/SauceNAO/作者探针仅在 research_kit 脚本存在时可用")
    elif node_kit["available"]:
        if kit_major and kit_major < 24:
            add("optional.node", "optional", "warning", "NODE_VERSION",
                f"Node 主版本 {kit_major} < 24：Lens 批处理不可用；Python 研究脚本不受影响")
        elif kit_major:
            add("optional.node", "optional", "ok", "NODE_OK", "Node " + kit_version)
        else:
            add("optional.node", "optional", "warning", "NODE_VERSION_UNKNOWN",
                "Node 已找到但无法确认版本：Lens 批处理要求 Node 24+，可能不可用")
    elif node_major and node_major < 24:
        add("optional.node", "optional", "warning", "NODE_VERSION",
            f"Node 主版本 {node_major} < 24：Lens 批处理不可用；Python 研究脚本不受影响")
    elif node_major:
        add("optional.node", "optional", "ok", "NODE_OK",
            "Node " + node_version + "（research kit 需 QIMENG_RESEARCH_KIT_NODE 或 PATH）")
    else:
        add("optional.node", "optional", "warning", "NODE_VERSION_UNKNOWN",
            "Node 已找到但无法确认版本：Lens 批处理要求 Node 24+，可能不可用")

    ffmpeg = _detect_binary(
        source_env, ("QIMENG_AI_FFMPEG", "QIMENG_FFMPEG", "QIMENG_RESEARCH_KIT_FFMPEG"), "ffmpeg")
    ffprobe = _detect_binary(
        source_env, ("QIMENG_AI_FFPROBE", "QIMENG_FFPROBE", "QIMENG_RESEARCH_KIT_FFPROBE"), "ffprobe")
    ffmpeg_kit = _detect_binary(source_env, ("QIMENG_RESEARCH_KIT_FFMPEG",), "ffmpeg")
    ffprobe_kit = _detect_binary(source_env, ("QIMENG_RESEARCH_KIT_FFPROBE",), "ffprobe")
    ffmpeg_ok = bool(ffmpeg["available"])
    ffprobe_ok = bool(ffprobe["available"])
    ffmpeg_version = _binary_version(ffmpeg["_path"], ["-version"]) if ffmpeg_ok else ""
    ffprobe_version = _binary_version(ffprobe["_path"], ["-version"]) if ffprobe_ok else ""
    ffmpeg_kit_ok = bool(ffmpeg_kit["available"]
                         and _binary_version(ffmpeg_kit["_path"], ["-version"]))
    ffprobe_kit_ok = bool(ffprobe_kit["available"]
                          and _binary_version(ffprobe_kit["_path"], ["-version"]))
    if ffmpeg_ok and ffmpeg_version:
        add("optional.ffmpeg", "optional", "ok", "FFMPEG_OK", "ffmpeg " + ffmpeg_version)
    elif ffmpeg_ok:
        add("optional.ffmpeg", "optional", "warning", "FFMPEG_VERSION_UNKNOWN",
            "ffmpeg 存在但无法确认版本/执行；视频抽帧/dHash/拼图可能不可用")
    else:
        add("optional.ffmpeg", "optional", "warning", "FFMPEG_MISSING",
            ffmpeg.get("reason", "缺少 ffmpeg") + "：视频抽帧/dHash/拼图不可用")
    if ffprobe_ok and ffprobe_version:
        add("optional.ffprobe", "optional", "ok", "FFPROBE_OK",
            "ffprobe " + ffprobe_version)
    elif ffprobe_ok:
        add("optional.ffprobe", "optional", "warning", "FFPROBE_VERSION_UNKNOWN",
            "ffprobe 存在但无法确认版本/执行；媒体宽高/时长元数据可能不可用")
    else:
        add("optional.ffprobe", "optional", "warning", "FFPROBE_MISSING",
            ffprobe.get("reason", "缺少 ffprobe") + "：媒体宽高/时长元数据不可用")

    browser = _detect_browser(source_env)
    browser_ok = bool(browser["available"])
    if browser_ok:
        add("optional.browser", "optional", "ok", "BROWSER_OK",
            "浏览器 " + str(browser.get("binary") or "已找到") + " 可用于 Lens 批处理")
    else:
        add("optional.browser", "optional", "warning", "BROWSER_MISSING",
            browser.get("reason", "缺少浏览器")
            + "；Yandex/SauceNAO 在 research_kit 脚本存在时仍可用")

    add("optional.sidecar", "optional", "warning", "SIDECAR_UNVERIFIED",
        "工具端无法确认 Lens sidecar 运行状态；需服务端 research.enabled=true 且 sidecar 可用，"
        "缺失时 /research/lens 返回 503，不能据此判定作者/作品不存在")

    lens_ready = (research_kit and kit_scripts["lens_batch.mjs"]
                  and bool(node_kit["available"]) and kit_major >= 24 and browser_ok)
    media_ready = (research_kit and kit_scripts["media_probe.py"]
                   and ffmpeg_kit_ok and ffprobe_kit_ok)
    components = {
        "lensBatch": {
            "status": "available" if lens_ready else ("partial" if research_kit else "unavailable"),
            "reason": "" if lens_ready else
                      "需要 research_kit/lens_batch.mjs、Node 24+"
                      "（QIMENG_RESEARCH_KIT_NODE 或 PATH）与 Edge/Chrome/Chromium",
        },
        "mediaProbe": {
            "status": "available" if media_ready else ("partial" if research_kit else "unavailable"),
            "reason": "" if media_ready else
                      "需要 research_kit/media_probe.py 与 ffmpeg/ffprobe"
                      "（QIMENG_RESEARCH_KIT_FFMPEG/_FFPROBE 或 PATH）",
        },
        "dhashCompare": {
            "status": ("available" if research_kit and kit_scripts["dhash_compare.py"]
                       and ffmpeg_kit_ok else "unavailable"),
            "reason": ("" if research_kit and kit_scripts["dhash_compare.py"]
                       and ffmpeg_kit_ok else
                       "需要 research_kit/dhash_compare.py 与 ffmpeg"
                       "（QIMENG_RESEARCH_KIT_FFMPEG 或 PATH）"),
        },
        "avatarFetch": {
            "status": "available" if research_kit and kit_scripts["avatar_fetch.py"] else "unavailable",
            "reason": ("" if research_kit and kit_scripts["avatar_fetch.py"] else
                       "需要 research_kit/avatar_fetch.py；--to-jpeg 另需 ffmpeg"),
        },
        "yandexCbir": {
            "status": "available" if research_kit and kit_scripts["yandex_cbir.py"] else "unavailable",
            "reason": ("" if research_kit and kit_scripts["yandex_cbir.py"] else
                       "需要 research_kit/yandex_cbir.py（Python 标准库）"),
        },
        "saucenaoBatch": {
            "status": ("available" if research_kit and kit_scripts["saucenao_batch.py"]
                       else "unavailable"),
            "reason": ("" if research_kit and kit_scripts["saucenao_batch.py"] else
                       "需要 research_kit/saucenao_batch.py（Python 标准库）"),
        },
        "authorProbe": {
            "status": ("available" if research_kit and kit_scripts["fxtwitter_probe.py"]
                       and kit_scripts["kemono_probe.py"] else "unavailable"),
            "reason": ("" if research_kit and kit_scripts["fxtwitter_probe.py"]
                       and kit_scripts["kemono_probe.py"] else
                       "需要 research_kit 的 fxtwitter_probe.py 与 kemono_probe.py"),
        },
        "imagePipeline": {
            "status": ("available" if research_kit and kit_scripts["run_pipeline.py"]
                       else "unavailable"),
            "reason": ("" if research_kit and kit_scripts["run_pipeline.py"] else
                       "需要 research_kit/run_pipeline.py；依赖可用性仍按各阶段检查"),
        },
    }
    local_available = all(item["status"] == "available" for item in components.values())
    capabilities = {
        "api": {
            "status": "configured" if api_ok else "unavailable",
            "reason": "" if api_ok else "缺少或非法的 QIMENG_API_BASE（或 QIMENG_RUNTIME_ENDPOINT_FILE）/ QIMENG_API_TOKEN",
        },
        "research.local": {
            "status": ("available" if local_available
                       else "partial" if research_kit else "unavailable"),
            "components": components,
        },
        "research.lens.api": {
            "status": "unverified",
            "reason": ("需服务端 research.enabled=true 且本机 sidecar 可用；"
                       "recipe 的 lens 能力还需 QIMENG_AI_LENS_ENABLED=1；工具端不伪装可用"),
        },
    }

    online_report = None
    exit_code = 2 if any(item["class"] == "base" and item["status"] == "error" for item in checks) else 0
    if online:
        if not api_ok:
            online_report = {"attempted": False, "reason": "API 基础配置缺失或非法"}
        else:
            online_report = {}
            for name, path in (("healthz", "/api/v1/healthz"), ("readyz", "/api/v1/readyz")):
                result = _online_get(resolved_base, token_value, path)
                online_report[name] = result
                if result["ok"]:
                    add("online." + name, "online", "ok", "ONLINE_OK",
                        f"{name} 返回 HTTP {result['status']}（{result['latencyMs']} ms）")
                else:
                    status_text = ("HTTP " + str(result["status"])) if result.get("status") else result.get("error") or "不可达"
                    add("online." + name, "online", "error", "ONLINE_FAILED",
                        f"{name} 检查失败：{status_text}")
            if any(not item["ok"] for key, item in online_report.items()
                   if key in ("healthz", "readyz")):
                if exit_code == 0:
                    exit_code = 1
                capabilities["api"]["status"] = "unreachable"
                capabilities["api"]["reason"] = "healthz/readyz 未通过"
            else:
                capabilities["api"]["status"] = "reachable"
                capabilities["api"]["reason"] = ""
    return _doctor_report(mode, checks, capabilities, online_report, exit_code)


def _doctor_report(mode: str, checks: list[dict], capabilities: dict,
                   online: dict | None, exit_code: int) -> dict:
    return {
        "schemaVersion": 1,
        "mode": mode,
        "ok": exit_code == 0,
        "exitCode": exit_code,
        "checks": checks,
        "capabilities": capabilities,
        "online": online,
    }


def render_doctor(report: dict) -> str:
    markers = {"ok": "[通过]", "warning": "[警告]", "error": "[错误]", "unknown": "[未知]"}
    lines = [
        "AI 工具包诊断（" + ("发布物" if report.get("mode") == "bundle" else "仓库源") + "）："
        + ("通过" if report.get("ok") else "存在问题")
    ]
    for check in report.get("checks") or []:
        if not isinstance(check, dict):
            continue
        lines.append(markers.get(check.get("status"), "[未知]") + " " + str(check.get("message") or ""))
    capabilities = report.get("capabilities") or {}
    if capabilities:
        lines.append("能力状态：")
        for name in sorted(capabilities):
            entry = capabilities[name]
            if isinstance(entry, dict):
                reason = entry.get("reason")
                lines.append("- " + name + "：" + str(entry.get("status") or "unknown")
                             + (("（" + str(reason) + "）") if reason else ""))
                components = entry.get("components")
                if isinstance(components, dict):
                    for component in sorted(components):
                        detail = components[component]
                        if isinstance(detail, dict):
                            component_reason = detail.get("reason")
                            lines.append("  - " + component + "："
                                         + str(detail.get("status") or "unknown")
                                         + (("（" + str(component_reason) + "）")
                                            if component_reason else ""))
    online = report.get("online")
    if online:
        for name in ("healthz", "readyz"):
            entry = online.get(name)
            if isinstance(entry, dict):
                lines.append("- online." + name + "：" + str(entry.get("status") or entry.get("error") or "unknown"))
    lines.append("退出码：" + str(report.get("exitCode")))
    return "\n".join(lines) + "\n"
