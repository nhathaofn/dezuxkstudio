package studio

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"app/internal/apperr"
	"app/internal/contracts"
	domainmedia "app/internal/domain/mediagen"
	domainstudio "app/internal/domain/studio"
	"app/internal/engine"
	"app/internal/progress"
)

var assetBibleSchema = json.RawMessage(`{
	"type": "object",
	"additionalProperties": false,
	"required": ["assets"],
	"properties": {
		"style_prompt": {"type": "string"},
		"assets": {
			"type": "array",
			"items": {
				"type": "object",
				"required": ["kind", "name", "code_tag", "description", "prompt"],
				"properties": {
					"kind": {"type": "string", "enum": ["character", "scene", "prop"]},
					"name": {"type": "string"},
					"code_tag": {"type": "string"},
					"description": {"type": "string"},
					"prompt": {"type": "string"},
					"reference_profile": {
						"type": "object",
						"properties": {
							"sheet_layout": {"type": "string"},
							"identity_anchors": {"type": "string"},
							"face_details": {"type": "string"},
							"outfit_details": {"type": "string"},
							"material_details": {"type": "string"},
							"reference_callout": {"type": "string"},
							"negative_rules": {"type": "array", "items": {"type": "string"}}
						}
					}
				}
			}
		}
	}
}`)

// NewExtractAssetsNode builds the tool.extract_assets workflow node.
func NewExtractAssetsNode(opts Options) engine.Node {
	opts.StudioConfig = withStudioDefaults(opts.StudioConfig)
	spec := engine.Spec{
		Type:        NodeTypeExtractAssets,
		Provider:    studioProviderID,
		Label:       "Asset Bible Extractor",
		Description: "Extract recurring characters, scenes/locations, and key props with consistent @Tags and reference-sheet image prompts from a normalized script",
		Inputs: []engine.Port{
			{Name: "normalized_script_json", Label: "Normalized script JSON", Type: engine.PortText},
		},
		Outputs: []engine.Port{
			{Name: "asset_bible_json", Label: "Asset bible JSON", Type: engine.PortText},
		},
		Params: []engine.Param{
			{Name: "style_prompt", Label: "Visual style bible prompt (optional)", Kind: engine.ParamText},
			{Name: "model", Label: "Text LLM model (empty = Auto default)", Kind: engine.ParamText},
			{Name: "project_dir", Label: "Episode or project directory (optional)", Kind: engine.ParamText, Role: engine.ParamRoleOutputDir},
		},
	}

	return engine.Typed(spec, func(ctx context.Context, in contracts.ExtractAssetsInput) (contracts.ExtractAssetsOutput, error) {
		if opts.TextGen == nil {
			return contracts.ExtractAssetsOutput{}, apperr.Unavailable("Text generation service is unavailable")
		}
		scriptRaw := strings.TrimSpace(in.NormalizedScriptJSON)
		if scriptRaw == "" {
			return contracts.ExtractAssetsOutput{}, apperr.Validation("normalized_script_json is required")
		}
		if !json.Valid([]byte(scriptRaw)) {
			return contracts.ExtractAssetsOutput{}, apperr.Validation("normalized_script_json must be valid JSON")
		}

		var script domainstudio.NormalizedScript
		if err := json.Unmarshal([]byte(scriptRaw), &script); err != nil {
			return contracts.ExtractAssetsOutput{}, apperr.Validation("normalized_script_json must be a valid NormalizedScript JSON object")
		}

		sysPrompt := "You are a film production designer creating a visual Asset Bible. " +
			"Extract every distinct recurring character, scene/location, and important prop from the normalized script. " +
			"Skip one-off unnamed background extras, and reuse any already-extracted canonical @Tags listed in the prompt without emitting duplicates. " +
			"Assign a unique ASCII @Tag to each asset (e.g. @Minh, @OldCafe, @SilverKey). " +
			"Populate reference_profile for EVERY asset (sheet_layout, identity_anchors, face_details, outfit_details, material_details, reference_callout, negative_rules). " +
			"MANDATORY 1-Sheet Standard for characters (sheet_layout='character_sheet_1img'): write a single composite English reference sheet prompt combining a crisp close-up facial portrait (front and three-quarter profile) AND 3 full-body turnaround views from the neck down WITHOUT head (front, side, back) focusing strictly on outfit silhouette, fabrics, footwear, and body proportions; MUST specify plain solid neutral light-gray studio background, no background scenery, no text, no labels, no watermark, no unrelated props, tools, or extra objects. " +
			"MANDATORY Standard for props (sheet_layout='prop_3view'): 3 clean angles (front, three-quarter, detail close-up) on plain solid neutral studio background, no human hands, no text, no labels, no watermark, no background scenery. " +
			"MANDATORY Standard for scenes (sheet_layout='scene_establishing'): clean establishing environment frame with fixed lighting and time of day, completely empty of characters/people, no text or signage typos, no watermark. " +
			"Incorporate the provided visual style prompt when present."

		sceneChunks := chunkNormalizedScenesByScenes(script.Scenes, opts.StudioConfig.ExtractAssetsChunkScenes)
		modelRef := strings.TrimSpace(in.Model)
		styleInput := strings.TrimSpace(in.StylePrompt)

		var (
			pkg      domainstudio.AssetBiblePackage
			provider string
			model    string
			err      error
		)
		if len(sceneChunks) <= 1 {
			progress.Report(ctx, progress.Update{
				Percent: 15,
				Message: "Extracting characters, scenes, and props…",
				Key:     "studio.progress.extract_assets",
			})
			userPrompt := fmt.Sprintf("Visual Style Prompt: %s\n\nNormalized Script JSON:\n%s", styleInput, scriptRaw)
			chunkPkg, prov, mod, callErr := callExtractAssetsLLM(ctx, opts.TextGen, modelRef, sysPrompt, userPrompt)
			if callErr != nil {
				return contracts.ExtractAssetsOutput{}, callErr
			}
			provider, model = prov, mod
			pkg.StylePrompt = strings.TrimSpace(chunkPkg.StylePrompt)
			pkg.Assets = appendUniqueAssets(make(map[string]bool, len(chunkPkg.Assets)), nil, chunkPkg.Assets)
		} else {
			pkg, provider, model, err = runChunkedExtractAssets(ctx, opts.TextGen, modelRef, sysPrompt, styleInput, script, sceneChunks)
			if err != nil {
				return contracts.ExtractAssetsOutput{}, err
			}
		}

		if styleInput != "" && strings.TrimSpace(pkg.StylePrompt) == "" {
			pkg.StylePrompt = styleInput
		}

		pretty, err := json.MarshalIndent(pkg, "", "  ")
		if err != nil {
			return contracts.ExtractAssetsOutput{}, apperr.Internal(err)
		}

		assetsPath, err := writeProjectArtifact(ctx, opts, in.ProjectDir, "assets", "asset_bible.json", append(pretty, '\n'))
		if err != nil {
			return contracts.ExtractAssetsOutput{}, err
		}

		progress.Report(ctx, progress.Update{
			Percent: 100,
			Message: "Asset bible extracted",
			Key:     "studio.progress.done",
		})

		return contracts.ExtractAssetsOutput{
			AssetBibleJSON: string(pretty),
			AssetsPath:     assetsPath,
			AssetCount:     len(pkg.Assets),
			Provider:       provider,
			Model:          model,
		}, nil
	})
}

