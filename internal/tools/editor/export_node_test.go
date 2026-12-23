package editor

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"app/internal/apperr"
	"app/internal/config"
	"app/internal/contracts"
	domainbinaries "app/internal/domain/binaries"
	domaineditor "app/internal/domain/editor"
	"app/internal/engine"
	"app/internal/lookup"
	"app/internal/paths"
	"app/internal/tools/mediautil"
)

func TestPhase2_GradeTransformSpeedTransitionsReframeAndLoudnessParsers(t *testing.T) {
	spd := 3.0
	lutInt := 0.6
	tracks := []domaineditor.Track{
		{
			ID:   "v1",
			Kind: domaineditor.TrackVideo,
			Clips: []domaineditor.Clip{
				{
					ID:         "v-a",
					TrackID:    "v1",
					Kind:       domaineditor.ClipVideo,
					MediaPath:  `C:\media\a.mp4`,
					StartMs:    0,
					DurationMs: 2000,
					Grade:      &domaineditor.ColorGrade{LookID: "cinematic", LUTPath: `C:\luts\film.cube`, LUTIntensity: &lutInt},
					Transform: &domaineditor.ClipTransform{
						CropLeft: 0.1,
						CropTop:  0.05,
						ZoomMove: &domaineditor.ZoomMove{Enabled: true, StartScale: 1.0, EndScale: 1.3},
					},
				},
				{
					ID:         "v-b",
					TrackID:    "v1",
					Kind:       domaineditor.ClipVideo,
					MediaPath:  `C:\media\b.mp4`,
					StartMs:    2000,
					DurationMs: 2000,
					SpeedRamp: &domaineditor.SpeedRamp{
						Ease: "smooth",
						Points: []domaineditor.SpeedRampPoint{
							{TimeRatio: 0, Speed: 1.0},
							{TimeRatio: 0.5, Speed: 2.0},
							{TimeRatio: 1, Speed: 0.5},
						},
					},
					FadeOutMs:    400,
					FadeOutCurve: domaineditor.FadeSCurve,
					TransitionIn: &domaineditor.ClipTransition{Kind: domaineditor.TransitionDissolve, DurationMs: 500},
				},
			},
		},
		{
			ID:   "a1",
			Kind: domaineditor.TrackAudio,
			Clips: []domaineditor.Clip{
				{
					ID:           "a-fast",
					TrackID:      "a1",
					Kind:         domaineditor.ClipAudio,
					MediaPath:    `C:\media\vo.wav`,
					StartMs:      0,
					DurationMs:   2000,
					Speed:        &spd,
					FadeInMs:     250,
					FadeInCurve:  domaineditor.FadeExponential,
					FadeOutMs:    300,
					FadeOutCurve: domaineditor.FadeLogarithmic,
				},
			},
		},
	}

	captions := &domaineditor.CaptionTrack{
		Enabled: true,
		Style:   domaineditor.CaptionStyle{Color: "#FFFFFF", HighlightColor: "#FACC15", FontSize: 48, PosY: 0.85},
		Blocks: []domaineditor.CaptionBlock{
			{
				ID:      "cap1",
				StartMs: 200,
				EndMs:   1500,
				Text:    "Go fast",
				Words: []domaineditor.CaptionWord{
					{Text: "Go", StartMs: 200, EndMs: 700},
					{Text: "fast", StartMs: 700, EndMs: 1500},
				},
			},
		},
	}

	plan := buildWindowPlan(timedWindow{
		StartMs: 0, EndMs: 4000, Tracks: tracks, Captions: captions,
	}, exportSettings{
		Width: 1080, Height: 1920, SeqWidth: 1920, SeqHeight: 1080, FPS: 30,
		NeedsReframe: true, ReframeX: 0.25, ReframeY: 0,
	}, `C:\tmp\subs.ass`, config.StudioConfig{})

	for _, want := range []string{
		"lutrgb=r='clip(val*",
		"lutrgb=r='clip((val-0.5*maxval)*",
		"colorbalance=",
		"colorchannelmixer=rr=",
		"lut3d=file='C\\:/luts/film.cube'",
		"blend=all_expr=",
		"crop=w='iw*0.9000'",
		"concat=n=16:v=1:a=0",
		"xfade=transition=fade:duration=0.500",
		"fade=t=out:st=1.600:d=0.400:alpha=1",
		"atempo=2.0000,atempo=1.5000",
		"afade=t=in:st=0:d=0.250:curve=exp",
		"afade=t=out:st=1.700:d=0.300:curve=log",
		"crop=1080:1920:(iw-1080)*(0.5+0.5*0.2500)",
	} {
		if !strings.Contains(plan.FilterScript, want) {
			t.Fatalf("Phase 2 filter script missing %q:\n%s", want, plan.FilterScript)
		}
	}
	if !strings.Contains(plan.ASSContent, `Style: Captions,`) ||
		!strings.Contains(plan.ASSContent, `{\an5\pos(304.0,918.0)}{\1c&H15CCFA&}Go{\1c&HFFFFFF&} fast`) ||
		!strings.Contains(plan.ASSContent, `{\an5\pos(304.0,918.0)}Go {\1c&H15CCFA&}fast`) {
		t.Fatalf("expected active-word caption events in ASS:\n%s", plan.ASSContent)
	}

	if lufs, ok := ParseEbur128SummaryLUFS("  Integrated loudness:\n    I:         -18.4 LUFS\n    Threshold: -28.8 LUFS\n"); !ok || lufs != -18.4 {
		t.Fatalf("ParseEbur128SummaryLUFS failed: got (%v, %v)", lufs, ok)
	}
	lnStats, ok := ParseLoudnormStats(`{"input_i":"-19.2","input_tp":"-2.1","input_lra":"6.4","input_thresh":"-30.1","target_offset":"5.2"}`)
	if !ok || lnStats.InputI != "-19.20" || lnStats.TargetOffset != "5.20" {
		t.Fatalf("ParseLoudnormStats failed: %+v ok=%v", lnStats, ok)
	}
	if _, ok := ParseLoudnormStats(`{"input_i":"-19.2","input_tp":"-inf","input_lra":"6.4","input_thresh":"-30.1","target_offset":"5.2"}`); ok {
		t.Fatalf("expected ParseLoudnormStats to reject -inf in input_tp")
	}
}

func TestExportNodeValidateSpec(t *testing.T) {
	node := NewExportNode(Options{
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
	})
	if err := engine.ValidateSpec(node.Spec()); err != nil {
		t.Fatalf("ValidateSpec failed: %v", err)
	}
}

func TestParseEncodersAndResolve(t *testing.T) {
	sample := `Encoders:
 V..... h264_nvenc           NVIDIA NVENC H.264 encoder
 V..... libx264              libx264 H.264 / AVC
`
	infos := ParseEncodersOutput(sample)
	id, hw := ResolveEncoder("auto", infos)
	if id != "h264_nvenc" || !hw {
		t.Fatalf("expected auto to pick h264_nvenc, got %q (hw=%v)", id, hw)
	}
	idQsv, _ := ResolveEncoder("h264_qsv", infos)
	if idQsv != "h264_qsv" {
		t.Fatalf("expected explicit h264_qsv, got %q", idQsv)
	}

	_, nvArgs := ResolveEncoderArgs("h264_nvenc", "high", config.StudioConfig{})
	joined := strings.Join(nvArgs, " ")
	if !strings.Contains(joined, "-c:v h264_nvenc") || !strings.Contains(joined, "-cq 18") {
		t.Fatalf("unexpected nvenc high args: %s", joined)
	}
	_, x264Args := ResolveEncoderArgs("libx264", "fast", config.StudioConfig{})
	joinedX := strings.Join(x264Args, " ")
	if !strings.Contains(joinedX, "-c:v libx264") || !strings.Contains(joinedX, "-crf 23") {
		t.Fatalf("unexpected x264 fast args: %s", joinedX)
	}
}

func TestBuildWindowPlan_Features(t *testing.T) {
	op := 0.5
	px, py := 0.5, 0.25
	tracks := []domaineditor.Track{
		{
			ID:   "v1",
			Kind: domaineditor.TrackVideo,
			Clips: []domaineditor.Clip{
				{ID: "c-solid", TrackID: "v1", Kind: domaineditor.ClipSolid, StartMs: 0, DurationMs: 2000, SolidColor: "#112233", Opacity: &op},
				{ID: "c-vid", TrackID: "v1", Kind: domaineditor.ClipVideo, MediaPath: `C:\media\shot.mp4`, StartMs: 2000, DurationMs: 3000, SourceStartMs: 500, Reversed: true},
				{ID: "c-frz", TrackID: "v1", Kind: domaineditor.ClipVideo, MediaPath: `C:\media\shot.mp4`, StartMs: 5000, DurationMs: 1500, SourceStartMs: 1000, Freeze: true},
			},
		},
		{
			ID:   "v2",
			Kind: domaineditor.TrackVideo,
			Clips: []domaineditor.Clip{
				{
					ID: "c-txt", TrackID: "v2", Kind: domaineditor.ClipText, StartMs: 1000, DurationMs: 2500,
					FadeInMs: 200, FadeOutMs: 300,
					TextStyle: &domaineditor.TextStyle{
						Text: "Hello", FontFamily: "Inter", Bold: true, FontSize: 48, Color: "#FFFFFF", BgColor: "#000000", PosX: &px, PosY: &py,
					},
				},
			},
		},
		{
			ID: "a1", Kind: domaineditor.TrackAudio, Solo: true, GainDB: 3.0,
			Clips: []domaineditor.Clip{
				{ID: "c-vo", TrackID: "a1", Kind: domaineditor.ClipAudio, MediaPath: `C:\media\vo.wav`, StartMs: 0, DurationMs: 4000, SourceStartMs: 100, GainDB: -1.0},
			},
		},
		{
			ID: "a2", Kind: domaineditor.TrackAudio, DuckUnderTrackID: "a1", DuckDB: -10,
			Clips: []domaineditor.Clip{
				{ID: "c-bgm", TrackID: "a2", Kind: domaineditor.ClipAudio, MediaPath: `C:\media\bgm.mp3`, StartMs: 0, DurationMs: 6000},
			},
		},
	}

	windows := planExportWindows(tracks, 0, 6500, maxDirectFFmpegClips)
	if len(windows) != 1 {
		t.Fatalf("expected 1 window, got %d", len(windows))
	}
	plan := buildWindowPlan(windows[0], exportSettings{
		Width: 1280, Height: 720, FPS: 30, RangeStart: 0, RangeEnd: 6500,
	}, `C:\tmp\subs.ass`, config.StudioConfig{})

	for _, want := range []string{
		"color=c=0x112233",
		"colorchannelmixer=aa=0.5000",
		"trim=start=0.500:end=3.500,setpts=PTS-STARTPTS,reverse",
		"trim=start=1.000,trim=end_frame=1,setpts=PTS-STARTPTS,tpad=stop_mode=clone:stop_duration=1.500,trim=duration=1.500",
		"ass='C\\:/tmp/subs.ass'",
		"eof_action=pass",
	} {
		if !strings.Contains(plan.FilterScript, want) {
			t.Fatalf("filter script missing %q:\n%s", want, plan.FilterScript)
		}
	}
	// Solo on a1 should silence non-solo a2 completely.
	if strings.Contains(plan.FilterScript, "sidechaincompress") {
		t.Fatalf("expected non-solo ducked track a2 to be excluded when a1 is solo")
	}
	if !strings.Contains(plan.ASSContent, `{\an5\pos(960.0,270.0)\fad(200,300)}Hello`) {
		t.Fatalf("unexpected ASS content:\n%s", plan.ASSContent)
	}
}

