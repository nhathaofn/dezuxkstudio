package agent

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"app/internal/apperr"
	"app/internal/config"
	"app/internal/contracts"
	domainagent "app/internal/domain/agent"
	"app/internal/paths"
	studiosvc "app/internal/service/studio"
	"app/internal/service/workflow"
	"app/internal/storage/sqlite"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func buildMinimalDocx(t *testing.T, text string) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	w, err := zw.Create("word/document.xml")
	if err != nil {
		t.Fatal(err)
	}
	xml := `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>` +
		`<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main">` +
		`<w:body><w:p><w:r><w:t>` + text + `</w:t></w:r></w:p></w:body></w:document>`
	if _, err := w.Write([]byte(xml)); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func setupDirectorAgentTestEnv(t *testing.T) (*Service, *mcp.ClientSession, string) {
	t.Helper()
	base := t.TempDir()
	ws := filepath.Join(base, "data", "workspace")
	projectsDir := filepath.Join(ws, "projects")
	mediaDir := filepath.Join(base, "data", "media")
	profilesDir := filepath.Join(base, "data", "agent-profiles")
	for _, d := range []string{ws, projectsDir, mediaDir, profilesDir} {
		_ = os.MkdirAll(d, 0o755)
	}

	db, err := sqlite.Open(context.Background(), sqlite.Options{
		Path:          filepath.Join(base, "data", "agent_dir.db"),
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
		ID:         "conv-dir-1",
		ProviderID: domainagent.ProviderCodex,
		Title:      "Director Pipeline Test",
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
	svc.conversationID = "conv-dir-1"
	svc.mu.Unlock()

	serverT, clientT := mcp.NewInMemoryTransports()
	if _, err := svc.buildMCPServer().Connect(ctx, serverT, nil); err != nil {
		t.Fatal(err)
	}
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "test-director"}, nil).Connect(ctx, clientT, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cs.Close() })

	return svc, cs, ws
}

func TestStageAttachment_DocxImageAndUnsupportedRejection(t *testing.T) {
	svc, _, _ := setupDirectorAgentTestEnv(t)
	ctx := context.Background()

	// 1. Stage .docx via base64 -> returns staged path + extracted preview text.
	docxRaw := buildMinimalDocx(t, "CẢNH 1: Sân ga mưa lúc nửa đêm.")
	res, err := svc.StageAttachment(ctx, contracts.AgentStageAttachmentPayload{
		FileName:   "script.docx",
		DataBase64: base64.StdEncoding.EncodeToString(docxRaw),
	})
	if err != nil {
		t.Fatalf("StageAttachment(.docx): %v", err)
	}
	if res.Kind != "script" || !strings.Contains(res.Preview, "Sân ga mưa") || res.Chars == 0 {
		t.Fatalf("unexpected docx staged attachment: %+v", res)
	}
	if _, err := os.Stat(res.Path); err != nil {
		t.Fatalf("expected staged file on disk at %q: %v", res.Path, err)
	}

	// 2. Stage .png image -> kind == "image".
	imgRes, err := svc.StageAttachment(ctx, contracts.AgentStageAttachmentPayload{
		FileName:   "ref.png",
		DataBase64: base64.StdEncoding.EncodeToString([]byte{0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a}),
	})
	if err != nil {
		t.Fatalf("StageAttachment(.png): %v", err)
	}
	if imgRes.Kind != "image" {
		t.Fatalf("expected kind=image, got %q", imgRes.Kind)
	}

	// 3. Reject unsupported extension (.exe) with errors.agent.attachment_unsupported.
	_, err = svc.StageAttachment(ctx, contracts.AgentStageAttachmentPayload{
		FileName:   "bad.exe",
		DataBase64: base64.StdEncoding.EncodeToString([]byte("MZ")),
	})
	var appErr *apperr.Error
	if !errors.As(err, &appErr) || appErr.Code != apperr.CodeValidation || appErr.Details["msg_key"] != "errors.agent.attachment_unsupported" {
		t.Fatalf("expected attachment_unsupported error, got %v", err)
	}
}

