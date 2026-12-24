package studio

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"app/internal/apperr"
	"app/internal/contracts"
	domainmedia "app/internal/domain/mediagen"
	domainstudio "app/internal/domain/studio"
	"app/internal/engine"
	"app/internal/progress"
)

var shotPromptPackageSchema = json.RawMessage(`{
	"type": "object",
	"additionalProperties": false,
	"required": ["production_mode", "shots"],
	"properties": {
		"episode_title": {"type": "string"},
		"production_mode": {"type": "string", "enum": ["storyboard_i2v", "r2v"]},
		"shots": {
			"type": "array",
			"items": {
				"type": "object",
				"required": ["seq", "scene_code", "title", "shot_mode", "duration_sec", "image_prompt", "video_prompt"],
				"properties": {
					"seq": {"type": "integer"},
					"scene_code": {"type": "string"},
					"title": {"type": "string"},
					"shot_mode": {"type": "string", "enum": ["single", "grid_2x2", "grid_3x3", "r2v"]},
					"duration_sec": {"type": "integer"},
					"image_prompt": {"type": "string"},
					"video_prompt": {"type": "string"},
					"director_notes": {
						"type": "object",
						"properties": {
							"shot_size": {"type": "string"},
							"camera_angle": {"type": "string"},
							"camera_movement": {"type": "string"},
							"lighting_mood": {"type": "string"},
							"color_palette": {"type": "string"},
							"acting_direction": {"type": "string"},
							"transition_out": {"type": "string"},
							"continuity_notes": {"type": "string"}
						}
					},
					"narration_text": {"type": "string"},
					"narration_kind": {"type": "string", "enum": ["narration", "commentary"]},
					"narration_tone": {"type": "string"},
					"ref_asset_tags": {"type": "array", "items": {"type": "string"}},
					"dialogues": {
						"type": "array",
						"items": {
							"type": "object",
							"required": ["speaker", "line"],
							"properties": {
								"speaker": {"type": "string"},
								"line": {"type": "string"},
								"emotion": {"type": "string"},
								"cue": {"type": "string"},
								"delivery": {"type": "string", "enum": ["spoken", "whisper", "shout", "inner_thought", "off_screen"]}
							}
						}
					}
				}
			}
		}
	}
}`)