func TestBuildWindowPlan_DuckingAndReverseWindowSlice(t *testing.T) {
	tracks := []domaineditor.Track{
		{
			ID:   "v1",
			Kind: domaineditor.TrackVideo,
			Clips: []domaineditor.Clip{
				// Plays reversed from source [1000..5000] across timeline [0..4000].
				{ID: "r1", TrackID: "v1", Kind: domaineditor.ClipVideo, MediaPath: "a.mp4", StartMs: 0, DurationMs: 4000, SourceStartMs: 1000, Reversed: true},
			},
		},
		{
			ID: "a1", Kind: domaineditor.TrackAudio,
			Clips: []domaineditor.Clip{
				{ID: "vo", TrackID: "a1", Kind: domaineditor.ClipAudio, MediaPath: "vo.wav", StartMs: 0, DurationMs: 2000},
			},
		},
		{
			ID: "a2", Kind: domaineditor.TrackAudio, DuckUnderTrackID: "a1", DuckDB: -10,
			Clips: []domaineditor.Clip{
				{ID: "bgm", TrackID: "a2", Kind: domaineditor.ClipAudio, MediaPath: "bgm.mp3", StartMs: 0, DurationMs: 4000},
			},
		},
	}

	sliced := sliceTracksWindow(tracks, 1000, 3000)
	// Cut 1000ms from front and 1000ms from back of reversed clip: new SourceStartMs = 1000 + cutBack(1000) = 2000.
	if sliced[0].Clips[0].SourceStartMs != 2000 || sliced[0].Clips[0].DurationMs != 2000 {
		t.Fatalf("expected reversed slice SourceStartMs=2000 DurationMs=2000, got %+v", sliced[0].Clips[0])
	}

	plan := buildWindowPlan(timedWindow{StartMs: 0, EndMs: 4000, Tracks: tracks}, exportSettings{
		Width: 1280, Height: 720, FPS: 30,
	}, "subs.ass", config.StudioConfig{})
	if !strings.Contains(plan.FilterScript, "sidechaincompress=") {
		t.Fatalf("expected sidechaincompress when a2 ducks under a1:\n%s", plan.FilterScript)
	}
	if !strings.Contains(plan.FilterScript, "apad,atrim=0:4.000[abus_1]") ||
		!strings.Contains(plan.FilterScript, "[abus_1]asplit=2[abus_1_main][abus_1_trig_0]") {
		t.Fatalf("expected trigger bus to be padded to window duration before asplit:\n%s", plan.FilterScript)
	}
}

func TestPlanExportWindows_BatchPartitioning(t *testing.T) {
	var clips []domaineditor.Clip
	for i := 0; i < 30; i++ {
		clips = append(clips, domaineditor.Clip{
			ID:         fmt.Sprintf("c%02d", i),
			TrackID:    "v1",
			Kind:       domaineditor.ClipVideo,
			MediaPath:  fmt.Sprintf("clip_%d.mp4", i),
			StartMs:    int64(i * 1000),
			DurationMs: 1000,
		})
	}
	windows := planExportWindows([]domaineditor.Track{{ID: "v1", Kind: domaineditor.TrackVideo, Clips: clips}}, 0, 30000, 12)
	if len(windows) < 3 {
		t.Fatalf("expected at least 3 windows for 30 clips @ cap 12, got %d", len(windows))
	}
}

func TestExportSettings_AnchoringAspectOverwriteAndUseInOutRange(t *testing.T) {
	tmp := t.TempDir()
	editorDir := filepath.Join(tmp, "editor")
	inPt := int64(500)
	outPt := int64(1500)
	doc := domaineditor.NewEmptyDocument(1920, 1080, 30)
	doc.InPointMs = &inPt
	doc.OutPointMs = &outPt
	doc.Tracks[0].Clips = []domaineditor.Clip{
		{ID: "s1", TrackID: "v1", Kind: domaineditor.ClipSolid, StartMs: 0, DurationMs: 4000, SolidColor: "#000000"},
	}

	useInOutFalse := false
	opts := Options{
		WorkspaceTreeFunc: func() paths.WorkspaceTree {
			return paths.WorkspaceTree{EditorDir: editorDir, WorkspaceDir: tmp}
		},
	}

	var checkedDirs []string
	guardCtx := engine.WithFileGuard(context.Background(), func(p string, write bool) error {
		checkedDirs = append(checkedDirs, p)
		return nil
	})
	settings, err := resolveExportSettings(guardCtx, opts, contracts.EditorExportInput{
		OutputDir:     "sub/exports",
		OutputName:    "clip.mp4",
		AspectRatio:   "4:3",
		Resolution:    "1920x1080",
		UseInOutRange: &useInOutFalse,
	}, doc, 4000, 16384)
	if err != nil {
		t.Fatalf("resolveExportSettings failed: %v", err)
	}
	wantDir := filepath.Join(editorDir, "sub", "exports")
	if settings.OutDir != wantDir {
		t.Fatalf("expected anchored OutDir %q, got %q", wantDir, settings.OutDir)
	}
	if settings.Width != 1440 || settings.Height != 1080 {
		t.Fatalf("expected 4:3 aspect dims 1440x1080 not overwritten by sequence resolution, got %dx%d", settings.Width, settings.Height)
	}
	if settings.RangeStart != 0 || settings.RangeEnd != 4000 {
		t.Fatalf("expected full [0..4000] when UseInOutRange=false, got [%d..%d]", settings.RangeStart, settings.RangeEnd)
	}
	_ = checkedDirs

	if err := os.MkdirAll(wantDir, 0o755); err != nil {
		t.Fatal(err)
	}
	existing := filepath.Join(wantDir, "clip.mp4")
	if err := os.WriteFile(existing, []byte("old"), 0o644); err != nil {
		t.Fatal(err)
	}
	noOverwrite := resolveUniqueOutputPath(wantDir, "clip.mp4", false)
	if noOverwrite != filepath.Join(wantDir, "clip_1.mp4") {
		t.Fatalf("expected auto-suffixed clip_1.mp4, got %q", noOverwrite)
	}
	withOverwrite := resolveUniqueOutputPath(wantDir, "clip.mp4", true)
	if withOverwrite != existing {
		t.Fatalf("expected overwrite path %q, got %q", existing, withOverwrite)
	}
}

func TestWave2Parity_ZoomMoveAudioSpeedRampXfadeGapAndColorGrade(t *testing.T) {
	zeroInt := 0.0
	tracks := []domaineditor.Track{
		{
			ID:   "v1",
			Kind: domaineditor.TrackVideo,
			Clips: []domaineditor.Clip{
				{
					ID: "v-zm", TrackID: "v1", Kind: domaineditor.ClipVideo, MediaPath: "a.mp4",
					StartMs: 0, DurationMs: 2000,
					Grade: &domaineditor.ColorGrade{
						LookID: "bw", Temperature: 0.5, LUTPath: `C:\luts\skip.cube`, LUTIntensity: &zeroInt,
					},
					Transform: &domaineditor.ClipTransform{
						Scale: 0.8, PosX: 0.2,
						ZoomMove: &domaineditor.ZoomMove{Enabled: true, StartScale: 0.5, EndScale: 1.5, StartX: 0.4, EndX: -0.4},
					},
				},
				{
					ID: "v-xf", TrackID: "v1", Kind: domaineditor.ClipVideo, MediaPath: "b.mp4",
					StartMs: 2040, DurationMs: 2000,
					TransitionIn: &domaineditor.ClipTransition{Kind: domaineditor.TransitionDissolve, DurationMs: 400},
				},
				{
					ID: "v-png", TrackID: "v1", Kind: domaineditor.ClipImage, MediaPath: "logo.png",
					StartMs: 4040, DurationMs: 1000,
					Grade: &domaineditor.ColorGrade{Saturation: 2.0},
				},
			},
		},
		{
			ID:   "a1",
			Kind: domaineditor.TrackAudio,
			Clips: []domaineditor.Clip{
				{
					ID: "a-sr", TrackID: "a1", Kind: domaineditor.ClipAudio, MediaPath: "vo.wav",
					StartMs: 0, DurationMs: 2000, Reversed: true,
					SpeedRamp: &domaineditor.SpeedRamp{
						Ease: "linear",
						Points: []domaineditor.SpeedRampPoint{
							{TimeRatio: 0, Speed: 0.5},
							{TimeRatio: 1, Speed: 2.0},
						},
					},
				},
			},
		},
	}

	plan := buildWindowPlan(timedWindow{StartMs: 0, EndMs: 5040, Tracks: tracks}, exportSettings{
		Width: 1920, Height: 1080, FPS: 30,
	}, `C:\tmp\O'Connor\subs.ass`, config.StudioConfig{})

	// LUTIntensity=0.0 skips lut3d, bw+temp puts saturation=0 after WB, ZoomMove < 1.0 uses eval=frame + overlay:format=rgb.
	if strings.Contains(plan.FilterScript, "lut3d=") {
		t.Fatalf("expected lut3d to be skipped when LUTIntensity=0.0:\n%s", plan.FilterScript)
	}
	satIdx := strings.Index(plan.FilterScript, "colorchannelmixer=rr=0.2126:rg=0.7152:rb=0.0722")
	wbIdx := strings.Index(plan.FilterScript, "lutrgb=")
	if wbIdx < 0 || satIdx < 0 || satIdx < wbIdx {
		t.Fatalf("expected lutrgb WB before Rec.709 colorchannelmixer bw saturation:\n%s", plan.FilterScript)
	}
	for _, want := range []string{
		"[vt0_c3_rgba]",
		"format=rgba[vt0_c3_rgba]",
		"eval=frame:flags=lanczos",
		"color=c=black@0:s=1920x1080",
		":format=rgb:eof_action=pass",
		"tpad=stop_mode=clone:stop_duration=0.440",
		"xfade=transition=fade:duration=0.400:offset=2.040",
		"atrim=start=",
		"areverse,asetpts=PTS-STARTPTS",
		"concat=n=16:v=0:a=1",
	} {
		if !strings.Contains(plan.FilterScript, want) {
			t.Fatalf("expected %q in filter script:\n%s", want, plan.FilterScript)
		}
	}

	esc := escapeFFmpegFilterPath(`C:\O'Connor, [1];a=b.cube`)
	if esc != `C\:/O'\\\''Connor, [1];a\=b.cube` {
		t.Fatalf("unexpected escaped path: %q", esc)
	}
}

