// Command agentops-runner is the containerized fix executor for the
// agentops-go pipeline. Given a target repo and a tracking issue, it:
//
//  1. Pulls a fresh checkout of the repo at the base ref.
//  2. Creates a fix branch.
//  3. Runs a coding-agent CLI (via codegen-go; Claude Code by default) with a
//     prompt describing the bug, letting it edit files in the checkout.
//  4. Commits, pushes the branch, and opens a PR that closes the issue.
//
// It is the self-hosted counterpart to agentops.CursorCloudTrigger: wire it as
// the binary behind agentops.CommandTrigger, or run it directly inside a
// container reacting to a filed ticket.
//
// Inputs (flags override env):
//
//	--repo / AGENTOPS_REPO              owner/name (required)
//	--issue / AGENTOPS_ISSUE_NUMBER     tracking issue number (optional)
//	--base                             base ref to branch from (default main)
//	--branch                           fix branch name (default agentops/fix-<issue>)
//	--workdir                          checkout dir (default a temp dir)
//	--prompt-file                      file with the agent prompt ("-" = stdin)
//	--dry-run                          do everything except push/PR
//
// Auth: needs `git`, `gh` (authenticated), and the coding-agent CLI on PATH.
package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	codegen "github.com/teslashibe/codegen-go"
)

type options struct {
	repo       string
	issue      string
	base       string
	branch     string
	workdir    string
	promptFile string
	dryRun     bool
	depth      int
	gitName    string
	gitEmail   string
}

func main() {
	opts := parseFlags()
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	if err := run(ctx, opts); err != nil {
		fmt.Fprintf(os.Stderr, "agentops-runner: %v\n", err)
		os.Exit(1)
	}
}

func parseFlags() options {
	var o options
	flag.StringVar(&o.repo, "repo", os.Getenv("AGENTOPS_REPO"), "target repo owner/name")
	flag.StringVar(&o.issue, "issue", os.Getenv("AGENTOPS_ISSUE_NUMBER"), "tracking issue number")
	flag.StringVar(&o.base, "base", envOr("AGENTOPS_BASE_REF", "main"), "base ref to branch from")
	flag.StringVar(&o.branch, "branch", os.Getenv("AGENTOPS_BRANCH"), "fix branch name")
	flag.StringVar(&o.workdir, "workdir", os.Getenv("AGENTOPS_WORKDIR"), "checkout directory")
	flag.StringVar(&o.promptFile, "prompt-file", "-", "prompt file ('-' reads stdin)")
	flag.BoolVar(&o.dryRun, "dry-run", os.Getenv("AGENTOPS_DRY_RUN") == "true", "skip push and PR")
	flag.IntVar(&o.depth, "depth", envInt("AGENTOPS_CLONE_DEPTH", 0), "git clone depth (0 = full history)")
	flag.StringVar(&o.gitName, "git-name", envOr("AGENTOPS_GIT_NAME", "agentops-runner"), "git committer name")
	flag.StringVar(&o.gitEmail, "git-email", envOr("AGENTOPS_GIT_EMAIL", "agentops-runner@users.noreply.github.com"), "git committer email")
	flag.Parse()
	return o
}

func run(ctx context.Context, o options) error {
	if strings.TrimSpace(o.repo) == "" {
		return fmt.Errorf("--repo (or AGENTOPS_REPO) is required")
	}
	prompt, err := readPrompt(o.promptFile)
	if err != nil {
		return err
	}
	if strings.TrimSpace(prompt) == "" {
		return fmt.Errorf("empty prompt")
	}
	if o.branch == "" {
		suffix := o.issue
		if suffix == "" {
			suffix = time.Now().UTC().Format("20060102-150405")
		}
		o.branch = "agentops/fix-" + suffix
	}
	if o.workdir == "" {
		dir, err := os.MkdirTemp("", "agentops-*")
		if err != nil {
			return fmt.Errorf("tempdir: %w", err)
		}
		o.workdir = filepath.Join(dir, repoName(o.repo))
	}

	cloneURL := "https://github.com/" + strings.TrimSuffix(o.repo, ".git") + ".git"
	if err := freshCheckout(ctx, cloneURL, o.base, o.workdir, o.depth); err != nil {
		return err
	}
	if err := git(ctx, o.workdir, "checkout", "-b", o.branch); err != nil {
		return fmt.Errorf("create branch: %w", err)
	}

	agent, err := loadAgent()
	if err != nil {
		return fmt.Errorf("codegen: %w", err)
	}
	fmt.Fprintf(os.Stderr, "agentops-runner: running %s in %s\n", agent.Name(), o.workdir)
	res, err := agent.Run(ctx, prompt, o.workdir)
	if err != nil {
		return fmt.Errorf("agent run (exit %d): %w\n%s", res.ExitCode, err, tail(res.Output, 4000))
	}

	changed, err := hasChanges(ctx, o.workdir)
	if err != nil {
		return err
	}
	if !changed {
		return fmt.Errorf("agent produced no changes; not opening a PR")
	}

	title := fmt.Sprintf("fix: %s", o.branch)
	if err := git(ctx, o.workdir, "add", "-A"); err != nil {
		return err
	}
	// Configure committer identity inline so the commit succeeds in a clean
	// container with no global git config.
	if err := git(ctx, o.workdir,
		"-c", "user.name="+o.gitName,
		"-c", "user.email="+o.gitEmail,
		"commit", "-m", commitMessage(o.issue)); err != nil {
		return fmt.Errorf("commit: %w", err)
	}
	if o.dryRun {
		fmt.Fprintln(os.Stderr, "agentops-runner: dry-run, skipping push/PR")
		fmt.Println(o.branch)
		return nil
	}
	if err := git(ctx, o.workdir, "push", "-u", "origin", o.branch); err != nil {
		return fmt.Errorf("push: %w", err)
	}
	prURL, err := openPR(ctx, o.workdir, o.repo, o.base, o.branch, title, prBody(o.issue))
	if err != nil {
		return fmt.Errorf("open PR: %w", err)
	}
	fmt.Println(prURL)
	return nil
}

