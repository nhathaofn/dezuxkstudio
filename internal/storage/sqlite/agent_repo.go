package sqlite

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"app/internal/domain/agent"
)

// defaultConversationListLimit bounds ListConversations when callers pass limit <= 0
// so sidebar conversation lists stay bounded without an explicit page size.
const defaultConversationListLimit = 100

// AgentRepository implements agent.Repository using SQLite.
type AgentRepository struct{ db *DB }

var _ agent.Repository = (*AgentRepository)(nil)

// NewAgentRepository creates a new AgentRepository.
func NewAgentRepository(db *DB) *AgentRepository {
	return &AgentRepository{db: db}
}

// GetCustomPath returns the custom executable path configured for id, or an empty string if unset.
func (r *AgentRepository) GetCustomPath(ctx context.Context, id agent.ProviderID) (string, error) {
	var p string
	err := r.db.read().QueryRowContext(ctx, "SELECT custom_path FROM agent_providers WHERE id = ?", string(id)).Scan(&p)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("sqlite: get agent custom path for %s: %w", id, err)
	}
	return p, nil
}

// GetAllCustomPaths returns custom paths for all configured agent providers.
func (r *AgentRepository) GetAllCustomPaths(ctx context.Context) (map[agent.ProviderID]string, error) {
	rows, err := r.db.read().QueryContext(ctx, "SELECT id, custom_path FROM agent_providers")
	if err != nil {
		return nil, fmt.Errorf("sqlite: get all agent custom paths: %w", err)
	}
	defer rows.Close()

	res := make(map[agent.ProviderID]string)
	for rows.Next() {
		var id, p string
		if err := rows.Scan(&id, &p); err != nil {
			return nil, fmt.Errorf("sqlite: scan agent provider: %w", err)
		}
		res[agent.ProviderID(id)] = p
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("sqlite: iterate agent providers: %w", err)
	}
	return res, nil
}

// SetCustomPath saves or clears the custom path for an agent provider.
func (r *AgentRepository) SetCustomPath(ctx context.Context, id agent.ProviderID, customPath string) error {
	_, err := r.db.sql.ExecContext(ctx, `
		INSERT INTO agent_providers (id, custom_path, updated_at) VALUES (?, ?, CURRENT_TIMESTAMP)
		ON CONFLICT(id) DO UPDATE SET custom_path = excluded.custom_path, updated_at = CURRENT_TIMESTAMP;`,
		string(id), customPath)
	if err != nil {
		return fmt.Errorf("sqlite: set agent custom path for %s: %w", id, err)
	}
	return nil
}

type chatMessageMetadata struct {
	Subagents []agent.SubagentInvocation `json:"subagents,omitempty"`
}

func encodeChatMetadata(msg agent.ChatMessage) string {
	if len(msg.Subagents) == 0 {
		return ""
	}
	b, err := json.Marshal(chatMessageMetadata{Subagents: msg.Subagents})
	if err != nil {
		return ""
	}
	return string(b)
}

func decodeChatMetadata(raw string, msg *agent.ChatMessage) {
	if raw == "" {
		return
	}
	var meta chatMessageMetadata
	if json.Unmarshal([]byte(raw), &meta) == nil {
		msg.Subagents = meta.Subagents
	}
}

// AppendChatMessage persists a single chat message in DezuxkStudio's isolated history.
func (r *AgentRepository) AppendChatMessage(ctx context.Context, msg agent.ChatMessage) error {
	meta := encodeChatMetadata(msg)
	_, err := r.db.sql.ExecContext(ctx, `
		INSERT INTO agent_chat_messages (id, provider_id, role, text, thought, tool, created_at, conversation_id, metadata)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET
			text = excluded.text,
			thought = excluded.thought,
			tool = excluded.tool,
			role = excluded.role,
			metadata = excluded.metadata;`,
		msg.ID, string(msg.ProviderID), msg.Role, msg.Text, msg.Thought, msg.Tool, msg.CreatedAt, msg.ConversationID, meta)
	if err != nil {
		return fmt.Errorf("sqlite: append agent chat message: %w", err)
	}
	return nil
}

