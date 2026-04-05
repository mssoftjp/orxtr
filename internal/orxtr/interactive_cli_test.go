package orxtr

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	missionpkg "github.com/mssoftjp/orxtr/internal/mission"
	"github.com/mssoftjp/orxtr/internal/rundir"
	schema "github.com/mssoftjp/orxtr/internal/schema"
)

type stubInteractiveSession struct {
	selectViews    []interactiveSelectPromptView
	selectQueue    []string
	selectOKQueue  []bool
	textViews      []interactiveTextPromptView
	textQueue      []string
	textOKQueue    []bool
	confirmViews   []interactiveConfirmPromptView
	confirmQueue   []bool
	confirmOKQueue []bool
	summaryTitles  []string
	summaryLines   [][]string
}

func (s *stubInteractiveSession) Select(view interactiveSelectPromptView) (string, bool, error) {
	s.selectViews = append(s.selectViews, view)
	if len(s.selectOKQueue) > 0 {
		ok := s.selectOKQueue[0]
		s.selectOKQueue = s.selectOKQueue[1:]
		if !ok {
			return "", false, nil
		}
	}
	if len(s.selectQueue) == 0 {
		return "", false, nil
	}
	value := s.selectQueue[0]
	s.selectQueue = s.selectQueue[1:]
	return value, true, nil
}

func (s *stubInteractiveSession) Text(view interactiveTextPromptView) (string, bool, error) {
	s.textViews = append(s.textViews, view)
	if len(s.textOKQueue) > 0 {
		ok := s.textOKQueue[0]
		s.textOKQueue = s.textOKQueue[1:]
		if !ok {
			return "", false, nil
		}
	}
	if len(s.textQueue) == 0 {
		return "", false, nil
	}
	value := s.textQueue[0]
	s.textQueue = s.textQueue[1:]
	return value, true, nil
}

func (s *stubInteractiveSession) Confirm(view interactiveConfirmPromptView) (bool, bool, error) {
	s.confirmViews = append(s.confirmViews, view)
	if len(s.confirmOKQueue) > 0 {
		ok := s.confirmOKQueue[0]
		s.confirmOKQueue = s.confirmOKQueue[1:]
		if !ok {
			return false, false, nil
		}
	}
	if len(s.confirmQueue) == 0 {
		return false, false, nil
	}
	value := s.confirmQueue[0]
	s.confirmQueue = s.confirmQueue[1:]
	return value, true, nil
}

func (s *stubInteractiveSession) Summary(title string, lines []string) {
	s.summaryTitles = append(s.summaryTitles, title)
	s.summaryLines = append(s.summaryLines, append([]string(nil), lines...))
}

func (s *stubInteractiveSession) Close() error { return nil }

type summaryTrackingInteractiveSession struct {
	stubInteractiveSession
	currentSummaryTitle string
	currentSummaryLines []string
	selectSummaryTitles []string
	selectSummaryLines  [][]string
	textSummaryTitles   []string
	textSummaryLines    [][]string
}

func (s *summaryTrackingInteractiveSession) Select(view interactiveSelectPromptView) (string, bool, error) {
	s.selectSummaryTitles = append(s.selectSummaryTitles, s.currentSummaryTitle)
	s.selectSummaryLines = append(s.selectSummaryLines, append([]string(nil), s.currentSummaryLines...))
	s.currentSummaryTitle = ""
	s.currentSummaryLines = nil
	return s.stubInteractiveSession.Select(view)
}

func (s *summaryTrackingInteractiveSession) Text(view interactiveTextPromptView) (string, bool, error) {
	s.textSummaryTitles = append(s.textSummaryTitles, s.currentSummaryTitle)
	s.textSummaryLines = append(s.textSummaryLines, append([]string(nil), s.currentSummaryLines...))
	s.currentSummaryTitle = ""
	s.currentSummaryLines = nil
	return s.stubInteractiveSession.Text(view)
}

func (s *summaryTrackingInteractiveSession) Summary(title string, lines []string) {
	s.stubInteractiveSession.Summary(title, lines)
	s.currentSummaryTitle = title
	s.currentSummaryLines = append([]string(nil), lines...)
}

func testInteractiveInput(text string) *interactiveInputReader {
	return newBufferedInteractiveInputReader(bufio.NewReader(strings.NewReader(text)))
}

type stubPageInteractiveSession struct {
	stubInteractiveSession
	presented []screenInteractivePage
}

func (s *stubPageInteractiveSession) PresentPage(page screenInteractivePage) (bool, error) {
	s.presented = append(s.presented, page)
	return true, nil
}

type stubDoctorInteractiveSession struct {
	stubPageInteractiveSession
	rendered []screenInteractivePage
}

func (s *stubDoctorInteractiveSession) RenderPage(page screenInteractivePage) {
	s.rendered = append(s.rendered, page)
}

func TestAppRunUsesInteractiveSessionFactoryForHomeHub(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	workspaceRoot := t.TempDir()
	if err := os.MkdirAll(filepath.Join(workspaceRoot, ".orxtr"), 0o700); err != nil {
		t.Fatalf("MkdirAll(.orxtr): %v", err)
	}
	if err := os.WriteFile(filepath.Join(workspaceRoot, ".orxtr", "config.toml"), RenderDefaultWorkspaceConfig(), 0o600); err != nil {
		t.Fatalf("WriteFile(config): %v", err)
	}
	prevWD, err := os.Getwd()
	if err != nil {
		t.Fatalf("Getwd(): %v", err)
	}
	defer func() { _ = os.Chdir(prevWD) }()
	if err := os.Chdir(workspaceRoot); err != nil {
		t.Fatalf("Chdir(): %v", err)
	}

	var stdout bytes.Buffer
	app := NewApp(&stdout, &bytes.Buffer{})
	app.missionReviewTTY = func() bool { return true }
	session := &stubInteractiveSession{selectQueue: []string{"quit"}}
	app.interactiveSessionFactory = func(*App) interactiveSession {
		return session
	}

	if code := app.Run(context.Background(), nil); code != 0 {
		t.Fatalf("Run(nil) code = %d, want 0", code)
	}
	if len(session.selectViews) != 1 {
		t.Fatalf("Select() calls = %d, want 1", len(session.selectViews))
	}
	if session.selectViews[0].Label != homeHubLabel() {
		t.Fatalf("Select() label = %q, want %q", session.selectViews[0].Label, homeHubLabel())
	}
	for _, option := range session.selectViews[0].Options {
		if option.Value == "ask" || option.Label == "One-off run" {
			t.Fatalf("home hub still exposes retired one-off entry: %#v", session.selectViews[0].Options)
		}
	}
	foundReference := false
	foundInit := false
	for _, option := range session.selectViews[0].Options {
		if option.Value == "init" && strings.Contains(strings.ToLower(option.Desc), "create a new mission") {
			foundInit = true
		}
		if option.Value == "reference" && strings.Contains(option.Desc, "embedded guide") {
			foundReference = true
			break
		}
	}
	if !foundInit {
		t.Fatalf("home hub missing init entry: %#v", session.selectViews[0].Options)
	}
	if !foundReference {
		t.Fatalf("home hub missing reference entry: %#v", session.selectViews[0].Options)
	}
}

func TestRunHomeHubReturnsToHomeAfterConfigBack(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	workspaceRoot := t.TempDir()
	if err := os.MkdirAll(filepath.Join(workspaceRoot, ".orxtr"), 0o700); err != nil {
		t.Fatalf("MkdirAll(.orxtr): %v", err)
	}
	if err := os.WriteFile(filepath.Join(workspaceRoot, ".orxtr", "config.toml"), RenderDefaultWorkspaceConfig(), 0o600); err != nil {
		t.Fatalf("WriteFile(config): %v", err)
	}
	prevWD, err := os.Getwd()
	if err != nil {
		t.Fatalf("Getwd(): %v", err)
	}
	defer func() { _ = os.Chdir(prevWD) }()
	if err := os.Chdir(workspaceRoot); err != nil {
		t.Fatalf("Chdir(): %v", err)
	}

	var stdout bytes.Buffer
	app := NewApp(&stdout, &bytes.Buffer{})
	app.missionReviewTTY = func() bool { return true }
	session := &stubInteractiveSession{
		selectQueue: []string{"config", "back", "quit"},
	}
	app.interactiveSessionFactory = func(*App) interactiveSession {
		return session
	}

	if code := app.runHomeHub(context.Background()); code != 0 {
		t.Fatalf("runHomeHub() code = %d, want 0", code)
	}
	if len(session.selectViews) != 3 {
		t.Fatalf("Select() calls = %d, want 3", len(session.selectViews))
	}
	if session.selectViews[0].Label != homeHubLabel() {
		t.Fatalf("first Select() label = %q, want %q", session.selectViews[0].Label, homeHubLabel())
	}
	if session.selectViews[1].Label != "Config" {
		t.Fatalf("second Select() label = %q, want Config", session.selectViews[1].Label)
	}
	if session.selectViews[2].Label != homeHubLabel() {
		t.Fatalf("third Select() label = %q, want %q after back", session.selectViews[2].Label, homeHubLabel())
	}
}

func TestRunHomeHubPresentsReferencePage(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	workspaceRoot := t.TempDir()
	if err := os.MkdirAll(filepath.Join(workspaceRoot, ".orxtr"), 0o700); err != nil {
		t.Fatalf("MkdirAll(.orxtr): %v", err)
	}
	if err := os.WriteFile(filepath.Join(workspaceRoot, ".orxtr", "config.toml"), RenderDefaultWorkspaceConfig(), 0o600); err != nil {
		t.Fatalf("WriteFile(config): %v", err)
	}
	prevWD, err := os.Getwd()
	if err != nil {
		t.Fatalf("Getwd(): %v", err)
	}
	defer func() { _ = os.Chdir(prevWD) }()
	if err := os.Chdir(workspaceRoot); err != nil {
		t.Fatalf("Chdir(): %v", err)
	}

	var stdout bytes.Buffer
	app := NewApp(&stdout, &bytes.Buffer{})
	app.missionReviewTTY = func() bool { return true }
	session := &stubPageInteractiveSession{
		stubInteractiveSession: stubInteractiveSession{selectQueue: []string{"reference", "quit"}},
	}
	app.interactiveSessionFactory = func(*App) interactiveSession { return session }

	if code := app.runHomeHub(context.Background()); code != 0 {
		t.Fatalf("runHomeHub() code = %d, want 0", code)
	}
	if len(session.presented) != 1 {
		t.Fatalf("presented pages = %d, want 1", len(session.presented))
	}
	if session.presented[0].Title != "Reference" || session.presented[0].SummaryTitle != "" || session.presented[0].BodyTitle != "Guide" {
		t.Fatalf("presented page = %+v", session.presented[0])
	}
	if len(session.presented[0].BodyLines) == 0 || session.presented[0].BodyLines[0] != "# orxtr Reference" {
		t.Fatalf("reference body = %#v", session.presented[0].BodyLines)
	}
}

func TestRunHomeHubIncludesAgentTipAndExamplePrompt(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	workspaceRoot := t.TempDir()
	if err := os.MkdirAll(filepath.Join(workspaceRoot, ".orxtr"), 0o700); err != nil {
		t.Fatalf("MkdirAll(.orxtr): %v", err)
	}
	if err := os.WriteFile(filepath.Join(workspaceRoot, ".orxtr", "config.toml"), RenderDefaultWorkspaceConfig(), 0o600); err != nil {
		t.Fatalf("WriteFile(config): %v", err)
	}
	prevWD, err := os.Getwd()
	if err != nil {
		t.Fatalf("Getwd(): %v", err)
	}
	defer func() { _ = os.Chdir(prevWD) }()
	if err := os.Chdir(workspaceRoot); err != nil {
		t.Fatalf("Chdir(): %v", err)
	}

	var stdout bytes.Buffer
	app := NewApp(&stdout, &bytes.Buffer{})
	app.missionReviewTTY = func() bool { return true }
	session := &stubInteractiveSession{selectQueue: []string{"quit"}}
	app.interactiveSessionFactory = func(*App) interactiveSession { return session }

	if code := app.runHomeHub(context.Background()); code != 0 {
		t.Fatalf("runHomeHub() code = %d, want 0", code)
	}
	if len(session.selectViews) != 1 {
		t.Fatalf("Select() calls = %d, want 1", len(session.selectViews))
	}
	if session.selectViews[0].DetailTitle != "Active missions" {
		t.Fatalf("detail title = %q, want Active missions", session.selectViews[0].DetailTitle)
	}
	text := strings.Join(session.selectViews[0].DetailLines, "\n")
	for _, want := range []string{
		"No active missions.",
		"Tip",
		"---",
		"Easier from Codex or Claude Code.",
		"Example prompt",
		"--------------",
		"Use orxtr for this task. First read `orxtr reference`.",
		"Then create a `mission.toml` for the work below, validate it,",
		"and start the mission. Finally report the mission file path",
		"and run id.",
	} {
		if !strings.Contains(text, want) {
			t.Fatalf("detail lines missing %q:\n%s", want, text)
		}
	}
}

func TestPresentScreenPageUsesInteractiveSessionPresenter(t *testing.T) {
	app := NewApp(&bytes.Buffer{}, &bytes.Buffer{})
	session := &stubPageInteractiveSession{}
	app.interactiveSessionFactory = func(*App) interactiveSession {
		return session
	}
	presented, err := app.presentScreenPage(screenInteractivePage{Title: "Config"})
	if err != nil {
		t.Fatalf("presentScreenPage() error = %v", err)
	}
	if !presented {
		t.Fatalf("presentScreenPage() presented = false, want true")
	}
	if len(session.presented) != 1 || session.presented[0].Title != "Config" {
		t.Fatalf("presented pages = %+v", session.presented)
	}
}

func TestBuildScreenInteractivePageIncludesSummaryBodyAndFooter(t *testing.T) {
	page := buildScreenInteractivePage(screenInteractivePage{
		Title:        "Config",
		SummaryTitle: "Planned config changes",
		SummaryLines: []string{"Layer: Workspace", "File: /tmp/workspace/.orxtr/config.toml"},
		BodyLines:    []string{"1. Show resolved config", "2. Edit common defaults"},
		DetailTitle:  "Result",
		DetailLines:  []string{"saved successfully"},
		FooterLines:  []string{"Enter a number, label, or value. Press Enter on an empty line to cancel."},
	}, 60)
	text := strings.Join(page, "\n")
	for _, want := range []string{
		"Config",
		"Planned config changes",
		"Layer: Workspace",
		"Options",
		"1. Show resolved config",
		"Result",
		"saved successfully",
		"Enter a number, label, or value.",
	} {
		if !strings.Contains(text, want) {
			t.Fatalf("buildScreenInteractivePage() missing %q:\n%s", want, text)
		}
	}
	if strings.Index(text, "1. Show resolved config") > strings.Index(text, "saved successfully") {
		t.Fatalf("detail section rendered before options:\n%s", text)
	}
	if strings.Index(text, "saved successfully") > strings.Index(text, "Enter a number, label, or value.") {
		t.Fatalf("detail section rendered after input:\n%s", text)
	}
	if strings.Contains(text, "\nInput\n") {
		t.Fatalf("buildScreenInteractivePage() rendered footer heading:\n%s", text)
	}
	if !strings.Contains(text, "saved successfully\n\n  Enter a number, label, or value.") {
		t.Fatalf("buildScreenInteractivePage() should leave a blank line before footer:\n%s", text)
	}
}

func TestBuildScreenSelectBodyUsesLabelsAndDescriptions(t *testing.T) {
	body := buildScreenSelectBody(interactiveSelectPromptView{
		Label: "Config",
		Options: []interactiveOption{
			{Label: "Show resolved config", Value: "show", Desc: "Inspect effective values"},
		},
	})
	if len(body) != 1 {
		t.Fatalf("buildScreenSelectBody() len = %d, want 1", len(body))
	}
	if body[0] != "1. Show resolved config - Inspect effective values" {
		t.Fatalf("buildScreenSelectBody()[0] = %q", body[0])
	}
}

func TestBuildSelectScreenPagePlacesContextBeforeOptions(t *testing.T) {
	page := buildSelectScreenPage(
		"orxtr — workspace setup",
		"Choose config layer",
		[]string{
			"1. Global - Apply to ~/.orxtr/config.toml",
			"2. Workspace - Apply to .orxtr/config.toml",
		},
		"Config edit",
		[]string{"stage: choose layer", "next: select a save layer"},
		"Result",
		[]string{"saved successfully"},
		[]string{"Enter a number, label, or value."},
		80,
	)
	text := strings.Join(page, "\n")
	if strings.Index(text, "Config edit") > strings.Index(text, "Choose config layer") {
		t.Fatalf("context rendered after options:\n%s", text)
	}
	if strings.Index(text, "Choose config layer") > strings.Index(text, "Result") {
		t.Fatalf("options rendered after result:\n%s", text)
	}
	if strings.Index(text, "Result") > strings.Index(text, "Enter a number, label, or value.") {
		t.Fatalf("result rendered after input:\n%s", text)
	}
	if strings.Index(text, "Config edit") > strings.Index(text, "Result") {
		t.Fatalf("context rendered after result:\n%s", text)
	}
	if strings.Contains(text, "\nInput\n") {
		t.Fatalf("buildSelectScreenPage() rendered footer heading:\n%s", text)
	}
	if !strings.Contains(text, "saved successfully\n\n  Enter a number, label, or value.") {
		t.Fatalf("buildSelectScreenPage() should leave a blank line before footer:\n%s", text)
	}
}

func TestBuildScreenInteractivePageSuppressesDuplicateBodyHeading(t *testing.T) {
	page := buildScreenInteractivePage(screenInteractivePage{
		Title:     "Mission",
		BodyTitle: "mission",
		BodyLines: []string{"1. New", "2. Start"},
	}, 60)
	text := strings.Join(page, "\n")
	if strings.Count(text, "\nMission\n") != 0 {
		t.Fatalf("buildScreenInteractivePage() duplicated body heading:\n%s", text)
	}
	if strings.Contains(text, "\nmission\n-------") {
		t.Fatalf("buildScreenInteractivePage() rendered duplicate body underline:\n%s", text)
	}
}

func TestBuildScreenInteractivePageSuppressesDuplicateBodyHeadingWithSubtitle(t *testing.T) {
	page := buildScreenInteractivePage(screenInteractivePage{
		Title:     "Mission",
		Subtitle:  "setup",
		BodyTitle: "mission",
		BodyLines: []string{"1. New", "2. Start"},
	}, 60)
	text := strings.Join(page, "\n")
	if strings.Contains(text, "\nmission\n-------") || strings.Contains(text, "\nMission\n-------") {
		t.Fatalf("buildScreenInteractivePage() rendered duplicate body heading with subtitle:\n%s", text)
	}
}

