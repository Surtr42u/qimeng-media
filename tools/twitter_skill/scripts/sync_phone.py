"""Checked, non-deleting ADB copy. Mirror deletion is intentionally a separate plan."""
import argparse
import os
import re
import shlex
import shutil
import subprocess
import tarfile
import tempfile
import uuid
from pathlib import Path, PurePosixPath

from archive_common import LEDGER, SOURCE, DESCRIPTION, inside, media_files, sha256

DEFAULT_PHONE_BASE = '/sdcard/1/HHH/2  图/2  cos图集'


def find_adb():
    candidates = [os.environ.get('ADB_PATH'), shutil.which('adb'),
                  str(Path.home() / 'AppData/Local/Android/Sdk/platform-tools/adb.exe'),
                  r'C:\Program Files\platform-tools\adb.exe']
    for candidate in filter(None, candidates):
        try:
            subprocess.run([candidate, 'version'], check=True, capture_output=True, timeout=10)
            return candidate
        except (OSError, subprocess.SubprocessError):
            continue
    return None


def run_adb(adb_bin, args, timeout=180):
    result = subprocess.run([adb_bin, *args], capture_output=True, text=True,
                            encoding='utf-8', errors='strict', timeout=timeout)
    if result.returncode:
        raise RuntimeError(f"ADB command failed ({result.returncode}): {result.stderr.strip()}")
    return result.stdout


def connected_serial(adb_bin, requested=None):
    output = run_adb(adb_bin, ['devices'])
    available = [line.split()[0] for line in output.splitlines()
                 if len(line.split()) >= 2 and line.split()[1] == 'device']
    if requested:
        if requested not in available:
            raise RuntimeError('Requested device is disconnected, unauthorized, or offline')
        return requested
    if len(available) != 1:
        raise RuntimeError('Exactly one authorized device is required; use --serial to choose')
    return available[0]


def phone_path(value):
    value = str(value)
    path = PurePosixPath(value)
    if (not value.startswith('/') or '..' in path.parts or '\x00' in value
            or '\n' in value or '\r' in value):
        raise ValueError('Unsafe phone path')
    normalized = str(path)
    anchors = ('/sdcard/', '/storage/emulated/0/')
    if not any(normalized.startswith(anchor) for anchor in anchors):
        raise ValueError('Phone path must name a directory below shared storage')
    return normalized


def author_phone_dir(phone_base, author_name):
    relative = PurePosixPath(author_name)
    if relative.is_absolute() or '..' in relative.parts or str(relative) == '.':
        raise ValueError('Album must be relative to the selected phone base')
    return phone_path(str(PurePosixPath(phone_path(phone_base)) / author_name))


def remote_sha256(adb_bin, serial, path):
    value = run_adb(adb_bin, ['-s', serial, 'shell', 'sha256sum ' + shlex.quote(phone_path(path))])
    digest = value.split()[0] if value.split() else ''
    if not re.fullmatch(r'[0-9a-fA-F]{64}', digest):
        raise RuntimeError('Phone did not return a valid SHA-256 digest')
    return digest.lower()


def snapshot_phone(adb_bin, serial, directory):
    directory = phone_path(directory)
    command = f'test -d {shlex.quote(directory)} && find {shlex.quote(directory)} -type f -print0'
    raw = run_adb(adb_bin, ['-s', serial, 'shell', command])
    if raw and not raw.endswith('\0'):
        raise RuntimeError('Incomplete phone listing; refusing to infer deleted files')
    output = {}
    prefix = directory.rstrip('/') + '/'
    for entry in raw.split('\0'):
        if not entry:
            continue
        if not entry.startswith(prefix):
            raise RuntimeError('Phone listing escaped the selected album')
        relative = entry[len(prefix):]
        if '..' in PurePosixPath(relative).parts or not relative:
            raise RuntimeError('Unsafe phone listing entry')
        output[relative] = entry
    return output


