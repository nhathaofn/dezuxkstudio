package binaries

import (
	d "app/internal/domain/binaries"
	"context"
	"log/slog"
	"sync/atomic"
	"testing"
)

type countingPaths struct {
	*memoryRepo
	one, all atomic.Int32
}

func (r *countingPaths) GetCustomPath(ctx context.Context, id d.BinaryID) (string, error) {
	r.one.Add(1)
	return r.memoryRepo.GetCustomPath(ctx, id)
}
func (r *countingPaths) GetAllCustomPaths(ctx context.Context) (map[d.BinaryID]string, error) {
	r.all.Add(1)
	return r.memoryRepo.GetAllCustomPaths(ctx)
}
func TestListPathSnapshot(t *testing.T) {
	r := &countingPaths{memoryRepo: newMemoryRepo()}
	s := New(r, t.TempDir(), slog.Default())
	t.Setenv("PATH", t.TempDir())
	infos, e := s.List(t.Context())
	if e != nil || len(infos) == 0 || r.one.Load() != 0 || r.all.Load() != 1 {
		t.Fatal(e, len(infos), r.one.Load(), r.all.Load())
	}
}
