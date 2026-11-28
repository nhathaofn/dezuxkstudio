package config

import (
	"errors"
	"flag"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"app/internal/buildinfo"
)

func env(m map[string]string) func(string) (string, bool) {
	return func(k string) (string, bool) { v, ok := m[k]; return v, ok }
}

func writeFile(t *testing.T, dir, name, body string) string {
	t.Helper()
	p := filepath.Join(dir, name)
	if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestDefaultsAreValidForEveryMode(t *testing.T) {
	for _, m := range Modes() {
		c := Default(m)
		if m == ModeClient {
			c.Client.RemoteURL = "wss://example.com/ws"
		}
		if err := c.Validate(); err != nil {
			t.Errorf("mode %s: %v", m, err)
		}
	}
}

func TestLayerPrecedence(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, dir, FileName, `{"server":{"port":1111},"log":{"level":"warn"},"realtime":{"action_timeout":"7s"}}`)

	res, err := Load(Source{
		Mode:      ModeDesktop,
		ConfigDir: dir,
		EnvPrefix: "T_",
		LookupEnv: env(map[string]string{"T_SERVER_PORT": "2222", "T_LOG_LEVEL": "debug"}),
		Args:      []string{"--server-port=3333"},
	})
	if err != nil {
		t.Fatal(err)
	}
	c := res.Config
	if c.Server.Port != 3333 {
		t.Errorf("flag must win: port = %d", c.Server.Port)
	}
	if c.Log.Level != "debug" {
		t.Errorf("env must beat file: level = %s", c.Log.Level)
	}
	if c.Realtime.ActionTimeout != 7*time.Second {
		t.Errorf("file must beat default: timeout = %s", c.Realtime.ActionTimeout)
	}
	if res.File != filepath.Join(dir, FileName) {
		t.Errorf("file = %q", res.File)
	}
}

func TestFileErrorsAreReported(t *testing.T) {
	cases := map[string]string{
		"unknown key":  `{"server":{"prot":1}}`,
		"invalid json": `{"server":`,
		"bad type":     `{"server":{"port":"abc"}}`,
		"null":         `{"log":{"level":null}}`,
	}
	for name, body := range cases {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			writeFile(t, dir, FileName, body)
			if _, err := Load(Source{Mode: ModeDesktop, ConfigDir: dir}); err == nil {
				t.Fatal("expected error")
			}
		})
	}
}

func TestExplicitConfigMustExist(t *testing.T) {
	_, err := Load(Source{Mode: ModeDesktop, Args: []string{"--config", filepath.Join(t.TempDir(), "missing.json")}})
	if err == nil || !strings.Contains(err.Error(), "explicit config file") {
		t.Fatalf("err = %v", err)
	}
}

func TestEnvErrorsAreReported(t *testing.T) {
	_, err := Load(Source{Mode: ModeDesktop, EnvPrefix: "T_", LookupEnv: env(map[string]string{"T_SERVER_PORT": "x"})})
	if err == nil {
		t.Fatal("expected error for non-numeric env value")
	}
}

func TestHelpAndUnknownFlags(t *testing.T) {
	if _, err := Load(Source{Mode: ModeDesktop, Args: []string{"-h"}}); !errors.Is(err, flag.ErrHelp) {
		t.Fatalf("help: %v", err)
	}
	if _, err := Load(Source{Mode: ModeDesktop, Args: []string{"--nope"}}); err == nil {
		t.Fatal("unknown flag must fail")
	}
}

func TestValidationRules(t *testing.T) {
	cases := map[string]func(c *Config){
		"desktop non-loopback":              func(c *Config) { c.Server.Host = "0.0.0.0" },
		"server public no token":            func(c *Config) { c.Mode = ModeServer; c.Server.Host = "0.0.0.0" },
		"broadcast without token":           func(c *Config) { c.Mode = ModeServer; c.Server.EnableBroadcast = true },
		"client without remote":             func(c *Config) { c.Mode = ModeClient },
		"client http remote":                func(c *Config) { c.Mode = ModeClient; c.Client.RemoteURL = "http://x" },
		"client creds in url":               func(c *Config) { c.Mode = ModeClient; c.Client.RemoteURL = "ws://u:p@x/ws" },
		"wildcard origin desktop":           func(c *Config) { c.Server.AllowedOrigins = []string{"*"} },
		"window below minimum":              func(c *Config) { c.Desktop.Width = 100 },
		"bad colour":                        func(c *Config) { c.Desktop.Background = "red" },
		"db file with path":                 func(c *Config) { c.Storage.DBFile = "../x.db" },
		"http update feed":                  func(c *Config) { c.Update.FeedURL = "http://example.com/feed" },
		"zero timeout":                      func(c *Config) { c.Realtime.ActionTimeout = 0 },
		"zero long action timeout":          func(c *Config) { c.Realtime.LongActionTimeout = 0 },
		"unknown log level":                 func(c *Config) { c.Log.Level = "loud" },
		"port out of range":                 func(c *Config) { c.Server.Port = 70000 },
		"tiny max message":                  func(c *Config) { c.Realtime.MaxMessageBytes = 10 },
		"negative log backups":              func(c *Config) { c.Log.MaxBackups = -1 },
		"zero backups to keep":              func(c *Config) { c.Storage.BackupsToKeep = 0 },
		"zero diagnostics keep":             func(c *Config) { c.Diagnostics.Keep = 0 },
		"zero ready timeout":                func(c *Config) { c.Desktop.ReadyTimeout = 0 },
		"size smaller than minimum":         func(c *Config) { c.Desktop.Width = c.Desktop.MinWidth - 1 },
		"negative window width":             func(c *Config) { c.Desktop.Width = -1 },
		"height below minimum":              func(c *Config) { c.Desktop.Height = 100 },
		"height smaller than min":           func(c *Config) { c.Desktop.Height = c.Desktop.MinHeight - 1 },
		"zero max media upload bytes":       func(c *Config) { c.Server.MaxMediaUploadBytes = 0 },
		"negative max media upload bytes":   func(c *Config) { c.Server.MaxMediaUploadBytes = -1 },
		"zero media staging ttl":            func(c *Config) { c.Server.MediaStagingTTL = 0 },
		"zero media staging clean interval": func(c *Config) { c.Server.MediaStagingCleanupInterval = 0 },
		"zero max concurrent subagents":     func(c *Config) { c.Agent.MaxConcurrentSubagents = 0 },
		"negative max concurrent subagents": func(c *Config) { c.Agent.MaxConcurrentSubagents = -1 },
	}
	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			c := Default(ModeDesktop)
			mutate(c)
			if err := c.Validate(); err == nil {
				t.Fatal("expected validation error")
			}
		})
	}
}

func TestTokenFile(t *testing.T) {
	dir := t.TempDir()
	tokenPath := writeFile(t, dir, "token", "  s3cret \n")
	res, err := Load(Source{Mode: ModeServer, Args: []string{"--server-auth-token-file", tokenPath}})
	if err != nil {
		t.Fatal(err)
	}
	if res.Config.Server.AuthToken != "s3cret" {
		t.Fatalf("token = %q", res.Config.Server.AuthToken)
	}

	_, err = Load(Source{Mode: ModeServer, Args: []string{"--server-auth-token-file", tokenPath, "--server-auth-token", "x"}})
	if err == nil {
		t.Fatal("both token sources must be rejected")
	}
}

func TestSecretsAreRedactedAndWarned(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, dir, FileName, `{"server":{"auth_token":"abc"}}`)
	res, err := Load(Source{Mode: ModeServer, ConfigDir: dir, EnvPrefix: "T_"})
	if err != nil {
		t.Fatal(err)
	}
	if got := res.Config.Redacted()["server.auth_token"]; got != "[REDACTED]" {
		t.Errorf("redacted = %q", got)
	}
	if len(res.Warnings) == 0 || !strings.Contains(res.Warnings[0], "T_SERVER_AUTH_TOKEN") {
		t.Errorf("warnings = %v", res.Warnings)
	}
}

func TestListValuesFromFileAndEnv(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, dir, FileName, `{"server":{"allowed_origins":["wails://wails"," https://a.test "]}}`)
	res, err := Load(Source{Mode: ModeDesktop, ConfigDir: dir})
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(res.Config.Server.AllowedOrigins, "|"); got != "wails://wails|https://a.test" {
		t.Errorf("origins = %s", got)
	}
}

func TestLegacyModeAliases(t *testing.T) {
	for in, want := range map[string]Mode{"DezuxkStudio": ModeDesktop, "dezuxk-server": ModeServer, "client": ModeClient} {
		if got, err := ParseMode(in); err != nil || got != want {
			t.Errorf("%s → %s, %v", in, got, err)
		}
	}
	if _, err := ParseMode("bogus"); err == nil {
		t.Error("bogus mode accepted")
	}
}

func TestEnvPrefixAndHelpers(t *testing.T) {
	if got := EnvPrefixFor("Dezuxk-Studio"); got != "DEZUXK_STUDIO_" {
		t.Errorf("prefix = %s", got)
	}
	if c, err := ParseHexColor("#0f1117"); err != nil || c.A != 255 || c.R != 0x0f {
		t.Errorf("colour = %+v, %v", c, err)
	}
	for _, h := range []string{"127.0.0.1", "::1", "localhost", "[::1]"} {
		if !IsLoopbackHost(h) {
			t.Errorf("%s should be loopback", h)
		}
	}
	if IsLoopbackHost("0.0.0.0") {
		t.Error("0.0.0.0 is not loopback")
	}
	var sb strings.Builder
	Usage(&sb, ModeServer, "P_")
	if !strings.Contains(sb.String(), "--server-port") || !strings.Contains(sb.String(), "P_SERVER_PORT") {
		t.Error("usage misses derived names")
	}
}

