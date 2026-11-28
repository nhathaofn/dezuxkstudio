// Package editor defines pure domain models, validation invariants, atomic operations,
// and repository contracts for DezuxkStudio's standalone NLE Video Editor (/editor).
package editor

import (
	"context"
	"fmt"

	"app/internal/apperr"
)

const (
	// SchemaVersion is the persisted JSON schema version for <WorkspaceDir>/editor/<slug>/project.json.
	SchemaVersion = 2

	// MinDim and DefaultMaxDim bound sequence canvas pixel dimensions.
	MinDim        = 64
	DefaultMaxDim = 16384

	// MinFPS and MaxFPS bound sequence frame rates.
	MinFPS = 1.0
	MaxFPS = 120.0

	// MinGainDB, MaxGainDB, and DefaultDuckDB bound decibel gain sliders across tracks and clips.
	MinGainDB     = -60.0
	MaxGainDB     = 12.0
	DefaultDuckDB = -12.0

	// DefaultWidth, DefaultHeight, DefaultFPS, and DefaultShotDurationMs are standard project defaults.
	DefaultWidth          = 1920
	DefaultHeight         = 1080
	DefaultFPS            = 30.0
	DefaultShotDurationMs = int64(5000)

	// MaxUndoHistory caps server-side bounded Undo/Redo stack depth per project.
	MaxUndoHistory = 100

	// MaxSlugLength bounds filesystem-safe editor project directory slugs.
	MaxSlugLength = 64
)

// TrackKind identifies whether a timeline track carries visual layers or audio waveforms.
type TrackKind string

const (
	TrackVideo TrackKind = "video"
	TrackAudio TrackKind = "audio"
)

// TrackKinds returns all supported track kinds in canonical order.
func TrackKinds() []TrackKind {
	return []TrackKind{TrackVideo, TrackAudio}
}

// Valid reports whether k is a supported track kind.
func (k TrackKind) Valid() bool {
	return k == TrackVideo || k == TrackAudio
}

// ClipKind identifies the media or generator type of a timeline clip.
type ClipKind string

const (
	ClipVideo ClipKind = "video"
	ClipAudio ClipKind = "audio"
	ClipImage ClipKind = "image"
	ClipSolid ClipKind = "solid"
	ClipText  ClipKind = "text"
)

// ClipKinds returns all supported clip kinds in canonical order.
func ClipKinds() []ClipKind {
	return []ClipKind{ClipVideo, ClipAudio, ClipImage, ClipSolid, ClipText}
}

// Valid reports whether k is a supported clip kind.
func (k ClipKind) Valid() bool {
	switch k {
	case ClipVideo, ClipAudio, ClipImage, ClipSolid, ClipText:
		return true
	default:
		return false
	}
}

// EditOrigin identifies who initiated a project mutation.
type EditOrigin string

const (
	OriginUser  EditOrigin = "user"
	OriginAgent EditOrigin = "agent"
)

// EditOrigins returns all valid edit origins.
func EditOrigins() []EditOrigin {
	return []EditOrigin{OriginUser, OriginAgent}
}

// Valid reports whether o is a supported edit origin.
func (o EditOrigin) Valid() bool {
	return o == OriginUser || o == OriginAgent
}

// FadeCurve selects the interpolation curve for clip fade-in/fade-out envelopes (Phase 2).
type FadeCurve string

const (
	FadeLinear      FadeCurve = "linear"
	FadeEaseIn      FadeCurve = "ease_in"
	FadeEaseOut     FadeCurve = "ease_out"
	FadeSmooth      FadeCurve = "smooth"
	FadeExponential FadeCurve = "exponential"
	FadeLogarithmic FadeCurve = "logarithmic"
	FadeSCurve      FadeCurve = "s_curve"
)

