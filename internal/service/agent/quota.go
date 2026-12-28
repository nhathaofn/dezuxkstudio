package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"time"

	domainagent "app/internal/domain/agent"
	"app/internal/proc"
)

const (
	quotaCacheTTL    = 30 * time.Second
	quotaExecTimeout = 10 * time.Second
)

type cachedQuota struct {
	quota     domainagent.ProviderQuota
	fetchedAt time.Time
}

type agyUsageJSON struct {
	Status  string `json:"status"`
	Command struct {
		Name string `json:"name"`
		Data struct {
			Groups []struct {
				Name    string `json:"name"`
				Buckets []struct {
					ID                string  `json:"id"`
					Name              string  `json:"name"`
					Window            string  `json:"window"`
					RemainingFraction float64 `json:"remaining_fraction"`
					ResetTime         string  `json:"reset_time"`
				} `json:"buckets"`
			} `json:"groups"`
		} `json:"data"`
	} `json:"command"`
}

// GetQuota returns subscription quota windows for a provider, caching briefly so reopening
// the model picker is instant and does not hammer the vendor CLI.
func (s *Service) GetQuota(ctx context.Context, id domainagent.ProviderID, refresh bool) (domainagent.ProviderQuota, error) {
	spec, ok := domainagent.Registry[id]
	if !ok {
		return domainagent.ProviderQuota{}, fmt.Errorf("unknown agent provider %q", id)
	}

	if !refresh {
		s.quotaMu.Lock()
		cached, exists := s.quotaCache[id]
		s.quotaMu.Unlock()
		if exists && time.Since(cached.fetchedAt) < quotaCacheTTL {
			return cached.quota, nil
		}
	}

	unavailable := domainagent.ProviderQuota{
		ProviderID: id,
		Available:  false,
		Buckets:    []domainagent.QuotaBucket{},
	}

	if id != domainagent.ProviderAntigravity {
		return unavailable, nil
	}

	// API-key mode does not have subscription quota windows.
	s.mu.Lock()
	mode := s.authModes[id]
	s.mu.Unlock()
	if mode == domainagent.AuthModeAPIKey || s.serverMode {
		return unavailable, nil
	}

	execPath, _, _, err := s.resolveExecutable(ctx, spec)
	if err != nil || execPath == "" {
		return unavailable, nil
	}

	var q domainagent.ProviderQuota
	if s.fetchAgyQuota != nil {
		q, err = s.fetchAgyQuota(ctx, execPath)
	} else {
		q, err = runAgyUsageJSON(ctx, execPath)
	}
	if err != nil {
		s.log.DebugContext(ctx, "agent: quota fetch failed", "provider", id, "error", err)
		return unavailable, nil
	}
	q.ProviderID = id
	if q.UpdatedAt == "" {
		q.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
	}

	s.quotaMu.Lock()
	s.quotaCache[id] = cachedQuota{quota: q, fetchedAt: time.Now()}
	s.quotaMu.Unlock()
	return q, nil
}

func runAgyUsageJSON(ctx context.Context, executable string) (domainagent.ProviderQuota, error) {
	runCtx, cancel := context.WithTimeout(ctx, quotaExecTimeout)
	defer cancel()

	cmd := proc.Command(runCtx, executable, "usage", "--json")
	out, err := cmd.Output()
	if err != nil {
		return domainagent.ProviderQuota{}, err
	}
	return parseAgyUsageJSON(out)
}

func parseAgyUsageJSON(raw []byte) (domainagent.ProviderQuota, error) {
	var parsed agyUsageJSON
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return domainagent.ProviderQuota{}, fmt.Errorf("parse agy usage json: %w", err)
	}
	groups := parsed.Command.Data.Groups
	if len(groups) == 0 {
		return domainagent.ProviderQuota{
			ProviderID: domainagent.ProviderAntigravity,
			Available:  false,
			Buckets:    []domainagent.QuotaBucket{},
		}, nil
	}

	// Prefer the Gemini Models group (matching the model families displayed in the picker).
	chosen := groups[0]
	for _, g := range groups {
		if strings.Contains(strings.ToLower(g.Name), "gemini") {
			chosen = g
			break
		}
	}

	buckets := make([]domainagent.QuotaBucket, 0, len(chosen.Buckets))
	for _, b := range chosen.Buckets {
		frac := b.RemainingFraction
		if frac < 0 {
			frac = 0
		} else if frac > 1 {
			frac = 1
		}
		buckets = append(buckets, domainagent.QuotaBucket{
			ID:                b.ID,
			Label:             b.Name,
			Window:            strings.ToLower(strings.TrimSpace(b.Window)),
			RemainingFraction: frac,
			ResetTime:         strings.TrimSpace(b.ResetTime),
		})
	}

	// Put shorter window first (5h before weekly) so the left/top bar is always the immediate cap.
	sort.SliceStable(buckets, func(i, j int) bool {
		return quotaWindowRank(buckets[i].Window) < quotaWindowRank(buckets[j].Window)
	})

	return domainagent.ProviderQuota{
		ProviderID: domainagent.ProviderAntigravity,
		Available:  len(buckets) > 0,
		Buckets:    buckets,
		UpdatedAt:  time.Now().UTC().Format(time.RFC3339),
	}, nil
}

func quotaWindowRank(w string) int {
	switch w {
	case "5h", "hour", "session":
		return 0
	case "daily", "day", "24h":
		return 1
	case "weekly", "week", "7d":
		return 2
	default:
		return 3
	}
}
