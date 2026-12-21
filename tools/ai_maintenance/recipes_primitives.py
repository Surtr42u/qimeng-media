"""可执行 recipe 的原语实现、策略声明与运行上下文（从 recipes.py 拆出）。

顶层不依赖 ``recipes`` 或 ``recipes_validate``，保持严格无环 import DAG。
"""
from __future__ import annotations

import hashlib
import os
import re
from dataclasses import dataclass, replace
from pathlib import Path

from . import (errors, fileref, media_primitives, pathguard, registry, safefile,
               targets)


class RecipeError(RuntimeError):
    def __init__(self, message: str, *, code: str = "RECIPE_ERROR", details=None):
        super().__init__(message)
        self.code = code
        self.details = details or {}


class RecipeInputError(RecipeError):
    def __init__(self, message: str, details=None):
        super().__init__(message, code="RECIPE_INPUT_INVALID", details=details)


class RunContext:
    def __init__(self, env, run_dir: Path, current_step: str = "",
                 capabilities=None, resuming: bool = False,
                 read_only: bool = False):
        self.env = env
        self.run_dir = run_dir
        self.current_step = current_step
        self.capabilities = dict(capabilities or {})
        self.resuming = bool(resuming)
        self.read_only = bool(read_only)
        self._path_env = None

    @property
    def path_env(self):
        """路径授权环境。

        正常 recipe 运行传入的是进程环境（非空），按 QIMENG_AI_* 根严格校验。
        仅当调用方直接构造 ``RunContext({}, some_dir)`` 做单元级原语调用时，
        把该 run 目录作为唯一读写根，保持既有直接调用测试的兼容性；真实
        ``run_recipe`` 会把空 env 回落到 os.environ，不会进入这个分支。
        """
        if self._path_env is None:
            env = dict(self.env or {})
            if not env and self.run_dir is not None:
                root = str(Path(self.run_dir).resolve(strict=False))
                env["QIMENG_AI_READ_ROOTS"] = root
                env["QIMENG_AI_WRITE_ROOTS"] = root
            self._path_env = env
        return self._path_env


def _ctx_env(ctx: RunContext) -> dict:
    """原语使用的路径环境；直接构造 RunContext({}, dir) 时只授权该 run 目录。"""
    return ctx.path_env


def _input_path(payload: dict, ctx: RunContext, *, path_key: str = "path",
                ref_key: str = "fileRef", kind: str | None = None,
                mode: str = "read", must_exist: bool = True) -> Path:
    return fileref.resolve_input(
        payload.get(path_key), payload.get(ref_key), env=_ctx_env(ctx), mode=mode,
        must_exist=must_exist, kind=kind or path_key)


def _local_file(payload: dict, key: str, ctx: RunContext, *,
                ref_key: str = "") -> Path:
    return _input_path(payload, ctx, path_key=key, ref_key=ref_key or (key + "Ref"),
                       kind=key, mode="read", must_exist=True)


def _local_dir(payload: dict, key: str, ctx: RunContext) -> Path:
    return pathguard.resolve_local_path(payload.get(key), env=_ctx_env(ctx),
                                        must_exist=False, kind=key, mode="write")


def _primitive_media_scan(payload: dict, ctx: RunContext) -> dict:
    """本地内容扫描（只读）；不需要 API，供 media.batch 的第一步使用。"""
    from . import media_scan
    scan = payload.get("scan")
    if not isinstance(scan, dict):
        raise RecipeInputError("media.scan 需要 scan 对象")
    if scan.get("libraryId"):
        raise RecipeInputError(
            "media.scan 只接受 root；库根扫描请先通过 library.manage(action='list') 解析 rootPath")
    plan = media_scan.build_scan_plan({"scan": scan}, env=_ctx_env(ctx),
                                      cache=not ctx.read_only)
    return {"plan": plan}


