package agent

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"app/internal/apperr"
	"app/internal/contracts"
	domainagent "app/internal/domain/agent"
	domainbinaries "app/internal/domain/binaries"
	"app/internal/engine"

	"github.com/google/uuid"
)

// ApprovalRepository defines persistence operations for agent MCP approvals.
type ApprovalRepository = domainagent.ApprovalRepository

// CanonicalJSON recursively formats any JSON-encodable value into deterministic canonical JSON (sorted keys).
func CanonicalJSON(v any) ([]byte, error) {
	if v == nil {
		return []byte("{}"), nil
	}
	switch val := v.(type) {
	case []byte:
		if len(val) == 0 {
			return []byte("{}"), nil
		}
		var obj any
		if err := json.Unmarshal(val, &obj); err != nil {
			return nil, err
		}
		return json.Marshal(obj)
	case string:
		if val == "" {
			return []byte("{}"), nil
		}
		var obj any
		if err := json.Unmarshal([]byte(val), &obj); err != nil {
			return json.Marshal(val)
		}
		return json.Marshal(obj)
	default:
		raw, err := json.Marshal(v)
		if err != nil {
			return nil, err
		}
		var obj any
		if err := json.Unmarshal(raw, &obj); err != nil {
			return nil, err
		}
		return json.Marshal(obj)
	}
}

// CalculateInputHash produces a hex-encoded SHA-256 hash of the canonical JSON data.
func CalculateInputHash(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

type pendingApproval struct {
	id                string
	conversationID    string
	providerID        domainagent.ProviderID
	tool              string
	nodeType          string
	title             string
	summary           string
	inputJSON         string
	inputHash         string
	continuationDepth int
	createdAt         time.Time
	expiresAt         time.Time
	exec              func(context.Context) (any, error)
}

// approvalStore holds high-impact actions proposed by an agent until the user approves or rejects them.
// Requests expire after ttl and are dropped when their provider disconnects or signs out, so an action
// proposed under one account/session can never be executed later under another.
type approvalStore struct {
	mu    sync.Mutex
	ttl   time.Duration
	max   int // pending requests kept at most, so a looping agent cannot flood the panel
	now   func() time.Time
	items map[string]pendingApproval
}

func newApprovalStore(ttl time.Duration, max int) *approvalStore {
	return &approvalStore{ttl: ttl, max: max, now: time.Now, items: make(map[string]pendingApproval)}
}

// queue adds a request; ok is false (nothing queued) when max requests are already pending.
func (a *approvalStore) queue(providerID domainagent.ProviderID, tool, title, summary string, exec func(context.Context) (any, error)) (domainagent.ApprovalRequest, bool) {
	now := a.now()
	req := domainagent.ApprovalRequest{
		ID:         uuid.NewString(),
		ProviderID: providerID,
		Tool:       tool,
		Title:      title,
		Summary:    summary,
		CreatedAt:  now.UTC().Format(time.RFC3339),
	}
	item := pendingApproval{
		id:         req.ID,
		providerID: providerID,
		tool:       tool,
		title:      title,
		summary:    summary,
		createdAt:  now,
		exec:       exec,
	}
	if !a.queueItem(item) {
		return req, false
	}
	return req, true
}

// queueItem adds a pending approval item; ok is false (nothing queued) when max requests are already pending.
func (a *approvalStore) queueItem(item pendingApproval) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	now := a.now()
	a.pruneLocked(now)
	if a.max > 0 && len(a.items) >= a.max {
		return false
	}
	if a.ttl > 0 {
		item.expiresAt = now.Add(a.ttl)
	}
	a.items[item.id] = item
	return true
}

func (a *approvalStore) list() []domainagent.ApprovalRequest {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.pruneLocked(a.now())
	out := make([]domainagent.ApprovalRequest, 0, len(a.items))
	for _, it := range a.items {
		out = append(out, domainagent.ApprovalRequest{
			ID:         it.id,
			ProviderID: it.providerID,
			Tool:       it.tool,
			Title:      it.title,
			Summary:    it.summary,
			CreatedAt:  it.createdAt.UTC().Format(time.RFC3339),
		})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].CreatedAt != out[j].CreatedAt {
			return out[i].CreatedAt < out[j].CreatedAt
		}
		return out[i].ID < out[j].ID
	})
	return out
}

