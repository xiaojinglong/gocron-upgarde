package user

import (
	"encoding/base64"
	"encoding/json"
	"image/png"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"gopkg.in/macaron.v1"
)

func TestLoginRequiresCaptchaBeforeCredentials(t *testing.T) {
	got := postCaptchaLogin(t, nil)
	if got.Code != 1 || !strings.Contains(got.Message, "验证码") {
		t.Fatalf("login without CAPTCHA returned %+v, want CAPTCHA failure", got)
	}
}

func TestLoginChecksCaptchaBeforeCredentials(t *testing.T) {
	now := time.Now()
	store := newCaptchaStore(time.Minute, 16)
	previous := loginCaptchas
	loginCaptchas = store
	t.Cleanup(func() { loginCaptchas = previous })
	const answer = "012345"
	store.put("wrong", answer, now)
	store.put("blank", answer, now)
	store.put("expired", answer, now.Add(-time.Minute))
	store.put("valid", answer, now)
	store.put("url-only", answer, now)
	for _, tc := range []struct {
		name, id, code string
		captchaFailure bool
	}{
		{"unknown", "missing", answer, true},
		{"wrong", "wrong", "012346", true},
		{"wrong consumes", "wrong", answer, true},
		{"blank", "blank", "", true},
		{"blank consumes", "blank", answer, true},
		{"expired", "expired", answer, true},
		{"valid reaches credentials", "valid", answer, false},
		{"replay", "valid", answer, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := postCaptchaLogin(t, url.Values{"captcha_id": {tc.id}, "captcha_code": {tc.code}})
			want := "用户名、密码不能为空"
			if tc.captchaFailure {
				want = "验证码错误或已失效，请刷新后重试"
			}
			if got.Code != 1 || got.Message != want {
				t.Fatalf("login = %+v, want %q", got, want)
			}
		})
	}
	got := submitCaptchaLogin(t, "/login?captcha_id=url-only&captcha_code="+answer, nil)
	if got.Code != 1 || !strings.Contains(got.Message, "验证码") {
		t.Fatalf("CAPTCHA found only in URL was accepted: %+v", got)
	}
}

func TestCaptchaEndpointReturnsOnlyPNGIDAndTTL(t *testing.T) {
	router := macaron.New()
	router.Get("/captcha", LoginCaptcha)
	get := func() string {
		t.Helper()
		res := httptest.NewRecorder()
		router.ServeHTTP(res, httptest.NewRequest(http.MethodGet, "/captcha", nil))
		if res.Code != http.StatusOK || res.Header().Get("Cache-Control") != "no-store" {
			t.Fatalf("CAPTCHA response status/headers = %d %v", res.Code, res.Header())
		}
		var got loginResponse
		if err := json.Unmarshal(res.Body.Bytes(), &got); err != nil || got.Code != 0 {
			t.Fatalf("bad CAPTCHA envelope: %+v, %v", got, err)
		}
		var data map[string]json.RawMessage
		if err := json.Unmarshal(got.Data, &data); err != nil || len(data) != 3 {
			t.Fatalf("bad CAPTCHA data: fields = %d, err = %v", len(data), err)
		}
		var id, image string
		var ttl int
		if json.Unmarshal(data["id"], &id) != nil || json.Unmarshal(data["image"], &image) != nil || json.Unmarshal(data["expires_in"], &ttl) != nil {
			t.Fatal("CAPTCHA JSON lacks id, image or expires_in")
		}
		idBytes, err := base64.RawURLEncoding.DecodeString(id)
		if err != nil || len(idBytes) != 16 || ttl != 120 {
			t.Fatalf("unexpected challenge ID encoding or TTL: %v, %d", err, ttl)
		}
		encoded, ok := strings.CutPrefix(image, "data:image/png;base64,")
		if !ok {
			t.Fatal("missing PNG data URL prefix")
		}
		img, err := png.Decode(base64.NewDecoder(base64.StdEncoding, strings.NewReader(encoded)))
		if err != nil || img.Bounds().Empty() {
			t.Fatalf("invalid PNG: %v", err)
		}
		return id
	}
	if a, b := get(), get(); a == b {
		t.Fatal("repeated CAPTCHA ID")
	}
}

func TestCaptchaStoreBoundAndAtomicConsume(t *testing.T) {
	now := time.Now()
	store := newCaptchaStore(time.Minute, 2)
	store.put("old", "012345", now)
	store.put("current", "012345", now.Add(time.Second))
	store.put("new", "012345", now.Add(2*time.Second))
	if store.consume("old", "012345", now.Add(3*time.Second)) {
		t.Fatal("oldest live CAPTCHA was not evicted")
	}
	if !store.consume("current", "012345", now.Add(3*time.Second)) {
		t.Fatal("capacity eviction removed more than the oldest entry")
	}
	var accepted atomic.Int32
	var pending sync.WaitGroup
	for range 16 {
		pending.Go(func() {
			if store.consume("new", "012345", now.Add(3*time.Second)) {
				accepted.Add(1)
			}
		})
	}
	pending.Wait()
	if got := accepted.Load(); got != 1 {
		t.Fatalf("concurrent requests accepted %d times, want 1", got)
	}
	store.put("boundary", "012345", now)
	if store.consume("boundary", "012345", now.Add(time.Minute)) {
		t.Fatal("CAPTCHA accepted at the expiration instant")
	}
}

type loginResponse struct {
	Code    int             `json:"code"`
	Message string          `json:"message"`
	Data    json.RawMessage `json:"data"`
}

func postCaptchaLogin(t *testing.T, values url.Values) loginResponse {
	t.Helper()
	return submitCaptchaLogin(t, "/login", values)
}

func submitCaptchaLogin(t *testing.T, target string, values url.Values) loginResponse {
	t.Helper()
	router := macaron.New()
	router.Post("/login", ValidateLogin)
	request := httptest.NewRequest(http.MethodPost, target, strings.NewReader(values.Encode()))
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	response := httptest.NewRecorder()
	router.ServeHTTP(response, request)
	var result loginResponse
	if err := json.Unmarshal(response.Body.Bytes(), &result); err != nil {
		t.Fatalf("login returned status %d, body %q: %v", response.Code, response.Body.String(), err)
	}
	return result
}
