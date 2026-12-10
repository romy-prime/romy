package connectors

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"
)

type testHealthAdapter struct {
	typeID  string
	called  bool
	op      Operation
	result  HealthCheckResult
	failure error
}

func (a *testHealthAdapter) TypeID() string { return a.typeID }

func (a *testHealthAdapter) Execute(_ context.Context, _ Instance, _ Operation, _ json.RawMessage) (json.RawMessage, error) {
	return nil, errors.New("not implemented")
}

func (a *testHealthAdapter) CheckHealth(_ context.Context, _ Instance, operation Operation) (HealthCheckResult, error) {
	a.called = true
	a.op = operation
	if a.failure != nil {
		return HealthCheckResult{}, a.failure
	}
	return a.result, nil
}

func TestVersionResponseAsConnectivityTransform(t *testing.T) {
	registry := testBuiltinEndpointRegistry(t)
	binding := NativeBinding{ResponseTransform: TransformVersionAsConnectivity}

	out, err := registry.TransformResponse(binding, json.RawMessage(`{"version":"0.40.18"}`))
	if err != nil {
		t.Fatalf("TransformResponse failed: %v", err)
	}
	var result HealthCheckResult
	if err := json.Unmarshal(out, &result); err != nil {
		t.Fatalf("decode normalized health result: %v", err)
	}
	if result.Connectivity != ConnectivityReachable || result.Readiness != ReadinessNotReported || result.Version != "0.40.18" {
		t.Fatalf("unexpected health transform result: %#v", result)
	}

	if _, err := registry.TransformResponse(binding, json.RawMessage(`{"version":""}`)); err == nil {
		t.Fatal("expected empty version to fail")
	}
}

func TestExecutionRegistryCheckHealthResolvesNativeAndConditionalFallback(t *testing.T) {
	ollamaAdapter := &testHealthAdapter{
		typeID: "ollama",
		result: HealthCheckResult{
			Connectivity: ConnectivityReachable,
			Readiness:    ReadinessNotReported,
			Version:      "0.40.18",
			Evidence:     "GET /api/version",
		},
	}
	llamaAdapter := &testHealthAdapter{
		typeID: "llama.cpp",
		result: HealthCheckResult{
			Connectivity: ConnectivityReachable,
			Readiness:    ReadinessReady,
			Evidence:     "GET /health",
		},
	}
	registry, err := NewExecutionRegistry(BuiltinRegistry(), ollamaAdapter, llamaAdapter)
	if err != nil {
		t.Fatal(err)
	}

	gotOllama, err := registry.CheckHealth(context.Background(), Instance{
		ID: "ollama-ext", TypeID: "ollama", BaseURL: "http://127.0.0.1:11434",
	})
	if err != nil {
		t.Fatalf("ollama CheckHealth failed: %v", err)
	}
	if !ollamaAdapter.called || ollamaAdapter.op.ID != VersionOperationID || ollamaAdapter.op.Bindings[0].Path != "/api/version" {
		t.Fatalf("expected Ollama health probe to resolve native connector.version, got %#v", ollamaAdapter.op)
	}
	if gotOllama.Connectivity != ConnectivityReachable || gotOllama.Version != "0.40.18" {
		t.Fatalf("unexpected Ollama health result: %#v", gotOllama)
	}

	gotLlama, err := registry.CheckHealth(context.Background(), Instance{
		ID: "llama-ext", TypeID: "llama.cpp", BaseURL: "http://127.0.0.1:8080",
	})
	if err != nil {
		t.Fatalf("llama.cpp CheckHealth failed: %v", err)
	}
	if !llamaAdapter.called || llamaAdapter.op.ID != HealthOperationID || llamaAdapter.op.Bindings[0].Path != "/health" {
		t.Fatalf("expected llama.cpp health probe to resolve native connector.health, got %#v", llamaAdapter.op)
	}
	if gotLlama.Connectivity != ConnectivityReachable || gotLlama.Readiness != ReadinessReady {
		t.Fatalf("unexpected llama.cpp health result: %#v", gotLlama)
	}
}

