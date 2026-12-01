"""Exact-byte deduplication and conservative similarity review; retain distinct originals."""
import argparse
from pathlib import Path
from PIL import Image, ImageOps
from archive_common import atomic_json, atomic_text, copy_new, media_files, sha256, unique_path


def dhash(image, hash_size=16):
    image = ImageOps.exif_transpose(image).convert('L').resize(
        (hash_size + 1, hash_size), Image.Resampling.LANCZOS)
    pixels = image.load()
    value = 0
    for row in range(hash_size):
        for col in range(hash_size):
            value = (value << 1) | (pixels[col, row] > pixels[col + 1, row])
    return f'{value:0{hash_size * hash_size // 4}x}'


def hamming_dist(first, second):
    if len(first) != len(second) or not first:
        raise ValueError('Hashes must have the same nonzero length')
    return (int(first, 16) ^ int(second, 16)).bit_count()


def merge_libraries(local_dir, twitter_dir, output_dir, threshold=6):
    local, twitter, output = [Path(p).resolve() for p in (local_dir, twitter_dir, output_dir)]
    if not local.is_dir() or not twitter.is_dir():
        raise FileNotFoundError('Both source directories must exist')
    for source in (local, twitter):
        if output == source or output.is_relative_to(source) or source.is_relative_to(output):
            raise ValueError('Output must be separate from both source directory trees')
    output.mkdir(parents=True, exist_ok=True)
    # Never overwrite a prior run. A separate destination also makes provenance recoverable.
    if any(output.iterdir()):
        raise ValueError('Choose an empty output directory')
    rows, hashes, by_digest = [], {}, {}
    for kind, root in [('twitter', twitter), ('local', local)]:
        for path in media_files(root):
            digest = sha256(path)
            if digest in by_digest and not path.name.startswith('[撤回珍藏]'):
                row = {'source': str(path), 'kind': kind, 'sha256': digest,
                       'output': by_digest[digest], 'decision': 'exact_duplicate'}
                rows.append(row)
                continue
            name = path.name
            if kind == 'local' and not name.startswith('[撤回珍藏]'):
                name = '[本地保留]_' + name
            destination = unique_path(output, name)
            copy_new(path, destination)
            by_digest[digest] = destination.name
            row = {'source': str(path), 'kind': kind, 'sha256': digest,
                   'output': destination.name, 'decision': 'retained'}
            if path.suffix.lower() not in {'.mp4', '.webm'}:
                try:
                    with Image.open(path) as image:
                        row['size'] = list(ImageOps.exif_transpose(image).size)
                        hashes[len(rows)] = dhash(image)
                except (OSError, ValueError):
                    row['image_decode_error'] = True
            rows.append(row)
            # Save progress after each exclusive copy; rerunning into a partial output is rejected.
            atomic_json(output / '整合记录.json', {'schema_version': 2, 'records': rows})
    candidates = []
    for first, first_hash in hashes.items():
        for second, second_hash in hashes.items():
            if second <= first or rows[first]['kind'] == rows[second]['kind']:
                continue
            distance = hamming_dist(first_hash, second_hash)
            if distance <= threshold:
                candidates.append({'first': rows[first]['output'], 'second': rows[second]['output'],
                                   'bit_distance': distance})
    report = {'schema_version': 2, 'records': rows, 'similarity_candidates': candidates,
              'note': '相似哈希仅供审查；所有字节不同的原文件均保留。未匹配不等于推文已删除。'}
    atomic_json(output / '整合记录.json', report)
    atomic_text(output / '整合清单与撤回说明.txt',
                report['note'] + '\n\n' + '\n'.join(
                    f"{r['output']} <- {r['source']} ({r['decision']})" for r in rows))
    # Verify every source has a byte-identical destination before reporting success.
    for row in rows:
        if sha256(output / row['output']) != row['sha256']:
            raise RuntimeError('Output integrity check failed')
    print(f'整合完成：{len(by_digest)} 个不同内容，{len(candidates)} 组相似候选；源文件未改动。')
    return report


def main():
    parser = argparse.ArgumentParser(description='保留原件的图库整合：仅合并完全相同的文件')
    parser.add_argument('--local', required=True)
    parser.add_argument('--twitter', required=True)
    parser.add_argument('--out', required=True)
    parser.add_argument('--threshold', type=int, default=6)
    args = parser.parse_args()
    try:
        if not 0 <= args.threshold <= 256:
            parser.error('--threshold must be between 0 and 256')
        merge_libraries(args.local, args.twitter, args.out, args.threshold)
        return 0
    except Exception as exc:
        print(f'整合中止，已复制文件仍保留：{exc}')
        return 1


if __name__ == '__main__':
    from archive_common import configure_console
    configure_console()
    raise SystemExit(main())
