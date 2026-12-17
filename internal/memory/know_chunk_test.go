package memory

import (
	"strings"
	"testing"
)

func TestChunkDocumentAttachesHeadingsToFollowingEvidence(t *testing.T) {
	content := "# SQLite FTS5 Extension\n\nFTS5 is an SQLite virtual table module that provides full-text search for database applications.\n\n## Query Syntax\n\nMATCH expressions support phrases, prefixes, NEAR groups, and boolean operators."
	chunks := chunkDocument(content, 1600)
	if len(chunks) != 2 {
		t.Fatalf("chunkDocument returned %d chunks, want 2: %#v", len(chunks), chunks)
	}
	for i, chunk := range chunks {
		if strings.HasPrefix(strings.TrimSpace(chunk), "#") {
			t.Errorf("chunk %d starts with a standalone heading: %q", i, chunk)
		}
		if !strings.Contains(chunk, "[Section:") {
			t.Errorf("chunk %d lost its section context: %q", i, chunk)
		}
		if len(strings.Fields(chunk)) < 8 {
			t.Errorf("chunk %d contains heading-only or insubstantial text: %q", i, chunk)
		}
	}
	if !strings.Contains(chunks[0], "SQLite FTS5 Extension") || !strings.Contains(chunks[0], "full-text search") {
		t.Fatalf("first heading was not attached to its explanatory passage: %q", chunks[0])
	}
	if !strings.Contains(chunks[1], "Query Syntax") || !strings.Contains(chunks[1], "MATCH expressions") {
		t.Fatalf("second heading was not attached to its explanatory passage: %q", chunks[1])
	}
}

func TestChunkDocumentDropsHeadingOnlyContent(t *testing.T) {
	for _, content := range []string{
		"# SQLite FTS5 Extension",
		"## 1. Overview\n\n## 2. Query Syntax",
	} {
		if chunks := chunkDocument(content, 1600); len(chunks) != 0 {
			t.Errorf("heading-only document produced searchable chunks: %#v", chunks)
		}
	}
}

func TestChunkDocumentRetainsHeadingAfterOverflow(t *testing.T) {
	paragraph := strings.Repeat("This paragraph describes durable storage behavior in detail. ", 4)
	content := "# Storage\n\n" + paragraph + "\n\n" + paragraph
	chunks := chunkDocument(content, 180)
	if len(chunks) < 2 {
		t.Fatalf("expected multiple chunks after overflow, got %d", len(chunks))
	}
	for i, chunk := range chunks {
		if !strings.Contains(chunk, "[Section: Storage]") {
			t.Errorf("overflow chunk %d lost section context: %q", i, chunk)
		}
		if strings.TrimSpace(strings.TrimPrefix(chunk, "[Section: Storage]")) == "" {
			t.Errorf("overflow chunk %d contains only a section label", i)
		}
	}
}
