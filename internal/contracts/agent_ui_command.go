package contracts

import (
	"strings"

	"app/internal/apperr"
)

// Supported AgentUICommandEvent.Action values.
const (
	UICommandNavigate    = "navigate"
	UICommandSetFields   = "set_fields"
	UICommandTriggerRun  = "trigger_run"
	UICommandStudioFocus = "studio_focus"
	UICommandEditorFocus = "editor_focus"
)

// AgentUIStudioFocus specifies the /studio view state the agent wants the user to see.
type AgentUIStudioFocus struct {
	ProjectID   string   `json:"project_id,omitempty"`
	EpisodeID   string   `json:"episode_id,omitempty"`
	Stage       string   `json:"stage,omitempty"`       // script|assets|storyboard|video|export|settings
	TargetKind  string   `json:"target_kind,omitempty"` // asset|shot
	TargetID    string   `json:"target_id,omitempty"`
	TargetIDs   []string `json:"target_ids,omitempty"`
	Drawer      string   `json:"drawer,omitempty"` // queue|versions|none
	ForceReload bool     `json:"force_reload,omitempty"`
}

// AgentUIEditorFocus specifies the /editor view state the agent wants the user to see.
type AgentUIEditorFocus struct {
	ProjectID     string   `json:"project_id,omitempty"`
	EpisodeID     string   `json:"episode_id,omitempty"`
	SelectClipIDs []string `json:"select_clip_ids,omitempty"`
	PlayheadMs    *int64   `json:"playhead_ms,omitempty"`
}

// AgentUICommandEvent is pushed from the backend agent to active UI clients.
type AgentUICommandEvent struct {
	RequestID string              `json:"request_id"`
	Action    string              `json:"action"`
	Route     string              `json:"route,omitempty"`
	Feature   string              `json:"feature,omitempty"`
	Fields    map[string]any      `json:"fields,omitempty"`
	Files     []string            `json:"files,omitempty"`
	State     map[string]any      `json:"state,omitempty"`
	Studio    *AgentUIStudioFocus `json:"studio,omitempty"`
	Editor    *AgentUIEditorFocus `json:"editor,omitempty"`
	Highlight bool                `json:"highlight,omitempty"`
}

// AgentUICommandAckPayload is sent back by the frontend after applying an AgentUICommandEvent.
type AgentUICommandAckPayload struct {
	RequestID     string   `json:"request_id"`
	OK            bool     `json:"ok"`
	Error         string   `json:"error,omitempty"`
	Route         string   `json:"route,omitempty"`
	Feature       string   `json:"feature,omitempty"`
	AppliedFields []string `json:"applied_fields,omitempty"`
	SkippedFields []string `json:"skipped_fields,omitempty"`
	Message       string   `json:"message,omitempty"`
}

// Validate checks that the ack references a command request ID.
func (p AgentUICommandAckPayload) Validate() error {
	if strings.TrimSpace(p.RequestID) == "" {
		return apperr.Validation("request_id is required")
	}
	return nil
}