func TestBuildSelectScreenPageSuppressesDuplicateBodyHeading(t *testing.T) {
	page := buildSelectScreenPage(
		"orxtr",
		"orxtr",
		[]string{"1. Mission", "2. Config"},
		"",
		nil,
		"",
		nil,
		[]string{"↑↓ move · Enter select · Esc cancel"},
		80,
	)
	text := strings.Join(page, "\n")
	if strings.Contains(text, "\norxtr\n-----") {
		t.Fatalf("buildSelectScreenPage() rendered duplicate body heading:\n%s", text)
	}
}

func TestConfigEditProgressSummaryIncludesAreaLayerPathAndSelections(t *testing.T) {
	view := configEditProgressSummary("common", "", configEditOptions{
		Layer:                          "workspace",
		DefaultProvider:                "codex",
		DefaultRuleSet:                 "repo",
		ContextMode:                    "minimal",
		AllowNativeProjectInstructions: "warn",
	}, "/tmp/workspace")
	if view.Title != "Config edit" {
		t.Fatalf("configEditProgressSummary().Title = %q", view.Title)
	}
	text := strings.Join(view.Lines, "\n")
	for _, want := range []string{
		"Config edit > Common defaults > Workspace > Review",
		"Layer: Workspace",
		"File: /tmp/workspace/.orxtr/config.toml",
		"Default provider (default_provider): codex",
		"Default rule set (default_rule_set): repo",
		"Context mode (context_mode): minimal",
		"Native project instructions (allow_native_project_instructions): warn",
	} {
		if !strings.Contains(text, want) {
			t.Fatalf("configEditProgressSummary() missing %q:\n%s", want, text)
		}
	}
	for _, unwanted := range []string{"stage:", "next:", "area:"} {
		if strings.Contains(text, unwanted) {
			t.Fatalf("configEditProgressSummary() should not include %q:\n%s", unwanted, text)
		}
	}
}

func TestConfigEditProgressSummaryIncludesProviderModel(t *testing.T) {
	view := configEditProgressSummary("provider", "codex", configEditOptions{
		Layer:         "workspace",
		ProviderModel: "gpt-5.4-mini",
	}, "/tmp/workspace")
	text := strings.Join(view.Lines, "\n")
	for _, want := range []string{
		"Config edit > Provider > Workspace > codex > Effort (providers.codex.effort)",
		"Provider: codex",
		"Model (providers.codex.model): gpt-5.4-mini",
	} {
		if !strings.Contains(text, want) {
			t.Fatalf("configEditProgressSummary(provider) missing %q:\n%s", want, text)
		}
	}
}

func TestConfigEditProgressSummaryIncludesProviderEffort(t *testing.T) {
	view := configEditProgressSummary("provider", "claude", configEditOptions{
		Layer:          "workspace",
		ProviderModel:  "claude-sonnet-4-6",
		ProviderEffort: "max",
	}, "/tmp/workspace")
	text := strings.Join(view.Lines, "\n")
	for _, want := range []string{
		"Provider: claude",
		"Model (providers.claude.model): claude-sonnet-4-6",
		"Effort (providers.claude.effort): max",
	} {
		if !strings.Contains(text, want) {
			t.Fatalf("configEditProgressSummary(provider effort) missing %q:\n%s", want, text)
		}
	}
}

func TestConfigEditProgressSummaryIncludesRuntimeValues(t *testing.T) {
	view := configEditProgressSummary("runtime", "", configEditOptions{
		Layer:              "workspace",
		StallTimeout:       "120",
		StallRecoveryGrace: "45",
		RunTimeout:         "0",
		HeartbeatInterval:  "2",
		RetentionDays:      "14",
	}, "/tmp/workspace")
	text := strings.Join(view.Lines, "\n")
	for _, want := range []string{
		"Config edit > Runtime > Workspace > Review",
		"Stall timeout (seconds) (stall_timeout_seconds): 120",
		"Stall recovery grace (seconds) (stall_recovery_grace_seconds): 45",
		"Run timeout (seconds) (run_timeout_seconds): 0",
		"Heartbeat interval (seconds) (heartbeat_interval_seconds): 2",
		"Retention days (retention_days): 14",
	} {
		if !strings.Contains(text, want) {
			t.Fatalf("configEditProgressSummary(runtime) missing %q:\n%s", want, text)
		}
	}
}

func TestConfigRuntimeTextViewLabelsRunTimeoutSpecialCase(t *testing.T) {
	view := configRuntimeTextView("run_timeout_seconds", "0")
	if view.Label != "Run timeout (seconds, 0 to disable)" {
		t.Fatalf("configRuntimeTextView().Label = %q", view.Label)
	}
	if view.Default != "0" || !view.AllowBack {
		t.Fatalf("configRuntimeTextView() = %+v", view)
	}
}

func TestProviderModelOptionsIncludeManualEntry(t *testing.T) {
	options := providerModelOptions(ProviderCodex, true)
	values := make([]string, 0, len(options))
	for _, option := range options {
		values = append(values, option.Value)
	}
	text := strings.Join(values, ",")
	for _, want := range []string{providerSettingUseDefault, "gpt-5.4-mini", providerSettingSkip} {
		if !strings.Contains(text, want) {
			t.Fatalf("providerModelOptions() missing %q: %v", want, values)
		}
	}
	if options[0].Desc != "" {
		t.Fatalf("providerModelOptions()[0].Desc = %q, want empty", options[0].Desc)
	}
	if strings.Contains(text, providerSettingManual) {
		t.Fatalf("providerModelOptions() should not include manual entry: %v", values)
	}
	if options[len(options)-1].Desc != "" {
		t.Fatalf("providerModelOptions() skip desc = %q, want empty", options[len(options)-1].Desc)
	}
}

func TestConfigEditProgressSummaryShowsConcreteModelSelection(t *testing.T) {
	view := configEditProgressSummary("provider", "codex", configEditOptions{
		Layer:          "workspace",
		ProviderModel:  "gpt-5.4-mini",
		ProviderEffort: "medium",
	}, "/tmp/workspace")
	text := strings.Join(view.Lines, "\n")
	for _, want := range []string{
		"Model (providers.codex.model): gpt-5.4-mini",
		"Effort (providers.codex.effort): medium",
	} {
		if !strings.Contains(text, want) {
			t.Fatalf("configEditProgressSummary(concrete) missing %q:\n%s", want, text)
		}
	}
}

func TestSummarizeConfigFieldChangeHandlesEmptyBefore(t *testing.T) {
	line := summarizeConfigFieldChange("evaluator.model", "", "gpt-5.4")
	if !strings.Contains(line, "(not set) -> gpt-5.4") {
		t.Fatalf("summarizeConfigFieldChange() empty before = %q", line)
	}
	if !strings.Contains(line, "Evaluator model") {
		t.Fatalf("summarizeConfigFieldChange() missing human label: %q", line)
	}

	line = summarizeConfigFieldChange("evaluator.model", "gpt-5.4", "")
	if !strings.Contains(line, "gpt-5.4 -> (not set)") {
		t.Fatalf("summarizeConfigFieldChange() empty after = %q", line)
	}

	line = summarizeConfigFieldChange("evaluator.model", "", "")
	if line != "" {
		t.Fatalf("summarizeConfigFieldChange() same empty = %q, want empty", line)
	}

	line = summarizeConfigFieldChange("evaluator.effort", "high", "medium")
	if strings.Contains(line, "(not set)") {
		t.Fatalf("summarizeConfigFieldChange() normal change should not contain '(not set)': %q", line)
	}
	if !strings.Contains(line, "high -> medium") {
		t.Fatalf("summarizeConfigFieldChange() normal change = %q", line)
	}
}

func TestEvaluatorModelOptionsReturnsCatalogModels(t *testing.T) {
	options := evaluatorModelOptions("codex")
	if len(options) == 0 {
		t.Fatal("evaluatorModelOptions() returned no options")
	}
	if options[0].Label != "Provider default" || options[0].Desc != "" {
		t.Fatalf("evaluatorModelOptions()[0] = %#v", options[0])
	}
	for _, opt := range options[1:] {
		if opt.Desc != "" {
			t.Fatalf("evaluatorModelOptions() option should have no description: %#v", opt)
		}
	}
	if options[1].Value != "gpt-5.4-mini" {
		t.Fatalf("evaluatorModelOptions()[1].Value = %q, want gpt-5.4-mini", options[1].Value)
	}
}

func TestBoolOptionsOmitsWriteDescriptions(t *testing.T) {
	options := boolOptions("Enabled", "Disabled")
	if len(options) != 2 {
		t.Fatalf("boolOptions() len = %d, want 2", len(options))
	}
	for i, option := range options {
		if option.Desc != "" {
			t.Fatalf("boolOptions()[%d].Desc = %q, want empty", i, option.Desc)
		}
	}
}

func TestConfigAllowOutsideGitOptionsDoNotExposeWriteTrue(t *testing.T) {
	for _, opt := range configAllowOutsideGitOptions() {
		if strings.Contains(opt.Desc, "Write true") || strings.Contains(opt.Desc, "Write false") {
			t.Fatalf("configAllowOutsideGitOptions() option %q has implementation-detail Desc: %q", opt.Label, opt.Desc)
		}
	}
}

func TestAskInteractiveSummaryExplainsOneOffFlow(t *testing.T) {
	title, lines := askInteractiveSummary("", "", "", "")
	if title != "Legacy run" {
		t.Fatalf("askInteractiveSummary().Title = %q", title)
	}
	text := strings.Join(lines, "\n")
	for _, want := range []string{
		"one-off task outside the phased mission workflow",
		"Choose the provider for this run.",
	} {
		if !strings.Contains(text, want) {
			t.Fatalf("askInteractiveSummary() missing %q:\n%s", want, text)
		}
	}
	for _, unwanted := range []string{"flow:", "stage:", "next:"} {
		if strings.Contains(text, unwanted) {
			t.Fatalf("askInteractiveSummary() should not include %q:\n%s", unwanted, text)
		}
	}
}

func TestMissionInitProgressSummaryExplainsGeneratedPlan(t *testing.T) {
	view := missionInitProgressSummary(2, "mission.toml", "Ship TUI polish", "", false, 0, 0, "", 0, false, "")
	if view.Title != "New mission" {
		t.Fatalf("missionInitProgressSummary().Title = %q, want %q", view.Title, "New mission")
	}
	text := strings.Join(view.Lines, "\n")
	for _, want := range []string{
		"generate a phased mission plan",
		"Goal: Ship TUI polish",
		"Choose a template for the mission.",
	} {
		if !strings.Contains(text, want) {
			t.Fatalf("missionInitProgressSummary() missing %q:\n%s", want, text)
		}
	}
	for _, unwanted := range []string{"flow:", "stage:", "next:"} {
		if strings.Contains(text, unwanted) {
			t.Fatalf("missionInitProgressSummary() should not include %q:\n%s", unwanted, text)
		}
	}
}

func TestMissionInitProgressSummaryIncludesQuotaReview(t *testing.T) {
	view := missionInitProgressSummary(99, "mission.toml", "Ship TUI polish", "phased", true, 20, 10, schema.QuotaThresholdActionPauseAtBoundary, 0, false, "")
	text := strings.Join(view.Lines, "\n")
	for _, want := range []string{
		"Ready to generate the mission.",
		"Quota guardrail: enabled",
		"Session quota threshold: 20%",
		"Weekly quota threshold: 10%",
		"Quota action: pause_at_boundary",
	} {
		if !strings.Contains(text, want) {
			t.Fatalf("missionInitProgressSummary() missing %q:\n%s", want, text)
		}
	}
}

func TestMissionInitProgressSummaryExplainsGoalBreakdown(t *testing.T) {
	view := missionInitProgressSummary(1, "mission.toml", "", "", false, 0, 0, "", 0, false, "")
	text := strings.Join(view.Lines, "\n")
	for _, want := range []string{
		"Mission file: mission.toml",
		"Describe what you want to accomplish. orxtr will break this into phases.",
	} {
		if !strings.Contains(text, want) {
			t.Fatalf("missionInitProgressSummary() missing %q:\n%s", want, text)
		}
	}
}

func TestMissionInitTemplateOptionsDescribeWorkflow(t *testing.T) {
	options := missionInitTemplateOptions()
	if len(options) != 2 {
		t.Fatalf("len(missionInitTemplateOptions()) = %d, want 2", len(options))
	}
	if options[0].Label != "phased" || options[0].Desc != "Plan, implement, check, review, fix, integrate" {
		t.Fatalf("missionInitTemplateOptions()[0] = %#v", options[0])
	}
	if options[1].Label != "phased-test" || options[1].Desc != "Test-focused plan, implement, check, review cycle" {
		t.Fatalf("missionInitTemplateOptions()[1] = %#v", options[1])
	}
}

func TestScreenTextRawShowsDefaultHintWhenEmpty(t *testing.T) {
	view := interactiveTextPromptView{Label: "Mission file", Default: "mission.toml"}
	current := []rune{}

	var line string
	if len(current) == 0 && strings.TrimSpace(view.Default) != "" {
		line = "Value: (empty — Enter to use default)"
	} else {
		line = "Value: " + renderScreenTextValue(current, 0, 64)
	}
	if !strings.Contains(line, "Enter to use default") {
		t.Fatalf("empty value with default should show hint, got: %q", line)
	}

	current = []rune("custom.toml")
	if len(current) == 0 && strings.TrimSpace(view.Default) != "" {
		line = "Value: (empty — Enter to use default)"
	} else {
		line = "Value: " + renderScreenTextValue(current, len(current), 64)
	}
	if strings.Contains(line, "Enter to use default") {
		t.Fatalf("non-empty value should not show hint, got: %q", line)
	}
	if !strings.Contains(line, "custom.toml") {
		t.Fatalf("non-empty value should show typed text, got: %q", line)
	}
}

func TestMissionStartProgressSummaryExplainsDetachedAndIsolation(t *testing.T) {
	view := missionStartProgressSummary(2, "/tmp/workspace/mission.toml", true, "", "", 0, false, "")
	text := strings.Join(view.Lines, "\n")
	for _, want := range []string{
		"validation and any requested guardrail updates",
		"Choose the isolation mode for this run.",
		"Detached: yes",
	} {
		if !strings.Contains(text, want) {
			t.Fatalf("missionStartProgressSummary() missing %q:\n%s", want, text)
		}
	}
	for _, unwanted := range []string{"flow:", "stage:", "next:"} {
		if strings.Contains(text, unwanted) {
			t.Fatalf("missionStartProgressSummary() should not include %q:\n%s", unwanted, text)
		}
	}
}

func TestConfigEditPreviewSummaryUsesNaturalReviewCopyAndOutcome(t *testing.T) {
	view := configEditPreviewSummary("workspace", "/tmp/workspace/.orxtr/config.toml", []string{
		"Default provider (default_provider): claude -> codex",
		"Context mode (context_mode): auto -> minimal",
	})
	view.Lines = append(view.Lines, configEditApplyOutcomeLine("common", "", []string{
		"Default provider (default_provider): claude -> codex",
		"Context mode (context_mode): auto -> minimal",
	}))
	text := strings.Join(view.Lines, "\n")
	for _, want := range []string{
		"Review these config changes before applying them.",
		"Layer: Workspace",
		"Changes: 2",
		"This updates Common defaults with 2 settings.",
	} {
		if !strings.Contains(text, want) {
			t.Fatalf("configEditPreviewSummary() missing %q:\n%s", want, text)
		}
	}
	for _, unwanted := range []string{"stage:", "next:"} {
		if strings.Contains(text, unwanted) {
			t.Fatalf("configEditPreviewSummary() should not include %q:\n%s", unwanted, text)
		}
	}
}

func TestConfigHubOptionsExcludeWhereAndDescribeShow(t *testing.T) {
	options := configHubOptions()
	for _, option := range options {
		if option.Value == "where" {
			t.Fatalf("configHubOptions() unexpectedly includes config where: %#v", options)
		}
	}
	if options[0].Value != "show" || options[0].Desc != "View effective settings and their sources" {
		t.Fatalf("configHubOptions()[0] = %#v", options[0])
	}
	foundHook := false
	for _, option := range options {
		if option.Value == "hook" {
			foundHook = true
			if !strings.Contains(option.Desc, "shell integration") {
				t.Fatalf("hook option desc = %q", option.Desc)
			}
		}
	}
	if !foundHook {
		t.Fatalf("configHubOptions() missing hook option: %#v", options)
	}
}

func TestBuildResolvedConfigScreenPageIncludesPrecedenceAndEntries(t *testing.T) {
	page := buildResolvedConfigScreenPage(resolvedConfigTextView{
		Locations: configLocationView{
			Layers: []configLocationLine{
				{Name: "default", State: "applied"},
				{Name: "global", Path: "~/.orxtr/config.toml", State: "inactive"},
			},
		},
		Entries: []resolvedConfigEntry{
			{Key: "default_provider", Value: "codex", Source: "global"},
		},
	})
	text := strings.Join(buildScreenInteractivePage(page, 70), "\n")
	for _, want := range []string{"Resolved config", "Sources", "default built-in defaults", "global ~/.orxtr/config.toml (inactive)", "Effective Config", "default_provider = codex (global)"} {
		if !strings.Contains(text, want) {
			t.Fatalf("buildResolvedConfigScreenPage() missing %q:\n%s", want, text)
		}
	}
}

func TestBuildDoctorScreenPageIncludesSummaryAndChecks(t *testing.T) {
	page := buildDoctorScreenPage(DoctorReport{
		GeneratedAt: "2026-03-31T12:00:00Z",
		Checks: []DoctorCheck{
			{Name: "codex binary", OK: true, Detail: "codex found"},
			{Name: "codex provider", OK: true, Detail: "required codex capabilities are available"},
			{Name: "git workspace", OK: false, Detail: "current directory is not in a git repository", Code: CodeGitRequired},
			{Name: "native instructions", OK: true, Warning: true, Detail: ".claude/AGENTS.md"},
		},
	}, true)
	text := strings.Join(buildScreenInteractivePage(page, 80), "\n")
	for _, want := range []string{
		"Doctor",
		"Overview",
		"Doctor run complete.",
		"Generated at 2026-03-31T12:00:00Z.",
		"Deep preflight is enabled.",
		"It may consume provider usage or premium requests.",
		"OK codex: codex found; required codex capabilities are available",
		"FAIL git workspace: current directory is not in a git repository",
		"[" + CodeGitRequired + "]",
		"WARN native instructions: provider-native files detected outside orxtr sync;",
		"they may override orxtr-managed instructions: .claude/AGENTS.md",
	} {
		if !strings.Contains(text, want) {
			t.Fatalf("buildDoctorScreenPage() missing %q:\n%s", want, text)
		}
	}
	for _, unwanted := range []string{"OK codex binary:", "OK codex provider:"} {
		if strings.Contains(text, unwanted) {
			t.Fatalf("buildDoctorScreenPage() should collapse %q:\n%s", unwanted, text)
		}
	}
	if strings.Contains(text, "generated_at:") {
		t.Fatalf("buildDoctorScreenPage() still uses snake_case summary label:\n%s", text)
	}
	for _, unwanted := range []string{"status: ", "\nClose\n", "\nStatus\n", "\nInput\n"} {
		if strings.Contains(text, unwanted) {
			t.Fatalf("buildDoctorScreenPage() should not include %q:\n%s", unwanted, text)
		}
	}
	for _, unwanted := range []string{"checks:", "passed:", "warnings:", "failures:"} {
		if strings.Contains(text, unwanted) {
			t.Fatalf("buildDoctorScreenPage() should not include count summary %q:\n%s", unwanted, text)
		}
	}
}

