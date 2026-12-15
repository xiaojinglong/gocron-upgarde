package notify

import (
	"bytes"
	"context"
	"fmt"
	htmltemplate "html/template"
	"net/http"
	"strings"
	"time"
)

type Message map[string]interface{}

func taskID(msg Message) int {
	id, _ := msg["task_id"].(int)
	return id
}

func templateValues(msg Message) map[string]interface{} {
	return map[string]interface{}{
		"TaskId": msg["task_id"], "TaskName": msg["name"], "Status": msg["status"],
		"Result": msg["output"], "Remark": msg["remark"],
	}
}

func parseNotifyTemplate(notifyTemplate string, msg Message) (string, error) {
	tmpl, err := htmltemplate.New("notify").Option("missingkey=error").Parse(notifyTemplate)
	if err != nil {
		return "", err
	}
	var buf bytes.Buffer
	if err := tmpl.Execute(&buf, templateValues(msg)); err != nil {
		return "", err
	}
	return buf.String(), nil
}

var notificationHTTP = &http.Client{
	Timeout: 30 * time.Second,
	CheckRedirect: func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	},
}

func postJSON(url, body string) (bool, error) {
	return postJSONWithKey(context.Background(), url, body, "")
}

func postJSONWithKey(ctx context.Context, url, body, key string) (bool, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, strings.NewReader(body))
	if err != nil || (req.URL.Scheme != "http" && req.URL.Scheme != "https") || req.URL.Host == "" {
		return false, fmt.Errorf("invalid notification URL")
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "golang/gocron")
	if key != "" {
		req.Header.Set("Idempotency-Key", key)
	}
	resp, err := notificationHTTP.Do(req)
	if err != nil {
		// net/http errors can include URL credentials; never return or log the raw error.
		return true, fmt.Errorf("HTTP request failed")
	}
	defer resp.Body.Close()
	status := resp.StatusCode
	if status >= 200 && status < 300 {
		return false, nil
	}
	return status == http.StatusRequestTimeout || status == http.StatusTooManyRequests || status >= 500,
		fmt.Errorf("HTTP status %d", status)
}
