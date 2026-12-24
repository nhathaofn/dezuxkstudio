package editor

import (
	"app/internal/apperr"
	"app/internal/config"
	"app/internal/contracts"
	domainbinaries "app/internal/domain/binaries"
	domaineditor "app/internal/domain/editor"
	"app/internal/engine"
	"app/internal/fsutil"
	"app/internal/lookup"
	"app/internal/progress"
	"app/internal/security"
	"app/internal/service/media"
	editortools "app/internal/tools/editor"
	"app/internal/tools/mediautil"
	"bytes"
	"cmp"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"time"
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
	Repo           domaineditor.Repository
	WorkspaceDir   string
	EditorDir      string
	ToolsDir       string
	StudioConfig   config.StudioConfig
	EditorConfig   config.EditorConfig
	Studio         StudioEpisodeSource
	OnStudioExport func(ctx context.Context, episodeID, videoPath, assetID, source string, exportedAt int64) error
	Workflow       WorkflowRunner
	Media          MediaLibrary
	MediaGen       editortools.MediaGenerator
	Binaries       BinaryResolver
	Signer         *security.TicketSigner
	Emitter        EventEmitter
	FileGuard      engine.FileGuard
	Logger         *slog.Logger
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
	Previous        *domaineditor.ProjectDocument `json:"-"`
	ExcludeClientID string                        `json:"-"`
	ProjectID       string                        `json:"project_id"`
	Revision        int                           `json:"revision"`
	Origin          domaineditor.EditOrigin       `json:"origin"`
	Label           string                        `json:"label"`
	AffectedClipIDs []string                      `json:"affected_clip_ids"`
	CanUndo         bool                          `json:"can_undo"`
	CanRedo         bool                          `json:"can_redo"`
	UndoLabel       string                        `json:"undo_label,omitempty"`
	RedoLabel       string                        `json:"redo_label,omitempty"`
	Document        domaineditor.ProjectDocument  `json:"document"`
	Record          domaineditor.ProjectRecord    `json:"record"`
	CacheURLs       map[string]SignedCacheURLs    `json:"cache_urls,omitempty"`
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
	ExcludeClientID  string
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

// Service manages standalone /editor projects, bounded server-side undo history, cache pipeline, and exports.
type Service struct {
	repo           domaineditor.Repository
	studio         StudioEpisodeSource
	onStudioExport func(ctx context.Context, episodeID, videoPath, assetID, source string, exportedAt int64) error
	workflow       WorkflowRunner
	media          MediaLibrary
	mediaGen       editortools.MediaGenerator
	binaries       BinaryResolver
	signer         *security.TicketSigner
	emitter        EventEmitter
	studioCfg      config.StudioConfig
	editorCfg      config.EditorConfig
	log            *slog.Logger

	dirMu        sync.RWMutex
	workspaceDir string
	editorDir    string
	toolsDir     string

	guardMu   sync.RWMutex
	fileGuard engine.FileGuard

	locksMu      sync.Mutex
	projectLocks map[string]chan struct{}
	projectUsers map[string]int

	histMu      sync.Mutex
	history     map[string]*projectHistory
	documents   documentCache
	checkpoints checkpointQueue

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
		repo:           o.Repo,
		studio:         o.Studio,
		onStudioExport: o.OnStudioExport,
		workflow:       o.Workflow,
		media:          o.Media,
		mediaGen:       o.MediaGen,
		binaries:       o.Binaries,
		signer:         o.Signer,
		emitter:        o.Emitter,
		studioCfg:      config.ResolveStudioConfig(o.StudioConfig),
		editorCfg:      config.ResolveEditorConfig(o.EditorConfig),
		log:            o.Logger,
		workspaceDir:   workspaceDir,
		editorDir:      editorDir,
		toolsDir:       toolsDir,
		fileGuard:      o.FileGuard,
		projectLocks:   map[string]chan struct{}{},
		history:        map[string]*projectHistory{},
	}
	s.cachePool = newMediaCachePool(s)
	return s, nil
}

// Close shuts down background media cache workers cleanly.
func (s *Service) Close() {
	if s.cachePool != nil {
		s.cachePool.Close()
	}
	s.drainCheckpoints()
	s.documents.clear("")
	s.histMu.Lock()
	clear(s.history)
	s.histMu.Unlock()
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
	if s.projectUsers == nil {
		s.projectUsers = make(map[string]int)
	}
	s.projectUsers[id]++
	s.locksMu.Unlock()
	release := func() {
		s.locksMu.Lock()
		defer s.locksMu.Unlock()
		s.projectUsers[id]--
		if s.projectUsers[id] == 0 {
			delete(s.projectLocks, id)
			delete(s.projectUsers, id)
		}
	}
	select {
	case ch <- struct{}{}:
		return func() { <-ch; release() }, nil
	case <-ctx.Done():
		release()
		return nil, apperr.From(ctx.Err())
	}
}

