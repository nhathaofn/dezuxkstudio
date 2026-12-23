package sqlite

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"app/internal/domain/agent"
	"app/internal/domain/preferences"
)

func open(t *testing.T, dir string) *DB {
	t.Helper()
	db, err := Open(context.Background(), Options{
		Path:          filepath.Join(dir, "test.db"),
		BackupDir:     filepath.Join(dir, "backups"),
		BackupsToKeep: 2,
		BusyTimeout:   time.Second,
		Logger:        slog.New(slog.DiscardHandler),
	})
	if err != nil {
		t.Fatal(err)
	}
	return db
}

func TestStudioQueueCountPlans(t *testing.T) {
	db := open(t, t.TempDir())
	defer db.Close()
	for _, column := range []string{"project_id", "episode_id"} {
		rows, err := db.read().Query("EXPLAIN QUERY PLAN SELECT status, COUNT(*) FROM studio_jobs WHERE "+column+" = ? GROUP BY status", "sample")
		if err != nil {
			t.Fatal(err)
		}
		var details []string
		for rows.Next() {
			var id, parent, aux int
			var detail string
			if err := rows.Scan(&id, &parent, &aux, &detail); err != nil {
				rows.Close()
				t.Fatal(err)
			}
			details = append(details, detail)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			t.Fatal(err)
		}
		plan := strings.Join(details, " ")
		if !strings.Contains(plan, "COVERING INDEX") || strings.Contains(plan, "TEMP B-TREE") {
			t.Errorf("%s: %s", column, plan)
		}
	}
}

func TestMigrationsAreIdempotent(t *testing.T) {
	dir := t.TempDir()
	db := open(t, dir)
	var n int
	if err := db.sql.QueryRow("SELECT COUNT(*) FROM _schema_migrations").Scan(&n); err != nil || n == 0 {
		t.Fatalf("migrations not recorded: %d %v", n, err)
	}
	_ = db.Close()

	db = open(t, dir)
	defer db.Close()
	var again int
	_ = db.sql.QueryRow("SELECT COUNT(*) FROM _schema_migrations").Scan(&again)
	if again != n {
		t.Fatalf("re-open re-applied migrations: %d → %d", n, again)
	}
}

func TestRefusesNewerSchema(t *testing.T) {
	dir := t.TempDir()
	db := open(t, dir)
	if _, err := db.sql.Exec("INSERT INTO _schema_migrations (version, name) VALUES (999, 'future.sql')"); err != nil {
		t.Fatal(err)
	}
	_ = db.Close()

	_, err := Open(context.Background(), Options{
		Path: filepath.Join(dir, "test.db"), BackupDir: dir, BackupsToKeep: 1,
		BusyTimeout: time.Second, Logger: slog.New(slog.DiscardHandler),
	})
	if !errors.Is(err, ErrSchemaTooNew) {
		t.Fatalf("err = %v", err)
	}
}

func TestEmbeddedMigrationsAreWellFormed(t *testing.T) {
	ms, err := loadMigrations(migrationFS)
	if err != nil {
		t.Fatal(err)
	}
	for i, m := range ms {
		if i > 0 && m.version <= ms[i-1].version {
			t.Fatalf("migrations not strictly ordered: %v", ms)
		}
	}
}

func TestBackupPrunesOldSnapshots(t *testing.T) {
	dir := t.TempDir()
	db := open(t, dir)
	defer db.Close()
	backups := filepath.Join(dir, "backups")
	for i := 0; i < 4; i++ {
		if err := db.backup(context.Background(), backups, i+1, 2); err != nil {
			t.Fatal(err)
		}
	}
	matches, _ := filepath.Glob(filepath.Join(backups, "test-v*.db"))
	if len(matches) != 2 {
		t.Fatalf("want 2 backups, got %v", matches)
	}
}

func TestPreferencesRepository(t *testing.T) {
	db := open(t, t.TempDir())
	defer db.Close()
	repo := NewPreferencesRepository(db)
	ctx := context.Background()

	if _, found, err := repo.Load(ctx); err != nil || found {
		t.Fatalf("empty db: found=%v err=%v", found, err)
	}
	want := preferences.Preferences{SchemaVersion: preferences.SchemaVersion, Theme: preferences.ThemeDark, Language: preferences.LanguageVietnamese}
	if err := repo.Save(ctx, want); err != nil {
		t.Fatal(err)
	}
	got, found, err := repo.Load(ctx)
	if err != nil || !found || got != want {
		t.Fatalf("round trip: %+v %v %v", got, found, err)
	}

	if _, err := db.sql.Exec("UPDATE user_settings SET value = '{broken' WHERE key = ?", preferencesKey); err != nil {
		t.Fatal(err)
	}
	got, found, err = repo.Load(ctx)
	if err != nil || !found || got.SchemaVersion != 0 {
		t.Fatalf("corrupt doc should load as legacy: %+v %v %v", got, found, err)
	}
}

