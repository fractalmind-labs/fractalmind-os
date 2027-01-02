package router

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/fractalmind-labs/fractalmind-os/runtime/fractalbot/pkg/localruntime"
)

// HandoffRecord captures the full cross-runtime continuity packet written to
// <workspace>/memory/handoff/last-switch.{md,json} on failover or hot-switch.
type HandoffRecord struct {
	SwitchedAt           string                       `json:"switched_at"`
	Agent                string                       `json:"agent"`
	Trigger              string                       `json:"trigger"`
	Reason               string                       `json:"reason"`
	FromBackend          string                       `json:"from_backend"`
	FromRuntime          string                       `json:"from_runtime"`
	FromProvider         string                       `json:"from_provider,omitempty"`
	FromSession          string                       `json:"from_session,omitempty"`
	ToBackend            string                       `json:"to_backend"`
	ToRuntime            string                       `json:"to_runtime"`
	ToProvider           string                       `json:"to_provider,omitempty"`
	ToSession            string                       `json:"to_session,omitempty"`
	PreviousCooldownTo   string                       `json:"previous_cooldown_until,omitempty"`
	SessionHistoryPath   string                       `json:"session_history_path,omitempty"`
	MarkdownPath         string                       `json:"markdown_path,omitempty"`
	JSONPath             string                       `json:"json_path,omitempty"`
	PreviousContext      localruntime.ContextSnapshot `json:"previous_context"`
	WorkspaceGitBranch   string                       `json:"workspace_git_branch,omitempty"`
	WorkspaceGitStatus   string                       `json:"workspace_git_status,omitempty"`
	ActiveThread         *ThreadRef                   `json:"active_thread,omitempty"`
	RecentThreadTurns    []LedgerEntry                `json:"recent_thread_turns,omitempty"`
	PendingInboundSource string                       `json:"pending_inbound_source,omitempty"`
	PendingInboundText   string                       `json:"pending_inbound_text,omitempty"`
}

// writeHandoff persists both last-switch.md (readable by CLI and Desktop
// runtimes inside the workspace) and last-switch.json atomically.
func writeHandoff(workspace string, rec *HandoffRecord) (string, string, error) {
	if strings.TrimSpace(workspace) == "" || rec == nil {
		return "", "", nil
	}
	dir := filepath.Join(workspace, "memory", "handoff")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", "", fmt.Errorf("create handoff dir: %w", err)
	}
	mdPath := filepath.Join(dir, "last-switch.md")
	jsonPath := filepath.Join(dir, "last-switch.json")
	rec.MarkdownPath = mdPath
	rec.JSONPath = jsonPath

	md := renderHandoffMarkdown(*rec)
	if err := atomicWriteFile(mdPath, []byte(md), 0o600); err != nil {
		return "", "", fmt.Errorf("write handoff markdown: %w", err)
	}
	encoded, err := json.MarshalIndent(rec, "", "  ")
	if err != nil {
		return mdPath, "", fmt.Errorf("encode handoff json: %w", err)
	}
	if err := atomicWriteFile(jsonPath, append(encoded, '\n'), 0o600); err != nil {
		return mdPath, "", fmt.Errorf("write handoff json: %w", err)
	}
	return mdPath, jsonPath, nil
}

func readHandoffJSON(workspace string) (*HandoffRecord, error) {
	path := filepath.Join(workspace, "memory", "handoff", "last-switch.json")
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var rec HandoffRecord
	if err := json.Unmarshal(raw, &rec); err != nil {
		return nil, err
	}
	return &rec, nil
}

