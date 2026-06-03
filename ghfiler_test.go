package agentops

import (
	"context"
	"strings"
	"testing"
)

func TestGHFilerFindParsesJSON(t *testing.T) {
	var gotArgs []string
	g := &GHFiler{Bin: "gh", run: func(_ context.Context, _ string, args []string, _ string) ([]byte, error) {
		gotArgs = args
		return []byte(`[{"number":42,"url":"https://github.com/o/r/issues/42","state":"OPEN","title":"x"}]`), nil
	}}
	iss, err := g.Find(context.Background(), "o/r", "deadbeef")
	if err != nil {
		t.Fatal(err)
	}
	if iss == nil || iss.Number != 42 || iss.State != "open" {
		t.Fatalf("bad issue: %+v", iss)
	}
	if !containsArg(gotArgs, fingerprintMarker+"deadbeef") {
		t.Fatalf("search query missing fingerprint marker: %v", gotArgs)
	}
}

func TestGHFilerFindEmpty(t *testing.T) {
	g := &GHFiler{run: func(_ context.Context, _ string, _ []string, _ string) ([]byte, error) {
		return []byte(`[]`), nil
	}}
	iss, err := g.Find(context.Background(), "o/r", "x")
	if err != nil || iss != nil {
		t.Fatalf("want nil issue, got %+v err=%v", iss, err)
	}
}

func TestGHFilerCreateExtractsNumber(t *testing.T) {
	g := &GHFiler{run: func(_ context.Context, _ string, args []string, stdin string) ([]byte, error) {
		// label create calls precede the issue create; only the create
		// returns a URL.
		if containsArg(args, "create") && containsArg(args, "issue") {
			if stdin == "" {
				t.Errorf("expected body on stdin")
			}
			return []byte("https://github.com/o/r/issues/7\n"), nil
		}
		return []byte(""), nil
	}}
	iss, err := g.Create(context.Background(), "o/r", IssueSpec{Title: "t", Body: "b", Labels: []string{"auto-filed"}})
	if err != nil {
		t.Fatal(err)
	}
	if iss.Number != 7 {
		t.Fatalf("number = %d, want 7", iss.Number)
	}
}

func containsArg(args []string, want string) bool {
	for _, a := range args {
		if strings.Contains(a, want) || a == want {
			return true
		}
	}
	return false
}