func TestBinariesRepository(t *testing.T) {
	db := open(t, t.TempDir())
	defer db.Close()
	repo := NewBinariesRepository(db)
	ctx := context.Background()

	// Initially empty
	p, err := repo.GetCustomPath(ctx, "ffmpeg")
	if err != nil || p != "" {
		t.Fatalf("expected empty custom path, got %q, err: %v", p, err)
	}

	all, err := repo.GetAllCustomPaths(ctx)
	if err != nil || len(all) != 0 {
		t.Fatalf("expected empty map, got %v, err: %v", all, err)
	}

	// Set custom path
	if err := repo.SetCustomPath(ctx, "ffmpeg", "C:\\tools\\ffmpeg.exe"); err != nil {
		t.Fatal(err)
	}
	p, err = repo.GetCustomPath(ctx, "ffmpeg")
	if err != nil || p != "C:\\tools\\ffmpeg.exe" {
		t.Fatalf("expected C:\\tools\\ffmpeg.exe, got %q, err: %v", p, err)
	}

	// Update custom path
	if err := repo.SetCustomPath(ctx, "ffmpeg", "C:\\new\\ffmpeg.exe"); err != nil {
		t.Fatal(err)
	}
	p, err = repo.GetCustomPath(ctx, "ffmpeg")
	if err != nil || p != "C:\\new\\ffmpeg.exe" {
		t.Fatalf("expected C:\\new\\ffmpeg.exe, got %q, err: %v", p, err)
	}
}

func TestAgentRepository(t *testing.T) {
	db := open(t, t.TempDir())
	defer db.Close()
	repo := NewAgentRepository(db)
	ctx := context.Background()

	p, err := repo.GetCustomPath(ctx, agent.ProviderAntigravity)
	if err != nil || p != "" {
		t.Fatalf("expected empty custom path, got %q, err: %v", p, err)
	}

	if err := repo.SetCustomPath(ctx, agent.ProviderAntigravity, "C:\\tools\\agy.exe"); err != nil {
		t.Fatal(err)
	}
	p, err = repo.GetCustomPath(ctx, agent.ProviderAntigravity)
	if err != nil || p != "C:\\tools\\agy.exe" {
		t.Fatalf("expected C:\\tools\\agy.exe, got %q, err: %v", p, err)
	}

	all, err := repo.GetAllCustomPaths(ctx)
	if err != nil || all[agent.ProviderAntigravity] != "C:\\tools\\agy.exe" {
		t.Fatalf("unexpected custom path map: %+v, err=%v", all, err)
	}

	if err := repo.SetCustomPath(ctx, agent.ProviderAntigravity, ""); err != nil {
		t.Fatal(err)
	}
	p, err = repo.GetCustomPath(ctx, agent.ProviderAntigravity)
	if err != nil || p != "" {
		t.Fatalf("expected cleared custom path, got %q, err: %v", p, err)
	}

	if err := repo.SaveConversation(ctx, agent.Conversation{
		ID:         "conv-repo",
		Title:      "hello",
		ProviderID: agent.ProviderCodex,
		CreatedAt:  1000,
		UpdatedAt:  1000,
	}); err != nil {
		t.Fatal(err)
	}
	if err := repo.AppendChatMessage(ctx, agent.ChatMessage{
		ID:             "m1",
		ConversationID: "conv-repo",
		ProviderID:     agent.ProviderCodex,
		Role:           "user",
		Text:           "hello",
		CreatedAt:      1000,
	}); err != nil {
		t.Fatal(err)
	}
	msgs, err := repo.ListConversationMessages(ctx, "conv-repo", 50)
	if err != nil || len(msgs) != 1 || msgs[0].Text != "hello" {
		t.Fatalf("unexpected chat messages: %+v, err=%v", msgs, err)
	}
	if err := repo.ClearChatMessages(ctx); err != nil {
		t.Fatal(err)
	}
	msgs, err = repo.ListConversationMessages(ctx, "conv-repo", 50)
	if err != nil || len(msgs) != 0 {
		t.Fatalf("expected cleared chat messages, got %+v, err=%v", msgs, err)
	}

	if err := repo.AddAllowedDir(ctx, "D:\\media\\project1"); err != nil {
		t.Fatal(err)
	}
	dirs, err := repo.ListAllowedDirs(ctx)
	if err != nil || len(dirs) != 1 || dirs[0] != "D:\\media\\project1" {
		t.Fatalf("unexpected allowed dirs: %+v, err=%v", dirs, err)
	}
	if err := repo.RemoveAllowedDir(ctx, "D:\\media\\project1"); err != nil {
		t.Fatal(err)
	}
	dirs, err = repo.ListAllowedDirs(ctx)
	if err != nil || len(dirs) != 0 {
		t.Fatalf("expected empty allowed dirs, got %+v, err=%v", dirs, err)
	}
}

