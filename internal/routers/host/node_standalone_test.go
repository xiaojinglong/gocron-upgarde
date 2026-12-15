package host

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"math/big"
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
	"github.com/ouqiang/gocron/internal/modules/setting"
	"gopkg.in/macaron.v1"
)

func TestStandaloneRejectsNonAdminBeforeBuild(t *testing.T) {
	for _, data := range []map[string]any{{"uid": 1}, {"is_admin": 1}} {
		server := macaron.New()
		server.Use(func(ctx *macaron.Context) {
			for k, v := range data {
				ctx.Data[k] = v
			}
		})
		server.Post("/create-standalone", CreateStandalone)
		server.Post("/replace-standalone/:id", ReplaceStandalone)
		server.Post("/regenerate-program/:id", RegenerateProgram)
		for _, p := range []string{"/create-standalone", "/replace-standalone/1", "/regenerate-program/1"} {
			w := httptest.NewRecorder()
			server.ServeHTTP(w, httptest.NewRequest(http.MethodPost, p, nil))
			if w.Code != http.StatusForbidden || w.Header().Get("Cache-Control") != "no-store" {
				t.Fatalf("expected non-cacheable forbidden response for %s, got %d", p, w.Code)
			}
		}
	}
}

func TestStandaloneBuilderPayloadEncodesPEMAsStrings(t *testing.T) {
	pem := "-----BEGIN TEST-----\nbody\n-----END TEST-----\n"
	data, err := standaloneBuildInput(42, 5921, [32]byte{}, bundleTLS{certPEM: []byte(pem), keyPEM: []byte(pem), clientCAPEM: []byte(pem)})
	if err != nil {
		t.Fatal(err)
	}
	var d map[string]any
	if err := json.Unmarshal(data, &d); err != nil {
		t.Fatal(err)
	}
	if len(d) != 6 || d["id"] != float64(42) || d["port"] != float64(5921) || d["key"] != strings.Repeat("A", 43) || d["cert_pem"] != pem || d["key_pem"] != pem || d["client_ca_pem"] != pem {
		t.Fatal("standalone builder payload changed")
	}
}

