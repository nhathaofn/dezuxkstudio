package contracts

import (
	"encoding/json"
	"fmt"
	"math"
	"strconv"
	"strings"

	domaineditor "app/internal/domain/editor"
	"app/internal/engine"
)

// Built-in workflow node type identifiers.
const (
	NodeTypeWatermarkRemover      = "tool.watermark_remover"
	NodeTypeImageGenerate         = "tool.generate_image"
	NodeTypeVideoGenerate         = "tool.generate_video"
	NodeTypeTTSGenerate           = "tool.generate_tts"
	NodeTypeProviderList          = "tool.provider_list"
	NodeTypeProviderSetup         = "tool.provider_setup"
	NodeTypeProviderTest          = "tool.provider_test"
	NodeTypeProviderActivate      = "tool.provider_activate"
	NodeTypeProviderDelete        = "tool.provider_delete"
	NodeTypeProviderDiscoverModel = "tool.provider_discover_models"
	NodeTypeProviderSetDefault    = "tool.provider_set_default"
	NodeTypeProviderSettings      = "tool.provider_settings"
	NodeTypeScriptNormalize       = "tool.script_normalize"
	NodeTypeExtractAssets         = "tool.extract_assets"
	NodeTypeAuthorShotPrompts     = "tool.author_shot_prompts"
	NodeTypeProbeMedia            = "tool.probe_media"
	NodeTypeVideoConcatBasic      = "tool.video_concat_basic"
	NodeTypeBatchPreflight        = "tool.batch_preflight"
	NodeTypeGridSplit             = "tool.grid_split"
	NodeTypeMaskEdit              = "tool.mask_edit"
	NodeTypeExtractFrames         = "tool.extract_frames"
	NodeTypeTTSDubMux             = "tool.tts_dub_mux"
	NodeTypeLipSyncGenerate       = "tool.lipsync_generate"
	NodeTypeQCReview              = "tool.qc_review"
	NodeTypeVideoWMRemove         = "tool.video_watermark_remove"
	NodeTypeVideoContactSheet     = "tool.video_contact_sheet"
	NodeTypeEditorExport          = "tool.editor_export"
	NodeTypeEditorAnalyze         = "tool.editor_analyze"
)

// RemoverInput is the input payload for the watermark remover node.
type RemoverInput struct {
	Image        engine.ImageInputRef  `json:"image,omitempty"`
	Images       engine.ImageInputRefs `json:"images,omitempty"`
	InPlace      bool                  `json:"inplace,omitempty"`
	OutputDir    string                `json:"output_dir,omitempty"`
	Workers      int                   `json:"workers,omitempty"`
	Corner       string                `json:"corner,omitempty"`
	MinScore     float64               `json:"min_score,omitempty"`
	MinGain      float64               `json:"min_gain,omitempty"`
	MaxGain      float64               `json:"max_gain,omitempty"`
	CopyClean    *bool                 `json:"copy_clean,omitempty"`
	PreserveTree *bool                 `json:"preserve_tree,omitempty"`
}

// RemoverItem provides execution details for each processed image.
type RemoverItem struct {
	Path     string  `json:"path"`
	OutPath  string  `json:"out_path"`
	Detected bool    `json:"detected"`
	Score    float64 `json:"score"`
	Size     int     `json:"size,omitempty"`
	Error    string  `json:"error,omitempty"`
	Status   string  `json:"status,omitempty"`
	Reason   string  `json:"reason,omitempty"`
	AssetID  string  `json:"asset_id,omitempty"`
}

// RemoverOutput is the output payload produced by the watermark remover node.
type RemoverOutput struct {
	Image         engine.MediaRef   `json:"image"`
	Images        []engine.MediaRef `json:"images"`
	Detected      bool              `json:"detected"`
	TotalCount    int               `json:"total_count"`
	DetectedCount int               `json:"detected_count"`
	Results       []RemoverItem     `json:"results"`
}

// ImageGenerateInput is the merged input+params contract for tool.generate_image.
type ImageGenerateInput struct {
	Prompt          string                `json:"prompt"`
	ReferenceImages engine.ImageInputRefs `json:"reference_images,omitempty"`
	Model           string                `json:"model,omitempty"`
	AspectRatio     string                `json:"aspect_ratio,omitempty"`
	Resolution      string                `json:"resolution,omitempty"`
	Seed            *int                  `json:"seed,omitempty"`
	OutputDir       string                `json:"output_dir,omitempty"`
}

// ImageGenerateOutput is the typed result returned by tool.generate_image.
type ImageGenerateOutput struct {
	Image     engine.MediaRef `json:"image"`
	Path      string          `json:"path"`
	MimeType  string          `json:"mimeType"`
	Provider  string          `json:"provider"`
	Model     string          `json:"model"`
	SizeBytes int64           `json:"sizeBytes"`
	AssetID   string          `json:"asset_id,omitempty"`
}

// VideoGenerateInput is the merged input+params contract for tool.generate_video.
type VideoGenerateInput struct {
	Prompt          string                `json:"prompt,omitempty"`
	StartImage      engine.ImageInputRef  `json:"start_image,omitempty"`
	EndImage        engine.ImageInputRef  `json:"end_image,omitempty"`
	ReferenceImages engine.ImageInputRefs `json:"reference_images,omitempty"`
	Model           string                `json:"model,omitempty"`
	AspectRatio     string                `json:"aspect_ratio,omitempty"`
	Resolution      string                `json:"resolution,omitempty"`
	QualityMode     string                `json:"quality_mode,omitempty"`
	Duration        int                   `json:"duration,omitempty"`
	GenerateAudio   bool                  `json:"generate_audio,omitempty"`
	Seed            *int                  `json:"seed,omitempty"`
	OutputDir       string                `json:"output_dir,omitempty"`
}