// FadeCurves returns all supported fade curve names.
func FadeCurves() []FadeCurve {
	return []FadeCurve{
		FadeLinear,
		FadeEaseIn,
		FadeEaseOut,
		FadeSmooth,
		FadeExponential,
		FadeLogarithmic,
		FadeSCurve,
	}
}

// Valid reports whether c is a supported fade curve.
func (c FadeCurve) Valid() bool {
	switch c {
	case FadeLinear, FadeEaseIn, FadeEaseOut, FadeSmooth, FadeExponential, FadeLogarithmic, FadeSCurve:
		return true
	default:
		return false
	}
}

// TransitionKind selects the incoming clip transition effect (Phase 2).
type TransitionKind string

const (
	TransitionDissolve  TransitionKind = "dissolve"
	TransitionDipBlack  TransitionKind = "dip_black"
	TransitionDipWhite  TransitionKind = "dip_white"
	TransitionWipeLeft  TransitionKind = "wipe_left"
	TransitionWipeRight TransitionKind = "wipe_right"
)

// TransitionKinds returns all supported clip transition kinds.
func TransitionKinds() []TransitionKind {
	return []TransitionKind{
		TransitionDissolve,
		TransitionDipBlack,
		TransitionDipWhite,
		TransitionWipeLeft,
		TransitionWipeRight,
	}
}

// Valid reports whether k is a supported transition kind.
func (k TransitionKind) Valid() bool {
	switch k {
	case TransitionDissolve, TransitionDipBlack, TransitionDipWhite, TransitionWipeLeft, TransitionWipeRight:
		return true
	default:
		return false
	}
}

// OpKind identifies an atomic NLE operation executed through ApplyOperations.
type OpKind string

const (
	OpAddClip            OpKind = "add_clip"
	OpMoveClip           OpKind = "move_clip"
	OpTrimClip           OpKind = "trim_clip"
	OpSplitClip          OpKind = "split_clip"
	OpDeleteClips        OpKind = "delete_clips"
	OpDuplicateClip      OpKind = "duplicate_clip"
	OpUpdateClip         OpKind = "update_clip"
	OpDetachAudio        OpKind = "detach_audio"
	OpCloseGaps          OpKind = "close_gaps"
	OpAddTrack           OpKind = "add_track"
	OpUpdateTrack        OpKind = "update_track"
	OpDeleteTrack        OpKind = "delete_track"
	OpReorderTracks      OpKind = "reorder_tracks"
	OpAddMarker          OpKind = "add_marker"
	OpDeleteMarker       OpKind = "delete_marker"
	OpSetInOut           OpKind = "set_in_out"
	OpUpdateSequence     OpKind = "update_sequence"
	OpUpdateCaptions     OpKind = "update_captions"
	OpRemoveMedia        OpKind = "remove_media"
	OpUpdateMediaMeta    OpKind = "update_media_meta"
	OpManageMediaFolders OpKind = "manage_media_folders"
	OpRollEdit           OpKind = "roll_edit"
)

// OpKinds returns all supported atomic edit operation kinds.
func OpKinds() []OpKind {
	return []OpKind{
		OpAddClip, OpMoveClip, OpTrimClip, OpSplitClip, OpDeleteClips,
		OpDuplicateClip, OpUpdateClip, OpDetachAudio, OpCloseGaps,
		OpAddTrack, OpUpdateTrack, OpDeleteTrack, OpReorderTracks,
		OpAddMarker, OpDeleteMarker, OpSetInOut, OpUpdateSequence,
		OpUpdateCaptions, OpRemoveMedia, OpUpdateMediaMeta,
		OpManageMediaFolders, OpRollEdit,
	}
}

