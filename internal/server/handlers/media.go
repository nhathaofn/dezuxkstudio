package handlers

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"io"
	"io/fs"
	"log/slog"
	"mime"
	"mime/multipart"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
	"unicode"

	"app/internal/apperr"
	"app/internal/config"
	"app/internal/engine"
	"app/internal/fsutil"
	"app/internal/security"
)

// AssetResolver resolves an asset_id to its backing file path and registered root directory.
type AssetResolver interface {
	ResolveAsset(ctx context.Context, assetID string) (filePath string, registeredRoot string, err error)
}

// AssetResolverFunc is an adapter to allow the use of ordinary functions as AssetResolvers.
type AssetResolverFunc func(ctx context.Context, assetID string) (string, string, error)

// ResolveAsset calls f(ctx, assetID).
func (f AssetResolverFunc) ResolveAsset(ctx context.Context, assetID string) (string, string, error) {
	return f(ctx, assetID)
}

type mediaDownloadConfig struct {
	mediaDirFunc   func() string
	ticketSigner   *security.TicketSigner
	assetResolver  AssetResolver
	fileGuard      engine.FileGuard
	authToken      string
	allowAnonymous bool
	enforceAuth    bool
}

// MediaDownloadOption configures MediaDownload.
type MediaDownloadOption func(*mediaDownloadConfig)

// WithMediaDirFunc sets the dynamic getter function for the active media directory.
func WithMediaDirFunc(fn func() string) MediaDownloadOption {
	return func(c *mediaDownloadConfig) {
		c.mediaDirFunc = fn
	}
}

// WithTicketSigner sets the TicketSigner used to verify HMAC signed media tickets.
func WithTicketSigner(signer *security.TicketSigner) MediaDownloadOption {
	return func(c *mediaDownloadConfig) {
		c.ticketSigner = signer
	}
}

// WithAssetResolver sets the AssetResolver used to resolve asset_id to file paths.
func WithAssetResolver(resolver AssetResolver) MediaDownloadOption {
	return func(c *mediaDownloadConfig) {
		c.assetResolver = resolver
	}
}

// WithFileGuard sets an optional FileGuard enforced against resolved download targets (e.g. headless server mode).
func WithFileGuard(guard engine.FileGuard) MediaDownloadOption {
	return func(c *mediaDownloadConfig) {
		c.fileGuard = guard
	}
}

// WithAuth configures master token or anonymous authentication for MediaDownload.
func WithAuth(token string, allowAnonymous bool) MediaDownloadOption {
	return func(c *mediaDownloadConfig) {
		c.authToken = token
		c.allowAnonymous = allowAnonymous
		c.enforceAuth = true
	}
}

const (
	// MediaStagingSubdir holds HTTP-uploaded inputs and their sibling outputs under MediaDir.
	MediaStagingSubdir = "staging"

	// maxFilenameRunes bounds sanitized upload stem length so Windows MAX_PATH limits are never exceeded in staging subdirs.
	maxFilenameRunes = 80
)

var downloadMimeByExt = map[string]string{
	".png":    "image/png",
	".jpg":    "image/jpeg",
	".jpeg":   "image/jpeg",
	".webp":   "image/webp",
	".gif":    "image/gif",
	".bmp":    "image/bmp",
	".tif":    "image/tiff",
	".tiff":   "image/tiff",
	".avif":   "image/avif",
	".mp4":    "video/mp4",
	".m4v":    "video/x-m4v",
	".mov":    "video/quicktime",
	".webm":   "video/webm",
	".mkv":    "video/x-matroska",
	".avi":    "video/x-msvideo",
	".mxf":    "application/mxf",
	".mp3":    "audio/mpeg",
	".wav":    "audio/wav",
	".ogg":    "audio/ogg",
	".flac":   "audio/flac",
	".aac":    "audio/aac",
	".m4a":    "audio/mp4",
	".opus":   "audio/opus",
	".zip":    "application/zip",
	".fcpxml": "application/xml; charset=utf-8",
	".otio":   "application/json; charset=utf-8",
	".cube":   "text/plain; charset=utf-8",
	".srt":    "text/plain; charset=utf-8",
	".vtt":    "text/vtt; charset=utf-8",
	".ass":    "text/plain; charset=utf-8",
}

