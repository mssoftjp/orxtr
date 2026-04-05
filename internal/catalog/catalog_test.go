package catalog

import (
	"reflect"
	"testing"
)

func TestLoadBuiltin(t *testing.T) {
	cat, err := LoadBuiltin()
	if err != nil {
		t.Fatalf("LoadBuiltin() error = %v", err)
	}
	for _, provider := range []string{"codex", "claude", "copilot"} {
		if got := cat.Models(provider); len(got) == 0 {
			t.Fatalf("Models(%q) = %#v, want non-empty", provider, got)
		}
	}
}

func TestDecodeInvalidTOML(t *testing.T) {
	if _, err := decode([]byte("[")); err == nil {
		t.Fatal("decode(invalid) error = nil, want failure")
	}
}

func TestModels(t *testing.T) {
	cat := MustBuiltin()
	got := cat.Models("codex")
	if len(got) != 2 {
		t.Fatalf("Models(codex) len = %d, want 2", len(got))
	}
	if got[0].Value != "gpt-5.4-mini" || got[1].Value != "gpt-5.4" {
		t.Fatalf("Models(codex) = %#v", got)
	}
}

func TestDefaultEfforts(t *testing.T) {
	cat := MustBuiltin()
	got := cat.DefaultEfforts("claude")
	want := []string{"low", "medium", "high"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("DefaultEfforts(claude) = %#v, want %#v", got, want)
	}
}

func TestEffortsForKnownModel(t *testing.T) {
	cat := MustBuiltin()
	got := cat.EffortsFor("claude", "claude-opus-4-6")
	want := []string{"low", "medium", "high", "max"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("EffortsFor(claude, opus) = %#v, want %#v", got, want)
	}
}

func TestEffortsForUnknownModelFallsBackToDefault(t *testing.T) {
	cat := MustBuiltin()
	got := cat.EffortsFor("codex", "unknown")
	want := []string{"low", "medium", "high", "xhigh"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("EffortsFor(codex, unknown) = %#v, want %#v", got, want)
	}
}

func TestFirstModelByTier(t *testing.T) {
	cat := MustBuiltin()
	got, ok := cat.FirstModelByTier("codex", "mini")
	if !ok {
		t.Fatal("FirstModelByTier(codex, mini) ok = false, want true")
	}
	if got.Value != "gpt-5.4-mini" {
		t.Fatalf("FirstModelByTier(codex, mini) = %#v", got)
	}
	if _, ok := cat.FirstModelByTier("copilot", "full"); ok {
		t.Fatal("FirstModelByTier(copilot, full) ok = true, want false")
	}
}

func TestProviders(t *testing.T) {
	cat := MustBuiltin()
	got := cat.Providers()
	want := []string{"claude", "codex", "copilot"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("Providers() = %#v, want %#v", got, want)
	}
}

func TestQueryMethodsReturnCopies(t *testing.T) {
	cat := MustBuiltin()

	models := cat.Models("codex")
	models[0].Label = "changed"
	models[0].Efforts[0] = "changed"
	againModels := cat.Models("codex")
	if againModels[0].Label != "GPT-5.4 mini" {
		t.Fatalf("Models() returned shared struct data: %#v", againModels)
	}
	if againModels[0].Efforts[0] != "low" {
		t.Fatalf("Models() returned shared slice data: %#v", againModels)
	}

	efforts := cat.DefaultEfforts("claude")
	efforts[0] = "changed"
	againEfforts := cat.DefaultEfforts("claude")
	if againEfforts[0] != "low" {
		t.Fatalf("DefaultEfforts() returned shared slice data: %#v", againEfforts)
	}
}
