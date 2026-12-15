package user

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"testing"
	"time"

	"github.com/go-xorm/core"
	"github.com/go-xorm/xorm"
	"github.com/golang-jwt/jwt/v5"
	"github.com/ouqiang/gocron/internal/models"
	"github.com/ouqiang/gocron/internal/modules/app"
	"github.com/ouqiang/gocron/internal/modules/setting"
	"gopkg.in/macaron.v1"
)

func TestAccountTokenDoesNotCarryProfileOrRole(t *testing.T) {
	previous := app.Setting
	app.Setting = &setting.Setting{AuthSecret: "local-account-test-secret"}
	t.Cleanup(func() { app.Setting = previous })
	account := &models.User{Id: 5, Name: "profile_name", IsAdmin: 1, Status: models.Enabled, AuthVersion: "synthetic-test-version"}
	// Parse the locally generated token with the normal JWT signature check.
	// The signed claims should reference an account, not authorize a role.
	token, err := generateToken(account)
	if err != nil {
		t.Fatal(err)
	}
	parsed, err := jwt.Parse(token, func(_ *jwt.Token) (interface{}, error) {
		return []byte(app.Setting.AuthSecret), nil
	})
	if err != nil || !parsed.Valid {
		t.Fatal("fresh token did not verify", err)
	}
	claims := parsed.Claims.(jwt.MapClaims)
	if _, exists := claims["username"]; exists {
		t.Fatal("token carries a username instead of sourcing it from the account")
	}
	if _, exists := claims["is_admin"]; exists {
		t.Fatal("token carries an admin role instead of sourcing it from the account")
	}
}

func TestAccountSessionsTrackSecurityChanges(t *testing.T) {
	dsn := os.Getenv("GOCRON_ACCOUNT_TEST_MYSQL_DSN")
	if dsn == "" {
		t.Skip("set GOCRON_ACCOUNT_TEST_MYSQL_DSN to a disposable MySQL database")
	}
	engine, err := xorm.NewEngine("mysql", dsn)
	if err != nil {
		t.Fatal(err)
	}
	engine.SetTableMapper(core.NewPrefixMapper(core.SnakeMapper{}, "acct_router_test_"))
	previousDB, previousSetting := models.Db, app.Setting
	models.Db = engine
	app.Setting = &setting.Setting{AuthSecret: "local-account-test-secret"}
	t.Cleanup(func() {
		models.Db, app.Setting = previousDB, previousSetting
		if err := engine.DropTables(&models.User{}, &models.LoginLog{}); err != nil {
			t.Error(err)
		}
		engine.Close()
	})
	if err := engine.Sync2(&models.User{}, &models.LoginLog{}); err != nil {
		t.Fatal(err)
	}
	account := &models.User{Name: "test_admin", Email: "admin@example.test", Password: "original passphrase", IsAdmin: 1}
	id, err := account.Create()
	if err != nil {
		t.Fatal(err)
	}

	router := macaron.New()
	router.Get("/session", func(ctx *macaron.Context) {
		if err := RestoreToken(ctx); err != nil || !IsLogin(ctx) || Uid(ctx) != id {
			ctx.Resp.WriteHeader(http.StatusUnauthorized)
			return
		}
		if IsAdmin(ctx) {
			ctx.Resp.Write([]byte("admin:" + Username(ctx)))
			return
		}
		ctx.Resp.Write([]byte("user:" + Username(ctx)))
	})
	checkSession := func(token string, code int, body string) {
		t.Helper()
		req := httptest.NewRequest(http.MethodGet, "/session", nil)
		req.Header.Set("Auth-Token", token)
		response := httptest.NewRecorder()
		router.ServeHTTP(response, req)
		if response.Code != code || response.Body.String() != body {
			t.Fatalf("session status/body = %d %q, want %d %q", response.Code, response.Body.String(), code, body)
		}
	}
	signIn := func(name, password string) string {
		t.Helper()
		current := new(models.User)
		if !current.Match(name, password) {
			t.Fatal("test account failed to sign in")
		}
		token, err := generateToken(current)
		if err != nil {
			t.Fatal(err)
		}
		return token
	}

	// Use a test-only challenge entry to exercise real password authentication and token issuance.
	previousCaptchas := loginCaptchas
	loginCaptchas = newCaptchaStore(time.Minute, 1)
	t.Cleanup(func() { loginCaptchas = previousCaptchas })
	loginCaptchas.put("fixture", "012345", time.Now())
	adminLogin := postCaptchaLogin(t, url.Values{
		"username": {"test_admin"}, "password": {"original passphrase"},
		"captcha_id": {"fixture"}, "captcha_code": {"012345"},
	})
	var loginData struct {
		Token string `json:"token"`
	}
	if err := json.Unmarshal(adminLogin.Data, &loginData); err != nil || adminLogin.Code != 0 || loginData.Token == "" {
		t.Fatalf("valid login returned code %d, message %q, decode error %v", adminLogin.Code, adminLogin.Message, err)
	}
	adminToken := loginData.Token
	checkSession(adminToken, http.StatusOK, "admin:test_admin")
	if _, err := account.Update(id, models.CommonMap{"is_admin": 0, "name": "test_user"}); err != nil {
		t.Fatal(err)
	}
	checkSession(adminToken, http.StatusUnauthorized, "")
	userToken := signIn("test_user", "original passphrase")
	checkSession(userToken, http.StatusOK, "user:test_user")
	if _, err := account.Disable(id); err != nil {
		t.Fatal(err)
	}
	checkSession(userToken, http.StatusUnauthorized, "")
	if _, err := account.Enable(id); err != nil {
		t.Fatal(err)
	}
	checkSession(userToken, http.StatusUnauthorized, "")

	oldPasswordToken := signIn("test_user", "original passphrase")
	if changed, err := account.ChangePassword(id, "wrong passphrase", "new passphrase"); err != nil || changed {
		t.Fatalf("incorrect password change = %v, %v", changed, err)
	}
	checkSession(oldPasswordToken, http.StatusOK, "user:test_user")
	if changed, err := account.ChangePassword(id, "original passphrase", "new passphrase"); err != nil || !changed {
		t.Fatalf("correct password change = %v, %v", changed, err)
	}
	checkSession(oldPasswordToken, http.StatusUnauthorized, "")
	newPasswordToken := signIn("test_user", "new passphrase")
	checkSession(newPasswordToken, http.StatusOK, "user:test_user")
	if _, err := account.UpdatePassword(id, "reset passphrase"); err != nil {
		t.Fatal(err)
	}
	checkSession(newPasswordToken, http.StatusUnauthorized, "")
	resetToken := signIn("test_user", "reset passphrase")
	checkSession(resetToken, http.StatusOK, "user:test_user")
	if deleted, err := account.Delete(id); err != nil || deleted != 1 {
		t.Fatalf("deleted accounts = %d, %v", deleted, err)
	}
	checkSession(resetToken, http.StatusUnauthorized, "")
}
