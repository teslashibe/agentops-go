package agentops

import (
	"context"
	"fmt"
	"strings"
)

// TriggerSpec is the payload handed to a pipeline once a ticket is filed.
type TriggerSpec struct {
	Repo        string // "owner/name"
	IssueNumber int
	IssueURL    string
	Fingerprint string
	Title       string
	// Kind classifies the run: "error" (automated tool-error fix), "bug" or
	// "feature" (user request triage/enrich). Implementations may use it for
	// routing/labels; it is also exported to CommandTrigger child env.
	Kind string
	// OpenPR requests that the agent open a PR (bugs/errors) vs. enrich-only
	// (features). Drives Cursor Cloud's autoCreatePR per call.
	OpenPR bool
	// Prompt is a ready-to-run instruction for the agent. Built by the
	// capturer from the event/request.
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

// buildEnrichPrompt renders the instruction for a Cursor triage agent that
// turns a user bug/feature request into a context-rich ticket: it investigates
// the codebase and comments the findings on the already-filed seed issue. For
// bugs it also implements a fix and opens a PR; features are enrich-only.
func buildEnrichPrompt(req Request, fp, issueURL string) string {
	ref := fingerprintIssueRef(issueURL)
	var b strings.Builder
	if req.Kind == KindFeature {
		b.WriteString("You are triaging a user FEATURE REQUEST into an actionable, code-aware GitHub issue.\n\n")
	} else {
		b.WriteString("You are triaging a user BUG REPORT into an actionable, code-aware GitHub issue.\n\n")
	}
	fmt.Fprintf(&b, "Tracking issue: %s (issue #%s — already filed; enrich it, do not open a new one)\n", issueURL, ref)
	if t := strings.TrimSpace(req.Title); t != "" {
		fmt.Fprintf(&b, "Title: %s\n", scrubText(t))
	}
	fmt.Fprintf(&b, "User request:\n%s\n\n", scrubText(strings.TrimSpace(req.Body)))

	b.WriteString("Investigate the codebase, then add a comment on the tracking issue with:\n")
	b.WriteString("1. Affected files / areas (concrete paths).\n")
	if req.Kind == KindFeature {
		b.WriteString("2. A short design sketch and implementation outline.\n")
		b.WriteString("3. Testable acceptance criteria (Given/When/Then).\n")
		b.WriteString("4. Open questions / risks.\n")
		b.WriteString("Apply appropriate labels. Do NOT open a pull request.\n")
	} else {
		b.WriteString("2. A root-cause hypothesis grounded in the code.\n")
		b.WriteString("3. Concrete reproduction steps.\n")
		b.WriteString("4. A minimal, well-tested fix, then open a PR that closes the issue.\n")
		b.WriteString("Apply appropriate labels.\n")
	}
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
