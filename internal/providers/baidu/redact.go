package baidu

import (
	"bytes"
	"encoding/json"
	"regexp"
	"strings"

	"github.com/1551462073/cloud-exporter/internal/codec"
)

var sensitive = regexp.MustCompile(`(?i)(authorization|credential|signature|password|secret|session.?token|access.?key|api.?key|cookie|bearer |security.?token|[?&]token=|bce-auth-v1/)`)
var authValue = regexp.MustCompile(`(?i)(bce-auth-v1/|bearer\s+|[?&](token|password|signature|access.?key|secret.?key)=)`)

func sensitiveField(name string) bool {
	return strings.EqualFold(name, "token") || sensitive.MatchString(name)
}

func redact(v any, known []string) any {
	switch x := v.(type) {
	case map[string]any:
		for _, k := range []string{"key", "name", "dimensionKey"} {
			if name, ok := x[k].(string); ok && sensitiveField(name) {
				if _, ok = x["value"]; ok {
					x["value"] = "[redacted]"
				}
			}
		}
		for k, val := range x {
			if sensitiveField(k) {
				x[k] = "[redacted]"
			} else if str, ok := val.(string); ok && (k == "metricName" || k == "name" || k == "scope" || k == "resourceType" || k == "dimensionKey" || k == "key" || k == "code" && authenticationCode(str)) {
				// Metric and dimension identifiers can name the subject being
				// measured, e.g. PasswordFailures, without containing a secret.
				x[k] = redactKnown(str, known)
			} else {
				x[k] = redact(val, known)
			}
		}
		return x
	case []any:
		for i := range x {
			x[i] = redact(x[i], known)
		}
		return x
	case string:
		if sensitive.MatchString(x) {
			return "[redacted]"
		}
		return redactKnown(x, known)
	default:
		return v
	}
}

func redactKnown(value string, known []string) string {
	if authValue.MatchString(value) {
		return "[redacted]"
	}
	for _, s := range known {
		if s != "" {
			value = strings.ReplaceAll(value, s, "[redacted]")
		}
	}
	return value
}

func safeJSON(raw []byte, known []string) []byte {
	var val any
	d := json.NewDecoder(bytes.NewReader(raw))
	d.UseNumber()
	if !json.Valid(raw) || d.Decode(&val) != nil {
		return []byte(`{"error":"non-JSON response omitted"}`)
	}
	return codec.JSON(redact(val, known))
}
