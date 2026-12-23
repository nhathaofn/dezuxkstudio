package studio_test

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"app/internal/apperr"
	"app/internal/config"
	"app/internal/contracts"
	domainmedia "app/internal/domain/mediagen"
	domainstudio "app/internal/domain/studio"
	"app/internal/engine"
	"app/internal/safego"
	"app/internal/service/studio"
	"app/internal/storage/sqlite"
)

type stubTextReadiness struct {
	ready bool
}

func (s stubTextReadiness) IsTextProviderReady(_ context.Context) bool {
	return s.ready
}

type tier123Workflow struct {
	fakeWorkflow
}

func (w *tier123Workflow) RunNode(ctx context.Context, nodeType string, input json.RawMessage) (any, error) {
	if nodeType == contracts.NodeTypeVideoContactSheet {
		var in contracts.VideoContactSheetInput
		_ = json.Unmarshal(input, &in)
		outDir := in.OutputDir
		if outDir == "" {
			outDir = filepath.Dir(in.VideoPath.LocalURL)
		}
		_ = os.MkdirAll(outDir, 0o755)
		sheetPath := filepath.Join(outDir, fmt.Sprintf("sheet_%s.jpg", in.ShotID))
		_ = os.WriteFile(sheetPath, []byte("fake-jpeg"), 0o644)
		return contracts.VideoContactSheetOutput{
			Sheets:     []engine.MediaRef{engine.RefFor(sheetPath, engine.MediaImage)},
			SheetPaths: []string{sheetPath},
			Signals: contracts.VideoSignals{
				DurationSec: 4.0,
				Blacks:      []contracts.VideoSignalBlack{},
				Freezes:     []contracts.VideoSignalFreeze{},
				Cuts:        []contracts.VideoSignalCut{{TimeSec: 1.5, Score: 0.72}},
			},
			Frames: []contracts.ContactSheetFrameMeta{
				{Index: 0, SheetIndex: 0, TimeSec: 1.5, TimelineMs: 1500, Signals: []string{"CUT"}},
			},
			Summary: "1 contact sheet, 1 cut",
		}, nil
	}
	return w.fakeWorkflow.RunNode(ctx, nodeType, input)
}

