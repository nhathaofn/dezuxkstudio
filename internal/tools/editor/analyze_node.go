package editor

import (
	"app/internal/tools/mediautil"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"app/internal/apperr"
	"app/internal/config"
	"app/internal/contracts"
	domainbinaries "app/internal/domain/binaries"
	domaineditor "app/internal/domain/editor"
	domainmedia "app/internal/domain/mediagen"
	"app/internal/engine"
	"app/internal/lookup"
	"app/internal/progress"
	"app/internal/runner"
)

// cloudSTTDirectMaxBytes caps raw audio uploads sent directly to Cloud STT providers;
// larger files and video containers are transcoded to compact mono 16kHz audio first.
const cloudSTTDirectMaxBytes int64 = 20 << 20

// MediaGenerator provides optional multimodal LLM and STT capabilities to editor analysis nodes.
type MediaGenerator interface {
	GenerateText(ctx context.Context, req domainmedia.TextRequest) (domainmedia.TextResult, error)
	TranscribeAudio(ctx context.Context, req domainmedia.STTRequest) (domainmedia.STTResult, error)
}

var sceneTagsJSONSchema = json.RawMessage(`{
	"type": "object",
	"additionalProperties": false,
	"required": ["scene_tags", "notes"],
	"properties": {
		"scene_tags": {"type": "array", "items": {"type": "string"}},
		"notes": {"type": "string"}
	}
}`)

// NewAnalyzeNode constructs tool.editor_analyze covering Beats DSP, Hybrid STT, Vision Scene Tags, and EBU R128 Auto-Level.
func NewAnalyzeNode(o Options) engine.Node {
	spec := engine.Spec{
		Type:        contracts.NodeTypeEditorAnalyze,
		Provider:    "editor",
		Label:       "Analyze Editor Media",
		Description: "Runs local Beat Detection DSP, Hybrid Speech-to-Text captions, Multimodal Vision scene tagging, or EBU R128 loudness analysis.",
		Inputs: []engine.Port{
			{Name: "media_path", Label: "Media File Path", Type: engine.PortText},
		},
		Outputs: []engine.Port{
			{Name: "analysis", Label: "Analysis Result", Type: engine.PortText},
		},
		Params: []engine.Param{
			{Name: "mode", Label: "Analysis Mode", Kind: engine.ParamSelect, Options: []string{"beats", "transcript", "scene_tags", "auto_level"}, Default: "beats"},
			{Name: "engine", Label: "STT Engine", Kind: engine.ParamSelect, Options: []string{"auto", "provider", "whisper_cpp"}, Default: "auto"},
			{Name: "language", Label: "Language Hint", Kind: engine.ParamText},
			{Name: "model_ref", Label: "Provider Model Ref", Kind: engine.ParamText},
		},
	}
	return engine.Typed[contracts.EditorAnalyzeInput, contracts.EditorAnalyzeOutput](spec, func(ctx context.Context, in contracts.EditorAnalyzeInput) (contracts.EditorAnalyzeOutput, error) {
		return runAnalyze(ctx, o, in)
	})
}

