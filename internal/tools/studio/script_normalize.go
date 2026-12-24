package studio

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"app/internal/apperr"
	"app/internal/contracts"
	domainmedia "app/internal/domain/mediagen"
	domainstudio "app/internal/domain/studio"
	"app/internal/engine"
	"app/internal/progress"
)

var normalizedScriptSchema = json.RawMessage(`{
	"type": "object",
	"additionalProperties": false,
	"required": ["title", "genre", "aspect_ratio", "logline", "scenes"],
	"properties": {
		"title": {"type": "string"},
		"genre": {"type": "string", "enum": ["drama", "narration"]},
		"aspect_ratio": {"type": "string"},
		"logline": {"type": "string"},
		"language": {"type": "string"},
		"characters": {"type": "array", "items": {"type": "string"}},
		"scenes": {
			"type": "array",
			"items": {
				"type": "object",
				"required": ["code", "title", "beats"],
				"properties": {
					"code": {"type": "string"},
					"title": {"type": "string"},
					"location": {"type": "string"},
					"time_of_day": {"type": "string"},
					"summary": {"type": "string"},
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
					"beats": {
						"type": "array",
						"items": {
							"type": "object",
							"required": ["code", "description", "duration_sec"],
							"properties": {
								"code": {"type": "string"},
								"description": {"type": "string"},
								"visual_hint": {"type": "string"},
								"camera_hint": {"type": "string"},
								"duration_sec": {"type": "integer"},
								"asset_tags": {"type": "array", "items": {"type": "string"}},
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
								},
								"narrations": {
									"type": "array",
									"items": {
										"type": "object",
										"required": ["text"],
										"properties": {
											"text": {"type": "string"},
											"kind": {"type": "string", "enum": ["narration", "commentary"]},
											"tone": {"type": "string"},
											"estimated_sec": {"type": "number"}
										}
									}
								}
							}
						}
					}
				}
			}
		}
	}
}`)

