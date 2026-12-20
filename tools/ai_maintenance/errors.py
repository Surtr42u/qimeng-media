"""结构化错误分类：工具层、能力层、远程 HTTP、计划与冲突。

设计目标（ADR-0056 §3/§4）：
- 每个错误有稳定 code、category、exitCode 与 recovery 建议，供 CLI/MCP 与
  自动化执行器稳定判断，而不是解析中文 message。
- 消息与细节不得包含 token、完整 URL 凭据或上游正文以外的敏感内容；
  远程 HTTP 错误由 main 适配层单独格式化为 {status, body, target}。
- 退出码约定：2 = 用法/配置/能力/Schema 问题（修正后才能重试）；
  1 = 远程失败/冲突/前置条件变化/回读不一致（需要重新读取或人工决策）。
"""
from __future__ import annotations


# Just-in-Time 自愈动作映射：错误码 -> 可执行中文动作（用于 MCP/CLI 错误响应与批量失败项）
RECOVERY_NEXT_ACTIONS: dict[str, str] = {
    "SOURCE_BUSY": "源文件正在写入中或尚未释放；请等待几秒待下载完成后重试，严禁跳过检查或改名强行入库。",
    "INCOMPLETE_MEDIA": "媒体文件不完整或容器被截断（如半截视频缺 moov 原子或残图）；禁止入库，请等待重新下载完整后重试，且绝不可触发外部机器人清理。",
    "VIDEO_PROBE_TIMEOUT": "磁盘或 CPU 繁忙导致服务端视频容器探测超时（HTTP 503），文件未必损坏；请直接稍后重试，严禁误判为截断、删除源文件或重新下载。",
    "LIBRARY_MEDIA_TYPE_DISALLOWED": "文件真实魔数类型不符合目标库白名单；请直接改用 details.suggestedLibraries 中的合法目标库重试。",
    "DUPLICATE_ASSET": "库内已存在同内容 SHA-256 资产；若确认跳过请改用 duplicatePolicy='skip'，或先向用户核对 details.duplicates。",
    "TARGET_EXISTS": "目标路径已存在不同内容文件；请先调用 asset.sequence_gaps 查询空号换新编号，严禁覆盖。",
    "CONFLICT": "目标路径已存在不同内容文件或状态冲突；若为入库/改名冲突请先调用 asset.sequence_gaps 查询空号换新编号（严禁覆盖），若为版本号/并发冲突请先重新读取最新状态再决定。",
    "FILE_REF_STALE": "源文件自上次浏览后已变动（可能刚下载完成）；请重新调用 files.browse 获取最新 fileRef 再入库。",
    "FORBIDDEN_SCOPE": "当前 AI 凭据缺少该操作权限或该端点仅限管理员会话；请停止重试并告知用户。",
}


def recovery_hint_for_code(code: str | None) -> str:
    """按稳定错误码返回 Just-in-Time 可执行中文自愈提示；未命中返回空串。"""
    if not isinstance(code, str):
        return ""
    return RECOVERY_NEXT_ACTIONS.get(code.strip().upper(), "")


def attach_next_action(payload: dict, code: str | None = None) -> dict:
    """为错误或失败条目字典补充 nextAction（写入可能已完成时保持保守，不覆盖既有字段）。"""
    if not isinstance(payload, dict) or payload.get("operationMayHaveCompleted"):
        return payload
    resolved = code or payload.get("code") or payload.get("errorCode") or payload.get("error")
    hint = recovery_hint_for_code(resolved)
    if hint and not payload.get("nextAction"):
        payload["nextAction"] = hint
    return payload


def enrich_result_next_actions(result):
    """为包含失败状态或批量 items[] 失败条目的工具结果补充 nextAction（不就地破坏原调用方对象）。"""
    if not isinstance(result, dict):
        return result
    out = dict(result)
    if out.get("status") in ("partial", "failed") or out.get("errorCode") or out.get("code"):
        attach_next_action(out)
    items = out.get("items")
    if isinstance(items, list):
        enriched_items = []
        changed = False
        for item in items:
            if isinstance(item, dict) and (
                item.get("status") == "failed" or item.get("errorCode") or item.get("code")
            ):
                copy_item = dict(item)
                attach_next_action(copy_item)
                if copy_item != item:
                    changed = True
                enriched_items.append(copy_item)
            else:
                enriched_items.append(item)
        if changed:
            out["items"] = enriched_items
    return out


