"""X/Twitter 归档引擎的审阅、拒收与批量入库动作（review / reject / push）。

零 ``gallery_dl`` / ``requests`` / ``Pillow`` 依赖；不在模块顶层导入 ``twitter_engine``，
而是在调用时通过 ``_engine()`` 经 ``twitter_engine`` 模块访问库/目标解析辅助，
以避免循环导入并兼容对 ``twitter_engine.*`` 的 monkeypatch。
"""
from __future__ import annotations

from datetime import datetime, timezone
from pathlib import Path
from urllib.parse import quote

from . import env_paths, errors
from .twitter_store import (
    LEDGER,
    MAX_PUSH_BATCH,
    MAX_REVIEW_ITEMS_PER_AUTHOR,
    METADATA_LOG,
    REVIEW_NOTE,
    SOURCE,
    STAGING,
    atomic_json,
    atomic_text,
    date_value,
    inside,
    is_recall_protected,
    load_json,
    media_files,
    read_stage,
    sha256_file,
    target_matches,
    update_progress,
    utc_now,
    write_description,
)


def _engine():
    from . import twitter_engine
    return twitter_engine


def _select_stage_authors(stage_root: Path, registry: dict, handle: str | None) -> list[tuple[Path, dict | None]]:
    eng = _engine()
    lookup_by_name = {
        str(t.get("name")): t
        for t in registry.get("targets", [])
        if isinstance(t, dict) and t.get("name")
    }
    selected: list[tuple[Path, dict | None]] = []
    if not eng._is_safe_dir(stage_root):
        return selected
    for author_dir in sorted(p for p in stage_root.iterdir() if eng._is_safe_dir(p) and not p.name.startswith(".")):
        target = lookup_by_name.get(author_dir.name)
        if not handle:
            selected.append((author_dir, target))
            continue
        meta_author = ""
        meta_aliases: list[str] = []
        if (author_dir / STAGING).is_file():
            try:
                meta = read_stage(author_dir / STAGING)
                meta_author = str(meta.get("author") or "")
                meta_aliases = list(meta.get("aliases") or [])
            except Exception:
                pass
        probe = target or {"name": author_dir.name, "author_handle": meta_author, "aliases": meta_aliases}
        if target_matches(probe, handle):
            selected.append((author_dir, target))
    return selected


def action_review(ctx, *, handle: str | None = None) -> dict:
    """只读查看暂存区待审媒体清单、人工删图状态与 [撤回珍藏] 保护项（不回显绝对路径）。"""
    eng = _engine()
    env = dict(getattr(ctx, "env", None) or {})
    stage_root = env_paths.resolve_env_path(env_paths.ENV_TWITTER_STAGE_DIR, env, must_exist=True)
    reg_path = eng._try_registry_path(env)
    registry = eng._load_registry_safe(reg_path)
    selected = eng._select_stage_authors(stage_root, registry, handle)

    authors_out = []
    total_staged = 0
    total_deleted_locally = 0
    for author_dir, target in selected:
        meta_path = author_dir / STAGING
        has_manifest = meta_path.is_file()
        meta = read_stage(meta_path) if has_manifest else {"schema_version": 2, "records": {}}
        records = meta.get("records", {})
        known_files = {r.get("filename") for r in records.values() if r.get("filename")}
        untracked = [
            p.relative_to(author_dir).as_posix()
            for p in media_files(author_dir)
            if p.relative_to(author_dir).as_posix() not in known_files
        ]
        counts = {"staged": 0, "pc_archived": 0, "rejected": 0, "failed": 0, "pending": 0, "archived": 0}
        deleted_locally = 0
        items_preview = []
        for key, rec in sorted(records.items()):
            st = str(rec.get("status") or "unknown")
            if st in counts:
                counts[st] += 1
            fname = rec.get("filename") or rec.get("target_filename") or ""
            present = bool(rec.get("filename") and inside(author_dir, rec["filename"]).is_file())
            is_deleted = (st == "staged" and not present)
            if is_deleted:
                deleted_locally += 1
            if st == "staged" and present:
                total_staged += 1
            if len(items_preview) < MAX_REVIEW_ITEMS_PER_AUTHOR:
                items_preview.append({
                    "mediaKey": key,
                    "filename": fname,
                    "status": st,
                    "filePresent": present,
                    "deletedLocally": is_deleted,
                    "recallProtected": is_recall_protected(fname),
                    "date": rec.get("date"),
                    "tweetUrl": f"https://x.com/i/status/{rec['tweet_id']}" if rec.get("tweet_id") else None,
                    "contentPreview": str(rec.get("content") or "")[:120],
                })
        total_deleted_locally += deleted_locally
        authors_out.append({
            "name": author_dir.name,
            "registered": target is not None,
            "hasManifest": has_manifest,
            "counts": counts,
            "deletedLocallyCount": deleted_locally,
            "untrackedFiles": untracked[:20],
            "untrackedCount": len(untracked),
            "items": items_preview,
            "itemsTruncated": len(records) > MAX_REVIEW_ITEMS_PER_AUTHOR,
        })

    return {
        "action": "review",
        "authorCount": len(authors_out),
        "totalStagedOnDisk": total_staged,
        "totalDeletedLocally": total_deleted_locally,
        "authors": authors_out,
    }


