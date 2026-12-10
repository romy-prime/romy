package connectors

import (
	"errors"
	"testing"
)

func TestObserveLocalPassiveNeverContactsEndpoints(t *testing.T) {
	results := ObserveLocalPassive(DiscoverOptions{
		ObservedPorts: []int{11434, 8080, 8188, 9999, 8092},
		ExcludePorts:  []int{8092},
		LookPath: func(name string) (string, error) {
			if name == "ollama" {
				return "/usr/bin/ollama", nil
			}
			return "", errors.New("not found")
		},
	})

	if len(results) != 4 {
		t.Fatalf("expected 3 hinted listeners + 1 binary = 4 observations, got %d: %#v", len(results), results)
	}

	foundOllamaBin := false
	found11434 := false
	for _, r := range results {
		if r.Port == 9999 || r.Port == 8092 {
			t.Fatalf("unexpected port in passive observation: %#v", r)
		}
		if r.Kind == "ollama" && r.BinaryPath == "/usr/bin/ollama" {
			foundOllamaBin = true
		}
		if r.Port == 11434 && r.Ownership == "unowned" {
			found11434 = true
		}
	}
	if !foundOllamaBin || !found11434 {
		t.Fatalf("missing expected passive observations: %#v", results)
	}
}
