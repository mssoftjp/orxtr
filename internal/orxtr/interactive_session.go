package orxtr

import (
	"bufio"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/mssoftjp/orxtr/internal/termstyle"
)

type lineInteractiveSession struct {
	app    *App
	reader *bufio.Reader
}

type compactInteractiveSession struct {
	app                 *App
	reader              *bufio.Reader
	pendingSummaryTitle string
	pendingSummaryLines []string
}

type screenInteractiveSession struct {
	app                 *App
	reader              *bufio.Reader
	raw                 *interactiveRawScreen
	pendingSummaryTitle string
	pendingSummaryLines []string
}

type interactiveRawScreen struct {
	input   *interactiveInputReader
	resize  <-chan struct{}
	cleanup func()
}

type interactiveInputReader struct {
	reader *bufio.Reader
	file   *os.File
}

type screenSelectInputResult struct {
	key screenSelectInput
	err error
}

type screenTextInputResult struct {
	key screenTextKey
	err error
}

type screenConfirmInputResult struct {
	key screenConfirmKey
	err error
}

type screenPageInputResult struct {
	key screenPageKey
	err error
}

func (s *lineInteractiveSession) Select(view interactiveSelectPromptView) (string, bool, error) {
	if s == nil || s.app == nil {
		return "", false, nil
	}
	printed := false
	return runInteractiveSelectLine(s.reader, view,
		func() {
			if !printed {
				fmt.Fprintln(s.app.stdout, view.Label)
				for _, line := range buildScreenSelectBody(view) {
					fmt.Fprintln(s.app.stdout, "  "+line)
				}
				if len(view.DetailLines) > 0 {
					fmt.Fprintln(s.app.stdout)
					title := strings.TrimSpace(view.DetailTitle)
					if title == "" {
						title = "Details"
					}
					fmt.Fprintf(s.app.stdout, "[%s]\n", title)
					for _, line := range view.DetailLines {
						fmt.Fprintln(s.app.stdout, "  "+line)
					}
				}
				printed = true
			}
			if view.AllowBack {
				fmt.Fprintln(s.app.stdout, "  back. Return to the previous step")
			}
			fmt.Fprint(s.app.stdout, "> ")
		},
		func() {},
		func() { fmt.Fprintln(s.app.stdout, "enter a number from the list") },
	)
}

func (s *lineInteractiveSession) Text(view interactiveTextPromptView) (string, bool, error) {
	if s == nil || s.app == nil {
		return "", false, nil
	}
	return runInteractiveTextLine(s.reader, view,
		func() {
			prompt := view.Label
			if strings.TrimSpace(view.Default) != "" {
				prompt += fmt.Sprintf(" [%s]", view.Default)
			}
			prompt += ": "
			fmt.Fprint(s.app.stdout, prompt)
		},
		func() {},
		func() { fmt.Fprintln(s.app.stdout, "input is required") },
	)
}

func (s *lineInteractiveSession) Confirm(view interactiveConfirmPromptView) (bool, bool, error) {
	if s == nil || s.app == nil {
		return false, false, nil
	}
	suffix := "[y/N]"
	if view.DefaultYes {
		suffix = "[Y/n]"
	}
	return runInteractiveConfirmLine(s.reader, view,
		func() { fmt.Fprintf(s.app.stdout, "%s %s ", view.Label, suffix) },
		func() {},
		func() { fmt.Fprintln(s.app.stdout, "enter y or n") },
	)
}

func (s *lineInteractiveSession) Summary(title string, lines []string) {
	if s == nil || s.app == nil {
		return
	}
	s.app.renderInteractiveSummary(title, lines)
}

func (s *lineInteractiveSession) Close() error { return nil }

func (s *lineInteractiveSession) PresentPage(page screenInteractivePage) (bool, error) {
	if s == nil || s.app == nil || !s.app.interactiveEnabled() {
		return false, nil
	}
	inFile, ok := s.app.missionInput().(*os.File)
	if !ok || !missionInputIsTTY(inFile) {
		return false, nil
	}
	outFile, ok := s.app.stdout.(*os.File)
	if !ok || !termstyle.IsTTY(outFile) {
		return false, nil
	}
	page = compactInteractivePage(page)
	offset := 0
	for {
		width, height := screenInteractiveDimensions(s.app)
		lines := buildScreenInteractivePage(page, width)
		viewport, nextOffset := buildScreenPageViewport(lines, height, offset)
		offset = nextOffset
		interactiveClearPage(s.app.stdout)
		writeInteractiveLines(s.app.stdout, viewport)
		if status := screenPageStatusLine(offset, len(lines), len(viewport), false); strings.TrimSpace(status) != "" {
			writeInteractiveLine(s.app.stdout, status)
		}
		fmt.Fprint(s.app.stdout, "> ")
		key, err := readCompactPageKey(s.reader)
		if err != nil {
			return true, Wrap(CodeInternal, "read line page navigation", err)
		}
		nextOffset, closePage := nextScreenPageOffset(offset, len(lines), len(viewport), key)
		offset = nextOffset
		if closePage {
			return true, nil
		}
	}
}

