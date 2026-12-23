package mediagen

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"mime/multipart"
	"os"
	"path/filepath"
	"strings"

	"app/internal/apperr"
	domainmedia "app/internal/domain/mediagen"
	domainprovider "app/internal/domain/provider"
	"app/internal/engine"
	"app/internal/progress"
)

const maxSTTAudioBytes = 50 << 20

var allowedSTTAudioExts = map[string]bool{
	".mp3": true, ".wav": true, ".aac": true, ".m4a": true, ".ogg": true, ".opus": true, ".flac": true, ".wma": true,
	".mp4": true, ".mov": true, ".webm": true, ".mkv": true, ".mxf": true, ".m4v": true, ".avi": true, ".mpeg": true, ".mpg": true, ".ts": true,
}

var sttGeminiSchema = json.RawMessage(`{
	"type": "object",
	"required": ["text", "segments"],
	"properties": {
		"language": {"type": "string"},
		"text": {"type": "string"},
		"segments": {
			"type": "array",
			"items": {
				"type": "object",
				"required": ["start_sec", "end_sec", "text"],
				"properties": {
					"start_sec": {"type": "number"},
					"end_sec": {"type": "number"},
					"text": {"type": "string"},
					"words": {
						"type": "array",
						"items": {
							"type": "object",
							"required": ["word", "start_sec", "end_sec"],
							"properties": {
								"word": {"type": "string"},
								"start_sec": {"type": "number"},
								"end_sec": {"type": "number"}
							}
						}
					}
				}
			}
		}
	}
}`)

// TranscribeAudio transcribes audio with word/segment timing via configured OpenAI Whisper or Gemini Audio provider.
func (s *Service) TranscribeAudio(ctx context.Context, req domainmedia.STTRequest) (domainmedia.STTResult, error) {
	audioPath := filepath.Clean(strings.TrimSpace(req.AudioPath))
	if audioPath == "" || audioPath == "." {
		return domainmedia.STTResult{}, apperr.Validation("audio_path is required")
	}
	if err := engine.CheckFile(ctx, audioPath, false); err != nil {
		return domainmedia.STTResult{}, err
	}
	ext := strings.ToLower(filepath.Ext(audioPath))
	if !allowedSTTAudioExts[ext] {
		return domainmedia.STTResult{}, apperr.Validation(fmt.Sprintf("unsupported audio/video file extension %q", ext))
	}
	info, err := os.Stat(audioPath)
	if err != nil || info.IsDir() {
		return domainmedia.STTResult{}, apperr.Validation("audio file not found").WithMsg("errors.editor.media_missing", nil)
	}
	if info.Size() <= 0 {
		return domainmedia.STTResult{}, apperr.Validation("audio file is empty")
	}
	if info.Size() > maxSTTAudioBytes {
		return domainmedia.STTResult{}, apperr.Validation("audio file exceeds 50MB provider upload limit")
	}

	rawAudio, err := os.ReadFile(audioPath)
	if err != nil {
		return domainmedia.STTResult{}, apperr.Wrap(apperr.CodeInternal, "read stt audio file", err)
	}

	target, limits, err := s.resolveTarget(ctx, domainprovider.PurposeText, strings.TrimSpace(req.ModelRef))
	if err != nil {
		return domainmedia.STTResult{}, err
	}

	limCtx, release, err := s.acquireLimit(ctx, target, domainprovider.CapabilityLLM, limits)
	if err != nil {
		return domainmedia.STTResult{}, err
	}
	defer release()

	callCtx, cancel := s.textTimeoutCtx(limCtx)
	defer cancel()
	defer progress.KeepAlive(callCtx)()

	switch target.protocol {
	case "gemini-aistudio-text", "gemini-vertex-text":
		return s.transcribeGeminiAudio(callCtx, target, audioPath, rawAudio, req)
	case "openai-chat", "openai-responses":
		return s.transcribeOpenAIWhisper(callCtx, target, audioPath, rawAudio, req)
	default:
		return domainmedia.STTResult{}, apperr.Unavailable(fmt.Sprintf("provider protocol %q does not support audio transcription", target.protocol)).
			WithMsg("errors.editor.stt_unavailable", nil)
	}
}