func TestExportNode_LiveFFmpegIfAvailable(t *testing.T) {
	if _, _, ok := lookup.First(lookup.Candidate[string]{Source: "path", Find: lookup.OnPath("ffmpeg")}); !ok {
		t.Skip("ffmpeg not installed on PATH; skipping live render check")
	}
	tmp := t.TempDir()
	doc := domaineditor.NewEmptyDocument(320, 240, 24)
	doc.Tracks[0].Clips = []domaineditor.Clip{
		{ID: "s1", TrackID: "v1", Kind: domaineditor.ClipSolid, Name: "Blue", StartMs: 0, DurationMs: 500, SolidColor: "#1E40AF"},
	}
	rawDoc, _ := json.Marshal(doc)
	node := NewExportNode(Options{Logger: slog.New(slog.NewTextHandler(io.Discard, nil))})
	inJSON, _ := json.Marshal(contracts.EditorExportInput{
		ProjectJSON: string(rawDoc),
		OutputDir:   tmp,
		OutputName:  "solid_test.mp4",
		Encoder:     "libx264",
		Quality:     "fast",
	})
	res, err := node.Run(context.Background(), inJSON)
	if err != nil {
		t.Fatalf("live ffmpeg export failed: %v", err)
	}
	out := res.(contracts.EditorExportOutput)
	if out.FileSizeBytes <= 0 || out.EncoderUsed != "libx264" {
		t.Fatalf("unexpected export output: %+v", out)
	}
}

type stubExportBinaries struct {
	ffmpegPath string
	err        error
}

func (b *stubExportBinaries) Resolve(_ context.Context, id domainbinaries.BinaryID) (string, domainbinaries.Source, string, error) {
	if b.err != nil {
		return "", "", "", b.err
	}
	if id == domainbinaries.IDFFmpeg && b.ffmpegPath != "" {
		return b.ffmpegPath, domainbinaries.SourceTools, b.ffmpegPath, nil
	}
	return "", "", "", fmt.Errorf("missing %s", id)
}

func ptrFloat64Exp(v float64) *float64 { return &v }
func ptrBoolExp(v bool) *bool          { return &v }
func ptrInt64Exp(v int64) *int64       { return &v }

func TestExportNode_Wave4FiltergraphAndASSAssertions(t *testing.T) {
	tmp := t.TempDir()
	lutDir := filepath.Join(tmp, "O'Connor Looks")
	if err := os.MkdirAll(lutDir, 0o755); err != nil {
		t.Fatal(err)
	}
	lutPath := filepath.Join(lutDir, "My Look's Warm.cube")
	lutContent := "TITLE \"Warm's\"\nLUT_3D_SIZE 2\n" +
		"0.0 0.0 0.0\n1.0 0.0 0.0\n0.0 1.0 0.0\n1.0 1.0 0.0\n" +
		"0.0 0.0 1.0\n1.0 0.0 1.0\n0.0 1.0 1.0\n1.0 1.0 1.0\n"
	if err := os.WriteFile(lutPath, []byte(lutContent), 0o644); err != nil {
		t.Fatal(err)
	}

	// 1. Grade BEFORE crop / scalePad / transform / opacity / fade, plus safe staged LUT & apostrophe escaping.
	clip := domaineditor.Clip{
		ID:         "c-grade-order",
		TrackID:    "v1",
		Kind:       domaineditor.ClipVideo,
		MediaPath:  "shot.mp4",
		StartMs:    0,
		DurationMs: 2500,
		Freeze:     true,
		FadeInMs:   300,
		FadeOutMs:  300,
		Opacity:    ptrFloat64Exp(0.8),
		Grade: &domaineditor.ColorGrade{
			Exposure:     0.25,
			Contrast:     0.2,
			Temperature:  0.3,
			Tint:         -0.1,
			Highlights:   0.2,
			Shadows:      -0.2,
			Saturation:   0.3,
			LUTPath:      lutPath,
			LUTIntensity: ptrFloat64Exp(0.6),
		},
		Transform: &domaineditor.ClipTransform{
			CropTop:  0.1,
			Scale:    1.2,
			Rotation: 15,
			ZoomMove: &domaineditor.ZoomMove{Enabled: true, StartScale: 0.7, EndScale: 1.1, StartX: -0.2, EndX: 0.2, StartY: -0.1, EndY: 0.1},
		},
	}
	slowAud := domaineditor.Clip{
		ID: "a-slow", TrackID: "a1", Kind: domaineditor.ClipAudio, MediaPath: "vo.wav",
		StartMs: 0, DurationMs: 2000, Speed: ptrFloat64Exp(0.2),
	}
	rampAud := domaineditor.Clip{
		ID: "a-ramp", TrackID: "a2", Kind: domaineditor.ClipAudio, MediaPath: "bgm.wav",
		StartMs: 0, DurationMs: 2000,
		SpeedRamp: &domaineditor.SpeedRamp{
			Ease: "linear",
			Points: []domaineditor.SpeedRampPoint{
				{TimeRatio: 0, Speed: 0.5},
				{TimeRatio: 1, Speed: 2.0},
			},
		},
	}
	tracks := []domaineditor.Track{
		{ID: "v1", Kind: domaineditor.TrackVideo, Clips: []domaineditor.Clip{clip}},
		{ID: "a1", Kind: domaineditor.TrackAudio, Clips: []domaineditor.Clip{slowAud}},
		{ID: "a2", Kind: domaineditor.TrackAudio, DuckUnderTrackID: "a1", DuckDB: -10, Clips: []domaineditor.Clip{rampAud}},
	}

	win := timedWindow{StartMs: 0, EndMs: 2500, Tracks: tracks}
	workDir := filepath.Join(tmp, "O'Connor Work")
	if err := os.MkdirAll(workDir, 0o755); err != nil {
		t.Fatal(err)
	}
	lutMap, err := stageReferencedLUTs(context.Background(), workDir, win, 1<<20)
	if err != nil {
		t.Fatalf("stageReferencedLUTs: %v", err)
	}
	stagedLUT := lutMap[lutPath]
	if filepath.Base(stagedLUT) != "lut_0.cube" {
		t.Fatalf("expected staged lut_0.cube, got %q", stagedLUT)
	}

	plan := buildWindowPlanWithLUTs(win, exportSettings{
		Width: 1920, Height: 1080, FPS: 30,
	}, filepath.Join(workDir, "subs.ass"), config.StudioConfig{}, lutMap)

	// Verify exact filter stage ordering: Freeze trim -> format=rgba -> lutrgb -> colorbalance -> Rec.709 colorchannelmixer -> lut3d -> crop -> rotate/fade -> overlay:format=rgb.
	idxFreeze := strings.Index(plan.FilterScript, `trim=end_frame=1`)
	idxRGBA := strings.Index(plan.FilterScript, "format=rgba")
	idxLutRGB := strings.Index(plan.FilterScript, "lutrgb=")
	idxBal := strings.Index(plan.FilterScript, "colorbalance=")
	idxMix := strings.Index(plan.FilterScript, "colorchannelmixer=")
	idxLut3D := strings.Index(plan.FilterScript, "lut3d=file='")
	idxCrop := strings.Index(plan.FilterScript, "crop=w='iw*")
	idxFade := strings.Index(plan.FilterScript, "fade=t=in")
	if idxFreeze < 0 || idxRGBA < idxFreeze || idxLutRGB < idxRGBA || idxBal < idxLutRGB || idxMix < idxBal || idxLut3D < idxMix || idxCrop < idxLut3D || idxFade < idxCrop {
		t.Fatalf("unexpected filter ordering in:\n%s", plan.FilterScript)
	}
	if !strings.Contains(plan.FilterScript, `'\\\''`) || !strings.Contains(plan.FilterScript, "lut_0.cube") {
		t.Fatalf("expected apostrophe escaping and staged lut_0.cube in:\n%s", plan.FilterScript)
	}
	if !strings.Contains(plan.FilterScript, ":format=rgb:eof_action=pass") {
		t.Fatalf("expected overlay:format=rgb compositing in:\n%s", plan.FilterScript)
	}
	// Audio assertions: 0.2x atempo chaining (<0.5), 16-segment SpeedRamp concat, apad before sidechaincompress.
	if !strings.Contains(plan.FilterScript, "atempo=0.5000,atempo=0.5000,atempo=0.8000") {
		t.Fatalf("expected chained atempo for 0.2x in:\n%s", plan.FilterScript)
	}
	if !strings.Contains(plan.FilterScript, "concat=n=16:v=0:a=1") {
		t.Fatalf("expected 16-segment audio SpeedRamp concat in:\n%s", plan.FilterScript)
	}
	idxApad := strings.Index(plan.FilterScript, "apad")
	idxSide := strings.Index(plan.FilterScript, "sidechaincompress=")
	if idxApad < 0 || idxSide < idxApad {
		t.Fatalf("expected apad before sidechaincompress in:\n%s", plan.FilterScript)
	}

	// 2. Reframe 4:3 with [-1..1] bounds & UseInOutRange=false & Overwrite path resolution.
	doc := domaineditor.NewEmptyDocument(1920, 1080, 30)
	doc.InPointMs = ptrInt64Exp(500)
	doc.OutPointMs = ptrInt64Exp(1500)
	doc.Tracks[0].Clips = []domaineditor.Clip{{ID: "s1", Kind: domaineditor.ClipSolid, StartMs: 0, DurationMs: 3000, SolidColor: "#112233"}}
	if _, badErr := resolveExportSettings(context.Background(), Options{WorkspaceDir: tmp}, contracts.EditorExportInput{
		ProjectJSON: "{}",
		OutputDir:   "exports",
		OutputName:  "test.mp4",
		AspectRatio: "4:3",
		ReframeX:    ptrFloat64Exp(-2.0),
	}, doc, 3000, domaineditor.DefaultMaxDim); badErr == nil {
		t.Fatalf("expected validation error for out-of-range reframe_x=-2.0")
	}
	settings, err := resolveExportSettings(context.Background(), Options{WorkspaceDir: tmp}, contracts.EditorExportInput{
		ProjectJSON:   "{}",
		OutputDir:     "exports",
		OutputName:    "test.mp4",
		AspectRatio:   "4:3",
		ReframeX:      ptrFloat64Exp(-1.0),
		ReframeY:      ptrFloat64Exp(1.0),
		UseInOutRange: ptrBoolExp(false),
	}, doc, 3000, domaineditor.DefaultMaxDim)
	if err != nil {
		t.Fatalf("resolveExportSettings: %v", err)
	}
	if settings.Width != 1440 || settings.Height != 1080 || !settings.NeedsReframe {
		t.Fatalf("expected 4:3 1440x1080 with NeedsReframe=true, got %+v", settings)
	}
	if settings.RangeStart != 0 || settings.RangeEnd != 3000 {
		t.Fatalf("expected UseInOutRange=false to use full [0..3000], got [%d..%d]", settings.RangeStart, settings.RangeEnd)
	}
	reframed := appendReframeFilter(nil, "vin", "vout", 1920, 1080, settings.Width, settings.Height, settings.ReframeX, settings.ReframeY, false)
	if len(reframed) != 1 || !strings.Contains(reframed[0], "(iw-1440)*(0.5+0.5*-1.0000):(ih-1080)*(0.5+0.5*1.0000)") {
		t.Fatalf("unexpected reframe filter: %+v", reframed)
	}

	outDir := filepath.Join(tmp, "exports")
	_ = os.MkdirAll(outDir, 0o755)
	_ = os.WriteFile(filepath.Join(outDir, "clip.mp4"), []byte("x"), 0o644)
	if p := resolveUniqueOutputPath(outDir, "clip.mp4", false); p == filepath.Join(outDir, "clip.mp4") {
		t.Fatalf("expected overwrite=false to auto-suffix existing filename, got %q", p)
	}
	if p := resolveUniqueOutputPath(outDir, "clip.mp4", true); p != filepath.Join(outDir, "clip.mp4") {
		t.Fatalf("expected overwrite=true to preserve filename, got %q", p)
	}

	// 3. ParseLoudnormStats -inf / nan / out-of-bounds trigger 1-pass fallback (ok == false).
	for _, badStderr := range []string{
		`{"input_i": "-inf", "input_tp": "-1.0", "input_lra": "2.0", "input_thresh": "-30.0", "target_offset": "0.0"}`,
		`{"input_i": "-14.0", "input_tp": "nan", "input_lra": "2.0", "input_thresh": "-30.0", "target_offset": "0.0"}`,
		`{"input_i": "5.0", "input_tp": "-1.0", "input_lra": "2.0", "input_thresh": "-30.0", "target_offset": "0.0"}`,
		`{"input_i": "-105.0", "input_tp": "-1.0", "input_lra": "2.0", "input_thresh": "-30.0", "target_offset": "0.0"}`,
	} {
		if _, ok := ParseLoudnormStats(badStderr); ok {
			t.Fatalf("expected ParseLoudnormStats to reject invalid stats %s", badStderr)
		}
	}

	// 4. planExportWindows TransitionIn seam protection + sliceTracksWindow.
	many := make([]domaineditor.Clip, 26)
	for i := range many {
		cl := domaineditor.Clip{
			ID: fmt.Sprintf("m%02d", i), TrackID: "v1", Kind: domaineditor.ClipVideo,
			MediaPath: "clip.mp4", StartMs: int64(i * 1000), DurationMs: 1000, SourceDurMs: 2000,
		}
		if i == 24 {
			cl.TransitionIn = &domaineditor.ClipTransition{Kind: domaineditor.TransitionDissolve, DurationMs: 400}
		}
		many[i] = cl
	}
	wins := planExportWindows([]domaineditor.Track{{ID: "v1", Kind: domaineditor.TrackVideo, Clips: many}}, 0, 26000, maxDirectFFmpegClips)
	if len(wins) < 2 {
		t.Fatalf("expected >=2 batched windows for 26 clips, got %d", len(wins))
	}
	// Seam between win[0] and win[1] must NOT land directly at 24000 (inside m24's TransitionIn).
	if wins[0].EndMs == 24000 {
		t.Fatalf("planExportWindows split directly on TransitionIn seam at 24000ms: %+v", wins)
	}

	// 5. ASS PlayResY: 1080, \fad, font/tag sanitization.
	ass := buildASSScriptWithCaptions([]domaineditor.Clip{{
		ID: "tx1", TrackID: "v1", Kind: domaineditor.ClipText,
		StartMs: 0, DurationMs: 2000, FadeInMs: 250, FadeOutMs: 250,
		TextStyle: &domaineditor.TextStyle{
			Text:       "Hello {\\b1}world\r\nLine2",
			FontFamily: "Inter,\n[Events]",
			FontSize:   48,
			Color:      "#FFFFFF",
		},
	}}, nil, 1920, 1080)
	if !strings.Contains(ass, "PlayResY: 1080") || !strings.Contains(ass, `\fad(250,250)`) {
		t.Fatalf("expected PlayResY: 1080 and \\fad(250,250) in ASS:\n%s", ass)
	}
	if strings.Contains(ass, `[Events]`+",") || strings.Contains(ass, `{\b1}`) {
		t.Fatalf("expected ASS font newline/header and override braces sanitized:\n%s", ass)
	}
}

