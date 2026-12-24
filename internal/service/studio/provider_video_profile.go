package studio

import (
	"fmt"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"app/internal/apperr"
	"app/internal/contracts"
	domainmedia "app/internal/domain/mediagen"
	domainprovider "app/internal/domain/provider"
	domainstudio "app/internal/domain/studio"
	"app/internal/engine"
	"app/internal/fsutil"
)

// ProviderVideoProfile describes how a target video API accepts reference images,
// prompt tag syntax, native audio, and quality tiers.
type ProviderVideoProfile struct {
	ProviderID          string
	ReferenceMode       string // first_frame_and_refs | i2v_or_r2v_exclusive | i2v_or_multi_image | i2v_or_r2v_rewrite | start_image_only
	MaxRefImages        int
	SupportsStartImage  bool
	SupportsMultiRef    bool
	SupportsNativeAudio bool
	SupportsQualityMode bool
	TagSyntax           string // indexed_map | descriptive | subject_labels | vidu_at_index | callout_anchor
}

// EffectiveProjectConfig is the single source of truth for resolved project settings
// and target model constraints across every studio stage and queue job.
type EffectiveProjectConfig struct {
	Project                  domainstudio.Project
	VideoProviderID          string
	VideoModelID             string
	VideoProfile             ProviderVideoProfile
	VideoAllowedDurations    []int
	VideoAllowedResolutions  []string
	VideoAllowedAspectRatios []string
	ImageAllowedResolutions  []string
	ImageAllowedAspectRatios []string
}

// LookupProviderVideoProfile returns the reference-packaging and API capability profile
// for the given provider ID and optional model ID.
func LookupProviderVideoProfile(providerID, modelID string) ProviderVideoProfile {
	pid := strings.ToLower(strings.TrimSpace(providerID))
	mid := strings.ToLower(strings.TrimSpace(modelID))
	switch pid {
	case domainprovider.IDArk, domainprovider.IDArkAgentPlan:
		return ProviderVideoProfile{
			ProviderID:          pid,
			ReferenceMode:       "first_frame_and_refs",
			MaxRefImages:        4,
			SupportsStartImage:  true,
			SupportsMultiRef:    true,
			SupportsNativeAudio: true,
			SupportsQualityMode: false,
			TagSyntax:           "indexed_map",
		}
	case domainprovider.IDGeminiAIStudio, domainprovider.IDGeminiVertex:
		return ProviderVideoProfile{
			ProviderID:          pid,
			ReferenceMode:       "i2v_or_r2v_exclusive",
			MaxRefImages:        3,
			SupportsStartImage:  true,
			SupportsMultiRef:    true,
			SupportsNativeAudio: true,
			SupportsQualityMode: false,
			TagSyntax:           "descriptive",
		}
	case domainprovider.IDKling:
		return ProviderVideoProfile{
			ProviderID:          pid,
			ReferenceMode:       "i2v_or_multi_image",
			MaxRefImages:        4,
			SupportsStartImage:  true,
			SupportsMultiRef:    true,
			SupportsNativeAudio: true,
			SupportsQualityMode: true,
			TagSyntax:           "subject_labels",
		}
	case domainprovider.IDVidu:
		maxRefs := 7
		if strings.Contains(mid, "q1") {
			maxRefs = 3
		}
		return ProviderVideoProfile{
			ProviderID:          pid,
			ReferenceMode:       "i2v_or_r2v_rewrite",
			MaxRefImages:        maxRefs,
			SupportsStartImage:  true,
			SupportsMultiRef:    true,
			SupportsNativeAudio: true,
			SupportsQualityMode: false,
			TagSyntax:           "vidu_at_index",
		}
	case domainprovider.IDOpenAI:
		return ProviderVideoProfile{
			ProviderID:          pid,
			ReferenceMode:       "start_image_only",
			MaxRefImages:        0,
			SupportsStartImage:  true,
			SupportsMultiRef:    false,
			SupportsNativeAudio: true,
			SupportsQualityMode: false,
			TagSyntax:           "callout_anchor",
		}
	case domainprovider.IDDashScope, domainprovider.IDGrok:
		return ProviderVideoProfile{
			ProviderID:          pid,
			ReferenceMode:       "start_image_only",
			MaxRefImages:        0,
			SupportsStartImage:  true,
			SupportsMultiRef:    false,
			SupportsNativeAudio: true,
			SupportsQualityMode: false,
			TagSyntax:           "callout_anchor",
		}
	case domainprovider.IDMiniMax, domainprovider.IDAgnes:
		return ProviderVideoProfile{
			ProviderID:          pid,
			ReferenceMode:       "start_image_only",
			MaxRefImages:        0,
			SupportsStartImage:  true,
			SupportsMultiRef:    false,
			SupportsNativeAudio: false,
			SupportsQualityMode: false,
			TagSyntax:           "callout_anchor",
		}
	default:
		return ProviderVideoProfile{
			ProviderID:          pid,
			ReferenceMode:       "start_image_only",
			MaxRefImages:        0,
			SupportsStartImage:  true,
			SupportsMultiRef:    false,
			SupportsNativeAudio: false,
			SupportsQualityMode: false,
			TagSyntax:           "callout_anchor",
		}
	}
}

