"""可执行 recipe 的加载、结构/权限校验与模板条件求值（从 recipes.py 拆出）。

顶层只依赖 ``recipes_primitives``，不依赖 ``recipes``，保持严格无环 import DAG。
"""
from __future__ import annotations

import json
import re
from pathlib import Path

from . import recipes_primitives as _primitives, registry, targets
from .recipes_primitives import RecipeError, RunContext

RECIPE_SCHEMA_VERSION = 1
RECIPE_DIR = Path(__file__).resolve().parent / "recipes"
_ID_RE = re.compile(r"^[a-z][a-z0-9_.-]{1,80}$")
_STEP_ID_RE = re.compile(r"^[a-z][A-Za-z0-9_-]{0,60}$")
_KNOWN_CAPABILITIES = set(targets.CAPABILITY_HINTS)


# --------------------------------------------------------------------------- #
# 加载与校验
# --------------------------------------------------------------------------- #

def _read_json(path: Path) -> dict:
    try:
        with path.open("r", encoding="utf-8") as handle:
            return json.load(handle)
    except OSError:
        raise RecipeError("无法读取 recipe 文件", code="RECIPE_IO", details={"name": path.name}) from None
    except ValueError as exc:
        raise RecipeError("recipe 不是合法 JSON", code="RECIPE_INVALID",
                          details={"name": path.name, "error": str(exc)}) from None


def recipe_dir(env=None) -> Path:
    override = (env or {}).get("QIMENG_AI_RECIPE_DIR")
    return Path(override).resolve() if override else RECIPE_DIR


def list_recipes(env=None) -> list[dict]:
    directory = recipe_dir(env)
    if not directory.is_dir():
        return []
    items = []
    for path in sorted(directory.glob("*.json")):
        try:
            recipe = validate_recipe(_read_json(path))
        except RecipeError as exc:
            items.append({"id": path.stem, "status": "invalid", "error": str(exc),
                          "code": exc.code})
            continue
        items.append({"id": recipe["id"], "version": recipe["version"],
                      "title": recipe["title"], "whenToUse": recipe["whenToUse"],
                      "targets": recipe.get("targets") or [],
                      "requires": recipe.get("requires") or [],
                      "status": "ok"})
    return items


def get_recipe(recipe_id: str, env=None) -> dict:
    if not isinstance(recipe_id, str) or not _ID_RE.match(recipe_id):
        raise RecipeError("recipe id 非法", code="RECIPE_INVALID")
    path = recipe_dir(env) / (recipe_id + ".json")
    if not path.is_file():
        # 允许按文件名（含连字符）查找，id 仍是权威。
        matches = [item for item in recipe_dir(env).glob("*.json")
                   if item.stem == recipe_id]
        if not matches:
            raise RecipeError("未知 recipe：" + recipe_id, code="RECIPE_UNKNOWN",
                              details={"available": [item["id"] for item in list_recipes(env)
                                                     if item.get("status") == "ok"]})
        path = matches[0]
    return validate_recipe(_read_json(path))


def _collect_step_refs(value) -> list[str]:
    references = []
    if isinstance(value, dict):
        for item in value.values():
            references.extend(_collect_step_refs(item))
    elif isinstance(value, list):
        for item in value:
            references.extend(_collect_step_refs(item))
    elif isinstance(value, str) and value.startswith("$steps."):
        rest = value[len("$steps."):]
        step_id = rest.partition(".")[0]
        if step_id:
            references.append(step_id)
    return references


def _fill_defaults(inputs: dict, input_schema: dict) -> dict:
    result = dict(inputs)
    properties = input_schema.get("properties") if isinstance(input_schema, dict) else None
    if isinstance(properties, dict):
        for name, spec in properties.items():
            if name not in result:
                result[name] = spec.get("default") if isinstance(spec, dict) else None
    return result