func TestRunDoctorInteractivePresentsPage(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	workspaceRoot := filepath.Join(t.TempDir(), "workspace")
	if err := os.MkdirAll(workspaceRoot, 0o700); err != nil {
		t.Fatalf("MkdirAll(): %v", err)
	}
	prevWD, err := os.Getwd()
	if err != nil {
		t.Fatalf("Getwd(): %v", err)
	}
	defer func() { _ = os.Chdir(prevWD) }()
	if err := os.Chdir(workspaceRoot); err != nil {
		t.Fatalf("Chdir(): %v", err)
	}
	binDir := t.TempDir()
	codexPath := writeFakeCodexScript(t, binDir)
	claudePath := writeFakeClaudeScript(t, binDir)
	stateRoot, err := StateRoot()
	if err != nil {
		t.Fatalf("StateRoot(): %v", err)
	}
	if err := os.MkdirAll(stateRoot, 0o700); err != nil {
		t.Fatalf("MkdirAll(stateRoot): %v", err)
	}
	config := strings.Join([]string{
		`default_provider = "codex"`,
		``,
		`[providers.codex]`,
		`command = "` + codexPath + `"`,
		`approval = "never"`,
		`sandbox_inspect = "read-only"`,
		`sandbox_mutate = "workspace-write"`,
		``,
		`[providers.claude]`,
		`command = "` + claudePath + `"`,
		`permission_inspect = "dontAsk"`,
		`permission_mutate = "dontAsk"`,
		`allowed_tools_inspect = ["Read", "Grep", "Glob"]`,
		``,
		`[providers.copilot]`,
		`command = "definitely-not-a-real-copilot-binary"`,
		``,
	}, "\n")
	if err := os.WriteFile(filepath.Join(stateRoot, "config.toml"), []byte(config), 0o600); err != nil {
		t.Fatalf("WriteFile(config): %v", err)
	}

	var stdout bytes.Buffer
	app := NewApp(&stdout, &bytes.Buffer{})
	app.missionReviewTTY = func() bool { return true }
	session := &stubPageInteractiveSession{}
	app.interactiveSessionFactory = func(*App) interactiveSession {
		return session
	}

	if code := app.runDoctor(context.Background(), nil); code != 0 {
		t.Fatalf("runDoctor() code = %d, want 0", code)
	}
	if len(session.presented) != 1 {
		t.Fatalf("presented pages = %d, want 1", len(session.presented))
	}
	if session.presented[0].Title != "Doctor" {
		t.Fatalf("presented page title = %q, want Doctor", session.presented[0].Title)
	}
	if stdout.Len() != 0 {
		t.Fatalf("doctor should present page instead of writing plain text:\n%s", stdout.String())
	}
}

func TestRunDoctorInteractiveRendersRunningPageBeforeFinalReport(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	workspaceRoot := filepath.Join(t.TempDir(), "workspace")
	if err := os.MkdirAll(workspaceRoot, 0o700); err != nil {
		t.Fatalf("MkdirAll(): %v", err)
	}
	prevWD, err := os.Getwd()
	if err != nil {
		t.Fatalf("Getwd(): %v", err)
	}
	defer func() { _ = os.Chdir(prevWD) }()
	if err := os.Chdir(workspaceRoot); err != nil {
		t.Fatalf("Chdir(): %v", err)
	}
	binDir := t.TempDir()
	codexPath := writeFakeCodexScript(t, binDir)
	claudePath := writeFakeClaudeScript(t, binDir)
	stateRoot, err := StateRoot()
	if err != nil {
		t.Fatalf("StateRoot(): %v", err)
	}
	if err := os.MkdirAll(stateRoot, 0o700); err != nil {
		t.Fatalf("MkdirAll(stateRoot): %v", err)
	}
	config := strings.Join([]string{
		`default_provider = "codex"`,
		``,
		`[providers.codex]`,
		`command = "` + codexPath + `"`,
		`approval = "never"`,
		`sandbox_inspect = "read-only"`,
		`sandbox_mutate = "workspace-write"`,
		``,
		`[providers.claude]`,
		`command = "` + claudePath + `"`,
		`permission_inspect = "dontAsk"`,
		`permission_mutate = "dontAsk"`,
		`allowed_tools_inspect = ["Read", "Grep", "Glob"]`,
		``,
		`[providers.copilot]`,
		`command = "definitely-not-a-real-copilot-binary"`,
		``,
	}, "\n")
	if err := os.WriteFile(filepath.Join(stateRoot, "config.toml"), []byte(config), 0o600); err != nil {
		t.Fatalf("WriteFile(config): %v", err)
	}

	var stdout bytes.Buffer
	app := NewApp(&stdout, &bytes.Buffer{})
	app.missionReviewTTY = func() bool { return true }
	session := &stubDoctorInteractiveSession{}
	app.interactiveSessionFactory = func(*App) interactiveSession {
		return session
	}

	if code := app.runDoctor(context.Background(), nil); code != 0 {
		t.Fatalf("runDoctor() code = %d, want 0", code)
	}
	if len(session.rendered) != 1 {
		t.Fatalf("rendered pages = %d, want 1", len(session.rendered))
	}
	if got := strings.Join(session.rendered[0].SummaryLines, "\n"); !strings.Contains(got, "Doctor is running.") {
		t.Fatalf("running page summary = %q, want running status", got)
	}
	if len(session.presented) != 1 {
		t.Fatalf("presented pages = %d, want 1", len(session.presented))
	}
	if got := strings.Join(session.presented[0].SummaryLines, "\n"); !strings.Contains(got, "Doctor run complete.") {
		t.Fatalf("final page summary = %q, want complete status", got)
	}
	if stdout.Len() != 0 {
		t.Fatalf("doctor should present page instead of writing plain text:\n%s", stdout.String())
	}
}

func TestBuildDoctorRunningPageDeepIncludesUsageWarning(t *testing.T) {
	page := buildDoctorRunningPage(true)
	text := strings.Join(buildScreenInteractivePage(page, 80), "\n")
	for _, want := range []string{
		"Deep preflight is enabled.",
		"It may consume provider usage or premium requests.",
		"Running deep provider preflight checks now.",
		"This may consume provider usage or premium requests.",
	} {
		if !strings.Contains(text, want) {
			t.Fatalf("buildDoctorRunningPage(true) missing %q:\n%s", want, text)
		}
	}
}

func TestBuildMissionRunListTextViewIncludesPhaseLabelAndMeta(t *testing.T) {
	view := buildMissionRunListTextView([]missionRunListItem{
		{
			MissionRun: &MissionRun{
				MissionRunID:    "mr_123",
				Label:           "mission#1",
				Status:          MissionRunPausedFailure,
				UpdatedAt:       time.Now().Add(-2 * time.Minute).UTC().Format(time.RFC3339),
				MissionPath:     "/tmp/workspace/mission.toml",
				CurrentPhase:    1,
				TargetBranch:    "main",
				CandidateBranch: "feature/x",
				Phases: []PhaseStatus{
					{Name: "plan"},
					{Name: "check"},
				},
			},
			ExecutionWorktreeState: "retained",
			ExecutionProvider:      ProviderCodex,
			ExecutionModel:         "gpt-5.4-mini",
			ExecutionEffort:        "high",
		},
	}, true)
	if view.Empty {
		t.Fatalf("buildMissionRunListTextView().Empty = true")
	}
	if len(view.Rows) != 1 {
		t.Fatalf("buildMissionRunListTextView().Rows len = %d, want 1", len(view.Rows))
	}
	row := view.Rows[0]
	if row.Status != "Paused - Failure" {
		t.Fatalf("row.Status = %q", row.Status)
	}
	if !strings.Contains(row.Phase, "2/2 check") {
		t.Fatalf("row.Phase = %q", row.Phase)
	}
	if row.Label != "mission#1" {
		t.Fatalf("row.Label = %q", row.Label)
	}
	meta := strings.Join(row.Meta, " | ")
	for _, want := range []string{"provider: codex", "model: gpt-5.4-mini", "effort: high", "target: main", "candidate: feature/x", "worktree: retained"} {
		if !strings.Contains(meta, want) {
			t.Fatalf("row.Meta missing %q: %s", want, meta)
		}
	}
}

func TestBuildMissionRunListScreenPageIncludesRowsAndCount(t *testing.T) {
	page := buildMissionRunListScreenPage(missionRunListTextView{
		Rows: []missionRunListTextRow{
			{
				Label:    "mission#1",
				Elapsed:  "2m",
				Status:   "Paused - Failure",
				Phase:    "2/2 check",
				Provider: "codex/gpt-5.4-mini",
				Meta:     []string{"target: main", "worktree: retained"},
			},
		},
	}, true)
	text := strings.Join(buildScreenInteractivePage(page, 80), "\n")
	for _, want := range []string{"Mission list", "Overview", "count: 1", "Mission runs", "mission#1", "2m", "Paused - Failure", "target: main"} {
		if !strings.Contains(text, want) {
			t.Fatalf("buildMissionRunListScreenPage() missing %q:\n%s", want, text)
		}
	}
}

func TestBuildRunListTextViewIncludesStatusAndMeta(t *testing.T) {
	view := buildRunListTextView([]RunEnvelope{
		{
			RunID:           "run_1234567890",
			UpdatedAt:       time.Now().Add(-1 * time.Minute).UTC().Format(time.RFC3339),
			RuntimeState:    RuntimeCompleted,
			TaskState:       TaskDone,
			Provider:        "codex",
			Model:           "gpt-5.4-mini",
			Mode:            ModeMutate,
			Effort:          "high",
			MissionPath:     "/tmp/workspace/mission.toml",
			ContinueOfRunID: "run_prev",
		},
	}, false)
	if view.Empty {
		t.Fatalf("buildRunListTextView().Empty = true")
	}
	if len(view.Rows) != 1 {
		t.Fatalf("buildRunListTextView().Rows len = %d, want 1", len(view.Rows))
	}
	row := view.Rows[0]
	if row.Status != "Done" {
		t.Fatalf("row.Status = %q", row.Status)
	}
	if row.Provider != "codex/gpt-5.4-mini" {
		t.Fatalf("row.Provider = %q", row.Provider)
	}
	if row.Mode != "mutate:high" {
		t.Fatalf("row.Mode = %q", row.Mode)
	}
	meta := strings.Join(row.Meta, " | ")
	for _, want := range []string{"mission: /tmp/workspace/mission.toml", "continue of: run_prev"} {
		if !strings.Contains(meta, want) {
			t.Fatalf("row.Meta missing %q: %s", want, meta)
		}
	}
}

func TestBuildRunListScreenPageIncludesRowsAndCount(t *testing.T) {
	page := buildRunListScreenPage(runListTextView{
		Rows: []runListTextRow{{
			Age: "1m", ID: "run_1234", Status: "Done", State: "completed/done", Provider: "codex", Mode: "mutate", Meta: []string{"mission: /tmp/workspace/mission.toml"},
		}},
	})
	text := strings.Join(buildScreenInteractivePage(page, 80), "\n")
	for _, want := range []string{"Runs", "Overview", "count: 1", "Run list", "run_1234", "mission: /tmp/workspace/mission.toml"} {
		if !strings.Contains(text, want) {
			t.Fatalf("buildRunListScreenPage() missing %q:\n%s", want, text)
		}
	}
}

func TestRenderRunsTextSummarizesCombinedProviderAndModeColumns(t *testing.T) {
	var stdout bytes.Buffer
	app := NewApp(&stdout, &bytes.Buffer{})
	app.renderRuns([]RunEnvelope{{
		RunID:        "run_1234567890",
		UpdatedAt:    time.Now().Add(-1 * time.Minute).UTC().Format(time.RFC3339),
		RuntimeState: RuntimeCompleted,
		TaskState:    TaskDone,
		Provider:     "codex",
		Model:        "gpt-5.4-super-long-model-name",
		Mode:         ModeMutate,
		Effort:       "extremely-long-effort-name",
	}}, false, false)
	text := stdout.String()
	for _, want := range []string{"PROVIDER", "MODE", "codex/gpt-5...", "mutate:ex..."} {
		if !strings.Contains(text, want) {
			t.Fatalf("renderRuns() missing %q:\n%s", want, text)
		}
	}
}

func TestBuildRunStatusScreenPageIncludesSummaryAndDetails(t *testing.T) {
	page := buildRunStatusScreenPage(RunEnvelope{
		RunID:        "run_123",
		Provider:     "codex",
		Mode:         ModeInspect,
		RuntimeState: RuntimeRunning,
		TaskState:    TaskInProgress,
		Model:        "gpt-5.4",
		ModelSource:  "observed",
		Effort:       "medium",
		EffortSource: "observed",
		MissionPath:  "/tmp/workspace/mission.toml",
		UpdatedAt:    "2026-03-30T00:00:00Z",
		WorkspaceID:  "ws_1",
	}, 3, 2)
	text := strings.Join(buildScreenInteractivePage(page, 80), "\n")
	for _, want := range []string{"Run status", "Run", "run: run_123", "mission: /tmp/workspace/mission.toml", "Details", "chain_runs: 3", "decisions: 2"} {
		if !strings.Contains(text, want) {
			t.Fatalf("buildRunStatusScreenPage() missing %q:\n%s", want, text)
		}
	}
}

func TestBuildRunShowScreenPageIncludesChainMissionAndArtifacts(t *testing.T) {
	page := buildRunShowScreenPage(
		RunEnvelope{
			RunID:        "run_123",
			Provider:     "codex",
			Mode:         ModeMutate,
			RuntimeState: RuntimeCompleted,
			TaskState:    TaskDone,
			Model:        "gpt-5.4",
			ModelSource:  "observed",
			Effort:       "medium",
			EffortSource: "observed",
			Paths: RunPaths{
				RunDir:          "/tmp/runs/run_123",
				NormalizedEvent: "/tmp/runs/run_123/events.jsonl",
				StderrLog:       "/tmp/runs/run_123/stderr.log",
				ResultJSON:      "/tmp/runs/run_123/result.json",
			},
		},
		[]*RunRecord{{RunID: "run_123", RuntimeState: RuntimeCompleted, TaskState: TaskDone}},
		&MissionRun{MissionPath: "/tmp/workspace/mission.toml", Status: MissionRunCompleted},
		&Mission{Goal: "Ship feature", Tasks: []string{"A"}, DoneCriteria: []string{"tests"}},
		[]SupervisoryDecision{{Response: "approve", PolicyRef: "policy://latest"}},
		"stderr tail",
	)
	text := strings.Join(buildScreenInteractivePage(page, 90), "\n")
	for _, want := range []string{"Run details", "run: run_123", "mission_goal: Ship feature", "latest_response: approve", "stderr tail", "run_dir: /tmp/runs/run_123"} {
		if !strings.Contains(text, want) {
			t.Fatalf("buildRunShowScreenPage() missing %q:\n%s", want, text)
		}
	}
}

func TestBuildScreenSelectBodyWithCursorMarksSelectedRow(t *testing.T) {
	body := buildScreenSelectBodyWithCursor(interactiveSelectPromptView{
		Options: []interactiveOption{
			{Label: "Mission", Value: "mission", Desc: "phased missions"},
			{Label: "Config", Value: "config", Desc: "workspace defaults"},
		},
	}, 1)
	if len(body) != 2 {
		t.Fatalf("buildScreenSelectBodyWithCursor() len = %d, want 2", len(body))
	}
	if body[0] != "  1. Mission - phased missions" {
		t.Fatalf("buildScreenSelectBodyWithCursor()[0] = %q", body[0])
	}
	if body[1] != "> 2. Config - workspace defaults" {
		t.Fatalf("buildScreenSelectBodyWithCursor()[1] = %q", body[1])
	}
}

func TestBuildScreenSelectBodyWithFilterShowsQueryAndEmptyState(t *testing.T) {
	body := buildScreenSelectBodyWithFilter("Config", nil, 0, "mis")
	if len(body) != 2 {
		t.Fatalf("buildScreenSelectBodyWithFilter() len = %d, want 2", len(body))
	}
	if body[0] != "Filter: mis" || body[1] != "No matching options." {
		t.Fatalf("buildScreenSelectBodyWithFilter() = %#v", body)
	}
}

func TestScreenFooterHelpers(t *testing.T) {
	if got := strings.Join(screenSelectFooter(true, false, true), "\n"); !strings.Contains(got, "↑↓ move") {
		t.Fatalf("screenSelectFooter(true) = %q", got)
	}
	if got := strings.Join(screenSelectFooter(true, false, true), "\n"); !strings.Contains(got, "Esc cancel") {
		t.Fatalf("screenSelectFooter(true, false) = %q", got)
	}
	if got := strings.Join(screenSelectFooter(true, false, true), "\n"); !strings.Contains(got, "type to filter") {
		t.Fatalf("screenSelectFooter(true) missing filter hint: %q", got)
	}
	if got := strings.Join(screenSelectFooter(true, false, false), "\n"); strings.Contains(got, "type to filter") {
		t.Fatalf("screenSelectFooter(true, false, false) unexpectedly shows filter hint: %q", got)
	}
	if got := strings.Join(screenSelectFooter(false, false, false), "\n"); !strings.Contains(got, "Type 'cancel' or 'q'") {
		t.Fatalf("screenSelectFooter(false) = %q", got)
	}
	if got := strings.Join(screenSelectFooter(true, true, true), "\n"); !strings.Contains(got, "Esc/← back") {
		t.Fatalf("screenSelectFooter(true, true) = %q", got)
	}
	if got := strings.Join(screenSelectFooter(false, true, false), "\n"); !strings.Contains(got, "Type 'back' to go back") || !strings.Contains(got, "'q'") {
		t.Fatalf("screenSelectFooter(false, true) = %q", got)
	}
	if got := strings.Join(screenTextFooter(interactiveTextPromptView{Default: "main"}, false), "\n"); !strings.Contains(got, "Default: main") {
		t.Fatalf("screenTextFooter(default) = %q", got)
	}
	if got := strings.Join(screenTextFooter(interactiveTextPromptView{AllowBack: true}, false), "\n"); !strings.Contains(got, "Type 'back' to go back") {
		t.Fatalf("screenTextFooter(back) = %q", got)
	}
	if got := strings.Join(screenConfirmFooter("[Y/n]", true), "\n"); !strings.Contains(got, "Press Esc to cancel") {
		t.Fatalf("screenConfirmFooter(raw) = %q", got)
	}
	if got := strings.Join(screenDismissFooter(true), "\n"); !strings.Contains(got, "Esc") {
		t.Fatalf("screenDismissFooter(true) = %q", got)
	}
	if got := strings.Join(screenDismissFooter(false), "\n"); !strings.Contains(got, "type 'close'") {
		t.Fatalf("screenDismissFooter(false) = %q", got)
	}
}