func (s *lineInteractiveSession) RenderPage(page screenInteractivePage) {
	if s == nil || s.app == nil {
		return
	}
	width, _ := screenInteractiveDimensions(s.app)
	for _, line := range buildScreenInteractivePage(compactInteractivePage(page), width) {
		fmt.Fprintln(s.app.stdout, line)
	}
	fmt.Fprintln(s.app.stdout)
}

func (s *compactInteractiveSession) Select(view interactiveSelectPromptView) (string, bool, error) {
	if s == nil || s.app == nil {
		return "", false, nil
	}
	return runInteractiveSelectLine(s.reader, view,
		func() {
			s.renderSelectView(view, "")
			fmt.Fprint(s.app.stdout, "> ")
		},
		s.clearPendingSummary,
		func() {
			s.pendingSummaryTitle = "Invalid selection"
			s.pendingSummaryLines = []string{"Enter a listed number, label, or value."}
		},
	)
}

func (s *compactInteractiveSession) Text(view interactiveTextPromptView) (string, bool, error) {
	if s == nil || s.app == nil {
		return "", false, nil
	}
	return runInteractiveTextLine(s.reader, view,
		func() {
			s.render(interactiveTextPageTitle(view), view.Label, nil, screenTextFooter(view, false))
		},
		s.clearPendingSummary,
		func() {
			s.pendingSummaryTitle = "Input required"
			s.pendingSummaryLines = []string{"This field cannot be empty."}
		},
	)
}

func (s *compactInteractiveSession) Confirm(view interactiveConfirmPromptView) (bool, bool, error) {
	if s == nil || s.app == nil {
		return false, false, nil
	}
	suffix := "[y/N]"
	if view.DefaultYes {
		suffix = "[Y/n]"
	}
	return runInteractiveConfirmLine(s.reader, view,
		func() { s.render(view.Label, "", nil, screenConfirmFooter(suffix, false)) },
		s.clearPendingSummary,
		func() {
			s.pendingSummaryTitle = "Invalid confirmation"
			s.pendingSummaryLines = []string{"Enter y or n."}
		},
	)
}

func (s *compactInteractiveSession) Summary(title string, lines []string) {
	if s == nil {
		return
	}
	s.pendingSummaryTitle = strings.TrimSpace(title)
	s.pendingSummaryLines = append([]string(nil), lines...)
}

func (s *compactInteractiveSession) Close() error { return nil }

func (s *compactInteractiveSession) PresentPage(page screenInteractivePage) (bool, error) {
	if s == nil || s.app == nil || !supportsCompactInteractiveSession(s.app) {
		return false, nil
	}
	page = compactInteractivePage(page)
	offset := 0
	for {
		width, height := screenInteractiveDimensions(s.app)
		lines := buildScreenInteractivePage(page, width)
		viewport, nextOffset := buildScreenPageViewport(lines, height, offset)
		offset = nextOffset
		interactiveClearPage(s.app.stdout)
		writeInteractiveLines(s.app.stdout, viewport)
		if status := screenPageStatusLine(offset, len(lines), len(viewport), false); strings.TrimSpace(status) != "" {
			writeInteractiveLine(s.app.stdout, status)
		}
		fmt.Fprint(s.app.stdout, "> ")
		key, err := readCompactPageKey(s.reader)
		if err != nil {
			return true, Wrap(CodeInternal, "read compact page navigation", err)
		}
		nextOffset, closePage := nextScreenPageOffset(offset, len(lines), len(viewport), key)
		offset = nextOffset
		if closePage {
			return true, nil
		}
	}
}

func (s *compactInteractiveSession) RenderPage(page screenInteractivePage) {
	if s == nil || s.app == nil {
		return
	}
	width, _ := screenInteractiveDimensions(s.app)
	lines := buildScreenInteractivePage(compactInteractivePage(page), width)
	interactiveClearPage(s.app.stdout)
	writeInteractiveLines(s.app.stdout, lines)
}

func (s *screenInteractiveSession) Select(view interactiveSelectPromptView) (string, bool, error) {
	if s == nil || s.app == nil {
		return "", false, nil
	}
	if raw, err := s.ensureRaw(); err == nil {
		return s.selectRaw(view, raw.input, raw.resize)
	}
	return runInteractiveSelectLine(s.reader, view,
		func() { s.renderSelectView(view, "") },
		s.clearPendingSummary,
		func() {
			s.pendingSummaryTitle = "Invalid selection"
			s.pendingSummaryLines = []string{"Enter a listed number, label, or value."}
		},
	)
}

