package editor

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"app/internal/apperr"
	"app/internal/config"
	domaineditor "app/internal/domain/editor"
	"app/internal/engine"
	"app/internal/fsutil"
	"app/internal/resources"
	"app/internal/runner"
)

type whisperCppToken struct {
	Text    string `json:"text"`
	Offsets struct {
		From int64 `json:"from"`
		To   int64 `json:"to"`
	} `json:"offsets"`
}

type whisperCppSegment struct {
	Text    string `json:"text"`
	Offsets struct {
		From int64 `json:"from"`
		To   int64 `json:"to"`
	} `json:"offsets"`
	Tokens []whisperCppToken `json:"tokens"`
}

type whisperCppJSONDoc struct {
	Result struct {
		Language string `json:"language"`
	} `json:"result"`
	Transcription []whisperCppSegment `json:"transcription"`
}

// ParseWhisperCppJSON converts whisper.cpp `-ojf` full JSON output into normalized word-level caption blocks.
func ParseWhisperCppJSON(raw []byte) (domaineditor.MediaTranscriptAnalysis, error) {
	var parsed whisperCppJSONDoc
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return domaineditor.MediaTranscriptAnalysis{}, fmt.Errorf("parse whisper.cpp json: %w", err)
	}

	var allWords []domaineditor.CaptionWord
	var fallbackTexts []string

	// Hoist BPE token accumulation across segment boundaries so multi-token words
	// (such as Vietnamese diacritics) split across adjacent segments reassemble cleanly.
	curText := ""
	var curStart, curEnd int64
	flushCur := func() {
		clean := strings.TrimSpace(curText)
		if clean != "" {
			if curEnd <= curStart {
				curEnd = curStart + 80
			}
			allWords = append(allWords, domaineditor.CaptionWord{
				Text:    clean,
				StartMs: maxInt64(0, curStart),
				EndMs:   maxInt64(curStart+40, curEnd),
			})
		}
		curText = ""
	}

	for _, seg := range parsed.Transcription {
		segTxt := strings.TrimSpace(seg.Text)
		if segTxt != "" {
			fallbackTexts = append(fallbackTexts, segTxt)
		}
		if len(seg.Tokens) == 0 {
			flushCur()
			allWords = append(allWords, splitWordsWithTiming(segTxt, seg.Offsets.From, seg.Offsets.To)...)
			continue
		}

		for _, tok := range seg.Tokens {
			rawTok := tok.Text
			if rawTok == "" || strings.HasPrefix(rawTok, "[_") {
				continue
			}
			hasLeadingSpace := startsWithSpace(rawTok)
			startsNew := curText == "" || hasLeadingSpace || isPunctOnly(rawTok)
			if startsNew && curText != "" {
				if isPunctOnly(rawTok) && !hasLeadingSpace {
					curText += strings.TrimSpace(rawTok)
					if tok.Offsets.To > curEnd {
						curEnd = tok.Offsets.To
					}
					continue
				}
				flushCur()
			}
			trimmed := strings.TrimSpace(rawTok)
			if trimmed == "" {
				continue
			}
			if curText == "" {
				curStart = tok.Offsets.From
				curEnd = tok.Offsets.To
				curText = trimmed
			} else {
				curText += trimmed
				if tok.Offsets.To > curEnd {
					curEnd = tok.Offsets.To
				}
			}
		}
	}
	flushCur()

	blocks := GroupWordsIntoCaptionBlocks(allWords)
	var fullText string
	if len(blocks) > 0 {
		parts := make([]string, len(blocks))
		for i, b := range blocks {
			parts[i] = b.Text
		}
		fullText = strings.Join(parts, " ")
	} else {
		fullText = strings.Join(fallbackTexts, " ")
	}
	out := domaineditor.MediaTranscriptAnalysis{
		Language: parsed.Result.Language,
		Engine:   "whisper_cpp",
		Text:     strings.TrimSpace(fullText),
		Blocks:   blocks,
	}
	_ = out.Normalize()
	return out, nil
}

// GroupWordsIntoCaptionBlocks segments timed words into readable caption chunks (max ~6 words, punctuation, or >650ms gap).
func GroupWordsIntoCaptionBlocks(words []domaineditor.CaptionWord) []domaineditor.CaptionBlock {
	if len(words) == 0 {
		return []domaineditor.CaptionBlock{}
	}
	var blocks []domaineditor.CaptionBlock
	var chunk []domaineditor.CaptionWord

	emitChunk := func() {
		if len(chunk) == 0 {
			return
		}
		parts := make([]string, len(chunk))
		for i, w := range chunk {
			parts[i] = w.Text
		}
		blocks = append(blocks, domaineditor.CaptionBlock{
			ID:      newAnalyzeID("cap"),
			StartMs: chunk[0].StartMs,
			EndMs:   maxInt64(chunk[0].StartMs+150, chunk[len(chunk)-1].EndMs),
			Text:    strings.Join(parts, " "),
			Words:   chunk,
		})
		chunk = nil
	}

	for _, w := range words {
		if strings.TrimSpace(w.Text) == "" {
			continue
		}
		if len(chunk) > 0 {
			prev := chunk[len(chunk)-1]
			if w.StartMs-prev.EndMs > 650 || len(chunk) >= 6 || endsSentencePunct(prev.Text) {
				emitChunk()
			}
		}
		chunk = append(chunk, w)
	}
	emitChunk()
	return blocks
}

