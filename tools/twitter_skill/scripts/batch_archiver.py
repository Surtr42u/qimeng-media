"""Registry-driven ingestion. Staging is the default; phone delivery is explicit."""
import argparse
from pathlib import Path
from archive_common import atomic_json, load_json, now
from archiver import DEFAULT_STAGE_DIR, archive_author
from sync_phone import DEFAULT_PHONE_BASE, find_adb, sync_author_to_phone

DEFAULT_REGISTRY_PATH = Path(__file__).resolve().parent.parent / 'targets_registry.json'


def load_registry(registry_path=DEFAULT_REGISTRY_PATH):
    return load_json(registry_path)


def save_registry(data, registry_path=DEFAULT_REGISTRY_PATH):
    data['updated_at'] = now()
    atomic_json(registry_path, data)


def main():
    parser = argparse.ArgumentParser(description='批量增量归档；默认先下载到待审区')
    parser.add_argument('--registry', default=str(DEFAULT_REGISTRY_PATH))
    parser.add_argument('--target')
    placement = parser.add_mutually_exclusive_group()
    placement.add_argument('--stage', action='store_true', help='预审暂存（默认）')
    placement.add_argument('--direct', action='store_true', help='跳过预审，直接入电脑库')
    parser.add_argument('--stage-dir', default=str(DEFAULT_STAGE_DIR))
    phone = parser.add_mutually_exclusive_group()
    phone.add_argument('--sync-phone', action='store_true', help='仅配合 --direct 推送手机')
    phone.add_argument('--no-phone', action='store_true')
    parser.add_argument('--serial')
    parser.add_argument('--full', action='store_true', help='全量扫描查漏；默认按已有断点过滤旧媒体')
    parser.add_argument('--cookies')
    parser.add_argument('--delay', type=float, default=0.5)
    args = parser.parse_args()
    if args.sync_phone and not args.direct:
        parser.error('--sync-phone requires --direct; reviewed staging uses push_staged.py')
    try:
        registry = load_registry(args.registry)
        targets = [t for t in registry.get('targets', []) if not args.target or
                   args.target.casefold() in {t.get('name', '').casefold(), t.get('author_handle', '').casefold()}]
        if not targets:
            raise ValueError('No matching targets in registry')
        failed = False
        for target in targets:
            try:
                print(f"开始处理：{target['name']}")
                stage = None if args.direct else str(Path(args.stage_dir) / target['name'])
                result = archive_author(
                    out_dir=target['local_dir'], user=target['author_handle'],
                    cookies=args.cookies, delay=args.delay, incremental=not args.full,
                    subfolder=target.get('media_subfolder'),
                    strict_min_date=target.get('strict_min_date'), stage_dir=stage)
                failed = bool(result['failed']) or failed
                if args.direct:
                    target.update(last_sync_time=now(), total_images_indexed=result['total_media_count'])
                    for source, field in [('latest_date', 'latest_archived_tweet_date'), ('latest_id', 'latest_tweet_id')]:
                        if result.get(source):
                            target[field] = result[source]
                    save_registry(registry, args.registry)
                    if args.sync_phone:
                        adb = find_adb()
                        if not adb:
                            raise RuntimeError('Local archive saved; ADB unavailable, phone sync remains pending')
                        sync_author_to_phone(adb, target['local_dir'],
                                             phone_base=registry.get('default_phone_base', DEFAULT_PHONE_BASE),
                                             serial=args.serial,
                                             phone_rel_path=target.get('phone_rel_path') or target['name'])
            except Exception as exc:
                failed = True
                print(f"{target['name']} 未全部完成：{exc}")
        return 1 if failed else 0
    except Exception as exc:
        print(f'批量任务中止：{exc}')
        return 1


if __name__ == '__main__':
    from archive_common import configure_console
    configure_console()
    raise SystemExit(main())
