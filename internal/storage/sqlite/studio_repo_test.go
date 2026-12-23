package sqlite

import (
	"context"
	"log/slog"
	"path/filepath"
	"testing"
	"time"

	"app/internal/apperr"
	"app/internal/config"
	"app/internal/domain/studio"
)

func openTestStudioDB(t *testing.T) *DB {
	t.Helper()
	dir := t.TempDir()
	db, err := Open(context.Background(), Options{
		Path:          filepath.Join(dir, "studio.db"),
		BackupDir:     filepath.Join(dir, "backups"),
		BackupsToKeep: 2,
		BusyTimeout:   time.Second,
		Logger:        slog.New(slog.DiscardHandler),
	})
	if err != nil {
		t.Fatalf("open test db: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db
}

func TestStudioRepositoryCRUDAndCascade(t *testing.T) {
	ctx := context.Background()
	db := openTestStudioDB(t)
	repo := NewStudioRepository(db)

	proj, err := repo.CreateProject(ctx, studio.Project{
		Title:          "Cánh Đồng Mây",
		Genre:          studio.GenreNarration,
		ProductionMode: studio.ModeStoryboardI2V,
		AspectRatio:    "16:9",
		StylePrompt:    "cinematic watercolor",
	})
	if err != nil {
		t.Fatalf("CreateProject: %v", err)
	}
	if proj.Slug != "canh-dong-may" {
		t.Fatalf("unexpected slug: %q", proj.Slug)
	}

	gotBySlug, err := repo.GetProject(ctx, "canh-dong-may")
	if err != nil || gotBySlug.ID != proj.ID {
		t.Fatalf("GetProject by slug: %+v err=%v", gotBySlug, err)
	}

	// Duplicate slug fails with conflict
	if _, err := repo.CreateProject(ctx, studio.Project{Title: "Cánh Đồng Mây"}); !apperr.IsCode(err, apperr.CodeConflict) {
		t.Fatalf("expected duplicate slug CodeConflict, got %v", err)
	}

	// Foreign key violation maps to CodeNotFound (never CodeConflict)
	if _, err := repo.CreateEpisode(ctx, studio.Episode{ProjectID: "missing-proj", Code: "ep01"}); !apperr.IsCode(err, apperr.CodeNotFound) {
		t.Fatalf("expected missing project FK CodeNotFound, got %v", err)
	}

	ep, err := repo.CreateEpisode(ctx, studio.Episode{
		ProjectID: proj.ID,
		Code:      "ep01",
		Title:     "Tập 1",
	})
	if err != nil {
		t.Fatalf("CreateEpisode: %v", err)
	}
	if _, err := repo.CreateEpisode(ctx, studio.Episode{ProjectID: proj.ID, Code: "ep01"}); !apperr.IsCode(err, apperr.CodeConflict) {
		t.Fatalf("expected duplicate episode CodeConflict, got %v", err)
	}

	asset, err := repo.UpsertAsset(ctx, studio.AssetEntry{
		ProjectID:   proj.ID,
		Kind:        studio.AssetCharacter,
		Name:        "Minh",
		CodeTag:     "@Minh",
		Description: "Young traveler",
		Prompt:      "character turnaround sheet",
	})
	if err != nil {
		t.Fatalf("UpsertAsset: %v", err)
	}
	// Upsert same code_tag without ID updates the existing row
	asset2, err := repo.UpsertAsset(ctx, studio.AssetEntry{
		ProjectID:   proj.ID,
		Kind:        studio.AssetCharacter,
		Name:        "Minh",
		CodeTag:     "@Minh",
		Description: "Updated description",
		Prompt:      "updated turnaround",
	})
	if err != nil || asset2.ID != asset.ID || asset2.Description != "Updated description" {
		t.Fatalf("UpsertAsset update by tag failed: %+v err=%v", asset2, err)
	}

	shots, err := repo.ReplaceShots(ctx, ep.ID, []studio.Shot{
		{
			SceneCode:     "S01",
			Title:         "Opening",
			DurationSec:   5,
			ImagePrompt:   "@Minh standing on hill",
			VideoPrompt:   "slow push in",
			NarrationText: "Chuyện bắt đầu từ sáng sớm.",
			RefAssetTags:  []string{"@Minh"},
			Dialogues:     []studio.DialogueLine{{Speaker: "Minh", Line: "Đi thôi"}},
		},
		{
			SceneCode:   "S01",
			Title:       "Depart",
			DurationSec: 6,
			ImagePrompt: "train leaving station",
		},
	})
	if err != nil {
		t.Fatalf("ReplaceShots: %v", err)
	}
	if len(shots) != 2 || shots[0].Seq != 1 || shots[1].Seq != 2 {
		t.Fatalf("unexpected shots after ReplaceShots: %+v", shots)
	}

	// ReorderShots rejects duplicate and partial IDs
	if _, err := repo.ReorderShots(ctx, ep.ID, []string{shots[0].ID, shots[0].ID}); !apperr.IsCode(err, apperr.CodeValidation) {
		t.Fatalf("expected duplicate shotIDs CodeValidation, got %v", err)
	}
	if _, err := repo.ReorderShots(ctx, ep.ID, []string{shots[0].ID}); !apperr.IsCode(err, apperr.CodeValidation) {
		t.Fatalf("expected partial shotIDs CodeValidation, got %v", err)
	}
	if _, err := repo.ReorderShots(ctx, ep.ID, []string{shots[0].ID, "missing"}); !apperr.IsCode(err, apperr.CodeNotFound) {
		t.Fatalf("expected unknown shotID CodeNotFound, got %v", err)
	}

	reordered, err := repo.ReorderShots(ctx, ep.ID, []string{shots[1].ID, shots[0].ID})
	if err != nil {
		t.Fatalf("ReorderShots: %v", err)
	}
	if reordered[0].ID != shots[1].ID || reordered[0].Seq != 1 || reordered[1].Seq != 2 {
		t.Fatalf("unexpected shot order: %+v", reordered)
	}

	// DeleteShot removes shot and renumbers remaining shots sequentially 1..N
	if err := repo.DeleteShot(ctx, shots[1].ID); err != nil {
		t.Fatalf("DeleteShot: %v", err)
	}
	if err := repo.DeleteShot(ctx, "missing-shot"); !apperr.IsCode(err, apperr.CodeNotFound) {
		t.Fatalf("expected DeleteShot missing CodeNotFound, got %v", err)
	}
	afterDel, err := repo.ListShots(ctx, ep.ID)
	if err != nil || len(afterDel) != 1 || afterDel[0].ID != shots[0].ID || afterDel[0].Seq != 1 {
		t.Fatalf("expected remaining shot renumbered to Seq=1, got %+v err=%v", afterDel, err)
	}

	// Corrupt JSON in studio_shots surfaces CodeIntegrity instead of silent empty slice
	if _, err := db.sql.ExecContext(ctx, `UPDATE studio_shots SET dialogue_json = '{corrupt' WHERE id = ?`, shots[0].ID); err != nil {
		t.Fatalf("inject corrupt shot json: %v", err)
	}
	if _, err := repo.GetShot(ctx, shots[0].ID); !apperr.IsCode(err, apperr.CodeIntegrity) {
		t.Fatalf("expected CodeIntegrity on corrupt shot dialogue_json, got %v", err)
	}

	// Cascade delete removes episodes, assets, and shots
	if err := repo.DeleteProject(ctx, proj.ID); err != nil {
		t.Fatalf("DeleteProject: %v", err)
	}
	if eps, _ := repo.ListEpisodes(ctx, proj.ID); len(eps) != 0 {
		t.Fatalf("expected episodes deleted on cascade, got %d", len(eps))
	}
	if shs, _ := repo.ListShots(ctx, ep.ID); len(shs) != 0 {
		t.Fatalf("expected shots deleted on cascade, got %d", len(shs))
	}
	if asts, _ := repo.ListAssets(ctx, proj.ID); len(asts) != 0 {
		t.Fatalf("expected assets deleted on cascade, got %d", len(asts))
	}
}

func TestStudioPhase2JobsBillingVersionsQC(t *testing.T) {
	ctx := context.Background()
	db := openTestStudioDB(t)
	customCfg := config.Default(config.ModeDesktop).Studio
	customCfg.MaxShotDurationSec = 120
	repo := NewStudioRepository(db, WithStudioConfig(customCfg))

	var schemaVer int
	if err := db.sql.QueryRowContext(ctx, `SELECT COALESCE(MAX(version), 0) FROM _schema_migrations`).Scan(&schemaVer); err != nil || schemaVer < 24 {
		t.Fatalf("schema version = %d, err = %v, want >= 24", schemaVer, err)
	}

	proj, err := repo.CreateProject(ctx, studio.Project{Title: "Phase2 Film"})
	if err != nil {
		t.Fatalf("CreateProject: %v", err)
	}
	ep, err := repo.CreateEpisode(ctx, studio.Episode{ProjectID: proj.ID, Code: "ep01"})
	if err != nil {
		t.Fatalf("CreateEpisode: %v", err)
	}

	// Custom MaxShotDurationSec=120 respected by UpsertShot and shot seed persists cleanly
	seedVal := 424242
	upShot, err := repo.UpsertShot(ctx, studio.Shot{EpisodeID: ep.ID, Title: "Long Take", DurationSec: 95, Seed: &seedVal})
	if err != nil {
		t.Fatalf("UpsertShot 95s with MaxShotDurationSec=120 failed: %v", err)
	}
	gotShot, err := repo.GetShot(ctx, upShot.ID)
	if err != nil || gotShot.Seed == nil || *gotShot.Seed != seedVal {
		t.Fatalf("expected persisted shot Seed=%d, got %+v err=%v", seedVal, gotShot.Seed, err)
	}

	// FK violation on CreateJob maps to CodeNotFound
	if _, err := repo.CreateJob(ctx, studio.Job{
		ProjectID:      "missing-project",
		JobKind:        studio.JobVideo,
		IdempotencyKey: "fk-fail",
	}); !apperr.IsCode(err, apperr.CodeNotFound) {
		t.Fatalf("expected CreateJob missing project CodeNotFound, got %v", err)
	}

	// Queue lifecycle + idempotency + crash recovery lookup + pause/resume preserving provider_job_id
	j1, err := repo.CreateJob(ctx, studio.Job{
		ProjectID:      proj.ID,
		EpisodeID:      ep.ID,
		ShotID:         "shot-1",
		JobKind:        studio.JobVideo,
		ProviderID:     "kling",
		ModelRef:       "kling:kling-v2",
		IdempotencyKey: "ep01-shot1-v1",
		EstimatedUSD:   0.35,
	})
	if err != nil {
		t.Fatalf("CreateJob: %v", err)
	}
	if _, err := repo.CreateJob(ctx, studio.Job{
		ProjectID:      proj.ID,
		JobKind:        studio.JobVideo,
		IdempotencyKey: "ep01-shot1-v1",
	}); !apperr.IsCode(err, apperr.CodeConflict) {
		t.Fatalf("expected duplicate idempotency_key CodeConflict, got %v", err)
	}

	claimed, ok, err := repo.ClaimNextQueuedJob(ctx, 1000)
	if err != nil || !ok || claimed.ID != j1.ID || claimed.Status != studio.JobSubmitted || claimed.Attempts != 1 {
		t.Fatalf("ClaimNextQueuedJob = %+v ok=%v err=%v", claimed, ok, err)
	}
	if _, ok2, _ := repo.ClaimNextQueuedJob(ctx, 1001); ok2 {
		t.Fatal("expected no second claim for already claimed job")
	}

	sub, err := repo.SetJobProviderSubmission(ctx, j1.ID, "remote-123", `{"protocol":"kling-video"}`, studio.JobPolling, 2000)
	if err != nil || sub.ProviderJobID != "remote-123" || sub.Status != studio.JobPolling {
		t.Fatalf("SetJobProviderSubmission = %+v err=%v", sub, err)
	}

	rec, err := repo.ListRecoverableJobs(ctx)
	if err != nil || len(rec) != 1 || rec[0].ProviderJobID != "remote-123" {
		t.Fatalf("ListRecoverableJobs = %+v err=%v", rec, err)
	}

	if paused, err := repo.PauseEpisodeJobs(ctx, proj.ID, ep.ID); err != nil || paused != 1 {
		t.Fatalf("PauseEpisodeJobs = %d err=%v", paused, err)
	}
	if resumed, err := repo.ResumeEpisodeJobs(ctx, proj.ID, ep.ID); err != nil || resumed != 1 {
		t.Fatalf("ResumeEpisodeJobs = %d err=%v", resumed, err)
	}
	afterResume, _ := repo.GetJob(ctx, j1.ID)
	if afterResume.Status != studio.JobPolling || afterResume.ProviderJobID != "remote-123" {
		t.Fatalf("resumed job with provider_job_id must return to polling without losing handle: %+v", afterResume)
	}

	pollClaim, ok, err := repo.ClaimNextPollJob(ctx, afterResume.NextPollAt+1, 0)
	if err != nil || !ok || pollClaim.ID != j1.ID {
		t.Fatalf("ClaimNextPollJob = %+v ok=%v err=%v", pollClaim, ok, err)
	}

	// CancelJob preserves already-succeeded jobs atomically without clobbering OutputPath
	jDone := pollClaim
	jDone.Status = studio.JobSucceeded
	jDone.OutputPath = "/tmp/final.mp4"
	if _, err := repo.UpdateJob(ctx, jDone); err != nil {
		t.Fatalf("UpdateJob succeeded: %v", err)
	}
	afterCancel, err := repo.CancelJob(ctx, j1.ID)
	if err != nil || afterCancel.Status != studio.JobSucceeded || afterCancel.OutputPath != "/tmp/final.mp4" {
		t.Fatalf("CancelJob on succeeded job must preserve output: %+v err=%v", afterCancel, err)
	}

	// Pricing lookup specificity, Gemini 022 seeds, UpsertPricing case normalization + persisted ID + $0.00 rate
	for _, geminiID := range []string{"gemini-aistudio", "gemini-vertex"} {
		gp, gok, gerr := repo.ResolveUnitPrice(ctx, geminiID, "veo-2.0", "video", "second")
		if gerr != nil || !gok || gp.UnitPriceUSD != 0.15 {
			t.Fatalf("ResolveUnitPrice(%s) = %+v ok=%v err=%v", geminiID, gp, gok, gerr)
		}
	}
	pInserted, err := repo.UpsertPricing(ctx, studio.PricingEntry{
		ID:           "custom-price-id-1",
		ProviderID:   "  OpenAI ",
		ModelID:      " free-preview ",
		Capability:   " IMAGE ",
		Unit:         " IMAGE ",
		UnitPriceUSD: 0.02,
	})
	if err != nil || pInserted.ProviderID != "openai" || pInserted.Capability != "image" {
		t.Fatalf("UpsertPricing initial: %+v err=%v", pInserted, err)
	}
	pUpdated, err := repo.UpsertPricing(ctx, studio.PricingEntry{
		ID:           "different-caller-id",
		ProviderID:   "openai",
		ModelID:      "free-preview",
		Capability:   "image",
		Unit:         "image",
		UnitPriceUSD: 0.0,
	})
	if err != nil || pUpdated.ID != "custom-price-id-1" || pUpdated.UnitPriceUSD != 0.0 {
		t.Fatalf("UpsertPricing conflict must return persisted ID and allow $0.00: %+v err=%v", pUpdated, err)
	}
	freeLookup, fok, ferr := repo.ResolveUnitPrice(ctx, "openai", "free-preview", "image", "image")
	if ferr != nil || !fok || freeLookup.UnitPriceUSD != 0.0 {
		t.Fatalf("ResolveUnitPrice($0) = %+v ok=%v err=%v", freeLookup, fok, ferr)
	}

	price, ok, err := repo.ResolveUnitPrice(ctx, "openai", "sora-2", "video", "second")
	if err != nil || !ok || price.UnitPriceUSD != 0.10 {
		t.Fatalf("ResolveUnitPrice exact = %+v ok=%v err=%v", price, ok, err)
	}
	wildPrice, ok, err := repo.ResolveUnitPrice(ctx, "custom:1", "unknown-model", "image", "image")
	if err != nil || !ok || wildPrice.UnitPriceUSD != 0.04 {
		t.Fatalf("ResolveUnitPrice wildcard = %+v ok=%v err=%v", wildPrice, ok, err)
	}
	if _, err := repo.RecordCost(ctx, studio.CostLedgerEntry{
		ProjectID: proj.ID, EpisodeID: ep.ID, JobID: j1.ID,
		ProviderID: "openai", ModelID: "sora-2", Capability: "video",
		Operation: "generate_video", OutputUnits: 5, Unit: "second",
		EstimatedUSD: 0.50, ActualUSD: 0.50,
	}); err != nil {
		t.Fatalf("RecordCost: %v", err)
	}
	sum, err := repo.SummarizeCosts(ctx, proj.ID, ep.ID)
	if err != nil || sum.ActualTotalUSD != 0.50 || sum.EntryCount != 1 {
		t.Fatalf("SummarizeCosts = %+v err=%v", sum, err)
	}

	// Media versions atomic selection, media_asset_id persistence/backfill & QC link
	seed1, seed2 := 42, 99
	v1, err := repo.CreateMediaVersion(ctx, studio.MediaVersion{
		ProjectID: proj.ID, EpisodeID: ep.ID, TargetKind: studio.TargetKeyframe, TargetID: "shot-1",
		MediaPath: "/tmp/k1.png", MediaAssetID: "asset-k1", Seed: &seed1, IsSelected: true,
	})
	if err != nil || v1.VersionNum != 1 || !v1.IsSelected || v1.MediaAssetID != "asset-k1" {
		t.Fatalf("CreateMediaVersion v1 = %+v err=%v", v1, err)
	}
	v2, err := repo.CreateMediaVersion(ctx, studio.MediaVersion{
		ProjectID: proj.ID, EpisodeID: ep.ID, TargetKind: studio.TargetKeyframe, TargetID: "shot-1",
		MediaPath: "/tmp/k2.png", Seed: &seed2, IsSelected: false,
	})
	if err != nil || v2.VersionNum != 2 || v2.IsSelected || v2.MediaAssetID != "" {
		t.Fatalf("CreateMediaVersion v2 = %+v err=%v", v2, err)
	}
	if err := repo.UpdateMediaVersionAssetID(ctx, v2.ID, "asset-k2"); err != nil {
		t.Fatalf("UpdateMediaVersionAssetID: %v", err)
	}
	if err := repo.UpdateMediaVersionAssetID(ctx, "missing-ver", "asset-x"); !apperr.IsCode(err, apperr.CodeNotFound) {
		t.Fatalf("expected UpdateMediaVersionAssetID missing CodeNotFound, got %v", err)
	}
	if _, err := repo.SelectMediaVersion(ctx, v2.ID); err != nil {
		t.Fatalf("SelectMediaVersion: %v", err)
	}
	vers, _ := repo.ListMediaVersions(ctx, studio.TargetKeyframe, "shot-1")
	if len(vers) != 2 || !vers[0].IsSelected || vers[0].ID != v2.ID || vers[0].MediaAssetID != "asset-k2" || vers[1].IsSelected {
		t.Fatalf("expected v2 selected exclusively with media_asset_id, got %+v", vers)
	}

	// CreateQCReport with missing MediaVersionID rolls back atomically with CodeNotFound
	if _, err := repo.CreateQCReport(ctx, studio.QCReport{
		ProjectID: proj.ID, EpisodeID: ep.ID, TargetKind: studio.TargetKeyframe, TargetID: "shot-1",
		MediaVersionID: "missing-version", MediaPath: "/tmp/k2.png", Verdict: studio.QCPass,
	}); !apperr.IsCode(err, apperr.CodeNotFound) {
		t.Fatalf("expected missing MediaVersionID CodeNotFound, got %v", err)
	}

	rep, err := repo.CreateQCReport(ctx, studio.QCReport{
		ProjectID: proj.ID, EpisodeID: ep.ID, TargetKind: studio.TargetKeyframe, TargetID: "shot-1",
		MediaVersionID: v2.ID, MediaPath: "/tmp/k2.png", Verdict: studio.QCPass, OverallScore: 9.2,
		Issues:       []studio.QCIssue{{Severity: "info", Category: "technical", Message: "crisp"}},
		SampleFrames: []string{"/tmp/f1.png"},
	})
	if err != nil || rep.ID == "" {
		t.Fatalf("CreateQCReport: %v", err)
	}
	v2After, _ := repo.GetMediaVersion(ctx, v2.ID)
	if v2After.QCStatus != studio.QCPass {
		t.Fatalf("expected version qc_status updated to pass, got %q", v2After.QCStatus)
	}

	// Corrupt QC JSON surfaces CodeIntegrity
	if _, err := db.sql.ExecContext(ctx, `UPDATE studio_qc_reports SET issues_json = '{bad' WHERE id = ?`, rep.ID); err != nil {
		t.Fatalf("inject corrupt qc json: %v", err)
	}
	if _, err := repo.GetLatestQCReport(ctx, studio.TargetKeyframe, "shot-1"); !apperr.IsCode(err, apperr.CodeIntegrity) {
		t.Fatalf("expected CodeIntegrity on corrupt qc report JSON, got %v", err)
	}

	// P0-4 CAS guard: UpdateJob must NOT overwrite JobPaused/JobCanceled, while TransitionJobControl can.
	pausedJob, err := repo.CreateJob(ctx, studio.Job{
		ProjectID:      proj.ID,
		EpisodeID:      ep.ID,
		JobKind:        studio.JobImage,
		IdempotencyKey: "cas-guard-job-1",
	})
	if err != nil {
		t.Fatal(err)
	}
	pausedJob.Status = studio.JobPaused
	pausedJob, err = repo.TransitionJobControl(ctx, pausedJob)
	if err != nil || pausedJob.Status != studio.JobPaused {
		t.Fatalf("TransitionJobControl to paused failed: %+v err=%v", pausedJob, err)
	}
	overwriteAttempt := pausedJob
	overwriteAttempt.Status = studio.JobSucceeded
	overwriteAttempt.OutputPath = "/tmp/raced.png"
	afterCAS, err := repo.UpdateJob(ctx, overwriteAttempt)
	if err != nil || afterCAS.Status != studio.JobPaused {
		t.Fatalf("expected UpdateJob CAS guard to preserve JobPaused, got %+v err=%v", afterCAS, err)
	}
	// Force a newer progress snapshot even on a coarse system clock.
	if _, err = db.sql.ExecContext(ctx, "UPDATE studio_jobs SET updated_at=updated_at+1, progress=42 WHERE id=?", pausedJob.ID); err != nil {
		t.Fatal(err)
	}
	overwriteAttempt.Status = studio.JobQueued
	resumedCAS, err := repo.TransitionJobControl(ctx, overwriteAttempt)
	if err != nil || resumedCAS.Status != studio.JobQueued {
		t.Fatalf("expected TransitionJobControl to resume out of paused, got %+v err=%v", resumedCAS, err)
	}
	if resumedCAS.Progress != 42 {
		t.Fatal("lost progress on resume")
	}
	stale := resumedCAS
	resumedCAS.Status = studio.JobSucceeded
	if _, err = repo.UpdateJob(ctx, resumedCAS); err != nil {
		t.Fatal(err)
	}
	stale.Status = studio.JobPaused
	if _, err = repo.TransitionJobControl(ctx, stale); !apperr.IsCode(err, apperr.CodeConflict) {
		t.Errorf("stale pause replaced success: %v", err)
	}
	if got, e := repo.GetJob(ctx, stale.ID); e != nil || got.Status != studio.JobSucceeded {
		t.Error(got.Status, e)
	}
}