func TestCompactInteractiveSessionTextDoesNotDuplicateDefaultLine(t *testing.T) {
	var stdout bytes.Buffer
	session := &compactInteractiveSession{
		app:    &App{stdout: &stdout},
		reader: bufio.NewReader(strings.NewReader("\n")),
	}
	value, ok, err := session.Text(interactiveTextPromptView{Label: "Stall timeout (seconds)", Default: "90"})
	if err != nil {
		t.Fatalf("Text() error = %v", err)
	}
	if !ok || value != "90" {
		t.Fatalf("Text() = %q, %v; want 90, true", value, ok)
	}
	text := stdout.String()
	if strings.Contains(text, "\ndefault: 90\n") {
		t.Fatalf("Text() rendered duplicate lowercase default line:\n%s", text)
	}
	if !strings.Contains(text, "Default: 90") {
		t.Fatalf("Text() missing footer default:\n%s", text)
	}
}

func TestReadScreenSelectInputRecognizesFilterKeys(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want screenSelectInputKind
		rune rune
	}{
		{name: "insert", in: "m", want: screenSelectInputInsert, rune: 'm'},
		{name: "j insert", in: "j", want: screenSelectInputInsert, rune: 'j'},
		{name: "k insert", in: "k", want: screenSelectInputInsert, rune: 'k'},
		{name: "unicode insert", in: "あ", want: screenSelectInputInsert, rune: 'あ'},
		{name: "backspace", in: "\x7f", want: screenSelectInputBackspace},
		{name: "back", in: "\x1b[D", want: screenSelectInputBack},
		{name: "back ss3", in: "\x1bOD", want: screenSelectInputBack},
		{name: "esc back-or-cancel", in: "\x1b", want: screenSelectInputEscape},
		{name: "up", in: "\x1b[A", want: screenSelectInputUp},
		{name: "up ss3", in: "\x1bOA", want: screenSelectInputUp},
		{name: "submit", in: "\r", want: screenSelectInputSubmit},
		{name: "q cancel", in: "q", want: screenSelectInputCancel},
		{name: "ctrl-c cancel", in: "\x03", want: screenSelectInputCancel},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := readScreenSelectInput(testInteractiveInput(tt.in))
			if err != nil {
				t.Fatalf("readScreenSelectInput() error = %v", err)
			}
			if got.Kind != tt.want {
				t.Fatalf("readScreenSelectInput().Kind = %v, want %v", got.Kind, tt.want)
			}
			if got.Rune != tt.rune {
				t.Fatalf("readScreenSelectInput().Rune = %q, want %q", got.Rune, tt.rune)
			}
		})
	}
}

func TestRunInteractiveSelectLineAcceptsCancelKeyword(t *testing.T) {
	value, ok, err := runInteractiveSelectLine(
		bufio.NewReader(strings.NewReader("cancel\n")),
		interactiveSelectPromptView{
			Label: "Provider",
			Options: []interactiveOption{
				{Label: "codex", Value: "codex"},
			},
		},
		func() {},
		func() {},
		func() {},
	)
	if err != nil {
		t.Fatalf("runInteractiveSelectLine() error = %v", err)
	}
	if ok || value != "" {
		t.Fatalf("runInteractiveSelectLine() = %q, %v; want empty, false", value, ok)
	}
}

func TestRunInteractiveSelectLineAcceptsQAndQuitAliases(t *testing.T) {
	for _, input := range []string{"q\n", "quit\n", "close\n", "exit\n"} {
		value, ok, err := runInteractiveSelectLine(
			bufio.NewReader(strings.NewReader(input)),
			interactiveSelectPromptView{
				Label: "Provider",
				Options: []interactiveOption{
					{Label: "codex", Value: "codex"},
				},
			},
			func() {},
			func() {},
			func() {},
		)
		if err != nil {
			t.Fatalf("runInteractiveSelectLine(%q) error = %v", strings.TrimSpace(input), err)
		}
		if ok || value != "" {
			t.Fatalf("runInteractiveSelectLine(%q) = %q, %v; want empty, false", strings.TrimSpace(input), value, ok)
		}
	}
}

func TestRunInteractiveTextLineAcceptsCancelKeyword(t *testing.T) {
	value, ok, err := runInteractiveTextLine(
		bufio.NewReader(strings.NewReader("cancel\n")),
		interactiveTextPromptView{Label: "Prompt", AllowEmpty: false},
		func() {},
		func() {},
		func() {},
	)
	if err != nil {
		t.Fatalf("runInteractiveTextLine() error = %v", err)
	}
	if ok || value != "" {
		t.Fatalf("runInteractiveTextLine() = %q, %v; want empty, false", value, ok)
	}
}

func TestRunInteractiveTextLineAcceptsBackKeyword(t *testing.T) {
	value, ok, err := runInteractiveTextLine(
		bufio.NewReader(strings.NewReader("back\n")),
		interactiveTextPromptView{Label: "Prompt", AllowEmpty: false, AllowBack: true},
		func() {},
		func() {},
		func() {},
	)
	if err != nil {
		t.Fatalf("runInteractiveTextLine() error = %v", err)
	}
	if !ok || value != interactiveBackValue {
		t.Fatalf("runInteractiveTextLine() = %q, %v; want interactiveBackValue, true", value, ok)
	}
}

func TestScreenSelectRawBackspaceClearsFilterWithoutGoingBack(t *testing.T) {
	var stdout bytes.Buffer
	session := &screenInteractiveSession{
		app: &App{stdout: &stdout},
	}
	got, ok, err := session.selectRaw(
		interactiveSelectPromptView{
			Label: "Mode",
			Options: []interactiveOption{
				{Label: "inspect", Value: "inspect"},
				{Label: "mutate", Value: "mutate"},
			},
			AllowBack: true,
		},
		testInteractiveInput("m\x7f\r"),
		nil,
	)
	if err != nil {
		t.Fatalf("selectRaw() error = %v", err)
	}
	if !ok {
		t.Fatalf("selectRaw() ok = false, want true")
	}
	if got != "inspect" {
		t.Fatalf("selectRaw() = %q, want inspect", got)
	}
}

func TestScreenSelectRawEscReturnsBackWhenAllowed(t *testing.T) {
	var stdout bytes.Buffer
	session := &screenInteractiveSession{app: &App{stdout: &stdout}}
	got, ok, err := session.selectRaw(
		interactiveSelectPromptView{
			Label: "Mode",
			Options: []interactiveOption{
				{Label: "inspect", Value: "inspect"},
				{Label: "mutate", Value: "mutate"},
			},
			AllowBack: true,
		},
		testInteractiveInput("\x1b"),
		nil,
	)
	if err != nil {
		t.Fatalf("selectRaw() error = %v", err)
	}
	if !ok || got != interactiveBackValue {
		t.Fatalf("selectRaw() = %q, %v; want back, true", got, ok)
	}
}

func TestScreenSelectRawEscCancelsWhenBackDisabled(t *testing.T) {
	var stdout bytes.Buffer
	session := &screenInteractiveSession{app: &App{stdout: &stdout}}
	got, ok, err := session.selectRaw(
		interactiveSelectPromptView{
			Label: "Provider",
			Options: []interactiveOption{
				{Label: "codex", Value: "codex"},
				{Label: "claude", Value: "claude"},
			},
		},
		testInteractiveInput("\x1b"),
		nil,
	)
	if err != nil {
		t.Fatalf("selectRaw() error = %v", err)
	}
	if ok || got != "" {
		t.Fatalf("selectRaw() = %q, %v; want empty, false", got, ok)
	}
}

func TestScreenSelectRawLeftArrowReturnsBack(t *testing.T) {
	var stdout bytes.Buffer
	session := &screenInteractiveSession{
		app: &App{stdout: &stdout},
	}
	// ESC [ D = Left arrow
	got, ok, err := session.selectRaw(
		interactiveSelectPromptView{
			Label: "Mode",
			Options: []interactiveOption{
				{Label: "inspect", Value: "inspect"},
				{Label: "mutate", Value: "mutate"},
			},
			AllowBack: true,
		},
		testInteractiveInput("\x1b[D"),
		nil,
	)
	if err != nil {
		t.Fatalf("selectRaw() error = %v", err)
	}
	if !ok {
		t.Fatalf("selectRaw() ok = false, want true")
	}
	if got != interactiveBackValue {
		t.Fatalf("selectRaw() = %q, want %q", got, interactiveBackValue)
	}
}

func TestScreenSelectRawLeftArrowIgnoredWhenBackDisabled(t *testing.T) {
	var stdout bytes.Buffer
	session := &screenInteractiveSession{
		app: &App{stdout: &stdout},
	}
	// ESC [ D followed by Enter (submit first option)
	got, ok, err := session.selectRaw(
		interactiveSelectPromptView{
			Label: "Provider",
			Options: []interactiveOption{
				{Label: "codex", Value: "codex"},
				{Label: "claude", Value: "claude"},
			},
			AllowBack: false,
		},
		testInteractiveInput("\x1b[D\r"),
		nil,
	)
	if err != nil {
		t.Fatalf("selectRaw() error = %v", err)
	}
	if !ok {
		t.Fatalf("selectRaw() ok = false, want true")
	}
	if got != "codex" {
		t.Fatalf("selectRaw() = %q, want codex (Left should be ignored)", got)
	}
}

func TestInitInteractiveBackReturnsToProviderSelection(t *testing.T) {
	tmp := t.TempDir()
	var stdout bytes.Buffer
	app := NewApp(&stdout, &bytes.Buffer{})
	// Sequence: provider=codex, model=__back__, provider=claude, model=claude-sonnet-4-6, effort=medium, evaluator=no
	session := &stubInteractiveSession{
		selectQueue:  []string{"codex", interactiveBackValue, "claude", "claude-sonnet-4-6", "medium"},
		confirmQueue: []bool{false},
	}
	app.interactiveSessionFactory = func(*App) interactiveSession {
		return session
	}
	app.missionReviewTTY = func() bool { return true }

	if err := app.applyInteractiveInitDefaults(tmp); err != nil {
		t.Fatalf("applyInteractiveInitDefaults() error = %v", err)
	}
	if len(session.selectViews) != 5 {
		t.Fatalf("Select() calls = %d, want 5", len(session.selectViews))
	}
	// First Select is provider (no AllowBack)
	if session.selectViews[0].AllowBack {
		t.Fatalf("selectViews[0].AllowBack = true, want false")
	}
	// Second Select is model (AllowBack=true since provider was set)
	if !session.selectViews[1].AllowBack {
		t.Fatalf("selectViews[1].AllowBack = false, want true")
	}
	// Third Select is provider again (after back)
	if session.selectViews[2].Label != "Default provider" {
		t.Fatalf("selectViews[2].Label = %q, want Default provider", session.selectViews[2].Label)
	}
	if session.selectViews[3].Label != "Model" {
		t.Fatalf("selectViews[3].Label = %q, want Model", session.selectViews[3].Label)
	}
	if session.selectViews[4].Label != "Effort" {
		t.Fatalf("selectViews[4].Label = %q, want Effort", session.selectViews[4].Label)
	}
}

func TestApplyInteractiveInitDefaultsWritesConfigAfterEffortSelection(t *testing.T) {
	tmp := t.TempDir()
	if err := os.MkdirAll(filepath.Join(tmp, ".orxtr"), 0o700); err != nil {
		t.Fatalf("MkdirAll(.orxtr) error = %v", err)
	}
	app := NewApp(&bytes.Buffer{}, &bytes.Buffer{})
	session := &stubInteractiveSession{
		selectQueue: []string{"codex", "gpt-5.4", "high"},
	}
	app.interactiveSessionFactory = func(*App) interactiveSession {
		return session
	}
	if err := app.applyInteractiveInitDefaults(tmp); err != nil {
		t.Fatalf("applyInteractiveInitDefaults() error = %v", err)
	}
	if len(session.selectViews) != 3 {
		t.Fatalf("Select() calls = %d, want 3", len(session.selectViews))
	}
	if session.selectViews[2].Label != "Effort" {
		t.Fatalf("selectViews[2].Label = %q, want Effort", session.selectViews[2].Label)
	}
	configData, err := os.ReadFile(filepath.Join(tmp, ".orxtr", "config.toml"))
	if err != nil {
		t.Fatalf("ReadFile(config.toml) error = %v", err)
	}
	text := string(configData)
	if !strings.Contains(text, `default_provider = "codex"`) || !strings.Contains(text, `effort = "high"`) {
		t.Fatalf("config.toml = %q", text)
	}
	if strings.Contains(text, `default_mode = `) {
		t.Fatalf("config.toml = %q", text)
	}
}

func TestApplyInteractiveInitDefaultsCancelFromEffortCancelsWizard(t *testing.T) {
	tmp := t.TempDir()
	app := NewApp(&bytes.Buffer{}, &bytes.Buffer{})
	session := &stubInteractiveSession{
		selectQueue:   []string{"codex", "gpt-5.4-mini"},
		selectOKQueue: []bool{true, true, false},
	}
	app.interactiveSessionFactory = func(*App) interactiveSession {
		return session
	}
	err := app.applyInteractiveInitDefaults(tmp)
	if !errors.Is(err, errInteractiveCanceled) {
		t.Fatalf("applyInteractiveInitDefaults() err = %v, want errInteractiveCanceled", err)
	}
}

func TestStepBackConfigEditReviewClearsLastField(t *testing.T) {
	providerName := ""
	opts := configEditOptions{
		Layer:           "workspace",
		DefaultProvider: "codex",
		ContextMode:     "minimal",
	}
	if !stepBackConfigEditReview("common", &providerName, &opts) {
		t.Fatalf("stepBackConfigEditReview() = false, want true")
	}
	if opts.ContextMode != "" || opts.DefaultProvider != "codex" {
		t.Fatalf("stepBackConfigEditReview(common) = %#v", opts)
	}
}

func TestWrapScreenLineHandlesWideText(t *testing.T) {
	lines := wrapScreenLine("日本語 日本語 日本語", 8)
	if len(lines) < 2 {
		t.Fatalf("wrapScreenLine() did not wrap wide text: %#v", lines)
	}
	for _, line := range lines {
		if got := screenDisplayWidth(line); got > 8 {
			t.Fatalf("wrapScreenLine() width = %d for %q, want <= 8", got, line)
		}
	}
}

func TestReadScreenConfirmKeyRecognizesCommonKeys(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want screenConfirmKey
	}{
		{name: "yes", in: "y", want: screenConfirmKeyYes},
		{name: "no", in: "n", want: screenConfirmKeyNo},
		{name: "submit", in: "\r", want: screenConfirmKeySubmit},
		{name: "cancel", in: "\x1b", want: screenConfirmKeyCancel},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := readScreenConfirmKey(testInteractiveInput(tt.in))
			if err != nil {
				t.Fatalf("readScreenConfirmKey() error = %v", err)
			}
			if got != tt.want {
				t.Fatalf("readScreenConfirmKey() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestReadScreenTextKeyRecognizesEditKeys(t *testing.T) {
	tests := []struct {
		name     string
		in       string
		wantKind screenTextKeyKind
		wantRune rune
		wantText string
	}{
		{name: "insert", in: "a", wantKind: screenTextKeyInsert, wantRune: 'a', wantText: "a"},
		{name: "q insert", in: "q", wantKind: screenTextKeyInsert, wantRune: 'q', wantText: "q"},
		{name: "unicode insert", in: "あ", wantKind: screenTextKeyInsert, wantRune: 'あ', wantText: "あ"},
		{name: "backspace", in: "\x7f", wantKind: screenTextKeyBackspace},
		{name: "delete", in: "\x1b[3~", wantKind: screenTextKeyDelete},
		{name: "left arrow", in: "\x1b[D", wantKind: screenTextKeyLeft},
		{name: "right arrow", in: "\x1b[C", wantKind: screenTextKeyRight},
		{name: "home", in: "\x1b[H", wantKind: screenTextKeyHome},
		{name: "end", in: "\x1b[F", wantKind: screenTextKeyEnd},
		{name: "bracketed paste", in: "\x1b[200~hello\x1b[201~", wantKind: screenTextKeyInsert, wantText: "hello"},
		{name: "submit", in: "\r", wantKind: screenTextKeySubmit},
		{name: "cancel", in: "\x1b", wantKind: screenTextKeyCancel},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := readScreenTextKey(testInteractiveInput(tt.in))
			if err != nil {
				t.Fatalf("readScreenTextKey() error = %v", err)
			}
			if got.Kind != tt.wantKind {
				t.Fatalf("readScreenTextKey().Kind = %v, want %v", got.Kind, tt.wantKind)
			}
			if got.Rune != tt.wantRune {
				t.Fatalf("readScreenTextKey().Rune = %q, want %q", got.Rune, tt.wantRune)
			}
			if got.Text != tt.wantText {
				t.Fatalf("readScreenTextKey().Text = %q, want %q", got.Text, tt.wantText)
			}
		})
	}
}

func TestApplyScreenTextEditSupportsCursorMovementAndInsertion(t *testing.T) {
	current := []rune("ab")
	cursor := 2
	current, cursor = applyScreenTextEdit(current, cursor, screenTextKey{Kind: screenTextKeyLeft})
	current, cursor = applyScreenTextEdit(current, cursor, screenTextKey{Kind: screenTextKeyInsert, Rune: 'X'})
	current, cursor = applyScreenTextEdit(current, cursor, screenTextKey{Kind: screenTextKeyHome})
	current, cursor = applyScreenTextEdit(current, cursor, screenTextKey{Kind: screenTextKeyRight})
	current, cursor = applyScreenTextEdit(current, cursor, screenTextKey{Kind: screenTextKeyBackspace})
	if got := string(current); got != "Xb" {
		t.Fatalf("applyScreenTextEdit() text = %q, want Xb", got)
	}
	if cursor != 0 {
		t.Fatalf("applyScreenTextEdit() cursor = %d, want 0", cursor)
	}
}

func TestApplyScreenTextEditSupportsDeleteAndPaste(t *testing.T) {
	current := []rune("abcd")
	cursor := 2
	current, cursor = applyScreenTextEdit(current, cursor, screenTextKey{Kind: screenTextKeyDelete})
	current, cursor = applyScreenTextEdit(current, cursor, screenTextKey{Kind: screenTextKeyInsert, Text: "XYZ"})
	if got := string(current); got != "abXYZd" {
		t.Fatalf("applyScreenTextEdit() text = %q, want abXYZd", got)
	}
	if cursor != 5 {
		t.Fatalf("applyScreenTextEdit() cursor = %d, want 5", cursor)
	}
}

