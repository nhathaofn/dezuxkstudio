package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"mime"
	"os"
	"path/filepath"
	"strings"

	"app/internal/contracts"
	domainstudio "app/internal/domain/studio"
	"app/internal/engine"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type studioWorkflowPlanToolInput struct {
	EpisodeID string `json:"episode_id" jsonschema:"Studio episode ID"`
}

type studioShotBatchDialogueInput struct {
	Speaker  string `json:"speaker" jsonschema:"Speaker name or asset tag"`
	Line     string `json:"line" jsonschema:"Spoken dialogue line"`
	Emotion  string `json:"emotion,omitempty" jsonschema:"Optional emotion cue"`
	Cue      string `json:"cue,omitempty" jsonschema:"Optional acting cue"`
	Delivery string `json:"delivery,omitempty" jsonschema:"spoken|whisper|shout|inner_thought|off_screen"`
}

type studioShotBatchItemToolInput struct {
	ID            string                         `json:"id,omitempty" jsonschema:"Optional existing shot ID to update"`
	Seq           *int                           `json:"seq,omitempty" jsonschema:"Optional 1-based sequence number"`
	SceneCode     string                         `json:"scene_code,omitempty" jsonschema:"Scene code e.g. S01"`
	Title         string                         `json:"title,omitempty" jsonschema:"Concise shot title or beat summary"`
	ShotMode      string                         `json:"shot_mode,omitempty" jsonschema:"single|grid_2x2|grid_3x3|r2v"`
	DurationSec   *int                           `json:"duration_sec,omitempty" jsonschema:"Shot duration in integer seconds"`
	ImagePrompt   *string                        `json:"image_prompt,omitempty" jsonschema:"Keyframe image generation prompt"`
	VideoPrompt   *string                        `json:"video_prompt,omitempty" jsonschema:"Video motion/camera prompt"`
	DirectorNotes *contracts.StudioDirectorNotes `json:"director_notes,omitempty" jsonschema:"Structured cinematography and acting direction notes"`
	NarrationText *string                        `json:"narration_text,omitempty" jsonschema:"Narration line for this shot"`
	NarrationKind *string                        `json:"narration_kind,omitempty" jsonschema:"narration|commentary"`
	NarrationTone *string                        `json:"narration_tone,omitempty" jsonschema:"Tone/style cue for narration TTS"`
	Dialogues     []studioShotBatchDialogueInput `json:"dialogues,omitempty" jsonschema:"Optional speaker dialogue lines with delivery mode"`
	RefAssetTags  []string                       `json:"ref_asset_tags,omitempty" jsonschema:"Referenced @AssetTags e.g. @Minh"`
	QCWaived      *bool                          `json:"qc_waived,omitempty" jsonschema:"Set true only after user explicitly waives QC failure"`
}

type studioImportScriptFileToolInput struct {
	EpisodeID     string `json:"episode_id,omitempty" jsonschema:"Optional studio episode ID to save imported script directly into raw_screenplay.txt"`
	FilePath      string `json:"file_path" jsonschema:"Trusted local path to a screenplay/document file (.txt, .md, .srt, .docx, .pdf, .rtf, .odt)"`
	SaveToEpisode *bool  `json:"save_to_episode,omitempty" jsonschema:"When episode_id is set, save directly to raw_screenplay.txt (default true)"`
}

type studioShotsBatchUpsertToolInput struct {
	EpisodeID  string                         `json:"episode_id" jsonschema:"Studio episode ID"`
	Shots      []studioShotBatchItemToolInput `json:"shots" jsonschema:"Ordered batch of shots to create, update, or replace"`
	ReplaceAll bool                           `json:"replace_all,omitempty" jsonschema:"If true, replaces all existing shots in the episode (requires approval if shots exist)"`
	Compact    *bool                          `json:"compact,omitempty" jsonschema:"Optional compact receipt override (true forces compact receipt, false forces full shot list; defaults to auto-compact above threshold)"`
}

type studioAssetRenameToolInput struct {
	ProjectID  string `json:"project_id" jsonschema:"Studio project ID"`
	AssetID    string `json:"asset_id" jsonschema:"Studio asset ID"`
	NewName    string `json:"new_name,omitempty" jsonschema:"Optional new asset display name"`
	NewCodeTag string `json:"new_code_tag" jsonschema:"New script @tag (e.g. @MinhHero) to rewrite across scripts and shots"`
	DryRun     bool   `json:"dry_run,omitempty" jsonschema:"Preview impacted episodes/shots without modifying state"`
}

