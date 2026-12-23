package agent

import (
	d "app/internal/domain/agent"
	"context"
	"sync/atomic"
	"testing"
)

type countingPaths struct {
	*fakeRepo
	one, all atomic.Int32
}

func (r *countingPaths) GetCustomPath(ctx context.Context, id d.ProviderID) (string, error) {
	r.one.Add(1)
	return r.fakeRepo.GetCustomPath(ctx, id)
}
func (r *countingPaths) GetAllCustomPaths(ctx context.Context) (map[d.ProviderID]string, error) {
	r.all.Add(1)
	return r.fakeRepo.GetAllCustomPaths(ctx)
}
func TestListPathSnapshot(t *testing.T) {
	env := newRestoreEnv(t, d.ProviderClaude)
	s := env.svc
	r := &countingPaths{fakeRepo: env.repo}
	s.repo = r
	dir := t.TempDir()
	for _, id := range d.AllProviderIDs() {
		if e := r.SetCustomPath(t.Context(), id, writeFakeCLI(t, dir, string(id))); e != nil {
			t.Fatal(e)
		}
	}
	infos, e := s.List(t.Context())
	if e != nil || len(infos) == 0 || r.one.Load() != 0 || r.all.Load() != 1 {
		t.Fatal(e, len(infos), r.one.Load(), r.all.Load())
	}
}