func (s *screenInteractiveSession) selectRaw(view interactiveSelectPromptView, reader *interactiveInputReader, resize <-chan struct{}) (string, bool, error) {
	if len(view.Options) == 0 {
		return "", false, nil
	}
	query := []rune{}
	selected := 0
	for {
		if screenResizePending(resize) {
			continue
		}
		filtered := filterInteractiveOptions(view.Options, string(query))
		if len(filtered) == 0 {
			selected = 0
		} else if selected >= len(filtered) {
			selected = len(filtered) - 1
		}
		s.renderSelect(view, filtered, selected, string(query))
		keyResult, ok, err := readNextScreenSelectInput(reader, resize)
		if err != nil {
			return "", false, Wrap(CodeInternal, "read interactive selection", err)
		}
		if !ok {
			continue
		}
		switch keyResult.Kind {
		case screenSelectInputUp:
			if len(filtered) == 0 {
				continue
			}
			if selected == 0 {
				selected = len(filtered) - 1
			} else {
				selected--
			}
		case screenSelectInputDown:
			if len(filtered) == 0 {
				continue
			}
			selected = (selected + 1) % len(filtered)
		case screenSelectInputSubmit:
			if len(filtered) == 0 {
				continue
			}
			s.clearPendingSummary()
			return filtered[selected].Value, true, nil
		case screenSelectInputEscape:
			s.clearPendingSummary()
			if view.AllowBack {
				return interactiveBackValue, true, nil
			}
			return "", false, nil
		case screenSelectInputCancel:
			s.clearPendingSummary()
			return "", false, nil
		case screenSelectInputBack:
			if view.AllowBack {
				s.clearPendingSummary()
				return interactiveBackValue, true, nil
			}
		case screenSelectInputBackspace:
			if len(query) > 0 {
				query = query[:len(query)-1]
			}
			selected = 0
		case screenSelectInputInsert:
			query = append(query, keyResult.Rune)
			selected = 0
		default:
			s.pendingSummaryTitle = "Navigation"
			line := "Use arrow keys to move, type to filter, Backspace clears the filter, Enter to select, Esc or q cancels."
			if view.AllowBack {
				line = "Use arrow keys to move, Esc or Left goes back, type to filter, Backspace clears the filter, Enter to select, q cancels."
			}
			s.pendingSummaryLines = []string{line}
		}
	}
}

func (s *screenInteractiveSession) Text(view interactiveTextPromptView) (string, bool, error) {
	if s == nil || s.app == nil {
		return "", false, nil
	}
	if raw, err := s.ensureRaw(); err == nil {
		return s.textRaw(view, raw.input, raw.resize)
	}
	return runInteractiveTextLine(s.reader, view,
		func() {
			s.render(interactiveTextPageTitle(view), view.Label, nil, screenTextFooter(view, false))
			prompt := view.Label
			if strings.TrimSpace(view.Default) != "" {
				prompt += fmt.Sprintf(" [%s]", view.Default)
			}
			prompt += ": "
			fmt.Fprint(s.app.stdout, prompt)
		},
		s.clearPendingSummary,
		func() {
			s.pendingSummaryTitle = "Input required"
			s.pendingSummaryLines = []string{"This field cannot be empty."}
		},
	)
}

func (s *screenInteractiveSession) textRaw(view interactiveTextPromptView, reader *interactiveInputReader, resize <-chan struct{}) (string, bool, error) {
	current := []rune{}
	cursor := 0
	for {
		if screenResizePending(resize) {
			continue
		}
		body := []string{}
		if strings.TrimSpace(view.Default) != "" {
			body = append(body, fmt.Sprintf("Default: %s", view.Default))
		}
		if len(current) == 0 && strings.TrimSpace(view.Default) != "" {
			body = append(body, "Value: (empty — Enter to use default)")
		} else {
			body = append(body, "Value: "+renderScreenTextValue(current, cursor, 64))
		}
		s.render(interactiveTextPageTitle(view), view.Label, body, screenTextFooter(view, true))
		key, ok, err := readNextScreenTextInput(reader, resize)
		if err != nil {
			return "", false, Wrap(CodeInternal, "read interactive input", err)
		}
		if !ok {
			continue
		}
		switch key.Kind {
		case screenTextKeyInsert:
			current, cursor = applyScreenTextEdit(current, cursor, key)
		case screenTextKeyBackspace, screenTextKeyLeft, screenTextKeyRight, screenTextKeyHome, screenTextKeyEnd:
			current, cursor = applyScreenTextEdit(current, cursor, key)
		case screenTextKeySubmit:
			value := strings.TrimSpace(string(current))
			if value == "" {
				if strings.TrimSpace(view.Default) != "" {
					s.clearPendingSummary()
					return view.Default, true, nil
				}
				if view.AllowEmpty {
					s.clearPendingSummary()
					return "", true, nil
				}
				s.pendingSummaryTitle = "Input required"
				s.pendingSummaryLines = []string{"This field cannot be empty."}
				continue
			}
			s.clearPendingSummary()
			return value, true, nil
		case screenTextKeyCancel:
			s.clearPendingSummary()
			return "", false, nil
		}
	}
}

func (s *screenInteractiveSession) Confirm(view interactiveConfirmPromptView) (bool, bool, error) {
	if s == nil || s.app == nil {
		return false, false, nil
	}
	if raw, err := s.ensureRaw(); err == nil {
		return s.confirmRaw(view, raw.input, raw.resize)
	}
	suffix := "[y/N]"
	if view.DefaultYes {
		suffix = "[Y/n]"
	}
	return runInteractiveConfirmLine(s.reader, view,
		func() {
			s.render(view.Label, "", nil, screenConfirmFooter(suffix, false))
			fmt.Fprintf(s.app.stdout, "%s %s ", view.Label, suffix)
		},
		s.clearPendingSummary,
		func() {
			s.pendingSummaryTitle = "Invalid confirmation"
			s.pendingSummaryLines = []string{"Enter y or n."}
		},
	)
}

