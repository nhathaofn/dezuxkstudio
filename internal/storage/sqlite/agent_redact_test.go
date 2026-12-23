package sqlite

import (
	"context"
	"log/slog"
	"path/filepath"
	"testing"
	"time"

	"app/internal/domain/agent"
)

func TestRedactChatMessages(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	db, err := Open(ctx, Options{Path: filepath.Join(dir, "t.db"), BackupDir: filepath.Join(dir, "b"), BackupsToKeep: 1,
		BusyTimeout: time.Second, Logger: slog.New(slog.DiscardHandler)})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	repo := NewAgentRepository(db)

	const convID = "conv-redact"
	if err := repo.SaveConversation(ctx, agent.Conversation{
		ID:         convID,
		Title:      "redact",
		ProviderID: agent.ProviderCodex,
		CreatedAt:  1,
		UpdatedAt:  4,
	}); err != nil {
		t.Fatal(err)
	}

	const secret = "sk-SECRET-123456"
	msgs := []agent.ChatMessage{
		{ID: "1", ConversationID: convID, ProviderID: agent.ProviderCodex, Role: "user", Text: "my key is " + secret + " ok", CreatedAt: 1},
		{ID: "2", ConversationID: convID, ProviderID: agent.ProviderCodex, Role: "assistant", Text: "hi", Thought: "saw " + secret, CreatedAt: 2},
		{ID: "3", ConversationID: convID, ProviderID: agent.ProviderCodex, Role: "tool", Text: "t", Tool: `{"api_key":"` + secret + `"}`, CreatedAt: 3},
		{ID: "4", ConversationID: convID, ProviderID: agent.ProviderCodex, Role: "user", Text: "nothing here", CreatedAt: 4},
	}
	for _, m := range msgs {
		if err := repo.AppendChatMessage(ctx, m); err != nil {
			t.Fatal(err)
		}
	}
	if err := repo.RedactChatMessages(ctx, "", "X"); err != nil {
		t.Fatal(err)
	}
	got, err := repo.ListConversationMessages(ctx, convID, 10)
	if err != nil || len(got) != 4 {
		t.Fatalf("list: %v %d", err, len(got))
	}
	if got[0].Text != msgs[0].Text {
		t.Fatalf("empty secret must be a no-op, got %q", got[0].Text)
	}
	if _, err = db.sql.ExecContext(ctx, "UPDATE agent_conversations SET title=?", secret); err != nil {
		t.Fatal(err)
	}
	data := `{"note":"` + secret + `"}`
	if _, err = db.sql.ExecContext(ctx, "UPDATE agent_chat_messages SET metadata=? WHERE id='1'", data); err != nil {
		t.Fatal(err)
	}
	if err = repo.InsertApproval(ctx, &AgentApproval{ID: "a", ConversationID: convID, InputJSON: data, ResultJSON: data, ErrorText: secret, Status: "completed"}); err != nil {
		t.Fatal(err)
	}
	if err := repo.RedactChatMessages(ctx, secret, "[secret saved]"); err != nil {
		t.Fatal(err)
	}
	got, err = repo.ListConversationMessages(ctx, convID, 10)
	if err != nil || len(got) != 4 {
		t.Fatalf("list: %v %d", err, len(got))
	}
	var title, metadata string
	if err = db.sql.QueryRowContext(ctx, "SELECT title, metadata FROM agent_conversations c JOIN agent_chat_messages m ON m.conversation_id=c.id WHERE m.id='1'").Scan(&title, &metadata); err != nil {
		t.Fatal(err)
	}
	a, err := repo.GetApproval(ctx, "a")
	if err != nil {
		t.Fatal(err)
	}
	expected := `{"note":"[secret saved]"}`
	if title != "[secret saved]" || metadata != expected || a.InputJSON != expected || a.ResultJSON != expected || a.ErrorText != "[secret saved]" {
		t.Error("redaction incomplete in title, metadata or approval")
	}
	if got[0].Text != "my key is [secret saved] ok" {
		t.Fatalf("text = %q", got[0].Text)
	}
	if got[1].Thought != "saw [secret saved]" || got[1].Text != "hi" {
		t.Fatalf("thought = %q text = %q", got[1].Thought, got[1].Text)
	}
	if got[2].Tool != `{"api_key":"[secret saved]"}` {
		t.Fatalf("tool = %q", got[2].Tool)
	}
	if got[3].Text != "nothing here" {
		t.Fatalf("untouched message changed: %q", got[3].Text)
	}
}
