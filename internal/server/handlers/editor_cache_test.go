package handlers

import (
	"context"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"app/internal/apperr"
	"app/internal/config"
	"app/internal/engine"
	"app/internal/security"
	editorsvc "app/internal/service/editor"
	"app/internal/storage/sqlite"
)

type stubCacheResolver struct {
	file string
	mime string
	err  error
}

func (s *stubCacheResolver) ResolveCacheFile(ctx context.Context, _, _, _, _ string) (string, string, error) {
	if s.err != nil {
		return "", "", s.err
	}
	if err := engine.CheckFile(ctx, s.file, false); err != nil {
		return "", "", err
	}
	return s.file, s.mime, nil
}

func TestEditorCacheHandler(t *testing.T) {
	tmp := t.TempDir()
	waveFile := filepath.Join(tmp, "abc.peaks.json")
	if err := os.WriteFile(waveFile, []byte(`{"peaks":[0.1,0.9]}`), 0o644); err != nil {
		t.Fatal(err)
	}

	h := EditorCache(&stubCacheResolver{file: waveFile, mime: "application/json; charset=utf-8"}, nil)

	// Rejects ?token= query parameter.
	reqTok := httptest.NewRequest(http.MethodGet, "/api/editor/cache?project_id=p1&kind=waveforms&file=abc.peaks.json&token=secret", nil)
	recTok := httptest.NewRecorder()
	h(recTok, reqTok)
	if recTok.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 when ?token= passed, got %d", recTok.Code)
	}

	// Serves valid signed cache request with Content-Type and Cache-Control.
	reqOK := httptest.NewRequest(http.MethodGet, "/api/editor/cache?project_id=p1&kind=waveforms&file=abc.peaks.json&ticket=t1", nil)
	recOK := httptest.NewRecorder()
	h(recOK, reqOK)
	if recOK.Code != http.StatusOK {
		t.Fatalf("expected 200 OK, got %d: %s", recOK.Code, recOK.Body.String())
	}
	if recOK.Header().Get("Content-Type") != "application/json; charset=utf-8" {
		t.Fatalf("unexpected Content-Type: %q", recOK.Header().Get("Content-Type"))
	}
	if recOK.Header().Get("Content-Security-Policy") != "default-src 'none'; sandbox" {
		t.Fatalf("unexpected CSP header: %q", recOK.Header().Get("Content-Security-Policy"))
	}
	if recOK.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Fatalf("unexpected X-Content-Type-Options: %q", recOK.Header().Get("X-Content-Type-Options"))
	}

	// FileGuard rejection maps to 401 Unauthorized.
	guarded := EditorCache(&stubCacheResolver{file: waveFile, mime: "application/json"}, func(string, bool) error {
		return apperr.New(apperr.CodeUnauthorized, "denied")
	})
	recGuard := httptest.NewRecorder()
	guarded(recGuard, httptest.NewRequest(http.MethodGet, "/api/editor/cache?project_id=p1&kind=waveforms&file=abc.peaks.json&ticket=t1", nil))
	if recGuard.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 on FileGuard failure, got %d", recGuard.Code)
	}
}

