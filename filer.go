package agentops

import "context"

// Issue is the minimal view of a GitHub issue the dedupe logic needs.
type Issue struct {
	Number int    `json:"number"`
	URL    string `json:"url"`
	State  string `json:"state"` // "open" or "closed" (lowercased)
	Title  string `json:"title"`
}

// IssueSpec is the request to create an issue.
type IssueSpec struct {
	Title  string
	Body   string
	Labels []string
}

// Filer abstracts the GitHub backend so callers can swap the default `gh` CLI
// implementation for the REST API, an in-memory fake (tests), or a queue.
type Filer interface {
	// Find returns the most recent issue (any state) whose body carries the
	// fingerprint marker, or nil when none exists.
	Find(ctx context.Context, repo, fingerprint string) (*Issue, error)
	// Create files a new issue and returns it.
	Create(ctx context.Context, repo string, spec IssueSpec) (*Issue, error)
	// Comment adds a comment to an existing issue.
	Comment(ctx context.Context, repo string, number int, body string) error
	// Reopen transitions a closed issue back to open. A no-op on open issues.
	Reopen(ctx context.Context, repo string, number int) error
}
