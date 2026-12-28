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

	"app/internal/contracts"
	"app/internal/engine"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func newUITestService(t *testing.T, onCmd func(*Service, contracts.AgentUICommandEvent)) (*Service, string, string) {
	t.Helper()
	base := t.TempDir()
	wsDir := filepath.Join(base, "ws")
	mediaDir := filepath.Join(base, "media")
	for _, d := range []string{wsDir, mediaDir} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatalf("mkdir %s: %v", d, err)
		}
	}

	var svc *Service
	var err error
	svc, err = New(Options{
		Repo:              &fakeRepo{},
		DataDir:           filepath.Join(base, "data"),
		WorkspaceDir:      wsDir,
		MediaDir:          mediaDir,
		ProfilesDir:       filepath.Join(base, "profiles"),
		CustomizationsDir: filepath.Join(base, "customizations"),
		Logger:            slog.New(slog.DiscardHandler),
		Workflow: &fakeWorkflow{
			specs: []engine.Spec{
				{
					Type:        contracts.NodeTypeWatermarkRemover,
					Label:       "Watermark Remover",
					Description: "Remove watermark from images",
					Inputs:      []engine.Port{{Name: "inputs", Type: "image", Multiple: true}},
					Params: []engine.Param{
						{Name: "inplace", Label: "Overwrite original file", Kind: engine.ParamToggle, Default: "false", Destructive: true},
						{Name: "output_dir", Label: "Output directory", Kind: engine.ParamText, Role: engine.ParamRoleOutputDir},
						{Name: "workers", Label: "Workers", Kind: engine.ParamInteger, Min: 0, Max: 64, Default: "0"},
						{Name: "corner", Label: "Corner", Kind: engine.ParamSelect, Options: []string{"bottom-right", "top-left"}, Default: "bottom-right"},
					},
				},
				{
					Type:        contracts.NodeTypeImageGenerate,
					Label:       "Image Generate",
					Description: "Generate an image from prompt",
					Params: []engine.Param{
						{Name: "prompt", Label: "Prompt", Kind: engine.ParamText},
						{Name: "aspect_ratio", Label: "Aspect Ratio", Kind: engine.ParamSelect, Options: []string{"16:9", "9:16", "1:1"}, Default: "16:9"},
					},
				},
			},
		},
		OnUICommand: func(cmd contracts.AgentUICommandEvent) {
			if onCmd != nil && svc != nil {
				onCmd(svc, cmd)
			}
		},
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	svc.uiCmdTimeout = 300 * time.Millisecond
	t.Cleanup(func() { _ = svc.Close() })
	return svc, wsDir, mediaDir
}

func callMCPToolRaw(t *testing.T, svc *Service, toolName string, args map[string]any) (map[string]any, bool) {
	t.Helper()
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

	res, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: toolName, Arguments: args})
	if err != nil {
		t.Fatalf("CallTool(%s): %v", toolName, err)
	}
	var payload map[string]any
	if len(res.Content) > 0 {
		if tc, ok := res.Content[0].(*mcp.TextContent); ok {
			_ = json.Unmarshal([]byte(tc.Text), &payload)
		}
	}
	return payload, res.IsError
}

func TestUICommands_NavigateAndStudioFocus(t *testing.T) {
	var seen []contracts.AgentUICommandEvent
	svc, _, _ := newUITestService(t, func(s *Service, cmd contracts.AgentUICommandEvent) {
		seen = append(seen, cmd)
		s.AckUICommand(contracts.AgentUICommandAckPayload{
			RequestID: cmd.RequestID,
			OK:        true,
			Route:     cmd.Route,
			Message:   "ok",
		})
	})

	payload, isErr := callMCPToolRaw(t, svc, "ui_navigate", map[string]any{"route": "/watermark"})
	if isErr || payload["ok"] != true || payload["applied_to_ui"] != true {
		t.Fatalf("ui_navigate failed: err=%v payload=%v", isErr, payload)
	}
	if len(seen) != 1 || seen[0].Action != contracts.UICommandNavigate || seen[0].Route != "/watermark" {
		t.Fatalf("unexpected navigate command: %+v", seen)
	}

	payload, isErr = callMCPToolRaw(t, svc, "ui_navigate", map[string]any{"route": "/forbidden"})
	if !isErr {
		t.Fatalf("expected forbidden route to error, got %v", payload)
	}

	payload, isErr = callMCPToolRaw(t, svc, "studio_focus_view", map[string]any{
		"project_id":   "proj-1",
		"episode_id":   "ep-1",
		"stage":        "storyboard",
		"target_kind":  "shot",
		"target_ids":   []string{"shot-1", "shot-2"},
		"force_reload": true,
	})
	if isErr || payload["ok"] != true {
		t.Fatalf("studio_focus_view failed: err=%v payload=%v", isErr, payload)
	}
	last := seen[len(seen)-1]
	if last.Action != contracts.UICommandStudioFocus || last.Studio == nil || last.Studio.Stage != "storyboard" || !last.Highlight {
		t.Fatalf("unexpected studio_focus command: %+v", last)
	}
}

