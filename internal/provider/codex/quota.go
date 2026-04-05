package codex

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/mssoftjp/orxtr/internal/schema"
)

const usageURL = "https://chatgpt.com/backend-api/wham/usage"

type QuotaSource struct {
	Client      *http.Client
	UsageURL    string
	ReadFile    func(string) ([]byte, error)
	UserHomeDir func() (string, error)
	Now         func() time.Time
}

func NewQuotaSource(client *http.Client) *QuotaSource {
	return &QuotaSource{
		Client:      client,
		UsageURL:    usageURL,
		ReadFile:    os.ReadFile,
		UserHomeDir: os.UserHomeDir,
		Now:         time.Now,
	}
}

func (s *QuotaSource) Fetch(ctx context.Context) ([]schema.QuotaSnapshot, error) {
	if s == nil {
		s = NewQuotaSource(nil)
	}
	homeDir, err := s.userHomeDir()()
	if err != nil {
		return nil, err
	}
	authPath := filepath.Join(homeDir, ".codex", "auth.json")
	data, err := s.readFile()(authPath)
	if err != nil {
		return nil, err
	}
	var payload map[string]any
	if err := json.Unmarshal(data, &payload); err != nil {
		return nil, fmt.Errorf("parse codex auth record: %w", err)
	}
	token := strings.TrimSpace(accessTokenFromAuthRecord(payload))
	if token == "" {
		return nil, fmt.Errorf("codex auth record does not contain an access token")
	}
	accountID := strings.TrimSpace(accountIDFromAuthRecord(payload))
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, s.usageEndpoint(), nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	if accountID != "" {
		req.Header.Set("ChatGPT-Account-Id", accountID)
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "orxtr/1 quota")

	resp, err := s.httpClient().Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		msg := strings.TrimSpace(string(body))
		if len(msg) > 200 {
			msg = msg[:200]
		}
		if msg == "" {
			msg = resp.Status
		}
		return nil, fmt.Errorf("codex quota request failed: %s", msg)
	}
	var usage map[string]any
	if err := json.Unmarshal(body, &usage); err != nil {
		return nil, fmt.Errorf("parse codex usage payload: %w", err)
	}
	now := schema.NowRFC3339(s.now()())
	snapshots := make([]schema.QuotaSnapshot, 0, 2)
	if snapshot, ok := parseUsageWindow(schema.ProviderCodex, schema.QuotaWindowSession, usageWindowPayload(usage, "primary_window"), now); ok {
		snapshots = append(snapshots, snapshot)
	}
	if snapshot, ok := parseUsageWindow(schema.ProviderCodex, schema.QuotaWindowWeekly, usageWindowPayload(usage, "secondary_window"), now); ok {
		snapshots = append(snapshots, snapshot)
	}
	return snapshots, nil
}

func parseUsageWindow(provider, window string, raw any, fetchedAt string) (schema.QuotaSnapshot, bool) {
	payload, ok := raw.(map[string]any)
	if !ok {
		return schema.QuotaSnapshot{}, false
	}
	usedPercent, ok := firstNumber(payload, "used_percent", "percent_used", "usage_percent")
	if !ok {
		return schema.QuotaSnapshot{}, false
	}
	remaining := int(math.Round(100 - usedPercent))
	if remaining < 0 {
		remaining = 0
	}
	if remaining > 100 {
		remaining = 100
	}
	return schema.QuotaSnapshot{
		Provider:         provider,
		Window:           window,
		RemainingPercent: remaining,
		FetchedAt:        fetchedAt,
		ResetsAt:         firstTimestamp(payload, "reset_at", "resets_at"),
		Reliable:         true,
	}, true
}

func usageWindowPayload(usage map[string]any, key string) any {
	if usage == nil {
		return nil
	}
	if value, ok := usage[key]; ok {
		return value
	}
	rateLimit, ok := usage["rate_limit"].(map[string]any)
	if !ok {
		return nil
	}
	return rateLimit[key]
}

