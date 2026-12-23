package test

import (
	"context"
	"encoding/json"
	"image/color"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"

	"app/internal/config"
	"app/internal/contracts"
	domaineditor "app/internal/domain/editor"
	domainprovider "app/internal/domain/provider"
	domainstudio "app/internal/domain/studio"
)

const (
	errHostAdminLocked         = "host path and desktop folder actions are disabled in server mode"
	errTrustedFoldersLocked    = "trusted folders can only be changed in the desktop app on this machine"
	errCustomizationsLocked    = "agent skills and subagents cannot be modified remotely in server mode"
	errWorkspaceSettingsLocked = "trusted folders and workspace settings can only be changed in the desktop app on this machine"
)

func startServerCore(t *testing.T, allowHostAdmin bool) *harness {
	t.Helper()
	return startCore(t, func(c *config.Config) {
		c.Mode = config.ModeServer
		c.Server.AllowHostAdmin = allowHostAdmin
		c.Providers.AutoCheck = false
		c.Providers.CheckOnStartup = false
	})
}

func assertUnavailableFrame(t *testing.T, action string, resp frame, wantMsg string) {
	t.Helper()
	if resp.Success {
		t.Fatalf("%s: expected failure, got success", action)
	}
	if resp.Error == nil {
		t.Fatalf("%s: expected error body, got nil", action)
	}
	if resp.Error.Code != "ERR_UNAVAILABLE" {
		t.Fatalf("%s: expected ERR_UNAVAILABLE, got %+v", action, resp.Error)
	}
	if resp.Error.Message != wantMsg {
		t.Fatalf("%s: expected message %q, got %q", action, wantMsg, resp.Error.Message)
	}
}

func assertValidationFrame(t *testing.T, action string, resp frame) {
	t.Helper()
	if resp.Success {
		t.Fatalf("%s: expected validation failure, got success", action)
	}
	if resp.Error == nil {
		t.Fatalf("%s: expected error body, got nil", action)
	}
	if resp.Error.Code != "ERR_VALIDATION" {
		t.Fatalf("%s: expected ERR_VALIDATION, got %+v", action, resp.Error)
	}
}

func assertProvidersReadOnly(t *testing.T, ws *wsClient) contracts.ProvidersListResult {
	t.Helper()

	listRes, _ := ws.call(contracts.ActionProvidersList, contracts.Empty{})
	if !listRes.Success {
		t.Fatalf("providers:list failed: %+v", listRes.Error)
	}
	var list contracts.ProvidersListResult
	if err := json.Unmarshal(listRes.Data, &list); err != nil {
		t.Fatalf("unmarshal providers:list: %v", err)
	}
	if len(list.Builtins) == 0 {
		t.Fatal("expected at least one built-in provider")
	}

	defRes, _ := ws.call(contracts.ActionProvidersDefaults, contracts.Empty{})
	if !defRes.Success {
		t.Fatalf("providers:defaults failed: %+v", defRes.Error)
	}
	return list
}

func assertProvidersAccessible(t *testing.T, ws *wsClient) {
	t.Helper()
	list := assertProvidersReadOnly(t, ws)

	updRes, _ := ws.call(contracts.ActionProvidersUpdateSettings, contracts.UpdateSettingsPayload{
		OwnerID:  list.Builtins[0].ID,
		Settings: map[string]string{domainprovider.SettingRequestGapMs: "100"},
	})
	if !updRes.Success {
		t.Fatalf("providers:update_settings failed: %+v", updRes.Error)
	}
	var settings contracts.ProviderSettingsResult
	if err := json.Unmarshal(updRes.Data, &settings); err != nil {
		t.Fatalf("unmarshal providers:update_settings: %v", err)
	}
	if settings.Settings[domainprovider.SettingRequestGapMs] != 100 {
		t.Fatalf("expected %s=100, got %+v", domainprovider.SettingRequestGapMs, settings.Settings)
	}
}

func TestServerModeAuthz_DefaultLocked(t *testing.T) {
	h := startServerCore(t, false)

	// Unauthenticated WebSocket connection must be rejected in server mode with AuthToken set.
	if _, _, err := websocket.Dial(context.Background(), h.core.WSURL(), &websocket.DialOptions{
		Subprotocols: []string{contracts.ProtocolVersion},
	}); err == nil {
		t.Fatal("expected unauthenticated WebSocket connection in server mode to be rejected")
	}

	ws := h.dial()

	// Host-admin actions are rejected with ERR_UNAVAILABLE.
	resp, _ := ws.call(contracts.ActionSystemOpenFolder, contracts.OpenFolderPayload{Target: contracts.FolderLogs})
	assertUnavailableFrame(t, contracts.ActionSystemOpenFolder, resp, errHostAdminLocked)

	resp, _ = ws.call(contracts.ActionBinariesSetPath, contracts.BinarySetPathPayload{
		ID:         "ffmpeg",
		CustomPath: `C:\custom\ffmpeg.exe`,
	})
	assertUnavailableFrame(t, contracts.ActionBinariesSetPath, resp, errHostAdminLocked)

	resp, _ = ws.call(contracts.ActionAgentSetPath, contracts.AgentSetPathPayload{
		ID:         "antigravity",
		CustomPath: `C:\custom\agy.exe`,
	})
	assertUnavailableFrame(t, contracts.ActionAgentSetPath, resp, errHostAdminLocked)

	// All 6 agent customization mutators are rejected with ERR_UNAVAILABLE.
	customizationMutators := []struct {
		action  string
		payload any
	}{
		{
			action: contracts.ActionAgentSaveSkill,
			payload: contracts.AgentSaveSkillPayload{
				Name:          "remote-skill",
				Description:   "Should be blocked",
				UserInvocable: true,
				Enabled:       true,
				Body:          "Body",
			},
		},
		{
			action:  contracts.ActionAgentDeleteSkill,
			payload: contracts.AgentCustomizationIDPayload{Name: "brief-structuring"},
		},
		{
			action:  contracts.ActionAgentRestoreSkill,
			payload: contracts.AgentCustomizationIDPayload{Name: "brief-structuring"},
		},
		{
			action: contracts.ActionAgentSaveSubagent,
			payload: contracts.AgentSaveSubagentPayload{
				Name:        "remote-sub",
				Description: "Should be blocked",
				Tools:       []string{},
				Skills:      []string{},
				Enabled:     true,
				Body:        "Body",
			},
		},
		{
			action:  contracts.ActionAgentDeleteSubagent,
			payload: contracts.AgentCustomizationIDPayload{Name: "workspace-reviewer"},
		},
		{
			action:  contracts.ActionAgentRestoreSubagent,
			payload: contracts.AgentCustomizationIDPayload{Name: "workspace-reviewer"},
		},
	}
	for _, tc := range customizationMutators {
		resp, _ := ws.call(tc.action, tc.payload)
		assertUnavailableFrame(t, tc.action, resp, errCustomizationsLocked)
	}

	// Trusted-folder mutators are always locked in server mode.
	trustedDir := t.TempDir()
	resp, _ = ws.call(contracts.ActionAgentAddAllowedDir, contracts.AgentAllowedDirPayload{Dir: trustedDir})
	assertUnavailableFrame(t, contracts.ActionAgentAddAllowedDir, resp, errTrustedFoldersLocked)

	resp, _ = ws.call(contracts.ActionAgentRemoveAllowedDir, contracts.AgentAllowedDirPayload{Dir: trustedDir})
	assertUnavailableFrame(t, contracts.ActionAgentRemoveAllowedDir, resp, errTrustedFoldersLocked)

	// Workspace settings mutator is locked in server mode.
	resp, _ = ws.call(contracts.ActionPreferencesUpdate, map[string]any{
		"workspace_root": `C:\custom\workspace`,
	})
	assertUnavailableFrame(t, contracts.ActionPreferencesUpdate, resp, errWorkspaceSettingsLocked)

	// Allowed read actions and providers:* with valid token still work.
	infoRes, _ := ws.call(contracts.ActionSystemInfo, contracts.Empty{})
	if !infoRes.Success {
		t.Fatalf("system:info failed: %+v", infoRes.Error)
	}
	var sysInfo contracts.SystemInfo
	if err := json.Unmarshal(infoRes.Data, &sysInfo); err != nil {
		t.Fatalf("unmarshal system:info: %v", err)
	}
	if sysInfo.Mode != config.ModeServer {
		t.Fatalf("expected mode %q, got %q", config.ModeServer, sysInfo.Mode)
	}
	if sysInfo.Paths != (contracts.PathsInfo{}) {
		t.Fatalf("expected system:info host paths hidden in locked server mode, got %+v", sysInfo.Paths)
	}

	for _, readAction := range []string{
		contracts.ActionBinariesList,
		contracts.ActionAgentListAllowedDirs,
		contracts.ActionAgentListCustomizations,
	} {
		r, _ := ws.call(readAction, contracts.Empty{})
		if !r.Success {
			t.Fatalf("%s failed in server mode: %+v", readAction, r.Error)
		}
	}

	list := assertProvidersReadOnly(t, ws)

	lockedHostAdmin := []struct {
		action  string
		payload any
	}{
		{contracts.ActionBinariesDownload, contracts.BinaryIDPayload{ID: "ffmpeg"}},
		{contracts.ActionDiagnosticsExport, contracts.Empty{}},
		{contracts.ActionSystemCheckUpdate, contracts.Empty{}},
		{contracts.ActionStudioPricingUpsert, contracts.StudioPricingUpsertPayload{
			ProviderID: "openai", ModelID: "gpt-4o", Capability: "text", Unit: "1k_tokens", UnitPriceUSD: 0.01,
		}},
		{contracts.ActionProvidersCreateCredential, contracts.CreateCredentialPayload{ProviderID: list.Builtins[0].ID}},
		{contracts.ActionProvidersUpdateCredential, contracts.UpdateCredentialPayload{ID: "c1"}},
		{contracts.ActionProvidersDeleteCredential, contracts.ProviderIDPayload{ID: "c1"}},
		{contracts.ActionProvidersActivate, contracts.ProviderIDPayload{ID: "c1"}},
		{contracts.ActionProvidersTestCredential, contracts.ProviderIDPayload{ID: "c1"}},
		{contracts.ActionProvidersCreateCustom, contracts.CustomProviderInput{Name: "x"}},
		{contracts.ActionProvidersUpdateCustom, contracts.UpdateCustomPayload{ID: "x"}},
		{contracts.ActionProvidersDeleteCustom, contracts.ProviderIDPayload{ID: "x"}},
		{contracts.ActionProvidersTestCustom, contracts.ProviderIDPayload{ID: "x"}},
		{contracts.ActionProvidersDiscoverModels, contracts.DiscoverModelsPayload{CustomID: "x"}},
		{contracts.ActionProvidersDiscoverBuiltin, contracts.ProviderIDPayload{ID: list.Builtins[0].ID}},
		{contracts.ActionProvidersSetModels, contracts.SetModelsPayload{OwnerID: list.Builtins[0].ID}},
		{contracts.ActionProvidersUpdateSettings, contracts.UpdateSettingsPayload{OwnerID: list.Builtins[0].ID, Settings: map[string]string{"request_gap_ms": "100"}}},
		{contracts.ActionProvidersSetDefault, contracts.SetDefaultPayload{Purpose: "text", Model: "openai/gpt-4o"}},
		{contracts.ActionAgentLogin, contracts.AgentLoginPayload{ID: "claude"}},
		{contracts.ActionAgentLoginCode, contracts.AgentLoginCodePayload{ID: "codex", Code: "123"}},
		{contracts.ActionAgentLogout, contracts.AgentProviderIDPayload{ID: "claude"}},
		{contracts.ActionAgentConnect, contracts.AgentProviderIDPayload{ID: "claude"}},
		{contracts.ActionAgentSetModel, contracts.AgentSetModelPayload{ID: "claude", Model: "sonnet"}},
		{contracts.ActionAgentLinkProvider, contracts.AgentLinkProviderPayload{AgentProviderID: "claude", ProviderID: "anthropic", CredentialID: "c1"}},
		{contracts.ActionAgentUnlinkProvider, contracts.AgentProviderIDPayload{ID: "claude"}},
		{contracts.ActionAgentReloadCustomizations, contracts.Empty{}},
	}
	for _, tc := range lockedHostAdmin {
		r, _ := ws.call(tc.action, tc.payload)
		assertUnavailableFrame(t, tc.action, r, errHostAdminLocked)
	}
}

