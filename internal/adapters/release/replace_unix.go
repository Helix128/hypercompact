//go:build !windows

package release

import "os"

func replaceExecutable(staged, dst string) error { return os.Rename(staged, dst) }
