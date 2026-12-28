package agent

import (
	"context"
	"encoding/base64"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"

	"app/internal/apperr"
	"app/internal/contracts"
	"app/internal/docparse"
	"app/internal/fsutil"
)

const (
	maxAgentAttachmentBytes   = 32 << 20 // 32 MiB max staged chat attachment
	attachmentPreviewMaxRunes = 600
)

// StageAttachment stages a file attached or dropped into the Agent Chat composer
// (.txt, .md, .srt, .vtt, .fountain, .docx, .odt, .rtf, .pdf, .png, .jpg, .jpeg, .webp)
// into a trusted workspace directory and returns its metadata and text preview.
func (s *Service) StageAttachment(ctx context.Context, p contracts.AgentStageAttachmentPayload) (contracts.AgentStageAttachmentResult, error) {
	if err := p.Validate(); err != nil {
		return contracts.AgentStageAttachmentResult{}, err
	}

	var (
		stagedPath string
		fileName   string
		sizeBytes  int64
	)

	if strings.TrimSpace(p.DataBase64) != "" {
		rawB64 := strings.TrimSpace(p.DataBase64)
		if idx := strings.Index(rawB64, ","); idx >= 0 && strings.HasPrefix(strings.ToLower(rawB64[:idx]), "data:") {
			rawB64 = rawB64[idx+1:]
		}
		if base64.StdEncoding.DecodedLen(len(rawB64)) > maxAgentAttachmentBytes+1024 {
			return contracts.AgentStageAttachmentResult{}, apperr.Validation("Attached file exceeds maximum size (32 MiB)").
				WithMsg("errors.agent.attachment_too_large", nil)
		}
		data, err := base64.StdEncoding.DecodeString(rawB64)
		if err != nil {
			return contracts.AgentStageAttachmentResult{}, apperr.Validation("Invalid base64 attachment payload")
		}
		if len(data) > maxAgentAttachmentBytes {
			return contracts.AgentStageAttachmentResult{}, apperr.Validation("Attached file exceeds maximum size (32 MiB)").
				WithMsg("errors.agent.attachment_too_large", nil)
		}

		origName := filepath.Base(strings.TrimSpace(p.FileName))
		ext := strings.ToLower(filepath.Ext(origName))
		if !isSupportedAttachmentExt(ext) {
			return contracts.AgentStageAttachmentResult{}, apperr.Validation(fmt.Sprintf("Unsupported attachment file type %q", ext)).
				WithMsg("errors.agent.attachment_unsupported", map[string]any{"ext": ext})
		}

		baseDir := s.getWorkspaceDir()
		if baseDir == "" {
			baseDir = s.stagingDir
		}
		if baseDir == "" {
			return contracts.AgentStageAttachmentResult{}, apperr.Unavailable("workspace directory is unavailable for staging attachments")
		}
		attachDir := filepath.Join(baseDir, "attachments")
		if err := os.MkdirAll(attachDir, 0o755); err != nil {
			return contracts.AgentStageAttachmentResult{}, apperr.Wrap(apperr.CodeUnavailable, "Failed to prepare attachments directory", err)
		}

		safeBase := sanitizeAttachmentFilename(origName)
		target := filepath.Join(attachDir, fmt.Sprintf("%d_%s", time.Now().UnixMilli(), safeBase))
		if err := fsutil.WriteFileAtomic(target, data, 0o644); err != nil {
			return contracts.AgentStageAttachmentResult{}, apperr.Wrap(apperr.CodeUnavailable, "Failed to write staged attachment", err)
		}
		stagedPath = target
		fileName = origName
		sizeBytes = int64(len(data))
	} else {
		rawPath := strings.TrimSpace(p.FilePath)
		resolved := filepath.Clean(rawPath)
		if s.policy != nil {
			var err error
			resolved, err = s.policy.ValidateRead(rawPath)
			if err != nil {
				return contracts.AgentStageAttachmentResult{}, err
			}
		}
		info, err := os.Stat(resolved)
		if err != nil {
			return contracts.AgentStageAttachmentResult{}, apperr.Wrap(apperr.CodeNotFound, "Attachment file not found", err)
		}
		if info.IsDir() {
			return contracts.AgentStageAttachmentResult{}, apperr.Validation("Attachment path must be a file, not a directory")
		}
		if info.Size() > maxAgentAttachmentBytes {
			return contracts.AgentStageAttachmentResult{}, apperr.Validation("Attached file exceeds maximum size (32 MiB)").
				WithMsg("errors.agent.attachment_too_large", nil)
		}
		ext := strings.ToLower(filepath.Ext(resolved))
		if !isSupportedAttachmentExt(ext) {
			return contracts.AgentStageAttachmentResult{}, apperr.Validation(fmt.Sprintf("Unsupported attachment file type %q", ext)).
				WithMsg("errors.agent.attachment_unsupported", map[string]any{"ext": ext})
		}
		stagedPath = resolved
		fileName = filepath.Base(resolved)
		if strings.TrimSpace(p.FileName) != "" {
			fileName = filepath.Base(strings.TrimSpace(p.FileName))
		}
		sizeBytes = info.Size()
	}

	ext := strings.ToLower(filepath.Ext(stagedPath))
	kind := classifyAttachmentKind(ext)
	format := strings.TrimPrefix(ext, ".")
	var chars int
	var preview string

	if kind == "script" || kind == "document" {
		switch ext {
		case ".docx", ".odt", ".rtf", ".pdf":
			if f, txt, _, err := docparse.ExtractTextBoundedContext(ctx, stagedPath, docparse.MaxDocumentRunes); err == nil {
				format = f
				chars = utf8.RuneCountInString(txt)
				preview = truncateAttachmentPreview(txt, attachmentPreviewMaxRunes)
			}
		default:
			if raw, err := os.ReadFile(stagedPath); err == nil {
				txt := strings.TrimPrefix(string(raw), "\uFEFF")
				chars = utf8.RuneCountInString(txt)
				preview = truncateAttachmentPreview(txt, attachmentPreviewMaxRunes)
			}
		}
	}

	return contracts.AgentStageAttachmentResult{
		Path:      stagedPath,
		Name:      fileName,
		Kind:      kind,
		Format:    format,
		SizeBytes: sizeBytes,
		Chars:     chars,
		Preview:   preview,
	}, nil
}

