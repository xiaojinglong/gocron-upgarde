package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestNativeRuntimeLayoutRequired(t *testing.T) {
	for _, bad := range []string{"relative", "go", "src", "mod", "cache"} {
		t.Run(bad, func(t *testing.T) {
			root := t.TempDir()
			for _, dir := range []string{"go", "src", "mod", "cache"} {
				if dir != bad {
					if err := os.Mkdir(filepath.Join(root, dir), 0700); err != nil {
						t.Fatal(err)
					}
				}
			}
			if bad == "relative" {
				root = "relative"
			}
			t.Setenv("GOCRON_NATIVE_RUNTIME", root)
			var out bytes.Buffer
			err := build("linux-amd64", strings.NewReader(strings.Repeat("A", 43)+"\n"), &out)
			if err == nil || !strings.Contains(err.Error(), "GOCRON_NATIVE_RUNTIME") || out.Len() != 0 {
				t.Fatalf("expected runtime configuration error, got %v (%d bytes)", err, out.Len())
			}
		})
	}
}

func TestNativeRuntimeBuild(t *testing.T) {
	if !onTmpfs(buildTempDir()) {
		t.Skip("requires Linux tmpfs")
	}
	root := filepath.Join(t.TempDir(), "installed runtime")
	for _, dir := range []string{"go/bin", "src", "mod", "cache"} {
		if err := os.MkdirAll(filepath.Join(root, dir), 0700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(root, "cache", "object-d"), []byte("warm"), 0400); err != nil {
		t.Fatal(err)
	}
	const goProbe = `#!/bin/sh
set -eu
root=${PWD%/src}
test "$PWD" = "$root/src"
test "$0" = "$root/go/bin/go"
test "$GOROOT" = "$root/go"
test "${PATH%%:*}" = "$GOROOT/bin"
test "$GOMODCACHE" = "$root/mod"
test "$GOCACHE" = "$TMPDIR/cache"
test "$(stat -f -c %T "$TMPDIR")" = tmpfs
test "$(readlink "$GOCACHE/object-d")" = "$root/cache/object-d"
test "$CGO_ENABLED/$GOPROXY/$GOTOOLCHAIN/$GOOS/$GOARCH" = 0/off/local/linux/arm64
while [ "$#" -gt 0 ]; do
  case "$1" in
    -overlay) shift; grep -Fq "\"$PWD/cmd/node/compiled_key.go\"" "$1" ;;
    -o) shift; printf compiled > "$1" ;;
  esac
  shift
done
`
	if err := os.WriteFile(filepath.Join(root, "go/bin/go"), []byte(goProbe), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GOCRON_NATIVE_RUNTIME", root)
	var out bytes.Buffer
	if err := build("linux-arm64", strings.NewReader(strings.Repeat("A", 43)+"\n"), &out); err != nil || out.String() != "compiled" {
		t.Fatalf("packaged toolchain invocation failed: %v (%q)", err, out.String())
	}
}