// forceAttachmentExts lists scriptable/XML/subtitle/LUT formats that must never be rendered inline on preview.
var forceAttachmentExts = map[string]bool{
	".fcpxml": true,
	".otio":   true,
	".ass":    true,
	".srt":    true,
	".vtt":    true,
	".cube":   true,
}

// allowedStudioJSONFilenames restricts downloadable .json files to non-secret studio project metadata.
var allowedStudioJSONFilenames = map[string]bool{
	"asset_bible.json":       true,
	"shots.json":             true,
	"normalized_script.json": true,
	"project.json":           true,
}

type mediaUploadResponse struct {
	Path string `json:"path"`
	Name string `json:"name"`
	Size int64  `json:"size"`
}

// MediaUpload handles POST /api/media/upload for remote/browser clients that cannot
// address server files by local path. Files are stored inside <mediaDir>/staging/<id>/<name>
// so AccessPolicy and watermark nodes accept them without opening arbitrary filesystem access.
func MediaUpload(mediaDir string, maxBytes int64) http.Handler {
	if maxBytes <= 0 {
		maxBytes = config.Default(config.ModeDesktop).Server.MaxMediaUploadBytes
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeError(w, http.StatusMethodNotAllowed, apperr.New(apperr.CodeBadRequest, "method not allowed"))
			return
		}
		if strings.TrimSpace(mediaDir) == "" {
			writeError(w, http.StatusInternalServerError, apperr.Unavailable("media staging is unavailable"))
			return
		}

		if r.ContentLength > maxBytes {
			writeError(w, http.StatusRequestEntityTooLarge, apperr.Validation("uploaded file exceeds maximum size"))
			return
		}
		ctl := http.NewResponseController(w)
		body := &uploadBody{ReadCloser: r.Body, ctl: ctl, ctx: r.Context()}
		r.Body = http.MaxBytesReader(w, body, maxBytes)
		reader, err := r.MultipartReader()
		if err != nil {
			writeError(w, http.StatusBadRequest, apperr.Validation("invalid multipart upload"))
			return
		}
		var src *multipart.Part
		for {
			src, err = reader.NextPart()
			if err != nil {
				var tooLarge *http.MaxBytesError
				if errors.As(err, &tooLarge) {
					writeError(w, http.StatusRequestEntityTooLarge, apperr.Validation("uploaded file exceeds maximum size"))
					return
				}
				writeError(w, http.StatusBadRequest, apperr.Validation("missing 'file' form field"))
				return
			}
			if src.FormName() == "file" && src.FileName() != "" {
				break
			}
		}
		var sniff [512]byte
		n, err := io.ReadFull(src, sniff[:])
		if err != nil && !errors.Is(err, io.EOF) && !errors.Is(err, io.ErrUnexpectedEOF) {
			var maxErr *http.MaxBytesError
			if errors.As(err, &maxErr) {
				writeError(w, http.StatusRequestEntityTooLarge, apperr.Validation("uploaded file exceeds maximum size"))
				return
			}
			writeError(w, http.StatusBadRequest, apperr.New(apperr.CodeBadRequest, "failed to read uploaded file"))
			return
		}
		if n == 0 {
			writeError(w, http.StatusBadRequest, apperr.Validation("uploaded file is empty"))
			return
		}

		userExt := normalizedUploadExt(src.FileName())
		mimeType, canonicalExt, ok := sniffUploadMedia(sniff[:n], userExt)
		if !ok {
			writeError(w, http.StatusUnsupportedMediaType, apperr.Validation("unsupported media type: only PNG, JPEG, WebP, MP4, MOV, M4V, WebM, MKV, AVI, MXF, MP3, WAV, M4A, AAC, OGG, Opus, and FLAC files are supported"))
			return
		}

		safeName := sanitizeMediaFilename(src.FileName(), mimeType, canonicalExt)
		uploadsMu.Lock()
		destDir, destPath, err := allocateStagingPath(mediaDir, safeName)
		if err == nil {
			uploads[filepath.Base(destDir)] = true
		}
		uploadsMu.Unlock()
		if err == nil {
			defer func() { uploadsMu.Lock(); delete(uploads, filepath.Base(destDir)); uploadsMu.Unlock() }()
		}
		if err != nil {
			writeError(w, http.StatusInternalServerError, apperr.Wrap(apperr.CodeInternal, "failed to prepare staging directory", err))
			return
		}

		var written int64
		writeErr := fsutil.WriteAtomic(destPath, 0o600, func(dst io.Writer) error {
			var cerr error
			written, cerr = io.Copy(dst, io.MultiReader(bytes.NewReader(sniff[:n]), src))
			if cerr != nil {
				return cerr
			}
			// Check the remaining form against the same byte limit before committing.
			for {
				_, err := reader.NextPart()
				if err == io.EOF {
					return r.Context().Err()
				}
				if err != nil {
					return err
				}
			}
		})
		if writeErr != nil {
			_ = os.RemoveAll(destDir)
			var maxErr *http.MaxBytesError
			if errors.As(writeErr, &maxErr) {
				writeError(w, http.StatusRequestEntityTooLarge, apperr.Validation("uploaded file exceeds maximum size"))
				return
			}
			writeError(w, http.StatusInternalServerError, apperr.Wrap(apperr.CodeInternal, "failed to save uploaded file", writeErr))
			return
		}

		writeJSON(w, http.StatusOK, mediaUploadResponse{
			Path: destPath,
			Name: safeName,
			Size: written,
		})
	})
}

