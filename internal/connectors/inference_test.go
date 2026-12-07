package connectors

import (
	"math"
	"testing"
)

func TestGenerateRequestValidation(t *testing.T) {
	valid := GenerateRequest{Model: "model:tag", Prompt: "complete this"}
	if err := valid.Validate(); err != nil {
		t.Fatalf("valid request rejected: %v", err)
	}
	cases := []struct {
		name string
		request GenerateRequest
	}{
		{name: "missing model", request: GenerateRequest{Prompt: "prompt"}},
		{name: "blank model", request: GenerateRequest{Model: "  ", Prompt: "prompt"}},
		{name: "missing prompt", request: GenerateRequest{Model: "model"}},
		{name: "blank prompt", request: GenerateRequest{Model: "model", Prompt: "  "}},
		{name: "negative temperature", request: func() GenerateRequest { v := -0.1; return GenerateRequest{Model: "m", Prompt: "p", Temperature: &v} }()},
		{name: "nan temperature", request: func() GenerateRequest { v := math.NaN(); return GenerateRequest{Model: "m", Prompt: "p", Temperature: &v} }()},
		{name: "top p above one", request: func() GenerateRequest { v := 1.1; return GenerateRequest{Model: "m", Prompt: "p", TopP: &v} }()},
		{name: "zero max tokens", request: func() GenerateRequest { v := 0; return GenerateRequest{Model: "m", Prompt: "p", MaxTokens: &v} }()},
		{name: "blank stop", request: GenerateRequest{Model: "m", Prompt: "p", Stop: []string{"END", " "}}},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			if err := test.request.Validate(); err == nil {
				t.Fatal("expected validation error")
			}
		})
	}
}