func runAnalyze(ctx context.Context, o Options, in contracts.EditorAnalyzeInput) (contracts.EditorAnalyzeOutput, error) {
	mode := strings.TrimSpace(in.Mode)
	mediaPath, err := anchorAnalyzeMediaPath(ctx, o, in.MediaPath)
	if err != nil {
		return contracts.EditorAnalyzeOutput{}, err
	}
	if err := engine.CheckFile(ctx, mediaPath, false); err != nil {
		return contracts.EditorAnalyzeOutput{}, err
	}
	info, err := os.Stat(mediaPath)
	if err != nil || info.IsDir() {
		return contracts.EditorAnalyzeOutput{}, apperr.Validation("media file not found").WithMsg("errors.editor.media_missing", nil)
	}

	editorCfg := config.ResolveEditorConfig(o.EditorConfig)
	resolveOptionalBin := func(id domainbinaries.BinaryID, fallbackExe string) string {
		if o.Binaries != nil {
			if p, _, _, err := o.Binaries.Resolve(ctx, id); err == nil && strings.TrimSpace(p) != "" {
				return p
			}
		}
		if p, _, ok := lookup.First(lookup.Candidate[string]{Source: "path", Find: lookup.OnPath(fallbackExe)}); ok {
			return p
		}
		return ""
	}

	defer progress.KeepAlive(ctx)()

	switch mode {
	case "beats":
		progress.Report(ctx, progress.Update{Percent: 20, Message: "Analyzing audio beat grid…", Key: "editor.progress.analyzing_beats"})
		ffmpegPath := resolveOptionalBin(domainbinaries.IDFFmpeg, "ffmpeg")
		beats, err := detectBeatsFFmpeg(ctx, ffmpegPath, mediaPath, editorCfg.WaveformTimeout)
		if err != nil {
			return contracts.EditorAnalyzeOutput{}, err
		}
		progress.Report(ctx, progress.Update{Percent: 100, Message: "Beat detection complete", Key: "editor.progress.complete"})
		return contracts.EditorAnalyzeOutput{
			Mode:    "beats",
			Beats:   &beats,
			Summary: fmt.Sprintf("Detected %.1f BPM (%d beats, %d bars)", beats.BPM, len(beats.BeatsMs), len(beats.BarsMs)),
		}, nil

	case "auto_level":
		ffmpegPath := resolveOptionalBin(domainbinaries.IDFFmpeg, "ffmpeg")
		lufs, err := MeasureClipLoudnessLUFSWithConfig(ctx, ffmpegPath, mediaPath, in.SrcStartMs, in.DurationMs, o.EditorConfig)
		if err != nil {
			return contracts.EditorAnalyzeOutput{}, err
		}
		return contracts.EditorAnalyzeOutput{
			Mode:           "auto_level",
			IntegratedLUFS: &lufs,
			Summary:        fmt.Sprintf("Measured integrated loudness: %.1f LUFS", lufs),
		}, nil

	case "transcript":
		progress.Report(ctx, progress.Update{Percent: 20, Message: "Transcribing speech to timed captions…", Key: "editor.progress.analyzing_transcript"})
		engineReq := strings.TrimSpace(in.Engine)
		if engineReq == "" {
			engineReq = "auto"
		}
		ffmpegPath := resolveOptionalBin(domainbinaries.IDFFmpeg, "ffmpeg")
		whisperExe := resolveOptionalBin(domainbinaries.IDWhisperCpp, "whisper-cli")
		whisperModel, err := resolveWhisperModelFile(ctx, o.ToolsDir, in.WhisperModelPath)
		if err != nil {
			return contracts.EditorAnalyzeOutput{}, err
		}

		useLocal := engineReq == "whisper_cpp" || (engineReq == "auto" && whisperExe != "" && whisperModel != "")
		var transcript domaineditor.MediaTranscriptAnalysis
		if useLocal {
			scratchParent, sErr := resolveAnalyzeScratchParent(ctx, o, mediaPath, true)
			if sErr != nil {
				return contracts.EditorAnalyzeOutput{}, sErr
			}
			tr, err := transcribeWithWhisperCpp(ctx, ffmpegPath, whisperExe, whisperModel, mediaPath, in.Language, scratchParent, editorCfg.ProxyTimeout)
			if err != nil {
				return contracts.EditorAnalyzeOutput{}, err
			}
			transcript = tr
		} else {
			if o.MediaGen == nil {
				return contracts.EditorAnalyzeOutput{}, apperr.Unavailable("no active STT API provider or local whisper.cpp model configured").
					WithMsg("errors.editor.stt_unavailable", nil)
			}
			sttAudioPath := mediaPath
			ext := strings.ToLower(filepath.Ext(mediaPath))
			if isVideoMediaExt(ext) || info.Size() > cloudSTTDirectMaxBytes {
				extractedPath, scratchDir, exErr := extractAudioForCloudSTT(ctx, o, ffmpegPath, mediaPath, editorCfg.ProxyTimeout)
				if exErr != nil {
					return contracts.EditorAnalyzeOutput{}, exErr
				}
				defer func() { _ = os.RemoveAll(scratchDir) }()
				sttAudioPath = extractedPath
			}
			res, err := o.MediaGen.TranscribeAudio(ctx, domainmedia.STTRequest{
				AudioPath: sttAudioPath,
				ModelRef:  in.ModelRef,
				Language:  in.Language,
			})
			if err != nil {
				return contracts.EditorAnalyzeOutput{}, err
			}
			transcript = convertSTTResultToTranscript(res)
		}
		progress.Report(ctx, progress.Update{Percent: 100, Message: "Transcript ready", Key: "editor.progress.complete"})
		return contracts.EditorAnalyzeOutput{
			Mode:       "transcript",
			Transcript: &transcript,
			Summary:    fmt.Sprintf("Transcribed %d caption blocks via %s", len(transcript.Blocks), transcript.Engine),
		}, nil

	case "scene_tags":
		progress.Report(ctx, progress.Update{Percent: 20, Message: "Indexing visual scenes & notes…", Key: "editor.progress.analyzing_scenes"})
		if o.MediaGen == nil {
			return contracts.EditorAnalyzeOutput{}, apperr.Unavailable("AI text/vision provider is unavailable").WithMsg("errors.editor.vision_unavailable", nil)
		}

		imgInput := mediaPath
		ext := strings.ToLower(filepath.Ext(mediaPath))
		if !isImageMediaExt(ext) {
			ffmpegPath := resolveOptionalBin(domainbinaries.IDFFmpeg, "ffmpeg")
			if ffmpegPath == "" {
				return contracts.EditorAnalyzeOutput{}, apperr.Unavailable("ffmpeg is required to sample video contact sheet").WithMsg("errors.studio.ffmpeg_missing", nil)
			}
			scratchParent, sErr := resolveAnalyzeScratchParent(ctx, o, mediaPath, true)
			if sErr != nil {
				return contracts.EditorAnalyzeOutput{}, sErr
			}
			tmpDir, err := createScratchSubdir(scratchParent, "dezuxk-scene-*")
			if err != nil {
				return contracts.EditorAnalyzeOutput{}, err
			}
			defer func() { _ = os.RemoveAll(tmpDir) }()

			sheetPath := filepath.Join(tmpDir, "contact_sheet.jpg")
			if err := engine.CheckFile(ctx, sheetPath, true); err != nil {
				return contracts.EditorAnalyzeOutput{}, err
			}
			runCtx, cancel := context.WithTimeout(ctx, editorCfg.ExtractFrameTimeout)
			defer cancel()
			filter := "fps=1,scale=320:-1,tile=3x3"
			if exe := resolveOptionalBin(domainbinaries.IDFFprobe, "ffprobe"); exe != "" {
				if meta, e := mediautil.ProbeFile(runCtx, exe, mediaPath); e == nil && meta.DurationSec > 0 {
					filter = fmt.Sprintf("fps=9/%.6f,scale=320:-1,tile=3x3", meta.DurationSec)
				}
			}
			if _, err := runner.RunWithOptions(runCtx, ffmpegPath, []string{
				"-y", "-i", mediaPath, "-vf", filter, "-frames:v", "1", "-q:v", "3", sheetPath,
			}, runner.RunOptions{}); err != nil {
				return contracts.EditorAnalyzeOutput{}, apperr.Wrap(apperr.CodeInternal, "generate scene contact sheet", err)
			}
			st, sErr := os.Stat(sheetPath)
			if sErr != nil || st.Size() <= 0 {
				return contracts.EditorAnalyzeOutput{}, apperr.Wrap(apperr.CodeInternal, "generate scene contact sheet", sErr)
			}
			imgInput = sheetPath
		}

		res, err := o.MediaGen.GenerateText(ctx, domainmedia.TextRequest{
			ModelRef:       in.ModelRef,
			SystemPrompt:   "Analyze this visual contact sheet for a video editor media bin. Return concise searchable keywords in scene_tags (lighting, location, subject, mood, shot type) and a 1-2 sentence editorial note.",
			UserPrompt:     "Inspect this clip contact sheet and provide searchable scene_tags and concise notes.",
			ImageInputs:    []string{imgInput},
			JSONSchemaName: "scene_tags_notes",
			JSONSchema:     sceneTagsJSONSchema,
		})
		if err != nil {
			return contracts.EditorAnalyzeOutput{}, err
		}
		var outParsed struct {
			SceneTags []string `json:"scene_tags"`
			Notes     string   `json:"notes"`
		}
		if len(res.ParsedJSON) > 0 {
			_ = json.Unmarshal(res.ParsedJSON, &outParsed)
		} else {
			_ = json.Unmarshal([]byte(res.Text), &outParsed)
		}
		progress.Report(ctx, progress.Update{Percent: 100, Message: "Scene indexing complete", Key: "editor.progress.complete"})
		return contracts.EditorAnalyzeOutput{
			Mode:      "scene_tags",
			SceneTags: outParsed.SceneTags,
			Notes:     strings.TrimSpace(outParsed.Notes),
			Summary:   fmt.Sprintf("Tagged %d scene keywords", len(outParsed.SceneTags)),
		}, nil

	default:
		return contracts.EditorAnalyzeOutput{}, apperr.Validation(fmt.Sprintf("unsupported analysis mode %q", mode))
	}
}

