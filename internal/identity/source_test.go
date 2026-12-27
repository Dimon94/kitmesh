package identity_test

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/Dimon94/kitmesh/internal/discovery"
	"github.com/Dimon94/kitmesh/internal/git"
	"github.com/Dimon94/kitmesh/internal/identity"
	p "github.com/Dimon94/kitmesh/internal/personal"
	"github.com/Dimon94/kitmesh/internal/testkit"
)

func sourceCatalog(t *testing.T, scan p.ScanResult) p.Catalog {
	t.Helper()
	if scan.Outcome != p.Complete {
		t.Fatal(scan.Issues)
	}
	c := identity.Resolve(scan, p.Records{}, p.LocalEvidence{})
	if len(c.Installations)+len(c.Projects)+len(c.Unattributed) != 0 {
		t.Fatalf("原件不应生成安装、项目或未归因行 %+v", c)
	}
	return c
}

func TestSourceCheckoutS1S2S4(t *testing.T) {
	l, tree := testkit.NewSource(t)
	root := string(tree.Root)
	c := sourceCatalog(t, discovery.ScanSource(tree.Root))
	if len(c.Skills) != 2 || !slices.Equal(c.Checkouts, []p.Checkout{tree}) {
		t.Fatal(c)
	}
	var selected []p.Original
	for _, name := range []string{"alpha", "beta"} {
		s := skill(t, c, p.SkillID{Source: tree.Source, RelativeDir: name})
		if s.Name != name || s.Description != "阅读 "+name+" 资源" || string(s.Dir) != filepath.Join(root, name) || !slices.Equal(s.Checkouts, c.Checkouts) {
			t.Fatal(s)
		}
		o, err := discovery.OriginalAt(s.Dir)
		if err != nil || o.Path != s.Dir || o.Anchor != nil {
			t.Fatal(o, err)
		}
		selected = append(selected, o)
	}
	testkit.Git(t, root, "switch", "-qc", "feature")
	testkit.Write(t, filepath.Join(root, "tools/alpha/SKILL.md"), "---\nname: alpha\ndescription: 分支工具\n---\n")
	testkit.Git(t, root, "add", "tools")
	testkit.Git(t, root, "commit", "-qm", "同名工具")
	c = sourceCatalog(t, discovery.ScanSource(tree.Root))
	sub := skill(t, c, p.SkillID{Source: tree.Source, RelativeDir: "tools/alpha"})
	if len(c.Skills) != 3 || sub.Name != "alpha" || sub.Description != "分支工具" || string(sub.Dir) != filepath.Join(root, "tools/alpha") {
		t.Fatal(c)
	}
	c = sourceCatalog(t, discovery.Scan(nil, selected))
	if len(c.Skills) != 2 || !slices.Equal(c.Checkouts, []p.Checkout{tree}) {
		t.Fatal(c)
	}
	for _, name := range []string{"alpha", "beta"} {
		s := skill(t, c, p.SkillID{Source: tree.Source, RelativeDir: name})
		doc, err := discovery.ReadScannedText(s.Dir, s.DirectoryID, "resource.txt")
		if err != nil || doc.Text != name+" 资源\n" {
			t.Fatal(doc, err)
		}
	}
	other := filepath.Join(l.Home, "other")
	testkit.Git(t, root, "worktree", "add", "-q", "--detach", other)
	o, err := discovery.OriginalAt(p.CanonicalPath(filepath.Join(other, "alpha")))
	if err != nil {
		t.Fatal(err)
	}
	c = sourceCatalog(t, discovery.Scan(nil, append(selected, o)))
	alpha := skill(t, c, p.SkillID{Source: tree.Source, RelativeDir: "alpha"})
	if len(c.Skills) != 2 || len(alpha.Checkouts) != 2 || !slices.Contains(alpha.Checkouts, tree) ||
		!slices.Contains(alpha.Checkouts, p.Checkout{Source: tree.Source, Root: p.CanonicalPath(other)}) {
		t.Fatal(c)
	}
	t.Logf("登记两项，未收录 tools/alpha，同一 alpha 保留 %v", alpha.Checkouts)
}

func TestSourceRootAndChangesS1S7(t *testing.T) {
	l := testkit.New(t)
	root := filepath.Join(l.Home, "repo")
	resource := filepath.Join(root, "resource.txt")
	testkit.Write(t, filepath.Join(root, "SKILL.md"), "---\ndescription: 根技能\n---\n")
	testkit.Write(t, resource, "初版")
	testkit.Repository(t, root, "https://EXAMPLE.invalid/org/root.git")
	g := git.New(l)
	read := func() (p.Entry, p.Facts) {
		t.Helper()
		scan := discovery.ScanSource(p.CanonicalPath(root))
		c := sourceCatalog(t, scan)
		s := skill(t, c, p.SkillID{Source: "example.invalid/org/root"})
		if len(scan.Entries) != 1 || len(c.Checkouts) != 1 || s.Dir != c.Checkouts[0].Root || scan.Entries[0].Fingerprint == "" {
			t.Fatal(scan)
		}
		f, err := g.Inspect(t.Context(), c.Checkouts[0])
		if err != nil {
			t.Fatal(err)
		}
		return scan.Entries[0], f
	}
	first, before := read()
	doc, err := discovery.ReadScannedText(first.Dir, first.DirectoryID, "resource.txt")
	if err != nil || doc.Text != "初版" || before.Dirty {
		t.Fatal(doc, err, before)
	}
	testkit.Git(t, root, "commit", "--allow-empty", "-qm", "仅换版本")
	same, next := read()
	if same.Fingerprint != first.Fingerprint || before.Head == next.Head || next.Dirty {
		t.Fatal("HEAD 与技能内容应分别核对", same, next)
	}
	testkit.Write(t, resource, "已改")
	changed, dirty := read()
	if !dirty.Dirty || changed.Fingerprint == first.Fingerprint {
		t.Fatal(changed, dirty)
	}
	if err := os.Rename(root, root+"-old"); err != nil {
		t.Fatal(err)
	}
	testkit.Git(t, l.Home, "clone", "-q", root+"-old", root)
	testkit.Git(t, root, "remote", "set-url", "origin", "https://example.invalid/org/root.git")
	replaced, fresh := read()
	if replaced.DirectoryID == first.DirectoryID || fresh.Identity.CommonDirID == next.Identity.CommonDirID || fresh.Head != next.Head {
		t.Fatal(replaced, fresh)
	}
	t.Logf("版本 %s → %s，资源改变使检出变脏，重建后同版目录身份不同", before.Head, next.Head)
}
