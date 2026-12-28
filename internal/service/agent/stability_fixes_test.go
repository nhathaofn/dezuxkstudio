package agent

import (
	"context"
	"encoding/json"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"app/internal/config"
	"app/internal/contracts"
	domainagent "app/internal/domain/agent"
	domainstudio "app/internal/domain/studio"
	"app/internal/engine"
	"app/internal/paths"
	studiosvc "app/internal/service/studio"
	"app/internal/service/workflow"
	"app/internal/storage/sqlite"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func setupStabilityStudioEnv(t *testing.T) (*Service, *mcp.ClientSession, *studiosvc.Service, *sqlite.StudioRepository) {
	t.Helper()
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

	db, err := sqlite.Open(context.Background(), sqlite.Options{
		Path:          filepath.Join(base, "data", "stability.db"),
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

	studioRepo := sqlite.NewStudioRepository(db)
	stSvc := studiosvc.New(studiosvc.Options{
		Repo:         studioRepo,
		Workflow:     wf,
		StudioConfig: config.Default(config.ModeDesktop).Studio,
		ProjectsDir:  projectsDir,
		Logger:       slog.New(slog.DiscardHandler),
	})

	agentRepo := sqlite.NewAgentRepository(db)
	ctx := context.Background()
	if err := agentRepo.SaveConversation(ctx, domainagent.Conversation{
		ID:         "conv-stab-1",
		ProviderID: domainagent.ProviderCodex,
		Title:      "Stability Test",
		CreatedAt:  time.Now().UnixMilli(),
		UpdatedAt:  time.Now().UnixMilli(),
	}); err != nil {
		t.Fatal(err)
	}

	svc, err := New(Options{
		Repo:         agentRepo,
		ApprovalRepo: agentRepo,
		DataDir:      filepath.Join(base, "data"),
		WorkspaceDir: ws,
		ProjectsDir:  projectsDir,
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
	svc.conversationID = "conv-stab-1"
	svc.mu.Unlock()

	serverT, clientT := mcp.NewInMemoryTransports()
	if _, err := svc.buildMCPServer().Connect(ctx, serverT, nil); err != nil {
		t.Fatal(err)
	}
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "test-stability"}, nil).Connect(ctx, clientT, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cs.Close() })

	return svc, cs, stSvc, studioRepo
}

func TestStudioQueueControlRetry_SameSessionApprovalSucceeds(t *testing.T) {
	ctx := context.Background()
	svc, cs, stSvc, studioRepo := setupStabilityStudioEnv(t)

	created := callMCPJSON(t, cs, "studio_project_create", map[string]any{
		"title":                "Retry Same Session",
		"auto_approve_batches": false,
	})
	projID := created["project"].(map[string]any)["id"].(string)
	epID := created["active_episode"].(map[string]any)["episode"].(map[string]any)["id"].(string)

	shRes := callMCPJSON(t, cs, "studio_shot_upsert", map[string]any{
		"episode_id":   epID,
		"scene_code":   "S01",
		"title":        "Shot 1",
		"image_prompt": "Rainy cafe establishing shot",
		"duration_sec": 5,
	})
	shotID := shRes["shot"].(map[string]any)["id"].(string)

	failedJob, err := studioRepo.CreateJob(ctx, domainstudio.Job{
		ProjectID:      projID,
		EpisodeID:      epID,
		ShotID:         shotID,
		JobKind:        domainstudio.JobVideo,
		IdempotencyKey: "same-session-retry-job",
		Status:         domainstudio.JobFailed,
		ErrorText:      "transient error",
	})
	if err != nil {
		t.Fatalf("CreateJob: %v", err)
	}

	gate := callMCPJSON(t, cs, "studio_queue_control", map[string]any{
		"action": "retry",
		"job_id": failedJob.ID,
	})
	if gate["status"] != "needs_approval" {
		t.Fatalf("expected needs_approval for retry, got %+v", gate)
	}
	appID, _ := gate["approval_id"].(string)
	if appID == "" {
		t.Fatalf("missing approval_id: %+v", gate)
	}

	// Same-session approval must pass p.Approved=true to ControlQueue instead of failing approval_required.
	if err := svc.ResolveApproval(ctx, appID, true); err != nil {
		t.Fatalf("same-session ResolveApproval(studio_queue_control retry) failed: %v", err)
	}

	got, err := stSvc.GetJob(ctx, failedJob.ID)
	if err != nil {
		t.Fatalf("GetJob: %v", err)
	}
	if got.Status != domainstudio.JobQueued {
		t.Fatalf("expected retried job status=queued, got %s", got.Status)
	}
}

func TestUITools_SchemaFeatureNamesAndSetFieldsSyncsDestructiveFlag(t *testing.T) {
	svc, wsDir, _ := newUITestService(t, func(s *Service, cmd contracts.AgentUICommandEvent) {
		s.AckUICommand(contracts.AgentUICommandAckPayload{
			RequestID:     cmd.RequestID,
			OK:            true,
			Route:         cmd.Route,
			Feature:       cmd.Feature,
			AppliedFields: []string{"inplace"},
		})
	})

	// 1. Verify MCP schema advertises canonical tool.generate_* node names (never tool.image_generate).
	srv := svc.BuildMCPServer()
	ct, st := mcp.NewInMemoryTransports()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	ss, err := srv.Connect(ctx, st, nil)
	if err != nil {
		t.Fatalf("server connect: %v", err)
	}
	defer func() { _ = ss.Close() }()
	client := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "1"}, nil)
	cs, err := client.Connect(ctx, ct, nil)
	if err != nil {
		t.Fatalf("client connect: %v", err)
	}
	defer func() { _ = cs.Close() }()

	toolsRes, err := cs.ListTools(ctx, &mcp.ListToolsParams{})
	if err != nil {
		t.Fatalf("ListTools: %v", err)
	}
	for _, tool := range toolsRes.Tools {
		if tool.Name != "ui_set_fields" && tool.Name != "ui_trigger_run" {
			continue
		}
		raw, _ := json.Marshal(tool)
		s := string(raw)
		for _, bad := range []string{"tool.image_generate", "tool.video_generate", "tool.tts_generate"} {
			if strings.Contains(s, bad) {
				t.Fatalf("tool %s schema still mentions wrong node name %q: %s", tool.Name, bad, s)
			}
		}
		if tool.Name == "ui_set_fields" && !strings.Contains(s, contracts.NodeTypeImageGenerate) {
			t.Fatalf("ui_set_fields schema missing %q: %s", contracts.NodeTypeImageGenerate, s)
		}
	}

	// 2. Calling ui_set_fields(inplace=true) followed immediately by ui_trigger_run WITHOUT an async
	// SetUIContext push must still catch the destructive toggle and require approval.
	imgPath := filepath.Join(wsDir, "img.png")
	if err := os.WriteFile(imgPath, []byte("png"), 0o644); err != nil {
		t.Fatalf("write img: %v", err)
	}
	setRes, isErr := callMCPToolRaw(t, svc, "ui_set_fields", map[string]any{
		"feature": contracts.NodeTypeWatermarkRemover,
		"files":   []string{imgPath},
		"fields":  map[string]any{"inplace": true},
	})
	if isErr || setRes["ok"] != true {
		t.Fatalf("ui_set_fields failed: err=%v payload=%v", isErr, setRes)
	}
	runRes, isErr := callMCPToolRaw(t, svc, "ui_trigger_run", map[string]any{
		"feature": contracts.NodeTypeWatermarkRemover,
	})
	if isErr || runRes["status"] != "needs_approval" {
		t.Fatalf("expected ui_trigger_run after ui_set_fields(inplace=true) to require approval, got err=%v payload=%v", isErr, runRes)
	}
}

