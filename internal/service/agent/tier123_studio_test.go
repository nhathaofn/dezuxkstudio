package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"app/internal/config"
	"app/internal/contracts"
	domainagent "app/internal/domain/agent"
	"app/internal/engine"
	"app/internal/paths"
	studiosvc "app/internal/service/studio"
	"app/internal/service/workflow"
	"app/internal/storage/sqlite"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type stubTextReadiness struct{ ready bool }

func (s stubTextReadiness) IsTextProviderReady(context.Context) bool { return s.ready }

type tier123AgentWorkflow struct {
	*workflow.Service
	mu           sync.Mutex
	inspectCalls []contracts.VideoContactSheetInput
}

func (w *tier123AgentWorkflow) RunNode(ctx context.Context, nodeType string, input json.RawMessage) (any, error) {
	if nodeType == contracts.NodeTypeVideoContactSheet {
		var in contracts.VideoContactSheetInput
		_ = json.Unmarshal(input, &in)
		w.mu.Lock()
		w.inspectCalls = append(w.inspectCalls, in)
		w.mu.Unlock()
		outDir := in.OutputDir
		if outDir == "" {
			outDir = filepath.Dir(in.VideoPath.LocalURL)
		}
		if err := os.MkdirAll(outDir, 0o755); err != nil {
			return nil, err
		}
		sheetPath := filepath.Join(outDir, "sheet_agent_test.jpg")
		img := image.NewRGBA(image.Rect(0, 0, 160, 90))
		for y := 0; y < 90; y++ {
			for x := 0; x < 160; x++ {
				img.Set(x, y, color.RGBA{R: 40, G: 110, B: 200, A: 255})
			}
		}
		f, err := os.Create(sheetPath)
		if err != nil {
			return nil, err
		}
		encErr := jpeg.Encode(f, img, &jpeg.Options{Quality: 85})
		_ = f.Close()
		if encErr != nil {
			return nil, encErr
		}
		return contracts.VideoContactSheetOutput{
			Sheets:     []engine.MediaRef{engine.RefFor(sheetPath, engine.MediaImage)},
			SheetPaths: []string{sheetPath},
			Signals: contracts.VideoSignals{
				DurationSec: 4.0,
				Cuts:        []contracts.VideoSignalCut{{TimeSec: 1.5, Score: 0.72}},
			},
			Frames: []contracts.ContactSheetFrameMeta{
				{Index: 0, SheetIndex: 0, TimeSec: 1.5, TimelineMs: 1500, Signals: []string{"CUT"}},
			},
			Summary: "1 contact sheet",
		}, nil
	}
	return w.Service.RunNode(ctx, nodeType, input)
}

