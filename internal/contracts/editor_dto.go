package contracts

import (
	"fmt"
	"math"
	"slices"
	"strings"

	"app/internal/apperr"
	domaineditor "app/internal/domain/editor"
)

// Action names for standalone Video Editor (/editor).
const (
	EventRenderPressure        = "system:render_pressure"
	ActionEditorProjectList    = "editor:project_list"
	ActionEditorProjectCreate  = "editor:project_create"
	ActionEditorProjectGet     = "editor:project_get"
	ActionEditorProjectRename  = "editor:project_rename"
	ActionEditorProjectDelete  = "editor:project_delete"
	ActionEditorOpenFromStudio = "editor:open_from_studio"
	ActionEditorApplyOps       = "editor:apply_ops"
	ActionEditorUndo           = "editor:undo"
	ActionEditorRedo           = "editor:redo"
	ActionEditorImportMedia    = "editor:import_media"
	ActionEditorExport         = "editor:export"
	ActionEditorEncoders       = "editor:encoders"
	ActionEditorSignCacheURL   = "editor:sign_cache_url"
	ActionEditorExtractFrame   = "editor:extract_frame"
	ActionEditorImportLUT      = "editor:import_lut"
	ActionEditorAutoLevel      = "editor:auto_level"
	ActionEditorAnalyzeMedia   = "editor:analyze_media"
	ActionEditorGetAnalysis    = "editor:get_analysis"
	ActionEditorSearchMedia    = "editor:search_media"
	ActionEditorCutToBeat      = "editor:cut_to_beat"
)

// Server-pushed event names for standalone Video Editor (/editor).
const (
	EventEditorDelta           = "editor:delta"
	EventEditorProjectUpdated  = "editor:project_updated"
	EventEditorMediaCacheReady = "editor:media_cache_ready"
)

// EditorExportQuality enumerates export quality presets exposed by /editor.
type EditorExportQuality string

const (
	EditorQualityFast     EditorExportQuality = "fast"
	EditorQualityBalanced EditorExportQuality = "balanced"
	EditorQualityHigh     EditorExportQuality = "high"
)

// EditorExportQualities returns all valid export quality presets.
func EditorExportQualities() []EditorExportQuality {
	return []EditorExportQuality{EditorQualityFast, EditorQualityBalanced, EditorQualityHigh}
}

// EditorExportEncoder enumerates H.264 encoder options exposed by /editor.
type EditorExportEncoder string

const (
	EditorEncoderAuto  EditorExportEncoder = "auto"
	EditorEncoderNVENC EditorExportEncoder = "h264_nvenc"
	EditorEncoderQSV   EditorExportEncoder = "h264_qsv"
	EditorEncoderAMF   EditorExportEncoder = "h264_amf"
	EditorEncoderX264  EditorExportEncoder = "libx264"
)

// EditorExportEncoders returns all valid encoder selector values.
func EditorExportEncoders() []EditorExportEncoder {
	return []EditorExportEncoder{
		EditorEncoderAuto,
		EditorEncoderNVENC,
		EditorEncoderQSV,
		EditorEncoderAMF,
		EditorEncoderX264,
	}
}

// EditorExportFormat enumerates container/codec presets exposed by /editor export.
type EditorExportFormat string

const (
	EditorFormatMP4H264   EditorExportFormat = "mp4_h264"
	EditorFormatWebMVP9   EditorExportFormat = "webm_vp9"
	EditorFormatMOVProRes EditorExportFormat = "mov_prores"
	EditorFormatAudioMP3  EditorExportFormat = "audio_mp3"
	EditorFormatAudioWAV  EditorExportFormat = "audio_wav"
)

// EditorExportFormats returns all supported export format identifiers.
func EditorExportFormats() []EditorExportFormat {
	return []EditorExportFormat{
		EditorFormatMP4H264,
		EditorFormatWebMVP9,
		EditorFormatMOVProRes,
		EditorFormatAudioMP3,
		EditorFormatAudioWAV,
	}
}

// EditorExportUpscale enumerates optional upscale resolution targets exposed by /editor export.
type EditorExportUpscale string

