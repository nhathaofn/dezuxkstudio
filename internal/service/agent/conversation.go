package agent

// Conversations: the active conversation, stored history and per-provider CLI session ids.

import (
	"context"
	"strings"
	"time"

	"app/internal/apperr"
	domainagent "app/internal/domain/agent"

	"github.com/google/uuid"
)

// CurrentConversationID returns the current chat ("" for a new chat without messages).
func (s *Service) CurrentConversationID() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.conversationID
}

// EnsureActiveConversation returns the active conversation ID, or creates and activates a persisted
// conversation for providerID if none is active yet.
func (s *Service) EnsureActiveConversation(ctx context.Context, providerID domainagent.ProviderID, title string) (string, error) {
	s.mu.Lock()
	if s.conversationID != "" {
		id := s.conversationID
		s.mu.Unlock()
		return id, nil
	}
	id := uuid.NewString()
	now := time.Now().UnixMilli()
	if title == "" {
		title = "Session"
	}
	s.conversationID = id
	if providerID != "" {
		s.conversationProvider = providerID
	}
	s.mu.Unlock()

	if err := s.repo.SaveConversation(ctx, domainagent.Conversation{
		ID:         id,
		ProviderID: providerID,
		Title:      title,
		CreatedAt:  now,
		UpdatedAt:  now,
	}); err != nil {
		return "", err
	}
	return id, nil
}

// NewConversation starts a new chat. Earlier chats stay in history (ListConversations).
func (s *Service) NewConversation(_ context.Context) error {
	return s.switchConversation("", "")
}

// switchConversation makes id the current chat ("" = a new one) and resets the provider sessions, so the
// next turn resumes that chat's own provider session or starts fresh.
func (s *Service) switchConversation(id string, convProvider domainagent.ProviderID) error {
	s.mu.Lock()
	if s.turn != nil {
		s.mu.Unlock()
		return userError(apperr.CodeConflict, msgClearWhileBusy, "cannot switch chats while the agent is busy", nil)
	}
	s.conversationID = id
	s.conversationProvider = convProvider
	s.activeSessionID = ""
	s.activeSessionPromptHash = ""
	s.sessionPrimed = false
	clear(s.cliSessions)
	clear(s.cliSessionPromptHashes)
	clear(s.sentScreen)
	s.mu.Unlock()
	s.approvals.clear()
	s.clearStudioPhaseApprovals()
	s.emitApprovals()
	return nil
}

// resetConversationOnProviderChangeLocked starts a fresh conversation when connecting a different provider
// from the one that owns the active chat. Caller holds s.mu.
func (s *Service) resetConversationOnProviderChangeLocked(id domainagent.ProviderID) {
	if s.conversationID == "" || s.conversationProvider == "" || s.conversationProvider == id {
		return
	}
	s.conversationID = ""
	s.conversationProvider = ""
	s.sessionPrimed = false
	clear(s.cliSessions)
	clear(s.cliSessionPromptHashes)
	clear(s.sentScreen)
}

func conversationProviderFromMessages(msgs []domainagent.ChatMessage) domainagent.ProviderID {
	for i := len(msgs) - 1; i >= 0; i-- {
		if msgs[i].ProviderID != "" {
			return msgs[i].ProviderID
		}
	}
	return ""
}

// History returns the current chat's messages (empty for a new chat) and its ID.
func (s *Service) History(ctx context.Context) (string, []domainagent.ChatMessage, error) {
	s.mu.Lock()
	id := s.conversationID
	s.mu.Unlock()
	if id == "" {
		return "", nil, nil
	}
	msgs, err := s.repo.ListConversationMessages(ctx, id, s.limits.HistoryLimit)
	return id, msgs, err
}

// ListConversations returns earlier chats, most recent first.
func (s *Service) ListConversations(ctx context.Context) ([]domainagent.Conversation, error) {
	return s.repo.ListConversations(ctx, s.limits.HistoryLimit)
}

// OpenConversation makes an earlier chat current so the user can read and continue it.
func (s *Service) OpenConversation(ctx context.Context, id string) (string, []domainagent.ChatMessage, error) {
	id = strings.TrimSpace(id)
	msgs, err := s.repo.ListConversationMessages(ctx, id, s.limits.HistoryLimit)
	if err != nil {
		return "", nil, err
	}
	if len(msgs) == 0 {
		return "", nil, userError(apperr.CodeNotFound, msgConversationGone, "conversation not found", nil)
	}
	savedSessions, sessErr := s.repo.GetConversationSessions(ctx, id)
	if sessErr != nil && s.log != nil {
		s.log.Warn("agent: failed to load conversation sessions", "conversation_id", id, "error", sessErr)
	}
	if err := s.switchConversation(id, conversationProviderFromMessages(msgs)); err != nil {
		return "", nil, err
	}
	s.restoreCLISessions(id, savedSessions)
	return id, msgs, nil
}

// DeleteConversation removes a chat; deleting the current one starts a new chat first, so no turn can
// start in (or be running in) the chat being deleted.
func (s *Service) DeleteConversation(ctx context.Context, id string) error {
	s.mu.Lock()
	current := s.conversationID == id
	s.mu.Unlock()
	if current {
		if err := s.switchConversation("", ""); err != nil {
			return err
		}
	}
	return s.repo.DeleteConversation(ctx, id)
}

// Display bounds for values derived from free text.
const (
	maxConversationTitle = 80 // runes of the first message used as the chat title
	maxVersionLen        = 64 // bytes of a CLI --version line
)

// conversationTitle shortens a chat's first message into its title.
func conversationTitle(prompt string) string {
	title := strings.Join(strings.Fields(prompt), " ")
	if r := []rune(title); len(r) > maxConversationTitle {
		title = string(r[:maxConversationTitle]) + "…"
	}
	return title
}

func cliSessionKey(id domainagent.ProviderID, sessionID string) string {
	if sessionID == "" {
		return ""
	}
	return "cli:" + string(id) + ":" + sessionID
}

func (s *Service) cliSessionFor(id domainagent.ProviderID) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.cliSessions[id]
}

func (s *Service) cliSessionPromptHashFor(id domainagent.ProviderID) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.cliSessionPromptHashes[id]
}

func (s *Service) setCLISessionPromptHash(id domainagent.ProviderID, hash string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if hash == "" {
		delete(s.cliSessionPromptHashes, id)
	} else {
		s.cliSessionPromptHashes[id] = hash
	}
}

func (s *Service) restoreCLISessions(conversationID string, sessions map[domainagent.ProviderID]string) {
	if conversationID == "" || len(sessions) == 0 {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.conversationID != conversationID {
		return
	}
	for provID, sessID := range sessions {
		if provID != "" && sessID != "" {
			s.cliSessions[provID] = sessID
		}
	}
}

func (s *Service) setCLISession(id domainagent.ProviderID, sessionID string) {
	s.mu.Lock()
	convID := s.conversationID
	if sessionID == "" {
		delete(s.cliSessions, id)
		delete(s.cliSessionPromptHashes, id)
	} else {
		s.cliSessions[id] = sessionID
	}
	s.mu.Unlock()

	if convID != "" && s.repo != nil {
		timeout := s.limits.CLISessionPersistTimeout
		if timeout <= 0 {
			timeout = 3 * time.Second
		}
		ctx, cancel := context.WithTimeout(context.Background(), timeout)
		defer cancel()
		if err := s.repo.SetConversationSession(ctx, convID, id, sessionID); err != nil && s.log != nil {
			s.log.Warn("agent: failed to persist conversation session", "conversation_id", convID, "provider", id, "error", err)
		}
	}
}
