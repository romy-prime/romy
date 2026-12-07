package jobs

import (
	"sync"
	"sync/atomic"
	"testing"
)

func TestCreateModelPullIsAtomic(t *testing.T) {
	m, err := NewManager("")
	if err != nil {
		t.Fatal(err)
	}

	const callers = 24
	var successes atomic.Int32
	var wg sync.WaitGroup
	for i := 0; i < callers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := m.CreateModelPull(Job{
				Type:      "model.install",
				Name:      "Download llama3.2",
				BackendID: "ollama-gpu",
				Model:     "llama3.2",
			})
			if err == nil {
				successes.Add(1)
			}
		}()
	}
	wg.Wait()

	if got := successes.Load(); got != 1 {
		t.Fatalf("expected exactly one active pull job, got %d", got)
	}
	if jobs := m.List("queued", 100); len(jobs) != 1 {
		t.Fatalf("expected one queued job, got %d", len(jobs))
	}
	if !m.HasActiveBackendJobs("ollama-gpu") {
		t.Fatal("expected backend to report an active job")
	}
}

func TestCreateModelPullAllowsRetryAfterCompletion(t *testing.T) {
	m, err := NewManager("")
	if err != nil {
		t.Fatal(err)
	}
	first, err := m.CreateModelPull(Job{Type: "model.install", BackendID: "ollama", Model: "mistral"})
	if err != nil {
		t.Fatal(err)
	}
	if err := m.Update(first.ID, func(j *Job) { j.Status = "failed" }); err != nil {
		t.Fatal(err)
	}
	if _, err := m.CreateModelPull(Job{Type: "model.install", BackendID: "ollama", Model: "mistral"}); err != nil {
		t.Fatalf("expected retry to be allowed after completion: %v", err)
	}
}

func TestRestartMarksCancellingJobsInterrupted(t *testing.T) {
	path := t.TempDir() + "/jobs.json"
	m, err := NewManager(path)
	if err != nil {
		t.Fatal(err)
	}
	job, err := m.CreateModelPull(Job{Type: "model.install", BackendID: "ollama", Model: "large-model"})
	if err != nil {
		t.Fatal(err)
	}
	if err := m.Update(job.ID, func(j *Job) { j.Status = "cancelling" }); err != nil {
		t.Fatal(err)
	}

	restarted, err := NewManager(path)
	if err != nil {
		t.Fatal(err)
	}
	got, ok := restarted.Get(job.ID)
	if !ok {
		t.Fatal("job missing after restart")
	}
	if got.Status != "failed" || got.FinishedAt.IsZero() {
		t.Fatalf("expected interrupted job to be marked failed, got %#v", got)
	}
}

func TestCreateModelPullDeduplicatesAcrossBackendsSharingStore(t *testing.T) {
	m, err := NewManager("")
	if err != nil {
		t.Fatal(err)
	}
	first, err := m.CreateModelPull(Job{Type: "model.install", BackendID: "ollama-gpu", Model: "qwen2.5:0.5b", StoreID: "ollama-primary"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m.CreateModelPull(Job{Type: "model.install", BackendID: "ollama-cpu", Model: "qwen2.5:0.5b", StoreID: "ollama-primary"}); err == nil {
		t.Fatalf("expected cross-endpoint duplicate to be rejected; first job %s", first.ID)
	}
	if !m.HasActiveStoreModelPull("ollama-primary", "qwen2.5:0.5b") {
		t.Fatal("expected shared-store active pull lookup to find the job")
	}
}

func TestCreateModelPullDeduplicatesOllamaDefaultLatestTag(t *testing.T) {
	m, err := NewManager("")
	if err != nil {
		t.Fatal(err)
	}
	first, err := m.CreateModelPull(Job{
		Type: "model.install", BackendID: "ollama-gpu",
		Model: "dolphin-mixtral", StoreID: "ollama-primary",
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m.CreateModelPull(Job{
		Type: "model.install", BackendID: "ollama-cpu",
		Model: "dolphin-mixtral:latest", StoreID: "ollama-primary",
	}); err == nil {
		t.Fatalf("expected default-tag duplicate to be rejected; first job %s", first.ID)
	}
	if !m.HasActiveStoreModelPull("ollama-primary", "dolphin-mixtral:latest") {
		t.Fatal("expected tagged lookup to find untagged active Ollama pull")
	}
}

func TestCreateModelPullAllowsSameModelInDifferentStores(t *testing.T) {
	m, err := NewManager("")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m.CreateModelPull(Job{Type: "model.install", BackendID: "ollama-a", Model: "mistral", StoreID: "store-a"}); err != nil {
		t.Fatal(err)
	}
	if _, err := m.CreateModelPull(Job{Type: "model.install", BackendID: "ollama-b", Model: "mistral", StoreID: "store-b"}); err != nil {
		t.Fatalf("different physical stores should not block each other: %v", err)
	}
}
