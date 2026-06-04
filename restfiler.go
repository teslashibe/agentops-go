package agentops

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// defaultGitHubAPI is the public GitHub REST API base.
const defaultGitHubAPI = "https://api.github.com"

// httpDoer is the subset of *http.Client used by RESTFiler (injectable in
// tests).
type httpDoer interface {
	Do(req *http.Request) (*http.Response, error)
}

// RESTFiler files issues through the GitHub REST API using a token — no `gh`
// CLI or git binary required, so it works inside a minimal container image.
// This is the recommended backend for server deployments.
//
// The token needs Issues read/write on the target repo (fine-grained PAT:
// "Issues" read & write; classic PAT: `repo`). A service-account token is
// ideal so filings are attributed to a bot.
type RESTFiler struct {
	// Token is the GitHub token. Required.
	Token string
	// BaseURL overrides the API host (e.g. GitHub Enterprise). Defaults to
	// https://api.github.com.
	BaseURL string
	// HTTPClient overrides the default client (10s timeout).
	HTTPClient httpDoer
}

// NewRESTFiler returns a RESTFiler for the public GitHub API.
func NewRESTFiler(token string) *RESTFiler {
	return &RESTFiler{Token: token}
}

func (f *RESTFiler) base() string {
	if strings.TrimSpace(f.BaseURL) != "" {
		return strings.TrimRight(f.BaseURL, "/")
	}
	return defaultGitHubAPI
}

func (f *RESTFiler) client() httpDoer {
	if f.HTTPClient != nil {
		return f.HTTPClient
	}
	return &http.Client{Timeout: 10 * time.Second}
}

// do issues an authenticated request and decodes a 2xx JSON body into out
// (out may be nil to discard). Non-2xx responses become errors carrying the
// status and a snippet of the body.
func (f *RESTFiler) do(ctx context.Context, method, path string, body, out any) error {
	var reqBody io.Reader
	if body != nil {
		buf, err := json.Marshal(body)
		if err != nil {
			return fmt.Errorf("agentops: marshal request: %w", err)
		}
		reqBody = bytes.NewReader(buf)
	}
	req, err := http.NewRequestWithContext(ctx, method, f.base()+path, reqBody)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+f.Token)
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	if reqBody != nil {
		req.Header.Set("Content-Type", "application/json")
	}

	resp, err := f.client().Do(req)
	if err != nil {
		return fmt.Errorf("agentops: github %s %s: %w", method, path, err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("agentops: github %s %s: %d: %s", method, path, resp.StatusCode, strings.TrimSpace(string(raw)))
	}
	if out != nil && len(raw) > 0 {
		if err := json.Unmarshal(raw, out); err != nil {
			return fmt.Errorf("agentops: decode github response: %w", err)
		}
	}
	return nil
}

// Find searches issues for the fingerprint marker, then confirms the literal
// marker is present in the body (search is tokenized; a rank-1 hit can be a
// false positive that would otherwise merge unrelated bugs).
func (f *RESTFiler) Find(ctx context.Context, repo, fingerprint string) (*Issue, error) {
	marker := fingerprintMarker + fingerprint
	q := fmt.Sprintf(`repo:%s is:issue in:body "%s"`, repo, marker)
	path := "/search/issues?per_page=20&q=" + url.QueryEscape(q)

	var sr struct {
		Items []struct {
			Number      int    `json:"number"`
			HTMLURL     string `json:"html_url"`
			State       string `json:"state"`
			Title       string `json:"title"`
			Body        string `json:"body"`
			PullRequest *struct {
				URL string `json:"url"`
			} `json:"pull_request,omitempty"`
		} `json:"items"`
	}
	if err := f.do(ctx, http.MethodGet, path, nil, &sr); err != nil {
		return nil, err
	}
	for _, it := range sr.Items {
		if it.PullRequest != nil { // search/issues also returns PRs; skip them
			continue
		}
		if strings.Contains(it.Body, marker) {
			return &Issue{Number: it.Number, URL: it.HTMLURL, State: strings.ToLower(it.State), Title: it.Title}, nil
		}
	}
	return nil, nil
}

func (f *RESTFiler) Create(ctx context.Context, repo string, spec IssueSpec) (*Issue, error) {
	owner, name, err := splitRepo(repo)
	if err != nil {
		return nil, err
	}
	if len(spec.Labels) > 0 {
		f.ensureLabels(ctx, owner, name, spec.Labels)
	}
	body := map[string]any{"title": spec.Title, "body": spec.Body}
	if len(spec.Labels) > 0 {
		body["labels"] = spec.Labels
	}
	var out struct {
		Number  int    `json:"number"`
		HTMLURL string `json:"html_url"`
		State   string `json:"state"`
		Title   string `json:"title"`
	}
	if err := f.do(ctx, http.MethodPost, fmt.Sprintf("/repos/%s/%s/issues", owner, name), body, &out); err != nil {
		return nil, err
	}
	return &Issue{Number: out.Number, URL: out.HTMLURL, State: strings.ToLower(out.State), Title: out.Title}, nil
}

func (f *RESTFiler) Comment(ctx context.Context, repo string, number int, body string) error {
	owner, name, err := splitRepo(repo)
	if err != nil {
		return err
	}
	path := fmt.Sprintf("/repos/%s/%s/issues/%s/comments", owner, name, strconv.Itoa(number))
	return f.do(ctx, http.MethodPost, path, map[string]any{"body": body}, nil)
}

func (f *RESTFiler) Reopen(ctx context.Context, repo string, number int) error {
	owner, name, err := splitRepo(repo)
	if err != nil {
		return err
	}
	path := fmt.Sprintf("/repos/%s/%s/issues/%s", owner, name, strconv.Itoa(number))
	return f.do(ctx, http.MethodPatch, path, map[string]any{"state": "open"}, nil)
}

// ensureLabels creates labels best-effort; an "already exists" 422 is expected
// and ignored.
func (f *RESTFiler) ensureLabels(ctx context.Context, owner, name string, labels []string) {
	for _, l := range labels {
		_ = f.do(ctx, http.MethodPost, fmt.Sprintf("/repos/%s/%s/labels", owner, name), map[string]any{"name": l}, nil)
	}
}

func splitRepo(repo string) (owner, name string, err error) {
	parts := strings.SplitN(strings.TrimSpace(repo), "/", 2)
	if len(parts) != 2 || parts[0] == "" || parts[1] == "" {
		return "", "", fmt.Errorf("agentops: repo must be owner/name, got %q", repo)
	}
	return parts[0], strings.TrimSuffix(parts[1], ".git"), nil
}
