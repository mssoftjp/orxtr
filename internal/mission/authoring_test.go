package mission

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mssoftjp/orxtr/internal/errs"
	"github.com/mssoftjp/orxtr/internal/providerapi"
	"github.com/mssoftjp/orxtr/internal/schema"
)

type authoringTestProvider struct {
	detectErr error
	startFn   func(providerapi.RunSpec, providerapi.EventSink) (providerapi.Handle, error)
}

func (p *authoringTestProvider) Name() string { return "test" }

func (p *authoringTestProvider) Detect(context.Context) (schema.Capabilities, error) {
	if p.detectErr != nil {
		return schema.Capabilities{}, p.detectErr
	}
	return schema.Capabilities{SupportsResume: true}, nil
}

func (p *authoringTestProvider) Start(ctx context.Context, spec providerapi.RunSpec, sink providerapi.EventSink) (providerapi.Handle, error) {
	return p.startFn(spec, sink)
}

func (p *authoringTestProvider) Resume(context.Context, providerapi.RunSpec, string, providerapi.EventSink) (providerapi.Handle, error) {
	return nil, errs.Wrap(errs.CodeProviderUnsupported, "resume unsupported in authoring tests", nil)
}

type authoringTestHandle struct{}

func (authoringTestHandle) PIDs() (int, int)              { return 1, 2 }
func (authoringTestHandle) Interrupt(time.Duration) error { return nil }
func (authoringTestHandle) Wait() schema.ExitStatus       { return schema.ExitStatus{} }

func TestCollectAuthoringContextCapsSignals(t *testing.T) {
	root := t.TempDir()
	long := strings.Repeat("x", draftInstructionBytes+100)
	if err := os.WriteFile(filepath.Join(root, "AGENTS.md"), []byte(long), 0o600); err != nil {
		t.Fatalf("WriteFile(AGENTS): %v", err)
	}
	if err := os.MkdirAll(filepath.Join(root, ".claude"), 0o700); err != nil {
		t.Fatalf("MkdirAll(.claude): %v", err)
	}
	if err := os.WriteFile(filepath.Join(root, ".claude", "CLAUDE.md"), []byte(long), 0o600); err != nil {
		t.Fatalf("WriteFile(CLAUDE): %v", err)
	}
	if err := os.WriteFile(filepath.Join(root, "README.md"), []byte(strings.Repeat("r", draftDocBytes+100)), 0o600); err != nil {
		t.Fatalf("WriteFile(README): %v", err)
	}
	if err := os.MkdirAll(filepath.Join(root, "docs"), 0o700); err != nil {
		t.Fatalf("MkdirAll(docs): %v", err)
	}
	for _, name := range []string{"phased-missions.md", "architecture.md"} {
		if err := os.WriteFile(filepath.Join(root, "docs", name), []byte(strings.Repeat("d", draftDocBytes+100)), 0o600); err != nil {
			t.Fatalf("WriteFile(%s): %v", name, err)
		}
	}
	if err := os.WriteFile(filepath.Join(root, "go.mod"), []byte("module test\n"), 0o600); err != nil {
		t.Fatalf("WriteFile(go.mod): %v", err)
	}
	if err := os.MkdirAll(filepath.Join(root, ".github", "workflows"), 0o700); err != nil {
		t.Fatalf("MkdirAll(workflows): %v", err)
	}
	if err := os.WriteFile(filepath.Join(root, ".github", "workflows", "ci.yml"), []byte("name: ci\n"), 0o600); err != nil {
		t.Fatalf("WriteFile(ci.yml): %v", err)
	}

	ctx, err := collectAuthoringContext(schema.Config{DefaultProvider: schema.ProviderCodex, DefaultRuleSet: "base"}, schema.WorkspaceInfo{
		WorkspaceRoot: root,
		InvocationCWD: root,
		IsGitRepo:     false,
	})
	if err != nil {
		t.Fatalf("collectAuthoringContext(): %v", err)
	}
	authoring, ok := ctx["authoring_context"].(map[string]any)
	if !ok {
		t.Fatalf("authoring_context = %#v", ctx["authoring_context"])
	}
	instructions, ok := authoring["workspace_instructions"].([]any)
	if !ok || len(instructions) != 2 {
		t.Fatalf("workspace_instructions = %#v", authoring["workspace_instructions"])
	}
	for _, item := range instructions {
		entry := item.(map[string]any)
		excerpt := entry["excerpt"].(string)
		if len(excerpt) > draftInstructionBytes+len("\n... [truncated]") {
			t.Fatalf("instruction excerpt too long: %d", len(excerpt))
		}
	}
	docs, ok := authoring["docs"].([]any)
	if !ok || len(docs) != draftDocLimit {
		t.Fatalf("docs = %#v", authoring["docs"])
	}
	repoSignals := authoring["repo_signals"].(map[string]any)
	filesPresent := repoSignals["files_present"].([]any)
	if len(filesPresent) == 0 || filesPresent[0] != "go.mod" {
		t.Fatalf("files_present = %#v", filesPresent)
	}
}

