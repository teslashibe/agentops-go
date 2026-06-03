package agentops

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

// defaultCursorBaseURL targets the Cloud Agents v1 API.
const defaultCursorBaseURL = "https://api.cursor.com"

// CursorCloudTrigger launches a Cursor Cloud agent against the target repo via
// the Cloud Agents API. The agent clones the repo at startingRef, works the
// prompt, and (with AutoCreatePR) opens a PR.
//
// Auth uses a Cursor Cloud Agents API key (Bearer). Note: the cloud-agents
// endpoint requires an agent-specific key, not a generic dashboard key.
type CursorCloudTrigger struct {
	// APIKey is the Cursor Cloud Agents API key. Required.
	APIKey string
	// BaseURL overrides the API host (default https://api.cursor.com).
	BaseURL string
	// Model is the agent model id (e.g. "composer-2"). Empty lets Cursor
	// choose its default.
	Model string
	// StartingRef is the branch the agent forks from (default "main").
	StartingRef string
	// AutoCreatePR asks the agent to open a PR when done (default true).
	AutoCreatePR bool
	// UsePrivateWorker routes the run to a self-hosted worker pool.
	UsePrivateWorker bool
	// HTTPClient overrides the default client (10s connect, no global
	// timeout so long runs aren't cut — context governs cancellation).
	HTTPClient *http.Client
	// RepoURL maps "owner/name" → full clone URL. Empty defaults to GitHub
	// https URLs.
	RepoURLFunc func(repo string) string
	// AuthScheme selects the Authorization header style: "basic" (default,
	// matches the documented v1 `-u KEY:` curl examples) or "bearer".
	AuthScheme string
}

func (c *CursorCloudTrigger) baseURL() string {
	if strings.TrimSpace(c.BaseURL) != "" {
		return strings.TrimRight(c.BaseURL, "/")
	}
	return defaultCursorBaseURL
}

func (c *CursorCloudTrigger) httpClient() *http.Client {
	if c.HTTPClient != nil {
		return c.HTTPClient
	}
	return &http.Client{Timeout: 30 * time.Second}
}

func (c *CursorCloudTrigger) repoURL(repo string) string {
	if c.RepoURLFunc != nil {
		return c.RepoURLFunc(repo)
	}
	if strings.HasPrefix(repo, "http://") || strings.HasPrefix(repo, "https://") {
		return repo
	}
	return "https://github.com/" + strings.TrimSuffix(repo, ".git")
}

// cursorCreateRequest mirrors POST /v1/agents.
type cursorCreateRequest struct {
	Prompt           cursorPrompt `json:"prompt"`
	Model            *cursorModel `json:"model,omitempty"`
	Repos            []cursorRepo `json:"repos"`
	AutoCreatePR     bool         `json:"autoCreatePR"`
	UsePrivateWorker bool         `json:"usePrivateWorker,omitempty"`
}

type cursorPrompt struct {
	Text string `json:"text"`
}

type cursorModel struct {
	ID string `json:"id"`
}

type cursorRepo struct {
	URL         string `json:"url"`
	StartingRef string `json:"startingRef,omitempty"`
}

// cursorCreateResponse captures the fields we surface; the API returns more.
type cursorCreateResponse struct {
	Agent struct {
		ID          string `json:"id"`
		URL         string `json:"url"`
		LatestRunID string `json:"latestRunId"`
	} `json:"agent"`
	// v0-compatibility: a flat id at the top level.
	ID string `json:"id"`
}

// Trigger creates a Cloud Agent and returns its id/url as the run ref.
func (c *CursorCloudTrigger) Trigger(ctx context.Context, spec TriggerSpec) (TriggerResult, error) {
	if strings.TrimSpace(c.APIKey) == "" {
		return TriggerResult{}, fmt.Errorf("agentops: CursorCloudTrigger requires APIKey")
	}
	ref := c.StartingRef
	if ref == "" {
		ref = "main"
	}
	body := cursorCreateRequest{
		Prompt: cursorPrompt{Text: spec.Prompt},
		Repos:  []cursorRepo{{URL: c.repoURL(spec.Repo), StartingRef: ref}},
		// Per-call OpenPR (e.g. bug=yes, feature=no) takes precedence; the
		// trigger's AutoCreatePR is a default for callers that don't set it.
		AutoCreatePR:     spec.OpenPR || c.AutoCreatePR,
		UsePrivateWorker: c.UsePrivateWorker,
	}
	if strings.TrimSpace(c.Model) != "" {
		body.Model = &cursorModel{ID: c.Model}
	}
	buf, err := json.Marshal(body)
	if err != nil {
		return TriggerResult{}, fmt.Errorf("agentops: marshal cursor request: %w", err)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL()+"/v1/agents", bytes.NewReader(buf))
	if err != nil {
		return TriggerResult{}, err
	}
	req.Header.Set("Content-Type", "application/json")
	// The Cloud Agents v1 API documents Basic auth (`-u KEY:`). Default to
	// that; allow Bearer for forward-compat / alternative deployments.
	if strings.EqualFold(strings.TrimSpace(c.AuthScheme), "bearer") {
		req.Header.Set("Authorization", "Bearer "+c.APIKey)
	} else {
		req.SetBasicAuth(c.APIKey, "")
	}

	resp, err := c.httpClient().Do(req)
	if err != nil {
		return TriggerResult{}, fmt.Errorf("agentops: cursor cloud request: %w", err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return TriggerResult{}, fmt.Errorf("agentops: cursor cloud %d: %s", resp.StatusCode, strings.TrimSpace(string(raw)))
	}
	var out cursorCreateResponse
	_ = json.Unmarshal(raw, &out)
	refID := firstNonEmpty(out.Agent.ID, out.ID)
	return TriggerResult{Triggered: true, Ref: firstNonEmpty(out.Agent.URL, refID)}, nil
}
