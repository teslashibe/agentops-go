package agentops

import (
	"context"
	"os"
	"strings"
)

// CommandTrigger launches the fix pipeline by executing an arbitrary command,
// e.g. the containerized agentops-runner or a `cursor-agent` CLI. The trigger
// spec is exported to the child process as environment variables:
//
//	AGENTOPS_REPO, AGENTOPS_ISSUE_NUMBER, AGENTOPS_ISSUE_URL,
//	AGENTOPS_FINGERPRINT, AGENTOPS_TITLE
//
// and the prompt is piped to the command's stdin.
type CommandTrigger struct {
	// Name is the binary to run (e.g. "agentops-runner", "cursor-agent").
	Name string
	// Args are static arguments prepended to the invocation.
	Args []string
	// Background runs the command detached (fire-and-forget) when true.
	// When false, Trigger blocks until the command exits.
	Background bool
	run        execRunner
}

func (t *CommandTrigger) runner() execRunner {
	if t.run != nil {
		return t.run
	}
	return func(ctx context.Context, name string, args []string, stdin string) ([]byte, error) {
		// Reuse the default runner but inject spec env via the process env.
		return defaultExecRunner(ctx, name, args, stdin)
	}
}

func (t *CommandTrigger) Trigger(ctx context.Context, spec TriggerSpec) (TriggerResult, error) {
	env := map[string]string{
		"AGENTOPS_REPO":         spec.Repo,
		"AGENTOPS_ISSUE_NUMBER": itoa(spec.IssueNumber),
		"AGENTOPS_ISSUE_URL":    spec.IssueURL,
		"AGENTOPS_FINGERPRINT":  spec.Fingerprint,
		"AGENTOPS_TITLE":        spec.Title,
	}
	for k, v := range env {
		_ = os.Setenv(k, v)
	}
	if t.Background {
		// Detach: run in a goroutine and return immediately.
		go func() {
			_, _ = t.runner()(context.WithoutCancel(ctx), t.Name, t.Args, spec.Prompt)
		}()
		return TriggerResult{Triggered: true, Ref: "background:" + t.Name}, nil
	}
	out, err := t.runner()(ctx, t.Name, t.Args, spec.Prompt)
	if err != nil {
		return TriggerResult{}, err
	}
	return TriggerResult{Triggered: true, Ref: strings.TrimSpace(lastNonEmptyLine(string(out)))}, nil
}
