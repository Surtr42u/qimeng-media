"""Streaming media ingestion with durable per-attachment retry state."""
import argparse
import json
import os
import re
import tempfile
import time
from pathlib import Path
from urllib.parse import urlsplit

import gallery_dl.config
from gallery_dl import extractor
import requests
from PIL import Image

from archive_common import (LEDGER, SOURCE, STAGING, MEDIA_EXTS, atomic_json, atomic_text,
                            copy_new, date_string, date_value, inside, load_json,
                            media_files, media_key, read_stage, sha256, unique_path,
                            update_progress, write_description)

SCRIPT_DIR = Path(__file__).resolve().parent
CONFIG_PATH = SCRIPT_DIR.parent / 'config_rules.json'
DEFAULT_STAGE_DIR = Path.home() / 'Desktop' / '推特待审推送'


class MediaAccessBlocked(RuntimeError):
    """Stop the whole run after authentication/rate-limit denial."""


class ContentIndex:
    """Only hash files of the right size; verify current bytes before reusing one."""
    def __init__(self, paths):
        self.paths_by_size = {}
        for path in dict.fromkeys(paths):
            if path.is_file() and not path.is_symlink():
                self.add(path)

    def add(self, path):
        self.paths_by_size.setdefault(path.stat().st_size, []).append(path)

    def find(self, size, digest):
        for path in self.paths_by_size.get(size, ()):
            if path.is_file() and not path.is_symlink() and sha256(path) == digest:
                return path
        return None


def load_rules():
    return load_json(CONFIG_PATH, {'character_rules': [], 'special_themes': []})


def scan_existing_files(target_dir):
    paths = list(media_files(target_dir))
    return {p.name.casefold() for p in paths}, set(), len(paths)


def classify_item(item, rules):
    """Text-only suggestion, never proof of visual character identification."""
    full_text = f"{item.get('content', '')} {' '.join(item.get('hashtags', []))}"
    target = next((r['target'] for r in rules.get('character_rules', [])
                   if re.search(r['pattern'], full_text, re.I)), None)
    theme = next((r['theme'] for r in rules.get('special_themes', [])
                  if re.search(r['pattern'], full_text, re.I)), None)
    return '_'.join(x for x in (target, theme) if x) if target else None


def _item(message):
    data = message[2]
    value = {field: str(data.get(field) or '') for field in ('tweet_id', 'content', 'extension')}
    value.update(url=message[1], date=date_string(str(data.get('date') or '')),
                 num=int(data.get('num') or 1), count=int(data.get('count') or 1),
                 hashtags=list(data.get('hashtags') or []))
    value['extension'] = value['extension'].lower() or 'jpg'
    if '.' + value['extension'] not in MEDIA_EXTS or not value['date']:
        raise ValueError('Unsupported media type or missing publication timestamp')
    media_key(value)
    return value


