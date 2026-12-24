package mediagen

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	domainmedia "app/internal/domain/mediagen"
	domainprovider "app/internal/domain/provider"
)

func writeTinyPNG(t *testing.T, dir, name string) string {
	t.Helper()
	// Minimal valid 1x1 PNG header bytes (base64 decoded).
	pngBytes := []byte{
		0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a,
		0x00, 0x00, 0x00, 0x0d, 0x49, 0x48, 0x44, 0x52,
		0x00, 0x00, 0x00, 0x01, 0x00, 0x00, 0x00, 0x01,
		0x08, 0x06, 0x00, 0x00, 0x00, 0x1f, 0x15, 0xc4,
		0x89, 0x00, 0x00, 0x00, 0x0a, 0x49, 0x44, 0x41,
		0x54, 0x78, 0x9c, 0x63, 0x00, 0x01, 0x00, 0x00,
		0x05, 0x00, 0x01, 0x0d, 0x0a, 0x2d, 0xb4, 0x00,
		0x00, 0x00, 0x00, 0x49, 0x45, 0x4e, 0x44, 0xae,
		0x42, 0x60, 0x82,
	}
	p := filepath.Join(dir, name)
	if err := os.WriteFile(p, pngBytes, 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestSubmitKlingVideo_RespectsExplicitQualityModeAndDurationSnap(t *testing.T) {
	var mu sync.Mutex
	var gotPath string
	var gotBody map[string]any

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		gotPath = r.URL.Path
		_ = json.NewDecoder(r.Body).Decode(&gotBody)
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"code":0,"data":{"task_id":"kling-task-99"}}`))
	}))
	defer srv.Close()

	resolver := &fakeResolver{
		resolveFn: func(_ context.Context, p domainprovider.Purpose, _ string) (domainprovider.ResolvedModel, error) {
			return domainprovider.ResolvedModel{
				Purpose: p,
				Ref:     domainprovider.ModelRef{ProviderID: domainprovider.IDKling, ModelID: "kling-v2-1"},
				Model: domainprovider.Model{
					ModelID:    "kling-v2-1",
					Capability: domainprovider.CapabilityVideo,
					Facts:      domainprovider.ModelFacts{Durations: []int{5, 10}, Resolutions: []string{"720p", "1080p"}, Audio: true},
				},
				Builtin: &domainprovider.Resolved{
					ProviderID: domainprovider.IDKling,
					BaseURL:    srv.URL + "/v1",
					Secrets:    map[string]string{"access_key": "ak-test", "secret_key": "sk-test"},
				},
			}, nil
		},
	}

	svc, outDir := testService(t, resolver)
	ref1 := writeTinyPNG(t, outDir, "char.png")
	ref2 := writeTinyPNG(t, outDir, "scene.png")

	// Request 720p + QualityMode "pro" + Duration 8s (must snap to 10s because 8 is closer to 10 than 5).
	tok, err := svc.SubmitVideoJob(context.Background(), domainmedia.VideoRequest{
		ModelRef:        "kling/kling-v2-1",
		Prompt:          "Courier walks through neon alley",
		Resolution:      "720p",
		QualityMode:     "pro",
		DurationSec:     8,
		GenerateAudio:   false,
		ReferenceImages: []string{ref1, ref2},
		OutputDir:       outDir,
	})
	if err != nil {
		t.Fatalf("SubmitVideoJob: %v", err)
	}
	if tok.ProviderJobID != "kling-task-99" || tok.Subpath != "multi-image2video" {
		t.Fatalf("unexpected token: %+v", tok)
	}
	mu.Lock()
	defer mu.Unlock()
	if gotPath != "/v1/videos/multi-image2video" {
		t.Fatalf("expected multi-image2video path, got %q", gotPath)
	}
	if gotBody["mode"] != "pro" {
		t.Fatalf("expected explicit QualityMode 'pro' even on 720p, got %v", gotBody["mode"])
	}
	if gotBody["duration"] != "10" {
		t.Fatalf("expected duration snapped to '10', got %v", gotBody["duration"])
	}
	if gotBody["sound"] != "off" {
		t.Fatalf("expected sound='off' when GenerateAudio=false, got %v", gotBody["sound"])
	}
	imgs, ok := gotBody["image_list"].([]any)
	if !ok || len(imgs) != 2 {
		t.Fatalf("expected 2 image_list entries, got %#v", gotBody["image_list"])
	}
}

func TestSubmitGeminiVideo_EnforcesMax3RefsExclusiveAndGenerateAudio(t *testing.T) {
	var mu sync.Mutex
	var gotBody map[string]any

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		_ = json.NewDecoder(r.Body).Decode(&gotBody)
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"name":"operations/veo-op-1"}`))
	}))
	defer srv.Close()

	resolver := &fakeResolver{
		resolveFn: func(_ context.Context, p domainprovider.Purpose, _ string) (domainprovider.ResolvedModel, error) {
			return domainprovider.ResolvedModel{
				Purpose: p,
				Ref:     domainprovider.ModelRef{ProviderID: domainprovider.IDGeminiAIStudio, ModelID: "veo-3.1-generate-preview"},
				Model: domainprovider.Model{
					ModelID:    "veo-3.1-generate-preview",
					Capability: domainprovider.CapabilityVideo,
					Facts:      domainprovider.ModelFacts{Durations: []int{4, 6, 8}, Resolutions: []string{"720p", "1080p"}, Audio: true},
				},
				Builtin: &domainprovider.Resolved{
					ProviderID: domainprovider.IDGeminiAIStudio,
					BaseURL:    srv.URL + "/v1beta",
					Secrets:    map[string]string{"api_key": "gem-key"},
				},
			}, nil
		},
	}

	svc, outDir := testService(t, resolver)
	start := writeTinyPNG(t, outDir, "start.png")
	r1 := writeTinyPNG(t, outDir, "r1.png")
	r2 := writeTinyPNG(t, outDir, "r2.png")
	r3 := writeTinyPNG(t, outDir, "r3.png")
	r4 := writeTinyPNG(t, outDir, "r4.png")

	tok, err := svc.SubmitVideoJob(context.Background(), domainmedia.VideoRequest{
		ModelRef:        "gemini-aistudio/veo-3.1-generate-preview",
		Prompt:          "Cinematic alley tracking shot",
		Resolution:      "1080p",
		DurationSec:     5, // closer to 4 or 6 -> snaps to 4 (first min diff)
		GenerateAudio:   false,
		StartImage:      start,
		ReferenceImages: []string{r1, r2, r3, r4}, // 4 provided; Veo caps at 3 and omits image when referenceImages is set
		OutputDir:       outDir,
	})
	if err != nil {
		t.Fatalf("SubmitVideoJob: %v", err)
	}
	if tok.ProviderJobID != "operations/veo-op-1" {
		t.Fatalf("unexpected op name: %+v", tok)
	}

	mu.Lock()
	defer mu.Unlock()
	instances, _ := gotBody["instances"].([]any)
	inst, _ := instances[0].(map[string]any)
	refs, _ := inst["referenceImages"].([]any)
	if len(refs) != 3 {
		t.Fatalf("expected Veo referenceImages capped at 3, got %d", len(refs))
	}
	if _, hasImage := inst["image"]; hasImage {
		t.Fatalf("expected Veo to keep referenceImages exclusive from image")
	}
	params, _ := gotBody["parameters"].(map[string]any)
	if params["generateAudio"] != false {
		t.Fatalf("expected generateAudio=false on veo-3, got %#v", params["generateAudio"])
	}
	if params["resolution"] != "1080p" {
		t.Fatalf("expected resolution=1080p, got %#v", params["resolution"])
	}
}