func TestStudioMCP_ImportScriptDocxAndTwoCheckpointApproval(t *testing.T) {
	svc, cs, ws := setupDirectorAgentTestEnv(t)

	// Create gated project (auto_approve_batches = false).
	created := callMCPJSON(t, cs, "studio_project_create", map[string]any{
		"title":                "Midnight Station",
		"genre":                "drama",
		"production_mode":      "storyboard_i2v",
		"audio_strategy":       "hybrid",
		"auto_approve_batches": false,
	})
	epID := created["active_episode"].(map[string]any)["episode"].(map[string]any)["id"].(string)

	// Write a real .docx inside workspace and import via MCP tool studio_import_script_file.
	docxPath := filepath.Join(ws, "ep01_screenplay.docx")
	if err := os.WriteFile(docxPath, buildMinimalDocx(t, "INT. GA TÀU - ĐÊM. An chờ chuyến tàu cuối."), 0o600); err != nil {
		t.Fatal(err)
	}
	imp := callMCPJSON(t, cs, "studio_import_script_file", map[string]any{
		"episode_id":      epID,
		"file_path":       docxPath,
		"save_to_episode": true,
	})
	preview, _ := imp["preview"].(string)
	if imp["saved"] != true || !strings.Contains(preview, "GA TÀU") {
		t.Fatalf("unexpected studio_import_script_file output: %+v", imp)
	}

	// 1. Non-paid script_normalize runs smoothly WITHOUT approval popup!
	norm := callMCPJSON(t, cs, "studio_episode_run_stage", map[string]any{
		"episode_id": epID,
		"stage":      "script_normalize",
	})
	if norm["status"] == "needs_approval" {
		t.Fatalf("expected non-paid script_normalize to run without approval popup, got %+v", norm)
	}

	// 2. Initial studio_shots_batch_upsert on empty episode succeeds smoothly;
	// a second destructive replace_all=true over existing shots MUST request approval!
	initialRes := callMCPJSON(t, cs, "studio_shots_batch_upsert", map[string]any{
		"episode_id":  epID,
		"replace_all": true,
		"shots": []map[string]any{
			{
				"scene_code":     "S01",
				"title":          "Shot 1",
				"image_prompt":   "Wide shot",
				"video_prompt":   "Slow pan",
				"narration_text": "Đêm mưa rơi trên ga tàu vắng.",
				"narration_kind": "narration",
			},
		},
	})
	if initialRes["status"] == "needs_approval" {
		t.Fatalf("expected initial storyboard insert on empty episode to run smoothly, got %+v", initialRes)
	}
	replaceRes := callMCPJSON(t, cs, "studio_shots_batch_upsert", map[string]any{
		"episode_id":  epID,
		"replace_all": true,
		"shots": []map[string]any{
			{"scene_code": "S01", "title": "Shot 1 v2", "image_prompt": "Close up", "video_prompt": "Zoom in"},
		},
	})
	if replaceRes["status"] != "needs_approval" {
		t.Fatalf("expected destructive replace_all=true over existing shots to trigger approval gate, got %+v", replaceRes)
	}

	// 3. Checkpoint 1 (generate_assets / generate_keyframes) shares one approval token!
	gate1 := callMCPJSON(t, cs, "studio_queue_enqueue", map[string]any{
		"episode_id": epID,
		"stage":      "generate_assets",
	})
	if gate1["status"] != "needs_approval" {
		t.Fatalf("expected Checkpoint 1 approval for generate_assets, got %+v", gate1)
	}
	reqID1, _ := gate1["approval_id"].(string)
	if reqID1 == "" {
		t.Fatalf("expected approval_id on Checkpoint 1 approval, got %+v", gate1)
	}
	if err := svc.ResolveApproval(context.Background(), reqID1, true); err != nil {
		t.Fatalf("ResolveApproval(Checkpoint 1): %v", err)
	}
	// Approving Checkpoint 1 unlocks generate_keyframes without a second popup!
	if !svc.isStudioPhaseApproved(epID, studioCheckpointPhaseForStage("generate_keyframes")) {
		t.Fatal("expected approving Checkpoint 1 (generate_assets) to also unlock generate_keyframes")
	}
	// Checkpoint 2 (generate_videos / generate_tts) must STILL require its own separate approval!
	if svc.isStudioPhaseApproved(epID, studioCheckpointPhaseForStage("generate_videos")) ||
		svc.isStudioPhaseApproved(epID, studioCheckpointPhaseForStage("generate_tts")) {
		t.Fatal("expected Checkpoint 1 approval NOT to unlock Checkpoint 2 (generate_videos/generate_tts)")
	}

	// 4. Trigger Checkpoint 2 (generate_tts) and verify approving it also unlocks generate_videos.
	gate2 := callMCPJSON(t, cs, "studio_queue_enqueue", map[string]any{
		"episode_id": epID,
		"stage":      "generate_tts",
	})
	if gate2["status"] != "needs_approval" {
		t.Fatalf("expected Checkpoint 2 approval for generate_tts, got %+v", gate2)
	}
	reqID2, _ := gate2["approval_id"].(string)
	if err := svc.ResolveApproval(context.Background(), reqID2, true); err != nil {
		t.Fatalf("ResolveApproval(Checkpoint 2): %v", err)
	}
	if !svc.isStudioPhaseApproved(epID, studioCheckpointPhaseForStage("generate_videos")) {
		t.Fatal("expected approving Checkpoint 2 (generate_tts) to also unlock generate_videos")
	}
}
