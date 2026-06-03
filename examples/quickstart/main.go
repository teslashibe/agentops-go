// Quickstart: capture a tool error into a GitHub ticket.
//
//	GH_TOKEN must be set (or `gh auth login` done) and the `gh` CLI on PATH.
//
// Run:
//
//	go run ./examples/quickstart -repo teslashibe/smore
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"log"

	agentops "github.com/teslashibe/agentops-go"
)

func main() {
	repo := flag.String("repo", "", "target repo owner/name")
	enablePipeline := flag.Bool("pipeline", false, "also trigger the fix pipeline")
	flag.Parse()
	if *repo == "" {
		log.Fatal("-repo is required")
	}

	cap, err := agentops.New(agentops.Config{
		Repo:           *repo,
		EnablePipeline: *enablePipeline,
		// Trigger defaults to NoopTrigger. To enable Cursor Cloud:
		//   Trigger: &agentops.CursorCloudTrigger{APIKey: os.Getenv("CURSOR_API_KEY"), AutoCreatePR: true},
	})
	if err != nil {
		log.Fatal(err)
	}

	res, err := cap.Capture(context.Background(), agentops.ErrorEvent{
		Tool:      "themls_get_json",
		Platform:  "themls",
		Code:      "internal_error",
		Message:   "themls: not found",
		Input:     json.RawMessage(`{"path":"/listings/734-nowita-pl","token":"REDACT-ME"}`),
		SessionID: "sess_demo",
		Env:       map[string]string{"app_version": "dev", "commit": "abc1234"},
	})
	if err != nil {
		log.Fatalf("capture failed: %v", err)
	}
	fmt.Printf("%s issue #%d: %s (fingerprint %s)\n", res.Action, res.IssueNumber, res.IssueURL, res.Fingerprint)
	if res.PipelineErr != "" {
		fmt.Printf("pipeline error (non-fatal): %s\n", res.PipelineErr)
	}
}
