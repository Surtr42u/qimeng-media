"""研究辅助工具统一入口：research.tool（合并服务端研究端点与本地研究脚本）。

动作路由：
- 服务端只读（network=True）：context / provider / lens
- 本地研究脚本（network=False）：media_probe / image_pipeline / image_search / author_probe / avatar_fetch
"""
from __future__ import annotations

from . import errors, tools_query, tools_research
from .runtime import ToolContext

NETWORK_ACTIONS = frozenset({"context", "provider", "lens"})
LOCAL_ACTIONS = frozenset({
    "media_probe",
    "image_pipeline",
    "image_search",
    "author_probe",
    "avatar_fetch",
})
ALL_ACTIONS = tuple(sorted(NETWORK_ACTIONS | LOCAL_ACTIONS))

_HANDLERS = {
    "context": tools_query.research_context,
    "provider": tools_query.research_provider_query,
    "lens": tools_query.research_lens,
    "media_probe": tools_research.research_media_probe,
    "image_pipeline": tools_research.research_image_pipeline,
    "image_search": tools_research.research_image_search,
    "author_probe": tools_research.research_author_probe,
    "avatar_fetch": tools_research.research_avatar_fetch,
}


def research_tool(ctx: ToolContext, payload: dict) -> dict:
    """按 action 分发研究辅助能力，复用既有服务端研究接口与本地研究脚本实现。"""
    action = str(payload.get("action") or "").strip()
    handler = _HANDLERS.get(action)
    if handler is None:
        raise errors.invalid_input(f"action 必须是 {' / '.join(ALL_ACTIONS)}")
    if action in NETWORK_ACTIONS and ctx.client is None:
        raise errors.configuration_error(
            f"research.tool(action={action!r}) 需要配置 QIMENG_API_BASE 与 QIMENG_API_TOKEN"
        )
    sub_payload = {k: v for k, v in payload.items() if k != "action"}
    result = handler(ctx, sub_payload)
    if isinstance(result, dict):
        return {"action": action, **result}
    return {"action": action, "data": result}