func (s *screenInteractiveSession) confirmRaw(view interactiveConfirmPromptView, reader *interactiveInputReader, resize <-chan struct{}) (bool, bool, error) {
	suffix := "[y/N]"
	if view.DefaultYes {
		suffix = "[Y/n]"
	}
	for {
		if screenResizePending(resize) {
			continue
		}
		s.render(view.Label, "", nil, screenConfirmFooter(suffix, true))
		key, ok, err := readNextScreenConfirmInput(reader, resize)
		if err != nil {
			return false, false, Wrap(CodeInternal, "read interactive confirmation", err)
		}
		if !ok {
			continue
		}
		switch key {
		case screenConfirmKeyYes:
			s.clearPendingSummary()
			return true, true, nil
		case screenConfirmKeyNo:
			s.clearPendingSummary()
			return false, true, nil
		case screenConfirmKeySubmit:
			s.clearPendingSummary()
			return view.DefaultYes, true, nil
		case screenConfirmKeyCancel:
			s.clearPendingSummary()
			return false, false, nil
		default:
			s.pendingSummaryTitle = "Invalid confirmation"
			s.pendingSummaryLines = []string{"Press y, n, Enter, or Esc."}
		}
	}
}

func (s *screenInteractiveSession) Summary(title string, lines []string) {
	if s == nil {
		return
	}
	s.pendingSummaryTitle = strings.TrimSpace(title)
	s.pendingSummaryLines = append([]string(nil), lines...)
}

func (s *screenInteractiveSession) Close() error {
	if s == nil || s.raw == nil {
		return nil
	}
	s.raw.cleanup()
	s.raw = nil
	return nil
}

func (s *screenInteractiveSession) PresentPage(page screenInteractivePage) (bool, error) {
	if s == nil || s.app == nil || !supportsScreenInteractiveSession(s.app) {
		return false, nil
	}
	raw, err := s.ensureRaw()
	if err != nil {
		return false, nil
	}
	offset := 0
	for {
		if screenResizePending(raw.resize) {
			continue
		}
		width, height := screenInteractiveDimensions(s.app)
		lines := buildScreenInteractivePage(page, width)
		viewport, nextOffset := buildScreenPageViewport(lines, height, offset)
		offset = nextOffset
		interactiveClearPage(s.app.stdout)
		writeInteractiveLines(s.app.stdout, viewport)
		if status := screenPageStatusLine(offset, len(lines), len(viewport), true); strings.TrimSpace(status) != "" {
			writeInteractiveLine(s.app.stdout, status)
		}
		key, ok, err := readNextScreenPageInput(raw.input, raw.resize)
		if err != nil {
			return true, Wrap(CodeInternal, "read interactive page dismissal", err)
		}
		if !ok {
			continue
		}
		nextOffset, closePage := nextScreenPageOffset(offset, len(lines), len(viewport), key)
		offset = nextOffset
		if closePage {
			return true, nil
		}
	}
}

func (s *screenInteractiveSession) RenderPage(page screenInteractivePage) {
	if s == nil || s.app == nil {
		return
	}
	page = compactInteractivePage(page)
	width, height := screenInteractiveDimensions(s.app)
	lines := buildScreenInteractivePage(page, width)
	viewport, _ := buildScreenPageViewport(lines, height, 0)
	interactiveClearPage(s.app.stdout)
	writeInteractiveLines(s.app.stdout, viewport)
}

func (s *screenInteractiveSession) ensureRaw() (*interactiveRawScreen, error) {
	if s == nil {
		return nil, os.ErrInvalid
	}
	if s.raw != nil {
		return s.raw, nil
	}
	raw, err := s.activateRawScreen()
	if err != nil {
		return nil, err
	}
	s.raw = raw
	return raw, nil
}

func (s *screenInteractiveSession) activateRawScreen() (*interactiveRawScreen, error) {
	if s == nil || s.app == nil {
		return nil, os.ErrInvalid
	}
	inputFile, ok := s.app.missionInput().(*os.File)
	if !ok {
		return nil, os.ErrInvalid
	}
	state, err := makeInteractiveRaw(inputFile)
	if err != nil {
		return nil, err
	}
	rawFile, err := duplicateInteractiveInputFile(inputFile)
	if err != nil {
		_ = restoreInteractiveRaw(inputFile, state)
		return nil, err
	}
	cleanup, resize := installInteractiveRawScreenCleanup(inputFile, s.app.stdout, state)
	return &interactiveRawScreen{
		input: &interactiveInputReader{
			reader: bufio.NewReader(rawFile),
			file:   rawFile,
		},
		resize: resize,
		cleanup: func() {
			_ = rawFile.Close()
			cleanup()
		},
	}, nil
}