func (a *approvalStore) get(id string) (pendingApproval, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.pruneLocked(a.now())
	it, ok := a.items[id]
	return it, ok
}

func (a *approvalStore) pruneLocked(now time.Time) {
	for id, it := range a.items {
		if a.ttl > 0 && !it.expiresAt.IsZero() && !now.Before(it.expiresAt) {
			delete(a.items, id)
		}
	}
}

// consume removes and returns the pending approval atomically before execution so a replay never runs twice.
// Expired requests are not returned.
func (a *approvalStore) consume(id string) (pendingApproval, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.pruneLocked(a.now())
	it, ok := a.items[id]
	if ok {
		delete(a.items, id)
	}
	return it, ok
}

func (a *approvalStore) clear() {
	a.mu.Lock()
	defer a.mu.Unlock()
	clear(a.items)
}

// clearProvider drops every pending request proposed by providerID and reports whether any was removed.
func (a *approvalStore) clearProvider(providerID domainagent.ProviderID) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	removed := false
	for id, it := range a.items {
		if it.providerID == providerID {
			delete(a.items, id)
			removed = true
		}
	}
	return removed
}

// ListApprovals returns pending high-impact actions waiting for user approval in the desktop UI.
func (s *Service) ListApprovals() []domainagent.ApprovalRequest {
	if s.approvalRepo != nil {
		s.mu.Lock()
		convID := s.conversationID
		s.mu.Unlock()
		list, err := s.approvalRepo.ListPendingApprovals(context.Background(), convID)
		if err == nil && len(list) > 0 {
			out := make([]domainagent.ApprovalRequest, 0, len(list))
			now := time.Now().UnixMilli()
			for _, rec := range list {
				// Filter expired if TTL configured
				if s.limits.ApprovalTTL > 0 && now-rec.CreatedAt > s.limits.ApprovalTTL.Milliseconds() {
					continue
				}
				s.mu.Lock()
				pid := s.activeID
				s.mu.Unlock()
				created := time.UnixMilli(rec.CreatedAt).UTC().Format(time.RFC3339)
				title := "Run " + rec.ToolName
				summary := rec.NodeType
				if mem, ok := s.approvals.get(rec.ID); ok {
					if mem.title != "" {
						title = mem.title
					}
					if mem.summary != "" {
						summary = mem.summary
					}
					if mem.providerID != "" {
						pid = mem.providerID
					}
				}
				out = append(out, domainagent.ApprovalRequest{
					ID:         rec.ID,
					ProviderID: pid,
					Tool:       rec.ToolName,
					Title:      title,
					Summary:    summary,
					CreatedAt:  created,
				})
			}
			return out
		}
	}

	// Fallback to in-memory items
	a := s.approvals
	a.mu.Lock()
	defer a.mu.Unlock()
	a.pruneLocked(a.now())
	out := make([]domainagent.ApprovalRequest, 0, len(a.items))
	for _, it := range a.items {
		out = append(out, domainagent.ApprovalRequest{
			ID:         it.id,
			ProviderID: it.providerID,
			Tool:       it.tool,
			Title:      it.title,
			Summary:    it.summary,
			CreatedAt:  it.createdAt.UTC().Format(time.RFC3339),
		})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].CreatedAt != out[j].CreatedAt {
			return out[i].CreatedAt < out[j].CreatedAt
		}
		return out[i].ID < out[j].ID
	})
	return out
}

