package orxtr

import (
	"github.com/mssoftjp/orxtr/internal/rundir"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func requirePython3(t *testing.T) {
	t.Helper()
	if _, err := exec.LookPath("python3"); err != nil {
		t.Skip("python3 is required for fake provider tests")
	}
}

func writeExecutableScript(t *testing.T, dir, name, content string) string {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte(content), 0o755); err != nil {
		t.Fatalf("WriteFile(%s): %v", name, err)
	}
	return path
}

func prepareProviderSpec(t *testing.T, mode string) (RunSpec, string) {
	t.Helper()
	workspaceRoot := filepath.Join(t.TempDir(), "workspace")
	runDir := filepath.Join(t.TempDir(), "run")
	if err := os.MkdirAll(workspaceRoot, 0o700); err != nil {
		t.Fatalf("MkdirAll(workspace): %v", err)
	}
	if err := os.MkdirAll(runDir, 0o700); err != nil {
		t.Fatalf("MkdirAll(run): %v", err)
	}
	spec := RunSpec{
		RunID:              "run_process_test",
		WorkspaceRoot:      workspaceRoot,
		InvocationCWD:      workspaceRoot,
		CompiledPromptPath: rundir.PromptCompiledPath(runDir),
		SchemaPath:         rundir.SchemaJSONPath(runDir),
		ResultPath:         rundir.ResultJSONPath(runDir),
		RawEventsPath:      rundir.RawEventsPath(runDir),
		StderrPath:         rundir.StderrLogPath(runDir),
		Mode:               mode,
		RuleSet:            "base",
		AllowOutsideGit:    true,
		Model:              "test-model",
	}
	if err := os.WriteFile(spec.CompiledPromptPath, []byte("test prompt\n"), 0o600); err != nil {
		t.Fatalf("WriteFile(prompt): %v", err)
	}
	if err := os.WriteFile(spec.SchemaPath, StructuredResultSchema(), 0o600); err != nil {
		t.Fatalf("WriteFile(schema): %v", err)
	}
	return spec, runDir
}

func writeFakeCodexScript(t *testing.T, dir string) string {
	t.Helper()
	requirePython3(t)
	return writeExecutableScript(t, dir, "codex", `#!/usr/bin/env python3
import json
import os
import sys
import time

def write_args():
    path = os.environ.get("FAKE_ARGS_FILE")
    if path:
        with open(path, "w", encoding="utf-8") as fh:
            json.dump(sys.argv[1:], fh)

def emit(obj):
    sys.stdout.write(json.dumps(obj) + "\n")
    sys.stdout.flush()

def write_files(env_name):
    raw = os.environ.get(env_name)
    if not raw:
        return
    for rel_path, content in json.loads(raw).items():
        path = os.path.join(os.getcwd(), rel_path)
        os.makedirs(os.path.dirname(path), exist_ok=True)
        with open(path, "w", encoding="utf-8") as fh:
            fh.write(content)

def summary_for_prompt(prompt, default_summary, phase_completion_env):
    if "You are a phase completion reviewer" in prompt:
        return os.environ.get(phase_completion_env, default_summary)
    return default_summary

def parse_flag(args, name):
    for i, arg in enumerate(args):
        if arg == name and i + 1 < len(args):
            return args[i + 1]
    return ""

def parse_resume_session(args):
    for i, arg in enumerate(args):
        if arg == "-" and i > 0:
            return args[i - 1]
    return "session-codex-resume"

def run_exec(args):
    write_args()
    prompt_path = os.environ.get("FAKE_PROMPT_FILE")
    prompt = sys.stdin.read()
    if prompt_path:
        with open(prompt_path, "w", encoding="utf-8") as fh:
            fh.write(prompt)
    if os.environ.get("FAKE_CODEX_LONG") == "1":
        time.sleep(30)
        return 0
    result_path = parse_flag(args, "--output-last-message")
    session_id = "session-codex-start"
    if len(args) > 1 and args[1] == "resume":
        session_id = parse_resume_session(args)
    if os.environ.get("FAKE_CODEX_INVALID") == "1":
        sys.stdout.write("not-json\n")
        sys.stdout.flush()
    emit({"type": "thread.started", "thread_id": session_id, "timestamp": "2026-03-17T00:00:00Z"})
    emit({"type": "turn.started", "timestamp": "2026-03-17T00:00:01Z"})
    emit({"type": "turn.completed", "timestamp": "2026-03-17T00:00:02Z"})
    write_files("FAKE_CODEX_WRITE_FILES_JSON")
    if result_path:
        summary = summary_for_prompt(prompt, os.environ.get("FAKE_CODEX_SUMMARY_MD", "codex completed"), "FAKE_CODEX_PHASE_COMPLETION_SUMMARY_MD")
        payload = {
            "task_state": os.environ.get("FAKE_TASK_STATE", "done"),
            "summary_md": summary,
            "next_action": "none",
            "questions": [],
            "warnings": []
        }
        artifacts_json = os.environ.get("FAKE_CODEX_ARTIFACTS_JSON")
        if artifacts_json:
            payload["artifacts"] = json.loads(artifacts_json)
        with open(result_path, "w", encoding="utf-8") as fh:
            json.dump(payload, fh)
    sys.stderr.write("stderr from codex\n")
    sys.stderr.flush()
    return int(os.environ.get("FAKE_CODEX_EXIT", "0"))

def run_app_server():
    while True:
        line = sys.stdin.readline()
        if not line:
            return 0
        request = json.loads(line)
        method = request.get("method")
        if method == "initialized":
            continue
        if method == "initialize":
            if os.environ.get("FAKE_APPSERVER_BAD_INIT") == "1":
                sys.stdout.write("{bad json}\n")
                sys.stdout.flush()
                return 0
            emit({"id": request.get("id"), "result": {"userAgent": "fake-codex"}})
            continue
        if method == "thread/read":
            thread_id = request.get("params", {}).get("threadId")
            if thread_id == "missing":
                emit({"id": request.get("id"), "error": {"code": -32004, "message": "thread not found"}})
                continue
            emit({"id": request.get("id"), "result": {"thread": {
                "id": thread_id,
                "cwd": "/tmp/workspace",
                "name": "Demo thread",
                "preview": "Preview text",
                "path": "/tmp/workspace",
                "modelProvider": "codex",
                "createdAt": 10,
                "updatedAt": 20,
                "status": {"type": "active"}
            }}})
            continue
        if method == "thread/list":
            emit({"id": request.get("id"), "result": {"data": [{
                "id": "thread-1",
                "cwd": "/tmp/workspace",
                "name": "Listed thread",
                "preview": "Listed preview",
                "path": "/tmp/workspace",
                "modelProvider": "codex",
                "createdAt": 11,
                "updatedAt": 21,
                "status": {"type": "completed"}
            }], "nextCursor": "cursor-2"}})
            continue

if sys.argv[1:] == ["login", "status"]:
    sys.exit(0)
if sys.argv[1:] == ["exec", "--help"]:
    sys.stdout.write("--json --output-schema --output-last-message --sandbox --skip-git-repo-check --ask-for-approval --config resume\n")
    sys.exit(0)
if sys.argv[1:] == ["exec", "resume", "--help"]:
    sys.stdout.write("--cd --output-schema\n")
    sys.exit(0)
if len(sys.argv) > 1 and sys.argv[1] == "app-server":
    sys.exit(run_app_server())
if len(sys.argv) > 1 and sys.argv[1] == "exec":
    sys.exit(run_exec(sys.argv[1:]))
sys.exit(1)
`)
}

