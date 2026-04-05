package catalog

import (
	_ "embed"
	"fmt"
	"sort"
	"strings"
	"sync"

	"github.com/pelletier/go-toml/v2"
)

//go:embed builtin.toml
var builtinData []byte

// ModelEntry describes a single model available for a provider.
type ModelEntry struct {
	Label   string   `toml:"label"`
	Value   string   `toml:"value"`
	Efforts []string `toml:"efforts"`
	Tier    string   `toml:"tier"`
}

// ProviderCatalog holds the default efforts and available models for one provider.
type ProviderCatalog struct {
	DefaultEfforts []string     `toml:"default_efforts"`
	Models         []ModelEntry `toml:"models"`
}

// Catalog is the top-level container mapping provider names to their catalogs.
type Catalog struct {
	providers map[string]*ProviderCatalog
}

// LoadBuiltin decodes the embedded builtin.toml and returns a Catalog.
func LoadBuiltin() (*Catalog, error) {
	return decode(builtinData)
}

var (
	builtinOnce sync.Once
	builtinCat  *Catalog
)

// MustBuiltin returns the built-in catalog, decoding it once on first call.
// It panics if the embedded data is invalid.
func MustBuiltin() *Catalog {
	builtinOnce.Do(func() {
		c, err := LoadBuiltin()
		if err != nil {
			panic("catalog: load builtin: " + err.Error())
		}
		builtinCat = c
	})
	return builtinCat
}

func decode(data []byte) (*Catalog, error) {
	var raw map[string]*ProviderCatalog
	if err := toml.Unmarshal(data, &raw); err != nil {
		return nil, fmt.Errorf("catalog: decode: %w", err)
	}
	return &Catalog{providers: raw}, nil
}

// Models returns the model entries for the given provider.
// The returned slice is a copy.
func (c *Catalog) Models(provider string) []ModelEntry {
	if c == nil {
		return nil
	}
	p := c.providers[strings.TrimSpace(provider)]
	if p == nil {
		return nil
	}
	out := make([]ModelEntry, len(p.Models))
	for i, m := range p.Models {
		out[i] = ModelEntry{
			Label:   m.Label,
			Value:   m.Value,
			Efforts: copyStrings(m.Efforts),
			Tier:    m.Tier,
		}
	}
	return out
}

// DefaultEfforts returns the default effort levels for the given provider.
// The returned slice is a copy.
func (c *Catalog) DefaultEfforts(provider string) []string {
	if c == nil {
		return nil
	}
	p := c.providers[strings.TrimSpace(provider)]
	if p == nil {
		return nil
	}
	return copyStrings(p.DefaultEfforts)
}

// EffortsFor returns the effort levels for a specific model within a provider.
// If the model is not found, it falls back to DefaultEfforts.
func (c *Catalog) EffortsFor(provider, modelValue string) []string {
	if c == nil {
		return nil
	}
	modelValue = strings.TrimSpace(modelValue)
	p := c.providers[strings.TrimSpace(provider)]
	if p == nil {
		return nil
	}
	if modelValue != "" {
		for _, m := range p.Models {
			if m.Value == modelValue {
				return copyStrings(m.Efforts)
			}
		}
	}
	return copyStrings(p.DefaultEfforts)
}

// FirstModelByTier returns the first model entry matching the given tier
// for the specified provider. Returns false if no match is found.
func (c *Catalog) FirstModelByTier(provider, tier string) (ModelEntry, bool) {
	if c == nil {
		return ModelEntry{}, false
	}
	p := c.providers[strings.TrimSpace(provider)]
	if p == nil {
		return ModelEntry{}, false
	}
	for _, m := range p.Models {
		if m.Tier == tier {
			return ModelEntry{
				Label:   m.Label,
				Value:   m.Value,
				Efforts: copyStrings(m.Efforts),
				Tier:    m.Tier,
			}, true
		}
	}
	return ModelEntry{}, false
}

// Providers returns the sorted list of provider names in the catalog.
func (c *Catalog) Providers() []string {
	if c == nil {
		return nil
	}
	names := make([]string, 0, len(c.providers))
	for name := range c.providers {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

func copyStrings(s []string) []string {
	if s == nil {
		return nil
	}
	out := make([]string, len(s))
	copy(out, s)
	return out
}
