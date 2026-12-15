package host

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/go-xorm/core"
	"github.com/go-xorm/xorm"
	"github.com/ouqiang/gocron/internal/models"
	"github.com/ouqiang/gocron/internal/modules/app"
	"github.com/ouqiang/gocron/internal/routers/audit"
	"gopkg.in/macaron.v1"
)

func TestNodeProgramHistoryAndDownload(t *testing.T) {
	if runtime.GOOS != "linux" || runtime.GOARCH != "amd64" && runtime.GOARCH != "arm64" {
		t.Skip("requires a native Linux ELF fixture")
	}
	dsn := os.Getenv("GOCRON_STORAGE_TEST_DSN")
	if dsn == "" {
		t.Skip("set GOCRON_STORAGE_TEST_DSN to a dedicated disposable database")
	}
	driver := os.Getenv("GOCRON_STORAGE_TEST_DRIVER")
	if driver == "" {
		driver = "mysql"
	}
	engine, err := xorm.NewEngine(driver, dsn)
	if err != nil {
		t.Fatal(err)
	}
	engine.SetTableMapper(core.NewPrefixMapper(core.SnakeMapper{}, "program_router_regression_"))
	oldDB, oldSetting := models.Db, app.Setting
	models.Db, app.Setting = engine, standaloneTLSFixture(t)
	t.Cleanup(func() {
		models.Db, app.Setting = oldDB, oldSetting
		engine.DropTables(&models.HostProgram{}, &models.OperationAudit{}, &models.TaskHost{}, &models.Host{})
		engine.Close()
	})
	if err := engine.Sync2(&models.Host{}, &models.HostProgram{}, &models.OperationAudit{}, &models.TaskHost{}); err != nil {
		t.Fatal(err)
	}
	platform := "linux-" + runtime.GOARCH
	elf, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("NODE_PROGRAM_TEST_ELF", elf)
	builder := filepath.Join(t.TempDir(), "builder")
	if err := os.WriteFile(builder, []byte(`#!/bin/sh
set -eu
[ "$#" -eq 1 ] && [ "$1" = "$NODE_PROGRAM_TEST_PLATFORM" ] || exit 1
cat "$NODE_PROGRAM_TEST_ELF"
`), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("NODE_PROGRAM_TEST_PLATFORM", platform)
	t.Setenv("GOCRON_NODE_BUNDLE_BUILDER", builder)

	server := macaron.New()
	server.Use(func(ctx *macaron.Context) { ctx.Data["uid"], ctx.Data["is_admin"] = 1, 1 })
	server.Post("/create-bundle", audit.Attachment("create_bundle", "host", CreatedBundleID), CreateBundle)
	server.Post("/regenerate-program/:id", audit.Attachment("regenerate_program", "host", audit.PathID), RegenerateProgram)
	server.Get("/programs/:id", NodePrograms)
	server.Get("/program/:id", audit.Attachment("download_program", "host", audit.DataID("host_program_host_id")), DownloadNodeProgram)
	server.Post("/remove/:id", Remove)

	form := url.Values{"name": {"program.example"}, "alias": {"program node"}, "port": {"6490"}, "platform": {platform}}
	r := httptest.NewRequest(http.MethodPost, "/create-bundle", strings.NewReader(form.Encode()))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	w := httptest.NewRecorder()
	server.ServeHTTP(w, r)
	if w.Code != http.StatusOK || w.Header().Get("Content-Type") != "application/zip" {
		t.Fatalf("bundle creation failed: HTTP %d %s", w.Code, w.Body.String())
	}
	archive := append([]byte(nil), w.Body.Bytes()...)
	var host models.Host
	if ok, err := engine.Where("name = ?", "program.example").Get(&host); err != nil || !ok {
		t.Fatalf("missing created host: %v", err)
	}
	listed := programList(t, server, host)
	if len(listed) != 1 {
		t.Fatalf("program count: got %d, want 1", len(listed))
	}
	program := listed[0]
	assertProgramMetadata(t, program, host, "zip", platform, archive)
	if program.Generation != 0 || !program.Current {
		t.Fatalf("unexpected new program metadata: %+v", program)
	}
	assertProgramDownload(t, server, program.ID, archive, "application/zip")

	// A non-admin must not retrieve credentials through the program APIs.
	reader := macaron.New()
	reader.Use(func(ctx *macaron.Context) { ctx.Data["uid"] = 2 })
	reader.Get("/programs/:id", NodePrograms)
	reader.Get("/program/:id", DownloadNodeProgram)
	for _, path := range []string{fmt.Sprintf("/programs/%d", host.Id), fmt.Sprintf("/program/%d", program.ID)} {
		rec := httptest.NewRecorder()
		reader.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		if rec.Code != http.StatusForbidden {
			t.Fatalf("non-admin program request %s: HTTP %d", path, rec.Code)
		}
	}

	// Regeneration keeps the older program available and adds a current one.
	form = url.Values{"platform": {platform}, "grace_minutes": {"60"}}
	r = httptest.NewRequest(http.MethodPost, fmt.Sprintf("/regenerate-program/%d", host.Id), strings.NewReader(form.Encode()))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	w = httptest.NewRecorder()
	server.ServeHTTP(w, r)
	if w.Code != http.StatusOK || w.Header().Get("Content-Type") != "application/octet-stream" {
		t.Fatalf("regeneration failed: HTTP %d %s", w.Code, w.Body.String())
	}
	converted := w.Body.Bytes()
	var refreshed models.Host
	if ok, err := engine.ID(host.Id).Get(&refreshed); err != nil || !ok {
		t.Fatalf("cannot reload converted host: found=%t err=%v", ok, err)
	}
	host = refreshed
	listed = programList(t, server, host)
	if len(listed) != 2 || !listed[0].Current || listed[1].Current {
		t.Fatalf("unexpected program history after regeneration: %+v", listed)
	}
	latest := listed[0]
	assertProgramMetadata(t, latest, host, "standalone", platform, converted)
	if latest.Generation != host.NodeKeyRotationGeneration || !latest.Current {
		t.Fatalf("latest program metadata: %+v host=%+v", latest, host)
	}
	assertProgramDownload(t, server, program.ID, archive, "application/zip")
	assertProgramDownload(t, server, latest.ID, converted, "application/octet-stream")
	for action, count := range map[string]int{"create_bundle": 1, "regenerate_program": 1, "download_program": 3} {
		n, err := engine.Where("action = ? AND outcome = ? AND resource_id = ?", action, "success", host.Id).Count(new(models.OperationAudit))
		if err != nil || int(n) != count {
			t.Fatalf("audit action %s: got %d, want %d (err=%v)", action, n, count, err)
		}
	}
	w = httptest.NewRecorder()
	server.ServeHTTP(w, httptest.NewRequest(http.MethodPost, fmt.Sprintf("/remove/%d", host.Id), nil))
	if !strings.Contains(w.Body.String(), `"code":0`) {
		t.Fatalf("remove node failed: %s", w.Body.String())
	}
	if count, err := engine.Where("host_id = ?", host.Id).Count(new(models.HostProgram)); err != nil || count != 0 {
		t.Fatalf("program metadata survived node removal: %d %v", count, err)
	}
	if _, err := os.Stat(filepath.Join(os.Getenv("GOCRON_NODE_PROGRAM_DIR"), fmt.Sprint(host.Id))); !os.IsNotExist(err) {
		t.Fatalf("program files survived node removal: %v", err)
	}
}

func programList(t *testing.T, server *macaron.Macaron, host models.Host) []models.HostProgram {
	t.Helper()
	rec := httptest.NewRecorder()
	server.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, fmt.Sprintf("/programs/%d", host.Id), nil))
	var response struct {
		Code int
		Data []models.HostProgram
	}
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &response) != nil || response.Code != 0 {
		t.Fatalf("program list failed: HTTP %d %s", rec.Code, rec.Body.String())
	}
	if len(response.Data) == 0 {
		t.Fatal("program history is empty")
	}
	if strings.Contains(rec.Body.String(), "storage_name") {
		t.Fatal("program list exposed storage metadata")
	}
	return response.Data
}

func assertProgramMetadata(t *testing.T, first models.HostProgram, host models.Host, format, platform string, payload []byte) {
	t.Helper()
	digest := sha256.Sum256(payload)
	if first.HostId != host.Id || first.Format != format || first.Platform != platform || first.Size != int64(len(payload)) || first.Sha256 != hex.EncodeToString(digest[:]) {
		t.Fatalf("unexpected program metadata: %+v", first)
	}
}

func assertProgramDownload(t *testing.T, server *macaron.Macaron, id int64, want []byte, contentType string) {
	t.Helper()
	rec := httptest.NewRecorder()
	server.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, fmt.Sprintf("/program/%d", id), nil))
	if rec.Code != http.StatusOK || rec.Header().Get("Content-Type") != contentType ||
		rec.Header().Get("Cache-Control") != "no-store" || !strings.HasPrefix(rec.Header().Get("Content-Disposition"), "attachment;") {
		t.Fatalf("download failed: HTTP %d %v", rec.Code, rec.Header())
	}
	if string(rec.Body.Bytes()) != string(want) {
		t.Fatal("stored program differs from the originally generated download")
	}
}
