package host

import (
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"testing"

	"github.com/go-xorm/core"
	"github.com/go-xorm/xorm"
	"github.com/ouqiang/gocron/internal/models"
	"github.com/ouqiang/gocron/internal/modules/app"
	"github.com/ouqiang/gocron/internal/modules/setting"
	"github.com/ouqiang/gocron/internal/modules/utils"
	"gopkg.in/macaron.v1"
)

func TestNodeKeyHandlersRejectNonAdmin(t *testing.T) {
	for _, adminWithoutSession := range []bool{false, true} {
		server := macaron.New()
		server.Use(func(ctx *macaron.Context) {
			if adminWithoutSession {
				ctx.Data["is_admin"] = 1
			} else {
				ctx.Data["uid"] = 1
			}
		})
		server.Post("/rotate/:id", RotateKey)
		server.Post("/create", func(ctx *macaron.Context) string { return Store(ctx, HostForm{Name: "node"}) })
		for _, path := range []string{"/rotate/1", "/create"} {
			response := httptest.NewRecorder()
			server.ServeHTTP(response, httptest.NewRequest(http.MethodPost, path, nil))
			var body struct{ Code int }
			if err := json.Unmarshal(response.Body.Bytes(), &body); err != nil || body.Code != utils.UnauthorizedError {
				t.Fatalf("%s did not reject a non-admin session", path)
			}
			if strings.Contains(response.Body.String(), "node_key") || !strings.Contains(response.Header().Get("Cache-Control"), "no-store") {
				t.Fatalf("%s did not return a non-cacheable rejection without secrets", path)
			}
		}
	}
}

func TestNodeKeyHandlersIssueOnceWithoutOrdinaryDisclosure(t *testing.T) {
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
	engine.SetTableMapper(core.NewPrefixMapper(core.SnakeMapper{}, "host_router_regression_"))
	oldDB, oldSetting := models.Db, app.Setting
	models.Db, app.Setting = engine, &setting.Setting{NodeKeyStorageSecret: "test-only-storage-root"}
	t.Cleanup(func() {
		models.Db, app.Setting = oldDB, oldSetting
		engine.DropTables(&models.Host{})
		engine.Close()
	})
	if err := engine.Sync2(&models.Host{}); err != nil {
		t.Fatal(err)
	}
	legacy := models.Host{Name: "legacy", Port: 5921}
	legacyID, err := legacy.Create()
	if err != nil || legacyID < 1 {
		t.Fatal("could not create unprovisioned legacy host")
	}
	server := macaron.New()
	server.Use(func(ctx *macaron.Context) { ctx.Data["uid"], ctx.Data["is_admin"] = 1, 1 })
	server.Post("/create", func(ctx *macaron.Context) string {
		return Store(ctx, HostForm{Name: "node", Alias: "test", Port: 5921})
	})
	server.Post("/rotate/:id", RotateKey)
	server.Get("/detail/:id", Detail)
	server.Get("/hosts", Index)
	request := func(method, path string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		server.ServeHTTP(w, httptest.NewRequest(method, path, nil))
		return w
	}
	issue := func(path string) nodeKeyIssue {
		t.Helper()
		w := request(http.MethodPost, path)
		var body struct {
			Code int
			Data nodeKeyIssue
		}
		if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil || body.Code != utils.ResponseSuccess || body.Data.ID < 1 {
			t.Fatalf("%s did not issue a key for the host", path)
		}
		if w.Header().Get("Cache-Control") != "no-store" {
			t.Fatalf("%s returned a cacheable secret", path)
		}
		raw, err := base64.RawURLEncoding.Strict().DecodeString(body.Data.Key)
		if err != nil || len(raw) != 32 || base64.RawURLEncoding.EncodeToString(raw) != body.Data.Key {
			t.Fatalf("%s returned an incorrectly encoded key", path)
		}
		return body.Data
	}
	legacyPath := "/rotate/" + strconv.Itoa(int(legacyID))
	first, second := issue("/create"), issue(legacyPath)
	if first.Key == second.Key || first.ID == second.ID || second.ID != int(legacyID) {
		t.Fatal("regular creation and legacy initial provision did not issue distinct keys")
	}
	for _, path := range []string{"/detail/" + strconv.Itoa(first.ID), "/detail/" + strconv.Itoa(second.ID), "/hosts"} {
		body := request(http.MethodGet, path).Body.String()
		if strings.Contains(body, first.Key) || strings.Contains(body, second.Key) || strings.Contains(body, `"node_key"`) ||
			strings.Contains(body, "ciphertext") || !strings.Contains(body, `"has_node_key":true`) {
			t.Fatalf("%s must report only provisioning status", path)
		}
	}
}
