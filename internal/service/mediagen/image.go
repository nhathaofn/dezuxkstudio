package mediagen

import (
	"app/internal/resources"
	"context"
	"fmt"
	"mime/multipart"
	"net/textproto"
	"regexp"
	"strings"

	"app/internal/apperr"
	domainmedia "app/internal/domain/mediagen"
	domainprovider "app/internal/domain/provider"
	"app/internal/progress"
)

var markdownImageURLPattern = regexp.MustCompile(`!\[[^\]]*\]\(([^)\s]+)\)`)

// GenerateImage generates or edits a single image through whichever built-in or custom
// provider ModelRef resolves to (or the user's configured default when ModelRef is empty).
func (s *Service) GenerateImage(ctx context.Context, req domainmedia.ImageRequest) (domainmedia.Result, error) {
	norm, err := domainmedia.NormalizeImageRequest(req)
	if err != nil {
		return domainmedia.Result{}, err
	}
	leasePaths := append([]string(nil), norm.ReferenceImages...)
	if norm.MaskPath != "" {
		leasePaths = append(leasePaths, norm.MaskPath)
	}
	releaseLeases := s.leaseInputs(leasePaths...)
	defer releaseLeases()

	release, err := resources.App.Acquire(ctx, resources.Cost{CPU: 1, MiB: 128 + 64*len(leasePaths)})
	if err != nil {
		return domainmedia.Result{}, err
	}
	defer release()
	refs, err := s.readReferenceImages(ctx, norm.ReferenceImages)
	if err != nil {
		return domainmedia.Result{}, err
	}
	var mask *localImageData
	if norm.MaskPath != "" {
		m, err := s.readReferenceImage(ctx, norm.MaskPath)
		if err != nil {
			return domainmedia.Result{}, err
		}
		mask = &m
	}

	target, limits, err := s.resolveTarget(ctx, domainprovider.PurposeImage, norm.ModelRef)
	if err != nil {
		return domainmedia.Result{}, err
	}

	limCtx, release, err := s.acquireLimit(ctx, target, domainprovider.CapabilityImage, limits)
	if err != nil {
		return domainmedia.Result{}, err
	}
	defer release()

	callCtx, cleanup := s.prepareJobContext(limCtx, false)
	defer cleanup()

	progress.Report(callCtx, progress.Update{
		Percent: 10,
		Message: "Generating image…",
		Key:     "mediagen.progress.generating_image",
	})

	var data []byte
	var mimeType string

	// Multimodal edit models take the mask as the trailing visual guide alongside explicit edit scope text.
	guidedReq, guidedRefs := applyMaskGuidance(norm, refs, mask)

	switch target.protocol {
	case "openai-images", "openai-images-generations", "openai-images-edits":
		data, mimeType, err = s.genOpenAIImages(callCtx, target, norm, refs, mask)
	case "openai-chat-image":
		data, mimeType, err = s.genOpenAIChatImage(callCtx, target, guidedReq, guidedRefs)
	case "openrouter-images":
		data, mimeType, err = s.genOpenRouterImages(callCtx, target, guidedReq, guidedRefs)
	case "gemini-aistudio-image", "gemini-vertex-image":
		if mask != nil && strings.HasPrefix(strings.ToLower(geminiModelName(target.modelID)), "imagen-") {
			return domainmedia.Result{}, apperr.Validation("Imagen models do not support mask editing via predict endpoint").
				WithMsg("errors.mediagen.mask_not_supported", nil)
		}
		data, mimeType, err = s.genGeminiImage(callCtx, target, guidedReq, guidedRefs)
	case "ark-image":
		data, mimeType, err = s.genArkImage(callCtx, target, guidedReq, guidedRefs)
	case "dashscope-image":
		data, mimeType, err = s.genDashScopeImage(callCtx, target, guidedReq, guidedRefs)
	case "minimax-image":
		if mask != nil {
			return domainmedia.Result{}, apperr.Validation("MiniMax image generation does not support mask editing").
				WithMsg("errors.mediagen.mask_not_supported", nil)
		}
		data, mimeType, err = s.genMiniMaxImage(callCtx, target, norm, refs)
	case "kling-image":
		if mask != nil {
			return domainmedia.Result{}, apperr.Validation("Kling image generation does not support mask editing").
				WithMsg("errors.mediagen.mask_not_supported", nil)
		}
		data, mimeType, err = s.genKlingImage(callCtx, target, norm, refs)
	case "vidu-image":
		data, mimeType, err = s.genViduImage(callCtx, target, guidedReq, guidedRefs)
	case "grok-image":
		data, mimeType, err = s.genGrokImage(callCtx, target, guidedReq, guidedRefs)
	case "agnes-image":
		data, mimeType, err = s.genAgnesImage(callCtx, target, guidedReq, guidedRefs)
	default:
		return domainmedia.Result{}, apperr.Validation("Unsupported image protocol: " + target.protocol)
	}
	if err != nil {
		return domainmedia.Result{}, err
	}

	res, err := s.saveOutput(ctx, domainmedia.KindImage, norm.OutputDir, "img", mimeType, ".png", data, target)
	if err != nil {
		return domainmedia.Result{}, err
	}
	op := "generate_image"
	if mask != nil {
		op = "mask_edit"
	}
	s.emitUsage(ctx, domainmedia.UsageEvent{
		ProviderID:  target.ownerID,
		ModelID:     target.modelID,
		Capability:  string(domainprovider.CapabilityImage),
		Operation:   op,
		OutputUnits: 1,
		Unit:        "image",
	})
	progress.Report(callCtx, progress.Update{
		Percent: 100,
		Message: "Image ready",
		Key:     "mediagen.progress.done",
	})
	return res, nil
}