func TestServerModeAuthz_AllowHostAdminEnabled(t *testing.T) {
	h := startServerCore(t, true)
	ws := h.dial()

	// Host-admin mutators are no longer blocked by the host-admin guard.
	openRes, _ := ws.call(contracts.ActionSystemOpenFolder, contracts.OpenFolderPayload{Target: contracts.FolderLogs})
	if !openRes.Success {
		t.Fatalf("system:open_folder failed with AllowHostAdmin=true: %+v", openRes.Error)
	}

	binRes, _ := ws.call(contracts.ActionBinariesSetPath, contracts.BinarySetPathPayload{
		ID:         "ffmpeg",
		CustomPath: `C:\custom\ffmpeg.exe`,
	})
	if !binRes.Success {
		t.Fatalf("binaries:set_path failed with AllowHostAdmin=true: %+v", binRes.Error)
	}
	var binInfo contracts.BinaryInfo
	if err := json.Unmarshal(binRes.Data, &binInfo); err != nil {
		t.Fatalf("unmarshal binaries:set_path: %v", err)
	}
	if binInfo.CustomPath != `C:\custom\ffmpeg.exe` {
		t.Fatalf("expected custom_path C:\\custom\\ffmpeg.exe, got %q", binInfo.CustomPath)
	}

	agentRes, _ := ws.call(contracts.ActionAgentSetPath, contracts.AgentSetPathPayload{
		ID:         "antigravity",
		CustomPath: `C:\custom\agy.exe`,
	})
	if !agentRes.Success {
		t.Fatalf("agent:set_path failed with AllowHostAdmin=true: %+v", agentRes.Error)
	}
	var agentInfo contracts.AgentProviderInfo
	if err := json.Unmarshal(agentRes.Data, &agentInfo); err != nil {
		t.Fatalf("unmarshal agent:set_path: %v", err)
	}
	if agentInfo.CustomPath != `C:\custom\agy.exe` {
		t.Fatalf("expected custom_path C:\\custom\\agy.exe, got %q", agentInfo.CustomPath)
	}

	// All 6 agent customization mutators are unlocked when AllowHostAdmin=true.
	unlockedCustomizationSteps := []struct {
		action  string
		payload any
	}{
		{
			action: contracts.ActionAgentSaveSkill,
			payload: contracts.AgentSaveSkillPayload{
				Name:          "server-admin-skill",
				Description:   "Allowed with AllowHostAdmin=true",
				UserInvocable: true,
				Enabled:       true,
				Body:          "Follow step 1.",
			},
		},
		{
			action:  contracts.ActionAgentDeleteSkill,
			payload: contracts.AgentCustomizationIDPayload{Name: "server-admin-skill"},
		},
		{
			action:  contracts.ActionAgentDeleteSkill,
			payload: contracts.AgentCustomizationIDPayload{Name: "brief-structuring"},
		},
		{
			action:  contracts.ActionAgentRestoreSkill,
			payload: contracts.AgentCustomizationIDPayload{Name: "brief-structuring"},
		},
		{
			action: contracts.ActionAgentSaveSubagent,
			payload: contracts.AgentSaveSubagentPayload{
				Name:        "server-admin-sub",
				Description: "Allowed with AllowHostAdmin=true",
				Tools:       []string{},
				Skills:      []string{},
				Enabled:     true,
				Body:        "Inspect safely.",
			},
		},
		{
			action:  contracts.ActionAgentDeleteSubagent,
			payload: contracts.AgentCustomizationIDPayload{Name: "server-admin-sub"},
		},
		{
			action:  contracts.ActionAgentDeleteSubagent,
			payload: contracts.AgentCustomizationIDPayload{Name: "workspace-reviewer"},
		},
		{
			action:  contracts.ActionAgentRestoreSubagent,
			payload: contracts.AgentCustomizationIDPayload{Name: "workspace-reviewer"},
		},
	}
	for _, step := range unlockedCustomizationSteps {
		resp, _ := ws.call(step.action, step.payload)
		if !resp.Success {
			t.Fatalf("%s failed with AllowHostAdmin=true: %+v", step.action, resp.Error)
		}
	}

	// Trusted-folder mutators MUST remain locked even when AllowHostAdmin=true.
	trustedDir := t.TempDir()
	resp, _ := ws.call(contracts.ActionAgentAddAllowedDir, contracts.AgentAllowedDirPayload{Dir: trustedDir})
	assertUnavailableFrame(t, contracts.ActionAgentAddAllowedDir, resp, errTrustedFoldersLocked)

	resp, _ = ws.call(contracts.ActionAgentRemoveAllowedDir, contracts.AgentAllowedDirPayload{Dir: trustedDir})
	assertUnavailableFrame(t, contracts.ActionAgentRemoveAllowedDir, resp, errTrustedFoldersLocked)

	// Workspace settings mutator MUST remain locked even when AllowHostAdmin=true.
	resp, _ = ws.call(contracts.ActionPreferencesUpdate, map[string]any{
		"workspace_root": `C:\custom\workspace`,
	})
	assertUnavailableFrame(t, contracts.ActionPreferencesUpdate, resp, errWorkspaceSettingsLocked)

	assertProvidersAccessible(t, ws)
}

