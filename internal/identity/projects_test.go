package identity_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Dimon94/kitmesh/internal/discovery"
	"github.com/Dimon94/kitmesh/internal/identity"
	p "github.com/Dimon94/kitmesh/internal/personal"
	"github.com/Dimon94/kitmesh/internal/readmodel"
	"github.com/Dimon94/kitmesh/internal/registry"
	"github.com/Dimon94/kitmesh/internal/testkit"
)

func TestProjectWorktreesS3S10S12(t *testing.T) {
	l := testkit.New(t)
	main := filepath.Join(l.Home, "main")
	a, b, clone := filepath.Join(l.Home, "a"), filepath.Join(l.Home, "b"), filepath.Join(l.Home, "clone")
	const origin = "https://example.invalid/user/library.git"
	const header = "---\nname: release\ndescription: 原文\n---\n"
	const relative = ".agents/skills/release"
	for _, root := range []string{main, filepath.Join(main, "web")} {
		testkit.Write(t, filepath.Join(root, relative, "SKILL.md"), header+"original")
	}
	testkit.Repository(t, main, origin)
	for _, root := range []string{b, a} {
		testkit.Git(t, main, "worktree", "add", "--detach", root)
	}
	testkit.Git(t, l.Home, "clone", "-q", main, clone)
	testkit.Git(t, clone, "remote", "set-url", "origin", origin)
	for _, root := range []string{main, a, b, clone} {
		testkit.Write(t, filepath.Join(root, relative, "SKILL.md"), header+root)
	}
	before := testkit.Git(t, main, "status", "--porcelain")
	file := filepath.Join(l.Home, ".claude.json")
	open := func(paths ...string) p.Catalog {
		t.Helper()
		projects := map[string]any{}
		for _, root := range paths {
			projects[root] = true
			if root != clone {
				projects[filepath.Join(root, "web")] = true
			}
		}
		data, err := json.Marshal(map[string]any{"projects": projects})
		if err != nil {
			t.Fatal(err)
		}
		testkit.Write(t, file, string(data))
		records, err := registry.New(l).Load()
		if err != nil {
			t.Fatal(err)
		}
		scan := discovery.ScanProjects(l.Home, records.ProjectRoots).WithPersonal(discovery.Scan(discovery.Roots(l.Home), records.Originals))
		if scan.Outcome != p.Complete {
			t.Fatal(scan.Issues)
		}
		c := identity.Resolve(scan, records, identity.ReadEvidence(l, scan, records))
		got, err := os.ReadFile(file)
		if err != nil || string(got) != string(data) {
			t.Fatal("宿主记录改变", err)
		}
		return c
	}
	for _, roots := range [][]string{{main, a, b, clone}, {a, b, clone}} {
		c := open(roots...)
		if len(c.Checkouts) != len(roots) || len(c.Projects) != 2*len(roots)-1 || len(c.Skills) != len(c.Projects) {
			t.Fatalf("物理检出或项目丢失 %+v", c)
		}
		want := []string{roots[0], filepath.Join(roots[0], "web"), clone}
		var visible []string
		for _, s := range c.Skills {
			workspace := string(s.Workspace)
			root := workspace
			if filepath.Base(root) == "web" {
				root = filepath.Dir(root)
			}
			checkout := p.Checkout{Root: p.CanonicalPath(root), Source: "example.invalid/user/library"}
			if !slices.Contains(c.Checkouts, checkout) || !slices.Equal(s.Checkouts, []p.Checkout{checkout}) || s.ID.Source != checkout.Source ||
				filepath.Join(root, s.ID.RelativeDir) != string(s.Dir) {
				t.Fatalf("实际检出串槽 %+v", s)
			}
			if c.Projects[s.Workspace].Representative != s.Workspace {
				continue
			}
			visible = append(visible, workspace)
			doc, err := readmodel.Reader(c, s.RowID, "")
			if err != nil || doc.Path != filepath.Join(workspace, relative, "SKILL.md") || len(doc.Installations) != 1 ||
				doc.Installations[0].Workspace != s.Workspace || (workspace == root && doc.Text != header+root) {
				t.Fatalf("工作区阅读目标错误 %+v %v", doc, err)
			}
		}
		slices.Sort(want)
		slices.Sort(visible)
		if !slices.Equal(want, visible) {
			t.Fatalf("代表错误 %v，要 %v", visible, want)
		}
		t.Logf("可见项目 %v，实际检出 %v", visible, c.Checkouts)
	}
	if c := open(); len(c.Projects)+len(c.Skills)+len(c.Checkouts) != 0 {
		t.Fatal("来源移除后仍有项目", c)
	}
	got, err := os.ReadFile(filepath.Join(main, relative, "SKILL.md"))
	if err != nil || string(got) != header+main || before == "" || before != testkit.Git(t, main, "status", "--porcelain") {
		t.Fatal("重开改变了工作树", err)
	}
}

func TestWorkspaceReadersS11(t *testing.T) {
	l := testkit.New(t)
	a := filepath.Join(l.Home, "project")
	b := filepath.Join(a, "web")
	r := registry.New(l)
	if _, err := r.Load(); err != nil {
		t.Fatal(err)
	}
	want := map[p.CanonicalPath]string{}
	for _, root := range []string{"", a, b} {
		dir := filepath.Join(l.Home, ".claude/skills/release")
		if root != "" {
			dir = filepath.Join(root, ".claude/skills/release")
		}
		want[p.CanonicalPath(root)] = dir
		testkit.Write(t, filepath.Join(dir, "SKILL.md"), "---\nname: release\ndescription: "+dir+"\n---\n"+dir)
		if root != "" {
			project, err := discovery.ProjectRoot(l.Home, root)
			if err != nil {
				t.Fatal(err)
			}
			if _, err = r.Commit(registry.AddProject(project)); err != nil {
				t.Fatal(err)
			}
		}
	}
	records, err := registry.New(l).Load()
	if err != nil {
		t.Fatal(err)
	}
	scan := discovery.ScanProjects(l.Home, records.ProjectRoots).WithPersonal(discovery.Scan(discovery.Roots(l.Home), records.Originals))
	c := identity.Resolve(scan, records, identity.ReadEvidence(l, scan, records))
	if len(c.Unattributed) != 3 || len(c.Installations) != 3 {
		t.Fatalf("嵌套项目或同名技能归属错误 %+v", c)
	}
	for _, row := range c.Unattributed {
		dir := want[row.Workspace]
		doc, err := readmodel.Reader(c, row.RowID, "")
		if err != nil || row.Name != "release" || row.Description != dir || string(row.Dir) != dir || row.DirectoryID == "" ||
			doc.Path != filepath.Join(dir, "SKILL.md") || !strings.HasSuffix(doc.Text, "\n"+dir) || len(doc.Installations) != 1 || doc.Installations[0].AsFound != dir {
			t.Fatalf("原文串行 %+v %v", doc, err)
		}
		t.Logf("release %s → %s", row.DirectoryID, doc.Path)
		delete(want, row.Workspace)
	}
	if len(want) != 0 {
		t.Fatal("缺少阅读目标", want)
	}
}
