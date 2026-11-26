package editor

import (
	"cmp"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"app/internal/apperr"
	"app/internal/config"
	"app/internal/contracts"
	domainbinaries "app/internal/domain/binaries"
	domaineditor "app/internal/domain/editor"
	"app/internal/engine"
	"app/internal/fsutil"
	"app/internal/lookup"
	"app/internal/progress"
	"app/internal/runner"
	"app/internal/security"
	"app/internal/service/media"
	editortools "app/internal/tools/editor"
	"app/internal/tools/mediautil"
)

const projectFileName = "project.json"

// StudioEpisodeSource resolves a Studio episode's shots/assets/paths for 1-click import into /editor.
type StudioEpisodeSource interface {
	GetEpisode(ctx context.Context, episodeID string) (contracts.StudioEpisodeDetailResult, error)
}

// WorkflowRunner runs built-in workflow nodes such as tool.editor_export.
type WorkflowRunner interface {
	RunNode(ctx context.Context, nodeType string, input json.RawMessage) (any, error)
}

// MediaLibrary reads, registers, and signs media library assets.
type MediaLibrary interface {
	RegisterAsset(ctx context.Context, params media.RegisterAssetParams) (*contracts.MediaAssetItem, error)
	GetAsset(ctx context.Context, id string) (*contracts.MediaAssetItem, error)
}

// BinaryResolver resolves managed external tools (ffmpeg, ffprobe).
type BinaryResolver interface {
	Resolve(ctx context.Context, id domainbinaries.BinaryID) (resolvedPath string, source domainbinaries.Source, customPath string, err error)
}

// EventEmitter publishes real-time updates to connected UI clients.
type EventEmitter interface {
	EmitProjectUpdated(notice ProjectUpdatedNotice)
	EmitMediaCacheReady(notice MediaCacheReadyNotice)
}

// Options configures the standalone Video Editor service.
type Options struct {
	Repo         domaineditor.Repository
	WorkspaceDir string
	EditorDir    string
	ToolsDir     string
	StudioConfig config.StudioConfig
	EditorConfig config.EditorConfig
	Studio       StudioEpisodeSource
	Workflow     WorkflowRunner
	Media        MediaLibrary
	MediaGen     editortools.MediaGenerator
	Binaries     BinaryResolver
	Signer       *security.TicketSigner
	Emitter      EventEmitter
	FileGuard    engine.FileGuard
	Logger       *slog.Logger
}

// ProjectSnapshot combines the SQLite record, authoritative document, undo availability, and cache URLs.
type ProjectSnapshot struct {
	Record    domaineditor.ProjectRecord   `json:"record"`
	Document  domaineditor.ProjectDocument `json:"document"`
	CanUndo   bool                         `json:"can_undo"`
	CanRedo   bool                         `json:"can_redo"`
	UndoLabel string                       `json:"undo_label,omitempty"`
	RedoLabel string                       `json:"redo_label,omitempty"`
	CacheURLs map[string]SignedCacheURLs   `json:"cache_urls,omitempty"`
}

// ProjectUpdatedNotice describes an atomic state change broadcast via WebSocket.
type ProjectUpdatedNotice struct {
	ProjectID       string                       `json:"project_id"`
	Revision        int                          `json:"revision"`
	Origin          domaineditor.EditOrigin      `json:"origin"`
	Label           string                       `json:"label"`
	AffectedClipIDs []string                     `json:"affected_clip_ids"`
	CanUndo         bool                         `json:"can_undo"`
	CanRedo         bool                         `json:"can_redo"`
	UndoLabel       string                       `json:"undo_label,omitempty"`
	RedoLabel       string                       `json:"redo_label,omitempty"`
	Document        domaineditor.ProjectDocument `json:"document"`
	Record          domaineditor.ProjectRecord   `json:"record"`
	CacheURLs       map[string]SignedCacheURLs   `json:"cache_urls,omitempty"`
}

// CreateProjectParams creates an empty standalone editor project.
type CreateProjectParams struct {
	Title           string
	Slug            string
	Width           int
	Height          int
	FPS             float64
	StudioProjectID string
	StudioEpisodeID string
}

// ApplyOpsParams atomically applies operations against a project with CAS revision verification.
type ApplyOpsParams struct {
	ProjectID        string
	ExpectedRevision int
	Origin           domaineditor.EditOrigin
	Label            string
	Ops              []domaineditor.EditOp
}

// ImportMediaParams imports files, folders (1-level scan), or Media Library asset IDs into a project's MediaBin.
type ImportMediaParams struct {
	ProjectID string
	Paths     []string
	AssetIDs  []string
	Folder    string
}

// ExtractFrameParams extracts one frame or a 3x3 contact sheet from a project's timeline or clip.
type ExtractFrameParams struct {
	ProjectID    string
	TimeMs       int64
	ClipID       string
	ContactSheet bool
}

// ExtractFrameResult returns raw JPEG bytes and metadata for agent vision or UI preview inspection.
type ExtractFrameResult struct {
	JPEGBytes []byte `json:"-"`
	FilePath  string `json:"file_path"`
	Width     int    `json:"width"`
	Height    int    `json:"height"`
	TimeMs    int64  `json:"time_ms"`
}

// ExportProjectParams triggers FFmpeg rendering of the project via tool.editor_export.
type ExportProjectParams struct {
	ProjectID      string
	OutputDir      string
	OutputName     string
	Format         string
	Upscale        string
	Encoder        string
	Quality        string
	Resolution     string
	FPS            float64
	InPointMs      *int64
	OutPointMs     *int64
	UseInOutRange  *bool
	Overwrite      bool
	LoudnessTarget domaineditor.LoudnessTarget
	AspectRatio    string
	ReframeX       *float64
	ReframeY       *float64
}

type undoEntry struct {
	Label  string
	Before domaineditor.ProjectDocument
	After  domaineditor.ProjectDocument
}

type projectHistory struct {
	Undo []undoEntry
	Redo []undoEntry
}

// Service manages standalone /editor projects, bounded server-side undo history, cache pipeline, and exports.
type Service struct {
	repo      domaineditor.Repository
	studio    StudioEpisodeSource
	workflow  WorkflowRunner
	media     MediaLibrary
	mediaGen  editortools.MediaGenerator
	binaries  BinaryResolver
	signer    *security.TicketSigner
	emitter   EventEmitter
	studioCfg config.StudioConfig
	editorCfg config.EditorConfig
	log       *slog.Logger

	dirMu        sync.RWMutex
	workspaceDir string
	editorDir    string
	toolsDir     string

	guardMu   sync.RWMutex
	fileGuard engine.FileGuard

	locksMu      sync.Mutex
	projectLocks map[string]chan struct{}

	histMu  sync.Mutex
	history map[string]*projectHistory

	cachePool *mediaCachePool
}

// New creates and starts a standalone Video Editor service.
func New(o Options) (*Service, error) {
	if o.Repo == nil {
		return nil, apperr.Unavailable("editor repository is required")
	}
	var toolsDir string
	if strings.TrimSpace(o.ToolsDir) != "" {
		toolsDir = filepath.Clean(strings.TrimSpace(o.ToolsDir))
	}
	var workspaceDir string
	if strings.TrimSpace(o.WorkspaceDir) != "" {
		workspaceDir = filepath.Clean(strings.TrimSpace(o.WorkspaceDir))
	}
	var editorDir string
	if strings.TrimSpace(o.EditorDir) != "" {
		editorDir = filepath.Clean(strings.TrimSpace(o.EditorDir))
	}
	s := &Service{
		repo:         o.Repo,
		studio:       o.Studio,
		workflow:     o.Workflow,
		media:        o.Media,
		mediaGen:     o.MediaGen,
		binaries:     o.Binaries,
		signer:       o.Signer,
		emitter:      o.Emitter,
		studioCfg:    config.ResolveStudioConfig(o.StudioConfig),
		editorCfg:    config.ResolveEditorConfig(o.EditorConfig),
		log:          o.Logger,
		workspaceDir: workspaceDir,
		editorDir:    editorDir,
		toolsDir:     toolsDir,
		fileGuard:    o.FileGuard,
		projectLocks: map[string]chan struct{}{},
		history:      map[string]*projectHistory{},
	}
	s.cachePool = newMediaCachePool(s)
	return s, nil
}

// Close shuts down background media cache workers cleanly.
func (s *Service) Close() {
	if s.cachePool != nil {
		s.cachePool.Close()
	}
}

// SetWorkspaceDir updates the active workspace root directory used to anchor relative paths.
func (s *Service) SetWorkspaceDir(dir string) {
	trimmed := strings.TrimSpace(dir)
	var clean string
	if trimmed != "" {
		clean = filepath.Clean(trimmed)
	}
	s.dirMu.Lock()
	s.workspaceDir = clean
	s.dirMu.Unlock()
}

func (s *Service) getWorkspaceDir() string {
	s.dirMu.RLock()
	d := s.workspaceDir
	s.dirMu.RUnlock()
	return d
}

// SetEditorDir updates the active workspace editor directory at runtime (workspace hot-reload).
func (s *Service) SetEditorDir(dir string) {
	trimmed := strings.TrimSpace(dir)
	var clean string
	if trimmed != "" {
		clean = filepath.Clean(trimmed)
	}
	s.dirMu.Lock()
	s.editorDir = clean
	s.dirMu.Unlock()
}

func (s *Service) getEditorDir() string {
	s.dirMu.RLock()
	d := s.editorDir
	s.dirMu.RUnlock()
	return d
}

// SetFileGuard configures the FileGuard applied to background workers and unguarded service calls.
func (s *Service) SetFileGuard(fn engine.FileGuard) {
	s.guardMu.Lock()
	s.fileGuard = fn
	s.guardMu.Unlock()
}

func (s *Service) getFileGuard() engine.FileGuard {
	if s == nil {
		return nil
	}
	s.guardMu.RLock()
	fn := s.fileGuard
	s.guardMu.RUnlock()
	return fn
}

func (s *Service) withFileGuard(ctx context.Context) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	if engine.HasFileGuard(ctx) {
		return ctx
	}
	if fg := s.getFileGuard(); fg != nil {
		return engine.WithFileGuard(ctx, fg)
	}
	return ctx
}

func (s *Service) hasFileGuard(ctx context.Context) bool {
	return engine.HasFileGuard(ctx) || s.getFileGuard() != nil
}

func (s *Service) checkFile(ctx context.Context, path string, write bool) error {
	return engine.CheckFile(s.withFileGuard(ctx), path, write)
}

