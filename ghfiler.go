package agentops

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os/exec"
	"strconv"
	"strings"
)

// execRunner runs a command with optional stdin and returns combined stdout.
// Injected into GHFiler for testability; defaults to os/exec.
type execRunner func(ctx context.Context, name string, args []string, stdin string) ([]byte, error)

func defaultExecRunner(ctx context.Context, name string, args []string, stdin string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, name, args...)
	if stdin != "" {
		cmd.Stdin = strings.NewReader(stdin)
	}
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(stderr.String())
		if msg == "" {
			msg = strings.TrimSpace(stdout.String())
		}
		return nil, fmt.Errorf("%s %s: %w: %s", name, strings.Join(args, " "), err, msg)
	}
	return stdout.Bytes(), nil
}

// GHFiler files issues through the GitHub CLI (`gh`). It requires `gh` on PATH
// and an authenticated session (GH_TOKEN / `gh auth login`).
type GHFiler struct {
	// Bin is the gh binary name/path. Empty defaults to "gh".
	Bin string
	// run executes commands. Empty defaults to os/exec.
	run execRunner
}

// NewGHFiler returns a GHFiler using the `gh` binary on PATH.
func NewGHFiler() *GHFiler { return &GHFiler{Bin: "gh", run: defaultExecRunner} }

func (g *GHFiler) bin() string {
	if strings.TrimSpace(g.Bin) != "" {
		return g.Bin
	}
	return "gh"
}

func (g *GHFiler) runner() execRunner {
	if g.run != nil {
		return g.run
	}
	return defaultExecRunner
}

// Find searches issues (any state) for the fingerprint marker embedded in the
// body, then confirms the exact marker is present before treating it as a
// match. The confirmation step is essential: `gh --search` is tokenized
// full-text, so it can surface issues that merely contain similar tokens; a
// false positive would silently merge an unrelated bug onto the wrong ticket.
func (g *GHFiler) Find(ctx context.Context, repo, fingerprint string) (*Issue, error) {
	marker := fingerprintMarker + fingerprint
	args := []string{"issue", "list",
		"-R", repo,
		"--state", "all",
		"--search", marker,
		"--limit", "20",
		"--json", "number,url,state,title,body",
	}
	out, err := g.runner()(ctx, g.bin(), args, "")
	if err != nil {
		return nil, err
	}
	var raw []struct {
		Number int    `json:"number"`
		URL    string `json:"url"`
		State  string `json:"state"`
		Title  string `json:"title"`
		Body   string `json:"body"`
	}
	if err := json.Unmarshal(out, &raw); err != nil {
		return nil, fmt.Errorf("agentops: parse gh issue list: %w", err)
	}
	// gh returns newest first. Return the first whose body literally carries
	// the marker (exact dedupe), ignoring search-rank false positives.
	for _, r := range raw {
		if strings.Contains(r.Body, marker) {
			return &Issue{Number: r.Number, URL: r.URL, State: strings.ToLower(r.State), Title: r.Title}, nil
		}
	}
	return nil, nil
}

// Create files a new issue. Labels are best-effort: gh fails the call if a
// label doesn't exist, so missing labels are created on demand first.
func (g *GHFiler) Create(ctx context.Context, repo string, spec IssueSpec) (*Issue, error) {
	if len(spec.Labels) > 0 {
		g.ensureLabels(ctx, repo, spec.Labels)
	}
	args := []string{"issue", "create",
		"-R", repo,
		"--title", spec.Title,
		"--body-file", "-",
	}
	for _, l := range spec.Labels {
		args = append(args, "--label", l)
	}
	out, err := g.runner()(ctx, g.bin(), args, spec.Body)
	if err != nil {
		return nil, err
	}
	url := strings.TrimSpace(lastNonEmptyLine(string(out)))
	return &Issue{Number: issueNumberFromURL(url), URL: url, State: "open", Title: spec.Title}, nil
}

func (g *GHFiler) Comment(ctx context.Context, repo string, number int, body string) error {
	args := []string{"issue", "comment", strconv.Itoa(number), "-R", repo, "--body-file", "-"}
	_, err := g.runner()(ctx, g.bin(), args, body)
	return err
}

func (g *GHFiler) Reopen(ctx context.Context, repo string, number int) error {
	args := []string{"issue", "reopen", strconv.Itoa(number), "-R", repo}
	_, err := g.runner()(ctx, g.bin(), args, "")
	return err
}

// ensureLabels creates any labels that don't yet exist. Best-effort: errors
// (including "already exists") are ignored because Create will surface a real
// failure if a label is genuinely unusable. We deliberately omit --force so an
// existing label keeps its color/description (no churn on every filing).
func (g *GHFiler) ensureLabels(ctx context.Context, repo string, labels []string) {
	for _, l := range labels {
		args := []string{"label", "create", l, "-R", repo}
		_, _ = g.runner()(ctx, g.bin(), args, "")
	}
}

func lastNonEmptyLine(s string) string {
	lines := strings.Split(strings.TrimSpace(s), "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		if v := strings.TrimSpace(lines[i]); v != "" {
			return v
		}
	}
	return ""
}

// issueNumberFromURL extracts the trailing number from a .../issues/123 URL.
func issueNumberFromURL(url string) int {
	url = strings.TrimRight(url, "/")
	i := strings.LastIndexByte(url, '/')
	if i < 0 {
		return 0
	}
	n, err := strconv.Atoi(url[i+1:])
	if err != nil {
		return 0
	}
	return n
}