// MediaDownload handles GET /api/media/download supporting asset_id with signed HMAC tickets
// or valid Bearer tokens, as well as authorized path resolution inside mediaDir.
// It streams files using http.ServeContent to support HTTP 206 Range requests and video seeking.
func MediaDownload(mediaDir string, opts ...MediaDownloadOption) http.Handler {
	cfg := mediaDownloadConfig{}
	for _, opt := range opts {
		if opt != nil {
			opt(&cfg)
		}
	}

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			writeError(w, http.StatusMethodNotAllowed, apperr.New(apperr.CodeBadRequest, "method not allowed"))
			return
		}

		// Security: Reject ANY ?token= query parameter carrying master tokens.
		// Master tokens must NEVER be passed via URL query strings.
		if r.URL.Query().Has("token") || r.URL.Query().Get("token") != "" {
			writeError(w, http.StatusBadRequest, apperr.Validation("token query parameter is forbidden; master tokens must not be passed via URL query strings"))
			return
		}

		assetID := strings.TrimSpace(r.URL.Query().Get("asset_id"))
		rawPath := strings.TrimSpace(r.URL.Query().Get("path"))

		if assetID == "" && rawPath == "" {
			writeError(w, http.StatusBadRequest, apperr.Validation("missing or invalid 'asset_id' or 'path' query parameter"))
			return
		}
		if (assetID != "" && strings.ContainsRune(assetID, 0)) || (rawPath != "" && strings.ContainsRune(rawPath, 0)) {
			writeError(w, http.StatusBadRequest, apperr.Validation("invalid character in identifier"))
			return
		}

		ticketStr := strings.TrimSpace(r.URL.Query().Get("ticket"))
		purpose := security.PurposeDownload

		if ticketStr != "" {
			if assetID == "" {
				writeError(w, http.StatusBadRequest, apperr.Validation("ticket authentication requires 'asset_id' parameter"))
				return
			}
			if cfg.ticketSigner == nil {
				writeError(w, http.StatusUnauthorized, apperr.New(apperr.CodeUnauthorized, "ticket signer not configured"))
				return
			}

			purposeParam := strings.TrimSpace(r.URL.Query().Get("purpose"))
			var claims *security.TicketClaims
			var err error

			if purposeParam != "" {
				if purposeParam != security.PurposePreview && purposeParam != security.PurposeDownload {
					writeError(w, http.StatusBadRequest, apperr.Validation("invalid purpose; must be 'preview' or 'download'"))
					return
				}
				claims, err = cfg.ticketSigner.VerifyTicket(ticketStr, assetID, purposeParam)
			} else {
				claims, err = cfg.ticketSigner.VerifyTicket(ticketStr, assetID, security.PurposePreview)
				if errors.Is(err, security.ErrPurposeMismatch) {
					claims, err = cfg.ticketSigner.VerifyTicket(ticketStr, assetID, security.PurposeDownload)
				}
			}

			if err != nil {
				if errors.Is(err, security.ErrExpiredTicket) {
					writeError(w, http.StatusUnauthorized, apperr.New(apperr.CodeUnauthorized, "ticket expired"))
					return
				}
				if errors.Is(err, security.ErrTicketReplayed) {
					writeError(w, http.StatusForbidden, apperr.New(apperr.CodeUnauthorized, "download ticket already used"))
					return
				}
				if errors.Is(err, security.ErrInvalidSignature) {
					writeError(w, http.StatusForbidden, apperr.New(apperr.CodeUnauthorized, "invalid ticket signature"))
					return
				}
				writeError(w, http.StatusForbidden, apperr.Wrap(apperr.CodeUnauthorized, "invalid media ticket", err))
				return
			}
			purpose = claims.Purpose
		} else {
			if cfg.enforceAuth {
				if cfg.authToken == "" && cfg.allowAnonymous {
					// Anonymous access allowed
				} else {
					bearer := security.BearerToken(r)
					if !security.TokenEqual(cfg.authToken, bearer) {
						writeError(w, http.StatusUnauthorized, apperr.New(apperr.CodeUnauthorized, "unauthorized"))
						return
					}
				}
			} else if cfg.authToken != "" {
				bearer := security.BearerToken(r)
				if !security.TokenEqual(cfg.authToken, bearer) {
					writeError(w, http.StatusUnauthorized, apperr.New(apperr.CodeUnauthorized, "unauthorized"))
					return
				}
			}

			if purposeParam := strings.TrimSpace(r.URL.Query().Get("purpose")); purposeParam == security.PurposePreview {
				purpose = security.PurposePreview
			}
		}

		currentMediaDir := mediaDir
		if cfg.mediaDirFunc != nil {
			if dyn := strings.TrimSpace(cfg.mediaDirFunc()); dyn != "" {
				currentMediaDir = dyn
			}
		}

		var targetPath string
		var targetRoot string

		if assetID != "" {
			if cfg.assetResolver != nil {
				p, rRoot, err := cfg.assetResolver.ResolveAsset(r.Context(), assetID)
				if err != nil {
					writeError(w, http.StatusNotFound, apperr.NotFound("requested media asset not found"))
					return
				}
				targetPath = p
				targetRoot = rRoot
			} else {
				targetPath = filepath.Join(currentMediaDir, filepath.FromSlash(assetID))
				targetRoot = currentMediaDir
			}
			if targetRoot == "" {
				targetRoot = currentMediaDir
			}
		} else {
			targetPath = rawPath
			targetRoot = currentMediaDir
		}

		if targetRoot == "" && !filepath.IsAbs(targetPath) {
			writeError(w, http.StatusNotFound, apperr.NotFound("media folder not found"))
			return
		}

		candidate := targetPath
		if !filepath.IsAbs(candidate) {
			candidate = filepath.Join(targetRoot, filepath.FromSlash(candidate))
		}
		candidate = filepath.Clean(candidate)

		isAuthorized := func(root, p string) bool {
			if root != "" && fsutil.IsSubpath(root, p, true) {
				return true
			}
			if auth, ok := cfg.assetResolver.(interface{ IsPathAuthorized(string) bool }); ok {
				return auth.IsPathAuthorized(p)
			}
			return false
		}

		// Lexical check BEFORE EvalSymlinks/os.Stat prevents 404/403 existence oracle outside allowed roots.
		if !isAuthorized(targetRoot, candidate) {
			writeError(w, http.StatusForbidden, apperr.New(apperr.CodeUnauthorized, "access denied outside media folder"))
			return
		}

		realRoot, _ := resolveExistingDir(targetRoot)
		realTarget, err := filepath.EvalSymlinks(candidate)
		if err != nil {
			if os.IsNotExist(err) {
				writeError(w, http.StatusNotFound, apperr.NotFound("requested media file not found"))
				return
			}
			writeError(w, http.StatusBadRequest, apperr.New(apperr.CodeBadRequest, "invalid media path"))
			return
		}

		// Re-verify AFTER EvalSymlinks to block symlink/junction escapes outside authorized roots.
		if !isAuthorized(realRoot, realTarget) {
			writeError(w, http.StatusForbidden, apperr.New(apperr.CodeUnauthorized, "access denied outside media folder"))
			return
		}

		if cfg.fileGuard != nil {
			if err := cfg.fileGuard(realTarget, false); err != nil {
				writeError(w, http.StatusForbidden, apperr.New(apperr.CodeUnauthorized, "access denied by file policy"))
				return
			}
		}

		info, err := os.Stat(realTarget)
		if err != nil {
			if os.IsNotExist(err) {
				writeError(w, http.StatusNotFound, apperr.NotFound("requested media file not found"))
				return
			}
			writeError(w, http.StatusInternalServerError, apperr.Wrap(apperr.CodeInternal, "failed to read media metadata", err))
			return
		}
		if !info.Mode().IsRegular() {
			writeError(w, http.StatusForbidden, apperr.New(apperr.CodeBadRequest, "requested path is not a file"))
			return
		}

		lowerBase := strings.ToLower(filepath.Base(realTarget))
		ext := strings.ToLower(filepath.Ext(lowerBase))
		contentType := downloadMimeByExt[ext]
		if ext == ".json" && allowedStudioJSONFilenames[lowerBase] {
			contentType = "application/json; charset=utf-8"
		}
		if contentType == "" || strings.HasPrefix(lowerBase, ".") {
			writeError(w, http.StatusForbidden, apperr.New(apperr.CodeUnauthorized, "unsupported or restricted media file type"))
			return
		}

		f, err := os.Open(realTarget)
		if err != nil {
			writeError(w, http.StatusInternalServerError, apperr.Wrap(apperr.CodeInternal, "failed to open media file", err))
			return
		}
		defer func() { _ = f.Close() }()

		dispositionType := "attachment"
		if purpose == security.PurposePreview && !forceAttachmentExts[ext] {
			dispositionType = "inline"
		}

		h := w.Header()
		h.Set("Content-Type", contentType)
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Content-Security-Policy", "default-src 'none'; sandbox")
		h.Set("Cache-Control", "no-store")
		h.Set("Accept-Ranges", "bytes")
		h.Set("Content-Disposition", mime.FormatMediaType(dispositionType, map[string]string{
			"filename": filepath.Base(realTarget),
		}))

		// Extend write deadline when streaming large media files so http.Server.WriteTimeout does not truncate them.
		_ = http.NewResponseController(w).SetWriteDeadline(time.Time{})
		if r.Method == http.MethodGet && ticketStr != "" && purpose == security.PurposeDownload {
			w = &downloadResponse{ResponseWriter: w, consume: func() error {
				_, err := cfg.ticketSigner.VerifyAndConsumeTicket(ticketStr, assetID, purpose)
				return err
			}}
		}
		http.ServeContent(w, r, filepath.Base(realTarget), info.ModTime(), f)
	})
}