def download_media(session, item, directory, delay=0.5):
    """Check HTTPS CDN, TLS and response integrity, then publish without overwriting."""
    parsed = urlsplit(item['url'])
    if parsed.scheme != 'https' or parsed.hostname not in {'pbs.twimg.com', 'video.twimg.com'}:
        raise ValueError('Media URL must use an HTTPS Twitter media CDN')
    directory = Path(directory)
    stamp = item['date'].replace(':', '-').replace(' ', '_')
    name = f"{stamp}_{item['num']}.{item['extension']}"
    last_error = None
    for attempt in range(3):
        fd, temporary = tempfile.mkstemp(prefix='.download-', dir=directory)
        os.close(fd)
        try:
            with session.get(item['url'], timeout=(10, 45), stream=True,
                             allow_redirects=False) as response:
                response.raise_for_status()
                if response.status_code != 200:
                    raise ValueError(f'Unexpected HTTP status: {response.status_code}')
                size = 0
                with open(temporary, 'wb') as output:
                    for chunk in response.iter_content(chunk_size=256 * 1024):
                        if chunk:
                            output.write(chunk)
                            size += len(chunk)
                expected = response.headers.get('Content-Length')
                if size == 0 or (expected and not response.headers.get('Content-Encoding') and size != int(expected)):
                    raise ValueError('Incomplete media response')
                if item['extension'] not in {'mp4', 'webm'}:
                    with Image.open(temporary) as image:
                        image.verify()
                else:
                    with open(temporary, 'rb') as stream:
                        header = stream.read(32)
                    if not (b'ftyp' in header or header.startswith(b'\x1aE\xdf\xa3')):
                        raise ValueError('Invalid video container header')
                destination = unique_path(directory, name)
                copy_new(temporary, destination)
                return destination
        except (OSError, ValueError, requests.RequestException) as exc:
            last_error = exc
            status = getattr(getattr(exc, 'response', None), 'status_code', None)
            if status in {401, 403, 429}:
                raise MediaAccessBlocked(f'CDN returned {status}; stop and inspect authentication/limits') from exc
            if attempt < 2:
                time.sleep(min(2 ** attempt, 8))
        finally:
            os.unlink(temporary)
            time.sleep(max(delay, 0.0))
    raise RuntimeError(f'Download failed after bounded retries: {last_error}')