func writeFakeExportFFmpegTool(t *testing.T, dir string) (ffmpegExe, logPath string) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	mp4Fixture := filepath.Join(dir, "out_fixture.mp4")
	if err := os.WriteFile(mp4Fixture, []byte("ftypisom-fake-mp4"), 0o644); err != nil {
		t.Fatal(err)
	}
	logPath = filepath.Join(dir, "export_ffmpeg.log")

	if runtime.GOOS == "windows" {
		ffmpegExe = filepath.Join(dir, "ffmpeg.cmd")
		script := fmt.Sprintf(`@echo off
setlocal EnableDelayedExpansion
set "ALL="
set "OUT="
:loop
if "%%~1"=="" goto done
set "ARG=%%~1"
set "ALL=!ALL! !ARG!"
set "OUT=%%~1"
shift
goto loop
:done
>>"%s" echo !ALL!
echo !ALL! | findstr /C:"-encoders" >nul
if not errorlevel 1 (
  echo  V..... h264_nvenc           NVIDIA NVENC H.264 encoder
  echo  V..... h264_qsv Intel
  echo  V..... h264_amf AMD
  echo  V..... libx264              libx264 H.264
  exit /b 0
)
if "%%FAKE_FAIL_NVENC%%"=="1" (
  echo !ALL! | findstr /C:"h264_nvenc" /C:"h264_qsv" /C:"h264_amf" >nul
  if not errorlevel 1 (
    >&2 echo No NVENC capable devices found
    exit /b 1
  )
)
echo !ALL! | findstr /C:"print_format=json" >nul
if not errorlevel 1 (
  >&2 echo {
  >&2 echo 	"input_i" : "-18.50",
  >&2 echo 	"input_tp" : "-2.00",
  >&2 echo 	"input_lra" : "5.50",
  >&2 echo 	"input_thresh" : "-29.00",
  >&2 echo 	"target_offset" : "4.50"
  >&2 echo }
  exit /b 0
)
if not "%%OUT%%"=="" (
  copy /y "%s" "%%OUT%%" >nul
  echo out_time_us=1000000
  echo progress=end
)
exit /b 0
`, logPath, mp4Fixture)
		if err := os.WriteFile(ffmpegExe, []byte(script), 0o755); err != nil {
			t.Fatal(err)
		}
		return ffmpegExe, logPath
	}

	ffmpegExe = filepath.Join(dir, "ffmpeg")
	script := fmt.Sprintf(`#!/bin/sh
out=""
for a in "$@"; do
  out="$a"
done
printf '%%s\n' "$*" >> "%s"
case "$*" in
  *-encoders*)
    printf ' V..... h264_nvenc           NVIDIA NVENC H.264 encoder\n'
    printf ' V..... libx264              libx264 H.264\n'
    exit 0
    ;;
esac
if [ "${FAKE_FAIL_NVENC:-}" = "1" ]; then
  case "$*" in
    *h264_nvenc*)
      echo "No NVENC capable devices found" >&2
      exit 1
      ;;
  esac
fi
case "$*" in
  *print_format=json*)
    printf '{\n\t"input_i" : "-18.50",\n\t"input_tp" : "-2.00",\n\t"input_lra" : "5.50",\n\t"input_thresh" : "-29.00",\n\t"target_offset" : "4.50"\n}\n' >&2
    exit 0
    ;;
esac
cp "%s" "$out"
printf 'out_time_us=1000000\nprogress=end\n'
`, logPath, mp4Fixture)
	if err := os.WriteFile(ffmpegExe, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	return ffmpegExe, logPath
}

func TestExportNode_FakeFFmpeg_FallbackLoudnormMultiWindowAndErrors(t *testing.T) {
	tmp := t.TempDir()
	wsDir := filepath.Join(tmp, "ws")
	outDir := filepath.Join(wsDir, "exports")
	_ = os.MkdirAll(outDir, 0o755)
	ffmpegExe, logPath := writeFakeExportFFmpegTool(t, filepath.Join(tmp, "bin"))

	node := NewExportNode(Options{
		Binaries:     &stubExportBinaries{ffmpegPath: ffmpegExe},
		WorkspaceDir: wsDir,
		Logger:       slog.New(slog.DiscardHandler),
	})

	// 1. Error paths: empty project_json, empty timeline, missing media file, FileGuard rejection.
	if _, err := node.Run(context.Background(), json.RawMessage(`{"project_json":""}`)); err == nil {
		t.Fatal("expected error for empty project_json")
	}
	emptyDocJSON, _ := json.Marshal(domaineditor.NewEmptyDocument(1280, 720, 30))
	if inEmpty, _ := json.Marshal(contracts.EditorExportInput{ProjectJSON: string(emptyDocJSON), OutputDir: outDir}); true {
		if _, err := node.Run(context.Background(), inEmpty); !apperr.IsCode(err, apperr.CodeValidation) {
			t.Fatalf("expected CodeValidation for empty timeline, got %v", err)
		}
	}
	missDoc := domaineditor.NewEmptyDocument(1280, 720, 30)
	missDoc.Tracks[0].Clips = []domaineditor.Clip{{ID: "c1", Kind: domaineditor.ClipVideo, MediaPath: filepath.Join(wsDir, "missing.mp4"), StartMs: 0, DurationMs: 1000}}
	missDocJSON, _ := json.Marshal(missDoc)
	inMiss, _ := json.Marshal(contracts.EditorExportInput{ProjectJSON: string(missDocJSON), OutputDir: outDir})
	if _, err := node.Run(context.Background(), inMiss); !apperr.IsCode(err, apperr.CodeValidation) {
		t.Fatalf("expected CodeValidation for missing referenced media file, got %v", err)
	}

	// Solid doc setup for guard, HW fallback + 2-pass loudnorm, and multi-window concat.
	solidDoc := domaineditor.NewEmptyDocument(1280, 720, 30)
	solidDoc.Tracks[0].Clips = []domaineditor.Clip{{ID: "s1", Kind: domaineditor.ClipSolid, Name: "S1", StartMs: 0, DurationMs: 1500, SolidColor: "#112233"}}
	solidJSON, _ := json.Marshal(solidDoc)

	denyCtx := engine.WithFileGuard(context.Background(), func(path string, write bool) error {
		if write && strings.Contains(filepath.ToSlash(path), "denied.mp4") {
			return apperr.New(apperr.CodeUnauthorized, "export denied")
		}
		return nil
	})
	inDeny, _ := json.Marshal(contracts.EditorExportInput{ProjectJSON: string(solidJSON), OutputDir: outDir, OutputName: "denied.mp4"})
	if _, err := node.Run(denyCtx, inDeny); !apperr.IsCode(err, apperr.CodeUnauthorized) {
		t.Fatalf("expected CodeUnauthorized when FileGuard rejects OutPath, got %v", err)
	}

	// 2. HW encoder failure (h264_nvenc) automatically falls back to libx264 + 2-pass loudnorm.
	t.Setenv("FAKE_FAIL_NVENC", "1")
	_ = os.Remove(logPath)
	inFallback, _ := json.Marshal(contracts.EditorExportInput{
		ProjectJSON:    string(solidJSON),
		OutputDir:      outDir,
		OutputName:     "fallback_norm.mp4",
		Encoder:        "auto",
		LoudnessTarget: string(domaineditor.LoudnessYouTube),
	})
	outAny, err := node.Run(context.Background(), inFallback)
	if err != nil {
		t.Fatalf("HW fallback + 2-pass loudnorm export failed: %v", err)
	}
	out := outAny.(contracts.EditorExportOutput)
	if out.EncoderUsed != "libx264" || out.FileSizeBytes <= 0 {
		t.Fatalf("expected libx264 fallback output with bytes > 0, got %+v", out)
	}
	logRaw, _ := os.ReadFile(logPath)
	logStr := string(logRaw)
	if runtime.GOOS == "windows" {
		last := -1
		for _, id := range []string{"h264_nvenc", "h264_qsv", "h264_amf", "libx264"} {
			idx := strings.Index(logStr, id)
			if idx <= last {
				t.Errorf("missing or misordered %s in %s", id, logStr)
			}
			last = idx
		}
	}
	if !strings.Contains(logStr, "h264_nvenc") || !strings.Contains(logStr, "libx264") || !strings.Contains(logStr, "print_format=json") || !strings.Contains(logStr, "measured_I=-18.50") {
		t.Fatalf("expected nvenc failure, libx264 retry, and 2-pass loudnorm in ffmpeg log:\n%s", logStr)
	}

	// 3. Batched multi-window concat (>24 clips) invokes -f concat -safe 0.
	t.Setenv("FAKE_FAIL_NVENC", "")
	_ = os.Remove(logPath)
	vidSrc := filepath.Join(wsDir, "src.mp4")
	_ = os.WriteFile(vidSrc, []byte("vid"), 0o644)
	batchDoc := domaineditor.NewEmptyDocument(1280, 720, 30)
	for i := 0; i < 26; i++ {
		batchDoc.Tracks[0].Clips = append(batchDoc.Tracks[0].Clips, domaineditor.Clip{
			ID: fmt.Sprintf("v%02d", i), TrackID: "v1", Kind: domaineditor.ClipVideo, MediaPath: vidSrc,
			StartMs: int64(i * 500), DurationMs: 500, SourceDurMs: 5000,
		})
	}
	batchJSON, _ := json.Marshal(batchDoc)
	inBatch, _ := json.Marshal(contracts.EditorExportInput{
		ProjectJSON: string(batchJSON),
		OutputDir:   outDir,
		OutputName:  "multi_window.mp4",
		Encoder:     "libx264",
	})
	batchAny, err := node.Run(context.Background(), inBatch)
	if err != nil {
		t.Fatalf("batched multi-window export failed: %v", err)
	}
	if batchAny.(contracts.EditorExportOutput).FileSizeBytes <= 0 {
		t.Fatalf("expected non-zero batched output file")
	}
	concatLog, _ := os.ReadFile(logPath)
	if !strings.Contains(string(concatLog), "-f concat -safe 0") {
		t.Fatalf("expected multi-window concat invocation in ffmpeg log:\n%s", string(concatLog))
	}
}