// Valid reports whether k is a supported atomic edit operation kind.
func (k OpKind) Valid() bool {
	switch k {
	case OpAddClip, OpMoveClip, OpTrimClip, OpSplitClip, OpDeleteClips,
		OpDuplicateClip, OpUpdateClip, OpDetachAudio, OpCloseGaps,
		OpAddTrack, OpUpdateTrack, OpDeleteTrack, OpReorderTracks,
		OpAddMarker, OpDeleteMarker, OpSetInOut, OpUpdateSequence,
		OpUpdateCaptions, OpRemoveMedia, OpUpdateMediaMeta,
		OpManageMediaFolders, OpRollEdit:
		return true
	default:
		return false
	}
}

// ProjectRecord is the SQLite index record for a standalone Video Editor project.
type ProjectRecord struct {
	ID                string  `json:"id"`
	Slug              string  `json:"slug"`
	Title             string  `json:"title"`
	RootDir           string  `json:"root_dir"`
	StudioProjectID   string  `json:"studio_project_id,omitempty"`
	StudioEpisodeID   string  `json:"studio_episode_id,omitempty"`
	Width             int     `json:"width"`
	Height            int     `json:"height"`
	FPS               float64 `json:"fps"`
	DurationMs        int64   `json:"duration_ms"`
	ThumbnailAssetID  string  `json:"thumbnail_asset_id,omitempty"`
	LastExportPath    string  `json:"last_export_path,omitempty"`
	LastExportAssetID string  `json:"last_export_asset_id,omitempty"`
	CreatedAt         int64   `json:"created_at"`
	UpdatedAt         int64   `json:"updated_at"`
}

// ProjectDocument is the authoritative project.json document for /editor (schema v2).
type ProjectDocument struct {
	SchemaVersion int           `json:"schema_version"`
	Revision      int           `json:"revision"`
	Width         int           `json:"width"`
	Height        int           `json:"height"`
	FPS           float64       `json:"fps"`
	InPointMs     *int64        `json:"in_point_ms,omitempty"`
	OutPointMs    *int64        `json:"out_point_ms,omitempty"`
	MediaFolders  []string      `json:"media_folders,omitempty"`
	MediaBin      []MediaItem   `json:"media_bin"`
	Tracks        []Track       `json:"tracks"`
	Markers       []Marker      `json:"markers"`
	Captions      *CaptionTrack `json:"captions,omitempty"`
	UpdatedAt     int64         `json:"updated_at"`
}

// MediaItem represents an imported or linked media asset in the project's Media Bin.
type MediaItem struct {
	ID              string   `json:"id"`
	AssetID         string   `json:"asset_id,omitempty"`
	MediaPath       string   `json:"media_path"`
	Name            string   `json:"name"`
	Folder          string   `json:"folder,omitempty"`
	Kind            ClipKind `json:"kind"`
	DurationMs      int64    `json:"duration_ms,omitempty"`
	Width           int      `json:"width,omitempty"`
	Height          int      `json:"height,omitempty"`
	FPS             float64  `json:"fps,omitempty"`
	HasAudio        bool     `json:"has_audio,omitempty"`
	VideoCodec      string   `json:"video_codec,omitempty"`
	AudioCodec      string   `json:"audio_codec,omitempty"`
	ProxyPath       string   `json:"proxy_path,omitempty"`
	WaveformPath    string   `json:"waveform_path,omitempty"`
	FilmstripPath   string   `json:"filmstrip_path,omitempty"`
	FilmstripCols   int      `json:"filmstrip_cols,omitempty"`
	FilmstripRows   int      `json:"filmstrip_rows,omitempty"`
	FilmstripFrameW int      `json:"filmstrip_frame_w,omitempty"`
	FilmstripFrameH int      `json:"filmstrip_frame_h,omitempty"`
	Notes           string   `json:"notes,omitempty"`
	SceneTags       []string `json:"scene_tags,omitempty"`
	BeatsReady      bool     `json:"beats_ready,omitempty"`
	TranscriptReady bool     `json:"transcript_ready,omitempty"`
	BeatsPath       string   `json:"beats_path,omitempty"`
	TranscriptPath  string   `json:"transcript_path,omitempty"`
	BPM             float64  `json:"bpm,omitempty"`
	BeatCount       int      `json:"beat_count,omitempty"`
}

