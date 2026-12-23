package server

import "testing"

func TestLimiterCapacity(t *testing.T) {
	l := newIPRateLimiter(0.01, 1)
	l.maxEntries = 2
	l.allow("a")
	l.allow("b")
	l.allow("c")
	if l.allow("a") || len(l.buckets) > 2 {
		t.Error("lost rate limit")
	}
}
