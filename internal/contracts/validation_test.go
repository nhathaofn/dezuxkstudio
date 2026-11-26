package contracts

import (
	"encoding/json"
	"math"
	"strings"
	"testing"

	domaineditor "app/internal/domain/editor"
	"app/internal/domain/preferences"
)

func TestContractsActionsEventsUniqueAndValid(t *testing.T) {
	seenActions := make(map[string]struct{})
	for _, a := range Actions() {
		if !strings.Contains(a.Name, ":") {
			t.Fatalf("invalid action name %q", a.Name)
		}
		if _, dup := seenActions[a.Name]; dup {
			t.Fatalf("duplicate action %q", a.Name)
		}
		seenActions[a.Name] = struct{}{}
	}
	if len(ActionNames()) != len(Actions()) {
		t.Fatalf("ActionNames len mismatch")
	}

	seenEvents := make(map[string]struct{})
	for _, e := range Events() {
		if !strings.Contains(e.Name, ":") {
			t.Fatalf("invalid event name %q", e.Name)
		}
		if _, dup := seenEvents[e.Name]; dup {
			t.Fatalf("duplicate event %q", e.Name)
		}
		seenEvents[e.Name] = struct{}{}
	}
	if len(EventNames()) != len(Events()) {
		t.Fatalf("EventNames len mismatch")
	}
}

func TestPayloadValidationAndUnmarshalJSON(t *testing.T) {
	if err := (PreferencesPatch{}).Validate(); err == nil {
		t.Fatal("expected empty PreferencesPatch to fail validation")
	}
	theme := preferences.Theme("dark")
	if err := (PreferencesPatch{Theme: &theme}).Validate(); err != nil {
		t.Fatalf("valid PreferencesPatch rejected: %v", err)
	}

	if err := (MediaSignURLPayload{}).Validate(); err == nil {
		t.Fatal("expected empty MediaSignURLPayload to fail validation")
	}
	if err := (MediaSignURLPayload{AssetID: "a1", Purpose: "preview"}).Validate(); err != nil {
		t.Fatalf("valid MediaSignURLPayload rejected: %v", err)
	}

	if err := (StudioQueueEnqueuePayload{EpisodeID: "ep1", Stage: "unknown"}).Validate(); err == nil {
		t.Fatal("expected unsupported queue stage to fail validation")
	}
	if err := (StudioQueueEnqueuePayload{EpisodeID: "ep1", Stage: "lipsync"}).Validate(); err != nil {
		t.Fatalf("valid queue stage rejected: %v", err)
	}
	if err := (StudioQueueEnqueuePayload{EpisodeID: "ep1", Stage: "mask_edit"}).Validate(); err == nil {
		t.Fatal("expected mask_edit queue enqueue without mask to fail validation")
	}
	if err := (StudioQueueEnqueuePayload{EpisodeID: "ep1", Stage: "mask_edit", MaskPath: "mask.png"}).Validate(); err != nil {
		t.Fatalf("valid mask_edit queue enqueue rejected: %v", err)
	}
	if err := (StudioQueueEnqueuePayload{EpisodeID: "ep1", Stage: "generate_videos", TargetShotID: "s2"}).Validate(); err == nil {
		t.Fatal("expected target_shot_id on non-extract_frames stage to fail validation")
	}
	if err := (StudioShotDubMuxPayload{EpisodeID: "ep1", ShotID: "s1", OriginalVolume: -0.5}).Validate(); err == nil {
		t.Fatal("expected negative original_volume to fail validation")
	}
	if err := (StudioShotLipSyncPayload{EpisodeID: "ep1", ShotID: "s1", FaceIndex: -1}).Validate(); err == nil {
		t.Fatal("expected negative face_index to fail validation")
	}

	if err := (StudioPricingUpsertPayload{ProviderID: "p", ModelID: "m", Capability: "image", Unit: "unit", UnitPriceUSD: -1}).Validate(); err == nil {
		t.Fatal("expected negative pricing to fail validation")
	}

	// Custom UnmarshalJSON tolerates both snake_case and alias keys / stringified numbers cleanly.
	var grid GridSplitInput
	if err := json.Unmarshal([]byte(`{"image_path":"in.png","rows":2,"cols":3}`), &grid); err != nil {
		t.Fatalf("GridSplitInput UnmarshalJSON failed: %v", err)
	}
	if grid.ImagePath.LocalURL != "in.png" || grid.Rows != 2 || grid.Cols != 3 {
		t.Fatalf("unexpected GridSplitInput values: %+v", grid)
	}

	bridgeSet := map[string]bool{}
	for _, b := range Bridge() {
		bridgeSet[b.Name] = true
	}
	if !bridgeSet["BrowseMedia"] || !bridgeSet["BrowseMediaFiles"] {
		t.Fatalf("missing BrowseMedia/BrowseMediaFiles in Bridge()")
	}
}

