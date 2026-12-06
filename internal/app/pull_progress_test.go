package app

import (
	"testing"

	"romy/internal/providers"
)

func TestPullProgressTrackerAggregatesDistinctLayers(t *testing.T) {
	tracker := newPullProgressTracker()

	completed, total := tracker.Observe(providers.PullProgress{
		Status: "downloading", Digest: "sha256:layer-a", Total: 100, Completed: 50,
	})
	if completed != 50 || total != 100 {
		t.Fatalf("first layer progress = %d/%d, want 50/100", completed, total)
	}

	completed, total = tracker.Observe(providers.PullProgress{
		Status: "downloading", Digest: "sha256:layer-b", Total: 300, Completed: 100,
	})
	if completed != 150 || total != 400 {
		t.Fatalf("combined progress = %d/%d, want 150/400", completed, total)
	}

	completed, total = tracker.Observe(providers.PullProgress{
		Status: "downloading", Digest: "sha256:layer-a", Total: 100, Completed: 100,
	})
	if completed != 200 || total != 400 {
		t.Fatalf("updated first layer progress = %d/%d, want 200/400", completed, total)
	}

	completed, total = tracker.Observe(providers.PullProgress{
		Status: "downloading", Digest: "sha256:layer-b", Total: 300, Completed: 300,
	})
	if completed != 400 || total != 400 {
		t.Fatalf("completed combined progress = %d/%d, want 400/400", completed, total)
	}
}

func TestPullProgressTrackerDoesNotDoubleCountRepeatedDigestEvents(t *testing.T) {
	tracker := newPullProgressTracker()
	events := []providers.PullProgress{
		{Status: "downloading", Digest: "sha256:layer-a", Total: 1000, Completed: 100},
		{Status: "downloading", Digest: "sha256:layer-a", Total: 1000, Completed: 600},
		{Status: "downloading", Digest: "sha256:layer-a", Total: 1000, Completed: 600},
	}
	wantCompleted := []int64{100, 600, 600}
	for i, event := range events {
		completed, total := tracker.Observe(event)
		if completed != wantCompleted[i] || total != 1000 {
			t.Fatalf("event %d progress = %d/%d, want %d/1000", i, completed, total, wantCompleted[i])
		}
	}
}

func TestPullProgressTrackerRetainsKnownProgressOnStatusOnlyEvents(t *testing.T) {
	tracker := newPullProgressTracker()
	tracker.Observe(providers.PullProgress{Status: "downloading", Digest: "sha256:layer-a", Total: 100, Completed: 100})
	completed, total := tracker.Observe(providers.PullProgress{Status: "verifying sha256 digest"})
	if completed != 100 || total != 100 {
		t.Fatalf("status-only event lost transfer totals: got %d/%d, want 100/100", completed, total)
	}
}
