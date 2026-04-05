//go:build !linux && !darwin && !freebsd && !netbsd && !openbsd && !dragonfly

package orxtr

import (
	"os"
	"time"
)

type interactiveRawState struct{}

func makeInteractiveRaw(file *os.File) (*interactiveRawState, error) {
	return nil, os.ErrInvalid
}

func restoreInteractiveRaw(file *os.File, state *interactiveRawState) error {
	return nil
}

func interactiveTerminalSize(file *os.File) (int, int, error) {
	return 0, 0, os.ErrInvalid
}

func interactiveInputReady(file *os.File, timeout time.Duration) (bool, error) {
	return false, os.ErrInvalid
}