type studioAssetMergeToolInput struct {
	ProjectID     string `json:"project_id" jsonschema:"Studio project ID"`
	SourceAssetID string `json:"source_asset_id" jsonschema:"Duplicate/source asset ID to merge and remove"`
	TargetAssetID string `json:"target_asset_id" jsonschema:"Surviving target asset ID"`
	DryRun        bool   `json:"dry_run,omitempty" jsonschema:"Preview impacted episodes/shots without deleting or modifying state"`
}

type studioInspectShotsToolInput struct {
	EpisodeID      string   `json:"episode_id" jsonschema:"Studio episode ID"`
	ShotIDs        []string `json:"shot_ids,omitempty" jsonschema:"Optional shot IDs filter (defaults to all video-ready shots)"`
	MaxFrames      int      `json:"max_frames,omitempty" jsonschema:"Optional max frames to sample per shot (bounded by StudioConfig)"`
	FramesPerSheet int      `json:"frames_per_sheet,omitempty" jsonschema:"Optional tiles per composite JPEG sheet (bounded by StudioConfig)"`
	IncludeSignals *bool    `json:"include_signals,omitempty" jsonschema:"Extract blackdetect/freezedetect/scenedetect signals (default true)"`
}

type studioQueueWaitToolInput struct {
	ProjectID  string   `json:"project_id,omitempty" jsonschema:"Studio project ID (required unless episode_id or job_ids provided)"`
	EpisodeID  string   `json:"episode_id,omitempty" jsonschema:"Studio episode ID"`
	JobIDs     []string `json:"job_ids,omitempty" jsonschema:"Optional subset of job IDs to await"`
	TimeoutSec int      `json:"timeout_sec,omitempty" jsonschema:"Max wait time in seconds (bounded by StudioConfig queue_wait_max_duration)"`
}