func applyMaskGuidance(req domainmedia.ImageRequest, refs []localImageData, mask *localImageData) (domainmedia.ImageRequest, []localImageData) {
	if mask == nil {
		return req, refs
	}
	out := make([]localImageData, len(refs)+1)
	copy(out, refs)
	out[len(refs)] = *mask
	req.Prompt = "[Inpaint instruction: Edit ONLY the masked region highlighted in the final mask image while preserving all unmasked pixels identically.]\n" + req.Prompt
	return req, out
}

type openAIImageResp struct {
	Data []struct {
		B64JSON string `json:"b64_json"`
		URL     string `json:"url"`
	} `json:"data"`
}

func (s *Service) genOpenAIImages(ctx context.Context, t targetSpec, req domainmedia.ImageRequest, refs []localImageData, mask *localImageData) ([]byte, string, error) {
	base := domainprovider.EnsureOpenAIBase(t.baseURL)
	headers := map[string]string{"Authorization": "Bearer " + t.apiKey}
	size := domainmedia.OpenAIImageSize(req.AspectRatio, req.Resolution)

	if t.protocol == "openai-images-edits" && len(refs) == 0 {
		return nil, "", apperr.Validation("The selected image edit endpoint requires at least one reference image").
			WithMsg("errors.mediagen.reference_required", nil)
	}
	if t.protocol == "openai-images-generations" && (len(refs) > 0 || mask != nil) {
		return nil, "", apperr.Validation("The selected image generation endpoint does not accept reference or mask images").
			WithMsg("errors.mediagen.reference_not_supported", nil)
	}

	var out openAIImageResp
	if len(refs) == 0 || t.protocol == "openai-images-generations" {
		payload := map[string]any{
			"model":  t.modelID,
			"prompt": req.Prompt,
			"n":      1,
			"size":   size,
		}
		if err := s.doJSON(ctx, "POST", base+"/images/generations", headers, payload, &out); err != nil {
			return nil, "", err
		}
	} else {
		fieldName := "image"
		if len(refs) > 1 {
			fieldName = "image[]"
		}
		err := s.doMultipart(ctx, base+"/images/edits", headers, func(mw *multipart.Writer) error {
			if err := writeMultipartField(mw, "model", t.modelID); err != nil {
				return err
			}
			if err := writeMultipartField(mw, "prompt", req.Prompt); err != nil {
				return err
			}
			if err := writeMultipartField(mw, "size", size); err != nil {
				return err
			}
			for i, ref := range refs {
				h := make(textproto.MIMEHeader)
				h.Set("Content-Disposition", fmt.Sprintf(`form-data; name="%s"; filename="ref_%d%s"`, fieldName, i, domainmedia.ExtForMime(ref.MimeType, ".png")))
				h.Set("Content-Type", ref.MimeType)
				part, err := mw.CreatePart(h)
				if err != nil {
					return apperr.Internal(err)
				}
				if _, err := part.Write(ref.Raw); err != nil {
					return apperr.Internal(err)
				}
			}
			if mask != nil {
				h := make(textproto.MIMEHeader)
				h.Set("Content-Disposition", fmt.Sprintf(`form-data; name="mask"; filename="mask%s"`, domainmedia.ExtForMime(mask.MimeType, ".png")))
				h.Set("Content-Type", mask.MimeType)
				part, err := mw.CreatePart(h)
				if err != nil {
					return apperr.Internal(err)
				}
				if _, err := part.Write(mask.Raw); err != nil {
					return apperr.Internal(err)
				}
			}
			return nil
		}, &out)
		if err != nil {
			return nil, "", err
		}
	}

	if len(out.Data) == 0 {
		return nil, "", apperr.Unavailable("Image provider returned empty data array")
	}
	return s.decodeDataOrDownload(ctx, out.Data[0].B64JSON, out.Data[0].URL, ".png", nil)
}