// ResolveApproval approves or rejects a pending action proposed by an agent MCP tool call.
func (s *Service) ResolveApproval(ctx context.Context, id string, approve bool) error {
	id = strings.TrimSpace(id)
	if id == "" {
		return userError(apperr.CodeValidation, "approval_id_empty", "approval ID cannot be empty", nil)
	}

	if s.approvalRepo == nil {
		// Fallback for tests without repository
		item, ok := s.approvals.consume(id)
		s.emitApprovals()
		if !ok {
			return userError(apperr.CodeNotFound, msgApprovalGone, "approval request is no longer pending", nil)
		}
		if !approve {
			return nil
		}
		if _, err := item.exec(ctx); err != nil {
			var ae *apperr.Error
			if errors.As(err, &ae) {
				return ae
			}
			return apperr.Wrap(apperr.CodeUnavailable, "approved action failed", err)
		}
		return nil
	}

	// 1. Fetch approval record from SQLite
	rec, err := s.approvalRepo.GetApproval(ctx, id)
	if err != nil {
		return fmt.Errorf("agent: query approval %q: %w", id, err)
	}
	if rec == nil {
		return userError(apperr.CodeNotFound, msgApprovalGone, "approval request is no longer pending", nil)
	}

	// 2. Reject concurrent/duplicate executions or invalid status
	switch rec.Status {
	case contracts.ApprovalStatusPending:
		// Expected status, continue
	case contracts.ApprovalStatusExecuting:
		return userError(apperr.CodeConflict, "agent.errors.approval_busy", "approval request is currently executing", nil)
	case contracts.ApprovalStatusAmbiguous:
		return userError(apperr.CodeConflict, "agent.errors.approval_ambiguous", "approval execution status is ambiguous; requires user confirmation", nil)
	case contracts.ApprovalStatusApproved, contracts.ApprovalStatusRejected, contracts.ApprovalStatusFailed:
		return userError(apperr.CodeConflict, "agent.errors.approval_already_resolved", fmt.Sprintf("approval request was already resolved as %s", rec.Status), nil)
	default:
		return userError(apperr.CodeConflict, "approval_not_pending", fmt.Sprintf("approval request is in %s state, not pending", rec.Status), nil)
	}

	// 3. Re-verify input hash matches snapshot
	if rec.InputJSON != "" && rec.InputHash != "" {
		canon, canonErr := CanonicalJSON(rec.InputJSON)
		if canonErr == nil {
			currHash := CalculateInputHash(canon)
			if currHash != rec.InputHash {
				return userError(apperr.CodeValidation, "agent.errors.approval_hash_mismatch", "input snapshot hash mismatch; approval request is invalidated", nil)
			}
		}
	}

	// 4. Check TTL expiration
	if s.limits.ApprovalTTL > 0 {
		now := time.Now().UnixMilli()
		if now-rec.CreatedAt > s.limits.ApprovalTTL.Milliseconds() {
			if _, uerr := s.approvalRepo.UpdateApprovalStatus(ctx, id, contracts.ApprovalStatusPending, contracts.ApprovalStatusFailed, "expired", "", "approval TTL expired"); uerr != nil {
				s.log.ErrorContext(ctx, "agent: failed to mark expired approval status", "id", id, "error", uerr)
			}
			s.emitApprovals()
			return userError(apperr.CodeValidation, "agent.errors.approval_expired", "approval request has expired", nil)
		}
	}

	decisionStr := "approve"
	if !approve {
		decisionStr = "reject"
	}

	// 5. Atomic CAS transition:
	// If approve: pending -> executing
	// If reject: pending -> rejected
	targetStatus := contracts.ApprovalStatusExecuting
	if !approve {
		targetStatus = contracts.ApprovalStatusRejected
	}

	updated, err := s.approvalRepo.UpdateApprovalStatus(ctx, id, contracts.ApprovalStatusPending, targetStatus, decisionStr, "", "")
	if err != nil {
		return fmt.Errorf("agent: update approval status: %w", err)
	}
	if !updated {
		return userError(apperr.CodeConflict, "agent.errors.approval_concurrent", "approval request status changed concurrently", nil)
	}

	// Remove from in-memory store now that it's no longer pending
	memItem, _ := s.approvals.consume(id)
	s.emitApprovals()

	maxContinuations := s.maxApprovalContinuations
	if maxContinuations <= 0 {
		maxContinuations = s.limits.MaxApprovalContinuations
	}
	if maxContinuations <= 0 {
		maxContinuations = DefaultLimits().MaxApprovalContinuations
	}

	if !approve {
		// On Reject: do NOT call executor.
		if rec.ContinuationDepth < maxContinuations {
			feedback := fmt.Sprintf("[System: User REJECTED tool execution for %q (approval id: %s). The operation was cancelled. Do NOT retry this operation or attempt to use equivalent tools to circumvent the user's rejection without explicit instructions from the user.]", rec.ToolName, rec.ID)
			s.triggerContinuationTurn(rec.ConversationID, feedback, rec.ContinuationDepth+1)
		}
		return nil
	}

	// On Approve: status is currently 'executing'. Execute the underlying action.
	var (
		res        any
		execErr    error
		guardedCtx = engine.WithFileGuard(ctx, s.CheckTrustedFile)
	)

	if memItem.exec != nil {
		res, execErr = memItem.exec(ctx)
	} else if s.workflow != nil && rec.ToolName == "workflow_run_node" {
		if spec, ok := specByType(s.workflow.Specs(ctx), rec.NodeType); ok {
			var inMap map[string]any
			if json.Unmarshal([]byte(rec.InputJSON), &inMap) == nil {
				if hasRedactedSecretParam(spec, inMap) {
					execErr = fmt.Errorf("approval secret parameter was redacted on save; please re-submit the request with the credential")
				} else {
					defer s.scrubSecretParams(context.WithoutCancel(ctx), spec, inMap)
				}
			}
		}
		if execErr == nil {
			res, execErr = s.workflow.RunNode(guardedCtx, rec.NodeType, json.RawMessage(rec.InputJSON))
		}
	} else if s.workflow != nil && rec.ToolName == "workflow_run_graph" {
		var g engine.Graph
		if err := json.Unmarshal([]byte(rec.InputJSON), &g); err != nil {
			execErr = fmt.Errorf("invalid graph JSON: %w", err)
		} else {
			specs := s.workflow.Specs(ctx)
			if graphHasRedactedSecret(specs, g) {
				execErr = fmt.Errorf("approval workflow graph contains a redacted secret parameter; please re-submit the request with the credential")
			} else {
				defer s.scrubGraphSecretParams(context.WithoutCancel(ctx), specs, g)
				res, execErr = s.workflow.RunGraph(guardedCtx, g)
			}
		}
	} else if s.binaries != nil && rec.ToolName == "binaries_download" {
		var in binaryIDToolInput
		if err := json.Unmarshal([]byte(rec.InputJSON), &in); err != nil {
			execErr = fmt.Errorf("invalid binary input: %w", err)
		} else {
			res, execErr = s.binaries.Download(ctx, domainbinaries.BinaryID(in.ID))
		}
	} else if rec.ToolName == "workspace_delete_file" {
		var in deleteFileToolInput
		if err := json.Unmarshal([]byte(rec.InputJSON), &in); err != nil {
			execErr = fmt.Errorf("invalid delete input: %w", err)
		} else {
			res, execErr = s.executeWorkspaceDelete(in.Path)
		}
	} else if rec.ToolName == "workspace_move_file" {
		var in moveFileToolInput
		if err := json.Unmarshal([]byte(rec.InputJSON), &in); err != nil {
			execErr = fmt.Errorf("invalid move input: %w", err)
		} else {
			res, execErr = s.executeWorkspaceMove(in)
		}
	} else if s.media != nil && rec.ToolName == "media_delete" {
		var in mediaDeleteToolInput
		if err := json.Unmarshal([]byte(rec.InputJSON), &in); err != nil {
			execErr = fmt.Errorf("invalid media delete input: %w", err)
		} else if err := s.media.Delete(guardedCtx, strings.TrimSpace(in.ID), in.DeleteFile); err != nil {
			execErr = err
		} else {
			res = map[string]any{"ok": true, "deleted_id": strings.TrimSpace(in.ID), "delete_file": in.DeleteFile}
		}
	} else if studioRes, handled, studioErr := s.executeApprovedStudioTool(guardedCtx, rec.ToolName, rec.InputJSON); handled {
		res, execErr = studioRes, studioErr
	} else if editorRes, handled, editorErr := s.executeApprovedEditorTool(guardedCtx, rec.ToolName, rec.InputJSON); handled {
		res, execErr = editorRes, editorErr
	} else if rec.ToolName == "ui_trigger_run" {
		var in struct {
			Feature string `json:"feature"`
			Route   string `json:"route"`
		}
		if err := json.Unmarshal([]byte(rec.InputJSON), &in); err != nil {
			execErr = fmt.Errorf("invalid ui_trigger_run input: %w", err)
		} else {
			res, execErr = s.executeUITriggerRun(ctx, in.Feature, in.Route)
		}
	} else {
		execErr = fmt.Errorf("no executor available for approved action %s", rec.ToolName)
	}

	if execErr != nil {
		// Update status executing -> failed
		if _, uerr := s.approvalRepo.UpdateApprovalStatus(ctx, id, contracts.ApprovalStatusExecuting, contracts.ApprovalStatusFailed, decisionStr, "", execErr.Error()); uerr != nil {
			s.log.ErrorContext(ctx, "agent: failed to mark failed approval status", "id", id, "error", uerr)
		}
		s.emitApprovals()

		if rec.ContinuationDepth < maxContinuations {
			feedback := fmt.Sprintf("[System: User approved tool execution for %q (approval id: %s), but execution failed: %v]", rec.ToolName, rec.ID, execErr)
			s.triggerContinuationTurn(rec.ConversationID, feedback, rec.ContinuationDepth+1)
		}

		var ae *apperr.Error
		if errors.As(execErr, &ae) {
			return ae
		}
		return apperr.Wrap(apperr.CodeUnavailable, "approved action failed", execErr)
	}

	// Execution succeeded: update executing -> approved
	resBytes, mErr := json.Marshal(res)
	if mErr != nil {
		s.log.ErrorContext(ctx, "agent: failed to marshal approved action result", "id", id, "error", mErr)
		resBytes = []byte("{}")
	}
	resJSON := string(resBytes)
	if _, uerr := s.approvalRepo.UpdateApprovalStatus(ctx, id, contracts.ApprovalStatusExecuting, contracts.ApprovalStatusApproved, decisionStr, resJSON, ""); uerr != nil {
		s.log.ErrorContext(ctx, "agent: failed to mark approved status", "id", id, "error", uerr)
	}
	s.emitApprovals()

	if rec.ContinuationDepth < maxContinuations {
		feedback := fmt.Sprintf("[System: User approved tool execution for %q (approval id: %s). Result:\n%s]", rec.ToolName, rec.ID, resJSON)
		s.triggerContinuationTurn(rec.ConversationID, feedback, rec.ContinuationDepth+1)
	} else {
		s.log.WarnContext(ctx, "agent: approval continuation depth limit reached; skipping automatic continuation",
			"id", rec.ID, "tool", rec.ToolName, "depth", rec.ContinuationDepth, "max", maxContinuations)
	}

	return nil
}