class ToolError(Exception):
    """工具层可分类错误；code 稳定，message 面向人，recovery 可执行。"""

    def __init__(self, code: str, message: str, *, category: str = "tool",
                 exit_code: int = 2, recovery: str = "", details=None,
                 mutation_rejected: bool = False):
        super().__init__(message)
        self.code = code
        self.message = message
        self.category = category
        self.exit_code = exit_code
        self.recovery = recovery
        self.details = details
        self.mutation_rejected = mutation_rejected

    def to_dict(self) -> dict:
        payload = {
            "error": self.code,
            "category": self.category,
            "message": self.message,
        }
        if self.recovery:
            payload["recovery"] = self.recovery
        if self.details is not None:
            payload["details"] = self.details
        if getattr(self, "operation_may_have_completed", False):
            payload["operationMayHaveCompleted"] = True
            payload["recovery"] = "写入可能已发生；按原操作ID回读，勿换ID或盲目重试。"
        else:
            attach_next_action(payload, code=self.code)
        return payload


def unknown_tool(tool_id: str) -> ToolError:
    return ToolError(
        "UNKNOWN_TOOL",
        f"未知工具 ID：{tool_id}",
        category="usage",
        exit_code=2,
        recovery="运行 tools list --json 查看已注册工具 ID。",
    )


def tool_disabled(tool_id: str, reason: str) -> ToolError:
    return ToolError(
        "TOOL_DISABLED",
        f"工具 {tool_id} 已被禁用：{reason}",
        category="permission",
        exit_code=2,
        recovery="检查 rules.json 的 toolConfig.disabled 与 QIMENG_AI_DISABLED_TOOLS / QIMENG_AI_READONLY。",
    )


def tool_not_implemented(tool_id: str, reason: str) -> ToolError:
    return ToolError(
        "TOOL_NOT_IMPLEMENTED",
        f"工具 {tool_id} 在当前版本未实现：{reason}",
        category="capability",
        exit_code=2,
        recovery="该工具状态为 planned；不要假装执行，等待实现或走既有脚本。",
    )


def permission_denied(tool_id: str, required: str, granted: list[str]) -> ToolError:
    return ToolError(
        "PERMISSION_DENIED",
        f"工具 {tool_id} 需要权限 {required}，当前可信执行端未授予",
        category="permission",
        exit_code=2,
        recovery="由可信执行端通过 QIMENG_AI_GRANTED_PERMISSIONS 授予所需权限；仅看见工具不代表有权执行。",
        details={"required": required, "granted": granted},
    )


def tool_deprecated(tool_id: str, reason: str, replaced_by: str = "") -> ToolError:
    return ToolError(
        "TOOL_DEPRECATED",
        f"工具 {tool_id} 已废弃：{reason}",
        category="capability",
        exit_code=2,
        recovery=("改用 " + replaced_by + "。") if replaced_by else "改用当前受支持工具；旧工具不再获得修复。",
        details={"replacedBy": replaced_by},
    )


def forbidden_scope(tool_id: str, message: str = "", details=None) -> ToolError:
    """服务端 403 FORBIDDEN_SCOPE：当前 AI 客户端 scope 未覆盖该写请求。"""
    return ToolError(
        "FORBIDDEN_SCOPE",
        f"工具 {tool_id} 被服务端 scope 拒绝" + (("：" + message) if message else ""),
        category="permission",
        exit_code=2,
        recovery="由管理员为该 AI 客户端补授所需 scope（或改用受信执行端）；不要重复提交同一请求。",
        details=details,
        mutation_rejected=True,
    )


