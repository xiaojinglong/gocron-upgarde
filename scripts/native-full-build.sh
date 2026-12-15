#!/bin/sh
# Called in a fresh build stage by build-native-full.py.
set -eu
v=$1
root=/stage/gocron-native-full
r=$root/runtime
export GOENV=off GOWORK=off CGO_ENABLED=0 GOOS=linux GOARCH=amd64 GOTOOLCHAIN=local GOSUMDB=off GOPROXY=file:///proxy
export GOCACHE=/tmp/server-build GOMODCACHE=/tmp/server-mod
mkdir -p "$r/go" "$r/src" "$r/mod" "$r/cache" /result
cd /input
go build -mod=readonly -trimpath -buildvcs=false -ldflags "-X main.AppVersion=$v" -o "$root/gocron" ./cmd/gocron
go build -mod=readonly -trimpath -buildvcs=false -o "$root/node-bundle-build" ./cmd/node-bundle-build
cp LICENSE NOTICE THIRD_PARTY_NOTICES.md "$root/"
cp -r docs "$root/"
cp /tools/native-full-start.sh "$root/start.sh"; chmod 755 "$root/start.sh"
# Upstream Go distribution only; never copy a local GOPATH or module workspace.
cd /usr/local/go
cp -a LICENSE PATENTS VERSION go.env bin pkg src lib "$r/go/"
check_static() {
  for file do
    [ "$(scanelf -BF '%i,%n,%F' "$file")" = ",,$file" ] || return 1
  done
}
if ! check_static "$r"/go/bin/* "$r"/go/pkg/tool/linux_amd64/*; then
  (cd "$r/go/src"; CGO_ENABLED=0 GOROOT_BOOTSTRAP=/usr/local/go ./make.bash)
fi
check_static "$r"/go/bin/* "$r"/go/pkg/tool/linux_amd64/* "$root/gocron" "$root/node-bundle-build"
cd /input
export GOROOT="$r/go" PATH="$r/go/bin:$PATH" GOMODCACHE="$r/mod"
# Copy only source/embeds actually opened by the node package graph. This
# excludes the scheduler, tests, and unrelated application files and modules.
for arch in amd64 arm64; do
  GOARCH=$arch go list -mod=readonly -deps -f '{{if and .Module .Module.Main}}{{$p := .Dir}}{{range .GoFiles}}{{$p}}/{{.}}{{"\n"}}{{end}}{{range .EmbedFiles}}{{$p}}/{{.}}{{"\n"}}{{end}}{{end}}' ./cmd/node > "/tmp/files-$arch"
done
sort -u /tmp/files-amd64 /tmp/files-arm64 | while IFS= read -r p; do
  [ -n "$p" ] || continue
  case "$p" in /input/*) rel=${p#/input/};; *) exit 1;; esac
  mkdir -p "$r/src/$(dirname "$rel")"; cp "$p" "$r/src/$rel"
done
cp go.mod go.sum "$r/src/"
cd "$r/src"
# Fail closed if a developer has populated the placeholder with an identity.
awk '!/^([[:space:]]*|\/\/.*|package main|var compiledBootstrapKey = ""|var compiledStandaloneNode = "")[[:space:]]*$/ {exit 1}' cmd/node/compiled_key.go
go mod verify
export GOPROXY=off GOCACHE="$r/cache"
test -z "$(ls -A "$GOCACHE")"
for arch in amd64 arm64; do
  GOARCH=$arch go build -mod=readonly -trimpath -buildvcs=false -o "/tmp/node-$arch" ./cmd/node
done
cd /stage
du -sh "$r"/*
tar -czf "/result/gocron-native-full-v$v-linux-amd64.tar.gz" gocron-native-full
