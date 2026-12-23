package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"app/internal/apperr"
	"app/internal/config"
	"app/internal/contracts"
	domaineditor "app/internal/domain/editor"
	"app/internal/engine"
	"app/internal/security"
	editorsvc "app/internal/service/editor"
	"app/internal/storage/sqlite"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type stubEditorManager struct {
	projects           map[string]contracts.EditorProjectSnapshot
	undoStack          []contracts.EditorProjectSnapshot
	exportCalls        int
	analyzeCalls       int
	importLUTCalls     int
	lastOrigin         domaineditor.EditOrigin
	lastExpectedRev    int
	lastLUTPath        string
	lastImportPayload  contracts.EditorImportMediaPayload
	lastExportPayload  contracts.EditorExportPayload
	lastAnalyzePayload contracts.EditorAnalyzeMediaPayload
	errToReturn        error
}

func (m *stubEditorManager) ListProjects(context.Context) ([]domaineditor.ProjectRecord, error) {
	if m.errToReturn != nil {
		return nil, m.errToReturn
	}
	var out []domaineditor.ProjectRecord
	for _, p := range m.projects {
		out = append(out, p.Record)
	}
	return out, nil
}

func (m *stubEditorManager) CreateProject(_ context.Context, p contracts.EditorProjectCreatePayload) (contracts.EditorProjectSnapshot, error) {
	if m.errToReturn != nil {
		return contracts.EditorProjectSnapshot{}, m.errToReturn
	}
	doc := domaineditor.NewEmptyDocument(p.Width, p.Height, p.FPS)
	snap := contracts.EditorProjectSnapshot{
		Record: domaineditor.ProjectRecord{
			ID: "ed-1", Slug: "ed-1", Title: p.Title, Width: doc.Width, Height: doc.Height, FPS: doc.FPS,
		},
		Document: doc,
	}
	if m.projects == nil {
		m.projects = map[string]contracts.EditorProjectSnapshot{}
	}
	m.projects["ed-1"] = snap
	return snap, nil
}

func (m *stubEditorManager) OpenFromStudioEpisode(_ context.Context, episodeID string) (contracts.EditorProjectSnapshot, error) {
	if m.errToReturn != nil {
		return contracts.EditorProjectSnapshot{}, m.errToReturn
	}
	return m.CreateProject(context.Background(), contracts.EditorProjectCreatePayload{Title: "From " + episodeID, StudioEpisodeID: episodeID})
}

func (m *stubEditorManager) GetProject(_ context.Context, idOrSlug string) (contracts.EditorProjectSnapshot, error) {
	if m.errToReturn != nil {
		return contracts.EditorProjectSnapshot{}, m.errToReturn
	}
	return m.projects[idOrSlug], nil
}

func (m *stubEditorManager) ImportMedia(_ context.Context, p contracts.EditorImportMediaPayload) (contracts.EditorImportMediaResult, error) {
	if m.errToReturn != nil {
		return contracts.EditorImportMediaResult{}, m.errToReturn
	}
	m.lastImportPayload = p
	snap := m.projects[p.ProjectID]
	var mediaPath string
	if len(p.Paths) > 0 {
		mediaPath = p.Paths[0]
	}
	id := fmt.Sprintf("m%d", len(snap.Document.MediaBin)+1)
	item := domaineditor.MediaItem{ID: id, Name: "clip.mp4", Kind: domaineditor.ClipVideo, MediaPath: mediaPath, DurationMs: 5000}
	snap.Document.MediaBin = append(snap.Document.MediaBin, item)
	m.projects[p.ProjectID] = snap
	return contracts.EditorImportMediaResult{Snapshot: snap, Added: []domaineditor.MediaItem{item}}, nil
}

func (m *stubEditorManager) ExtractFrameBytes(context.Context, contracts.EditorExtractFramePayload) ([]byte, string, int64, error) {
	if m.errToReturn != nil {
		return nil, "", 0, m.errToReturn
	}
	return []byte{0xFF, 0xD8, 0xFF, 0xD9}, "frame.jpg", 1500, nil
}

func (m *stubEditorManager) ApplyOperations(_ context.Context, p contracts.EditorApplyOpsPayload) (contracts.EditorProjectSnapshot, error) {
	if m.errToReturn != nil {
		return contracts.EditorProjectSnapshot{}, m.errToReturn
	}
	m.lastOrigin = p.Origin
	m.lastExpectedRev = p.ExpectedRevision
	snap := m.projects[p.ProjectID]
	m.undoStack = append(m.undoStack, snap)
	snap.Document = domaineditor.CloneDocument(snap.Document)
	if _, err := domaineditor.ApplyOps(&snap.Document, p.Ops, domaineditor.DefaultMaxDim); err != nil {
		return contracts.EditorProjectSnapshot{}, err
	}
	snap.Document.Revision++
	snap.CanUndo = true
	snap.UndoLabel = p.Label
	snap.Record.DurationMs = domaineditor.TotalDurationMs(snap.Document)
	m.projects[p.ProjectID] = snap
	return snap, nil
}

func (m *stubEditorManager) Undo(_ context.Context, projectID string, origin domaineditor.EditOrigin) (contracts.EditorProjectSnapshot, error) {
	if m.errToReturn != nil {
		return contracts.EditorProjectSnapshot{}, m.errToReturn
	}
	m.lastOrigin = origin
	prev := m.undoStack[len(m.undoStack)-1]
	m.undoStack = m.undoStack[:len(m.undoStack)-1]
	prev.CanRedo = true
	m.projects[projectID] = prev
	return prev, nil
}

func (m *stubEditorManager) Redo(_ context.Context, projectID string, _ domaineditor.EditOrigin) (contracts.EditorProjectSnapshot, error) {
	if m.errToReturn != nil {
		return contracts.EditorProjectSnapshot{}, m.errToReturn
	}
	return m.projects[projectID], nil
}

func (m *stubEditorManager) ExportProject(_ context.Context, p contracts.EditorExportPayload) (contracts.EditorExportOutput, error) {
	if m.errToReturn != nil {
		return contracts.EditorExportOutput{}, m.errToReturn
	}
	m.exportCalls++
	m.lastExportPayload = p
	return contracts.EditorExportOutput{OutputPath: "out.mp4", EncoderUsed: "libx264"}, nil
}

func (m *stubEditorManager) ImportLUT(_ context.Context, _ string, p string) (contracts.EditorImportLUTResult, error) {
	if m.errToReturn != nil {
		return contracts.EditorImportLUTResult{}, m.errToReturn
	}
	m.importLUTCalls++
	m.lastLUTPath = p
	return contracts.EditorImportLUTResult{LUTPath: p, Title: "Stub LUT", Size: 2}, nil
}

func (m *stubEditorManager) AutoLevelClips(_ context.Context, p contracts.EditorAutoLevelPayload) (contracts.EditorAutoLevelResult, error) {
	if m.errToReturn != nil {
		return contracts.EditorAutoLevelResult{}, m.errToReturn
	}
	m.lastOrigin = domaineditor.OriginAgent
	return contracts.EditorAutoLevelResult{
		Snapshot: m.projects[p.ProjectID],
		Results:  []contracts.EditorClipLoudness{{ClipID: p.ClipIDs[0], MeasuredLUFS: -20, AppliedGainDB: 6}},
	}, nil
}

func (m *stubEditorManager) AnalyzeMedia(_ context.Context, p contracts.EditorAnalyzeMediaPayload) (contracts.EditorAnalyzeMediaResult, error) {
	if m.errToReturn != nil {
		return contracts.EditorAnalyzeMediaResult{}, m.errToReturn
	}
	m.lastOrigin = domaineditor.OriginAgent
	m.analyzeCalls++
	m.lastAnalyzePayload = p
	return contracts.EditorAnalyzeMediaResult{
		Snapshot: m.projects[p.ProjectID],
		MediaID:  p.MediaID,
		Mode:     p.Mode,
		Beats:    &domaineditor.MediaBeatsAnalysis{BPM: 120, BeatsMs: []int64{500, 1000}},
	}, nil
}

func (m *stubEditorManager) GetProjectAnalysis(_ context.Context, _ string, mediaID string) (contracts.EditorGetAnalysisResult, error) {
	if m.errToReturn != nil {
		return contracts.EditorGetAnalysisResult{}, m.errToReturn
	}
	return contracts.EditorGetAnalysisResult{
		Entries: []contracts.EditorMediaAnalysisEntry{{MediaID: mediaID}},
	}, nil
}

func (m *stubEditorManager) SearchProjectMedia(_ context.Context, _ string, q string) (contracts.EditorSearchMediaResult, error) {
	if m.errToReturn != nil {
		return contracts.EditorSearchMediaResult{}, m.errToReturn
	}
	return contracts.EditorSearchMediaResult{
		Hits: []contracts.EditorMediaSearchHit{{MediaID: "m1", Name: "clip.mp4", MatchFields: []string{"transcript"}, TranscriptMatches: []contracts.EditorTranscriptMatch{{BlockID: "b1", StartMs: 100, EndMs: 500, Text: q}}}},
	}, nil
}

