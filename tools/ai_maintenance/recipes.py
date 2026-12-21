"""可执行 recipe：任务卡、能力核对、逐步执行、断点续跑与产物落盘。

实现按无环 Facade 拆分：
- ``recipes_primitives.py``：原语实现、策略声明与 ``RunContext``；
- ``recipes_validate.py``：recipe 加载、结构/权限校验与模板条件求值；
- 本模块保留运行时执行、摘要裁剪、任务卡与完整公共/测试兼容导出。

用法：
  python -X utf8 tools/ai_maintenance/cli.py task author.discover
  python -X utf8 tools/ai_maintenance/cli.py run author.discover --input-file in.json
  python -X utf8 tools/ai_maintenance/cli.py run author.discover --state-dir runs/xxx --yes
"""
from __future__ import annotations

import hashlib
import json
import os
import re
import secrets
import time
from pathlib import Path
from typing import Any

from . import (errors, execution, fileref, media_primitives, pathguard, plans,
               recipes_primitives as _primitives,
               recipes_validate as _validate, registry, safefile, schema,
               targets)

RECIPE_SCHEMA_VERSION = _validate.RECIPE_SCHEMA_VERSION
RECIPE_ENGINE_VERSION = "1.1.0"
RECIPE_DIR = _validate.RECIPE_DIR
MAX_SUMMARY_CHARS = 2000
MAX_STEP_OUTPUT_BYTES = 8 << 20
_ID_RE = _validate._ID_RE
_STEP_ID_RE = _validate._STEP_ID_RE
_KNOWN_CAPABILITIES = _validate._KNOWN_CAPABILITIES

# Facade 透传：原语与策略声明
RecipeError = _primitives.RecipeError
RecipeInputError = _primitives.RecipeInputError
RunContext = _primitives.RunContext
_ctx_env = _primitives._ctx_env
_input_path = _primitives._input_path
_local_file = _primitives._local_file
_local_dir = _primitives._local_dir
_primitive_media_scan = _primitives._primitive_media_scan
_primitive_media_probe = _primitives._primitive_media_probe
_primitive_media_fingerprint = _primitives._primitive_media_fingerprint
_primitive_media_contact_sheet = _primitives._primitive_media_contact_sheet
_primitive_file_hash = _primitives._primitive_file_hash
_transfer_target = _primitives._transfer_target
_SameFileError = _primitives._SameFileError
_VerifyError = _primitives._VerifyError
_same_file_content = _primitives._same_file_content
_target_sha256 = _primitives._target_sha256
_transfer_view = _primitives._transfer_view
_copy_to_temp = _primitives._copy_to_temp
_primitive_select_first = _primitives._primitive_select_first
PrimitiveSpec = _primitives.PrimitiveSpec
PRIMITIVE_SPECS = _primitives.PRIMITIVE_SPECS
PRIMITIVE_SUMMARY = _primitives.PRIMITIVE_SUMMARY
effective_primitive_spec = _primitives.effective_primitive_spec
_step_permission = _primitives._step_permission


def _primitive_media_transfer(payload: dict, ctx: RunContext) -> dict:
    # 委派 Facade 当前的 _copy_to_temp，兼容既有单测 patch(recipes, "_copy_to_temp")。
    return _primitives._primitive_media_transfer(payload, ctx, copy_to_temp=_copy_to_temp)


PRIMITIVES = {**_primitives.PRIMITIVES, "media.transfer": _primitive_media_transfer}

# Facade 透传：加载、校验与模板条件求值
_read_json = _validate._read_json
recipe_dir = _validate.recipe_dir
list_recipes = _validate.list_recipes
get_recipe = _validate.get_recipe
_collect_step_refs = _validate._collect_step_refs
_fill_defaults = _validate._fill_defaults
validate_recipe = _validate.validate_recipe
_known_permissions = _validate._known_permissions
_input_lookup = _validate._input_lookup
_condition_permission_state = _validate._condition_permission_state
_required_step_permissions = _validate._required_step_permissions
_validate_condition = _validate._validate_condition
_lookup = _validate._lookup
_resolve_reference = _validate._resolve_reference
resolve_value = _validate.resolve_value
_resolve_step_input = _validate._resolve_step_input
evaluate_condition = _validate.evaluate_condition


# --------------------------------------------------------------------------- #
# 状态与摘要
# --------------------------------------------------------------------------- #

def _now() -> str:
    return time.strftime("%Y-%m-%dT%H:%M:%SZ", time.gmtime())


def _write_json_atomic(path: Path, value) -> None:
    path.parent.mkdir(parents=True, exist_ok=True)
    temporary = path.with_name(path.name + ".tmp-" + str(os.getpid()))
    with temporary.open("w", encoding="utf-8") as handle:
        json.dump(value, handle, ensure_ascii=False, indent=2, sort_keys=True)
    os.replace(temporary, path)