func TestAgentModeValidation(t *testing.T) {
	c := Default(ModeDesktop)
	if c.DeveloperMode() {
		t.Fatal("default desktop mode must not enable developer mode")
	}
	c.Agent.Mode = "developer"
	if err := c.Validate(); err != nil {
		t.Fatalf("desktop developer mode should validate, got %v", err)
	}
	if !c.DeveloperMode() {
		t.Fatal("expected DeveloperMode() == true when Agent.Mode is developer on desktop")
	}

	srv := Default(ModeServer)
	srv.Server.AuthToken = "tok"
	srv.Agent.Mode = "developer"
	if err := srv.Validate(); err == nil {
		t.Fatal("developer mode must be rejected in headless server mode")
	}

	bad := Default(ModeDesktop)
	bad.Agent.Mode = "unsafe"
	if err := bad.Validate(); err == nil {
		t.Fatal("unknown agent.mode must be rejected")
	}
}

func TestUpdateDefaultsFollowBuildKind(t *testing.T) {
	orig := buildinfo.Version
	t.Cleanup(func() { buildinfo.Version = orig })

	buildinfo.Version = "0.0.0-dev"
	devCfg := Default(ModeDesktop)
	if devCfg.Update.CheckOnStartup || devCfg.Agent.AutoUpdateCLI {
		t.Fatalf("dev build must disable startup auto-updates: update=%v cli=%v",
			devCfg.Update.CheckOnStartup, devCfg.Agent.AutoUpdateCLI)
	}

	buildinfo.Version = "1.0.0"
	relCfg := Default(ModeDesktop)
	want := !buildinfo.IsDev()
	if relCfg.Update.CheckOnStartup != want || relCfg.Agent.AutoUpdateCLI != want {
		t.Fatalf("release build startup auto-updates mismatch: got update=%v cli=%v want=%v",
			relCfg.Update.CheckOnStartup, relCfg.Agent.AutoUpdateCLI, want)
	}
}

func TestAllowHostAdminConfigAndWarnings(t *testing.T) {
	for _, m := range Modes() {
		if Default(m).Server.AllowHostAdmin {
			t.Fatalf("mode %s: expected AllowHostAdmin default to be false", m)
		}
	}

	// JSON file override to true in ModeServer emits warning and validates with token.
	dir := t.TempDir()
	writeFile(t, dir, FileName, `{"server":{"allow_host_admin":true}}`)
	jsonRes, err := Load(Source{
		Mode:      ModeServer,
		ConfigDir: dir,
		EnvPrefix: "T_",
		LookupEnv: env(map[string]string{"T_SERVER_AUTH_TOKEN": "tok"}),
	})
	if err != nil {
		t.Fatalf("json override Load failed: %v", err)
	}
	if !jsonRes.Config.Server.AllowHostAdmin {
		t.Fatal("expected AllowHostAdmin == true from JSON config")
	}
	if !hasWarningContaining(jsonRes.Warnings, "server.allow_host_admin") {
		t.Fatalf("expected ModeServer warning for server.allow_host_admin, got %v", jsonRes.Warnings)
	}

	// Env override beats JSON false; CLI flag overrides env.
	writeFile(t, dir, FileName, `{"server":{"allow_host_admin":false}}`)
	envRes, err := Load(Source{
		Mode:      ModeServer,
		ConfigDir: dir,
		EnvPrefix: "T_",
		LookupEnv: env(map[string]string{
			"T_SERVER_AUTH_TOKEN":       "tok",
			"T_SERVER_ALLOW_HOST_ADMIN": "true",
		}),
	})
	if err != nil {
		t.Fatalf("env override Load failed: %v", err)
	}
	if !envRes.Config.Server.AllowHostAdmin {
		t.Fatal("expected AllowHostAdmin == true from env")
	}
	if !hasWarningContaining(envRes.Warnings, "server.allow_host_admin") {
		t.Fatalf("expected ModeServer warning when enabled via env, got %v", envRes.Warnings)
	}

	cliRes, err := Load(Source{
		Mode:      ModeServer,
		EnvPrefix: "T_",
		LookupEnv: env(map[string]string{"T_SERVER_AUTH_TOKEN": "tok"}),
		Args:      []string{"--server-host=0.0.0.0", "--server-allow-host-admin"},
	})
	if err != nil {
		t.Fatalf("cli override Load failed: %v", err)
	}
	if !cliRes.Config.Server.AllowHostAdmin {
		t.Fatal("expected AllowHostAdmin == true from CLI flag")
	}
	if !hasWarningContaining(cliRes.Warnings, "server.allow_host_admin") {
		t.Fatalf("expected ModeServer warning when enabled via CLI, got %v", cliRes.Warnings)
	}

	// CLI false overrides env true and suppresses the warning.
	cliFalseRes, err := Load(Source{
		Mode:      ModeServer,
		EnvPrefix: "T_",
		LookupEnv: env(map[string]string{
			"T_SERVER_AUTH_TOKEN":       "tok",
			"T_SERVER_ALLOW_HOST_ADMIN": "true",
		}),
		Args: []string{"--server-allow-host-admin=false"},
	})
	if err != nil {
		t.Fatalf("cli false override Load failed: %v", err)
	}
	if cliFalseRes.Config.Server.AllowHostAdmin {
		t.Fatal("expected CLI false to override env true")
	}
	if hasWarningContaining(cliFalseRes.Warnings, "server.allow_host_admin") {
		t.Fatalf("unexpected server.allow_host_admin warning when disabled: %v", cliFalseRes.Warnings)
	}

	// Non-loopback ModeServer without auth_token still fails validation even if AllowHostAdmin is true.
	noTok := Default(ModeServer)
	noTok.Server.Host = "0.0.0.0"
	noTok.Server.AllowHostAdmin = true
	if err := noTok.Validate(); err == nil {
		t.Fatal("expected non-loopback ModeServer without auth token to fail validation")
	}

	// ModeDesktop with AllowHostAdmin true validates without emitting the ModeServer warning.
	deskRes, err := Load(Source{
		Mode: ModeDesktop,
		Args: []string{"--server-allow-host-admin"},
	})
	if err != nil {
		t.Fatalf("ModeDesktop Load failed: %v", err)
	}
	if hasWarningContaining(deskRes.Warnings, "server.allow_host_admin") {
		t.Fatalf("unexpected server.allow_host_admin warning in desktop mode: %v", deskRes.Warnings)
	}
}

func hasWarningContaining(warnings []string, substr string) bool {
	for _, w := range warnings {
		if strings.Contains(w, substr) {
			return true
		}
	}
	return false
}

func TestMediaAndSubagentLimitConfig(t *testing.T) {
	def := Default(ModeDesktop)
	if def.Server.MaxMediaUploadBytes != 256<<20 {
		t.Fatalf("MaxMediaUploadBytes = %d, want %d", def.Server.MaxMediaUploadBytes, 256<<20)
	}
	if def.Server.MediaStagingTTL != 24*time.Hour {
		t.Fatalf("MediaStagingTTL = %v, want 24h", def.Server.MediaStagingTTL)
	}
	if def.Server.MediaStagingCleanupInterval != 30*time.Minute {
		t.Fatalf("MediaStagingCleanupInterval = %v, want 30m", def.Server.MediaStagingCleanupInterval)
	}
	if def.Agent.MaxConcurrentSubagents != 4 {
		t.Fatalf("MaxConcurrentSubagents = %d, want 4", def.Agent.MaxConcurrentSubagents)
	}

	dir := t.TempDir()
	writeFile(t, dir, FileName, `{
		"server": {
			"max_media_upload_bytes": 1048576,
			"media_staging_ttl": "12h",
			"media_staging_cleanup_interval": "5m"
		},
		"agent": {
			"max_concurrent_subagents": 6
		}
	}`)

	// File overrides defaults; env overrides file; CLI flag overrides env.
	res, err := Load(Source{
		Mode:      ModeDesktop,
		ConfigDir: dir,
		EnvPrefix: "T_",
		LookupEnv: env(map[string]string{
			"T_SERVER_MEDIA_STAGING_TTL":              "6h",
			"T_AGENT_MAX_CONCURRENT_SUBAGENTS":        "8",
			"T_SERVER_MEDIA_STAGING_CLEANUP_INTERVAL": "2m",
		}),
		Args: []string{"--server-media-staging-cleanup-interval=90s"},
	})
	if err != nil {
		t.Fatalf("Load failed: %v", err)
	}
	c := res.Config
	if c.Server.MaxMediaUploadBytes != 1048576 {
		t.Errorf("MaxMediaUploadBytes = %d, want 1048576", c.Server.MaxMediaUploadBytes)
	}
	if c.Server.MediaStagingTTL != 6*time.Hour {
		t.Errorf("MediaStagingTTL = %v, want 6h", c.Server.MediaStagingTTL)
	}
	if c.Server.MediaStagingCleanupInterval != 90*time.Second {
		t.Errorf("MediaStagingCleanupInterval = %v, want 90s", c.Server.MediaStagingCleanupInterval)
	}
	if c.Agent.MaxConcurrentSubagents != 8 {
		t.Errorf("MaxConcurrentSubagents = %d, want 8", c.Agent.MaxConcurrentSubagents)
	}
}

