package studio

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"

	"app/internal/apperr"
	"app/internal/contracts"
	domainstudio "app/internal/domain/studio"
)

type dialogueTTSSegment struct {
	Speaker          string `json:"speaker,omitempty"`
	Text             string `json:"text"`
	ModelRef         string `json:"model_ref,omitempty"`
	VoiceID          string `json:"voice_id,omitempty"`
	Language         string `json:"language,omitempty"`
	StyleInstruction string `json:"style_instruction,omitempty"`
}

func buildVoiceBySpeakerMap(assets []domainstudio.AssetEntry) map[string]domainstudio.AssetEntry {
	m := make(map[string]domainstudio.AssetEntry)
	for _, a := range assets {
		if a.Kind != domainstudio.AssetCharacter {
			continue
		}
		if strings.TrimSpace(a.VoiceID) == "" && strings.TrimSpace(a.VoiceProvider) == "" {
			continue
		}
		if name := strings.ToLower(strings.TrimSpace(a.Name)); name != "" {
			m[name] = a
		}
		if tag := strings.ToLower(strings.TrimSpace(a.CodeTag)); tag != "" {
			m[tag] = a
		}
		if norm := strings.ToLower(domainstudio.NormalizeCodeTag(a.CodeTag, "")); norm != "" {
			m[norm] = a
		}
	}
	return m
}

func lookupSpeakerAsset(speaker string, voiceBySpeaker map[string]domainstudio.AssetEntry) (domainstudio.AssetEntry, bool) {
	spk := strings.ToLower(strings.TrimSpace(speaker))
	if spk == "" || len(voiceBySpeaker) == 0 {
		return domainstudio.AssetEntry{}, false
	}
	if ca, ok := voiceBySpeaker[spk]; ok {
		return ca, true
	}
	if norm := strings.ToLower(domainstudio.NormalizeCodeTag(spk, "")); norm != "" {
		if ca, ok := voiceBySpeaker[norm]; ok {
			return ca, true
		}
	}
	if trimmed := strings.TrimPrefix(spk, "@"); trimmed != "" {
		if ca, ok := voiceBySpeaker[trimmed]; ok {
			return ca, true
		}
	}
	return domainstudio.AssetEntry{}, false
}

func resolveSpeakerVoiceConfig(speaker, overrideModel, defaultModel, overrideVoice string, voiceBySpeaker map[string]domainstudio.AssetEntry) (modelRef, voiceID string) {
	modelRef = firstNonEmpty(overrideModel, defaultModel)
	voiceID = strings.TrimSpace(overrideVoice)
	ca, ok := lookupSpeakerAsset(speaker, voiceBySpeaker)
	if !ok {
		return modelRef, voiceID
	}
	if voiceID == "" && strings.TrimSpace(ca.VoiceID) != "" {
		voiceID = strings.TrimSpace(ca.VoiceID)
	}
	if strings.TrimSpace(overrideModel) == "" && strings.TrimSpace(ca.VoiceProvider) != "" {
		modelRef = strings.TrimSpace(ca.VoiceProvider)
	}
	return modelRef, voiceID
}

func deliveryStyleInstruction(delivery domainstudio.SpeechDelivery, emotion, voiceStyle string) string {
	var parts []string
	switch delivery {
	case domainstudio.DeliveryWhisper:
		parts = append(parts, "whispering softly, intimate, low volume")
	case domainstudio.DeliveryShout:
		parts = append(parts, "shouting urgently, high intensity")
	case domainstudio.DeliveryInnerThought:
		parts = append(parts, "soft reflective inner monologue, intimate")
	case domainstudio.DeliveryOffScreen:
		parts = append(parts, "clear off-screen voice")
	}
	if em := strings.TrimSpace(emotion); em != "" {
		parts = append(parts, em)
	}
	if vs := strings.TrimSpace(voiceStyle); vs != "" {
		parts = append(parts, vs)
	}
	return strings.Join(parts, ", ")
}

func narrationStyleInstruction(kind domainstudio.NarrationKind, tone, narratorStyle string) string {
	var parts []string
	switch kind {
	case domainstudio.NarrationKindCommentary:
		parts = append(parts, "editorial commentary voiceover")
	case domainstudio.NarrationKindNarration:
		parts = append(parts, "storytelling narrator voiceover")
	}
	if t := strings.TrimSpace(tone); t != "" {
		parts = append(parts, t)
	}
	if ns := strings.TrimSpace(narratorStyle); ns != "" {
		parts = append(parts, ns)
	}
	return strings.Join(parts, ", ")
}

