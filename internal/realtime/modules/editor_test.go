package modules

import (
	"context"
	"encoding/json"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"app/internal/apperr"
	"app/internal/config"
	"app/internal/contracts"
	domaineditor "app/internal/domain/editor"
	"app/internal/realtime"
	"app/internal/security"
	editorsvc "app/internal/service/editor"
	"app/internal/storage/sqlite"
)

func TestEditorModule_RegistersAllActionsAndAppliesOps(t *testing.T) {
	tmp := t.TempDir()
	db, err := sqlite.Open(context.Background(), sqlite.Options{
		Path:          filepath.Join(tmp, "mod.db"),
		BackupDir:     filepath.Join(tmp, "backups"),
		BackupsToKeep: 1,
		BusyTimeout:   time.Second,
		Logger:        slog.New(slog.DiscardHandler),
	})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()

	edDir := filepath.Join(tmp, "workspace", "editor")
	_ = os.MkdirAll(edDir, 0o755)
	svc, err := editorsvc.New(editorsvc.Options{
		Repo:         sqlite.NewEditorRepository(db),
		EditorDir:    edDir,
		StudioConfig: config.ResolveStudioConfig(config.StudioConfig{}),
		Logger:       slog.New(slog.DiscardHandler),
	})
	if err != nil {
		t.Fatal(err)
	}
	defer svc.Close()

	reg := realtime.NewRegistry(contracts.ActionNames())
	Editor{Service: svc}.Register(reg)

	// Verify all 20 editor actions are registered.
	for _, action := range []string{
		contracts.ActionEditorProjectList,
		contracts.ActionEditorProjectCreate,
		contracts.ActionEditorProjectGet,
		contracts.ActionEditorProjectRename,
		contracts.ActionEditorProjectDelete,
		contracts.ActionEditorOpenFromStudio,
		contracts.ActionEditorApplyOps,
		contracts.ActionEditorUndo,
		contracts.ActionEditorRedo,
		contracts.ActionEditorImportMedia,
		contracts.ActionEditorExport,
		contracts.ActionEditorEncoders,
		contracts.ActionEditorSignCacheURL,
		contracts.ActionEditorExtractFrame,
		contracts.ActionEditorImportLUT,
		contracts.ActionEditorAutoLevel,
		contracts.ActionEditorAnalyzeMedia,
		contracts.ActionEditorGetAnalysis,
		contracts.ActionEditorSearchMedia,
		contracts.ActionEditorCutToBeat,
	} {
		if _, ok := reg.Lookup(action); !ok {
			t.Fatalf("action %q not registered on module", action)
		}
	}

	// Execute create -> apply_ops -> undo end-to-end through registry handlers.
	createFn, _ := reg.Lookup(contracts.ActionEditorProjectCreate)
	createRaw, _ := json.Marshal(contracts.EditorProjectCreatePayload{Title: "Module Test"})
	createdAny, err := createFn(context.Background(), &realtime.Request{ID: "1", Action: contracts.ActionEditorProjectCreate}, createRaw)
	if err != nil {
		t.Fatalf("create handler: %v", err)
	}
	snap := createdAny.(contracts.EditorProjectSnapshot)

	applyFn, _ := reg.Lookup(contracts.ActionEditorApplyOps)
	applyRaw, _ := json.Marshal(contracts.EditorApplyOpsPayload{
		ProjectID: snap.Record.ID,
		Origin:    domaineditor.OriginUser,
		Ops: []domaineditor.EditOp{{
			Op:      domaineditor.OpAddClip,
			TrackID: "v1",
			Clip:    &domaineditor.Clip{ID: "c1", Kind: domaineditor.ClipSolid, Name: "S", StartMs: 0, DurationMs: 1000, SolidColor: "#000000"},
		}},
	})
	appliedAny, err := applyFn(context.Background(), &realtime.Request{ID: "2", Action: contracts.ActionEditorApplyOps}, applyRaw)
	if err != nil {
		t.Fatalf("apply_ops handler: %v", err)
	}
	applied := appliedAny.(contracts.EditorProjectSnapshot)
	if len(applied.Document.Tracks[0].Clips) != 1 || !applied.CanUndo {
		t.Fatalf("unexpected apply_ops result: %+v", applied.Document.Tracks[0])
	}

	undoFn, _ := reg.Lookup(contracts.ActionEditorUndo)
	undoRaw, _ := json.Marshal(contracts.EditorHistoryPayload{ProjectID: snap.Record.ID})
	undoneAny, err := undoFn(context.Background(), &realtime.Request{ID: "3", Action: contracts.ActionEditorUndo}, undoRaw)
	if err != nil {
		t.Fatalf("undo handler: %v", err)
	}
	undone := undoneAny.(contracts.EditorProjectSnapshot)
	if len(undone.Document.Tracks[0].Clips) != 0 {
		t.Fatalf("expected 0 clips after undo")
	}
}

