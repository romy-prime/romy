package app

import (
	"context"
	"strings"
	"testing"
)

func TestRunAgentRejectsInvalidGoalBeforeServiceAccess(t *testing.T) {
	var service *Service
	if _, err := service.RunAgent(context.Background(), AgentRunRequest{}); err == nil {
		t.Fatal("expected empty goal to be rejected")
	}
	if _, err := service.RunAgent(context.Background(), AgentRunRequest{Goal: strings.Repeat("x", 4001)}); err == nil {
		t.Fatal("expected oversized goal to be rejected")
	}
}

func TestFirstNonEmptyReturnsFirstTrimmedValue(t *testing.T) {
	if got := firstNonEmpty("", "  ", " source "); got != "source" {
		t.Fatalf("firstNonEmpty() = %q, want %q", got, "source")
	}
}

func TestFirstNonEmptyReturnsEmptyWhenNoValueExists(t *testing.T) {
	if got := firstNonEmpty("", "  "); got != "" {
		t.Fatalf("firstNonEmpty() = %q, want empty string", got)
	}
}
