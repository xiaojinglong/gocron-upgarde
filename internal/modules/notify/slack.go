package notify

import (
	"encoding/json"
	"strings"
)

func formatSlack(content, channel string) string {
	content = strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;").Replace(content)
	body, _ := json.Marshal(map[string]string{"text": content, "username": "gocron", "channel": channel})
	return string(body)
}
