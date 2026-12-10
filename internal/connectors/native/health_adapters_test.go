package native

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"romy/internal/connectors"
)

func TestOllamaHealthAdapterObservesVersionAndConnectivity(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/api/version" {
			http.NotFound(w, r)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]string{"version": "0.40.18"})
	}))
	defer server.Close()

	registry, err := connectors.NewExecutionRegistry(connectors.BuiltinRegistry(), Ollama{HTTPClient: server.Client()})
	if err != nil {
		t.Fatal(err)
	}
	result, err := registry.CheckHealth(context.Background(), connectors.Instance{
		ID: "ollama-ext", TypeID: "ollama", BaseURL: server.URL,
	})
	if err != nil {
		t.Fatalf("CheckHealth failed: %v", err)
	}
	if result.Connectivity != connectors.ConnectivityReachable {
		t.Fatalf("connectivity = %q, want reachable", result.Connectivity)
	}
	if result.Readiness != connectors.ReadinessNotReported {
		t.Fatalf("readiness = %q, want not_reported", result.Readiness)
	}
	if result.Version != "0.40.18" || result.Evidence != "GET /api/version" {
		t.Fatalf("unexpected version/evidence: %#v", result)
	}

	seen := map[string]connectors.ObservedCapabilityState{}
	for _, capObs := range result.Capabilities {
		seen[capObs.OperationID] = capObs.State
	}
	if seen[connectors.VersionOperationID] != connectors.ObservedVerified {
		t.Fatalf("expected connector.version verified, got %#v", seen)
	}
	if seen[connectors.HealthOperationID] != connectors.ObservedDetected {
		t.Fatalf("expected connector.health detected (not verified readiness), got %#v", seen)
	}
}

func TestLlamaCPPHealthAdapterHandlesOKLoadingAndFailure(t *testing.T) {
	mode := "ok"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/health" {
			http.NotFound(w, r)
			return
		}
		switch mode {
		case "ok":
			_ = json.NewEncoder(w).Encode(map[string]string{"status": "ok"})
		case "loading":
			w.WriteHeader(http.StatusServiceUnavailable)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"error": map[string]any{"message": "Loading model", "type": "unavailable_error", "code": 503},
			})
		case "error":
			http.Error(w, "internal error", http.StatusInternalServerError)
		}
	}))
	defer server.Close()

	registry, err := connectors.NewExecutionRegistry(connectors.BuiltinRegistry(), LlamaCPP{HTTPClient: server.Client()})
	if err != nil {
		t.Fatal(err)
	}
	inst := connectors.Instance{ID: "llama-ext", TypeID: "llama.cpp", BaseURL: server.URL}

	okRes, err := registry.CheckHealth(context.Background(), inst)
	if err != nil {
		t.Fatalf("ok CheckHealth failed: %v", err)
	}
	if okRes.Connectivity != connectors.ConnectivityReachable || okRes.Readiness != connectors.ReadinessReady {
		t.Fatalf("unexpected ok health result: %#v", okRes)
	}
	if len(okRes.Capabilities) != 1 || okRes.Capabilities[0].State != connectors.ObservedVerified {
		t.Fatalf("expected connector.health verified, got %#v", okRes.Capabilities)
	}

	mode = "loading"
	loadingRes, err := registry.CheckHealth(context.Background(), inst)
	if err != nil {
		t.Fatalf("loading CheckHealth failed: %v", err)
	}
	if loadingRes.Connectivity != connectors.ConnectivityReachable || loadingRes.Readiness != connectors.ReadinessLoading {
		t.Fatalf("unexpected loading health result: %#v", loadingRes)
	}
	if !strings.Contains(loadingRes.Detail, "Loading model") {
		t.Fatalf("expected loading detail, got %q", loadingRes.Detail)
	}
	if len(loadingRes.Capabilities) != 1 || loadingRes.Capabilities[0].State != connectors.ObservedDetected {
		t.Fatalf("expected connector.health detected during model loading, got %#v", loadingRes.Capabilities)
	}

	mode = "error"
	errRes, err := registry.CheckHealth(context.Background(), inst)
	if err != nil {
		t.Fatalf("500 CheckHealth should return unreachable observation, got error: %v", err)
	}
	if errRes.Connectivity != connectors.ConnectivityUnreachable || errRes.Readiness != connectors.ReadinessUnavailable {
		t.Fatalf("unexpected 500 health result: %#v", errRes)
	}
	if len(errRes.Capabilities) != 1 || errRes.Capabilities[0].State != connectors.ObservedUnavailable {
		t.Fatalf("expected connector.health unavailable on 500, got %#v", errRes.Capabilities)
	}
}

func TestHealthAdaptersReturnUnreachableWhenEndpointIsClosed(t *testing.T) {
	closedServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	closedURL := closedServer.URL
	closedServer.Close()

	registry, err := connectors.NewExecutionRegistry(connectors.BuiltinRegistry(), Builtins()...)
	if err != nil {
		t.Fatal(err)
	}

	for _, typeID := range []string{"ollama", "llama.cpp"} {
		res, err := registry.CheckHealth(context.Background(), connectors.Instance{
			ID: typeID + "-down", TypeID: typeID, BaseURL: closedURL,
		})
		if err != nil {
			t.Fatalf("%s closed endpoint returned error instead of unreachable observation: %v", typeID, err)
		}
		if res.Connectivity != connectors.ConnectivityUnreachable || res.Readiness != connectors.ReadinessUnavailable {
			t.Fatalf("%s closed endpoint result = %#v", typeID, res)
		}
		if len(res.Capabilities) == 0 || res.Capabilities[0].State != connectors.ObservedUnavailable {
			t.Fatalf("%s closed endpoint capabilities = %#v", typeID, res.Capabilities)
		}
	}
}