const (
	EditorUpscaleNone  EditorExportUpscale = "none"
	EditorUpscale1080p EditorExportUpscale = "1080p"
	EditorUpscale4K    EditorExportUpscale = "4k"
)

// EditorExportUpscales returns all supported export upscale targets.
func EditorExportUpscales() []EditorExportUpscale {
	return []EditorExportUpscale{
		EditorUpscaleNone,
		EditorUpscale1080p,
		EditorUpscale4K,
	}
}

// EditorCacheKind enumerates cache asset buckets under <project>/cache/.
type EditorCacheKind string

const (
	EditorCacheWaveforms  EditorCacheKind = "waveforms"
	EditorCacheFilmstrips EditorCacheKind = "filmstrips"
	EditorCacheProxies    EditorCacheKind = "proxies"
	EditorCacheAnalysis   EditorCacheKind = "analysis"
	EditorCacheLUTs       EditorCacheKind = "luts"
)

// EditorCacheKinds returns all valid editor cache kinds.
func EditorCacheKinds() []EditorCacheKind {
	return []EditorCacheKind{
		EditorCacheWaveforms,
		EditorCacheFilmstrips,
		EditorCacheProxies,
		EditorCacheAnalysis,
		EditorCacheLUTs,
	}
}

// EditorCacheURLs holds short-lived signed URLs for one MediaItem's cache artifacts.
type EditorCacheURLs struct {
	WaveformURL   string `json:"waveform_url,omitempty"`
	FilmstripURL  string `json:"filmstrip_url,omitempty"`
	ProxyURL      string `json:"proxy_url,omitempty"`
	BeatsURL      string `json:"beats_url,omitempty"`
	TranscriptURL string `json:"transcript_url,omitempty"`
}

// EditorProjectSnapshot carries an editor project's SQLite index record, authoritative document,
// undo/redo metadata, and signed cache URLs keyed by media item ID.
type EditorProjectSnapshot struct {
	Record    domaineditor.ProjectRecord   `json:"record"`
	Document  domaineditor.ProjectDocument `json:"document"`
	CanUndo   bool                         `json:"can_undo"`
	CanRedo   bool                         `json:"can_redo"`
	UndoLabel string                       `json:"undo_label,omitempty"`
	RedoLabel string                       `json:"redo_label,omitempty"`
	CacheURLs map[string]EditorCacheURLs   `json:"cache_urls,omitempty"`
}

// EditorProjectListResult answers editor:project_list.
type EditorProjectListResult struct {
	Projects []domaineditor.ProjectRecord `json:"projects"`
}

// EditorProjectCreatePayload creates a new standalone video editor project.
type EditorProjectCreatePayload struct {
	Title           string  `json:"title"`
	Slug            string  `json:"slug,omitempty"`
	Width           int     `json:"width,omitempty"`
	Height          int     `json:"height,omitempty"`
	FPS             float64 `json:"fps,omitempty"`
	StudioProjectID string  `json:"studio_project_id,omitempty"`
	StudioEpisodeID string  `json:"studio_episode_id,omitempty"`
}

// Validate checks EditorProjectCreatePayload.
func (p EditorProjectCreatePayload) Validate() error {
	if strings.TrimSpace(p.Title) == "" {
		return apperr.Validation("project title is required").WithMsg("errors.editor.title_required", nil)
	}
	if p.Width != 0 && (p.Width < domaineditor.MinDim || p.Width > domaineditor.DefaultMaxDim) {
		return apperr.Validation("width out of range")
	}
	if p.Height != 0 && (p.Height < domaineditor.MinDim || p.Height > domaineditor.DefaultMaxDim) {
		return apperr.Validation("height out of range")
	}
	if p.FPS != 0 && (p.FPS < domaineditor.MinFPS || p.FPS > domaineditor.MaxFPS) {
		return apperr.Validation("fps out of range")
	}
	return nil
}

// EditorIDPayload targets an editor project by ID or slug.
type EditorIDPayload struct {
	ProjectID string `json:"project_id"`
}

