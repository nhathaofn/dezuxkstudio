package agent

import (
	"context"
	"encoding/json"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"app/internal/config"
	"app/internal/contracts"
	domainagent "app/internal/domain/agent"
	domainmedia "app/internal/domain/mediagen"
	domainstudio "app/internal/domain/studio"
	"app/internal/engine"
	"app/internal/paths"
	studiosvc "app/internal/service/studio"
	"app/internal/service/workflow"
	"app/internal/storage/sqlite"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type stubStudioMCPTextGen struct{}

func (s *stubStudioMCPTextGen) GenerateText(_ context.Context, req domainmedia.TextRequest) (domainmedia.TextResult, error) {
	switch req.JSONSchemaName {
	case "normalized_script":
		payload := json.RawMessage(`{"title":"Ep 1","genre":"drama","aspect_ratio":"16:9","logline":"L","scenes":[{"code":"S01","title":"Room","beats":[{"code":"B01","description":"Enter","duration_sec":5,"asset_tags":["@An"]}]}]}`)
		return domainmedia.TextResult{Text: string(payload), ParsedJSON: payload, Provider: "stub", Model: "text-1"}, nil
	default:
		return domainmedia.TextResult{Text: "{}", ParsedJSON: json.RawMessage(`{}`)}, nil
	}
}

func callMCPJSON(t *testing.T, cs *mcp.ClientSession, name string, args map[string]any) map[string]any {
	t.Helper()
	res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{
		Name:      name,
		Arguments: args,
	})
	if err != nil {
		t.Fatalf("CallTool(%s): %v", name, err)
	}
	if res.IsError {
		var msg string
		if len(res.Content) > 0 {
			if tc, ok := res.Content[0].(*mcp.TextContent); ok {
				msg = tc.Text
			}
		}
		t.Fatalf("CallTool(%s) returned error: %s", name, msg)
	}
	tc, ok := res.Content[0].(*mcp.TextContent)
	if !ok {
		t.Fatalf("CallTool(%s) expected TextContent, got %T", name, res.Content[0])
	}
	var out map[string]any
	if err := json.Unmarshal([]byte(tc.Text), &out); err != nil {
		t.Fatalf("unmarshal CallTool(%s): %v (%s)", name, err, tc.Text)
	}
	return out
}

