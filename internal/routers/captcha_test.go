package routers

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/ouqiang/gocron/internal/modules/app"
	"github.com/ouqiang/gocron/internal/modules/setting"
	"gopkg.in/macaron.v1"
)

func TestCaptchaRoutePublicAfterInstall(t *testing.T) {
	installed, previous := app.Installed.Load(), app.Setting
	app.Installed.Store(true)
	app.Setting = &setting.Setting{}
	t.Cleanup(func() {
		app.Installed.Store(installed)
		app.Setting = previous
	})
	router := macaron.New()
	RegisterMiddleware(router)
	Register(router)
	request := httptest.NewRequest(http.MethodGet, "/api/user/captcha", nil)
	response := httptest.NewRecorder()
	router.ServeHTTP(response, request)
	var got struct {
		Code int `json:"code"`
		Data struct {
			ID    string `json:"id"`
			Image string `json:"image"`
		} `json:"data"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &got); err != nil || response.Code != http.StatusOK || got.Code != 0 || got.Data.ID == "" || !strings.HasPrefix(got.Data.Image, "data:image/png;base64,") {
		t.Fatalf("public CAPTCHA returned HTTP %d / API %d / decode error %v", response.Code, got.Code, err)
	}
}
