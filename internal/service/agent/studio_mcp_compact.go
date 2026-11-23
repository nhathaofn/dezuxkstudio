package agent

import (
	"strings"
	"unicode/utf8"

	"app/internal/contracts"
)

type episodeMCPViewOpts struct {
	Compact                 *bool
	ShotOffset              int
	ShotLimit               int
	IncludeRawScript        bool
	IncludeNormalizedScript bool
}

type studioEpisodeCompactCountsMCP struct {
	Assets         int `json:"assets"`
	Shots          int `json:"shots"`
	Scenes         int `json:"scenes"`
	Beats          int `json:"beats"`
	KeyframesReady int `json:"keyframes_ready"`
	VideosReady    int `json:"videos_ready"`
	TTSReady       int `json:"tts_ready"`
	RawScriptChars int `json:"raw_script_chars"`
}

type studioScriptSceneSummaryMCP struct {
	Code        string `json:"code"`
	Title       string `json:"title"`
	Location    string `json:"location,omitempty"`
	TimeOfDay   string `json:"time_of_day,omitempty"`
	BeatCount   int    `json:"beat_count"`
	DurationSec int    `json:"duration_sec"`
}

type studioNormalizedScriptSummaryMCP struct {
	Title       string                        `json:"title"`
	Genre       string                        `json:"genre"`
	AspectRatio string                        `json:"aspect_ratio"`
	Logline     string                        `json:"logline"`
	Language    string                        `json:"language,omitempty"`
	Characters  []string                      `json:"characters"`
	Scenes      []studioScriptSceneSummaryMCP `json:"scenes"`
}

type studioEpisodeCompactMCPResult struct {
	Compact                 bool                              `json:"compact"`
	Project                 contracts.StudioProject           `json:"project"`
	Episode                 contracts.StudioEpisode           `json:"episode"`
	Assets                  []contracts.StudioAsset           `json:"assets"`
	FinalVideoPath          string                            `json:"final_video_path,omitempty"`
	FinalVideoAssetID       string                            `json:"final_video_asset_id,omitempty"`
	Counts                  studioEpisodeCompactCountsMCP     `json:"counts"`
	RawScript               string                            `json:"raw_script"`
	RawScriptTruncated      bool                              `json:"raw_script_truncated"`
	RawScriptChars          int                               `json:"raw_script_chars"`
	NormalizedScript        *contracts.StudioNormalizedScript `json:"normalized_script,omitempty"`
	NormalizedScriptSummary *studioNormalizedScriptSummaryMCP `json:"normalized_script_summary,omitempty"`
	Shots                   []contracts.StudioShot            `json:"shots"`
	ShotOffset              int                               `json:"shot_offset"`
	ShotLimit               int                               `json:"shot_limit"`
	TotalShots              int                               `json:"total_shots"`
	HasMoreShots            bool                              `json:"has_more_shots"`
	NextShotOffset          int                               `json:"next_shot_offset"`
}

type studioProjectCompactMCPResult struct {
	Compact       bool                      `json:"compact"`
	Project       contracts.StudioProject   `json:"project"`
	Episodes      []contracts.StudioEpisode `json:"episodes"`
	Assets        []contracts.StudioAsset   `json:"assets"`
	ActiveEpisode any                       `json:"active_episode,omitempty"`
}

type studioSeqRangeMCP struct {
	Min int `json:"min"`
	Max int `json:"max"`
}

type studioBatchShotsCompactMCPResult struct {
	Compact       bool                   `json:"compact"`
	TotalShots    int                    `json:"total_shots"`
	UpsertedCount int                    `json:"upserted_count"`
	Shots         []contracts.StudioShot `json:"shots"`
	SeqRange      *studioSeqRangeMCP     `json:"seq_range,omitempty"`
}

type studioShotUpsertCompactMCPResult struct {
	Compact    bool                 `json:"compact"`
	Shot       contracts.StudioShot `json:"shot"`
	TotalShots int                  `json:"total_shots"`
}

type studioRunStageCompactMCPResult struct {
	Compact        bool   `json:"compact"`
	Episode        any    `json:"episode"`
	OutputPath     string `json:"output_path,omitempty"`
	OutputAssetID  string `json:"output_asset_id,omitempty"`
	CompletedCount int    `json:"completed_count"`
	FailedCount    int    `json:"failed_count"`
	Summary        string `json:"summary"`
}

