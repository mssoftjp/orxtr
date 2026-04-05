package orxtr

import (
	"bufio"
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	refdocs "github.com/mssoftjp/orxtr/docs/reference"
	"github.com/mssoftjp/orxtr/internal/termstyle"
)

type interactiveOption struct {
	Label string
	Value string
	Desc  string
}

type interactiveSelectPromptView struct {
	Label       string
	PageTitle   string
	Options     []interactiveOption
	AllowBack   bool
	DetailTitle string
	DetailLines []string
}

const interactiveBackValue = "__back__"

type interactiveTextPromptView struct {
	Label      string
	PageTitle  string
	Default    string
	AllowEmpty bool
	AllowBack  bool
}

type interactiveConfirmPromptView struct {
	Label      string
	DefaultYes bool
}

type interactiveSession interface {
	Select(interactiveSelectPromptView) (string, bool, error)
	Text(interactiveTextPromptView) (string, bool, error)
	Confirm(interactiveConfirmPromptView) (bool, bool, error)
	Summary(title string, lines []string)
	Close() error
}

type interactivePagePresenter interface {
	PresentPage(screenInteractivePage) (bool, error)
}

type interactivePageRenderer interface {
	RenderPage(screenInteractivePage)
}

type interactiveSessionFactory func(*App) interactiveSession

func homeHubOptions() []interactiveOption {
	return []interactiveOption{
		{Label: "Mission", Value: "mission", Desc: "Create and run missions"},
		{Label: "Config", Value: "config", Desc: "Edit providers and defaults"},
		{Label: "Doctor", Value: "doctor", Desc: "Check providers and git setup"},
		{Label: "Reference", Value: "reference", Desc: "Open the embedded guide"},
		{Label: "Quit", Value: "quit"},
	}
}

func (a *App) interactiveEnabled() bool {
	if a == nil || a.nonInteractive {
		return false
	}
	if a.missionReviewTTY != nil {
		return a.missionReviewTTY()
	}
	return missionInputIsTTY(a.missionInput()) && termstyle.IsTTY(a.stdout)
}

func (a *App) interactiveReader() *bufio.Reader {
	return bufio.NewReader(a.missionInput())
}

func (a *App) interactiveSession() interactiveSession {
	if a == nil {
		return nil
	}
	if a.interactiveSessionFactory != nil {
		return a.interactiveSessionFactory(a)
	}
	switch interactiveSessionMode(a) {
	case "screen":
		return &screenInteractiveSession{app: a, reader: a.interactiveReader()}
	case "compact":
		return &compactInteractiveSession{app: a, reader: a.interactiveReader()}
	default:
		return &lineInteractiveSession{app: a, reader: a.interactiveReader()}
	}
}

func interactiveSessionMode(a *App) string {
	if a == nil {
		return "line"
	}
	switch interactiveScreenModePreference() {
	case "line":
		return "line"
	case "compact":
		if supportsCompactInteractiveSession(a) {
			return "compact"
		}
		return "line"
	case "screen":
		if supportsForcedScreenInteractiveSession(a) {
			return "screen"
		}
		return "line"
	default:
		if supportsScreenInteractiveSession(a) {
			return "screen"
		}
		if supportsCompactInteractiveSession(a) {
			return "compact"
		}
		return "line"
	}
}

func supportsScreenInteractiveSession(a *App) bool {
	if a == nil {
		return false
	}
	switch interactiveScreenModePreference() {
	case "line":
		return false
	case "screen":
		return supportsForcedScreenInteractiveSession(a)
	}
	inFile, ok := a.missionInput().(*os.File)
	if !ok || !missionInputIsTTY(inFile) {
		return false
	}
	outFile, ok := a.stdout.(*os.File)
	if !ok || !termstyle.IsTTY(outFile) {
		return false
	}
	term := strings.TrimSpace(os.Getenv("TERM"))
	if strings.EqualFold(term, "dumb") {
		return false
	}
	width, height, err := interactiveTerminalSize(outFile)
	if err != nil {
		return false
	}
	return interactiveScreenModeAllowed(term, width, height, hasRemoteSessionEnv(), localeSupportsUnicode())
}

func supportsForcedScreenInteractiveSession(a *App) bool {
	if a == nil {
		return false
	}
	inFile, ok := a.missionInput().(*os.File)
	if !ok || !missionInputIsTTY(inFile) {
		return false
	}
	outFile, ok := a.stdout.(*os.File)
	if !ok || !termstyle.IsTTY(outFile) {
		return false
	}
	term := strings.TrimSpace(os.Getenv("TERM"))
	return !strings.EqualFold(term, "dumb")
}

func interactiveScreenModePreference() string {
	value := strings.ToLower(strings.TrimSpace(os.Getenv("ORXTR_TUI")))
	switch value {
	case "screen", "full", "rich":
		return "screen"
	case "compact":
		return "compact"
	case "line", "plain", "simple":
		return "line"
	default:
		return ""
	}
}

func supportsCompactInteractiveSession(a *App) bool {
	if a == nil {
		return false
	}
	inFile, ok := a.missionInput().(*os.File)
	if !ok || !missionInputIsTTY(inFile) {
		return false
	}
	outFile, ok := a.stdout.(*os.File)
	if !ok || !termstyle.IsTTY(outFile) {
		return false
	}
	term := strings.TrimSpace(os.Getenv("TERM"))
	return !strings.EqualFold(term, "dumb")
}

func interactiveScreenModeAllowed(term string, width, height int, remote, unicode bool) bool {
	if strings.EqualFold(strings.TrimSpace(term), "dumb") {
		return false
	}
	if remote {
		return false
	}
	if !unicode {
		return false
	}
	if width < 60 || height < 12 {
		return false
	}
	return true
}