// NewScriptNormalizeNode builds the tool.script_normalize workflow node.
func NewScriptNormalizeNode(opts Options) engine.Node {
	opts.StudioConfig = withStudioDefaults(opts.StudioConfig)
	spec := engine.Spec{
		Type:        NodeTypeScriptNormalize,
		Provider:    studioProviderID,
		Label:       "Screenplay Normalizer",
		Description: "Parse a raw screenplay or narration script into structured scenes, visual beats, dialogue lines, and narration segments",
		Inputs: []engine.Port{
			{Name: "raw_script", Label: "Raw screenplay text", Type: engine.PortText},
		},
		Outputs: []engine.Port{
			{Name: "normalized_script_json", Label: "Normalized script JSON", Type: engine.PortText},
		},
		Params: []engine.Param{
			{
				Name:    "genre",
				Label:   "Genre (drama or narration)",
				Kind:    engine.ParamSelect,
				Options: optionStrings(domainstudio.Genres()),
				Default: string(domainstudio.GenreDrama),
			},
			{Name: "episode_title", Label: "Episode title (optional)", Kind: engine.ParamText},
			{
				Name:    "aspect_ratio",
				Label:   "Target aspect ratio",
				Kind:    engine.ParamSelect,
				Options: domainmedia.VideoAspectRatios(),
				Default: domainmedia.DefaultVideoAspectRatio,
			},
			{Name: "script_language", Label: "Script language (e.g. vi, en)", Kind: engine.ParamText},
			{Name: "model", Label: "Text LLM model (empty = Auto default)", Kind: engine.ParamText},
			{Name: "project_dir", Label: "Episode or project directory (optional)", Kind: engine.ParamText, Role: engine.ParamRoleOutputDir},
		},
	}

	return engine.Typed(spec, func(ctx context.Context, in contracts.ScriptNormalizeInput) (contracts.ScriptNormalizeOutput, error) {
		if opts.TextGen == nil {
			return contracts.ScriptNormalizeOutput{}, apperr.Unavailable("Text generation service is unavailable")
		}
		rawScript := strings.TrimSpace(in.RawScript)
		if rawScript == "" {
			return contracts.ScriptNormalizeOutput{}, apperr.Validation("raw_script is required")
		}

		genre := domainstudio.Genre(strings.TrimSpace(in.Genre))
		if genre == "" {
			genre = domainstudio.GenreDrama
		}
		if err := domainstudio.ValidateGenre(genre); err != nil {
			return contracts.ScriptNormalizeOutput{}, err
		}

		aspect := strings.TrimSpace(in.AspectRatio)
		if aspect == "" {
			aspect = domainmedia.DefaultVideoAspectRatio
		}
		if !slices.Contains(domainmedia.VideoAspectRatios(), aspect) {
			return contracts.ScriptNormalizeOutput{}, apperr.Validation("unsupported aspect_ratio").
				WithMsg("errors.studio.invalid_aspect_ratio", nil)
		}
		title := strings.TrimSpace(in.EpisodeTitle)
		if title == "" {
			title = "Episode 1"
		}

		defaultDur := opts.StudioConfig.DefaultShotDurationSec
		maxDur := opts.StudioConfig.MaxShotDurationSec
		sysPrompt := fmt.Sprintf("You are an expert film director and screenplay structurer. "+
			"Accept any source format (standard screenplay INT./EXT., prose/novel, 2-column AV or timestamped documentary/TVC script, rough outline/treatment, or SRT/transcript) and convert it into a clean, faithful NormalizedScript JSON object. "+
			"Populate scene.director_notes (shot_size, camera_angle, camera_movement, lighting_mood, color_palette, acting_direction, transition_out, continuity_notes) for every scene. "+
			"Hybrid audio separation and speech classification: populate beat.dialogues for character lines with explicit delivery (spoken, whisper, shout, inner_thought, off_screen) and beat.narrations for voiceover segments with explicit kind (narration for storytelling voiceover, commentary for analytical/editorial commentary). "+
			"NEVER set both narrations and dialogues on the same beat—split consecutive narration and dialogue into separate sequential beats. "+
			"Preserve the original human language verbatim in dialogue lines and narration text, and strip production/stage tags such as [SFX], [BGM], [CUT TO], or [V.O.] from spoken lines. "+
			"Split each scene into concise visual beats (typically %d-%d seconds each) respecting natural spoken speech-duration pacing so spoken words fit comfortably within duration_sec. "+
			"Write visual descriptions in clear English and use consistent ASCII @Tag identifiers in beat.asset_tags (e.g. @Hero, @Cafe). "+
			"When Continuity Carryover context is provided for a multi-chunk script, reuse the established character names and @Tags and continue numbering from the requested next scene and beat codes.",
			max(domainstudio.MinShotDurationSec, defaultDur-1), maxDur)

		chunks := splitRawScriptChunks(rawScript, opts.StudioConfig.LongScriptChunkChars)
		modelRef := strings.TrimSpace(in.Model)

		var (
			script   domainstudio.NormalizedScript
			provider string
			model    string
			err      error
		)
		if len(chunks) <= 1 {
			progress.Report(ctx, progress.Update{
				Percent: 15,
				Message: "Analyzing and normalizing screenplay…",
				Key:     "studio.progress.script_normalize",
			})
			script, provider, model, err = runSingleScriptNormalize(ctx, opts.TextGen, modelRef, sysPrompt, genre, title, aspect, rawScript)
			if err != nil {
				return contracts.ScriptNormalizeOutput{}, err
			}
		} else {
			script, provider, model, err = runChunkedScriptNormalize(ctx, opts.TextGen, modelRef, sysPrompt, genre, title, aspect, chunks)
			if err != nil {
				return contracts.ScriptNormalizeOutput{}, err
			}
		}

		if strings.TrimSpace(script.Title) == "" {
			script.Title = title
		}
		script.Genre = genre
		if strings.TrimSpace(script.AspectRatio) == "" {
			script.AspectRatio = aspect
		}
		if strings.TrimSpace(script.Language) == "" && strings.TrimSpace(in.ScriptLanguage) != "" {
			script.Language = strings.TrimSpace(in.ScriptLanguage)
		}

		renumber := len(chunks) > 1
		beatCount := normalizeScriptScenesAndBeats(&script, defaultDur, maxDur, renumber)

		pretty, err := json.MarshalIndent(script, "", "  ")
		if err != nil {
			return contracts.ScriptNormalizeOutput{}, apperr.Internal(err)
		}

		scriptPath, err := writeProjectArtifact(ctx, opts, in.ProjectDir, "script", "normalized_script.json", append(pretty, '\n'))
		if err != nil {
			return contracts.ScriptNormalizeOutput{}, err
		}

		progress.Report(ctx, progress.Update{
			Percent: 100,
			Message: "Script normalized",
			Key:     "studio.progress.done",
		})

		return contracts.ScriptNormalizeOutput{
			NormalizedScriptJSON: string(pretty),
			ScriptPath:           scriptPath,
			SceneCount:           len(script.Scenes),
			BeatCount:            beatCount,
			Provider:             provider,
			Model:                model,
		}, nil
	})
}