func resolveAnalyzeBaseDir(o Options) string {
	if o.WorkspaceTreeFunc != nil {
		tree := o.WorkspaceTreeFunc()
		for _, cand := range []string{tree.EditorDir, tree.WorkspaceDir, tree.MediaDir} {
			if t := strings.TrimSpace(cand); t != "" {
				return t
			}
		}
	}
	for _, cand := range []string{o.WorkspaceDir, o.MediaDir} {
		if t := strings.TrimSpace(cand); t != "" {
			return t
		}
	}
	return ""
}

func anchorAnalyzeMediaPath(ctx context.Context, o Options, raw string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", apperr.Validation("media_path is required")
	}
	if strings.ContainsRune(trimmed, 0) {
		return "", apperr.Validation("media_path contains invalid characters")
	}
	clean := filepath.Clean(filepath.FromSlash(trimmed))
	if clean == "" || clean == "." {
		return "", apperr.Validation("media_path is required")
	}
	if filepath.IsAbs(clean) {
		return clean, nil
	}
	if filepath.VolumeName(clean) != "" {
		return "", apperr.Validation("relative drive paths are not allowed")
	}
	base := resolveAnalyzeBaseDir(o)
	if base == "" || base == "." || !filepath.IsAbs(base) {
		if engine.HasFileGuard(ctx) {
			return "", apperr.Validation("relative path requires a configured workspace directory").
				WithMsg("errors.editor.workspace_unconfigured", nil)
		}
		if base != "" && base != "." {
			if absBase, err := filepath.Abs(base); err == nil {
				return filepath.Clean(filepath.Join(absBase, clean)), nil
			}
		}
		abs, err := filepath.Abs(clean)
		if err != nil {
			return "", apperr.Validation("invalid relative media_path")
		}
		return filepath.Clean(abs), nil
	}
	return filepath.Clean(filepath.Join(base, clean)), nil
}