func accessTokenFromAuthRecord(payload map[string]any) string {
	return authRecordFieldString(payload, "access_token")
}

func accountIDFromAuthRecord(payload map[string]any) string {
	return authRecordFieldString(payload, "account_id")
}

func authRecordFieldString(payload map[string]any, key string) string {
	if payload == nil {
		return ""
	}
	if tokens, ok := payload["tokens"].(map[string]any); ok {
		if text := directString(tokens, key); text != "" {
			return text
		}
	}
	if auth, ok := payload["auth"].(map[string]any); ok {
		if text := directString(auth, key); text != "" {
			return text
		}
	}
	return directString(payload, key)
}

func directString(payload map[string]any, key string) string {
	if payload == nil {
		return ""
	}
	value, ok := payload[key]
	if !ok {
		return ""
	}
	switch typed := value.(type) {
	case string:
		return strings.TrimSpace(typed)
	case fmt.Stringer:
		return strings.TrimSpace(typed.String())
	default:
		return ""
	}
}

func firstString(payload map[string]any, keys ...string) string {
	for _, key := range keys {
		if value, ok := payload[key]; ok {
			switch typed := value.(type) {
			case string:
				if text := strings.TrimSpace(typed); text != "" {
					return text
				}
			case fmt.Stringer:
				if text := strings.TrimSpace(typed.String()); text != "" {
					return text
				}
			}
		}
	}
	return ""
}

func firstTimestamp(payload map[string]any, keys ...string) string {
	if payload == nil {
		return ""
	}
	for _, key := range keys {
		value, ok := payload[key]
		if !ok {
			continue
		}
		switch typed := value.(type) {
		case float64:
			return time.Unix(int64(typed), 0).UTC().Format(time.RFC3339)
		case float32:
			return time.Unix(int64(typed), 0).UTC().Format(time.RFC3339)
		case int:
			return time.Unix(int64(typed), 0).UTC().Format(time.RFC3339)
		case int64:
			return time.Unix(typed, 0).UTC().Format(time.RFC3339)
		case json.Number:
			if parsed, err := typed.Int64(); err == nil {
				return time.Unix(parsed, 0).UTC().Format(time.RFC3339)
			}
		case string:
			text := strings.TrimSpace(typed)
			if parsed, err := strconv.ParseInt(text, 10, 64); err == nil {
				return time.Unix(parsed, 0).UTC().Format(time.RFC3339)
			}
			if text != "" {
				return text
			}
		}
	}
	return ""
}

func firstNumber(payload map[string]any, keys ...string) (float64, bool) {
	for _, key := range keys {
		value, ok := payload[key]
		if !ok {
			continue
		}
		switch typed := value.(type) {
		case float64:
			return typed, true
		case float32:
			return float64(typed), true
		case int:
			return float64(typed), true
		case int64:
			return float64(typed), true
		case json.Number:
			if parsed, err := typed.Float64(); err == nil {
				return parsed, true
			}
		case string:
			if parsed, err := strconv.ParseFloat(strings.TrimSpace(typed), 64); err == nil {
				return parsed, true
			}
		}
	}
	return 0, false
}

func (s *QuotaSource) httpClient() *http.Client {
	if s != nil && s.Client != nil {
		return s.Client
	}
	return http.DefaultClient
}

func (s *QuotaSource) usageEndpoint() string {
	if s != nil && strings.TrimSpace(s.UsageURL) != "" {
		return s.UsageURL
	}
	return usageURL
}

func (s *QuotaSource) readFile() func(string) ([]byte, error) {
	if s != nil && s.ReadFile != nil {
		return s.ReadFile
	}
	return os.ReadFile
}

func (s *QuotaSource) userHomeDir() func() (string, error) {
	if s != nil && s.UserHomeDir != nil {
		return s.UserHomeDir
	}
	return os.UserHomeDir
}

func (s *QuotaSource) now() func() time.Time {
	if s != nil && s.Now != nil {
		return s.Now
	}
	return time.Now
}