// NewAuthorShotPromptsNode builds the tool.author_shot_prompts workflow node.
func NewAuthorShotPromptsNode(opts Options) engine.Node {
	opts.StudioConfig = withStudioDefaults(opts.StudioConfig)
	spec := engine.Spec{
		Type:        NodeTypeAuthorShotPrompts,
		Provider:    studioProviderID,
		Label:       "Shot Prompt Author",
		Description: "Convert a normalized script and asset bible into an ordered storyboard shot list with tailored image_prompt, video_prompt, @Tag references, dialogue, and narration text",
		Inputs: []engine.Port{
			{Name: "normalized_script_json", Label: "Normalized script JSON", Type: engine.PortText},
			{Name: "asset_bible_json", Label: "Asset bible JSON (optional)", Type: engine.PortText, Optional: true},
		},
		Outputs: []engine.Port{
			{Name: "shots_json", Label: "Storyboard shots JSON", Type: engine.PortText},
		},
		Params: []engine.Param{
			{
				Name:    "production_mode",
				Label:   "Production mode (storyboard_i2v or r2v)",
				Kind:    engine.ParamSelect,
				Options: optionStrings(domainstudio.ProductionModes()),
				Default: string(domainstudio.ModeStoryboardI2V),
			},
			{
				Name:    "shot_mode_default",
				Label:   "Default shot framing mode",
				Kind:    engine.ParamSelect,
				Options: optionStrings(domainstudio.ShotModes()),
				Default: string(domainstudio.ShotModeSingle),
			},
			{
				Name:    "default_duration_sec",
				Label:   "Default shot duration (s)",
				Kind:    engine.ParamInteger,
				Min:     domainstudio.MinShotDurationSec,
				Max:     opts.StudioConfig.MaxShotDurationSec,
				Default: strconv.Itoa(opts.StudioConfig.DefaultShotDurationSec),
			},
			{Name: "target_video_provider", Label: "Target video provider ID (optional)", Kind: engine.ParamText},
			{Name: "audio_strategy", Label: "Audio strategy (hybrid, tts_dub, native_audio)", Kind: engine.ParamSelect, Options: optionStrings(domainstudio.AudioStrategies()), Default: string(domainstudio.AudioStrategyHybrid)},
			{Name: "style_prompt", Label: "Visual style prompt (optional)", Kind: engine.ParamText},
			{Name: "model", Label: "Text LLM model (empty = Auto default)", Kind: engine.ParamText},
			{Name: "project_dir", Label: "Episode or project directory (optional)", Kind: engine.ParamText, Role: engine.ParamRoleOutputDir},
		},
	}

	return engine.Typed(spec, func(ctx context.Context, in contracts.AuthorShotPromptsInput) (contracts.AuthorShotPromptsOutput, error) {
		if opts.TextGen == nil {
			return contracts.AuthorShotPromptsOutput{}, apperr.Unavailable("Text generation service is unavailable")
		}
		scriptRaw := strings.TrimSpace(in.NormalizedScriptJSON)
		if scriptRaw == "" {
			return contracts.AuthorShotPromptsOutput{}, apperr.Validation("normalized_script_json is required")
		}
		if !json.Valid([]byte(scriptRaw)) {
			return contracts.AuthorShotPromptsOutput{}, apperr.Validation("normalized_script_json must be valid JSON")
		}
		bibleRaw := strings.TrimSpace(in.AssetBibleJSON)
		if bibleRaw != "" && !json.Valid([]byte(bibleRaw)) {
			return contracts.AuthorShotPromptsOutput{}, apperr.Validation("asset_bible_json must be valid JSON")
		}

		prodMode := domainstudio.ProductionMode(strings.TrimSpace(in.ProductionMode))
		if prodMode == "" {
			prodMode = domainstudio.ModeStoryboardI2V
		}
		if err := domainstudio.ValidateProductionMode(prodMode); err != nil {
			return contracts.AuthorShotPromptsOutput{}, err
		}

		shotModeDef := domainstudio.ShotMode(strings.TrimSpace(in.ShotModeDefault))
		if shotModeDef == "" {
			if prodMode == domainstudio.ModeR2V {
				shotModeDef = domainstudio.ShotModeR2V
			} else {
				shotModeDef = domainstudio.ShotModeSingle
			}
		}
		if err := domainstudio.ValidateShotMode(shotModeDef); err != nil {
			return contracts.AuthorShotPromptsOutput{}, err
		}

		defaultDur := opts.StudioConfig.DefaultShotDurationSec
		maxDur := opts.StudioConfig.MaxShotDurationSec
		if in.DefaultDurationSec != 0 {
			if in.DefaultDurationSec < domainstudio.MinShotDurationSec || in.DefaultDurationSec > maxDur {
				return contracts.AuthorShotPromptsOutput{}, apperr.Validation(fmt.Sprintf("default_duration_sec must be between %d and %d", domainstudio.MinShotDurationSec, maxDur)).
					WithMsg("errors.studio.invalid_duration", map[string]any{"min": domainstudio.MinShotDurationSec, "max": maxDur})
			}
			defaultDur = in.DefaultDurationSec
		}

		var script domainstudio.NormalizedScript
		if err := json.Unmarshal([]byte(scriptRaw), &script); err != nil {
			return contracts.AuthorShotPromptsOutput{}, apperr.Validation("normalized_script_json must be a valid NormalizedScript JSON object")
		}

		targetProvider := strings.TrimSpace(in.TargetVideoProvider)
		audioStrategy := strings.TrimSpace(in.AudioStrategy)
		if audioStrategy == "" {
			audioStrategy = string(domainstudio.AudioStrategyHybrid)
		}
		var allowedDurHint string
		if len(in.AllowedDurations) > 0 {
			ds := make([]string, len(in.AllowedDurations))
			for i, d := range in.AllowedDurations {
				ds[i] = strconv.Itoa(d)
			}
			allowedDurHint = " STRICTLY pick duration_sec from the target video model's allowed durations: [" + strings.Join(ds, ", ") + "]."
		}

		sysPrompt := fmt.Sprintf("You are an AI cinematography supervisor. Transform every beat of the normalized script into concrete, sequential video shots. "+
			"Strictly separate Still vs Motion and populate director_notes (shot_size, camera_angle, camera_movement, lighting_mood, color_palette, acting_direction, transition_out, continuity_notes) on every shot: "+
			"(1) image_prompt: static English keyframe composition ONLY (framing, character pose, wardrobe, facial expression, setting, lighting, @Tags; no camera motion or transition instructions); "+
			"(2) video_prompt: motion ONLY (camera movement, character acting beats, physics, lip/speech cues matching audio_strategy=%s and target_video_provider=%s); NEVER use edit-trigger verbs (replace, change, remove, delete, modify, extend, continue) in video_prompt—describe target motion narratively instead; "+
			"NEVER include background music (BGM), subtitle/caption text, or watermark instructions in image_prompt or video_prompt; "+
			"(3) ref_asset_tags matching canonical @Tags in the asset bible; "+
			"(4) classify every dialogue line with delivery (spoken, whisper, shout, inner_thought, off_screen) and every narration with narration_kind (narration or commentary) and narration_tone; keep narration_text and dialogues verbatim in the original script language, and NEVER put both narration_text and dialogues on the same shot. "+
			"Keep duration_sec realistic (%d-%d seconds per shot, default %ds).%s",
			audioStrategy, targetProvider, domainstudio.MinShotDurationSec, maxDur, defaultDur, allowedDurHint)

		sceneChunks := chunkNormalizedScenesByBeats(script.Scenes, opts.StudioConfig.AuthorShotsChunkBeats)
		modelRef := strings.TrimSpace(in.Model)
		stylePrompt := strings.TrimSpace(in.StylePrompt)

		var (
			pkg      domainstudio.ShotPromptPackage
			provider string
			model    string
			err      error
		)
		if len(sceneChunks) <= 1 {
			progress.Report(ctx, progress.Update{
				Percent: 15,
				Message: "Authoring storyboard and video prompts…",
				Key:     "studio.progress.author_shots",
			})
			userPrompt := fmt.Sprintf("Production Mode: %s\nDefault Shot Mode: %s\nDefault Shot Duration (s): %d\nStyle Prompt: %s\n\nNormalized Script JSON:\n%s\n\nAsset Bible JSON:\n%s",
				prodMode, shotModeDef, defaultDur, stylePrompt, scriptRaw, bibleRaw)
			pkg, provider, model, err = callAuthorShotsLLM(ctx, opts.TextGen, modelRef, sysPrompt, userPrompt)
			if err != nil {
				return contracts.AuthorShotPromptsOutput{}, err
			}
		} else {
			pkg, provider, model, err = runChunkedAuthorShots(ctx, opts.TextGen, modelRef, sysPrompt, prodMode, shotModeDef, defaultDur, stylePrompt, bibleRaw, script, sceneChunks)
			if err != nil {
				return contracts.AuthorShotPromptsOutput{}, err
			}
		}

		pkg.ProductionMode = prodMode
		for i := range pkg.Shots {
			pkg.Shots[i].Seq = i + 1
			if pkg.Shots[i].ShotMode == "" {
				pkg.Shots[i].ShotMode = shotModeDef
			}
			if pkg.Shots[i].Status == "" {
				pkg.Shots[i].Status = domainstudio.ShotPending
			}
			pkg.Shots[i].NormalizeWithDefaultDuration(defaultDur)
			if pkg.Shots[i].DurationSec > maxDur {
				pkg.Shots[i].DurationSec = maxDur
			}
			if len(in.AllowedDurations) > 0 && !slices.Contains(in.AllowedDurations, pkg.Shots[i].DurationSec) {
				best := in.AllowedDurations[0]
				bestDiff := best - pkg.Shots[i].DurationSec
				if bestDiff < 0 {
					bestDiff = -bestDiff
				}
				for _, c := range in.AllowedDurations[1:] {
					d := c - pkg.Shots[i].DurationSec
					if d < 0 {
						d = -d
					}
					if d < bestDiff {
						best = c
						bestDiff = d
					}
				}
				pkg.Shots[i].DurationSec = best
			}
			if strings.TrimSpace(pkg.Shots[i].NarrationText) != "" && len(pkg.Shots[i].Dialogues) > 0 {
				pkg.Shots[i].NarrationText = ""
			}
		}

		pretty, err := json.MarshalIndent(pkg, "", "  ")
		if err != nil {
			return contracts.AuthorShotPromptsOutput{}, apperr.Internal(err)
		}

		shotsPath, err := writeProjectArtifact(ctx, opts, in.ProjectDir, "storyboard", "shots.json", append(pretty, '\n'))
		if err != nil {
			return contracts.AuthorShotPromptsOutput{}, err
		}

		progress.Report(ctx, progress.Update{
			Percent: 100,
			Message: "Shot prompts authored",
			Key:     "studio.progress.done",
		})

		return contracts.AuthorShotPromptsOutput{
			ShotsJSON: string(pretty),
			ShotsPath: shotsPath,
			ShotCount: len(pkg.Shots),
			Provider:  provider,
			Model:     model,
		}, nil
	})
}