// VideoGenerateOutput is the typed result returned by tool.generate_video.
type VideoGenerateOutput struct {
	Video     engine.MediaRef `json:"video"`
	Path      string          `json:"path"`
	MimeType  string          `json:"mimeType"`
	Provider  string          `json:"provider"`
	Model     string          `json:"model"`
	Duration  float64         `json:"duration"`
	SizeBytes int64           `json:"sizeBytes"`
	AssetID   string          `json:"asset_id,omitempty"`
}

// TTSGenerateInput is the merged input+params contract for tool.generate_tts.
type TTSGenerateInput struct {
	Text             string  `json:"text"`
	Model            string  `json:"model,omitempty"`
	Voice            string  `json:"voice,omitempty"`
	Format           string  `json:"format,omitempty"`
	Speed            float64 `json:"speed,omitempty"`
	Language         string  `json:"language,omitempty"`
	StyleInstruction string  `json:"style_instruction,omitempty"`
	OutputDir        string  `json:"output_dir,omitempty"`
}

// UnmarshalJSON tolerates speed encoded either as JSON number (1.2) or string ("1.2").
func (in *TTSGenerateInput) UnmarshalJSON(data []byte) error {
	type raw struct {
		Text             string `json:"text"`
		Model            string `json:"model,omitempty"`
		Voice            string `json:"voice,omitempty"`
		Format           string `json:"format,omitempty"`
		Speed            any    `json:"speed,omitempty"`
		Language         string `json:"language,omitempty"`
		StyleInstruction string `json:"style_instruction,omitempty"`
		OutputDir        string `json:"output_dir,omitempty"`
	}
	var r raw
	if err := json.Unmarshal(data, &r); err != nil {
		return err
	}
	in.Text = r.Text
	in.Model = r.Model
	in.Voice = r.Voice
	in.Format = r.Format
	in.Language = r.Language
	in.StyleInstruction = r.StyleInstruction
	in.OutputDir = r.OutputDir
	switch v := r.Speed.(type) {
	case float64:
		in.Speed = v
	case string:
		if strings.TrimSpace(v) != "" {
			parsed, err := strconv.ParseFloat(strings.TrimSpace(v), 64)
			if err != nil {
				return fmt.Errorf("invalid speed %q: %w", v, err)
			}
			in.Speed = parsed
		}
	}
	return nil
}

// TTSGenerateOutput is the typed result returned by tool.generate_tts.
type TTSGenerateOutput struct {
	Audio     engine.MediaRef `json:"audio"`
	Path      string          `json:"path"`
	MimeType  string          `json:"mimeType"`
	Provider  string          `json:"provider"`
	Model     string          `json:"model"`
	SizeBytes int64           `json:"sizeBytes"`
	AssetID   string          `json:"asset_id,omitempty"`
}

// ScriptNormalizeInput is the input+params contract for tool.script_normalize.
type ScriptNormalizeInput struct {
	RawScript      string `json:"raw_script"`
	Genre          string `json:"genre,omitempty"`
	EpisodeTitle   string `json:"episode_title,omitempty"`
	AspectRatio    string `json:"aspect_ratio,omitempty"`
	ScriptLanguage string `json:"script_language,omitempty"`
	Model          string `json:"model,omitempty"`
	ProjectDir     string `json:"project_dir,omitempty"`
}

// ScriptNormalizeOutput is the structured result returned by tool.script_normalize.
type ScriptNormalizeOutput struct {
	NormalizedScriptJSON string `json:"normalized_script_json"`
	ScriptPath           string `json:"script_path,omitempty"`
	SceneCount           int    `json:"scene_count"`
	BeatCount            int    `json:"beat_count"`
	Provider             string `json:"provider"`
	Model                string `json:"model"`
}

// ExtractAssetsInput is the input+params contract for tool.extract_assets.
type ExtractAssetsInput struct {
	NormalizedScriptJSON string `json:"normalized_script_json"`
	StylePrompt          string `json:"style_prompt,omitempty"`
	Model                string `json:"model,omitempty"`
	ProjectDir           string `json:"project_dir,omitempty"`
}

// ExtractAssetsOutput is the structured result returned by tool.extract_assets.
type ExtractAssetsOutput struct {
	AssetBibleJSON string `json:"asset_bible_json"`
	AssetsPath     string `json:"assets_path,omitempty"`
	AssetCount     int    `json:"asset_count"`
	Provider       string `json:"provider"`
	Model          string `json:"model"`
}

// AuthorShotPromptsInput is the input+params contract for tool.author_shot_prompts.
type AuthorShotPromptsInput struct {
	NormalizedScriptJSON string `json:"normalized_script_json"`
	AssetBibleJSON       string `json:"asset_bible_json,omitempty"`
	ProductionMode       string `json:"production_mode,omitempty"`
	ShotModeDefault      string `json:"shot_mode_default,omitempty"`
	DefaultDurationSec   int    `json:"default_duration_sec,omitempty"`
	TargetVideoProvider  string `json:"target_video_provider,omitempty"`
	AllowedDurations     []int  `json:"allowed_durations,omitempty"`
	AudioStrategy        string `json:"audio_strategy,omitempty"`
	StylePrompt          string `json:"style_prompt,omitempty"`
	Model                string `json:"model,omitempty"`
	ProjectDir           string `json:"project_dir,omitempty"`
}

