package agentops

import (
	"context"
	"encoding/json"
	"strings"
	"sync"
	"testing"
	"time"
)

func fixedNow() func() time.Time {
	t := time.Date(2026, 6, 3, 15, 4, 5, 0, time.UTC)
	return func() time.Time { return t }
}

// fakeFiler is an in-memory Filer for tests.
type fakeFiler struct {
	mu       sync.Mutex
	byFP     map[string]*Issue
	bodies   map[int]string
	comments map[int][]string
	nextNum  int
	created  []IssueSpec
	reopened []int
}

func newFakeFiler() *fakeFiler {
	return &fakeFiler{
		byFP:     map[string]*Issue{},
		bodies:   map[int]string{},
		comments: map[int][]string{},
		nextNum:  100,
	}
}

func (f *fakeFiler) Find(_ context.Context, _, fp string) (*Issue, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if iss, ok := f.byFP[fp]; ok {
		cp := *iss
		return &cp, nil
	}
	return nil, nil
}

func (f *fakeFiler) Create(_ context.Context, _ string, spec IssueSpec) (*Issue, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.nextNum++
	iss := &Issue{Number: f.nextNum, URL: "https://github.com/o/r/issues/" + itoa(f.nextNum), State: "open", Title: spec.Title}
	f.created = append(f.created, spec)
	f.bodies[iss.Number] = spec.Body
	// Index by the fingerprint embedded in the body marker.
	if fp := extractFingerprint(spec.Body); fp != "" {
		f.byFP[fp] = iss
	}
	return iss, nil
}

func (f *fakeFiler) Comment(_ context.Context, _ string, n int, body string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.comments[n] = append(f.comments[n], body)
	return nil
}

func (f *fakeFiler) Reopen(_ context.Context, _ string, n int) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.reopened = append(f.reopened, n)
	for _, iss := range f.byFP {
		if iss.Number == n {
			iss.State = "open"
		}
	}
	return nil
}

func extractFingerprint(body string) string {
	i := strings.Index(body, fingerprintMarker)
	if i < 0 {
		return ""
	}
	rest := body[i+len(fingerprintMarker):]
	if j := strings.IndexAny(rest, " \n-->"); j >= 0 {
		return strings.TrimSpace(rest[:j])
	}
	return strings.TrimSpace(rest)
}

type recordingTrigger struct {
	calls []TriggerSpec
	ref   string
}

func (r *recordingTrigger) Trigger(_ context.Context, spec TriggerSpec) (TriggerResult, error) {
	r.calls = append(r.calls, spec)
	return TriggerResult{Triggered: true, Ref: r.ref}, nil
}

func sampleEvent() ErrorEvent {
	return ErrorEvent{
		Tool:     "themls_get_json",
		Platform: "themls",
		Code:     "internal_error",
		Message:  "themls: not found",
		Input:    json.RawMessage(`{"path":"/listings/123","token":"sekret"}`),
	}
}

func TestCaptureCreatesIssue(t *testing.T) {
	f := newFakeFiler()
	c, _ := New(Config{Repo: "o/r", Filer: f, Now: fixedNow()})

	res, err := c.Capture(context.Background(), sampleEvent())
	if err != nil {
		t.Fatalf("capture: %v", err)
	}
	if res.Action != ActionCreated {
		t.Fatalf("action = %q, want created", res.Action)
	}
	if res.IssueNumber == 0 || res.Fingerprint == "" {
		t.Fatalf("missing issue number/fingerprint: %+v", res)
	}
	if len(f.created) != 1 {
		t.Fatalf("created %d issues, want 1", len(f.created))
	}
	spec := f.created[0]
	if !strings.Contains(spec.Body, "themls: not found") {
		t.Errorf("body missing observed error")
	}
	if strings.Contains(spec.Body, "sekret") {
		t.Errorf("body leaked sensitive token:\n%s", spec.Body)
	}
	if !hasLabel(spec.Labels, "platform:themls") || !hasLabel(spec.Labels, "auto-filed") {
		t.Errorf("labels = %v", spec.Labels)
	}
}