func truncateRunes(raw string, maxRunes int) (string, bool) {
	if maxRunes <= 0 {
		return "", raw != ""
	}
	if utf8.RuneCountInString(raw) <= maxRunes {
		return raw, false
	}
	count := 0
	for idx := range raw {
		if count == maxRunes {
			return raw[:idx], true
		}
		count++
	}
	return raw, false
}

func summarizeNormalizedScriptForMCP(ns *contracts.StudioNormalizedScript) *studioNormalizedScriptSummaryMCP {
	if ns == nil {
		return nil
	}
	chars := ns.Characters
	if chars == nil {
		chars = []string{}
	}
	scenes := make([]studioScriptSceneSummaryMCP, 0, len(ns.Scenes))
	for _, sc := range ns.Scenes {
		dur := 0
		for _, b := range sc.Beats {
			dur += b.DurationSec
		}
		scenes = append(scenes, studioScriptSceneSummaryMCP{
			Code:        sc.Code,
			Title:       sc.Title,
			Location:    sc.Location,
			TimeOfDay:   sc.TimeOfDay,
			BeatCount:   len(sc.Beats),
			DurationSec: dur,
		})
	}
	return &studioNormalizedScriptSummaryMCP{
		Title:       ns.Title,
		Genre:       string(ns.Genre),
		AspectRatio: ns.AspectRatio,
		Logline:     ns.Logline,
		Language:    ns.Language,
		Characters:  chars,
		Scenes:      scenes,
	}
}

func (s *Service) shouldCompactEpisode(res contracts.StudioEpisodeDetailResult, opts episodeMCPViewOpts, limits Limits) bool {
	if opts.ShotOffset > 0 || opts.ShotLimit > 0 {
		return true
	}
	if opts.Compact != nil {
		return *opts.Compact
	}
	return len(res.Shots) > limits.StudioCompactShotThreshold ||
		utf8.RuneCountInString(res.RawScript) > limits.StudioLongScriptChunkChars
}

// projectEpisodeForMCP projects a full StudioEpisodeDetailResult into a compact, paginated
// MCP response when thresholds or explicit compact/paging options apply.
func (s *Service) projectEpisodeForMCP(res contracts.StudioEpisodeDetailResult, opts episodeMCPViewOpts) any {
	limits := s.limits.withDefaults()
	if !s.shouldCompactEpisode(res, opts, limits) {
		return res
	}

	rawChars := utf8.RuneCountInString(res.RawScript)
	rawScript := res.RawScript
	rawTruncated := false
	if !opts.IncludeRawScript {
		rawScript, rawTruncated = truncateRunes(res.RawScript, limits.StudioCompactTextPreviewChars)
	}

	counts := studioEpisodeCompactCountsMCP{
		Assets:         len(res.Assets),
		Shots:          len(res.Shots),
		RawScriptChars: rawChars,
	}
	if res.NormalizedScript != nil {
		counts.Scenes = len(res.NormalizedScript.Scenes)
		for _, sc := range res.NormalizedScript.Scenes {
			counts.Beats += len(sc.Beats)
		}
	}
	for _, sh := range res.Shots {
		if strings.TrimSpace(sh.KeyframePath) != "" {
			counts.KeyframesReady++
		}
		if strings.TrimSpace(sh.VideoPath) != "" {
			counts.VideosReady++
		}
		if strings.TrimSpace(sh.AudioPath) != "" {
			counts.TTSReady++
		}
	}

	offset := max(0, opts.ShotOffset)
	limit := opts.ShotLimit
	if limit <= 0 {
		limit = limits.StudioDefaultShotPageSize
	}
	totalShots := len(res.Shots)
	start := min(offset, totalShots)
	end := min(start+limit, totalShots)
	pagedShots := make([]contracts.StudioShot, 0, end-start)
	pagedShots = append(pagedShots, res.Shots[start:end]...)

	assets := res.Assets
	if assets == nil {
		assets = []contracts.StudioAsset{}
	}

	out := studioEpisodeCompactMCPResult{
		Compact:            true,
		Project:            res.Project,
		Episode:            res.Episode,
		Assets:             assets,
		FinalVideoPath:     res.FinalVideoPath,
		FinalVideoAssetID:  res.FinalVideoAssetID,
		Counts:             counts,
		RawScript:          rawScript,
		RawScriptTruncated: rawTruncated,
		RawScriptChars:     rawChars,
		Shots:              pagedShots,
		ShotOffset:         offset,
		ShotLimit:          limit,
		TotalShots:         totalShots,
		HasMoreShots:       end < totalShots,
		NextShotOffset:     end,
	}
	if res.NormalizedScript != nil {
		if opts.IncludeNormalizedScript {
			out.NormalizedScript = res.NormalizedScript
		} else {
			out.NormalizedScriptSummary = summarizeNormalizedScriptForMCP(res.NormalizedScript)
		}
	}
	return out
}