func (s *Service) anchorPath(ctx context.Context, raw string) (string, error) {
	return s.anchorPathWithBase(ctx, raw, s.getWorkspaceDir())
}

func (s *Service) anchorPathWithBase(ctx context.Context, raw, baseDir string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", apperr.Validation("file path is required")
	}
	if strings.ContainsRune(trimmed, 0) {
		return "", apperr.Validation("file path contains invalid characters")
	}
	clean := filepath.Clean(filepath.FromSlash(trimmed))
	if clean == "" {
		return "", apperr.Validation("file path is required")
	}
	if filepath.IsAbs(clean) {
		return clean, nil
	}
	if filepath.VolumeName(clean) != "" {
		return "", apperr.Validation("relative drive paths are not allowed")
	}
	base := strings.TrimSpace(baseDir)
	if base == "" || base == "." || !filepath.IsAbs(base) {
		if s.hasFileGuard(ctx) {
			return "", apperr.Validation("relative path requires a configured workspace directory").
				WithMsg("errors.editor.workspace_unconfigured", nil)
		}
		abs, err := filepath.Abs(clean)
		if err != nil {
			return "", apperr.Validation("invalid relative file path")
		}
		return filepath.Clean(abs), nil
	}
	return filepath.Clean(filepath.Join(base, clean)), nil
}

func (s *Service) lockProject(ctx context.Context, id string) (func(), error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return nil, apperr.From(err)
	}
	s.locksMu.Lock()
	ch, ok := s.projectLocks[id]
	if !ok {
		ch = make(chan struct{}, 1)
		s.projectLocks[id] = ch
	}
	s.locksMu.Unlock()

	select {
	case ch <- struct{}{}:
		return func() { <-ch }, nil
	case <-ctx.Done():
		return nil, apperr.From(ctx.Err())
	}
}

func (s *Service) maxDim() int {
	if s.studioCfg.MaxVideoDimension >= domaineditor.MinDim {
		return s.studioCfg.MaxVideoDimension
	}
	return domaineditor.DefaultMaxDim
}

// ListProjects returns all standalone editor projects ordered by most recently updated.
func (s *Service) ListProjects(ctx context.Context) ([]domaineditor.ProjectRecord, error) {
	return s.repo.ListProjects(ctx)
}

// CreateProject creates a new standalone editor project folder, writes project.json, and stores SQLite index.
func (s *Service) CreateProject(ctx context.Context, p CreateProjectParams) (ProjectSnapshot, error) {
	ctx = s.withFileGuard(ctx)
	title := strings.TrimSpace(p.Title)
	if title == "" {
		return ProjectSnapshot{}, apperr.Validation("project title is required").
			WithMsg("errors.editor.title_required", nil)
	}
	editorRoot := s.getEditorDir()
	if editorRoot == "" || editorRoot == "." {
		return ProjectSnapshot{}, apperr.Unavailable("editor workspace directory is not configured").
			WithMsg("errors.editor.workspace_unconfigured", nil)
	}

	baseSlug := strings.TrimSpace(p.Slug)
	if baseSlug == "" {
		baseSlug = domaineditor.Slugify(title)
	} else {
		baseSlug = domaineditor.Slugify(baseSlug)
	}
	slug, err := s.allocateUniqueSlug(ctx, baseSlug)
	if err != nil {
		return ProjectSnapshot{}, err
	}

	projRoot := filepath.Join(editorRoot, slug)
	if err := s.checkFile(ctx, projRoot, true); err != nil {
		return ProjectSnapshot{}, err
	}

	if err := ensureProjectDirs(projRoot); err != nil {
		return ProjectSnapshot{}, apperr.Wrap(apperr.CodeInternal, "create editor project directories", err)
	}

	now := time.Now().UnixMilli()
	doc := domaineditor.NewEmptyDocument(p.Width, p.Height, p.FPS)
	doc.UpdatedAt = now
	if err := domaineditor.ValidateAndNormalize(&doc, s.maxDim()); err != nil {
		return ProjectSnapshot{}, err
	}

	id := newEditorID("ed")
	rec := domaineditor.ProjectRecord{
		ID:              id,
		Slug:            slug,
		Title:           title,
		RootDir:         projRoot,
		StudioProjectID: strings.TrimSpace(p.StudioProjectID),
		StudioEpisodeID: strings.TrimSpace(p.StudioEpisodeID),
		Width:           doc.Width,
		Height:          doc.Height,
		FPS:             doc.FPS,
		DurationMs:      0,
		CreatedAt:       now,
		UpdatedAt:       now,
	}

	if err := writeProjectJSON(projRoot, doc); err != nil {
		return ProjectSnapshot{}, err
	}
	savedRec, err := s.repo.UpsertProject(ctx, rec)
	if err != nil {
		return ProjectSnapshot{}, err
	}
	return s.snapshotFor(savedRec, doc), nil
}

// GetProject loads the project record and authoritative project.json document.
func (s *Service) GetProject(ctx context.Context, idOrSlug string) (ProjectSnapshot, error) {
	ctx = s.withFileGuard(ctx)
	rec, err := s.repo.GetProject(ctx, strings.TrimSpace(idOrSlug))
	if err != nil {
		return ProjectSnapshot{}, err
	}
	unlock, err := s.lockProject(ctx, rec.ID)
	if err != nil {
		return ProjectSnapshot{}, err
	}
	defer unlock()

	doc, err := s.readProjectJSON(ctx, rec.RootDir, rec)
	if err != nil {
		return ProjectSnapshot{}, err
	}
	return s.snapshotFor(rec, doc), nil
}

// RenameProject updates a project's title without destroying its slug or paths.
func (s *Service) RenameProject(ctx context.Context, idOrSlug, newTitle string) (domaineditor.ProjectRecord, error) {
	ctx = s.withFileGuard(ctx)
	cleanTitle := strings.TrimSpace(newTitle)
	if cleanTitle == "" {
		return domaineditor.ProjectRecord{}, apperr.Validation("project title is required").
			WithMsg("errors.editor.title_required", nil)
	}
	rec, err := s.repo.GetProject(ctx, strings.TrimSpace(idOrSlug))
	if err != nil {
		return domaineditor.ProjectRecord{}, err
	}
	unlock, err := s.lockProject(ctx, rec.ID)
	if err != nil {
		return domaineditor.ProjectRecord{}, err
	}
	defer unlock()

	rec, err = s.repo.GetProject(ctx, rec.ID)
	if err != nil {
		return domaineditor.ProjectRecord{}, err
	}
	rec.Title = cleanTitle
	rec.UpdatedAt = time.Now().UnixMilli()
	return s.repo.UpsertProject(ctx, rec)
}

// DeleteProject safely deletes the project directory under EditorDir and removes the SQLite record.
func (s *Service) DeleteProject(ctx context.Context, idOrSlug string) error {
	ctx = s.withFileGuard(ctx)
	rec, err := s.repo.GetProject(ctx, strings.TrimSpace(idOrSlug))
	if err != nil {
		return err
	}
	unlock, err := s.lockProject(ctx, rec.ID)
	if err != nil {
		return err
	}
	defer unlock()

	editorRoot := s.getEditorDir()
	cleanRoot := filepath.Clean(rec.RootDir)
	if editorRoot == "" || !fsutil.IsSubpath(editorRoot, cleanRoot, false) {
		return apperr.New(apperr.CodeUnauthorized, "cannot delete project outside workspace editor directory")
	}
	if err := s.checkFile(ctx, cleanRoot, true); err != nil {
		return err
	}
	if err := os.RemoveAll(cleanRoot); err != nil {
		return apperr.Wrap(apperr.CodeInternal, "delete project files", err)
	}
	s.clearHistory(rec.ID)
	return s.repo.DeleteProject(ctx, rec.ID)
}

// OpenFromStudioEpisode finds an existing editor project linked to episodeID, or creates one
// from legacy timeline.json (if found) or from the episode's storyboard shots, narration/dialogue audio, and assets.
func (s *Service) OpenFromStudioEpisode(ctx context.Context, episodeID string) (ProjectSnapshot, error) {
	ctx = s.withFileGuard(ctx)
	epID := strings.TrimSpace(episodeID)
	if epID == "" {
		return ProjectSnapshot{}, apperr.Validation("episode_id is required")
	}
	if existing, found, err := s.repo.GetProjectByStudioEpisode(ctx, epID); err == nil && found {
		snap, gErr := s.GetProject(ctx, existing.ID)
		if gErr == nil {
			s.enqueueMediaBinCache(snap.Record, snap.Document.MediaBin)
			return snap, nil
		}
		if apperr.IsCode(gErr, apperr.CodeUnauthorized) || ctx.Err() != nil {
			return ProjectSnapshot{}, gErr
		}
	}

	if s.studio == nil {
		return ProjectSnapshot{}, apperr.Unavailable("studio service is unavailable").
			WithMsg("errors.studio.service_unavailable", nil)
	}
	detail, err := s.studio.GetEpisode(ctx, epID)
	if err != nil {
		return ProjectSnapshot{}, err
	}

	w, h := dimensionsFromAspectRatio(detail.Project.AspectRatio)
	fps := float64(s.studioCfg.DefaultFPS)
	if fps < domaineditor.MinFPS || fps > domaineditor.MaxFPS {
		fps = domaineditor.DefaultFPS
	}

	var doc domaineditor.ProjectDocument
	var epRoot, legacyPath string
	if rawRoot := strings.TrimSpace(detail.Project.RootDir); rawRoot != "" {
		anchoredRoot, aErr := s.anchorPath(ctx, rawRoot)
		if aErr != nil {
			return ProjectSnapshot{}, aErr
		}
		epRoot = filepath.Join(anchoredRoot, "episodes", detail.Episode.Code)
		legacyPath = filepath.Join(epRoot, "timeline.json")
	}

	importedLegacy := false
	if legacyPath != "" {
		if err := s.checkFile(ctx, legacyPath, false); err != nil {
			return ProjectSnapshot{}, err
		}
		if rawLegacy, rErr := os.ReadFile(legacyPath); rErr == nil && len(rawLegacy) > 0 {
			if converted, cErr := ImportLegacyTimelineJSON(rawLegacy, fps); cErr == nil {
				doc = converted
				importedLegacy = true
				s.sanitizeDocumentPaths(ctx, "", &doc, epRoot)
			}
		}
	}
	if !importedLegacy {
		doc, err = s.buildDocFromStudioDetail(ctx, detail, w, h, fps)
		if err != nil {
			return ProjectSnapshot{}, err
		}
	}

	title := strings.TrimSpace(detail.Episode.Title)
	if title == "" {
		title = detail.Project.Title + " " + detail.Episode.Code
	} else if detail.Project.Title != "" && !strings.EqualFold(title, detail.Project.Title) {
		title = fmt.Sprintf("%s — %s", detail.Project.Title, title)
	}

	editorRoot := s.getEditorDir()
	if editorRoot == "" || editorRoot == "." {
		return ProjectSnapshot{}, apperr.Unavailable("editor workspace directory is not configured").
			WithMsg("errors.editor.workspace_unconfigured", nil)
	}
	slug, err := s.allocateUniqueSlug(ctx, domaineditor.Slugify(title))
	if err != nil {
		return ProjectSnapshot{}, err
	}
	projRoot := filepath.Join(editorRoot, slug)
	if err := s.checkFile(ctx, projRoot, true); err != nil {
		return ProjectSnapshot{}, err
	}
	if err := ensureProjectDirs(projRoot); err != nil {
		return ProjectSnapshot{}, apperr.Wrap(apperr.CodeInternal, "create project directory", err)
	}

	now := time.Now().UnixMilli()
	doc.UpdatedAt = now
	if err := domaineditor.ValidateAndNormalize(&doc, s.maxDim()); err != nil {
		return ProjectSnapshot{}, err
	}

	rec := domaineditor.ProjectRecord{
		ID:              newEditorID("ed"),
		Slug:            slug,
		Title:           title,
		RootDir:         projRoot,
		StudioProjectID: detail.Project.ID,
		StudioEpisodeID: detail.Episode.ID,
		Width:           doc.Width,
		Height:          doc.Height,
		FPS:             doc.FPS,
		DurationMs:      domaineditor.TotalDurationMs(doc),
		CreatedAt:       now,
		UpdatedAt:       now,
	}

	if err := writeProjectJSON(projRoot, doc); err != nil {
		return ProjectSnapshot{}, err
	}
	savedRec, err := s.repo.UpsertProject(ctx, rec)
	if err != nil {
		return ProjectSnapshot{}, err
	}
	s.enqueueMediaBinCache(savedRec, doc.MediaBin)
	return s.snapshotFor(savedRec, doc), nil
}

