package buildinfo

import "runtime"

// These values are expected to be overridden via -ldflags in release builds.
var (
	Version = "0.1.2"
	Commit  = "unknown"
	Date    = ""
)

type Info struct {
	Version   string `json:"version"`
	Commit    string `json:"commit"`
	Date      string `json:"date,omitempty"`
	GoVersion string `json:"go_version"`
}

func Current() Info {
	return Info{
		Version:   Version,
		Commit:    Commit,
		Date:      Date,
		GoVersion: runtime.Version(),
	}
}
