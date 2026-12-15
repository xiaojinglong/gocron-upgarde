package audit

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/go-macaron/binding"
	"github.com/ouqiang/gocron/internal/models"
	"gopkg.in/macaron.v1"
)

func TestMutationAuditUsesBusinessOutcomeAndTypedTarget(t *testing.T) {
	type editForm struct {
		ID       int64  `json:"id"`
		Password string `json:"password"`
	}
	for _, tc := range []struct {
		name, body, response, outcome string
		wantID                        int64
		wantHTTP                      int
	}{
		{"success", `{"id":19,"password":"secret"}`, `{"code":0,"data":"secret"}`, "success", 19, 200},
		{"application failure", `{"id":19,"password":"secret"}`, `{"code":1,"message":"secret"}`, "failure", 19, 200},
		{"binding failure", `{"id":`, ``, "failure", 0, 400},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var entries []models.OperationAudit
			app := macaron.New()
			app.Use(func(ctx *macaron.Context) { ctx.Data["uid"], ctx.Data["username"] = 5, "admin" })
			app.Post("/user/store", record("save", "user", BoundID(func(form editForm) int64 { return form.ID }), false, func(entry models.OperationAudit) {
				entries = append(entries, entry)
			}), binding.Bind(editForm{}), func(_ editForm) string { return tc.response })
			request := httptest.NewRequest(http.MethodPost, "/user/store?token=secret", strings.NewReader(tc.body))
			request.Header.Set("Content-Type", "application/json")
			response := httptest.NewRecorder()
			app.ServeHTTP(response, request)
			if response.Code != tc.wantHTTP || len(entries) != 1 {
				t.Fatalf("HTTP %d, events %+v", response.Code, entries)
			}
			e := entries[0]
			if e.Actor != "admin" || e.ActorID != 5 || e.Action != "save" || e.Resource != "user" || e.ResourceID != tc.wantID || e.Outcome != tc.outcome || e.Created.IsZero() {
				t.Fatalf("unexpected event: %+v", e)
			}
			if tc.wantHTTP == 200 && response.Body.String() != tc.response {
				t.Fatalf("audit changed response: %q", response.Body.String())
			}
		})
	}
}

func TestSignedAuditIgnoresIncidentalUserIdentity(t *testing.T) {
	app := macaron.New()
	app.Use(func(ctx *macaron.Context) { ctx.Data["uid"], ctx.Data["username"] = 5, "admin" })
	var entry models.OperationAudit
	app.Post("/v1/task/enable/:id", record("enable", "task", PathID, true, func(e models.OperationAudit) { entry = e }), func() string { return `{"code":0}` })
	app.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodPost, "/v1/task/enable/17?sign=secret", nil))
	if entry.Actor != "signed_api" || entry.ActorID != 0 || entry.ResourceID != 17 || entry.Outcome != "success" {
		t.Fatalf("unexpected signed audit entry: %+v", entry)
	}
}

func TestAttachmentAuditHandlesExecutableAndZIP(t *testing.T) {
	for _, mime := range []string{"application/octet-stream", "application/zip"} {
		t.Run(mime, func(t *testing.T) {
			app := macaron.New()
			app.Use(func(ctx *macaron.Context) { ctx.Data["uid"], ctx.Data["username"] = 5, "admin" })
			var entry models.OperationAudit
			app.Post("/download/:id", recordResponse("download", "host", PathID, false, true, func(e models.OperationAudit) { entry = e }), func(ctx *macaron.Context) {
				ctx.Resp.Header().Set("Content-Type", mime)
				ctx.Resp.Write([]byte("not-json"))
			})
			w := httptest.NewRecorder()
			app.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/download/42", nil))
			if w.Code != http.StatusOK || w.Body.String() != "not-json" || entry.Outcome != "success" || entry.ResourceID != 42 {
				t.Fatalf("unexpected attachment response or audit record: status=%d outcome=%s id=%d", w.Code, entry.Outcome, entry.ResourceID)
			}
		})
	}
}
