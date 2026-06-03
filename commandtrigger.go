package agentops

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"strings"
)

// cmdRunner runs a command with stdin and extra environment variables applied
// to the *child* process only. Injected for testability.
type cmdRunner func(ctx context.Context, name string, args []string, stdin string, env map[string]string) ([]byte, error)

func defaultCmdRunner(ctx context.Context, name string, args []string, stdin string, env map[string]string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, name, args...)
	if stdin != "" {
		cmd.Stdin = strings.NewReader(stdin)
	}
	// Extend the parent environment for the child only; never mutate the
	// parent process env (that would be racy and leak across goroutines).
	if len(env) > 0 {
		childEnv := os.Environ()
		for k, v := range env {
			childEnv = append(childEnv, k+"="+v)
		}
		cmd.Env = childEnv
	}
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(stderr.String())
		if msg == "" {
			msg = strings.TrimSpace(stdout.String())
		}
		return nil, fmt.Errorf("%s %s: %w: %s", name, strings.Join(args, " "), err, msg)
	}
	return stdout.Bytes(), nil
}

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
	run        cmdRunner
}

func (t *CommandTrigger) runner() cmdRunner {
	if t.run != nil {
		return t.run
	}
	return defaultCmdRunner
}

func (t *CommandTrigger) Trigger(ctx context.Context, spec TriggerSpec) (TriggerResult, error) {
	if strings.TrimSpace(t.Name) == "" {
		return TriggerResult{}, fmt.Errorf("agentops: CommandTrigger requires Name")
	}
	openPR := "false"
	if spec.OpenPR {
		openPR = "true"
	}
	env := map[string]string{
		"AGENTOPS_REPO":         spec.Repo,
		"AGENTOPS_ISSUE_NUMBER": itoa(spec.IssueNumber),
		"AGENTOPS_ISSUE_URL":    spec.IssueURL,
		"AGENTOPS_FINGERPRINT":  spec.Fingerprint,
		"AGENTOPS_TITLE":        spec.Title,
		"AGENTOPS_KIND":         spec.Kind,
		"AGENTOPS_OPEN_PR":      openPR,
	}
	if t.Background {
		// Detach: run with a non-cancelable context so the parent request's
		// cancellation doesn't kill an in-flight fix run.
		go func() {
			_, _ = t.runner()(context.WithoutCancel(ctx), t.Name, t.Args, spec.Prompt, env)
		}()
		return TriggerResult{Triggered: true, Ref: "background:" + t.Name}, nil
	}
	out, err := t.runner()(ctx, t.Name, t.Args, spec.Prompt, env)
	if err != nil {
		return TriggerResult{}, err
	}
	return TriggerResult{Triggered: true, Ref: strings.TrimSpace(lastNonEmptyLine(string(out)))}, nil
}
