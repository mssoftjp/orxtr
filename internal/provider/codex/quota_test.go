package codex

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/mssoftjp/orxtr/internal/schema"
)

func TestQuotaSourceFetchParsesPrimaryAndSecondaryWindows(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.Header.Get("Authorization"); got != "Bearer test-token" {
			t.Fatalf("Authorization = %q", got)
		}
		if got := r.Header.Get("ChatGPT-Account-Id"); got != "acct-top-level" {
			t.Fatalf("ChatGPT-Account-Id = %q", got)
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"primary_window": map[string]any{
				"used_percent": 82.3,
				"reset_at":     "2026-04-01T00:00:00Z",
			},
			"secondary_window": map[string]any{
				"used_percent": "37",
				"reset_at":     "2026-04-07T00:00:00Z",
			},
			"code_review_rate_limit": map[string]any{
				"used_percent": 50,
			},
		})
	}))
	defer server.Close()

	source := &QuotaSource{
		Client:   server.Client(),
		UsageURL: server.URL,
		ReadFile: func(string) ([]byte, error) {
			return []byte(`{"access_token":"test-token","account_id":"acct-top-level"}`), nil
		},
		UserHomeDir: func() (string, error) { return t.TempDir(), nil },
		Now:         func() time.Time { return time.Date(2026, 3, 31, 12, 0, 0, 0, time.UTC) },
	}

	snapshots, err := source.Fetch(context.Background())
	if err != nil {
		t.Fatalf("Fetch(): %v", err)
	}
	if len(snapshots) != 2 {
		t.Fatalf("len(snapshots) = %d, want 2", len(snapshots))
	}
	if snapshots[0].Provider != schema.ProviderCodex || snapshots[0].Window != schema.QuotaWindowSession || snapshots[0].RemainingPercent != 18 || !snapshots[0].Reliable {
		t.Fatalf("snapshots[0] = %+v", snapshots[0])
	}
	if snapshots[1].Window != schema.QuotaWindowWeekly || snapshots[1].RemainingPercent != 63 {
		t.Fatalf("snapshots[1] = %+v", snapshots[1])
	}
}

func TestQuotaSourceFetchParsesNestedRateLimitWindowsAndUnixReset(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.Header.Get("Authorization"); got != "Bearer nested-token" {
			t.Fatalf("Authorization = %q", got)
		}
		if got := r.Header.Get("ChatGPT-Account-Id"); got != "acct-nested" {
			t.Fatalf("ChatGPT-Account-Id = %q", got)
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"rate_limit": map[string]any{
				"primary_window": map[string]any{
					"used_percent": 5,
					"reset_at":     1774965069,
				},
				"secondary_window": map[string]any{
					"used_percent": 78,
					"reset_at":     "1775181748",
				},
			},
		})
	}))
	defer server.Close()

	source := &QuotaSource{
		Client:   server.Client(),
		UsageURL: server.URL,
		ReadFile: func(string) ([]byte, error) {
			return []byte(`{"tokens":{"access_token":"nested-token","account_id":"acct-nested"}}`), nil
		},
		UserHomeDir: func() (string, error) { return t.TempDir(), nil },
		Now:         func() time.Time { return time.Date(2026, 3, 31, 12, 0, 0, 0, time.UTC) },
	}

	snapshots, err := source.Fetch(context.Background())
	if err != nil {
		t.Fatalf("Fetch(): %v", err)
	}
	if len(snapshots) != 2 {
		t.Fatalf("len(snapshots) = %d, want 2", len(snapshots))
	}
	if snapshots[0].Window != schema.QuotaWindowSession || snapshots[0].RemainingPercent != 95 || snapshots[0].ResetsAt != "2026-03-31T13:51:09Z" {
		t.Fatalf("snapshots[0] = %+v", snapshots[0])
	}
	if snapshots[1].Window != schema.QuotaWindowWeekly || snapshots[1].RemainingPercent != 22 || snapshots[1].ResetsAt != "2026-04-03T02:02:28Z" {
		t.Fatalf("snapshots[1] = %+v", snapshots[1])
	}
}

func TestQuotaSourceFetchRejectsMissingToken(t *testing.T) {
	source := &QuotaSource{
		ReadFile:    func(string) ([]byte, error) { return []byte(`{"tokens":{}}`), nil },
		UserHomeDir: func() (string, error) { return t.TempDir(), nil },
	}

	if _, err := source.Fetch(context.Background()); err == nil {
		t.Fatal("Fetch() expected error for missing access token")
	}
}

func TestQuotaSourceFetchSupportsLegacyAuthObject(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.Header.Get("Authorization"); got != "Bearer legacy-token" {
			t.Fatalf("Authorization = %q", got)
		}
		if got := r.Header.Get("ChatGPT-Account-Id"); got != "acct-legacy" {
			t.Fatalf("ChatGPT-Account-Id = %q", got)
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"primary_window": map[string]any{
				"used_percent": 20,
			},
		})
	}))
	defer server.Close()

	source := &QuotaSource{
		Client:   server.Client(),
		UsageURL: server.URL,
		ReadFile: func(string) ([]byte, error) {
			return []byte(`{"auth":{"access_token":"legacy-token","account_id":"acct-legacy"}}`), nil
		},
		UserHomeDir: func() (string, error) { return t.TempDir(), nil },
		Now:         func() time.Time { return time.Date(2026, 3, 31, 12, 0, 0, 0, time.UTC) },
	}

	snapshots, err := source.Fetch(context.Background())
	if err != nil {
		t.Fatalf("Fetch(): %v", err)
	}
	if len(snapshots) != 1 || snapshots[0].RemainingPercent != 80 {
		t.Fatalf("snapshots = %#v", snapshots)
	}
}

func TestAccessTokenFromAuthRecordIgnoresIDToken(t *testing.T) {
	if token := accessTokenFromAuthRecord(map[string]any{
		"id_token": "id-only",
	}); token != "" {
		t.Fatalf("accessTokenFromAuthRecord(id-only) = %q, want empty", token)
	}
}

func TestParseUsageWindowIgnoresInvalidPayload(t *testing.T) {
	if snapshot, ok := parseUsageWindow(schema.ProviderCodex, schema.QuotaWindowSession, map[string]any{"reset_at": "2026-04-01T00:00:00Z"}, "2026-03-31T00:00:00Z"); ok || snapshot.Window != "" {
		t.Fatalf("parseUsageWindow() = %+v/%v, want zero/false", snapshot, ok)
	}
}
