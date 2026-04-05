package ids

import (
	"crypto/sha256"
	"encoding/hex"
	"math/rand"
	"os"
	"time"
)

func WorkspaceID(workspaceRoot string) string {
	sum := sha256.Sum256([]byte(workspaceRoot))
	return "ws_" + hex.EncodeToString(sum[:])[:16]
}

func RepoID(repoRoot string) string {
	sum := sha256.Sum256([]byte(repoRoot))
	return "repo_" + hex.EncodeToString(sum[:])[:16]
}

func RunID(now time.Time) string {
	const alphabet = "0123456789abcdef"
	random := make([]byte, 12)
	rng := rand.New(rand.NewSource(now.UnixNano() ^ int64(os.Getpid())))
	for i := range random {
		random[i] = alphabet[rng.Intn(len(alphabet))]
	}
	return "run_" + now.UTC().Format("20060102T150405Z") + "_" + string(random)
}

func MissionRunID(now time.Time) string {
	const alphabet = "0123456789abcdef"
	random := make([]byte, 12)
	rng := rand.New(rand.NewSource((now.UnixNano() << 1) ^ int64(os.Getpid())))
	for i := range random {
		random[i] = alphabet[rng.Intn(len(alphabet))]
	}
	return "mr_" + now.UTC().Format("20060102T150405Z") + "_" + string(random)
}