def _clip(value, limit: int = 300):
    if isinstance(value, str):
        return value if len(value) <= limit else value[:limit] + f"…（省略 {len(value) - limit} 字符）"
    if isinstance(value, (int, float, bool)) or value is None:
        return value
    if isinstance(value, list):
        return [_clip(item, limit) for item in value[:3]] + (
            [f"…（省略 {len(value) - 3} 项）"] if len(value) > 3 else [])
    if isinstance(value, dict):
        items = list(value.items())
        result = {key: _clip(item, limit) for key, item in items[:12]}
        if len(items) > 12:
            result["_truncated"] = True
            result["_omittedKeys"] = len(items) - 12
        return result
    text = str(value)
    return text if len(text) <= limit else text[:limit] + f"…（省略 {len(text) - limit} 字符）"


def summarize_output(value) -> dict:
    if isinstance(value, list):
        return {"kind": "list", "count": len(value),
                "sample": [_pick_summary(item) for item in value[:3]]}
    if isinstance(value, dict):
        return _pick_summary(value)
    return {"kind": type(value).__name__, "value": _clip(value)}


def _pick_summary(value: dict) -> dict:
    keys = ("status", "error", "errorCode", "code", "message", "summary", "count",
            "totalCount", "totalMatched", "returned", "nextCursor", "platformVersion",
            "toolContractVersion", "rulepackVersion", "planVersion", "planRef", "resultRef",
            "truncated", "matchCount", "items",
            "authorId", "id", "displayName", "revision", "plan", "diagnostics",
            "applied", "artifacts", "sheets", "pushed", "failed", "bytes",
            "frames", "dimensions", "durationMs", "dhashStatus", "missing",
            "capabilities", "target", "next")
    result = {}
    for key in keys:
        if key in value:
            result[key] = _clip(value[key])
    if not result:
        items = list(value.items())
        result = {key: _clip(item) for key, item in items[:8]}
        if len(items) > 8:
            result["_truncated"] = True
            result["_omittedKeys"] = len(items) - 8
    encoded = json.dumps(result, ensure_ascii=False)
    if len(encoded) > MAX_SUMMARY_CHARS:
        # Keep this a structured JSON summary; never cut encoded JSON in the middle of a token.
        compact = {}
        omitted = []
        for key in ("status", "error", "errorCode", "code", "message", "summary", "count",
                    "totalCount", "totalMatched", "returned", "nextCursor", "platformVersion",
                    "toolContractVersion", "rulepackVersion", "planVersion", "planRef",
                    "resultRef", "truncated", "items", "diagnostics", "plan"):
            if key not in result:
                continue
            candidate = {**compact, key: _clip(value[key], 48)}
            if len(json.dumps(candidate, ensure_ascii=False)) <= MAX_SUMMARY_CHARS - 120:
                compact = candidate
            else:
                omitted.append(key)
        if len(encoded) > MAX_SUMMARY_CHARS:
            compact["truncated"] = True
            compact["summaryChars"] = len(encoded)
            if omitted:
                compact["omittedFields"] = omitted
        return compact
    return result


def _artifact_name(step_id: str) -> str:
    return re.sub(r"[^0-9A-Za-z._-]+", "_", step_id) + ".json"


# --------------------------------------------------------------------------- #
# 执行
# --------------------------------------------------------------------------- #

def _new_run_dir(recipe_id: str, state_dir=None, env=None) -> tuple[Path, bool]:
    """返回 (运行目录, 是否需要把该目录登记为本次运行的写根)。

    显式 ``--state-dir`` 是操作者提供的运行目录（不是模型输入）：未配置授权根时
    允许使用，但会仅把该目录追加为本进程运行的写根；仓库源码树仍拒绝。
    """
    if state_dir:
        try:
            return pathguard.resolve_local_path(str(state_dir), env=env, must_exist=False,
                                                kind="stateDir", mode="write"), False
        except errors.ToolError as exc:
            if exc.code != "PATH_NOT_AUTHORIZED":
                raise
            candidate = Path(str(state_dir))
            if not candidate.is_absolute() or any(ord(ch) < 32 for ch in str(state_dir)):
                raise
            return candidate.resolve(strict=False), True
    stamp = time.strftime("%Y%m%d-%H%M%S")
    return (pathguard.BUILD_ROOT / "ai-maintenance" / "runs" /
            f"{recipe_id}-{stamp}-{secrets.token_hex(3)}"), False


def _env_with_root(env: dict, env_name: str, root: Path) -> dict:
    merged = dict(env)
    existing = merged.get(env_name, "")
    merged[env_name] = (existing + ";" if existing else "") + str(root)
    return merged


def _load_state(run_dir: Path) -> dict | None:
    path = run_dir / "state.json"
    if not path.is_file():
        return None
    try:
        with path.open("r", encoding="utf-8") as handle:
            state = json.load(handle)
    except (OSError, ValueError) as exc:
        raise RecipeError("运行状态不可读：" + str(exc), code="RECIPE_STATE") from None
    if not isinstance(state, dict):
        raise RecipeError("运行状态不是对象", code="RECIPE_STATE")
    return state


