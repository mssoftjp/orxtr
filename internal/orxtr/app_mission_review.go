package orxtr

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	phasepkg "github.com/mssoftjp/orxtr/internal/phase"
	"github.com/mssoftjp/orxtr/internal/termstyle"
)

func (a *App) finishMissionCommand(ctx context.Context, store *Store, missionRun *MissionRun, mission *Mission, cfg Config, workspace WorkspaceInfo, jsonOut bool) int {
	if resolved, err := a.adoptCompletedRecoveryMission(ctx, store, missionRun, mission); err != nil {
		return a.renderError(err)
	} else if resolved != nil {
		missionRun = resolved
	}
	if !jsonOut {
		resolved, err := a.runMissionForegroundReview(ctx, store, missionRun, mission, cfg, workspace)
		if err != nil {
			return a.renderError(err)
		}
		missionRun = resolved
	}
	if err := a.renderMissionRun(store, missionRun, jsonOut); err != nil {
		return a.renderError(err)
	}
	return missionRunExitCode(missionRun.Status)
}

func (a *App) runMissionForegroundReview(ctx context.Context, store *Store, missionRun *MissionRun, mission *Mission, cfg Config, workspace WorkspaceInfo) (*MissionRun, error) {
	if !a.missionReviewInteractiveEnabled() || store == nil || missionRun == nil || missionRun.Detached || mission == nil {
		return missionRun, nil
	}

	reader := bufio.NewReader(a.missionInput())
	for missionRunForegroundReviewPending(missionRun) {
		if err := a.renderMissionReviewGate(ctx, store, missionRun); err != nil {
			return nil, err
		}

		choice, eof, err := readMissionReviewLine(reader)
		if err != nil {
			return nil, Wrap(CodeInternal, "read mission review input", err)
		}
		if eof && choice == "" {
			return missionRun, nil
		}

		switch action := normalizeMissionReviewChoice(choice); {
		case missionReviewAdvanceSelected(missionRun, action):
			next, err := phasepkg.ResumeMission(ctx, store, phasepkg.ResumeInput{
				MissionRun: missionRun,
				Mission:    mission,
				Config:     cfg,
				Workspace:  workspace,
			}, phaseExecutorDeps(a, a.progressReporter(true)))
			if err != nil {
				return nil, err
			}
			missionRun = next
		case action == "reject":
			feedback, ok, err := a.promptMissionReviewFeedback(reader)
			if err != nil {
				return nil, err
			}
			if !ok {
				_, _ = fmt.Fprintln(a.stdout, "review rejection canceled")
				continue
			}
			next, err := phasepkg.ResumeMission(ctx, store, phasepkg.ResumeInput{
				MissionRun:        missionRun,
				Mission:           mission,
				Config:            cfg,
				Workspace:         workspace,
				Feedback:          feedback,
				RetryCurrentPhase: true,
			}, phaseExecutorDeps(a, a.progressReporter(true)))
			if err != nil {
				return nil, err
			}
			missionRun = next
		case action == "show":
			if err := a.showMissionReviewArtifact(store, missionRun, reader); err != nil {
				return nil, err
			}
		case action == "quit":
			return missionRun, nil
		default:
			_, _ = fmt.Fprintln(a.stdout, missionReviewInvalidChoice(missionRun))
		}
	}

	return missionRun, nil
}

