package editor

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"app/internal/apperr"
	"app/internal/contracts"
	domaineditor "app/internal/domain/editor"
	"app/internal/engine"
	"app/internal/security"
)

type phase23WorkflowStub struct {
	fn func(ctx context.Context, nodeType string, input json.RawMessage) (any, error)
}

func (w *phase23WorkflowStub) RunNode(ctx context.Context, nodeType string, input json.RawMessage) (any, error) {
	return w.fn(ctx, nodeType, input)
}

func TestService_ImportLUT_ValidationFileGuardAndSignedURL(t *testing.T) {
	tmp := t.TempDir()
	signer := security.NewTicketSigner([]byte("secret-lut-test"))
	svc := newTestEditorService(t, tmp, signer, nil, nil)
	defer svc.Close()

	snap, err := svc.CreateProject(context.Background(), CreateProjectParams{Title: "LUT Proj"})
	if err != nil {
		t.Fatal(err)
	}

	cubePath := filepath.Join(tmp, "teal_orange.cube")
	cubeText := "TITLE \"Teal & Orange\"\nLUT_3D_SIZE 2\n" +
		"0.0 0.0 0.0\n1.0 0.0 0.0\n0.0 1.0 0.0\n1.0 1.0 0.0\n" +
		"0.0 0.0 1.0\n1.0 0.0 1.0\n0.0 1.0 1.0\n1.0 1.0 1.0\n"
	if err := os.WriteFile(cubePath, []byte(cubeText), 0o644); err != nil {
		t.Fatal(err)
	}

	// FileGuard rejection in server mode for untrusted path.
	guarded := engine.WithFileGuard(context.Background(), func(string, bool) error {
		return apperr.New(apperr.CodeUnauthorized, "untrusted LUT")
	})
	if _, err := svc.ImportLUT(guarded, snap.Record.ID, cubePath); !apperr.IsCode(err, apperr.CodeUnauthorized) {
		t.Fatalf("expected FileGuard rejection, got %v", err)
	}

	// Valid import copies to cache/luts and signs a resolvable cache URL.
	res, err := svc.ImportLUT(context.Background(), snap.Record.ID, cubePath)
	if err != nil {
		t.Fatalf("ImportLUT: %v", err)
	}
	if res.Title != "Teal & Orange" || res.Size != 2 {
		t.Fatalf("unexpected LUT meta: %+v", res)
	}
	if !strings.Contains(filepath.ToSlash(res.LUTPath), "/cache/luts/") {
		t.Fatalf("expected cached path under cache/luts, got %q", res.LUTPath)
	}
	if !strings.Contains(res.SignedURL, "kind=luts") {
		t.Fatalf("expected kind=luts signed URL, got %q", res.SignedURL)
	}

	// Idempotent re-sign on already-cached LUT path.
	res2, err := svc.ImportLUT(context.Background(), snap.Record.ID, res.LUTPath)
	if err != nil {
		t.Fatalf("idempotent ImportLUT: %v", err)
	}
	if res2.LUTPath != res.LUTPath || res2.Size != 2 {
		t.Fatalf("idempotent mismatch: %+v", res2)
	}

	// Reject malformed LUT row count.
	badPath := filepath.Join(tmp, "bad.cube")
	_ = os.WriteFile(badPath, []byte("LUT_3D_SIZE 2\n0 0 0\n"), 0o644)
	if _, err := svc.ImportLUT(context.Background(), snap.Record.ID, badPath); !apperr.IsCode(err, apperr.CodeValidation) {
		t.Fatalf("expected validation error for bad .cube count, got %v", err)
	}
}

