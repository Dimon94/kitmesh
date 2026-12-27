package discovery_test

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/Dimon94/kitmesh/internal/discovery"
	"github.com/Dimon94/kitmesh/internal/identity"
	p "github.com/Dimon94/kitmesh/internal/personal"
	"github.com/Dimon94/kitmesh/internal/testkit"
)

func TestOriginalAtLocalSourceS2S5S6S15(t *testing.T) {
	l := testkit.New(t)
	root := filepath.Join(l.Home, "library")
	a, b := filepath.Join(root, "first/demo"), filepath.Join(root, "second/demo")
	alias := filepath.Join(root, "alias")
	for _, dir := range []string{a, b} {
		testkit.Write(t, filepath.Join(dir, "SKILL.md"), markdown)
		testkit.Write(t, filepath.Join(dir, "asset"), dir)
	}
	must(t, os.Symlink(a, alias))
	scan := discovery.ScanLocalSource(l.Home, root)
	c := identity.Resolve(scan, p.Records{}, p.LocalEvidence{})
	if scan.Outcome != p.Complete || len(c.Skills) != 2 || len(c.Checkouts)+len(c.Installations) != 0 {
		t.Fatal(scan, c)
	}
	for i, dir := range []string{a, b} {
		s := c.Skills[i]
		if s.ID != (p.SkillID{Source: p.SourceKey(dir)}) || s.Name != "demo" || string(s.Dir) != dir {
			t.Fatal(s)
		}
	}
	original, err := discovery.OriginalAt(p.CanonicalPath(alias))
	must(t, err)
	if original.AsFound != a || string(original.Path) != a || original.Anchor == nil || original.Anchor.Inode == 0 || original.Anchor.Created == 0 {
		t.Fatal(original)
	}
	for _, input := range []string{alias, a} {
		s := discovery.ScanLocalSource(l.Home, input)
		if s.Outcome != p.Complete || len(s.Entries) != 1 || s.Entries[0].Dir != original.Path || s.Entries[0].DirectoryID != c.Skills[0].DirectoryID {
			t.Fatal(s)
		}
	}
	reopen := func() p.ScanResult { return discovery.Scan(nil, []p.Original{original}) }
	got := reopen()
	if got.Outcome != p.Complete || len(got.Entries) != 1 || got.Entries[0].Dir != original.Path || got.Entries[0].Fingerprint == "" {
		t.Fatal(got)
	}
	for _, dir := range []string{a, b} {
		data, err := os.ReadFile(filepath.Join(dir, "asset"))
		if err != nil || string(data) != dir {
			t.Fatal(dir, err)
		}
	}
	testkit.Write(t, filepath.Join(a, "asset"), "更新")
	if changed := discovery.ScanSource(original.Path); changed.Outcome != p.Complete || changed.Entries[0].Fingerprint == got.Entries[0].Fingerprint {
		t.Fatal(changed)
	}
	must(t, os.Rename(a, a+"-old"))
	if moved := reopen(); moved.Outcome != p.Failed || len(moved.Entries) != 0 {
		t.Fatal(moved)
	}
	testkit.Write(t, filepath.Join(a, "SKILL.md"), markdown)
	if replaced := reopen(); replaced.Outcome != p.Failed || len(replaced.Entries) != 0 {
		t.Fatal(replaced)
	}
	t.Logf("别名与原件共用 %s，重开核对锚点 %+v，移动或替换后拒绝旧登记", original.Path, *original.Anchor)
}

func TestSourceScopeS6S7(t *testing.T) {
	l, tree := testkit.NewSource(t)
	reject := func(scan p.ScanResult, reason string) {
		t.Helper()
		if scan.Outcome != p.Failed || len(scan.Entries) != 0 || len(scan.Issues) == 0 || scan.Issues[0].Path == "" || !strings.Contains(scan.Issues[0].Reason, reason) {
			t.Fatalf("应拒绝 %s，得到 %+v", reason, scan)
		}
		t.Log(scan.Issues[0])
	}
	local := func(path string) p.ScanResult { return discovery.ScanLocalSource(l.Home, path) }
	reject(local(string(tree.Root)), "Git")
	reject(local(filepath.Join(string(tree.Root), "alpha")), "Git")
	personal := filepath.Join(l.Home, ".codex/skills")
	must(t, os.MkdirAll(personal, 0700))
	for _, forbidden := range []string{filepath.VolumeName(l.Home) + string(filepath.Separator), l.Home, filepath.Dir(personal), personal} {
		link := filepath.Join(t.TempDir(), "alias")
		must(t, os.Symlink(forbidden, link))
		reject(local(forbidden), "请")
		reject(local(link), "请")
	}
	dir := filepath.Join(l.Home, "local")
	must(t, os.Mkdir(dir, 0700))
	reject(local(dir), "SKILL.md")
	if runtime.GOOS != "windows" && os.Geteuid() != 0 {
		must(t, os.Chmod(dir, 0))
		reject(local(dir), "打开")
		must(t, os.Chmod(dir, 0700))
		asset := filepath.Join(string(tree.Root), "alpha/resource.txt")
		must(t, os.Chmod(asset, 0))
		reject(discovery.ScanSource(tree.Root), "指纹")
		must(t, os.Chmod(asset, 0600))
	}
	link := filepath.Join(dir, "outside")
	must(t, os.Symlink(string(tree.Root), link))
	reject(local(dir), "范围")
	testkit.Write(t, filepath.Join(dir, "SKILL.md"), markdown)
	reject(local(dir), "范围")
	must(t, os.Remove(link))
	testkit.Write(t, filepath.Join(dir, ".kitmesh-managed.json"), "{}")
	reject(local(dir), "受管")
	if _, err := discovery.OriginalAt(p.CanonicalPath(dir)); err == nil {
		t.Fatal("投影不能作为原件")
	}
}
