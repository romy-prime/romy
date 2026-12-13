package native

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
)

func TestLlamaCPPListAndApplyLoRAs(t *testing.T) {
	var mu sync.Mutex
	adapters := []LoRAAdapterState{
		{ID: 0, Path: "/models/loras/gentoo-portage.gguf", Scale: 0.0},
		{ID: 1, Path: "/models/loras/romy-style.gguf", Scale: 0.5},
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/lora-adapters" {
			http.NotFound(w, r)
			return
		}
		mu.Lock()
		defer mu.Unlock()
		switch r.Method {
		case http.MethodGet:
			_ = json.NewEncoder(w).Encode(adapters)
		case http.MethodPost:
			var updates []struct {
				ID    int     `json:"id"`
				Scale float64 `json:"scale"`
			}
			if err := json.NewDecoder(r.Body).Decode(&updates); err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			for _, u := range updates {
				for i := range adapters {
					if adapters[i].ID == u.ID {
						adapters[i].Scale = u.Scale
					}
				}
			}
			w.WriteHeader(http.StatusOK)
		default:
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		}
	}))
	defer srv.Close()

	lc := LlamaCPP{HTTPClient: srv.Client()}
	listed, err := lc.ListLoRAs(context.Background(), srv.URL)
	if err != nil || len(listed) != 2 || listed[0].Scale != 0.0 {
		t.Fatalf("ListLoRAs = %+v, err=%v", listed, err)
	}

	updated, err := lc.ApplyLoRAs(context.Background(), srv.URL, []LoRAAdapterState{
		{ID: 0, Scale: 0.85},
	})
	if err != nil || len(updated) != 2 || updated[0].Scale != 0.85 {
		t.Fatalf("ApplyLoRAs = %+v, err=%v", updated, err)
	}
}
