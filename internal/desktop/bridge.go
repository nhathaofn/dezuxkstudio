// Package desktop hosts the Wails shell: window options, the frontend bridge, the
// dynamic Content-Security-Policy and the core lifecycle.
package desktop

import (
	"context"
	"encoding/base64"
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	wailsruntime "github.com/wailsapp/wails/v2/pkg/runtime"

	"app/internal/apperr"
	"app/internal/buildinfo"
	"app/internal/config"
	"app/internal/contracts"
	"app/internal/secrets"
)

// Bridge is bound to the frontend by Wails. Every exported method becomes callable
// from JavaScript, so it must only expose the methods declared in contracts.Bridge().
type Bridge struct {
	cfg     *config.Config
	secrets secrets.Store

	ready     chan struct{}
	readyOnce sync.Once
	mu        sync.RWMutex
	info      contracts.ConnectionInfo
	err       error
	wailsCtx  context.Context
}

func newBridge(cfg *config.Config, store secrets.Store) *Bridge {
	return &Bridge{cfg: cfg, secrets: store, ready: make(chan struct{})}
}

// DetailStarting marks the "core is still starting" error: the UI calls again instead of
// showing a fatal screen. A real startup failure arrives through fail() and is never retried.
const DetailStarting = "starting"

// GetConnectionInfo waits up to desktop.ready_timeout for the core and returns how to reach it.
// The timeout is a polling window, not a verdict: a slow start (migration backup, antivirus scan)
// returns a retryable "starting" error and the UI keeps waiting, like a heartbeat.
func (b *Bridge) GetConnectionInfo() (contracts.ConnectionInfo, error) {
	timer := time.NewTimer(b.cfg.Desktop.ReadyTimeout)
	defer timer.Stop()
	select {
	case <-b.ready:
	case <-timer.C:
		return contracts.ConnectionInfo{}, apperr.Unavailable("the application core is still starting").
			WithDetails(map[string]any{DetailStarting: true})
	}

	b.mu.RLock()
	info, err := b.info, b.err
	b.mu.RUnlock()
	if err != nil {
		return contracts.ConnectionInfo{}, err
	}
	if b.cfg.Mode == config.ModeClient && b.cfg.Client.AuthToken == "" {
		token, err := b.secrets.Get(secrets.KeyRemoteAuthToken)
		if err != nil && !errors.Is(err, secrets.ErrNotFound) {
			return contracts.ConnectionInfo{}, apperr.Wrap(apperr.CodeUnavailable, "could not read the credential store", err)
		}
		info.Token = token
	}
	return info, nil
}

// GetBuildInfo returns build metadata.
func (b *Bridge) GetBuildInfo() contracts.BuildInfo {
	return contracts.NewBuildInfo(buildinfo.Get())
}

// SetRemoteToken stores the client-mode token in the OS credential store.
func (b *Bridge) SetRemoteToken(token string) error {
	if b.cfg.Mode != config.ModeClient {
		return apperr.New(apperr.CodeBadRequest, "remote token is only used in client mode")
	}
	if err := b.secrets.Set(secrets.KeyRemoteAuthToken, token); err != nil {
		return apperr.Wrap(apperr.CodeUnavailable, "could not write the credential store", err)
	}
	return nil
}

// BrowseExecutable opens a native file picker to select an executable file.
func (b *Bridge) BrowseExecutable(title string) (string, error) {
	return b.browseFile(title, "Select Executable", []wailsruntime.FileFilter{
		{DisplayName: "Executables (*.exe)", Pattern: "*.exe"},
		{DisplayName: "All Files (*.*)", Pattern: "*.*"},
	})
}

// BrowseImage opens a native file picker to select an image file.
func (b *Bridge) BrowseImage(title string) (string, error) {
	return b.browseFile(title, "Select Image", imageWindowsFilters())
}

// BrowseImages opens a native file picker to select multiple image files.
func (b *Bridge) BrowseImages(title string) ([]string, error) {
	return b.browseFiles(title, "Select Images", imageWindowsFilters())
}

// BrowseMedia opens a native file picker to select a video, audio, or image file.
func (b *Bridge) BrowseMedia(title string) (string, error) {
	return b.browseFile(title, "Select Media", mediaWindowsFilters())
}

// BrowseMediaFiles opens a native file picker to select multiple video, audio, or image files.
func (b *Bridge) BrowseMediaFiles(title string) ([]string, error) {
	return b.browseFiles(title, "Select Media Files", mediaWindowsFilters())
}

