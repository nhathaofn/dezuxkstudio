package editor

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"app/internal/apperr"
	"app/internal/config"
	"app/internal/contracts"
	domainbinaries "app/internal/domain/binaries"
	domainmedia "app/internal/domain/mediagen"
	"app/internal/engine"
)

type stubAnalyzeMediaGen struct {
	textRes    domainmedia.TextResult
	sttRes     domainmedia.STTResult
	lastReq    domainmedia.TextRequest
	lastSTTReq domainmedia.STTRequest
}

func (s *stubAnalyzeMediaGen) GenerateText(_ context.Context, req domainmedia.TextRequest) (domainmedia.TextResult, error) {
	s.lastReq = req
	return s.textRes, nil
}

func (s *stubAnalyzeMediaGen) TranscribeAudio(_ context.Context, req domainmedia.STTRequest) (domainmedia.STTResult, error) {
	s.lastSTTReq = req
	return s.sttRes, nil
}

func TestAnalyzeNode_SpecAndWhisperParser(t *testing.T) {
	node := NewAnalyzeNode(Options{})
	if err := engine.ValidateSpec(node.Spec()); err != nil {
		t.Fatalf("ValidateSpec tool.editor_analyze failed: %v", err)
	}

	rawWhisper := []byte(`{
		"result": {"language": "en"},
		"transcription": [
			{
				"offsets": {"from": 100, "to": 1400},
				"text": " Hello world.",
				"tokens": [
					{"text": " Hel", "offsets": {"from": 100, "to": 300}},
					{"text": "lo", "offsets": {"from": 300, "to": 550}},
					{"text": " world", "offsets": {"from": 600, "to": 1200}},
					{"text": ".", "offsets": {"from": 1200, "to": 1300}}
				]
			},
			{
				"offsets": {"from": 1500, "to": 2500},
				"text": " Next cut!",
				"tokens": [
					{"text": " Next", "offsets": {"from": 1500, "to": 1900}},
					{"text": " cut!", "offsets": {"from": 1950, "to": 2400}}
				]
			}
		]
	}`)

	parsed, err := ParseWhisperCppJSON(rawWhisper)
	if err != nil {
		t.Fatalf("ParseWhisperCppJSON: %v", err)
	}
	if parsed.Language != "en" || len(parsed.Blocks) != 2 {
		t.Fatalf("expected 2 caption blocks (sentence split), got blocks=%+v", parsed.Blocks)
	}
	if parsed.Blocks[0].Text != "Hello world." || len(parsed.Blocks[0].Words) != 2 {
		t.Fatalf("unexpected first block BPE merge: %+v", parsed.Blocks[0])
	}
	if parsed.Blocks[1].Text != "Next cut!" {
		t.Fatalf("unexpected second block: %+v", parsed.Blocks[1])
	}
}

