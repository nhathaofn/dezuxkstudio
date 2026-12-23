package editor

import (
	domain "app/internal/domain/editor"
	"app/pkg/watermark"
	"context"
	"os"
	"strconv"
	"testing"
	"time"
)

func TestPerformanceProject(t *testing.T) {
	n, err := strconv.Atoi(os.Getenv("DZX_PERF_N"))
	if err != nil || n < 1 || n > 50000 {
		t.Skip("performance suite only")
	}
	dir := t.TempDir()
	doc := historyFixture(n)
	s := &Service{projectLocks: map[string]chan struct{}{}}
	rec := domain.ProjectRecord{ID: "perf", RootDir: dir}
	if err := writeProjectJSON(dir, doc); err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	for i := 0; i < 3; i++ {
		doc.Revision++
		doc.Tracks[0].Clips[n-1].Name = strconv.Itoa(i)
		start := time.Now()
		if _, err := s.saveEdit(context.Background(), rec, doc); err != nil {
			t.Fatal(err)
		}
		t.Logf("METRIC save_ms %f", time.Since(start).Seconds()*1000)
		s.documents.clear("")
		start = time.Now()
		got, err := s.readProjectJSON(context.Background(), dir, rec)
		if err != nil || len(got.Tracks[0].Clips) != n || got.Tracks[0].Clips[n-1].Name != strconv.Itoa(i) {
			t.Fatal("roundtrip", err)
		}
		t.Logf("METRIC open_ms %f", time.Since(start).Seconds()*1000)
	}
}

func TestPerformanceWatermark(t *testing.T) {
	path := os.Getenv("DZX_PERF_IMAGE")
	if path == "" {
		t.Skip("performance suite only")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 5; i++ {
		start := time.Now()
		if _, _, _, err := watermark.Detect(data); err != nil {
			t.Fatal(err)
		}
		t.Logf("METRIC detect_ms %f", time.Since(start).Seconds()*1000)
	}
}