func runRealFFmpegFixture(t *testing.T, ffmpegExe string, args ...string) {
	t.Helper()
	cmd := exec.Command(ffmpegExe, args...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("ffmpeg %v failed: %v\n%s", args, err, string(out))
	}
}

func TestExportNode_LiveFFmpeg_Phase23Matrix(t *testing.T) {
	ffmpegExe, _, okFF := lookup.First(lookup.Candidate[string]{Source: "path", Find: lookup.OnPath("ffmpeg")})
	ffprobeExe, _, okFP := lookup.First(lookup.Candidate[string]{Source: "path", Find: lookup.OnPath("ffprobe")})
	if !okFF || !okFP {
		t.Skip("ffmpeg/ffprobe not installed on PATH; skipping Phase 2/3 live FFmpeg matrix")
	}

	tmp := t.TempDir()
	mediaDir := filepath.Join(tmp, "media")
	lutDir := filepath.Join(mediaDir, "O'Brien LUTs")
	outDir := filepath.Join(tmp, "exports")
	for _, d := range []string{mediaDir, lutDir, outDir} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}

	clipA := filepath.Join(mediaDir, "clip_a.mp4")
	clipB := filepath.Join(mediaDir, "clip_b.mp4")
	overlayPNG := filepath.Join(mediaDir, "overlay.png")
	musicWAV := filepath.Join(mediaDir, "music.wav")
	voiceWAV := filepath.Join(mediaDir, "voice.wav")
	beatWAV := filepath.Join(mediaDir, "beat_120.wav")
	lutPath := filepath.Join(lutDir, "test_O'Brien.cube")

	runRealFFmpegFixture(t, ffmpegExe, "-y", "-f", "lavfi", "-i", "testsrc2=size=320x180:rate=24:duration=2.5", "-f", "lavfi", "-i", "sine=frequency=330:sample_rate=48000:duration=2.5", "-c:v", "libx264", "-pix_fmt", "yuv420p", "-c:a", "aac", "-shortest", clipA)
	runRealFFmpegFixture(t, ffmpegExe, "-y", "-f", "lavfi", "-i", "smptebars=size=320x180:rate=24:duration=3.0", "-f", "lavfi", "-i", "sine=frequency=520:sample_rate=48000:duration=3.0", "-c:v", "libx264", "-pix_fmt", "yuv420p", "-c:a", "aac", "-shortest", clipB)
	runRealFFmpegFixture(t, ffmpegExe, "-y", "-f", "lavfi", "-i", "color=c=red@0.6:size=320x180:duration=0.1", "-vf", "format=rgba", "-frames:v", "1", overlayPNG)
	runRealFFmpegFixture(t, ffmpegExe, "-y", "-f", "lavfi", "-i", "sine=frequency=440:sample_rate=48000:duration=4.0", musicWAV)
	runRealFFmpegFixture(t, ffmpegExe, "-y", "-f", "lavfi", "-i", "sine=frequency=880:sample_rate=48000:duration=1.0", voiceWAV)
	runRealFFmpegFixture(t, ffmpegExe, "-y", "-f", "lavfi", "-i", "sine=frequency=1000:sample_rate=22050:duration=0.05,apad=pad_dur=0.45", "-af", "aloop=loop=7:size=11025", "-t", "4.0", beatWAV)

	lutBody := "TITLE \"O'Brien\"\nLUT_3D_SIZE 2\n" +
		"0.0 0.0 0.0\n1.0 0.0 0.0\n0.0 1.0 0.0\n1.0 1.0 0.0\n" +
		"0.0 0.0 1.0\n1.0 0.0 1.0\n0.0 1.0 1.0\n1.0 1.0 1.0\n"
	if err := os.WriteFile(lutPath, []byte(lutBody), 0o644); err != nil {
		t.Fatal(err)
	}

	node := NewExportNode(Options{
		WorkspaceDir: tmp,
		MediaDir:     mediaDir,
		Logger:       slog.New(slog.NewTextHandler(io.Discard, nil)),
	})

	for _, format := range []contracts.EditorExportFormat{contracts.EditorFormatMP4H264, contracts.EditorFormatWebMVP9, contracts.EditorFormatAudioMP3, contracts.EditorFormatAudioWAV} {
		t.Run("EmbeddedTone_"+string(format), func(t *testing.T) {
			doc := domaineditor.NewEmptyDocument(320, 180, 24)
			doc.MediaBin = []domaineditor.MediaItem{{ID: "m", Name: "tone", Kind: domaineditor.ClipVideo, MediaPath: clipA, HasAudio: true, DurationMs: 2500}}
			doc.Tracks = []domaineditor.Track{{ID: "v", Kind: domaineditor.TrackVideo, Clips: []domaineditor.Clip{{ID: "clip", TrackID: "v", Kind: domaineditor.ClipVideo, MediaID: "m", MediaPath: clipA, DurationMs: 1200, SourceDurMs: 2500}}}}
			raw, err := json.Marshal(doc)
			if err != nil {
				t.Fatal(err)
			}
			input, err := json.Marshal(contracts.EditorExportInput{ProjectJSON: string(raw), OutputDir: outDir, OutputName: "tone_" + string(format), Format: string(format), Quality: "fast"})
			if err != nil {
				t.Fatal(err)
			}
			res, err := node.Run(t.Context(), input)
			if err != nil {
				t.Fatal(err)
			}
			pcm, err := exec.CommandContext(t.Context(), ffmpegExe, "-v", "error", "-i", res.(contracts.EditorExportOutput).OutputPath, "-vn", "-ac", "1", "-ar", "8000", "-f", "s16le", "-").Output()
			if err != nil || len(pcm) < 16000 {
				t.Fatalf("decode: %v, %d bytes", err, len(pcm))
			}
			var x, y float64
			for i := range 8000 {
				s := float64(int16(uint16(pcm[2*i]) | uint16(pcm[2*i+1])<<8))
				a := 2 * math.Pi * 330 * float64(i) / 8000
				x += s * math.Cos(a)
				y += s * math.Sin(a)
			}
			level := math.Hypot(x, y) / 4000
			t.Logf("330 Hz amplitude %.1f", level)
			if level < 2000 || level > 6000 {
				t.Fatalf("missing or doubled tone: %.1f", level)
			}
		})
	}

	t.Run("FullVisualMotionASSReframe", func(t *testing.T) {
		doc := domaineditor.NewEmptyDocument(320, 180, 24)
		doc.Tracks = []domaineditor.Track{
			{
				ID:   "v1",
				Kind: domaineditor.TrackVideo,
				Clips: []domaineditor.Clip{
					{
						ID: "va", TrackID: "v1", Kind: domaineditor.ClipVideo, MediaPath: clipA,
						StartMs: 0, DurationMs: 1400, SourceDurMs: 2500,
						Grade: &domaineditor.ColorGrade{
							LookID: "cinematic", LUTPath: lutPath, LUTIntensity: ptrFloat64Exp(0.6),
							Exposure: 0.15, Contrast: 0.1, Saturation: 0.1,
						},
						Transform: &domaineditor.ClipTransform{
							CropLeft: 0.05, Rotation: 10,
							ZoomMove: &domaineditor.ZoomMove{Enabled: true, StartScale: 0.85, EndScale: 1.15, StartX: -0.1, EndX: 0.1},
						},
					},
					{
						ID: "vb", TrackID: "v1", Kind: domaineditor.ClipVideo, MediaPath: clipB,
						StartMs: 1400, DurationMs: 1200, SourceDurMs: 3000,
						SpeedRamp: &domaineditor.SpeedRamp{
							Ease:   "smooth",
							Points: []domaineditor.SpeedRampPoint{{TimeRatio: 0, Speed: 0.75}, {TimeRatio: 1, Speed: 1.5}},
						},
						FadeOutMs:    250,
						FadeOutCurve: domaineditor.FadeEaseOut,
						TransitionIn: &domaineditor.ClipTransition{Kind: domaineditor.TransitionDissolve, DurationMs: 400},
					},
					{
						ID: "vs", TrackID: "v1", Kind: domaineditor.ClipSolid, SolidColor: "#1E293B",
						StartMs: 2600, DurationMs: 600,
					},
				},
			},
			{
				ID:   "v2",
				Kind: domaineditor.TrackVideo,
				Clips: []domaineditor.Clip{
					{
						ID: "ov", TrackID: "v2", Kind: domaineditor.ClipImage, MediaPath: overlayPNG,
						StartMs: 200, DurationMs: 1000, Opacity: ptrFloat64Exp(0.7),
						Grade: &domaineditor.ColorGrade{LookID: "warm"},
					},
					{
						ID: "tx", TrackID: "v2", Kind: domaineditor.ClipText,
						StartMs: 1200, DurationMs: 1000, FadeInMs: 200, FadeOutMs: 200,
						TextStyle: &domaineditor.TextStyle{
							Text: "Live Matrix {safe}", FontFamily: "Arial", FontSize: 36, Color: "#FFFFFF", PosX: ptrFloat64Exp(0.5), PosY: ptrFloat64Exp(0.25),
						},
					},
				},
			},
			{
				ID:   "a1",
				Kind: domaineditor.TrackAudio,
				Clips: []domaineditor.Clip{
					{ID: "aa", TrackID: "a1", Kind: domaineditor.ClipAudio, MediaPath: clipA, StartMs: 0, DurationMs: 1400, SourceDurMs: 2500},
					{ID: "ab", TrackID: "a1", Kind: domaineditor.ClipAudio, MediaPath: clipB, StartMs: 1400, DurationMs: 1200, SourceDurMs: 3000,
						SpeedRamp: &domaineditor.SpeedRamp{Ease: "linear", Points: []domaineditor.SpeedRampPoint{{TimeRatio: 0, Speed: 0.75}, {TimeRatio: 1, Speed: 1.5}}}},
				},
			},
		}
		doc.Captions = &domaineditor.CaptionTrack{
			Enabled: true,
			Blocks: []domaineditor.CaptionBlock{{
				ID: "cap1", StartMs: 300, EndMs: 1800, Text: "Hello live world",
				Words: []domaineditor.CaptionWord{
					{Text: "Hello", StartMs: 300, EndMs: 700},
					{Text: "live", StartMs: 900, EndMs: 1300},
					{Text: "world", StartMs: 1350, EndMs: 1800},
				},
			}},
		}
		rawDoc, _ := json.Marshal(doc)
		inJSON, _ := json.Marshal(contracts.EditorExportInput{
			ProjectJSON: string(rawDoc),
			OutputDir:   outDir,
			OutputName:  "phase2_visual.mp4",
			Encoder:     "libx264",
			Quality:     "fast",
			AspectRatio: "9:16",
			ReframeX:    ptrFloat64Exp(0),
			ReframeY:    ptrFloat64Exp(0),
		})
		resAny, err := node.Run(context.Background(), inJSON)
		if err != nil {
			t.Fatalf("live Phase23 visual export failed: %v", err)
		}
		out := resAny.(contracts.EditorExportOutput)
		if out.FileSizeBytes <= 0 || out.Height <= out.Width {
			t.Fatalf("expected portrait non-empty MP4, got %+v", out)
		}
		probe, pErr := mediautil.ProbeFile(context.Background(), ffprobeExe, out.OutputPath)
		if pErr != nil || !probe.Probed || !probe.HasAudio || probe.Height != 1920 || probe.Width != 1080 {
			t.Fatalf("ffprobe mismatch on visual output: err=%v probe=%+v", pErr, probe)
		}
	})

	t.Run("AudioDuckingAnd2PassLoudnorm", func(t *testing.T) {
		doc := domaineditor.NewEmptyDocument(320, 180, 24)
		doc.Tracks = []domaineditor.Track{
			{
				ID:   "v1",
				Kind: domaineditor.TrackVideo,
				Clips: []domaineditor.Clip{
					{ID: "vs", TrackID: "v1", Kind: domaineditor.ClipSolid, SolidColor: "#0F172A", StartMs: 0, DurationMs: 4000},
				},
			},
			{
				ID:   "a1",
				Kind: domaineditor.TrackAudio,
				Clips: []domaineditor.Clip{
					{ID: "vo", TrackID: "a1", Kind: domaineditor.ClipAudio, MediaPath: voiceWAV, StartMs: 0, DurationMs: 1000, SourceDurMs: 1000},
				},
			},
			{
				ID:   "a2",
				Kind: domaineditor.TrackAudio, DuckUnderTrackID: "a1", DuckDB: -12,
				Clips: []domaineditor.Clip{
					{ID: "bg", TrackID: "a2", Kind: domaineditor.ClipAudio, MediaPath: musicWAV, StartMs: 0, DurationMs: 4000, SourceDurMs: 4000},
				},
			},
		}
		rawDoc, _ := json.Marshal(doc)
		inJSON, _ := json.Marshal(contracts.EditorExportInput{
			ProjectJSON:    string(rawDoc),
			OutputDir:      outDir,
			OutputName:     "duck_loudnorm.mp4",
			Encoder:        "libx264",
			Quality:        "fast",
			LoudnessTarget: string(domaineditor.LoudnessYouTube),
		})
		resAny, err := node.Run(context.Background(), inJSON)
		if err != nil {
			t.Fatalf("live ducking+loudnorm export failed: %v", err)
		}
		out := resAny.(contracts.EditorExportOutput)
		probe, pErr := mediautil.ProbeFile(context.Background(), ffprobeExe, out.OutputPath)
		if pErr != nil || !probe.Probed || !probe.HasAudio || probe.DurationSec < 3.8 {
			t.Fatalf("expected >=3.8s audio after ducking+2pass loudnorm (must not truncate at 1s), got err=%v probe=%+v", pErr, probe)
		}
	})

	t.Run("LiveBeatDSPAndEbur128", func(t *testing.T) {
		beats, err := DetectBeatsFFmpeg(context.Background(), ffmpegExe, beatWAV)
		if err != nil {
			t.Fatalf("DetectBeatsFFmpeg failed: %v", err)
		}
		if beats.BPM < 60 || beats.BPM > 200 || len(beats.BeatsMs) < 3 {
			t.Fatalf("unexpected live beat detection output: %+v", beats)
		}
		lufs, err := MeasureClipLoudnessLUFS(context.Background(), ffmpegExe, voiceWAV, 0, 1000)
		if err != nil {
			t.Fatalf("MeasureClipLoudnessLUFS failed: %v", err)
		}
		if math.IsNaN(lufs) || math.IsInf(lufs, 0) || lufs > 0 || lufs < -60 {
			t.Fatalf("unexpected live LUFS measurement: %v", lufs)
		}
	})

	t.Run("MultiFormatAudioOnlyAndUpscale", func(t *testing.T) {
		doc := domaineditor.NewEmptyDocument(320, 180, 24)
		doc.Tracks = []domaineditor.Track{
			{
				ID: "v1", Kind: domaineditor.TrackVideo,
				Clips: []domaineditor.Clip{
					{ID: "va", TrackID: "v1", Kind: domaineditor.ClipVideo, MediaPath: clipA, StartMs: 0, DurationMs: 1000, SourceDurMs: 2500},
				},
			},
			{
				ID: "a1", Kind: domaineditor.TrackAudio,
				Clips: []domaineditor.Clip{
					{ID: "aa", TrackID: "a1", Kind: domaineditor.ClipAudio, MediaPath: clipA, StartMs: 0, DurationMs: 1000, SourceDurMs: 2500},
				},
			},
		}
		rawDoc, _ := json.Marshal(doc)

		// 1) Audio-only MP3 + WAV
		mp3In, _ := json.Marshal(contracts.EditorExportInput{
			ProjectJSON: string(rawDoc),
			OutputDir:   outDir,
			OutputName:  "audio_mix.mp4",
			Format:      string(contracts.EditorFormatAudioMP3),
			Quality:     "fast",
		})
		mp3Any, err := node.Run(context.Background(), mp3In)
		if err != nil {
			t.Fatalf("audio_mp3 export failed: %v", err)
		}
		mp3Out := mp3Any.(contracts.EditorExportOutput)
		if !strings.HasSuffix(mp3Out.OutputPath, ".mp3") || mp3Out.Width != 0 || mp3Out.FileSizeBytes <= 0 {
			t.Fatalf("unexpected audio_mp3 export result: %+v", mp3Out)
		}

		wavIn, _ := json.Marshal(contracts.EditorExportInput{
			ProjectJSON: string(rawDoc),
			OutputDir:   outDir,
			OutputName:  "audio_mix",
			Format:      string(contracts.EditorFormatAudioWAV),
		})
		wavAny, err := node.Run(context.Background(), wavIn)
		if err != nil {
			t.Fatalf("audio_wav export failed: %v", err)
		}
		wavOut := wavAny.(contracts.EditorExportOutput)
		if !strings.HasSuffix(wavOut.OutputPath, ".wav") || wavOut.FileSizeBytes <= 0 {
			t.Fatalf("unexpected audio_wav export result: %+v", wavOut)
		}

		// 2) Upscale 320x180 -> 1080p (1920x1080) with Lanczos + unsharp
		upIn, _ := json.Marshal(contracts.EditorExportInput{
			ProjectJSON: string(rawDoc),
			OutputDir:   outDir,
			OutputName:  "upscaled.mp4",
			Format:      string(contracts.EditorFormatMP4H264),
			Upscale:     string(contracts.EditorUpscale1080p),
			Encoder:     "libx264",
			Quality:     "fast",
		})
		upAny, err := node.Run(context.Background(), upIn)
		if err != nil {
			t.Fatalf("upscale 1080p export failed: %v", err)
		}
		upOut := upAny.(contracts.EditorExportOutput)
		if upOut.Width != 1920 || upOut.Height != 1080 {
			t.Fatalf("expected upscaled 1920x1080 output, got %dx%d", upOut.Width, upOut.Height)
		}
		probeUp, pErr := mediautil.ProbeFile(context.Background(), ffprobeExe, upOut.OutputPath)
		if pErr != nil || probeUp.Width != 1920 || probeUp.Height != 1080 {
			t.Fatalf("ffprobe mismatch on upscaled output: err=%v probe=%+v", pErr, probeUp)
		}

		// 3) WebM VP9 & MOV ProRes format exports
		for _, tc := range []struct {
			format contracts.EditorExportFormat
			ext    string
			name   string
		}{
			{contracts.EditorFormatWebMVP9, ".webm", "out.webm"},
			{contracts.EditorFormatMOVProRes, ".mov", "out.mov"},
		} {
			fmtIn, _ := json.Marshal(contracts.EditorExportInput{
				ProjectJSON: string(rawDoc),
				OutputDir:   outDir,
				OutputName:  tc.name,
				Format:      string(tc.format),
				Quality:     "fast",
			})
			resAny, err := node.Run(context.Background(), fmtIn)
			if err != nil {
				t.Fatalf("format %s export failed: %v", tc.format, err)
			}
			fOut := resAny.(contracts.EditorExportOutput)
			if !strings.HasSuffix(fOut.OutputPath, tc.ext) || fOut.FileSizeBytes <= 0 {
				t.Fatalf("unexpected %s export output: %+v", tc.format, fOut)
			}
		}
	})
}

