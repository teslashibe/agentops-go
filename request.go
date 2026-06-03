package agentops

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strings"
	"time"
)

// RequestKind classifies a user-submitted request.
type RequestKind string

const (
	// KindBug is a bug report; triage enriches the ticket and opens a fix PR.
	KindBug RequestKind = "bug"
	// KindFeature is a feature request; triage enriches the ticket only.
	KindFeature RequestKind = "feature"
)

// Request is a free-text user bug report or feature request. Unlike ErrorEvent
// (structured, machine-emitted), a Request is human prose that a triage agent
// turns into a code-aware ticket.
type Request struct {
	// Kind is "bug" or "feature". Required.
	Kind RequestKind `json:"kind"`
	// Title is an optional short summary. Derived from Body when empty.
	Title string `json:"title,omitempty"`
	// Body is the user's request text. Required.
	Body string `json:"body"`
	// Reporter identifies who submitted it (email / user id), for attribution.
	Reporter string `json:"reporter,omitempty"`
	// SessionID correlates to the originating agent session.
	SessionID string `json:"session_id,omitempty"`
	// Labels are extra GitHub labels (defaults + kind + needs-triage added).
	Labels []string `json:"labels,omitempty"`
	// Fingerprint overrides the derived dedupe key.
	Fingerprint string `json:"fingerprint,omitempty"`
	// Repo optionally overrides Config.Repo for this request ("owner/name").
	Repo string `json:"repo,omitempty"`
	// Env carries metadata rendered into the ticket (e.g. app_version).
	Env map[string]string `json:"env,omitempty"`
	// OccurredAt is when it was submitted. Zero means now.
	OccurredAt time.Time `json:"occurred_at,omitempty"`
}

// fingerprint returns the dedupe key: explicit override, else a digest of
// kind + normalized title/body. Free-text is normalized (numbers/ids/quotes
// stripped) so near-duplicate phrasings of the same ask collapse.
func (r Request) fingerprint() string {
	if fp := strings.TrimSpace(r.Fingerprint); fp != "" {
		return fp
	}
	basis := r.Title
	if strings.TrimSpace(basis) == "" {
		basis = r.Body
	}
	key := strings.Join([]string{
		string(r.Kind),
		normalizeMessage(basis),
	}, "\x00")
	sum := sha256.Sum256([]byte(key))
	return "req-" + hex.EncodeToString(sum[:])[:14]
}

func (r Request) occurredAt(now func() time.Time) time.Time {
	if !r.OccurredAt.IsZero() {
		return r.OccurredAt
	}
	return now()
}

// summary returns a one-line title basis (explicit Title or the first line of
// Body), scrubbed of secrets and length-capped for the issue title.
func (r Request) summary() string {
	s := strings.TrimSpace(r.Title)
	if s == "" {
		s = firstLine(r.Body)
	}
	return scrubText(s)
}

func renderRequestTitle(r Request) string {
	kind := string(r.Kind)
	if kind == "" {
		kind = "request"
	}
	title := fmt.Sprintf("[%s] %s", kind, r.summary())
	if len(title) > maxTitleLen {
		title = title[:maxTitleLen-1] + "…"
	}
	return title
}

// renderRequestBody builds the seed-ticket body. A Cursor triage agent later
// comments the codebase context; this is the deterministic, deduped seed.
func renderRequestBody(r Request, fp string, now func() time.Time) string {
	var b strings.Builder
	b.WriteString("<!-- " + fingerprintMarker + fp + " -->\n")
	b.WriteString("> Filed by [agentops-go](https://github.com/teslashibe/agentops-go) from a user request. A triage agent will enrich this with codebase context.\n\n")

	fmt.Fprintf(&b, "## %s request\n", titleCase(string(r.Kind)))
	b.WriteString(scrubText(strings.TrimSpace(r.Body)))
	b.WriteString("\n\n## Reported by\n")
	if r.Reporter != "" {
		fmt.Fprintf(&b, "- **reporter**: %s\n", r.Reporter)
	}
	if r.SessionID != "" {
		fmt.Fprintf(&b, "- **session**: `%s`\n", r.SessionID)
	}
	fmt.Fprintf(&b, "- **submitted**: %s\n", r.occurredAt(now).UTC().Format(time.RFC3339))
	for k, v := range r.Env {
		fmt.Fprintf(&b, "- **%s**: %s\n", k, scrubText(v))
	}
	fmt.Fprintf(&b, "\n<sub>fingerprint: `%s`</sub>\n", fp)
	return b.String()
}

func titleCase(s string) string {
	if s == "" {
		return s
	}
	return strings.ToUpper(s[:1]) + s[1:]
}

func requestLabels(r Request, defaults []string) []string {
	seen := map[string]bool{}
	var out []string
	add := func(l string) {
		l = strings.TrimSpace(l)
		if l == "" || seen[l] {
			return
		}
		seen[l] = true
		out = append(out, l)
	}
	for _, l := range defaults {
		add(l)
	}
	add(string(r.Kind))
	add("needs-triage")
	for _, l := range r.Labels {
		add(l)
	}
	return out
}

func requestDedupeComment(r Request, now func() time.Time) string {
	var b strings.Builder
	noun := "request"
	if r.Kind == KindBug {
		noun = "bug report"
	} else if r.Kind == KindFeature {
		noun = "feature request"
	}
	fmt.Fprintf(&b, "➕ **Another %s** for this item at %s.\n\n", noun, r.occurredAt(now).UTC().Format(time.RFC3339))
	if r.Reporter != "" {
		fmt.Fprintf(&b, "- reporter: %s\n", r.Reporter)
	}
	fmt.Fprintf(&b, "- request: %s\n", r.summary())
	return b.String()
}