def _primitive_media_probe(payload: dict, ctx: RunContext) -> dict:
    path_value = payload.get("path")
    ref_value = payload.get("fileRef")
    source = _input_path(payload, ctx, kind="媒体文件")
    extension = source.suffix.lower()
    kind = str(payload.get("kind") or "")
    if not kind:
        kind = "video" if extension in {".mp4", ".mkv", ".mov", ".webm", ".avi", ".m4v",
                                        ".wmv", ".flv", ".mpg", ".mpeg", ".ts"} else "image"
    if kind not in ("image", "video"):
        raise RecipeInputError("kind 只能是 image/video")
    record = media_primitives.perceptual_record(source, kind, env=_ctx_env(ctx),
                                                cache=not ctx.read_only)
    result = {"kind": kind, **record}
    if ref_value not in (None, "") and path_value in (None, ""):
        # 只回逻辑引用，不把物理绝对路径放进模型上下文。
        result["fileRef"] = ref_value
        result["name"] = source.name
    else:
        result["path"] = str(source)
    if payload.get("frames"):
        out_dir = pathguard.resolve_local_path(
            payload.get("frameDir") or str(ctx.run_dir / "frames" / ctx.current_step),
            env=_ctx_env(ctx), must_exist=False, kind="frameDir", mode="write")
        percentages = media_primitives.parse_percentages(payload.get("frames"))
        result["frameFiles"] = media_primitives.extract_frames(
            source, out_dir, percentages=percentages, kind=kind, env=_ctx_env(ctx),
            cache=not ctx.read_only)
    return result


def _primitive_media_fingerprint(payload: dict, ctx: RunContext) -> dict:
    path_value = payload.get("path")
    ref_value = payload.get("fileRef")
    source = _input_path(payload, ctx, kind="文件")
    algorithms = payload.get("algorithms") or ["md5", "sha256", "dhash64"]
    if not isinstance(algorithms, list) or not algorithms:
        raise RecipeInputError("algorithms 必须是非空数组")
    root = pathguard.root_for_path(source, mode="read", env=_ctx_env(ctx))
    result = {"bytes": source.stat().st_size}
    if ref_value not in (None, "") and path_value in (None, ""):
        result["fileRef"] = ref_value
        result["name"] = source.name
    else:
        result["path"] = str(source)
    if "md5" in algorithms:
        result["md5"], _ = pathguard.md5_file(source, root=root)
    if "sha256" in algorithms:
        result["sha256"], _ = pathguard.sha256_file(source, root=root)
    if "dhash64" in algorithms:
        record = media_primitives.perceptual_record(source, "image", env=_ctx_env(ctx),
                                                    cache=not ctx.read_only)
        result["dhash64"] = (record.get("frames") or [None])[0]
        result["dhashStatus"] = record.get("status")
    return result


def _primitive_media_contact_sheet(payload: dict, ctx: RunContext) -> dict:
    out_dir = _local_dir(payload, "outDir", ctx)
    out_dir.mkdir(parents=True, exist_ok=True)
    columns = int(payload.get("columns") or 4)
    title = str(payload.get("title") or "")
    sheets = []
    entries = payload.get("entries")
    if isinstance(entries, list) and entries:
        normalized = []
        for index, entry in enumerate(entries, 1):
            if not isinstance(entry, dict):
                raise RecipeInputError("entries 项必须是对象")
            source = _input_path(entry, ctx, path_key="path", ref_key="fileRef",
                                 kind="entries.path", mode="read", must_exist=True)
            normalized.append({"path": str(source), "label": entry.get("label") or source.name})
        target = out_dir / (str(payload.get("name") or "contact-sheet") + ".png")
        result = media_primitives.build_contact_sheet(normalized, target, columns=columns,
                                                      title=title, env=_ctx_env(ctx))
        return {"status": "ok", "sheets": result.get("sheets") or []}
    root_value = payload.get("root")
    group_sheets = payload.get("sheets")
    if not isinstance(group_sheets, list) or not group_sheets:
        raise RecipeInputError("需要 entries，或 root+sheets（来自 media.scan 的 contactSheets）")
    root = pathguard.resolve_media_path(root_value, env=_ctx_env(ctx),
                                        kind="contactSheet.root", mode="read")
    for sheet in group_sheets:
        if not isinstance(sheet, dict):
            continue
        files = sheet.get("files") if isinstance(sheet.get("files"), list) else []
        normalized = []
        for item in files:
            rel = item.get("relPath") if isinstance(item, dict) else None
            if not isinstance(rel, str):
                continue
            source = (root / rel).resolve()
            try:
                source.relative_to(root)
            except ValueError:
                raise RecipeInputError("contactSheet.relPath 越出扫描根") from None
            pathguard.authorize_existing(source, mode="read", env=_ctx_env(ctx),
                                         kind="contactSheet.relPath")
            if not source.is_file():
                continue
            normalized.append({"path": str(source),
                               "label": f"{sheet.get('label') or ''} #{item.get('order') or ''} "
                                        f"{source.name}".strip()})
        if not normalized:
            continue
        name = re.sub(r"[^0-9A-Za-z\u4e00-\u9fff._-]+", "_", str(sheet.get("label") or "sheet"))[:60]
        target = out_dir / (name + ".png")
        result = media_primitives.build_contact_sheet(normalized, target, columns=columns,
                                                      title=str(sheet.get("label") or ""),
                                                      env=_ctx_env(ctx))
        sheets.extend(result.get("sheets") or [])
    return {"status": "ok" if sheets else "empty", "sheets": sheets}


