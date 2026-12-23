package editor

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"app/internal/apperr"
	"app/internal/config"
	"app/internal/contracts"
	domainbinaries "app/internal/domain/binaries"
	domaineditor "app/internal/domain/editor"
	"app/internal/engine"
	"app/internal/security"
	"app/internal/service/media"
	"app/internal/storage/sqlite"
)

func TestProjectJSONCompactAndLegacy(t *testing.T) {
	dir := t.TempDir()
	doc := domaineditor.NewEmptyDocument(1920, 1080, 30)
	legacy, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, projectFileName)
	if err := os.WriteFile(path, legacy, 0o600); err != nil {
		t.Fatal(err)
	}
	svc := newTestEditorService(t, t.TempDir(), nil, nil, nil)
	defer svc.Close()
	load := func() domaineditor.ProjectDocument {
		got, err := svc.readProjectJSON(context.Background(), dir, domaineditor.ProjectRecord{})
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	before := load()
	if err := writeProjectJSON(dir, before); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(path)
	if err != nil || len(raw) >= len(legacy) {
		t.Fatalf("compact size %d vs legacy %d: %v", len(raw), len(legacy), err)
	}
	if !reflect.DeepEqual(before, load()) {
		t.Fatal("compact save changed project data")
	}
}

func BenchmarkProjectEncoding(b *testing.B) {
	doc := historyFixture(5000)
	for _, pretty := range []bool{true, false} {
		b.Run(fmt.Sprintf("indent=%t", pretty), func(b *testing.B) {
			b.ReportAllocs()
			var data []byte
			var err error
			for b.Loop() {
				if pretty {
					data, err = json.MarshalIndent(doc, "", "  ")
				} else {
					data, err = json.Marshal(doc)
				}
				if err != nil {
					b.Fatal(err)
				}
			}
			b.ReportMetric(float64(len(data)), "bytes/file")
		})
	}
}

type stubStudioSource struct {
	detail contracts.StudioEpisodeDetailResult
	err    error
}

func (s *stubStudioSource) GetEpisode(context.Context, string) (contracts.StudioEpisodeDetailResult, error) {
	if s.err != nil {
		return contracts.StudioEpisodeDetailResult{}, s.err
	}
	return s.detail, nil
}

type stubWorkflowRunner struct {
	lastType string
	out      contracts.EditorExportOutput
}

func (w *stubWorkflowRunner) RunNode(_ context.Context, nodeType string, _ json.RawMessage) (any, error) {
	w.lastType = nodeType
	return w.out, nil
}

type stubMediaLibrary struct {
	assets map[string]contracts.MediaAssetItem
	seq    int
}

func (m *stubMediaLibrary) RegisterAsset(_ context.Context, params media.RegisterAssetParams) (*contracts.MediaAssetItem, error) {
	if m.assets == nil {
		m.assets = map[string]contracts.MediaAssetItem{}
	}
	m.seq++
	id := params.Kind + "-asset-" + string(rune('0'+m.seq))
	item := contracts.MediaAssetItem{
		ID:       id,
		Kind:     params.Kind,
		FilePath: params.FilePath,
	}
	m.assets[id] = item
	return &item, nil
}

func (m *stubMediaLibrary) GetAsset(_ context.Context, id string) (*contracts.MediaAssetItem, error) {
	if item, ok := m.assets[id]; ok {
		return &item, nil
	}
	return nil, apperr.NotFound("asset not found")
}

type recordingEmitter struct {
	updated []ProjectUpdatedNotice
	cache   []MediaCacheReadyNotice
}

func (e *recordingEmitter) EmitProjectUpdated(n ProjectUpdatedNotice) {
	e.updated = append(e.updated, n)
}

func (e *recordingEmitter) EmitMediaCacheReady(n MediaCacheReadyNotice) {
	e.cache = append(e.cache, n)
}