def lease_lost(tool_id: str, job_id: str = "", details=None) -> ToolError:
    """服务端 409 LEASE_LOST：租约已过期/被暂停/取消/重领，旧 fencing token 失效。"""
    payload = dict(details or {})
    if job_id:
        payload.setdefault("jobId", job_id)
    return ToolError(
        "LEASE_LOST",
        f"工具 {tool_id} 的维护任务租约已失效（过期/暂停/取消/被重新领取）",
        category="conflict",
        exit_code=1,
        recovery="重新 claim 取得新 leaseToken 后再续租/写步骤/回传终态；旧 token 的写入不会被接受。",
        details=payload or None,
        mutation_rejected=True,
    )


def invalid_input(message: str, details=None) -> ToolError:
    return ToolError(
        "INVALID_INPUT",
        message,
        category="usage",
        exit_code=2,
        recovery="按 message 修正输入后重试；不要盲目重试同一载荷。",
        details=details,
    )


def path_not_authorized(kind: str = "路径", *, env_names=(), details=None) -> ToolError:
    """路径不在可信执行端显式授权的读写根内（默认拒绝）。"""
    payload = dict(details or {})
    if env_names:
        payload.setdefault("env", list(env_names))
    return ToolError(
        "PATH_NOT_AUTHORIZED",
        f"{kind} 不在显式授权的读写根内；默认拒绝未配置目录",
        category="permission",
        exit_code=2,
        recovery=(
            "由可信执行端通过 QIMENG_AI_READ_ROOTS / QIMENG_AI_WRITE_ROOTS "
            "（媒体根用 QIMENG_AI_MEDIA_ROOTS）显式授权；模型传参不能扩大授权。"
        ),
        details=payload or None,
        mutation_rejected=True,
    )


def path_unsafe(message: str, details=None) -> ToolError:
    """路径含控制字符、链接/junction/reparse 段或其它不安全形式。"""
    return ToolError(
        "PATH_UNSAFE",
        message,
        category="usage",
        exit_code=2,
        recovery=(
            "修正路径：不要使用控制字符；写目标及其父段不得是符号链接/junction/reparse；"
            "不要用 .. 逃逸授权根。"
        ),
        details=details,
        mutation_rejected=True,
    )


def file_ref_invalid(message: str = "fileRef 格式非法", details=None) -> ToolError:
    return ToolError(
        "FILE_REF_INVALID",
        message,
        category="usage",
        exit_code=2,
        recovery="重新搜索/调用 make_ref 生成 fileRef；不要手工拼接或修改 fileRef。",
        details=details,
        mutation_rejected=True,
    )


def file_ref_stale(message: str = "fileRef 指向的文件已变化", details=None) -> ToolError:
    return ToolError(
        "FILE_REF_STALE",
        message,
        category="conflict",
        exit_code=1,
        recovery="文件已删除或被替换；重新搜索生成新 fileRef 后再执行，不要复用旧 ref。",
        details=details,
        mutation_rejected=True,
    )


def file_ref_unavailable(message: str = "fileRef 的 storage 未配置", details=None) -> ToolError:
    return ToolError(
        "FILE_REF_UNAVAILABLE",
        message,
        category="config",
        exit_code=2,
        recovery="检查 QIMENG_AI_STORAGES 是否仍配置该 storageId；错误只列变量名/ID，不回显物理路径。",
        details=details,
        mutation_rejected=True,
    )


def artifact_ref_invalid(message: str = "artifactRef 格式非法", details=None) -> ToolError:
    return ToolError(
        "ARTIFACT_REF_INVALID",
        message,
        category="usage",
        exit_code=2,
        recovery="重新执行发布该产物的研究步骤获取新 artifactRef；不要手工拼接或修改。",
        details=details,
    )


def artifact_not_found(message: str = "artifactRef 不存在或已过期", details=None) -> ToolError:
    return ToolError(
        "ARTIFACT_NOT_FOUND",
        message,
        category="local_result",
        exit_code=2,
        recovery=(
            "artifactRef 只在其发布时的实例/凭据与状态根内有效；跨实例、跨凭据、"
            "已过期或已清理时重新执行研究步骤，不要猜测路径。"
        ),
        details=details,
    )


def artifact_binding_mismatch(message: str = "artifactRef 与当前上下文不匹配",
                              details=None) -> ToolError:
    return ToolError(
        "ARTIFACT_BINDING_MISMATCH",
        message,
        category="conflict",
        exit_code=1,
        recovery="实例、凭据、工具契约或规则版本已变化；重新执行研究步骤生成新引用。",
        details=details,
    )