def _primitive_file_hash(payload: dict, ctx: RunContext) -> dict:
    return _primitive_media_fingerprint(payload, ctx)


def _transfer_target(item: dict, index: int, ctx: RunContext) -> Path:
    target_value = item.get("target")
    target_ref = item.get("targetFileRef")
    if target_value not in (None, "") and target_ref not in (None, ""):
        raise RecipeInputError(f"items[{index}] 不能同时提供 target 与 targetFileRef")
    if target_ref not in (None, ""):
        return fileref.resolve_ref(target_ref, env=_ctx_env(ctx), mode="write")
    return pathguard.resolve_local_path(target_value, env=_ctx_env(ctx),
                                        must_exist=False, mode="write",
                                        kind=f"items[{index}].target")


class _SameFileError(RuntimeError):
    """源与目标指向同一底层文件（同路径/硬链接）。"""


class _VerifyError(RuntimeError):
    """临时文件复制后大小或 SHA-256 与源不一致。"""


def _same_file_content(source: Path, target: Path, ctx: RunContext) -> bool:
    if not target.is_file():
        return False
    try:
        if source.stat().st_size != target.stat().st_size:
            return False
        source_root = pathguard.root_for_path(source, mode="read", env=_ctx_env(ctx))
        target_root = pathguard.root_for_path(target, mode="write", env=_ctx_env(ctx))
        source_hash, _ = pathguard.sha256_file(source, root=source_root)
        target_hash, _ = pathguard.sha256_file(target, root=target_root)
    except (OSError, errors.ToolError):
        return False
    return source_hash == target_hash


def _target_sha256(target: Path, ctx: RunContext) -> str:
    root = pathguard.root_for_path(target, mode="write", env=_ctx_env(ctx))
    return pathguard.sha256_file(target, root=root)[0]


def _transfer_view(item: dict, source: Path, target: Path) -> dict:
    """返回给模型的条目视图：fileRef 输入不回显物理绝对路径。"""
    view: dict = {"targetName": target.name}
    if item.get("sourceFileRef") not in (None, ""):
        view["sourceFileRef"] = item["sourceFileRef"]
        view["sourceName"] = source.name
    else:
        view["source"] = str(source)
    if item.get("targetFileRef") not in (None, ""):
        view["targetFileRef"] = item["targetFileRef"]
    else:
        view["target"] = str(target)
    return view


def _copy_to_temp(source: Path, target: Path) -> tuple[Path, int, str]:
    """把源复制到目标同目录临时文件，校验 size/SHA-256 后返回。

    源以文件描述符打开，并用 fstat 与目标 stat 比较 dev/ino，避免"检查后
    源被换成目标硬链接"导致覆盖前截断；本函数不发布目标。
    """
    temp = safefile.new_temp_path(target)
    try:
        flags = os.O_RDONLY | getattr(os, "O_BINARY", 0)
        descriptor = os.open(source, flags)
        with os.fdopen(descriptor, "rb") as source_handle, temp.open("wb") as output:
            source_stat = os.fstat(source_handle.fileno())
            source_identity = (int(source_stat.st_dev), int(source_stat.st_ino),
                               int(source_stat.st_size), int(source_stat.st_mtime_ns))
            if target.exists():
                try:
                    target_stat = target.stat()
                except OSError:
                    target_stat = None
                if target_stat is not None and source_stat.st_ino and target_stat.st_ino \
                        and (int(source_stat.st_dev), int(source_stat.st_ino)) == (
                            int(target_stat.st_dev), int(target_stat.st_ino)):
                    raise _SameFileError("源与目标是同一文件（或硬链接）")
            hasher = hashlib.sha256()
            total = 0
            while True:
                chunk = source_handle.read(1 << 20)
                if not chunk:
                    break
                output.write(chunk)
                hasher.update(chunk)
                total += len(chunk)
            output.flush()
            try:
                os.fsync(output.fileno())
            except OSError:
                pass
            end_stat = os.fstat(source_handle.fileno())
            end_identity = (int(end_stat.st_dev), int(end_stat.st_ino),
                            int(end_stat.st_size), int(end_stat.st_mtime_ns))
            if end_identity != source_identity:
                raise _VerifyError("复制期间源文件发生变化")
        try:
            # 只保留时间戳，不复制只读/权限位：避免临时文件变成只读后无法替换或清理。
            os.utime(temp, ns=(int(source_stat.st_atime_ns),
                               int(source_stat.st_mtime_ns)))
        except OSError:
            pass
        temp_hash, temp_size = pathguard.sha256_file(temp)
        if temp_size != total or temp_hash != hasher.hexdigest():
            raise _VerifyError("临时文件大小或 SHA-256 与源不一致")
        return temp, total, temp_hash
    except BaseException:
        safefile.cleanup(temp)
        raise