func (s *Service) buildDocFromStudioDetail(ctx context.Context, detail contracts.StudioEpisodeDetailResult, w, h int, fps float64) (domaineditor.ProjectDocument, error) {
	defer progress.KeepAlive(ctx)()

	doc := domaineditor.NewEmptyDocument(w, h, fps)
	ffprobeExe := s.resolveBinaryOptional(ctx, "ffprobe")

	shots := slices.Clone(detail.Shots)
	slices.SortStableFunc(shots, func(a, b contracts.StudioShot) int {
		return cmp.Compare(a.Seq, b.Seq)
	})

	progress.Report(ctx, progress.Update{
		Percent: 10,
		Message: "Inspecting episode media…",
		Key:     "editor.progress.opening_episode",
	})

	mediaIdxByPath := map[string]domaineditor.MediaItem{}
	registerBinItem := func(path, assetID, name string, kind domaineditor.ClipKind, fallbackDurMs int64) (domaineditor.MediaItem, bool, error) {
		if err := ctx.Err(); err != nil {
			return domaineditor.MediaItem{}, false, apperr.From(err)
		}
		trimmed := strings.TrimSpace(path)
		if trimmed == "" {
			return domaineditor.MediaItem{}, false, nil
		}
		clean, aErr := s.anchorPath(ctx, trimmed)
		if aErr != nil {
			if s.log != nil {
				s.log.WarnContext(ctx, "editor: stripped unanchored studio media path", "error", aErr)
			}
			return domaineditor.MediaItem{}, false, nil
		}
		if s.hasFileGuard(ctx) {
			if cErr := s.checkFile(ctx, clean, false); cErr != nil {
				if s.log != nil {
					s.log.WarnContext(ctx, "editor: stripped unauthorized studio media path", "error", cErr)
				}
				return domaineditor.MediaItem{}, false, nil
			}
		}
		if ex, ok := mediaIdxByPath[clean]; ok {
			return ex, true, nil
		}
		item := domaineditor.MediaItem{
			ID:         fmt.Sprintf("m-st-%d", len(doc.MediaBin)+1),
			AssetID:    assetID,
			MediaPath:  clean,
			Name:       name,
			Kind:       kind,
			DurationMs: fallbackDurMs,
			Width:      w,
			Height:     h,
			FPS:        fps,
			HasAudio:   kind == domaineditor.ClipAudio || kind == domaineditor.ClipVideo,
		}
		if ffprobeExe != "" {
			probeCtx, cancel := context.WithTimeout(ctx, s.editorCfg.FFprobeTimeout)
			meta, pErr := mediautil.ProbeFile(probeCtx, ffprobeExe, clean)
			cancel()
			if pErr == nil {
				if meta.DurationSec > 0 {
					item.DurationMs = int64(meta.DurationSec * 1000.0)
				}
				if meta.Width > 0 {
					item.Width = meta.Width
					item.Height = meta.Height
				}
				if meta.FPS > 0 {
					item.FPS = meta.FPS
				}
				item.HasAudio = meta.HasAudio
				item.VideoCodec = meta.VideoCodec
				item.AudioCodec = meta.AudioCodec
			} else if ctx.Err() != nil {
				return domaineditor.MediaItem{}, false, apperr.From(ctx.Err())
			}
		}
		doc.MediaBin = append(doc.MediaBin, item)
		mediaIdxByPath[clean] = item
		return item, true, nil
	}

	var vClips []domaineditor.Clip
	var aClips []domaineditor.Clip
	var txtClips []domaineditor.Clip
	var cursorMs int64

	totalShots := len(shots)
	for si, sh := range shots {
		if err := ctx.Err(); err != nil {
			return domaineditor.ProjectDocument{}, apperr.From(err)
		}
		if totalShots > 0 {
			pct := 10 + float64(si)*75.0/float64(totalShots)
			progress.Report(ctx, progress.Update{
				Percent: pct,
				Message: fmt.Sprintf("Preparing shot %d/%d…", si+1, totalShots),
				Key:     "editor.progress.opening_episode",
			})
		}

		shotDurMs := int64(sh.DurationSec) * 1000
		if shotDurMs <= 0 {
			shotDurMs = domaineditor.DefaultShotDurationMs
		}
		label := strings.TrimSpace(sh.Title)
		if label == "" {
			label = fmt.Sprintf("Shot %02d", sh.Seq)
		}

		// Visual: prefer VideoPath -> fallback KeyframePath as image.
		var visItem domaineditor.MediaItem
		var hasVis bool
		var visKind domaineditor.ClipKind
		if strings.TrimSpace(sh.VideoPath) != "" {
			visKind = domaineditor.ClipVideo
			var rErr error
			visItem, hasVis, rErr = registerBinItem(sh.VideoPath, sh.VideoAssetID, label, domaineditor.ClipVideo, shotDurMs)
			if rErr != nil {
				return domaineditor.ProjectDocument{}, rErr
			}
			if strings.TrimSpace(sh.KeyframePath) != "" {
				if _, _, rErr = registerBinItem(sh.KeyframePath, sh.KeyframeAssetID, label+" (Keyframe)", domaineditor.ClipImage, shotDurMs); rErr != nil {
					return domaineditor.ProjectDocument{}, rErr
				}
			}
		} else if strings.TrimSpace(sh.KeyframePath) != "" {
			visKind = domaineditor.ClipImage
			var rErr error
			visItem, hasVis, rErr = registerBinItem(sh.KeyframePath, sh.KeyframeAssetID, label, domaineditor.ClipImage, shotDurMs)
			if rErr != nil {
				return domaineditor.ProjectDocument{}, rErr
			}
		}

		// Audio: narration/TTS audio or embedded audio from the video shot.
		var audItem domaineditor.MediaItem
		var hasAud bool
		var embeddedAudio bool
		if strings.TrimSpace(sh.AudioPath) != "" {
			var rErr error
			audItem, hasAud, rErr = registerBinItem(sh.AudioPath, sh.AudioAssetID, label+" Audio", domaineditor.ClipAudio, shotDurMs)
			if rErr != nil {
				return domaineditor.ProjectDocument{}, rErr
			}
		} else if hasVis && visKind == domaineditor.ClipVideo && visItem.HasAudio {
			audItem = visItem
			hasAud = true
			embeddedAudio = true
		}

		clipDur := shotDurMs
		if hasVis && visKind == domaineditor.ClipVideo && visItem.DurationMs > 0 {
			clipDur = visItem.DurationMs
		}
		if hasAud && audItem.DurationMs > clipDur {
			clipDur = audItem.DurationMs
		}

		if hasVis {
			linkID := ""
			if hasAud {
				linkID = "lnk-" + sh.ID
			}
			vClips = append(vClips, domaineditor.Clip{
				ID:            "v-" + sh.ID,
				TrackID:       "v1",
				Kind:          visKind,
				MediaID:       visItem.ID,
				AssetID:       visItem.AssetID,
				MediaPath:     visItem.MediaPath,
				PosterAssetID: sh.KeyframeAssetID,
				ShotID:        sh.ID,
				Name:          label,
				StartMs:       cursorMs,
				DurationMs:    clipDur,
				SourceDurMs:   visItem.DurationMs,
				LinkID:        linkID,
				Muted:         embeddedAudio,
			})
		}

		if hasAud {
			linkID := ""
			if hasVis {
				linkID = "lnk-" + sh.ID
			}
			aDur := clipDur
			if audItem.DurationMs > 0 && audItem.DurationMs < aDur {
				aDur = audItem.DurationMs
			}
			audName := audItem.Name
			if embeddedAudio && !strings.HasSuffix(strings.ToLower(audName), "audio") {
				audName += " Audio"
			}
			aClips = append(aClips, domaineditor.Clip{
				ID:          "a-" + sh.ID,
				TrackID:     "a1",
				Kind:        domaineditor.ClipAudio,
				MediaID:     audItem.ID,
				AssetID:     audItem.AssetID,
				MediaPath:   audItem.MediaPath,
				ShotID:      sh.ID,
				Name:        audName,
				StartMs:     cursorMs,
				DurationMs:  aDur,
				SourceDurMs: audItem.DurationMs,
				LinkID:      linkID,
			})
		}

		subText := strings.TrimSpace(sh.NarrationText)
		if subText == "" && len(sh.Dialogues) > 0 {
			parts := make([]string, 0, len(sh.Dialogues))
			for _, d := range sh.Dialogues {
				if strings.TrimSpace(d.Line) != "" {
					if strings.TrimSpace(d.Speaker) != "" {
						parts = append(parts, d.Speaker+": "+strings.TrimSpace(d.Line))
					} else {
						parts = append(parts, strings.TrimSpace(d.Line))
					}
				}
			}
			subText = strings.Join(parts, "\n")
		}
		if subText != "" {
			py := 0.86
			px := 0.5
			txtClips = append(txtClips, domaineditor.Clip{
				ID:         "t-" + sh.ID,
				TrackID:    "v2",
				Kind:       domaineditor.ClipText,
				ShotID:     sh.ID,
				Name:       label + " Caption",
				StartMs:    cursorMs,
				DurationMs: clipDur,
				TextStyle: &domaineditor.TextStyle{
					Text:     subText,
					FontSize: 42,
					Color:    "#FFFFFF",
					BgColor:  "#000000",
					PosX:     &px,
					PosY:     &py,
				},
			})
		}

		cursorMs += clipDur
	}

	// Include project character/scene primary images into MediaBin (without putting on timeline).
	for _, asset := range detail.Assets {
		if strings.TrimSpace(asset.PrimaryPath) != "" {
			if _, _, err := registerBinItem(asset.PrimaryPath, asset.PrimaryAssetID, asset.Name, domaineditor.ClipImage, domaineditor.DefaultShotDurationMs); err != nil {
				return domaineditor.ProjectDocument{}, err
			}
		}
	}

	doc.Tracks = []domaineditor.Track{
		{ID: "v1", Kind: domaineditor.TrackVideo, Name: "Video 1", Clips: vClips},
	}
	if len(txtClips) > 0 {
		doc.Tracks = append(doc.Tracks, domaineditor.Track{
			ID: "v2", Kind: domaineditor.TrackVideo, Name: "Overlay / Text", Clips: txtClips,
		})
	}
	doc.Tracks = append(doc.Tracks, domaineditor.Track{
		ID: "a1", Kind: domaineditor.TrackAudio, Name: "Dialogue / Voice", Clips: aClips,
	})
	progress.Report(ctx, progress.Update{Percent: 95, Message: "Episode timeline ready", Key: "editor.progress.complete"})
	return doc, nil
}