func (s *Service) executeApprovedStudioTool(guardedCtx context.Context, toolName, inputJSON string) (any, bool, error) {
	if s.studio == nil {
		return nil, false, nil
	}
	switch toolName {
	case "studio_episode_run_stage":
		var p contracts.StudioEpisodeRunStagePayload
		if err := json.Unmarshal([]byte(inputJSON), &p); err != nil {
			return nil, true, fmt.Errorf("invalid studio stage input: %w", err)
		}
		if phase := studioCheckpointPhaseForStage(string(p.Stage)); phase != "" {
			s.markStudioPhaseApproved(p.EpisodeID, phase)
		}
		p.Approved = true
		res, err := s.studio.RunStage(guardedCtx, p)
		if err != nil {
			return nil, true, err
		}
		return s.projectRunStageForMCP(res), true, nil
	case "studio_queue_enqueue":
		p2, ok := s.studio.(StudioPhase2Manager)
		if !ok {
			return nil, true, fmt.Errorf("studio phase 2 queue unavailable")
		}
		var p contracts.StudioQueueEnqueuePayload
		if err := json.Unmarshal([]byte(inputJSON), &p); err != nil {
			return nil, true, fmt.Errorf("invalid studio queue input: %w", err)
		}
		if phase := studioCheckpointPhaseForStage(p.Stage); phase != "" {
			s.markStudioPhaseApproved(p.EpisodeID, phase)
		}
		p.Approved = true
		res, err := p2.EnqueueBatch(guardedCtx, p)
		return res, true, err
	case "studio_mask_edit":
		ext, ok := s.studio.(StudioExtendedManager)
		if !ok {
			return nil, true, fmt.Errorf("studio mask edit unavailable")
		}
		var p contracts.StudioMaskEditPayload
		if err := json.Unmarshal([]byte(inputJSON), &p); err != nil {
			return nil, true, fmt.Errorf("invalid studio mask edit input: %w", err)
		}
		p.Approved = true
		res, err := ext.ApplyMaskEdit(guardedCtx, p)
		return res, true, err
	case "studio_project_update":
		ext, ok := s.studio.(StudioExtendedManager)
		if !ok {
			return nil, true, fmt.Errorf("studio project update unavailable")
		}
		var p contracts.StudioProjectUpdatePayload
		if err := json.Unmarshal([]byte(inputJSON), &p); err != nil {
			return nil, true, fmt.Errorf("invalid studio project update input: %w", err)
		}
		res, err := ext.UpdateProject(guardedCtx, p)
		return res, true, err
	case "studio_project_delete":
		ext, ok := s.studio.(StudioExtendedManager)
		if !ok {
			return nil, true, fmt.Errorf("studio project delete unavailable")
		}
		var p contracts.StudioProjectDeletePayload
		if err := json.Unmarshal([]byte(inputJSON), &p); err != nil {
			return nil, true, fmt.Errorf("invalid studio project delete input: %w", err)
		}
		if err := ext.DeleteProject(guardedCtx, p); err != nil {
			return nil, true, err
		}
		return map[string]any{"ok": true, "deleted_id": p.ID}, true, nil
	case "studio_asset_upsert":
		var p contracts.StudioAssetUpsertPayload
		if err := json.Unmarshal([]byte(inputJSON), &p); err != nil {
			return nil, true, fmt.Errorf("invalid studio asset upsert input: %w", err)
		}
		res, err := s.studio.UpsertAsset(guardedCtx, p)
		return res, true, err
	case "studio_shot_upsert":
		var p contracts.StudioShotUpsertPayload
		if err := json.Unmarshal([]byte(inputJSON), &p); err != nil {
			return nil, true, fmt.Errorf("invalid studio shot upsert input: %w", err)
		}
		res, err := s.studio.UpsertShot(guardedCtx, p)
		return res, true, err
	case "studio_pricing_upsert":
		ext, ok := s.studio.(StudioExtendedManager)
		if !ok {
			return nil, true, fmt.Errorf("studio pricing upsert unavailable")
		}
		var p contracts.StudioPricingUpsertPayload
		if err := json.Unmarshal([]byte(inputJSON), &p); err != nil {
			return nil, true, fmt.Errorf("invalid studio pricing upsert input: %w", err)
		}
		res, err := ext.UpsertPricing(guardedCtx, p)
		return res, true, err
	case "studio_queue_control":
		p2, ok := s.studio.(StudioPhase2Manager)
		if !ok {
			return nil, true, fmt.Errorf("studio queue control unavailable")
		}
		var p contracts.StudioQueueControlPayload
		if err := json.Unmarshal([]byte(inputJSON), &p); err != nil {
			return nil, true, fmt.Errorf("invalid studio queue control input: %w", err)
		}
		p.Approved = true
		res, err := p2.ControlQueue(guardedCtx, p)
		return res, true, err
	case "studio_qc_review":
		p2, ok := s.studio.(StudioPhase2Manager)
		if !ok {
			return nil, true, fmt.Errorf("studio QC review unavailable")
		}
		var p contracts.StudioQCReviewPayload
		if err := json.Unmarshal([]byte(inputJSON), &p); err != nil {
			return nil, true, fmt.Errorf("invalid studio QC review input: %w", err)
		}
		p.Approved = true
		res, err := p2.RunQCReview(guardedCtx, p)
		return res, true, err
	case "studio_project_create":
		var p contracts.StudioProjectCreatePayload
		if err := json.Unmarshal([]byte(inputJSON), &p); err != nil {
			return nil, true, fmt.Errorf("invalid studio project create input: %w", err)
		}
		res, err := s.studio.CreateProject(guardedCtx, p)
		if err != nil {
			return nil, true, err
		}
		return s.projectProjectForMCP(res, nil), true, nil
	case "studio_shots_batch_upsert":
		t123, ok := s.studio.(StudioTier123Manager)
		if !ok {
			return nil, true, fmt.Errorf("studio batch shot upsert unavailable")
		}
		var p contracts.StudioShotsBatchUpsertPayload
		if err := json.Unmarshal([]byte(inputJSON), &p); err != nil {
			return nil, true, fmt.Errorf("invalid studio batch shot upsert input: %w", err)
		}
		_, _, needsBeforeSnapshot := collectBatchTargetRefs(p)
		var preExistingIDs map[string]bool
		if needsBeforeSnapshot {
			preExistingIDs = s.snapshotEpisodeShotIDs(guardedCtx, p.EpisodeID)
		}
		res, err := t123.BatchUpsertShots(guardedCtx, p)
		if err != nil {
			return nil, true, err
		}
		s.invalidateStudioPhaseApprovals(p.EpisodeID)
		return s.projectBatchUpsertPayloadResult(p, res, preExistingIDs, needsBeforeSnapshot, nil), true, nil
	case "studio_asset_merge":
		t123, ok := s.studio.(StudioTier123Manager)
		if !ok {
			return nil, true, fmt.Errorf("studio asset merge unavailable")
		}
		var p contracts.StudioAssetMergePayload
		if err := json.Unmarshal([]byte(inputJSON), &p); err != nil {
			return nil, true, fmt.Errorf("invalid studio asset merge input: %w", err)
		}
		res, err := t123.MergeAssets(guardedCtx, p)
		return res, true, err
	default:
		return nil, false, nil
	}
}

