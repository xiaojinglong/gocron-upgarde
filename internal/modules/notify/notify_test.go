package notify

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestWebhookAcceptsAllSuccessfulHTTPStatuses(t *testing.T) {
	for _, status := range []int{http.StatusOK, http.StatusCreated, http.StatusNoContent} {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(status)
		}))
		retryable, err := postJSON(server.URL, `{"message":"ok"}`)
		server.Close()
		if retryable || err != nil {
			t.Fatalf("HTTP %d: retryable=%t err=%v; want success", status, retryable, err)
		}
	}
}

func TestSlackFormatRoundTripsChannelAndText(t *testing.T) {
	const channel = `test"channel`
	const text = "test & < > \\ \" \n \x01"
	var got struct {
		Channel string
		Text    string
	}
	if err := json.Unmarshal([]byte(formatSlack(text, channel)), &got); err != nil {
		t.Fatal(err)
	}
	want := strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;").Replace(text)
	if got.Channel != channel || got.Text != want {
		t.Fatalf("got %+v; want channel %q and text %q", got, channel, want)
	}
}

func TestWebhookTemplateRoundTripsOriginalValues(t *testing.T) {
	want := "测试 &quot; <a> \"windows\\path\"\n\t\x01"
	message := Message{"task_id": 42, "name": want, "status": want, "output": want, "remark": want}
	data, err := renderWebhookTemplate(`{"task_id":{{.TaskId}},"name":"{{.TaskName}}","status":"{{.Status}}","output":"{{.Result}}","remark":"{{.Remark}}"}`, message)
	if err != nil {
		t.Fatal(err)
	}
	var body map[string]interface{}
	if err := json.Unmarshal(data, &body); err != nil {
		t.Fatal(err)
	}
	for _, field := range []string{"name", "status", "output", "remark"} {
		if body[field] != want {
			t.Fatalf("field %s did not round-trip: %q", field, body[field])
		}
	}
	if body["task_id"] != float64(42) {
		t.Fatalf("task_id: %v", body["task_id"])
	}
}

func TestWebhookRejectsInvalidRenderedJSON(t *testing.T) {
	if _, err := renderWebhookTemplate(`{"result":{{.Result}}}`, Message{"output": "plain text"}); err == nil {
		t.Fatal("expected invalid JSON to be rejected")
	}
}

func TestWebhookDoesNotRetryPermanentHTTPStatus(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
	}))
	defer server.Close()
	if retryable, err := postJSON(server.URL, `{"message":"ok"}`); retryable || err == nil {
		t.Fatalf("retryable=%t err=%v; want a permanent error", retryable, err)
	}
}
