package readmodel_test

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/Dimon94/kitmesh/internal/discovery"
	"github.com/Dimon94/kitmesh/internal/identity"
	p "github.com/Dimon94/kitmesh/internal/personal"
	"github.com/Dimon94/kitmesh/internal/readmodel"
	"github.com/Dimon94/kitmesh/internal/testkit"
)

func TestMappingTargetsAcrossWorkspaces(t *testing.T) {
	l := testkit.New(t)
	write := func(dir, name string) {
		testkit.Write(t, filepath.Join(dir, "SKILL.md"), "---\nname: "+name+"\ndescription: 示例\n---\n")
	}
	first := filepath.Join(l.Home, ".claude", "skills", "draft")
	second := filepath.Join(l.Home, ".codex", "skills", "release")
	// 缺少名称时，同一份内容在两个位置各自沿用目录名。
	write(first, "")
	write(second, "")
	main, other := filepath.Join(l.Home, "main"), filepath.Join(l.Home, "other")
	write(filepath.Join(main, "a"), "draft")
	write(filepath.Join(main, "b"), "release")
	testkit.Repository(t, main, "https://example.invalid/org/tools.git")
	testkit.Git(t, main, "worktree", "add", "--detach", other)
	write(filepath.Join(other, "c"), "release")
	local, fork := filepath.Join(l.Home, "local"), filepath.Join(l.Home, "fork")
	write(local, "release")
	write(fork, "release")
	testkit.Repository(t, local, "")
	testkit.Repository(t, fork, "https://example.invalid/org/fork.git")
	var roots []p.RegisteredRoot
	for _, dir := range []string{main, other, local, fork} {
		root, err := discovery.ProjectRoot(l.Home, dir)
		if err != nil {
			t.Fatal(err)
		}
		roots = append(roots, root)
	}
	scan := discovery.ScanProjects(l.Home, roots).WithPersonal(discovery.Scan(discovery.Roots(l.Home), nil))
	c := identity.Resolve(scan, p.Records{}, p.LocalEvidence{})
	if scan.Outcome != p.Complete || len(c.Unattributed) != 1 || len(c.BindableCopies) != 2 || len(c.Installations) != 2 {
		t.Fatalf("两份安装没有合组或混入纯源码 %+v %+v", c, scan.Issues)
	}
	for i, dir := range []string{first, second} {
		got := c.BindableCopies[i]
		if got.Dir != p.CanonicalPath(dir) || got.AsFound != dir || got.RowID != c.Unattributed[0].RowID || !slices.Equal(got.Hosts, [][]p.Host{{p.Claude}, {p.Codex}}[i]) {
			t.Fatalf("安装位置或宿主错误 %+v", got)
		}
	}
	const source = "example.invalid/org/tools"
	b := p.SkillID{Source: source, RelativeDir: "b"}
	want := []p.SkillID{{Source: p.SourceKey(local)}, {Source: "example.invalid/org/fork"}, b, {Source: source, RelativeDir: "c"}, {Source: source, RelativeDir: "a"}}
	targets := readmodel.MappingTargets(c, p.CanonicalPath(second))
	var ids []p.SkillID
	for _, target := range targets {
		ids = append(ids, target.ID)
	}
	if !slices.Equal(ids, want) || len(targets[2].Checkouts) != 2 || targets[3].Workspace != p.CanonicalPath(other) ||
		c.Projects[targets[3].Workspace].Representative != p.CanonicalPath(main) {
		t.Fatalf("候选排序或实际检出错误 %+v", targets)
	}
	if got := readmodel.MappingTargets(c, p.CanonicalPath(first)); got[2].Name != "draft" {
		t.Fatalf("切换位置没有重新排序 %+v", got)
	}
	records := p.Records{Mappings: map[p.CanonicalPath]p.SkillID{p.CanonicalPath(first): b}}
	c = identity.Resolve(scan, records, p.LocalEvidence{})
	if len(c.BindableCopies) != 1 || c.BindableCopies[0].Dir != p.CanonicalPath(second) || len(readmodel.MappingTargets(c, p.CanonicalPath(first))) != 0 {
		t.Fatalf("已有映射的位置不能新建 %+v", c)
	}
	if got := readmodel.MappingTargets(c, p.CanonicalPath(second)); len(got) != len(want) || got[2].ID != b || got[2].Name != "release" || len(got[2].Checkouts) != 2 {
		t.Fatalf("映射副本替代了实际来源 %+v", got)
	}
	t.Logf("两处安装 %v，按来源和所选名称排序 %v，实际检出 %v", c.Installations, ids, targets[2].Checkouts)
}

