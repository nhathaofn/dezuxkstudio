package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"

	"app/internal/apperr"
	"app/internal/contracts"
	domaineditor "app/internal/domain/editor"
	"app/internal/engine"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type editorProjectCreateToolInput struct {
	Title           string  `json:"title" jsonschema:"Project title"`
	Width           int     `json:"width,omitempty" jsonschema:"Canvas width (default 1920)"`
	Height          int     `json:"height,omitempty" jsonschema:"Canvas height (default 1080)"`
	FPS             float64 `json:"fps,omitempty" jsonschema:"Sequence frame rate (default 30)"`
	StudioProjectID string  `json:"studio_project_id,omitempty" jsonschema:"Optional Studio project ID link"`
	StudioEpisodeID string  `json:"studio_episode_id,omitempty" jsonschema:"Optional Studio episode ID link"`
}

type editorOpenFromStudioToolInput struct {
	EpisodeID string `json:"episode_id" jsonschema:"Studio episode ID to open or convert into /editor"`
}

type editorGetProjectToolInput struct {
	ProjectID string `json:"project_id" jsonschema:"Editor project ID or slug"`
}

type editorImportMediaToolInput struct {
	ProjectID string   `json:"project_id" jsonschema:"Editor project ID or slug"`
	Paths     []string `json:"paths,omitempty" jsonschema:"Local media files or folder paths to import"`
	AssetIDs  []string `json:"asset_ids,omitempty" jsonschema:"Registered Media Library asset IDs"`
	Folder    string   `json:"folder,omitempty" jsonschema:"Optional directory path for 1-level scan import"`
}

type editorGetFrameToolInput struct {
	ProjectID    string `json:"project_id" jsonschema:"Editor project ID or slug"`
	TimeMs       int64  `json:"time_ms,omitempty" jsonschema:"Timeline timestamp in milliseconds"`
	ClipID       string `json:"clip_id,omitempty" jsonschema:"Optional clip ID to inspect"`
	ContactSheet bool   `json:"contact_sheet,omitempty" jsonschema:"When true with clip_id, renders a 3x3 contact sheet instead of a single frame"`
}

type editorAddClipToolInput struct {
	ProjectID     string   `json:"project_id" jsonschema:"Editor project ID or slug"`
	TrackID       string   `json:"track_id" jsonschema:"Target track ID (e.g. v1, v2, a1)"`
	Kind          string   `json:"kind" jsonschema:"Clip kind: video|audio|image|solid|text"`
	MediaID       string   `json:"media_id,omitempty" jsonschema:"Media Bin item ID (optional if media_path or solid/text)"`
	AssetID       string   `json:"asset_id,omitempty" jsonschema:"Optional registered asset ID"`
	MediaPath     string   `json:"media_path,omitempty" jsonschema:"Media file path (for video/audio/image)"`
	Name          string   `json:"name,omitempty" jsonschema:"Display name for the clip"`
	StartMs       int64    `json:"start_ms" jsonschema:"Timeline start time in milliseconds"`
	DurationMs    int64    `json:"duration_ms" jsonschema:"Clip duration in milliseconds"`
	SourceStartMs int64    `json:"source_start_ms,omitempty" jsonschema:"Source trim offset in milliseconds"`
	LinkedAudio   bool     `json:"linked_audio,omitempty" jsonschema:"When true for video clips, also places a linked audio clip on A1"`
	Opacity       *float64 `json:"opacity,omitempty" jsonschema:"Visual opacity 0..1"`
	SolidColor    string   `json:"solid_color,omitempty" jsonschema:"Hex color for solid clips (e.g. #000000)"`
	Text          string   `json:"text,omitempty" jsonschema:"Text content for text clips"`
	Speaker       string   `json:"speaker,omitempty" jsonschema:"Optional speaker attribution for text clips"`
	FontFamily    string   `json:"font_family,omitempty" jsonschema:"Font family for text clips"`
	Bold          bool     `json:"bold,omitempty" jsonschema:"Bold toggle for text clips"`
	FontSize      int      `json:"font_size,omitempty" jsonschema:"Font size in px for text clips"`
	Color         string   `json:"color,omitempty" jsonschema:"Text hex color"`
	BgColor       string   `json:"bg_color,omitempty" jsonschema:"Text background box hex color"`
	PosX          *float64 `json:"pos_x,omitempty" jsonschema:"Normalized (0..1) or pixel X position for text"`
	PosY          *float64 `json:"pos_y,omitempty" jsonschema:"Normalized (0..1) or pixel Y position for text"`
}

