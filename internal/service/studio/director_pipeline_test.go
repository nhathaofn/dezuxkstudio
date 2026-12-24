package studio

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"app/internal/apperr"
	"app/internal/config"
	"app/internal/contracts"
	domainbinaries "app/internal/domain/binaries"
	domainprovider "app/internal/domain/provider"
	domainstudio "app/internal/domain/studio"
	"app/internal/storage/sqlite"
)

type stubReadiness struct {
	facts map[domainprovider.Purpose]*domainprovider.ModelFacts
}

func (s *stubReadiness) CheckCapabilityReadiness(_ context.Context, purpose domainprovider.Purpose, modelRef string) contracts.StudioCapabilityReadiness {
	return contracts.StudioCapabilityReadiness{
		Ready:    true,
		Provider: "stub",
		Model:    modelRef,
	}
}

func (s *stubReadiness) ResolveModelFacts(_ context.Context, purpose domainprovider.Purpose, _ string) *domainprovider.ModelFacts {
	if s.facts == nil {
		return nil
	}
	return s.facts[purpose]
}

func (s *stubReadiness) CheckBinaryReadiness(_ context.Context, id domainbinaries.BinaryID) contracts.StudioCapabilityReadiness {
	return contracts.StudioCapabilityReadiness{Ready: true, Provider: string(id)}
}