// BrowseDirectory opens a native directory picker to select a folder.
func (b *Bridge) BrowseDirectory(title string) (string, error) {
	ctx, err := b.requireContext()
	if err != nil {
		return "", err
	}
	selected, err := wailsruntime.OpenDirectoryDialog(ctx, wailsruntime.OpenDialogOptions{
		Title: defaultPickerTitle(title, "Select Folder"),
	})
	if err != nil {
		return "", apperr.Wrap(apperr.CodeInternal, "failed to open directory dialog", err)
	}
	return selected, nil
}

func (b *Bridge) requireContext() (context.Context, error) {
	b.mu.RLock()
	ctx := b.wailsCtx
	b.mu.RUnlock()
	if ctx == nil {
		return nil, apperr.Unavailable("desktop window is not ready")
	}
	return ctx, nil
}

func (b *Bridge) browseFile(title, defaultTitle string, windowsFilters []wailsruntime.FileFilter) (string, error) {
	ctx, err := b.requireContext()
	if err != nil {
		return "", err
	}
	selected, err := wailsruntime.OpenFileDialog(ctx, wailsruntime.OpenDialogOptions{
		Title:   defaultPickerTitle(title, defaultTitle),
		Filters: pickerFilters(windowsFilters),
	})
	if err != nil {
		return "", apperr.Wrap(apperr.CodeInternal, "failed to open file dialog", err)
	}
	return selected, nil
}

func (b *Bridge) browseFiles(title, defaultTitle string, windowsFilters []wailsruntime.FileFilter) ([]string, error) {
	ctx, err := b.requireContext()
	if err != nil {
		return nil, err
	}
	selected, err := wailsruntime.OpenMultipleFilesDialog(ctx, wailsruntime.OpenDialogOptions{
		Title:   defaultPickerTitle(title, defaultTitle),
		Filters: pickerFilters(windowsFilters),
	})
	if err != nil {
		return nil, apperr.Wrap(apperr.CodeInternal, "failed to open multiple files dialog", err)
	}
	return selected, nil
}

func defaultPickerTitle(title, fallback string) string {
	if title == "" {
		return fallback
	}
	return title
}

func pickerFilters(windowsFilters []wailsruntime.FileFilter) []wailsruntime.FileFilter {
	if runtime.GOOS != "windows" {
		return []wailsruntime.FileFilter{
			{DisplayName: "All Files (*)", Pattern: "*"},
		}
	}
	return windowsFilters
}

func imageWindowsFilters() []wailsruntime.FileFilter {
	return []wailsruntime.FileFilter{
		{DisplayName: "Images (*.png;*.jpg;*.jpeg;*.webp)", Pattern: "*.png;*.jpg;*.jpeg;*.webp"},
		{DisplayName: "All Files (*.*)", Pattern: "*.*"},
	}
}

func mediaWindowsFilters() []wailsruntime.FileFilter {
	return []wailsruntime.FileFilter{
		{
			DisplayName: "Media Files (*.mp4;*.mov;*.webm;*.mkv;*.avi;*.mp3;*.wav;*.m4a;*.aac;*.ogg;*.flac;*.png;*.jpg;*.jpeg;*.webp)",
			Pattern:     "*.mp4;*.mov;*.m4v;*.webm;*.mkv;*.avi;*.mp3;*.wav;*.m4a;*.aac;*.ogg;*.opus;*.flac;*.png;*.jpg;*.jpeg;*.webp",
		},
		{DisplayName: "Video Files (*.mp4;*.mov;*.m4v;*.webm;*.mkv;*.avi)", Pattern: "*.mp4;*.mov;*.m4v;*.webm;*.mkv;*.avi"},
		{DisplayName: "Audio Files (*.mp3;*.wav;*.m4a;*.aac;*.ogg;*.opus;*.flac)", Pattern: "*.mp3;*.wav;*.m4a;*.aac;*.ogg;*.opus;*.flac"},
		{DisplayName: "Images (*.png;*.jpg;*.jpeg;*.webp)", Pattern: "*.png;*.jpg;*.jpeg;*.webp"},
		{DisplayName: "All Files (*.*)", Pattern: "*.*"},
	}
}

func (b *Bridge) setWailsContext(ctx context.Context) {
	b.mu.Lock()
	b.wailsCtx = ctx
	b.mu.Unlock()
}

