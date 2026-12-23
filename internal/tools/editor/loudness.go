package editor

import (
	"context"
	"fmt"
	"math"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"app/internal/apperr"
	"app/internal/config"
	"app/internal/runner"
)

var reEbur128Integrated = regexp.MustCompile(`(?m)^\s*I:\s*(-?\d+(?:\.\d+)?)\s*LUFS\b`)

// ParseEbur128SummaryLUFS extracts the Summary Integrated loudness (I:) from FFmpeg ebur128 stderr output.
func ParseEbur128SummaryLUFS(stderr string) (float64, bool) {
	matches := reEbur128Integrated.FindAllStringSubmatch(stderr, -1)
	if len(matches) == 0 {
		return 0, false
	}
	raw := matches[len(matches)-1][1]
	val, err := strconv.ParseFloat(raw, 64)
	if err != nil || math.IsNaN(val) || math.IsInf(val, 0) {
		return 0, false
	}
	return val, true
}

// MeasureClipLoudnessLUFS invokes FFmpeg with ebur128 over the trimmed clip source span and returns integrated LUFS.
func MeasureClipLoudnessLUFS(ctx context.Context, ffmpegPath, mediaPath string, srcStartMs, durMs int64) (float64, error) {
	return MeasureClipLoudnessLUFSWithConfig(ctx, ffmpegPath, mediaPath, srcStartMs, durMs, config.EditorConfig{})
}

// MeasureClipLoudnessLUFSWithConfig invokes FFmpeg ebur128 using timeout settings derived from EditorConfig.
func MeasureClipLoudnessLUFSWithConfig(ctx context.Context, ffmpegPath, mediaPath string, srcStartMs, durMs int64, editorCfg config.EditorConfig) (float64, error) {
	if strings.TrimSpace(ffmpegPath) == "" {
		return 0, apperr.Unavailable("ffmpeg binary is not installed").WithMsg("errors.studio.ffmpeg_missing", nil)
	}
	var args []string
	if srcStartMs > 0 {
		args = append(args, "-ss", fmtSec(float64(srcStartMs)/1000.0))
	}
	if durMs > 0 {
		args = append(args, "-t", fmtSec(float64(durMs)/1000.0))
	}
	args = append(args,
		"-i", mediaPath,
		"-vn",
		"-af", "ebur128=framelog=quiet",
		"-f", "null", "-",
	)

	timeout := config.ResolveEditorConfig(editorCfg).FilmstripTimeout
	runCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	res, err := runner.RunWithOptions(runCtx, ffmpegPath, args, runner.RunOptions{})
	if err != nil {
		return 0, apperr.Wrap(apperr.CodeInternal, fmt.Sprintf("ebur128 loudness probe failed for %s", filepath.Base(mediaPath)), err)
	}
	lufs, ok := ParseEbur128SummaryLUFS(res.Stderr)
	if !ok {
		return -70.0, nil
	}
	return lufs, nil
}