// AuthorShotPromptsOutput is the structured result returned by tool.author_shot_prompts.
type AuthorShotPromptsOutput struct {
	ShotsJSON string `json:"shots_json"`
	ShotsPath string `json:"shots_path,omitempty"`
	ShotCount int    `json:"shot_count"`
	Provider  string `json:"provider"`
	Model     string `json:"model"`
}

// ProbeMediaInput is the input contract for tool.probe_media.
type ProbeMediaInput struct {
	Media engine.ImageInputRef `json:"media,omitempty"`
	Audio engine.ImageInputRef `json:"audio,omitempty"`
}

// ProbeMediaOutput is the structured probe output returned by tool.probe_media.
type ProbeMediaOutput struct {
	ProbeJSON   string   `json:"probe_json"`
	DurationSec float64  `json:"duration_sec"`
	Width       int      `json:"width,omitempty"`
	Height      int      `json:"height,omitempty"`
	FPS         float64  `json:"fps,omitempty"`
	HasAudio    bool     `json:"has_audio"`
	SilentRatio float64  `json:"silent_ratio"`
	VideoCodec  string   `json:"video_codec,omitempty"`
	AudioCodec  string   `json:"audio_codec,omitempty"`
	FormatName  string   `json:"format_name,omitempty"`
	Warnings    []string `json:"warnings,omitempty"`
}

// VideoConcatBasicInput is the input+params contract for tool.video_concat_basic.
type VideoConcatBasicInput struct {
	ClipsManifestJSON  string `json:"clips_manifest_json"`
	OutputDir          string `json:"output_dir,omitempty"`
	NarrationAudioPath string `json:"narration_audio_path,omitempty"`
	Resolution         string `json:"resolution,omitempty"`
	FPS                int    `json:"fps,omitempty"`
}

// VideoConcatBasicOutput is the output produced by tool.video_concat_basic.
type VideoConcatBasicOutput struct {
	Video       engine.MediaRef `json:"video"`
	OutputPath  string          `json:"output_path"`
	AssetID     string          `json:"asset_id,omitempty"`
	DurationSec float64         `json:"duration_sec"`
	ClipCount   int             `json:"clip_count"`
}

// BatchPreflightInput is the input+params contract for tool.batch_preflight.
type BatchPreflightInput struct {
	ProjectID    string  `json:"project_id,omitempty"`
	EpisodeID    string  `json:"episode_id,omitempty"`
	ModelRef     string  `json:"model_ref,omitempty"`
	Capability   string  `json:"capability"`
	ItemCount    int     `json:"item_count"`
	UnitsPerItem float64 `json:"units_per_item,omitempty"`
}

// BatchPreflightMessage describes a localizable warning or blocker returned by batch preflight.
type BatchPreflightMessage struct {
	Message   string            `json:"message"`
	MsgKey    string            `json:"msg_key,omitempty"`
	MsgParams map[string]string `json:"msg_params,omitempty"`
}

// BatchPreflightOutput is returned by tool.batch_preflight.
type BatchPreflightOutput struct {
	Report       string                  `json:"report"`
	Ready        bool                    `json:"ready"`
	ProviderID   string                  `json:"provider_id,omitempty"`
	ModelID      string                  `json:"model_id,omitempty"`
	Capability   string                  `json:"capability"`
	ItemCount    int                     `json:"item_count"`
	Unit         string                  `json:"unit"`
	UnitPriceUSD float64                 `json:"unit_price_usd"`
	EstimatedUSD float64                 `json:"estimated_usd"`
	EstimatedSec int                     `json:"estimated_sec"`
	Warnings     []string                `json:"warnings"`
	WarningItems []BatchPreflightMessage `json:"warning_items"`
	Blockers     []string                `json:"blockers"`
	BlockerItems []BatchPreflightMessage `json:"blocker_items"`
}

// GridSplitInput is the input+params contract for tool.grid_split.
type GridSplitInput struct {
	ImagePath  engine.ImageInputRef `json:"image_path"`
	Rows       int                  `json:"rows,omitempty"`
	Cols       int                  `json:"cols,omitempty"`
	MarginPx   int                  `json:"margin_px,omitempty"`
	GutterPx   int                  `json:"gutter_px,omitempty"`
	RowWeights []float64            `json:"row_weights,omitempty"`
	ColWeights []float64            `json:"col_weights,omitempty"`
	OutputDir  string               `json:"output_dir,omitempty"`
}

// GridPanel describes one cropped cell produced by tool.grid_split.
type GridPanel struct {
	Index   int    `json:"index"`
	Row     int    `json:"row"`
	Col     int    `json:"col"`
	Path    string `json:"path"`
	Width   int    `json:"width"`
	Height  int    `json:"height"`
	AssetID string `json:"asset_id,omitempty"`
}

// GridSplitOutput is returned by tool.grid_split.
type GridSplitOutput struct {
	Images    []engine.MediaRef `json:"images"`
	Panels    []GridPanel       `json:"panels"`
	OutputDir string            `json:"output_dir"`
}

// MaskEditInput is the input+params contract for tool.mask_edit.
type MaskEditInput struct {
	ImagePath   engine.ImageInputRef `json:"image_path"`
	MaskPath    engine.ImageInputRef `json:"mask_path"`
	Prompt      string               `json:"prompt"`
	ModelRef    string               `json:"model_ref,omitempty"`
	AspectRatio string               `json:"aspect_ratio,omitempty"`
	Resolution  string               `json:"resolution,omitempty"`
	Seed        *int                 `json:"seed,omitempty"`
	OutputDir   string               `json:"output_dir,omitempty"`
}