def action_reject(
    ctx,
    *,
    handle: str | None = None,
    media_keys: list[str] | None = None,
    filenames: list[str] | None = None,
    dry_run: bool = False,
) -> dict:
    """固化拒收记录并写入 rejected_hashes 防复活（自动跳过 [撤回珍藏] 保护文件）。"""
    eng = _engine()
    env = dict(getattr(ctx, "env", None) or {})
    stage_root = env_paths.resolve_env_path(env_paths.ENV_TWITTER_STAGE_DIR, env, must_exist=True)
    reg_path = eng._try_registry_path(env)
    registry = eng._load_registry_safe(reg_path)
    selected = eng._select_stage_authors(stage_root, registry, handle)
    if not selected:
        raise errors.precondition_failed("暂存区未找到匹配的博主目录", mutation_rejected=True)

    explicit_keys = {str(k).strip() for k in (media_keys or []) if str(k).strip()}
    explicit_files = {str(f).strip().casefold() for f in (filenames or []) if str(f).strip()}
    api_client = eng._optional_api_client(ctx)
    cos_lib = None
    if api_client is not None:
        try:
            cos_lib = eng.resolve_cos_library(api_client)
        except Exception:
            cos_lib = None

    summary = []
    total_rejected = 0
    total_protected = 0

    for author_dir, target in selected:
        meta_path = author_dir / STAGING
        if not meta_path.is_file():
            continue
        meta = read_stage(meta_path)
        records = meta.get("records", {})
        formal_dir = eng._resolve_target_local_dir(target, cos_lib) if target else None
        formal_state = load_json(formal_dir / LEDGER) if formal_dir and (formal_dir / LEDGER).is_file() else None
        rejected_hashes = set(meta.get("rejected_hashes", []))
        if formal_state:
            rejected_hashes.update(formal_state.get("rejected_hashes", []))

        to_reject: list[tuple[str, dict, str, Path | None]] = []
        protected_skipped: list[str] = []

        for key, rec in sorted(records.items()):
            if rec.get("status") != "staged":
                continue
            fname = str(rec.get("filename") or "")
            fpath = inside(author_dir, fname) if fname else None
            missing_on_disk = fpath is None or not fpath.is_file()
            explicit = (key in explicit_keys) or (fname.casefold() in explicit_files)
            if not missing_on_disk and not explicit:
                continue
            if is_recall_protected(fname):
                protected_skipped.append(key)
                continue
            reason = "deleted_locally" if missing_on_disk else "explicit"
            to_reject.append((key, rec, reason, fpath))

        if not dry_run and to_reject:
            for key, rec, reason, fpath in to_reject:
                if fpath is not None and fpath.is_file():
                    if not rec.get("sha256"):
                        rec["sha256"] = sha256_file(fpath)
                    fpath.unlink()
                rec["status"] = "rejected"
                rec["rejectedReason"] = reason
                if rec.get("sha256"):
                    rejected_hashes.add(rec["sha256"])
            meta["rejected_hashes"] = sorted(rejected_hashes)
            atomic_json(meta_path, meta)
            if formal_dir and formal_state is not None:
                formal_state["rejected_hashes"] = sorted(rejected_hashes)
                formal_records = formal_state.setdefault("media_records", {})
                for key, rec, _reason, _fpath in to_reject:
                    if formal_records.get(key, {}).get("status") != "archived":
                        formal_records[key] = dict(rec, status="rejected")
                atomic_json(formal_dir / LEDGER, formal_state)

        remaining_staged = sum(
            1 for r in records.values()
            if r.get("status") == "staged"
            and (dry_run or r.get("status") == "staged")
        )
        if dry_run:
            remaining_staged -= len(to_reject)
        total_rejected += len(to_reject)
        total_protected += len(protected_skipped)
        summary.append({
            "name": author_dir.name,
            "newlyRejectedCount": len(to_reject),
            "newlyRejectedKeys": [k for k, _, _, _ in to_reject[:50]],
            "protectedSkipped": protected_skipped,
            "remainingStaged": max(0, remaining_staged),
            "rejectedHashCount": len(rejected_hashes),
            "formalLedgerSynced": bool(not dry_run and to_reject and formal_dir and formal_state is not None),
        })

    return {
        "action": "reject",
        "status": "dry_run" if dry_run else "applied",
        "dryRun": dry_run,
        "newlyRejectedCount": total_rejected,
        "protectedSkippedCount": total_protected,
        "authors": summary,
    }


