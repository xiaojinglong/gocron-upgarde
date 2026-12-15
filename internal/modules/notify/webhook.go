package notify

import (
	"bytes"
	"encoding/json"
	"errors"
	"text/template"
)

// Escape string interpolations for the existing template convention (values
// inside JSON quotes). Keep numeric values typed for unquoted placeholders.
func renderWebhookTemplate(source string, msg Message) ([]byte, error) {
	tmpl, err := template.New("webhook").Option("missingkey=error").Parse(source)
	if err != nil {
		return nil, errors.New("cannot parse template")
	}
	values := templateValues(msg)
	for key, value := range values {
		if text, ok := value.(string); ok {
			encoded, err := json.Marshal(text)
			if err != nil {
				return nil, errors.New("cannot encode template value")
			}
			values[key] = string(encoded[1 : len(encoded)-1])
		}
	}
	var body bytes.Buffer
	if err := tmpl.Execute(&body, values); err != nil {
		return nil, errors.New("cannot render template")
	}
	if !json.Valid(body.Bytes()) {
		return nil, errors.New("rendered template is not valid JSON")
	}
	return body.Bytes(), nil
}