func (s *Service) registerStudioTier123Tools(server *mcpToolset) {
	addMCPTool(server, "studio_workflow_plan",
		"Inspect episode readiness, missing artifacts, speech issues, configured text/image/video/TTS providers, and recommended next steps.",
		func(ctx context.Context, in studioWorkflowPlanToolInput) (*mcp.CallToolResult, any, error) {
			if s.studio == nil {
				return mcpError("studio service is unavailable")
			}
			t123, ok := s.studio.(StudioTier123Manager)
			if !ok {
				return mcpError("studio workflow plan unavailable")
			}
			epID := strings.TrimSpace(in.EpisodeID)
			if epID == "" {
				return mcpError("episode_id is required")
			}
			res, err := t123.GetWorkflowPlan(engine.WithFileGuard(ctx, s.CheckTrustedFile), epID)
			if err != nil {
				return mcpError(err.Error())
			}
			return mcpJSON(res)
		})

	addMCPTool(server, "studio_import_script_file",
		"Parse a local screenplay file (.txt, .md, .srt, .docx, .pdf, .rtf, .odt) using docparse on the backend and optionally save it directly into an episode's raw_screenplay.txt without bloating chat tokens.",
		func(ctx context.Context, in studioImportScriptFileToolInput) (*mcp.CallToolResult, any, error) {
			if s.studio == nil {
				return mcpError("studio service is unavailable")
			}
			t123, ok := s.studio.(StudioTier123Manager)
			if !ok {
				return mcpError("studio script import unavailable")
			}
			rawPath := strings.TrimSpace(in.FilePath)
			if rawPath == "" {
				return mcpError("file_path is required")
			}
			if s.policy != nil {
				resolved, verr := s.policy.ValidateDocumentRead(rawPath)
				if verr != nil {
					resolved, verr = s.policy.ValidateRead(rawPath)
				}
				if verr != nil {
					return mcpError(verr.Error())
				}
				rawPath = resolved
			}
			res, err := t123.ImportScriptFile(engine.WithFileGuard(ctx, s.CheckTrustedFile), contracts.StudioImportScriptFilePayload{
				EpisodeID:     strings.TrimSpace(in.EpisodeID),
				FilePath:      rawPath,
				SaveToEpisode: in.SaveToEpisode,
			})
			if err != nil {
				return mcpError(err.Error())
			}
			// Return compact summary without dumping gigantic raw text into chat context!
			summary := map[string]any{
				"file_name": res.FileName,
				"format":    res.Format,
				"chars":     res.Chars,
				"preview":   res.Preview,
				"truncated": res.Truncated,
				"saved":     res.Saved,
			}
			if res.Episode != nil {
				if res.Saved {
					s.invalidateStudioPhaseApprovals(res.Episode.Episode.ID)
				}
				summary["episode_id"] = res.Episode.Episode.ID
				summary["project_id"] = res.Episode.Project.ID
				summary["raw_script_path"] = res.Episode.Episode.RawScriptPath
			}
			return mcpJSON(summary)
		})

	addMCPTool(server, "studio_shots_batch_upsert",
		"Batch create, update, or atomically replace episode storyboard shots (validates ordering and limits against StudioConfig).",
		func(ctx context.Context, in studioShotsBatchUpsertToolInput) (*mcp.CallToolResult, any, error) {
			if s.studio == nil {
				return mcpError("studio service is unavailable")
			}
			t123, ok := s.studio.(StudioTier123Manager)
			if !ok {
				return mcpError("studio batch shot upsert unavailable")
			}
			items := make([]contracts.StudioShotBatchItem, 0, len(in.Shots))
			for _, item := range in.Shots {
				var dialogues []contracts.StudioDialogueLine
				if len(item.Dialogues) > 0 {
					dialogues = make([]contracts.StudioDialogueLine, 0, len(item.Dialogues))
					for _, d := range item.Dialogues {
						dialogues = append(dialogues, contracts.StudioDialogueLine{
							Speaker:  strings.TrimSpace(d.Speaker),
							Line:     d.Line,
							Emotion:  strings.TrimSpace(d.Emotion),
							Cue:      strings.TrimSpace(d.Cue),
							Delivery: domainstudio.SpeechDelivery(strings.TrimSpace(d.Delivery)),
						})
					}
				}
				var narKindPtr *domainstudio.NarrationKind
				if item.NarrationKind != nil && strings.TrimSpace(*item.NarrationKind) != "" {
					nk := domainstudio.NarrationKind(strings.TrimSpace(*item.NarrationKind))
					narKindPtr = &nk
				}
				items = append(items, contracts.StudioShotBatchItem{
					ID:            strings.TrimSpace(item.ID),
					Seq:           item.Seq,
					SceneCode:     strings.TrimSpace(item.SceneCode),
					Title:         strings.TrimSpace(item.Title),
					ShotMode:      domainstudio.ShotMode(strings.TrimSpace(item.ShotMode)),
					DurationSec:   item.DurationSec,
					ImagePrompt:   item.ImagePrompt,
					VideoPrompt:   item.VideoPrompt,
					DirectorNotes: item.DirectorNotes,
					NarrationText: item.NarrationText,
					NarrationKind: narKindPtr,
					NarrationTone: item.NarrationTone,
					Dialogues:     dialogues,
					RefAssetTags:  item.RefAssetTags,
					QCWaived:      item.QCWaived,
				})
			}
			p := contracts.StudioShotsBatchUpsertPayload{
				EpisodeID:  strings.TrimSpace(in.EpisodeID),
				Shots:      items,
				ReplaceAll: in.ReplaceAll,
			}
			if err := p.Validate(); err != nil {
				return mcpError(err.Error())
			}
			guardedCtx := engine.WithFileGuard(ctx, s.CheckTrustedFile)
			if p.ReplaceAll {
				epDetail, err := s.studio.GetEpisode(guardedCtx, p.EpisodeID)
				if err != nil {
					return mcpError(err.Error())
				}
				if len(epDetail.Shots) > 0 {
					prep := s.studioProjectPrep(epDetail.Project)
					if !epDetail.Project.AutoApproveBatches || !allFileTargetsTrusted(s.policy, prep) {
						return s.needsApproval(ctx, "studio_shots_batch_upsert", "", p, "Replace episode shots",
							fmt.Sprintf("Replace all %d existing shots in %s / %s with %d shots",
								len(epDetail.Shots), epDetail.Project.Title, epDetail.Episode.Code, len(p.Shots)),
							func(execCtx context.Context) (any, error) {
								res, berr := t123.BatchUpsertShots(engine.WithFileGuard(execCtx, s.CheckTrustedFile), p)
								if berr != nil {
									return nil, berr
								}
								s.invalidateStudioPhaseApprovals(p.EpisodeID)
								return s.projectBatchUpsertPayloadResult(p, res, nil, false, nil), nil
							})
					}
				}
			}
			_, _, needsBeforeSnapshot := collectBatchTargetRefs(p)
			var preExistingIDs map[string]bool
			if needsBeforeSnapshot {
				preExistingIDs = s.snapshotEpisodeShotIDs(guardedCtx, p.EpisodeID)
			}
			res, err := t123.BatchUpsertShots(guardedCtx, p)
			if err != nil {
				return mcpError(err.Error())
			}
			s.invalidateStudioPhaseApprovals(p.EpisodeID)
			return mcpJSON(s.projectBatchUpsertPayloadResult(p, res, preExistingIDs, needsBeforeSnapshot, in.Compact))
		})

	addMCPTool(server, "studio_asset_rename",
		"Rename a studio asset and cascade its @tag and speaker references across scripts and shots (supports dry_run).",
		func(ctx context.Context, in studioAssetRenameToolInput) (*mcp.CallToolResult, any, error) {
			if s.studio == nil {
				return mcpError("studio service is unavailable")
			}
			t123, ok := s.studio.(StudioTier123Manager)
			if !ok {
				return mcpError("studio asset rename unavailable")
			}
			p := contracts.StudioAssetRenamePayload{
				ProjectID:  strings.TrimSpace(in.ProjectID),
				AssetID:    strings.TrimSpace(in.AssetID),
				NewName:    strings.TrimSpace(in.NewName),
				NewCodeTag: strings.TrimSpace(in.NewCodeTag),
				DryRun:     in.DryRun,
			}
			if err := p.Validate(); err != nil {
				return mcpError(err.Error())
			}
			res, err := t123.RenameAsset(engine.WithFileGuard(ctx, s.CheckTrustedFile), p)
			if err != nil {
				return mcpError(err.Error())
			}
			return mcpJSON(res)
		})

	addMCPTool(server, "studio_asset_merge",
		"Merge a duplicate studio asset into a surviving asset, rewriting all script/shot/asset references (supports dry_run).",
		func(ctx context.Context, in studioAssetMergeToolInput) (*mcp.CallToolResult, any, error) {
			if s.studio == nil {
				return mcpError("studio service is unavailable")
			}
			t123, ok := s.studio.(StudioTier123Manager)
			if !ok {
				return mcpError("studio asset merge unavailable")
			}
			p := contracts.StudioAssetMergePayload{
				ProjectID:     strings.TrimSpace(in.ProjectID),
				SourceAssetID: strings.TrimSpace(in.SourceAssetID),
				TargetAssetID: strings.TrimSpace(in.TargetAssetID),
				DryRun:        in.DryRun,
			}
			if err := p.Validate(); err != nil {
				return mcpError(err.Error())
			}
			guardedCtx := engine.WithFileGuard(ctx, s.CheckTrustedFile)
			if !p.DryRun {
				projDetail, err := s.studio.GetProject(guardedCtx, p.ProjectID)
				if err != nil {
					return mcpError(err.Error())
				}
				prep := s.studioProjectPrep(projDetail.Project)
				if !projDetail.Project.AutoApproveBatches || !allFileTargetsTrusted(s.policy, prep) {
					return s.needsApproval(ctx, "studio_asset_merge", "", p, "Merge and delete duplicate studio asset",
						fmt.Sprintf("Merge asset %s into %s and rewrite project %s", p.SourceAssetID, p.TargetAssetID, projDetail.Project.Title),
						func(execCtx context.Context) (any, error) {
							return t123.MergeAssets(engine.WithFileGuard(execCtx, s.CheckTrustedFile), p)
						})
				}
			}
			res, err := t123.MergeAssets(guardedCtx, p)
			if err != nil {
				return mcpError(err.Error())
			}
			return mcpJSON(res)
		})

	addMCPTool(server, "studio_inspect_shots",
		"Build visual contact sheets + FFmpeg signal anomalies for episode video shots and return both structured metadata and ImageContent frames for vision inspection.",
		func(ctx context.Context, in studioInspectShotsToolInput) (*mcp.CallToolResult, any, error) {
			if s.studio == nil {
				return mcpError("studio service is unavailable")
			}
			t123, ok := s.studio.(StudioTier123Manager)
			if !ok {
				return mcpError("studio inspect shots unavailable")
			}
			p := contracts.StudioInspectShotsPayload{
				EpisodeID:      strings.TrimSpace(in.EpisodeID),
				ShotIDs:        in.ShotIDs,
				MaxFrames:      in.MaxFrames,
				FramesPerSheet: in.FramesPerSheet,
				IncludeSignals: in.IncludeSignals,
			}
			if err := p.Validate(); err != nil {
				return mcpError(err.Error())
			}
			guardedCtx := engine.WithFileGuard(ctx, s.CheckTrustedFile)
			meta, err := s.applyInspectShotsWindow(guardedCtx, &p)
			if err != nil {
				return mcpError(err.Error())
			}

			res, err := t123.InspectShots(guardedCtx, p)
			if err != nil {
				return mcpError(err.Error())
			}
			return s.buildInspectShotsMCPResult(res, meta)
		})

	addMCPTool(server, "studio_queue_wait",
		"Block until active queued Studio generation jobs finish, fail, or reach timeout (pushes progress heartbeats without token polling).",
		func(ctx context.Context, in studioQueueWaitToolInput) (*mcp.CallToolResult, any, error) {
			if s.studio == nil {
				return mcpError("studio service is unavailable")
			}
			t123, ok := s.studio.(StudioTier123Manager)
			if !ok {
				return mcpError("studio queue wait unavailable")
			}
			p := contracts.StudioQueueWaitPayload{
				ProjectID:  strings.TrimSpace(in.ProjectID),
				EpisodeID:  strings.TrimSpace(in.EpisodeID),
				JobIDs:     in.JobIDs,
				TimeoutSec: in.TimeoutSec,
			}
			if err := p.Validate(); err != nil {
				return mcpError(err.Error())
			}
			res, err := t123.WaitForQueue(engine.WithFileGuard(ctx, s.CheckTrustedFile), p)
			if err != nil {
				return mcpError(err.Error())
			}
			return mcpJSON(res)
		})
}