func (s *Service) genOpenAIChatImage(ctx context.Context, t targetSpec, req domainmedia.ImageRequest, refs []localImageData) ([]byte, string, error) {
	base := domainprovider.EnsureOpenAIBase(t.baseURL)
	headers := map[string]string{"Authorization": "Bearer " + t.apiKey}

	parts := make([]map[string]any, 0, len(refs)+1)
	parts = append(parts, map[string]any{"type": "text", "text": req.Prompt})
	for _, ref := range refs {
		parts = append(parts, map[string]any{
			"type":      "image_url",
			"image_url": map[string]any{"url": ref.dataURI()},
		})
	}
	imgCfg := map[string]any{"aspect_ratio": req.AspectRatio}
	if req.Resolution == "2K" || req.Resolution == "4K" {
		imgCfg["image_size"] = req.Resolution
	}
	payload := map[string]any{
		"model":        t.modelID,
		"messages":     []map[string]any{{"role": "user", "content": parts}},
		"modalities":   []string{"image", "text"},
		"image_config": imgCfg,
	}

	var resp struct {
		Choices []struct {
			Message struct {
				Content any `json:"content"`
				Images  []struct {
					ImageURL struct {
						URL string `json:"url"`
					} `json:"image_url"`
					URL string `json:"url"`
				} `json:"images"`
			} `json:"message"`
		} `json:"choices"`
	}
	if err := s.doJSON(ctx, "POST", base+"/chat/completions", headers, payload, &resp); err != nil {
		return nil, "", err
	}
	if len(resp.Choices) == 0 {
		return nil, "", apperr.Unavailable("Chat-image provider returned no choices")
	}
	msg := resp.Choices[0].Message
	for _, img := range msg.Images {
		u := img.ImageURL.URL
		if u == "" {
			u = img.URL
		}
		if u != "" {
			return s.decodeDataOrDownload(ctx, u, "", ".png", nil)
		}
	}
	switch c := msg.Content.(type) {
	case string:
		if m := markdownImageURLPattern.FindStringSubmatch(c); len(m) == 2 {
			return s.decodeDataOrDownload(ctx, m[1], "", ".png", nil)
		}
	case []any:
		for _, item := range c {
			obj, _ := item.(map[string]any)
			if iu, _ := obj["image_url"].(map[string]any); iu != nil {
				if u, _ := iu["url"].(string); u != "" {
					return s.decodeDataOrDownload(ctx, u, "", ".png", nil)
				}
			}
		}
	}
	return nil, "", apperr.Unavailable("Chat-image response did not contain an image")
}

func (s *Service) genOpenRouterImages(ctx context.Context, t targetSpec, req domainmedia.ImageRequest, refs []localImageData) ([]byte, string, error) {
	base := domainprovider.EnsureOpenAIBase(t.baseURL)
	headers := map[string]string{"Authorization": "Bearer " + t.apiKey}

	payload := map[string]any{
		"model":        t.modelID,
		"prompt":       req.Prompt,
		"n":            1,
		"aspect_ratio": req.AspectRatio,
	}
	if req.Resolution != "" {
		payload["resolution"] = strings.ToLower(req.Resolution)
	}
	if len(refs) > 0 {
		refURIs := make([]string, len(refs))
		for i, r := range refs {
			refURIs[i] = r.dataURI()
		}
		payload["input_references"] = refURIs
	}
	if req.Seed != nil {
		payload["seed"] = *req.Seed
	}

	var out openAIImageResp
	if err := s.doJSON(ctx, "POST", base+"/images", headers, payload, &out); err != nil {
		return nil, "", err
	}
	if len(out.Data) == 0 {
		return nil, "", apperr.Unavailable("OpenRouter returned empty image list")
	}
	return s.decodeDataOrDownload(ctx, out.Data[0].B64JSON, out.Data[0].URL, ".png", nil)
}

