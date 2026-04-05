# Contributing

## Development setup

```bash
git clone https://github.com/mssoftjp/orxtr.git
cd orxtr
make hooks
make build
./orxtr version
```

Requires Go 1.24+ and git.

## Build and test

```bash
make build        # build binary
make lint         # run golangci-lint with the CI config
make test         # run all tests
make cover        # run tests with coverage
make ci           # run the local pre-push verification set
```

Provider smoke tests require credentials and are opt-in:

```bash
ORXTR_E2E_CODEX=1  go test ./internal/orxtr -run TestE2ECodexWorkflow -count=1
ORXTR_E2E_CLAUDE=1 go test ./internal/orxtr -run TestE2EClaudeWorkflow -count=1
```

## Submitting changes

1. Fork and create a feature branch
2. Make your changes
3. Run `make ci` before pushing
4. Open a pull request — describe the user-visible behavior change and list verification steps

## What not to commit

- `.orxtr/local.toml` or provider credentials
- Generated run artifacts, coverage files, or local binaries
- AI tool state (`.claude/`, `.codex/`, `.agents/`)