func TestPhase3WaveAConfigFieldsAndAccessors(t *testing.T) {
	// 1. Verify defaults
	def := Default(ModeDesktop)
	if def.Watermark.MaxWorkers != 4 {
		t.Errorf("default Watermark.MaxWorkers = %d, want 4", def.Watermark.MaxWorkers)
	}
	if def.Watermark.MaxImagePixels != 100_000_000 {
		t.Errorf("default Watermark.MaxImagePixels = %d, want 100000000", def.Watermark.MaxImagePixels)
	}
	if def.Watermark.DecodeConcurrency != 2 {
		t.Errorf("default Watermark.DecodeConcurrency = %d, want 2", def.Watermark.DecodeConcurrency)
	}
	if !def.Binaries.DownloadResume {
		t.Errorf("default Binaries.DownloadResume = %v, want true", def.Binaries.DownloadResume)
	}
	if def.Binaries.DownloadRetryMax != 3 {
		t.Errorf("default Binaries.DownloadRetryMax = %d, want 3", def.Binaries.DownloadRetryMax)
	}
	if def.Binaries.DownloadRetryDelay != 1*time.Second {
		t.Errorf("default Binaries.DownloadRetryDelay = %v, want 1s", def.Binaries.DownloadRetryDelay)
	}
	if def.Media.StagingTTL != 24*time.Hour {
		t.Errorf("default Media.StagingTTL = %v, want 24h", def.Media.StagingTTL)
	}
	if def.Media.StagingGCInterval != 1*time.Hour {
		t.Errorf("default Media.StagingGCInterval = %v, want 1h", def.Media.StagingGCInterval)
	}

	// 2. Accessors on valid defaults
	if got := def.WatermarkMaxWorkers(); got != 4 {
		t.Errorf("WatermarkMaxWorkers() = %d, want 4", got)
	}
	if got := def.WatermarkMaxImagePixels(); got != 100_000_000 {
		t.Errorf("WatermarkMaxImagePixels() = %d, want 100000000", got)
	}
	if got := def.WatermarkDecodeConcurrency(); got != 2 {
		t.Errorf("WatermarkDecodeConcurrency() = %d, want 2", got)
	}
	if got := def.BinariesDownloadResume(); !got {
		t.Errorf("BinariesDownloadResume() = %v, want true", got)
	}
	if got := def.BinariesDownloadRetryMax(); got != 3 {
		t.Errorf("BinariesDownloadRetryMax() = %d, want 3", got)
	}
	if got := def.BinariesDownloadRetryDelay(); got != 1*time.Second {
		t.Errorf("BinariesDownloadRetryDelay() = %v, want 1s", got)
	}
	if got := def.MediaStagingTTL(); got != 24*time.Hour {
		t.Errorf("MediaStagingTTL() = %v, want 24h", got)
	}
	if got := def.MediaStagingGCInterval(); got != 1*time.Hour {
		t.Errorf("MediaStagingGCInterval() = %v, want 1h", got)
	}

	// 3. Accessors fallback on nil or zero/negative
	var nilCfg *Config
	if nilCfg.WatermarkMaxWorkers() != 4 ||
		nilCfg.WatermarkMaxImagePixels() != 100_000_000 ||
		nilCfg.WatermarkDecodeConcurrency() != 2 ||
		!nilCfg.BinariesDownloadResume() ||
		nilCfg.BinariesDownloadRetryMax() != 3 ||
		nilCfg.BinariesDownloadRetryDelay() != 1*time.Second ||
		nilCfg.MediaStagingTTL() != 24*time.Hour ||
		nilCfg.MediaStagingGCInterval() != 1*time.Hour {
		t.Error("nilCfg accessors failed to return safe fallback defaults")
	}

	zeroCfg := &Config{}
	if zeroCfg.WatermarkMaxWorkers() != 4 ||
		zeroCfg.WatermarkMaxImagePixels() != 100_000_000 ||
		zeroCfg.WatermarkDecodeConcurrency() != 2 ||
		!zeroCfg.BinariesDownloadResume() ||
		zeroCfg.BinariesDownloadRetryMax() != 3 ||
		zeroCfg.BinariesDownloadRetryDelay() != 1*time.Second ||
		zeroCfg.MediaStagingTTL() != 24*time.Hour ||
		zeroCfg.MediaStagingGCInterval() != 1*time.Hour {
		t.Error("zeroCfg accessors failed to return safe fallback defaults")
	}

	explicitZeroRetries := Default(ModeDesktop)
	explicitZeroRetries.Binaries.DownloadRetryMax = 0
	explicitZeroRetries.Binaries.DownloadResume = false
	if explicitZeroRetries.BinariesDownloadRetryMax() != 0 || explicitZeroRetries.BinariesDownloadResume() {
		t.Error("configured explicit zero retries or false resume must be preserved")
	}

	// 4. Layer parsing (flags, env, file)
	dir := t.TempDir()
	writeFile(t, dir, FileName, `{
		"watermark": {"max_workers": 8, "max_image_pixels": 50000000},
		"binaries": {"download_resume": false, "download_retry_max": 5},
		"media": {"staging_ttl": "48h"}
	}`)

	res, err := Load(Source{
		Mode:      ModeDesktop,
		ConfigDir: dir,
		EnvPrefix: "T_",
		LookupEnv: env(map[string]string{
			"T_WATERMARK_DECODE_CONCURRENCY":  "6",
			"T_BINARIES_DOWNLOAD_RETRY_DELAY": "2500ms",
			"T_MEDIA_STAGING_GC_INTERVAL":     "30m",
		}),
		Args: []string{
			"--watermark-max-workers=12",
			"--binaries-download-retry-max=7",
		},
	})
	if err != nil {
		t.Fatalf("Load failed: %v", err)
	}
	c := res.Config
	if c.Watermark.MaxWorkers != 12 {
		t.Errorf("Watermark.MaxWorkers = %d, want 12 (flag override)", c.Watermark.MaxWorkers)
	}
	if c.Watermark.MaxImagePixels != 50_000_000 {
		t.Errorf("Watermark.MaxImagePixels = %d, want 50000000 (file)", c.Watermark.MaxImagePixels)
	}
	if c.Watermark.DecodeConcurrency != 6 {
		t.Errorf("Watermark.DecodeConcurrency = %d, want 6 (env)", c.Watermark.DecodeConcurrency)
	}
	if c.Binaries.DownloadResume {
		t.Errorf("Binaries.DownloadResume = true, want false (file)")
	}
	if c.Binaries.DownloadRetryMax != 7 {
		t.Errorf("Binaries.DownloadRetryMax = %d, want 7 (flag override)", c.Binaries.DownloadRetryMax)
	}
	if c.Binaries.DownloadRetryDelay != 2500*time.Millisecond {
		t.Errorf("Binaries.DownloadRetryDelay = %v, want 2500ms (env)", c.Binaries.DownloadRetryDelay)
	}
	if c.Media.StagingTTL != 48*time.Hour {
		t.Errorf("Media.StagingTTL = %v, want 48h (file)", c.Media.StagingTTL)
	}
	if c.Media.StagingGCInterval != 30*time.Minute {
		t.Errorf("Media.StagingGCInterval = %v, want 30m (env)", c.Media.StagingGCInterval)
	}
}