// Validate checks EditorIDPayload.
func (p EditorIDPayload) Validate() error {
	if strings.TrimSpace(p.ProjectID) == "" {
		return apperr.Validation("project_id is required")
	}
	return nil
}

// EditorProjectRenamePayload updates a project's display title.
type EditorProjectRenamePayload struct {
	ProjectID string `json:"project_id"`
	Title     string `json:"title"`
}

// Validate checks EditorProjectRenamePayload.
func (p EditorProjectRenamePayload) Validate() error {
	if strings.TrimSpace(p.ProjectID) == "" {
		return apperr.Validation("project_id is required")
	}
	if strings.TrimSpace(p.Title) == "" {
		return apperr.Validation("title is required").WithMsg("errors.editor.title_required", nil)
	}
	return nil
}

// EditorOpenFromStudioPayload opens or creates an /editor project linked to a Studio episode.
type EditorOpenFromStudioPayload struct {
	EpisodeID string `json:"episode_id"`
}

// Validate checks EditorOpenFromStudioPayload.
func (p EditorOpenFromStudioPayload) Validate() error {
	if strings.TrimSpace(p.EpisodeID) == "" {
		return apperr.Validation("episode_id is required")
	}
	return nil
}

// EditorApplyOpsPayload atomically executes NLE operations against an editor project.
type EditorApplyOpsPayload struct {
	SkipSelfEvent    bool                    `json:"skip_self_event,omitempty"`
	ProjectID        string                  `json:"project_id"`
	ExpectedRevision int                     `json:"expected_revision,omitempty"`
	Origin           domaineditor.EditOrigin `json:"origin,omitempty"`
	Label            string                  `json:"label,omitempty"`
	Ops              []domaineditor.EditOp   `json:"ops"`
}

// Validate checks EditorApplyOpsPayload.
func (p EditorApplyOpsPayload) Validate() error {
	if strings.TrimSpace(p.ProjectID) == "" {
		return apperr.Validation("project_id is required")
	}
	if len(p.Ops) == 0 {
		return apperr.Validation("ops must contain at least one operation")
	}
	if p.Origin != "" && !p.Origin.Valid() {
		return apperr.Validation(fmt.Sprintf("invalid edit origin %q", p.Origin))
	}
	for i, op := range p.Ops {
		if !op.Op.Valid() {
			return apperr.Validation(fmt.Sprintf("ops[%d]: unsupported op %q", i, op.Op))
		}
	}
	return nil
}

// EditorHistoryPayload executes Undo or Redo on a project.
type EditorHistoryPayload struct {
	ProjectID        string                  `json:"project_id"`
	Origin           domaineditor.EditOrigin `json:"origin,omitempty"`
	ExpectedRevision int64                   `json:"expected_revision,omitempty"`
}

// EditorUndoPayload and EditorRedoPayload alias EditorHistoryPayload for undo/redo callers.
type (
	EditorUndoPayload = EditorHistoryPayload
	EditorRedoPayload = EditorHistoryPayload
)

// Validate checks EditorHistoryPayload.
func (p EditorHistoryPayload) Validate() error {
	if strings.TrimSpace(p.ProjectID) == "" {
		return apperr.Validation("project_id is required")
	}
	if p.Origin != "" && !p.Origin.Valid() {
		return apperr.Validation(fmt.Sprintf("invalid edit origin %q", p.Origin))
	}
	if p.ExpectedRevision < 0 {
		return apperr.Validation("expected_revision must be >= 0")
	}
	return nil
}

// EditorImportMediaPayload imports files, a folder, or Media Library assets into a project's bin.
type EditorImportMediaPayload struct {
	ProjectID string   `json:"project_id"`
	Paths     []string `json:"paths,omitempty"`
	AssetIDs  []string `json:"asset_ids,omitempty"`
	Folder    string   `json:"folder,omitempty"`
}