func runSingleScriptNormalize(
	ctx context.Context,
	textGen TextGenerator,
	modelRef, sysPrompt string,
	genre domainstudio.Genre,
	title, aspect, rawScript string,
) (domainstudio.NormalizedScript, string, string, error) {
	userPrompt := fmt.Sprintf("Genre: %s\nEpisode Title: %s\nTarget Aspect Ratio: %s\n\nRaw Script:\n%s",
		genre, title, aspect, rawScript)
	return callScriptNormalizeLLM(ctx, textGen, modelRef, sysPrompt, userPrompt)
}

type normalizeBeatSummary struct {
	sceneCode string
	beatCode  string
	beat      domainstudio.Beat
}

func runChunkedScriptNormalize(
	ctx context.Context,
	textGen TextGenerator,
	modelRef, sysPrompt string,
	genre domainstudio.Genre,
	title, aspect string,
	chunks []string,
) (domainstudio.NormalizedScript, string, string, error) {
	var (
		merged           domainstudio.NormalizedScript
		seenCharacters   = make(map[string]bool)
		seenTags         = make(map[string]bool)
		collectedTags    []string
		recentBeats      []normalizeBeatSummary
		runningBeatCount int
		lastProvider     string
		lastModel        string
	)

	for i, chunk := range chunks {
		if err := ctx.Err(); err != nil {
			return domainstudio.NormalizedScript{}, "", "", err
		}
		reportChunkProgress(ctx, i, len(chunks), "studio.progress.script_normalize", "Analyzing and normalizing screenplay")

		var userPrompt string
		if i == 0 {
			userPrompt = fmt.Sprintf("Genre: %s\nEpisode Title: %s\nTarget Aspect Ratio: %s\nChunk: 1/%d\n\nRaw Script Chunk:\n%s",
				genre, title, aspect, len(chunks), chunk)
		} else {
			carryover := formatNormalizeCarryover(merged.Characters, collectedTags, len(merged.Scenes)+1, runningBeatCount+1, recentBeats)
			userPrompt = fmt.Sprintf("Genre: %s\nEpisode Title: %s\nTarget Aspect Ratio: %s\nChunk: %d/%d\n\n%s\n\nRaw Script Chunk:\n%s",
				genre, title, aspect, i+1, len(chunks), carryover, chunk)
		}

		part, prov, mod, err := callScriptNormalizeLLM(ctx, textGen, modelRef, sysPrompt, userPrompt)
		if err != nil {
			return domainstudio.NormalizedScript{}, "", "", err
		}
		if prov != "" {
			lastProvider = prov
		}
		if mod != "" {
			lastModel = mod
		}

		if strings.TrimSpace(merged.Title) == "" && strings.TrimSpace(part.Title) != "" {
			merged.Title = strings.TrimSpace(part.Title)
		}
		if strings.TrimSpace(merged.AspectRatio) == "" && strings.TrimSpace(part.AspectRatio) != "" {
			merged.AspectRatio = strings.TrimSpace(part.AspectRatio)
		}
		if strings.TrimSpace(merged.Logline) == "" && strings.TrimSpace(part.Logline) != "" {
			merged.Logline = strings.TrimSpace(part.Logline)
		}
		if strings.TrimSpace(merged.Language) == "" && strings.TrimSpace(part.Language) != "" {
			merged.Language = strings.TrimSpace(part.Language)
		}

		for _, ch := range part.Characters {
			trimmed := strings.TrimSpace(ch)
			if trimmed == "" {
				continue
			}
			key := strings.ToLower(trimmed)
			if !seenCharacters[key] {
				seenCharacters[key] = true
				merged.Characters = append(merged.Characters, trimmed)
			}
		}

		var chunkBeats []normalizeBeatSummary
		for _, sc := range part.Scenes {
			merged.Scenes = append(merged.Scenes, sc)
			scCode := fmt.Sprintf("S%02d", len(merged.Scenes))
			for _, bt := range sc.Beats {
				runningBeatCount++
				btCode := fmt.Sprintf("B%02d", runningBeatCount)
				for _, tag := range bt.AssetTags {
					norm := domainstudio.NormalizeCodeTag(tag, "")
					if norm == "" {
						continue
					}
					key := strings.ToLower(norm)
					if !seenTags[key] {
						seenTags[key] = true
						collectedTags = append(collectedTags, norm)
					}
				}
				chunkBeats = append(chunkBeats, normalizeBeatSummary{
					sceneCode: scCode,
					beatCode:  btCode,
					beat:      bt,
				})
			}
		}
		if len(chunkBeats) > 0 {
			if len(chunkBeats) > 2 {
				recentBeats = chunkBeats[len(chunkBeats)-2:]
			} else {
				recentBeats = chunkBeats
			}
		}
	}

	progress.Report(ctx, progress.Update{
		Percent: 90,
		Message: "Finalizing normalized screenplay…",
		Key:     "studio.progress.script_normalize",
	})

	return merged, lastProvider, lastModel, nil
}