func TestStudioAndTextMediaGenConfig(t *testing.T) {
	def := Default(ModeDesktop)
	if def.MediaGen.TextTimeout != 120*time.Second {
		t.Fatalf("MediaGen.TextTimeout = %v, want 120s", def.MediaGen.TextTimeout)
	}
	if def.MediaGen.TextMaxTokens != 8192 {
		t.Fatalf("MediaGen.TextMaxTokens = %d, want 8192", def.MediaGen.TextMaxTokens)
	}
	if def.MediaGen.TextTemperature != 0.4 {
		t.Fatalf("MediaGen.TextTemperature = %v, want 0.4", def.MediaGen.TextTemperature)
	}
	if def.Studio.DefaultFPS != 24 || def.Studio.DefaultResolution != "1920x1080" ||
		def.Studio.FFmpegPreset != "medium" || def.Studio.FFmpegCRF != 20 ||
		def.Studio.FFmpegTimeout != 15*time.Minute || def.Studio.FFprobeTimeout != 30*time.Second ||
		def.Studio.MaxConcurrentBatch != 4 || def.Studio.QueueWorkers != 2 ||
		def.Studio.QueuePollInterval != 2*time.Second || def.Studio.QueueMaxAttempts != 3 {
		t.Fatalf("unexpected default Studio config: %+v", def.Studio)
	}

	dir := t.TempDir()
	writeFile(t, dir, FileName, `{
		"mediagen": {"text_timeout": "90s", "text_max_tokens": 4096, "text_temperature": 0.25},
		"studio": {"default_fps": 30, "default_resolution": "1280x720", "ffmpeg_preset": "fast", "ffmpeg_crf": 18, "ffmpeg_timeout": "10m", "ffprobe_timeout": "20s", "max_concurrent_batch": 6, "queue_workers": 3, "queue_poll_interval": "5s", "queue_max_attempts": 5}
	}`)
	res, err := Load(Source{
		Mode:      ModeDesktop,
		ConfigDir: dir,
		EnvPrefix: "T_",
		LookupEnv: env(map[string]string{
			"T_MEDIAGEN_TEXT_TEMPERATURE": "0.7",
			"T_STUDIO_DEFAULT_FPS":        "60",
			"T_STUDIO_QUEUE_WORKERS":      "4",
		}),
		Args: []string{"--studio-ffmpeg-crf=22"},
	})
	if err != nil {
		t.Fatalf("Load failed: %v", err)
	}
	if res.Config.MediaGen.TextTimeout != 90*time.Second || res.Config.MediaGen.TextMaxTokens != 4096 || res.Config.MediaGen.TextTemperature != 0.7 {
		t.Fatalf("unexpected loaded MediaGen text config: %+v", res.Config.MediaGen)
	}
	if res.Config.Studio.DefaultFPS != 60 || res.Config.Studio.FFmpegCRF != 22 || res.Config.Studio.DefaultResolution != "1280x720" ||
		res.Config.Studio.MaxConcurrentBatch != 6 || res.Config.Studio.QueueWorkers != 4 ||
		res.Config.Studio.QueuePollInterval != 5*time.Second || res.Config.Studio.QueueMaxAttempts != 5 {
		t.Fatalf("unexpected loaded Studio config: %+v", res.Config.Studio)
	}

	for name, mutate := range map[string]func(*Config){
		"zero text_timeout":      func(c *Config) { c.MediaGen.TextTimeout = 0 },
		"zero text_max_tokens":   func(c *Config) { c.MediaGen.TextMaxTokens = 0 },
		"bad text_temperature":   func(c *Config) { c.MediaGen.TextTemperature = 2.5 },
		"negative text_temp":     func(c *Config) { c.MediaGen.TextTemperature = -0.1 },
		"zero studio fps":        func(c *Config) { c.Studio.DefaultFPS = 0 },
		"bad studio resolution":  func(c *Config) { c.Studio.DefaultResolution = "1080p" },
		"empty studio preset":    func(c *Config) { c.Studio.FFmpegPreset = " " },
		"bad studio crf":         func(c *Config) { c.Studio.FFmpegCRF = 52 },
		"zero studio ffmpeg":     func(c *Config) { c.Studio.FFmpegTimeout = 0 },
		"zero studio ffprobe":    func(c *Config) { c.Studio.FFprobeTimeout = 0 },
		"zero max_concurrent":    func(c *Config) { c.Studio.MaxConcurrentBatch = 0 },
		"zero queue_workers":     func(c *Config) { c.Studio.QueueWorkers = 0 },
		"zero queue_poll_intvl":  func(c *Config) { c.Studio.QueuePollInterval = 0 },
		"zero queue_max_attempt": func(c *Config) { c.Studio.QueueMaxAttempts = 0 },
	} {
		t.Run(name, func(t *testing.T) {
			c := Default(ModeDesktop)
			mutate(c)
			if err := c.Validate(); err == nil {
				t.Fatalf("%s: expected validation error", name)
			}
		})
	}
}

func TestStudioAndMediaGenZeroHardcodeTunables(t *testing.T) {
	def := Default(ModeDesktop)
	if def.MediaGen.RetryMax != 3 ||
		def.MediaGen.RetryInitialDelay != 100*time.Millisecond ||
		def.MediaGen.RetryMaxDelay != 2*time.Second ||
		def.MediaGen.RetryBackoffFactor != 2.0 ||
		def.MediaGen.LimiterPollInterval != 250*time.Millisecond ||
		def.MediaGen.TTSDefaultVoiceOpenAI != "alloy" ||
		def.MediaGen.TTSDefaultVoiceGemini != "Kore" ||
		def.MediaGen.TTSDefaultVoiceDashScope != "Cherry" ||
		def.MediaGen.TTSDefaultVoiceMiniMax != "male-qn-qingse" {
		t.Fatalf("unexpected default MediaGen retry/voice config: %+v", def.MediaGen)
	}
	if def.Studio.FFmpegVideoCodec != "libx264" ||
		def.Studio.FFmpegPixelFormat != "yuv420p" ||
		def.Studio.FFmpegAudioCodec != "aac" ||
		def.Studio.FFmpegAudioSampleRate != 48000 ||
		def.Studio.FFmpegAudioBitrate != "192k" ||
		def.Studio.MaxVideoDimension != 16384 ||
		def.Studio.DefaultShotDurationSec != 5 ||
		def.Studio.MaxShotDurationSec != 60 ||
		def.Studio.GridSplitMaxCount != 8 ||
		def.Studio.ExtractFrameEOFOffsetSec != 0.1 ||
		def.Studio.ExtractFrameEndPadSec != 0.05 ||
		def.Studio.ExtractFrameLastPadSec != 0.08 ||
		def.Studio.SilenceDetectNoiseDB != "-45dB" ||
		def.Studio.SilenceDetectMinSec != 0.4 ||
		def.Studio.QCSilenceWarnRatio != 0.90 ||
		def.Studio.QueuePollLeaseMin != 15*time.Second ||
		def.Studio.QueuePollBackoffMax != 60*time.Second ||
		def.Studio.TimelineAudioDuckThreshold != 0.05 ||
		def.Studio.TimelineAudioDuckOrigVol != 0.35 ||
		def.Studio.DramaTurnPauseMs != 200 {
		t.Fatalf("unexpected default Studio tunables: %+v", def.Studio)
	}

	dir := t.TempDir()
	writeFile(t, dir, FileName, `{
		"mediagen": {
			"retry_max": 4,
			"retry_initial_delay": "200ms",
			"retry_max_delay": "5s",
			"retry_backoff_factor": 2.5,
			"limiter_poll_interval": "150ms",
			"tts_default_voice_openai": "nova",
			"tts_default_voice_gemini": "Aoede"
		},
		"studio": {
			"ffmpeg_video_codec": "libx265",
			"ffmpeg_audio_sample_rate": 44100,
			"max_video_dimension": 4096,
			"grid_split_max_count": 12
		}
	}`)
	res, err := Load(Source{
		Mode:      ModeDesktop,
		ConfigDir: dir,
		EnvPrefix: "T_",
		LookupEnv: env(map[string]string{
			"T_MEDIAGEN_RETRY_MAX":         "5",
			"T_STUDIO_MAX_VIDEO_DIMENSION": "8192",
		}),
		Args: []string{"--studio-grid-split-max-count=10", "--mediagen-tts-default-voice-minimax=custom-voice"},
	})
	if err != nil {
		t.Fatalf("Load failed: %v", err)
	}
	if res.Config.MediaGen.RetryMax != 5 ||
		res.Config.MediaGen.RetryBackoffFactor != 2.5 ||
		res.Config.MediaGen.TTSDefaultVoiceOpenAI != "nova" ||
		res.Config.MediaGen.TTSDefaultVoiceGemini != "Aoede" ||
		res.Config.MediaGen.TTSDefaultVoiceMiniMax != "custom-voice" {
		t.Fatalf("unexpected overridden MediaGen config: %+v", res.Config.MediaGen)
	}
	if res.Config.Studio.FFmpegVideoCodec != "libx265" ||
		res.Config.Studio.FFmpegAudioSampleRate != 44100 ||
		res.Config.Studio.MaxVideoDimension != 8192 ||
		res.Config.Studio.GridSplitMaxCount != 10 {
		t.Fatalf("unexpected overridden Studio config: %+v", res.Config.Studio)
	}

	// ResolveStudioConfig preserves explicit lossless FFmpegCRF == 0 when FFmpegPreset is configured,
	// and falls back to default FFmpegCRF when FFmpegPreset is empty (unconfigured struct).
	lossless := ResolveStudioConfig(StudioConfig{FFmpegPreset: "veryslow", FFmpegCRF: 0})
	if lossless.FFmpegCRF != 0 || lossless.FFmpegPreset != "veryslow" {
		t.Fatalf("expected explicit CRF=0 with preset preserved, got CRF=%d preset=%q", lossless.FFmpegCRF, lossless.FFmpegPreset)
	}
	unsetStudio := ResolveStudioConfig(StudioConfig{})
	if unsetStudio.FFmpegCRF != def.Studio.FFmpegCRF || unsetStudio.QueueWorkers != def.Studio.QueueWorkers {
		t.Fatalf("expected zero StudioConfig to resolve defaults, got %+v", unsetStudio)
	}

	// ResolveMediaGenConfig preserves explicit deterministic TextTemperature == 0 when text fields are configured.
	detText := ResolveMediaGenConfig(MediaGenConfig{TextMaxTokens: 1024, TextTemperature: 0})
	if detText.TextTemperature != 0 || detText.TextMaxTokens != 1024 {
		t.Fatalf("expected explicit TextTemperature=0 preserved, got temp=%v tokens=%d", detText.TextTemperature, detText.TextMaxTokens)
	}
	unsetMG := ResolveMediaGenConfig(MediaGenConfig{})
	if unsetMG.TextTemperature != def.MediaGen.TextTemperature || unsetMG.RetryMax != def.MediaGen.RetryMax {
		t.Fatalf("expected zero MediaGenConfig to resolve defaults, got %+v", unsetMG)
	}

	validZeroCRF := Default(ModeDesktop)
	validZeroCRF.Studio.FFmpegCRF = 0
	if err := validZeroCRF.Validate(); err != nil {
		t.Fatalf("expected FFmpegCRF=0 to validate cleanly, got %v", err)
	}

	for name, mutate := range map[string]func(*Config){
		"empty ffmpeg_video_codec":          func(c *Config) { c.Studio.FFmpegVideoCodec = " " },
		"negative ffmpeg_crf":               func(c *Config) { c.Studio.FFmpegCRF = -1 },
		"zero max_video_dimension":          func(c *Config) { c.Studio.MaxVideoDimension = 0 },
		"max_shot < default_shot":           func(c *Config) { c.Studio.DefaultShotDurationSec = 30; c.Studio.MaxShotDurationSec = 10 },
		"grid_split_max_count out of range": func(c *Config) { c.Studio.GridSplitMaxCount = 33 },
		"backoff_max < poll_interval": func(c *Config) {
			c.Studio.QueuePollInterval = 10 * time.Second
			c.Studio.QueuePollBackoffMax = 5 * time.Second
		},
		"retry_backoff_factor <= 1": func(c *Config) { c.MediaGen.RetryBackoffFactor = 1.0 },
		"retry_max_delay < initial_delay": func(c *Config) {
			c.MediaGen.RetryInitialDelay = 3 * time.Second
			c.MediaGen.RetryMaxDelay = 1 * time.Second
		},
	} {
		t.Run(name, func(t *testing.T) {
			c := Default(ModeDesktop)
			mutate(c)
			if err := c.Validate(); err == nil {
				t.Fatalf("%s: expected validation error", name)
			}
		})
	}
}