type editorEditClipToolInput struct {
	ProjectID      string                       `json:"project_id" jsonschema:"Editor project ID or slug"`
	ClipID         string                       `json:"clip_id,omitempty" jsonschema:"Target clip ID"`
	ClipIDs        []string                     `json:"clip_ids,omitempty" jsonschema:"Optional multiple clip IDs for batch move, opacity, audio, freeze, reverse, or set_keyframes"`
	Action         string                       `json:"action" jsonschema:"move|trim|duplicate|detach_audio|freeze|reverse|update_text|update_solid|update_opacity|update_audio|set_keyframes|roll_edit"`
	TargetTrackID  string                       `json:"target_track_id,omitempty" jsonschema:"Destination track ID for move"`
	StartMs        *int64                       `json:"start_ms,omitempty" jsonschema:"New timeline start_ms (move or duplicate)"`
	DeltaMs        *int64                       `json:"delta_ms,omitempty" jsonschema:"Relative timeline shift in ms (move single/batch clip_ids or roll_edit)"`
	DurationMs     *int64                       `json:"duration_ms,omitempty" jsonschema:"New clip duration_ms (trim)"`
	SourceStartMs  *int64                       `json:"source_start_ms,omitempty" jsonschema:"New source_start_ms (trim)"`
	Ripple         bool                         `json:"ripple,omitempty" jsonschema:"Sticky/ripple mode for move or trim: pushes/pulls downstream clips without overwriting"`
	KeepLinked     *bool                        `json:"keep_linked,omitempty" jsonschema:"Apply move/trim/roll_edit to linked partner clip as well"`
	Unlink         bool                         `json:"unlink,omitempty" jsonschema:"Clear link_id when moving only one half of a V+A pair"`
	Name           *string                      `json:"name,omitempty" jsonschema:"Optional new clip name"`
	GainDB         *float64                     `json:"gain_db,omitempty" jsonschema:"Audio gain in dB (-60..+12)"`
	Muted          *bool                        `json:"muted,omitempty" jsonschema:"Clip mute flag"`
	Opacity        *float64                     `json:"opacity,omitempty" jsonschema:"Visual opacity 0..1"`
	Freeze         *bool                        `json:"freeze,omitempty" jsonschema:"Freeze frame toggle"`
	Reversed       *bool                        `json:"reversed,omitempty" jsonschema:"Reverse playback toggle"`
	SolidColor     *string                      `json:"solid_color,omitempty" jsonschema:"New solid hex color"`
	TextStyle      *domaineditor.TextStyle      `json:"text_style,omitempty" jsonschema:"Updated text style fields"`
	Keyframes      []domaineditor.KeyframeTrack `json:"keyframes,omitempty" jsonschema:"Clip-local keyframe tracks (property: pos_x|pos_y|scale|rotation|opacity|gain_db, points: [{time_ms, value, easing}])"`
	ClearKeyframes bool                         `json:"clear_keyframes,omitempty" jsonschema:"Set true to remove all keyframes from target clip(s)"`
	LeftClipID     string                       `json:"left_clip_id,omitempty" jsonschema:"Left clip ID for roll_edit"`
	RightClipID    string                       `json:"right_clip_id,omitempty" jsonschema:"Right adjacent clip ID for roll_edit"`
}

type editorSplitClipToolInput struct {
	ProjectID  string `json:"project_id" jsonschema:"Editor project ID or slug"`
	ClipID     string `json:"clip_id" jsonschema:"Target clip ID to blade split"`
	TimeMs     int64  `json:"time_ms" jsonschema:"Timeline cut timestamp in milliseconds strictly inside the clip"`
	KeepLinked *bool  `json:"keep_linked,omitempty" jsonschema:"Also split linked video/audio partner at time_ms"`
}

type editorDeleteClipsToolInput struct {
	ProjectID  string   `json:"project_id" jsonschema:"Editor project ID or slug"`
	ClipIDs    []string `json:"clip_ids" jsonschema:"Clip IDs to remove"`
	Ripple     bool     `json:"ripple,omitempty" jsonschema:"Pull trailing clips left to close deleted gap"`
	CloseGaps  bool     `json:"close_gaps,omitempty" jsonschema:"After deleting, close all gaps on track_id (or all unlocked tracks)"`
	TrackID    string   `json:"track_id,omitempty" jsonschema:"Optional track ID when close_gaps=true"`
	KeepLinked *bool    `json:"keep_linked,omitempty" jsonschema:"Also delete linked V+A partner clips"`
}

type editorManageTrackToolInput struct {
	ProjectID        string   `json:"project_id" jsonschema:"Editor project ID or slug"`
	Action           string   `json:"action" jsonschema:"add|delete|update|reorder"`
	TrackID          string   `json:"track_id,omitempty" jsonschema:"Target track ID for delete/update"`
	Kind             string   `json:"kind,omitempty" jsonschema:"video|audio for add"`
	Name             *string  `json:"name,omitempty" jsonschema:"Track display name"`
	Hidden           *bool    `json:"hidden,omitempty" jsonschema:"Hide video track in preview and export"`
	Muted            *bool    `json:"muted,omitempty" jsonschema:"Mute audio track"`
	Solo             *bool    `json:"solo,omitempty" jsonschema:"Solo audio track"`
	Locked           *bool    `json:"locked,omitempty" jsonschema:"Lock track against edits"`
	GainDB           *float64 `json:"gain_db,omitempty" jsonschema:"Track gain in dB (-60..+12)"`
	DuckUnderTrackID *string  `json:"duck_under_track_id,omitempty" jsonschema:"Target speech/dialogue track ID to duck under (empty string clears)"`
	DuckDB           *float64 `json:"duck_db,omitempty" jsonschema:"Ducking attenuation in dB (<= 0)"`
	TrackOrder       []string `json:"track_order,omitempty" jsonschema:"Complete ordered list of track IDs for reorder"`
}

type editorManageFoldersToolInput struct {
	ProjectID     string `json:"project_id" jsonschema:"Editor project ID or slug"`
	Action        string `json:"action" jsonschema:"add|rename|delete"`
	FolderName    string `json:"folder_name" jsonschema:"Target folder name"`
	NewFolderName string `json:"new_folder_name,omitempty" jsonschema:"New folder name for rename"`
}

type editorSetMarkersRangeToolInput struct {
	ProjectID  string `json:"project_id" jsonschema:"Editor project ID or slug"`
	Action     string `json:"action" jsonschema:"add_marker|delete_marker|set_in_out|clear_in_out"`
	MarkerID   string `json:"marker_id,omitempty" jsonschema:"Marker ID for delete_marker"`
	TimeMs     int64  `json:"time_ms,omitempty" jsonschema:"Marker timestamp in milliseconds"`
	Name       string `json:"name,omitempty" jsonschema:"Marker label"`
	Color      string `json:"color,omitempty" jsonschema:"Optional marker hex color"`
	InPointMs  *int64 `json:"in_point_ms,omitempty" jsonschema:"In-point bound in milliseconds"`
	OutPointMs *int64 `json:"out_point_ms,omitempty" jsonschema:"Out-point bound in milliseconds"`
}