func installInteractiveRawScreenCleanup(inputFile *os.File, output io.Writer, state *interactiveRawState) (func(), <-chan struct{}) {
	fmt.Fprint(output, "\033[?1049h\033[H")
	var restoreOnce sync.Once
	restore := func() {
		restoreOnce.Do(func() {
			fmt.Fprint(output, "\033[?1049l")
			_ = restoreInteractiveRaw(inputFile, state)
		})
	}
	sigCh := make(chan os.Signal, 1)
	resizeCh := make(chan struct{}, 1)
	signal.Notify(sigCh, os.Interrupt, syscall.SIGTERM, syscall.SIGTSTP, syscall.SIGWINCH)
	done := make(chan struct{})
	go func() {
		for {
			select {
			case sig := <-sigCh:
				if sig == syscall.SIGWINCH {
					select {
					case resizeCh <- struct{}{}:
					default:
					}
					continue
				}
				restore()
				signal.Reset(sig)
				if signalValue, ok := sig.(syscall.Signal); ok {
					_ = syscall.Kill(os.Getpid(), signalValue)
				}
				return
			case <-done:
				return
			}
		}
	}()
	return func() {
		close(done)
		signal.Stop(sigCh)
		restore()
	}, resizeCh
}

func duplicateInteractiveInputFile(inputFile *os.File) (*os.File, error) {
	if inputFile == nil {
		return nil, os.ErrInvalid
	}
	fd, err := syscall.Dup(int(inputFile.Fd()))
	if err != nil {
		return nil, err
	}
	return os.NewFile(uintptr(fd), inputFile.Name()), nil
}

func startScreenSelectInputReader(reader *bufio.Reader, done <-chan struct{}) <-chan screenSelectInputResult {
	ch := make(chan screenSelectInputResult, 1)
	input := newBufferedInteractiveInputReader(reader)
	go func() {
		defer close(ch)
		for {
			key, err := readScreenSelectInput(input)
			select {
			case ch <- screenSelectInputResult{key: key, err: err}:
			case <-done:
				return
			}
			if err != nil {
				return
			}
		}
	}()
	return ch
}

func startScreenTextInputReader(reader *bufio.Reader, done <-chan struct{}) <-chan screenTextInputResult {
	ch := make(chan screenTextInputResult, 1)
	input := newBufferedInteractiveInputReader(reader)
	go func() {
		defer close(ch)
		for {
			key, err := readScreenTextKey(input)
			select {
			case ch <- screenTextInputResult{key: key, err: err}:
			case <-done:
				return
			}
			if err != nil {
				return
			}
		}
	}()
	return ch
}

func startScreenConfirmInputReader(reader *bufio.Reader, done <-chan struct{}) <-chan screenConfirmInputResult {
	ch := make(chan screenConfirmInputResult, 1)
	input := newBufferedInteractiveInputReader(reader)
	go func() {
		defer close(ch)
		for {
			key, err := readScreenConfirmKey(input)
			select {
			case ch <- screenConfirmInputResult{key: key, err: err}:
			case <-done:
				return
			}
			if err != nil {
				return
			}
		}
	}()
	return ch
}

func startScreenPageInputReader(reader *bufio.Reader, done <-chan struct{}) <-chan screenPageInputResult {
	ch := make(chan screenPageInputResult, 1)
	input := newBufferedInteractiveInputReader(reader)
	go func() {
		defer close(ch)
		for {
			key, err := readScreenPageKey(input)
			select {
			case ch <- screenPageInputResult{key: key, err: err}:
			case <-done:
				return
			}
			if err != nil {
				return
			}
		}
	}()
	return ch
}

func nextScreenSelectInput(inputs <-chan screenSelectInputResult, resize <-chan struct{}) (screenSelectInput, bool, error) {
	for {
		select {
		case <-resize:
			return screenSelectInput{}, false, nil
		case result, ok := <-inputs:
			if !ok {
				return screenSelectInput{}, false, io.EOF
			}
			return result.key, true, result.err
		}
	}
}

func nextScreenTextInput(inputs <-chan screenTextInputResult, resize <-chan struct{}) (screenTextKey, bool, error) {
	for {
		select {
		case <-resize:
			return screenTextKey{}, false, nil
		case result, ok := <-inputs:
			if !ok {
				return screenTextKey{}, false, io.EOF
			}
			return result.key, true, result.err
		}
	}
}

func nextScreenConfirmInput(inputs <-chan screenConfirmInputResult, resize <-chan struct{}) (screenConfirmKey, bool, error) {
	for {
		select {
		case <-resize:
			return screenConfirmKeyUnknown, false, nil
		case result, ok := <-inputs:
			if !ok {
				return screenConfirmKeyUnknown, false, io.EOF
			}
			return result.key, true, result.err
		}
	}
}

func nextScreenPageInput(inputs <-chan screenPageInputResult, resize <-chan struct{}) (screenPageKey, bool, error) {
	for {
		select {
		case <-resize:
			return screenPageKeyUnknown, false, nil
		case result, ok := <-inputs:
			if !ok {
				return screenPageKeyUnknown, false, io.EOF
			}
			return result.key, true, result.err
		}
	}
}

func screenResizePending(resize <-chan struct{}) bool {
	if resize == nil {
		return false
	}
	select {
	case <-resize:
		return true
	default:
		return false
	}
}

func (r *interactiveInputReader) ReadByte() (byte, error) {
	if r == nil || r.reader == nil {
		return 0, io.EOF
	}
	return r.reader.ReadByte()
}

