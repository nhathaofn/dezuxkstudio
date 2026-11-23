package studio

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"unicode/utf8"

	"app/internal/apperr"
	"app/internal/config"
	"app/internal/contracts"
	domainbinaries "app/internal/domain/binaries"
	domainmedia "app/internal/domain/mediagen"
	domainstudio "app/internal/domain/studio"
	"app/internal/engine"
	"app/internal/paths"
	"app/internal/progress"
	"app/internal/service/media"
)

type stubTextGenerator struct {
	mu       sync.Mutex
	requests []domainmedia.TextRequest
	err      error
}

func (s *stubTextGenerator) GenerateText(_ context.Context, req domainmedia.TextRequest) (domainmedia.TextResult, error) {
	s.mu.Lock()
	s.requests = append(s.requests, req)
	s.mu.Unlock()
	if s.err != nil {
		return domainmedia.TextResult{}, s.err
	}

	switch req.JSONSchemaName {
	case "normalized_script":
		payload := json.RawMessage(`{
			"title": "Rainy Neon",
			"genre": "drama",
			"aspect_ratio": "16:9",
			"logline": "A courier finds a glowing key in a midnight diner.",
			"language": "vi",
			"characters": ["Minh"],
			"scenes": [
				{
					"code": "S01",
					"title": "Midnight Diner",
					"location": "Old Cafe",
					"time_of_day": "NIGHT",
					"summary": "Minh enters out of the rain.",
					"beats": [
						{
							"code": "",
							"description": "Minh shakes off rain by the counter.",
							"visual_hint": "Neon reflection on wet jacket",
							"camera_hint": "Medium close-up",
							"duration_sec": 0,
							"asset_tags": ["@Minh", "@OldCafe"],
							"dialogues": [{"speaker": "Minh", "line": "Cho một ly đen nóng.", "emotion": "tired"}]
						}
					]
				}
			]
		}`)
		return domainmedia.TextResult{
			Text:       string(payload),
			ParsedJSON: payload,
			Provider:   "MockLLM",
			Model:      "mock-text-1",
		}, nil

	case "asset_bible":
		payload := json.RawMessage(`{
			"style_prompt": "Neo-noir anime realism",
			"assets": [
				{
					"kind": "character",
					"name": "Minh",
					"code_tag": "minh",
					"description": "Courier in wet trench coat",
					"prompt": "3-view turnaround sheet of Minh in dark trench coat, neutral studio backdrop"
				},
				{
					"kind": "character",
					"name": "Minh Duplicate",
					"code_tag": "@Minh",
					"description": "Duplicate tag should be deduplicated",
					"prompt": "Duplicate"
				},
				{
					"kind": "scene",
					"name": "Old Cafe",
					"code_tag": "@OldCafe",
					"description": "Rain-streaked retro cafe window with amber neon",
					"prompt": "Wide establishing concept sheet of retro Asian cafe interior at night"
				}
			]
		}`)
		return domainmedia.TextResult{
			Text:       string(payload),
			ParsedJSON: payload,
			Provider:   "MockLLM",
			Model:      "mock-text-1",
		}, nil

	case "shot_prompt_package":
		payload := json.RawMessage(`{
			"episode_title": "Rainy Neon",
			"production_mode": "storyboard_i2v",
			"shots": [
				{
					"seq": 9,
					"scene_code": "S01",
					"title": "Diner Entrance",
					"shot_mode": "",
					"duration_sec": 5,
					"image_prompt": "Medium close-up of @Minh inside @OldCafe shaking rain off coat",
					"video_prompt": "Slow dolly-in as @Minh steps to counter and speaks: Cho một ly đen nóng.",
					"narration_text": "",
					"ref_asset_tags": ["minh", "@OldCafe"],
					"dialogues": [{"speaker": "Minh", "line": "Cho một ly đen nóng.", "emotion": "tired"}]
				}
			]
		}`)
		return domainmedia.TextResult{
			Text:       string(payload),
			ParsedJSON: payload,
			Provider:   "MockLLM",
			Model:      "mock-text-1",
		}, nil

	default:
		return domainmedia.TextResult{}, errors.New("unexpected schema: " + req.JSONSchemaName)
	}
}

type stubBinaryResolver struct {
	paths map[domainbinaries.BinaryID]string
}

func (s *stubBinaryResolver) Resolve(_ context.Context, id domainbinaries.BinaryID) (string, domainbinaries.Source, string, error) {
	if p, ok := s.paths[id]; ok {
		return p, domainbinaries.SourceCustom, p, nil
	}
	return "", domainbinaries.SourceNone, "", nil
}

type stubMediaRegistrar struct {
	mu    sync.Mutex
	calls []media.RegisterAssetParams
}

func (s *stubMediaRegistrar) RegisterAsset(_ context.Context, params media.RegisterAssetParams) (*contracts.MediaAssetItem, error) {
	s.mu.Lock()
	s.calls = append(s.calls, params)
	s.mu.Unlock()
	return &contracts.MediaAssetItem{
		ID:         "asset-concat-1",
		Kind:       params.Kind,
		SourceNode: params.SourceNode,
		FilePath:   params.FilePath,
	}, nil
}

