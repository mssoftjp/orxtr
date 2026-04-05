package mission

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/mssoftjp/orxtr/internal/errs"
	"github.com/mssoftjp/orxtr/internal/ids"
	providerpkg "github.com/mssoftjp/orxtr/internal/provider"
	"github.com/mssoftjp/orxtr/internal/providerapi"
	rulepkg "github.com/mssoftjp/orxtr/internal/rule"
	schema "github.com/mssoftjp/orxtr/internal/schema"
)

const (
	DraftSourceAIGenerated      = "ai_generated"
	DraftSourceFallbackTemplate = "fallback_template"

	DraftFallbackProviderUnavailable = "provider_unavailable"
	DraftFallbackMissingArtifact     = "missing_draft_artifact"
	DraftFallbackInvalidResult       = "invalid_provider_result"
	DraftFallbackRetryExhausted      = "validator_retry_exhausted"

	draftArtifactName = "mission.toml"
	draftAttemptsMax  = 3
)

type DraftRequest struct {
	MissionPath    string
	Goal           string
	TemplateName   string
	Config         schema.Config
	Workspace      schema.WorkspaceInfo
	GlobalRuleRoot string
	ProviderFor    func(schema.Config, string) (providerapi.Provider, error)
}

type DraftResult struct {
	Content        []byte
	Source         string
	Provider       string
	Attempts       int
	FallbackReason string
	Warnings       []string
}

func DraftMission(ctx context.Context, req DraftRequest) (*DraftResult, error) {
	if strings.TrimSpace(req.TemplateName) == "" {
		req.TemplateName = ScaffoldTemplatePhased
	}
	if strings.TrimSpace(req.Goal) == "" {
		return nil, errs.Wrap(errs.CodeConfigInvalid, "mission goal is required for AI-assisted drafting", nil)
	}
	if strings.TrimSpace(req.MissionPath) == "" {
		return nil, errs.Wrap(errs.CodeConfigInvalid, "mission path is required for AI-assisted drafting", nil)
	}
	if req.ProviderFor == nil {
		return nil, errs.Wrap(errs.CodeInternal, "missing mission authoring provider factory", nil)
	}

	fallback, err := RenderScaffold(req.TemplateName, req.MissionPath, req.Goal)
	if err != nil {
		return nil, err
	}
	providerName := strings.TrimSpace(req.Config.DefaultProvider)
	if providerName == "" {
		return draftFallbackResult(fallback, providerName, 0, DraftFallbackProviderUnavailable, []string{"default_provider did not resolve for mission authoring"}), nil
	}

	authoringContext, err := collectAuthoringContext(req.Config, req.Workspace)
	if err != nil {
		return nil, err
	}
	// Pass a stable filename so the rendered example keeps a realistic mission path
	// hint without affecting the workspace.
	exampleMission, err := RenderScaffold(ScaffoldTemplatePhased, filepath.Join(req.Workspace.WorkspaceRoot, "example.toml"), "Ship the change safely")
	if err != nil {
		return nil, err
	}

	providerRuntime, err := req.ProviderFor(req.Config, providerName)
	if err != nil {
		return draftFallbackResult(fallback, providerName, 0, DraftFallbackProviderUnavailable, []string{err.Error()}), nil
	}
	if _, err := providerRuntime.Detect(ctx); err != nil {
		return draftFallbackResult(fallback, providerName, 0, DraftFallbackProviderUnavailable, []string{err.Error()}), nil
	}

	var warnings []string
	lastCandidate := ""
	lastValidationErr := ""

	for attempt := 1; attempt <= draftAttemptsMax; attempt++ {
		prompt := buildMissionDraftPrompt(missionDraftPromptInput{
			Goal:            req.Goal,
			Attempt:         attempt,
			LastCandidate:   lastCandidate,
			LastError:       lastValidationErr,
			ExampleMission:  exampleMission,
			WorkspaceRoot:   req.Workspace.WorkspaceRoot,
			WorkspaceIsGit:  req.Workspace.IsGitRepo,
			DefaultProvider: providerName,
		})
		compiled, err := rulepkg.Compile(rulepkg.CompileInput{
			GlobalRuleRoot: req.GlobalRuleRoot,
			WorkspaceRoot:  req.Workspace.WorkspaceRoot,
			RuleSet:        req.Config.DefaultRuleSet,
			Context:        authoringContext,
			UserPrompt:     prompt,
		})
		if err != nil {
			return nil, err
		}
		warnings = append(warnings, compiled.TrimWarnings...)

		effort := "medium"
		if attempt > 1 {
			effort = "high"
		}
		result, err := runDraftAttempt(ctx, providerRuntime, req, providerName, effort, compiled.Prompt)
		if err != nil {
			reason := DraftFallbackProviderUnavailable
			if errs.Code(err) == errs.CodeResultInvalid {
				reason = DraftFallbackInvalidResult
			}
			return draftFallbackResult(fallback, providerName, attempt, reason, append(warnings, err.Error())), nil
		}
		warnings = append(warnings, result.Warnings...)

		if result.TaskState != schema.TaskDone || result.NextAction != "none" || len(result.Questions) > 0 {
			return draftFallbackResult(fallback, providerName, attempt, DraftFallbackInvalidResult, append(warnings, "provider returned an invalid mission-drafting control response")), nil
		}

		candidate := strings.TrimSpace(result.Artifacts[draftArtifactName])
		if candidate == "" {
			return draftFallbackResult(fallback, providerName, attempt, DraftFallbackMissingArtifact, append(warnings, "provider did not return artifacts[\"mission.toml\"]")), nil
		}
		if _, err := validateDraftContent([]byte(candidate)); err != nil {
			lastCandidate = candidate
			lastValidationErr = err.Error()
			if attempt == draftAttemptsMax {
				return draftFallbackResult(fallback, providerName, attempt, DraftFallbackRetryExhausted, append(warnings, err.Error())), nil
			}
			continue
		}

		return &DraftResult{
			Content:  []byte(candidate),
			Source:   DraftSourceAIGenerated,
			Provider: providerName,
			Attempts: attempt,
			Warnings: normalizeDraftWarnings(warnings),
		}, nil
	}

	return draftFallbackResult(fallback, providerName, draftAttemptsMax, DraftFallbackRetryExhausted, warnings), nil
}