func (s *Service) transcribeOpenAIWhisper(
	ctx context.Context,
	t targetSpec,
	audioPath string,
	rawAudio []byte,
	req domainmedia.STTRequest,
) (domainmedia.STTResult, error) {
	endpoint := domainprovider.EnsureOpenAIBase(t.baseURL) + "/audio/transcriptions"
	headers := map[string]string{"Authorization": "Bearer " + t.apiKey}
	sttModel := "whisper-1"
	if strings.Contains(strings.ToLower(t.modelID), "whisper") || strings.Contains(strings.ToLower(t.modelID), "transcribe") {
		sttModel = t.modelID
	}

	var resp struct {
		Language string `json:"language"`
		Text     string `json:"text"`
		Words    []struct {
			Word  string  `json:"word"`
			Start float64 `json:"start"`
			End   float64 `json:"end"`
		} `json:"words"`
		Segments []struct {
			Start float64 `json:"start"`
			End   float64 `json:"end"`
			Text  string  `json:"text"`
			Words []struct {
				Word  string  `json:"word"`
				Start float64 `json:"start"`
				End   float64 `json:"end"`
			} `json:"words"`
		} `json:"segments"`
	}

	err := s.doMultipart(ctx, endpoint, headers, func(mw *multipart.Writer) error {
		if err := writeMultipartField(mw, "model", sttModel); err != nil {
			return err
		}
		if err := writeMultipartField(mw, "response_format", "verbose_json"); err != nil {
			return err
		}
		if err := writeMultipartField(mw, "timestamp_granularities[]", "word"); err != nil {
			return err
		}
		if err := writeMultipartField(mw, "timestamp_granularities[]", "segment"); err != nil {
			return err
		}
		if lang := strings.TrimSpace(req.Language); lang != "" {
			if err := writeMultipartField(mw, "language", lang); err != nil {
				return err
			}
		}
		if p := strings.TrimSpace(req.Prompt); p != "" {
			if err := writeMultipartField(mw, "prompt", p); err != nil {
				return err
			}
		}
		fw, err := mw.CreateFormFile("file", filepath.Base(audioPath))
		if err != nil {
			return err
		}
		_, err = fw.Write(rawAudio)
		return err
	}, &resp)
	if err != nil {
		return domainmedia.STTResult{}, err
	}

	out := domainmedia.STTResult{
		Language: resp.Language,
		Text:     strings.TrimSpace(resp.Text),
		Provider: t.ownerID,
		Model:    sttModel,
	}
	if len(resp.Words) > 0 && len(resp.Segments) == 0 {
		words := make([]domainmedia.STTWord, 0, len(resp.Words))
		for _, w := range resp.Words {
			words = append(words, domainmedia.STTWord{Word: strings.TrimSpace(w.Word), StartSec: w.Start, EndSec: w.End})
		}
		out.Segments = []domainmedia.STTSegment{{
			StartSec: words[0].StartSec,
			EndSec:   words[len(words)-1].EndSec,
			Text:     out.Text,
			Words:    words,
		}}
		return out, nil
	}

	wordIdx := 0
	for _, seg := range resp.Segments {
		stSeg := domainmedia.STTSegment{
			StartSec: seg.Start,
			EndSec:   seg.End,
			Text:     strings.TrimSpace(seg.Text),
		}
		for _, w := range seg.Words {
			stSeg.Words = append(stSeg.Words, domainmedia.STTWord{
				Word:     strings.TrimSpace(w.Word),
				StartSec: w.Start,
				EndSec:   w.End,
			})
		}
		// If OpenAI returned top-level words + segments separately, advance a monotonic cursor
		// so each word is assigned to at most one segment and never duplicated across boundaries.
		if len(stSeg.Words) == 0 && len(resp.Words) > 0 {
			for wordIdx < len(resp.Words) {
				w := resp.Words[wordIdx]
				mid := (w.Start + w.End) * 0.5
				if mid < seg.Start {
					wordIdx++
					continue
				}
				if mid > seg.End+0.05 {
					break
				}
				stSeg.Words = append(stSeg.Words, domainmedia.STTWord{
					Word:     strings.TrimSpace(w.Word),
					StartSec: w.Start,
					EndSec:   w.End,
				})
				wordIdx++
			}
		}
		out.Segments = append(out.Segments, stSeg)
	}
	return out, nil
}