// RedactChatMessages implements agent.Repository.
func (r *AgentRepository) RedactChatMessages(ctx context.Context, secret, replacement string) error {
	if secret == "" {
		return nil
	}
	// Keep related fields consistent if an update fails. JSON snapshots may
	// contain an escaped representation of the same secret.
	encoded, _ := json.Marshal(secret)
	masked, _ := json.Marshal(replacement)
	return r.db.inTx(ctx, func(tx *sql.Tx) error {
		for _, stmt := range []string{
			`UPDATE agent_chat_messages SET text=replace(text,?1,?2), thought=replace(thought,?1,?2), tool=replace(tool,?1,?2), metadata=replace(metadata,?1,?2)
 WHERE instr(text,?1)>0 OR instr(thought,?1)>0 OR instr(tool,?1)>0 OR instr(metadata,?1)>0`,
			`UPDATE agent_conversations SET title=replace(title,?1,?2) WHERE instr(title,?1)>0`,
			`UPDATE agent_approvals SET input_json=replace(input_json,?1,?2),result_json=replace(result_json,?1,?2),error_text=replace(error_text,?1,?2)
 WHERE instr(input_json,?1)>0 OR instr(result_json,?1)>0 OR instr(error_text,?1)>0`,
		} {
			for _, pair := range [][2]string{{string(encoded[1 : len(encoded)-1]), string(masked[1 : len(masked)-1])}, {secret, replacement}} {
				if _, err := tx.ExecContext(ctx, stmt, pair[0], pair[1]); err != nil {
					return fmt.Errorf("sqlite: redact agent history: %w", err)
				}
				if pair[0] == secret {
					break
				}
			}
		}
		return nil
	})
}

// SaveConversation creates a conversation or refreshes its provider and updated_at.
func (r *AgentRepository) SaveConversation(ctx context.Context, c agent.Conversation) error {
	_, err := r.db.sql.ExecContext(ctx, `
		INSERT INTO agent_conversations (id, title, provider_id, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET
			title = CASE WHEN agent_conversations.title = '' THEN excluded.title ELSE agent_conversations.title END,
			provider_id = excluded.provider_id,
			updated_at = excluded.updated_at;`,
		c.ID, c.Title, string(c.ProviderID), c.CreatedAt, c.UpdatedAt)
	if err != nil {
		return fmt.Errorf("sqlite: save agent conversation: %w", err)
	}
	return nil
}

// ListConversations returns conversations, most recently active first.
func (r *AgentRepository) ListConversations(ctx context.Context, limit int) ([]agent.Conversation, error) {
	if limit <= 0 {
		limit = defaultConversationListLimit
	}
	rows, err := r.db.read().QueryContext(ctx, `
		SELECT c.id, c.title, c.provider_id, c.created_at, c.updated_at,
		       (SELECT COUNT(*) FROM agent_chat_messages m WHERE m.conversation_id = c.id)
		FROM agent_conversations c
		ORDER BY c.updated_at DESC, c.id DESC
		LIMIT ?;`, limit)
	if err != nil {
		return nil, fmt.Errorf("sqlite: list agent conversations: %w", err)
	}
	defer rows.Close()
	var out []agent.Conversation
	for rows.Next() {
		var c agent.Conversation
		var pid string
		if err := rows.Scan(&c.ID, &c.Title, &pid, &c.CreatedAt, &c.UpdatedAt, &c.MessageCount); err != nil {
			return nil, fmt.Errorf("sqlite: scan agent conversation: %w", err)
		}
		c.ProviderID = agent.ProviderID(pid)
		out = append(out, c)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("sqlite: iterate agent conversations: %w", err)
	}
	return out, nil
}