func (s *Service) genGeminiImage(ctx context.Context, t targetSpec, req domainmedia.ImageRequest, refs []localImageData) ([]byte, string, error) {
	modelID := geminiModelName(t.modelID)
	isVertex := t.protocol == "gemini-vertex-image"
	isImagen := strings.HasPrefix(strings.ToLower(modelID), "imagen-")

	var targetURL string
	headers := map[string]string{}
	if isVertex {
		tok, proj, err := s.getVertexToken(ctx, t)
		if err != nil {
			return nil, "", err
		}
		host := strings.TrimRight(t.baseURL, "/")
		if host == "" {
			host = domainprovider.VertexAIBaseURL
		}
		headers["Authorization"] = "Bearer " + tok
		action := "generateContent"
		if isImagen {
			action = "predict"
		}
		targetURL = fmt.Sprintf("%s/v1beta1/projects/%s/locations/global/publishers/google/models/%s:%s",
			host, proj, modelID, action)
	} else {
		root := ensureRootStrippingSuffixes(t.baseURL, "/v1beta", "/v1")
		headers["x-goog-api-key"] = t.apiKey
		action := "generateContent"
		if isImagen {
			action = "predict"
		}
		targetURL = fmt.Sprintf("%s/v1beta/models/%s:%s", root, modelID, action)
	}

	if isImagen {
		payload := map[string]any{
			"instances": []map[string]any{{"prompt": req.Prompt}},
			"parameters": map[string]any{
				"sampleCount": 1,
				"aspectRatio": req.AspectRatio,
			},
		}
		var predResp struct {
			Predictions []struct {
				BytesBase64Encoded string `json:"bytesBase64Encoded"`
				MimeType           string `json:"mimeType"`
			} `json:"predictions"`
		}
		if err := s.doJSON(ctx, "POST", targetURL, headers, payload, &predResp); err != nil {
			return nil, "", err
		}
		if len(predResp.Predictions) == 0 || predResp.Predictions[0].BytesBase64Encoded == "" {
			return nil, "", apperr.Unavailable("Imagen returned no predictions")
		}
		raw, _, err := s.decodeDataOrDownload(ctx, predResp.Predictions[0].BytesBase64Encoded, "", ".png", nil)
		mime := predResp.Predictions[0].MimeType
		if mime == "" {
			mime = "image/png"
		}
		return raw, mime, err
	}

	parts := make([]map[string]any, 0, len(refs)+1)
	for _, ref := range refs {
		parts = append(parts, map[string]any{
			"inlineData": map[string]any{
				"mimeType": ref.MimeType,
				"data":     ref.base64Text(),
			},
		})
	}
	parts = append(parts, map[string]any{"text": req.Prompt})

	imgCfg := map[string]any{"aspectRatio": req.AspectRatio}
	if req.Resolution == "2K" || req.Resolution == "4K" {
		imgCfg["imageSize"] = req.Resolution
	}

	payload := map[string]any{
		"contents": []map[string]any{{"role": "user", "parts": parts}},
		"generationConfig": map[string]any{
			"responseModalities": []string{"IMAGE"},
			"imageConfig":        imgCfg,
		},
	}

	var resp struct {
		Candidates []struct {
			Content struct {
				Parts []struct {
					InlineData *struct {
						MimeType string `json:"mimeType"`
						Data     string `json:"data"`
					} `json:"inlineData"`
				} `json:"parts"`
			} `json:"content"`
		} `json:"candidates"`
	}
	if err := s.doJSON(ctx, "POST", targetURL, headers, payload, &resp); err != nil {
		return nil, "", err
	}
	for _, cand := range resp.Candidates {
		for _, p := range cand.Content.Parts {
			if p.InlineData != nil && p.InlineData.Data != "" {
				raw, _, err := s.decodeDataOrDownload(ctx, p.InlineData.Data, "", ".png", nil)
				mime := p.InlineData.MimeType
				if mime == "" {
					mime = "image/png"
				}
				return raw, mime, err
			}
		}
	}
	return nil, "", apperr.Unavailable("Gemini returned no image in response")
}

