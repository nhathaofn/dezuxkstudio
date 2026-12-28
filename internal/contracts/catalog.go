package contracts

import (
	"encoding/json"
	"reflect"

	"app/internal/apperr"
	"app/internal/config"
	"app/internal/domain/agent"
	"app/internal/domain/binaries"
	domaineditor "app/internal/domain/editor"
	"app/internal/domain/preferences"
	"app/internal/domain/provider"
	domainstudio "app/internal/domain/studio"
	"app/internal/secrets"
)

// Action names.
const (
	ActionSystemPing        = "system:ping"
	ActionSystemEcho        = "system:echo"
	ActionSystemInfo        = "system:info"
	ActionSystemOpenFolder  = "system:open_folder"
	ActionSystemCheckUpdate = "system:check_update"

	ActionPreferencesGet    = "preferences:get"
	ActionPreferencesUpdate = "preferences:update"

	ActionDiagnosticsExport = "diagnostics:export"

	ActionBinariesList     = "binaries:list"
	ActionBinariesProbe    = "binaries:probe"
	ActionBinariesSetPath  = "binaries:set_path"
	ActionBinariesDownload = "binaries:download"

	ActionWorkflowSpecs     = "workflow:specs"
	ActionWorkflowRunNode   = "workflow:run_node"
	ActionWorkflowRunGraph  = "workflow:run_graph"
	ActionWorkflowTemplates = "workflow:templates"

	ActionAgentList                 = "agent:list"
	ActionAgentProbe                = "agent:probe"
	ActionAgentSetPath              = "agent:set_path"
	ActionAgentLogin                = "agent:login"
	ActionAgentLogout               = "agent:logout"
	ActionAgentLoginCode            = "agent:login_code"
	ActionAgentLoginCancel          = "agent:login_cancel"
	ActionAgentConnect              = "agent:connect"
	ActionAgentDisconnect           = "agent:disconnect"
	ActionAgentSendPrompt           = "agent:send_prompt"
	ActionAgentStageAttachment      = "agent:stage_attachment"
	ActionAgentCancelPrompt         = "agent:cancel_prompt"
	ActionAgentNewConversation      = "agent:new_conversation"
	ActionAgentListConversations    = "agent:list_conversations"
	ActionAgentOpenConversation     = "agent:open_conversation"
	ActionAgentDeleteConversation   = "agent:delete_conversation"
	ActionAgentHistory              = "agent:history"
	ActionAgentListApprovals        = "agent:list_approvals"
	ActionAgentResolveApproval      = "agent:resolve_approval"
	ActionAgentSetUIContext         = "agent:set_ui_context"
	ActionAgentUICommandAck         = "agent:ui_command_ack"
	ActionAgentListAllowedDirs      = "agent:list_allowed_dirs"
	ActionAgentAddAllowedDir        = "agent:add_allowed_dir"
	ActionAgentRemoveAllowedDir     = "agent:remove_allowed_dir"
	ActionAgentSetModel             = "agent:set_model"
	ActionAgentQuota                = "agent:quota"
	ActionAgentListCustomizations   = "agent:list_customizations"
	ActionAgentReloadCustomizations = "agent:reload_customizations"
	ActionAgentSaveSkill            = "agent:save_skill"
	ActionAgentDeleteSkill          = "agent:delete_skill"
	ActionAgentRestoreSkill         = "agent:restore_skill"
	ActionAgentSaveSubagent         = "agent:save_subagent"
	ActionAgentDeleteSubagent       = "agent:delete_subagent"
	ActionAgentRestoreSubagent      = "agent:restore_subagent"
	ActionAgentLinkProvider         = "agent:link_provider"
	ActionAgentUnlinkProvider       = "agent:unlink_provider"
	ActionAgentListProviderLinks    = "agent:list_provider_links"
	ActionAgentCompatibleProviders  = "agent:compatible_providers"

	ActionMediaList          = "media:list"
	ActionMediaDelete        = "media:delete"
	ActionMediaSignURL       = "media:sign_url"
	ActionMediaRegisterInput = "media:register_input"
)

// LongActions lists actions whose idle timeout is realtime.long_action_timeout instead of
// realtime.action_timeout, because a single step (one large file, one slow node) may stay
// silent for a while. Like every action they also re-arm the timeout on each progress report
// (see internal/progress). Actions that merely wait on bounded external work (agent sign-in,
// connect, probe) are NOT listed: they keep themselves alive with progress.KeepAlive.
// Server and client derive their timeouts from this single list (the TS copy is generated).
func LongActions() []string {
	return []string{
		ActionBinariesDownload,
		ActionWorkflowRunNode,
		ActionWorkflowRunGraph,
		ActionDiagnosticsExport,
		ActionAgentResolveApproval, // an approved action runs a workflow node or graph
		ActionStudioEpisodeRunStage,
		ActionStudioShotDubMux,
		ActionStudioShotLipSync,
		ActionStudioGridSplit,
		ActionStudioMaskEdit,
		ActionStudioExtractLastFrame,
		ActionStudioQCReview,
		ActionStudioQueueWait,
		ActionEditorExport,
		ActionEditorAutoLevel,
		ActionEditorAnalyzeMedia,
	}
}