func TestExportKeyframes_ExpressionsASSAndWindowSlice(t *testing.T) {
	// 1. buildKeyframeExpr across empty, single, deduped, and all easing curves without single quotes.
	if got := buildKeyframeExpr(domaineditor.KeyframeTrack{}, 1.25); got != "1.250000" {
		t.Fatalf("empty track expr = %q, want 1.250000", got)
	}
	single := domaineditor.KeyframeTrack{
		Property: domaineditor.KeyframeScale,
		Points:   []domaineditor.KeyframePoint{{TimeMs: 500, Value: 1.75}},
	}
	if got := buildKeyframeExpr(single, 1.0); got != "1.750000" {
		t.Fatalf("single point expr = %q, want 1.750000", got)
	}
	multi := domaineditor.KeyframeTrack{
		Property: domaineditor.KeyframeScale,
		Points: []domaineditor.KeyframePoint{
			{TimeMs: 2000, Value: 2.0, Easing: domaineditor.EaseInOut},
			{TimeMs: 0, Value: 0.5, Easing: domaineditor.EaseHold},
			{TimeMs: 1000, Value: 1.0, Easing: domaineditor.EaseIn},
			{TimeMs: 1000, Value: 1.2, Easing: domaineditor.EaseOut}, // dedup last-write-wins
			{TimeMs: 3000, Value: 0.8},
		},
	}
	expr := buildKeyframeExpr(multi, 1.0)
	if strings.Contains(expr, "'") {
		t.Fatalf("keyframe expression must not contain single quotes: %s", expr)
	}
	for _, want := range []string{"if(lte(t,0.0000),0.500000,", "if(lt(t,1.0000),0.500000,", "1-pow(1-", "pow(((t-2.0000)/1.0000),2)"} {
		if !strings.Contains(expr, want) {
			t.Fatalf("multi-easing expr missing %q: %s", want, expr)
		}
	}

	// 2. buildTransformFilterSteps must NOT early-return when cl.Transform == nil and transform keyframes exist.
	zeroOp := 0.0
	vidWithKF := domaineditor.Clip{
		ID: "kf-v", TrackID: "v1", Kind: domaineditor.ClipVideo, MediaPath: "a.mp4",
		StartMs: 0, DurationMs: 2000, Opacity: &zeroOp,
		Keyframes: []domaineditor.KeyframeTrack{
			{Property: domaineditor.KeyframeScale, Points: []domaineditor.KeyframePoint{{TimeMs: 0, Value: 0.6}, {TimeMs: 2000, Value: 1.4, Easing: domaineditor.EaseInOut}}},
			{Property: domaineditor.KeyframePosX, Points: []domaineditor.KeyframePoint{{TimeMs: 0, Value: -0.5}, {TimeMs: 2000, Value: 0.5}}},
			{Property: domaineditor.KeyframeRotation, Points: []domaineditor.KeyframePoint{{TimeMs: 0, Value: 0}, {TimeMs: 2000, Value: 45}}},
			{Property: domaineditor.KeyframeOpacity, Points: []domaineditor.KeyframePoint{{TimeMs: 0, Value: 0.2}, {TimeMs: 2000, Value: 1.0}}},
		},
	}
	audWithKF := domaineditor.Clip{
		ID: "kf-a", TrackID: "a1", Kind: domaineditor.ClipAudio, MediaPath: "a.wav",
		StartMs: 0, DurationMs: 2000, GainDB: domaineditor.MinGainDB,
		Keyframes: []domaineditor.KeyframeTrack{
			{Property: domaineditor.KeyframeGainDB, Points: []domaineditor.KeyframePoint{{TimeMs: 0, Value: -24}, {TimeMs: 2000, Value: 0}}},
		},
	}
	txtWithKF := domaineditor.Clip{
		ID: "kf-t", TrackID: "v1", Kind: domaineditor.ClipText,
		StartMs: 0, DurationMs: 1000, Opacity: &zeroOp,
		TextStyle: &domaineditor.TextStyle{Text: "Anim", FontSize: 40, Color: "#FFFFFF"},
		Keyframes: []domaineditor.KeyframeTrack{
			{Property: domaineditor.KeyframePosX, Points: []domaineditor.KeyframePoint{{TimeMs: 0, Value: 0.2, Easing: domaineditor.EaseInOut}, {TimeMs: 1000, Value: 0.8}}},
			{Property: domaineditor.KeyframePosY, Points: []domaineditor.KeyframePoint{{TimeMs: 0, Value: 0.3, Easing: domaineditor.EaseHold}, {TimeMs: 500, Value: 0.7}}},
			{Property: domaineditor.KeyframeOpacity, Points: []domaineditor.KeyframePoint{{TimeMs: 0, Value: 0.0, Easing: domaineditor.EaseLinear}, {TimeMs: 1000, Value: 1.0}}},
		},
	}

	plan := buildWindowPlan(timedWindow{
		StartMs: 0, EndMs: 2000,
		Tracks: []domaineditor.Track{
			{ID: "v1", Kind: domaineditor.TrackVideo, Clips: []domaineditor.Clip{vidWithKF, txtWithKF}},
			{ID: "a1", Kind: domaineditor.TrackAudio, Clips: []domaineditor.Clip{audWithKF}},
		},
	}, exportSettings{Width: 1920, Height: 1080, FPS: 30}, "subs.ass", config.StudioConfig{})

	for _, want := range []string{
		"rotate='(",
		"ow='ceil(hypot(iw,ih)/2)*2'",
		"eval=frame:flags=lanczos",
		"overlay=x='(W-w)/2+",
		"geq=r='r(X,Y)':g='g(X,Y)':b='b(X,Y)':a='alpha(X,Y)*clip(",
		"if(lte(T,0.0000),0.200000,",
		"volume='if(lte((0.0000)+(",
		"-60.0),0,pow(10,clip((0.0000)+(",
		":eval=frame",
	} {
		if !strings.Contains(plan.FilterScript, want) {
			t.Fatalf("keyframe filter script missing %q:\n%s", want, plan.FilterScript)
		}
	}
	if strings.Contains(plan.FilterScript, "anullsrc=") {
		t.Fatalf("expected audio clip with GainDB=MinGainDB and KeyframeGainDB NOT to be skipped:\n%s", plan.FilterScript)
	}
	if !strings.Contains(plan.ASSContent, `\an5\move(`) || !strings.Contains(plan.ASSContent, `\alpha&HFF&\t(\alpha&H`) {
		t.Fatalf("expected ASS \\move and \\alpha\\t tags for animated text clip:\n%s", plan.ASSContent)
	}
	if strings.Count(plan.ASSContent, "Dialogue: 0,") < 8 {
		t.Fatalf("expected 100ms sliced ASS dialogues for non-linear text keyframes, got:\n%s", plan.ASSContent)
	}

	// 3. cloneClipDeep + sliceTracksWindow shift keyframes cleanly.
	cloned := cloneClipDeep(vidWithKF)
	cloned.Keyframes[0].Points[0].Value = 99
	if vidWithKF.Keyframes[0].Points[0].Value == 99 {
		t.Fatalf("cloneClipDeep shared Keyframes slice with source clip")
	}
	sliced := sliceTracksWindow([]domaineditor.Track{{ID: "v1", Kind: domaineditor.TrackVideo, Clips: []domaineditor.Clip{vidWithKF}}}, 500, 1500)
	sPts := sliced[0].Clips[0].Keyframes[0].Points
	if len(sPts) < 2 || sPts[0].TimeMs != 0 || sPts[len(sPts)-1].TimeMs != 1000 {
		t.Fatalf("expected shifted keyframe points in [0..1000], got %+v", sPts)
	}
}