func (r *interactiveInputReader) UnreadByte() error {
	if r == nil || r.reader == nil {
		return io.EOF
	}
	return r.reader.UnreadByte()
}

func (r *interactiveInputReader) ReadRune() (rune, int, error) {
	if r == nil || r.reader == nil {
		return 0, 0, io.EOF
	}
	return r.reader.ReadRune()
}

func (r *interactiveInputReader) Buffered() int {
	if r == nil || r.reader == nil {
		return 0
	}
	return r.reader.Buffered()
}

func (r *interactiveInputReader) ReadByteWithTimeout(timeout time.Duration) (byte, bool, error) {
	if r == nil || r.reader == nil {
		return 0, false, io.EOF
	}
	if r.reader.Buffered() > 0 {
		b, err := r.reader.ReadByte()
		return b, true, err
	}
	if r.file == nil {
		return 0, false, nil
	}
	ready, err := interactiveInputReady(r.file, timeout)
	if err != nil {
		return 0, false, err
	}
	if !ready {
		return 0, false, nil
	}
	b, err := r.reader.ReadByte()
	return b, true, err
}

func newBufferedInteractiveInputReader(reader *bufio.Reader) *interactiveInputReader {
	return &interactiveInputReader{reader: reader}
}

func readNextScreenSelectInput(reader *interactiveInputReader, resize <-chan struct{}) (screenSelectInput, bool, error) {
	if screenResizePending(resize) {
		return screenSelectInput{}, false, nil
	}
	key, err := readScreenSelectInput(reader)
	return key, true, err
}

func readNextScreenTextInput(reader *interactiveInputReader, resize <-chan struct{}) (screenTextKey, bool, error) {
	if screenResizePending(resize) {
		return screenTextKey{}, false, nil
	}
	key, err := readScreenTextKey(reader)
	return key, true, err
}

func readNextScreenConfirmInput(reader *interactiveInputReader, resize <-chan struct{}) (screenConfirmKey, bool, error) {
	if screenResizePending(resize) {
		return screenConfirmKeyUnknown, false, nil
	}
	key, err := readScreenConfirmKey(reader)
	return key, true, err
}

func readNextScreenPageInput(reader *interactiveInputReader, resize <-chan struct{}) (screenPageKey, bool, error) {
	if screenResizePending(resize) {
		return screenPageKeyUnknown, false, nil
	}
	key, err := readScreenPageKey(reader)
	return key, true, err
}

func runInteractiveSelectLine(reader *bufio.Reader, view interactiveSelectPromptView, render func(), clear func(), invalid func()) (string, bool, error) {
	if len(view.Options) == 0 {
		return "", false, nil
	}
	for {
		render()
		line, eof, err := readMissionReviewLine(reader)
		if err != nil {
			return "", false, Wrap(CodeInternal, "read interactive selection", err)
		}
		line = strings.TrimSpace(line)
		switch {
		case strings.EqualFold(line, "cancel"),
			strings.EqualFold(line, "q"),
			strings.EqualFold(line, "quit"),
			strings.EqualFold(line, "close"),
			strings.EqualFold(line, "exit"):
			clear()
			return "", false, nil
		}
		if line == "" {
			if eof {
				clear()
				return "", false, nil
			}
			clear()
			return "", false, nil
		}
		if view.AllowBack && strings.EqualFold(line, "back") {
			clear()
			return interactiveBackValue, true, nil
		}
		if value, ok := resolveInteractiveSelectValue(line, view.Options); ok {
			clear()
			return value, true, nil
		}
		invalid()
	}
}

func resolveInteractiveSelectValue(input string, options []interactiveOption) (string, bool) {
	if idx, err := strconv.Atoi(strings.TrimSpace(input)); err == nil && idx >= 1 && idx <= len(options) {
		return options[idx-1].Value, true
	}
	for _, option := range options {
		if strings.EqualFold(input, option.Value) || strings.EqualFold(input, option.Label) {
			return option.Value, true
		}
	}
	filtered := filterInteractiveOptions(options, input)
	if len(filtered) == 1 {
		return filtered[0].Value, true
	}
	return "", false
}

func filterInteractiveOptions(options []interactiveOption, query string) []interactiveOption {
	query = strings.ToLower(strings.TrimSpace(query))
	if query == "" {
		return append([]interactiveOption(nil), options...)
	}
	filtered := make([]interactiveOption, 0, len(options))
	for _, option := range options {
		haystack := strings.ToLower(strings.Join([]string{option.Label, option.Value, option.Desc}, " "))
		if strings.Contains(haystack, query) {
			filtered = append(filtered, option)
		}
	}
	return filtered
}

func runInteractiveTextLine(reader *bufio.Reader, view interactiveTextPromptView, render func(), clear func(), invalid func()) (string, bool, error) {
	for {
		render()
		line, eof, err := readMissionReviewLine(reader)
		if err != nil {
			return "", false, Wrap(CodeInternal, "read interactive input", err)
		}
		line = strings.TrimSpace(line)
		if strings.EqualFold(line, "cancel") {
			clear()
			return "", false, nil
		}
		if view.AllowBack && strings.EqualFold(line, "back") {
			clear()
			return interactiveBackValue, true, nil
		}
		if line == "" && strings.TrimSpace(view.Default) != "" {
			clear()
			return view.Default, true, nil
		}
		if line != "" {
			clear()
			return line, true, nil
		}
		if eof {
			clear()
			return "", false, nil
		}
		if view.AllowEmpty {
			clear()
			return "", true, nil
		}
		invalid()
	}
}

