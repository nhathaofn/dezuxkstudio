package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	domainagent "app/internal/domain/agent"
	"app/internal/fsutil"
	"app/internal/proc"
)

func agyAPIKeyPath(profileRoot string) string {
	return filepath.Join(profileRoot, "gemini_api_key")
}

func (ps profileSecrets) loadAgyAPIKey(profileRoot string) string {
	if profileRoot == "" {
		return ""
	}
	return ps.read(agyAPIKeyPath(profileRoot)) // OS credential store
}

// probeAgyAuthCLI checks Antigravity authentication:
//   - If an isolated Gemini API key is configured, returns API key auth without touching host Antigravity.
//   - Otherwise runs `agy login --status` on the host environment (1:1 with the user's computer) with
//     GEMINI_API_KEY/GOOGLE_API_KEY stripped so it strictly verifies native Google OAuth subscription auth.
func (ps profileSecrets) probeAgyAuthCLI(ctx context.Context, executable, profileRoot string) (domainagent.AuthState, string) {
	if profileRoot != "" && ps.loadAgyAPIKey(profileRoot) != "" {
		return domainagent.AuthAuthenticated, "Isolated Gemini API key"
	}
	if executable == "" {
		return domainagent.AuthUnknown, ""
	}
	cmd := proc.Command(ctx, executable, "login", "--status")
	cmd.Env = providerEnv(domainagent.ProviderAntigravity, nil)
	out, err := cmd.CombinedOutput()
	if ctx.Err() != nil {
		return domainagent.AuthUnknown, ""
	}
	text := strings.TrimSpace(string(out))
	lower := strings.ToLower(text)
	if err != nil || strings.Contains(lower, "not signed in") || strings.Contains(lower, "not logged in") {
		return domainagent.AuthUnauthenticated, ""
	}
	if line := firstLineTrimmed(text); line != "" {
		return domainagent.AuthAuthenticated, line
	}
	return domainagent.AuthAuthenticated, "Google OAuth"
}

func (ps profileSecrets) saveAgyAPIKey(profileRoot, apiKey string) error {
	if profileRoot == "" {
		return fmt.Errorf("agent: antigravity profile root is required")
	}
	trimmed := strings.TrimSpace(apiKey)
	if trimmed == "" {
		return fmt.Errorf("gemini API key cannot be empty")
	}
	if err := os.MkdirAll(profileRoot, 0o700); err != nil {
		return fmt.Errorf("agent: create antigravity profile dir: %w", err)
	}
	if err := ps.write(agyAPIKeyPath(profileRoot), trimmed); err != nil {
		return fmt.Errorf("agent: store isolated gemini api key: %w", err)
	}
	return nil
}

func (ps profileSecrets) clearAgyAPIKey(profileRoot string) {
	if profileRoot == "" {
		return
	}
	ps.remove(agyAPIKeyPath(profileRoot))
}

// agyUsesIsolatedAPIKey reports whether Antigravity should run in isolated API key mode (either via
// an explicit linked provider credential or a stored isolated Gemini API key).
func (s *Service) agyUsesIsolatedAPIKey(profileRoot string, hasLinked bool) bool {
	return hasLinked || s.secrets.loadAgyAPIKey(profileRoot) != ""
}