// MaskEditOutput is returned by tool.mask_edit.
type MaskEditOutput struct {
	Image    engine.MediaRef `json:"image"`
	Path     string          `json:"path"`
	AssetID  string          `json:"asset_id,omitempty"`
	MimeType string          `json:"mime_type,omitempty"`
	Provider string          `json:"provider,omitempty"`
	Model    string          `json:"model,omitempty"`
}

// ExtractFramesInput is the input+params contract for tool.extract_frames.
type ExtractFramesInput struct {
	VideoPath     engine.ImageInputRef `json:"video_path"`
	Mode          string               `json:"mode,omitempty"`
	TimestampsSec []float64            `json:"timestamps_sec,omitempty"`
	TimestampsCSV string               `json:"timestamps_csv,omitempty"`
	Count         int                  `json:"count,omitempty"`
	OutputDir     string               `json:"output_dir,omitempty"`
}

// ExtractedFrame describes one saved frame image from tool.extract_frames.
type ExtractedFrame struct {
	Path         string  `json:"path"`
	TimestampSec float64 `json:"timestamp_sec"`
	Width        int     `json:"width,omitempty"`
	Height       int     `json:"height,omitempty"`
	AssetID      string  `json:"asset_id,omitempty"`
}

// ExtractFramesOutput is returned by tool.extract_frames.
type ExtractFramesOutput struct {
	LastFrame     engine.MediaRef  `json:"last_frame"`
	Frames        []ExtractedFrame `json:"frames"`
	LastFramePath string           `json:"last_frame_path,omitempty"`
	OutputDir     string           `json:"output_dir"`
}

// TTSDubMuxInput is the input+params contract for tool.tts_dub_mux.
type TTSDubMuxInput struct {
	VideoPath      engine.ImageInputRef `json:"video_path"`
	Text           string               `json:"text,omitempty"`
	AudioPath      engine.ImageInputRef `json:"audio_path,omitempty"`
	ModelRef       string               `json:"model_ref,omitempty"`
	Voice          string               `json:"voice,omitempty"`
	Language       string               `json:"language,omitempty"`
	OverflowMode   string               `json:"overflow_mode,omitempty"`
	DuckOriginal   *bool                `json:"duck_original,omitempty"`
	OriginalVolume float64              `json:"original_volume,omitempty"`
	OutputDir      string               `json:"output_dir,omitempty"`
}

// TTSDubMuxOutput is returned by tool.tts_dub_mux.
type TTSDubMuxOutput struct {
	Video         engine.MediaRef `json:"video"`
	Path          string          `json:"path"`
	AudioPath     string          `json:"audio_path"`
	AssetID       string          `json:"asset_id,omitempty"`
	DurationSec   float64         `json:"duration_sec"`
	AdjustedRatio float64         `json:"adjusted_ratio,omitempty"`
}

// LipSyncGenerateInput is the input+params contract for tool.lipsync_generate.
type LipSyncGenerateInput struct {
	VideoPath engine.ImageInputRef `json:"video_path"`
	AudioPath engine.ImageInputRef `json:"audio_path"`
	ModelRef  string               `json:"model_ref,omitempty"`
	FaceIndex int                  `json:"face_index,omitempty"`
	Prompt    string               `json:"prompt,omitempty"`
	OutputDir string               `json:"output_dir,omitempty"`
}

// LipSyncGenerateOutput is returned by tool.lipsync_generate.
type LipSyncGenerateOutput struct {
	Video    engine.MediaRef `json:"video"`
	Path     string          `json:"path"`
	AssetID  string          `json:"asset_id,omitempty"`
	MimeType string          `json:"mime_type,omitempty"`
	Provider string          `json:"provider,omitempty"`
	Model    string          `json:"model,omitempty"`
}

// QCReviewInput is the input+params contract for tool.qc_review.
type QCReviewInput struct {
	MediaPath      engine.ImageInputRef  `json:"media_path"`
	TargetKind     string                `json:"target_kind,omitempty"`
	TargetID       string                `json:"target_id,omitempty"`
	ReferencePaths engine.ImageInputRefs `json:"reference_paths,omitempty"`
	PromptExpected string                `json:"prompt_expected,omitempty"`
	VisionModelRef string                `json:"vision_model_ref,omitempty"`
	SampleCount    int                   `json:"sample_count,omitempty"`
	SkipVision     bool                  `json:"skip_vision,omitempty"`
}

// QCReviewIssue describes one issue found during automated QC inspection.
type QCReviewIssue struct {
	Severity  string            `json:"severity"`
	Category  string            `json:"category"`
	Message   string            `json:"message"`
	MsgKey    string            `json:"msg_key,omitempty"`
	MsgParams map[string]string `json:"msg_params,omitempty"`
	FramePath string            `json:"frame_path,omitempty"`
}

// QCReviewOutput is returned by tool.qc_review.
type QCReviewOutput struct {
	Report        string          `json:"report"`
	Verdict       string          `json:"verdict"`
	OverallScore  float64         `json:"overall_score"`
	FFprobeJSON   string          `json:"ffprobe_json,omitempty"`
	Issues        []QCReviewIssue `json:"issues"`
	VisionSummary string          `json:"vision_summary,omitempty"`
	SampleFrames  []string        `json:"sample_frames"`
}

// VideoWatermarkRemoveInput is the input+params contract for tool.video_watermark_remove.
type VideoWatermarkRemoveInput struct {
	VideoPath engine.ImageInputRef `json:"video_path"`
	Mode      string               `json:"mode,omitempty"`
	X         int                  `json:"x,omitempty"`
	Y         int                  `json:"y,omitempty"`
	Width     int                  `json:"width,omitempty"`
	Height    int                  `json:"height,omitempty"`
	CropEdge  string               `json:"crop_edge,omitempty"`
	CropPx    int                  `json:"crop_px,omitempty"`
	OutputDir string               `json:"output_dir,omitempty"`
}

