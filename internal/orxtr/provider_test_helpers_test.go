package orxtr

import (
	"os/exec"
	"time"

	claudecore "github.com/mssoftjp/orxtr/internal/provider/claude"
	codexcore "github.com/mssoftjp/orxtr/internal/provider/codex"
	"github.com/mssoftjp/orxtr/internal/providerapi"
)

type codexHandle = codexcore.CodexHandle
type claudeHandle = claudecore.ClaudeHandle
type CodexProvider = codexcore.Runtime
type ClaudeProvider = claudecore.Runtime

func NewCodexProvider(cfg Config) *CodexProvider {
	return codexcore.NewRuntime(cfg, providerProcessDeps())
}

func NewClaudeProvider(cfg Config) *ClaudeProvider {
	return claudecore.NewRuntime(cfg, providerProcessDeps())
}

func providerProcessPIDs(cmd *exec.Cmd) (int, int) {
	return providerapi.ProcessPIDs(cmd)
}

func interruptProcessGroup(cmd *exec.Cmd, done <-chan struct{}, grace time.Duration) error {
	return providerapi.InterruptProcessGroup(cmd, done, grace)
}

func waitProviderProcess(cmd *exec.Cmd) ExitStatus {
	return providerapi.WaitProviderProcess(cmd, func(c *exec.Cmd) error { return execCmdWait(c) })
}