func runInteractiveConfirmLine(reader *bufio.Reader, view interactiveConfirmPromptView, render func(), clear func(), invalid func()) (bool, bool, error) {
	for {
		render()
		line, eof, err := readMissionReviewLine(reader)
		if err != nil {
			return false, false, Wrap(CodeInternal, "read interactive confirmation", err)
		}
		line = strings.ToLower(strings.TrimSpace(line))
		switch line {
		case "":
			if eof {
				clear()
				return false, false, nil
			}
			clear()
			return view.DefaultYes, true, nil
		case "y", "yes":
			clear()
			return true, true, nil
		case "n", "no":
			clear()
			return false, true, nil
		default:
			invalid()
		}
	}
}

func (s *screenInteractiveSession) clearPendingSummary() {
	if s == nil {
		return
	}
	s.pendingSummaryTitle = ""
	s.pendingSummaryLines = nil
}

func (s *compactInteractiveSession) clearPendingSummary() {
	if s == nil {
		return
	}
	s.pendingSummaryTitle = ""
	s.pendingSummaryLines = nil
}

func (s *compactInteractiveSession) render(pageTitle, bodyTitle string, bodyLines, footerLines []string) {
	if s == nil || s.app == nil {
		return
	}
	width, _ := screenInteractiveDimensions(s.app)
	page := buildScreenInteractivePage(screenInteractivePage{
		Title:        pageTitle,
		SummaryTitle: s.pendingSummaryTitle,
		SummaryLines: s.pendingSummaryLines,
		BodyTitle:    bodyTitle,
		BodyLines:    bodyLines,
		FooterLines:  footerLines,
	}, width)
	interactiveClearPage(s.app.stdout)
	writeInteractiveLines(s.app.stdout, page)
	fmt.Fprint(s.app.stdout, "> ")
}

func (s *compactInteractiveSession) renderSelectView(view interactiveSelectPromptView, query string) {
	if s == nil || s.app == nil {
		return
	}
	width, _ := screenInteractiveDimensions(s.app)
	page := buildSelectScreenPage(
		interactiveSelectPageTitle(view),
		view.Label,
		buildScreenSelectBodyWithFilter(view.Label, view.Options, -1, query),
		s.pendingSummaryTitle,
		s.pendingSummaryLines,
		view.DetailTitle,
		view.DetailLines,
		screenSelectFooter(false, view.AllowBack, false),
		width,
	)
	interactiveClearPage(s.app.stdout)
	writeInteractiveLines(s.app.stdout, page)
}

func compactInteractivePage(page screenInteractivePage) screenInteractivePage {
	if sameStringSlice(page.FooterLines, screenDismissFooter(true)) {
		page.FooterLines = screenDismissFooter(false)
	}
	return page
}

func sameStringSlice(left, right []string) bool {
	if len(left) != len(right) {
		return false
	}
	for i := range left {
		if left[i] != right[i] {
			return false
		}
	}
	return true
}

func (s *screenInteractiveSession) render(pageTitle, bodyTitle string, bodyLines, footerLines []string) {
	if s == nil || s.app == nil {
		return
	}
	width, height := screenInteractiveDimensions(s.app)
	page := buildScreenInteractivePage(screenInteractivePage{
		Title:        pageTitle,
		SummaryTitle: s.pendingSummaryTitle,
		SummaryLines: s.pendingSummaryLines,
		BodyTitle:    bodyTitle,
		BodyLines:    bodyLines,
		FooterLines:  footerLines,
	}, width)
	viewport, _ := buildScreenPageViewport(page, height, 0)
	interactiveClearPage(s.app.stdout)
	writeInteractiveLines(s.app.stdout, viewport)
}

func (s *screenInteractiveSession) renderSelectView(view interactiveSelectPromptView, query string) {
	if s == nil || s.app == nil {
		return
	}
	width, height := screenInteractiveDimensions(s.app)
	page := buildSelectScreenPage(
		interactiveSelectPageTitle(view),
		view.Label,
		buildScreenSelectBodyWithFilter(view.Label, view.Options, -1, query),
		s.pendingSummaryTitle,
		s.pendingSummaryLines,
		view.DetailTitle,
		view.DetailLines,
		screenSelectFooter(false, view.AllowBack, false),
		width,
	)
	viewport, _ := buildScreenPageViewport(page, height, 0)
	interactiveClearPage(s.app.stdout)
	writeInteractiveLines(s.app.stdout, viewport)
}

