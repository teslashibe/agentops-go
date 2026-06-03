# agentops-go

A small, importable Go library that turns a structured agent/tool error into a
filed GitHub ticket and (optionally) tees up a fix PR via a coding agent —
Cursor Cloud or a self-hosted container running the Claude Code CLI.

> Capture → ticket → fix-PR, automated and reusable across services.

```
error event ──► Capture ──► fingerprint + dedupe ──► GitHub issue (templated)
                               │
                               └─(if enabled)─► Trigger ──► fix branch ──► PR
                                                  ├─ CursorCloudTrigger (hosted)
                                                  ├─ CommandTrigger → agentops-runner (container)
                                                  └─ NoopTrigger (default: file only)
```

## Install

```bash
go get github.com/teslashibe/agentops-go
```

## Quickstart

Requires the [`gh` CLI](https://cli.github.com/) on PATH and an authenticated
session (`gh auth login` or `GH_TOKEN`).

```go
cap, _ := agentops.New(agentops.Config{Repo: "teslashibe/smore"})

res, err := cap.Capture(ctx, agentops.ErrorEvent{
    Tool:     "themls_get_json",
    Platform: "themls",
    Code:     "internal_error",
    Message:  "themls: not found",
    Input:    json.RawMessage(`{"path":"/listings/123","token":"sekret"}`), // redacted
})
// res.Action ∈ {created, deduped, reopened}; res.IssueURL points at the ticket.
```

See [`examples/quickstart`](./examples/quickstart).

## User requests → code-aware tickets

Beyond automated tool errors, `CaptureRequest` turns a free-text **bug report**
or **feature request** into a ticket and dispatches a Cursor triage agent to
enrich it with codebase context. Filing is deterministic + deduped; the agent
only enriches the already-filed issue (it never races to create one).

```go
cap.CaptureRequest(ctx, agentops.Request{
    Kind:     agentops.KindBug, // or KindFeature
    Body:     "themls search returns empty for valid MLS numbers",
    Reporter: "dev@local",
})
```

With `EnablePipeline` + a `Trigger` (e.g. `CursorCloudTrigger`):

- **bug** → agent comments affected files, root-cause hypothesis, repro, then
  opens a fix PR that closes the issue.
- **feature** → agent comments affected areas, a design sketch, and acceptance
  criteria (no PR).

`Capture` (structured `ErrorEvent`, templated) and `CaptureRequest` (free-text,
agent-enriched) share the same dedupe + filer.

## The `ErrorEvent` contract

This is the shared schema services emit (and the in-app feedback tools reuse):

```go
type ErrorEvent struct {
    Tool        string          // "themls_get_json"
    Platform    string          // "themls"
    Code        string          // "internal_error"
    Message     string
    Input       json.RawMessage // tool input; sensitive keys auto-redacted
    SessionID   string
    Stack       string
    Labels      []string        // extra labels (defaults + platform added)
    Fingerprint string          // optional override; else derived
    Repo        string          // optional per-event repo override
    Env         map[string]string
    OccurredAt  time.Time
}
```

## Dedupe

Each event gets a stable **fingerprint** (override via `ErrorEvent.Fingerprint`,
else a digest of `platform/tool/code/normalized-message`). The message is
normalized to drop volatile bits (numbers, ids, quoted values) so the same
class of error collapses onto one ticket. The fingerprint is embedded in the
issue body as an HTML comment and used to search for prior occurrences:

- **open** match → comment "recurred" (no duplicate issue).
- **closed** match → reopen + comment, and re-trigger the fix pipeline.
- **no** match → file a new issue from the template.

## Pipelines (fix PR)

The fix pipeline is gated by `Config.EnablePipeline` (off by default — file
only). Pick a `Trigger`:

### Cursor Cloud (hosted)

```go
agentops.New(agentops.Config{
    Repo:           "teslashibe/smore",
    EnablePipeline: true,
    Trigger: &agentops.CursorCloudTrigger{
        APIKey:       os.Getenv("CURSOR_API_KEY"), // Cloud Agents key
        Model:        "composer-2",
        AutoCreatePR: true,
    },
})
```

Calls `POST https://api.cursor.com/v1/agents`, which clones the repo, works the
prompt, and opens a PR. The Cloud Agents endpoint needs an **agent-specific**
API key (Dashboard → API Keys), not a generic key.

### Self-hosted container (`agentops-runner`)

`cmd/agentops-runner` is a containerized executor: it pulls a fresh checkout,
runs a coding-agent CLI (Claude Code by default, via
[`codegen-go`](https://github.com/teslashibe/codegen-go)), commits, pushes, and
opens a PR. Wire it via `CommandTrigger`, or run the container directly:

```bash
docker build -f deploy/Dockerfile -t agentops-runner .
docker run --rm \
  -e AGENTOPS_REPO=teslashibe/smore \
  -e AGENTOPS_ISSUE_NUMBER=57 \
  -e GH_TOKEN=$GH_TOKEN \
  -e ANTHROPIC_API_KEY=$ANTHROPIC_API_KEY \
  agentops-runner < prompt.txt
```

## Filer backends

`Filer` is an interface; two implementations ship:

- **`RESTFiler` (recommended for servers)** — talks to the GitHub REST API with
  a token; no `gh`/`git` binary needed, so it runs in a minimal container:

  ```go
  agentops.New(agentops.Config{
      Repo:  "teslashibe/smore",
      Filer: agentops.NewRESTFiler(os.Getenv("GH_TOKEN")),
  })
  ```

  Token needs Issues read/write on the repo (fine-grained PAT: *Issues* RW;
  classic: `repo`).

- **`GHFiler` (default)** — shells out to the [`gh` CLI](https://cli.github.com/);
  convenient for local/CLI use where `gh` is already authenticated.

`Trigger` (pipeline) is likewise an interface — swap in your own queue or agent.

## Development

```bash
make test    # go test ./...
make lint    # go vet ./...
make build   # go build ./...
make runner  # build the container binary
```

MIT licensed.