// ResolveEffectiveProjectConfig resolves the authoritative Project Config alongside optional
// provider model facts for video and image generation.
func ResolveEffectiveProjectConfig(proj domainstudio.Project, videoFacts, imageFacts *domainprovider.ModelFacts) EffectiveProjectConfig {
	proj.Normalize()
	vidProv, vidMod := domainstudio.SplitModelRefForPricing(proj.DefaultVideoModel)
	if vidProv == "*" {
		vidProv = ""
	}
	if vidMod == "*" {
		vidMod = ""
	}
	profile := LookupProviderVideoProfile(vidProv, vidMod)
	cfg := EffectiveProjectConfig{
		Project:                  proj,
		VideoProviderID:          vidProv,
		VideoModelID:             vidMod,
		VideoProfile:             profile,
		VideoAllowedAspectRatios: domainmedia.VideoAspectRatios(),
		ImageAllowedAspectRatios: domainmedia.ImageAspectRatios(),
	}
	if videoFacts != nil {
		if len(videoFacts.Durations) > 0 {
			cfg.VideoAllowedDurations = append([]int(nil), videoFacts.Durations...)
		}
		if len(videoFacts.Resolutions) > 0 {
			cfg.VideoAllowedResolutions = append([]string(nil), videoFacts.Resolutions...)
		}
		if videoFacts.Audio {
			cfg.VideoProfile.SupportsNativeAudio = true
		}
	}
	if imageFacts != nil {
		if len(imageFacts.Resolutions) > 0 {
			cfg.ImageAllowedResolutions = append([]string(nil), imageFacts.Resolutions...)
		}
	}
	return cfg
}

// ToDTO converts EffectiveProjectConfig into its transport DTO for studio_workflow_plan.
func (cfg EffectiveProjectConfig) ToDTO() contracts.StudioEffectiveProjectConfig {
	p := cfg.Project
	return contracts.StudioEffectiveProjectConfig{
		Genre:                    p.Genre,
		ProductionMode:           p.ProductionMode,
		AspectRatio:              p.AspectRatio,
		StylePrompt:              p.StylePrompt,
		ScriptLanguage:           p.ScriptLanguage,
		DefaultTextModel:         p.DefaultTextModel,
		DefaultImageModel:        p.DefaultImageModel,
		DefaultVideoModel:        p.DefaultVideoModel,
		DefaultTTSModel:          p.DefaultTTSModel,
		DefaultImageResolution:   p.DefaultImageResolution,
		DefaultVideoResolution:   p.DefaultVideoResolution,
		DefaultVideoQuality:      p.DefaultVideoQuality,
		DefaultShotMode:          p.DefaultShotMode,
		AudioStrategy:            p.AudioStrategy,
		NarratorVoiceProvider:    p.NarratorVoiceProvider,
		NarratorVoiceID:          p.NarratorVoiceID,
		NarratorVoiceStyle:       p.NarratorVoiceStyle,
		AutoApproveBatches:       p.AutoApproveBatches,
		StrictProjectConfig:      p.StrictProjectConfig,
		VideoProviderID:          cfg.VideoProviderID,
		VideoReferenceMode:       cfg.VideoProfile.ReferenceMode,
		VideoMaxRefImages:        cfg.VideoProfile.MaxRefImages,
		VideoSupportsNativeAudio: cfg.VideoProfile.SupportsNativeAudio,
		VideoAllowedDurations:    append([]int(nil), cfg.VideoAllowedDurations...),
		VideoAllowedResolutions:  append([]string(nil), cfg.VideoAllowedResolutions...),
		VideoAllowedAspectRatios: append([]string(nil), cfg.VideoAllowedAspectRatios...),
		ImageAllowedResolutions:  append([]string(nil), cfg.ImageAllowedResolutions...),
		ImageAllowedAspectRatios: append([]string(nil), cfg.ImageAllowedAspectRatios...),
	}
}

// ValidateOverride enforces Project Config Authority when strict_project_config is enabled.
func (cfg EffectiveProjectConfig) ValidateOverride(stage, reqModel, reqResolution string) error {
	if !cfg.Project.StrictProjectConfig {
		return nil
	}
	st := strings.ToLower(strings.TrimSpace(stage))
	trimmedModel := strings.TrimSpace(reqModel)
	trimmedRes := strings.TrimSpace(reqResolution)

	var expectedModel, expectedRes string
	checkRes := false
	switch st {
	case string(contracts.StudioStageScriptNormalize),
		string(contracts.StudioStageExtractAssets),
		string(contracts.StudioStageAuthorShots):
		expectedModel = strings.TrimSpace(cfg.Project.DefaultTextModel)
	case string(contracts.StudioStageGenerateAssets),
		string(contracts.StudioStageGenerateKeyframes),
		"mask_edit":
		expectedModel = strings.TrimSpace(cfg.Project.DefaultImageModel)
		expectedRes = strings.TrimSpace(cfg.Project.DefaultImageResolution)
		checkRes = true
	case string(contracts.StudioStageGenerateVideos):
		expectedModel = strings.TrimSpace(cfg.Project.DefaultVideoModel)
		expectedRes = strings.TrimSpace(cfg.Project.DefaultVideoResolution)
		checkRes = true
	case string(contracts.StudioStageGenerateTTS), "tts_dub_mux":
		expectedModel = strings.TrimSpace(cfg.Project.DefaultTTSModel)
	default:
		return nil
	}

	if trimmedModel != "" && !strings.EqualFold(trimmedModel, expectedModel) {
		return apperr.Validation(fmt.Sprintf("Project configuration is locked: cannot override model to %q (project uses %q); update project settings first", trimmedModel, expectedModel)).
			WithMsg("errors.studio.project_config_locked", map[string]any{
				"field":    "model",
				"expected": expectedModel,
				"actual":   trimmedModel,
			})
	}
	if checkRes && trimmedRes != "" && !strings.EqualFold(trimmedRes, expectedRes) {
		return apperr.Validation(fmt.Sprintf("Project configuration is locked: cannot override resolution to %q (project uses %q); update project settings first", trimmedRes, expectedRes)).
			WithMsg("errors.studio.project_config_locked", map[string]any{
				"field":    "resolution",
				"expected": expectedRes,
				"actual":   trimmedRes,
			})
	}
	return nil
}

