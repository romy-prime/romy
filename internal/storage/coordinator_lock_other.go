//go:build !aix && !darwin && !dragonfly && !freebsd && !linux && !netbsd && !openbsd && !solaris

package storage

import (
	"context"
	"os"
)

func lockPersistentFile(context.Context, *os.File) error { return errPersistentLockUnsupported }
func unlockPersistentFile(*os.File) error                { return nil }
