package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestOwnershipAndImportCLICommands(t *testing.T) {
	var seenPaths []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seenPaths = append(seenPaths, r.Method+" "+r.URL.Path)
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/ownership":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"ok": true,
				"ownership": map[string]any{
					"managed_roots": []string{"/srv/models"},
					"runtimes":      []any{},
					"records":       []any{},
				},
			})
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/ownership/verify":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"ok": true,
				"verification": map[string]any{
					"verified": 1, "failed": 0, "legacy_unattested": 0, "results": []any{},
				},
			})
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/manage/imports/preview":
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "read_only": true, "preview": map[string]any{"safe_to_import": true}})
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/manage/imports":
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "import": map[string]any{"id": "imp-1"}, "job": map[string]any{"id": "job-1"}})
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/manage/imports/imp-1/remove-source":
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "import": map[string]any{"id": "imp-1", "status": "verified_source_removed"}})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	if err := run([]string{"--api", srv.URL, "ownership", "list"}); err != nil {
		t.Fatalf("ownership list failed: %v", err)
	}
	if err := run([]string{"--api", srv.URL, "ownership", "verify"}); err != nil {
		t.Fatalf("ownership verify failed: %v", err)
	}
	if err := run([]string{"--api", srv.URL, "import", "preview", "--source", "/tmp/a.gguf"}); err != nil {
		t.Fatalf("import preview failed: %v", err)
	}
	// Missing --yes must fail before hitting API.
	if err := run([]string{"--api", srv.URL, "import", "model", "--source", "/tmp/a.gguf"}); err == nil {
		t.Fatal("expected import model without --yes to fail")
	}
	if err := run([]string{"--api", srv.URL, "import", "model", "--source", "/tmp/a.gguf", "--yes"}); err != nil {
		t.Fatalf("import model failed: %v", err)
	}
	// Missing --yes on remove-source must fail before hitting API.
	if err := run([]string{"--api", srv.URL, "import", "remove-source", "--id", "imp-1", "--confirm-source", "/tmp/a.gguf"}); err == nil {
		t.Fatal("expected remove-source without --yes to fail")
	}
	if err := run([]string{"--api", srv.URL, "import", "remove-source", "--id", "imp-1", "--confirm-source", "/tmp/a.gguf", "--yes"}); err != nil {
		t.Fatalf("import remove-source failed: %v", err)
	}

	joined := strings.Join(seenPaths, ",")
	for _, want := range []string{
		"GET /api/v1/ownership",
		"POST /api/v1/ownership/verify",
		"POST /api/v1/manage/imports/preview",
		"POST /api/v1/manage/imports",
		"POST /api/v1/manage/imports/imp-1/remove-source",
	} {
		if !strings.Contains(joined, want) {
			t.Fatalf("expected request %q in %v", want, seenPaths)
		}
	}
}