func TestBuildMissionDraftPromptIncludesInventoryAndRetry(t *testing.T) {
	prompt := buildMissionDraftPrompt(missionDraftPromptInput{
		Goal:           "Improve mission authoring",
		Attempt:        2,
		LastCandidate:  "goal = \"bad\"",
		LastError:      "phase name is required",
		ExampleMission: "goal = \"example\"\n[[phases]]\nname = \"plan\"\nprompt = \"Plan\"",
		WorkspaceIsGit: true,
	})
	for _, needle := range []string{
		"Shared Authoring Inventory",
		"plan -> implement -> check -> review -> fix -> integrate",
		"When setting max_auto_continue, keep it conservative: prefer 3 for inspect/review/integrate phases and 4 for implement/fix-style mutate phases.",
		"Do not use high continuation limits such as 8 or 10 unless the goal explicitly justifies them.",
		"verification_gates: mission-level project-defined deterministic acceptance checks",
		"verification_gates can declare class = deterministic | environment",
		"verification_gates can declare precondition = provider_auth:<provider>",
		"failed gates can be triaged as fixable | flaky | fundamental and mapped back to retry | ignore | escalate",
		"on_insufficient = rework | accept_with_warning | stop | discard for inspect-style phases",
		"inspect phases with on_insufficient should return artifact_verdicts for each declared output",
		"if an audit reports partially_done or not_done, mark the relevant output verdict insufficient unless the unfinished work is explicitly deferred to a later phase",
		"keep machine-readable verdicts in artifact_verdicts and evaluator_payload rather than summary_md",
		"on_budget_exhausted = pause | stop | discard at mission or phase scope when cost is a hard boundary",
		"drift cross mode is the narrow current-state exception unless evaluator_provider overrides it",
		"max_auto_continue only caps provider continuation within a phase; it is not a reroute cap",
		"plan/check/review/integrate usually use 3",
		"implement/fix usually use 4",
		"auto | quality_gate | conditional | human_approval",
		"Repair Retry",
		"Validator Error",
		`artifacts["mission.toml"]`,
	} {
		if !strings.Contains(prompt, needle) {
			t.Fatalf("prompt missing %q:\n%s", needle, prompt)
		}
	}
}