func TestTier123MCPTools_WorkflowPlanBatchRefactorInspectAndTemplates(t *testing.T) {
	ctx := context.Background()
	base := t.TempDir()
	ws := filepath.Join(base, "data", "workspace")
	projectsDir := filepath.Join(ws, "projects")
	mediaDir := filepath.Join(base, "data", "media")
	profilesDir := filepath.Join(base, "data", "agent-profiles")
	for _, d := range []string{ws, projectsDir, mediaDir, profilesDir} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}

	db, err := sqlite.Open(ctx, sqlite.Options{
		Path:          filepath.Join(base, "data", "studio_tier123.db"),
		BackupDir:     filepath.Join(base, "data", "backups"),
		BackupsToKeep: 1,
		BusyTimeout:   time.Second,
		Logger:        slog.New(slog.DiscardHandler),
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })

	baseWF, err := workflow.New(workflow.Options{
		Paths:   paths.Paths{Data: filepath.Join(base, "data")},
		Logger:  slog.New(slog.DiscardHandler),
		TextGen: &stubStudioMCPTextGen{},
	})
	if err != nil {
		t.Fatal(err)
	}
	wf := &tier123AgentWorkflow{Service: baseWF}

	cfg := config.Default(config.ModeDesktop).Studio
	repo := sqlite.NewStudioRepository(db)
	stSvc := studiosvc.New(studiosvc.Options{
		Repo:          repo,
		Workflow:      wf,
		StudioConfig:  cfg,
		ProjectsDir:   projectsDir,
		TextReadiness: stubTextReadiness{ready: false},
		Logger:        slog.New(slog.DiscardHandler),
	})

	agentRepo := sqlite.NewAgentRepository(db)
	if err := agentRepo.SaveConversation(ctx, domainagent.Conversation{
		ID:         "conv-tier123",
		ProviderID: domainagent.ProviderCodex,
		Title:      "Tier123 Test",
		CreatedAt:  time.Now().UnixMilli(),
		UpdatedAt:  time.Now().UnixMilli(),
	}); err != nil {
		t.Fatal(err)
	}
	svc, err := New(Options{
		Repo:         agentRepo,
		DataDir:      filepath.Join(base, "data"),
		WorkspaceDir: ws,
		MediaDir:     mediaDir,
		ProfilesDir:  profilesDir,
		Logger:       slog.New(slog.DiscardHandler),
		Workflow:     wf,
		Studio:       stSvc,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = svc.Close() })
	svc.mu.Lock()
	svc.conversationID = "conv-tier123"
	svc.mu.Unlock()

	sT, cT := mcp.NewInMemoryTransports()
	ss, err := svc.buildMCPServer().Connect(ctx, sT, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ss.Close() })
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "tier123-test"}, nil).Connect(ctx, cT, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cs.Close() })

	// 1. workflow_list_templates exposes all 3 canonical DAG templates.
	tplRes := callMCPJSON(t, cs, "workflow_list_templates", map[string]any{})
	tplList, _ := tplRes["templates"].([]any)
	if len(tplList) != 3 {
		t.Fatalf("expected 3 workflow templates, got %d (%+v)", len(tplList), tplRes)
	}

	// 2. Create gated project + assets + check studio_workflow_plan.
	created := callMCPJSON(t, cs, "studio_project_create", map[string]any{
		"title":                "Tier123 Noir",
		"genre":                "narration",
		"auto_approve_batches": false,
	})
	projID := created["project"].(map[string]any)["id"].(string)
	epID := created["active_episode"].(map[string]any)["episode"].(map[string]any)["id"].(string)

	callMCPJSON(t, cs, "studio_save_script", map[string]any{
		"episode_id": epID,
		"raw_script": "@Minh steps into @Cafe under neon rain while @Minh_Alt checks a note.",
	})

	callMCPJSON(t, cs, "studio_asset_upsert", map[string]any{
		"project_id": projID,
		"kind":       "character",
		"name":       "Minh",
		"code_tag":   "@Minh",
		"prompt":     "Detective Minh",
	})
	callMCPJSON(t, cs, "studio_asset_upsert", map[string]any{
		"project_id": projID,
		"kind":       "character",
		"name":       "Minh Duplicate",
		"code_tag":   "@Minh_Alt",
		"prompt":     "Duplicate",
	})
	aMinhDetail, err := stSvc.GetProject(ctx, projID)
	if err != nil {
		t.Fatal(err)
	}
	var minhID, dupID string
	for _, a := range aMinhDetail.Assets {
		switch a.CodeTag {
		case "@Minh":
			minhID = a.ID
		case "@Minh_Alt":
			dupID = a.ID
		}
	}
	if minhID == "" || dupID == "" {
		t.Fatalf("missing assets after upsert: %+v", aMinhDetail.Assets)
	}

	planRes := callMCPJSON(t, cs, "studio_workflow_plan", map[string]any{"episode_id": epID})
	if ready, _ := planRes["text_provider_ready"].(bool); ready {
		t.Fatalf("expected text_provider_ready=false when stub readiness is false")
	}

	// 3. Batch upsert shots (replace_all=false) runs directly without approval.
	batchRes := callMCPJSON(t, cs, "studio_shots_batch_upsert", map[string]any{
		"episode_id": epID,
		"shots": []map[string]any{
			{
				"seq":            1,
				"scene_code":     "S01",
				"title":          "Alley Arrival",
				"image_prompt":   "Rainy neon alley @Minh",
				"duration_sec":   4,
				"ref_asset_tags": []string{"@Minh", "@Minh_Alt"},
			},
			{
				"seq":            2,
				"scene_code":     "S01",
				"title":          "Letter Check",
				"image_prompt":   "Close up @Minh_Alt holding letter",
				"duration_sec":   5,
				"narration_text": "Một lá thư ướt sũng.",
				"ref_asset_tags": []string{"@Minh_Alt"},
			},
		},
	})
	if got := len(batchRes["shots"].([]any)); got != 2 {
		t.Fatalf("expected 2 batch-upserted shots, got %d", got)
	}

	// 4. Batch upsert with replace_all=true on gated project triggers approval.
	gateReplace := callMCPJSON(t, cs, "studio_shots_batch_upsert", map[string]any{
		"episode_id":  epID,
		"replace_all": true,
		"shots": []map[string]any{
			{
				"seq":            1,
				"scene_code":     "S01",
				"title":          "Replaced Shot",
				"image_prompt":   "Wide shot @Minh and @Minh_Alt",
				"duration_sec":   4,
				"ref_asset_tags": []string{"@Minh", "@Minh_Alt"},
			},
		},
	})
	if gateReplace["status"] != "needs_approval" {
		t.Fatalf("expected replace_all=true on gated project to require approval, got %+v", gateReplace)
	}
	reqID, _ := gateReplace["approval_id"].(string)
	if err := svc.ResolveApproval(ctx, reqID, true); err != nil {
		t.Fatalf("ResolveApproval(replace_all): %v", err)
	}
	afterReplace, err := stSvc.GetEpisode(ctx, epID)
	if err != nil || len(afterReplace.Shots) != 1 || afterReplace.Shots[0].Title != "Replaced Shot" {
		t.Fatalf("expected 1 replaced shot Replaced Shot after approval, got %+v (err=%v)", afterReplace.Shots, err)
	}

	// 5. Asset rename cascades @Minh -> @MinhHero across raw script & shots.
	renRes := callMCPJSON(t, cs, "studio_asset_rename", map[string]any{
		"project_id":   projID,
		"asset_id":     minhID,
		"new_name":     "Minh Hero",
		"new_code_tag": "@MinhHero",
	})
	if updatedShots, _ := renRes["updated_shots_count"].(float64); updatedShots < 1 {
		t.Fatalf("expected updated_shots_count >= 1 after rename, got %+v", renRes)
	}

	// 6. Asset merge dry_run=true does not delete source asset, dry_run=false requires approval then merges.
	dryMerge := callMCPJSON(t, cs, "studio_asset_merge", map[string]any{
		"project_id":      projID,
		"source_asset_id": dupID,
		"target_asset_id": minhID,
		"dry_run":         true,
	})
	if dry, _ := dryMerge["dry_run"].(bool); !dry {
		t.Fatalf("expected dry_run=true in response: %+v", dryMerge)
	}
	gateMerge := callMCPJSON(t, cs, "studio_asset_merge", map[string]any{
		"project_id":      projID,
		"source_asset_id": dupID,
		"target_asset_id": minhID,
		"dry_run":         false,
	})
	if gateMerge["status"] != "needs_approval" {
		t.Fatalf("expected merge dry_run=false on gated project to require approval, got %+v", gateMerge)
	}
	if err := svc.ResolveApproval(ctx, gateMerge["approval_id"].(string), true); err != nil {
		t.Fatalf("ResolveApproval(merge): %v", err)
	}
	projDetail, err := stSvc.GetProject(ctx, projID)
	if err != nil {
		t.Fatal(err)
	}
	if len(projDetail.Assets) != 1 || projDetail.Assets[0].CodeTag != "@MinhHero" {
		t.Fatalf("expected 1 surviving asset @MinhHero after merge, got %+v", projDetail.Assets)
	}

	// 7. Attach video file inside episode workspace, then call studio_inspect_shots -> returns TextContent + ImageContent!
	epDetail, err := stSvc.GetEpisode(ctx, epID)
	if err != nil {
		t.Fatal(err)
	}
	sh := epDetail.Shots[0]
	vidPath := filepath.Join(projectsDir, epDetail.Project.Slug, "episodes", epDetail.Episode.Code, "media", "videos", "sh01.mp4")
	if err := os.MkdirAll(filepath.Dir(vidPath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(vidPath, []byte("mp4-test"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := stSvc.UpsertShot(ctx, contracts.StudioShotUpsertPayload{
		ID:        sh.ID,
		EpisodeID: epID,
		VideoPath: &vidPath,
	}); err != nil {
		t.Fatal(err)
	}

	inspectRes, err := cs.CallTool(ctx, &mcp.CallToolParams{
		Name: "studio_inspect_shots",
		Arguments: map[string]any{
			"episode_id": epID,
		},
	})
	if err != nil {
		t.Fatalf("studio_inspect_shots CallTool: %v", err)
	}
	if inspectRes.IsError || len(inspectRes.Content) < 2 {
		t.Fatalf("expected TextContent + ImageContent from studio_inspect_shots, got isError=%v contentLen=%d (%+v)",
			inspectRes.IsError, len(inspectRes.Content), inspectRes.Content)
	}
	if _, ok := inspectRes.Content[0].(*mcp.TextContent); !ok {
		t.Fatalf("expected Content[0] to be TextContent, got %T", inspectRes.Content[0])
	}
	imgContent, ok := inspectRes.Content[1].(*mcp.ImageContent)
	if !ok || len(imgContent.Data) == 0 || !strings.HasPrefix(imgContent.MIMEType, "image/") {
		t.Fatalf("expected Content[1] to be non-empty ImageContent, got %T len=%d mime=%v", inspectRes.Content[1], len(imgContent.Data), imgContent.MIMEType)
	}

	// 8. studio_queue_wait returns cleanly when episode queue is idle.
	waitRes := callMCPJSON(t, cs, "studio_queue_wait", map[string]any{
		"episode_id":  epID,
		"timeout_sec": 1,
	})
	if allDone, _ := waitRes["all_done"].(bool); !allDone {
		t.Fatalf("expected all_done=true on empty queue, got %+v", waitRes)
	}

	// 9. Embedded subagent manifests carry Tier 1-3 tools.
	for _, slug := range []string{"script-analyst", "visual-reviewer"} {
		sp, _, err := svc.customizations.ResolveSubagent(slug)
		if err != nil {
			t.Fatalf("ResolveSubagent(%s): %v", slug, err)
		}
		declared := make(map[string]bool, len(sp.Tools))
		for _, tl := range sp.Tools {
			declared[tl] = true
		}
		effective := make(map[string]bool, len(sp.Tools))
		for _, tl := range svc.effectiveSubagentTools(sp.Tools) {
			effective[tl] = true
		}
		if slug == "script-analyst" {
			for _, reqTool := range []string{
				"workspace_write_file",
				"workspace_edit_file",
				"workspace_search_text",
				"skill_read",
				"studio_shots_batch_upsert",
			} {
				if !declared[reqTool] || !effective[reqTool] {
					t.Fatalf("script-analyst missing required tool %q (declared=%v, effective=%v)", reqTool, sp.Tools, effective)
				}
			}
		}
		if slug == "visual-reviewer" && (!declared["studio_inspect_shots"] || !effective["studio_inspect_shots"]) {
			t.Fatalf("visual-reviewer missing studio_inspect_shots: %v", sp.Tools)
		}
	}

	// 10. Explicit runtime provider/model override fails loudly instead of falling back silently.
	parent := &turn{providerID: domainagent.ProviderCodex}
	spec := domainagent.SubagentInfo{Name: "visual-reviewer"}
	if _, _, _, _, err := svc.resolveSubagentExecutionTargetWithOverrides(ctx, parent, spec, "nonexistent-provider", ""); err == nil {
		t.Fatalf("expected error on invalid explicit runtime provider override")
	}
	_, _, _, _, compatErr := svc.resolveSubagentExecutionTargetWithOverrides(ctx, parent, spec, "", "claude-3-7-sonnet")
	if compatErr == nil {
		t.Fatalf("expected error when explicit runtime model is incompatible with root provider %s", parent.providerID)
	}
}

func TestTier123MCPCompactBatchInspectWindowAndSchema(t *testing.T) {
	ctx := context.Background()
	base := t.TempDir()
	ws := filepath.Join(base, "data", "workspace")
	projectsDir := filepath.Join(ws, "projects")
	mediaDir := filepath.Join(base, "data", "media")
	profilesDir := filepath.Join(base, "data", "agent-profiles")
	for _, d := range []string{ws, projectsDir, mediaDir, profilesDir} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}

	db, err := sqlite.Open(ctx, sqlite.Options{
		Path:          filepath.Join(base, "data", "studio_tier123_compact.db"),
		BackupDir:     filepath.Join(base, "data", "backups"),
		BackupsToKeep: 1,
		BusyTimeout:   time.Second,
		Logger:        slog.New(slog.DiscardHandler),
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })

	baseWF, err := workflow.New(workflow.Options{
		Paths:   paths.Paths{Data: filepath.Join(base, "data")},
		Logger:  slog.New(slog.DiscardHandler),
		TextGen: &stubStudioMCPTextGen{},
	})
	if err != nil {
		t.Fatal(err)
	}
	wf := &tier123AgentWorkflow{Service: baseWF}

	stSvc := studiosvc.New(studiosvc.Options{
		Repo:         sqlite.NewStudioRepository(db),
		Workflow:     wf,
		StudioConfig: config.Default(config.ModeDesktop).Studio,
		ProjectsDir:  projectsDir,
		Logger:       slog.New(slog.DiscardHandler),
	})

	agentRepo := sqlite.NewAgentRepository(db)
	if err := agentRepo.SaveConversation(ctx, domainagent.Conversation{
		ID:         "conv-tier123-compact",
		ProviderID: domainagent.ProviderCodex,
		Title:      "Tier123 Compact & Window Test",
		CreatedAt:  time.Now().UnixMilli(),
		UpdatedAt:  time.Now().UnixMilli(),
	}); err != nil {
		t.Fatal(err)
	}

	limits := DefaultLimits()
	limits.StudioCompactShotThreshold = 4
	limits.StudioDefaultShotPageSize = 3
	limits.StudioInspectMaxShotsPerCall = 3
	limits.StudioInspectMaxFramesPerCall = 12

	svc, err := New(Options{
		Repo:         agentRepo,
		DataDir:      filepath.Join(base, "data"),
		WorkspaceDir: ws,
		ProjectsDir:  projectsDir,
		MediaDir:     mediaDir,
		ProfilesDir:  profilesDir,
		Logger:       slog.New(slog.DiscardHandler),
		Workflow:     wf,
		Studio:       stSvc,
		Limits:       limits,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = svc.Close() })
	svc.mu.Lock()
	svc.conversationID = "conv-tier123-compact"
	svc.mu.Unlock()

	sT, cT := mcp.NewInMemoryTransports()
	ss, err := svc.buildMCPServer().Connect(ctx, sT, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ss.Close() })
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "tier123-compact-test"}, nil).Connect(ctx, cT, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cs.Close() })

	// 1. Verify shot_mode schema bugfix on studio_shots_batch_upsert.
	toolsList, err := cs.ListTools(ctx, &mcp.ListToolsParams{})
	if err != nil {
		t.Fatalf("ListTools: %v", err)
	}
	var batchSchemaJSON string
	for _, tl := range toolsList.Tools {
		if tl.Name == "studio_shots_batch_upsert" {
			raw, merr := json.Marshal(tl.InputSchema)
			if merr != nil {
				t.Fatalf("marshal InputSchema: %v", merr)
			}
			batchSchemaJSON = string(raw)
			break
		}
	}
	if !strings.Contains(batchSchemaJSON, "single|grid_2x2|grid_3x3|r2v") {
		t.Fatalf("expected studio_shots_batch_upsert schema to advertise single|grid_2x2|grid_3x3|r2v, got %s", batchSchemaJSON)
	}
	if strings.Contains(batchSchemaJSON, "storyboard_i2v|r2v|tts_only") {
		t.Fatalf("unexpected stale shot_mode schema tag in studio_shots_batch_upsert: %s", batchSchemaJSON)
	}

	created := callMCPJSON(t, cs, "studio_project_create", map[string]any{
		"title": "Batch Window Film",
	})
	projID := created["project"].(map[string]any)["id"].(string)
	epID := created["active_episode"].(map[string]any)["episode"].(map[string]any)["id"].(string)

	// 2. Batch upsert <= threshold stays uncompacted and accepts shot_mode "single" and "r2v".
	smallBatch := callMCPJSON(t, cs, "studio_shots_batch_upsert", map[string]any{
		"episode_id": epID,
		"shots": []map[string]any{
			{"seq": 1, "scene_code": "S01", "title": "Single Shot", "shot_mode": "single"},
			{"seq": 2, "scene_code": "S01", "title": "R2V Shot", "shot_mode": "r2v"},
			{"seq": 3, "scene_code": "S01", "title": "Grid Shot", "shot_mode": "grid_2x2"},
		},
	})
	if _, hasCompact := smallBatch["compact"]; hasCompact {
		t.Fatalf("expected uncompacted batch response below threshold, got %+v", smallBatch)
	}
	if len(smallBatch["shots"].([]any)) != 3 {
		t.Fatalf("expected 3 shots in uncompacted batch response, got %+v", smallBatch)
	}

	// Explicit compact=true forces compact receipt even below threshold.
	forcedCompactBatch := callMCPJSON(t, cs, "studio_shots_batch_upsert", map[string]any{
		"episode_id": epID,
		"compact":    true,
		"shots": []map[string]any{
			{"seq": 2, "title": "R2V Shot Updated", "shot_mode": "r2v"},
		},
	})
	if forcedCompactBatch["compact"] != true || int(forcedCompactBatch["upserted_count"].(float64)) != 1 ||
		int(forcedCompactBatch["total_shots"].(float64)) != 3 {
		t.Fatalf("expected forced compact batch receipt, got %+v", forcedCompactBatch)
	}

	// 3. Pure append omitting both id and seq (> threshold=4) identifies newly appended shots accurately.
	appendBatch := callMCPJSON(t, cs, "studio_shots_batch_upsert", map[string]any{
		"episode_id": epID,
		"shots": []map[string]any{
			{"scene_code": "S02", "title": "Append 4", "shot_mode": "single"},
			{"scene_code": "S02", "title": "Append 5", "shot_mode": "r2v"},
			{"scene_code": "S02", "title": "Append 6", "shot_mode": "single"},
		},
	})
	if appendBatch["compact"] != true || int(appendBatch["total_shots"].(float64)) != 6 ||
		int(appendBatch["upserted_count"].(float64)) != 3 {
		t.Fatalf("expected compact receipt with 3 appended shots out of 6 total, got %+v", appendBatch)
	}
	appendedShots := appendBatch["shots"].([]any)
	if len(appendedShots) != 3 ||
		int(appendedShots[0].(map[string]any)["seq"].(float64)) != 4 ||
		int(appendedShots[2].(map[string]any)["seq"].(float64)) != 6 {
		t.Fatalf("expected appended seq 4..6 in compact receipt, got %+v", appendedShots)
	}
	seqRange := appendBatch["seq_range"].(map[string]any)
	if int(seqRange["min"].(float64)) != 4 || int(seqRange["max"].(float64)) != 6 {
		t.Fatalf("unexpected seq_range in pure-append receipt: %+v", seqRange)
	}

	// Updating a subset by seq above threshold returns only those upserted shots; compact=false returns full list.
	subsetBatch := callMCPJSON(t, cs, "studio_shots_batch_upsert", map[string]any{
		"episode_id": epID,
		"shots": []map[string]any{
			{"seq": 2, "title": "Updated 2"},
			{"seq": 5, "title": "Updated 5"},
		},
	})
	if subsetBatch["compact"] != true || int(subsetBatch["upserted_count"].(float64)) != 2 ||
		int(subsetBatch["total_shots"].(float64)) != 6 || len(subsetBatch["shots"].([]any)) != 2 {
		t.Fatalf("expected 2 matched shots in subset compact receipt, got %+v", subsetBatch)
	}
	fullOptOutBatch := callMCPJSON(t, cs, "studio_shots_batch_upsert", map[string]any{
		"episode_id": epID,
		"compact":    false,
		"shots": []map[string]any{
			{"seq": 1, "title": "Full View 1"},
		},
	})
	if _, hasCompact := fullOptOutBatch["compact"]; hasCompact || len(fullOptOutBatch["shots"].([]any)) != 6 {
		t.Fatalf("expected compact=false to return full 6-shot list, got %+v", fullOptOutBatch)
	}

	// Single shot upsert when > threshold returns compact receipt.
	singleUpsert := callMCPJSON(t, cs, "studio_shot_upsert", map[string]any{
		"episode_id": epID,
		"seq":        7,
		"scene_code": "S02",
		"title":      "Single 7",
		"shot_mode":  "single",
	})
	if singleUpsert["compact"] != true || int(singleUpsert["total_shots"].(float64)) != 7 {
		t.Fatalf("expected compact studio_shot_upsert receipt above threshold, got %+v", singleUpsert)
	}

	// 4. studio_inspect_shots on episode with 0 video shots returns cleanly.
	emptyInspect := callMCPJSON(t, cs, "studio_inspect_shots", map[string]any{
		"episode_id": epID,
	})
	if !strings.Contains(emptyInspect["summary"].(string), "No rendered video shots") {
		t.Fatalf("expected clean empty inspect message, got %+v", emptyInspect)
	}

	// 5. Attach video files to 5 shots (leaving 2 without video), call studio_inspect_shots without shot_ids
	// and max_frames=20 -> windows to StudioInspectMaxShotsPerCall=3 and clamps MaxFrames to 12/3=4.
	epDetail, err := stSvc.GetEpisode(ctx, epID)
	if err != nil {
		t.Fatal(err)
	}
	vidDir := filepath.Join(projectsDir, epDetail.Project.Slug, "episodes", epDetail.Episode.Code, "media", "videos")
	if err := os.MkdirAll(vidDir, 0o755); err != nil {
		t.Fatal(err)
	}
	var readyShotIDs []string
	for i := 0; i < 5; i++ {
		sh := epDetail.Shots[i]
		vp := filepath.Join(vidDir, fmt.Sprintf("shot_%02d.mp4", sh.Seq))
		if err := os.WriteFile(vp, []byte("mp4-window-test"), 0o644); err != nil {
			t.Fatal(err)
		}
		if _, err := stSvc.UpsertShot(ctx, contracts.StudioShotUpsertPayload{
			ID:        sh.ID,
			EpisodeID: epID,
			VideoPath: &vp,
		}); err != nil {
			t.Fatal(err)
		}
		readyShotIDs = append(readyShotIDs, sh.ID)
	}
	_ = projID

	inspectWindow1, err := cs.CallTool(ctx, &mcp.CallToolParams{
		Name: "studio_inspect_shots",
		Arguments: map[string]any{
			"episode_id": epID,
			"max_frames": 20,
		},
	})
	if err != nil || inspectWindow1.IsError {
		t.Fatalf("studio_inspect_shots window 1 failed: err=%v res=%+v", err, inspectWindow1)
	}
	if len(inspectWindow1.Content) != 4 {
		t.Fatalf("expected 1 TextContent + 3 ImageContent for window of 3 shots, got %d", len(inspectWindow1.Content))
	}
	var meta1 map[string]any
	if err := json.Unmarshal([]byte(inspectWindow1.Content[0].(*mcp.TextContent).Text), &meta1); err != nil {
		t.Fatalf("unmarshal inspect metadata: %v", err)
	}
	if meta1["truncated"] != true ||
		int(meta1["total_target_shots"].(float64)) != 5 ||
		int(meta1["frame_budget_per_shot"].(float64)) != 4 {
		t.Fatalf("unexpected inspect window 1 metadata: %+v", meta1)
	}
	remRaw := meta1["remaining_shot_ids"].([]any)
	if len(remRaw) != 2 || remRaw[0] != readyShotIDs[3] || remRaw[1] != readyShotIDs[4] {
		t.Fatalf("unexpected remaining_shot_ids: %+v (want %v)", remRaw, readyShotIDs[3:])
	}

	wf.mu.Lock()
	if len(wf.inspectCalls) != 3 {
		wf.mu.Unlock()
		t.Fatalf("expected 3 contact sheet node invocations in window 1, got %d", len(wf.inspectCalls))
	}
	for _, call := range wf.inspectCalls {
		if call.MaxFrames != 4 {
			wf.mu.Unlock()
			t.Fatalf("expected MaxFrames clamped to 4, got %d", call.MaxFrames)
		}
	}
	wf.inspectCalls = nil
	wf.mu.Unlock()

	// Follow-up call with remaining_shot_ids and omitted max_frames -> 2 shots, frame_budget_per_shot=6, truncated=false.
	inspectWindow2, err := cs.CallTool(ctx, &mcp.CallToolParams{
		Name: "studio_inspect_shots",
		Arguments: map[string]any{
			"episode_id": epID,
			"shot_ids":   []string{remRaw[0].(string), remRaw[1].(string)},
		},
	})
	if err != nil || inspectWindow2.IsError {
		t.Fatalf("studio_inspect_shots window 2 failed: err=%v res=%+v", err, inspectWindow2)
	}
	var meta2 map[string]any
	if err := json.Unmarshal([]byte(inspectWindow2.Content[0].(*mcp.TextContent).Text), &meta2); err != nil {
		t.Fatalf("unmarshal inspect window 2 metadata: %v", err)
	}
	if meta2["truncated"] != false ||
		int(meta2["total_target_shots"].(float64)) != 2 ||
		int(meta2["frame_budget_per_shot"].(float64)) != 6 {
		t.Fatalf("unexpected inspect window 2 metadata: %+v", meta2)
	}
	if _, hasRem := meta2["remaining_shot_ids"]; hasRem {
		t.Fatalf("expected no remaining_shot_ids on non-truncated window 2, got %+v", meta2["remaining_shot_ids"])
	}
	wf.mu.Lock()
	if len(wf.inspectCalls) != 2 {
		wf.mu.Unlock()
		t.Fatalf("expected 2 contact sheet node invocations in window 2, got %d", len(wf.inspectCalls))
	}
	for _, call := range wf.inspectCalls {
		if call.MaxFrames != 6 {
			wf.mu.Unlock()
			t.Fatalf("expected MaxFrames=6 in window 2, got %d", call.MaxFrames)
		}
	}
	wf.mu.Unlock()
}
