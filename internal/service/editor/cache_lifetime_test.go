package editor

import (
	"context"
	"fmt"
	"testing"
)

func TestCacheLifetime(t *testing.T) {
	s := &Service{projectLocks: map[string]chan struct{}{}}
	ctx := context.Background()
	p := mediaCachePool{ctx: ctx, queue: make(chan cacheJob, 32), svc: s}
	for i := range 10 {
		id := fmt.Sprint(i)
		u, e := s.lockProject(ctx, id)
		if e != nil {
			t.Fatal(e)
		}
		wait, cancel := context.WithCancel(ctx)
		go cancel()
		if _, e = s.lockProject(wait, id); e == nil {
			t.Fatal("lock acquired")
		}
		u()
		for range 2 {
			p.Enqueue(cacheJob{ProjectID: id})
		}
	}
	if len(p.queue) != 10 || len(s.projectLocks) != 0 {
		t.Errorf("queued=%d locks=%d", len(p.queue), len(s.projectLocks))
	}
}
func TestCacheEscape(t *testing.T) {
	for input, want := range map[string]string{"a b+c": "a%20b%2Bc", "a/b": "a%2Fb", "~": "~", "đ": "%C4%91"} {
		if got := urlQueryEscape(input); got != want {
			t.Error(input, got, want)
		}
	}
}