def archive_author(out_dir, user=None, cookies=None, delay=0.5, incremental=False,
                   subfolder=None, strict_min_date=None, stage_dir=None):
    target = Path(out_dir).resolve()
    state = load_json(target / LEDGER)
    if not user and (target / SOURCE).exists():
        url = (target / SOURCE).read_text(encoding='utf-8-sig').splitlines()[0].strip()
        user = urlsplit(url).path.strip('/').split('/')[0]
    user = str(user or state.get('author') or '').lstrip('@')
    if not re.fullmatch(r'[A-Za-z0-9_]{1,15}', user):
        raise ValueError('Provide a valid Twitter handle or an existing source file')
    if state.get('author') and str(state['author']).casefold() != user.casefold():
        raise ValueError('Requested handle does not match the existing ledger')
    strict = date_value(strict_min_date or state.get('strict_min_date'))
    cutoff = date_value(state.get('latest_scanned_tweet_date') or state.get('latest_archived_tweet_date'))
    staged = stage_dir is not None
    directory = Path(stage_dir).resolve() if staged else (inside(target, subfolder) if subfolder else target)
    if staged and (directory == target or directory.is_relative_to(target) or target.is_relative_to(directory)):
        raise ValueError('Staging and formal library must be separate directory trees')
    directory.mkdir(parents=True, exist_ok=True)
    if staged:
        working = read_stage(directory / STAGING)
        if working.get('author') and working['author'].casefold() != user.casefold():
            raise ValueError('Staging directory belongs to another author')
        records = working['records']
        if strict:
            working['strict_min_date'] = strict.strftime('%Y-%m-%d %H:%M:%S')
    else:
        working = state
        records = working.setdefault('media_records', {})
        atomic_text(target / SOURCE, f'https://x.com/{user}\n')
    working.update(schema_version=2, author=user, twitter_url=f'https://x.com/{user}')
    formal_records = state.get('media_records', {})
    rejected_hashes = set(state.get('rejected_hashes', []))
    staged_files = []
    if staged:
        for record in records.values():
            if record.get('filename') and record.get('status') in {'staged', 'pending', 'failed'}:
                path = inside(directory, record['filename'])
                if path.is_file():
                    staged_files.append(path)
                elif record['status'] == 'staged':
                    record['status'] = 'rejected'
            if record.get('status') == 'rejected' and record.get('sha256'):
                rejected_hashes.add(record['sha256'])
    content_index = None
    cookie_path = cookies or os.environ.get('TWITTER_COOKIES_FILE')
    if not cookie_path:
        legacy_cookie = SCRIPT_DIR.parent / 'cookies.txt'
        cookie_path = str(legacy_cookie) if legacy_cookie.is_file() else None
    if cookie_path and not Path(cookie_path).is_file():
        raise FileNotFoundError('Configured cookie file does not exist')
    gallery_dl.config.set(('extractor', 'twitter'), 'cookies',
                          str(Path(cookie_path).resolve()) if cookie_path else None)
    rules = load_rules()
    stats = {'downloaded': 0, 'reused': 0, 'skipped': 0, 'failed': 0}
    attempted = {}
    latest = None
    completed = False

    def save():
        if staged:
            atomic_json(directory / STAGING, working)
        else:
            update_progress(working)
            working['total_images_indexed'] = len(list(media_files(target)))
            if strict:
                working['strict_min_date'] = strict.strftime('%Y-%m-%d %H:%M:%S')
            atomic_json(target / LEDGER, working)

    def ingest(item, retry=False):
        nonlocal latest, content_index
        key = media_key(item)
        if key in attempted:
            previous_attempt = records.get(key, {})
            if (attempted[key] >= 2 or previous_attempt.get('status') != 'failed'
                    or previous_attempt.get('url') == item.get('url')):
                return
        attempted[key] = attempted.get(key, 0) + 1
        moment = date_value(item['date'])
        if strict and moment <= strict:
            return
        if latest is None or moment > date_value(latest['date']):
            latest = item
        previous = records.get(key) or formal_records.get(key)
        if (previous is records.get(key) and previous and previous.get('status') in {'pending', 'failed'}
                and previous.get('filename') and previous.get('sha256')):
            root = directory if staged else target
            published = inside(root, previous['filename'])
            if published.is_file():
                if sha256(published) != previous['sha256']:
                    raise ValueError(f'Published media differs from interrupted record: {key}')
                previous['status'] = 'staged' if staged else 'archived'
                stats['reused'] += 1
                save()
                return
        if previous and previous.get('status') in {'rejected', 'archived', 'pc_archived', 'staged'}:
            status = previous['status']
            if status == 'rejected':
                stats['skipped'] += 1
                return
            check_root = directory if status == 'staged' else target
            path_name = previous.get('filename') if status == 'staged' else previous.get('target_filename') or previous.get('filename')
            if path_name and inside(check_root, path_name).is_file():
                stats['skipped'] += 1
                return
            if status == 'staged':
                records[key] = dict(previous, status='rejected')
                if previous.get('sha256'):
                    rejected_hashes.add(previous['sha256'])
                save()
                stats['skipped'] += 1
                return
        if incremental and cutoff and moment < cutoff and not retry:
            stats['skipped'] += 1
            return
        records[key] = dict(item, status='pending', candidate_name=classify_item(item, rules))
        save()
        try:
            if content_index is None:
                content_index = ContentIndex([*media_files(target), *staged_files])
            with tempfile.TemporaryDirectory(prefix='.ingest-', dir=directory) as scratch:
                incoming = download_media(session, item, Path(scratch), delay)
                digest = sha256(incoming)
                records[key]['sha256'] = digest
                if digest in rejected_hashes:
                    records[key]['status'] = 'rejected'
                    stats['skipped'] += 1
                else:
                    path = content_index.find(incoming.stat().st_size, digest)
                    if path is None:
                        path = unique_path(directory, incoming.name)
                        root = directory if staged else target
                        records[key]['filename'] = path.relative_to(root).as_posix()
                        save()  # Recover the chosen name if publication precedes a crash.
                        if os.name == 'nt':
                            os.rename(incoming, path)  # Same volume, no replacement on Windows.
                        else:
                            os.link(incoming, path)
                        content_index.add(path)
                        stats['downloaded'] += 1
                    else:
                        stats['reused'] += 1
                    if staged and path.is_relative_to(target):
                        records[key].update(status='pc_archived', target_filename=path.relative_to(target).as_posix())
                    else:
                        root = directory if staged else target
                        records[key].update(status='staged' if staged else 'archived',
                                            filename=path.relative_to(root).as_posix())
        except Exception as exc:
            records[key].update(status='failed', error=str(exc))
            stats['failed'] += 1
            if isinstance(exc, MediaAccessBlocked):
                save()
                raise
        save()

    try:
        with requests.Session() as session:
            session.headers.update({'User-Agent': 'Mozilla/5.0', 'Referer': 'https://x.com/'})
            pending = dict(formal_records)
            pending.update(records)
            for record in list(pending.values()):
                if record.get('status') in {'failed', 'pending'} and record.get('url'):
                    ingest(record, retry=True)
            stream = extractor.find(f'https://x.com/{user}/timeline')
            if stream is None:
                raise RuntimeError('gallery-dl did not provide a Twitter extractor')
            with (directory / '.metadata.jsonl').open('a', encoding='utf-8') as log:
                for message in stream:
                    if message[0] != 3:
                        continue
                    item = _item(message)
                    log.write(json.dumps(item, ensure_ascii=False) + '\n')
                    log.flush()
                    # Pinned posts can be out of order. Filter old items, never early-break.
                    ingest(item)
            completed = True
    finally:
        stats['failed'] = sum(records.get(key, {}).get('status') == 'failed' for key in attempted)
        if completed and latest:
            old_scan = date_value(working.get('latest_scanned_tweet_date'))
            if old_scan is None or date_value(latest['date']) >= old_scan:
                working['latest_scanned_tweet_date'] = latest['date']
                working['latest_scanned_tweet_id'] = latest['tweet_id']
        working['last_run_stats'] = stats
        working['scan_complete'] = completed
        save()
        if staged:
            lines = ['发布时间为 UTC。candidate_name 仅为文案建议，尚未视觉确认。',
                     '可删除不想要的媒体；不要删除隐藏的状态文件。', '']
            for key, record in records.items():
                filename = record.get('filename') or record.get('target_filename') or ''
                lines.append(f"{key} | {filename} | {record.get('status')} | 建议: {record.get('candidate_name') or '待确认'}\n{record.get('content', '')}\n")
            atomic_text(directory / '待审推文说明.txt', '\n'.join(lines))
        else:
            write_description(target, working)
    print(f"完成：新增文件 {stats['downloaded']}，同内容复用 {stats['reused']}，跳过 {stats['skipped']}，失败 {stats['failed']}；{'待审' if staged else '已入库'}")
    return dict(stats, author=user, staged=staged, stage_dir=str(directory) if staged else None,
                latest_date=working.get('latest_archived_tweet_date'), latest_id=working.get('latest_tweet_id'),
                strict_min_date=working.get('strict_min_date'),
                total_media_count=len(list(media_files(target))), scan_complete=completed)


