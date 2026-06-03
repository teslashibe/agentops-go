package agentops

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"regexp"
	"strings"
	"time"
)

// ErrorEvent is the structured tool-error contract shared across services
// (the same schema feeds the in-app feedback tools). Tool, Platform, Code and
// Message are the minimum required to file a useful ticket; everything else is
// optional enrichment.
type ErrorEvent struct {
	// Tool is the failing tool name, e.g. "themls_get_json".
	Tool string `json:"tool"`
	// Platform is the connected platform / integration, e.g. "themls".
	Platform string `json:"platform"`
	// Code is the machine error code, e.g. "internal_error".
	Code string `json:"code"`
	// Message is the human-readable error message.
	Message string `json:"message"`
	// Input is the (redacted) tool input that produced the error. Sensitive
	// keys are stripped by Capture before the value is written to a ticket.
	Input json.RawMessage `json:"input,omitempty"`
	// SessionID correlates the error to an agent session.
	SessionID string `json:"session_id,omitempty"`
	// Stack is an optional stack trace or diagnostic context.
	Stack string `json:"stack,omitempty"`
	// Labels are extra GitHub labels applied in addition to the defaults
	// ("auto-filed" and "platform:<Platform>").
	Labels []string `json:"labels,omitempty"`
	// Fingerprint overrides the derived dedupe key. Leave empty to derive
	// one from Platform/Tool/Code/normalized Message.
	Fingerprint string `json:"fingerprint,omitempty"`

	// Repo optionally overrides Config.Repo for this event ("owner/name").
	Repo string `json:"repo,omitempty"`
	// Env carries environment metadata rendered into the ticket's
	// Environment section (e.g. "app_version", "commit", "stack").
	Env map[string]string `json:"env,omitempty"`
	// OccurredAt is when the error happened. Zero means "now".
	OccurredAt time.Time `json:"occurred_at,omitempty"`
}

// Action describes what Capture did with the event.
type Action string

const (
	// ActionCreated means a new issue was filed.
	ActionCreated Action = "created"
	// ActionDeduped means an existing open issue was found and commented on.
	ActionDeduped Action = "deduped"
	// ActionReopened means a closed issue matching the fingerprint was
	// re-opened and commented on.
	ActionReopened Action = "reopened"
)

// Result is the outcome of a Capture call.
type Result struct {
	// Fingerprint is the dedupe key used for this event.
	Fingerprint string `json:"fingerprint"`
	// Action is what happened to the ticket (created/deduped/reopened).
	Action Action `json:"action"`
	// IssueNumber and IssueURL identify the filed/matched issue.
	IssueNumber int    `json:"issue_number"`
	IssueURL    string `json:"issue_url"`
	// PipelineTriggered reports whether a fix pipeline was kicked off.
	PipelineTriggered bool `json:"pipeline_triggered"`
	// PipelineRef is an opaque handle to the triggered run (e.g. a Cursor
	// Cloud agent ID or a PR URL), when available.
	PipelineRef string `json:"pipeline_ref,omitempty"`
	// PipelineErr holds a non-fatal trigger error. A failed trigger never
	// fails Capture; the ticket is still filed.
	PipelineErr string `json:"pipeline_err,omitempty"`
}

// fingerprintMarker is embedded (as an HTML comment) in every filed issue body
// so the dedupe search can find prior occurrences reliably regardless of title
// changes.
const fingerprintMarker = "agentops:fingerprint="

var (
	reDigits  = regexp.MustCompile(`\d+`)
	reHex     = regexp.MustCompile(`\b[0-9a-fA-F]{8,}\b`)
	reUUID    = regexp.MustCompile(`\b[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}\b`)
	reQuoted  = regexp.MustCompile(`"[^"]*"|'[^']*'`)
	reSpaces  = regexp.MustCompile(`\s+`)
	reNonWord = regexp.MustCompile(`[^a-z0-9<> ]+`)
)

// normalizeMessage strips volatile substrings (ids, numbers, quoted values)
// so two occurrences of the "same" error collapse onto one fingerprint.
func normalizeMessage(msg string) string {
	s := strings.ToLower(strings.TrimSpace(msg))
	s = reUUID.ReplaceAllString(s, "<id>")
	s = reHex.ReplaceAllString(s, "<id>")
	s = reQuoted.ReplaceAllString(s, "<v>")
	s = reDigits.ReplaceAllString(s, "<n>")
	s = reNonWord.ReplaceAllString(s, " ")
	s = reSpaces.ReplaceAllString(s, " ")
	return strings.TrimSpace(s)
}

// Fingerprint returns the dedupe key for an event: the explicit override when
// set, otherwise a 16-hex-char digest of platform/tool/code/normalized
// message. Exported so callers (and tests) can precompute it.
func Fingerprint(ev ErrorEvent) string {
	if fp := strings.TrimSpace(ev.Fingerprint); fp != "" {
		return fp
	}
	key := strings.Join([]string{
		strings.ToLower(strings.TrimSpace(ev.Platform)),
		strings.ToLower(strings.TrimSpace(ev.Tool)),
		strings.ToLower(strings.TrimSpace(ev.Code)),
		normalizeMessage(ev.Message),
	}, "\x00")
	sum := sha256.Sum256([]byte(key))
	return hex.EncodeToString(sum[:])[:16]
}

// occurredAt returns the event time, defaulting to now.
func (ev ErrorEvent) occurredAt(now func() time.Time) time.Time {
	if !ev.OccurredAt.IsZero() {
		return ev.OccurredAt
	}
	return now()
}