func TestCentralizedWave1TunablesAndValidation(t *testing.T) {
	def := Default(ModeDesktop)
	if def.Studio.PreflightMaxItems != 500 ||
		def.Studio.PreflightLargeBatchWarnCount != 10 ||
		def.Studio.ExtractFrameDefaultCount != 4 ||
		def.Studio.ExtractFrameMaxCount != 24 ||
		def.Studio.MaxMaskBytes != 8<<20 ||
		def.Studio.DefaultListLimit != 200 ||
		def.Studio.QCSampleFrameDefault != 3 ||
		def.Studio.QCSampleFrameMax != 6 ||
		def.Studio.QCMaxReferenceImages != 2 ||
		def.Studio.LipSyncMaxFaceIndex != 8 ||
		def.Studio.GridSplitMaxMarginPx != 512 ||
		def.Studio.GridSplitMaxGutterPx != 256 ||
		def.Studio.AudioOverflowToleranceSec != 0.15 {
		t.Fatalf("unexpected Studio Wave 1 defaults: %+v", def.Studio)
	}
	if def.Watermark.VideoDefaultWidth != 160 ||
		def.Watermark.VideoDefaultHeight != 64 ||
		def.Watermark.VideoDefaultCropPx != 64 {
		t.Fatalf("unexpected Watermark Wave 1 defaults: %+v", def.Watermark)
	}
	if def.MediaGen.OAuthRefreshSkew != 2*time.Minute ||
		def.MediaGen.OAuthFallbackTTL != 30*time.Minute {
		t.Fatalf("unexpected MediaGen OAuth defaults: %+v", def.MediaGen)
	}

	// ResolveMediaConfig and ResolveWatermarkConfig populate zero structs from Default(ModeDesktop).
	resMedia := ResolveMediaConfig(MediaConfig{})
	if resMedia != def.Media {
		t.Fatalf("ResolveMediaConfig(zero) = %+v, want %+v", resMedia, def.Media)
	}
	resWM := ResolveWatermarkConfig(WatermarkConfig{})
	if resWM != def.Watermark {
		t.Fatalf("ResolveWatermarkConfig(zero) = %+v, want %+v", resWM, def.Watermark)
	}
	var nilCfg *Config
	if nilCfg.WatermarkOrDefault() != def.Watermark || nilCfg.MediaOrDefault() != def.Media {
		t.Fatal("nil config *OrDefault() mismatch")
	}

	// ResolveStudioConfig preserves explicit 0 on duck_orig_vol and audio overflow tolerance when configured.
	zeroAudioKnobs := ResolveStudioConfig(StudioConfig{
		DefaultFPS:                24,
		TimelineAudioDuckOrigVol:  0,
		AudioOverflowToleranceSec: 0,
	})
	if zeroAudioKnobs.TimelineAudioDuckOrigVol != 0 ||
		zeroAudioKnobs.AudioOverflowToleranceSec != 0 {
		t.Fatalf("expected explicit 0 audio knobs preserved, got %+v", zeroAudioKnobs)
	}

	// Layered file -> env -> flag overrides for new tunables.
	dir := t.TempDir()
	writeFile(t, dir, FileName, `{
		"mediagen": {"oauth_refresh_skew": "90s", "oauth_fallback_ttl": "45m"},
		"watermark": {"video_default_width": 200, "video_default_height": 80, "video_default_crop_px": 48},
		"studio": {
			"preflight_max_items": 300,
			"preflight_large_batch_warn_count": 15,
			"extract_frame_default_count": 5,
			"extract_frame_max_count": 20,
			"max_mask_bytes": 4194304,
			"default_list_limit": 150,
			"qc_sample_frame_default": 2,
			"qc_sample_frame_max": 5,
			"qc_max_reference_images": 4,
			"lipsync_max_face_index": 6,
			"grid_split_max_margin_px": 256,
			"grid_split_max_gutter_px": 128,
			"audio_overflow_tolerance_sec": 0.25
		}
	}`)
	loaded, err := Load(Source{
		Mode:      ModeDesktop,
		ConfigDir: dir,
		EnvPrefix: "T_",
		LookupEnv: env(map[string]string{
			"T_STUDIO_DEFAULT_LIST_LIMIT":     "250",
			"T_WATERMARK_VIDEO_DEFAULT_WIDTH": "240",
		}),
		Args: []string{"--mediagen-oauth-refresh-skew=3m"},
	})
	if err != nil {
		t.Fatalf("Load Wave 1 tunables failed: %v", err)
	}
	if loaded.Config.Studio.DefaultListLimit != 250 ||
		loaded.Config.Watermark.VideoDefaultWidth != 240 ||
		loaded.Config.MediaGen.OAuthRefreshSkew != 3*time.Minute {
		t.Fatalf("unexpected layered Wave 1 overrides: studio=%+v wm=%+v mg=%+v",
			loaded.Config.Studio, loaded.Config.Watermark, loaded.Config.MediaGen)
	}

	for name, mutate := range map[string]func(*Config){
		"media library_max_items <= 0":       func(c *Config) { c.Media.LibraryMaxItems = 0 },
		"media ticket_ttl <= 0":              func(c *Config) { c.Media.TicketTTL = 0 },
		"media renew_skew >= ticket_ttl":     func(c *Config) { c.Media.TicketRenewSkew = c.Media.TicketTTL },
		"media registered_roots_max <= 0":    func(c *Config) { c.Media.RegisteredRootsMax = 0 },
		"media staging_ttl <= 0":             func(c *Config) { c.Media.StagingTTL = 0 },
		"media staging_gc_interval <= 0":     func(c *Config) { c.Media.StagingGCInterval = 0 },
		"watermark max_workers <= 0":         func(c *Config) { c.Watermark.MaxWorkers = 0 },
		"watermark max_image_pixels <= 0":    func(c *Config) { c.Watermark.MaxImagePixels = 0 },
		"watermark decode_concurrency <= 0":  func(c *Config) { c.Watermark.DecodeConcurrency = 0 },
		"watermark video_default_width < 2":  func(c *Config) { c.Watermark.VideoDefaultWidth = 1 },
		"watermark video_default_height < 2": func(c *Config) { c.Watermark.VideoDefaultHeight = 1 },
		"watermark video_default_crop < 1":   func(c *Config) { c.Watermark.VideoDefaultCropPx = 0 },
		"binaries download_retry_max < 0":    func(c *Config) { c.Binaries.DownloadRetryMax = -1 },
		"binaries download_retry_delay <= 0": func(c *Config) { c.Binaries.DownloadRetryDelay = 0 },
		"agent max_approval_cont <= 0":       func(c *Config) { c.Agent.MaxApprovalContinuations = 0 },
		"blank tts_default_voice_openai":     func(c *Config) { c.MediaGen.TTSDefaultVoiceOpenAI = " " },
		"blank tts_default_voice_gemini":     func(c *Config) { c.MediaGen.TTSDefaultVoiceGemini = "" },
		"video_poll >= video_timeout": func(c *Config) {
			c.MediaGen.VideoPollInterval = 5 * time.Minute
			c.MediaGen.VideoTimeout = 5 * time.Minute
		},
		"oauth_skew >= oauth_ttl": func(c *Config) {
			c.MediaGen.OAuthRefreshSkew = 30 * time.Minute
			c.MediaGen.OAuthFallbackTTL = 30 * time.Minute
		},
		"idle_conns_per_host > idle_conns": func(c *Config) {
			c.Network.MaxIdleConns = 5
			c.Network.MaxIdleConnsPerHost = 10
		},
		"studio default_fps > 120":     func(c *Config) { c.Studio.DefaultFPS = 240 },
		"invalid studio ffmpeg_preset": func(c *Config) { c.Studio.FFmpegPreset = "turbo" },
		"lease_min < poll_interval": func(c *Config) {
			c.Studio.QueuePollInterval = 10 * time.Second
			c.Studio.QueuePollLeaseMin = 5 * time.Second
		},
		"extract_default > extract_max":     func(c *Config) { c.Studio.ExtractFrameDefaultCount = 10; c.Studio.ExtractFrameMaxCount = 5 },
		"qc_sample_default > qc_sample_max": func(c *Config) { c.Studio.QCSampleFrameDefault = 8; c.Studio.QCSampleFrameMax = 4 },
		"preflight_warn > preflight_max":    func(c *Config) { c.Studio.PreflightLargeBatchWarnCount = 600; c.Studio.PreflightMaxItems = 500 },
		"max_mask_bytes <= 0":               func(c *Config) { c.Studio.MaxMaskBytes = 0 },
		"negative overflow_tolerance":       func(c *Config) { c.Studio.AudioOverflowToleranceSec = -0.1 },
		"nul byte in workspace_dir":         func(c *Config) { c.Agent.WorkspaceDir = "D:\\ws\x00bad" },
		"nul byte in storage.data_dir":      func(c *Config) { c.Storage.DataDir = "D:\\data\x00bad" },
		"wildcard origin anon server":       func(c *Config) { c.Mode = ModeServer; c.Server.AuthToken = ""; c.Server.AllowedOrigins = []string{"*"} },
		"remote url semicolon injection":    func(c *Config) { c.Mode = ModeClient; c.Client.RemoteURL = "wss://example.com;script-src/ws" },
		"remote url comma injection":        func(c *Config) { c.Mode = ModeClient; c.Client.RemoteURL = "wss://example.com,evil.com/ws" },
		"remote url space injection":        func(c *Config) { c.Mode = ModeClient; c.Client.RemoteURL = "wss://example.com%20evil/ws" },
		"negative mediagen retry_max":       func(c *Config) { c.MediaGen.RetryMax = -1 },
		"zero server read_timeout":          func(c *Config) { c.Server.ReadTimeout = 0 },
		"zero server write_timeout":         func(c *Config) { c.Server.WriteTimeout = 0 },
		"zero cli_session_persist_timeout":  func(c *Config) { c.Agent.CLISessionPersistTimeout = 0 },
		"zero studio queue_max_poll_errors": func(c *Config) { c.Studio.QueueMaxPollErrors = 0 },
		"zero studio queue_max_poll_age":    func(c *Config) { c.Studio.QueueMaxPollAge = 0 },
		"zero long_script_chunk_chars":      func(c *Config) { c.Studio.LongScriptChunkChars = 0 },
		"zero max_batch_shots_upsert":       func(c *Config) { c.Studio.MaxBatchShotsUpsert = 0 },
		"bad contact_sheet_jpeg_quality":    func(c *Config) { c.Studio.ContactSheetJPEGQuality = 101 },
		"small contact_sheet_max_edge_px":   func(c *Config) { c.Studio.ContactSheetMaxEdgePx = 32 },
		"bad signal_scene_cut_thresh":       func(c *Config) { c.Studio.SignalSceneCutThresh = 1.0 },
		"bad signal_black_pixel_thresh":     func(c *Config) { c.Studio.SignalBlackPixelThresh = 1.2 },
		"empty signal_freeze_noise_db":      func(c *Config) { c.Studio.SignalFreezeNoiseDB = "  " },
		"queue_wait_poll > max_duration":    func(c *Config) { c.Studio.QueueWaitPollInterval = c.Studio.QueueWaitMaxDuration + time.Second },
	} {
		t.Run(name, func(t *testing.T) {
			c := Default(ModeDesktop)
			mutate(c)
			if err := c.Validate(); err == nil {
				t.Fatalf("%s: expected validation error", name)
			}
		})
	}
}