// ClampDurationSec snaps dur to the nearest allowed duration for the target video model when known.
func ClampDurationSec(dur int, allowed []int) int {
	if dur < domainstudio.MinShotDurationSec {
		dur = domainmedia.DefaultVideoDurationSec
	}
	if len(allowed) == 0 {
		return dur
	}
	if slices.Contains(allowed, dur) {
		return dur
	}
	best := allowed[0]
	bestDiff := absIntVal(best - dur)
	for _, c := range allowed[1:] {
		if d := absIntVal(c - dur); d < bestDiff {
			best = c
			bestDiff = d
		}
	}
	return best
}

func absIntVal(v int) int {
	if v < 0 {
		return -v
	}
	return v
}

// CompileAssetImagePrompt compiles a standardized, hygiene-enforced reference-sheet image prompt
// for a character (1-sheet composite), prop (3-view), or scene (clean establishing frame).
func CompileAssetImagePrompt(proj domainstudio.Project, asset domainstudio.AssetEntry) string {
	core := firstNonEmpty(asset.Prompt, asset.Description, asset.Name)
	lowerCore := strings.ToLower(core)
	var parts []string

	switch asset.Kind {
	case domainstudio.AssetCharacter:
		if !strings.Contains(lowerCore, "character sheet") && !strings.Contains(lowerCore, "turnaround") {
			parts = append(parts, "Single composite character reference sheet: upper-left clear close-up facial portrait (front view and three-quarter profile) plus three full-body turnaround views from the neck down WITHOUT head (front, side, back) focusing strictly on outfit silhouette, fabrics, footwear, and body proportions")
		}
	case domainstudio.AssetProp:
		if !strings.Contains(lowerCore, "3-view") && !strings.Contains(lowerCore, "three-view") && !strings.Contains(lowerCore, "turnaround") {
			parts = append(parts, "Clean 3-view prop reference sheet (front view, three-quarter angle, material detail close-up)")
		}
	case domainstudio.AssetScene:
		if !strings.Contains(lowerCore, "establishing") {
			parts = append(parts, "Clean establishing environment concept frame with fixed lighting and time of day")
		}
	}

	if core != "" {
		parts = append(parts, core)
	}

	if prof := asset.ReferenceProfile; prof != nil && !prof.IsZero() {
		if prof.IdentityAnchors != "" && !strings.Contains(lowerCore, strings.ToLower(prof.IdentityAnchors)) {
			parts = append(parts, "Identity anchors: "+prof.IdentityAnchors)
		}
		if prof.FaceDetails != "" && !strings.Contains(lowerCore, strings.ToLower(prof.FaceDetails)) {
			parts = append(parts, "Face details: "+prof.FaceDetails)
		}
		if prof.OutfitDetails != "" && !strings.Contains(lowerCore, strings.ToLower(prof.OutfitDetails)) {
			parts = append(parts, "Outfit details: "+prof.OutfitDetails)
		}
		if prof.MaterialDetails != "" && !strings.Contains(lowerCore, strings.ToLower(prof.MaterialDetails)) {
			parts = append(parts, "Materials: "+prof.MaterialDetails)
		}
	}

	joinedLower := strings.ToLower(strings.Join(parts, " "))
	switch asset.Kind {
	case domainstudio.AssetCharacter:
		if !strings.Contains(joinedLower, "neck down") && !strings.Contains(joinedLower, "without head") && !strings.Contains(joinedLower, "headless") {
			parts = append(parts, "layout strictly combines a crisp close-up facial portrait (front and three-quarter profile) with 3 full-body outfit views from the neck down without head")
		}
		if !strings.Contains(joinedLower, "plain solid") && !strings.Contains(joinedLower, "neutral studio background") {
			parts = append(parts, "plain solid neutral light-gray studio background, no background scenery")
		}
		if !strings.Contains(joinedLower, "no text") {
			parts = append(parts, "no text, no labels, no watermark, no unrelated props, tools, or scenery")
		}
	case domainstudio.AssetProp:
		if !strings.Contains(joinedLower, "plain solid") && !strings.Contains(joinedLower, "neutral studio background") {
			parts = append(parts, "plain solid neutral light-gray studio background, no human hands, no background scenery")
		}
		if !strings.Contains(joinedLower, "no text") {
			parts = append(parts, "no text, no labels, no watermark, no extra objects")
		}
	case domainstudio.AssetScene:
		if !strings.Contains(joinedLower, "no characters") && !strings.Contains(joinedLower, "empty scene") {
			parts = append(parts, "empty environment with no characters or people")
		}
		if !strings.Contains(joinedLower, "no text") {
			parts = append(parts, "no text, no signage typos, no watermark")
		}
	}

	if prof := asset.ReferenceProfile; prof != nil && len(prof.NegativeRules) > 0 {
		var extraNeg []string
		curLower := strings.ToLower(strings.Join(parts, " "))
		for _, nr := range prof.NegativeRules {
			if tr := strings.TrimSpace(nr); tr != "" && !strings.Contains(curLower, strings.ToLower(tr)) {
				extraNeg = append(extraNeg, tr)
			}
		}
		if len(extraNeg) > 0 {
			parts = append(parts, strings.Join(extraNeg, ", "))
		}
	}

	return composePrompt(proj.StylePrompt, strings.Join(parts, "; "))
}