type studioInspectShotsWindowMeta struct {
	Truncated          bool
	RemainingShotIDs   []string
	TotalTargetShots   int
	FrameBudgetPerShot int
}

type studioInspectShotsMCPMetaPayload struct {
	contracts.StudioInspectShotsResult
	Truncated          bool     `json:"truncated"`
	RemainingShotIDs   []string `json:"remaining_shot_ids,omitempty"`
	TotalTargetShots   int      `json:"total_target_shots,omitempty"`
	FrameBudgetPerShot int      `json:"frame_budget_per_shot,omitempty"`
}

func (s *Service) projectBatchUpsertPayloadResult(p contracts.StudioShotsBatchUpsertPayload, res contracts.StudioShotListResult, preExistingIDs map[string]bool, needsBeforeSnapshot bool, compact *bool) any {
	upsertedIDs, upsertedSeqs, _ := collectBatchTargetRefs(p)
	markAppendedBatchShots(p, res, preExistingIDs, upsertedIDs, needsBeforeSnapshot)
	if compact != nil && !*compact {
		return res
	}
	return s.projectBatchShotsForMCP(res, upsertedSeqs, upsertedIDs, compact != nil && *compact)
}

func collectBatchTargetRefs(p contracts.StudioShotsBatchUpsertPayload) (map[string]bool, map[int]bool, bool) {
	upsertedIDs := make(map[string]bool, len(p.Shots))
	upsertedSeqs := make(map[int]bool, len(p.Shots))
	needsBeforeSnapshot := false
	for _, item := range p.Shots {
		if item.ID != "" {
			upsertedIDs[item.ID] = true
		}
		if item.Seq != nil && *item.Seq > 0 {
			upsertedSeqs[*item.Seq] = true
		}
		if !p.ReplaceAll && item.ID == "" && (item.Seq == nil || *item.Seq <= 0) {
			needsBeforeSnapshot = true
		}
	}
	return upsertedIDs, upsertedSeqs, needsBeforeSnapshot
}