func TestAgentConversations(t *testing.T) {
	db := open(t, t.TempDir())
	defer db.Close()
	repo := NewAgentRepository(db)
	ctx := context.Background()

	for _, c := range []agent.Conversation{
		{ID: "a", Title: "first chat", ProviderID: agent.ProviderCodex, CreatedAt: 1, UpdatedAt: 1},
		{ID: "b", Title: "second chat", ProviderID: agent.ProviderClaude, CreatedAt: 2, UpdatedAt: 2},
	} {
		if err := repo.SaveConversation(ctx, c); err != nil {
			t.Fatal(err)
		}
	}
	_ = repo.AppendChatMessage(ctx, agent.ChatMessage{ID: "a1", Role: "user", Text: "hi", CreatedAt: 1, ConversationID: "a"})
	_ = repo.AppendChatMessage(ctx, agent.ChatMessage{ID: "b1", Role: "user", Text: "yo", CreatedAt: 2, ConversationID: "b"})
	// Later activity in "a" moves it to the top; its title is kept.
	if err := repo.SaveConversation(ctx, agent.Conversation{ID: "a", Title: "other", ProviderID: agent.ProviderCodex, CreatedAt: 9, UpdatedAt: 9}); err != nil {
		t.Fatal(err)
	}
	list, err := repo.ListConversations(ctx, 10)
	if err != nil || len(list) != 2 || list[0].ID != "a" || list[0].Title != "first chat" || list[0].MessageCount != 1 || list[0].CreatedAt != 1 {
		t.Fatalf("unexpected conversations: %+v err=%v", list, err)
	}
	msgs, err := repo.ListConversationMessages(ctx, "b", 10)
	if err != nil || len(msgs) != 1 || msgs[0].ID != "b1" || msgs[0].ConversationID != "b" {
		t.Fatalf("messages must be scoped to their conversation: %+v err=%v", msgs, err)
	}
	if err := repo.DeleteConversation(ctx, "a"); err != nil {
		t.Fatal(err)
	}
	if left, _ := repo.ListConversations(ctx, 10); len(left) != 1 || left[0].ID != "b" {
		t.Fatalf("delete must remove the conversation: %+v", left)
	}
	if gone, _ := repo.ListConversationMessages(ctx, "a", 10); len(gone) != 0 {
		t.Fatalf("delete must remove its messages: %+v", gone)
	}
}