def action_push(
    ctx,
    *,
    handle: str | None = None,
    library_id: str | None = None,
    dry_run: bool = False,
) -> dict:
    """将人工复核后的暂存媒体经 Go 服务端 POST /api/v1/libraries/{id}/ingest-local/batch 推入电脑 COS 库。"""
    eng = _engine()
    if getattr(ctx, "client", None) is None:
        raise errors.configuration_error(
            "twitter.archive(action='push') 需要连接 Go 服务端（QIMENG_API_BASE / QIMENG_API_TOKEN）。",
            mutation_rejected=True,
        )
    env = dict(getattr(ctx, "env", None) or {})
    stage_root = env_paths.resolve_env_path(env_paths.ENV_TWITTER_STAGE_DIR, env, must_exist=True)
    reg_path = eng._try_registry_path(env)
    registry = eng._load_registry_safe(reg_path)

    cos_lib = eng.resolve_cos_library(ctx.client, library_id)
    resolved_lib_id = str(cos_lib["id"])
    selected = eng._select_stage_authors(stage_root, registry, handle)
    if not selected:
        raise errors.precondition_failed("暂存区未找到可推送的博主目录", mutation_rejected=True)

    authors_result = []
    totals = {"ingested": 0, "alreadyPresent": 0, "rejected": 0, "failed": 0}

    for author_dir, target in selected:
        meta_path = author_dir / STAGING
        if not meta_path.is_file():
            raise errors.precondition_failed(
                f"暂存目录 {author_dir.name} 缺少 {STAGING}，拒绝推送未识别媒体。",
                mutation_rejected=True,
            )
        meta = read_stage(meta_path)
        records = meta.get("records", {})
        known = {r.get("filename") for r in records.values() if r.get("filename")}
        extras = [
            p.relative_to(author_dir).as_posix()
            for p in media_files(author_dir)
            if p.relative_to(author_dir).as_posix() not in known
        ]
        if extras:
            raise errors.conflict(
                f"暂存目录 {author_dir.name} 存在未登记媒体，请先人工核对：{extras[:10]}"
            )

        effective_target = target or {
            "name": author_dir.name,
            "author_handle": str(meta.get("author") or ""),
            "aliases": list(meta.get("aliases") or []),
        }
        cos_directory = eng._target_cos_directory(effective_target)
        formal_dir = eng._resolve_target_local_dir(effective_target, cos_lib)
        if formal_dir is not None:
            if formal_dir == author_dir or formal_dir.is_relative_to(author_dir) or author_dir.is_relative_to(formal_dir):
                raise errors.path_unsafe("暂存目录与正式 COS 库目录重叠")

        formal_state = load_json(formal_dir / LEDGER) if formal_dir and (formal_dir / LEDGER).is_file() else {}
        formal_records = formal_state.setdefault("media_records", {})
        rejected_hashes = set(formal_state.get("rejected_hashes", []))
        rejected_hashes.update(meta.get("rejected_hashes", []))

        ordered_items = sorted(
            records.items(),
            key=lambda kv: (kv[1].get("date") or "", int(kv[1].get("num") or 0), kv[0]),
        )

        # 收集本博主待推批次、待拒收项与已归档项
        push_queue: list[tuple[str, dict, Path, str]] = []
        auto_rejected: list[tuple[str, dict]] = []
        already_archived_keys: list[str] = []

        for key, rec in ordered_items:
            st = rec.get("status")
            if st in {"failed", "pending"}:
                continue
            if st == "rejected":
                if rec.get("sha256"):
                    rejected_hashes.add(rec["sha256"])
                continue
            if st in {"pc_archived", "archived"}:
                already_archived_keys.append(key)
                continue
            if st != "staged":
                raise errors.conflict(f"未知的暂存状态：{st!r}（{key}）")
            fname = rec.get("filename")
            if not fname:
                raise errors.conflict(f"暂存记录缺少 filename：{key}")
            src = inside(author_dir, fname)
            if not src.is_file():
                if is_recall_protected(fname):
                    continue
                auto_rejected.append((key, rec))
                continue
            actual_hash = sha256_file(src)
            if rec.get("sha256") and actual_hash != rec["sha256"]:
                raise errors.conflict(f"暂存文件自下载后被修改，拒绝推送：{fname}")
            push_queue.append((key, rec, src, actual_hash))

        if dry_run:
            local_ingest_ready = eng._probe_server_local_ingest_ready(ctx.client)
            entry_preview = {
                "name": author_dir.name,
                "cosDirectory": cos_directory,
                "toPushCount": len(push_queue),
                "toPushPreview": [
                    {"mediaKey": k, "fileName": src.name, "directory": cos_directory}
                    for k, _, src, _ in push_queue[:30]
                ],
                "autoRejectDeletedCount": len(auto_rejected),
                "alreadyArchivedCount": len(already_archived_keys),
                "localIngestReady": local_ingest_ready,
            }
            if local_ingest_ready is False:
                entry_preview["pushWarning"] = (
                    "服务端未配置 QIMENG_INGEST_LOCAL_ROOTS，正式 push 将被拒绝；"
                    "请先在 Go 服务端配置包含暂存目录的读根并重启后端。"
                )
            authors_result.append(entry_preview)
            totals["ingested"] += len(push_queue)
            totals["rejected"] += len(auto_rejected)
            totals["alreadyPresent"] += len(already_archived_keys)
            continue

        # 1) 固化人工删除的拒收项
        for key, rec in auto_rejected:
            rec["status"] = "rejected"
            if rec.get("sha256"):
                rejected_hashes.add(rec["sha256"])
            formal_records[key] = dict(rec, status="rejected")
            totals["rejected"] += 1
        if auto_rejected:
            meta["rejected_hashes"] = sorted(rejected_hashes)
            atomic_json(meta_path, meta)

        # 2) 按 ≤100 批调用 Go 服务端 POST /api/v1/libraries/{id}/ingest-local/batch
        author_ingested = 0
        author_already = len(already_archived_keys)
        author_failed = 0
        failed_details: list[dict] = []
        asset_ids: list[str] = []

        for offset in range(0, len(push_queue), MAX_PUSH_BATCH):
            chunk = push_queue[offset : offset + MAX_PUSH_BATCH]
            req_items = [
                {
                    "sourcePath": str(src),
                    "fileName": src.name,
                    "directory": cos_directory,
                }
                for _, _, src, _ in chunk
            ]
            body = {
                "move": False,
                "duplicatePolicy": "skip",
                "defaults": {"directory": cos_directory, "move": False, "duplicatePolicy": "skip"},
                "items": req_items,
            }
            timeout = max(60.0, min(300.0, 20.0 + len(chunk) * 2.0))
            served = ctx.client.post(
                "/api/v1/libraries/" + quote(resolved_lib_id, safe="") + "/ingest-local/batch",
                json_body=body,
                timeout=timeout,
            )
            if not isinstance(served, dict):
                raise errors.internal_error("Go 服务端批量本机入库响应不是对象")
            resp_items = served.get("items") or served.get("results") or []
            if not isinstance(resp_items, list) or len(resp_items) != len(chunk):
                raise errors.internal_error("Go 服务端批量本机入库返回项数与请求不一致")

            for (key, rec, src, digest), outcome in zip(chunk, resp_items):
                st_out = str((outcome or {}).get("status") or "").lower()
                if st_out in {"ingested", "ok", "created", "already_present", "skipped", "duplicate_skipped"}:
                    asset_id = (outcome or {}).get("assetId") or (outcome or {}).get("id")
                    rel_path = (outcome or {}).get("relPath") or f"{cos_directory}/{src.name}".strip("/")
                    if asset_id:
                        asset_ids.append(str(asset_id))
                    rec.update(
                        sha256=digest,
                        status="archived",
                        assetId=asset_id,
                        target_filename=rel_path,
                    )
                    formal_records[key] = dict(rec, filename=rel_path, status="archived")
                    if st_out in {"already_present", "skipped", "duplicate_skipped"}:
                        author_already += 1
                    else:
                        author_ingested += 1
                    # 确认服务端已入库且哈希一致后，安全清理暂存副本（绝不删 [撤回珍藏]）
                    if src.is_file() and not is_recall_protected(src.name):
                        if sha256_file(src) == digest:
                            src.unlink()
                else:
                    author_failed += 1
                    err_code = (
                        (outcome or {}).get("errorCode")
                        or (outcome or {}).get("code")
                        or (outcome or {}).get("error")
                        or "INGEST_FAILED"
                    )
                    err_msg = str((outcome or {}).get("errorMessage") or "").strip()
                    rec["lastPushError"] = str(err_code)
                    detail = {"mediaKey": key, "fileName": src.name, "error": str(err_code)}
                    if err_msg:
                        detail["message"] = err_msg
                    failed_details.append(detail)
            atomic_json(meta_path, meta)

        # 3) 同步正式账本与注册表断点
        if formal_dir is not None and formal_dir.is_dir():
            author_handle = str(effective_target.get("author_handle") or meta.get("author") or "")
            if meta.get("aliases"):
                formal_state["aliases"] = sorted({*formal_state.get("aliases", []), *meta["aliases"]})
            if meta.get("handle_progress"):
                formal_state.setdefault("handle_progress", {}).update(meta["handle_progress"])
            formal_state.update(
                author=author_handle,
                twitter_url=effective_target.get("twitter_url") or (f"https://x.com/{author_handle}" if author_handle else ""),
                rejected_hashes=sorted(rejected_hashes),
            )
            for field in ("latest_scanned_tweet_date", "strict_min_date"):
                proposed = meta.get(field)
                if proposed and (
                    not formal_state.get(field)
                    or (date_value(proposed) or datetime.min.replace(tzinfo=timezone.utc))
                    > (date_value(formal_state[field]) or datetime.min.replace(tzinfo=timezone.utc))
                ):
                    formal_state[field] = proposed
                    if field == "latest_scanned_tweet_date":
                        formal_state["latest_scanned_tweet_id"] = meta.get("latest_scanned_tweet_id")
            update_progress(formal_state)
            formal_state["total_images_indexed"] = len(list(media_files(formal_dir)))
            atomic_json(formal_dir / LEDGER, formal_state)
            if formal_state.get("twitter_url"):
                atomic_text(formal_dir / SOURCE, formal_state["twitter_url"] + "\n")
            write_description(formal_dir, formal_state)
            if target is not None:
                for field in ("latest_archived_tweet_date", "latest_tweet_id", "total_images_indexed", "last_sync_time"):
                    if field in formal_state:
                        target[field] = formal_state[field]

        # 4) 若该博主暂存区已无待处理/失败项，清理本引擎生成的元数据文件
        remaining = any(r.get("status") in {"failed", "pending", "staged"} for r in records.values())
        if not remaining and author_failed == 0:
            for gen_file in (STAGING, METADATA_LOG, REVIEW_NOTE):
                p = author_dir / gen_file
                if p.is_file():
                    p.unlink()
            try:
                if not any(author_dir.iterdir()):
                    author_dir.rmdir()
            except OSError:
                pass

        totals["ingested"] += author_ingested
        totals["alreadyPresent"] += author_already
        totals["failed"] += author_failed
        authors_result.append({
            "name": author_dir.name,
            "cosDirectory": cos_directory,
            "ingested": author_ingested,
            "alreadyPresent": author_already,
            "rejected": len(auto_rejected),
            "failed": author_failed,
            "assetIds": asset_ids[:50],
            "failedItems": failed_details[:20],
            "stageCleaned": not remaining and author_failed == 0,
        })

    if not dry_run and reg_path is not None and reg_path.is_file() and registry.get("targets"):
        registry["updated_at"] = utc_now()
        atomic_json(reg_path, registry)

    out: dict = {
        "action": "push",
        "status": "dry_run" if dry_run else ("applied" if totals["failed"] == 0 else "partial"),
        "dryRun": dry_run,
        "pushMode": "go_ingest_local_batch_cos_only",
        "libraryId": resolved_lib_id,
        "libraryName": cos_lib.get("name"),
        "libraryKind": cos_lib.get("kind"),
        "totals": totals,
        "authors": authors_result,
    }
    if not dry_run and totals["ingested"] > 0:
        pushed_handles = [a["name"] for a in authors_result if a.get("ingested", 0) > 0]
        handle_hint = "、".join(pushed_handles[:5]) if pushed_handles else "<handle>"
        out["nextAction"] = (
            f"推送完成：请调 author.query(type='cos', q='{handle_hint}') 核查博主 profile.xProfile；"
            "若已设或更新非空 avatarUrl，须紧接调 "
            "research.tool(action='avatar_fetch', urls=[<avatarUrl>], outDir='<授权写根>') → "
            "author.avatar.update(..., verifyReadback=true) 写入离线头像缓存。"
        )
    return out
