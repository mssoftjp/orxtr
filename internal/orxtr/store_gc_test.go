package orxtr

import (
	"testing"
)

func TestFlagHelpers(t *testing.T) {
	var list stringListFlag
	if err := list.Set("one"); err != nil {
		t.Fatalf("stringListFlag.Set(): %v", err)
	}
	if err := list.Set("two"); err != nil {
		t.Fatalf("stringListFlag.Set(): %v", err)
	}
	if got := list.String(); got != "one,two" {
		t.Fatalf("stringListFlag.String() = %q, want one,two", got)
	}

	var flag optionalBoolFlag
	if flag.String() != "" {
		t.Fatalf("optionalBoolFlag.String() = %q, want empty", flag.String())
	}
	if err := flag.Set(""); err != nil {
		t.Fatalf("optionalBoolFlag.Set(true): %v", err)
	}
	if !flag.value || flag.String() != "true" {
		t.Fatalf("optionalBoolFlag(true) = %+v", flag)
	}
	if err := flag.Set("false"); err != nil {
		t.Fatalf("optionalBoolFlag.Set(false): %v", err)
	}
	if flag.value || flag.String() != "false" {
		t.Fatalf("optionalBoolFlag(false) = %+v", flag)
	}
}