type editorHistoryToolInput struct {
	ProjectID string `json:"project_id" jsonschema:"Editor project ID or slug"`
	Action    string `json:"action" jsonschema:"undo|redo"`
}

type editorExportToolInput struct {
	ProjectID      string   `json:"project_id" jsonschema:"Editor project ID or slug"`
	OutputDir      string   `json:"output_dir,omitempty" jsonschema:"Optional output folder override (defaults to project exports dir)"`
	OutputName     string   `json:"output_name,omitempty" jsonschema:"Optional output filename override"`
	Format         string   `json:"format,omitempty" jsonschema:"mp4_h264|webm_vp9|mov_prores|audio_mp3|audio_wav"`
	Upscale        string   `json:"upscale,omitempty" jsonschema:"Optional upscale target: none|1080p|4k"`
	Encoder        string   `json:"encoder,omitempty" jsonschema:"auto|h264_nvenc|h264_qsv|h264_amf|libx264"`
	Quality        string   `json:"quality,omitempty" jsonschema:"fast|balanced|high"`
	Resolution     string   `json:"resolution,omitempty" jsonschema:"Optional WxH override"`
	FPS            float64  `json:"fps,omitempty" jsonschema:"Optional FPS override"`
	InPointMs      *int64   `json:"in_point_ms,omitempty" jsonschema:"Optional In-point override in ms"`
	OutPointMs     *int64   `json:"out_point_ms,omitempty" jsonschema:"Optional Out-point override in ms"`
	UseInOutRange  *bool    `json:"use_in_out_range,omitempty" jsonschema:"When false, exports full timeline even if In/Out bounds exist (defaults to true)"`
	Overwrite      bool     `json:"overwrite,omitempty" jsonschema:"Overwrite existing export file at output target"`
	LoudnessTarget string   `json:"loudness_target,omitempty" jsonschema:"raw|youtube|podcast|broadcast|broadcast_us"`
	AspectRatio    string   `json:"aspect_ratio,omitempty" jsonschema:"Optional reframe aspect ratio override (16:9|9:16|1:1|4:5|4:3)"`
	ReframeX       *float64 `json:"reframe_x,omitempty" jsonschema:"-1.0..1.0 normalized horizontal crop focus during reframe export (0 = centered)"`
	ReframeY       *float64 `json:"reframe_y,omitempty" jsonschema:"-1.0..1.0 normalized vertical crop focus during reframe export (0 = centered)"`
}

func mcpSafeError(err error) (*mcp.CallToolResult, any, error) {
	return mcpError(apperr.From(err).Message)
}

func validatePolicyReadPath(policy *AccessPolicy, raw string) (string, error) {
	resolved, err := policy.ValidateRead(raw)
	if err != nil {
		return "", apperr.New(apperr.CodeUnauthorized, "path is outside allowed folders or has a restricted file type")
	}
	return resolved, nil
}

func resolvePolicyDir(policy *AccessPolicy, raw string) (string, error) {
	resolved, err := policy.Resolve(raw)
	if err != nil {
		return "", apperr.New(apperr.CodeUnauthorized, "path is outside allowed workspace, media, or trusted folders")
	}
	return resolved, nil
}