// ApplyOperations executes atomic edits on a project with CAS revision checking, server-side Undo push,
// atomic project.json persistence, and realtime event emission.
func (s *Service) ApplyOperations(ctx context.Context, p ApplyOpsParams) (ProjectSnapshot, error) {
	ctx = s.withFileGuard(ctx)
	if strings.TrimSpace(p.ProjectID) == "" {
		return ProjectSnapshot{}, apperr.Validation("project_id is required")
	}
	if len(p.Ops) == 0 {
		return ProjectSnapshot{}, apperr.Validation("at least one operation is required")
	}
	if !p.Origin.Valid() {
		p.Origin = domaineditor.OriginUser
	}

	rec, err := s.repo.GetProject(ctx, strings.TrimSpace(p.ProjectID))
	if err != nil {
		return ProjectSnapshot{}, err
	}

	unlock, err := s.lockProject(ctx, rec.ID)
	if err != nil {
		return ProjectSnapshot{}, err
	}
	defer unlock()

	doc, err := s.readProjectJSON(ctx, rec.RootDir, rec)
	if err != nil {
		return ProjectSnapshot{}, err
	}
	if p.ExpectedRevision > 0 && doc.Revision != p.ExpectedRevision {
		return ProjectSnapshot{}, apperr.New(apperr.CodeConflict,
			fmt.Sprintf("project revision conflict: expected %d, actual %d", p.ExpectedRevision, doc.Revision)).
			WithMsg("errors.editor.revision_conflict", map[string]any{"expected": p.ExpectedRevision, "actual": doc.Revision})
	}

	// Anchor relative paths against WorkspaceDir and enforce FileGuard read checks BEFORE ApplyOps/persistence.
	ops := make([]domaineditor.EditOp, len(p.Ops))
	for i, rawOp := range p.Ops {
		op := rawOp
		if op.Grade != nil && strings.TrimSpace(op.Grade.LUTPath) != "" {
			anchored, aErr := s.anchorPath(ctx, op.Grade.LUTPath)
			if aErr != nil {
				return ProjectSnapshot{}, aErr
			}
			if cErr := s.checkFile(ctx, anchored, false); cErr != nil {
				return ProjectSnapshot{}, cErr
			}
			gCopy := *op.Grade
			gCopy.LUTPath = anchored
			op.Grade = &gCopy
		}
		if op.Clip != nil {
			cCopy := *op.Clip
			if strings.TrimSpace(cCopy.MediaPath) != "" {
				anchored, aErr := s.anchorPath(ctx, cCopy.MediaPath)
				if aErr != nil {
					return ProjectSnapshot{}, aErr
				}
				if cErr := s.checkFile(ctx, anchored, false); cErr != nil {
					return ProjectSnapshot{}, cErr
				}
				cCopy.MediaPath = anchored
			}
			if cCopy.Grade != nil && strings.TrimSpace(cCopy.Grade.LUTPath) != "" {
				anchored, aErr := s.anchorPath(ctx, cCopy.Grade.LUTPath)
				if aErr != nil {
					return ProjectSnapshot{}, aErr
				}
				if cErr := s.checkFile(ctx, anchored, false); cErr != nil {
					return ProjectSnapshot{}, cErr
				}
				gCopy := *cCopy.Grade
				gCopy.LUTPath = anchored
				cCopy.Grade = &gCopy
			}
			op.Clip = &cCopy
		}
		if len(op.Clips) > 0 {
			clipsCopy := make([]domaineditor.Clip, len(op.Clips))
			for j, cl := range op.Clips {
				if strings.TrimSpace(cl.MediaPath) != "" {
					anchored, aErr := s.anchorPath(ctx, cl.MediaPath)
					if aErr != nil {
						return ProjectSnapshot{}, aErr
					}
					if cErr := s.checkFile(ctx, anchored, false); cErr != nil {
						return ProjectSnapshot{}, cErr
					}
					cl.MediaPath = anchored
				}
				if cl.Grade != nil && strings.TrimSpace(cl.Grade.LUTPath) != "" {
					anchored, aErr := s.anchorPath(ctx, cl.Grade.LUTPath)
					if aErr != nil {
						return ProjectSnapshot{}, aErr
					}
					if cErr := s.checkFile(ctx, anchored, false); cErr != nil {
						return ProjectSnapshot{}, cErr
					}
					gCopy := *cl.Grade
					gCopy.LUTPath = anchored
					cl.Grade = &gCopy
				}
				clipsCopy[j] = cl
			}
			op.Clips = clipsCopy
		}
		ops[i] = op
	}

	beforeDoc := domaineditor.CloneDocument(doc)
	affectedIDs, err := domaineditor.ApplyOps(&doc, ops, s.maxDim())
	if err != nil {
		return ProjectSnapshot{}, err
	}

	now := time.Now().UnixMilli()
	doc.Revision++
	doc.UpdatedAt = now
	if err := writeProjectJSON(rec.RootDir, doc); err != nil {
		return ProjectSnapshot{}, err
	}

	rec.Width = doc.Width
	rec.Height = doc.Height
	rec.FPS = doc.FPS
	rec.DurationMs = domaineditor.TotalDurationMs(doc)
	rec.UpdatedAt = now
	updatedRec, err := s.repo.UpsertProject(ctx, rec)
	if err != nil {
		_ = writeProjectJSON(rec.RootDir, beforeDoc)
		return ProjectSnapshot{}, err
	}

	label := strings.TrimSpace(p.Label)
	if label == "" {
		label = string(ops[0].Op)
	}
	s.pushUndo(rec.ID, undoEntry{
		Label:  label,
		Before: beforeDoc,
		After:  domaineditor.CloneDocument(doc),
	})

	snap := s.snapshotFor(updatedRec, doc)
	if s.emitter != nil {
		s.emitter.EmitProjectUpdated(ProjectUpdatedNotice{
			ProjectID:       updatedRec.ID,
			Revision:        doc.Revision,
			Origin:          p.Origin,
			Label:           label,
			AffectedClipIDs: affectedIDs,
			CanUndo:         snap.CanUndo,
			CanRedo:         snap.CanRedo,
			UndoLabel:       snap.UndoLabel,
			RedoLabel:       snap.RedoLabel,
			Document:        snap.Document,
			Record:          snap.Record,
			CacheURLs:       snap.CacheURLs,
		})
	}
	return snap, nil
}

// Undo reverts the most recent edit operation on projectID (including AI Agent edits).
func (s *Service) Undo(ctx context.Context, projectID string, origin domaineditor.EditOrigin) (ProjectSnapshot, error) {
	return s.UndoWithRevision(ctx, projectID, 0, origin)
}

// Redo reapplies the most recently undone edit operation on projectID.
func (s *Service) Redo(ctx context.Context, projectID string, origin domaineditor.EditOrigin) (ProjectSnapshot, error) {
	return s.RedoWithRevision(ctx, projectID, 0, origin)
}

// UndoWithRevision reverts the most recent edit operation after verifying expectedRevision when > 0.
func (s *Service) UndoWithRevision(ctx context.Context, projectID string, expectedRevision int, origin ...domaineditor.EditOrigin) (ProjectSnapshot, error) {
	var orig domaineditor.EditOrigin
	if len(origin) > 0 {
		orig = origin[0]
	}
	return s.stepHistory(ctx, projectID, orig, expectedRevision, false)
}

// RedoWithRevision reapplies the most recently undone edit operation after verifying expectedRevision when > 0.
func (s *Service) RedoWithRevision(ctx context.Context, projectID string, expectedRevision int, origin ...domaineditor.EditOrigin) (ProjectSnapshot, error) {
	var orig domaineditor.EditOrigin
	if len(origin) > 0 {
		orig = origin[0]
	}
	return s.stepHistory(ctx, projectID, orig, expectedRevision, true)
}

