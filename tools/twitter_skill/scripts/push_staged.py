"""Commit reviewed media with durable filenames and resumable phone delivery."""
import argparse
from pathlib import Path

from archive_common import (LEDGER, SOURCE, STAGING, atomic_json, atomic_text, clean_filename,
                            copy_new, date_value, inside, load_json, media_files, now,
                            read_stage, sha256, unique_path, update_progress, write_description)
from archiver import DEFAULT_STAGE_DIR
from sync_phone import DEFAULT_PHONE_BASE, find_adb, sync_author_to_phone

DEFAULT_REGISTRY_PATH = Path(__file__).resolve().parent.parent / 'targets_registry.json'


def _commit_author(author_stage, target, registry, names, sync_phone_device, serial):
    local = Path(target['local_dir']).resolve()
    subfolder = target.get('media_subfolder')
    destination_dir = inside(local, subfolder) if subfolder else local
    if local == author_stage or local.is_relative_to(author_stage) or author_stage.is_relative_to(local):
        raise ValueError('Staging and formal library overlap')
    meta_path = author_stage / STAGING
    if not meta_path.is_file():
        raise ValueError('Staging manifest is missing; refusing to move unidentified media')
    meta = read_stage(meta_path)
    author = target['author_handle']
    if meta.get('author') and meta['author'].casefold() != author.casefold():
        raise ValueError('Staging author does not match the registry')
    state = load_json(local / LEDGER)
    if state.get('author') and state['author'].casefold() != author.casefold():
        raise ValueError('Library author does not match the registry')
    records = state.setdefault('media_records', {})
    # Untracked media must be identified explicitly rather than silently discarded.
    known = {r.get('filename') for r in meta['records'].values() if r.get('filename')}
    extras = [p.name for p in media_files(author_stage) if p.relative_to(author_stage).as_posix() not in known]
    if extras:
        raise ValueError(f'Untracked staged media; restore its manifest association first: {extras}')
    for key, proposed in names.items():
        if key in meta['records']:
            current = meta['records'][key]
            if not isinstance(proposed, str) or Path(proposed).name != proposed or clean_filename(proposed) != proposed:
                raise ValueError(f'Invalid proposed filename: {key}')
            ext = Path(current.get('filename') or ('x.' + current.get('extension', 'jpg'))).suffix.lower()
            if Path(proposed).suffix.lower() != ext:
                raise ValueError(f'Filename mapping must preserve the extension: {key}')
    destination_dir.mkdir(parents=True, exist_ok=True)
    by_digest = {sha256(path): path for path in media_files(local)}
    rejected_hashes = set(state.get('rejected_hashes', []))
    committed = []
    ordered_items = sorted(
        meta['records'].items(),
        key=lambda kv: (kv[1].get('date') or '', int(kv[1].get('num') or 0), kv[0])
    )
    for key, record in ordered_items:
        status = record.get('status')
        if status in {'failed', 'pending'}:
            if records.get(key, {}).get('status') not in {'archived', 'rejected'}:
                records[key] = dict(record)
            continue
        if status == 'rejected':
            records[key] = dict(record, status='rejected')
            if record.get('sha256'):
                rejected_hashes.add(record['sha256'])
            continue
        if status not in {'staged', 'pc_archived', 'archived'}:
            raise ValueError(f'Unknown staging state: {status}')
        source = inside(author_stage, record['filename']) if record.get('filename') else None
        if not source and (status == 'staged' or not record.get('target_filename')):
            raise ValueError(f'Missing staged filename or verified archive reference: {key}')
        if status == 'staged' and not source.exists():
            record['status'] = 'rejected'
            records[key] = dict(record)
            if record.get('sha256'):
                rejected_hashes.add(record['sha256'])
            atomic_json(meta_path, meta)
            continue
        digest = record.get('sha256')
        if source and source.is_file():
            actual = sha256(source)
            if digest and actual != digest:
                raise ValueError(f'Staged media changed since download: {record["filename"]}')
            digest = actual
        if not digest:
            raise ValueError('A missing staged source cannot be committed without its content hash')
        if record.get('target_filename'):
            destination = inside(local, record['target_filename'])
            if source is None and not destination.exists() and digest in by_digest:
                destination = by_digest[digest]
        elif records.get(key, {}).get('status') == 'archived':
            destination = inside(local, records[key]['filename'])
        elif digest in by_digest:
            destination = by_digest[digest]
        else:
            destination = unique_path(destination_dir, names.get(key, source.name))
        record.update(sha256=digest, target_filename=destination.relative_to(local).as_posix())
        # Persist the chosen destination BEFORE copying: retries reuse it, not another suffix.
        atomic_json(meta_path, meta)
        if destination.exists():
            if sha256(destination) != digest:
                raise FileExistsError(f'Destination content conflict: {destination}')
        else:
            if not source or not source.is_file():
                raise FileNotFoundError(f'No remaining verified source: {source}')
            copy_new(source, destination)
            if sha256(destination) != digest:
                raise RuntimeError('Copied content changed; keeping both source and destination for inspection')
        by_digest[digest] = destination
        record['status'] = 'pc_archived'
        records[key] = dict(record, filename=record['target_filename'], status='archived')
        atomic_json(meta_path, meta)
        committed.append(destination)
    state.update(author=author, twitter_url=target.get('twitter_url') or f'https://x.com/{author}',
                 rejected_hashes=sorted(rejected_hashes))
    for field in ('latest_scanned_tweet_date', 'strict_min_date'):
        proposed = meta.get(field)
        if proposed and (not state.get(field) or date_value(proposed) > date_value(state[field])):
            state[field] = proposed
            if field == 'latest_scanned_tweet_date':
                state['latest_scanned_tweet_id'] = meta.get('latest_scanned_tweet_id')
    update_progress(state)
    state['total_images_indexed'] = len(list(media_files(local)))
    atomic_json(local / LEDGER, state)
    atomic_text(local / SOURCE, state['twitter_url'] + '\n')
    write_description(local, state)
    for field in ('latest_archived_tweet_date', 'latest_tweet_id', 'total_images_indexed', 'last_sync_time'):
        if field in state:
            target[field] = state[field]
    phone_ok = True
    if sync_phone_device and committed:
        adb = find_adb()
        if not adb:
            phone_ok = False
            print('电脑入库已保存；未找到 ADB，待审文件与推送状态保留。')
        else:
            transfer = list(set(committed)) + [local / LEDGER, local / SOURCE, local / '图片说明与对应推文.txt']
            try:
                phone_ok = sync_author_to_phone(
                    adb, str(local), phone_base=registry.get('default_phone_base', DEFAULT_PHONE_BASE),
                    files_subset=transfer, serial=serial,
                    phone_rel_path=target.get('phone_rel_path') or target['name'])
                if not phone_ok:
                    raise RuntimeError('Phone synchronization did not acknowledge success')
            except Exception as exc:
                phone_ok = False
                print(f'电脑入库已保存；手机待重试：{exc}')
    meta['phone_status'] = 'synced' if phone_ok and sync_phone_device else ('not_requested' if not sync_phone_device else 'pending')
    atomic_json(meta_path, meta)
    # Only acknowledged files are removed. Failures/pending downloads retain their manifest.
    if phone_ok:
        for record in meta['records'].values():
            if record.get('status') == 'pc_archived':
                record['status'] = 'archived'
                source = inside(author_stage, record['filename']) if record.get('filename') else None
                if source and source.is_file():
                    if sha256(source) != record['sha256']:
                        raise RuntimeError('Staged source changed during transfer; keeping it for inspection')
                    source.unlink()
        atomic_json(meta_path, meta)
        remaining = any(r.get('status') in {'failed', 'pending', 'staged'} for r in meta['records'].values())
        if not remaining:
            # Delete known generated files only; never recursively remove a user's directory.
            for filename in (STAGING, '.metadata.jsonl', '待审推文说明.txt'):
                path = author_stage / filename
                if path.is_file():
                    path.unlink()
            if not any(author_stage.iterdir()):
                author_stage.rmdir()
    return phone_ok and not any(r.get('status') in {'failed', 'pending'} for r in meta['records'].values())


