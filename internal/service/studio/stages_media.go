package studio

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"

	"app/internal/apperr"
	"app/internal/contracts"
	domainmedia "app/internal/domain/mediagen"
	domainstudio "app/internal/domain/studio"
	"app/internal/engine"
	"app/internal/safego"
)

func (s *Service) runGenerateAssets(ctx context.Context, proj domainstudio.Project, ep domainstudio.Episode, epRoot string, p contracts.StudioEpisodeRunStagePayload) (contracts.StudioRunStageResult, error) {
	assets, err := s.repo.ListAssets(ctx, proj.ID)
	if err != nil {
		return contracts.StudioRunStageResult{}, err
	}
	filter := toSet(p.AssetIDs)
	targets := make([]domainstudio.AssetEntry, 0, len(assets))
	for _, a := range assets {
		if len(filter) > 0 && !filter[a.ID] {
			continue
		}
		if len(filter) == 0 && !p.Force && strings.TrimSpace(a.PrimaryPath) != "" {
			continue
		}
		targets = append(targets, a)
	}

	outDir := ""
	if epRoot != "" {
		outDir = filepath.Join(epRoot, "media", "assets")
		if err := s.ensureGuardedDir(ctx, outDir); err != nil {
			return contracts.StudioRunStageResult{}, err
		}
	}
	model := firstNonEmpty(p.Model, proj.DefaultImageModel)
	res := firstNonEmpty(p.Resolution, proj.DefaultImageResolution)

	completed, failed := 0, 0
	var lastErr error
	for idx, asset := range targets {
		if ctx.Err() != nil {
			return contracts.StudioRunStageResult{}, ctx.Err()
		}
		s.reportBatchProgress(ctx, proj.ID, ep.ID, string(p.Stage), idx+1, len(targets), completed, failed, asset.ID, asset.Name, fmt.Sprintf("Generating asset reference: %s", asset.Name), contracts.BatchStatusRunning)

		prompt := CompileAssetImagePrompt(proj, asset)
		reqBytes, merr := json.Marshal(contracts.ImageGenerateInput{
			Prompt:      prompt,
			Model:       model,
			AspectRatio: proj.AspectRatio,
			Resolution:  res,
			OutputDir:   outDir,
		})
		if merr != nil {
			failed++
			lastErr = apperr.Internal(merr)
			continue
		}
		syncJobID := "sync-" + uuid.NewString()
		usageCtx := domainmedia.ContextWithUsageMeta(ctx, domainmedia.UsageMeta{
			ProjectID: proj.ID,
			EpisodeID: ep.ID,
			JobID:     syncJobID,
			Operation: string(contracts.StudioStageGenerateAssets),
		})
		rawOut, rerr := s.wf.RunNode(usageCtx, contracts.NodeTypeImageGenerate, reqBytes)
		if rerr != nil {
			failed++
			lastErr = rerr
			continue
		}
		var out contracts.ImageGenerateOutput
		if merr := decodeNodeOutput(rawOut, &out); merr != nil {
			failed++
			lastErr = merr
			continue
		}
		asset.PrimaryPath = out.Path
		regID := firstNonEmpty(s.registerMedia(ctx, "image", contracts.NodeTypeImageGenerate, out.Path, outDir, 0), out.AssetID)
		if regID != "" {
			asset.PrimaryAssetID = regID
		}
		if _, uerr := s.repo.UpsertAsset(ctx, asset); uerr != nil {
			failed++
			lastErr = uerr
			continue
		}
		costUSD := s.sumLedgerCostForJob(ctx, syncJobID)
		s.recordSelectedVersion(ctx, proj.ID, ep.ID, domainstudio.TargetAsset, asset.ID, regID, out.Path, contracts.NodeTypeImageGenerate, prompt, model, costUSD)
		completed++
	}

	if allAssets, lerr := s.repo.ListAssets(ctx, proj.ID); lerr == nil {
		s.warnDiskMirror(ctx, "asset_bible.json", s.persistProjectToDisk(ctx, proj, allAssets))
	} else {
		s.log.WarnContext(ctx, "studio: failed to list assets after batch generation", "project_id", proj.ID, "error", lerr)
	}
	status := contracts.BatchStatusCompleted
	if failed > 0 && completed == 0 {
		status = contracts.BatchStatusFailed
	}
	s.reportBatchProgress(ctx, proj.ID, ep.ID, string(p.Stage), len(targets), len(targets), completed, failed, "", "", fmt.Sprintf("Assets generated: %d ok, %d failed", completed, failed), status)

	detail, err := s.GetEpisode(ctx, ep.ID)
	if err != nil {
		return contracts.StudioRunStageResult{}, err
	}
	s.emit(contracts.EventStudioEpisodeUpdated, contracts.StudioEpisodeUpdatedEvent{
		ProjectID: proj.ID,
		EpisodeID: ep.ID,
		Stage:     detail.Episode.Stage,
		Reason:    "asset_sheets_generated",
	})
	if failed > 0 && completed == 0 && lastErr != nil {
		return contracts.StudioRunStageResult{}, lastErr
	}
	return contracts.StudioRunStageResult{
		Episode:        detail,
		CompletedCount: completed,
		FailedCount:    failed,
		Summary:        fmt.Sprintf("Generated %d asset reference image(s), %d failed", completed, failed),
	}, nil
}

