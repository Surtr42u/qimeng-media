"""Shared local state and non-overwriting file operations; no network side effects."""
import hashlib
import json
import os
import re
import shutil
import sys
import tempfile
from datetime import datetime, timezone
from pathlib import Path

MEDIA_EXTS = {'.jpg', '.jpeg', '.png', '.webp', '.gif', '.mp4', '.webm'}
LEDGER = '归档账本.json'
SOURCE = '1 来源.txt'
DESCRIPTION = '图片说明与对应推文.txt'
STAGING = '.staging_meta.json'


def configure_console():
    # Windows pipes may otherwise use a legacy code page that cannot print handles.
    for stream in (sys.stdout, sys.stderr):
        if hasattr(stream, 'reconfigure'):
            stream.reconfigure(encoding='utf-8', errors='backslashreplace')


def load_json(path, default=None):
    path = Path(path)
    if not path.exists():
        return {} if default is None else default
    with path.open(encoding='utf-8-sig') as stream:
        value = json.load(stream)
    if not isinstance(value, dict):
        raise ValueError(f'Expected a JSON object: {path}')
    return value


def atomic_text(path, text):
    path = Path(path)
    path.parent.mkdir(parents=True, exist_ok=True)
    fd, temporary = tempfile.mkstemp(prefix='.' + path.name + '.', dir=path.parent)
    try:
        with os.fdopen(fd, 'w', encoding='utf-8', newline='\n') as stream:
            stream.write(text)
            stream.flush()
            os.fsync(stream.fileno())
        os.replace(temporary, path)
    finally:
        if os.path.exists(temporary):
            os.unlink(temporary)


def atomic_json(path, value):
    atomic_text(path, json.dumps(value, ensure_ascii=False, indent=2) + '\n')


def sha256(path):
    digest = hashlib.sha256()
    with open(path, 'rb') as stream:
        for block in iter(lambda: stream.read(1024 * 1024), b''):
            digest.update(block)
    return digest.hexdigest()


def inside(root, relative):
    root = Path(root).resolve()
    relative = Path(relative)
    if relative.is_absolute() or '..' in relative.parts:
        raise ValueError(f'Unsafe relative path: {relative}')
    result = (root / relative).resolve()
    if result == root or not result.is_relative_to(root):
        raise ValueError(f'Path escapes root: {relative}')
    return result


def media_files(root):
    root = Path(root)
    for directory, dirs, files in os.walk(root, followlinks=False):
        dirs[:] = [d for d in dirs if not d.startswith('.') and not Path(directory, d).is_symlink()]
        for name in sorted(files):
            path = Path(directory, name)
            if not name.startswith('.') and not path.is_symlink() and path.suffix.lower() in MEDIA_EXTS:
                yield path


def clean_filename(name):
    name = re.sub(r'[\x00-\x1f\\/*?:"<>|]', '_', str(name)).strip().rstrip('. ')
    if not name or name in {'.', '..'}:
        raise ValueError('Empty filename')
    if re.match(r'^(CON|PRN|AUX|NUL|COM[1-9]|LPT[1-9])(?:\.|$)', name, re.I):
        name = '_' + name
    path = Path(name)
    return path.stem[:140] + path.suffix.lower()


def unique_path(directory, name):
    directory = Path(directory)
    name = clean_filename(name)
    if not directory.exists():
        return directory / name
    used = {p.name.casefold() for p in directory.iterdir()}
    path = Path(name)
    stem, suffix = path.stem, path.suffix
    if re.match(r'^\d{4}-\d{2}-\d{2}_\d{2}-\d{2}-\d{2}_\d+$', stem):
        candidate = name
        index = 2
        while candidate.casefold() in used:
            candidate = f'{stem}_{index}{suffix}'
            index += 1
        return directory / candidate
    match = re.match(r'^(.+)_(\d+)$', stem)
    base = match.group(1) if match else stem
    req_idx = int(match.group(2)) if match else None
    series_re = re.compile(rf'^{re.escape(base)}(?:_(\d+))?$', re.I)
    max_idx = 0
    for existing in directory.iterdir():
        m = series_re.match(existing.stem)
        if m:
            max_idx = max(max_idx, int(m.group(1)) if m.group(1) is not None else 1)
    if req_idx is not None and name.casefold() not in used:
        return directory / name
    if max_idx == 0 and name.casefold() not in used:
        return directory / name
    index = max(max_idx + 1, 2)
    candidate = f'{base}_{index}{suffix}'
    while candidate.casefold() in used:
        index += 1
        candidate = f'{base}_{index}{suffix}'
    return directory / candidate


