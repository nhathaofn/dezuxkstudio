package studio

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"

	"app/internal/apperr"
	"app/internal/contracts"
	domainbinaries "app/internal/domain/binaries"
	domainprovider "app/internal/domain/provider"
	domainstudio "app/internal/domain/studio"
	"app/internal/fsutil"
)

// GetWorkflowPlan projects deterministic episode readiness (v2), effective project config,
// 6-stage pipeline steps with 2-checkpoint gates, blocking issues, and 4-gate DoD completion.
func (s *Service) GetWorkflowPlan(ctx context.Context, episodeID string) (contracts.StudioWorkflowPlanResult, error) {
	if s.repo == nil {
		return contracts.StudioWorkflowPlanResult{}, apperr.Unavailable("studio repository is unavailable").
			WithMsg("errors.studio.service_unavailable", nil)
	}
	ep, err := s.repo.GetEpisode(ctx, strings.TrimSpace(episodeID))
	if err != nil {
		return contracts.StudioWorkflowPlanResult{}, err
	}
	proj, err := s.repo.GetProject(ctx, ep.ProjectID)
	if err != nil {
		return contracts.StudioWorkflowPlanResult{}, err
	}
	proj.Normalize()
	assets, err := s.repo.ListAssets(ctx, proj.ID)
	if err != nil {
		return contracts.StudioWorkflowPlanResult{}, err
	}
	shots, err := s.repo.ListShots(ctx, ep.ID)
	if err != nil {
		return contracts.StudioWorkflowPlanResult{}, err
	}
	jobs, err := s.repo.ListJobs(ctx, domainstudio.JobFilter{
		EpisodeID: ep.ID,
		Limit:     s.cfg.WorkflowPlanJobScanLimit,
	})
	if err != nil {
		return contracts.StudioWorkflowPlanResult{}, err
	}

	epRoot := s.resolveEpisodeRoot(proj, ep.Code)
	rawScript := s.readGuardedStringFile(ctx, epRoot, ep.RawScriptPath)
	normScript := s.readGuardedNormalizedScriptDomain(ctx, epRoot, ep.ScriptJSONPath)

	finalVideoPath := strings.TrimSpace(ep.FinalVideoPath)
	finalVideoAssetID := strings.TrimSpace(ep.FinalVideoAssetID)
	finalVideoExportedAt := ep.FinalVideoExportedAt
	finalVideoSource := strings.TrimSpace(ep.FinalVideoSource)
	if finalVideoPath == "" {
		if meta := s.readEpisodeDiskMeta(ctx, epRoot); meta != nil {
			finalVideoPath = strings.TrimSpace(meta.FinalVideoPath)
			if finalVideoAssetID == "" {
				finalVideoAssetID = strings.TrimSpace(meta.FinalVideoAssetID)
			}
		}
	}

	effCfg := s.resolveEffectiveConfig(ctx, proj)
	effDTO := effCfg.ToDTO()
	readiness := s.buildReadinessReport(ctx, proj)

	rawChars := utf8.RuneCountInString(strings.TrimSpace(rawScript))
	textReady := readiness.Text.Ready
	authoringMode := "llm_node"
	if !textReady || rawChars > s.cfg.LongScriptChunkChars {
		authoringMode = "agent_direct"
	}

	counts := contracts.StudioWorkflowPlanCounts{
		Assets: len(assets),
		Shots:  len(shots),
	}
	if normScript != nil {
		counts.Scenes = len(normScript.Scenes)
		for _, sc := range normScript.Scenes {
			counts.Beats += len(sc.Beats)
		}
	}

	blockingIssues := []contracts.StudioBlockingIssue{}
	if !readiness.Image.Ready && s.readiness != nil {
		blockingIssues = append(blockingIssues, contracts.StudioBlockingIssue{
			Code:     "image_provider_not_ready",
			Severity: "warn",
			Message:  firstNonEmpty(readiness.Image.Reason, "No active image generation provider configured"),
			FixHint:  "Configure an image provider in /settings -> Providers",
		})
	}
	if !readiness.Video.Ready && s.readiness != nil {
		blockingIssues = append(blockingIssues, contracts.StudioBlockingIssue{
			Code:     "video_provider_not_ready",
			Severity: "warn",
			Message:  firstNonEmpty(readiness.Video.Reason, "No active video generation provider configured"),
			FixHint:  "Configure a video provider in /settings -> Providers",
		})
	}
	if !readiness.FFmpeg.Ready && s.readiness != nil {
		blockingIssues = append(blockingIssues, contracts.StudioBlockingIssue{
			Code:     "ffmpeg_missing",
			Severity: "warn",
			Message:  firstNonEmpty(readiness.FFmpeg.Reason, "FFmpeg executable is missing"),
			FixHint:  "Download or set FFmpeg in /settings -> Tools",
		})
	}

	missingAssetIDs := []string{}
	for _, a := range assets {
		if strings.TrimSpace(a.PrimaryPath) != "" {
			counts.AssetsReady++
		} else {
			missingAssetIDs = append(missingAssetIDs, a.ID)
		}
	}

	missingKeyframeShotIDs := []string{}
	missingVideoShotIDs := []string{}
	missingTTSShotIDs := []string{}
	qcFailedShotIDs := []string{}
	var latestShotUpdatedAt int64

	for _, sh := range shots {
		if sh.UpdatedAt > latestShotUpdatedAt {
			latestShotUpdatedAt = sh.UpdatedAt
		}
		if strings.TrimSpace(sh.KeyframePath) != "" {
			counts.KeyframesReady++
		} else {
			missingKeyframeShotIDs = append(missingKeyframeShotIDs, sh.ID)
		}
		if strings.TrimSpace(sh.VideoPath) != "" {
			counts.VideosReady++
		} else {
			missingVideoShotIDs = append(missingVideoShotIDs, sh.ID)
		}
		if ShotRequiresTTS(proj, sh) {
			if strings.TrimSpace(sh.AudioPath) != "" {
				counts.TTSReady++
			} else {
				missingTTSShotIDs = append(missingTTSShotIDs, sh.ID)
			}
		} else if shotSpeechText(sh) != "" && strings.TrimSpace(sh.AudioPath) != "" {
			counts.TTSReady++
		}

		// Prompt & speech integrity checks
		if strings.TrimSpace(sh.ImagePrompt) == "" && strings.TrimSpace(sh.VideoPrompt) == "" {
			blockingIssues = append(blockingIssues, contracts.StudioBlockingIssue{
				Code:     "missing_shot_prompt",
				Severity: "error",
				TargetID: sh.ID,
				Message:  fmt.Sprintf("Shot #%d is missing both image_prompt and video_prompt", sh.Seq),
				FixHint:  "Author image_prompt and video_prompt via studio_shot_upsert or studio_shots_batch_upsert",
			})
		}
		if err := domainstudio.ValidateShotSpeechExclusive(sh.NarrationText, sh.Dialogues); err != nil {
			blockingIssues = append(blockingIssues, contracts.StudioBlockingIssue{
				Code:     "dual_speech_conflict",
				Severity: "error",
				TargetID: sh.ID,
				Message:  fmt.Sprintf("Shot #%d mixes narration_text and dialogues", sh.Seq),
				FixHint:  "Split narration and character dialogue onto separate shots",
			})
		}
		if len(effCfg.VideoAllowedDurations) > 0 && !slices.Contains(effCfg.VideoAllowedDurations, sh.DurationSec) {
			blockingIssues = append(blockingIssues, contracts.StudioBlockingIssue{
				Code:     "invalid_shot_duration",
				Severity: "warn",
				TargetID: sh.ID,
				Message:  fmt.Sprintf("Shot #%d duration %ds is not in target video model allowed durations %v", sh.Seq, sh.DurationSec, effCfg.VideoAllowedDurations),
				FixHint:  fmt.Sprintf("Adjust duration_sec to %ds", ClampDurationSec(sh.DurationSec, effCfg.VideoAllowedDurations)),
			})
		}
		if _, refIssues := resolveShotAssetReferences(sh, assets); len(refIssues) > 0 {
			blockingIssues = append(blockingIssues, refIssues...)
		}

		// Gate 2: Check latest QC report for shot video/keyframe unless waived.
		if !sh.QCWaived {
			qcFailed := false
			if rep, qerr := s.repo.GetLatestQCReport(ctx, domainstudio.TargetVideo, sh.ID); qerr == nil && rep.Verdict == domainstudio.QCFail {
				qcFailed = true
			} else if rep, qerr := s.repo.GetLatestQCReport(ctx, domainstudio.TargetKeyframe, sh.ID); qerr == nil && rep.Verdict == domainstudio.QCFail {
				qcFailed = true
			}
			if qcFailed {
				counts.QCFailed++
				qcFailedShotIDs = append(qcFailedShotIDs, sh.ID)
				blockingIssues = append(blockingIssues, contracts.StudioBlockingIssue{
					Code:     "qc_failed",
					Severity: "error",
					TargetID: sh.ID,
					Message:  fmt.Sprintf("Shot #%d failed latest QC review and has not been repaired or waived", sh.Seq),
					FixHint:  "Repair via studio_mask_edit / regenerate shot, or set qc_waived=true after manual confirmation",
				})
			}
		}
	}

	if len(missingTTSShotIDs) > 0 && !readiness.TTS.Ready && s.readiness != nil {
		blockingIssues = append(blockingIssues, contracts.StudioBlockingIssue{
			Code:     "tts_provider_not_ready",
			Severity: "error",
			Message:  firstNonEmpty(readiness.TTS.Reason, "TTS provider is required by project audio_strategy but not configured"),
			FixHint:  "Configure a TTS provider in /settings -> Providers",
		})
	}

	failedJobIDs := []string{}
	activeVisualJobs := false
	activeProdJobs := false
	for _, j := range jobs {
		switch j.Status {
		case domainstudio.JobQueued, domainstudio.JobSubmitted, domainstudio.JobPolling:
			counts.QueueActive++
			if j.JobKind == domainstudio.JobImage {
				activeVisualJobs = true
			} else {
				activeProdJobs = true
			}
		case domainstudio.JobFailed:
			counts.QueueFailed++
			failedJobIDs = append(failedJobIDs, j.ID)
		}
	}

	// Gate 4: Export existence & freshness check.
	exportExists := finalVideoPath != "" && fsutil.IsFile(finalVideoPath)
	exportStale := false
	if finalVideoPath != "" && !exportExists {
		blockingIssues = append(blockingIssues, contracts.StudioBlockingIssue{
			Code:     "export_file_missing",
			Severity: "error",
			TargetID: ep.ID,
			Message:  "Recorded final exported video file no longer exists on disk",
			FixHint:  "Re-export via concat_video or /editor export",
		})
	}
	if exportExists && finalVideoExportedAt > 0 && latestShotUpdatedAt > finalVideoExportedAt {
		exportStale = true
		blockingIssues = append(blockingIssues, contracts.StudioBlockingIssue{
			Code:     "export_stale",
			Severity: "error",
			TargetID: ep.ID,
			Message:  "One or more storyboard shots were modified after the last final video export",
			FixHint:  "Re-export the episode via concat_video or /editor export so the final MP4 reflects the latest shots",
		})
	}

	exportStatus := &contracts.StudioExportStatus{
		Path:                finalVideoPath,
		AssetID:             finalVideoAssetID,
		Source:              finalVideoSource,
		Exists:              exportExists,
		Stale:               exportStale,
		ExportedAt:          finalVideoExportedAt,
		LatestShotUpdatedAt: latestShotUpdatedAt,
	}

	steps := buildPipelineSteps(
		proj, rawChars, normScript, counts,
		missingAssetIDs, missingKeyframeShotIDs, missingVideoShotIDs, missingTTSShotIDs,
		qcFailedShotIDs, activeVisualJobs, activeProdJobs, exportStatus,
	)

	next := computeWorkflowNextAction(
		ep, proj, rawChars, normScript, authoringMode, textReady, s.cfg.LongScriptChunkChars,
		counts, missingAssetIDs, missingKeyframeShotIDs, missingVideoShotIDs, missingTTSShotIDs,
		qcFailedShotIDs, failedJobIDs, exportStatus,
	)

	return contracts.StudioWorkflowPlanResult{
		ProjectID:                proj.ID,
		EpisodeID:                ep.ID,
		Stage:                    ep.Stage,
		RawScriptChars:           rawChars,
		LongScriptChunkChars:     s.cfg.LongScriptChunkChars,
		TextProviderReady:        textReady,
		RecommendedAuthoringMode: authoringMode,
		EffectiveConfig:          &effDTO,
		Readiness:                &readiness,
		PipelineSteps:            steps,
		BlockingIssues:           blockingIssues,
		ExportStatus:             exportStatus,
		Counts:                   counts,
		MissingAssetIDs:          missingAssetIDs,
		MissingKeyframeShotIDs:   missingKeyframeShotIDs,
		MissingVideoShotIDs:      missingVideoShotIDs,
		MissingTTSShotIDs:        missingTTSShotIDs,
		FailedJobIDs:             failedJobIDs,
		NextAction:               next,
	}, nil
}

