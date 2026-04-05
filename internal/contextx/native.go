package contextx

import (
	"bytes"
	"os"

	hookpkg "github.com/mssoftjp/orxtr/internal/hook"
	"github.com/mssoftjp/orxtr/internal/provider"
)

// DetectNativeInstructionPaths returns paths to provider-native instruction
// files that exist in the given workspace root.
func (c *Collector) DetectNativeInstructionPaths(workspaceRoot, providerName string) ([]string, error) {
	return c.detectNativeInstructionPaths(nativeInstructionCandidates(workspaceRoot, providerName))
}

// DetectAllNativeInstructionPaths returns native instruction paths for all known providers.
func (c *Collector) DetectAllNativeInstructionPaths(workspaceRoot string) ([]string, error) {
	candidates := []string{}
	for _, providerName := range provider.ProvidersWithNativeInstructions() {
		candidates = append(candidates, nativeInstructionCandidates(workspaceRoot, providerName)...)
	}
	return c.detectNativeInstructionPaths(candidates)
}

func (c *Collector) detectNativeInstructionPaths(candidates []string) ([]string, error) {
	paths := make([]string, 0, len(candidates))
	seen := make(map[string]struct{}, len(candidates))
	readFile := c.deps.ReadFile
	if readFile == nil {
		readFile = os.ReadFile
	}
	for _, candidate := range candidates {
		if c.deps.FileExists(candidate) {
			data, err := readFile(candidate)
			if err != nil {
				return nil, err
			}
			if bytes.Contains(data, []byte(hookpkg.GeneratedNativeInstructionHeader())) {
				continue
			}
			resolved, err := c.deps.RealPath(candidate)
			if err != nil {
				return nil, err
			}
			if _, ok := seen[resolved]; ok {
				continue
			}
			seen[resolved] = struct{}{}
			paths = append(paths, resolved)
		}
	}
	return paths, nil
}

func nativeInstructionCandidates(workspaceRoot, providerName string) []string {
	return provider.NativeInstructionCandidates(workspaceRoot, providerName)
}