// IsLongAction reports whether action is listed in LongActions.
func IsLongAction(action string) bool {
	for _, a := range LongActions() {
		if a == action {
			return true
		}
	}
	return false
}

// Server-pushed event names (WebSocket).
const (
	EventActionProgress             = "action:progress"
	EventPreferencesUpdated         = "preferences:updated"
	EventAgentStatusChanged         = "agent:status_changed"
	EventAgentChatEvent             = "agent:chat_event"
	EventAgentApprovals             = "agent:approvals"
	EventAgentLoginPrompt           = "agent:login_prompt"
	EventAgentCustomizationsChanged = "agent:customizations_changed"
	EventAgentUICommand             = "agent:ui_command"
	EventMediaAssetsChanged         = "media:assets_changed"
	EventBinariesProgress           = "binaries:progress"
)

// Native event names emitted through the Wails runtime (desktop shell only).
const (
	NativeEventReady = "app:ready"
	NativeEventFatal = "app:fatal"
)

// ActionSpec declares an action with its payload and result types.
type ActionSpec struct {
	Name    string
	Summary string
	Payload reflect.Type
	Result  reflect.Type
}

// EventSpec declares an event with its data type.
type EventSpec struct {
	Name    string
	Summary string
	Data    reflect.Type
}

// EnumSpec declares a closed set of string values exported as a TypeScript union.
type EnumSpec struct {
	Name   string
	GoType reflect.Type // fields of this Go type are emitted as the enum name
	Values []string
}

// BridgeMethod declares a method bound to the frontend through Wails.
type BridgeMethod struct {
	Name    string
	Summary string
	Params  []reflect.Type
	Result  reflect.Type // nil for no result
}

func t[T any]() reflect.Type { return reflect.TypeFor[T]() }

