# Releasing orxtr

## Release flow

### 1. Update CHANGELOG (stable releases only)

Add a new section to `CHANGELOG.md` with the version and date:

```markdown
## v0.2.0 — 2026-XX-XX

- Added ...
- Fixed ...
```

Pre-releases (`-rc`, `-alpha`, `-beta`) do not require a CHANGELOG entry.

### 2. Run the release script

```bash
# Stable release
./scripts/release.sh v0.2.0

# Pre-release
./scripts/release.sh v0.2.0-rc.1
```

The script will:

- Validate the version format (`vX.Y.Z` or `vX.Y.Z-suffix`)
- Check the working tree is clean
- Warn if CHANGELOG is missing the version (stable only)
- Run `make test`
- Prompt for confirmation
- Create the git tag and push it

### 3. GitHub Actions handles the rest

Once the tag is pushed, `.github/workflows/release.yml` automatically:

- Runs tests against the tagged commit
- Builds a darwin/arm64 binary
- Creates tar.gz archives
- Generates `checksums.txt`
- Uses the matching `CHANGELOG.md` section as the GitHub Release notes when present
- Publishes a GitHub Release (pre-release flag is set automatically for `-rc`, `-alpha`, `-beta`, `-dev` suffixes)

### 4. Verify the release

After the workflow completes:

```bash
# Download and verify
curl -L -O "https://github.com/mssoftjp/orxtr/releases/download/v0.2.0/orxtr_v0.2.0_darwin_arm64.tar.gz"
curl -L -O "https://github.com/mssoftjp/orxtr/releases/download/v0.2.0/checksums.txt"
shasum -a 256 -c checksums.txt --ignore-missing

# Check build metadata
tar -xzf orxtr_v0.2.0_darwin_arm64.tar.gz
./orxtr_v0.2.0_darwin_arm64 version --json
```

Confirm `version`, `commit`, and `date` match the tag.

## Versioning

- Follow [Semantic Versioning](https://semver.org/): `vMAJOR.MINOR.PATCH`
- Use pre-release suffixes for work-in-progress: `v0.2.0-rc.1`, `v0.2.0-beta.1`
- Tags must start with `v`

## Build metadata

Release builds embed version metadata via `-ldflags`. `orxtr version --json` reports:

- `version` — the git tag
- `commit` — the tagged commit SHA
- `date` — build timestamp
- `go_version` — Go toolchain version

For local builds without metadata, `version` defaults to `dev`.

## Provider smoke tests

These are optional and require provider credentials:

```bash
ORXTR_E2E_CODEX=1  go test ./internal/orxtr -run TestE2ECodexWorkflow -count=1
ORXTR_E2E_CLAUDE=1 go test ./internal/orxtr -run TestE2EClaudeWorkflow -count=1
```

These are environment readiness checks, not release blockers.