// ListConversationMessages returns messages of one conversation in chronological order.
// When limit > 0, only the newest limit messages are returned.
func (r *AgentRepository) ListConversationMessages(ctx context.Context, conversationID string, limit int) ([]agent.ChatMessage, error) {
	var (
		rows *sql.Rows
		err  error
	)
	if limit > 0 {
		rows, err = r.db.read().QueryContext(ctx, `
			SELECT id, provider_id, role, text, thought, tool, created_at, conversation_id, metadata
			FROM (
				SELECT id, provider_id, role, text, thought, tool, created_at, conversation_id, metadata
				FROM agent_chat_messages
				WHERE conversation_id = ?
				ORDER BY created_at DESC, id DESC
				LIMIT ?
			) sub
			ORDER BY created_at ASC, id ASC;`, conversationID, limit)
	} else {
		rows, err = r.db.read().QueryContext(ctx, `
			SELECT id, provider_id, role, text, thought, tool, created_at, conversation_id, metadata
			FROM agent_chat_messages
			WHERE conversation_id = ?
			ORDER BY created_at ASC, id ASC;`, conversationID)
	}
	if err != nil {
		return nil, fmt.Errorf("sqlite: list conversation messages: %w", err)
	}
	defer rows.Close()
	var out []agent.ChatMessage
	for rows.Next() {
		var m agent.ChatMessage
		var pid, meta string
		if err := rows.Scan(&m.ID, &pid, &m.Role, &m.Text, &m.Thought, &m.Tool, &m.CreatedAt, &m.ConversationID, &meta); err != nil {
			return nil, fmt.Errorf("sqlite: scan conversation message: %w", err)
		}
		m.ProviderID = agent.ProviderID(pid)
		decodeChatMetadata(meta, &m)
		out = append(out, m)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("sqlite: iterate conversation messages: %w", err)
	}
	return out, nil
}

// GetConversationSessions returns the saved provider CLI session/thread IDs for conversationID.
func (r *AgentRepository) GetConversationSessions(ctx context.Context, conversationID string) (map[agent.ProviderID]string, error) {
	rows, err := r.db.read().QueryContext(ctx, `
		SELECT provider_id, session_id
		FROM agent_conversation_sessions
		WHERE conversation_id = ?
	`, conversationID)
	if err != nil {
		return nil, fmt.Errorf("sqlite: get conversation sessions: %w", err)
	}
	defer rows.Close()

	sessions := make(map[agent.ProviderID]string)
	for rows.Next() {
		var prov, sess string
		if err := rows.Scan(&prov, &sess); err != nil {
			return nil, fmt.Errorf("sqlite: scan conversation session: %w", err)
		}
		if prov != "" && sess != "" {
			sessions[agent.ProviderID(prov)] = sess
		}
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("sqlite: get conversation sessions: %w", err)
	}
	return sessions, nil
}

// SetConversationSession persists (or clears when sessionID == "") the provider CLI session ID for conversationID.
func (r *AgentRepository) SetConversationSession(ctx context.Context, conversationID string, providerID agent.ProviderID, sessionID string) error {
	if conversationID == "" || providerID == "" {
		return nil
	}
	if sessionID == "" {
		if _, err := r.db.sql.ExecContext(ctx, `
			DELETE FROM agent_conversation_sessions
			WHERE conversation_id = ? AND provider_id = ?
		`, conversationID, string(providerID)); err != nil {
			return fmt.Errorf("sqlite: delete conversation session: %w", err)
		}
		return nil
	}
	now := time.Now().UTC().Format(time.RFC3339Nano)
	if _, err := r.db.sql.ExecContext(ctx, `
		INSERT INTO agent_conversation_sessions (conversation_id, provider_id, session_id, updated_at)
		VALUES (?, ?, ?, ?)
		ON CONFLICT(conversation_id, provider_id) DO UPDATE SET
			session_id = excluded.session_id,
			updated_at = excluded.updated_at
	`, conversationID, string(providerID), sessionID, now); err != nil {
		return fmt.Errorf("sqlite: upsert conversation session: %w", err)
	}
	return nil
}

