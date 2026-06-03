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

func TestScrubTextMasksSecrets(t *testing.T) {
	cases := []string{
		`auth failed: token=ghp_abcdef1234567890`,
		`Authorization: Bearer abc.def.ghijklmnop`,
		`GET https://api.x.com/v1?access_token=secretvalue&id=5`,
		`jwt eyJhbGciOiJIUzI1.eyJzdWIiOiIxMjM.SflKxwRJSMeKKF2QT4`,
		`password: hunter2`,
	}
	for _, in := range cases {
		out := scrubText(in)
		if !strings.Contains(out, redactedValue) {
			t.Errorf("nothing masked in %q -> %q", in, out)
		}
	}
	for _, leak := range []string{"ghp_abcdef1234567890", "secretvalue", "hunter2"} {
		for _, in := range cases {
			if strings.Contains(scrubText(in), leak) {
				t.Errorf("secret %q leaked through scrub of %q", leak, in)
			}
		}
	}
}

func TestScrubTextLeavesNormalTextAlone(t *testing.T) {
	in := "themls: not found (listing 734 Nowita Pl)"
	if got := scrubText(in); got != in {
		t.Errorf("over-masked benign text: %q -> %q", in, got)
	}
}

func TestRedactInputMasksSecretInBenignKey(t *testing.T) {
	raw := json.RawMessage(`{"url":"https://x.com/cb?access_token=topsecret"}`)
	out := redactInput(raw, 0)
	if strings.Contains(out, "topsecret") {
		t.Fatalf("secret in URL value leaked:\n%s", out)
	}
}

func TestRenderTitleTruncates(t *testing.T) {
	ev := ErrorEvent{Tool: "t", Message: strings.Repeat("x", 300)}
	title := renderTitle(ev)
	if len([]rune(title)) > maxTitleLen {
		t.Fatalf("title too long: %d", len([]rune(title)))
	}
}
