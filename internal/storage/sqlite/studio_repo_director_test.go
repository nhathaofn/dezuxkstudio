package sqlite

import (
	"context"
	"errors"
	"log/slog"
	"path/filepath"
	"testing"
	"time"

	"app/internal/apperr"
	domainstudio "app/internal/domain/studio"
)

func TestStudioRepository_DirectorPipelineRoundTripAndCorruptJSON(t *testing.T) {
	dir := t.TempDir()
	db, err := Open(context.Background(), Options{
		Path:          filepath.Join(dir, "director.db"),
		BackupDir:     filepath.Join(dir, "backups"),
		BackupsToKeep: 1,
		BusyTimeout:   time.Second,
		Logger:        slog.New(slog.DiscardHandler),
	})
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	repo := NewStudioRepository(db)
	ctx := context.Background()

	proj := domainstudio.Project{
		ID:                     "proj-dir-1",
		Slug:                   "director-film",
		Title:                  "Director Film",
		Genre:                  domainstudio.GenreDrama,
		ProductionMode:         domainstudio.ModeStoryboardI2V,
		AspectRatio:            "16:9",
		StylePrompt:            "Cinematic noir",
		RootDir:                filepath.Join(dir, "director-film"),
		ScriptLanguage:         "vi",
		DefaultImageResolution: "2K",
		DefaultVideoResolution: "1080p",
		DefaultVideoQuality:    domainstudio.VideoQualityPro,
		DefaultShotMode:        domainstudio.ShotModeR2V,
		AudioStrategy:          domainstudio.AudioStrategyTTSDub,
		NarratorVoiceProvider:  "openai",
		NarratorVoiceID:        "alloy",
		NarratorVoiceStyle:     "Calm documentary",
		StrictProjectConfig:    true,
		CreatedAt:              100,
		UpdatedAt:              100,
	}
	if _, err := repo.CreateProject(ctx, proj); err != nil {
		t.Fatalf("CreateProject: %v", err)
	}
	gotProj, err := repo.GetProject(ctx, proj.ID)
	if err != nil {
		t.Fatalf("GetProject: %v", err)
	}
	if gotProj.DefaultImageResolution != "2K" ||
		gotProj.DefaultVideoResolution != "1080p" ||
		gotProj.DefaultVideoQuality != domainstudio.VideoQualityPro ||
		gotProj.DefaultShotMode != domainstudio.ShotModeR2V ||
		gotProj.AudioStrategy != domainstudio.AudioStrategyTTSDub ||
		gotProj.NarratorVoiceProvider != "openai" ||
		gotProj.NarratorVoiceID != "alloy" ||
		gotProj.NarratorVoiceStyle != "Calm documentary" ||
		!gotProj.StrictProjectConfig {
		t.Fatalf("project round-trip mismatch: %+v", gotProj)
	}

	ep := domainstudio.Episode{
		ID:        "ep-dir-1",
		ProjectID: proj.ID,
		Code:      "ep01",
		Title:     "Ep 1",
		Stage:     domainstudio.StageScript,
		CreatedAt: 100,
		UpdatedAt: 100,
	}
	if _, err := repo.CreateEpisode(ctx, ep); err != nil {
		t.Fatalf("CreateEpisode: %v", err)
	}
	if err := repo.UpdateEpisodeFinalExport(ctx, ep.ID, filepath.Join(dir, "final.mp4"), "asset-final-1", string(domainstudio.FinalVideoSourceEditor), 5555); err != nil {
		t.Fatalf("UpdateEpisodeFinalExport: %v", err)
	}
	gotEp, err := repo.GetEpisode(ctx, ep.ID)
	if err != nil {
		t.Fatalf("GetEpisode: %v", err)
	}
	if gotEp.FinalVideoPath != filepath.Join(dir, "final.mp4") ||
		gotEp.FinalVideoAssetID != "asset-final-1" ||
		gotEp.FinalVideoExportedAt != 5555 ||
		gotEp.FinalVideoSource != string(domainstudio.FinalVideoSourceEditor) {
		t.Fatalf("episode final export round-trip mismatch: %+v", gotEp)
	}

	asset := domainstudio.AssetEntry{
		ID:        "asset-dir-1",
		ProjectID: proj.ID,
		Kind:      domainstudio.AssetCharacter,
		Name:      "An",
		CodeTag:   "@An",
		Prompt:    "character sheet prompt",
		ReferenceProfile: &domainstudio.AssetReferenceProfile{
			SheetLayout:      "character_composite_1sheet",
			IdentityAnchors:  "scar on eyebrow, dark raincoat",
			FaceDetails:      "sharp jaw, tired eyes",
			OutfitDetails:    "black waterproof trench coat",
			ReferenceCallout: "Courier An in dark raincoat",
			NegativeRules:    []string{"no text", "no labels"},
		},
		UpdatedAt: 100,
	}
	if _, err := repo.UpsertAsset(ctx, asset); err != nil {
		t.Fatalf("UpsertAsset: %v", err)
	}
	gotAsset, err := repo.GetAsset(ctx, asset.ID)
	if err != nil {
		t.Fatalf("GetAsset: %v", err)
	}
	if gotAsset.ReferenceProfile == nil ||
		gotAsset.ReferenceProfile.SheetLayout != "character_composite_1sheet" ||
		gotAsset.ReferenceProfile.IdentityAnchors != "scar on eyebrow, dark raincoat" ||
		gotAsset.ReferenceProfile.ReferenceCallout != "Courier An in dark raincoat" {
		t.Fatalf("asset ReferenceProfile round-trip mismatch: %+v", gotAsset.ReferenceProfile)
	}

	shot := domainstudio.Shot{
		ID:            "shot-dir-1",
		EpisodeID:     ep.ID,
		SceneCode:     "S01",
		Seq:           1,
		ShotMode:      domainstudio.ShotModeSingle,
		DurationSec:   5,
		NarrationText: "Midnight rain falls across the alley.",
		NarrationKind: domainstudio.NarrationKindCommentary,
		NarrationTone: "hushed reflective",
		DirectorNotes: &domainstudio.DirectorNotes{
			ShotSize:        "medium close-up",
			CameraAngle:     "low angle",
			CameraMovement:  "slow dolly in",
			LightingMood:    "neon rim light",
			ColorPalette:    "teal and amber",
			ActingDirection: "looks over shoulder hesitantly",
			TransitionOut:   "hard cut",
			ContinuityNotes: "wet raincoat collar stays up",
		},
		QCWaived:  true,
		Status:    domainstudio.ShotPending,
		UpdatedAt: 100,
	}
	if _, err := repo.UpsertShot(ctx, shot); err != nil {
		t.Fatalf("UpsertShot: %v", err)
	}
	gotShot, err := repo.GetShot(ctx, shot.ID)
	if err != nil {
		t.Fatalf("GetShot: %v", err)
	}
	if gotShot.NarrationKind != domainstudio.NarrationKindCommentary ||
		gotShot.NarrationTone != "hushed reflective" ||
		!gotShot.QCWaived ||
		gotShot.DirectorNotes == nil ||
		gotShot.DirectorNotes.CameraMovement != "slow dolly in" ||
		gotShot.DirectorNotes.ContinuityNotes != "wet raincoat collar stays up" {
		t.Fatalf("shot director fields round-trip mismatch: %+v %+v", gotShot, gotShot.DirectorNotes)
	}

	// Corrupt reference_profile_json must surface CodeIntegrity.
	if _, err := db.sql.Exec(`UPDATE studio_assets SET reference_profile_json = '{bad-json' WHERE id = ?`, asset.ID); err != nil {
		t.Fatal(err)
	}
	_, err = repo.GetAsset(ctx, asset.ID)
	var appErr *apperr.Error
	if !errors.As(err, &appErr) || appErr.Code != apperr.CodeIntegrity {
		t.Fatalf("expected CodeIntegrity for corrupt reference_profile_json, got %v", err)
	}

	// Corrupt director_notes_json must surface CodeIntegrity.
	if _, err := db.sql.Exec(`UPDATE studio_shots SET director_notes_json = '{bad-json' WHERE id = ?`, shot.ID); err != nil {
		t.Fatal(err)
	}
	_, err = repo.GetShot(ctx, shot.ID)
	appErr = nil
	if !errors.As(err, &appErr) || appErr.Code != apperr.CodeIntegrity {
		t.Fatalf("expected CodeIntegrity for corrupt director_notes_json, got %v", err)
	}
}