// DeleteConversation removes a conversation and its messages.
func (r *AgentRepository) DeleteConversation(ctx context.Context, conversationID string) error {
	return r.db.inTx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `DELETE FROM agent_conversation_sessions WHERE conversation_id = ?`, conversationID); err != nil {
			return fmt.Errorf("sqlite: delete conversation sessions: %w", err)
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM agent_chat_messages WHERE conversation_id = ?`, conversationID); err != nil {
			return fmt.Errorf("sqlite: delete conversation messages: %w", err)
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM agent_conversations WHERE id = ?`, conversationID); err != nil {
			return fmt.Errorf("sqlite: delete conversation: %w", err)
		}
		return nil
	})
}

// ClearChatMessages removes all persisted DezuxkStudio agent chat messages.
func (r *AgentRepository) ClearChatMessages(ctx context.Context) error {
	if _, err := r.db.sql.ExecContext(ctx, `DELETE FROM agent_chat_messages`); err != nil {
		return fmt.Errorf("sqlite: clear agent chat messages: %w", err)
	}
	return nil
}

// ListAllowedDirs returns every user-authorized workspace directory sorted alphabetically.
func (r *AgentRepository) ListAllowedDirs(ctx context.Context) ([]string, error) {
	rows, err := r.db.read().QueryContext(ctx, `SELECT path FROM agent_allowed_dirs ORDER BY path ASC`)
	if err != nil {
		return nil, fmt.Errorf("sqlite: list agent allowed dirs: %w", err)
	}
	defer rows.Close()

	var dirs []string
	for rows.Next() {
		var p string
		if err := rows.Scan(&p); err != nil {
			return nil, fmt.Errorf("sqlite: scan agent allowed dir: %w", err)
		}
		dirs = append(dirs, p)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("sqlite: iterate agent allowed dirs: %w", err)
	}
	return dirs, nil
}

// AddAllowedDir grants agent workspace access to dir.
func (r *AgentRepository) AddAllowedDir(ctx context.Context, dir string) error {
	if _, err := r.db.sql.ExecContext(ctx, `
		INSERT OR IGNORE INTO agent_allowed_dirs (path) VALUES (?)`, dir); err != nil {
		return fmt.Errorf("sqlite: add agent allowed dir %q: %w", dir, err)
	}
	return nil
}

// RemoveAllowedDir revokes agent workspace access from dir.
func (r *AgentRepository) RemoveAllowedDir(ctx context.Context, dir string) error {
	if _, err := r.db.sql.ExecContext(ctx, `
		DELETE FROM agent_allowed_dirs WHERE path = ?`, dir); err != nil {
		return fmt.Errorf("sqlite: remove agent allowed dir %q: %w", dir, err)
	}
	return nil
}

// GetModelSelection returns the persisted model choice for a provider (empty when unset).
func (r *AgentRepository) GetModelSelection(ctx context.Context, id agent.ProviderID) (agent.ModelSelection, error) {
	var sel agent.ModelSelection
	err := r.db.read().QueryRowContext(ctx, "SELECT model, effort FROM agent_providers WHERE id = ?", string(id)).Scan(&sel.Model, &sel.Effort)
	if errors.Is(err, sql.ErrNoRows) {
		return agent.ModelSelection{}, nil
	}
	if err != nil {
		return agent.ModelSelection{}, fmt.Errorf("sqlite: get agent model for %s: %w", id, err)
	}
	return sel, nil
}