// Actions is the authoritative action catalogue.
func Actions() []ActionSpec {
	return []ActionSpec{
		{ActionSystemPing, "Round-trip latency probe.", t[Empty](), t[PingResult]()},
		{ActionSystemEcho, "Returns the payload unchanged (diagnostics tool).", t[json.RawMessage](), t[json.RawMessage]()},
		{ActionSystemInfo, "Build, runtime and directory information.", t[Empty](), t[SystemInfo]()},
		{ActionSystemOpenFolder, "Reveals an application folder in the OS file manager.", t[OpenFolderPayload](), t[Empty]()},
		{ActionSystemCheckUpdate, "Checks the release feed for a newer version.", t[Empty](), t[UpdateInfo]()},
		{ActionPreferencesGet, "Returns the current user preferences.", t[Empty](), t[Preferences]()},
		{ActionPreferencesUpdate, "Applies a partial update and returns the result.", t[PreferencesPatch](), t[Preferences]()},
		{ActionDiagnosticsExport, "Writes a diagnostics bundle (reports progress, cancellable).", t[Empty](), t[DiagnosticsBundle]()},
		{ActionBinariesList, "List all managed external binaries and their statuses.", t[Empty](), t[BinaryListResult]()},
		{ActionBinariesProbe, "Probe a specific external binary to verify and extract version.", t[BinaryIDPayload](), t[BinaryInfo]()},
		{ActionBinariesSetPath, "Set or clear custom executable path for a binary.", t[BinarySetPathPayload](), t[BinaryInfo]()},
		{ActionBinariesDownload, "Download and install official static build of binary (cancellable, reports progress).", t[BinaryIDPayload](), t[BinaryInfo]()},
		{ActionWorkflowSpecs, "Returns the catalogue of registered workflow node types.", t[Empty](), t[WorkflowSpecsResult]()},
		{ActionWorkflowRunNode, "Runs one node standalone by type with JSON input.", t[WorkflowRunNodePayload](), t[WorkflowRunNodeResult]()},
		{ActionWorkflowRunGraph, "Runs a full workflow DAG graph in dependency order.", t[WorkflowRunGraphPayload](), t[WorkflowRunGraphResult]()},
		{ActionWorkflowTemplates, "Returns verified reusable Studio workflow DAG templates.", t[Empty](), t[WorkflowTemplatesResult]()},
		{ActionAgentList, "Lists supported isolated agent providers and their live connection status.", t[Empty](), t[AgentListResult]()},
		{ActionAgentProbe, "Probes an agent provider executable, isolated auth, and version.", t[AgentProviderIDPayload](), t[AgentProviderInfo]()},
		{ActionAgentSetPath, "Sets or clears a custom executable path for an agent provider.", t[AgentSetPathPayload](), t[AgentProviderInfo]()},
		{ActionAgentLogin, "Authenticates an agent provider via its official CLI sign-in or an isolated API key.", t[AgentLoginPayload](), t[AgentProviderInfo]()},
		{ActionAgentLoginCode, "Gives a running agent sign-in the code the user copied from the sign-in page.", t[AgentLoginCodePayload](), t[Empty]()},
		{ActionAgentLoginCancel, "Cancels a running agent sign-in.", t[AgentProviderIDPayload](), t[Empty]()},
		{ActionAgentLogout, "Signs out an agent provider (clears isolated API key or signs out the system CLI session).", t[AgentProviderIDPayload](), t[AgentProviderInfo]()},
		{ActionAgentConnect, "Starts and initializes an isolated agent connection with DezuxkStudio MCP tools.", t[AgentProviderIDPayload](), t[AgentProviderInfo]()},
		{ActionAgentDisconnect, "Disconnects the active agent connection.", t[Empty](), t[AgentListResult]()},
		{ActionAgentSendPrompt, "Submits a chat prompt to the connected agent.", t[AgentSendPromptPayload](), t[AgentPromptResult]()},
		{ActionAgentStageAttachment, "Stages an attached script, document, or image into the agent workspace and returns metadata/preview.", t[AgentStageAttachmentPayload](), t[AgentStageAttachmentResult]()},
		{ActionAgentCancelPrompt, "Cancels the currently active agent prompt turn.", t[Empty](), t[Empty]()},
		{ActionAgentNewConversation, "Starts a new agent chat; earlier chats stay in history.", t[Empty](), t[Empty]()},
		{ActionAgentHistory, "Returns the current agent chat (empty for a new chat).", t[Empty](), t[AgentHistoryResult]()},
		{ActionAgentListConversations, "Lists earlier agent chats, most recent first.", t[Empty](), t[AgentConversationListResult]()},
		{ActionAgentOpenConversation, "Makes an earlier agent chat current so it can be read and continued.", t[AgentConversationIDPayload](), t[AgentHistoryResult]()},
		{ActionAgentDeleteConversation, "Deletes an agent chat and its messages.", t[AgentConversationIDPayload](), t[Empty]()},
		{ActionAgentListApprovals, "Lists pending high-impact agent actions waiting for desktop UI approval.", t[Empty](), t[AgentApprovalListResult]()},
		{ActionAgentResolveApproval, "Approves or rejects a pending agent action from the desktop UI.", t[AgentResolveApprovalPayload](), t[Empty]()},
		{ActionAgentSetUIContext, "Updates the active UI screen context visible to the agent.", t[AgentUIContextPayload](), t[Empty]()},
		{ActionAgentUICommandAck, "Acknowledges execution of an agent UI command from the frontend.", t[AgentUICommandAckPayload](), t[Empty]()},
		{ActionAgentListAllowedDirs, "Lists user-approved workspace directories accessible to the agent.", t[Empty](), t[AgentAllowedDirsResult]()},
		{ActionAgentAddAllowedDir, "Authorizes a directory for non-code agent file operations.", t[AgentAllowedDirPayload](), t[AgentAllowedDirsResult]()},
		{ActionAgentRemoveAllowedDir, "Revokes agent access to an authorized directory.", t[AgentAllowedDirPayload](), t[AgentAllowedDirsResult]()},
		{ActionAgentSetModel, "Selects the model and reasoning effort used by an agent provider.", t[AgentSetModelPayload](), t[AgentProviderInfo]()},
		{ActionAgentQuota, "Fetches subscription quota usage windows for an agent provider (cached briefly).", t[AgentQuotaPayload](), t[AgentQuotaResult]()},
		{ActionAgentListCustomizations, "Lists shared agent skills, subagents, and delegatable MCP tools.", t[Empty](), t[AgentCustomizationsResult]()},
		{ActionAgentReloadCustomizations, "Re-syncs agent skills and subagents from disk with built-in templates.", t[Empty](), t[AgentCustomizationsResult]()},
		{ActionAgentSaveSkill, "Creates or updates a shared agent skill markdown file.", t[AgentSaveSkillPayload](), t[AgentCustomizationsResult]()},
		{ActionAgentDeleteSkill, "Deletes a custom skill or tombstones a built-in skill.", t[AgentCustomizationIDPayload](), t[AgentCustomizationsResult]()},
		{ActionAgentRestoreSkill, "Restores a built-in skill back to its default content.", t[AgentCustomizationIDPayload](), t[AgentCustomizationsResult]()},
		{ActionAgentSaveSubagent, "Creates or updates a shared agent subagent markdown specification.", t[AgentSaveSubagentPayload](), t[AgentCustomizationsResult]()},
		{ActionAgentDeleteSubagent, "Deletes a custom subagent or tombstones a built-in subagent.", t[AgentCustomizationIDPayload](), t[AgentCustomizationsResult]()},
		{ActionAgentRestoreSubagent, "Restores a built-in subagent back to its default content.", t[AgentCustomizationIDPayload](), t[AgentCustomizationsResult]()},
		{ActionProvidersList, "Lists built-in API providers with their credentials (secrets masked), custom providers and the secret storage backend.", t[Empty](), t[ProvidersListResult]()},
		{ActionProvidersCreateCredential, "Saves a credential for a built-in provider; the first one becomes active.", t[CreateCredentialPayload](), t[ProviderCredential]()},
		{ActionProvidersUpdateCredential, "Updates a credential; empty secrets keep the stored value.", t[UpdateCredentialPayload](), t[ProviderCredential]()},
		{ActionProvidersDeleteCredential, "Deletes a credential and its secrets; the oldest other one becomes active.", t[ProviderIDPayload](), t[Empty]()},
		{ActionProvidersActivate, "Makes a credential the active one of its provider.", t[ProviderIDPayload](), t[Empty]()},
		{ActionProvidersTestCredential, "Checks a saved credential against the provider API.", t[ProviderIDPayload](), t[ProviderTestResult]()},
		{ActionProvidersCreateCustom, "Saves a custom (OpenAI/Gemini/Anthropic-compatible) provider.", t[CustomProviderInput](), t[CustomProvider]()},
		{ActionProvidersUpdateCustom, "Updates a custom provider; an empty api_key keeps the stored key.", t[UpdateCustomPayload](), t[CustomProvider]()},
		{ActionProvidersDeleteCustom, "Deletes a custom provider and its key.", t[ProviderIDPayload](), t[Empty]()},
		{ActionProvidersTestCustom, "Checks a saved custom provider by listing its models.", t[ProviderIDPayload](), t[ProviderTestResult]()},
		{ActionProvidersDiscoverModels, "Lists the models of a (possibly unsaved) custom provider.", t[DiscoverModelsPayload](), t[DiscoverModelsResult]()},
		{ActionProvidersSetModels, "Replaces the model list of a built-in or custom provider (enable, defaults, facts, added ids).", t[SetModelsPayload](), t[ProviderModelsResult]()},
		{ActionProvidersDiscoverBuiltin, "Lists a built-in provider's models with its active key and merges new ones into its model list.", t[ProviderIDPayload](), t[ProviderModelsResult]()},
		{ActionProvidersUpdateSettings, "Patches a provider's concurrency / rate settings; an empty value resets a key.", t[UpdateSettingsPayload](), t[ProviderSettingsResult]()},
		{ActionProvidersDefaults, "Default model per purpose (text, image, video, tts) with the usable candidates.", t[Empty](), t[ProviderDefaultsResult]()},
		{ActionProvidersSetDefault, "Sets the default model of a purpose (provider/model, or empty for auto).", t[SetDefaultPayload](), t[ProviderDefaultsResult]()},
		{ActionMediaList, "Lists registered media assets with filtering.", t[MediaListPayload](), t[MediaListResult]()},
		{ActionMediaDelete, "Deletes a media asset record (and optionally backing file).", t[MediaDeletePayload](), t[Empty]()},
		{ActionMediaSignURL, "Generates a signed scoped download/streaming URL for a media asset.", t[MediaSignURLPayload](), t[MediaSignedURLResult]()},
		{ActionMediaRegisterInput, "Registers an existing local media file as an asset.", t[MediaRegisterInputPayload](), t[MediaAssetItem]()},
		{ActionAgentLinkProvider, "Sets the opt-in provider credential link for an agent provider.", t[AgentLinkProviderPayload](), t[Empty]()},
		{ActionAgentUnlinkProvider, "Removes the opt-in provider link for an agent provider.", t[AgentProviderIDPayload](), t[Empty]()},
		{ActionAgentListProviderLinks, "Lists all configured agent provider links.", t[Empty](), t[AgentProviderLinksResult]()},
		{ActionAgentCompatibleProviders, "Lists allowed target providers for an agent provider.", t[AgentProviderIDPayload](), t[AgentCompatibleProvidersResult]()},
		{ActionStudioProjectList, "Lists all AI film studio projects and the active workspace projects directory.", t[Empty](), t[StudioProjectListResult]()},
		{ActionStudioProjectCreate, "Creates a new AI film studio project with its workspace folder and initial episode.", t[StudioProjectCreatePayload](), t[StudioProjectDetailResult]()},
		{ActionStudioProjectGet, "Gets a studio project with its episodes, assets, and default episode detail.", t[StudioIDPayload](), t[StudioProjectDetailResult]()},
		{ActionStudioProjectUpdate, "Updates studio project metadata and default models.", t[StudioProjectUpdatePayload](), t[StudioProjectDetailResult]()},
		{ActionStudioProjectDelete, "Deletes a studio project record and optionally removes its workspace directory.", t[StudioProjectDeletePayload](), t[Empty]()},
		{ActionStudioEpisodeCreate, "Creates a new episode inside a studio project.", t[StudioEpisodeCreatePayload](), t[StudioEpisodeDetailResult]()},
		{ActionStudioEpisodeGet, "Gets full episode detail including script, asset bible, shots, and export path.", t[StudioIDPayload](), t[StudioEpisodeDetailResult]()},
		{ActionStudioEpisodeSaveScript, "Saves raw screenplay text or structured script edits for an episode.", t[StudioEpisodeSaveScriptPayload](), t[StudioEpisodeDetailResult]()},
		{ActionStudioImportScriptFile, "Parses a screenplay file (.txt/.md/.srt/.docx/.pdf/.rtf/.odt) via docparse and optionally saves it to an episode.", t[StudioImportScriptFilePayload](), t[StudioImportScriptFileResult]()},
		{ActionStudioAssetUpsert, "Creates, updates, or deletes a studio project asset bible entry.", t[StudioAssetUpsertPayload](), t[StudioAssetUpsertResult]()},
		{ActionStudioShotUpsert, "Creates, updates, or deletes a storyboard shot inside an episode.", t[StudioShotUpsertPayload](), t[StudioShotUpsertResult]()},
		{ActionStudioShotReorder, "Reorders storyboard shots in an episode.", t[StudioShotReorderPayload](), t[StudioShotListResult]()},
		{ActionStudioShotDubMux, "Generates or muxes TTS dubbing onto a single shot with preflight, usage tracking, and media versioning.", t[StudioShotDubMuxPayload](), t[StudioShotDubMuxResult]()},
		{ActionStudioShotLipSync, "Generates lip-synced video for a single shot with preflight, usage tracking, and media versioning.", t[StudioShotLipSyncPayload](), t[StudioShotLipSyncResult]()},
		{ActionStudioEpisodeRunStage, "Executes a Phase 1 production stage or batch across episode shots and assets.", t[StudioEpisodeRunStagePayload](), t[StudioRunStageResult]()},
		{ActionStudioQueueEnqueue, "Enqueues durable background studio generation jobs with idempotency keys.", t[StudioQueueEnqueuePayload](), t[StudioQueueEnqueueResult]()},
		{ActionStudioQueueList, "Lists durable studio queue jobs for a project or episode.", t[StudioQueueListPayload](), t[StudioQueueListResult]()},
		{ActionStudioQueueControl, "Pauses, resumes, cancels, or retries durable studio queue jobs.", t[StudioQueueControlPayload](), t[StudioQueueControlResult]()},
		{ActionStudioCostSummary, "Summarizes studio project/episode generation spend and unit pricing.", t[StudioCostSummaryPayload](), t[StudioCostSummaryResult]()},
		{ActionStudioPricingUpsert, "Upserts a provider/model unit price rule in studio_pricing_catalog.", t[StudioPricingUpsertPayload](), t[StudioPricingEntry]()},
		{ActionStudioVersionsList, "Lists media version history and latest QC report for an asset or shot slot.", t[StudioVersionsListPayload](), t[StudioVersionsListResult]()},
		{ActionStudioVersionSelect, "Activates a saved media version as the selected output for its shot or asset.", t[StudioVersionSelectPayload](), t[StudioVersionSelectResult]()},
		{ActionStudioGridSplit, "Splits a storyboard grid image into individual frame panels.", t[StudioGridSplitPayload](), t[StudioGridSplitResult]()},
		{ActionStudioMaskEdit, "Applies canvas-masked inpainting to an asset or keyframe via tool.mask_edit.", t[StudioMaskEditPayload](), t[StudioMaskEditResult]()},
		{ActionStudioExtractLastFrame, "Extracts the final frame of a shot video to seed the next shot keyframe.", t[StudioExtractLastFramePayload](), t[StudioExtractLastFrameResult]()},
		{ActionStudioQCReview, "Runs FFprobe + multimodal Vision QC review and saves a QC report.", t[StudioQCReviewPayload](), t[StudioQCReport]()},
		{ActionStudioBatchPreflight, "Validates active providers and estimates USD cost before batch execution.", t[StudioBatchPreflightPayload](), t[BatchPreflightOutput]()},
		{ActionStudioSyncWorkspace, "Synchronizes workspace project.json, asset_bible.json, and shots.json files with SQLite.", t[StudioSyncWorkspacePayload](), t[StudioSyncWorkspaceResult]()},
		{ActionStudioWorkflowPlan, "Projects deterministic episode production readiness, missing items, and next recommended action.", t[StudioWorkflowPlanPayload](), t[StudioWorkflowPlanResult]()},
		{ActionStudioShotsBatchUpsert, "Batch creates, updates, or replaces storyboard shots for an episode.", t[StudioShotsBatchUpsertPayload](), t[StudioShotListResult]()},
		{ActionStudioAssetRename, "Renames an Asset Bible entry and cascades @Tag and speaker references across scripts and shots.", t[StudioAssetRenamePayload](), t[StudioAssetRefactorResult]()},
		{ActionStudioAssetMerge, "Merges a duplicate Asset Bible entry into a target asset and cascades @Tag references.", t[StudioAssetMergePayload](), t[StudioAssetRefactorResult]()},
		{ActionStudioInspectShots, "Generates labeled JPEG contact sheets with BLACK/FREEZE/CUT signals for episode shots.", t[StudioInspectShotsPayload](), t[StudioInspectShotsResult]()},
		{ActionStudioQueueWait, "Waits until active durable queue jobs for an episode or project reach terminal state.", t[StudioQueueWaitPayload](), t[StudioQueueWaitResult]()},
		{ActionEditorProjectList, "Lists all standalone /editor projects ordered by most recently updated.", t[Empty](), t[EditorProjectListResult]()},
		{ActionEditorProjectCreate, "Creates a new standalone /editor project directory and SQLite index record.", t[EditorProjectCreatePayload](), t[EditorProjectSnapshot]()},
		{ActionEditorProjectGet, "Loads an /editor project record, document v2, undo/redo state, and signed cache URLs.", t[EditorIDPayload](), t[EditorProjectSnapshot]()},
		{ActionEditorProjectRename, "Renames an existing /editor project without breaking slugs or disk paths.", t[EditorProjectRenamePayload](), t[domaineditor.ProjectRecord]()},
		{ActionEditorProjectDelete, "Deletes an /editor project directory inside Workspace/editor and its SQLite record.", t[EditorIDPayload](), t[Empty]()},
		{ActionEditorOpenFromStudio, "Opens or creates a linked /editor project from a Studio episode (including 1-way legacy timeline import).", t[EditorOpenFromStudioPayload](), t[EditorProjectSnapshot]()},
		{ActionEditorApplyOps, "Atomically applies NLE edit operations with CAS revision check and pushes unified undo history.", t[EditorApplyOpsPayload](), t[EditorProjectSnapshot]()},
		{ActionEditorUndo, "Undoes the most recent user or AI agent edit on an /editor project.", t[EditorHistoryPayload](), t[EditorProjectSnapshot]()},
		{ActionEditorRedo, "Redoes the most recently undone edit on an /editor project.", t[EditorHistoryPayload](), t[EditorProjectSnapshot]()},
		{ActionEditorImportMedia, "Imports media files, 1-level folders, or Media Library assets into an /editor project bin.", t[EditorImportMediaPayload](), t[EditorImportMediaResult]()},
		{ActionEditorExport, "Exports an /editor project timeline to MP4 using Windows GPU encoders with libx264 fallback.", t[EditorExportPayload](), t[EditorExportOutput]()},
		{ActionEditorEncoders, "Lists supported Windows H.264 encoders (NVENC, QSV, AMF, libx264) on the host FFmpeg binary.", t[Empty](), t[EditorEncodersResult]()},
		{ActionEditorSignCacheURL, "Mints a short-lived signed HTTP URL for an /editor project cache file.", t[EditorSignCacheURLPayload](), t[EditorSignCacheURLResult]()},
		{ActionEditorExtractFrame, "Extracts a JPEG preview frame or 3x3 contact sheet for an /editor project timeline or clip.", t[EditorExtractFramePayload](), t[EditorExtractFrameResult]()},
		{ActionEditorImportLUT, "Imports and validates a .cube 3D LUT into an /editor project cache for WebGL2 and FFmpeg.", t[EditorImportLUTPayload](), t[EditorImportLUTResult]()},
		{ActionEditorAutoLevel, "Measures audio loudness (ebur128) and normalizes clip gains atomically.", t[EditorAutoLevelPayload](), t[EditorAutoLevelResult]()},
		{ActionEditorAnalyzeMedia, "Runs beat detection DSP, speech-to-text captions, or multimodal visual scene tagging.", t[EditorAnalyzeMediaPayload](), t[EditorAnalyzeMediaResult]()},
		{ActionEditorGetAnalysis, "Fetches persisted beat and transcript analysis metadata for an /editor project.", t[EditorGetAnalysisPayload](), t[EditorGetAnalysisResult]()},
		{ActionEditorSearchMedia, "Searches bin items by filename, scene tags, notes, and transcript text.", t[EditorSearchMediaPayload](), t[EditorSearchMediaResult]()},
		{ActionEditorCutToBeat, "Aligns or cuts clips to detected audio beats/bars as an atomic undoable edit.", t[EditorCutToBeatPayload](), t[EditorProjectSnapshot]()},
	}
}