func (s *Service) runGenerateKeyframes(ctx context.Context, proj domainstudio.Project, ep domainstudio.Episode, epRoot string, p contracts.StudioEpisodeRunStagePayload) (contracts.StudioRunStageResult, error) {
	shots, err := s.repo.ListShots(ctx, ep.ID)
	if err != nil {
		return contracts.StudioRunStageResult{}, err
	}
	assets, aerr := s.repo.ListAssets(ctx, proj.ID)
	if aerr != nil {
		s.log.WarnContext(ctx, "studio: failed to list assets for keyframe generation", "project_id", proj.ID, "error", aerr)
	}

	filter := toSet(p.ShotIDs)
	targets := make([]domainstudio.Shot, 0, len(shots))
	for _, sh := range shots {
		if len(filter) > 0 && !filter[sh.ID] {
			continue
		}
		if len(filter) == 0 && !p.Force && strings.TrimSpace(sh.KeyframePath) != "" {
			continue
		}
		targets = append(targets, sh)
	}

	outDir := ""
	if epRoot != "" {
		outDir = filepath.Join(epRoot, "media", "keyframes")
		if err := s.ensureGuardedDir(ctx, outDir); err != nil {
			return contracts.StudioRunStageResult{}, err
		}
	}
	effCfg := s.resolveEffectiveConfig(ctx, proj)
	model := firstNonEmpty(p.Model, proj.DefaultImageModel)

	compiledInputs := make([]contracts.ImageGenerateInput, len(targets))
	for i, shot := range targets {
		in, _, cerr := CompileKeyframeImageRequest(effCfg, shot, assets, model, p.Resolution, outDir)
		if cerr != nil {
			return contracts.StudioRunStageResult{}, cerr
		}
		compiledInputs[i] = in
	}

	completed, failed := 0, 0
	var lastErr error
	for idx, shot := range targets {
		if ctx.Err() != nil {
			return contracts.StudioRunStageResult{}, ctx.Err()
		}
		s.reportBatchProgress(ctx, proj.ID, ep.ID, string(p.Stage), idx+1, len(targets), completed, failed, shot.ID, shot.Title, fmt.Sprintf("Generating keyframe #%d: %s", shot.Seq, shot.Title), contracts.BatchStatusRunning)

		kfIn := compiledInputs[idx]
		prompt := kfIn.Prompt
		reqBytes, merr := json.Marshal(kfIn)
		if merr != nil {
			failed++
			lastErr = apperr.Internal(merr)
			continue
		}
		syncJobID := "sync-" + uuid.NewString()
		usageCtx := domainmedia.ContextWithUsageMeta(ctx, domainmedia.UsageMeta{
			ProjectID: proj.ID,
			EpisodeID: ep.ID,
			ShotID:    shot.ID,
			JobID:     syncJobID,
			Operation: string(contracts.StudioStageGenerateKeyframes),
		})
		rawOut, rerr := s.wf.RunNode(usageCtx, contracts.NodeTypeImageGenerate, reqBytes)
		if rerr != nil {
			failed++
			lastErr = rerr
			shot.Status = domainstudio.ShotFailed
			shot.ErrorText = rerr.Error()
			if _, uerr := s.repo.UpsertShot(ctx, shot); uerr != nil {
				s.log.WarnContext(ctx, "studio: failed to persist failed shot status", "shot_id", shot.ID, "error", uerr)
			}
			continue
		}
		var out contracts.ImageGenerateOutput
		if merr := decodeNodeOutput(rawOut, &out); merr != nil {
			failed++
			lastErr = merr
			continue
		}
		shot.KeyframePath = out.Path
		regID := firstNonEmpty(s.registerMedia(ctx, "image", contracts.NodeTypeImageGenerate, out.Path, outDir, 0), out.AssetID)
		if regID != "" {
			shot.KeyframeAssetID = regID
		}
		if shot.Status == domainstudio.ShotPending || shot.Status == domainstudio.ShotFailed {
			shot.Status = domainstudio.ShotKeyframeReady
		}
		shot.ErrorText = ""
		if _, uerr := s.repo.UpsertShot(ctx, shot); uerr != nil {
			s.log.WarnContext(ctx, "studio: failed to persist shot keyframe metadata", "shot_id", shot.ID, "error", uerr)
			failed++
			lastErr = uerr
			continue
		}
		costUSD := s.sumLedgerCostForJob(ctx, syncJobID)
		s.recordSelectedVersion(ctx, proj.ID, ep.ID, domainstudio.TargetKeyframe, shot.ID, regID, out.Path, contracts.NodeTypeImageGenerate, prompt, model, costUSD)
		completed++
	}

	if completed > 0 && ep.Stage == domainstudio.StageStoryboard {
		ep.Stage = domainstudio.StageVideo
		if _, uerr := s.repo.UpdateEpisode(ctx, ep); uerr != nil {
			s.log.WarnContext(ctx, "studio: failed to advance episode stage after keyframes", "episode_id", ep.ID, "error", uerr)
		}
	}
	if refreshed, lerr := s.repo.ListShots(ctx, ep.ID); lerr == nil {
		s.warnDiskMirror(ctx, "shots.json", s.syncEpisodeShotsToDisk(ctx, proj, ep, refreshed))
	} else {
		s.log.WarnContext(ctx, "studio: failed to list shots after keyframe batch", "episode_id", ep.ID, "error", lerr)
	}
	status := contracts.BatchStatusCompleted
	if failed > 0 && completed == 0 {
		status = contracts.BatchStatusFailed
	}
	s.reportBatchProgress(ctx, proj.ID, ep.ID, string(p.Stage), len(targets), len(targets), completed, failed, "", "", fmt.Sprintf("Keyframes: %d ok, %d failed", completed, failed), status)

	detail, err := s.GetEpisode(ctx, ep.ID)
	if err != nil {
		return contracts.StudioRunStageResult{}, err
	}
	s.emit(contracts.EventStudioEpisodeUpdated, contracts.StudioEpisodeUpdatedEvent{
		ProjectID: proj.ID,
		EpisodeID: ep.ID,
		Stage:     detail.Episode.Stage,
		Reason:    "keyframes_generated",
	})
	if failed > 0 && completed == 0 && lastErr != nil {
		return contracts.StudioRunStageResult{}, lastErr
	}
	return contracts.StudioRunStageResult{
		Episode:        detail,
		CompletedCount: completed,
		FailedCount:    failed,
		Summary:        fmt.Sprintf("Generated %d keyframe(s), %d failed", completed, failed),
	}, nil
}

