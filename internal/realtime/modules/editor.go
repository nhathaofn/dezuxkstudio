package modules

import (
	"context"
	"math"
	"strings"

	"app/internal/apperr"
	"app/internal/contracts"
	domaineditor "app/internal/domain/editor"
	"app/internal/engine"
	"app/internal/realtime"
	editorsvc "app/internal/service/editor"
)

// Editor exposes standalone Video Editor (/editor) actions over the WebSocket hub.
type Editor struct {
	Service *editorsvc.Service
	// FileGuard, when set (headless server mode), constrains local file reads and writes across all editor calls.
	FileGuard engine.FileGuard
}

// Register mounts every editor:* handler on r.
// Name identifies the module in the realtime hub.
func (m Editor) Name() string { return "editor" }

func (m Editor) Register(r *realtime.Registry) {
	guard := func(ctx context.Context) context.Context {
		return engine.WithFileGuard(ctx, m.FileGuard)
	}

	realtime.Handle(r, contracts.ActionEditorProjectList,
		func(ctx context.Context, _ *realtime.Request, _ contracts.Empty) (contracts.EditorProjectListResult, error) {
			recs, err := m.Service.ListProjects(guard(ctx))
			if err != nil {
				return contracts.EditorProjectListResult{}, err
			}
			return contracts.EditorProjectListResult{Projects: recs}, nil
		})

	realtime.Handle(r, contracts.ActionEditorProjectCreate,
		func(ctx context.Context, _ *realtime.Request, p contracts.EditorProjectCreatePayload) (contracts.EditorProjectSnapshot, error) {
			snap, err := m.Service.CreateProject(guard(ctx), editorsvc.CreateProjectParams{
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
		})

	realtime.Handle(r, contracts.ActionEditorProjectGet,
		func(ctx context.Context, _ *realtime.Request, p contracts.EditorIDPayload) (contracts.EditorProjectSnapshot, error) {
			snap, err := m.Service.GetProject(guard(ctx), p.ProjectID)
			if err != nil {
				return contracts.EditorProjectSnapshot{}, err
			}
			return snap.ToContract(), nil
		})

	realtime.Handle(r, contracts.ActionEditorProjectRename,
		func(ctx context.Context, _ *realtime.Request, p contracts.EditorProjectRenamePayload) (domaineditor.ProjectRecord, error) {
			return m.Service.RenameProject(guard(ctx), p.ProjectID, p.Title)
		})

	realtime.Handle(r, contracts.ActionEditorProjectDelete,
		func(ctx context.Context, _ *realtime.Request, p contracts.EditorIDPayload) (contracts.Empty, error) {
			if err := m.Service.DeleteProject(guard(ctx), p.ProjectID); err != nil {
				return contracts.Empty{}, err
			}
			return contracts.Empty{}, nil
		})

	realtime.Handle(r, contracts.ActionEditorOpenFromStudio,
		func(ctx context.Context, _ *realtime.Request, p contracts.EditorOpenFromStudioPayload) (contracts.EditorProjectSnapshot, error) {
			snap, err := m.Service.OpenFromStudioEpisode(guard(ctx), p.EpisodeID)
			if err != nil {
				return contracts.EditorProjectSnapshot{}, err
			}
			return snap.ToContract(), nil
		})

	realtime.Handle(r, contracts.ActionEditorApplyOps,
		func(ctx context.Context, req *realtime.Request, p contracts.EditorApplyOpsPayload) (contracts.EditorProjectSnapshot, error) {
			var excludeID string
			if p.SkipSelfEvent {
				excludeID = req.ClientID
			}
			snap, err := m.Service.ApplyOperations(guard(ctx), editorsvc.ApplyOpsParams{
				ExcludeClientID:  excludeID,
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
		})

	realtime.Handle(r, contracts.ActionEditorUndo,
		func(ctx context.Context, _ *realtime.Request, p contracts.EditorHistoryPayload) (contracts.EditorProjectSnapshot, error) {
			expectedRev, err := expectedRevisionInt(p.ExpectedRevision)
			if err != nil {
				return contracts.EditorProjectSnapshot{}, err
			}
			snap, err := m.Service.UndoWithRevision(guard(ctx), p.ProjectID, expectedRev, p.Origin)
			if err != nil {
				return contracts.EditorProjectSnapshot{}, err
			}
			return snap.ToContract(), nil
		})

	realtime.Handle(r, contracts.ActionEditorRedo,
		func(ctx context.Context, _ *realtime.Request, p contracts.EditorHistoryPayload) (contracts.EditorProjectSnapshot, error) {
			expectedRev, err := expectedRevisionInt(p.ExpectedRevision)
			if err != nil {
				return contracts.EditorProjectSnapshot{}, err
			}
			snap, err := m.Service.RedoWithRevision(guard(ctx), p.ProjectID, expectedRev, p.Origin)
			if err != nil {
				return contracts.EditorProjectSnapshot{}, err
			}
			return snap.ToContract(), nil
		})

	realtime.Handle(r, contracts.ActionEditorImportMedia,
		func(ctx context.Context, _ *realtime.Request, p contracts.EditorImportMediaPayload) (contracts.EditorImportMediaResult, error) {
			snap, added, err := m.Service.ImportMedia(guard(ctx), editorsvc.ImportMediaParams{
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
		})

	realtime.Handle(r, contracts.ActionEditorExport,
		func(ctx context.Context, _ *realtime.Request, p contracts.EditorExportPayload) (contracts.EditorExportOutput, error) {
			return m.Service.ExportProject(guard(ctx), editorsvc.ExportProjectParams{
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
		})

	realtime.Handle(r, contracts.ActionEditorEncoders,
		func(ctx context.Context, _ *realtime.Request, _ contracts.Empty) (contracts.EditorEncodersResult, error) {
			return contracts.EditorEncodersResult{
				Encoders: editorsvc.EncodersToContract(m.Service.DetectEncoders(guard(ctx))),
			}, nil
		})

	realtime.Handle(r, contracts.ActionEditorSignCacheURL,
		func(ctx context.Context, _ *realtime.Request, p contracts.EditorSignCacheURLPayload) (contracts.EditorSignCacheURLResult, error) {
			pid := strings.TrimSpace(p.ProjectID)
			file := strings.TrimSpace(p.File)
			if pid == "" || strings.Contains(pid, ":") || strings.Contains(pid, "..") ||
				file == "" || strings.Contains(file, "..") {
				return contracts.EditorSignCacheURLResult{}, apperr.Validation("invalid editor cache reference")
			}
			u, err := m.Service.SignProjectCacheURL(guard(ctx), pid, editorsvc.CacheKind(p.Kind), file)
			if err != nil {
				return contracts.EditorSignCacheURLResult{}, err
			}
			return contracts.EditorSignCacheURLResult{URL: u}, nil
		})

	realtime.Handle(r, contracts.ActionEditorImportLUT,
		func(ctx context.Context, _ *realtime.Request, p contracts.EditorImportLUTPayload) (contracts.EditorImportLUTResult, error) {
			return m.Service.ImportLUT(guard(ctx), p.ProjectID, p.FilePath)
		})

	realtime.Handle(r, contracts.ActionEditorAutoLevel,
		func(ctx context.Context, _ *realtime.Request, p contracts.EditorAutoLevelPayload) (contracts.EditorAutoLevelResult, error) {
			return m.Service.AutoLevelClips(guard(ctx), p)
		})

	realtime.Handle(r, contracts.ActionEditorAnalyzeMedia,
		func(ctx context.Context, _ *realtime.Request, p contracts.EditorAnalyzeMediaPayload) (contracts.EditorAnalyzeMediaResult, error) {
			return m.Service.AnalyzeMedia(guard(ctx), p)
		})

	realtime.Handle(r, contracts.ActionEditorGetAnalysis,
		func(ctx context.Context, _ *realtime.Request, p contracts.EditorGetAnalysisPayload) (contracts.EditorGetAnalysisResult, error) {
			return m.Service.GetProjectAnalysis(guard(ctx), p.ProjectID, p.MediaID)
		})

	realtime.Handle(r, contracts.ActionEditorSearchMedia,
		func(ctx context.Context, _ *realtime.Request, p contracts.EditorSearchMediaPayload) (contracts.EditorSearchMediaResult, error) {
			return m.Service.SearchProjectMedia(guard(ctx), p.ProjectID, p.Query)
		})

	realtime.Handle(r, contracts.ActionEditorCutToBeat,
		func(ctx context.Context, _ *realtime.Request, p contracts.EditorCutToBeatPayload) (contracts.EditorProjectSnapshot, error) {
			snap, err := m.Service.CutToBeat(guard(ctx), p)
			if err != nil {
				return contracts.EditorProjectSnapshot{}, err
			}
			return snap.ToContract(), nil
		})

	realtime.Handle(r, contracts.ActionEditorExtractFrame,
		func(ctx context.Context, _ *realtime.Request, p contracts.EditorExtractFramePayload) (contracts.EditorExtractFrameResult, error) {
			res, err := m.Service.ExtractFrame(guard(ctx), editorsvc.ExtractFrameParams{
				ProjectID:    p.ProjectID,
				TimeMs:       p.TimeMs,
				ClipID:       p.ClipID,
				ContactSheet: p.ContactSheet,
			})
			if err != nil {
				return contracts.EditorExtractFrameResult{}, err
			}
			return contracts.EditorExtractFrameResult{
				FilePath: res.FilePath,
				TimeMs:   res.TimeMs,
			}, nil
		})
}

func expectedRevisionInt(rev int64) (int, error) {
	if rev < 0 || rev > int64(math.MaxInt) {
		return 0, apperr.Validation("expected_revision is out of range")
	}
	return int(rev), nil
}
