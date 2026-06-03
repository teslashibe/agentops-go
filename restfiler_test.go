package agentops

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
)

// roundTrip lets a test stub the HTTP layer.
type roundTrip func(req *http.Request) (*http.Response, error)

func (r roundTrip) Do(req *http.Request) (*http.Response, error) { return r(req) }

func jsonResp(status int, v any) *http.Response {
	b, _ := json.Marshal(v)
	return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(string(b))), Header: http.Header{}}
}

func TestRESTFilerFindConfirmsMarker(t *testing.T) {
	marker := fingerprintMarker + "abc123"
	f := &RESTFiler{Token: "t", HTTPClient: roundTrip(func(req *http.Request) (*http.Response, error) {
		if req.Header.Get("Authorization") != "Bearer t" {
			t.Errorf("missing auth header")
		}
		return jsonResp(200, map[string]any{"items": []map[string]any{
			{"number": 3, "html_url": "u3", "state": "open", "title": "x", "body": "no marker"},
			{"number": 7, "html_url": "u7", "state": "OPEN", "title": "y", "body": "head\n" + marker + "\ntail"},
		}}), nil
	})}
	iss, err := f.Find(context.Background(), "o/r", "abc123")
	if err != nil {
		t.Fatal(err)
	}
	if iss == nil || iss.Number != 7 || iss.State != "open" {
		t.Fatalf("expected issue 7, got %+v", iss)
	}
}

func TestRESTFilerFindSkipsPullRequests(t *testing.T) {
	marker := fingerprintMarker + "abc123"
	f := &RESTFiler{Token: "t", HTTPClient: roundTrip(func(_ *http.Request) (*http.Response, error) {
		return jsonResp(200, map[string]any{"items": []map[string]any{
			{"number": 1, "html_url": "pr", "state": "open", "title": "pr", "body": marker, "pull_request": map[string]any{"url": "x"}},
		}}), nil
	})}
	iss, err := f.Find(context.Background(), "o/r", "abc123")
	if err != nil {
		t.Fatal(err)
	}
	if iss != nil {
		t.Fatalf("should skip PRs, got %+v", iss)
	}
}

func TestRESTFilerCreate(t *testing.T) {
	var createdBody map[string]any
	f := &RESTFiler{Token: "t", HTTPClient: roundTrip(func(req *http.Request) (*http.Response, error) {
		switch {
		case strings.Contains(req.URL.Path, "/labels"):
			return jsonResp(201, map[string]any{}), nil
		case strings.HasSuffix(req.URL.Path, "/issues") && req.Method == http.MethodPost:
			b, _ := io.ReadAll(req.Body)
			_ = json.Unmarshal(b, &createdBody)
			return jsonResp(201, map[string]any{"number": 42, "html_url": "https://github.com/o/r/issues/42", "state": "open", "title": "t"}), nil
		}
		return jsonResp(500, map[string]any{}), nil
	})}
	iss, err := f.Create(context.Background(), "o/r", IssueSpec{Title: "t", Body: "b", Labels: []string{"auto-filed"}})
	if err != nil {
		t.Fatal(err)
	}
	if iss.Number != 42 {
		t.Fatalf("number=%d", iss.Number)
	}
	if createdBody["title"] != "t" {
		t.Errorf("title not sent: %+v", createdBody)
	}
}

func TestRESTFilerErrorStatus(t *testing.T) {
	f := &RESTFiler{Token: "t", HTTPClient: roundTrip(func(_ *http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: 403, Body: io.NopCloser(strings.NewReader(`{"message":"forbidden"}`)), Header: http.Header{}}, nil
	})}
	_, err := f.Find(context.Background(), "o/r", "x")
	if err == nil || !strings.Contains(err.Error(), "403") {
		t.Fatalf("expected 403 error, got %v", err)
	}
}

func TestSplitRepo(t *testing.T) {
	if _, _, err := splitRepo("bad"); err == nil {
		t.Error("expected error for missing slash")
	}
	o, n, err := splitRepo("teslashibe/smore.git")
	if err != nil || o != "teslashibe" || n != "smore" {
		t.Fatalf("got %q/%q err=%v", o, n, err)
	}
}