// Validate checks EditorImportMediaPayload.
func (p EditorImportMediaPayload) Validate() error {
	if strings.TrimSpace(p.ProjectID) == "" {
		return apperr.Validation("project_id is required")
	}
	if len(p.Paths) == 0 && len(p.AssetIDs) == 0 && strings.TrimSpace(p.Folder) == "" {
		return apperr.Validation("at least one of paths, asset_ids, or folder is required")
	}
	return nil
}

// EditorImportMediaResult answers editor:import_media.
type EditorImportMediaResult struct {
	Snapshot EditorProjectSnapshot    `json:"snapshot"`
	Added    []domaineditor.MediaItem `json:"added"`
}

// EditorExportPayload requests FFmpeg export of an editor project.
type EditorExportPayload struct {
	ProjectID      string                      `json:"project_id"`
	OutputDir      string                      `json:"output_dir,omitempty"`
	OutputName     string                      `json:"output_name,omitempty"`
	Format         EditorExportFormat          `json:"format,omitempty"`
	Upscale        EditorExportUpscale         `json:"upscale,omitempty"`
	Encoder        EditorExportEncoder         `json:"encoder,omitempty"`
	Quality        EditorExportQuality         `json:"quality,omitempty"`
	Resolution     string                      `json:"resolution,omitempty"`
	FPS            float64                     `json:"fps,omitempty"`
	InPointMs      *int64                      `json:"in_point_ms,omitempty"`
	OutPointMs     *int64                      `json:"out_point_ms,omitempty"`
	UseInOutRange  *bool                       `json:"use_in_out_range,omitempty"`
	Overwrite      bool                        `json:"overwrite,omitempty"`
	LoudnessTarget domaineditor.LoudnessTarget `json:"loudness_target,omitempty"`
	AspectRatio    string                      `json:"aspect_ratio,omitempty"`
	ReframeX       *float64                    `json:"reframe_x,omitempty"` // [-1.0, 1.0], 0 = centered
	ReframeY       *float64                    `json:"reframe_y,omitempty"` // [-1.0, 1.0], 0 = centered
}

// Validate checks EditorExportPayload.
func (p EditorExportPayload) Validate() error {
	if strings.TrimSpace(p.ProjectID) == "" {
		return apperr.Validation("project_id is required")
	}
	if p.Format != "" && !slices.Contains(EditorExportFormats(), p.Format) {
		return apperr.Validation(fmt.Sprintf("unsupported export format %q", p.Format))
	}
	if p.Upscale != "" && !slices.Contains(EditorExportUpscales(), p.Upscale) {
		return apperr.Validation(fmt.Sprintf("unsupported upscale target %q", p.Upscale))
	}
	if p.Encoder != "" && !slices.Contains(EditorExportEncoders(), p.Encoder) {
		return apperr.Validation(fmt.Sprintf("unsupported encoder %q", p.Encoder))
	}
	if p.Quality != "" && !slices.Contains(EditorExportQualities(), p.Quality) {
		return apperr.Validation(fmt.Sprintf("unsupported quality %q", p.Quality))
	}
	if p.FPS != 0 && (p.FPS < domaineditor.MinFPS || p.FPS > domaineditor.MaxFPS) {
		return apperr.Validation("fps out of range")
	}
	if p.LoudnessTarget != "" && !p.LoudnessTarget.Valid() {
		return apperr.Validation(fmt.Sprintf("unsupported loudness_target %q", p.LoudnessTarget))
	}
	switch strings.TrimSpace(p.AspectRatio) {
	case "", "source", "16:9", "9:16", "1:1", "4:5", "4:3":
	default:
		return apperr.Validation(fmt.Sprintf("unsupported aspect_ratio %q", p.AspectRatio))
	}
	if p.ReframeX != nil && (math.IsNaN(*p.ReframeX) || math.IsInf(*p.ReframeX, 0) || *p.ReframeX < -1.0 || *p.ReframeX > 1.0) {
		return apperr.Validation("reframe_x must be between -1.0 and 1.0 (0 = centered)")
	}
	if p.ReframeY != nil && (math.IsNaN(*p.ReframeY) || math.IsInf(*p.ReframeY, 0) || *p.ReframeY < -1.0 || *p.ReframeY > 1.0) {
		return apperr.Validation("reframe_y must be between -1.0 and 1.0 (0 = centered)")
	}
	return nil
}