func (s *Service) stepHistory(ctx context.Context, projectID string, origin domaineditor.EditOrigin, expectedRevision int, redo bool) (ProjectSnapshot, error) {
	ctx = s.withFileGuard(ctx)
	if !origin.Valid() {
		origin = domaineditor.OriginUser
	}
	rec, err := s.repo.GetProject(ctx, strings.TrimSpace(projectID))
	if err != nil {
		return ProjectSnapshot{}, err
	}
	unlock, err := s.lockProject(ctx, rec.ID)
	if err != nil {
		return ProjectSnapshot{}, err
	}
	defer unlock()

	curDoc, err := s.readProjectJSON(ctx, rec.RootDir, rec)
	if err != nil {
		return ProjectSnapshot{}, err
	}
	if expectedRevision > 0 && curDoc.Revision != expectedRevision {
		return ProjectSnapshot{}, apperr.New(apperr.CodeConflict,
			fmt.Sprintf("project revision conflict: expected %d, actual %d", expectedRevision, curDoc.Revision)).
			WithMsg("errors.editor.revision_conflict", map[string]any{"expected": expectedRevision, "actual": curDoc.Revision})
	}

	entry, ok := s.peekHistory(rec.ID, redo)
	if !ok {
		if redo {
			return ProjectSnapshot{}, apperr.Validation("nothing to redo").WithMsg("errors.editor.nothing_to_redo", nil)
		}
		return ProjectSnapshot{}, apperr.Validation("nothing to undo").WithMsg("errors.editor.nothing_to_undo", nil)
	}

	var targetDoc domaineditor.ProjectDocument
	curBin := curDoc.MediaBin
	if redo {
		targetDoc = domaineditor.CloneDocument(entry.After)
		// If this step intentionally removed MediaBin items (OpRemoveMedia), allow Redo to remove them again.
		afterIDs := make(map[string]bool, len(entry.After.MediaBin))
		for _, it := range entry.After.MediaBin {
			afterIDs[it.ID] = true
		}
		removedByStep := make(map[string]bool)
		for _, it := range entry.Before.MediaBin {
			if !afterIDs[it.ID] {
				removedByStep[it.ID] = true
			}
		}
		if len(removedByStep) > 0 {
			filtered := make([]domaineditor.MediaItem, 0, len(curBin))
			for _, it := range curBin {
				if !removedByStep[it.ID] {
					filtered = append(filtered, it)
				}
			}
			curBin = filtered
		}
	} else {
		targetDoc = domaineditor.CloneDocument(entry.Before)
	}
	// Preserve any cache fields computed after the snapshot was originally captured,
	// and retain newly imported MediaBin items missing from the historical snapshot.
	preserveMediaCacheFields(&targetDoc, curBin)
	if s.hasFileGuard(ctx) {
		s.sanitizeDocumentPaths(ctx, rec.ID, &targetDoc, "")
	}

	now := time.Now().UnixMilli()
	targetDoc.Revision = curDoc.Revision + 1
	targetDoc.UpdatedAt = now
	if err := writeProjectJSON(rec.RootDir, targetDoc); err != nil {
		return ProjectSnapshot{}, err
	}

	rec.Width = targetDoc.Width
	rec.Height = targetDoc.Height
	rec.FPS = targetDoc.FPS
	rec.DurationMs = domaineditor.TotalDurationMs(targetDoc)
	rec.UpdatedAt = now
	updatedRec, err := s.repo.UpsertProject(ctx, rec)
	if err != nil {
		_ = writeProjectJSON(rec.RootDir, curDoc)
		return ProjectSnapshot{}, err
	}

	s.commitHistoryStep(rec.ID, redo)

	snap := s.snapshotFor(updatedRec, targetDoc)
	if s.emitter != nil {
		s.emitter.EmitProjectUpdated(ProjectUpdatedNotice{
			ProjectID:       updatedRec.ID,
			Revision:        targetDoc.Revision,
			Origin:          origin,
			Label:           entry.Label,
			AffectedClipIDs: diffChangedClipIDs(curDoc, targetDoc),
			CanUndo:         snap.CanUndo,
			CanRedo:         snap.CanRedo,
			UndoLabel:       snap.UndoLabel,
			RedoLabel:       snap.RedoLabel,
			Document:        snap.Document,
			Record:          snap.Record,
			CacheURLs:       snap.CacheURLs,
		})
	}
	return snap, nil
}

// ImportMedia imports local file paths, a 1-level directory scan, and/or Media Library asset_ids into the project's MediaBin.
func (s *Service) ImportMedia(ctx context.Context, p ImportMediaParams) (ProjectSnapshot, []domaineditor.MediaItem, error) {
	ctx = s.withFileGuard(ctx)
	if strings.TrimSpace(p.ProjectID) == "" {
		return ProjectSnapshot{}, nil, apperr.Validation("project_id is required")
	}
	rec, err := s.repo.GetProject(ctx, strings.TrimSpace(p.ProjectID))
	if err != nil {
		return ProjectSnapshot{}, nil, err
	}

	type candidate struct {
		path    string
		assetID string
	}
	var cands []candidate

	for _, rawPath := range p.Paths {
		if strings.TrimSpace(rawPath) == "" {
			continue
		}
		clean, err := s.anchorPath(ctx, rawPath)
		if err != nil {
			return ProjectSnapshot{}, nil, err
		}
		if err := s.checkFile(ctx, clean, false); err != nil {
			return ProjectSnapshot{}, nil, err
		}
		info, err := os.Stat(clean)
		if err != nil {
			return ProjectSnapshot{}, nil, apperr.Validation(fmt.Sprintf("media path not found: %s", filepath.Base(clean))).
				WithMsg("errors.editor.media_missing", nil)
		}
		if info.IsDir() {
			dirCands, err := s.scanDirOneLevel(ctx, clean)
			if err != nil {
				return ProjectSnapshot{}, nil, err
			}
			for _, dc := range dirCands {
				cands = append(cands, candidate{path: dc})
			}
		} else {
			if !isSupportedImportFile(clean) {
				return ProjectSnapshot{}, nil, apperr.Validation(fmt.Sprintf("unsupported media file extension %q", filepath.Ext(clean))).
					WithMsg("errors.editor.unsupported_media", nil)
			}
			cands = append(cands, candidate{path: clean})
		}
	}

	if strings.TrimSpace(p.Folder) != "" {
		folder, err := s.anchorPath(ctx, p.Folder)
		if err != nil {
			return ProjectSnapshot{}, nil, err
		}
		if err := s.checkFile(ctx, folder, false); err != nil {
			return ProjectSnapshot{}, nil, err
		}
		dirCands, err := s.scanDirOneLevel(ctx, folder)
		if err != nil {
			return ProjectSnapshot{}, nil, err
		}
		for _, dc := range dirCands {
			cands = append(cands, candidate{path: dc})
		}
	}

	if len(p.AssetIDs) > 0 && s.media != nil {
		for _, aid := range p.AssetIDs {
			cleanID := strings.TrimSpace(aid)
			if cleanID == "" {
				continue
			}
			asset, err := s.media.GetAsset(ctx, cleanID)
			if err != nil {
				return ProjectSnapshot{}, nil, err
			}
			anchoredAsset, err := s.anchorPath(ctx, asset.FilePath)
			if err != nil {
				return ProjectSnapshot{}, nil, err
			}
			if err := s.checkFile(ctx, anchoredAsset, false); err != nil {
				return ProjectSnapshot{}, nil, err
			}
			cands = append(cands, candidate{path: anchoredAsset, assetID: asset.ID})
		}
	}

	if len(cands) == 0 {
		return ProjectSnapshot{}, nil, apperr.Validation("no supported media files to import").
			WithMsg("errors.editor.unsupported_media", nil)
	}

	// Snapshot existing MediaBin paths briefly so slow FFprobe/RegisterAsset calls do not hold project lock.
	unlock, err := s.lockProject(ctx, rec.ID)
	if err != nil {
		return ProjectSnapshot{}, nil, err
	}
	initDoc, err := s.readProjectJSON(ctx, rec.RootDir, rec)
	unlock()
	if err != nil {
		return ProjectSnapshot{}, nil, err
	}
	initialExisting := make(map[string]domaineditor.MediaItem, len(initDoc.MediaBin))
	for _, it := range initDoc.MediaBin {
		initialExisting[filepath.Clean(it.MediaPath)] = it
	}

	ffprobeExe := s.resolveBinaryOptional(ctx, "ffprobe")

	var probedItems []domaineditor.MediaItem
	func() {
		defer progress.KeepAlive(ctx)()
		seenCand := make(map[string]bool, len(cands))
		for i, c := range cands {
			if ctx.Err() != nil {
				return
			}
			if _, ok := initialExisting[c.path]; ok || seenCand[c.path] {
				continue
			}
			seenCand[c.path] = true
			progress.Report(ctx, progress.Update{
				Percent: float64(i) * 90.0 / float64(len(cands)),
				Message: fmt.Sprintf("Inspecting media (%d/%d)…", i+1, len(cands)),
				Key:     "editor.progress.importing_media",
			})
			kind := detectMediaClipKind(c.path)
			assetID := c.assetID
			var meta mediautil.FFprobeResult
			if ffprobeExe != "" && (kind == domaineditor.ClipVideo || kind == domaineditor.ClipAudio) {
				probeCtx, cancel := context.WithTimeout(ctx, s.editorCfg.FFprobeTimeout)
				meta, _ = mediautil.ProbeFile(probeCtx, ffprobeExe, c.path)
				cancel()
			}
			if assetID == "" && s.media != nil {
				if reg, rErr := s.media.RegisterAsset(ctx, media.RegisterAssetParams{
					Kind:           string(kind),
					SourceNode:     "editor.import",
					FilePath:       c.path,
					RegisteredRoot: filepath.Dir(c.path),
					Width:          meta.Width,
					Height:         meta.Height,
					DurationSec:    meta.DurationSec,
				}); rErr == nil && reg != nil {
					assetID = reg.ID
				}
			}
			durMs := int64(meta.DurationSec * 1000.0)
			if durMs <= 0 && kind == domaineditor.ClipImage {
				durMs = domaineditor.DefaultShotDurationMs
			}
			probedItems = append(probedItems, domaineditor.MediaItem{
				ID:         newEditorID("m"),
				AssetID:    assetID,
				MediaPath:  c.path,
				Name:       filepath.Base(c.path),
				Kind:       kind,
				DurationMs: durMs,
				Width:      meta.Width,
				Height:     meta.Height,
				FPS:        meta.FPS,
				HasAudio:   meta.HasAudio || kind == domaineditor.ClipAudio,
				VideoCodec: meta.VideoCodec,
				AudioCodec: meta.AudioCodec,
			})
		}
	}()
	if err := ctx.Err(); err != nil {
		return ProjectSnapshot{}, nil, apperr.From(err)
	}

	unlock, err = s.lockProject(ctx, rec.ID)
	if err != nil {
		return ProjectSnapshot{}, nil, err
	}
	defer unlock()

	doc, err := s.readProjectJSON(ctx, rec.RootDir, rec)
	if err != nil {
		return ProjectSnapshot{}, nil, err
	}
	beforeDoc := domaineditor.CloneDocument(doc)

	existingByPath := make(map[string]domaineditor.MediaItem, len(doc.MediaBin))
	for _, it := range doc.MediaBin {
		existingByPath[filepath.Clean(it.MediaPath)] = it
	}
	probedByPath := make(map[string]domaineditor.MediaItem, len(probedItems))
	for _, it := range probedItems {
		probedByPath[it.MediaPath] = it
	}

	var added []domaineditor.MediaItem
	var newlyAdded []domaineditor.MediaItem
	for _, c := range cands {
		if ex, ok := existingByPath[c.path]; ok {
			added = append(added, ex)
			continue
		}
		item, ok := probedByPath[c.path]
		if !ok {
			continue
		}
		doc.MediaBin = append(doc.MediaBin, item)
		existingByPath[c.path] = item
		added = append(added, item)
		newlyAdded = append(newlyAdded, item)
	}

	now := time.Now().UnixMilli()
	doc.Revision++
	doc.UpdatedAt = now
	if err := writeProjectJSON(rec.RootDir, doc); err != nil {
		return ProjectSnapshot{}, nil, err
	}
	rec.UpdatedAt = now
	updatedRec, err := s.repo.UpsertProject(ctx, rec)
	if err != nil {
		_ = writeProjectJSON(rec.RootDir, beforeDoc)
		return ProjectSnapshot{}, nil, err
	}

	s.enqueueMediaBinCache(updatedRec, newlyAdded)
	progress.Report(ctx, progress.Update{Percent: 100, Message: "Media imported", Key: "editor.progress.complete"})

	snap := s.snapshotFor(updatedRec, doc)
	if s.emitter != nil {
		s.emitter.EmitProjectUpdated(ProjectUpdatedNotice{
			ProjectID:       updatedRec.ID,
			Revision:        doc.Revision,
			Origin:          domaineditor.OriginUser,
			Label:           "import_media",
			AffectedClipIDs: []string{},
			CanUndo:         snap.CanUndo,
			CanRedo:         snap.CanRedo,
			UndoLabel:       snap.UndoLabel,
			RedoLabel:       snap.RedoLabel,
			Document:        snap.Document,
			Record:          snap.Record,
			CacheURLs:       snap.CacheURLs,
		})
	}
	return snap, added, nil
}