func TestStandaloneDownloadLifecycle(t *testing.T) {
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
	engine.SetTableMapper(core.NewPrefixMapper(core.SnakeMapper{}, "standalone_router_regression_"))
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
	const marker = "TEST_STANDALONE_PAYLOAD:"
	if err := os.WriteFile(good, []byte(`#!/bin/sh
set -eu
[ "$#" -eq 1 ] && [ "$1" = "$STANDALONE_TEST_PLATFORM" ]
cat "$STANDALONE_TEST_ELF"
printf 'TEST_STANDALONE_PAYLOAD:'
cat
`), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(bad, []byte("#!/bin/sh\necho 'internal-build-diagnostic' >&2\nexit 1\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("STANDALONE_TEST_ELF", elf)
	t.Setenv("STANDALONE_TEST_PLATFORM", platform)
	t.Setenv("GOCRON_NODE_BUNDLE_BUILDER", bad)
	server := macaron.New()
	server.Use(func(ctx *macaron.Context) { ctx.Data["uid"], ctx.Data["is_admin"] = 1, 1 })
	server.Post("/create-standalone", CreateStandalone)
	server.Post("/replace-standalone/:id", ReplaceStandalone)
	server.Post("/end-grace/:id", EndGrace)
	server.Post("/rotate/:id", RotateKey)
	server.Get("/programs/:id", NodePrograms)
	server.Get("/program/:id", DownloadNodeProgram)
	request := func(path string, form url.Values) *httptest.ResponseRecorder {
		r := httptest.NewRequest(http.MethodPost, path, strings.NewReader(form.Encode()))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		w := httptest.NewRecorder()
		server.ServeHTTP(w, r)
		return w
	}
	createForm := url.Values{"name": {"node.example"}, "port": {"6490"}, "alias": {"test node"}, "platform": {platform}}
	assertBuildFailure := func(w *httptest.ResponseRecorder) {
		t.Helper()
		if w.Code != http.StatusServiceUnavailable || w.Header().Get("Content-Disposition") != "" || strings.Contains(w.Body.String(), "internal-build-diagnostic") {
			t.Fatalf("expected redacted build failure, got HTTP %d", w.Code)
		}
	}
	assertBuildFailure(request("/create-standalone", createForm))
	if count, err := engine.Count(&models.Host{}); err != nil || count != 0 {
		t.Fatalf("failed build left a host behind: count=%d error=%v", count, err)
	}
	t.Setenv("GOCRON_NODE_BUNDLE_BUILDER", good)
	decodeDownload := func(w *httptest.ResponseRecorder) (int, string, string) {
		t.Helper()
		i := bytes.LastIndex(w.Body.Bytes(), []byte(marker))
		if w.Code != http.StatusOK || w.Header().Get("Content-Type") != "application/octet-stream" || w.Header().Get("Cache-Control") != "no-store" || w.Header().Get("X-Content-Type-Options") != "nosniff" || i < 4 || !bytes.HasPrefix(w.Body.Bytes(), []byte{0x7f, 'E', 'L', 'F'}) {
			t.Fatalf("expected a private executable attachment, got HTTP %d", w.Code)
		}
		var payload struct {
			ID, Port int
			Key      string
			Cert     string `json:"cert_pem"`
		}
		if err := json.Unmarshal(w.Body.Bytes()[i+len(marker):], &payload); err != nil || payload.Port != 6490 || payload.ID < 1 || payload.Cert == "" {
			t.Fatal("invalid compiler payload")
		}
		if want := fmt.Sprintf(`attachment; filename="gocron-node-%d-%s"`, payload.ID, platform); w.Header().Get("Content-Disposition") != want {
			t.Fatalf("incorrect attachment filename: want %q", want)
		}
		return payload.ID, payload.Key, payload.Cert
	}
	createResponse := request("/create-standalone", createForm)
	createBody := append([]byte(nil), createResponse.Body.Bytes()...)
	id, first, firstCert := decodeDownload(createResponse)
	var createdNode models.Host
	if err := createdNode.Find(id); err != nil {
		t.Fatal(err)
	}
	listed := programList(t, server, createdNode)
	if len(listed) != 1 || !listed[0].Current || listed[0].Format != "standalone" {
		t.Fatalf("unexpected initial program history: %+v", listed)
	}
	assertProgramDownload(t, server, listed[0].ID, createBody, "application/octet-stream")
	assertActive := func(want string) {
		t.Helper()
		node, raw, err := models.LookupHostNodeTarget(id, app.Setting.NodeKeyStorageSecret)
		defer clear(raw)
		if err != nil || node.StandalonePlatform != platform || base64.RawURLEncoding.EncodeToString(raw) != want {
			t.Fatalf("active key/mode did not match the built executable: %v", err)
		}
	}
	assertActive(first)
	createForm.Set("alias", "different alias")
	if w := request("/create-standalone", createForm); w.Code != http.StatusConflict {
		t.Fatalf("duplicate standalone host name was not rejected: HTTP %d", w.Code)
	}
	replacePath := fmt.Sprintf("/replace-standalone/%d", id)
	rotate := request(fmt.Sprintf("/rotate/%d", id), nil)
	if strings.Contains(rotate.Body.String(), "node_key") {
		t.Fatal("online rotation returned a raw key for a standalone host")
	}
	t.Setenv("GOCRON_NODE_BUNDLE_BUILDER", bad)
	assertBuildFailure(request(replacePath, nil))
	assertActive(first)
	t.Setenv("GOCRON_NODE_BUNDLE_BUILDER", good)
	replaceResponse := request(replacePath, nil)
	replaceBody := append([]byte(nil), replaceResponse.Body.Bytes()...)
	replacedID, next, nextCert := decodeDownload(replaceResponse)
	if replacedID != id || next == first || nextCert == firstCert {
		t.Fatal("replacement did not preserve ID and refresh both credentials")
	}
	assertActive(next)
	var replacedNode models.Host
	if err := replacedNode.Find(id); err != nil {
		t.Fatal(err)
	}
	listed = programList(t, server, replacedNode)
	if len(listed) != 2 || !listed[0].Current || listed[1].Current {
		t.Fatalf("unexpected replacement program history: %+v", listed)
	}
	assertProgramDownload(t, server, listed[0].ID, replaceBody, "application/octet-stream")
	assertProgramDownload(t, server, listed[1].ID, createBody, "application/octet-stream")
	var snapshot models.Host
	if err := snapshot.Find(id); err != nil || snapshot.GraceUntil < time.Now().Unix()+3550 || snapshot.GraceUntil > time.Now().Unix()+3600 {
		t.Fatalf("missing default hour grace: %v", err)
	}
	endPath := fmt.Sprintf("/end-grace/%d", id)
	if w := request(replacePath, url.Values{"grace_minutes": {"bad"}}); w.Code != http.StatusBadRequest {
		t.Fatal("malformed grace accepted")
	}
	if w := request(replacePath, nil); w.Code != http.StatusConflict {
		t.Fatal("nested grace accepted")
	}
	finish := request(endPath, url.Values{"generation": {fmt.Sprint(snapshot.NodeKeyRotationGeneration)}})
	if !strings.Contains(finish.Body.String(), `"code":0`) {
		t.Fatal("end grace failed")
	}
	_, immediate, _ := decodeDownload(request(replacePath, url.Values{"grace_minutes": {"0"}}))
	assertActive(immediate)
	var last models.Host
	if err := last.Find(id); err != nil || last.GraceUntil != 0 {
		t.Fatalf("immediate switch kept previous key: %v", err)
	}

	standard := models.Host{Name: "regular.example"}
	if _, err := standard.CreateWithNodeKey(app.Setting.NodeKeyStorageSecret); err != nil {
		t.Fatal(err)
	}
	if w := request(fmt.Sprintf("/replace-standalone/%d", standard.Id), nil); w.Code != http.StatusConflict {
		t.Fatalf("replacement accepted a regular node: HTTP %d", w.Code)
	}
}

func standaloneTLSFixture(t *testing.T) *setting.Setting {
	t.Helper()
	t.Setenv("GOCRON_NODE_PROGRAM_DIR", t.TempDir())
	dir := t.TempDir()
	write := func(name, typ string, der []byte) string {
		t.Helper()
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, pem.EncodeToMemory(&pem.Block{Type: typ, Bytes: der}), 0o600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	now := time.Now()
	makeCert := func(serial int64, issuer *x509.Certificate, signer *ecdsa.PrivateKey) (*x509.Certificate, *ecdsa.PrivateKey) {
		t.Helper()
		key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
		if err != nil {
			t.Fatal(err)
		}
		c := &x509.Certificate{SerialNumber: big.NewInt(serial), NotBefore: now.Add(-time.Hour), NotAfter: now.Add(time.Hour), BasicConstraintsValid: true, KeyUsage: x509.KeyUsageDigitalSignature}
		if issuer == nil {
			c.IsCA = true
			c.KeyUsage |= x509.KeyUsageCertSign
			issuer, signer = c, key
		} else {
			c.ExtKeyUsage = []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}
		}
		der, err := x509.CreateCertificate(rand.Reader, c, issuer, key.Public(), signer)
		if err != nil {
			t.Fatal(err)
		}
		c, err = x509.ParseCertificate(der)
		if err != nil {
			t.Fatal(err)
		}
		return c, key
	}
	issuer, issuerKey := makeCert(1, nil, nil)
	clientRoot, rootKey := makeCert(2, nil, nil)
	client, _ := makeCert(3, clientRoot, rootKey)
	keyDER, err := x509.MarshalPKCS8PrivateKey(issuerKey)
	if err != nil {
		t.Fatal(err)
	}
	issuerFile := write("issuer.pem", "CERTIFICATE", issuer.Raw)
	t.Setenv("GOCRON_NODE_BUNDLE_CA_CERT", issuerFile)
	t.Setenv("GOCRON_NODE_BUNDLE_CA_KEY", write("issuer-key.pem", "PRIVATE KEY", keyDER))
	t.Setenv("GOCRON_NODE_BUNDLE_CLIENT_CA", write("client-root.pem", "CERTIFICATE", clientRoot.Raw))
	return &setting.Setting{EnableTLS: true, CertFile: write("client.pem", "CERTIFICATE", client.Raw), CAFile: issuerFile, NodeKeyStorageSecret: "test-only-storage-root"}
}
