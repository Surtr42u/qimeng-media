"""Build a portable skill from an explicit allowlist, excluding all private runtime data."""
import argparse
from pathlib import Path
import zipfile

ROOT = Path(__file__).resolve().parent.parent
NAME = 'twitter-coser-media-archiver'
FILES = (
    'SKILL.md', 'README.md', 'requirements.txt', 'config_rules.json', '.gitignore',
    'references/operations.md', 'references/state.md', 'references/targets_registry.example.json',
    'scripts/archive_common.py', 'scripts/archiver.py', 'scripts/batch_archiver.py',
    'scripts/build_manifest.py', 'scripts/merger.py', 'scripts/push_staged.py',
    'scripts/sync_phone.py', 'scripts/sync_from_phone.py', 'scripts/package_skill.py',
    'tests/test_regressions.py',
)


def package_skill(output=None):
    output = Path(output).resolve() if output else ROOT.parent / (NAME + '.skill')
    if output == ROOT or output.is_relative_to(ROOT):
        raise ValueError('Write the distribution outside the working skill directory')
    for relative in FILES:
        path = ROOT / relative
        if not path.is_file() or path.is_symlink():
            raise ValueError(f'Missing or unsafe package input: {relative}')
    with zipfile.ZipFile(output, 'x', compression=zipfile.ZIP_DEFLATED) as archive:
        for relative in FILES:
            archive.write(ROOT / relative, NAME + '/' + relative)
    with zipfile.ZipFile(output) as archive:
        if archive.testzip() is not None:
            raise RuntimeError('Package integrity check failed')
    return output


def main():
    parser = argparse.ArgumentParser(description='白名单打包：排除 Cookie、私人注册表与历史文件')
    parser.add_argument('--out')
    args = parser.parse_args()
    try:
        print(package_skill(args.out))
        return 0
    except Exception as exc:
        print(f'打包失败（不覆盖已有包）：{exc}')
        return 1


if __name__ == '__main__':
    from archive_common import configure_console
    configure_console()
    raise SystemExit(main())