func (s *Service) snapshotEpisodeShotIDs(ctx context.Context, episodeID string) map[string]bool {
	beforeEp, err := s.studio.GetEpisode(ctx, episodeID)
	if err != nil {
		return nil
	}
	ids := make(map[string]bool, len(beforeEp.Shots))
	for _, sh := range beforeEp.Shots {
		ids[sh.ID] = true
	}
	return ids
}

func markAppendedBatchShots(p contracts.StudioShotsBatchUpsertPayload, res contracts.StudioShotListResult, preExistingIDs, upsertedIDs map[string]bool, needsBeforeSnapshot bool) {
	if p.ReplaceAll {
		for _, sh := range res.Shots {
			upsertedIDs[sh.ID] = true
		}
		return
	}
	if !needsBeforeSnapshot {
		return
	}
	if preExistingIDs != nil {
		for _, sh := range res.Shots {
			if !preExistingIDs[sh.ID] {
				upsertedIDs[sh.ID] = true
			}
		}
		return
	}
	appendCount := 0
	for _, item := range p.Shots {
		if item.ID == "" && (item.Seq == nil || *item.Seq <= 0) {
			appendCount++
		}
	}
	if appendCount > 0 && len(res.Shots) >= appendCount {
		for _, sh := range res.Shots[len(res.Shots)-appendCount:] {
			upsertedIDs[sh.ID] = true
		}
	}
}

