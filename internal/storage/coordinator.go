package storage

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
)

// Coordinator serializes mutations of one provider-owned model store. It uses
// an in-process queue plus an advisory lock file, so multiple Romy Core
// processes using the same state directory also coordinate their writes.
type Coordinator struct {
	mu      sync.Mutex
	locks   map[string]chan struct{}
	lockDir string
}

// NewCoordinator optionally receives a persistent lock directory. Production
// Core passes a directory beneath its state root; tests and ephemeral callers
// may omit it and use in-process coordination only.
func NewCoordinator(lockDirs ...string) *Coordinator {
	lockDir := ""
	if len(lockDirs) > 0 {
		lockDir = strings.TrimSpace(lockDirs[0])
	}
	return &Coordinator{locks: make(map[string]chan struct{}), lockDir: lockDir}
}

// Acquire waits until the named store is available. The returned release
// function must be called exactly once. Waiting is cancellable, including while
// waiting for another Core process to release its advisory file lock.
func (c *Coordinator) Acquire(ctx context.Context, key string) (func(), error) {
	key = strings.TrimSpace(key)
	if key == "" {
		return nil, ErrEmptyStoreKey
	}
	c.mu.Lock()
	if c.locks == nil {
		c.locks = make(map[string]chan struct{})
	}
	lock := c.locks[key]
	if lock == nil {
		lock = make(chan struct{}, 1)
		c.locks[key] = lock
	}
	c.mu.Unlock()

	select {
	case lock <- struct{}{}:
	case <-ctx.Done():
		return nil, ctx.Err()
	}

	var lockFile *os.File
	if c.lockDir != "" {
		var err error
		lockFile, err = c.openLockFile(key)
		if err == nil {
			err = lockPersistentFile(ctx, lockFile)
		}
		if err != nil {
			if lockFile != nil {
				_ = lockFile.Close()
			}
			<-lock
			return nil, err
		}
	}

	var once sync.Once
	return func() {
		once.Do(func() {
			if lockFile != nil {
				_ = unlockPersistentFile(lockFile)
				_ = lockFile.Close()
			}
			<-lock
		})
	}, nil
}

func (c *Coordinator) openLockFile(key string) (*os.File, error) {
	if err := os.MkdirAll(c.lockDir, 0o750); err != nil {
		return nil, fmt.Errorf("create model-store lock directory: %w", err)
	}
	sum := sha256.Sum256([]byte(key))
	path := filepath.Join(c.lockDir, hex.EncodeToString(sum[:])+".lock")
	file, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, fmt.Errorf("open model-store lock file: %w", err)
	}
	return file, nil
}

var ErrEmptyStoreKey = errEmptyStoreKey{}

type errEmptyStoreKey struct{}

func (errEmptyStoreKey) Error() string { return "model-store coordination key is empty" }

var errPersistentLockUnsupported = errors.New("persistent model-store locks are unsupported on this operating system")