func hasRemoteSessionEnv() bool {
	for _, key := range []string{"SSH_CONNECTION", "SSH_TTY", "SSH_CLIENT"} {
		if strings.TrimSpace(os.Getenv(key)) != "" {
			return true
		}
	}
	return false
}

func localeSupportsUnicode() bool {
	for _, key := range []string{"LC_ALL", "LC_CTYPE", "LANG"} {
		value := strings.ToLower(strings.TrimSpace(os.Getenv(key)))
		if value == "" {
			continue
		}
		return strings.Contains(value, "utf-8") || strings.Contains(value, "utf8")
	}
	return true
}

func (a *App) presentScreenPage(page screenInteractivePage) (bool, error) {
	session := a.interactiveSession()
	defer closeInteractiveSession(session)
	presenter, ok := session.(interactivePagePresenter)
	if !ok {
		return false, nil
	}
	return presenter.PresentPage(page)
}

func (a *App) renderInteractiveSummary(title string, lines []string) {
	if strings.TrimSpace(title) != "" {
		_, _ = fmt.Fprintln(a.stdout)
		_, _ = fmt.Fprintln(a.stdout, title)
	}
	for _, line := range lines {
		if strings.TrimSpace(line) == "" {
			continue
		}
		_, _ = fmt.Fprintf(a.stdout, "  - %s\n", line)
	}
	_, _ = fmt.Fprintln(a.stdout)
}

// runInteractiveHubCommand executes action within the interactive hub context.
// On failure it renders the error as a Summary and returns 0 so the hub menu
// stays open instead of propagating the exit code upward.
func (a *App) runInteractiveHubCommand(session interactiveSession, action func() int) int {
	if session == nil || action == nil {
		if action == nil {
			return 0
		}
		return action()
	}
	var stderr bytes.Buffer
	originalStderr := a.stderr
	originalErrStyle := a.errStyle
	a.stderr = &stderr
	a.errStyle = termstyle.New(a.stderr, "never")
	defer func() {
		a.stderr = originalStderr
		a.errStyle = originalErrStyle
	}()
	code := action()
	if code == 0 {
		return 0
	}
	title, lines := interactiveCommandFailureSummary(stderr.String(), code)
	session.Summary(title, lines)
	return 0
}

func interactiveCommandFailureSummary(stderrOutput string, code int) (string, []string) {
	lines := make([]string, 0, 4)
	for _, line := range strings.Split(stderrOutput, "\n") {
		line = sanitizeInteractiveSummaryLine(strings.TrimSpace(line))
		if line == "" {
			continue
		}
		lines = append(lines, line)
	}
	if len(lines) == 0 {
		lines = append(lines, fmt.Sprintf("The selected action exited with code %d.", code))
	}
	return "Action failed", lines
}

func sanitizeInteractiveSummaryLine(line string) string {
	if !strings.HasPrefix(line, "Error: ") {
		return line
	}
	start := strings.LastIndex(line, " [")
	if start < 0 || !strings.HasSuffix(line, "]") {
		return line
	}
	code := line[start+2 : len(line)-1]
	if code == "" || strings.Contains(code, " ") {
		return line
	}
	if !strings.HasPrefix(code, "E_") {
		return line
	}
	return strings.TrimSpace(line[:start])
}

func (a *App) runHomeHub(ctx context.Context) int {
	if code := a.ensureInteractiveWorkspaceInitialized(ctx); code != 0 {
		return code
	}
	session := a.interactiveSession()
	defer closeInteractiveSession(session)
	for {
		choice, ok, err := session.Select(interactiveSelectPromptView{Label: "orxtr", Options: homeHubOptions()})
		if err != nil {
			return a.renderError(err)
		}
		if !ok || choice == "quit" {
			return 0
		}
		switch choice {
		case "mission":
			if code := a.runMissionHub(ctx); code != 0 {
				return code
			}
		case "config":
			if code := a.runConfigHub(ctx); code != 0 {
				return code
			}
		case "doctor":
			if code := a.runDoctor(ctx, nil); code != 0 {
				return code
			}
		case "reference":
			if code := a.presentReferenceHomePage(); code != 0 {
				return code
			}
		}
	}
}

func (a *App) presentReferenceHomePage() int {
	page := buildReferenceScreenPage(refdocs.ReferenceMarkdown)
	if presented, err := a.presentScreenPage(page); err != nil {
		return a.renderError(err)
	} else if presented {
		return 0
	}
	if _, err := fmt.Fprint(a.stdout, refdocs.ReferenceMarkdown); err != nil {
		return a.renderError(Wrap(CodeInternal, "write embedded reference", err))
	}
	return 0
}

func buildReferenceScreenPage(markdown string) screenInteractivePage {
	body := strings.Split(strings.TrimRight(markdown, "\n"), "\n")
	return screenInteractivePage{
		Title: "Reference",
		SummaryLines: []string{
			"Embedded operational reference for this installed orxtr build.",
			"Source: docs/reference.md.",
		},
		BodyTitle:   "Guide",
		BodyLines:   body,
		FooterLines: screenDismissFooter(true),
	}
}

func (a *App) ensureInteractiveWorkspaceInitialized(ctx context.Context) int {
	if a == nil || !a.interactiveEnabled() {
		return 0
	}
	cwd, err := osGetwd()
	if err != nil {
		return a.renderError(Wrap(CodeInternal, "resolve current directory", err))
	}
	workspace, err := ResolveInitWorkspace(cwd)
	if err != nil {
		return a.renderError(err)
	}
	if FileExists(filepath.Join(workspace.WorkspaceRoot, ".orxtr", "config.toml")) {
		return 0
	}
	return a.runInit(ctx, nil)
}

func closeInteractiveSession(session interactiveSession) {
	if session == nil {
		return
	}
	_ = session.Close()
}
