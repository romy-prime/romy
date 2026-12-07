package connectors

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
)

type testExecutionAdapter struct {
	typeID  string
	called  bool
	input   json.RawMessage
	op      Operation
	output  json.RawMessage
	failure error
}

func (a *testExecutionAdapter) TypeID() string { return a.typeID }

func (a *testExecutionAdapter) Execute(_ context.Context, _ Instance, operation Operation, input json.RawMessage) (json.RawMessage, error) {
	a.called = true
	a.input = append(json.RawMessage(nil), input...)
	a.op = operation
	if a.failure != nil {
		return nil, a.failure
	}
	if a.output != nil {
		return append(json.RawMessage(nil), a.output...), nil
	}
	return json.RawMessage(`{"text":"accepted","done":true}`), nil
}

func executionTestDefinitions(t *testing.T) *Registry {
	t.Helper()
	registry, err := NewRegistry(
		Definition{
			ID: "example", DefinitionVersion: "1",
			Operations: []Operation{
				{
					ID:             "inference.generate",
					Support:        SupportNative,
					RequestSchema:  &SchemaReference{ID: GenerateRequestSchemaID, Version: GenerateSchemaVersion},
					ResponseSchema: &SchemaReference{ID: GenerateResponseSchemaID, Version: GenerateSchemaVersion},
					Bindings:       []NativeBinding{{Protocol: "http-json", Method: "POST", Path: "/generate"}},
				},
				{ID: "inference.chat", Support: SupportNative, Bindings: []NativeBinding{{Protocol: "http-json", Method: "POST", Path: "/chat"}}},
				{ID: "inference.embed", Support: SupportConditional, Bindings: []NativeBinding{{Protocol: "http-json", Method: "POST", Path: "/embed"}}},
				{ID: "resource.models.install", Support: SupportUnsupported},
			},
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	return registry
}

func TestExecutionRegistryDispatchesDeclaredOperations(t *testing.T) {
	adapter := &testExecutionAdapter{typeID: " EXAMPLE "}
	registry, err := NewExecutionRegistry(executionTestDefinitions(t), adapter)
	if err != nil {
		t.Fatal(err)
	}

	input := json.RawMessage(`{"model":"demo","prompt":"hello"}`)
	output, err := registry.Execute(context.Background(), Instance{
		ID: "local", TypeID: "Example", BaseURL: "http://127.0.0.1:8080",
	}, "inference.generate", input)
	if err != nil {
		t.Fatal(err)
	}
	if !adapter.called {
		t.Fatal("registered adapter was not called")
	}
	if string(adapter.input) != string(input) {
		t.Fatalf("adapter input = %s, want %s", adapter.input, input)
	}
	if adapter.op.ID != "inference.generate" {
		t.Fatalf("adapter operation = %q", adapter.op.ID)
	}
	if string(output) != `{"text":"accepted","done":true}` {
		t.Fatalf("output = %s", output)
	}
	if got := registry.TypeIDs(); len(got) != 1 || got[0] != "example" {
		t.Fatalf("adapter type ids = %#v", got)
	}
}

func TestExecutionRegistryDoesNotAssumeConditionalOrUnsupportedSupport(t *testing.T) {
	adapter := &testExecutionAdapter{typeID: "example"}
	registry, err := NewExecutionRegistry(executionTestDefinitions(t), adapter)
	if err != nil {
		t.Fatal(err)
	}
	instance := Instance{ID: "local", TypeID: "example", BaseURL: "http://127.0.0.1:8080"}

	if _, err := registry.Execute(context.Background(), instance, "inference.embed", nil); err == nil {
		t.Fatal("conditional operation must require instance-specific verification")
	}
	if _, err := registry.Execute(context.Background(), instance, "resource.models.install", nil); err == nil {
		t.Fatal("unsupported operation must not be dispatched")
	}
	if _, err := registry.Execute(context.Background(), instance, "inference.chat", nil); err == nil {
		t.Fatal("native declaration without a common request/response contract must not be dispatched")
	}
	if adapter.called {
		t.Fatal("adapter was called for an operation that was not eligible for dispatch")
	}
}

func TestExecutionRegistryValidatesTypedGenerateRequestAndResponse(t *testing.T) {
	instance := Instance{ID: "local", TypeID: "example", BaseURL: "http://127.0.0.1:8080"}

	requestAdapter := &testExecutionAdapter{typeID: "example"}
	requestRegistry, err := NewExecutionRegistry(executionTestDefinitions(t), requestAdapter)
	if err != nil {
		t.Fatal(err)
	}
	invalidRequest := json.RawMessage(`{"model":"demo","prompt":"hello","unexpected":true}`)
	if _, err := requestRegistry.Execute(context.Background(), instance, "inference.generate", invalidRequest); err == nil {
		t.Fatal("request fields outside the typed common schema must be rejected")
	}
	if requestAdapter.called {
		t.Fatal("adapter was called with a request that failed schema validation")
	}

	responseAdapter := &testExecutionAdapter{
		typeID: "example",
		output: json.RawMessage(`{"text":"missing required done field"}`),
	}
	responseRegistry, err := NewExecutionRegistry(executionTestDefinitions(t), responseAdapter)
	if err != nil {
		t.Fatal(err)
	}
	validRequest := json.RawMessage(`{"model":"demo","prompt":"hello"}`)
	if _, err := responseRegistry.Execute(context.Background(), instance, "inference.generate", validRequest); err == nil {
		t.Fatal("response missing a required schema field must be rejected")
	}
	if !responseAdapter.called {
		t.Fatal("valid request was not dispatched to the adapter")
	}
}

func TestExecutionRegistryRejectsMissingAdapterAndUnknownOperation(t *testing.T) {
	definitions := executionTestDefinitions(t)
	registry, err := NewExecutionRegistry(definitions)
	if err != nil {
		t.Fatal(err)
	}
	instance := Instance{ID: "local", TypeID: "example", BaseURL: "http://127.0.0.1:8080"}
	if _, err := registry.Execute(context.Background(), instance, "inference.generate", nil); err == nil {
		t.Fatal("expected missing adapter error")
	}

	adapter := &testExecutionAdapter{typeID: "example"}
	registry, err = NewExecutionRegistry(definitions, adapter)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := registry.Execute(context.Background(), instance, "missing.operation", nil); err == nil {
		t.Fatal("expected unknown operation error")
	}
	if adapter.called {
		t.Fatal("adapter was called for an unknown operation")
	}
}

func TestExecutionRegistryValidatesInputAndInstance(t *testing.T) {
	adapter := &testExecutionAdapter{typeID: "example"}
	registry, err := NewExecutionRegistry(executionTestDefinitions(t), adapter)
	if err != nil {
		t.Fatal(err)
	}
	instance := Instance{ID: "local", TypeID: "example", BaseURL: "file:///tmp/connector"}
	if _, err := registry.Execute(context.Background(), instance, "inference.generate", nil); err == nil {
		t.Fatal("expected invalid base URL error")
	}

	instance.BaseURL = "http://example.com:8080"
	if _, err := registry.Execute(context.Background(), instance, "inference.generate", nil); err == nil {
		t.Fatal("remote service execution must be rejected")
	}
	instance.BaseURL = "http://127.0.0.1:8080"
	if _, err := registry.Execute(context.Background(), instance, "inference.generate", json.RawMessage(`{"x":`)); err == nil {
		t.Fatal("expected invalid JSON input error")
	}
	if adapter.called {
		t.Fatal("adapter was called for an invalid request")
	}
}

func TestExecutionRegistryPropagatesContext(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	adapter := &testExecutionAdapter{typeID: "example"}
	registry, err := NewExecutionRegistry(executionTestDefinitions(t), adapter)
	if err != nil {
		t.Fatal(err)
	}
	instance := Instance{ID: "local", TypeID: "example", BaseURL: "http://127.0.0.1:8080"}
	if _, err := registry.Execute(ctx, instance, "inference.generate", nil); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled context error = %v", err)
	}
	if adapter.called {
		t.Fatal("adapter was called with a cancelled context")
	}
}

func TestExecutionRegistryRejectsDuplicateAndUnknownAdapters(t *testing.T) {
	definitions := executionTestDefinitions(t)
	first := &testExecutionAdapter{typeID: "example"}
	if _, err := NewExecutionRegistry(definitions, first, &testExecutionAdapter{typeID: "EXAMPLE"}); err == nil {
		t.Fatal("expected duplicate adapter error")
	}
	if _, err := NewExecutionRegistry(definitions, &testExecutionAdapter{typeID: "missing"}); err == nil {
		t.Fatal("expected adapter without definition error")
	}
}

func TestExecutionRegistryRejectsInvalidAdapterOutputAndPropagatesErrors(t *testing.T) {
	instance := Instance{ID: "local", TypeID: "example", BaseURL: "http://127.0.0.1:8080"}

	invalid := &testExecutionAdapter{typeID: "example", output: json.RawMessage("not-json")}
	registry, err := NewExecutionRegistry(executionTestDefinitions(t), invalid)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := registry.Execute(context.Background(), instance, "inference.generate", json.RawMessage(`{"model":"demo","prompt":"hello"}`)); err == nil {
		t.Fatal("expected invalid adapter response error")
	}

	wantErr := errors.New("native request failed")
	failing := &testExecutionAdapter{typeID: "example", failure: wantErr}
	registry, err = NewExecutionRegistry(executionTestDefinitions(t), failing)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := registry.Execute(context.Background(), instance, "inference.generate", json.RawMessage(`{"model":"demo","prompt":"hello"}`)); !errors.Is(err, wantErr) {
		t.Fatalf("adapter error = %v, want %v", err, wantErr)
	}
}
