package mediagen

// STTWord carries word-level timing returned by speech-to-text providers.
type STTWord struct {
	Word     string  `json:"word"`
	StartSec float64 `json:"start_sec"`
	EndSec   float64 `json:"end_sec"`
}

// STTSegment represents one timed sentence/phrase returned by speech-to-text providers.
type STTSegment struct {
	StartSec float64   `json:"start_sec"`
	EndSec   float64   `json:"end_sec"`
	Text     string    `json:"text"`
	Words    []STTWord `json:"words,omitempty"`
}

// STTRequest requests speech-to-text transcription of an audio/video file.
type STTRequest struct {
	AudioPath string `json:"audio_path"`
	ModelRef  string `json:"model_ref,omitempty"`
	Language  string `json:"language,omitempty"`
	Prompt    string `json:"prompt,omitempty"`
}

// STTResult returns normalized phrase and word-level timing from an STT provider.
type STTResult struct {
	Language string       `json:"language,omitempty"`
	Text     string       `json:"text"`
	Segments []STTSegment `json:"segments"`
	Provider string       `json:"provider"`
	Model    string       `json:"model"`
}