// RunStagingCleanup deletes expired directories under stagingDir periodically until ctx is cancelled.
// Non-positive ttl or interval values fall back to config.Default(config.ModeDesktop).Server.
func RunStagingCleanup(ctx context.Context, dir string, ttl, interval time.Duration, log *slog.Logger) {
	RunStagingCleanupWithGuard(ctx, dir, ttl, interval, log, nil)
}

// RunStagingCleanupWithGuard deletes expired unguarded entries under stagingDir periodically until ctx is cancelled.
// Any entry for which shouldSkip returns true is preserved (e.g. dedicated mediagen subdir or actively leased paths).
func RunStagingCleanupWithGuard(ctx context.Context, dir string, ttl, interval time.Duration, log *slog.Logger, shouldSkip func(path string) bool) {
	if ttl <= 0 || interval <= 0 {
		def := config.Default(config.ModeDesktop).Server
		if ttl <= 0 {
			ttl = def.MediaStagingTTL
		}
		if interval <= 0 {
			interval = def.MediaStagingCleanupInterval
		}
	}
	stagingDir := dir
	if filepath.Base(filepath.Clean(dir)) != MediaStagingSubdir {
		stagingDir = filepath.Join(dir, MediaStagingSubdir)
	}
	clean := func() {
		if err := CleanupStagingDirWhereContext(ctx, stagingDir, ttl, time.Now(), shouldSkip); err != nil && !errors.Is(err, context.Canceled) && log != nil {
			log.WarnContext(ctx, "media: staging cleanup failed", "error", err)
		}
	}
	clean()

	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			clean()
		}
	}
}