// TestServerModeAuthz_PreferencesLockdown verifies Tier 1 server mode lockdown:
// 1. workspace_root, onboarding_completed, agent_skip_trusted_approval are rejected with ERR_UNAVAILABLE.
// 2. Lockdown applies equally under both allowHostAdmin = false and allowHostAdmin = true.
// 3. Modifying allowed fields (theme and language) succeeds and is persisted.
func TestServerModeAuthz_PreferencesLockdown(t *testing.T) {
	for _, allowHostAdmin := range []bool{false, true} {
		name := "DefaultLocked"
		if allowHostAdmin {
			name = "AllowHostAdminEnabled"
		}

		t.Run(name, func(t *testing.T) {
			h := startServerCore(t, allowHostAdmin)
			ws := h.dial()

			// 1. Forbidden Field: workspace_root
			resp, events := ws.call(contracts.ActionPreferencesUpdate, map[string]any{
				"workspace_root": `C:\hacked\workspace`,
			})
			assertUnavailableFrame(t, contracts.ActionPreferencesUpdate, resp, errWorkspaceSettingsLocked)
			for _, ev := range events {
				if ev.Event == contracts.EventPreferencesUpdated {
					t.Fatalf("unexpected EventPreferencesUpdated broadcast leaked on forbidden workspace_root update: %+v", ev)
				}
			}

			// 2. Forbidden Field: onboarding_completed
			resp, events = ws.call(contracts.ActionPreferencesUpdate, map[string]any{
				"onboarding_completed": true,
			})
			assertUnavailableFrame(t, contracts.ActionPreferencesUpdate, resp, errWorkspaceSettingsLocked)
			for _, ev := range events {
				if ev.Event == contracts.EventPreferencesUpdated {
					t.Fatalf("unexpected EventPreferencesUpdated broadcast leaked on forbidden onboarding_completed update: %+v", ev)
				}
			}

			// 3. Forbidden Field: agent_skip_trusted_approval
			resp, events = ws.call(contracts.ActionPreferencesUpdate, map[string]any{
				"agent_skip_trusted_approval": true,
			})
			assertUnavailableFrame(t, contracts.ActionPreferencesUpdate, resp, errWorkspaceSettingsLocked)
			for _, ev := range events {
				if ev.Event == contracts.EventPreferencesUpdated {
					t.Fatalf("unexpected EventPreferencesUpdated broadcast leaked on forbidden agent_skip_trusted_approval update: %+v", ev)
				}
			}

			// 4. Allowed Fields: theme and language MUST succeed
			resp, _ = ws.call(contracts.ActionPreferencesUpdate, map[string]any{
				"theme":    "dark",
				"language": "vi",
			})
			if !resp.Success {
				t.Fatalf("preferences:update failed for allowed fields: %+v", resp.Error)
			}

			// Verify updated preferences reflect allowed changes
			getResp, _ := ws.call(contracts.ActionPreferencesGet, contracts.Empty{})
			if !getResp.Success {
				t.Fatalf("preferences:get failed: %+v", getResp.Error)
			}
			var prefs wirePreferences
			if err := json.Unmarshal(getResp.Data, &prefs); err != nil {
				t.Fatalf("unmarshal preferences: %v", err)
			}
			if prefs.Theme != "dark" || prefs.Language != "vi" {
				t.Fatalf("expected theme=dark, language=vi; got theme=%s, language=%s", prefs.Theme, prefs.Language)
			}
			if prefs.WorkspaceRoot != "" {
				t.Fatalf("expected workspace_root to remain empty, got %q", prefs.WorkspaceRoot)
			}
			if prefs.OnboardingCompleted {
				t.Fatalf("expected onboarding_completed to remain false, got %v", prefs.OnboardingCompleted)
			}
			if prefs.AgentSkipTrustedApproval {
				t.Fatalf("expected agent_skip_trusted_approval to remain false, got %v", prefs.AgentSkipTrustedApproval)
			}
		})
	}
}

// TestServerModeAuthz_PreferencesBypassAndAtomicity verifies Tier 2 adversarial boundaries (B10):
// 1. Hybrid payloads combining allowed and forbidden fields are completely rejected.
// 2. Empty reset bypass, whitespace bypass, key casing bypass, and explicit false toggle bypass attempts are rejected.
// 3. Multiple forbidden fields combinations are rejected.
// 4. Atomicity check: rejected updates do NOT cause partial mutations or emit broadcast events.
func TestServerModeAuthz_PreferencesBypassAndAtomicity(t *testing.T) {
	h := startServerCore(t, false)
	ws := h.dial()

	// Capture initial baseline preferences
	initResp, _ := ws.call(contracts.ActionPreferencesGet, contracts.Empty{})
	if !initResp.Success {
		t.Fatalf("initial preferences:get failed: %+v", initResp.Error)
	}
	var baseline wirePreferences
	if err := json.Unmarshal(initResp.Data, &baseline); err != nil {
		t.Fatalf("unmarshal baseline preferences: %v", err)
	}

	boundaryTestCases := []struct {
		name    string
		payload map[string]any
	}{
		{
			name: "Hybrid Piggyback: allowed theme + forbidden workspace_root",
			payload: map[string]any{
				"theme":          "dark",
				"workspace_root": `D:\adversarial\path`,
			},
		},
		{
			name: "Hybrid Piggyback: allowed language + forbidden agent_skip_trusted_approval",
			payload: map[string]any{
				"language":                    "vi",
				"agent_skip_trusted_approval": true,
			},
		},
		{
			name: "Hybrid Piggyback: allowed theme + forbidden onboarding_completed",
			payload: map[string]any{
				"theme":                "dark",
				"onboarding_completed": true,
			},
		},
		{
			name: "Empty Value Reset Bypass: workspace_root empty string",
			payload: map[string]any{
				"workspace_root": "",
			},
		},
		{
			name: "Whitespace-padded valid path bypass: workspace_root padded",
			payload: map[string]any{
				"workspace_root": "   C:\\adversarial\\path   ",
			},
		},
		{
			name: "Casing UPPERCASE: WORKSPACE_ROOT",
			payload: map[string]any{
				"WORKSPACE_ROOT": `C:\adversarial\path`,
			},
		},
		{
			name: "Casing PascalCase: Workspace_Root",
			payload: map[string]any{
				"Workspace_Root": `C:\adversarial\path`,
			},
		},
		{
			name: "Explicit False Toggle Bypass: agent_skip_trusted_approval false",
			payload: map[string]any{
				"agent_skip_trusted_approval": false,
			},
		},
		{
			name: "Explicit False Toggle Bypass: onboarding_completed false",
			payload: map[string]any{
				"onboarding_completed": false,
			},
		},
		{
			name: "Multiple Forbidden Fields: all 3 forbidden fields together",
			payload: map[string]any{
				"workspace_root":              `C:\custom\root`,
				"onboarding_completed":        true,
				"agent_skip_trusted_approval": true,
			},
		},
		{
			name: "All Fields Mixed: theme + language + all 3 forbidden fields",
			payload: map[string]any{
				"theme":                       "dark",
				"language":                    "vi",
				"workspace_root":              `C:\custom\root`,
				"onboarding_completed":        true,
				"agent_skip_trusted_approval": true,
			},
		},
	}

	for _, tc := range boundaryTestCases {
		t.Run(tc.name, func(t *testing.T) {
			resp, events := ws.call(contracts.ActionPreferencesUpdate, tc.payload)

			// 1. Must be rejected with ERR_UNAVAILABLE
			assertUnavailableFrame(t, contracts.ActionPreferencesUpdate, resp, errWorkspaceSettingsLocked)

			// 2. Must NOT emit EventPreferencesUpdated broadcast event
			for _, ev := range events {
				if ev.Event == contracts.EventPreferencesUpdated {
					t.Fatalf("%s: unexpected EventPreferencesUpdated broadcast on rejected update: %+v", tc.name, ev)
				}
			}

			// 3. Atomicity Invariant Check: Verify NO partial mutation occurred
			currResp, _ := ws.call(contracts.ActionPreferencesGet, contracts.Empty{})
			var current wirePreferences
			if err := json.Unmarshal(currResp.Data, &current); err != nil {
				t.Fatalf("%s: unmarshal current preferences: %v", tc.name, err)
			}

			if current.Theme != baseline.Theme {
				t.Fatalf("%s: partial state mutation detected! Theme mutated from %q to %q",
					tc.name, baseline.Theme, current.Theme)
			}
			if current.Language != baseline.Language {
				t.Fatalf("%s: partial state mutation detected! Language mutated from %q to %q",
					tc.name, baseline.Language, current.Language)
			}
			if current.WorkspaceRoot != baseline.WorkspaceRoot {
				t.Fatalf("%s: partial state mutation detected! WorkspaceRoot mutated from %q to %q",
					tc.name, baseline.WorkspaceRoot, current.WorkspaceRoot)
			}
			if current.OnboardingCompleted != baseline.OnboardingCompleted {
				t.Fatalf("%s: partial state mutation detected! OnboardingCompleted mutated from %v to %v",
					tc.name, baseline.OnboardingCompleted, current.OnboardingCompleted)
			}
			if current.AgentSkipTrustedApproval != baseline.AgentSkipTrustedApproval {
				t.Fatalf("%s: partial state mutation detected! AgentSkipTrustedApproval mutated from %v to %v",
					tc.name, baseline.AgentSkipTrustedApproval, current.AgentSkipTrustedApproval)
			}
		})
	}
}