// Track groups ordered, non-overlapping Clips of compatible kinds.
type Track struct {
	ID               string    `json:"id"`
	Kind             TrackKind `json:"kind"`
	Name             string    `json:"name"`
	Hidden           bool      `json:"hidden,omitempty"`
	Muted            bool      `json:"muted,omitempty"`
	Solo             bool      `json:"solo,omitempty"`
	Locked           bool      `json:"locked,omitempty"`
	GainDB           float64   `json:"gain_db,omitempty"`
	DuckUnderTrackID string    `json:"duck_under_track_id,omitempty"`
	DuckDB           float64   `json:"duck_db,omitempty"`
	Clips            []Clip    `json:"clips"`
}

// TextStyle holds typography and placement metadata for text overlay clips.
type TextStyle struct {
	Text       string   `json:"text"`
	Speaker    string   `json:"speaker,omitempty"`
	FontFamily string   `json:"font_family,omitempty"`
	Bold       bool     `json:"bold,omitempty"`
	FontSize   int      `json:"font_size,omitempty"`
	Color      string   `json:"color,omitempty"`
	BgColor    string   `json:"bg_color,omitempty"`
	PosX       *float64 `json:"pos_x,omitempty"`
	PosY       *float64 `json:"pos_y,omitempty"`
}

// SpeedRampPoint defines a normalized timeline time and playback speed multiplier (Phase 2).
type SpeedRampPoint struct {
	TimeRatio float64 `json:"time_ratio"`
	Speed     float64 `json:"speed"`
}

// SpeedRamp describes variable speed keyframes across a clip (Phase 2).
type SpeedRamp struct {
	Ease   string           `json:"ease,omitempty"`
	Points []SpeedRampPoint `json:"points"`
}

// ColorGrade holds non-destructive color adjustments and optional 3D LUT reference (Phase 2).
type ColorGrade struct {
	LookID       string   `json:"look_id,omitempty"`
	LUTPath      string   `json:"lut_path,omitempty"`
	LUTIntensity *float64 `json:"lut_intensity,omitempty"`
	Exposure     float64  `json:"exposure,omitempty"`
	Contrast     float64  `json:"contrast,omitempty"`
	Temperature  float64  `json:"temperature,omitempty"`
	Tint         float64  `json:"tint,omitempty"`
	Saturation   float64  `json:"saturation,omitempty"`
	Highlights   float64  `json:"highlights,omitempty"`
	Shadows      float64  `json:"shadows,omitempty"`
}

// ZoomMove defines smooth animated pan/zoom endpoints across a clip (Phase 2).
type ZoomMove struct {
	Enabled    bool    `json:"enabled,omitempty"`
	StartScale float64 `json:"start_scale,omitempty"`
	EndScale   float64 `json:"end_scale,omitempty"`
	StartX     float64 `json:"start_x,omitempty"`
	StartY     float64 `json:"start_y,omitempty"`
	EndX       float64 `json:"end_x,omitempty"`
	EndY       float64 `json:"end_y,omitempty"`
}

// ClipTransform holds spatial geometry, crop, and animated zoom-move settings (Phase 2).
type ClipTransform struct {
	Scale      float64   `json:"scale,omitempty"`
	PosX       float64   `json:"pos_x,omitempty"`
	PosY       float64   `json:"pos_y,omitempty"`
	Rotation   float64   `json:"rotation,omitempty"`
	CropTop    float64   `json:"crop_top,omitempty"`
	CropBottom float64   `json:"crop_bottom,omitempty"`
	CropLeft   float64   `json:"crop_left,omitempty"`
	CropRight  float64   `json:"crop_right,omitempty"`
	ZoomMove   *ZoomMove `json:"zoom_move,omitempty"`
}