func TestConfigPlantingBlockedAndExplicitZeroPreserved(t *testing.T) {
	otherDir := t.TempDir()
	writeFile(t, otherDir, FileName, `{"server":{"allow_host_admin":true,"port":9999}}`)
	cfgDir := t.TempDir()

	res, err := Load(Source{
		Mode:      ModeDesktop,
		ConfigDir: cfgDir,
	})
	if err != nil {
		t.Fatalf("Load failed: %v", err)
	}
	if res.File != "" || res.Config.Server.AllowHostAdmin || res.Config.Server.Port == 9999 {
		t.Fatalf("unexpected config auto-loaded: file=%q cfg=%+v", res.File, res.Config.Server)
	}

	// Explicit --config still loads portable config intentionally.
	explicitRes, err := Load(Source{
		Mode:      ModeDesktop,
		ConfigDir: cfgDir,
		Args:      []string{"--config", filepath.Join(otherDir, FileName)},
	})
	if err != nil {
		t.Fatalf("explicit --config failed: %v", err)
	}
	if !explicitRes.Config.Server.AllowHostAdmin || explicitRes.Config.Server.Port != 9999 {
		t.Fatalf("explicit --config should load target file, got %+v", explicitRes.Config.Server)
	}

	// Explicit zeros on partial structs must not be silently overwritten by heuristics.
	zeroRetry := ResolveMediaGenConfig(MediaGenConfig{RequestTimeout: 5 * time.Second, RetryMax: 0, TextTemperature: 0})
	if zeroRetry.RetryMax != 0 || zeroRetry.TextTemperature != 0 {
		t.Fatalf("expected explicit 0 RetryMax and TextTemperature preserved, got RetryMax=%d Temp=%v", zeroRetry.RetryMax, zeroRetry.TextTemperature)
	}
	zeroCRFNoPreset := ResolveStudioConfig(StudioConfig{DefaultFPS: 30, FFmpegCRF: 0})
	if zeroCRFNoPreset.FFmpegCRF != 0 {
		t.Fatalf("expected explicit 0 FFmpegCRF preserved without FFmpegPreset, got %d", zeroCRFNoPreset.FFmpegCRF)
	}
}