func TestStudioMCPTools_CRUDAndApprovalGate(t *testing.T) {
	base := t.TempDir()
	ws := filepath.Join(base, "data", "workspace")
	projectsDir := filepath.Join(ws, "projects")
	mediaDir := filepath.Join(base, "data", "media")
	profilesDir := filepath.Join(base, "data", "agent-profiles")
	outsideDir := t.TempDir()
	for _, d := range []string{ws, projectsDir, mediaDir, profilesDir} {
		_ = os.MkdirAll(d, 0o755)
	}

	db, err := sqlite.Open(context.Background(), sqlite.Options{
		Path:          filepath.Join(base, "data", "studio.db"),
		BackupDir:     filepath.Join(base, "data", "backups"),
		BackupsToKeep: 1,
		BusyTimeout:   time.Second,
		Logger:        slog.New(slog.DiscardHandler),
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })

	wf, err := workflow.New(workflow.Options{
		Paths:   paths.Paths{Data: filepath.Join(base, "data")},
		Logger:  slog.New(slog.DiscardHandler),
		TextGen: &stubStudioMCPTextGen{},
	})
	if err != nil {
		t.Fatal(err)
	}

	stSvc := studiosvc.New(studiosvc.Options{
		Repo:         sqlite.NewStudioRepository(db),
		Workflow:     wf,
		StudioConfig: config.Default(config.ModeDesktop).Studio,
		ProjectsDir:  projectsDir,
		Logger:       slog.New(slog.DiscardHandler),
	})

	agentRepo := sqlite.NewAgentRepository(db)
	ctx := context.Background()
	if err := agentRepo.SaveConversation(ctx, domainagent.Conversation{
		ID:         "test-conv-1",
		ProviderID: domainagent.ProviderCodex,
		Title:      "Studio Test",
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
	svc.policy.protected = []string{profilesDir, filepath.Join(base, "data", "logs")}
	svc.mu.Lock()
	svc.conversationID = "test-conv-1"
	svc.mu.Unlock()

	serverT, clientT := mcp.NewInMemoryTransports()
	if _, err := svc.buildMCPServer().Connect(ctx, serverT, nil); err != nil {
		t.Fatal(err)
	}
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "test"}, nil).Connect(ctx, clientT, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = cs.Close() }()

	// 1. Create a gated project (auto_approve_batches=false) via MCP
	created := callMCPJSON(t, cs, "studio_project_create", map[string]any{
		"title":                "Cyber Rain",
		"genre":                "drama",
		"production_mode":      "storyboard_i2v",
		"auto_approve_batches": false,
	})
	projObj := created["project"].(map[string]any)
	projID := projObj["id"].(string)
	epObj := created["active_episode"].(map[string]any)["episode"].(map[string]any)
	epID := epObj["id"].(string)

	// 2. Save script + upsert asset + upsert shot via MCP
	callMCPJSON(t, cs, "studio_save_script", map[string]any{
		"episode_id": epID,
		"raw_script": "An bước vào hẻm nhỏ dưới mưa.",
	})
	callMCPJSON(t, cs, "studio_asset_upsert", map[string]any{
		"project_id":  projID,
		"kind":        "character",
		"name":        "An",
		"code_tag":    "@An",
		"description": "Detective",
		"prompt":      "3-view turnaround sheet of An",
	})
	callMCPJSON(t, cs, "studio_shot_upsert", map[string]any{
		"episode_id":   epID,
		"scene_code":   "S01",
		"title":        "Alley Entrance",
		"image_prompt": "Wide shot of @An entering neon alley",
		"video_prompt": "Slow tracking shot",
	})

	// Verify Disk <-> SQLite sync after external disk edit
	biblePath := filepath.Join(projObj["root_dir"].(string), "assets", "asset_bible.json")
	rawBible, _ := os.ReadFile(biblePath)
	var biblePkg domainstudio.AssetBiblePackage
	_ = json.Unmarshal(rawBible, &biblePkg)
	biblePkg.Assets = append(biblePkg.Assets, domainstudio.AssetEntry{
		Kind: domainstudio.AssetProp, Name: "Key", CodeTag: "@Key", Prompt: "Silver antique key",
	})
	newBible, _ := json.MarshalIndent(biblePkg, "", "  ")
	if err := os.WriteFile(biblePath, newBible, 0o644); err != nil {
		t.Fatal(err)
	}
	synced := callMCPJSON(t, cs, "studio_sync_workspace", map[string]any{"project_id": projID})
	if len(synced["assets"].([]any)) != 2 {
		t.Fatalf("expected 2 synced assets, got %v", synced["assets"])
	}

	// 3. Under the 2-checkpoint default model, non-paid analysis (script_normalize) runs smoothly
	// without an approval popup, while paid generation stages (generate_assets / generate_tts) require approval.
	stageRes := callMCPJSON(t, cs, "studio_episode_run_stage", map[string]any{
		"episode_id": epID,
		"stage":      "script_normalize",
	})
	if stageRes["status"] == "needs_approval" {
		t.Fatalf("expected non-paid script_normalize to run without popup, got %+v", stageRes)
	}
	gotEp := callMCPJSON(t, cs, "studio_episode_get", map[string]any{"episode_id": epID})
	if gotEp["normalized_script"] == nil {
		t.Fatal("expected normalized_script populated after script_normalize")
	}

	// Paid stage (Checkpoint 2: generate_tts) MUST require approval when auto_approve_batches=false.
	gatedRes := callMCPJSON(t, cs, "studio_episode_run_stage", map[string]any{
		"episode_id": epID,
		"stage":      "generate_tts",
	})
	if gatedRes["status"] != "needs_approval" {
		t.Fatalf("expected needs_approval for paid stage when auto_approve_batches=false, got %+v", gatedRes)
	}
	appID, _ := gatedRes["approval_id"].(string)
	if appID == "" {
		t.Fatal("expected non-empty approval_id")
	}
	if err := svc.ResolveApproval(ctx, appID, true); err != nil {
		t.Fatalf("ResolveApproval: %v", err)
	}

	// 4. Reject untrusted outside narration_audio_path
	outsideAudio := filepath.Join(outsideDir, "secret.wav")
	_ = os.WriteFile(outsideAudio, []byte("wav"), 0o644)
	errCall, err := cs.CallTool(ctx, &mcp.CallToolParams{
		Name: "studio_episode_run_stage",
		Arguments: map[string]any{
			"episode_id":           epID,
			"stage":                "concat_video",
			"narration_audio_path": outsideAudio,
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if !errCall.IsError {
		t.Fatal("expected IsError when narration_audio_path is outside trusted directories")
	}

	ep2 := callMCPJSON(t, cs, "studio_episode_create", map[string]any{
		"project_id": projID,
		"code":       "ep02",
		"title":      "Episode 2",
	})
	if ep2["episode"].(map[string]any)["code"] != "ep02" {
		t.Fatalf("expected studio_episode_create ep02, got %+v", ep2)
	}

	badAssetRes, err := cs.CallTool(ctx, &mcp.CallToolParams{
		Name: "studio_asset_upsert",
		Arguments: map[string]any{
			"project_id":   projID,
			"kind":         "character",
			"name":         "Evil",
			"primary_path": outsideAudio,
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if !badAssetRes.IsError {
		t.Fatal("expected IsError when studio_asset_upsert primary_path is outside trusted directories")
	}

	badShotRes, err := cs.CallTool(ctx, &mcp.CallToolParams{
		Name: "studio_shot_upsert",
		Arguments: map[string]any{
			"episode_id": epID,
			"title":      "Evil Shot",
			"video_path": filepath.Join(projObj["root_dir"].(string), "payload.exe"),
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if !badShotRes.IsError {
		t.Fatal("expected IsError when studio_shot_upsert video_path has forbidden extension")
	}

	// 5. Creating a project with AutoApproveBatches=true requires initial approval, after which
	// trusted workspace batches execute directly without per-batch needs_approval.
	trustedQueued := callMCPJSON(t, cs, "studio_project_create", map[string]any{
		"title":                "Auto Trusted Film",
		"auto_approve_batches": true,
	})
	if trustedQueued["status"] != "needs_approval" {
		t.Fatalf("expected studio_project_create with auto_approve_batches=true to require approval, got %+v", trustedQueued)
	}
	if err := svc.ResolveApproval(ctx, trustedQueued["approval_id"].(string), true); err != nil {
		t.Fatalf("ResolveApproval(studio_project_create): %v", err)
	}
	trustedProj := callMCPJSON(t, cs, "studio_project_get", map[string]any{"id": "auto-trusted-film"})
	trustedEpID := trustedProj["active_episode"].(map[string]any)["episode"].(map[string]any)["id"].(string)
	callMCPJSON(t, cs, "studio_save_script", map[string]any{
		"episode_id": trustedEpID,
		"raw_script": "Short auto script.",
	})
	autoRun := callMCPJSON(t, cs, "studio_episode_run_stage", map[string]any{
		"episode_id": trustedEpID,
		"stage":      "script_normalize",
	})
	if autoRun["status"] == "needs_approval" {
		t.Fatalf("expected direct execution when auto_approve_batches=true inside trusted workspace, got %+v", autoRun)
	}
	if summary, _ := autoRun["summary"].(string); !strings.Contains(summary, "Normalized") {
		t.Fatalf("expected run summary, got %+v", autoRun)
	}

	// 6. Fail-closed check: AutoApproveBatches=true with UNTRUSTED RootDir must STILL queue approval!
	untrustedSvc := &stubUntrustedStudioManager{untrustedRoot: outsideDir}
	svcUntrusted, err := New(Options{
		Repo:         newFakeRepo(),
		DataDir:      filepath.Join(base, "data2"),
		WorkspaceDir: ws,
		MediaDir:     mediaDir,
		ProfilesDir:  profilesDir,
		Logger:       slog.New(slog.DiscardHandler),
		Studio:       untrustedSvc,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = svcUntrusted.Close() }()
	sT2, cT2 := mcp.NewInMemoryTransports()
	if _, err := svcUntrusted.buildMCPServer().Connect(ctx, sT2, nil); err != nil {
		t.Fatal(err)
	}
	cs2, err := mcp.NewClient(&mcp.Implementation{Name: "test2"}, nil).Connect(ctx, cT2, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = cs2.Close() }()
	untrustedRes := callMCPJSON(t, cs2, "studio_episode_run_stage", map[string]any{
		"episode_id": "ep-untrusted",
		"stage":      "script_normalize",
	})
	if untrustedRes["status"] != "needs_approval" {
		t.Fatalf("expected fail-closed needs_approval when RootDir is untrusted, got %+v", untrustedRes)
	}

	// 7. Verify built-in studio customizations are embedded and valid
	custSnap, snapErr := svc.customizations.Snapshot(svc.toolNames())
	if snapErr != nil {
		t.Fatalf("customizations.Snapshot: %v", snapErr)
	}
	foundSkill := false
	foundSub := false
	for _, sk := range custSnap.Skills {
		if sk.Name == "film-director" && sk.Enabled {
			foundSkill = true
		}
	}
	for _, sub := range custSnap.Subagents {
		if sub.Name == "script-analyst" && sub.Enabled && len(sub.Tools) > 0 {
			foundSub = true
		}
	}
	if !foundSkill || !foundSub {
		t.Fatalf("expected film-director skill and valid script-analyst subagent synced (skill=%v, subagent=%v)", foundSkill, foundSub)
	}
}

type stubUntrustedStudioManager struct {
	untrustedRoot string
}

func (s *stubUntrustedStudioManager) ListProjects(context.Context) (contracts.StudioProjectListResult, error) {
	return contracts.StudioProjectListResult{}, nil
}
func (s *stubUntrustedStudioManager) CreateProject(context.Context, contracts.StudioProjectCreatePayload) (contracts.StudioProjectDetailResult, error) {
	return contracts.StudioProjectDetailResult{}, nil
}
func (s *stubUntrustedStudioManager) GetProject(context.Context, string) (contracts.StudioProjectDetailResult, error) {
	return contracts.StudioProjectDetailResult{}, nil
}
func (s *stubUntrustedStudioManager) CreateEpisode(context.Context, contracts.StudioEpisodeCreatePayload) (contracts.StudioEpisodeDetailResult, error) {
	return contracts.StudioEpisodeDetailResult{}, nil
}
func (s *stubUntrustedStudioManager) GetEpisode(_ context.Context, id string) (contracts.StudioEpisodeDetailResult, error) {
	return contracts.StudioEpisodeDetailResult{
		Project: contracts.StudioProject{
			ID:                 "proj-untrusted",
			Title:              "Untrusted",
			RootDir:            s.untrustedRoot,
			AutoApproveBatches: true,
		},
		Episode: contracts.StudioEpisode{
			ID:        id,
			ProjectID: "proj-untrusted",
			Code:      "ep01",
		},
	}, nil
}
func (s *stubUntrustedStudioManager) SaveScript(context.Context, contracts.StudioEpisodeSaveScriptPayload) (contracts.StudioEpisodeDetailResult, error) {
	return contracts.StudioEpisodeDetailResult{}, nil
}
func (s *stubUntrustedStudioManager) UpsertAsset(context.Context, contracts.StudioAssetUpsertPayload) (contracts.StudioAssetUpsertResult, error) {
	return contracts.StudioAssetUpsertResult{}, nil
}
func (s *stubUntrustedStudioManager) UpsertShot(context.Context, contracts.StudioShotUpsertPayload) (contracts.StudioShotUpsertResult, error) {
	return contracts.StudioShotUpsertResult{}, nil
}
func (s *stubUntrustedStudioManager) SyncWorkspace(context.Context, string) (*contracts.StudioProjectDetailResult, error) {
	return nil, nil
}
func (s *stubUntrustedStudioManager) RunStage(context.Context, contracts.StudioEpisodeRunStagePayload) (contracts.StudioRunStageResult, error) {
	return contracts.StudioRunStageResult{Summary: "should not run"}, nil
}

// Keep unused domainagent import satisfied if needed in extended assertions.
var _ = domainagent.ApprovalRequest{}

type postRestartStudioWorkflowStub struct {
	qcCalls int
}

func (w *postRestartStudioWorkflowStub) Specs(context.Context) []engine.Spec {
	return nil
}

func (w *postRestartStudioWorkflowStub) RunGraph(context.Context, engine.Graph) (engine.GraphResult, error) {
	return engine.GraphResult{}, nil
}

func (w *postRestartStudioWorkflowStub) RunNode(_ context.Context, nodeType string, _ json.RawMessage) (any, error) {
	if nodeType == contracts.NodeTypeQCReview {
		w.qcCalls++
		return contracts.QCReviewOutput{
			Verdict:       "pass",
			OverallScore:  9.2,
			VisionSummary: "Clean frame",
			Issues:        []contracts.QCReviewIssue{},
			SampleFrames:  []string{},
		}, nil
	}
	return nil, nil
}

func TestStudioSecurityGatesPostRestartApprovalsAndSubagentManifests(t *testing.T) {
	ctx := context.Background()
	base := t.TempDir()
	dataDir := filepath.Join(base, "data")
	ws := filepath.Join(dataDir, "workspace")
	projectsDir := filepath.Join(ws, "projects")
	mediaDir := filepath.Join(dataDir, "media")
	profilesDir := filepath.Join(dataDir, "agent-profiles")
	outsideDir := t.TempDir()
	for _, d := range []string{ws, projectsDir, mediaDir, profilesDir} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}

	db, err := sqlite.Open(ctx, sqlite.Options{
		Path:          filepath.Join(dataDir, "studio_gates.db"),
		BackupDir:     filepath.Join(dataDir, "backups"),
		BackupsToKeep: 1,
		BusyTimeout:   time.Second,
		Logger:        slog.New(slog.DiscardHandler),
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })

	wfStub := &postRestartStudioWorkflowStub{}
	studioRepo := sqlite.NewStudioRepository(db)
	stSvc := studiosvc.New(studiosvc.Options{
		Repo:         studioRepo,
		Workflow:     wfStub,
		StudioConfig: config.Default(config.ModeDesktop).Studio,
		ProjectsDir:  projectsDir,
		Logger:       slog.New(slog.DiscardHandler),
	})

	agentRepo := sqlite.NewAgentRepository(db)
	convID := "conv-post-restart"
	if err := agentRepo.SaveConversation(ctx, domainagent.Conversation{
		ID:         convID,
		ProviderID: domainagent.ProviderCodex,
		Title:      "Post-Restart Security Gates",
		CreatedAt:  time.Now().UnixMilli(),
		UpdatedAt:  time.Now().UnixMilli(),
	}); err != nil {
		t.Fatal(err)
	}

	newAgentSvc := func() *Service {
		s, err := New(Options{
			Repo:         agentRepo,
			DataDir:      dataDir,
			WorkspaceDir: ws,
			ProjectsDir:  projectsDir,
			MediaDir:     mediaDir,
			ProfilesDir:  profilesDir,
			Logger:       slog.New(slog.DiscardHandler),
			Workflow:     wfStub,
			Studio:       stSvc,
		})
		if err != nil {
			t.Fatal(err)
		}
		s.policy.protected = []string{profilesDir, filepath.Join(dataDir, "logs")}
		s.mu.Lock()
		s.conversationID = convID
		s.mu.Unlock()
		return s
	}

	svc1 := newAgentSvc()
	t.Cleanup(func() { _ = svc1.Close() })

	// 1. Validate built-in subagent manifests: both enabled, zero non-existent tools
	availTools := make(map[string]bool)
	for _, tl := range svc1.availableSubagentTools() {
		availTools[tl] = true
	}
	for _, subName := range []string{"visual-reviewer", "script-analyst"} {
		spec, _, rerr := svc1.customizations.ResolveSubagent(subName)
		if rerr != nil {
			t.Fatalf("ResolveSubagent(%s): %v", subName, rerr)
		}
		if !spec.Enabled {
			t.Fatalf("expected built-in subagent %q to be enabled by default", subName)
		}
		if len(spec.Tools) == 0 {
			t.Fatalf("expected built-in subagent %q to declare tools", subName)
		}
		for _, toolName := range spec.Tools {
			if !availTools[toolName] {
				t.Fatalf("subagent %q declares unavailable/unknown MCP tool %q", subName, toolName)
			}
		}
	}

	sT, cT := mcp.NewInMemoryTransports()
	if _, err := svc1.buildMCPServer().Connect(ctx, sT, nil); err != nil {
		t.Fatal(err)
	}
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "gates-test"}, nil).Connect(ctx, cT, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = cs.Close() }()

	created := callMCPJSON(t, cs, "studio_project_create", map[string]any{
		"title":                "Gated Film",
		"auto_approve_batches": false,
	})
	projID := created["project"].(map[string]any)["id"].(string)
	epID := created["active_episode"].(map[string]any)["episode"].(map[string]any)["id"].(string)
	projRoot := created["project"].(map[string]any)["root_dir"].(string)

	validImg := filepath.Join(projRoot, "assets", "frame.png")
	validVid := filepath.Join(projRoot, "episodes", "ep01", "media", "videos", "shot1.mp4")
	outsideImg := filepath.Join(outsideDir, "outside.png")
	dotenvInWs := filepath.Join(ws, ".env")
	_ = os.MkdirAll(filepath.Dir(validImg), 0o755)
	_ = os.MkdirAll(filepath.Dir(validVid), 0o755)
	writeTinyTestPNG(validImg, 8, 8)
	writeTinyTestPNG(outsideImg, 8, 8)
	_ = os.WriteFile(validVid, []byte("MP4BYTES"), 0o600)
	_ = os.WriteFile(dotenvInWs, []byte("API_KEY=secret"), 0o600)

	assetRes := callMCPJSON(t, cs, "studio_asset_upsert", map[string]any{
		"project_id": projID,
		"kind":       "prop",
		"name":       "Relic",
		"code_tag":   "@Relic",
	})
	assetID := assetRes["asset"].(map[string]any)["id"].(string)

	shotRes := callMCPJSON(t, cs, "studio_shot_upsert", map[string]any{
		"episode_id":    epID,
		"title":         "Shot 1",
		"keyframe_path": validImg,
		"video_path":    validVid,
	})
	shotID := shotRes["shot"].(map[string]any)["id"].(string)

	// Seed a failed queue job to test studio_queue_control(retry) approval gate + post-restart execution
	failedJob, err := studioRepo.CreateJob(ctx, domainstudio.Job{
		ProjectID:      projID,
		EpisodeID:      epID,
		ShotID:         shotID,
		JobKind:        domainstudio.JobImage,
		IdempotencyKey: "idem-retry-1",
		Status:         domainstudio.JobFailed,
	})
	if err != nil {
		t.Fatal(err)
	}

	// 2. studio_qc_review blocks outside paths AND .env inside workspace on both media_path & reference_paths
	for _, badArgs := range []map[string]any{
		{"project_id": projID, "target_id": shotID, "media_path": outsideImg, "skip_vision": true},
		{"project_id": projID, "target_id": shotID, "media_path": dotenvInWs, "skip_vision": true},
		{"project_id": projID, "target_id": shotID, "media_path": validImg, "reference_paths": []string{outsideImg}, "skip_vision": true},
		{"project_id": projID, "target_id": shotID, "media_path": validImg, "reference_paths": []string{dotenvInWs}, "skip_vision": true},
	} {
		res, cerr := cs.CallTool(ctx, &mcp.CallToolParams{Name: "studio_qc_review", Arguments: badArgs})
		if cerr != nil {
			t.Fatal(cerr)
		}
		if !res.IsError {
			t.Fatalf("expected studio_qc_review to block disallowed path in %+v", badArgs)
		}
	}

	// studio_qc_review with skip_vision=true runs without approval even on gated project
	qcTech := callMCPJSON(t, cs, "studio_qc_review", map[string]any{
		"project_id":  projID,
		"episode_id":  epID,
		"target_kind": "keyframe",
		"target_id":   shotID,
		"media_path":  validImg,
		"skip_vision": true,
	})
	if qcTech["verdict"] != "pass" {
		t.Fatalf("expected skip_vision=true studio_qc_review to run directly, got %+v", qcTech)
	}

	// 3. Queue approvals for every gated Studio tool on svc1, then close svc1 and execute all of them
	// via post-restart ResolveApproval (memItem.exec == nil) on a brand-new svc2!
	queuedIDs := make([]string, 0, 9)
	queueGate := func(tool string, args map[string]any) {
		t.Helper()
		out := callMCPJSON(t, cs, tool, args)
		if out["status"] != "needs_approval" {
			t.Fatalf("expected %s to return needs_approval, got %+v", tool, out)
		}
		id, _ := out["approval_id"].(string)
		if id == "" {
			t.Fatalf("expected approval_id for %s", tool)
		}
		queuedIDs = append(queuedIDs, id)
	}

	// Privilege escalation attempt: enabling auto_approve_batches MUST gate!
	queueGate("studio_project_update", map[string]any{
		"id":                   projID,
		"title":                "Gated Film Approved",
		"auto_approve_batches": true,
	})
	// Confirm project is STILL auto_approve_batches=false before approval!
	beforeApproval, err := stSvc.GetProject(ctx, projID)
	if err != nil {
		t.Fatal(err)
	}
	if beforeApproval.Project.AutoApproveBatches {
		t.Fatal("privilege escalation: auto_approve_batches flipped to true before user approval!")
	}

	queueGate("studio_asset_upsert", map[string]any{
		"id":         assetID,
		"project_id": projID,
		"delete":     true,
	})
	queueGate("studio_pricing_upsert", map[string]any{
		"provider_id":    "openai",
		"model_id":       "gpt-image-1",
		"capability":     "image",
		"unit":           "image",
		"unit_price_usd": 0.04,
	})
	queueGate("studio_queue_control", map[string]any{
		"action": "retry",
		"job_id": failedJob.ID,
	})
	queueGate("studio_qc_review", map[string]any{
		"project_id":  projID,
		"episode_id":  epID,
		"target_kind": "keyframe",
		"target_id":   shotID,
		"media_path":  validImg,
		"skip_vision": false,
	})
	queueGate("studio_shot_upsert", map[string]any{
		"id":         shotID,
		"episode_id": epID,
		"delete":     true,
	})
	queueGate("studio_project_delete", map[string]any{
		"id":           projID,
		"delete_files": true,
	})

	// Simulate app restart: close svc1 and instantiate a fresh svc2 with empty in-memory approvalStore!
	_ = cs.Close()
	_ = svc1.Close()

	svc2 := newAgentSvc()
	defer func() { _ = svc2.Close() }()

	// Resolve every persisted approval in order via post-restart switch (memItem.exec == nil)
	for i, appID := range queuedIDs {
		if err := svc2.ResolveApproval(ctx, appID, true); err != nil {
			t.Fatalf("post-restart ResolveApproval[%d] (%s): %v", i, appID, err)
		}
	}

	// Project should be deleted cleanly at the end of the sequence, and folder removed
	if _, err := stSvc.GetProject(ctx, projID); err == nil {
		t.Fatal("expected project to be deleted by post-restart studio_project_delete approval")
	}
	if _, statErr := os.Stat(projRoot); !os.IsNotExist(statErr) {
		t.Fatalf("expected deleted project directory %s to be removed, statErr=%v", projRoot, statErr)
	}

	// Standalone/headless MCP invocation with empty conversationID must auto-create a backing
	// conversation row instead of failing SQLite agent_approvals FK constraint (787).
	svcNoConv := newAgentSvc()
	defer func() { _ = svcNoConv.Close() }()
	svcNoConv.mu.Lock()
	svcNoConv.conversationID = ""
	svcNoConv.mu.Unlock()
	sT2, cT2 := mcp.NewInMemoryTransports()
	if _, err := svcNoConv.buildMCPServer().Connect(ctx, sT2, nil); err != nil {
		t.Fatal(err)
	}
	cs2, err := mcp.NewClient(&mcp.Implementation{Name: "headless-test"}, nil).Connect(ctx, cT2, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = cs2.Close() }()
	createdHeadless := callMCPJSON(t, cs2, "studio_project_create", map[string]any{
		"title": "Headless Approval Film",
	})
	headlessProjID := createdHeadless["project"].(map[string]any)["id"].(string)
	headlessOut := callMCPJSON(t, cs2, "studio_project_delete", map[string]any{
		"id":           headlessProjID,
		"delete_files": true,
	})
	if headlessOut["status"] != "needs_approval" {
		t.Fatalf("expected standalone MCP call to return needs_approval without FK error, got %+v", headlessOut)
	}
	appID, _ := headlessOut["approval_id"].(string)
	if appID == "" {
		t.Fatalf("expected non-empty approval_id from standalone MCP call, got %+v", headlessOut)
	}
	if err := svcNoConv.ResolveApproval(ctx, appID, true); err != nil {
		t.Fatalf("ResolveApproval on headless MCP approval failed: %v", err)
	}
}

func TestStudioMCPCompactProjectionsAndMergeScenes(t *testing.T) {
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
		Path:          filepath.Join(base, "data", "studio_compact.db"),
		BackupDir:     filepath.Join(base, "data", "backups"),
		BackupsToKeep: 1,
		BusyTimeout:   time.Second,
		Logger:        slog.New(slog.DiscardHandler),
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })

	wf, err := workflow.New(workflow.Options{
		Paths:   paths.Paths{Data: filepath.Join(base, "data")},
		Logger:  slog.New(slog.DiscardHandler),
		TextGen: &stubStudioMCPTextGen{},
	})
	if err != nil {
		t.Fatal(err)
	}

	stSvc := studiosvc.New(studiosvc.Options{
		Repo:         sqlite.NewStudioRepository(db),
		Workflow:     wf,
		StudioConfig: config.Default(config.ModeDesktop).Studio,
		ProjectsDir:  projectsDir,
		Logger:       slog.New(slog.DiscardHandler),
	})

	agentRepo := sqlite.NewAgentRepository(db)
	if err := agentRepo.SaveConversation(ctx, domainagent.Conversation{
		ID:         "conv-compact",
		ProviderID: domainagent.ProviderCodex,
		Title:      "Compact Projection Test",
		CreatedAt:  time.Now().UnixMilli(),
		UpdatedAt:  time.Now().UnixMilli(),
	}); err != nil {
		t.Fatal(err)
	}

	limits := DefaultLimits()
	limits.StudioCompactShotThreshold = 4
	limits.StudioDefaultShotPageSize = 3
	limits.StudioCompactTextPreviewChars = 20
	limits.StudioLongScriptChunkChars = 80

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
	svc.conversationID = "conv-compact"
	svc.mu.Unlock()

	sT, cT := mcp.NewInMemoryTransports()
	if _, err := svc.buildMCPServer().Connect(ctx, sT, nil); err != nil {
		t.Fatal(err)
	}
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "compact-test"}, nil).Connect(ctx, cT, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cs.Close() })

	created := callMCPJSON(t, cs, "studio_project_create", map[string]any{
		"title":           "Compact Film",
		"genre":           "drama",
		"production_mode": "storyboard_i2v",
	})
	projID := created["project"].(map[string]any)["id"].(string)
	epID := created["active_episode"].(map[string]any)["episode"].(map[string]any)["id"].(string)
	epScriptJSONPath := created["active_episode"].(map[string]any)["episode"].(map[string]any)["script_json_path"].(string)

	// 1. studio_save_script with merge_scenes: true merges sequential blocks into normalized_script.json.
	shortRaw := "Cảnh 1 ngắn gọn."
	callMCPJSON(t, cs, "studio_save_script", map[string]any{
		"episode_id":   epID,
		"raw_script":   shortRaw,
		"merge_scenes": true,
		"normalized_script": map[string]any{
			"title":        "Ep 1 Merged",
			"genre":        "drama",
			"aspect_ratio": "16:9",
			"logline":      "Two blocks merge",
			"language":     "vi",
			"characters":   []string{"An"},
			"scenes": []map[string]any{
				{
					"code":        "S01",
					"title":       "Alley",
					"location":    "Hẻm nhỏ",
					"time_of_day": "night",
					"beats": []map[string]any{
						{
							"code":         "B01",
							"description":  "An enters",
							"duration_sec": 4,
							"asset_tags":   []string{"@An"},
							"dialogues":    []map[string]any{},
							"narrations":   []map[string]any{},
						},
					},
				},
			},
		},
	})
	block2Save := callMCPJSON(t, cs, "studio_save_script", map[string]any{
		"episode_id":   epID,
		"merge_scenes": true,
		"normalized_script": map[string]any{
			"title":        "",
			"genre":        "",
			"aspect_ratio": "",
			"logline":      "",
			"characters":   []string{"an", "Minh"},
			"scenes": []map[string]any{
				{
					"code":        "S02",
					"title":       "Cafe",
					"location":    "Old Cafe",
					"time_of_day": "night",
					"beats": []map[string]any{
						{
							"code":         "B02",
							"description":  "Minh waits",
							"duration_sec": 5,
							"asset_tags":   []string{"@Minh"},
							"dialogues":    []map[string]any{},
							"narrations":   []map[string]any{},
						},
						{
							"code":         "B03",
							"description":  "An sits",
							"duration_sec": 3,
							"asset_tags":   []string{"@An"},
							"dialogues":    []map[string]any{},
							"narrations":   []map[string]any{},
						},
					},
				},
			},
		},
	})
	// Short script + 0 shots stays uncompacted.
	if _, hasCompact := block2Save["compact"]; hasCompact {
		t.Fatalf("expected uncompacted save_script result below thresholds, got %+v", block2Save)
	}
	nsMap := block2Save["normalized_script"].(map[string]any)
	if len(nsMap["scenes"].([]any)) != 2 || len(nsMap["characters"].([]any)) != 2 {
		t.Fatalf("expected 2 merged scenes and 2 deduped characters, got %+v", nsMap)
	}
	diskNormBytes, err := os.ReadFile(epScriptJSONPath)
	if err != nil {
		t.Fatalf("read normalized_script.json: %v", err)
	}
	var diskNorm contracts.StudioNormalizedScript
	if err := json.Unmarshal(diskNormBytes, &diskNorm); err != nil {
		t.Fatalf("unmarshal normalized_script.json: %v", err)
	}
	if len(diskNorm.Scenes) != 2 || diskNorm.Scenes[0].Code != "S01" || diskNorm.Scenes[1].Code != "S02" {
		t.Fatalf("unexpected merged scenes on disk: %+v", diskNorm.Scenes)
	}

	// 2. Short episode (<= StudioCompactShotThreshold and <= StudioLongScriptChunkChars) stays full by default.
	callMCPJSON(t, cs, "studio_asset_upsert", map[string]any{
		"project_id": projID,
		"kind":       "character",
		"name":       "An",
		"code_tag":   "@An",
	})
	epFull := callMCPJSON(t, cs, "studio_episode_get", map[string]any{"episode_id": epID})
	if _, hasCompact := epFull["compact"]; hasCompact {
		t.Fatalf("expected full studio_episode_get below threshold, got %+v", epFull)
	}
	projFull := callMCPJSON(t, cs, "studio_project_get", map[string]any{"id": projID})
	if _, hasCompact := projFull["compact"]; hasCompact {
		t.Fatalf("expected full studio_project_get below threshold, got %+v", projFull)
	}

	// 3. Long raw_script (> StudioLongScriptChunkChars=80) triggers auto-compact with rune-safe preview truncation.
	longRaw := strings.Repeat("Mưa rơi trắng trời qua con hẻm nhỏ. ", 6) // > 80 runes with multi-byte Vietnamese
	longRawRunes := utf8.RuneCountInString(longRaw)
	if longRawRunes <= limits.StudioLongScriptChunkChars {
		t.Fatalf("test setup error: expected longRawRunes > %d, got %d", limits.StudioLongScriptChunkChars, longRawRunes)
	}
	saveLongRes := callMCPJSON(t, cs, "studio_save_script", map[string]any{
		"episode_id": epID,
		"raw_script": longRaw,
	})
	if saveLongRes["compact"] != true || saveLongRes["raw_script_truncated"] != true {
		t.Fatalf("expected auto-compacted save_script on long raw_script, got %+v", saveLongRes)
	}
	if gotPreview := utf8.RuneCountInString(saveLongRes["raw_script"].(string)); gotPreview != limits.StudioCompactTextPreviewChars {
		t.Fatalf("expected preview truncated to %d runes, got %d", limits.StudioCompactTextPreviewChars, gotPreview)
	}

	// Verify normalized_script_summary vs include_raw_script / include_normalized_script & compact=false.
	epCompactScript := callMCPJSON(t, cs, "studio_episode_get", map[string]any{"episode_id": epID})
	if epCompactScript["compact"] != true || epCompactScript["normalized_script"] != nil {
		t.Fatalf("expected compact episode with omitted full normalized_script, got %+v", epCompactScript)
	}
	summaryObj := epCompactScript["normalized_script_summary"].(map[string]any)
	summaryScenes := summaryObj["scenes"].([]any)
	if len(summaryScenes) != 2 {
		t.Fatalf("expected 2 scenes in normalized_script_summary, got %+v", summaryObj)
	}
	s02 := summaryScenes[1].(map[string]any)
	if s02["code"] != "S02" || s02["beat_count"].(float64) != 2 || s02["duration_sec"].(float64) != 8 {
		t.Fatalf("unexpected S02 summary: %+v", s02)
	}

	epFullIncludes := callMCPJSON(t, cs, "studio_episode_get", map[string]any{
		"episode_id":                epID,
		"compact":                   true,
		"include_raw_script":        true,
		"include_normalized_script": true,
	})
	if epFullIncludes["compact"] != true || epFullIncludes["raw_script_truncated"] != false || epFullIncludes["raw_script"] != longRaw || epFullIncludes["normalized_script"] == nil {
		t.Fatalf("expected full raw_script and normalized_script inside compact view when requested, got %+v", epFullIncludes)
	}

	epForcedFull := callMCPJSON(t, cs, "studio_episode_get", map[string]any{
		"episode_id": epID,
		"compact":    false,
	})
	if _, hasCompact := epForcedFull["compact"]; hasCompact || epForcedFull["raw_script"] != longRaw {
		t.Fatalf("expected compact=false to return full uncompacted episode, got %+v", epForcedFull)
	}

	// Restore short raw_script so we also test shot-threshold-only compaction independently.
	callMCPJSON(t, cs, "studio_save_script", map[string]any{
		"episode_id": epID,
		"raw_script": shortRaw,
	})

	// 4. Upsert shots up to threshold (<=4 stays full) then > threshold (compact receipt + auto-paged get).
	projRoot := created["project"].(map[string]any)["root_dir"].(string)
	kfFile := filepath.Join(projRoot, "assets", "kf1.png")
	vidFile := filepath.Join(projRoot, "episodes", "ep01", "media", "videos", "v1.mp4")
	audFile := filepath.Join(projRoot, "episodes", "ep01", "media", "audio", "a1.wav")
	for _, f := range []string{kfFile, vidFile, audFile} {
		_ = os.MkdirAll(filepath.Dir(f), 0o755)
	}
	writeTinyTestPNG(kfFile, 8, 8)
	_ = os.WriteFile(vidFile, []byte("mp4"), 0o644)
	_ = os.WriteFile(audFile, []byte("wav"), 0o644)
	for seq := 1; seq <= 4; seq++ {
		args := map[string]any{
			"episode_id": epID,
			"seq":        seq,
			"scene_code": "S01",
			"title":      "Shot",
		}
		if seq == 1 {
			args["keyframe_path"] = kfFile
			args["video_path"] = vidFile
			args["audio_path"] = audFile
		}
		upRes := callMCPJSON(t, cs, "studio_shot_upsert", args)
		if _, hasCompact := upRes["compact"]; hasCompact {
			t.Fatalf("expected uncompacted studio_shot_upsert at %d shots (<= %d), got %+v", seq, limits.StudioCompactShotThreshold, upRes)
		}
	}
	// Explicit shot_limit on <= threshold episode enables paged compact mode.
	epExplicitPage := callMCPJSON(t, cs, "studio_episode_get", map[string]any{
		"episode_id":  epID,
		"shot_offset": 1,
		"shot_limit":  2,
	})
	if epExplicitPage["compact"] != true || len(epExplicitPage["shots"].([]any)) != 2 ||
		epExplicitPage["has_more_shots"] != true || epExplicitPage["next_shot_offset"].(float64) != 3 {
		t.Fatalf("expected paged compact view for explicit shot_limit/offset, got %+v", epExplicitPage)
	}

	// Add 5th and 6th shots (> threshold=4): studio_shot_upsert returns compact receipt.
	for seq := 5; seq <= 6; seq++ {
		upRes := callMCPJSON(t, cs, "studio_shot_upsert", map[string]any{
			"episode_id": epID,
			"seq":        seq,
			"scene_code": "S02",
			"title":      "Shot",
		})
		if upRes["compact"] != true || int(upRes["total_shots"].(float64)) != seq || upRes["shot"] == nil {
			t.Fatalf("expected compact studio_shot_upsert receipt at %d shots, got %+v", seq, upRes)
		}
	}

	// Auto-compact & default pagination (page size 3) on studio_episode_get.
	page1 := callMCPJSON(t, cs, "studio_episode_get", map[string]any{"episode_id": epID})
	if page1["compact"] != true || page1["raw_script_truncated"] != false ||
		int(page1["shot_offset"].(float64)) != 0 ||
		int(page1["shot_limit"].(float64)) != limits.StudioDefaultShotPageSize ||
		int(page1["total_shots"].(float64)) != 6 ||
		len(page1["shots"].([]any)) != 3 ||
		page1["has_more_shots"] != true ||
		int(page1["next_shot_offset"].(float64)) != 3 {
		t.Fatalf("unexpected page 1 compact response: %+v", page1)
	}
	counts := page1["counts"].(map[string]any)
	if int(counts["assets"].(float64)) != 1 || int(counts["shots"].(float64)) != 6 ||
		int(counts["scenes"].(float64)) != 2 || int(counts["beats"].(float64)) != 3 ||
		int(counts["keyframes_ready"].(float64)) != 1 || int(counts["videos_ready"].(float64)) != 1 ||
		int(counts["tts_ready"].(float64)) != 1 {
		t.Fatalf("unexpected compact counts: %+v", counts)
	}

	page2 := callMCPJSON(t, cs, "studio_episode_get", map[string]any{
		"episode_id":  epID,
		"shot_offset": int(page1["next_shot_offset"].(float64)),
		"shot_limit":  3,
	})
	if page2["compact"] != true || len(page2["shots"].([]any)) != 3 ||
		page2["has_more_shots"] != false || int(page2["next_shot_offset"].(float64)) != 6 {
		t.Fatalf("unexpected page 2 compact response: %+v", page2)
	}

	// 5. studio_project_get auto-compacts active_episode when > threshold, and honors compact=false.
	projCompact := callMCPJSON(t, cs, "studio_project_get", map[string]any{"id": projID})
	if projCompact["compact"] != true {
		t.Fatalf("expected studio_project_get to auto-compact when active_episode > threshold, got %+v", projCompact)
	}
	activeCompact := projCompact["active_episode"].(map[string]any)
	if activeCompact["compact"] != true || len(activeCompact["shots"].([]any)) != 3 {
		t.Fatalf("expected compact active_episode inside studio_project_get, got %+v", activeCompact)
	}
	projForcedFull := callMCPJSON(t, cs, "studio_project_get", map[string]any{"id": projID, "compact": false})
	if _, hasCompact := projForcedFull["compact"]; hasCompact {
		t.Fatalf("expected studio_project_get compact=false to return uncompacted result, got %+v", projForcedFull)
	}

	// 6. studio_episode_run_stage synchronous response (probe_shots on a shot without video) returns compact projection above threshold.
	shot2ID := page1["shots"].([]any)[1].(map[string]any)["id"].(string)
	stageCompact := callMCPJSON(t, cs, "studio_episode_run_stage", map[string]any{
		"episode_id": epID,
		"stage":      "probe_shots",
		"shot_ids":   []string{shot2ID},
	})
	if stageCompact["compact"] != true {
		t.Fatalf("expected compact studio_episode_run_stage response above threshold, got %+v", stageCompact)
	}
	stageEp := stageCompact["episode"].(map[string]any)
	if stageEp["compact"] != true || len(stageEp["shots"].([]any)) != 3 {
		t.Fatalf("expected compact episode in studio_episode_run_stage response, got %+v", stageEp)
	}

	// 7. Approval-gated executions (both in-memory and post-restart ResolveApproval) persist and emit
	// compact projections when shots exceed StudioCompactShotThreshold.
	assertCompactApprovalResult := func(repo domainagent.ApprovalRepository, appID string, expectPagedRunStage bool) {
		t.Helper()
		rec, rerr := repo.GetApproval(ctx, appID)
		if rerr != nil || rec == nil {
			t.Fatalf("GetApproval(%s): err=%v rec=%v", appID, rerr, rec)
		}
		if rec.Status != contracts.ApprovalStatusApproved {
			t.Fatalf("expected approved status for %s, got %s", appID, rec.Status)
		}
		if !strings.Contains(rec.ResultJSON, `"compact":true`) {
			t.Fatalf("expected persisted ResultJSON to contain compact:true, got %s", rec.ResultJSON)
		}
		var parsed map[string]any
		if uerr := json.Unmarshal([]byte(rec.ResultJSON), &parsed); uerr != nil {
			t.Fatalf("unmarshal ResultJSON(%s): %v", appID, uerr)
		}
		if expectPagedRunStage {
			epProj := parsed["episode"].(map[string]any)
			if epProj["compact"] != true || int(epProj["total_shots"].(float64)) != 6 || len(epProj["shots"].([]any)) != 3 {
				t.Fatalf("expected paged compact episode in approved run_stage result, got %+v", epProj)
			}
		} else {
			if parsed["compact"] != true || int(parsed["total_shots"].(float64)) != 6 || int(parsed["upserted_count"].(float64)) != 6 {
				t.Fatalf("expected compact receipt in approved batch_upsert result, got %+v", parsed)
			}
		}
	}

	// In-memory ResolveApproval (memItem.exec != nil) — Checkpoint 2 paid stage (generate_tts)
	gatedStage1 := callMCPJSON(t, cs, "studio_episode_run_stage", map[string]any{
		"episode_id": epID,
		"stage":      "generate_tts",
	})
	if gatedStage1["status"] != "needs_approval" {
		t.Fatalf("expected needs_approval for gated generate_tts, got %+v", gatedStage1)
	}
	appStage1 := gatedStage1["approval_id"].(string)
	if err := svc.ResolveApproval(ctx, appStage1, true); err != nil {
		t.Fatalf("ResolveApproval(appStage1): %v", err)
	}
	assertCompactApprovalResult(agentRepo, appStage1, true)

	replaceShots := make([]map[string]any, 0, 6)
	for seq := 1; seq <= 6; seq++ {
		replaceShots = append(replaceShots, map[string]any{
			"seq":        seq,
			"scene_code": "S01",
			"title":      "Replaced Shot",
			"shot_mode":  "single",
		})
	}
	gatedBatch1 := callMCPJSON(t, cs, "studio_shots_batch_upsert", map[string]any{
		"episode_id":  epID,
		"replace_all": true,
		"shots":       replaceShots,
	})
	if gatedBatch1["status"] != "needs_approval" {
		t.Fatalf("expected needs_approval for replace_all batch upsert, got %+v", gatedBatch1)
	}
	appBatch1 := gatedBatch1["approval_id"].(string)
	if err := svc.ResolveApproval(ctx, appBatch1, true); err != nil {
		t.Fatalf("ResolveApproval(appBatch1): %v", err)
	}
	assertCompactApprovalResult(agentRepo, appBatch1, false)

	// Post-restart ResolveApproval (memItem.exec == nil -> executeApprovedStudioTool) — Checkpoint 1 paid stage
	gatedStage2 := callMCPJSON(t, cs, "studio_episode_run_stage", map[string]any{
		"episode_id": epID,
		"stage":      "generate_keyframes",
		"shot_ids":   []string{"nonexistent-shot-id"},
	})
	if gatedStage2["status"] != "needs_approval" {
		t.Fatalf("expected needs_approval for gated generate_keyframes, got %+v", gatedStage2)
	}
	appStage2 := gatedStage2["approval_id"].(string)
	gatedBatch2 := callMCPJSON(t, cs, "studio_shots_batch_upsert", map[string]any{
		"episode_id":  epID,
		"replace_all": true,
		"shots":       replaceShots,
	})
	appBatch2 := gatedBatch2["approval_id"].(string)

	_ = cs.Close()
	_ = svc.Close()

	svcRestart, err := New(Options{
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
	t.Cleanup(func() { _ = svcRestart.Close() })

	if err := svcRestart.ResolveApproval(ctx, appStage2, true); err != nil {
		t.Fatalf("post-restart ResolveApproval(appStage2): %v", err)
	}
	assertCompactApprovalResult(agentRepo, appStage2, true)

	if err := svcRestart.ResolveApproval(ctx, appBatch2, true); err != nil {
		t.Fatalf("post-restart ResolveApproval(appBatch2): %v", err)
	}
	assertCompactApprovalResult(agentRepo, appBatch2, false)
}