func TestApproval_UITriggerRunRestartSafeExecution(t *testing.T) {
	ctx := context.Background()
	base := t.TempDir()
	db, err := sqlite.Open(ctx, sqlite.Options{
		Path:          filepath.Join(base, "test.db"),
		BackupDir:     filepath.Join(base, "backups"),
		BackupsToKeep: 1,
		BusyTimeout:   time.Second,
		Logger:        slog.New(slog.DiscardHandler),
	})
	if err != nil {
		t.Fatalf("sqlite.Open: %v", err)
	}
	defer func() { _ = db.Close() }()
	repo := sqlite.NewAgentRepository(db)

	newSvc := func(onCmd func(*Service, contracts.AgentUICommandEvent)) *Service {
		var s *Service
		s, err = New(Options{
			Repo:         repo,
			ApprovalRepo: repo,
			DataDir:      filepath.Join(base, "data"),
			WorkspaceDir: filepath.Join(base, "ws"),
			MediaDir:     filepath.Join(base, "media"),
			ProfilesDir:  filepath.Join(base, "profiles"),
			Logger:       slog.New(slog.DiscardHandler),
			Workflow: &fakeWorkflow{
				specs: []engine.Spec{{
					Type:  contracts.NodeTypeImageGenerate,
					Label: "Image Generate",
				}},
			},
			OnUICommand: func(cmd contracts.AgentUICommandEvent) {
				if onCmd != nil && s != nil {
					onCmd(s, cmd)
				}
			},
		})
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		s.uiCmdTimeout = 300 * time.Millisecond
		return s
	}

	svc1 := newSvc(nil)
	res, isErr := callMCPToolRaw(t, svc1, "ui_trigger_run", map[string]any{
		"feature": contracts.NodeTypeImageGenerate,
	})
	if isErr || res["status"] != "needs_approval" {
		t.Fatalf("expected needs_approval, got err=%v payload=%v", isErr, res)
	}
	appID, _ := res["approval_id"].(string)
	if appID == "" {
		t.Fatalf("missing approval_id: %+v", res)
	}
	_ = svc1.Close()

	// Simulate app restart with empty in-memory approval store.
	var dispatched contracts.AgentUICommandEvent
	svc2 := newSvc(func(s *Service, cmd contracts.AgentUICommandEvent) {
		dispatched = cmd
		s.AckUICommand(contracts.AgentUICommandAckPayload{
			RequestID: cmd.RequestID,
			OK:        true,
			Route:     cmd.Route,
			Feature:   cmd.Feature,
			Message:   "triggered",
		})
	})
	defer func() { _ = svc2.Close() }()

	if err := svc2.ResolveApproval(ctx, appID, true); err != nil {
		t.Fatalf("post-restart ResolveApproval(ui_trigger_run) failed: %v", err)
	}
	if dispatched.Action != contracts.UICommandTriggerRun ||
		dispatched.Feature != contracts.NodeTypeImageGenerate ||
		dispatched.Route != "/image" {
		t.Fatalf("unexpected dispatched command: %+v", dispatched)
	}
	rec, err := repo.GetApproval(ctx, appID)
	if err != nil || rec == nil || rec.Status != contracts.ApprovalStatusApproved {
		t.Fatalf("expected approved status in SQLite, got rec=%+v err=%v", rec, err)
	}
}

