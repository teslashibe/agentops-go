package agentops

import (
	"fmt"
	"sort"
	"strings"
	"time"
)

// maxTitleLen caps the issue title length so a verbose error message doesn't
// blow out the GitHub UI.
const maxTitleLen = 120

// renderTitle builds a concise, deterministic issue title.
func renderTitle(ev ErrorEvent) string {
	tool := firstNonEmpty(ev.Tool, ev.Platform, "tool")
	msg := scrubText(firstLine(ev.Message))
	title := fmt.Sprintf("[auto] %s: %s", tool, msg)
	if len(title) > maxTitleLen {
		title = title[:maxTitleLen-1] + "…"
	}
	return title
}

// renderBody builds the bug-report markdown body from the template. The
// fingerprint marker is embedded as an HTML comment so it is invisible in the
// rendered issue but searchable for dedupe.
func renderBody(ev ErrorEvent, fp string, now func() time.Time, redactBytes int) string {
	var b strings.Builder

	b.WriteString("<!-- " + fingerprintMarker + fp + " -->\n")
	b.WriteString("> Auto-filed by [agentops-go](https://github.com/teslashibe/agentops-go) from a live tool error.\n\n")

	b.WriteString("## Summary\n")
	fmt.Fprintf(&b, "Tool `%s` on platform `%s` failed with code `%s`.\n\n",
		firstNonEmpty(ev.Tool, "?"), firstNonEmpty(ev.Platform, "?"), firstNonEmpty(ev.Code, "?"))

	b.WriteString("## Observed error\n")
	b.WriteString("```\n")
	b.WriteString(scrubText(strings.TrimSpace(ev.Message)))
	b.WriteString("\n```\n\n")

	b.WriteString("## Steps to reproduce\n")
	fmt.Fprintf(&b, "1. Invoke `%s` (platform `%s`) with the input below.\n", firstNonEmpty(ev.Tool, "the tool"), firstNonEmpty(ev.Platform, "?"))
	b.WriteString("2. Observe the error above.\n\n")

	if input := redactInput(ev.Input, redactBytes); input != "" {
		b.WriteString("## Tool input (redacted)\n")
		b.WriteString("```json\n")
		b.WriteString(input)
		b.WriteString("\n```\n\n")
	}

	b.WriteString("## Environment\n")
	env := map[string]string{}
	for k, v := range ev.Env {
		env[k] = v
	}
	if ev.SessionID != "" {
		env["session_id"] = ev.SessionID
	}
	env["occurred_at"] = ev.occurredAt(now).UTC().Format(time.RFC3339)
	keys := make([]string, 0, len(env))
	for k := range env {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		fmt.Fprintf(&b, "- **%s**: %s\n", k, env[k])
	}
	b.WriteString("\n")

	if strings.TrimSpace(ev.Stack) != "" {
		b.WriteString("## Stack / diagnostics\n")
		b.WriteString("<details><summary>trace</summary>\n\n```\n")
		b.WriteString(scrubText(strings.TrimSpace(ev.Stack)))
		b.WriteString("\n```\n\n</details>\n\n")
	}

	fmt.Fprintf(&b, "<sub>fingerprint: `%s`</sub>\n", fp)
	return b.String()
}

// dedupeComment is posted when a recurring error matches an existing ticket.
func dedupeComment(ev ErrorEvent, count int, now func() time.Time) string {
	var b strings.Builder
	b.WriteString("🔁 **Recurred** — this error surfaced again ")
	fmt.Fprintf(&b, "at %s.\n\n", ev.occurredAt(now).UTC().Format(time.RFC3339))
	if ev.SessionID != "" {
		fmt.Fprintf(&b, "- session: `%s`\n", ev.SessionID)
	}
	fmt.Fprintf(&b, "- message: `%s`\n", scrubText(firstLine(ev.Message)))
	return b.String()
}

// labelsFor assembles the final label set: defaults + platform + caller extras,
// de-duplicated and stably ordered.
func labelsFor(ev ErrorEvent, defaults []string) []string {
	seen := map[string]bool{}
	var out []string
	add := func(l string) {
		l = strings.TrimSpace(l)
		if l == "" || seen[l] {
			return
		}
		seen[l] = true
		out = append(out, l)
	}
	for _, l := range defaults {
		add(l)
	}
	if ev.Platform != "" {
		add("platform:" + strings.ToLower(strings.TrimSpace(ev.Platform)))
	}
	for _, l := range ev.Labels {
		add(l)
	}
	return out
}

func firstLine(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		return strings.TrimSpace(s[:i])
	}
	return s
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	return ""
}
