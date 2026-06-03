package agentops

import (
	"context"
	"fmt"
	"strings"
)

// TriggerSpec is the payload handed to a fix pipeline once a ticket is filed.
type TriggerSpec struct {
	Repo        string // "owner/name"
	IssueNumber int
	IssueURL    string
	Fingerprint string
	Title       string
	// Prompt is a ready-to-run instruction for the coding agent describing
	// the bug and asking for a fix PR. Built by Capture from the event.
	Prompt string
}

// TriggerResult reports the outcome of a pipeline trigger.
type TriggerResult struct {
	Triggered bool
	// Ref is an opaque handle to the run (Cursor Cloud agent ID, PR URL, …).
	Ref string
}

// Trigger kicks off the fix pipeline for a filed ticket. Implementations
// should be non-blocking where possible (enqueue and return a handle) and must
// never panic; Capture treats trigger errors as non-fatal.
type Trigger interface {
	Trigger(ctx context.Context, spec TriggerSpec) (TriggerResult, error)
}

// NoopTrigger does nothing. It is the default so Capture only files tickets
// unless a real pipeline is wired.
type NoopTrigger struct{}

func (NoopTrigger) Trigger(context.Context, TriggerSpec) (TriggerResult, error) {
	return TriggerResult{Triggered: false}, nil
}

// buildPrompt renders the agent instruction for a fix run from the event and
// the filed ticket.
func buildPrompt(ev ErrorEvent, fp, issueURL string) string {
	var b strings.Builder
	b.WriteString("You are fixing a bug surfaced by an automated agent tool error.\n\n")
	fmt.Fprintf(&b, "Tracking issue: %s\n", issueURL)
	fmt.Fprintf(&b, "Tool: %s\nPlatform: %s\nError code: %s\n", ev.Tool, ev.Platform, ev.Code)
	fmt.Fprintf(&b, "Observed error:\n%s\n\n", scrubText(strings.TrimSpace(ev.Message)))
	b.WriteString("Tasks:\n")
	b.WriteString("1. Reproduce and locate the root cause in the codebase.\n")
	b.WriteString("2. Implement a minimal, well-tested fix.\n")
	b.WriteString("3. Ensure the error path surfaces a clear, non-empty message.\n")
	b.WriteString("4. Add or update a regression test.\n")
	fmt.Fprintf(&b, "5. Open a PR that closes #%s.\n", fingerprintIssueRef(issueURL))
	fmt.Fprintf(&b, "\n(fingerprint: %s)\n", fp)
	return b.String()
}

func fingerprintIssueRef(url string) string {
	n := issueNumberFromURL(url)
	if n == 0 {
		return "the tracking issue"
	}
	return fmt.Sprintf("%d", n)
}
