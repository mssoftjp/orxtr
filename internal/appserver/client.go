package appserver

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strconv"
	"sync/atomic"

	errs "github.com/mssoftjp/orxtr/internal/errs"
	providerapi "github.com/mssoftjp/orxtr/internal/providerapi"
)

type CodexClient struct {
	Cmd     *exec.Cmd
	Cancel  context.CancelFunc
	Stdin   io.WriteCloser
	Scanner *bufio.Scanner
	NextID  int64
}

func NewCodexClient(ctx context.Context, cfg Config, commandContext CommandContextFunc) (*CodexClient, error) {
	if commandContext == nil {
		commandContext = exec.CommandContext
	}
	ctx, cancel := context.WithCancel(ctx)
	cmd := commandContext(ctx, cfg.Providers.Codex.Command, "app-server")
	cmd.Env = providerapi.FilteredEnv(os.Environ())
	stdin, err := cmd.StdinPipe()
	if err != nil {
		cancel()
		return nil, errs.Wrap(errs.CodeInternal, "open codex app-server stdin", err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		cancel()
		return nil, errs.Wrap(errs.CodeInternal, "open codex app-server stdout", err)
	}
	cmd.Stderr = &bytes.Buffer{}
	client := &CodexClient{
		Cmd:    cmd,
		Cancel: cancel,
		Stdin:  stdin,
	}
	if err := cmd.Start(); err != nil {
		cancel()
		return nil, errs.Wrap(errs.CodeProviderUnsupported, "start codex app-server", err)
	}
	client.Scanner = bufio.NewScanner(stdout)
	client.Scanner.Buffer(make([]byte, 0, 64*1024), 8*1024*1024)
	if err := client.initialize(); err != nil {
		_ = client.Close()
		return nil, err
	}
	return client, nil
}

func (c *CodexClient) initialize() error {
	var response InitializeResponse
	if err := c.Request("initialize", map[string]any{
		"clientInfo": map[string]any{
			"name":    "orxtr",
			"version": "dev",
		},
	}, &response); err != nil {
		return err
	}
	return c.Notify("initialized", nil)
}

func (c *CodexClient) ReadThread(ctx context.Context, threadID string) (*Thread, error) {
	var response ThreadReadResponse
	if err := c.RequestWithContext(ctx, "thread/read", map[string]any{
		"threadId":     threadID,
		"includeTurns": false,
	}, &response); err != nil {
		return nil, err
	}
	return &Thread{
		ID:            response.Thread.ID,
		CWD:           response.Thread.CWD,
		Name:          response.Thread.Name,
		Preview:       response.Thread.Preview,
		Path:          response.Thread.Path,
		ModelProvider: response.Thread.ModelProvider,
		CreatedAt:     response.Thread.CreatedAt,
		UpdatedAt:     response.Thread.UpdatedAt,
		StatusType:    response.Thread.Status.Type,
	}, nil
}

func (c *CodexClient) ListThreads(ctx context.Context, params ThreadListParams) ([]Thread, string, error) {
	request := map[string]any{}
	if params.Limit > 0 {
		request["limit"] = params.Limit
	}
	if params.CWD != "" {
		request["cwd"] = params.CWD
	}
	if params.SearchTerm != "" {
		request["searchTerm"] = params.SearchTerm
	}
	if params.Cursor != "" {
		request["cursor"] = params.Cursor
	}
	var response ThreadListResponse
	if err := c.RequestWithContext(ctx, "thread/list", request, &response); err != nil {
		return nil, "", err
	}
	threads := make([]Thread, 0, len(response.Data))
	for _, item := range response.Data {
		threads = append(threads, Thread{
			ID:            item.ID,
			CWD:           item.CWD,
			Name:          item.Name,
			Preview:       item.Preview,
			Path:          item.Path,
			ModelProvider: item.ModelProvider,
			CreatedAt:     item.CreatedAt,
			UpdatedAt:     item.UpdatedAt,
			StatusType:    item.Status.Type,
		})
	}
	return threads, response.NextCursor, nil
}

func (c *CodexClient) Request(method string, params any, out any) error {
	return c.RequestWithContext(context.Background(), method, params, out)
}

func (c *CodexClient) RequestWithContext(ctx context.Context, method string, params any, out any) error {
	id := atomic.AddInt64(&c.NextID, 1)
	if err := json.NewEncoder(c.Stdin).Encode(JSONRPCRequest{
		ID:     strconv.FormatInt(id, 10),
		Method: method,
		Params: params,
	}); err != nil {
		return errs.Wrap(errs.CodeProviderUnsupported, "write codex app-server request", err)
	}
	targetID := strconv.FormatInt(id, 10)
	for {
		select {
		case <-ctx.Done():
			return errs.Wrap(errs.CodeInternal, "codex app-server request canceled", ctx.Err())
		default:
		}
		if !c.Scanner.Scan() {
			if err := c.Scanner.Err(); err != nil {
				return errs.Wrap(errs.CodeProviderUnsupported, "read codex app-server response", err)
			}
			return errs.Wrap(errs.CodeProviderUnsupported, "codex app-server closed before responding", nil)
		}
		var response JSONRPCResponse
		if err := json.Unmarshal(c.Scanner.Bytes(), &response); err != nil {
			return errs.Wrap(errs.CodeProviderUnsupported, "parse codex app-server response", err)
		}
		if response.Method != "" {
			continue
		}
		if fmt.Sprint(response.ID) != targetID {
			continue
		}
		if response.Error != nil {
			if ContainsFold(response.Error.Message, "not found") || ContainsFold(response.Error.Message, "unknown thread") {
				return errs.Wrap(errs.CodeRunNotFound, "codex thread not found in app-server", nil)
			}
			return errs.Wrap(errs.CodeProviderUnsupported, "codex app-server request failed: "+response.Error.Message, nil)
		}
		if out == nil {
			return nil
		}
		if err := json.Unmarshal(response.Result, out); err != nil {
			return errs.Wrap(errs.CodeProviderUnsupported, "parse codex app-server result", err)
		}
		return nil
	}
}

func (c *CodexClient) Notify(method string, params any) error {
	if err := json.NewEncoder(c.Stdin).Encode(JSONRPCRequest{
		Method: method,
		Params: params,
	}); err != nil {
		return errs.Wrap(errs.CodeProviderUnsupported, "write codex app-server notification", err)
	}
	return nil
}

func (c *CodexClient) Close() error {
	if c == nil {
		return nil
	}
	if c.Stdin != nil {
		_ = c.Stdin.Close()
	}
	if c.Cancel != nil {
		c.Cancel()
	}
	if c.Cmd != nil && c.Cmd.Process != nil {
		_ = c.Cmd.Process.Kill()
	}
	if c.Cmd != nil {
		_ = c.Cmd.Wait()
	}
	return nil
}