// CleanupStagingDir removes staging entries whose newest file mtime is older than maxAge relative to now.
func CleanupStagingDir(stagingDir string, maxAge time.Duration, now time.Time) error {
	return CleanupStagingDirWhereContext(context.Background(), stagingDir, maxAge, now, nil)
}

// CleanupStagingDirWhere removes staging entries older than maxAge unless shouldSkip returns true for their path.
func CleanupStagingDirWhere(stagingDir string, maxAge time.Duration, now time.Time, shouldSkip func(path string) bool) error {
	return CleanupStagingDirWhereContext(context.Background(), stagingDir, maxAge, now, shouldSkip)
}

// CleanupStagingDirWhereContext removes staging entries older than maxAge while honouring ctx cancellation.
func CleanupStagingDirWhereContext(ctx context.Context, stagingDir string, maxAge time.Duration, now time.Time, shouldSkip func(path string) bool) error {
	if maxAge <= 0 || strings.TrimSpace(stagingDir) == "" {
		return nil
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	entries, err := os.ReadDir(stagingDir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}

	cutoff := now.Add(-maxAge)
	for _, entry := range entries {
		if err := ctx.Err(); err != nil {
			return err
		}
		p := filepath.Join(stagingDir, entry.Name())
		if shouldSkip != nil && shouldSkip(p) {
			continue
		}
		latest, err := latestModTime(ctx, p)
		if err != nil {
			if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
				return err
			}
			continue
		}
		if latest.Before(cutoff) {
			uploadsMu.Lock()
			busy := uploads[entry.Name()]
			uploadsMu.Unlock()
			if !busy && (shouldSkip == nil || !shouldSkip(p)) {
				_ = os.RemoveAll(p)
			}
		}
	}
	return nil
}

