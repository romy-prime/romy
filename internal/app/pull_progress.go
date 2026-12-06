package app

import (
	"strings"

	"romy/internal/providers"
)

type pullLayerProgress struct {
	total     int64
	completed int64
}

// pullProgressTracker aggregates Ollama's per-layer transfer events into one
// job-level byte count. Repeated events for the same digest update that layer
// instead of being counted as additional data.
type pullProgressTracker struct {
	layers map[string]pullLayerProgress
}

func newPullProgressTracker() *pullProgressTracker {
	return &pullProgressTracker{layers: make(map[string]pullLayerProgress)}
}

func (t *pullProgressTracker) Observe(event providers.PullProgress) (completed, total int64) {
	if t.layers == nil {
		t.layers = make(map[string]pullLayerProgress)
	}

	if event.Total > 0 || event.Completed > 0 {
		key := strings.TrimSpace(event.Digest)
		if key == "" {
			// Most Ollama transfer events include a digest. Keep digestless
			// progress in a separate bucket rather than silently discarding it.
			key = "_undigested:" + strings.ToLower(strings.TrimSpace(event.Status))
			if key == "_undigested:" {
				key = "_undigested:unknown"
			}
		}

		layer := t.layers[key]
		if event.Total > 0 {
			layer.total = event.Total
		}
		if event.Completed > layer.completed {
			layer.completed = event.Completed
		}
		if layer.total > 0 && layer.completed > layer.total {
			layer.completed = layer.total
		}
		t.layers[key] = layer
	}

	for _, layer := range t.layers {
		completed += layer.completed
		total += layer.total
	}
	return completed, total
}
