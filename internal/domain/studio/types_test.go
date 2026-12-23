package studio

import (
	"errors"
	"strings"
	"testing"

	"app/internal/apperr"
	domainprovider "app/internal/domain/provider"
)

func TestSlugifyAndCodeTag(t *testing.T) {
	if got := Slugify("Chuyến Tàu Đêm Số 9!"); got != "chuyen-tau-dem-so-9" {
		t.Fatalf("Slugify = %q, want chuyen-tau-dem-so-9", got)
	}
	if got := Slugify("   "); got != "project" {
		t.Fatalf("Slugify blank = %q, want project", got)
	}
	longTitle := strings.Repeat("canh-quay-", 12)
	slug := Slugify(longTitle)
	if len(slug) > MaxSlugLength || strings.HasSuffix(slug, "-") {
		t.Fatalf("Slugify long = %q (len=%d), want <= %d without trailing dash", slug, len(slug), MaxSlugLength)
	}
	if got := NormalizeCodeTag("", "Nhân vật Minh"); got != "@Nhan_vat_Minh" {
		t.Fatalf("NormalizeCodeTag = %q, want @Nhan_vat_Minh", got)
	}
	if got := NormalizeCodeTag("@Hero_01", "ignored"); got != "@Hero_01" {
		t.Fatalf("NormalizeCodeTag = %q, want @Hero_01", got)
	}
}

func TestResolutionForAspectRatio(t *testing.T) {
	cases := []struct {
		aspect   string
		fallback string
		want     string
	}{
		{"16:9", "1920x1080", "1920x1080"},
		{"9:16", "1920x1080", "1080x1920"},
		{"1:1", "1920x1080", "1080x1080"},
		{"4:3", "1920x1080", "1440x1080"},
		{"3:4", "1920x1080", "1080x1440"},
		{"21:9", "1920x1080", "1920x824"},
		{"16:9", "3840x2160", "3840x2160"},
		{"9:16", "3840x2160", "2160x3840"},
		{"1:1", "3840x2160", "2160x2160"},
		{"4:3", "3840x2160", "2880x2160"},
		{"3:4", "3840x2160", "2160x2880"},
		{"16:9", "1280x720", "1280x720"},
		{"9:16", "1280x720", "720x1280"},
		{"1:1", "1280x720", "720x720"},
		{"invalid", "1280x720", "1280x720"},
	}
	for _, tc := range cases {
		if got := ResolutionForAspectRatio(tc.aspect, tc.fallback); got != tc.want {
			t.Errorf("ResolutionForAspectRatio(%q, %q) = %q, want %q", tc.aspect, tc.fallback, got, tc.want)
		}
	}
}

func TestProjectValidation(t *testing.T) {
	p := Project{Title: "Demo Film"}
	if err := p.Validate(); err != nil {
		t.Fatalf("valid project failed: %v", err)
	}
	if p.Slug != "demo-film" || p.Genre != GenreDrama || p.ProductionMode != ModeStoryboardI2V || p.AspectRatio != "16:9" {
		t.Fatalf("unexpected defaults: %+v", p)
	}

	for _, bad := range []Project{
		{Title: "   "},
		{Title: "x", Genre: "documentary"},
		{Title: "x", ProductionMode: "magic"},
		{Title: "x", AspectRatio: "99:1"},
	} {
		if err := bad.Validate(); err == nil {
			t.Fatalf("expected validation error for %+v", bad)
		}
	}
}

