package agentops

import (
	"context"
	"strings"
	"testing"
)

func bugRequest() Request {
	return Request{
		Kind:     KindBug,
		Body:     "themls search returns empty results for valid MLS numbers",
		Reporter: "dev@local",
	}
}

func featureRequest() Request {
	return Request{
		Kind:     KindFeature,
		Title:    "Export saved searches to CSV",
		Body:     "I want to export my saved MLS searches to CSV so I can share them.",
		Reporter: "agent@smore",
	}
}

func TestCaptureRequestCreatesSeedTicket(t *testing.T) {
	f := newFakeFiler()
	c, _ := New(Config{Repo: "o/r", Filer: f, Now: fixedNow()})

	res, err := c.CaptureRequest(context.Background(), bugRequest())
	if err != nil {
		t.Fatalf("capture: %v", err)
	}
	if res.Action != ActionCreated || res.IssueNumber == 0 {
		t.Fatalf("unexpected result: %+v", res)
	}
	spec := f.created[0]
	if !strings.HasPrefix(spec.Title, "[bug]") {
		t.Errorf("title not bug-prefixed: %q", spec.Title)
	}
	if !hasLabel(spec.Labels, "bug") || !hasLabel(spec.Labels, "needs-triage") {
		t.Errorf("labels = %v", spec.Labels)
	}
	if !strings.Contains(spec.Body, "themls search returns empty") {
		t.Errorf("body missing request text")
	}
}

func TestCaptureRequestDedupes(t *testing.T) {
	f := newFakeFiler()
	c, _ := New(Config{Repo: "o/r", Filer: f, Now: fixedNow()})

	first, _ := c.CaptureRequest(context.Background(), featureRequest())
	second, err := c.CaptureRequest(context.Background(), featureRequest())
	if err != nil {
		t.Fatal(err)
	}
	if second.Action != ActionDeduped || second.IssueNumber != first.IssueNumber {
		t.Fatalf("expected dedupe onto #%d, got %+v", first.IssueNumber, second)
	}
	if len(f.created) != 1 {
		t.Fatalf("created %d issues, want 1", len(f.created))
	}
}

func TestCaptureRequestTriageBugOpensPR(t *testing.T) {
	f := newFakeFiler()
	tr := &recordingTrigger{ref: "agent-1"}
	c, _ := New(Config{Repo: "o/r", Filer: f, Trigger: tr, Now: fixedNow(), EnablePipeline: true})

	if _, err := c.CaptureRequest(context.Background(), bugRequest()); err != nil {
		t.Fatal(err)
	}
	if len(tr.calls) != 1 {
		t.Fatalf("expected 1 triage call, got %d", len(tr.calls))
	}
	spec := tr.calls[0]
	if spec.Kind != "bug" || !spec.OpenPR {
		t.Errorf("bug triage should open PR: %+v", spec)
	}
	if !strings.Contains(spec.Prompt, "investigate") && !strings.Contains(strings.ToLower(spec.Prompt), "investigate") {
		t.Errorf("prompt missing investigate instruction")
	}
}

func TestCaptureRequestTriageFeatureNoPR(t *testing.T) {
	f := newFakeFiler()
	tr := &recordingTrigger{}
	c, _ := New(Config{Repo: "o/r", Filer: f, Trigger: tr, Now: fixedNow(), EnablePipeline: true})

	if _, err := c.CaptureRequest(context.Background(), featureRequest()); err != nil {
		t.Fatal(err)
	}
	if len(tr.calls) != 1 || tr.calls[0].OpenPR {
		t.Fatalf("feature triage must not open PR: %+v", tr.calls)
	}
	if !strings.Contains(strings.ToLower(tr.calls[0].Prompt), "do not open a pull request") {
		t.Errorf("feature prompt should forbid PR:\n%s", tr.calls[0].Prompt)
	}
}

func TestCaptureRequestValidation(t *testing.T) {
	c, _ := New(Config{Repo: "o/r", Filer: newFakeFiler()})
	if _, err := c.CaptureRequest(context.Background(), Request{Kind: "nonsense", Body: "x"}); err == nil {
		t.Error("expected error for bad kind")
	}
	if _, err := c.CaptureRequest(context.Background(), Request{Kind: KindBug, Body: ""}); err == nil {
		t.Error("expected error for empty body")
	}
}

func TestRequestFingerprintStable(t *testing.T) {
	a := Request{Kind: KindBug, Body: `search failed for MLS 12345 after 3s`}
	b := Request{Kind: KindBug, Body: `search failed for MLS 99999 after 9s`}
	if a.fingerprint() != b.fingerprint() {
		t.Errorf("same-shape requests should share a fingerprint")
	}
	feat := Request{Kind: KindFeature, Body: `search failed for MLS 12345 after 3s`}
	if a.fingerprint() == feat.fingerprint() {
		t.Errorf("kind should distinguish fingerprints")
	}
}