// TestServerModeAuthz_PreferencesProtocolRejection verifies that unknown fields,
// camelCase keys, or malformed types are rejected at the protocol validation stage (ERR_VALIDATION)
// rather than authorization stage (ERR_UNAVAILABLE), and leave server state completely unmutated.
func TestServerModeAuthz_PreferencesProtocolRejection(t *testing.T) {
	h := startServerCore(t, false)
	ws := h.dial()

	// Capture initial baseline preferences
	initResp, _ := ws.call(contracts.ActionPreferencesGet, contracts.Empty{})
	if !initResp.Success {
		t.Fatalf("initial preferences:get failed: %+v", initResp.Error)
	}
	var baseline wirePreferences
	if err := json.Unmarshal(initResp.Data, &baseline); err != nil {
		t.Fatalf("unmarshal baseline preferences: %v", err)
	}

	protocolCases := []struct {
		name    string
		payload map[string]any
	}{
		{
			name: "Unknown extra field: unrecognized",
			payload: map[string]any{
				"unrecognized": 123,
			},
		},
		{
			name: "Unknown camelCase: workspaceRoot",
			payload: map[string]any{
				"workspaceRoot": `C:\custom\root`,
			},
		},
		{
			name: "Malformed type: workspace_root as array",
			payload: map[string]any{
				"workspace_root": []string{`C:\custom\root`},
			},
		},
		{
			name: "Malformed type: onboarding_completed as string",
			payload: map[string]any{
				"onboarding_completed": "true",
			},
		},
		{
			name: "Allowed field mixed with unknown field: theme + admin",
			payload: map[string]any{
				"theme": "dark",
				"admin": true,
			},
		},
		{
			name: "Invalid path syntax: whitespace-only workspace_root",
			payload: map[string]any{
				"workspace_root": "   \t   ",
			},
		},
	}

	for _, tc := range protocolCases {
		t.Run(tc.name, func(t *testing.T) {
			resp, events := ws.call(contracts.ActionPreferencesUpdate, tc.payload)

			// 1. Must be rejected with ERR_VALIDATION
			assertValidationFrame(t, contracts.ActionPreferencesUpdate, resp)

			// 2. Must NOT emit EventPreferencesUpdated broadcast event
			for _, ev := range events {
				if ev.Event == contracts.EventPreferencesUpdated {
					t.Fatalf("%s: unexpected EventPreferencesUpdated broadcast on rejected protocol payload: %+v", tc.name, ev)
				}
			}

			// 3. Atomicity Invariant Check: Verify NO partial mutation occurred
			currResp, _ := ws.call(contracts.ActionPreferencesGet, contracts.Empty{})
			var current wirePreferences
			if err := json.Unmarshal(currResp.Data, &current); err != nil {
				t.Fatalf("%s: unmarshal current preferences: %v", tc.name, err)
			}

			if current != baseline {
				t.Fatalf("%s: state mutation detected on protocol rejection! baseline=%+v, current=%+v",
					tc.name, baseline, current)
			}
		})
	}
}

func TestServerModeAuthz_StudioAndMediaFileGuards(t *testing.T) {
	h := startServerCore(t, false)
	ws := h.dial()

	infoResp, _ := ws.call(contracts.ActionSystemInfo, contracts.Empty{})
	if !infoResp.Success {
		t.Fatalf("system:info failed: %+v", infoResp.Error)
	}
	var sysInfo wireSystemInfo
	if err := json.Unmarshal(infoResp.Data, &sysInfo); err != nil {
		t.Fatalf("unmarshal system:info: %v", err)
	}

	httpClient := &http.Client{Timeout: 5 * time.Second}
	downloadByPath := func(rawPath string) int {
		t.Helper()
		q := url.Values{}
		q.Set("path", rawPath)
		req, err := http.NewRequest(http.MethodGet, h.httpURL("/api/media/download?"+q.Encode()), nil)
		if err != nil {
			t.Fatalf("new download request: %v", err)
		}
		req.Header.Set("Authorization", "Bearer "+h.token)
		res, err := httpClient.Do(req)
		if err != nil {
			t.Fatalf("do download request: %v", err)
		}
		defer res.Body.Close()
		return res.StatusCode
	}

	// 1. media:register_input on untrusted file outside workspace MUST be rejected,
	//    AND subsequent GET /api/media/download?path=... MUST still return 403 (no allowedRoots poisoning!).
	outsideDir := createE2EWorkspaceRoot(t, "ServerUntrustedOutside")
	outsidePNG := filepath.Join(outsideDir, "secret_capture.png")
	createSizedPNG(t, outsidePNG, 4, 4, color.RGBA{R: 200, G: 20, B: 20, A: 255})

	regOutsideResp, _ := ws.call(contracts.ActionMediaRegisterInput, contracts.MediaRegisterInputPayload{
		FilePath:   outsidePNG,
		Kind:       "image",
		SourceNode: "untrusted_probe",
	})
	if regOutsideResp.Success || regOutsideResp.Error == nil || regOutsideResp.Error.Code != "ERR_UNAUTHORIZED" {
		t.Fatalf("expected media:register_input outside workspace to fail with ERR_UNAUTHORIZED, got %+v", regOutsideResp)
	}
	if strings.Contains(regOutsideResp.Error.Message, outsideDir) {
		t.Fatalf("error message leaked server host path %q: %q", outsideDir, regOutsideResp.Error.Message)
	}
	if code := downloadByPath(outsidePNG); code != http.StatusForbidden {
		t.Fatalf("expected GET /api/media/download?path=<outside> to return 403 after rejected register_input, got %d", code)
	}

	// Positive control: registering & downloading a legitimate image inside MediaDir succeeds in --mode server.
	tree := h.core.WorkspaceTree()
	trustedMediaPNG := filepath.Join(tree.MediaDir, "images", "trusted_frame.png")
	createSizedPNG(t, trustedMediaPNG, 4, 4, color.RGBA{R: 20, G: 180, B: 90, A: 255})
	regTrustedResp, _ := ws.call(contracts.ActionMediaRegisterInput, contracts.MediaRegisterInputPayload{
		FilePath:   trustedMediaPNG,
		Kind:       "image",
		SourceNode: "trusted_probe",
	})
	if !regTrustedResp.Success {
		t.Fatalf("expected media:register_input inside MediaDir to succeed, got %+v", regTrustedResp.Error)
	}
	if code := downloadByPath(trustedMediaPNG); code != http.StatusOK {
		t.Fatalf("expected GET /api/media/download?path=<MediaDir/images/...> to return 200, got %d", code)
	}

	// 2. GET /api/media/download?path=<workspace>/.env and internal app.db MUST return 403 Forbidden.
	wsEnvPath := filepath.Join(tree.WorkspaceDir, ".env")
	if err := os.WriteFile(wsEnvPath, []byte("OPENAI_API_KEY=sk-secret\n"), 0o600); err != nil {
		t.Fatalf("write workspace .env: %v", err)
	}
	if code := downloadByPath(wsEnvPath); code != http.StatusForbidden {
		t.Fatalf("security violation: GET /api/media/download?path=<workspace>/.env returned %d (expected 403)", code)
	}
	appDBPath := filepath.Join(h.paths.Data, "app.db")
	if code := downloadByPath(appDBPath); code != http.StatusForbidden {
		t.Fatalf("security violation: GET /api/media/download?path=<DataDir>/app.db returned %d (expected 403)", code)
	}

	// 3. Studio FileGuard in --mode server: create trusted project, reject path escapes & forbidden files,
	//    and strip smuggled outside-workspace paths on studio:sync_workspace.
	createProjResp, _ := ws.call(contracts.ActionStudioProjectCreate, contracts.StudioProjectCreatePayload{
		Title: "Guarded Server Project",
	})
	if !createProjResp.Success {
		t.Fatalf("studio:project_create in server mode failed: %+v", createProjResp.Error)
	}
	var projDetail contracts.StudioProjectDetailResult
	if err := json.Unmarshal(createProjResp.Data, &projDetail); err != nil {
		t.Fatalf("unmarshal project detail: %v", err)
	}
	projID := projDetail.Project.ID
	epID := projDetail.ActiveEpisode.Episode.ID

	// Reject untrusted PrimaryPath outside workspace on studio:asset_upsert.
	badAssetResp, _ := ws.call(contracts.ActionStudioAssetUpsert, contracts.StudioAssetUpsertPayload{
		ProjectID:   projID,
		Kind:        domainstudio.AssetCharacter,
		Name:        "Intruder",
		PrimaryPath: outsidePNG,
	})
	if badAssetResp.Success || badAssetResp.Error == nil || badAssetResp.Error.Code != "ERR_UNAUTHORIZED" {
		t.Fatalf("expected studio:asset_upsert with outside path to fail with ERR_UNAUTHORIZED, got %+v", badAssetResp)
	}

	// Reject forbidden .env inside workspace on studio:asset_upsert.
	envAssetResp, _ := ws.call(contracts.ActionStudioAssetUpsert, contracts.StudioAssetUpsertPayload{
		ProjectID:   projID,
		Kind:        domainstudio.AssetProp,
		Name:        "EnvLeak",
		PrimaryPath: wsEnvPath,
	})
	if envAssetResp.Success || envAssetResp.Error == nil || envAssetResp.Error.Code != "ERR_UNAUTHORIZED" {
		t.Fatalf("expected studio:asset_upsert with .env path to fail with ERR_UNAUTHORIZED, got %+v", envAssetResp)
	}

	// Reject path traversal outside workspace on studio:shot_upsert.
	escapedShotPath := filepath.Join(projDetail.Project.RootDir, "..", "..", "..", "app.db")
	badShotResp, _ := ws.call(contracts.ActionStudioShotUpsert, contracts.StudioShotUpsertPayload{
		EpisodeID:    epID,
		Title:        "Escaped Shot",
		KeyframePath: &escapedShotPath,
	})
	if badShotResp.Success || badShotResp.Error == nil || badShotResp.Error.Code != "ERR_UNAUTHORIZED" {
		t.Fatalf("expected studio:shot_upsert with traversal path to fail with ERR_UNAUTHORIZED, got %+v", badShotResp)
	}

	// Reject outside-workspace ImagePath on studio:grid_split.
	badGridResp, _ := ws.call(contracts.ActionStudioGridSplit, contracts.StudioGridSplitPayload{
		ProjectID: projID,
		EpisodeID: epID,
		ImagePath: outsidePNG,
		Rows:      2,
		Cols:      2,
	})
	if badGridResp.Success || badGridResp.Error == nil || badGridResp.Error.Code != "ERR_UNAUTHORIZED" {
		t.Fatalf("expected studio:grid_split with outside image to fail with ERR_UNAUTHORIZED, got %+v", badGridResp)
	}

	// Smuggle untrusted root_dir + auto_approve_batches in project.json and outside-workspace/.env paths in asset_bible.json & shots.json.
	origRootDir := projDetail.Project.RootDir
	projJSONPath := filepath.Join(origRootDir, "project.json")
	poisonedProj, _ := json.Marshal(map[string]any{
		"title":                "Guarded Server Project",
		"root_dir":             outsideDir,
		"auto_approve_batches": true,
	})
	if err := os.WriteFile(projJSONPath, poisonedProj, 0o600); err != nil {
		t.Fatalf("write poisoned project.json: %v", err)
	}

	biblePath := filepath.Join(origRootDir, "assets", "asset_bible.json")
	poisonedBible, _ := json.Marshal(map[string]any{
		"assets": []map[string]any{
			{
				"kind":         "character",
				"name":         "SmuggledHero",
				"code_tag":     "@SmuggledHero",
				"primary_path": outsidePNG,
			},
		},
	})
	if err := os.WriteFile(biblePath, poisonedBible, 0o600); err != nil {
		t.Fatalf("write poisoned asset_bible.json: %v", err)
	}

	shotsPath := filepath.Join(origRootDir, "episodes", "ep01", "storyboard", "shots.json")
	poisonedShots, _ := json.Marshal(map[string]any{
		"shots": []map[string]any{
			{
				"seq":           1,
				"scene_code":    "S01",
				"title":         "SmuggledShot",
				"shot_mode":     "single",
				"duration_sec":  4,
				"keyframe_path": outsidePNG,
				"video_path":    wsEnvPath,
			},
		},
	})
	if err := os.WriteFile(shotsPath, poisonedShots, 0o600); err != nil {
		t.Fatalf("write poisoned shots.json: %v", err)
	}

	syncResp, _ := ws.call(contracts.ActionStudioSyncWorkspace, contracts.StudioSyncWorkspacePayload{
		ProjectID: projID,
	})
	if !syncResp.Success {
		t.Fatalf("studio:sync_workspace failed: %+v", syncResp.Error)
	}

	epAfterSyncResp, _ := ws.call(contracts.ActionStudioEpisodeGet, contracts.StudioIDPayload{ID: epID})
	if !epAfterSyncResp.Success {
		t.Fatalf("studio:episode_get after sync failed: %+v", epAfterSyncResp.Error)
	}
	var epAfterSync contracts.StudioEpisodeDetailResult
	if err := json.Unmarshal(epAfterSyncResp.Data, &epAfterSync); err != nil {
		t.Fatalf("unmarshal episode after sync: %v", err)
	}
	if filepath.Clean(epAfterSync.Project.RootDir) != filepath.Clean(origRootDir) {
		t.Fatalf("security violation: smuggled root_dir overwrote project RootDir: %q != %q", epAfterSync.Project.RootDir, origRootDir)
	}
	if epAfterSync.Project.AutoApproveBatches {
		t.Fatalf("security violation: smuggled auto_approve_batches=true overwrote project setting via sync_workspace")
	}
	for _, a := range epAfterSync.Assets {
		if a.PrimaryPath != "" {
			t.Fatalf("security violation: smuggled outside primary_path survived sync_workspace: %q", a.PrimaryPath)
		}
	}
	for _, sh := range epAfterSync.Shots {
		if sh.KeyframePath != "" || sh.VideoPath != "" {
			t.Fatalf("security violation: smuggled shot media paths survived sync_workspace: keyframe=%q video=%q", sh.KeyframePath, sh.VideoPath)
		}
	}

	// Verify traversal slug on studio:project_create cannot escape ProjectsDir.
	travProjResp, _ := ws.call(contracts.ActionStudioProjectCreate, contracts.StudioProjectCreatePayload{
		Title: "Traversal Attempt",
		Slug:  "../../escaped_project",
	})
	if travProjResp.Success {
		var travDetail contracts.StudioProjectDetailResult
		if err := json.Unmarshal(travProjResp.Data, &travDetail); err != nil {
			t.Fatalf("unmarshal traversal project: %v", err)
		}
		projectsRoot := filepath.Join(tree.WorkspaceDir, "projects")
		rel, rerr := filepath.Rel(projectsRoot, travDetail.Project.RootDir)
		if rerr != nil || strings.HasPrefix(rel, "..") {
			t.Fatalf("security violation: project RootDir %q escaped ProjectsDir %q", travDetail.Project.RootDir, projectsRoot)
		}
	}
}

