package shimenv

import (
	"context"
	"database/sql"
	"os"
	"os/exec"
	"path/filepath"
	"time"
)

type TempFile interface {
	Name() string
	Write([]byte) (int, error)
	Chmod(os.FileMode) error
	Close() error
}

type Exec struct {
	LookPath       func(string) (string, error)
	Command        func(string, ...string) *exec.Cmd
	CommandContext func(context.Context, string, ...string) *exec.Cmd
	CmdWait        func(*exec.Cmd) error
}

type OS struct {
	Getwd         func() (string, error)
	UserConfigDir func() (string, error)
	CreateTemp    func(dir, pattern string) (TempFile, error)
	ReadFile      func(string) ([]byte, error)
	ReadDir       func(string) ([]os.DirEntry, error)
	Rename        func(string, string) error
	OpenFile      func(string, int, os.FileMode) (*os.File, error)
	Executable    func() (string, error)
	UserHomeDir   func() (string, error)
	FilepathAbs   func(string) (string, error)
	FilepathRel   func(string, string) (string, error)
}

type DB struct {
	Open        func(driverName, dataSourceName string) (*sql.DB, error)
	RowsClose   func(*sql.Rows) error
	ExecContext func(db *sql.DB, ctx context.Context, query string, args ...any) (sql.Result, error)
}

type Time struct {
	Now   func() time.Time
	Sleep func(time.Duration)
}

type Env struct {
	Exec Exec
	OS   OS
	DB   DB
	Time Time
}

func Default() Env {
	return Env{
		Exec: Exec{
			LookPath:       exec.LookPath,
			Command:        exec.Command,
			CommandContext: exec.CommandContext,
			CmdWait:        func(cmd *exec.Cmd) error { return cmd.Wait() },
		},
		OS: OS{
			Getwd:         os.Getwd,
			UserConfigDir: os.UserConfigDir,
			CreateTemp:    func(dir, pattern string) (TempFile, error) { return os.CreateTemp(dir, pattern) },
			ReadFile:      os.ReadFile,
			ReadDir:       os.ReadDir,
			Rename:        os.Rename,
			OpenFile:      os.OpenFile,
			Executable:    os.Executable,
			UserHomeDir:   os.UserHomeDir,
			FilepathAbs:   filepath.Abs,
			FilepathRel:   filepath.Rel,
		},
		DB: DB{
			Open:      sql.Open,
			RowsClose: func(rows *sql.Rows) error { return rows.Close() },
			ExecContext: func(db *sql.DB, ctx context.Context, query string, args ...any) (sql.Result, error) {
				return db.ExecContext(ctx, query, args...)
			},
		},
		Time: Time{
			Now:   time.Now,
			Sleep: time.Sleep,
		},
	}
}

func Test() Env {
	return Default()
}
