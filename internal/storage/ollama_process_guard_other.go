//go:build !linux

package storage

import (
	"context"
	"errors"
)

func ensureNoOllamaProcessUsing(context.Context, string, string) error {
	return errors.New("safe offline Ollama store migration currently requires Linux process inspection")
}