func latestModTime(ctx context.Context, root string) (time.Time, error) {
	info, err := os.Stat(root)
	if err != nil {
		return time.Time{}, err
	}
	latest := info.ModTime()
	if !info.IsDir() {
		return latest, nil
	}
	walkErr := filepath.WalkDir(root, func(_ string, d fs.DirEntry, wErr error) error {
		if cerr := ctx.Err(); cerr != nil {
			return cerr
		}
		if wErr != nil {
			return nil
		}
		fi, err := d.Info()
		if err != nil {
			return nil
		}
		if fi.ModTime().After(latest) {
			latest = fi.ModTime()
		}
		return nil
	})
	if errors.Is(walkErr, context.Canceled) || errors.Is(walkErr, context.DeadlineExceeded) {
		return time.Time{}, walkErr
	}
	return latest, nil
}

func allocateStagingPath(dir, safeName string) (string, string, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", "", err
	}
	realDir, err := resolveExistingDir(dir)
	if err != nil {
		return "", "", err
	}
	stagingRoot := realDir
	if filepath.Base(realDir) != MediaStagingSubdir {
		stagingRoot = filepath.Join(realDir, MediaStagingSubdir)
		if err := os.MkdirAll(stagingRoot, 0o700); err != nil {
			return "", "", err
		}
	}

	var rnd [16]byte
	if _, err := rand.Read(rnd[:]); err != nil {
		return "", "", err
	}
	id := hex.EncodeToString(rnd[:])
	destDir := filepath.Join(stagingRoot, id)
	if err := os.MkdirAll(destDir, 0o700); err != nil {
		return "", "", err
	}
	destPath := filepath.Clean(filepath.Join(destDir, safeName))
	if !fsutil.IsSubpath(stagingRoot, destPath, true) {
		_ = os.RemoveAll(destDir)
		return "", "", errors.New("staging path escapes staging directory")
	}
	return destDir, destPath, nil
}

func normalizedUploadExt(raw string) string {
	normalized := strings.ReplaceAll(strings.TrimSpace(raw), "\\", "/")
	if idx := strings.LastIndexByte(normalized, '/'); idx >= 0 {
		normalized = normalized[idx+1:]
	}
	return strings.ToLower(filepath.Ext(normalized))
}