// ExtractFrame extracts a JPEG frame (at timeline TimeMs) or a 3x3 contact sheet for ClipID into the project cache.
func (s *Service) ExtractFrame(ctx context.Context, p ExtractFrameParams) (ExtractFrameResult, error) {
	ctx = s.withFileGuard(ctx)
	rec, err := s.repo.GetProject(ctx, strings.TrimSpace(p.ProjectID))
	if err != nil {
		return ExtractFrameResult{}, err
	}
	unlock, err := s.lockProject(ctx, rec.ID)
	if err != nil {
		return ExtractFrameResult{}, err
	}
	doc, err := s.readProjectJSON(ctx, rec.RootDir, rec)
	unlock()
	if err != nil {
		return ExtractFrameResult{}, err
	}

	ffmpegExe := s.resolveBinaryOptional(ctx, "ffmpeg")
	if ffmpegExe == "" {
		return ExtractFrameResult{}, apperr.Unavailable("ffmpeg binary is required to extract preview frames").
			WithMsg("errors.studio.ffmpeg_missing", nil)
	}

	var srcPath string
	var srcSeekMs int64
	var clipDurMs int64
	isContactSheet := p.ContactSheet

	if strings.TrimSpace(p.ClipID) != "" {
		for _, tr := range doc.Tracks {
			for _, cl := range tr.Clips {
				if cl.ID == p.ClipID {
					srcPath = cl.MediaPath
					clipDurMs = cl.DurationMs
					offset := maxInt64Editor(0, p.TimeMs-cl.StartMs)
					if offset > cl.DurationMs {
						offset = cl.DurationMs / 2
					}
					srcSeekMs = cl.SourceStartMs + offset
					if cl.Kind == domaineditor.ClipImage {
						isContactSheet = false
						srcSeekMs = 0
					}
					break
				}
			}
		}
	} else {
		// Pick topmost visual clip visible at p.TimeMs.
		for ti := len(doc.Tracks) - 1; ti >= 0; ti-- {
			tr := doc.Tracks[ti]
			if tr.Kind != domaineditor.TrackVideo || tr.Hidden {
				continue
			}
			for _, cl := range tr.Clips {
				if cl.MediaPath == "" {
					continue
				}
				if p.TimeMs >= cl.StartMs && p.TimeMs <= cl.StartMs+cl.DurationMs {
					srcPath = cl.MediaPath
					clipDurMs = cl.DurationMs
					if cl.Freeze || cl.Kind == domaineditor.ClipImage {
						srcSeekMs = cl.SourceStartMs
					} else {
						srcSeekMs = cl.SourceStartMs + (p.TimeMs - cl.StartMs)
					}
					break
				}
			}
			if srcPath != "" {
				break
			}
		}
	}

	if strings.TrimSpace(srcPath) == "" {
		return ExtractFrameResult{}, apperr.Validation("no visual media clip found at specified clip_id or time_ms").
			WithMsg("errors.editor.no_visual_clip", nil)
	}
	cleanSrc, err := s.anchorPath(ctx, srcPath)
	if err != nil {
		return ExtractFrameResult{}, err
	}
	if err := s.checkFile(ctx, cleanSrc, false); err != nil {
		return ExtractFrameResult{}, err
	}

	cacheDir := filepath.Join(filepath.Clean(rec.RootDir), "cache", "frames")
	outPath := filepath.Join(cacheDir, fmt.Sprintf("frame_%s.jpg", newEditorID("f")))
	if err := s.checkFile(ctx, outPath, true); err != nil {
		return ExtractFrameResult{}, err
	}
	if err := os.MkdirAll(cacheDir, 0o755); err != nil {
		return ExtractFrameResult{}, apperr.Wrap(apperr.CodeInternal, "create frames cache dir", err)
	}

	defer progress.KeepAlive(ctx)()
	progress.Report(ctx, progress.Update{
		Percent: 25,
		Message: "Extracting preview frame…",
		Key:     "editor.progress.extracting_frame",
	})

	runCtx, cancel := context.WithTimeout(ctx, s.editorCfg.ExtractFrameTimeout)
	defer cancel()

	var args []string
	if isContactSheet && clipDurMs > 0 {
		durSec := float64(clipDurMs) / 1000.0
		rate := 9.0 / durSec
		if rate <= 0 {
			rate = 1.0
		}
		vf := fmt.Sprintf("fps=%.4f,scale=320:180:force_original_aspect_ratio=decrease,pad=320:180:(ow-iw)/2:(oh-ih)/2:black,tile=3x3", rate)
		args = []string{"-y", "-v", "error", "-ss", fmt.Sprintf("%.3f", float64(srcSeekMs)/1000.0), "-t", fmt.Sprintf("%.3f", durSec), "-i", cleanSrc, "-vf", vf, "-frames:v", "1", "-q:v", "4", outPath}
	} else {
		args = []string{"-y", "-v", "error", "-ss", fmt.Sprintf("%.3f", float64(srcSeekMs)/1000.0), "-i", cleanSrc, "-vf", "scale='min(960,iw)':-2", "-frames:v", "1", "-q:v", "4", outPath}
	}

	if _, err := runner.RunWithOptions(runCtx, ffmpegExe, args, runner.RunOptions{}); err != nil {
		return ExtractFrameResult{}, apperr.Wrap(apperr.CodeInternal, "extract preview frame", err)
	}
	data, err := os.ReadFile(outPath)
	if err != nil {
		return ExtractFrameResult{}, apperr.Wrap(apperr.CodeInternal, "read extracted frame", err)
	}
	progress.Report(ctx, progress.Update{Percent: 100, Message: "Preview frame ready", Key: "editor.progress.complete"})
	return ExtractFrameResult{
		JPEGBytes: data,
		FilePath:  outPath,
		TimeMs:    p.TimeMs,
	}, nil
}