// ClipTransition configures an incoming transition at the start of a clip (Phase 2).
type ClipTransition struct {
	Kind       TransitionKind `json:"kind"`
	DurationMs int64          `json:"duration_ms"`
}

// Clip represents a single video, audio, image, solid color, or text item on a Track.
type Clip struct {
	ID            string     `json:"id"`
	TrackID       string     `json:"track_id"`
	Kind          ClipKind   `json:"kind"`
	MediaID       string     `json:"media_id,omitempty"`
	AssetID       string     `json:"asset_id,omitempty"`
	MediaPath     string     `json:"media_path,omitempty"`
	PosterAssetID string     `json:"poster_asset_id,omitempty"`
	ShotID        string     `json:"shot_id,omitempty"`
	Name          string     `json:"name"`
	StartMs       int64      `json:"start_ms"`
	DurationMs    int64      `json:"duration_ms"`
	SourceStartMs int64      `json:"source_start_ms,omitempty"`
	SourceDurMs   int64      `json:"source_dur_ms,omitempty"`
	LinkID        string     `json:"link_id,omitempty"`
	GainDB        float64    `json:"gain_db,omitempty"`
	Muted         bool       `json:"muted,omitempty"`
	Opacity       *float64   `json:"opacity,omitempty"`
	Freeze        bool       `json:"freeze,omitempty"`
	Reversed      bool       `json:"reversed,omitempty"`
	SolidColor    string     `json:"solid_color,omitempty"`
	TextStyle     *TextStyle `json:"text_style,omitempty"`

	// Phase 2 forward-compatible visual/audio mastering fields.
	Speed        *float64        `json:"speed,omitempty"`
	SpeedRamp    *SpeedRamp      `json:"speed_ramp,omitempty"`
	FadeInMs     int64           `json:"fade_in_ms,omitempty"`
	FadeOutMs    int64           `json:"fade_out_ms,omitempty"`
	FadeInCurve  FadeCurve       `json:"fade_in_curve,omitempty"`
	FadeOutCurve FadeCurve       `json:"fade_out_curve,omitempty"`
	Grade        *ColorGrade     `json:"grade,omitempty"`
	Transform    *ClipTransform  `json:"transform,omitempty"`
	TransitionIn *ClipTransition `json:"transition_in,omitempty"`
	Keyframes    []KeyframeTrack `json:"keyframes,omitempty"`

	// Phase 3 smart analysis flag.
	Captioned bool `json:"captioned,omitempty"`
}

// Marker annotates a timeline position with a label and color.
type Marker struct {
	ID     string `json:"id"`
	TimeMs int64  `json:"time_ms"`
	Name   string `json:"name"`
	Color  string `json:"color,omitempty"`
}

// CaptionWord represents word-level timing inside a caption block (Phase 3).
type CaptionWord struct {
	Text    string `json:"text"`
	StartMs int64  `json:"start_ms"`
	EndMs   int64  `json:"end_ms"`
}

// CaptionBlock holds a timed subtitle phrase generated from transcript analysis (Phase 3).
type CaptionBlock struct {
	ID      string        `json:"id"`
	ClipID  string        `json:"clip_id,omitempty"`
	StartMs int64         `json:"start_ms"`
	EndMs   int64         `json:"end_ms"`
	Text    string        `json:"text"`
	Words   []CaptionWord `json:"words,omitempty"`
}

// CaptionStyle configures global appearance for auto-generated captions (Phase 3).
type CaptionStyle struct {
	FontFamily     string  `json:"font_family,omitempty"`
	FontSize       int     `json:"font_size,omitempty"`
	Color          string  `json:"color,omitempty"`
	HighlightColor string  `json:"highlight_color,omitempty"`
	BgColor        string  `json:"bg_color,omitempty"`
	PosY           float64 `json:"pos_y,omitempty"`
}