func (s *Service) transcribeGeminiAudio(
	ctx context.Context,
	t targetSpec,
	audioPath string,
	rawAudio []byte,
	req domainmedia.STTRequest,
) (domainmedia.STTResult, error) {
	modelID := geminiModelName(t.modelID)
	headers := map[string]string{}
	var targetURL string
	if t.protocol == "gemini-vertex-text" {
		tok, proj, err := s.getVertexToken(ctx, t)
		if err != nil {
			return domainmedia.STTResult{}, err
		}
		host := strings.TrimRight(t.baseURL, "/")
		if host == "" {
			host = domainprovider.VertexAIBaseURL
		}
		headers["Authorization"] = "Bearer " + tok
		targetURL = fmt.Sprintf("%s/v1beta1/projects/%s/locations/global/publishers/google/models/%s:generateContent", host, proj, modelID)
	} else {
		root := ensureRootStrippingSuffixes(t.baseURL, "/v1beta", "/v1")
		headers["x-goog-api-key"] = t.apiKey
		targetURL = fmt.Sprintf("%s/v1beta/models/%s:generateContent", root, modelID)
	}

	var schemaObj map[string]any
	_ = json.Unmarshal(sttGeminiSchema, &schemaObj)

	mimeType := sttAudioMIME(audioPath)
	prompt := "Transcribe the spoken speech verbatim with accurate timestamps in seconds for every segment and word."
	if lang := strings.TrimSpace(req.Language); lang != "" {
		prompt += " Language hint: " + lang + "."
	}

	payload := map[string]any{
		"contents": []map[string]any{{
			"role": "user",
			"parts": []map[string]any{
				{"inlineData": map[string]any{"mimeType": mimeType, "data": base64.StdEncoding.EncodeToString(rawAudio)}},
				{"text": prompt},
			},
		}},
		"generationConfig": map[string]any{
			"temperature":      0.0,
			"responseMimeType": "application/json",
			"responseSchema":   sanitizeGeminiSchema(schemaObj),
		},
	}

	var resp struct {
		Candidates []struct {
			Content struct {
				Parts []struct {
					Text string `json:"text"`
				} `json:"parts"`
			} `json:"content"`
		} `json:"candidates"`
	}
	if err := s.doJSON(ctx, "POST", targetURL, headers, payload, &resp); err != nil {
		return domainmedia.STTResult{}, err
	}
	if len(resp.Candidates) == 0 || len(resp.Candidates[0].Content.Parts) == 0 {
		return domainmedia.STTResult{}, apperr.Unavailable("Gemini returned no transcription content")
	}
	cleaned := sanitizeJSONPayload(resp.Candidates[0].Content.Parts[0].Text)
	var parsed struct {
		Language string                   `json:"language"`
		Text     string                   `json:"text"`
		Segments []domainmedia.STTSegment `json:"segments"`
	}
	if err := json.Unmarshal([]byte(cleaned), &parsed); err != nil {
		return domainmedia.STTResult{}, apperr.Wrap(apperr.CodeUnavailable, "parse Gemini STT JSON", err)
	}
	return domainmedia.STTResult{
		Language: parsed.Language,
		Text:     strings.TrimSpace(parsed.Text),
		Segments: parsed.Segments,
		Provider: t.ownerID,
		Model:    t.modelID,
	}, nil
}

func sttAudioMIME(p string) string {
	switch strings.ToLower(filepath.Ext(p)) {
	case ".mp3":
		return "audio/mp3"
	case ".ogg":
		return "audio/ogg"
	case ".flac":
		return "audio/flac"
	case ".m4a", ".mp4":
		return "audio/mp4"
	case ".webm":
		return "audio/webm"
	default:
		return "audio/wav"
	}
}
