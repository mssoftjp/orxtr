package orxtr

import (
	"github.com/mssoftjp/orxtr/internal/mission"
	"github.com/mssoftjp/orxtr/internal/provider"
	providerapi "github.com/mssoftjp/orxtr/internal/providerapi"
)

type RunSpec = providerapi.RunSpec
type EventSink = providerapi.EventSink
type Provider = providerapi.Provider
type DoctorDetectCapable = providerapi.DoctorDetectCapable
type PreflightCapable = providerapi.PreflightCapable
type PreflightWithSpecCapable = providerapi.PreflightWithSpecCapable
type PreflightSpec = providerapi.PreflightSpec
type Handle = providerapi.Handle

func ProviderModel(cfg Config, name string) string {
	return provider.DefaultModel(cfg, name)
}

func ProviderEffort(cfg Config, name string) string {
	effort, err := mission.NormalizePhaseEffort(name, provider.DefaultEffort(cfg, name))
	if err != nil {
		return ""
	}
	return effort
}

func AllowOutsideGit(cfg Config) bool {
	return cfg.ExecutionPolicy.AllowOutsideGit
}