def _load_output(run_dir: Path, step: dict) -> Any:
    artifact = step.get("artifact")
    if not artifact:
        return None
    path = run_dir / "artifacts" / artifact
    try:
        with path.open("r", encoding="utf-8") as handle:
            return json.load(handle)
    except (OSError, ValueError):
        raise RecipeError("步骤产物不可读：" + str(artifact), code="RECIPE_STATE") from None


def _tool_output(result):
    # execution.execute_tool 返回 (spec, result)
    if isinstance(result, tuple) and len(result) == 2:
        return result[1]
    return result


def _run_step(step: dict, recipe: dict, ctx: RunContext, inputs: dict,
              outputs: dict, config, confirm: bool,
              gate_confirmed: bool = False, *, payload=None,
              authorized: bool | None = None, previous_output=None) -> Any:
    if step.get("gate"):
        if not confirm:
            raise RecipeError(
                step.get("message") or "需要人工确认后才能继续",
                code="RECIPE_CONFIRMATION_REQUIRED",
                details={"step": step["id"], "gate": step.get("message", "")},
            )
        return {"status": "confirmed", "step": step["id"]}
    if payload is None:
        payload = _resolve_step_input(
            step.get("input") or {}, inputs, outputs, ctx,
            omit_none_refs="tool" in step,
        )
    if not isinstance(payload, dict):
        raise RecipeError("步骤输入解析后不是对象", code="RECIPE_INVALID")
    allowed = gate_confirmed if authorized is None else authorized
    if "tool" in step:
        if step.get("confirm") and allowed:
            payload = dict(payload)
            payload["confirm"] = True
        _spec, result = execution.execute_tool(step["tool"], payload, env=ctx.env,
                                               config=config)
        # partial/failed 由 run_recipe 统一记录产物并停止；这里不丢结果。
        return _tool_output(result)
    primitive_spec = effective_primitive_spec(step["primitive"], payload)
    if ctx.resuming and step["primitive"] == "media.transfer":
        # 恢复执行时允许“目标已存在且内容一致”按 alreadyPresent 跳过；默认调用不变。
        payload = dict(payload)
        payload.setdefault("allowIdenticalReuse", True)
    primitive = PRIMITIVES[step["primitive"]]

    def operation(mark_started):
        denial = execution.policy_denial(primitive_spec, config)
        if denial:
            denied = execution.policy_denied_error(primitive_spec, config)
            if denied is not None:
                raise denied
            raise errors.tool_disabled(primitive_spec.id, denial)
        if primitive_spec.side_effects and primitive_spec.requires_confirmation \
                and not allowed:
            raise RecipeError(
                f"原语 {primitive_spec.id} 有副作用，必须先通过授权到本步骤的人工门禁",
                code="RECIPE_CONFIRMATION_REQUIRED",
                details={"step": step["id"], "primitive": primitive_spec.id},
            )
        execution.task_controls.authorize(primitive_spec, payload, ctx.env)
        mark_started()
        try:
            return primitive(payload, ctx)
        except (RecipeError, errors.ToolError):
            raise
        except Exception as exc:
            raise RecipeError(
                "原语执行失败：" + type(exc).__name__,
                code=str(getattr(exc, "code", "") or "RECIPE_STEP_FAILED"),
                details={"step": step["id"], "error": type(exc).__name__},
            ) from None

    return execution.controlled_action(
        primitive_spec.id, payload, operation,
        env=ctx.env, config=config, side_effects=primitive_spec.side_effects)


def _step_version(step: dict) -> str:
    """步骤绑定的实现版本：工具取 ToolSpec.version，原语取 PrimitiveSpec.version。"""
    if "tool" in step:
        spec = registry.get(step["tool"])
        return spec.version if spec is not None else ""
    if "primitive" in step:
        primitive = PRIMITIVE_SPECS.get(step["primitive"])
        return primitive.version if primitive is not None else ""
    return ""


def _step_side_effects(step: dict, payload=None) -> bool:
    """步骤是否可能写盘/写设备；含 frames 的 media.probe 按写操作计算。"""
    if step.get("gate"):
        return False
    if "tool" in step:
        spec = registry.get(step["tool"])
        if spec is None:
            return False
        if isinstance(payload, dict) and payload.get("dryRun") is True:
            return False
        _perm, read_only, side_effects, _net = registry.effective_policy(spec, payload)
        return bool(side_effects or not read_only)
    primitive_id = step.get("primitive")
    spec = PRIMITIVE_SPECS.get(primitive_id)
    if spec is None:
        return False
    if primitive_id == "media.probe":
        if isinstance(payload, dict):
            return bool(payload.get("frames"))
        return isinstance(step.get("input"), dict) and "frames" in step["input"]
    return bool(spec.side_effects or not spec.read_only)