func (m *stubEditorManager) CutToBeat(_ context.Context, p contracts.EditorCutToBeatPayload) (contracts.EditorProjectSnapshot, error) {
	if m.errToReturn != nil {
		return contracts.EditorProjectSnapshot{}, m.errToReturn
	}
	m.lastOrigin = domaineditor.OriginAgent
	return m.projects[p.ProjectID], nil
}

func TestEditorTools_RegisteredAndAtomicAgentUndoFlow(t *testing.T) {
	svc, _, cleanup := newTestAgentService(t, 5)
	defer cleanup()
	stub := &stubEditorManager{}
	svc.editor = stub

	srv := svc.BuildMCPServer()
	ctx := context.Background()
	serverT, clientT := mcp.NewInMemoryTransports()
	if _, err := srv.Connect(ctx, serverT, nil); err != nil {
		t.Fatal(err)
	}
	session, err := mcp.NewClient(&mcp.Implementation{Name: "test"}, nil).Connect(ctx, clientT, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = session.Close() }()

	toolsRes, err := session.ListTools(ctx, &mcp.ListToolsParams{})
	if err != nil {
		t.Fatal(err)
	}
	names := map[string]bool{}
	for _, tl := range toolsRes.Tools {
		names[tl.Name] = true
	}
	for _, want := range []string{
		"editor_project_list", "editor_project_create", "editor_open_from_studio",
		"editor_get_project", "editor_import_media", "editor_get_frame",
		"editor_add_clip", "editor_edit_clip", "editor_split_clip",
		"editor_delete_clips", "editor_manage_track", "editor_set_markers_range",
		"editor_history", "editor_export",
		"editor_set_grade", "editor_set_transform", "editor_set_transition_fade",
		"editor_set_speed", "editor_analyze_media", "editor_manage_captions",
		"editor_search_and_note_media", "editor_manage_folders",
	} {
		if !names[want] {
			t.Fatalf("missing MCP tool %q", want)
		}
	}

	callTool := func(name string, args map[string]any) *mcp.CallToolResult {
		res, err := session.CallTool(ctx, &mcp.CallToolParams{Name: name, Arguments: args})
		if err != nil {
			t.Fatalf("CallTool(%s): %v", name, err)
		}
		if res.IsError {
			t.Fatalf("CallTool(%s) returned error: %+v", name, res.Content)
		}
		return res
	}

	callTool("editor_project_create", map[string]any{"title": "MCP Cut"})
	callTool("editor_add_clip", map[string]any{
		"project_id": "ed-1", "track_id": "v1", "kind": "solid", "name": "BG", "start_ms": 0, "duration_ms": 4000, "solid_color": "#000000",
	})
	if stub.lastOrigin != domaineditor.OriginAgent {
		t.Fatalf("expected OriginAgent, got %q", stub.lastOrigin)
	}
	cid := stub.projects["ed-1"].Document.Tracks[0].Clips[0].ID
	callTool("editor_split_clip", map[string]any{"project_id": "ed-1", "clip_id": cid, "time_ms": 2000})
	if len(stub.projects["ed-1"].Document.Tracks[0].Clips) != 2 {
		t.Fatalf("expected 2 clips after split")
	}
	callTool("editor_history", map[string]any{"project_id": "ed-1", "action": "undo"})
	if len(stub.projects["ed-1"].Document.Tracks[0].Clips) != 1 {
		t.Fatalf("expected 1 clip after undo")
	}

	// editor_get_frame returns ImageContent alongside text metadata.
	frameRes := callTool("editor_get_frame", map[string]any{"project_id": "ed-1", "time_ms": 1500})
	if len(frameRes.Content) != 2 {
		t.Fatalf("expected text + image content parts, got %d", len(frameRes.Content))
	}
	if img, ok := frameRes.Content[1].(*mcp.ImageContent); !ok || img.MIMEType != "image/jpeg" {
		t.Fatalf("expected ImageContent JPEG, got %T", frameRes.Content[1])
	}

	// editor_export requires user approval when SkipTrustedApproval=false, then runs on Approve.
	expRes := callTool("editor_export", map[string]any{"project_id": "ed-1"})
	txt := expRes.Content[0].(*mcp.TextContent).Text
	var parsed map[string]any
	if err := json.Unmarshal([]byte(txt), &parsed); err != nil {
		t.Fatal(err)
	}
	if parsed["status"] != "needs_approval" {
		t.Fatalf("expected needs_approval for editor_export, got %v", parsed)
	}
	approvalID := parsed["approval_id"].(string)
	if err := svc.ResolveApproval(ctx, approvalID, true); err != nil {
		t.Fatalf("ResolveApproval: %v", err)
	}
	if stub.exportCalls != 1 {
		t.Fatalf("expected approved editor_export to invoke ExportProject once, got %d", stub.exportCalls)
	}

	// Verify track, marker/in-out, edit (single + batch/ripple), and delete tools also work.
	callTool("editor_manage_track", map[string]any{"project_id": "ed-1", "action": "add", "kind": "audio"})
	callTool("editor_set_markers_range", map[string]any{"project_id": "ed-1", "action": "add_marker", "time_ms": 1000, "name": "Beat 1"})
	callTool("editor_edit_clip", map[string]any{"project_id": "ed-1", "clip_id": cid, "action": "freeze"})
	if !stub.projects["ed-1"].Document.Tracks[0].Clips[0].Freeze {
		t.Fatalf("expected Freeze=true after editor_edit_clip(freeze)")
	}
	// Batch move & ripple trim via editor_edit_clip, plus format+upscale params via editor_export.
	callTool("editor_add_clip", map[string]any{
		"project_id": "ed-1", "track_id": "v1", "kind": "solid", "name": "BG2", "start_ms": 4000, "duration_ms": 2000, "solid_color": "#222222",
	})
	cid2 := stub.projects["ed-1"].Document.Tracks[0].Clips[1].ID
	callTool("editor_edit_clip", map[string]any{
		"project_id": "ed-1", "clip_ids": []string{cid, cid2}, "action": "move", "delta_ms": 500,
	})
	if stub.projects["ed-1"].Document.Tracks[0].Clips[0].StartMs != 500 || stub.projects["ed-1"].Document.Tracks[0].Clips[1].StartMs != 4500 {
		t.Fatalf("expected batch move delta +500ms, got %+v", stub.projects["ed-1"].Document.Tracks[0].Clips)
	}
	callTool("editor_edit_clip", map[string]any{
		"project_id": "ed-1", "clip_id": cid, "action": "trim", "duration_ms": 2000, "ripple": true,
	})
	if stub.projects["ed-1"].Document.Tracks[0].Clips[1].StartMs != 2500 {
		t.Fatalf("expected ripple trim shorten to pull cid2 from 4500ms to 2500ms, got %d", stub.projects["ed-1"].Document.Tracks[0].Clips[1].StartMs)
	}
	callTool("editor_delete_clips", map[string]any{"project_id": "ed-1", "clip_ids": []string{cid2}})
	callTool("editor_edit_clip", map[string]any{"project_id": "ed-1", "clip_id": cid, "action": "move", "start_ms": 0})

	// Check format + upscale propagation through editor_export approval payload.
	fmtExpRes := callTool("editor_export", map[string]any{"project_id": "ed-1", "format": "audio_mp3", "upscale": "none"})
	var fmtParsed map[string]any
	_ = json.Unmarshal([]byte(fmtExpRes.Content[0].(*mcp.TextContent).Text), &fmtParsed)
	if err := svc.ResolveApproval(ctx, fmtParsed["approval_id"].(string), true); err != nil {
		t.Fatalf("ResolveApproval(audio_mp3): %v", err)
	}
	if stub.lastExportPayload.Format != contracts.EditorFormatAudioMP3 {
		t.Fatalf("expected EditorFormatAudioMP3 forwarded, got %+v", stub.lastExportPayload)
	}
	// Verify Phase 2 & Phase 3 tools mutate atomically with OriginAgent and undo support.
	callTool("editor_import_media", map[string]any{"project_id": "ed-1", "paths": []string{"clip.mp4"}})
	callTool("editor_set_grade", map[string]any{"project_id": "ed-1", "clip_id": cid, "look_id": "cinematic", "exposure": 0.25})
	if g := stub.projects["ed-1"].Document.Tracks[0].Clips[0].Grade; g == nil || g.LookID != "cinematic" {
		t.Fatalf("expected cinematic look grade, got %+v", g)
	}
	callTool("editor_set_transform", map[string]any{"project_id": "ed-1", "clip_id": cid, "scale": 1.25, "crop_top": 0.1})
	if tr := stub.projects["ed-1"].Document.Tracks[0].Clips[0].Transform; tr == nil || tr.Scale != 1.25 {
		t.Fatalf("expected scale 1.25, got %+v", tr)
	}
	callTool("editor_set_transition_fade", map[string]any{"project_id": "ed-1", "clip_id": cid, "transition_kind": "dissolve", "transition_duration_ms": 400, "fade_in_ms": 200, "fade_in_curve": "s_curve"})
	if cl := stub.projects["ed-1"].Document.Tracks[0].Clips[0]; cl.TransitionIn == nil || cl.TransitionIn.Kind != domaineditor.TransitionDissolve || cl.FadeInCurve != domaineditor.FadeSCurve {
		t.Fatalf("expected dissolve + s_curve fade, got %+v", cl)
	}
	callTool("editor_set_speed", map[string]any{"project_id": "ed-1", "clip_id": cid, "speed": 1.5})
	if sp := stub.projects["ed-1"].Document.Tracks[0].Clips[0].Speed; sp == nil || *sp != 1.5 {
		t.Fatalf("expected speed 1.5, got %v", sp)
	}
	callTool("editor_manage_captions", map[string]any{
		"project_id": "ed-1",
		"enabled":    true,
		"blocks":     []map[string]any{{"id": "c1", "start_ms": 0, "end_ms": 1000, "text": "Hello AI"}},
	})
	if capTr := stub.projects["ed-1"].Document.Captions; capTr == nil || !capTr.Enabled || len(capTr.Blocks) != 1 {
		t.Fatalf("expected 1 caption block, got %+v", capTr)
	}
	callTool("editor_analyze_media", map[string]any{"project_id": "ed-1", "action": "beats", "media_id": "m1"})
	callTool("editor_search_and_note_media", map[string]any{"project_id": "ed-1", "media_id": "m1", "notes": "Hero skyline", "scene_tags": []string{"night"}, "query": "skyline"})
	if mb := stub.projects["ed-1"].Document.MediaBin; len(mb) == 0 || mb[0].Notes != "Hero skyline" {
		t.Fatalf("expected updated media notes, got %+v", mb)
	}

	callTool("editor_delete_clips", map[string]any{"project_id": "ed-1", "clip_ids": []string{cid}, "close_gaps": true})
	if len(stub.projects["ed-1"].Document.Tracks[0].Clips) != 0 {
		t.Fatalf("expected 0 clips after delete")
	}
}