func TestDraftMissionRetriesValidationFailureWithEscalatedEffort(t *testing.T) {
	root := t.TempDir()
	var efforts []string
	call := 0
	provider := &authoringTestProvider{
		startFn: func(spec providerapi.RunSpec, sink providerapi.EventSink) (providerapi.Handle, error) {
			efforts = append(efforts, spec.Effort)
			call++
			payload := `{"task_state":"done","summary_md":"drafted","next_action":"none","questions":[],"warnings":[],"artifacts":{"mission.toml":"goal = \"Bad\""}}`
			if call == 2 {
				payload = `{"task_state":"done","summary_md":"drafted","next_action":"none","questions":[],"warnings":[],"artifacts":{"mission.toml":"goal = \"Good\"\ntasks = [\"plan\",\"implement\"]\ndone_criteria = [\"done\"]\n\n[[phases]]\nname = \"plan\"\nprompt = \"Plan\"\nmode = \"inspect\"\noutputs = [\"plan.md\"]\n\n[[phases]]\nname = \"implement\"\nprompt = \"Implement\"\nmode = \"mutate\"\ninputs = [\"plan.md\"]\noutputs = [\"final.md\"]\n"}}`
			}
			if err := os.WriteFile(spec.ResultPath, []byte(payload), 0o600); err != nil {
				t.Fatalf("WriteFile(result): %v", err)
			}
			return authoringTestHandle{}, nil
		},
	}
	result, err := DraftMission(context.Background(), DraftRequest{
		MissionPath:  filepath.Join(root, "mission.toml"),
		Goal:         "Make drafting better",
		TemplateName: ScaffoldTemplatePhased,
		Config:       schema.Config{DefaultProvider: schema.ProviderCodex, DefaultRuleSet: "base"},
		Workspace: schema.WorkspaceInfo{
			WorkspaceRoot: root,
			InvocationCWD: root,
			IsGitRepo:     false,
		},
		ProviderFor: func(cfg schema.Config, name string) (providerapi.Provider, error) {
			return provider, nil
		},
	})
	if err != nil {
		t.Fatalf("DraftMission(): %v", err)
	}
	if result.Source != DraftSourceAIGenerated || result.Attempts != 2 {
		t.Fatalf("result = %#v", result)
	}
	if _, err := validateDraftContent(result.Content); err != nil {
		t.Fatalf("validateDraftContent(ai result): %v", err)
	}
	if got := strings.Join(efforts, ","); got != "medium,high" {
		t.Fatalf("efforts = %q", got)
	}
}

func TestDraftMissionFallsBackWhenArtifactMissing(t *testing.T) {
	root := t.TempDir()
	provider := &authoringTestProvider{
		startFn: func(spec providerapi.RunSpec, sink providerapi.EventSink) (providerapi.Handle, error) {
			if err := os.WriteFile(spec.ResultPath, []byte(`{"task_state":"done","summary_md":"drafted","next_action":"none","questions":[],"warnings":[]}`), 0o600); err != nil {
				t.Fatalf("WriteFile(result): %v", err)
			}
			return authoringTestHandle{}, nil
		},
	}
	result, err := DraftMission(context.Background(), DraftRequest{
		MissionPath:  filepath.Join(root, "mission.toml"),
		Goal:         "Make drafting better",
		TemplateName: ScaffoldTemplatePhased,
		Config:       schema.Config{DefaultProvider: schema.ProviderCodex, DefaultRuleSet: "base"},
		Workspace:    schema.WorkspaceInfo{WorkspaceRoot: root, InvocationCWD: root},
		ProviderFor: func(cfg schema.Config, name string) (providerapi.Provider, error) {
			return provider, nil
		},
	})
	if err != nil {
		t.Fatalf("DraftMission(): %v", err)
	}
	if result.Source != DraftSourceFallbackTemplate || result.FallbackReason != DraftFallbackMissingArtifact {
		t.Fatalf("result = %#v", result)
	}
	if _, err := Parse(result.Content); err != nil {
		t.Fatalf("Parse(fallback): %v", err)
	}
}

func TestDraftMissionFallsBackWithInvalidProviderResultReason(t *testing.T) {
	root := t.TempDir()
	provider := &authoringTestProvider{
		startFn: func(spec providerapi.RunSpec, sink providerapi.EventSink) (providerapi.Handle, error) {
			if err := os.WriteFile(spec.ResultPath, []byte(`{"task_state":"done","summary_md":"drafted","next_action":"none","questions":"bad","warnings":[]}`), 0o600); err != nil {
				t.Fatalf("WriteFile(result): %v", err)
			}
			return authoringTestHandle{}, nil
		},
	}
	result, err := DraftMission(context.Background(), DraftRequest{
		MissionPath:  filepath.Join(root, "mission.toml"),
		Goal:         "Make drafting better",
		TemplateName: ScaffoldTemplatePhased,
		Config:       schema.Config{DefaultProvider: schema.ProviderCodex, DefaultRuleSet: "base"},
		Workspace:    schema.WorkspaceInfo{WorkspaceRoot: root, InvocationCWD: root},
		ProviderFor: func(cfg schema.Config, name string) (providerapi.Provider, error) {
			return provider, nil
		},
	})
	if err != nil {
		t.Fatalf("DraftMission(): %v", err)
	}
	if result.Source != DraftSourceFallbackTemplate || result.FallbackReason != DraftFallbackInvalidResult || result.Attempts != 1 {
		t.Fatalf("result = %#v", result)
	}
}

