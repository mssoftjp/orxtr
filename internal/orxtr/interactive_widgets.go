package orxtr

import (
	"bufio"
	"bytes"
	"fmt"
	"os"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

type screenSelectInputKind int

const (
	screenSelectInputUnknown screenSelectInputKind = iota
	screenSelectInputUp
	screenSelectInputDown
	screenSelectInputSubmit
	screenSelectInputCancel
	screenSelectInputEscape
	screenSelectInputBack
	screenSelectInputBackspace
	screenSelectInputInsert
)

type screenSelectInput struct {
	Kind screenSelectInputKind
	Rune rune
}

type screenConfirmKey int

const (
	screenConfirmKeyUnknown screenConfirmKey = iota
	screenConfirmKeyYes
	screenConfirmKeyNo
	screenConfirmKeySubmit
	screenConfirmKeyCancel
)

type screenTextKeyKind int

const (
	screenTextKeyUnknown screenTextKeyKind = iota
	screenTextKeyInsert
	screenTextKeyBackspace
	screenTextKeyDelete
	screenTextKeyLeft
	screenTextKeyRight
	screenTextKeyHome
	screenTextKeyEnd
	screenTextKeySubmit
	screenTextKeyCancel
)

type screenTextKey struct {
	Kind screenTextKeyKind
	Rune rune
	Text string
}

type screenPageKey int

const (
	screenPageKeyUnknown screenPageKey = iota
	screenPageKeyUp
	screenPageKeyDown
	screenPageKeyPageUp
	screenPageKeyPageDown
	screenPageKeyHome
	screenPageKeyEnd
	screenPageKeyClose
)

type screenInteractivePage struct {
	Title        string
	Subtitle     string
	SummaryTitle string
	SummaryLines []string
	BodyTitle    string
	BodyLines    []string
	DetailTitle  string
	DetailLines  []string
	FooterTitle  string
	FooterLines  []string
}

func buildScreenSelectBody(view interactiveSelectPromptView) []string {
	lines := make([]string, 0, len(view.Options))
	for i, option := range view.Options {
		line := fmt.Sprintf("%d. %s", i+1, option.Label)
		if desc := strings.TrimSpace(option.Desc); desc != "" {
			line += " - " + desc
		}
		lines = append(lines, line)
	}
	return lines
}

func buildScreenSelectBodyWithCursor(view interactiveSelectPromptView, selected int) []string {
	return buildScreenSelectBodyWithFilter(view.Label, view.Options, selected, "")
}

func buildScreenSelectOptionLines(options []interactiveOption, selected int) []string {
	lines := make([]string, 0, len(options))
	for i, option := range options {
		prefix := "  "
		if i == selected {
			prefix = "> "
		}
		line := fmt.Sprintf("%s%d. %s", prefix, i+1, option.Label)
		if desc := strings.TrimSpace(option.Desc); desc != "" {
			line += " - " + desc
		}
		lines = append(lines, line)
	}
	return lines
}

func screenSelectOptionAnchorLine(options []interactiveOption, selected int) int {
	if selected < 0 {
		return 0
	}
	return selected
}

func buildScreenSelectBodyWithFilter(label string, options []interactiveOption, selected int, query string) []string {
	lines := make([]string, 0, len(options)+2)
	if strings.TrimSpace(query) != "" {
		lines = append(lines, "Filter: "+query)
	}
	if len(options) == 0 {
		lines = append(lines, "No matching options.")
		return lines
	}
	lines = append(lines, buildScreenSelectOptionLines(options, selected)...)
	return lines
}

func screenSelectFooter(raw, allowBack, showFilterHint bool) []string {
	if raw {
		line := "↑↓ move · Enter select · Esc cancel"
		if allowBack {
			line = "↑↓ move · Enter select · Esc/← back · q cancel"
		}
		if showFilterHint {
			line += " · type to filter"
		}
		return []string{line}
	}
	line := "Enter a number, label, or value. Type 'cancel' or 'q', or press Enter on an empty line to cancel."
	if allowBack {
		line = "Enter a number, label, or value. Type 'back' to go back, or type 'cancel' or 'q' to cancel."
	}
	return []string{line}
}

func screenTextFooter(view interactiveTextPromptView, raw bool) []string {
	if raw {
		lines := []string{"Type to edit, Left/Right move, Home/End jump, Backspace deletes, Enter submits, Esc cancels."}
		if view.AllowEmpty {
			lines = append(lines, "Empty input is allowed.")
		}
		if view.AllowBack {
			lines = append(lines, "Type 'back' to return to the previous step.")
		}
		return lines
	}
	if strings.TrimSpace(view.Default) != "" {
		line := "Press Enter to accept the default, or type 'cancel' to cancel."
		if view.AllowBack {
			line = "Press Enter to accept the default, type 'back' to go back, or type 'cancel' to cancel."
		}
		return []string{fmt.Sprintf("Default: %s", view.Default), line}
	}
	if view.AllowBack {
		return []string{"Enter a value and press Enter. Type 'back' to go back, or type 'cancel' to cancel."}
	}
	return []string{"Enter a value and press Enter. Type 'cancel' to cancel."}
}

func screenConfirmFooter(suffix string, raw bool) []string {
	if raw {
		return []string{fmt.Sprintf("Press y or n. Press Enter to use the default %s. Press Esc to cancel.", suffix)}
	}
	return []string{fmt.Sprintf("Enter y or n. Default: %s", suffix)}
}

func screenDismissFooter(raw bool) []string {
	if raw {
		return []string{"Use up/down to scroll. PgUp/PgDn move faster. Press Enter, q, or Esc to close."}
	}
	return []string{"Type up/down/next/prev, pgup/pagedown, or home/end. Press Enter, q, or type 'close' to close."}
}

func readScreenSelectInput(reader *interactiveInputReader) (screenSelectInput, error) {
	b, err := reader.ReadByte()
	if err != nil {
		return screenSelectInput{}, err
	}
	switch b {
	case '\r', '\n':
		return screenSelectInput{Kind: screenSelectInputSubmit}, nil
	case 0x7f, 0x08:
		return screenSelectInput{Kind: screenSelectInputBackspace}, nil
	case 'q', 'Q', 0x03:
		return screenSelectInput{Kind: screenSelectInputCancel}, nil
	case 0x1b:
		next, ok, err := reader.ReadByteWithTimeout(25 * time.Millisecond)
		if err != nil {
			return screenSelectInput{Kind: screenSelectInputEscape}, nil
		}
		if !ok {
			return screenSelectInput{Kind: screenSelectInputEscape}, nil
		}
		if next != '[' && next != 'O' {
			return screenSelectInput{Kind: screenSelectInputEscape}, nil
		}
		final, ok, err := reader.ReadByteWithTimeout(25 * time.Millisecond)
		if err != nil {
			return screenSelectInput{}, err
		}
		if !ok {
			return screenSelectInput{Kind: screenSelectInputEscape}, nil
		}
		switch final {
		case 'A':
			return screenSelectInput{Kind: screenSelectInputUp}, nil
		case 'B':
			return screenSelectInput{Kind: screenSelectInputDown}, nil
		case 'D':
			return screenSelectInput{Kind: screenSelectInputBack}, nil
		default:
			return screenSelectInput{Kind: screenSelectInputUnknown}, nil
		}
	default:
		if b < 0x80 {
			r := rune(b)
			if !unicode.IsControl(r) {
				return screenSelectInput{Kind: screenSelectInputInsert, Rune: r}, nil
			}
			return screenSelectInput{Kind: screenSelectInputUnknown}, nil
		}
		if err := reader.UnreadByte(); err != nil {
			return screenSelectInput{}, err
		}
		r, _, err := reader.ReadRune()
		if err != nil {
			return screenSelectInput{}, err
		}
		if !unicode.IsControl(r) {
			return screenSelectInput{Kind: screenSelectInputInsert, Rune: r}, nil
		}
		return screenSelectInput{Kind: screenSelectInputUnknown}, nil
	}
}

func readScreenConfirmKey(reader *interactiveInputReader) (screenConfirmKey, error) {
	b, err := reader.ReadByte()
	if err != nil {
		return screenConfirmKeyUnknown, err
	}
	switch b {
	case '\r', '\n':
		return screenConfirmKeySubmit, nil
	case 'y', 'Y':
		return screenConfirmKeyYes, nil
	case 'n', 'N':
		return screenConfirmKeyNo, nil
	case 0x1b, 0x03:
		return screenConfirmKeyCancel, nil
	default:
		return screenConfirmKeyUnknown, nil
	}
}

func readScreenTextKey(reader *interactiveInputReader) (screenTextKey, error) {
	b, err := reader.ReadByte()
	if err != nil {
		return screenTextKey{}, err
	}
	switch b {
	case '\r', '\n':
		return screenTextKey{Kind: screenTextKeySubmit}, nil
	case 0x7f, 0x08:
		return screenTextKey{Kind: screenTextKeyBackspace}, nil
	case 0x01:
		return screenTextKey{Kind: screenTextKeyHome}, nil
	case 0x05:
		return screenTextKey{Kind: screenTextKeyEnd}, nil
	case 0x03:
		return screenTextKey{Kind: screenTextKeyCancel}, nil
	case 0x1b:
		next, ok, err := reader.ReadByteWithTimeout(25 * time.Millisecond)
		if err != nil {
			return screenTextKey{Kind: screenTextKeyCancel}, nil
		}
		if !ok {
			return screenTextKey{Kind: screenTextKeyCancel}, nil
		}
		if next != '[' && next != 'O' {
			return screenTextKey{Kind: screenTextKeyCancel}, nil
		}
		final, ok, err := reader.ReadByteWithTimeout(25 * time.Millisecond)
		if err != nil {
			return screenTextKey{}, err
		}
		if !ok {
			return screenTextKey{Kind: screenTextKeyCancel}, nil
		}
		switch final {
		case 'C':
			return screenTextKey{Kind: screenTextKeyRight}, nil
		case 'D':
			return screenTextKey{Kind: screenTextKeyLeft}, nil
		case 'H':
			return screenTextKey{Kind: screenTextKeyHome}, nil
		case 'F':
			return screenTextKey{Kind: screenTextKeyEnd}, nil
		case '1', '7':
			if _, err := reader.ReadByte(); err != nil {
				return screenTextKey{}, err
			}
			return screenTextKey{Kind: screenTextKeyHome}, nil
		case '2':
			tail, err := reader.ReadByte()
			if err != nil {
				return screenTextKey{}, err
			}
			term, err := reader.ReadByte()
			if err != nil {
				return screenTextKey{}, err
			}
			if tail == '0' && term == '0' {
				if end, err := reader.ReadByte(); err != nil {
					return screenTextKey{}, err
				} else if end == '~' {
					text, err := readBracketedPaste(reader)
					if err != nil {
						return screenTextKey{}, err
					}
					if text == "" {
						return screenTextKey{Kind: screenTextKeyUnknown}, nil
					}
					return screenTextKey{Kind: screenTextKeyInsert, Text: text}, nil
				}
			}
			return screenTextKey{Kind: screenTextKeyUnknown}, nil
		case '3':
			if _, err := reader.ReadByte(); err != nil {
				return screenTextKey{}, err
			}
			return screenTextKey{Kind: screenTextKeyDelete}, nil
		case '4', '8':
			if _, err := reader.ReadByte(); err != nil {
				return screenTextKey{}, err
			}
			return screenTextKey{Kind: screenTextKeyEnd}, nil
		default:
			return screenTextKey{Kind: screenTextKeyUnknown}, nil
		}
	default:
		if b < 0x80 {
			r := rune(b)
			if !unicode.IsControl(r) {
				return screenTextKey{Kind: screenTextKeyInsert, Rune: r, Text: string(r)}, nil
			}
			return screenTextKey{Kind: screenTextKeyUnknown}, nil
		}
		if err := reader.UnreadByte(); err != nil {
			return screenTextKey{}, err
		}
		r, _, err := reader.ReadRune()
		if err != nil {
			return screenTextKey{}, err
		}
		if !unicode.IsControl(r) {
			return screenTextKey{Kind: screenTextKeyInsert, Rune: r, Text: string(r)}, nil
		}
		return screenTextKey{Kind: screenTextKeyUnknown}, nil
	}
}

func readBracketedPaste(reader *interactiveInputReader) (string, error) {
	endMarker := []byte{0x1b, '[', '2', '0', '1', '~'}
	var buf bytes.Buffer
	window := make([]byte, 0, len(endMarker))
	for {
		b, err := reader.ReadByte()
		if err != nil {
			return "", err
		}
		buf.WriteByte(b)
		window = append(window, b)
		if len(window) > len(endMarker) {
			window = window[1:]
		}
		if len(window) == len(endMarker) && bytes.Equal(window, endMarker) {
			data := buf.Bytes()
			return string(data[:len(data)-len(endMarker)]), nil
		}
	}
}

func applyScreenTextEdit(current []rune, cursor int, key screenTextKey) ([]rune, int) {
	if cursor < 0 {
		cursor = 0
	}
	if cursor > len(current) {
		cursor = len(current)
	}
	switch key.Kind {
	case screenTextKeyInsert:
		text := key.Text
		if text == "" && key.Rune != 0 {
			text = string(key.Rune)
		}
		inserted := []rune(text)
		current = append(current[:cursor], append(inserted, current[cursor:]...)...)
		cursor += len(inserted)
	case screenTextKeyBackspace:
		if cursor > 0 {
			current = append(current[:cursor-1], current[cursor:]...)
			cursor--
		}
	case screenTextKeyDelete:
		if cursor < len(current) {
			current = append(current[:cursor], current[cursor+1:]...)
		}
	case screenTextKeyLeft:
		if cursor > 0 {
			cursor--
		}
	case screenTextKeyRight:
		if cursor < len(current) {
			cursor++
		}
	case screenTextKeyHome:
		cursor = 0
	case screenTextKeyEnd:
		cursor = len(current)
	}
	return current, cursor
}

func renderScreenTextValue(current []rune, cursor, limit int) string {
	if limit < 8 {
		limit = 8
	}
	if cursor < 0 {
		cursor = 0
	}
	if cursor > len(current) {
		cursor = len(current)
	}
	withCursor := make([]rune, 0, len(current)+1)
	withCursor = append(withCursor, current[:cursor]...)
	withCursor = append(withCursor, '|')
	withCursor = append(withCursor, current[cursor:]...)
	if len(withCursor) <= limit {
		return string(withCursor)
	}
	start := cursor - limit/2
	if start < 0 {
		start = 0
	}
	end := start + limit
	if end > len(withCursor) {
		end = len(withCursor)
		start = end - limit
		if start < 0 {
			start = 0
		}
	}
	window := withCursor[start:end]
	prefix := ""
	suffix := ""
	if start > 0 {
		prefix = "..."
	}
	if end < len(withCursor) {
		suffix = "..."
	}
	return prefix + string(window) + suffix
}

func readScreenDismissKey(reader *interactiveInputReader) (bool, error) {
	b, err := reader.ReadByte()
	if err != nil {
		return false, err
	}
	switch b {
	case '\r', '\n', 'q', 'Q', 0x1b, 0x03:
		return true, nil
	default:
		return false, nil
	}
}

func readCompactPageKey(reader *bufio.Reader) (screenPageKey, error) {
	line, eof, err := readMissionReviewLine(reader)
	if err != nil {
		return screenPageKeyUnknown, err
	}
	value := strings.ToLower(strings.TrimSpace(line))
	if value == "" {
		if eof {
			return screenPageKeyClose, nil
		}
		return screenPageKeyClose, nil
	}
	switch value {
	case "q", "quit", "close", "exit":
		return screenPageKeyClose, nil
	case "k", "up", "u", "prev", "p":
		return screenPageKeyUp, nil
	case "j", "down", "d", "next", "n":
		return screenPageKeyDown, nil
	case "b", "pgup", "pageup":
		return screenPageKeyPageUp, nil
	case "f", "pgdn", "pagedown", "space":
		return screenPageKeyPageDown, nil
	case "g", "top", "home":
		return screenPageKeyHome, nil
	case "end", "bottom", "last", "G":
		return screenPageKeyEnd, nil
	default:
		return screenPageKeyUnknown, nil
	}
}

func nextScreenPageOffset(offset, total, visible int, key screenPageKey) (int, bool) {
	switch key {
	case screenPageKeyClose:
		return offset, true
	case screenPageKeyUp:
		return offset - 1, false
	case screenPageKeyDown:
		return offset + 1, false
	case screenPageKeyPageUp:
		return offset - maxInt(1, visible-2), false
	case screenPageKeyPageDown:
		return offset + maxInt(1, visible-2), false
	case screenPageKeyHome:
		return 0, false
	case screenPageKeyEnd:
		return total, false
	default:
		return offset, false
	}
}

func readScreenPageKey(reader *interactiveInputReader) (screenPageKey, error) {
	b, err := reader.ReadByte()
	if err != nil {
		return screenPageKeyUnknown, err
	}
	switch b {
	case '\r', '\n', 'q', 'Q', 0x03:
		return screenPageKeyClose, nil
	case 'k', 'K':
		return screenPageKeyUp, nil
	case 'j', 'J':
		return screenPageKeyDown, nil
	case 'b', 'B':
		return screenPageKeyPageUp, nil
	case ' ', 'f', 'F':
		return screenPageKeyPageDown, nil
	case 'g':
		return screenPageKeyHome, nil
	case 'G':
		return screenPageKeyEnd, nil
	case 0x1b:
		next, ok, err := reader.ReadByteWithTimeout(25 * time.Millisecond)
		if err != nil {
			return screenPageKeyClose, nil
		}
		if !ok {
			return screenPageKeyClose, nil
		}
		if next != '[' && next != 'O' {
			return screenPageKeyClose, nil
		}
		final, ok, err := reader.ReadByteWithTimeout(25 * time.Millisecond)
		if err != nil {
			return screenPageKeyUnknown, err
		}
		if !ok {
			return screenPageKeyClose, nil
		}
		switch final {
		case 'A':
			return screenPageKeyUp, nil
		case 'B':
			return screenPageKeyDown, nil
		case '5':
			if _, err := reader.ReadByte(); err != nil {
				return screenPageKeyUnknown, err
			}
			return screenPageKeyPageUp, nil
		case '6':
			if _, err := reader.ReadByte(); err != nil {
				return screenPageKeyUnknown, err
			}
			return screenPageKeyPageDown, nil
		case 'H':
			return screenPageKeyHome, nil
		case 'F':
			return screenPageKeyEnd, nil
		default:
			return screenPageKeyUnknown, nil
		}
	default:
		return screenPageKeyUnknown, nil
	}
}

func buildScreenPageViewport(lines []string, height, offset int) ([]string, int) {
	if height <= 1 {
		height = 2
	}
	visible := height - 1
	if visible < 1 {
		visible = 1
	}
	offset = clampScreenPageOffset(offset, len(lines), visible)
	end := offset + visible
	if end > len(lines) {
		end = len(lines)
	}
	return append([]string(nil), lines[offset:end]...), offset
}

func clampScreenPageOffset(offset, total, visible int) int {
	if offset < 0 {
		return 0
	}
	if visible < 1 || total <= visible {
		return 0
	}
	maxOffset := total - visible
	if offset > maxOffset {
		return maxOffset
	}
	return offset
}

func screenPageStatusLine(offset, total, visible int, raw bool) string {
	if total <= 0 {
		if raw {
			return "Press Enter, q, or Esc to close."
		}
		return "Press Enter, q, or type 'close' to close."
	}
	if visible < 1 {
		visible = 1
	}
	start := clampScreenPageOffset(offset, total, visible) + 1
	end := start + visible - 1
	if end > total {
		end = total
	}
	if total <= visible {
		if raw {
			return fmt.Sprintf("Lines %d-%d/%d  Press Enter, q, or Esc to close.", start, end, total)
		}
		return fmt.Sprintf("Lines %d-%d/%d  Press Enter, q, or type 'close' to close.", start, end, total)
	}
	if raw {
		return fmt.Sprintf("Lines %d-%d/%d  up/down scroll  PgUp/PgDn move  g/G home/end  Enter/q/Esc close", start, end, total)
	}
	return fmt.Sprintf("Lines %d-%d/%d  up/down/next/prev scroll  pgup/pagedown move  home/end jump  Enter/q/close close", start, end, total)
}

func screenInteractiveDimensions(a *App) (int, int) {
	width, height := 90, 24
	if a == nil {
		return width, height
	}
	if file, ok := a.stdout.(*os.File); ok {
		if w, h, err := interactiveTerminalSize(file); err == nil {
			if w >= 40 {
				width = w
			}
			if h >= 8 {
				height = h
			}
		}
	}
	return width, height
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}

func buildScreenInteractivePage(page screenInteractivePage, width int) []string {
	if width < 24 {
		width = 24
	}
	wrapWidth := width - 2
	if wrapWidth < 20 {
		wrapWidth = 20
	}
	title := strings.TrimSpace(page.Title)
	subtitle := strings.TrimSpace(page.Subtitle)
	if title == "" && subtitle != "" {
		title = subtitle
		subtitle = ""
	}
	if title == "" {
		title = "orxtr"
	}
	if subtitle != "" {
		title += " — " + subtitle
	}
	bodyTitle := strings.TrimSpace(page.BodyTitle)
	if bodyTitle == "" {
		bodyTitle = "Options"
	}
	headingTitle := strings.TrimSpace(page.Title)
	if headingTitle == "" {
		headingTitle = title
	}
	suppressBodyTitle := sameScreenHeading(headingTitle, bodyTitle)
	titleWidth := len([]rune(title))
	if titleWidth > wrapWidth {
		titleWidth = wrapWidth
	}
	if titleWidth < 1 {
		titleWidth = 1
	}
	lines := []string{
		title,
		strings.Repeat("=", titleWidth),
	}
	if strings.TrimSpace(page.SummaryTitle) != "" || len(page.SummaryLines) > 0 {
		title := page.SummaryTitle
		if strings.TrimSpace(title) == "" {
			lines = appendScreenBlock(lines, page.SummaryLines, wrapWidth)
		} else {
			lines = appendScreenSection(lines, title, page.SummaryLines, wrapWidth)
		}
	}
	if len(page.BodyLines) > 0 {
		if suppressBodyTitle {
			lines = appendScreenBlock(lines, page.BodyLines, wrapWidth)
		} else {
			lines = appendScreenSection(lines, bodyTitle, page.BodyLines, wrapWidth)
		}
	}
	if len(page.DetailLines) > 0 {
		title := strings.TrimSpace(page.DetailTitle)
		if title == "" {
			title = "Details"
		}
		lines = appendScreenSection(lines, title, page.DetailLines, wrapWidth)
	}
	if len(page.FooterLines) > 0 {
		lines = appendScreenBlock(lines, page.FooterLines, wrapWidth)
	}
	return lines
}

func sameScreenHeading(left, right string) bool {
	left = strings.TrimSpace(left)
	right = strings.TrimSpace(right)
	if left == "" || right == "" {
		return false
	}
	return strings.EqualFold(left, right)
}

func appendScreenSection(lines []string, title string, items []string, width int) []string {
	lines = appendScreenHeading(lines, title)
	return appendScreenBlockItems(lines, items, width)
}

func appendScreenHeading(lines []string, title string) []string {
	lines = append(lines, "")
	lines = append(lines, title)
	lines = append(lines, strings.Repeat("-", len(title)))
	return lines
}

func appendScreenBlock(lines []string, items []string, width int) []string {
	lines = append(lines, "")
	return appendScreenBlockItems(lines, items, width)
}

func appendScreenBlockItems(lines []string, items []string, width int) []string {
	for _, item := range items {
		for i, wrapped := range wrapScreenLine(item, width) {
			prefix := "  "
			if i > 0 {
				prefix = "    "
			}
			lines = append(lines, prefix+wrapped)
		}
	}
	return lines
}

func wrapScreenLine(text string, width int) []string {
	text = strings.TrimSpace(text)
	if text == "" {
		return []string{""}
	}
	if width < 8 {
		return []string{text}
	}
	words := strings.Fields(text)
	if len(words) == 0 {
		return []string{text}
	}
	lines := []string{}
	current := words[0]
	for _, word := range words[1:] {
		if screenDisplayWidth(current)+1+screenDisplayWidth(word) <= width {
			current += " " + word
			continue
		}
		for screenDisplayWidth(current) > width {
			head, tail := splitScreenLineToWidth(current, width)
			if head == "" {
				break
			}
			lines = append(lines, head)
			current = strings.TrimSpace(tail)
		}
		lines = append(lines, current)
		current = word
	}
	for screenDisplayWidth(current) > width {
		head, tail := splitScreenLineToWidth(current, width)
		if head == "" {
			break
		}
		lines = append(lines, head)
		current = strings.TrimSpace(tail)
	}
	lines = append(lines, current)
	return lines
}

func truncateScreenLine(text string, width int) string {
	if width < 4 {
		return text
	}
	if screenDisplayWidth(text) <= width {
		return text
	}
	runes := []rune(text)
	var b strings.Builder
	current := 0
	for _, r := range runes {
		rw := screenRuneWidth(r)
		if current+rw+3 > width {
			break
		}
		b.WriteRune(r)
		current += rw
	}
	return strings.TrimRight(b.String(), " ") + "..."
}

func splitScreenLineToWidth(text string, width int) (string, string) {
	if width < 1 || text == "" {
		return text, ""
	}
	var b strings.Builder
	current := 0
	index := 0
	for i, r := range text {
		rw := screenRuneWidth(r)
		if current+rw > width {
			break
		}
		b.WriteRune(r)
		current += rw
		index = i + utf8.RuneLen(r)
	}
	if index <= 0 || index >= len(text) {
		return text, ""
	}
	return strings.TrimSpace(b.String()), strings.TrimSpace(text[index:])
}

func screenDisplayWidth(text string) int {
	width := 0
	for _, r := range text {
		width += screenRuneWidth(r)
	}
	return width
}

func screenRuneWidth(r rune) int {
	switch {
	case r == 0:
		return 0
	case unicode.Is(unicode.Mn, r), unicode.IsControl(r):
		return 0
	case unicode.In(r, unicode.Han, unicode.Hiragana, unicode.Katakana):
		return 2
	case r >= 0x1100 && (r <= 0x115f ||
		r == 0x2329 || r == 0x232a ||
		(r >= 0x2e80 && r <= 0xa4cf && r != 0x303f) ||
		(r >= 0xac00 && r <= 0xd7a3) ||
		(r >= 0xf900 && r <= 0xfaff) ||
		(r >= 0xfe10 && r <= 0xfe19) ||
		(r >= 0xfe30 && r <= 0xfe6f) ||
		(r >= 0xff00 && r <= 0xff60) ||
		(r >= 0xffe0 && r <= 0xffe6)):
		return 2
	default:
		return 1
	}
}