def artifact_expired(message: str = "artifactRef 已过期", details=None) -> ToolError:
    return ToolError(
        "ARTIFACT_EXPIRED",
        message,
        category="conflict",
        exit_code=1,
        recovery="重新执行研究步骤生成新 artifactRef；不要尝试延长旧引用。",
        details=details,
    )


def artifact_tampered(message: str = "artifactRef 完整性校验失败", details=None) -> ToolError:
    return ToolError(
        "ARTIFACT_TAMPERED",
        message,
        category="verification",
        exit_code=1,
        recovery="停止使用该引用；重新执行研究步骤生成新 artifactRef，并排查状态目录写入者。",
        details=details,
    )


def artifact_content_changed(message: str = "artifactRef 指向的产物已变化",
                             details=None) -> ToolError:
    return ToolError(
        "ARTIFACT_CONTENT_CHANGED",
        message,
        category="conflict",
        exit_code=1,
        recovery="产物被删除或被替换；重新执行对应研究步骤，不要复用旧引用。",
        details=details,
    )


def artifact_root_unavailable(message: str = "artifactRef 绑定的授权根不可用",
                              details=None) -> ToolError:
    return ToolError(
        "ARTIFACT_ROOT_UNAVAILABLE",
        message,
        category="permission",
        exit_code=2,
        recovery=(
            "由可信执行端确认 QIMENG_AI_MEDIA_ROOTS / QIMENG_AI_READ_ROOTS / "
            "QIMENG_AI_WRITE_ROOTS 仍包含原授权根；根移除后重新执行研究步骤。"
        ),
        details=details,
    )


def artifact_path_unsafe(message: str = "产物路径不安全", details=None) -> ToolError:
    return ToolError(
        "ARTIFACT_PATH_UNSAFE",
        message,
        category="usage",
        exit_code=2,
        recovery="只发布授权根内的普通文件；拒绝链接/junction/reparse、目录与越界路径。",
        details=details,
    )


def artifact_too_large(message: str = "产物超过大小上限", details=None) -> ToolError:
    return ToolError(
        "ARTIFACT_TOO_LARGE",
        message,
        category="usage",
        exit_code=2,
        recovery="缩小产物（例如降低帧尺寸或减少 JSONL 行数）后重新发布。",
        details=details,
    )


def artifact_store_limit(message: str = "产物引用缓存达到限制", details=None) -> ToolError:
    return ToolError(
        "ARTIFACT_STORE_LIMIT",
        message,
        category="local_result",
        exit_code=2,
        recovery="等待旧引用过期（默认 24 小时）或减少发布数量；不要删除真实原件。",
        details=details,
    )


def artifact_store_unavailable(message: str = "产物引用存储不可用",
                               details=None) -> ToolError:
    return ToolError(
        "ARTIFACT_STORE_UNAVAILABLE",
        message,
        category="local_result",
        exit_code=2,
        recovery="检查 QIMENG_AI_STATE_DIR 是否可写、是否被其他进程长时间占用；不要回显 token。",
        details=details,
    )


def artifact_store_invalid(message: str = "产物引用存储校验失败", details=None) -> ToolError:
    return ToolError(
        "ARTIFACT_STORE_INVALID",
        message,
        category="local_result",
        exit_code=2,
        recovery="检查状态目录未被链接替换或手工修改；必要时重新执行研究步骤。",
        details=details,
    )


def artifact_context_invalid(message: str = "缺少处理产物引用的可信上下文",
                             details=None) -> ToolError:
    return ToolError(
        "ARTIFACT_CONTEXT_INVALID",
        message,
        category="config",
        exit_code=2,
        recovery="检查 QIMENG_API_BASE / QIMENG_API_TOKEN；引用必须绑定原实例与凭据。",
        details=details,
    )


def artifact_content_too_large(message: str = "产物内联内容超过上限",
                               details=None) -> ToolError:
    return ToolError(
        "ARTIFACT_CONTENT_TOO_LARGE",
        message,
        category="usage",
        exit_code=2,
        recovery="缩小图片或分批读取文本；不要请求无界内容。",
        details=details,
    )


