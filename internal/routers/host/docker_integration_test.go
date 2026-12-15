//go:build linux

package host

import (
	"archive/zip"
	"bytes"
	"debug/elf"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/ouqiang/gocron/internal/models"
	"github.com/ouqiang/gocron/internal/modules/app"
	"github.com/ouqiang/gocron/internal/modules/rpc/grpcpool"
	pb "github.com/ouqiang/gocron/internal/modules/rpc/proto"
	"github.com/ouqiang/gocron/internal/modules/setting"
	"github.com/ouqiang/gocron/internal/service"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"gopkg.in/macaron.v1"
)

// Run only via scripts/test-docker-node.py in a disposable, networkless
// scheduler. This in-process HTTP fixture never logs in to the live API.
func TestDockerNode(t *testing.T) {
	if os.Getenv("GOCRON_TEST_DOCKER_NODE") != "1" {
		t.Skip("requires the isolated Docker node fixture")
	}
	var shm, tmp syscall.Statfs_t
	const tmpfs = 0x01021994
	if os.Geteuid() == 0 || os.TempDir() != "/tmp" || syscall.Statfs("/tmp", &tmp) != nil || tmp.Type == tmpfs ||
		syscall.Statfs("/dev/shm", &shm) != nil || shm.Type != tmpfs || shm.Blocks*uint64(shm.Bsize) != 64<<20 {
		t.Fatal("expected non-root with ordinary /tmp and 64 MiB /dev/shm")
	}
	// docker exec doesn't inherit environment variables set inside PID 1.
	const identity = "/app/conf/identity/"
	for _, name := range []string{"client/ca.pem", "client/cert.pem", "client/key.pem", "bundle/ca.pem", "bundle/ca.key", "bundle/client-ca.pem"} {
		if info, err := os.Stat(identity + name); err != nil || !info.Mode().IsRegular() || info.Size() == 0 {
			t.Fatalf("missing scheduler-generated identity: %s", name)
		}
	}
	t.Setenv("GOCRON_RPC_TLS_DIR", identity+"client")
	t.Setenv("GOCRON_NODE_BUNDLE_CA_CERT", identity+"bundle/ca.pem")
	t.Setenv("GOCRON_NODE_BUNDLE_CA_KEY", identity+"bundle/ca.key")
	t.Setenv("GOCRON_NODE_BUNDLE_CLIENT_CA", identity+"bundle/client-ca.pem")
	t.Setenv("GOCRON_NODE_BUNDLE_BUILDER", "/app/node-bundle-build")
	cfg, err := setting.Read("/app/conf/app.ini")
	if err != nil || !cfg.EnableTLS || cfg.NodeKeyStorageSecret == "" || cfg.Db.Engine != "mysql" || cfg.Db.Host != "127.0.0.1" || cfg.Db.Database != "fixture" || cfg.Db.Prefix != "dt_" {
		t.Fatal("expected isolated installed scheduler with persistent key storage and TLS")
	}
	db, err := models.OpenDb(cfg)
	if err != nil {
		t.Fatal(err)
	}
	oldDB, oldSetting := models.Db, app.Setting
	oldConf := app.ConfDir
	models.Db, app.Setting, app.ConfDir = db, cfg, "/app/conf"
	t.Cleanup(func() {
		models.Db, app.Setting, app.ConfDir = oldDB, oldSetting, oldConf
		db.Close()
	})
	server := macaron.New()
	server.Use(func(ctx *macaron.Context) { ctx.Data["uid"], ctx.Data["is_admin"] = 1, 1 })
	server.Post("/create-standalone", CreateStandalone)
	server.Post("/create-bundle", CreateBundle)
	server.Post("/replace-standalone/:id", ReplaceStandalone)
	server.Post("/regenerate-program/:id", RegenerateProgram)
	server.Post("/end-grace/:id", EndGrace)
	server.Get("/programs/:id", NodePrograms)
	server.Get("/program/:id", DownloadNodeProgram)
	post := func(path string, form url.Values, contentType string) []byte {
		t.Helper()
		r := httptest.NewRequest(http.MethodPost, path, strings.NewReader(form.Encode()))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		w := httptest.NewRecorder()
		server.ServeHTTP(w, r)
		if w.Code != http.StatusOK || w.Header().Get("Cache-Control") != "no-store" || w.Header().Get("Content-Type") != contentType {
			t.Fatalf("%s: unexpected HTTP %d (%s)", path, w.Code, w.Header().Get("Content-Type"))
		}
		return w.Body.Bytes()
	}
	lookup := func(name string) models.Host {
		t.Helper()
		var h models.Host
		if ok, err := db.Where("name = ?", name).Get(&h); err != nil || !ok || h.NodeKeyCiphertext == "" {
			t.Fatalf("missing provisioned host %s: %v", name, err)
		}
		return h
	}
	const binaryType = "application/octet-stream"
	const native = "linux-" + runtime.GOARCH
	create := func(name, port, platform string) url.Values {
		return url.Values{"name": {name}, "port": {port}, "alias": {name}, "platform": {platform}}
	}
	var original models.Host
	var stop func()
	for _, platform := range []string{"linux-amd64", "linux-arm64"} {
		name := "127.0.0.2"
		if platform == native {
			name = "127.0.0.1"
		}
		program := post("/create-standalone", create(name, "6490", platform), binaryType)
		h := lookup(name)
		f, err := elf.NewFile(bytes.NewReader(program))
		if err != nil || f.Machine != bundleMachine(platform) || h.StandalonePlatform != platform || h.NodeCertFingerprint == "" {
			t.Fatalf("invalid %s program or host: %v", platform, err)
		}
		t.Logf("%s standalone: %d bytes, host %d", platform, len(program), h.Id)
		listed := programList(t, server, h)
		if len(listed) != 1 || listed[0].Format != "standalone" || !listed[0].Current {
			t.Fatalf("standalone program history missing: %+v", listed)
		}
		assertProgramDownload(t, server, listed[0].ID, program, binaryType)
		if platform == native {
			original = h
			stop = startDockerNode(t, h, program, false)
		}
	}
	archive := post("/create-bundle", create("127.0.0.3", "6491", native), "application/zip")
	zipped := lookup("127.0.0.3")
	listed := programList(t, server, zipped)
	if len(listed) != 1 || listed[0].Format != "zip" || !listed[0].Current {
		t.Fatalf("ZIP program history missing: %+v", listed)
	}
	assertProgramDownload(t, server, listed[0].ID, archive, "application/zip")
	stopZip := startDockerNode(t, zipped, archive, true)
	// Honor the full production authentication window. Never retry a dispatch.
	time.Sleep(62 * time.Second)
	echo := func(h models.Host, revoked bool) {
		t.Helper()
		node, key, err := models.LookupHostNodeTarget(int(h.Id), cfg.NodeKeyStorageSecret)
		if err != nil {
			t.Fatal(err)
		}
		defer clear(key)
		out, err := service.DispatchNodeCommand(t.Context(), node, key, &pb.TaskRequest{Id: 1, Command: "echo docker-node-ok", Timeout: 10})
		if revoked {
			if status.Code(err) != codes.Unauthenticated || out != "" {
				t.Fatalf("retired peer not rejected by authentication: %v", err)
			}
		} else if err != nil || strings.TrimSpace(out) != "docker-node-ok" {
			t.Fatalf("host %d: signed mTLS echo failed: %v", h.Id, err)
		}
		t.Logf("host %d generation %d: echo revoked=%t as expected", h.Id, node.NodeKeyRotationGeneration, revoked)
	}
	echo(zipped, false)
	convertedProgram := post(fmt.Sprintf("/regenerate-program/%d", zipped.Id), url.Values{"platform": {native}}, binaryType)
	converted := lookup(zipped.Name)
	if converted.Id != zipped.Id || converted.Port != zipped.Port || converted.StandalonePlatform != native || converted.GraceUntil <= time.Now().Unix() {
		t.Fatal("ZIP node conversion changed its endpoint or did not set grace")
	}
	echo(converted, false)
	post(fmt.Sprintf("/end-grace/%d", converted.Id), url.Values{"generation": {fmt.Sprint(converted.NodeKeyRotationGeneration)}}, "application/json; charset=utf-8")
	echo(converted, true)
	stopZip()
	startDockerNode(t, converted, convertedProgram, false)
	echo(original, false)
	path := fmt.Sprintf("/replace-standalone/%d", original.Id)
	replacement := post(path, url.Values{"grace_minutes": {"60"}}, binaryType)
	next := lookup(original.Name)
	if seconds := next.GraceUntil - time.Now().Unix(); seconds < 3595 || seconds > 3600 || next.PreviousNodeCertFingerprint != original.NodeCertFingerprint || next.NodeCertFingerprint == original.NodeCertFingerprint {
		t.Fatalf("invalid replacement or grace period (%ds)", seconds)
	}
	echo(original, false) // Old executable, selected via its previous TLS pin.
	post(fmt.Sprintf("/end-grace/%d", original.Id), url.Values{"generation": {fmt.Sprint(next.NodeKeyRotationGeneration)}}, "application/json; charset=utf-8")
	assertRetired := func() {
		t.Helper()
		h := lookup(original.Name)
		if h.GraceUntil != 0 || h.PreviousNodeKeyCiphertext != "" || h.PreviousNodeCertFingerprint != "" {
			t.Fatal("prior identity retained after revocation")
		}
		echo(h, true)
	}
	assertRetired()
	stop()
	stop = startDockerNode(t, next, replacement, false)
	time.Sleep(62 * time.Second)
	echo(next, false)
	echo(converted, false)
	immediate := post(path, url.Values{"grace_minutes": {"0"}}, binaryType)
	assertRetired()
	stop()
	startDockerNode(t, next, immediate, false)
	time.Sleep(62 * time.Second)
	echo(next, false)
}

