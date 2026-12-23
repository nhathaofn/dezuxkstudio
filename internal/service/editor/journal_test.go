package editor

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"app/internal/apperr"
	domain "app/internal/domain/editor"
	"app/internal/fsutil"
)

func TestJournalRecoveryAfterProcessExit(t *testing.T) {
	root := t.TempDir()
	doc := historyFixture(5000)
	rec := domain.ProjectRecord{ID: "recovery", RootDir: root}
	if err := writeProjectJSON(root, doc); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(root, projectFileName)
	base, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	// Prevent a graceful checkpoint to reproduce an interrupted process.
	first := &Service{}
	first.checkpoints.closed = true
	var latest []byte
	for i := 0; i < 3; i++ {
		doc.Revision++
		doc.Tracks[0].Clips[i+500].Name = "edited"
		latest, err = first.saveEdit(context.Background(), rec, doc)
		if err != nil {
			t.Fatal(err)
		}
	}
	patch, err := readJournal(root)
	if err != nil || len(patch) == 0 || len(patch) >= len(latest)/2 {
		t.Fatalf("unexpected journal bytes=%d err=%v", len(patch), err)
	}
	t.Logf("journal %d bytes vs snapshot %d", len(patch), len(latest))
	disk, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(disk, base) {
		t.Fatal("checkpoint rewritten on each edit")
	}
	second := &Service{projectLocks: map[string]chan struct{}{}}
	got, err := second.readProjectJSON(context.Background(), root, rec)
	if err != nil || got.Revision != doc.Revision || got.Tracks[0].Clips[502].Name != "edited" {
		t.Fatalf("failed to recover edits: %v", err)
	}
	second.Close()
	saved, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(saved, latest) {
		t.Fatal("checkpoint did not preserve exact content")
	}
	if _, err = os.Stat(filepath.Join(root, journalName)); !os.IsNotExist(err) {
		t.Fatal("journal not cleaned up")
	}
	// Simulate a crash after the rename, before unlinking the journal.
	if err = fsutil.WriteFileAtomic(filepath.Join(root, journalName), patch, 0600); err != nil {
		t.Fatal(err)
	}
	if err = checkpoint(root); err != nil {
		t.Fatal(err)
	}
}

func TestJournalRejectsConflictsAndCorruption(t *testing.T) {
	base := []byte(`{"revision":1}`)
	next := []byte(`{"revision":2}`)
	raw, err := makeJournal(base, next)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = replayJournal([]byte(`{"revision":3}`), raw); !apperr.IsCode(err, apperr.CodeConflict) {
		t.Fatalf("unnoticed external change: %v", err)
	}
	var j editJournal
	if err = json.Unmarshal(raw, &j); err != nil {
		t.Fatal(err)
	}
	for _, part := range []journalPart{{Offset: -1, Size: 1}, {Size: 1024}, {Insert: base}} {
		j.Parts = []journalPart{part}
		broken, _ := json.Marshal(j)
		if _, err = replayJournal(base, broken); !apperr.IsCode(err, apperr.CodeIntegrity) {
			t.Fatalf("corruption accepted: %v", err)
		}
	}
	if _, err = replayJournal(base, raw[:len(raw)/2]); err == nil {
		t.Fatal("truncated journal accepted")
	}
}

func TestKilledWriterRecovery(t *testing.T) {
	root := os.Getenv("DZX_TEST_RECOVERY_DIR")
	if root != "" {
		doc := historyFixture(5000)
		if err := writeProjectJSON(root, doc); err != nil {
			t.Fatal(err)
		}
		doc.Revision++
		doc.Tracks[0].Clips[500].Name = "durable"
		s := &Service{projectLocks: map[string]chan struct{}{}}
		if _, err := s.saveEdit(context.Background(), domain.ProjectRecord{ID: "test", RootDir: root}, doc); err != nil {
			t.Fatal(err)
		}
		p, err := os.FindProcess(os.Getpid())
		if err != nil {
			t.Fatal(err)
		}
		if err = p.Kill(); err != nil {
			t.Fatal(err)
		}
		time.Sleep(time.Second)
		return
	}
	root = t.TempDir()
	cmd := exec.Command(os.Args[0], "-test.run=^TestKilledWriterRecovery$")
	cmd.Env = append(os.Environ(), "DZX_TEST_RECOVERY_DIR="+root)
	if out, err := cmd.CombinedOutput(); err == nil || len(out) > 0 {
		t.Fatalf("writer did not terminate cleanly at kill point: %v %s", err, out)
	}
	if patch, err := readJournal(root); err != nil || len(patch) == 0 {
		t.Fatal("missing pending journal", err)
	}
	s := &Service{projectLocks: map[string]chan struct{}{}}
	defer s.Close()
	got, err := s.readProjectJSON(context.Background(), root, domain.ProjectRecord{ID: "test", RootDir: root})
	if err != nil || got.Tracks[0].Clips[500].Name != "durable" {
		t.Fatal("lost acknowledged edit", err)
	}
}
