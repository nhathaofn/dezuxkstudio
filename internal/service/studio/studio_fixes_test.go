package studio_test

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"app/internal/apperr"
	"app/internal/config"
	"app/internal/contracts"
	domainmedia "app/internal/domain/mediagen"
	domainstudio "app/internal/domain/studio"
	"app/internal/service/media"
	studiosvc "app/internal/service/studio"
	"app/internal/storage/sqlite"
)

type fixesMediaRegistrar struct {
	mu      sync.Mutex
	seq     int
	records []media.RegisterAssetParams
}

func (r *fixesMediaRegistrar) RegisterAsset(_ context.Context, params media.RegisterAssetParams) (*contracts.MediaAssetItem, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.seq++
	r.records = append(r.records, params)
	return &contracts.MediaAssetItem{
		ID:       fmt.Sprintf("reg-%s-%d", params.Kind, r.seq),
		Kind:     params.Kind,
		FilePath: params.FilePath,
	}, nil
}

func (r *fixesMediaRegistrar) AddAllowedRoot(string) {}

type fixesVideoDriver struct {
	mu       sync.Mutex
	outDir   string
	requests []domainmedia.VideoRequest
}

func (d *fixesVideoDriver) SubmitVideoJob(_ context.Context, req domainmedia.VideoRequest) (domainmedia.VideoSubmitToken, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.requests = append(d.requests, req)
	return domainmedia.VideoSubmitToken{
		ProviderJobID: fmt.Sprintf("vid-job-%d", len(d.requests)),
		OutputDir:     req.OutputDir,
	}, nil
}

func (d *fixesVideoDriver) PollVideoJobOnce(_ context.Context, tok domainmedia.VideoSubmitToken) (domainmedia.VideoPollStatus, error) {
	p := filepath.Join(d.outDir, tok.ProviderJobID+".mp4")
	_ = os.WriteFile(p, []byte("MP4"), 0o600)
	return domainmedia.VideoPollStatus{
		Done: true,
		Result: domainmedia.Result{
			Path:     p,
			Duration: 5,
		},
	}, nil
}

type fixesWorkflow struct {
	mu            sync.Mutex
	outDir        string
	svc           *studiosvc.Service
	ttsInputs     []contracts.TTSGenerateInput
	concatIn      *contracts.VideoConcatBasicInput
	maskIn        *contracts.MaskEditInput
	usageMetaSeen []domainmedia.UsageMeta
}

