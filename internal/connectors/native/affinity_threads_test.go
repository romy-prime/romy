package native

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func TestParseCPUList(t *testing.T) {
	cases := []struct {
		in   string
		want []int
	}{
		{"8-15", []int{8, 9, 10, 11, 12, 13, 14, 15}},
		{"8-10,24-26", []int{8, 9, 10, 24, 25, 26}},
		{"0,2,4", []int{0, 2, 4}},
		{"", nil},
	}
	for _, tc := range cases {
		got := parseCPUList(tc.in)
		if !reflect.DeepEqual(got, tc.want) {
			t.Errorf("parseCPUList(%q) = %v, want %v", tc.in, got, tc.want)
		}
	}
}

func TestDetectAllowedPhysicalCoresDeduplicatesSMT(t *testing.T) {
	tmp := t.TempDir()
	// Simulate 8 physical cores (8-15) + their 8 SMT siblings (24-31) sharing core_id 0..7.
	sysCPU := filepath.Join(tmp, "cpu")
	for i := 0; i < 8; i++ {
		for _, logical := range []int{8 + i, 24 + i} {
			topo := filepath.Join(sysCPU, fmt.Sprintf("cpu%d", logical), "topology")
			if err := os.MkdirAll(topo, 0o755); err != nil {
				t.Fatal(err)
			}
			_ = os.WriteFile(filepath.Join(topo, "physical_package_id"), []byte("0\n"), 0o644)
			_ = os.WriteFile(filepath.Join(topo, "core_id"), []byte(fmt.Sprintf("%d\n", i)), 0o644)
		}
	}

	statusSMT := filepath.Join(tmp, "status-smt")
	_ = os.WriteFile(statusSMT, []byte("Name:\tromy-core\nCpus_allowed_list:\t8-15,24-31\n"), 0o644)
	if got := detectAllowedPhysicalCores(statusSMT, sysCPU); got != 8 {
		t.Fatalf("expected 8 physical cores for 8-15,24-31, got %d", got)
	}

	statusPhys := filepath.Join(tmp, "status-phys")
	_ = os.WriteFile(statusPhys, []byte("Name:\tromy-core\nCpus_allowed_list:\t8-15\n"), 0o644)
	if got := detectAllowedPhysicalCores(statusPhys, sysCPU); got != 8 {
		t.Fatalf("expected 8 physical cores for 8-15, got %d", got)
	}
}

func TestInjectOllamaAffinityThreadsPreservesExplicitOverride(t *testing.T) {
	out, err := injectOllamaAffinityThreads([]byte(`{"model":"devstral:latest","stream":true}`))
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	if err := json.Unmarshal(out, &m); err != nil {
		t.Fatal(err)
	}
	opts, ok := m["options"].(map[string]any)
	if !ok || int(opts["num_thread"].(float64)) != AllowedPhysicalCores() {
		t.Fatalf("expected num_thread=%d, got %#v", AllowedPhysicalCores(), m["options"])
	}

	// Explicit override must not be overwritten.
	out2, err := injectOllamaAffinityThreads([]byte(`{"model":"devstral:latest","options":{"num_thread":4}}`))
	if err != nil {
		t.Fatal(err)
	}
	var m2 map[string]any
	_ = json.Unmarshal(out2, &m2)
	opts2 := m2["options"].(map[string]any)
	if int(opts2["num_thread"].(float64)) != 4 {
		t.Fatalf("expected explicit num_thread=4 preserved, got %#v", opts2)
	}
}
