package termstyle

import (
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/mattn/go-isatty"
)

// ANSI color codes.
const (
	reset   = "\033[0m"
	bold    = "\033[1m"
	dim     = "\033[2m"
	red     = "\033[31m"
	green   = "\033[32m"
	yellow  = "\033[33m"
	blue    = "\033[34m"
	magenta = "\033[35m"
	cyan    = "\033[36m"
	white   = "\033[37m"
)

// Styler applies terminal colors and formatting based on configuration.
type Styler struct {
	enabled bool
}

// New creates a Styler. The colorMode parameter is one of "auto", "always", or "never".
// When "auto", color is enabled only if w is a TTY file descriptor.
func New(w io.Writer, colorMode string) Styler {
	switch strings.ToLower(colorMode) {
	case "always":
		return Styler{enabled: true}
	case "never":
		return Styler{enabled: false}
	default:
		return Styler{enabled: isTTY(w)}
	}
}

// Enabled reports whether color output is active.
func (s Styler) Enabled() bool { return s.enabled }

func (s Styler) Success(text string) string {
	if !s.enabled {
		return text
	}
	return green + text + reset
}

func (s Styler) Error(text string) string {
	if !s.enabled {
		return text
	}
	return red + text + reset
}

func (s Styler) Warning(text string) string {
	if !s.enabled {
		return text
	}
	return yellow + text + reset
}

func (s Styler) Info(text string) string {
	if !s.enabled {
		return text
	}
	return cyan + text + reset
}

func (s Styler) Bold(text string) string {
	if !s.enabled {
		return text
	}
	return bold + text + reset
}

func (s Styler) Dim(text string) string {
	if !s.enabled {
		return text
	}
	return dim + text + reset
}

func (s Styler) Magenta(text string) string {
	if !s.enabled {
		return text
	}
	return magenta + text + reset
}

func (s Styler) Blue(text string) string {
	if !s.enabled {
		return text
	}
	return blue + text + reset
}

// StatusBadge returns a colored status indicator for doctor/status output.
func (s Styler) StatusBadge(ok, warning bool) string {
	switch {
	case ok && !warning:
		return s.Success("✔")
	case warning:
		return s.Warning("⚠")
	default:
		return s.Error("✖")
	}
}

// SectionHeader returns a formatted section header with separator line.
func (s Styler) SectionHeader(title string) string {
	line := strings.Repeat("─", 40)
	if !s.enabled {
		return fmt.Sprintf("── %s %s", title, line[:max(0, 40-len(title)-1)])
	}
	return dim + "── " + reset + bold + title + reset + " " + dim + line[:max(0, 40-len(title)-1)] + reset
}

// SpinnerFrames returns the spinner animation frames.
func SpinnerFrames() []string {
	return []string{"⠋", "⠙", "⠹", "⠸", "⠼", "⠴", "⠦", "⠧", "⠇", "⠏"}
}

// IsTTY reports whether the writer is attached to an interactive terminal.
func IsTTY(w io.Writer) bool {
	return isTTY(w)
}

func isTTY(w io.Writer) bool {
	if f, ok := w.(*os.File); ok {
		return isatty.IsTerminal(f.Fd()) || isatty.IsCygwinTerminal(f.Fd())
	}
	return false
}