func resolveAnalyzeScratchParent(ctx context.Context, o Options, mediaPath string, requireGuardSafe bool) (string, error) {
	if base := resolveAnalyzeBaseDir(o); base != "" {
		cacheRoot := filepath.Join(base, ".cache")
		if requireGuardSafe && engine.HasFileGuard(ctx) {
			if err := engine.CheckFile(ctx, cacheRoot, true); err != nil {
				return "", err
			}
		}
		return cacheRoot, nil
	}
	if requireGuardSafe && engine.HasFileGuard(ctx) && strings.TrimSpace(mediaPath) != "" {
		cacheRoot := filepath.Join(filepath.Dir(mediaPath), ".cache")
		if err := engine.CheckFile(ctx, cacheRoot, true); err != nil {
			return "", err
		}
		return cacheRoot, nil
	}
	return "", nil
}

func extractAudioForCloudSTT(
	ctx context.Context,
	o Options,
	ffmpegPath string,
	mediaPath string,
	timeout time.Duration,
) (audioPath, scratchDir string, err error) {
	if strings.TrimSpace(ffmpegPath) == "" {
		return "", "", apperr.Unavailable("ffmpeg binary is required to extract audio for speech transcription").
			WithMsg("errors.studio.ffmpeg_missing", nil)
	}
	scratchParent, err := resolveAnalyzeScratchParent(ctx, o, mediaPath, true)
	if err != nil {
		return "", "", err
	}
	tmpDir, err := createScratchSubdir(scratchParent, "dezuxk-stt-*")
	if err != nil {
		return "", "", err
	}
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.RemoveAll(tmpDir)
		}
	}()

	outAudio := filepath.Join(tmpDir, "stt_audio.m4a")
	if err := engine.CheckFile(ctx, outAudio, true); err != nil {
		return "", "", err
	}
	if timeout <= 0 {
		timeout = config.ResolveEditorConfig(o.EditorConfig).ProxyTimeout
	}
	runCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	if _, err := runner.RunWithOptions(runCtx, ffmpegPath, []string{
		"-y", "-v", "error", "-i", mediaPath,
		"-vn", "-ac", "1", "-ar", "16000", "-c:a", "aac", "-b:a", "64k", "-movflags", "+faststart",
		outAudio,
	}, runner.RunOptions{}); err != nil {
		return "", "", apperr.Wrap(apperr.CodeInternal, "extract audio for speech transcription", err)
	}
	st, err := os.Stat(outAudio)
	if err != nil || st.Size() <= 0 {
		return "", "", apperr.Wrap(apperr.CodeInternal, "extracted speech audio is missing or empty", err)
	}
	cleanup = false
	return outAudio, tmpDir, nil
}