func isDisallowedUploadBytes(b []byte) bool {
	if len(b) == 0 {
		return true
	}
	// Reject PE/DOS ("MZ"), ELF, Mach-O executables, shebang scripts, and ZIP archives.
	if len(b) >= 2 && b[0] == 'M' && b[1] == 'Z' {
		return true
	}
	if len(b) >= 4 && b[0] == 0x7F && b[1] == 'E' && b[2] == 'L' && b[3] == 'F' {
		return true
	}
	if len(b) >= 2 && b[0] == '#' && b[1] == '!' {
		return true
	}
	if len(b) >= 4 && (bytes.HasPrefix(b, []byte("PK\x03\x04")) || bytes.HasPrefix(b, []byte("PK\x05\x06")) || bytes.HasPrefix(b, []byte("PK\x07\x08"))) {
		return true
	}
	if len(b) >= 4 {
		if (b[0] == 0xFE && b[1] == 0xED && b[2] == 0xFA && (b[3] == 0xCE || b[3] == 0xCF)) ||
			((b[0] == 0xCE || b[0] == 0xCF) && b[1] == 0xFA && b[2] == 0xED && b[3] == 0xFE) ||
			(b[0] == 0xCA && b[1] == 0xFE && b[2] == 0xBA && b[3] == 0xBE) {
			return true
		}
	}
	// Reject HTML / XML / SVG / script payloads even with leading UTF-8 BOM or whitespace.
	trimmed := bytes.TrimPrefix(b, []byte{0xEF, 0xBB, 0xBF})
	trimmed = bytes.TrimLeft(trimmed, " \t\r\n")
	lowerPrefix := strings.ToLower(string(trimmed[:min(len(trimmed), 32)]))
	for _, prefix := range []string{"<!doctype", "<html", "<script", "<svg", "<?xml", "<head", "<body"} {
		if strings.HasPrefix(lowerPrefix, prefix) {
			return true
		}
	}
	return false
}

func sniffUploadMedia(b []byte, userExt string) (mimeType, canonicalExt string, ok bool) {
	if isDisallowedUploadBytes(b) {
		return "", "", false
	}

	// PNG
	if bytes.HasPrefix(b, []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1A, '\n'}) {
		return "image/png", ".png", true
	}
	// JPEG
	if len(b) >= 3 && b[0] == 0xFF && b[1] == 0xD8 && b[2] == 0xFF {
		if userExt == ".jpeg" {
			return "image/jpeg", ".jpeg", true
		}
		return "image/jpeg", ".jpg", true
	}
	// RIFF containers: WebP, WAV, AVI
	if len(b) >= 12 && string(b[0:4]) == "RIFF" {
		switch string(b[8:12]) {
		case "WEBP":
			return "image/webp", ".webp", true
		case "WAVE":
			return "audio/wav", ".wav", true
		case "AVI ":
			return "video/x-msvideo", ".avi", true
		}
	}
	// ISO BMFF (MP4 / MOV / M4V / M4A)
	if len(b) >= 12 && string(b[4:8]) == "ftyp" {
		boxSize := uint32(b[0])<<24 | uint32(b[1])<<16 | uint32(b[2])<<8 | uint32(b[3])
		if boxSize == 0 || (boxSize >= 12 && boxSize <= 65536) {
			outExt := ".mp4"
			switch string(b[8:12]) {
			case "qt  ":
				outExt = ".mov"
			case "M4A ":
				outExt = ".m4a"
			case "M4V ":
				outExt = ".m4v"
			}
			switch userExt {
			case ".mp4", ".mov", ".m4v", ".m4a":
				outExt = userExt
			}
			return downloadMimeByExt[outExt], outExt, true
		}
	}
	// EBML (WebM / MKV)
	if len(b) >= 4 && b[0] == 0x1A && b[1] == 0x45 && b[2] == 0xDF && b[3] == 0xA3 {
		if bytes.Contains(bytes.ToLower(b), []byte("webm")) || userExt == ".webm" {
			return "video/webm", ".webm", true
		}
		return "video/x-matroska", ".mkv", true
	}
	// MXF (SMPTE KLV Partition Pack UL prefix)
	if len(b) >= 4 && b[0] == 0x06 && b[1] == 0x0E && b[2] == 0x2B && b[3] == 0x34 && userExt == ".mxf" {
		return "application/mxf", ".mxf", true
	}
	// OGG / Opus
	if len(b) >= 4 && string(b[0:4]) == "OggS" {
		if bytes.Contains(b, []byte("OpusHead")) || userExt == ".opus" {
			return "audio/opus", ".opus", true
		}
		return "audio/ogg", ".ogg", true
	}
	// FLAC
	if len(b) >= 4 && string(b[0:4]) == "fLaC" {
		return "audio/flac", ".flac", true
	}
	// MP3 (ID3 tag or MPEG Layer III frame sync) vs ADTS AAC
	if len(b) >= 3 && string(b[0:3]) == "ID3" {
		return "audio/mpeg", ".mp3", true
	}
	if len(b) >= 4 && b[0] == 0xFF && (b[1]&0xE0) == 0xE0 {
		// ADTS AAC has 12-bit sync 0xFFF and layer bits 00: (b[1]&0xF6) == 0xF0; sampling index < 13.
		if (b[1]&0xF6) == 0xF0 && ((b[2]>>2)&0x0F) < 13 {
			return "audio/aac", ".aac", true
		}
		// MPEG Layer III (MP3): layer == 01 ((b[1]&0xE6)==0xE2), version != reserved (0x08), valid bitrate/rate.
		if (b[1]&0xE6) == 0xE2 && (b[1]&0x18) != 0x08 && (b[2]&0xF0) != 0xF0 && (b[2]&0x0C) != 0x0C {
			return "audio/mpeg", ".mp3", true
		}
	}

	return "", "", false
}