func (s *Service) applyInspectShotsWindow(guardedCtx context.Context, p *contracts.StudioInspectShotsPayload) (studioInspectShotsWindowMeta, error) {
	var meta studioInspectShotsWindowMeta
	targets := cleanUniqueShotIDs(p.ShotIDs)
	if len(targets) == 0 {
		epDetail, err := s.studio.GetEpisode(guardedCtx, p.EpisodeID)
		if err != nil {
			return meta, err
		}
		for _, sh := range epDetail.Shots {
			if strings.TrimSpace(sh.VideoPath) != "" {
				targets = append(targets, sh.ID)
			}
		}
	}
	if len(targets) == 0 {
		return meta, nil
	}

	limits := s.limits.withDefaults()
	maxShots := max(1, limits.StudioInspectMaxShotsPerCall)
	meta.TotalTargetShots = len(targets)
	window := targets
	if len(targets) > maxShots {
		window = targets[:maxShots]
		meta.RemainingShotIDs = append([]string(nil), targets[maxShots:]...)
		meta.Truncated = true
	}
	p.ShotIDs = window

	frameBudgetPerShot := max(1, limits.StudioInspectMaxFramesPerCall/max(1, len(window)))
	if nodeMax := s.contactSheetMaxFrames(guardedCtx); nodeMax > 0 && frameBudgetPerShot > nodeMax {
		frameBudgetPerShot = nodeMax
	}
	meta.FrameBudgetPerShot = frameBudgetPerShot
	if p.MaxFrames <= 0 || p.MaxFrames > frameBudgetPerShot {
		p.MaxFrames = frameBudgetPerShot
	}
	return meta, nil
}

func cleanUniqueShotIDs(raw []string) []string {
	if len(raw) == 0 {
		return nil
	}
	seen := make(map[string]bool, len(raw))
	out := make([]string, 0, len(raw))
	for _, r := range raw {
		id := strings.TrimSpace(r)
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		out = append(out, id)
	}
	return out
}

func (s *Service) contactSheetMaxFrames(ctx context.Context) int {
	if s.workflow == nil {
		return 0
	}
	for _, spec := range s.workflow.Specs(ctx) {
		if spec.Type != contracts.NodeTypeVideoContactSheet {
			continue
		}
		for _, param := range spec.Params {
			if param.Name == "max_frames" && param.Max > 0 {
				return param.Max
			}
		}
	}
	return 0
}

func (s *Service) buildInspectShotsMCPResult(res contracts.StudioInspectShotsResult, meta studioInspectShotsWindowMeta) (*mcp.CallToolResult, any, error) {
	content := make([]mcp.Content, 0, 1+len(res.Shots))
	metaPayload := studioInspectShotsMCPMetaPayload{
		StudioInspectShotsResult: res,
		Truncated:                meta.Truncated,
		RemainingShotIDs:         meta.RemainingShotIDs,
		TotalTargetShots:         meta.TotalTargetShots,
		FrameBudgetPerShot:       meta.FrameBudgetPerShot,
	}
	metaBytes, err := json.Marshal(metaPayload)
	if err != nil {
		return mcpError(fmt.Sprintf("marshal inspect shots result: %v", err))
	}
	content = append(content, &mcp.TextContent{Text: string(metaBytes)})

	for _, shot := range res.Shots {
		for _, rawPath := range shot.SheetPaths {
			p := strings.TrimSpace(rawPath)
			if p == "" {
				continue
			}
			target := p
			if s.policy != nil {
				resolved, err := s.policy.ValidateRead(p)
				if err != nil {
					continue
				}
				target = resolved
			}
			info, err := os.Stat(target)
			if err != nil || info.Size() > maxImageReadBytes {
				continue
			}
			imgBytes, err := os.ReadFile(target)
			if err != nil {
				continue
			}
			mimeType := mime.TypeByExtension(strings.ToLower(filepath.Ext(target)))
			if mimeType == "" {
				mimeType = "image/jpeg"
			}
			content = append(content, &mcp.ImageContent{
				Data:     imgBytes,
				MIMEType: mimeType,
			})
		}
	}
	return &mcp.CallToolResult{Content: content}, nil, nil
}
