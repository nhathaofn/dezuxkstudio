package mediagen

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"app/internal/config"
	domainmedia "app/internal/domain/mediagen"
	domainprovider "app/internal/domain/provider"
	"app/internal/engine"
)

func TestTranscribeAudio_OpenAIAndGemini(t *testing.T) {
	tmp := t.TempDir()
	audioPath := filepath.Join(tmp, "speech.wav")
	if err := os.WriteFile(audioPath, []byte("RIFF-dummy-wav"), 0o600); err != nil {
		t.Fatal(err)
	}

	var sawMultipartFile bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.URL.Path == "/v1/audio/transcriptions":
			if !strings.Contains(r.Header.Get("Content-Type"), "multipart/form-data") {
				http.Error(w, "expected multipart", http.StatusBadRequest)
				return
			}
			if _, fh, err := r.FormFile("file"); err == nil && fh != nil {
				sawMultipartFile = true
			}
			_, _ = w.Write([]byte(`{
				"language":"en",
				"text":"Hello world",
				"segments":[{"start":0.0,"end":1.2,"text":"Hello world"}],
				"words":[{"word":"Hello","start":0.1,"end":0.5},{"word":"world","start":0.6,"end":1.1}]
			}`))
		case r.URL.Path == "/v1beta/models/gemini-2.5-flash:generateContent":
			_, _ = w.Write([]byte(`{"candidates":[{"content":{"parts":[{"text":"{\"language\":\"vi\",\"text\":\"Xin chao\",\"segments\":[{\"start_sec\":0,\"end_sec\":1.0,\"text\":\"Xin chao\",\"words\":[{\"word\":\"Xin\",\"start_sec\":0,\"end_sec\":0.4},{\"word\":\"chao\",\"start_sec\":0.4,\"end_sec\":1.0}]}]}"}]}}]}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	resolver := &fakeResolver{
		resolveFn: func(_ context.Context, p domainprovider.Purpose, ref string) (domainprovider.ResolvedModel, error) {
			if strings.HasPrefix(ref, "gemini") {
				return domainprovider.ResolvedModel{
					Purpose: p,
					Model:   domainprovider.Model{ModelID: "gemini-2.5-flash", Capability: domainprovider.CapabilityLLM},
					Builtin: &domainprovider.Resolved{ProviderID: domainprovider.IDGeminiAIStudio, BaseURL: srv.URL, Secrets: map[string]string{"api_key": "gem-k"}},
				}, nil
			}
			return domainprovider.ResolvedModel{
				Purpose: p,
				Model:   domainprovider.Model{ModelID: "gpt-4o", Capability: domainprovider.CapabilityLLM},
				Builtin: &domainprovider.Resolved{ProviderID: domainprovider.IDOpenAI, BaseURL: srv.URL + "/v1", Secrets: map[string]string{"api_key": "oai-k"}},
			}, nil
		},
	}

	svc := New(Options{
		Providers: resolver,
		MediaDir:  t.TempDir(),
		Config:    config.MediaGenConfig{RetryMax: 0},
	})

	resOAI, err := svc.TranscribeAudio(context.Background(), domainmedia.STTRequest{
		AudioPath: audioPath,
		ModelRef:  "openai/gpt-4o",
	})
	if err != nil {
		t.Fatalf("OpenAI STT failed: %v", err)
	}
	if !sawMultipartFile || resOAI.Text != "Hello world" || len(resOAI.Segments) != 1 || len(resOAI.Segments[0].Words) != 2 {
		t.Fatalf("unexpected OpenAI STT result: %+v sawFile=%v", resOAI, sawMultipartFile)
	}

	resGem, err := svc.TranscribeAudio(context.Background(), domainmedia.STTRequest{
		AudioPath: audioPath,
		ModelRef:  "gemini/gemini-2.5-flash",
	})
	if err != nil {
		t.Fatalf("Gemini STT failed: %v", err)
	}
	if resGem.Language != "vi" || len(resGem.Segments) != 1 || len(resGem.Segments[0].Words) != 2 {
		t.Fatalf("unexpected Gemini STT result: %+v", resGem)
	}
}

func TestTranscribeAudio_FileGuardAndExtensionAllowlist(t *testing.T) {
	tmp := t.TempDir()
	wavPath := filepath.Join(tmp, "speech.wav")
	jsonPath := filepath.Join(tmp, "secrets.json")
	txtPath := filepath.Join(tmp, "notes.txt")
	for _, p := range []string{wavPath, jsonPath, txtPath} {
		if err := os.WriteFile(p, []byte("dummy"), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	svc := New(Options{MediaDir: t.TempDir(), Config: config.MediaGenConfig{}})

	// FileGuard rejection before touching disk/network.
	guardedCtx := engine.WithFileGuard(context.Background(), func(path string, write bool) error {
		return os.ErrPermission
	})
	if _, err := svc.TranscribeAudio(guardedCtx, domainmedia.STTRequest{AudioPath: wavPath}); err == nil {
		t.Fatal("expected FileGuard error from TranscribeAudio")
	}

	// Extension allowlist rejects non-media files even without guard / inside trusted dir.
	for _, bad := range []string{
		filepath.Join(tmp, "secrets.json"),
		filepath.Join(tmp, "notes.txt"),
		filepath.Join(tmp, "app.log"),
		filepath.Join(tmp, "doc.pdf"),
	} {
		if _, err := svc.TranscribeAudio(context.Background(), domainmedia.STTRequest{AudioPath: bad}); err == nil {
			t.Fatalf("expected extension allowlist rejection for %q", bad)
		}
	}
}

func TestTranscribeAudio_OpenAIWordCursorNoDuplication(t *testing.T) {
	tmp := t.TempDir()
	audioPath := filepath.Join(tmp, "speech.wav")
	if err := os.WriteFile(audioPath, []byte("RIFF-dummy-wav"), 0o600); err != nil {
		t.Fatal(err)
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		// Boundary word "edge" has midpoint 1.01, which fell inside [0.0, 1.05] AND [1.0, 2.05] before the cursor fix.
		_, _ = w.Write([]byte(`{
			"language":"en",
			"text":"first edge second",
			"segments":[
				{"start":0.0,"end":1.0,"text":"first edge"},
				{"start":1.0,"end":2.0,"text":"second"}
			],
			"words":[
				{"word":"first","start":0.2,"end":0.6},
				{"word":"edge","start":0.96,"end":1.06},
				{"word":"second","start":1.2,"end":1.6}
			]
		}`))
	}))
	defer srv.Close()

	resolver := &fakeResolver{
		resolveFn: func(_ context.Context, p domainprovider.Purpose, _ string) (domainprovider.ResolvedModel, error) {
			return domainprovider.ResolvedModel{
				Purpose: p,
				Model:   domainprovider.Model{ModelID: "whisper-1", Capability: domainprovider.CapabilityLLM},
				Builtin: &domainprovider.Resolved{ProviderID: domainprovider.IDOpenAI, BaseURL: srv.URL + "/v1", Secrets: map[string]string{"api_key": "k"}},
			}, nil
		},
	}
	svc := New(Options{Providers: resolver, MediaDir: t.TempDir()})
	res, err := svc.TranscribeAudio(context.Background(), domainmedia.STTRequest{AudioPath: audioPath, ModelRef: "openai/whisper-1"})
	if err != nil {
		t.Fatalf("TranscribeAudio failed: %v", err)
	}
	if len(res.Segments) != 2 {
		t.Fatalf("expected 2 segments, got %d", len(res.Segments))
	}
	var got []string
	for _, seg := range res.Segments {
		for _, w := range seg.Words {
			got = append(got, w.Word)
		}
	}
	if strings.Join(got, ",") != "first,edge,second" {
		t.Fatalf("expected each word assigned once without duplication, got %v", got)
	}
}

func TestReadReferenceImage_FileGuard(t *testing.T) {
	tmp := t.TempDir()
	imgPath := filepath.Join(tmp, "ref.png")
	if err := os.WriteFile(imgPath, []byte("png"), 0o600); err != nil {
		t.Fatal(err)
	}
	svc := New(Options{MediaDir: t.TempDir(), Config: config.MediaGenConfig{MaxReferenceBytes: 1 << 20}})

	guardedCtx := engine.WithFileGuard(context.Background(), func(path string, write bool) error {
		return os.ErrPermission
	})
	if _, err := svc.readReferenceImage(guardedCtx, imgPath); err == nil {
		t.Fatal("expected FileGuard error from readReferenceImage")
	}
	if _, err := svc.GenerateText(guardedCtx, domainmedia.TextRequest{
		UserPrompt:  "describe",
		ImageInputs: []string{imgPath},
	}); err == nil {
		t.Fatal("expected FileGuard error from GenerateText with image input")
	}
}

func TestTranscribeAudio_SizeCapEmptyProviderErrorsAndMalformedGeminiJSON(t *testing.T) {
	tmp := t.TempDir()

	// 1. >50MB sparse audio file exceeds STT upload cap before any network call.
	overCapPath := filepath.Join(tmp, "too_big.wav")
	f, err := os.Create(overCapPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.Truncate((50 << 20) + 1024); err != nil {
		_ = f.Close()
		t.Fatal(err)
	}
	_ = f.Close()

	// 2. Empty 0-byte audio file & disallowed non-media extensions rejected cleanly.
	emptyPath := filepath.Join(tmp, "empty.wav")
	if err := os.WriteFile(emptyPath, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	badPng := filepath.Join(tmp, "picture.png")
	badExe := filepath.Join(tmp, "tool.exe")
	badHtml := filepath.Join(tmp, "page.html")
	for _, p := range []string{badPng, badExe, badHtml} {
		_ = os.WriteFile(p, []byte("not-audio"), 0o600)
	}

	validAudio := filepath.Join(tmp, "clip.wav")
	_ = os.WriteFile(validAudio, []byte("RIFF-valid-audio"), 0o600)

	var failMode string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch failMode {
		case "http_500":
			http.Error(w, `{"error":"upstream failure"}`, http.StatusInternalServerError)
		case "gemini_bad_json":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"candidates":[{"content":{"parts":[{"text":"{not-valid-json"}]}}]}`))
		default:
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"text":"ok","language":"en","segments":[],"words":[]}`))
		}
	}))
	defer srv.Close()

	resolver := &fakeResolver{
		resolveFn: func(_ context.Context, p domainprovider.Purpose, ref string) (domainprovider.ResolvedModel, error) {
			if strings.HasPrefix(ref, "gemini") {
				return domainprovider.ResolvedModel{
					Purpose: p,
					Model:   domainprovider.Model{ModelID: "gemini-2.5-flash", Capability: domainprovider.CapabilityLLM},
					Builtin: &domainprovider.Resolved{ProviderID: domainprovider.IDGeminiAIStudio, BaseURL: srv.URL, Secrets: map[string]string{"api_key": "k"}},
				}, nil
			}
			return domainprovider.ResolvedModel{
				Purpose: p,
				Model:   domainprovider.Model{ModelID: "whisper-1", Capability: domainprovider.CapabilityLLM},
				Builtin: &domainprovider.Resolved{ProviderID: domainprovider.IDOpenAI, BaseURL: srv.URL + "/v1", Secrets: map[string]string{"api_key": "k"}},
			}, nil
		},
	}

	svc := New(Options{Providers: resolver, MediaDir: t.TempDir(), Config: config.MediaGenConfig{RetryMax: 0}})

	for _, bad := range []string{overCapPath, emptyPath, badPng, badExe, badHtml} {
		if _, err := svc.TranscribeAudio(context.Background(), domainmedia.STTRequest{AudioPath: bad, ModelRef: "openai/whisper-1"}); err == nil {
			t.Fatalf("expected error for invalid STT audio input %q", bad)
		}
	}

	// FileGuard block still takes precedence.
	denyCtx := engine.WithFileGuard(context.Background(), func(string, bool) error { return os.ErrPermission })
	if _, err := svc.TranscribeAudio(denyCtx, domainmedia.STTRequest{AudioPath: validAudio, ModelRef: "openai/whisper-1"}); err == nil {
		t.Fatal("expected FileGuard error")
	}

	// Upstream HTTP 500 error bubbles as error cleanly.
	failMode = "http_500"
	if _, err := svc.TranscribeAudio(context.Background(), domainmedia.STTRequest{AudioPath: validAudio, ModelRef: "openai/whisper-1"}); err == nil {
		t.Fatal("expected error on HTTP 500 from OpenAI STT")
	}
	if _, err := svc.TranscribeAudio(context.Background(), domainmedia.STTRequest{AudioPath: validAudio, ModelRef: "gemini/gemini-2.5-flash"}); err == nil {
		t.Fatal("expected error on HTTP 500 from Gemini STT")
	}

	// Malformed JSON inside Gemini candidate text returns parse error cleanly.
	failMode = "gemini_bad_json"
	if _, err := svc.TranscribeAudio(context.Background(), domainmedia.STTRequest{AudioPath: validAudio, ModelRef: "gemini/gemini-2.5-flash"}); err == nil {
		t.Fatal("expected error on malformed JSON returned inside Gemini STT response")
	}
}