func (w *fixesWorkflow) RunNode(ctx context.Context, nodeType string, raw json.RawMessage) (any, error) {
	meta := domainmedia.UsageMetaFromContext(ctx)
	w.mu.Lock()
	if meta.JobID != "" {
		w.usageMetaSeen = append(w.usageMetaSeen, meta)
	}
	w.mu.Unlock()

	if w.svc != nil && meta.JobID != "" && (nodeType == contracts.NodeTypeImageGenerate ||
		nodeType == contracts.NodeTypeVideoGenerate ||
		nodeType == contracts.NodeTypeTTSGenerate ||
		nodeType == contracts.NodeTypeTTSDubMux ||
		nodeType == contracts.NodeTypeLipSyncGenerate ||
		nodeType == contracts.NodeTypeMaskEdit) {
		w.svc.HandleMediaUsage(ctx, domainmedia.UsageEvent{
			ProjectID:    meta.ProjectID,
			EpisodeID:    meta.EpisodeID,
			ShotID:       meta.ShotID,
			JobID:        meta.JobID,
			ProviderID:   "mock",
			ModelID:      "mock-model",
			Capability:   "media",
			Operation:    meta.Operation,
			ActualUSD:    0.125,
			EstimatedUSD: 0.125,
		})
	}

	switch nodeType {
	case contracts.NodeTypeImageGenerate:
		var in contracts.ImageGenerateInput
		_ = json.Unmarshal(raw, &in)
		outDir := in.OutputDir
		if outDir == "" {
			outDir = w.outDir
		}
		_ = os.MkdirAll(outDir, 0o750)
		p := filepath.Join(outDir, fmt.Sprintf("img_%d.png", time.Now().UnixNano()))
		_ = os.WriteFile(p, []byte("PNG"), 0o600)
		return contracts.ImageGenerateOutput{Path: p, MimeType: "image/png", AssetID: "node-img-asset"}, nil

	case contracts.NodeTypeVideoGenerate:
		var in contracts.VideoGenerateInput
		_ = json.Unmarshal(raw, &in)
		outDir := in.OutputDir
		if outDir == "" {
			outDir = w.outDir
		}
		_ = os.MkdirAll(outDir, 0o750)
		p := filepath.Join(outDir, fmt.Sprintf("vid_%d.mp4", time.Now().UnixNano()))
		_ = os.WriteFile(p, []byte("MP4"), 0o600)
		return contracts.VideoGenerateOutput{Path: p, MimeType: "video/mp4", Duration: 5}, nil

	case contracts.NodeTypeTTSGenerate:
		var in contracts.TTSGenerateInput
		_ = json.Unmarshal(raw, &in)
		w.mu.Lock()
		w.ttsInputs = append(w.ttsInputs, in)
		idx := len(w.ttsInputs)
		w.mu.Unlock()
		outDir := in.OutputDir
		if outDir == "" {
			outDir = w.outDir
		}
		_ = os.MkdirAll(outDir, 0o750)
		p := filepath.Join(outDir, fmt.Sprintf("tts_%d.wav", idx))
		_ = os.WriteFile(p, []byte("WAV"), 0o600)
		return contracts.TTSGenerateOutput{Path: p, MimeType: "audio/wav"}, nil

	case contracts.NodeTypeVideoConcatBasic:
		var in contracts.VideoConcatBasicInput
		_ = json.Unmarshal(raw, &in)
		w.mu.Lock()
		w.concatIn = &in
		w.mu.Unlock()
		p := filepath.Join(w.outDir, "final.mp4")
		_ = os.WriteFile(p, []byte("MP4"), 0o600)
		return contracts.VideoConcatBasicOutput{OutputPath: p, AssetID: "final-vid-asset", ClipCount: 2, DurationSec: 10}, nil

	case contracts.NodeTypeMaskEdit:
		var in contracts.MaskEditInput
		_ = json.Unmarshal(raw, &in)
		w.mu.Lock()
		w.maskIn = &in
		w.mu.Unlock()
		p := filepath.Join(w.outDir, "masked.png")
		_ = os.WriteFile(p, []byte("PNG"), 0o600)
		return contracts.MaskEditOutput{Path: p, AssetID: "mask-edited-asset"}, nil

	case contracts.NodeTypeGridSplit:
		var in contracts.GridSplitInput
		_ = json.Unmarshal(raw, &in)
		count := max(1, in.Rows*in.Cols)
		panels := make([]contracts.GridPanel, 0, count)
		for idx := 0; idx < count; idx++ {
			p := filepath.Join(w.outDir, fmt.Sprintf("panel_%d.png", idx+1))
			_ = os.WriteFile(p, []byte("PNG"), 0o600)
			panels = append(panels, contracts.GridPanel{
				Index:   idx + 1,
				Row:     idx / max(1, in.Cols),
				Col:     idx % max(1, in.Cols),
				Path:    p,
				AssetID: fmt.Sprintf("panel-asset-%d", idx+1),
			})
		}
		return contracts.GridSplitOutput{Panels: panels}, nil

	case contracts.NodeTypeExtractFrames:
		p := filepath.Join(w.outDir, "last_frame.png")
		_ = os.WriteFile(p, []byte("PNG"), 0o600)
		return contracts.ExtractFramesOutput{
			LastFramePath: p,
			Frames:        []contracts.ExtractedFrame{{Path: p, AssetID: "extracted-frame-asset"}},
		}, nil

	case contracts.NodeTypeTTSDubMux:
		p := filepath.Join(w.outDir, "dubbed.mp4")
		ap := filepath.Join(w.outDir, "dubbed.wav")
		_ = os.WriteFile(p, []byte("MP4"), 0o600)
		_ = os.WriteFile(ap, []byte("WAV"), 0o600)
		return contracts.TTSDubMuxOutput{Path: p, AudioPath: ap, AssetID: "dub-mux-asset", DurationSec: 5}, nil

	case contracts.NodeTypeLipSyncGenerate:
		p := filepath.Join(w.outDir, "lipsynced.mp4")
		_ = os.WriteFile(p, []byte("MP4"), 0o600)
		return contracts.LipSyncGenerateOutput{Path: p, AssetID: "lipsync-asset"}, nil

	case contracts.NodeTypeQCReview:
		return contracts.QCReviewOutput{Verdict: "pass", OverallScore: 9.2}, nil

	default:
		return map[string]any{}, nil
	}
}