func TestMappingTargetsWithUnreadableProjectOrigin(t *testing.T) {
	l := testkit.New(t)
	const body = "---\nname: release\ndescription: 示例\n---\n"
	copyDir := filepath.Join(l.Home, ".codex", "skills", "release")
	testkit.Write(t, filepath.Join(copyDir, "SKILL.md"), body)
	good, broken := filepath.Join(l.Home, "local"), filepath.Join(l.Home, "broken")
	var roots []p.RegisteredRoot
	for _, dir := range []string{good, broken} {
		testkit.Write(t, filepath.Join(dir, "SKILL.md"), body)
		root, err := discovery.ProjectRoot(l.Home, dir)
		if err != nil {
			t.Fatal(err)
		}
		roots = append(roots, root)
	}
	testkit.Repository(t, good, "")
	testkit.Repository(t, broken, "https://example.invalid/org/broken.git")
	testkit.Write(t, filepath.Join(broken, ".git", "config"), "[broken\n")
	scan := discovery.ScanProjects(l.Home, roots).WithPersonal(discovery.Scan(discovery.Roots(l.Home), nil))
	c := identity.Resolve(scan, p.Records{}, p.LocalEvidence{})
	targets := readmodel.MappingTargets(c, p.CanonicalPath(copyDir))
	if scan.Outcome != p.Partial || len(targets) != 1 || targets[0].ID != (p.SkillID{Source: p.SourceKey(good)}) {
		t.Fatalf("候选应只包含已核实无 origin 的本地仓库，扫描问题 %v，候选 %+v", scan.Issues, targets)
	}
}

func TestMappedProjectReaderKeepsBothHostEntrances(t *testing.T) {
	for _, hosts := range [][2]p.Host{{p.Claude, p.Codex}, {p.Codex, p.Claude}} {
		aliasHost, copyHost := hosts[0], hosts[1]
		t.Run(string(aliasHost), func(t *testing.T) {
			l := testkit.New(t)
			project := filepath.Join(l.Home, "project")
			source := filepath.Join(l.Home, ".agents", "skills", "book")
			folders := map[p.Host]string{p.Claude: ".claude", p.Codex: ".codex"}
			copyDir := filepath.Join(project, folders[copyHost], "skills", "release")
			alias := filepath.Join(project, folders[aliasHost], "skills", "release")
			const body = "---\nname: release\ndescription: 示例\n---\n"
			testkit.Write(t, filepath.Join(source, "tools", "release", "SKILL.md"), body+"来源")
			testkit.Repository(t, source, "")
			testkit.Write(t, filepath.Join(copyDir, "SKILL.md"), body+"本地副本")
			testkit.Write(t, filepath.Join(l.Home, ".claude.json"), fmt.Sprintf(`{"projects":{%q:true}}`, project))
			if err := os.MkdirAll(filepath.Dir(alias), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(copyDir, alias); err != nil {
				t.Fatal(err)
			}
			scan := discovery.ScanProjects(l.Home, nil).WithPersonal(discovery.Scan(discovery.Roots(l.Home), nil))
			initial := identity.Resolve(scan, p.Records{}, p.LocalEvidence{})
			if len(initial.BindableCopies) != 1 || initial.BindableCopies[0].AsFound != copyDir ||
				len(readmodel.MappingTargets(initial, p.CanonicalPath(alias))) != 0 {
				t.Fatalf("软链接进入了可绑定位置 %+v", initial.BindableCopies)
			}
			install := initial.BindableCopies[0]
			id := p.SkillID{Source: p.SourceKey(source), RelativeDir: "tools/release"}
			records := p.Records{Mappings: map[p.CanonicalPath]p.SkillID{install.Dir: id}}
			c := identity.Resolve(scan, records, p.LocalEvidence{})
			r, err := readmodel.Reader(c, install.RowID, "")
			if err != nil || c.Mappings[install.Dir].State != p.Valid || r.ID != id || r.Path != filepath.Join(copyDir, "SKILL.md") ||
				r.Text != body+"本地副本" || len(r.Installations) != 2 {
				t.Fatalf("项目行未读取已绑定副本 %+v，映射 %v，错误 %v", r, c.Mappings, err)
			}
			for path, host := range map[string]p.Host{alias: aliasHost, copyDir: copyHost} {
				if !slices.ContainsFunc(r.Installations, func(i p.Installation) bool {
					return i.AsFound == path && i.Dir == install.Dir && slices.Equal(i.Hosts, []p.Host{host})
				}) {
					t.Fatalf("丢失 %s 的原见路径或宿主 %v", path, r.Installations)
				}
			}
		})
	}
}