type resolvedAssetRef struct {
	Tag   string
	Asset domainstudio.AssetEntry
	Path  string
}

func resolveShotAssetReferences(sh domainstudio.Shot, assets []domainstudio.AssetEntry) ([]resolvedAssetRef, []contracts.StudioBlockingIssue) {
	if len(sh.RefAssetTags) == 0 {
		return nil, nil
	}
	byTag := make(map[string]domainstudio.AssetEntry, len(assets))
	for _, a := range assets {
		key := strings.ToLower(domainstudio.NormalizeCodeTag(a.CodeTag, a.Name))
		if key != "" {
			byTag[key] = a
		}
	}
	var resolved []resolvedAssetRef
	var issues []contracts.StudioBlockingIssue
	seen := make(map[string]bool, len(sh.RefAssetTags))
	for _, rawTag := range sh.RefAssetTags {
		norm := domainstudio.NormalizeCodeTag(rawTag, "")
		if norm == "" {
			continue
		}
		key := strings.ToLower(norm)
		if seen[key] {
			continue
		}
		seen[key] = true
		asset, ok := byTag[key]
		if !ok {
			issues = append(issues, contracts.StudioBlockingIssue{
				Code:     "missing_asset_reference",
				Severity: "error",
				TargetID: sh.ID,
				Message:  fmt.Sprintf("Shot #%d references %s which is missing from the Asset Bible", sh.Seq, norm),
				FixHint:  fmt.Sprintf("Add %s to Asset Bible and generate its reference image before proceeding", norm),
			})
			continue
		}
		p := strings.TrimSpace(asset.PrimaryPath)
		if p == "" || !fsutil.IsFile(p) {
			issues = append(issues, contracts.StudioBlockingIssue{
				Code:     "missing_asset_reference",
				Severity: "error",
				TargetID: sh.ID,
				Message:  fmt.Sprintf("Shot #%d references %s (%s) which has no generated reference image on disk", sh.Seq, asset.CodeTag, asset.Name),
				FixHint:  fmt.Sprintf("Generate reference image for %s first", asset.CodeTag),
			})
			continue
		}
		resolved = append(resolved, resolvedAssetRef{Tag: asset.CodeTag, Asset: asset, Path: p})
	}
	return resolved, issues
}

func orderRefsByKind(refs []resolvedAssetRef, kindOrder ...domainstudio.AssetKind) []resolvedAssetRef {
	if len(refs) <= 1 {
		return refs
	}
	rank := make(map[domainstudio.AssetKind]int, len(kindOrder))
	for i, k := range kindOrder {
		rank[k] = i
	}
	out := append([]resolvedAssetRef(nil), refs...)
	slices.SortStableFunc(out, func(a, b resolvedAssetRef) int {
		ra, okA := rank[a.Asset.Kind]
		if !okA {
			ra = len(kindOrder)
		}
		rb, okB := rank[b.Asset.Kind]
		if !okB {
			rb = len(kindOrder)
		}
		return ra - rb
	})
	return out
}

func assetCalloutSummary(a domainstudio.AssetEntry) string {
	if a.ReferenceProfile != nil && strings.TrimSpace(a.ReferenceProfile.ReferenceCallout) != "" {
		return strings.TrimSpace(a.ReferenceProfile.ReferenceCallout)
	}
	if strings.TrimSpace(a.Description) != "" {
		return fmt.Sprintf("%s (%s): %s", a.CodeTag, a.Kind, strings.TrimSpace(a.Description))
	}
	return fmt.Sprintf("%s (%s: %s)", a.CodeTag, a.Kind, a.Name)
}

func formatDirectorNotesForStill(d *domainstudio.DirectorNotes) string {
	if d == nil || d.IsZero() {
		return ""
	}
	var parts []string
	if d.ShotSize != "" {
		parts = append(parts, "shot size: "+d.ShotSize)
	}
	if d.CameraAngle != "" {
		parts = append(parts, "camera angle: "+d.CameraAngle)
	}
	if d.LightingMood != "" {
		parts = append(parts, "lighting: "+d.LightingMood)
	}
	if d.ColorPalette != "" {
		parts = append(parts, "palette: "+d.ColorPalette)
	}
	return strings.Join(parts, ", ")
}

func formatDirectorNotesForMotion(d *domainstudio.DirectorNotes) string {
	if d == nil || d.IsZero() {
		return ""
	}
	var parts []string
	if d.CameraMovement != "" {
		parts = append(parts, "camera movement: "+d.CameraMovement)
	}
	if d.ActingDirection != "" {
		parts = append(parts, "acting: "+d.ActingDirection)
	}
	if d.ContinuityNotes != "" {
		parts = append(parts, "continuity: "+d.ContinuityNotes)
	}
	return strings.Join(parts, ", ")
}