def recipe_step_uncertain(step_id: str, details=None) -> ToolError:
    """恢复时发现上次运行停在副作用步骤（可能已写入）。"""
    payload = dict(details or {})
    payload.setdefault("step", step_id)
    return ToolError(
        "RECIPE_STEP_UNCERTAIN",
        f"步骤 {step_id} 在副作用执行中被中断；不能直接续跑",
        category="conflict",
        exit_code=1,
        recovery=(
            "先回读目标/设备并人工核对是否已部分写入；确认后新建运行（不要直接续跑同一状态）。"
        ),
        details=payload,
    )


def recipe_artifact_tampered(step_id: str, details=None) -> ToolError:
    """恢复时已完成步骤的产物存在性/字节数/sha256 不符。"""
    payload = dict(details or {})
    payload.setdefault("step", step_id)
    return ToolError(
        "RECIPE_ARTIFACT_TAMPERED",
        f"步骤 {step_id} 的产物缺失或被修改；停止续跑",
        category="verification",
        exit_code=1,
        recovery="人工核对运行目录与产物；不要信任被修改的 state.json/artifacts，确认后新建运行。",
        details=payload,
    )


def configuration_error(message: str, *, details=None, mutation_rejected: bool = False) -> ToolError:
    """配置/凭据问题。调用方确认尚未写入时传 mutation_rejected=True（不进入未决写入）。"""
    return ToolError(
        "CONFIGURATION_ERROR",
        message,
        category="config",
        exit_code=2,
        recovery="检查 QIMENG_API_BASE / QIMENG_API_TOKEN / QIMENG_AI_* 环境变量；不回显或记录 token。",
        details=details,
        mutation_rejected=mutation_rejected,
    )


def capability_unavailable(tool_id: str, checks) -> ToolError:
    return ToolError(
        "CAPABILITY_UNAVAILABLE",
        f"工具 {tool_id} 依赖的 API 能力在当前 OpenAPI 中不可用",
        category="capability",
        exit_code=2,
        recovery="升级/切换目标实例或更新工具包；不要猜测旧参数继续执行。",
        details={"checks": checks},
    )


def capability_incompatible(tool_id: str, checks) -> ToolError:
    return ToolError(
        "CAPABILITY_INCOMPATIBLE",
        f"工具 {tool_id} 依赖的 API 契约与当前 OpenAPI 不兼容",
        category="capability",
        exit_code=2,
        recovery="核对 OpenAPI 变更与工具契约版本；需要新契约时升级工具包，不要用旧参数执行。",
        details={"checks": checks},
    )


def not_confirmed(tool_id: str) -> ToolError:
    return ToolError(
        "NOT_CONFIRMED",
        f"工具 {tool_id} 是写入动作用，必须显式确认",
        category="permission",
        exit_code=2,
        recovery="先确认影响预览，人工核对后带 confirm=true 再提交。",
        mutation_rejected=True,
    )


def confirm_required(tool_id: str, message: str = "", *, preview=None, details=None) -> ToolError:
    """高危写入未传 confirm=true：返回预览与 CONFIRM_REQUIRED，绝不落盘。"""
    payload = {"tool": tool_id, "confirmRequired": True}
    if preview is not None:
        payload["preview"] = preview
    if isinstance(details, dict):
        payload.update(details)
    return ToolError(
        "CONFIRM_REQUIRED",
        message or f"高危操作 {tool_id} 必须传 confirm=true；请先核对 preview 后再确认执行。",
        category="permission",
        exit_code=2,
        recovery="向用户展示 preview 并获明确同意后，补充 confirm=true 重新调用。",
        details=payload,
        mutation_rejected=True,
    )


def plan_invalid(message: str, details=None) -> ToolError:
    return ToolError(
        "PLAN_INVALID",
        message,
        category="plan",
        exit_code=2,
        recovery="重新调用对应 prepare 工具生成计划，不要手工拼造或修改计划。",
        details=details,
    )


