"""抽象路径与环境变量只读解析（零硬编码本机路径、UUID 与密钥）。

设计红线（Phase 5 D-18）：
- 本模块只声明环境变量名、路径类型与脱敏自检逻辑，绝不含任何真实本机路径、
  库 UUID、私人账号或 Cookie/Token 默认值；
- describe_env_status() 仅返回 {envVar, configured, exists, kind, hint?}，
  绝不回显环境变量原文、真实绝对路径、Cookie 或密钥内容；
- 缺配或路径不存在时返回清晰中文提示，明确告知应配置哪个环境变量名。
"""
from __future__ import annotations

import os
from dataclasses import dataclass
from pathlib import Path

from . import errors, fileref

# 推特/X 归档相关环境变量
ENV_TWITTER_COOKIES_FILE = "QIMENG_TWITTER_COOKIES_FILE"
ENV_TWITTER_REGISTRY_FILE = "QIMENG_TWITTER_REGISTRY_FILE"
ENV_TWITTER_STAGE_DIR = "QIMENG_TWITTER_STAGE_DIR"

# 外部拾光 TG 机器人待整理区相关环境变量
ENV_TG_INBOX_DIR = "QIMENG_TG_INBOX_DIR"
ENV_TG_STAGING_DIR = "QIMENG_TG_STAGING_DIR"
ENV_SHIGUANG_BOT_ROOT = "SHIGUANG_BOT_ROOT"

# 未建库独立 AV 媒体库与逻辑存储根环境变量
ENV_AV_LIBRARY_DIR = "QIMENG_AV_LIBRARY_DIR"
ENV_AI_STORAGE_ROOTS = "QIMENG_AI_STORAGE_ROOTS"
ENV_AI_STORAGES = fileref.STORAGES_ENV  # "QIMENG_AI_STORAGES"

# 可选运行时端点发现文件（配合端口自动回退）
ENV_RUNTIME_ENDPOINT_FILE = "QIMENG_RUNTIME_ENDPOINT_FILE"


@dataclass(frozen=True)
class EnvPathSpec:
    env_var: str
    kind: str  # "file" | "dir" | "roots"
    group: str  # "api" | "twitter" | "tg" | "av" | "storage"
    purpose: str
    secret: bool = False


ENV_PATH_SPECS: tuple[EnvPathSpec, ...] = (
    EnvPathSpec(
        env_var=ENV_RUNTIME_ENDPOINT_FILE,
        kind="file",
        group="api",
        purpose="Go 服务端 runtime-endpoint.json（可选，供 QIMENG_API_BASE 未设或为 auto 时自动发现回环端口）",
    ),
    EnvPathSpec(
        env_var=ENV_TWITTER_COOKIES_FILE,
        kind="file",
        group="twitter",
        purpose="X/Twitter 归档 Cookie 文件（敏感，仅本机读取）",
        secret=True,
    ),
    EnvPathSpec(
        env_var=ENV_TWITTER_REGISTRY_FILE,
        kind="file",
        group="twitter",
        purpose="X/Twitter 博主归档目标注册表文件",
    ),
    EnvPathSpec(
        env_var=ENV_TWITTER_STAGE_DIR,
        kind="dir",
        group="twitter",
        purpose="X/Twitter 待审暂存目录",
    ),
    EnvPathSpec(
        env_var=ENV_TG_INBOX_DIR,
        kind="dir",
        group="tg",
        purpose="外部 TG 机器人待整理入库区目录",
    ),
    EnvPathSpec(
        env_var=ENV_TG_STAGING_DIR,
        kind="dir",
        group="tg",
        purpose="外部 TG 大文件手动中转目录",
    ),
    EnvPathSpec(
        env_var=ENV_SHIGUANG_BOT_ROOT,
        kind="dir",
        group="tg",
        purpose="外部拾光 TG 机器人工作根目录（松耦合对接）",
    ),
    EnvPathSpec(
        env_var=ENV_AV_LIBRARY_DIR,
        kind="dir",
        group="av",
        purpose="未建库独立 AV 媒体目录",
    ),
    EnvPathSpec(
        env_var=ENV_AI_STORAGES,
        kind="roots",
        group="storage",
        purpose="本地逻辑存储根映射（id=path;...，供 files.browse 与 asset.ingest 使用）",
    ),
    EnvPathSpec(
        env_var=ENV_AI_STORAGE_ROOTS,
        kind="roots",
        group="storage",
        purpose="可选兼容存储根列表环境变量（建议优先配置 QIMENG_AI_STORAGES）",
    ),
)

_SPEC_BY_VAR = {spec.env_var: spec for spec in ENV_PATH_SPECS}


def _env_source(env) -> dict:
    return dict(os.environ if env is None else env)


def _check_path_exists(raw: str, kind: str) -> bool:
    candidate = Path(raw)
    if not candidate.is_absolute():
        return False
    try:
        if kind == "file":
            return candidate.is_file()
        if kind == "dir":
            return candidate.is_dir()
    except OSError:
        return False
    return False


