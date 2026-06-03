package agentops

import (
	"encoding/json"
	"regexp"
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

var (
	// reKVSecret masks `key=value` / `key: value` pairs whose key looks
	// sensitive, in free text (error messages, logs).
	reKVSecret = regexp.MustCompile(`(?i)\b(password|passwd|secret|token|api[_-]?key|apikey|access[_-]?key|client[_-]?secret|authorization|auth|cookie|credential|bearer|refresh[_-]?token)\b\s*[:=]\s*("[^"]*"|'[^']*'|\S+)`)
	// reQuerySecret masks sensitive URL query parameters.
	reQuerySecret = regexp.MustCompile(`(?i)([?&](?:password|secret|token|api[_-]?key|apikey|access[_-]?token|auth|sig|signature|key)=)[^&\s"]+`)
	// reBearer masks `Bearer <token>` headers.
	reBearer = regexp.MustCompile(`(?i)bearer\s+[A-Za-z0-9._\-]{8,}`)
	// reJWT masks JSON Web Tokens (three base64url segments).
	reJWT = regexp.MustCompile(`\beyJ[A-Za-z0-9_-]{5,}\.[A-Za-z0-9_-]{5,}\.[A-Za-z0-9_-]{5,}\b`)
)

// scrubText masks token-like secrets embedded in free text so they never land
// in a (potentially public) issue body, title, or fix prompt. Conservative by
// design — it targets recognizable secret shapes, not arbitrary values.
func scrubText(s string) string {
	if s == "" {
		return s
	}
	s = reJWT.ReplaceAllString(s, redactedValue)
	s = reBearer.ReplaceAllString(s, "Bearer "+redactedValue)
	s = reQuerySecret.ReplaceAllString(s, "${1}"+redactedValue)
	s = reKVSecret.ReplaceAllString(s, "${1}="+redactedValue)
	return s
}

// scrubStringValue masks a leaf string value found under a non-sensitive key:
// JWTs, bearer tokens, and URLs carrying secret query params still get masked.
func scrubStringValue(s string) string {
	out := scrubText(s)
	return out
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
	case string:
		// Leaf string under a non-sensitive key may still embed a secret
		// (token in a URL, a JWT). Scrub recognizable shapes.
		return scrubStringValue(t)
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