func TestDraftMissionFallsBackAfterRetryExhaustion(t *testing.T) {
	root := t.TempDir()
	provider := &authoringTestProvider{
		startFn: func(spec providerapi.RunSpec, sink providerapi.EventSink) (providerapi.Handle, error) {
			if err := os.WriteFile(spec.ResultPath, []byte(`{"task_state":"done","summary_md":"drafted","next_action":"none","questions":[],"warnings":[],"artifacts":{"mission.toml":"goal = \"Bad\""}}`), 0o600); err != nil {
				t.Fatalf("WriteFile(result): %v", err)
			}
			return authoringTestHandle{}, nil
		},
	}
	result, err := DraftMission(context.Background(), DraftRequest{
		MissionPath:  filepath.Join(root, "mission.toml"),
		Goal:         "Make drafting better",
		TemplateName: ScaffoldTemplatePhased,
		Config:       schema.Config{DefaultProvider: schema.ProviderCodex, DefaultRuleSet: "base"},
		Workspace:    schema.WorkspaceInfo{WorkspaceRoot: root, InvocationCWD: root},
		ProviderFor: func(cfg schema.Config, name string) (providerapi.Provider, error) {
			return provider, nil
		},
	})
	if err != nil {
		t.Fatalf("DraftMission(): %v", err)
	}
	if result.Source != DraftSourceFallbackTemplate || result.FallbackReason != DraftFallbackRetryExhausted || result.Attempts != draftAttemptsMax {
		t.Fatalf("result = %#v", result)
	}
}

func TestDraftMissionUsesConfiguredProviderModel(t *testing.T) {
	root := t.TempDir()
	var capturedModel string
	provider := &authoringTestProvider{
		startFn: func(spec providerapi.RunSpec, sink providerapi.EventSink) (providerapi.Handle, error) {
			capturedModel = spec.Model
			if err := os.WriteFile(spec.ResultPath, []byte(`{"task_state":"done","summary_md":"drafted","next_action":"none","questions":[],"warnings":[],"artifacts":{"mission.toml":"goal = \"Good\"\ntasks = [\"plan\"]\ndone_criteria = [\"done\"]\n\n[[phases]]\nname = \"plan\"\nprompt = \"Plan\"\nmode = \"inspect\"\noutputs = [\"plan.md\"]\n"}}`), 0o600); err != nil {
				t.Fatalf("WriteFile(result): %v", err)
			}
			return authoringTestHandle{}, nil
		},
	}
	result, err := DraftMission(context.Background(), DraftRequest{
		MissionPath:  filepath.Join(root, "mission.toml"),
		Goal:         "Make drafting better",
		TemplateName: ScaffoldTemplatePhased,
		Config: schema.Config{
			DefaultProvider: schema.ProviderCodex,
			DefaultRuleSet:  "base",
			Providers: schema.Providers{
				Codex: schema.CodexProviderConfig{Model: "gpt-5.4-mini"},
			},
		},
		Workspace: schema.WorkspaceInfo{WorkspaceRoot: root, InvocationCWD: root},
		ProviderFor: func(cfg schema.Config, name string) (providerapi.Provider, error) {
			return provider, nil
		},
	})
	if err != nil {
		t.Fatalf("DraftMission(): %v", err)
	}
	if result.Source != DraftSourceAIGenerated {
		t.Fatalf("result = %#v", result)
	}
	if capturedModel != "gpt-5.4-mini" {
		t.Fatalf("capturedModel = %q, want gpt-5.4-mini", capturedModel)
	}
}
