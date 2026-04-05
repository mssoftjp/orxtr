package repopath

import "testing"

func TestSegment(t *testing.T) {
	testCases := []struct {
		name   string
		repoID string
		want   string
	}{
		{name: "strips prefix", repoID: "repo_abc", want: "abc"},
		{name: "trims whitespace", repoID: " repo_demo ", want: "demo"},
		{name: "falls back for prefix only", repoID: "repo_", want: "workspace"},
		{name: "falls back for empty", repoID: "", want: "workspace"},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			if got := Segment(tc.repoID); got != tc.want {
				t.Fatalf("Segment(%q) = %q, want %q", tc.repoID, got, tc.want)
			}
		})
	}
}
