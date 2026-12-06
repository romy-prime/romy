package storage

import (
	"context"
	"sync/atomic"
	"testing"
	"time"
)

func TestCoordinatorSerializesSameStoreAndAllowsDifferentStores(t *testing.T) {
	coordinator := NewCoordinator(t.TempDir())
	firstRelease, err := coordinator.Acquire(context.Background(), "ollama:/models")
	if err != nil {
		t.Fatal(err)
	}
	defer firstRelease()

	acquired := make(chan struct{})
	go func() {
		release, acquireErr := coordinator.Acquire(context.Background(), "ollama:/models")
		if acquireErr == nil {
			close(acquired)
			release()
		}
	}()
	select {
	case <-acquired:
		t.Fatal("second writer acquired the same store concurrently")
	case <-time.After(75 * time.Millisecond):
	}

	differentRelease, err := coordinator.Acquire(context.Background(), "comfyui:/models")
	if err != nil {
		t.Fatalf("different provider store should not be blocked: %v", err)
	}
	differentRelease()

	firstRelease()
	select {
	case <-acquired:
	case <-time.After(time.Second):
		t.Fatal("waiting writer did not acquire store after release")
	}
}

func TestCoordinatorWaitCanBeCancelled(t *testing.T) {
	coordinator := NewCoordinator(t.TempDir())
	release, err := coordinator.Acquire(context.Background(), "ollama:/models")
	if err != nil {
		t.Fatal(err)
	}
	defer release()

	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	if _, err := coordinator.Acquire(ctx, "ollama:/models"); err == nil {
		t.Fatal("expected waiting lock acquisition to honor context cancellation")
	}
}

func TestCoordinatorConcurrentDifferentKeys(t *testing.T) {
	coordinator := NewCoordinator(t.TempDir())
	var active atomic.Int32
	var maxActive atomic.Int32
	var done = make(chan struct{}, 2)
	for _, key := range []string{"store-a", "store-b"} {
		go func(key string) {
			release, err := coordinator.Acquire(context.Background(), key)
			if err == nil {
				v := active.Add(1)
				for {
					old := maxActive.Load()
					if v <= old || maxActive.CompareAndSwap(old, v) {
						break
					}
				}
				time.Sleep(20 * time.Millisecond)
				active.Add(-1)
				release()
			}
			done <- struct{}{}
		}(key)
	}
	<-done
	<-done
	if maxActive.Load() != 2 {
		t.Fatalf("different stores should permit concurrent operations; max active=%d", maxActive.Load())
	}
}

func TestCoordinatorPersistentLockCoordinatesSeparateCoreInstances(t *testing.T) {
	lockDir := t.TempDir()
	first := NewCoordinator(lockDir)
	second := NewCoordinator(lockDir)
	releaseFirst, err := first.Acquire(context.Background(), "ollama:/shared/models")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	if _, err := second.Acquire(ctx, "ollama:/shared/models"); err == nil {
		t.Fatal("second coordinator acquired a persistent store lock held by the first")
	}
	releaseFirst()
	releaseSecond, err := second.Acquire(context.Background(), "ollama:/shared/models")
	if err != nil {
		t.Fatalf("second coordinator did not acquire lock after release: %v", err)
	}
	releaseSecond()
}
