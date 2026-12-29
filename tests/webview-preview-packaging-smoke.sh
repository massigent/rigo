#!/bin/sh
# Inspect the cross-built WebView preview NSIS installer and macOS app archives.
set -eu
version=${1:-1.3.2}
out=$(cd "${2:-dist/preview}" && pwd -P)
work=$(mktemp -d)
trap 'rm -rf -- "$work"' EXIT
trap 'exit 1' HUP INT TERM
setup="$out/Rigo-WebView-Preview-$version-windows-x64-setup.exe"
7z x -y -o"$work/win" "$setup" >/dev/null
for name in rigo-webview-preview.exe Rigo.ico NOTICE.txt; do
  test -s "$work/win/$name"
done
file "$work/win/rigo-webview-preview.exe" | grep -E 'PE32\+ executable for MS Windows.*x86-64'
grep -q 'glaze' "$work/win/NOTICE.txt"
grep -q 'purego' "$work/win/NOTICE.txt"
python3 - "$version" "$out" <<'PY'
import plistlib
import stat
import struct
import sys
from pathlib import Path
from zipfile import ZipFile

version, artifact_dir = sys.argv[1:]
base = 'Rigo WebView Preview.app/Contents/'
for arch, cpu in [('arm64', 0x0100000C), ('amd64', 0x01000007)]:
    path = Path(artifact_dir) / f'Rigo-WebView-Preview-{version}-macos-{arch}.zip'
    with ZipFile(path) as app:
        assert app.testzip() is None
        info = plistlib.loads(app.read(base + 'Info.plist'))
        assert info['CFBundleIdentifier'] == 'io.github.massigent.rigo.webview-preview'
        assert info['CFBundleExecutable'] == 'rigo-webview-preview'
        assert info['CFBundlePackageType'] == 'APPL'
        assert info['CFBundleShortVersionString'] == version
        executable = app.getinfo(base + 'MacOS/rigo-webview-preview')
        assert executable.create_system == 3 and stat.S_IMODE(executable.external_attr >> 16) == 0o755
        assert struct.unpack('<II', app.read(executable)[:8]) == (0xFEEDFACF, cpu)
        assert app.read(base + 'Resources/' + info['CFBundleIconFile']).startswith(b'icns')
        notice = app.read(base + 'Resources/NOTICE.txt')
        assert b'glaze' in notice and b'purego' in notice
    print(f'{path.name}: {arch} Mach-O and bundle metadata verified')
PY