// ExportProject invokes tool.editor_export, updates the SQLite last_export metadata, and returns the export summary.
func (s *Service) ExportProject(ctx context.Context, p ExportProjectParams) (contracts.EditorExportOutput, error) {
	ctx = s.withFileGuard(ctx)
	if s.workflow == nil {
		return contracts.EditorExportOutput{}, apperr.Unavailable("workflow service is unavailable")
	}
	rec, err := s.repo.GetProject(ctx, strings.TrimSpace(p.ProjectID))
	if err != nil {
		return contracts.EditorExportOutput{}, err
	}

	unlock, err := s.lockProject(ctx, rec.ID)
	if err != nil {
		return contracts.EditorExportOutput{}, err
	}
	doc, err := s.readProjectJSON(ctx, rec.RootDir, rec)
	unlock()
	if err != nil {
		return contracts.EditorExportOutput{}, err
	}

	rawDoc, err := json.Marshal(doc)
	if err != nil {
		return contracts.EditorExportOutput{}, apperr.Wrap(apperr.CodeInternal, "marshal project document", err)
	}
	var outDir string
	if strings.TrimSpace(p.OutputDir) != "" {
		anchoredDir, aErr := s.anchorPath(ctx, p.OutputDir)
		if aErr != nil {
			return contracts.EditorExportOutput{}, aErr
		}
		outDir = anchoredDir
	} else {
		outDir = filepath.Join(filepath.Clean(rec.RootDir), "exports")
	}
	if err := s.checkFile(ctx, outDir, true); err != nil {
		return contracts.EditorExportOutput{}, err
	}

	outName := strings.TrimSpace(p.OutputName)
	ext := exportExtForFormat(p.Format)
	if outName == "" {
		outName = fmt.Sprintf("%s_%s%s", rec.Slug, time.Now().Format("20060102_150405"), ext)
	}

	nodeIn := contracts.EditorExportInput{
		ProjectJSON:    string(rawDoc),
		OutputDir:      outDir,
		OutputName:     outName,
		Format:         p.Format,
		Upscale:        p.Upscale,
		Encoder:        p.Encoder,
		Quality:        p.Quality,
		Resolution:     p.Resolution,
		FPS:            p.FPS,
		InPointMs:      p.InPointMs,
		OutPointMs:     p.OutPointMs,
		UseInOutRange:  p.UseInOutRange,
		Overwrite:      p.Overwrite,
		LoudnessTarget: string(p.LoudnessTarget),
		AspectRatio:    p.AspectRatio,
		ReframeX:       p.ReframeX,
		ReframeY:       p.ReframeY,
	}
	rawIn, err := json.Marshal(nodeIn)
	if err != nil {
		return contracts.EditorExportOutput{}, apperr.Wrap(apperr.CodeInternal, "marshal export input", err)
	}
	resAny, err := s.workflow.RunNode(ctx, contracts.NodeTypeEditorExport, rawIn)
	if err != nil {
		return contracts.EditorExportOutput{}, err
	}
	out, ok := resAny.(contracts.EditorExportOutput)
	if !ok {
		return contracts.EditorExportOutput{}, apperr.New(apperr.CodeInternal, "unexpected export node result type")
	}

	var assetID string
	if s.media != nil {
		assetKind, assetMIME := exportMediaMeta(p.Format, out.OutputPath)
		if reg, rErr := s.media.RegisterAsset(ctx, media.RegisterAssetParams{
			Kind:           assetKind,
			SourceNode:     contracts.NodeTypeEditorExport,
			FilePath:       out.OutputPath,
			RegisteredRoot: filepath.Dir(out.OutputPath),
			MIMEType:       assetMIME,
			Width:          out.Width,
			Height:         out.Height,
			DurationSec:    out.DurationSec,
		}); rErr == nil && reg != nil {
			assetID = reg.ID
		}
	}

	if unlock, lErr := s.lockProject(ctx, rec.ID); lErr == nil {
		defer unlock()
		freshRec, gErr := s.repo.GetProject(ctx, rec.ID)
		if gErr == nil {
			freshRec.LastExportPath = out.OutputPath
			freshRec.LastExportAssetID = assetID
			freshRec.UpdatedAt = time.Now().UnixMilli()
			if _, uErr := s.repo.UpsertProject(ctx, freshRec); uErr != nil && s.log != nil {
				s.log.WarnContext(ctx, "editor: failed to update last_export metadata", "project_id", rec.ID, "error", uErr)
			}
		} else if s.log != nil {
			s.log.WarnContext(ctx, "editor: failed to re-fetch project after export", "project_id", rec.ID, "error", gErr)
		}
	} else if s.log != nil {
		s.log.WarnContext(ctx, "editor: failed to lock project after export", "project_id", rec.ID, "error", lErr)
	}
	return out, nil
}

// DetectEncoders returns supported Windows H.264 encoders detected on the configured FFmpeg binary.
func (s *Service) DetectEncoders(ctx context.Context) []editortools.EncoderInfo {
	ffmpegExe := s.resolveBinaryOptional(ctx, "ffmpeg")
	return editortools.DetectEncoders(ctx, ffmpegExe)
}

func (s *Service) resolveBinaryOptional(ctx context.Context, name string) string {
	id := domainbinaries.BinaryID(name)
	if s.binaries != nil {
		if p, _, _, err := s.binaries.Resolve(ctx, id); err == nil && strings.TrimSpace(p) != "" {
			return p
		}
	}
	if p, _, ok := lookup.First(lookup.Candidate[string]{Source: "path", Find: lookup.OnPath(name)}); ok {
		return p
	}
	return ""
}

func (s *Service) applyMediaCacheResult(ctx context.Context, projectID, mediaID string, mut func(*domaineditor.MediaItem)) {
	ctx = s.withFileGuard(ctx)
	rec, err := s.repo.GetProject(ctx, projectID)
	if err != nil {
		return
	}
	unlock, err := s.lockProject(ctx, rec.ID)
	if err != nil {
		return
	}
	defer unlock()

	doc, err := s.readProjectJSON(ctx, rec.RootDir, rec)
	if err != nil {
		return
	}
	var updatedItem domaineditor.MediaItem
	found := false
	for i := range doc.MediaBin {
		if doc.MediaBin[i].ID == mediaID {
			mut(&doc.MediaBin[i])
			updatedItem = doc.MediaBin[i]
			found = true
			break
		}
	}
	if !found {
		return
	}
	doc.UpdatedAt = time.Now().UnixMilli()
	if err := writeProjectJSON(rec.RootDir, doc); err != nil {
		return
	}
	urls := s.buildSignedCacheURLs(rec.ID, []domaineditor.MediaItem{updatedItem})
	if s.emitter != nil {
		s.emitter.EmitMediaCacheReady(MediaCacheReadyNotice{
			ProjectID: rec.ID,
			MediaID:   mediaID,
			Revision:  doc.Revision,
			Item:      updatedItem,
			CacheURLs: urls[mediaID],
		})
	}
}

func (s *Service) enqueueMediaBinCache(rec domaineditor.ProjectRecord, items []domaineditor.MediaItem) {
	if s.cachePool == nil {
		return
	}
	for _, it := range items {
		if it.Kind != domaineditor.ClipVideo && it.Kind != domaineditor.ClipAudio {
			continue
		}
		if strings.TrimSpace(it.MediaPath) == "" {
			continue
		}
		if it.WaveformPath != "" && (it.Kind == domaineditor.ClipAudio || it.FilmstripPath != "") {
			continue
		}
		s.cachePool.Enqueue(cacheJob{
			ProjectID:  rec.ID,
			ProjectDir: rec.RootDir,
			MediaItem:  it,
		})
	}
}

func (s *Service) snapshotFor(rec domaineditor.ProjectRecord, doc domaineditor.ProjectDocument) ProjectSnapshot {
	canUndo, canRedo, uLabel, rLabel := s.historyFlags(rec.ID)
	return ProjectSnapshot{
		Record:    rec,
		Document:  doc,
		CanUndo:   canUndo,
		CanRedo:   canRedo,
		UndoLabel: uLabel,
		RedoLabel: rLabel,
		CacheURLs: s.buildSignedCacheURLs(rec.ID, doc.MediaBin),
	}
}

func (s *Service) pushUndo(projectID string, e undoEntry) {
	maxHist := s.editorCfg.MaxUndoHistory
	if maxHist <= 0 {
		maxHist = config.Default(config.ModeDesktop).Editor.MaxUndoHistory
	}
	s.histMu.Lock()
	defer s.histMu.Unlock()
	h, ok := s.history[projectID]
	if !ok {
		h = &projectHistory{}
		s.history[projectID] = h
	}
	h.Undo = append(h.Undo, e)
	if len(h.Undo) > maxHist {
		h.Undo = h.Undo[len(h.Undo)-maxHist:]
	}
	h.Redo = nil
}

func (s *Service) peekHistory(projectID string, redo bool) (undoEntry, bool) {
	s.histMu.Lock()
	defer s.histMu.Unlock()
	h := s.history[projectID]
	if h == nil {
		return undoEntry{}, false
	}
	if redo {
		if len(h.Redo) == 0 {
			return undoEntry{}, false
		}
		return h.Redo[len(h.Redo)-1], true
	}
	if len(h.Undo) == 0 {
		return undoEntry{}, false
	}
	return h.Undo[len(h.Undo)-1], true
}

func (s *Service) commitHistoryStep(projectID string, redo bool) {
	s.histMu.Lock()
	defer s.histMu.Unlock()
	h := s.history[projectID]
	if h == nil {
		return
	}
	if redo {
		if len(h.Redo) == 0 {
			return
		}
		last := h.Redo[len(h.Redo)-1]
		h.Redo = h.Redo[:len(h.Redo)-1]
		h.Undo = append(h.Undo, last)
		return
	}
	if len(h.Undo) == 0 {
		return
	}
	last := h.Undo[len(h.Undo)-1]
	h.Undo = h.Undo[:len(h.Undo)-1]
	h.Redo = append(h.Redo, last)
}

func (s *Service) historyFlags(projectID string) (canUndo, canRedo bool, undoLabel, redoLabel string) {
	s.histMu.Lock()
	defer s.histMu.Unlock()
	h := s.history[projectID]
	if h == nil {
		return false, false, "", ""
	}
	if n := len(h.Undo); n > 0 {
		canUndo = true
		undoLabel = h.Undo[n-1].Label
	}
	if n := len(h.Redo); n > 0 {
		canRedo = true
		redoLabel = h.Redo[n-1].Label
	}
	return canUndo, canRedo, undoLabel, redoLabel
}

func (s *Service) clearHistory(projectID string) {
	s.histMu.Lock()
	delete(s.history, projectID)
	s.histMu.Unlock()
}

func (s *Service) allocateUniqueSlug(ctx context.Context, base string) (string, error) {
	if base == "" {
		base = "project"
	}
	editorRoot := s.getEditorDir()
	cand := base
	for i := 2; i < 1000; i++ {
		_, err := s.repo.GetProjectBySlug(ctx, cand)
		diskExists := false
		if editorRoot != "" {
			if _, statErr := os.Stat(filepath.Join(editorRoot, cand)); statErr == nil {
				diskExists = true
			}
		}
		if err != nil && apperr.IsCode(err, apperr.CodeNotFound) && !diskExists {
			return cand, nil
		}
		suffix := fmt.Sprintf("-%d", i)
		maxBase := domaineditor.MaxSlugLength - len(suffix)
		trimmed := base
		if len(trimmed) > maxBase {
			trimmed = strings.TrimRight(trimmed[:maxBase], "-")
		}
		cand = trimmed + suffix
	}
	return base + "-" + newEditorID("p"), nil
}

func ensureProjectDirs(projRoot string) error {
	for _, rel := range []string{
		"",
		"exports",
		filepath.Join("cache", "waveforms"),
		filepath.Join("cache", "filmstrips"),
		filepath.Join("cache", "proxies"),
		filepath.Join("cache", "analysis"),
		filepath.Join("cache", "luts"),
	} {
		if err := os.MkdirAll(filepath.Join(projRoot, rel), 0o755); err != nil {
			return err
		}
	}
	return nil
}