def _primitive_media_transfer(payload: dict, ctx: RunContext, *,
                              copy_to_temp=None) -> dict:
    """按显式 items 复制文件到目标路径；只复制不删除，默认拒绝覆盖。

    - 源与目标同路径/硬链接一律拒绝（overwrite 也不能绕过）；
    - 覆盖时先写同目录临时文件并校验，再原子替换；失败保留旧目标；
    - ``allowIdenticalReuse=True`` 仅由 recipe 恢复执行注入：目标已存在且 sha256
      与源一致时记为 alreadyPresent 跳过；内容不一致仍 TARGET_EXISTS。
    """
    copy_fn = _copy_to_temp if copy_to_temp is None else copy_to_temp
    items = payload.get("items")
    if not isinstance(items, list) or not items:
        raise RecipeInputError("media.transfer 需要非空 items")
    overwrite = bool(payload.get("overwrite"))
    allow_identical_reuse = bool(payload.get("allowIdenticalReuse"))
    completed = []
    failed = []
    total = 0
    for index, item in enumerate(items):
        if not isinstance(item, dict):
            raise RecipeInputError(f"items[{index}] 必须是对象")
        source = fileref.resolve_input(
            item.get("source"), item.get("sourceFileRef"), env=_ctx_env(ctx),
            mode="read", must_exist=True, kind=f"items[{index}].source")
        target = _transfer_target(item, index, ctx)
        view = _transfer_view(item, source, target)
        if safefile.same_file_identity(source, target):
            failed.append({**view, "code": "SOURCE_TARGET_SAME"})
            continue
        if target.exists() and not overwrite:
            if allow_identical_reuse and _same_file_content(source, target, ctx):
                completed.append({**view, "bytes": target.stat().st_size,
                                  "sha256": _target_sha256(target, ctx),
                                  "alreadyPresent": True})
                continue
            failed.append({**view, "code": "TARGET_EXISTS"})
            continue
        try:
            temp, copied_bytes, source_hash = copy_fn(source, target)
        except _SameFileError:
            failed.append({**view, "code": "SOURCE_TARGET_SAME"})
            continue
        except _VerifyError:
            failed.append({**view, "code": "VERIFY_MISMATCH"})
            continue
        except OSError as exc:
            failed.append({**view, "code": "COPY_FAILED",
                           "message": type(exc).__name__})
            continue
        try:
            if overwrite:
                safefile.publish_replace(temp, target)
            else:
                safefile.publish_no_replace(temp, target)
        except FileExistsError:
            safefile.cleanup(temp)
            if allow_identical_reuse and _same_file_content(source, target, ctx):
                completed.append({**view, "bytes": target.stat().st_size,
                                  "sha256": _target_sha256(target, ctx),
                                  "alreadyPresent": True})
                continue
            failed.append({**view, "code": "TARGET_EXISTS"})
            continue
        except OSError as exc:
            safefile.cleanup(temp)
            failed.append({**view, "code": "PUBLISH_FAILED",
                           "message": type(exc).__name__})
            continue
        total += copied_bytes
        completed.append({**view, "bytes": copied_bytes, "sha256": source_hash})
    status = "ok" if not failed else ("partial" if completed else "failed")
    return {"status": status,
            "copied": completed, "failed": failed, "bytes": total,
            "completedCount": len(completed), "failedCount": len(failed),
            "alreadyPresent": sum(1 for item in completed if item.get("alreadyPresent"))}


def _primitive_select_first(payload: dict, ctx: RunContext) -> dict:
    values = payload.get("values")
    if not isinstance(values, list) or not values:
        raise RecipeInputError("select.first 需要非空 values")
    for value in values:
        if value not in (None, "", [], {}):
            return {"value": value}
    return {"value": None}