def _describe_roots(raw: str, env_var: str, env: dict) -> tuple[bool, bool, str]:
    """脱敏检查逻辑存储根配置：只返回 configured/exists，绝不回显路径原文。"""
    if env_var == ENV_AI_STORAGES:
        if not raw:
            return False, False, f"未配置 {env_var}，如需浏览本机目录或本机入库请配置逻辑存储根"
        try:
            roots = fileref.storages(env)
        except errors.ToolError:
            return True, False, f"{env_var} 配置格式无效，请检查 id=绝对路径 映射"
        if not roots:
            return False, False, f"未配置 {env_var}"
        all_exist = all(path.is_dir() for path in roots.values())
        if not all_exist:
            return True, False, f"{env_var} 中存在不可访问或不存在的目录（已脱敏）"
        return True, True, ""
    # QIMENG_AI_STORAGE_ROOTS：支持逗号/分号分隔路径列表或 id=path
    if not raw:
        return False, False, ""
    parts = [item.strip() for item in raw.replace(";", ",").split(",") if item.strip()]
    if not parts:
        return False, False, ""
    paths = [item.split("=", 1)[1].strip() if "=" in item else item for item in parts]
    all_exist = all(_check_path_exists(item, "dir") for item in paths)
    hint = "" if all_exist else f"{env_var} 中存在不存在或非绝对路径的目录（已脱敏）"
    return True, all_exist, hint


def describe_env_status(env=None, *, group: str | None = None) -> list[dict]:
    """返回脱敏后的环境变量状态清单，绝不回显真实路径、Cookie 或密钥原文。"""
    source = _env_source(env)
    items: list[dict] = []
    for spec in ENV_PATH_SPECS:
        if group and spec.group != group:
            continue
        raw = str(source.get(spec.env_var, "") or "").strip()
        if spec.kind == "roots":
            configured, exists, hint = _describe_roots(raw, spec.env_var, source)
        else:
            configured = bool(raw)
            exists = _check_path_exists(raw, spec.kind) if configured else False
            if not configured:
                hint = f"未配置 {spec.env_var}（{spec.purpose}），使用对应场景前请先在本机环境配置该变量"
            elif not exists:
                kind_label = "文件" if spec.kind == "file" else "目录"
                hint = f"{spec.env_var} 已配置但目标{kind_label}不存在或非绝对路径，请检查本机配置"
            else:
                hint = ""
        entry = {
            "envVar": spec.env_var,
            "configured": configured,
            "exists": exists,
            "kind": spec.kind,
        }
        if hint:
            entry["hint"] = hint
        items.append(entry)
    return items


def describe_twitter_status(env=None) -> dict:
    """推特归档相关环境变量脱敏状态汇总（供 twitter.archive status 与健康检查复用）。"""
    items = describe_env_status(env, group="twitter")
    by_var = {item["envVar"]: item for item in items}
    cookies = by_var.get(ENV_TWITTER_COOKIES_FILE, {})
    stage = by_var.get(ENV_TWITTER_STAGE_DIR, {})
    ready = bool(cookies.get("exists") and stage.get("exists"))
    missing = [item["envVar"] for item in items if not item["configured"]]
    return {
        "ready": ready,
        "envStatus": items,
        "missingEnvVars": missing,
    }


def resolve_env_path(env_var: str, env=None, *, must_exist: bool = False) -> Path:
    """按环境变量名只读解析绝对路径；失败时仅报变量名，绝不回显路径或敏感值。"""
    spec = _SPEC_BY_VAR.get(env_var)
    if spec is None or spec.kind == "roots":
        raise errors.invalid_input(f"未知或非单路径环境变量：{env_var}")
    source = _env_source(env)
    raw = str(source.get(env_var, "") or "").strip()
    if not raw:
        raise errors.configuration_error(
            f"缺少环境变量 {env_var}（{spec.purpose}），请先在本机环境配置后再试。",
            mutation_rejected=True,
        )
    if any(ord(ch) < 32 for ch in raw):
        raise errors.configuration_error(
            f"环境变量 {env_var} 包含非法控制字符，请修正本机配置。",
            mutation_rejected=True,
        )
    candidate = Path(raw)
    if not candidate.is_absolute():
        raise errors.configuration_error(
            f"环境变量 {env_var} 必须是绝对路径，请修正本机配置。",
            mutation_rejected=True,
        )
    if ".." in candidate.parts:
        raise errors.path_unsafe(f"环境变量 {env_var} 不能包含 .. 路径段")
    resolved = candidate.resolve(strict=False)
    if must_exist and not _check_path_exists(str(resolved), spec.kind):
        kind_label = "文件" if spec.kind == "file" else "目录"
        raise errors.configuration_error(
            f"环境变量 {env_var} 指向的{kind_label}不存在或不可访问，请检查本机路径配置。",
            mutation_rejected=True,
        )
    return resolved
