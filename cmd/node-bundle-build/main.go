// node-bundle-build reads a legacy bootstrap key or standalone identity from
// stdin and writes a Linux binary to stdout.
package main

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/ouqiang/gocron/internal/modules/rpc/auth"
)

type runtimePaths struct {
	goRoot, source, mod, cache string
}

func resolveRuntime(root string, native bool) (runtimePaths, error) {
	if !native {
		return runtimePaths{goRoot: "/usr/local/go", source: "/opt/gocron-node-src", mod: "/opt/gocron-go-mod", cache: "/opt/gocron-go-cache"}, nil
	}
	if !filepath.IsAbs(root) {
		return runtimePaths{}, errors.New("GOCRON_NATIVE_RUNTIME must be an absolute path")
	}
	paths := runtimePaths{goRoot: filepath.Join(root, "go"), source: filepath.Join(root, "src"), mod: filepath.Join(root, "mod"), cache: filepath.Join(root, "cache")}
	for _, dir := range []string{paths.goRoot, paths.source, paths.mod, paths.cache} {
		info, err := os.Stat(dir)
		if err != nil || !info.IsDir() {
			return runtimePaths{}, fmt.Errorf("GOCRON_NATIVE_RUNTIME requires a %s directory", filepath.Base(dir))
		}
	}
	return paths, nil
}

func main() {
	if len(os.Args) != 2 {
		os.Exit(1)
	}
	if err := build(os.Args[1], os.Stdin, os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

// Compose mounts /tmp in memory. Plain docker run supplies /dev/shm instead.
// The private directory is checked again before any identity is written.
func buildTempDir() string {
	if dir := os.TempDir(); onTmpfs(dir) {
		return dir
	}
	return "/dev/shm"
}

func build(platform string, input io.Reader, output io.Writer) error {
	var arch string
	switch platform {
	case "linux-amd64":
		arch = "amd64"
	case "linux-arm64":
		arch = "arm64"
	default:
		return errors.New("unsupported node platform")
	}
	data, err := io.ReadAll(io.LimitReader(input, auth.MaxStandaloneNodeSize+1))
	defer clear(data)
	if err != nil {
		return errors.New("invalid bootstrap key input")
	}
	key, standalone, err := readBuildIdentity(data)
	if err != nil {
		return err
	}
	root, native := os.LookupEnv("GOCRON_NATIVE_RUNTIME")
	paths, err := resolveRuntime(root, native)
	if err != nil {
		return err
	}
	work, err := os.MkdirTemp(buildTempDir(), "gocron-build-")
	if err != nil {
		return errors.New("cannot create restricted build directory")
	}
	defer os.RemoveAll(work)
	if !onTmpfs(work) {
		return errors.New("node builder requires a tmpfs-backed temporary directory")
	}
	generated := filepath.Join(work, "compiled_key.go")
	source := "package main\nvar compiledBootstrapKey = " + strconv.Quote(key) + "\nvar compiledStandaloneNode = " + strconv.Quote(standalone) + "\n"
	if err := os.WriteFile(generated, []byte(source), 0600); err != nil {
		return errors.New("cannot prepare bootstrap source")
	}
	overlay := filepath.Join(work, "overlay.json")
	manifest, err := json.Marshal(map[string]any{"Replace": map[string]string{filepath.Join(paths.source, "cmd/node/compiled_key.go"): generated}})
	if err != nil || os.WriteFile(overlay, manifest, 0600) != nil {
		return errors.New("cannot prepare build overlay")
	}
	cache := filepath.Join(work, "cache")
	if err := seedCache(paths.cache, cache); err != nil {
		return errors.New("cannot prepare private Go cache")
	}
	binary := filepath.Join(work, "gocron-node")
	ctx, cancel := context.WithTimeout(context.Background(), 65*time.Second)
	defer cancel()
	goBin := filepath.Join(paths.goRoot, "bin")
	cmd := exec.CommandContext(ctx, filepath.Join(goBin, "go"), "build", "-mod=readonly", "-trimpath", "-buildvcs=false", "-overlay", overlay, "-o", binary, "./cmd/node")
	cmd.Dir = paths.source
	cmd.Env = []string{"PATH=" + goBin + ":/usr/bin:/bin", "HOME=" + work, "TMPDIR=" + work, "GOCACHE=" + cache,
		"GOMODCACHE=" + paths.mod, "GOPROXY=off", "GOSUMDB=off", "GOTOOLCHAIN=local", "GOENV=off", "GOWORK=off", "GOOS=linux", "GOARCH=" + arch, "CGO_ENABLED=0"}
	if native {
		cmd.Env = append(cmd.Env, "GOROOT="+paths.goRoot)
	}
	if err := cmd.Run(); err != nil {
		return errors.New("node compilation failed")
	}
	f, err := os.Open(binary)
	if err != nil {
		return errors.New("compiled node unavailable")
	}
	defer f.Close()
	if _, err := io.Copy(output, f); err != nil {
		return errors.New("could not write compiled node")
	}
	return nil
}

func readBuildIdentity(data []byte) (string, string, error) {
	if trimmed := strings.TrimSpace(string(data)); strings.HasPrefix(trimmed, "{") {
		cfg, err := auth.ParseStandaloneNode(data)
		if err != nil {
			return "", "", err
		}
		if _, _, _, err := cfg.ServerConfig(); err != nil {
			return "", "", err
		}
		canonical, err := json.Marshal(cfg)
		if err != nil {
			return "", "", errors.New("cannot prepare standalone node configuration")
		}
		defer clear(canonical)
		return "", string(canonical), nil
	}
	if len(data) != 44 || data[43] != '\n' {
		return "", "", errors.New("invalid bootstrap key input")
	}
	key := string(data[:43])
	raw, err := base64.RawURLEncoding.Strict().DecodeString(key)
	defer clear(raw)
	if err != nil || len(raw) != 32 {
		return "", "", errors.New("invalid bootstrap key encoding")
	}
	return key, "", nil
}

// Copy only immutable prewarmed cache files into this request's private cache.
func seedCache(src, dst string) error {
	return filepath.WalkDir(src, func(path string, entry os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		name, err := filepath.Rel(src, path)
		if err != nil {
			return err
		}
		target := filepath.Join(dst, name)
		if entry.IsDir() {
			return os.Mkdir(target, 0700)
		}
		if !entry.Type().IsRegular() || !strings.HasSuffix(name, "-a") && !strings.HasSuffix(name, "-d") {
			return nil
		}
		// Seed from read-only files; new compiler objects are written to this private cache.
		return os.Symlink(path, target)
	})
}