def plan_fingerprint_mismatch(expected: str, actual: str) -> ToolError:
    return ToolError(
        "PLAN_FINGERPRINT_MISMATCH",
        "计划指纹与计划内容不一致，计划已过期或被修改",
        category="plan",
        exit_code=1,
        recovery="重新 prepare 生成新计划（现状可能已变化），禁止绕过指纹直接执行。",
        details={"expected": expected, "actual": actual},
    )


def plan_version_mismatch(details: dict) -> ToolError:
    return ToolError(
        "PLAN_VERSION_MISMATCH",
        "计划绑定的工具契约/规则版本与当前工具包不一致",
        category="plan",
        exit_code=1,
        recovery="用当前工具包重新 prepare；旧规则下的计划不得继续执行。",
        details=details,
    )


def precondition_failed(message: str, details=None, *, mutation_rejected=False) -> ToolError:
    return ToolError(
        "PRECONDITION_FAILED",
        message,
        category="conflict",
        exit_code=1,
        recovery="重新读取目标现状并重新 prepare；不要覆盖或盲目重试。",
        details=details,
        mutation_rejected=mutation_rejected,
    )


def conflict(message: str, details=None) -> ToolError:
    return ToolError(
        "CONFLICT",
        message,
        category="conflict",
        exit_code=1,
        recovery="读取当前状态与冲突载荷，人工核对后重新计划；409 不得静默覆盖。",
        details=details,
    )


def readback_mismatch(message: str, details=None) -> ToolError:
    return ToolError(
        "READBACK_MISMATCH",
        message,
        category="verification",
        exit_code=1,
        recovery="停止后续写入，重新读取目标核对差异；把已执行步骤记录交给人工处理。",
        details=details,
    )


def internal_error(message: str = "工具内部错误", details=None) -> ToolError:
    return ToolError(
        "INTERNAL_ERROR",
        message,
        category="internal",
        exit_code=1,
        recovery="这是工具缺陷；保留输入与错误详情以便修复，不要重复写入。",
        details=details,
    )


# --------------------------------------------------------------------------- #
# 本机直接入库（asset.ingest.local）：源/目标不变量与服务端拒绝的稳定分类
# --------------------------------------------------------------------------- #


def not_in_storage_root(message: str = "源路径不在已授权的本地存储根内",
                        details=None) -> ToolError:
    """源文件不在 AI 侧授权存储根内，或经 `..`/符号链接解析后逃逸。"""
    payload = dict(details or {})
    payload.setdefault("env", ["QIMENG_AI_STORAGES"])
    return ToolError(
        "NOT_IN_STORAGE_ROOT",
        message,
        category="permission",
        exit_code=2,
        recovery=(
            "由可信执行端用 QIMENG_AI_STORAGES 配置 storageId=绝对路径；源文件必须已在该根内，"
            "不要拼接跨根路径或用 .. / 符号链接取巧。服务端读根 QIMENG_INGEST_LOCAL_ROOTS 是另一套配置。"
        ),
        details=payload,
        # 读根/链接校验都在移动之前完成：拒绝时源文件未动，不进入未决写入。
        mutation_rejected=True,
    )


def source_in_library_root(message: str = "源文件位于媒体库根内，禁止经本机入库通道再次移动",
                           details=None) -> ToolError:
    """源落在任一媒体库根内：库内文件只能走媒体/回收站通道，不能跨库根搬运。"""
    return ToolError(
        "SOURCE_IN_LIBRARY_ROOT",
        message,
        category="usage",
        exit_code=2,
        recovery=(
            "库内文件已建索引，移动/改名走 media.organize.apply 或 asset.rename；"
            "删除走回收站。只有库根之外的源文件才用 asset.ingest.local。"
        ),
        details=details,
        mutation_rejected=True,
    )


def target_exists(message: str = "目标已存在且内容不同，未覆盖（源文件未动）",
                  details=None) -> ToolError:
    return ToolError(
        "TARGET_EXISTS",
        message,
        category="conflict",
        exit_code=1,
        recovery=(
            "改名/换目标目录，或先处理既有目标后再执行；本通道绝不覆盖已存在文件。"
            "同内容目标会返回 already_present（源不动），不是失败。"
        ),
        details=details,
        # 409 在落位前返回，源文件未动。
        mutation_rejected=True,
    )