def _gate_scope(recipe: dict, gate_index: int) -> list[str]:
    """门禁授权的具体步骤：显式 authorizes，或到下一道 gate 之前的步骤。"""
    steps = recipe["steps"]
    gate = steps[gate_index]
    explicit = gate.get("authorizes")
    if isinstance(explicit, list):
        return [item for item in explicit if isinstance(item, str)]
    scope: list[str] = []
    for step in steps[gate_index + 1:]:
        if step.get("gate"):
            break
        step_id = step.get("id")
        if isinstance(step_id, str):
            scope.append(step_id)
    return scope


def _gate_scope_index(recipe: dict) -> dict[str, list[str]]:
    return {step["id"]: _gate_scope(recipe, index)
            for index, step in enumerate(recipe["steps"]) if step.get("gate")}


def _verify_completed_artifacts(run_dir: Path, state: dict) -> None:
    """恢复前逐个校验已完成/部分完成/失败步骤产物的存在、bytes 和 sha256。"""
    for step_id, record in (state.get("steps") or {}).items():
        if not isinstance(record, dict) or record.get("status") not in (
                "ok", "partial", "failed"):
            continue
        artifact = record.get("artifact")
        if not artifact:
            if record.get("status") == "ok":
                raise errors.recipe_artifact_tampered(
                    step_id, {"reason": "missing_artifact_name"})
            continue
        path = run_dir / "artifacts" / str(artifact)
        try:
            raw = path.read_bytes()
        except OSError:
            raise errors.recipe_artifact_tampered(
                step_id, {"reason": "artifact_missing", "artifact": str(artifact)}) from None
        expected_bytes = record.get("bytes")
        expected_sha = record.get("sha256")
        # 旧版运行状态的 bytes/sha256 基于 compact JSON，与落盘文件不一致；
        # 只有新格式（记录存在顶层 bytes）才校验 bytes+sha，旧状态只校验存在性。
        if expected_bytes is None:
            continue
        if len(raw) != int(expected_bytes):
            raise errors.recipe_artifact_tampered(
                step_id, {"reason": "bytes_mismatch", "artifact": str(artifact),
                          "expectedBytes": expected_bytes, "actualBytes": len(raw)})
        if expected_sha:
            actual_sha = hashlib.sha256(raw).hexdigest()
            if actual_sha != expected_sha:
                raise errors.recipe_artifact_tampered(
                    step_id, {"reason": "sha256_mismatch", "artifact": str(artifact),
                              "expectedSha256": expected_sha, "actualSha256": actual_sha})


def _legacy_artifact_state(state: dict) -> bool:
    """旧版 state 的 bytes/sha256 基准与落盘文件不一致；只做存在性校验。"""
    for record in (state.get("steps") or {}).values():
        if isinstance(record, dict) and record.get("status") == "ok" \
                and record.get("bytes") is None:
            return True
    return False


_PRE_EXECUTION_ERRORS = frozenset({
    "TOOL_DISABLED", "PERMISSION_DENIED", "NOT_CONFIRMED",
    "RECIPE_CONFIRMATION_REQUIRED", "TOOL_NOT_IMPLEMENTED",
    "CAPABILITY_UNAVAILABLE", "CAPABILITY_INCOMPATIBLE",
})


def _mark_pre_execution_failure(state: dict, recipe: dict, code: str,
                                message: str) -> None:
    """把“执行前就被拒绝”的 running 步骤标为 failed，避免恢复时误判不确定。

    只覆盖统一执行器/原语策略在进入 handler 之前抛出的错误；handler 内部
    失败仍保留 running，由恢复流程按 RECIPE_STEP_UNCERTAIN 要求人工回读。
    """
    if code not in _PRE_EXECUTION_ERRORS:
        return
    for step in recipe["steps"]:
        record = (state.get("steps") or {}).get(step["id"]) or {}
        if record.get("status") != "running":
            continue
        record["status"] = "failed"
        record["sideEffects"] = False
        record["finishedAt"] = _now()
        record["error"] = {"code": code, "message": message}
        state["steps"][step["id"]] = record


def _step_counts(output) -> dict:
    """把常见列表字段转成计数，便于恢复时快速区分已完成/失败项。"""
    if not isinstance(output, dict):
        return {}
    counts = {}
    for key in ("copied", "failed", "pushed", "sheets", "files", "items"):
        value = output.get(key)
        if isinstance(value, list):
            counts[key] = len(value)
    return counts


