"""原生 X/Twitter COS 博主归档工具占位接口（P5-4a 骨架，P5-4b 接入完整抓取引擎）。

安全红线（Phase 5 D-18）：
- Cookie、注册表与暂存目录仅通过 env_paths 声明的环境变量读取，严禁硬编码私人账号、
  本机路径或 Cookie 内容；
- status 动作在 P5-4a 即可只读自检环境变量配置状态（全脱敏）；
- fetch / review / push / reject 动作由 P5-4b 填充通用抓取与账本引擎。
"""
from __future__ import annotations

from . import env_paths, errors
from .runtime import ToolContext

VALID_ACTIONS = ("status", "fetch", "review", "push", "reject")


def twitter_archive(ctx: ToolContext, payload: dict) -> dict:
    """原生推特归档工具入口（P5-4b 扩展点）。"""
    action = str(payload.get("action") or "status").strip()
    if action not in VALID_ACTIONS:
        raise errors.invalid_input(f"action 必须是 {' / '.join(VALID_ACTIONS)}")
    if action == "status":
        status = env_paths.describe_twitter_status(ctx.env)
        return {
            "action": "status",
            "implemented": False,
            "nextPhase": "P5-4b",
            **status,
            "note": "当前为 P5-4a 环境变量自检接口；完整抓取/暂存/推库引擎将在 P5-4b 接入。",
        }
    raise errors.tool_not_implemented(
        "twitter.archive",
        f"twitter.archive(action={action!r}) 将在 P5-4b 接入完整抓取引擎；当前可先用 action='status' 检查环境变量。",
    )
