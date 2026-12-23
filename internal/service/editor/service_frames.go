package editor

import (
	"app/internal/apperr"
	domaineditor "app/internal/domain/editor"
	"app/internal/progress"
	"app/internal/runner"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// ExtractFrame extracts a JPEG frame (at timeline TimeMs) or a 3x3 contact sheet for ClipID into the project cache.
func (s *Service) ExtractFrame(ctx context.Context, p ExtractFrameParams) (ExtractFrameResult, error) {
	ctx = s.withFileGuard(ctx)
	rec, err := s.repo.GetProject(ctx, strings.TrimSpace(p.ProjectID))
	if err != nil {
		return ExtractFrameResult{}, err
	}
	unlock, err := s.lockRecord(ctx, &rec)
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
