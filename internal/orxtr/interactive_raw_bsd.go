//go:build darwin || freebsd || netbsd || openbsd || dragonfly

package orxtr

import (
	"os"
	"time"

	"golang.org/x/sys/unix"
)

type interactiveRawState struct {
	termios *unix.Termios
}

func makeInteractiveRaw(file *os.File) (*interactiveRawState, error) {
	termios, err := unix.IoctlGetTermios(int(file.Fd()), unix.TIOCGETA)
	if err != nil {
		return nil, err
	}
	raw := *termios
	raw.Iflag &^= unix.IGNBRK | unix.BRKINT | unix.PARMRK | unix.ISTRIP | unix.INLCR | unix.IGNCR | unix.ICRNL | unix.IXON
	raw.Lflag &^= unix.ECHO | unix.ECHONL | unix.ICANON | unix.ISIG | unix.IEXTEN
	raw.Cflag &^= unix.CSIZE | unix.PARENB
	raw.Cflag |= unix.CS8
	raw.Cc[unix.VMIN] = 1
	raw.Cc[unix.VTIME] = 0
	if err := unix.IoctlSetTermios(int(file.Fd()), unix.TIOCSETA, &raw); err != nil {
		return nil, err
	}
	return &interactiveRawState{termios: termios}, nil
}

func restoreInteractiveRaw(file *os.File, state *interactiveRawState) error {
	if state == nil || state.termios == nil {
		return nil
	}
	return unix.IoctlSetTermios(int(file.Fd()), unix.TIOCSETA, state.termios)
}

func interactiveTerminalSize(file *os.File) (int, int, error) {
	ws, err := unix.IoctlGetWinsize(int(file.Fd()), unix.TIOCGWINSZ)
	if err != nil {
		return 0, 0, err
	}
	return int(ws.Col), int(ws.Row), nil
}

func interactiveInputReady(file *os.File, timeout time.Duration) (bool, error) {
	if file == nil {
		return false, os.ErrInvalid
	}
	timeoutMS := int(timeout / time.Millisecond)
	if timeout > 0 && timeoutMS == 0 {
		timeoutMS = 1
	}
	fds := []unix.PollFd{{Fd: int32(file.Fd()), Events: unix.POLLIN}}
	n, err := unix.Poll(fds, timeoutMS)
	if err != nil {
		return false, err
	}
	if n == 0 {
		return false, nil
	}
	return fds[0].Revents&unix.POLLIN != 0, nil
}