func (s *Service) executeWorkspaceDelete(rawPath string) (map[string]any, error) {
	target, err := s.policy.ValidateDelete(rawPath)
	if err != nil {
		return nil, err
	}
	info, err := os.Stat(target)
	if err != nil {
		return nil, err
	}
	if info.IsDir() {
		return nil, fmt.Errorf("deleting folders is not allowed")
	}
	if err := os.Remove(target); err != nil {
		return nil, err
	}
	return map[string]any{"ok": true, "deleted": target}, nil
}

func (s *Service) executeWorkspaceMove(in moveFileToolInput) (map[string]any, error) {
	src, dst, err := s.policy.ValidateMove(in.Source, in.Destination)
	if err != nil {
		return nil, err
	}
	st, err := os.Stat(src)
	if err != nil {
		return nil, err
	}
	if st.IsDir() {
		return nil, fmt.Errorf("moving whole folders is not supported; move the files inside it")
	}
	if _, err := os.Stat(dst); err == nil && !in.Overwrite {
		return nil, fmt.Errorf("destination %q already exists (set overwrite=true to replace it)", dst)
	}
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return nil, err
	}
	if err := os.Rename(src, dst); err != nil {
		return nil, err
	}
	return map[string]any{"ok": true, "source": src, "destination": dst}, nil
}