func TestExecutionRegistryCheckHealthValidatesInstanceAndContext(t *testing.T) {
	adapter := &testHealthAdapter{typeID: "llama.cpp"}
	registry, err := NewExecutionRegistry(BuiltinRegistry(), adapter)
	if err != nil {
		t.Fatal(err)
	}

	if _, err := registry.CheckHealth(context.Background(), Instance{
		ID: "remote", TypeID: "llama.cpp", BaseURL: "http://example.com:8080",
	}); err == nil {
		t.Fatal("remote URL must be rejected for health checks")
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := registry.CheckHealth(ctx, Instance{
		ID: "local", TypeID: "llama.cpp", BaseURL: "http://127.0.0.1:8080",
	}); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled context error = %v, want context.Canceled", err)
	}
	if adapter.called {
		t.Fatal("adapter should not be called on validation/context errors")
	}
}

func TestObservationStoreDefensiveCopiesAndMerging(t *testing.T) {
	store := NewObservationStore()
	inst := Instance{ID: "ollama-local", TypeID: "ollama"}
	t1 := time.Date(2026, 12, 10, 14, 0, 0, 0, time.UTC)
	t2 := t1.Add(time.Minute)

	store.RecordCapability(inst, CapabilityObservation{
		OperationID: ChatOperationID,
		State:       ObservedVerified,
		CheckedAt:   t1,
		Evidence:    "POST /api/chat",
	})

	recorded := store.RecordHealth(inst, HealthCheckResult{
		Connectivity: ConnectivityReachable,
		Readiness:    ReadinessNotReported,
		Version:      "0.40.18",
		Evidence:     "GET /api/version",
		Capabilities: []CapabilityObservation{
			{OperationID: VersionOperationID, State: ObservedVerified, Evidence: "GET /api/version"},
			{OperationID: HealthOperationID, State: ObservedDetected, Evidence: "GET /api/version (version-response-as-connectivity)"},
		},
	}, t2)

	// Mutating returned copy must not corrupt internal store.
	recorded.Capabilities[ChatOperationID] = CapabilityObservation{OperationID: ChatOperationID, State: ObservedUnavailable}

	got, ok := store.Get("ollama-local")
	if !ok {
		t.Fatal("expected stored observation")
	}
	if got.Connectivity != ConnectivityReachable || got.Version != "0.40.18" {
		t.Fatalf("unexpected observation: %#v", got)
	}
	if got.Capabilities[ChatOperationID].State != ObservedVerified {
		t.Fatalf("previously verified chat capability was lost or mutated: %#v", got.Capabilities[ChatOperationID])
	}
	if got.Capabilities[VersionOperationID].State != ObservedVerified || got.Capabilities[HealthOperationID].State != ObservedDetected {
		t.Fatalf("unexpected health capabilities: %#v", got.Capabilities)
	}

	// Failed health probe clears stale version and records unavailable without removing unrelated history.
	store.RecordHealth(inst, HealthCheckResult{
		Connectivity: ConnectivityUnreachable,
		Readiness:    ReadinessUnavailable,
		Evidence:     "GET /api/version",
		Detail:       "connection refused",
		Capabilities: []CapabilityObservation{
			{OperationID: VersionOperationID, State: ObservedUnavailable, Evidence: "GET /api/version", Detail: "connection refused"},
			{OperationID: HealthOperationID, State: ObservedUnavailable, Evidence: "GET /api/version", Detail: "connection refused"},
		},
	}, t2.Add(time.Minute))

	failed, ok := store.Get("ollama-local")
	if !ok || failed.Connectivity != ConnectivityUnreachable || failed.Version != "" {
		t.Fatalf("unexpected failed probe observation: %#v", failed)
	}

	store.Clear("ollama-local")
	if _, ok := store.Get("ollama-local"); ok {
		t.Fatal("expected Clear to remove observation")
	}
}