def library_not_found(library_id: str = "", details=None) -> ToolError:
    payload = dict(details or {})
    if library_id:
        payload.setdefault("libraryId", library_id)
    return ToolError(
        "LIBRARY_NOT_FOUND",
        "libraryId 未指向已注册的媒体库",
        category="usage",
        exit_code=2,
        recovery="先调用 library.query 取当前实例的库 ID；不要猜测或复用其他实例的 ID。",
        details=payload or None,
        mutation_rejected=True,
    )


def api_unavailable(endpoint: str = "", message: str = "", details=None, *,
                    mutation_rejected: bool = False) -> ToolError:
    """目标实例缺少/不可达本机入库端点，或网络失败导致结果未知。

    明确的 404/405（端点不存在）在写入前返回，调用方传 mutation_rejected=True；
    网络失败/超时结果未知，保持 False 以进入未决写入核对。
    """
    payload = dict(details or {})
    if endpoint:
        payload.setdefault("endpoint", endpoint)
    return ToolError(
        "API_UNAVAILABLE",
        message or "目标实例未提供本机直接入库端点（POST /libraries/{libraryId}/ingest-local）",
        category="capability",
        exit_code=2,
        recovery=(
            "升级/切换目标实例到包含 ingest-local 的版本后重试；网络错误/超时时写入结果可能未知，"
            "先按 assetId 或库内文件名回读，不要换操作盲目重传。传输方式不同不影响索引结果，"
            "也可以退回 asset.upload（仅更慢）。"
        ),
        details=payload or None,
        mutation_rejected=mutation_rejected,
    )


def storage_unavailable(message: str = "存储目录不可用或剩余空间不足", details=None, *,
                        mutation_rejected: bool = False) -> ToolError:
    """库根卷不可用/余量不足（服务端在复制前检查；move=false/跨分区复制路径）。"""
    return ToolError(
        "STORAGE_UNAVAILABLE",
        message,
        category="config",
        exit_code=2,
        recovery="检查库根所在卷的空间/挂载状态后重试；本次未确认写入成功，先回读目标目录。",
        details=details,
        mutation_rejected=mutation_rejected,
    )


def source_not_removed(message: str = "资产已入库，但源文件仍留在原位（move 未完成）",
                       details=None) -> ToolError:
    """服务端 move 复制并建索引成功、但删源失败：资产已存在，源不能当作已移动。"""
    return ToolError(
        "SOURCE_NOT_REMOVED",
        message,
        category="conflict",
        exit_code=1,
        recovery=(
            "资产已入库（assetId 见 details），不要重复入库（重跑只会 already_present）；"
            "确认源文件可删后手工清理，或排查占用/权限/只读属性后重试删除。"
        ),
        details=details,
    )


def content_mismatch(message: str = "already_present 的本地源内容与服务端摘要不一致",
                     details=None) -> ToolError:
    """服务端报 already_present 但本地源哈希与回传 sha256 不同：不得当作同一文件。"""
    return ToolError(
        "CONTENT_MISMATCH",
        message,
        category="verification",
        exit_code=1,
        recovery=(
            "同名目标与本地源内容不一致：改名/换目录后重新 prepare；不要覆盖既有目标，"
            "也不要删除源文件。"
        ),
        details=details,
    )


def source_busy(message: str = "源文件正在写入中或尚未释放", details=None) -> ToolError:
    """源文件仍在写入或句柄未释放：入库前写前拒绝，不锁写预算。"""
    return ToolError(
        "SOURCE_BUSY",
        message,
        category="conflict",
        exit_code=1,
        recovery=recovery_hint_for_code("SOURCE_BUSY"),
        details=details,
        mutation_rejected=True,
    )


def incomplete_media(message: str = "媒体文件不完整或疑似未完成下载，禁止入库",
                     details=None) -> ToolError:
    """0 字节文件、未完成临时后缀或容器截断：写前拦截，严禁入库或触发外部清理。"""
    return ToolError(
        "INCOMPLETE_MEDIA",
        message,
        category="usage",
        exit_code=2,
        recovery=recovery_hint_for_code("INCOMPLETE_MEDIA"),
        details=details,
        mutation_rejected=True,
    )