func splitWordsWithTiming(text string, startMs, endMs int64) []domaineditor.CaptionWord {
	fields := strings.Fields(text)
	if len(fields) == 0 {
		return nil
	}
	if endMs <= startMs {
		endMs = startMs + int64(len(fields)*250)
	}
	totalDur := endMs - startMs
	out := make([]domaineditor.CaptionWord, len(fields))
	for i, f := range fields {
		ws := startMs + (totalDur*int64(i))/int64(len(fields))
		we := startMs + (totalDur*int64(i+1))/int64(len(fields))
		if we <= ws {
			we = ws + 80
		}
		out[i] = domaineditor.CaptionWord{Text: f, StartMs: ws, EndMs: we}
	}
	return out
}

func resolveWhisperModelFile(ctx context.Context, toolsDir, explicit string) (string, error) {
	trimmed := strings.TrimSpace(explicit)
	toolsBase := strings.TrimSpace(toolsDir)
	if trimmed != "" {
		if strings.ContainsRune(trimmed, 0) {
			return "", apperr.Validation("whisper_model_path contains invalid characters")
		}
		clean := filepath.Clean(filepath.FromSlash(trimmed))
		if clean == "" || clean == "." {
			return "", apperr.Validation("whisper_model_path is invalid")
		}
		if !filepath.IsAbs(clean) {
			if filepath.VolumeName(clean) != "" {
				return "", apperr.Validation("relative drive paths are not allowed")
			}
			if toolsBase != "" {
				clean = filepath.Clean(filepath.Join(toolsBase, clean))
			}
		}
		if !strings.EqualFold(filepath.Ext(clean), ".bin") {
			if engine.HasFileGuard(ctx) {
				return "", apperr.New(apperr.CodeUnauthorized, "access denied: whisper_model_path must reside inside tools directory")
			}
			return "", apperr.Unavailable("whisper.cpp GGML model (.bin) not found").
				WithMsg("errors.editor.whisper_model_missing", nil)
		}
		if engine.HasFileGuard(ctx) {
			if toolsBase == "" {
				return "", apperr.New(apperr.CodeUnauthorized, "access denied: whisper_model_path requires a configured tools directory")
			}
			realToolsDir, err := filepath.EvalSymlinks(toolsBase)
			if err != nil {
				return "", apperr.New(apperr.CodeUnauthorized, "access denied: tools directory unavailable")
			}
			realModel, err := filepath.EvalSymlinks(clean)
			if err != nil {
				return "", apperr.New(apperr.CodeUnauthorized, "access denied: whisper_model_path must reside inside tools directory")
			}
			if !fsutil.IsSubpath(realToolsDir, realModel, false) {
				return "", apperr.New(apperr.CodeUnauthorized, "access denied: whisper_model_path must reside inside tools directory")
			}
			info, err := os.Stat(realModel)
			if err != nil || !info.Mode().IsRegular() {
				return "", apperr.New(apperr.CodeUnauthorized, "access denied: whisper_model_path must reside inside tools directory")
			}
			return realModel, nil
		}
		if !filepath.IsAbs(clean) {
			abs, err := filepath.Abs(clean)
			if err != nil {
				return "", apperr.Validation("invalid whisper_model_path")
			}
			clean = filepath.Clean(abs)
		}
		info, err := os.Stat(clean)
		if err != nil || !info.Mode().IsRegular() {
			return "", apperr.Unavailable("whisper.cpp GGML model (.bin) not found").
				WithMsg("errors.editor.whisper_model_missing", nil)
		}
		return clean, nil
	}

	if toolsBase == "" {
		return "", nil
	}
	hasGuard := engine.HasFileGuard(ctx)
	var realToolsDir string
	if hasGuard {
		var errT error
		realToolsDir, errT = filepath.EvalSymlinks(toolsBase)
		if errT != nil {
			return "", nil
		}
	}
	searchRoots := []string{toolsBase, filepath.Join(toolsBase, "whisper_cpp"), filepath.Join(toolsBase, "models")}
	for _, dir := range searchRoots {
		entries, err := os.ReadDir(dir)
		if err != nil {
			continue
		}
		for _, e := range entries {
			if e.IsDir() || !strings.HasSuffix(strings.ToLower(e.Name()), ".bin") {
				continue
			}
			cand := filepath.Join(dir, e.Name())
			if hasGuard {
				realCand, errC := filepath.EvalSymlinks(cand)
				if errC != nil || !fsutil.IsSubpath(realToolsDir, realCand, false) {
					continue
				}
				if st, err := os.Stat(realCand); err == nil && st.Mode().IsRegular() {
					return realCand, nil
				}
				continue
			}
			if st, err := os.Stat(cand); err == nil && st.Mode().IsRegular() {
				return cand, nil
			}
		}
	}
	return "", nil
}