func (s *Service) readProjectJSON(ctx context.Context, projRoot string, rec domaineditor.ProjectRecord) (domaineditor.ProjectDocument, error) {
	p := filepath.Join(filepath.Clean(projRoot), projectFileName)
	if s.hasFileGuard(ctx) {
		if err := s.checkFile(ctx, p, false); err != nil {
			return domaineditor.ProjectDocument{}, err
		}
	}
	data, err := os.ReadFile(p)
	if err != nil {
		if os.IsNotExist(err) {
			doc := domaineditor.NewEmptyDocument(rec.Width, rec.Height, rec.FPS)
			return doc, nil
		}
		return domaineditor.ProjectDocument{}, apperr.Wrap(apperr.CodeInternal, "read project.json", err)
	}
	var doc domaineditor.ProjectDocument
	if err := json.Unmarshal(data, &doc); err != nil {
		return domaineditor.ProjectDocument{}, apperr.Wrap(apperr.CodeIntegrity, "corrupt project.json", err)
	}
	if err := domaineditor.ValidateAndNormalize(&doc, s.maxDim()); err != nil {
		return domaineditor.ProjectDocument{}, err
	}
	if s.hasFileGuard(ctx) {
		s.sanitizeDocumentPaths(ctx, rec.ID, &doc, "")
	}
	return doc, nil
}

func (s *Service) sanitizeDocumentPaths(ctx context.Context, projectID string, doc *domaineditor.ProjectDocument, relBase string) {
	if doc == nil {
		return
	}
	guardActive := s.hasFileGuard(ctx)
	resolveAndCheck := func(raw string) (string, bool) {
		var anchored string
		var err error
		if strings.TrimSpace(relBase) != "" {
			anchored, err = s.anchorPathWithBase(ctx, raw, relBase)
		} else {
			anchored, err = s.anchorPath(ctx, raw)
		}
		if err != nil {
			return "", false
		}
		if guardActive {
			if cErr := s.checkFile(ctx, anchored, false); cErr != nil {
				return "", false
			}
		}
		return anchored, true
	}

	strippedMediaIDs := make(map[string]bool)
	keptBin := make([]domaineditor.MediaItem, 0, len(doc.MediaBin))
	for _, it := range doc.MediaBin {
		if strings.TrimSpace(it.MediaPath) != "" {
			anchored, ok := resolveAndCheck(it.MediaPath)
			if !ok {
				strippedMediaIDs[it.ID] = true
				if s.log != nil {
					s.log.WarnContext(ctx, "editor: stripped unauthorized media bin path", "project_id", projectID, "media_id", it.ID)
				}
				continue
			}
			it.MediaPath = anchored
		}
		keptBin = append(keptBin, it)
	}
	doc.MediaBin = keptBin

	for ti := range doc.Tracks {
		keptClips := make([]domaineditor.Clip, 0, len(doc.Tracks[ti].Clips))
		for _, cl := range doc.Tracks[ti].Clips {
			if cl.Grade != nil && strings.TrimSpace(cl.Grade.LUTPath) != "" {
				anchoredLUT, ok := resolveAndCheck(cl.Grade.LUTPath)
				if !ok {
					gCopy := *cl.Grade
					gCopy.LUTPath = ""
					cl.Grade = &gCopy
					if s.log != nil {
						s.log.WarnContext(ctx, "editor: stripped unauthorized clip LUT path", "project_id", projectID, "clip_id", cl.ID)
					}
				} else {
					gCopy := *cl.Grade
					gCopy.LUTPath = anchoredLUT
					cl.Grade = &gCopy
				}
			}
			if strings.TrimSpace(cl.MediaPath) != "" {
				anchoredMedia, ok := resolveAndCheck(cl.MediaPath)
				if !ok {
					if s.log != nil {
						s.log.WarnContext(ctx, "editor: stripped unauthorized clip media path", "project_id", projectID, "clip_id", cl.ID)
					}
					continue
				}
				cl.MediaPath = anchoredMedia
			} else if cl.MediaID != "" && strippedMediaIDs[cl.MediaID] {
				continue
			}
			keptClips = append(keptClips, cl)
		}
		doc.Tracks[ti].Clips = keptClips
	}
}

func writeProjectJSON(projRoot string, doc domaineditor.ProjectDocument) error {
	data, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return apperr.Wrap(apperr.CodeInternal, "encode project.json", err)
	}
	p := filepath.Join(filepath.Clean(projRoot), projectFileName)
	if err := fsutil.WriteFileAtomic(p, data, 0o644); err != nil {
		return apperr.Wrap(apperr.CodeInternal, "write project.json", err)
	}
	return nil
}

func dimensionsFromAspectRatio(ar string) (int, int) {
	switch strings.TrimSpace(ar) {
	case "9:16":
		return 1080, 1920
	case "1:1":
		return 1080, 1080
	case "4:5":
		return 1080, 1350
	case "4:3":
		return 1440, 1080
	default:
		return 1920, 1080
	}
}

func (s *Service) scanDirOneLevel(ctx context.Context, dir string) ([]string, error) {
	anchoredDir, err := s.anchorPath(ctx, dir)
	if err != nil {
		return nil, err
	}
	entries, err := os.ReadDir(anchoredDir)
	if err != nil {
		return nil, apperr.Validation(fmt.Sprintf("cannot read directory %s", filepath.Base(anchoredDir)))
	}
	var out []string
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		full := filepath.Join(anchoredDir, e.Name())
		if !isSupportedImportFile(full) {
			continue
		}
		if err := s.checkFile(ctx, full, false); err != nil {
			continue
		}
		out = append(out, full)
	}
	slices.Sort(out)
	return out, nil
}

func isSupportedImportFile(path string) bool {
	return mediautil.IsSupportedVideoExt(path) || mediautil.IsSupportedAudioExt(path) || mediautil.IsSupportedImageExt(path)
}

func detectMediaClipKind(path string) domaineditor.ClipKind {
	switch {
	case mediautil.IsSupportedVideoExt(path):
		return domaineditor.ClipVideo
	case mediautil.IsSupportedAudioExt(path):
		return domaineditor.ClipAudio
	default:
		return domaineditor.ClipImage
	}
}

func preserveMediaCacheFields(dst *domaineditor.ProjectDocument, curBin []domaineditor.MediaItem) {
	byID := make(map[string]domaineditor.MediaItem, len(curBin))
	for _, it := range curBin {
		byID[it.ID] = it
	}
	seenDst := make(map[string]bool, len(dst.MediaBin))
	for i := range dst.MediaBin {
		seenDst[dst.MediaBin[i].ID] = true
		cur, ok := byID[dst.MediaBin[i].ID]
		if !ok {
			continue
		}
		if cur.WaveformPath != "" {
			dst.MediaBin[i].WaveformPath = cur.WaveformPath
		}
		if cur.FilmstripPath != "" {
			dst.MediaBin[i].FilmstripPath = cur.FilmstripPath
			dst.MediaBin[i].FilmstripCols = cur.FilmstripCols
			dst.MediaBin[i].FilmstripRows = cur.FilmstripRows
			dst.MediaBin[i].FilmstripFrameW = cur.FilmstripFrameW
			dst.MediaBin[i].FilmstripFrameH = cur.FilmstripFrameH
		}
		if cur.ProxyPath != "" {
			dst.MediaBin[i].ProxyPath = cur.ProxyPath
		}
		if cur.BeatsPath != "" && dst.MediaBin[i].BeatsPath == "" {
			dst.MediaBin[i].BeatsPath = cur.BeatsPath
			dst.MediaBin[i].BeatsReady = cur.BeatsReady
			dst.MediaBin[i].BPM = cur.BPM
			dst.MediaBin[i].BeatCount = cur.BeatCount
		}
		if cur.TranscriptPath != "" && dst.MediaBin[i].TranscriptPath == "" {
			dst.MediaBin[i].TranscriptPath = cur.TranscriptPath
			dst.MediaBin[i].TranscriptReady = cur.TranscriptReady
		}
	}
	for _, cur := range curBin {
		if !seenDst[cur.ID] {
			cloned := cur
			cloned.SceneTags = slices.Clone(cur.SceneTags)
			dst.MediaBin = append(dst.MediaBin, cloned)
			seenDst[cur.ID] = true
		}
	}
}

func diffChangedClipIDs(a, b domaineditor.ProjectDocument) []string {
	collect := func(doc domaineditor.ProjectDocument) map[string]string {
		m := map[string]string{}
		for _, tr := range doc.Tracks {
			for _, cl := range tr.Clips {
				raw, _ := json.Marshal(cl)
				m[cl.ID] = string(raw)
			}
		}
		return m
	}
	ma := collect(a)
	mb := collect(b)
	seen := map[string]bool{}
	var out []string
	for id, vb := range mb {
		if va, ok := ma[id]; !ok || va != vb {
			seen[id] = true
			out = append(out, id)
		}
	}
	for id := range ma {
		if _, ok := mb[id]; !ok && !seen[id] {
			out = append(out, id)
		}
	}
	slices.Sort(out)
	return out
}

func newEditorID(prefix string) string {
	var raw [6]byte
	_, _ = rand.Read(raw[:])
	return prefix + "-" + hex.EncodeToString(raw[:])
}

func urlQueryEscape(s string) string {
	// Keep alphanumeric, -, _, . unescaped; percent-encode everything else cleanly without importing net/url?
	// Actually importing net/url is standard; let's handle RFC3986 cleanly.
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		c := s[i]
		if (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '-' || c == '_' || c == '.' || c == '~' {
			b.WriteByte(c)
		} else {
			fmt.Fprintf(&b, "%%%02X", c)
		}
	}
	return b.String()
}

func maxInt64Editor(a, b int64) int64 {
	if a > b {
		return a
	}
	return b
}

func exportExtForFormat(format string) string {
	switch contracts.EditorExportFormat(strings.ToLower(strings.TrimSpace(format))) {
	case contracts.EditorFormatWebMVP9:
		return ".webm"
	case contracts.EditorFormatMOVProRes:
		return ".mov"
	case contracts.EditorFormatAudioMP3:
		return ".mp3"
	case contracts.EditorFormatAudioWAV:
		return ".wav"
	default:
		return ".mp4"
	}
}

func exportMediaMeta(format, outPath string) (kind, mimeType string) {
	ext := strings.ToLower(filepath.Ext(strings.TrimSpace(outPath)))
	switch {
	case ext == ".mp3" || strings.EqualFold(strings.TrimSpace(format), string(contracts.EditorFormatAudioMP3)):
		return "audio", "audio/mpeg"
	case ext == ".wav" || strings.EqualFold(strings.TrimSpace(format), string(contracts.EditorFormatAudioWAV)):
		return "audio", "audio/wav"
	case ext == ".webm" || strings.EqualFold(strings.TrimSpace(format), string(contracts.EditorFormatWebMVP9)):
		return "video", "video/webm"
	case ext == ".mov" || strings.EqualFold(strings.TrimSpace(format), string(contracts.EditorFormatMOVProRes)):
		return "video", "video/quicktime"
	default:
		return "video", "video/mp4"
	}
}
