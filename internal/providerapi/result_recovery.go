package providerapi

import (
	"path/filepath"
	"strings"
)

const (
	workspaceRecoveryDirName = "provider-results"
	ResultRecoveryPathToken  = "{{orxtr:result_recovery_path}}"
)

func WorkspaceResultRecoveryRelPath(runID string) string {
	name := strings.TrimSpace(runID)
	if name == "" {
		name = "current"
	}
	return filepath.Join(".orxtr", workspaceRecoveryDirName, name+".json")
}

func WorkspaceResultRecoveryPath(workspaceRoot, runID string) string {
	rel := WorkspaceResultRecoveryRelPath(runID)
	if strings.TrimSpace(workspaceRoot) == "" {
		return rel
	}
	return filepath.Join(workspaceRoot, rel)
}

func BindResultRecoveryPath(prompt, workspaceRoot, runID string) string {
	if !strings.Contains(prompt, ResultRecoveryPathToken) {
		return prompt
	}
	return strings.ReplaceAll(prompt, ResultRecoveryPathToken, WorkspaceResultRecoveryPath(workspaceRoot, runID))
}
