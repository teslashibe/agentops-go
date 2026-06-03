// Package agentops turns a structured agent/tool error into a filed GitHub
// ticket and (optionally) tees up a fix PR via a coding agent.
//
// The single entrypoint is Capture, which:
//
//  1. Derives a stable fingerprint for the error (or uses an override).
//  2. Dedupes against existing issues so a recurring error re-opens /
//     comments on the original ticket instead of spamming duplicates.
//  3. Files a bug issue from a template (title, repro, observed error,
//     environment, labels "auto-filed" + the platform).
//  4. Optionally triggers a fix pipeline (a Cursor Cloud agent, a local
//     containerized executor, or any custom Trigger) that branches and
//     opens a PR against an up-to-date pull of the target repo.
//
// The library is importable across services. GitHub filing defaults to the
// `gh` CLI (GHFiler) and the pipeline defaults to a no-op (NoopTrigger); both
// are interfaces so callers can swap in their own backends.
//
// Usage:
//
//	cap, err := agentops.New(agentops.Config{Repo: "teslashibe/smore"})
//	if err != nil { /* misconfigured */ }
//	res, err := cap.Capture(ctx, agentops.ErrorEvent{
//	    Tool:     "themls_get_json",
//	    Platform: "themls",
//	    Code:     "internal_error",
//	    Message:  "themls: not found",
//	})
//
// All operations are best-effort from the caller's perspective: Capture
// returns an error only when it cannot file at all. A failed pipeline trigger
// never fails the capture — it is reported via Result.PipelineErr.
package agentops
