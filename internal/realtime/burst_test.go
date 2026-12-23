package realtime

import (
	"encoding/json"
	"fmt"
	"runtime"
	"slices"
	"testing"
	"time"
)

func TestLocalClientBursts(t *testing.T) {
	h, srv, _ := newTestHub(t, nil)
	before := runtime.NumGoroutine()
	clients := make([]*client, 12)
	for i := range clients {
		clients[i] = mustDial(t, srv)
	}
	var times []time.Duration
	high := runtime.NumGoroutine()
	for round := range 20 {
		start := time.Now()
		pending := map[string]bool{}
		for i, c := range clients {
			for n := range 3 {
				id := fmt.Sprintf("%d-%d-%d", round, i, n)
				pending[id] = true
				c.action(id, "t:echo", echoPayload{Text: id})
			}
		}
		high = max(high, runtime.NumGoroutine())
		for _, c := range clients {
			for range 3 {
				f := c.read()
				var got echoPayload
				if !pending[f.ID] || !f.Success || json.Unmarshal(f.Data, &got) != nil || got.Text != f.ID {
					t.Fatalf("bad response %s %+v", f.ID, f.Error)
				}
				delete(pending, f.ID)
				times = append(times, time.Since(start))
			}
		}
		if len(pending) > 0 {
			t.Fatal(pending)
		}
	}
	for _, c := range clients {
		c.action("slow", "t:slow", nil)
		_ = c.conn.CloseNow()
	}
	deadline := time.Now().Add(3 * time.Second)
	for h.ClientCount() != 0 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	time.Sleep(100 * time.Millisecond)
	slices.Sort(times)
	t.Logf("ack=%d errors=0 p50=%v p95=%v goroutines=%d/%d/%d clients=%d", len(times), times[len(times)/2], times[len(times)*95/100], before, high, runtime.NumGoroutine(), h.ClientCount())
	if h.ClientCount() != 0 {
		t.Fatal("connections not drained")
	}
}
