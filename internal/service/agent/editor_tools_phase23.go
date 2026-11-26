package agent

import (
	"context"
	"fmt"
	"strings"

	"app/internal/apperr"
	"app/internal/contracts"
	domaineditor "app/internal/domain/editor"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type editorSetGradeToolInput struct {
	ProjectID    string   `json:"project_id" jsonschema:"Editor project ID or slug"`
	ClipID       string   `json:"clip_id,omitempty" jsonschema:"Single target clip ID"`
	ClipIDs      []string `json:"clip_ids,omitempty" jsonschema:"Optional multiple clip IDs to batch-grade"`
	Clear        bool     `json:"clear,omitempty" jsonschema:"Set true to reset color grade on target clip(s)"`
	LookID       string   `json:"look_id,omitempty" jsonschema:"Preset look ID (none|cinematic|warm|cool|high_contrast|bw|film)"`
	LUTPath      string   `json:"lut_path,omitempty" jsonschema:"Optional .cube 3D LUT file path to import and bind"`
	LUTIntensity *float64 `json:"lut_intensity,omitempty" jsonschema:"LUT mix amount 0..1"`
	Exposure     *float64 `json:"exposure,omitempty" jsonschema:"Exposure offset -3..3"`
	Contrast     *float64 `json:"contrast,omitempty" jsonschema:"Contrast adjustment -1..1 (0 is neutral)"`
	Temperature  *float64 `json:"temperature,omitempty" jsonschema:"Color temperature -1..1"`
	Tint         *float64 `json:"tint,omitempty" jsonschema:"Color tint -1..1"`
	Saturation   *float64 `json:"saturation,omitempty" jsonschema:"Saturation adjustment -1..2 (0 is neutral)"`
	Highlights   *float64 `json:"highlights,omitempty" jsonschema:"Highlights adjustment -1..1"`
	Shadows      *float64 `json:"shadows,omitempty" jsonschema:"Shadows adjustment -1..1"`
}

type editorSetTransformToolInput struct {
	ProjectID     string                 `json:"project_id" jsonschema:"Editor project ID or slug"`
	ClipID        string                 `json:"clip_id" jsonschema:"Target visual clip ID"`
	Reset         bool                   `json:"reset,omitempty" jsonschema:"Set true to reset transform, crop, and zoom-move"`
	Scale         *float64               `json:"scale,omitempty" jsonschema:"Uniform scale factor 0.1..5.0"`
	PosX          *float64               `json:"pos_x,omitempty" jsonschema:"Normalized horizontal offset -1.0..1.0"`
	PosY          *float64               `json:"pos_y,omitempty" jsonschema:"Normalized vertical offset -1.0..1.0"`
	Rotation      *float64               `json:"rotation,omitempty" jsonschema:"Rotation angle in degrees -360..360"`
	CropTop       *float64               `json:"crop_top,omitempty" jsonschema:"Top crop ratio 0..0.9"`
	CropBottom    *float64               `json:"crop_bottom,omitempty" jsonschema:"Bottom crop ratio 0..0.9"`
	CropLeft      *float64               `json:"crop_left,omitempty" jsonschema:"Left crop ratio 0..0.9"`
	CropRight     *float64               `json:"crop_right,omitempty" jsonschema:"Right crop ratio 0..0.9"`
	ZoomMove      *domaineditor.ZoomMove `json:"zoom_move,omitempty" jsonschema:"Ken Burns animated start/end pan and zoom"`
	ClearZoomMove bool                   `json:"clear_zoom_move,omitempty" jsonschema:"Disable Ken Burns zoom-move"`
}

type editorSetTransitionFadeToolInput struct {
	ProjectID            string `json:"project_id" jsonschema:"Editor project ID or slug"`
	ClipID               string `json:"clip_id" jsonschema:"Target clip ID"`
	TransitionKind       string `json:"transition_kind,omitempty" jsonschema:"none|dissolve|dip_black|dip_white|wipe_left|wipe_right"`
	TransitionDurationMs *int64 `json:"transition_duration_ms,omitempty" jsonschema:"Transition duration in ms (100..5000)"`
	FadeInMs             *int64 `json:"fade_in_ms,omitempty" jsonschema:"Incoming clip fade duration in ms"`
	FadeOutMs            *int64 `json:"fade_out_ms,omitempty" jsonschema:"Outgoing clip fade duration in ms"`
	FadeInCurve          string `json:"fade_in_curve,omitempty" jsonschema:"linear|ease_in|ease_out|smooth|exponential|logarithmic|s_curve"`
	FadeOutCurve         string `json:"fade_out_curve,omitempty" jsonschema:"linear|ease_in|ease_out|smooth|exponential|logarithmic|s_curve"`
}

type editorSetSpeedToolInput struct {
	ProjectID      string                  `json:"project_id" jsonschema:"Editor project ID or slug"`
	ClipID         string                  `json:"clip_id" jsonschema:"Target clip ID"`
	Speed          *float64                `json:"speed,omitempty" jsonschema:"Constant speed multiplier 0.25..4.0"`
	SpeedRamp      *domaineditor.SpeedRamp `json:"speed_ramp,omitempty" jsonschema:"Keyframed speed ramp points with normalized time_ratio 0..1"`
	ClearSpeedRamp bool                    `json:"clear_speed_ramp,omitempty" jsonschema:"Remove keyframed speed ramp"`
}

type editorAnalyzeMediaToolInput struct {
	ProjectID     string   `json:"project_id" jsonschema:"Editor project ID or slug"`
	Action        string   `json:"action" jsonschema:"beats|transcript|scene_tags|auto_level|cut_to_beat"`
	MediaID       string   `json:"media_id,omitempty" jsonschema:"Target media bin ID (for beats, transcript, scene_tags)"`
	Engine        string   `json:"engine,omitempty" jsonschema:"STT engine: auto|provider|whisper_cpp"`
	Language      string   `json:"language,omitempty" jsonschema:"Optional language hint (e.g. en, vi, ja)"`
	ModelRef      string   `json:"model_ref,omitempty" jsonschema:"Optional provider/model override"`
	ApplyMarkers  bool     `json:"apply_markers,omitempty" jsonschema:"Create timeline beat markers after beat detection"`
	ApplyCaptions bool     `json:"apply_captions,omitempty" jsonschema:"Populate project captions track after transcription"`
	ClipIDs       []string `json:"clip_ids,omitempty" jsonschema:"Target clip IDs for auto_level or cut_to_beat"`
	TargetLUFS    float64  `json:"target_lufs,omitempty" jsonschema:"Loudness normalization target in LUFS (default -14)"`
	AudioMediaID  string   `json:"audio_media_id,omitempty" jsonschema:"Audio media ID whose beat grid drives cut_to_beat"`
	AudioTrackID  string   `json:"audio_track_id,omitempty" jsonschema:"Audio track ID whose beat grid drives cut_to_beat"`
	TargetTrackID string   `json:"target_track_id,omitempty" jsonschema:"Video track ID targeted by cut_to_beat"`
	EveryNBeats   int      `json:"every_n_beats,omitempty" jsonschema:"Beat cadence interval (1, 2, or 4) for cut_to_beat"`
}

type editorManageCaptionsToolInput struct {
	ProjectID string                      `json:"project_id" jsonschema:"Editor project ID or slug"`
	Enabled   *bool                       `json:"enabled,omitempty" jsonschema:"Enable or disable burned-in captions overlay"`
	Style     *domaineditor.CaptionStyle  `json:"style,omitempty" jsonschema:"Global caption styling (font_size, color, highlight_color, bg_color, pos_y)"`
	Blocks    []domaineditor.CaptionBlock `json:"blocks,omitempty" jsonschema:"Replacement ordered caption blocks with word timings"`
}

type editorSearchAndNoteMediaToolInput struct {
	ProjectID string   `json:"project_id" jsonschema:"Editor project ID or slug"`
	Query     string   `json:"query,omitempty" jsonschema:"Search text across media filenames, notes, scene_tags, and transcripts"`
	MediaID   string   `json:"media_id,omitempty" jsonschema:"Media bin ID to update metadata on"`
	Notes     *string  `json:"notes,omitempty" jsonschema:"Updated notes for media_id"`
	SceneTags []string `json:"scene_tags,omitempty" jsonschema:"Updated searchable tags for media_id"`
	Folder    *string  `json:"folder,omitempty" jsonschema:"Updated bin folder name for media_id"`
}

func (s *Service) registerEditorPhase23Tools(server *mcpToolset, guardCtx func(context.Context) context.Context) {
	addMCPTool(server, "editor_set_grade",
		"Set or reset non-destructive Look preset, 3D .cube LUT, exposure, contrast, temperature, tint, saturation, highlights, and shadows on one or more clips.",
		func(ctx context.Context, in editorSetGradeToolInput) (*mcp.CallToolResult, any, error) {
			if s.editor == nil {
				return mcpError("video editor service is unavailable")
			}
			gctx := guardCtx(ctx)
			targetIDs := dedupNonEmptyIDs(in.ClipID, in.ClipIDs)
			if len(targetIDs) == 0 {
				return mcpError("clip_id or clip_ids is required")
			}
			var resolvedLUTPath string
			if !in.Clear && strings.TrimSpace(in.LUTPath) != "" {
				lutInput := in.LUTPath
				if s.policy != nil {
					resolved, err := validatePolicyReadPath(s.policy, lutInput)
					if err != nil {
						return mcpSafeError(err)
					}
					lutInput = resolved
				}
				lutRes, err := s.editor.ImportLUT(gctx, in.ProjectID, lutInput)
				if err != nil {
					return mcpSafeError(err)
				}
				resolvedLUTPath = lutRes.LUTPath
			}

			return s.applyEditorOpsWithCAS(gctx, in.ProjectID, "Set color grade", func(snap contracts.EditorProjectSnapshot) ([]domaineditor.EditOp, error) {
				if in.Clear {
					return []domaineditor.EditOp{{
						Op:         domaineditor.OpUpdateClip,
						ClipIDs:    targetIDs,
						ClearGrade: true,
					}}, nil
				}
				clipIndex := indexEditorClips(snap.Document)
				ops := make([]domaineditor.EditOp, 0, len(targetIDs))
				for _, cid := range targetIDs {
					cl, ok := clipIndex[cid]
					if !ok {
						return nil, apperr.NotFound(fmt.Sprintf("clip %q not found", cid))
					}
					var grade domaineditor.ColorGrade
					if cl.Grade != nil {
						grade = *cl.Grade
						if cl.Grade.LUTIntensity != nil {
							v := *cl.Grade.LUTIntensity
							grade.LUTIntensity = &v
						}
					}
					if strings.TrimSpace(in.LookID) != "" {
						grade.LookID = strings.TrimSpace(in.LookID)
					}
					if resolvedLUTPath != "" {
						grade.LUTPath = resolvedLUTPath
						if in.LUTIntensity == nil && grade.LUTIntensity == nil {
							v := 1.0
							grade.LUTIntensity = &v
						}
					}
					if in.LUTIntensity != nil {
						v := *in.LUTIntensity
						grade.LUTIntensity = &v
					}
					if in.Exposure != nil {
						grade.Exposure = *in.Exposure
					}
					if in.Contrast != nil {
						grade.Contrast = *in.Contrast
					}
					if in.Temperature != nil {
						grade.Temperature = *in.Temperature
					}
					if in.Tint != nil {
						grade.Tint = *in.Tint
					}
					if in.Saturation != nil {
						grade.Saturation = *in.Saturation
					}
					if in.Highlights != nil {
						grade.Highlights = *in.Highlights
					}
					if in.Shadows != nil {
						grade.Shadows = *in.Shadows
					}
					ops = append(ops, domaineditor.EditOp{
						Op:     domaineditor.OpUpdateClip,
						ClipID: cid,
						Grade:  &grade,
					})
				}
				return ops, nil
			})
		})

	addMCPTool(server, "editor_set_transform",
		"Set or reset spatial transform (scale, pos_x, pos_y, rotation), edge crops, and animated ZoomMove (Ken Burns) on a visual clip.",
		func(ctx context.Context, in editorSetTransformToolInput) (*mcp.CallToolResult, any, error) {
			if s.editor == nil {
				return mcpError("video editor service is unavailable")
			}
			gctx := guardCtx(ctx)
			cid := strings.TrimSpace(in.ClipID)
			if cid == "" {
				return mcpError("clip_id is required")
			}
			return s.applyEditorOpsWithCAS(gctx, in.ProjectID, "Set clip transform", func(snap contracts.EditorProjectSnapshot) ([]domaineditor.EditOp, error) {
				if in.Reset {
					return []domaineditor.EditOp{{
						Op:             domaineditor.OpUpdateClip,
						ClipID:         cid,
						ClearTransform: true,
					}}, nil
				}
				clipIndex := indexEditorClips(snap.Document)
				cl, ok := clipIndex[cid]
				if !ok {
					return nil, apperr.NotFound(fmt.Sprintf("clip %q not found", cid))
				}
				tr := domaineditor.ClipTransform{Scale: 1}
				if cl.Transform != nil {
					tr = *cl.Transform
					if tr.Scale == 0 {
						tr.Scale = 1
					}
				}
				if in.Scale != nil {
					tr.Scale = *in.Scale
				}
				if in.PosX != nil {
					tr.PosX = *in.PosX
				}
				if in.PosY != nil {
					tr.PosY = *in.PosY
				}
				if in.Rotation != nil {
					tr.Rotation = *in.Rotation
				}
				if in.CropTop != nil {
					tr.CropTop = *in.CropTop
				}
				if in.CropBottom != nil {
					tr.CropBottom = *in.CropBottom
				}
				if in.CropLeft != nil {
					tr.CropLeft = *in.CropLeft
				}
				if in.CropRight != nil {
					tr.CropRight = *in.CropRight
				}
				if in.ClearZoomMove {
					tr.ZoomMove = nil
				} else if in.ZoomMove != nil {
					zm := *in.ZoomMove
					tr.ZoomMove = &zm
				}
				return []domaineditor.EditOp{{
					Op:        domaineditor.OpUpdateClip,
					ClipID:    cid,
					Transform: &tr,
				}}, nil
			})
		})

	addMCPTool(server, "editor_set_transition_fade",
		"Configure incoming clip transition (dissolve, dip_black, dip_white, wipe_left, wipe_right, or none) and Fade In/Out envelopes with fade curves.",
		func(ctx context.Context, in editorSetTransitionFadeToolInput) (*mcp.CallToolResult, any, error) {
			if s.editor == nil {
				return mcpError("video editor service is unavailable")
			}
			gctx := guardCtx(ctx)
			cid := strings.TrimSpace(in.ClipID)
			if cid == "" {
				return mcpError("clip_id is required")
			}
			op := domaineditor.EditOp{
				Op:        domaineditor.OpUpdateClip,
				ClipID:    cid,
				FadeInMs:  in.FadeInMs,
				FadeOutMs: in.FadeOutMs,
			}
			if kindRaw := strings.ToLower(strings.TrimSpace(in.TransitionKind)); kindRaw != "" {
				if kindRaw == "none" {
					op.ClearTransitionIn = true
				} else {
					durMs := int64(500)
					if in.TransitionDurationMs != nil {
						durMs = *in.TransitionDurationMs
					}
					op.TransitionIn = &domaineditor.ClipTransition{
						Kind:       domaineditor.TransitionKind(kindRaw),
						DurationMs: durMs,
					}
				}
			}
			if c := strings.TrimSpace(in.FadeInCurve); c != "" {
				fc := domaineditor.FadeCurve(c)
				op.FadeInCurve = &fc
			}
			if c := strings.TrimSpace(in.FadeOutCurve); c != "" {
				fc := domaineditor.FadeCurve(c)
				op.FadeOutCurve = &fc
			}

			updated, err := s.editor.ApplyOperations(gctx, contracts.EditorApplyOpsPayload{
				ProjectID: in.ProjectID,
				Origin:    domaineditor.OriginAgent,
				Label:     "Set transition & fade",
				Ops:       []domaineditor.EditOp{op},
			})
			if err != nil {
				return mcpSafeError(err)
			}
			return mcpJSON(compactEditorSnapshot(updated))
		})

	addMCPTool(server, "editor_set_speed",
		"Adjust constant playback speed or configure/clear a keyframed SpeedRamp on a timeline clip.",
		func(ctx context.Context, in editorSetSpeedToolInput) (*mcp.CallToolResult, any, error) {
			if s.editor == nil {
				return mcpError("video editor service is unavailable")
			}
			gctx := guardCtx(ctx)
			op := domaineditor.EditOp{
				Op:             domaineditor.OpUpdateClip,
				ClipID:         strings.TrimSpace(in.ClipID),
				Speed:          in.Speed,
				SpeedRamp:      in.SpeedRamp,
				ClearSpeedRamp: in.ClearSpeedRamp,
			}
			updated, err := s.editor.ApplyOperations(gctx, contracts.EditorApplyOpsPayload{
				ProjectID: in.ProjectID,
				Origin:    domaineditor.OriginAgent,
				Label:     "Set clip speed",
				Ops:       []domaineditor.EditOp{op},
			})
			if err != nil {
				return mcpSafeError(err)
			}
			return mcpJSON(compactEditorSnapshot(updated))
		})

	addMCPTool(server, "editor_analyze_media",
		"Run Beat Detection DSP (beats), Hybrid Speech-to-Text (transcript), Vision Scene Tagging (scene_tags), EBU R128 Auto-Level (auto_level), or Cut-to-Beat alignment (cut_to_beat).",
		func(ctx context.Context, in editorAnalyzeMediaToolInput) (*mcp.CallToolResult, any, error) {
			if s.editor == nil {
				return mcpError("video editor service is unavailable")
			}
			gctx := guardCtx(ctx)
			act := strings.ToLower(strings.TrimSpace(in.Action))
			switch act {
			case "beats", "transcript", "scene_tags":
				payload := contracts.EditorAnalyzeMediaPayload{
					ProjectID:     in.ProjectID,
					MediaID:       in.MediaID,
					Mode:          act,
					Engine:        in.Engine,
					Language:      in.Language,
					ModelRef:      in.ModelRef,
					ApplyMarkers:  in.ApplyMarkers,
					ApplyCaptions: in.ApplyCaptions,
				}
				if err := payload.Validate(); err != nil {
					return mcpSafeError(err)
				}
				if isPaidEditorAnalyzeMode(act, in.Engine) {
					trusted := false
					if s.skipTrustedApproval() && s.policy != nil {
						if snap, snapErr := s.editor.GetProject(gctx, in.ProjectID); snapErr == nil {
							for _, item := range snap.Document.MediaBin {
								if item.ID == strings.TrimSpace(in.MediaID) && strings.TrimSpace(item.MediaPath) != "" {
									if resolved, rErr := s.policy.Resolve(item.MediaPath); rErr == nil && s.policy.IsTrusted(resolved) {
										trusted = true
									}
									break
								}
							}
						}
					}
					if !trusted {
						summary := fmt.Sprintf("Analyze media %s (%s)", in.MediaID, act)
						return s.needsApproval(ctx, "editor_analyze_media", contracts.NodeTypeEditorAnalyze, payload,
							"Analyze Video Editor media", summary,
							func(execCtx context.Context) (any, error) {
								res, err := s.editor.AnalyzeMedia(guardCtx(execCtx), payload)
								if err != nil {
									return nil, err
								}
								return formatEditorAnalyzeMediaResult(res), nil
							})
					}
				}
				res, err := s.editor.AnalyzeMedia(gctx, payload)
				if err != nil {
					return mcpSafeError(err)
				}
				return mcpJSON(formatEditorAnalyzeMediaResult(res))
			case "auto_level":
				res, err := s.editor.AutoLevelClips(gctx, contracts.EditorAutoLevelPayload{
					ProjectID:  in.ProjectID,
					ClipIDs:    in.ClipIDs,
					TargetLUFS: in.TargetLUFS,
				})
				if err != nil {
					return mcpSafeError(err)
				}
				return mcpJSON(map[string]any{
					"results":  res.Results,
					"snapshot": compactEditorSnapshot(res.Snapshot),
				})
			case "cut_to_beat":
				snap, err := s.editor.CutToBeat(gctx, contracts.EditorCutToBeatPayload{
					ProjectID:     in.ProjectID,
					AudioMediaID:  in.AudioMediaID,
					AudioTrackID:  in.AudioTrackID,
					TargetTrackID: in.TargetTrackID,
					ClipIDs:       in.ClipIDs,
					EveryNBeats:   in.EveryNBeats,
				})
				if err != nil {
					return mcpSafeError(err)
				}
				return mcpJSON(compactEditorSnapshot(snap))
			default:
				return mcpError(fmt.Sprintf("unsupported editor_analyze_media action %q", in.Action))
			}
		})

	addMCPTool(server, "editor_manage_captions",
		"Enable/disable auto captions, update global CaptionStyle, or replace/edit word-level CaptionBlocks on the project timeline.",
		func(ctx context.Context, in editorManageCaptionsToolInput) (*mcp.CallToolResult, any, error) {
			if s.editor == nil {
				return mcpError("video editor service is unavailable")
			}
			gctx := guardCtx(ctx)
			op := domaineditor.EditOp{
				Op:              domaineditor.OpUpdateCaptions,
				CaptionsEnabled: in.Enabled,
				CaptionStyle:    in.Style,
				CaptionBlocks:   in.Blocks,
			}
			updated, err := s.editor.ApplyOperations(gctx, contracts.EditorApplyOpsPayload{
				ProjectID: in.ProjectID,
				Origin:    domaineditor.OriginAgent,
				Label:     "Manage captions",
				Ops:       []domaineditor.EditOp{op},
			})
			if err != nil {
				return mcpSafeError(err)
			}
			return mcpJSON(compactEditorSnapshot(updated))
		})

	addMCPTool(server, "editor_search_and_note_media",
		"Search media bin filenames, notes, scene_tags, and transcripts, or annotate a media item with updated notes, scene_tags, or folder.",
		func(ctx context.Context, in editorSearchAndNoteMediaToolInput) (*mcp.CallToolResult, any, error) {
			if s.editor == nil {
				return mcpError("video editor service is unavailable")
			}
			gctx := guardCtx(ctx)
			mid := strings.TrimSpace(in.MediaID)
			var updatedSnap *contracts.EditorProjectSnapshot
			if mid != "" && (in.Notes != nil || in.SceneTags != nil || in.Folder != nil) {
				snap, err := s.editor.ApplyOperations(gctx, contracts.EditorApplyOpsPayload{
					ProjectID: in.ProjectID,
					Origin:    domaineditor.OriginAgent,
					Label:     "Annotate media item",
					Ops: []domaineditor.EditOp{{
						Op:        domaineditor.OpUpdateMediaMeta,
						MediaID:   mid,
						Notes:     in.Notes,
						SceneTags: in.SceneTags,
						Folder:    in.Folder,
					}},
				})
				if err != nil {
					return mcpSafeError(err)
				}
				updatedSnap = &snap
			}

			if strings.TrimSpace(in.Query) != "" || updatedSnap == nil {
				hits, err := s.editor.SearchProjectMedia(gctx, in.ProjectID, in.Query)
				if err != nil {
					return mcpSafeError(err)
				}
				out := map[string]any{"hits": hits.Hits}
				if updatedSnap != nil {
					out["snapshot"] = compactEditorSnapshot(*updatedSnap)
				}
				return mcpJSON(out)
			}
			return mcpJSON(compactEditorSnapshot(*updatedSnap))
		})
}

func (s *Service) applyEditorOpsWithCAS(
	gctx context.Context,
	projectID, label string,
	buildOps func(contracts.EditorProjectSnapshot) ([]domaineditor.EditOp, error),
) (*mcp.CallToolResult, any, error) {
	snap, err := s.editor.GetProject(gctx, projectID)
	if err != nil {
		return mcpSafeError(err)
	}
	ops, err := buildOps(snap)
	if err != nil {
		return mcpSafeError(err)
	}
	updated, err := s.editor.ApplyOperations(gctx, contracts.EditorApplyOpsPayload{
		ProjectID:        projectID,
		ExpectedRevision: snap.Document.Revision,
		Origin:           domaineditor.OriginAgent,
		Label:            label,
		Ops:              ops,
	})
	if err != nil {
		return mcpSafeError(err)
	}
	return mcpJSON(compactEditorSnapshot(updated))
}

func formatEditorAnalyzeMediaResult(res contracts.EditorAnalyzeMediaResult) map[string]any {
	return map[string]any{
		"media_id":   res.MediaID,
		"mode":       res.Mode,
		"beats":      res.Beats,
		"transcript": res.Transcript,
		"scene_tags": res.SceneTags,
		"notes":      res.Notes,
		"snapshot":   compactEditorSnapshot(res.Snapshot),
	}
}

func dedupNonEmptyIDs(single string, many []string) []string {
	seen := map[string]bool{}
	out := make([]string, 0, 1+len(many))
	add := func(id string) {
		trimmed := strings.TrimSpace(id)
		if trimmed == "" || seen[trimmed] {
			return
		}
		seen[trimmed] = true
		out = append(out, trimmed)
	}
	add(single)
	for _, id := range many {
		add(id)
	}
	return out
}

func indexEditorClips(doc domaineditor.ProjectDocument) map[string]domaineditor.Clip {
	out := make(map[string]domaineditor.Clip)
	for _, tr := range doc.Tracks {
		for _, cl := range tr.Clips {
			out[cl.ID] = cl
		}
	}
	return out
}