func (s *Service) registerEditorTools(server *mcpToolset) {
	guardCtx := func(ctx context.Context) context.Context {
		return engine.WithFileGuard(ctx, s.CheckTrustedFile)
	}

	addMCPTool(server, "editor_project_list",
		"List all standalone Video Editor (/editor) projects ordered by recent updates.",
		func(ctx context.Context, _ struct{}) (*mcp.CallToolResult, any, error) {
			if s.editor == nil {
				return mcpError("video editor service is unavailable")
			}
			recs, err := s.editor.ListProjects(guardCtx(ctx))
			if err != nil {
				return mcpSafeError(err)
			}
			return mcpJSON(contracts.EditorProjectListResult{Projects: recs})
		})

	addMCPTool(server, "editor_project_create",
		"Create a new standalone Video Editor (/editor) project.",
		func(ctx context.Context, in editorProjectCreateToolInput) (*mcp.CallToolResult, any, error) {
			if s.editor == nil {
				return mcpError("video editor service is unavailable")
			}
			payload := contracts.EditorProjectCreatePayload{
				Title:           in.Title,
				Width:           in.Width,
				Height:          in.Height,
				FPS:             in.FPS,
				StudioProjectID: in.StudioProjectID,
				StudioEpisodeID: in.StudioEpisodeID,
			}
			if err := payload.Validate(); err != nil {
				return mcpSafeError(err)
			}
			snap, err := s.editor.CreateProject(guardCtx(ctx), payload)
			if err != nil {
				return mcpSafeError(err)
			}
			return mcpJSON(compactEditorSnapshot(snap))
		})

	addMCPTool(server, "editor_open_from_studio",
		"Open an existing linked /editor project for a Studio episode, or create one automatically from its shots, dialogue/narration audio, or legacy timeline.",
		func(ctx context.Context, in editorOpenFromStudioToolInput) (*mcp.CallToolResult, any, error) {
			if s.editor == nil {
				return mcpError("video editor service is unavailable")
			}
			epID := strings.TrimSpace(in.EpisodeID)
			if epID == "" {
				return mcpError("episode_id is required")
			}
			snap, err := s.editor.OpenFromStudioEpisode(guardCtx(ctx), epID)
			if err != nil {
				return mcpSafeError(err)
			}
			return mcpJSON(compactEditorSnapshot(snap))
		})

	addMCPTool(server, "editor_get_project",
		"Inspect an /editor project's sequence specs, tracks, clips (IDs, timestamps, trims, properties), markers, In/Out bounds, and Media Bin.",
		func(ctx context.Context, in editorGetProjectToolInput) (*mcp.CallToolResult, any, error) {
			if s.editor == nil {
				return mcpError("video editor service is unavailable")
			}
			snap, err := s.editor.GetProject(guardCtx(ctx), in.ProjectID)
			if err != nil {
				return mcpSafeError(err)
			}
			return mcpJSON(compactEditorSnapshot(snap))
		})

	addMCPTool(server, "editor_import_media",
		"Import video, audio, or image files, a folder (1-level scan), or registered Media Library asset IDs into an /editor project's Media Bin.",
		func(ctx context.Context, in editorImportMediaToolInput) (*mcp.CallToolResult, any, error) {
			if s.editor == nil {
				return mcpError("video editor service is unavailable")
			}
			paths := make([]string, 0, len(in.Paths))
			for _, p := range in.Paths {
				if strings.TrimSpace(p) != "" {
					paths = append(paths, p)
				}
			}
			payload := contracts.EditorImportMediaPayload{
				ProjectID: in.ProjectID,
				Paths:     paths,
				AssetIDs:  in.AssetIDs,
				Folder:    in.Folder,
			}
			if err := payload.Validate(); err != nil {
				return mcpSafeError(err)
			}
			if s.policy != nil {
				for i, p := range payload.Paths {
					resolved, err := resolvePolicyDir(s.policy, p)
					if err != nil {
						return mcpSafeError(err)
					}
					if info, statErr := os.Stat(resolved); statErr != nil || !info.IsDir() {
						resolved, err = validatePolicyReadPath(s.policy, p)
						if err != nil {
							return mcpSafeError(err)
						}
					}
					payload.Paths[i] = resolved
				}
				if strings.TrimSpace(payload.Folder) != "" {
					resolved, err := resolvePolicyDir(s.policy, payload.Folder)
					if err != nil {
						return mcpSafeError(err)
					}
					payload.Folder = resolved
				}
			}
			res, err := s.editor.ImportMedia(guardCtx(ctx), payload)
			if err != nil {
				return mcpSafeError(err)
			}
			return mcpJSON(map[string]any{
				"project_id": res.Snapshot.Record.ID,
				"revision":   res.Snapshot.Document.Revision,
				"added":      res.Added,
			})
		})

	addMCPTool(server, "editor_get_frame",
		"Extract and visually inspect a JPEG preview frame at time_ms or a 3x3 contact sheet for clip_id.",
		func(ctx context.Context, in editorGetFrameToolInput) (*mcp.CallToolResult, any, error) {
			if s.editor == nil {
				return mcpError("video editor service is unavailable")
			}
			payload := contracts.EditorExtractFramePayload{
				ProjectID:    in.ProjectID,
				TimeMs:       in.TimeMs,
				ClipID:       in.ClipID,
				ContactSheet: in.ContactSheet,
			}
			if err := payload.Validate(); err != nil {
				return mcpSafeError(err)
			}
			jpegBytes, outPath, tMs, err := s.editor.ExtractFrameBytes(guardCtx(ctx), payload)
			if err != nil {
				return mcpSafeError(err)
			}
			metaBytes, _ := json.Marshal(map[string]any{
				"ok":            true,
				"project_id":    in.ProjectID,
				"time_ms":       tMs,
				"clip_id":       in.ClipID,
				"contact_sheet": in.ContactSheet,
				"file_path":     outPath,
			})
			return &mcp.CallToolResult{
				Content: []mcp.Content{
					&mcp.TextContent{Text: string(metaBytes)},
					&mcp.ImageContent{Data: jpegBytes, MIMEType: "image/jpeg"},
				},
			}, nil, nil
		})

	addMCPTool(server, "editor_add_clip",
		"Place a video, audio, image, solid color, or text clip onto a track with pro NLE overwrite and optional V+A linking.",
		func(ctx context.Context, in editorAddClipToolInput) (*mcp.CallToolResult, any, error) {
			if s.editor == nil {
				return mcpError("video editor service is unavailable")
			}
			mediaPath := in.MediaPath
			if strings.TrimSpace(mediaPath) != "" && s.policy != nil {
				resolved, err := validatePolicyReadPath(s.policy, mediaPath)
				if err != nil {
					return mcpSafeError(err)
				}
				mediaPath = resolved
			}
			kind := domaineditor.ClipKind(strings.TrimSpace(in.Kind))
			cl := &domaineditor.Clip{
				Kind:          kind,
				MediaID:       in.MediaID,
				AssetID:       in.AssetID,
				MediaPath:     mediaPath,
				Name:          in.Name,
				StartMs:       in.StartMs,
				DurationMs:    in.DurationMs,
				SourceStartMs: in.SourceStartMs,
				Opacity:       in.Opacity,
				SolidColor:    in.SolidColor,
			}
			if kind == domaineditor.ClipText || strings.TrimSpace(in.Text) != "" {
				cl.TextStyle = &domaineditor.TextStyle{
					Text:       in.Text,
					Speaker:    in.Speaker,
					FontFamily: in.FontFamily,
					Bold:       in.Bold,
					FontSize:   in.FontSize,
					Color:      in.Color,
					BgColor:    in.BgColor,
					PosX:       in.PosX,
					PosY:       in.PosY,
				}
			}
			snap, err := s.editor.ApplyOperations(guardCtx(ctx), contracts.EditorApplyOpsPayload{
				ProjectID: in.ProjectID,
				Origin:    domaineditor.OriginAgent,
				Label:     fmt.Sprintf("Add %s clip", kind),
				Ops: []domaineditor.EditOp{{
					Op:          domaineditor.OpAddClip,
					TrackID:     in.TrackID,
					LinkedAudio: in.LinkedAudio,
					Clip:        cl,
				}},
			})
			if err != nil {
				return mcpSafeError(err)
			}
			return mcpJSON(compactEditorSnapshot(snap))
		})

	addMCPTool(server, "editor_edit_clip",
		"Atomically edit one or more clips: move (supports ripple/delta_ms/batch clip_ids), trim (supports ripple), duplicate, detach_audio, freeze, reverse, update_text, update_solid, update_opacity, update_audio, set_keyframes (supports batch clip_ids or clear_keyframes), or roll_edit (adjacent left_clip_id + right_clip_id + delta_ms).",
		func(ctx context.Context, in editorEditClipToolInput) (*mcp.CallToolResult, any, error) {
			if s.editor == nil {
				return mcpError("video editor service is unavailable")
			}
			gctx := guardCtx(ctx)
			act := strings.ToLower(strings.TrimSpace(in.Action))
			if act == "roll_edit" {
				leftID := strings.TrimSpace(in.LeftClipID)
				rightID := strings.TrimSpace(in.RightClipID)
				if leftID == "" || rightID == "" {
					return mcpError("roll_edit requires left_clip_id and right_clip_id")
				}
				if in.DeltaMs == nil {
					return mcpError("roll_edit requires delta_ms")
				}
				snap, err := s.editor.ApplyOperations(gctx, contracts.EditorApplyOpsPayload{
					ProjectID: in.ProjectID,
					Origin:    domaineditor.OriginAgent,
					Label:     "Roll edit",
					Ops: []domaineditor.EditOp{{
						Op:          domaineditor.OpRollEdit,
						LeftClipID:  leftID,
						RightClipID: rightID,
						DeltaMs:     *in.DeltaMs,
						KeepLinked:  in.KeepLinked,
						Unlink:      in.Unlink,
					}},
				})
				if err != nil {
					return mcpSafeError(err)
				}
				return mcpJSON(compactEditorSnapshot(snap))
			}
			targetIDs := dedupNonEmptyIDs(in.ClipID, in.ClipIDs)
			if len(targetIDs) == 0 {
				return mcpError("clip_id or clip_ids is required")
			}
			if len(targetIDs) > 1 && act == "move" {
				if in.DeltaMs == nil && strings.TrimSpace(in.TargetTrackID) == "" {
					return mcpSafeError(apperr.Validation("batch move requires delta_ms or target_track_id"))
				}
				return s.applyEditorOpsWithCAS(gctx, in.ProjectID, "Batch move clips", func(snap contracts.EditorProjectSnapshot) ([]domaineditor.EditOp, error) {
					clipIndex := indexEditorClips(snap.Document)
					ordered := make([]domaineditor.Clip, 0, len(targetIDs))
					for _, cid := range targetIDs {
						cl, ok := clipIndex[cid]
						if !ok {
							return nil, apperr.NotFound(fmt.Sprintf("clip %q not found", cid))
						}
						ordered = append(ordered, cl)
					}
					var delta int64
					if in.DeltaMs != nil {
						delta = *in.DeltaMs
					}
					sortClipsForGroupMove(ordered, delta)
					ops := make([]domaineditor.EditOp, 0, len(ordered))
					for _, cl := range ordered {
						ops = append(ops, domaineditor.EditOp{
							Op:            domaineditor.OpMoveClip,
							ClipID:        cl.ID,
							TargetTrackID: in.TargetTrackID,
							DeltaMs:       delta,
							Ripple:        in.Ripple,
							KeepLinked:    in.KeepLinked,
							Unlink:        in.Unlink,
						})
					}
					return ops, nil
				})
			}
			ops, err := buildEditClipOps(in, targetIDs)
			if err != nil {
				return mcpSafeError(err)
			}
			snap, err := s.editor.ApplyOperations(gctx, contracts.EditorApplyOpsPayload{
				ProjectID: in.ProjectID,
				Origin:    domaineditor.OriginAgent,
				Label:     fmt.Sprintf("Edit clip (%s)", strings.TrimSpace(in.Action)),
				Ops:       ops,
			})
			if err != nil {
				return mcpSafeError(err)
			}
			return mcpJSON(compactEditorSnapshot(snap))
		})

	addMCPTool(server, "editor_split_clip",
		"Blade-split a clip (and linked partner if keep_linked=true) at timeline time_ms.",
		func(ctx context.Context, in editorSplitClipToolInput) (*mcp.CallToolResult, any, error) {
			if s.editor == nil {
				return mcpError("video editor service is unavailable")
			}
			tMs := in.TimeMs
			snap, err := s.editor.ApplyOperations(guardCtx(ctx), contracts.EditorApplyOpsPayload{
				ProjectID: in.ProjectID,
				Origin:    domaineditor.OriginAgent,
				Label:     fmt.Sprintf("Split clip at %dms", tMs),
				Ops: []domaineditor.EditOp{{
					Op:          domaineditor.OpSplitClip,
					ClipID:      in.ClipID,
					SplitTimeMs: &tMs,
					KeepLinked:  in.KeepLinked,
				}},
			})
			if err != nil {
				return mcpSafeError(err)
			}
			return mcpJSON(compactEditorSnapshot(snap))
		})

	addMCPTool(server, "editor_delete_clips",
		"Delete clips by ID with optional ripple delete or close_gaps cleanup.",
		func(ctx context.Context, in editorDeleteClipsToolInput) (*mcp.CallToolResult, any, error) {
			if s.editor == nil {
				return mcpError("video editor service is unavailable")
			}
			ops := []domaineditor.EditOp{{
				Op:         domaineditor.OpDeleteClips,
				ClipIDs:    in.ClipIDs,
				Ripple:     in.Ripple,
				KeepLinked: in.KeepLinked,
			}}
			if in.CloseGaps {
				ops = append(ops, domaineditor.EditOp{
					Op:      domaineditor.OpCloseGaps,
					TrackID: in.TrackID,
				})
			}
			snap, err := s.editor.ApplyOperations(guardCtx(ctx), contracts.EditorApplyOpsPayload{
				ProjectID: in.ProjectID,
				Origin:    domaineditor.OriginAgent,
				Label:     "Delete clips",
				Ops:       ops,
			})
			if err != nil {
				return mcpSafeError(err)
			}
			return mcpJSON(compactEditorSnapshot(snap))
		})

	addMCPTool(server, "editor_manage_track",
		"Add, delete, reorder, or update video/audio tracks (hidden, muted, solo, locked, gain_db, duck_under_track_id, duck_db).",
		func(ctx context.Context, in editorManageTrackToolInput) (*mcp.CallToolResult, any, error) {
			if s.editor == nil {
				return mcpError("video editor service is unavailable")
			}
			op, err := buildManageTrackOp(in)
			if err != nil {
				return mcpSafeError(err)
			}
			snap, err := s.editor.ApplyOperations(guardCtx(ctx), contracts.EditorApplyOpsPayload{
				ProjectID: in.ProjectID,
				Origin:    domaineditor.OriginAgent,
				Label:     fmt.Sprintf("Track %s", strings.TrimSpace(in.Action)),
				Ops:       []domaineditor.EditOp{op},
			})
			if err != nil {
				return mcpSafeError(err)
			}
			return mcpJSON(compactEditorSnapshot(snap))
		})

	addMCPTool(server, "editor_manage_folders",
		"Add, rename, or delete persistent Media Bin folders on an /editor project (renaming updates assigned items; deleting unfiles assigned items).",
		func(ctx context.Context, in editorManageFoldersToolInput) (*mcp.CallToolResult, any, error) {
			if s.editor == nil {
				return mcpError("video editor service is unavailable")
			}
			op, label, err := buildManageFoldersOp(in)
			if err != nil {
				return mcpSafeError(err)
			}
			snap, err := s.editor.ApplyOperations(guardCtx(ctx), contracts.EditorApplyOpsPayload{
				ProjectID: in.ProjectID,
				Origin:    domaineditor.OriginAgent,
				Label:     label,
				Ops:       []domaineditor.EditOp{op},
			})
			if err != nil {
				return mcpSafeError(err)
			}
			return mcpJSON(compactEditorSnapshot(snap))
		})

	addMCPTool(server, "editor_set_markers_range",
		"Add or delete timeline markers, or set/clear In/Out export bounds.",
		func(ctx context.Context, in editorSetMarkersRangeToolInput) (*mcp.CallToolResult, any, error) {
			if s.editor == nil {
				return mcpError("video editor service is unavailable")
			}
			op, err := buildMarkersRangeOp(in)
			if err != nil {
				return mcpSafeError(err)
			}
			snap, err := s.editor.ApplyOperations(guardCtx(ctx), contracts.EditorApplyOpsPayload{
				ProjectID: in.ProjectID,
				Origin:    domaineditor.OriginAgent,
				Label:     strings.TrimSpace(in.Action),
				Ops:       []domaineditor.EditOp{op},
			})
			if err != nil {
				return mcpSafeError(err)
			}
			return mcpJSON(compactEditorSnapshot(snap))
		})

	addMCPTool(server, "editor_history",
		"Undo or redo the most recent edit on an /editor project.",
		func(ctx context.Context, in editorHistoryToolInput) (*mcp.CallToolResult, any, error) {
			if s.editor == nil {
				return mcpError("video editor service is unavailable")
			}
			act := strings.ToLower(strings.TrimSpace(in.Action))
			var (
				snap contracts.EditorProjectSnapshot
				err  error
			)
			switch act {
			case "undo":
				snap, err = s.editor.Undo(guardCtx(ctx), in.ProjectID, domaineditor.OriginAgent)
			case "redo":
				snap, err = s.editor.Redo(guardCtx(ctx), in.ProjectID, domaineditor.OriginAgent)
			default:
				return mcpError(fmt.Sprintf("unsupported history action %q (expected undo or redo)", in.Action))
			}
			if err != nil {
				return mcpSafeError(err)
			}
			return mcpJSON(compactEditorSnapshot(snap))
		})

	addMCPTool(server, "editor_export",
		"Export the /editor project timeline to MP4/WebM/ProRes MOV or Audio-only (MP3/WAV) with optional upscale (1080p/4k) and GPU encoding.",
		func(ctx context.Context, in editorExportToolInput) (*mcp.CallToolResult, any, error) {
			if s.editor == nil {
				return mcpError("video editor service is unavailable")
			}
			payload := contracts.EditorExportPayload{
				ProjectID:      in.ProjectID,
				OutputDir:      in.OutputDir,
				OutputName:     in.OutputName,
				Format:         contracts.EditorExportFormat(strings.ToLower(strings.TrimSpace(in.Format))),
				Upscale:        contracts.EditorExportUpscale(strings.ToLower(strings.TrimSpace(in.Upscale))),
				Encoder:        contracts.EditorExportEncoder(strings.TrimSpace(in.Encoder)),
				Quality:        contracts.EditorExportQuality(strings.TrimSpace(in.Quality)),
				Resolution:     in.Resolution,
				FPS:            in.FPS,
				InPointMs:      in.InPointMs,
				OutPointMs:     in.OutPointMs,
				UseInOutRange:  in.UseInOutRange,
				Overwrite:      in.Overwrite,
				LoudnessTarget: domaineditor.LoudnessTarget(strings.TrimSpace(in.LoudnessTarget)),
				AspectRatio:    strings.TrimSpace(in.AspectRatio),
				ReframeX:       in.ReframeX,
				ReframeY:       in.ReframeY,
			}
			if err := payload.Validate(); err != nil {
				return mcpSafeError(err)
			}

			outDir := strings.TrimSpace(in.OutputDir)
			outsideTrusted := false
			if outDir != "" {
				if s.policy != nil {
					resolved, err := resolvePolicyDir(s.policy, outDir)
					if err != nil {
						return mcpSafeError(err)
					}
					if !s.policy.IsTrusted(resolved) {
						return mcpError("output_dir is outside allowed workspace, media, or trusted folders")
					}
					payload.OutputDir = resolved
					outDir = resolved
				} else {
					outsideTrusted = true
				}
			}

			if outsideTrusted || !s.skipTrustedApproval() {
				fmtLabel := strings.TrimSpace(string(payload.Format))
				if fmtLabel == "" {
					fmtLabel = string(contracts.EditorFormatMP4H264)
				}
				summary := fmt.Sprintf("Export video project %s (%s)", in.ProjectID, fmtLabel)
				if outDir != "" {
					summary += " (" + outDir + ")"
				}
				return s.needsApproval(ctx, "editor_export", contracts.NodeTypeEditorExport, payload,
					"Export Video Editor project", summary,
					func(execCtx context.Context) (any, error) {
						return s.editor.ExportProject(engine.WithFileGuard(execCtx, s.CheckTrustedFile), payload)
					})
			}

			res, err := s.editor.ExportProject(guardCtx(ctx), payload)
			if err != nil {
				return mcpSafeError(err)
			}
			return mcpJSON(res)
		})

	s.registerEditorPhase23Tools(server, guardCtx)
}

