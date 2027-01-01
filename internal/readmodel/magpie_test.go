package readmodel_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Dimon94/kitmesh/internal/app"
	p "github.com/Dimon94/kitmesh/internal/personal"
	"github.com/Dimon94/kitmesh/internal/registry"
	"github.com/Dimon94/kitmesh/internal/takeover"
	"github.com/Dimon94/kitmesh/internal/testkit"
)

func TestMagpieSearchS6S13S16(t *testing.T) {
	x := testkit.NewMagpie(t)
	support := filepath.Dir(x.Journal)
	if err := os.Remove(filepath.Join(support, "registry.json")); err != nil {
		t.Fatal(err)
	}
	open := func() *takeover.Takeover {
		return takeover.New(x.Locations, support, x, registry.New(x.Locations), nil)
	}
	service := open()
	scope, err := service.Preview(p.MagpieSelection{
		Hosts:   map[p.DistributionID][]p.Host{"sample": {p.Codex}, "sample-other": {p.Claude}},
		Sources: map[p.GroupID]p.CanonicalPath{"sample": p.CanonicalPath(x.First)},
	})
	if err != nil {
		t.Fatal(err)
	}
	b, err := service.Start(scope)
	if err != nil {
		t.Fatal(err)
	}
	dirs := map[string]p.CanonicalPath{}
	for _, d := range b.Skills {
		if d.GroupName == "sample" {
			dirs[d.GitHubRepository] = d.RelocatedSourcePath
		}
	}
	project := filepath.Join(x.Locations.Home, "workspace")
	testkit.Write(t, filepath.Join(project, ".codex", "skills", "sample", "SKILL.md"), "---\nname: sample\ndescription: project\n---\nproject")
	testkit.Write(t, filepath.Join(x.Locations.Home, ".claude.json"), `{"projects":{"`+filepath.ToSlash(project)+`":true}}`)
	broken := filepath.Join(filepath.Dir(x.Shared), "unavailable")
	if err := os.Symlink(filepath.Join(x.Locations.Home, "missing"), broken); err != nil {
		t.Fatal(err)
	}
	check := func(active string, want int) {
		t.Helper()
		a := app.Open(x.Locations)
		a.Search("sample")
		m := a.Model()
		t.Logf("选中 %s，路径 %v，命中 %d", active, dirs, m.Library.Count)
		if !slices.ContainsFunc(m.Issues, func(i p.Issue) bool { return i.Path == broken && i.Reason != "" }) {
			t.Fatalf("不可用入口缺少原因 %+v", m.Issues)
		}
		selected := dirs[active+"/tools"]
		shared := dirs["first/tools"]
		if active == "second" {
			shared = p.CanonicalPath(x.First)
		}
		positions := map[string]p.CanonicalPath{
			x.Shared: shared, x.Target: selected,
			filepath.Join(x.Locations.Home, ".claude", "skills", "sample"): selected,
		}
		seen := map[p.CanonicalPath]bool{}
		for _, g := range m.Library.Groups {
			for _, row := range g.Rows {
				a.Read(row.RowID, "")
				r := a.Model().Reader
				if r == nil || r.Err != nil || r.Path != filepath.Join(string(row.Dir), "SKILL.md") || seen[row.Dir] {
					t.Fatalf("阅读目标错误 %+v", r)
				}
				seen[row.Dir] = true
				if row.Workspace != "" {
					if string(row.Workspace) != project || !strings.HasSuffix(r.Text, "project") {
						t.Fatal(r)
					}
				} else {
					owner := strings.TrimSuffix(r.Repository, "/tools")
					if !strings.HasSuffix(r.Text, owner+"\n") {
						t.Fatal(r)
					}
					a.Read(row.RowID, "resource.txt")
					if resource := a.Model().Reader; resource.Err != nil || resource.Text != owner {
						t.Fatal(resource)
					}
					for _, i := range r.Installations {
						if positions[i.AsFound] != row.Dir {
							t.Fatalf("安装归属错误 %s → %s", i.AsFound, row.Dir)
						}
						delete(positions, i.AsFound)
					}
				}
				a.CloseReader()
			}
		}
		if len(positions) != 0 || len(seen) != want || m.Library.Count != want || !seen[selected] {
			t.Fatalf("命中与原件不符 %v，缺少安装 %v", seen, positions)
		}
	}
	check("first", 2)
	if _, err = open().SelectSource("sample", dirs["second/tools"]); err != nil {
		t.Fatal(err)
	}
	check("second", 4)
	b, err = open().SelectSource("sample", dirs["first/tools"])
	if err != nil {
		t.Fatal(err)
	}
	// 未接管的 manual 仍由原库提供，同账号的两个仓库按完整目录分组。
	testkit.Write(t, x.Manifest, `{"skills":[
        {"name":"sample","source":{"kind":"github","repo":"first/tools","path":"sample"}},
        {"name":"manual","source":{"kind":"github","repo":"first/extra","path":"manual"}}]}`)
	check("first", 3)
	library := app.Open(x.Locations)
	library.Search("first/")
	first := library.Model().Library
	if first.Count != 2 || len(first.Groups) != 3 || first.Groups[0].ID != "owner:first" || first.Groups[0].Repositories != 2 ||
		!first.Groups[1].Nested || !first.Groups[2].Nested || first.Groups[1].Rows[0].Name != "manual" {
		t.Fatalf("多仓分组或未完成项错误 %+v", first)
	}
	library.Search("second/tools")
	second := library.Model().Library
	if second.Count != 1 || len(second.Groups) != 1 || second.Groups[0].Nested || second.Groups[0].Rows[0].Dir != dirs["second/tools"] {
		t.Fatalf("单仓候选未直列 %+v", second)
	}
	// 已撤销格式保留原批次明细。即使原件仍可见，也不能继续关联旧入口。
	b.Status = p.BatchUndone
	data, err := json.Marshal(b)
	if err != nil {
		t.Fatal(err)
	}
	testkit.Write(t, x.Journal, string(data))
	a := app.Open(x.Locations)
	a.Search("sample")
	m := a.Model()
	if m.Library.Count != 4 {
		t.Fatalf("撤销后仍合并共享入口，命中 %d", m.Library.Count)
	}
	for _, s := range m.Catalog.Skills {
		if (s.Dir == dirs["first/tools"] || s.Dir == dirs["second/tools"]) && s.Upstream != nil {
			t.Fatalf("撤销后保留进度关联 %+v", s)
		}
	}
}