func (s *Service) genArkImage(ctx context.Context, t targetSpec, req domainmedia.ImageRequest, refs []localImageData) ([]byte, string, error) {
	base := ensureArkBase(t.baseURL)
	headers := map[string]string{"Authorization": "Bearer " + t.apiKey}
	w, h := domainmedia.ImagePixelSize(req.AspectRatio, req.Resolution)
	size := fmt.Sprintf("%dx%d", w, h)
	if req.Resolution == "2K" || req.Resolution == "4K" {
		if req.AspectRatio == "1:1" {
			size = req.Resolution
		}
	}

	payload := map[string]any{
		"model":           t.modelID,
		"prompt":          req.Prompt,
		"size":            size,
		"watermark":       false,
		"response_format": "b64_json",
	}
	if len(refs) == 1 {
		payload["image"] = refs[0].dataURI()
	} else if len(refs) > 1 {
		uris := make([]string, len(refs))
		for i, r := range refs {
			uris[i] = r.dataURI()
		}
		payload["image"] = uris
	}
	if req.Seed != nil {
		payload["seed"] = *req.Seed
	}

	var out openAIImageResp
	if err := s.doJSON(ctx, "POST", base+"/images/generations", headers, payload, &out); err != nil {
		return nil, "", err
	}
	if len(out.Data) == 0 {
		return nil, "", apperr.Unavailable("Ark returned empty image data")
	}
	return s.decodeDataOrDownload(ctx, out.Data[0].B64JSON, out.Data[0].URL, ".png", nil)
}

func (s *Service) genDashScopeImage(ctx context.Context, t targetSpec, req domainmedia.ImageRequest, refs []localImageData) ([]byte, string, error) {
	root := ensureRootStrippingSuffixes(t.baseURL, "/compatible-mode/v1", "/api/v1", "/v1")
	headers := map[string]string{"Authorization": "Bearer " + t.apiKey}
	w, h := domainmedia.ImagePixelSize(req.AspectRatio, req.Resolution)

	content := make([]map[string]any, 0, len(refs)+1)
	for _, ref := range refs {
		content = append(content, map[string]any{"image": ref.dataURI()})
	}
	content = append(content, map[string]any{"text": req.Prompt})

	payload := map[string]any{
		"model": t.modelID,
		"input": map[string]any{
			"messages": []map[string]any{{"role": "user", "content": content}},
		},
		"parameters": map[string]any{
			"size":      fmt.Sprintf("%d*%d", w, h),
			"watermark": false,
		},
	}

	var resp struct {
		Output struct {
			Choices []struct {
				Message struct {
					Content []struct {
						Image string `json:"image"`
					} `json:"content"`
				} `json:"message"`
			} `json:"choices"`
		} `json:"output"`
		Code    string `json:"code"`
		Message string `json:"message"`
	}
	if err := s.doJSON(ctx, "POST", root+"/api/v1/services/aigc/multimodal-generation/generation", headers, payload, &resp); err != nil {
		return nil, "", err
	}
	for _, ch := range resp.Output.Choices {
		for _, item := range ch.Message.Content {
			if item.Image != "" {
				return s.downloadURL(ctx, item.Image, nil)
			}
		}
	}
	if resp.Message != "" {
		return nil, "", providerUnavailableErr("DashScope image failed", resp.Message)
	}
	return nil, "", apperr.Unavailable("DashScope returned no generated image URL")
}