func buildShotTTSSegmentsWithProject(
	proj domainstudio.Project,
	sh domainstudio.Shot,
	overrideModel, overrideVoice string,
	voiceBySpeaker map[string]domainstudio.AssetEntry,
) []dialogueTTSSegment {
	proj.Normalize()
	if nar := strings.TrimSpace(sh.NarrationText); nar != "" {
		modelRef := firstNonEmpty(overrideModel, proj.NarratorVoiceProvider, proj.DefaultTTSModel)
		voiceID := firstNonEmpty(overrideVoice, proj.NarratorVoiceID)
		return []dialogueTTSSegment{{
			Text:             nar,
			ModelRef:         modelRef,
			VoiceID:          voiceID,
			Language:         proj.ScriptLanguage,
			StyleInstruction: narrationStyleInstruction(sh.NarrationKind, sh.NarrationTone, proj.NarratorVoiceStyle),
		}}
	}
	type cleanLine struct {
		speaker  string
		text     string
		emotion  string
		delivery domainstudio.SpeechDelivery
	}
	lines := make([]cleanLine, 0, len(sh.Dialogues))
	distinctSpeakers := make(map[string]struct{}, len(sh.Dialogues))
	distinctDeliveries := make(map[domainstudio.SpeechDelivery]struct{}, len(sh.Dialogues))
	for _, d := range sh.Dialogues {
		line := strings.TrimSpace(d.Line)
		if line == "" {
			continue
		}
		spk := strings.TrimSpace(d.Speaker)
		normSpk := strings.TrimPrefix(strings.ToLower(spk), "@")
		distinctSpeakers[normSpk] = struct{}{}
		distinctDeliveries[d.Delivery] = struct{}{}
		lines = append(lines, cleanLine{
			speaker:  spk,
			text:     line,
			emotion:  strings.TrimSpace(d.Emotion),
			delivery: d.Delivery,
		})
	}
	if len(lines) == 0 {
		return nil
	}
	if len(lines) == 1 || (len(distinctSpeakers) <= 1 && len(distinctDeliveries) <= 1) {
		parts := make([]string, len(lines))
		for i, l := range lines {
			parts[i] = l.text
		}
		modelRef, voiceID := resolveShotVoiceConfig(sh, overrideModel, proj.DefaultTTSModel, overrideVoice, voiceBySpeaker)
		var voiceStyle string
		if ca, ok := lookupSpeakerAsset(lines[0].speaker, voiceBySpeaker); ok {
			voiceStyle = ca.VoiceStyle
		}
		return []dialogueTTSSegment{{
			Speaker:          lines[0].speaker,
			Text:             strings.Join(parts, " "),
			ModelRef:         modelRef,
			VoiceID:          voiceID,
			Language:         proj.ScriptLanguage,
			StyleInstruction: deliveryStyleInstruction(lines[0].delivery, lines[0].emotion, voiceStyle),
		}}
	}
	segments := make([]dialogueTTSSegment, 0, len(lines))
	for _, l := range lines {
		modelRef, voiceID := resolveSpeakerVoiceConfig(l.speaker, overrideModel, proj.DefaultTTSModel, overrideVoice, voiceBySpeaker)
		var voiceStyle string
		if ca, ok := lookupSpeakerAsset(l.speaker, voiceBySpeaker); ok {
			voiceStyle = ca.VoiceStyle
		}
		segments = append(segments, dialogueTTSSegment{
			Speaker:          l.speaker,
			Text:             l.text,
			ModelRef:         modelRef,
			VoiceID:          voiceID,
			Language:         proj.ScriptLanguage,
			StyleInstruction: deliveryStyleInstruction(l.delivery, l.emotion, voiceStyle),
		})
	}
	return segments
}

func buildShotTTSSegments(
	sh domainstudio.Shot,
	overrideModel, defaultModel, overrideVoice string,
	voiceBySpeaker map[string]domainstudio.AssetEntry,
) []dialogueTTSSegment {
	return buildShotTTSSegmentsWithProject(domainstudio.Project{DefaultTTSModel: defaultModel}, sh, overrideModel, overrideVoice, voiceBySpeaker)
}

