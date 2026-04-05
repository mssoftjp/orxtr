package copilot

import "github.com/mssoftjp/orxtr/internal/schema"

var inspectExcludedTools = []string{
	"write",
	"edit",
	"apply_patch",
	"create_file",
	"delete_file",
	"rename_file",
	"move_file",
	"bash",
}

func permissionArgs(mode string) []string {
	args := []string{"--allow-all-tools", "--no-ask-user"}
	if mode != schema.ModeMutate {
		args = append(args, "--excluded-tools", joinToolList(inspectExcludedTools))
	}
	return args
}

func joinToolList(values []string) string {
	if len(values) == 0 {
		return ""
	}
	out := values[0]
	for _, value := range values[1:] {
		out += "," + value
	}
	return out
}
