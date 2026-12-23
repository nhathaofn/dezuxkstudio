package editor

import (
	"cmp"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log/slog"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"app/internal/apperr"
	"app/internal/config"
	"app/internal/contracts"
	domainbinaries "app/internal/domain/binaries"
	domaineditor "app/internal/domain/editor"
	"app/internal/engine"
	"app/internal/fsutil"
	"app/internal/lookup"
	"app/internal/paths"
	"app/internal/progress"
	"app/internal/runner"
	"app/internal/service/media"
)

const (
	maxDirectFFmpegClips = 24
	defaultDuckDB        = -12.0
	defaultDuckThreshold = 0.03
	defaultAudioRateHz   = 48000
	defaultAudioBitrate  = "192k"
)

var (
	reSafeExportName = regexp.MustCompile(`[^a-zA-Z0-9._-]+`)
	reHexColor       = regexp.MustCompile(`^#?([0-9a-fA-F]{6}|[0-9a-fA-F]{8})$`)
)

// BinaryResolver resolves managed external tools such as ffmpeg.
type BinaryResolver interface {
	Resolve(ctx context.Context, id domainbinaries.BinaryID) (resolvedPath string, source domainbinaries.Source, customPath string, err error)
}

// MediaRegistrar registers exported video files in the asset library.
type MediaRegistrar interface {
	RegisterAsset(ctx context.Context, params media.RegisterAssetParams) (*contracts.MediaAssetItem, error)
}

// Options configures the standalone video editor export and analysis engine nodes.
type Options struct {
	Binaries          BinaryResolver
	Registrar         MediaRegistrar
	MediaGen          MediaGenerator
	ToolsDir          string
	StudioConfig      config.StudioConfig
	EditorConfig      config.EditorConfig
	MediaDir          string
	WorkspaceDir      string
	WorkspaceTreeFunc func() paths.WorkspaceTree
	Logger            *slog.Logger
}

// NewNodes returns all workflow nodes exported by the standalone video editor tools package.
func NewNodes(o Options) []engine.Node {
	return []engine.Node{NewExportNode(o), NewAnalyzeNode(o)}
}

// NewExportNode constructs tool.editor_export.
func NewExportNode(o Options) engine.Node {
	spec := engine.Spec{
		Type:        contracts.NodeTypeEditorExport,
		Provider:    "editor",
		Label:       "Export Video Editor Project",
		Description: "Renders a multi-track /editor timeline (video, audio, image, solid, text, freeze, reverse, gain dB, solo/mute, ducking, In/Out range) to MP4 using Windows GPU encoders with automatic libx264 fallback.",
		Inputs: []engine.Port{
			{Name: "project_json", Label: "Project Document JSON", Type: engine.PortText},
		},
		Outputs: []engine.Port{
			{Name: "video", Label: "Exported Video", Type: engine.PortVideo},
		},
		Params: []engine.Param{
			{Name: "output_dir", Label: "Output Directory", Kind: engine.ParamText, Role: engine.ParamRoleOutputDir},
			{Name: "output_name", Label: "Output Filename", Kind: engine.ParamText},
			{Name: "format", Label: "Output Format", Kind: engine.ParamSelect, Options: []string{"mp4_h264", "webm_vp9", "mov_prores", "audio_mp3", "audio_wav"}, Default: "mp4_h264"},
			{Name: "upscale", Label: "Upscale Target", Kind: engine.ParamSelect, Options: []string{"none", "1080p", "4k"}, Default: "none"},
			{Name: "encoder", Label: "Video Encoder", Kind: engine.ParamSelect, Options: []string{"auto", "h264_nvenc", "h264_qsv", "h264_amf", "libx264"}, Default: "auto"},
			{Name: "quality", Label: "Quality Preset", Kind: engine.ParamSelect, Options: []string{"fast", "balanced", "high"}, Default: "balanced"},
			{Name: "resolution", Label: "Resolution Override (WxH)", Kind: engine.ParamText},
			{Name: "fps", Label: "Frame Rate Override", Kind: engine.ParamText},
			{Name: "loudness_target", Label: "Loudness Target", Kind: engine.ParamSelect, Options: []string{"raw", "youtube", "podcast", "broadcast", "broadcast_us"}, Default: "raw"},
			{Name: "aspect_ratio", Label: "Aspect Ratio / Reframe", Kind: engine.ParamSelect, Options: []string{"source", "16:9", "9:16", "1:1", "4:5", "4:3"}, Default: "source"},
			{Name: "overwrite", Label: "Overwrite Existing File", Kind: engine.ParamToggle, Default: "false", Destructive: true},
		},
	}

	return engine.Typed[contracts.EditorExportInput, contracts.EditorExportOutput](spec, func(ctx context.Context, in contracts.EditorExportInput) (contracts.EditorExportOutput, error) {
		return runExport(ctx, o, in)
	})
}

type exportSettings struct {
	Width               int
	Height              int
	SeqWidth            int
	SeqHeight           int
	FPS                 float64
	Format              contracts.EditorExportFormat
	Ext                 string
	MIMEType            string
	IsAudioOnly         bool
	Upscale             contracts.EditorExportUpscale
	ApplyUpscaleSharpen bool
	EncoderReq          string
	Quality             string
	OutDir              string
	OutPath             string
	FileName            string
	Overwrite           bool
	RangeStart          int64
	RangeEnd            int64
	LoudnessLUFS        *float64
	ReframeX            float64
	ReframeY            float64
	NeedsReframe        bool
}

type timedWindow struct {
	StartMs  int64
	EndMs    int64
	Tracks   []domaineditor.Track
	Captions *domaineditor.CaptionTrack
}

type ffmpegRenderPlan struct {
	InputArgs    []string
	FilterScript string
	ASSContent   string
}