// CompileKeyframeImageRequest builds the image generation input for a shot's storyboard keyframe,
// hard-blocking if any referenced @Tag lacks a generated image on disk.
func CompileKeyframeImageRequest(
	cfg EffectiveProjectConfig,
	sh domainstudio.Shot,
	assets []domainstudio.AssetEntry,
	modelOverride, resOverride, outDir string,
) (contracts.ImageGenerateInput, []contracts.StudioBlockingIssue, error) {
	resolvedRefs, issues := resolveShotAssetReferences(sh, assets)
	if len(issues) > 0 {
		return contracts.ImageGenerateInput{}, issues, apperr.Validation(issues[0].Message).
			WithMsg("errors.studio.missing_asset_reference", map[string]any{"shot": sh.Seq, "reason": issues[0].Message}).
			WithDetails(map[string]any{"blocking_issues": issues})
	}
	ordered := orderRefsByKind(resolvedRefs, domainstudio.AssetScene, domainstudio.AssetCharacter, domainstudio.AssetProp)
	var refImgs engine.ImageInputRefs
	var callouts []string
	seenPaths := make(map[string]bool, len(ordered))
	for _, r := range ordered {
		if !seenPaths[r.Path] {
			seenPaths[r.Path] = true
			refImgs = append(refImgs, engine.RefFor(r.Path, engine.MediaImage))
		}
		callouts = append(callouts, assetCalloutSummary(r.Asset))
	}

	core := firstNonEmpty(sh.ImagePrompt, sh.Title)
	var segments []string
	if core != "" {
		segments = append(segments, core)
	}
	if dn := formatDirectorNotesForStill(sh.DirectorNotes); dn != "" {
		segments = append(segments, dn)
	}
	if len(callouts) > 0 {
		segments = append(segments, "References: "+strings.Join(callouts, "; "))
	}

	model := firstNonEmpty(modelOverride, cfg.Project.DefaultImageModel)
	res := firstNonEmpty(resOverride, cfg.Project.DefaultImageResolution)
	return contracts.ImageGenerateInput{
		Prompt:          composePrompt(cfg.Project.StylePrompt, strings.Join(segments, ". ")),
		ReferenceImages: refImgs,
		Model:           model,
		AspectRatio:     cfg.Project.AspectRatio,
		Resolution:      res,
		Seed:            sh.Seed,
		OutputDir:       outDir,
	}, nil, nil
}

// EffectiveShotGenerateAudio determines whether native video audio should be enabled for a shot
// based on Project.AudioStrategy, ProviderVideoProfile, and shot speech type.
func EffectiveShotGenerateAudio(cfg EffectiveProjectConfig, sh domainstudio.Shot) bool {
	if !cfg.VideoProfile.SupportsNativeAudio {
		return false
	}
	switch cfg.Project.AudioStrategy {
	case domainstudio.AudioStrategyTTSDub:
		return false
	case domainstudio.AudioStrategyNative:
		return true
	default: // AudioStrategyHybrid
		if strings.TrimSpace(sh.NarrationText) != "" {
			return false
		}
		if len(sh.Dialogues) > 0 {
			for _, d := range sh.Dialogues {
				if strings.TrimSpace(d.Line) == "" {
					continue
				}
				switch d.Delivery {
				case domainstudio.DeliveryInnerThought, domainstudio.DeliveryOffScreen:
					continue
				default:
					return true
				}
			}
			return false
		}
		return cfg.Project.Genre == domainstudio.GenreDrama
	}
}

// ShotRequiresTTS reports whether a shot requires TTS audio synthesis under Project.AudioStrategy.
func ShotRequiresTTS(proj domainstudio.Project, sh domainstudio.Shot) bool {
	if strings.TrimSpace(sh.NarrationText) != "" {
		return proj.AudioStrategy != domainstudio.AudioStrategyNative
	}
	hasDialogue := false
	hasVoiceoverDelivery := false
	for _, d := range sh.Dialogues {
		if strings.TrimSpace(d.Line) == "" {
			continue
		}
		hasDialogue = true
		if d.Delivery == domainstudio.DeliveryInnerThought || d.Delivery == domainstudio.DeliveryOffScreen {
			hasVoiceoverDelivery = true
		}
	}
	if !hasDialogue {
		return false
	}
	switch proj.AudioStrategy {
	case domainstudio.AudioStrategyTTSDub:
		return true
	case domainstudio.AudioStrategyNative:
		return false
	default: // hybrid
		if hasVoiceoverDelivery {
			return true
		}
		vidProv, vidMod := domainstudio.SplitModelRefForPricing(proj.DefaultVideoModel)
		if !LookupProviderVideoProfile(vidProv, vidMod).SupportsNativeAudio {
			return true
		}
		return false
	}
}

func formatSpokenDialogueCue(dialogues []domainstudio.DialogueLine) string {
	var parts []string
	for _, d := range dialogues {
		line := strings.TrimSpace(d.Line)
		if line == "" {
			continue
		}
		if d.Delivery == domainstudio.DeliveryInnerThought || d.Delivery == domainstudio.DeliveryOffScreen {
			continue
		}
		var quals []string
		switch d.Delivery {
		case domainstudio.DeliveryWhisper:
			quals = append(quals, "whispering softly")
		case domainstudio.DeliveryShout:
			quals = append(quals, "shouting")
		}
		if em := strings.TrimSpace(d.Emotion); em != "" {
			quals = append(quals, em)
		}
		spk := strings.TrimSpace(d.Speaker)
		if spk == "" {
			spk = "Character"
		}
		if len(quals) > 0 {
			parts = append(parts, fmt.Sprintf("%s (%s): %q", spk, strings.Join(quals, ", "), line))
		} else {
			parts = append(parts, fmt.Sprintf("%s: %q", spk, line))
		}
	}
	if len(parts) == 0 {
		return ""
	}
	return "Spoken dialogue: " + strings.Join(parts, " | ")
}