func (s *Service) genMiniMaxImage(ctx context.Context, t targetSpec, req domainmedia.ImageRequest, refs []localImageData) ([]byte, string, error) {
	root := ensureRootStrippingSuffixes(t.baseURL, "/v1")
	headers := map[string]string{"Authorization": "Bearer " + t.apiKey}

	payload := map[string]any{
		"model":        t.modelID,
		"prompt":       req.Prompt,
		"aspect_ratio": req.AspectRatio,
		"n":            1,
	}
	if len(refs) > 0 {
		subRefs := make([]map[string]any, len(refs))
		for i, r := range refs {
			subRefs[i] = map[string]any{
				"type":       "character",
				"image_file": r.dataURI(),
			}
		}
		payload["subject_reference"] = subRefs
	}
	if req.Seed != nil {
		payload["seed"] = *req.Seed
	}

	var resp struct {
		BaseResp struct {
			StatusCode int    `json:"status_code"`
			StatusMsg  string `json:"status_msg"`
		} `json:"base_resp"`
		Data struct {
			ImageURLs   []string `json:"image_urls"`
			ImageBase64 []string `json:"image_base64"`
		} `json:"data"`
	}
	if err := s.doJSON(ctx, "POST", root+"/v1/image_generation", headers, payload, &resp); err != nil {
		return nil, "", err
	}
	if resp.BaseResp.StatusCode != 0 {
		return nil, "", providerUnavailableErr(fmt.Sprintf("MiniMax (%d)", resp.BaseResp.StatusCode), resp.BaseResp.StatusMsg)
	}
	var b64, urlStr string
	if len(resp.Data.ImageBase64) > 0 {
		b64 = resp.Data.ImageBase64[0]
	}
	if len(resp.Data.ImageURLs) > 0 {
		urlStr = resp.Data.ImageURLs[0]
	}
	return s.decodeDataOrDownload(ctx, b64, urlStr, ".png", nil)
}

func (s *Service) genKlingImage(ctx context.Context, t targetSpec, req domainmedia.ImageRequest, refs []localImageData) ([]byte, string, error) {
	tok, err := s.klingBearer(t)
	if err != nil {
		return nil, "", err
	}
	root := ensureRootStrippingSuffixes(t.baseURL, "/v1")
	headers := map[string]string{"Authorization": "Bearer " + tok}

	payload := map[string]any{
		"model_name":   t.modelID,
		"prompt":       req.Prompt,
		"aspect_ratio": req.AspectRatio,
		"n":            1,
	}
	if len(refs) > 0 {
		payload["image"] = refs[0].base64Text()
	}

	var submitResp struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
		Data    struct {
			TaskID string `json:"task_id"`
		} `json:"data"`
	}
	if err := s.doJSON(ctx, "POST", root+"/v1/images/generations", headers, payload, &submitResp); err != nil {
		return nil, "", err
	}
	if submitResp.Code != 0 && submitResp.Data.TaskID == "" {
		return nil, "", providerUnavailableErr("Kling submit error", submitResp.Message)
	}
	taskID := submitResp.Data.TaskID
	if taskID == "" {
		return nil, "", apperr.Unavailable("Kling returned empty task_id")
	}

	var resultURL string
	err = s.pollUntil(ctx, "mediagen.progress.polling", "Waiting for Kling image…", map[string]string{"provider": t.providerName}, func() (bool, error) {
		var st struct {
			Data struct {
				TaskStatus    string `json:"task_status"`
				TaskStatusMsg string `json:"task_status_msg"`
				TaskResult    struct {
					Images []struct {
						URL string `json:"url"`
					} `json:"images"`
				} `json:"task_result"`
			} `json:"data"`
		}
		if err := s.doJSON(ctx, "GET", root+"/v1/images/generations/"+taskID, headers, nil, &st); err != nil {
			return false, err
		}
		switch st.Data.TaskStatus {
		case "succeed":
			if len(st.Data.TaskResult.Images) == 0 || st.Data.TaskResult.Images[0].URL == "" {
				return true, apperr.Unavailable("Kling finished with no image URL")
			}
			resultURL = st.Data.TaskResult.Images[0].URL
			return true, nil
		case "failed":
			return true, providerUnavailableErr("Kling image failed", st.Data.TaskStatusMsg)
		default:
			return false, nil
		}
	})
	if err != nil {
		return nil, "", err
	}
	return s.downloadURL(ctx, resultURL, nil)
}