func (s *Service) runGenerateVideos(ctx context.Context, proj domainstudio.Project, ep domainstudio.Episode, epRoot string, p contracts.StudioEpisodeRunStagePayload) (contracts.StudioRunStageResult, error) {
	shots, err := s.repo.ListShots(ctx, ep.ID)
	if err != nil {
		return contracts.StudioRunStageResult{}, err
	}
	assets, aerr := s.repo.ListAssets(ctx, proj.ID)
	if aerr != nil {
		s.log.WarnContext(ctx, "studio: failed to list assets for video generation", "project_id", proj.ID, "error", aerr)
	}

	filter := toSet(p.ShotIDs)
	targets := make([]domainstudio.Shot, 0, len(shots))
	for _, sh := range shots {
		if len(filter) > 0 && !filter[sh.ID] {
			continue
		}
		if len(filter) == 0 && !p.Force && strings.TrimSpace(sh.VideoPath) != "" {
			continue
		}
		targets = append(targets, sh)
	}

	outDir := ""
	if epRoot != "" {
		outDir = filepath.Join(epRoot, "media", "videos")
		if err := s.ensureGuardedDir(ctx, outDir); err != nil {
			return contracts.StudioRunStageResult{}, err
		}
	}
	effCfg := s.resolveEffectiveConfig(ctx, proj)
	model := firstNonEmpty(p.Model, proj.DefaultVideoModel)

	compiledReqs := make(map[string]domainmedia.VideoRequest, len(targets))
	for _, sh := range targets {
		vidReq, _, cerr := CompileShotVideoRequest(effCfg, sh, assets, model, p.Resolution, outDir)
		if cerr != nil {
			return contracts.StudioRunStageResult{}, cerr
		}
		compiledReqs[sh.ID] = vidReq
	}

	// Run bounded workers up to config studio.max_concurrent_batch.
	workers := 0
	if len(targets) > 0 {
		workers = max(1, s.cfg.MaxConcurrentBatch)
		if workers > len(targets) {
			workers = len(targets)
		}
	}

	var (
		stateMu   sync.Mutex
		completed int
		failed    int
		doneCount int
		lastErr   error
	)

	jobCh := make(chan domainstudio.Shot, len(targets))
	for _, sh := range targets {
		jobCh <- sh
	}
	close(jobCh)

	var wg sync.WaitGroup
	for w := 0; w < workers; w++ {
		wg.Add(1)
		safego.Go("studio.generate_videos", func() {
			defer wg.Done()
			for shot := range jobCh {
				if ctx.Err() != nil {
					stateMu.Lock()
					lastErr = ctx.Err()
					stateMu.Unlock()
					return
				}

				vidReq := compiledReqs[shot.ID]
				vidIn := videoRequestToNodeInput(vidReq)

				reqBytes, merr := json.Marshal(vidIn)
				if merr != nil {
					stateMu.Lock()
					failed++
					doneCount++
					lastErr = apperr.Internal(merr)
					stateMu.Unlock()
					continue
				}
				syncJobID := "sync-" + uuid.NewString()
				usageCtx := domainmedia.ContextWithUsageMeta(ctx, domainmedia.UsageMeta{
					ProjectID: proj.ID,
					EpisodeID: ep.ID,
					ShotID:    shot.ID,
					JobID:     syncJobID,
					Operation: string(contracts.StudioStageGenerateVideos),
				})
				rawOut, rerr := s.wf.RunNode(usageCtx, contracts.NodeTypeVideoGenerate, reqBytes)
				if rerr != nil {
					shot.Status = domainstudio.ShotFailed
					shot.ErrorText = rerr.Error()
					if _, uerr := s.repo.UpsertShot(ctx, shot); uerr != nil {
						s.log.WarnContext(ctx, "studio: failed to persist failed shot video status", "shot_id", shot.ID, "error", uerr)
					}
					stateMu.Lock()
					failed++
					doneCount++
					lastErr = rerr
					curDone, curOK, curFail := doneCount, completed, failed
					stateMu.Unlock()
					s.reportBatchProgress(ctx, proj.ID, ep.ID, string(p.Stage), curDone, len(targets), curOK, curFail, shot.ID, shot.Title, fmt.Sprintf("Shot #%d video failed", shot.Seq), contracts.BatchStatusRunning)
					continue
				}

				var out contracts.VideoGenerateOutput
				if merr := decodeNodeOutput(rawOut, &out); merr != nil {
					stateMu.Lock()
					failed++
					doneCount++
					lastErr = merr
					stateMu.Unlock()
					continue
				}

				shot.VideoPath = out.Path
				regID := firstNonEmpty(s.registerMedia(ctx, "video", contracts.NodeTypeVideoGenerate, out.Path, outDir, out.Duration), out.AssetID)
				if regID != "" {
					shot.VideoAssetID = regID
				}
				shot.Status = domainstudio.ShotVideoReady
				shot.ErrorText = ""
				if _, uerr := s.repo.UpsertShot(ctx, shot); uerr != nil {
					s.log.WarnContext(ctx, "studio: failed to persist shot video metadata", "shot_id", shot.ID, "error", uerr)
					stateMu.Lock()
					failed++
					doneCount++
					lastErr = uerr
					curDone, curOK, curFail := doneCount, completed, failed
					stateMu.Unlock()
					s.reportBatchProgress(ctx, proj.ID, ep.ID, string(p.Stage), curDone, len(targets), curOK, curFail, shot.ID, shot.Title, fmt.Sprintf("Shot #%d video save failed", shot.Seq), contracts.BatchStatusRunning)
					continue
				}
				costUSD := s.sumLedgerCostForJob(ctx, syncJobID)
				s.recordSelectedVersion(ctx, proj.ID, ep.ID, domainstudio.TargetVideo, shot.ID, regID, out.Path, contracts.NodeTypeVideoGenerate, shot.VideoPrompt, model, costUSD)

				stateMu.Lock()
				completed++
				doneCount++
				curDone, curOK, curFail := doneCount, completed, failed
				stateMu.Unlock()
				s.reportBatchProgress(ctx, proj.ID, ep.ID, string(p.Stage), curDone, len(targets), curOK, curFail, shot.ID, shot.Title, fmt.Sprintf("Generated shot #%d video", shot.Seq), contracts.BatchStatusRunning)
			}
		})
	}
	wg.Wait()
	if ctx.Err() != nil {
		return contracts.StudioRunStageResult{}, ctx.Err()
	}

	if refreshed, lerr := s.repo.ListShots(ctx, ep.ID); lerr == nil {
		s.warnDiskMirror(ctx, "shots.json", s.syncEpisodeShotsToDisk(ctx, proj, ep, refreshed))
	} else {
		s.log.WarnContext(ctx, "studio: failed to list shots after video batch", "episode_id", ep.ID, "error", lerr)
	}
	if completed > 0 && ep.Stage != domainstudio.StageExport {
		ep.Stage = domainstudio.StageVideo
		if _, uerr := s.repo.UpdateEpisode(ctx, ep); uerr != nil {
			s.log.WarnContext(ctx, "studio: failed to update episode stage after videos", "episode_id", ep.ID, "error", uerr)
		}
	}

	status := contracts.BatchStatusCompleted
	if failed > 0 && completed == 0 {
		status = contracts.BatchStatusFailed
	}
	s.reportBatchProgress(ctx, proj.ID, ep.ID, string(p.Stage), len(targets), len(targets), completed, failed, "", "", fmt.Sprintf("Videos: %d ok, %d failed", completed, failed), status)

	detail, err := s.GetEpisode(ctx, ep.ID)
	if err != nil {
		return contracts.StudioRunStageResult{}, err
	}
	s.emit(contracts.EventStudioEpisodeUpdated, contracts.StudioEpisodeUpdatedEvent{
		ProjectID: proj.ID,
		EpisodeID: ep.ID,
		Stage:     detail.Episode.Stage,
		Reason:    "videos_generated",
	})
	if failed > 0 && completed == 0 && lastErr != nil {
		return contracts.StudioRunStageResult{}, lastErr
	}
	return contracts.StudioRunStageResult{
		Episode:        detail,
		CompletedCount: completed,
		FailedCount:    failed,
		Summary:        fmt.Sprintf("Generated %d shot video(s), %d failed", completed, failed),
	}, nil
}