// projectProjectForMCP applies compact projection to a project's ActiveEpisode when applicable.
func (s *Service) projectProjectForMCP(res contracts.StudioProjectDetailResult, compact *bool) any {
	var projectedEp any
	if res.ActiveEpisode != nil {
		projectedEp = s.projectEpisodeForMCP(*res.ActiveEpisode, episodeMCPViewOpts{Compact: compact})
		if _, uncompacted := projectedEp.(contracts.StudioEpisodeDetailResult); uncompacted && (compact == nil || !*compact) {
			return res
		}
	} else if compact == nil || !*compact {
		return res
	}

	episodes := res.Episodes
	if episodes == nil {
		episodes = []contracts.StudioEpisode{}
	}
	assets := res.Assets
	if assets == nil {
		assets = []contracts.StudioAsset{}
	}
	return studioProjectCompactMCPResult{
		Compact:       true,
		Project:       res.Project,
		Episodes:      episodes,
		Assets:        assets,
		ActiveEpisode: projectedEp,
	}
}

// projectBatchShotsForMCP returns a compact batch receipt when episode shot count exceeds threshold
// or compaction is forced.
func (s *Service) projectBatchShotsForMCP(res contracts.StudioShotListResult, upsertedSeqs map[int]bool, upsertedIDs map[string]bool, forceCompact bool) any {
	limits := s.limits.withDefaults()
	if len(res.Shots) <= limits.StudioCompactShotThreshold && !forceCompact {
		return res
	}
	matched := make([]contracts.StudioShot, 0, len(upsertedIDs)+len(upsertedSeqs))
	var seqRange *studioSeqRangeMCP
	for _, sh := range res.Shots {
		if upsertedIDs[sh.ID] || upsertedSeqs[sh.Seq] {
			matched = append(matched, sh)
			if seqRange == nil {
				seqRange = &studioSeqRangeMCP{Min: sh.Seq, Max: sh.Seq}
			} else {
				if sh.Seq < seqRange.Min {
					seqRange.Min = sh.Seq
				}
				if sh.Seq > seqRange.Max {
					seqRange.Max = sh.Seq
				}
			}
		}
	}
	return studioBatchShotsCompactMCPResult{
		Compact:       true,
		TotalShots:    len(res.Shots),
		UpsertedCount: len(matched),
		Shots:         matched,
		SeqRange:      seqRange,
	}
}

// projectShotUpsertForMCP returns a compact single-shot receipt when episode shot count exceeds threshold.
func (s *Service) projectShotUpsertForMCP(res contracts.StudioShotUpsertResult) any {
	limits := s.limits.withDefaults()
	if len(res.Shots) <= limits.StudioCompactShotThreshold {
		return res
	}
	return studioShotUpsertCompactMCPResult{
		Compact:    true,
		Shot:       res.Shot,
		TotalShots: len(res.Shots),
	}
}

// projectRunStageForMCP applies compact projection to the episode returned by RunStage.
func (s *Service) projectRunStageForMCP(res contracts.StudioRunStageResult) any {
	projectedEp := s.projectEpisodeForMCP(res.Episode, episodeMCPViewOpts{})
	if _, uncompacted := projectedEp.(contracts.StudioEpisodeDetailResult); uncompacted {
		return res
	}
	return studioRunStageCompactMCPResult{
		Compact:        true,
		Episode:        projectedEp,
		OutputPath:     res.OutputPath,
		OutputAssetID:  res.OutputAssetID,
		CompletedCount: res.CompletedCount,
		FailedCount:    res.FailedCount,
		Summary:        res.Summary,
	}
}