func (a *App) renderMissionReviewGate(ctx context.Context, store *Store, missionRun *MissionRun) error {
	current := currentMissionPhase(missionRun)
	if current == nil {
		return nil
	}

	var run *RunRecord
	if store != nil && current.RunID != "" {
		loaded, err := store.GetRun(ctx, current.RunID)
		if err != nil {
			return err
		}
		run = loaded
	}

	_, _ = fmt.Fprintln(a.stdout)
	line := fmt.Sprintf("%s Phase %d/%d %q completed", a.style.Success("✓"), missionRun.CurrentPhase+1, len(missionRun.Phases), current.Name)
	if run != nil {
		parts := make([]string, 0, 2)
		if strings.TrimSpace(run.Provider) != "" {
			parts = append(parts, strings.TrimSpace(run.Provider))
		}
		if strings.TrimSpace(run.Mode) != "" {
			parts = append(parts, strings.TrimSpace(run.Mode))
		}
		meta := strings.Join(parts, ", ")
		if meta != "" {
			line += " (" + meta + ")"
		}
	}
	_, _ = fmt.Fprintln(a.stdout, line)

	artifacts := currentMissionArtifactRefs(store, missionRun)
	if len(artifacts) > 0 {
		_, _ = fmt.Fprintln(a.stdout)
		_, _ = fmt.Fprintln(a.stdout, "  Artifacts produced:")
		for _, artifact := range artifacts {
			_, _ = fmt.Fprintf(a.stdout, "    %s", artifact.Name)
			if size := missionArtifactSize(artifact.Path); size != "" {
				_, _ = fmt.Fprintf(a.stdout, " (%s)", size)
			}
			_, _ = fmt.Fprintln(a.stdout)
		}
	}

	if run != nil && run.Result != nil && strings.TrimSpace(run.Result.SummaryMD) != "" {
		_, _ = fmt.Fprintln(a.stdout)
		writeLabeledBlock(a.stdout, a.style, "summary:", run.Result.SummaryMD)
	}

	prompt := missionReviewPrompt(missionRun)

	_, _ = fmt.Fprintln(a.stdout)
	_, _ = fmt.Fprintln(a.stdout, "  "+prompt.Message)
	_, _ = fmt.Fprintln(a.stdout)
	_, _ = fmt.Fprintln(a.stdout, "  "+prompt.Choices)
	_, _ = fmt.Fprint(a.stdout, "> ")
	return nil
}

func (a *App) promptMissionReviewFeedback(reader *bufio.Reader) (string, bool, error) {
	_, _ = fmt.Fprint(a.stdout, "feedback> ")
	for {
		line, eof, err := readMissionReviewLine(reader)
		if err != nil {
			return "", false, Wrap(CodeInternal, "read mission review feedback", err)
		}
		line = strings.TrimSpace(line)
		if line != "" {
			return line, true, nil
		}
		if eof {
			return "", false, nil
		}
		_, _ = fmt.Fprintln(a.stdout, "feedback is required")
		_, _ = fmt.Fprint(a.stdout, "feedback> ")
	}
}

func (a *App) showMissionReviewArtifact(store *Store, missionRun *MissionRun, reader *bufio.Reader) error {
	artifacts := currentMissionArtifactRefs(store, missionRun)
	if len(artifacts) == 0 {
		_, _ = fmt.Fprintln(a.stdout)
		_, _ = fmt.Fprintln(a.stdout, "  no artifacts recorded for this phase")
		return nil
	}

	artifact := artifacts[0]
	if len(artifacts) > 1 {
		_, _ = fmt.Fprintln(a.stdout)
		_, _ = fmt.Fprintln(a.stdout, "  Available artifacts:")
		for _, candidate := range artifacts {
			_, _ = fmt.Fprintf(a.stdout, "    %s\n", candidate.Name)
		}
		_, _ = fmt.Fprint(a.stdout, "artifact> ")
		name, eof, err := readMissionReviewLine(reader)
		if err != nil {
			return Wrap(CodeInternal, "read mission artifact selection", err)
		}
		name = strings.TrimSpace(name)
		if eof && name == "" {
			return nil
		}
		if name == "" {
			_, _ = fmt.Fprintln(a.stdout, "artifact selection canceled")
			return nil
		}
		found := false
		for _, candidate := range artifacts {
			if candidate.Name == name {
				artifact = candidate
				found = true
				break
			}
		}
		if !found {
			_, _ = fmt.Fprintf(a.stdout, "unknown artifact: %s\n", name)
			return nil
		}
	}

	data, err := osReadFile(artifact.Path)
	if err != nil {
		return Wrap(CodeInternal, "read artifact file", err)
	}

	_, _ = fmt.Fprintln(a.stdout)
	_, _ = fmt.Fprintf(a.stdout, "  Artifact: %s\n", artifact.Name)
	_, _ = fmt.Fprintf(a.stdout, "  Path: %s\n\n", displayPath(artifact.Path))
	if _, err := a.stdout.Write(data); err != nil {
		return Wrap(CodeInternal, "write artifact content", err)
	}
	if len(data) == 0 || data[len(data)-1] != '\n' {
		_, _ = fmt.Fprintln(a.stdout)
	}
	return nil
}

func (a *App) missionReviewInteractiveEnabled() bool {
	return a.interactiveEnabled()
}