func (s *Service) synthesizeShotTTSSegments(
	ctx context.Context,
	outDir, prefix string,
	segments []dialogueTTSSegment,
	abortCheck func() bool,
) (contracts.TTSGenerateOutput, error) {
	if s.wf == nil {
		return contracts.TTSGenerateOutput{}, apperr.Unavailable("workflow engine unavailable").
			WithMsg("errors.studio.service_unavailable", nil)
	}
	if len(segments) == 0 {
		return contracts.TTSGenerateOutput{}, apperr.Validation("no speech text found for TTS synthesis")
	}
	runOne := func(seg dialogueTTSSegment) (contracts.TTSGenerateOutput, error) {
		inBytes, merr := json.Marshal(contracts.TTSGenerateInput{
			Text:             seg.Text,
			Model:            seg.ModelRef,
			Voice:            seg.VoiceID,
			Language:         seg.Language,
			StyleInstruction: seg.StyleInstruction,
			OutputDir:        outDir,
		})
		if merr != nil {
			return contracts.TTSGenerateOutput{}, apperr.Internal(merr)
		}
		rawOut, rerr := s.wf.RunNode(ctx, contracts.NodeTypeTTSGenerate, inBytes)
		if rerr != nil {
			return contracts.TTSGenerateOutput{}, rerr
		}
		var out contracts.TTSGenerateOutput
		if derr := decodeNodeOutput(rawOut, &out); derr != nil {
			return contracts.TTSGenerateOutput{}, derr
		}
		return out, nil
	}
	if len(segments) == 1 {
		return runOne(segments[0])
	}
	if s.audioConcat == nil {
		return contracts.TTSGenerateOutput{}, apperr.Unavailable("audio concatenation helper is unavailable").
			WithMsg("errors.studio.service_unavailable", nil)
	}
	items := make([]AudioConcatItem, 0, len(segments))
	var lastOut contracts.TTSGenerateOutput
	for _, seg := range segments {
		if ctx.Err() != nil {
			return contracts.TTSGenerateOutput{}, ctx.Err()
		}
		if abortCheck != nil && abortCheck() {
			return contracts.TTSGenerateOutput{}, context.Canceled
		}
		out, err := runOne(seg)
		if err != nil {
			return contracts.TTSGenerateOutput{}, err
		}
		if abortCheck != nil && abortCheck() {
			return contracts.TTSGenerateOutput{}, context.Canceled
		}
		lastOut = out
		items = append(items, AudioConcatItem{Path: out.Path})
	}
	targetOutDir := strings.TrimSpace(outDir)
	if targetOutDir == "" && len(items) > 0 {
		targetOutDir = filepath.Dir(items[0].Path)
	}
	combinedPath, err := s.audioConcat(ctx, targetOutDir, items, s.cfg.DramaTurnPauseMs, prefix)
	if err != nil {
		return contracts.TTSGenerateOutput{}, err
	}
	lastOut.Path = combinedPath
	lastOut.MimeType = "audio/wav"
	return lastOut, nil
}

func (s *Service) concatShotAudioForNarration(
	ctx context.Context,
	proj domainstudio.Project,
	shots []domainstudio.Shot,
	filter map[string]bool,
	outDir string,
) (string, error) {
	items := make([]AudioConcatItem, 0, len(shots))
	for _, sh := range shots {
		if len(filter) > 0 && !filter[sh.ID] {
			continue
		}
		if strings.TrimSpace(sh.VideoPath) == "" || strings.TrimSpace(sh.AudioPath) == "" {
			continue
		}
		items = append(items, AudioConcatItem{
			Path:              strings.TrimSpace(sh.AudioPath),
			TargetDurationSec: float64(sh.DurationSec),
		})
	}
	if len(items) == 0 {
		return "", nil
	}
	if len(items) == 1 {
		return items[0].Path, nil
	}
	if s.audioConcat == nil {
		return "", apperr.Unavailable("audio concatenation helper is unavailable").
			WithMsg("errors.studio.service_unavailable", nil)
	}
	targetOutDir := strings.TrimSpace(outDir)
	if targetOutDir == "" {
		targetOutDir = filepath.Dir(items[0].Path)
	}
	prefix := fmt.Sprintf("%s_narration", firstNonEmpty(proj.Slug, proj.ID, "episode"))
	return s.audioConcat(ctx, targetOutDir, items, 0, prefix)
}
