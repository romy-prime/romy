package app

import (
	"strings"
	"testing"

	"romy/internal/config"
)

func TestComputeBackendDisplayTagsPreservesNameAndAddsComputeAndPipelineTags(t *testing.T) {
	cases := []struct {
		name        string
		backend     config.Backend
		runtime     *config.ProviderRuntime
		wantCompute string
		wantPipes   []string
	}{
		{
			name: "explicit cuda llama.cpp",
			backend: config.Backend{
				ID: "llama-cuda", Name: "Llama Server (:8080)", Provider: "llama.cpp",
				BaseURL: "http://127.0.0.1:8080", ExecutionTarget: "cuda",
			},
			wantCompute: "CUDA",
			wantPipes:   []string{"Chat", "Code", "Text"},
		},
		{
			name: "ollama gpu with CUDA_VISIBLE_DEVICES hint",
			backend: config.Backend{
				ID: "ollama-11434", Name: "Legacy Ollama GPU slot (:11434)", Provider: "ollama",
				BaseURL: "http://127.0.0.1:11434", ExecutionTarget: "gpu",
			},
			runtime: &config.ProviderRuntime{
				BackendID:   "ollama-11434",
				Management:  "managed",
				Environment: map[string]string{"CUDA_VISIBLE_DEVICES": "0"},
			},
			wantCompute: "GPU/CUDA",
			wantPipes:   []string{"Chat", "Code", "Text"},
		},
		{
			name: "ollama igpu with ROCR_VISIBLE_DEVICES hint",
			backend: config.Backend{
				ID: "ollama-11435", Name: "Legacy Ollama iGPU slot (:11435)", Provider: "ollama",
				BaseURL: "http://127.0.0.1:11435", ExecutionTarget: "igpu",
			},
			runtime: &config.ProviderRuntime{
				BackendID:   "ollama-11435",
				Management:  "managed",
				Environment: map[string]string{"ROCR_VISIBLE_DEVICES": "0"},
			},
			wantCompute: "iGPU/ROCm",
			wantPipes:   []string{"Chat", "Code", "Text"},
		},
		{
			name: "ollama cpu",
			backend: config.Backend{
				ID: "ollama-11436", Name: "Legacy Ollama CPU slot (:11436)", Provider: "ollama",
				BaseURL: "http://127.0.0.1:11436", ExecutionTarget: "cpu",
			},
			wantCompute: "CPU",
			wantPipes:   []string{"Chat", "Code", "Text"},
		},
		{
			name: "comfyui cuda image pipeline",
			backend: config.Backend{
				ID: "comfy-cuda", Name: "ComfyUI Local (:8188)", Provider: "comfyui",
				BaseURL: "http://127.0.0.1:8188", ExecutionTarget: "cuda",
			},
			wantCompute: "CUDA",
			wantPipes:   []string{"Image"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			tags := computeBackendDisplayTags(tc.backend, tc.runtime)
			if tags.ComputeTag != tc.wantCompute {
				t.Fatalf("compute_tag = %q, want %q", tags.ComputeTag, tc.wantCompute)
			}
			if !strings.HasPrefix(tags.DisplayLabel, tc.backend.Name) {
				t.Fatalf("display_label %q must preserve original name %q", tags.DisplayLabel, tc.backend.Name)
			}
			if !strings.Contains(tags.DisplayLabel, tc.wantCompute) {
				t.Fatalf("display_label %q missing compute tag %q", tags.DisplayLabel, tc.wantCompute)
			}
			for _, pipe := range tc.wantPipes {
				if !strings.Contains(tags.DisplayLabel, pipe) {
					t.Fatalf("display_label %q missing pipeline tag %q", tags.DisplayLabel, pipe)
				}
			}
		})
	}
}