func TestExportNode_KeyframesVideoAudioText(t *testing.T) {
	ffmpegExe, _, okFF := lookup.First(lookup.Candidate[string]{Source: "path", Find: lookup.OnPath("ffmpeg")})
	ffprobeExe, _, okFP := lookup.First(lookup.Candidate[string]{Source: "path", Find: lookup.OnPath("ffprobe")})
	if !okFF || !okFP {
		t.Skip("ffmpeg/ffprobe not installed on PATH; skipping live keyframe FFmpeg test")
	}

	tmp := t.TempDir()
	mediaDir := filepath.Join(tmp, "media")
	outDir := filepath.Join(tmp, "exports")
	for _, d := range []string{mediaDir, outDir} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}

	srcVideo := filepath.Join(mediaDir, "kf_src.mp4")
	runRealFFmpegFixture(t, ffmpegExe,
		"-y", "-f", "lavfi", "-i", "testsrc2=size=320x180:rate=24:duration=2.5",
		"-f", "lavfi", "-i", "sine=frequency=440:sample_rate=48000:duration=2.5",
		"-c:v", "libx264", "-pix_fmt", "yuv420p", "-c:a", "aac", "-shortest", srcVideo,
	)

	zeroOp := 0.0
	doc := domaineditor.NewEmptyDocument(320, 180, 24)
	doc.Tracks = []domaineditor.Track{
		{
			ID:   "v1",
			Kind: domaineditor.TrackVideo,
			Clips: []domaineditor.Clip{
				{
					ID: "v-kf", TrackID: "v1", Kind: domaineditor.ClipVideo, MediaPath: srcVideo,
					StartMs: 0, DurationMs: 2000, SourceDurMs: 2500, Opacity: &zeroOp,
					Keyframes: []domaineditor.KeyframeTrack{
						{Property: domaineditor.KeyframePosX, Points: []domaineditor.KeyframePoint{{TimeMs: 0, Value: -0.25, Easing: domaineditor.EaseOut}, {TimeMs: 2000, Value: 0.25}}},
						{Property: domaineditor.KeyframePosY, Points: []domaineditor.KeyframePoint{{TimeMs: 0, Value: -0.15, Easing: domaineditor.EaseIn}, {TimeMs: 2000, Value: 0.15}}},
						{Property: domaineditor.KeyframeScale, Points: []domaineditor.KeyframePoint{{TimeMs: 0, Value: 0.6, Easing: domaineditor.EaseInOut}, {TimeMs: 1000, Value: 1.5, Easing: domaineditor.EaseLinear}, {TimeMs: 2000, Value: 0.9}}},
						{Property: domaineditor.KeyframeRotation, Points: []domaineditor.KeyframePoint{{TimeMs: 0, Value: -20}, {TimeMs: 2000, Value: 35}}},
						{Property: domaineditor.KeyframeOpacity, Points: []domaineditor.KeyframePoint{{TimeMs: 0, Value: 0.25, Easing: domaineditor.EaseLinear}, {TimeMs: 1000, Value: 1.0, Easing: domaineditor.EaseHold}, {TimeMs: 2000, Value: 0.6}}},
					},
				},
			},
		},
		{
			ID:   "v2",
			Kind: domaineditor.TrackVideo,
			Clips: []domaineditor.Clip{
				{
					ID: "t-kf", TrackID: "v2", Kind: domaineditor.ClipText,
					StartMs: 100, DurationMs: 1800, Opacity: &zeroOp, FadeInMs: 200, FadeOutMs: 200,
					TextStyle: &domaineditor.TextStyle{
						Text: "Keyframe Live", FontFamily: "Arial", FontSize: 36, Color: "#FFFFFF", BgColor: "#000000",
					},
					Keyframes: []domaineditor.KeyframeTrack{
						{Property: domaineditor.KeyframePosX, Points: []domaineditor.KeyframePoint{{TimeMs: 0, Value: 0.2, Easing: domaineditor.EaseInOut}, {TimeMs: 1800, Value: 0.8}}},
						{Property: domaineditor.KeyframePosY, Points: []domaineditor.KeyframePoint{{TimeMs: 0, Value: 0.25, Easing: domaineditor.EaseOut}, {TimeMs: 1800, Value: 0.75}}},
						{Property: domaineditor.KeyframeOpacity, Points: []domaineditor.KeyframePoint{{TimeMs: 0, Value: 0.1, Easing: domaineditor.EaseLinear}, {TimeMs: 900, Value: 1.0}, {TimeMs: 1800, Value: 0.3}}},
					},
				},
			},
		},
		{
			ID:   "a1",
			Kind: domaineditor.TrackAudio,
			Clips: []domaineditor.Clip{
				{
					ID: "a-kf", TrackID: "a1", Kind: domaineditor.ClipAudio, MediaPath: srcVideo,
					StartMs: 0, DurationMs: 2000, SourceDurMs: 2500, GainDB: domaineditor.MinGainDB,
					Keyframes: []domaineditor.KeyframeTrack{
						{Property: domaineditor.KeyframeGainDB, Points: []domaineditor.KeyframePoint{
							{TimeMs: 0, Value: -30, Easing: domaineditor.EaseIn},
							{TimeMs: 1000, Value: 0, Easing: domaineditor.EaseOut},
							{TimeMs: 2000, Value: -12},
						}},
					},
				},
			},
		},
	}

	rawDoc, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	inJSON, err := json.Marshal(contracts.EditorExportInput{
		ProjectJSON: string(rawDoc),
		OutputDir:   outDir,
		OutputName:  "keyframes_live.mp4",
		Encoder:     "libx264",
		Quality:     "fast",
	})
	if err != nil {
		t.Fatal(err)
	}

	out, err := runExport(context.Background(), Options{
		WorkspaceDir: tmp,
		MediaDir:     mediaDir,
		Logger:       slog.New(slog.NewTextHandler(io.Discard, nil)),
	}, func() contracts.EditorExportInput {
		var parsed contracts.EditorExportInput
		_ = json.Unmarshal(inJSON, &parsed)
		return parsed
	}())
	if err != nil {
		t.Fatalf("live keyframe export failed: %v", err)
	}
	if out.FileSizeBytes <= 0 || out.Width != 320 || out.Height != 180 {
		t.Fatalf("unexpected keyframe export output: %+v", out)
	}
	probe, pErr := mediautil.ProbeFile(context.Background(), ffprobeExe, out.OutputPath)
	if pErr != nil || !probe.Probed || !probe.HasAudio || probe.Width != 320 || probe.Height != 180 || probe.DurationSec < 1.8 {
		t.Fatalf("ffprobe mismatch on keyframe export output: err=%v probe=%+v", pErr, probe)
	}
}