func isSupportedAttachmentExt(ext string) bool {
	switch strings.ToLower(ext) {
	case ".txt", ".md", ".markdown", ".srt", ".vtt", ".fountain",
		".docx", ".odt", ".rtf", ".pdf",
		".png", ".jpg", ".jpeg", ".webp":
		return true
	default:
		return false
	}
}

func classifyAttachmentKind(ext string) string {
	switch strings.ToLower(ext) {
	case ".png", ".jpg", ".jpeg", ".webp":
		return "image"
	case ".txt", ".md", ".markdown", ".srt", ".vtt", ".fountain", ".docx", ".odt", ".rtf", ".pdf":
		return "script"
	default:
		return "document"
	}
}

func sanitizeAttachmentFilename(name string) string {
	ext := filepath.Ext(name)
	stem := strings.TrimSuffix(name, ext)
	var b strings.Builder
	for _, r := range stem {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '_' {
			b.WriteRune(r)
		} else {
			b.WriteByte('_')
		}
	}
	cleaned := strings.Trim(b.String(), "_")
	if cleaned == "" {
		cleaned = "attachment"
	}
	if len(cleaned) > 64 {
		cleaned = cleaned[:64]
	}
	return cleaned + strings.ToLower(ext)
}

func truncateAttachmentPreview(s string, maxRunes int) string {
	trimmed := strings.TrimSpace(s)
	runes := []rune(trimmed)
	if len(runes) <= maxRunes {
		return trimmed
	}
	return strings.TrimSpace(string(runes[:maxRunes])) + "…"
}

func studioCheckpointPhaseForStage(stage string) string {
	switch strings.ToLower(strings.TrimSpace(stage)) {
	case "generate_assets", "generate_keyframes":
		return "checkpoint_1_visuals"
	case "generate_videos", "generate_tts", "tts_dub_mux", "lipsync":
		return "checkpoint_2_production"
	default:
		return ""
	}
}

func (s *Service) isStudioPhaseApproved(episodeID, phase string) bool {
	epID := strings.TrimSpace(episodeID)
	ph := strings.TrimSpace(phase)
	if epID == "" || ph == "" {
		return false
	}
	s.grantsMu.Lock()
	defer s.grantsMu.Unlock()
	if s.studioPhaseApprovals == nil {
		return false
	}
	return s.studioPhaseApprovals[epID+":"+ph]
}

func (s *Service) markStudioPhaseApproved(episodeID, phase string) {
	epID := strings.TrimSpace(episodeID)
	ph := strings.TrimSpace(phase)
	if epID == "" || ph == "" {
		return
	}
	s.grantsMu.Lock()
	defer s.grantsMu.Unlock()
	if s.studioPhaseApprovals == nil {
		s.studioPhaseApprovals = make(map[string]bool)
	}
	s.studioPhaseApprovals[epID+":"+ph] = true
}

// invalidateStudioPhaseApprovals revokes cached in-memory checkpoint grants for an episode
// whenever its script or storyboard content changes so stale cost approvals are never reused.
func (s *Service) invalidateStudioPhaseApprovals(episodeID string) {
	epID := strings.TrimSpace(episodeID)
	if epID == "" {
		return
	}
	prefix := epID + ":"
	s.grantsMu.Lock()
	defer s.grantsMu.Unlock()
	for k := range s.studioPhaseApprovals {
		if strings.HasPrefix(k, prefix) {
			delete(s.studioPhaseApprovals, k)
		}
	}
}

func (s *Service) clearStudioPhaseApprovals() {
	s.grantsMu.Lock()
	defer s.grantsMu.Unlock()
	clear(s.studioPhaseApprovals)
}