def _record_step_result(state: dict, run_dir: Path, step: dict, output,
                        previous_record: dict, artifacts: list,
                        *, status: str = "ok", extra: dict | None = None) -> dict:
    """把步骤结果（含 partial/failed）落盘为 artifact 并更新 state。"""
    step_id = step["id"]
    artifact = _artifact_name(step_id)
    artifact_path = run_dir / "artifacts" / artifact
    encoded = json.dumps(output, ensure_ascii=False)
    if len(encoded.encode("utf-8")) > MAX_STEP_OUTPUT_BYTES:
        raise RecipeError("步骤产物超过上限，停止运行", code="RECIPE_OUTPUT_TOO_LARGE",
                          details={"step": step_id})
    _write_json_atomic(artifact_path, output)
    artifact_bytes = artifact_path.read_bytes()
    artifact_sha = hashlib.sha256(artifact_bytes).hexdigest()
    entry = {
        "step": step_id,
        "path": str(artifact_path),
        "sha256": artifact_sha,
        "bytes": len(artifact_bytes),
    }
    artifacts.append(entry)
    record_payload = {
        "status": status,
        "startedAt": previous_record.get("startedAt") or _now(),
        "finishedAt": _now(),
        "summary": summarize_output(output),
        "artifact": artifact,
        "sha256": artifact_sha,
        "bytes": len(artifact_bytes),
        "artifacts": [entry],
        "counts": _step_counts(output),
    }
    if extra:
        record_payload.update(extra)
    if "tool" in step:
        tool_spec = registry.get(step["tool"])
        if tool_spec is not None:
            record_payload["toolVersion"] = tool_spec.version
    elif "primitive" in step:
        primitive_spec = PRIMITIVE_SPECS.get(step["primitive"])
        if primitive_spec is not None:
            record_payload["primitiveVersion"] = primitive_spec.version
    state["steps"][step_id] = record_payload
    state["updatedAt"] = _now()
    _write_json_atomic(run_dir / "state.json", state)
    return record_payload