func TestCaptureDedupesRecurring(t *testing.T) {
	f := newFakeFiler()
	c, _ := New(Config{Repo: "o/r", Filer: f, Now: fixedNow()})

	first, _ := c.Capture(context.Background(), sampleEvent())
	second, err := c.Capture(context.Background(), sampleEvent())
	if err != nil {
		t.Fatalf("capture 2: %v", err)
	}
	if second.Action != ActionDeduped {
		t.Fatalf("action = %q, want deduped", second.Action)
	}
	if second.IssueNumber != first.IssueNumber {
		t.Fatalf("deduped onto wrong issue: %d vs %d", second.IssueNumber, first.IssueNumber)
	}
	if len(f.created) != 1 {
		t.Fatalf("created %d issues, want 1 (no duplicate)", len(f.created))
	}
	if got := len(f.comments[first.IssueNumber]); got != 1 {
		t.Fatalf("recurrence comments = %d, want 1", got)
	}
}

func TestCaptureReopensClosed(t *testing.T) {
	f := newFakeFiler()
	c, _ := New(Config{Repo: "o/r", Filer: f, Now: fixedNow()})

	first, _ := c.Capture(context.Background(), sampleEvent())
	// Simulate the issue being closed (fixed).
	f.byFP[first.Fingerprint].State = "closed"

	res, err := c.Capture(context.Background(), sampleEvent())
	if err != nil {
		t.Fatalf("capture: %v", err)
	}
	if res.Action != ActionReopened {
		t.Fatalf("action = %q, want reopened", res.Action)
	}
	if len(f.reopened) != 1 || f.reopened[0] != first.IssueNumber {
		t.Fatalf("reopened = %v, want [%d]", f.reopened, first.IssueNumber)
	}
}

func TestCapturePipelineGate(t *testing.T) {
	f := newFakeFiler()
	tr := &recordingTrigger{ref: "agent-xyz"}

	// Disabled: no trigger.
	c1, _ := New(Config{Repo: "o/r", Filer: f, Trigger: tr, Now: fixedNow(), EnablePipeline: false})
	if _, err := c1.Capture(context.Background(), sampleEvent()); err != nil {
		t.Fatal(err)
	}
	if len(tr.calls) != 0 {
		t.Fatalf("trigger fired while disabled")
	}

	// Enabled: triggers on a newly created issue.
	f2 := newFakeFiler()
	tr2 := &recordingTrigger{ref: "agent-xyz"}
	c2, _ := New(Config{Repo: "o/r", Filer: f2, Trigger: tr2, Now: fixedNow(), EnablePipeline: true})
	res, err := c2.Capture(context.Background(), sampleEvent())
	if err != nil {
		t.Fatal(err)
	}
	if !res.PipelineTriggered || res.PipelineRef != "agent-xyz" {
		t.Fatalf("pipeline not triggered: %+v", res)
	}
	if len(tr2.calls) != 1 || tr2.calls[0].IssueNumber != res.IssueNumber {
		t.Fatalf("trigger spec wrong: %+v", tr2.calls)
	}
	if !strings.Contains(tr2.calls[0].Prompt, "themls: not found") {
		t.Errorf("prompt missing error context")
	}
}

func TestCaptureConcurrentSameErrorFilesOnce(t *testing.T) {
	f := newFakeFiler()
	c, _ := New(Config{Repo: "o/r", Filer: f, Now: fixedNow()})

	const n = 12
	var wg sync.WaitGroup
	wg.Add(n)
	for i := 0; i < n; i++ {
		go func() {
			defer wg.Done()
			if _, err := c.Capture(context.Background(), sampleEvent()); err != nil {
				t.Errorf("capture: %v", err)
			}
		}()
	}
	wg.Wait()

	if len(f.created) != 1 {
		t.Fatalf("created %d issues under concurrency, want exactly 1", len(f.created))
	}
}

func TestCaptureNoRepo(t *testing.T) {
	c, _ := New(Config{Filer: newFakeFiler()})
	if _, err := c.Capture(context.Background(), sampleEvent()); err == nil {
		t.Fatal("expected error when no repo configured")
	}
}

func hasLabel(labels []string, want string) bool {
	for _, l := range labels {
		if l == want {
			return true
		}
	}
	return false
}
