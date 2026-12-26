package registry

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Dimon94/kitmesh/internal/discovery"
	"github.com/Dimon94/kitmesh/internal/testkit"
)

func TestDurabilityUnconfirmed(t *testing.T) {
	l := testkit.New(t)
	r := New(l)
	if _, err := r.Load(); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(l.Home, "new")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	root, err := discovery.ProjectRoot(l.Home, dir)
	if err != nil {
		t.Fatal(err)
	}
	r.replace = func(from, to string) (bool, error) {
		if err := os.Rename(from, to); err != nil {
			return false, err
		}
		return true, errors.New("fsync failed")
	}
	got, err := r.Commit(AddProject(root))
	if err == nil || !strings.Contains(err.Error(), "重新读取") || len(got.ProjectRoots) != 0 {
		t.Fatalf("持久化未确认时返回 %+v %v", got, err)
	}
	t.Log(err)
	got, err = r.Load()
	if err != nil || len(got.ProjectRoots) != 1 || got.ProjectRoots[0] != root {
		t.Fatalf("没有读到实际替换结果 %+v %v", got, err)
	}
}
