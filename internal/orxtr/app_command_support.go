package orxtr

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"strings"

	supervision "github.com/mssoftjp/orxtr/internal/supervision"
	workspacepkg "github.com/mssoftjp/orxtr/internal/workspace"
)

func (a *App) newFlagSet(name string) *flag.FlagSet {
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	fs.SetOutput(a.stderr)
	fs.Usage = func() {
		a.printCommandHelp(name, fs)
	}
	return fs
}

func (a *App) parseFlagSet(fs *flag.FlagSet, args []string) (int, bool) {
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0, true
		}
		return 40, true
	}
	return 0, false
}

func (a *App) writeJSON(value any) error {
	return json.NewEncoder(a.stdout).Encode(value)
}

func (a *App) renderDetachedRunID(runID string, jsonOut bool) error {
	if jsonOut {
		return a.writeJSON(map[string]string{"run_id": runID})
	}
	if _, err := fmt.Fprintln(a.stdout, runID); err != nil {
		return err
	}
	_, err := fmt.Fprintf(a.stderr, "detached legacy run started: %s\npublic single-run inspection commands have been retired; use phased missions for supported execution.\n", runID)
	return err
}

func (a *App) renderDetachedMissionRunID(missionRunID string, jsonOut bool) error {
	if jsonOut {
		return a.writeJSON(map[string]string{"mission_run_id": missionRunID})
	}
	if _, err := fmt.Fprintln(a.stdout, missionRunID); err != nil {
		return err
	}
	_, err := fmt.Fprintf(a.stderr, "detached mission started; monitor with: orxtr mission status %s\n", missionRunID)
	return err
}

func (a *App) loadSelectedRun(ctx context.Context, store *Store, runID string, latestActive bool) (*RunRecord, error) {
	if runID != "" {
		return store.GetRun(ctx, runID)
	}
	workspace, err := workspacepkg.CurrentForLookupWith(osGetwd, ResolveWorkspace, ResolveInitWorkspace)
	if err != nil {
		return nil, err
	}
	return store.LatestRun(ctx, workspace.WorkspaceID, false, latestActive)
}

func (a *App) loadReadableRun(ctx context.Context, store *Store, runID string, latestActive, follow bool) (*RunRecord, error) {
	run, err := a.loadSelectedRun(ctx, store, runID, latestActive)
	if err != nil {
		return nil, err
	}
	deps := readDeps()
	run, err = supervision.RecoverRunForRead(ctx, store, run, deps)
	if err != nil {
		return nil, err
	}
	run, err = supervision.FollowRunChain(ctx, store, run, follow, deps)
	if err != nil {
		return nil, err
	}
	return a.enrichRunObservedProviderMetadata(ctx, store, run), nil
}

func (a *App) streamFile(path string) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	_, err = a.stdout.Write(data)
	return err
}

func threadDisplayLabel(thread AppServerThread) string {
	label := thread.Name
	if label == "" {
		label = thread.Preview
	}
	label = strings.TrimSpace(strings.ReplaceAll(label, "\n", " "))
	if len(label) > 120 {
		return label[:117] + "..."
	}
	return label
}