func hasRedactedSecretParam(spec engine.Spec, input map[string]any) bool {
	for _, p := range spec.Params {
		if !p.Secret {
			continue
		}
		if v, _ := input[p.Name].(string); strings.TrimSpace(v) == "[REDACTED]" {
			return true
		}
	}
	return false
}

func graphHasRedactedSecret(specs []engine.Spec, g engine.Graph) bool {
	for _, n := range g.Nodes {
		spec, ok := specByType(specs, n.Type)
		if !ok || len(n.Params) == 0 {
			continue
		}
		var inMap map[string]any
		if json.Unmarshal(n.Params, &inMap) == nil && hasRedactedSecretParam(spec, inMap) {
			return true
		}
	}
	return false
}

func (s *Service) scrubGraphSecretParams(ctx context.Context, specs []engine.Spec, g engine.Graph) {
	for _, n := range g.Nodes {
		spec, ok := specByType(specs, n.Type)
		if !ok || len(n.Params) == 0 {
			continue
		}
		var inMap map[string]any
		if json.Unmarshal(n.Params, &inMap) == nil {
			s.scrubSecretParams(ctx, spec, inMap)
		}
	}
}

// RecoverAmbiguousApprovals transitions any executing approvals left in limbo to 'ambiguous'.
func (s *Service) RecoverAmbiguousApprovals(ctx context.Context) error {
	if s.approvalRepo != nil {
		return s.approvalRepo.RecoverAmbiguousApprovals(ctx)
	}
	return nil
}

func (s *Service) emitApprovals() {
	if s.onApprovalsChanged != nil {
		s.onApprovalsChanged(s.ListApprovals())
	}
}

// Reject pending records from the departing provider before discarding local callbacks.
func (s *Service) clearSessionApprovals(id domainagent.ProviderID) bool {
	if s.approvalRepo != nil {
		s.approvals.mu.Lock()
		var ids []string
		for key, item := range s.approvals.items {
			if item.providerID == id {
				ids = append(ids, key)
			}
		}
		s.approvals.mu.Unlock()
		for _, key := range ids {
			if _, err := s.approvalRepo.UpdateApprovalStatus(context.Background(), key, contracts.ApprovalStatusPending, contracts.ApprovalStatusRejected, "disconnect", "", ""); err != nil {
				s.log.Error("agent: failed to dismiss session approval", "id", key, "error", err)
			}
		}
	}
	s.clearStudioPhaseApprovals()
	return s.approvals.clearProvider(id)
}