func TestAnalyzeNode_AutoSTTAndVisionSceneTags(t *testing.T) {
	tmp := t.TempDir()
	imgPath := filepath.Join(tmp, "frame.png")
	if err := os.WriteFile(imgPath, []byte("png-stub"), 0o600); err != nil {
		t.Fatal(err)
	}
	audPath := filepath.Join(tmp, "voice.wav")
	if err := os.WriteFile(audPath, []byte("wav-stub"), 0o600); err != nil {
		t.Fatal(err)
	}

	mg := &stubAnalyzeMediaGen{
		textRes: domainmedia.TextResult{
			ParsedJSON: json.RawMessage(`{"scene_tags":["cyberpunk","rain","neon"],"notes":"Night street close-up."}`),
		},
		sttRes: domainmedia.STTResult{
			Language: "vi",
			Text:     "Xin chao moi nguoi",
			Provider: "openai",
			Segments: []domainmedia.STTSegment{
				{
					StartSec: 0, EndSec: 1.8, Text: "Xin chao moi nguoi",
					Words: []domainmedia.STTWord{
						{Word: "Xin", StartSec: 0.0, EndSec: 0.4},
						{Word: "chao", StartSec: 0.4, EndSec: 0.9},
						{Word: "moi", StartSec: 0.9, EndSec: 1.3},
						{Word: "nguoi", StartSec: 1.3, EndSec: 1.8},
					},
				},
			},
		},
	}

	node := NewAnalyzeNode(Options{MediaGen: mg})

	inSTT, _ := json.Marshal(contracts.EditorAnalyzeInput{Mode: "transcript", MediaPath: audPath, Engine: "auto"})
	outAny, err := node.Run(context.Background(), inSTT)
	if err != nil {
		t.Fatalf("transcript run: %v", err)
	}
	outSTT := outAny.(contracts.EditorAnalyzeOutput)
	if outSTT.Transcript == nil || len(outSTT.Transcript.Blocks) != 1 || len(outSTT.Transcript.Blocks[0].Words) != 4 {
		t.Fatalf("unexpected STT output: %+v", outSTT.Transcript)
	}

	inTags, _ := json.Marshal(contracts.EditorAnalyzeInput{Mode: "scene_tags", MediaPath: imgPath})
	outAny, err = node.Run(context.Background(), inTags)
	if err != nil {
		t.Fatalf("scene_tags run: %v", err)
	}
	outTags := outAny.(contracts.EditorAnalyzeOutput)
	if len(outTags.SceneTags) != 3 || outTags.Notes != "Night street close-up." || len(mg.lastReq.ImageInputs) != 1 {
		t.Fatalf("unexpected scene_tags output: %+v", outTags)
	}
}

type stubAnalyzeBinaries struct {
	paths map[domainbinaries.BinaryID]string
	err   error
}

func (b *stubAnalyzeBinaries) Resolve(_ context.Context, id domainbinaries.BinaryID) (string, domainbinaries.Source, string, error) {
	if b.err != nil {
		return "", "", "", b.err
	}
	if p, ok := b.paths[id]; ok && p != "" {
		return p, domainbinaries.SourceTools, p, nil
	}
	return "", "", "", errors.New("binary unavailable")
}