func sanitizeMediaFilename(raw, mimeType, fallbackExt string) string {
	normalized := strings.ReplaceAll(strings.TrimSpace(raw), "\\", "/")
	if idx := strings.LastIndexByte(normalized, '/'); idx >= 0 {
		normalized = normalized[idx+1:]
	}
	ext := strings.ToLower(filepath.Ext(normalized))
	stem := strings.TrimSuffix(normalized, filepath.Ext(normalized))

	var b strings.Builder
	count := 0
	for _, r := range stem {
		if count >= maxFilenameRunes {
			break
		}
		if unicode.IsControl(r) || strings.ContainsRune(`<>:"/\|?*`, r) {
			b.WriteByte('_')
			count++
			continue
		}
		b.WriteRune(r)
		count++
	}
	cleanStem := strings.Trim(b.String(), ". ")
	if cleanStem == "" || cleanStem == "." || cleanStem == ".." {
		if strings.HasPrefix(mimeType, "image/") {
			cleanStem = "image"
		} else {
			cleanStem = "media"
		}
	}

	// Force the sniffed canonical extension so mismatched or missing extensions cannot bypass checks downstream.
	outExt := fallbackExt
	if mimeType == "image/jpeg" && ext == ".jpeg" {
		outExt = ".jpeg"
	}
	return cleanStem + outExt
}

func resolveExistingDir(dir string) (string, error) {
	abs, err := filepath.Abs(dir)
	if err != nil {
		return "", err
	}
	return filepath.EvalSymlinks(filepath.Clean(abs))
}

// ServeContent decides conditional and Range status before streaming the file.
// Consume atomically only when it commits a successful download.
type downloadResponse struct {
	http.ResponseWriter
	consume func() error
	denied  bool
}

func (w *downloadResponse) WriteHeader(status int) {
	if status == http.StatusOK || status == http.StatusPartialContent {
		if err := w.consume(); err != nil {
			w.denied = true
			for _, key := range []string{"Content-Length", "Content-Range", "Content-Disposition", "Content-Type"} {
				w.Header().Del(key)
			}
			if errors.Is(err, security.ErrNonceCapacity) {
				http.Error(w.ResponseWriter, "download capacity reached", http.StatusServiceUnavailable)
			} else {
				http.Error(w.ResponseWriter, "invalid download ticket", http.StatusForbidden)
			}
			return
		}
	}
	w.ResponseWriter.WriteHeader(status)
}
func (w *downloadResponse) Write(p []byte) (int, error) {
	if w.denied {
		return 0, security.ErrInvalidTicket
	}
	return w.ResponseWriter.Write(p)
}

var uploadsMu sync.Mutex
var uploads = make(map[string]bool)

type uploadBody struct {
	io.ReadCloser
	ctl *http.ResponseController
	ctx context.Context
}

func (b *uploadBody) Read(p []byte) (int, error) {
	if err := b.ctx.Err(); err != nil {
		return 0, err
	}
	deadline := time.Now().Add(time.Minute)
	_ = b.ctl.SetReadDeadline(deadline)
	_ = b.ctl.SetWriteDeadline(deadline)
	return b.ReadCloser.Read(p)
}