// VideoWatermarkRemoveOutput is returned by tool.video_watermark_remove.
type VideoWatermarkRemoveOutput struct {
	Video       engine.MediaRef `json:"video"`
	Path        string          `json:"path"`
	AssetID     string          `json:"asset_id,omitempty"`
	Width       int             `json:"width,omitempty"`
	Height      int             `json:"height,omitempty"`
	DurationSec float64         `json:"duration_sec,omitempty"`
}

// VideoContactSheetInput is the input+params contract for tool.video_contact_sheet.
type VideoContactSheetInput struct {
	VideoPath      engine.ImageInputRef `json:"video_path"`
	ShotID         string               `json:"shot_id,omitempty"`
	SourceInMs     int64                `json:"source_in_ms,omitempty"`
	SourceOutMs    int64                `json:"source_out_ms,omitempty"`
	MaxFrames      int                  `json:"max_frames,omitempty"`
	FramesPerSheet int                  `json:"frames_per_sheet,omitempty"`
	MaxEdgePx      int                  `json:"max_edge_px,omitempty"`
	JPEGQuality    int                  `json:"jpeg_quality,omitempty"`
	IncludeSignals *bool                `json:"include_signals,omitempty"`
	OutputDir      string               `json:"output_dir,omitempty"`
}

// VideoSignalBlack marks a continuous black interval detected by FFmpeg blackdetect.
type VideoSignalBlack struct {
	StartSec    float64 `json:"start_sec"`
	EndSec      float64 `json:"end_sec"`
	DurationSec float64 `json:"duration_sec"`
}

// VideoSignalFreeze marks a continuous frozen-frame interval detected by FFmpeg freezedetect.
type VideoSignalFreeze struct {
	StartSec    float64 `json:"start_sec"`
	EndSec      float64 `json:"end_sec"`
	DurationSec float64 `json:"duration_sec"`
}

// VideoSignalCut marks a detected shot/scene transition timestamp.
type VideoSignalCut struct {
	TimeSec float64 `json:"time_sec"`
	Score   float64 `json:"score,omitempty"`
}

// VideoSignals summarizes FFmpeg black/freeze/cut signal analysis for a video clip.
type VideoSignals struct {
	DurationSec float64             `json:"duration_sec"`
	Width       int                 `json:"width,omitempty"`
	Height      int                 `json:"height,omitempty"`
	FPS         float64             `json:"fps,omitempty"`
	Blacks      []VideoSignalBlack  `json:"blacks"`
	Freezes     []VideoSignalFreeze `json:"freezes"`
	Cuts        []VideoSignalCut    `json:"cuts"`
	Cached      bool                `json:"cached,omitempty"`
}

// ContactSheetFrameMeta describes one sampled tile rendered on a contact sheet.
type ContactSheetFrameMeta struct {
	Index      int      `json:"index"`
	SheetIndex int      `json:"sheet_index"`
	TimeSec    float64  `json:"time_sec"`
	TimelineMs int64    `json:"timeline_ms"`
	Signals    []string `json:"signals,omitempty"`
}

// VideoContactSheetOutput is returned by tool.video_contact_sheet.
type VideoContactSheetOutput struct {
	Sheets     []engine.MediaRef       `json:"sheets"`
	SheetPaths []string                `json:"sheet_paths"`
	Signals    VideoSignals            `json:"signals"`
	Frames     []ContactSheetFrameMeta `json:"frames"`
	Summary    string                  `json:"summary"`
}

// EditorExportInput is the input payload for tool.editor_export.
type EditorExportInput struct {
	ProjectJSON    string   `json:"project_json"`
	OutputDir      string   `json:"output_dir,omitempty"`
	OutputName     string   `json:"output_name,omitempty"`
	Format         string   `json:"format,omitempty"`
	Upscale        string   `json:"upscale,omitempty"`
	Encoder        string   `json:"encoder,omitempty"`
	Quality        string   `json:"quality,omitempty"`
	Resolution     string   `json:"resolution,omitempty"`
	FPS            float64  `json:"fps,omitempty"`
	InPointMs      *int64   `json:"in_point_ms,omitempty"`
	OutPointMs     *int64   `json:"out_point_ms,omitempty"`
	UseInOutRange  *bool    `json:"use_in_out_range,omitempty"`
	Overwrite      bool     `json:"overwrite,omitempty"`
	LoudnessTarget string   `json:"loudness_target,omitempty"`
	AspectRatio    string   `json:"aspect_ratio,omitempty"`
	ReframeX       *float64 `json:"reframe_x,omitempty"` // [-1.0, 1.0], 0 = centered
	ReframeY       *float64 `json:"reframe_y,omitempty"` // [-1.0, 1.0], 0 = centered
}

// EditorExportOutput is returned by tool.editor_export.
type EditorExportOutput struct {
	Video         engine.MediaRef `json:"video"`
	OutputPath    string          `json:"output_path"`
	DurationMs    int64           `json:"duration_ms"`
	DurationSec   float64         `json:"duration_sec"`
	Width         int             `json:"width"`
	Height        int             `json:"height"`
	FPS           float64         `json:"fps"`
	EncoderUsed   string          `json:"encoder_used"`
	FileSizeBytes int64           `json:"file_size_bytes"`
	Summary       string          `json:"summary"`
}

