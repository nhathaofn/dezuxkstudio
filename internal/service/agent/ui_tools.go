package agent

import (
	"context"
	"fmt"
	"maps"
	"os"
	"strings"

	"app/internal/contracts"
	"app/internal/engine"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

var allowedUIRoutes = map[string]bool{
	"/":          true,
	"/studio":    true,
	"/editor":    true,
	"/watermark": true,
	"/image":     true,
	"/video":     true,
	"/tts":       true,
	"/settings":  true,
}

var allowedStudioStages = map[string]bool{
	"script":     true,
	"assets":     true,
	"storyboard": true,
	"video":      true,
	"export":     true,
	"settings":   true,
}

var featureToRoute = map[string]string{
	contracts.NodeTypeWatermarkRemover:  "/watermark",
	contracts.NodeTypeVideoWMRemove:     "/watermark",
	contracts.NodeTypeImageGenerate:     "/image",
	contracts.NodeTypeVideoGenerate:     "/video",
	contracts.NodeTypeTTSGenerate:       "/tts",
	contracts.NodeTypeEditorExport:      "/editor",
	contracts.NodeTypeScriptNormalize:   "/studio",
	contracts.NodeTypeExtractAssets:     "/studio",
	contracts.NodeTypeAuthorShotPrompts: "/studio",
}

var fileFieldNames = map[string]bool{
	"input_path":       true,
	"input_paths":      true,
	"video_input_path": true,
	"start_image":      true,
	"end_image":        true,
	"image_path":       true,
	"video_path":       true,
	"path":             true,
	"paths":            true,
	"refs":             true,
	"reference_images": true,
	"images":           true,
}

type uiNavigateToolInput struct {
	Route string         `json:"route" jsonschema:"Target route: / | /studio | /editor | /watermark | /image | /video | /tts | /settings"`
	State map[string]any `json:"state,omitempty" jsonschema:"Optional navigation state (e.g. settings tab, media_kind: image|video, projectId)"`
}

type uiSetFieldsToolInput struct {
	Feature string         `json:"feature" jsonschema:"Target screen feature node type (e.g. tool.watermark_remover, tool.video_watermark_remove, tool.generate_image, tool.generate_video, tool.generate_tts)"`
	Fields  map[string]any `json:"fields,omitempty" jsonschema:"Input fields and settings keyed by the feature's engine.Spec param names (e.g. prompt, model, aspect_ratio, resolution, duration, corner, workers, inplace, output_dir, text, voice, speed, format, language)"`
	Files   []string       `json:"files,omitempty" jsonschema:"Trusted local media file paths to load into the screen's file input list"`
}

type uiTriggerRunToolInput struct {
	Feature string `json:"feature,omitempty" jsonschema:"Optional target feature node type; defaults to the currently open screen's feature"`
}

type studioFocusViewToolInput struct {
	ProjectID   string   `json:"project_id,omitempty" jsonschema:"Studio project ID or slug to open"`
	EpisodeID   string   `json:"episode_id,omitempty" jsonschema:"Studio episode ID to open"`
	Stage       string   `json:"stage,omitempty" jsonschema:"Studio stage tab: script|assets|storyboard|video|export|settings"`
	TargetKind  string   `json:"target_kind,omitempty" jsonschema:"Optional card type to scroll to and highlight: asset|shot"`
	TargetID    string   `json:"target_id,omitempty" jsonschema:"Optional single asset or shot ID to scroll to and highlight"`
	TargetIDs   []string `json:"target_ids,omitempty" jsonschema:"Optional list of asset or shot IDs to highlight for user review"`
	Drawer      string   `json:"drawer,omitempty" jsonschema:"Optional drawer control: queue|versions|none"`
	ForceReload bool     `json:"force_reload,omitempty" jsonschema:"Force refreshing episode data and clearing stale local editor drafts"`
}

type editorFocusViewToolInput struct {
	ProjectID     string   `json:"project_id,omitempty" jsonschema:"Editor project ID or slug to open"`
	EpisodeID     string   `json:"episode_id,omitempty" jsonschema:"Studio episode ID to open in /editor"`
	SelectClipIDs []string `json:"select_clip_ids,omitempty" jsonschema:"Optional clip IDs to select on the timeline"`
	PlayheadMs    *int64   `json:"playhead_ms,omitempty" jsonschema:"Optional playhead position in milliseconds"`
}

func (s *Service) registerUITools(server *mcpToolset) {
	addMCPTool(server, "ui_navigate",
		"Switch the visible tab/page in the DezuxkStudio window (/, /studio, /editor, /watermark, /image, /video, /tts, /settings).",
		func(ctx context.Context, in uiNavigateToolInput) (*mcp.CallToolResult, any, error) {
			route := strings.TrimSpace(in.Route)
			if !allowedUIRoutes[route] {
				return mcpError(fmt.Sprintf("unsupported route %q; valid routes: /, /studio, /editor, /watermark, /image, /video, /tts, /settings", route))
			}
			cmd := contracts.AgentUICommandEvent{
				Action: contracts.UICommandNavigate,
				Route:  route,
				State:  in.State,
			}
			ack, applied := s.DispatchUICommand(ctx, cmd)
			if applied && !ack.OK {
				return mcpError(ack.Error)
			}
			return mcpJSON(map[string]any{
				"ok":            applied && ack.OK,
				"applied_to_ui": applied,
				"route":         route,
				"message":       uiAckMessage(applied, ack, fmt.Sprintf("Navigated to %s.", route)),
			})
		})

	addMCPTool(server, "ui_set_fields",
		"Navigate to a standalone tool screen (/watermark, /image, /video, /tts) and populate its visible input fields, settings, and trusted files so the user can inspect them live on screen before or during execution.",
		func(ctx context.Context, in uiSetFieldsToolInput) (*mcp.CallToolResult, any, error) {
			feature := strings.TrimSpace(in.Feature)
			route, ok := featureToRoute[feature]
			if !ok {
				return mcpError(fmt.Sprintf("feature %q does not have a live UI form adapter; supported: tool.watermark_remover, tool.video_watermark_remove, tool.generate_image, tool.generate_video, tool.generate_tts", feature))
			}
			if route == "/studio" || route == "/editor" {
				return mcpError(fmt.Sprintf("use studio_focus_view or editor_focus_view for %q", feature))
			}

			validatedFiles := make([]string, 0, len(in.Files))
			for _, raw := range in.Files {
				trimmed := strings.TrimSpace(raw)
				if trimmed == "" {
					continue
				}
				resolved, err := s.policy.ValidateRead(trimmed)
				if err != nil {
					return mcpError(fmt.Sprintf("file %q rejected: %v", trimmed, err))
				}
				validatedFiles = append(validatedFiles, resolved)
			}

			sanitizedFields, err := s.validateUIFields(ctx, feature, in.Fields)
			if err != nil {
				return mcpError(err.Error())
			}

			cmd := contracts.AgentUICommandEvent{
				Action:    contracts.UICommandSetFields,
				Route:     route,
				Feature:   feature,
				Fields:    sanitizedFields,
				Files:     validatedFiles,
				Highlight: true,
			}
			ack, applied := s.DispatchUICommand(ctx, cmd)
			if applied && !ack.OK {
				return mcpError(ack.Error)
			}
			if applied && ack.OK {
				s.syncUIContextFromSetFields(feature, route, sanitizedFields, validatedFiles)
			}
			return mcpJSON(map[string]any{
				"ok":             applied && ack.OK,
				"applied_to_ui":  applied,
				"route":          route,
				"feature":        feature,
				"applied_fields": ack.AppliedFields,
				"skipped_fields": ack.SkippedFields,
				"files_loaded":   len(validatedFiles),
				"message":        uiAckMessage(applied, ack, fmt.Sprintf("Populated %s on %s.", feature, route)),
			})
		})

	addMCPTool(server, "ui_trigger_run",
		"Click the visible Run/Generate button on the active standalone tool screen (/watermark, /image, /video, /tts) so loading, live progress, previews, and results render directly in the UI. Destructive settings and paid AI generation still require approval unless auto-approved.",
		func(ctx context.Context, in uiTriggerRunToolInput) (*mcp.CallToolResult, any, error) {
			s.mu.Lock()
			ui := s.uiContext
			s.mu.Unlock()

			feature := strings.TrimSpace(in.Feature)
			if feature == "" {
				feature = strings.TrimSpace(ui.Feature)
			}
			route, ok := featureToRoute[feature]
			if !ok || route == "/studio" || route == "/editor" {
				return mcpError(fmt.Sprintf("cannot trigger run on feature %q; supported: tool.watermark_remover, tool.video_watermark_remove, tool.generate_image, tool.generate_video, tool.generate_tts", feature))
			}

			destructive := s.detectUIDestructive(ctx, feature, ui)
			isPaid := isPaidWorkflowNode(feature, map[string]any{})
			execRun := func(execCtx context.Context) (any, error) {
				return s.executeUITriggerRun(execCtx, feature, route)
			}

			if len(destructive) > 0 || isPaid {
				autoAllowed := len(destructive) == 0 && s.skipTrustedApproval()
				if !autoAllowed {
					summary := fmt.Sprintf("Click Run on %s (%s)", feature, route)
					if len(destructive) > 0 {
						summary += " — destructive options active: " + strings.Join(destructive, ", ")
					} else if isPaid {
						summary += " — triggers paid AI generation"
					}
					return s.needsApproval(ctx, "ui_trigger_run", feature, map[string]any{"feature": feature, "route": route}, "Run "+feature+" in UI", summary, execRun)
				}
			}

			res, err := execRun(ctx)
			if err != nil {
				return mcpError(err.Error())
			}
			return mcpJSON(res)
		})

	addMCPTool(server, "studio_focus_view",
		"Open /studio directly to a specific project, episode, stage tab (script|assets|storyboard|video|export|settings), drawer, and optionally scroll to & highlight asset/shot cards for user review instead of pasting long tables or scripts in chat.",
		func(ctx context.Context, in studioFocusViewToolInput) (*mcp.CallToolResult, any, error) {
			stage := strings.ToLower(strings.TrimSpace(in.Stage))
			if stage != "" && !allowedStudioStages[stage] {
				return mcpError(fmt.Sprintf("invalid stage %q; valid: script, assets, storyboard, video, export, settings", stage))
			}
			targetKind := strings.ToLower(strings.TrimSpace(in.TargetKind))
			if targetKind != "" && targetKind != "asset" && targetKind != "shot" {
				return mcpError(fmt.Sprintf("invalid target_kind %q; valid: asset, shot", targetKind))
			}
			drawer := strings.ToLower(strings.TrimSpace(in.Drawer))
			if drawer != "" && drawer != "queue" && drawer != "versions" && drawer != "none" {
				return mcpError(fmt.Sprintf("invalid drawer %q; valid: queue, versions, none", drawer))
			}

			projectID := strings.TrimSpace(in.ProjectID)
			if projectID != "" && s.studio != nil {
				if det, err := s.studio.GetProject(engine.WithFileGuard(ctx, s.CheckTrustedFile), projectID); err == nil {
					projectID = det.Project.ID
				}
			}
			episodeID := strings.TrimSpace(in.EpisodeID)
			if episodeID != "" && projectID == "" && s.studio != nil {
				if det, err := s.studio.GetEpisode(engine.WithFileGuard(ctx, s.CheckTrustedFile), episodeID); err == nil {
					projectID = det.Project.ID
				}
			}

			focus := &contracts.AgentUIStudioFocus{
				ProjectID:   projectID,
				EpisodeID:   episodeID,
				Stage:       stage,
				TargetKind:  targetKind,
				TargetID:    strings.TrimSpace(in.TargetID),
				TargetIDs:   compactNonEmpty(in.TargetIDs),
				Drawer:      drawer,
				ForceReload: in.ForceReload,
			}
			cmd := contracts.AgentUICommandEvent{
				Action:    contracts.UICommandStudioFocus,
				Route:     "/studio",
				Studio:    focus,
				Highlight: focus.TargetID != "" || len(focus.TargetIDs) > 0,
			}
			ack, applied := s.DispatchUICommand(ctx, cmd)
			if applied && !ack.OK {
				return mcpError(ack.Error)
			}
			return mcpJSON(map[string]any{
				"ok":            applied && ack.OK,
				"applied_to_ui": applied,
				"route":         "/studio",
				"focus":         focus,
				"message":       uiAckMessage(applied, ack, "Focused Studio view."),
			})
		})

	addMCPTool(server, "editor_focus_view",
		"Open /editor directly to a project or Studio episode timeline, optionally selecting clip IDs and moving the playhead so the user sees the edit live.",
		func(ctx context.Context, in editorFocusViewToolInput) (*mcp.CallToolResult, any, error) {
			projectID := strings.TrimSpace(in.ProjectID)
			if projectID != "" && s.editor != nil {
				if snap, err := s.editor.GetProject(ctx, projectID); err == nil {
					projectID = snap.Record.ID
				}
			}
			focus := &contracts.AgentUIEditorFocus{
				ProjectID:     projectID,
				EpisodeID:     strings.TrimSpace(in.EpisodeID),
				SelectClipIDs: compactNonEmpty(in.SelectClipIDs),
				PlayheadMs:    in.PlayheadMs,
			}
			cmd := contracts.AgentUICommandEvent{
				Action:    contracts.UICommandEditorFocus,
				Route:     "/editor",
				Editor:    focus,
				Highlight: len(focus.SelectClipIDs) > 0,
			}
			ack, applied := s.DispatchUICommand(ctx, cmd)
			if applied && !ack.OK {
				return mcpError(ack.Error)
			}
			return mcpJSON(map[string]any{
				"ok":            applied && ack.OK,
				"applied_to_ui": applied,
				"route":         "/editor",
				"focus":         focus,
				"message":       uiAckMessage(applied, ack, "Focused Editor view."),
			})
		})
}

func (s *Service) validateUIFields(ctx context.Context, feature string, fields map[string]any) (map[string]any, error) {
	if len(fields) == 0 {
		return nil, nil
	}
	out := make(map[string]any, len(fields))
	maps.Copy(out, fields)

	var spec *engine.Spec
	if s.workflow != nil {
		if sp, ok := specByType(s.workflow.Specs(ctx), feature); ok {
			spec = &sp
		}
	}

	paramMap := map[string]engine.Param{}
	if spec != nil {
		for _, p := range spec.Params {
			paramMap[p.Name] = p
		}
	}

	for key, val := range out {
		if p, hasParam := paramMap[key]; hasParam && p.Secret {
			return nil, fmt.Errorf("setting %q is a secret and cannot be placed in UI form fields", key)
		}
		if p, hasParam := paramMap[key]; hasParam && p.Role == engine.ParamRoleOutputDir {
			dirStr, _ := val.(string)
			dirStr = strings.TrimSpace(dirStr)
			if dirStr != "" {
				resolved, err := s.policy.Resolve(dirStr)
				if err != nil {
					return nil, fmt.Errorf("setting %q rejected: %w", key, err)
				}
				if st, err := os.Stat(resolved); err == nil && !st.IsDir() {
					return nil, fmt.Errorf("setting %q must be a folder, %q is a file", key, resolved)
				}
				out[key] = resolved
			}
			continue
		}
		if key == "output_dir" {
			dirStr, _ := val.(string)
			dirStr = strings.TrimSpace(dirStr)
			if dirStr != "" {
				resolved, err := s.policy.Resolve(dirStr)
				if err != nil {
					return nil, fmt.Errorf("setting %q rejected: %w", key, err)
				}
				if st, err := os.Stat(resolved); err == nil && !st.IsDir() {
					return nil, fmt.Errorf("setting %q must be a folder, %q is a file", key, resolved)
				}
				out[key] = resolved
			}
			continue
		}
		if fileFieldNames[key] {
			switch typed := val.(type) {
			case string:
				if strings.TrimSpace(typed) != "" {
					resolved, err := s.policy.ValidateRead(strings.TrimSpace(typed))
					if err != nil {
						return nil, fmt.Errorf("field %q rejected: %w", key, err)
					}
					out[key] = resolved
				}
			case []any:
				resList := make([]string, 0, len(typed))
				for _, item := range typed {
					str, ok := item.(string)
					if !ok || strings.TrimSpace(str) == "" {
						continue
					}
					resolved, err := s.policy.ValidateRead(strings.TrimSpace(str))
					if err != nil {
						return nil, fmt.Errorf("field %q rejected: %w", key, err)
					}
					resList = append(resList, resolved)
				}
				out[key] = resList
			}
			continue
		}
		if p, hasParam := paramMap[key]; hasParam {
			validated, err := s.validateParam(p, val)
			if err != nil {
				return nil, err
			}
			out[key] = validated
		}
	}
	return out, nil
}

func (s *Service) executeUITriggerRun(execCtx context.Context, feature, route string) (any, error) {
	feature = strings.TrimSpace(feature)
	if route = strings.TrimSpace(route); route == "" {
		var ok bool
		route, ok = featureToRoute[feature]
		if !ok || route == "/studio" || route == "/editor" {
			return nil, fmt.Errorf("cannot trigger run on feature %q", feature)
		}
	}
	cmd := contracts.AgentUICommandEvent{
		Action:  contracts.UICommandTriggerRun,
		Route:   route,
		Feature: feature,
	}
	ack, applied := s.DispatchUICommand(execCtx, cmd)
	if applied && !ack.OK {
		return nil, fmt.Errorf("%s", ack.Error)
	}
	return map[string]any{
		"ok":            applied && ack.OK,
		"applied_to_ui": applied,
		"route":         route,
		"feature":       feature,
		"message":       uiAckMessage(applied, ack, fmt.Sprintf("Triggered %s on %s.", feature, route)),
	}, nil
}

func (s *Service) syncUIContextFromSetFields(feature, route string, fields map[string]any, files []string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.uiContext.Feature != feature {
		s.uiContext.Feature = feature
		s.uiContext.Route = route
		s.uiContext.Settings = make(map[string]string, len(fields))
	} else {
		if route != "" {
			s.uiContext.Route = route
		}
		if s.uiContext.Settings == nil {
			s.uiContext.Settings = make(map[string]string, len(fields))
		}
	}
	for k, v := range fields {
		if v == nil {
			delete(s.uiContext.Settings, k)
			continue
		}
		s.uiContext.Settings[k] = fmt.Sprint(v)
	}
	if len(files) > 0 {
		s.uiContext.SelectedFiles = append([]string(nil), files...)
	}
}

func (s *Service) detectUIDestructive(ctx context.Context, feature string, ui UIContext) []string {
	if s.workflow == nil || ui.Feature != feature {
		return nil
	}
	spec, ok := specByType(s.workflow.Specs(ctx), feature)
	if !ok {
		return nil
	}
	var out []string
	for _, p := range spec.Params {
		if !p.Destructive {
			continue
		}
		val := strings.ToLower(strings.TrimSpace(ui.Settings[p.Name]))
		if val == "true" || val == "1" || val == "yes" {
			out = append(out, p.Label)
		}
	}
	return out
}

func uiAckMessage(applied bool, ack contracts.AgentUICommandAckPayload, fallback string) string {
	if !applied {
		if ack.Error != "" {
			return ack.Error
		}
		return "UI command was not acknowledged by an active window."
	}
	if ack.Message != "" {
		return ack.Message
	}
	return fallback
}

func compactNonEmpty(in []string) []string {
	if len(in) == 0 {
		return nil
	}
	out := make([]string, 0, len(in))
	for _, v := range in {
		if v = strings.TrimSpace(v); v != "" {
			out = append(out, v)
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}