func TestEpisodeAssetShotValidation(t *testing.T) {
	ep := Episode{ProjectID: "p1"}
	if err := ep.Validate(); err != nil {
		t.Fatalf("valid episode failed: %v", err)
	}
	if ep.Code != "ep01" || ep.Stage != StageScript {
		t.Fatalf("unexpected episode defaults: %+v", ep)
	}

	asset := AssetEntry{ProjectID: "p1", Name: "Cô Gái Áo Dài"}
	if err := asset.Validate(); err != nil {
		t.Fatalf("valid asset failed: %v", err)
	}
	if asset.CodeTag != "@Co_Gai_Ao_Dai" || asset.Kind != AssetCharacter {
		t.Fatalf("unexpected asset defaults: %+v", asset)
	}

	shot := Shot{EpisodeID: "e1", RefAssetTags: []string{"Hero", "@hero", "Cafe"}}
	if err := shot.Validate(); err != nil {
		t.Fatalf("valid shot failed: %v", err)
	}
	if shot.ShotMode != ShotModeSingle || shot.DurationSec != 5 || shot.Status != ShotPending || len(shot.RefAssetTags) != 2 {
		t.Fatalf("unexpected shot defaults: %+v", shot)
	}

	longShot := Shot{EpisodeID: "e1", DurationSec: 90}
	if err := longShot.Validate(); err == nil {
		t.Fatal("expected default Validate() to reject 90s shot (>60s)")
	}
	if err := longShot.ValidateWithLimits(120, 8); err != nil {
		t.Fatalf("ValidateWithLimits(120, 8) failed for 90s shot: %v", err)
	}

	unsetShot := Shot{EpisodeID: "e1"}
	if err := unsetShot.ValidateWithLimits(120, 8); err != nil || unsetShot.DurationSec != 8 {
		t.Fatalf("expected default duration 8s, got %d err=%v", unsetShot.DurationSec, err)
	}

	negSeq := Shot{EpisodeID: "e1", Seq: -1}
	if err := negSeq.Validate(); !apperr.IsCode(err, apperr.CodeValidation) {
		t.Fatalf("expected CodeValidation for negative seq, got %v", err)
	}
}

func TestJobValidationAndPricingCatalogParity(t *testing.T) {
	for _, bad := range []Job{
		{},
		{ProjectID: "p1", JobKind: "unknown", IdempotencyKey: "k"},
		{ProjectID: "p1", JobKind: JobVideo, Status: "bogus", IdempotencyKey: "k"},
		{ProjectID: "p1", JobKind: JobVideo, IdempotencyKey: "   "},
	} {
		err := bad.Validate()
		if !apperr.IsCode(err, apperr.CodeValidation) {
			t.Fatalf("expected apperr.CodeValidation for %+v, got %v", bad, err)
		}
		var ae *apperr.Error
		if !errors.As(err, &ae) || ae.Details["msg_key"] == nil {
			t.Fatalf("expected i18n msg_key on job validation error, got %+v", ae)
		}
	}

	j := Job{ProjectID: "p1", JobKind: JobTTS, IdempotencyKey: "idem-1"}
	if err := j.ValidateWithMaxAttempts(5); err != nil {
		t.Fatalf("valid job failed: %v", err)
	}
	if j.Status != JobQueued || j.MaxAttempts != 5 || j.RequestJSON != "{}" || j.OutputJSON != "{}" {
		t.Fatalf("unexpected job defaults: %+v", j)
	}
	jExplicit := Job{ProjectID: "p1", JobKind: JobTTS, IdempotencyKey: "idem-2", MaxAttempts: 7}
	if err := jExplicit.ValidateWithMaxAttempts(5); err != nil || jExplicit.MaxAttempts != 7 {
		t.Fatalf("expected explicit MaxAttempts=7 preserved, got %+v err=%v", jExplicit, err)
	}

	knownProviders := make(map[string]bool)
	for _, spec := range domainprovider.Registry() {
		knownProviders[spec.ID] = true
	}
	catalog := DefaultPricingCatalog()
	var sawAIStudio, sawVertex bool
	for _, p := range catalog {
		if p.ProviderID == "google" {
			t.Fatalf("obsolete provider_id 'google' must not appear in DefaultPricingCatalog: %+v", p)
		}
		if p.ProviderID != "*" && !knownProviders[p.ProviderID] {
			t.Fatalf("unknown provider_id %q in DefaultPricingCatalog", p.ProviderID)
		}
		if p.ProviderID == domainprovider.IDGeminiAIStudio {
			sawAIStudio = true
		}
		if p.ProviderID == domainprovider.IDGeminiVertex {
			sawVertex = true
		}
	}
	if !sawAIStudio || !sawVertex {
		t.Fatalf("expected both gemini-aistudio and gemini-vertex in DefaultPricingCatalog (aistudio=%v vertex=%v)", sawAIStudio, sawVertex)
	}

	vidSpec := PreflightSpecForCapabilityWithDuration("video", 8)
	if vidSpec.DefaultUnitsPerItem != 8.0 {
		t.Fatalf("PreflightSpecForCapabilityWithDuration(video, 8) = %v, want 8.0", vidSpec.DefaultUnitsPerItem)
	}
}