func draftFallbackResult(content, provider string, attempts int, reason string, warnings []string) *DraftResult {
	return &DraftResult{
		Content:        []byte(content),
		Source:         DraftSourceFallbackTemplate,
		Provider:       strings.TrimSpace(provider),
		Attempts:       attempts,
		FallbackReason: reason,
		Warnings:       normalizeDraftWarnings(warnings),
	}
}

func validateDraftContent(data []byte) (*schema.Mission, error) {
	m, err := Parse(data)
	if err != nil {
		return nil, err
	}
	if err := Validate(m); err != nil {
		return nil, err
	}
	if len(m.Phases) == 0 {
		return nil, errs.Wrap(errs.CodeConfigInvalid, "generated draft must define at least one phase", nil)
	}
	return m, nil
}

func runDraftAttempt(ctx context.Context, provider providerapi.Provider, req DraftRequest, providerName, effort string, prompt []byte) (*schema.ProviderResult, error) {
	root, err := os.MkdirTemp("", "orxtr-mission-draft-*")
	if err != nil {
		return nil, errs.Wrap(errs.CodeInternal, "create mission draft temp dir", err)
	}
	defer func() { _ = os.RemoveAll(root) }()

	now := time.Now()
	runID := ids.RunID(now)
	promptPath := filepath.Join(root, "prompt.compiled.md")
	schemaPath := filepath.Join(root, "schema.json")
	resultPath := filepath.Join(root, "result.json")
	rawEventsPath := filepath.Join(root, "provider.stdout.jsonl")
	stderrPath := filepath.Join(root, "provider.stderr.log")

	if err := os.WriteFile(promptPath, prompt, 0o600); err != nil {
		return nil, errs.Wrap(errs.CodeInternal, "write mission draft prompt", err)
	}
	if err := os.WriteFile(schemaPath, rulepkg.StructuredResultSchema(), 0o600); err != nil {
		return nil, errs.Wrap(errs.CodeInternal, "write mission draft schema", err)
	}

	invocationCWD := strings.TrimSpace(req.Workspace.InvocationCWD)
	if invocationCWD == "" {
		invocationCWD = req.Workspace.WorkspaceRoot
	}
	handle, err := provider.Start(ctx, providerapi.RunSpec{
		RunID:              runID,
		WorkspaceRoot:      req.Workspace.WorkspaceRoot,
		InvocationCWD:      invocationCWD,
		CompiledPromptPath: promptPath,
		SchemaPath:         schemaPath,
		ResultPath:         resultPath,
		RawEventsPath:      rawEventsPath,
		StderrPath:         stderrPath,
		StartedAt:          now,
		Mode:               schema.ModeInspect,
		RuleSet:            strings.TrimSpace(req.Config.DefaultRuleSet),
		AllowOutsideGit:    req.Config.ExecutionPolicy.AllowOutsideGit,
		Model:              providerpkg.DefaultModel(req.Config, providerName),
		Effort:             effort,
	}, func(schema.ProviderEvent) error { return nil })
	if err != nil {
		return nil, err
	}

	exit := handle.Wait()
	if exit.ExitCode != 0 || strings.TrimSpace(exit.Signal) != "" {
		return nil, errs.Wrap(errs.CodeProviderRuntime, "mission draft provider run failed", nil)
	}

	data, err := os.ReadFile(resultPath)
	if err != nil {
		return nil, errs.Wrap(errs.CodeResultInvalid, "read mission draft result", err)
	}
	result, err := schema.ParseProviderResultJSON(data)
	if err != nil {
		return nil, errs.Wrap(errs.CodeResultInvalid, "parse mission draft result", err)
	}
	if err := schema.ValidateProviderResult(result); err != nil {
		return nil, errs.Wrap(errs.CodeResultInvalid, "validate mission draft result", err)
	}
	return result, nil
}

func normalizeDraftWarnings(values []string) []string {
	seen := make(map[string]struct{}, len(values))
	out := make([]string, 0, len(values))
	for _, value := range values {
		value = strings.TrimSpace(value)
		if value == "" {
			continue
		}
		if _, ok := seen[value]; ok {
			continue
		}
		seen[value] = struct{}{}
		out = append(out, value)
	}
	return out
}