func (s *Service) runGenerateTTS(ctx context.Context, proj domainstudio.Project, ep domainstudio.Episode, epRoot string, p contracts.StudioEpisodeRunStagePayload) (contracts.StudioRunStageResult, error) {
	shots, err := s.repo.ListShots(ctx, ep.ID)
	if err != nil {
		return contracts.StudioRunStageResult{}, err
	}
	filter := toSet(p.ShotIDs)
	targets := make([]domainstudio.Shot, 0, len(shots))
	for _, sh := range shots {
		if len(filter) > 0 && !filter[sh.ID] {
			continue
		}
		speechText := shotSpeechText(sh)
		if speechText == "" {
			continue
		}
		if len(filter) == 0 && !p.Force && strings.TrimSpace(sh.AudioPath) != "" {
			continue
		}
		targets = append(targets, sh)
	}

	outDir := ""
	if epRoot != "" {
		outDir = filepath.Join(epRoot, "media", "tts")
		if err := s.ensureGuardedDir(ctx, outDir); err != nil {
			return contracts.StudioRunStageResult{}, err
		}
	}

	assets, aerr := s.repo.ListAssets(ctx, proj.ID)
	if aerr != nil {
		s.log.WarnContext(ctx, "studio: failed to list assets for tts voice mapping", "project_id", proj.ID, "error", aerr)
	}
	voiceBySpeaker := buildVoiceBySpeakerMap(assets)

	completed, failed := 0, 0
	var lastErr error
	for idx, shot := range targets {
		if ctx.Err() != nil {
			return contracts.StudioRunStageResult{}, ctx.Err()
		}
		segments := buildShotTTSSegmentsWithProject(proj, shot, p.Model, p.Voice, voiceBySpeaker)
		if len(segments) == 0 {
			continue
		}
		shotModel := segments[0].ModelRef
		s.reportBatchProgress(ctx, proj.ID, ep.ID, string(p.Stage), idx+1, len(targets), completed, failed, shot.ID, shot.Title, fmt.Sprintf("Synthesizing TTS for shot #%d", shot.Seq), contracts.BatchStatusRunning)

		syncJobID := "sync-" + uuid.NewString()
		usageCtx := domainmedia.ContextWithUsageMeta(ctx, domainmedia.UsageMeta{
			ProjectID: proj.ID,
			EpisodeID: ep.ID,
			ShotID:    shot.ID,
			JobID:     syncJobID,
			Operation: string(contracts.StudioStageGenerateTTS),
		})
		out, rerr := s.synthesizeShotTTSSegments(usageCtx, outDir, fmt.Sprintf("shot_%02d_dialogue", shot.Seq), segments, nil)
		if rerr != nil {
			failed++
			lastErr = rerr
			continue
		}
		shot.AudioPath = out.Path
		regID := firstNonEmpty(s.registerMedia(ctx, "audio", contracts.NodeTypeTTSGenerate, out.Path, outDir, 0), out.AssetID)
		if regID != "" {
			shot.AudioAssetID = regID
		}
		if shot.Status == domainstudio.ShotPending || shot.Status == domainstudio.ShotKeyframeReady {
			shot.Status = domainstudio.ShotTTSReady
		}
		if _, uerr := s.repo.UpsertShot(ctx, shot); uerr != nil {
			s.log.WarnContext(ctx, "studio: failed to update shot audio metadata", "shot_id", shot.ID, "error", uerr)
			failed++
			lastErr = uerr
			continue
		}
		costUSD := s.sumLedgerCostForJob(ctx, syncJobID)
		s.recordSelectedVersion(ctx, proj.ID, ep.ID, domainstudio.TargetDubAudio, shot.ID, regID, out.Path, contracts.NodeTypeTTSGenerate, shotSpeechText(shot), shotModel, costUSD)
		completed++
	}

	if refreshed, lerr := s.repo.ListShots(ctx, ep.ID); lerr == nil {
		s.warnDiskMirror(ctx, "shots.json", s.syncEpisodeShotsToDisk(ctx, proj, ep, refreshed))
	} else {
		s.log.WarnContext(ctx, "studio: failed to list shots after tts batch", "episode_id", ep.ID, "error", lerr)
	}
	status := contracts.BatchStatusCompleted
	if failed > 0 && completed == 0 {
		status = contracts.BatchStatusFailed
	}
	s.reportBatchProgress(ctx, proj.ID, ep.ID, string(p.Stage), len(targets), len(targets), completed, failed, "", "", fmt.Sprintf("TTS: %d ok, %d failed", completed, failed), status)

	detail, err := s.GetEpisode(ctx, ep.ID)
	if err != nil {
		return contracts.StudioRunStageResult{}, err
	}
	s.emit(contracts.EventStudioEpisodeUpdated, contracts.StudioEpisodeUpdatedEvent{
		ProjectID: proj.ID,
		EpisodeID: ep.ID,
		Stage:     detail.Episode.Stage,
		Reason:    "tts_generated",
	})
	if failed > 0 && completed == 0 && lastErr != nil {
		return contracts.StudioRunStageResult{}, lastErr
	}
	return contracts.StudioRunStageResult{
		Episode:        detail,
		CompletedCount: completed,
		FailedCount:    failed,
		Summary:        fmt.Sprintf("Synthesized %d audio clip(s), %d failed", completed, failed),
	}, nil
}

