package readmodel

import (
	"path/filepath"
	"slices"
	"testing"

	p "github.com/Dimon94/kitmesh/internal/personal"
)

func TestHiddenUpdatesScopeAndSearch(t *testing.T) {
	rootA := p.CanonicalPath("/tmp/skills/first")
	rootB := p.CanonicalPath("/tmp/skills/second")
	copyC := p.CanonicalPath("/tmp/original/probe")
	src := p.SourceKey("example.invalid/Demo/Repo")

	catalog := p.Catalog{
		Skills: []p.Skill{
			{
				ID:        p.SkillID{Source: src, RelativeDir: ""},
				Row:       p.Row{RowID: "row-demo", Dir: rootA, Name: "demo"},
				Checkouts: []p.Checkout{{Root: rootA, Source: src}, {Root: rootB, Source: src}},
			},
			{
				ID:        p.SkillID{Source: src, RelativeDir: "extra"},
				Row:       p.Row{RowID: "row-extra", Dir: p.CanonicalPath(filepath.Join(string(rootA), "extra")), Name: "extra"},
				Checkouts: []p.Checkout{{Root: rootA, Source: src}},
			},
			{
				ID:  p.SkillID{Source: p.SourceKey(copyC)},
				Row: p.Row{RowID: "row-probe", Dir: copyC, Name: "probe"},
			},
			{
				ID:        p.SkillID{Source: src, RelativeDir: ""},
				Row:       p.Row{RowID: "row-project-demo", Workspace: "/tmp/proj", Dir: rootB, Name: "demo"},
				Checkouts: []p.Checkout{{Root: rootB, Source: src}},
			},
		},
	}

	all := p.UpdateSelection{
		Roots:     []p.CanonicalPath{rootA, rootB},
		Originals: []p.CanonicalPath{copyC},
	}

	// 个人列表非搜索：聚合行覆盖同源全部检出。
	if got := HiddenUpdates(catalog, all, map[p.RowID]bool{"row-demo": true, "row-probe": true}, false); len(got.Roots) != 0 || len(got.Originals) != 0 {
		t.Fatalf("非搜索聚合行不应误报筛选外: %+v", got)
	}

	// 搜索只命中 A 下的 extra：B 必须明确列为搜索外，C 亦在搜索外。
	got := HiddenUpdates(catalog, all, map[p.RowID]bool{"row-extra": true}, true)
	if !slices.Equal(got.Roots, []p.CanonicalPath{rootB}) || !slices.Equal(got.Originals, []p.CanonicalPath{copyC}) {
		t.Fatalf("搜索仅命中 A 时应列出 B 与 C 为搜索外: %+v", got)
	}

	// 项目列表非搜索：只认命中的实际目录 B，A 与 C 在筛选外。
	got = HiddenUpdates(catalog, all, map[p.RowID]bool{"row-project-demo": true}, false)
	if !slices.Equal(got.Roots, []p.CanonicalPath{rootA}) || !slices.Equal(got.Originals, []p.CanonicalPath{copyC}) {
		t.Fatalf("项目行只应认实际目录 B: %+v", got)
	}
}
