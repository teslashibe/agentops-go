package agentops

import (
	"context"
	"fmt"
	"strings"
	"time"
)

// DefaultLabels are applied to every filed ticket.
var DefaultLabels = []string{"auto-filed", "bug"}

// Config configures a Capturer.
type Config struct {
	// Repo is the default target repository ("owner/name"). Required unless
	// every ErrorEvent sets Repo.
	Repo string
	// Filer is the GitHub backend. Defaults to NewGHFiler() (the `gh` CLI).
	Filer Filer
	// Trigger is the fix pipeline. Defaults to NoopTrigger{} (file only).
	Trigger Trigger
	// Labels override DefaultLabels when non-nil (the platform label is
	// always added on top).
	Labels []string
	// EnablePipeline gates the fix pipeline. When false (default) Capture
	// only files/dedupes tickets and never triggers Trigger. This is the
	// "behind a config flag" switch the integration shim toggles.
	EnablePipeline bool
	// RedactBytes caps the rendered tool-input size in the ticket body.
	RedactBytes int
	// DedupeTTL is how long a freshly filed fingerprint is remembered
	// in-process so rapid recurrences dedupe even before GitHub search
	// indexes the issue. Defaults to 5m.
	DedupeTTL time.Duration
	// Now overrides the clock (tests). Defaults to time.Now.
	Now func() time.Time
}

// Capturer files tickets and optionally triggers fix pipelines. Construct with
// New; safe for concurrent use as long as the Filer/Trigger are.
type Capturer struct {
	cfg    Config
	dedupe *dedupeStore
}

// New validates cfg and returns a Capturer with defaults applied.
func New(cfg Config) (*Capturer, error) {
	if cfg.Filer == nil {
		cfg.Filer = NewGHFiler()
	}
	if cfg.Trigger == nil {
		cfg.Trigger = NoopTrigger{}
	}
	if cfg.Labels == nil {
		cfg.Labels = DefaultLabels
	}
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	if strings.TrimSpace(cfg.Repo) == "" {
		// Allowed only if the caller always sets ErrorEvent.Repo; we can't
		// know that here, so warn lazily at Capture time instead of failing.
	}
	return &Capturer{cfg: cfg, dedupe: newDedupeStore(cfg.DedupeTTL, cfg.Now)}, nil
}

// Capture files (or dedupes onto) a GitHub ticket for ev and, when the pipeline
// is enabled, triggers a fix run. It returns an error only when the ticket
// cannot be filed; a failed pipeline trigger is reported via Result.PipelineErr.
func (c *Capturer) Capture(ctx context.Context, ev ErrorEvent) (Result, error) {
	repo := firstNonEmpty(ev.Repo, c.cfg.Repo)
	if repo == "" {
		return Result{}, fmt.Errorf("agentops: no repo set (Config.Repo or ErrorEvent.Repo required)")
	}
	if strings.TrimSpace(ev.Message) == "" && strings.TrimSpace(ev.Code) == "" {
		return Result{}, fmt.Errorf("agentops: event needs at least a Message or Code")
	}

	fp := Fingerprint(ev)
	res := Result{Fingerprint: fp}

	// Serialize concurrent captures of the same fingerprint so a burst of
	// identical errors can't race past the Find→Create check (M1).
	unlock := c.dedupe.lock(repo + "\x00" + fp)
	defer unlock()

	// Find is authoritative for the issue's current state (so a closed-then-
	// recurring bug is correctly reopened). The in-process cache is only a
	// fallback for the window where a just-filed issue isn't yet discoverable
	// via GitHub's eventually-consistent search index — preventing a
	// duplicate, not masking a state change.
	existing, err := c.cfg.Filer.Find(ctx, repo, fp)
	if err != nil {
		return res, fmt.Errorf("agentops: dedupe search: %w", err)
	}
	if existing == nil {
		if cached, ok := c.dedupe.get(repo + "\x00" + fp); ok {
			existing = &cached
		}
	}

	if existing != nil {
		res.IssueNumber = existing.Number
		res.IssueURL = existing.URL
		comment := dedupeComment(ev, 0, c.cfg.Now)
		if strings.EqualFold(existing.State, "closed") {
			if err := c.cfg.Filer.Reopen(ctx, repo, existing.Number); err != nil {
				return res, fmt.Errorf("agentops: reopen #%d: %w", existing.Number, err)
			}
			res.Action = ActionReopened
		} else {
			res.Action = ActionDeduped
		}
		if err := c.cfg.Filer.Comment(ctx, repo, existing.Number, comment); err != nil {
			return res, fmt.Errorf("agentops: comment #%d: %w", existing.Number, err)
		}
		// A reopened (previously-fixed-but-recurring) bug is worth another
		// fix attempt; a still-open one already has a pipeline in flight.
		if res.Action == ActionReopened {
			c.maybeTrigger(ctx, ev, fp, repo, &res)
		}
		c.dedupe.put(repo+"\x00"+fp, Issue{Number: existing.Number, URL: existing.URL, State: "open"})
		return res, nil
	}

	spec := IssueSpec{
		Title:  renderTitle(ev),
		Body:   renderBody(ev, fp, c.cfg.Now, c.cfg.RedactBytes),
		Labels: labelsFor(ev, c.cfg.Labels),
	}
	issue, err := c.cfg.Filer.Create(ctx, repo, spec)
	if err != nil {
		return res, fmt.Errorf("agentops: create issue: %w", err)
	}
	res.Action = ActionCreated
	res.IssueNumber = issue.Number
	res.IssueURL = issue.URL
	c.dedupe.put(repo+"\x00"+fp, *issue)

	c.maybeTrigger(ctx, ev, fp, repo, &res)
	return res, nil
}

