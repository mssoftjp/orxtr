// Package attach converts existing provider sessions into orxtr-managed runs.
package attach

import (
	"fmt"
	"strings"

	"github.com/mssoftjp/orxtr/internal/appserver"
	"github.com/mssoftjp/orxtr/internal/schema"
)

// Options configures an attach operation.
type Options struct {
	ProviderName    string
	SessionID       string
	Mode            string
	RuleSet         string
	Model           string
	Effort          string
	AllowOutsideGit *bool
	AutoContinue    *bool
	MaxAutoContinue int
}

// SessionInfo holds the resolved session context for an attach operation.
type SessionInfo struct {
	Workspace schema.WorkspaceInfo
	Thread    *appserver.Thread
	Warnings  []string
}

// Prompt builds a synthetic prompt describing the session import.
func Prompt(providerName, sessionID string, thread *appserver.Thread) string {
	var b strings.Builder
	b.WriteString(fmt.Sprintf(
		"Attach the existing %s session %q to orxtr management.\nThis is an internal synthetic prompt used only to persist an imported session.\n",
		providerName,
		sessionID,
	))
	if thread == nil {
		return b.String()
	}
	if thread.CWD != "" {
		b.WriteString("Thread cwd: ")
		b.WriteString(thread.CWD)
		b.WriteByte('\n')
	}
	if thread.Name != "" {
		b.WriteString("Thread name: ")
		b.WriteString(thread.Name)
		b.WriteByte('\n')
	}
	if thread.Preview != "" {
		b.WriteString("Thread preview:\n")
		b.WriteString(thread.Preview)
		b.WriteByte('\n')
	}
	return b.String()
}

// Result constructs the synthetic ProviderResult for an attached run.
func Result(runID, providerName string, thread *appserver.Thread) schema.ProviderResult {
	summary := fmt.Sprintf("Attached existing %s session to orxtr management.", providerName)
	if thread != nil && thread.Name != "" {
		summary = fmt.Sprintf("Attached existing %s thread %q to orxtr management.", providerName, thread.Name)
	}
	warnings := []string{}
	if thread != nil && thread.CWD != "" {
		warnings = append(warnings, "imported thread cwd: "+thread.CWD)
	}
	return schema.ProviderResult{
		TaskState:  schema.TaskRetryable,
		SummaryMD:  summary,
		NextAction: fmt.Sprintf("Use `orxtr continue %s <prompt>` to resume the imported session under orxtr management.", runID),
		Questions:  []string{},
		Warnings:   warnings,
	}
}
