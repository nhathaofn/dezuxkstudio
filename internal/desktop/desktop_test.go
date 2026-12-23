package desktop

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"reflect"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	wailsruntime "github.com/wailsapp/wails/v2/pkg/runtime"

	"app/internal/apperr"
	"app/internal/buildinfo"
	"app/internal/config"
	"app/internal/contracts"
	"app/internal/secrets"
)

// Wails binds every exported method of Bridge; they must match the contract exactly.
func TestBridgeMatchesContract(t *testing.T) {
	bt := reflect.TypeFor[*Bridge]()
	declared := map[string]contracts.BridgeMethod{}
	for _, m := range contracts.Bridge() {
		declared[m.Name] = m
	}
	if bt.NumMethod() != len(declared) {
		t.Fatalf("Bridge exposes %d methods, contract declares %d", bt.NumMethod(), len(declared))
	}
	errType := reflect.TypeFor[error]()
	for i := 0; i < bt.NumMethod(); i++ {
		m := bt.Method(i)
		spec, ok := declared[m.Name]
		if !ok {
			t.Errorf("method %s is not declared in contracts.Bridge()", m.Name)
			continue
		}
		in := m.Type.NumIn() - 1 // receiver
		if in != len(spec.Params) {
			t.Errorf("%s: %d params, contract %d", m.Name, in, len(spec.Params))
			continue
		}
		for p := range spec.Params {
			if m.Type.In(p+1) != spec.Params[p] {
				t.Errorf("%s: param %d is %s, contract %s", m.Name, p, m.Type.In(p+1), spec.Params[p])
			}
		}
		var results []reflect.Type
		for o := 0; o < m.Type.NumOut(); o++ {
			if m.Type.Out(o) != errType {
				results = append(results, m.Type.Out(o))
			}
		}
		switch {
		case spec.Result == nil && len(results) != 0,
			spec.Result != nil && (len(results) != 1 || results[0] != spec.Result):
			t.Errorf("%s: results %v, contract %v", m.Name, results, spec.Result)
		}
	}
}

func TestBridgeLifecycle(t *testing.T) {
	cfg := config.Default(config.ModeDesktop)
	cfg.Desktop.ReadyTimeout = 50 * time.Millisecond

	b := newBridge(cfg, secrets.NewMemory())
	if _, err := b.GetConnectionInfo(); !apperr.IsCode(err, apperr.CodeUnavailable) {
		t.Fatalf("before ready: %v", err)
	}

	b.succeed(connectionInfo(cfg, "ws://127.0.0.1:1/ws", "tok"))
	info, err := b.GetConnectionInfo()
	if err != nil || info.Token != "tok" || info.ActionTimeoutMs != cfg.Realtime.ActionTimeout.Milliseconds() || info.LongActionTimeoutMs != cfg.Realtime.LongActionTimeout.Milliseconds() {
		t.Fatalf("info=%+v err=%v", info, err)
	}
	if err := b.SetRemoteToken("x"); !apperr.IsCode(err, apperr.CodeBadRequest) {
		t.Fatalf("desktop mode must refuse remote token: %v", err)
	}

	failed := newBridge(cfg, secrets.NewMemory())
	failed.fail(errors.New("db locked"))
	if _, err := failed.GetConnectionInfo(); err == nil {
		t.Fatal("fatal error not reported")
	}
}

func TestClientModeReadsTokenFromCredentialStore(t *testing.T) {
	cfg := config.Default(config.ModeClient)
	cfg.Client.RemoteURL = "wss://core.example.com/ws"
	store := secrets.NewMemory()
	b := newBridge(cfg, store)
	b.succeed(connectionInfo(cfg, cfg.Client.RemoteURL, ""))

	if err := b.SetRemoteToken("remote-secret"); err != nil {
		t.Fatal(err)
	}
	info, err := b.GetConnectionInfo()
	if err != nil || info.Token != "remote-secret" {
		t.Fatalf("info=%+v err=%v", info, err)
	}
}