// prepareAgyIsolatedProfile creates an isolated HOME and settings.json with modelProvider="gemini" for
// API key mode so Antigravity never reads or falls back to the host Google OAuth subscription.
func (ps profileSecrets) prepareAgyIsolatedProfile(profileRoot, mcpURL, mcpToken string, devMode bool) (string, map[string]string, error) {
	if profileRoot == "" {
		return "", nil, fmt.Errorf("agent: antigravity profile root is required")
	}
	homeDir := filepath.Join(profileRoot, "home")
	geminiDir := filepath.Join(homeDir, ".gemini")
	geminiConfigDir := filepath.Join(geminiDir, "config")
	cliDir := filepath.Join(geminiDir, "antigravity-cli")
	appDataDir := filepath.Join(homeDir, "AppData", "Roaming")
	localAppDataDir := filepath.Join(homeDir, "AppData", "Local")
	xdgConfigDir := filepath.Join(homeDir, ".config")
	xdgDataDir := filepath.Join(homeDir, ".local", "share")

	for _, dir := range []string{homeDir, geminiDir, geminiConfigDir, cliDir, appDataDir, localAppDataDir, xdgConfigDir, xdgDataDir} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return "", nil, fmt.Errorf("agent: create antigravity profile dir %s: %w", dir, err)
		}
	}

	// Write isolated MCP config pointing solely to DezuxkStudio's in-process HTTP MCP server.
	mcpCfg := map[string]any{
		"mcpServers": map[string]any{},
	}
	if mcpURL != "" && mcpToken != "" {
		mcpCfg["mcpServers"] = map[string]any{
			mcpServerName: map[string]any{
				"disabled":  false,
				"serverUrl": mcpURL,
				"headers": map[string]string{
					"Authorization": "Bearer " + mcpToken,
				},
			},
		}
	}
	mcpBytes, err := json.MarshalIndent(mcpCfg, "", "  ")
	if err != nil {
		return "", nil, err
	}
	if err := fsutil.WriteFileAtomic(filepath.Join(geminiConfigDir, "mcp_config.json"), mcpBytes, 0o600); err != nil {
		return "", nil, fmt.Errorf("agent: write isolated mcp_config.json: %w", err)
	}

	// Force modelProvider="gemini" so API key mode never reads the host OS keyring behind the user's back.
	settingsCfg := map[string]any{
		"enableTelemetry": false,
		"toolPermission":  "request-review",
		"modelProvider":   "gemini",
	}
	if devMode {
		settingsCfg["toolPermission"] = "auto"
	} else {
		settingsCfg["permissions"] = map[string]any{
			"deny": []string{
				"command(*)",
				"run_command(*)",
				"send_command_input(*)",
				"command_status(*)",
				"read_terminal(*)",
				"write_to_file(*)",
				"replace_file_content(*)",
				"multi_replace_file_content(*)",
				"view_file(*)",
				"view_file_outline(*)",
				"view_code_item(*)",
				"find_by_name(*)",
				"grep_search(*)",
				"list_dir(*)",
				"read_file(*)",
				"write_file(*)",
				"edit_file(*)",
			},
		}
	}
	settingsBytes, err := json.MarshalIndent(settingsCfg, "", "  ")
	if err != nil {
		return "", nil, err
	}
	if err := fsutil.WriteFileAtomic(filepath.Join(cliDir, "settings.json"), settingsBytes, 0o600); err != nil {
		return "", nil, fmt.Errorf("agent: write isolated settings.json: %w", err)
	}

	vol := filepath.VolumeName(homeDir)
	homePath := homeDir[len(vol):]
	envOverrides := map[string]string{
		"HOME":            homeDir,
		"USERPROFILE":     homeDir,
		"APPDATA":         appDataDir,
		"LOCALAPPDATA":    localAppDataDir,
		"XDG_CONFIG_HOME": xdgConfigDir,
		"XDG_DATA_HOME":   xdgDataDir,
	}
	if vol != "" {
		envOverrides["HOMEDRIVE"] = vol
		envOverrides["HOMEPATH"] = homePath
	}
	if apiKey := ps.loadAgyAPIKey(profileRoot); apiKey != "" {
		envOverrides["GEMINI_API_KEY"] = apiKey
	}
	return homeDir, envOverrides, nil
}

// agyIsolatedACPDirArgs returns absolute --gemini-dir and --app-data-dir flags for isolated API key mode.
func agyIsolatedACPDirArgs(profileRoot string) []string {
	if profileRoot == "" {
		return nil
	}
	geminiDir := filepath.Join(profileRoot, "home", ".gemini")
	appDataDir := filepath.Join(geminiDir, "antigravity-cli")
	return []string{"--gemini-dir", geminiDir, "--app-data-dir", appDataDir}
}

func cleanupAgyProfileToken(profileRoot string) {
	if profileRoot == "" {
		return
	}
	mcpFile := filepath.Join(profileRoot, "home", ".gemini", "config", "mcp_config.json")
	if _, err := os.Stat(mcpFile); err == nil {
		_ = fsutil.WriteFileAtomic(mcpFile, []byte("{\"mcpServers\":{}}\n"), 0o600)
	}
}

