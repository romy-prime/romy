package connectors

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
)

type inventoryTestAdapter struct {
	resources     []ModelResource
	err           error
	calls         int
	lastOperation Operation
}

func (a *inventoryTestAdapter) TypeID() string { return "inventory-test" }

func (a *inventoryTestAdapter) Execute(context.Context, Instance, Operation, json.RawMessage) (json.RawMessage, error) {
	return json.RawMessage(`{}`), nil
}

func (a *inventoryTestAdapter) ListModelResources(_ context.Context, _ Instance, operation Operation) ([]ModelResource, error) {
	a.calls++
	a.lastOperation = operation
	if a.err != nil {
		return nil, a.err
	}
	return append([]ModelResource(nil), a.resources...), nil
}

func inventoryDefinitions(t *testing.T, support Support) *Registry {
	t.Helper()
	registry, err := NewRegistry(Definition{
		ID: "inventory-test", DefinitionVersion: "1",
		Operations: []Operation{{
			ID: "resource.models.list", Support: support,
			Bindings: []NativeBinding{{Protocol: "http-json", Method: "GET", Path: "/models"}},
		}},
	})
	if err != nil {
		t.Fatal(err)
	}
	return registry
}

func TestExecutionRegistryListsReadOnlyModelResources(t *testing.T) {
	adapter := &inventoryTestAdapter{resources: []ModelResource{
		{ID: "z-model", SizeBytes: 20},
		{ID: "a-model", Name: "A model", SizeBytes: 10, ParameterCount: 100},
	}}
	registry, err := NewExecutionRegistry(inventoryDefinitions(t, SupportNative), adapter)
	if err != nil {
		t.Fatal(err)
	}
	resources, err := registry.ListModelResources(context.Background(), Instance{
		ID: "local", TypeID: "inventory-test", BaseURL: "http://127.0.0.1:8080",
	})
	if err != nil {
		t.Fatal(err)
	}
	if adapter.calls != 1 || len(resources) != 2 {
		t.Fatalf("inventory calls=%d resources=%#v", adapter.calls, resources)
	}
	if adapter.lastOperation.ID != "resource.models.list" ||
		len(adapter.lastOperation.Bindings) != 1 ||
		adapter.lastOperation.Bindings[0].Path != "/models" {
		t.Fatalf("adapter did not receive the resolved inventory binding: %#v", adapter.lastOperation)
	}
	if resources[0].ID != "a-model" || resources[0].Name != "A model" ||
		resources[1].ID != "z-model" || resources[1].Name != "z-model" {
		t.Fatalf("inventory was not normalized and sorted: %#v", resources)
	}
}

func TestExecutionRegistryRejectsUnverifiedOrInvalidInventory(t *testing.T) {
	instance := Instance{ID: "local", TypeID: "inventory-test", BaseURL: "http://127.0.0.1:8080"}

	conditionalAdapter := &inventoryTestAdapter{}
	conditional, err := NewExecutionRegistry(inventoryDefinitions(t, SupportConditional), conditionalAdapter)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := conditional.ListModelResources(context.Background(), instance); err == nil {
		t.Fatal("conditional inventory should require verification")
	}
	if conditionalAdapter.calls != 0 {
		t.Fatal("conditional inventory reached adapter")
	}

	invalidAdapter := &inventoryTestAdapter{resources: []ModelResource{{SizeBytes: 1}}}
	invalid, err := NewExecutionRegistry(inventoryDefinitions(t, SupportNative), invalidAdapter)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := invalid.ListModelResources(context.Background(), instance); err == nil {
		t.Fatal("inventory without model id should be rejected")
	}

	failingAdapter := &inventoryTestAdapter{err: errors.New("inventory unavailable")}
	failing, err := NewExecutionRegistry(inventoryDefinitions(t, SupportNative), failingAdapter)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := failing.ListModelResources(context.Background(), instance); err == nil {
		t.Fatal("adapter inventory error should propagate")
	}
}