// EditorAnalyzeInput is the input payload for tool.editor_analyze (beats DSP, STT transcript, vision scene tags, ebur128 auto-level).
type EditorAnalyzeInput struct {
	Mode             string `json:"mode"`
	MediaPath        string `json:"media_path"`
	Engine           string `json:"engine,omitempty"`
	Language         string `json:"language,omitempty"`
	ModelRef         string `json:"model_ref,omitempty"`
	SrcStartMs       int64  `json:"src_start_ms,omitempty"`
	DurationMs       int64  `json:"duration_ms,omitempty"`
	WhisperModelPath string `json:"whisper_model_path,omitempty"`
}

// EditorAnalyzeOutput is returned by tool.editor_analyze.
type EditorAnalyzeOutput struct {
	Mode           string                                `json:"mode"`
	Beats          *domaineditor.MediaBeatsAnalysis      `json:"beats,omitempty"`
	Transcript     *domaineditor.MediaTranscriptAnalysis `json:"transcript,omitempty"`
	SceneTags      []string                              `json:"scene_tags,omitempty"`
	Notes          string                                `json:"notes,omitempty"`
	IntegratedLUFS *float64                              `json:"integrated_lufs,omitempty"`
	Summary        string                                `json:"summary"`
}

func decodeTextOrJSON(raw json.RawMessage) string {
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" || trimmed == "null" {
		return ""
	}
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s
	}
	return trimmed
}

// UnmarshalJSON accepts normalized_script_json encoded as either a JSON string or an inline JSON object.
func (in *ExtractAssetsInput) UnmarshalJSON(data []byte) error {
	type raw struct {
		NormalizedScriptJSON json.RawMessage `json:"normalized_script_json"`
		StylePrompt          string          `json:"style_prompt,omitempty"`
		Model                string          `json:"model,omitempty"`
		ProjectDir           string          `json:"project_dir,omitempty"`
	}
	var r raw
	if err := json.Unmarshal(data, &r); err != nil {
		return err
	}
	in.NormalizedScriptJSON = decodeTextOrJSON(r.NormalizedScriptJSON)
	in.StylePrompt = r.StylePrompt
	in.Model = r.Model
	in.ProjectDir = r.ProjectDir
	return nil
}

// UnmarshalJSON accepts normalized_script_json and asset_bible_json as either JSON strings or inline objects.
func (in *AuthorShotPromptsInput) UnmarshalJSON(data []byte) error {
	type raw struct {
		NormalizedScriptJSON json.RawMessage `json:"normalized_script_json"`
		AssetBibleJSON       json.RawMessage `json:"asset_bible_json,omitempty"`
		ProductionMode       string          `json:"production_mode,omitempty"`
		ShotModeDefault      string          `json:"shot_mode_default,omitempty"`
		DefaultDurationSec   int             `json:"default_duration_sec,omitempty"`
		TargetVideoProvider  string          `json:"target_video_provider,omitempty"`
		AllowedDurations     []int           `json:"allowed_durations,omitempty"`
		AudioStrategy        string          `json:"audio_strategy,omitempty"`
		StylePrompt          string          `json:"style_prompt,omitempty"`
		Model                string          `json:"model,omitempty"`
		ProjectDir           string          `json:"project_dir,omitempty"`
	}
	var r raw
	if err := json.Unmarshal(data, &r); err != nil {
		return err
	}
	in.NormalizedScriptJSON = decodeTextOrJSON(r.NormalizedScriptJSON)
	in.AssetBibleJSON = decodeTextOrJSON(r.AssetBibleJSON)
	in.ProductionMode = r.ProductionMode
	in.ShotModeDefault = r.ShotModeDefault
	in.DefaultDurationSec = r.DefaultDurationSec
	in.TargetVideoProvider = r.TargetVideoProvider
	in.AllowedDurations = r.AllowedDurations
	in.AudioStrategy = r.AudioStrategy
	in.StylePrompt = r.StylePrompt
	in.Model = r.Model
	in.ProjectDir = r.ProjectDir
	return nil
}

// UnmarshalJSON accepts clips_manifest_json as either a JSON string or an inline JSON array/object.
func (in *VideoConcatBasicInput) UnmarshalJSON(data []byte) error {
	type raw struct {
		ClipsManifestJSON  json.RawMessage `json:"clips_manifest_json"`
		OutputDir          string          `json:"output_dir,omitempty"`
		NarrationAudioPath string          `json:"narration_audio_path,omitempty"`
		Resolution         string          `json:"resolution,omitempty"`
		FPS                int             `json:"fps,omitempty"`
	}
	var r raw
	if err := json.Unmarshal(data, &r); err != nil {
		return err
	}
	in.ClipsManifestJSON = decodeTextOrJSON(r.ClipsManifestJSON)
	in.OutputDir = r.OutputDir
	in.NarrationAudioPath = r.NarrationAudioPath
	in.Resolution = r.Resolution
	in.FPS = r.FPS
	return nil
}

func parseFlexibleFloat(raw any) (float64, error) {
	switch v := raw.(type) {
	case nil:
		return 0, nil
	case float64:
		if math.IsNaN(v) || math.IsInf(v, 0) {
			return 0, fmt.Errorf("invalid non-finite number")
		}
		return v, nil
	case string:
		trimmed := strings.TrimSpace(v)
		if trimmed == "" {
			return 0, nil
		}
		f, err := strconv.ParseFloat(trimmed, 64)
		if err != nil || math.IsNaN(f) || math.IsInf(f, 0) {
			return 0, fmt.Errorf("invalid number %q", v)
		}
		return f, nil
	default:
		return 0, fmt.Errorf("expected number or numeric string, got %T", raw)
	}
}