def main():
    parser = argparse.ArgumentParser(description='推特媒体归档：默认先暂存，失败项持久重试')
    parser.add_argument('--user')
    parser.add_argument('--out', required=True)
    parser.add_argument('--subfolder')
    mode = parser.add_mutually_exclusive_group()
    mode.add_argument('--incremental', action='store_true')
    mode.add_argument('--full', action='store_true', help='完整扫描；不带增量参数时也是完整扫描')
    placement = parser.add_mutually_exclusive_group()
    placement.add_argument('--stage-dir')
    placement.add_argument('--direct', action='store_true', help='直接入电脑库，跳过人工预审')
    parser.add_argument('--min-date', help='UTC 历史下限（不抓取等于或早于此时的媒体）')
    parser.add_argument('--cookies', help='外部 Netscape Cookie 文件；也可设 TWITTER_COOKIES_FILE')
    parser.add_argument('--delay', type=float, default=0.5)
    args = parser.parse_args()
    stage = None if args.direct else args.stage_dir or str(DEFAULT_STAGE_DIR / Path(args.out).name)
    try:
        result = archive_author(args.out, args.user, args.cookies, args.delay, args.incremental,
                                args.subfolder, args.min_date, stage)
        return 1 if result['failed'] else 0
    except Exception as exc:
        print(f'归档中止，已有状态已保留：{exc}')
        return 1


if __name__ == '__main__':
    from archive_common import configure_console
    configure_console()
    raise SystemExit(main())