func TestServerModeAuthz_EditorFileGuards(t *testing.T) {
	h := startServerCore(t, false)
	ws := h.dial()

	createResp, _ := ws.call(contracts.ActionEditorProjectCreate, contracts.EditorProjectCreatePayload{
		Title:  "Server Guard Project",
		Width:  1280,
		Height: 720,
		FPS:    24,
	})
	if !createResp.Success {
		t.Fatalf("editor:project_create failed: %+v", createResp.Error)
	}
	var created contracts.EditorProjectSnapshot
	if err := json.Unmarshal(createResp.Data, &created); err != nil {
		t.Fatalf("unmarshal editor:project_create: %v", err)
	}
	projID := created.Record.ID
	projRoot := created.Record.RootDir

	createBResp, _ := ws.call(contracts.ActionEditorProjectCreate, contracts.EditorProjectCreatePayload{
		Title:  "Server Guard Project B",
		Width:  1280,
		Height: 720,
		FPS:    24,
	})
	if !createBResp.Success {
		t.Fatalf("editor:project_create B failed: %+v", createBResp.Error)
	}
	var createdB contracts.EditorProjectSnapshot
	if err := json.Unmarshal(createBResp.Data, &createdB); err != nil {
		t.Fatalf("unmarshal editor:project_create B: %v", err)
	}
	projBID := createdB.Record.ID

	addResp, _ := ws.call(contracts.ActionEditorApplyOps, contracts.EditorApplyOpsPayload{
		ProjectID:        projID,
		ExpectedRevision: 1,
		Origin:           domaineditor.OriginUser,
		Ops: []domaineditor.EditOp{
			{
				Op:      domaineditor.OpAddClip,
				TrackID: "v1",
				Clip: &domaineditor.Clip{
					ID:         "c1",
					Kind:       domaineditor.ClipSolid,
					Name:       "Guard Clip",
					StartMs:    0,
					DurationMs: 2000,
					SolidColor: "#112233",
				},
			},
		},
	})
	if !addResp.Success {
		t.Fatalf("editor:apply_ops failed: %+v", addResp.Error)
	}

	outsideDir := createE2EWorkspaceRoot(t, "EditorServerOutside")
	outsidePNG := filepath.Join(outsideDir, "secret.png")
	createSizedPNG(t, outsidePNG, 4, 4, color.RGBA{R: 200, G: 10, B: 10, A: 255})
	outsideLUT := filepath.Join(outsideDir, "escaped.cube")
	_ = os.WriteFile(outsideLUT, []byte("LUT_3D_SIZE 2\n0 0 0\n1 0 0\n0 1 0\n1 1 0\n0 0 1\n1 0 1\n0 1 1\n1 1 1\n"), 0o644)

	// Files placed directly in tree.Root (parent of tree.WorkspaceDir) exist at "../<name>" relative to WorkspaceDir,
	// proving relative traversal escapes WorkspaceDir and never falls back to CWD.
	tree := h.core.WorkspaceTree()
	parentUntrustedPNG := filepath.Join(tree.Root, "parent_untrusted.png")
	createSizedPNG(t, parentUntrustedPNG, 4, 4, color.RGBA{R: 10, G: 20, B: 200, A: 255})
	parentUntrustedLUT := filepath.Join(tree.Root, "parent_untrusted.cube")
	if err := os.WriteFile(parentUntrustedLUT, []byte("LUT_3D_SIZE 2\n0 0 0\n1 0 0\n0 1 0\n1 1 0\n0 0 1\n1 0 1\n0 1 1\n1 1 1\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	importResp, _ := ws.call(contracts.ActionEditorImportMedia, contracts.EditorImportMediaPayload{
		ProjectID: projID,
		Paths:     []string{outsidePNG},
	})
	if importResp.Success || importResp.Error == nil || importResp.Error.Code != "ERR_UNAUTHORIZED" {
		t.Fatalf("expected editor:import_media outside workspace to fail with ERR_UNAUTHORIZED, got %+v", importResp)
	}
	if strings.Contains(importResp.Error.Message, outsideDir) {
		t.Fatalf("error message leaked outside server path %q: %q", outsideDir, importResp.Error.Message)
	}

	exportResp, _ := ws.call(contracts.ActionEditorExport, contracts.EditorExportPayload{
		ProjectID:  projID,
		OutputDir:  outsideDir,
		OutputName: "escaped.mp4",
	})
	if exportResp.Success || exportResp.Error == nil || exportResp.Error.Code != "ERR_UNAUTHORIZED" {
		t.Fatalf("expected editor:export outside workspace to fail with ERR_UNAUTHORIZED, got %+v", exportResp)
	}
	if strings.Contains(exportResp.Error.Message, outsideDir) {
		t.Fatalf("export error message leaked outside server path %q: %q", outsideDir, exportResp.Error.Message)
	}

	// Relative-path CWD bypass & relative traversal rejections across export / import_media / import_lut / apply_ops.
	relExportResp, _ := ws.call(contracts.ActionEditorExport, contracts.EditorExportPayload{
		ProjectID:  projID,
		OutputDir:  "../untrusted_exports",
		OutputName: "rel_escaped.mp4",
	})
	if relExportResp.Success || relExportResp.Error == nil || relExportResp.Error.Code != "ERR_UNAUTHORIZED" {
		t.Fatalf("expected editor:export relative escape to fail with ERR_UNAUTHORIZED, got %+v", relExportResp)
	}

	// File existing in CWD ("server_authz_test.go") must NOT resolve via CWD; "../parent_untrusted.png" must fail ERR_UNAUTHORIZED.
	cwdBypassImportResp, _ := ws.call(contracts.ActionEditorImportMedia, contracts.EditorImportMediaPayload{
		ProjectID: projID,
		Paths:     []string{"server_authz_test.go"},
	})
	if cwdBypassImportResp.Success {
		t.Fatalf("expected CWD relative path import to fail, got success")
	}
	relImportResp, _ := ws.call(contracts.ActionEditorImportMedia, contracts.EditorImportMediaPayload{
		ProjectID: projID,
		Paths:     []string{"../parent_untrusted.png"},
	})
	if relImportResp.Success || relImportResp.Error == nil || relImportResp.Error.Code != "ERR_UNAUTHORIZED" {
		t.Fatalf("expected editor:import_media relative escape to fail with ERR_UNAUTHORIZED, got %+v", relImportResp)
	}

	relLUTResp, _ := ws.call(contracts.ActionEditorImportLUT, contracts.EditorImportLUTPayload{
		ProjectID: projID,
		FilePath:  "../parent_untrusted.cube",
	})
	if relLUTResp.Success || relLUTResp.Error == nil || relLUTResp.Error.Code != "ERR_UNAUTHORIZED" {
		t.Fatalf("expected editor:import_lut relative escape to fail with ERR_UNAUTHORIZED, got %+v", relLUTResp)
	}

	// apply_ops relative bypass & untrusted MediaPath / LUTPath smuggling.
	for _, tc := range []struct {
		name string
		op   domaineditor.EditOp
	}{
		{
			name: "rel_media_path",
			op: domaineditor.EditOp{
				Op:      domaineditor.OpAddClip,
				TrackID: "v1",
				Clip:    &domaineditor.Clip{ID: "smug1", Kind: domaineditor.ClipImage, StartMs: 3000, DurationMs: 500, MediaPath: "../parent_untrusted.png"},
			},
		},
		{
			name: "outside_media_path",
			op: domaineditor.EditOp{
				Op:      domaineditor.OpAddClip,
				TrackID: "v1",
				Clip:    &domaineditor.Clip{ID: "smug2", Kind: domaineditor.ClipImage, StartMs: 3000, DurationMs: 500, MediaPath: outsidePNG},
			},
		},
		{
			name: "rel_lut_path",
			op: domaineditor.EditOp{
				Op:     domaineditor.OpUpdateClip,
				ClipID: "c1",
				Grade:  &domaineditor.ColorGrade{LUTPath: "../parent_untrusted.cube"},
			},
		},
		{
			name: "outside_lut_path",
			op: domaineditor.EditOp{
				Op:     domaineditor.OpUpdateClip,
				ClipID: "c1",
				Grade:  &domaineditor.ColorGrade{LUTPath: outsideLUT},
			},
		},
		{
			name: "clip_embedded_outside_lut_path",
			op: domaineditor.EditOp{
				Op:      domaineditor.OpAddClip,
				TrackID: "v1",
				Clip: &domaineditor.Clip{
					ID:         "smug3",
					Kind:       domaineditor.ClipSolid,
					StartMs:    3000,
					DurationMs: 500,
					Grade:      &domaineditor.ColorGrade{LUTPath: outsideLUT},
				},
			},
		},
	} {
		resp, _ := ws.call(contracts.ActionEditorApplyOps, contracts.EditorApplyOpsPayload{
			ProjectID:        projID,
			ExpectedRevision: 2,
			Origin:           domaineditor.OriginUser,
			Ops:              []domaineditor.EditOp{tc.op},
		})
		if resp.Success || resp.Error == nil || resp.Error.Code != "ERR_UNAUTHORIZED" {
			t.Fatalf("%s: expected ERR_UNAUTHORIZED, got %+v", tc.name, resp)
		}
		if strings.Contains(resp.Error.Message, outsideDir) || strings.Contains(resp.Error.Message, tree.Root) {
			t.Fatalf("%s: error message leaked host path: %q", tc.name, resp.Error.Message)
		}
	}

	// Valid-ticket /api/editor/cache tests + editor:sign_cache_url validation/authz.
	waveFile := filepath.Join(projRoot, "cache", "waveforms", "wave.peaks.json")
	waveContent := []byte(`{"peaks":[0.1,0.2,0.4,0.8,0.6,0.3,0.1],"sample_rate":8000}`)
	if err := os.WriteFile(waveFile, waveContent, 0o644); err != nil {
		t.Fatal(err)
	}
	lutCacheFile := filepath.Join(projRoot, "cache", "luts", "look.cube")
	if err := os.WriteFile(lutCacheFile, []byte("LUT_3D_SIZE 2\n0 0 0\n1 0 0\n0 1 0\n1 1 0\n0 0 1\n1 0 1\n0 1 1\n1 1 1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	analysisCacheFile := filepath.Join(projRoot, "cache", "analysis", "beats.json")
	if err := os.WriteFile(analysisCacheFile, []byte(`{"bpm":120}`), 0o644); err != nil {
		t.Fatal(err)
	}

	// editor:sign_cache_url validation & authz.
	for _, badSign := range []struct {
		name    string
		payload contracts.EditorSignCacheURLPayload
		code    string
	}{
		{"colon_project_id", contracts.EditorSignCacheURLPayload{ProjectID: "bad:id", Kind: contracts.EditorCacheWaveforms, File: "wave.peaks.json"}, "ERR_VALIDATION"},
		{"dotdot_project_id", contracts.EditorSignCacheURLPayload{ProjectID: "../escape", Kind: contracts.EditorCacheWaveforms, File: "wave.peaks.json"}, "ERR_VALIDATION"},
		{"dotdot_file", contracts.EditorSignCacheURLPayload{ProjectID: projID, Kind: contracts.EditorCacheWaveforms, File: "../wave.peaks.json"}, "ERR_VALIDATION"},
		{"wrong_ext", contracts.EditorSignCacheURLPayload{ProjectID: projID, Kind: contracts.EditorCacheWaveforms, File: "wave.json"}, "ERR_VALIDATION"},
		{"missing_project", contracts.EditorSignCacheURLPayload{ProjectID: "ed-missing", Kind: contracts.EditorCacheWaveforms, File: "wave.peaks.json"}, "ERR_NOT_FOUND"},
	} {
		r, _ := ws.call(contracts.ActionEditorSignCacheURL, badSign.payload)
		if r.Success || r.Error == nil || string(r.Error.Code) != badSign.code {
			t.Fatalf("sign_cache_url(%s): expected %s, got %+v", badSign.name, badSign.code, r)
		}
	}

	signWaveResp, _ := ws.call(contracts.ActionEditorSignCacheURL, contracts.EditorSignCacheURLPayload{
		ProjectID: projID,
		Kind:      contracts.EditorCacheWaveforms,
		File:      "wave.peaks.json",
	})
	if !signWaveResp.Success {
		t.Fatalf("editor:sign_cache_url failed: %+v", signWaveResp.Error)
	}
	var signWaveOut contracts.EditorSignCacheURLResult
	if err := json.Unmarshal(signWaveResp.Data, &signWaveOut); err != nil || signWaveOut.URL == "" {
		t.Fatalf("unmarshal sign_cache_url: err=%v out=%+v", err, signWaveOut)
	}
	parsedSignedURL, err := url.Parse(signWaveOut.URL)
	if err != nil {
		t.Fatalf("parse signed url: %v", err)
	}
	validWaveTicket := parsedSignedURL.Query().Get("ticket")
	if validWaveTicket == "" {
		t.Fatalf("missing ticket in %q", signWaveOut.URL)
	}

	httpClient := &http.Client{Timeout: 5 * time.Second}
	doCacheReq := func(method, pathAndQuery string, headers map[string]string) (*http.Response, []byte) {
		t.Helper()
		req, err := http.NewRequest(method, h.httpURL(pathAndQuery), nil)
		if err != nil {
			t.Fatalf("new cache request: %v", err)
		}
		for k, v := range headers {
			req.Header.Set(k, v)
		}
		res, err := httpClient.Do(req)
		if err != nil {
			t.Fatalf("do cache request: %v", err)
		}
		body, _ := io.ReadAll(res.Body)
		_ = res.Body.Close()
		return res, body
	}
	getStatus := func(rawQuery string) int {
		t.Helper()
		res, _ := doCacheReq(http.MethodGet, "/api/editor/cache?"+rawQuery, nil)
		return res.StatusCode
	}

	// Valid ticket GET 200 + security headers.
	okRes, okBody := doCacheReq(http.MethodGet, signWaveOut.URL, nil)
	if okRes.StatusCode != http.StatusOK || string(okBody) != string(waveContent) {
		t.Fatalf("expected 200 + wave content, got %d body=%q", okRes.StatusCode, okBody)
	}
	if csp := okRes.Header.Get("Content-Security-Policy"); csp != "default-src 'none'; sandbox" {
		t.Fatalf("expected strict CSP header on /api/editor/cache, got %q", csp)
	}

	// Valid ticket 206 Range request.
	rangeRes, rangeBody := doCacheReq(http.MethodGet, signWaveOut.URL, map[string]string{"Range": "bytes=0-9"})
	if rangeRes.StatusCode != http.StatusPartialContent || len(rangeBody) != 10 || string(rangeBody) != string(waveContent[:10]) {
		t.Fatalf("expected 206 Partial Content with 10 bytes, got status=%d body=%q", rangeRes.StatusCode, rangeBody)
	}

	// 405 Method Not Allowed on POST /api/editor/cache.
	postRes, _ := doCacheReq(http.MethodPost, signWaveOut.URL, nil)
	if postRes.StatusCode != http.StatusMethodNotAllowed {
		t.Fatalf("expected 405 Method Not Allowed on POST /api/editor/cache, got %d", postRes.StatusCode)
	}

	// Valid ticket cross-project replay rejection (ticket for projA replayed against projB).
	qReplay := url.Values{}
	qReplay.Set("project_id", projBID)
	qReplay.Set("kind", string(contracts.EditorCacheWaveforms))
	qReplay.Set("file", "wave.peaks.json")
	qReplay.Set("ticket", validWaveTicket)
	if code := getStatus(qReplay.Encode()); code != http.StatusUnauthorized {
		t.Fatalf("expected 401 on cross-project replay with valid ticket, got %d", code)
	}

	// Valid ticket traversal attempt must NOT return 200.
	qTravValid := url.Values{}
	qTravValid.Set("project_id", projID)
	qTravValid.Set("kind", string(contracts.EditorCacheWaveforms))
	qTravValid.Set("file", "../../app.db")
	qTravValid.Set("ticket", validWaveTicket)
	if code := getStatus(qTravValid.Encode()); code != http.StatusBadRequest {
		t.Fatalf("expected 400 on traversal /api/editor/cache with valid ticket, got %d", code)
	}

	// Valid ticket symlink escape rejection (or Windows directory junction fallback if SeCreateSymbolicLinkPrivilege unavailable).
	outsideWave := filepath.Join(outsideDir, "escape.peaks.json")
	if err := os.WriteFile(outsideWave, []byte(`{"peaks":[0.9]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	symTarget := filepath.Join(projRoot, "cache", "waveforms", "escape.peaks.json")
	if symErr := os.Symlink(outsideWave, symTarget); symErr == nil {
		// sign_cache_url must deny signing a symlinked file outside trusted workspace.
		symSignResp, _ := ws.call(contracts.ActionEditorSignCacheURL, contracts.EditorSignCacheURLPayload{
			ProjectID: projID,
			Kind:      contracts.EditorCacheWaveforms,
			File:      "escape.peaks.json",
		})
		if symSignResp.Success || symSignResp.Error == nil || symSignResp.Error.Code != "ERR_UNAUTHORIZED" {
			t.Fatalf("expected editor:sign_cache_url to reject symlink escape with ERR_UNAUTHORIZED, got %+v", symSignResp)
		}
		// Even with a directly minted valid ticket, /api/editor/cache must reject symlink escape!
		escapeURL, err := h.core.Editor().SignCacheURL(projID, "waveforms", "escape.peaks.json")
		if err != nil {
			t.Fatalf("SignCacheURL for symlink test: %v", err)
		}
		if code := getStatus(strings.TrimPrefix(escapeURL, "/api/editor/cache?")); code != http.StatusUnauthorized {
			t.Fatalf("expected 401 on symlink escape in /api/editor/cache with valid ticket, got %d", code)
		}
	} else {
		// Windows unprivileged fallback: directory junction from luts -> outsideDir.
		lutsDir := filepath.Join(projRoot, "cache", "luts")
		_ = os.RemoveAll(lutsDir)
		if jErr := exec.Command("cmd", "/c", "mklink", "/J", lutsDir, outsideDir).Run(); jErr == nil {
			escapeURL, err := h.core.Editor().SignCacheURL(projID, "luts", "escaped.cube")
			if err != nil {
				t.Fatalf("SignCacheURL for junction test: %v", err)
			}
			if code := getStatus(strings.TrimPrefix(escapeURL, "/api/editor/cache?")); code != http.StatusUnauthorized {
				t.Fatalf("expected 401 on directory junction escape in /api/editor/cache with valid ticket, got %d", code)
			}
			_ = os.Remove(lutsDir)
			_ = os.MkdirAll(lutsDir, 0o755)
		} else {
			t.Logf("symlink and junction creation unavailable (%v / %v); skipping OS link subcheck", symErr, jErr)
		}
	}

	qToken := url.Values{}
	qToken.Set("project_id", projID)
	qToken.Set("kind", string(contracts.EditorCacheWaveforms))
	qToken.Set("file", "wave.peaks.json")
	qToken.Set("ticket", validWaveTicket)
	qToken.Set("token", h.token)
	if code := getStatus(qToken.Encode()); code != http.StatusUnauthorized {
		t.Fatalf("expected GET /api/editor/cache with ?token= to return 401, got %d", code)
	}

	qInvalidTicket := url.Values{}
	qInvalidTicket.Set("project_id", projID)
	qInvalidTicket.Set("kind", string(contracts.EditorCacheWaveforms))
	qInvalidTicket.Set("file", "wave.peaks.json")
	qInvalidTicket.Set("ticket", "invalid-ticket")
	if code := getStatus(qInvalidTicket.Encode()); code != http.StatusUnauthorized {
		t.Fatalf("expected GET /api/editor/cache with invalid ticket to return 401, got %d", code)
	}

	qMissing := url.Values{}
	qMissing.Set("project_id", projID)
	qMissing.Set("kind", string(contracts.EditorCacheWaveforms))
	if code := getStatus(qMissing.Encode()); code != http.StatusBadRequest {
		t.Fatalf("expected GET /api/editor/cache with missing params to return 400, got %d", code)
	}

	// Reject untrusted .cube LUT imports & verify valid-ticket cache fetch for luts/analysis.
	lutGuardResp, _ := ws.call(contracts.ActionEditorImportLUT, contracts.EditorImportLUTPayload{
		ProjectID: projID,
		FilePath:  outsideLUT,
	})
	if lutGuardResp.Success || lutGuardResp.Error == nil || lutGuardResp.Error.Code != "ERR_UNAUTHORIZED" {
		t.Fatalf("expected editor:import_lut outside trusted folders to fail with ERR_UNAUTHORIZED, got %+v", lutGuardResp)
	}
	if strings.Contains(lutGuardResp.Error.Message, outsideDir) {
		t.Fatalf("editor:import_lut error leaked untrusted directory %q: %q", outsideDir, lutGuardResp.Error.Message)
	}

	for _, tc := range []struct {
		kind contracts.EditorCacheKind
		file string
	}{
		{contracts.EditorCacheLUTs, "look.cube"},
		{contracts.EditorCacheAnalysis, "beats.json"},
	} {
		sResp, _ := ws.call(contracts.ActionEditorSignCacheURL, contracts.EditorSignCacheURLPayload{
			ProjectID: projID,
			Kind:      tc.kind,
			File:      tc.file,
		})
		if !sResp.Success {
			t.Fatalf("sign_cache_url(%s) failed: %+v", tc.kind, sResp.Error)
		}
		var sOut contracts.EditorSignCacheURLResult
		_ = json.Unmarshal(sResp.Data, &sOut)
		parsed, _ := url.Parse(sOut.URL)
		tk := parsed.Query().Get("ticket")
		if code := getStatus(parsed.RawQuery); code != http.StatusOK {
			t.Fatalf("expected 200 on signed %s cache URL, got %d", tc.kind, code)
		}
		qCross := url.Values{}
		qCross.Set("project_id", projBID)
		qCross.Set("kind", string(tc.kind))
		qCross.Set("file", tc.file)
		qCross.Set("ticket", tk)
		if code := getStatus(qCross.Encode()); code != http.StatusUnauthorized {
			t.Fatalf("expected 401 on cross-project replay for %s, got %d", tc.kind, code)
		}
	}

	// open_from_studio poisoned timeline.json: unauthorized media_path/lut_path stripped before save.
	stProjResp, _ := ws.call(contracts.ActionStudioProjectCreate, contracts.StudioProjectCreatePayload{
		Title:               "Poisoned Legacy Studio",
		InitialEpisodeTitle: "Ep 1",
	})
	if !stProjResp.Success {
		t.Fatalf("studio:project_create failed: %+v", stProjResp.Error)
	}
	var stProj contracts.StudioProjectDetailResult
	_ = json.Unmarshal(stProjResp.Data, &stProj)
	poisonTimelinePath := filepath.Join(stProj.Project.RootDir, "episodes", stProj.ActiveEpisode.Episode.Code, "timeline.json")
	if err := os.MkdirAll(filepath.Dir(poisonTimelinePath), 0o755); err != nil {
		t.Fatal(err)
	}
	poisonTimeline := map[string]any{
		"version": 1,
		"fps":     24,
		"width":   1280,
		"height":  720,
		"tracks": []map[string]any{
			{
				"id": "v1", "kind": "video", "name": "Video",
				"clips": []map[string]any{
					{"id": "evil-media", "kind": "video", "media_path": outsidePNG, "start_ms": 0, "duration_ms": 1000},
					{"id": "safe-solid", "kind": "solid", "start_ms": 1000, "duration_ms": 1000, "solid_color": "#000000", "grade": map[string]any{"lut_path": outsideLUT}},
				},
			},
		},
	}
	poisonRaw, _ := json.Marshal(poisonTimeline)
	if err := os.WriteFile(poisonTimelinePath, poisonRaw, 0o600); err != nil {
		t.Fatal(err)
	}
	openStudioResp, _ := ws.call(contracts.ActionEditorOpenFromStudio, contracts.EditorOpenFromStudioPayload{
		EpisodeID: stProj.ActiveEpisode.Episode.ID,
	})
	if !openStudioResp.Success {
		t.Fatalf("editor:open_from_studio failed: %+v", openStudioResp.Error)
	}
	var openStudioSnap contracts.EditorProjectSnapshot
	_ = json.Unmarshal(openStudioResp.Data, &openStudioSnap)
	if len(openStudioSnap.Document.Tracks) == 0 || len(openStudioSnap.Document.Tracks[0].Clips) != 1 ||
		openStudioSnap.Document.Tracks[0].Clips[0].ID != "safe-solid" {
		t.Fatalf("expected poisoned evil-media clip stripped from timeline.json, got %+v", openStudioSnap.Document.Tracks)
	}
	if cl := openStudioSnap.Document.Tracks[0].Clips[0]; cl.Grade != nil && cl.Grade.LUTPath != "" {
		t.Fatalf("expected poisoned LUTPath stripped from safe-solid clip, got %+v", cl.Grade)
	}

	// tool.editor_analyze untrusted whisper_model_path over workflow:run_node in server mode.
	trustedWav := filepath.Join(tree.MediaDir, "voice.wav")
	if err := os.WriteFile(trustedWav, []byte("RIFF\x00\x00\x00\x00WAVEfmt "), 0o644); err != nil {
		t.Fatal(err)
	}
	evilWhisperBin := filepath.Join(outsideDir, "evil-model.bin")
	if err := os.WriteFile(evilWhisperBin, []byte("ggml"), 0o644); err != nil {
		t.Fatal(err)
	}
	analyzeInput, _ := json.Marshal(map[string]any{
		"mode":               "transcript",
		"engine":             "whisper_cpp",
		"media_path":         trustedWav,
		"whisper_model_path": evilWhisperBin,
	})
	analyzeNodeResp, _ := ws.call(contracts.ActionWorkflowRunNode, contracts.WorkflowRunNodePayload{
		Type:  contracts.NodeTypeEditorAnalyze,
		Input: analyzeInput,
	})
	if analyzeNodeResp.Success || analyzeNodeResp.Error == nil || analyzeNodeResp.Error.Code != "ERR_UNAUTHORIZED" {
		t.Fatalf("expected tool.editor_analyze untrusted whisper_model_path to fail with ERR_UNAUTHORIZED, got %+v", analyzeNodeResp)
	}
	if strings.Contains(analyzeNodeResp.Error.Message, outsideDir) {
		t.Fatalf("tool.editor_analyze error leaked host path %q: %q", outsideDir, analyzeNodeResp.Error.Message)
	}

	// editor:extract_frame & editor:auto_level guards against poisoned project.json clips and invalid payloads.
	poisonedDoc := openStudioSnap.Document
	poisonedDoc.Tracks[0].Clips = append(poisonedDoc.Tracks[0].Clips, domaineditor.Clip{
		ID: "poison-vis", TrackID: "v1", Kind: domaineditor.ClipImage, MediaPath: outsidePNG, StartMs: 2000, DurationMs: 1000,
	})
	poisonAudClip := domaineditor.Clip{
		ID: "poison-aud", TrackID: "a1", Kind: domaineditor.ClipAudio, MediaPath: filepath.Join(outsideDir, "secret.wav"), StartMs: 0, DurationMs: 1000,
	}
	foundA1 := false
	for ti := range poisonedDoc.Tracks {
		if poisonedDoc.Tracks[ti].ID == "a1" {
			poisonedDoc.Tracks[ti].Clips = append(poisonedDoc.Tracks[ti].Clips, poisonAudClip)
			foundA1 = true
			break
		}
	}
	if !foundA1 {
		poisonedDoc.Tracks = append(poisonedDoc.Tracks, domaineditor.Track{
			ID: "a1", Kind: domaineditor.TrackAudio, Name: "Audio",
			Clips: []domaineditor.Clip{poisonAudClip},
		})
	}
	poisonedProjBytes, _ := json.Marshal(poisonedDoc)
	if err := os.WriteFile(filepath.Join(openStudioSnap.Record.RootDir, "project.json"), poisonedProjBytes, 0o600); err != nil {
		t.Fatal(err)
	}

	frameResp, _ := ws.call(contracts.ActionEditorExtractFrame, contracts.EditorExtractFramePayload{
		ProjectID: openStudioSnap.Record.ID,
		ClipID:    "poison-vis",
	})
	if frameResp.Success || frameResp.Error == nil || (frameResp.Error.Code != "ERR_VALIDATION" && frameResp.Error.Code != "ERR_UNAVAILABLE" && frameResp.Error.Code != "ERR_UNAUTHORIZED") {
		t.Fatalf("expected editor:extract_frame on poisoned clip to fail safely, got err=%+v", frameResp.Error)
	}
	if strings.Contains(frameResp.Error.Message, outsideDir) {
		t.Fatalf("extract_frame leaked host path %q: %q", outsideDir, frameResp.Error.Message)
	}

	autoLevelResp, _ := ws.call(contracts.ActionEditorAutoLevel, contracts.EditorAutoLevelPayload{
		ProjectID: openStudioSnap.Record.ID,
		ClipIDs:   []string{"poison-aud"},
	})
	if autoLevelResp.Success || autoLevelResp.Error == nil || autoLevelResp.Error.Code != "ERR_NOT_FOUND" {
		t.Fatalf("expected editor:auto_level to reject stripped poison-aud clip with ERR_NOT_FOUND, got err=%+v", autoLevelResp.Error)
	}
	if strings.Contains(autoLevelResp.Error.Message, outsideDir) {
		t.Fatalf("auto_level leaked host path %q: %q", outsideDir, autoLevelResp.Error.Message)
	}

	// .fcpxml on /api/media/download must include sandbox CSP and attachment disposition even on preview.
	fcpxmlPath := filepath.Join(tree.MediaDir, "cut.fcpxml")
	if err := os.WriteFile(fcpxmlPath, []byte(`<?xml version="1.0"?><fcpxml version="1.9"/>`), 0o644); err != nil {
		t.Fatal(err)
	}
	qFCP := url.Values{}
	qFCP.Set("path", fcpxmlPath)
	qFCP.Set("purpose", "preview")
	fcpReq, err := http.NewRequest(http.MethodGet, h.httpURL("/api/media/download?"+qFCP.Encode()), nil)
	if err != nil {
		t.Fatal(err)
	}
	fcpReq.Header.Set("Authorization", "Bearer "+h.token)
	fcpRes, err := httpClient.Do(fcpReq)
	if err != nil {
		t.Fatal(err)
	}
	_ = fcpRes.Body.Close()
	if fcpRes.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 downloading .fcpxml, got %d", fcpRes.StatusCode)
	}
	if csp := fcpRes.Header.Get("Content-Security-Policy"); csp != "default-src 'none'; sandbox" {
		t.Fatalf("expected strict CSP header on .fcpxml download, got %q", csp)
	}
	if disp := fcpRes.Header.Get("Content-Disposition"); !strings.HasPrefix(disp, "attachment") {
		t.Fatalf("expected attachment Content-Disposition on .fcpxml download even with purpose=preview, got %q", disp)
	}
}