func TestContentSecurityPolicy(t *testing.T) {
	desktop := contentSecurityPolicy(config.Default(config.ModeDesktop))
	if !strings.Contains(desktop, "ws://127.0.0.1:*") || !strings.Contains(desktop, "http://127.0.0.1:*") || strings.Contains(desktop, "example.com") {
		t.Errorf("desktop CSP: %s", desktop)
	}
	if buildinfo.IsDev() {
		if !strings.Contains(desktop, "style-src 'self' 'unsafe-inline'; style-src-attr 'unsafe-inline'") {
			t.Errorf("dev desktop style-src CSP must allow inline <style> tags for Vite: %s", desktop)
		}
		if !strings.Contains(desktop, "script-src 'self' 'unsafe-inline'") {
			t.Errorf("dev desktop script-src CSP must allow inline preamble for Vite: %s", desktop)
		}
	} else {
		if !strings.Contains(desktop, "style-src 'self'; style-src-attr 'unsafe-inline'") {
			t.Errorf("desktop style-src CSP must disallow inline <style> tags: %s", desktop)
		}
		if strings.Contains(desktop, "style-src 'self' 'unsafe-inline'") {
			t.Errorf("desktop CSP must not allow unsafe-inline in style-src: %s", desktop)
		}
	}
	if !strings.Contains(desktop, "object-src 'none'") || !strings.Contains(desktop, "img-src 'self' data: blob:") || !strings.Contains(desktop, "media-src 'self' data: blob:") {
		t.Errorf("hardening directives missing: %s", desktop)
	}

	pinnedCfg := config.Default(config.ModeDesktop)
	pinnedCfg.Server.Port = 43210
	pinnedCSP := contentSecurityPolicy(pinnedCfg)
	if !strings.Contains(pinnedCSP, "ws://127.0.0.1:43210") || !strings.Contains(pinnedCSP, "http://127.0.0.1:43210") {
		t.Errorf("expected pinned port in desktop CSP: %s", pinnedCSP)
	}

	// CSP directive injection via malformed remote_url host must be rejected.
	injectedCfg := config.Default(config.ModeClient)
	injectedCfg.Client.RemoteURL = "wss://evil.com;script-src 'unsafe-inline'/ws"
	injectedCSP := contentSecurityPolicy(injectedCfg)
	if strings.Contains(injectedCSP, "evil.com") || (!buildinfo.IsDev() && strings.Contains(injectedCSP, "script-src 'self' 'unsafe-inline'")) {
		t.Errorf("CSP injection leaked into policy: %s", injectedCSP)
	}

	for _, tc := range []struct {
		remote string
		want   []string
	}{
		{"wss://core.example.com:8443/ws", []string{"wss://core.example.com:8443", "https://core.example.com:8443"}},
		{"https://core.example.com:8443/ws", []string{"wss://core.example.com:8443", "https://core.example.com:8443"}},
		{"ws://core.local:9000/ws", []string{"ws://core.local:9000", "http://core.local:9000"}},
		{"http://core.local:9000", []string{"ws://core.local:9000", "http://core.local:9000"}},
	} {
		cfg := config.Default(config.ModeClient)
		cfg.Client.RemoteURL = tc.remote
		client := contentSecurityPolicy(cfg)
		for _, w := range tc.want {
			if !strings.Contains(client, w) {
				t.Errorf("remote=%s: expected %q in CSP %s", tc.remote, w, client)
			}
		}
		if strings.Contains(client, "ws://127.0.0.1") {
			t.Errorf("remote=%s: unexpected loopback in client CSP %s", tc.remote, client)
		}
	}
}