func (s *Service) buildReadinessReport(ctx context.Context, proj domainstudio.Project) contracts.StudioReadinessReport {
	if s.readiness != nil {
		textR := s.readiness.CheckCapabilityReadiness(ctx, domainprovider.PurposeText, proj.DefaultTextModel)
		if !textR.Ready && strings.TrimSpace(proj.DefaultTextModel) != "" {
			textR.Ready = true
			textR.Model = proj.DefaultTextModel
		}
		return contracts.StudioReadinessReport{
			Text:    textR,
			Image:   s.readiness.CheckCapabilityReadiness(ctx, domainprovider.PurposeImage, proj.DefaultImageModel),
			Video:   s.readiness.CheckCapabilityReadiness(ctx, domainprovider.PurposeVideo, proj.DefaultVideoModel),
			TTS:     s.readiness.CheckCapabilityReadiness(ctx, domainprovider.PurposeTTS, proj.DefaultTTSModel),
			FFmpeg:  s.readiness.CheckBinaryReadiness(ctx, domainbinaries.IDFFmpeg),
			FFprobe: s.readiness.CheckBinaryReadiness(ctx, domainbinaries.IDFFprobe),
		}
	}
	textReady := strings.TrimSpace(proj.DefaultTextModel) != ""
	if s.textReadiness != nil {
		textReady = s.textReadiness.IsTextProviderReady(ctx) || textReady
	}
	return contracts.StudioReadinessReport{
		Text:    contracts.StudioCapabilityReadiness{Ready: textReady, Model: proj.DefaultTextModel},
		Image:   contracts.StudioCapabilityReadiness{Ready: strings.TrimSpace(proj.DefaultImageModel) != "", Model: proj.DefaultImageModel},
		Video:   contracts.StudioCapabilityReadiness{Ready: strings.TrimSpace(proj.DefaultVideoModel) != "", Model: proj.DefaultVideoModel},
		TTS:     contracts.StudioCapabilityReadiness{Ready: strings.TrimSpace(proj.DefaultTTSModel) != "", Model: proj.DefaultTTSModel},
		FFmpeg:  contracts.StudioCapabilityReadiness{Ready: true},
		FFprobe: contracts.StudioCapabilityReadiness{Ready: true},
	}
}

