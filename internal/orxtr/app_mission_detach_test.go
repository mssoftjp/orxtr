package orxtr

import (
	"context"
	"io"
	"os"
	"os/exec"
	"strconv"
	"testing"
	"time"
)

func TestSpawnDetachedMissionSupervisorReturnsOnChildAck(t *testing.T) {
	loadCalls := 0
	err := spawnDetachedMissionSupervisor("mr_ack", missionDetachSpawnConfig{
		Executable: func() (string, error) { return "/bin/sh", nil },
		OpenFile:   os.OpenFile,
		Pipe:       os.Pipe,
		Command: func(string, ...string) *exec.Cmd {
			cmd := exec.Command("/bin/sh", "-c", `printf x >&3`)
			return cmd
		},
		LoadMissionRun: func(context.Context, string) (*MissionRun, error) {
			loadCalls++
			return nil, nil
		},
		Sleep: func(time.Duration) {},
	})
	if err != nil {
		t.Fatalf("spawnDetachedMissionSupervisor(): %v", err)
	}
	if loadCalls != 0 {
		t.Fatalf("LoadMissionRun calls = %d, want 0 when child ack is received", loadCalls)
	}
}

func TestSpawnDetachedMissionSupervisorDoesNotTreatStaleRunningMissionAsStarted(t *testing.T) {
	loadCalls := 0

	err := spawnDetachedMissionSupervisor("mr_stale_running", missionDetachSpawnConfig{
		Executable: func() (string, error) { return "/bin/sh", nil },
		OpenFile:   os.OpenFile,
		Pipe:       os.Pipe,
		Command: func(string, ...string) *exec.Cmd {
			return exec.Command("/bin/sh", "-c", "exit 0")
		},
		LoadMissionRun: func(context.Context, string) (*MissionRun, error) {
			loadCalls++
			return &MissionRun{
				MissionRunID: "mr_stale_running",
				Status:       MissionRunRunning,
				CurrentPhase: 0,
				Phases: []PhaseStatus{{
					Name:   "plan",
					RunID:  "run_stale_plan",
					Status: PhaseStatusRunning,
				}},
			}, nil
		},
		Sleep: func(time.Duration) {},
	})
	if err == nil {
		t.Fatal("spawnDetachedMissionSupervisor() error = nil, want exited-before-startup failure")
	}
	if ErrorCode(err) != CodeInternal {
		t.Fatalf("spawnDetachedMissionSupervisor() code = %q, want %q", ErrorCode(err), CodeInternal)
	}
	if loadCalls == 0 {
		t.Fatal("LoadMissionRun was not called")
	}
}

func TestWriteMissionDetachStartupAckWritesSingleByte(t *testing.T) {
	reader, writer, err := os.Pipe()
	if err != nil {
		t.Fatalf("os.Pipe(): %v", err)
	}
	defer func() { _ = reader.Close() }()
	defer func() { _ = writer.Close() }()
	t.Setenv(missionDetachStartupAckFDEnv, strconv.Itoa(int(writer.Fd())))

	done := make(chan []byte, 1)
	go func() {
		buf := make([]byte, 1)
		_, _ = io.ReadFull(reader, buf)
		done <- buf
	}()

	if err := writeMissionDetachStartupAck(); err != nil {
		t.Fatalf("writeMissionDetachStartupAck(): %v", err)
	}
	select {
	case buf := <-done:
		if len(buf) != 1 || buf[0] != 1 {
			t.Fatalf("ack payload = %v, want [1]", buf)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for startup ack")
	}
	if got := os.Getenv(missionDetachStartupAckFDEnv); got != "" {
		t.Fatalf("%s = %q, want empty after ack write", missionDetachStartupAckFDEnv, got)
	}
}

func TestMissionDetachedMissionStartedRequiresSupervisorForRunningMission(t *testing.T) {
	if missionDetachedMissionStarted(&MissionRun{
		Status:       MissionRunRunning,
		CurrentPhase: 0,
		Phases: []PhaseStatus{{
			Name:   "plan",
			RunID:  "run_plan",
			Status: PhaseStatusRunning,
		}},
	}) {
		t.Fatal("missionDetachedMissionStarted() = true for running mission without supervisor pid")
	}
	if !missionDetachedMissionStarted(&MissionRun{
		Status:        MissionRunRunning,
		SupervisorPID: 1234,
	}) {
		t.Fatal("missionDetachedMissionStarted() = false for running mission with supervisor pid")
	}
}