def run_recipe(recipe_id: str, inputs=None, *, env=None, state_dir=None,
               config=None, confirm: bool = False, dry_run: bool = False,
               resume: bool = False) -> dict:
    env = dict(env or os.environ)
    recipe = get_recipe(recipe_id, env)
    inputs = dict(inputs or {})
    problems = schema.validate(inputs, recipe["inputs"])
    if problems:
        raise RecipeInputError("recipe 输入校验失败", {"problems": problems})
    inputs = _fill_defaults(inputs, recipe["inputs"])
    requires = (recipe.get("requires") if "requires" in recipe
                else targets.TARGETS[targets.target_name(env)]["defaultRequires"])
    target = targets.check(requires, env)
    if target["missing"]:
        raise RecipeError(
            "当前 target 缺少运行能力：" + ", ".join(target["missing"]),
            code="RECIPE_CAPABILITY_MISSING",
            details={"target": target["name"], "missing": target["missing"],
                     "hints": target.get("hints") or {}},
        )
    config = config or execution.load_config(env)
    required_permissions = _required_step_permissions(recipe, inputs)
    declared_permissions = recipe.get("permissions") if "permissions" in recipe else None
    if declared_permissions is not None:
        missing_declared = sorted(set(required_permissions) - set(declared_permissions or []))
        if missing_declared:
            raise RecipeError(
                "recipe.permissions 未覆盖步骤所需权限：" + ", ".join(missing_declared),
                code="RECIPE_INVALID",
                details={"missing": missing_declared,
                         "steps": {name: required_permissions[name]
                                   for name in missing_declared}},
            )
    missing_granted = sorted(set(required_permissions) - set(config.granted_permissions))
    if missing_granted:
        raise errors.permission_denied(
            "recipe:" + recipe["id"], ", ".join(missing_granted),
            sorted(config.granted_permissions))
    run_dir, add_run_root = _new_run_dir(recipe["id"], state_dir, env=env)
    if add_run_root:
        # 显式 --state-dir 由操作者提供：只把该运行目录追加为本次运行的写根。
        env = _env_with_root(env, pathguard.WRITE_ROOTS_ENV, run_dir)
        env = _env_with_root(env, pathguard.READ_ROOTS_ENV, run_dir)
    state = _load_state(run_dir) if (resume or state_dir) else None
    resuming = state is not None
    if state is None:
        state = {
            "schemaVersion": RECIPE_SCHEMA_VERSION,
            "engineVersion": RECIPE_ENGINE_VERSION,
            "runId": run_dir.name,
            "recipe": {"id": recipe["id"], "version": recipe["version"]},
            "target": target,
            "inputs": inputs,
            "toolVersions": {
                step["id"]: _step_version(step)
                for step in recipe["steps"]
                if _step_version(step)
            },
            "status": "running",
            "startedAt": _now(),
            "updatedAt": _now(),
            "steps": {},
        }
        _write_json_atomic(run_dir / "state.json", state)
    else:
        if (state.get("recipe") or {}).get("id") != recipe["id"]:
            raise RecipeError("运行状态属于其他 recipe", code="RECIPE_STATE")
        if (state.get("recipe") or {}).get("version") != recipe["version"]:
            raise RecipeError("recipe 版本已变化；请新建运行而不是续跑",
                              code="RECIPE_STATE_VERSION")
        if state.get("inputs") != inputs:
            raise RecipeError("续跑输入与首次运行不一致", code="RECIPE_STATE_INPUT")
        recorded_versions = state.get("toolVersions") or {}
        for step in recipe["steps"]:
            current = _step_version(step)
            if not current:
                continue
            record = (state.get("steps") or {}).get(step["id"]) or {}
            if record.get("status") == "ok":
                continue
            recorded = recorded_versions.get(step["id"])
            if recorded and recorded != current:
                raise RecipeError(
                    "待执行工具/原语版本已变化；请新建运行而不是续跑",
                    code="RECIPE_STATE_VERSION",
                    details={"step": step["id"],
                             "tool": step.get("tool"),
                             "primitive": step.get("primitive"),
                             "recorded": recorded, "current": current},
                )
        # 上次崩溃在副作用步骤写入中：不能直接续跑。优先用执行前记录的
        # sideEffects（含 frames 的 media.probe 等条件副作用），旧状态回退静态判断。
        for step in recipe["steps"]:
            record = (state.get("steps") or {}).get(step["id"]) or {}
            if record.get("status") != "running":
                continue
            side_effects = record.get("sideEffects")
            if side_effects is None:
                side_effects = _step_side_effects(step)
            if side_effects:
                raise errors.recipe_step_uncertain(
                    step["id"], {"recipe": recipe["id"], "runId": run_dir.name})
        _verify_completed_artifacts(run_dir, state)
    legacy_artifacts = _legacy_artifact_state(state)
    outputs: dict[str, Any] = {}
    for step_id, record in (state.get("steps") or {}).items():
        if record.get("status") == "ok":
            outputs[step_id] = _load_output(run_dir, record)
    artifacts: list[dict] = []
    ctx = RunContext(env, run_dir, capabilities=target.get("capabilities"),
                     resuming=resuming, read_only=config.read_only_mode)
    gate_scopes = _gate_scope_index(recipe)
    authorized_steps: set[str] = set()
    # 恢复时只沿用已完成 gate 的授权，并核对授权范围没有漂移。
    for step in recipe["steps"]:
        if not step.get("gate"):
            continue
        record = (state.get("steps") or {}).get(step["id"]) or {}
        if record.get("status") != "ok":
            continue
        scope = list(gate_scopes.get(step["id"], []))
        recorded_scope = record.get("authorizedSteps")
        if recorded_scope is not None and list(recorded_scope) != scope:
            raise RecipeError(
                "门禁授权范围已变化；请新建运行，不要沿用旧确认",
                code="RECIPE_STATE_VERSION",
                details={"gate": step["id"], "recorded": recorded_scope,
                         "current": scope},
            )
        authorized_steps.update(scope)
    # 一次运行只通过一个 gate：--yes 表示“本次已核对到下一个门禁”，
    # 后续步骤若再遇到门禁会再次停下，避免一次 --yes 越过多个人工审核点。
    gate_passed_this_run = False
    try:
        for _index, step in enumerate(recipe["steps"]):
            step_id = step["id"]
            record = state["steps"].get(step_id) or {}
            if record.get("status") == "ok":
                artifacts.extend(record.get("artifacts") or [])
                continue
            condition = step.get("when")
            if condition is not None and not evaluate_condition(condition, inputs, outputs, ctx):
                state["steps"][step_id] = {"status": "skipped", "updatedAt": _now()}
                # 兼容既有 recipe：条件跳过的 gate 不再构成新的审核点，其范围内
                # 的步骤沿用此前已完成 gate 的授权（例如 media.batch 无命名计划
                # 但仍要推送设备时，confirmReview 之后不要卡死 devicePush）。
                if step.get("gate") and authorized_steps:
                    authorized_steps.update(gate_scopes.get(step_id, []))
                continue
            ctx.current_step = step_id
            resolved_payload = None
            if not step.get("gate"):
                resolved_payload = _resolve_step_input(
                    step.get("input") or {}, inputs, outputs, ctx,
                    omit_none_refs="tool" in step,
                )
                if not isinstance(resolved_payload, dict):
                    raise RecipeError("步骤输入解析后不是对象", code="RECIPE_INVALID")
            previous_output = None
            if record.get("status") in ("partial", "failed") and record.get("artifact"):
                previous_output = _load_output(run_dir, record)
            state["steps"][step_id] = {
                "status": "running",
                "startedAt": _now(),
                "sideEffects": _step_side_effects(step, resolved_payload),
            }
            _write_json_atomic(run_dir / "state.json", state)
            if dry_run:
                state["steps"][step_id] = {"status": "planned", "updatedAt": _now()}
                continue
            if step.get("gate"):
                if not confirm or gate_passed_this_run:
                    raise RecipeError(
                        step.get("message") or "需要人工确认后才能继续",
                        code="RECIPE_CONFIRMATION_REQUIRED",
                        details={"step": step_id, "gate": step.get("message", "")},
                    )
                gate_passed_this_run = True
                scope = list(gate_scopes.get(step_id, []))
                authorized_steps.update(scope)
                output = {"status": "confirmed", "step": step_id,
                          "authorizedSteps": scope}
            else:
                output = _run_step(step, recipe, ctx, inputs, outputs, config,
                                   confirm, False, payload=resolved_payload,
                                   authorized=step_id in authorized_steps,
                                   previous_output=previous_output)
            outputs[step_id] = output
            result_status = output.get("status") if isinstance(output, dict) else None
            if result_status in ("partial", "failed"):
                extra = {}
                if step.get("gate"):
                    extra["authorizedSteps"] = list(output.get("authorizedSteps") or [])
                record_payload = _record_step_result(
                    state, run_dir, step, output, record, artifacts,
                    status=result_status, extra=extra)
                code = ("RECIPE_STEP_PARTIAL" if result_status == "partial"
                        else "RECIPE_STEP_FAILED")
                completed_items = output.get("copied")
                if not isinstance(completed_items, list):
                    completed_items = output.get("pushed") if isinstance(
                        output.get("pushed"), list) else []
                failed_items = output.get("failed") if isinstance(
                    output.get("failed"), list) else []
                failures = []
                for item in failed_items[:20]:
                    if not isinstance(item, dict):
                        continue
                    failures.append({
                        "code": item.get("code"),
                        "source": item.get("sourceRef") or item.get("source"),
                        "target": item.get("targetFileRef") or item.get("targetName")
                        or item.get("target"),
                    })
                state["status"] = result_status
                state["error"] = {
                    "code": code,
                    "message": "步骤部分成功，已停止后续写入" if result_status == "partial"
                    else "步骤失败，已停止后续写入",
                    "details": {
                        "step": step_id, "status": result_status,
                        "completedCount": len(completed_items),
                        "failedCount": len(failed_items),
                        "failures": failures,
                        "artifact": record_payload.get("artifact"),
                        "resume": "核对失败项后同 --state-dir 续跑；已成功项会跳过",
                    },
                }
                state["updatedAt"] = _now()
                _write_json_atomic(run_dir / "state.json", state)
                raise RecipeError(state["error"]["message"], code=code,
                                  details=state["error"]["details"])
            extra = {}
            if step.get("gate"):
                extra["authorizedSteps"] = list(output.get("authorizedSteps") or [])
            _record_step_result(state, run_dir, step, output, record, artifacts,
                                status="ok", extra=extra)
        state["status"] = "completed"
        state["finishedAt"] = _now()
        state["updatedAt"] = _now()
        _write_json_atomic(run_dir / "state.json", state)
    except RecipeError as exc:
        _mark_pre_execution_failure(state, recipe, exc.code, str(exc))
        if exc.code == "RECIPE_CONFIRMATION_REQUIRED":
            state["status"] = "awaiting_confirmation"
        elif exc.code in ("RECIPE_STEP_PARTIAL", "RECIPE_STEP_FAILED"):
            state["status"] = "partial" if exc.code == "RECIPE_STEP_PARTIAL" else "failed"
        else:
            state["status"] = "failed"
        state["error"] = {"code": exc.code, "message": str(exc), "details": exc.details}
        state["updatedAt"] = _now()
        _write_json_atomic(run_dir / "state.json", state)
        raise
    except errors.ToolError as exc:
        _mark_pre_execution_failure(state, recipe, exc.code, exc.message)
        state["status"] = "failed"
        state["error"] = {"code": exc.code, "message": exc.message,
                          "details": exc.details}
        state["updatedAt"] = _now()
        _write_json_atomic(run_dir / "state.json", state)
        raise
    return {
        "runId": run_dir.name,
        "recipe": {"id": recipe["id"], "version": recipe["version"]},
        "target": {"name": target["name"], "capabilities": target["capabilities"]},
        "status": state["status"],
        "steps": _step_list(state),
        "artifacts": artifacts,
        "artifactVerification": "existence-only" if legacy_artifacts else "bytes+sha256",
        "notices": (["旧版运行状态的产物摘要基准与落盘格式不同：本次只校验存在性；建议新建运行。"]
                    if legacy_artifacts else []),
        "runDir": str(run_dir),
        "next": _next_hint(state, recipe),
    }