// EditorEncoderInfo describes one detected host video encoder candidate.
type EditorEncoderInfo struct {
	ID        string `json:"id"`
	Label     string `json:"label"`
	Hardware  bool   `json:"hardware"`
	Available bool   `json:"available"`
}

// EditorEncodersResult answers editor:encoders.
type EditorEncodersResult struct {
	Encoders []EditorEncoderInfo `json:"encoders"`
}

// EditorSignCacheURLPayload requests a signed /api/editor/cache URL.
type EditorSignCacheURLPayload struct {
	ProjectID string          `json:"project_id"`
	Kind      EditorCacheKind `json:"kind"`
	File      string          `json:"file"`
}

// Validate checks EditorSignCacheURLPayload.
func (p EditorSignCacheURLPayload) Validate() error {
	if strings.TrimSpace(p.ProjectID) == "" {
		return apperr.Validation("project_id is required")
	}
	if !slices.Contains(EditorCacheKinds(), p.Kind) {
		return apperr.Validation(fmt.Sprintf("unsupported cache kind %q", p.Kind))
	}
	if strings.TrimSpace(p.File) == "" {
		return apperr.Validation("file is required")
	}
	return nil
}

// EditorSignCacheURLResult answers editor:sign_cache_url.
type EditorSignCacheURLResult struct {
	URL string `json:"url"`
}

// EditorExtractFramePayload requests a JPEG preview frame or clip contact sheet.
type EditorExtractFramePayload struct {
	ProjectID    string `json:"project_id"`
	TimeMs       int64  `json:"time_ms,omitempty"`
	ClipID       string `json:"clip_id,omitempty"`
	ContactSheet bool   `json:"contact_sheet,omitempty"`
}

// Validate checks EditorExtractFramePayload.
func (p EditorExtractFramePayload) Validate() error {
	if strings.TrimSpace(p.ProjectID) == "" {
		return apperr.Validation("project_id is required")
	}
	if p.TimeMs < 0 {
		return apperr.Validation("time_ms must be >= 0")
	}
	return nil
}

// EditorExtractFrameResult answers editor:extract_frame.
type EditorExtractFrameResult struct {
	FilePath string `json:"file_path"`
	TimeMs   int64  `json:"time_ms"`
}

// EditorProjectUpdatedEvent is pushed on editor:project_updated after every atomic user/agent/undo/redo edit.
type EditorProjectUpdatedEvent struct {
	ProjectID       string                       `json:"project_id"`
	Revision        int                          `json:"revision"`
	Origin          domaineditor.EditOrigin      `json:"origin"`
	Label           string                       `json:"label"`
	AffectedClipIDs []string                     `json:"affected_clip_ids"`
	CanUndo         bool                         `json:"can_undo"`
	CanRedo         bool                         `json:"can_redo"`
	UndoLabel       string                       `json:"undo_label,omitempty"`
	RedoLabel       string                       `json:"redo_label,omitempty"`
	Document        domaineditor.ProjectDocument `json:"document"`
	Record          domaineditor.ProjectRecord   `json:"record"`
	CacheURLs       map[string]EditorCacheURLs   `json:"cache_urls,omitempty"`
}

type EditorClipSplice struct {
	TrackID string              `json:"track_id"`
	Start   int                 `json:"start"`
	Remove  int                 `json:"remove"`
	Clips   []domaineditor.Clip `json:"clips"`
}
type EditorDeltaEvent struct {
	Additional      []EditorClipSplice         `json:"additional,omitempty"`
	BaseRevision    int                        `json:"base_revision"`
	UpdatedAt       int64                      `json:"updated_at"`
	TrackID         string                     `json:"track_id"`
	Start           int                        `json:"start"`
	Remove          int                        `json:"remove"`
	Clips           []domaineditor.Clip        `json:"clips"`
	ProjectID       string                     `json:"project_id"`
	Revision        int                        `json:"revision"`
	Origin          domaineditor.EditOrigin    `json:"origin"`
	Label           string                     `json:"label"`
	AffectedClipIDs []string                   `json:"affected_clip_ids"`
	CanUndo         bool                       `json:"can_undo"`
	CanRedo         bool                       `json:"can_redo"`
	UndoLabel       string                     `json:"undo_label,omitempty"`
	RedoLabel       string                     `json:"redo_label,omitempty"`
	Record          domaineditor.ProjectRecord `json:"record"`
	CacheURLs       map[string]EditorCacheURLs `json:"cache_urls,omitempty"`
}