// Events is the authoritative WebSocket event catalogue.
func Events() []EventSpec {
	return []EventSpec{
		{EventActionProgress, "Progress of a long-running action; ref_id is the action id.", t[ActionProgress]()},
		{EventPreferencesUpdated, "Preferences changed (from any client).", t[Preferences]()},
		{EventAgentStatusChanged, "Agent provider discovery or connection state changed.", t[AgentProviderInfo]()},
		{EventAgentChatEvent, "Streamed text, thought, tool call, or completion update from the active agent turn.", t[AgentChatEvent]()},
		{EventAgentLoginPrompt, "A running agent sign-in needs the user: a page to open, a one-time code or a code to paste back.", t[AgentLoginPrompt]()},
		{EventAgentApprovals, "Pending agent approval queue changed.", t[AgentApprovalListResult]()},
		{EventAgentCustomizationsChanged, "Shared agent skills or subagents changed.", t[AgentCustomizationsResult]()},
		{EventAgentUICommand, "Requests active UI clients to navigate, populate fields, focus cards, or trigger a screen action.", t[AgentUICommandEvent]()},
		{EventProvidersChanged, "Provider credentials or custom providers changed.", t[ProvidersListResult]()},
		{EventMediaAssetsChanged, "Media assets library content changed.", t[Empty]()},
		{EventBinariesProgress, "Download progress of an external binary.", t[BinaryProgress]()},
		{EventStudioProjectChanged, "A studio project was created, updated, deleted, or synced.", t[StudioProjectChangedEvent]()},
		{EventStudioEpisodeUpdated, "Studio episode script, assets, storyboard, or export state changed.", t[StudioEpisodeUpdatedEvent]()},
		{EventStudioBatchProgress, "Progress of a multi-item studio stage batch execution.", t[StudioBatchProgressEvent]()},
		{EventStudioQueueUpdated, "A durable studio queue job changed status or progress.", t[StudioQueueUpdatedEvent]()},
		{EventStudioCostUpdated, "Studio cost ledger totals updated.", t[StudioCostUpdatedEvent]()},
		{EventRenderPressure, "Resource pressure for connected previews.", t[bool]()},
		{EventEditorDelta, "Incremental clip changes for opted in editors.", t[EditorDeltaEvent]()},
		{EventEditorProjectUpdated, "An /editor project changed via user edit, AI agent edit, or undo/redo.", t[EditorProjectUpdatedEvent]()},
		{EventEditorMediaCacheReady, "Background waveform peaks, filmstrip sprite, or preview proxy completed for a media bin item.", t[EditorMediaCacheReadyEvent]()},
	}
}