// A slow start answers "still starting" (retryable) through the real Wails error formatter
// shape; a real startup failure is never marked retryable.
func TestBridgeSlowStartIsRetryable(t *testing.T) {
	cfg := config.Default(config.ModeDesktop)
	cfg.Desktop.ReadyTimeout = 30 * time.Millisecond
	b := newBridge(cfg, secrets.NewMemory())

	_, err := b.GetConnectionInfo()
	body := contracts.NewErrorBody(err)
	if body.Code != apperr.CodeUnavailable || body.Details[DetailStarting] != true {
		t.Fatalf("slow start must be retryable, got %+v", body)
	}
	go func() {
		time.Sleep(40 * time.Millisecond) // core comes up after the first polling window
		b.succeed(connectionInfo(cfg, "ws://127.0.0.1:1/ws", "tok"))
	}()
	var info contracts.ConnectionInfo
	for i := 0; i < 10; i++ { // what the frontend does
		if info, err = b.GetConnectionInfo(); err == nil {
			break
		}
	}
	if err != nil || info.Token != "tok" {
		t.Fatalf("core never became reachable: %v", err)
	}

	failed := newBridge(cfg, secrets.NewMemory())
	failed.fail(apperr.Unavailable("db locked"))
	_, err = failed.GetConnectionInfo()
	if fb := contracts.NewErrorBody(err); fb.Details[DetailStarting] == true {
		t.Fatalf("a real startup failure must not be retried: %+v", fb)
	}
}

func TestBridgeBrowseNilContext(t *testing.T) {
	b := newBridge(config.Default(config.ModeDesktop), secrets.NewMemory())

	if ctx, err := b.requireContext(); ctx != nil || !apperr.IsCode(err, apperr.CodeUnavailable) || !strings.Contains(err.Error(), "desktop window is not ready") {
		t.Fatalf("requireContext without wailsCtx = (%v, %v), want unavailable", ctx, err)
	}

	checkUnavailable := func(name string, err error) {
		t.Helper()
		if err == nil || !apperr.IsCode(err, apperr.CodeUnavailable) || !strings.Contains(err.Error(), "desktop window is not ready") {
			t.Errorf("%s: err = %v, want CodeUnavailable(%q)", name, err, "desktop window is not ready")
		}
	}

	for _, tc := range []struct {
		name string
		call func(string) (string, error)
	}{
		{"BrowseExecutable", b.BrowseExecutable},
		{"BrowseImage", b.BrowseImage},
		{"BrowseMedia", b.BrowseMedia},
		{"BrowseDirectory", b.BrowseDirectory},
	} {
		got, err := tc.call("")
		if got != "" {
			t.Errorf("%s: got %q, want empty", tc.name, got)
		}
		checkUnavailable(tc.name, err)
	}

	gotImgs, err := b.BrowseImages("")
	if gotImgs != nil {
		t.Errorf("BrowseImages: got %v, want nil", gotImgs)
	}
	checkUnavailable("BrowseImages", err)

	gotMediaFiles, err := b.BrowseMediaFiles("")
	if gotMediaFiles != nil {
		t.Errorf("BrowseMediaFiles: got %v, want nil", gotMediaFiles)
	}
	checkUnavailable("BrowseMediaFiles", err)

	ctxKey := struct{}{}
	wantCtx := context.WithValue(context.Background(), ctxKey, "ready")
	b.setWailsContext(wantCtx)
	gotCtx, err := b.requireContext()
	if err != nil || gotCtx != wantCtx {
		t.Fatalf("requireContext after setWailsContext = (%v, %v), want (%v, nil)", gotCtx, err, wantCtx)
	}
}