// CaptureRequest files (or dedupes onto) a GitHub ticket for a user-submitted
// bug report or feature request, then — when the pipeline is enabled —
// dispatches a triage agent to enrich the ticket with codebase context (and,
// for bugs, open a fix PR). Filing is deterministic and deduped; the agent
// only ever enriches the already-filed issue. Returns an error only when the
// ticket cannot be filed.
func (c *Capturer) CaptureRequest(ctx context.Context, req Request) (Result, error) {
	repo := firstNonEmpty(req.Repo, c.cfg.Repo)
	if repo == "" {
		return Result{}, fmt.Errorf("agentops: no repo set (Config.Repo or Request.Repo required)")
	}
	if req.Kind != KindBug && req.Kind != KindFeature {
		return Result{}, fmt.Errorf("agentops: request Kind must be %q or %q", KindBug, KindFeature)
	}
	if strings.TrimSpace(req.Body) == "" {
		return Result{}, fmt.Errorf("agentops: request needs a Body")
	}

	fp := req.fingerprint()
	res := Result{Fingerprint: fp}
	key := repo + "\x00" + fp

	unlock := c.dedupe.lock(key)
	defer unlock()

	existing, err := c.cfg.Filer.Find(ctx, repo, fp)
	if err != nil {
		return res, fmt.Errorf("agentops: dedupe search: %w", err)
	}
	if existing == nil {
		if cached, ok := c.dedupe.get(key); ok {
			existing = &cached
		}
	}

	if existing != nil {
		res.IssueNumber = existing.Number
		res.IssueURL = existing.URL
		if strings.EqualFold(existing.State, "closed") {
			if err := c.cfg.Filer.Reopen(ctx, repo, existing.Number); err != nil {
				return res, fmt.Errorf("agentops: reopen #%d: %w", existing.Number, err)
			}
			res.Action = ActionReopened
		} else {
			res.Action = ActionDeduped
		}
		if err := c.cfg.Filer.Comment(ctx, repo, existing.Number, requestDedupeComment(req, c.cfg.Now)); err != nil {
			return res, fmt.Errorf("agentops: comment #%d: %w", existing.Number, err)
		}
		// Re-triage only a reopened item (the prior triage is stale); a still-
		// open one already has triage in flight or done.
		if res.Action == ActionReopened {
			c.maybeTriageRequest(ctx, req, fp, repo, &res)
		}
		c.dedupe.put(key, Issue{Number: existing.Number, URL: existing.URL, State: "open"})
		return res, nil
	}

	spec := IssueSpec{
		Title:  renderRequestTitle(req),
		Body:   renderRequestBody(req, fp, c.cfg.Now),
		Labels: requestLabels(req, c.cfg.Labels),
	}
	issue, err := c.cfg.Filer.Create(ctx, repo, spec)
	if err != nil {
		return res, fmt.Errorf("agentops: create issue: %w", err)
	}
	res.Action = ActionCreated
	res.IssueNumber = issue.Number
	res.IssueURL = issue.URL
	c.dedupe.put(key, *issue)

	c.maybeTriageRequest(ctx, req, fp, repo, &res)
	return res, nil
}

// maybeTriageRequest dispatches the triage/enrich agent when the pipeline is
// enabled. Bugs request a fix PR; features are enrich-only.
func (c *Capturer) maybeTriageRequest(ctx context.Context, req Request, fp, repo string, res *Result) {
	if !c.cfg.EnablePipeline {
		return
	}
	c.fireTrigger(ctx, TriggerSpec{
		Repo:        repo,
		IssueNumber: res.IssueNumber,
		IssueURL:    res.IssueURL,
		Fingerprint: fp,
		Title:       renderRequestTitle(req),
		Kind:        string(req.Kind),
		OpenPR:      req.Kind == KindBug,
		Prompt:      buildEnrichPrompt(req, fp, res.IssueURL),
	}, res)
}

// maybeTrigger fires the fix pipeline for an automated tool error when the
// pipeline is enabled, recording outcome on res.
func (c *Capturer) maybeTrigger(ctx context.Context, ev ErrorEvent, fp, repo string, res *Result) {
	if !c.cfg.EnablePipeline {
		return
	}
	c.fireTrigger(ctx, TriggerSpec{
		Repo:        repo,
		IssueNumber: res.IssueNumber,
		IssueURL:    res.IssueURL,
		Fingerprint: fp,
		Title:       renderTitle(ev),
		Kind:        "error",
		OpenPR:      true,
		Prompt:      buildPrompt(ev, fp, res.IssueURL),
	}, res)
}

// fireTrigger invokes the configured Trigger and records the outcome on res.
// Never returns an error: pipeline failures are non-fatal to a capture.
func (c *Capturer) fireTrigger(ctx context.Context, spec TriggerSpec, res *Result) {
	tr, err := c.cfg.Trigger.Trigger(ctx, spec)
	if err != nil {
		res.PipelineErr = err.Error()
		return
	}
	res.PipelineTriggered = tr.Triggered
	res.PipelineRef = tr.Ref
}