func (s *Service) executeApprovedEditorTool(guardedCtx context.Context, toolName, inputJSON string) (any, bool, error) {
	if s.editor == nil {
		return nil, false, nil
	}
	switch toolName {
	case "editor_export":
		var p contracts.EditorExportPayload
		if err := json.Unmarshal([]byte(inputJSON), &p); err != nil {
			return nil, true, apperr.Wrap(apperr.CodeBadRequest, "invalid editor_export input", err)
		}
		res, err := s.editor.ExportProject(guardedCtx, p)
		return res, true, err
	case "editor_analyze_media":
		var p contracts.EditorAnalyzeMediaPayload
		if err := json.Unmarshal([]byte(inputJSON), &p); err != nil {
			return nil, true, apperr.Wrap(apperr.CodeBadRequest, "invalid editor_analyze_media input", err)
		}
		res, err := s.editor.AnalyzeMedia(guardedCtx, p)
		if err != nil {
			return nil, true, err
		}
		return formatEditorAnalyzeMediaResult(res), true, nil
	default:
		return nil, false, nil
	}
}

func sortClipsForGroupMove(clips []domaineditor.Clip, delta int64) {
	// Execute rightmost clips first when shifting right, leftmost first when shifting left so overwrite avoids self-collision.
	for i := 0; i < len(clips); i++ {
		for j := i + 1; j < len(clips); j++ {
			swap := false
			if delta > 0 {
				swap = clips[j].StartMs > clips[i].StartMs
			} else {
				swap = clips[j].StartMs < clips[i].StartMs
			}
			if swap {
				clips[i], clips[j] = clips[j], clips[i]
			}
		}
	}
}

