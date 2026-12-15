package host

import (
	"bytes"
	"encoding/base64"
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
	"time"

	"github.com/go-xorm/core"
	"github.com/go-xorm/xorm"
	"github.com/ouqiang/gocron/internal/models"
	"github.com/ouqiang/gocron/internal/modules/app"
	"gopkg.in/macaron.v1"
)

func TestRegenerateProgramLifecycle(t *testing.T) {
	if runtime.GOOS != "linux" || bundleMachine("linux-"+runtime.GOARCH) == 0 {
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
	engine.SetTableMapper(core.NewPrefixMapper(core.SnakeMapper{}, "regenerate_router_regression_"))
	oldDB, oldSetting := models.Db, app.Setting
	models.Db, app.Setting = engine, standaloneTLSFixture(t)
	t.Cleanup(func() {
		models.Db, app.Setting = oldDB, oldSetting
		engine.DropTables(&models.HostProgram{}, &models.Host{})
		engine.Close()
	})
	if err := engine.Sync2(&models.Host{}, &models.HostProgram{}); err != nil {
		t.Fatal(err)
	}
	platform := "linux-" + runtime.GOARCH
	elf, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	good, bad := filepath.Join(dir, "good"), filepath.Join(dir, "bad")
	const marker = "TEST_REGENERATE_PAYLOAD:"
	if err := os.WriteFile(good, []byte(`#!/bin/sh
set -eu
[ "$#" -eq 1 ] && [ "$1" = "$REGENERATE_TEST_PLATFORM" ]
cat "$REGENERATE_TEST_ELF"
printf 'TEST_REGENERATE_PAYLOAD:'
cat
`), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(bad, []byte("#!/bin/sh\necho 'internal-regenerate-diagnostic' >&2\nexit 1\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("REGENERATE_TEST_ELF", elf)
	t.Setenv("REGENERATE_TEST_PLATFORM", platform)
	t.Setenv("GOCRON_NODE_BUNDLE_BUILDER", bad)
	server := macaron.New()
	server.Use(func(ctx *macaron.Context) { ctx.Data["uid"], ctx.Data["is_admin"] = 1, 1 })
	server.Post("/regenerate-program/:id", RegenerateProgram)
	server.Post("/end-grace/:id", EndGrace)
	request := func(path string, form url.Values) *httptest.ResponseRecorder {
		r := httptest.NewRequest(http.MethodPost, path, strings.NewReader(form.Encode()))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		w := httptest.NewRecorder()
		server.ServeHTTP(w, r)
		return w
	}
	host := models.Host{Name: "ordinary.example", Port: 6490}
	oldKey, err := host.CreateWithNodeKey(app.Setting.NodeKeyStorageSecret)
	if err != nil {
		t.Fatal(err)
	}
	id := int(host.Id)
	path := fmt.Sprintf("/regenerate-program/%d", id)
	form := url.Values{"platform": {platform}, "grace_minutes": {"60"}}
	assertBuildFailure := func(w *httptest.ResponseRecorder) {
		t.Helper()
		if w.Code != http.StatusServiceUnavailable || w.Header().Get("Content-Disposition") != "" || strings.Contains(w.Body.String(), "internal-regenerate-diagnostic") {
			t.Fatalf("expected redacted build failure, got HTTP %d", w.Code)
		}
	}
	assertBuildFailure(request(path, form))
	host2 := models.Host{}
	if err := host2.Find(id); err != nil || host2.StandalonePlatform != "" || host2.NodeKeyCiphertext == "" {
		t.Fatalf("failed build changed the ordinary host: %+v %v", host2, err)
	}
	if current, raw, err := models.LookupHostNodeTarget(id, app.Setting.NodeKeyStorageSecret); err != nil || base64.RawURLEncoding.EncodeToString(raw) != oldKey || current.StandalonePlatform != "" {
		t.Fatal("failed build changed the active identity")
	}
	for _, badForm := range []url.Values{
		{"platform": {"linux-invalid"}, "grace_minutes": {"60"}},
		{"platform": {platform}, "grace_minutes": {"30"}},
	} {
		if w := request(path, badForm); w.Code != http.StatusBadRequest {
			t.Fatalf("invalid input accepted: HTTP %d", w.Code)
		}
	}
	if w := request("/regenerate-program/32000", form); w.Code != http.StatusNotFound {
		t.Fatalf("unknown host accepted: HTTP %d", w.Code)
	}
	t.Setenv("GOCRON_NODE_BUNDLE_BUILDER", good)
	decode := func(w *httptest.ResponseRecorder, port, hostID int) ([]byte, string) {
		t.Helper()
		i := bytes.LastIndex(w.Body.Bytes(), []byte(marker))
		if w.Code != http.StatusOK || w.Header().Get("Content-Type") != "application/octet-stream" || w.Header().Get("Cache-Control") != "no-store" || w.Header().Get("X-Content-Type-Options") != "nosniff" || i < 4 || !bytes.HasPrefix(w.Body.Bytes(), []byte{0x7f, 'E', 'L', 'F'}) {
			t.Fatalf("expected executable attachment, got HTTP %d", w.Code)
		}
		var payload struct {
			ID, Port int
			Key      string
			Cert     string `json:"cert_pem"`
		}
		if err := json.Unmarshal(w.Body.Bytes()[i+len(marker):], &payload); err != nil || payload.ID != hostID || payload.Port != port || payload.Key == "" || payload.Cert == "" {
			t.Fatal("invalid builder payload")
		}
		if want := fmt.Sprintf(`attachment; filename="gocron-node-%d-%s"`, hostID, platform); w.Header().Get("Content-Disposition") != want {
			t.Fatalf("unexpected attachment filename %q, want %q", w.Header().Get("Content-Disposition"), want)
		}
		return w.Body.Bytes()[:i], payload.Key
	}
	_, firstKey := decode(request(path, form), 6490, id)
	var converted models.Host
	if err := converted.Find(id); err != nil || converted.StandalonePlatform != platform || converted.NodeCertFingerprint == "" || converted.GraceUntil < time.Now().Unix()+3550 || converted.PreviousNodeCertFingerprint != "" {
		t.Fatalf("ordinary host was not safely converted: %+v %v", converted, err)
	}
	if _, raw, err := models.LookupHostNodeTarget(id, app.Setting.NodeKeyStorageSecret); err != nil || base64.RawURLEncoding.EncodeToString(raw) != firstKey || firstKey == oldKey {
		t.Fatal("new active key does not match the program")
	}
	previous, oldRaw, err := models.LookupPreviousStandaloneTarget(id, converted.NodeKeyRotationGeneration, app.Setting.NodeKeyStorageSecret)
	if err != nil || base64.RawURLEncoding.EncodeToString(oldRaw) != oldKey || previous.PreviousNodeCertFingerprint != "" {
		t.Fatalf("old ordinary identity not available only during grace: %v", err)
	}
	clear(oldRaw)
	end := request(fmt.Sprintf("/end-grace/%d", id), url.Values{"generation": {fmt.Sprint(converted.NodeKeyRotationGeneration)}})
	if !strings.Contains(end.Body.String(), `"code":0`) {
		t.Fatalf("early end failed: %s", end.Body.String())
	}
	if _, key, err := models.LookupPreviousStandaloneTarget(id, converted.NodeKeyRotationGeneration, app.Setting.NodeKeyStorageSecret); err == nil || key != nil {
		t.Fatal("old ordinary key still usable after early end")
	}
	ordinary2 := models.Host{Name: "immediate.example", Port: 6491}
	if _, err := ordinary2.CreateWithNodeKey(app.Setting.NodeKeyStorageSecret); err != nil {
		t.Fatal(err)
	}
	_, _ = decode(request(fmt.Sprintf("/regenerate-program/%d", ordinary2.Id), url.Values{"platform": {platform}, "grace_minutes": {"0"}}), 6491, int(ordinary2.Id))
	var immediate models.Host
	if err := immediate.Find(int(ordinary2.Id)); err != nil || immediate.StandalonePlatform != platform || immediate.GraceUntil != 0 || immediate.PreviousNodeKeyCiphertext != "" {
		t.Fatalf("immediate conversion kept a previous identity: %+v %v", immediate, err)
	}
}
