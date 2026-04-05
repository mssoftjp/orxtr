package orxtr

import (
	"context"
	"os"
	"testing"
)

func TestMain(m *testing.M) {
	if len(os.Args) > 1 && isTestOrxCommand(os.Args[1]) {
		app := NewApp(os.Stdout, os.Stderr)
		os.Exit(app.Run(context.Background(), os.Args[1:]))
	}
	os.Exit(m.Run())
}

func isTestOrxCommand(arg string) bool {
	switch arg {
	case "ask", "attach", "threads", "continue", "status", "show", "cancel", "doctor", "init", "sync-native", "mission", "hook", "internal":
		return true
	default:
		return false
	}
}