func renderHandoffMarkdown(rec HandoffRecord) string {
	var b strings.Builder
	b.WriteString("# Provider Switch Handoff\n\n")
	fmt.Fprintf(&b, "- switched_at: %s\n", rec.SwitchedAt)
	fmt.Fprintf(&b, "- agent: %s\n", rec.Agent)
	fmt.Fprintf(&b, "- trigger: %s\n", rec.Trigger)
	fmt.Fprintf(&b, "- reason: %s\n", rec.Reason)
	fmt.Fprintf(&b, "- from: %s (runtime=%s", rec.FromBackend, rec.FromRuntime)
	if rec.FromProvider != "" {
		fmt.Fprintf(&b, ", provider=%s", rec.FromProvider)
	}
	if rec.FromSession != "" {
		fmt.Fprintf(&b, ", session=%s", rec.FromSession)
	}
	b.WriteString(")\n")
	fmt.Fprintf(&b, "- to: %s (runtime=%s", rec.ToBackend, rec.ToRuntime)
	if rec.ToProvider != "" {
		fmt.Fprintf(&b, ", provider=%s", rec.ToProvider)
	}
	if rec.ToSession != "" {
		fmt.Fprintf(&b, ", session=%s", rec.ToSession)
	}
	b.WriteString(")\n")
	if rec.PreviousCooldownTo != "" {
		fmt.Fprintf(&b, "- previous_cooldown_until: %s\n", rec.PreviousCooldownTo)
	}
	if rec.PreviousContext.TranscriptPath != "" {
		fmt.Fprintf(&b, "- previous_transcript_path: %s\n", rec.PreviousContext.TranscriptPath)
	}
	if rec.SessionHistoryPath != "" {
		fmt.Fprintf(&b, "- session_history_path: %s\n", rec.SessionHistoryPath)
	}

	b.WriteString("\n## Mandatory Memory Recovery & Side-Effect Safety Protocol\n\n")
	b.WriteString("1. Read workspace state files first (`HEARTBEAT.md`, today's `memory/YYYY-MM-DD.md`, and this handoff file).\n")
	if rec.PreviousContext.TranscriptPath != "" {
		fmt.Fprintf(&b, "2. Inspect the previous provider's recent session read-only (`%s`) and the excerpts below to see what finished before interruption.\n", rec.PreviousContext.TranscriptPath)
	} else {
		b.WriteString("2. Review the thread ledger and excerpts below to see what finished before interruption.\n")
	}
	b.WriteString("3. **DO NOT blindly replay write operations, external channel replies, deployments, or destructive commands.** Read back current actual state first, then resume only unfinished steps and reply in the original thread.\n")

	if rec.WorkspaceGitBranch != "" || rec.WorkspaceGitStatus != "" {
		b.WriteString("\n## Workspace Git Snapshot (Read-Only)\n\n")
		if rec.WorkspaceGitBranch != "" {
			fmt.Fprintf(&b, "- branch: `%s`\n", rec.WorkspaceGitBranch)
		}
		if rec.WorkspaceGitStatus != "" {
			b.WriteString("```text\n")
			b.WriteString(rec.WorkspaceGitStatus)
			if !strings.HasSuffix(rec.WorkspaceGitStatus, "\n") {
				b.WriteString("\n")
			}
			b.WriteString("```\n")
		}
	}

	if len(rec.RecentThreadTurns) > 0 {
		b.WriteString("\n## Gateway Thread Memory Ledger (Recent Turns, Oldest First)\n\n")
		if rec.ActiveThread != nil {
			fmt.Fprintf(&b, "- thread: channel=%s chat_id=%s", rec.ActiveThread.Channel, rec.ActiveThread.ChatID)
			if rec.ActiveThread.ThreadTS != "" {
				fmt.Fprintf(&b, " thread_ts=%s", rec.ActiveThread.ThreadTS)
			}
			b.WriteString("\n\n")
		}
		for _, entry := range rec.RecentThreadTurns {
			who := entry.Role
			if entry.Role == "user" && entry.Username != "" {
				who = "user:" + entry.Username
			} else if entry.Role == "user" && entry.UserID != "" {
				who = "user:" + entry.UserID
			} else if entry.Role == "assistant" && entry.BackendID != "" {
				who = "assistant:" + entry.BackendID
			}
			fmt.Fprintf(&b, "- [%s] (%s) %s\n", entry.At, who, strings.ReplaceAll(entry.Text, "\n", " "))
		}
	}

	if len(rec.PreviousContext.RecentExcerpts) > 0 {
		b.WriteString("\n## Previous Backend Session Excerpts\n\n")
		for _, line := range rec.PreviousContext.RecentExcerpts {
			fmt.Fprintf(&b, "- %s\n", line)
		}
	}

	if strings.TrimSpace(rec.PreviousContext.PaneTail) != "" {
		b.WriteString("\n## Previous Terminal Tail (Redacted)\n\n```text\n")
		b.WriteString(rec.PreviousContext.PaneTail)
		if !strings.HasSuffix(rec.PreviousContext.PaneTail, "\n") {
			b.WriteString("\n")
		}
		b.WriteString("```\n")
	}

	if strings.TrimSpace(rec.PendingInboundText) != "" {
		b.WriteString("\n## Triggering / Pending Task\n\n")
		if rec.PendingInboundSource != "" {
			fmt.Fprintf(&b, "- source: %s\n\n", rec.PendingInboundSource)
		}
		b.WriteString(rec.PendingInboundText)
		b.WriteString("\n")
	}
	return b.String()
}

