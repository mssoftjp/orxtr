package orxtr

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"syscall"
	"time"
)

const missionDetachStartupAckFDEnv = "ORXTR_MISSION_SUPERVISE_ACK_FD"

type missionDetachSpawnConfig struct {
	Executable     func() (string, error)
	OpenFile       func(string, int, os.FileMode) (*os.File, error)
	Pipe           func() (*os.File, *os.File, error)
	Command        func(string, ...string) *exec.Cmd
	LoadMissionRun func(context.Context, string) (*MissionRun, error)
	Sleep          func(time.Duration)
}

func spawnDetachedMissionSupervisor(missionRunID string, deps missionDetachSpawnConfig) error {
	if deps.Executable == nil {
		return Wrap(CodeInternal, "missing executable resolver", nil)
	}
	if deps.LoadMissionRun == nil {
		return Wrap(CodeInternal, "missing mission run loader", nil)
	}
	if deps.OpenFile == nil {
		deps.OpenFile = osOpenFile
	}
	if deps.Pipe == nil {
		deps.Pipe = os.Pipe
	}
	if deps.Command == nil {
		deps.Command = execCommand
	}

	exe, err := deps.Executable()
	if err != nil {
		return Wrap(CodeInternal, "resolve orxtr executable", err)
	}
	devNull, err := deps.OpenFile(os.DevNull, os.O_RDWR, 0o600)
	if err != nil {
		return Wrap(CodeInternal, "open /dev/null", err)
	}
	defer func() { _ = devNull.Close() }()
	ackReader, ackWriter, err := deps.Pipe()
	if err != nil {
		return Wrap(CodeInternal, "open detached mission startup ack pipe", err)
	}
	defer func() { _ = ackReader.Close() }()

	cmd := deps.Command(exe, "internal", "mission-supervise", missionRunID)
	cmd.Stdout = devNull
	cmd.Stderr = devNull
	cmd.Stdin = devNull
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.ExtraFiles = append(cmd.ExtraFiles, ackWriter)
	cmd.Env = append(os.Environ(), fmt.Sprintf("%s=%d", missionDetachStartupAckFDEnv, 3+len(cmd.ExtraFiles)-1))
	if err := cmd.Start(); err != nil {
		_ = ackWriter.Close()
		return Wrap(CodeInternal, "start detached mission supervisor", err)
	}
	_ = ackWriter.Close()

	ackCh := make(chan error, 1)
	go func() {
		var buf [1]byte
		_, err := ackReader.Read(buf[:])
		if err != nil {
			ackCh <- err
			return
		}
		ackCh <- nil
	}()
	exitCh := make(chan error, 1)
	go func() {
		exitCh <- cmd.Wait()
	}()

	select {
	case ackErr := <-ackCh:
		if ackErr == nil {
			return nil
		}
		<-exitCh
	case <-exitCh:
		if ackErr := <-ackCh; ackErr == nil {
			return nil
		}
	}

	missionRun, loadErr := deps.LoadMissionRun(context.Background(), missionRunID)
	if loadErr == nil && missionDetachedMissionStarted(missionRun) {
		return nil
	}
	return Wrap(CodeInternal, "detached mission supervisor exited before reporting startup", nil)
}

func missionDetachedMissionStarted(missionRun *MissionRun) bool {
	if missionRun == nil {
		return false
	}
	if missionRun.PendingAction != "" {
		return missionRun.SupervisorPID > 0
	}
	if missionRun.SupervisorPID > 0 {
		return true
	}
	switch missionRun.Status {
	case MissionRunPausedApproval, MissionRunPausedFindingsRouting, MissionRunPausedCheckpoint, MissionRunPausedDrift, MissionRunPausedFailure, MissionRunCompleted, MissionRunFailed:
		return true
	default:
		return false
	}
}

func missionDetachSpawnDeps() missionDetachSpawnConfig {
	return missionDetachSpawnConfig{
		Executable: osExecutable,
		OpenFile:   osOpenFile,
		Pipe:       os.Pipe,
		Command:    execCommand,
		LoadMissionRun: func(ctx context.Context, missionRunID string) (*MissionRun, error) {
			store, err := openStore()
			if err != nil {
				return nil, err
			}
			defer func() { _ = store.Close() }()
			return store.GetMissionRun(ctx, missionRunID)
		},
		Sleep: timeSleep,
	}
}

func writeMissionDetachStartupAck() error {
	fdText := os.Getenv(missionDetachStartupAckFDEnv)
	if fdText == "" {
		return nil
	}
	fd, err := strconv.Atoi(fdText)
	if err != nil {
		return Wrap(CodeInternal, "parse detached mission startup ack fd", err)
	}
	if _, err := syscall.Write(fd, []byte{1}); err != nil {
		return Wrap(CodeInternal, "write detached mission startup ack", err)
	}
	_ = os.Unsetenv(missionDetachStartupAckFDEnv)
	return nil
}
