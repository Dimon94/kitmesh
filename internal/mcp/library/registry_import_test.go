//go:build darwin || linux

package library

import (
	"os"
	"path/filepath"
	"testing"
)

func TestRegistryPrivateFiles(t *testing.T) {
	dir := t.TempDir()
	f, err := registryTemp(dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	l := library{path: filepath.Join(dir, "registry.json")}
	if failure := l.store(&registry{}); failure != nil {
		t.Fatal(failure)
	}
	for _, path := range []string{f.Name(), l.path} {
		info, err := os.Stat(path)
		if err != nil || info.Mode().Perm() != 0600 {
			t.Fatal("登记或临时文件权限不符")
		}
	}
}