func transcribeWithWhisperCpp(
	ctx context.Context,
	ffmpegExe string,
	whisperExe string,
	modelPath string,
	mediaPath string,
	language string,
	scratchParent string,
	timeout time.Duration,
) (domaineditor.MediaTranscriptAnalysis, error) {
	if strings.TrimSpace(whisperExe) == "" {
		return domaineditor.MediaTranscriptAnalysis{}, apperr.Unavailable("whisper.cpp binary is not installed; install it via Binaries Manager").
			WithMsg("errors.editor.whisper_missing", nil)
	}
	if strings.TrimSpace(modelPath) == "" {
		return domaineditor.MediaTranscriptAnalysis{}, apperr.Unavailable("whisper.cpp GGML model (.bin) not found in tools folder").
			WithMsg("errors.editor.whisper_model_missing", nil)
	}
	if strings.TrimSpace(ffmpegExe) == "" {
		return domaineditor.MediaTranscriptAnalysis{}, apperr.Unavailable("ffmpeg binary is required to convert audio for whisper.cpp").
			WithMsg("errors.studio.ffmpeg_missing", nil)
	}

	tmpDir, err := createScratchSubdir(scratchParent, "dezuxk-whisper-*")
	if err != nil {
		return domaineditor.MediaTranscriptAnalysis{}, err
	}
	defer func() { _ = os.RemoveAll(tmpDir) }()

	if timeout <= 0 {
		timeout = config.ResolveEditorConfig(config.EditorConfig{}).ProxyTimeout
	}
	wavPath := filepath.Join(tmpDir, "input.wav")
	runCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	if _, err := runner.RunWithOptions(runCtx, ffmpegExe, []string{
		"-y", "-i", mediaPath, "-vn", "-ar", "16000", "-ac", "1", "-c:a", "pcm_s16le", wavPath,
	}, runner.RunOptions{}); err != nil {
		return domaineditor.MediaTranscriptAnalysis{}, apperr.Wrap(apperr.CodeInternal, "ffmpeg wav conversion for whisper failed", err)
	}

	outBase := filepath.Join(tmpDir, "transcript")
	args := []string{"-m", modelPath, "-f", wavPath, "-ojf", "-sow", "-of", outBase}
	if strings.TrimSpace(language) != "" {
		args = append(args, "-l", strings.TrimSpace(language))
	}
	// The FFmpeg reservation is released before acquiring inference capacity.
	release, err := resources.App.Acquire(runCtx, resources.Cost{CPU: 4, MiB: 1024, GPU: 1})
	if err != nil {
		return domaineditor.MediaTranscriptAnalysis{}, err
	}
	defer release()
	if _, err := runner.RunWithOptions(runCtx, whisperExe, args, runner.RunOptions{}); err != nil {
		return domaineditor.MediaTranscriptAnalysis{}, apperr.Wrap(apperr.CodeInternal, "whisper-cli transcription failed", err)
	}

	raw, err := os.ReadFile(outBase + ".json")
	if err != nil {
		return domaineditor.MediaTranscriptAnalysis{}, apperr.Wrap(apperr.CodeInternal, "read whisper-cli output json", err)
	}
	return ParseWhisperCppJSON(raw)
}

func createScratchSubdir(parentDir, pattern string) (string, error) {
	base := strings.TrimSpace(parentDir)
	if base != "" {
		if err := os.MkdirAll(base, 0o750); err != nil {
			return "", apperr.Wrap(apperr.CodeInternal, "create editor scratch directory", err)
		}
		return os.MkdirTemp(base, pattern)
	}
	return os.MkdirTemp("", pattern)
}

func startsWithSpace(s string) bool {
	if s == "" {
		return false
	}
	r, _ := utf8.DecodeRuneInString(s)
	return unicode.IsSpace(r)
}

func isPunctOnly(s string) bool {
	t := strings.TrimSpace(s)
	return t == "," || t == "." || t == "!" || t == "?" || t == ";" || t == ":" || t == "…"
}

func endsSentencePunct(s string) bool {
	return strings.HasSuffix(s, ".") || strings.HasSuffix(s, "!") || strings.HasSuffix(s, "?")
}

func newAnalyzeID(prefix string) string {
	var raw [5]byte
	_, _ = rand.Read(raw[:])
	return prefix + "-" + hex.EncodeToString(raw[:])
}
