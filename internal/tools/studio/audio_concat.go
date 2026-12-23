package studio

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"app/internal/apperr"
	"app/internal/config"
	domainbinaries "app/internal/domain/binaries"
	"app/internal/runner"
)

// AudioConcatItem describes one audio clip (or silent placeholder when Path == "") in sequential audio assembly.
type AudioConcatItem struct {
	Path              string
	TargetDurationSec float64
}

// ConcatAudioItems concatenates audio clips sequentially with optional inter-turn pauses and per-item target padding.
func ConcatAudioItems(
	ctx context.Context,
	binaries BinaryResolver,
	outDir string,
	items []AudioConcatItem,
	pauseMs int,
	prefix string,
	cfg config.StudioConfig,
) (string, error) {
	cfg = withStudioDefaults(cfg)
	if len(items) == 0 {
		return "", apperr.Validation("at least one audio item is required for concatenation")
	}
	cleanOutDir := filepath.Clean(strings.TrimSpace(outDir))
	if cleanOutDir == "" || !filepath.IsAbs(cleanOutDir) {
		return "", apperr.Validation("output_dir must be an absolute path")
	}
	if err := checkStudioFile(ctx, filepath.Join(cleanOutDir, ".write-check"), true); err != nil {
		return "", err
	}
	if err := os.MkdirAll(cleanOutDir, 0o750); err != nil {
		return "", ioUnavailableErr("Failed to create audio output directory", err)
	}

	if pauseMs < 0 {
		pauseMs = 0
	}
	if strings.TrimSpace(prefix) == "" {
		prefix = "tts_concat"
	}

	// Fast path: single non-empty item without pause or padding needed.
	if len(items) == 1 && strings.TrimSpace(items[0].Path) != "" && items[0].TargetDurationSec <= 0 {
		p := filepath.Clean(strings.TrimSpace(items[0].Path))
		if err := checkStudioFile(ctx, p, false); err != nil {
			return "", err
		}
		return p, nil
	}

	for i := range items {
		p := strings.TrimSpace(items[i].Path)
		if p != "" {
			clean := filepath.Clean(p)
			if err := checkStudioFile(ctx, clean, false); err != nil {
				return "", err
			}
			items[i].Path = clean
		} else if items[i].TargetDurationSec <= 0 {
			items[i].TargetDurationSec = float64(cfg.DefaultShotDurationSec)
		}
	}

	ffmpegExe, err := resolveBinary(ctx, binaries, domainbinaries.IDFFmpeg)
	if err != nil {
		return "", err
	}

	if len(items) <= maxDirectFFmpegClips {
		outPath := filepath.Join(cleanOutDir, uniqueExportFilename(prefix, ".wav"))
		if err := checkStudioFile(ctx, outPath, true); err != nil {
			return "", err
		}
		if err := runAudioConcatBatch(ctx, ffmpegExe, cleanOutDir, items, pauseMs, cfg, outPath); err != nil {
			return "", err
		}
		return outPath, nil
	}

	// Batch in bounded chunks so long multi-speaker/narration episodes never exceed argv limits.
	var batchPaths []string
	defer func() {
		for _, bp := range batchPaths {
			_ = os.Remove(bp)
		}
	}()
	for start := 0; start < len(items); start += maxDirectFFmpegClips {
		end := min(len(items), start+maxDirectFFmpegClips)
		tmpBatch, terr := createTempMediaFile(cleanOutDir, ".tmp-abatch-", ".wav")
		if terr != nil {
			return "", terr
		}
		batchPaths = append(batchPaths, tmpBatch)
		if err := runAudioConcatBatch(ctx, ffmpegExe, cleanOutDir, items[start:end], pauseMs, cfg, tmpBatch); err != nil {
			return "", err
		}
	}
	batchItems := make([]AudioConcatItem, len(batchPaths))
	for i, bp := range batchPaths {
		batchItems[i] = AudioConcatItem{Path: bp}
	}
	outPath := filepath.Join(cleanOutDir, uniqueExportFilename(prefix, ".wav"))
	if err := checkStudioFile(ctx, outPath, true); err != nil {
		return "", err
	}
	if err := runAudioConcatBatch(ctx, ffmpegExe, cleanOutDir, batchItems, pauseMs, cfg, outPath); err != nil {
		return "", err
	}
	return outPath, nil
}

func runAudioConcatBatch(
	ctx context.Context,
	ffmpegExe, outDir string,
	items []AudioConcatItem,
	pauseMs int,
	cfg config.StudioConfig,
	outPath string,
) error {
	args := []string{"-y", "-hide_banner", "-progress", "pipe:1", "-nostats"}
	var fc []string
	var concatInputs strings.Builder
	inputIdx := 0
	segCount := 0
	pauseSec := float64(pauseMs) / 1000.0

	for i, item := range items {
		segLbl := fmt.Sprintf("[aseg%d]", i)
		if item.Path != "" {
			args = append(args, "-i", item.Path)
			f := fmt.Sprintf("[%d:a]aformat=sample_rates=%d:channel_layouts=stereo,asetpts=PTS-STARTPTS", inputIdx, cfg.FFmpegAudioSampleRate)
			if item.TargetDurationSec > 0 {
				f += fmt.Sprintf(",apad=whole_dur=%.3f", item.TargetDurationSec)
			}
			f += segLbl
			fc = append(fc, f)
			inputIdx++
		} else {
			fc = append(fc, fmt.Sprintf("anullsrc=r=%d:cl=stereo,atrim=duration=%.3f%s", cfg.FFmpegAudioSampleRate, item.TargetDurationSec, segLbl))
		}
		concatInputs.WriteString(segLbl)
		segCount++

		if pauseMs > 0 && i < len(items)-1 {
			silLbl := fmt.Sprintf("[asil%d]", i)
			fc = append(fc, fmt.Sprintf("anullsrc=r=%d:cl=stereo,atrim=duration=%.3f%s", cfg.FFmpegAudioSampleRate, pauseSec, silLbl))
			concatInputs.WriteString(silLbl)
			segCount++
		}
	}

	fc = append(fc, fmt.Sprintf("%sconcat=n=%d:v=0:a=1[aout]", concatInputs.String(), segCount))

	tmpOut, err := createTempMediaFile(outDir, ".tmp-aconcat-", ".wav")
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(tmpOut) }()

	args = append(args,
		"-filter_complex", strings.Join(fc, ";"),
		"-map", "[aout]",
		"-c:a", "pcm_s16le",
		"-ar", strconv.Itoa(cfg.FFmpegAudioSampleRate),
		"-ac", "2",
		tmpOut,
	)

	runCtx, cancel := context.WithTimeout(ctx, cfg.FFmpegTimeout)
	defer cancel()
	res, err := runner.RunWithOptions(runCtx, ffmpegExe, args, runner.FFmpegPipeProgressOptions(ctx, 0, "studio.progress.tts_synthesize", "Concatenating shot audio"))
	if err != nil || res == nil || res.ExitCode != 0 {
		return ffmpegFailureErr(ctx, "FFmpeg audio concatenation failed", res, err)
	}
	return commitTempMediaFile(tmpOut, outPath)
}