// SetModelSelection saves the model choice for a provider.
func (r *AgentRepository) SetModelSelection(ctx context.Context, id agent.ProviderID, sel agent.ModelSelection) error {
	_, err := r.db.sql.ExecContext(ctx, `
		INSERT INTO agent_providers (id, model, effort, updated_at) VALUES (?, ?, ?, CURRENT_TIMESTAMP)
		ON CONFLICT(id) DO UPDATE SET model = excluded.model, effort = excluded.effort, updated_at = CURRENT_TIMESTAMP;`,
		string(id), sel.Model, sel.Effort)
	if err != nil {
		return fmt.Errorf("sqlite: set agent model for %s: %w", id, err)
	}
	return nil
}

// rememberedConnectionKey is the user_settings row holding the provider left connected.
const rememberedConnectionKey = "agent.connected_provider"

// RememberedConnection implements agent.Repository.
func (r *AgentRepository) RememberedConnection(ctx context.Context) (agent.ProviderID, error) {
	var v string
	err := r.db.read().QueryRowContext(ctx, "SELECT value FROM user_settings WHERE key = ?", rememberedConnectionKey).Scan(&v)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("sqlite: get remembered agent connection: %w", err)
	}
	return agent.ProviderID(v), nil
}

// SetRememberedConnection implements agent.Repository ("" forgets it).
func (r *AgentRepository) SetRememberedConnection(ctx context.Context, id agent.ProviderID) error {
	var err error
	if id == "" {
		_, err = r.db.sql.ExecContext(ctx, "DELETE FROM user_settings WHERE key = ?", rememberedConnectionKey)
	} else {
		_, err = r.db.sql.ExecContext(ctx, `
			INSERT INTO user_settings (key, value, updated_at) VALUES (?, ?, CURRENT_TIMESTAMP)
			ON CONFLICT(key) DO UPDATE SET value = excluded.value, updated_at = CURRENT_TIMESTAMP;`,
			rememberedConnectionKey, string(id))
	}
	if err != nil {
		return fmt.Errorf("sqlite: set remembered agent connection: %w", err)
	}
	return nil
}

// AgentApproval aliases agent.ApprovalRecord for persistence in agent_approvals.
type AgentApproval = agent.ApprovalRecord

var _ agent.ApprovalRepository = (*AgentRepository)(nil)

// InsertApproval persists an approval request record into agent_approvals table.
func (r *AgentRepository) InsertApproval(ctx context.Context, app *AgentApproval) error {
	if app == nil {
		return fmt.Errorf("sqlite: cannot insert nil approval")
	}
	now := time.Now().UnixMilli()
	if app.CreatedAt == 0 {
		app.CreatedAt = now
	}
	if app.UpdatedAt == 0 {
		app.UpdatedAt = now
	}
	_, err := r.db.sql.ExecContext(ctx, `
		INSERT INTO agent_approvals (
			id, conversation_id, tool_name, node_type, input_json, input_hash,
			status, decision, result_json, error_text, continuation_depth,
			created_at, updated_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET
			status = excluded.status,
			decision = excluded.decision,
			result_json = excluded.result_json,
			error_text = excluded.error_text,
			updated_at = excluded.updated_at;`,
		app.ID, app.ConversationID, app.ToolName, app.NodeType, app.InputJSON, app.InputHash,
		app.Status, app.Decision, app.ResultJSON, app.ErrorText, app.ContinuationDepth,
		app.CreatedAt, app.UpdatedAt,
	)
	if err != nil {
		return fmt.Errorf("sqlite: insert approval %q: %w", app.ID, err)
	}
	return nil
}

// GetApproval retrieves an approval request by its unique identifier.
func (r *AgentRepository) GetApproval(ctx context.Context, id string) (*AgentApproval, error) {
	row := r.db.read().QueryRowContext(ctx, `
		SELECT id, conversation_id, tool_name, node_type, input_json, input_hash,
		       status, decision, result_json, error_text, continuation_depth,
		       created_at, updated_at
		FROM agent_approvals
		WHERE id = ?;`, id)
	var a AgentApproval
	err := row.Scan(
		&a.ID, &a.ConversationID, &a.ToolName, &a.NodeType, &a.InputJSON, &a.InputHash,
		&a.Status, &a.Decision, &a.ResultJSON, &a.ErrorText, &a.ContinuationDepth,
		&a.CreatedAt, &a.UpdatedAt,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("sqlite: get approval %q: %w", id, err)
	}
	return &a, nil
}

