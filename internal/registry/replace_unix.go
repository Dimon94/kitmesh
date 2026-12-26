//go:build !windows

package registry

import (
	"os"
	"path/filepath"
)

func replaceFile(from, to string) (bool, error) {
	if err := os.Rename(from, to); err != nil {
		return false, err
	}
	dir, err := os.Open(filepath.Dir(to))
	if err != nil {
		return true, err
	}
	defer dir.Close()
	return true, dir.Sync()
}