func TestService_AnalyzeSearchAutoLevelAndCutToBeat(t *testing.T) {
	tmp := t.TempDir()
	signer := security.NewTicketSigner([]byte("secret-phase23"))
	svc := newTestEditorService(t, tmp, signer, nil, nil)
	defer svc.Close()

	vidPath := filepath.Join(tmp, "broll.mp4")
	audPath := filepath.Join(tmp, "music.wav")
	_ = os.WriteFile(vidPath, []byte("video"), 0o644)
	_ = os.WriteFile(audPath, []byte("audio"), 0o644)

	svc.workflow = &phase23WorkflowStub{
		fn: func(_ context.Context, nodeType string, raw json.RawMessage) (any, error) {
			if nodeType != contracts.NodeTypeEditorAnalyze {
				t.Fatalf("unexpected node %q", nodeType)
			}
			var in contracts.EditorAnalyzeInput
			if err := json.Unmarshal(raw, &in); err != nil {
				t.Fatal(err)
			}
			switch in.Mode {
			case "beats":
				return contracts.EditorAnalyzeOutput{
					Mode: "beats",
					Beats: &domaineditor.MediaBeatsAnalysis{
						BPM:        120,
						Confidence: 0.9,
						DurationMs: 4000,
						BeatsMs:    []int64{500, 1000, 1500, 2000, 2500, 3000},
						BarsMs:     []int64{500, 2500},
					},
				}, nil
			case "transcript":
				return contracts.EditorAnalyzeOutput{
					Mode: "transcript",
					Transcript: &domaineditor.MediaTranscriptAnalysis{
						Language: "en",
						Engine:   "provider:openai",
						Text:     "Neon skyline at midnight.",
						Blocks: []domaineditor.CaptionBlock{
							{
								StartMs: 200,
								EndMs:   1800,
								Text:    "Neon skyline at midnight.",
								Words: []domaineditor.CaptionWord{
									{Text: "Neon", StartMs: 200, EndMs: 600},
									{Text: "skyline", StartMs: 600, EndMs: 1100},
									{Text: "at", StartMs: 1100, EndMs: 1300},
									{Text: "midnight.", StartMs: 1300, EndMs: 1800},
								},
							},
						},
					},
				}, nil
			case "scene_tags":
				return contracts.EditorAnalyzeOutput{
					Mode:      "scene_tags",
					SceneTags: []string{"cyberpunk", "rooftop"},
					Notes:     "Wide drone pull-back.",
				}, nil
			case "auto_level":
				lufs := -20.0
				return contracts.EditorAnalyzeOutput{
					Mode:           "auto_level",
					IntegratedLUFS: &lufs,
				}, nil
			default:
				t.Fatalf("unexpected analyze mode %q", in.Mode)
				return nil, nil
			}
		},
	}

	snap, err := svc.CreateProject(context.Background(), CreateProjectParams{Title: "Phase 2/3"})
	if err != nil {
		t.Fatal(err)
	}
	imp, added, err := svc.ImportMedia(context.Background(), ImportMediaParams{
		ProjectID: snap.Record.ID,
		Paths:     []string{vidPath, audPath},
	})
	if err != nil || len(added) != 2 {
		t.Fatalf("ImportMedia failed: err=%v added=%d", err, len(added))
	}
	vidItem, audItem := added[0], added[1]
	if vidItem.MediaPath != vidPath {
		vidItem, audItem = added[1], added[0]
	}

	// Place video [0..4000] on v1 and audio [0..4000] on a1.
	snap, err = svc.ApplyOperations(context.Background(), ApplyOpsParams{
		ProjectID: snap.Record.ID,
		Ops: []domaineditor.EditOp{
			{
				Op:            domaineditor.OpAddClip,
				TargetTrackID: "v1",
				Clip: &domaineditor.Clip{
					ID: "vclip1", Kind: domaineditor.ClipVideo, MediaID: vidItem.ID, MediaPath: vidPath,
					Name: "B-Roll", StartMs: 0, DurationMs: 4000, SourceDurMs: 4000,
				},
			},
			{
				Op:            domaineditor.OpAddClip,
				TargetTrackID: "a1",
				Clip: &domaineditor.Clip{
					ID: "aclip1", Kind: domaineditor.ClipAudio, MediaID: audItem.ID, MediaPath: audPath,
					Name: "Music", StartMs: 0, DurationMs: 4000, SourceDurMs: 4000,
				},
			},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	_ = imp

	// 1) Beat detection + apply markers.
	beatRes, err := svc.AnalyzeMedia(context.Background(), contracts.EditorAnalyzeMediaPayload{
		ProjectID: snap.Record.ID, MediaID: audItem.ID, Mode: "beats", ApplyMarkers: true,
	})
	if err != nil {
		t.Fatalf("AnalyzeMedia beats: %v", err)
	}
	if beatRes.Snapshot.CacheURLs[audItem.ID].BeatsURL == "" || len(beatRes.Snapshot.Document.Markers) != 6 {
		t.Fatalf("expected signed BeatsURL & 6 markers, urls=%+v markers=%d", beatRes.Snapshot.CacheURLs[audItem.ID], len(beatRes.Snapshot.Document.Markers))
	}

	// 2) Transcript STT + auto-captions.
	trRes, err := svc.AnalyzeMedia(context.Background(), contracts.EditorAnalyzeMediaPayload{
		ProjectID: snap.Record.ID, MediaID: vidItem.ID, Mode: "transcript", ApplyCaptions: true,
	})
	if err != nil {
		t.Fatalf("AnalyzeMedia transcript: %v", err)
	}
	if trRes.Snapshot.CacheURLs[vidItem.ID].TranscriptURL == "" || trRes.Snapshot.Document.Captions == nil || len(trRes.Snapshot.Document.Captions.Blocks) != 1 {
		t.Fatalf("expected signed TranscriptURL & 1 caption block, got %+v", trRes.Snapshot.Document.Captions)
	}

	// 3) Scene tags & auto notes + GetProjectAnalysis + SearchProjectMedia.
	if _, err := svc.AnalyzeMedia(context.Background(), contracts.EditorAnalyzeMediaPayload{
		ProjectID: snap.Record.ID, MediaID: vidItem.ID, Mode: "scene_tags",
	}); err != nil {
		t.Fatalf("AnalyzeMedia scene_tags: %v", err)
	}
	ga, err := svc.GetProjectAnalysis(context.Background(), snap.Record.ID, "")
	if err != nil || len(ga.Entries) != 2 {
		t.Fatalf("GetProjectAnalysis expected 2 entries, err=%v got=%+v", err, ga)
	}
	searchRes, err := svc.SearchProjectMedia(context.Background(), snap.Record.ID, "skyline")
	if err != nil || len(searchRes.Hits) != 1 || len(searchRes.Hits[0].TranscriptMatches) != 1 {
		t.Fatalf("SearchProjectMedia transcript hit expected, err=%v got=%+v", err, searchRes)
	}
	searchTags, err := svc.SearchProjectMedia(context.Background(), snap.Record.ID, "cyberpunk")
	if err != nil || len(searchTags.Hits) != 1 || searchTags.Hits[0].MediaID != vidItem.ID {
		t.Fatalf("SearchProjectMedia tag hit expected, err=%v got=%+v", err, searchTags)
	}

	// 4) Auto-Level (+6 dB toward -14 LUFS) + Undo restores 0 dB.
	lvlRes, err := svc.AutoLevelClips(context.Background(), contracts.EditorAutoLevelPayload{
		ProjectID: snap.Record.ID, ClipIDs: []string{"aclip1"}, TargetLUFS: -14,
	})
	if err != nil || len(lvlRes.Results) != 1 || lvlRes.Results[0].AppliedGainDB != 6 {
		t.Fatalf("AutoLevelClips expected +6dB, err=%v got=%+v", err, lvlRes.Results)
	}
	afterUndoLvl, err := svc.Undo(context.Background(), snap.Record.ID, domaineditor.OriginUser)
	aclipAfter, ok := findDocClipByID(afterUndoLvl.Document, "aclip1")
	if err != nil || !ok || aclipAfter.GainDB != 0 {
		t.Fatalf("Undo auto_level failed: err=%v ok=%v gain=%v", err, ok, aclipAfter.GainDB)
	}

	// 5) Cut-to-Beat single long clip -> splits at beats every 2 beats (500, 1500, 2500 => 4 clips), undoable in 1 step!
	cutSnap, err := svc.CutToBeat(context.Background(), contracts.EditorCutToBeatPayload{
		ProjectID: snap.Record.ID, AudioMediaID: audItem.ID, TargetTrackID: "v1", EveryNBeats: 2,
	})
	if err != nil {
		t.Fatalf("CutToBeat single clip split: %v", err)
	}
	if len(cutSnap.Document.Tracks[0].Clips) != 4 {
		t.Fatalf("expected vclip1 split into 4 beat-synced clips, got %d", len(cutSnap.Document.Tracks[0].Clips))
	}

	// 6) Cut-to-Beat multiple clips -> aligns start/duration to consecutive beats & undo restores split!
	alignedSnap, err := svc.CutToBeat(context.Background(), contracts.EditorCutToBeatPayload{
		ProjectID: snap.Record.ID, AudioMediaID: audItem.ID, TargetTrackID: "v1", EveryNBeats: 1,
	})
	if err != nil {
		t.Fatalf("CutToBeat multi-clip align: %v", err)
	}
	if alignedSnap.Document.Tracks[0].Clips[0].StartMs != 500 || alignedSnap.Document.Tracks[0].Clips[0].DurationMs != 500 {
		t.Fatalf("expected first aligned clip [500..1000], got %+v", alignedSnap.Document.Tracks[0].Clips[0])
	}
	reverted, err := svc.Undo(context.Background(), snap.Record.ID, domaineditor.OriginUser)
	if err != nil || reverted.Document.Tracks[0].Clips[0].StartMs != 0 {
		t.Fatalf("expected 1-step undo to revert cut_to_beat alignment, err=%v got=%+v", err, reverted.Document.Tracks[0].Clips[0])
	}
}

func TestService_AutoLevelClipsWithOrigin_SpeedDurationTrackGainAndCAS(t *testing.T) {
	tmp := t.TempDir()
	wsDir := filepath.Join(tmp, "workspace")
	clipsDir := filepath.Join(wsDir, "clips")
	if err := os.MkdirAll(clipsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	audFile := filepath.Join(clipsDir, "dialogue.wav")
	if err := os.WriteFile(audFile, []byte("audio"), 0o644); err != nil {
		t.Fatal(err)
	}

	signer := security.NewTicketSigner([]byte("secret-autolevel-cas"))
	svc := newTestEditorService(t, tmp, signer, nil, nil)
	defer svc.Close()
	svc.SetWorkspaceDir(wsDir)
	svc.SetFileGuard(func(path string, _ bool) error {
		if !filepath.IsAbs(path) {
			t.Fatalf("expected anchored absolute path in FileGuard, got %q", path)
		}
		return nil
	})

	snap, err := svc.CreateProject(context.Background(), CreateProjectParams{Title: "AutoLevel Speed & Gain"})
	if err != nil {
		t.Fatal(err)
	}

	speed := 2.0
	trackGain := -3.0
	snap, err = svc.ApplyOperations(context.Background(), ApplyOpsParams{
		ProjectID:        snap.Record.ID,
		ExpectedRevision: snap.Document.Revision,
		Ops: []domaineditor.EditOp{
			{
				Op:          domaineditor.OpUpdateTrack,
				TrackID:     "a1",
				TrackGainDB: &trackGain,
			},
			{
				Op:            domaineditor.OpAddClip,
				TargetTrackID: "a1",
				Clip: &domaineditor.Clip{
					ID:            "aclip_fast",
					Kind:          domaineditor.ClipAudio,
					MediaPath:     filepath.ToSlash(filepath.Join("clips", "dialogue.wav")),
					Name:          "Fast Dialogue",
					StartMs:       0,
					DurationMs:    1500,
					SourceStartMs: 500,
					SourceDurMs:   5000,
					Speed:         &speed,
				},
			},
		},
	})
	if err != nil {
		t.Fatalf("ApplyOperations setup: %v", err)
	}

	var capturedIn contracts.EditorAnalyzeInput
	var bumpRevisionMidRun bool
	svc.workflow = &phase23WorkflowStub{
		fn: func(ctx context.Context, nodeType string, raw json.RawMessage) (any, error) {
			if nodeType != contracts.NodeTypeEditorAnalyze {
				t.Fatalf("unexpected node %q", nodeType)
			}
			if err := json.Unmarshal(raw, &capturedIn); err != nil {
				t.Fatal(err)
			}
			if bumpRevisionMidRun {
				if _, aErr := svc.ApplyOperations(ctx, ApplyOpsParams{
					ProjectID: snap.Record.ID,
					Ops: []domaineditor.EditOp{{
						Op: domaineditor.OpAddTrack, TrackKind: domaineditor.TrackAudio,
					}},
				}); aErr != nil {
					t.Fatalf("concurrent ApplyOperations failed: %v", aErr)
				}
			}
			lufs := -20.0
			return contracts.EditorAnalyzeOutput{
				Mode:           "auto_level",
				IntegratedLUFS: &lufs,
			}, nil
		},
	}

	res, err := svc.AutoLevelClipsWithOrigin(context.Background(), contracts.EditorAutoLevelPayload{
		ProjectID:  snap.Record.ID,
		ClipIDs:    []string{"aclip_fast"},
		TargetLUFS: -14.0,
	}, domaineditor.OriginAgent)
	if err != nil {
		t.Fatalf("AutoLevelClipsWithOrigin failed: %v", err)
	}
	if capturedIn.MediaPath != audFile {
		t.Fatalf("expected anchored MediaPath %q, got %q", audFile, capturedIn.MediaPath)
	}
	if capturedIn.SrcStartMs != 500 || capturedIn.DurationMs != 3000 {
		t.Fatalf("expected speed-adjusted DurationMs=3000 (1500*2.0) from SrcStartMs=500, got start=%d dur=%d", capturedIn.SrcStartMs, capturedIn.DurationMs)
	}
	// Expected AppliedGainDB = targetLUFS (-14) - measured (-20) - trackGainDB (-3) = +9.0 dB.
	if len(res.Results) != 1 || res.Results[0].AppliedGainDB != 9.0 {
		t.Fatalf("expected AppliedGainDB=9.0 after subtracting track GainDB=-3.0, got %+v", res.Results)
	}

	// Concurrent document revision change while workflow runs must trigger CAS conflict.
	bumpRevisionMidRun = true
	if _, err := svc.AutoLevelClipsWithOrigin(context.Background(), contracts.EditorAutoLevelPayload{
		ProjectID:  snap.Record.ID,
		ClipIDs:    []string{"aclip_fast"},
		TargetLUFS: -14.0,
	}, domaineditor.OriginUser); !apperr.IsCode(err, apperr.CodeConflict) {
		t.Fatalf("expected CodeConflict on stale revision during AutoLevelClipsWithOrigin, got %v", err)
	}
}

func TestService_ImportLUT_DomainMinMaxAndAnchoredPath(t *testing.T) {
	tmp := t.TempDir()
	wsDir := filepath.Join(tmp, "workspace")
	lutDir := filepath.Join(wsDir, "luts")
	if err := os.MkdirAll(lutDir, 0o755); err != nil {
		t.Fatal(err)
	}

	signer := security.NewTicketSigner([]byte("secret-lut-domain"))
	svc := newTestEditorService(t, tmp, signer, nil, nil)
	defer svc.Close()
	svc.SetWorkspaceDir(wsDir)
	var checked []string
	svc.SetFileGuard(func(path string, _ bool) error {
		checked = append(checked, path)
		if !filepath.IsAbs(path) {
			t.Fatalf("FileGuard saw unanchored relative path %q", path)
		}
		return nil
	})

	snap, err := svc.CreateProject(context.Background(), CreateProjectParams{Title: "LUT Domain"})
	if err != nil {
		t.Fatal(err)
	}

	// 3-token DOMAIN_MIN must be rejected (requires 4 tokens: DOMAIN_MIN r g b).
	badMinPath := filepath.Join(lutDir, "bad_min.cube")
	badMinText := "LUT_3D_SIZE 2\nDOMAIN_MIN 0.0 0.0\n" + strings.Repeat("0.5 0.5 0.5\n", 8)
	if err := os.WriteFile(badMinPath, []byte(badMinText), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.ImportLUT(context.Background(), snap.Record.ID, "luts/bad_min.cube"); !apperr.IsCode(err, apperr.CodeValidation) {
		t.Fatalf("expected validation error for 3-token DOMAIN_MIN, got %v", err)
	}

	// Non-finite DOMAIN_MAX must be rejected.
	badMaxPath := filepath.Join(lutDir, "bad_max.cube")
	badMaxText := "LUT_3D_SIZE 2\nDOMAIN_MAX 1.0 NaN 1.0\n" + strings.Repeat("0.5 0.5 0.5\n", 8)
	if err := os.WriteFile(badMaxPath, []byte(badMaxText), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.ImportLUT(context.Background(), snap.Record.ID, badMaxPath); !apperr.IsCode(err, apperr.CodeValidation) {
		t.Fatalf("expected validation error for NaN DOMAIN_MAX, got %v", err)
	}

	// Valid 4-token DOMAIN_MIN & DOMAIN_MAX loaded from relative path anchored against WorkspaceDir.
	goodPath := filepath.Join(lutDir, "Warm Cinematic!!.cube")
	goodText := "TITLE \"Warm\"\nLUT_3D_SIZE 2\nDOMAIN_MIN 0.0 0.0 0.0\nDOMAIN_MAX 1.0 1.0 1.0\n" +
		"0.0 0.0 0.0\n1.0 0.0 0.0\n0.0 1.0 0.0\n1.0 1.0 0.0\n" +
		"0.0 0.0 1.0\n1.0 0.0 1.0\n0.0 1.0 1.0\n1.0 1.0 1.0\n"
	if err := os.WriteFile(goodPath, []byte(goodText), 0o644); err != nil {
		t.Fatal(err)
	}
	checked = nil
	res, err := svc.ImportLUT(context.Background(), snap.Record.ID, "luts/Warm Cinematic!!.cube")
	if err != nil {
		t.Fatalf("ImportLUT valid relative path failed: %v", err)
	}
	if len(checked) == 0 || checked[0] != goodPath {
		t.Fatalf("expected anchored path %q checked by FileGuard first, got %v", goodPath, checked)
	}
	base := filepath.Base(res.LUTPath)
	if strings.Contains(base, " ") || strings.Contains(base, "!") || !strings.HasSuffix(base, ".cube") {
		t.Fatalf("expected sanitized LUT filename, got %q", base)
	}
}

func TestService_CutToBeatWithOrigin_MultiClipExpandingAndReversedStaging(t *testing.T) {
	tmp := t.TempDir()
	emitter := &concurrentEmitter{}
	svc := newTestEditorService(t, tmp, nil, nil, emitter)
	defer svc.Close()

	vid1 := filepath.Join(tmp, "shot1.mp4")
	vid2 := filepath.Join(tmp, "shot2.mp4")
	aud1 := filepath.Join(tmp, "beat_track.wav")
	_ = os.WriteFile(vid1, []byte("v1"), 0o644)
	_ = os.WriteFile(vid2, []byte("v2"), 0o644)
	_ = os.WriteFile(aud1, []byte("a1"), 0o644)

	svc.workflow = &phase23WorkflowStub{
		fn: func(_ context.Context, _ string, _ json.RawMessage) (any, error) {
			return contracts.EditorAnalyzeOutput{
				Mode: "beats",
				Beats: &domaineditor.MediaBeatsAnalysis{
					BPM:        120,
					Confidence: 0.92,
					DurationMs: 7000,
					BeatsMs:    []int64{0, 1500, 6000},
				},
			}, nil
		},
	}

	snap, err := svc.CreateProject(context.Background(), CreateProjectParams{Title: "CutToBeat Staging"})
	if err != nil {
		t.Fatal(err)
	}
	snap, items, err := svc.ImportMedia(context.Background(), ImportMediaParams{
		ProjectID: snap.Record.ID,
		Paths:     []string{vid1, vid2, aud1},
	})
	if err != nil || len(items) != 3 {
		t.Fatalf("ImportMedia: err=%v len=%d", err, len(items))
	}
	byPath := map[string]domaineditor.MediaItem{}
	for _, it := range items {
		byPath[it.MediaPath] = it
	}

	snap, err = svc.ApplyOperations(context.Background(), ApplyOpsParams{
		ProjectID:        snap.Record.ID,
		ExpectedRevision: snap.Document.Revision,
		Ops: []domaineditor.EditOp{
			{
				Op:            domaineditor.OpAddClip,
				TargetTrackID: "v1",
				Clip: &domaineditor.Clip{
					ID: "c-expand", Kind: domaineditor.ClipVideo, MediaID: byPath[vid1].ID, MediaPath: vid1,
					Name: "Expand", StartMs: 0, DurationMs: 1000, SourceStartMs: 0, SourceDurMs: 5000,
				},
			},
			{
				Op:            domaineditor.OpAddClip,
				TargetTrackID: "v1",
				Clip: &domaineditor.Clip{
					ID: "c-rev", Kind: domaineditor.ClipVideo, MediaID: byPath[vid2].ID, MediaPath: vid2,
					Name: "Reversed", StartMs: 1000, DurationMs: 1000, SourceStartMs: 2500, SourceDurMs: 5000, Reversed: true,
				},
			},
			{
				Op:            domaineditor.OpAddClip,
				TargetTrackID: "a1",
				Clip: &domaineditor.Clip{
					ID: "c-music", Kind: domaineditor.ClipAudio, MediaID: byPath[aud1].ID, MediaPath: aud1,
					Name: "Music", StartMs: 0, DurationMs: 7000, SourceDurMs: 7000,
				},
			},
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	if _, err := svc.AnalyzeMediaWithOrigin(context.Background(), contracts.EditorAnalyzeMediaPayload{
		ProjectID: snap.Record.ID,
		MediaID:   byPath[aud1].ID,
		Mode:      "beats",
	}, domaineditor.OriginAgent); err != nil {
		t.Fatalf("AnalyzeMediaWithOrigin beats: %v", err)
	}

	// c-expand grows from 1000ms -> 1500ms at [0..1500] right next to c-rev [1000..2000],
	// while c-rev is clamped by maxTimelineDurForSource to 3500ms (2500ms prior source + 1000ms) at [1500..5000].
	afterCut, err := svc.CutToBeatWithOrigin(context.Background(), contracts.EditorCutToBeatPayload{
		ProjectID:     snap.Record.ID,
		AudioMediaID:  byPath[aud1].ID,
		TargetTrackID: "v1",
		ClipIDs:       []string{"c-expand", "c-rev"},
	}, domaineditor.OriginAgent)
	if err != nil {
		t.Fatalf("CutToBeatWithOrigin multi-clip staging failed: %v", err)
	}
	v1Clips := afterCut.Document.Tracks[0].Clips
	if len(v1Clips) != 2 {
		t.Fatalf("expected 2 aligned clips, got %+v", v1Clips)
	}
	if v1Clips[0].StartMs != 0 || v1Clips[0].DurationMs != 1500 {
		t.Fatalf("expected c-expand aligned to [0..1500], got [%d..%d]", v1Clips[0].StartMs, v1Clips[0].StartMs+v1Clips[0].DurationMs)
	}
	if v1Clips[1].StartMs != 1500 || v1Clips[1].DurationMs > 3500 || v1Clips[1].DurationMs <= 1000 {
		t.Fatalf("expected c-rev aligned to 1500 with clamped expanded duration <= 3500, got [%d..%d]", v1Clips[1].StartMs, v1Clips[1].DurationMs)
	}
	notices := emitter.snapshotUpdated()
	if notices[len(notices)-1].Origin != domaineditor.OriginAgent || notices[len(notices)-1].Label != "cut_to_beat" {
		t.Fatalf("unexpected cut_to_beat notice: %+v", notices[len(notices)-1])
	}

	// Single Undo rolls back all staged ops atomically.
	undone, err := svc.UndoWithRevision(context.Background(), snap.Record.ID, afterCut.Document.Revision)
	if err != nil {
		t.Fatalf("Undo cut_to_beat failed: %v", err)
	}
	if undone.Document.Tracks[0].Clips[0].DurationMs != 1000 || undone.Document.Tracks[0].Clips[1].StartMs != 1000 {
		t.Fatalf("expected single Undo to restore original clips, got %+v", undone.Document.Tracks[0].Clips)
	}
}

func TestService_AnalyzeMediaWithOrigin_RetimedAndReversedTimelineMapping(t *testing.T) {
	tmp := t.TempDir()
	emitter := &concurrentEmitter{}
	svc := newTestEditorService(t, tmp, nil, nil, emitter)
	defer svc.Close()

	vid := filepath.Join(tmp, "dialogue_vid.mp4")
	_ = os.WriteFile(vid, []byte("vid"), 0o644)

	svc.workflow = &phase23WorkflowStub{
		fn: func(_ context.Context, _ string, raw json.RawMessage) (any, error) {
			var in contracts.EditorAnalyzeInput
			if err := json.Unmarshal(raw, &in); err != nil {
				t.Fatal(err)
			}
			switch in.Mode {
			case "beats":
				return contracts.EditorAnalyzeOutput{
					Mode: "beats",
					Beats: &domaineditor.MediaBeatsAnalysis{
						BPM:        120,
						Confidence: 0.9,
						DurationMs: 6000,
						BeatsMs:    []int64{2000, 4500},
					},
				}, nil
			case "transcript":
				return contracts.EditorAnalyzeOutput{
					Mode: "transcript",
					Transcript: &domaineditor.MediaTranscriptAnalysis{
						Language: "en",
						Engine:   "whisper_cpp",
						Text:     "Fast line Reverse line",
						Blocks: []domaineditor.CaptionBlock{
							{StartMs: 1500, EndMs: 3000, Text: "Fast line"},
							{StartMs: 4200, EndMs: 5200, Text: "Reverse line"},
						},
					},
				}, nil
			default:
				t.Fatalf("unexpected mode %q", in.Mode)
				return nil, nil
			}
		},
	}

	snap, err := svc.CreateProject(context.Background(), CreateProjectParams{Title: "Retimed Analyze"})
	if err != nil {
		t.Fatal(err)
	}
	snap, added, err := svc.ImportMedia(context.Background(), ImportMediaParams{ProjectID: snap.Record.ID, Paths: []string{vid}})
	if err != nil {
		t.Fatal(err)
	}
	mediaItem := added[0]

	// Clip 1: Speed=2.0 starting at timeline 500ms, source [1000..5000] (dur=2000ms).
	// Clip 2: Reversed starting at timeline 3000ms, source [4000..5500] (dur=1500ms).
	spd2 := 2.0
	snap, err = svc.ApplyOperations(context.Background(), ApplyOpsParams{
		ProjectID:        snap.Record.ID,
		ExpectedRevision: snap.Document.Revision,
		Ops: []domaineditor.EditOp{
			{
				Op:            domaineditor.OpAddClip,
				TargetTrackID: "v1",
				Clip: &domaineditor.Clip{
					ID: "c-fast", Kind: domaineditor.ClipVideo, MediaID: mediaItem.ID, MediaPath: vid,
					Name: "Fast", StartMs: 500, DurationMs: 2000, SourceStartMs: 1000, SourceDurMs: 6000, Speed: &spd2,
				},
			},
			{
				Op:            domaineditor.OpAddClip,
				TargetTrackID: "v1",
				Clip: &domaineditor.Clip{
					ID: "c-rev", Kind: domaineditor.ClipVideo, MediaID: mediaItem.ID, MediaPath: vid,
					Name: "Rev", StartMs: 3000, DurationMs: 1500, SourceStartMs: 4000, SourceDurMs: 6000, Reversed: true,
				},
			},
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	beatsRes, err := svc.AnalyzeMediaWithOrigin(context.Background(), contracts.EditorAnalyzeMediaPayload{
		ProjectID:    snap.Record.ID,
		MediaID:      mediaItem.ID,
		Mode:         "beats",
		ApplyMarkers: true,
	}, domaineditor.OriginAgent)
	if err != nil {
		t.Fatalf("AnalyzeMediaWithOrigin beats failed: %v", err)
	}
	// Beat 2000 -> retimed c-fast: 500 + (2000-1000)/2 = 1000ms; Beat 4500 -> reversed c-rev in [3000..4500].
	var sawRetimed, sawReversed bool
	for _, mk := range beatsRes.Snapshot.Document.Markers {
		if mk.TimeMs == 1000 {
			sawRetimed = true
		}
		if mk.TimeMs >= 3000 && mk.TimeMs <= 4500 {
			sawReversed = true
		}
	}
	if !sawRetimed || !sawReversed {
		t.Fatalf("expected beat markers mapped onto retimed (1000ms) and reversed [3000..4500], got %+v", beatsRes.Snapshot.Document.Markers)
	}

	txRes, err := svc.AnalyzeMediaWithOrigin(context.Background(), contracts.EditorAnalyzeMediaPayload{
		ProjectID:     snap.Record.ID,
		MediaID:       mediaItem.ID,
		Mode:          "transcript",
		ApplyCaptions: true,
	}, domaineditor.OriginAgent)
	if err != nil {
		t.Fatalf("AnalyzeMediaWithOrigin transcript failed: %v", err)
	}
	if txRes.Snapshot.Document.Captions == nil || len(txRes.Snapshot.Document.Captions.Blocks) < 2 {
		t.Fatalf("expected mapped captions on both retimed & reversed clips, got %+v", txRes.Snapshot.Document.Captions)
	}
	notices := emitter.snapshotUpdated()
	if notices[len(notices)-1].Origin != domaineditor.OriginAgent || notices[len(notices)-1].Label != "analyze_transcript" {
		t.Fatalf("unexpected origin/label on transcript notice: %+v", notices[len(notices)-1])
	}
}

func TestAnalysisDuringEdit(t *testing.T) {
	for _, remove := range []bool{false, true} {
		tmp := t.TempDir()
		svc := newTestEditorService(t, tmp, nil, nil, &concurrentEmitter{})
		defer svc.Close()
		ctx := context.Background()
		snap, err := svc.CreateProject(ctx, CreateProjectParams{Title: "Analysis concurrency"})
		if err != nil {
			t.Fatal(err)
		}
		path := filepath.Join(tmp, "source.mp4")
		if err = os.WriteFile(path, []byte("video"), 0600); err != nil {
			t.Fatal(err)
		}
		snap, items, err := svc.ImportMedia(ctx, ImportMediaParams{ProjectID: snap.Record.ID, Paths: []string{path}})
		if err != nil {
			t.Fatal(err)
		}
		id := items[0].ID
		calls := 0
		svc.workflow = &phase23WorkflowStub{fn: func(context.Context, string, json.RawMessage) (any, error) {
			calls++
			op := domaineditor.EditOp{Op: domaineditor.OpAddTrack, TrackKind: domaineditor.TrackVideo}
			if remove {
				op = domaineditor.EditOp{Op: domaineditor.OpRemoveMedia, MediaID: id}
			}
			if _, err := svc.ApplyOperations(ctx, ApplyOpsParams{ProjectID: snap.Record.ID, ExpectedRevision: snap.Document.Revision, Ops: []domaineditor.EditOp{op}}); err != nil {
				t.Fatal(err)
			}
			return contracts.EditorAnalyzeOutput{Mode: "transcript", Transcript: &domaineditor.MediaTranscriptAnalysis{Text: "hello", Blocks: []domaineditor.CaptionBlock{{StartMs: 0, EndMs: 1000, Text: "hello"}}}}, nil
		}}
		res, err := svc.AnalyzeMedia(ctx, contracts.EditorAnalyzeMediaPayload{ProjectID: snap.Record.ID, MediaID: id, Mode: "transcript", ApplyCaptions: true})
		if calls != 1 {
			t.Fatalf("workflow calls %d %v", calls, err)
		}
		if remove {
			if !apperr.IsCode(err, apperr.CodeConflict) {
				t.Errorf("expected conflict %v", err)
			}
			if _, e := os.Stat(filepath.Join(snap.Record.RootDir, "cache", string(CacheAnalysis), id+"_transcript.json")); !os.IsNotExist(e) {
				t.Errorf("wrote cache for removed item %v", e)
			}
		} else if err != nil || res.Transcript == nil {
			t.Errorf("unrelated edit lost analysis %v", err)
		}
	}
}
