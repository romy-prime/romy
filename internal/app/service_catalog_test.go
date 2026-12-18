package app

import "testing"

func TestOllamaCatalogURL(t *testing.T) {
	t.Run("empty query browses the library", func(t *testing.T) {
		if got, want := ollamaCatalogURL(""), "https://ollama.com/library"; got != want {
			t.Fatalf("ollamaCatalogURL(empty) = %q, want %q", got, want)
		}
		if got, want := ollamaCatalogURL("   "), "https://ollama.com/library"; got != want {
			t.Fatalf("ollamaCatalogURL(whitespace) = %q, want %q", got, want)
		}
	})

	t.Run("non-empty query uses search", func(t *testing.T) {
		if got, want := ollamaCatalogURL("qwen3 coder"), "https://ollama.com/search?q=qwen3+coder"; got != want {
			t.Fatalf("ollamaCatalogURL(query) = %q, want %q", got, want)
		}
	})
}
