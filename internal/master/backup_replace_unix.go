//go:build !windows

package master

import "os"

func atomicReplaceFile(src, dst string) error { return os.Rename(src, dst) }