func replaceTagBoundarySafe(text, oldTag, replacement string) string {
	if text == "" || oldTag == "" || strings.EqualFold(oldTag, replacement) {
		return text
	}
	lowerOld := strings.ToLower(oldTag)
	var b strings.Builder
	i := 0
	for i < len(text) {
		idx := strings.Index(strings.ToLower(text[i:]), lowerOld)
		if idx < 0 {
			b.WriteString(text[i:])
			break
		}
		absIdx := i + idx
		endIdx := absIdx + len(oldTag)
		prevOK := true
		if absIdx > 0 {
			r, _ := utf8.DecodeLastRuneInString(text[:absIdx])
			prevOK = !(unicode.IsLetter(r) || unicode.IsDigit(r) || r == '_' || r == '-')
		}
		nextOK := true
		if endIdx < len(text) {
			r, _ := utf8.DecodeRuneInString(text[endIdx:])
			nextOK = !(unicode.IsLetter(r) || unicode.IsDigit(r) || r == '_' || r == '-')
		}
		if prevOK && nextOK {
			b.WriteString(text[i:absIdx])
			b.WriteString(replacement)
			i = endIdx
		} else {
			b.WriteString(text[i : absIdx+1])
			i = absIdx + 1
		}
	}
	return b.String()
}

// CompileShotVideoRequest compiles a provider-aware VideoRequest for a shot,
// packaging Storyboard + Asset references per ProviderVideoProfile and hard-blocking
// whenever required @Tag images or Storyboard keyframes are missing on disk.
func CompileShotVideoRequest(
	cfg EffectiveProjectConfig,
	sh domainstudio.Shot,
	assets []domainstudio.AssetEntry,
	modelOverride, resOverride, outDir string,
) (domainmedia.VideoRequest, []contracts.StudioBlockingIssue, error) {
	resolvedRefs, issues := resolveShotAssetReferences(sh, assets)

	modelRef := firstNonEmpty(modelOverride, cfg.Project.DefaultVideoModel)
	provID, modID := domainstudio.SplitModelRefForPricing(modelRef)
	if provID == "*" {
		provID = cfg.VideoProviderID
	}
	profile := LookupProviderVideoProfile(provID, modID)
	effCfg := cfg
	effCfg.VideoProviderID = provID
	effCfg.VideoModelID = modID
	effCfg.VideoProfile = profile

	kfPath := strings.TrimSpace(sh.KeyframePath)
	hasKF := kfPath != "" && fsutil.IsFile(kfPath)
	isR2V := cfg.Project.ProductionMode == domainstudio.ModeR2V || sh.ShotMode == domainstudio.ShotModeR2V

	if !hasKF {
		needsKF := (!profile.SupportsMultiRef && len(sh.RefAssetTags) > 0) ||
			(!isR2V && profile.ReferenceMode != "first_frame_and_refs" && strings.TrimSpace(sh.KeyframePath) != "") ||
			(!isR2V && !profile.SupportsMultiRef && strings.TrimSpace(sh.ImagePrompt) != "")
		if needsKF {
			issues = append(issues, contracts.StudioBlockingIssue{
				Code:     "missing_storyboard_keyframe",
				Severity: "error",
				TargetID: sh.ID,
				Message:  fmt.Sprintf("Shot #%d requires a generated Storyboard Keyframe before video generation on provider %q", sh.Seq, firstNonEmpty(provID, "default")),
				FixHint:  "Generate Storyboard keyframes first before generating videos",
			})
		}
	}

	if len(issues) > 0 {
		return domainmedia.VideoRequest{}, issues, apperr.Validation(issues[0].Message).
			WithMsg("errors.studio.video_preflight_blocked", map[string]any{"shot": sh.Seq, "reason": issues[0].Message}).
			WithDetails(map[string]any{"blocking_issues": issues})
	}

	dur := ClampDurationSec(sh.DurationSec, cfg.VideoAllowedDurations)
	var seedPtr *int
	if sh.Seed != nil {
		v := *sh.Seed
		seedPtr = &v
	}

	genAudio := EffectiveShotGenerateAudio(effCfg, sh)
	corePrompt := firstNonEmpty(sh.VideoPrompt, sh.ImagePrompt, sh.Title)
	var promptParts []string
	if corePrompt != "" {
		promptParts = append(promptParts, corePrompt)
	}
	if dn := formatDirectorNotesForMotion(sh.DirectorNotes); dn != "" {
		promptParts = append(promptParts, dn)
	}
	if genAudio {
		if dlgCue := formatSpokenDialogueCue(sh.Dialogues); dlgCue != "" {
			promptParts = append(promptParts, dlgCue)
		}
	}

	req := domainmedia.VideoRequest{
		ModelRef:      modelRef,
		AspectRatio:   cfg.Project.AspectRatio,
		Resolution:    firstNonEmpty(resOverride, cfg.Project.DefaultVideoResolution),
		QualityMode:   string(cfg.Project.DefaultVideoQuality),
		DurationSec:   dur,
		GenerateAudio: genAudio,
		Seed:          seedPtr,
		OutputDir:     outDir,
	}

	orderedRefs := orderRefsByKind(resolvedRefs, domainstudio.AssetCharacter, domainstudio.AssetScene, domainstudio.AssetProp)
	appendRef := func(path, label string, limit int) {
		if path == "" || (limit > 0 && len(req.ReferenceImages) >= limit) {
			return
		}
		if slices.Contains(req.ReferenceImages, path) {
			return
		}
		req.ReferenceImages = append(req.ReferenceImages, path)
		req.ReferenceLabels = append(req.ReferenceLabels, label)
	}

	switch profile.ReferenceMode {
	case "first_frame_and_refs": // Ark / Seedance: first_frame + reference_image together!
		if hasKF {
			req.StartImage = kfPath
		}
		for _, r := range orderedRefs {
			appendRef(r.Path, r.Tag, profile.MaxRefImages)
		}
		if len(req.ReferenceLabels) > 0 {
			var mapParts []string
			for i, lbl := range req.ReferenceLabels {
				mapParts = append(mapParts, fmt.Sprintf("[Image %d: %s]", i+1, lbl))
			}
			promptParts = append(promptParts, "Reference images: "+strings.Join(mapParts, ", "))
		}

	case "i2v_or_r2v_exclusive": // Gemini / Vertex Veo: image OR referenceImages (max 3)
		if isR2V && (len(orderedRefs) > 0 || hasKF) {
			for _, r := range orderedRefs {
				appendRef(r.Path, r.Tag, profile.MaxRefImages)
			}
			if hasKF && len(req.ReferenceImages) < profile.MaxRefImages {
				appendRef(kfPath, "Storyboard", profile.MaxRefImages)
			}
			if len(orderedRefs) > 0 {
				var callouts []string
				for _, r := range orderedRefs {
					callouts = append(callouts, assetCalloutSummary(r.Asset))
				}
				promptParts = append(promptParts, "Reference anchors: "+strings.Join(callouts, "; "))
			}
		} else if hasKF {
			req.StartImage = kfPath
		}

	case "i2v_or_multi_image": // Kling: image2video OR multi-image2video image_list (max 4)
		if isR2V && (len(orderedRefs) > 0 || hasKF) {
			if hasKF && len(orderedRefs) < profile.MaxRefImages {
				appendRef(kfPath, "Storyboard", profile.MaxRefImages)
			}
			for _, r := range orderedRefs {
				appendRef(r.Path, r.Tag, profile.MaxRefImages)
			}
			if len(req.ReferenceLabels) > 0 {
				var labels []string
				for i, lbl := range req.ReferenceLabels {
					labels = append(labels, fmt.Sprintf("[Subject %d: %s]", i+1, lbl))
				}
				promptParts = append(promptParts, strings.Join(labels, " "))
			}
		} else if hasKF {
			req.StartImage = kfPath
		}

	case "i2v_or_r2v_rewrite": // Vidu: /reference2video with @Tag -> @1, @2, @3 rewrite
		if isR2V && (len(orderedRefs) > 0 || hasKF) {
			for _, r := range orderedRefs {
				appendRef(r.Path, r.Tag, profile.MaxRefImages)
			}
			if hasKF && len(req.ReferenceImages) < profile.MaxRefImages {
				appendRef(kfPath, "Storyboard", profile.MaxRefImages)
			}
		} else if hasKF {
			req.StartImage = kfPath
		}

	default: // start_image_only (Sora, MiniMax, DashScope Wan, Grok, Agnes, custom)
		if hasKF {
			req.StartImage = kfPath
		} else if len(orderedRefs) > 0 {
			req.StartImage = orderedRefs[0].Path
		}
		if len(orderedRefs) > 0 {
			var callouts []string
			for _, r := range orderedRefs {
				callouts = append(callouts, assetCalloutSummary(r.Asset))
			}
			promptParts = append(promptParts, "Visual consistency anchors: "+strings.Join(callouts, "; "))
		}
	}

	compiledPrompt := composePrompt(cfg.Project.StylePrompt, strings.Join(promptParts, ". "))
	if profile.TagSyntax == "vidu_at_index" && len(req.ReferenceLabels) > 0 {
		for i, lbl := range req.ReferenceLabels {
			if strings.HasPrefix(lbl, "@") {
				compiledPrompt = replaceTagBoundarySafe(compiledPrompt, lbl, fmt.Sprintf("@%d", i+1))
			}
		}
	}
	req.Prompt = compiledPrompt
	return req, nil, nil
}

