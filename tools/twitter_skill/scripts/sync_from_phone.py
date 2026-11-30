"""Preview phone-to-PC reconciliation; apply moves removals into local quarantine."""
import argparse
import shlex
import tempfile
import uuid
from pathlib import Path, PurePosixPath

from archive_common import (LEDGER, MEDIA_EXTS, atomic_json, copy_new, inside, load_json,
                            media_files, now, sha256, write_description)
from sync_phone import (DEFAULT_PHONE_BASE, author_phone_dir, connected_serial, find_adb, remote_sha256,
                        run_adb, snapshot_phone)

SKILL_DIR = Path(__file__).resolve().parent.parent
DEFAULT_REGISTRY_PATH = SKILL_DIR / 'targets_registry.json'


def _valid_media(relative):
    path = PurePosixPath(relative)
    return (path.suffix.lower() in MEDIA_EXTS
            and all(not part.startswith('.') for part in path.parts))


def reverse_sync_author(adb_bin, local_dir, phone_dir, clean_trash=False,
                        apply=False, allow_empty=False, serial=None):
    root = Path(local_dir).resolve()
    if not root.is_dir():
        raise FileNotFoundError(root)
    serial = connected_serial(adb_bin, serial)
    raw = snapshot_phone(adb_bin, serial, phone_dir)  # Errors MUST propagate.
    remote = {rel: path for rel, path in raw.items() if _valid_media(rel)}
    local = {path.relative_to(root).as_posix(): path for path in media_files(root)}
    if not remote and local and not allow_empty:
        raise RuntimeError('Phone media listing is empty; refusing to infer mass deletion (inspect the path/device)')
    # Validate every phone path before creating a plan, and reject Windows case collisions.
    seen = set()
    for rel in remote:
        path = inside(root, rel)
        if path.name.rstrip('. ') != path.name or any(c in rel for c in ':*?"<>|'):
            raise ValueError('Phone filename cannot be safely represented on Windows')
        if rel.casefold() in seen:
            raise ValueError('Phone contains filenames that collide on Windows')
        seen.add(rel.casefold())
    removed = [rel for rel in local if rel not in remote and '[撤回珍藏]' not in rel]
    protected = [rel for rel in local if rel not in remote and '[撤回珍藏]' in rel]
    added = [rel for rel in remote if rel not in local]
    # Same-name differences are reported as conflicts, not overwritten.
    conflicts = [rel for rel in local if rel in remote
                 and sha256(local[rel]) != remote_sha256(adb_bin, serial, remote[rel])]
    plan = {'device': serial, 'phone_dir': phone_dir, 'local_dir': str(root),
            'created_at': now(), 'remove_to_quarantine': removed, 'pull': added,
            'protected_retained': protected, 'content_conflicts': conflicts,
            'trash_candidates': [rel for rel in raw if any(p.startswith('.trashed') for p in PurePosixPath(rel).parts)]}
    print(f"反向同步计划：隔离 {len(removed)}，拉取 {len(added)}，保护保留 {len(protected)}，内容冲突 {len(conflicts)}。")
    for rel in removed:
        print(f'  隔离: {rel}')
    for rel in added:
        print(f'  拉取: {rel}')
    if not apply:
        print('当前为预览；没有修改电脑或手机文件。检查后添加 --apply 执行。')
        return plan
    if conflicts:
        raise RuntimeError('Resolve same-name content conflicts before applying the plan')
    state = load_json(root / LEDGER)  # Corrupt state must stop before mutations.
    run_id = uuid.uuid4().hex
    quarantine = root / '.sync_quarantine' / run_id
    # Fully stage and verify all incoming files before moving any existing local media.
    with tempfile.TemporaryDirectory(prefix='.reverse-incoming-', dir=root) as temporary:
        incoming = Path(temporary)
        for rel in added:
            destination = inside(incoming, rel)
            destination.parent.mkdir(parents=True, exist_ok=True)
            run_adb(adb_bin, ['-s', serial, 'pull', remote[rel], str(destination)], timeout=1800)
            if not destination.is_file() or sha256(destination) != remote_sha256(adb_bin, serial, remote[rel]):
                raise RuntimeError(f'Incoming file verification failed: {rel}')
        # Recheck the listing immediately before applying to avoid using a stale plan.
        if snapshot_phone(adb_bin, serial, phone_dir) != raw:
            raise RuntimeError('Phone contents changed during verification; rerun the preview')
        quarantine.mkdir(parents=True, exist_ok=False)
        atomic_json(quarantine / 'sync_plan.json', plan)
        rejected_hashes = set(state.get('rejected_hashes', []))
        for rel in removed:
            source = local[rel]
            digest = sha256(source)
            rejected_hashes.add(digest)
            destination = inside(quarantine, rel)
            destination.parent.mkdir(parents=True, exist_ok=True)
            # Both paths resolve under this selected root; no shell is involved.
            source.rename(destination)
            for record in state.get('media_records', {}).values():
                if record.get('filename', '').replace('\\', '/') == rel:
                    record.update(status='rejected', sha256=digest, rejected_at=now())
            state['rejected_hashes'] = sorted(rejected_hashes)
            atomic_json(root / LEDGER, state)
        for rel in added:
            destination = inside(root, rel)
            destination.parent.mkdir(parents=True, exist_ok=True)
            if destination.exists():
                raise FileExistsError(f'Local file appeared during sync: {rel}')
            # Exclusive publish, followed by cleanup of the verified incoming copy.
            copy_new(inside(incoming, rel), destination)
        state['rejected_hashes'] = sorted(rejected_hashes)
        state['total_images_indexed'] = len(list(media_files(root)))
        state['last_reverse_sync_time'] = now()
        state['schema_version'] = 2
        atomic_json(root / LEDGER, state)
        write_description(root, state)
    if clean_trash:
        for rel in plan['trash_candidates']:
            # Directory ownership and containment were checked by snapshot_phone.
            run_adb(adb_bin, ['-s', serial, 'shell', 'rm -f ' + shlex.quote(raw[rel])])
    plan['applied'] = True
    plan['quarantine_dir'] = str(quarantine)
    atomic_json(quarantine / 'sync_plan.json', plan)
    print(f'完成。移除项可从 {quarantine} 恢复；手机回收站默认保留。')
    return plan