func isImageMediaExt(ext string) bool {
	switch strings.ToLower(strings.TrimSpace(ext)) {
	case ".png", ".jpg", ".jpeg", ".webp":
		return true
	default:
		return false
	}
}

func isVideoMediaExt(ext string) bool {
	switch strings.ToLower(strings.TrimSpace(ext)) {
	case ".mp4", ".mov", ".mkv", ".avi", ".webm", ".m4v", ".wmv", ".flv", ".mpg", ".mpeg", ".ts", ".3gp", ".mxf":
		return true
	default:
		return false
	}
}

func convertSTTResultToTranscript(res domainmedia.STTResult) domaineditor.MediaTranscriptAnalysis {
	var allWords []domaineditor.CaptionWord
	for _, seg := range res.Segments {
		if len(seg.Words) > 0 {
			for _, w := range seg.Words {
				allWords = append(allWords, domaineditor.CaptionWord{
					Text:    strings.TrimSpace(w.Word),
					StartMs: int64(w.StartSec * 1000.0),
					EndMs:   int64(w.EndSec * 1000.0),
				})
			}
		} else if strings.TrimSpace(seg.Text) != "" {
			allWords = append(allWords, splitWordsWithTiming(seg.Text, int64(seg.StartSec*1000.0), int64(seg.EndSec*1000.0))...)
		}
	}
	blocks := GroupWordsIntoCaptionBlocks(allWords)
	out := domaineditor.MediaTranscriptAnalysis{
		Language: res.Language,
		Engine:   "provider:" + res.Provider,
		Text:     res.Text,
		Blocks:   blocks,
	}
	_ = out.Normalize()
	return out
}