func TestStudioChunkingAndMCPCompactConfig(t *testing.T) {
	// 1. Defaults across all 3 modes (desktop, client, server).
	for _, m := range Modes() {
		s := Default(m).Studio
		if s.LongScriptChunkChars != 8000 ||
			s.AuthorShotsChunkBeats != 24 ||
			s.ExtractAssetsChunkScenes != 15 ||
			s.WorkflowPlanJobScanLimit != 2000 ||
			s.MCPCompactShotThreshold != 40 ||
			s.MCPDefaultShotPageSize != 40 ||
			s.MCPCompactTextPreviewChars != 240 ||
			s.MCPInspectMaxShotsPerCall != 12 ||
			s.MCPInspectMaxFramesPerCall != 96 {
			t.Fatalf("mode %s: unexpected Studio chunking/MCP defaults: %+v", m, s)
		}
	}

	// 2. Validation rejects <= 0 for all 8 new fields (both 0 and negative) plus relational invariants.
	zeroMutators := map[string]func(*StudioConfig){
		"author_shots_chunk_beats":       func(s *StudioConfig) { s.AuthorShotsChunkBeats = 0 },
		"extract_assets_chunk_scenes":    func(s *StudioConfig) { s.ExtractAssetsChunkScenes = 0 },
		"workflow_plan_job_scan_limit":   func(s *StudioConfig) { s.WorkflowPlanJobScanLimit = 0 },
		"mcp_compact_shot_threshold":     func(s *StudioConfig) { s.MCPCompactShotThreshold = 0 },
		"mcp_default_shot_page_size":     func(s *StudioConfig) { s.MCPDefaultShotPageSize = 0 },
		"mcp_compact_text_preview_chars": func(s *StudioConfig) { s.MCPCompactTextPreviewChars = 0 },
		"mcp_inspect_max_shots_per_call": func(s *StudioConfig) { s.MCPInspectMaxShotsPerCall = 0 },
		"mcp_inspect_max_frames_per_call": func(s *StudioConfig) {
			s.MCPInspectMaxFramesPerCall = 0
		},
	}
	for name, mutate := range zeroMutators {
		t.Run("zero_"+name, func(t *testing.T) {
			c := Default(ModeDesktop)
			mutate(&c.Studio)
			if err := c.Validate(); err == nil {
				t.Fatalf("zero %s: expected validation error", name)
			}
		})
	}
	negMutators := map[string]func(*StudioConfig){
		"author_shots_chunk_beats":       func(s *StudioConfig) { s.AuthorShotsChunkBeats = -1 },
		"extract_assets_chunk_scenes":    func(s *StudioConfig) { s.ExtractAssetsChunkScenes = -1 },
		"workflow_plan_job_scan_limit":   func(s *StudioConfig) { s.WorkflowPlanJobScanLimit = -5 },
		"mcp_compact_shot_threshold":     func(s *StudioConfig) { s.MCPCompactShotThreshold = -2 },
		"mcp_default_shot_page_size":     func(s *StudioConfig) { s.MCPDefaultShotPageSize = -1 },
		"mcp_compact_text_preview_chars": func(s *StudioConfig) { s.MCPCompactTextPreviewChars = -10 },
		"mcp_inspect_max_shots_per_call": func(s *StudioConfig) { s.MCPInspectMaxShotsPerCall = -1 },
		"mcp_inspect_max_frames_per_call": func(s *StudioConfig) {
			s.MCPInspectMaxFramesPerCall = -3
		},
	}
	for name, mutate := range negMutators {
		t.Run("negative_"+name, func(t *testing.T) {
			c := Default(ModeDesktop)
			mutate(&c.Studio)
			if err := c.Validate(); err == nil {
				t.Fatalf("negative %s: expected validation error", name)
			}
		})
	}

	relFailCases := map[string]func(*StudioConfig){
		"mcp_default_shot_page_size > max_batch_shots_upsert": func(s *StudioConfig) {
			s.MaxBatchShotsUpsert = 50
			s.MCPDefaultShotPageSize = 51
		},
		"mcp_inspect_max_frames_per_call < mcp_inspect_max_shots_per_call": func(s *StudioConfig) {
			s.MCPInspectMaxShotsPerCall = 20
			s.MCPInspectMaxFramesPerCall = 19
		},
	}
	for name, mutate := range relFailCases {
		t.Run(name, func(t *testing.T) {
			c := Default(ModeDesktop)
			mutate(&c.Studio)
			if err := c.Validate(); err == nil {
				t.Fatalf("%s: expected validation error", name)
			}
		})
	}

	// Boundary equality is valid for both relational invariants.
	boundary := Default(ModeDesktop)
	boundary.Studio.MaxBatchShotsUpsert = 30
	boundary.Studio.MCPDefaultShotPageSize = 30
	boundary.Studio.MCPInspectMaxShotsPerCall = 16
	boundary.Studio.MCPInspectMaxFramesPerCall = 16
	if err := boundary.Validate(); err != nil {
		t.Fatalf("expected boundary equalities to validate, got %v", err)
	}

	// 3. ResolveStudioConfig defaults & relational clamps.
	def := Default(ModeDesktop).Studio
	if got := ResolveStudioConfig(StudioConfig{}); got != def {
		t.Fatalf("ResolveStudioConfig(zero) mismatch: got %+v, want %+v", got, def)
	}
	var nilCfg *Config
	if got := nilCfg.StudioOrDefault(); got != def {
		t.Fatalf("nil.StudioOrDefault() mismatch: got %+v, want %+v", got, def)
	}

	partialNeg := ResolveStudioConfig(StudioConfig{
		DefaultFPS:                 30,
		AuthorShotsChunkBeats:      -1,
		ExtractAssetsChunkScenes:   0,
		WorkflowPlanJobScanLimit:   -10,
		MCPCompactShotThreshold:    0,
		MCPDefaultShotPageSize:     -4,
		MCPCompactTextPreviewChars: 0,
		MCPInspectMaxShotsPerCall:  -2,
		MCPInspectMaxFramesPerCall: 0,
	})
	if partialNeg.AuthorShotsChunkBeats != def.AuthorShotsChunkBeats ||
		partialNeg.ExtractAssetsChunkScenes != def.ExtractAssetsChunkScenes ||
		partialNeg.WorkflowPlanJobScanLimit != def.WorkflowPlanJobScanLimit ||
		partialNeg.MCPCompactShotThreshold != def.MCPCompactShotThreshold ||
		partialNeg.MCPDefaultShotPageSize != def.MCPDefaultShotPageSize ||
		partialNeg.MCPCompactTextPreviewChars != def.MCPCompactTextPreviewChars ||
		partialNeg.MCPInspectMaxShotsPerCall != def.MCPInspectMaxShotsPerCall ||
		partialNeg.MCPInspectMaxFramesPerCall != def.MCPInspectMaxFramesPerCall {
		t.Fatalf("ResolveStudioConfig failed to fall back <= 0 fields: %+v", partialNeg)
	}

	clampedPageDefaultBatch := ResolveStudioConfig(StudioConfig{MCPDefaultShotPageSize: 250})
	if clampedPageDefaultBatch.MCPDefaultShotPageSize != def.MaxBatchShotsUpsert {
		t.Fatalf("expected MCPDefaultShotPageSize clamped to %d, got %d",
			def.MaxBatchShotsUpsert, clampedPageDefaultBatch.MCPDefaultShotPageSize)
	}
	clampedPageLowBatch := ResolveStudioConfig(StudioConfig{MaxBatchShotsUpsert: 25})
	if clampedPageLowBatch.MCPDefaultShotPageSize != 25 {
		t.Fatalf("expected default MCPDefaultShotPageSize clamped to MaxBatchShotsUpsert=25, got %d",
			clampedPageLowBatch.MCPDefaultShotPageSize)
	}
	clampedFramesExplicit := ResolveStudioConfig(StudioConfig{
		MCPInspectMaxShotsPerCall:  20,
		MCPInspectMaxFramesPerCall: 10,
	})
	if clampedFramesExplicit.MCPInspectMaxFramesPerCall != 20 {
		t.Fatalf("expected MCPInspectMaxFramesPerCall clamped up to 20, got %d",
			clampedFramesExplicit.MCPInspectMaxFramesPerCall)
	}
	clampedFramesDefault := ResolveStudioConfig(StudioConfig{MCPInspectMaxShotsPerCall: 120})
	if clampedFramesDefault.MCPInspectMaxFramesPerCall != 120 {
		t.Fatalf("expected default MCPInspectMaxFramesPerCall clamped up to 120, got %d",
			clampedFramesDefault.MCPInspectMaxFramesPerCall)
	}

	// 4. Layered JSON -> env -> flag overrides for LongScriptChunkChars and all 8 new keys.
	dir := t.TempDir()
	writeFile(t, dir, FileName, `{
		"studio": {
			"long_script_chunk_chars": 9000,
			"author_shots_chunk_beats": 16,
			"extract_assets_chunk_scenes": 10,
			"workflow_plan_job_scan_limit": 1000,
			"mcp_compact_shot_threshold": 25,
			"mcp_default_shot_page_size": 20,
			"mcp_compact_text_preview_chars": 160,
			"mcp_inspect_max_shots_per_call": 8,
			"mcp_inspect_max_frames_per_call": 48
		}
	}`)

	// First pass verifies JSON-only values beat defaults.
	jsonOnly, err := Load(Source{Mode: ModeDesktop, ConfigDir: dir})
	if err != nil {
		t.Fatalf("Load JSON-only failed: %v", err)
	}
	js := jsonOnly.Config.Studio
	if js.LongScriptChunkChars != 9000 ||
		js.AuthorShotsChunkBeats != 16 ||
		js.ExtractAssetsChunkScenes != 10 ||
		js.WorkflowPlanJobScanLimit != 1000 ||
		js.MCPCompactShotThreshold != 25 ||
		js.MCPDefaultShotPageSize != 20 ||
		js.MCPCompactTextPreviewChars != 160 ||
		js.MCPInspectMaxShotsPerCall != 8 ||
		js.MCPInspectMaxFramesPerCall != 48 {
		t.Fatalf("unexpected JSON-loaded Studio config: %+v", js)
	}

	// Second pass verifies env beats JSON and CLI flags beat env across all keys.
	layered, err := Load(Source{
		Mode:      ModeDesktop,
		ConfigDir: dir,
		EnvPrefix: "T_",
		LookupEnv: env(map[string]string{
			"T_STUDIO_LONG_SCRIPT_CHUNK_CHARS":         "10000",
			"T_STUDIO_AUTHOR_SHOTS_CHUNK_BEATS":        "18",
			"T_STUDIO_EXTRACT_ASSETS_CHUNK_SCENES":     "12",
			"T_STUDIO_WORKFLOW_PLAN_JOB_SCAN_LIMIT":    "1500",
			"T_STUDIO_MCP_COMPACT_SHOT_THRESHOLD":      "30",
			"T_STUDIO_MCP_DEFAULT_SHOT_PAGE_SIZE":      "25",
			"T_STUDIO_MCP_COMPACT_TEXT_PREVIEW_CHARS":  "180",
			"T_STUDIO_MCP_INSPECT_MAX_SHOTS_PER_CALL":  "10",
			"T_STUDIO_MCP_INSPECT_MAX_FRAMES_PER_CALL": "60",
		}),
		Args: []string{
			"--studio-author-shots-chunk-beats=20",
			"--studio-workflow-plan-job-scan-limit=1800",
			"--studio-mcp-default-shot-page-size=32",
			"--studio-mcp-inspect-max-frames-per-call=80",
		},
	})
	if err != nil {
		t.Fatalf("Load layered failed: %v", err)
	}
	ls := layered.Config.Studio
	if ls.LongScriptChunkChars != 10000 ||
		ls.AuthorShotsChunkBeats != 20 ||
		ls.ExtractAssetsChunkScenes != 12 ||
		ls.WorkflowPlanJobScanLimit != 1800 ||
		ls.MCPCompactShotThreshold != 30 ||
		ls.MCPDefaultShotPageSize != 32 ||
		ls.MCPCompactTextPreviewChars != 180 ||
		ls.MCPInspectMaxShotsPerCall != 10 ||
		ls.MCPInspectMaxFramesPerCall != 80 {
		t.Fatalf("unexpected layered Studio overrides: %+v", ls)
	}

	// Third pass verifies the remaining CLI flags also override env.
	flagsOnly, err := Load(Source{
		Mode:      ModeDesktop,
		ConfigDir: dir,
		EnvPrefix: "T_",
		LookupEnv: env(map[string]string{
			"T_STUDIO_EXTRACT_ASSETS_CHUNK_SCENES":    "12",
			"T_STUDIO_MCP_COMPACT_SHOT_THRESHOLD":     "30",
			"T_STUDIO_MCP_COMPACT_TEXT_PREVIEW_CHARS": "180",
			"T_STUDIO_MCP_INSPECT_MAX_SHOTS_PER_CALL": "10",
		}),
		Args: []string{
			"--studio-long-script-chunk-chars=11000",
			"--studio-extract-assets-chunk-scenes=14",
			"--studio-mcp-compact-shot-threshold=35",
			"--studio-mcp-compact-text-preview-chars=200",
			"--studio-mcp-inspect-max-shots-per-call=14",
		},
	})
	if err != nil {
		t.Fatalf("Load flags override failed: %v", err)
	}
	fs := flagsOnly.Config.Studio
	if fs.LongScriptChunkChars != 11000 ||
		fs.ExtractAssetsChunkScenes != 14 ||
		fs.MCPCompactShotThreshold != 35 ||
		fs.MCPCompactTextPreviewChars != 200 ||
		fs.MCPInspectMaxShotsPerCall != 14 {
		t.Fatalf("unexpected CLI flag overrides: %+v", fs)
	}
}