func newTier123TestService(t *testing.T, textReady bool, cfgOverride ...func(*config.StudioConfig)) (*studio.Service, *sqlite.DB, string) {
	t.Helper()
	tmp := t.TempDir()
	db, err := sqlite.Open(context.Background(), sqlite.Options{
		Path:          filepath.Join(tmp, "app.db"),
		BackupDir:     filepath.Join(tmp, "backups"),
		BackupsToKeep: 1,
		BusyTimeout:   2 * time.Second,
		Logger:        slog.New(slog.DiscardHandler),
	})
	if err != nil {
		t.Fatalf("sqlite.Open: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })

	projectsDir := filepath.Join(tmp, "projects")
	cfg := config.Default(config.ModeDesktop).Studio
	cfg.LongScriptChunkChars = 200
	cfg.MaxBatchShotsUpsert = 5
	cfg.QueueWaitPollInterval = 40 * time.Millisecond
	for _, fn := range cfgOverride {
		fn(&cfg)
	}

	svc := studio.New(studio.Options{
		Repo:          sqlite.NewStudioRepository(db, sqlite.WithStudioConfig(cfg)),
		Workflow:      &tier123Workflow{},
		TextReadiness: stubTextReadiness{ready: textReady},
		StudioConfig:  cfg,
		ProjectsDir:   projectsDir,
		Logger:        slog.New(slog.DiscardHandler),
	})
	return svc, db, projectsDir
}

func TestWorkflowPlanBatchShotsAndAssetRefactor(t *testing.T) {
	ctx := context.Background()
	svc, _, _ := newTier123TestService(t, false)

	projDetail, err := svc.CreateProject(ctx, contracts.StudioProjectCreatePayload{
		Title:              "No LLM Key Demo",
		Genre:              domainstudio.GenreDrama,
		AutoApproveBatches: true,
	})
	if err != nil {
		t.Fatalf("CreateProject: %v", err)
	}
	projID := projDetail.Project.ID
	epID := projDetail.ActiveEpisode.Episode.ID

	// 1. Empty episode -> next action save_script, mode agent_direct (because textReady=false)
	plan1, err := svc.GetWorkflowPlan(ctx, epID)
	if err != nil {
		t.Fatalf("GetWorkflowPlan(1): %v", err)
	}
	if plan1.TextProviderReady || plan1.RecommendedAuthoringMode != "agent_direct" || plan1.NextAction.Action != "save_script" {
		t.Fatalf("unexpected initial plan: %+v", plan1)
	}

	// 2. Save raw + normalized script directly
	raw := "Minh walks into Old Cafe."
	_, err = svc.SaveScript(ctx, contracts.StudioEpisodeSaveScriptPayload{
		EpisodeID: epID,
		RawScript: &raw,
		NormalizedScript: &contracts.StudioNormalizedScript{
			Title:       "Ep 1",
			Genre:       domainstudio.GenreDrama,
			AspectRatio: "16:9",
			Characters:  []string{"Minh", "Minh Copy"},
			Scenes: []contracts.StudioScriptScene{{
				Code:  "S01",
				Title: "Cafe",
				Beats: []contracts.StudioScriptBeat{{
					Code:        "B01",
					Description: "@Minh meets @Minh_Copy",
					DurationSec: 4,
					AssetTags:   []string{"@Minh", "@Minh_Copy"},
					Dialogues:   []contracts.StudioDialogueLine{{Speaker: "Minh", Line: "Chào!"}},
				}},
			}},
		},
	})
	if err != nil {
		t.Fatalf("SaveScript: %v", err)
	}

	// Create two duplicate character assets
	a1, err := svc.UpsertAsset(ctx, contracts.StudioAssetUpsertPayload{
		ProjectID: projID, Kind: domainstudio.AssetCharacter, Name: "Minh", CodeTag: "@Minh", Prompt: "Minh portrait",
	})
	if err != nil {
		t.Fatal(err)
	}
	a2, err := svc.UpsertAsset(ctx, contracts.StudioAssetUpsertPayload{
		ProjectID: projID, Kind: domainstudio.AssetCharacter, Name: "Minh Copy", CodeTag: "@Minh_Copy", Prompt: "Minh copy",
	})
	if err != nil {
		t.Fatal(err)
	}

	// 3. BatchUpsertShots: enforce cap (>5), then upsert 2 shots, then patch by Seq
	tooMany := make([]contracts.StudioShotBatchItem, 6)
	if _, err := svc.BatchUpsertShots(ctx, contracts.StudioShotsBatchUpsertPayload{
		EpisodeID: epID, Shots: tooMany,
	}); !apperr.IsCode(err, apperr.CodeValidation) {
		t.Fatalf("expected validation error when batch > MaxBatchShotsUpsert, got %v", err)
	}

	imgP1 := "@Minh enters @Minh_Copy"
	batched, err := svc.BatchUpsertShots(ctx, contracts.StudioShotsBatchUpsertPayload{
		EpisodeID: epID,
		Shots: []contracts.StudioShotBatchItem{
			{
				SceneCode: "S01", Title: "Shot 1", ImagePrompt: &imgP1, RefAssetTags: []string{"@Minh", "@Minh_Copy"},
				Dialogues: []contracts.StudioDialogueLine{{Speaker: "Minh", Line: "Chào!"}},
			},
			{
				SceneCode: "S01", Title: "Shot 2", RefAssetTags: []string{"@Minh_Copy"},
			},
		},
	})
	if err != nil || len(batched.Shots) != 2 {
		t.Fatalf("BatchUpsertShots failed: len=%d err=%v", len(batched.Shots), err)
	}

	// Patch shot #2 by Seq without ID
	seq2 := 2
	patchedTitle := "Shot 2 Patched"
	batched2, err := svc.BatchUpsertShots(ctx, contracts.StudioShotsBatchUpsertPayload{
		EpisodeID: epID,
		Shots: []contracts.StudioShotBatchItem{
			{Seq: &seq2, Title: patchedTitle},
		},
	})
	if err != nil || len(batched2.Shots) != 2 || batched2.Shots[1].Title != patchedTitle {
		t.Fatalf("patch by Seq failed: %+v err=%v", batched2.Shots, err)
	}

	// 4. MergeAssets dry-run then live merge (@Minh_Copy -> @Minh)
	dryRes, err := svc.MergeAssets(ctx, contracts.StudioAssetMergePayload{
		ProjectID: projID, SourceAssetID: a2.Asset.ID, TargetAssetID: a1.Asset.ID, DryRun: true,
	})
	if err != nil || !dryRes.DryRun || dryRes.ImpactedEpisodeCount != 1 || dryRes.ImpactedShotCount != 2 {
		t.Fatalf("MergeAssets dry_run unexpected: %+v err=%v", dryRes, err)
	}
	mergeRes, err := svc.MergeAssets(ctx, contracts.StudioAssetMergePayload{
		ProjectID: projID, SourceAssetID: a2.Asset.ID, TargetAssetID: a1.Asset.ID,
	})
	if err != nil || len(mergeRes.Assets) != 1 || mergeRes.UpdatedShotsCount != 2 {
		t.Fatalf("MergeAssets live unexpected: %+v err=%v", mergeRes, err)
	}

	// 5. RenameAsset (@Minh -> @MinhPro, speaker "Minh" -> "Minh Pro")
	renRes, err := svc.RenameAsset(ctx, contracts.StudioAssetRenamePayload{
		ProjectID: projID, AssetID: a1.Asset.ID, NewName: "Minh Pro", NewCodeTag: "@MinhPro",
	})
	if err != nil || renRes.NewCodeTag != "@MinhPro" || renRes.UpdatedScriptsCount != 1 || renRes.UpdatedShotsCount != 2 {
		t.Fatalf("RenameAsset unexpected: %+v err=%v", renRes, err)
	}

	epAfter, err := svc.GetEpisode(ctx, epID)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(epAfter.Shots[0].ImagePrompt, "@MinhPro") {
		t.Fatalf("expected @MinhPro in shot prompt after merge+rename, got %q", epAfter.Shots[0].ImagePrompt)
	}
	if epAfter.NormalizedScript == nil || epAfter.NormalizedScript.Scenes[0].Beats[0].Dialogues[0].Speaker != "Minh Pro" {
		t.Fatalf("expected speaker cascaded to Minh Pro in script: %+v", epAfter.NormalizedScript)
	}

	// 6. InspectShots on video-ready shot
	epRoot := filepath.Dir(filepath.Dir(epAfter.Episode.ScriptJSONPath))
	vidFile := filepath.Join(epRoot, "media", "videos", "shot1.mp4")
	_ = os.MkdirAll(filepath.Dir(vidFile), 0o755)
	_ = os.WriteFile(vidFile, []byte("mp4"), 0o644)
	if _, err := svc.UpsertShot(ctx, contracts.StudioShotUpsertPayload{
		ID: epAfter.Shots[0].ID, EpisodeID: epID, VideoPath: &vidFile,
	}); err != nil {
		t.Fatal(err)
	}
	inspRes, err := svc.InspectShots(ctx, contracts.StudioInspectShotsPayload{EpisodeID: epID})
	if err != nil || len(inspRes.Shots) != 1 || len(inspRes.Shots[0].SheetPaths) != 1 {
		t.Fatalf("InspectShots unexpected: %+v err=%v", inspRes, err)
	}
}

func TestWaitForQueueWakesOnJobCompletionAndTimesOutCleanly(t *testing.T) {
	ctx := context.Background()
	svc, _, _ := newTier123TestService(t, true)

	projDetail, err := svc.CreateProject(ctx, contracts.StudioProjectCreatePayload{
		Title:              "Queue Wait Demo",
		AutoApproveBatches: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	epID := projDetail.ActiveEpisode.Episode.ID

	if _, err := svc.BatchUpsertShots(ctx, contracts.StudioShotsBatchUpsertPayload{
		EpisodeID: epID,
		Shots: []contracts.StudioShotBatchItem{
			{SceneCode: "S01", Title: "Shot 1"},
		},
	}); err != nil {
		t.Fatal(err)
	}

	enq, err := svc.EnqueueBatch(ctx, contracts.StudioQueueEnqueuePayload{
		EpisodeID: epID,
		Stage:     "generate_keyframes",
		Approved:  true,
	})
	if err != nil || len(enq.Jobs) != 1 {
		t.Fatalf("EnqueueBatch: %+v err=%v", enq, err)
	}

	for _, cost := range []float64{0.125, 0.25} {
		svc.HandleMediaUsage(ctx, domainmedia.UsageEvent{ProjectID: projDetail.Project.ID, EpisodeID: epID, JobID: enq.Jobs[0].ID, ProviderID: "fixture", Capability: "tts", ActualUSD: cost, Unit: "character"})
	}
	// 1. Timeout cleanly while job is still queued
	toRes, err := svc.WaitForQueue(ctx, contracts.StudioQueueWaitPayload{
		EpisodeID:  epID,
		TimeoutSec: 1,
	})
	if len(toRes.Jobs) != 1 || toRes.Jobs[0].ActualUSD != 0.375 {
		t.Errorf("timeout costs %+v", toRes.Jobs)
	}
	if err != nil || !toRes.TimedOut || toRes.AllDone || toRes.PendingCount != 1 {
		t.Fatalf("expected TimedOut=true PendingCount=1, got %+v err=%v", toRes, err)
	}

	// 2. Wake immediately when worker executes StepQueueOnce
	safego.Go("test-step-queue", func() {
		time.Sleep(60 * time.Millisecond)
		svc.StepQueueOnce(ctx)
	})

	doneRes, err := svc.WaitForQueue(ctx, contracts.StudioQueueWaitPayload{
		EpisodeID:  epID,
		TimeoutSec: 5,
	})
	if len(doneRes.Jobs) != 1 || doneRes.Jobs[0].ActualUSD != 0.375 {
		t.Errorf("completed costs %+v", doneRes.Jobs)
	}
	if err != nil || !doneRes.AllDone || doneRes.TimedOut || doneRes.SucceededCount != 1 {
		t.Fatalf("expected AllDone=true SucceededCount=1, got %+v err=%v", doneRes, err)
	}
}

func TestWorkflowPlanJobScanExceedsDefaultListLimit(t *testing.T) {
	ctx := context.Background()
	svc, db, _ := newTier123TestService(t, true, func(cfg *config.StudioConfig) {
		cfg.DefaultListLimit = 5
		cfg.WorkflowPlanJobScanLimit = 50
	})
	repo := sqlite.NewStudioRepository(db)

	projDetail, err := svc.CreateProject(ctx, contracts.StudioProjectCreatePayload{
		Title: "Job Scan Plan Demo",
	})
	if err != nil {
		t.Fatalf("CreateProject: %v", err)
	}
	projID := projDetail.Project.ID
	epID := projDetail.ActiveEpisode.Episode.ID

	baseTime := int64(1700000000000)
	wantFailed := make(map[string]bool)
	specs := []domainstudio.JobStatus{
		// Oldest jobs sit outside DefaultListLimit=5 when ordered newest-first.
		domainstudio.JobFailed,
		domainstudio.JobFailed,
		domainstudio.JobFailed,
		domainstudio.JobQueued,
		domainstudio.JobQueued,
		domainstudio.JobQueued,
		domainstudio.JobSubmitted,
		domainstudio.JobPolling,
		// Newest 4 jobs are succeeded so a 5-item scan would miss all failed jobs.
		domainstudio.JobSucceeded,
		domainstudio.JobSucceeded,
		domainstudio.JobSucceeded,
		domainstudio.JobSucceeded,
	}
	for i, st := range specs {
		created, jerr := repo.CreateJob(ctx, domainstudio.Job{
			ProjectID:      projID,
			EpisodeID:      epID,
			JobKind:        domainstudio.JobVideo,
			IdempotencyKey: fmt.Sprintf("plan-scan-job-%d", i),
			Status:         st,
			CreatedAt:      baseTime + int64(i)*1000,
		})
		if jerr != nil {
			t.Fatalf("CreateJob(%d): %v", i, jerr)
		}
		if st == domainstudio.JobFailed {
			wantFailed[created.ID] = true
		}
	}

	plan, err := svc.GetWorkflowPlan(ctx, epID)
	if err != nil {
		t.Fatalf("GetWorkflowPlan: %v", err)
	}
	if plan.Counts.QueueActive != 5 {
		t.Fatalf("Counts.QueueActive = %d, want 5", plan.Counts.QueueActive)
	}
	if plan.Counts.QueueFailed != 3 {
		t.Fatalf("Counts.QueueFailed = %d, want 3", plan.Counts.QueueFailed)
	}
	if len(plan.FailedJobIDs) != 3 {
		t.Fatalf("len(FailedJobIDs) = %d, want 3 (%v)", len(plan.FailedJobIDs), plan.FailedJobIDs)
	}
	for _, id := range plan.FailedJobIDs {
		if !wantFailed[id] {
			t.Fatalf("unexpected failed job id %q in %v", id, plan.FailedJobIDs)
		}
	}
}

func TestSaveScriptMergeScenesSequentialAndReplace(t *testing.T) {
	ctx := context.Background()
	svc, _, _ := newTier123TestService(t, false)

	projDetail, err := svc.CreateProject(ctx, contracts.StudioProjectCreatePayload{
		Title: "Incremental Script Merge Demo",
	})
	if err != nil {
		t.Fatalf("CreateProject: %v", err)
	}
	epID := projDetail.ActiveEpisode.Episode.ID

	// Block 1: initial save with MergeScenes=true when normalized_script.json does not yet exist.
	res1, err := svc.SaveScript(ctx, contracts.StudioEpisodeSaveScriptPayload{
		EpisodeID:   epID,
		MergeScenes: true,
		NormalizedScript: &contracts.StudioNormalizedScript{
			Title:       "Long Ep",
			Genre:       domainstudio.GenreDrama,
			AspectRatio: "16:9",
			Logline:     "Original logline",
			Language:    "vi",
			Characters:  []string{"Minh", "Lan"},
			Scenes: []contracts.StudioScriptScene{
				{Code: "S01", Title: "Opening", Beats: []contracts.StudioScriptBeat{{Code: "B01", Description: "Enter", DurationSec: 4}}},
				{Code: "S02", Title: "Cafe v1", Beats: []contracts.StudioScriptBeat{{Code: "B02", Description: "Coffee", DurationSec: 4}}},
			},
		},
	})
	if err != nil {
		t.Fatalf("SaveScript block 1: %v", err)
	}
	if res1.NormalizedScript == nil || len(res1.NormalizedScript.Scenes) != 2 {
		t.Fatalf("block 1 unexpected script: %+v", res1.NormalizedScript)
	}

	// Block 2: sequential merge updates S02 in place (case-insensitive) and appends S03 while preserving metadata.
	res2, err := svc.SaveScript(ctx, contracts.StudioEpisodeSaveScriptPayload{
		EpisodeID:   epID,
		MergeScenes: true,
		NormalizedScript: &contracts.StudioNormalizedScript{
			Characters: []string{"minh", "Tuan", " "},
			Scenes: []contracts.StudioScriptScene{
				{Code: "s02", Title: "Cafe v2", Beats: []contracts.StudioScriptBeat{{Code: "B02", Description: "Updated coffee", DurationSec: 5}}},
				{Code: "S03", Title: "Rooftop", Beats: []contracts.StudioScriptBeat{{Code: "B03", Description: "View", DurationSec: 5}}},
			},
		},
	})
	if err != nil {
		t.Fatalf("SaveScript block 2: %v", err)
	}
	if res2.NormalizedScript == nil {
		t.Fatal("block 2 expected non-nil NormalizedScript")
	}
	ns := res2.NormalizedScript
	if ns.Title != "Long Ep" || ns.Genre != domainstudio.GenreDrama || ns.AspectRatio != "16:9" || ns.Logline != "Original logline" || ns.Language != "vi" {
		t.Fatalf("metadata not preserved after merge: %+v", ns)
	}
	if len(ns.Characters) != 3 || ns.Characters[0] != "Minh" || ns.Characters[1] != "Lan" || ns.Characters[2] != "Tuan" {
		t.Fatalf("merged characters = %v, want [Minh Lan Tuan]", ns.Characters)
	}
	if len(ns.Scenes) != 3 || ns.Scenes[0].Code != "S01" || ns.Scenes[1].Title != "Cafe v2" || ns.Scenes[2].Code != "S03" {
		t.Fatalf("merged scenes = %+v", ns.Scenes)
	}

	// Verify normalized_script.json on disk matches the merged script.
	diskBytes, err := os.ReadFile(res2.Episode.ScriptJSONPath)
	if err != nil {
		t.Fatalf("ReadFile(%s): %v", res2.Episode.ScriptJSONPath, err)
	}
	var diskScript domainstudio.NormalizedScript
	if err := json.Unmarshal(diskBytes, &diskScript); err != nil {
		t.Fatalf("Unmarshal normalized_script.json: %v", err)
	}
	if len(diskScript.Scenes) != 3 || diskScript.Scenes[1].Title != "Cafe v2" || len(diskScript.Characters) != 3 {
		t.Fatalf("on-disk normalized_script.json mismatch: %+v", diskScript)
	}

	// Block 3: MergeScenes=false replaces the script completely as before.
	res3, err := svc.SaveScript(ctx, contracts.StudioEpisodeSaveScriptPayload{
		EpisodeID:   epID,
		MergeScenes: false,
		NormalizedScript: &contracts.StudioNormalizedScript{
			Title:       "Replaced Ep",
			Genre:       domainstudio.GenreNarration,
			AspectRatio: "9:16",
			Characters:  []string{"Solo"},
			Scenes: []contracts.StudioScriptScene{
				{Code: "S09", Title: "Reset"},
			},
		},
	})
	if err != nil {
		t.Fatalf("SaveScript replace: %v", err)
	}
	if res3.NormalizedScript == nil || res3.NormalizedScript.Title != "Replaced Ep" || len(res3.NormalizedScript.Scenes) != 1 || res3.NormalizedScript.Scenes[0].Code != "S09" {
		t.Fatalf("expected full replacement when MergeScenes=false, got %+v", res3.NormalizedScript)
	}
	if len(res3.NormalizedScript.Characters) != 1 || res3.NormalizedScript.Characters[0] != "Solo" {
		t.Fatalf("expected replaced characters [Solo], got %v", res3.NormalizedScript.Characters)
	}
}

func TestWaitForQueueJobScanExceedsDefaultListLimit(t *testing.T) {
	ctx := context.Background()
	svc, db, _ := newTier123TestService(t, true, func(cfg *config.StudioConfig) {
		cfg.DefaultListLimit = 3
		cfg.WorkflowPlanJobScanLimit = 2
		cfg.QueueWaitMaxDuration = 150 * time.Millisecond
		cfg.QueueWaitPollInterval = 40 * time.Millisecond
	})
	repo := sqlite.NewStudioRepository(db)

	projDetail, err := svc.CreateProject(ctx, contracts.StudioProjectCreatePayload{
		Title: "WaitForQueue Scan Limit Demo",
	})
	if err != nil {
		t.Fatalf("CreateProject: %v", err)
	}
	projID := projDetail.Project.ID
	epID := projDetail.ActiveEpisode.Episode.ID

	baseTime := int64(1700000000000)
	statuses := []domainstudio.JobStatus{
		// Oldest jobs sit past DefaultListLimit=3 in DESC order.
		domainstudio.JobQueued,
		domainstudio.JobFailed,
		domainstudio.JobQueued,
		// Newest 3 jobs are all succeeded, so a 3-item scan would return AllDone=true prematurely.
		domainstudio.JobSucceeded,
		domainstudio.JobSucceeded,
		domainstudio.JobSucceeded,
	}
	var queuedJobs []domainstudio.Job
	for i, st := range statuses {
		created, jerr := repo.CreateJob(ctx, domainstudio.Job{
			ProjectID:      projID,
			EpisodeID:      epID,
			JobKind:        domainstudio.JobVideo,
			IdempotencyKey: fmt.Sprintf("wait-scan-job-%d", i),
			Status:         st,
			CreatedAt:      baseTime + int64(i)*1000,
		})
		if jerr != nil {
			t.Fatalf("CreateJob(%d): %v", i, jerr)
		}
		if st == domainstudio.JobQueued {
			queuedJobs = append(queuedJobs, created)
		}
	}

	// 1. WaitForQueue must see the queued and failed jobs beyond DefaultListLimit=3 and time out as still pending.
	res1, err := svc.WaitForQueue(ctx, contracts.StudioQueueWaitPayload{
		EpisodeID: epID,
	})
	if err != nil {
		t.Fatalf("WaitForQueue(1): %v", err)
	}
	if !res1.TimedOut || res1.AllDone || res1.PendingCount != 2 || res1.FailedCount != 1 || res1.SucceededCount != 3 || len(res1.Jobs) != 2 {
		t.Fatalf("unexpected WaitForQueue(1) result: %+v", res1)
	}

	selected, err := svc.WaitForQueue(ctx, contracts.StudioQueueWaitPayload{EpisodeID: epID, JobIDs: []string{queuedJobs[0].ID, queuedJobs[0].ID}})
	if err != nil || !selected.TimedOut || selected.PendingCount != 1 || len(selected.Jobs) != 1 || selected.Jobs[0].ID != queuedJobs[0].ID {
		t.Fatalf("old job: %+v, %v", selected, err)
	}
	if _, err := svc.WaitForQueue(ctx, contracts.StudioQueueWaitPayload{EpisodeID: epID, JobIDs: []string{"missing"}}); err == nil {
		t.Fatal("missing job reported complete")
	}

	// 2. Complete the older queued jobs and verify WaitForQueue observes all 6 jobs finished.
	for _, qj := range queuedJobs {
		qj.Status = domainstudio.JobSucceeded
		if _, uerr := repo.UpdateJob(ctx, qj); uerr != nil {
			t.Fatalf("UpdateJob(%s): %v", qj.ID, uerr)
		}
	}
	res2, err := svc.WaitForQueue(ctx, contracts.StudioQueueWaitPayload{
		EpisodeID: epID,
	})
	if err != nil {
		t.Fatalf("WaitForQueue(2): %v", err)
	}
	if res2.TimedOut || !res2.AllDone || res2.PendingCount != 0 || res2.FailedCount != 1 || res2.SucceededCount != 5 || len(res2.Jobs) != 2 {
		t.Fatalf("unexpected WaitForQueue(2) result: %+v", res2)
	}

	paused, err := repo.CreateJob(ctx, domainstudio.Job{
		ProjectID: projID, EpisodeID: epID, JobKind: domainstudio.JobVideo,
		IdempotencyKey: "wait-paused", Status: domainstudio.JobPaused, CreatedAt: baseTime - 1,
	})
	if err != nil {
		t.Fatal(err)
	}
	res3, err := svc.WaitForQueue(ctx, contracts.StudioQueueWaitPayload{JobIDs: []string{paused.ID}})
	if err != nil || res3.AllDone || res3.TimedOut || res3.PausedCount != 1 {
		t.Fatalf("paused job: %+v, %v", res3, err)
	}
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := svc.WaitForQueue(canceled, contracts.StudioQueueWaitPayload{EpisodeID: epID}); err == nil {
		t.Fatal("expected cancellation")
	}
}