func TestUICommands_SetFieldsValidatesPolicyAndTriggerRunApproval(t *testing.T) {
	var seen []contracts.AgentUICommandEvent
	svc, wsDir, _ := newUITestService(t, func(s *Service, cmd contracts.AgentUICommandEvent) {
		seen = append(seen, cmd)
		s.AckUICommand(contracts.AgentUICommandAckPayload{
			RequestID:     cmd.RequestID,
			OK:            true,
			Route:         cmd.Route,
			Feature:       cmd.Feature,
			AppliedFields: []string{"corner", "workers"},
		})
	})

	imgPath := filepath.Join(wsDir, "sample.png")
	if err := os.WriteFile(imgPath, []byte("png"), 0o644); err != nil {
		t.Fatalf("write sample: %v", err)
	}

	// Reject untrusted file path
	outside := filepath.Join(t.TempDir(), "secret.png")
	_ = os.WriteFile(outside, []byte("x"), 0o644)
	if _, isErr := callMCPToolRaw(t, svc, "ui_set_fields", map[string]any{
		"feature": contracts.NodeTypeWatermarkRemover,
		"files":   []string{outside},
	}); !isErr {
		t.Fatalf("expected untrusted file to be rejected")
	}

	// Valid fields + trusted file succeed
	payload, isErr := callMCPToolRaw(t, svc, "ui_set_fields", map[string]any{
		"feature": contracts.NodeTypeWatermarkRemover,
		"files":   []string{imgPath},
		"fields":  map[string]any{"corner": "top-left", "workers": 4},
	})
	if isErr || payload["ok"] != true {
		t.Fatalf("ui_set_fields failed: err=%v payload=%v", isErr, payload)
	}
	if len(seen) != 1 || seen[0].Action != contracts.UICommandSetFields || len(seen[0].Files) != 1 {
		t.Fatalf("unexpected set_fields cmd: %+v", seen)
	}

	// Destructive toggle active in UI context -> requires approval
	svc.SetUIContext(UIContext{
		Route:    "/watermark",
		Feature:  contracts.NodeTypeWatermarkRemover,
		Settings: map[string]string{"inplace": "true"},
	})
	payload, isErr = callMCPToolRaw(t, svc, "ui_trigger_run", map[string]any{})
	if isErr || payload["status"] != "needs_approval" {
		t.Fatalf("expected destructive ui_trigger_run to require approval, got err=%v payload=%v", isErr, payload)
	}

	// Paid generation node -> requires approval by default
	payload, isErr = callMCPToolRaw(t, svc, "ui_trigger_run", map[string]any{
		"feature": contracts.NodeTypeImageGenerate,
	})
	if isErr || payload["status"] != "needs_approval" {
		t.Fatalf("expected paid ui_trigger_run to require approval, got err=%v payload=%v", isErr, payload)
	}
}

func TestUICommands_TimeoutAndSubagentGuard(t *testing.T) {
	// No ack sent -> returns applied_to_ui=false cleanly without hanging
	svc, _, _ := newUITestService(t, nil)
	payload, isErr := callMCPToolRaw(t, svc, "ui_navigate", map[string]any{"route": "/studio"})
	if isErr {
		t.Fatalf("expected graceful non-error timeout result, got error: %v", payload)
	}
	if payload["applied_to_ui"] != false {
		t.Fatalf("expected applied_to_ui=false on timeout, got %v", payload)
	}

	// Inside subagent -> blocked immediately
	subCtx := withSubagentContext(context.Background(), subagentRunMarker{ID: "sub-1", Name: "script-analyst"})
	ack, applied := svc.DispatchUICommand(subCtx, contracts.AgentUICommandEvent{
		Action: contracts.UICommandNavigate,
		Route:  "/studio",
	})
	if applied || ack.OK || !strings.Contains(ack.Error, "subagent") {
		t.Fatalf("expected subagent dispatch to be blocked, got applied=%v ack=%+v", applied, ack)
	}
}
