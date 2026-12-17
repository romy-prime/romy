package app

import "testing"

func TestResearchTopicFromPrompt(t *testing.T) {
	tests := []struct {
		prompt string
		want   string
		ok     bool
	}{
		{prompt: "hey Romy, research \"SteamOS\"", want: "SteamOS", ok: true},
		{prompt: "Research 'Arch Linux' and safely crawl it for later", want: "Arch Linux", ok: true},
		{prompt: "please research Gentoo Portage and store it in the knowledge base", want: "Gentoo Portage", ok: true},
		{prompt: "Romy, research SQLite FTS5: official documentation, indexing capabilities, query syntax, and practical limitations. Compare findings and retain useful source-backed knowledge for later retrieval.", want: "SQLite FTS5", ok: true},
		{prompt: "Romy, research PostgreSQL indexing and compare findings across official documentation, then retain useful results for later retrieval.", want: "PostgreSQL indexing", ok: true},
		{prompt: "I would like you to research \"Linux namespaces\"", want: "Linux namespaces", ok: true},
		{prompt: "What is research mode in Arch Linux?", ok: false},
		{prompt: "Can you explain how Arch Linux works?", ok: false},
	}
	for _, tt := range tests {
		got, ok := ResearchTopicFromPrompt(tt.prompt)
		if ok != tt.ok || got != tt.want {
			t.Errorf("ResearchTopicFromPrompt(%q) = (%q, %v), want (%q, %v)", tt.prompt, got, ok, tt.want, tt.ok)
		}
	}
}

func TestSafeResearchSeedURL(t *testing.T) {
	allowed := []string{
		"https://wiki.archlinux.org/title/Main_page",
		"https://docs.kernel.org/",
		"http://www.steamdeck.com/",
	}
	for _, raw := range allowed {
		if _, ok := safeResearchSeedURL(raw); !ok {
			t.Errorf("safeResearchSeedURL(%q) rejected a public documentation URL", raw)
		}
	}
	rejected := []string{
		"file:///etc/passwd",
		"ftp://example.com/pub",
		"http://127.0.0.1/admin",
		"http://192.168.1.1/",
		"http://localhost/",
		"https://router.local/",
		"https://example.com:8443/",
		"https://user:pass@example.com/",
	}
	for _, raw := range rejected {
		if _, ok := safeResearchSeedURL(raw); ok {
			t.Errorf("safeResearchSeedURL(%q) accepted an unsafe URL", raw)
		}
	}
}
