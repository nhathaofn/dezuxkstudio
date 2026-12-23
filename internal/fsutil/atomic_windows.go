//go:build windows

package fsutil

import (
	"errors"
	"os"
	"time"

	"golang.org/x/sys/windows"
)

// renameWithRetry retries os.Rename briefly on Windows when Defender or Search Indexer
// holds a transient sharing/access lock on the target or temp file.
func renameWithRetry(oldPath, newPath string) error {
	return retryMove(func() error { return os.Rename(oldPath, newPath) })
}
func retryMove(move func() error) error {
	backoffs := []time.Duration{
		15 * time.Millisecond,
		30 * time.Millisecond,
		60 * time.Millisecond,
		120 * time.Millisecond,
		240 * time.Millisecond,
	}
	var err error
	for i := 0; i <= len(backoffs); i++ {
		err = move()
		if err == nil {
			return nil
		}
		if !errors.Is(err, windows.ERROR_SHARING_VIOLATION) && !errors.Is(err, windows.ERROR_ACCESS_DENIED) {
			return err
		}
		if i < len(backoffs) {
			time.Sleep(backoffs[i])
		}
	}
	return err
}

// PublishNew moves a temporary file only if the destination is absent.
func PublishNew(src, dst string) error {
	a, e := windows.UTF16PtrFromString(src)
	if e != nil {
		return e
	}
	b, e := windows.UTF16PtrFromString(dst)
	if e != nil {
		return e
	}
	return retryMove(func() error { return windows.MoveFile(a, b) })
}