func writeFakeClaudeScript(t *testing.T, dir string) string {
	t.Helper()
	requirePython3(t)
	return writeExecutableScript(t, dir, "claude", `#!/usr/bin/env python3
import json
import os
import sys
import time

def write_args():
    path = os.environ.get("FAKE_ARGS_FILE")
    if path:
        with open(path, "w", encoding="utf-8") as fh:
            json.dump(sys.argv[1:], fh)

def emit(obj):
    sys.stdout.write(json.dumps(obj) + "\n")
    sys.stdout.flush()

def write_files(env_name):
    raw = os.environ.get(env_name)
    if not raw:
        return
    for rel_path, content in json.loads(raw).items():
        path = os.path.join(os.getcwd(), rel_path)
        os.makedirs(os.path.dirname(path), exist_ok=True)
        with open(path, "w", encoding="utf-8") as fh:
            fh.write(content)

def summary_for_prompt(prompt, default_summary, phase_completion_env):
    if "You are a phase completion reviewer" in prompt:
        return os.environ.get(phase_completion_env, default_summary)
    return default_summary

def parse_flag(args, name):
    for i, arg in enumerate(args):
        if arg == name and i + 1 < len(args):
            return args[i + 1]
    return ""

def run_claude(args):
    write_args()
    prompt_path = os.environ.get("FAKE_PROMPT_FILE")
    prompt = sys.stdin.read()
    if prompt_path:
        with open(prompt_path, "w", encoding="utf-8") as fh:
            fh.write(prompt)
    if os.environ.get("FAKE_CLAUDE_LONG") == "1":
        time.sleep(30)
        return 0
    session_id = parse_flag(args, "-r") or "session-claude-start"
    if os.environ.get("FAKE_CLAUDE_INVALID") == "1":
        sys.stdout.write("not-json\n")
        sys.stdout.flush()
    emit({"type": "system", "subtype": "init", "session_id": session_id})
    emit({"type": "assistant", "session_id": session_id})
    write_files("FAKE_CLAUDE_WRITE_FILES_JSON")
    result_payload = {
        "type": "result",
        "session_id": session_id,
        "structured_output": {
            "task_state": "done",
            "summary_md": summary_for_prompt(prompt, os.environ.get("FAKE_CLAUDE_SUMMARY_MD", "claude completed"), "FAKE_CLAUDE_PHASE_COMPLETION_SUMMARY_MD"),
            "next_action": "none",
            "questions": [],
            "warnings": []
        }
    }
    artifacts_json = os.environ.get("FAKE_CLAUDE_ARTIFACTS_JSON")
    if artifacts_json:
        result_payload["structured_output"]["artifacts"] = json.loads(artifacts_json)
    if os.environ.get("FAKE_CLAUDE_RESULT_TEXT") == "1":
        result_payload = {
            "type": "result",
            "session_id": session_id,
            "result": "{\"task_state\":\"done\",\"summary_md\":\"claude text result\",\"next_action\":\"none\",\"questions\":[],\"warnings\":[]}"
        }
    emit(result_payload)
    sys.stderr.write("stderr from claude\n")
    sys.stderr.flush()
    return int(os.environ.get("FAKE_CLAUDE_EXIT", "0"))

if sys.argv[1:] == ["auth", "status"]:
    sys.stdout.write("{\"loggedIn\": true}\n")
    sys.exit(0)
if sys.argv[1:] == ["--help"]:
    sys.stdout.write("--print --output-format --json-schema --permission-mode --resume --verbose --tools\n")
    sys.exit(0)
sys.exit(run_claude(sys.argv[1:]))
`)
}
