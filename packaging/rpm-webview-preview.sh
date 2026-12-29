#!/bin/sh
# Package a freshly staged binary; no downloads or package-manager operations.
set -eu
umask 022
version=$1
binary=$2
out=$3
case "$version" in ''|*[!0-9.]* ) echo 'Unsupported package version' >&2; exit 2 ;; esac
stage=$(mktemp -d -- "$out/.rigo-preview-package.XXXXXXXX")
rpmtop=
cleanup() {
  if [ -n "$rpmtop" ]; then rm -rf -- "$rpmtop"; fi
  rm -rf -- "$stage"
}
trap cleanup EXIT
trap 'exit 1' HUP INT TERM
# RPM macros require a top directory without spaces.
rpmtop=$(mktemp -d /tmp/rigo-preview-rpmbuild.XXXXXXXX)
mkdir -p "$rpmtop/SOURCES"
install -m 0755 "$binary" "$rpmtop/SOURCES/rigo-webview-preview"
install -m 0644 packaging/webview-preview.desktop "$rpmtop/SOURCES/rigo-webview-preview.desktop"
cp -- Rigo.AppDir/rigo.png packaging/copyright "$rpmtop/SOURCES/"
rpmbuild -bb --nodeps --target x86_64 \
  --define "_topdir $rpmtop" --define "_tmppath $rpmtop" --define "tc_version $version" \
  --define '_build_id_links none' packaging/webview-preview.spec
artifact="rigo-webview-preview-${version}-0.1.preview.x86_64.rpm"
cp -- "$rpmtop/RPMS/x86_64/$artifact" "$stage/$artifact"
test -s "$stage/$artifact"
mv -fT -- "$stage/$artifact" "$out/$artifact"
printf 'Created %s\n' "$out/$artifact"
