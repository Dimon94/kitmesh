package discovery_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Dimon94/kitmesh/internal/discovery"
	"github.com/Dimon94/kitmesh/internal/testkit"
)

func TestProjectRoot(t *testing.T) {
	l := testkit.New(t)
	parent := filepath.Join(l.Home, ".claude")
	personal := filepath.Join(parent, "skills")
	target := filepath.Join(l.Home, "storage", "originals")
	project := filepath.Join(l.Home, ".claude-demo #1")
	for _, dir := range []string{parent, target, project} {
		must(t, os.MkdirAll(dir, 0700))
	}
	must(t, os.Symlink(target, personal))
	link := filepath.Join(l.Home, "link")
	must(t, os.Symlink(project, link))
	root, err := discovery.ProjectRoot(l.Home, link)
	if err != nil || root.AsFound != link || string(root.Path) != project {
		t.Fatalf("原见与规范路径不符 %+v %v", root, err)
	}

	file := filepath.Join(project, "file")
	testkit.Write(t, file, "")
	volume := filepath.VolumeName(l.Home) + string(filepath.Separator)
	reject := func(p string) {
		t.Helper()
		if got, err := discovery.ProjectRoot(l.Home, p); err == nil || got.Path != "" ||
			!strings.Contains(err.Error(), p) || !strings.Contains(err.Error(), "请") {
			t.Fatalf("应拒绝 %q，得到 %+v %v", p, got, err)
		}
	}
	for _, path := range []string{file, filepath.Join(l.Home, "gone"), "relative"} {
		reject(path)
	}
	for _, path := range []string{volume, l.Home, parent, personal, target, filepath.Dir(target)} {
		reject(path)
		alias := filepath.Join(t.TempDir(), "alias")
		must(t, os.Symlink(path, alias))
		reject(alias)
	}
	if files, err := os.ReadDir(l.ConfigDir); err != nil || len(files) != 0 {
		t.Fatalf("目录判定改变登记目录 %v %v", files, err)
	}
}