// NativeEvents is the Wails runtime event catalogue.
func NativeEvents() []EventSpec {
	return []EventSpec{
		{NativeEventReady, "Core is ready; call GetConnectionInfo.", t[Empty]()},
		{NativeEventFatal, "Core failed to start; the UI must show a fatal screen.", t[ErrorBody]()},
	}
}

// Bridge lists the methods of desktop.Bridge exposed to the frontend.
func Bridge() []BridgeMethod {
	return []BridgeMethod{
		{Name: "GetConnectionInfo", Summary: "Waits for the core and returns how to connect.", Result: t[ConnectionInfo]()},
		{Name: "GetBuildInfo", Summary: "Returns build metadata.", Result: t[BuildInfo]()},
		{Name: "SetRemoteToken", Summary: "Client mode: stores the remote token in the OS credential store.", Params: []reflect.Type{t[string]()}},
		{Name: "BrowseExecutable", Summary: "Opens a native file picker to select an executable file.", Params: []reflect.Type{t[string]()}, Result: t[string]()},
		{Name: "BrowseStudioFile", Summary: "Returns a user-selected Studio image or script as a filename and base64 data.", Params: []reflect.Type{t[string]()}, Result: t[[]string]()},
		{Name: "BrowseImage", Summary: "Opens a native file picker to select an image file.", Params: []reflect.Type{t[string]()}, Result: t[string]()},
		{Name: "BrowseImages", Summary: "Opens a native file picker to select multiple image files.", Params: []reflect.Type{t[string]()}, Result: t[[]string]()},
		{Name: "BrowseMedia", Summary: "Opens a native file picker to select a media file (video, audio, or image).", Params: []reflect.Type{t[string]()}, Result: t[string]()},
		{Name: "BrowseMediaFiles", Summary: "Opens a native file picker to select multiple media files (video, audio, or image).", Params: []reflect.Type{t[string]()}, Result: t[[]string]()},
		{Name: "BrowseDirectory", Summary: "Opens a native directory picker to select a folder.", Params: []reflect.Type{t[string]()}, Result: t[string]()},
	}
}

