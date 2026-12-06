//go:build !linux

package storage

import "os"

func filesystemObjectIdentity(os.FileInfo) (device, inode uint64, ok bool) {
	return 0, 0, false
}
