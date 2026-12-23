package sqlite

import (
	"app/internal/config"
	"context"
	"testing"
	"time"
)

func TestLedgerScale(t *testing.T) {
	db := open(t, t.TempDir())
	defer db.Close()
	r := NewStudioRepository(db)
	for _, n := range []int{1000, 100000} {
		_, err := db.sql.Exec(`WITH RECURSIVE c(x) AS (VALUES(1) UNION ALL SELECT x+1 FROM c WHERE x<?)
INSERT OR IGNORE INTO studio_cost_ledger(id,provider_id,capability,unit,estimated_usd,actual_usd,created_at) SELECT printf('%09d',x),'p'||(x%2),'v','s',0.5,x%2,x FROM c`, n)
		if err != nil {
			t.Fatal(err)
		}
		start := time.Now()
		s, e := r.SummarizeCosts(context.Background(), "", "")
		t.Log(n, "rows", time.Since(start), s)
		if e != nil || s.EntryCount != n || s.ByCapability["v"] != float64(n)*0.75 || s.EstimatedTotalUSD != float64(n)/2 || s.ActualTotalUSD != float64(n)/2 {
			t.Fatal(s, e)
		}
	}
}
func TestQueueFallbacks(t *testing.T) {
	for _, mode := range []config.Mode{config.ModeDesktop, config.ModeServer} {
		cfg := config.Default(mode).Studio
		r := StudioRepository{}
		if r.defaultPollLeaseMs() != cfg.QueuePollLeaseMin.Milliseconds() || r.defaultListLimit() != cfg.DefaultListLimit {
			t.Error(mode, r.defaultPollLeaseMs(), cfg.QueuePollLeaseMin)
		}
		r.cfg.QueuePollLeaseMin = 3 * time.Second
		if r.defaultPollLeaseMs() != 3000 {
			t.Error("override")
		}
	}
}
