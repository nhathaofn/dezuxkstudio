package studio

import (
	_ "embed"
	"fmt"
	"strings"
)

//go:embed contracts/content-contract.md
var embeddedContentContract string

//go:embed contracts/visual-contract.md
var embeddedVisualContract string

// ContentContractFile is the canonical filename materialized under agent-customizations/shared/.
const ContentContractFile = "studio-content-contract.md"

// VisualContractFile is the canonical filename materialized under agent-customizations/shared/.
const VisualContractFile = "studio-visual-contract.md"

// ContentContractMarkdown returns the normalized SSOT Markdown content contract.
func ContentContractMarkdown() string {
	return normalizePromptText(embeddedContentContract)
}

// VisualContractMarkdown returns the normalized SSOT Markdown visual & prompt contract.
func VisualContractMarkdown() string {
	return normalizePromptText(embeddedVisualContract)
}

// SharedContractFiles returns the canonical Studio contract files keyed by filename under shared/.
func SharedContractFiles() map[string]string {
	return map[string]string{
		ContentContractFile: ContentContractMarkdown(),
		VisualContractFile:  VisualContractMarkdown(),
	}
}

// ScriptNormalizeSystemPrompt builds the engine node system prompt directly from the SSOT content contract.
func ScriptNormalizeSystemPrompt(minDur, maxDur int) string {
	return fmt.Sprintf(
		"You are an expert film director and screenplay structurer. "+
			"Accept any source format (standard screenplay INT./EXT., prose/novel, 2-column AV or timestamped documentary/TVC script, rough outline/treatment, or SRT/transcript) and convert it into a clean, faithful NormalizedScript JSON object.\n\n"+
			"%s\n\n"+
			"Beat pacing target: split each scene into concise visual beats (typically %d-%d seconds each) respecting natural spoken speech-duration pacing so spoken words fit comfortably within duration_sec.\n"+
			"When Continuity Carryover context is provided for a multi-chunk script, reuse the established character names and @Tags and continue numbering from the requested next scene and beat codes.",
		ContentContractMarkdown(), minDur, maxDur,
	)
}

// ExtractAssetsSystemPrompt builds the Asset Bible extractor node system prompt directly from the SSOT visual contract.
func ExtractAssetsSystemPrompt() string {
	return "You are a film production designer creating a visual Asset Bible. " +
		"Extract every distinct recurring character, scene/location, and important prop from the normalized script. " +
		"Skip one-off unnamed background extras, and reuse any already-extracted canonical @Tags listed in the prompt without emitting duplicates. " +
		"Assign a unique ASCII @Tag to each asset (e.g. @Minh, @OldCafe, @SilverKey) and incorporate the provided visual style prompt when present.\n\n" +
		VisualContractMarkdown()
}

// AuthorShotPromptsSystemPrompt builds the shot authoring node system prompt directly from both SSOT contracts.
func AuthorShotPromptsSystemPrompt(audioStrategy, targetProvider string, minDur, maxDur, defaultDur int, allowedDurHint string) string {
	return fmt.Sprintf(
		"You are an AI cinematography supervisor. Transform every beat of the normalized script into concrete, sequential video shots.\n"+
			"Target runtime settings: audio_strategy=%s, target_video_provider=%s, duration_sec=%d-%d (default %ds).%s\n\n"+
			"%s\n\n%s",
		audioStrategy, targetProvider, minDur, maxDur, defaultDur, allowedDurHint,
		VisualContractMarkdown(), ContentContractMarkdown(),
	)
}

func normalizePromptText(s string) string {
	return strings.TrimSpace(strings.ReplaceAll(s, "\r\n", "\n"))
}