func freshCheckout(ctx context.Context, cloneURL, base, dir string, depth int) error {
	if _, err := os.Stat(filepath.Join(dir, ".git")); err == nil {
		// Existing checkout — fetch + hard reset to the latest base ref.
		if err := git(ctx, dir, "fetch", "origin", base); err != nil {
			return fmt.Errorf("fetch: %w", err)
		}
		if err := git(ctx, dir, "checkout", base); err != nil {
			return err
		}
		return git(ctx, dir, "reset", "--hard", "origin/"+base)
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	args := []string{"clone", "--branch", base}
	if depth > 0 {
		// Shallow clone is faster but can starve a fix that needs history;
		// default (depth 0) clones full history for correctness.
		args = append(args, "--depth", itoa(depth))
	}
	args = append(args, cloneURL, dir)
	return git(ctx, "", args...)
}

func envInt(key string, def int) int {
	raw := strings.TrimSpace(os.Getenv(key))
	if raw == "" {
		return def
	}
	if n, err := strconv.Atoi(raw); err == nil {
		return n
	}
	return def
}

func itoa(n int) string { return strconv.Itoa(n) }

func hasChanges(ctx context.Context, dir string) (bool, error) {
	out, err := output(ctx, dir, "git", "status", "--porcelain")
	if err != nil {
		return false, err
	}
	return strings.TrimSpace(out) != "", nil
}

func openPR(ctx context.Context, dir, repo, base, branch, title, body string) (string, error) {
	out, err := output(ctx, dir, "gh", "pr", "create",
		"-R", repo, "--base", base, "--head", branch,
		"--title", title, "--body", body)
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(lastLine(out)), nil
}

func commitMessage(issue string) string {
	if issue != "" {
		return fmt.Sprintf("fix: automated fix for #%s\n\nFiled and fixed via agentops-go.", issue)
	}
	return "fix: automated fix via agentops-go"
}

func prBody(issue string) string {
	if issue != "" {
		return fmt.Sprintf("Automated fix produced by agentops-runner.\n\nCloses #%s\n", issue)
	}
	return "Automated fix produced by agentops-runner.\n"
}

// loadAgent constructs a codegen-go agent from CODEGEN_* env vars. Defaults to
// the Claude Code CLI; set CODEGEN_AGENT=generic + CODEGEN_COMMAND for any
// other "prompt-on-stdin, edit-files-in-cwd" CLI.
func loadAgent() (codegen.Agent, error) {
	typ := envOr("CODEGEN_AGENT", "claude-code")
	cfg := codegen.Config{
		Type:    typ,
		Model:   strings.TrimSpace(os.Getenv("CODEGEN_MODEL")),
		Command: strings.TrimSpace(os.Getenv("CODEGEN_COMMAND")),
	}
	if d, err := time.ParseDuration(strings.TrimSpace(os.Getenv("CODEGEN_TIMEOUT"))); err == nil {
		cfg.Timeout = d
	}
	if typ == "generic" && cfg.Command == "" {
		return nil, fmt.Errorf("CODEGEN_AGENT=generic requires CODEGEN_COMMAND")
	}
	return codegen.NewAgent(cfg)
}

// --- small process helpers ---

func git(ctx context.Context, dir string, args ...string) error {
	_, err := output(ctx, dir, "git", args...)
	return err
}

func output(ctx context.Context, dir, name string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, name, args...)
	if dir != "" {
		cmd.Dir = dir
	}
	out, err := cmd.CombinedOutput()
	if err != nil {
		return string(out), fmt.Errorf("%s %s: %w: %s", name, strings.Join(args, " "), err, strings.TrimSpace(string(out)))
	}
	return string(out), nil
}

func readPrompt(path string) (string, error) {
	if path == "" || path == "-" {
		b, err := io.ReadAll(os.Stdin)
		return string(b), err
	}
	b, err := os.ReadFile(path)
	return string(b), err
}

func repoName(repo string) string {
	if i := strings.LastIndexByte(repo, '/'); i >= 0 {
		return strings.TrimSuffix(repo[i+1:], ".git")
	}
	return strings.TrimSuffix(repo, ".git")
}

func envOr(key, def string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
	}
	return def
}

func lastLine(s string) string {
	lines := strings.Split(strings.TrimSpace(s), "\n")
	return lines[len(lines)-1]
}

func tail(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return "…" + s[len(s)-n:]
}