func runExport(ctx context.Context, o Options, in contracts.EditorExportInput) (contracts.EditorExportOutput, error) {
	if strings.TrimSpace(in.ProjectJSON) == "" {
		return contracts.EditorExportOutput{}, apperr.Validation("project_json is required").
			WithMsg("errors.editor.invalid_project_json", nil)
	}
	var doc domaineditor.ProjectDocument
	if err := json.Unmarshal([]byte(in.ProjectJSON), &doc); err != nil {
		return contracts.EditorExportOutput{}, apperr.Wrap(apperr.CodeValidation, "invalid project_json", err).
			WithMsg("errors.editor.invalid_project_json", nil)
	}

	studioCfg := config.ResolveStudioConfig(o.StudioConfig)
	editorCfg := config.ResolveEditorConfig(o.EditorConfig)
	maxDim := studioCfg.MaxVideoDimension
	if maxDim < domaineditor.MinDim {
		maxDim = domaineditor.DefaultMaxDim
	}
	if err := domaineditor.ValidateAndNormalize(&doc, maxDim); err != nil {
		return contracts.EditorExportOutput{}, err
	}

	totalDur := domaineditor.TotalDurationMs(doc)
	if totalDur <= 0 {
		return contracts.EditorExportOutput{}, apperr.Validation("timeline has no clips to export").
			WithMsg("errors.editor.empty_timeline", nil)
	}

	settings, err := resolveExportSettings(ctx, o, in, doc, totalDur, maxDim)
	if err != nil {
		return contracts.EditorExportOutput{}, err
	}

	// Check OutDir BEFORE touching the filesystem (including collision checks).
	if err := engine.CheckFile(ctx, settings.OutDir, true); err != nil {
		return contracts.EditorExportOutput{}, err
	}
	settings.OutPath = resolveUniqueOutputPath(settings.OutDir, settings.FileName, settings.Overwrite)
	if err := engine.CheckFile(ctx, settings.OutPath, true); err != nil {
		return contracts.EditorExportOutput{}, err
	}

	doc.Tracks = append(doc.Tracks, domaineditor.EmbeddedAudioTracks(&doc)...)
	if err := checkReferencedFiles(ctx, o, &doc, settings.RangeStart, settings.RangeEnd, editorCfg.MaxLUTFileBytes, settings.IsAudioOnly); err != nil {
		return contracts.EditorExportOutput{}, err
	}

	ffmpegPath, err := resolveFFmpegBinary(ctx, o.Binaries)
	if err != nil {
		return contracts.EditorExportOutput{}, err
	}

	encoders := exportEncoders(ctx, ffmpegPath, editorCfg.FFprobeTimeout, settings.Format, settings.EncoderReq)
	if err := ctx.Err(); err != nil {
		return contracts.EditorExportOutput{}, err
	}
	if err := os.MkdirAll(settings.OutDir, 0o755); err != nil {
		return contracts.EditorExportOutput{}, apperr.Wrap(apperr.CodeInternal, "create export output directory", err)
	}

	defer progress.KeepAlive(ctx)()
	progress.Report(ctx, progress.Update{
		Percent: 5,
		Message: "Preparing timeline render…",
		Key:     "editor.progress.preparing",
	})

	tmpWorkDir, err := os.MkdirTemp(settings.OutDir, ".export-work-*")
	if err != nil {
		return contracts.EditorExportOutput{}, apperr.Wrap(apperr.CodeInternal, "create export workdir", err)
	}
	defer func() { _ = os.RemoveAll(tmpWorkDir) }()

	partPath := filepath.Join(settings.OutDir, fmt.Sprintf(".export_%s%s", randomHex(6), settings.Ext))
	defer func() { _ = os.Remove(partPath) }()

	windows := planExportWindows(doc.Tracks, settings.RangeStart, settings.RangeEnd, maxDirectFFmpegClips)
	if len(windows) == 0 {
		return contracts.EditorExportOutput{}, apperr.Validation("no active clips in selected In/Out export range").
			WithMsg("errors.editor.empty_timeline", nil)
	}
	for wi := range windows {
		windows[wi].Captions = sliceCaptionsWindow(doc.Captions, windows[wi].StartMs, windows[wi].EndMs)
	}

	renderWithEncoder := func(enc string) error {
		if len(windows) == 1 {
			return renderSingleWindow(ctx, o, studioCfg, editorCfg, ffmpegPath, tmpWorkDir, windows[0], settings, enc, partPath)
		}
		segPaths := make([]string, 0, len(windows))
		for idx, w := range windows {
			segPath := filepath.Join(tmpWorkDir, fmt.Sprintf("seg_%03d%s", idx, settings.Ext))
			segDir := filepath.Join(tmpWorkDir, fmt.Sprintf("seg_%03d_work", idx))
			if err := os.MkdirAll(segDir, 0o755); err != nil {
				return err
			}
			segmentCtx := progress.With(ctx, progress.Sink{Beat: func() { progress.Beat(ctx) }, Report: func(u progress.Update) {
				u.Percent = 5 + 86*(float64(idx)+max(0, min(100, u.Percent))/100)/float64(len(windows))
				progress.Report(ctx, u)
			}})
			if err := renderSingleWindow(segmentCtx, o, studioCfg, editorCfg, ffmpegPath, segDir, w, settings, enc, segPath); err != nil {
				return err
			}
			segPaths = append(segPaths, segPath)
		}
		progress.Report(ctx, progress.Update{
			Percent: 92,
			Message: "Concatenating rendered segments…",
			Key:     "editor.progress.concatenating",
		})
		return concatExportSegments(ctx, studioCfg, ffmpegPath, tmpWorkDir, segPaths, partPath, settings.Format)
	}

	encoderUsed, renderErr := tryExportEncoders(ctx, encoders, func(enc string) error {
		err := renderWithEncoder(enc)
		if err != nil {
			_ = os.Remove(partPath)
			if o.Logger != nil {
				o.Logger.WarnContext(ctx, "editor: encoder failed", "encoder", enc, "error", err)
			}
		}
		return err
	})
	if renderErr != nil {
		if ctx.Err() != nil {
			return contracts.EditorExportOutput{}, ctx.Err()
		}
		return contracts.EditorExportOutput{}, apperr.Wrap(apperr.CodeInternal, fmt.Sprintf("ffmpeg export (%s) failed", encoderUsed), renderErr)
	}
	if settings.LoudnessLUFS != nil {
		normPath := filepath.Join(settings.OutDir, fmt.Sprintf(".export_norm_%s%s", randomHex(6), settings.Ext))
		defer func() { _ = os.Remove(normPath) }()
		if err := applyTwoPassLoudnorm(ctx, o, ffmpegPath, partPath, normPath, *settings.LoudnessLUFS, settings); err != nil {
			return contracts.EditorExportOutput{}, apperr.Wrap(apperr.CodeInternal, "loudnorm audio mastering failed", err)
		}
		_ = os.Remove(partPath)
		partPath = normPath
	}

	if !settings.Overwrite {
		// Re-check before commit so concurrent writes never clobber an existing file when overwrite=false.
		if _, statErr := os.Stat(settings.OutPath); statErr == nil {
			nextPath := resolveUniqueOutputPath(settings.OutDir, settings.FileName, false)
			if err := engine.CheckFile(ctx, nextPath, true); err != nil {
				return contracts.EditorExportOutput{}, err
			}
			settings.OutPath = nextPath
		}
	}
	if err := commitExportFile(partPath, settings.OutPath, settings.Overwrite); err != nil {
		return contracts.EditorExportOutput{}, apperr.Wrap(apperr.CodeInternal, "commit exported file", err)
	}

	info, err := os.Stat(settings.OutPath)
	if err != nil {
		return contracts.EditorExportOutput{}, apperr.Wrap(apperr.CodeInternal, "stat exported file", err)
	}

	outW, outH := settings.Width, settings.Height
	outFPS := settings.FPS
	mediaRefKind := engine.MediaVideo
	assetKind := "video"
	if settings.IsAudioOnly {
		outW, outH, outFPS = 0, 0, 0
		mediaRefKind = engine.MediaAudio
		assetKind = "audio"
	}

	if o.Registrar != nil {
		durSec := float64(settings.RangeEnd-settings.RangeStart) / 1000.0
		if _, rErr := o.Registrar.RegisterAsset(ctx, media.RegisterAssetParams{
			Kind:           assetKind,
			SourceNode:     contracts.NodeTypeEditorExport,
			FilePath:       settings.OutPath,
			RegisteredRoot: settings.OutDir,
			MIMEType:       settings.MIMEType,
			Width:          outW,
			Height:         outH,
			DurationSec:    durSec,
		}); rErr != nil && o.Logger != nil {
			o.Logger.WarnContext(ctx, "editor: failed to register exported asset", "error", rErr)
		}
	}

	progress.Report(ctx, progress.Update{
		Percent: 100,
		Message: "Export complete",
		Key:     "editor.progress.complete",
	})

	durMs := settings.RangeEnd - settings.RangeStart
	durSec := float64(durMs) / 1000.0
	summary := fmt.Sprintf("Exported %dx%d @ %.2ffps %s (%.1fs, %s)", outW, outH, outFPS, strings.ToUpper(strings.TrimPrefix(settings.Ext, ".")), durSec, encoderUsed)
	if settings.IsAudioOnly {
		summary = fmt.Sprintf("Exported %s audio (%.1fs, %s)", strings.ToUpper(strings.TrimPrefix(settings.Ext, ".")), durSec, encoderUsed)
	}
	return contracts.EditorExportOutput{
		Video:         engine.RefFor(settings.OutPath, mediaRefKind),
		OutputPath:    settings.OutPath,
		DurationMs:    durMs,
		DurationSec:   durSec,
		Width:         outW,
		Height:        outH,
		FPS:           outFPS,
		EncoderUsed:   encoderUsed,
		FileSizeBytes: info.Size(),
		Summary:       summary,
	}, nil
}

func resolveWorkspaceAnchorBase(o Options) string {
	var tree paths.WorkspaceTree
	if o.WorkspaceTreeFunc != nil {
		tree = o.WorkspaceTreeFunc()
	}
	for _, cand := range []string{tree.EditorDir, tree.WorkspaceDir, o.WorkspaceDir, tree.MediaDir, o.MediaDir} {
		if c := strings.TrimSpace(cand); c != "" && filepath.IsAbs(c) {
			return filepath.Clean(c)
		}
	}
	return ""
}

