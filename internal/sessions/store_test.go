package sessions

import (
	"path/filepath"
	"testing"
)

func TestSQLiteSessionLifecycleAndAutoTitle(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "sessions.db")
	store, err := Open(dbPath)
	if err != nil {
		t.Fatal(err)
	}

	created, err := store.Create(CreateInput{
		PipelineID: "chat.general",
		BackendID:  "llama-cuda",
		Model:      "qwen2.5-0.5b",
	})
	if err != nil {
		t.Fatalf("create failed: %v", err)
	}
	if created.Title != "New Session" {
		t.Fatalf("expected default title, got %q", created.Title)
	}

	appended, err := store.AppendMessages(created.ID, []AppendMessageInput{
		{Role: "user", Content: "Write a Go function to reverse a slice"},
		{Role: "assistant", Content: "```go\nfunc rev() {}\n```", Meta: "llama-cuda · 0.4s"},
	})
	if err != nil {
		t.Fatalf("append failed: %v", err)
	}
	if appended.Title != "Write a Go function to reverse a slice" {
		t.Fatalf("expected auto-title from first user message, got %q", appended.Title)
	}
	if len(appended.Messages) != 2 {
		t.Fatalf("expected 2 messages, got %d", len(appended.Messages))
	}

	renamedTitle := "Go Slice Reverse"
	renamed, err := store.Update(created.ID, UpdateInput{Title: &renamedTitle})
	if err != nil {
		t.Fatalf("rename failed: %v", err)
	}
	if renamed.Title != "Go Slice Reverse" {
		t.Fatalf("expected renamed title, got %q", renamed.Title)
	}

	if err := store.Close(); err != nil {
		t.Fatal(err)
	}

	// Re-open from disk and confirm SQLite durability.
	reopened, err := Open(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()

	list, err := reopened.List(20)
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 1 || list[0].MessageCount != 2 || list[0].Title != "Go Slice Reverse" {
		t.Fatalf("unexpected reopened list: %+v", list)
	}

	if err := reopened.Delete(created.ID); err != nil {
		t.Fatalf("delete failed: %v", err)
	}
	_, found, err := reopened.Get(created.ID)
	if err != nil || found {
		t.Fatalf("expected deleted session not found, found=%v err=%v", found, err)
	}
}