// ListPendingApprovals lists all approvals in "pending" status, optionally filtered by conversationID.
func (r *AgentRepository) ListPendingApprovals(ctx context.Context, conversationID string) ([]*AgentApproval, error) {
	var (
		rows *sql.Rows
		err  error
	)
	if conversationID != "" {
		rows, err = r.db.read().QueryContext(ctx, `
			SELECT id, conversation_id, tool_name, node_type, input_json, input_hash,
			       status, decision, result_json, error_text, continuation_depth,
			       created_at, updated_at
			FROM agent_approvals
			WHERE status = 'pending' AND conversation_id = ?
			ORDER BY created_at ASC, id ASC;`, conversationID)
	} else {
		rows, err = r.db.read().QueryContext(ctx, `
			SELECT id, conversation_id, tool_name, node_type, input_json, input_hash,
			       status, decision, result_json, error_text, continuation_depth,
			       created_at, updated_at
			FROM agent_approvals
			WHERE status = 'pending'
			ORDER BY created_at ASC, id ASC;`)
	}
	if err != nil {
		return nil, fmt.Errorf("sqlite: list pending approvals: %w", err)
	}
	defer rows.Close()

	var out []*AgentApproval
	for rows.Next() {
		var a AgentApproval
		if err := rows.Scan(
			&a.ID, &a.ConversationID, &a.ToolName, &a.NodeType, &a.InputJSON, &a.InputHash,
			&a.Status, &a.Decision, &a.ResultJSON, &a.ErrorText, &a.ContinuationDepth,
			&a.CreatedAt, &a.UpdatedAt,
		); err != nil {
			return nil, fmt.Errorf("sqlite: scan approval: %w", err)
		}
		out = append(out, &a)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("sqlite: iterate pending approvals: %w", err)
	}
	return out, nil
}

// UpdateApprovalStatus atomically updates an approval record's status using compare-and-swap (WHERE id = ? AND status = ?).
// Returns true if the status transition succeeded, or false if the record had already transitioned.
func (r *AgentRepository) UpdateApprovalStatus(ctx context.Context, id string, oldStatus, newStatus string, decision string, resultJSON string, errorText string) (bool, error) {
	now := time.Now().UnixMilli()
	res, err := r.db.sql.ExecContext(ctx, `
		UPDATE agent_approvals
		SET status = ?, decision = ?, result_json = ?, error_text = ?, updated_at = ?
		WHERE id = ? AND status = ?;`,
		newStatus, decision, resultJSON, errorText, now, id, oldStatus,
	)
	if err != nil {
		return false, fmt.Errorf("sqlite: update approval status %q: %w", id, err)
	}
	rows, err := res.RowsAffected()
	if err != nil {
		return false, fmt.Errorf("sqlite: rows affected for approval %q: %w", id, err)
	}
	return rows > 0, nil
}

// RecoverAmbiguousApprovals transitions any records left in 'executing' status (e.g. following an abnormal shutdown)
// to 'ambiguous', preventing unconfirmed or blind reruns.
func (r *AgentRepository) RecoverAmbiguousApprovals(ctx context.Context) error {
	now := time.Now().UnixMilli()
	_, err := r.db.sql.ExecContext(ctx, `
		UPDATE agent_approvals
		SET status = 'ambiguous', updated_at = ?
		WHERE status = 'executing';`,
		now,
	)
	if err != nil {
		return fmt.Errorf("sqlite: recover ambiguous approvals: %w", err)
	}
	return nil
}