func TestEditorTools_HardeningAndSecurity(t *testing.T) {
	svc, _, cleanup := newTestAgentService(t, 5)
	defer cleanup()

	stub := &stubEditorManager{}
	svc.editor = stub

	wsDir := svc.getWorkspaceDir()
	looksDir := filepath.Join(wsDir, "looks")
	mediaFolder := filepath.Join(wsDir, "footage")
	exportsDir := filepath.Join(wsDir, "exports")
	for _, d := range []string{looksDir, mediaFolder, exportsDir} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	lutFile := filepath.Join(looksDir, "warm.cube")
	clipFile := filepath.Join(wsDir, "clip.mp4")
	if err := os.WriteFile(lutFile, []byte("TITLE \"Warm\"\nLUT_3D_SIZE 2\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(clipFile, []byte("mp4-stub"), 0o600); err != nil {
		t.Fatal(err)
	}
	outsideDir := t.TempDir()
	outsideLUT := filepath.Join(outsideDir, "evil.cube")
	outsideClip := filepath.Join(outsideDir, "outside.mp4")
	_ = os.WriteFile(outsideLUT, []byte("LUT_3D_SIZE 2\n"), 0o600)
	_ = os.WriteFile(outsideClip, []byte("mp4-outside"), 0o600)

	// Configure fakeWorkflow to verify workflow_run_node for tool.editor_analyze and tool.editor_export(overwrite:true).
	wf := &fakeWorkflow{
		specs: []engine.Spec{
			{
				Type:     contracts.NodeTypeEditorAnalyze,
				Provider: "editor",
				Label:    "Analyze Editor Media",
				Inputs:   []engine.Port{{Name: "media_path", Type: engine.PortText}},
				Params: []engine.Param{
					{Name: "mode", Kind: engine.ParamSelect, Options: []string{"beats", "transcript", "scene_tags", "auto_level"}},
					{Name: "engine", Kind: engine.ParamSelect, Options: []string{"auto", "provider", "whisper_cpp"}},
				},
			},
			{
				Type:     contracts.NodeTypeEditorExport,
				Provider: "editor",
				Label:    "Export Video Editor Project",
				Inputs:   []engine.Port{{Name: "project_json", Type: engine.PortText}},
				Params: []engine.Param{
					{Name: "output_dir", Kind: engine.ParamText, Role: engine.ParamRoleOutputDir},
					{Name: "overwrite", Label: "Overwrite existing file", Kind: engine.ParamToggle, Destructive: true},
				},
			},
		},
	}
	svc.workflow = wf

	srv := svc.BuildMCPServer()
	ctx := context.Background()
	serverT, clientT := mcp.NewInMemoryTransports()
	if _, err := srv.Connect(ctx, serverT, nil); err != nil {
		t.Fatal(err)
	}
	session, err := mcp.NewClient(&mcp.Implementation{Name: "test"}, nil).Connect(ctx, clientT, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = session.Close() }()

	callRaw := func(name string, args map[string]any) (*mcp.CallToolResult, map[string]any) {
		t.Helper()
		res, err := session.CallTool(ctx, &mcp.CallToolParams{Name: name, Arguments: args})
		if err != nil {
			t.Fatalf("CallTool(%s): %v", name, err)
		}
		var body map[string]any
		if len(res.Content) > 0 {
			if tc, ok := res.Content[0].(*mcp.TextContent); ok {
				_ = json.Unmarshal([]byte(tc.Text), &body)
			}
		}
		return res, body
	}
	errText := func(res *mcp.CallToolResult) string {
		if len(res.Content) == 0 {
			return ""
		}
		if tc, ok := res.Content[0].(*mcp.TextContent); ok {
			return tc.Text
		}
		return ""
	}

	// 1. Setup project & verify resolved paths in editor_import_media and editor_add_clip.
	_, _ = callRaw("editor_project_create", map[string]any{"title": "Security Cut"})
	blankImpRes, _ := callRaw("editor_import_media", map[string]any{
		"project_id": "ed-1",
		"paths":      []string{"", "   "},
	})
	if !blankImpRes.IsError {
		t.Fatalf("expected blank-only paths in editor_import_media to fail validation rather than resolving WorkspaceDir")
	}
	impRes, _ := callRaw("editor_import_media", map[string]any{
		"project_id": "ed-1",
		"paths":      []string{"", "clip.mp4", "   ", "footage"},
		"folder":     "footage",
	})
	if impRes.IsError {
		t.Fatalf("editor_import_media failed: %s", errText(impRes))
	}
	if len(stub.lastImportPayload.Paths) != 2 {
		t.Fatalf("expected 2 non-blank resolved paths, got %v", stub.lastImportPayload.Paths)
	}
	if stub.lastImportPayload.Paths[0] == "clip.mp4" || !filepath.IsAbs(stub.lastImportPayload.Paths[0]) {
		t.Fatalf("expected resolved absolute file path, got %q", stub.lastImportPayload.Paths[0])
	}
	if stub.lastImportPayload.Paths[1] == "footage" || !filepath.IsAbs(stub.lastImportPayload.Paths[1]) {
		t.Fatalf("expected resolved absolute dir path, got %q", stub.lastImportPayload.Paths[1])
	}
	if stub.lastImportPayload.Folder == "footage" || !filepath.IsAbs(stub.lastImportPayload.Folder) {
		t.Fatalf("expected resolved folder path, got %q", stub.lastImportPayload.Folder)
	}
	folderOnlyRes, _ := callRaw("editor_import_media", map[string]any{
		"project_id": "ed-1",
		"paths":      []string{"", "   "},
		"folder":     "footage",
	})
	if folderOnlyRes.IsError {
		t.Fatalf("editor_import_media with blank paths + folder failed: %s", errText(folderOnlyRes))
	}
	if len(stub.lastImportPayload.Paths) != 0 {
		t.Fatalf("expected blank paths filtered out before policy resolve, got %v", stub.lastImportPayload.Paths)
	}

	addRes, _ := callRaw("editor_add_clip", map[string]any{
		"project_id": "ed-1", "track_id": "v1", "kind": "video", "media_path": "clip.mp4", "name": "C1", "start_ms": 0, "duration_ms": 3000,
	})
	if addRes.IsError {
		t.Fatalf("editor_add_clip failed: %s", errText(addRes))
	}
	cid := stub.projects["ed-1"].Document.Tracks[0].Clips[0].ID
	if got := stub.projects["ed-1"].Document.Tracks[0].Clips[0].MediaPath; got == "clip.mp4" || !filepath.IsAbs(got) {
		t.Fatalf("expected resolved absolute MediaPath in clip, got %q", got)
	}

	// 2. Neutral ColorGrade{} has Contrast: 0, Saturation: 0, LUTIntensity: nil (never 1).
	// Also test .cube ValidateRead + resolved path + ExpectedRevision CAS on grade and transform.
	if resBadLUT, _ := callRaw("editor_set_grade", map[string]any{
		"project_id": "ed-1", "clip_id": cid, "lut_path": outsideLUT,
	}); !resBadLUT.IsError || stub.importLUTCalls != 0 {
		t.Fatalf("expected outside .cube LUT rejected upfront before ImportLUT; isErr=%v importCalls=%d", resBadLUT.IsError, stub.importLUTCalls)
	}
	revBeforeGrade := stub.projects["ed-1"].Document.Revision
	gradeRes, _ := callRaw("editor_set_grade", map[string]any{
		"project_id": "ed-1", "clip_id": cid, "exposure": 0.5, "lut_path": filepath.Join("looks", "warm.cube"), "lut_intensity": 0.6,
	})
	if gradeRes.IsError {
		t.Fatalf("editor_set_grade with .cube failed: %s", errText(gradeRes))
	}
	if stub.lastLUTPath == filepath.Join("looks", "warm.cube") || !filepath.IsAbs(stub.lastLUTPath) {
		t.Fatalf("expected resolved absolute LUTPath passed to ImportLUT, got %q", stub.lastLUTPath)
	}
	if stub.lastExpectedRev != revBeforeGrade {
		t.Fatalf("expected ExpectedRevision=%d on editor_set_grade, got %d", revBeforeGrade, stub.lastExpectedRev)
	}
	g := stub.projects["ed-1"].Document.Tracks[0].Clips[0].Grade
	if g == nil || g.Contrast != 0 || g.Saturation != 0 || g.Exposure != 0.5 || g.LUTIntensity == nil || *g.LUTIntensity != 0.6 {
		t.Fatalf("expected neutral Contrast=0 and Saturation=0 on ColorGrade{}, got %+v", g)
	}
	revBeforeTr := stub.projects["ed-1"].Document.Revision
	trRes, _ := callRaw("editor_set_transform", map[string]any{"project_id": "ed-1", "clip_id": cid, "reset": true})
	if trRes.IsError {
		t.Fatalf("editor_set_transform reset failed: %s", errText(trRes))
	}
	if stub.lastExpectedRev != revBeforeTr {
		t.Fatalf("expected ExpectedRevision=%d on editor_set_transform(reset), got %d", revBeforeTr, stub.lastExpectedRev)
	}

	// 3. Untrusted OutputDir in editor_export must fail upfront BEFORE calling needsApproval.
	svc.SetSkipTrustedApproval(false)
	badExpRes, badExpBody := callRaw("editor_export", map[string]any{
		"project_id": "ed-1",
		"output_dir": outsideDir,
	})
	if !badExpRes.IsError || badExpBody["status"] == "needs_approval" {
		t.Fatalf("expected untrusted output_dir rejected upfront (never needs_approval), isErr=%v body=%v", badExpRes.IsError, badExpBody)
	}
	if strings.Contains(errText(badExpRes), outsideDir) {
		t.Fatalf("error leaked raw host output_dir path: %s", errText(badExpRes))
	}

	// Trusted relative OutputDir + new export flags pass resolved OutputDir and flags cleanly when SkipTrustedApproval=true.
	svc.SetSkipTrustedApproval(true)
	okExpRes, _ := callRaw("editor_export", map[string]any{
		"project_id":       "ed-1",
		"output_dir":       "exports",
		"aspect_ratio":     "4:3",
		"reframe_x":        -0.25,
		"reframe_y":        0.5,
		"use_in_out_range": false,
		"overwrite":        true,
	})
	if okExpRes.IsError {
		t.Fatalf("trusted editor_export failed: %s", errText(okExpRes))
	}
	if stub.lastExportPayload.OutputDir == "exports" || !filepath.IsAbs(stub.lastExportPayload.OutputDir) {
		t.Fatalf("expected resolved OutputDir in export payload, got %q", stub.lastExportPayload.OutputDir)
	}
	if stub.lastExportPayload.AspectRatio != "4:3" || !stub.lastExportPayload.Overwrite || stub.lastExportPayload.UseInOutRange == nil || *stub.lastExportPayload.UseInOutRange {
		t.Fatalf("unexpected export payload fields: %+v", stub.lastExportPayload)
	}

	// 4. Paid editor_analyze_media gating & SkipTrustedApproval behavior.
	svc.SetSkipTrustedApproval(false)
	// whisper_cpp and beats do NOT require approval.
	resLocalSTT, _ := callRaw("editor_analyze_media", map[string]any{"project_id": "ed-1", "media_id": "m1", "action": "transcript", "engine": "whisper_cpp"})
	if resLocalSTT.IsError {
		t.Fatalf("local whisper_cpp analyze failed: %s", errText(resLocalSTT))
	}
	beforeCalls := stub.analyzeCalls
	// scene_tags and provider/auto transcript MUST require approval when SkipTrustedApproval=false.
	_, sceneBody := callRaw("editor_analyze_media", map[string]any{"project_id": "ed-1", "media_id": "m1", "action": "scene_tags"})
	if sceneBody["status"] != "needs_approval" || stub.analyzeCalls != beforeCalls {
		t.Fatalf("expected needs_approval for scene_tags without executing, body=%v calls=%d", sceneBody, stub.analyzeCalls)
	}
	if err := svc.ResolveApproval(ctx, sceneBody["approval_id"].(string), true); err != nil {
		t.Fatalf("ResolveApproval(scene_tags): %v", err)
	}
	if stub.analyzeCalls != beforeCalls+1 {
		t.Fatalf("expected AnalyzeMedia called after approval")
	}

	_, trScriptBody := callRaw("editor_analyze_media", map[string]any{"project_id": "ed-1", "media_id": "m1", "action": "transcript", "engine": "auto"})
	if trScriptBody["status"] != "needs_approval" {
		t.Fatalf("expected needs_approval for auto transcript, got %v", trScriptBody)
	}

	// With SkipTrustedApproval=true, trusted media auto-runs, untrusted media still needs approval.
	svc.SetSkipTrustedApproval(true)
	trustedRes, trustedBody := callRaw("editor_analyze_media", map[string]any{"project_id": "ed-1", "media_id": "m1", "action": "scene_tags"})
	if trustedRes.IsError || trustedBody["status"] == "needs_approval" {
		t.Fatalf("expected trusted media scene_tags to auto-approve, isErr=%v body=%v", trustedRes.IsError, trustedBody)
	}
	projSnap := stub.projects["ed-1"]
	projSnap.Document.MediaBin = append(projSnap.Document.MediaBin, domaineditor.MediaItem{
		ID: "m-outside", Name: "outside.mp4", Kind: domaineditor.ClipVideo, MediaPath: outsideClip,
	})
	stub.projects["ed-1"] = projSnap
	_, untrustedBody := callRaw("editor_analyze_media", map[string]any{"project_id": "ed-1", "media_id": "m-outside", "action": "scene_tags"})
	if untrustedBody["status"] != "needs_approval" {
		t.Fatalf("expected untrusted media scene_tags to still require approval even with SkipTrustedApproval=true, got %v", untrustedBody)
	}

	// Verify restart-safe executeApprovedEditorTool path for editor_analyze_media.
	rawAnalyzeJSON, _ := json.Marshal(contracts.EditorAnalyzeMediaPayload{ProjectID: "ed-1", MediaID: "m1", Mode: "scene_tags"})
	if _, handled, err := svc.executeApprovedEditorTool(ctx, "editor_analyze_media", string(rawAnalyzeJSON)); !handled || err != nil {
		t.Fatalf("executeApprovedEditorTool(editor_analyze_media) handled=%v err=%v", handled, err)
	}

	// 5. Verify workflow_run_node paid analyze & overwrite:true approval gates.
	svc.SetSkipTrustedApproval(false)
	_, wfFreeBody := callRaw("workflow_run_node", map[string]any{
		"type":  contracts.NodeTypeEditorAnalyze,
		"input": map[string]any{"media_path": clipFile, "mode": "transcript", "engine": "whisper_cpp"},
	})
	if wfFreeBody["ok"] != true {
		t.Fatalf("expected workflow tool.editor_analyze(whisper_cpp) free run ok=true, got %v", wfFreeBody)
	}
	_, wfPaidBody := callRaw("workflow_run_node", map[string]any{
		"type":  contracts.NodeTypeEditorAnalyze,
		"input": map[string]any{"media_path": clipFile, "mode": "scene_tags"},
	})
	if wfPaidBody["status"] != "needs_approval" {
		t.Fatalf("expected workflow tool.editor_analyze(scene_tags) needs_approval, got %v", wfPaidBody)
	}
	_, wfSafeExpBody := callRaw("workflow_run_node", map[string]any{
		"type":  contracts.NodeTypeEditorExport,
		"input": map[string]any{"project_json": "{}", "output_dir": "exports", "overwrite": false},
	})
	if wfSafeExpBody["ok"] != true {
		t.Fatalf("expected workflow tool.editor_export(overwrite:false) ok=true, got %v", wfSafeExpBody)
	}
	_, wfOverwriteBody := callRaw("workflow_run_node", map[string]any{
		"type":  contracts.NodeTypeEditorExport,
		"input": map[string]any{"project_json": "{}", "output_dir": "exports", "overwrite": true},
	})
	if wfOverwriteBody["status"] != "needs_approval" {
		t.Fatalf("expected workflow tool.editor_export(overwrite:true) needs_approval, got %v", wfOverwriteBody)
	}

	// 6. Verify wrapped internal error causes/paths never leak across editor MCP tools.
	svc.SetSkipTrustedApproval(true)
	stub.errToReturn = apperr.Wrap(apperr.CodeUnavailable, "safe public message", errors.New("INTERNAL_FFMPEG_STDERR /secret/host/path.mp4"))
	leakChecks := []struct {
		tool string
		args map[string]any
	}{
		{"editor_project_list", map[string]any{}},
		{"editor_project_create", map[string]any{"title": "Fail Project"}},
		{"editor_open_from_studio", map[string]any{"episode_id": "ep-1"}},
		{"editor_get_project", map[string]any{"project_id": "ed-1"}},
		{"editor_import_media", map[string]any{"project_id": "ed-1", "paths": []string{"clip.mp4"}}},
		{"editor_get_frame", map[string]any{"project_id": "ed-1", "time_ms": 0}},
		{"editor_add_clip", map[string]any{"project_id": "ed-1", "track_id": "v1", "kind": "solid", "start_ms": 0, "duration_ms": 1000}},
		{"editor_edit_clip", map[string]any{"project_id": "ed-1", "clip_id": cid, "action": "freeze"}},
		{"editor_split_clip", map[string]any{"project_id": "ed-1", "clip_id": cid, "time_ms": 500}},
		{"editor_delete_clips", map[string]any{"project_id": "ed-1", "clip_ids": []string{cid}}},
		{"editor_manage_track", map[string]any{"project_id": "ed-1", "action": "add", "kind": "video"}},
		{"editor_set_markers_range", map[string]any{"project_id": "ed-1", "action": "clear_in_out"}},
		{"editor_history", map[string]any{"project_id": "ed-1", "action": "undo"}},
		{"editor_export", map[string]any{"project_id": "ed-1"}},
		{"editor_set_grade", map[string]any{"project_id": "ed-1", "clip_id": cid, "exposure": 0.1}},
		{"editor_set_transform", map[string]any{"project_id": "ed-1", "clip_id": cid, "reset": true}},
		{"editor_set_transition_fade", map[string]any{"project_id": "ed-1", "clip_id": cid, "fade_in_ms": 100}},
		{"editor_set_speed", map[string]any{"project_id": "ed-1", "clip_id": cid}},
		{"editor_analyze_media", map[string]any{"project_id": "ed-1", "media_id": "m1", "action": "beats"}},
		{"editor_manage_captions", map[string]any{"project_id": "ed-1"}},
		{"editor_search_and_note_media", map[string]any{"project_id": "ed-1", "query": "test"}},
		{"editor_manage_folders", map[string]any{"project_id": "ed-1", "action": "add", "folder_name": "B-Roll"}},
	}
	for _, tc := range leakChecks {
		res, _ := callRaw(tc.tool, tc.args)
		txt := errText(res)
		if !res.IsError {
			t.Fatalf("%s: expected error when stub fails", tc.tool)
		}
		if strings.Contains(txt, "INTERNAL_FFMPEG_STDERR") || strings.Contains(txt, "/secret/host/path.mp4") {
			t.Fatalf("%s leaked internal error cause: %s", tc.tool, txt)
		}
		if !strings.Contains(txt, "safe public message") {
			t.Fatalf("%s expected sanitized public message, got: %s", tc.tool, txt)
		}
	}
}

type realEditorAgentAdapter struct {
	svc *editorsvc.Service
}

func (a *realEditorAgentAdapter) ListProjects(ctx context.Context) ([]domaineditor.ProjectRecord, error) {
	return a.svc.ListProjects(ctx)
}

func (a *realEditorAgentAdapter) CreateProject(ctx context.Context, p contracts.EditorProjectCreatePayload) (contracts.EditorProjectSnapshot, error) {
	snap, err := a.svc.CreateProject(ctx, editorsvc.CreateProjectParams{
		Title:           p.Title,
		Slug:            p.Slug,
		Width:           p.Width,
		Height:          p.Height,
		FPS:             p.FPS,
		StudioProjectID: p.StudioProjectID,
		StudioEpisodeID: p.StudioEpisodeID,
	})
	if err != nil {
		return contracts.EditorProjectSnapshot{}, err
	}
	return snap.ToContract(), nil
}

func (a *realEditorAgentAdapter) OpenFromStudioEpisode(ctx context.Context, episodeID string) (contracts.EditorProjectSnapshot, error) {
	snap, err := a.svc.OpenFromStudioEpisode(ctx, episodeID)
	if err != nil {
		return contracts.EditorProjectSnapshot{}, err
	}
	return snap.ToContract(), nil
}

func (a *realEditorAgentAdapter) GetProject(ctx context.Context, idOrSlug string) (contracts.EditorProjectSnapshot, error) {
	snap, err := a.svc.GetProject(ctx, idOrSlug)
	if err != nil {
		return contracts.EditorProjectSnapshot{}, err
	}
	return snap.ToContract(), nil
}

func (a *realEditorAgentAdapter) ImportMedia(ctx context.Context, p contracts.EditorImportMediaPayload) (contracts.EditorImportMediaResult, error) {
	snap, added, err := a.svc.ImportMedia(ctx, editorsvc.ImportMediaParams{
		ProjectID: p.ProjectID,
		Paths:     p.Paths,
		AssetIDs:  p.AssetIDs,
		Folder:    p.Folder,
	})
	if err != nil {
		return contracts.EditorImportMediaResult{}, err
	}
	return contracts.EditorImportMediaResult{
		Snapshot: snap.ToContract(),
		Added:    added,
	}, nil
}

func (a *realEditorAgentAdapter) ExtractFrameBytes(ctx context.Context, p contracts.EditorExtractFramePayload) ([]byte, string, int64, error) {
	res, err := a.svc.ExtractFrame(ctx, editorsvc.ExtractFrameParams{
		ProjectID:    p.ProjectID,
		TimeMs:       p.TimeMs,
		ClipID:       p.ClipID,
		ContactSheet: p.ContactSheet,
	})
	if err != nil {
		return nil, "", 0, err
	}
	return res.JPEGBytes, res.FilePath, res.TimeMs, nil
}

func (a *realEditorAgentAdapter) ApplyOperations(ctx context.Context, p contracts.EditorApplyOpsPayload) (contracts.EditorProjectSnapshot, error) {
	snap, err := a.svc.ApplyOperations(ctx, editorsvc.ApplyOpsParams{
		ProjectID:        p.ProjectID,
		ExpectedRevision: p.ExpectedRevision,
		Origin:           p.Origin,
		Label:            p.Label,
		Ops:              p.Ops,
	})
	if err != nil {
		return contracts.EditorProjectSnapshot{}, err
	}
	return snap.ToContract(), nil
}

func (a *realEditorAgentAdapter) Undo(ctx context.Context, projectID string, origin domaineditor.EditOrigin) (contracts.EditorProjectSnapshot, error) {
	snap, err := a.svc.Undo(ctx, projectID, origin)
	if err != nil {
		return contracts.EditorProjectSnapshot{}, err
	}
	return snap.ToContract(), nil
}

func (a *realEditorAgentAdapter) Redo(ctx context.Context, projectID string, origin domaineditor.EditOrigin) (contracts.EditorProjectSnapshot, error) {
	snap, err := a.svc.Redo(ctx, projectID, origin)
	if err != nil {
		return contracts.EditorProjectSnapshot{}, err
	}
	return snap.ToContract(), nil
}

func (a *realEditorAgentAdapter) ExportProject(ctx context.Context, p contracts.EditorExportPayload) (contracts.EditorExportOutput, error) {
	return a.svc.ExportProject(ctx, editorsvc.ExportProjectParams{
		ProjectID:      p.ProjectID,
		OutputDir:      p.OutputDir,
		OutputName:     p.OutputName,
		Format:         string(p.Format),
		Upscale:        string(p.Upscale),
		Encoder:        string(p.Encoder),
		Quality:        string(p.Quality),
		Resolution:     p.Resolution,
		FPS:            p.FPS,
		InPointMs:      p.InPointMs,
		OutPointMs:     p.OutPointMs,
		UseInOutRange:  p.UseInOutRange,
		Overwrite:      p.Overwrite,
		LoudnessTarget: p.LoudnessTarget,
		AspectRatio:    p.AspectRatio,
		ReframeX:       p.ReframeX,
		ReframeY:       p.ReframeY,
	})
}

func (a *realEditorAgentAdapter) ImportLUT(ctx context.Context, projectID, filePath string) (contracts.EditorImportLUTResult, error) {
	return a.svc.ImportLUT(ctx, projectID, filePath)
}

func (a *realEditorAgentAdapter) AutoLevelClips(ctx context.Context, p contracts.EditorAutoLevelPayload) (contracts.EditorAutoLevelResult, error) {
	return a.svc.AutoLevelClipsWithOrigin(ctx, p, domaineditor.OriginAgent)
}

func (a *realEditorAgentAdapter) AnalyzeMedia(ctx context.Context, p contracts.EditorAnalyzeMediaPayload) (contracts.EditorAnalyzeMediaResult, error) {
	return a.svc.AnalyzeMediaWithOrigin(ctx, p, domaineditor.OriginAgent)
}

func (a *realEditorAgentAdapter) GetProjectAnalysis(ctx context.Context, projectID, mediaID string) (contracts.EditorGetAnalysisResult, error) {
	return a.svc.GetProjectAnalysis(ctx, projectID, mediaID)
}

func (a *realEditorAgentAdapter) SearchProjectMedia(ctx context.Context, projectID, query string) (contracts.EditorSearchMediaResult, error) {
	return a.svc.SearchProjectMedia(ctx, projectID, query)
}

func (a *realEditorAgentAdapter) CutToBeat(ctx context.Context, p contracts.EditorCutToBeatPayload) (contracts.EditorProjectSnapshot, error) {
	snap, err := a.svc.CutToBeatWithOrigin(ctx, p, domaineditor.OriginAgent)
	if err != nil {
		return contracts.EditorProjectSnapshot{}, err
	}
	return snap.ToContract(), nil
}

type realEditorWorkflowStub struct {
	exportCalls  int
	analyzeCalls int
	failErr      error
}

func (w *realEditorWorkflowStub) RunNode(_ context.Context, nodeType string, input json.RawMessage) (any, error) {
	if w.failErr != nil {
		return nil, w.failErr
	}
	switch nodeType {
	case contracts.NodeTypeEditorExport:
		w.exportCalls++
		return contracts.EditorExportOutput{
			OutputPath:  "exports/out.mp4",
			DurationMs:  2000,
			DurationSec: 2,
			Width:       1280,
			Height:      720,
			FPS:         30,
			EncoderUsed: "libx264",
		}, nil
	case contracts.NodeTypeEditorAnalyze:
		w.analyzeCalls++
		var in contracts.EditorAnalyzeInput
		_ = json.Unmarshal(input, &in)
		switch in.Mode {
		case "beats":
			return contracts.EditorAnalyzeOutput{
				Mode:  "beats",
				Beats: &domaineditor.MediaBeatsAnalysis{BPM: 120, Confidence: 0.9, DurationMs: 2000, BeatsMs: []int64{500, 1000, 1500}},
			}, nil
		case "scene_tags":
			return contracts.EditorAnalyzeOutput{
				Mode:      "scene_tags",
				SceneTags: []string{"city", "neon"},
				Notes:     "City skyline.",
			}, nil
		case "transcript":
			return contracts.EditorAnalyzeOutput{
				Mode:       "transcript",
				Transcript: &domaineditor.MediaTranscriptAnalysis{Language: "en", Engine: "openai", Text: "Hello"},
			}, nil
		default:
			lufs := -16.0
			return contracts.EditorAnalyzeOutput{Mode: in.Mode, IntegratedLUFS: &lufs}, nil
		}
	default:
		return nil, fmt.Errorf("unexpected node %s", nodeType)
	}
}

func TestEditorTools_RealServiceAndAccessPolicyIntegration(t *testing.T) {
	svc, _, cleanup := newTestAgentService(t, 5)
	defer cleanup()

	wsDir := svc.getWorkspaceDir()
	editorDir := filepath.Join(wsDir, "editor")
	exportsDir := filepath.Join(wsDir, "exports")
	looksDir := filepath.Join(wsDir, "looks")
	for _, d := range []string{editorDir, exportsDir, looksDir} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	audFile := filepath.Join(wsDir, "voice.wav")
	lutFile := filepath.Join(looksDir, "neutral_test.cube")
	_ = os.WriteFile(audFile, []byte("wav"), 0o600)
	_ = os.WriteFile(lutFile, []byte("TITLE \"Neutral\"\nLUT_3D_SIZE 2\n0 0 0\n1 0 0\n0 1 0\n1 1 0\n0 0 1\n1 0 1\n0 1 1\n1 1 1\n"), 0o600)

	outsideDir := t.TempDir()

	db, err := sqlite.Open(context.Background(), sqlite.Options{
		Path:          filepath.Join(t.TempDir(), "real_ed.db"),
		BackupDir:     filepath.Join(t.TempDir(), "backups"),
		BackupsToKeep: 1,
		BusyTimeout:   time.Second,
		Logger:        slog.New(slog.DiscardHandler),
	})
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	wfStub := &realEditorWorkflowStub{}
	edSvc, err := editorsvc.New(editorsvc.Options{
		Repo:         sqlite.NewEditorRepository(db),
		WorkspaceDir: wsDir,
		EditorDir:    editorDir,
		StudioConfig: config.ResolveStudioConfig(config.StudioConfig{}),
		Workflow:     wfStub,
		Signer:       security.NewTicketSigner([]byte("01234567890123456789012345678901")),
		FileGuard:    svc.CheckTrustedFile,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer edSvc.Close()
	svc.editor = &realEditorAgentAdapter{svc: edSvc}

	srv := svc.BuildMCPServer()
	ctx := context.Background()
	serverT, clientT := mcp.NewInMemoryTransports()
	if _, err := srv.Connect(ctx, serverT, nil); err != nil {
		t.Fatal(err)
	}
	session, err := mcp.NewClient(&mcp.Implementation{Name: "test"}, nil).Connect(ctx, clientT, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = session.Close() }()

	callRaw := func(name string, args map[string]any) (*mcp.CallToolResult, map[string]any) {
		t.Helper()
		res, cErr := session.CallTool(ctx, &mcp.CallToolParams{Name: name, Arguments: args})
		if cErr != nil {
			t.Fatalf("CallTool(%s): %v", name, cErr)
		}
		var body map[string]any
		if len(res.Content) > 0 {
			if tc, ok := res.Content[0].(*mcp.TextContent); ok {
				_ = json.Unmarshal([]byte(tc.Text), &body)
			}
		}
		return res, body
	}

	// Create real project, import media, add solid clip via MCP tools.
	createRes, projBody := callRaw("editor_project_create", map[string]any{"title": "Real Editor MCP"})
	if createRes.IsError || projBody == nil {
		t.Fatalf("editor_project_create failed: res=%+v body=%v", createRes, projBody)
	}
	pid := projBody["project_id"].(string)

	impRes, impBody := callRaw("editor_import_media", map[string]any{"project_id": pid, "paths": []string{"voice.wav"}})
	if impRes.IsError || impBody == nil {
		t.Fatalf("editor_import_media failed: res=%+v body=%v", impRes, impBody)
	}
	addedArr := impBody["added"].([]any)
	mediaID := addedArr[0].(map[string]any)["id"].(string)

	callRaw("editor_add_clip", map[string]any{
		"project_id": pid, "track_id": "v1", "kind": "solid", "name": "Solid BG", "start_ms": 0, "duration_ms": 2000, "solid_color": "#112233",
	})
	snapAfterAdd, err := edSvc.GetProject(ctx, pid)
	if err != nil {
		t.Fatal(err)
	}
	cid := snapAfterAdd.Document.Tracks[0].Clips[0].ID

	// 1. editor_set_grade neutral defaults: setting exposure alone preserves 0 contrast/saturation/temp/tint and nil LUTIntensity;
	// explicit lut_intensity=0 is preserved as explicit 0.0 (not coerced to 1.0).
	callRaw("editor_set_grade", map[string]any{
		"project_id": pid, "clip_id": cid, "exposure": 0.35,
	})
	snapGrade, err := edSvc.GetProject(ctx, pid)
	if err != nil {
		t.Fatal(err)
	}
	g := snapGrade.Document.Tracks[0].Clips[0].Grade
	if g == nil || g.Exposure != 0.35 || g.Contrast != 0 || g.Saturation != 0 || g.Temperature != 0 || g.Tint != 0 || g.LUTIntensity != nil {
		t.Fatalf("expected neutral defaults for omitted grade fields, got %+v", g)
	}
	callRaw("editor_set_grade", map[string]any{
		"project_id": pid, "clip_id": cid, "lut_path": "looks/neutral_test.cube", "lut_intensity": 0.0,
	})
	snapLUT0, _ := edSvc.GetProject(ctx, pid)
	g0 := snapLUT0.Document.Tracks[0].Clips[0].Grade
	if g0 == nil || g0.LUTPath == "" || g0.LUTIntensity == nil || *g0.LUTIntensity != 0.0 {
		t.Fatalf("expected explicit LUTIntensity=0.0 preserved cleanly, got %+v", g0)
	}

	// 1b. Persistent folders + folder assignment + keyframes persist via real Service.
	if fRes, _ := callRaw("editor_manage_folders", map[string]any{
		"project_id": pid, "action": "add", "folder_name": "Voiceovers",
	}); fRes.IsError {
		t.Fatalf("real service editor_manage_folders(add) failed: %+v", fRes)
	}
	if aRes, _ := callRaw("editor_search_and_note_media", map[string]any{
		"project_id": pid, "media_id": mediaID, "folder": "Voiceovers",
	}); aRes.IsError {
		t.Fatalf("real service editor_search_and_note_media(folder) failed: %+v", aRes)
	}
	if kRes, _ := callRaw("editor_edit_clip", map[string]any{
		"project_id": pid, "clip_id": cid, "action": "set_keyframes",
		"keyframes": []map[string]any{{
			"property": "opacity",
			"points":   []map[string]any{{"time_ms": 0, "value": 0.25}, {"time_ms": 2000, "value": 1.0}},
		}},
	}); kRes.IsError {
		t.Fatalf("real service editor_edit_clip(set_keyframes) failed: %+v", kRes)
	}
	snapReal, err := edSvc.GetProject(ctx, pid)
	if err != nil {
		t.Fatal(err)
	}
	if len(snapReal.Document.MediaFolders) != 1 || snapReal.Document.MediaFolders[0] != "Voiceovers" {
		t.Fatalf("expected persisted MediaFolders=[Voiceovers], got %+v", snapReal.Document.MediaFolders)
	}
	if snapReal.Document.MediaBin[0].Folder != "Voiceovers" {
		t.Fatalf("expected persisted MediaBin folder Voiceovers, got %q", snapReal.Document.MediaBin[0].Folder)
	}
	if len(snapReal.Document.Tracks[0].Clips[0].Keyframes) != 1 {
		t.Fatalf("expected persisted clip keyframes, got %+v", snapReal.Document.Tracks[0].Clips[0].Keyframes)
	}

	// 2. editor_analyze_media free mode ("beats") executes without approval; paid modes ("scene_tags", "transcript" openai) require approval when SkipTrustedApproval=false.
	svc.SetSkipTrustedApproval(false)
	freeRes, freeBody := callRaw("editor_analyze_media", map[string]any{
		"project_id": pid, "media_id": mediaID, "action": "beats",
	})
	if freeRes.IsError || freeBody["status"] == "needs_approval" {
		t.Fatalf("expected free beats mode to run without approval, got err=%v body=%v", freeRes.IsError, freeBody)
	}

	_, paidBody := callRaw("editor_analyze_media", map[string]any{
		"project_id": pid, "media_id": mediaID, "action": "scene_tags",
	})
	if paidBody["status"] != "needs_approval" {
		t.Fatalf("expected paid scene_tags mode to require approval, got %v", paidBody)
	}
	if err := svc.ResolveApproval(ctx, paidBody["approval_id"].(string), true); err != nil {
		t.Fatalf("approve scene_tags: %v", err)
	}
	_, txPaidBody := callRaw("editor_analyze_media", map[string]any{
		"project_id": pid, "media_id": mediaID, "action": "transcript", "engine": "openai",
	})
	if txPaidBody["status"] != "needs_approval" {
		t.Fatalf("expected paid cloud transcript mode to require approval, got %v", txPaidBody)
	}

	// 3. editor_export: approval deny blocks execution; untrusted output_dir fails FileGuard; SkipTrustedApproval=true allows trusted exports/.
	expRes, expBody := callRaw("editor_export", map[string]any{
		"project_id": pid, "output_dir": "exports", "output_name": "denied.mp4",
	})
	if expRes.IsError || expBody["status"] != "needs_approval" {
		t.Fatalf("expected needs_approval on editor_export, got err=%v body=%v", expRes.IsError, expBody)
	}
	if err := svc.ResolveApproval(ctx, expBody["approval_id"].(string), false); err != nil {
		t.Fatalf("deny approval: %v", err)
	}
	if wfStub.exportCalls != 0 {
		t.Fatalf("expected 0 export calls when approval denied, got %d", wfStub.exportCalls)
	}

	svc.SetSkipTrustedApproval(true)
	untrustedRes, _ := callRaw("editor_export", map[string]any{
		"project_id": pid, "output_dir": outsideDir, "output_name": "evil.mp4",
	})
	if !untrustedRes.IsError || wfStub.exportCalls != 0 {
		t.Fatalf("expected AccessPolicy/FileGuard rejection for outside output_dir, got res=%+v calls=%d", untrustedRes, wfStub.exportCalls)
	}

	trustedRes, _ := callRaw("editor_export", map[string]any{
		"project_id": pid, "output_dir": "exports", "output_name": "ok.mp4",
	})
	if trustedRes.IsError || wfStub.exportCalls != 1 {
		t.Fatalf("expected SkipTrustedApproval=true trusted export to run once, got err=%v calls=%d", trustedRes.IsError, wfStub.exportCalls)
	}

	// 4. Safe error redaction through real Service + AccessPolicy error path.
	wfStub.failErr = apperr.Wrap(apperr.CodeInternal, "export execution error", errors.New("SECRET_UNREDACTED /root/.ssh/id_ed25519"))
	failRes, _ := callRaw("editor_export", map[string]any{
		"project_id": pid, "output_dir": "exports", "output_name": "fail.mp4",
	})
	if !failRes.IsError {
		t.Fatal("expected error from failing workflow node")
	}
	failTxt := failRes.Content[0].(*mcp.TextContent).Text
	if strings.Contains(failTxt, "SECRET_UNREDACTED") || strings.Contains(failTxt, "/root/.ssh/id_ed25519") {
		t.Fatalf("MCP editor error leaked wrapped internal path/secret: %s", failTxt)
	}
}

func TestEditorTools_KeyframesRollEditAndMediaFolders(t *testing.T) {
	svc, _, cleanup := newTestAgentService(t, 5)
	defer cleanup()
	stub := &stubEditorManager{}
	svc.editor = stub

	srv := svc.BuildMCPServer()
	ctx := context.Background()
	serverT, clientT := mcp.NewInMemoryTransports()
	if _, err := srv.Connect(ctx, serverT, nil); err != nil {
		t.Fatal(err)
	}
	session, err := mcp.NewClient(&mcp.Implementation{Name: "test"}, nil).Connect(ctx, clientT, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = session.Close() }()

	callRaw := func(name string, args map[string]any) (*mcp.CallToolResult, map[string]any) {
		t.Helper()
		res, cErr := session.CallTool(ctx, &mcp.CallToolParams{Name: name, Arguments: args})
		if cErr != nil {
			t.Fatalf("CallTool(%s): %v", name, cErr)
		}
		var body map[string]any
		if len(res.Content) > 0 {
			if tc, ok := res.Content[0].(*mcp.TextContent); ok {
				_ = json.Unmarshal([]byte(tc.Text), &body)
			}
		}
		return res, body
	}
	callOK := func(name string, args map[string]any) map[string]any {
		t.Helper()
		res, body := callRaw(name, args)
		if res.IsError {
			t.Fatalf("CallTool(%s) returned unexpected error: %+v", name, res.Content)
		}
		return body
	}

	callOK("editor_project_create", map[string]any{"title": "Keyframes Roll Folders"})
	callOK("editor_import_media", map[string]any{"project_id": "ed-1", "paths": []string{"clip.mp4"}})
	callOK("editor_add_clip", map[string]any{
		"project_id": "ed-1", "track_id": "v1", "kind": "solid", "name": "Left", "start_ms": 0, "duration_ms": 2000, "solid_color": "#111111",
	})
	callOK("editor_add_clip", map[string]any{
		"project_id": "ed-1", "track_id": "v1", "kind": "solid", "name": "Right", "start_ms": 2000, "duration_ms": 2000, "solid_color": "#222222",
	})
	callOK("editor_add_clip", map[string]any{
		"project_id": "ed-1", "track_id": "v1", "kind": "text", "name": "Title", "start_ms": 5000, "duration_ms": 2000, "text": "Hello",
	})

	leftID := stub.projects["ed-1"].Document.Tracks[0].Clips[0].ID
	rightID := stub.projects["ed-1"].Document.Tracks[0].Clips[1].ID
	textID := stub.projects["ed-1"].Document.Tracks[0].Clips[2].ID

	// 1. Keyframes: validation + single set_keyframes + batch set_keyframes + clear_keyframes + undo.
	if emptyKFRes, _ := callRaw("editor_edit_clip", map[string]any{
		"project_id": "ed-1", "clip_id": leftID, "action": "set_keyframes",
	}); !emptyKFRes.IsError {
		t.Fatalf("expected set_keyframes without keyframes or clear_keyframes to fail")
	}
	if badKindKFRes, _ := callRaw("editor_edit_clip", map[string]any{
		"project_id": "ed-1", "clip_id": textID, "action": "set_keyframes",
		"keyframes": []map[string]any{{"property": "scale", "points": []map[string]any{{"time_ms": 0, "value": 1.2}}}},
	}); !badKindKFRes.IsError {
		t.Fatalf("expected scale keyframes on text clip to fail validation")
	}

	callOK("editor_edit_clip", map[string]any{
		"project_id": "ed-1",
		"clip_id":    leftID,
		"action":     "set_keyframes",
		"keyframes": []map[string]any{
			{
				"property": "opacity",
				"points": []map[string]any{
					{"time_ms": 0, "value": 0.0, "easing": "ease_in_out"},
					{"time_ms": 2000, "value": 1.0, "easing": "linear"},
				},
			},
			{
				"property": "scale",
				"points": []map[string]any{
					{"time_ms": 0, "value": 1.0, "easing": "ease_out"},
					{"time_ms": 2000, "value": 1.5, "easing": "hold"},
				},
			},
		},
	})
	leftClip := stub.projects["ed-1"].Document.Tracks[0].Clips[0]
	if len(leftClip.Keyframes) != 2 || leftClip.Keyframes[0].Property != domaineditor.KeyframeOpacity || leftClip.Keyframes[1].Property != domaineditor.KeyframeScale {
		t.Fatalf("expected sorted opacity & scale keyframes on left clip, got %+v", leftClip.Keyframes)
	}

	// Batch set_keyframes across both solid clips, then clear_keyframes on both, then undo.
	callOK("editor_edit_clip", map[string]any{
		"project_id": "ed-1",
		"clip_ids":   []string{leftID, rightID},
		"action":     "set_keyframes",
		"keyframes": []map[string]any{
			{
				"property": "opacity",
				"points": []map[string]any{
					{"time_ms": 0, "value": 0.2, "easing": "linear"},
					{"time_ms": 2000, "value": 1.0, "easing": "linear"},
				},
			},
		},
	})
	for i := 0; i < 2; i++ {
		kfs := stub.projects["ed-1"].Document.Tracks[0].Clips[i].Keyframes
		if len(kfs) != 1 || kfs[0].Property != domaineditor.KeyframeOpacity || kfs[0].Points[0].Value != 0.2 {
			t.Fatalf("expected batch opacity keyframes on clip %d, got %+v", i, kfs)
		}
	}

	callOK("editor_edit_clip", map[string]any{
		"project_id":      "ed-1",
		"clip_ids":        []string{leftID, rightID},
		"action":          "set_keyframes",
		"clear_keyframes": true,
	})
	for i := 0; i < 2; i++ {
		if len(stub.projects["ed-1"].Document.Tracks[0].Clips[i].Keyframes) != 0 {
			t.Fatalf("expected keyframes cleared on clip %d", i)
		}
	}

	// Undo clear_keyframes restores batch opacity keyframes on both clips.
	callOK("editor_history", map[string]any{"project_id": "ed-1", "action": "undo"})
	for i := 0; i < 2; i++ {
		if len(stub.projects["ed-1"].Document.Tracks[0].Clips[i].Keyframes) != 1 {
			t.Fatalf("expected undo to restore keyframes on clip %d", i)
		}
	}

	// 2. Roll Edit: validation + adjacent roll_edit without clip_id + keyframe shift + linked pair sync.
	if badRoll, _ := callRaw("editor_edit_clip", map[string]any{
		"project_id": "ed-1", "action": "roll_edit", "left_clip_id": leftID, "delta_ms": 200,
	}); !badRoll.IsError {
		t.Fatalf("expected roll_edit missing right_clip_id to fail")
	}
	if noDeltaRoll, _ := callRaw("editor_edit_clip", map[string]any{
		"project_id": "ed-1", "action": "roll_edit", "left_clip_id": leftID, "right_clip_id": rightID,
	}); !noDeltaRoll.IsError {
		t.Fatalf("expected roll_edit missing delta_ms to fail")
	}
	if nonAdjRoll, _ := callRaw("editor_edit_clip", map[string]any{
		"project_id": "ed-1", "action": "roll_edit", "left_clip_id": rightID, "right_clip_id": textID, "delta_ms": 100,
	}); !nonAdjRoll.IsError {
		t.Fatalf("expected roll_edit on non-adjacent clips to fail")
	}

	callOK("editor_edit_clip", map[string]any{
		"project_id":    "ed-1",
		"action":        "roll_edit",
		"left_clip_id":  leftID,
		"right_clip_id": rightID,
		"delta_ms":      500,
		"keep_linked":   true,
	})
	rolledLeft := stub.projects["ed-1"].Document.Tracks[0].Clips[0]
	rolledRight := stub.projects["ed-1"].Document.Tracks[0].Clips[1]
	if rolledLeft.DurationMs != 2500 || rolledRight.StartMs != 2500 || rolledRight.DurationMs != 1500 {
		t.Fatalf("expected roll_edit +500ms => left dur 2500, right [2500..4000], got left=%+v right=%+v", rolledLeft, rolledRight)
	}
	// Right clip started at 2000 with opacity 0.2@0 -> 1.0@2000; trimming 500ms off head shifts t=0 to 0.4.
	if val := domaineditor.EvaluateKeyframeTrack(rolledRight.Keyframes[0], 0, -1); val < 0.399 || val > 0.401 {
		t.Fatalf("expected rolled right clip keyframe at t=0 == 0.4, got %v", val)
	}

	// Negative delta rolls cut point left.
	callOK("editor_edit_clip", map[string]any{
		"project_id":    "ed-1",
		"action":        "roll_edit",
		"left_clip_id":  leftID,
		"right_clip_id": rightID,
		"delta_ms":      -300,
	})
	rolledLeft = stub.projects["ed-1"].Document.Tracks[0].Clips[0]
	rolledRight = stub.projects["ed-1"].Document.Tracks[0].Clips[1]
	if rolledLeft.DurationMs != 2200 || rolledRight.StartMs != 2200 || rolledRight.DurationMs != 1800 {
		t.Fatalf("expected roll_edit -300ms => left dur 2200, right [2200..4000], got left=%+v right=%+v", rolledLeft, rolledRight)
	}

	// Linked V+A roll_edit sync test.
	proj := stub.projects["ed-1"]
	proj.Document.Tracks[0].Clips = []domaineditor.Clip{
		{ID: "vl", TrackID: "v1", Kind: domaineditor.ClipVideo, MediaPath: "clip.mp4", Name: "VL", StartMs: 0, DurationMs: 2000, SourceDurMs: 5000, LinkID: "lk1"},
		{ID: "vr", TrackID: "v1", Kind: domaineditor.ClipVideo, MediaPath: "clip.mp4", Name: "VR", StartMs: 2000, DurationMs: 2000, SourceStartMs: 500, SourceDurMs: 5000, LinkID: "lk2"},
	}
	proj.Document.Tracks[1].Clips = []domaineditor.Clip{
		{ID: "al", TrackID: "a1", Kind: domaineditor.ClipAudio, MediaPath: "clip.mp4", Name: "AL", StartMs: 0, DurationMs: 2000, SourceDurMs: 5000, LinkID: "lk1"},
		{ID: "ar", TrackID: "a1", Kind: domaineditor.ClipAudio, MediaPath: "clip.mp4", Name: "AR", StartMs: 2000, DurationMs: 2000, SourceStartMs: 500, SourceDurMs: 5000, LinkID: "lk2"},
	}
	stub.projects["ed-1"] = proj
	callOK("editor_edit_clip", map[string]any{
		"project_id":    "ed-1",
		"action":        "roll_edit",
		"left_clip_id":  "vl",
		"right_clip_id": "vr",
		"delta_ms":      250,
		"keep_linked":   true,
	})
	if al, ar := stub.projects["ed-1"].Document.Tracks[1].Clips[0], stub.projects["ed-1"].Document.Tracks[1].Clips[1]; al.DurationMs != 2250 || ar.StartMs != 2250 || ar.DurationMs != 1750 {
		t.Fatalf("expected linked audio pair to roll in sync, got al=%+v ar=%+v", al, ar)
	}

	// 3. Persistent Media Folders: validation + add + assign via editor_search_and_note_media + rename + delete + compactEditorSnapshot.
	for _, bad := range []map[string]any{
		{"project_id": "ed-1", "action": "add", "folder_name": "   "},
		{"project_id": "ed-1", "action": "rename", "folder_name": "B-Roll", "new_folder_name": ""},
		{"project_id": "ed-1", "action": "delete", "folder_name": ""},
		{"project_id": "ed-1", "action": "invalid", "folder_name": "B-Roll"},
	} {
		if res, _ := callRaw("editor_manage_folders", bad); !res.IsError {
			t.Fatalf("expected error for invalid editor_manage_folders args %+v", bad)
		}
	}

	addBody := callOK("editor_manage_folders", map[string]any{
		"project_id": "ed-1", "action": "add", "folder_name": "B-Roll",
	})
	callOK("editor_manage_folders", map[string]any{
		"project_id": "ed-1", "action": "add", "folder_name": "Selects",
	})
	foldersRaw, ok := addBody["media_folders"].([]any)
	if !ok || len(foldersRaw) != 1 || foldersRaw[0] != "B-Roll" {
		t.Fatalf("expected compact snapshot media_folders=[B-Roll], got %#v", addBody["media_folders"])
	}

	assignBody := callOK("editor_search_and_note_media", map[string]any{
		"project_id": "ed-1", "media_id": "m1", "folder": "B-Roll",
	})
	if stub.projects["ed-1"].Document.MediaBin[0].Folder != "B-Roll" {
		t.Fatalf("expected m1 assigned to B-Roll, got %q", stub.projects["ed-1"].Document.MediaBin[0].Folder)
	}
	if _, hasFolders := assignBody["media_folders"]; !hasFolders {
		t.Fatalf("expected compactEditorSnapshot to expose media_folders")
	}

	renameBody := callOK("editor_manage_folders", map[string]any{
		"project_id": "ed-1", "action": "rename", "folder_name": "B-Roll", "new_folder_name": "Hero Shots",
	})
	if got := stub.projects["ed-1"].Document.MediaBin[0].Folder; got != "Hero Shots" {
		t.Fatalf("expected m1 folder updated to Hero Shots on rename, got %q", got)
	}
	if fList, ok := renameBody["media_folders"].([]any); !ok || len(fList) != 2 || fList[0] != "Hero Shots" || fList[1] != "Selects" {
		t.Fatalf("expected sorted media_folders [Hero Shots, Selects], got %#v", renameBody["media_folders"])
	}

	delBody := callOK("editor_manage_folders", map[string]any{
		"project_id": "ed-1", "action": "delete", "folder_name": "Hero Shots",
	})
	if got := stub.projects["ed-1"].Document.MediaBin[0].Folder; got != "" {
		t.Fatalf("expected m1 unfiled after folder delete, got %q", got)
	}
	if fList, ok := delBody["media_folders"].([]any); !ok || len(fList) != 1 || fList[0] != "Selects" {
		t.Fatalf("expected media_folders=[Selects] after delete, got %#v", delBody["media_folders"])
	}

	// editor_get_project also returns media_folders.
	getBody := callOK("editor_get_project", map[string]any{"project_id": "ed-1"})
	if fList, ok := getBody["media_folders"].([]any); !ok || len(fList) != 1 || fList[0] != "Selects" {
		t.Fatalf("expected editor_get_project media_folders=[Selects], got %#v", getBody["media_folders"])
	}
}