// EditorMediaCacheReadyEvent is pushed on editor:media_cache_ready when background waveform/filmstrip/proxy completes.
type EditorMediaCacheReadyEvent struct {
	ProjectID string                 `json:"project_id"`
	MediaID   string                 `json:"media_id"`
	Revision  int                    `json:"revision"`
	Item      domaineditor.MediaItem `json:"item"`
	CacheURLs EditorCacheURLs        `json:"cache_urls"`
}

// EditorImportLUTPayload imports a local .cube 3D LUT file into a project's cache/luts bucket.
type EditorImportLUTPayload struct {
	ProjectID string `json:"project_id"`
	FilePath  string `json:"file_path"`
}

// Validate checks EditorImportLUTPayload.
func (p EditorImportLUTPayload) Validate() error {
	if strings.TrimSpace(p.ProjectID) == "" {
		return apperr.Validation("project_id is required")
	}
	if strings.TrimSpace(p.FilePath) == "" {
		return apperr.Validation("file_path is required")
	}
	return nil
}

// EditorImportLUTResult answers editor:import_lut.
type EditorImportLUTResult struct {
	LUTPath   string `json:"lut_path"`
	SignedURL string `json:"signed_url,omitempty"`
	Title     string `json:"title,omitempty"`
	Size      int    `json:"size"`
}

// EditorAutoLevelPayload measures LUFS and normalizes clip gain values toward target_lufs.
type EditorAutoLevelPayload struct {
	ProjectID  string   `json:"project_id"`
	ClipIDs    []string `json:"clip_ids"`
	TargetLUFS float64  `json:"target_lufs,omitempty"`
}

// Validate checks EditorAutoLevelPayload.
func (p EditorAutoLevelPayload) Validate() error {
	if strings.TrimSpace(p.ProjectID) == "" {
		return apperr.Validation("project_id is required")
	}
	if len(p.ClipIDs) == 0 {
		return apperr.Validation("clip_ids must contain at least one clip")
	}
	return nil
}

// EditorClipLoudness summarizes measured LUFS and applied gain dB for one clip.
type EditorClipLoudness struct {
	ClipID        string  `json:"clip_id"`
	MeasuredLUFS  float64 `json:"measured_lufs"`
	AppliedGainDB float64 `json:"applied_gain_db"`
}

// EditorAutoLevelResult answers editor:auto_level.
type EditorAutoLevelResult struct {
	Snapshot EditorProjectSnapshot `json:"snapshot"`
	Results  []EditorClipLoudness  `json:"results"`
}

// EditorAnalyzeMediaPayload runs Beat Detection, STT Transcript, or Vision Scene Tagging on a media item.
type EditorAnalyzeMediaPayload struct {
	ProjectID     string `json:"project_id"`
	MediaID       string `json:"media_id"`
	Mode          string `json:"mode"`
	Engine        string `json:"engine,omitempty"`
	Language      string `json:"language,omitempty"`
	ModelRef      string `json:"model_ref,omitempty"`
	ApplyMarkers  bool   `json:"apply_markers,omitempty"`
	ApplyCaptions bool   `json:"apply_captions,omitempty"`
}

// Validate checks EditorAnalyzeMediaPayload.
func (p EditorAnalyzeMediaPayload) Validate() error {
	if strings.TrimSpace(p.ProjectID) == "" {
		return apperr.Validation("project_id is required")
	}
	if strings.TrimSpace(p.MediaID) == "" {
		return apperr.Validation("media_id is required")
	}
	switch strings.TrimSpace(p.Mode) {
	case "beats", "transcript", "scene_tags":
		return nil
	default:
		return apperr.Validation(fmt.Sprintf("unsupported analyze mode %q", p.Mode))
	}
}