func buildPipelineSteps(
	proj domainstudio.Project,
	rawChars int,
	normScript *domainstudio.NormalizedScript,
	counts contracts.StudioWorkflowPlanCounts,
	missingAssetIDs, missingKeyframeShotIDs, missingVideoShotIDs, missingTTSShotIDs, qcFailedShotIDs []string,
	activeVisualJobs, activeProdJobs bool,
	exportStatus *contracts.StudioExportStatus,
) []contracts.StudioPipelineStep {
	isR2V := proj.ProductionMode == domainstudio.ModeR2V
	intakeDone := rawChars > 0 || normScript != nil || counts.Shots > 0
	directorDone := counts.Shots > 0 && (counts.Assets > 0 || normScript == nil)
	visualsDone := directorDone && len(missingAssetIDs) == 0 && (isR2V || len(missingKeyframeShotIDs) == 0)
	prodDone := visualsDone && len(missingVideoShotIDs) == 0 && len(missingTTSShotIDs) == 0
	qcDone := prodDone && len(qcFailedShotIDs) == 0
	exportDone := qcDone && exportStatus != nil && exportStatus.Exists && !exportStatus.Stale

	stepStatus := func(done, prevDone, running, needsGate bool) string {
		if done {
			return "done"
		}
		if running {
			return "running"
		}
		if !prevDone {
			return "blocked"
		}
		if needsGate && !proj.AutoApproveBatches {
			return "needs_approval"
		}
		return "ready"
	}

	qcStatus := "blocked"
	if prodDone {
		if len(qcFailedShotIDs) > 0 {
			qcStatus = "blocked"
		} else {
			qcStatus = "done"
		}
	}

	return []contracts.StudioPipelineStep{
		{
			ID:      "intake_script",
			Status:  stepStatus(intakeDone, true, false, false),
			Summary: fmt.Sprintf("Raw script: %d chars", rawChars),
		},
		{
			ID:      "director_and_prompts",
			Status:  stepStatus(directorDone, intakeDone, false, false),
			Summary: fmt.Sprintf("%d scenes, %d assets, %d shots", counts.Scenes, counts.Assets, counts.Shots),
		},
		{
			ID:             "generate_visuals",
			Status:         stepStatus(visualsDone, directorDone, activeVisualJobs, true),
			CheckpointGate: "checkpoint_1_visuals",
			Summary:        fmt.Sprintf("Assets %d/%d, Keyframes %d/%d", counts.AssetsReady, counts.Assets, counts.KeyframesReady, counts.Shots),
		},
		{
			ID:             "generate_production",
			Status:         stepStatus(prodDone, visualsDone, activeProdJobs, true),
			CheckpointGate: "checkpoint_2_production",
			Summary:        fmt.Sprintf("Videos %d/%d, TTS missing %d", counts.VideosReady, counts.Shots, len(missingTTSShotIDs)),
		},
		{
			ID:      "qc_review",
			Status:  qcStatus,
			Summary: fmt.Sprintf("QC failed shots: %d", len(qcFailedShotIDs)),
		},
		{
			ID:      "final_export",
			Status:  stepStatus(exportDone, qcDone, false, false),
			Summary: exportSummaryText(exportStatus),
		},
	}
}