func TestRewriteAssetTagReferences(t *testing.T) {
	script := &NormalizedScript{
		Characters: []string{"Minh", "Lan"},
		Scenes: []Scene{{
			Code: "S01",
			Beats: []Beat{{
				Code:        "B01",
				Description: "@Minh bước vào quán cùng @MinhAnh",
				VisualHint:  "@Minh nhìn qua cửa sổ",
				AssetTags:   []string{"@Minh", "@MinhPro", "@MinhAnh"},
				Dialogues:   []DialogueLine{{Speaker: "Minh", Line: "Xin chào"}},
			}},
		}},
	}
	shots := []Shot{
		{
			ID:           "s1",
			Title:        "@Minh opens door",
			ImagePrompt:  "Close up of @Minh in rain, ignoring @MinhAnh",
			VideoPrompt:  "@Minh walks forward",
			RefAssetTags: []string{"@Minh", "@MinhPro"},
			Dialogues:    []DialogueLine{{Speaker: "Minh", Line: "Xin chào"}},
		},
		{
			ID:           "s2",
			Title:        "Lan alone",
			ImagePrompt:  "@Lan sitting",
			RefAssetTags: []string{"@Lan"},
		},
	}

	scriptMod, modShots := RewriteAssetTagReferences("@Minh", "@MinhPro", "Minh", "Minh Pro", script, shots)
	if !scriptMod {
		t.Fatal("expected scriptModified=true")
	}
	if len(modShots) != 1 || modShots[0] != "s1" {
		t.Fatalf("modShots = %v, want [s1]", modShots)
	}
	bt := script.Scenes[0].Beats[0]
	if bt.Description != "@MinhPro bước vào quán cùng @MinhAnh" {
		t.Fatalf("beat description = %q (must not corrupt @MinhAnh)", bt.Description)
	}
	if len(bt.AssetTags) != 2 || bt.AssetTags[0] != "@MinhPro" || bt.AssetTags[1] != "@MinhAnh" {
		t.Fatalf("beat asset_tags = %v, want [@MinhPro @MinhAnh]", bt.AssetTags)
	}
	if bt.Dialogues[0].Speaker != "Minh Pro" || script.Characters[0] != "Minh Pro" {
		t.Fatalf("speaker/character not updated: char=%v dlg=%+v", script.Characters, bt.Dialogues)
	}
	if shots[0].ImagePrompt != "Close up of @MinhPro in rain, ignoring @MinhAnh" {
		t.Fatalf("shot0 image_prompt = %q", shots[0].ImagePrompt)
	}
	if len(shots[0].RefAssetTags) != 1 || shots[0].RefAssetTags[0] != "@MinhPro" {
		t.Fatalf("shot0 ref_asset_tags deduplication failed: %v", shots[0].RefAssetTags)
	}
}