func TestBridgePickerTitleAndFilters(t *testing.T) {
	if got := defaultPickerTitle("", "Select Executable"); got != "Select Executable" {
		t.Errorf("defaultPickerTitle empty = %q, want %q", got, "Select Executable")
	}
	if got := defaultPickerTitle("Choose FFmpeg", "Select Executable"); got != "Choose FFmpeg" {
		t.Errorf("defaultPickerTitle custom = %q, want %q", got, "Choose FFmpeg")
	}

	imgFilters := imageWindowsFilters()
	wantImgFilters := []wailsruntime.FileFilter{
		{DisplayName: "Images (*.png;*.jpg;*.jpeg;*.webp)", Pattern: "*.png;*.jpg;*.jpeg;*.webp"},
		{DisplayName: "All Files (*.*)", Pattern: "*.*"},
	}
	if !reflect.DeepEqual(imgFilters, wantImgFilters) {
		t.Errorf("imageWindowsFilters() = %+v, want %+v", imgFilters, wantImgFilters)
	}

	mediaFilters := mediaWindowsFilters()
	wantMediaFilters := []wailsruntime.FileFilter{
		{
			DisplayName: "Media Files (*.mp4;*.mov;*.webm;*.mkv;*.avi;*.mp3;*.wav;*.m4a;*.aac;*.ogg;*.flac;*.png;*.jpg;*.jpeg;*.webp)",
			Pattern:     "*.mp4;*.mov;*.m4v;*.webm;*.mkv;*.avi;*.mp3;*.wav;*.m4a;*.aac;*.ogg;*.opus;*.flac;*.png;*.jpg;*.jpeg;*.webp",
		},
		{DisplayName: "Video Files (*.mp4;*.mov;*.m4v;*.webm;*.mkv;*.avi)", Pattern: "*.mp4;*.mov;*.m4v;*.webm;*.mkv;*.avi"},
		{DisplayName: "Audio Files (*.mp3;*.wav;*.m4a;*.aac;*.ogg;*.opus;*.flac)", Pattern: "*.mp3;*.wav;*.m4a;*.aac;*.ogg;*.opus;*.flac"},
		{DisplayName: "Images (*.png;*.jpg;*.jpeg;*.webp)", Pattern: "*.png;*.jpg;*.jpeg;*.webp"},
		{DisplayName: "All Files (*.*)", Pattern: "*.*"},
	}
	if !reflect.DeepEqual(mediaFilters, wantMediaFilters) {
		t.Errorf("mediaWindowsFilters() = %+v, want %+v", mediaFilters, wantMediaFilters)
	}

	gotFilters := pickerFilters(imgFilters)
	if runtime.GOOS == "windows" {
		if !reflect.DeepEqual(gotFilters, wantImgFilters) {
			t.Errorf("pickerFilters() on windows = %+v, want %+v", gotFilters, wantImgFilters)
		}
	} else {
		wantNonWin := []wailsruntime.FileFilter{
			{DisplayName: "All Files (*)", Pattern: "*"},
		}
		if !reflect.DeepEqual(gotFilters, wantNonWin) {
			t.Errorf("pickerFilters() on %s = %+v, want %+v", runtime.GOOS, gotFilters, wantNonWin)
		}
	}
}

func TestShellShutdownWaitsForStartup(t *testing.T) {
	cfg := config.Default(config.ModeDesktop)
	s := &shell{
		o:      Options{Config: cfg, Logger: slog.New(slog.NewTextHandler(io.Discard, nil))},
		bridge: newBridge(cfg, secrets.NewMemory()),
	}
	started := make(chan struct{})
	release := make(chan struct{})
	var finished atomic.Bool

	s.mu.Lock()
	_, cancel := context.WithCancel(context.Background())
	s.startupCancel = cancel
	s.startupWG.Add(1)
	s.mu.Unlock()

	go func() {
		defer s.startupWG.Done()
		close(started)
		<-release
		finished.Store(true)
	}()
	<-started

	shutdownDone := make(chan struct{})
	go func() {
		s.shutdown(context.Background())
		close(shutdownDone)
	}()

	select {
	case <-shutdownDone:
		t.Fatal("shutdown returned before startup goroutine exited")
	case <-time.After(30 * time.Millisecond):
	}
	close(release)
	<-shutdownDone
	if !finished.Load() {
		t.Fatal("expected startup goroutine to complete before shutdown returned")
	}
}