func TestStudioDramaTurnPauseMsConfig(t *testing.T) {
	def := Default(ModeDesktop)
	if def.Studio.DramaTurnPauseMs != 200 {
		t.Fatalf("default DramaTurnPauseMs = %d, want 200", def.Studio.DramaTurnPauseMs)
	}

	// Zero struct resolves to default 200ms; explicit 0 on partial struct is preserved; out-of-range resolves to default.
	if got := ResolveStudioConfig(StudioConfig{}); got.DramaTurnPauseMs != 200 {
		t.Fatalf("ResolveStudioConfig(zero).DramaTurnPauseMs = %d, want 200", got.DramaTurnPauseMs)
	}
	if got := ResolveStudioConfig(StudioConfig{DefaultFPS: 24, DramaTurnPauseMs: 0}); got.DramaTurnPauseMs != 0 {
		t.Fatalf("ResolveStudioConfig(explicit 0).DramaTurnPauseMs = %d, want 0", got.DramaTurnPauseMs)
	}
	if got := ResolveStudioConfig(StudioConfig{DramaTurnPauseMs: -1}); got.DramaTurnPauseMs != 200 {
		t.Fatalf("ResolveStudioConfig(-1).DramaTurnPauseMs = %d, want 200", got.DramaTurnPauseMs)
	}
	if got := ResolveStudioConfig(StudioConfig{DramaTurnPauseMs: 3001}); got.DramaTurnPauseMs != 200 {
		t.Fatalf("ResolveStudioConfig(3001).DramaTurnPauseMs = %d, want 200", got.DramaTurnPauseMs)
	}

	// Validation boundary checks: 0 and 3000 pass; -1 and 3001 fail.
	for _, validVal := range []int{0, 200, 3000} {
		c := Default(ModeDesktop)
		c.Studio.DramaTurnPauseMs = validVal
		if err := c.Validate(); err != nil {
			t.Fatalf("DramaTurnPauseMs=%d should validate, got %v", validVal, err)
		}
	}
	for _, invalidVal := range []int{-1, 3001} {
		c := Default(ModeDesktop)
		c.Studio.DramaTurnPauseMs = invalidVal
		if err := c.Validate(); err == nil {
			t.Fatalf("DramaTurnPauseMs=%d should fail validation", invalidVal)
		}
	}

	// Layered JSON -> env -> flag override.
	dir := t.TempDir()
	writeFile(t, dir, FileName, `{"studio":{"drama_turn_pause_ms":350}}`)
	res, err := Load(Source{
		Mode:      ModeDesktop,
		ConfigDir: dir,
		EnvPrefix: "T_",
		LookupEnv: env(map[string]string{"T_STUDIO_DRAMA_TURN_PAUSE_MS": "500"}),
		Args:      []string{"--studio-drama-turn-pause-ms=0"},
	})
	if err != nil {
		t.Fatalf("Load failed: %v", err)
	}
	if res.Config.Studio.DramaTurnPauseMs != 0 {
		t.Fatalf("DramaTurnPauseMs = %d, want 0 from CLI override", res.Config.Studio.DramaTurnPauseMs)
	}
}

func TestEditorConfigDefaultsResolveLayersAndValidation(t *testing.T) {
	for _, m := range Modes() {
		ed := Default(m).Editor
		if ed.CacheWorkers != 2 ||
			ed.CacheQueueCapacity != 128 ||
			ed.CacheTicketTTL != 2*time.Hour ||
			ed.MaxUndoHistory != 100 ||
			ed.FFprobeTimeout != 30*time.Second ||
			ed.ExtractFrameTimeout != 45*time.Second ||
			ed.WaveformTimeout != 90*time.Second ||
			ed.FilmstripTimeout != 2*time.Minute ||
			ed.ProxyTimeout != 5*time.Minute ||
			ed.WaveformSampleRateHz != 8000 ||
			ed.WaveformMaxBuckets != 1200 ||
			ed.FilmstripTileWidth != 160 ||
			ed.FilmstripTileHeight != 90 ||
			ed.FilmstripMaxCols != 12 ||
			ed.FilmstripMaxRows != 8 ||
			ed.MaxLUTFileBytes != 16<<20 ||
			ed.MaxBeatMarkersPerApply != 256 {
			t.Fatalf("mode %s: unexpected default EditorConfig: %+v", m, ed)
		}
	}

	def := Default(ModeDesktop).Editor
	if got := ResolveEditorConfig(EditorConfig{}); got != def {
		t.Fatalf("ResolveEditorConfig(zero) = %+v, want %+v", got, def)
	}
	var nilCfg *Config
	if got := nilCfg.EditorOrDefault(); got != def {
		t.Fatalf("nil.EditorOrDefault() = %+v, want %+v", got, def)
	}
	partial := ResolveEditorConfig(EditorConfig{CacheWorkers: 4, MaxUndoHistory: 50})
	if partial.CacheWorkers != 4 || partial.MaxUndoHistory != 50 ||
		partial.CacheQueueCapacity != def.CacheQueueCapacity || partial.CacheTicketTTL != def.CacheTicketTTL {
		t.Fatalf("ResolveEditorConfig(partial) = %+v", partial)
	}

	for name, mutate := range map[string]func(*EditorConfig){
		"zero cache_workers":              func(e *EditorConfig) { e.CacheWorkers = 0 },
		"negative cache_queue_capacity":   func(e *EditorConfig) { e.CacheQueueCapacity = -1 },
		"zero cache_ticket_ttl":           func(e *EditorConfig) { e.CacheTicketTTL = 0 },
		"zero max_undo_history":           func(e *EditorConfig) { e.MaxUndoHistory = 0 },
		"zero ffprobe_timeout":            func(e *EditorConfig) { e.FFprobeTimeout = 0 },
		"zero extract_frame_timeout":      func(e *EditorConfig) { e.ExtractFrameTimeout = 0 },
		"zero waveform_timeout":           func(e *EditorConfig) { e.WaveformTimeout = 0 },
		"zero filmstrip_timeout":          func(e *EditorConfig) { e.FilmstripTimeout = 0 },
		"zero proxy_timeout":              func(e *EditorConfig) { e.ProxyTimeout = 0 },
		"zero waveform_sample_rate_hz":    func(e *EditorConfig) { e.WaveformSampleRateHz = 0 },
		"zero waveform_max_buckets":       func(e *EditorConfig) { e.WaveformMaxBuckets = 0 },
		"zero filmstrip_tile_width":       func(e *EditorConfig) { e.FilmstripTileWidth = 0 },
		"zero filmstrip_tile_height":      func(e *EditorConfig) { e.FilmstripTileHeight = 0 },
		"zero filmstrip_max_cols":         func(e *EditorConfig) { e.FilmstripMaxCols = 0 },
		"zero filmstrip_max_rows":         func(e *EditorConfig) { e.FilmstripMaxRows = 0 },
		"zero max_lut_file_bytes":         func(e *EditorConfig) { e.MaxLUTFileBytes = 0 },
		"zero max_beat_markers_per_apply": func(e *EditorConfig) { e.MaxBeatMarkersPerApply = 0 },
	} {
		t.Run(name, func(t *testing.T) {
			c := Default(ModeDesktop)
			mutate(&c.Editor)
			if err := c.Validate(); err == nil {
				t.Fatalf("%s: expected validation error", name)
			}
		})
	}

	dir := t.TempDir()
	writeFile(t, dir, FileName, `{
		"editor": {
			"cache_workers": 4,
			"cache_queue_capacity": 256,
			"cache_ticket_ttl": "4h",
			"max_undo_history": 200,
			"ffprobe_timeout": "40s",
			"max_lut_file_bytes": 8388608
		}
	}`)
	res, err := Load(Source{
		Mode:      ModeDesktop,
		ConfigDir: dir,
		EnvPrefix: "T_",
		LookupEnv: env(map[string]string{
			"T_EDITOR_MAX_UNDO_HISTORY": "150",
			"T_EDITOR_CACHE_WORKERS":    "6",
		}),
		Args: []string{"--editor-cache-workers=8", "--editor-extract-frame-timeout=60s"},
	})
	if err != nil {
		t.Fatalf("Load EditorConfig failed: %v", err)
	}
	got := res.Config.Editor
	if got.CacheWorkers != 8 ||
		got.CacheQueueCapacity != 256 ||
		got.CacheTicketTTL != 4*time.Hour ||
		got.MaxUndoHistory != 150 ||
		got.FFprobeTimeout != 40*time.Second ||
		got.ExtractFrameTimeout != 60*time.Second ||
		got.MaxLUTFileBytes != 8388608 {
		t.Fatalf("unexpected layered EditorConfig: %+v", got)
	}
}