func (s *Service) runProbeShots(ctx context.Context, proj domainstudio.Project, ep domainstudio.Episode, p contracts.StudioEpisodeRunStagePayload) (contracts.StudioRunStageResult, error) {
	shots, err := s.repo.ListShots(ctx, ep.ID)
	if err != nil {
		return contracts.StudioRunStageResult{}, err
	}
	filter := toSet(p.ShotIDs)
	targets := make([]domainstudio.Shot, 0, len(shots))
	for _, sh := range shots {
		if len(filter) > 0 && !filter[sh.ID] {
			continue
		}
		if strings.TrimSpace(sh.VideoPath) == "" {
			continue
		}
		targets = append(targets, sh)
	}

	probed, failed := 0, 0
	var lastErr error
	for idx, sh := range targets {
		if ctx.Err() != nil {
			return contracts.StudioRunStageResult{}, ctx.Err()
		}
		s.reportBatchProgress(ctx, proj.ID, ep.ID, string(p.Stage), idx+1, len(targets), probed, failed, sh.ID, sh.Title, fmt.Sprintf("Probing shot #%d media", sh.Seq), contracts.BatchStatusRunning)

		inBytes, merr := json.Marshal(contracts.ProbeMediaInput{
			Media: engine.ImageInputRef{MediaRef: engine.RefFor(sh.VideoPath, engine.MediaVideo)},
		})
		if merr != nil {
			failed++
			lastErr = apperr.Internal(merr)
			continue
		}
		rawOut, rerr := s.wf.RunNode(ctx, contracts.NodeTypeProbeMedia, inBytes)
		if rerr != nil {
			failed++
			lastErr = rerr
			continue
		}
		var out contracts.ProbeMediaOutput
		if merr := decodeNodeOutput(rawOut, &out); merr != nil {
			failed++
			lastErr = merr
			continue
		}
		if out.DurationSec > 0 && int(out.DurationSec+0.5) >= domainstudio.MinShotDurationSec && int(out.DurationSec+0.5) <= s.cfg.MaxShotDurationSec {
			sh.DurationSec = int(out.DurationSec + 0.5)
			if _, uerr := s.repo.UpsertShot(ctx, sh); uerr != nil {
				s.log.WarnContext(ctx, "studio: failed to update probed shot duration", "shot_id", sh.ID, "error", uerr)
			}
		}
		probed++
	}

	status := contracts.BatchStatusCompleted
	if failed > 0 && probed == 0 {
		status = contracts.BatchStatusFailed
	}
	s.reportBatchProgress(ctx, proj.ID, ep.ID, string(p.Stage), len(targets), len(targets), probed, failed, "", "", fmt.Sprintf("Probed: %d ok, %d failed", probed, failed), status)

	detail, err := s.GetEpisode(ctx, ep.ID)
	if err != nil {
		return contracts.StudioRunStageResult{}, err
	}
	if failed > 0 && probed == 0 && lastErr != nil {
		return contracts.StudioRunStageResult{}, lastErr
	}
	return contracts.StudioRunStageResult{
		Episode:        detail,
		CompletedCount: probed,
		FailedCount:    failed,
		Summary:        fmt.Sprintf("Probed %d video shot(s)", probed),
	}, nil
}