func startDockerNode(t *testing.T, h models.Host, data []byte, zipped bool) func() {
	t.Helper()
	dir := t.TempDir()
	entry := "gocron-node"
	if zipped {
		entry = "start.sh"
		archive, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
		if err != nil {
			t.Fatal(err)
		}
		files := map[string]os.FileMode{"gocron-node": 0700, "node-id": 0600, "start.sh": 0700, "node.crt": 0600, "node.key": 0600, "scheduler-ca.pem": 0600, "README.txt": 0600}
		for _, f := range archive.File {
			mode, ok := files[f.Name]
			if !ok || f.Mode() != mode || f.UncompressedSize64 > bundleMaxExecutable {
				t.Fatal("unexpected ZIP entry or permissions")
			}
			delete(files, f.Name)
			r, err := f.Open()
			if err != nil {
				t.Fatal(err)
			}
			body, err := io.ReadAll(r)
			r.Close()
			if err != nil || len(body) == 0 || os.WriteFile(filepath.Join(dir, f.Name), body, mode) != nil {
				t.Fatalf("invalid ZIP file: %s", f.Name)
			}
		}
		if len(files) != 0 {
			t.Fatal("incomplete ZIP")
		}
	} else if err := os.WriteFile(filepath.Join(dir, entry), data, 0700); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(filepath.Join(dir, entry))
	cmd.Dir = dir
	cmd.Env = []string{"PATH=/usr/bin:/bin"}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	stop := func() {
		if cmd.ProcessState == nil {
			grpcpool.Pool.ReleaseEndpoint(h.Name, h.Port)
			_ = cmd.Process.Kill()
			_ = cmd.Wait()
		}
	}
	t.Cleanup(stop)
	t.Logf("started %s host %d as uid %d", entry, h.Id, os.Geteuid())
	return stop
}
