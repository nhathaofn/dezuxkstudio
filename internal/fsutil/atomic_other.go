//go:build !windows

package fsutil

import "os"

func renameWithRetry(oldPath, newPath string) error {
	return os.Rename(oldPath, newPath)
}

// PublishNew links a complete temporary file without replacing a concurrent destination.
func PublishNew(src, dst string) error {
	if err := os.Link(src, dst); err != nil {
		return err
	}
	return os.Remove(src)
}