// EditorAnalyzeMediaResult answers editor:analyze_media.
type EditorAnalyzeMediaResult struct {
	Snapshot   EditorProjectSnapshot                 `json:"snapshot"`
	MediaID    string                                `json:"media_id"`
	Mode       string                                `json:"mode"`
	Beats      *domaineditor.MediaBeatsAnalysis      `json:"beats,omitempty"`
	Transcript *domaineditor.MediaTranscriptAnalysis `json:"transcript,omitempty"`
	SceneTags  []string                              `json:"scene_tags,omitempty"`
	Notes      string                                `json:"notes,omitempty"`
}

// EditorGetAnalysisPayload fetches persisted beat and transcript analysis JSON for one or all bin items.
type EditorGetAnalysisPayload struct {
	ProjectID string `json:"project_id"`
	MediaID   string `json:"media_id,omitempty"`
}

// Validate checks EditorGetAnalysisPayload.
func (p EditorGetAnalysisPayload) Validate() error {
	if strings.TrimSpace(p.ProjectID) == "" {
		return apperr.Validation("project_id is required")
	}
	return nil
}

// EditorMediaAnalysisEntry holds cached analysis outputs for one media bin item.
type EditorMediaAnalysisEntry struct {
	MediaID    string                                `json:"media_id"`
	Beats      *domaineditor.MediaBeatsAnalysis      `json:"beats,omitempty"`
	Transcript *domaineditor.MediaTranscriptAnalysis `json:"transcript,omitempty"`
}

// EditorGetAnalysisResult answers editor:get_analysis.
type EditorGetAnalysisResult struct {
	Entries []EditorMediaAnalysisEntry `json:"entries"`
}

// EditorSearchMediaPayload searches bin filenames, notes, scene_tags, and cached transcript text.
type EditorSearchMediaPayload struct {
	ProjectID string `json:"project_id"`
	Query     string `json:"query"`
}

// Validate checks EditorSearchMediaPayload.
func (p EditorSearchMediaPayload) Validate() error {
	if strings.TrimSpace(p.ProjectID) == "" {
		return apperr.Validation("project_id is required")
	}
	return nil
}

// EditorTranscriptMatch pinpoints one matching transcript segment inside a media item.
type EditorTranscriptMatch struct {
	BlockID string `json:"block_id"`
	StartMs int64  `json:"start_ms"`
	EndMs   int64  `json:"end_ms"`
	Text    string `json:"text"`
}

// EditorMediaSearchHit describes one matching media item across metadata and speech transcripts.
type EditorMediaSearchHit struct {
	MediaID           string                  `json:"media_id"`
	Name              string                  `json:"name"`
	MatchFields       []string                `json:"match_fields"`
	TranscriptMatches []EditorTranscriptMatch `json:"transcript_matches,omitempty"`
}

// EditorSearchMediaResult answers editor:search_media.
type EditorSearchMediaResult struct {
	Hits []EditorMediaSearchHit `json:"hits"`
}

// EditorCutToBeatPayload aligns or cuts visual clips onto detected audio beats on a target track.
type EditorCutToBeatPayload struct {
	ProjectID     string   `json:"project_id"`
	AudioMediaID  string   `json:"audio_media_id,omitempty"`
	AudioTrackID  string   `json:"audio_track_id,omitempty"`
	TargetTrackID string   `json:"target_track_id,omitempty"`
	ClipIDs       []string `json:"clip_ids,omitempty"`
	EveryNBeats   int      `json:"every_n_beats,omitempty"`
}

// Validate checks EditorCutToBeatPayload.
func (p EditorCutToBeatPayload) Validate() error {
	if strings.TrimSpace(p.ProjectID) == "" {
		return apperr.Validation("project_id is required")
	}
	if p.EveryNBeats < 0 {
		return apperr.Validation("every_n_beats must be >= 0")
	}
	return nil
}
