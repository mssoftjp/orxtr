package appserver

import (
	"context"
	"os/exec"

	schema "github.com/mssoftjp/orxtr/internal/schema"
)

type Client interface {
	ReadThread(ctx context.Context, threadID string) (*Thread, error)
	ListThreads(ctx context.Context, params ThreadListParams) ([]Thread, string, error)
	Close() error
}

type Thread struct {
	ID            string `json:"id"`
	CWD           string `json:"cwd"`
	Name          string `json:"name,omitempty"`
	Preview       string `json:"preview"`
	Path          string `json:"path,omitempty"`
	ModelProvider string `json:"model_provider"`
	CreatedAt     int64  `json:"created_at"`
	UpdatedAt     int64  `json:"updated_at"`
	StatusType    string `json:"status_type"`
}

type ThreadListParams struct {
	Limit      int
	CWD        string
	SearchTerm string
	Cursor     string
}

type CommandContextFunc func(ctx context.Context, name string, args ...string) *exec.Cmd

type Config = schema.Config