func TestStudioPhaseApprovals_InvalidatedOnContentChangeAndNewChat(t *testing.T) {
	ctx := context.Background()
	svc, cs, _, _ := setupStabilityStudioEnv(t)

	created := callMCPJSON(t, cs, "studio_project_create", map[string]any{
		"title":                "Phase Invalidation",
		"auto_approve_batches": false,
	})
	epID := created["active_episode"].(map[string]any)["episode"].(map[string]any)["id"].(string)

	svc.markStudioPhaseApproved(epID, "checkpoint_1_visuals")
	svc.markStudioPhaseApproved(epID, "checkpoint_2_production")
	svc.markStudioPhaseApproved("other-ep", "checkpoint_1_visuals")

	// Editing script invalidates only that episode's cached checkpoint grants.
	rawScript := "SCENE 1 - Updated script"
	callMCPJSON(t, cs, "studio_save_script", map[string]any{
		"episode_id": epID,
		"raw_script": rawScript,
	})
	if svc.isStudioPhaseApproved(epID, "checkpoint_1_visuals") || svc.isStudioPhaseApproved(epID, "checkpoint_2_production") {
		t.Fatal("expected studio_save_script to invalidate episode checkpoint grants")
	}
	if !svc.isStudioPhaseApproved("other-ep", "checkpoint_1_visuals") {
		t.Fatal("expected other episode checkpoint grant to remain intact")
	}

	// Re-approve, then batch-upsert shots -> invalidated again.
	svc.markStudioPhaseApproved(epID, "checkpoint_1_visuals")
	callMCPJSON(t, cs, "studio_shots_batch_upsert", map[string]any{
		"episode_id": epID,
		"shots": []map[string]any{{
			"scene_code":   "S01",
			"title":        "New Shot",
			"image_prompt": "Wide shot of neon street",
			"duration_sec": 5,
		}},
	})
	if svc.isStudioPhaseApproved(epID, "checkpoint_1_visuals") {
		t.Fatal("expected studio_shots_batch_upsert to invalidate episode checkpoint grants")
	}

	// NewConversation clears all remaining phase approvals.
	if err := svc.NewConversation(ctx); err != nil {
		t.Fatalf("NewConversation: %v", err)
	}
	if svc.isStudioPhaseApproved("other-ep", "checkpoint_1_visuals") {
		t.Fatal("expected NewConversation to clear all studio phase approvals")
	}
}

