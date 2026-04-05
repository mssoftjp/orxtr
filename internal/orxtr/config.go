package orxtr

import (
	"errors"
	"os"
	"path/filepath"

	configx "github.com/mssoftjp/orxtr/internal/configx"
)

type ConfigOverrides = configx.Overrides
type fileConfig = configx.FileConfig
type fileExecutionPolicy = configx.FileExecutionPolicy
type fileProviders = configx.FileProviders
type fileCodexProviderConfig = configx.FileCodexProviderConfig
type fileClaudeProviderConfig = configx.FileClaudeProviderConfig
type fileCopilotProviderConfig = configx.FileCopilotProviderConfig
type fileUIConfig = configx.FileUIConfig
type fileEvaluatorConfig = configx.FileEvaluatorConfig
type ConfigLayer = configx.ConfigLayer
type ConfigValueSource = configx.ConfigValueSource
type ResolvedConfig = configx.ResolvedConfig

func DefaultConfig() Config {
	return configx.Default()
}

func LoadConfig(workspaceRoot string, overrides ConfigOverrides) (Config, error) {
	stateRoot, err := StateRoot()
	if err != nil {
		return Config{}, err
	}
	paths := []string{filepath.Join(stateRoot, "config.toml")}
	if workspaceRoot != "" {
		paths = append(paths,
			filepath.Join(workspaceRoot, ".orxtr", "config.toml"),
			filepath.Join(workspaceRoot, ".orxtr", "local.toml"),
		)
	}
	return configx.Load(paths, overrides)
}

func LoadResolvedConfig(workspaceRoot string, overrides ConfigOverrides) (ResolvedConfig, error) {
	stateRoot, err := StateRoot()
	if err != nil {
		return ResolvedConfig{}, err
	}
	paths := []string{filepath.Join(stateRoot, "config.toml")}
	if workspaceRoot != "" {
		paths = append(paths,
			filepath.Join(workspaceRoot, ".orxtr", "config.toml"),
			filepath.Join(workspaceRoot, ".orxtr", "local.toml"),
		)
	}
	return configx.LoadResolved(paths, overrides)
}

func loadPartialConfig(path string) (fileConfig, error) {
	return configx.LoadPartial(path)
}

func mergeConfig(dst *Config, partial fileConfig) {
	configx.Merge(dst, partial)
}

func validateConfig(cfg Config) error {
	return configx.Validate(cfg)
}

func RenderDefaultWorkspaceConfig() []byte {
	return configx.RenderDefaultWorkspaceConfig()
}

func RenderDefaultWorkspaceLocalConfig() []byte {
	return configx.RenderDefaultWorkspaceLocalConfig()
}

func IsMissingCommand(err error) bool {
	var pathErr *os.PathError
	return errors.As(err, &pathErr)
}
