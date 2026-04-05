package copilot

import (
	"os"
	"testing"
)

// The entire copilot package test suite is opt-in for baseline runs.
// Even the hermetic tests are provider-specific coverage that we keep out of
// default `go test ./...` until Copilot returns to the default test matrix.
func TestMain(m *testing.M) {
	if os.Getenv("ORXTR_TEST_COPILOT") != "1" {
		os.Exit(0)
	}
	os.Exit(m.Run())
}