// loginAgyInteractive signs the host Antigravity CLI in using its official `agy login` command so
// authentication stays 1:1 with the computer's Antigravity installation.
func (s *Service) loginAgyInteractive(ctx context.Context, executable, profileRoot, method string) error {
	s.secrets.clearAgyAPIKey(profileRoot)
	env := providerEnv(domainagent.ProviderAntigravity, nil)
	if err := s.interactiveLoginWithMethod(ctx, domainagent.ProviderAntigravity, executable, env, method); err != nil {
		return err
	}
	if state, _ := s.probeAgy(ctx, executable, profileRoot); state != domainagent.AuthAuthenticated {
		return fmt.Errorf("antigravity login completed without an active session")
	}
	return nil
}

// logoutAgy clears either the isolated Gemini API key (API key mode) or signs out the host Antigravity
// CLI via `agy logout` (Subscription mode, after user confirmation).
func (ps profileSecrets) logoutAgy(ctx context.Context, executable, profileRoot string) error {
	hadAPIKey := profileRoot != "" && ps.loadAgyAPIKey(profileRoot) != ""
	ps.clearAgyAPIKey(profileRoot)
	cleanupAgyProfileToken(profileRoot)
	if hadAPIKey || executable == "" {
		return nil
	}
	cmd := proc.Command(ctx, executable, "logout")
	cmd.Env = providerEnv(domainagent.ProviderAntigravity, nil)
	out, err := cmd.CombinedOutput()
	lower := strings.ToLower(string(out))
	if err != nil && !strings.Contains(lower, "not signed in") && !strings.Contains(lower, "not logged in") {
		return fmt.Errorf("antigravity logout failed: %s", redactSecrets(strings.TrimSpace(string(out))))
	}
	return nil
}

// prepareAgySubProfileWithLink prepares the environment for a single Antigravity subagent run:
//   - Subscription mode: uses the host environment (zero token copying) with MCP passed via ACP session/new.
//   - API key mode: uses a disposable isolated home directory with modelProvider="gemini".
func (ps profileSecrets) prepareAgySubProfileWithLink(parentProfileRoot, subProfileRoot, mcpURL, mcpToken string, useLinkedSecret bool) (map[string]string, bool, func(), error) {
	if !useLinkedSecret && ps.loadAgyAPIKey(parentProfileRoot) == "" {
		// Subscription mode: share host Antigravity auth directly without copying credentials.
		return nil, false, func() {}, nil
	}
	if parentProfileRoot == "" || subProfileRoot == "" {
		return nil, false, func() {}, fmt.Errorf("agent: antigravity parent and subagent profile roots are required")
	}
	_, envOverrides, err := ps.prepareAgyIsolatedProfile(subProfileRoot, mcpURL, mcpToken, false)
	if err != nil {
		return nil, false, func() {}, err
	}
	cleanup := func() { _ = os.RemoveAll(subProfileRoot) }
	if !useLinkedSecret {
		if apiKey := ps.loadAgyAPIKey(parentProfileRoot); apiKey != "" {
			envOverrides["GEMINI_API_KEY"] = apiKey
		}
	}
	return envOverrides, true, cleanup, nil
}

func copyDirSkipping(srcRoot, dstRoot string, skipRel map[string]bool) error {
	if _, err := os.Stat(srcRoot); err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	return filepath.WalkDir(srcRoot, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, relErr := filepath.Rel(srcRoot, p)
		if relErr != nil || rel == "." {
			return relErr
		}
		slash := filepath.ToSlash(rel)
		if skipRel[slash] || d.Type()&os.ModeSymlink != 0 {
			return nil
		}
		target := filepath.Join(dstRoot, rel)
		if d.IsDir() {
			return os.MkdirAll(target, 0o700)
		}
		if err := os.MkdirAll(filepath.Dir(target), 0o700); err != nil {
			return err
		}
		if err := copyFileIfRegular(p, target); err != nil {
			return err
		}
		return nil
	})
}

func copyFileIfRegular(src, dst string) error {
	info, err := os.Lstat(src)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	if !info.Mode().IsRegular() {
		return nil
	}
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer func() { _ = in.Close() }()
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		_ = out.Close()
		return err
	}
	return out.Close()
}