func makeMinimalDocxBytes(t *testing.T, paragraphs ...string) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	w, err := zw.Create("word/document.xml")
	if err != nil {
		t.Fatal(err)
	}
	var body strings.Builder
	body.WriteString(`<?xml version="1.0" encoding="UTF-8" standalone="yes"?>`)
	body.WriteString(`<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body>`)
	for _, p := range paragraphs {
		body.WriteString(`<w:p><w:r><w:t>`)
		body.WriteString(p)
		body.WriteString(`</w:t></w:r></w:p>`)
	}
	body.WriteString(`</w:body></w:document>`)
	if _, err := w.Write([]byte(body.String())); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func writeDummyFile(t *testing.T, dir, name, content string) string {
	t.Helper()
	p := filepath.Join(dir, name)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestStrictProjectConfigLockAndOverride(t *testing.T) {
	proj := domainstudio.Project{
		Title:                  "Locked Film",
		Genre:                  domainstudio.GenreDrama,
		ProductionMode:         domainstudio.ModeStoryboardI2V,
		AspectRatio:            "16:9",
		DefaultImageModel:      "ark/seedream-4",
		DefaultVideoModel:      "kling/kling-v2-1",
		DefaultImageResolution: "2K",
		DefaultVideoResolution: "1080p",
		DefaultVideoQuality:    domainstudio.VideoQualityPro,
		AudioStrategy:          domainstudio.AudioStrategyHybrid,
		StrictProjectConfig:    true,
	}
	cfg := ResolveEffectiveProjectConfig(proj, &domainprovider.ModelFacts{
		Durations:   []int{5, 10},
		Resolutions: []string{"720p", "1080p"},
		Audio:       true,
	}, nil)

	// Matching model & resolution allowed.
	if err := cfg.ValidateOverride("generate_videos", "kling/kling-v2-1", "1080p"); err != nil {
		t.Fatalf("matching override should succeed, got %v", err)
	}

	// Mismatched model blocked with errors.studio.project_config_locked.
	err := cfg.ValidateOverride("generate_videos", "openai/sora-2", "")
	var appErr *apperr.Error
	if !errors.As(err, &appErr) || appErr.Code != apperr.CodeValidation || appErr.Details["msg_key"] != "errors.studio.project_config_locked" {
		t.Fatalf("expected project_config_locked for model override, got %v", err)
	}

	// Mismatched resolution blocked.
	err = cfg.ValidateOverride("generate_keyframes", "", "4K")
	appErr = nil
	if !errors.As(err, &appErr) || appErr.Code != apperr.CodeValidation || appErr.Details["msg_key"] != "errors.studio.project_config_locked" {
		t.Fatalf("expected project_config_locked for image resolution override, got %v", err)
	}

	// Unlocking strict_project_config permits overrides.
	proj.StrictProjectConfig = false
	unlocked := ResolveEffectiveProjectConfig(proj, nil, nil)
	if err := unlocked.ValidateOverride("generate_videos", "openai/sora-2", "720p"); err != nil {
		t.Fatalf("expected unlocked project config to allow override, got %v", err)
	}
}

func TestProviderVideoProfileMatrix_All7FamiliesAndHardBlocks(t *testing.T) {
	dir := t.TempDir()
	charImg := writeDummyFile(t, dir, "char_an.png", "PNG-CHAR")
	charAltImg := writeDummyFile(t, dir, "char_an_alt.png", "PNG-CHAR-ALT")
	sceneImg := writeDummyFile(t, dir, "scene_alley.png", "PNG-SCENE")
	propImg := writeDummyFile(t, dir, "prop_key.png", "PNG-PROP")
	kfImg := writeDummyFile(t, dir, "kf_01.png", "PNG-KF")

	assets := []domainstudio.AssetEntry{
		{
			ID: "a-char", Kind: domainstudio.AssetCharacter, Name: "An", CodeTag: "@An",
			PrimaryPath: charImg,
			ReferenceProfile: &domainstudio.AssetReferenceProfile{
				ReferenceCallout: "Courier An in black trench coat",
			},
		},
		{
			ID: "a-char-alt", Kind: domainstudio.AssetCharacter, Name: "An Alt", CodeTag: "@An_Alt",
			PrimaryPath: charAltImg,
		},
		{
			ID: "a-scene", Kind: domainstudio.AssetScene, Name: "Rainy Alley", CodeTag: "@Alley",
			PrimaryPath: sceneImg,
			ReferenceProfile: &domainstudio.AssetReferenceProfile{
				ReferenceCallout: "Neon-lit wet cobblestone alley at midnight",
			},
		},
		{
			ID: "a-prop", Kind: domainstudio.AssetProp, Name: "Brass Key", CodeTag: "@BrassKey",
			PrimaryPath: propImg,
			ReferenceProfile: &domainstudio.AssetReferenceProfile{
				ReferenceCallout: "Engraved antique brass key",
			},
		},
	}

	baseShot := domainstudio.Shot{
		ID:           "sh-1",
		Seq:          1,
		ShotMode:     domainstudio.ShotModeSingle,
		DurationSec:  7,
		ImagePrompt:  "Medium shot of @An holding @BrassKey in @Alley",
		VideoPrompt:  "@An and @An_Alt walk slowly through @Alley holding @BrassKey",
		RefAssetTags: []string{"@An", "@Alley", "@BrassKey"},
		KeyframePath: kfImg,
	}

	t.Run("Ark_Seedance_FirstFrameAndRefs", func(t *testing.T) {
		proj := domainstudio.Project{
			ProductionMode:         domainstudio.ModeStoryboardI2V,
			DefaultVideoModel:      "ark/doubao-seedance-1-0-pro",
			DefaultVideoResolution: "1080p",
			AudioStrategy:          domainstudio.AudioStrategyHybrid,
		}
		cfg := ResolveEffectiveProjectConfig(proj, &domainprovider.ModelFacts{Durations: []int{5, 10}, Audio: true}, nil)
		req, issues, err := CompileShotVideoRequest(cfg, baseShot, assets, "", "", dir)
		if err != nil || len(issues) != 0 {
			t.Fatalf("ark compile failed: err=%v issues=%+v", err, issues)
		}
		if req.StartImage != kfImg {
			t.Fatalf("expected ark StartImage=keyframe, got %q", req.StartImage)
		}
		if len(req.ReferenceImages) != 3 {
			t.Fatalf("expected ark 3 ReferenceImages alongside StartImage, got %d", len(req.ReferenceImages))
		}
		if req.DurationSec != 5 {
			t.Fatalf("expected duration 7 clamped to 5 (distance 2 vs 3), got %d", req.DurationSec)
		}
		if !strings.Contains(req.Prompt, "@An") || !strings.Contains(req.Prompt, "Reference images:") {
			t.Fatalf("expected ark reference mapping in prompt, got %q", req.Prompt)
		}
	})

	t.Run("Gemini_Veo_ExclusiveR2VMax3Refs", func(t *testing.T) {
		proj := domainstudio.Project{
			ProductionMode:         domainstudio.ModeR2V,
			DefaultVideoModel:      "gemini-aistudio/veo-3.1-generate-preview",
			DefaultVideoResolution: "1080p",
			AudioStrategy:          domainstudio.AudioStrategyTTSDub,
		}
		cfg := ResolveEffectiveProjectConfig(proj, &domainprovider.ModelFacts{Durations: []int{4, 6, 8}, Audio: true}, nil)
		sh := baseShot
		sh.ShotMode = domainstudio.ShotModeR2V
		sh.RefAssetTags = []string{"@An", "@An_Alt", "@Alley", "@BrassKey"} // 4 refs -> capped to 3
		req, _, err := CompileShotVideoRequest(cfg, sh, assets, "", "", dir)
		if err != nil {
			t.Fatalf("veo compile failed: %v", err)
		}
		if req.StartImage != "" {
			t.Fatalf("expected Veo R2V to keep StartImage empty when using ReferenceImages, got %q", req.StartImage)
		}
		if len(req.ReferenceImages) != 3 {
			t.Fatalf("expected Veo ReferenceImages capped at 3, got %d", len(req.ReferenceImages))
		}
		if req.GenerateAudio {
			t.Fatal("expected GenerateAudio=false for AudioStrategyTTSDub")
		}
	})

	t.Run("Kling_QualityModeAndMultiImage", func(t *testing.T) {
		proj := domainstudio.Project{
			ProductionMode:         domainstudio.ModeR2V,
			DefaultVideoModel:      "kling/kling-v2-1",
			DefaultVideoResolution: "720p",
			DefaultVideoQuality:    domainstudio.VideoQualityPro,
			AudioStrategy:          domainstudio.AudioStrategyNative,
		}
		cfg := ResolveEffectiveProjectConfig(proj, &domainprovider.ModelFacts{Durations: []int{5, 10}, Audio: true}, nil)
		sh := baseShot
		sh.ShotMode = domainstudio.ShotModeR2V
		req, _, err := CompileShotVideoRequest(cfg, sh, assets, "", "", dir)
		if err != nil {
			t.Fatalf("kling compile failed: %v", err)
		}
		if req.QualityMode != "pro" {
			t.Fatalf("expected Kling QualityMode='pro', got %q", req.QualityMode)
		}
		if len(req.ReferenceImages) != 4 || len(req.ReferenceLabels) != 4 {
			t.Fatalf("expected 4 Kling refs & labels (storyboard + 3 assets), got %d / %d", len(req.ReferenceImages), len(req.ReferenceLabels))
		}
	})

	t.Run("Vidu_BoundarySafeAtIndexRewrite", func(t *testing.T) {
		proj := domainstudio.Project{
			ProductionMode:    domainstudio.ModeR2V,
			DefaultVideoModel: "vidu/viduq2",
		}
		cfg := ResolveEffectiveProjectConfig(proj, &domainprovider.ModelFacts{Durations: []int{4, 8}}, nil)
		sh := baseShot
		sh.ShotMode = domainstudio.ShotModeR2V
		sh.RefAssetTags = []string{"@An", "@Alley"}
		req, _, err := CompileShotVideoRequest(cfg, sh, assets, "", "", dir)
		if err != nil {
			t.Fatalf("vidu compile failed: %v", err)
		}
		// Order is Character -> Scene -> Prop: @An => @1, @Alley => @2. @An_Alt must remain untouched!
		if !strings.Contains(req.Prompt, "@1 and @An_Alt walk slowly through @2") {
			t.Fatalf("expected boundary-safe Vidu rewrite (@1 and @An_Alt ... @2), got %q", req.Prompt)
		}
	})

	t.Run("SingleImageProviders_OpenAI_MiniMax_DashScope_RequireStoryboard", func(t *testing.T) {
		for _, modelRef := range []string{"openai/sora-2", "minimax/MiniMax-Hailuo-2.3", "dashscope/wan2.6-i2v"} {
			proj := domainstudio.Project{
				ProductionMode:    domainstudio.ModeStoryboardI2V,
				DefaultVideoModel: modelRef,
			}
			cfg := ResolveEffectiveProjectConfig(proj, nil, nil)
			req, _, err := CompileShotVideoRequest(cfg, baseShot, assets, "", "", dir)
			if err != nil {
				t.Fatalf("%s compile with keyframe failed: %v", modelRef, err)
			}
			if req.StartImage != kfImg || len(req.ReferenceImages) != 0 {
				t.Fatalf("%s expected StartImage=keyframe and 0 ReferenceImages, got start=%q refs=%d", modelRef, req.StartImage, len(req.ReferenceImages))
			}
			if !strings.Contains(req.Prompt, "Courier An in black trench coat") {
				t.Fatalf("%s expected anchored ReferenceCallout in prompt, got %q", modelRef, req.Prompt)
			}

			// Missing Storyboard keyframe MUST hard-block!
			noKF := baseShot
			noKF.KeyframePath = ""
			_, issues, err := CompileShotVideoRequest(cfg, noKF, assets, "", "", dir)
			if err == nil || len(issues) == 0 {
				t.Fatalf("%s expected hard block when Storyboard Keyframe is missing", modelRef)
			}
		}
	})

	t.Run("MissingAssetTagOnDisk_HardBlocksVideoAndKeyframe", func(t *testing.T) {
		proj := domainstudio.Project{
			ProductionMode:    domainstudio.ModeStoryboardI2V,
			DefaultVideoModel: "ark/doubao-seedance-1-0-pro",
		}
		cfg := ResolveEffectiveProjectConfig(proj, nil, nil)
		brokenAssets := []domainstudio.AssetEntry{
			{ID: "a-char", Kind: domainstudio.AssetCharacter, Name: "An", CodeTag: "@An", PrimaryPath: ""}, // no image!
		}
		sh := domainstudio.Shot{
			ID:           "sh-missing",
			Seq:          2,
			ImagePrompt:  "@An stands in rain",
			VideoPrompt:  "@An turns around",
			RefAssetTags: []string{"@An"},
			KeyframePath: kfImg,
		}
		_, kfIssues, kfErr := CompileKeyframeImageRequest(cfg, sh, brokenAssets, "", "", dir)
		if kfErr == nil || len(kfIssues) == 0 {
			t.Fatal("expected CompileKeyframeImageRequest to hard-block on missing @An primary_path")
		}
		_, vidIssues, vidErr := CompileShotVideoRequest(cfg, sh, brokenAssets, "", "", dir)
		if vidErr == nil || len(vidIssues) == 0 {
			t.Fatal("expected CompileShotVideoRequest to hard-block on missing @An primary_path")
		}
	})
}

func TestCompileAssetImagePrompt_OneSheetCharacterAndHygiene(t *testing.T) {
	proj := domainstudio.Project{StylePrompt: "Neo-noir cel shaded anime"}

	charPrompt := CompileAssetImagePrompt(proj, domainstudio.AssetEntry{
		Kind:        domainstudio.AssetCharacter,
		Name:        "An",
		CodeTag:     "@An",
		Description: "Night courier",
		ReferenceProfile: &domainstudio.AssetReferenceProfile{
			FaceDetails:   "sharp eyes, scar on left brow",
			OutfitDetails: "dark waterproof trench coat, combat boots",
		},
	})
	for _, want := range []string{
		"composite character reference sheet",
		"without head",
		"neck down",
		"solid neutral light-gray studio background",
		"no text",
		"no watermark",
		"no unrelated props",
	} {
		if !strings.Contains(strings.ToLower(charPrompt), strings.ToLower(want)) {
			t.Fatalf("expected character 1-sheet prompt to contain %q, got:\n%s", want, charPrompt)
		}
	}

	propPrompt := CompileAssetImagePrompt(proj, domainstudio.AssetEntry{
		Kind:        domainstudio.AssetProp,
		Name:        "Brass Key",
		CodeTag:     "@BrassKey",
		Description: "Antique engraved brass key",
	})
	if !strings.Contains(strings.ToLower(propPrompt), "no human hands") || !strings.Contains(strings.ToLower(propPrompt), "no text") {
		t.Fatalf("expected prop hygiene rules, got:\n%s", propPrompt)
	}

	scenePrompt := CompileAssetImagePrompt(proj, domainstudio.AssetEntry{
		Kind:        domainstudio.AssetScene,
		Name:        "Alley",
		CodeTag:     "@Alley",
		Description: "Rainy neon alley at midnight",
	})
	if !strings.Contains(strings.ToLower(scenePrompt), "no characters or people") {
		t.Fatalf("expected empty scene establishing rule, got:\n%s", scenePrompt)
	}
}

func TestSpeechDeliveryAndAudioStrategy_TTSRouting(t *testing.T) {
	proj := domainstudio.Project{
		Genre:                 domainstudio.GenreDrama,
		ScriptLanguage:        "vi",
		AudioStrategy:         domainstudio.AudioStrategyHybrid,
		DefaultTTSModel:       "openai/gpt-4o-mini-tts",
		NarratorVoiceProvider: "gemini-aistudio/gemini-2.5-flash-preview-tts",
		NarratorVoiceID:       "Kore",
		NarratorVoiceStyle:    "warm documentary narrator",
	}
	cfgNativeCapable := ResolveEffectiveProjectConfig(proj, &domainprovider.ModelFacts{Audio: true}, nil)

	// 1. Spoken dialogue under hybrid + native-capable video model: uses native audio, no TTS needed.
	spokenShot := domainstudio.Shot{
		Dialogues: []domainstudio.DialogueLine{
			{Speaker: "@An", Line: "Ai đó?", Emotion: "tense", Delivery: domainstudio.DeliveryWhisper},
		},
	}
	if !EffectiveShotGenerateAudio(cfgNativeCapable, spokenShot) {
		t.Fatal("expected spoken/whisper dialogue under hybrid + native-capable video model to enable GenerateAudio")
	}

	// 2. Inner thought under hybrid: MUST mute native audio and route to TTS!
	thoughtShot := domainstudio.Shot{
		Dialogues: []domainstudio.DialogueLine{
			{Speaker: "@An", Line: "Mình không thể quay lại nữa.", Emotion: "melancholic", Delivery: domainstudio.DeliveryInnerThought},
		},
	}
	if EffectiveShotGenerateAudio(cfgNativeCapable, thoughtShot) {
		t.Fatal("expected inner_thought under hybrid to disable video GenerateAudio")
	}
	if !ShotRequiresTTS(proj, thoughtShot) {
		t.Fatal("expected inner_thought under hybrid to require TTS")
	}
	voiceMap := buildVoiceBySpeakerMap([]domainstudio.AssetEntry{
		{Kind: domainstudio.AssetCharacter, Name: "An", CodeTag: "@An", VoiceID: "nova", VoiceStyle: "husky low"},
	})
	thoughtSegs := buildShotTTSSegmentsWithProject(proj, thoughtShot, "", "", voiceMap)
	if len(thoughtSegs) != 1 || thoughtSegs[0].VoiceID != "nova" || !strings.Contains(thoughtSegs[0].StyleInstruction, "inner monologue") {
		t.Fatalf("unexpected inner_thought TTS segments: %+v", thoughtSegs)
	}

	// 3. Narration / commentary shot: always mutes video audio under hybrid and uses Project NarratorVoice*.
	commentaryShot := domainstudio.Shot{
		NarrationText: "Đêm Sài Gòn không bao giờ thực sự ngủ.",
		NarrationKind: domainstudio.NarrationKindCommentary,
		NarrationTone: "reflective",
	}
	if EffectiveShotGenerateAudio(cfgNativeCapable, commentaryShot) {
		t.Fatal("expected commentary narration under hybrid to disable video GenerateAudio")
	}
	if !ShotRequiresTTS(proj, commentaryShot) {
		t.Fatal("expected commentary narration under hybrid to require TTS")
	}
	narSegs := buildShotTTSSegmentsWithProject(proj, commentaryShot, "", "", voiceMap)
	if len(narSegs) != 1 ||
		narSegs[0].ModelRef != "gemini-aistudio/gemini-2.5-flash-preview-tts" ||
		narSegs[0].VoiceID != "Kore" ||
		!strings.Contains(narSegs[0].StyleInstruction, "commentary") ||
		!strings.Contains(narSegs[0].StyleInstruction, "warm documentary narrator") {
		t.Fatalf("unexpected commentary TTS segment: %+v", narSegs)
	}

	// 4. tts_dub strategy forces GenerateAudio=false and ShotRequiresTTS=true even on spoken dialogue.
	projTTS := proj
	projTTS.AudioStrategy = domainstudio.AudioStrategyTTSDub
	cfgTTS := ResolveEffectiveProjectConfig(projTTS, &domainprovider.ModelFacts{Audio: true}, nil)
	if EffectiveShotGenerateAudio(cfgTTS, spokenShot) {
		t.Fatal("expected tts_dub to disable GenerateAudio")
	}
	if !ShotRequiresTTS(projTTS, spokenShot) {
		t.Fatal("expected tts_dub to require TTS for spoken dialogue")
	}
}

func TestImportScriptFile_DocxAndWorkflowPlan4GateDoD(t *testing.T) {
	dir := t.TempDir()
	db, err := sqlite.Open(context.Background(), sqlite.Options{
		Path:          filepath.Join(dir, "studio.db"),
		BackupDir:     filepath.Join(dir, "backups"),
		BackupsToKeep: 1,
		BusyTimeout:   time.Second,
		Logger:        slog.New(slog.DiscardHandler),
	})
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	projectsDir := filepath.Join(dir, "projects")
	_ = os.MkdirAll(projectsDir, 0o755)
	repo := sqlite.NewStudioRepository(db)
	svc := New(Options{
		Repo:         repo,
		Readiness:    &stubReadiness{},
		StudioConfig: config.Default(config.ModeDesktop).Studio,
		ProjectsDir:  projectsDir,
		Logger:       slog.New(slog.DiscardHandler),
	})
	ctx := context.Background()

	created, err := svc.CreateProject(ctx, contracts.StudioProjectCreatePayload{
		Title:         "Rainy Night",
		Genre:         domainstudio.GenreNarration,
		AudioStrategy: domainstudio.AudioStrategyHybrid,
	})
	if err != nil {
		t.Fatalf("CreateProject: %v", err)
	}
	projID := created.Project.ID
	epID := created.ActiveEpisode.Episode.ID

	// 1. Test ImportScriptFile with real .docx zip bytes via base64 upload.
	docxBytes := makeMinimalDocxBytes(t, "CẢNH 1 - HẺM MƯA ĐÊM", "An lặng lẽ bước đi dưới ánh đèn neon.")
	saveTrue := true
	impRes, err := svc.ImportScriptFile(ctx, contracts.StudioImportScriptFilePayload{
		EpisodeID:     epID,
		FileName:      "ep01.docx",
		DataBase64:    base64.StdEncoding.EncodeToString(docxBytes),
		SaveToEpisode: &saveTrue,
	})
	if err != nil {
		t.Fatalf("ImportScriptFile(.docx): %v", err)
	}
	if !impRes.Saved || !strings.Contains(impRes.Text, "CẢNH 1 - HẺM MƯA ĐÊM") || !strings.Contains(impRes.Text, "An lặng lẽ bước đi") {
		t.Fatalf("unexpected ImportScriptFile result: %+v", impRes)
	}

	// 2. Build all required media files on disk to test all 4 DoD gates cleanly.
	assetImg := writeDummyFile(t, dir, "an_sheet.png", "PNG")
	kfImg := writeDummyFile(t, dir, "shot1_kf.png", "PNG")
	vidFile := writeDummyFile(t, dir, "shot1.mp4", "MP4")
	ttsFile := writeDummyFile(t, dir, "shot1_tts.mp3", "MP3")
	finalMP4 := writeDummyFile(t, dir, "final_ep01.mp4", "MP4FINAL")

	// Also persist a minimal normalized_script.json so step 1 is done.
	epRoot := filepath.Join(created.Project.RootDir, "ep01")
	scriptJSONPath := filepath.Join(epRoot, "script", "normalized_script.json")
	rawNS, _ := json.Marshal(domainstudio.NormalizedScript{
		Title: "Ep 1",
		Genre: domainstudio.GenreNarration,
		Scenes: []domainstudio.Scene{{
			Code: "S01", Title: "Alley",
			Beats: []domainstudio.Beat{{Code: "B01", Description: "Walk", DurationSec: 5}},
		}},
	})
	writeDummyFile(t, filepath.Dir(scriptJSONPath), filepath.Base(scriptJSONPath), string(rawNS))

	if _, err := repo.UpsertAsset(ctx, domainstudio.AssetEntry{
		ID: "asset-1", ProjectID: projID, Kind: domainstudio.AssetCharacter,
		Name: "An", CodeTag: "@An", Prompt: "sheet", PrimaryPath: assetImg, UpdatedAt: 1000,
	}); err != nil {
		t.Fatal(err)
	}
	shot := domainstudio.Shot{
		ID:            "shot-1",
		EpisodeID:     epID,
		Seq:           1,
		SceneCode:     "S01",
		Title:         "Alley Walk",
		ShotMode:      domainstudio.ShotModeSingle,
		DurationSec:   5,
		ImagePrompt:   "@An walking",
		VideoPrompt:   "slow push in",
		NarrationText: "Đêm mưa rơi trên phố cũ.",
		NarrationKind: domainstudio.NarrationKindNarration,
		RefAssetTags:  []string{"@An"},
		KeyframePath:  kfImg,
		VideoPath:     vidFile,
		AudioPath:     "", // intentionally missing first -> Gate 3 must block!
		Status:        domainstudio.ShotVideoReady,
		UpdatedAt:     2000,
	}
	if _, err := repo.UpsertShot(ctx, shot); err != nil {
		t.Fatal(err)
	}

	// Gate 3 check: missing TTS audio for narration shot blocks completion.
	plan, err := svc.GetWorkflowPlan(ctx, epID)
	if err != nil {
		t.Fatalf("GetWorkflowPlan (gate 3): %v", err)
	}
	if plan.NextAction.Action == "complete" || len(plan.PipelineSteps) != 6 {
		t.Fatalf("expected non-complete plan with 6 pipeline steps, got next=%q steps=%d", plan.NextAction.Action, len(plan.PipelineSteps))
	}

	// Add TTS audio, then add a failing QC report -> Gate 2 must block until qc_waived=true!
	shot.AudioPath = ttsFile
	shot.UpdatedAt = 3000
	if _, err := repo.UpsertShot(ctx, shot); err != nil {
		t.Fatal(err)
	}
	if _, err := repo.CreateQCReport(ctx, domainstudio.QCReport{
		ID: "qc-1", ProjectID: projID, EpisodeID: epID,
		TargetKind: domainstudio.TargetVideo, TargetID: shot.ID,
		Verdict: domainstudio.QCFail, CreatedAt: 3100,
	}); err != nil {
		t.Fatal(err)
	}
	// Record fresh export from /editor -> Gate 4 passes, but Gate 2 (QC fail) still blocks!
	if err := svc.RecordEpisodeFinalExport(ctx, epID, finalMP4, "asset-ed-1", string(domainstudio.FinalVideoSourceEditor), 4000); err != nil {
		t.Fatalf("RecordEpisodeFinalExport: %v", err)
	}
	plan, err = svc.GetWorkflowPlan(ctx, epID)
	if err != nil {
		t.Fatalf("GetWorkflowPlan (gate 2 QC fail): %v", err)
	}
	if plan.NextAction.Action == "complete" {
		t.Fatalf("expected QC fail to block completion, got next_action=complete")
	}

	// Waive QC on shot (UpsertShot stamps UpdatedAt=now, past previous final_video_exported_at=4000 -> Gate 4 stale check!).
	shot.QCWaived = true
	savedShot, err := repo.UpsertShot(ctx, shot)
	if err != nil {
		t.Fatal(err)
	}
	plan, err = svc.GetWorkflowPlan(ctx, epID)
	if err != nil {
		t.Fatalf("GetWorkflowPlan (gate 4 stale): %v", err)
	}
	if plan.NextAction.Action == "complete" || plan.ExportStatus == nil || !plan.ExportStatus.Stale {
		t.Fatalf("expected stale final_video export to block completion, got next=%q export=%+v", plan.NextAction.Action, plan.ExportStatus)
	}

	// Re-export fresh MP4 after shot update -> ALL 4 gates satisfied -> next_action == "complete"!
	if err := repo.UpdateEpisodeFinalExport(ctx, epID, finalMP4, "asset-ed-2", string(domainstudio.FinalVideoSourceEditor), savedShot.UpdatedAt+1000); err != nil {
		t.Fatal(err)
	}
	plan, err = svc.GetWorkflowPlan(ctx, epID)
	if err != nil {
		t.Fatalf("GetWorkflowPlan (all 4 gates pass): %v", err)
	}
	if plan.NextAction.Action != "complete" {
		t.Fatalf("expected next_action=complete when all 4 DoD gates pass, got %q blocking=%+v export=%+v", plan.NextAction.Action, plan.BlockingIssues, plan.ExportStatus)
	}
	if plan.ExportStatus == nil || !plan.ExportStatus.Exists || plan.ExportStatus.Stale || plan.ExportStatus.Source != string(domainstudio.FinalVideoSourceEditor) {
		t.Fatalf("unexpected final ExportStatus: %+v", plan.ExportStatus)
	}
}