func TestRenderScreenTextValueCentersCursorAndTruncates(t *testing.T) {
	got := renderScreenTextValue([]rune("abcdefghijklmnopqrstuvwxyz"), 13, 10)
	if !strings.Contains(got, "|") {
		t.Fatalf("renderScreenTextValue() missing cursor: %q", got)
	}
	if !strings.HasPrefix(got, "...") || !strings.HasSuffix(got, "...") {
		t.Fatalf("renderScreenTextValue() = %q, want truncated window", got)
	}
}

func TestReadScreenDismissKeyRecognizesCloseKeys(t *testing.T) {
	for _, in := range []string{"\r", "q", "\x1b"} {
		got, err := readScreenDismissKey(testInteractiveInput(in))
		if err != nil {
			t.Fatalf("readScreenDismissKey(%q) error = %v", in, err)
		}
		if !got {
			t.Fatalf("readScreenDismissKey(%q) = false, want true", in)
		}
	}
}

func TestReadScreenPageKeyRecognizesNavigationAndCloseKeys(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want screenPageKey
	}{
		{name: "up arrow", in: "\x1b[A", want: screenPageKeyUp},
		{name: "up arrow ss3", in: "\x1bOA", want: screenPageKeyUp},
		{name: "down arrow", in: "\x1b[B", want: screenPageKeyDown},
		{name: "down arrow ss3", in: "\x1bOB", want: screenPageKeyDown},
		{name: "page up", in: "\x1b[5~", want: screenPageKeyPageUp},
		{name: "page down", in: "\x1b[6~", want: screenPageKeyPageDown},
		{name: "home", in: "g", want: screenPageKeyHome},
		{name: "end", in: "G", want: screenPageKeyEnd},
		{name: "close", in: "q", want: screenPageKeyClose},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := readScreenPageKey(testInteractiveInput(tt.in))
			if err != nil {
				t.Fatalf("readScreenPageKey() error = %v", err)
			}
			if got != tt.want {
				t.Fatalf("readScreenPageKey() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestReadCompactPageKeyRecognizesCommonCommands(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want screenPageKey
	}{
		{name: "close", in: "q\n", want: screenPageKeyClose},
		{name: "quit alias", in: "quit\n", want: screenPageKeyClose},
		{name: "close alias", in: "close\n", want: screenPageKeyClose},
		{name: "exit alias", in: "exit\n", want: screenPageKeyClose},
		{name: "up", in: "up\n", want: screenPageKeyUp},
		{name: "down", in: "next\n", want: screenPageKeyDown},
		{name: "page up", in: "pgup\n", want: screenPageKeyPageUp},
		{name: "page down", in: "pagedown\n", want: screenPageKeyPageDown},
		{name: "home", in: "home\n", want: screenPageKeyHome},
		{name: "end", in: "end\n", want: screenPageKeyEnd},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := readCompactPageKey(bufio.NewReader(strings.NewReader(tt.in)))
			if err != nil {
				t.Fatalf("readCompactPageKey() error = %v", err)
			}
			if got != tt.want {
				t.Fatalf("readCompactPageKey() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestCompactInteractivePageReplacesRawDismissFooter(t *testing.T) {
	page := compactInteractivePage(screenInteractivePage{
		Title:       "Runs",
		FooterLines: screenDismissFooter(true),
	})
	text := strings.Join(page.FooterLines, "\n")
	if !strings.Contains(text, "type 'close'") || strings.Contains(text, "Esc") {
		t.Fatalf("compactInteractivePage() footer = %q", text)
	}
}

func TestNextScreenSelectInputReturnsResizeWithoutInput(t *testing.T) {
	inputs := make(chan screenSelectInputResult)
	resize := make(chan struct{}, 1)
	resize <- struct{}{}
	got, ok, err := nextScreenSelectInput(inputs, resize)
	if err != nil {
		t.Fatalf("nextScreenSelectInput() error = %v", err)
	}
	if ok {
		t.Fatalf("nextScreenSelectInput() ok = true, want false")
	}
	if got.Kind != screenSelectInputUnknown {
		t.Fatalf("nextScreenSelectInput() = %#v, want unknown input", got)
	}
}

func TestNextScreenPageInputReturnsResizeWithoutInput(t *testing.T) {
	inputs := make(chan screenPageInputResult)
	resize := make(chan struct{}, 1)
	resize <- struct{}{}
	got, ok, err := nextScreenPageInput(inputs, resize)
	if err != nil {
		t.Fatalf("nextScreenPageInput() error = %v", err)
	}
	if ok {
		t.Fatalf("nextScreenPageInput() ok = true, want false")
	}
	if got != screenPageKeyUnknown {
		t.Fatalf("nextScreenPageInput() = %v, want unknown", got)
	}
}

func TestResolveInteractiveSelectValueSupportsUniquePartialMatch(t *testing.T) {
	options := []interactiveOption{
		{Label: "Mission", Value: "mission", Desc: "phased missions"},
		{Label: "Config", Value: "config", Desc: "defaults"},
	}
	got, ok := resolveInteractiveSelectValue("pha", options)
	if !ok || got != "mission" {
		t.Fatalf("resolveInteractiveSelectValue() = %q, %v; want mission, true", got, ok)
	}
}

func TestFilterInteractiveOptionsMatchesLabelValueAndDesc(t *testing.T) {
	options := []interactiveOption{
		{Label: "Mission", Value: "mission", Desc: "phased missions"},
		{Label: "Config", Value: "config", Desc: "workspace defaults"},
	}
	filtered := filterInteractiveOptions(options, "work")
	if len(filtered) != 1 || filtered[0].Value != "config" {
		t.Fatalf("filterInteractiveOptions() = %#v", filtered)
	}
}

func TestBuildScreenPageViewportClampsOffsetAndReservesStatusLine(t *testing.T) {
	lines := []string{"1", "2", "3", "4", "5"}
	viewport, offset := buildScreenPageViewport(lines, 4, 10)
	if offset != 2 {
		t.Fatalf("buildScreenPageViewport() offset = %d, want 2", offset)
	}
	if got := strings.Join(viewport, ","); got != "3,4,5" {
		t.Fatalf("buildScreenPageViewport() viewport = %q", got)
	}
}

func TestScreenPageStatusLineIncludesPositionAndNavigation(t *testing.T) {
	got := screenPageStatusLine(3, 12, 5, true)
	for _, want := range []string{"Lines 4-8/12", "PgUp/PgDn", "Enter/q/Esc close"} {
		if !strings.Contains(got, want) {
			t.Fatalf("screenPageStatusLine() missing %q: %s", want, got)
		}
	}
}

func TestScreenPageStatusLineCompactUsesTextCommands(t *testing.T) {
	got := screenPageStatusLine(3, 12, 5, false)
	for _, want := range []string{"up/down/next/prev", "pgup/pagedown", "Enter/q/close close"} {
		if !strings.Contains(got, want) {
			t.Fatalf("screenPageStatusLine(compact) missing %q: %s", want, got)
		}
	}
	if strings.Contains(got, "Esc") {
		t.Fatalf("screenPageStatusLine(compact) still references Esc: %s", got)
	}
}

func TestScreenPageStatusLineEmptyKeepsCloseHintsConsistent(t *testing.T) {
	if got := screenPageStatusLine(0, 0, 5, true); !strings.Contains(got, "Enter, q, or Esc") {
		t.Fatalf("screenPageStatusLine(raw empty) = %q", got)
	}
	if got := screenPageStatusLine(0, 0, 5, false); !strings.Contains(got, "Enter, q, or type 'close'") {
		t.Fatalf("screenPageStatusLine(compact empty) = %q", got)
	}
}

func TestInteractiveScreenModeAllowedRejectsRemoteAndSmallTerminals(t *testing.T) {
	tests := []struct {
		name    string
		term    string
		width   int
		height  int
		remote  bool
		unicode bool
		want    bool
	}{
		{name: "local utf8 terminal", term: "xterm-256color", width: 100, height: 30, unicode: true, want: true},
		{name: "remote ssh", term: "xterm-256color", width: 100, height: 30, remote: true, unicode: true, want: false},
		{name: "non utf8 locale", term: "xterm-256color", width: 100, height: 30, unicode: false, want: false},
		{name: "narrow terminal", term: "xterm-256color", width: 50, height: 30, unicode: true, want: false},
		{name: "short terminal", term: "xterm-256color", width: 100, height: 10, unicode: true, want: false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := interactiveScreenModeAllowed(tt.term, tt.width, tt.height, tt.remote, tt.unicode); got != tt.want {
				t.Fatalf("interactiveScreenModeAllowed() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestInteractiveScreenModePreferenceHonorsEnvOverride(t *testing.T) {
	t.Setenv("ORXTR_TUI", "plain")
	if got := interactiveScreenModePreference(); got != "line" {
		t.Fatalf("interactiveScreenModePreference() = %q, want line", got)
	}
	t.Setenv("ORXTR_TUI", "compact")
	if got := interactiveScreenModePreference(); got != "compact" {
		t.Fatalf("interactiveScreenModePreference() = %q, want compact", got)
	}
	t.Setenv("ORXTR_TUI", "rich")
	if got := interactiveScreenModePreference(); got != "screen" {
		t.Fatalf("interactiveScreenModePreference() = %q, want screen", got)
	}
}

func TestInteractiveSessionModePrefersCompactWhenScreenIsNotAllowed(t *testing.T) {
	t.Setenv("TERM", "xterm-256color")
	t.Setenv("LANG", "en_US.UTF-8")
	t.Setenv("SSH_CONNECTION", "1 2 3 4")
	app := NewApp(os.Stdout, os.Stderr)
	app.stdin = os.Stdin
	if got := interactiveSessionMode(app); got != "compact" && got != "line" {
		t.Fatalf("interactiveSessionMode() = %q, want compact or line", got)
	}
}

func TestPromptMissionFileCancelManualEntryReturnsToPicker(t *testing.T) {
	tmp := t.TempDir()
	if err := os.MkdirAll(filepath.Join(tmp, ".git"), 0o700); err != nil {
		t.Fatalf("MkdirAll(.git) error = %v", err)
	}
	content, err := missionpkg.RenderScaffold(missionpkg.ScaffoldTemplatePhased, filepath.Join(tmp, "mission.toml"), "Ship feature")
	if err != nil {
		t.Fatalf("RenderScaffold() error = %v", err)
	}
	if err := os.WriteFile(filepath.Join(tmp, "mission.toml"), []byte(content), 0o600); err != nil {
		t.Fatalf("WriteFile(mission.toml) error = %v", err)
	}
	oldGetwd := osGetwd
	osGetwd = func() (string, error) { return tmp, nil }
	defer func() { osGetwd = oldGetwd }()

	session := &stubInteractiveSession{
		selectQueue: []string{"__manual__", filepath.Join(tmp, "mission.toml")},
		textOKQueue: []bool{false},
	}
	value, ok, err := (&App{}).promptMissionFile(session)
	if err != nil {
		t.Fatalf("promptMissionFile() error = %v", err)
	}
	if !ok || value != filepath.Join(tmp, "mission.toml") {
		t.Fatalf("promptMissionFile() = %q, %v; want mission path, true", value, ok)
	}
	if len(session.selectViews) != 2 {
		t.Fatalf("Select() calls = %d, want 2", len(session.selectViews))
	}
	if len(session.textViews) != 1 || session.textViews[0].Label != "Mission file" {
		t.Fatalf("Text() calls = %#v", session.textViews)
	}
}

func TestMissionStartIsolationOptionsForSavepointMissionRestrictsToWorktree(t *testing.T) {
	tmp := t.TempDir()
	content, err := missionpkg.RenderScaffold(missionpkg.ScaffoldTemplatePhased, filepath.Join(tmp, "mission.toml"), "Ship feature")
	if err != nil {
		t.Fatalf("RenderScaffold() error = %v", err)
	}
	if err := os.WriteFile(filepath.Join(tmp, "mission.toml"), []byte(content), 0o600); err != nil {
		t.Fatalf("WriteFile(mission.toml) error = %v", err)
	}
	options := missionStartIsolationOptionsForMission(filepath.Join(tmp, "mission.toml"))
	if len(options) != 1 || options[0].Value != schema.IsolationWorktree {
		t.Fatalf("missionStartIsolationOptionsForMission() = %#v", options)
	}
	if !strings.Contains(options[0].Desc, "savepoints") {
		t.Fatalf("missionStartIsolationOptionsForMission() desc = %q", options[0].Desc)
	}
}

func TestAppRunOpensHomeHubOnTTY(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	workspaceRoot := t.TempDir()
	if err := os.MkdirAll(filepath.Join(workspaceRoot, ".orxtr"), 0o700); err != nil {
		t.Fatalf("MkdirAll(.orxtr): %v", err)
	}
	if err := os.WriteFile(filepath.Join(workspaceRoot, ".orxtr", "config.toml"), RenderDefaultWorkspaceConfig(), 0o600); err != nil {
		t.Fatalf("WriteFile(config): %v", err)
	}
	prevWD, err := os.Getwd()
	if err != nil {
		t.Fatalf("Getwd(): %v", err)
	}
	defer func() { _ = os.Chdir(prevWD) }()
	if err := os.Chdir(workspaceRoot); err != nil {
		t.Fatalf("Chdir(): %v", err)
	}

	var stdout bytes.Buffer
	app := NewApp(&stdout, &bytes.Buffer{})
	app.stdin = strings.NewReader("8\n")
	app.missionReviewTTY = func() bool { return true }

	if code := app.Run(context.Background(), nil); code != 0 {
		t.Fatalf("Run(nil) code = %d, want 0 in interactive mode", code)
	}
	if !strings.Contains(stdout.String(), "orxtr") {
		t.Fatalf("stdout = %q, want home hub", stdout.String())
	}
}

func TestConfigEditWritesWorkspaceLayer(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	workspaceRoot := filepath.Join(t.TempDir(), "workspace")
	if err := os.MkdirAll(filepath.Join(workspaceRoot, ".orxtr"), 0o700); err != nil {
		t.Fatalf("MkdirAll(): %v", err)
	}
	if err := os.WriteFile(filepath.Join(workspaceRoot, ".orxtr", "config.toml"), RenderDefaultWorkspaceConfig(), 0o600); err != nil {
		t.Fatalf("WriteFile(config): %v", err)
	}

	prevWD, err := os.Getwd()
	if err != nil {
		t.Fatalf("Getwd(): %v", err)
	}
	defer func() { _ = os.Chdir(prevWD) }()
	if err := os.Chdir(workspaceRoot); err != nil {
		t.Fatalf("Chdir(): %v", err)
	}

	var stdout bytes.Buffer
	app := NewApp(&stdout, &bytes.Buffer{})
	if code := app.Run(context.Background(), []string{
		"config", "edit", "common",
		"--layer", "workspace",
		"--default-provider", "claude",
		"--context-mode", "minimal",
	}); code != 0 {
		t.Fatalf("Run(config edit) code = %d", code)
	}

	cfg, err := LoadConfig(workspaceRoot, ConfigOverrides{})
	if err != nil {
		t.Fatalf("LoadConfig(): %v", err)
	}
	if cfg.DefaultProvider != ProviderClaude || cfg.ContextMode != "minimal" {
		t.Fatalf("resolved config = %+v", cfg)
	}
	if !strings.Contains(stdout.String(), "updated") || !strings.Contains(stdout.String(), "default_provider") {
		t.Fatalf("stdout = %q", stdout.String())
	}
}

func TestConfigEditCommonAdditionalFieldsWriteWorkspaceLayer(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	workspaceRoot := filepath.Join(t.TempDir(), "workspace")
	if err := os.MkdirAll(filepath.Join(workspaceRoot, ".orxtr"), 0o700); err != nil {
		t.Fatalf("MkdirAll(): %v", err)
	}
	if err := os.WriteFile(filepath.Join(workspaceRoot, ".orxtr", "config.toml"), RenderDefaultWorkspaceConfig(), 0o600); err != nil {
		t.Fatalf("WriteFile(config): %v", err)
	}

	prevWD, err := os.Getwd()
	if err != nil {
		t.Fatalf("Getwd(): %v", err)
	}
	defer func() { _ = os.Chdir(prevWD) }()
	if err := os.Chdir(workspaceRoot); err != nil {
		t.Fatalf("Chdir(): %v", err)
	}

	var stdout bytes.Buffer
	app := NewApp(&stdout, &bytes.Buffer{})
	if code := app.Run(context.Background(), []string{
		"config", "edit", "common",
		"--layer", "workspace",
		"--default-rule-set", "repo",
		"--allow-native-project-instructions", "error",
	}); code != 0 {
		t.Fatalf("Run(config edit common extras) code = %d", code)
	}

	cfg, err := LoadConfig(workspaceRoot, ConfigOverrides{})
	if err != nil {
		t.Fatalf("LoadConfig(): %v", err)
	}
	if cfg.DefaultRuleSet != "repo" || cfg.AllowNativeProjectInstructions != "error" {
		t.Fatalf("resolved config = %+v", cfg)
	}

	stdout.Reset()
	if code := app.Run(context.Background(), []string{
		"config", "edit", "common",
		"--layer", "workspace",
		"--default-rule-set", "use_default",
	}); code != 0 {
		t.Fatalf("Run(config edit common reset) code = %d", code)
	}
	cfg, err = LoadConfig(workspaceRoot, ConfigOverrides{})
	if err != nil {
		t.Fatalf("LoadConfig(reset): %v", err)
	}
	if cfg.DefaultRuleSet != "base" {
		t.Fatalf("DefaultRuleSet = %q, want base", cfg.DefaultRuleSet)
	}
	data, err := os.ReadFile(filepath.Join(workspaceRoot, ".orxtr", "config.toml"))
	if err != nil {
		t.Fatalf("ReadFile(config): %v", err)
	}
	if strings.Contains(string(data), "default_rule_set") {
		t.Fatalf("config still contains default_rule_set after reset:\n%s", string(data))
	}
}

func TestConfigEditProviderModelWritesWorkspaceLayer(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	workspaceRoot := filepath.Join(t.TempDir(), "workspace")
	if err := os.MkdirAll(filepath.Join(workspaceRoot, ".orxtr"), 0o700); err != nil {
		t.Fatalf("MkdirAll(): %v", err)
	}
	if err := os.WriteFile(filepath.Join(workspaceRoot, ".orxtr", "config.toml"), RenderDefaultWorkspaceConfig(), 0o600); err != nil {
		t.Fatalf("WriteFile(config): %v", err)
	}

	prevWD, err := os.Getwd()
	if err != nil {
		t.Fatalf("Getwd(): %v", err)
	}
	defer func() { _ = os.Chdir(prevWD) }()
	if err := os.Chdir(workspaceRoot); err != nil {
		t.Fatalf("Chdir(): %v", err)
	}

	var stdout bytes.Buffer
	app := NewApp(&stdout, &bytes.Buffer{})
	if code := app.Run(context.Background(), []string{
		"config", "edit", "provider", "codex",
		"--layer", "workspace",
		"--provider-model", "gpt-5.4-mini",
	}); code != 0 {
		t.Fatalf("Run(config edit provider model) code = %d", code)
	}

	cfg, err := LoadConfig(workspaceRoot, ConfigOverrides{})
	if err != nil {
		t.Fatalf("LoadConfig(): %v", err)
	}
	if cfg.Providers.Codex.Model != "gpt-5.4-mini" {
		t.Fatalf("Providers.Codex.Model = %q, want gpt-5.4-mini", cfg.Providers.Codex.Model)
	}
	if !strings.Contains(stdout.String(), "providers.codex.model") {
		t.Fatalf("stdout = %q", stdout.String())
	}
}

func TestConfigEditProviderEffortWritesWorkspaceLayer(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	workspaceRoot := filepath.Join(t.TempDir(), "workspace")
	if err := os.MkdirAll(filepath.Join(workspaceRoot, ".orxtr"), 0o700); err != nil {
		t.Fatalf("MkdirAll(): %v", err)
	}
	if err := os.WriteFile(filepath.Join(workspaceRoot, ".orxtr", "config.toml"), RenderDefaultWorkspaceConfig(), 0o600); err != nil {
		t.Fatalf("WriteFile(config): %v", err)
	}

	prevWD, err := os.Getwd()
	if err != nil {
		t.Fatalf("Getwd(): %v", err)
	}
	defer func() { _ = os.Chdir(prevWD) }()
	if err := os.Chdir(workspaceRoot); err != nil {
		t.Fatalf("Chdir(): %v", err)
	}

	var stdout bytes.Buffer
	app := NewApp(&stdout, &bytes.Buffer{})
	if code := app.Run(context.Background(), []string{
		"config", "edit", "provider", "codex",
		"--layer", "workspace",
		"--provider-effort", "xhigh",
	}); code != 0 {
		t.Fatalf("Run(config edit provider effort) code = %d", code)
	}

	cfg, err := LoadConfig(workspaceRoot, ConfigOverrides{})
	if err != nil {
		t.Fatalf("LoadConfig(): %v", err)
	}
	if cfg.Providers.Codex.Effort != "xhigh" {
		t.Fatalf("Providers.Codex.Effort = %q, want xhigh", cfg.Providers.Codex.Effort)
	}
	if !strings.Contains(stdout.String(), "providers.codex.effort") {
		t.Fatalf("stdout = %q", stdout.String())
	}
}

func TestConfigEditRuntimeWritesWorkspaceLayer(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	workspaceRoot := filepath.Join(t.TempDir(), "workspace")
	if err := os.MkdirAll(filepath.Join(workspaceRoot, ".orxtr"), 0o700); err != nil {
		t.Fatalf("MkdirAll(): %v", err)
	}
	if err := os.WriteFile(filepath.Join(workspaceRoot, ".orxtr", "config.toml"), RenderDefaultWorkspaceConfig(), 0o600); err != nil {
		t.Fatalf("WriteFile(config): %v", err)
	}

	prevWD, err := os.Getwd()
	if err != nil {
		t.Fatalf("Getwd(): %v", err)
	}
	defer func() { _ = os.Chdir(prevWD) }()
	if err := os.Chdir(workspaceRoot); err != nil {
		t.Fatalf("Chdir(): %v", err)
	}

	var stdout bytes.Buffer
	app := NewApp(&stdout, &bytes.Buffer{})
	if code := app.Run(context.Background(), []string{
		"config", "edit", "runtime",
		"--layer", "workspace",
		"--stall-timeout-seconds", "120",
		"--stall-recovery-grace-seconds", "45",
		"--run-timeout-seconds", "0",
		"--heartbeat-interval-seconds", "2",
		"--retention-days", "14",
	}); code != 0 {
		t.Fatalf("Run(config edit runtime) code = %d", code)
	}

	cfg, err := LoadConfig(workspaceRoot, ConfigOverrides{})
	if err != nil {
		t.Fatalf("LoadConfig(): %v", err)
	}
	if cfg.StallTimeoutSeconds != 120 || cfg.StallRecoveryGraceSeconds != 45 || cfg.RunTimeoutSeconds != 0 || cfg.HeartbeatIntervalSeconds != 2 || cfg.RetentionDays != 14 {
		t.Fatalf("runtime config = %+v", cfg)
	}
	if !strings.Contains(stdout.String(), "stall_timeout_seconds") || !strings.Contains(stdout.String(), "retention_days") {
		t.Fatalf("stdout = %q", stdout.String())
	}
}

func TestConfigEditPolicyCanResetToInheritedDefault(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	workspaceRoot := filepath.Join(t.TempDir(), "workspace")
	if err := os.MkdirAll(filepath.Join(workspaceRoot, ".orxtr"), 0o700); err != nil {
		t.Fatalf("MkdirAll(): %v", err)
	}
	if err := os.WriteFile(filepath.Join(workspaceRoot, ".orxtr", "config.toml"), []byte(""), 0o600); err != nil {
		t.Fatalf("WriteFile(config): %v", err)
	}

	prevWD, err := os.Getwd()
	if err != nil {
		t.Fatalf("Getwd(): %v", err)
	}
	defer func() { _ = os.Chdir(prevWD) }()
	if err := os.Chdir(workspaceRoot); err != nil {
		t.Fatalf("Chdir(): %v", err)
	}

	app := NewApp(&bytes.Buffer{}, &bytes.Buffer{})
	if code := app.Run(context.Background(), []string{
		"config", "edit", "policy",
		"--layer", "workspace",
		"--allow-outside-git", "true",
	}); code != 0 {
		t.Fatalf("Run(config edit policy true) code = %d", code)
	}

	cfg, err := LoadConfig(workspaceRoot, ConfigOverrides{})
	if err != nil {
		t.Fatalf("LoadConfig(true): %v", err)
	}
	if !cfg.ExecutionPolicy.AllowOutsideGit {
		t.Fatal("ExecutionPolicy.AllowOutsideGit = false, want true")
	}

	if code := app.Run(context.Background(), []string{
		"config", "edit", "policy",
		"--layer", "workspace",
		"--allow-outside-git", "use_default",
	}); code != 0 {
		t.Fatalf("Run(config edit policy use_default) code = %d", code)
	}

	cfg, err = LoadConfig(workspaceRoot, ConfigOverrides{})
	if err != nil {
		t.Fatalf("LoadConfig(use_default): %v", err)
	}
	if cfg.ExecutionPolicy.AllowOutsideGit {
		t.Fatal("ExecutionPolicy.AllowOutsideGit = true, want inherited false")
	}
	data, err := os.ReadFile(filepath.Join(workspaceRoot, ".orxtr", "config.toml"))
	if err != nil {
		t.Fatalf("ReadFile(config): %v", err)
	}
	if strings.Contains(string(data), "allow_outside_git") {
		t.Fatalf("config still contains allow_outside_git after reset:\n%s", string(data))
	}
}

func TestConfigEditPolicyRepairsDeprecatedProviderAllowOutsideGit(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	workspaceRoot := filepath.Join(t.TempDir(), "workspace")
	if err := os.MkdirAll(filepath.Join(workspaceRoot, ".orxtr"), 0o700); err != nil {
		t.Fatalf("MkdirAll(): %v", err)
	}
	legacy := []byte("[providers.codex]\nallow_outside_git = true\n")
	if err := os.WriteFile(filepath.Join(workspaceRoot, ".orxtr", "config.toml"), legacy, 0o600); err != nil {
		t.Fatalf("WriteFile(config): %v", err)
	}

	prevWD, err := os.Getwd()
	if err != nil {
		t.Fatalf("Getwd(): %v", err)
	}
	defer func() { _ = os.Chdir(prevWD) }()
	if err := os.Chdir(workspaceRoot); err != nil {
		t.Fatalf("Chdir(): %v", err)
	}

	app := NewApp(&bytes.Buffer{}, &bytes.Buffer{})
	if code := app.Run(context.Background(), []string{
		"config", "edit", "policy",
		"--layer", "workspace",
		"--allow-outside-git", "false",
	}); code != 0 {
		t.Fatalf("Run(config edit policy repair) code = %d", code)
	}

	cfg, err := LoadConfig(workspaceRoot, ConfigOverrides{})
	if err != nil {
		t.Fatalf("LoadConfig(repaired): %v", err)
	}
	if cfg.ExecutionPolicy.AllowOutsideGit {
		t.Fatal("ExecutionPolicy.AllowOutsideGit = true, want false")
	}

	data, err := os.ReadFile(filepath.Join(workspaceRoot, ".orxtr", "config.toml"))
	if err != nil {
		t.Fatalf("ReadFile(config): %v", err)
	}
	text := string(data)
	if strings.Contains(text, "providers.codex.allow_outside_git") || strings.Contains(text, "allow_outside_git = true") {
		t.Fatalf("config still contains deprecated provider allow_outside_git:\n%s", text)
	}
	if !strings.Contains(text, "[execution_policy]") || !strings.Contains(text, "allow_outside_git = false") {
		t.Fatalf("config missing execution_policy.allow_outside_git:\n%s", text)
	}
}

func TestConfigEditEvaluatorAndUIWriteWorkspaceLayer(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	workspaceRoot := filepath.Join(t.TempDir(), "workspace")
	if err := os.MkdirAll(filepath.Join(workspaceRoot, ".orxtr"), 0o700); err != nil {
		t.Fatalf("MkdirAll(): %v", err)
	}
	configPath := filepath.Join(workspaceRoot, ".orxtr", "config.toml")
	if err := os.WriteFile(configPath, []byte(`
[evaluator]
model = "persist-me"

[ui]
notify_command = "echo notify"
`), 0o600); err != nil {
		t.Fatalf("WriteFile(config): %v", err)
	}

	prevWD, err := os.Getwd()
	if err != nil {
		t.Fatalf("Getwd(): %v", err)
	}
	defer func() { _ = os.Chdir(prevWD) }()
	if err := os.Chdir(workspaceRoot); err != nil {
		t.Fatalf("Chdir(): %v", err)
	}

	var stdout bytes.Buffer
	app := NewApp(&stdout, &bytes.Buffer{})
	if code := app.Run(context.Background(), []string{
		"config", "edit", "evaluator",
		"--layer", "workspace",
		"--evaluator-provider", "claude",
		"--evaluator-model", "use_default",
		"--evaluator-effort", "high",
		"--evaluator-timeout-seconds", "20",
	}); code != 0 {
		t.Fatalf("Run(config edit evaluator) code = %d", code)
	}
	if code := app.Run(context.Background(), []string{
		"config", "edit", "ui",
		"--layer", "workspace",
		"--notify-level", "default",
		"--notify-command", "disable",
		"--verbose-provider-stderr", "true",
		"--color", "always",
	}); code != 0 {
		t.Fatalf("Run(config edit ui) code = %d", code)
	}

	cfg, err := LoadConfig(workspaceRoot, ConfigOverrides{})
	if err != nil {
		t.Fatalf("LoadConfig(): %v", err)
	}
	if !cfg.Evaluator.Enabled || cfg.Evaluator.Provider != ProviderClaude || cfg.Evaluator.Model != "" || cfg.Evaluator.Effort != "high" || cfg.Evaluator.TimeoutSeconds != 20 {
		t.Fatalf("evaluator config = %+v", cfg.Evaluator)
	}
	if cfg.UI.NotifyLevel != "default" || cfg.UI.NotifyCommand != "" || !cfg.UI.VerboseProviderStderr || cfg.UI.Color != "always" {
		t.Fatalf("ui config = %+v", cfg.UI)
	}
	data, err := os.ReadFile(configPath)
	if err != nil {
		t.Fatalf("ReadFile(config): %v", err)
	}
	text := string(data)
	for _, needle := range []string{`model = ""`, `timeout_seconds = 20`, `notify_command = ""`, `verbose_provider_stderr = true`} {
		if !strings.Contains(text, needle) {
			t.Fatalf("config missing %q:\n%s", needle, text)
		}
	}
}

func TestCompleteConfigEditInteractiveProviderSelectsCatalogModel(t *testing.T) {
	session := &stubInteractiveSession{
		selectQueue: []string{"gpt-5.4-mini", "medium", providerSettingSkip},
	}
	opts := configEditOptions{Layer: "workspace"}
	scope, providerName, err := (&App{}).completeConfigEditInteractive(session, "provider", ProviderCodex, &opts, "/tmp/workspace")
	if err != nil {
		t.Fatalf("completeConfigEditInteractive() error = %v", err)
	}
	if scope != "provider" || providerName != ProviderCodex {
		t.Fatalf("completeConfigEditInteractive() = %q, %q", scope, providerName)
	}
	if opts.ProviderModel != "gpt-5.4-mini" {
		t.Fatalf("ProviderModel = %q, want gpt-5.4-mini", opts.ProviderModel)
	}
	if len(session.textViews) != 0 {
		t.Fatalf("textViews = %+v, want none", session.textViews)
	}
}

func TestCompleteConfigEditInteractiveCommonIncludesNewFieldsInOrder(t *testing.T) {
	session := &stubInteractiveSession{
		selectQueue: []string{
			ProviderClaude,
			providerSettingManual,
			"minimal",
			"error",
		},
		textQueue: []string{"repo"},
	}
	opts := configEditOptions{Layer: "workspace"}
	scope, providerName, err := (&App{}).completeConfigEditInteractive(session, "common", "", &opts, "/tmp/workspace")
	if err != nil {
		t.Fatalf("completeConfigEditInteractive() error = %v", err)
	}
	if scope != "common" || providerName != "" {
		t.Fatalf("completeConfigEditInteractive() = %q, %q", scope, providerName)
	}
	if opts.DefaultProvider != ProviderClaude || opts.DefaultRuleSet != "repo" || opts.ContextMode != "minimal" || opts.AllowNativeProjectInstructions != "error" {
		t.Fatalf("opts = %+v", opts)
	}
	var labels []string
	for _, view := range session.selectViews {
		labels = append(labels, view.Label)
	}
	if got := strings.Join(labels, " -> "); got != "Default provider -> Default rule set -> Context mode -> Native project instructions (default: warn)" {
		t.Fatalf("select order = %q", got)
	}
	if len(session.textViews) != 1 || session.textViews[0].Label != "Default rule set" || !session.textViews[0].AllowBack {
		t.Fatalf("textViews = %+v", session.textViews)
	}
}

func TestCompleteConfigEditInteractiveReappliesSummaryBeforeEachPrompt(t *testing.T) {
	session := &summaryTrackingInteractiveSession{
		stubInteractiveSession: stubInteractiveSession{
			selectQueue: []string{
				ProviderClaude,
				providerSettingManual,
				"minimal",
				"error",
			},
			textQueue: []string{"repo"},
		},
	}
	opts := configEditOptions{Layer: "workspace"}
	scope, providerName, err := (&App{}).completeConfigEditInteractive(session, "common", "", &opts, "/tmp/workspace")
	if err != nil {
		t.Fatalf("completeConfigEditInteractive() error = %v", err)
	}
	if scope != "common" || providerName != "" {
		t.Fatalf("completeConfigEditInteractive() = %q, %q", scope, providerName)
	}
	if len(session.selectSummaryLines) != 4 {
		t.Fatalf("selectSummaryLines len = %d, want 4", len(session.selectSummaryLines))
	}
	for i, lines := range session.selectSummaryLines {
		text := strings.Join(lines, "\n")
		for _, want := range []string{
			"Config edit > Common defaults > Workspace",
			"Layer: Workspace",
			"File: /tmp/workspace/.orxtr/config.toml",
		} {
			if !strings.Contains(text, want) {
				t.Fatalf("selectSummaryLines[%d] missing %q:\n%s", i, want, text)
			}
		}
		for _, unwanted := range []string{"stage:", "next:", "area:"} {
			if strings.Contains(text, unwanted) {
				t.Fatalf("selectSummaryLines[%d] should not include %q:\n%s", i, unwanted, text)
			}
		}
	}
	if len(session.textSummaryLines) != 1 {
		t.Fatalf("textSummaryLines len = %d, want 1", len(session.textSummaryLines))
	}
	textSummary := strings.Join(session.textSummaryLines[0], "\n")
	for _, want := range []string{
		"Config edit > Common defaults > Workspace > Default rule set (default_rule_set)",
		"Default provider (default_provider): claude",
	} {
		if !strings.Contains(textSummary, want) {
			t.Fatalf("text summary missing %q:\n%s", want, textSummary)
		}
	}
}

func TestCompleteConfigEditInteractivePresetScopeBackAtLayerReturnsToCaller(t *testing.T) {
	session := &stubInteractiveSession{
		selectQueue: []string{interactiveBackValue},
	}
	opts := configEditOptions{}
	scope, providerName, err := (&App{}).completeConfigEditInteractive(session, "common", "", &opts, "/tmp/workspace")
	if err != nil {
		t.Fatalf("completeConfigEditInteractive() error = %v", err)
	}
	if scope != "" || providerName != "" {
		t.Fatalf("completeConfigEditInteractive() = %q, %q; want empty return to caller", scope, providerName)
	}
	if len(session.selectViews) != 1 || session.selectViews[0].Label != "Choose config layer" {
		t.Fatalf("selectViews = %#v", session.selectViews)
	}
}

func TestCompleteConfigEditInteractiveUnscopedBackAtLayerReturnsToAreaPicker(t *testing.T) {
	session := &stubInteractiveSession{
		selectQueue: []string{"common", interactiveBackValue, "cancel"},
	}
	opts := configEditOptions{}
	scope, providerName, err := (&App{}).completeConfigEditInteractive(session, "", "", &opts, "/tmp/workspace")
	if err != nil {
		t.Fatalf("completeConfigEditInteractive() error = %v", err)
	}
	if scope != "" || providerName != "" {
		t.Fatalf("completeConfigEditInteractive() = %q, %q; want canceled after returning to area picker", scope, providerName)
	}
	if len(session.selectViews) != 3 {
		t.Fatalf("selectViews len = %d, want 3: %#v", len(session.selectViews), session.selectViews)
	}
	if session.selectViews[0].Label != "Choose config area" || session.selectViews[1].Label != "Choose config layer" || session.selectViews[2].Label != "Choose config area" {
		t.Fatalf("selectViews = %#v", session.selectViews)
	}
}

func TestCompleteConfigEditInteractiveUIManualCommandBackReturnsToPicker(t *testing.T) {
	session := &stubInteractiveSession{
		selectQueue: []string{"default", providerSettingManual, "disable", "true", "always"},
		textQueue:   []string{interactiveBackValue},
	}
	opts := configEditOptions{Layer: "workspace"}
	scope, providerName, err := (&App{}).completeConfigEditInteractive(session, "ui", "", &opts, "/tmp/workspace")
	if err != nil {
		t.Fatalf("completeConfigEditInteractive() error = %v", err)
	}
	if scope != "ui" || providerName != "" {
		t.Fatalf("completeConfigEditInteractive() = %q, %q", scope, providerName)
	}
	if opts.NotifyLevel != "default" || opts.NotifyCommand != "disable" || opts.VerboseProviderStderr != "true" || opts.Color != "always" {
		t.Fatalf("opts = %+v", opts)
	}
	if len(session.textViews) != 1 || session.textViews[0].Label != "Notification command" || !session.textViews[0].AllowBack {
		t.Fatalf("textViews = %+v", session.textViews)
	}
}

func TestCompleteConfigEditInteractiveRuntimeShowsDefaultsDespiteDeprecatedPolicyKeys(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	workspaceRoot := filepath.Join(t.TempDir(), "workspace")
	if err := os.MkdirAll(filepath.Join(workspaceRoot, ".orxtr"), 0o700); err != nil {
		t.Fatalf("MkdirAll(): %v", err)
	}
	configText := `
stall_timeout_seconds = 90
stall_recovery_grace_seconds = 30
run_timeout_seconds = 0
heartbeat_interval_seconds = 1
retention_days = 30

[providers.codex]
allow_outside_git = false
`
	if err := os.WriteFile(filepath.Join(workspaceRoot, ".orxtr", "config.toml"), []byte(configText), 0o600); err != nil {
		t.Fatalf("WriteFile(config): %v", err)
	}

	session := &stubInteractiveSession{
		textQueue: []string{"90", "30", "0", "1", "30"},
	}
	opts := configEditOptions{Layer: "workspace"}
	scope, providerName, err := (&App{}).completeConfigEditInteractive(session, "runtime", "", &opts, workspaceRoot)
	if err != nil {
		t.Fatalf("completeConfigEditInteractive() error = %v", err)
	}
	if scope != "runtime" || providerName != "" {
		t.Fatalf("completeConfigEditInteractive() = %q, %q", scope, providerName)
	}
	if len(session.textViews) != 5 {
		t.Fatalf("textViews len = %d, want 5", len(session.textViews))
	}
	defaults := []string{"90", "30", "0", "1", "30"}
	for i, want := range defaults {
		if session.textViews[i].Default != want {
			t.Fatalf("textViews[%d].Default = %q, want %q", i, session.textViews[i].Default, want)
		}
	}
}

func TestConfigEditPreservesUnknownWorkspaceConfigKeys(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	workspaceRoot := filepath.Join(t.TempDir(), "workspace")
	if err := os.MkdirAll(filepath.Join(workspaceRoot, ".orxtr"), 0o700); err != nil {
		t.Fatalf("MkdirAll(): %v", err)
	}
	configPath := filepath.Join(workspaceRoot, ".orxtr", "config.toml")
	if err := os.WriteFile(configPath, []byte(`# preserve comment
default_provider = "claude"
future_key = "keep-me"

[evaluator]
enabled = false
model = "persist-me"
`), 0o600); err != nil {
		t.Fatalf("WriteFile(config): %v", err)
	}

	prevWD, err := os.Getwd()
	if err != nil {
		t.Fatalf("Getwd(): %v", err)
	}
	defer func() { _ = os.Chdir(prevWD) }()
	if err := os.Chdir(workspaceRoot); err != nil {
		t.Fatalf("Chdir(): %v", err)
	}

	var stdout bytes.Buffer
	app := NewApp(&stdout, &bytes.Buffer{})
	if code := app.Run(context.Background(), []string{
		"config", "edit", "common",
		"--layer", "workspace",
		"--default-provider", "codex",
	}); code != 0 {
		t.Fatalf("Run(config edit) code = %d", code)
	}

	data, err := os.ReadFile(configPath)
	if err != nil {
		t.Fatalf("ReadFile(config): %v", err)
	}
	text := string(data)
	if !strings.Contains(text, "# preserve comment") {
		t.Fatalf("config = %q, missing preserved comment", text)
	}
	if !strings.Contains(text, `future_key = "keep-me"`) {
		t.Fatalf("config = %q, missing preserved unknown key", text)
	}
	if !strings.Contains(text, `model = "persist-me"`) {
		t.Fatalf("config = %q, missing preserved evaluator model", text)
	}
	if !strings.Contains(text, `default_provider = "codex"`) {
		t.Fatalf("config = %q, missing updated default_provider", text)
	}
}

func TestConfigEditLayerOptionsDependOnWorkspace(t *testing.T) {
	options := configEditLayerOptions("")
	if len(options) != 1 || options[0].Value != configLayerGlobal {
		t.Fatalf("configEditLayerOptions(no workspace) = %#v", options)
	}

	options = configEditLayerOptions("/tmp/workspace")
	if len(options) != 3 {
		t.Fatalf("configEditLayerOptions(workspace) len = %d, want 3", len(options))
	}
	if options[1].Value != configLayerWorkspace || options[2].Value != configLayerLocal {
		t.Fatalf("configEditLayerOptions(workspace) = %#v", options)
	}
}

func TestConfigEditPreviewSummaryIncludesLayerPathAndDiffs(t *testing.T) {
	view := configEditPreviewSummary("workspace", "/tmp/workspace/.orxtr/config.toml", []string{
		"Default provider (default_provider): claude -> codex",
		"Context mode (context_mode): auto -> minimal",
	})
	if view.Title != "Planned config changes" {
		t.Fatalf("configEditPreviewSummary().Title = %q", view.Title)
	}
	if len(view.Lines) != 6 {
		t.Fatalf("configEditPreviewSummary().Lines len = %d, want 6", len(view.Lines))
	}
	if view.Lines[0] != "Review these config changes before applying them." {
		t.Fatalf("configEditPreviewSummary().Lines[0] = %q", view.Lines[0])
	}
	if view.Lines[1] != "Layer: Workspace" {
		t.Fatalf("configEditPreviewSummary().Lines[1] = %q", view.Lines[1])
	}
	if !strings.Contains(view.Lines[2], "/tmp/workspace/.orxtr/config.toml") {
		t.Fatalf("configEditPreviewSummary().Lines[2] = %q", view.Lines[2])
	}
	if view.Lines[3] != "Changes: 2" {
		t.Fatalf("configEditPreviewSummary().Lines[3] = %q", view.Lines[3])
	}
	if view.Lines[4] != "Default provider (default_provider): claude -> codex" {
		t.Fatalf("configEditPreviewSummary().Lines[4] = %q", view.Lines[4])
	}
	if view.Lines[5] != "Context mode (context_mode): auto -> minimal" {
		t.Fatalf("configEditPreviewSummary().Lines[5] = %q", view.Lines[5])
	}
}

func TestPromptMissionContinueActionCancelFeedbackReturnsToActionMenu(t *testing.T) {
	session := &stubInteractiveSession{
		selectQueue: []string{"reject", "approve"},
		textOKQueue: []bool{false},
	}
	action, feedback, err := (&App{}).promptMissionContinueAction(session, &MissionRun{Status: MissionRunPausedApproval}, missionContinueSummary{
		Title: "Continue mr_test",
		Items: []missionContinueSummaryItem{
			{Label: "run", Value: "mr_test"},
			{Label: "status", Value: MissionRunPausedApproval},
		},
	})
	if err != nil {
		t.Fatalf("promptMissionContinueAction() error = %v", err)
	}
	if action != "approve" || feedback != "" {
		t.Fatalf("promptMissionContinueAction() = %q, %q; want approve, empty", action, feedback)
	}
	if len(session.selectViews) != 2 {
		t.Fatalf("Select() calls = %d, want 2", len(session.selectViews))
	}
}

func TestPromptMissionContinueActionBackReturnsToMissionPicker(t *testing.T) {
	session := &stubInteractiveSession{
		selectQueue: []string{"back"},
	}
	action, feedback, err := (&App{}).promptMissionContinueAction(session, &MissionRun{Status: MissionRunPausedApproval}, missionContinueSummary{
		Title: "Continue mr_test",
		Items: []missionContinueSummaryItem{
			{Label: "run", Value: "mr_test"},
			{Label: "status", Value: MissionRunPausedApproval},
		},
	})
	if err != nil {
		t.Fatalf("promptMissionContinueAction() error = %v", err)
	}
	if action != interactiveBackValue || feedback != "" {
		t.Fatalf("promptMissionContinueAction() = %q, %q; want back to picker, empty", action, feedback)
	}
	if len(session.selectViews) != 1 {
		t.Fatalf("Select() calls = %d, want 1", len(session.selectViews))
	}
	var sawAbort, sawBack bool
	for _, option := range session.selectViews[0].Options {
		if option.Label == "Abort" && option.Value == "abort" {
			sawAbort = true
		}
		if option.Label == "Back" && option.Value == "back" {
			sawBack = true
		}
	}
	if !sawAbort || !sawBack {
		t.Fatalf("action options should include distinct Abort and Back entries: %#v", session.selectViews[0].Options)
	}
}

func TestRunInitCancelDoesNotPrintWorkspacePath(t *testing.T) {
	tmp := t.TempDir()
	oldGetwd := osGetwd
	osGetwd = func() (string, error) { return tmp, nil }
	defer func() { osGetwd = oldGetwd }()

	var stdout bytes.Buffer
	app := NewApp(&stdout, &bytes.Buffer{})
	app.missionReviewTTY = func() bool { return true }
	app.interactiveSessionFactory = func(*App) interactiveSession {
		return &stubInteractiveSession{selectOKQueue: []bool{false}}
	}
	if code := app.runInit(context.Background(), nil); code != 0 {
		t.Fatalf("runInit() code = %d, want 0", code)
	}
	if strings.Contains(stdout.String(), filepath.Join(tmp, ".orxtr")) {
		t.Fatalf("runInit() printed workspace path on cancel: %q", stdout.String())
	}
}

func TestRunHomeHubBootstrapsWorkspaceBeforeShowingMenu(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	workspaceRoot := t.TempDir()

	prevWD, err := os.Getwd()
	if err != nil {
		t.Fatalf("Getwd(): %v", err)
	}
	defer func() { _ = os.Chdir(prevWD) }()
	if err := os.Chdir(workspaceRoot); err != nil {
		t.Fatalf("Chdir(): %v", err)
	}

	var stdout bytes.Buffer
	app := NewApp(&stdout, &bytes.Buffer{})
	app.missionReviewTTY = func() bool { return true }
	session := &stubInteractiveSession{
		selectQueue:  []string{ProviderCodex, "gpt-5.4-mini", "medium", ModeInspect, "quit"},
		confirmQueue: []bool{false},
	}
	app.interactiveSessionFactory = func(*App) interactiveSession { return session }

	if code := app.runHomeHub(context.Background()); code != 0 {
		t.Fatalf("runHomeHub() code = %d, want 0", code)
	}
	if !FileExists(filepath.Join(workspaceRoot, ".orxtr", "config.toml")) {
		t.Fatalf("expected bootstrap config at %s", filepath.Join(workspaceRoot, ".orxtr", "config.toml"))
	}
	if len(session.selectViews) == 0 || session.selectViews[len(session.selectViews)-1].Label != homeHubLabel() {
		t.Fatalf("selectViews = %#v, want %q after bootstrap", session.selectViews, homeHubLabel())
	}
}

func TestRunHomeHubBootstrapsPartialWorkspaceBeforeShowingMenu(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	workspaceRoot := t.TempDir()
	if err := os.MkdirAll(filepath.Join(workspaceRoot, ".orxtr", "runtime"), 0o700); err != nil {
		t.Fatalf("MkdirAll(.orxtr/runtime): %v", err)
	}

	prevWD, err := os.Getwd()
	if err != nil {
		t.Fatalf("Getwd(): %v", err)
	}
	defer func() { _ = os.Chdir(prevWD) }()
	if err := os.Chdir(workspaceRoot); err != nil {
		t.Fatalf("Chdir(): %v", err)
	}

	var stdout bytes.Buffer
	app := NewApp(&stdout, &bytes.Buffer{})
	app.missionReviewTTY = func() bool { return true }
	session := &stubInteractiveSession{
		selectQueue:  []string{ProviderCodex, "gpt-5.4-mini", "medium", ModeInspect, "quit"},
		confirmQueue: []bool{false},
	}
	app.interactiveSessionFactory = func(*App) interactiveSession { return session }

	if code := app.runHomeHub(context.Background()); code != 0 {
		t.Fatalf("runHomeHub() code = %d, want 0", code)
	}
	if !FileExists(filepath.Join(workspaceRoot, ".orxtr", "config.toml")) {
		t.Fatalf("expected bootstrap config at %s", filepath.Join(workspaceRoot, ".orxtr", "config.toml"))
	}
	if !FileExists(filepath.Join(workspaceRoot, ".orxtr", "local.toml")) {
		t.Fatalf("expected bootstrap local config at %s", filepath.Join(workspaceRoot, ".orxtr", "local.toml"))
	}
	if len(session.selectViews) == 0 || session.selectViews[len(session.selectViews)-1].Label != homeHubLabel() {
		t.Fatalf("selectViews = %#v, want %q after bootstrap", session.selectViews, homeHubLabel())
	}
}

func TestRunMissionHubBootstrapsWorkspaceBeforeShowingMenu(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	workspaceRoot := t.TempDir()

	prevWD, err := os.Getwd()
	if err != nil {
		t.Fatalf("Getwd(): %v", err)
	}
	defer func() { _ = os.Chdir(prevWD) }()
	if err := os.Chdir(workspaceRoot); err != nil {
		t.Fatalf("Chdir(): %v", err)
	}

	var stdout bytes.Buffer
	app := NewApp(&stdout, &bytes.Buffer{})
	app.missionReviewTTY = func() bool { return true }
	session := &stubInteractiveSession{
		selectQueue:  []string{ProviderCodex, "gpt-5.4-mini", "medium", ModeInspect, "back"},
		confirmQueue: []bool{false},
	}
	app.interactiveSessionFactory = func(*App) interactiveSession { return session }

	if code := app.runMissionHub(context.Background()); code != 0 {
		t.Fatalf("runMissionHub() code = %d, want 0", code)
	}
	if !FileExists(filepath.Join(workspaceRoot, ".orxtr", "config.toml")) {
		t.Fatalf("expected bootstrap config at %s", filepath.Join(workspaceRoot, ".orxtr", "config.toml"))
	}
	if len(session.selectViews) == 0 || session.selectViews[len(session.selectViews)-1].Label != "Mission" {
		t.Fatalf("selectViews = %#v, want Mission after bootstrap", session.selectViews)
	}
}

func TestRunMissionHubKeepsMenuOpenWhenDetailsHasNoMissionRuns(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	workspaceRoot := t.TempDir()
	if err := os.MkdirAll(filepath.Join(workspaceRoot, ".orxtr"), 0o700); err != nil {
		t.Fatalf("MkdirAll(.orxtr): %v", err)
	}
	if err := os.WriteFile(filepath.Join(workspaceRoot, ".orxtr", "config.toml"), RenderDefaultWorkspaceConfig(), 0o600); err != nil {
		t.Fatalf("WriteFile(config): %v", err)
	}

	prevWD, err := os.Getwd()
	if err != nil {
		t.Fatalf("Getwd(): %v", err)
	}
	defer func() { _ = os.Chdir(prevWD) }()
	if err := os.Chdir(workspaceRoot); err != nil {
		t.Fatalf("Chdir(): %v", err)
	}

	var stdout bytes.Buffer
	app := NewApp(&stdout, &bytes.Buffer{})
	app.missionReviewTTY = func() bool { return true }
	session := &stubInteractiveSession{
		selectQueue: []string{"show", "back"},
	}
	app.interactiveSessionFactory = func(*App) interactiveSession { return session }

	if code := app.runMissionHub(context.Background()); code != 0 {
		t.Fatalf("runMissionHub() code = %d, want 0", code)
	}
	if len(session.summaryTitles) != 1 || session.summaryTitles[0] != "Action failed" {
		t.Fatalf("summaryTitles = %#v, want Action failed", session.summaryTitles)
	}
	summary := strings.Join(session.summaryLines[0], "\n")
	for _, want := range []string{
		"Error: no mission runs found",
		"Use `orxtr mission list` to find available mission runs, then retry with a valid ID.",
	} {
		if !strings.Contains(summary, want) {
			t.Fatalf("summary missing %q:\n%s", want, summary)
		}
	}
	if strings.Contains(summary, "[E_RUN_NOT_FOUND]") {
		t.Fatalf("summary should hide internal error code:\n%s", summary)
	}
	if len(session.selectViews) != 2 {
		t.Fatalf("Select() calls = %d, want 2", len(session.selectViews))
	}
}

func TestRunConfigHubBootstrapsWorkspaceBeforeShowingMenu(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	workspaceRoot := t.TempDir()

	prevWD, err := os.Getwd()
	if err != nil {
		t.Fatalf("Getwd(): %v", err)
	}
	defer func() { _ = os.Chdir(prevWD) }()
	if err := os.Chdir(workspaceRoot); err != nil {
		t.Fatalf("Chdir(): %v", err)
	}

	var stdout bytes.Buffer
	app := NewApp(&stdout, &bytes.Buffer{})
	app.missionReviewTTY = func() bool { return true }
	session := &stubInteractiveSession{
		selectQueue:  []string{ProviderCodex, "gpt-5.4-mini", "medium", ModeInspect, "back"},
		confirmQueue: []bool{false},
	}
	app.interactiveSessionFactory = func(*App) interactiveSession { return session }

	if code := app.runConfigHub(context.Background()); code != 0 {
		t.Fatalf("runConfigHub() code = %d, want 0", code)
	}
	if !FileExists(filepath.Join(workspaceRoot, ".orxtr", "config.toml")) {
		t.Fatalf("expected bootstrap config at %s", filepath.Join(workspaceRoot, ".orxtr", "config.toml"))
	}
	if len(session.selectViews) == 0 || session.selectViews[len(session.selectViews)-1].Label != "Config" {
		t.Fatalf("selectViews = %#v, want Config after bootstrap", session.selectViews)
	}
}

func TestRunConfigHubOpensShellHookMenuAndInstallsHook(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	workspaceRoot := t.TempDir()
	if err := os.MkdirAll(filepath.Join(workspaceRoot, ".orxtr"), 0o700); err != nil {
		t.Fatalf("MkdirAll(.orxtr): %v", err)
	}
	if err := os.WriteFile(filepath.Join(workspaceRoot, ".orxtr", "config.toml"), RenderDefaultWorkspaceConfig(), 0o600); err != nil {
		t.Fatalf("WriteFile(config): %v", err)
	}

	prevWD, err := os.Getwd()
	if err != nil {
		t.Fatalf("Getwd(): %v", err)
	}
	defer func() { _ = os.Chdir(prevWD) }()
	if err := os.Chdir(workspaceRoot); err != nil {
		t.Fatalf("Chdir(): %v", err)
	}

	var stdout bytes.Buffer
	app := NewApp(&stdout, &bytes.Buffer{})
	app.missionReviewTTY = func() bool { return true }
	session := &stubInteractiveSession{
		selectQueue: []string{"hook", "install", "back", "back"},
	}
	app.interactiveSessionFactory = func(*App) interactiveSession { return session }

	if code := app.runConfigHub(context.Background()); code != 0 {
		t.Fatalf("runConfigHub() code = %d, want 0", code)
	}
	if len(session.selectViews) < 2 {
		t.Fatalf("selectViews = %#v, want Config then Shell hook", session.selectViews)
	}
	if session.selectViews[1].Label != "Shell hook" {
		t.Fatalf("second Select() label = %q, want Shell hook", session.selectViews[1].Label)
	}
	if len(session.selectViews) < 3 {
		t.Fatalf("selectViews = %#v, want Shell hook to be shown again after install", session.selectViews)
	}
	if session.selectViews[2].DetailTitle != "Shell hook installed" {
		t.Fatalf("detailTitle = %q", session.selectViews[2].DetailTitle)
	}
	if len(session.selectViews[2].DetailLines) == 0 || !strings.Contains(session.selectViews[2].DetailLines[0], "orxtr.zsh") {
		t.Fatalf("detailLines = %#v", session.selectViews[2].DetailLines)
	}
}

func TestRunHookInteractiveHubSupportsUninstall(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	workspaceRoot := t.TempDir()
	if err := os.MkdirAll(filepath.Join(workspaceRoot, ".orxtr"), 0o700); err != nil {
		t.Fatalf("MkdirAll(.orxtr): %v", err)
	}
	if err := os.WriteFile(filepath.Join(workspaceRoot, ".orxtr", "config.toml"), RenderDefaultWorkspaceConfig(), 0o600); err != nil {
		t.Fatalf("WriteFile(config): %v", err)
	}
	installResult, err := hookManager().InstallZshHook()
	if err != nil {
		t.Fatalf("hookManager().InstallZshHook(): %v", err)
	}
	scriptPath := installResult.Path

	prevWD, err := os.Getwd()
	if err != nil {
		t.Fatalf("Getwd(): %v", err)
	}
	defer func() { _ = os.Chdir(prevWD) }()
	if err := os.Chdir(workspaceRoot); err != nil {
		t.Fatalf("Chdir(): %v", err)
	}

	app := NewApp(&bytes.Buffer{}, &bytes.Buffer{})
	app.missionReviewTTY = func() bool { return true }
	session := &stubInteractiveSession{
		selectQueue: []string{"uninstall", "back"},
	}
	app.interactiveSessionFactory = func(*App) interactiveSession { return session }

	if code := app.runHook(context.Background(), nil); code != 0 {
		t.Fatalf("runHook(nil interactive) code = %d, want 0", code)
	}
	if len(session.selectViews) == 0 || session.selectViews[0].Label != "Shell hook" {
		t.Fatalf("selectViews = %#v, want Shell hook menu", session.selectViews)
	}
	if len(session.selectViews) < 2 || session.selectViews[1].DetailTitle != "Shell hook removed" {
		t.Fatalf("selectViews = %#v", session.selectViews)
	}
	if FileExists(scriptPath) {
		t.Fatalf("hook script %q still exists", scriptPath)
	}
}

func TestRunHookInteractiveHubShowsAlreadyInstalledWhenNoop(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	workspaceRoot := t.TempDir()
	if err := os.MkdirAll(filepath.Join(workspaceRoot, ".orxtr"), 0o700); err != nil {
		t.Fatalf("MkdirAll(.orxtr): %v", err)
	}
	if err := os.WriteFile(filepath.Join(workspaceRoot, ".orxtr", "config.toml"), RenderDefaultWorkspaceConfig(), 0o600); err != nil {
		t.Fatalf("WriteFile(config): %v", err)
	}
	if _, err := hookManager().InstallZshHook(); err != nil {
		t.Fatalf("hookManager().InstallZshHook(): %v", err)
	}

	prevWD, err := os.Getwd()
	if err != nil {
		t.Fatalf("Getwd(): %v", err)
	}
	defer func() { _ = os.Chdir(prevWD) }()
	if err := os.Chdir(workspaceRoot); err != nil {
		t.Fatalf("Chdir(): %v", err)
	}

	app := NewApp(&bytes.Buffer{}, &bytes.Buffer{})
	app.missionReviewTTY = func() bool { return true }
	session := &stubInteractiveSession{
		selectQueue: []string{"install", "back"},
	}
	app.interactiveSessionFactory = func(*App) interactiveSession { return session }

	if code := app.runHook(context.Background(), nil); code != 0 {
		t.Fatalf("runHook(nil interactive) code = %d, want 0", code)
	}
	if len(session.selectViews) < 2 || session.selectViews[1].DetailTitle != "Shell hook already installed" {
		t.Fatalf("selectViews = %#v", session.selectViews)
	}
}

func TestRunHookInteractiveHubShowsAlreadyRemovedWhenNoop(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	workspaceRoot := t.TempDir()
	if err := os.MkdirAll(filepath.Join(workspaceRoot, ".orxtr"), 0o700); err != nil {
		t.Fatalf("MkdirAll(.orxtr): %v", err)
	}
	if err := os.WriteFile(filepath.Join(workspaceRoot, ".orxtr", "config.toml"), RenderDefaultWorkspaceConfig(), 0o600); err != nil {
		t.Fatalf("WriteFile(config): %v", err)
	}

	prevWD, err := os.Getwd()
	if err != nil {
		t.Fatalf("Getwd(): %v", err)
	}
	defer func() { _ = os.Chdir(prevWD) }()
	if err := os.Chdir(workspaceRoot); err != nil {
		t.Fatalf("Chdir(): %v", err)
	}

	app := NewApp(&bytes.Buffer{}, &bytes.Buffer{})
	app.missionReviewTTY = func() bool { return true }
	session := &stubInteractiveSession{
		selectQueue: []string{"uninstall", "back"},
	}
	app.interactiveSessionFactory = func(*App) interactiveSession { return session }

	if code := app.runHook(context.Background(), nil); code != 0 {
		t.Fatalf("runHook(nil interactive) code = %d, want 0", code)
	}
	if len(session.selectViews) < 2 || session.selectViews[1].DetailTitle != "Shell hook already removed" {
		t.Fatalf("selectViews = %#v", session.selectViews)
	}
}

func TestAskInteractiveViewUsesProviderModeAndPromptFields(t *testing.T) {
	view := askInteractiveView(ProviderCodex, "")
	if view.Provider.Label != "Provider" || len(view.Provider.Options) == 0 {
		t.Fatalf("askInteractiveView().Provider = %#v", view.Provider)
	}
	if view.Model.Label != "Model" || len(view.Model.Options) == 0 {
		t.Fatalf("askInteractiveView().Model = %#v", view.Model)
	}
	if view.Model.Options[0].Value != providerSettingUseDefault {
		t.Fatalf("askInteractiveView().Model.Options[0] = %#v, want provider default", view.Model.Options[0])
	}
	for _, option := range view.Model.Options[1:] {
		if option.Value == providerSettingManual {
			t.Fatalf("askInteractiveView().Model should not include manual option: %#v", view.Model)
		}
	}
	if view.Effort.Label != "Effort" || len(view.Effort.Options) == 0 {
		t.Fatalf("askInteractiveView().Effort = %#v", view.Effort)
	}
	claudeView := askInteractiveView(ProviderClaude, "")
	if len(claudeView.Effort.Options) != 4 {
		t.Fatalf("askInteractiveView(claude).Effort.Options len = %d, want 4", len(claudeView.Effort.Options))
	}
	if claudeView.Effort.Options[0].Value != providerSettingUseDefault {
		t.Fatalf("askInteractiveView(claude).Effort.Options[0] = %#v", claudeView.Effort.Options[0])
	}
	if claudeView.Effort.Options[3].Value != "high" {
		t.Fatalf("askInteractiveView(claude).Effort.Options[3] = %#v", claudeView.Effort.Options[3])
	}
	if view.Mode.Label != "Mode" || len(view.Mode.Options) == 0 {
		t.Fatalf("askInteractiveView().Mode = %#v", view.Mode)
	}
	if view.Prompt.Label != "Task prompt" || view.Prompt.AllowEmpty {
		t.Fatalf("askInteractiveView().Prompt = %#v", view.Prompt)
	}
}

func TestInitInteractiveViewUsesProviderModeDefaults(t *testing.T) {
	view := initInteractiveView(ProviderCodex, "")
	if view.Provider.Label != "Default provider" || len(view.Provider.Options) == 0 {
		t.Fatalf("initInteractiveView().Provider = %#v", view.Provider)
	}
	if view.Model.Label != "Model" || len(view.Model.Options) == 0 {
		t.Fatalf("initInteractiveView().Model = %#v", view.Model)
	}
	if view.Model.Options[0].Value != providerSettingUseDefault {
		t.Fatalf("initInteractiveView().Model.Options[0] = %#v, want provider default", view.Model.Options[0])
	}
	for _, option := range view.Model.Options[1:] {
		if option.Value == providerSettingManual {
			t.Fatalf("initInteractiveView().Model should not include manual option: %#v", view.Model)
		}
	}
	if view.Effort.Label != "Effort" || len(view.Effort.Options) == 0 {
		t.Fatalf("initInteractiveView().Effort = %#v", view.Effort)
	}
	claudeView := initInteractiveView(ProviderClaude, "")
	if len(claudeView.Effort.Options) != 4 {
		t.Fatalf("initInteractiveView(claude).Effort.Options len = %d, want 4", len(claudeView.Effort.Options))
	}
	if claudeView.Effort.Options[0].Value != providerSettingUseDefault {
		t.Fatalf("initInteractiveView(claude).Effort.Options[0] = %#v", claudeView.Effort.Options[0])
	}
	if claudeView.Effort.Options[3].Value != "high" {
		t.Fatalf("initInteractiveView(claude).Effort.Options[3] = %#v", claudeView.Effort.Options[3])
	}
}

func TestMissionInteractiveBuilders(t *testing.T) {
	initView := missionInitInteractiveView("Ship feature")
	if initView.MissionFile.Label != "Mission file" || initView.Goal.Default != "Ship feature" {
		t.Fatalf("missionInitInteractiveView() = %#v", initView)
	}
	if len(initView.Template.Options) != 2 {
		t.Fatalf("missionInitInteractiveView().Template.Options = %#v", initView.Template.Options)
	}
	if initView.SessionQuota.Label != "Session quota threshold % (0 to disable)" {
		t.Fatalf("missionInitInteractiveView().SessionQuota = %#v", initView.SessionQuota)
	}
	if initView.CheckpointEvery.Label != "Checkpoint every N turns" {
		t.Fatalf("missionInitInteractiveView().CheckpointEvery = %#v", initView.CheckpointEvery)
	}
	if initView.DriftEvaluator.Label != "Drift evaluator" || len(initView.DriftEvaluator.Options) != 2 {
		t.Fatalf("missionInitInteractiveView().DriftEvaluator = %#v", initView.DriftEvaluator)
	}

	startView := missionStartInteractiveView("main", missionFilePickerOptions([]string{"/tmp/mission.toml"}))
	if startView.RunDetached.Label != "Run detached?" || startView.RunDetached.DefaultYes {
		t.Fatalf("missionStartInteractiveView().RunDetached = %#v", startView.RunDetached)
	}
	if startView.TargetBranch.Default != "main" {
		t.Fatalf("missionStartInteractiveView().TargetBranch = %#v", startView.TargetBranch)
	}
	if startView.SeedCheckpoint.Label != "Add checkpoint pauses?" || startView.SeedDrift.Label != "Enable drift checks?" {
		t.Fatalf("missionStartInteractiveView() confirm labels = %#v %#v", startView.SeedCheckpoint, startView.SeedDrift)
	}
	if len(startView.Isolation.Options) != 2 {
		t.Fatalf("missionStartInteractiveView().Isolation = %#v", startView.Isolation)
	}
	if len(startView.MissionFile.Options) != 2 || startView.MissionFile.Options[1].Value != "__manual__" {
		t.Fatalf("missionStartInteractiveView().MissionFile = %#v", startView.MissionFile)
	}
}

func TestBuildConfigLocationViewMarksAppliedLayers(t *testing.T) {
	view := buildConfigLocationView("/tmp/workspace", []ConfigLayer{
		{Name: "default", Applied: true},
		{Name: "global", Path: "/tmp/state/config.toml", Applied: true},
		{Name: "workspace", Path: "/tmp/workspace/.orxtr/config.toml"},
	})
	if view.WorkspaceRoot != "/tmp/workspace" {
		t.Fatalf("buildConfigLocationView().WorkspaceRoot = %q", view.WorkspaceRoot)
	}
	if len(view.Layers) != 3 {
		t.Fatalf("buildConfigLocationView().Layers len = %d", len(view.Layers))
	}
	if view.Layers[0].State != "applied" || view.Layers[1].Path != "/tmp/state/config.toml" || view.Layers[2].State != "inactive" {
		t.Fatalf("buildConfigLocationView().Layers = %#v", view.Layers)
	}
}

func TestBuildResolvedConfigTextViewIncludesPrecedenceAndEntries(t *testing.T) {
	resolved := ResolvedConfig{
		Config: DefaultConfig(),
		Precedence: []ConfigLayer{
			{Name: "default", Applied: true},
			{Name: "global", Path: "/tmp/state/config.toml", Applied: true},
		},
		ValueSource: map[string]ConfigValueSource{
			"default_provider": {Layer: "default"},
			"default_rule_set": {Layer: "default"},
			"context_mode":     {Layer: "default"},
		},
	}
	view := buildResolvedConfigTextView(resolved)
	if len(view.Locations.Layers) != 2 {
		t.Fatalf("buildResolvedConfigTextView().Locations = %#v", view.Locations)
	}
	if len(view.Entries) == 0 || view.Entries[0].Key != "default_provider" {
		t.Fatalf("buildResolvedConfigTextView().Entries = %#v", view.Entries)
	}
	if view.Entries[0].Source != "default" {
		t.Fatalf("buildResolvedConfigTextView().Entries[0].Source = %q, want default", view.Entries[0].Source)
	}
}

func TestMissionContinueInteractiveCanAbortPausedMission(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	workspaceRoot := filepath.Join(t.TempDir(), "workspace")
	if err := os.MkdirAll(filepath.Join(workspaceRoot, ".orxtr"), 0o700); err != nil {
		t.Fatalf("MkdirAll(): %v", err)
	}
	runGit(t, workspaceRoot, "init")
	if err := os.WriteFile(filepath.Join(workspaceRoot, ".orxtr", "config.toml"), RenderDefaultWorkspaceConfig(), 0o600); err != nil {
		t.Fatalf("WriteFile(config): %v", err)
	}
	missionPath := filepath.Join(workspaceRoot, "mission.toml")
	if err := os.WriteFile(missionPath, []byte(`
goal = "Interactive continue"
tasks = ["exercise menu"]
done_criteria = ["menu reached"]

[[phases]]
name = "plan"
prompt = "Write plan"
provider = "codex"
mode = "inspect"
outputs = ["plan.md"]
`), 0o600); err != nil {
		t.Fatalf("WriteFile(mission): %v", err)
	}

	prevWD, err := os.Getwd()
	if err != nil {
		t.Fatalf("Getwd(): %v", err)
	}
	defer func() { _ = os.Chdir(prevWD) }()
	if err := os.Chdir(workspaceRoot); err != nil {
		t.Fatalf("Chdir(): %v", err)
	}

	store, err := openStore()
	if err != nil {
		t.Fatalf("openStore(): %v", err)
	}
	defer func() { _ = store.Close() }()

	workspace, err := ResolveWorkspace(workspaceRoot, true)
	if err != nil {
		t.Fatalf("ResolveWorkspace(): %v", err)
	}
	missionRun := &MissionRun{
		MissionRunID:  "mr_continue_ui",
		WorkspaceID:   workspace.WorkspaceID,
		WorkspaceRoot: workspace.WorkspaceRoot,
		RepoID:        workspace.RepoID,
		MissionPath:   missionPath,
		MissionHash:   "hash_continue_ui",
		Status:        MissionRunPausedSavepoint,
		CurrentPhase:  0,
		Phases: []PhaseStatus{{
			Name:   "plan",
			Status: PhaseStatusCompleted,
		}},
		CreatedAt: nowRFC3339(time.Now()),
		UpdatedAt: nowRFC3339(time.Now()),
	}
	if err := store.UpsertMissionRun(context.Background(), missionRun); err != nil {
		t.Fatalf("UpsertMissionRun(): %v", err)
	}
	completedRun := &MissionRun{
		MissionRunID:  "mr_continue_completed",
		WorkspaceID:   workspace.WorkspaceID,
		WorkspaceRoot: workspace.WorkspaceRoot,
		RepoID:        workspace.RepoID,
		MissionPath:   missionPath,
		MissionHash:   "hash_continue_completed",
		Status:        MissionRunCompleted,
		CurrentPhase:  0,
		Phases: []PhaseStatus{{
			Name:   "plan",
			Status: PhaseStatusCompleted,
		}},
		CreatedAt: nowRFC3339(time.Now().Add(-time.Minute)),
		UpdatedAt: nowRFC3339(time.Now().Add(-time.Minute)),
	}
	if err := store.UpsertMissionRun(context.Background(), completedRun); err != nil {
		t.Fatalf("UpsertMissionRun(completed): %v", err)
	}
	if err := missionpkg.WriteMissionSnapshot(rundir.MissionJSONPath(store.MissionRunDir(missionRun.WorkspaceID, missionRun.MissionRunID)), &Mission{
		Goal: "Interactive continue",
		Phases: []Phase{{
			Name:   "plan",
			Prompt: "Write plan",
		}},
	}); err != nil {
		t.Fatalf("WriteMissionSnapshot(): %v", err)
	}

	var stdout bytes.Buffer
	app := NewApp(&stdout, &bytes.Buffer{})
	app.stdin = strings.NewReader("1\n2\n")
	app.missionReviewTTY = func() bool { return true }
	code := app.Run(context.Background(), []string{"mission", "continue"})
	if code != 0 && code != 1 {
		t.Fatalf("Run(mission continue interactive) code = %d", code)
	}

	loaded, err := store.GetMissionRun(context.Background(), missionRun.MissionRunID)
	if err != nil {
		t.Fatalf("GetMissionRun(): %v", err)
	}
	if loaded.Status == MissionRunPausedSavepoint {
		t.Fatalf("mission run still paused: %+v", loaded)
	}
	if !strings.Contains(stdout.String(), "Status: Paused - Savepoint") {
		t.Fatalf("stdout = %q", stdout.String())
	}
	if strings.Contains(stdout.String(), completedRun.MissionRunID+" [completed]") {
		t.Fatalf("stdout = %q, unexpectedly listed completed run in continue picker", stdout.String())
	}
}
