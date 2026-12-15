package httpclient

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestResponseOutputIsBounded(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, strings.Repeat("x", 2<<20))
	}))
	defer server.Close()
	got := Get(server.URL, 10)
	if got.StatusCode != http.StatusOK || len(got.Body) >= 2<<20 || !strings.HasSuffix(got.Body, "[response truncated]") {
		t.Fatalf("unexpected response: status %d, bytes %d", got.StatusCode, len(got.Body))
	}
}