def push_staged_content(stage_dir=DEFAULT_STAGE_DIR, registry_path=DEFAULT_REGISTRY_PATH,
                        sync_phone_device=True, names=None, serial=None):
    stage = Path(stage_dir).resolve()
    if not stage.is_dir():
        print(f'待审目录不存在：{stage}')
        return False
    registry = load_json(registry_path)
    lookup = {t['name']: t for t in registry.get('targets', [])}
    mapping = load_json(names) if names else {}
    successful = True
    for author_stage in sorted(p for p in stage.iterdir() if p.is_dir() and not p.name.startswith('.')):
        target = lookup.get(author_stage.name)
        if not target:
            print(f'未登记博主，已保留待审目录：{author_stage.name}')
            successful = False
            continue
        try:
            result = _commit_author(author_stage, target, registry, mapping, sync_phone_device, serial)
            successful = result and successful
            registry['updated_at'] = now()
            atomic_json(registry_path, registry)
        except Exception as exc:
            successful = False
            print(f'保留 {author_stage.name} 的待审状态，任务未全部完成：{exc}')
    print('全部处理完成。' if successful else '部分任务待重试；请查看保留的待审状态。')
    return successful


def main():
    parser = argparse.ArgumentParser(description='审核后入电脑库并推送手机；失败可原命令重试')
    parser.add_argument('--stage-dir', default=str(DEFAULT_STAGE_DIR))
    parser.add_argument('--registry', default=str(DEFAULT_REGISTRY_PATH))
    parser.add_argument('--names', help='可选 JSON：媒体键到经确认的文件名映射；脚本不做视觉识别')
    parser.add_argument('--no-phone', action='store_true')
    parser.add_argument('--serial')
    args = parser.parse_args()
    try:
        return 0 if push_staged_content(args.stage_dir, args.registry, not args.no_phone,
                                       args.names, args.serial) else 1
    except Exception as exc:
        print(f'入库中止：{exc}')
        return 1


if __name__ == '__main__':
    from archive_common import configure_console
    configure_console()
    raise SystemExit(main())