func TestAgentListConversationMessagesUnboundedWhenLimitNonPositive(t *testing.T) {
	ctx := context.Background()
	db := open(t, t.TempDir())
	defer db.Close()
	repo := NewAgentRepository(db)
	if err := repo.SaveConversation(ctx, agent.Conversation{
		ID: "long", Title: "long chat", ProviderID: agent.ProviderCodex, CreatedAt: 1, UpdatedAt: 1,
	}); err != nil {
		t.Fatal(err)
	}
	const total = 235
	for i := range total {
		role := "user"
		if i%2 == 1 {
			role = "assistant"
		}
		if err := repo.AppendChatMessage(ctx, agent.ChatMessage{
			ID: fmt.Sprintf("m-%03d", i), Role: role, Text: fmt.Sprintf("msg-%03d", i),
			CreatedAt: int64(i + 1), ConversationID: "long", ProviderID: agent.ProviderCodex,
		}); err != nil {
			t.Fatal(err)
		}
	}
	msgs, err := repo.ListConversationMessages(ctx, "long", 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(msgs) != total || msgs[0].ID != "m-000" || msgs[total-1].ID != "m-234" {
		t.Fatalf("expected all %d messages in chronological order, got len=%d", total, len(msgs))
	}
	capped, err := repo.ListConversationMessages(ctx, "long", 50)
	if err != nil {
		t.Fatal(err)
	}
	if len(capped) != 50 || capped[0].ID != "m-185" || capped[49].ID != "m-234" {
		t.Fatalf("expected last 50 chronological messages when limit=50, got len=%d first=%q last=%q", len(capped), capped[0].ID, capped[len(capped)-1].ID)
	}
}

func TestAgentRememberedConnection(t *testing.T) {
	ctx := context.Background()
	db := open(t, t.TempDir())
	defer db.Close()
	r := NewAgentRepository(db)
	if id, err := r.RememberedConnection(ctx); err != nil || id != "" {
		t.Fatalf("empty: %q %v", id, err)
	}
	if err := r.SetRememberedConnection(ctx, "claude"); err != nil {
		t.Fatal(err)
	}
	if id, _ := r.RememberedConnection(ctx); id != "claude" {
		t.Fatalf("got %q", id)
	}
	if err := r.SetRememberedConnection(ctx, ""); err != nil {
		t.Fatal(err)
	}
	if id, _ := r.RememberedConnection(ctx); id != "" {
		t.Fatalf("forget failed: %q", id)
	}
}

func TestWALConcurrentReadsWithWriter(t *testing.T) {
	ctx := context.Background()
	db := open(t, t.TempDir())
	defer db.Close()
	if db.reader == db.sql {
		t.Fatal("expected distinct reader pool for file-backed WAL database")
	}
	// Reader pool enforces query_only(1) so writes cannot accidentally use reader handle.
	if _, err := db.read().ExecContext(ctx, "DELETE FROM user_settings"); err == nil {
		t.Fatal("expected reader pool to reject writes via PRAGMA query_only")
	}

	r := NewAgentRepository(db)
	var wg sync.WaitGroup
	errs := make(chan error, 16)
	for g := range 6 {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for i := range 25 {
				if _, err := r.ListConversations(ctx, 20); err != nil {
					errs <- fmt.Errorf("reader %d step %d: %w", id, i, err)
					return
				}
			}
		}(g)
	}
	wg.Add(1)
	go func() {
		defer wg.Done()
		for i := range 25 {
			if err := r.SetRememberedConnection(ctx, agent.ProviderID(fmt.Sprintf("p-%d", i))); err != nil {
				errs <- fmt.Errorf("writer step %d: %w", i, err)
				return
			}
		}
	}()
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatal(err)
	}
}

func TestAgentForeignKeyEnforcementAndCascade(t *testing.T) {
	ctx := context.Background()
	db := open(t, t.TempDir())
	defer db.Close()
	repo := NewAgentRepository(db)

	// Orphan inserts must fail loudly instead of silently creating dummy parents.
	for _, orphanConvID := range []string{"", "missing-conv"} {
		err := repo.AppendChatMessage(ctx, agent.ChatMessage{
			ID:             "orphan-msg-" + orphanConvID,
			ConversationID: orphanConvID,
			ProviderID:     agent.ProviderCodex,
			Role:           "user",
			Text:           "orphan",
			CreatedAt:      100,
		})
		if err == nil || !strings.Contains(strings.ToUpper(err.Error()), "FOREIGN KEY") {
			t.Fatalf("expected FOREIGN KEY error for orphan AppendChatMessage (conversation_id=%q), got %v", orphanConvID, err)
		}
	}

	if err := repo.SetConversationSession(ctx, "missing-conv", agent.ProviderClaude, "sess-1"); err == nil || !strings.Contains(strings.ToUpper(err.Error()), "FOREIGN KEY") {
		t.Fatalf("expected FOREIGN KEY error for orphan SetConversationSession, got %v", err)
	}

	// Valid parent allows messages and sessions; deleting the parent cascades to both child tables.
	if err := repo.SaveConversation(ctx, agent.Conversation{
		ID:         "conv-fk",
		Title:      "FK test",
		ProviderID: agent.ProviderClaude,
		CreatedAt:  1000,
		UpdatedAt:  1000,
	}); err != nil {
		t.Fatal(err)
	}
	for i, role := range []string{"user", "assistant"} {
		if err := repo.AppendChatMessage(ctx, agent.ChatMessage{
			ID:             fmt.Sprintf("fk-msg-%d", i),
			ConversationID: "conv-fk",
			ProviderID:     agent.ProviderClaude,
			Role:           role,
			Text:           "hi",
			CreatedAt:      int64(1001 + i),
		}); err != nil {
			t.Fatal(err)
		}
	}
	if err := repo.SetConversationSession(ctx, "conv-fk", agent.ProviderClaude, "sess-claude"); err != nil {
		t.Fatal(err)
	}
	if err := repo.SetConversationSession(ctx, "conv-fk", agent.ProviderCodex, "sess-codex"); err != nil {
		t.Fatal(err)
	}

	// Direct DELETE on agent_conversations (bypassing repo.DeleteConversation) must cascade via SQLite FK.
	if _, err := db.sql.ExecContext(ctx, "DELETE FROM agent_conversations WHERE id = ?", "conv-fk"); err != nil {
		t.Fatalf("direct delete from agent_conversations failed: %v", err)
	}

	var msgCount, sessCount int
	if err := db.read().QueryRowContext(ctx, "SELECT COUNT(*) FROM agent_chat_messages WHERE conversation_id = ?", "conv-fk").Scan(&msgCount); err != nil {
		t.Fatal(err)
	}
	if err := db.read().QueryRowContext(ctx, "SELECT COUNT(*) FROM agent_conversation_sessions WHERE conversation_id = ?", "conv-fk").Scan(&sessCount); err != nil {
		t.Fatal(err)
	}
	if msgCount != 0 || sessCount != 0 {
		t.Fatalf("expected ON DELETE CASCADE to clear children, got messages=%d sessions=%d", msgCount, sessCount)
	}

	// DeleteConversation remains idempotent even when parent was already deleted.
	if err := repo.DeleteConversation(ctx, "conv-fk"); err != nil {
		t.Fatalf("DeleteConversation must remain idempotent: %v", err)
	}

	rows, err := db.sql.QueryContext(ctx, "PRAGMA foreign_key_check")
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	if rows.Next() {
		t.Fatal("expected PRAGMA foreign_key_check to return zero violations")
	}
}

