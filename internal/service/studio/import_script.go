package studio

import (
	"context"
	"encoding/base64"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"app/internal/apperr"
	"app/internal/contracts"
	"app/internal/docparse"
	"app/internal/engine"
)

const (
	maxScriptUploadBytes = 32 << 20 // 32 MiB bounded script/document import limit
	scriptPreviewRunes   = 600
)

// ImportScriptFile extracts clean UTF-8 screenplay text from a local file or base64-uploaded file
// (.txt, .md, .srt, .vtt, .fountain, .docx, .odt, .rtf, .pdf) using internal/docparse,
// and optionally saves it directly to an episode's raw_screenplay.txt.
func (s *Service) ImportScriptFile(ctx context.Context, p contracts.StudioImportScriptFilePayload) (contracts.StudioImportScriptFileResult, error) {
	if err := p.Validate(); err != nil {
		return contracts.StudioImportScriptFileResult{}, err
	}

	var (
		fileName   string
		targetPath string
		cleanup    func()
	)

	if strings.TrimSpace(p.DataBase64) != "" {
		rawB64 := strings.TrimSpace(p.DataBase64)
		if idx := strings.Index(rawB64, ","); idx >= 0 && strings.HasPrefix(strings.ToLower(rawB64[:idx]), "data:") {
			rawB64 = rawB64[idx+1:]
		}
		if base64.StdEncoding.DecodedLen(len(rawB64)) > maxScriptUploadBytes+1024 {
			return contracts.StudioImportScriptFileResult{}, apperr.Validation("Script file exceeds maximum allowed size (32 MiB)").
				WithMsg("errors.studio.script_file_too_large", nil)
		}
		data, err := base64.StdEncoding.DecodeString(rawB64)
		if err != nil {
			return contracts.StudioImportScriptFileResult{}, apperr.Validation("Invalid base64 script file payload").
				WithMsg("errors.studio.invalid_script_file", nil)
		}
		if len(data) > maxScriptUploadBytes {
			return contracts.StudioImportScriptFileResult{}, apperr.Validation("Script file exceeds maximum allowed size (32 MiB)").
				WithMsg("errors.studio.script_file_too_large", nil)
		}
		fileName = filepath.Base(strings.TrimSpace(p.FileName))
		ext := strings.ToLower(filepath.Ext(fileName))
		tmpFile, err := os.CreateTemp("", "dezuxk-script-*"+ext)
		if err != nil {
			return contracts.StudioImportScriptFileResult{}, apperr.Wrap(apperr.CodeUnavailable, "Failed to stage uploaded script file", err).
				WithMsg("errors.studio.io_failed", nil)
		}
		tmpPath := tmpFile.Name()
		cleanup = func() { _ = os.Remove(tmpPath) }
		if _, werr := tmpFile.Write(data); werr != nil {
			_ = tmpFile.Close()
			cleanup()
			return contracts.StudioImportScriptFileResult{}, apperr.Wrap(apperr.CodeUnavailable, "Failed to write staged script file", werr).
				WithMsg("errors.studio.io_failed", nil)
		}
		_ = tmpFile.Close()
		targetPath = tmpPath
	} else {
		clean := filepath.Clean(strings.TrimSpace(p.FilePath))
		if err := engine.CheckFile(ctx, clean, false); err != nil {
			return contracts.StudioImportScriptFileResult{}, err
		}
		targetPath = clean
		fileName = filepath.Base(clean)
		if strings.TrimSpace(p.FileName) != "" {
			fileName = filepath.Base(strings.TrimSpace(p.FileName))
		}
	}
	if cleanup != nil {
		defer cleanup()
	}

	format, text, truncated, err := extractScriptFileText(ctx, targetPath)
	if err != nil {
		return contracts.StudioImportScriptFileResult{}, apperr.Validation(fmt.Sprintf("Failed to parse script file %q: %v", fileName, err)).
			WithMsg("errors.studio.script_parse_failed", map[string]any{"file": fileName})
	}
	text = strings.TrimPrefix(text, "\uFEFF")
	chars := utf8.RuneCountInString(text)
	preview := truncateScriptPreview(text, scriptPreviewRunes)

	res := contracts.StudioImportScriptFileResult{
		FileName:  fileName,
		Format:    format,
		Text:      text,
		Chars:     chars,
		Preview:   preview,
		Truncated: truncated,
	}

	epID := strings.TrimSpace(p.EpisodeID)
	shouldSave := epID != "" && (p.SaveToEpisode == nil || *p.SaveToEpisode)
	if shouldSave {
		if s.repo == nil {
			return contracts.StudioImportScriptFileResult{}, apperr.Unavailable("studio repository is unavailable").
				WithMsg("errors.studio.service_unavailable", nil)
		}
		savedEp, serr := s.SaveScript(ctx, contracts.StudioEpisodeSaveScriptPayload{
			EpisodeID: epID,
			RawScript: &text,
		})
		if serr != nil {
			return contracts.StudioImportScriptFileResult{}, serr
		}
		res.Saved = true
		res.Episode = &savedEp
	}
	return res, nil
}

func extractScriptFileText(ctx context.Context, path string) (format, text string, truncated bool, err error) {
	ext := strings.ToLower(filepath.Ext(path))
	switch ext {
	case ".docx", ".odt", ".rtf", ".pdf":
		return docparse.ExtractTextBoundedContext(ctx, path, docparse.MaxDocumentRunes)
	case ".txt", ".md", ".markdown", ".srt", ".vtt", ".fountain", "":
		info, serr := os.Stat(path)
		if serr != nil {
			return "", "", false, serr
		}
		if info.IsDir() {
			return "", "", false, fmt.Errorf("target path is a folder")
		}
		if info.Size() > maxScriptUploadBytes {
			return "", "", false, fmt.Errorf("file exceeds maximum readable size")
		}
		data, rerr := os.ReadFile(path)
		if rerr != nil {
			return "", "", false, rerr
		}
		str := strings.ReplaceAll(strings.ReplaceAll(string(data), "\r\n", "\n"), "\r", "\n")
		runes := []rune(str)
		if len(runes) > docparse.MaxDocumentRunes {
			str = string(runes[:docparse.MaxDocumentRunes])
			truncated = true
		}
		fmtName := strings.TrimPrefix(ext, ".")
		if fmtName == "" {
			fmtName = "txt"
		}
		return fmtName, str, truncated, nil
	default:
		return "", "", false, fmt.Errorf("unsupported script file extension %q", ext)
	}
}

func truncateScriptPreview(s string, maxRunes int) string {
	trimmed := strings.TrimSpace(s)
	runes := []rune(trimmed)
	if len(runes) <= maxRunes {
		return trimmed
	}
	return strings.TrimSpace(string(runes[:maxRunes])) + "…"
}