def copy_new(source, destination):
    """Publish a complete copy atomically without overwriting an existing file."""
    destination = Path(destination)
    destination.parent.mkdir(parents=True, exist_ok=True)
    fd, temporary = tempfile.mkstemp(prefix='.copy-', dir=destination.parent)
    os.close(fd)
    try:
        shutil.copy2(source, temporary)
        if os.name == 'nt':
            # Windows rename fails if the destination exists, including on exFAT.
            os.rename(temporary, destination)
        else:
            os.link(temporary, destination)
    finally:
        if os.path.exists(temporary):
            os.unlink(temporary)


def date_value(value):
    if not value or value == '未知':
        return None
    try:
        parsed = datetime.fromisoformat(str(value).strip().replace('Z', '+00:00'))
    except ValueError:
        raise ValueError(f'Invalid timestamp: {value}') from None
    if parsed.tzinfo is None:
        parsed = parsed.replace(tzinfo=timezone.utc)
    return parsed.astimezone(timezone.utc)


def date_string(value):
    parsed = date_value(value)
    return parsed.strftime('%Y-%m-%d %H:%M:%S') if parsed else None


def now():
    return datetime.now(timezone.utc).isoformat(timespec='seconds')


def media_key(item):
    tweet_id = str(item.get('tweet_id') or '')
    num = int(item.get('num') or 1)
    if not tweet_id.isdigit() or num < 1:
        raise ValueError('Media is missing a valid tweet_id / num')
    return f'{tweet_id}:{num}'


def read_stage(path):
    value = load_json(path)
    if value.get('schema_version') == 2:
        value.setdefault('records', {})
        return value
    # Legacy manifests have no reliable attachment index. Preserve every entry;
    # do not invent a tweet_id/num identity from a human filename.
    records = {}
    for name, record in value.items():
        if not name.startswith('_') and isinstance(record, dict):
            records['legacy:' + name] = dict(record, filename=name, status='staged')
    return {'schema_version': 2, 'records': records,
            'latest_scanned_tweet_date': value.get('_latest_tweet_date'),
            'latest_scanned_tweet_id': value.get('_latest_tweet_id')}


def update_progress(state):
    records = state.setdefault('media_records', {})
    archived = [r for r in records.values() if r.get('status') == 'archived' and r.get('date')]
    if archived:
        latest = max(archived, key=lambda r: date_value(r['date']))
        previous = date_value(state.get('latest_archived_tweet_date'))
        if previous is None or date_value(latest['date']) >= previous:
            state['latest_archived_tweet_date'] = latest['date']
            state['latest_tweet_id'] = latest.get('tweet_id', '')
    state['schema_version'] = 2
    state['last_sync_time'] = now()


def write_description(root, state):
    lines = [f"博主：@{state.get('author', '')}", '时间统一为 UTC；文件身份以推文 ID＋媒体序号记录。', '']
    for key, record in sorted(state.get('media_records', {}).items()):
        if record.get('status') == 'archived':
            lines.extend([f"• {record.get('filename', '')}", f"   - 媒体键: {key}",
                          f"   - 发布时间: {record.get('date', '')}",
                          f"   - 推文: https://x.com/i/status/{record.get('tweet_id', '')}",
                          f"   - 推文文案: {record.get('content', '')}", ''])
    # Keep legacy notes for media not represented by the new structured ledger.
    previous = Path(root) / DESCRIPTION
    legacy = Path(root) / '历史图片说明.txt'
    if previous.exists() and not legacy.exists():
        copy_new(previous, legacy)
    atomic_text(previous, '\n'.join(lines))