func (b *Bridge) succeed(info contracts.ConnectionInfo) {
	b.mu.Lock()
	b.info = info
	b.mu.Unlock()
	b.readyOnce.Do(func() { close(b.ready) })
}

func (b *Bridge) fail(err error) {
	b.mu.Lock()
	if b.err == nil {
		b.err = err
	}
	b.mu.Unlock()
	b.readyOnce.Do(func() { close(b.ready) })
}

func connectionInfo(cfg *config.Config, wsURL, token string) contracts.ConnectionInfo {
	return contracts.ConnectionInfo{
		Mode:                  cfg.Mode,
		WSURL:                 wsURL,
		Token:                 token,
		ActionTimeoutMs:       cfg.Realtime.ActionTimeout.Milliseconds(),
		LongActionTimeoutMs:   cfg.Realtime.LongActionTimeout.Milliseconds(),
		PingIntervalMs:        cfg.Realtime.PingInterval.Milliseconds(),
		CheckUpdatesOnStartup: cfg.Update.CheckOnStartup && cfg.Update.FeedURL != "",
	}
}

// BrowseStudioFile reads only the file explicitly selected in the native dialog.
// This also works when the Studio server runs on another machine.
func (b *Bridge) BrowseStudioFile(kind string) ([]string, error) {
	filters := imageWindowsFilters()
	title := "Select Image"
	limit := b.cfg.Server.MaxMediaUploadBytes
	if limit <= 0 {
		limit = config.Default(config.ModeDesktop).Server.MaxMediaUploadBytes
	}
	const maxDocLimit = int64(32 << 20)
	switch kind {
	case "script":
		filters = []wailsruntime.FileFilter{
			{DisplayName: "Scripts & Documents (*.txt;*.md;*.srt;*.docx;*.pdf;*.rtf;*.odt)", Pattern: "*.txt;*.md;*.markdown;*.srt;*.vtt;*.fountain;*.docx;*.odt;*.rtf;*.pdf"},
			{DisplayName: "All Files (*.*)", Pattern: "*.*"},
		}
		title = "Select Script"
		limit = min(limit, maxDocLimit)
	case "attachment":
		filters = []wailsruntime.FileFilter{
			{DisplayName: "Scripts, Documents & Images", Pattern: "*.txt;*.md;*.markdown;*.srt;*.vtt;*.fountain;*.docx;*.odt;*.rtf;*.pdf;*.png;*.jpg;*.jpeg;*.webp"},
			{DisplayName: "Scripts & Documents (*.txt;*.md;*.srt;*.docx;*.pdf;*.rtf;*.odt)", Pattern: "*.txt;*.md;*.markdown;*.srt;*.vtt;*.fountain;*.docx;*.odt;*.rtf;*.pdf"},
			{DisplayName: "Images (*.png;*.jpg;*.jpeg;*.webp)", Pattern: "*.png;*.jpg;*.jpeg;*.webp"},
			{DisplayName: "All Files (*.*)", Pattern: "*.*"},
		}
		title = "Attach File"
		limit = min(limit, maxDocLimit)
	case "image":
		// default image filters & limit
	default:
		return nil, apperr.Validation("unsupported Studio file type")
	}
	path, err := b.browseFile(title, title, filters)
	if err != nil || path == "" {
		return nil, err
	}
	ext := strings.ToLower(filepath.Ext(path))
	isScriptExt := func(e string) bool {
		switch e {
		case ".txt", ".md", ".markdown", ".srt", ".vtt", ".fountain", ".docx", ".odt", ".rtf", ".pdf":
			return true
		default:
			return false
		}
	}
	isImageExt := func(e string) bool {
		switch e {
		case ".png", ".jpg", ".jpeg", ".webp", ".gif", ".bmp", ".avif":
			return true
		default:
			return false
		}
	}
	switch kind {
	case "script":
		if !isScriptExt(ext) {
			return nil, apperr.Validation("expected script or document file (.txt, .md, .srt, .docx, .pdf, .rtf, .odt)")
		}
	case "image":
		if !isImageExt(ext) {
			return nil, apperr.Validation("expected an image file")
		}
	case "attachment":
		if !isScriptExt(ext) && !isImageExt(ext) {
			return nil, apperr.Validation("unsupported attachment file type")
		}
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() > limit {
		return nil, apperr.Validation("invalid or oversized Studio file")
	}
	data, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > limit {
		return nil, apperr.Validation("Studio file too large")
	}
	return []string{filepath.Base(path), base64.StdEncoding.EncodeToString(data)}, nil
}
