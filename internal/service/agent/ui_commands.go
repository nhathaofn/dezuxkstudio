package agent

import (
	"context"
	"strings"
	"time"

	"app/internal/contracts"

	"github.com/google/uuid"
)

const defaultUICommandTimeout = 6 * time.Second

// DispatchUICommand publishes a structured UI command to active desktop/browser clients and waits
// briefly for an ack. Inside a subagent or when no listener responds, it returns applied=false
// without failing the underlying backend work.
func (s *Service) DispatchUICommand(ctx context.Context, cmd contracts.AgentUICommandEvent) (contracts.AgentUICommandAckPayload, bool) {
	if _, isSub := subagentFromContext(ctx); isSub {
		return contracts.AgentUICommandAckPayload{
			OK:    false,
			Error: "UI commands cannot be executed inside a subagent; report the suggested navigation to the root agent.",
		}, false
	}
	if s.onUICommand == nil {
		return contracts.AgentUICommandAckPayload{
			OK:    false,
			Error: "no active UI command dispatcher",
		}, false
	}

	reqID := strings.TrimSpace(cmd.RequestID)
	if reqID == "" {
		reqID = "uicmd_" + uuid.NewString()
		cmd.RequestID = reqID
	}

	ch := make(chan contracts.AgentUICommandAckPayload, 1)
	s.uiCmdMu.Lock()
	if s.pendingUICmds == nil {
		s.pendingUICmds = make(map[string]chan contracts.AgentUICommandAckPayload)
	}
	s.pendingUICmds[reqID] = ch
	s.uiCmdMu.Unlock()

	defer func() {
		s.uiCmdMu.Lock()
		delete(s.pendingUICmds, reqID)
		s.uiCmdMu.Unlock()
	}()

	s.onUICommand(cmd)

	timeout := s.uiCmdTimeout
	if timeout <= 0 {
		timeout = defaultUICommandTimeout
	}
	timer := time.NewTimer(timeout)
	defer timer.Stop()

	select {
	case ack := <-ch:
		return ack, true
	case <-timer.C:
		return contracts.AgentUICommandAckPayload{
			RequestID: reqID,
			OK:        false,
			Error:     "no UI client acknowledged the command before timeout (headless mode or window inactive)",
		}, false
	case <-ctx.Done():
		return contracts.AgentUICommandAckPayload{
			RequestID: reqID,
			OK:        false,
			Error:     ctx.Err().Error(),
		}, false
	}
}

// AckUICommand delivers a frontend acknowledgement to the waiting DispatchUICommand call.
func (s *Service) AckUICommand(ack contracts.AgentUICommandAckPayload) {
	reqID := strings.TrimSpace(ack.RequestID)
	if reqID == "" {
		return
	}
	s.uiCmdMu.Lock()
	ch := s.pendingUICmds[reqID]
	s.uiCmdMu.Unlock()
	if ch == nil {
		return
	}
	select {
	case ch <- ack:
	default:
	}
}