func parseOptionalFlexibleFloat(raw any) (*float64, error) {
	switch v := raw.(type) {
	case nil:
		return nil, nil
	case float64:
		if math.IsNaN(v) || math.IsInf(v, 0) {
			return nil, fmt.Errorf("invalid non-finite number")
		}
		out := v
		return &out, nil
	case string:
		trimmed := strings.TrimSpace(v)
		if trimmed == "" {
			return nil, nil
		}
		f, err := strconv.ParseFloat(trimmed, 64)
		if err != nil || math.IsNaN(f) || math.IsInf(f, 0) {
			return nil, fmt.Errorf("invalid number %q", v)
		}
		return &f, nil
	default:
		return nil, fmt.Errorf("expected number or numeric string, got %T", raw)
	}
}

func parseOptionalFlexibleInt64(raw any) (*int64, error) {
	switch v := raw.(type) {
	case nil:
		return nil, nil
	case float64:
		if math.IsNaN(v) || math.IsInf(v, 0) || math.Trunc(v) != v {
			return nil, fmt.Errorf("invalid integer %v", v)
		}
		out := int64(v)
		return &out, nil
	case string:
		trimmed := strings.TrimSpace(v)
		if trimmed == "" {
			return nil, nil
		}
		n, err := strconv.ParseInt(trimmed, 10, 64)
		if err != nil {
			return nil, fmt.Errorf("invalid integer %q", v)
		}
		return &n, nil
	default:
		return nil, fmt.Errorf("expected integer or numeric string, got %T", raw)
	}
}

func parseFlexibleFloatSlice(raw any) ([]float64, error) {
	switch v := raw.(type) {
	case nil:
		return nil, nil
	case []any:
		out := make([]float64, 0, len(v))
		for _, item := range v {
			f, err := parseFlexibleFloat(item)
			if err != nil {
				return nil, err
			}
			out = append(out, f)
		}
		return out, nil
	case string:
		trimmed := strings.TrimSpace(v)
		if trimmed == "" {
			return nil, nil
		}
		if strings.HasPrefix(trimmed, "[") {
			var arr []any
			if err := json.Unmarshal([]byte(trimmed), &arr); err != nil {
				return nil, fmt.Errorf("invalid numeric array %q: %w", v, err)
			}
			return parseFlexibleFloatSlice(arr)
		}
		parts := strings.Split(trimmed, ",")
		out := make([]float64, 0, len(parts))
		for _, part := range parts {
			p := strings.TrimSpace(part)
			if p == "" {
				continue
			}
			f, err := strconv.ParseFloat(p, 64)
			if err != nil || math.IsNaN(f) || math.IsInf(f, 0) {
				return nil, fmt.Errorf("invalid number %q", p)
			}
			out = append(out, f)
		}
		return out, nil
	default:
		return nil, fmt.Errorf("expected number array or CSV string, got %T", raw)
	}
}

// UnmarshalJSON accepts units_per_item encoded as either a JSON number or numeric string.
func (in *BatchPreflightInput) UnmarshalJSON(data []byte) error {
	type raw struct {
		ProjectID    string `json:"project_id,omitempty"`
		EpisodeID    string `json:"episode_id,omitempty"`
		ModelRef     string `json:"model_ref,omitempty"`
		Capability   string `json:"capability"`
		ItemCount    int    `json:"item_count"`
		UnitsPerItem any    `json:"units_per_item,omitempty"`
	}
	var r raw
	if err := json.Unmarshal(data, &r); err != nil {
		return err
	}
	units, err := parseFlexibleFloat(r.UnitsPerItem)
	if err != nil {
		return err
	}
	in.ProjectID = r.ProjectID
	in.EpisodeID = r.EpisodeID
	in.ModelRef = r.ModelRef
	in.Capability = r.Capability
	in.ItemCount = r.ItemCount
	in.UnitsPerItem = units
	return nil
}

// UnmarshalJSON accepts row_weights and col_weights encoded as JSON number arrays or CSV strings.
func (in *GridSplitInput) UnmarshalJSON(data []byte) error {
	type raw struct {
		ImagePath  engine.ImageInputRef `json:"image_path"`
		Rows       int                  `json:"rows,omitempty"`
		Cols       int                  `json:"cols,omitempty"`
		MarginPx   int                  `json:"margin_px,omitempty"`
		GutterPx   int                  `json:"gutter_px,omitempty"`
		RowWeights any                  `json:"row_weights,omitempty"`
		ColWeights any                  `json:"col_weights,omitempty"`
		OutputDir  string               `json:"output_dir,omitempty"`
	}
	var r raw
	if err := json.Unmarshal(data, &r); err != nil {
		return err
	}
	rw, err := parseFlexibleFloatSlice(r.RowWeights)
	if err != nil {
		return err
	}
	cw, err := parseFlexibleFloatSlice(r.ColWeights)
	if err != nil {
		return err
	}
	in.ImagePath = r.ImagePath
	in.Rows = r.Rows
	in.Cols = r.Cols
	in.MarginPx = r.MarginPx
	in.GutterPx = r.GutterPx
	in.RowWeights = rw
	in.ColWeights = cw
	in.OutputDir = r.OutputDir
	return nil
}

// UnmarshalJSON accepts timestamps_sec encoded as either a JSON number array or CSV string.
func (in *ExtractFramesInput) UnmarshalJSON(data []byte) error {
	type raw struct {
		VideoPath     engine.ImageInputRef `json:"video_path"`
		Mode          string               `json:"mode,omitempty"`
		TimestampsSec any                  `json:"timestamps_sec,omitempty"`
		TimestampsCSV string               `json:"timestamps_csv,omitempty"`
		Count         int                  `json:"count,omitempty"`
		OutputDir     string               `json:"output_dir,omitempty"`
	}
	var r raw
	if err := json.Unmarshal(data, &r); err != nil {
		return err
	}
	ts, err := parseFlexibleFloatSlice(r.TimestampsSec)
	if err != nil {
		return err
	}
	in.VideoPath = r.VideoPath
	in.Mode = r.Mode
	in.TimestampsSec = ts
	in.TimestampsCSV = r.TimestampsCSV
	in.Count = r.Count
	in.OutputDir = r.OutputDir
	return nil
}