func buildEditClipOps(in editorEditClipToolInput, targetIDs []string) ([]domaineditor.EditOp, error) {
	act := strings.ToLower(strings.TrimSpace(in.Action))
	primaryID := targetIDs[0]
	switch act {
	case "move":
		if in.StartMs == nil && in.DeltaMs == nil && strings.TrimSpace(in.TargetTrackID) == "" {
			return nil, apperr.Validation("move requires start_ms, delta_ms, or target_track_id")
		}
		var delta int64
		if in.DeltaMs != nil {
			delta = *in.DeltaMs
		}
		return []domaineditor.EditOp{{
			Op:            domaineditor.OpMoveClip,
			ClipID:        primaryID,
			TargetTrackID: in.TargetTrackID,
			StartMs:       in.StartMs,
			DeltaMs:       delta,
			Ripple:        in.Ripple,
			KeepLinked:    in.KeepLinked,
			Unlink:        in.Unlink,
		}}, nil
	case "trim":
		return []domaineditor.EditOp{{
			Op:            domaineditor.OpTrimClip,
			ClipID:        primaryID,
			StartMs:       in.StartMs,
			DurationMs:    in.DurationMs,
			SourceStartMs: in.SourceStartMs,
			Ripple:        in.Ripple,
			KeepLinked:    in.KeepLinked,
		}}, nil
	case "duplicate":
		return []domaineditor.EditOp{{
			Op:         domaineditor.OpDuplicateClip,
			ClipID:     primaryID,
			StartMs:    in.StartMs,
			KeepLinked: in.KeepLinked,
		}}, nil
	case "detach_audio":
		return []domaineditor.EditOp{{
			Op:            domaineditor.OpDetachAudio,
			ClipID:        primaryID,
			TargetTrackID: in.TargetTrackID,
		}}, nil
	case "freeze", "reverse", "update_text", "update_solid", "update_opacity", "update_audio":
		freeze := in.Freeze
		reversed := in.Reversed
		if act == "freeze" && freeze == nil {
			v := true
			freeze = &v
		}
		if act == "reverse" && reversed == nil {
			v := true
			reversed = &v
		}
		op := domaineditor.EditOp{
			Op:         domaineditor.OpUpdateClip,
			Name:       in.Name,
			GainDB:     in.GainDB,
			Muted:      in.Muted,
			Opacity:    in.Opacity,
			Freeze:     freeze,
			Reversed:   reversed,
			SolidColor: in.SolidColor,
			TextStyle:  in.TextStyle,
		}
		return []domaineditor.EditOp{withClipTargets(op, targetIDs)}, nil
	case "set_keyframes":
		if !in.ClearKeyframes && len(in.Keyframes) == 0 {
			return nil, apperr.Validation("set_keyframes requires keyframes or clear_keyframes=true")
		}
		op := domaineditor.EditOp{
			Op:             domaineditor.OpUpdateClip,
			Keyframes:      in.Keyframes,
			ClearKeyframes: in.ClearKeyframes,
		}
		return []domaineditor.EditOp{withClipTargets(op, targetIDs)}, nil
	default:
		return nil, apperr.Validation(fmt.Sprintf("unsupported editor_edit_clip action %q", in.Action))
	}
}