def main():
    parser = argparse.ArgumentParser(description='以手机为准生成反向同步计划；默认只预览')
    parser.add_argument('--registry', default=str(DEFAULT_REGISTRY_PATH))
    parser.add_argument('--target')
    parser.add_argument('--serial')
    parser.add_argument('--apply', action='store_true', help='执行计划；移除项进入电脑隔离区')
    parser.add_argument('--allow-empty', action='store_true', help='明确允许空手机相册；仍保护撤回珍藏')
    parser.add_argument('--clean-trash', action='store_true', help='配合 --apply 永久清除该相册 .trashed 文件')
    args = parser.parse_args()
    if args.clean_trash and not args.apply:
        parser.error('--clean-trash requires --apply')
    try:
        adb = find_adb()
        if not adb:
            raise RuntimeError('ADB is unavailable')
        registry = load_json(args.registry)
        targets = [t for t in registry.get('targets', []) if not args.target or
                   args.target.casefold() in {t.get('name', '').casefold(), t.get('author_handle', '').casefold()}]
        if not targets:
            raise ValueError('No matching targets')
        for target in targets:
            phone_dir = author_phone_dir(registry.get('default_phone_base', DEFAULT_PHONE_BASE), target.get('phone_rel_path') or target['name'])
            reverse_sync_author(adb, target['local_dir'], phone_dir, args.clean_trash,
                                args.apply, args.allow_empty, args.serial)
            if args.apply:
                target['total_images_indexed'] = len(list(media_files(target['local_dir'])))
        if args.apply:
            registry['updated_at'] = now()
            atomic_json(args.registry, registry)
        return 0
    except Exception as exc:
        print(f'反向同步中止：{exc}')
        return 1


if __name__ == '__main__':
    from archive_common import configure_console
    configure_console()
    raise SystemExit(main())