def validate_recipe(recipe: dict) -> dict:
    if not isinstance(recipe, dict):
        raise RecipeError("recipe 必须是对象", code="RECIPE_INVALID")
    for key in ("schemaVersion", "id", "version", "title", "whenToUse", "inputs", "steps"):
        if key not in recipe:
            raise RecipeError("recipe 缺少字段：" + key, code="RECIPE_INVALID")
    if recipe["schemaVersion"] != RECIPE_SCHEMA_VERSION:
        raise RecipeError("不支持的 recipe schemaVersion", code="RECIPE_INVALID",
                          details={"expected": RECIPE_SCHEMA_VERSION})
    if not isinstance(recipe["id"], str) or not _ID_RE.match(recipe["id"]):
        raise RecipeError("recipe.id 非法", code="RECIPE_INVALID")
    if not isinstance(recipe["inputs"], dict) or recipe["inputs"].get("type") != "object":
        raise RecipeError("recipe.inputs 必须是 JSON object schema", code="RECIPE_INVALID")
    steps = recipe["steps"]
    if not isinstance(steps, list) or not steps:
        raise RecipeError("recipe.steps 必须是非空数组", code="RECIPE_INVALID")
    seen = set()
    for position, step in enumerate(steps):
        if not isinstance(step, dict):
            raise RecipeError(f"steps[{position}] 必须是对象", code="RECIPE_INVALID")
        step_id = step.get("id")
        if not isinstance(step_id, str) or not _STEP_ID_RE.match(step_id):
            raise RecipeError(f"steps[{position}].id 非法", code="RECIPE_INVALID")
        if step_id in seen:
            raise RecipeError("重复的 step id：" + step_id, code="RECIPE_INVALID")
        seen.add(step_id)
        forms = [key for key in ("tool", "primitive", "gate") if step.get(key)]
        if len(forms) != 1:
            raise RecipeError(f"step {step_id} 必须且只能有 tool/primitive/gate 之一",
                              code="RECIPE_INVALID")
        if "tool" in forms:
            spec = registry.get(step["tool"])
            if spec is None:
                raise RecipeError(f"step {step_id} 引用了未注册工具：{step['tool']}",
                                  code="RECIPE_INVALID")
            if spec.planned:
                raise RecipeError(f"step {step_id} 引用了 planned 工具：{step['tool']}",
                                  code="RECIPE_INVALID")
        if "primitive" in forms and step["primitive"] not in _primitives.PRIMITIVES:
            raise RecipeError(f"step {step_id} 引用了未知原语：{step['primitive']}",
                              code="RECIPE_INVALID")
        condition = step.get("when")
        if condition is not None:
            _validate_condition(condition, step_id)
    declared = {step["id"] for step in steps}
    for step in steps:
        for reference in _collect_step_refs(step.get("input")):
            if reference not in declared:
                raise RecipeError(
                    f"step {step['id']} 引用了不存在的步骤：{reference}",
                    code="RECIPE_INVALID",
                )
        for reference in _collect_step_refs(step.get("when")):
            if reference not in declared:
                raise RecipeError(
                    f"step {step['id']}.when 引用了不存在的步骤：{reference}",
                    code="RECIPE_INVALID",
                )
    for index, step in enumerate(steps):
        if not step.get("gate") or "authorizes" not in step:
            continue
        values = step.get("authorizes")
        if not isinstance(values, list) or not values:
            raise RecipeError(f"step {step['id']}.authorizes 必须是非空数组",
                              code="RECIPE_INVALID")
        seen_authorized: set[str] = set()
        for value in values:
            if not isinstance(value, str) or value not in declared:
                raise RecipeError(
                    f"step {step['id']}.authorizes 引用了不存在的步骤：{value}",
                    code="RECIPE_INVALID")
            if value in seen_authorized:
                raise RecipeError(
                    f"step {step['id']}.authorizes 重复引用：{value}",
                    code="RECIPE_INVALID")
            seen_authorized.add(value)
            target_index = next(i for i, item in enumerate(steps) if item["id"] == value)
            if target_index <= index:
                raise RecipeError(
                    f"step {step['id']}.authorizes 只能授权其后的步骤：{value}",
                    code="RECIPE_INVALID")
            if steps[target_index].get("gate"):
                raise RecipeError(
                    f"step {step['id']}.authorizes 不能授权另一道门禁：{value}",
                    code="RECIPE_INVALID")
    for capability in recipe.get("requires") or []:
        if capability not in _KNOWN_CAPABILITIES:
            raise RecipeError("未知能力声明：" + str(capability), code="RECIPE_INVALID")
    for target_name in recipe.get("targets") or []:
        if target_name not in targets.TARGETS:
            raise RecipeError("未知 target：" + str(target_name), code="RECIPE_INVALID")
    for permission in recipe.get("permissions") or []:
        if permission not in _known_permissions():
            raise RecipeError("未知权限声明：" + str(permission), code="RECIPE_INVALID")
    return recipe


def _known_permissions() -> frozenset[str]:
    return (frozenset(registry.PERMISSIONS.keys())
            | frozenset(spec.permission for spec in _primitives.PRIMITIVE_SPECS.values()))


def _input_lookup(inputs: dict, path: str):
    """只解析 $inputs 引用；缺失返回 (False, None)，不抛模板错误。"""
    current = inputs
    for part in path.split("."):
        if not part:
            continue
        if not isinstance(current, dict) or part not in current:
            return False, None
        current = current[part]
    return True, current


