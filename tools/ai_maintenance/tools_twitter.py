"""原生 X/Twitter COS 博主归档工具（twitter.archive）。

安全红线（Phase 5 D-18 / §19）：
- 全部路径与 Cookie 仅经 env_paths 声明的环境变量读取，零硬编码本机路径/私人账号/Cookie；
- push 固定经 Go 服务端 POST /api/v1/libraries/{id}/ingest-local/batch 仅入电脑 COS 库，
  绝不触发老式 ADB 同步手机；
- 可选抓取依赖缺失或配置缺失时返回结构化中文提示，绝不因 ImportError 拖垮 MCP server。
"""
from __future__ import annotations

from . import errors, twitter_engine
from .runtime import ToolContext

VALID_ACTIONS = ("status", "fetch", "review", "reject", "push")


def _clean_optional_str(payload: dict, key: str, *, max_len: int = 200) -> str | None:
    raw = payload.get(key)
    if raw is None:
        return None
    if not isinstance(raw, str):
        raise errors.invalid_input(f"{key} 必须是字符串")
    val = raw.strip()
    if not val:
        return None
    if len(val) > max_len or any(ord(ch) < 32 for ch in val):
        raise errors.invalid_input(f"{key} 长度超限或含非法控制字符")
    return val


def twitter_archive(ctx: ToolContext, payload: dict) -> dict:
    """原生推特归档工具入口：status / fetch / review / reject / push。"""
    action = str(payload.get("action") or "status").strip().lower()
    if action not in VALID_ACTIONS:
        raise errors.invalid_input(f"action 必须是 {' / '.join(VALID_ACTIONS)}")

    handle = _clean_optional_str(payload, "handle", max_len=120)
    library_id = _clean_optional_str(payload, "libraryId", max_len=120)
    dry_run = bool(payload.get("dryRun", False))
    max_tweets = payload.get("maxTweets")
    if max_tweets is not None:
        if type(max_tweets) is not int or not 1 <= max_tweets <= 500:
            raise errors.invalid_input("maxTweets 必须是 1..500 的整数")

    try:
        if action == "status":
            return twitter_engine.action_status(ctx)
        if action == "fetch":
            return twitter_engine.action_fetch(
                ctx, handle=handle, max_tweets=max_tweets, dry_run=dry_run
            )
        if action == "review":
            return twitter_engine.action_review(ctx, handle=handle)
        if action == "reject":
            media_keys = payload.get("mediaKeys") if isinstance(payload.get("mediaKeys"), list) else None
            filenames = payload.get("filenames") if isinstance(payload.get("filenames"), list) else None
            return twitter_engine.action_reject(
                ctx, handle=handle, media_keys=media_keys, filenames=filenames, dry_run=dry_run
            )
        if action == "push":
            return twitter_engine.action_push(
                ctx, handle=handle, library_id=library_id, dry_run=dry_run
            )
    except twitter_engine.DependencyMissingError as exc:
        raise errors.configuration_error(
            str(exc),
            details={"missingDependencies": exc.missing_packages},
            mutation_rejected=True,
        ) from None
    except twitter_engine.MediaAccessBlocked as exc:
        raise errors.ToolError(
            "TWITTER_ACCESS_BLOCKED",
            str(exc),
            category="remote",
            exit_code=1,
            recovery="检查 QIMENG_TWITTER_COOKIES_FILE 有效性或等待限流解除后重试；断点已保护未推进。",
        ) from None

    raise errors.invalid_input(f"不支持的 action：{action}")
