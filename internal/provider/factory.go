// Package provider provides a factory for creating provider runtimes.
package provider

import (
	"github.com/mssoftjp/orxtr/internal/errs"
	"github.com/mssoftjp/orxtr/internal/providerapi"
	"github.com/mssoftjp/orxtr/internal/schema"
)

// NewRuntime creates a provider runtime (implements providerapi.Provider)
// for the given provider name.
func NewRuntime(cfg schema.Config, name string, deps providerapi.ProcessDeps) (providerapi.Provider, error) {
	reg, ok := RegistrationFor(name)
	if !ok || reg.NewRuntime == nil {
		return nil, errs.Wrap(errs.CodeProviderNotFound, "provider not found: "+name, nil)
	}
	return reg.NewRuntime(cfg, deps), nil
}
