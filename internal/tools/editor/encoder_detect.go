// Package editor provides workflow engine nodes and FFmpeg encoder detection for standalone /editor exports.
package editor

import (
	"context"
	"os"
	"strings"
	"sync"
	"time"

	"app/internal/config"
	"app/internal/runner"
)

// EncoderInfo describes one H.264 encoder candidate and whether the host FFmpeg build supports it.
type EncoderInfo struct {
	ID        string `json:"id"`
	Label     string `json:"label"`
	Hardware  bool   `json:"hardware"`
	Available bool   `json:"available"`
}

type encoderCacheKey struct {
	path        string
	modTimeUnix int64
	size        int64
}

var (
	encoderCacheMu sync.Mutex
	encoderCache   = map[encoderCacheKey][]EncoderInfo{}
)

func defaultEncoderProbeTimeout() time.Duration {
	return config.Default(config.ModeDesktop).Binaries.ProbeTimeout
}

// DetectEncoders probes ffmpeg -hide_banner -encoders and returns supported Windows GPU + libx264 CPU encoders.
// Results are cached per resolved ffmpeg binary path, modification time, and file size.
func DetectEncoders(ctx context.Context, ffmpegPath string) []EncoderInfo {
	return DetectEncodersWithTimeout(ctx, ffmpegPath, defaultEncoderProbeTimeout())
}

// DetectEncodersWithTimeout probes ffmpeg encoders bounded by timeout (falling back to config default when <= 0).
func DetectEncodersWithTimeout(ctx context.Context, ffmpegPath string, timeout time.Duration) []EncoderInfo {
	key := strings.TrimSpace(ffmpegPath)
	var (
		cacheKey  encoderCacheKey
		cacheable bool
	)
	if key != "" {
		if info, err := os.Stat(key); err == nil && !info.IsDir() {
			cacheKey = encoderCacheKey{
				path:        key,
				modTimeUnix: info.ModTime().UnixNano(),
				size:        info.Size(),
			}
			cacheable = true
			encoderCacheMu.Lock()
			if cached, ok := encoderCache[cacheKey]; ok {
				out := make([]EncoderInfo, len(cached))
				copy(out, cached)
				encoderCacheMu.Unlock()
				return out
			}
			encoderCacheMu.Unlock()
		}
	}

	if timeout <= 0 {
		timeout = defaultEncoderProbeTimeout()
	}
	probeCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	var stdout string
	if key != "" {
		res, err := runner.RunWithOptions(probeCtx, key, []string{"-hide_banner", "-encoders"}, runner.RunOptions{})
		if err == nil && res != nil {
			stdout = res.Stdout
		} else if res != nil && res.Stdout != "" {
			stdout = res.Stdout
		}
	}

	infos := ParseEncodersOutput(stdout)
	if cacheable {
		encoderCacheMu.Lock()
		copied := make([]EncoderInfo, len(infos))
		copy(copied, infos)
		encoderCache[cacheKey] = copied
		encoderCacheMu.Unlock()
	}
	return infos
}

// ParseEncodersOutput parses `ffmpeg -hide_banner -encoders` output into canonical EncoderInfo items.
func ParseEncodersOutput(stdout string) []EncoderInfo {
	avail := map[string]bool{}
	for _, line := range strings.Split(stdout, "\n") {
		fields := strings.Fields(strings.TrimSpace(line))
		// Format: ` V.... h264_nvenc ...`
		if len(fields) >= 2 && strings.HasPrefix(fields[0], "V") {
			avail[fields[1]] = true
		}
	}

	candidates := []EncoderInfo{
		{ID: "h264_nvenc", Label: "NVIDIA NVENC (H.264)", Hardware: true, Available: avail["h264_nvenc"]},
		{ID: "h264_qsv", Label: "Intel Quick Sync (H.264)", Hardware: true, Available: avail["h264_qsv"]},
		{ID: "h264_amf", Label: "AMD AMF (H.264)", Hardware: true, Available: avail["h264_amf"]},
		// libx264 is always listed as CPU baseline fallback (if ffmpeg exists at all, or explicit selection).
		{ID: "libx264", Label: "CPU x264 (Software)", Hardware: false, Available: avail["libx264"] || strings.TrimSpace(stdout) == ""},
	}
	return candidates
}

// ResolveEncoder picks the effective H.264 encoder given the user preference (`auto` or explicit ID)
// and detected host capabilities.
func ResolveEncoder(requested string, detected []EncoderInfo) (encoderID string, isHardware bool) {
	req := strings.ToLower(strings.TrimSpace(requested))
	if req != "" && req != "auto" {
		for _, info := range detected {
			if info.ID == req {
				return info.ID, info.Hardware
			}
		}
		switch req {
		case "h264_nvenc", "h264_qsv", "h264_amf":
			return req, true
		default:
			return "libx264", false
		}
	}
	for _, info := range detected {
		if info.Hardware && info.Available {
			return info.ID, true
		}
	}
	return "libx264", false
}

// ResolveEncoderArgs builds H.264 video encoding flags for the chosen encoder and quality preset.
func ResolveEncoderArgs(encoder, quality string, cfg config.StudioConfig) (string, []string) {
	q := strings.ToLower(strings.TrimSpace(quality))
	if q == "" {
		q = "balanced"
	}
	pixFmt := strings.TrimSpace(cfg.FFmpegPixelFormat)
	if pixFmt == "" {
		pixFmt = "yuv420p"
	}

	enc := strings.ToLower(strings.TrimSpace(encoder))
	switch enc {
	case "h264_nvenc":
		preset, cq := "p4", "21"
		switch q {
		case "fast":
			preset, cq = "p2", "24"
		case "high":
			preset, cq = "p6", "18"
		}
		return enc, []string{
			"-c:v", "h264_nvenc",
			"-preset", preset,
			"-rc", "vbr",
			"-cq", cq,
			"-b:v", "0",
			"-pix_fmt", pixFmt,
			"-movflags", "+faststart",
		}
	case "h264_qsv":
		preset, gq := "medium", "21"
		switch q {
		case "fast":
			preset, gq = "veryfast", "24"
		case "high":
			preset, gq = "veryslow", "18"
		}
		return enc, []string{
			"-c:v", "h264_qsv",
			"-preset", preset,
			"-global_quality", gq,
			"-pix_fmt", pixFmt,
			"-movflags", "+faststart",
		}
	case "h264_amf":
		qual, qp := "balanced", "21"
		switch q {
		case "fast":
			qual, qp = "speed", "24"
		case "high":
			qual, qp = "quality", "18"
		}
		return enc, []string{
			"-c:v", "h264_amf",
			"-quality", qual,
			"-rc", "cqp",
			"-qp_i", qp,
			"-qp_p", qp,
			"-pix_fmt", pixFmt,
			"-movflags", "+faststart",
		}
	default:
		preset := strings.TrimSpace(cfg.FFmpegPreset)
		if preset == "" {
			preset = "medium"
		}
		crf := "20"
		switch q {
		case "fast":
			preset, crf = "veryfast", "23"
		case "balanced":
			crf = "20"
		case "high":
			preset, crf = "slow", "17"
		}
		return "libx264", []string{
			"-c:v", "libx264",
			"-preset", preset,
			"-crf", crf,
			"-pix_fmt", pixFmt,
			"-movflags", "+faststart",
		}
	}
}