func TestTriggerContinuationTurn_WaitsForInFlightTurnBeyondInterruptWait(t *testing.T) {
	base := t.TempDir()
	var continuationRan atomic.Bool
	contDone := make(chan struct{})

	fakeExe := filepath.Join(base, "claude.exe")
	if err := os.WriteFile(fakeExe, []byte("stub"), 0o755); err != nil {
		t.Fatalf("write fake exe: %v", err)
	}

	svc, err := New(Options{
		Repo:         &fakeRepo{},
		DataDir:      filepath.Join(base, "data"),
		WorkspaceDir: filepath.Join(base, "ws"),
		MediaDir:     filepath.Join(base, "media"),
		ProfilesDir:  filepath.Join(base, "profiles"),
		Logger:       slog.New(slog.DiscardHandler),
		Managed:      &stabilityFakeManagedCLI{paths: map[domainagent.ProviderID]string{domainagent.ProviderClaude: fakeExe}},
		Limits: Limits{
			InterruptWait: 25 * time.Millisecond,
			TurnTimeout:   5 * time.Second,
		},
		RunClaudeTurn: func(ctx context.Context, executable, profileRoot, workspaceDir, mcpURL, mcpToken, messageID, prompt string) error {
			if strings.Contains(prompt, "approval continuation payload") {
				continuationRan.Store(true)
				close(contDone)
			}
			return nil
		},
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	defer func() { _ = svc.Close() }()

	// Seed a connected Claude provider and an in-flight turn that finishes in 90ms (> 25ms InterruptWait).
	svc.mu.Lock()
	svc.activeID = domainagent.ProviderClaude
	svc.states[domainagent.ProviderClaude] = domainagent.StateConnected
	inFlight := newTurn("msg-prev", "conv-1", domainagent.ProviderClaude, 1, func() {}, func() {})
	svc.turn = inFlight
	svc.mu.Unlock()

	go func() {
		time.Sleep(90 * time.Millisecond)
		svc.mu.Lock()
		if svc.turn == inFlight {
			svc.turn = nil
		}
		svc.mu.Unlock()
		close(inFlight.done)
	}()

	svc.triggerContinuationTurn("conv-1", "[System: approval continuation payload]", 1)

	select {
	case <-contDone:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for continuation turn to run after in-flight turn finished")
	}
	if !continuationRan.Load() {
		t.Fatal("expected continuation turn to execute")
	}
}

type stabilityFakeManagedCLI struct {
	paths map[domainagent.ProviderID]string
}

func (f *stabilityFakeManagedCLI) Supported(id domainagent.ProviderID) bool {
	_, ok := f.paths[id]
	return ok
}

func (f *stabilityFakeManagedCLI) Current(id domainagent.ProviderID) (domainagent.ManagedCopy, bool) {
	p, ok := f.paths[id]
	if !ok {
		return domainagent.ManagedCopy{}, false
	}
	return domainagent.ManagedCopy{Path: p, Version: "1.0.0"}, true
}

func (f *stabilityFakeManagedCLI) Install(_ context.Context, id domainagent.ProviderID) (domainagent.ManagedCopy, bool, error) {
	cur, _ := f.Current(id)
	return cur, false, nil
}