func TestGenerateTTS_OpenAIAndGeminiStyleInstruction(t *testing.T) {
	t.Run("OpenAI_GPT4oMiniTTS_Instructions", func(t *testing.T) {
		var gotBody map[string]any
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_ = json.NewDecoder(r.Body).Decode(&gotBody)
			w.Header().Set("Content-Type", "audio/mpeg")
			_, _ = w.Write([]byte("ID3MP3DATA"))
		}))
		defer srv.Close()

		resolver := &fakeResolver{
			resolveFn: func(_ context.Context, p domainprovider.Purpose, _ string) (domainprovider.ResolvedModel, error) {
				return domainprovider.ResolvedModel{
					Purpose: p,
					Ref:     domainprovider.ModelRef{ProviderID: domainprovider.IDOpenAI, ModelID: "gpt-4o-mini-tts"},
					Model:   domainprovider.Model{ModelID: "gpt-4o-mini-tts", Capability: domainprovider.CapabilityTTS},
					Builtin: &domainprovider.Resolved{ProviderID: domainprovider.IDOpenAI, BaseURL: srv.URL + "/v1", Secrets: map[string]string{"api_key": "sk-test"}},
				}, nil
			},
		}

		svc, outDir := testService(t, resolver)
		res, err := svc.GenerateTTS(context.Background(), domainmedia.TTSRequest{
			ModelRef:         "openai/gpt-4o-mini-tts",
			Text:             "Đừng quay đầu lại.",
			Voice:            "nova",
			StyleInstruction: "whisper quietly with urgent fear",
			Format:           "mp3",
			OutputDir:        outDir,
		})
		if err != nil {
			t.Fatalf("GenerateTTS: %v", err)
		}
		if res.Path == "" {
			t.Fatal("expected output path")
		}
		if gotBody["instructions"] != "whisper quietly with urgent fear" {
			t.Fatalf("expected OpenAI instructions field, got %#v", gotBody["instructions"])
		}
	})

	t.Run("Gemini_TTS_StylePrefix", func(t *testing.T) {
		var gotBody map[string]any
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_ = json.NewDecoder(r.Body).Decode(&gotBody)
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"candidates":[{"content":{"parts":[{"inlineData":{"mimeType":"audio/wav","data":"UklGRg=="}}]}}]}`))
		}))
		defer srv.Close()

		resolver := &fakeResolver{
			resolveFn: func(_ context.Context, p domainprovider.Purpose, _ string) (domainprovider.ResolvedModel, error) {
				return domainprovider.ResolvedModel{
					Purpose: p,
					Ref:     domainprovider.ModelRef{ProviderID: domainprovider.IDGeminiAIStudio, ModelID: "gemini-2.5-flash-preview-tts"},
					Model:   domainprovider.Model{ModelID: "gemini-2.5-flash-preview-tts", Capability: domainprovider.CapabilityTTS},
					Builtin: &domainprovider.Resolved{ProviderID: domainprovider.IDGeminiAIStudio, BaseURL: srv.URL + "/v1beta", Secrets: map[string]string{"api_key": "gem-key"}},
				}, nil
			},
		}

		svc, outDir := testService(t, resolver)
		if _, err := svc.GenerateTTS(context.Background(), domainmedia.TTSRequest{
			ModelRef:         "gemini-aistudio/gemini-2.5-flash-preview-tts",
			Text:             "Thành phố ngủ quên trong mưa.",
			StyleInstruction: "warm cinematic documentary commentary",
			Format:           "wav",
			OutputDir:        outDir,
		}); err != nil {
			t.Fatalf("GenerateTTS gemini: %v", err)
		}
		raw, _ := json.Marshal(gotBody)
		if !strings.Contains(string(raw), "warm cinematic documentary commentary") {
			t.Fatalf("expected Gemini TTS payload to include StyleInstruction, got %s", string(raw))
		}
	})
}