// Enums lists every closed string set exported to TypeScript.
func Enums() []EnumSpec {
	return []EnumSpec{
		{"ErrorCode", t[apperr.Code](), stringsOf(apperr.Codes())},
		{"MessageType", t[MessageType](), MessageTypes()},
		{"Theme", t[preferences.Theme](), stringsOf(preferences.Themes())},
		{"Language", t[preferences.Language](), stringsOf(preferences.Languages())},
		{"FolderTarget", t[FolderTarget](), stringsOf(FolderTargets())},
		{"AppMode", t[config.Mode](), stringsOf(config.Modes())},
		{"BinaryID", t[binaries.BinaryID](), stringsOf(binaries.AllIDs())},
		{"BinaryStatus", t[binaries.Status](), stringsOf([]binaries.Status{binaries.StatusAvailable, binaries.StatusMissing, binaries.StatusInvalid})},
		{"BinarySource", t[binaries.Source](), stringsOf([]binaries.Source{binaries.SourceTools, binaries.SourceCustom, binaries.SourceSystem, binaries.SourceNone})},
		{"AgentProviderID", t[agent.ProviderID](), stringsOf(agent.AllProviderIDs())},
		{"AgentConnectionState", t[agent.ConnectionState](), stringsOf(agent.AllConnectionStates())},
		{"AgentAuthState", t[agent.AuthState](), stringsOf(agent.AllAuthStates())},
		{"AgentAuthMode", t[agent.AuthMode](), stringsOf(agent.AllAuthModes())},
		{"AgentSource", t[agent.Source](), stringsOf(agent.AllSources())},
		{"AgentChatEventType", t[agent.ChatEventType](), stringsOf(agent.AllChatEventTypes())},
		{"AgentCustomizationKind", t[agent.CustomizationKind](), stringsOf(agent.AllCustomizationKinds())},
		{"AgentCustomizationState", t[agent.CustomizationState](), stringsOf(agent.AllCustomizationStates())},
		{"ProviderCapability", t[provider.Capability](), stringsOf(provider.Capabilities())},
		{"ProviderFieldKind", t[provider.FieldKind](), stringsOf(provider.FieldKinds())},
		{"ProviderDiscoveryFormat", t[provider.DiscoveryFormat](), stringsOf(provider.DiscoveryFormats())},
		{"ProviderEndpoint", t[provider.Endpoint](), endpointKeys()},
		{"ProviderTestOutcome", t[provider.Outcome](), stringsOf(provider.Outcomes())},
		{"ProviderPurpose", t[provider.Purpose](), stringsOf(provider.Purposes())},
		{"SecretBackend", t[secrets.Backend](), stringsOf(secrets.Backends())},
		{"StudioGenre", t[domainstudio.Genre](), stringsOf(domainstudio.Genres())},
		{"StudioProductionMode", t[domainstudio.ProductionMode](), stringsOf(domainstudio.ProductionModes())},
		{"StudioAssetKind", t[domainstudio.AssetKind](), stringsOf(domainstudio.AssetKinds())},
		{"StudioShotMode", t[domainstudio.ShotMode](), stringsOf(domainstudio.ShotModes())},
		{"StudioShotStatus", t[domainstudio.ShotStatus](), stringsOf(domainstudio.ShotStatuses())},
		{"StudioEpisodeStage", t[domainstudio.EpisodeStage](), stringsOf(domainstudio.EpisodeStages())},
		{"StudioAudioStrategy", t[domainstudio.AudioStrategy](), stringsOf(domainstudio.AudioStrategies())},
		{"StudioVideoQuality", t[domainstudio.VideoQuality](), stringsOf(domainstudio.VideoQualities())},
		{"StudioSpeechDelivery", t[domainstudio.SpeechDelivery](), stringsOf(domainstudio.SpeechDeliveries())},
		{"StudioNarrationKind", t[domainstudio.NarrationKind](), stringsOf(domainstudio.NarrationKinds())},
		{"StudioFinalVideoSource", t[domainstudio.FinalVideoSource](), stringsOf(domainstudio.FinalVideoSources())},
		{"StudioRunStageAction", t[StudioRunStageAction](), stringsOf(StudioRunStageActions())},
		{"StudioJobStatus", t[domainstudio.JobStatus](), stringsOf(domainstudio.JobStatuses())},
		{"StudioJobKind", t[domainstudio.JobKind](), stringsOf(domainstudio.JobKinds())},
		{"StudioQueueAction", t[StudioQueueAction](), stringsOf(StudioQueueActions())},
		{"StudioCostStatus", t[domainstudio.CostStatus](), stringsOf(domainstudio.CostStatuses())},
		{"StudioMediaTargetKind", t[domainstudio.MediaTargetKind](), stringsOf(domainstudio.MediaTargetKinds())},
		{"StudioQCStatus", t[domainstudio.QCStatus](), stringsOf(domainstudio.QCStatuses())},
		{"StudioBatchStatus", t[StudioBatchStatus](), stringsOf(StudioBatchStatuses())},
		{"StudioProjectChangedAction", t[StudioProjectChangedAction](), stringsOf(StudioProjectChangedActions())},
		{"EditorTrackKind", t[domaineditor.TrackKind](), stringsOf(domaineditor.TrackKinds())},
		{"EditorClipKind", t[domaineditor.ClipKind](), stringsOf(domaineditor.ClipKinds())},
		{"EditorEditOrigin", t[domaineditor.EditOrigin](), stringsOf(domaineditor.EditOrigins())},
		{"EditorFadeCurve", t[domaineditor.FadeCurve](), stringsOf(domaineditor.FadeCurves())},
		{"EditorTransitionKind", t[domaineditor.TransitionKind](), stringsOf(domaineditor.TransitionKinds())},
		{"EditorKeyframeProperty", t[domaineditor.KeyframeProperty](), stringsOf(domaineditor.KeyframeProperties())},
		{"EditorKeyframeEasing", t[domaineditor.KeyframeEasing](), stringsOf(domaineditor.KeyframeEasings())},
		{"EditorOpKind", t[domaineditor.OpKind](), stringsOf(domaineditor.OpKinds())},
		{"EditorExportQuality", t[EditorExportQuality](), stringsOf(EditorExportQualities())},
		{"EditorExportEncoder", t[EditorExportEncoder](), stringsOf(EditorExportEncoders())},
		{"EditorExportFormat", t[EditorExportFormat](), stringsOf(EditorExportFormats())},
		{"EditorExportUpscale", t[EditorExportUpscale](), stringsOf(EditorExportUpscales())},
		{"EditorCacheKind", t[EditorCacheKind](), stringsOf(EditorCacheKinds())},
		{"EditorLoudnessTarget", t[domaineditor.LoudnessTarget](), stringsOf(domaineditor.LoudnessTargets())},
	}
}

// ActionNames returns the declared action names.
func ActionNames() []string {
	specs := Actions()
	names := make([]string, len(specs))
	for i, s := range specs {
		names[i] = s.Name
	}
	return names
}

// EventNames returns the declared WebSocket event names.
func EventNames() []string {
	specs := Events()
	names := make([]string, len(specs))
	for i, s := range specs {
		names[i] = s.Name
	}
	return names
}

func stringsOf[T ~string](in []T) []string {
	out := make([]string, len(in))
	for i, v := range in {
		out[i] = string(v)
	}
	return out
}

func endpointKeys() []string {
	var out []string
	for _, e := range provider.Endpoints() {
		out = append(out, string(e.Key))
	}
	return out
}