func TestOpenHandlesSpecialCharactersInFilePath(t *testing.T) {
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "studio #v1&mode=test.db")
	db, err := Open(context.Background(), Options{
		Path:          dbPath,
		BackupDir:     filepath.Join(dir, "backups"),
		BackupsToKeep: 1,
		BusyTimeout:   time.Second,
		Logger:        slog.New(slog.DiscardHandler),
	})
	if err != nil {
		t.Fatalf("Open(%q) failed: %v", dbPath, err)
	}
	defer db.Close()

	var one int
	if err := db.read().QueryRow("SELECT 1").Scan(&one); err != nil || one != 1 {
		t.Fatalf("expected reader SELECT 1 to succeed on encoded DSN, got %d err=%v", one, err)
	}
	if _, err := os.Stat(dbPath); err != nil {
		t.Fatalf("expected sqlite file to exist at literal path %q (not truncated at ?/#): %v", dbPath, err)
	}
}

func TestMemoryPragmas(t *testing.T) {
	db, e := Open(context.Background(), Options{Path: ":memory:", BackupDir: t.TempDir(), BackupsToKeep: 1, BusyTimeout: time.Second, Logger: slog.Default()})
	if e != nil {
		t.Fatal(e)
	}
	defer db.Close()
	var fk int
	if e = db.sql.QueryRow("PRAGMA foreign_keys").Scan(&fk); e != nil || fk != 1 {
		t.Errorf("foreign_keys=%d %v", fk, e)
	}
}

func TestWALReopen(t *testing.T) {
	dir := t.TempDir()
	db := open(t, dir)
	errs := make(chan error, 4)
	for i := range 4 {
		go func() {
			r := NewAgentRepository(db)
			for n := range 300 {
				if e := r.SetRememberedConnection(context.Background(), agent.ProviderID(fmt.Sprintf("p-%d-%d", i, n))); e != nil {
					errs <- e
					return
				}
			}
			errs <- nil
		}()
	}
	for range 4 {
		if e := <-errs; e != nil {
			t.Error(e)
		}
	}
	info, e := os.Stat(filepath.Join(dir, "test.db-wal"))
	if e != nil {
		t.Fatal(e)
	}
	t.Log("idle WAL bytes", info.Size())
	if info.Size() > 16<<20 {
		t.Error("unexpected WAL growth")
	}
	db.Close()
	db = open(t, dir)
	defer db.Close()
	var integrity string
	if e = db.sql.QueryRow("PRAGMA integrity_check").Scan(&integrity); e != nil || integrity != "ok" {
		t.Fatal(integrity, e)
	}
	rows, e := db.sql.Query("PRAGMA foreign_key_check")
	if e != nil {
		t.Fatal(e)
	}
	defer rows.Close()
	if rows.Next() || rows.Err() != nil {
		t.Fatal("foreign key check failed")
	}
}