func (s *Service) genViduImage(ctx context.Context, t targetSpec, req domainmedia.ImageRequest, refs []localImageData) ([]byte, string, error) {
	base := strings.TrimRight(t.baseURL, "/")
	headers := map[string]string{"Authorization": "Token " + t.apiKey}

	payload := map[string]any{
		"model":        t.modelID,
		"prompt":       req.Prompt,
		"aspect_ratio": req.AspectRatio,
	}
	if req.Resolution != "" {
		payload["resolution"] = strings.ToLower(req.Resolution)
	}
	if len(refs) > 0 {
		imgs := make([]string, len(refs))
		for i, r := range refs {
			imgs[i] = r.dataURI()
		}
		payload["images"] = imgs
	}
	if req.Seed != nil {
		payload["seed"] = *req.Seed
	}

	var submitResp struct {
		TaskID string `json:"task_id"`
	}
	if err := s.doJSON(ctx, "POST", base+"/reference2image", headers, payload, &submitResp); err != nil {
		return nil, "", err
	}
	if submitResp.TaskID == "" {
		return nil, "", apperr.Unavailable("Vidu returned empty task_id")
	}

	var resultURL string
	err := s.pollUntil(ctx, "mediagen.progress.polling", "Waiting for Vidu image…", map[string]string{"provider": t.providerName}, func() (bool, error) {
		var st struct {
			State     string `json:"state"`
			ErrCode   string `json:"err_code"`
			Creations []struct {
				URL string `json:"url"`
			} `json:"creations"`
		}
		if err := s.doJSON(ctx, "GET", base+"/tasks/"+submitResp.TaskID+"/creations", headers, nil, &st); err != nil {
			return false, err
		}
		switch st.State {
		case "success":
			if len(st.Creations) == 0 || st.Creations[0].URL == "" {
				return true, apperr.Unavailable("Vidu succeeded with no creations")
			}
			resultURL = st.Creations[0].URL
			return true, nil
		case "failed":
			return true, providerUnavailableErr("Vidu image failed", st.ErrCode)
		default:
			return false, nil
		}
	})
	if err != nil {
		return nil, "", err
	}
	return s.downloadURL(ctx, resultURL, nil)
}

func (s *Service) genGrokImage(ctx context.Context, t targetSpec, req domainmedia.ImageRequest, refs []localImageData) ([]byte, string, error) {
	base := domainprovider.EnsureOpenAIBase(t.baseURL)
	headers := map[string]string{"Authorization": "Bearer " + t.apiKey}

	payload := map[string]any{
		"model":        t.modelID,
		"prompt":       req.Prompt,
		"aspect_ratio": req.AspectRatio,
	}
	if req.Resolution == "2K" {
		payload["resolution"] = "2k"
	} else {
		payload["resolution"] = "1k"
	}
	if len(refs) == 1 {
		payload["image"] = map[string]any{"url": refs[0].dataURI(), "type": "image_url"}
	} else if len(refs) > 1 {
		imgs := make([]map[string]any, len(refs))
		for i, r := range refs {
			imgs[i] = map[string]any{"url": r.dataURI(), "type": "image_url"}
		}
		payload["images"] = imgs
	}

	var out openAIImageResp
	if err := s.doJSON(ctx, "POST", base+"/images/generations", headers, payload, &out); err != nil {
		return nil, "", err
	}
	if len(out.Data) == 0 {
		return nil, "", apperr.Unavailable("Grok returned empty image list")
	}
	return s.decodeDataOrDownload(ctx, out.Data[0].B64JSON, out.Data[0].URL, ".png", nil)
}

func (s *Service) genAgnesImage(ctx context.Context, t targetSpec, req domainmedia.ImageRequest, refs []localImageData) ([]byte, string, error) {
	root := ensureRootStrippingSuffixes(t.baseURL, "/v1")
	headers := map[string]string{"Authorization": "Bearer " + t.apiKey}
	w, h := domainmedia.ImagePixelSize(req.AspectRatio, req.Resolution)

	payload := map[string]any{
		"model":  t.modelID,
		"prompt": req.Prompt,
		"n":      1,
		"size":   fmt.Sprintf("%dx%d", w, h),
	}
	if len(refs) > 0 {
		imgs := make([]string, len(refs))
		for i, r := range refs {
			imgs[i] = r.dataURI()
		}
		payload["image"] = imgs
	}

	var out openAIImageResp
	if err := s.doJSON(ctx, "POST", root+"/v1/images/generations", headers, payload, &out); err != nil {
		return nil, "", err
	}
	if len(out.Data) == 0 {
		return nil, "", apperr.Unavailable("Agnes returned empty image data")
	}
	return s.decodeDataOrDownload(ctx, out.Data[0].B64JSON, out.Data[0].URL, ".png", nil)
}