func exportSummaryText(es *contracts.StudioExportStatus) string {
	if es == nil || es.Path == "" {
		return "Not exported yet"
	}
	if !es.Exists {
		return "Export file missing on disk"
	}
	if es.Stale {
		return fmt.Sprintf("Export (%s) is stale after recent shot edits", firstNonEmpty(es.Source, "video"))
	}
	return fmt.Sprintf("Exported via %s", firstNonEmpty(es.Source, "video"))
}

func computeWorkflowNextAction(
	ep domainstudio.Episode,
	proj domainstudio.Project,
	rawChars int,
	normScript *domainstudio.NormalizedScript,
	authoringMode string,
	textReady bool,
	longChunkChars int,
	counts contracts.StudioWorkflowPlanCounts,
	missingAssetIDs, missingKeyframeShotIDs, missingVideoShotIDs, missingTTSShotIDs, qcFailedShotIDs, failedJobIDs []string,
	exportStatus *contracts.StudioExportStatus,
) contracts.StudioWorkflowNextAction {
	if rawChars == 0 && normScript == nil && counts.Shots == 0 {
		return contracts.StudioWorkflowNextAction{
			Action:        "save_script",
			Reason:        "Episode has no raw or normalized script yet.",
			SuggestedTool: "studio_save_script",
			SuggestedArgs: map[string]any{"episode_id": ep.ID},
		}
	}
	if normScript == nil && counts.Shots == 0 {
		if authoringMode == "agent_direct" {
			reason := "No PurposeText LLM provider is configured; author normalized_script directly."
			if textReady && rawChars > longChunkChars {
				reason = "Raw script exceeds long_script_chunk_chars; chunk and author directly with script-analyst."
			}
			return contracts.StudioWorkflowNextAction{
				Action:        "author_direct",
				Reason:        reason,
				SuggestedTool: "studio_save_script",
				SuggestedArgs: map[string]any{"episode_id": ep.ID},
			}
		}
		return contracts.StudioWorkflowNextAction{
			Action:        "script_normalize",
			Reason:        "Raw screenplay is ready for LLM normalization.",
			SuggestedTool: "studio_episode_run_stage",
			SuggestedArgs: map[string]any{"episode_id": ep.ID, "stage": "script_normalize"},
		}
	}
	if counts.Assets == 0 && normScript != nil {
		if authoringMode == "agent_direct" {
			return contracts.StudioWorkflowNextAction{
				Action:        "extract_assets_direct",
				Reason:        "Author Asset Bible entries directly via studio_asset_upsert.",
				SuggestedTool: "studio_asset_upsert",
				SuggestedArgs: map[string]any{"project_id": proj.ID},
			}
		}
		return contracts.StudioWorkflowNextAction{
			Action:        "extract_assets",
			Reason:        "Normalized script is ready for asset bible extraction.",
			SuggestedTool: "studio_episode_run_stage",
			SuggestedArgs: map[string]any{"episode_id": ep.ID, "stage": "extract_assets"},
		}
	}
	if counts.Shots == 0 {
		if authoringMode == "agent_direct" {
			return contracts.StudioWorkflowNextAction{
				Action:        "author_shots_direct",
				Reason:        "Author storyboard shots directly in batches via studio_shots_batch_upsert.",
				SuggestedTool: "studio_shots_batch_upsert",
				SuggestedArgs: map[string]any{"episode_id": ep.ID},
			}
		}
		return contracts.StudioWorkflowNextAction{
			Action:        "author_shots",
			Reason:        "Normalized script and assets are ready for storyboard shot authoring.",
			SuggestedTool: "studio_episode_run_stage",
			SuggestedArgs: map[string]any{"episode_id": ep.ID, "stage": "author_shots"},
		}
	}
	if counts.QueueActive > 0 {
		return contracts.StudioWorkflowNextAction{
			Action:        "queue_wait",
			Reason:        "Background durable queue jobs are still active for this episode.",
			SuggestedTool: "studio_queue_wait",
			SuggestedArgs: map[string]any{"episode_id": ep.ID},
		}
	}

	cp1 := ""
	cp2 := ""
	if !proj.AutoApproveBatches {
		cp1 = "checkpoint_1_visuals"
		cp2 = "checkpoint_2_production"
	}

	if len(missingAssetIDs) > 0 {
		return contracts.StudioWorkflowNextAction{
			Action:             "generate_assets",
			Reason:             "Asset Bible entries are missing reference images.",
			SuggestedTool:      "studio_queue_enqueue",
			SuggestedArgs:      map[string]any{"episode_id": ep.ID, "stage": "generate_assets", "asset_ids": missingAssetIDs},
			CheckpointRequired: cp1,
		}
	}
	if proj.ProductionMode != domainstudio.ModeR2V && len(missingKeyframeShotIDs) > 0 {
		return contracts.StudioWorkflowNextAction{
			Action:             "generate_keyframes",
			Reason:             "Storyboard shots are missing start keyframes.",
			SuggestedTool:      "studio_queue_enqueue",
			SuggestedArgs:      map[string]any{"episode_id": ep.ID, "stage": "generate_keyframes", "shot_ids": missingKeyframeShotIDs},
			CheckpointRequired: cp1,
		}
	}
	if len(missingVideoShotIDs) > 0 {
		return contracts.StudioWorkflowNextAction{
			Action:             "generate_videos",
			Reason:             "Storyboard shots are missing rendered video clips.",
			SuggestedTool:      "studio_queue_enqueue",
			SuggestedArgs:      map[string]any{"episode_id": ep.ID, "stage": "generate_videos", "shot_ids": missingVideoShotIDs},
			CheckpointRequired: cp2,
		}
	}
	if len(missingTTSShotIDs) > 0 {
		return contracts.StudioWorkflowNextAction{
			Action:             "generate_tts",
			Reason:             "Shots requiring TTS under project audio_strategy are missing synthesized audio.",
			SuggestedTool:      "studio_queue_enqueue",
			SuggestedArgs:      map[string]any{"episode_id": ep.ID, "stage": "generate_tts", "shot_ids": missingTTSShotIDs},
			CheckpointRequired: cp2,
		}
	}
	if len(failedJobIDs) > 0 {
		return contracts.StudioWorkflowNextAction{
			Action:        "review_failed_jobs",
			Reason:        "One or more queue jobs failed and need inspection or retry.",
			SuggestedTool: "studio_queue_list",
			SuggestedArgs: map[string]any{"episode_id": ep.ID, "status": "failed"},
		}
	}
	if len(qcFailedShotIDs) > 0 {
		return contracts.StudioWorkflowNextAction{
			Action:        "fix_qc_failed",
			Reason:        "One or more shots failed QC review and must be repaired or explicitly waived before completion.",
			SuggestedTool: "studio_inspect_shots",
			SuggestedArgs: map[string]any{"episode_id": ep.ID, "shot_ids": qcFailedShotIDs},
		}
	}
	if exportStatus == nil || !exportStatus.Exists || exportStatus.Stale {
		reason := "Shot media is ready; run quick concat_video export or open in Video Editor (editor_open_from_studio) for multi-track editing."
		if exportStatus != nil && exportStatus.Stale {
			reason = "Existing final video export is stale because shots were updated afterward; re-export via concat_video or /editor."
		} else if exportStatus != nil && exportStatus.Path != "" && !exportStatus.Exists {
			reason = "Previously exported final video file is missing on disk; re-export via concat_video or /editor."
		}
		return contracts.StudioWorkflowNextAction{
			Action:        "concat_video",
			Reason:        reason,
			SuggestedTool: "studio_episode_run_stage",
			SuggestedArgs: map[string]any{"episode_id": ep.ID, "stage": "concat_video", "approved": true},
		}
	}
	return contracts.StudioWorkflowNextAction{
		Action: "complete",
		Reason: "All 4 DoD gates satisfied: media, QC, audio strategy, and fresh final export are complete.",
	}
}
