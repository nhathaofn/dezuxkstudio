package agent

import (
	"context"
	"log/slog"
	"os"
	"path/filepath"
	"testing"

	domainagent "app/internal/domain/agent"
)

func TestParseAgyUsageJSON_SelectsGeminiAndOrders5hBeforeWeekly(t *testing.T) {
	raw := []byte(`{
		"status": "SUCCESS",
		"command": {
			"name": "usage",
			"data": {
				"groups": [
					{
						"name": "Gemini Models",
						"buckets": [
							{
								"id": "gemini-weekly",
								"name": "Weekly Limit Remaining",
								"window": "weekly",
								"remaining_fraction": 0.905,
								"reset_time": "2026-12-30T09:59:10Z"
							},
							{
								"id": "gemini-5h",
								"name": "Five Hour Limit Remaining",
								"window": "5h",
								"remaining_fraction": 0.701,
								"reset_time": "2026-12-28T06:06:29Z"
							}
						]
					},
					{
						"name": "Claude and GPT models",
						"buckets": [
							{
								"id": "3p-weekly",
								"name": "Weekly Limit Remaining",
								"window": "weekly",
								"remaining_fraction": 1
							}
						]
					}
				]
			}
		}
	}`)

	q, err := parseAgyUsageJSON(raw)
	if err != nil {
		t.Fatalf("parseAgyUsageJSON failed: %v", err)
	}
	if !q.Available || len(q.Buckets) != 2 {
		t.Fatalf("expected 2 available buckets, got %+v", q)
	}
	if q.Buckets[0].ID != "gemini-5h" || q.Buckets[0].Window != "5h" {
		t.Fatalf("expected 5h bucket first, got %+v", q.Buckets[0])
	}
	if q.Buckets[1].ID != "gemini-weekly" || q.Buckets[1].Window != "weekly" {
		t.Fatalf("expected weekly bucket second, got %+v", q.Buckets[1])
	}
}

func TestGetQuota_CachesAndSkipsAPIKeyMode(t *testing.T) {
	base := t.TempDir()
	fakeExe := filepath.Join(base, "agy.exe")
	if err := os.WriteFile(fakeExe, []byte("x"), 0o755); err != nil {
		t.Fatalf("write fake exe: %v", err)
	}
	repo := &fakeRepo{paths: map[domainagent.ProviderID]string{}}
	_ = repo.SetCustomPath(context.Background(), domainagent.ProviderAntigravity, fakeExe)

	calls := 0
	svc, err := New(Options{
		Repo:              repo,
		DataDir:           filepath.Join(base, "data"),
		WorkspaceDir:      filepath.Join(base, "ws"),
		MediaDir:          filepath.Join(base, "media"),
		ProfilesDir:       filepath.Join(base, "profiles"),
		CustomizationsDir: filepath.Join(base, "customizations"),
		Logger:            slog.New(slog.DiscardHandler),
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	defer func() { _ = svc.Close() }()
	svc.fetchAgyQuota = func(_ context.Context, _ string) (domainagent.ProviderQuota, error) {
		calls++
		return domainagent.ProviderQuota{
			Available: true,
			Buckets: []domainagent.QuotaBucket{
				{ID: "gemini-5h", Window: "5h", RemainingFraction: 0.7},
				{ID: "gemini-weekly", Window: "weekly", RemainingFraction: 0.91},
			},
		}, nil
	}

	q1, err := svc.GetQuota(context.Background(), domainagent.ProviderAntigravity, false)
	if err != nil || !q1.Available || calls != 1 {
		t.Fatalf("first fetch unexpected: err=%v calls=%d q=%+v", err, calls, q1)
	}
	// Cached read does not re-invoke fetcher.
	q2, err := svc.GetQuota(context.Background(), domainagent.ProviderAntigravity, false)
	if err != nil || !q2.Available || calls != 1 {
		t.Fatalf("expected cache hit: err=%v calls=%d", err, calls)
	}
	// Explicit refresh bypasses cache.
	if _, err := svc.GetQuota(context.Background(), domainagent.ProviderAntigravity, true); err != nil || calls != 2 {
		t.Fatalf("expected refresh to invoke fetcher: err=%v calls=%d", err, calls)
	}
	// Non-antigravity returns unavailable cleanly.
	qc, err := svc.GetQuota(context.Background(), domainagent.ProviderCodex, false)
	if err != nil || qc.Available {
		t.Fatalf("expected codex unavailable, got err=%v q=%+v", err, qc)
	}
	// API key mode returns unavailable cleanly.
	svc.mu.Lock()
	svc.authModes[domainagent.ProviderAntigravity] = domainagent.AuthModeAPIKey
	svc.mu.Unlock()
	qa, err := svc.GetQuota(context.Background(), domainagent.ProviderAntigravity, true)
	if err != nil || qa.Available || calls != 2 {
		t.Fatalf("expected API key mode unavailable without fetching, got err=%v calls=%d q=%+v", err, calls, qa)
	}
}