func writeFakeFFmpegPair(t *testing.T, dir string, withAudio bool) (ffprobeExe, ffmpegExe string) {
	t.Helper()
	streamsJSON := `[
		{"codec_type":"video","codec_name":"h264","width":1280,"height":720,"r_frame_rate":"24/1","avg_frame_rate":"24/1","duration":"6.0"}`
	if withAudio {
		streamsJSON += `,
		{"codec_type":"audio","codec_name":"aac","duration":"6.0"}`
	}
	streamsJSON += `]`
	probePayload := `{"format":{"format_name":"mov,mp4,m4a,3gp,3g2,mj2","duration":"6.0"},"streams":` + streamsJSON + `}`

	probeJSONPath := filepath.Join(dir, "ffprobe_out.json")
	if err := os.WriteFile(probeJSONPath, []byte(probePayload), 0o600); err != nil {
		t.Fatal(err)
	}

	if runtime.GOOS == "windows" {
		ffprobeExe = filepath.Join(dir, "ffprobe.cmd")
		ffprobeScript := "@echo off\r\ntype \"" + probeJSONPath + "\"\r\n"
		if err := os.WriteFile(ffprobeExe, []byte(ffprobeScript), 0o700); err != nil {
			t.Fatal(err)
		}

		ffmpegExe = filepath.Join(dir, "ffmpeg.cmd")
		ffmpegScript := "@echo off\r\n" +
			":loop\r\n" +
			"if \"%~2\"==\"\" goto done\r\n" +
			"shift\r\n" +
			"goto loop\r\n" +
			":done\r\n" +
			"set \"LAST=%~1\"\r\n" +
			"if \"%LAST%\"==\"-\" (\r\n" +
			"  echo [silencedetect @ 000] silence_duration: 1.500 1>&2\r\n" +
			"  exit /b 0\r\n" +
			")\r\n" +
			"echo out_time_us=3000000\r\n" +
			"echo progress=end\r\n" +
			"echo fake-mp4> \"%LAST%\"\r\n" +
			"exit /b 0\r\n"
		if err := os.WriteFile(ffmpegExe, []byte(ffmpegScript), 0o700); err != nil {
			t.Fatal(err)
		}
		return ffprobeExe, ffmpegExe
	}

	ffprobeExe = filepath.Join(dir, "ffprobe.sh")
	if err := os.WriteFile(ffprobeExe, []byte("#!/bin/sh\ncat \""+probeJSONPath+"\"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	ffmpegExe = filepath.Join(dir, "ffmpeg.sh")
	ffmpegSh := "#!/bin/sh\nfor last; do :; done\nif [ \"$last\" = \"-\" ]; then\n  echo \"[silencedetect @ 000] silence_duration: 1.500\" >&2\n  exit 0\nfi\necho \"out_time_us=3000000\"\necho \"progress=end\"\nprintf 'fake-mp4' > \"$last\"\n"
	if err := os.WriteFile(ffmpegExe, []byte(ffmpegSh), 0o755); err != nil {
		t.Fatal(err)
	}
	return ffprobeExe, ffmpegExe
}

func TestNewNodesValidateSpecs(t *testing.T) {
	nodes := NewNodes(Options{})
	if len(nodes) != 17 {
		t.Fatalf("expected 17 studio nodes, got %d", len(nodes))
	}
	reg := engine.NewRegistry()
	for _, n := range nodes {
		if err := engine.ValidateSpec(n.Spec()); err != nil {
			t.Fatalf("ValidateSpec(%s): %v", n.Spec().Type, err)
		}
		if err := reg.Register(n); err != nil {
			t.Fatalf("Register(%s): %v", n.Spec().Type, err)
		}
	}
	if err := reg.Check(); err != nil {
		t.Fatalf("reg.Check(): %v", err)
	}
}

func TestScriptNormalizeAssetsShotsAndGraph(t *testing.T) {
	wsDir := t.TempDir()
	projRoot := filepath.Join(wsDir, "projects")
	epDir := filepath.Join(projRoot, "rainy-neon", "episodes", "ep01")
	if err := os.MkdirAll(epDir, 0o755); err != nil {
		t.Fatal(err)
	}

	textGen := &stubTextGenerator{}
	opts := Options{
		TextGen:      textGen,
		WorkspaceDir: wsDir,
		MediaDir:     filepath.Join(wsDir, "media"),
		WorkspaceTreeFunc: func() paths.WorkspaceTree {
			return paths.WorkspaceTree{
				Root:         wsDir,
				WorkspaceDir: wsDir,
				ProjectsDir:  projRoot,
				MediaDir:     filepath.Join(wsDir, "media"),
				VideosDir:    filepath.Join(wsDir, "media", "videos"),
			}
		},
	}

	reg := engine.NewRegistry()
	if err := reg.Register(NewNodes(opts)...); err != nil {
		t.Fatal(err)
	}

	// FileGuard denying writes outside epDir should block project_dir outside allowed root.
	outsideDir := t.TempDir()
	guardedCtx := engine.WithFileGuard(context.Background(), func(path string, write bool) error {
		clean := filepath.Clean(path)
		if !strings.HasPrefix(strings.ToLower(clean), strings.ToLower(filepath.Clean(projRoot))) {
			return apperr.New(apperr.CodeUnauthorized, "outside projects root")
		}
		return nil
	})

	_, err := reg.Run(guardedCtx, NodeTypeScriptNormalize, mustJSON(t, map[string]any{
		"raw_script":  "EXT. DINER - NIGHT",
		"project_dir": outsideDir,
	}))
	if err == nil || !apperr.IsCode(err, apperr.CodeUnauthorized) {
		t.Fatalf("expected FileGuard unauthorized error for outside project_dir, got %v", err)
	}

	// Full DAG: script_normalize -> extract_assets -> author_shot_prompts
	res, err := reg.RunGraph(guardedCtx, engine.Graph{
		Nodes: []engine.GraphNode{
			{
				ID:   "norm",
				Type: NodeTypeScriptNormalize,
				Params: mustJSON(t, map[string]any{
					"raw_script":   "Rainy midnight scene",
					"genre":        "drama",
					"aspect_ratio": "16:9",
					"project_dir":  filepath.Join("rainy-neon", "episodes", "ep01"),
				}),
			},
			{
				ID:   "assets",
				Type: NodeTypeExtractAssets,
				Params: mustJSON(t, map[string]any{
					"style_prompt": "Neo-noir",
					"project_dir":  filepath.Join("rainy-neon", "episodes", "ep01"),
				}),
			},
			{
				ID:   "shots",
				Type: NodeTypeAuthorShotPrompts,
				Params: mustJSON(t, map[string]any{
					"production_mode": "storyboard_i2v",
					"project_dir":     filepath.Join("rainy-neon", "episodes", "ep01"),
				}),
			},
		},
		Edges: []engine.Edge{
			{From: engine.Endpoint{Node: "norm", Port: "normalized_script_json"}, To: engine.Endpoint{Node: "assets", Port: "normalized_script_json"}},
			{From: engine.Endpoint{Node: "norm", Port: "normalized_script_json"}, To: engine.Endpoint{Node: "shots", Port: "normalized_script_json"}},
			{From: engine.Endpoint{Node: "assets", Port: "asset_bible_json"}, To: engine.Endpoint{Node: "shots", Port: "asset_bible_json"}},
		},
	})
	if err != nil {
		t.Fatalf("RunGraph: %v", err)
	}
	if !res.Done() {
		t.Fatalf("expected all graph nodes done, got %+v", res.Nodes)
	}

	var normOut contracts.ScriptNormalizeOutput
	if err := json.Unmarshal(res.Nodes["norm"].Output, &normOut); err != nil {
		t.Fatal(err)
	}
	if normOut.SceneCount != 1 || normOut.BeatCount != 1 {
		t.Fatalf("unexpected script counts: %+v", normOut)
	}
	if _, err := os.Stat(filepath.Join(epDir, "script", "normalized_script.json")); err != nil {
		t.Fatalf("expected normalized_script.json artifact: %v", err)
	}

	var assetsOut contracts.ExtractAssetsOutput
	if err := json.Unmarshal(res.Nodes["assets"].Output, &assetsOut); err != nil {
		t.Fatal(err)
	}
	if assetsOut.AssetCount != 2 {
		t.Fatalf("expected 2 deduplicated assets, got %d (%s)", assetsOut.AssetCount, assetsOut.AssetBibleJSON)
	}
	var bible domainstudio.AssetBiblePackage
	if err := json.Unmarshal([]byte(assetsOut.AssetBibleJSON), &bible); err != nil {
		t.Fatal(err)
	}
	if bible.Assets[0].CodeTag != "@minh" {
		t.Fatalf("expected normalized @tag '@minh', got %q", bible.Assets[0].CodeTag)
	}

	var shotsOut contracts.AuthorShotPromptsOutput
	if err := json.Unmarshal(res.Nodes["shots"].Output, &shotsOut); err != nil {
		t.Fatal(err)
	}
	if shotsOut.ShotCount != 1 {
		t.Fatalf("expected 1 shot, got %d", shotsOut.ShotCount)
	}
	var shotPkg domainstudio.ShotPromptPackage
	if err := json.Unmarshal([]byte(shotsOut.ShotsJSON), &shotPkg); err != nil {
		t.Fatal(err)
	}
	if shotPkg.Shots[0].Seq != 1 || shotPkg.Shots[0].ShotMode != domainstudio.ShotModeSingle {
		t.Fatalf("unexpected normalized shot: %+v", shotPkg.Shots[0])
	}
	if _, err := os.Stat(filepath.Join(epDir, "storyboard", "shots.json")); err != nil {
		t.Fatalf("expected shots.json artifact: %v", err)
	}
}

func TestProbeMediaAndVideoConcatBasic(t *testing.T) {
	wsDir := t.TempDir()
	mediaDir := filepath.Join(wsDir, "media")
	videosDir := filepath.Join(mediaDir, "videos")
	binDir := t.TempDir()
	if err := os.MkdirAll(videosDir, 0o755); err != nil {
		t.Fatal(err)
	}

	clip1 := filepath.Join(videosDir, "clip1.mp4")
	clip2 := filepath.Join(videosDir, "clip2.mp4")
	audioFile := filepath.Join(mediaDir, "voice.wav")
	for _, f := range []string{clip1, clip2, audioFile} {
		if err := os.WriteFile(f, []byte("dummy"), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	ffprobeExe, ffmpegExe := writeFakeFFmpegPair(t, binDir, true)
	registrar := &stubMediaRegistrar{}
	cfg := config.Default(config.ModeDesktop).Studio

	opts := Options{
		Binaries: &stubBinaryResolver{
			paths: map[domainbinaries.BinaryID]string{
				domainbinaries.IDFFprobe: ffprobeExe,
				domainbinaries.IDFFmpeg:  ffmpegExe,
			},
		},
		Registrar:    registrar,
		StudioConfig: cfg,
		MediaDir:     mediaDir,
		WorkspaceDir: wsDir,
		WorkspaceTreeFunc: func() paths.WorkspaceTree {
			return paths.WorkspaceTree{
				Root:         wsDir,
				WorkspaceDir: wsDir,
				ProjectsDir:  filepath.Join(wsDir, "projects"),
				MediaDir:     mediaDir,
				VideosDir:    videosDir,
			}
		},
	}

	reg := engine.NewRegistry()
	if err := reg.Register(NewNodes(opts)...); err != nil {
		t.Fatal(err)
	}

	// Test probe_media with video media ref + audio port ref
	rawProbe, err := reg.Run(context.Background(), NodeTypeProbeMedia, mustJSON(t, map[string]any{
		"media": map[string]any{"kind": "video", "localUrl": "/media/videos/clip1.mp4"},
	}))
	if err != nil {
		t.Fatalf("Run(probe_media): %v", err)
	}
	probeOut := rawProbe.(contracts.ProbeMediaOutput)
	if probeOut.DurationSec != 6.0 || probeOut.Width != 1280 || probeOut.Height != 720 || probeOut.FPS != 24 || !probeOut.HasAudio || probeOut.VideoCodec != "h264" {
		t.Fatalf("unexpected probe output: %+v", probeOut)
	}
	if probeOut.SilentRatio < 0.24 || probeOut.SilentRatio > 0.26 {
		t.Fatalf("expected silent_ratio ~0.25 (1.5/6.0), got %v", probeOut.SilentRatio)
	}

	rawAudioProbe, err := reg.Run(context.Background(), NodeTypeProbeMedia, mustJSON(t, map[string]any{
		"audio": map[string]any{"kind": "audio", "localUrl": "voice.wav"},
	}))
	if err != nil {
		t.Fatalf("Run(probe_media audio): %v", err)
	}
	if !rawAudioProbe.(contracts.ProbeMediaOutput).HasAudio {
		t.Fatal("expected audio probe HasAudio=true")
	}

	// Test video_concat_basic with progress sink + MediaRegistrar
	var progressUpdates []progress.Update
	var pMu sync.Mutex
	pCtx := progress.With(context.Background(), progress.Sink{
		Report: func(u progress.Update) {
			pMu.Lock()
			progressUpdates = append(progressUpdates, u)
			pMu.Unlock()
		},
	})

	manifest := `["/media/videos/clip1.mp4", {"path": "/media/videos/clip2.mp4", "duration_sec": 6.0}]`
	rawConcat, err := reg.Run(pCtx, NodeTypeVideoConcatBasic, mustJSON(t, map[string]any{
		"clips_manifest_json":  manifest,
		"narration_audio_path": "/media/voice.wav",
		"resolution":           "1280x720",
		"fps":                  24,
	}))
	if err != nil {
		t.Fatalf("Run(video_concat_basic): %v", err)
	}
	concatOut := rawConcat.(contracts.VideoConcatBasicOutput)
	if concatOut.ClipCount != 2 || concatOut.AssetID != "asset-concat-1" || concatOut.OutputPath == "" {
		t.Fatalf("unexpected concat output: %+v", concatOut)
	}
	if _, err := os.Stat(concatOut.OutputPath); err != nil {
		t.Fatalf("expected assembled output file at %q: %v", concatOut.OutputPath, err)
	}

	pMu.Lock()
	gotProgress := len(progressUpdates)
	pMu.Unlock()
	if gotProgress < 3 {
		t.Fatalf("expected multiple progress updates (initial, ffmpeg pipe, done), got %d", gotProgress)
	}
	if len(registrar.calls) != 1 || registrar.calls[0].SourceNode != NodeTypeVideoConcatBasic || registrar.calls[0].Kind != "video" {
		t.Fatalf("unexpected registrar calls: %+v", registrar.calls)
	}

	// Missing binary should return unavailable error
	noBinReg := engine.NewRegistry()
	_ = noBinReg.Register(NewNodes(Options{MediaDir: mediaDir, WorkspaceDir: wsDir})...)
	_, err = noBinReg.Run(context.Background(), NodeTypeProbeMedia, mustJSON(t, map[string]any{
		"media": map[string]any{"kind": "video", "localUrl": clip1},
	}))
	if err == nil || !apperr.IsCode(err, apperr.CodeUnavailable) {
		t.Fatalf("expected unavailable error when Binaries resolver nil, got %v", err)
	}
}

func TestDirectNodeConstructorsApplyStudioDefaults(t *testing.T) {
	mediaDir := t.TempDir()
	binDir := t.TempDir()
	clip := filepath.Join(mediaDir, "clip.mp4")
	if err := os.WriteFile(clip, []byte("mp4"), 0o600); err != nil {
		t.Fatal(err)
	}
	ffprobeExe, ffmpegExe := writeFakeFFmpegPair(t, binDir, true)
	directOpts := Options{
		Binaries: &stubBinaryResolver{
			paths: map[domainbinaries.BinaryID]string{
				domainbinaries.IDFFprobe: ffprobeExe,
				domainbinaries.IDFFmpeg:  ffmpegExe,
			},
		},
		MediaDir: mediaDir,
	}

	reg := engine.NewRegistry()
	if err := reg.Register(NewProbeMediaNode(directOpts), NewVideoConcatBasicNode(directOpts)); err != nil {
		t.Fatal(err)
	}

	probeRaw, err := reg.Run(context.Background(), NodeTypeProbeMedia, mustJSON(t, map[string]any{
		"media": map[string]any{"kind": "video", "localUrl": clip},
	}))
	if err != nil {
		t.Fatalf("direct NewProbeMediaNode with empty StudioConfig failed: %v", err)
	}
	if probeRaw.(contracts.ProbeMediaOutput).DurationSec != 6.0 {
		t.Fatalf("unexpected probe duration: %+v", probeRaw)
	}

	concatRaw, err := reg.Run(context.Background(), NodeTypeVideoConcatBasic, mustJSON(t, map[string]any{
		"clips_manifest_json": []string{clip},
	}))
	if err != nil {
		t.Fatalf("direct NewVideoConcatBasicNode with empty StudioConfig failed: %v", err)
	}
	if concatRaw.(contracts.VideoConcatBasicOutput).ClipCount != 1 {
		t.Fatalf("unexpected concat output: %+v", concatRaw)
	}
}

func TestAuthorShotPromptsDefaultDurationOverrideAndEmptyResolveTree(t *testing.T) {
	// Empty Options must never resolve a relative "projects" directory in process CWD.
	tree := resolveTree(Options{})
	if tree.ProjectsDir != "" || resolveProjectsDir(Options{}) != "" {
		t.Fatalf("expected empty ProjectsDir for empty Options, got tree=%+v projects=%q", tree, resolveProjectsDir(Options{}))
	}

	// Verify Spec.Provider is unified across all 16 studio nodes.
	for _, n := range NewNodes(Options{}) {
		if n.Spec().Provider != "studio" {
			t.Fatalf("expected Provider=\"studio\" on %s, got %q", n.Spec().Type, n.Spec().Provider)
		}
	}

	cfg := config.Default(config.ModeDesktop).Studio
	cfg.DefaultShotDurationSec = 6
	cfg.MaxShotDurationSec = 12
	stub := &zeroDurShotStubTextGen{}
	node := NewAuthorShotPromptsNode(Options{
		TextGen:      stub,
		StudioConfig: cfg,
	})

	// 1. Uses StudioConfig.DefaultShotDurationSec (6s) when default_duration_sec omitted
	raw1, err := node.Run(context.Background(), json.RawMessage(`{"normalized_script_json":{"title":"Ep","genre":"drama","aspect_ratio":"16:9","logline":"L","scenes":[]}}`))
	if err != nil {
		t.Fatalf("author_shot_prompts default duration: %v", err)
	}
	var pkg1 domainstudio.ShotPromptPackage
	if err := json.Unmarshal([]byte(raw1.(contracts.AuthorShotPromptsOutput).ShotsJSON), &pkg1); err != nil {
		t.Fatal(err)
	}
	if len(pkg1.Shots) != 2 || pkg1.Shots[0].DurationSec != 6 || pkg1.Shots[1].DurationSec != 12 {
		t.Fatalf("expected shot0=6s (config default) and shot1=12s (clamped to MaxShotDurationSec), got %+v", pkg1.Shots)
	}

	// 2. Explicit default_duration_sec param overrides StudioConfig default
	raw2, err := node.Run(context.Background(), json.RawMessage(`{"normalized_script_json":{"title":"Ep","genre":"drama","aspect_ratio":"16:9","logline":"L","scenes":[]},"default_duration_sec":9}`))
	if err != nil {
		t.Fatalf("author_shot_prompts override duration: %v", err)
	}
	var pkg2 domainstudio.ShotPromptPackage
	if err := json.Unmarshal([]byte(raw2.(contracts.AuthorShotPromptsOutput).ShotsJSON), &pkg2); err != nil {
		t.Fatal(err)
	}
	if pkg2.Shots[0].DurationSec != 9 {
		t.Fatalf("expected shot0=9s from default_duration_sec param, got %+v", pkg2.Shots[0])
	}

	// 3. Out-of-bounds default_duration_sec rejected
	if _, err := node.Run(context.Background(), json.RawMessage(`{"normalized_script_json":"{}","default_duration_sec":99}`)); err == nil {
		t.Fatal("expected out-of-bounds default_duration_sec to fail validation")
	}
}

type zeroDurShotStubTextGen struct{}

func (z *zeroDurShotStubTextGen) GenerateText(_ context.Context, _ domainmedia.TextRequest) (domainmedia.TextResult, error) {
	payload := json.RawMessage(`{
		"episode_title":"Ep",
		"production_mode":"storyboard_i2v",
		"shots":[
			{"seq":1,"scene_code":"S01","title":"A","shot_mode":"single","duration_sec":0,"image_prompt":"img","video_prompt":"vid"},
			{"seq":2,"scene_code":"S01","title":"B","shot_mode":"single","duration_sec":40,"image_prompt":"img2","video_prompt":"vid2"}
		]
	}`)
	return domainmedia.TextResult{Text: string(payload), ParsedJSON: payload, Provider: "stub", Model: "m1"}, nil
}

func mustJSON(t *testing.T, v any) json.RawMessage {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

type scriptedChunkTextGen struct {
	mu       sync.Mutex
	requests []domainmedia.TextRequest
	handler  func(callIdx int, req domainmedia.TextRequest) (json.RawMessage, error)
}

func (s *scriptedChunkTextGen) GenerateText(_ context.Context, req domainmedia.TextRequest) (domainmedia.TextResult, error) {
	s.mu.Lock()
	callIdx := len(s.requests)
	s.requests = append(s.requests, req)
	s.mu.Unlock()
	payload, err := s.handler(callIdx, req)
	if err != nil {
		return domainmedia.TextResult{}, err
	}
	return domainmedia.TextResult{
		Text:       string(payload),
		ParsedJSON: payload,
		Provider:   "MockChunkLLM",
		Model:      "mock-chunk-1",
	}, nil
}

func captureProgress(ctx context.Context) (context.Context, *[]progress.Update) {
	var updates []progress.Update
	var mu sync.Mutex
	pCtx := progress.With(ctx, progress.Sink{
		Report: func(u progress.Update) {
			mu.Lock()
			updates = append(updates, u)
			mu.Unlock()
		},
	})
	return pCtx, &updates
}

func assertChunkProgressRange(t *testing.T, updates []progress.Update) {
	t.Helper()
	if len(updates) < 4 {
		t.Fatalf("expected >=4 progress updates (chunks + 90%% + 100%%), got %+v", updates)
	}
	var sawMid, saw90, saw100 bool
	prev := -1.0
	for _, u := range updates {
		if u.Percent < prev {
			t.Fatalf("expected monotonic progress, got %.1f after %.1f in %+v", u.Percent, prev, updates)
		}
		prev = u.Percent
		if u.Percent >= 15 && u.Percent < 90 {
			sawMid = true
		}
		if u.Percent == 90 {
			saw90 = true
		}
		if u.Percent == 100 {
			saw100 = true
		}
	}
	if !sawMid || !saw90 || !saw100 {
		t.Fatalf("expected progress covering [15..90) + 90 + 100, got %+v", updates)
	}
}

func TestSplitRawScriptChunks(t *testing.T) {
	short := "INT. CAFE - NIGHT\nMinh enters."
	if got := splitRawScriptChunks(short, 0); len(got) != 1 || got[0] != short {
		t.Fatalf("expected maxChars<=0 fast path to return raw unchanged, got %q", got)
	}
	if got := splitRawScriptChunks(short, -10); len(got) != 1 || got[0] != short {
		t.Fatalf("expected negative maxChars fast path, got %q", got)
	}
	if got := splitRawScriptChunks(short, utf8.RuneCountInString(short)); len(got) != 1 || got[0] != short {
		t.Fatalf("expected exact-length fast path, got %q", got)
	}

	t.Run("prefers scene and act headers", func(t *testing.T) {
		raw := "INT. CAFE - DAY\nMinh sits down.\n\nEXT. STREET - NIGHT\nRain pours.\n\nCẢNH 3: BẾN SÔNG\nSương mù.\n\n## ACT II\nFinale."
		chunks := splitRawScriptChunks(raw, 48)
		if len(chunks) < 3 {
			t.Fatalf("expected multiple chunks, got %d: %q", len(chunks), chunks)
		}
		if strings.Join(chunks, "") != raw {
			t.Fatal("rejoined chunks do not match raw")
		}
		if !strings.HasPrefix(chunks[1], "EXT. STREET - NIGHT") {
			t.Fatalf("expected chunk[1] to split cleanly at EXT. header, got %q", chunks[1])
		}
		if !strings.HasPrefix(chunks[2], "CẢNH 3:") {
			t.Fatalf("expected chunk[2] to split cleanly at CẢNH header, got %q", chunks[2])
		}
		for i, ch := range chunks {
			if utf8.RuneCountInString(ch) > 48 {
				t.Fatalf("chunk[%d] exceeded maxChars=48: %d runes", i, utf8.RuneCountInString(ch))
			}
		}
	})

	t.Run("prefers blank line then newline then sentence then whitespace then rune", func(t *testing.T) {
		blankRaw := "First line.\nSecond line.\n\nThird line.\nFourth line."
		blankChunks := splitRawScriptChunks(blankRaw, 35)
		if len(blankChunks) != 2 || !strings.HasPrefix(blankChunks[1], "Third line.") {
			t.Fatalf("expected split at blank line, got %q", blankChunks)
		}

		nlRaw := "Line alpha 123\nLine beta 456\nLine gamma 789"
		nlChunks := splitRawScriptChunks(nlRaw, 22)
		if len(nlChunks) < 2 || !strings.HasPrefix(nlChunks[1], "Line beta") {
			t.Fatalf("expected split at single newline, got %q", nlChunks)
		}

		sentRaw := "Sentence one ends here. Sentence two ends here. Sentence three follows."
		sentChunks := splitRawScriptChunks(sentRaw, 52)
		if len(sentChunks) != 2 || !strings.HasPrefix(sentChunks[1], "Sentence three") {
			t.Fatalf("expected split at sentence ending, got %q", sentChunks)
		}

		wsRaw := "alpha beta gamma delta epsilon"
		wsChunks := splitRawScriptChunks(wsRaw, 14)
		if len(wsChunks) != 3 || strings.Join(wsChunks, "") != wsRaw {
			t.Fatalf("expected clean whitespace splits, got %q", wsChunks)
		}

		utf8Raw := "Quáncàphêđêmmưađầyánhđènネオン街"
		utf8Chunks := splitRawScriptChunks(utf8Raw, 7)
		if len(utf8Chunks) < 4 || strings.Join(utf8Chunks, "") != utf8Raw {
			t.Fatalf("expected lossless UTF-8 rune splits, got %q", utf8Chunks)
		}
		for i, ch := range utf8Chunks {
			if !utf8.ValidString(ch) || utf8.RuneCountInString(ch) > 7 {
				t.Fatalf("invalid UTF-8 or oversized chunk[%d]: valid=%v runes=%d", i, utf8.ValidString(ch), utf8.RuneCountInString(ch))
			}
		}
	})
}

func TestChunkNormalizedScenesHelpers(t *testing.T) {
	scenes := []domainstudio.Scene{
		{Code: "S01", Title: "One", Location: "Loc1", TimeOfDay: "DAY", Summary: "Sum1", Beats: []domainstudio.Beat{{Code: "B01"}, {Code: "B02"}}},
		{Code: "S02", Title: "Two", Location: "Loc2", TimeOfDay: "NIGHT", Summary: "Sum2", Beats: []domainstudio.Beat{{Code: "B03"}, {Code: "B04"}, {Code: "B05"}, {Code: "B06"}, {Code: "B07"}}},
		{Code: "S03", Title: "Three", Location: "Loc3", TimeOfDay: "DAWN", Summary: "Sum3", Beats: []domainstudio.Beat{{Code: "B08"}}},
	}

	if got := chunkNormalizedScenesByScenes(nil, 2); len(got) != 1 || len(got[0]) != 0 {
		t.Fatalf("expected single empty chunk for nil scenes, got %+v", got)
	}
	if got := chunkNormalizedScenesByScenes(scenes, 0); len(got) != 1 || len(got[0]) != 3 {
		t.Fatalf("expected single chunk for maxScenes<=0, got %+v", got)
	}
	if got := chunkNormalizedScenesByScenes(scenes, 2); len(got) != 2 || len(got[0]) != 2 || len(got[1]) != 1 {
		t.Fatalf("expected [2,1] scene chunks, got %+v", got)
	}

	if got := chunkNormalizedScenesByBeats(nil, 4); len(got) != 1 || len(got[0]) != 0 {
		t.Fatalf("expected single empty chunk for empty scenes in beat chunker, got %+v", got)
	}
	if got := chunkNormalizedScenesByBeats(scenes, 0); len(got) != 1 || len(got[0]) != 3 {
		t.Fatalf("expected single chunk for maxBeats<=0, got %+v", got)
	}

	beatChunks := chunkNormalizedScenesByBeats(scenes, 2)
	// S01(2) -> chunk 0; S02(5) splits into [2, 2, 1]; S03(1) joins last [1] -> 4 chunks total.
	if len(beatChunks) != 4 {
		t.Fatalf("expected 4 beat chunks, got %d (%+v)", len(beatChunks), beatChunks)
	}
	var flattened []string
	for ci, ch := range beatChunks {
		totalBeats := 0
		for _, sc := range ch {
			totalBeats += len(sc.Beats)
			if sc.Code == "S02" {
				if sc.Title != "Two" || sc.Location != "Loc2" || sc.TimeOfDay != "NIGHT" || sc.Summary != "Sum2" {
					t.Fatalf("chunk[%d] lost S02 header fields: %+v", ci, sc)
				}
			}
			for _, bt := range sc.Beats {
				flattened = append(flattened, bt.Code)
			}
		}
		if totalBeats > 2 {
			t.Fatalf("chunk[%d] exceeded maxBeats=2 with %d beats", ci, totalBeats)
		}
	}
	wantOrder := "B01,B02,B03,B04,B05,B06,B07,B08"
	if strings.Join(flattened, ",") != wantOrder {
		t.Fatalf("expected beat order %s, got %s", wantOrder, strings.Join(flattened, ","))
	}
}

func TestScriptNormalizeAutoChunkingAndPrompt(t *testing.T) {
	cfg := config.Default(config.ModeDesktop).Studio
	cfg.LongScriptChunkChars = 90
	cfg.DefaultShotDurationSec = 4
	cfg.MaxShotDurationSec = 10

	t.Run("short script stays single LLM call", func(t *testing.T) {
		stub := &stubTextGenerator{}
		node := NewScriptNormalizeNode(Options{TextGen: stub, StudioConfig: cfg})
		rawOut, err := node.Run(context.Background(), mustJSON(t, map[string]any{
			"raw_script": "INT. CAFE - NIGHT\nMinh sighs.",
			"genre":      "drama",
		}))
		if err != nil {
			t.Fatalf("short script_normalize: %v", err)
		}
		if len(stub.requests) != 1 {
			t.Fatalf("expected 1 LLM call for short script, got %d", len(stub.requests))
		}
		sys := stub.requests[0].SystemPrompt
		for _, want := range []string{"NEVER set both narrations and dialogues on the same beat", "[SFX]", "[BGM]", "[CUT TO]", "verbatim", "speech-duration"} {
			if !strings.Contains(sys, want) {
				t.Fatalf("expected sysPrompt to mention %q, got %q", want, sys)
			}
		}
		out := rawOut.(contracts.ScriptNormalizeOutput)
		if out.SceneCount != 1 || out.BeatCount != 1 {
			t.Fatalf("unexpected short output: %+v", out)
		}
	})

	t.Run("long script chunks sequentially with continuity carryover and continuous renumbering", func(t *testing.T) {
		stub := &scriptedChunkTextGen{
			handler: func(callIdx int, _ domainmedia.TextRequest) (json.RawMessage, error) {
				if callIdx == 0 {
					return json.RawMessage(`{
						"title": "Long Night",
						"genre": "drama",
						"aspect_ratio": "16:9",
						"logline": "A long episode.",
						"language": "vi",
						"characters": ["Minh", "Lan"],
						"scenes": [{
							"code": "S01",
							"title": "Diner",
							"beats": [
								{"code": "B01", "description": "Minh enters cafe", "duration_sec": 0, "asset_tags": ["@Minh", "@OldCafe"], "dialogues": [{"speaker": "Minh", "line": "Chào Lan."}]},
								{"code": "B02", "description": "Lan pours black coffee", "duration_sec": 25, "asset_tags": ["lan", "@OldCafe"], "narrations": [{"text": "Đêm mưa rơi."}]}
							]
						}]
					}`), nil
				}
				// Chunk 2 deliberately resets codes to S01/B01 and duplicates character casing.
				return json.RawMessage(`{
					"title": "",
					"genre": "drama",
					"aspect_ratio": "16:9",
					"logline": "",
					"characters": ["minh", "Huy"],
					"scenes": [{
						"code": "S01",
						"title": "Alley",
						"beats": [
							{"code": "B01", "description": "Huy waits under neon", "duration_sec": 5, "asset_tags": ["@Huy", "@minh"]}
						]
					}]
				}`), nil
			},
		}
		node := NewScriptNormalizeNode(Options{TextGen: stub, StudioConfig: cfg})
		pCtx, updates := captureProgress(context.Background())

		longScript := "INT. CAFE - NIGHT\nMinh enters the quiet diner and speaks with Lan about the parcel.\n\nEXT. ALLEY - NIGHT\nHuy watches from the wet neon alleyway."
		rawOut, err := node.Run(pCtx, mustJSON(t, map[string]any{
			"raw_script": longScript,
			"genre":      "drama",
		}))
		if err != nil {
			t.Fatalf("long script_normalize: %v", err)
		}
		if len(stub.requests) != 2 {
			t.Fatalf("expected 2 LLM calls, got %d", len(stub.requests))
		}
		assertChunkProgressRange(t, *updates)

		secondPrompt := stub.requests[1].UserPrompt
		for _, want := range []string{"Continuity Carryover", "Minh, Lan", "@Minh", "@OldCafe", "@lan", "S02", "B03", "S01/B01", "S01/B02", "Lan pours black coffee"} {
			if !strings.Contains(secondPrompt, want) {
				t.Fatalf("expected chunk 2 UserPrompt to include %q, got:\n%s", want, secondPrompt)
			}
		}

		out := rawOut.(contracts.ScriptNormalizeOutput)
		if out.SceneCount != 2 || out.BeatCount != 3 {
			t.Fatalf("expected 2 scenes / 3 beats, got %+v", out)
		}
		var merged domainstudio.NormalizedScript
		if err := json.Unmarshal([]byte(out.NormalizedScriptJSON), &merged); err != nil {
			t.Fatal(err)
		}
		if strings.Join(merged.Characters, ",") != "Minh,Lan,Huy" {
			t.Fatalf("expected case-insensitive deduped characters [Minh Lan Huy], got %v", merged.Characters)
		}
		if merged.Scenes[0].Code != "S01" || merged.Scenes[1].Code != "S02" {
			t.Fatalf("expected continuous scene codes S01,S02, got %s,%s", merged.Scenes[0].Code, merged.Scenes[1].Code)
		}
		gotBeatCodes := []string{merged.Scenes[0].Beats[0].Code, merged.Scenes[0].Beats[1].Code, merged.Scenes[1].Beats[0].Code}
		if strings.Join(gotBeatCodes, ",") != "B01,B02,B03" {
			t.Fatalf("expected continuous beat codes B01,B02,B03, got %v", gotBeatCodes)
		}
		if merged.Scenes[0].Beats[0].DurationSec != 4 || merged.Scenes[0].Beats[1].DurationSec != 10 {
			t.Fatalf("expected duration clamping (0->4, 25->10), got %d, %d",
				merged.Scenes[0].Beats[0].DurationSec, merged.Scenes[0].Beats[1].DurationSec)
		}
	})
}

func TestExtractAssetsAutoChunking(t *testing.T) {
	cfg := config.Default(config.ModeDesktop).Studio
	cfg.ExtractAssetsChunkScenes = 2

	makeScript := func(n int) domainstudio.NormalizedScript {
		s := domainstudio.NormalizedScript{Title: "Ep", Genre: domainstudio.GenreDrama, AspectRatio: "16:9"}
		for i := 1; i <= n; i++ {
			s.Scenes = append(s.Scenes, domainstudio.Scene{
				Code:  fmt.Sprintf("S%02d", i),
				Title: fmt.Sprintf("Scene %d", i),
				Beats: []domainstudio.Beat{{Code: fmt.Sprintf("B%02d", i), Description: "Action", DurationSec: 5}},
			})
		}
		return s
	}

	t.Run("short script stays single LLM call", func(t *testing.T) {
		stub := &stubTextGenerator{}
		node := NewExtractAssetsNode(Options{TextGen: stub, StudioConfig: cfg})
		if _, err := node.Run(context.Background(), mustJSON(t, map[string]any{
			"normalized_script_json": makeScript(2),
		})); err != nil {
			t.Fatalf("short extract_assets: %v", err)
		}
		if len(stub.requests) != 1 {
			t.Fatalf("expected 1 LLM call for 2 scenes, got %d", len(stub.requests))
		}
	})

	t.Run("multi-chunk reuses tags deduplicates case-insensitively and preserves first style_prompt", func(t *testing.T) {
		stub := &scriptedChunkTextGen{
			handler: func(callIdx int, _ domainmedia.TextRequest) (json.RawMessage, error) {
				switch callIdx {
				case 0:
					return json.RawMessage(`{
						"style_prompt": "",
						"assets": [
							{"kind":"character","name":"Minh","code_tag":"@Minh","description":"Lead","prompt":"turnaround minh"},
							{"kind":"scene","name":"Old Cafe","code_tag":"@OldCafe","description":"Diner","prompt":"cafe sheet"}
						]
					}`), nil
				case 1:
					return json.RawMessage(`{
						"style_prompt": "Painted Neo-Noir",
						"assets": [
							{"kind":"character","name":"Minh","code_tag":"minh","description":"Duplicate","prompt":"ignored"},
							{"kind":"prop","name":"Silver Key","code_tag":"@SilverKey","description":"Key","prompt":"key sheet"}
						]
					}`), nil
				default:
					return json.RawMessage(`{
						"style_prompt": "Should Not Overwrite",
						"assets": [
							{"kind":"character","name":"Lan","code_tag":"@Lan","description":"Partner","prompt":"lan turnaround"}
						]
					}`), nil
				}
			},
		}
		node := NewExtractAssetsNode(Options{TextGen: stub, StudioConfig: cfg})
		pCtx, updates := captureProgress(context.Background())

		rawOut, err := node.Run(pCtx, mustJSON(t, map[string]any{
			"normalized_script_json": makeScript(5),
			"style_prompt":           "Fallback Input Style",
		}))
		if err != nil {
			t.Fatalf("chunked extract_assets: %v", err)
		}
		if len(stub.requests) != 3 {
			t.Fatalf("expected 3 LLM calls for 5 scenes (chunk size 2), got %d", len(stub.requests))
		}
		assertChunkProgressRange(t, *updates)

		for _, want := range []string{"Already Extracted Assets", "character | Minh | @Minh", "scene | Old Cafe | @OldCafe"} {
			if !strings.Contains(stub.requests[1].UserPrompt, want) {
				t.Fatalf("expected chunk 2 UserPrompt to include %q, got:\n%s", want, stub.requests[1].UserPrompt)
			}
		}

		out := rawOut.(contracts.ExtractAssetsOutput)
		if out.AssetCount != 4 {
			t.Fatalf("expected 4 deduplicated assets, got %d (%s)", out.AssetCount, out.AssetBibleJSON)
		}
		var pkg domainstudio.AssetBiblePackage
		if err := json.Unmarshal([]byte(out.AssetBibleJSON), &pkg); err != nil {
			t.Fatal(err)
		}
		if pkg.StylePrompt != "Painted Neo-Noir" {
			t.Fatalf("expected first valid StylePrompt 'Painted Neo-Noir', got %q", pkg.StylePrompt)
		}
	})
}

func TestAuthorShotPromptsAutoChunkingAndPrompt(t *testing.T) {
	cfg := config.Default(config.ModeDesktop).Studio
	cfg.AuthorShotsChunkBeats = 2
	cfg.DefaultShotDurationSec = 5
	cfg.MaxShotDurationSec = 12

	t.Run("short script stays single LLM call and enforces upgraded sysPrompt", func(t *testing.T) {
		stub := &stubTextGenerator{}
		node := NewAuthorShotPromptsNode(Options{TextGen: stub, StudioConfig: cfg})
		script := domainstudio.NormalizedScript{
			Title:       "Short",
			Genre:       domainstudio.GenreDrama,
			AspectRatio: "16:9",
			Scenes: []domainstudio.Scene{
				{Code: "S01", Title: "Intro", Beats: []domainstudio.Beat{{Code: "B01", Description: "d1"}, {Code: "B02", Description: "d2"}}},
			},
		}
		if _, err := node.Run(context.Background(), mustJSON(t, map[string]any{
			"normalized_script_json": script,
		})); err != nil {
			t.Fatalf("short author_shot_prompts: %v", err)
		}
		if len(stub.requests) != 1 {
			t.Fatalf("expected 1 LLM call for 2 beats, got %d", len(stub.requests))
		}
		sys := stub.requests[0].SystemPrompt
		for _, want := range []string{"Still vs Motion", "replace, change, remove, delete, modify, extend, continue", "BGM", "watermark", "NEVER put both narration_text and dialogues on the same shot"} {
			if !strings.Contains(sys, want) {
				t.Fatalf("expected sysPrompt to contain %q, got %q", want, sys)
			}
		}
	})

	t.Run("multi-chunk with single scene > maxBeats passes tail carryover and renumbers seq continuously", func(t *testing.T) {
		stub := &scriptedChunkTextGen{
			handler: func(callIdx int, _ domainmedia.TextRequest) (json.RawMessage, error) {
				switch callIdx {
				case 0:
					return json.RawMessage(`{
						"episode_title": "Neon Case",
						"production_mode": "storyboard_i2v",
						"shots": [
							{"seq": 1, "scene_code": "S01", "title": "Door Opens", "shot_mode": "single", "duration_sec": 0, "image_prompt": "still 1", "video_prompt": "Slow dolly in as @Minh enters"},
							{"seq": 2, "scene_code": "S01", "title": "Counter Seat", "shot_mode": "single", "duration_sec": 6, "image_prompt": "still 2", "video_prompt": "@Minh sits at wet neon counter"}
						]
					}`), nil
				case 1:
					return json.RawMessage(`{
						"production_mode": "storyboard_i2v",
						"shots": [
							{"seq": 1, "scene_code": "S01", "title": "Key Reveal", "shot_mode": "single", "duration_sec": 30, "image_prompt": "still 3", "video_prompt": "Macro pan across @SilverKey"}
						]
					}`), nil
				default:
					return json.RawMessage(`{
						"production_mode": "storyboard_i2v",
						"shots": [
							{"seq": 1, "scene_code": "S02", "title": "Alley Exit", "shot_mode": "single", "duration_sec": 5, "image_prompt": "still 4", "video_prompt": "Tracking shot into rain"}
						]
					}`), nil
				}
			},
		}
		node := NewAuthorShotPromptsNode(Options{TextGen: stub, StudioConfig: cfg})
		pCtx, updates := captureProgress(context.Background())

		longScript := domainstudio.NormalizedScript{
			Title:       "Neon Case",
			Genre:       domainstudio.GenreDrama,
			AspectRatio: "16:9",
			Scenes: []domainstudio.Scene{
				{
					Code:  "S01",
					Title: "Cafe",
					Beats: []domainstudio.Beat{
						{Code: "B01", Description: "beat 1"},
						{Code: "B02", Description: "beat 2"},
						{Code: "B03", Description: "beat 3"},
					},
				},
				{
					Code:  "S02",
					Title: "Alley",
					Beats: []domainstudio.Beat{
						{Code: "B04", Description: "beat 4"},
					},
				},
			},
		}
		bible := domainstudio.AssetBiblePackage{
			StylePrompt: "Neo-noir",
			Assets: []domainstudio.AssetEntry{
				{Kind: domainstudio.AssetCharacter, Name: "Minh", CodeTag: "@Minh"},
			},
		}

		rawOut, err := node.Run(pCtx, mustJSON(t, map[string]any{
			"normalized_script_json": longScript,
			"asset_bible_json":       bible,
		}))
		if err != nil {
			t.Fatalf("chunked author_shot_prompts: %v", err)
		}
		// S01(3 beats) -> [2, 1]; S02(1 beat) joins [1] -> 2 chunks? Wait: S01 splits [2] + [1], S02(1) joins [1] => 2 chunks!
		// Let's check: S01 has 3 beats, maxBeats=2 -> chunk 0 has S01[0:2] (2 beats), chunk 1 has S01[2:3]+S02[0:1] (2 beats) -> 2 calls!
		if len(stub.requests) != 2 {
			t.Fatalf("expected 2 LLM calls for 4 beats (maxBeats=2), got %d", len(stub.requests))
		}
		assertChunkProgressRange(t, *updates)

		secondPrompt := stub.requests[1].UserPrompt
		for _, want := range []string{"Starting Seq Offset: 3", "Previous Chunk Tail", "scene_code: S01", "Counter Seat", "@Minh sits at wet neon counter", `"code_tag":"@Minh"`} {
			if !strings.Contains(secondPrompt, want) {
				t.Fatalf("expected chunk 2 UserPrompt to contain %q, got:\n%s", want, secondPrompt)
			}
		}

		out := rawOut.(contracts.AuthorShotPromptsOutput)
		if out.ShotCount != 3 {
			t.Fatalf("expected 3 total shots, got %d", out.ShotCount)
		}
		var pkg domainstudio.ShotPromptPackage
		if err := json.Unmarshal([]byte(out.ShotsJSON), &pkg); err != nil {
			t.Fatal(err)
		}
		for i, sh := range pkg.Shots {
			if sh.Seq != i+1 {
				t.Fatalf("expected continuous seq=%d, got %d", i+1, sh.Seq)
			}
		}
		if pkg.Shots[0].DurationSec != 5 || pkg.Shots[2].DurationSec != 12 {
			t.Fatalf("expected duration clamping (0->5, 30->12), got %d, %d",
				pkg.Shots[0].DurationSec, pkg.Shots[2].DurationSec)
		}
	})
}