func withClipTargets(op domaineditor.EditOp, targetIDs []string) domaineditor.EditOp {
	if len(targetIDs) == 1 {
		op.ClipID = targetIDs[0]
	} else {
		op.ClipIDs = targetIDs
	}
	return op
}

func buildManageTrackOp(in editorManageTrackToolInput) (domaineditor.EditOp, error) {
	act := strings.ToLower(strings.TrimSpace(in.Action))
	switch act {
	case "add":
		return domaineditor.EditOp{
			Op:        domaineditor.OpAddTrack,
			TrackKind: domaineditor.TrackKind(strings.TrimSpace(in.Kind)),
			TrackName: in.Name,
		}, nil
	case "delete":
		return domaineditor.EditOp{
			Op:      domaineditor.OpDeleteTrack,
			TrackID: in.TrackID,
		}, nil
	case "update":
		return domaineditor.EditOp{
			Op:               domaineditor.OpUpdateTrack,
			TrackID:          in.TrackID,
			TrackName:        in.Name,
			TrackHidden:      in.Hidden,
			TrackMuted:       in.Muted,
			TrackSolo:        in.Solo,
			TrackLocked:      in.Locked,
			TrackGainDB:      in.GainDB,
			DuckUnderTrackID: in.DuckUnderTrackID,
			DuckDB:           in.DuckDB,
		}, nil
	case "reorder":
		return domaineditor.EditOp{
			Op:         domaineditor.OpReorderTracks,
			TrackOrder: in.TrackOrder,
		}, nil
	default:
		return domaineditor.EditOp{}, apperr.Validation(fmt.Sprintf("unsupported editor_manage_track action %q", in.Action))
	}
}

