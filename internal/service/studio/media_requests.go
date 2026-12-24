package studio

import (
	"strings"

	"app/internal/contracts"
	domainmedia "app/internal/domain/mediagen"
	domainstudio "app/internal/domain/studio"
	"app/internal/engine"
)

func collectRefImagePaths(tags []string, tagPaths map[string]string) []string {
	refs := collectRefImages(tags, tagPaths)
	if len(refs) == 0 {
		return nil
	}
	out := make([]string, 0, len(refs))
	for _, ref := range refs {
		if p := strings.TrimSpace(ref.LocalURL); p != "" {
			out = append(out, p)
		}
	}
	return out
}

func buildShotVideoRequest(
	proj domainstudio.Project,
	sh domainstudio.Shot,
	tagPathMap map[string]string,
	modelOverride, resolution, outDir string,
) domainmedia.VideoRequest {
	dur := max(1, sh.DurationSec)
	var seedPtr *int
	if sh.Seed != nil {
		v := *sh.Seed
		seedPtr = &v
	}
	req := domainmedia.VideoRequest{
		ModelRef:      firstNonEmpty(modelOverride, proj.DefaultVideoModel),
		Prompt:        composePrompt(proj.StylePrompt, firstNonEmpty(sh.VideoPrompt, sh.ImagePrompt, sh.Title)),
		AspectRatio:   proj.AspectRatio,
		Resolution:    strings.TrimSpace(resolution),
		DurationSec:   dur,
		GenerateAudio: proj.Genre == domainstudio.GenreDrama,
		Seed:          seedPtr,
		OutputDir:     outDir,
	}
	if proj.ProductionMode == domainstudio.ModeR2V || sh.ShotMode == domainstudio.ShotModeR2V {
		refs := collectRefImagePaths(sh.RefAssetTags, tagPathMap)
		if len(refs) == 0 && strings.TrimSpace(sh.KeyframePath) != "" {
			refs = []string{strings.TrimSpace(sh.KeyframePath)}
		}
		req.ReferenceImages = refs
	} else if strings.TrimSpace(sh.KeyframePath) != "" {
		req.StartImage = strings.TrimSpace(sh.KeyframePath)
	}
	return req
}

func videoRequestToNodeInput(req domainmedia.VideoRequest) contracts.VideoGenerateInput {
	var startImg engine.ImageInputRef
	if strings.TrimSpace(req.StartImage) != "" {
		startImg = engine.ImageInputRef{MediaRef: engine.RefFor(req.StartImage, engine.MediaImage)}
	}
	var endImg engine.ImageInputRef
	if strings.TrimSpace(req.EndImage) != "" {
		endImg = engine.ImageInputRef{MediaRef: engine.RefFor(req.EndImage, engine.MediaImage)}
	}
	var refImgs engine.ImageInputRefs
	if len(req.ReferenceImages) > 0 {
		refImgs = make(engine.ImageInputRefs, 0, len(req.ReferenceImages))
		for _, p := range req.ReferenceImages {
			if trimmed := strings.TrimSpace(p); trimmed != "" {
				refImgs = append(refImgs, engine.RefFor(trimmed, engine.MediaImage))
			}
		}
	}
	return contracts.VideoGenerateInput{
		Prompt:          req.Prompt,
		StartImage:      startImg,
		EndImage:        endImg,
		ReferenceImages: refImgs,
		Model:           req.ModelRef,
		AspectRatio:     req.AspectRatio,
		Resolution:      req.Resolution,
		QualityMode:     req.QualityMode,
		Duration:        req.DurationSec,
		GenerateAudio:   req.GenerateAudio,
		Seed:            req.Seed,
		OutputDir:       req.OutputDir,
	}
}
