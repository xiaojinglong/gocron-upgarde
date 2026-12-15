#!/bin/sh
# In a disposable Linux AMD64 container without a system Go or network, mount
# the tarball at /input/release.tgz and a 1 GiB executable tmpfs at /tmp.
set -eu
umask 077
base=$(mktemp -d /var/tmp/native-relocated.XXXXXX)
tar -xzf /input/release.tgz -C "$base"
cd "$base/gocron-native-full"
test -z "$(find . \( -name .local -o -name .git \) -print -quit)"
test ! -e conf; test ! -e log
for f in LICENSE NOTICE THIRD_PARTY_NOTICES.md docs/install-native-full.md docs/licenses/go/README.md docs/licenses/npm/NOTICES.txt; do test -s "$f"; done
./gocron --version
export GOCRON_NATIVE_RUNTIME="$PWD/runtime"
"$GOCRON_NATIVE_RUNTIME/go/bin/go" version
for arch in amd64 arm64; do
  # Ephemeral random input, generated inside the isolated container; artifacts
  # go only to tmpfs, never to the package or to the shared release directory.
  t=$(date +%s)
  dd if=/dev/urandom bs=32 count=1 2>/dev/null | base64 | tr '+/' '-_' | tr -d '=' | ./node-bundle-build linux-$arch > "/tmp/node-$arch"
  machine=$(od -An -tu2 -j18 -N2 "/tmp/node-$arch" | tr -d ' ')
  case "$arch:$machine" in amd64:62|arm64:183) :;; *) exit 1;; esac
  printf 'relocated offline node: %s ELF=%s bytes=%s seconds=%s\n' "$arch" "$machine" "$(wc -c < "/tmp/node-$arch")" "$(($(date +%s)-t))"
done