func buildMarkersRangeOp(in editorSetMarkersRangeToolInput) (domaineditor.EditOp, error) {
	act := strings.ToLower(strings.TrimSpace(in.Action))
	switch act {
	case "add_marker":
		return domaineditor.EditOp{
			Op: domaineditor.OpAddMarker,
			Marker: &domaineditor.Marker{
				ID:     in.MarkerID,
				TimeMs: in.TimeMs,
				Name:   in.Name,
				Color:  in.Color,
			},
		}, nil
	case "delete_marker":
		return domaineditor.EditOp{
			Op:       domaineditor.OpDeleteMarker,
			MarkerID: in.MarkerID,
		}, nil
	case "set_in_out":
		return domaineditor.EditOp{
			Op:         domaineditor.OpSetInOut,
			InPointMs:  in.InPointMs,
			OutPointMs: in.OutPointMs,
		}, nil
	case "clear_in_out":
		return domaineditor.EditOp{
			Op:         domaineditor.OpSetInOut,
			ClearInOut: true,
		}, nil
	default:
		return domaineditor.EditOp{}, apperr.Validation(fmt.Sprintf("unsupported editor_set_markers_range action %q", in.Action))
	}
}

func buildManageFoldersOp(in editorManageFoldersToolInput) (domaineditor.EditOp, string, error) {
	act := strings.ToLower(strings.TrimSpace(in.Action))
	name := strings.TrimSpace(in.FolderName)
	newName := strings.TrimSpace(in.NewFolderName)
	var label string
	switch act {
	case "add":
		if name == "" {
			return domaineditor.EditOp{}, "", apperr.Validation("folder_name is required")
		}
		label = fmt.Sprintf("Add media folder %q", name)
	case "rename":
		if name == "" || newName == "" {
			return domaineditor.EditOp{}, "", apperr.Validation("folder_name and new_folder_name are required")
		}
		label = fmt.Sprintf("Rename media folder %q to %q", name, newName)
	case "delete":
		if name == "" {
			return domaineditor.EditOp{}, "", apperr.Validation("folder_name is required")
		}
		label = fmt.Sprintf("Delete media folder %q", name)
	default:
		return domaineditor.EditOp{}, "", apperr.Validation(fmt.Sprintf("unsupported editor_manage_folders action %q", in.Action))
	}
	return domaineditor.EditOp{
		Op:            domaineditor.OpManageMediaFolders,
		FolderAction:  act,
		FolderName:    name,
		NewFolderName: newName,
	}, label, nil
}

func compactEditorSnapshot(snap contracts.EditorProjectSnapshot) map[string]any {
	return map[string]any{
		"project_id":    snap.Record.ID,
		"slug":          snap.Record.Slug,
		"title":         snap.Record.Title,
		"root_dir":      snap.Record.RootDir,
		"revision":      snap.Document.Revision,
		"duration_ms":   snap.Record.DurationMs,
		"width":         snap.Document.Width,
		"height":        snap.Document.Height,
		"fps":           snap.Document.FPS,
		"in_point_ms":   snap.Document.InPointMs,
		"out_point_ms":  snap.Document.OutPointMs,
		"can_undo":      snap.CanUndo,
		"can_redo":      snap.CanRedo,
		"undo_label":    snap.UndoLabel,
		"redo_label":    snap.RedoLabel,
		"tracks":        snap.Document.Tracks,
		"markers":       snap.Document.Markers,
		"captions":      snap.Document.Captions,
		"media_folders": snap.Document.MediaFolders,
		"media_bin":     snap.Document.MediaBin,
	}
}