func TestEditorDTOValidationAndCatalog(t *testing.T) {
	if err := (EditorProjectCreatePayload{}).Validate(); err == nil {
		t.Fatal("expected empty EditorProjectCreatePayload to fail validation")
	}
	if err := (EditorApplyOpsPayload{ProjectID: "ed-1"}).Validate(); err == nil {
		t.Fatal("expected empty ops to fail validation")
	}
	if err := (EditorApplyOpsPayload{
		ProjectID: "ed-1",
		Origin:    domaineditor.OriginAgent,
		Ops:       []domaineditor.EditOp{{Op: domaineditor.OpAddTrack, TrackKind: domaineditor.TrackVideo}},
	}).Validate(); err != nil {
		t.Fatalf("valid EditorApplyOpsPayload rejected: %v", err)
	}
	if err := (EditorExportPayload{ProjectID: "ed-1", Encoder: EditorEncoderNVENC, Quality: EditorQualityHigh}).Validate(); err != nil {
		t.Fatalf("valid EditorExportPayload rejected: %v", err)
	}

	actionSet := map[string]bool{}
	for _, a := range Actions() {
		actionSet[a.Name] = true
	}
	for _, req := range []string{
		ActionEditorProjectList, ActionEditorProjectCreate, ActionEditorProjectGet,
		ActionEditorProjectRename, ActionEditorProjectDelete, ActionEditorOpenFromStudio,
		ActionEditorApplyOps, ActionEditorUndo, ActionEditorRedo,
		ActionEditorImportMedia, ActionEditorExport, ActionEditorEncoders,
		ActionEditorSignCacheURL, ActionEditorExtractFrame,
		ActionEditorImportLUT, ActionEditorAutoLevel, ActionEditorAnalyzeMedia,
		ActionEditorGetAnalysis, ActionEditorSearchMedia, ActionEditorCutToBeat,
	} {
		if !actionSet[req] {
			t.Fatalf("missing action %q in Actions()", req)
		}
	}

	if err := (EditorExportPayload{
		ProjectID:      "ed-1",
		LoudnessTarget: domaineditor.LoudnessYouTube,
		AspectRatio:    "9:16",
	}).Validate(); err != nil {
		t.Fatalf("expected phase2 EditorExportPayload valid, got %v", err)
	}
	if err := (EditorAnalyzeMediaPayload{ProjectID: "ed-1", MediaID: "m1", Mode: "beats"}).Validate(); err != nil {
		t.Fatalf("expected EditorAnalyzeMediaPayload valid, got %v", err)
	}

	longSet := map[string]bool{}
	for _, name := range LongActions() {
		longSet[name] = true
	}
	if !longSet[ActionEditorExport] || !longSet[ActionEditorAutoLevel] || !longSet[ActionEditorAnalyzeMedia] {
		t.Fatalf("expected ActionEditorExport, ActionEditorAutoLevel, and ActionEditorAnalyzeMedia in LongActions()")
	}
}

func TestEditorContractsWave1Hardening(t *testing.T) {
	rxCenter := 0.0
	rxMin := -1.0
	ryMax := 1.0
	useInOut := false
	if err := (EditorExportPayload{
		ProjectID:     "ed-1",
		AspectRatio:   "4:3",
		ReframeX:      &rxMin,
		ReframeY:      &ryMax,
		UseInOutRange: &useInOut,
		Overwrite:     true,
	}).Validate(); err != nil {
		t.Fatalf("expected 4:3 export payload with [-1,1] reframe valid, got %v", err)
	}
	if err := (EditorExportPayload{ProjectID: "ed-1", AspectRatio: "21:9"}).Validate(); err == nil {
		t.Fatal("expected unsupported aspect_ratio 21:9 to fail validation")
	}
	for _, bad := range []float64{-1.01, 1.01, math.NaN(), math.Inf(1)} {
		v := bad
		if err := (EditorExportPayload{ProjectID: "ed-1", ReframeX: &v}).Validate(); err == nil {
			t.Fatalf("expected ReframeX=%v to fail validation", bad)
		}
		if err := (EditorExportPayload{ProjectID: "ed-1", ReframeY: &v}).Validate(); err == nil {
			t.Fatalf("expected ReframeY=%v to fail validation", bad)
		}
	}
	if err := (EditorExportPayload{ProjectID: "ed-1", ReframeX: &rxCenter, ReframeY: &rxCenter}).Validate(); err != nil {
		t.Fatalf("expected centered 0.0 reframe valid, got %v", err)
	}

	if err := (EditorUndoPayload{ProjectID: "ed-1", ExpectedRevision: 3}).Validate(); err != nil {
		t.Fatalf("expected positive expected_revision valid on undo, got %v", err)
	}
	if err := (EditorRedoPayload{ProjectID: "ed-1", ExpectedRevision: -1}).Validate(); err == nil {
		t.Fatal("expected negative expected_revision to fail validation")
	}

	var expIn EditorExportInput
	raw := []byte(`{"project_json":{"fps":30},"format":"audio_mp3","upscale":"1080p","aspect_ratio":"4:3","reframe_x":-0.5,"reframe_y":0.75,"use_in_out_range":false,"overwrite":true}`)
	if err := json.Unmarshal(raw, &expIn); err != nil {
		t.Fatalf("EditorExportInput.UnmarshalJSON failed: %v", err)
	}
	if expIn.Format != "audio_mp3" || expIn.Upscale != "1080p" {
		t.Fatalf("unexpected unmarshaled format/upscale: %+v", expIn)
	}
	if expIn.AspectRatio != "4:3" || !expIn.Overwrite || expIn.UseInOutRange == nil || *expIn.UseInOutRange {
		t.Fatalf("unexpected unmarshaled flags: %+v", expIn)
	}
	if expIn.ReframeX == nil || *expIn.ReframeX != -0.5 || expIn.ReframeY == nil || *expIn.ReframeY != 0.75 {
		t.Fatalf("unexpected unmarshaled reframe coords: %+v", expIn)
	}
}
