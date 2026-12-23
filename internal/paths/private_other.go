//go:build !windows

package paths

import "os"

func ensurePrivateDir(path string) error { return os.MkdirAll(path, 0700) }