func TestMergeNormalizedScript(t *testing.T) {
	// 1. Nil existing: preserves patch metadata/scenes and deduplicates characters.
	first := MergeNormalizedScript(nil, NormalizedScript{
		Title:       "Ep 1",
		Genre:       GenreDrama,
		AspectRatio: "16:9",
		Logline:     "Initial logline",
		Language:    "vi",
		Characters:  []string{"Minh", " ", "minh", "Lan", "\t"},
		Scenes: []Scene{
			{Code: "S01", Title: "Intro", Beats: []Beat{{Code: "B01", Description: "Start", DurationSec: 4}}},
		},
	})
	if first.Title != "Ep 1" || first.Genre != GenreDrama || first.AspectRatio != "16:9" || first.Logline != "Initial logline" || first.Language != "vi" {
		t.Fatalf("unexpected metadata when existing is nil: %+v", first)
	}
	if len(first.Characters) != 2 || first.Characters[0] != "Minh" || first.Characters[1] != "Lan" {
		t.Fatalf("Characters = %v, want [Minh Lan]", first.Characters)
	}
	if len(first.Scenes) != 1 || first.Scenes[0].Code != "S01" {
		t.Fatalf("Scenes = %+v, want [S01]", first.Scenes)
	}

	// 2. Existing non-nil: metadata fallback/override, case-insensitive in-place scene update, append new scenes, character dedup.
	existing := &NormalizedScript{
		Title:       "Original Title",
		Genre:       GenreDrama,
		AspectRatio: "16:9",
		Logline:     "Original logline",
		Language:    "vi",
		Characters:  []string{"Minh", "Lan"},
		Scenes: []Scene{
			{Code: "S01", Title: "Scene 1"},
			{Code: "S02", Title: "Scene 2"},
			{Code: "S03", Title: "Scene 3"},
		},
	}
	patch := NormalizedScript{
		Title:       "",
		Genre:       "",
		AspectRatio: "9:16",
		Logline:     "   ",
		Language:    "en",
		Characters:  []string{"LAN", "Tuan", "", "tuan", " minh "},
		Scenes: []Scene{
			{Code: " s02 ", Title: "Scene 2 Updated"},
			{Code: "S04", Title: "Scene 4"},
			{Code: "", Title: "Unnumbered Scene"},
		},
	}
	merged := MergeNormalizedScript(existing, patch)

	if merged.Title != "Original Title" || merged.Genre != GenreDrama || merged.Logline != "Original logline" {
		t.Fatalf("expected empty patch metadata to preserve existing, got %+v", merged)
	}
	if merged.AspectRatio != "9:16" || merged.Language != "en" {
		t.Fatalf("expected non-empty patch metadata to override existing, got %+v", merged)
	}
	if len(merged.Characters) != 3 || merged.Characters[0] != "Minh" || merged.Characters[1] != "Lan" || merged.Characters[2] != "Tuan" {
		t.Fatalf("Characters = %v, want [Minh Lan Tuan]", merged.Characters)
	}
	if len(merged.Scenes) != 5 {
		t.Fatalf("len(Scenes) = %d, want 5: %+v", len(merged.Scenes), merged.Scenes)
	}
	if merged.Scenes[0].Title != "Scene 1" || merged.Scenes[1].Title != "Scene 2 Updated" || merged.Scenes[2].Title != "Scene 3" || merged.Scenes[3].Code != "S04" || merged.Scenes[4].Title != "Unnumbered Scene" {
		t.Fatalf("unexpected merged scene order/content: %+v", merged.Scenes)
	}
	// Verify existing was not mutated.
	if len(existing.Scenes) != 3 || existing.Scenes[1].Title != "Scene 2" || len(existing.Characters) != 2 {
		t.Fatalf("existing script was mutated: %+v", existing)
	}
}

func TestValidateShotSpeechExclusive(t *testing.T) {
	if err := ValidateShotSpeechExclusive("Narration only", nil); err != nil {
		t.Fatalf("narration only should pass: %v", err)
	}
	if err := ValidateShotSpeechExclusive("", []DialogueLine{{Speaker: "Minh", Line: "Xin chào"}}); err != nil {
		t.Fatalf("dialogue only should pass: %v", err)
	}
	if err := ValidateShotSpeechExclusive("Narration only", []DialogueLine{{Speaker: "Minh", Line: "   "}}); err != nil {
		t.Fatalf("blank dialogue line with narration should pass: %v", err)
	}
	err := ValidateShotSpeechExclusive("Narrator speaks", []DialogueLine{{Speaker: "Minh", Line: "Character speaks"}})
	if !apperr.IsCode(err, apperr.CodeValidation) {
		t.Fatalf("expected CodeValidation for dual speech conflict, got %v", err)
	}
}