func TestEditorCacheHandler_RealServiceRangeCSP405AndCrossProject(t *testing.T) {
	tmp := t.TempDir()
	db, err := sqlite.Open(context.Background(), sqlite.Options{
		Path:          filepath.Join(tmp, "cache_handler.db"),
		BackupDir:     filepath.Join(tmp, "backups"),
		BackupsToKeep: 1,
		BusyTimeout:   time.Second,
		Logger:        slog.New(slog.DiscardHandler),
	})
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	editorDir := filepath.Join(tmp, "workspace", "editor")
	if err := os.MkdirAll(editorDir, 0o755); err != nil {
		t.Fatal(err)
	}
	signer := security.NewTicketSigner([]byte("01234567890123456789012345678901"))
	svc, err := editorsvc.New(editorsvc.Options{
		Repo:         sqlite.NewEditorRepository(db),
		WorkspaceDir: filepath.Join(tmp, "workspace"),
		EditorDir:    editorDir,
		StudioConfig: config.ResolveStudioConfig(config.StudioConfig{}),
		Signer:       signer,
		Logger:       slog.New(slog.DiscardHandler),
	})
	if err != nil {
		t.Fatal(err)
	}
	defer svc.Close()

	projA, err := svc.CreateProject(context.Background(), editorsvc.CreateProjectParams{Title: "Proj A"})
	if err != nil {
		t.Fatal(err)
	}
	projB, err := svc.CreateProject(context.Background(), editorsvc.CreateProjectParams{Title: "Proj B"})
	if err != nil {
		t.Fatal(err)
	}

	wavePayload := `{"peaks":[0.1,0.2,0.3,0.4,0.5]}`
	waveA := filepath.Join(projA.Record.RootDir, "cache", string(editorsvc.CacheWaveforms), "w1.peaks.json")
	waveB := filepath.Join(projB.Record.RootDir, "cache", string(editorsvc.CacheWaveforms), "w1.peaks.json")
	_ = os.MkdirAll(filepath.Dir(waveA), 0o755)
	_ = os.MkdirAll(filepath.Dir(waveB), 0o755)
	if err := os.WriteFile(waveA, []byte(wavePayload), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(waveB, []byte(`{"peaks":[0.9]}`), 0o644); err != nil {
		t.Fatal(err)
	}

	signedURL, err := svc.SignProjectCacheURL(context.Background(), projA.Record.ID, editorsvc.CacheWaveforms, "w1.peaks.json")
	if err != nil {
		t.Fatalf("SignProjectCacheURL: %v", err)
	}
	var guardReject bool
	h := EditorCache(svc, func(path string, write bool) error {
		if guardReject {
			return apperr.New(apperr.CodeUnauthorized, "blocked by handler guard")
		}
		return nil
	})

	// 1. 405 Method Not Allowed on POST.
	rec405 := httptest.NewRecorder()
	h(rec405, httptest.NewRequest(http.MethodPost, signedURL, nil))
	if rec405.Code != http.StatusMethodNotAllowed {
		t.Fatalf("expected 405 Method Not Allowed, got %d", rec405.Code)
	}

	// 2. 200 OK with CSP sandbox & full content.
	rec200 := httptest.NewRecorder()
	h(rec200, httptest.NewRequest(http.MethodGet, signedURL, nil))
	if rec200.Code != http.StatusOK {
		t.Fatalf("expected 200 OK via real editorsvc, got %d: %s", rec200.Code, rec200.Body.String())
	}
	if rec200.Header().Get("Content-Security-Policy") != "default-src 'none'; sandbox" {
		t.Fatalf("unexpected CSP header: %q", rec200.Header().Get("Content-Security-Policy"))
	}
	if rec200.Body.String() != wavePayload {
		t.Fatalf("unexpected body %q", rec200.Body.String())
	}

	// 3. 206 Partial Content Range request.
	reqRange := httptest.NewRequest(http.MethodGet, signedURL, nil)
	reqRange.Header.Set("Range", "bytes=0-8")
	recRange := httptest.NewRecorder()
	h(recRange, reqRange)
	if recRange.Code != http.StatusPartialContent || recRange.Body.String() != wavePayload[:9] {
		t.Fatalf("expected 206 Partial Content with 9 bytes, got code=%d body=%q", recRange.Code, recRange.Body.String())
	}
	if !strings.HasPrefix(recRange.Header().Get("Content-Range"), "bytes 0-8/") {
		t.Fatalf("unexpected Content-Range: %q", recRange.Header().Get("Content-Range"))
	}

	// 4. Cross-project ticket replay against Proj B rejected with 401.
	crossURL := strings.Replace(signedURL, "project_id="+projA.Record.ID, "project_id="+projB.Record.ID, 1)
	recCross := httptest.NewRecorder()
	h(recCross, httptest.NewRequest(http.MethodGet, crossURL, nil))
	if recCross.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 on cross-project ticket replay, got %d", recCross.Code)
	}

	// 5. Real ResolveCacheFile FileGuard failure maps to 401.
	guardReject = true
	recGuard := httptest.NewRecorder()
	h(recGuard, httptest.NewRequest(http.MethodGet, signedURL, nil))
	if recGuard.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 when FileGuard rejects real cache file, got %d", recGuard.Code)
	}
}
