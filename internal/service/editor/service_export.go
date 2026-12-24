package editor

import (
	"app/internal/apperr"
	"app/internal/contracts"
	"app/internal/service/media"
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"time"
)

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

	unlock, err := s.lockRecord(ctx, &rec)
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

	var linkedEpisodeID string
	var exportedAt int64
	if unlock, lErr := s.lockProject(ctx, rec.ID); lErr == nil {
		defer unlock()
		freshRec, gErr := s.repo.GetProject(ctx, rec.ID)
		if gErr == nil {
			exportedAt = time.Now().UnixMilli()
			freshRec.LastExportPath = out.OutputPath
			freshRec.LastExportAssetID = assetID
			freshRec.UpdatedAt = exportedAt
			linkedEpisodeID = strings.TrimSpace(freshRec.StudioEpisodeID)
			if _, uErr := s.repo.UpsertProject(ctx, freshRec); uErr != nil && s.log != nil {
				s.log.WarnContext(ctx, "editor: failed to update last_export metadata", "project_id", rec.ID, "error", uErr)
			}
		} else if s.log != nil {
			s.log.WarnContext(ctx, "editor: failed to re-fetch project after export", "project_id", rec.ID, "error", gErr)
		}
	} else if s.log != nil {
		s.log.WarnContext(ctx, "editor: failed to lock project after export", "project_id", rec.ID, "error", lErr)
	}
	if linkedEpisodeID != "" && s.onStudioExport != nil {
		if sErr := s.onStudioExport(ctx, linkedEpisodeID, out.OutputPath, assetID, "editor_export", exportedAt); sErr != nil && s.log != nil {
			s.log.WarnContext(ctx, "editor: failed to sync final export back to studio episode", "episode_id", linkedEpisodeID, "error", sErr)
		}
	}
	return out, nil
}