def _condition_permission_state(condition, inputs: dict, step_states: dict[str, bool | None]):
    """按已解析输入估算步骤是否会执行。

    True/False 为确定结果；None 表示依赖尚未执行的 $steps/$run 输出，权限检查
    必须保守计入。只用于 recipe 启动前的权限预检，不替代运行时 evaluate_condition。
    """
    if condition is None:
        return True
    if isinstance(condition, str):
        if condition.startswith("$inputs"):
            rest = condition[len("$inputs"):].lstrip(".")
            known, value = _input_lookup(inputs, rest)
            return bool(value) if known else False
        if condition.startswith("$steps."):
            step_id = condition[len("$steps."):].split(".", 1)[0]
            return False if step_states.get(step_id) is False else None
        return None
    if not isinstance(condition, dict) or len(condition) != 1:
        return None
    key, value = next(iter(condition.items()))
    if key in ("notEmpty", "empty", "truthy"):
        if not isinstance(value, str):
            return None
        if value.startswith("$inputs"):
            rest = value[len("$inputs"):].lstrip(".")
            known, resolved = _input_lookup(inputs, rest)
            if not known:
                return True if key == "empty" else False
        elif value.startswith("$steps."):
            step_id = value[len("$steps."):].split(".", 1)[0]
            if step_states.get(step_id) is False:
                return True if key == "empty" else False
            return None
        else:
            return None
        if key == "notEmpty":
            return resolved not in (None, "", [], {})
        if key == "empty":
            return resolved in (None, "", [], {})
        return bool(resolved)
    if key in ("equals", "notEquals"):
        resolved_values = []
        for item in value:
            if isinstance(item, str) and item.startswith("$inputs"):
                rest = item[len("$inputs"):].lstrip(".")
                known, resolved = _input_lookup(inputs, rest)
                if not known:
                    return None
                resolved_values.append(resolved)
            elif isinstance(item, str) and (item.startswith("$steps.") or item.startswith("$run.")):
                return None
            else:
                resolved_values.append(item)
        equal = resolved_values[0] == resolved_values[1]
        return equal if key == "equals" else not equal
    if key in ("and", "or"):
        states = [_condition_permission_state(item, inputs, step_states) for item in value]
        if key == "and":
            if any(state is False for state in states):
                return False
            if any(state is None for state in states):
                return None
            return True
        if any(state is True for state in states):
            return True
        if any(state is None for state in states):
            return None
        return False
    return None


def _required_step_permissions(recipe: dict, inputs: dict | None = None) -> dict[str, list[str]]:
    """收集 recipe 每个 tool/primitive 步骤所需权限（gate 不占权限）。

    传入 inputs 时按步骤条件静态过滤确定不会执行的步骤；依赖 $steps/$run 输出的
    条件仍按未知保守计入。只做扫描/拼图时不应强迫调用方持有设备推送权限。
    """
    required: dict[str, list[str]] = {}
    step_states: dict[str, bool | None] = {}
    for step in recipe["steps"]:
        step_id = step["id"]
        if inputs is None:
            state: bool | None = True
        else:
            state = _condition_permission_state(step.get("when"), inputs, step_states)
        step_states[step_id] = state
        if state is False:
            continue
        permission = _primitives._step_permission(step)
        if permission:
            required.setdefault(permission, []).append(step_id)
    return required


def _validate_condition(condition, step_id: str) -> None:
    if isinstance(condition, str):
        if not condition.startswith("$"):
            raise RecipeError(f"step {step_id}.when 字符串必须以 $ 开头", code="RECIPE_INVALID")
        return
    if not isinstance(condition, dict) or len(condition) != 1:
        raise RecipeError(f"step {step_id}.when 必须是单键对象", code="RECIPE_INVALID")
    key, value = next(iter(condition.items()))
    if key in ("notEmpty", "empty", "truthy"):
        if not isinstance(value, str) or not value.startswith("$"):
            raise RecipeError(f"step {step_id}.when.{key} 必须是 $ 引用", code="RECIPE_INVALID")
        return
    if key in ("equals", "notEquals"):
        if not isinstance(value, list) or len(value) != 2:
            raise RecipeError(f"step {step_id}.when.{key} 需要两个值", code="RECIPE_INVALID")
        return
    if key in ("and", "or"):
        if not isinstance(value, list) or not value:
            raise RecipeError(f"step {step_id}.when.{key} 必须是非空数组", code="RECIPE_INVALID")
        for item in value:
            _validate_condition(item, step_id)
        return
    raise RecipeError(f"step {step_id}.when 不支持的键：{key}", code="RECIPE_INVALID")


