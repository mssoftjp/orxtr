package shimenv

import (
	"context"
	"os"
	"testing"
	"time"

	_ "modernc.org/sqlite"
)

func TestDefaultAndTestEnv(t *testing.T) {
	env := Default()
	testEnv := Test()
	if env.Exec.LookPath == nil || env.Exec.Command == nil || env.Exec.CommandContext == nil || env.Exec.CmdWait == nil {
		t.Fatalf("Exec shims not initialized: %#v", env.Exec)
	}
	if env.OS.Getwd == nil || env.OS.CreateTemp == nil || env.OS.OpenFile == nil || env.OS.FilepathAbs == nil || env.OS.FilepathRel == nil {
		t.Fatalf("OS shims not initialized: %#v", env.OS)
	}
	if env.DB.Open == nil || env.DB.RowsClose == nil || env.DB.ExecContext == nil {
		t.Fatalf("DB shims not initialized: %#v", env.DB)
	}
	if env.Time.Now == nil || env.Time.Sleep == nil {
		t.Fatalf("Time shims not initialized: %#v", env.Time)
	}
	if testEnv.Exec.LookPath == nil || testEnv.OS.Getwd == nil || testEnv.DB.Open == nil || testEnv.Time.Now == nil {
		t.Fatalf("Test env not initialized: %#v", testEnv)
	}
}

func TestDefaultEnvFunctions(t *testing.T) {
	env := Default()
	if _, err := env.OS.Getwd(); err != nil {
		t.Fatalf("Getwd(): %v", err)
	}
	temp, err := env.OS.CreateTemp(t.TempDir(), "shimenv-*")
	if err != nil {
		t.Fatalf("CreateTemp(): %v", err)
	}
	if _, err := temp.Write([]byte("ok")); err != nil {
		t.Fatalf("Temp.Write(): %v", err)
	}
	if err := temp.Chmod(0o600); err != nil {
		t.Fatalf("Temp.Chmod(): %v", err)
	}
	if err := temp.Close(); err != nil {
		t.Fatalf("Temp.Close(): %v", err)
	}
	if _, err := env.OS.ReadFile(temp.Name()); err != nil {
		t.Fatalf("ReadFile(): %v", err)
	}
	if _, err := env.OS.ReadDir(t.TempDir()); err != nil {
		t.Fatalf("ReadDir(): %v", err)
	}
	renamed := temp.Name() + ".renamed"
	if err := env.OS.Rename(temp.Name(), renamed); err != nil {
		t.Fatalf("Rename(): %v", err)
	}
	file, err := env.OS.OpenFile(renamed, os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		t.Fatalf("OpenFile(): %v", err)
	}
	if _, err := file.WriteString("!"); err != nil {
		t.Fatalf("OpenFile.WriteString(): %v", err)
	}
	if err := file.Close(); err != nil {
		t.Fatalf("OpenFile.Close(): %v", err)
	}
	if _, err := env.OS.Executable(); err != nil {
		t.Fatalf("Executable(): %v", err)
	}
	if _, err := env.OS.UserHomeDir(); err != nil {
		t.Fatalf("UserHomeDir(): %v", err)
	}
	if _, err := env.OS.UserConfigDir(); err != nil {
		t.Fatalf("UserConfigDir(): %v", err)
	}
	if _, err := env.OS.FilepathAbs("."); err != nil {
		t.Fatalf("FilepathAbs(): %v", err)
	}
	if _, err := env.OS.FilepathRel(t.TempDir(), renamed); err != nil {
		t.Fatalf("FilepathRel(): %v", err)
	}

	cmd := env.Exec.Command("sh", "-c", "exit 0")
	if err := cmd.Run(); err != nil {
		t.Fatalf("Command().Run(): %v", err)
	}
	ctx := context.Background()
	cmd = env.Exec.CommandContext(ctx, "sh", "-c", "exit 0")
	if err := cmd.Start(); err != nil {
		t.Fatalf("CommandContext().Start(): %v", err)
	}
	if err := env.Exec.CmdWait(cmd); err != nil {
		t.Fatalf("CmdWait(): %v", err)
	}
	if _, err := env.Exec.LookPath("sh"); err != nil {
		t.Fatalf("LookPath(): %v", err)
	}

	db, err := env.DB.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatalf("DB.Open(): %v", err)
	}
	defer func() { _ = db.Close() }()
	if _, err := env.DB.ExecContext(db, context.Background(), `create table test (value text)`); err != nil {
		t.Fatalf("ExecContext(create): %v", err)
	}
	rows, err := db.Query(`select value from test`)
	if err != nil {
		t.Fatalf("Query(): %v", err)
	}
	if err := env.DB.RowsClose(rows); err != nil {
		t.Fatalf("RowsClose(): %v", err)
	}

	before := env.Time.Now()
	env.Time.Sleep(0)
	if env.Time.Now().Before(before.Add(-time.Second)) {
		t.Fatal("Now() returned implausible value")
	}
}
