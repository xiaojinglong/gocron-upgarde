package routers

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/go-xorm/xorm"
	"github.com/ouqiang/gocron/internal/models"
	"github.com/ouqiang/gocron/internal/modules/logger"
	"github.com/ouqiang/gocron/internal/modules/utils"
	"github.com/ouqiang/gocron/internal/routers/host"
	"github.com/ouqiang/gocron/internal/routers/loginlog"
	"github.com/ouqiang/gocron/internal/routers/task"
	"github.com/ouqiang/gocron/internal/routers/tasklog"
	"github.com/ouqiang/gocron/internal/routers/user"
	"gopkg.in/macaron.v1"
)

func TestListRoutesReportStorageFailure(t *testing.T) {
	t.Chdir(t.TempDir())
	logger.InitLogger()
	// A closed pool produces a deterministic local query error without making
	// a network request or depending on a locally configured database.
	engine, err := xorm.NewEngine("mysql", "fixture@tcp(127.0.0.1:1)/fixture")
	if err != nil {
		t.Fatal(err)
	}
	if err := engine.Close(); err != nil {
		t.Fatal(err)
	}
	previous := models.Db
	models.Db = engine
	t.Cleanup(func() { models.Db = previous })

	router := macaron.New()
	for _, route := range []struct {
		path   string
		handle func(*macaron.Context) string
	}{
		{"/task", task.Index},
		{"/task/log", tasklog.Index},
		{"/host", host.Index},
		{"/host/all", host.All},
		{"/user", user.Index},
		{"/system/login-log", loginlog.Index},
	} {
		router.Get(route.path, route.handle)
		t.Run(route.path, func(t *testing.T) {
			response := httptest.NewRecorder()
			router.ServeHTTP(response, httptest.NewRequest(http.MethodGet, route.path, nil))
			var got struct {
				Code int `json:"code"`
				Data any `json:"data"`
			}
			if err := json.Unmarshal(response.Body.Bytes(), &got); err != nil {
				t.Fatal(err)
			}
			if response.Code != http.StatusOK || got.Code != utils.ServerError || got.Data != nil {
				t.Fatalf("expected a failure envelope with no list data; HTTP %d: %s", response.Code, response.Body)
			}
		})
	}
}