// buildHandoffHeader builds a compact recovery preface prepended to the first
// prompt delivered to a newly activated backend.
func buildHandoffHeader(rec HandoffRecord) string {
	var b strings.Builder
	b.WriteString("# Provider Failover Handoff\n\n")
	fmt.Fprintf(&b, "FractalBot switched agent `%s` from `%s` (%s) to `%s` (%s).\n", rec.Agent, rec.FromBackend, rec.FromRuntime, rec.ToBackend, rec.ToRuntime)
	fmt.Fprintf(&b, "- reason: %s (%s)\n", rec.Reason, rec.Trigger)
	if rec.MarkdownPath != "" {
		fmt.Fprintf(&b, "- handoff_file: %s\n", rec.MarkdownPath)
	}
	if rec.PreviousContext.TranscriptPath != "" {
		fmt.Fprintf(&b, "- previous_transcript_path: %s\n", rec.PreviousContext.TranscriptPath)
	}
	b.WriteString("\nBefore continuing:\n")
	b.WriteString("1. Read `memory/handoff/last-switch.md`, `HEARTBEAT.md`, and today's `memory/YYYY-MM-DD.md` to restore continuity.\n")
	if rec.PreviousContext.TranscriptPath != "" {
		fmt.Fprintf(&b, "2. If you need mid-turn detail, inspect `%s` read-only.\n", rec.PreviousContext.TranscriptPath)
	}
	b.WriteString("3. Do NOT blindly replay write operations or duplicate outbound replies—verify actual state first, then finish any remaining work.\n")
	if len(rec.RecentThreadTurns) > 0 {
		start := 0
		if len(rec.RecentThreadTurns) > 6 {
			start = len(rec.RecentThreadTurns) - 6
		}
		b.WriteString("\nRecent thread turns (oldest first):\n")
		for _, turn := range rec.RecentThreadTurns[start:] {
			fmt.Fprintf(&b, "- [%s] %s\n", turn.Role, truncateRunes(strings.ReplaceAll(turn.Text, "\n", " "), 220))
		}
	}
	b.WriteString("\n---\n\n")
	return b.String()
}

// buildRecoveryBootstrapPrompt builds a standalone wake-up recovery prompt used
// when a manual or Admin-triggered switch requests immediate memory warm-up.
func buildRecoveryBootstrapPrompt(rec HandoffRecord) string {
	var b strings.Builder
	b.WriteString(buildHandoffHeader(rec))
	b.WriteString("You are now the active backend for this agent. Restore context from the handoff file and workspace memory, verify whether any in-flight task was interrupted, do not duplicate already-completed writes or replies, and resume any unfinished work cleanly.\n")
	return b.String()
}

func captureWorkspaceGitSnapshot(ctx context.Context, workspace string) (branch, status string) {
	if strings.TrimSpace(workspace) == "" {
		return "", ""
	}
	gitCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	branchCmd := exec.CommandContext(gitCtx, "git", "-C", workspace, "rev-parse", "--abbrev-ref", "HEAD")
	if out, err := branchCmd.Output(); err == nil {
		branch = strings.TrimSpace(string(out))
	} else {
		return "", ""
	}
	statusCmd := exec.CommandContext(gitCtx, "git", "-C", workspace, "status", "--short")
	if out, err := statusCmd.Output(); err == nil {
		lines := strings.Split(strings.TrimRight(string(out), "\n"), "\n")
		if len(lines) > 30 {
			lines = append(lines[:30], fmt.Sprintf("... (%d more lines)", len(lines)-30))
		}
		var buf bytes.Buffer
		for _, l := range lines {
			if strings.TrimSpace(l) != "" {
				buf.WriteString(l)
				buf.WriteByte('\n')
			}
		}
		status = strings.TrimSpace(buf.String())
	}
	return branch, status
}

func atomicWriteFile(path string, content []byte, perm os.FileMode) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+"-*.tmp")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	defer func() { _ = os.Remove(tmpPath) }()
	if err := tmp.Chmod(perm); err != nil {
		_ = tmp.Close()
		return err
	}
	if _, err := tmp.Write(content); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmpPath, path)
}