// UnmarshalJSON accepts original_volume encoded as either a JSON number or numeric string.
func (in *TTSDubMuxInput) UnmarshalJSON(data []byte) error {
	type raw struct {
		VideoPath      engine.ImageInputRef `json:"video_path"`
		Text           string               `json:"text,omitempty"`
		AudioPath      engine.ImageInputRef `json:"audio_path,omitempty"`
		ModelRef       string               `json:"model_ref,omitempty"`
		Voice          string               `json:"voice,omitempty"`
		Language       string               `json:"language,omitempty"`
		OverflowMode   string               `json:"overflow_mode,omitempty"`
		DuckOriginal   *bool                `json:"duck_original,omitempty"`
		OriginalVolume any                  `json:"original_volume,omitempty"`
		OutputDir      string               `json:"output_dir,omitempty"`
	}
	var r raw
	if err := json.Unmarshal(data, &r); err != nil {
		return err
	}
	vol, err := parseFlexibleFloat(r.OriginalVolume)
	if err != nil {
		return err
	}
	in.VideoPath = r.VideoPath
	in.Text = r.Text
	in.AudioPath = r.AudioPath
	in.ModelRef = r.ModelRef
	in.Voice = r.Voice
	in.Language = r.Language
	in.OverflowMode = r.OverflowMode
	in.DuckOriginal = r.DuckOriginal
	in.OriginalVolume = vol
	in.OutputDir = r.OutputDir
	return nil
}

// UnmarshalJSON accepts project_json as JSON string or inline JSON object, and fps as number or string.
func (in *EditorExportInput) UnmarshalJSON(data []byte) error {
	type raw struct {
		ProjectJSON    json.RawMessage `json:"project_json"`
		OutputDir      string          `json:"output_dir,omitempty"`
		OutputName     string          `json:"output_name,omitempty"`
		Format         string          `json:"format,omitempty"`
		Upscale        string          `json:"upscale,omitempty"`
		Encoder        string          `json:"encoder,omitempty"`
		Quality        string          `json:"quality,omitempty"`
		Resolution     string          `json:"resolution,omitempty"`
		FPS            any             `json:"fps,omitempty"`
		InPointMs      any             `json:"in_point_ms,omitempty"`
		OutPointMs     any             `json:"out_point_ms,omitempty"`
		UseInOutRange  *bool           `json:"use_in_out_range,omitempty"`
		Overwrite      bool            `json:"overwrite,omitempty"`
		LoudnessTarget string          `json:"loudness_target,omitempty"`
		AspectRatio    string          `json:"aspect_ratio,omitempty"`
		ReframeX       *float64        `json:"reframe_x,omitempty"`
		ReframeY       *float64        `json:"reframe_y,omitempty"`
	}
	var r raw
	if err := json.Unmarshal(data, &r); err != nil {
		return err
	}
	fps, err := parseFlexibleFloat(r.FPS)
	if err != nil {
		return err
	}
	inPt, err := parseOptionalFlexibleInt64(r.InPointMs)
	if err != nil {
		return err
	}
	outPt, err := parseOptionalFlexibleInt64(r.OutPointMs)
	if err != nil {
		return err
	}
	in.ProjectJSON = decodeTextOrJSON(r.ProjectJSON)
	in.OutputDir = r.OutputDir
	in.OutputName = r.OutputName
	in.Format = r.Format
	in.Upscale = r.Upscale
	in.Encoder = r.Encoder
	in.Quality = r.Quality
	in.Resolution = r.Resolution
	in.FPS = fps
	in.InPointMs = inPt
	in.OutPointMs = outPt
	in.LoudnessTarget = r.LoudnessTarget
	in.UseInOutRange = r.UseInOutRange
	in.Overwrite = r.Overwrite
	in.AspectRatio = r.AspectRatio
	in.ReframeX = r.ReframeX
	in.ReframeY = r.ReframeY
	return nil
}

// UnmarshalJSON accepts src_start_ms and duration_ms encoded as integers or numeric strings.
func (in *EditorAnalyzeInput) UnmarshalJSON(data []byte) error {
	type raw struct {
		Mode             string `json:"mode"`
		MediaPath        string `json:"media_path"`
		Engine           string `json:"engine,omitempty"`
		Language         string `json:"language,omitempty"`
		ModelRef         string `json:"model_ref,omitempty"`
		SrcStartMs       any    `json:"src_start_ms,omitempty"`
		DurationMs       any    `json:"duration_ms,omitempty"`
		WhisperModelPath string `json:"whisper_model_path,omitempty"`
	}
	var r raw
	if err := json.Unmarshal(data, &r); err != nil {
		return err
	}
	sMs, err := parseOptionalFlexibleInt64(r.SrcStartMs)
	if err != nil {
		return err
	}
	dMs, err := parseOptionalFlexibleInt64(r.DurationMs)
	if err != nil {
		return err
	}
	in.Mode = r.Mode
	in.MediaPath = r.MediaPath
	in.Engine = r.Engine
	in.Language = r.Language
	in.ModelRef = r.ModelRef
	if sMs != nil {
		in.SrcStartMs = *sMs
	}
	if dMs != nil {
		in.DurationMs = *dMs
	}
	in.WhisperModelPath = r.WhisperModelPath
	return nil
}
