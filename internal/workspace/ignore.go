package workspace

import (
	"os"
	"path/filepath"
	"strings"

	errs "github.com/mssoftjp/orxtr/internal/errs"
)

var (
	ignoreReadFile = os.ReadFile
	ignoreOpenFile = os.OpenFile
	ignoreStat     = os.Stat
)

func EnsureIgnored(workspaceRoot, path string) error {
	target := filepath.Join(workspaceRoot, ".gitignore")
	infoExclude := filepath.Join(workspaceRoot, ".git", "info", "exclude")
	if fileExists(infoExclude) {
		target = infoExclude
	}
	var existing string
	if fileExists(target) {
		data, err := ignoreReadFile(target)
		if err != nil {
			return errs.Wrap(errs.CodeInternal, "read ignore file", err)
		}
		existing = string(data)
	}
	if strings.Contains(existing, path) {
		return nil
	}
	file, err := ignoreOpenFile(target, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return errs.Wrap(errs.CodeInternal, "open ignore file", err)
	}
	defer func() { _ = file.Close() }()
	if _, err := file.WriteString(path + "\n"); err != nil {
		return errs.Wrap(errs.CodeInternal, "append ignore file", err)
	}
	return nil
}

func fileExists(path string) bool {
	_, err := ignoreStat(path)
	return err == nil
}