func formatNormalizeCarryover(characters, tags []string, nextSceneNum, nextBeatNum int, recent []normalizeBeatSummary) string {
	var b strings.Builder
	b.WriteString("Continuity Carryover from Previous Chunks:\n")
	if len(characters) > 0 {
		fmt.Fprintf(&b, "- Existing Characters: %s\n", strings.Join(characters, ", "))
	} else {
		b.WriteString("- Existing Characters: (none yet)\n")
	}
	if len(tags) > 0 {
		fmt.Fprintf(&b, "- Existing @Tags: %s\n", strings.Join(tags, ", "))
	} else {
		b.WriteString("- Existing @Tags: (none yet)\n")
	}
	fmt.Fprintf(&b, "- Next Codes: start new scenes at S%02d and new beats at B%02d.\n", nextSceneNum, nextBeatNum)
	if len(recent) > 0 {
		b.WriteString("- Summary of Last 2 Beats of Previous Chunk:\n")
		for _, r := range recent {
			desc := truncateRunes(r.beat.Description, 180)
			if len(r.beat.Dialogues) > 0 {
				d := r.beat.Dialogues[len(r.beat.Dialogues)-1]
				fmt.Fprintf(&b, "  * [%s/%s] %s (Dialogue %s: %q)\n", r.sceneCode, r.beatCode, desc, d.Speaker, truncateRunes(d.Line, 100))
			} else if len(r.beat.Narrations) > 0 {
				n := r.beat.Narrations[len(r.beat.Narrations)-1]
				fmt.Fprintf(&b, "  * [%s/%s] %s (Narration: %q)\n", r.sceneCode, r.beatCode, desc, truncateRunes(n.Text, 100))
			} else {
				fmt.Fprintf(&b, "  * [%s/%s] %s\n", r.sceneCode, r.beatCode, desc)
			}
		}
	}
	return strings.TrimRight(b.String(), "\n")
}

func callScriptNormalizeLLM(
	ctx context.Context,
	textGen TextGenerator,
	modelRef, sysPrompt, userPrompt string,
) (domainstudio.NormalizedScript, string, string, error) {
	res, err := textGen.GenerateText(ctx, domainmedia.TextRequest{
		ModelRef:       modelRef,
		SystemPrompt:   sysPrompt,
		UserPrompt:     userPrompt,
		JSONSchemaName: "normalized_script",
		JSONSchema:     normalizedScriptSchema,
	})
	if err != nil {
		return domainstudio.NormalizedScript{}, "", "", err
	}
	var script domainstudio.NormalizedScript
	if err := json.Unmarshal(res.ParsedJSON, &script); err != nil {
		return domainstudio.NormalizedScript{}, "", "", apperr.Wrap(apperr.CodeUnavailable, "Failed to decode normalized script JSON", err).
			WithMsg("errors.studio.llm_invalid_json", nil)
	}
	return script, res.Provider, res.Model, nil
}

func normalizeScriptScenesAndBeats(script *domainstudio.NormalizedScript, defaultDur, maxDur int, forceRenumber bool) int {
	beatCount := 0
	for si := range script.Scenes {
		if forceRenumber || strings.TrimSpace(script.Scenes[si].Code) == "" {
			script.Scenes[si].Code = fmt.Sprintf("S%02d", si+1)
		}
		for bi := range script.Scenes[si].Beats {
			beatCount++
			if forceRenumber || strings.TrimSpace(script.Scenes[si].Beats[bi].Code) == "" {
				script.Scenes[si].Beats[bi].Code = fmt.Sprintf("B%02d", beatCount)
			}
			if script.Scenes[si].Beats[bi].DurationSec <= 0 {
				script.Scenes[si].Beats[bi].DurationSec = defaultDur
			} else if script.Scenes[si].Beats[bi].DurationSec > maxDur {
				script.Scenes[si].Beats[bi].DurationSec = maxDur
			}
		}
	}
	return beatCount
}