func buildFakeAnalyzeToolBinary(t *testing.T, callLogPath string) (ffmpegExe, whisperExe string) {
	t.Helper()
	srcDir := t.TempDir()
	binDir := t.TempDir()
	ext := ""
	if runtime.GOOS == "windows" {
		ext = ".exe"
	}
	ffmpegExe = filepath.Join(binDir, "ffmpeg"+ext)
	whisperExe = filepath.Join(binDir, "whisper-cli"+ext)

	src := fmt.Sprintf(`package main

import (
	"encoding/binary"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strings"
)

func main() {
	logPath := %q
	args := os.Args[1:]
	base := strings.ToLower(filepath.Base(os.Args[0]))
	if logPath != "" {
		if f, err := os.OpenFile(logPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644); err == nil {
			_, _ = fmt.Fprintf(f, "%%s\t%%s\n", base, strings.Join(args, "\t"))
			_ = f.Close()
		}
	}
	joined := strings.Join(args, " ")

	if strings.Contains(base, "whisper") || strings.Contains(joined, "-ojf") {
		outBase := ""
		for i := 0; i+1 < len(args); i++ {
			if args[i] == "-of" {
				outBase = args[i+1]
				break
			}
		}
		if outBase == "" {
			os.Exit(2)
		}
		_ = os.MkdirAll(filepath.Dir(outBase), 0o755)
		payload := %q
		if err := os.WriteFile(outBase+".json", []byte(payload), 0o644); err != nil {
			os.Exit(1)
		}
		return
	}

	if strings.Contains(joined, "-f f32le pipe:1") {
		sr := 22050
		durSec := 6.0
		n := int(float64(sr) * durSec)
		samples := make([]float32, n)
		period := (60.0 / 120.0) * float64(sr)
		pulse := int(0.03 * float64(sr))
		for k := 0; ; k++ {
			st := int(math.Round(float64(k) * period))
			if st >= n {
				break
			}
			for i := 0; i < pulse && st+i < n; i++ {
				env := math.Exp(-float64(i) / (0.006 * float64(sr)))
				samples[st+i] += float32(0.9 * env * math.Sin(2.0*math.Pi*140.0*float64(i)/float64(sr)))
			}
		}
		_ = binary.Write(os.Stdout, binary.LittleEndian, samples)
		return
	}

	if strings.Contains(joined, "ebur128") {
		fmt.Fprintln(os.Stderr, "  Summary:\n    I:         -17.5 LUFS")
		return
	}

	if len(args) > 0 {
		out := args[len(args)-1]
		_ = os.MkdirAll(filepath.Dir(out), 0o755)
		_ = os.WriteFile(out, []byte{0xff, 0xd8, 0xff, 0xe0, 0x00, 0x10, 'J', 'F', 'I', 'F'}, 0o644)
	}
}
`, callLogPath, `{"result":{"language":"en"},"transcription":[{"text":"Local whisper works.","offsets":{"from":0,"to":1400},"tokens":[{"text":" Local","offsets":{"from":0,"to":400}},{"text":" whisper","offsets":{"from":400,"to":900}},{"text":" works","offsets":{"from":900,"to":1300}},{"text":".","offsets":{"from":1300,"to":1400}}]}]}`)

	srcFile := filepath.Join(srcDir, "main.go")
	if err := os.WriteFile(srcFile, []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command("go", "build", "-o", ffmpegExe, srcFile).CombinedOutput(); err != nil {
		t.Fatalf("compile fake analyze tool binary: %v\n%s", err, string(out))
	}
	rawExe, err := os.ReadFile(ffmpegExe)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(whisperExe, rawExe, 0o755); err != nil {
		t.Fatal(err)
	}
	return ffmpegExe, whisperExe
}

func TestParseWhisperCppJSON_CrossSegmentBPE(t *testing.T) {
	// Token split mid-word across two whisper.cpp segments ("Vi" + "ệt" without leading space)
	// must merge cleanly into a single word "Việt" without inserting a bogus space.
	raw := []byte(`{
		"result": {"language": "vi"},
		"transcription": [
			{
				"text": "Xin Vi",
				"offsets": {"from": 0, "to": 600},
				"tokens": [
					{"text": " Xin", "offsets": {"from": 0, "to": 300}},
					{"text": " Vi", "offsets": {"from": 300, "to": 450}},
					{"text": "[_BEG_]", "offsets": {"from": 0, "to": 0}}
				]
			},
			{
				"text": "ệt Nam.",
				"offsets": {"from": 450, "to": 1200},
				"tokens": [
					{"text": "ệt", "offsets": {"from": 450, "to": 700}},
					{"text": " Nam", "offsets": {"from": 700, "to": 1100}},
					{"text": ".", "offsets": {"from": 1100, "to": 1200}}
				]
			}
		]
	}`)
	tr, err := ParseWhisperCppJSON(raw)
	if err != nil {
		t.Fatalf("ParseWhisperCppJSON failed: %v", err)
	}
	if tr.Language != "vi" || len(tr.Blocks) != 1 {
		t.Fatalf("unexpected transcript parse result: %+v", tr)
	}
	if tr.Blocks[0].Text != "Xin Việt Nam." {
		t.Fatalf("expected cross-segment BPE reassembly %q, got %q", "Xin Việt Nam.", tr.Blocks[0].Text)
	}
	if len(tr.Blocks[0].Words) != 3 || tr.Blocks[0].Words[1].Text != "Việt" {
		t.Fatalf("expected merged word %q at index 1, got %+v", "Việt", tr.Blocks[0].Words)
	}
}

func TestAnalyzeNode_BeatsAutoLevelWhisperSceneTagsAndGuards(t *testing.T) {
	tmp := t.TempDir()
	wsDir := filepath.Join(tmp, "workspace")
	toolsDir := filepath.Join(tmp, "tools")
	modelsDir := filepath.Join(toolsDir, "models")
	outsideDir := filepath.Join(tmp, "outside")
	for _, d := range []string{wsDir, modelsDir, outsideDir} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}

	logPath := filepath.Join(tmp, "analyze_calls.log")
	ffmpegExe, whisperExe := buildFakeAnalyzeToolBinary(t, logPath)

	wavPath := filepath.Join(wsDir, "music.wav")
	vidPath := filepath.Join(wsDir, "scene.mp4")
	largeWav := filepath.Join(wsDir, "huge.wav")
	validModel := filepath.Join(modelsDir, "ggml-base.bin")
	outsideModel := filepath.Join(outsideDir, "secret.bin")
	nonBinModel := filepath.Join(toolsDir, "model.txt")
	for _, f := range []string{wavPath, vidPath, validModel, outsideModel, nonBinModel} {
		if err := os.WriteFile(f, []byte("stub"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	// >20MB sparse WAV triggers extractAudioForCloudSTT compression before cloud STT upload.
	lf, err := os.Create(largeWav)
	if err != nil {
		t.Fatal(err)
	}
	if err := lf.Truncate((20 << 20) + 4096); err != nil {
		_ = lf.Close()
		t.Fatal(err)
	}
	_ = lf.Close()

	mg := &stubAnalyzeMediaGen{
		textRes: domainmedia.TextResult{
			ParsedJSON: json.RawMessage(`{"scene_tags":["studio","cyberpunk"],"notes":"Contact sheet analyzed."}`),
		},
		sttRes: domainmedia.STTResult{
			Provider: "openai",
			Language: "en",
			Text:     "Cloud STT after extraction.",
			Segments: []domainmedia.STTSegment{
				{StartSec: 0, EndSec: 1.5, Text: "Cloud STT after extraction."},
			},
		},
	}

	node := NewAnalyzeNode(Options{
		Binaries: &stubAnalyzeBinaries{
			paths: map[domainbinaries.BinaryID]string{
				domainbinaries.IDFFmpeg:     ffmpegExe,
				domainbinaries.IDWhisperCpp: whisperExe,
			},
		},
		MediaGen:     mg,
		ToolsDir:     toolsDir,
		WorkspaceDir: wsDir,
		EditorConfig: config.EditorConfig{
			FilmstripTimeout: 2 * time.Second,
		},
	})
	allowCtx := engine.WithFileGuard(context.Background(), func(path string, _ bool) error {
		return nil
	})

	// 1. mode="beats"
	inBeats, _ := json.Marshal(contracts.EditorAnalyzeInput{Mode: "beats", MediaPath: wavPath})
	outAny, err := node.Run(allowCtx, inBeats)
	if err != nil {
		t.Fatalf("mode=beats failed: %v", err)
	}
	outBeats := outAny.(contracts.EditorAnalyzeOutput)
	if outBeats.Beats == nil || math.Abs(outBeats.Beats.BPM-120.0) > 3.0 {
		t.Fatalf("expected ~120 BPM from beats mode, got %+v", outBeats.Beats)
	}

	// 2. mode="auto_level"
	inLevel, _ := json.Marshal(contracts.EditorAnalyzeInput{Mode: "auto_level", MediaPath: wavPath, SrcStartMs: 100, DurationMs: 1500})
	outAny, err = node.Run(allowCtx, inLevel)
	if err != nil {
		t.Fatalf("mode=auto_level failed: %v", err)
	}
	outLevel := outAny.(contracts.EditorAnalyzeOutput)
	if outLevel.IntegratedLUFS == nil || *outLevel.IntegratedLUFS != -17.5 {
		t.Fatalf("expected -17.5 LUFS, got %+v", outLevel.IntegratedLUFS)
	}

	// 3. whisper_model_path containment checks under FileGuard.
	for _, badModel := range []string{
		outsideModel,
		filepath.Join("..", "outside", "secret.bin"),
		nonBinModel,
		filepath.Join(modelsDir, "missing_explicit.bin"),
	} {
		inBad, _ := json.Marshal(contracts.EditorAnalyzeInput{
			Mode:             "transcript",
			Engine:           "whisper_cpp",
			MediaPath:        wavPath,
			WhisperModelPath: badModel,
		})
		if _, err := node.Run(allowCtx, inBad); !apperr.IsCode(err, apperr.CodeUnauthorized) {
			t.Fatalf("expected CodeUnauthorized for whisper_model_path=%q, got %v", badModel, err)
		}
	}
	symModel := filepath.Join(toolsDir, "escape_link.bin")
	if err := os.Symlink(outsideModel, symModel); err != nil {
		t.Logf("os.Symlink unavailable on host (%v); skipping symlink whisper_model_path check", err)
	} else {
		inSym, _ := json.Marshal(contracts.EditorAnalyzeInput{
			Mode:             "transcript",
			Engine:           "whisper_cpp",
			MediaPath:        wavPath,
			WhisperModelPath: symModel,
		})
		if _, err := node.Run(allowCtx, inSym); !apperr.IsCode(err, apperr.CodeUnauthorized) {
			t.Fatalf("expected CodeUnauthorized for symlink escape whisper_model_path, got %v", err)
		}
	}

	// Valid model inside ToolsDir succeeds via fake whisper-cli.
	inWhisper, _ := json.Marshal(contracts.EditorAnalyzeInput{
		Mode:             "transcript",
		Engine:           "whisper_cpp",
		Language:         "en",
		MediaPath:        wavPath,
		WhisperModelPath: filepath.Join("models", "ggml-base.bin"),
	})
	outAny, err = node.Run(allowCtx, inWhisper)
	if err != nil {
		t.Fatalf("engine=whisper_cpp valid model failed: %v", err)
	}
	outTr := outAny.(contracts.EditorAnalyzeOutput)
	if outTr.Transcript == nil || outTr.Transcript.Engine != "whisper_cpp" || !strings.Contains(outTr.Transcript.Text, "Local whisper works.") {
		t.Fatalf("unexpected whisper_cpp output: %+v", outTr.Transcript)
	}

	// 4. Video scene_tags generates a contact_sheet.jpg passed to MediaGen.GenerateText.
	inScene, _ := json.Marshal(contracts.EditorAnalyzeInput{Mode: "scene_tags", MediaPath: vidPath})
	outAny, err = node.Run(allowCtx, inScene)
	if err != nil {
		t.Fatalf("video scene_tags failed: %v", err)
	}
	outScene := outAny.(contracts.EditorAnalyzeOutput)
	if len(outScene.SceneTags) != 2 || len(mg.lastReq.ImageInputs) != 1 || !strings.HasSuffix(mg.lastReq.ImageInputs[0], "contact_sheet.jpg") {
		t.Fatalf("expected video contact_sheet.jpg passed to GenerateText, got req=%+v out=%+v", mg.lastReq, outScene)
	}

	// 5. Video -> audio extraction AND >20MB WAV -> audio extraction for cloud STT.
	for _, mediaInput := range []string{vidPath, largeWav} {
		mg.lastSTTReq = domainmedia.STTRequest{}
		inCloud, _ := json.Marshal(contracts.EditorAnalyzeInput{Mode: "transcript", Engine: "openai", MediaPath: mediaInput})
		outAny, err = node.Run(allowCtx, inCloud)
		if err != nil {
			t.Fatalf("cloud STT extraction failed for %q: %v", mediaInput, err)
		}
		if !strings.HasSuffix(mg.lastSTTReq.AudioPath, "stt_audio.m4a") {
			t.Fatalf("expected extractAudioForCloudSTT .m4a passed to TranscribeAudio for %q, got %q", mediaInput, mg.lastSTTReq.AudioPath)
		}
		if outAny.(contracts.EditorAnalyzeOutput).Transcript == nil {
			t.Fatalf("expected transcript output for %q", mediaInput)
		}
	}
}