PRIMITIVES = {
    "media.scan": _primitive_media_scan,
    "media.probe": _primitive_media_probe,
    "media.fingerprint": _primitive_media_fingerprint,
    "media.contact_sheet": _primitive_media_contact_sheet,
    "media.transfer": _primitive_media_transfer,
    "file.hash": _primitive_file_hash,
    "select.first": _primitive_select_first,
}


@dataclass(frozen=True)
class PrimitiveSpec:
    """原语的执行策略声明（不是 ToolSpec，不注册进工具注册表）。"""

    id: str
    version: str = "1.0.0"
    description: str = ""
    permission: str = "read"
    read_only: bool = True
    side_effects: bool = False
    requires_confirmation: bool = False
    timeout_seconds: float = 300.0
    runtime_checks: tuple = ()


PRIMITIVE_SPECS: dict[str, PrimitiveSpec] = {
    "media.scan": PrimitiveSpec(
        "media.scan", description="本地内容扫描（只读）：md5/dHash64、去重候选、序号建议、对齐与拼图计划",
        permission="read", read_only=True, side_effects=False,
        runtime_checks=("扫描根必须在 QIMENG_AI_MEDIA_ROOTS/读授权根内", "跳过符号链接/junction"),
    ),
    "media.probe": PrimitiveSpec(
        "media.probe", version="1.1.0",
        description="ffprobe 元数据 + dHash64；可选按百分比抽帧（含 frames 时写盘）",
        permission="read", read_only=True, side_effects=False,
        runtime_checks=("输入文件只读；fileRef 或 path 二选一",
                        "含 frames 时按条件副作用处理：需要 local.files.write 与写根，只读模式拒绝"),
    ),
    "media.fingerprint": PrimitiveSpec(
        "media.fingerprint", description="md5/sha256/dHash64 内容指纹（缓存）",
        permission="read", read_only=True, side_effects=False,
    ),
    "media.contact_sheet": PrimitiveSpec(
        "media.contact_sheet", description="按组生成带标签拼图，供人工目检",
        permission="local.files.write", read_only=False, side_effects=True,
        requires_confirmation=False,
        runtime_checks=("输出目录必须是写授权根", "entries 文件只读"),
    ),
    "media.transfer": PrimitiveSpec(
        "media.transfer", version="1.1.0",
        description="按显式 items 复制文件到目标路径，sha256 回读；默认拒绝覆盖/同文件",
        permission="local.files.write", read_only=False, side_effects=True,
        requires_confirmation=True,
        runtime_checks=("源只读、目标写授权；同路径/硬链接拒绝",
                        "覆盖写同目录临时文件并校验后原子替换，失败保留旧目标",
                        "恢复时目标一致可 alreadyPresent 跳过"),
    ),
    "file.hash": PrimitiveSpec(
        "file.hash", description="文件 md5/sha256/dHash64",
        permission="read", read_only=True, side_effects=False,
    ),
    "select.first": PrimitiveSpec(
        "select.first", description="取第一个非空值（用于已有 ID / 新建 ID / 查重命中的优先级选择）",
        permission="read", read_only=True, side_effects=False,
    ),
}

PRIMITIVE_SUMMARY = {key: spec.description for key, spec in PRIMITIVE_SPECS.items()}


def effective_primitive_spec(primitive_id: str, payload) -> PrimitiveSpec:
    """按实际输入计算原语策略：media.probe 含 frames 时是写盘操作。

    纯元数据/dHash 仍是 read/只读；只有确实抽帧才提升为 local.files.write。
    不把普通媒体查询整体升级为高权限写操作。
    """
    spec = PRIMITIVE_SPECS[primitive_id]
    if primitive_id == "media.probe" and isinstance(payload, dict) and payload.get("frames"):
        return replace(spec, permission="local.files.write", read_only=False,
                       side_effects=True, requires_confirmation=False,
                       runtime_checks=tuple(spec.runtime_checks) + (
                           "本次含 frames：写帧文件需要 local.files.write 与写授权根",))
    return spec


def _step_permission(step: dict) -> str:
    """recipe 静态权限需求；含 frames 的 probe 按写权限保守计算。"""
    if "tool" in step:
        spec = registry.get(step["tool"])
        return spec.permission if spec is not None else ""
    primitive_id = step.get("primitive")
    if primitive_id == "media.probe" and isinstance(step.get("input"), dict) \
            and "frames" in step["input"]:
        return "local.files.write"
    spec = PRIMITIVE_SPECS.get(primitive_id) if primitive_id else None
    return spec.permission if spec is not None else ""
