package realtime

import (
	"app/internal/contracts"
	"encoding/json"
	"fmt"
	"testing"
	"time"
)

func TestAdmissionBeforeGoroutine(t *testing.T) {
	h, _, _ := newTestHub(t, func(o *Options) {
		o.MaxConcurrentActions = 1
		o.ClientBufferSize = 64
		o.QueueTimeout = 2 * time.Second
	})
	c := newSession("local", h, nil)
	defer c.cancel()
	for i := range 32 {
		c.handleAction(contracts.ClientMessage{ID: fmt.Sprint(i), Action: "t:slow", Payload: json.RawMessage("{}")})
	}
	c.inflightMu.Lock()
	n := len(c.inflight)
	c.inflightMu.Unlock()
	if n > 16 {
		t.Fatalf("tracked %d jobs for one slot", n)
	}
}
