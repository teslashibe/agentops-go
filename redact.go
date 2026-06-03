package agentops

import (
	"encoding/json"
	"strings"
)

// redactedValue replaces any value whose key looks sensitive.
const redactedValue = "[REDACTED]"

// sensitiveKeyParts are matched (case-insensitively, as substrings) against
// JSON object keys; matching values are replaced with redactedValue.
var sensitiveKeyParts = []string{
	"password", "passwd", "secret", "token", "apikey", "api_key",
	"authorization", "auth", "cookie", "session", "credential",
	"private", "access_key", "client_secret", "refresh", "bearer", "key",
}

func keyIsSensitive(key string) bool {
	k := strings.ToLower(key)
	for _, p := range sensitiveKeyParts {
		if strings.Contains(k, p) {
			return true
		}
	}
	return false
}

// redactInput parses raw JSON and recursively replaces values under sensitive
// keys with "[REDACTED]". On any parse error it returns a coarse fallback so a
// malformed/huge blob never leaks verbatim. maxBytes caps the rendered size
// (0 = a sane default).
func redactInput(raw json.RawMessage, maxBytes int) string {
	if maxBytes <= 0 {
		maxBytes = 4096
	}
	if len(raw) == 0 {
		return ""
	}
	var v any
	if err := json.Unmarshal(raw, &v); err != nil {
		// Not valid JSON — don't risk leaking; emit length only.
		return "(unparseable input, " + itoa(len(raw)) + " bytes)"
	}
	red := redactValue(v)
	out, err := json.MarshalIndent(red, "", "  ")
	if err != nil {
		return "(input could not be rendered)"
	}
	s := string(out)
	if len(s) > maxBytes {
		s = s[:maxBytes] + "\n… (truncated)"
	}
	return s
}

func redactValue(v any) any {
	switch t := v.(type) {
	case map[string]any:
		out := make(map[string]any, len(t))
		for k, val := range t {
			if keyIsSensitive(k) {
				out[k] = redactedValue
				continue
			}
			out[k] = redactValue(val)
		}
		return out
	case []any:
		out := make([]any, len(t))
		for i, val := range t {
			out[i] = redactValue(val)
		}
		return out
	default:
		return v
	}
}

// itoa is a tiny dependency-free int→string for the fallback path.
func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	neg := n < 0
	if neg {
		n = -n
	}
	var buf [20]byte
	i := len(buf)
	for n > 0 {
		i--
		buf[i] = byte('0' + n%10)
		n /= 10
	}
	if neg {
		i--
		buf[i] = '-'
	}
	return string(buf[i:])
}