func (s *Service) runConcatVideo(ctx context.Context, proj domainstudio.Project, ep domainstudio.Episode, epRoot string, p contracts.StudioEpisodeRunStagePayload) (contracts.StudioRunStageResult, error) {
	shots, err := s.repo.ListShots(ctx, ep.ID)
	if err != nil {
		return contracts.StudioRunStageResult{}, err
	}
	filter := toSet(p.ShotIDs)
	type clipItem struct {
		Path        string  `json:"path"`
		DurationSec float64 `json:"duration_sec,omitempty"`
	}
	clips := make([]clipItem, 0, len(shots))
	narFallback := strings.TrimSpace(p.NarrationAudioPath)
	for _, sh := range shots {
		if len(filter) > 0 && !filter[sh.ID] {
			continue
		}
		if strings.TrimSpace(sh.VideoPath) == "" {
			continue
		}
		clips = append(clips, clipItem{
			Path:        sh.VideoPath,
			DurationSec: float64(sh.DurationSec),
		})
	}
	if len(clips) == 0 {
		return contracts.StudioRunStageResult{}, apperr.Validation("no generated shot videos found to assemble").
			WithMsg("errors.studio.no_shots_to_assemble", nil)
	}

	outDir := ""
	ttsDir := ""
	if epRoot != "" {
		outDir = filepath.Join(epRoot, "exports")
		if err := s.ensureGuardedDir(ctx, outDir); err != nil {
			return contracts.StudioRunStageResult{}, err
		}
		ttsDir = filepath.Join(epRoot, "media", "tts")
	}
	if narFallback == "" && proj.Genre == domainstudio.GenreNarration {
		joinedNar, nerr := s.concatShotAudioForNarration(ctx, proj, shots, filter, ttsDir)
		if nerr != nil {
			return contracts.StudioRunStageResult{}, nerr
		}
		narFallback = joinedNar
	}

	manifestBytes, err := json.Marshal(clips)
	if err != nil {
		return contracts.StudioRunStageResult{}, apperr.Internal(err)
	}

	resolution := strings.TrimSpace(p.Resolution)
	if resolution == "" && strings.TrimSpace(proj.AspectRatio) != "" {
		resolution = resolutionForAspectRatio(proj.AspectRatio, s.cfg.DefaultResolution)
	}

	inBytes, err := json.Marshal(contracts.VideoConcatBasicInput{
		ClipsManifestJSON:  string(manifestBytes),
		OutputDir:          outDir,
		NarrationAudioPath: narFallback,
		Resolution:         resolution,
		FPS:                p.FPS,
	})
	if err != nil {
		return contracts.StudioRunStageResult{}, apperr.Internal(err)
	}
	rawOut, err := s.wf.RunNode(ctx, contracts.NodeTypeVideoConcatBasic, inBytes)
	if err != nil {
		return contracts.StudioRunStageResult{}, err
	}
	var out contracts.VideoConcatBasicOutput
	if err := decodeNodeOutput(rawOut, &out); err != nil {
		return contracts.StudioRunStageResult{}, err
	}

	nowMs := time.Now().UnixMilli()
	ep.Stage = domainstudio.StageExport
	ep.FinalVideoPath = out.OutputPath
	ep.FinalVideoAssetID = out.AssetID
	ep.FinalVideoExportedAt = nowMs
	ep.FinalVideoSource = string(domainstudio.FinalVideoSourceConcat)
	if _, err := s.repo.UpdateEpisode(ctx, ep); err != nil {
		return contracts.StudioRunStageResult{}, err
	}
	rawText := s.readGuardedStringFile(ctx, epRoot, ep.RawScriptPath)
	normPtr := s.readGuardedNormalizedScriptDomain(ctx, epRoot, ep.ScriptJSONPath)
	s.warnDiskMirror(ctx, "episode.json", s.persistEpisodeToDisk(ctx, proj, ep, rawText, normPtr, shots, out.OutputPath, out.AssetID))

	detail, err := s.GetEpisode(ctx, ep.ID)
	if err != nil {
		return contracts.StudioRunStageResult{}, err
	}
	s.emit(contracts.EventStudioEpisodeUpdated, contracts.StudioEpisodeUpdatedEvent{
		ProjectID: proj.ID,
		EpisodeID: ep.ID,
		Stage:     detail.Episode.Stage,
		Reason:    "video_assembled",
	})
	return contracts.StudioRunStageResult{
		Episode:        detail,
		OutputPath:     out.OutputPath,
		OutputAssetID:  out.AssetID,
		CompletedCount: out.ClipCount,
		Summary:        fmt.Sprintf("Assembled %d clips (%.1fs)", out.ClipCount, out.DurationSec),
	}, nil
}

