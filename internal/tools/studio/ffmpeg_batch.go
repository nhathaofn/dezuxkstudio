package studio

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"app/internal/config"
	"app/internal/fsutil"
	"app/internal/runner"
)

const (
	// maxDirectFFmpegClips caps input count per FFmpeg process to bound simultaneous decoders.
	maxDirectFFmpegClips = 24

	// maxFFmpegArgvBytes stays safely under Windows' 32,767-char CreateProcessW command line limit.
	maxFFmpegArgvBytes = 16 * 1024
)

func ffmpegArgvBytes(args []string) int {
	total := 0
	for _, a := range args {
		total += len(a) + 1
	}
	return total
}

func needsFFmpegBatching(args []string, clipCount int) bool {
	return clipCount > maxDirectFFmpegClips || ffmpegArgvBytes(args) > maxFFmpegArgvBytes
}

func writeFFmpegConcatList(listPath string, segPaths []string) error {
	var b strings.Builder
	for _, p := range segPaths {
		slashed := filepath.ToSlash(p)
		escaped := strings.ReplaceAll(slashed, "'", `'\''`)
		fmt.Fprintf(&b, "file '%s'\n", escaped)
	}
	if err := fsutil.WriteFileAtomic(listPath, []byte(b.String()), 0o600); err != nil {
		return ioUnavailableErr("Failed to write FFmpeg concat segment list", err)
	}
	return nil
}

func runConcatBatch(
	ctx context.Context,
	ffmpegExe, outDir string,
	clips []manifestClip,
	hasAudio []bool,
	narrationPath string,
	width, height, fps int,
	cfg config.StudioConfig,
	totalDurSec float64,
	tmpOut string,
) error {
	cfg = withStudioDefaults(cfg)
	directArgs := buildFFmpegConcatArgs(clips, hasAudio, narrationPath, width, height, fps, cfg, tmpOut)
	if !needsFFmpegBatching(directArgs, len(clips)) {
		runCtx, cancel := context.WithTimeout(ctx, cfg.FFmpegTimeout)
		defer cancel()
		runOpts := runner.FFmpegPipeProgressOptions(ctx, int64(totalDurSec*microsecondsPerSecond), "studio.progress.concat_render", "Rendering assembled video")
		res, err := runner.RunWithOptions(runCtx, ffmpegExe, directArgs, runOpts)
		if err != nil || res == nil || res.ExitCode != 0 {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			return ioUnavailableErr("FFmpeg video assembly failed", err)
		}
		return nil
	}

	var segPaths []string
	var listPath string
	defer func() {
		for _, p := range segPaths {
			_ = os.Remove(p)
		}
		if listPath != "" {
			_ = os.Remove(listPath)
		}
	}()

	chunkSize := maxDirectFFmpegClips
	for start := 0; start < len(clips); {
		if err := ctx.Err(); err != nil {
			return err
		}
		end := min(len(clips), start+chunkSize)
		segOut, terr := createTempMediaFile(outDir, ".tmp-cseg-", ".mp4")
		if terr != nil {
			return terr
		}
		segPaths = append(segPaths, segOut)

		var chunkArgs []string
		for {
			chunkArgs = buildFFmpegConcatArgs(clips[start:end], hasAudio[start:end], "", width, height, fps, cfg, segOut)
			if end-start <= 1 || ffmpegArgvBytes(chunkArgs) <= maxFFmpegArgvBytes {
				break
			}
			end = start + max(1, (end-start)/2)
		}

		var chunkDur float64
		for _, c := range clips[start:end] {
			chunkDur += c.DurationSec
		}
		runCtx, cancel := context.WithTimeout(ctx, cfg.FFmpegTimeout)
		runOpts := runner.FFmpegPipeProgressOptions(ctx, int64(chunkDur*microsecondsPerSecond), "studio.progress.concat_render", "Rendering intermediate video segment")
		res, err := runner.RunWithOptions(runCtx, ffmpegExe, chunkArgs, runOpts)
		cancel()
		if err != nil || res == nil || res.ExitCode != 0 {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			return ioUnavailableErr("FFmpeg batched video concat segment failed", err)
		}
		start = end
	}

	var terr error
	listPath, terr = createTempMediaFile(outDir, ".tmp-clist-", ".txt")
	if terr != nil {
		return terr
	}
	if err := writeFFmpegConcatList(listPath, segPaths); err != nil {
		return err
	}

	var finalArgs []string
	if narrationPath != "" {
		fc := fmt.Sprintf("[0:a]aformat=sample_rates=%d:channel_layouts=stereo,asetpts=PTS-STARTPTS[acat];[1:a]aformat=sample_rates=%d:channel_layouts=stereo,asetpts=PTS-STARTPTS[anar];[acat][anar]amix=inputs=2:duration=first:normalize=0[aout]",
			cfg.FFmpegAudioSampleRate, cfg.FFmpegAudioSampleRate)
		finalArgs = []string{
			"-y", "-hide_banner", "-progress", "pipe:1", "-nostats",
			"-f", "concat", "-safe", "0", "-i", listPath,
			"-i", narrationPath,
			"-filter_complex", fc,
			"-map", "0:v", "-c:v", "copy",
			"-map", "[aout]", "-c:a", cfg.FFmpegAudioCodec, "-b:a", cfg.FFmpegAudioBitrate,
			"-movflags", "+faststart", tmpOut,
		}
	} else {
		finalArgs = []string{
			"-y", "-hide_banner", "-progress", "pipe:1", "-nostats",
			"-f", "concat", "-safe", "0", "-i", listPath,
			"-c", "copy", "-movflags", "+faststart", tmpOut,
		}
	}

	runCtx, cancel := context.WithTimeout(ctx, cfg.FFmpegTimeout)
	defer cancel()
	runOpts := runner.FFmpegPipeProgressOptions(ctx, int64(totalDurSec*microsecondsPerSecond), "studio.progress.concat_render", "Finalizing assembled video")
	res, err := runner.RunWithOptions(runCtx, ffmpegExe, finalArgs, runOpts)
	if err != nil || res == nil || res.ExitCode != 0 {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return ioUnavailableErr("FFmpeg batched video concat finalize failed", err)
	}
	return nil
}