func (a *App) missionInput() io.Reader {
	if a != nil && a.stdin != nil {
		return a.stdin
	}
	return os.Stdin
}

func missionInputIsTTY(r io.Reader) bool {
	file, ok := r.(*os.File)
	if !ok {
		return false
	}
	return termstyle.IsTTY(file)
}

func readMissionReviewLine(reader *bufio.Reader) (string, bool, error) {
	line, err := reader.ReadString('\n')
	if err != nil && err != io.EOF {
		return "", false, err
	}
	return strings.TrimSpace(line), err == io.EOF, nil
}

func normalizeMissionReviewChoice(choice string) string {
	switch strings.ToLower(strings.TrimSpace(choice)) {
	case "a", "approve":
		return "approve"
	case "c", "continue":
		return "continue"
	case "r", "reject":
		return "reject"
	case "s", "show", "artifact":
		return "show"
	case "q", "quit":
		return "quit"
	default:
		return ""
	}
}

type missionReviewPromptState struct {
	Message string
	Choices string
	Invalid string
}

func missionRunForegroundReviewPending(missionRun *MissionRun) bool {
	if missionRun == nil {
		return false
	}
	switch missionRun.Status {
	case MissionRunPausedApproval, MissionRunPausedFindingsRouting:
		return true
	default:
		return false
	}
}

func missionReviewAdvanceSelected(missionRun *MissionRun, action string) bool {
	if missionRun == nil {
		return false
	}
	switch missionRun.Status {
	case MissionRunPausedApproval, MissionRunPausedFindingsRouting:
		return action == "approve" || action == "continue"
	default:
		return false
	}
}

func missionReviewInvalidChoice(missionRun *MissionRun) string {
	return missionReviewPrompt(missionRun).Invalid
}

func missionReviewPrompt(missionRun *MissionRun) missionReviewPromptState {
	switch {
	case missionRun != nil && missionRun.Status == MissionRunPausedFindingsRouting:
		message := "Review findings: accept the findings and continue to the next phase, or provide feedback to rerun this phase."
		if next := nextMissionPhaseName(missionRun); next != "" {
			message = fmt.Sprintf("Review findings: accept the findings and continue to phase %q, or provide feedback to rerun this phase.", next)
		}
		return missionReviewPromptState{
			Message: message,
			Choices: "[c]ontinue  [r]eject with feedback  [s]how artifact  [q]uit",
			Invalid: "enter c, r, s, or q",
		}
	default:
		return missionReviewPromptState{
			Message: "Human approval: approve or provide feedback to rerun this phase.",
			Choices: "[a]pprove  [r]eject with feedback  [s]how artifact  [q]uit",
			Invalid: "enter a, r, s, or q",
		}
	}
}

func nextMissionPhaseName(missionRun *MissionRun) string {
	if missionRun == nil {
		return ""
	}
	nextIndex := missionRun.CurrentPhase + 1
	if nextIndex < 0 || nextIndex >= len(missionRun.Phases) {
		return ""
	}
	return strings.TrimSpace(missionRun.Phases[nextIndex].Name)
}

func currentMissionArtifactRefs(store *Store, missionRun *MissionRun) []missionArtifactRef {
	current := currentMissionPhase(missionRun)
	if store == nil || missionRun == nil || current == nil || current.RunID == "" || len(current.Artifacts) == 0 {
		return nil
	}
	paths := store.PathsForRun(&RunRecord{
		WorkspaceID: missionRun.WorkspaceID,
		RunID:       current.RunID,
	})
	artifacts := make([]missionArtifactRef, 0, len(current.Artifacts))
	for _, name := range current.Artifacts {
		artifacts = append(artifacts, missionArtifactRef{
			Name:      name,
			PhaseName: current.Name,
			RunID:     current.RunID,
			Path:      filepath.Join(paths.ArtifactsDir, name),
		})
	}
	return artifacts
}

func missionArtifactSize(path string) string {
	info, err := os.Stat(path)
	if err != nil {
		return ""
	}
	size := info.Size()
	switch {
	case size < 1024:
		return fmt.Sprintf("%d B", size)
	case size < 1024*1024:
		return fmt.Sprintf("%.1f KiB", float64(size)/1024.0)
	default:
		return fmt.Sprintf("%.1f MiB", float64(size)/(1024.0*1024.0))
	}
}
