package orxtr

import "github.com/mssoftjp/orxtr/internal/execution"

const defaultAutoContinueLimit = execution.DefaultAutoContinueLimit

var (
	resolveAskAutoContinue      = execution.ResolveAskAutoContinue
	resolveContinueAutoContinue = execution.ResolveContinueAutoContinue
	shouldAutoContinue          = execution.ShouldAutoContinue
	autoContinuePrompt          = execution.AutoContinuePrompt
)
