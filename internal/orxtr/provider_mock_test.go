package orxtr

import (
	"context"
	"os"
	"time"
)

type mockProvider struct {
	detectFn            func(context.Context) (Capabilities, error)
	doctorDetectFn      func(context.Context) (Capabilities, error)
	preflightFn         func(context.Context) error
	preflightWithSpecFn func(context.Context, PreflightSpec) error
	startFn             func(RunSpec, EventSink) (Handle, error)
	resumeFn            func(RunSpec, string, EventSink) (Handle, error)
}

func (m *mockProvider) Name() string { return "mock" }

func (m *mockProvider) Detect(ctx context.Context) (Capabilities, error) {
	if m.detectFn != nil {
		return m.detectFn(ctx)
	}
	return Capabilities{SupportsResume: true}, nil
}

func (m *mockProvider) DoctorDetect(ctx context.Context) (Capabilities, error) {
	if m.doctorDetectFn != nil {
		return m.doctorDetectFn(ctx)
	}
	return m.Detect(ctx)
}

func (m *mockProvider) Preflight(ctx context.Context) error {
	if m.preflightFn != nil {
		return m.preflightFn(ctx)
	}
	return nil
}

func (m *mockProvider) PreflightWithSpec(ctx context.Context, spec PreflightSpec) error {
	if m.preflightWithSpecFn != nil {
		return m.preflightWithSpecFn(ctx, spec)
	}
	return m.Preflight(ctx)
}

func (m *mockProvider) Start(ctx context.Context, spec RunSpec, sink EventSink) (Handle, error) {
	return m.startFn(spec, sink)
}

func (m *mockProvider) Resume(ctx context.Context, spec RunSpec, sessionID string, sink EventSink) (Handle, error) {
	return m.resumeFn(spec, sessionID, sink)
}

type mockHandle struct {
	waitFn func() ExitStatus
}

func (m mockHandle) PIDs() (int, int)                    { return os.Getpid(), os.Getpid() }
func (m mockHandle) Interrupt(grace time.Duration) error { return nil }
func (m mockHandle) Wait() ExitStatus                    { return m.waitFn() }