func anchorEditorPath(ctx context.Context, o Options, raw string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", apperr.Validation("file path is required")
	}
	if hasControlChars(trimmed) {
		return "", apperr.Validation("file path contains invalid control characters")
	}
	clean := filepath.Clean(filepath.FromSlash(trimmed))
	if clean == "" || clean == "." {
		return "", apperr.Validation("file path is required")
	}
	if filepath.IsAbs(clean) {
		return clean, nil
	}
	if filepath.VolumeName(clean) != "" {
		return "", apperr.Validation("relative drive paths are not allowed")
	}
	base := resolveWorkspaceAnchorBase(o)
	if base == "" {
		if engine.HasFileGuard(ctx) {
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

func resolveDefaultExportDir(o Options) string {
	if o.WorkspaceTreeFunc != nil {
		tree := o.WorkspaceTreeFunc()
		if d := strings.TrimSpace(tree.EditorDir); d != "" {
			return filepath.Join(filepath.Clean(d), "exports")
		}
		if d := strings.TrimSpace(tree.WorkspaceDir); d != "" {
			return filepath.Join(filepath.Clean(d), "editor", "exports")
		}
		if d := strings.TrimSpace(tree.MediaDir); d != "" {
			return filepath.Join(filepath.Clean(d), "exports")
		}
	}
	if d := strings.TrimSpace(o.WorkspaceDir); d != "" {
		return filepath.Join(filepath.Clean(d), "editor", "exports")
	}
	if d := strings.TrimSpace(o.MediaDir); d != "" {
		return filepath.Join(filepath.Clean(d), "exports")
	}
	return ""
}

func resolveUniqueOutputPath(outDir, fileName string, overwrite bool) string {
	cand := filepath.Join(outDir, fileName)
	if overwrite {
		return cand
	}
	if _, err := os.Stat(cand); os.IsNotExist(err) {
		return cand
	}
	ext := filepath.Ext(fileName)
	stem := strings.TrimSuffix(fileName, ext)
	for i := 1; i <= 10000; i++ {
		next := filepath.Join(outDir, fmt.Sprintf("%s_%d%s", stem, i, ext))
		if _, err := os.Stat(next); os.IsNotExist(err) {
			return next
		}
	}
	return filepath.Join(outDir, fmt.Sprintf("%s_%s%s", stem, randomHex(4), ext))
}

func commitExportFile(partPath, outPath string, overwrite bool) error {
	if !overwrite {
		return fsutil.PublishNew(partPath, outPath)
	}
	return fsutil.PublishTemp(partPath, outPath)
}

func normalizeExportFormat(raw string) (contracts.EditorExportFormat, error) {
	f := contracts.EditorExportFormat(strings.ToLower(strings.TrimSpace(raw)))
	if f == "" {
		return contracts.EditorFormatMP4H264, nil
	}
	if !slices.Contains(contracts.EditorExportFormats(), f) {
		return "", engine.Invalid(fmt.Sprintf("unsupported export format %q", raw))
	}
	return f, nil
}

func normalizeExportUpscale(raw string) (contracts.EditorExportUpscale, error) {
	u := contracts.EditorExportUpscale(strings.ToLower(strings.TrimSpace(raw)))
	if u == "" {
		return contracts.EditorUpscaleNone, nil
	}
	if !slices.Contains(contracts.EditorExportUpscales(), u) {
		return "", engine.Invalid(fmt.Sprintf("unsupported upscale target %q", raw))
	}
	return u, nil
}

func formatContainerInfo(format contracts.EditorExportFormat) (ext, mimeType string, audioOnly bool) {
	switch format {
	case contracts.EditorFormatWebMVP9:
		return ".webm", "video/webm", false
	case contracts.EditorFormatMOVProRes:
		return ".mov", "video/quicktime", false
	case contracts.EditorFormatAudioMP3:
		return ".mp3", "audio/mpeg", true
	case contracts.EditorFormatAudioWAV:
		return ".wav", "audio/wav", true
	default:
		return ".mp4", "video/mp4", false
	}
}

func exportEncoders(
	ctx context.Context,
	ffmpegPath string,
	timeout time.Duration,
	format contracts.EditorExportFormat,
	encoderReq string,
) []string {
	switch format {
	case contracts.EditorFormatWebMVP9:
		return []string{"libvpx-vp9"}
	case contracts.EditorFormatMOVProRes:
		return []string{"prores_ks"}
	case contracts.EditorFormatAudioMP3:
		return []string{"libmp3lame"}
	case contracts.EditorFormatAudioWAV:
		return []string{"pcm_s16le"}
	default:
		detected := DetectEncodersWithTimeout(ctx, ffmpegPath, timeout)
		if req := strings.TrimSpace(encoderReq); req != "" && !strings.EqualFold(req, "auto") {
			id, _ := ResolveEncoder(req, detected)
			return []string{id}
		}
		var ids []string
		for _, info := range detected {
			if info.Hardware && info.Available {
				ids = append(ids, info.ID)
			}
		}
		return append(ids, "libx264")
	}
}

func tryExportEncoders(ctx context.Context, ids []string, render func(string) error) (string, error) {
	var err error
	for _, id := range ids {
		if ctx.Err() != nil {
			return id, ctx.Err()
		}
		err = render(id)
		if ctx.Err() != nil {
			return id, ctx.Err()
		}
		if err == nil {
			return id, nil
		}
	}
	return ids[len(ids)-1], err
}

func applyUpscaleDimensions(w, h int, upscale contracts.EditorExportUpscale, maxDim int) (int, int, bool) {
	var targetLong int
	switch upscale {
	case contracts.EditorUpscale1080p:
		targetLong = 1920
	case contracts.EditorUpscale4K:
		targetLong = 3840
	default:
		return w, h, false
	}
	curLong := maxInt(w, h)
	if curLong >= targetLong || curLong <= 0 {
		return w, h, false
	}
	scale := float64(targetLong) / float64(curLong)
	if maxDim >= domaineditor.MinDim && int(math.Round(float64(curLong)*scale)) > maxDim {
		scale = float64(maxDim) / float64(curLong)
	}
	nw := evenDim(float64(w) * scale)
	nh := evenDim(float64(h) * scale)
	return nw, nh, nw != w || nh != h
}

func resolveExportSettings(ctx context.Context, o Options, in contracts.EditorExportInput, doc domaineditor.ProjectDocument, totalDur int64, maxDim int) (exportSettings, error) {
	format, err := normalizeExportFormat(in.Format)
	if err != nil {
		return exportSettings{}, err
	}
	upscale, err := normalizeExportUpscale(in.Upscale)
	if err != nil {
		return exportSettings{}, err
	}
	ext, mimeType, isAudioOnly := formatContainerInfo(format)

	seqW, seqH := doc.Width, doc.Height
	w, h := seqW, seqH

	ar := strings.TrimSpace(in.AspectRatio)
	hasExplicitAspect := ar != "" && !strings.EqualFold(ar, "source")
	if !isAudioOnly && hasExplicitAspect {
		w, h = resolveTargetAspectDims(ar, seqW, seqH, maxDim)
	}
	if !isAudioOnly && strings.TrimSpace(in.Resolution) != "" {
		pw, ph, err := parseResolutionWxH(in.Resolution, maxDim)
		if err != nil {
			return exportSettings{}, err
		}
		if !hasExplicitAspect {
			w, h = pw, ph
		} else {
			seqAspect := float64(seqW) / float64(maxInt(1, seqH))
			resAspect := float64(pw) / float64(maxInt(1, ph))
			targetAspect := float64(w) / float64(maxInt(1, h))
			isDefaultSeqRes := pw == seqW && ph == seqH
			matchesTargetAspect := math.Abs(resAspect-targetAspect) <= 0.02
			differsFromSeqAspect := math.Abs(resAspect-seqAspect) > 0.02
			if !isDefaultSeqRes && (matchesTargetAspect || differsFromSeqAspect) {
				w, h = pw, ph
			}
		}
	}
	var applyUpscaleSharpen bool
	if !isAudioOnly {
		w, h, applyUpscaleSharpen = applyUpscaleDimensions(w, h, upscale, maxDim)
	}
	w -= w % 2
	h -= h % 2

	rx, ry := 0.0, 0.0
	if in.ReframeX != nil {
		v := *in.ReframeX
		if math.IsNaN(v) || math.IsInf(v, 0) || v < -1.0 || v > 1.0 {
			return exportSettings{}, engine.Invalid("reframe_x must be between -1.0 and 1.0 (0 = centered)")
		}
		rx = v
	}
	if in.ReframeY != nil {
		v := *in.ReframeY
		if math.IsNaN(v) || math.IsInf(v, 0) || v < -1.0 || v > 1.0 {
			return exportSettings{}, engine.Invalid("reframe_y must be between -1.0 and 1.0 (0 = centered)")
		}
		ry = v
	}
	needsReframe := !isAudioOnly && (w != seqW || h != seqH || math.Abs(rx) > 1e-4 || math.Abs(ry) > 1e-4 || applyUpscaleSharpen)

	var lufsPtr *float64
	if lt := domaineditor.LoudnessTarget(strings.TrimSpace(in.LoudnessTarget)); lt != "" {
		if !lt.Valid() {
			return exportSettings{}, engine.Invalid(fmt.Sprintf("unsupported loudness_target %q", in.LoudnessTarget))
		}
		if v, ok := lt.TargetLUFS(); ok {
			lufsPtr = &v
		}
	}

	fps := doc.FPS
	if in.FPS > 0 {
		if in.FPS < domaineditor.MinFPS || in.FPS > domaineditor.MaxFPS {
			return exportSettings{}, engine.Invalid(fmt.Sprintf("fps must be between %.0f and %.0f", domaineditor.MinFPS, domaineditor.MaxFPS))
		}
		fps = in.FPS
	}
	if fps <= 0 {
		fps = domaineditor.DefaultFPS
	}

	useInOut := true
	if in.UseInOutRange != nil && !*in.UseInOutRange {
		useInOut = false
	}
	rStart := int64(0)
	rEnd := totalDur
	if useInOut {
		if doc.InPointMs != nil {
			rStart = *doc.InPointMs
		}
		if in.InPointMs != nil {
			rStart = *in.InPointMs
		}
		if doc.OutPointMs != nil {
			rEnd = *doc.OutPointMs
		}
		if in.OutPointMs != nil {
			rEnd = *in.OutPointMs
		}
	}
	if rStart < 0 {
		rStart = 0
	}
	if rEnd > totalDur {
		rEnd = totalDur
	}
	if rEnd <= rStart {
		return exportSettings{}, apperr.Validation("export range out_point_ms must be greater than in_point_ms").
			WithMsg("errors.editor.invalid_range", nil)
	}

	var outDir string
	if rawOutDir := strings.TrimSpace(in.OutputDir); rawOutDir != "" {
		anchored, err := anchorEditorPath(ctx, o, rawOutDir)
		if err != nil {
			return exportSettings{}, err
		}
		outDir = anchored
	} else {
		outDir = resolveDefaultExportDir(o)
	}
	if outDir == "" {
		return exportSettings{}, apperr.Validation("output_dir is required").
			WithMsg("errors.editor.output_dir_required", nil)
	}
	outDir = filepath.Clean(outDir)

	fileName := strings.TrimSpace(in.OutputName)
	if fileName == "" {
		fileName = fmt.Sprintf("export_%s%s", time.Now().Format("20060102_150405"), ext)
	} else {
		if hasControlChars(fileName) {
			return exportSettings{}, apperr.Validation("output_name contains invalid characters")
		}
		fileName = reSafeExportName.ReplaceAllString(filepath.Base(fileName), "_")
		curExt := strings.ToLower(filepath.Ext(fileName))
		switch curExt {
		case ".mp4", ".webm", ".mov", ".mp3", ".wav":
			if curExt != ext {
				fileName = strings.TrimSuffix(fileName, filepath.Ext(fileName)) + ext
			}
		default:
			fileName += ext
		}
	}

	return exportSettings{
		Width:               w,
		Height:              h,
		SeqWidth:            seqW,
		SeqHeight:           seqH,
		FPS:                 fps,
		Format:              format,
		Ext:                 ext,
		MIMEType:            mimeType,
		IsAudioOnly:         isAudioOnly,
		Upscale:             upscale,
		ApplyUpscaleSharpen: applyUpscaleSharpen,
		EncoderReq:          in.Encoder,
		Quality:             in.Quality,
		OutDir:              outDir,
		OutPath:             filepath.Join(outDir, fileName),
		FileName:            fileName,
		Overwrite:           in.Overwrite,
		RangeStart:          rStart,
		RangeEnd:            rEnd,
		LoudnessLUFS:        lufsPtr,
		ReframeX:            rx,
		ReframeY:            ry,
		NeedsReframe:        needsReframe,
	}, nil
}

func checkReferencedFiles(ctx context.Context, o Options, doc *domaineditor.ProjectDocument, rangeStart, rangeEnd, maxLUTBytes int64, audioOnly bool) error {
	seen := map[string]bool{}
	for ti := range doc.Tracks {
		tr := &doc.Tracks[ti]
		if audioOnly && tr.Kind != domaineditor.TrackAudio {
			continue
		}
		for ci := range tr.Clips {
			cl := &tr.Clips[ci]
			if cl.StartMs+cl.DurationMs <= rangeStart || cl.StartMs >= rangeEnd {
				continue
			}
			if !audioOnly && cl.Grade != nil && strings.TrimSpace(cl.Grade.LUTPath) != "" {
				rawLUT := strings.TrimSpace(cl.Grade.LUTPath)
				if hasControlChars(rawLUT) {
					return apperr.Validation("LUT path contains invalid control characters").
						WithMsg("errors.editor.invalid_lut", nil)
				}
				lutAnchored, aErr := anchorEditorPath(ctx, o, rawLUT)
				if aErr != nil {
					return apperr.Wrap(apperr.CodeValidation, "invalid LUT reference", aErr).
						WithMsg("errors.editor.invalid_lut", nil)
				}
				cl.Grade.LUTPath = lutAnchored
				if !seen[lutAnchored] {
					seen[lutAnchored] = true
					if err := engine.CheckFile(ctx, lutAnchored, false); err != nil {
						return err
					}
					if err := checkLUTFile(ctx, lutAnchored, maxLUTBytes); err != nil {
						return apperr.Wrap(apperr.CodeValidation, "invalid LUT reference", err).
							WithMsg("errors.editor.invalid_lut", nil)
					}
				}
			}
			if cl.Kind != domaineditor.ClipVideo && cl.Kind != domaineditor.ClipAudio && cl.Kind != domaineditor.ClipImage {
				continue
			}
			rawMedia := strings.TrimSpace(cl.MediaPath)
			if rawMedia == "" || rawMedia == "." {
				return apperr.Validation(fmt.Sprintf("media_path missing for clip %q", cl.ID)).
					WithMsg("errors.editor.media_missing", map[string]any{"clip": cl.ID})
			}
			if hasControlChars(rawMedia) {
				return apperr.Validation(fmt.Sprintf("media_path for clip %q contains invalid characters", cl.ID)).
					WithMsg("errors.editor.media_missing", map[string]any{"clip": cl.ID})
			}
			p, aErr := anchorEditorPath(ctx, o, rawMedia)
			if aErr != nil {
				return aErr
			}
			cl.MediaPath = p
			if seen[p] {
				continue
			}
			seen[p] = true
			if err := engine.CheckFile(ctx, p, false); err != nil {
				return err
			}
			if _, err := os.Stat(p); err != nil {
				return apperr.Validation(fmt.Sprintf("media file not found for clip %q (%s)", cl.ID, filepath.Base(p))).
					WithMsg("errors.editor.media_missing", map[string]any{"clip": cl.ID})
			}
		}
	}
	return nil
}

func resolveFFmpegBinary(ctx context.Context, resolver BinaryResolver) (string, error) {
	if resolver != nil {
		resolved, _, _, err := resolver.Resolve(ctx, domainbinaries.IDFFmpeg)
		if err == nil && strings.TrimSpace(resolved) != "" {
			return resolved, nil
		}
	}
	if p, _, ok := lookup.First(lookup.Candidate[string]{Source: "path", Find: lookup.OnPath("ffmpeg")}); ok {
		return p, nil
	}
	return "", apperr.Unavailable("ffmpeg binary is not installed; install it via Binaries Manager").
		WithMsg("errors.studio.ffmpeg_missing", nil)
}

func stageReferencedLUTs(ctx context.Context, workDir string, w timedWindow, maxLUTBytes int64) (map[string]string, error) {
	lutMap := map[string]string{}
	idx := 0
	for _, tr := range w.Tracks {
		for _, cl := range tr.Clips {
			if cl.Grade == nil || strings.TrimSpace(cl.Grade.LUTPath) == "" {
				continue
			}
			g := domaineditor.ResolveLookGrade(cl.Grade)
			if g.LUTIntensity != nil && *g.LUTIntensity <= 0.005 {
				continue
			}
			clean := filepath.Clean(strings.TrimSpace(g.LUTPath))
			if _, ok := lutMap[clean]; ok {
				continue
			}
			if err := checkLUTFile(ctx, clean, maxLUTBytes); err != nil {
				return nil, apperr.Wrap(apperr.CodeValidation, "invalid LUT reference", err).
					WithMsg("errors.editor.invalid_lut", nil)
			}
			raw, err := os.ReadFile(clean)
			if err != nil {
				return nil, apperr.Wrap(apperr.CodeValidation, "read LUT file", err).
					WithMsg("errors.editor.invalid_lut", nil)
			}
			stagedPath := filepath.Join(workDir, fmt.Sprintf("lut_%d.cube", idx))
			idx++
			if err := fsutil.WriteFileAtomic(stagedPath, raw, 0o600); err != nil {
				return nil, fmt.Errorf("stage LUT file: %w", err)
			}
			lutMap[clean] = stagedPath
		}
	}
	return lutMap, nil
}

func resolveAudioExportArgs(settings exportSettings, studioCfg config.StudioConfig) []string {
	audioRate := studioCfg.FFmpegAudioSampleRate
	if audioRate <= 0 {
		audioRate = defaultAudioRateHz
	}
	audioBitrate := strings.TrimSpace(studioCfg.FFmpegAudioBitrate)
	if audioBitrate == "" {
		audioBitrate = defaultAudioBitrate
	}
	switch settings.Format {
	case contracts.EditorFormatWebMVP9:
		return []string{"-c:a", "libopus", "-ar", strconv.Itoa(audioRate), "-b:a", "160k"}
	case contracts.EditorFormatMOVProRes, contracts.EditorFormatAudioWAV:
		return []string{"-c:a", "pcm_s16le", "-ar", strconv.Itoa(audioRate)}
	case contracts.EditorFormatAudioMP3:
		br := "256k"
		switch strings.ToLower(strings.TrimSpace(settings.Quality)) {
		case "fast":
			br = "192k"
		case "high":
			br = "320k"
		}
		return []string{"-c:a", "libmp3lame", "-ar", strconv.Itoa(audioRate), "-b:a", br}
	default:
		audioCodec := strings.TrimSpace(studioCfg.FFmpegAudioCodec)
		if audioCodec == "" {
			audioCodec = "aac"
		}
		return []string{"-c:a", audioCodec, "-ar", strconv.Itoa(audioRate), "-b:a", audioBitrate}
	}
}

func resolveVideoExportArgs(encoderID, quality string, format contracts.EditorExportFormat, cfg config.StudioConfig) []string {
	q := strings.ToLower(strings.TrimSpace(quality))
	switch format {
	case contracts.EditorFormatWebMVP9:
		crf := "28"
		if q == "fast" {
			crf = "34"
		} else if q == "high" {
			crf = "22"
		}
		return []string{"-c:v", "libvpx-vp9", "-crf", crf, "-b:v", "0", "-row-mt", "1", "-pix_fmt", "yuv420p"}
	case contracts.EditorFormatMOVProRes:
		profile := "2"
		if q == "fast" {
			profile = "1"
		} else if q == "high" {
			profile = "3"
		}
		return []string{"-c:v", "prores_ks", "-profile:v", profile, "-pix_fmt", "yuv422p10le", "-movflags", "+faststart"}
	default:
		_, encArgs := ResolveEncoderArgs(encoderID, quality, cfg)
		return encArgs
	}
}

func renderSingleWindow(
	ctx context.Context,
	o Options,
	studioCfg config.StudioConfig,
	editorCfg config.EditorConfig,
	ffmpegPath string,
	workDir string,
	w timedWindow,
	settings exportSettings,
	encoderID string,
	outPath string,
) error {
	var lutMap map[string]string
	if !settings.IsAudioOnly {
		var err error
		lutMap, err = stageReferencedLUTs(ctx, workDir, w, editorCfg.MaxLUTFileBytes)
		if err != nil {
			return err
		}
	}

	assPath := filepath.Join(workDir, "subtitles.ass")
	plan := buildWindowPlanWithLUTs(w, settings, assPath, studioCfg, lutMap)

	if !settings.IsAudioOnly && plan.ASSContent != "" {
		bomData := append([]byte("\xEF\xBB\xBF"), []byte(plan.ASSContent)...)
		if err := fsutil.WriteFileAtomic(assPath, bomData, 0o600); err != nil {
			return fmt.Errorf("write ASS subtitle file: %w", err)
		}
	}

	filterPath := filepath.Join(workDir, "filter_complex.txt")
	if err := fsutil.WriteFileAtomic(filterPath, []byte(plan.FilterScript), 0o600); err != nil {
		return fmt.Errorf("write ffmpeg filter script: %w", err)
	}

	durSec := float64(w.EndMs-w.StartMs) / 1000.0
	args := []string{"-y", "-progress", "pipe:1"}
	args = append(args, plan.InputArgs...)
	filterArg := len(args)
	args = append(args, "-/filter_complex", filterPath)
	if settings.IsAudioOnly {
		args = append(args, "-vn", "-map", "[aout]", "-t", fmtSec(durSec))
	} else {
		args = append(args, "-map", "[vout]", "-map", "[aout]", "-t", fmtSec(durSec))
		args = append(args, resolveVideoExportArgs(encoderID, settings.Quality, settings.Format, studioCfg)...)
	}
	args = append(args, resolveAudioExportArgs(settings, studioCfg)...)
	args = append(args, outPath)

	timeout := studioCfg.FFmpegTimeout
	runCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	totalUs := (w.EndMs - w.StartMs) * 1000
	opts := runner.FFmpegPipeProgressOptions(runCtx, totalUs, "editor.progress.exporting", "Exporting media")
	res, err := runner.RunWithOptions(runCtx, ffmpegPath, args, opts)
	// Older builds reject file-valued options before opening any inputs.
	if err != nil && res != nil && strings.Contains(res.Stderr, "Unrecognized option '/filter_complex'") {
		args[filterArg] = "-filter_complex_script"
		res, err = runner.RunWithOptions(runCtx, ffmpegPath, args, opts)
	}
	if err != nil {
		stderrTail := ""
		if res != nil && res.Stderr != "" {
			stderrTail = lastLines(res.Stderr, 12)
		}
		if stderrTail != "" {
			return fmt.Errorf("%w: %s", err, stderrTail)
		}
		return err
	}
	_ = o
	return nil
}

func concatExportSegments(
	ctx context.Context,
	studioCfg config.StudioConfig,
	ffmpegPath string,
	workDir string,
	segPaths []string,
	outPath string,
	format contracts.EditorExportFormat,
) error {
	var listBuf strings.Builder
	for _, p := range segPaths {
		abs, _ := filepath.Abs(p)
		escaped := strings.ReplaceAll(filepath.ToSlash(abs), "'", `'\''`)
		fmt.Fprintf(&listBuf, "file '%s'\n", escaped)
	}
	listPath := filepath.Join(workDir, "concat.txt")
	if err := fsutil.WriteFileAtomic(listPath, []byte(listBuf.String()), 0o600); err != nil {
		return fmt.Errorf("write concat list: %w", err)
	}

	timeout := studioCfg.FFmpegTimeout
	runCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	args := []string{"-y", "-f", "concat", "-safe", "0", "-i", listPath, "-c", "copy"}
	if format == "" || format == contracts.EditorFormatMP4H264 || format == contracts.EditorFormatMOVProRes {
		args = append(args, "-movflags", "+faststart")
	}
	args = append(args, outPath)
	res, err := runner.RunWithOptions(runCtx, ffmpegPath, args, runner.RunOptions{})
	if err != nil {
		if res != nil && res.Stderr != "" {
			return fmt.Errorf("%w: %s", err, lastLines(res.Stderr, 10))
		}
		return err
	}
	return nil
}

// buildWindowPlan constructs inputs, filter_complex script, and optional ASS content for one window.
// Keep a decoding lead-in and preserve the residual offset for accurate trim.
func lateSeek(cl *domaineditor.Clip) []string {
	if cl.SourceStartMs < 10000 || cl.Reversed || cl.SpeedRamp != nil || !strings.EqualFold(filepath.Ext(cl.MediaPath), ".mp4") {
		return nil
	}
	seek := (cl.SourceStartMs - 2000) / 8000 * 8000
	cl.SourceStartMs -= seek
	return []string{"-ss", fmtSec(float64(seek) / 1000)}
}

func buildWindowPlan(w timedWindow, settings exportSettings, assPath string, cfg config.StudioConfig) ffmpegRenderPlan {
	return buildWindowPlanWithLUTs(w, settings, assPath, cfg, nil)
}

func buildWindowPlanWithLUTs(w timedWindow, settings exportSettings, assPath string, cfg config.StudioConfig, lutMap map[string]string) ffmpegRenderPlan {
	cfg = config.ResolveStudioConfig(cfg)
	winDurSec := float64(w.EndMs-w.StartMs) / 1000.0
	fpsStr := fmt.Sprintf("%.6f", settings.FPS)
	seqW, seqH := settings.SeqWidth, settings.SeqHeight
	if seqW <= 0 || seqH <= 0 {
		seqW, seqH = settings.Width, settings.Height
	}

	var inputArgs []string
	var filters []string
	var textClips []domaineditor.Clip

	inputCount := 0
	addInput := func(extraArgs []string, mediaPath string) int {
		idx := inputCount
		inputCount++
		inputArgs = append(inputArgs, extraArgs...)
		inputArgs = append(inputArgs, "-i", mediaPath)
		return idx
	}

	outPixFmt := "yuv420p"
	if settings.Format == contracts.EditorFormatMOVProRes {
		outPixFmt = "yuv422p10le"
	}

	var assContent string
	if !settings.IsAudioOnly {
		// Visual tracks bottom-to-top onto a solid black base canvas.
		filters = append(filters, fmt.Sprintf("color=c=black:s=%dx%d:r=%s:d=%s[vbase]",
			seqW, seqH, fpsStr, fmtSec(winDurSec)))
		prevLabel := "vbase"

		emitRawVisualClip := func(cl domaineditor.Clip, outLbl string, canvasW, canvasH int) (float64, float64, bool) {
			if cl.DurationMs <= 0 {
				return 0, 0, false
			}
			opTrack, hasOpKF := findKeyframeTrack(cl.Keyframes, domaineditor.KeyframeOpacity)
			opacity := 1.0
			if cl.Opacity != nil {
				opacity = math.Max(0, math.Min(1, *cl.Opacity))
			}
			if !hasOpKF && opacity <= 0.001 {
				return 0, 0, false
			}
			if cl.Kind == domaineditor.ClipText {
				if cl.TextStyle != nil && strings.TrimSpace(cl.TextStyle.Text) != "" {
					textClips = append(textClips, cl)
				}
				return 0, 0, false
			}

			durSec := float64(cl.DurationMs) / 1000.0
			cropPart := buildCropFilterPart(cl)
			scalePad := fmt.Sprintf("scale=%d:%d:force_original_aspect_ratio=decrease,pad=%d:%d:(ow-iw)/2:(oh-ih)/2:black@0,setsar=1,fps=%s,format=rgba",
				canvasW, canvasH, canvasW, canvasH, fpsStr)
			alphaSuffix := ""
			if hasOpKF {
				opExpr := buildKeyframeExprWithTimeVar(opTrack, opacity, "T")
				alphaSuffix = fmt.Sprintf(",format=rgba,geq=r='r(X,Y)':g='g(X,Y)':b='b(X,Y)':a='alpha(X,Y)*clip(%s,0,1)'", opExpr)
			} else if opacity < 0.999 {
				alphaSuffix = fmt.Sprintf(",colorchannelmixer=aa=%.4f", opacity)
			}

			var curLbl string
			switch cl.Kind {
			case domaineditor.ClipSolid:
				col := hexColorToFFmpeg(cl.SolidColor)
				srcLbl := outLbl + "_src"
				filters = append(filters, fmt.Sprintf("color=c=%s:s=%dx%d:r=%s:d=%s,format=rgba[%s]",
					col, canvasW, canvasH, fpsStr, fmtSec(durSec), srcLbl))
				curLbl = srcLbl
			case domaineditor.ClipImage:
				inIdx := addInput([]string{"-loop", "1", "-t", fmtSec(durSec)}, cl.MediaPath)
				srcLbl := outLbl + "_rgba"
				filters = append(filters, fmt.Sprintf("[%d:v]format=rgba[%s]", inIdx, srcLbl))
				curLbl = srcLbl
			case domaineditor.ClipVideo:
				inIdx := addInput(lateSeek(&cl), cl.MediaPath)
				timedLbl := outLbl + "_tm"
				filters = append(filters, buildClipVideoSpeedSteps(timedLbl, inIdx, cl, settings.FPS)...)
				rgbaLbl := outLbl + "_rgba"
				filters = append(filters, fmt.Sprintf("[%s]format=rgba[%s]", timedLbl, rgbaLbl))
				curLbl = rgbaLbl
			default:
				return 0, 0, false
			}

			// Grade source pixels BEFORE crop/scalePad/transform/opacity/fade=alpha=1 so alpha stays intact and padding is untinted.
			gradedLbl := outLbl + "_gr"
			if gSteps, applied := buildGradeFilterSteps(curLbl, gradedLbl, cl, lutMap); applied {
				filters = append(filters, gSteps...)
				curLbl = gradedLbl
			}

			// Crop BEFORE scalePad so cropped clips aspect-fit cleanly to canvasW x canvasH.
			fittedLbl := outLbl + "_fit"
			var fitChain []string
			if cropPart != "" {
				fitChain = append(fitChain, cropPart)
			}
			if cl.Kind == domaineditor.ClipSolid && cropPart == "" {
				fitChain = append(fitChain, "format=rgba")
			} else {
				fitChain = append(fitChain, scalePad)
			}
			filters = append(filters, fmt.Sprintf("[%s]%s[%s]", curLbl, strings.Join(fitChain, ","), fittedLbl))
			curLbl = fittedLbl

			trfLbl := outLbl + "_tr"
			trfSteps, trfOut, posX, posY := buildTransformFilterSteps(curLbl, trfLbl, cl, canvasW, canvasH, fpsStr)
			if len(trfSteps) > 0 {
				filters = append(filters, trfSteps...)
				curLbl = trfOut
			}

			// Apply opacity and fade=alpha=1 last.
			tailHead := fmt.Sprintf("[%s]null", curLbl)
			if alphaSuffix != "" {
				tailHead = fmt.Sprintf("[%s]%s", curLbl, strings.TrimPrefix(alphaSuffix, ","))
			}
			filters = append(filters, appendVideoFadeSteps(tailHead, cl, outLbl))
			return posX, posY, true
		}

		for tIdx, tr := range w.Tracks {
			if tr.Kind != domaineditor.TrackVideo || tr.Hidden {
				continue
			}
			clips := slices.Clone(tr.Clips)
			slices.SortStableFunc(clips, func(a, b domaineditor.Clip) int {
				return cmp.Compare(a.StartMs, b.StartMs)
			})
			prevLabel = appendTrackVideoWithTransitions(
				prevLabel,
				fmt.Sprintf("vt%d", tIdx),
				clips,
				emitRawVisualClip,
				&filters,
				seqW,
				seqH, settings.FPS,
			)
		}

		if settings.NeedsReframe {
			reframedLbl := "vreframed"
			filters = appendReframeFilter(filters, prevLabel, reframedLbl, seqW, seqH, settings.Width, settings.Height, settings.ReframeX, settings.ReframeY, settings.ApplyUpscaleSharpen)
			prevLabel = reframedLbl
		}

		hasASSCaptions := w.Captions != nil && w.Captions.Enabled && len(w.Captions.Blocks) > 0
		if len(textClips) > 0 || hasASSCaptions {
			assContent = buildASSScriptWithCaptions(textClips, w.Captions, settings.Width, settings.Height)
			assEscaped := escapeFFmpegFilterPath(assPath)
			filters = append(filters, fmt.Sprintf("[%s]ass='%s',format=%s[vout]", prevLabel, assEscaped, outPixFmt))
		} else {
			filters = append(filters, fmt.Sprintf("[%s]format=%s[vout]", prevLabel, outPixFmt))
		}
	}

	// Audio tracks mixing with solo, mute, clip+track gain dB, reverse, SpeedRamp, and sidechain ducking.
	audioRate := cfg.FFmpegAudioSampleRate
	if audioRate <= 0 {
		audioRate = defaultAudioRateHz
	}
	anySolo := false
	for _, tr := range w.Tracks {
		if tr.Kind == domaineditor.TrackAudio && tr.Solo {
			anySolo = true
			break
		}
	}

	type trackBus struct {
		TrackID          string
		Label            string
		DuckUnderTrackID string
		DuckDB           float64
	}
	var buses []trackBus
	audClipIdx := 0

	for tIdx, tr := range w.Tracks {
		if tr.Kind != domaineditor.TrackAudio || tr.Muted || (anySolo && !tr.Solo) {
			continue
		}
		var trackClipLabels []string
		for _, cl := range tr.Clips {
			if cl.Muted || cl.Freeze || cl.DurationMs <= 0 {
				continue
			}
			if cl.Kind != domaineditor.ClipAudio && cl.Kind != domaineditor.ClipVideo {
				continue
			}
			gainTrack, hasGainKF := findKeyframeTrack(cl.Keyframes, domaineditor.KeyframeGainDB)
			totalGainDB := tr.GainDB + cl.GainDB
			if !hasGainKF && totalGainDB <= domaineditor.MinGainDB {
				continue
			}
			inIdx := addInput(lateSeek(&cl), cl.MediaPath)
			audClipIdx++
			lbl := fmt.Sprintf("ac_%d", audClipIdx)

			durSec := float64(cl.DurationMs) / 1000.0
			linVol := math.Pow(10.0, totalGainDB/20.0)
			volFilter := fmt.Sprintf("volume=%.6f", linVol)
			if hasGainKF {
				gainExpr := buildKeyframeExpr(gainTrack, cl.GainDB)
				volFilter = fmt.Sprintf("volume='if(lte((%.4f)+(%s),-60.0),0,pow(10,clip((%.4f)+(%s),-60.0,24.0)/20))':eval=frame", tr.GainDB, gainExpr, tr.GainDB, gainExpr)
			}

			var chain strings.Builder
			if cl.SpeedRamp != nil && len(cl.SpeedRamp.Points) > 0 {
				segs := rampSegments(cl.DurationMs, settings.FPS)
				segLabels := make([]string, 0, segs)
				srcStartSec := float64(cl.SourceStartMs) / 1000.0
				if !cl.Reversed {
					curSrcSec := srcStartSec
					for si := 0; si < segs; si++ {
						t0Ratio := float64(si) / float64(segs)
						t1Ratio := float64(si+1) / float64(segs)
						midRatio := (t0Ratio + t1Ratio) * 0.5
						segSpd := domaineditor.EvaluateSpeedRamp(cl.Speed, cl.SpeedRamp, midRatio)
						segDurSec := (t1Ratio - t0Ratio) * durSec
						srcDeltaSec := segDurSec * segSpd
						if srcDeltaSec < 1e-4 {
							srcDeltaSec = 1e-4
						}
						s0Sec := curSrcSec
						s1Sec := curSrcSec + srcDeltaSec
						curSrcSec = s1Sec
						sl := fmt.Sprintf("%s_sr%d", lbl, si)
						segLabels = append(segLabels, "["+sl+"]")
						var segChain strings.Builder
						fmt.Fprintf(&segChain, "[%d:a]atrim=start=%s:end=%s,asetpts=PTS-STARTPTS",
							inIdx, fmtSecMicro(s0Sec), fmtSecMicro(s1Sec))
						if math.Abs(segSpd-1.0) > 1e-3 {
							segChain.WriteString("," + formatATempoChain(segSpd))
						}
						fmt.Fprintf(&segChain, ",aformat=sample_fmts=fltp:sample_rates=%d:channel_layouts=stereo[%s]", audioRate, sl)
						filters = append(filters, segChain.String())
					}
				} else {
					var totalSrcSpanSec float64
					for si := 0; si < segs; si++ {
						midRatio := (float64(si) + 0.5) / float64(segs)
						segSpd := domaineditor.EvaluateSpeedRamp(cl.Speed, cl.SpeedRamp, midRatio)
						totalSrcSpanSec += (durSec / float64(segs)) * segSpd
					}
					curSrcSec := srcStartSec + totalSrcSpanSec
					for si := 0; si < segs; si++ {
						t0Ratio := float64(si) / float64(segs)
						t1Ratio := float64(si+1) / float64(segs)
						revMidRatio := 1.0 - (t0Ratio+t1Ratio)*0.5
						segSpd := domaineditor.EvaluateSpeedRamp(cl.Speed, cl.SpeedRamp, revMidRatio)
						segDurSec := (t1Ratio - t0Ratio) * durSec
						srcDeltaSec := segDurSec * segSpd
						if srcDeltaSec < 1e-4 {
							srcDeltaSec = 1e-4
						}
						s1Sec := curSrcSec
						s0Sec := math.Max(0, curSrcSec-srcDeltaSec)
						curSrcSec = s0Sec
						if s1Sec <= s0Sec {
							s1Sec = s0Sec + 1e-4
						}
						sl := fmt.Sprintf("%s_sr%d", lbl, si)
						segLabels = append(segLabels, "["+sl+"]")
						var segChain strings.Builder
						fmt.Fprintf(&segChain, "[%d:a]atrim=start=%s:end=%s,asetpts=PTS-STARTPTS,areverse,asetpts=PTS-STARTPTS",
							inIdx, fmtSecMicro(s0Sec), fmtSecMicro(s1Sec))
						if math.Abs(segSpd-1.0) > 1e-3 {
							segChain.WriteString("," + formatATempoChain(segSpd))
						}
						fmt.Fprintf(&segChain, ",aformat=sample_fmts=fltp:sample_rates=%d:channel_layouts=stereo[%s]", audioRate, sl)
						filters = append(filters, segChain.String())
					}
				}
				fmt.Fprintf(&chain, "%sconcat=n=%d:v=0:a=1,aformat=sample_fmts=fltp:sample_rates=%d:channel_layouts=stereo,%s",
					strings.Join(segLabels, ""), len(segLabels), audioRate, volFilter)
			} else {
				spd := 1.0
				if cl.Speed != nil && *cl.Speed > 0 {
					spd = clampF(*cl.Speed, 0.1, 16.0)
				}
				srcStartSec := float64(cl.SourceStartMs) / 1000.0
				srcEndSec := srcStartSec + durSec*spd

				fmt.Fprintf(&chain, "[%d:a]atrim=start=%s:end=%s,asetpts=PTS-STARTPTS",
					inIdx, fmtSec(srcStartSec), fmtSec(srcEndSec))
				if cl.Reversed {
					chain.WriteString(",areverse,asetpts=PTS-STARTPTS")
				}
				if math.Abs(spd-1.0) > 1e-3 {
					chain.WriteString("," + formatATempoChain(spd))
				}
				fmt.Fprintf(&chain, ",aformat=sample_fmts=fltp:sample_rates=%d:channel_layouts=stereo,%s",
					audioRate, volFilter)
			}

			if cl.FadeInMs > 0 {
				fd := clampF(float64(cl.FadeInMs)/1000.0, 0.01, durSec)
				fmt.Fprintf(&chain, ",afade=t=in:st=0:d=%.3f:curve=%s", fd, mapFFmpegFadeCurve(cl.FadeInCurve))
			}
			if cl.FadeOutMs > 0 {
				fd := clampF(float64(cl.FadeOutMs)/1000.0, 0.01, durSec)
				st := math.Max(0, durSec-fd)
				fmt.Fprintf(&chain, ",afade=t=out:st=%.3f:d=%.3f:curve=%s", st, fd, mapFFmpegFadeCurve(cl.FadeOutCurve))
			}
			if cl.StartMs > 0 {
				fmt.Fprintf(&chain, ",adelay=%d|%d", cl.StartMs, cl.StartMs)
			}
			fmt.Fprintf(&chain, "[%s]", lbl)
			filters = append(filters, chain.String())
			trackClipLabels = append(trackClipLabels, "["+lbl+"]")
		}
		if len(trackClipLabels) == 0 {
			continue
		}
		busLbl := fmt.Sprintf("abus_%d", tIdx)
		// Pad EVERY audio track bus to exact window duration BEFORE asplit and sidechaincompress
		// so ducked tracks never truncate early when a voiceover bus finishes before winDurSec.
		if len(trackClipLabels) == 1 {
			filters = append(filters, fmt.Sprintf("%sapad,atrim=0:%s[%s]", trackClipLabels[0], fmtSec(winDurSec), busLbl))
		} else {
			filters = append(filters, fmt.Sprintf("%samix=inputs=%d:duration=longest:normalize=0,apad,atrim=0:%s[%s]",
				strings.Join(trackClipLabels, ""), len(trackClipLabels), fmtSec(winDurSec), busLbl))
		}
		buses = append(buses, trackBus{
			TrackID:          tr.ID,
			Label:            busLbl,
			DuckUnderTrackID: tr.DuckUnderTrackID,
			DuckDB:           tr.DuckDB,
		})
	}

	if len(buses) == 0 {
		filters = append(filters, fmt.Sprintf("anullsrc=channel_layout=stereo:sample_rate=%d:d=%s[aout]",
			audioRate, fmtSec(winDurSec)))
	} else {
		busByID := map[string]*trackBus{}
		triggerNeeded := map[string]int{}
		for i := range buses {
			busByID[buses[i].TrackID] = &buses[i]
		}
		for _, b := range buses {
			if b.DuckUnderTrackID != "" && b.DuckUnderTrackID != b.TrackID {
				if _, ok := busByID[b.DuckUnderTrackID]; ok {
					triggerNeeded[b.DuckUnderTrackID]++
				}
			}
		}

		// Split trigger buses into main mix output + N sidechain trigger streams.
		triggerPads := map[string][]string{}
		mainMixLabels := make([]string, len(buses))
		for i, b := range buses {
			trigCount := triggerNeeded[b.TrackID]
			if trigCount > 0 {
				mainPad := b.Label + "_main"
				pads := make([]string, 0, trigCount+1)
				pads = append(pads, "["+mainPad+"]")
				trigList := make([]string, 0, trigCount)
				for k := 0; k < trigCount; k++ {
					tp := fmt.Sprintf("%s_trig_%d", b.Label, k)
					pads = append(pads, "["+tp+"]")
					trigList = append(trigList, tp)
				}
				filters = append(filters, fmt.Sprintf("[%s]asplit=%d%s", b.Label, len(pads), strings.Join(pads, "")))
				triggerPads[b.TrackID] = trigList
				mainMixLabels[i] = "[" + mainPad + "]"
			} else {
				mainMixLabels[i] = "[" + b.Label + "]"
			}
		}

		// Apply sidechaincompress on ducked tracks.
		thresh := cfg.TimelineAudioDuckThreshold
		if thresh <= 0 || thresh > 1 {
			thresh = defaultDuckThreshold
		}
		trigCursor := map[string]int{}
		for i, b := range buses {
			trigList, hasTrig := triggerPads[b.DuckUnderTrackID]
			if !hasTrig || len(trigList) == 0 {
				continue
			}
			idx := trigCursor[b.DuckUnderTrackID]
			if idx >= len(trigList) {
				continue
			}
			trigCursor[b.DuckUnderTrackID]++
			duckDB := b.DuckDB
			if duckDB >= 0 {
				duckDB = defaultDuckDB
			}
			ratio := math.Max(2.0, math.Min(20.0, math.Pow(10.0, math.Abs(duckDB)/20.0)))
			outLbl := fmt.Sprintf("%s_duck", b.Label)
			filters = append(filters, fmt.Sprintf("%s[%s]sidechaincompress=threshold=%.4f:ratio=%.2f:attack=20:release=250[%s]",
				mainMixLabels[i], trigList[idx], thresh, ratio, outLbl))
			mainMixLabels[i] = "[" + outLbl + "]"
		}

		if len(mainMixLabels) == 1 {
			filters = append(filters, fmt.Sprintf("%sapad,atrim=0:%s[aout]", mainMixLabels[0], fmtSec(winDurSec)))
		} else {
			filters = append(filters, fmt.Sprintf("%samix=inputs=%d:duration=longest:normalize=0,apad,atrim=0:%s[aout]",
				strings.Join(mainMixLabels, ""), len(mainMixLabels), fmtSec(winDurSec)))
		}
	}

	return ffmpegRenderPlan{
		InputArgs:    inputArgs,
		FilterScript: strings.Join(filters, ";\n"),
		ASSContent:   assContent,
	}
}

func buildASSScript(clips []domaineditor.Clip, outW, outH int) string {
	return buildASSScriptWithCaptions(clips, nil, outW, outH)
}

func buildASSScriptWithCaptions(clips []domaineditor.Clip, captions *domaineditor.CaptionTrack, outW, outH int) string {
	playResX, playResY := assPlayRes(outW, outH)
	var b strings.Builder
	b.WriteString("[Script Info]\n")
	b.WriteString("ScriptType: v4.00+\n")
	fmt.Fprintf(&b, "PlayResX: %d\n", playResX)
	fmt.Fprintf(&b, "PlayResY: %d\n", playResY)
	b.WriteString("WrapStyle: 2\n")
	b.WriteString("ScaledBorderAndShadow: yes\n\n")
	b.WriteString("[V4+ Styles]\n")
	b.WriteString("Format: Name, Fontname, Fontsize, PrimaryColour, SecondaryColour, OutlineColour, BackColour, Bold, Italic, Underline, StrikeOut, ScaleX, ScaleY, Spacing, Angle, BorderStyle, Outline, Shadow, Alignment, MarginL, MarginR, MarginV, Encoding\n")

	type dialogueLine struct {
		Style string
		Start string
		End   string
		Text  string
	}
	lines := make([]dialogueLine, 0, len(clips))

	for i, cl := range clips {
		st := cl.TextStyle
		if st == nil {
			continue
		}
		styleName := fmt.Sprintf("T_%d", i)
		font := sanitizeASSFontFamily(st.FontFamily)
		fontSize := st.FontSize
		if fontSize <= 0 {
			fontSize = maxInt(24, playResY/22)
		}
		boldFlag := 0
		if st.Bold {
			boldFlag = -1
		}
		opacity := 1.0
		if cl.Opacity != nil {
			opacity = math.Max(0, math.Min(1, *cl.Opacity))
		}
		styleOpacity := opacity
		if _, hasOpKF := findKeyframeTrack(cl.Keyframes, domaineditor.KeyframeOpacity); hasOpKF {
			styleOpacity = 1.0
		}
		primCol := hexColorToASS(st.Color, styleOpacity, "&H00FFFFFF")
		backCol := hexColorToASS(st.BgColor, styleOpacity*0.75, "&H80000000")
		borderStyle := 1
		outlineW := 2
		if strings.TrimSpace(st.BgColor) != "" {
			borderStyle = 3
			outlineW = 8
		}
		fmt.Fprintf(&b, "Style: %s,%s,%d,%s,&H000000FF,&H00000000,%s,%d,0,0,0,100,100,0,0,%d,%d,0,2,40,40,48,1\n",
			styleName, font, fontSize, primCol, backCol, boldFlag, borderStyle, outlineW)

		if hasTextKeyframes(cl) {
			for _, dl := range buildTextKeyframeDialogues(cl, styleName, playResX, playResY) {
				lines = append(lines, dialogueLine{
					Style: styleName,
					Start: dl.Start,
					End:   dl.End,
					Text:  dl.Text,
				})
			}
			continue
		}

		txt := escapeASSText(st.Text)
		var tags strings.Builder
		if st.PosX != nil || st.PosY != nil {
			px := float64(playResX) * 0.5
			py := float64(playResY) * 0.85
			if st.PosX != nil {
				if *st.PosX <= 1.0 {
					px = *st.PosX * float64(playResX)
				} else {
					px = *st.PosX
				}
			}
			if st.PosY != nil {
				if *st.PosY <= 1.0 {
					py = *st.PosY * float64(playResY)
				} else {
					py = *st.PosY
				}
			}
			fmt.Fprintf(&tags, `\an5\pos(%.1f,%.1f)`, px, py)
		}
		if cl.FadeInMs > 0 || cl.FadeOutMs > 0 {
			fIn := maxInt64(0, minInt64(cl.FadeInMs, cl.DurationMs))
			fOut := maxInt64(0, minInt64(cl.FadeOutMs, cl.DurationMs))
			fmt.Fprintf(&tags, `\fad(%d,%d)`, fIn, fOut)
		}
		if tags.Len() > 0 {
			txt = fmt.Sprintf("{%s}%s", tags.String(), txt)
		}
		lines = append(lines, dialogueLine{
			Style: styleName,
			Start: formatASSTime(cl.StartMs),
			End:   formatASSTime(cl.StartMs + cl.DurationMs),
			Text:  txt,
		})
	}

	capStyle, capEvents := buildCaptionEventsASS(captions, playResX, playResY)
	if capStyle != "" {
		b.WriteString(capStyle + "\n")
	}

	b.WriteString("\n[Events]\n")
	b.WriteString("Format: Layer, Start, End, Style, Name, MarginL, MarginR, MarginV, Effect, Text\n")
	for _, dl := range lines {
		fmt.Fprintf(&b, "Dialogue: 0,%s,%s,%s,,0,0,0,,%s\n", dl.Start, dl.End, dl.Style, dl.Text)
	}
	for _, ce := range capEvents {
		b.WriteString(ce + "\n")
	}
	return b.String()
}

func isForbiddenWindowSplit(tracks []domaineditor.Track, p int64) bool {
	for _, tr := range tracks {
		if tr.Kind != domaineditor.TrackVideo || tr.Hidden {
			continue
		}
		clips := slices.Clone(tr.Clips)
		slices.SortStableFunc(clips, func(a, b domaineditor.Clip) int {
			return cmp.Compare(a.StartMs, b.StartMs)
		})
		for i, cl := range clips {
			if cl.TransitionIn == nil || cl.TransitionIn.DurationMs <= 0 {
				continue
			}
			transEnd := minInt64(cl.StartMs+cl.DurationMs, cl.StartMs+cl.TransitionIn.DurationMs)
			if p > cl.StartMs && p < transEnd {
				return true
			}
			if i > 0 {
				prevEnd := clips[i-1].StartMs + clips[i-1].DurationMs
				gap := cl.StartMs - prevEnd
				if gap >= -1 && gap <= 50 {
					// Never split between an xfade pair or inside its transition window.
					lo := minInt64(prevEnd, cl.StartMs)
					if p >= lo && p < transEnd {
						return true
					}
				}
			}
		}
	}
	return false
}

// planExportWindows splits long multi-clip timelines into windows with at most maxClips external inputs.
func planExportWindows(tracks []domaineditor.Track, rangeStart, rangeEnd int64, maxClips int) []timedWindow {
	if rangeEnd <= rangeStart {
		return nil
	}
	if maxClips <= 0 {
		maxClips = maxDirectFFmpegClips
	}
	if countWindowMediaClips(tracks, rangeStart, rangeEnd) <= maxClips {
		return []timedWindow{{
			StartMs: rangeStart,
			EndMs:   rangeEnd,
			Tracks:  sliceTracksWindow(tracks, rangeStart, rangeEnd),
		}}
	}

	// Collect candidate split points from clip start/end edges within [rangeStart, rangeEnd].
	ptSet := map[int64]bool{rangeStart: true, rangeEnd: true}
	for _, tr := range tracks {
		for _, cl := range tr.Clips {
			s := cl.StartMs
			e := cl.StartMs + cl.DurationMs
			if s > rangeStart && s < rangeEnd && !isForbiddenWindowSplit(tracks, s) {
				ptSet[s] = true
			}
			if e > rangeStart && e < rangeEnd && !isForbiddenWindowSplit(tracks, e) {
				ptSet[e] = true
			}
		}
	}
	pts := make([]int64, 0, len(ptSet))
	for p := range ptSet {
		pts = append(pts, p)
	}
	slices.Sort(pts)

	var windows []timedWindow
	curIdx := 0
	for curIdx < len(pts)-1 {
		wStart := pts[curIdx]
		bestEndIdx := curIdx + 1
		for nextIdx := curIdx + 1; nextIdx < len(pts); nextIdx++ {
			if countWindowMediaClips(tracks, wStart, pts[nextIdx]) <= maxClips {
				bestEndIdx = nextIdx
			} else {
				break
			}
		}
		wEnd := pts[bestEndIdx]
		windows = append(windows, timedWindow{
			StartMs: wStart,
			EndMs:   wEnd,
			Tracks:  sliceTracksWindow(tracks, wStart, wEnd),
		})
		curIdx = bestEndIdx
	}
	return windows
}

func countWindowMediaClips(tracks []domaineditor.Track, wStart, wEnd int64) int {
	n := 0
	for _, tr := range tracks {
		if tr.Kind == domaineditor.TrackVideo && tr.Hidden {
			continue
		}
		if tr.Kind == domaineditor.TrackAudio && tr.Muted {
			continue
		}
		for _, cl := range tr.Clips {
			if cl.StartMs+cl.DurationMs <= wStart || cl.StartMs >= wEnd {
				continue
			}
			if cl.Kind == domaineditor.ClipVideo || cl.Kind == domaineditor.ClipAudio || cl.Kind == domaineditor.ClipImage {
				n++
			}
		}
	}
	return n
}

func cloneClipDeep(cl domaineditor.Clip) domaineditor.Clip {
	ncl := cl
	if cl.Opacity != nil {
		v := *cl.Opacity
		ncl.Opacity = &v
	}
	if cl.Speed != nil {
		v := *cl.Speed
		ncl.Speed = &v
	}
	if cl.TextStyle != nil {
		ts := *cl.TextStyle
		if cl.TextStyle.PosX != nil {
			v := *cl.TextStyle.PosX
			ts.PosX = &v
		}
		if cl.TextStyle.PosY != nil {
			v := *cl.TextStyle.PosY
			ts.PosY = &v
		}
		ncl.TextStyle = &ts
	}
	if cl.SpeedRamp != nil {
		sr := *cl.SpeedRamp
		sr.Points = slices.Clone(cl.SpeedRamp.Points)
		ncl.SpeedRamp = &sr
	}
	if cl.Grade != nil {
		g := *cl.Grade
		if cl.Grade.LUTIntensity != nil {
			v := *cl.Grade.LUTIntensity
			g.LUTIntensity = &v
		}
		ncl.Grade = &g
	}
	if cl.Transform != nil {
		tr := *cl.Transform
		if cl.Transform.ZoomMove != nil {
			zm := *cl.Transform.ZoomMove
			tr.ZoomMove = &zm
		}
		ncl.Transform = &tr
	}
	if cl.TransitionIn != nil {
		tr := *cl.TransitionIn
		ncl.TransitionIn = &tr
	}
	if len(cl.Keyframes) > 0 {
		ncl.Keyframes = domaineditor.CloneKeyframeTracks(cl.Keyframes)
	}
	return ncl
}

func sliceSpeedRampSubrange(cl domaineditor.Clip, origDur, cutFront, cutBack int64) *domaineditor.SpeedRamp {
	if cl.SpeedRamp == nil || len(cl.SpeedRamp.Points) == 0 || origDur <= 0 {
		return cl.SpeedRamp
	}
	var r0, r1 float64
	if cl.Reversed {
		r0 = clampF(float64(cutBack)/float64(origDur), 0, 1)
		r1 = clampF(float64(origDur-cutFront)/float64(origDur), 0, 1)
	} else {
		r0 = clampF(float64(cutFront)/float64(origDur), 0, 1)
		r1 = clampF(float64(origDur-cutBack)/float64(origDur), 0, 1)
	}
	const samples = 16
	pts := make([]domaineditor.SpeedRampPoint, samples+1)
	for i := 0; i <= samples; i++ {
		u := float64(i) / float64(samples)
		origRatio := r0 + (r1-r0)*u
		pts[i] = domaineditor.SpeedRampPoint{
			TimeRatio: u,
			Speed:     domaineditor.EvaluateSpeedRamp(cl.Speed, cl.SpeedRamp, origRatio),
		}
	}
	return &domaineditor.SpeedRamp{
		Ease:   "linear",
		Points: pts,
	}
}

func sliceTracksWindow(tracks []domaineditor.Track, wStart, wEnd int64) []domaineditor.Track {
	out := make([]domaineditor.Track, 0, len(tracks))
	for _, tr := range tracks {
		ntr := tr
		ntr.Clips = nil
		for _, cl := range tr.Clips {
			clipEnd := cl.StartMs + cl.DurationMs
			ovStart := maxInt64(cl.StartMs, wStart)
			ovEnd := minInt64(clipEnd, wEnd)
			if ovEnd <= ovStart {
				continue
			}
			origDur := cl.DurationMs
			cutFront := ovStart - cl.StartMs
			cutBack := clipEnd - ovEnd

			ncl := cloneClipDeep(cl)
			ncl.StartMs = ovStart - wStart
			ncl.DurationMs = ovEnd - ovStart

			if (cl.Kind == domaineditor.ClipVideo || cl.Kind == domaineditor.ClipAudio) && !cl.Freeze {
				if cl.Reversed {
					ncl.SourceStartMs = domaineditor.SpeedRampSourceOffsetMs(cl, origDur-cutBack)
				} else {
					ncl.SourceStartMs = domaineditor.SpeedRampSourceOffsetMs(cl, cutFront)
				}
				if cl.SpeedRamp != nil && len(cl.SpeedRamp.Points) > 0 && (cutFront > 0 || cutBack > 0) {
					ncl.SpeedRamp = sliceSpeedRampSubrange(cl, origDur, cutFront, cutBack)
				}
			}

			if cutFront > 0 {
				ncl.TransitionIn = nil
				if cl.FadeInMs > cutFront {
					ncl.FadeInMs = cl.FadeInMs - cutFront
				} else {
					ncl.FadeInMs = 0
				}
			}
			if cutBack > 0 {
				if cl.FadeOutMs > cutBack {
					ncl.FadeOutMs = cl.FadeOutMs - cutBack
				} else {
					ncl.FadeOutMs = 0
				}
			}
			ncl.FadeInMs = minInt64(ncl.FadeInMs, ncl.DurationMs)
			ncl.FadeOutMs = minInt64(ncl.FadeOutMs, ncl.DurationMs)

			if ncl.Transform != nil && ncl.Transform.ZoomMove != nil && ncl.Transform.ZoomMove.Enabled && (cutFront > 0 || cutBack > 0) && origDur > 0 {
				zm := ncl.Transform.ZoomMove
				u0 := clampF(float64(cutFront)/float64(origDur), 0, 1)
				u1 := clampF(float64(origDur-cutBack)/float64(origDur), 0, 1)
				s0 := zm.StartScale
				if s0 <= 0 {
					s0 = 1.0
				}
				s1 := zm.EndScale
				if s1 <= 0 {
					s1 = s0
				}
				lerp := func(a, b, u float64) float64 { return a + (b-a)*u }
				origSX, origEX := zm.StartX, zm.EndX
				origSY, origEY := zm.StartY, zm.EndY
				zm.StartScale = lerp(s0, s1, u0)
				zm.EndScale = lerp(s0, s1, u1)
				zm.StartX = lerp(origSX, origEX, u0)
				zm.EndX = lerp(origSX, origEX, u1)
				zm.StartY = lerp(origSY, origEY, u0)
				zm.EndY = lerp(origSY, origEY, u1)
			}
			if len(cl.Keyframes) > 0 && (cutFront > 0 || cutBack > 0) {
				ncl.Keyframes = domaineditor.ShiftKeyframesForTrim(cl.Keyframes, cutFront, ncl.DurationMs)
			}

			ntr.Clips = append(ntr.Clips, ncl)
		}
		out = append(out, ntr)
	}
	return out
}

func parseResolutionWxH(s string, maxDim int) (int, int, error) {
	parts := strings.Split(strings.ToLower(strings.TrimSpace(s)), "x")
	if len(parts) != 2 {
		return 0, 0, engine.Invalid(fmt.Sprintf("invalid resolution %q (expected WxH)", s))
	}
	w, errW := strconv.Atoi(strings.TrimSpace(parts[0]))
	h, errH := strconv.Atoi(strings.TrimSpace(parts[1]))
	if errW != nil || errH != nil || w < domaineditor.MinDim || h < domaineditor.MinDim || w > maxDim || h > maxDim {
		return 0, 0, engine.Invalid(fmt.Sprintf("resolution %q dimensions must be within %d..%d", s, domaineditor.MinDim, maxDim))
	}
	return w - (w % 2), h - (h % 2), nil
}

func hexColorToFFmpeg(hex string) string {
	m := reHexColor.FindStringSubmatch(strings.TrimSpace(hex))
	if len(m) != 2 {
		return "0x000000"
	}
	return "0x" + m[1][:6]
}

func hexColorToASS(hex string, opacity float64, fallback string) string {
	m := reHexColor.FindStringSubmatch(strings.TrimSpace(hex))
	if len(m) != 2 {
		return fallback
	}
	digits := strings.ToUpper(m[1])
	rr, gg, bb := digits[0:2], digits[2:4], digits[4:6]
	alphaByte := int(math.Round((1.0 - math.Max(0, math.Min(1, opacity))) * 255.0))
	if len(digits) == 8 {
		if parsedA, err := strconv.ParseInt(digits[6:8], 16, 32); err == nil {
			effOpacity := (float64(parsedA) / 255.0) * math.Max(0, math.Min(1, opacity))
			alphaByte = int(math.Round((1.0 - effOpacity) * 255.0))
		}
	}
	return fmt.Sprintf("&H%02X%s%s%s", alphaByte, bb, gg, rr)
}

func escapeFFmpegFilterPath(p string) string {
	cleaned := strings.NewReplacer("\r", "", "\n", "", "\x00", "").Replace(strings.TrimSpace(p))
	slashed := filepath.ToSlash(filepath.Clean(cleaned))
	return strings.NewReplacer(`\`, `\\`, ":", `\:`, "=", `\=`, "'", `'\\\''`).Replace(slashed)
}

func formatASSTime(ms int64) string {
	if ms < 0 {
		ms = 0
	}
	cs := (ms / 10) % 100
	totalSec := ms / 1000
	sec := totalSec % 60
	min := (totalSec / 60) % 60
	hr := totalSec / 3600
	return fmt.Sprintf("%d:%02d:%02d.%02d", hr, min, sec, cs)
}

func fmtSec(sec float64) string {
	if sec < 0 {
		sec = 0
	}
	return fmt.Sprintf("%.3f", sec)
}

func lastLines(s string, maxLines int) string {
	lines := strings.Split(strings.TrimSpace(s), "\n")
	if len(lines) <= maxLines {
		return strings.Join(lines, "\n")
	}
	return strings.Join(lines[len(lines)-maxLines:], "\n")
}

func randomHex(nBytes int) string {
	buf := make([]byte, nBytes)
	_, _ = rand.Read(buf)
	return hex.EncodeToString(buf)
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}

func maxInt64(a, b int64) int64 {
	if a > b {
		return a
	}
	return b
}

func minInt64(a, b int64) int64 {
	if a < b {
		return a
	}
	return b
}