func (s *screenInteractiveSession) renderSelect(view interactiveSelectPromptView, options []interactiveOption, selected int, query string) {
	if s == nil || s.app == nil {
		return
	}
	width, height := screenInteractiveDimensions(s.app)
	wrapWidth := maxInt(20, width-4)
	pageTitle := interactiveSelectPageTitle(view)
	titleLines := buildScreenInteractivePage(screenInteractivePage{Title: pageTitle}, width)[:2]
	summaryLines := append([]string(nil), s.pendingSummaryLines...)
	if strings.TrimSpace(query) != "" {
		summaryLines = append(summaryLines, "Filter: "+query)
	}
	summarySection := []string{}
	if strings.TrimSpace(s.pendingSummaryTitle) != "" || len(summaryLines) > 0 {
		summaryTitle := s.pendingSummaryTitle
		if strings.TrimSpace(summaryTitle) == "" {
			summarySection = appendScreenBlock(nil, summaryLines, wrapWidth)
		} else {
			summarySection = appendScreenSection(nil, summaryTitle, summaryLines, wrapWidth)
		}
	}
	bodyTitle := strings.TrimSpace(view.Label)
	if bodyTitle == "" {
		bodyTitle = "Options"
	}
	bodyHeader := []string{}
	if !sameScreenHeading(pageTitle, bodyTitle) {
		bodyHeader = appendScreenHeading(nil, bodyTitle)
	}
	optionLines := buildScreenSelectOptionLines(options, selected)
	for i, line := range optionLines {
		optionLines[i] = truncateScreenLine(line, wrapWidth)
	}
	detailSection := []string{}
	if len(view.DetailLines) > 0 {
		detailTitle := strings.TrimSpace(view.DetailTitle)
		if detailTitle == "" {
			detailTitle = "Details"
		}
		detailSection = appendScreenSection(nil, detailTitle, view.DetailLines, wrapWidth)
	}
	showFilterHint := len(options) > 3 || strings.TrimSpace(query) != ""
	footerSection := appendScreenBlock(nil, screenSelectFooter(true, view.AllowBack, showFilterHint), wrapWidth)
	reserved := len(titleLines) + len(summarySection) + len(bodyHeader) + len(detailSection) + len(footerSection)
	visibleOptions := maxInt(1, height-reserved)
	selectedLine := screenSelectOptionAnchorLine(options, selected)
	offset := 0
	if len(optionLines) > visibleOptions {
		offset = selectedLine - visibleOptions/2
		offset = clampScreenPageOffset(offset, len(optionLines), visibleOptions)
	}
	end := minInt(len(optionLines), offset+visibleOptions)
	page := append([]string{}, titleLines...)
	page = append(page, summarySection...)
	page = append(page, bodyHeader...)
	for _, line := range optionLines[offset:end] {
		page = append(page, line)
	}
	if len(optionLines) == 0 {
		page = append(page, "  No matching options.")
	}
	page = append(page, detailSection...)
	page = append(page, footerSection...)
	interactiveClearPage(s.app.stdout)
	writeInteractiveLines(s.app.stdout, page)
}

func buildSelectScreenPage(pageTitle string, bodyTitle string, optionLines []string, summaryTitle string, summaryLines []string, detailTitle string, detailLines []string, footerLines []string, width int) []string {
	wrapWidth := width - 2
	if wrapWidth < 20 {
		wrapWidth = 20
	}
	titleLines := buildScreenInteractivePage(screenInteractivePage{Title: pageTitle}, width)[:2]
	page := append([]string{}, titleLines...)
	if strings.TrimSpace(summaryTitle) != "" || len(summaryLines) > 0 {
		if strings.TrimSpace(summaryTitle) == "" {
			page = appendScreenBlock(page, summaryLines, wrapWidth)
		} else {
			page = appendScreenSection(page, summaryTitle, summaryLines, wrapWidth)
		}
	}
	if strings.TrimSpace(bodyTitle) == "" {
		bodyTitle = "Options"
	}
	if !sameScreenHeading(pageTitle, bodyTitle) {
		page = appendScreenHeading(page, bodyTitle)
	}
	if len(optionLines) == 0 {
		page = append(page, "  No matching options.")
	} else {
		for _, line := range optionLines {
			for i, wrapped := range wrapScreenLine(line, wrapWidth) {
				prefix := "  "
				if i > 0 {
					prefix = "    "
				}
				page = append(page, prefix+wrapped)
			}
		}
	}
	if len(detailLines) > 0 {
		if strings.TrimSpace(detailTitle) == "" {
			detailTitle = "Details"
		}
		page = appendScreenSection(page, detailTitle, detailLines, wrapWidth)
	}
	page = appendScreenBlock(page, footerLines, wrapWidth)
	return page
}

func interactiveSelectPageTitle(view interactiveSelectPromptView) string {
	if strings.TrimSpace(view.PageTitle) != "" {
		return view.PageTitle
	}
	return view.Label
}

func interactiveTextPageTitle(view interactiveTextPromptView) string {
	if strings.TrimSpace(view.PageTitle) != "" {
		return view.PageTitle
	}
	return view.Label
}

func interactiveClearPage(w io.Writer) {
	fmt.Fprint(w, "\033[H\033[J")
}

func writeInteractiveLines(w io.Writer, lines []string) {
	for _, line := range lines {
		writeInteractiveLine(w, line)
	}
}

func writeInteractiveLine(w io.Writer, line string) {
	fmt.Fprintln(w, line)
}