// RunShotDubMux executes tool.tts_dub_mux on a single shot with preflight approval, usage tracking, and versioning.
func (s *Service) RunShotDubMux(ctx context.Context, p contracts.StudioShotDubMuxPayload) (contracts.StudioShotDubMuxResult, error) {
	if s.repo == nil || s.wf == nil {
		return contracts.StudioShotDubMuxResult{}, apperr.Unavailable("studio dependencies unavailable").
			WithMsg("errors.studio.service_unavailable", nil)
	}
	if err := p.Validate(); err != nil {
		return contracts.StudioShotDubMuxResult{}, err
	}
	ep, err := s.repo.GetEpisode(ctx, strings.TrimSpace(p.EpisodeID))
	if err != nil {
		return contracts.StudioShotDubMuxResult{}, err
	}
	proj, err := s.repo.GetProject(ctx, ep.ProjectID)
	if err != nil {
		return contracts.StudioShotDubMuxResult{}, err
	}
	shot, err := s.repo.GetShot(ctx, strings.TrimSpace(p.ShotID))
	if err != nil {
		return contracts.StudioShotDubMuxResult{}, err
	}
	if shot.EpisodeID != ep.ID {
		return contracts.StudioShotDubMuxResult{}, apperr.Validation("shot does not belong to episode")
	}
	if !proj.AutoApproveBatches && !p.Approved {
		return contracts.StudioShotDubMuxResult{}, apperr.Validation("Shot dub mux requires approval when auto_approve_batches is disabled").
			WithMsg("errors.studio.approval_required", nil).
			WithDetails(map[string]any{"approval_required": true, "project_id": proj.ID, "episode_id": ep.ID, "shot_id": shot.ID, "stage": "tts_dub_mux"})
	}

	videoPath := firstNonEmpty(p.VideoPath, shot.VideoPath)
	if videoPath == "" {
		return contracts.StudioShotDubMuxResult{}, apperr.Validation("source shot has no generated video").
			WithMsg("errors.studio.shot_video_required", nil)
	}
	if err := engine.CheckFile(ctx, videoPath, false); err != nil {
		return contracts.StudioShotDubMuxResult{}, err
	}

	audioPath := firstNonEmpty(p.AudioPath, shot.AudioPath)
	if audioPath != "" {
		if err := engine.CheckFile(ctx, audioPath, false); err != nil {
			return contracts.StudioShotDubMuxResult{}, err
		}
	}

	epRoot := s.resolveEpisodeRoot(proj, ep.Code)
	outDir := ""
	ttsDir := ""
	if epRoot != "" {
		outDir = filepath.Join(epRoot, "media", "videos")
		ttsDir = filepath.Join(epRoot, "media", "tts")
		if err := s.ensureGuardedDir(ctx, outDir); err != nil {
			return contracts.StudioShotDubMuxResult{}, err
		}
	}

	assets, aerr := s.repo.ListAssets(ctx, proj.ID)
	if aerr != nil {
		s.log.WarnContext(ctx, "studio: failed to list assets for shot dub mux", "project_id", proj.ID, "error", aerr)
	}
	voiceBySpeaker := buildVoiceBySpeakerMap(assets)
	modelRef, voiceID := resolveShotVoiceConfig(shot, p.ModelRef, proj.DefaultTTSModel, p.Voice, voiceBySpeaker)
	syncJobID := "sync-" + uuid.NewString()
	textForDub := strings.TrimSpace(p.Text)
	if audioPath == "" {
		if textForDub == "" {
			segments := buildShotTTSSegmentsWithProject(proj, shot, p.ModelRef, p.Voice, voiceBySpeaker)
			if len(segments) > 1 {

				ttsCtx := domainmedia.ContextWithUsageMeta(ctx, domainmedia.UsageMeta{
					ProjectID: proj.ID,
					EpisodeID: ep.ID,
					ShotID:    shot.ID,
					JobID:     syncJobID,
					Operation: "tts_dub_mux",
				})
				if ttsDir != "" {
					if derr := s.ensureGuardedDir(ctx, ttsDir); derr != nil {
						return contracts.StudioShotDubMuxResult{}, derr
					}
				}
				ttsOut, terr := s.synthesizeShotTTSSegments(ttsCtx, ttsDir, fmt.Sprintf("shot_%02d_dialogue", shot.Seq), segments, nil)
				if terr != nil {
					return contracts.StudioShotDubMuxResult{}, terr
				}
				audioPath = ttsOut.Path
			} else if len(segments) == 1 {
				textForDub = segments[0].Text
				modelRef = firstNonEmpty(segments[0].ModelRef, modelRef)
				voiceID = firstNonEmpty(segments[0].VoiceID, voiceID)
			}
		}
		if audioPath == "" && textForDub == "" {
			return contracts.StudioShotDubMuxResult{}, apperr.Validation("audio_path or dialogue/narration text is required for dub mux")
		}
	}

	usageCtx := domainmedia.ContextWithUsageMeta(ctx, domainmedia.UsageMeta{
		ProjectID: proj.ID,
		EpisodeID: ep.ID,
		ShotID:    shot.ID,
		JobID:     syncJobID,
		Operation: "tts_dub_mux",
	})

	dubIn := contracts.TTSDubMuxInput{
		VideoPath:      engine.InputRef(videoPath, engine.MediaVideo),
		Text:           textForDub,
		ModelRef:       modelRef,
		Voice:          voiceID,
		OverflowMode:   strings.TrimSpace(p.OverflowMode),
		DuckOriginal:   p.DuckOriginal,
		OriginalVolume: p.OriginalVolume,
		OutputDir:      outDir,
	}
	if audioPath != "" {
		dubIn.AudioPath = engine.InputRef(audioPath, engine.MediaAudio)
	}
	inBytes, merr := json.Marshal(dubIn)
	if merr != nil {
		return contracts.StudioShotDubMuxResult{}, apperr.Internal(merr)
	}
	rawOut, err := s.wf.RunNode(usageCtx, contracts.NodeTypeTTSDubMux, inBytes)
	if err != nil {
		return contracts.StudioShotDubMuxResult{}, err
	}
	var out contracts.TTSDubMuxOutput
	if err := decodeNodeOutput(rawOut, &out); err != nil {
		return contracts.StudioShotDubMuxResult{}, err
	}

	vidAssetID := firstNonEmpty(out.AssetID, s.registerMedia(ctx, "video", contracts.NodeTypeTTSDubMux, out.Path, outDir, out.DurationSec))
	if out.AudioPath != "" {
		shot.AudioPath = out.AudioPath
		if audID := s.registerMedia(ctx, "audio", contracts.NodeTypeTTSDubMux, out.AudioPath, outDir, 0); audID != "" {
			shot.AudioAssetID = audID
		}
	} else if audioPath != "" && shot.AudioPath == "" {
		shot.AudioPath = audioPath
	}
	shot.VideoPath = out.Path
	if vidAssetID != "" {
		shot.VideoAssetID = vidAssetID
	}
	shot.Status = domainstudio.ShotVideoReady
	shot.ErrorText = ""
	if _, uerr := s.repo.UpsertShot(ctx, shot); uerr != nil {
		return contracts.StudioShotDubMuxResult{}, uerr
	}

	costUSD := s.sumLedgerCostForJob(ctx, syncJobID)
	var verDTO *contracts.StudioMediaVersion
	if v := s.recordSelectedVersion(ctx, proj.ID, ep.ID, domainstudio.TargetVideo, shot.ID, vidAssetID, out.Path, contracts.NodeTypeTTSDubMux, firstNonEmpty(textForDub, shotSpeechText(shot)), modelRef, costUSD); v != nil {
		dto := mediaVersionToDTO(*v)
		verDTO = &dto
	}

	if refreshed, lerr := s.repo.ListShots(ctx, ep.ID); lerr == nil {
		s.warnDiskMirror(ctx, "shots.json", s.syncEpisodeShotsToDisk(ctx, proj, ep, refreshed))
	}
	detail, err := s.GetEpisode(ctx, ep.ID)
	if err != nil {
		return contracts.StudioShotDubMuxResult{}, err
	}
	s.emit(contracts.EventStudioEpisodeUpdated, contracts.StudioEpisodeUpdatedEvent{
		ProjectID: proj.ID,
		EpisodeID: ep.ID,
		Stage:     detail.Episode.Stage,
		Reason:    "shot_dub_muxed",
	})
	return contracts.StudioShotDubMuxResult{
		Path:      out.Path,
		AssetID:   vidAssetID,
		AudioPath: out.AudioPath,
		Version:   verDTO,
		Episode:   &detail,
	}, nil
}