func newTestEditorService(
	t *testing.T,
	tmpDir string,
	signer *security.TicketSigner,
	studio StudioEpisodeSource,
	emitter EventEmitter,
) *Service {
	t.Helper()
	db, err := sqlite.Open(context.Background(), sqlite.Options{
		Path:          filepath.Join(tmpDir, "test.db"),
		BackupDir:     filepath.Join(tmpDir, "backups"),
		BackupsToKeep: 1,
		BusyTimeout:   time.Second,
		Logger:        slog.New(slog.DiscardHandler),
	})
	if err != nil {
		t.Fatalf("sqlite.Open: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })

	editorDir := filepath.Join(tmpDir, "workspace", "editor")
	if err := os.MkdirAll(editorDir, 0o755); err != nil {
		t.Fatal(err)
	}
	svc, err := New(Options{
		Repo:         sqlite.NewEditorRepository(db),
		EditorDir:    editorDir,
		StudioConfig: config.ResolveStudioConfig(config.StudioConfig{}),
		Studio:       studio,
		Workflow: &stubWorkflowRunner{out: contracts.EditorExportOutput{
			OutputPath:  filepath.Join(editorDir, "exports", "out.mp4"),
			DurationMs:  5000,
			DurationSec: 5,
			Width:       1920,
			Height:      1080,
			FPS:         30,
			EncoderUsed: "libx264",
		}},
		Media:   &stubMediaLibrary{},
		Signer:  signer,
		Emitter: emitter,
		Logger:  slog.New(slog.DiscardHandler),
	})
	if err != nil {
		t.Fatalf("editor.New: %v", err)
	}
	return svc
}

func TestService_ProjectLifecycle_ApplyOps_CAS_And_UnifiedUndo(t *testing.T) {
	tmp := t.TempDir()
	emitter := &recordingEmitter{}
	svc := newTestEditorService(t, tmp, nil, nil, emitter)
	defer svc.Close()
	ctx := context.Background()

	created, err := svc.CreateProject(ctx, CreateProjectParams{Title: "My Edit", Width: 1280, Height: 720, FPS: 24})
	if err != nil {
		t.Fatalf("CreateProject: %v", err)
	}
	if created.Document.Revision != 1 || created.Record.Slug != "my-edit" {
		t.Fatalf("unexpected created project: %+v", created.Record)
	}

	// Agent adds a solid clip cleanly.
	afterAdd, err := svc.ApplyOperations(ctx, ApplyOpsParams{
		ProjectID:        created.Record.ID,
		ExpectedRevision: 1,
		Origin:           domaineditor.OriginAgent,
		Label:            "Add intro solid",
		Ops: []domaineditor.EditOp{{
			Op:      domaineditor.OpAddClip,
			TrackID: "v1",
			Clip: &domaineditor.Clip{
				ID: "c1", Kind: domaineditor.ClipSolid, Name: "Intro", StartMs: 0, DurationMs: 3000, SolidColor: "#112233",
			},
		}},
	})
	if err != nil {
		t.Fatalf("ApplyOperations: %v", err)
	}
	if afterAdd.Document.Revision != 2 || !afterAdd.CanUndo || afterAdd.UndoLabel != "Add intro solid" {
		t.Fatalf("unexpected post-add snapshot: rev=%d canUndo=%v label=%q", afterAdd.Document.Revision, afterAdd.CanUndo, afterAdd.UndoLabel)
	}
	if len(emitter.updated) != 1 || emitter.updated[0].Origin != domaineditor.OriginAgent || len(emitter.updated[0].AffectedClipIDs) != 1 {
		t.Fatalf("unexpected emitted update notice: %+v", emitter.updated)
	}

	// A client can modify its returned snapshot without changing redo history.
	afterAdd.Document.Tracks[0].Clips[0].Name = "mutated by client"

	// CAS conflict must reject stale revision.
	if _, err := svc.ApplyOperations(ctx, ApplyOpsParams{
		ProjectID:        created.Record.ID,
		ExpectedRevision: 1,
		Origin:           domaineditor.OriginUser,
		Ops: []domaineditor.EditOp{{
			Op: domaineditor.OpAddTrack, TrackKind: domaineditor.TrackVideo,
		}},
	}); !apperr.IsCode(err, apperr.CodeConflict) {
		t.Fatalf("expected revision conflict error, got %v", err)
	}

	// User undoes the AI Agent's edit cleanly!
	afterUndo, err := svc.Undo(ctx, created.Record.ID, domaineditor.OriginUser)
	if err != nil {
		t.Fatalf("Undo: %v", err)
	}
	if len(afterUndo.Document.Tracks[0].Clips) != 0 || afterUndo.CanUndo || !afterUndo.CanRedo {
		t.Fatalf("expected empty clips and CanRedo=true after undo, got %+v", afterUndo.Document.Tracks[0].Clips)
	}

	// Redo brings it back.
	afterRedo, err := svc.Redo(ctx, created.Record.ID, domaineditor.OriginUser)
	if err != nil {
		t.Fatalf("Redo: %v", err)
	}
	if len(afterRedo.Document.Tracks[0].Clips) != 1 || afterRedo.Document.Tracks[0].Clips[0].Name != "Intro" {
		t.Fatalf("expected clip restored after redo")
	}

	// Export updates last_export metadata.
	expOut, err := svc.ExportProject(ctx, ExportProjectParams{ProjectID: created.Record.ID})
	if err != nil {
		t.Fatalf("ExportProject: %v", err)
	}
	if expOut.EncoderUsed != "libx264" {
		t.Fatalf("unexpected export output: %+v", expOut)
	}
	reloaded, err := svc.GetProject(ctx, created.Record.ID)
	if err != nil {
		t.Fatal(err)
	}
	if reloaded.Record.LastExportPath == "" || reloaded.Record.LastExportAssetID == "" {
		t.Fatalf("expected LastExportPath & LastExportAssetID persisted, got %+v", reloaded.Record)
	}

	// Delete removes disk folder & SQLite row.
	if err := svc.DeleteProject(ctx, created.Record.ID); err != nil {
		t.Fatalf("DeleteProject: %v", err)
	}
	if _, err := os.Stat(created.Record.RootDir); !os.IsNotExist(err) {
		t.Fatalf("expected project directory removed")
	}
}

func TestService_ImportMedia_FolderOneLevelAndFileGuard(t *testing.T) {
	tmp := t.TempDir()
	svc := newTestEditorService(t, tmp, nil, nil, nil)
	defer svc.Close()

	snap, err := svc.CreateProject(context.Background(), CreateProjectParams{Title: "Import Test"})
	if err != nil {
		t.Fatal(err)
	}

	importDir := filepath.Join(tmp, "raw_clips")
	nestedDir := filepath.Join(importDir, "nested")
	if err := os.MkdirAll(nestedDir, 0o755); err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(filepath.Join(importDir, "shot1.mp4"), []byte("fake"), 0o644)
	_ = os.WriteFile(filepath.Join(importDir, "voice.wav"), []byte("fake"), 0o644)
	_ = os.WriteFile(filepath.Join(importDir, "notes.txt"), []byte("ignore"), 0o644)
	_ = os.WriteFile(filepath.Join(nestedDir, "deep.mp4"), []byte("ignore nested"), 0o644)

	// Guard denies unauthorized access.
	guardedCtx := engine.WithFileGuard(context.Background(), func(path string, _ bool) error {
		return apperr.New(apperr.CodeUnauthorized, "blocked by file guard")
	})
	if _, _, err := svc.ImportMedia(guardedCtx, ImportMediaParams{
		ProjectID: snap.Record.ID,
		Folder:    importDir,
	}); !apperr.IsCode(err, apperr.CodeUnauthorized) {
		t.Fatalf("expected FileGuard rejection, got %v", err)
	}

	// Normal 1-level scan imports only shot1.mp4 and voice.wav.
	afterImport, added, err := svc.ImportMedia(context.Background(), ImportMediaParams{
		ProjectID: snap.Record.ID,
		Folder:    importDir,
	})
	if err != nil {
		t.Fatalf("ImportMedia folder: %v", err)
	}
	if len(added) != 2 || len(afterImport.Document.MediaBin) != 2 {
		t.Fatalf("expected 2 media items imported from 1-level scan, got added=%d bin=%d", len(added), len(afterImport.Document.MediaBin))
	}
}

func TestService_OpenFromStudioEpisode_AndLegacyImport(t *testing.T) {
	tmp := t.TempDir()
	projDir := filepath.Join(tmp, "studio", "pilot")
	epDir := filepath.Join(projDir, "episodes", "ep01")
	if err := os.MkdirAll(epDir, 0o755); err != nil {
		t.Fatal(err)
	}

	// Case 1: Legacy timeline.json present on disk -> 1-way migration runs automatically.
	legacyJSON := `{
		"version": 1,
		"fps": 24,
		"width": 1280,
		"height": 720,
		"tracks": [
			{"id": "v1", "kind": "video", "name": "Video", "clips": [
				{"id": "c1", "kind": "solid", "start_ms": 0, "duration_ms": 2000}
			]}
		]
	}`
	if err := os.WriteFile(filepath.Join(epDir, "timeline.json"), []byte(legacyJSON), 0o644); err != nil {
		t.Fatal(err)
	}

	studioStub := &stubStudioSource{
		detail: contracts.StudioEpisodeDetailResult{
			Project: contracts.StudioProject{ID: "sp1", Title: "Pilot", AspectRatio: "16:9", RootDir: projDir},
			Episode: contracts.StudioEpisode{ID: "ep1", ProjectID: "sp1", Code: "ep01", Title: "Episode 1"},
		},
	}
	svc := newTestEditorService(t, tmp, nil, studioStub, nil)
	defer svc.Close()

	snap1, err := svc.OpenFromStudioEpisode(context.Background(), "ep1")
	if err != nil {
		t.Fatalf("OpenFromStudioEpisode (legacy): %v", err)
	}
	if snap1.Document.Width != 1280 || snap1.Document.FPS != 24 {
		t.Fatalf("expected legacy dims preserved, got %dx%d fps=%.1f", snap1.Document.Width, snap1.Document.Height, snap1.Document.FPS)
	}

	// Calling again reuses the same linked project instead of duplicating!
	snapReuse, err := svc.OpenFromStudioEpisode(context.Background(), "ep1")
	if err != nil {
		t.Fatal(err)
	}
	if snapReuse.Record.ID != snap1.Record.ID {
		t.Fatalf("expected reuse of linked editor project %q, got %q", snap1.Record.ID, snapReuse.Record.ID)
	}

	// Case 2: Fresh episode with shots + audio + narration builds v2 linked tracks.
	epDir2 := filepath.Join(projDir, "episodes", "ep02")
	_ = os.MkdirAll(epDir2, 0o755)
	vidFile := filepath.Join(epDir2, "s1.mp4")
	audFile := filepath.Join(epDir2, "s1.wav")
	_ = os.WriteFile(vidFile, []byte("vid"), 0o644)
	_ = os.WriteFile(audFile, []byte("aud"), 0o644)

	studioStub.detail = contracts.StudioEpisodeDetailResult{
		Project: contracts.StudioProject{ID: "sp1", Title: "Pilot", AspectRatio: "9:16", RootDir: projDir},
		Episode: contracts.StudioEpisode{ID: "ep2", ProjectID: "sp1", Code: "ep02", Title: "Vertical Ep"},
		Shots: []contracts.StudioShot{
			{ID: "sh1", Seq: 1, Title: "Opening", DurationSec: 4, VideoPath: vidFile, AudioPath: audFile, NarrationText: "Welcome!"},
		},
	}
	snap2, err := svc.OpenFromStudioEpisode(context.Background(), "ep2")
	if err != nil {
		t.Fatalf("OpenFromStudioEpisode (fresh): %v", err)
	}
	if snap2.Document.Width != 1080 || snap2.Document.Height != 1920 {
		t.Fatalf("expected 9:16 vertical 1080x1920, got %dx%d", snap2.Document.Width, snap2.Document.Height)
	}
	if len(snap2.Document.Tracks) != 3 {
		t.Fatalf("expected V1 + Overlay/Text V2 + Dialogue A1 tracks, got %d", len(snap2.Document.Tracks))
	}
	vClip := snap2.Document.Tracks[0].Clips[0]
	aClip := snap2.Document.Tracks[2].Clips[0]
	if vClip.LinkID == "" || vClip.LinkID != aClip.LinkID {
		t.Fatalf("expected linked V+A clip pair, got v=%q a=%q", vClip.LinkID, aClip.LinkID)
	}
}

type failUpsertEditorRepo struct {
	domaineditor.Repository
	err error
}

func (r *failUpsertEditorRepo) UpsertProject(ctx context.Context, rec domaineditor.ProjectRecord) (domaineditor.ProjectRecord, error) {
	if r.err != nil {
		return domaineditor.ProjectRecord{}, r.err
	}
	return r.Repository.UpsertProject(ctx, rec)
}

func TestService_AnchorPath_WorkspaceDirAndFileGuard(t *testing.T) {
	tmp := t.TempDir()
	wsDir := filepath.Join(tmp, "workspace")
	clipsDir := filepath.Join(wsDir, "clips")
	if err := os.MkdirAll(clipsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	shotPath := filepath.Join(clipsDir, "rel.mp4")
	if err := os.WriteFile(shotPath, []byte("vid"), 0o644); err != nil {
		t.Fatal(err)
	}

	svc := newTestEditorService(t, tmp, nil, nil, nil)
	defer svc.Close()

	var mu sync.Mutex
	var checkedPaths []string
	resetChecked := func() {
		mu.Lock()
		checkedPaths = nil
		mu.Unlock()
	}
	snapshotChecked := func() []string {
		mu.Lock()
		defer mu.Unlock()
		out := make([]string, len(checkedPaths))
		copy(out, checkedPaths)
		return out
	}
	svc.SetFileGuard(func(path string, _ bool) error {
		mu.Lock()
		checkedPaths = append(checkedPaths, path)
		mu.Unlock()
		if !filepath.IsAbs(path) {
			return apperr.Validation("expected anchored absolute path")
		}
		return nil
	})

	snap, err := svc.CreateProject(context.Background(), CreateProjectParams{Title: "Anchor Test"})
	if err != nil {
		t.Fatal(err)
	}

	// Empty WorkspaceDir under active FileGuard must reject relative paths before CheckFile.
	resetChecked()
	if _, _, err := svc.ImportMedia(context.Background(), ImportMediaParams{
		ProjectID: snap.Record.ID,
		Paths:     []string{"clips/rel.mp4"},
	}); !apperr.IsCode(err, apperr.CodeValidation) {
		t.Fatalf("expected Validation rejection with empty WorkspaceDir under FileGuard, got %v", err)
	}
	if _, err := svc.ExportProject(context.Background(), ExportProjectParams{
		ProjectID: snap.Record.ID,
		OutputDir: "exports/custom",
	}); !apperr.IsCode(err, apperr.CodeValidation) {
		t.Fatalf("expected ExportProject Validation rejection with empty WorkspaceDir under FileGuard, got %v", err)
	}

	// With WorkspaceDir set, relative paths anchor against WorkspaceDir before CheckFile and persistence.
	svc.SetWorkspaceDir(wsDir)
	resetChecked()
	impSnap, added, err := svc.ImportMedia(context.Background(), ImportMediaParams{
		ProjectID: snap.Record.ID,
		Paths:     []string{"clips/rel.mp4"},
	})
	if err != nil {
		t.Fatalf("ImportMedia with WorkspaceDir set failed: %v", err)
	}
	if len(added) != 1 || added[0].MediaPath != shotPath || len(impSnap.Document.MediaBin) != 1 {
		t.Fatalf("expected anchored MediaPath %q, got %+v", shotPath, added)
	}
	checkedSnap := snapshotChecked()
	foundChecked := false
	for _, p := range checkedSnap {
		if p == shotPath {
			foundChecked = true
			break
		}
	}
	if !foundChecked {
		t.Fatalf("expected CheckFile to receive anchored path %q, checked=%v", shotPath, checkedSnap)
	}

	// Relative OutputDir in ExportProject must anchor against WorkspaceDir.
	resetChecked()
	if _, err := svc.ExportProject(context.Background(), ExportProjectParams{
		ProjectID: snap.Record.ID,
		OutputDir: "exports/custom",
	}); err != nil {
		t.Fatalf("ExportProject with WorkspaceDir set failed: %v", err)
	}
	wantOutDir := filepath.Join(wsDir, "exports", "custom")
	outCheckedSnap := snapshotChecked()
	foundOutChecked := false
	for _, p := range outCheckedSnap {
		if p == wantOutDir {
			foundOutChecked = true
			break
		}
	}
	if !foundOutChecked {
		t.Fatalf("expected ExportProject CheckFile on anchored outDir %q, checked=%v", wantOutDir, outCheckedSnap)
	}
}

func TestService_MediaCachePool_ProcessJob_FileGuard(t *testing.T) {
	tmp := t.TempDir()
	wsDir := filepath.Join(tmp, "workspace")
	if err := os.MkdirAll(wsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	blockedFile := filepath.Join(wsDir, "blocked.wav")
	if err := os.WriteFile(blockedFile, []byte("audio"), 0o644); err != nil {
		t.Fatal(err)
	}

	emitter := &recordingEmitter{}
	svc := newTestEditorService(t, tmp, nil, nil, emitter)
	defer svc.Close()
	svc.SetWorkspaceDir(wsDir)

	var checked []string
	svc.SetFileGuard(func(path string, write bool) error {
		checked = append(checked, path)
		if !write && path == blockedFile {
			return apperr.New(apperr.CodeUnauthorized, "cache blocked")
		}
		return nil
	})

	snap, err := svc.CreateProject(context.Background(), CreateProjectParams{Title: "Cache Guard"})
	if err != nil {
		t.Fatal(err)
	}

	svc.cachePool.processJob(context.Background(), cacheJob{
		ProjectID:  snap.Record.ID,
		ProjectDir: snap.Record.RootDir,
		MediaItem: domaineditor.MediaItem{
			ID:        "m-blocked",
			Kind:      domaineditor.ClipAudio,
			MediaPath: "blocked.wav",
			Name:      "Blocked",
		},
	})

	if len(checked) == 0 || checked[len(checked)-1] != blockedFile {
		t.Fatalf("expected processJob to check anchored path %q via FileGuard, got %v", blockedFile, checked)
	}
	if len(emitter.cache) != 0 {
		t.Fatalf("expected no cache ready event when FileGuard blocks job, got %+v", emitter.cache)
	}
}

func TestService_OpenFromStudioEpisode_TimelineGuardAndEmbeddedAudio(t *testing.T) {
	tmp := t.TempDir()
	projDir := filepath.Join(tmp, "studio", "pilot")
	ep01Dir := filepath.Join(projDir, "episodes", "ep01")
	ep03Dir := filepath.Join(projDir, "episodes", "ep03")
	if err := os.MkdirAll(ep01Dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(ep03Dir, 0o755); err != nil {
		t.Fatal(err)
	}

	legacyTimeline := filepath.Join(ep01Dir, "timeline.json")
	if err := os.WriteFile(legacyTimeline, []byte(`{"version":1,"fps":24,"width":1280,"height":720,"tracks":[{"id":"v1","kind":"video","name":"Video","clips":[{"id":"c1","kind":"video","media_path":"evil.mp4","start_ms":0,"duration_ms":2000}]}]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	// Dummy mp4 with no separate AudioPath -> buildDocFromStudioDetail keeps HasAudio=true for ClipVideo and creates linked ClipAudio.
	embeddedVid := filepath.Join(ep03Dir, "embedded.mp4")
	if err := os.WriteFile(embeddedVid, []byte("vid"), 0o644); err != nil {
		t.Fatal(err)
	}

	studioStub := &stubStudioSource{
		detail: contracts.StudioEpisodeDetailResult{
			Project: contracts.StudioProject{ID: "sp1", Title: "Pilot", AspectRatio: "16:9", RootDir: projDir},
			Episode: contracts.StudioEpisode{ID: "ep-guard", ProjectID: "sp1", Code: "ep01", Title: "Guarded Legacy"},
		},
	}
	svc := newTestEditorService(t, tmp, nil, studioStub, nil)
	defer svc.Close()

	// 1) FileGuard denying legacy timeline.json must fail OpenFromStudioEpisode cleanly.
	denyTimelineCtx := engine.WithFileGuard(context.Background(), func(path string, _ bool) error {
		if path == legacyTimeline {
			return apperr.New(apperr.CodeUnauthorized, "timeline.json blocked")
		}
		return nil
	})
	if _, err := svc.OpenFromStudioEpisode(denyTimelineCtx, "ep-guard"); !apperr.IsCode(err, apperr.CodeUnauthorized) {
		t.Fatalf("expected CodeUnauthorized when FileGuard denies legacy timeline.json, got %v", err)
	}

	// 2) FileGuard allowing timeline.json while denying evil.mp4 strips unauthorized clip path before saving.
	stripEvilCtx := engine.WithFileGuard(context.Background(), func(path string, _ bool) error {
		if strings.HasSuffix(filepath.ToSlash(path), "/evil.mp4") {
			return apperr.New(apperr.CodeUnauthorized, "evil.mp4 blocked")
		}
		return nil
	})
	sanitizedSnap, err := svc.OpenFromStudioEpisode(stripEvilCtx, "ep-guard")
	if err != nil {
		t.Fatalf("OpenFromStudioEpisode sanitized legacy failed: %v", err)
	}
	if len(sanitizedSnap.Document.Tracks[0].Clips) != 0 {
		t.Fatalf("expected unauthorized clip stripped from legacy timeline, got %+v", sanitizedSnap.Document.Tracks[0].Clips)
	}

	// 3) AudioPath == "" with ClipVideo HasAudio creates muted ClipVideo + linked ClipAudio on a1.
	studioStub.detail = contracts.StudioEpisodeDetailResult{
		Project: contracts.StudioProject{ID: "sp1", Title: "Pilot", AspectRatio: "16:9", RootDir: projDir},
		Episode: contracts.StudioEpisode{ID: "ep-emb", ProjectID: "sp1", Code: "ep03", Title: "Embedded Audio"},
		Shots: []contracts.StudioShot{
			{ID: "sh-emb", Seq: 1, Title: "Hero", DurationSec: 3, VideoPath: embeddedVid, AudioPath: ""},
		},
	}
	embSnap, err := svc.OpenFromStudioEpisode(context.Background(), "ep-emb")
	if err != nil {
		t.Fatalf("OpenFromStudioEpisode embedded audio failed: %v", err)
	}
	if len(embSnap.Document.Tracks) < 2 || len(embSnap.Document.Tracks[0].Clips) != 1 || len(embSnap.Document.Tracks[1].Clips) != 1 {
		t.Fatalf("expected V1 + A1 linked clips for embedded audio shot, got tracks=%+v", embSnap.Document.Tracks)
	}
	vCl := embSnap.Document.Tracks[0].Clips[0]
	aCl := embSnap.Document.Tracks[1].Clips[0]
	if !vCl.Muted || vCl.LinkID == "" || aCl.LinkID != vCl.LinkID || aCl.MediaPath != embeddedVid {
		t.Fatalf("unexpected embedded audio clip pairing: v=%+v a=%+v", vCl, aCl)
	}
}

func TestService_MediaCacheRevision_StepHistoryRollback_And_PreserveMediaBin(t *testing.T) {
	tmp := t.TempDir()
	emitter := &recordingEmitter{}
	signer := security.NewTicketSigner([]byte("01234567890123456789012345678901"))
	svc := newTestEditorService(t, tmp, signer, nil, emitter)
	defer svc.Close()
	ctx := context.Background()

	aud1 := filepath.Join(tmp, "voice1.wav")
	aud2 := filepath.Join(tmp, "voice2.wav")
	if err := os.WriteFile(aud1, []byte("a1"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(aud2, []byte("a2"), 0o644); err != nil {
		t.Fatal(err)
	}

	snap, err := svc.CreateProject(ctx, CreateProjectParams{Title: "History Integrity"})
	if err != nil {
		t.Fatal(err)
	}
	snap, added1, err := svc.ImportMedia(ctx, ImportMediaParams{ProjectID: snap.Record.ID, Paths: []string{aud1}})
	if err != nil || len(added1) != 1 {
		t.Fatalf("ImportMedia aud1: err=%v added=%d", err, len(added1))
	}

	// 1) applyMediaCacheResult must NOT bump doc.Revision.
	revBeforeCache := snap.Document.Revision
	svc.applyMediaCacheResult(ctx, snap.Record.ID, added1[0].ID, func(it *domaineditor.MediaItem) {
		it.WaveformPath = "w1.peaks.json"
	})
	afterCache, err := svc.GetProject(ctx, snap.Record.ID)
	if err != nil {
		t.Fatal(err)
	}
	if afterCache.Document.Revision != revBeforeCache {
		t.Fatalf("expected applyMediaCacheResult to keep revision=%d unchanged, got %d", revBeforeCache, afterCache.Document.Revision)
	}
	if len(emitter.cache) != 1 || emitter.cache[0].Revision != revBeforeCache || emitter.cache[0].Item.WaveformPath != "w1.peaks.json" {
		t.Fatalf("unexpected MediaCacheReadyNotice: %+v", emitter.cache)
	}

	// 2) Apply a clip edit, then import aud2 AFTER the edit, and test Undo preserves newly imported MediaBin item!
	afterEdit, err := svc.ApplyOperations(ctx, ApplyOpsParams{
		ProjectID:        snap.Record.ID,
		ExpectedRevision: afterCache.Document.Revision,
		Origin:           domaineditor.OriginUser,
		Label:            "Add solid clip",
		Ops: []domaineditor.EditOp{{
			Op:      domaineditor.OpAddClip,
			TrackID: "v1",
			Clip:    &domaineditor.Clip{ID: "c-hist", Kind: domaineditor.ClipSolid, Name: "S", StartMs: 0, DurationMs: 1000, SolidColor: "#223344"},
		}},
	})
	if err != nil {
		t.Fatal(err)
	}
	afterLateImport, added2, err := svc.ImportMedia(ctx, ImportMediaParams{ProjectID: snap.Record.ID, Paths: []string{aud2}})
	if err != nil || len(added2) != 1 {
		t.Fatalf("ImportMedia aud2: err=%v added=%d", err, len(added2))
	}

	// 3) Simulate DB UpsertProject failure during stepHistory: stack AND project.json must remain intact!
	origRepo := svc.repo
	svc.repo = &failUpsertEditorRepo{Repository: origRepo, err: errors.New("simulated db error")}
	if _, err := svc.UndoWithRevision(ctx, snap.Record.ID, afterLateImport.Document.Revision, domaineditor.OriginUser); err == nil {
		t.Fatal("expected UndoWithRevision error on UpsertProject failure")
	}
	svc.repo = origRepo

	afterFailedUndo, err := svc.GetProject(ctx, snap.Record.ID)
	if err != nil {
		t.Fatal(err)
	}
	if afterFailedUndo.Document.Revision != afterLateImport.Document.Revision || len(afterFailedUndo.Document.Tracks[0].Clips) != 1 {
		t.Fatalf("expected project.json rolled back after DB failure, got rev=%d want=%d clips=%d", afterFailedUndo.Document.Revision, afterLateImport.Document.Revision, len(afterFailedUndo.Document.Tracks[0].Clips))
	}
	if !afterFailedUndo.CanUndo || afterFailedUndo.CanRedo {
		t.Fatalf("expected undo stack preserved after failed stepHistory, canUndo=%v canRedo=%v", afterFailedUndo.CanUndo, afterFailedUndo.CanRedo)
	}

	// 4) Stale UndoWithRevision rejects with CodeConflict; matching revision succeeds and keeps late MediaBin item aud2!
	if _, err := svc.UndoWithRevision(ctx, snap.Record.ID, afterLateImport.Document.Revision-1, domaineditor.OriginUser); !apperr.IsCode(err, apperr.CodeConflict) {
		t.Fatalf("expected CodeConflict for stale UndoWithRevision, got %v", err)
	}
	_ = afterEdit
	undone, err := svc.UndoWithRevision(ctx, snap.Record.ID, afterFailedUndo.Document.Revision, domaineditor.OriginUser)
	if err != nil {
		t.Fatalf("UndoWithRevision failed: %v", err)
	}
	if len(undone.Document.Tracks[0].Clips) != 0 {
		t.Fatalf("expected clip undone, got %+v", undone.Document.Tracks[0].Clips)
	}
	if len(undone.Document.MediaBin) != 2 {
		t.Fatalf("expected preserveMediaCacheFields to keep both MediaBin items (including late aud2) across Undo, got %d", len(undone.Document.MediaBin))
	}
	if undone.Document.MediaBin[0].WaveformPath != "w1.peaks.json" {
		t.Fatalf("expected WaveformPath preserved on Undo, got %+v", undone.Document.MediaBin[0])
	}
}

type stubBinaries struct {
	paths map[domainbinaries.BinaryID]string
	err   error
}

func (b *stubBinaries) Resolve(_ context.Context, id domainbinaries.BinaryID) (string, domainbinaries.Source, string, error) {
	if b.err != nil {
		return "", "", "", b.err
	}
	if p, ok := b.paths[id]; ok {
		return p, domainbinaries.SourceTools, p, nil
	}
	return "", "", "", errors.New("binary not configured")
}

type concurrentEmitter struct {
	mu      sync.Mutex
	updated []ProjectUpdatedNotice
	cache   []MediaCacheReadyNotice
	cacheCh chan MediaCacheReadyNotice
}

func (e *concurrentEmitter) EmitProjectUpdated(n ProjectUpdatedNotice) {
	e.mu.Lock()
	e.updated = append(e.updated, n)
	e.mu.Unlock()
}

func (e *concurrentEmitter) EmitMediaCacheReady(n MediaCacheReadyNotice) {
	e.mu.Lock()
	e.cache = append(e.cache, n)
	ch := e.cacheCh
	e.mu.Unlock()
	if ch != nil {
		select {
		case ch <- n:
		default:
		}
	}
}

func (e *concurrentEmitter) snapshotUpdated() []ProjectUpdatedNotice {
	e.mu.Lock()
	defer e.mu.Unlock()
	out := make([]ProjectUpdatedNotice, len(e.updated))
	copy(out, e.updated)
	return out
}

func (e *concurrentEmitter) snapshotCache() []MediaCacheReadyNotice {
	e.mu.Lock()
	defer e.mu.Unlock()
	out := make([]MediaCacheReadyNotice, len(e.cache))
	copy(out, e.cache)
	return out
}

// writeFakeCacheAndFrameTools creates lightweight fake ffmpeg/ffprobe wrapper scripts inside dir
// that log invoked arguments and write deterministic fixture outputs based on output path suffix.
func writeFakeCacheAndFrameTools(t *testing.T, dir string, waveBytes []byte) (ffmpegExe, ffprobeExe, logPath string) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	waveFixture := filepath.Join(dir, "wave_fixture.f32")
	if len(waveBytes) == 0 {
		waveBytes = make([]byte, 16)
	}
	if err := os.WriteFile(waveFixture, waveBytes, 0o644); err != nil {
		t.Fatal(err)
	}
	mediaFixture := filepath.Join(dir, "media_fixture.bin")
	if err := os.WriteFile(mediaFixture, []byte{0xff, 0xd8, 0xff, 0xe0, 0x00, 0x10, 'J', 'F', 'I', 'F', 0x00, 0x01}, 0o644); err != nil {
		t.Fatal(err)
	}
	logPath = filepath.Join(dir, "ffmpeg_args.log")

	if runtime.GOOS == "windows" {
		ffmpegExe = filepath.Join(dir, "ffmpeg.cmd")
		ffprobeExe = filepath.Join(dir, "ffprobe.cmd")
		ffmpegScript := fmt.Sprintf(`@echo off
setlocal DisableDelayedExpansion
set "OUT="
:loop
if "%%~1"=="" goto done
set "OUT=%%~1"
>>"%s" echo "%%~1"
shift
goto loop
:done
>>"%s" echo ---END---
if "%%OUT%%"=="" exit /b 0
echo "%%OUT%%" | findstr /I ".f32" >nul
if not errorlevel 1 (
  copy /y "%s" "%%OUT%%" >nul
  exit /b %%errorlevel%%
)
copy /y "%s" "%%OUT%%" >nul
exit /b %%errorlevel%%
`, logPath, logPath, waveFixture, mediaFixture)
		ffprobeScript := `@echo off
echo {"format":{"duration":"4.000"},"streams":[{"codec_type":"video","codec_name":"hevc","width":1920,"height":1080,"r_frame_rate":"30/1"},{"codec_type":"audio","codec_name":"aac"}]}
exit /b 0
`
		if err := os.WriteFile(ffmpegExe, []byte(ffmpegScript), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(ffprobeExe, []byte(ffprobeScript), 0o755); err != nil {
			t.Fatal(err)
		}
		return ffmpegExe, ffprobeExe, logPath
	}

	ffmpegExe = filepath.Join(dir, "ffmpeg")
	ffprobeExe = filepath.Join(dir, "ffprobe")
	ffmpegScript := fmt.Sprintf(`#!/bin/sh
out=""
for a in "$@"; do
  printf '%%s\n' "$a" >> "%s"
  out="$a"
done
printf '%s\n' "---END---" >> "%s"
case "$out" in
  *.f32*) cp "%s" "$out" ;;
  *) cp "%s" "$out" ;;
esac
`, logPath, "%s", logPath, waveFixture, mediaFixture)
	ffprobeScript := `#!/bin/sh
printf '{"format":{"duration":"4.000"},"streams":[{"codec_type":"video","codec_name":"hevc","width":1920,"height":1080,"r_frame_rate":"30/1"},{"codec_type":"audio","codec_name":"aac"}]}\n'
`
	if err := os.WriteFile(ffmpegExe, []byte(ffmpegScript), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(ffprobeExe, []byte(ffprobeScript), 0o755); err != nil {
		t.Fatal(err)
	}
	return ffmpegExe, ffprobeExe, logPath
}

func TestService_ConcurrencyAndRaceStress(t *testing.T) {
	tmp := t.TempDir()
	emitter := &concurrentEmitter{}
	signer := security.NewTicketSigner([]byte("01234567890123456789012345678901"))
	svc := newTestEditorService(t, tmp, signer, nil, emitter)
	defer svc.Close()
	ctx := context.Background()

	vid1 := filepath.Join(tmp, "clip1.mp4")
	vid2 := filepath.Join(tmp, "late_clip2.mp4")
	_ = os.WriteFile(vid1, []byte("v1"), 0o644)
	_ = os.WriteFile(vid2, []byte("v2"), 0o644)

	created, err := svc.CreateProject(ctx, CreateProjectParams{Title: "Race Stress"})
	if err != nil {
		t.Fatalf("CreateProject: %v", err)
	}
	snap, added, err := svc.ImportMedia(ctx, ImportMediaParams{ProjectID: created.Record.ID, Paths: []string{vid1}})
	if err != nil || len(added) != 1 {
		t.Fatalf("ImportMedia vid1: err=%v added=%d", err, len(added))
	}
	revBeforeCache := snap.Document.Revision

	// 1. Verify applyMediaCacheResult updates MediaBin WITHOUT bumping Revision.
	svc.applyMediaCacheResult(ctx, created.Record.ID, added[0].ID, func(it *domaineditor.MediaItem) {
		it.WaveformPath = "m1.peaks.json"
	})
	afterCache, err := svc.GetProject(ctx, created.Record.ID)
	if err != nil {
		t.Fatalf("GetProject after cache update: %v", err)
	}
	if afterCache.Document.Revision != revBeforeCache {
		t.Fatalf("applyMediaCacheResult must not bump Revision: got %d want %d", afterCache.Document.Revision, revBeforeCache)
	}
	if afterCache.Document.MediaBin[0].WaveformPath != "m1.peaks.json" {
		t.Fatalf("expected WaveformPath persisted, got %+v", afterCache.Document.MediaBin[0])
	}

	// 2. Apply timeline edit, import late vid2 into MediaBin, Undo timeline edit -> late vid2 preserved.
	cStart := afterCache.Document.Revision
	afterTimelineEdit, err := svc.ApplyOperations(ctx, ApplyOpsParams{
		ProjectID:        created.Record.ID,
		ExpectedRevision: cStart,
		Origin:           domaineditor.OriginUser,
		Label:            "Add timeline solid",
		Ops: []domaineditor.EditOp{{
			Op:            domaineditor.OpAddClip,
			TargetTrackID: "v1",
			Clip: &domaineditor.Clip{
				ID: "c-solid", Kind: domaineditor.ClipSolid, Name: "Solid", StartMs: 0, DurationMs: 2000, SolidColor: "#224466",
			},
		}},
	})
	if err != nil {
		t.Fatalf("ApplyOperations timeline edit: %v", err)
	}
	afterLateImp, lateAdded, err := svc.ImportMedia(ctx, ImportMediaParams{ProjectID: created.Record.ID, Paths: []string{vid2}})
	if err != nil || len(lateAdded) != 1 {
		t.Fatalf("ImportMedia late vid2: err=%v added=%d", err, len(lateAdded))
	}
	afterUndo, err := svc.UndoWithRevision(ctx, created.Record.ID, afterLateImp.Document.Revision)
	if err != nil {
		t.Fatalf("UndoWithRevision: %v", err)
	}
	if afterUndo.Document.Revision != afterLateImp.Document.Revision+1 {
		t.Fatalf("expected Revision+1 after Undo, got %d vs %d", afterUndo.Document.Revision, afterLateImp.Document.Revision)
	}
	if len(afterUndo.Document.Tracks[0].Clips) != 0 {
		t.Fatalf("expected c-solid undone, got %+v", afterUndo.Document.Tracks[0].Clips)
	}
	if len(afterUndo.Document.MediaBin) != 2 || afterUndo.Document.MediaBin[1].MediaPath != vid2 {
		t.Fatalf("expected late vid2 preserved in MediaBin across Undo, got %+v", afterUndo.Document.MediaBin)
	}
	_ = afterTimelineEdit

	// 3. Concurrent -race stress: ApplyOperations (markers), UndoWithRevision, RedoWithRevision,
	// applyMediaCacheResult, and GetProject in parallel.
	startRev := afterUndo.Document.Revision
	var committed atomic.Int64
	var opID atomic.Int64
	var wg sync.WaitGroup

	// 4 writers adding markers via CAS read-modify-write.
	for w := 0; w < 4; w++ {
		wg.Add(1)
		go func(worker int) {
			defer wg.Done()
			for step := 0; step < 6; step++ {
				for attempt := 0; attempt < 20; attempt++ {
					cur, gErr := svc.GetProject(ctx, created.Record.ID)
					if gErr != nil {
						t.Errorf("GetProject err: %v", gErr)
						return
					}
					seq := opID.Add(1)
					res, aErr := svc.ApplyOperations(ctx, ApplyOpsParams{
						ProjectID:        created.Record.ID,
						ExpectedRevision: cur.Document.Revision,
						Origin:           domaineditor.OriginAgent,
						Label:            fmt.Sprintf("w%d-m%d", worker, step),
						Ops: []domaineditor.EditOp{{
							Op: domaineditor.OpAddMarker,
							Marker: &domaineditor.Marker{
								ID:     fmt.Sprintf("mk-%d", seq),
								TimeMs: seq * 100,
								Name:   "Mark",
								Color:  "#FFAA00",
							},
						}},
					})
					if aErr == nil {
						if res.Document.Revision != cur.Document.Revision+1 {
							t.Errorf("non-monotonic revision: got %d after %d", res.Document.Revision, cur.Document.Revision)
						}
						committed.Add(1)
						break
					}
					if !apperr.IsCode(aErr, apperr.CodeConflict) {
						t.Errorf("unexpected ApplyOperations err: %v", aErr)
						return
					}
				}
			}
		}(w)
	}

	// 2 undo/redo workers exercising CAS UndoWithRevision / RedoWithRevision concurrently.
	for u := 0; u < 2; u++ {
		wg.Add(1)
		go func(worker int) {
			defer wg.Done()
			for i := 0; i < 6; i++ {
				cur, gErr := svc.GetProject(ctx, created.Record.ID)
				if gErr != nil {
					return
				}
				if i%2 == 0 {
					res, uErr := svc.UndoWithRevision(ctx, created.Record.ID, cur.Document.Revision)
					if uErr == nil {
						if res.Document.Revision != cur.Document.Revision+1 {
							t.Errorf("undo non-monotonic rev: %d -> %d", cur.Document.Revision, res.Document.Revision)
						}
						committed.Add(1)
					} else if !apperr.IsCode(uErr, apperr.CodeConflict) && !apperr.IsCode(uErr, apperr.CodeValidation) {
						t.Errorf("unexpected UndoWithRevision err: %v", uErr)
					}
				} else {
					res, rErr := svc.RedoWithRevision(ctx, created.Record.ID, cur.Document.Revision)
					if rErr == nil {
						if res.Document.Revision != cur.Document.Revision+1 {
							t.Errorf("redo non-monotonic rev: %d -> %d", cur.Document.Revision, res.Document.Revision)
						}
						committed.Add(1)
					} else if !apperr.IsCode(rErr, apperr.CodeConflict) && !apperr.IsCode(rErr, apperr.CodeValidation) {
						t.Errorf("unexpected RedoWithRevision err: %v", rErr)
					}
				}
			}
		}(u)
	}

	// 2 background media cache workers mutating MediaBin without touching Revision.
	for c := 0; c < 2; c++ {
		wg.Add(1)
		go func(worker int) {
			defer wg.Done()
			for i := 0; i < 8; i++ {
				name := fmt.Sprintf("strip_%d_%d.jpg", worker, i)
				svc.applyMediaCacheResult(ctx, created.Record.ID, added[0].ID, func(it *domaineditor.MediaItem) {
					it.FilmstripPath = name
				})
			}
		}(c)
	}

	wg.Wait()

	finalSnap, err := svc.GetProject(ctx, created.Record.ID)
	if err != nil {
		t.Fatalf("final GetProject: %v", err)
	}
	wantFinalRev := startRev + int(committed.Load())
	if finalSnap.Document.Revision != wantFinalRev {
		t.Fatalf("expected final revision=%d (start=%d + committed=%d, 0 from cache), got %d",
			wantFinalRev, startRev, committed.Load(), finalSnap.Document.Revision)
	}
	if len(finalSnap.Document.MediaBin) != 2 {
		t.Fatalf("expected both MediaBin entries intact after race stress, got %+v", finalSnap.Document.MediaBin)
	}
	rawDisk, err := os.ReadFile(filepath.Join(finalSnap.Record.RootDir, projectFileName))
	if err != nil {
		t.Fatalf("read persisted project.json: %v", err)
	}
	var parsed domaineditor.ProjectDocument
	if err := json.Unmarshal(rawDisk, &parsed); err != nil {
		t.Fatalf("persisted project.json corrupt after concurrent edits: %v", err)
	}
}

func TestService_ExtractFrame(t *testing.T) {
	tmp := t.TempDir()
	bins := &stubBinaries{}
	svc := newTestEditorService(t, tmp, nil, nil, nil)
	defer svc.Close()
	svc.binaries = bins

	visVid := filepath.Join(tmp, "visible.mp4")
	hidVid := filepath.Join(tmp, "hidden.mp4")
	imgFile := filepath.Join(tmp, "still.png")
	_ = os.WriteFile(visVid, []byte("vis"), 0o644)
	_ = os.WriteFile(hidVid, []byte("hid"), 0o644)
	_ = os.WriteFile(imgFile, []byte("img"), 0o644)

	snap, err := svc.CreateProject(context.Background(), CreateProjectParams{Title: "ExtractFrame"})
	if err != nil {
		t.Fatal(err)
	}
	v2Name := "V2"
	snap, err = svc.ApplyOperations(context.Background(), ApplyOpsParams{
		ProjectID:        snap.Record.ID,
		ExpectedRevision: snap.Document.Revision,
		Ops: []domaineditor.EditOp{
			{Op: domaineditor.OpAddTrack, TrackKind: domaineditor.TrackVideo, TrackName: &v2Name},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	v2ID := snap.Document.Tracks[len(snap.Document.Tracks)-1].ID
	if v2ID == "a1" {
		for _, tr := range snap.Document.Tracks {
			if tr.Kind == domaineditor.TrackVideo && tr.ID != "v1" {
				v2ID = tr.ID
			}
		}
	}
	hiddenTrue := true
	snap, err = svc.ApplyOperations(context.Background(), ApplyOpsParams{
		ProjectID:        snap.Record.ID,
		ExpectedRevision: snap.Document.Revision,
		Ops: []domaineditor.EditOp{
			{Op: domaineditor.OpUpdateTrack, TrackID: v2ID, TrackHidden: &hiddenTrue},
			{
				Op:      domaineditor.OpAddClip,
				TrackID: v2ID,
				Clip: &domaineditor.Clip{
					ID: "c-hidden", Kind: domaineditor.ClipVideo, MediaPath: hidVid,
					Name: "Hidden", StartMs: 0, DurationMs: 2000, SourceDurMs: 2000,
				},
			},
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	// 1. Missing ffmpeg fails with CodeUnavailable (clear PATH so lookup.OnPath cannot pick host ffmpeg).
	t.Run("MissingFFmpeg", func(t *testing.T) {
		t.Setenv("PATH", "")
		bins.err = errors.New("missing")
		if _, err := svc.ExtractFrame(context.Background(), ExtractFrameParams{ProjectID: snap.Record.ID, TimeMs: 500}); !apperr.IsCode(err, apperr.CodeUnavailable) {
			t.Fatalf("expected CodeUnavailable when ffmpeg missing, got %v", err)
		}
	})

	ffmpegExe, _, logPath := writeFakeCacheAndFrameTools(t, filepath.Join(tmp, "tools"), nil)
	bins.err = nil
	bins.paths = map[domainbinaries.BinaryID]string{domainbinaries.IDFFmpeg: ffmpegExe}

	// 2. Hidden track clip at TimeMs=500 must be skipped when selecting topmost visible clip.
	if _, err := svc.ExtractFrame(context.Background(), ExtractFrameParams{ProjectID: snap.Record.ID, TimeMs: 500}); !apperr.IsCode(err, apperr.CodeValidation) {
		t.Fatalf("expected CodeValidation when only hidden track has clip at TimeMs=500, got %v", err)
	}

	// Add visible clip on v1 and still image on v1.
	snap, err = svc.ApplyOperations(context.Background(), ApplyOpsParams{
		ProjectID:        snap.Record.ID,
		ExpectedRevision: snap.Document.Revision,
		Ops: []domaineditor.EditOp{
			{
				Op:      domaineditor.OpAddClip,
				TrackID: "v1",
				Clip: &domaineditor.Clip{
					ID: "c-vis", Kind: domaineditor.ClipVideo, MediaPath: visVid,
					Name: "Visible", StartMs: 0, DurationMs: 3000, SourceStartMs: 200, SourceDurMs: 4000,
				},
			},
			{
				Op:      domaineditor.OpAddClip,
				TrackID: "v1",
				Clip: &domaineditor.Clip{
					ID: "c-img", Kind: domaineditor.ClipImage, MediaPath: imgFile,
					Name: "Still", StartMs: 3000, DurationMs: 1000,
				},
			},
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	// 3. FileGuard rejections:
	// - Blocking read on source media causes readProjectJSON/sanitizeDocumentPaths to strip visVid
	//   before FFmpeg is ever invoked (error + zero ffmpeg calls).
	// - Blocking write on cache/frames/ returns CodeUnauthorized.
	_ = os.Remove(logPath)
	denySrcCtx := engine.WithFileGuard(context.Background(), func(path string, write bool) error {
		if !write && path == visVid {
			return apperr.New(apperr.CodeUnauthorized, "frame read denied")
		}
		return nil
	})
	if _, err := svc.ExtractFrame(denySrcCtx, ExtractFrameParams{ProjectID: snap.Record.ID, TimeMs: 500}); err == nil {
		t.Fatalf("expected ExtractFrame to reject when FileGuard blocks source media")
	}
	if _, statErr := os.Stat(logPath); statErr == nil {
		t.Fatalf("expected ffmpeg NOT to be invoked when FileGuard blocks source media")
	}
	denyWriteCtx := engine.WithFileGuard(context.Background(), func(path string, write bool) error {
		if write && strings.Contains(filepath.ToSlash(path), "/cache/frames/") {
			return apperr.New(apperr.CodeUnauthorized, "frame cache write denied")
		}
		return nil
	})
	if _, err := svc.ExtractFrame(denyWriteCtx, ExtractFrameParams{ProjectID: snap.Record.ID, TimeMs: 500}); !apperr.IsCode(err, apperr.CodeUnauthorized) {
		t.Fatalf("expected CodeUnauthorized when FileGuard blocks frame cache write, got %v", err)
	}

	// 4. Single frame extraction skips hidden v2, targets visible v1, uses single-frame filter, writes cache/frames/ JPEG.
	_ = os.Remove(logPath)
	singleRes, err := svc.ExtractFrame(context.Background(), ExtractFrameParams{ProjectID: snap.Record.ID, TimeMs: 500})
	if err != nil {
		t.Fatalf("ExtractFrame single failed: %v", err)
	}
	if len(singleRes.JPEGBytes) == 0 || !strings.Contains(filepath.ToSlash(singleRes.FilePath), "/cache/frames/") {
		t.Fatalf("unexpected single frame result: bytes=%d path=%q", len(singleRes.JPEGBytes), singleRes.FilePath)
	}
	logRaw, _ := os.ReadFile(logPath)
	logStr := string(logRaw)
	if !strings.Contains(logStr, visVid) || strings.Contains(logStr, hidVid) || !strings.Contains(logStr, "scale='min(960,iw)':-2") {
		t.Fatalf("unexpected single frame ffmpeg args log:\n%s", logStr)
	}

	// 5. 3x3 contact sheet for ClipID=c-vis passes tile=3x3 filter.
	_ = os.Remove(logPath)
	sheetRes, err := svc.ExtractFrame(context.Background(), ExtractFrameParams{ProjectID: snap.Record.ID, ClipID: "c-vis", ContactSheet: true})
	if err != nil {
		t.Fatalf("ExtractFrame contact sheet failed: %v", err)
	}
	if len(sheetRes.JPEGBytes) == 0 {
		t.Fatalf("expected non-empty contact sheet JPEGBytes")
	}
	sheetLogRaw, _ := os.ReadFile(logPath)
	sheetLog := string(sheetLogRaw)
	if !strings.Contains(sheetLog, "tile=3x3") || !strings.Contains(sheetLog, "scale=320:180") {
		t.Fatalf("expected tile=3x3 contact sheet filter in ffmpeg args:\n%s", sheetLog)
	}

	// 6. ClipImage ignores ContactSheet=true and extracts single frame.
	_ = os.Remove(logPath)
	if _, err := svc.ExtractFrame(context.Background(), ExtractFrameParams{ProjectID: snap.Record.ID, ClipID: "c-img", ContactSheet: true}); err != nil {
		t.Fatalf("ExtractFrame ClipImage failed: %v", err)
	}
	imgLogRaw, _ := os.ReadFile(logPath)
	if strings.Contains(string(imgLogRaw), "tile=3x3") {
		t.Fatalf("expected ClipImage to suppress ContactSheet tile=3x3, got:\n%s", string(imgLogRaw))
	}
}

func TestService_OpenFromStudioEpisode_MultiSpeakerKeyframeFallbackAndCorruptLegacy(t *testing.T) {
	tmp := t.TempDir()
	projDir := filepath.Join(tmp, "studio", "pilot")
	epDir := filepath.Join(projDir, "episodes", "ep09")
	if err := os.MkdirAll(epDir, 0o755); err != nil {
		t.Fatal(err)
	}
	// Corrupt legacy timeline.json must gracefully fall back to buildDocFromStudioDetail.
	if err := os.WriteFile(filepath.Join(epDir, "timeline.json"), []byte("{not valid json"), 0o644); err != nil {
		t.Fatal(err)
	}

	kfPath := filepath.Join(epDir, "shot1_kf.png")
	assetPath := filepath.Join(projDir, "assets", "neon_alley.png")
	_ = os.MkdirAll(filepath.Dir(assetPath), 0o755)
	_ = os.WriteFile(kfPath, []byte("png"), 0o644)
	_ = os.WriteFile(assetPath, []byte("asset-png"), 0o644)

	studioStub := &stubStudioSource{
		detail: contracts.StudioEpisodeDetailResult{
			Project: contracts.StudioProject{ID: "sp9", Title: "Neon", AspectRatio: "16:9", RootDir: projDir},
			Episode: contracts.StudioEpisode{ID: "ep9", ProjectID: "sp9", Code: "ep09", Title: "Alley"},
			Assets: []contracts.StudioAsset{
				{ID: "sa1", Name: "Neon Alley BG", PrimaryAssetID: "ast-alley", PrimaryPath: assetPath},
			},
			Shots: []contracts.StudioShot{
				{
					ID:              "sh-kf",
					Seq:             1,
					Title:           "Opening",
					DurationSec:     4,
					VideoPath:       "",
					KeyframeAssetID: "ast-kf",
					KeyframePath:    kfPath,
					NarrationText:   "",
					Dialogues: []contracts.StudioDialogueLine{
						{Speaker: "Alice", Line: "Watch the skyline."},
						{Speaker: "Bob", Line: "Scanning now."},
					},
				},
			},
		},
	}

	svc := newTestEditorService(t, tmp, nil, studioStub, nil)
	defer svc.Close()

	snap, err := svc.OpenFromStudioEpisode(context.Background(), "ep9")
	if err != nil {
		t.Fatalf("OpenFromStudioEpisode fallback failed: %v", err)
	}
	if len(snap.Document.Tracks) < 3 {
		t.Fatalf("expected v1, v2 (text), a1 tracks, got %+v", snap.Document.Tracks)
	}
	if len(snap.Document.Tracks[0].Clips) != 1 || snap.Document.Tracks[0].Clips[0].Kind != domaineditor.ClipImage || snap.Document.Tracks[0].Clips[0].MediaPath != kfPath {
		t.Fatalf("expected KeyframePath ClipImage fallback on v1, got %+v", snap.Document.Tracks[0].Clips)
	}
	txtTrack := snap.Document.Tracks[1]
	if len(txtTrack.Clips) != 1 || txtTrack.Clips[0].Kind != domaineditor.ClipText || txtTrack.Clips[0].TextStyle == nil {
		t.Fatalf("expected multi-speaker caption ClipText on v2, got %+v", txtTrack.Clips)
	}
	wantText := "Alice: Watch the skyline.\nBob: Scanning now."
	if txtTrack.Clips[0].TextStyle.Text != wantText {
		t.Fatalf("expected multi-speaker text %q, got %q", wantText, txtTrack.Clips[0].TextStyle.Text)
	}
	// MediaBin should contain both the shot keyframe and detail.Assets item without extra timeline clips.
	if len(snap.Document.MediaBin) != 2 {
		t.Fatalf("expected 2 MediaBin items (keyframe + detail asset), got %+v", snap.Document.MediaBin)
	}
	foundAsset := false
	for _, it := range snap.Document.MediaBin {
		if it.MediaPath == assetPath && it.AssetID == "ast-alley" && it.Kind == domaineditor.ClipImage {
			foundAsset = true
		}
	}
	if !foundAsset {
		t.Fatalf("expected detail.Assets PrimaryPath imported into MediaBin, got %+v", snap.Document.MediaBin)
	}
}
