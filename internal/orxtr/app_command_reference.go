package orxtr

import (
	"context"
	"fmt"
	"strings"

	refdocs "github.com/mssoftjp/orxtr/docs/reference"
)

const (
	referenceSectionTOML  = "toml"
	referenceSectionExits = "exits"

	referenceHeadingTOML  = "### Mission TOML format"
	referenceHeadingExits = "## Exit Codes"
)

func (a *App) runReference(ctx context.Context, args []string) int {
	_ = ctx
	fs := a.newFlagSet("reference")
	if code, ok := a.parseFlagSet(fs, args); ok {
		return code
	}
	if fs.NArg() == 0 {
		if _, err := fmt.Fprint(a.stdout, refdocs.ReferenceMarkdown); err != nil {
			return a.renderError(Wrap(CodeInternal, "write embedded reference", err))
		}
		return 0
	}
	if fs.NArg() > 1 {
		return a.renderError(Wrap(CodeConfigInvalid, "reference accepts at most one section argument: toml or exits", nil))
	}

	section := strings.TrimSpace(strings.ToLower(fs.Arg(0)))
	var (
		heading string
		level   int
	)
	switch section {
	case referenceSectionTOML:
		heading = referenceHeadingTOML
		level = 3
	case referenceSectionExits:
		heading = referenceHeadingExits
		level = 2
	default:
		return a.renderError(Wrap(CodeConfigInvalid, fmt.Sprintf("unknown reference section %q; valid sections: toml, exits", fs.Arg(0)), nil))
	}

	text, err := extractMarkdownSection(refdocs.ReferenceMarkdown, heading, level)
	if err != nil {
		return a.renderError(err)
	}
	if _, err := fmt.Fprint(a.stdout, text); err != nil {
		return a.renderError(Wrap(CodeInternal, "write embedded reference section", err))
	}
	return 0
}

func extractMarkdownSection(document, heading string, level int) (string, error) {
	lines := strings.SplitAfter(document, "\n")
	start := -1
	for i, line := range lines {
		if strings.TrimSpace(line) == heading {
			start = i
			break
		}
	}
	if start == -1 {
		return "", Wrap(CodeInternal, fmt.Sprintf("embedded reference is missing heading %q", heading), nil)
	}

	end := len(lines)
	inFence := false
	for i := start + 1; i < len(lines); i++ {
		trimmed := strings.TrimSpace(lines[i])
		if trimmed == "" {
			continue
		}
		if isMarkdownFence(trimmed) {
			inFence = !inFence
			continue
		}
		if inFence {
			continue
		}
		if !strings.HasPrefix(trimmed, "#") {
			continue
		}
		nextLevel := markdownHeadingLevel(trimmed)
		if nextLevel > 0 && nextLevel <= level {
			end = i
			break
		}
	}
	return strings.Join(lines[start:end], ""), nil
}

func isMarkdownFence(line string) bool {
	return strings.HasPrefix(line, "```") || strings.HasPrefix(line, "~~~")
}

func markdownHeadingLevel(line string) int {
	level := 0
	for level < len(line) && line[level] == '#' {
		level++
	}
	if level == 0 || level >= len(line) || line[level] != ' ' {
		return 0
	}
	return level
}