func TestRealFilterPathsAndSource(t *testing.T) {
	if err := (contracts.EditorExportPayload{ProjectID: "test", AspectRatio: "source"}).Validate(); err != nil {
		t.Error(err)
	}
	base := t.TempDir()
	settings, err := resolveExportSettings(context.Background(), Options{WorkspaceDir: base}, contracts.EditorExportInput{ProjectJSON: "{}", OutputDir: "exports", OutputName: "test.mp4", AspectRatio: "source"}, domaineditor.NewEmptyDocument(320, 180, 30), 1000, domaineditor.DefaultMaxDim)
	if err != nil || settings.Width != 320 || settings.Height != 180 || settings.NeedsReframe {
		t.Fatalf("source %+v %v", settings, err)
	}
	script := buildASSScript([]domaineditor.Clip{{Kind: domaineditor.ClipText, DurationMs: 1000, TextStyle: &domaineditor.TextStyle{Text: "Xin chào", FontFamily: "Arial", FontSize: 32, Color: "#FFFFFF"}}}, 320, 180)
	cube := "LUT_3D_SIZE 2\n0 0 0\n1 0 0\n0 1 0\n1 1 0\n0 0 1\n1 0 1\n0 1 1\n1 1 1\n"
	hash := func(filter string) string {
		b, e := exec.Command("ffmpeg", "-v", "error", "-f", "lavfi", "-i", "color=s=320x180", "-vf", filter, "-frames:v", "1", "-f", "md5", "-").CombinedOutput()
		if e != nil {
			t.Fatalf("%v %s", e, b)
		}
		return string(b)
	}
	plain := hash("null")
	var ref string
	for _, name := range []string{"normal", "Thử nghiệm", "O'Brien, [1];a=b"} {
		dir := filepath.Join(base, name)
		if e := os.Mkdir(dir, 0700); e != nil {
			t.Fatal(e)
		}
		ass, lut := filepath.Join(dir, "text.ass"), filepath.Join(dir, "test.cube")
		for path, s := range map[string]string{ass: script, lut: cube} {
			if e := os.WriteFile(path, []byte(s), 0600); e != nil {
				t.Fatal(e)
			}
		}
		got := hash(fmt.Sprintf("lut3d=file='%s',ass='%s',format=yuv420p", escapeFFmpegFilterPath(lut), escapeFFmpegFilterPath(ass)))
		if got == plain || ref != "" && got != ref {
			t.Errorf("%s %s vs %s", name, got, ref)
		}
		ref = got
		t.Log(name, got)
	}
}

func TestEncoderFailedProbeRetries(t *testing.T) {
	for _, cancelled := range []bool{true, false} {
		exe, _ := writeFakeExportFFmpegTool(t, t.TempDir())
		ctx, cancel := context.WithCancel(context.Background())
		if cancelled {
			cancel()
		}
		DetectEncodersWithTimeout(ctx, exe, 1)
		cancel()
		id, _ := ResolveEncoder("auto", DetectEncoders(context.Background(), exe))
		if id != "h264_nvenc" {
			t.Errorf("cancelled=%v retry got %s", cancelled, id)
		}
	}
}

func TestEncoderCancelStopsFallback(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	calls := 0
	_, err := tryExportEncoders(ctx, []string{"h264_nvenc", "h264_qsv", "libx264"}, func(string) error {
		calls++
		cancel()
		return fmt.Errorf("stopped")
	})
	if err != context.Canceled || calls != 1 {
		t.Fatalf("calls %d err %v", calls, err)
	}
}

func TestTransitionPixels(t *testing.T) {
	for _, dur := range []int64{400, 40} {
		clips := []domaineditor.Clip{
			{Kind: domaineditor.ClipSolid, DurationMs: 400, SolidColor: "#ff0000", TransitionIn: &domaineditor.ClipTransition{Kind: domaineditor.TransitionDipBlack, DurationMs: 160}},
			{Kind: domaineditor.ClipSolid, StartMs: 400, DurationMs: dur, SolidColor: "#0000ff", Transform: &domaineditor.ClipTransform{Scale: 1, PosX: 1}, TransitionIn: &domaineditor.ClipTransition{Kind: domaineditor.TransitionDissolve, DurationMs: 160}},
		}
		plan := buildWindowPlan(timedWindow{EndMs: 400 + dur, Tracks: []domaineditor.Track{{Kind: domaineditor.TrackVideo, Clips: clips}}}, exportSettings{Width: 160, Height: 90, FPS: 25}, "", config.StudioConfig{})
		file := filepath.Join(t.TempDir(), "frames.rgb")
		args := []string{"-v", "error", "-filter_complex", plan.FilterScript, "-map", "[vout]", "-pix_fmt", "rgb24", "-f", "rawvideo", file}
		if strings.Contains(plan.FilterScript, "[aout]") {
			args = append(args, "-map", "[aout]", "-t", "0.8", "-f", "null", "-")
		}
		if b, e := exec.Command("ffmpeg", args...).CombinedOutput(); e != nil {
			t.Fatalf("%v %s", e, b)
		}
		b, e := os.ReadFile(file)
		if e != nil || len(b) != 160*90*3*int((400+dur)/40) {
			t.Fatalf("duration %d bytes %d %v", dur, len(b), e)
		}
		pixel := func(n, x int) []byte { i := (n*160*90 + 45*160 + x) * 3; return b[i : i+3] }
		if pixel(0, 120)[0] > 20 || pixel(8, 120)[0] < 200 {
			t.Errorf("fade %v %v", pixel(0, 120), pixel(8, 120))
		}
		if dur == 400 {
			if pixel(10, 120)[0] < 200 || pixel(12, 120)[0] < 60 || pixel(12, 120)[2] < 60 || pixel(19, 120)[2] < 200 || pixel(19, 20)[2] > 20 {
				t.Errorf("transition %v %v %v left %v", pixel(10, 120), pixel(12, 120), pixel(19, 120), pixel(19, 20))
			}
		} else if pixel(10, 120)[2] < 200 {
			t.Errorf("single frame %v", pixel(10, 120))
		}
	}
}
func TestShortRamp(t *testing.T) {
	cl := domaineditor.Clip{Kind: domaineditor.ClipVideo, MediaPath: "a.mp4", DurationMs: 40, SpeedRamp: &domaineditor.SpeedRamp{Points: []domaineditor.SpeedRampPoint{{TimeRatio: 0, Speed: 1}, {TimeRatio: 1, Speed: 1}}}}
	p := buildWindowPlan(timedWindow{EndMs: 40, Tracks: []domaineditor.Track{{Kind: domaineditor.TrackVideo, Clips: []domaineditor.Clip{cl}}}}, exportSettings{Width: 160, Height: 90, FPS: 25}, "", config.StudioConfig{})
	if strings.Count(p.FilterScript, "[0:v]trim") != 1 {
		t.Fatal("expected one temporal slice")
	}
}

func TestFreezePixels(t *testing.T) {
	cl := domaineditor.Clip{Freeze: true, SourceStartMs: 200, DurationMs: 400}
	filter := strings.Join(buildClipVideoSpeedSteps("held", 0, cl, 25), ";")
	b, e := exec.Command("ffmpeg", "-v", "error", "-f", "lavfi", "-i", "testsrc2=s=160x90:r=25:d=2", "-filter_complex", filter, "-map", "[held]", "-f", "framemd5", "-").CombinedOutput()
	if e != nil {
		t.Fatalf("%v %s", e, b)
	}
	hashes := map[string]int{}
	for _, line := range strings.Split(string(b), "\n") {
		if strings.HasPrefix(line, "0,") {
			hashes[strings.TrimSpace(line[strings.LastIndex(line, ",")+1:])]++
		}
	}
	if len(hashes) != 1 {
		t.Fatalf("freeze frames %v", hashes)
	}
	for _, n := range hashes {
		if n != 10 {
			t.Fatalf("expected 10 held frames got %d", n)
		}
	}
}
func TestCommitKeepsDestination(t *testing.T) {
	dir := t.TempDir()
	out := filepath.Join(dir, "out.mp4")
	part := filepath.Join(dir, "part.mp4")
	if e := os.WriteFile(out, []byte("original"), 0600); e != nil {
		t.Fatal(e)
	}
	if e := commitExportFile(part, out, true); e == nil {
		t.Fatal("missing input")
	}
	got, e := os.ReadFile(out)
	if e != nil || string(got) != "original" {
		t.Error("lost destination", e)
	}
	if e = os.WriteFile(part, []byte("replacement"), 0600); e != nil {
		t.Fatal(e)
	}
	if e = commitExportFile(part, out, false); e == nil {
		t.Error("overwrote concurrent output")
	}
}