// RunShotLipSync executes tool.lipsync_generate on a single shot with preflight approval, usage tracking, and versioning.
func (s *Service) RunShotLipSync(ctx context.Context, p contracts.StudioShotLipSyncPayload) (contracts.StudioShotLipSyncResult, error) {
	if s.repo == nil || s.wf == nil {
		return contracts.StudioShotLipSyncResult{}, apperr.Unavailable("studio dependencies unavailable").
			WithMsg("errors.studio.service_unavailable", nil)
	}
	if err := p.Validate(); err != nil {
		return contracts.StudioShotLipSyncResult{}, err
	}
	ep, err := s.repo.GetEpisode(ctx, strings.TrimSpace(p.EpisodeID))
	if err != nil {
		return contracts.StudioShotLipSyncResult{}, err
	}
	proj, err := s.repo.GetProject(ctx, ep.ProjectID)
	if err != nil {
		return contracts.StudioShotLipSyncResult{}, err
	}
	shot, err := s.repo.GetShot(ctx, strings.TrimSpace(p.ShotID))
	if err != nil {
		return contracts.StudioShotLipSyncResult{}, err
	}
	if shot.EpisodeID != ep.ID {
		return contracts.StudioShotLipSyncResult{}, apperr.Validation("shot does not belong to episode")
	}
	if !proj.AutoApproveBatches && !p.Approved {
		return contracts.StudioShotLipSyncResult{}, apperr.Validation("Shot lip-sync requires approval when auto_approve_batches is disabled").
			WithMsg("errors.studio.approval_required", nil).
			WithDetails(map[string]any{"approval_required": true, "project_id": proj.ID, "episode_id": ep.ID, "shot_id": shot.ID, "stage": "lipsync"})
	}

	videoPath := firstNonEmpty(p.VideoPath, shot.VideoPath)
	if videoPath == "" {
		return contracts.StudioShotLipSyncResult{}, apperr.Validation("source shot has no generated video").
			WithMsg("errors.studio.shot_video_required", nil)
	}
	audioPath := firstNonEmpty(p.AudioPath, shot.AudioPath)
	if audioPath == "" {
		return contracts.StudioShotLipSyncResult{}, apperr.Validation("source shot has no generated audio for lip-sync").
			WithMsg("errors.studio.shot_audio_required", nil)
	}
	if err := engine.CheckFile(ctx, videoPath, false); err != nil {
		return contracts.StudioShotLipSyncResult{}, err
	}
	if err := engine.CheckFile(ctx, audioPath, false); err != nil {
		return contracts.StudioShotLipSyncResult{}, err
	}

	outDir := ""
	if epRoot := s.resolveEpisodeRoot(proj, ep.Code); epRoot != "" {
		outDir = filepath.Join(epRoot, "media", "videos")
		if err := s.ensureGuardedDir(ctx, outDir); err != nil {
			return contracts.StudioShotLipSyncResult{}, err
		}
	}

	syncJobID := "sync-" + uuid.NewString()
	usageCtx := domainmedia.ContextWithUsageMeta(ctx, domainmedia.UsageMeta{
		ProjectID: proj.ID,
		EpisodeID: ep.ID,
		ShotID:    shot.ID,
		JobID:     syncJobID,
		Operation: "lipsync",
	})
	inBytes, merr := json.Marshal(contracts.LipSyncGenerateInput{
		VideoPath: engine.InputRef(videoPath, engine.MediaVideo),
		AudioPath: engine.InputRef(audioPath, engine.MediaAudio),
		ModelRef:  strings.TrimSpace(p.ModelRef),
		FaceIndex: p.FaceIndex,
		Prompt:    strings.TrimSpace(p.Prompt),
		OutputDir: outDir,
	})
	if merr != nil {
		return contracts.StudioShotLipSyncResult{}, apperr.Internal(merr)
	}
	rawOut, err := s.wf.RunNode(usageCtx, contracts.NodeTypeLipSyncGenerate, inBytes)
	if err != nil {
		return contracts.StudioShotLipSyncResult{}, err
	}
	var out contracts.LipSyncGenerateOutput
	if err := decodeNodeOutput(rawOut, &out); err != nil {
		return contracts.StudioShotLipSyncResult{}, err
	}

	vidAssetID := firstNonEmpty(out.AssetID, s.registerMedia(ctx, "video", contracts.NodeTypeLipSyncGenerate, out.Path, outDir, 0))
	shot.VideoPath = out.Path
	if vidAssetID != "" {
		shot.VideoAssetID = vidAssetID
	}
	shot.Status = domainstudio.ShotVideoReady
	shot.ErrorText = ""
	if _, uerr := s.repo.UpsertShot(ctx, shot); uerr != nil {
		return contracts.StudioShotLipSyncResult{}, uerr
	}

	costUSD := s.sumLedgerCostForJob(ctx, syncJobID)
	var verDTO *contracts.StudioMediaVersion
	if v := s.recordSelectedVersion(ctx, proj.ID, ep.ID, domainstudio.TargetLipSyncVideo, shot.ID, vidAssetID, out.Path, contracts.NodeTypeLipSyncGenerate, p.Prompt, strings.TrimSpace(p.ModelRef), costUSD); v != nil {
		dto := mediaVersionToDTO(*v)
		verDTO = &dto
	}

	if refreshed, lerr := s.repo.ListShots(ctx, ep.ID); lerr == nil {
		s.warnDiskMirror(ctx, "shots.json", s.syncEpisodeShotsToDisk(ctx, proj, ep, refreshed))
	}
	detail, err := s.GetEpisode(ctx, ep.ID)
	if err != nil {
		return contracts.StudioShotLipSyncResult{}, err
	}
	s.emit(contracts.EventStudioEpisodeUpdated, contracts.StudioEpisodeUpdatedEvent{
		ProjectID: proj.ID,
		EpisodeID: ep.ID,
		Stage:     detail.Episode.Stage,
		Reason:    "shot_lipsynced",
	})
	return contracts.StudioShotLipSyncResult{
		Path:    out.Path,
		AssetID: vidAssetID,
		Version: verDTO,
		Episode: &detail,
	}, nil
}