# --------------------------------------------------------------------------- #
# 模板与条件求值
# --------------------------------------------------------------------------- #

def _lookup(value, path: str):
    current = value
    for part in path.split("."):
        if part == "":
            continue
        if current is None:
            return None
        if isinstance(current, dict):
            if part not in current:
                raise RecipeError("模板引用不存在：" + path, code="RECIPE_TEMPLATE")
            current = current[part]
        elif isinstance(current, list):
            try:
                index = int(part)
            except ValueError:
                raise RecipeError("模板引用需要列表下标：" + path, code="RECIPE_TEMPLATE")
            if not 0 <= index < len(current):
                raise RecipeError("模板引用下标越界：" + path, code="RECIPE_TEMPLATE")
            current = current[index]
        else:
            raise RecipeError("模板引用无法继续解析：" + path, code="RECIPE_TEMPLATE")
    return current


def _resolve_reference(reference: str, inputs: dict, outputs: dict, ctx: RunContext):
    if reference.startswith("$inputs"):
        rest = reference[len("$inputs"):].lstrip(".")
        return _lookup(inputs, rest) if rest else inputs
    if reference.startswith("$steps."):
        rest = reference[len("$steps."):]
        step_id, separator, path = rest.partition(".output")
        if not separator:
            step_id, separator, path = rest.partition(".")
        # 条件跳过的步骤输出为空；select.first 等步骤据此回退，不把跳过当错误。
        if step_id not in outputs:
            return None
        output = outputs[step_id]
        path = path.lstrip(".")
        return _lookup(output, path) if path else output
    if reference.startswith("$run."):
        key = reference[len("$run."):]
        if key == "dir":
            return str(ctx.run_dir)
        if key == "artifacts":
            return str(ctx.run_dir / "artifacts")
        if key.startswith("capabilities."):
            return ctx.capabilities.get(key[len("capabilities."):])
        raise RecipeError("未知 $run 引用：" + key, code="RECIPE_TEMPLATE")
    raise RecipeError("未知模板引用：" + reference, code="RECIPE_TEMPLATE")


def resolve_value(value, inputs: dict, outputs: dict, ctx: RunContext):
    if isinstance(value, dict):
        return {key: resolve_value(item, inputs, outputs, ctx) for key, item in value.items()}
    if isinstance(value, list):
        return [resolve_value(item, inputs, outputs, ctx) for item in value]
    if isinstance(value, str) and value.startswith("$"):
        if value.startswith("$inputs") or value.startswith("$steps.") or value.startswith("$run."):
            return _resolve_reference(value, inputs, outputs, ctx)
        raise RecipeError("未知模板引用：" + value, code="RECIPE_TEMPLATE")
    return value


def _resolve_step_input(value, inputs: dict, outputs: dict, ctx: RunContext, *,
                        omit_none_refs: bool = False):
    """解析步骤输入；工具步骤中未提供的可选 $inputs/$steps 引用（解析为 None）不作为 null 字段透传。"""
    if isinstance(value, dict):
        resolved = {}
        for key, item in value.items():
            is_ref = isinstance(item, str) and item.startswith("$")
            out = _resolve_step_input(item, inputs, outputs, ctx, omit_none_refs=omit_none_refs)
            if omit_none_refs and is_ref and out is None:
                continue
            resolved[key] = out
        return resolved
    if isinstance(value, list):
        return [_resolve_step_input(item, inputs, outputs, ctx, omit_none_refs=omit_none_refs)
                for item in value]
    return resolve_value(value, inputs, outputs, ctx)


def evaluate_condition(condition, inputs: dict, outputs: dict, ctx: RunContext) -> bool:
    if isinstance(condition, str):
        return bool(_resolve_reference(condition, inputs, outputs, ctx))
    key, value = next(iter(condition.items()))
    if key == "notEmpty":
        return _resolve_reference(value, inputs, outputs, ctx) not in (None, "", [], {})
    if key == "empty":
        return _resolve_reference(value, inputs, outputs, ctx) in (None, "", [], {})
    if key == "truthy":
        return bool(_resolve_reference(value, inputs, outputs, ctx))
    if key == "equals":
        return resolve_value(value[0], inputs, outputs, ctx) == resolve_value(
            value[1], inputs, outputs, ctx)
    if key == "notEquals":
        return resolve_value(value[0], inputs, outputs, ctx) != resolve_value(
            value[1], inputs, outputs, ctx)
    if key == "and":
        return all(evaluate_condition(item, inputs, outputs, ctx) for item in value)
    if key == "or":
        return any(evaluate_condition(item, inputs, outputs, ctx) for item in value)
    raise RecipeError("未知条件：" + key, code="RECIPE_INVALID")