// CaptionTrack stores word-by-word auto captions attached to a project (Phase 3).
type CaptionTrack struct {
	Enabled bool           `json:"enabled"`
	Style   CaptionStyle   `json:"style,omitempty"`
	Blocks  []CaptionBlock `json:"blocks,omitempty"`
}

// EditOp describes one atomic, undoable mutation on a ProjectDocument.
type EditOp struct {
	Op OpKind `json:"op"`

	// Track targeting and updates.
	TrackID          string    `json:"track_id,omitempty"`
	TargetTrackID    string    `json:"target_track_id,omitempty"`
	TrackKind        TrackKind `json:"track_kind,omitempty"`
	TrackName        *string   `json:"track_name,omitempty"`
	TrackHidden      *bool     `json:"track_hidden,omitempty"`
	TrackMuted       *bool     `json:"track_muted,omitempty"`
	TrackSolo        *bool     `json:"track_solo,omitempty"`
	TrackLocked      *bool     `json:"track_locked,omitempty"`
	TrackGainDB      *float64  `json:"track_gain_db,omitempty"`
	DuckUnderTrackID *string   `json:"duck_under_track_id,omitempty"`
	DuckDB           *float64  `json:"duck_db,omitempty"`
	TrackOrder       []string  `json:"track_order,omitempty"`

	// Clip targeting and edits.
	ClipID        string   `json:"clip_id,omitempty"`
	ClipIDs       []string `json:"clip_ids,omitempty"`
	Clip          *Clip    `json:"clip,omitempty"`
	Clips         []Clip   `json:"clips,omitempty"`
	StartMs       *int64   `json:"start_ms,omitempty"`
	DurationMs    *int64   `json:"duration_ms,omitempty"`
	SourceStartMs *int64   `json:"source_start_ms,omitempty"`
	SplitTimeMs   *int64   `json:"split_time_ms,omitempty"`
	DeltaMs       int64    `json:"delta_ms,omitempty"`
	Ripple        bool     `json:"ripple,omitempty"`
	KeepLinked    *bool    `json:"keep_linked,omitempty"`
	Unlink        bool     `json:"unlink,omitempty"`
	LinkedAudio   bool     `json:"linked_audio,omitempty"`

	// Clip attribute patches.
	Name       *string    `json:"name,omitempty"`
	GainDB     *float64   `json:"gain_db,omitempty"`
	Muted      *bool      `json:"muted,omitempty"`
	Opacity    *float64   `json:"opacity,omitempty"`
	Freeze     *bool      `json:"freeze,omitempty"`
	Reversed   *bool      `json:"reversed,omitempty"`
	SolidColor *string    `json:"solid_color,omitempty"`
	TextStyle  *TextStyle `json:"text_style,omitempty"`

	// Phase 2 clip patches (color grade, transform, speed, fades, transitions).
	Speed             *float64        `json:"speed,omitempty"`
	SpeedRamp         *SpeedRamp      `json:"speed_ramp,omitempty"`
	ClearSpeedRamp    bool            `json:"clear_speed_ramp,omitempty"`
	FadeInMs          *int64          `json:"fade_in_ms,omitempty"`
	FadeOutMs         *int64          `json:"fade_out_ms,omitempty"`
	FadeInCurve       *FadeCurve      `json:"fade_in_curve,omitempty"`
	FadeOutCurve      *FadeCurve      `json:"fade_out_curve,omitempty"`
	Grade             *ColorGrade     `json:"grade,omitempty"`
	ClearGrade        bool            `json:"clear_grade,omitempty"`
	Transform         *ClipTransform  `json:"transform,omitempty"`
	ClearTransform    bool            `json:"clear_transform,omitempty"`
	TransitionIn      *ClipTransition `json:"transition_in,omitempty"`
	ClearTransitionIn bool            `json:"clear_transition_in,omitempty"`
	Keyframes         []KeyframeTrack `json:"keyframes,omitempty"`
	ClearKeyframes    bool            `json:"clear_keyframes,omitempty"`
	Captioned         *bool           `json:"captioned,omitempty"`

	// Marker, In/Out, Sequence, Captions, Media Bin, and Roll Edit operations.
	Marker          *Marker        `json:"marker,omitempty"`
	MarkerID        string         `json:"marker_id,omitempty"`
	InPointMs       *int64         `json:"in_point_ms,omitempty"`
	OutPointMs      *int64         `json:"out_point_ms,omitempty"`
	ClearInOut      bool           `json:"clear_in_out,omitempty"`
	Width           *int           `json:"width,omitempty"`
	Height          *int           `json:"height,omitempty"`
	FPS             *float64       `json:"fps,omitempty"`
	Captions        *CaptionTrack  `json:"captions,omitempty"`
	CaptionsEnabled *bool          `json:"captions_enabled,omitempty"`
	CaptionStyle    *CaptionStyle  `json:"caption_style,omitempty"`
	CaptionBlocks   []CaptionBlock `json:"caption_blocks,omitempty"`
	MediaID         string         `json:"media_id,omitempty"`
	Folder          *string        `json:"folder,omitempty"`
	FolderAction    string         `json:"folder_action,omitempty"`
	FolderName      string         `json:"folder_name,omitempty"`
	NewFolderName   string         `json:"new_folder_name,omitempty"`
	LeftClipID      string         `json:"left_clip_id,omitempty"`
	RightClipID     string         `json:"right_clip_id,omitempty"`
	Notes           *string        `json:"notes,omitempty"`
	SceneTags       []string       `json:"scene_tags,omitempty"`
	BeatsReady      *bool          `json:"beats_ready,omitempty"`
	TranscriptReady *bool          `json:"transcript_ready,omitempty"`
	BeatsPath       *string        `json:"beats_path,omitempty"`
	TranscriptPath  *string        `json:"transcript_path,omitempty"`
	BPM             *float64       `json:"bpm,omitempty"`
	BeatCount       *int           `json:"beat_count,omitempty"`
}