func runChunkedAuthorShots(
	ctx context.Context,
	textGen TextGenerator,
	modelRef, sysPrompt string,
	prodMode domainstudio.ProductionMode,
	shotModeDef domainstudio.ShotMode,
	defaultDur int,
	stylePrompt, bibleRaw string,
	script domainstudio.NormalizedScript,
	sceneChunks [][]domainstudio.Scene,
) (domainstudio.ShotPromptPackage, string, string, error) {
	var (
		merged       domainstudio.ShotPromptPackage
		lastProvider string
		lastModel    string
	)

	for i, scenes := range sceneChunks {
		if err := ctx.Err(); err != nil {
			return domainstudio.ShotPromptPackage{}, "", "", err
		}
		reportChunkProgress(ctx, i, len(sceneChunks), "studio.progress.author_shots", "Authoring storyboard and video prompts")

		chunkScript := domainstudio.NormalizedScript{
			Title:       script.Title,
			Genre:       script.Genre,
			AspectRatio: script.AspectRatio,
			Logline:     script.Logline,
			Language:    script.Language,
			Characters:  script.Characters,
			Scenes:      scenes,
		}
		chunkJSON, err := json.Marshal(chunkScript)
		if err != nil {
			return domainstudio.ShotPromptPackage{}, "", "", apperr.Internal(err)
		}

		startSeq := len(merged.Shots) + 1
		var b strings.Builder
		fmt.Fprintf(&b, "Production Mode: %s\nDefault Shot Mode: %s\nDefault Shot Duration (s): %d\nStyle Prompt: %s\nChunk: %d/%d\nStarting Seq Offset: %d\n",
			prodMode, shotModeDef, defaultDur, stylePrompt, i+1, len(sceneChunks), startSeq)
		if i > 0 && len(merged.Shots) > 0 {
			tailStart := max(0, len(merged.Shots)-2)
			b.WriteString("\nPrevious Chunk Tail (maintain visual and narrative continuity):\n")
			for _, sh := range merged.Shots[tailStart:] {
				fmt.Fprintf(&b, "- Seq %d | scene_code: %s | title: %s | video_prompt: %s\n",
					sh.Seq, sh.SceneCode, sh.Title, truncateRunes(sh.VideoPrompt, 160))
			}
		}
		fmt.Fprintf(&b, "\nNormalized Script Chunk JSON:\n%s\n\nAsset Bible JSON:\n%s", string(chunkJSON), bibleRaw)

		chunkPkg, prov, mod, err := callAuthorShotsLLM(ctx, textGen, modelRef, sysPrompt, b.String())
		if err != nil {
			return domainstudio.ShotPromptPackage{}, "", "", err
		}
		if prov != "" {
			lastProvider = prov
		}
		if mod != "" {
			lastModel = mod
		}
		if strings.TrimSpace(merged.EpisodeTitle) == "" && strings.TrimSpace(chunkPkg.EpisodeTitle) != "" {
			merged.EpisodeTitle = strings.TrimSpace(chunkPkg.EpisodeTitle)
		}
		for _, sh := range chunkPkg.Shots {
			sh.Seq = len(merged.Shots) + 1
			merged.Shots = append(merged.Shots, sh)
		}
	}

	progress.Report(ctx, progress.Update{
		Percent: 90,
		Message: "Finalizing storyboard shot list…",
		Key:     "studio.progress.author_shots",
	})

	return merged, lastProvider, lastModel, nil
}

func callAuthorShotsLLM(
	ctx context.Context,
	textGen TextGenerator,
	modelRef, sysPrompt, userPrompt string,
) (domainstudio.ShotPromptPackage, string, string, error) {
	res, err := textGen.GenerateText(ctx, domainmedia.TextRequest{
		ModelRef:       modelRef,
		SystemPrompt:   sysPrompt,
		UserPrompt:     userPrompt,
		JSONSchemaName: "shot_prompt_package",
		JSONSchema:     shotPromptPackageSchema,
	})
	if err != nil {
		return domainstudio.ShotPromptPackage{}, "", "", err
	}
	var pkg domainstudio.ShotPromptPackage
	if err := json.Unmarshal(res.ParsedJSON, &pkg); err != nil {
		return domainstudio.ShotPromptPackage{}, "", "", apperr.Wrap(apperr.CodeUnavailable, "Failed to decode shots JSON", err).
			WithMsg("errors.studio.llm_invalid_json", nil)
	}
	return pkg, res.Provider, res.Model, nil
}