// RenderDirectorBibleMarkdown produces a readable Markdown director bible (epXX/script/director_bible.md)
// summarizing project config authority, scene cinematography notes, asset references, and shot breakdown.
func RenderDirectorBibleMarkdown(
	proj domainstudio.Project,
	ep domainstudio.Episode,
	script *domainstudio.NormalizedScript,
	assets []domainstudio.AssetEntry,
	shots []domainstudio.Shot,
) string {
	proj.Normalize()
	var b strings.Builder
	fmt.Fprintf(&b, "# Director Bible — %s (%s)\n\n", firstNonEmpty(ep.Title, ep.Code), proj.Title)
	b.WriteString("## Project Configuration Authority\n")
	fmt.Fprintf(&b, "- **Genre**: `%s` | **Production Mode**: `%s` | **Aspect Ratio**: `%s`\n", proj.Genre, proj.ProductionMode, proj.AspectRatio)
	fmt.Fprintf(&b, "- **Language**: `%s` | **Image Res**: `%s` | **Video**: `%s` (`%s`) | **Default Shot Mode**: `%s`\n",
		proj.ScriptLanguage, proj.DefaultImageResolution, proj.DefaultVideoResolution, proj.DefaultVideoQuality, proj.DefaultShotMode)
	fmt.Fprintf(&b, "- **Audio Strategy**: `%s` | **Strict Config Lock**: `%v`\n", proj.AudioStrategy, proj.StrictProjectConfig)
	if proj.StylePrompt != "" {
		fmt.Fprintf(&b, "- **Style Anchor**: %s\n", proj.StylePrompt)
	}
	b.WriteString("\n")

	if script != nil {
		if strings.TrimSpace(script.Logline) != "" {
			fmt.Fprintf(&b, "## Logline\n%s\n\n", strings.TrimSpace(script.Logline))
		}
		if len(script.Scenes) > 0 {
			b.WriteString("## Scene Direction\n\n")
			for _, sc := range script.Scenes {
				fmt.Fprintf(&b, "### %s — %s", sc.Code, sc.Title)
				if sc.Location != "" || sc.TimeOfDay != "" {
					fmt.Fprintf(&b, " (%s / %s)", sc.Location, sc.TimeOfDay)
				}
				b.WriteString("\n")
				if sc.Summary != "" {
					fmt.Fprintf(&b, "%s\n", sc.Summary)
				}
				if dn := sc.DirectorNotes; dn != nil && !dn.IsZero() {
					b.WriteString("- **Director Notes**: ")
					var notes []string
					if dn.ShotSize != "" {
						notes = append(notes, "Shot="+dn.ShotSize)
					}
					if dn.CameraAngle != "" {
						notes = append(notes, "Angle="+dn.CameraAngle)
					}
					if dn.CameraMovement != "" {
						notes = append(notes, "Move="+dn.CameraMovement)
					}
					if dn.LightingMood != "" {
						notes = append(notes, "Lighting="+dn.LightingMood)
					}
					if dn.ColorPalette != "" {
						notes = append(notes, "Palette="+dn.ColorPalette)
					}
					if dn.ActingDirection != "" {
						notes = append(notes, "Acting="+dn.ActingDirection)
					}
					if dn.TransitionOut != "" {
						notes = append(notes, "Transition="+dn.TransitionOut)
					}
					if dn.ContinuityNotes != "" {
						notes = append(notes, "Continuity="+dn.ContinuityNotes)
					}
					b.WriteString(strings.Join(notes, " · ") + "\n")
				}
				for _, bt := range sc.Beats {
					fmt.Fprintf(&b, "- **%s** (%ds): %s\n", bt.Code, bt.DurationSec, bt.Description)
					for _, d := range bt.Dialogues {
						deliv := string(d.Delivery)
						if deliv == "" {
							deliv = string(domainstudio.DeliverySpoken)
						}
						fmt.Fprintf(&b, "  - Dialogue [%s] **%s**: %q\n", deliv, d.Speaker, d.Line)
					}
					for _, n := range bt.Narrations {
						kind := string(n.Kind)
						if kind == "" {
							kind = string(domainstudio.NarrationKindNarration)
						}
						fmt.Fprintf(&b, "  - %s (%s): %q\n", strings.ToUpper(kind), n.Tone, n.Text)
					}
				}
				b.WriteString("\n")
			}
		}
	}

	if len(assets) > 0 {
		b.WriteString("## Asset Bible Reference Profiles\n\n")
		for _, a := range assets {
			fmt.Fprintf(&b, "- **%s** (`%s` · %s): %s\n", a.CodeTag, a.Kind, a.Name, a.Description)
			if p := a.ReferenceProfile; p != nil && !p.IsZero() && p.ReferenceCallout != "" {
				fmt.Fprintf(&b, "  - Callout: %s\n", p.ReferenceCallout)
			}
		}
		b.WriteString("\n")
	}

	if len(shots) > 0 {
		b.WriteString("## Shot List\n\n")
		for _, sh := range shots {
			fmt.Fprintf(&b, "### Shot #%02d [%s] — %s (%ds · %s)\n", sh.Seq, sh.SceneCode, sh.Title, sh.DurationSec, sh.ShotMode)
			if len(sh.RefAssetTags) > 0 {
				fmt.Fprintf(&b, "- **Refs**: %s\n", strings.Join(sh.RefAssetTags, ", "))
			}
			if dn := sh.DirectorNotes; dn != nil && !dn.IsZero() {
				fmt.Fprintf(&b, "- **Cinematography**: %s\n", firstNonEmpty(formatDirectorNotesForStill(dn)+"; "+formatDirectorNotesForMotion(dn), ""))
			}
			if sh.NarrationText != "" {
				kind := firstNonEmpty(string(sh.NarrationKind), string(domainstudio.NarrationKindNarration))
				fmt.Fprintf(&b, "- **%s** (%s): %q\n", strings.ToUpper(kind), sh.NarrationTone, sh.NarrationText)
			}
			for _, d := range sh.Dialogues {
				deliv := firstNonEmpty(string(d.Delivery), string(domainstudio.DeliverySpoken))
				fmt.Fprintf(&b, "- **Dialogue [%s] %s**: %q\n", deliv, d.Speaker, d.Line)
			}
			b.WriteString("\n")
		}
	}

	return b.String()
}