// Repository defines SQLite index persistence for standalone Video Editor projects.
type Repository interface {
	ListProjects(ctx context.Context) ([]ProjectRecord, error)
	GetProject(ctx context.Context, idOrSlug string) (ProjectRecord, error)
	GetProjectBySlug(ctx context.Context, slug string) (ProjectRecord, error)
	GetProjectByStudioEpisode(ctx context.Context, episodeID string) (ProjectRecord, bool, error)
	UpsertProject(ctx context.Context, rec ProjectRecord) (ProjectRecord, error)
	DeleteProject(ctx context.Context, id string) error
}

// ErrProjectNotFound constructs a typed not-found error for an editor project.
func ErrProjectNotFound(idOrSlug string) error {
	return apperr.NotFound(fmt.Sprintf("editor project %q not found", idOrSlug)).
		WithMsg("errors.editor.project_not_found", map[string]any{"id": idOrSlug})
}

// NewEmptyDocument returns a valid initial v2 ProjectDocument with default V1 and A1 tracks.
func NewEmptyDocument(width, height int, fps float64) ProjectDocument {
	if width < MinDim {
		width = DefaultWidth
	}
	if height < MinDim {
		height = DefaultHeight
	}
	width -= width % 2
	height -= height % 2
	if fps < MinFPS || fps > MaxFPS {
		fps = DefaultFPS
	}
	return ProjectDocument{
		SchemaVersion: SchemaVersion,
		Revision:      1,
		Width:         width,
		Height:        height,
		FPS:           fps,
		MediaBin:      []MediaItem{},
		Tracks: []Track{
			{ID: "v1", Kind: TrackVideo, Name: "Video 1", Clips: []Clip{}},
			{ID: "a1", Kind: TrackAudio, Name: "Audio 1", Clips: []Clip{}},
		},
		Markers: []Marker{},
	}
}
