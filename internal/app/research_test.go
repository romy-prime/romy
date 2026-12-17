package app

import (
	"net/url"
	"strings"
	"testing"

	"romy/internal/webacquire"
)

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


func TestResearchCollectionsAreIsolatedPerRun(t *testing.T) {
	firstSource, firstArtifacts, err := researchCollectionNames("SQLite FTS5", "job-1234567890abcdef")
	if err != nil {
		t.Fatalf("researchCollectionNames: %v", err)
	}
	secondSource, secondArtifacts, err := researchCollectionNames("SQLite FTS5", "job-fedcba0987654321")
	if err != nil {
		t.Fatalf("researchCollectionNames second run: %v", err)
	}
	if firstSource == firstArtifacts {
		t.Fatal("source and artifacts collections must be distinct")
	}
	if firstSource == secondSource || firstArtifacts == secondArtifacts {
		t.Fatal("separate jobs must not reuse a research collection")
	}
	if !strings.HasSuffix(firstArtifacts, "-artifacts") {
		t.Fatalf("artifacts collection name = %q, want artifacts suffix", firstArtifacts)
	}
}

func TestResearchCandidateScoringPrefersFirstPartyTopicDomain(t *testing.T) {
	topic := "SQLite FTS5"
	official := webacquire.WebBridgeHit{
		Kind: "search", Title: "SQLite FTS5 Extension",
		URL: "https://sqlite.org/fts5.html", Snippet: "Official SQLite FTS5 documentation",
	}
	secondary := webacquire.WebBridgeHit{
		Kind: "search", Title: "SQLite FTS5 explained",
		URL: "https://exampleblog.org/sqlite-fts5/", Snippet: "An introduction to SQLite FTS5",
	}
	irrelevant := webacquire.WebBridgeHit{
		Kind: "search", Title: "Welcome to Example",
		URL: "https://example.net/", Snippet: "General site information",
	}
	officialScore, ok := researchCandidateScore(topic, official, "sqlite.org")
	if !ok {
		t.Fatal("official SQLite source was rejected as irrelevant")
	}
	secondaryScore, ok := researchCandidateScore(topic, secondary, "exampleblog.org")
	if !ok {
		t.Fatal("topically relevant secondary source was rejected")
	}
	if officialScore <= secondaryScore {
		t.Fatalf("first-party topic domain score %d did not outrank secondary score %d", officialScore, secondaryScore)
	}
	if score, ok := researchCandidateScore(topic, irrelevant, "example.net"); ok || score != 0 {
		t.Fatalf("irrelevant search result accepted: score=%d relevant=%v", score, ok)
	}
}

func TestResearchCrawlPolicyAvoidsWholeSiteNavigation(t *testing.T) {
	tests := []struct {
		raw       string
		wantScope string
		wantPages int
	}{
		{"https://sqlite.org/fts5.html", webacquire.ScopeSinglePage, 1},
		{"https://example.org/wiki/SQLite_FTS5", webacquire.ScopeSinglePage, 1},
		{"https://wiki.gentoo.org/wiki/Handbook:AMD64", webacquire.ScopePathPrefix, researchPagesPerSource},
		{"https://example.org/", webacquire.ScopeSinglePage, 1},
		{"https://example.org/docs/fts5/index.html", webacquire.ScopePathPrefix, researchPagesPerSource},
		{"https://example.org/docs/fts5/", webacquire.ScopePathPrefix, researchPagesPerSource},
	}
	for _, test := range tests {
		u, err := url.Parse(test.raw)
		if err != nil {
			t.Fatalf("parse %q: %v", test.raw, err)
		}
		scope, pages, _ := researchCrawlPolicy(u)
		if scope != test.wantScope || pages != test.wantPages {
			t.Errorf("researchCrawlPolicy(%q) = (%q,%d), want (%q,%d)", test.raw, scope, pages, test.wantScope, test.wantPages)
		}
	}
}
