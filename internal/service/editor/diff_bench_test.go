package editor

import (
	d "app/internal/domain/editor"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"
)

func BenchmarkDiffIDs(b *testing.B) {
	for _, n := range []int{1000, 10000, 50000} {
		b.Run(fmt.Sprint(n), func(b *testing.B) {
			a := historyFixture(n)
			z := d.CloneDocument(a)
			z.Tracks[0].Clips[n-1].Name = "changed"
			id := z.Tracks[0].Clips[n-1].ID
			b.ResetTimer()
			for range b.N {
				if !slices.Equal(diffChangedClipIDs(a, z), []string{id}) {
					b.Fatal("wrong delta")
				}
			}
		})
	}
}
func TestCacheBoundary(t *testing.T) {
	for _, n := range []int{maxCachedFileBytes - 1, maxCachedFileBytes, maxCachedFileBytes + 1} {
		a := historyFixture(1)
		a.Tracks[0].Clips[0].Name = "x"
		raw, _ := json.Marshal(a)
		a.Tracks[0].Clips[0].Name = strings.Repeat("x", n-len(raw)+1)
		raw, _ = json.Marshal(a)
		var c documentCache
		c.remember("p", raw, a, true)
		_, hit, _ := c.lookup("p", raw)
		if len(raw) != n || hit != (n <= maxCachedFileBytes) {
			t.Fatal(n, len(raw), hit)
		}
	}
}
func TestMissingCheckpoint(t *testing.T) {
	s := &Service{projectLocks: map[string]chan struct{}{}}
	defer s.Close()
	rec := d.ProjectRecord{ID: "missing", RootDir: t.TempDir()}
	if _, e := s.saveEdit(t.Context(), rec, historyFixture(1000)); e != nil {
		t.Fatal(e)
	}
}