func openFixesTestStudio(t *testing.T, autoApprove bool, turnPauseMs int) (context.Context, *studiosvc.Service, *sqlite.StudioRepository, *fixesWorkflow, *fixesMediaRegistrar, *fixesVideoDriver, *[]struct {
	name string
	data any
}, *[]int, string) {
	t.Helper()
	ctx := context.Background()
	tmp := t.TempDir()
	db, err := sqlite.Open(ctx, sqlite.Options{
		Path:          filepath.Join(tmp, "fixes.db"),
		BackupDir:     filepath.Join(tmp, "backups"),
		BackupsToKeep: 1,
		BusyTimeout:   time.Second,
		Logger:        slog.New(slog.DiscardHandler),
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })

	cfg := config.Default(config.ModeDesktop).Studio
	cfg.DramaTurnPauseMs = turnPauseMs
	cfg.QueuePollInterval = 10 * time.Millisecond

	repo := sqlite.NewStudioRepository(db, sqlite.WithStudioConfig(cfg))
	reg := &fixesMediaRegistrar{}
	vidDrv := &fixesVideoDriver{outDir: tmp}
	wf := &fixesWorkflow{outDir: tmp}
	var events []struct {
		name string
		data any
	}
	var eventsMu sync.Mutex
	var concatPauses []int

	svc := studiosvc.New(studiosvc.Options{
		Repo:       repo,
		Workflow:   wf,
		Media:      reg,
		VideoMedia: vidDrv,
		AudioConcat: func(_ context.Context, outDir string, items []studiosvc.AudioConcatItem, pauseMs int, prefix string) (string, error) {
			eventsMu.Lock()
			concatPauses = append(concatPauses, pauseMs)
			eventsMu.Unlock()
			if outDir == "" {
				outDir = tmp
			}
			_ = os.MkdirAll(outDir, 0o750)
			out := filepath.Join(outDir, fmt.Sprintf("%s_%d_joined.wav", prefix, len(items)))
			_ = os.WriteFile(out, []byte("WAV_JOINED"), 0o600)
			return out, nil
		},
		StudioConfig: cfg,
		ProjectsDir:  filepath.Join(tmp, "projects"),
		OnEvent: func(eventName string, data any) {
			eventsMu.Lock()
			events = append(events, struct {
				name string
				data any
			}{eventName, data})
			eventsMu.Unlock()
		},
		Logger: slog.New(slog.DiscardHandler),
	})
	wf.svc = svc
	_ = autoApprove
	return ctx, svc, repo, wf, reg, vidDrv, &events, &concatPauses, tmp
}