def sync_author_to_phone(adb_bin, local_author_dir, phone_base=DEFAULT_PHONE_BASE,
                         do_scan=True, files_subset=None, serial=None, phone_rel_path=None):
    root = Path(local_author_dir).resolve()
    if not root.is_dir():
        raise FileNotFoundError(root)
    serial = connected_serial(adb_bin, serial)
    relative_album = phone_rel_path or root.name
    if PurePosixPath(relative_album).is_absolute() or '..' in PurePosixPath(relative_album).parts:
        raise ValueError('Invalid phone_rel_path')
    remote_dir = author_phone_dir(phone_base, relative_album)
    if files_subset is None:
        files = list(media_files(root))
        files += [root / name for name in (LEDGER, SOURCE, DESCRIPTION)
                  if (root / name).is_file() and not (root / name).is_symlink()]
    else:
        files = []
        for value in files_subset:
            path = Path(value)
            path = path.resolve() if path.is_absolute() else inside(root, value)
            if not path.is_relative_to(root) or path == root or not path.is_file() or path.is_symlink():
                raise ValueError('Invalid or missing file in transfer subset')
            files.append(path)
    files = sorted(set(files))
    if not files:
        print('没有需要推送的文件。')
        return True
    # Existing files with a different hash are conflicts, never silently overwritten.
    existing = snapshot_phone(adb_bin, serial, remote_dir) if _remote_exists(adb_bin, serial, remote_dir) else {}
    expected = {}
    for path in files:
        rel = path.relative_to(root).as_posix()
        expected[rel] = sha256(path)
        generated_metadata = rel in {LEDGER, SOURCE, DESCRIPTION}
        if rel in existing and not generated_metadata and remote_sha256(adb_bin, serial, existing[rel]) != expected[rel]:
            raise RuntimeError(f'Phone filename conflict; keep both copies or reconcile explicitly: {rel}')
    remote_tar = '/sdcard/.codex-media-' + uuid.uuid4().hex + '.tar'
    pushed = False
    try:
        with tempfile.TemporaryDirectory(prefix='media-transfer-') as temporary:
            tar_path = Path(temporary) / 'media.tar'
            with tarfile.open(tar_path, 'w', format=tarfile.GNU_FORMAT, encoding='utf-8') as archive:
                for path in files:
                    archive.add(path, arcname=path.relative_to(root).as_posix(), recursive=False)
            run_adb(adb_bin, ['-s', serial, 'push', str(tar_path), remote_tar], timeout=1800)
            pushed = True
            command = (f'mkdir -p {shlex.quote(remote_dir)} && '
                       f'tar -xf {shlex.quote(remote_tar)} -C {shlex.quote(remote_dir)}')
            run_adb(adb_bin, ['-s', serial, 'shell', command], timeout=1800)
        for rel, digest in expected.items():
            remote = phone_path(remote_dir + '/' + rel)
            if remote_sha256(adb_bin, serial, remote) != digest:
                raise RuntimeError(f'Transfer hash mismatch: {rel}')
        if do_scan:
            for path in files:
                if path.suffix.lower() not in {'.json', '.txt'}:
                    remote = remote_dir + '/' + path.relative_to(root).as_posix()
                    command = ('am broadcast -a android.intent.action.MEDIA_SCANNER_SCAN_FILE -d '
                               + shlex.quote('file://' + remote))
                    run_adb(adb_bin, ['-s', serial, 'shell', command])
    finally:
        if pushed:
            try:
                run_adb(adb_bin, ['-s', serial, 'shell', 'rm -f ' + shlex.quote(remote_tar)])
            except (OSError, RuntimeError, subprocess.SubprocessError) as exc:
                print(f'手机临时包待清理：{remote_tar} ({exc})')
    print(f'手机推送校验通过：{len(files)} 个文件。相册显示时间由手机系统决定。')
    return True


def _remote_exists(adb_bin, serial, directory):
    # Both branches return success; transport errors still raise in run_adb.
    cmd = f'if test -d {shlex.quote(directory)}; then echo present; else echo absent; fi'
    result = run_adb(adb_bin, ['-s', serial, 'shell', cmd]).strip()
    if result not in {'present', 'absent'}:
        raise RuntimeError('Could not establish phone directory existence')
    return result == 'present'


def main():
    parser = argparse.ArgumentParser(description='校验后复制电脑图库到手机；不删除手机旧文件')
    parser.add_argument('--dir', required=True)
    parser.add_argument('--phone-base', default=DEFAULT_PHONE_BASE)
    parser.add_argument('--phone-rel-path')
    parser.add_argument('--serial')
    parser.add_argument('--no-scan', action='store_true')
    args = parser.parse_args()
    try:
        adb = find_adb()
        if not adb:
            raise RuntimeError('ADB is unavailable')
        sync_author_to_phone(adb, args.dir, args.phone_base, not args.no_scan,
                             serial=args.serial, phone_rel_path=args.phone_rel_path)
        return 0
    except Exception as exc:
        print(f'推送未完成：{exc}')
        return 1


if __name__ == '__main__':
    from archive_common import configure_console
    configure_console()
    raise SystemExit(main())