def _step_list(state: dict) -> list[dict]:
    items = []
    for step_id, record in (state.get("steps") or {}).items():
        items.append({
            "id": step_id,
            "status": record.get("status"),
            "summary": record.get("summary") or {},
            "counts": record.get("counts") or {},
            "artifact": record.get("artifact"),
        })
    return items


def _next_hint(state: dict, recipe: dict) -> str:
    if state.get("status") == "awaiting_confirmation":
        return "人工核对任务卡/产物后，带 --yes 续跑同一 --state-dir 完成写入"
    if state.get("status") == "partial":
        return ("步骤部分成功，后续写入已停止；核对 artifact 的 completed/failed 项，"
                "修复失败项后同 --state-dir 续跑（已成功项会跳过）")
    if state.get("status") == "completed":
        return "按 recipe 的 readback/artifacts 核对；不要凭摘要宣称已写入"
    return "查看 state.json 的 error；修正后新建运行，不要盲改旧状态"


# --------------------------------------------------------------------------- #
# 任务卡
# --------------------------------------------------------------------------- #

def _compact_schema(value, depth: int = 0):
    if depth > 3 or not isinstance(value, dict):
        return value
    result = {}
    for key in ("type", "required", "enum", "maxLength", "maxItems", "minimum", "maximum"):
        if key in value:
            result[key] = value[key]
    if "description" in value:
        result["description"] = _clip(value["description"], 60)
    if isinstance(value.get("properties"), dict):
        result["properties"] = {name: _compact_schema(spec, depth + 1)
                                for name, spec in value["properties"].items()}
    if isinstance(value.get("items"), dict):
        result["items"] = _compact_schema(value["items"], depth + 1)
    return result