func TestStudioFixes_EnqueueVideosR2VSeedResolutionAndDramaAudio(t *testing.T) {
	ctx, svc, _, _, _, vidDrv, _, _, tmp := openFixesTestStudio(t, true, 200)
	projRes, err := svc.CreateProject(ctx, contracts.StudioProjectCreatePayload{
		Title:                  "Drama R2V",
		Genre:                  domainstudio.GenreDrama,
		ProductionMode:         domainstudio.ModeR2V,
		DefaultVideoModel:      "kling/v2",
		DefaultVideoResolution: "1080p",
		DefaultVideoQuality:    domainstudio.VideoQualityPro,
		AutoApproveBatches:     true,
	})
	if err != nil {
		t.Fatal(err)
	}
	epID := projRes.ActiveEpisode.Episode.ID

	heroImg := filepath.Join(tmp, "hero.png")
	kf2Img := filepath.Join(tmp, "kf2.png")
	_ = os.WriteFile(heroImg, []byte("PNG"), 0o600)
	_ = os.WriteFile(kf2Img, []byte("PNG"), 0o600)

	if _, err := svc.UpsertAsset(ctx, contracts.StudioAssetUpsertPayload{
		ProjectID: projRes.Project.ID, Kind: "character", Name: "Hero", CodeTag: "@Hero", PrimaryPath: heroImg,
	}); err != nil {
		t.Fatal(err)
	}
	seedVal := 4242
	if _, err := svc.UpsertShot(ctx, contracts.StudioShotUpsertPayload{
		EpisodeID:    epID,
		Title:        "Shot 1",
		RefAssetTags: []string{"@Hero"},
		VideoPrompt:  ptrStr("hero walks"),
		Seed:         &seedVal,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.UpsertShot(ctx, contracts.StudioShotUpsertPayload{
		EpisodeID:    epID,
		Title:        "Shot 2",
		ShotMode:     domainstudio.ShotModeR2V,
		KeyframePath: &kf2Img,
		VideoPrompt:  ptrStr("fallback r2v"),
	}); err != nil {
		t.Fatal(err)
	}

	// StrictProjectConfig (default true) blocks resolution mismatch against project config.
	if _, lockErr := svc.EnqueueBatch(ctx, contracts.StudioQueueEnqueuePayload{
		EpisodeID:  epID,
		Stage:      "generate_videos",
		Resolution: "480p",
		Force:      true,
	}); !apperr.IsCode(lockErr, apperr.CodeValidation) {
		t.Fatalf("expected StrictProjectConfig lock error on mismatched resolution, got %v", lockErr)
	}

	enq, err := svc.EnqueueBatch(ctx, contracts.StudioQueueEnqueuePayload{
		EpisodeID:  epID,
		Stage:      "generate_videos",
		Resolution: "1080p",
		Force:      true,
	})
	if err != nil || len(enq.Jobs) != 2 {
		t.Fatalf("EnqueueBatch(generate_videos) = %+v err=%v", enq, err)
	}
	for i := 0; i < 6; i++ {
		if !svc.StepQueueOnce(ctx) {
			break
		}
	}
	if len(vidDrv.requests) != 2 {
		t.Fatalf("expected 2 video submit requests, got %d", len(vidDrv.requests))
	}
	var r0, r1 domainmedia.VideoRequest
	var ok0, ok1 bool
	for _, req := range vidDrv.requests {
		if strings.Contains(req.Prompt, "hero walks") {
			r0, ok0 = req, true
		} else if strings.Contains(req.Prompt, "fallback r2v") {
			r1, ok1 = req, true
		}
	}
	if !ok0 || !r0.GenerateAudio || r0.Resolution != "1080p" || r0.QualityMode != "pro" || r0.Seed == nil || *r0.Seed != 4242 || len(r0.ReferenceImages) != 1 || r0.ReferenceImages[0] != heroImg {
		t.Fatalf("unexpected shot 1 R2V request: %+v", r0)
	}
	if !ok1 || !r1.GenerateAudio || r1.Resolution != "1080p" || r1.QualityMode != "pro" || len(r1.ReferenceImages) != 1 || r1.ReferenceImages[0] != kf2Img {
		t.Fatalf("unexpected shot 2 R2V keyframe fallback request: %+v", r1)
	}
}

func TestStudioFixes_MaskEditGridSplit3x3AndExtractFramesContinuity(t *testing.T) {
	ctx, svc, repo, _, _, _, events, _, tmp := openFixesTestStudio(t, true, 200)
	projRes, err := svc.CreateProject(ctx, contracts.StudioProjectCreatePayload{
		Title: "Phase2 Queue Fixes", AutoApproveBatches: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	epID := projRes.ActiveEpisode.Episode.ID

	kf1 := filepath.Join(tmp, "kf1.png")
	vid1 := filepath.Join(tmp, "vid1.mp4")
	vid3 := filepath.Join(tmp, "vid3.mp4")
	_ = os.WriteFile(kf1, []byte("PNG"), 0o600)
	_ = os.WriteFile(vid1, []byte("MP4"), 0o600)
	_ = os.WriteFile(vid3, []byte("MP4"), 0o600)

	sh1, err := svc.UpsertShot(ctx, contracts.StudioShotUpsertPayload{
		EpisodeID: epID, Title: "Shot 1", ShotMode: domainstudio.ShotModeGrid3x3,
		ImagePrompt: ptrStr("grid sheet"), KeyframePath: &kf1, VideoPath: &vid1,
	})
	if err != nil {
		t.Fatal(err)
	}
	sh2, err := svc.UpsertShot(ctx, contracts.StudioShotUpsertPayload{
		EpisodeID: epID, Title: "Shot 2",
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.UpsertShot(ctx, contracts.StudioShotUpsertPayload{
		EpisodeID: epID, Title: "Shot 3", VideoPath: &vid3,
	}); err != nil {
		t.Fatal(err)
	}

	// mask_edit rejects missing mask_path and mask_data_base64
	if _, err := svc.EnqueueBatch(ctx, contracts.StudioQueueEnqueuePayload{
		EpisodeID: epID, Stage: "mask_edit", ShotIDs: []string{sh1.Shot.ID},
	}); err == nil {
		t.Fatal("expected mask_edit without mask to fail validation")
	}

	// mask_edit stages MaskDataBase64 cleanly into workspace (never KeyframePath)
	enqMask, err := svc.EnqueueBatch(ctx, contracts.StudioQueueEnqueuePayload{
		EpisodeID:      epID,
		Stage:          "mask_edit",
		ShotIDs:        []string{sh1.Shot.ID},
		MaskDataBase64: "data:image/png;base64," + base64.StdEncoding.EncodeToString([]byte("MASKPNG")),
		Prompt:         "fix visor",
	})
	if err != nil || len(enqMask.Jobs) != 1 {
		t.Fatalf("EnqueueBatch(mask_edit base64): %+v err=%v", enqMask, err)
	}
	maskJob, gerr := repo.GetJob(ctx, enqMask.Jobs[0].ID)
	if gerr != nil || !strings.Contains(maskJob.RequestJSON, "mask_") || strings.Contains(maskJob.RequestJSON, `"mask_path":{"localUrl":"`+strings.ReplaceAll(kf1, `\`, `\\`)+`"`) {
		t.Fatalf("expected staged mask_*.png path, got request_json=%s err=%v", maskJob.RequestJSON, gerr)
	}

	// grid_split respects ShotModeGrid3x3 (3x3) and saves all 9 panels
	enqGrid, err := svc.EnqueueBatch(ctx, contracts.StudioQueueEnqueuePayload{
		EpisodeID: epID, Stage: "grid_split", ShotIDs: []string{sh1.Shot.ID},
	})
	if err != nil || len(enqGrid.Jobs) != 1 {
		t.Fatalf("EnqueueBatch(grid_split): %+v err=%v", enqGrid, err)
	}
	gridJob, gerr := repo.GetJob(ctx, enqGrid.Jobs[0].ID)
	if gerr != nil || !strings.Contains(gridJob.RequestJSON, `"rows":3,"cols":3`) {
		t.Fatalf("expected 3x3 rows/cols for ShotModeGrid3x3, got %s err=%v", gridJob.RequestJSON, gerr)
	}
	// Run mask_edit + grid_split jobs
	svc.StepQueueOnce(ctx)
	svc.StepQueueOnce(ctx)

	vers, err := repo.ListMediaVersions(ctx, domainstudio.TargetKeyframe, sh1.Shot.ID)
	if err != nil {
		t.Fatal(err)
	}
	panelCount := 0
	for _, v := range vers {
		if v.SourceNode == contracts.NodeTypeGridSplit {
			panelCount++
			if v.MediaAssetID == "" || v.IsSelected {
				t.Fatalf("expected grid panel version with asset_id and IsSelected=false, got %+v", v)
			}
		}
	}
	if panelCount != 9 {
		t.Fatalf("expected 9 persisted grid panel versions, got %d", panelCount)
	}

	// extract_frames maps shot 1 -> shot 2, skips shot 2 (no video) and skips shot 3 (no next shot)
	enqExt, err := svc.EnqueueBatch(ctx, contracts.StudioQueueEnqueuePayload{
		EpisodeID: epID, Stage: "extract_frames",
	})
	if err != nil || len(enqExt.Jobs) != 1 || enqExt.Skipped != 2 {
		t.Fatalf("expected 1 extract_frames job & 2 skipped, got jobs=%d skipped=%d err=%v", len(enqExt.Jobs), enqExt.Skipped, err)
	}
	if !svc.StepQueueOnce(ctx) {
		t.Fatal("expected StepQueueOnce extract_frames")
	}
	epAfter, err := svc.GetEpisode(ctx, epID)
	if err != nil {
		t.Fatal(err)
	}
	if epAfter.Shots[1].ID != sh2.Shot.ID || epAfter.Shots[1].KeyframePath == "" || epAfter.Shots[1].KeyframeAssetID == "" {
		t.Fatalf("expected extracted last frame applied to shot 2, got %+v", epAfter.Shots[1])
	}
	hasGridEvent := slices.ContainsFunc(*events, func(e struct {
		name string
		data any
	}) bool {
		ev, ok := e.data.(contracts.StudioEpisodeUpdatedEvent)
		return ok && ev.Reason == "grid_split_done"
	})
	if !hasGridEvent {
		t.Fatal("expected EventStudioEpisodeUpdated with grid_split_done")
	}
}

func TestStudioFixes_DramaMultiSpeakerTTSNarrationConcatAndSpeechExclusive(t *testing.T) {
	ctx, svc, repo, wf, _, _, _, concatPauses, tmp := openFixesTestStudio(t, true, 250)
	projRes, err := svc.CreateProject(ctx, contracts.StudioProjectCreatePayload{
		Title:              "Drama TTS",
		Genre:              domainstudio.GenreDrama,
		DefaultTTSModel:    "openai/tts-1",
		AutoApproveBatches: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	epID := projRes.ActiveEpisode.Episode.ID

	if _, err := svc.UpsertAsset(ctx, contracts.StudioAssetUpsertPayload{
		ProjectID: projRes.Project.ID, Kind: "character", Name: "Minh", CodeTag: "@Minh", VoiceProvider: "openai/tts-1", VoiceID: "onyx",
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.UpsertAsset(ctx, contracts.StudioAssetUpsertPayload{
		ProjectID: projRes.Project.ID, Kind: "character", Name: "Lan", CodeTag: "@Lan", VoiceProvider: "openai/tts-1-hd", VoiceID: "nova",
	}); err != nil {
		t.Fatal(err)
	}

	shRes, err := svc.UpsertShot(ctx, contracts.StudioShotUpsertPayload{
		EpisodeID: epID,
		Title:     "Duel",
		Dialogues: []contracts.StudioDialogueLine{
			{Speaker: "@Minh", Line: "Line 1"},
			{Speaker: "@Lan", Line: "Line 2"},
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	// Merging NarrationText onto a shot that already has Dialogues triggers dual_speech_conflict
	if _, err := svc.UpsertShot(ctx, contracts.StudioShotUpsertPayload{
		ID: shRes.Shot.ID, EpisodeID: epID, NarrationText: ptrStr("Conflicting narrator"),
	}); !apperr.IsCode(err, apperr.CodeValidation) {
		t.Fatalf("expected dual_speech_conflict validation error on UpsertShot merge, got %v", err)
	}
	if _, err := svc.BatchUpsertShots(ctx, contracts.StudioShotsBatchUpsertPayload{
		EpisodeID: epID,
		Shots:     []contracts.StudioShotBatchItem{{ID: shRes.Shot.ID, NarrationText: ptrStr("Conflict")}},
	}); !apperr.IsCode(err, apperr.CodeValidation) {
		t.Fatalf("expected dual_speech_conflict on BatchUpsertShots merge, got %v", err)
	}

	// RunStage generate_tts synthesizes 2 voices + joins with DramaTurnPauseMs=250 + records CostUSD
	ttsRes, err := svc.RunStage(ctx, contracts.StudioEpisodeRunStagePayload{
		EpisodeID: epID, Stage: contracts.StudioStageGenerateTTS, Approved: true, Force: true,
	})
	if err != nil {
		t.Fatalf("RunStage(generate_tts): %v", err)
	}
	if len(wf.ttsInputs) != 2 || wf.ttsInputs[0].Voice != "onyx" || wf.ttsInputs[1].Voice != "nova" {
		t.Fatalf("expected 2 per-speaker TTS calls onyx & nova, got %+v", wf.ttsInputs)
	}
	if len(*concatPauses) != 1 || (*concatPauses)[0] != 250 {
		t.Fatalf("expected AudioConcat pauseMs=250, got %v", *concatPauses)
	}
	if !strings.HasSuffix(ttsRes.Episode.Shots[0].AudioPath, "_joined.wav") {
		t.Fatalf("expected joined wav output on shot, got %q", ttsRes.Episode.Shots[0].AudioPath)
	}
	ttsVers, err := repo.ListMediaVersions(ctx, domainstudio.TargetDubAudio, shRes.Shot.ID)
	if err != nil || len(ttsVers) == 0 || ttsVers[0].CostUSD != 0.25 {
		t.Fatalf("expected CostUSD=0.25 (2x0.125) summed on TTS version, got %+v err=%v", ttsVers, err)
	}

	// Narration multi-shot audio concatenation in runConcatVideo
	narProj, err := svc.CreateProject(ctx, contracts.StudioProjectCreatePayload{
		Title: "Narration Concat", Genre: domainstudio.GenreNarration, AutoApproveBatches: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	narEpID := narProj.ActiveEpisode.Episode.ID
	for i := 1; i <= 2; i++ {
		vp := filepath.Join(tmp, fmt.Sprintf("nar_v_%d.mp4", i))
		ap := filepath.Join(tmp, fmt.Sprintf("nar_a_%d.wav", i))
		_ = os.WriteFile(vp, []byte("MP4"), 0o600)
		_ = os.WriteFile(ap, []byte("WAV"), 0o600)
		if _, err := svc.UpsertShot(ctx, contracts.StudioShotUpsertPayload{
			EpisodeID: narEpID, Title: fmt.Sprintf("S%d", i), VideoPath: &vp, AudioPath: &ap, DurationSec: ptrInt(4),
		}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := svc.RunStage(ctx, contracts.StudioEpisodeRunStagePayload{
		EpisodeID: narEpID, Stage: contracts.StudioStageConcatVideo, Approved: true,
	}); err != nil {
		t.Fatalf("RunStage(concat_video): %v", err)
	}
	if wf.concatIn == nil || !strings.HasSuffix(wf.concatIn.NarrationAudioPath, "_joined.wav") {
		t.Fatalf("expected concatenated multi-shot narration audio in concat_video, got %+v", wf.concatIn)
	}
}

func TestStudioFixes_VersionsBackfillAssetSelectEmitDubMuxAndLipSync(t *testing.T) {
	ctx, svc, repo, _, _, _, events, _, tmp := openFixesTestStudio(t, false, 200)
	projRes, err := svc.CreateProject(ctx, contracts.StudioProjectCreatePayload{
		Title: "Versions & Refactors", DefaultImageModel: "google/imagen-4", DefaultVideoModel: "kling/v2", DefaultTTSModel: "openai/tts-1",
	})
	if err != nil {
		t.Fatal(err)
	}
	epID := projRes.ActiveEpisode.Episode.ID

	// Pricing check: provider/* is NOT global wildcard, */* IS global wildcard
	if _, err := svc.UpsertPricing(ctx, contracts.StudioPricingUpsertPayload{
		ProviderID: "kling", ModelID: "*", Capability: "video", Unit: "second", UnitPriceUSD: 0.09,
	}); err != nil {
		t.Fatal(err)
	}
	price, wc, err := svc.EstimateUnitPriceUSD(ctx, "kling", "v2", "video", "second")
	if err != nil || wc || price != 0.09 {
		t.Fatalf("expected provider/* entry to return wc=false price=0.09, got price=%v wc=%v err=%v", price, wc, err)
	}

	// Lazy MediaAssetID backfill on ListVersions + SelectVersion emits EpisodeUpdated for TargetAsset
	assetRes, err := svc.UpsertAsset(ctx, contracts.StudioAssetUpsertPayload{
		ProjectID: projRes.Project.ID, Kind: "character", Name: "Minh", CodeTag: "@Minh",
	})
	if err != nil {
		t.Fatal(err)
	}
	assetDiskPath := filepath.Join(tmp, "legacy_minh.png")
	_ = os.WriteFile(assetDiskPath, []byte("PNG"), 0o600)
	vLegacy, err := repo.CreateMediaVersion(ctx, domainstudio.MediaVersion{
		ProjectID: projRes.Project.ID, EpisodeID: epID, TargetKind: domainstudio.TargetAsset, TargetID: assetRes.Asset.ID,
		MediaPath: assetDiskPath, SourceNode: contracts.NodeTypeImageGenerate, IsSelected: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	listed, err := svc.ListVersions(ctx, contracts.StudioVersionsListPayload{
		TargetKind: domainstudio.TargetAsset, TargetID: assetRes.Asset.ID,
	})
	if err != nil || len(listed.Versions) != 1 || listed.Versions[0].MediaAssetID == "" {
		t.Fatalf("expected ListVersions lazy MediaAssetID backfill, got %+v err=%v", listed, err)
	}
	selRes, err := svc.SelectVersion(ctx, contracts.StudioVersionSelectPayload{VersionID: vLegacy.ID})
	if err != nil || selRes.Episode == nil || selRes.Episode.Assets[0].PrimaryAssetID == "" {
		t.Fatalf("expected TargetAsset SelectVersion to return Episode with PrimaryAssetID, got %+v err=%v", selRes, err)
	}
	hasEpUpd := slices.ContainsFunc(*events, func(e struct {
		name string
		data any
	}) bool {
		ev, ok := e.data.(contracts.StudioEpisodeUpdatedEvent)
		return ok && ev.EpisodeID == epID && ev.Reason == "version_selected"
	})
	if !hasEpUpd {
		t.Fatal("expected EventStudioEpisodeUpdated after TargetAsset SelectVersion")
	}

	// RunShotDubMux & RunShotLipSync enforce approval gate + record CostUSD & AssetID
	vidPath := filepath.Join(tmp, "shot.mp4")
	audPath := filepath.Join(tmp, "shot.wav")
	_ = os.WriteFile(vidPath, []byte("MP4"), 0o600)
	_ = os.WriteFile(audPath, []byte("WAV"), 0o600)
	shRes, err := svc.UpsertShot(ctx, contracts.StudioShotUpsertPayload{
		EpisodeID: epID, Title: "Dub Shot", VideoPath: &vidPath, AudioPath: &audPath,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.RunShotDubMux(ctx, contracts.StudioShotDubMuxPayload{
		EpisodeID: epID, ShotID: shRes.Shot.ID, Approved: false,
	}); !apperr.IsCode(err, apperr.CodeValidation) {
		t.Fatalf("expected RunShotDubMux unapproved failure, got %v", err)
	}
	dubRes, err := svc.RunShotDubMux(ctx, contracts.StudioShotDubMuxPayload{
		EpisodeID: epID, ShotID: shRes.Shot.ID, Approved: true,
	})
	if err != nil || dubRes.Version == nil || dubRes.Version.CostUSD != 0.125 || dubRes.AssetID == "" {
		t.Fatalf("unexpected RunShotDubMux result: %+v err=%v", dubRes, err)
	}
	if _, err := svc.RunShotLipSync(ctx, contracts.StudioShotLipSyncPayload{
		EpisodeID: epID, ShotID: shRes.Shot.ID, Approved: false,
	}); !apperr.IsCode(err, apperr.CodeValidation) {
		t.Fatalf("expected RunShotLipSync unapproved failure, got %v", err)
	}
	lipRes, err := svc.RunShotLipSync(ctx, contracts.StudioShotLipSyncPayload{
		EpisodeID: epID, ShotID: shRes.Shot.ID, Approved: true,
	})
	if err != nil || lipRes.Version == nil || lipRes.Version.CostUSD != 0.125 || lipRes.AssetID == "" {
		t.Fatalf("unexpected RunShotLipSync result: %+v err=%v", lipRes, err)
	}

	// Single-shot Delete via UpsertShot removes shot, renumbers remaining shots 1..N, and emits shot_deleted
	extra1, err := svc.UpsertShot(ctx, contracts.StudioShotUpsertPayload{EpisodeID: epID, Title: "Keep First"})
	if err != nil {
		t.Fatal(err)
	}
	extra2, err := svc.UpsertShot(ctx, contracts.StudioShotUpsertPayload{EpisodeID: epID, Title: "Remove Middle"})
	if err != nil {
		t.Fatal(err)
	}
	extra3, err := svc.UpsertShot(ctx, contracts.StudioShotUpsertPayload{EpisodeID: epID, Title: "Keep Last"})
	if err != nil {
		t.Fatal(err)
	}
	*events = nil
	delRes, err := svc.UpsertShot(ctx, contracts.StudioShotUpsertPayload{
		ID:        extra2.Shot.ID,
		EpisodeID: epID,
		Delete:    true,
	})
	if err != nil {
		t.Fatalf("UpsertShot(Delete=true): %v", err)
	}
	if delRes.Shot.ID != extra2.Shot.ID || len(delRes.Shots) != 3 {
		t.Fatalf("unexpected delete shot result: %+v", delRes)
	}
	if delRes.Shots[0].ID != shRes.Shot.ID || delRes.Shots[1].ID != extra1.Shot.ID || delRes.Shots[2].ID != extra3.Shot.ID || delRes.Shots[2].Seq != 3 {
		t.Fatalf("expected remaining shots renumbered sequentially 1..3, got %+v", delRes.Shots)
	}
	foundDelEvt := slices.ContainsFunc(*events, func(e struct {
		name string
		data any
	}) bool {
		ev, ok := e.data.(contracts.StudioEpisodeUpdatedEvent)
		return e.name == contracts.EventStudioEpisodeUpdated && ok && ev.Reason == "shot_deleted"
	})
	if !foundDelEvt {
		t.Fatal("expected EventStudioEpisodeUpdated with reason=shot_deleted")
	}
}