// lockRecord refreshes fields that may have changed while waiting or probing media.
func (s *Service) lockRecord(ctx context.Context, rec *domaineditor.ProjectRecord) (func(), error) {
	unlock, err := s.lockProject(ctx, rec.ID)
	if err != nil {
		return nil, err
	}
	fresh, err := s.repo.GetProject(ctx, rec.ID)
	if err == nil && fresh.ID != rec.ID {
		err = domaineditor.ErrProjectNotFound(rec.ID)
	}
	if err == nil {
		err = s.restoreInterruptedDelete(ctx, fresh)
	}
	if err != nil {
		unlock()
		return nil, err
	}
	*rec = fresh
	return unlock, nil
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

	if err := s.writeGuardedProject(ctx, projRoot, doc); err != nil {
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

	// The record may have changed while waiting for the project lock.
	rec, err = s.repo.GetProject(ctx, rec.ID)
	if err != nil {
		return ProjectSnapshot{}, err
	}
	if err := s.restoreInterruptedDelete(ctx, rec); err != nil {
		return ProjectSnapshot{}, err
	}
	doc, err := s.loadDocument(ctx, rec.RootDir, rec, nil, &rec)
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
	resume, err := s.cachePool.pause(ctx, rec.ID)
	if err != nil {
		return err
	}
	defer resume()
	unlock, err := s.lockProject(ctx, rec.ID)
	if err != nil {
		return err
	}
	defer unlock()

	id := rec.ID
	rec, err = s.repo.GetProject(ctx, id)
	if err != nil {
		return err
	}
	if id != rec.ID || filepath.Base(id) != id {
		return domaineditor.ErrProjectNotFound(id)
	}
	editorRoot := s.getEditorDir()
	cleanRoot := filepath.Clean(rec.RootDir)
	if editorRoot == "" || !fsutil.IsSubpath(editorRoot, cleanRoot, false) {
		return apperr.New(apperr.CodeUnauthorized, "cannot delete project outside workspace editor directory")
	}
	if err := s.checkFile(ctx, cleanRoot, true); err != nil {
		return err
	}
	staged := cleanRoot + ".deleting-" + id
	if err := s.checkFile(ctx, staged, true); err != nil {
		return err
	}
	if err := s.restoreInterruptedDelete(ctx, rec); err != nil {
		return err
	}
	if err := os.Rename(cleanRoot, staged); err != nil {
		return apperr.Wrap(apperr.CodeInternal, "stage project deletion", err)
	}
	if err := s.repo.DeleteProject(ctx, id); err != nil {
		if restoreErr := os.Rename(staged, cleanRoot); restoreErr != nil {
			return fmt.Errorf("delete failed (%w), restore %s failed: %w", err, staged, restoreErr)
		}
		return err
	}
	q := &s.checkpoints
	q.mu.Lock()
	if job := q.pending[id]; job != nil {
		delete(q.pending, id)
		if job.timer.Stop() {
			q.wg.Done()
		}
	}
	q.mu.Unlock()
	s.clearHistory(rec.ID)
	s.documents.clear(cleanRoot)
	if err := os.RemoveAll(staged); err != nil {
		return apperr.Wrap(apperr.CodeInternal, "project deleted, staged files remain", err)
	}
	return nil
}

// A surviving index entry means deletion did not commit. Called under the project lock.
func (s *Service) restoreInterruptedDelete(ctx context.Context, rec domaineditor.ProjectRecord) error {
	root := filepath.Clean(rec.RootDir)
	if _, err := os.Lstat(root); !os.IsNotExist(err) {
		return err
	}
	if rec.ID == "" || filepath.Base(rec.ID) != rec.ID || !fsutil.IsSubpath(s.getEditorDir(), root, false) {
		return nil
	}
	staged := root + ".deleting-" + rec.ID
	if err := s.checkFile(ctx, staged, true); err != nil {
		return err
	}
	if err := s.checkFile(ctx, root, true); err != nil {
		return err
	}
	info, err := os.Lstat(staged)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return apperr.Validation("invalid staged project")
	}
	return os.Rename(staged, root)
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

	if err := s.writeGuardedProject(ctx, projRoot, doc); err != nil {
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
	unlock, err := s.lockRecord(ctx, &rec)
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
	if err := s.writeGuardedProject(ctx, rec.RootDir, doc); err != nil {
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

func (s *Service) sanitizeDocumentPaths(ctx context.Context, projectID string, doc *domaineditor.ProjectDocument, relBase string) bool {
	if doc == nil {
		return false
	}
	changed := false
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
			changed = true
			return "", false
		}
		if guardActive {
			if cErr := s.checkFile(ctx, anchored, false); cErr != nil {
				changed = true
				return "", false
			}
		}
		if anchored != raw {
			changed = true
		}
		return anchored, true
	}

	strippedMediaIDs := make(map[string]bool)
	keptBin := doc.MediaBin[:0]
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
	clear(doc.MediaBin[len(keptBin):])
	doc.MediaBin = keptBin

	for ti := range doc.Tracks {
		keptClips := doc.Tracks[ti].Clips[:0]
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
		clear(doc.Tracks[ti].Clips[len(keptClips):])
		doc.Tracks[ti].Clips = keptClips
	}
	return changed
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
	previous := make(map[string]*domaineditor.Clip)
	for _, tr := range a.Tracks {
		for i := range tr.Clips {
			cl := &tr.Clips[i]
			previous[cl.ID] = cl
		}
	}
	var out []string
	for _, tr := range b.Tracks {
		for i := range tr.Clips {
			cl := &tr.Clips[i]
			old := previous[cl.ID]
			delete(previous, cl.ID)
			if old != nil {
				if reflect.DeepEqual(old, cl) {
					continue
				}
				// Preserve wire equality for omitted fields, including empty slices.
				left, _ := json.Marshal(old)
				right, _ := json.Marshal(cl)
				if bytes.Equal(left, right) {
					continue
				}
			}
			out = append(out, cl.ID)
		}
	}
	for id := range previous {
		out = append(out, id)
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
	// Preserve the existing percent-encoded space in signed URLs.
	return strings.ReplaceAll(url.QueryEscape(s), "+", "%20")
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

func (s *Service) writeGuardedProject(ctx context.Context, root string, doc domaineditor.ProjectDocument) error {
	for _, name := range []string{projectFileName, journalName} {
		if err := s.checkFile(ctx, filepath.Join(root, name), true); err != nil {
			return err
		}
	}
	return writeProjectJSON(root, doc)
}