func TestEditorModule_UndoRedoCAS_And_SignCacheURLValidation(t *testing.T) {
	tmp := t.TempDir()
	db, err := sqlite.Open(context.Background(), sqlite.Options{
		Path:          filepath.Join(tmp, "mod_cas.db"),
		BackupDir:     filepath.Join(tmp, "backups"),
		BackupsToKeep: 1,
		BusyTimeout:   time.Second,
		Logger:        slog.New(slog.DiscardHandler),
	})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()

	edDir := filepath.Join(tmp, "workspace", "editor")
	if err := os.MkdirAll(edDir, 0o755); err != nil {
		t.Fatal(err)
	}
	signer := security.NewTicketSigner([]byte("01234567890123456789012345678901"))
	svc, err := editorsvc.New(editorsvc.Options{
		Repo:         sqlite.NewEditorRepository(db),
		WorkspaceDir: filepath.Join(tmp, "workspace"),
		EditorDir:    edDir,
		StudioConfig: config.ResolveStudioConfig(config.StudioConfig{}),
		Signer:       signer,
		Logger:       slog.New(slog.DiscardHandler),
	})
	if err != nil {
		t.Fatal(err)
	}
	defer svc.Close()

	var blockCache atomic.Bool
	reg := realtime.NewRegistry(contracts.ActionNames())
	Editor{
		Service: svc,
		FileGuard: func(path string, _ bool) error {
			if blockCache.Load() && strings.Contains(filepath.ToSlash(path), "/cache/") {
				return apperr.New(apperr.CodeUnauthorized, "blocked cache access")
			}
			return nil
		},
	}.Register(reg)

	createFn, _ := reg.Lookup(contracts.ActionEditorProjectCreate)
	createRaw, _ := json.Marshal(contracts.EditorProjectCreatePayload{Title: "CAS Test"})
	createdAny, err := createFn(context.Background(), &realtime.Request{ID: "1", Action: contracts.ActionEditorProjectCreate}, createRaw)
	if err != nil {
		t.Fatalf("create handler: %v", err)
	}
	snap := createdAny.(contracts.EditorProjectSnapshot)

	applyFn, _ := reg.Lookup(contracts.ActionEditorApplyOps)
	applyRaw, _ := json.Marshal(contracts.EditorApplyOpsPayload{
		ProjectID:        snap.Record.ID,
		ExpectedRevision: snap.Document.Revision,
		Origin:           domaineditor.OriginUser,
		Ops: []domaineditor.EditOp{{
			Op:      domaineditor.OpAddClip,
			TrackID: "v1",
			Clip:    &domaineditor.Clip{ID: "c1", Kind: domaineditor.ClipSolid, Name: "S", StartMs: 0, DurationMs: 1000, SolidColor: "#112233"},
		}},
	})
	appliedAny, err := applyFn(context.Background(), &realtime.Request{ID: "2", Action: contracts.ActionEditorApplyOps}, applyRaw)
	if err != nil {
		t.Fatalf("apply_ops handler: %v", err)
	}
	applied := appliedAny.(contracts.EditorProjectSnapshot) // revision 2

	undoFn, _ := reg.Lookup(contracts.ActionEditorUndo)
	staleUndoRaw, _ := json.Marshal(contracts.EditorHistoryPayload{
		ProjectID:        snap.Record.ID,
		ExpectedRevision: 1,
	})
	if _, err := undoFn(context.Background(), &realtime.Request{ID: "3", Action: contracts.ActionEditorUndo}, staleUndoRaw); !apperr.IsCode(err, apperr.CodeConflict) {
		t.Fatalf("expected CodeConflict on stale ActionEditorUndo, got %v", err)
	}

	okUndoRaw, _ := json.Marshal(contracts.EditorHistoryPayload{
		ProjectID:        snap.Record.ID,
		ExpectedRevision: int64(applied.Document.Revision),
	})
	undoneAny, err := undoFn(context.Background(), &realtime.Request{ID: "4", Action: contracts.ActionEditorUndo}, okUndoRaw)
	if err != nil {
		t.Fatalf("ActionEditorUndo with matching revision failed: %v", err)
	}
	undone := undoneAny.(contracts.EditorProjectSnapshot) // revision 3

	redoFn, _ := reg.Lookup(contracts.ActionEditorRedo)
	staleRedoRaw, _ := json.Marshal(contracts.EditorHistoryPayload{
		ProjectID:        snap.Record.ID,
		ExpectedRevision: int64(applied.Document.Revision),
	})
	if _, err := redoFn(context.Background(), &realtime.Request{ID: "5", Action: contracts.ActionEditorRedo}, staleRedoRaw); !apperr.IsCode(err, apperr.CodeConflict) {
		t.Fatalf("expected CodeConflict on stale ActionEditorRedo, got %v", err)
	}

	okRedoRaw, _ := json.Marshal(contracts.EditorHistoryPayload{
		ProjectID:        snap.Record.ID,
		ExpectedRevision: int64(undone.Document.Revision),
	})
	if _, err := redoFn(context.Background(), &realtime.Request{ID: "6", Action: contracts.ActionEditorRedo}, okRedoRaw); err != nil {
		t.Fatalf("ActionEditorRedo with matching revision failed: %v", err)
	}

	// SignCacheURL handler validation & FileGuard checks.
	signFn, _ := reg.Lookup(contracts.ActionEditorSignCacheURL)
	waveFile := filepath.Join(snap.Record.RootDir, "cache", "waveforms", "w1.peaks.json")
	if err := os.WriteFile(waveFile, []byte(`{"peaks":[0.1]}`), 0o644); err != nil {
		t.Fatal(err)
	}

	for _, bad := range []contracts.EditorSignCacheURLPayload{
		{ProjectID: "", Kind: "waveforms", File: "w1.peaks.json"},
		{ProjectID: "proj:inject", Kind: "waveforms", File: "w1.peaks.json"},
		{ProjectID: "../escape", Kind: "waveforms", File: "w1.peaks.json"},
		{ProjectID: snap.Record.ID, Kind: "waveforms", File: ""},
		{ProjectID: snap.Record.ID, Kind: "waveforms", File: "../w1.peaks.json"},
		{ProjectID: snap.Record.ID, Kind: "waveforms", File: "a..b.peaks.json"},
	} {
		raw, _ := json.Marshal(bad)
		if _, err := signFn(context.Background(), &realtime.Request{ID: "sign-bad", Action: contracts.ActionEditorSignCacheURL}, raw); !apperr.IsCode(err, apperr.CodeValidation) {
			t.Fatalf("expected validation rejection for %+v, got %v", bad, err)
		}
	}

	missingRaw, _ := json.Marshal(contracts.EditorSignCacheURLPayload{
		ProjectID: "non-existent-project",
		Kind:      "waveforms",
		File:      "w1.peaks.json",
	})
	if _, err := signFn(context.Background(), &realtime.Request{ID: "sign-missing", Action: contracts.ActionEditorSignCacheURL}, missingRaw); !apperr.IsCode(err, apperr.CodeNotFound) {
		t.Fatalf("expected NotFound for missing project, got %v", err)
	}

	validRaw, _ := json.Marshal(contracts.EditorSignCacheURLPayload{
		ProjectID: snap.Record.ID,
		Kind:      "waveforms",
		File:      "w1.peaks.json",
	})
	blockCache.Store(true)
	if _, err := signFn(context.Background(), &realtime.Request{ID: "sign-guarded", Action: contracts.ActionEditorSignCacheURL}, validRaw); !apperr.IsCode(err, apperr.CodeUnauthorized) {
		t.Fatalf("expected FileGuard rejection in ActionEditorSignCacheURL, got %v", err)
	}
	blockCache.Store(false)
	resAny, err := signFn(context.Background(), &realtime.Request{ID: "sign-ok", Action: contracts.ActionEditorSignCacheURL}, validRaw)
	if err != nil {
		t.Fatalf("valid ActionEditorSignCacheURL failed: %v", err)
	}
	res := resAny.(contracts.EditorSignCacheURLResult)
	if !strings.Contains(res.URL, "&ticket=") {
		t.Fatalf("expected signed URL with ticket, got %q", res.URL)
	}
}