func runChunkedExtractAssets(
	ctx context.Context,
	textGen TextGenerator,
	modelRef, sysPrompt, styleInput string,
	script domainstudio.NormalizedScript,
	sceneChunks [][]domainstudio.Scene,
) (domainstudio.AssetBiblePackage, string, string, error) {
	var (
		merged       domainstudio.AssetBiblePackage
		seenTags     = make(map[string]bool)
		lastProvider string
		lastModel    string
	)

	for i, scenes := range sceneChunks {
		if err := ctx.Err(); err != nil {
			return domainstudio.AssetBiblePackage{}, "", "", err
		}
		reportChunkProgress(ctx, i, len(sceneChunks), "studio.progress.extract_assets", "Extracting characters, scenes, and props")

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
			return domainstudio.AssetBiblePackage{}, "", "", apperr.Internal(err)
		}

		var b strings.Builder
		fmt.Fprintf(&b, "Visual Style Prompt: %s\nChunk: %d/%d\n", styleInput, i+1, len(sceneChunks))
		if i > 0 && len(merged.Assets) > 0 {
			b.WriteString("\nAlready Extracted Assets (reuse these canonical @Tags; skip 1-off background extras and avoid duplicates):\n")
			for _, a := range merged.Assets {
				fmt.Fprintf(&b, "- %s | %s | %s\n", a.Kind, a.Name, a.CodeTag)
			}
		}
		fmt.Fprintf(&b, "\nNormalized Script Chunk JSON:\n%s", string(chunkJSON))

		chunkPkg, prov, mod, err := callExtractAssetsLLM(ctx, textGen, modelRef, sysPrompt, b.String())
		if err != nil {
			return domainstudio.AssetBiblePackage{}, "", "", err
		}
		if prov != "" {
			lastProvider = prov
		}
		if mod != "" {
			lastModel = mod
		}
		if strings.TrimSpace(merged.StylePrompt) == "" && strings.TrimSpace(chunkPkg.StylePrompt) != "" {
			merged.StylePrompt = strings.TrimSpace(chunkPkg.StylePrompt)
		}
		merged.Assets = appendUniqueAssets(seenTags, merged.Assets, chunkPkg.Assets)
	}

	progress.Report(ctx, progress.Update{
		Percent: 90,
		Message: "Finalizing asset bible…",
		Key:     "studio.progress.extract_assets",
	})

	return merged, lastProvider, lastModel, nil
}

func callExtractAssetsLLM(
	ctx context.Context,
	textGen TextGenerator,
	modelRef, sysPrompt, userPrompt string,
) (domainstudio.AssetBiblePackage, string, string, error) {
	res, err := textGen.GenerateText(ctx, domainmedia.TextRequest{
		ModelRef:       modelRef,
		SystemPrompt:   sysPrompt,
		UserPrompt:     userPrompt,
		JSONSchemaName: "asset_bible",
		JSONSchema:     assetBibleSchema,
	})
	if err != nil {
		return domainstudio.AssetBiblePackage{}, "", "", err
	}
	var pkg domainstudio.AssetBiblePackage
	if err := json.Unmarshal(res.ParsedJSON, &pkg); err != nil {
		return domainstudio.AssetBiblePackage{}, "", "", apperr.Wrap(apperr.CodeUnavailable, "Failed to decode asset bible JSON", err).
			WithMsg("errors.studio.llm_invalid_json", nil)
	}
	return pkg, res.Provider, res.Model, nil
}

func appendUniqueAssets(seenTags map[string]bool, dst []domainstudio.AssetEntry, items []domainstudio.AssetEntry) []domainstudio.AssetEntry {
	for _, a := range items {
		a.Normalize()
		if a.Name == "" || a.CodeTag == "" {
			continue
		}
		if domainstudio.ValidateAssetKind(a.Kind) != nil {
			a.Kind = domainstudio.AssetCharacter
		}
		key := strings.ToLower(a.CodeTag)
		if seenTags[key] {
			continue
		}
		seenTags[key] = true
		dst = append(dst, a)
	}
	return dst
}