def platform_recipe(ctx, payload: dict) -> dict:
    """platform.recipe 元工具：list/show/card。"""
    action = payload.get("action")
    env = dict(getattr(ctx, "env", None) or os.environ)
    if action == "list":
        return {"recipes": list_recipes(env)}
    recipe_id = payload.get("recipeId")
    if action in ("show", "card") and not recipe_id:
        raise RecipeError("recipeId 必填", code="RECIPE_INPUT_INVALID")
    if action == "show":
        recipe = get_recipe(recipe_id, env)
        target = targets.check(recipe.get("requires") or [], env)
        return {"recipe": recipe, "target": target}
    if action == "card":
        return {"card": task_card(recipe_id, env)}
    raise RecipeError("action 必须是 list/show/card", code="RECIPE_INPUT_INVALID")


def _card_inputs(input_schema: dict) -> dict:
    properties = input_schema.get("properties") if isinstance(input_schema, dict) else {}
    required = set(input_schema.get("required") or []) if isinstance(input_schema, dict) else set()
    items = {}
    if isinstance(properties, dict):
        for name, spec in properties.items():
            spec = spec if isinstance(spec, dict) else {}
            entry = {"type": spec.get("type") or "object",
                     "required": name in required}
            if spec.get("enum"):
                entry["enum"] = spec["enum"]
            if spec.get("description"):
                entry["description"] = _clip(spec["description"], 70)
            items[name] = entry
    return {"required": sorted(required), "properties": items}


def task_card(recipe_id: str, env=None) -> dict:
    env = dict(env or os.environ)
    recipe = get_recipe(recipe_id, env)
    requires = (recipe.get("requires") if "requires" in recipe
                else targets.TARGETS[targets.target_name(env)]["defaultRequires"])
    target = targets.check(requires, env)
    steps = []
    gates = []
    for step in recipe["steps"]:
        action = (step.get("tool") or step.get("primitive") or "gate")
        if step.get("gate"):
            # The message is already carried by the corresponding step note.
            gates.append({"id": step["id"]})
        steps.append({
            "id": step["id"],
            "action": action,
            "kind": "gate" if step.get("gate") else ("tool" if step.get("tool") else "primitive"),
            "note": _clip(step.get("note") or step.get("message") or "", 80),
            "conditional": step.get("when") is not None,
            "confirm": bool(step.get("confirm") or step.get("gate")),
        })
    card = {
        "recipe": recipe["id"],
        "version": recipe["version"],
        "title": recipe["title"],
        "whenToUse": recipe["whenToUse"],
        "target": {"name": target["name"], "label": target["label"],
                   "missing": target.get("missing") or [],
                   "hints": target.get("hints") or {}},
        "requires": list(requires),
        "permissions": recipe.get("permissions") or [],
        "inputs": _card_inputs(recipe["inputs"]),
        "steps": steps,
        "gates": gates,
        "resumePolicy": ("恢复时已完成的门禁不重复要求 --yes（授权范围未变化时）；未完成的门禁仍需逐次 --yes"
                         "（一次运行只通过一个门禁）。partial/failed 只重试未完成项，已成功的 transfer 目标跳过。"),
        "artifacts": recipe.get("artifacts") or [],
        "readback": recipe.get("readback") or [],
        "commands": {
            "inspect": f"python -X utf8 tools/ai_maintenance/cli.py task {recipe['id']}",
            "run": (f"python -X utf8 tools/ai_maintenance/cli.py run {recipe['id']} "
                    "--input-file <input.json>"),
            "resume": ("python -X utf8 tools/ai_maintenance/cli.py run "
                       f"{recipe['id']} --state-dir <runDir> --yes"),
        },
    }
    return card
