package agentops

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestFingerprintStableAcrossVolatileDetails(t *testing.T) {
	a := ErrorEvent{Tool: "x", Platform: "p", Code: "internal_error", Message: `failed for id "abc-123" after 4500ms`}
	b := ErrorEvent{Tool: "x", Platform: "p", Code: "internal_error", Message: `failed for id "zzz-999" after 12ms`}
	if Fingerprint(a) != Fingerprint(b) {
		t.Fatalf("fingerprints differ for same error shape:\n%s\n%s", Fingerprint(a), Fingerprint(b))
	}
}

func TestFingerprintDistinguishesDifferentErrors(t *testing.T) {
	a := ErrorEvent{Tool: "x", Platform: "p", Code: "internal_error", Message: "not found"}
	b := ErrorEvent{Tool: "x", Platform: "p", Code: "internal_error", Message: "permission denied"}
	if Fingerprint(a) == Fingerprint(b) {
		t.Fatal("distinct errors collided")
	}
}

func TestFingerprintOverride(t *testing.T) {
	ev := ErrorEvent{Fingerprint: "custom", Message: "whatever"}
	if Fingerprint(ev) != "custom" {
		t.Fatalf("override ignored: %s", Fingerprint(ev))
	}
}

func TestRedactInputStripsSensitiveKeys(t *testing.T) {
	raw := json.RawMessage(`{"path":"/x","apiKey":"abc","nested":{"password":"p","ok":1}}`)
	out := redactInput(raw, 0)
	if strings.Contains(out, "abc") || strings.Contains(out, `"p"`) {
		t.Fatalf("secrets leaked:\n%s", out)
	}
	if !strings.Contains(out, redactedValue) {
		t.Fatalf("nothing redacted:\n%s", out)
	}
	if !strings.Contains(out, "/x") {
		t.Fatalf("non-sensitive value dropped:\n%s", out)
	}
}

func TestRedactInputUnparseable(t *testing.T) {
	out := redactInput(json.RawMessage(`{not json`), 0)
	if !strings.Contains(out, "unparseable") {
		t.Fatalf("unexpected: %s", out)
	}
}

func TestRenderTitleTruncates(t *testing.T) {
	ev := ErrorEvent{Tool: "t", Message: strings.Repeat("x", 300)}
	title := renderTitle(ev)
	if len([]rune(title)) > maxTitleLen {
		t.Fatalf("title too long: %d", len([]rune(title)))
	}
}