type phase23ModuleWorkflowStub struct{}

func (w *phase23ModuleWorkflowStub) RunNode(_ context.Context, nodeType string, input json.RawMessage) (any, error) {
	switch nodeType {
	case contracts.NodeTypeEditorAnalyze:
		var in contracts.EditorAnalyzeInput
		_ = json.Unmarshal(input, &in)
		if in.Mode == "auto_level" {
			lufs := -18.0
			return contracts.EditorAnalyzeOutput{Mode: "auto_level", IntegratedLUFS: &lufs}, nil
		}
		return contracts.EditorAnalyzeOutput{
			Mode: "beats",
			Beats: &domaineditor.MediaBeatsAnalysis{
				BPM: 120, Confidence: 0.9, DurationMs: 4000, BeatsMs: []int64{500, 1500, 2500, 3500},
			},
		}, nil
	default:
		return contracts.EditorExportOutput{}, nil
	}
}

func TestEditorModule_Phase23ActionsAndFileGuard(t *testing.T) {
	tmp := t.TempDir()
	db, err := sqlite.Open(context.Background(), sqlite.Options{
		Path:          filepath.Join(tmp, "mod23.db"),
		BackupDir:     filepath.Join(tmp, "backups"),
		BackupsToKeep: 1,
		BusyTimeout:   time.Second,
		Logger:        slog.New(slog.DiscardHandler),
	})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()

	wsDir := filepath.Join(tmp, "workspace")
	edDir := filepath.Join(wsDir, "editor")
	_ = os.MkdirAll(edDir, 0o755)
	lutPath := filepath.Join(wsDir, "look.cube")
	audPath := filepath.Join(wsDir, "music.wav")
	outsideLUT := filepath.Join(tmp, "outside.cube")
	cubeData := "LUT_3D_SIZE 2\n0 0 0\n1 0 0\n0 1 0\n1 1 0\n0 0 1\n1 0 1\n0 1 1\n1 1 1\n"
	_ = os.WriteFile(lutPath, []byte(cubeData), 0o644)
	_ = os.WriteFile(outsideLUT, []byte(cubeData), 0o644)
	_ = os.WriteFile(audPath, []byte("wav"), 0o644)

	signer := security.NewTicketSigner([]byte("01234567890123456789012345678901"))
	svc, err := editorsvc.New(editorsvc.Options{
		Repo:         sqlite.NewEditorRepository(db),
		WorkspaceDir: wsDir,
		EditorDir:    edDir,
		StudioConfig: config.ResolveStudioConfig(config.StudioConfig{}),
		Workflow:     &phase23ModuleWorkflowStub{},
		Signer:       signer,
		Logger:       slog.New(slog.DiscardHandler),
	})
	if err != nil {
		t.Fatal(err)
	}
	defer svc.Close()

	reg := realtime.NewRegistry(contracts.ActionNames())
	Editor{
		Service: svc,
		FileGuard: func(path string, _ bool) error {
			if strings.HasPrefix(filepath.Clean(path), filepath.Clean(outsideLUT)) {
				return apperr.New(apperr.CodeUnauthorized, "outside LUT blocked")
			}
			return nil
		},
	}.Register(reg)

	createFn, _ := reg.Lookup(contracts.ActionEditorProjectCreate)
	cRaw, _ := json.Marshal(contracts.EditorProjectCreatePayload{Title: "Mod 23"})
	cAny, err := createFn(context.Background(), &realtime.Request{ID: "c1", Action: contracts.ActionEditorProjectCreate}, cRaw)
	if err != nil {
		t.Fatal(err)
	}
	snap := cAny.(contracts.EditorProjectSnapshot)

	// Import media + add audio clip for analyze / auto_level / cut_to_beat / search / get_analysis.
	impFn, _ := reg.Lookup(contracts.ActionEditorImportMedia)
	impRaw, _ := json.Marshal(contracts.EditorImportMediaPayload{ProjectID: snap.Record.ID, Paths: []string{audPath}})
	impAny, err := impFn(context.Background(), &realtime.Request{ID: "i1", Action: contracts.ActionEditorImportMedia}, impRaw)
	if err != nil {
		t.Fatal(err)
	}
	impRes := impAny.(contracts.EditorImportMediaResult)
	audID := impRes.Added[0].ID

	applyFn, _ := reg.Lookup(contracts.ActionEditorApplyOps)
	apRaw, _ := json.Marshal(contracts.EditorApplyOpsPayload{
		ProjectID: snap.Record.ID,
		Ops: []domaineditor.EditOp{
			{Op: domaineditor.OpAddClip, TargetTrackID: "v1", Clip: &domaineditor.Clip{ID: "sol1", Kind: domaineditor.ClipSolid, StartMs: 0, DurationMs: 4000, SolidColor: "#112233"}},
			{Op: domaineditor.OpAddClip, TargetTrackID: "a1", Clip: &domaineditor.Clip{ID: "a-clip1", Kind: domaineditor.ClipAudio, MediaID: audID, MediaPath: audPath, StartMs: 0, DurationMs: 3000, SourceDurMs: 4000}},
		},
	})
	if _, err := applyFn(context.Background(), &realtime.Request{ID: "a1", Action: contracts.ActionEditorApplyOps}, apRaw); err != nil {
		t.Fatal(err)
	}

	// FileGuard rejects untrusted LUT via ActionEditorImportLUT, accepts workspace LUT.
	lutFn, _ := reg.Lookup(contracts.ActionEditorImportLUT)
	badLutRaw, _ := json.Marshal(contracts.EditorImportLUTPayload{ProjectID: snap.Record.ID, FilePath: outsideLUT})
	if _, err := lutFn(context.Background(), &realtime.Request{ID: "l-bad", Action: contracts.ActionEditorImportLUT}, badLutRaw); !apperr.IsCode(err, apperr.CodeUnauthorized) {
		t.Fatalf("expected CodeUnauthorized for outside LUT, got %v", err)
	}
	okLutRaw, _ := json.Marshal(contracts.EditorImportLUTPayload{ProjectID: snap.Record.ID, FilePath: "look.cube"})
	if _, err := lutFn(context.Background(), &realtime.Request{ID: "l-ok", Action: contracts.ActionEditorImportLUT}, okLutRaw); err != nil {
		t.Fatalf("expected workspace LUT import to succeed, got %v", err)
	}

	analyzeFn, _ := reg.Lookup(contracts.ActionEditorAnalyzeMedia)
	anRaw, _ := json.Marshal(contracts.EditorAnalyzeMediaPayload{ProjectID: snap.Record.ID, MediaID: audID, Mode: "beats"})
	if _, err := analyzeFn(context.Background(), &realtime.Request{ID: "an1", Action: contracts.ActionEditorAnalyzeMedia}, anRaw); err != nil {
		t.Fatalf("ActionEditorAnalyzeMedia failed: %v", err)
	}

	getAnFn, _ := reg.Lookup(contracts.ActionEditorGetAnalysis)
	gaRaw, _ := json.Marshal(contracts.EditorGetAnalysisPayload{ProjectID: snap.Record.ID, MediaID: audID})
	gaAny, err := getAnFn(context.Background(), &realtime.Request{ID: "ga1", Action: contracts.ActionEditorGetAnalysis}, gaRaw)
	if err != nil {
		t.Fatalf("ActionEditorGetAnalysis failed: err=%v", err)
	}
	gaRes := gaAny.(contracts.EditorGetAnalysisResult)
	if len(gaRes.Entries) != 1 || gaRes.Entries[0].Beats == nil {
		t.Fatalf("ActionEditorGetAnalysis missing beats entry: res=%+v", gaRes)
	}

	searchFn, _ := reg.Lookup(contracts.ActionEditorSearchMedia)
	srRaw, _ := json.Marshal(contracts.EditorSearchMediaPayload{ProjectID: snap.Record.ID, Query: "music"})
	srAny, err := searchFn(context.Background(), &realtime.Request{ID: "sr1", Action: contracts.ActionEditorSearchMedia}, srRaw)
	if err != nil || len(srAny.(contracts.EditorSearchMediaResult).Hits) != 1 {
		t.Fatalf("ActionEditorSearchMedia failed: res=%+v err=%v", srAny, err)
	}

	autoFn, _ := reg.Lookup(contracts.ActionEditorAutoLevel)
	alRaw, _ := json.Marshal(contracts.EditorAutoLevelPayload{ProjectID: snap.Record.ID, ClipIDs: []string{"a-clip1"}, TargetLUFS: -14})
	if _, err := autoFn(context.Background(), &realtime.Request{ID: "al1", Action: contracts.ActionEditorAutoLevel}, alRaw); err != nil {
		t.Fatalf("ActionEditorAutoLevel failed: %v", err)
	}

	cutFn, _ := reg.Lookup(contracts.ActionEditorCutToBeat)
	cbRaw, _ := json.Marshal(contracts.EditorCutToBeatPayload{ProjectID: snap.Record.ID, AudioMediaID: audID, ClipIDs: []string{"sol1"}})
	cbAny, err := cutFn(context.Background(), &realtime.Request{ID: "cb1", Action: contracts.ActionEditorCutToBeat}, cbRaw)
	if err != nil || len(cbAny.(contracts.EditorProjectSnapshot).Document.Tracks[0].Clips) < 2 {
		t.Fatalf("ActionEditorCutToBeat failed: res=%+v err=%v", cbAny, err)
	}
}
