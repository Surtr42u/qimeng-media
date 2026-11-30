"""Refresh inventory while preserving authoritative progress and rejection state."""
import argparse
from pathlib import Path
import re
from PIL import Image, ImageOps
from archive_common import LEDGER, SOURCE, atomic_json, atomic_text, load_json, media_files, now, sha256


def compute_dhash(img_path, hash_size=16):
    try:
        with Image.open(img_path) as original:
            image = ImageOps.exif_transpose(original).convert('L')
            image = image.resize((hash_size + 1, hash_size), Image.Resampling.LANCZOS)
            pixels = image.load()
            value = 0
            for row in range(hash_size):
                for col in range(hash_size):
                    value = (value << 1) | (pixels[col, row] > pixels[col + 1, row])
            return f'{value:0{hash_size * hash_size // 4}x}'
    except (OSError, ValueError):
        return None


def scan_and_build(folder_path, user=None, twitter_url=None, compute_hashes=False):
    root = Path(folder_path).resolve()
    if not root.is_dir():
        raise FileNotFoundError(root)
    manifest = load_json(root / LEDGER)
    source = root / SOURCE
    if not twitter_url and source.exists():
        lines = source.read_text(encoding='utf-8-sig').splitlines()
        twitter_url = lines[0].strip() if lines else None
    if user and manifest.get('author') and manifest['author'].casefold() != user.casefold():
        raise ValueError('Handle conflicts with the existing ledger')
    files = list(media_files(root))
    inventory = []
    dates = []
    for path in files:
        rel = path.relative_to(root).as_posix()
        entry = {'filename': rel, 'size': path.stat().st_size}
        match = re.search(r'(\d{4}-\d{2}-\d{2})_(\d{2})-(\d{2})-(\d{2})', path.name)
        if match:
            dates.append(f'{match[1]} {match[2]}:{match[3]}:{match[4]}')
        if compute_hashes:
            entry['sha256'] = sha256(path)
            if path.suffix.lower() not in {'.mp4', '.webm'}:
                entry['dhash'] = compute_dhash(path)
        inventory.append(entry)
    # Filename timestamps are hints, never a trusted extractor watermark.
    manifest.update(schema_version=2, last_inventory_time=now(), total_images_indexed=len(files),
                    inventory=inventory,
                    filename_date_range={'oldest': min(dates) if dates else None,
                                         'latest': max(dates) if dates else None})
    if user:
        manifest['author'] = user.lstrip('@')
    if twitter_url:
        manifest['twitter_url'] = twitter_url
    manifest.setdefault('media_records', {})
    atomic_json(root / LEDGER, manifest)
    if not source.exists() and twitter_url:
        atomic_text(source, twitter_url + '\n')
    print(f'库存已更新：{len(files)} 个媒体。已有断点、历史下限与拒收记录均保留。')
    return manifest


def main():
    parser = argparse.ArgumentParser(description='刷新图库库存；不从文件名推断归档断点')
    parser.add_argument('--dir', required=True)
    parser.add_argument('--user')
    parser.add_argument('--url')
    parser.add_argument('--hash', action='store_true')
    args = parser.parse_args()
    try:
        scan_and_build(args.dir, args.user, args.url, args.hash)
        return 0
    except Exception as exc:
        print(f'建档中止：{exc}')
        return 1


if __name__ == '__main__':
    from archive_common import configure_console
    configure_console()
    raise SystemExit(main())
